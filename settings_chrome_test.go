package main

import (
	"strings"
	"testing"
)

type recordedChrome struct {
	background string
	tint       string
	tintCalls  int
}

func (r *recordedChrome) SetBackgroundColor(c string) error {
	r.background = c
	return nil
}

func (r *recordedChrome) SetVibrancyTint(c string) error {
	r.tint = c
	r.tintCalls++
	return nil
}

// TestSettingsChromeFollowsTheDarkTheme: the settings window's left rail is
// bare material tinted by glassTint(). Switching to a dark theme must re-tint
// it too, not only the main window, or the rail keeps the previous theme's
// warm brown while the form beside it shows the new theme.
func TestSettingsChromeFollowsTheDarkTheme(t *testing.T) {
	oldMaterial := sidebarMaterial
	sidebarMaterial = true
	t.Cleanup(func() { sidebarMaterial = oldMaterial })

	w := &workspace{settings: defaultSettings()}
	w.settings.ThemeDark = "Abyssal Trench"
	surface := &recordedChrome{}
	w.styleChrome(surface)
	if surface.background != "#00000000" {
		t.Fatalf("liquid glass background = %q, want transparent so the material shows", surface.background)
	}
	if surface.tintCalls != 1 {
		t.Fatalf("tint calls = %d, want 1", surface.tintCalls)
	}
	// The dark side of the light-dark tint is the selected theme's paper at
	// translucent glass alpha, so the system material stays visible.
	if !strings.Contains(surface.tint, "#0a141d80") {
		t.Fatalf("tint = %q, want the Abyssal Trench paper #0a141d at translucent dark glass alpha", surface.tint)
	}
	if strings.Contains(surface.tint, "f6f6f3") {
		t.Fatalf("tint = %q still carries the default warm paper", surface.tint)
	}

	// With liquid glass off the window paints the theme colour and takes no tint.
	sidebarMaterial = false
	plain := &recordedChrome{}
	w.styleChrome(plain)
	if plain.tintCalls != 0 {
		t.Fatalf("flat window got %d tint calls, want none", plain.tintCalls)
	}
	if !strings.Contains(plain.background, "#0a141d") {
		t.Fatalf("flat background = %q, want the dark theme colour", plain.background)
	}
}
