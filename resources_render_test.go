package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func TestResourcePanelRendersAgentColumn(t *testing.T) {
	w := &workspace{
		resOpen: true,
		resSample: resourceMeter{
			gexi: resourceRow{title: "GEXI", memoryBytes: 86 << 20, cpu: 1.2, procs: 1},
			panes: []resourceRow{
				{title: "pi session", memoryBytes: 200 << 20, cpu: 5, procs: 2, kernel: "pi", agent: "Sweet"},
				{title: "pig session", memoryBytes: 60 << 20, cpu: 1, procs: 2, kernel: "pig", agent: "Sweet"},
				{title: "go session", memoryBytes: 40 << 20, cpu: 1, procs: 2, agent: "sweet-go"},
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
		locales.ResourceAgent(),
		locales.ResourceProcess(),
		locales.ResourceMemory(),
		locales.ResourceCPU(),
		"sweet", "sweet-pig", "sweet-go", "—",
	} {
		if !tester.HasText(want) {
			t.Fatalf("resource panel does not show %q; it shows %q", want, tester.Texts())
		}
	}
	for _, unwanted := range []string{"Kernel", "内核"} {
		if tester.HasText(unwanted) {
			t.Fatalf("resource panel still shows kernel header %q; it shows %q", unwanted, tester.Texts())
		}
	}
}
