package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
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

	// rev is the island's change counter: what the panel shows (a plan's
	// numbers, which plan is pinned, what the notch reads) is built again
	// when it bumps. The views run once, so this is how a change read off a
	// struct field reaches them.
	rev *ui.Signal[uint64]
	// open follows the panel's open state, so the shape grows and fades as
	// the pointer arrives without the view being built again.
	open *ui.Signal[bool]
	// rowOver is each plan's row hover, kept with the island rather than made
	// with the row: a row built again while the pointer rests on it would
	// otherwise come back cold, and the pin would blink out from under the
	// pointer every time the plans were read.
	rowOver map[string]*ui.Signal[bool]
}

// revision is the island's change counter.
func (i *island) revision() *ui.Signal[uint64] { return i.rev }

// changed subscribes what runs to everything the panel shows: the plans as
// they were last read, and the choices the island keeps in the settings. It
// is the island's own counter, not the workspace's, so a title changing or an
// agent working elsewhere does not build the panel again and lose the row
// the pointer is on.
func (i *island) changed() {
	i.rev.Get()
}

// live builds fn's elements, and builds them again when the island's state
// changed. Use it around a part written as plain Go over the island's
// fields.
func (i *island) live(fn func()) {
	ui.Dynamic(func() {
		i.changed()
		fn()
	})
}

// invalidate shows a change of the panel: what was built from the island's
// state is built again, and the window draws a frame.
func (i *island) invalidate() {
	i.rev.Update(func(n uint64) uint64 { return n + 1 })
	if i.win != nil {
		i.win.Invalidate()
	}
}

// refresh starts a read of the plans and shows that one is out: the panel
// says it is updating while the request runs, not when the numbers land.
func (i *island) refresh() {
	i.usage.refresh()
	i.invalidate()
}

// rowHover is the hover state of a plan's row, made once and kept with the
// island.
func (i *island) rowHover(id string) *ui.Signal[bool] {
	if i.rowOver == nil {
		i.rowOver = map[string]*ui.Signal[bool]{}
	}
	sig, ok := i.rowOver[id]
	if !ok {
		sig = ui.NewSignal(false)
		i.rowOver[id] = sig
	}
	return sig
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
	i.invalidate()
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
	i.invalidate()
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
	// expanded is whether the open panel is showing.
	expanded bool
}

