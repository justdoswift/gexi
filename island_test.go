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
	if got := paceText(onPace, false); got != locales.IslandOnPace() {
		t.Fatalf("paceText(on pace) = %q, want %q", got, locales.IslandOnPace())
	}

	// A window whose start is unknown has no even burn to compare with: what
	// is left is the remainder, not the pace.
	rolling := usageWindow{Used: 93}
	if _, ok := rolling.pace(); ok {
		t.Fatal("a window with no start reported a pace")
	}
	if got := paceText(rolling, false); got != "" {
		t.Fatalf("paceText(no start) = %q, want no pace", got)
	}
	// The menu writes the same pace at the band's precision, so a plan's
	// headroom is one number wherever it is read.
	fractional := usageWindow{Used: 45.5, StartsAt: start, ResetsAt: end}
	if got, want := paceText(fractional, false), locales.IslandRemaining("4.5%"); got != want {
		t.Fatalf("paceText(4.5%% headroom) = %q, want %q", got, want)
	}
	if got, want := leftText(rolling, false), locales.IslandLeft("7%"); got != want {
		t.Fatalf("leftText(93%% used) = %q, want %q", got, want)
	}

	// The same window in dollars reads what is left of the allowance, and
	// its pace as the same share of that allowance: 40% of $100 used leaves
	// $60, and ten points of headroom is $10.
	dollar := usageWindow{HasMoney: true, Used: 40, UsedUSD: 40, LimitUSD: 100, StartsAt: start, ResetsAt: end}
	if got, want := leftText(dollar, true), locales.IslandLeft("$60.00"); got != want {
		t.Fatalf("leftText($60 left) = %q, want %q", got, want)
	}
	if got, want := paceText(dollar, true), locales.IslandRemaining("$10.00"); got != want {
		t.Fatalf("paceText($10 headroom) = %q, want %q", got, want)
	}
	// A window that reports only a percentage keeps its share in dollars
	// mode: there is no allowance to subtract from.
	if got, want := leftText(rolling, true), locales.IslandLeft("7%"); got != want {
		t.Fatalf("leftText(no dollars) = %q, want %q", got, want)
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
			staticSummary(c, p, func(string) string { return "Month" }, false)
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

// TestStaticBandReadsDollarsWhenAsked: the notch's unit is a setting, and a
// plan with a dollar allowance reads what is left of it; a plan that only
// reports percentages keeps its share.
func TestStaticBandReadsDollarsWhenAsked(t *testing.T) {
	render := func(p *usageProvider, money bool) []string {
		view := func(c *ui.Context) {
			ui.Column(c).Width(200).Height(30).Children(func() {
				staticSummary(c, p, nil, money)
			})
		}
		tester := ui.NewTester(view, 220, 40)
		tester.Frame()
		return tester.Texts()
	}
	dollar := &usageProvider{ID: "vercel", Kind: "vercel", Windows: []usageWindow{{
		Label: "Token Pass", Used: 40, HasMoney: true, UsedUSD: 60, LimitUSD: 150,
	}}}
	if got := render(dollar, true); len(got) != 1 || got[0] != "$90.00" {
		t.Fatalf("dollars mode shows %q, want $90.00", got)
	}
	if got := render(dollar, false); len(got) != 1 || got[0] != "60%" {
		t.Fatalf("percent mode shows %q, want 60%%", got)
	}
	percentOnly := &usageProvider{ID: "opencode", Kind: "opencode", Windows: []usageWindow{{Label: "Month", Used: 40}}}
	if got := render(percentOnly, true); len(got) != 1 || got[0] != "60%" {
		t.Fatalf("a percent-only plan in dollars mode shows %q, want 60%%", got)
	}
}

// TestUnitSwitchFlipsTheReading: the panel's own % / $ toggle asks for the
// unit that was pressed, so the notch can switch without a trip to Settings.
func TestUnitSwitchFlipsTheReading(t *testing.T) {
	var got []bool
	tester := ui.NewTester(func(c *ui.Context) {
		usageHeader(c, islandData{money: false, setMoney: func(v bool) { got = append(got, v) }})
	}, 400, 40)
	tester.Frame()
	if err := tester.Click("$"); err != nil {
		t.Fatalf("click the dollar segment: %v", err)
	}
	tester.Frame()
	if len(got) != 1 || !got[0] {
		t.Fatalf("the dollar press set %v, want one true", got)
	}
}

// TestStaticPaceShowsHeadroomAndOverage: the band's right is the month's
// pace — green headroom, red overage — and 0% on pace, where an empty side
// would read as a reading that failed rather than as an even burn.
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
				staticPace(c, p, false)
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
	if got := render(at(50)); len(got) != 1 || got[0] != "0%" {
		t.Fatalf("on pace shows %q, want 0%%", got)
	}
	// A pace that is not a whole number keeps its one decimal: the band read
	// it as a whole percent while the panel rounded the same number to
	// nothing, and half a percent is exactly the headroom worth seeing.
	if got := render(at(45.5)); len(got) != 1 || got[0] != "4.5%" {
		t.Fatalf("headroom of 4.5%% shows %q", got)
	}
}

