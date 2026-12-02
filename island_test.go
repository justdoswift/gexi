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

	if got := staticProvider([]usageProvider{light, heavy}, "", nil); got == nil || got.ID != "openkodo" {
		t.Fatalf("staticProvider = %+v, want the provider closest to its limit", got)
	}
	if got := staticProvider([]usageProvider{light, heavy}, "opencode", nil); got == nil || got.ID != "opencode" {
		t.Fatalf("staticProvider = %+v, want the pinned provider", got)
	}
	if got := staticProvider([]usageProvider{empty, balance}, "", nil); got == nil || got.ID != "vercel" {
		t.Fatalf("staticProvider = %+v, want the provider with a balance", got)
	}
	if got := staticProvider([]usageProvider{empty}, "", nil); got == nil || got.ID != "ollama" {
		t.Fatalf("staticProvider = %+v, want the only provider", got)
	}
	if got := staticProvider(nil, "", nil); got != nil {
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
		{"percent under", usageWindow{Used: 40, StartsAt: start, ResetsAt: end}, 10, false},
		{"percent over", usageWindow{Used: 60, StartsAt: start, ResetsAt: end}, -10, true},
		{"money under", usageWindow{HasMoney: true, Used: 33.33, UsedUSD: 20, LimitUSD: 60, StartsAt: start, ResetsAt: end}, 16.67, false},
		{"money over", usageWindow{HasMoney: true, Used: 66.67, UsedUSD: 40, LimitUSD: 60, StartsAt: start, ResetsAt: end}, -16.67, true},
	}
	for _, c := range cases {
		got, ok := c.w.pace()
		if !ok || (got < 0) != c.over || math.Abs(got-c.want) > 0.2 {
			t.Fatalf("%s: pace = %v, %v; want %v, %v", c.name, got, ok, c.want, c.over)
		}
	}
	onPace := usageWindow{Used: 50, StartsAt: start, ResetsAt: end}
	if got := paceText(onPace); got != locales.IslandOnPace() {
		t.Fatalf("paceText(on pace) = %q, want %q", got, locales.IslandOnPace())
	}

	// A window whose start is unknown has no even burn to compare with: what
	// is left is the remainder, not the pace.
	rolling := usageWindow{Used: 93}
	if _, ok := rolling.pace(); ok {
		t.Fatal("a window with no start reported a pace")
	}
	if got := paceText(rolling); got != "" {
		t.Fatalf("paceText(no start) = %q, want no pace", got)
	}
	if got, want := leftText(rolling), locales.IslandLeft("7%"); got != want {
		t.Fatalf("leftText(93%% used) = %q, want %q", got, want)
	}

	// A rolling window runs back from its reset, so once the start is known
	// its pace is the time elapsed minus the share used.
	rollingStart := time.Now().Add(-4 * time.Hour)
	rolling = usageWindow{Used: 40, StartsAt: rollingStart, ResetsAt: rollingStart.Add(5 * time.Hour)}
	if got, ok := rolling.pace(); !ok || math.Abs(got-40) > 1 {
		t.Fatalf("rolling pace = %v, %v; want about 40", got, ok)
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

// TestStaticBandFollowsThePickedWindow: the resting band reads the same
// window the open panel does, so a plan switched to its month shows the
// month's remaining share instead of the tightest window's.
func TestStaticBandFollowsThePickedWindow(t *testing.T) {
	p := &usageProvider{ID: "openkodo", Kind: "openkodo", Name: "OpenKodo", Windows: []usageWindow{
		{Label: "5h", Used: 28},
		{Label: "7d", Used: 20},
		{Label: "Month", Used: 11},
	}}
	view := func(c *ui.Context) {
		ui.Column(c).Width(200).Height(30).Children(func() {
			staticSummary(c, p, func(string) string { return "Month" })
		})
	}
	tester := ui.NewTester(view, 220, 40)
	tester.Frame()
	if !tester.HasText("89%") {
		t.Fatalf("the band does not show the month's remainder; it shows %q", tester.Texts())
	}
	if tester.HasText("72%") {
		t.Fatalf("the band still shows the tightest window; it shows %q", tester.Texts())
	}
}

// TestStaticPaceShowsHeadroomAndOverage: the band's right is the month's
// pace — green headroom or red overage — and nothing at all on pace.
func TestStaticPaceShowsHeadroomAndOverage(t *testing.T) {
	now := time.Now()
	at := func(used float64) *usageProvider {
		return &usageProvider{ID: "openkodo", Kind: "openkodo", Windows: []usageWindow{{
			Label: "Month", Used: used, StartsAt: now.Add(-15 * 24 * time.Hour), ResetsAt: now.Add(15 * 24 * time.Hour),
		}}}
	}
	render := func(p *usageProvider) []string {
		view := func(c *ui.Context) {
			ui.Row(c).Width(120).Height(20).Justify(ui.End).Children(func() {
				staticPace(c, p)
			})
		}
		tester := ui.NewTester(view, 140, 30)
		tester.Frame()
		return tester.Texts()
	}
	if got := render(at(30)); len(got) != 1 || got[0] != "20%" {
		t.Fatalf("headroom of 20%% shows %q", got)
	}
	if got := render(at(70)); len(got) != 1 || got[0] != "20%" {
		t.Fatalf("overage of 20%% shows %q", got)
	}
	if got := render(at(50)); len(got) != 0 {
		t.Fatalf("on pace still shows %q", got)
	}
}

// TestStaticProviderFollowsThePlanBeingSpent: automatic shows the plan that
// spent most recently, because that is the one the agent in use is calling.
// The plan closest to its limit is a different one, so the two rules cannot
// agree by accident.
func TestStaticProviderFollowsThePlanBeingSpent(t *testing.T) {
	now := time.Now()
	ps := []usageProvider{
		{ID: "claude", Name: "Claude", Windows: []usageWindow{{Label: "5 小时", Used: 80}}},
		{ID: "vercel", Name: "Vercel", Windows: []usageWindow{{Label: "周", Used: 20}}},
	}
	moved := map[string]time.Time{"vercel": now.Add(-time.Second)}

	if got := staticProvider(ps, "", moved); got == nil || got.ID != "vercel" {
		t.Fatalf("automatic = %v, want vercel: the plan that just spent", got)
	}
	// A pin outranks the plan in use.
	if got := staticProvider(ps, "claude", moved); got == nil || got.ID != "claude" {
		t.Fatalf("pinned = %v, want claude", got)
	}
	// Once nothing has spent for a while, the band warns about the plan
	// closest to its limit again.
	stale := map[string]time.Time{"vercel": now.Add(-islandActiveFor - time.Minute)}
	if got := staticProvider(ps, "", stale); got == nil || got.ID != "claude" {
		t.Fatalf("stale automatic = %v, want claude, the plan closest to its limit", got)
	}
}

// TestSpendMoved: a window's used share has to climb by more than half a
// point, and an account that was not read before is new rather than moved.
func TestSpendMoved(t *testing.T) {
	before := usageProvider{Windows: []usageWindow{{Label: "周", Used: 40}}}
	cases := []struct {
		name string
		p    usageProvider
		want bool
	}{
		{"climbed", usageProvider{Windows: []usageWindow{{Label: "周", Used: 41}}}, true},
		{"unchanged", usageProvider{Windows: []usageWindow{{Label: "周", Used: 40}}}, false},
		{"noise", usageProvider{Windows: []usageWindow{{Label: "周", Used: 40.4}}}, false},
		{"new window", usageProvider{Windows: []usageWindow{{Label: "月", Used: 5}}}, false},
	}
	for _, c := range cases {
		if got := spendMoved(before, c.p); got != c.want {
			t.Errorf("%s: spendMoved = %v, want %v", c.name, got, c.want)
		}
	}
}