const (
	islandStaticHeight   = 38
	islandStaticMinWidth = 420
	islandExpandedWidth  = 620
	islandTopInset       = 32 // the black shape continues this far above the top edge
	// The open panel's spacing, as a screen of glass is laid out: 16 inside
	// the panel, 12 between rows, 8 between the controls of one row. The
	// panel's height is computed from these, so a row cannot drift from the
	// space reserved for it.
	islandPanelPad   = 16
	islandRowGap     = 12
	islandControlGap = 8
	// islandRowHeight is the one height a row of controls takes: the plan's
	// mark, the window switch and the star are all this tall, so nothing on
	// a row sits a size apart from its neighbours.
	islandRowHeight = 26
	islandControlH  = 20
	islandBarRowH   = 14
	islandMotion    = 260 * time.Millisecond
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
	i.rev = ui.NewSignal(uint64(0))
	i.open = ui.NewSignal(false)
	i.usage.changed = func() {
		w.onMain(func() {
			if i.closed || i.win == nil {
				return
			}
			i.invalidate()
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
				// The panel says a read is out, so the tick goes through the
				// window's thread where its signals are written.
				i.w.onMain(i.refresh)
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
	// The shape follows the panel: the signal turns both the size the band
	// grows into and the fade between its two contents, on the next frame.
	i.open.Set(v)
	if v {
		i.usage.refreshIfStale()
		// The panel was built before the read it may have just started, so
		// it reads the state again now that it is showing.
		i.invalidate()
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

func (i *island) view() {
	islandContent(i)
}

// data is what the panel shows now: the plans as they were last read, the
// choices the settings hold, and what the notch reads. It is taken again
// each time the island's state changes.
func (i *island) data() islandData {
	providers, at, loading := i.usage.snapshot()
	return islandData{
		providers:  shownProviders(providers),
		staticID:   i.w.settings.IslandProvider,
		at:         at,
		loading:    loading,
		notchW:     i.notch.Width,
		notchH:     i.notch.Height,
		refresh:    i.refresh,
		picked:     i.pickedWindow,
		pick:       i.pickWindow,
		pickStatic: i.pickStatic,
		money:      i.w.settings.islandMoney(),
		setMoney:   i.setMoney,
		expanded:   i.isExpanded(),
	}
}

// setMoney switches what the notch reads, from the panel's own button: the
// workspace keeps the choice and the panel reads it again.
func (i *island) setMoney(money bool) {
	i.w.setIslandMoney(money)
	i.invalidate()
}

// providerCount is how many plans the open panel has a row for.
func (i *island) providerCount() int {
	providers, _, _ := i.usage.snapshot()
	return len(shownProviders(providers))
}

// openSize is the open panel's size: it follows the plans the panel has a
// row for, so one plan does not leave a blank slab under it.
func (i *island) openSize() (float32, float32) {
	i.rev.Get()
	return expandedIslandSize(i.notch.Width, i.providerCount())
}

// shapeWidth is the black shape's width: the band's at rest, the panel's
// while it is open.
func (i *island) shapeWidth() float32 {
	if i.open.Get() {
		w, _ := i.openSize()
		return w
	}
	w, _ := staticIslandSize(i.notch.Width, i.notch.Height)
	return w
}

// shapeHeight is the black shape's height, without the inset it reaches
// above the top edge.
func (i *island) shapeHeight() float32 {
	if i.open.Get() {
		_, h := i.openSize()
		return h
	}
	_, h := staticIslandSize(i.notch.Width, i.notch.Height)
	return h
}

// shapeRadius rounds the shape: the band's, and the panel's wider one.
func (i *island) shapeRadius() float32 {
	if i.open.Get() {
		return 30
	}
	return 12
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

// islandContent is the island's view: the black shape around the notch, with
// the resting band and the open panel inside it. It runs once. The shape
// follows the panel's open state through the island's signal, so it grows and
// fades on the window's own frames; the band and the panel's rows are built
// again when the island's state changes.
func islandContent(i *island) ui.Element {
	c := ui.Current()
	c.Root().Style(s.Background(s.Transparent))

	staticW, staticH := staticIslandSize(i.notch.Width, i.notch.Height)
	// The band is split around the notch: the plan on the left, how it is
	// burning on the right, the hardware in between.
	side := (staticW - 28 - float32(i.notch.Width)) / 2
	if side < 0 {
		side = 0
	}

	// A spring rather than a fixed ease: the panel settles into place with a
	// little weight, the way the app's other surfaces do. The fade is the
	// crossfade between the band and the panel, quicker and on its own curve.
	curve := ui.Animate(&ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: islandMotion, Bounce: 0.04}},
		Size:      true,
		Radius:    true,
	})
	fade := ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true},
		Opacity:   true,
		Pose:      true,
	})

	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center))
	// The shape owns the animation, and both of its contents are always
	// built: one fades out as the other fades in, so opening and closing
	// share the same curve and a quick reversal picks up where it was.
	//
	// The panel is the notch's own black, flat out: any tint or glow of its
	// own shows as a grey sheet against the hardware, and a lit lip at the
	// bottom bleeds light onto the window below.
	root.Children(func() {
		ui.Column().Key("islandShape").Style(
			s.Width(func() s.Length { return s.Px(i.shapeWidth()) }),
			s.Height(func() s.Length { return s.Px(i.shapeHeight() + islandTopInset) }),
			s.NoShrink(true),
			s.Translate(0, -islandTopInset),
			s.Radius(func() float32 { return i.shapeRadius() }),
			s.Background(black()),
			s.Overflow(s.Clip),
			curve,
		).Children(func() {
			ui.Row().Key("islandStatic").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(islandTopInset),
				s.Width(staticW), s.Height(staticH),
				s.Padding(0, 14, 0, 14), s.Align(s.Center),
				s.Opacity(func() float32 {
					if i.open.Get() {
						return 0
					}
					return 1
				}),
				fade,
			).Children(func() {
				i.live(func() {
					d := i.data()
					resting := staticProvider(d.providers, d.staticID)
					ui.Row().Style(s.Width(side), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
						staticSummary(resting, d.picked, d.money)
					})
					ui.Row().Style(s.Width(float32(i.notch.Width)))
					ui.Row().Style(s.Width(side), s.Justify(s.End), s.Align(s.Center)).Children(func() {
						staticPace(resting, d.money)
					})
				})
			})
			ui.Column().Key("islandExpanded").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(islandTopInset),
				s.Width(func() s.Length {
					w, _ := i.openSize()
					return s.Px(w)
				}),
				s.Height(func() s.Length {
					_, h := i.openSize()
					return s.Px(h)
				}),
				s.Padding(islandPanelPad), s.Gap(islandRowGap),
				s.Opacity(func() float32 {
					if i.open.Get() {
						return 1
					}
					return 0
				}),
				s.Y(func() float32 {
					if i.open.Get() {
						return 0
					}
					return 6
				}),
				fade,
			).Children(func() {
				i.live(func() { islandPanel(i) })
			})
		})
	})
	return root
}

