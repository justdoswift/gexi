package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSweetAppInputUsesSystemFont(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	caretX := func(draft string) float32 {
		w := &workspace{settings: defaultSettings()}
		w.settings.TerminalFontSize = 16
		p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
		p.sweet = newSweetApp(w, p)
		p.sweet.started = true
		p.sweet.draft = draft
		w.FocusedPane = p.ID
		p.sweet.wantFocus = true
		tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
		tester.Frame()
		caret, ok := tester.TextCaret()
		if !ok {
			t.Fatalf("input caret missing for %q", draft)
		}
		return caret.X
	}
	narrow, wide := caretX("iiii"), caretX("MMMM")
	if wide-narrow < 20 {
		t.Fatalf("input text is not the proportional system font: iiii x=%.1f MMMM x=%.1f", narrow, wide)
	}
}

func TestSweetAppModelPickerThinkingRowFrozenBottom(t *testing.T) {
	old := sidebarMaterial
	sidebarMaterial = true
	defer func() { sidebarMaterial = old }()
	t.Setenv("GEXI_HOME", t.TempDir())
	build := func(liquidOn bool) *ui.Tester {
		w := &workspace{settings: defaultSettings()}
		p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
		p.sweet = newSweetApp(w, p)
		a := p.sweet
		a.started = true
		a.model = "DeepSeek V4.1"
		a.modelID = "m0"
		a.modelProvider = "prov"
		a.modelOpen = true
		a.thinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
		a.thinkingLevel = "high"
		for i := 0; i < 20; i++ {
			a.models = append(a.models, sweetModel{ID: "m" + string(rune('0'+i/10)) + string(rune('0'+i%10)), Name: "Model " + string(rune('0'+i/10)) + string(rune('0'+i%10)), Provider: "prov"})
		}
		w.FocusedPane = p.ID
		tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
		tester.SetVibrancy(liquidOn)
		tester.Frame()
		tester.Frame()
		return tester
	}

	tester := build(true)
	title, titleOK := tester.Find("思考强度")
	high, highOK := tester.Find("高")
	first, firstOK := tester.Find("Model 00")
	if !titleOK || !highOK || !firstOK {
		t.Fatalf("picker parts missing: title=%v high=%v first=%v texts=%q", titleOK, highOK, firstOK, tester.Texts())
	}
	if title.Y+title.H/2 <= high.Y || title.Y+title.H/2 >= high.Y+high.H {
		t.Fatalf("thinking title and selected level are not on one row: title=%+v high=%+v", title, high)
	}
	if high.X <= title.X {
		t.Fatalf("thinking options are not beside the title: title=%.1f high=%.1f", title.X, high.X)
	}
	if title.Y <= first.Y+first.H {
		t.Fatalf("thinking row is not at the bottom below models: title=%.1f model=%.1f..%.1f", title.Y, first.Y, first.Y+first.H)
	}

	tester.Scroll(first.X+first.W/2, first.Y+first.H/2, 0, 600)
	tester.Frame()
	tester.Frame()
	titleAfter, _ := tester.Find("思考强度")
	highAfter, _ := tester.Find("高")
	last, lastOK := tester.Find("Model 19")
	if !lastOK || last.H <= 0 {
		t.Fatalf("scrolling the model list did not reach Model 19: %+v ok=%v", last, lastOK)
	}
	if math.Abs(float64(titleAfter.Y-title.Y)) > 0.5 || math.Abs(float64(highAfter.Y-high.Y)) > 0.5 {
		t.Fatalf("thinking row moved with the model scroll: title %.1f->%.1f high %.1f->%.1f", title.Y, titleAfter.Y, high.Y, highAfter.Y)
	}

	plainHigh, ok := build(false).Find("高")
	if !ok {
		t.Fatal("selected level missing with liquid off")
	}
	plain := build(false)
	plainHigh, _ = plain.Find("高")
	px, py := int(plainHigh.X)+4, int(math.Round(float64(plainHigh.Y+plainHigh.H/2)))
	pr, pg, pb, _ := plain.Image().At(px, py).RGBA()
	// The selected level wears the card's ink, not the system accent: near
	// black on the light card, near white on the dark one.
	if math.Abs(float64(pb)-float64(pr)) > 2600 || math.Abs(float64(pb)-float64(pg)) > 2600 {
		t.Fatalf("liquid-off selected background is not neutral ink: r=%d g=%d b=%d", pr>>8, pg>>8, pb>>8)
	}
	if pb>>8 > 0x60 {
		t.Fatalf("liquid-off selected background is not the dark ink: r=%d g=%d b=%d", pr>>8, pg>>8, pb>>8)
	}

	liquidHigh, ok := tester.Find("高")
	if !ok {
		t.Fatal("selected level missing with liquid on")
	}
	lx, ly := int(liquidHigh.X)+4, int(math.Round(float64(liquidHigh.Y+liquidHigh.H/2)))
	lr, lg, lb, _ := tester.Image().At(lx, ly).RGBA()
	if lr>>8 == pr>>8 && lg>>8 == pg>>8 && lb>>8 == pb>>8 {
		t.Fatalf("liquid selected background is still the flat accent at (%d,%d)", lx, ly)
	}
	if lb > lr+8000 && lb > lg+8000 {
		t.Fatalf("liquid selected background is still saturated blue: r=%d g=%d b=%d", lr>>8, lg>>8, lb>>8)
	}
}
