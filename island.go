package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The usage island is a black panel that grows out of the notch. It is not a
// normal window: it sits above the menu bar (see island_darwin.go), so the
// black shape and the notch read as one surface.
type island struct {
	w     *workspace
	win   *mygo.Window
	usage *usageStore
	notch notchInfo

	mu       sync.Mutex
	expanded bool
	hovering bool
	closed   bool
	hover    *time.Timer
	stop     chan struct{}
}

// pickedWindow is the window label chosen for a plan, if the user chose one.
// The choice lives in the settings file, so the panel and the resting band
// come back on it after a restart.
func (i *island) pickedWindow(id string) string {
	return i.w.settings.UsagePicks[id]
}

// pickWindow shows another of a plan's windows, in the open panel and in
// the resting band, and keeps the choice for the next launch.
func (i *island) pickWindow(id, label string) {
	if i.w.settings.UsagePicks == nil {
		i.w.settings.UsagePicks = map[string]string{}
	}
	i.w.settings.UsagePicks[id] = label
	i.w.settings.save()
	if i.win != nil {
		i.win.Invalidate()
	}
}

// pickStatic pins a plan to the resting band, or "" for automatic. The
// choice lives in the settings file, so the band comes back on it after a
// restart.
func (i *island) pickStatic(id string) {
	if i.w.settings.IslandProvider == id {
		// The lit star pressed again unpins: the band goes back to the plan
		// closest to its limit.
		id = ""
	}
	i.w.settings.IslandProvider = id
	i.w.settings.save()
	if i.win != nil {
		i.win.Invalidate()
	}
}

// islandData is what one frame draws.
type islandData struct {
	providers []usageProvider
	staticID  string
	at        time.Time
	loading   bool
	notchW    int
	notchH    int
	refresh   func()
	// picked and pick drive the per-plan window switch; nil in tests.
	picked func(id string) string
	pick   func(id, label string)
	// pickStatic pins a plan to the resting band, or unpins it; nil in
	// tests.
	pickStatic func(id string)
	// money is whether the notch reads in dollars: what is left of a plan's
	// allowance instead of the share.
	money bool
	// setMoney switches that reading from the panel's own toggle; nil in
	// tests.
	setMoney func(bool)
	// expanded is whether the open panel is showing; a native glass cannot
	// be faded with it, so it is only asked for while it is.
	expanded bool
	// glassExpanded and glassRest say which part of the island wears the
	// system's glass on this Mac; see island.glassParts.
	glassExpanded bool
	glassRest     bool
}

const (
	islandStaticHeight   = 38
	islandStaticMinWidth = 420
	islandExpandedWidth  = 620
	islandTopInset       = 32 // the black shape continues this far above the top edge
	islandMotion         = 260 * time.Millisecond
	// islandActiveFor is how long a plan's last spend keeps it on the resting
	// band: while an agent is being called, the plan it burns is the one the
	// band shows, and once nothing has spent for this long the band goes back
	// to warning about the plan closest to its limit.
	//
	// It is minutes, not the read's five seconds: a turn raises a plan in
	// bursts, and the gaps between them — reading, typing, waiting on the
	// model — are longer than a few seconds. A window as short as the read
	// made the band flick back to the warning between every burst.
	islandActiveFor = 2 * time.Minute
	// islandUsageEvery is how often the plans are read while gexi runs. Five
	// seconds read a provider into HTTP 429; half a minute is quick enough
	// for a window measured in tens of seconds, and leaves each endpoint
	// two requests a minute.
	islandUsageEvery = 30 * time.Second
	// islandMaxProviders is how many rows the window is tall enough for. The
	// window never resizes: the shape grows inside it, so the surface never
	// has to stretch a frame to new bounds.
	islandMaxProviders = 4
)

// startUsage shows the plans where this Mac shows them: in the island above
// a notch, or in a menu bar item.
func (w *workspace) startUsage() {
	if w.usageStyle() == usageStyleMenu {
		w.stopIsland()
		if w.usageMenu == nil {
			w.usageMenu = newUsageMenu(w)
			w.usageMenu.start()
		}
		return
	}
	if w.usageMenu != nil {
		w.usageMenu.close()
		w.usageMenu = nil
	}
	w.startIsland()
}

// stopUsage takes both forms away, whichever this Mac shows.
func (w *workspace) stopUsage() {
	w.stopIsland()
	if w.usageMenu != nil {
		w.usageMenu.close()
		w.usageMenu = nil
	}
}

func (w *workspace) startIsland() {
	if w.island != nil {
		w.island.show()
		return
	}
	w.island = newIsland(w)
	w.island.start()
}

