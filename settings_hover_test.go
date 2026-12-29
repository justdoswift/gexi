package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// A settings rail row hovered with the system's glass must lose its glass
// capsule when the pointer leaves. The framework removes a native glass with
// its element; a MaterialFunc returning nil left the view in place, so every
// row the pointer crossed kept a capsule for the rest of the window's life.
func TestSettingsSidebarHoverGlassGoesAway(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	old := sidebarMaterial
	sidebarMaterial = true
	defer func() { sidebarMaterial = old }()
	oldGlass := settingsGlass.Peek()
	defer settingsGlass.Set(oldGlass)

	w := &workspace{settingsTab: settingsThemes, settings: defaultSettings()}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.SetDark(true)
	tester.SetVibrancy(true)
	tester.SetNativeGlass(true)
	// liquid() reads Vibrancy untracked, so make the view again now that the
	// window shows its material, as a real window does when it is opened.
	settingsGlass.Set(!oldGlass)
	settingsGlass.Set(oldGlass)
	tester.Frame()
	tester.Frame()

	r, ok := tester.Find(locales.SettingsWorktrees())
	if !ok {
		t.Fatalf("settings rail row not found: %q", tester.Texts())
	}
	x, y := 170, int(r.Y+r.H/2)
	alphaAt := func() uint32 {
		_, _, _, a := tester.Image().At(x, y).RGBA()
		return a >> 8
	}
	if rest := alphaAt(); rest != 255 {
		t.Fatalf("resting rail pixel alpha = %d, want opaque 255", rest)
	}
	tester.MoveTo(ui.Point{X: float32(x), Y: float32(y)})
	tester.Frame()
	if hover := alphaAt(); hover != 0 {
		t.Fatalf("hovered native glass pixel alpha = %d, want the glass hole (0)", hover)
	}
	tester.MoveTo(ui.Point{X: 500, Y: 500})
	tester.Frame()
	tester.Advance(hoverMotion * 3)
	if after := alphaAt(); after != 255 {
		t.Fatalf("rail pixel alpha after the pointer left = %d, want 255: the hover glass stayed", after)
	}
}
