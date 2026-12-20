package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

const (
	// resourcePanelWidth keeps the popover a small surface beside the sidebar:
	// wide enough for a pane name and three numeric readings, not a panel.
	resourcePanelWidth float32 = 328
	// resourceMemoryCol and resourceCPUCol are the two right-aligned numeric
	// columns; the name column takes what is left.
	resourceMemoryCol float32 = 78
	resourceCPUCol    float32 = 48
	resourceColGap    float32 = 10
)

// resourcePopover anchors the resource usage panel under the gauge button
// beside search. PopoverBase closes it on a click outside or Escape and
// hands the button back the press that closes an open popover.
func (w *workspace) resourcePopover(c *ui.Context, tk tokens, anchor ui.Element) {
	ui.PopoverBase(c, anchor, &w.resOpen, func(panel ui.Element) {
		// A floating surface takes the paper stepped off the page, not the
		// page's own colour: the same recipe as the checkpoints card, so a
		// hairline and a soft shadow are what lift it rather than a grey
		// outline on warm paper.
		shadow := alpha(ui.RGB(0, 0, 0), 0.14)
		if tk.Dark {
			shadow = alpha(ui.RGB(0, 0, 0), 0.42)
		}
		panel = panel.Width(resourcePanelWidth).Clip().Radius(12).
			Border(1, tk.Border).Background(floatingFill(tk)).
			Shadow(0, 6, 20, 0, shadow)
		panel.Children(func() { w.resourcePanel(c, tk) })
	})
}

// resourcePanel draws one reading of the popover: the app's own usage, each
// live terminal, the terminals' subtotal and the grand total. The figures
// are replaced every second while the popover stays open.
func (w *workspace) resourcePanel(c *ui.Context, tk tokens) {
	m := w.resSample
	ui.Column(c).FillWidth().Padding(12, 12, 10, 12).Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if src := iconSource("gauge", colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(13).Height(13)
			}
			ui.Text(c, locales.ResourceUsage()).FontSize(12).FontWeight(600).TextColor(tk.Foreground)
			ui.Spacer(c)
			if !m.loading && m.err == "" {
				ui.Box(c).Width(5).Height(5).Radius(2.5).Background(tk.Working)
				ui.Text(c, locales.ResourceLive()).FontSize(10.5).TextColor(tk.MutedForeground)
			}
		})
		if m.loading {
			ui.Text(c, locales.ResourceSampling()).FontSize(12).TextColor(tk.MutedForeground).Padding(0, 1, 2, 1)
			return
		}
		if m.err != "" {
			ui.Text(c, locales.ResourceFailed()).FontSize(12).TextColor(tk.Foreground)
			ui.Text(c, m.err).FontSize(11).TextColor(tk.MutedForeground).Width(0).MinWidthPercent(100)
			return
		}
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			resourceColumns(c, tk, "", locales.ResourceMemory(), locales.ResourceCPU(), tk.MutedForeground, 10.5, 400)
			resourceColumns(c, tk, m.gexi.title, formatResourceBytes(m.gexi.memoryBytes), formatResourceCPU(m.gexi.cpu), tk.Foreground, 12, 400)
			ui.Box(c).Height(1).FillWidth().Background(tk.Border)
			label := locales.ResourceTerminals()
			if n := len(m.panes); n > 0 {
				label = fmt.Sprintf("%s · %d", label, n)
			}
			resourceColumns(c, tk, label, formatResourceBytes(m.termMemory), formatResourceCPU(m.termCPU), tk.Foreground, 12, 400)
			if len(m.panes) == 0 {
				ui.Text(c, locales.ResourceNoTerminals()).FontSize(12).TextColor(tk.MutedForeground).Padding(0, 1, 2, 1)
			} else {
				for _, p := range m.panes {
					resourcePaneRow(c, tk, p)
				}
			}
			ui.Box(c).Height(1).FillWidth().Background(tk.Border)
			resourceColumns(c, tk, locales.ResourceTotal(), formatResourceBytes(m.totalMemory), formatResourceCPU(m.totalCPU), tk.Foreground, 12.5, 600)
		})
		ui.Text(c, locales.ResourceNote()).FontSize(10.5).TextColor(tk.MutedForeground).
			LineHeight(1.35).Width(0).MinWidthPercent(100)
	})
}

// resourceColumns is a row of the usage table: a label that takes the room
// left over, then memory and CPU in two right-aligned columns. Passing an
// empty label and the muted colour draws the column headings.
func resourceColumns(c *ui.Context, tk tokens, name, mem, cpu string, color ui.Color, size float32, weight int) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Text(c, name).FontSize(size).FontWeight(weight).TextColor(color).
			SingleLine().TruncateMiddle().Shrink(1).Grow(1)
		ui.Text(c, mem).FontSize(size).FontWeight(weight).TextColor(color).
			SingleLine().TextAlign(ui.End).Width(resourceMemoryCol).Shrink(0)
		ui.Text(c, cpu).FontSize(size).FontWeight(weight).TextColor(color).
			SingleLine().TextAlign(ui.End).Width(resourceCPUCol).Shrink(0)
	})
}

// resourcePaneRow is one terminal's line under the terminals subtotal: the
// pane's title, indented, with its tree's physical memory and CPU.
func resourcePaneRow(c *ui.Context, tk tokens, p resourceRow) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(resourceColGap).PaddingStart(10).Children(func() {
		ui.Text(c, p.title).FontSize(12).TextColor(tk.MutedForeground).
			SingleLine().TruncateMiddle().Shrink(1).Grow(1).Tooltip(p.title)
		ui.Text(c, formatResourceBytes(p.memoryBytes)).FontSize(12).TextColor(tk.Foreground).
			SingleLine().TextAlign(ui.End).Width(resourceMemoryCol).Shrink(0)
		ui.Text(c, formatResourceCPU(p.cpu)).FontSize(12).TextColor(tk.Foreground).
			SingleLine().TextAlign(ui.End).Width(resourceCPUCol).Shrink(0)
	})
}
