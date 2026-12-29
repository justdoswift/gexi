package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSweetAppConclusionDividerTracksFinalAnswer(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-divider-test", initialDir: t.TempDir(), ws: w}
	a := newSweetApp(w, p)
	a.persist = true
	a.started = true
	a.busy = true
	a.turnStart = time.Now()

	// A progress message with a tool call is not the final conclusion.
	a.handle(piRecord{Type: "message_end", Message: json.RawMessage("{\"role\":\"assistant\",\"stopReason\":\"toolUse\",\"content\":[{\"type\":\"text\",\"text\":\"checking files\"},{\"type\":\"toolCall\",\"id\":\"c1\",\"name\":\"bash\"}]}")})
	if a.turnAnswerStart != 0 {
		t.Fatalf("progress message set answer start: %d", a.turnAnswerStart)
	}
	// The final stop answer after progress starts the conclusion section.
	a.handle(piRecord{Type: "message_end", Message: json.RawMessage("{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"the final answer\"}]}")})
	wantStart := len("checking files\n\n")
	if got := a.turnText; got != "checking files\n\nthe final answer" {
		t.Fatalf("turnText = %q", got)
	}
	if a.turnAnswerStart != wantStart {
		t.Fatalf("turnAnswerStart = %d, want %d", a.turnAnswerStart, wantStart)
	}
	if a.stream.AnswerStart != wantStart {
		t.Fatalf("stream AnswerStart = %d, want %d", a.stream.AnswerStart, wantStart)
	}
	before, _, after, _ := a.stream.splitDocuments()
	if before == nil || after == nil {
		t.Fatal("split documents were not parsed")
	}

	a.handle(piRecord{Type: "agent_settled"})
	if len(a.msgs) != 1 {
		t.Fatalf("msgs = %d, want 1", len(a.msgs))
	}
	msg := a.msgs[0]
	if msg.AnswerStart != wantStart || msg.Text != "checking files\n\nthe final answer" {
		t.Fatalf("saved message = %+v", msg)
	}

	// The split survives saving and restoring the chat history.
	p.sweet = a
	restored := newSweetAppPane(w, p.ID, t.TempDir()).sweet
	if len(restored.msgs) != 1 || restored.msgs[0].AnswerStart != wantStart {
		t.Fatalf("restored messages = %+v", restored.msgs)
	}
	before, _, after, _ = restored.msgs[0].splitDocuments()
	if before == nil || after == nil {
		t.Fatal("restored split documents were not parsed")
	}

	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	if !tester.HasText("checking files") || !tester.HasText("the final answer") {
		t.Fatalf("rendered reply missing process or conclusion: %v", tester.Texts())
	}
}

func TestSweetAppSimpleAnswerHasNoDivider(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-simple-test", initialDir: t.TempDir(), ws: w}
	a := newSweetApp(w, p)
	a.started = true
	a.busy = true
	a.turnStart = time.Now()
	a.handle(piRecord{Type: "message_end", Message: json.RawMessage("{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"hello\"}]}")})
	if a.turnAnswerStart != 0 {
		t.Fatalf("simple answer set answer start: %d", a.turnAnswerStart)
	}
	a.handle(piRecord{Type: "agent_settled"})
	if len(a.msgs) != 1 || a.msgs[0].AnswerStart != 0 {
		t.Fatalf("simple answer msgs = %+v", a.msgs)
	}
	before, _, after, _ := a.msgs[0].splitDocuments()
	if before != nil || after != nil {
		t.Fatal("simple answer split documents should be empty")
	}
}
