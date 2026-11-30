package main

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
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

// TestUsageWindowPace keeps the even-burn comparison honest: a window at 40%
// used halfway through its month has 10% of room, one at 60% is 10% over, and
// a rolling window is measured against its whole limit.
func TestUsageWindowPace(t *testing.T) {
	start := time.Now().Add(-15 * 24 * time.Hour)
	end := time.Now().Add(15 * 24 * time.Hour)
	cases := []struct {
		name string
		w    usageWindow
		want float64
		over bool
	}{
		{"rolling headroom", usageWindow{Used: 93}, 7, false},
		{"percent under", usageWindow{Used: 40, StartsAt: start, ResetsAt: end}, 10, false},
		{"percent over", usageWindow{Used: 60, StartsAt: start, ResetsAt: end}, -10, true},
		{"money under", usageWindow{HasMoney: true, Used: 33.33, UsedUSD: 20, LimitUSD: 60, StartsAt: start, ResetsAt: end}, 16.67, false},
		{"money over", usageWindow{HasMoney: true, Used: 66.67, UsedUSD: 40, LimitUSD: 60, StartsAt: start, ResetsAt: end}, -16.67, true},
	}
	for _, c := range cases {
		got, over := c.w.pace()
		if over != c.over || math.Abs(got-c.want) > 0.2 {
			t.Fatalf("%s: pace = %v, %v; want %v, %v", c.name, got, over, c.want, c.over)
		}
	}
	onPace := usageWindow{Used: 50, StartsAt: start, ResetsAt: end}
	if got := paceText(onPace); got != locales.IslandOnPace() {
		t.Fatalf("paceText(on pace) = %q, want %q", got, locales.IslandOnPace())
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
