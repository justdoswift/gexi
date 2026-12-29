package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func TestResourcePanelRendersLedgerStructure(t *testing.T) {
	w := &workspace{
		resOpen: true,
		resSample: resourceMeter{
			gexi: resourceRow{title: "GEXI", memoryBytes: 86 << 20, cpu: 1.2, procs: 1},
			panes: []resourceRow{
				{title: "pi session", memoryBytes: 200 << 20, cpu: 5, procs: 2, kernel: "pi", agent: "Sweet"},
				{title: "bolt session", memoryBytes: 60 << 20, cpu: 1, procs: 2, kernel: "pi", agent: "sweet-bolt"},
				{title: "shell", memoryBytes: 4 << 20, cpu: 0, procs: 1},
			},
			termMemory:  264 << 20,
			termCPU:     6,
			totalMemory: 350 << 20,
			totalCPU:    7.2,
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		w.resourcePanel(c, themeTokens(c.Theme()))
	}, 520, 560)
	tester.Frame()
	tester.Frame()
	for _, want := range []string{
		locales.ResourceItem(),
		locales.ResourceMemory(),
		locales.ResourceCPU(),
		locales.ResourceGexiApp(),
		locales.ResourceTerminals(),
		// Agent is a quiet tag on each pane row now, not a column.
		"sweet", "sweet-bolt",
	} {
		if !tester.HasText(want) {
			t.Fatalf("resource panel does not show %q; it shows %q", want, tester.Texts())
		}
	}
	for _, unwanted := range []string{"Kernel", "内核", locales.ResourceAgent(), "—"} {
		if tester.HasText(unwanted) {
			t.Fatalf("resource panel should not show %q; it shows %q", unwanted, tester.Texts())
		}
	}
	// The app row and the terminal group are siblings in the ledger: the
	// group subtotal comes after the app row, not nested under its numbers,
	// and every pane keeps its own row under the group.
	texts := tester.Texts()
	index := func(s string) int {
		for i, text := range texts {
			if text == s {
				return i
			}
		}
		return -1
	}
	app, group, pane := index(locales.ResourceGexiApp()), index(locales.ResourceTerminals()), index("pi session")
	if app < 0 || group < 0 || pane < 0 || !(app < group && group < pane) {
		t.Fatalf("ledger order is app=%d group=%d pane=%d; texts = %q", app, group, pane, texts)
	}
	if !tester.HasText("264 MB") || !tester.HasText("200 MB") || !tester.HasText("60.0 MB") {
		t.Fatalf("ledger is missing the group subtotal or its panes: %q", texts)
	}
	// A group with several panes prints its subtotal once, then each pane.
	if n := strings.Count(strings.Join(texts, "\n"), "264 MB"); n != 1 {
		t.Fatalf("group subtotal appears %d times, want 1: %q", n, texts)
	}
}
