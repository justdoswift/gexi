package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Streamed text should reach the screen at close to the TUI's pace: small
// deltas almost at once, and a large burst within a few frames instead of
// the old 250ms/240-rune-per-second crawl.
func TestSweetAppStreamRevealCatchup(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	for _, tc := range []struct {
		runes     int
		maxFrames int
	}{
		{32, 2},
		{256, 5},
		{4096, 5},
		{50000, 5},
	} {
		a := &sweetApp{}
		src := strings.Repeat("字", tc.runes)
		var shown int
		tester := ui.NewTester(func() {
			ui.Dynamic(func() {
				a.transcriptSignal().Get()
				s, _ := a.revealStreamText(src)
				shown = len(s)
			})
		}, 500, 200)
		tester.Frame()
		frames := 0
		for shown < len(src) && frames < 200 {
			tester.Advance(16 * time.Millisecond)
			tester.Frame()
			frames++
		}
		if shown != len(src) {
			t.Fatalf("%d runes: reveal stopped at %d/%d bytes", tc.runes, shown, len(src))
		}
		if frames > tc.maxFrames {
			t.Fatalf("%d runes: reveal took %d frames (%v), want <= %d", tc.runes, frames,
				time.Duration(frames)*16*time.Millisecond, tc.maxFrames)
		}
	}
}
