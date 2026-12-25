package main

import (
	"slices"
	"strings"
	"testing"
)

// Two sweet-pig panes in one checkout must keep their own conversations.
// Sweet's TUI reports agent "sweet" for every runtime, so the event used to
// pin each pane to plain sweet, and the next sweet-pig process scan replaced
// that with "sweet-pig --continue". Both panes then resumed the newest
// session in the directory and one conversation overwrote the other.
func TestSweetPigPanesKeepTheirOwnSessions(t *testing.T) {
	isolateSweet(t)
	t.Setenv("SWEET_PIG_BIN", "")
	shell := func() []string {
		return shellCommand("'/Users/me/.local/share/sweet-pig/bin/sweet-pig' --continue")
	}
	a := &pane{ID: "aaaa", command: shell(), restoreCommand: shell(), baseRestore: shell()}
	b := &pane{ID: "bbbb", command: shell(), restoreCommand: shell(), baseRestore: shell()}
	w := &workspace{Projects: []*project{{Sessions: []*session{
		{ID: "s1", Root: leaf(a)},
		{ID: "s2", Root: leaf(b)},
	}}}}

	for _, c := range []struct{ id, session string }{{"aaaa", "session-a"}, {"bbbb", "session-b"}} {
		if _, err := w.handleEvent(agentEvent{
			Kind: "session.start", Pane: c.id, Agent: "sweet", Session: c.session,
		}); err != nil {
			t.Fatalf("session.start on %s: %v", c.id, err)
		}
	}

	// A scan that knows the runtime but not the session id arrives after the
	// event; it must not undo the exact resume.
	bare := &agentDetection{Kind: agentSweetPig, Resume: shellCommand("'/Users/me/.local/share/sweet-pig/bin/sweet-pig' --continue")}
	for i, p := range []*pane{a, b} {
		p.applyAgent(bare)
		want := []string{"session-a", "session-b"}[i]
		raw, ok := rawCommand(p.savedCommand())
		if !ok {
			t.Fatalf("pane %s saved %v, want a shell command", p.ID, p.savedCommand())
		}
		if !strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, "--session") || !strings.Contains(raw, want) {
			t.Fatalf("pane %s saved %q, want sweet-pig --session %s", p.ID, raw, want)
		}
		if strings.Contains(raw, "--continue") {
			t.Fatalf("pane %s fell back to --continue: %q", p.ID, raw)
		}
		if p.agent == nil || p.agent.Kind != agentSweetPig {
			t.Fatalf("pane %s agent = %+v, want sweet-pig", p.ID, p.agent)
		}
		if p.activity == nil || p.activity.Agent != "sweet-pig" {
			t.Fatalf("pane %s activity agent = %+v, want sweet-pig", p.ID, p.activity)
		}
	}
	if slices.Equal(a.savedCommand(), b.savedCommand()) {
		t.Fatalf("both panes saved the same command %v", a.savedCommand())
	}
}

// A pane that was labeled plain sweet by an earlier event still keeps its
// exact session when the scan names the sweet-pig runtime: the id moves to
// the detected runtime's launcher instead of being replaced by --continue.
func TestSweetPigDetectionKeepsMislabeledExactSession(t *testing.T) {
	isolateSweet(t)
	t.Setenv("SWEET_PIG_BIN", "")
	p := &pane{ID: "aaaa"}
	p.adoptSession(agentSweet, "session-a")
	if !p.applyAgent(&agentDetection{Kind: agentSweetPig, Resume: shellCommand("sweet-pig --continue")}) {
		t.Fatal("switching to the detected sweet-pig launcher did not change the restore command")
	}
	raw, _ := rawCommand(p.savedCommand())
	if !strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, "--session") || !strings.Contains(raw, "session-a") || strings.Contains(raw, "--continue") {
		t.Fatalf("saved %q, want sweet-pig --session session-a", raw)
	}
	if p.agent == nil || p.agent.Kind != agentSweetPig || p.agent.SessionID != "session-a" {
		t.Fatalf("agent = %+v, want sweet-pig with session-a", p.agent)
	}
}

func TestSweetRuntimeKindFromCommand(t *testing.T) {
	isolateSweet(t)
	cases := []struct {
		command []string
		want    agentKind
	}{
		{shellCommand("'/Users/me/.local/share/sweet-pig/bin/sweet-pig' --session a"), agentSweetPig},
		{shellCommand("/usr/local/bin/sweet --pi /Users/me/.local/share/sweet-pig/bin/pig-sweet --no-harness"), agentSweetPig},
		{shellCommand("/Users/me/.local/bin/sweet-go --session a"), agentSweetGo},
		{shellCommand("/Users/me/.local/share/sweet/versions/0.0.68/bin/sweet --continue"), ""},
	}
	for _, c := range cases {
		p := &pane{command: c.command, baseRestore: c.command}
		if got := p.sweetRuntimeKind(); got != c.want {
			t.Fatalf("sweetRuntimeKind(%v) = %q, want %q", c.command, got, c.want)
		}
	}
}
