package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestNewSweetAppSessionIsDrawn: a new Sweet App session adds a pane to the
// split tree, and the pane view is built with that tree, so the session has
// to bump the layout, not only the revision.
func TestNewSweetAppSessionIsDrawn(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{settings: defaultSettings(), collapsed: map[string]bool{}, gitInfo: map[string]gitSummary{}, gitBusy: map[string]bool{}, gitGen: map[string]int{}, prHosts: map[string]bool{}}
	pr := &project{ID: "pr", Dir: dir}
	w.Projects = []*project{pr}
	w.newSweetAppSession(pr)
	if len(pr.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(pr.Sessions))
	}
	p := pr.Sessions[0].Root.panes()[0]
	deadline := time.Now().Add(3 * time.Second)
	for p.worktreePending.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	p.sweet.started = true
	p.sweet.rpc = &piClient{}
	tester := ui.NewTester(w.chromeView, 900, 700)
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	if _, ok := tester.Find(locales.SweetAppInfo()); !ok {
		t.Fatalf("new Sweet App session not drawn; texts=%q", tester.Texts())
	}
}
