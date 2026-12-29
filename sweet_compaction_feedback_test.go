package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppAutoCompactionShowsLiveStateAndNotice(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-compact", dir)
	a := p.sweet
	a.started = true
	a.contextWindow = 200000
	a.contextTokens = 182000
	a.msgs = []paneMessage{{Agent: agentSweet, Text: "已经完成的回答"}}
	a.msgs[0].document()

	path := t.TempDir() + "/settings.json"
	w.sweetSettingsFile = path
	if err := writeSweetAutoCompact(path, 70); err != nil {
		t.Fatal(err)
	}
	a.rpc = &piClient{}
	if !a.shouldAutoCompact() {
		t.Fatal("91% context at a 70% threshold is not eligible for auto compaction")
	}

	a.handle(piRecord{Type: "compaction_start", Reason: "threshold"})
	if !a.compacting || a.compactionPct != 91 {
		t.Fatalf("compaction start = compacting %v pct %d", a.compacting, a.compactionPct)
	}
	if !p.working() {
		t.Fatal("a compacting Sweet App pane is not marked working")
	}

	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w.sweetAppView(tk, p)
	}, 760, 640)
	tester.Frame()
	if !tester.HasText("91%") || !tester.HasText(strings.TrimRight(locales.SweetAppCompacting(), "…. ")) {
		t.Fatalf("compaction row not shown: %q", tester.Texts())
	}

	a.handle(piRecord{
		Type: "compaction_end", Reason: "threshold",
		Result: json.RawMessage(`{"summary":"压缩摘要","tokensBefore":182000,"estimatedTokensAfter":40000}`),
	})
	if a.compacting {
		t.Fatal("compacting stayed true after compaction_end")
	}
	if p.working() {
		t.Fatal("pane still working after compaction ended")
	}
	want := fmt.Sprintf("%s · 91%% → 20%%", locales.SweetAppAutoContextCompacted())
	if len(a.msgs) != 2 || !a.msgs[1].Notice || a.msgs[1].Text != want || a.msgs[1].At.IsZero() {
		t.Fatalf("compaction notice = %+v, want %q", a.msgs, want)
	}

	restored := newSweetAppPane(w, "sweet-compact", dir)
	if len(restored.sweet.msgs) != 2 || !restored.sweet.msgs[1].Notice || restored.sweet.msgs[1].Text != want {
		t.Fatalf("restored compaction notice = %+v", restored.sweet.msgs)
	}
	restored.sweet.started = true
	tester = ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w.sweetAppView(tk, restored)
	}, 760, 640)
	tester.Frame()
	if !tester.HasText(want) || !tester.HasText(sweetMessageTime(restored.sweet.msgs[1].At)) {
		t.Fatalf("compaction notice not rendered: %q", tester.Texts())
	}
}

func TestSweetAppCompactionFailureAndManualNotice(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-compact-manual", dir)
	a := p.sweet
	a.started = true
	a.contextWindow = 200000
	a.contextTokens = 140000

	a.handle(piRecord{Type: "compaction_start", Reason: "manual"})
	a.handle(piRecord{Type: "compaction_end", Reason: "manual",
		Result: json.RawMessage(`{"tokensBefore":140000,"estimatedTokensAfter":30000}`)})
	want := fmt.Sprintf("%s · 70%% → 15%%", locales.SweetAppContextCompacted())
	if len(a.msgs) != 1 || !a.msgs[0].Notice || a.msgs[0].Text != want {
		t.Fatalf("manual compaction notice = %+v, want %q", a.msgs, want)
	}

	a.handle(piRecord{Type: "compaction_start", Reason: "manual"})
	a.handle(piRecord{Type: "compaction_end", ErrorMessage: "Compaction failed: model unavailable"})
	if a.compactionErr == "" || a.compacting {
		t.Fatalf("failure state = compacting %v err %q", a.compacting, a.compactionErr)
	}
	last := a.msgs[len(a.msgs)-1]
	if !last.Notice || !strings.Contains(last.Text, locales.SweetAppCompactionFailed()) || !strings.Contains(last.Text, "model unavailable") {
		t.Fatalf("failure notice = %+v", last)
	}

	a.handle(piRecord{Type: "compaction_start", Reason: "manual"})
	a.handle(piRecord{Type: "compaction_end", Aborted: true})
	last = a.msgs[len(a.msgs)-1]
	if !last.Notice || !strings.Contains(last.Text, locales.SweetAppCompactionCancelled()) {
		t.Fatalf("cancelled notice = %+v", last)
	}
}

func TestSweetAppCompactionNoticePersistsInSavedChat(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-compact-save", dir)
	a := p.sweet
	a.started = true
	a.contextWindow = 200000
	a.contextTokens = 182000
	a.handle(piRecord{Type: "compaction_start", Reason: "threshold"})
	a.handle(piRecord{Type: "compaction_end", Reason: "threshold", Result: json.RawMessage(`{"tokensBefore":182000,"estimatedTokensAfter":40000}`)})
	raw, err := os.ReadFile(sweetChatPath("sweet-compact-save"))
	if err != nil {
		t.Fatal(err)
	}
	var saved sweetSavedChat
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Msgs) == 0 || !saved.Msgs[len(saved.Msgs)-1].Notice {
		t.Fatalf("saved msgs = %+v", saved.Msgs)
	}
}
