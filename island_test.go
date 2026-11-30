package main

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStaticProviderPicksOneWithUsage(t *testing.T) {
	light := usageProvider{ID: "opencode", Windows: []usageWindow{{Used: 12}}}
	heavy := usageProvider{ID: "openkodo", Windows: []usageWindow{{Used: 68}}}
	empty := usageProvider{ID: "ollama", Err: "not signed in"}
	balance := usageProvider{ID: "vercel", Balance: "$4.99 credit"}

	if got := staticProvider([]usageProvider{light, heavy}, ""); got == nil || got.ID != "openkodo" {
		t.Fatalf("staticProvider = %+v, want the provider closest to its limit", got)
	}
	if got := staticProvider([]usageProvider{light, heavy}, "opencode"); got == nil || got.ID != "opencode" {
		t.Fatalf("staticProvider = %+v, want the pinned provider", got)
	}
	if got := staticProvider([]usageProvider{empty, balance}, ""); got == nil || got.ID != "vercel" {
		t.Fatalf("staticProvider = %+v, want the provider with a balance", got)
	}
	if got := staticProvider([]usageProvider{empty}, ""); got == nil || got.ID != "ollama" {
		t.Fatalf("staticProvider = %+v, want the only provider", got)
	}
	if got := staticProvider(nil, ""); got != nil {
		t.Fatalf("staticProvider(nil) = %+v, want nil", got)
	}
}

// TestProviderLogosDecode keeps the embedded brand paths honest: a mark that
// no longer parses would leave an empty chip in the island. OpenCode's square
// has a hole, so the middle must stay transparent.
func TestProviderLogosDecode(t *testing.T) {
	for _, id := range []string{"opencode", "ollama", "vercel", "openkodo"} {
		src := logoSource(id, "#ffffff")
		if src == nil {
			t.Fatalf("logoSource(%q) = nil", id)
		}
		svg, ok := src.(*ui.SVG)
		if !ok {
			t.Fatalf("logoSource(%q) is %T, want *ui.SVG", id, src)
		}
		img := svg.Image(24, 24, color.White)
		if _, _, _, a := img.At(12, 12).RGBA(); id == "opencode" && a != 0 {
			t.Fatalf("OpenCode's hole is filled (alpha %d)", a)
		}
		ink := 0
		for y := 0; y < 24; y++ {
			for x := 0; x < 24; x++ {
				if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
					ink++
				}
			}
		}
		if ink == 0 {
			t.Fatalf("%s draws nothing", id)
		}
	}
}
