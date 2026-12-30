package main

import (
	"testing"

	"github.com/egoist/mygo"

	"github.com/justdoswift/gexi/locales"
)

// TestPaneExitReason checks how a program's ending is described for the
// exited banner: a signal, a non-zero code, or a normal exit.
func TestPaneExitReason(t *testing.T) {
	if got := (&pane{}).exitReason(); got != locales.PaneExitNormal() {
		t.Fatalf("normal exit = %q, want %q", got, locales.PaneExitNormal())
	}
	if (&pane{}).exitAbnormal() {
		t.Fatal("a clean exit reads as abnormal")
	}
	p := &pane{exitCode: 2}
	if !p.exitAbnormal() {
		t.Fatal("exit code 2 reads as normal")
	}
	if got, want := p.exitReason(), locales.PaneExitCode("2"); got != want {
		t.Fatalf("exit code reason = %q, want %q", got, want)
	}
	p = &pane{exitSignal: "hangup"}
	if !p.exitAbnormal() {
		t.Fatal("a signal reads as normal")
	}
	if got, want := p.exitReason(), locales.PaneExitSignal("hangup"); got != want {
		t.Fatalf("signal reason = %q, want %q", got, want)
	}
}

// TestKeepExitedPane checks a pane that ever carried an agent keeps its
// place when its program ends, while a plain shell closes as before.
func TestKeepExitedPane(t *testing.T) {
	if keepExitedPane(nil) {
		t.Fatal("nil pane kept")
	}
	if keepExitedPane(&pane{ID: "plain"}) {
		t.Fatal("a plain shell was kept")
	}
	if !keepExitedPane(&pane{ID: "agent", agent: &agentDetection{Kind: agentSweetBolt}}) {
		t.Fatal("a pane with an agent was not kept")
	}
	if !keepExitedPane(&pane{ID: "saw", sawAgent: true}) {
		t.Fatal("a pane that saw an agent was not kept")
	}
	if !keepExitedPane(&pane{ID: "resume", lastAgentRestore: []string{"sweet-bolt", "--session", "x"}}) {
		t.Fatal("a pane with a resume command was not kept")
	}
}

// TestCloseSessionAlwaysAsks checks closing a session stops at the system's
// alert even when no agent ever ran in it, and Cancel leaves it open.
func TestCloseSessionAlwaysAsks(t *testing.T) {
	asked := make(chan mygo.MessageOptions, 2)
	answered := make(chan int, 2)
	prev := askNative
	askNative = func(o mygo.MessageOptions) (mygo.MessageResult, error) {
		asked <- o
		return mygo.MessageResult{Button: <-answered}, nil
	}
	defer func() { askNative = prev }()

	p := &pane{ID: "plain"}
	s := &session{ID: "s", Root: leaf(p)}
	pr := &project{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}, settings: defaultSettings()}
	w.closeSession(s)
	o := <-asked
	if o.Title != locales.PaneCloseSessionTitle() {
		t.Fatalf("alert title = %q, want %q", o.Title, locales.PaneCloseSessionTitle())
	}
	if o.Message != locales.PaneCloseSessionBodyPlain() {
		t.Fatalf("alert message = %q, want %q", o.Message, locales.PaneCloseSessionBodyPlain())
	}
	if len(o.Buttons) != 2 || o.Buttons[0] != locales.CloseSession() || o.Buttons[1] != locales.Cancel() {
		t.Fatalf("alert buttons = %v, want Close Session and Cancel", o.Buttons)
	}
	if o.CancelButton != 1 {
		t.Fatalf("Escape takes button %d, want Cancel", o.CancelButton)
	}
	answered <- 1 // Cancel
	if len(pr.Sessions) != 1 || s.Root == nil {
		t.Fatal("Cancel closed the session")
	}
}
