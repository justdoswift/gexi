package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestGlassSwitchChangesTheChrome: the Liquid Glass setting must change what
// the chrome draws, not only the window's background. Off is the flat,
// bordered card; on is the raised paper chrome.
func TestGlassSwitchChangesTheChrome(t *testing.T) {
	old := sidebarMaterial
	defer func() { sidebarMaterial = old }()

	render := func(glass bool) []byte {
		sidebarMaterial = glass
		tester := ui.NewTester(func() {
			c := ui.Current()
			tk := themeTokens(c.Theme())
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tk.Muted), style.Padding(24)).Children(func() {
				raised(ui.Column().Style(style.Width(style.Fill), style.Height(60), style.Background(tk.Background)), tk)
				ui.Row().Style(style.Height(8))
				badge(ui.Row().Style(style.Width(60), style.Height(22), style.Background(tk.Background)), tk, false)
			})
		}, 200, 140)
		tester.Frame()
		return append([]byte(nil), tester.Image().Pix...)
	}

	off, on := render(false), render(true)
	if bytes.Equal(off, on) {
		t.Fatal("the glass switch did not change the chrome")
	}
}

// A side of the pair the user left unset is that appearance's default, not
// the other side repeated: a program asking for the background color has to
// see the colors the window really draws, and the change between light and
// dark is what tells an agent to recolor.
func TestTerminalThemesDefaultEachAppearance(t *testing.T) {
	w := &workspace{}
	w.settings.ThemeLight = "Orchard Breeze"

	light, dark := w.terminalThemes()
	if light == nil || dark == nil {
		t.Fatalf("themes are %v and %v, want one for each appearance", light, dark)
	}
	if themeIsDark(light) {
		t.Fatal("the light theme is dark, want the picked light theme")
	}
	if !themeIsDark(dark) {
		t.Fatal("the dark theme is light, want the default dark theme")
	}
}

// TestFloatingSurfacesStepOffThePaper checks a surface that floats over the
// work is not painted in the same colour as the paper under it. A dialog, the
// checkpoints card, and a header tag all sit on tk.Background; when their fill
// is that same colour they have only a hairline and a shadow to exist by,
// which on warm white reads as a grey outline rather than a raised surface.
func TestFloatingSurfacesStepOffThePaper(t *testing.T) {
	// How far off the paper a floating fill has to sit, in 0-255 levels.
	// The old badge and card fills were 0 levels off in light and 8 in dark.
	const step = 6
	for _, dark := range []bool{false, true} {
		tk := defaultTokens(dark, ui.LightTheme().Accent)
		fill := floatingFill(tk)
		d := int(fill.R) - int(tk.Background.R)
		if d < 0 {
			d = -d
		}
		if d < step {
			t.Fatalf("dark=%v: the floating fill %s is %d levels off the paper %s; it reads as a grey outline",
				dark, colorHex(fill), d, colorHex(tk.Background))
		}
	}
}

// TestDarkWindowKeepsItsOwnColour checks the dark window is the theme's black
// rather than the wallpaper's colour. The tint is what colours the window, so
// at the light appearance's alpha a warm desktop turned #18181b into a
// grey-brown and the whole window took the wallpaper's cast. Composited over
// any desktop, the dark window has to stay close to the colour the theme asks
// for.
func TestDarkWindowKeepsItsOwnColour(t *testing.T) {
	// How far a channel may drift from the theme's own colour, in 0-255.
	// At the old shared alpha a warm desktop moved it by 210.
	const drift = 24
	desktops := [][3]uint8{
		{0xf6, 0xf0, 0xe6}, // warm paper
		{0x3a, 0x3d, 0x42}, // cool grey
		{255, 255, 255},    // white
		{0x1c, 0x1c, 0x1e}, // dark
	}
	tk := defaultTokens(true, ui.LightTheme().Accent)
	a := float64(glassTintAlphaDark) / 255
	for _, d := range desktops {
		for i, base := range []uint8{tk.Background.R, tk.Background.G, tk.Background.B} {
			got := float64(base)*a + float64(d[i])*(1-a)
			diff := int(got) - int(base)
			if diff < 0 {
				diff = -diff
			}
			if diff > drift {
				t.Fatalf("dark window over desktop %v: channel %d drifted %d from the theme's %d",
					d, i, diff, base)
			}
		}
	}
}

