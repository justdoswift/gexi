package main

import (
	"slices"
	"strings"
	"testing"
)

// Two Pi-Bolt panes in one checkout must keep their own conversations.
func TestSweetBoltPanesKeepTheirOwnSessions(t *testing.T) {
	isolateSweet(t)
	shell := func() []string {
		return shellCommand("sweet-bolt --continue")
	}
	a := &pane{ID: "aaaa", command: shell(), restoreCommand: shell(), baseRestore: shell()}
	b := &pane{ID: "bbbb", command: shell(), restoreCommand: shell(), baseRestore: shell()}
	w := &workspace{Projects: []*project{{Sessions: []*session{
		{ID: "s1", Root: leaf(a)},
		{ID: "s2", Root: leaf(b)},
	}}}}
	for _, c := range []struct{ id, session string }{{"aaaa", "session-a"}, {"bbbb", "session-b"}} {
		if _, err := w.handleEvent(agentEvent{
			Kind: "session.start", Pane: c.id, Agent: "sweet-bolt", Session: c.session,
		}); err != nil {
			t.Fatalf("session.start on %s: %v", c.id, err)
		}
	}
	bare := &agentDetection{Kind: agentSweetBolt, Resume: shellCommand("sweet-bolt --continue")}
	for i, p := range []*pane{a, b} {
		p.applyAgent(bare)
		want := []string{"session-a", "session-b"}[i]
		raw, ok := rawCommand(p.savedCommand())
		if !ok {
			t.Fatalf("pane %s saved %v, want a shell command", p.ID, p.savedCommand())
		}
		if !strings.Contains(raw, "sweet-bolt") || !strings.Contains(raw, "--session") || !strings.Contains(raw, want) {
			t.Fatalf("pane %s saved %q, want sweet-bolt --session %s", p.ID, raw, want)
		}
		if strings.Contains(raw, "--continue") {
			t.Fatalf("pane %s fell back to --continue: %q", p.ID, raw)
		}
		if p.agent == nil || p.agent.Kind != agentSweetBolt {
			t.Fatalf("pane %s agent = %+v, want sweet-bolt", p.ID, p.agent)
		}
	}
	if slices.Equal(a.savedCommand(), b.savedCommand()) {
		t.Fatalf("both panes saved the same command %v", a.savedCommand())
	}
}

func TestSweetRuntimeKindFromCommand(t *testing.T) {
	isolateSweet(t)
	cases := []struct {
		command []string
		want    agentKind
	}{
		{shellCommand("/Users/me/.local/bin/sweet-bolt --session a"), agentSweetBolt},
		{shellCommand("/usr/local/bin/sweet --pi /Users/me/.local/share/sweet-bolt/pi-bolt/pi --no-harness"), agentSweetBolt},
		{shellCommand("/Users/me/.local/share/sweet/versions/0.0.68/bin/sweet --continue"), ""},
	}
	for _, c := range cases {
		p := &pane{command: c.command, baseRestore: c.command}
		if got := p.sweetRuntimeKind(); got != c.want {
			t.Fatalf("sweetRuntimeKind(%v) = %q, want %q", c.command, got, c.want)
		}
	}
}
