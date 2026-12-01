package main

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/justdoswift/gexi/locales"
)

// usageMenu shows the coding plans in a menu bar item instead of the island,
// for a Mac without a notch and for anyone who picks it in Settings › Usage.
// The menu is native, so it opens, highlights and closes the way the system's
// own menus do.
type usageMenu struct {
	w     *workspace
	usage *usageStore
	stop  chan struct{}

	mu     sync.Mutex
	tray   *mygo.Tray
	closed bool
}

func newUsageMenu(w *workspace) *usageMenu {
	m := &usageMenu{w: w, usage: &usageStore{accounts: func() []usageAccount { return w.settings.UsageAccounts }, report: w.rememberUsage}, stop: make(chan struct{})}
	m.usage.changed = func() {
		w.onMain(func() { m.refresh() })
	}
	return m
}

func (m *usageMenu) start() {
	icon, err := iconFiles.ReadFile("icons/chart-tray.png")
	if err != nil {
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "usage",
		Icon:           icon,
		IconIsTemplate: true,
		ToolTip:        locales.IslandUsage(),
	})
	if err != nil {
		return
	}
	m.mu.Lock()
	m.tray = tray
	m.mu.Unlock()

	m.refresh()
	m.usage.refresh()
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				m.usage.refresh()
			case <-m.stop:
				return
			}
		}
	}()
}

// refresh rebuilds the menu from the last snapshot. It runs on the main
// thread, where the native menu is changed.
func (m *usageMenu) refresh() {
	m.mu.Lock()
	tray := m.tray
	closed := m.closed
	m.mu.Unlock()
	if tray == nil || closed {
		return
	}
	providers, at, _ := m.usage.snapshot()
	providers = shownProviders(providers)

	header := locales.IslandUsage()
	if !at.IsZero() {
		header = locales.IslandUpdated(elapsedTime(at))
	}
	items := []*mygo.MenuItem{{Label: header, Disabled: true}}
	items = append(items, mygo.Separator())
	if len(providers) == 0 {
		items = append(items, &mygo.MenuItem{Label: locales.IslandNoUsage(), Disabled: true})
	}
	for _, p := range providers {
		items = append(items, usageMenuProvider(p))
	}
	items = append(items, mygo.Separator())
	items = append(items, &mygo.MenuItem{
		Label: locales.IslandRefresh(),
		Click: func(*mygo.MenuItem, *mygo.Window) { m.usage.refresh() },
	})
	items = append(items, &mygo.MenuItem{
		Label: locales.SettingsTitle(),
		Click: func(*mygo.MenuItem, *mygo.Window) { m.w.openSettings() },
	})
	items = append(items, mygo.Separator())
	items = append(items, &mygo.MenuItem{Role: mygo.RoleQuit})
	tray.SetMenu(mygo.NewMenu(items))
}

// usageMenuProvider is one plan's row: what is left of its month, and a
// submenu with each window's remainder, pace and reset.
func usageMenuProvider(p usageProvider) *mygo.MenuItem {
	item := &mygo.MenuItem{Label: p.Name, Subtitle: p.Plan}
	w, ok := p.headline()
	if !ok {
		item.Disabled = true
		item.Badge = p.Balance
		return item
	}
	item.Badge = leftText(w)
	for _, one := range p.Windows {
		item.Submenu = append(item.Submenu, &mygo.MenuItem{
			Label:    one.Label,
			Subtitle: paceText(one),
			Badge:    leftText(one),
			Disabled: true,
		})
	}
	if !w.ResetsAt.IsZero() {
		item.Submenu = append(item.Submenu, mygo.Separator())
		item.Submenu = append(item.Submenu, &mygo.MenuItem{
			Label:    locales.IslandResets(relativeTime(w.ResetsAt)),
			Disabled: true,
		})
	}
	return item
}

func (m *usageMenu) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stop)
	tray := m.tray
	m.tray = nil
	m.mu.Unlock()
	if tray != nil {
		tray.Destroy()
	}
}
