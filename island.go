package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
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

// islandData is what one frame draws.
type islandData struct {
	providers []usageProvider
	at        time.Time
	loading   bool
	notchW    int
	notchH    int
	refresh   func()
}

const (
	islandStaticHeight   = 38
	islandStaticMinWidth = 420
	islandExpandedWidth  = 620
	islandTopInset       = 32 // the black shape continues this far above the top edge
)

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
	i := &island{w: w, usage: &usageStore{}, notch: n, stop: make(chan struct{})}
	i.usage.changed = func() {
		w.onMain(func() {
			if i.closed || i.win == nil {
				return
			}
			if i.isExpanded() {
				i.resize()
			}
			i.win.Invalidate()
		})
	}
	iw, ih := i.size()
	i.win = mygo.NewWindow(mygo.WindowOptions{
		Panel:       true,
		Hidden:      true,
		Frameless:   true,
		Transparent: true,
		AlwaysOnTop: true,
		Width:       iw,
		Height:      ih,
		Content:     ui.View(i.view),
	})
	i.win.OnClose(func(e *mygo.CloseEvent) {
		i.mu.Lock()
		closed := i.closed
		i.mu.Unlock()
		if closed {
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
	i.usage.refresh()
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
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
	i.resize()
	if v {
		i.usage.refreshIfStale()
	}
}

func (i *island) resize() {
	if i.win == nil {
		return
	}
	w, h := i.size()
	i.win.SetSize(w, h)
	i.place()
	i.win.Invalidate()
}

// size is the window's size for the state it is in. An expanded island sizes
// itself to its rows, so two providers do not leave a blank slab.
func (i *island) size() (int, int) {
	if !i.isExpanded() {
		w := islandStaticMinWidth
		if i.notch.Width > 0 && i.notch.Width+240 > w {
			w = i.notch.Width + 240
		}
		h := islandStaticHeight
		if i.notch.Height+6 > h {
			h = i.notch.Height + 6
		}
		return w, h
	}
	providers, _, _ := i.usage.snapshot()
	n := len(providers)
	if n == 0 {
		n = 1
	}
	w := islandExpandedWidth
	if i.notch.Width > 0 && i.notch.Width+430 > w {
		w = i.notch.Width + 430
	}
	h := 32 + 12 + 20 + 8 + n*52 + (n-1)*8 + 20 + 12
	return w, h
}

func (i *island) applyStyle() {
	nativeIslandStyle(i.win.NativeHandle())
}

// place puts the window's top edge at the screen's top, where the notch is.
// A Mac without a notch keeps the menu bar, and the island hangs just under
// it instead.
func (i *island) place() {
	d := mygo.Screen.PrimaryDisplay()
	w, h := i.size()
	x := d.Bounds.X + (d.Bounds.Width-w)/2
	top := d.Bounds.Y
	if !i.notch.Has {
		top = d.WorkArea.Y + 6
	}
	nativeIslandPlace(i.win.NativeHandle(), x, top, w, h, d.Bounds.Height)
}

func (i *island) view(c *ui.Context) {
	providers, at, loading := i.usage.snapshot()
	data := islandData{
		providers: providers,
		at:        at,
		loading:   loading,
		notchW:    i.notch.Width,
		notchH:    i.notch.Height,
		refresh:   i.usage.refresh,
	}
	root := islandContent(c, data, i.isExpanded())
	hovered := root.Hovered()
	i.mu.Lock()
	was := i.hovering
	i.hovering = hovered
	i.mu.Unlock()
	if hovered != was {
		i.scheduleHover(hovered)
	}
}

// scheduleHover expands as the pointer arrives and collapses after it has
// left for a moment, so crossing the edge of the shape does not flicker.
func (i *island) scheduleHover(hovered bool) {
	i.mu.Lock()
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
	if expanded {
		return expandedIsland(c, d)
	}
	return staticIsland(c, d)
}

func black() ui.Color { return ui.RGBA(0, 0, 0, 1) }

func islandWhite(a float32) ui.Color { return ui.RGBA(255, 255, 255, a) }

func staticIsland(c *ui.Context, d islandData) ui.Element {
	w := islandStaticMinWidth
	if d.notchW > 0 && d.notchW+240 > w {
		w = d.notchW + 240
	}
	h := islandStaticHeight
	if d.notchH+6 > h {
		h = d.notchH + 6
	}
	return ui.Column(c).Fill().Children(func() {
		ui.Column(c).Width(float32(w)).Height(float32(h+islandTopInset)).
			Translate(0, -islandTopInset).Radius(12).Background(black()).
			Padding(islandTopInset, 0, 0, 0).Children(func() {
			ui.Row(c).Fill().PaddingX(14).AlignItems(ui.Center).Children(func() {
				staticSummary(c, firstProvider(d.providers), false)
				ui.Row(c).Width(float32(d.notchW))
				staticSummary(c, secondProvider(d.providers), true)
			})
		})
	})
}

func firstProvider(ps []usageProvider) *usageProvider {
	if len(ps) > 0 {
		return &ps[0]
	}
	return nil
}

func secondProvider(ps []usageProvider) *usageProvider {
	if len(ps) > 1 {
		return &ps[1]
	}
	return nil
}

// staticSummary draws one side of the resting band: the provider's name and
// its fullest window. The notch leaves room only for a few words.
func staticSummary(c *ui.Context, p *usageProvider, right bool) {
	if p == nil {
		ui.Spacer(c).Fill()
		return
	}
	ui.Row(c).Grow(1).Clip().AlignItems(ui.Center).Children(func() {
		if right {
			ui.Spacer(c).Fill()
		}
		ui.Row(c).Width(6).Height(6).Radius(3).Background(providerColor(p.ID))
		ui.Text(c, p.Name).FontSize(10.5).TextColor(islandWhite(0.72)).PaddingStart(4)
		if w, ok := p.worst(); ok {
			ui.Text(c, formatPercent(w.Used)).FontSize(10.5).FontWeight(600).
				TextColor(severityColor(w.Used)).PaddingStart(4)
		} else {
			ui.Text(c, "—").FontSize(10.5).TextColor(islandWhite(0.4)).PaddingStart(4)
		}
		if !right {
			ui.Spacer(c).Fill()
		}
	})
}

func expandedIsland(c *ui.Context, d islandData) ui.Element {
	w := islandExpandedWidth
	if d.notchW > 0 && d.notchW+430 > w {
		w = d.notchW + 430
	}
	n := len(d.providers)
	if n == 0 {
		n = 1
	}
	h := 32 + 12 + 20 + 8 + n*52 + (n-1)*8 + 20 + 12
	return ui.Column(c).Fill().Children(func() {
		ui.Column(c).Width(float32(w)).Height(float32(h+islandTopInset)).
			Translate(0, -islandTopInset).Radius(30).Background(black()).
			Padding(islandTopInset, 0, 0, 0).Children(func() {
			ui.Column(c).Fill().Padding(12, 18, 12, 18).Gap(8).Children(func() {
				usageHeader(c, d)
				if len(d.providers) == 0 {
					ui.Row(c).Height(52).AlignItems(ui.Center).Children(func() {
						ui.Text(c, locales.IslandNoUsage()).FontSize(11.5).TextColor(islandWhite(0.45))
					})
				}
				for _, p := range d.providers {
					providerBlock(c, p)
				}
				ui.Spacer(c).Fill()
				usageFooter(c, d)
			})
		})
	})
}

func usageHeader(c *ui.Context, d islandData) {
	ui.Row(c).Height(20).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.IslandUsage()).FontSize(11).FontWeight(600).TextColor(islandWhite(0.45))
		ui.Spacer(c).Fill()
		if d.at.IsZero() {
			ui.Text(c, locales.IslandUpdating()).FontSize(9.5).TextColor(islandWhite(0.3))
		} else {
			ui.Text(c, locales.IslandUpdated(elapsedTime(d.at))).FontSize(9.5).TextColor(islandWhite(0.3))
		}
	})
}

