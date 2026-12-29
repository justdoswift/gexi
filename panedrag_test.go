package main

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestSwapPaneInTradesNeighbours: the keyboard moves a pane the way a drag
// does, trading it with the nearest pane on that side and leaving it alone
// when there is none.
func TestSwapPaneInTradesNeighbours(t *testing.T) {
	left := &pane{ID: "left"}
	right := &pane{ID: "right"}
	s := &session{ID: "s", Root: &splitNode{
		axis: axisHorizontal, ratio: 50,
		first: leaf(left), second: leaf(right),
	}}
	pr := &project{ID: "pr", Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}}

	if w.swapPaneIn(left, -1, 0) {
		t.Fatal("the left pane found a neighbour to its left")
	}
	if !w.swapPaneIn(left, 1, 0) {
		t.Fatal("the left pane found no neighbour to its right")
	}
	if got := s.Root.panes(); got[0] != right || got[1] != left {
		t.Fatalf("after moving right: %v, %v", got[0].ID, got[1].ID)
	}
	// The pane moved, and kept the focus with it.
	if w.FocusedPane != left.ID {
		t.Fatalf("focused pane = %q, want %q", w.FocusedPane, left.ID)
	}
}

func TestPaneDropPlaceAt(t *testing.T) {
	const w, h = 400, 300
	cases := []struct {
		x, y float32
		want paneDropPlace
	}{
		{20, 150, paneDropLeft},
		{380, 150, paneDropRight},
		{200, 20, paneDropTop},
		{200, 280, paneDropBottom},
		{200, 150, paneDropCenter},
		// In a corner the nearer edge wins.
		{30, 20, paneDropTop},
		{20, 40, paneDropLeft},
		{380, 280, paneDropRight},
		// A corner only splits: the swap is the middle wherever the pane is.
		{150, 120, paneDropCenter},
	}
	for _, c := range cases {
		if got := paneDropPlaceAt(c.x, c.y, w, h); got != c.want {
			t.Errorf("drop at (%.0f, %.0f): got %v, want %v", c.x, c.y, got, c.want)
		}
	}
	if got := paneDropPlaceAt(10, 10, 0, 0); got != paneDropNone {
		t.Errorf("a pane without a box: %v", got)
	}
}

// A dragged title reports the side of the pane it is over, and still knows
// the place when it is let go: the drop frame has no drag left, so the
// pointer, not the drag, tells it.
func TestPaneDropReadsThePointer(t *testing.T) {
	source := &pane{ID: "a"}
	target := &pane{ID: "b"}
	over, atPlace := paneDropNone, paneDropNone
	dropped := 0

	tt := ui.NewTester(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Gap(10)).Children(func() {
			ui.Box().Style(style.Width(80), style.Height(60)).Label("source").Drag(paneMoved{Pane: source})
			paneEl := ui.Box().Style(style.Width(200), style.Height(120)).Label("target")
			paneEl.OnDragMove(func(v paneMoved, at ui.Point) {
				over = dropPlaceOf(paneEl, at, v.Pane, target)
			})
			paneEl.OnDragOver(func(v paneMoved, in bool) {
				if !in {
					over = paneDropNone
				}
			})
			paneEl.OnDrop(func(v paneMoved, at ui.Point) {
				dropped++
				atPlace = dropPlaceOf(paneEl, at, v.Pane, target)
			})
		})
	}, 400, 300)

	src, ok := tt.Find("source")
	if !ok {
		t.Fatal("no source")
	}
	dst, ok := tt.Find("target")
	if !ok {
		t.Fatal("no target")
	}
	tt.Press(ui.Point{X: src.X + 10, Y: src.Y + 10}, 0)
	tt.MoveTo(ui.Point{X: dst.X + dst.W - 20, Y: dst.Y + dst.H/2})
	if over != paneDropRight {
		t.Errorf("over the right edge: %v", over)
	}
	tt.Release(ui.Point{X: dst.X + dst.W - 20, Y: dst.Y + dst.H/2})
	if dropped != 1 || atPlace != paneDropRight {
		t.Errorf("dropped %d times at %v", dropped, atPlace)
	}

	// A drop in the middle swaps, and reads the same side while over it.
	tt.Press(ui.Point{X: src.X + 10, Y: src.Y + 10}, 0)
	tt.MoveTo(ui.Point{X: dst.X + dst.W/2, Y: dst.Y + dst.H/2})
	if over != paneDropCenter {
		t.Errorf("over the middle: %v", over)
	}
	tt.Release(ui.Point{X: dst.X + dst.W/2, Y: dst.Y + dst.H/2})
	if dropped != 2 || atPlace != paneDropCenter {
		t.Errorf("dropped %d times at %v", dropped, atPlace)
	}
}

// The hint covers the half the pane would move to, so the label reads on
// that side, and the pane under it stays the drop target.
func TestPaneDropHintCoversItsSide(t *testing.T) {
	build := func(place paneDropPlace) *ui.Tester {
		return ui.NewTester(func() {
			root := ui.Box().Style(style.Width(400), style.Height(300)).Label("root")
			root.Children(func() { paneDropHint(place, false) })
		}, 400, 300)
	}
	find := func(place paneDropPlace, label string) (ui.Rect, bool) {
		return build(place).Find(label)
	}
	if r, ok := find(paneDropLeft, locales.DropSplitLeft()); !ok || r.X+r.W/2 > 200 {
		t.Errorf("left hint label at %.0f, want the left half", r.X+r.W/2)
	}
	if r, ok := find(paneDropRight, locales.DropSplitRight()); !ok || r.X+r.W/2 < 200 {
		t.Errorf("right hint label at %.0f, want the right half", r.X+r.W/2)
	}
	if r, ok := find(paneDropTop, locales.DropSplitUp()); !ok || r.Y+r.H/2 > 150 {
		t.Errorf("top hint label at %.0f, want the top half", r.Y+r.H/2)
	}
	if r, ok := find(paneDropBottom, locales.DropSplitDown()); !ok || r.Y+r.H/2 < 150 {
		t.Errorf("bottom hint label at %.0f, want the bottom half", r.Y+r.H/2)
	}
	if r, ok := find(paneDropCenter, locales.DropSwapPanes()); !ok || r.X+r.W/2 < 180 || r.X+r.W/2 > 220 || r.Y+r.H/2 < 130 || r.Y+r.H/2 > 170 {
		t.Errorf("swap hint label at (%.0f, %.0f), want the middle", r.X+r.W/2, r.Y+r.H/2)
	}
}

// The hint's border follows the card's rounded corner instead of cutting
// across it, and stays square on the edge it would split along.
func TestPaneDropHintFollowsTheCardCorner(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20)).Children(func() {
			card := ui.Box().Style(style.Width(160), style.Height(120), style.Radius(16), style.Overflow(style.Clip), style.Background(style.RGB(0xff, 0xff, 0xff)), style.BorderWidth(1), style.BorderColor(style.RGB(0xe5, 0xe5, 0xe5)))
			card.Children(func() { paneDropHint(paneDropLeft, true) })
		})
	}, 200, 150)
	img := tt.Image()
	isAccent := func(x, y int) bool {
		r, g, b, _ := img.At(x, y).RGBA()
		return b > 0x8000 && b > r+0x3000 && g < b
	}
	// Outside the card's corner arc, where a square hint would show.
	if isAccent(22, 22) {
		t.Errorf("the hint paints outside the card's corner at (22, 22)")
	}
	// On the hint's top border, away from the corner.
	if !isAccent(60, 21) {
		t.Errorf("the hint's border is missing on its top edge")
	}
}
