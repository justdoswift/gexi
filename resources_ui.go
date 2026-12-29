package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

const (
	// resourcePanelWidth follows the chosen "compact instrument" direction:
	// wide enough for a monospace terminal name, a type column and two
	// inline ratios.
	resourcePanelWidth float32 = 498
	// The two metric columns are right-aligned; the name column takes what
	// is left.
	resourceTypeCol   float32 = 44
	resourceMemoryCol float32 = 88
	resourceCPUCol    float32 = 62
	resourceColGap    float32 = 10
	resourceInset     float32 = 15
	resourceMonoFont          = "SF Mono, Menlo, monospace"
	// Every row of the ledger is one consumer: the app or one pane, all at
	// the same level and the same height, so the rows add up to the strip.
	resourceRowH float32 = 32
)

// resourcePopover anchors the resource usage panel under the gauge button
// beside search. PopoverBase closes it on a click outside or Escape and
// hands the button back the press that closes an open popover.
func (w *workspace) resourcePopover(tk tokens, anchor ui.Element) {
	if w.resOpen == nil {
		w.resOpen = ui.NewSignal(false)
	}
	ui.PopoverBase(anchor, w.resOpen, func(panel ui.Element) {
		// A floating surface takes the paper stepped off the page, not the
		// page's own colour: the same recipe as the checkpoints card, so a
		// hairline and a soft shadow are what lift it rather than a grey
		// outline on warm paper.
		shadow := alpha(style.RGB(0, 0, 0), 0.14)
		if tk.Dark {
			shadow = alpha(style.RGB(0, 0, 0), 0.42)
		}
		panel = panel.Style(style.Width(resourcePanelWidth), style.Overflow(style.Clip), style.Radius(12),
			style.BorderWidth(1), style.BorderColor(tk.Border), style.Background(floatingFill(tk)),
			style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: shadow}))
		panel.Children(func() {
			ui.Dynamic(func() {
				w.resSignal().Get()
				w.resourcePanel(tk)
			})
		})
	})
}

// resourcePanel draws one reading of the popover: the header with the
// reclaim button, an inverted total strip, and the flat ledger of who uses
// that total. The figures are replaced every second while it stays open.
func (w *workspace) resourcePanel(tk tokens) {
	m := w.resSample
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		w.resourceHeader(tk, m)
		if m.loading {
			ui.Text(locales.ResourceSampling()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.Padding(0, resourceInset, 14, resourceInset))
			return
		}
		if m.err != "" {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, resourceInset, 14, resourceInset), style.Gap(6)).Children(func() {
				ui.Text(locales.ResourceFailed()).Style(style.FontSize(12), style.TextColor(tk.Foreground))
				ui.Text(m.err).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.Width(0), style.MinWidth(style.Percent(100)))
			})
			return
		}
		resourceTotalStrip(tk, m)
		resourceProcesses(tk, m)
	})
}

func (w *workspace) resourceHeader(tk tokens, m resourceMeter) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(15, resourceInset, 11, resourceInset), style.Align(style.Center), style.Gap(9)).Children(func() {
		if src := iconSource("gauge", colorHex(tk.Background)); src != nil {
			ui.Box().Style(style.Width(24), style.Height(24), style.Radius(7), style.Background(tk.Foreground), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
			})
		}
		ui.Text(locales.ResourceUsage()).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(tk.Foreground), style.SingleLine(true))
		ui.Spacer()
		if !m.loading && m.err == "" {
			outlineIconButton(tk, "leaf", locales.ResourceReclaim(), func() { w.reclaimIdleMemory() })
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(tk.Working))
				ui.Text(locales.ResourceLive()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.SingleLine(true))
			})
		}
	})
}