func usageFooter(c *ui.Context, d islandData) {
	ui.Row(c).Height(20).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "OpenCode · Ollama").FontSize(9.5).TextColor(islandWhite(0.25))
		ui.Spacer(c).Fill()
		refresh := ui.Text(c, "↻  "+locales.IslandRefresh()).FontSize(9.5).TextColor(islandWhite(0.4)).
			Cursor(ui.CursorPointer)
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

func providerBlock(c *ui.Context, p usageProvider) {
	ui.Column(c).Height(52).Gap(4).Children(func() {
		ui.Row(c).Height(26).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Width(26).Height(26).Radius(7).Background(providerColor(p.ID)).
				AlignItems(ui.Center).AlignContent(ui.Center).Children(func() {
				ui.Text(c, providerMark(p.ID)).FontSize(10).FontWeight(600).TextColor(islandWhite(0.95))
			})
			ui.Text(c, p.Name).FontSize(12.5).FontWeight(600).TextColor(islandWhite(0.95))
			if p.Plan != "" {
				ui.Text(c, p.Plan).FontSize(9.5).FontWeight(600).TextColor(islandWhite(0.5)).
					Background(islandWhite(0.08)).Padding(2, 5).Radius(4)
			}
			ui.Spacer(c).Fill()
			if w, ok := p.worst(); ok {
				ui.Text(c, formatPercent(w.Used)).FontSize(12).FontWeight(600).TextColor(severityColor(w.Used))
			}
		})
		ui.Row(c).PaddingStart(34).Height(16).Gap(12).AlignItems(ui.Center).Children(func() {
			if p.Err != "" && len(p.Windows) == 0 {
				ui.Text(c, p.Err).FontSize(10).TextColor(ui.RGBA(255, 130, 120, 1))
			} else {
				for _, w := range p.Windows {
					usageWindowView(c, w)
				}
			}
			ui.Spacer(c).Fill()
			if len(p.Windows) > 0 {
				if w, ok := p.worst(); ok && !w.ResetsAt.IsZero() {
					ui.Text(c, locales.IslandResets(relativeTime(w.ResetsAt))).FontSize(9.5).TextColor(islandWhite(0.32))
				}
			}
			if p.Balance != "" {
				ui.Text(c, p.Balance).FontSize(9.5).TextColor(islandWhite(0.32))
			}
		})
	})
}

