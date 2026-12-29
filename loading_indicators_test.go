package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func countProgressIndicators(tester *ui.Tester) int {
	n := 0
	for _, a := range tester.AccessAll() {
		if a.Role == ui.RoleProgress {
			n++
		}
	}
	return n
}

// TestLoadingIndicatorsRender: the loading marks from main are all there and
// paint: the worktree check's spinner in the pane, and the working spinner
// in the sidebar row.
func TestLoadingIndicatorsRender(t *testing.T) {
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
	if n := countProgressIndicators(tester); n == 0 {
		t.Fatal("no progress indicator while the worktree check is pending")
	}
	p.worktreePending.Store(false)
	w.invalidateLayout()
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	p.sweet.busy = true
	w.invalidate()
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	if n := countProgressIndicators(tester); n == 0 {
		t.Fatal("no progress indicator while the Sweet App pane is working")
	}
}
