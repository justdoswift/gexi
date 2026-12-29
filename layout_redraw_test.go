package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestSwapPaneInRedrawsPaneHeaders: swapping two panes changes the split
// tree, and the pane view is built with that tree. Only a layout change
// draws the panes in their new places, so the headers have to move.
func TestSwapPaneInRedrawsPaneHeaders(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{settings: defaultSettings(), collapsed: map[string]bool{}, gitInfo: map[string]gitSummary{}, gitBusy: map[string]bool{}, gitGen: map[string]int{}, prHosts: map[string]bool{}}
	left := newSweetAppPane(w, "left", dir)
	left.Label = "ALPHA"
	left.sweet.started = true
	left.sweet.rpc = &piClient{}
	right := newSweetAppPane(w, "right", dir)
	right.Label = "BETA"
	right.sweet.started = true
	right.sweet.rpc = &piClient{}
	s := &session{ID: "s", Root: &splitNode{axis: axisHorizontal, ratio: 50, first: leaf(left), second: leaf(right)}}
	pr := &project{ID: "pr", Dir: dir, Sessions: []*session{s}}
	w.Projects = []*project{pr}
	w.SelectedSession = "s"
	w.FocusedPane = left.ID
	tester := ui.NewTester(w.chromeView, 900, 700)
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	headerX := func(name string) float32 {
		for _, a := range tester.AccessAll() {
			if a.Name == name && a.Bounds.X > 250 {
				return a.Bounds.X
			}
		}
		return 0
	}
	before := headerX("ALPHA")
	if before == 0 {
		t.Fatalf("ALPHA header not drawn; texts=%q", tester.Texts())
	}
	if !w.swapPaneIn(left, 1, 0) {
		t.Fatal("swap failed")
	}
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	after := headerX("ALPHA")
	if after == 0 || after == before {
		t.Fatalf("ALPHA header did not move after swap: before=%v after=%v", before, after)
	}
}
