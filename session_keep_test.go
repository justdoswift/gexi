package main

import (
	"os"
	"testing"
)

// A pane whose agent ended on its own used to take the whole session out of
// the sidebar: removePaneFromLayout dropped the last pane and the next save
// wrote the loss to workspace.json. It goes to the idle fold instead.
func TestAgentPaneEndingFilesSessionAway(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	p := &pane{ID: "pane-a", initialDir: dir}
	p.sawAgent = true
	s := &session{ID: "s-a", Label: "work", Root: leaf(p)}
	pr := &project{ID: "pr-a", Dir: dir, Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}, settings: defaultSettings()}

	if !w.fileSessionAwayWhenEnded(p) {
		t.Fatal("a pane that carried an agent was not filed away")
	}
	if len(w.idleSessions) != 1 {
		t.Fatalf("idle sessions = %d, want 1", len(w.idleSessions))
	}
	if got := w.idleSessions[0].Session.ID; got != "s-a" {
		t.Fatalf("idle session = %q, want s-a", got)
	}
	if len(pr.Sessions) != 0 {
		t.Fatalf("session stayed in the sidebar: %d", len(pr.Sessions))
	}
}

// A plain shell that ends is a shell the user opens again; it must not be
// filed as work to restore.
func TestShellPaneEndingStillCloses(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	p := &pane{ID: "pane-b", initialDir: dir}
	s := &session{ID: "s-b", Root: leaf(p)}
	pr := &project{ID: "pr-b", Dir: dir, Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}, settings: defaultSettings()}

	if w.fileSessionAwayWhenEnded(p) {
		t.Fatal("a plain shell was filed as a session to restore")
	}
	if len(w.idleSessions) != 0 {
		t.Fatalf("idle sessions = %d, want 0", len(w.idleSessions))
	}
	if len(pr.Sessions) != 1 {
		t.Fatal("a plain shell session left the sidebar")
	}
}

// A layout that will not restore keeps its session in the idle fold, where
// the resume command still brings the work back, instead of vanishing.
func TestUnrestorableSessionWaitsInIdleFold(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	dir := t.TempDir()
	state := workspaceState{
		Projects: []savedProject{{
			ID: "p1", Dir: dir,
			Sessions: []savedSession{{
				ID:    "s-broken",
				Label: "20261224|需求|broken layout",
				Root:  savedNode{Type: "leaf"},
			}},
		}},
	}
	writeSavedWorkspace(t, home, state)

	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()

	if len(w.idleSessions) != 1 {
		t.Fatalf("idle sessions = %d, want 1", len(w.idleSessions))
	}
	if got := w.idleSessions[0].Session.ID; got != "s-broken" {
		t.Fatalf("idle session = %q, want s-broken", got)
	}
	if got := w.idleSessions[0].ProjectDir; got != dir {
		t.Fatalf("idle project dir = %q, want %q", got, dir)
	}
	_ = os.Getenv
}
