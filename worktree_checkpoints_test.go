package main

import (
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestWorktreeCheckpointsRevealStagesInOrder checks a running pull request
// states the stages it has reached, adding one line at a time, and leaves the
// counter out of the card.
func TestWorktreeCheckpointsRevealStagesInOrder(t *testing.T) {
	p := &pane{Worktree: &paneWorktree{
		Path: t.TempDir(), Branch: "weaver", Base: "main",
		busy:      worktreeBusyPR,
		busySteps: []worktreeStep{stepCommit, stepWritePR, stepPush, stepCreatePR, stepReadPR},
		busyAt:    stepPush,
	}}
	w := &workspace{}
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
			w.worktreeCheckpoints(tk, p)
		})
	}
	tester := ui.NewTester(view, 480, 300)
	tester.Frame()
	want := []string{
		locales.WorktreePROpening(),
		locales.WorktreeStepCommit(),
		locales.WorktreeStepWritePR(),
		locales.WorktreeStepPush(),
	}
	for _, label := range want {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("the checkpoint %q is not drawn; texts: %v", label, tester.Texts())
		}
	}
	for _, label := range []string{locales.WorktreeStepCreatePR(), locales.WorktreeStepReadPR()} {
		if _, ok := tester.Find(label); ok {
			t.Fatalf("a stage not reached yet is drawn: %q; texts: %v", label, tester.Texts())
		}
	}
	if _, ok := tester.Find("3/5"); ok {
		t.Fatalf("the card still counts its stages; texts: %v", tester.Texts())
	}

	p.Worktree.busyAt = stepReadPR
	w.invalidate()
	tester.Frame()
	for _, label := range []string{locales.WorktreeStepCreatePR(), locales.WorktreeStepReadPR()} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("the reached stage %q is not drawn; texts: %v", label, tester.Texts())
		}
	}
	if _, ok := tester.Find("5/5"); ok {
		t.Fatalf("the card still counts its stages; texts: %v", tester.Texts())
	}

	// The card belongs to the operation: once it ends, nothing is left
	// over the terminal.
	p.Worktree.busy = ""
	w.invalidate()
	tester.Frame()
	if _, ok := tester.Find(locales.WorktreeStepCommit()); ok {
		t.Fatalf("an idle checkout still draws its checkpoints; texts: %v", tester.Texts())
	}
}

// inkPixels counts what the card draws over the page: the card's own fill is
// the page's colour, so this is its rim, lift and words. A card or a stage
// that is still faded in shows little of it, in either theme.
func inkPixels(img *image.RGBA) int {
	back := img.At(1, 1)
	br, bg, bb, _ := back.RGBA()
	n := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			if absDiff(r, br) > 1200 || absDiff(g, bg) > 1200 || absDiff(b, bb) > 1200 {
				n++
			}
		}
	}
	return n
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestWorktreeCheckpointsAnimateIn checks the card and each stage it gains
// arrive with motion: a merge can start the moment the menu closes, and a
// panel that pops into its corner, or a list that jumps a line taller, reads
// as a redraw rather than as work beginning.
func TestWorktreeCheckpointsAnimateIn(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	p := &pane{Worktree: &paneWorktree{
		Path: t.TempDir(), Branch: "weaver", Base: "main",
	}}
	w := &workspace{}
	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
			w.worktreeCheckpoints(tk, p)
		})
	}, 480, 300)

	// The screen is already there when the operation starts, so the card
	// enters the existing page rather than arriving with it.
	tester.Frame()
	p.Worktree.busy = worktreeBusyMerge
	p.Worktree.busySteps = []worktreeStep{stepMergePR, stepSyncBase}
	p.Worktree.busyAt = stepMergePR
	w.invalidate()

	// The first frame is the card partway into its entrance: still faded.
	tester.Frame()
	first := inkPixels(tester.Image())
	tester.Advance(checkpointMotion / 2)
	mid := inkPixels(tester.Image())
	tester.Advance(checkpointMotion)
	settled := inkPixels(tester.Image())
	if settled == 0 {
		t.Fatal("the card never drew")
	}
	if mid <= first || mid > settled {
		t.Fatalf("the card has no fade: first %d, mid %d, settled %d", first, mid, settled)
	}

	// A stage reached later rises into its line the same way, and the card
	// is a line taller once it has.
	p.Worktree.busyAt = stepSyncBase
	w.invalidate()
	tester.Frame()
	arriving := inkPixels(tester.Image())
	tester.Advance(checkpointMotion)
	arrived := inkPixels(tester.Image())
	if arriving >= arrived {
		t.Fatalf("the new stage is drawn at full strength on its first frame: %d then %d", arriving, arrived)
	}
	if arrived <= settled {
		t.Fatalf("the new stage never drew: settled %d, arrived %d", settled, arrived)
	}
	if !tester.HasText(locales.WorktreeStepSyncBase("main")) {
		t.Fatalf("the new stage is not drawn; texts %q", tester.Texts())
	}

	// The card leaves with a copy of itself still on screen, so the last
	// stage stays readable as the operation ends instead of vanishing in the
	// frame the busy flag clears.
	p.Worktree.busy = ""
	w.invalidate()
	tester.Frame()
	if inkPixels(tester.Image()) == 0 {
		t.Fatal("the card vanished in the frame the operation ended")
	}
	tester.Advance(checkpointMotion)
	if got := inkPixels(tester.Image()); got != 0 {
		t.Fatalf("the card is still drawn after its exit: %d pixels", got)
	}
}

