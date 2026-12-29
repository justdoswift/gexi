package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func TestResourcePanelRendersFlatLedger(t *testing.T) {
	w := &workspace{
		resOpen: ui.NewSignal(true),
		resSample: resourceMeter{
			gexi: resourceRow{title: "GEXI", memoryBytes: 86 << 20, cpu: 1.2, procs: 1},
			panes: []resourceRow{
				{title: "pi session", memoryBytes: 200 << 20, cpu: 5, procs: 2, kernel: "pi", agent: "Sweet"},
				{title: "bolt session", memoryBytes: 60 << 20, cpu: 1, procs: 2, kernel: "pi", agent: "sweet-bolt"},
				{title: "shell", memoryBytes: 4 << 20, cpu: 0, procs: 1},
			},
			sweetPanes: []resourceRow{
				{title: "重构资源占用弹窗", memoryBytes: 40 << 20, cpu: 0.5, procs: 1, kernel: "pi", agent: "Sweet"},
			},
			termMemory:  264 << 20,
			termCPU:     6,
			sweetMemory: 40 << 20,
			sweetCPU:    0.5,
			totalMemory: 390 << 20,
			totalCPU:    7.7,
		},
	}
	tester := ui.NewTester(func() {
		c := ui.Current()
		w.resourcePanel(themeTokens(c.Theme()))
	}, 520, 560)
	tester.Frame()
	tester.Frame()
	for _, want := range []string{
		locales.ResourceItem(),
		locales.ResourceType(),
		locales.ResourceMemory(),
		locales.ResourceCPU(),
		locales.ResourceGexiApp(),
		locales.ResourceHostTag(),
		locales.ResourceAppTag(),
		locales.ResourceCLITag(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("resource panel does not show %q; it shows %q", want, tester.Texts())
		}
	}
	for _, unwanted := range []string{
		"Kernel", "内核", locales.ResourceAgent(), "—",
		// No group headings, subtotals or tree: app and panes share one list.
		locales.ResourceTerminals(), "264 MB",
		// The agent product name is not printed after the name any more.
		"sweet", "sweet-bolt", locales.ResourceSweetApp(),
		// The footer note is gone; reclaim lives in the header as an icon.
		locales.ResourceNote(),
	} {
		if tester.HasText(unwanted) {
			t.Fatalf("resource panel should not show %q; it shows %q", unwanted, tester.Texts())
		}
	}
	texts := tester.Texts()
	index := func(s string) int {
		for i, text := range texts {
			if text == s {
				return i
			}
		}
		return -1
	}
	app := index(locales.ResourceGexiApp())
	order := []string{"pi session", "bolt session", "shell", "重构资源占用弹窗"}
	prev := app
	if app < 0 {
		t.Fatalf("app row missing: %q", texts)
	}
	for _, title := range order {
		at := index(title)
		if at < 0 || at < prev {
			t.Fatalf("flat ledger order broken at %q (app=%d, prev=%d): %q", title, app, prev, texts)
		}
		prev = at
	}
	joined := strings.Join(texts, "\n")
	for _, reading := range []string{"200 MB", "60.0 MB", "4.0 MB", "40.0 MB"} {
		if n := strings.Count(joined, reading); n != 1 {
			t.Fatalf("reading %q appears %d times, want 1: %q", reading, n, texts)
		}
	}
	// Type is its own column: the GEXI host is HOST, the Sweet App pane is
	// APP, the three terminal panes are CLI.
	if n := strings.Count(joined, locales.ResourceHostTag()); n != 1 {
		t.Fatalf("HOST appears %d times, want 1 (GEXI host): %q", n, texts)
	}
	if n := strings.Count(joined, locales.ResourceAppTag()); n != 1 {
		t.Fatalf("APP appears %d times, want 1 (Sweet App pane): %q", n, texts)
	}
	if n := strings.Count(joined, locales.ResourceCLITag()); n != 3 {
		t.Fatalf("CLI appears %d times, want 3 terminal panes: %q", n, texts)
	}
}
