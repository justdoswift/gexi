package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestSweetAppComposerHasNoWorkingBeam checks that the Sweet App composer
// no longer draws the working border beam.
func TestSweetAppComposerHasNoWorkingBeam(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-beam", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true

	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			w.sweetAppComposer(tk, a, p, w, sweetAppReadingSize, sweetAppReadingFont)
		})
	}
	tester := ui.NewTester(view, 760, 360)
	tester.Frame()
	tester.Advance(700 * time.Millisecond)
	if n := beamColored(tester.Image()); n != 0 {
		t.Fatalf("working Sweet App composer still has %d beam pixels", n)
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