// TestWorktreeCheckpointDotSitsOnItsLine checks the stage's dot is centred on
// the words of its line. A line of text keeps more room below its glyphs than
// above them, so a dot centred on the line's box draws high beside them.
func TestWorktreeCheckpointDotSitsOnItsLine(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	p := &pane{Worktree: &paneWorktree{
		Path: t.TempDir(), Branch: "weaver", Base: "main",
		busy:      worktreeBusyMerge,
		busySteps: []worktreeStep{stepMergePR},
		busyAt:    stepMergePR,
	}}
	w := &workspace{}
	var accent s.Color
	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		accent = tk.SystemAccent
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
			w.worktreeCheckpoints(tk, p)
		})
	}, 480, 300)
	tester.Frame()
	tester.Advance(checkpointMotion)
	img := tester.Image()

	label, ok := tester.Find(locales.WorktreeStepMergePR())
	if !ok {
		t.Fatalf("the stage is not drawn; texts %v", tester.Texts())
	}
	// The dot is the accent at full strength; the rail behind it is the
	// same colour, faded, so only the dot matches this closely.
	ar, ag, ab := uint32(accent.R)*257, uint32(accent.G)*257, uint32(accent.B)*257
	dotTop, dotBottom := 1<<30, -1
	inkTop, inkBottom := 1<<30, -1
	for y := int(label.Y); y < int(label.Y+label.H); y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		for x := 0; x < img.Bounds().Dx(); x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			if absDiff(r, ar) < 600 && absDiff(g, ag) < 600 && absDiff(b, ab) < 600 {
				if y < dotTop {
					dotTop = y
				}
				if y > dotBottom {
					dotBottom = y
				}
				continue
			}
			// The words are drawn in the page's text colour: take
			// everything of it that is not the card's own fill.
			if float32(x) < label.X || float32(x) > label.X+label.W {
				continue
			}
			br, bg, bb, _ := img.At(1, 1).RGBA()
			if absDiff(r, br) > 3000 || absDiff(g, bg) > 3000 || absDiff(b, bb) > 3000 {
				if y < inkTop {
					inkTop = y
				}
				if y > inkBottom {
					inkBottom = y
				}
			}
		}
	}
	if dotBottom < dotTop || inkBottom < inkTop {
		t.Fatalf("nothing to measure: dot %d..%d, ink %d..%d", dotTop, dotBottom, inkTop, inkBottom)
	}
	dotMid := float32(dotTop+dotBottom) / 2
	inkMid := float32(inkTop+inkBottom) / 2
	if d := dotMid - inkMid; d > 1.5 || d < -1.5 {
		t.Fatalf("the dot is %.1f px off its line: dot %d..%d, ink %d..%d",
			d, dotTop, dotBottom, inkTop, inkBottom)
	}
}
