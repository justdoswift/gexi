package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestPendingWorktreePaneShowsItsProgramOnceChecked: a new session holds its
// program behind the worktree spinner; when the background check lands, the
// pane has to be drawn again, not stay on the spinner. The pane view is built
// with the split tree, so the callback must bump the layout, not only the
// revision.
func TestPendingWorktreePaneShowsItsProgramOnceChecked(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{settings: defaultSettings(), collapsed: map[string]bool{}, gitInfo: map[string]gitSummary{}, gitBusy: map[string]bool{}, gitGen: map[string]int{}, prHosts: map[string]bool{}}
	p := newSweetAppPane(w, "", dir)
	p.sweet.started = true
	p.sweet.rpc = &piClient{}
	p.worktreePending.Store(true)
	p.dormant = true
	pr := &project{ID: "pr", Dir: dir}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	pr.Sessions = []*session{s}
	w.Projects = []*project{pr}
	w.SelectedSession = "s"
	w.FocusedPane = p.ID
	tester := ui.NewTester(w.chromeView, 900, 700)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find(locales.SweetAppInfo()); ok {
		t.Fatal("composer drawn while worktree pending")
	}
	p.worktreePending.Store(false)
	w.invalidateLayout()
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	if _, ok := tester.Find(locales.SweetAppInfo()); !ok {
		t.Fatalf("composer did not appear after pending cleared; texts=%q", tester.Texts())
	}
}