func usageWindowView(c *ui.Context, w usageWindow) {
	ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
		ui.Text(c, w.Label).FontSize(9.5).TextColor(islandWhite(0.35))
		ui.Row(c).Width(34).Height(3).Radius(2).Background(islandWhite(0.13)).Children(func() {
			fill := float32(34 * w.Used / 100)
			if fill < 1 && w.Used > 0 {
				fill = 1
			}
			ui.Row(c).Width(fill).Height(3).Radius(2).Background(severityColor(w.Used))
		})
		if w.HasMoney {
			ui.Text(c, fmt.Sprintf("$%.2f / $%.0f", w.UsedUSD, w.LimitUSD)).FontSize(9.5).TextColor(islandWhite(0.8))
		} else {
			ui.Text(c, formatPercent(w.Used)).FontSize(10).TextColor(islandWhite(0.8))
		}
	})
}

func providerColor(id string) ui.Color {
	switch id {
	case "opencode":
		return ui.RGBA(72, 118, 255, 1)
	case "ollama":
		return ui.RGBA(120, 132, 148, 1)
	}
	return ui.RGBA(90, 90, 100, 1)
}

func providerMark(id string) string {
	switch id {
	case "opencode":
		return "OC"
	case "ollama":
		return "Ol"
	}
	return "·"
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

func formatPercent(p float64) string {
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