// islandPanel is the open panel's rows.
func islandPanel(i *island) {
	d := i.data()
	// While the first read is out, the panel is one centred spinner and
	// nothing else.
	if d.loading && len(d.providers) == 0 {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			ui.Spinner().Style(s.FontSize(15), s.TextColor(islandWhite(0.6))).Label(locales.IslandUpdating())
		})
		return
	}
	usageHeader(i, d)
	if len(d.providers) == 0 {
		ui.Row().Style(s.Height(52), s.Align(s.Center)).Children(func() {
			ui.Text(locales.IslandNoProviders()).Style(s.FontSize(11.5), s.TextColor(islandWhite(0.45)))
		})
	}
	for _, p := range d.providers {
		providerBlock(i, p, d)
	}
}

func black() s.Color { return s.RGBA(0, 0, 0, 1) }

func islandWhite(a float32) s.Color { return s.RGBA(255, 255, 255, a) }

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
	// Padding, the header row, then one block per plan with the same gap
	// between them as between the header and the first.
	block := islandRowHeight + islandRowGap + islandBarRowH
	h := float32(2*islandPanelPad + islandRowHeight + islandRowGap +
		rows*block + (rows-1)*islandRowGap)
	return w, h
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
func staticSummary(p *usageProvider, picked func(string) string, money bool) {
	if p == nil {
		ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
		return
	}
	label := ""
	if picked != nil {
		label = picked(p.ID)
	}
	w, has := p.window(label)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(5)).Children(func() {
		if src := logoSource(p.Kind, "#ffffff"); src != nil {
			imageOf(src).Style(s.Width(11), s.Height(11)).IgnoreInput(true)
		}
		if has {
			ui.Text(w.leftValue(money)).Style(s.FontSize(9.5), s.FontWeight(600), s.TextColor(islandWhite(0.9)), s.SingleLine(true))
		} else if p.Balance != "" {
			ui.Text(p.Balance).Style(s.FontSize(9.5), s.FontWeight(600), s.TextColor(islandWhite(0.9)), s.SingleLine(true))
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
func staticPace(p *usageProvider, money bool) {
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
	ui.Text(pace).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(paceColor(w)), s.SingleLine(true))
}

// usageHeader is the panel's title row and the readings' shared controls.
func usageHeader(i *island, d islandData) {
	ui.Row().Style(s.Height(islandRowHeight), s.Gap(islandControlGap), s.Align(s.Center)).Children(func() {
		ui.Text(locales.IslandUsage()).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(islandWhite(0.45)))
		unitSwitch(i, d.money, d.setMoney)
		ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
		switch {
		case d.loading:
			ui.Text(locales.IslandUpdating()).Style(s.FontSize(9.5), s.TextColor(islandWhite(0.3)))
		case !d.at.IsZero():
			ui.Text(locales.IslandUpdated(elapsedTime(d.at))).Style(s.FontSize(9.5), s.TextColor(islandWhite(0.3)))
		}
		// The refresh runs while a read is out and takes the pointer when it
		// does not: the glyph goes quiet rather than saying a press would do
		// nothing, and lights as the pointer finds it.
		refresh := ui.Text("↻").Style(
			s.FontSize(11),
			s.PaddingStart(10),
			s.Cursor(s.CursorPointer),
			s.TextColor(func() s.Color {
				if d.loading {
					return islandWhite(0.22)
				}
				return islandWhite(0.4)
			}),
			s.Hover(s.TextColor(islandWhite(0.8))),
		).Label(locales.IslandRefresh())
		refresh = pressFeedback(refresh)
		if d.refresh != nil {
			refresh = refresh.OnClick(d.refresh)
		}
	})
}

// staticStar pins this plan to the resting band. It is the row's only control,
// and it only shows while the pointer is on the row: the plan already pinned
// keeps its pin lit, so the panel says what the notch shows without asking the
// pointer.
//
// A pin that is already in does nothing when pressed. It used to unpin, which
// made the one control on the row answer a press with the opposite of what it
// says: the band would go back to guessing which plan to show, and the pin's
// own empty state is not a reading anyone wants from a click on a lit pin.
func staticStar(p usageProvider, d islandData, hovered bool) {
	pinned := d.staticID == p.ID
	// The pin's light follows the pin: an empty tile at rest, a lit one while
	// the pointer is on it, and a pinned one that stays lit. Both the tile and
	// the mark ease between the two, so a pin coming and going reads as one
	// light changing rather than as two frames of a switch.
	//
	// The row is built again when the plan is pinned, so the tile arrives
	// settled: a spring of its own would start from the value it is made
	// with, which is the one it shows.
	over := ui.NewSignal(false)
	tint := func() s.Color {
		switch {
		case pinned:
			return islandWhite(0.95)
		case over.Get():
			return islandWhite(0.85)
		}
		return islandWhite(0.45)
	}
	tile := func() float32 {
		if pinned {
			return 0.10
		}
		if over.Get() {
			return 0.06
		}
		return 0
	}
	el := ui.ButtonBase().Key("staticStar:"+p.ID).Style(
		s.Width(islandControlH), s.Height(islandControlH), s.Radius(6),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(func() s.Color { return islandWhite(tile()) }),
		s.Pressed(s.Scale(pressScale)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true, Pose: true}),
	).Label(locales.IslandPin()).OnHover(over.Set)
	if !pinned && !hovered {
		el = el.Style(s.Opacity(0)).IgnoreInput(true).AccessHidden(true)
	}
	if pinned {
		// A pin already in is not pressed again: unpinning is the one thing a
		// lit pin cannot say by being pressed, so it says it in a menu.
		el = el.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.IslandUnpin()).OnClick(func() {
				if d.pickStatic != nil {
					d.pickStatic("")
				}
			})
		})
	} else {
		el = el.OnClick(func() {
			if d.pickStatic != nil {
				d.pickStatic(p.ID)
			}
		})
	}
	el.Children(func() {
		ui.Image(func() ui.ImageSource { return iconSource("pin", colorHex(tint())) }).
			Style(s.Width(13), s.Height(13)).IgnoreInput(true)
	})
}