func (w *workspace) stopIsland() {
	if w.island == nil {
		return
	}
	w.island.close()
	w.island = nil
}

func newIsland(w *workspace) *island {
	n := nativeNotch()
	i := &island{w: w, usage: &usageStore{accounts: func() []usageAccount { return w.settings.UsageAccounts }}, notch: n, stop: make(chan struct{})}
	i.usage.changed = func() {
		w.onMain(func() {
			if i.closed || i.win == nil {
				return
			}
			i.win.Invalidate()
		})
	}
	iw, ih := i.frameSize()
	i.win = mygo.NewWindow(mygo.WindowOptions{
		Panel:       true,
		Hidden:      true,
		Frameless:   true,
		Transparent: true,
		AlwaysOnTop: true,
		Width:       int(iw + 0.5),
		Height:      int(ih + 0.5),
		Content:     ui.View(i.view),
	})
	i.win.OnClose(func(e *mygo.CloseEvent) {
		i.mu.Lock()
		closed := i.closed
		i.mu.Unlock()
		// A quit closes every window; the island must not turn that into a
		// collapse and cancel the quit.
		if closed || i.w.quitting {
			return
		}
		e.PreventDefault()
		i.collapse()
	})
	return i
}

func (i *island) start() {
	i.applyStyle()
	i.place()
	i.win.Show()
	i.applyStyle()
	i.setClickThrough(!i.isExpanded())
	i.usage.refresh()
	go i.watchPointer()
	go func() {
		ticker := time.NewTicker(islandUsageEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				i.usage.refresh()
			case <-i.stop:
				return
			}
		}
	}()
}

func (i *island) show() {
	if i.win != nil && !i.win.IsVisible() {
		i.applyStyle()
		i.place()
		i.win.Show()
		i.applyStyle()
		i.setClickThrough(!i.isExpanded())
	}
}

func (i *island) close() {
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		return
	}
	i.closed = true
	if i.hover != nil {
		i.hover.Stop()
	}
	close(i.stop)
	win := i.win
	i.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

func (i *island) isExpanded() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.expanded
}

func (i *island) setExpanded(v bool) {
	i.mu.Lock()
	if i.expanded == v {
		i.mu.Unlock()
		return
	}
	i.expanded = v
	i.mu.Unlock()
	if i.win == nil {
		return
	}
	i.setClickThrough(!v)
	i.win.Invalidate()
	if v {
		i.usage.refreshIfStale()
	}
}

// setClickThrough lets the collapsed island's transparent frame pass clicks
// to the menu bar and windows under it; the open panel takes them.
func (i *island) setClickThrough(on bool) {
	if i.win == nil {
		return
	}
	nativeIslandClickThrough(i.win.NativeHandle(), on)
}

// frameSize is the window's fixed frame: the open panel's size, which holds
// both the resting band and the grown shape, so the window never resizes.
func (i *island) frameSize() (float32, float32) {
	w, h := expandedIslandSize(i.notch.Width, islandMaxProviders)
	// The shape may fill the frame exactly; the few points below it keep the
	// bottom corners inside the window instead of clipping them square.
	return w, h + 8
}

// place puts the window's top edge at the screen's top, where the notch is.
// A Mac without a notch keeps the menu bar, and the island hangs just under
// it instead.
func (i *island) place() {
	if i.win == nil {
		return
	}
	w, h := i.frameSize()
	d := mygo.Screen.PrimaryDisplay()
	x := d.Bounds.X + (d.Bounds.Width-int(w))/2
	top := d.Bounds.Y
	if !i.notch.Has {
		top = d.WorkArea.Y + 6
	}
	nativeIslandPlace(i.win.NativeHandle(), x, top, int(w), int(h), d.Bounds.Height)
}

// watchPointer polls the pointer because the collapsed window is click
// through: without mouse events, the tracking area cannot tell that the
// pointer came back to the notch.
func (i *island) watchPointer() {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			mygo.RunOnMain(func() {
				i.mu.Lock()
				closed := i.closed
				i.mu.Unlock()
				if closed {
					return
				}
				i.scheduleHover(i.pointerOver())
			})
		case <-i.stop:
			return
		}
	}
}

func (i *island) applyStyle() {
	nativeIslandStyle(i.win.NativeHandle())
}

