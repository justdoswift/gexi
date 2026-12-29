package main

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestHaloEffectLastsItsDuration covers when the sweep is on: nothing at
// rest, the full second after a task ends, and the shorter fade the desktop
// asks for when it asks for less motion.
func TestHaloEffectLastsItsDuration(t *testing.T) {
	tk := defaultTokens(false, s.RGB(0xac, 0x46, 0xea))
	p := &pane{}
	var running bool
	var now time.Time
	tt := ui.NewTester(func() {
		ui.OnFrame(func(f ui.Frame) bool {
			now = f.Now
			running = p.haloEffect(tk) != nil
			return true
		})
	}, 20, 20)

	tt.Frame()
	if running {
		t.Fatal("a pane that has not finished anything lit up")
	}

	p.haloStart = now
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if !running {
		t.Fatal("the sweep was gone halfway through its second")
	}
	tt.Advance(600 * time.Millisecond)
	if running || !p.haloStart.IsZero() {
		t.Fatal("the sweep outlived its second")
	}

	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	p.haloStart = now
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !running {
		t.Fatal("the still light was gone halfway through its 600ms")
	}
	tt.Advance(400 * time.Millisecond)
	if running {
		t.Fatal("the still light outlived its 600ms")
	}
}

// TestHaloStaysInsideItsPane draws the effect over one card and checks that
// it changes that card and nothing around it: the chrome beside and below a
// pane never takes the light.
func TestHaloStaysInsideItsPane(t *testing.T) {
	tk := defaultTokens(false, s.RGB(0xac, 0x46, 0xea))
	frame := func(at float32) *image.RGBA {
		view := func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0x08, 0x08, 0x0a)), s.Padding(20)).Children(func() {
				ui.Box().Style(s.Width(300), s.Height(180), s.Background(tk.Background), s.Radius(6), s.Overflow(s.Clip)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Effect(haloAt(at, tk, false)).Children(func() {
						ui.Text("done").Style(s.FontSize(13), s.TextColor(tk.Foreground))
					})
				})
			})
		}
		return ui.NewTester(view, 360, 260).Image()
	}
	rest, lit := frame(0), frame(0.12)
	at := func(img *image.RGBA, x, y int) [4]uint8 {
		o := img.PixOffset(x, y)
		return [4]uint8{img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3]}
	}
	for _, p := range [][2]int{{5, 5}, {350, 250}, {350, 5}, {5, 250}} {
		if at(rest, p[0], p[1]) != at(lit, p[0], p[1]) {
			t.Fatalf("the light reached %v, outside the pane", p)
		}
	}
	if at(rest, 180, 40) == at(lit, 180, 40) {
		t.Fatal("the light did not reach the pane's own top")
	}
}
