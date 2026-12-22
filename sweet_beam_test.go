package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestSweetAppBeamRidesComposer checks that the working light belongs to the
// Sweet App composer card, not the pane's own border.
func TestSweetAppBeamRidesComposer(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-beam", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true

	view := func(c *ui.Context) {
		tk := themeTokens(c.Theme())
		ui.Column(c).Fill().Children(func() {
			w.sweetAppComposer(c, tk, a, p, w, sweetAppReadingSize, sweetAppReadingFont)
		})
	}
	tester := ui.NewTester(view, 760, 360)
	tester.Frame()
	tester.Advance(700 * time.Millisecond)
	if n := beamColored(tester.Image()); n == 0 {
		t.Fatal("working Sweet App composer has no beam")
	}

	// A resting composer carries no light.
	a.busy = false
	tester = ui.NewTester(view, 760, 360)
	tester.Frame()
	tester.Advance(700 * time.Millisecond)
	if n := beamColored(tester.Image()); n != 0 {
		t.Fatalf("resting Sweet App composer kept %d beam pixels", n)
	}

	// The pane itself does not paint the beam for a Sweet App pane; the
	// composer carries it instead. Terminal panes keep the pane beam.
	p.sweet.busy = true
	if !p.working() {
		t.Fatal("a busy Sweet App pane is not marked working")
	}
	if p.paneBeam() {
		t.Fatal("Sweet App pane still draws the pane beam")
	}
	if !(&pane{}).paneBeam() {
		// An idle terminal pane is not working, so its paneBeam is false too.
		// Check a working terminal pane instead.
		term := &pane{outAt: time.Now(), activity: &agentActivity{State: activityWorking}}
		if !term.paneBeam() {
			t.Fatal("a working terminal pane lost its pane beam")
		}
	}
}