func (i *island) view(c *ui.Context) {
	providers, at, loading := i.usage.snapshot()
	glassExpanded, glassRest := i.glassParts(c)
	data := islandData{
		providers:     shownProviders(providers),
		staticID:      i.w.settings.IslandProvider,
		at:            at,
		loading:       loading,
		notchW:        i.notch.Width,
		notchH:        i.notch.Height,
		refresh:       i.usage.refresh,
		picked:        i.pickedWindow,
		pick:          i.pickWindow,
		pickStatic:    i.pickStatic,
		money:         i.w.settings.islandMoney(),
		setMoney:      i.w.setIslandMoney,
		expanded:      i.isExpanded(),
		glassExpanded: glassExpanded,
		glassRest:     glassRest,
	}
	islandContent(c, data, i.isExpanded())
}

// glassParts reports which parts of the island wear the system's glass on
// this Mac. The shader glass reads pixels the page has already painted, and
// this page paints nothing but the island itself, so it would come out a flat
// grey: where the system's own glass is not there, the island keeps its black.
func (i *island) glassParts(c *ui.Context) (expanded, rest bool) {
	return islandGlassParts(i.w.settings.IslandGlass, nativeGlassAvailable(), c.Preferences().ReduceTransparency)
}

// islandGlassParts maps the setting to the two surfaces that can wear the
// system's glass. Off, and on a Mac without the system's glass or with Reduce
// Transparency on, neither does: the island keeps the notch's black.
func islandGlassParts(mode string, native, reduceTransparency bool) (expanded, rest bool) {
	if mode == "" || reduceTransparency || !native {
		return false, false
	}
	return mode == islandGlassExpanded || mode == islandGlassBoth,
		mode == islandGlassRest || mode == islandGlassBoth
}

// islandGlass is the material the open panel is made of: the system's glass
// under a smoked tint. The island is a dark HUD — its text is white and its
// band has to merge with the notch — so the tint stays dark whatever the
// theme, unlike a window surface, which follows the paper.
func islandGlass() glass.Glass {
	return glass.Glass{Native: true, Tint: ui.RGBA(0, 0, 0, 0.42), Clarity: 0}
}

// pointerOver is the pointer's own answer, since a click-through window gets
// no move events: it asks where the pointer is against the shape showing.
func (i *island) pointerOver() bool {
	x, y, ok := nativeMouse()
	if !ok {
		return false
	}
	w, h := staticIslandSize(i.notch.Width, i.notch.Height)
	if i.isExpanded() {
		providers, _, _ := i.usage.snapshot()
		w, h = expandedIslandSize(i.notch.Width, len(shownProviders(providers)))
	}
	d := mygo.Screen.PrimaryDisplay()
	left := float64(d.Bounds.X) + (float64(d.Bounds.Width)-float64(w))/2
	top := float64(d.Bounds.Y)
	if !i.notch.Has {
		top = float64(d.WorkArea.Y + 6)
	}
	return x >= left && x < left+float64(w) && y >= top && y < top+float64(h)
}

// scheduleHover expands as the pointer arrives and collapses after it has
// left for a moment, so crossing the edge of the shape does not flicker.
func (i *island) scheduleHover(hovered bool) {
	i.mu.Lock()
	if i.hovering == hovered && i.hover != nil {
		i.mu.Unlock()
		return
	}
	i.hovering = hovered
	if i.hover != nil {
		i.hover.Stop()
	}
	delay := 140 * time.Millisecond
	if !hovered {
		delay = 320 * time.Millisecond
	}
	i.hover = time.AfterFunc(delay, func() {
		// The timer fires off the UI thread, and growing the window talks to
		// AppKit, which only answers on the main thread. RunOnMain alone: the
		// island's own window redraws itself, the main window has nothing to
		// do with a pointer crossing the island.
		mygo.RunOnMain(func() {
			i.mu.Lock()
			still := i.hovering
			closed := i.closed
			i.mu.Unlock()
			if closed || still != hovered {
				return
			}
			i.setExpanded(hovered)
		})
	})
	i.mu.Unlock()
}

func (i *island) collapse() {
	i.setExpanded(false)
}