// TestStaticPaceColoursGapsItPrints: a gap the band still prints keeps its
// colour, however small. The band used to grey anything within a whole point
// of the even burn, so a plan 0.4% over showed the number in the quiet grey
// that means level — the reading said over, the colour said nothing was
// wrong. Only a pace that rounds to the 0% it prints is grey.
func TestStaticPaceColoursGapsItPrints(t *testing.T) {
	now := time.Now()
	at := func(used float64) *usageProvider {
		return &usageProvider{ID: "openkodo", Kind: "openkodo", Windows: []usageWindow{{
			Label: "Month", Used: used, StartsAt: now.Add(-15 * 24 * time.Hour), ResetsAt: now.Add(15 * 24 * time.Hour),
		}}}
	}
	// ink is how far the printed percentage leans red or green: the text is
	// drawn on black, so its antialiasing scales the glyph's own hue.
	ink := func(p *usageProvider) (text string, red, green int) {
		view := func(c *ui.Context) {
			ui.Row(c).Fill().Background(ui.RGB(0, 0, 0)).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				staticPace(c, p, false)
			})
		}
		tester := ui.NewTester(view, 140, 30)
		tester.Frame()
		texts := tester.Texts()
		if len(texts) != 1 {
			t.Fatalf("the band shows %q, want one percentage", texts)
		}
		r, ok := tester.Find(texts[0])
		if !ok {
			t.Fatalf("the band's %q has no rect", texts[0])
		}
		img := tester.Image()
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				cr, cg, _, _ := img.At(x, y).RGBA()
				red = max(red, int(cr>>8)-int(cg>>8))
				green = max(green, int(cg>>8)-int(cr>>8))
			}
		}
		return texts[0], red, green
	}

	if got, red, green := ink(at(50.4)); got != "0.4%" || red < 40 || green > 10 {
		t.Fatalf("0.4%% over prints %q with red %d, green %d; want the overage red", got, red, green)
	}
	if got, red, green := ink(at(49.6)); got != "0.4%" || green < 40 || red > 10 {
		t.Fatalf("0.4%% headroom prints %q with red %d, green %d; want the headroom green", got, red, green)
	}
	if got, red, green := ink(at(50)); got != "0%" || red > 10 || green > 10 {
		t.Fatalf("on pace prints %q with red %d, green %d; want the quiet grey", got, red, green)
	}
	// A gap too small to print is level, and it says 0% rather than -0%.
	if got, red, green := ink(at(50.04)); got != "0%" || red > 10 || green > 10 {
		t.Fatalf("0.04%% over prints %q with red %d, green %d; want a grey 0%%", got, red, green)
	}
}