func providerBlock(i *island, p usageProvider, d islandData) {
	picked := ""
	if d.picked != nil {
		picked = d.picked(p.ID)
	}
	shown, has := p.window(picked)
	// The pin shows while the pointer is on the row, so the row says whether
	// it holds it: its hover is the island's, and only the pin is built again
	// as the pointer comes and goes.
	over := i.rowHover(p.ID)
	col := ui.Column().Style(s.Height(islandRowHeight+islandRowGap+islandBarRowH), s.Gap(islandRowGap)).OnHover(over.Set)
	col.Children(func() {
		// The first line is who the plan is and how it stands: the mark, the
		// name and its tag, then what is left of the month and the selected
		// window's pace, side by side at the right.
		ui.Row().Style(s.Height(islandRowHeight), s.Gap(islandControlGap), s.Align(s.Center)).Children(func() {
			// The plan's mark is a control-sized tile, so it lines up with the
			// switch and the star on the same row instead of towering over
			// them.
			ui.Row().Style(s.Width(islandControlH), s.Height(islandControlH), s.Radius(6), s.Background(islandWhite(0.08)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				if src := logoSource(p.Kind, "#ffffff"); src != nil {
					imageOf(src).Style(s.Width(providerGlyph(p.Kind)), s.Height(providerGlyph(p.Kind))).IgnoreInput(true)
				}
			})
			ui.Text(p.Name).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(islandWhite(0.95)))
			if p.Plan != "" {
				ui.Text(p.Plan).Style(s.FontSize(9.5), s.FontWeight(600), s.TextColor(islandWhite(0.5)), s.Background(islandWhite(0.08)), s.Padding(2, 5), s.Radius(4))
			}
			if len(p.Windows) > 1 {
				windowSwitch(i, p, shown.Label, func(label string) {
					if d.pick != nil {
						d.pick(p.ID, label)
					}
				})
			}
			// The star follows the row's other control, so the right end of
			// the row still belongs to the numbers.
			ui.Dynamic(func() {
				staticStar(p, d, over.Get())
			})
			ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
			// What is left is the window the switch is on, so the number on
			// the right matches the bar under it.
			if has {
				ui.Text(leftText(shown, d.money)).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(islandWhite(0.9)))
				if pace := paceWord(shown, d.money); pace != "" {
					ui.Text(pace).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(paceColor(shown)))
				}
			}
		})
		// The second line is the bar, from the block's own left edge, with
		// the window switch and the reset countdown after it.
		ui.Row().Style(s.Height(islandBarRowH), s.Gap(islandControlGap), s.Align(s.Center)).Children(func() {
			if has {
				usageBar(i, p.ID, shown)
			} else if p.Balance != "" {
				ui.Text(p.Balance).Style(s.FontSize(11), s.TextColor(islandWhite(0.7)), s.SingleLine(true))
				ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
			} else if p.Err != "" {
				ui.Text(locales.IslandReadFailed()).Style(s.FontSize(10.5), s.TextColor(islandWhite(0.4)), s.SingleLine(true))
				ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
			} else {
				ui.Spacer().Style(s.Width(s.Fill), s.Height(s.Fill))
			}
			ui.Row().Style(s.Width(110), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				if has && !shown.ResetsAt.IsZero() {
					ui.Text(locales.IslandResets(relativeTime(shown.ResetsAt))).Style(s.FontSize(9.5), s.TextColor(islandWhite(0.32)), s.SingleLine(true))
				}
			})
		})
	})
}