func islandContent(c *ui.Context, d islandData, expanded bool) ui.Element {
	c.Root().Background(ui.Transparent)

	staticW, staticH := staticIslandSize(d.notchW, d.notchH)
	openW, openH := expandedIslandSize(d.notchW, len(d.providers))

	wTarget, hTarget, radius := staticW, staticH, float32(12)
	if expanded {
		wTarget, hTarget, radius = openW, openH, 30
	}
	// A spring rather than a fixed ease: the panel settles into place with a
	// little weight, the way the app's other surfaces do.
	curve := ui.Animation{Spring: ui.SpringOptions{Duration: islandMotion, Bounce: 0.04}}
	fade := ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}

	root := ui.Column(c).Fill().AlignItems(ui.Center)
	// The shape owns the animation, and both of its contents are always
	// built: one fades out as the other fades in, so opening and closing
	// share the same curve and a quick reversal picks up where it was.
	resting := staticProvider(d.providers, d.staticID)
	// The band is split around the notch: the plan on the left, when it
	// resets on the right, the hardware in between.
	side := (staticW - 28 - float32(d.notchW)) / 2
	if side < 0 {
		side = 0
	}
	root.Children(func() {
		shape := ui.Column(c).Key("islandShape")
		w := shape.AnimateTo("islandWidth", wTarget, curve)
		h := shape.AnimateTo("islandHeight", hTarget, curve)
		r := shape.AnimateTo("islandRadius", radius, curve)
		open := shape.AnimateTo("islandOpen", boolFloat(expanded), fade)
		el := shape.Width(w).Height(h+islandTopInset).Shrink(0).Translate(0, -islandTopInset).Radius(r)
		if d.glassRest {
			// The resting band is the notch's own black, so the light that
			// makes it read as glass sits on the bottom lip: the top edge is
			// off screen, where the shape continues behind the menu bar.
			el = el.LinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
				{Color: ui.RGB(0x22, 0x22, 0x26), At: 0},
				{Color: ui.RGB(0x0b, 0x0b, 0x0d), At: 0.62},
				{Color: black(), At: 1},
			}}).InsetShadow(0, -1, 1.5, 0, islandWhite(0.22)).
				InsetShadow(0, -7, 12, 0, islandWhite(0.05))
		} else {
			el = el.Background(black())
		}
		el.Clip().Children(func() {
			// The open panel is the system's glass under a smoked tint. It
			// fades in with the shape rather than switching on: a hole below
			// full opacity lets the black it covers fade away, so the band
			// turns into glass instead of a panel appearing behind it.
			if d.glassExpanded {
				ui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(r).IgnoreInput(true).
					Opacity(open).Material(islandGlass())
			}
			ui.Row(c).Key("islandStatic").Absolute().Left(0).Top(islandTopInset).
				Width(staticW).Height(staticH).PaddingX(14).AlignItems(ui.Center).
				Opacity(1 - open).Children(func() {
				ui.Row(c).Width(side).Clip().AlignItems(ui.Center).Children(func() {
					staticSummary(c, resting, d.picked, d.money)
				})
				ui.Row(c).Width(float32(d.notchW))
				ui.Row(c).Width(side).Justify(ui.End).AlignItems(ui.Center).Children(func() {
					staticPace(c, resting, d.money)
				})
			})
			ui.Column(c).Key("islandExpanded").Absolute().Left(0).Top(islandTopInset).
				Width(openW).Height(openH).Padding(12, 18, 12, 18).Gap(8).
				Opacity(open).Translate(0, (1-open)*6).Children(func() {
				// While the first read is out, the panel is one centred
				// spinner and nothing else.
				if d.loading && len(d.providers) == 0 {
					ui.Row(c).Fill().Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).FontSize(15).TextColor(islandWhite(0.6)).Label(locales.IslandUpdating())
					})
					return
				}
				usageHeader(c, d)
				if len(d.providers) == 0 {
					ui.Row(c).Height(52).AlignItems(ui.Center).Children(func() {
						ui.Text(c, locales.IslandNoProviders()).FontSize(11.5).TextColor(islandWhite(0.45))
					})
				}
				for _, p := range d.providers {
					providerBlock(c, p, d)
				}
			})
		})
	})
	return root
}

func black() ui.Color { return ui.RGBA(0, 0, 0, 1) }

func islandWhite(a float32) ui.Color { return ui.RGBA(255, 255, 255, a) }

// staticIslandSize is the frame of the resting band: wide enough to leave
// room beside the notch, and tall enough to wrap it.
func staticIslandSize(notchW, notchH int) (float32, float32) {
	w, h := float32(islandStaticMinWidth), float32(islandStaticHeight)
	// Each side of the notch holds the plan on the left and what is left of
	// the month on the right, so the band is wide enough for both and never
	// wider than the window that holds it.
	if notchW > 0 && float32(notchW+200) > w {
		w = float32(notchW + 200)
	}
	if w > islandExpandedWidth {
		w = islandExpandedWidth
	}
	if float32(notchH+6) > h {
		h = float32(notchH + 6)
	}
	return w, h
}

// expandedIslandSize sizes the open panel to its rows, so one provider does
// not leave a blank slab under it.
func expandedIslandSize(notchW, providers int) (float32, float32) {
	// The empty state still draws one line, so the panel keeps its height
	// when nothing has arrived yet.
	rows := providers
	if rows == 0 {
		rows = 1
	}
	w := float32(islandExpandedWidth)
	if notchW > 0 && float32(notchW+430) > w {
		w = float32(notchW + 430)
	}
	h := float32(12 + 20 + 8 + rows*52 + (rows-1)*8 + 12)
	return w, h
}