// resourceTotalStrip puts both totals on the ink ground. The label and unit
// sit back at two thirds, so 973 MB and 45.6% CPU read first in either theme.
func resourceTotalStrip(tk tokens, m resourceMeter) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, 12, 10, 12)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(9, 12), style.Radius(12), style.Background(tk.Foreground), style.Align(style.Center), style.Gap(11)).Children(func() {
			ui.Text(locales.ResourceTotal()).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(tk.Background.Alpha(0.68)), style.SingleLine(true))
			memValue, memUnit := splitResourceQuantity(formatResourceBytes(m.totalMemory))
			resourceSummaryMetric(memValue, memUnit, tk.Background)
			ui.Spacer()
			cpuValue, _ := splitResourceQuantity(formatResourceCPU(m.totalCPU))
			resourceSummaryMetric(cpuValue, locales.ResourceCPU(), tk.Background)
		})
	})
}

func resourceSummaryMetric(value, unit string, color style.Color) {
	ui.Row().Style(style.Align(style.Baseline), style.Gap(4)).Children(func() {
		ui.Text(value).Style(style.FontSize(18), style.FontWeight(600), style.TextColor(color), style.SingleLine(true), style.FontFeatures("tnum"))
		if unit != "" {
			ui.Text(unit).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(color.Alpha(0.66)), style.SingleLine(true))
		}
	})
}

// splitResourceQuantity separates a formatted reading into its large value
// and its smaller unit ("973 MB" becomes "973" and "MB").
func splitResourceQuantity(s string) (value, unit string) {
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// resourceProcesses draws the ledger below the total strip as one flat list:
// the app (APP) first, then every terminal and Sweet App pane (CLI) in
// sidebar order. Every row is a sibling and the rows add up to the total.
func resourceProcesses(tk tokens, m resourceMeter) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(1, 0, 10, 0)).Children(func() {
		resourceColumnHeader(tk)
		resourceAppRow(tk, m)
		rows := resourceLedgerRows(m)
		if len(rows) == 0 {
			ui.Row().Style(style.Width(style.Fill), style.Padding(0, resourceInset, 4, resourceInset)).Children(func() {
				ui.Text(locales.ResourceNoTerminals()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.SingleLine(true))
			})
			return
		}
		for _, pane := range rows {
			resourcePaneRow(tk, m, pane)
		}
	})
}

// resourceLedgerRows returns the panes in one list. The sampler fills items
// in sidebar order; a hand-built meter in tests may only set panes and
// sweetPanes.
func resourceLedgerRows(m resourceMeter) []resourceRow {
	if len(m.items) > 0 {
		return m.items
	}
	rows := make([]resourceRow, 0, len(m.panes)+len(m.sweetPanes))
	rows = append(rows, m.panes...)
	for _, p := range m.sweetPanes {
		p.sweet = true
		rows = append(rows, p)
	}
	return rows
}

func resourceColumnHeader(tk tokens) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, resourceInset, 5, resourceInset), style.Align(style.Center), style.Gap(resourceColGap)).Children(func() {
		ui.Text(locales.ResourceItem()).Style(style.FontSize(11.5), style.TextColor(tk.MutedForeground), style.SingleLine(true), style.Shrink(1), style.Grow(1))
		ui.Text(locales.ResourceType()).Style(style.FontSize(11.5), style.TextColor(tk.MutedForeground), style.SingleLine(true), style.Width(resourceTypeCol), style.NoShrink(true))
		ui.Text(locales.ResourceMemory()).Style(style.FontSize(11.5), style.TextColor(tk.MutedForeground), style.SingleLine(true), style.TextAlign(style.End), style.Width(resourceMemoryCol), style.NoShrink(true)).
			Tooltip(locales.ResourceMemoryTip())
		ui.Text(locales.ResourceCPU()).Style(style.FontSize(11.5), style.TextColor(tk.MutedForeground), style.SingleLine(true), style.TextAlign(style.End), style.Width(resourceCPUCol), style.NoShrink(true))
	})
}