// unitSwitch flips what the panel reads: the share left, or the dollars left
// of a plan's allowance. It sits at the header's left, beside the title, so
// the reading it changes is the one the rows below show.
func unitSwitch(i *island, money bool, set func(bool)) {
	chosen := 0
	if money {
		chosen = 1
	}
	islandSwap(i, "islandUnit", []islandChoice{
		{key: "%", word: locales.IslandUnitPercent()},
		{key: "$", word: locales.IslandUnitDollars()},
	}, chosen, 24, func(i int) {
		if set != nil {
			set(i == 1)
		}
	})
}

// islandChoice is one value of an islandSwap button: the glyph it shows and
// the words assistive technology reads for it.
type islandChoice struct {
	key  string
	word string
}

// islandSwap is the panel's one-button switch: it shows the value in use, and
// a press hands it the next one. On a row this short a segmented track takes
// the room of three buttons to offer two or three values; one button that
// swaps keeps the row to the width of its text.
//
// The swap is a strip that slides: every value sits a row apart inside the
// button, and the press moves the strip to the next one, so the old value
// leaves upward and the new one arrives behind it. A value that simply
// changed would read as a different button appearing where this one was.
//
// The press builds the row again, so the strip takes its place from where the
// last build left it and springs to the value in use: the slide carries on
// across the build instead of starting over.
func islandSwap(i *island, key string, choices []islandChoice, chosen int, width float32, pick func(int)) {
	if len(choices) == 0 {
		return
	}
	if chosen < 0 || chosen >= len(choices) {
		chosen = 0
	}
	choice := choices[chosen]
	next := (chosen + 1) % len(choices)
	from := lastShownValue("swap:"+key, float32(chosen))
	pos := ui.NewAnimated(from, ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.16}})
	// The strip starts where the last build left it and heads for the value
	// in use. The row is built again with each value, so this build is what
	// carries the slide on: the target is the panel's state, and the write
	// that follows it is the watch's, not the view's.
	ui.Watch(func() float32 {
		i.changed()
		return float32(chosen)
	}, func(v, _ float32) {
		pos.Set(v)
	})
	el := ui.ButtonBase().Key(key).Style(
		s.Width(width), s.Height(islandControlH), s.Radius(islandControlH/2),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(islandWhite(0.06)),
		s.Hover(s.Background(islandWhite(0.10))),
		s.Overflow(s.Clip),
	).Label(choice.word)
	el = pressFeedback(el)
	el = el.OnClick(func() {
		if pick != nil {
			pick(next)
		}
	})
	el.Children(func() {
		for i, ch := range choices {
			// How far this value is from the one showing: 0 on it, 1 a row
			// away. The strip carries every value, so the one leaving and the
			// one arriving are the same element moving. What is off the strip
			// is not built: at rest that is every value but the one in use,
			// and while it slides, the values the strip passes over.
			near := math.Min(
				math.Abs(float64(float32(i)-from)),
				math.Abs(float64(float32(i)-float32(chosen))))
			limit := 1.01
			if from == float32(chosen) {
				limit = 0.99
			}
			if near > limit {
				continue
			}
			away := func() float32 { return (float32(i) - pos.Get()) * islandControlH }
			alpha := func() float32 {
				return max(0, 1-float32(math.Abs(float64(float32(i)-pos.Get()))))
			}
			ui.Row().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0),
				s.Width(width), s.Height(islandControlH),
				s.Justify(s.Center), s.Align(s.Center),
				ui.LiveOpacity(alpha),
				ui.LivePose(func() s.Transform { return s.Transform{Y: away()} }),
			).Hidden(func() bool { return alpha() <= 0.01 }).Children(func() {
				ui.Text(ch.key).Style(s.FontSize(9), s.FontWeight(600), s.TextColor(islandWhite(0.9)))
			})
		}
	})
}