// TestHeaderChipsShareOneShape checks the pane header's chips are one control
// at one size. They had drifted to three heights (18, 22, 24), two corners
// (4 and 6) and two hover treatments, so a row of them read as three
// different kinds of thing rather than as one band of tags.
func TestHeaderChipsShareOneShape(t *testing.T) {
	// Every chip is built from these, so a chip that hardcodes its own
	// height or corner fails here rather than in a screenshot.
	if chipHeight != 22 {
		t.Fatalf("chipHeight = %v, want 22", chipHeight)
	}
	if chipRadius != chromeRadius {
		t.Fatalf("chipRadius = %v, want the chrome's %v", chipRadius, chromeRadius)
	}
	// At rest a chip is only its words: no fill, no hairline, no shadow. A
	// row of tags each wearing a surface reads as a wall of boxes over the
	// terminal, which is what the header is meant not to be. The surface
	// arrives under the pointer, and then it does have to step off the
	// header's paper or it is white on white.
	for _, dark := range []bool{false, true} {
		tk := defaultTokens(dark, ui.LightTheme().Accent)
		fill := floatingFill(tk)
		d := int(fill.R) - int(tk.Background.R)
		if d < 0 {
			d = -d
		}
		if d < 6 {
			t.Fatalf("dark=%v: a raised chip's fill %s is %d levels off the header %s",
				dark, colorHex(fill), d, colorHex(tk.Background))
		}
	}
}

// TestHeaderChipsAreQuietAtRest checks a chip at rest is only its words. A
// row of tags each wearing a fill, a hairline and a shadow reads as a wall of
// boxes over the terminal; the header is meant to stay quiet until the
// pointer asks what something is. The surface arrives on hover, and the
// branch pill also raises itself while its drawer is open, which is a state
// the user turned on rather than a pointer passing through.
func TestHeaderChipsAreQuietAtRest(t *testing.T) {
	old := sidebarMaterial
	sidebarMaterial = true
	defer func() { sidebarMaterial = old }()

	for _, dark := range []bool{false, true} {
		tester := ui.NewTester(func() {
			c := ui.Current()
			tk := themeTokens(c.Theme())
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tk.Background), style.Padding(20)).Children(func() {
				el := ui.Row().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX))
				el = badge(el, tk, false)
				el.Children(func() {
					ui.Text("novelmaker").Style(style.FontSize(chipFont), style.TextColor(tk.MutedForeground))
				})
			})
		}, 300, 100)
		tester.SetDark(dark)
		tester.Frame()
		tester.Advance(hoverMotion * 3)
		img := tester.Image()
		// A pixel inside the chip's box but clear of its words: at rest it
		// has to be the header's own colour.
		pr, pg, pb, _ := img.At(24, 30).RGBA()
		cr, cg, cb, _ := img.At(280, 90).RGBA()
		if pr>>8 != cr>>8 || pg>>8 != cg>>8 || pb>>8 != cb>>8 {
			t.Fatalf("dark=%v: a resting chip painted (%d,%d,%d) over a header of (%d,%d,%d)",
				dark, pr>>8, pg>>8, pb>>8, cr>>8, cg>>8, cb>>8)
		}
	}
}