// TestElapsedShareMarksTheBurn: the bar's mark is where an even burn would be
// by now, so it has to be the time elapsed and nothing else. A window whose
// start is unknown has no such point and must report none rather than draw a
// mark at zero.
func TestElapsedShareMarksTheBurn(t *testing.T) {
	now := time.Now()
	half := usageWindow{Used: 41, StartsAt: now.Add(-15 * 24 * time.Hour), ResetsAt: now.Add(15 * 24 * time.Hour)}
	if got, ok := half.elapsedShare(); !ok || math.Abs(got-0.5) > 0.01 {
		t.Fatalf("elapsedShare = %v, %v; want about 0.5", got, ok)
	}
	// The pace and the mark come from the same number: 50% of the time gone
	// and 41% used is 9 points of slack, which the row writes as 富余.
	if pace, _ := half.shownPace(); math.Abs(pace-9) > 0.2 {
		t.Fatalf("shownPace = %v, want 9 points of slack", pace)
	}
	if got, want := paceWord(half, false), locales.IslandAhead("9%"); got != want {
		t.Fatalf("paceWord = %q, want %q", got, want)
	}

	// A window that has just reset shows the mark at the very left, and one
	// about to reset at the very right: the bar clamps it off its own edge.
	fresh := usageWindow{Used: 0, StartsAt: now, ResetsAt: now.Add(30 * 24 * time.Hour)}
	if got, ok := fresh.elapsedShare(); !ok || got > 0.001 {
		t.Fatalf("a window that just reset is %v into its span", got)
	}
	old := usageWindow{Used: 90, StartsAt: now.Add(-31 * 24 * time.Hour), ResetsAt: now.Add(-24 * time.Hour)}
	if got, ok := old.elapsedShare(); !ok || got != 1 {
		t.Fatalf("a window past its end is %v into its span, want 1", got)
	}

	// No start, no mark.
	rolling := usageWindow{Used: 93}
	if got, ok := rolling.elapsedShare(); ok {
		t.Fatalf("a window with no start reported %v into its span", got)
	}
	if got := paceWord(rolling, false); got != "" {
		t.Fatalf("paceWord(no start) = %q, want empty", got)
	}
}

// TestUsageTintReadsTheQuotaAndTheClock: the fill is amber a little ahead of
// the clock, red well ahead, and it keeps the quota's own warning when the
// spend is behind the clock but nearly gone.
func TestUsageTintReadsTheQuotaAndTheClock(t *testing.T) {
	now := time.Now()
	at := func(used, elapsed float64) usageWindow {
		start := now.Add(-time.Duration(elapsed * float64(30*24*time.Hour)))
		return usageWindow{Used: used, StartsAt: start, ResetsAt: start.Add(30 * 24 * time.Hour)}
	}
	name := func(w usageWindow) string {
		switch usageTint(w).R {
		case 255:
			return "red"
		case 245:
			return "amber"
		}
		return "green"
	}
	for _, c := range []struct {
		used, elapsed float64
		want          string
	}{
		{40, 0.50, "green"}, // behind the clock
		{30, 0.20, "amber"}, // ten points ahead
		{81, 0.20, "red"},   // well ahead
		{95, 0.98, "red"},   // nearly spent, still on pace
		{72, 0.90, "amber"}, // the quota's own warning
	} {
		if got := name(at(c.used, c.elapsed)); got != c.want {
			t.Errorf("%v%% used at %v%% of the window is %s, want %s",
				c.used, c.elapsed*100, got, c.want)
		}
	}
	// The words on the row follow the bar: ten points over is amber there
	// too, not red until the overage is large.
	if got := paceColor(at(30, 0.20)).R; got != 245 {
		t.Errorf("the ten point overage is written in R=%v, want amber", got)
	}
	if got := paceColor(at(81, 0.20)).R; got != 255 {
		t.Errorf("the 61 point overage is written in R=%v, want red", got)
	}
}

// TestUsageBarTrackReadsAsGlass: the bar's trough is the panel's one piece
// of glass, so it has to be a pane in its own right: brighter than the black
// it lies on, lighter where the light enters at the top than where it settles
// at the bottom, and without a rule of constant weight along its edge, which
// would read as a slot cut in the panel.
func TestUsageBarTrackReadsAsGlass(t *testing.T) {
	paint := func(c *ui.Context) {
		c.Root().Background(black())
		usageBar(c, "test", usageWindow{Label: "5h", Used: 0})
	}
	tester := ui.NewTester(paint, 140, 14)
	tester.Frame()
	img := tester.Image()
	// Read a column near the trough's left end: the share sits in the middle
	// and would be measured as light if the column went through it.
	lum := func(y int) int {
		r, _, _, _ := img.At(12, y).RGBA()
		return int(r >> 8)
	}
	top, mid, bottom := lum(3), lum(6), lum(11)
	if top < 20 {
		t.Fatalf("the trough's top is %d on black: it does not read as a pane", top)
	}
	// Light enters from above: brightest at the top, settling in the middle,
	// with the bottom lip catching a little of what the pane let through.
	if top <= mid || bottom <= mid || bottom >= top {
		t.Fatalf("the trough does not read as a lit pane: top %d, middle %d, bottom %d", top, mid, bottom)
	}
	for y := 2; y < 7; y++ {
		if d := lum(y) - lum(y+1); d > 40 {
			t.Fatalf("the trough's edge at y=%d steps by %d: that is a rule, not light", y, d)
		}
	}
}