// lastShown remembers the value each animated part of the panel showed, so
// the row built again when a value changed slides from it rather than
// jumping: the usage strip fills from the share it showed, and a switch
// slides from the value it had. Plain values, written while the island's
// view is built.
var lastShown struct {
	sync.Mutex
	nums map[string]float32
	cols map[string]s.Color
}

// lastShownValue is the number key last showed, and remembers v as the one
// it shows now.
func lastShownValue(key string, v float32) float32 {
	lastShown.Lock()
	defer lastShown.Unlock()
	if lastShown.nums == nil {
		lastShown.nums = map[string]float32{}
	}
	from, ok := lastShown.nums[key]
	if !ok {
		from = v
	}
	lastShown.nums[key] = v
	return from
}

// lastShownColor is lastShownValue for a colour.
func lastShownColor(key string, c s.Color) s.Color {
	lastShown.Lock()
	defer lastShown.Unlock()
	if lastShown.cols == nil {
		lastShown.cols = map[string]s.Color{}
	}
	from, ok := lastShown.cols[key]
	if !ok {
		from = c
	}
	lastShown.cols[key] = c
	return from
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
func windowSwitch(i *island, p usageProvider, selected string, pick func(string)) {
	choices := make([]islandChoice, len(p.Windows))
	chosen := 0
	for i, w := range p.Windows {
		choices[i] = islandChoice{key: windowTag(w.Label), word: w.Label}
		if w.Label == selected {
			chosen = i
		}
	}
	islandSwap(i, "usageSeg:"+p.ID, choices, chosen, 24, func(k int) {
		if pick != nil {
			pick(p.Windows[k].Label)
		}
	})
}

func usageBar(i *island, id string, w usageWindow) {
	used := w.Used
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	tint := usageTint(w)
	// Switching windows slides the fill to the new share and blends its
	// colour, so the row changes in place instead of jumping. The row is
	// built again with the new window, so both start from what the last
	// build showed.
	anim := ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.08}}
	shown := ui.NewAnimated(lastShownValue("usageFill:"+id, float32(used)), anim)
	// The fill and its colour are built again with the row, so each build
	// carries the slide on from what the last one showed; the targets are
	// the panel's state, and the writes are the watches'.
	ui.Watch(func() float32 {
		i.changed()
		return float32(used)
	}, func(v, _ float32) {
		shown.Set(v)
	})
	col := ui.NewAnimatedColor(lastShownColor("usageTint:"+id, tint), anim)
	ui.Watch(func() s.Color {
		i.changed()
		return tint
	}, func(v, _ s.Color) {
		col.Set(v)
	})
	bar := ui.Row().Key("usageBar:"+id).Style(
		s.Height(s.Fill), s.Radius(7), s.Width(s.Fill), s.Overflow(s.Clip),
		s.Justify(s.Center), s.Align(s.Center),
	)
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		// The track is the same quiet chip the panel already uses: white at
		// eight percent, nothing drawn round it.
		p.Fill(r, islandWhite(0.08), 7)
		filled := shown.Peek()
		if filled > 0 {
			fill := ui.Rect{X: r.X, Y: r.Y, W: r.W * filled / 100, H: r.H}
			if fill.W < 2 {
				fill.W = 2
			}
			p.Fill(fill, col.Peek(), 7)
			p.Fill(ui.Rect{X: fill.X + 1, Y: fill.Y + 1, W: fill.W - 2, H: 1},
				s.RGB(0xff, 0xff, 0xff).Alpha(0.16), 0.5)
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
					s.RGB(0xff, 0xff, 0xff).Alpha(0.85), 1)
			}
		}
	})
	// The drawing reads the values without following them: the fill moving
	// paints the bar again, and the effect stops once it rests.
	ui.Effect(func() {
		shown.Get()
		col.Get()
		bar.Repaint()
	})
	bar.Children(func() {
		ui.Text(func() string { return formatPercent(float64(shown.Get())) }).
			Style(s.FontSize(9), s.FontWeight(600), s.TextColor(islandWhite(0.95)))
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

func severityColor(used float64) s.Color {
	switch {
	case used >= 90:
		return s.RGBA(255, 107, 107, 1)
	case used >= 70:
		return s.RGBA(245, 184, 75, 1)
	}
	return s.RGBA(76, 217, 123, 1)
}

// usageTint is the fill's colour, and it answers two questions at once: how
// much of the quota is gone, and how far ahead of the clock the spend is. A
// plan can be only a fifth of the way through the window with four fifths of
// its quota spent, and the bar has to say so. A little over pace is amber; a
// lot over is red. Whatever the quota alone already calls for still wins.
func usageTint(w usageWindow) s.Color {
	if elapsed, ok := w.elapsedShare(); ok {
		over := w.Used - float64(elapsed)*100
		switch {
		case over >= 20:
			return s.RGBA(255, 107, 107, 1)
		case over > 0 && w.Used < 70:
			return s.RGBA(245, 184, 75, 1)
		}
	}
	return severityColor(w.Used)
}

// paceColor marks the burn: green with room to spare, amber a little over
// pace and red well over, so the words match the bar beside them. A quiet grey
// is only for the pace that rounds to the zero the number shows.
func paceColor(w usageWindow) s.Color {
	value, ok := w.shownPace()
	if !ok {
		return islandWhite(0.6)
	}
	switch {
	case value <= -20:
		return s.RGBA(255, 107, 107, 1)
	case value < 0:
		return s.RGBA(245, 184, 75, 1)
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