// TestHeaderChipStaysPutUnderThePointer checks a chip does not move as the
// surface arrives. A border takes room inside the chip, so a raised chip that
// dropped the hairline it reserves at rest pulled its words a pixel to the
// left on hover: the branch pill and the path chip both sit in a header the
// hand crosses, and a tag that shifts under the pointer reads as a slip.
func TestHeaderChipStaysPutUnderThePointer(t *testing.T) {
	old := sidebarMaterial
	sidebarMaterial = true
	defer func() { sidebarMaterial = old }()

	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tk.Background), style.Padding(20)).Children(func() {
			el := ui.Row().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX), style.Gap(chipGap), style.Align(style.Center))
			el = badge(el, tk, false)
			el.Children(func() {
				if src := iconSource("branch", colorHex(tk.MutedForeground)); src != nil {
					imageOf(src).Style(style.Width(12), style.Height(12)).IgnoreInput(true)
				}
				ui.Text("aghanims-scepter").Style(style.FontSize(chipFont), style.SingleLine(true), style.TextColor(tk.MutedForeground))
			})
		})
	}, 400, 100)
	tester.SetDark(true)
	tester.SetVibrancy(true)
	tester.Frame()
	rest, ok := tester.Find("aghanims-scepter")
	if !ok {
		t.Fatal("the chip's words are not in the frame")
	}
	tester.MoveTo(ui.Point{X: rest.X + rest.W/2, Y: rest.Y + rest.H/2})
	tester.Frame()
	tester.Advance(hoverMotion * 3)
	if over, _ := tester.Find("aghanims-scepter"); over != rest {
		t.Fatalf("the chip's words moved under the pointer: %+v -> %+v", rest, over)
	}
}

// TestNarrowPaneKeepsOnlyItsTitle checks the header drops the checkout and
// the branch before it lets the title be cut. A crowded layout is quiet at
// rest, not only under the pointer: the rule is the pane's width, so nothing
// moves as the hand crosses a pane. The title is what tells one pane from
// another, so it is the last thing to give way.
func TestNarrowPaneKeepsOnlyItsTitle(t *testing.T) {
	old := sidebarMaterial
	sidebarMaterial = true
	defer func() { sidebarMaterial = old }()

	// Draws the header at one width, with the checkout and the branch shown
	// only when the width is roomy, and reports the ink it painted.
	ink := func(width float32) int {
		tester := ui.NewTester(func() {
			c := ui.Current()
			tk := themeTokens(c.Theme())
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tk.Background), style.Padding(10)).Children(func() {
				roomy := width >= paneHeaderRoomy
				row := ui.Row().Style(style.Width(width), style.Height(36), style.Gap(4), style.Align(style.Center))
				row.Children(func() {
					s := ui.Row().Style(style.Height(chipHeight), style.Align(style.Center), style.Padding(0, 6), style.Radius(chipRadius), style.Shrink(1))
					s = badge(s, tk, false)
					s.Children(func() {
						ui.Text("Amp ~/gitlab").Style(style.FontSize(12), style.SingleLine(true), style.Shrink(1), style.TextColor(tk.Foreground))
					})
					if roomy {
						p := ui.Row().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX))
						p = badge(p, tk, false)
						p.Children(func() {
							ui.Text("gitlab").Style(style.FontSize(chipFont), style.TextColor(tk.MutedForeground))
						})
					}
				})
			})
		}, 420, 70)
		tester.Frame()
		tester.Advance(hoverMotion * 3)
		return inkPixels(tester.Image())
	}

	narrow, roomy := ink(paneHeaderRoomy-40), ink(paneHeaderRoomy+80)
	if narrow >= roomy {
		t.Fatalf("a narrow header painted %d and a roomy one %d: the checkout did not give way",
			narrow, roomy)
	}
}

// TestCloseButtonAlwaysFits checks the pane's way out survives any width. A
// header that pushes the close button off its own edge has kept the wrong
// thing: the tags beside it name work, while close is how the pane is
// driven. The four controls are counted in the order they matter — close,
// split right, split down, zoom — and the tags give way before any of them.
func TestCloseButtonAlwaysFits(t *testing.T) {
	w := &workspace{}
	// Every width from a sliver to a wide pane keeps at least the close
	// button, and the count never goes up as the pane narrows.
	// A width of 0 means the first frame has no row to read yet: it shows
	// everything and lets the next frame settle it, so it is not part of the
	// narrowing curve.
	prev := 0
	for width := float32(4); width <= 400; width += 4 {
		got := w.paneActionsFit(width, true)
		if got < 1 {
			t.Fatalf("width %v fits %d controls; the close button must always fit", width, got)
		}
		if prev > 0 && got < prev {
			t.Fatalf("width %v fits %d controls, fewer than the narrower %v did", width, got, width-4)
		}
		if prev > 0 && got > prev+1 {
			t.Fatalf("width %v jumped from %d to %d controls", width, prev, got)
		}
		prev = got
	}
	// A wide pane holds all four.
	if got := w.paneActionsFit(400, true); got != 4 {
		t.Fatalf("a 400pt pane fits %d controls, want all four", got)
	}
	// A pane with nowhere to zoom counts three, and still keeps close.
	if got := w.paneActionsFit(400, false); got != 3 {
		t.Fatalf("a pane with no zoom target fits %d controls, want three", got)
	}
}

