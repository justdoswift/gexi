package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func entryWorkspace(t *testing.T, dir string, sweet bool) (*workspace, *pane) {
	t.Helper()
	w := &workspace{settings: defaultSettings(), collapsed: map[string]bool{}, gitInfo: map[string]gitSummary{}, gitBusy: map[string]bool{}, gitGen: map[string]int{}, prHosts: map[string]bool{}}
	var p *pane
	if sweet {
		p = newSweetAppPane(w, "", dir)
		p.sweet.started = true
		p.sweet.rpc = &piClient{}
	} else {
		p = &pane{ID: "p1", initialDir: dir, ws: w}
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	pr := &project{ID: "pr", Dir: dir, Sessions: []*session{s}}
	w.Projects = []*project{pr}
	w.SelectedSession = "s"
	w.FocusedPane = p.ID
	return w, p
}

// settle frames until no transition is moving (up to limit).
func settleFrames(tester *ui.Tester, limit int) {
	for i := 0; i < limit; i++ {
		tester.Frame()
	}
}

// The canvas is remade by ui.Dynamic on every layout change. A pane or stage
// whose Enter style is unconditional replays its arrival on each remake,
// which is the flash when a new Sweet App session opens and its background
// worktree check clears worktreePending.
func TestPaneDoesNotReplayEntryOnRepaint(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w, _ := entryWorkspace(t, t.TempDir(), false)
	tester := ui.NewTester(w.chromeView, 900, 700)
	settleFrames(tester, 150)
	if tester.Animating() {
		t.Fatal("settled terminal pane should not be animating")
	}
	w.invalidate()
	tester.Frame()
	if tester.Animating() {
		t.Fatal("invalidate replayed the pane's entry")
	}
	w.invalidateLayout()
	tester.Frame()
	if tester.Animating() {
		t.Fatal("invalidateLayout replayed the pane or stage entry")
	}
}

func TestSweetAppDoesNotReplayEntryOnRepaint(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w, _ := entryWorkspace(t, t.TempDir(), true)
	tester := ui.NewTester(w.chromeView, 900, 700)
	settleFrames(tester, 150)
	if tester.Animating() {
		t.Fatal("settled Sweet App pane should not be animating")
	}
	w.invalidate()
	tester.Frame()
	if tester.Animating() {
		t.Fatal("invalidate replayed the Sweet App entry")
	}
	settleFrames(tester, 150)
	w.invalidateLayout()
	tester.Frame()
	if tester.Animating() {
		t.Fatal("invalidateLayout replayed the Sweet App entry")
	}
}

// Switching sessions still plays the stage entry once.
func TestSessionSwitchStillPlaysStageEntry(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w, p := entryWorkspace(t, t.TempDir(), false)
	p2 := &pane{ID: "p2", initialDir: p.initialDir, ws: w}
	s2 := &session{ID: "s2", Root: leaf(p2), lastActive: time.Now()}
	w.Projects[0].Sessions = append(w.Projects[0].Sessions, s2)
	tester := ui.NewTester(w.chromeView, 900, 700)
	settleFrames(tester, 150)
	if tester.Animating() {
		t.Fatal("settled workspace should not be animating")
	}
	w.selectSession("s2")
	tester.Frame()
	if !tester.Animating() {
		t.Fatal("switching sessions did not play the stage entry")
	}
}

// Closing a pane still fades out.
func TestClosingPaneStillFades(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w, p := entryWorkspace(t, t.TempDir(), false)
	tester := ui.NewTester(w.chromeView, 900, 700)
	settleFrames(tester, 150)
	w.requestClose(p)
	tester.Frame()
	if !tester.Animating() {
		t.Fatal("closing pane did not fade")
	}
}