func boolFloat(v bool) float32 {
	if v {
		return 1
	}
	return 0
}

// staticProvider is the one provider the resting band shows: the pinned
// plan; else the fullest window across providers, so the band warns about the
// plan closest to its limit; then the first with a balance, then the first
// provider at all.
func staticProvider(ps []usageProvider, pinned string) *usageProvider {
	if pinned != "" {
		for i := range ps {
			if ps[i].ID == pinned {
				return &ps[i]
			}
		}
	}
	var best *usageProvider
	bestLeft := 0.0
	found := false
	for i := range ps {
		if w, ok := ps[i].worst(); ok {
			left := w.remaining()
			if !found || left < bestLeft {
				best, bestLeft, found = &ps[i], left, true
			}
		}
	}
	if best != nil {
		return best
	}
	for i := range ps {
		if ps[i].Balance != "" {
			return &ps[i]
		}
	}
	if len(ps) > 0 {
		return &ps[0]
	}
	return nil
}

// staticSummary is the left of the resting band: the plan's mark and what
// is left of its tightest window, as a bare percentage or, when the notch is
// set to dollars, what is left of its allowance. The band answers "how much
// is left", not "how fast it is going", so it reads the same number the
// panel's rows do.
func staticSummary(c *ui.Context, p *usageProvider, picked func(string) string, money bool) {
	if p == nil {
		ui.Spacer(c).Fill()
		return
	}
	label := ""
	if picked != nil {
		label = picked(p.ID)
	}
	w, has := p.window(label)
	ui.Row(c).Fill().Clip().AlignItems(ui.Center).Gap(5).Children(func() {
		if src := logoSource(p.Kind, "#ffffff"); src != nil {
			ui.Image(c, src).Width(11).Height(11).IgnoreInput(true)
		}
		if has {
			ui.Text(c, w.leftValue(money)).FontSize(9.5).FontWeight(600).
				TextColor(islandWhite(0.9)).SingleLine()
		} else if p.Balance != "" {
			ui.Text(c, p.Balance).FontSize(9.5).FontWeight(600).TextColor(islandWhite(0.9)).SingleLine()
		}
	})
}

// staticPace is the right of the resting band: how far ahead of or behind
// the month's even burn the plan is, as a bare percentage, green for
// headroom and red for overage. A pace that still shows a digit keeps its
// colour even when the gap is small — half a percent over is over — and only
// the one that rounds to 0% is grey, which is the quiet that says there is
// nothing to worry about: an empty side reads as a missing reading, not as
// being on pace.
func staticPace(c *ui.Context, p *usageProvider, money bool) {
	if p == nil {
		return
	}
	w, ok := p.headline()
	if !ok {
		return
	}
	pace, ok := paceValue(w, money)
	if !ok {
		return
	}
	ui.Text(c, pace).FontSize(10).FontWeight(600).
		TextColor(paceColor(w)).SingleLine()
}

func usageHeader(c *ui.Context, d islandData) {
	ui.Row(c).Height(20).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.IslandUsage()).FontSize(11).FontWeight(600).TextColor(islandWhite(0.45))
		unitSwitch(c, d.money, d.setMoney)
		ui.Spacer(c).Fill()
		switch {
		case d.loading:
			ui.Text(c, locales.IslandUpdating()).FontSize(9.5).TextColor(islandWhite(0.3))
		case !d.at.IsZero():
			ui.Text(c, locales.IslandUpdated(elapsedTime(d.at))).FontSize(9.5).TextColor(islandWhite(0.3))
		}
		refresh := ui.Text(c, "↻").FontSize(11).TextColor(islandWhite(0.4)).
			PaddingStart(10).Cursor(ui.CursorPointer).Label(locales.IslandRefresh())
		if d.loading {
			refresh.TextColor(islandWhite(0.22))
		} else if refresh.Hovered() {
			refresh.TextColor(islandWhite(0.8))
		}
		if d.refresh != nil {
			refresh.OnClick(d.refresh)
		}
	})
}