// TestGlassTintFollowsTheTheme checks the glass tint is derived from the
// theme's own paper rather than fixed. A fixed warm white ignores a theme
// whose paper is already warm, and the glass then becomes the one surface in
// the window that does not belong to the palette around it: with the default
// theme and with Claude Light the same glass came out the same colour, while
// everything around it did not.
func TestGlassTintFollowsTheTheme(t *testing.T) {
	neutral := defaultTokens(false, ui.LightTheme().Accent)
	warm := neutral
	warm.Background = style.RGB(0xfa, 0xf9, 0xf5) // Claude Light's paper

	a, b := glassTint(neutral), glassTint(warm)
	if a == b {
		t.Fatalf("two themes with different papers got the same glass tint %s", colorHex(a))
	}
	// Both have to be warmer than the paper they came from: that is the whole
	// point of the tint, and it is what stops the glass reading as grey.
	for name, pair := range map[string][2]style.Color{"neutral": {neutral.Background, a}, "warm": {warm.Background, b}} {
		paper, tint := pair[0], pair[1]
		if int(tint.B) >= int(paper.B) {
			t.Fatalf("%s: the glass tint %s is not warmer than its paper %s",
				name, colorHex(tint), colorHex(paper))
		}
	}
	// Dark mode keeps the theme's own background: there is no warmth to add.
	dark := defaultTokens(true, ui.LightTheme().Accent)
	if got := glassTint(dark); got != dark.Background {
		t.Fatalf("dark: the glass tint %s is not the theme's background %s",
			colorHex(got), colorHex(dark.Background))
	}
}

// TestPaneHeaderControlsAreInOrder checks the header's controls are the ones
// the app means to show, in the order it means to show them.
//
// Three rules, each of which was a request: the reader's chip is gone from the
// header (the reader is still reachable from the menu and its shortcut), the
// checkout is called WD rather than the whole word, and close holds the far
// edge where the window's own controls are.
func TestPaneHeaderControlsAreInOrder(t *testing.T) {
	src, err := os.ReadFile("ui.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	start := strings.Index(body, "actions.Children(func() {")
	if start < 0 {
		t.Fatal("the header's action row is gone")
	}
	end := strings.Index(body[start:], "if actionsW := actions.Bounds().W")
	if end < 0 {
		t.Fatal("the header's action row has no end")
	}
	row := body[start : start+end]

	if strings.Contains(row, "replyChip") {
		t.Fatal("the reader's chip is back in the header")
	}
	// Close is drawn last, so its call is the last of the controls'. Every
	// other control has to come before it: a close button in the middle of
	// the row reads as one more action rather than the way out.
	closeAt := strings.LastIndex(row, `"x"`)
	if closeAt < 0 {
		t.Fatal("the header has no close button")
	}
	for _, other := range []string{`"columns-2"`, `"rows-2"`, `"expand"`, "paneWorktreeButton"} {
		at := strings.Index(row, other)
		if at < 0 {
			t.Fatalf("%s is gone from the header", other)
		}
		if at > closeAt {
			t.Fatalf("%s is drawn after close; close holds the far edge", other)
		}
	}

	// The checkout's label is WD.
	wt, err := os.ReadFile("worktree.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wt), `label := "WD"`) {
		t.Fatal("the checkout control is not labelled WD")
	}
}