// resourceAppRow is the app's own share: GEXI and its non-terminal helpers.
func resourceAppRow(tk tokens, m resourceMeter) {
	ui.Row().Style(style.Width(style.Fill), style.Height(resourceRowH), style.Padding(0, resourceInset), style.Align(style.Center), style.Gap(resourceColGap)).Children(func() {
		ui.Text(locales.ResourceGexiApp()).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(tk.Foreground), style.SingleLine(true), style.Shrink(1), style.Grow(1)).TruncateMiddle()
		resourceTypeCell(tk, locales.ResourceHostTag())
		resourceMetricCell(tk, formatResourceBytes(m.gexi.memoryBytes),
			resourceMemoryRatio(m.gexi.memoryBytes, m.totalMemory), resourceMemoryCol,
			12.5, 500, tk.Foreground, 0.66, 3)
		resourceMetricCell(tk, formatResourceCPU(m.gexi.cpu),
			resourceCPURatio(m.gexi.cpu), resourceCPUCol,
			12.5, 500, tk.Foreground, 0.66, 3)
	})
}

// resourcePaneRow is one terminal or Sweet App pane: its name in the
// terminal face, its type, then its readings.
func resourcePaneRow(tk tokens, m resourceMeter, p resourceRow) {
	ui.Row().Style(style.Width(style.Fill), style.Height(resourceRowH), style.Padding(0, resourceInset), style.Align(style.Center), style.Gap(resourceColGap)).Children(func() {
		ui.Text(p.title).Style(style.Font(resourceMonoFont), style.FontSize(12), style.TextColor(tk.Foreground.Alpha(0.86)), style.SingleLine(true), style.Shrink(1), style.Grow(1)).TruncateMiddle().Tooltip(p.title)
		resourceTypeCell(tk, resourceRowType(p))
		resourceMetricCell(tk, formatResourceBytes(p.memoryBytes),
			resourceMemoryRatio(p.memoryBytes, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.36, 2)
		resourceMetricCell(tk, formatResourceCPU(p.cpu),
			resourceCPURatio(p.cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.36, 2)
	})
}

// resourceRowType is the kind of consumer a row is: the embedded Sweet App
// is APP, every terminal pane (sweet-bolt and shells) is CLI. The GEXI host
// row uses ResourceHostTag separately.
func resourceRowType(p resourceRow) string {
	if p.sweet {
		return locales.ResourceAppTag()
	}
	return locales.ResourceCLITag()
}

// resourceTypeCell is the quiet type column shared by every row.
func resourceTypeCell(tk tokens, kind string) {
	ui.Text(kind).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(tk.MutedForeground), style.SingleLine(true), style.Width(resourceTypeCol), style.NoShrink(true))
}

// resourceMetricCell stacks a right-aligned reading over its ratio bar: the
// memory bar is the row's share of the total memory, the CPU bar is its
// percentage of one core, the same unit the footer explains.
func resourceMetricCell(tk tokens, value string, ratio, width, size float32, weight int, color style.Color, fillAlpha, barH float32) {
	ui.Column().Style(style.Width(width), style.NoShrink(true), style.Align(style.End), style.Gap(4)).Children(func() {
		ui.Text(value).Style(style.FontSize(size), style.FontWeight(style.Weight(weight)), style.TextColor(color), style.SingleLine(true), style.TextAlign(style.End), style.FontFeatures("tnum"))
		ui.Box().Style(style.Width(width), style.Height(barH)).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 {
				return
			}
			radius := r.H / 2
			p.Fill(r, tk.Foreground.Alpha(0.085), radius)
			if ratio <= 0 {
				return
			}
			if ratio > 1 {
				ratio = 1
			}
			w := r.W * ratio
			if w < r.H {
				w = r.H
			}
			if w > r.W {
				w = r.W
			}
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, tk.Foreground.Alpha(fillAlpha), radius)
		})
	})
}

func resourceMemoryRatio(bytes, total int64) float32 {
	if bytes <= 0 || total <= 0 {
		return 0
	}
	ratio := float64(bytes) / float64(total)
	if ratio > 1 {
		return 1
	}
	return float32(ratio)
}

// resourceCPURatio keeps the CPU bar on the unit the footer states: 100% is
// one fully busy core, so an idle machine draws short bars instead of a full
// one, and a busy multi-core pane saturates the track.
func resourceCPURatio(p float64) float32 {
	if p <= 0 || p != p {
		return 0
	}
	ratio := p / 100
	if ratio > 1 {
		return 1
	}
	return float32(ratio)
}