// staticStar pins this plan to the resting band, and unpins it when pressed
// again. It is the row's only new control, and it only shows while the
// pointer is on the row: the plan already pinned keeps its star lit, so the
// panel says what the notch shows without asking the pointer.
func staticStar(c *ui.Context, p usageProvider, d islandData, hovered bool) {
	pinned := d.staticID == p.ID
	el := ui.ButtonBase(c).Key("staticStar:" + p.ID).Width(22).Height(22).Radius(6).
		Justify(ui.Center).AlignItems(ui.Center).Label(locales.SettingsIslandProvider())
	glyph, color := "☆", islandWhite(0.4)
	switch {
	case pinned:
		glyph, color = "★", islandWhite(0.95)
		el = el.Background(islandWhite(0.10))
	case el.Hovered():
		color = islandWhite(0.9)
		el = el.Background(islandWhite(0.06))
	}
	if !pinned && !hovered {
		el = el.Opacity(0).IgnoreInput(true).AccessHidden(true)
	}
	el.OnClick(func() {
		if d.pickStatic != nil {
			d.pickStatic(p.ID)
		}
	}).Children(func() {
		ui.Text(c, glyph).FontSize(12).TextColor(color)
	})
}

func providerBlock(c *ui.Context, p usageProvider, d islandData) {
	picked := ""
	if d.picked != nil {
		picked = d.picked(p.ID)
	}
	shown, has := p.window(picked)
	col := ui.Column(c).Height(52).Gap(4)
	hovered := col.Hovered()
	col.Children(func() {
		// The first line is who the plan is and how it stands: the mark, the
		// name and its tag, then what is left of the month and the selected
		// window's pace, side by side at the right.
		ui.Row(c).Height(26).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Width(26).Height(26).Radius(7).Background(islandWhite(0.08)).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				if src := logoSource(p.Kind, "#ffffff"); src != nil {
					ui.Image(c, src).Width(providerGlyph(p.Kind)).Height(providerGlyph(p.Kind)).IgnoreInput(true)
				}
			})
			ui.Text(c, p.Name).FontSize(12.5).FontWeight(600).TextColor(islandWhite(0.95))
			if p.Plan != "" {
				ui.Text(c, p.Plan).FontSize(9.5).FontWeight(600).TextColor(islandWhite(0.5)).
					Background(islandWhite(0.08)).Padding(2, 5).Radius(4)
			}
			if len(p.Windows) > 1 {
				windowSwitch(c, p, shown.Label, func(label string) {
					if d.pick != nil {
						d.pick(p.ID, label)
					}
				})
			}
			// The star follows the row's other control, so the right end of
			// the row still belongs to the numbers.
			staticStar(c, p, d, hovered)
			ui.Spacer(c).Fill()
			// What is left is the window the switch is on, so the number on
			// the right matches the bar under it.
			if has {
				ui.Text(c, leftText(shown, d.money)).FontSize(11).FontWeight(600).TextColor(islandWhite(0.9))
				if pace := paceWord(shown, d.money); pace != "" {
					ui.Text(c, pace).FontSize(10.5).FontWeight(600).TextColor(paceColor(shown))
				}
			}
		})
		// The second line is the bar, from the block's own left edge, with
		// the window switch and the reset countdown after it.
		ui.Row(c).Height(18).Gap(8).AlignItems(ui.Center).Children(func() {
			if has {
				usageBar(c, p.ID, shown)
			} else if p.Balance != "" {
				ui.Text(c, p.Balance).FontSize(11).TextColor(islandWhite(0.7)).SingleLine()
				ui.Spacer(c).Fill()
			} else if p.Err != "" {
				ui.Text(c, locales.IslandReadFailed()).FontSize(10.5).
					TextColor(islandWhite(0.4)).SingleLine()
				ui.Spacer(c).Fill()
			} else {
				ui.Spacer(c).Fill()
			}
			ui.Row(c).Width(110).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if has && !shown.ResetsAt.IsZero() {
					ui.Text(c, locales.IslandResets(relativeTime(shown.ResetsAt))).FontSize(9.5).
						TextColor(islandWhite(0.32)).SingleLine()
				}
			})
		})
	})
}

// unitSwitch flips what the panel reads: the share left, or the dollars left
// of a plan's allowance. It sits at the header's left, beside the title, so
// the reading it changes is the one the rows below show.
func unitSwitch(c *ui.Context, money bool, set func(bool)) {
	options := []struct {
		money bool
		label string
		word  string
	}{{false, "%", locales.IslandUnitPercent()}, {true, "$", locales.IslandUnitDollars()}}
	ui.Row(c).Height(16).Padding(1).Radius(8).Background(islandWhite(0.06)).Gap(2).Children(func() {
		for _, opt := range options {
			chosen := opt.money == money
			el := ui.ButtonBase(c).Key("islandUnit:"+opt.label).Height(14).Padding(0, 6).Radius(7).Label(opt.word)
			if !chosen && el.Hovered() {
				el = el.Background(islandWhite(0.08))
			}
			if chosen {
				el = el.Background(islandWhite(0.14))
			}
			el.OnClick(func() {
				if set != nil && !chosen {
					set(opt.money)
				}
			}).Children(func() {
				color := islandWhite(0.5)
				if chosen {
					color = islandWhite(0.95)
				}
				ui.Text(c, opt.label).FontSize(9).FontWeight(600).TextColor(color)
			})
		}
	})
}

