package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Sweet App pane is a native RPC view, not a terminal. Idle session sleep
// and manual memory reclaim must leave it alone, and even a stale dormant flag
// must never route it through terminal wake/launch.
func TestSweetAppPaneNeverSleepsOrWakesAsTerminal(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()

	sweet := newSweetAppPane(w, "sweet-native", t.TempDir())
	sweet.sweet.msgs = []paneMessage{{FromUser: true, Text: "keep this conversation"}}
	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hiddenSession := &session{ID: "s-sweet", Root: leaf(sweet), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() + time.Minute))
	w.sleepPane(sweet)
	if sweet.dormant || sweet.term != nil || sweet.cmd != nil || sweet.ptmx != nil {
		t.Fatalf("Sweet App pane was put to sleep as a terminal: %+v", sweet)
	}
	if sweet.conn != nil {
		t.Fatal("sleeping a Sweet App pane fabricated a PTY connection")
	}
	if sweet.sweet == nil || len(sweet.sweet.msgs) != 1 || sweet.sweet.msgs[0].Text != "keep this conversation" {
		t.Fatal("Sweet App pane lost its conversation state")
	}
	if w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory reported a Sweet App-only session as reclaimed")
	}

	// Simulate a stale dormant bit left by an older build: waking must clear
	// it without building a terminal or launching an empty argv.
	sweet.dormant = true
	sweet.wakeErr = nil
	w.wakePane(sweet)
	if sweet.dormant || sweet.term != nil || sweet.cmd != nil || sweet.ptmx != nil {
		t.Fatalf("wakePane started a terminal for a Sweet App pane: %+v", sweet)
	}
	if sweet.sweet == nil || len(sweet.sweet.msgs) != 1 {
		t.Fatal("Sweet App pane lost its state on wake")
	}

	// Even a Sweet App pane carrying stale terminal restore state must save
	// without a command, so a later restore cannot treat it as a shell.
	saved := newSweetAppPane(w, "sweet-saved", t.TempDir())
	saved.restoreCommand = []string{"/bin/sh"}
	saved.lastAgentRestore = []string{"/bin/sh", "-c", "stale"}
	if got := saved.saved(); !got.SweetApp || len(got.Command) != 0 {
		t.Fatalf("Sweet App pane saved a terminal command: SweetApp=%v command=%q", got.SweetApp, got.Command)
	}
}

// In a mixed session, a busy or starting Sweet App pane keeps the terminal
// sibling awake. Once the Sweet App is idle, only the terminal sibling sleeps
// and the Sweet App pane stays native and intact.
func TestSweetAppBusyKeepsMixedSessionAwake(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()

	term := &pane{
		ID: "term", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	sweet := newSweetAppPane(w, "sweet", t.TempDir())
	root := &splitNode{axis: axisHorizontal, ratio: 50, first: leaf(term), second: leaf(sweet)}
	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hiddenSession := &session{ID: "s-mixed", Root: root, lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	now := base.Add(w.idleSessionSleepAfter() + time.Minute)
	sweet.sweet.busy = true
	w.sleepIdleSessions(now)
	if term.dormant || sweet.dormant {
		t.Fatal("a session with a busy Sweet App pane was put to sleep")
	}
	if !hiddenSession.lastActive.Equal(now) {
		t.Fatalf("busy Sweet App session lastActive = %v, want %v", hiddenSession.lastActive, now)
	}

	sweet.sweet.busy = false
	sweet.sweet.starting = true
	startingAt := now.Add(time.Second)
	w.sleepIdleSessions(startingAt)
	if term.dormant || sweet.dormant {
		t.Fatal("a session with a starting Sweet App pane was put to sleep")
	}
	if !hiddenSession.lastActive.Equal(startingAt) {
		t.Fatalf("starting Sweet App session lastActive = %v, want %v", hiddenSession.lastActive, startingAt)
	}

	sweet.sweet.starting = false
	w.sleepIdleSessions(startingAt.Add(w.idleSessionSleepAfter()))
	if !term.dormant {
		t.Fatal("the idle terminal sibling of a Sweet App pane did not sleep")
	}
	if sweet.dormant || sweet.term != nil || sweet.sweet == nil {
		t.Fatalf("Sweet App pane was slept with its terminal sibling: %+v", sweet)
	}
}

// A legacy layout saved with "sweetApp": true and no command (or command:null)
// must restore as a native app pane and survive idle sleep checks untouched.
func TestLegacySweetAppLayoutWithoutCommandRestoresNative(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	dir := t.TempDir()
	state := workspaceState{
		SelectedSession: "s-sweet",
		Projects: []savedProject{{
			ID: "p1", Dir: dir,
			Sessions: []savedSession{{
				ID: "s-sweet",
				Root: savedNode{Type: "leaf", Pane: &savedPane{
					ID:               "sweet-legacy",
					WorkingDirectory: dir,
					SweetApp:         true,
				}},
			}},
		}},
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "workspace.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()
	var p *pane
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if ps := s.Root.panes(); len(ps) == 1 && ps[0].ID == "sweet-legacy" {
				p = ps[0]
			}
		}
	}
	if p == nil {
		t.Fatal("legacy Sweet App pane was not restored")
	}
	if p.sweet == nil || p.dormant || len(p.command) != 0 || p.term != nil {
		t.Fatalf("restored legacy pane = %+v, want live native Sweet App", p)
	}
	if saved := p.saved(); !saved.SweetApp || len(saved.Command) != 0 {
		t.Fatalf("saved legacy pane = SweetApp:%v Command:%v", saved.SweetApp, saved.Command)
	}
	// Nothing in a Sweet App-only session is terminal-sleepable.
	w.SelectedSession = "another-session"
	base := time.Now()
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			s.lastActive = base
		}
	}
	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() + time.Minute))
	w.reclaimIdleMemory()
	if p.dormant || p.term != nil || p.sweet == nil {
		t.Fatalf("legacy restored Sweet App pane was slept: %+v", p)
	}
}

// Empty launch commands must fail as errors, never panic in exec.Command.
func TestWakePaneWithMissingCommandFallsBackToLoginShell(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	p := &pane{
		ID: "corrupt", initialDir: t.TempDir(), conn: newPTYConn(), ws: w, dormant: true,
	}
	w.wakePane(p)
	defer p.close()
	if p.dormant || p.term == nil || p.cmd == nil || len(p.command) == 0 {
		t.Fatalf("wakePane did not fall back to a login shell: dormant=%v term=%v cmd=%v command=%v err=%v",
			p.dormant, p.term, p.cmd, p.command, p.wakeErr)
	}
	if err := (&pane{}).start(nil, t.TempDir()); err == nil {
		t.Fatal("pane.start accepted an empty argv")
	}
}