// windowTag is the one letter a window's switch segment shows: the hour,
// week and month limits read as h, w and m.
func windowTag(label string) string {
	switch label {
	case "5h":
		return "h"
	case "7d":
		return "w"
	case "Month", "Token Pass":
		return "m"
	}
	if label != "" {
		return strings.ToLower(label[:1])
	}
	return "?"
}

// windowSwitch is the h/w/m picker on a plan's row: a small track with the
// chosen window on a lifted capsule, the island's version of Settings'
// segmented control.
func windowSwitch(c *ui.Context, p usageProvider, selected string, pick func(string)) {
	ui.Row(c).Height(16).Padding(1).Radius(8).Background(islandWhite(0.06)).Gap(2).Children(func() {
		for _, w := range p.Windows {
			label := w.Label
			chosen := label == selected
			el := ui.ButtonBase(c).Key("usageSeg:"+p.ID+":"+label).
				Height(14).Padding(0, 6).Radius(7).Label(windowTag(label))
			if !chosen && el.Hovered() {
				el = el.Background(islandWhite(0.08))
			}
			// The capsule fades between segments rather than jumping.
			sel := el.AnimateTo("usagePick", boolFloat(chosen), ui.Animation{Spring: ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.12}})
			el = el.Draw(func(p *ui.Painter, r ui.Rect) {
				if sel > 0.01 {
					p.Fill(r, islandWhite(0.14*sel), 7)
				}
			})
			el.OnClick(func() {
				if pick != nil {
					pick(label)
				}
			}).Children(func() {
				color := islandWhite(0.5)
				if chosen {
					color = islandWhite(0.95)
				}
				ui.Text(c, windowTag(label)).FontSize(9).FontWeight(600).TextColor(color)
			})
		}
	})
}

// usageBar is the selected window's spend: a glass strip wide enough to hold
// its percentage, the used share filled in the window's colour. The system's
// track is the same quiet chip the panel already uses, so the strip reads as
// part of the glass panel rather than a control laid on top of it.
func usageBar(c *ui.Context, id string, w usageWindow) {
	used := w.Used
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	tint := usageTint(w)
	bar := ui.Row(c).Key("usageBar:" + id).Height(14).Radius(7).Fill().Clip()
	// Switching windows slides the fill to the new share and blends its
	// colour, so the row changes in place instead of jumping.
	anim := ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.08}}
	shown := bar.AnimateTo("usageFill", float32(used), anim)
	col := bar.AnimateColor("usageTint", tint, anim)
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		// The track is the same quiet chip the panel already uses: white at
		// eight percent, nothing drawn round it.
		p.Fill(r, islandWhite(0.08), 7)
		if shown > 0 {
			fill := ui.Rect{X: r.X, Y: r.Y, W: r.W * shown / 100, H: r.H}
			if fill.W < 2 {
				fill.W = 2
			}
			p.Fill(fill, col, 7)
			p.Fill(ui.Rect{X: fill.X + 1, Y: fill.Y + 1, W: fill.W - 2, H: 1},
				ui.RGB(0xff, 0xff, 0xff).Alpha(0.16), 0.5)
		}
		// The mark is where an even burn would have the window by now: the
		// fill ends left of it while there is slack, past it once the spend
		// is ahead of the clock. It is a line rather than a tinted gap so
		// the bar keeps one colour and one meaning.
		if elapsed, ok := w.elapsedShare(); ok {
			x := r.X + r.W*float32(elapsed)
			// Kept off the very edges: a mark at 0 or 100 would read as the
			// bar's own border.
			x = min(max(x, r.X+1.5), r.X+r.W-1.5)
			// The share is centred, so the mark is dropped where it would
			// strike through the digits. At that point the two are within a
			// few points of each other and the line says nothing anyway.
			centre := r.X + r.W/2
			if x < centre-16 || x > centre+16 {
				// The mark stays inside the bar's height, so it reads as a
				// line on the track rather than a tick that overhangs it.
				p.Fill(ui.Rect{X: x - 1, Y: r.Y, W: 2, H: r.H},
					ui.RGB(0xff, 0xff, 0xff).Alpha(0.85), 1)
			}
		}
	}).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Text(c, formatPercent(float64(shown))).FontSize(9).FontWeight(600).TextColor(islandWhite(0.95))
	})
}

// providerGlyph is the logo's size in the 26pt chip: Ollama's llama and
// OpenKodo's strokes are drawn in finer lines than OpenCode's solid square,
// so they take a little more, and Vercel's triangle a little less.
func providerGlyph(id string) float32 {
	switch id {
	case "ollama", "openkodo":
		return 17
	case "vercel":
		return 13
	}
	return 15
}

func severityColor(used float64) ui.Color {
	switch {
	case used >= 90:
		return ui.RGBA(255, 107, 107, 1)
	case used >= 70:
		return ui.RGBA(245, 184, 75, 1)
	}
	return ui.RGBA(76, 217, 123, 1)
}

// usageTint is the fill's colour, and it answers two questions at once: how
// much of the quota is gone, and how far ahead of the clock the spend is. A
// plan can be only a fifth of the way through the window with four fifths of
// its quota spent, and the bar has to say so. A little over pace is amber; a
// lot over is red. Whatever the quota alone already calls for still wins.
func usageTint(w usageWindow) ui.Color {
	if elapsed, ok := w.elapsedShare(); ok {
		over := w.Used - float64(elapsed)*100
		switch {
		case over >= 20:
			return ui.RGBA(255, 107, 107, 1)
		case over > 0 && w.Used < 70:
			return ui.RGBA(245, 184, 75, 1)
		}
	}
	return severityColor(w.Used)
}

// paceColor marks the burn: green with room to spare, amber a little over
// pace and red well over, so the words match the bar beside them. A quiet grey
// is only for the pace that rounds to the zero the number shows.
func paceColor(w usageWindow) ui.Color {
	value, ok := w.shownPace()
	if !ok {
		return islandWhite(0.6)
	}
	switch {
	case value <= -20:
		return ui.RGBA(255, 107, 107, 1)
	case value < 0:
		return ui.RGBA(245, 184, 75, 1)
	case value > 0:
		return severityColor(0)
	}
	return islandWhite(0.6)
}

// formatPercent writes a share with at most one decimal, and none when it
// would be a zero or the number is already large enough for the decimal to be
// noise: 7.25 reads as 7.3, 9.96 as 10, 12.34 as 12, and 0.04 as 0.
func formatPercent(p float64) string {
	p = math.Round(p*10) / 10
	// A negative pace that rounds away says 0, not -0: the sign of a gap too
	// small to print is not worth a minus.
	if p == 0 {
		return "0%"
	}
	if p >= 10 || p == math.Trunc(p) {
		return fmt.Sprintf("%.0f%%", p)
	}
	return fmt.Sprintf("%.1f%%", p)
}

// relativeTime is what the island writes before a reset: a short countdown,
// not a date, in the language the app shows.
func relativeTime(t time.Time) string {
	d := time.Until(t)
	if d <= 0 {
		return islandText("now", "现在")
	}
	return untilText(d)
}

// elapsedTime says how long ago the last read finished.
func elapsedTime(t time.Time) string {
	d := time.Since(t)
	if d < time.Minute {
		return islandText("just now", "刚刚")
	}
	return agoText(d)
}

func islandText(en, zh string) string {
	if strings.HasPrefix(i18n.Locale(), "zh") {
		return zh
	}
	return en
}

func untilText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return islandText("in <1m", "不到 1 分钟后")
	case d < time.Hour:
		return islandText(fmt.Sprintf("in %dm", int(d.Minutes())), fmt.Sprintf("%d 分钟后", int(d.Minutes())))
	case d < 24*time.Hour:
		return islandText(fmt.Sprintf("in %dh", int(d.Hours())), fmt.Sprintf("%d 小时后", int(d.Hours())))
	default:
		n := int(d.Hours() / 24)
		return islandText(fmt.Sprintf("in %dd", n), fmt.Sprintf("%d 天后", n))
	}
}

func agoText(d time.Duration) string {
	switch {
	case d < time.Hour:
		return islandText(fmt.Sprintf("%dm ago", int(d.Minutes())), fmt.Sprintf("%d 分钟前", int(d.Minutes())))
	case d < 24*time.Hour:
		return islandText(fmt.Sprintf("%dh ago", int(d.Hours())), fmt.Sprintf("%d 小时前", int(d.Hours())))
	default:
		n := int(d.Hours() / 24)
		return islandText(fmt.Sprintf("%dd ago", n), fmt.Sprintf("%d 天前", n))
	}
}
