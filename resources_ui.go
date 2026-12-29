package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

const (
	// resourcePanelWidth follows the chosen "compact instrument" direction:
	// wide enough for a monospace terminal name, its agent tag and two
	// inline ratios.
	resourcePanelWidth float32 = 498
	// The two metric columns are right-aligned; the name column takes what
	// is left.
	resourceMemoryCol float32 = 88
	resourceCPUCol    float32 = 62
	resourceColGap    float32 = 10
	resourceInset     float32 = 15
	resourceMonoFont          = "SF Mono, Menlo, monospace"

	// The list is a ledger of the total: the app and each group subtotal are
	// top-level rows that add up to the strip above, and a group's panes are
	// its indented leaves. A group with a single pane only shows a caption
	// so the same reading is not printed twice.
	resourceRowTop   float32 = 34 // GEXI app row
	resourceRowTotal float32 = 32 // group subtotal row (two or more panes)
	resourceRowLeaf  float32 = 30 // one pane under its group
	resourceCaption  float32 = 26 // group label when it carries no subtotal
	resourceRailW    float32 = 11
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

// resourcePanel draws one reading of the popover: the header, an inverted
// total strip, the ledger of what makes up that total, and the footer. The
// figures are replaced every second while the popover stays open.
func (w *workspace) resourcePanel(c *ui.Context, tk tokens) {
	m := w.resSample
	ui.Column(c).FillWidth().Children(func() {
		resourceHeader(c, tk, m)
		if m.loading {
			ui.Text(c, locales.ResourceSampling()).FontSize(12).TextColor(tk.MutedForeground).
				Padding(0, resourceInset, 14, resourceInset)
			return
		}
		if m.err != "" {
			ui.Column(c).FillWidth().Padding(0, resourceInset, 14, resourceInset).Gap(6).Children(func() {
				ui.Text(c, locales.ResourceFailed()).FontSize(12).TextColor(tk.Foreground)
				ui.Text(c, m.err).FontSize(12).TextColor(tk.MutedForeground).Width(0).MinWidthPercent(100)
			})
			return
		}
		resourceTotalStrip(c, tk, m)
		resourceProcesses(c, tk, m)
		w.resourceFooter(c, tk)
	})
}

func resourceHeader(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Row(c).FillWidth().Padding(15, resourceInset, 11, resourceInset).
		AlignItems(ui.Center).Gap(9).Children(func() {
		if src := iconSource("gauge", colorHex(tk.Background)); src != nil {
			ui.Box(c).Width(24).Height(24).Radius(7).Background(tk.Foreground).Center().Children(func() {
				ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
			})
		}
		ui.Text(c, locales.ResourceUsage()).FontSize(14).FontWeight(600).
			TextColor(tk.Foreground).SingleLine()
		ui.Spacer(c)
		if !m.loading && m.err == "" {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Width(6).Height(6).Radius(3).Background(tk.Working)
				ui.Text(c, locales.ResourceLive()).FontSize(12).TextColor(tk.MutedForeground).SingleLine()
			})
		}
	})
}

// resourceTotalStrip puts both totals on the ink ground. The label and unit
// sit back at two thirds, so 973 MB and 45.6% CPU read first in either theme.
func resourceTotalStrip(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Column(c).FillWidth().Padding(0, 12, 10, 12).Children(func() {
		ui.Row(c).FillWidth().Padding(9, 12).Radius(12).Background(tk.Foreground).
			AlignItems(ui.Center).Gap(11).Children(func() {
			ui.Text(c, locales.ResourceTotal()).FontSize(12).FontWeight(500).
				TextColor(tk.Background.Alpha(0.68)).SingleLine()
			memValue, memUnit := splitResourceQuantity(formatResourceBytes(m.totalMemory))
			resourceSummaryMetric(c, memValue, memUnit, tk.Background)
			ui.Spacer(c)
			cpuValue, _ := splitResourceQuantity(formatResourceCPU(m.totalCPU))
			resourceSummaryMetric(c, cpuValue, locales.ResourceCPU(), tk.Background)
		})
	})
}

func resourceSummaryMetric(c *ui.Context, value, unit string, color ui.Color) {
	ui.Row(c).AlignItems(ui.Baseline).Gap(4).Children(func() {
		ui.Text(c, value).FontSize(18).FontWeight(600).TextColor(color).
			SingleLine().FontFeatures("tnum")
		if unit != "" {
			ui.Text(c, unit).FontSize(12).FontWeight(500).TextColor(color.Alpha(0.66)).SingleLine()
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

// resourceProcesses draws the ledger below the total strip: the app row,
// then the terminal group and the Sweet App group. The app and every group
// subtotal are siblings at the same left edge and add up to the total; only
// the panes inside a group are indented under its rail.
func resourceProcesses(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Column(c).FillWidth().Padding(1, 0, 4, 0).Children(func() {
		resourceColumnHeader(c, tk)
		resourceAppRow(c, tk, m)
		resourceGroup(c, tk, m, locales.ResourceTerminals(), m.panes, m.termMemory, m.termCPU)
		if len(m.sweetPanes) > 0 {
			resourceGroup(c, tk, m, locales.ResourceSweetApp(), m.sweetPanes, m.sweetMemory, m.sweetCPU)
		}
	})
}

func resourceColumnHeader(c *ui.Context, tk tokens) {
	ui.Row(c).FillWidth().Padding(0, resourceInset, 5, resourceInset).
		AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Text(c, locales.ResourceItem()).FontSize(11.5).TextColor(tk.MutedForeground).
			SingleLine().Shrink(1).Grow(1)
		ui.Text(c, locales.ResourceMemory()).FontSize(11.5).TextColor(tk.MutedForeground).
			SingleLine().TextAlign(ui.End).Width(resourceMemoryCol).Shrink(0).
			Tooltip(locales.ResourceMemoryTip())
		ui.Text(c, locales.ResourceCPU()).FontSize(11.5).TextColor(tk.MutedForeground).
			SingleLine().TextAlign(ui.End).Width(resourceCPUCol).Shrink(0)
	})
}

// resourceAppRow is the app's own share: GEXI and its non-terminal helpers.
// It sits at the same level as the group subtotals because the total is the
// sum of the three, not the app containing the terminals.
func resourceAppRow(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Row(c).FillWidth().Height(resourceRowTop).Padding(0, resourceInset).
		AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Text(c, locales.ResourceGexiApp()).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).
			SingleLine().TruncateMiddle().Shrink(1).Grow(1)
		resourceMetricCell(c, tk, formatResourceBytes(m.gexi.memoryBytes),
			resourceMemoryRatio(m.gexi.memoryBytes, m.totalMemory), resourceMemoryCol,
			12.5, 500, tk.Foreground, 0.66, 3)
		resourceMetricCell(c, tk, formatResourceCPU(m.gexi.cpu),
			resourceCPURatio(m.gexi.cpu), resourceCPUCol,
			12.5, 500, tk.Foreground, 0.66, 3)
	})
}

func resourceGroup(c *ui.Context, tk tokens, m resourceMeter, label string, rows []resourceRow, memory int64, cpu float64) {
	n := len(rows)
	ui.Column(c).FillWidth().Children(func() {
		if n > 1 {
			resourceGroupTotalRow(c, tk, m, label, n, memory, cpu)
		} else {
			resourceGroupCaption(c, tk, label, n)
		}
		if n == 0 {
			ui.Row(c).FillWidth().Padding(0, resourceInset, 4, resourceInset+resourceRailW).Children(func() {
				ui.Text(c, locales.ResourceNoTerminals()).FontSize(12).
					TextColor(tk.MutedForeground).SingleLine()
			})
			return
		}
		ui.Row(c).FillWidth().Padding(0, resourceInset).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Width(resourceRailW).Height(float32(n) * resourceRowLeaf).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W < 8 || r.H < resourceRowLeaf {
					return
				}
				rail := tk.Foreground.Alpha(0.16)
				// A trunk under the group label with one tick into each pane.
				p.Fill(ui.Rect{X: r.X + 2, Y: r.Y, W: 1, H: r.H - resourceRowLeaf/2}, rail, 0)
				for i := 0; i < n; i++ {
					cy := r.Y + float32(i)*resourceRowLeaf + resourceRowLeaf/2
					p.Fill(ui.Rect{X: r.X + 2, Y: cy, W: 6, H: 1}, rail, 0)
				}
			})
			ui.Column(c).Grow(1).Shrink(1).Children(func() {
				for _, pane := range rows {
					resourceTerminalRow(c, tk, m, pane)
				}
			})
		})
	})
}

// resourceGroupCaption labels a group that has no subtotal to show: either
// it is empty or its only pane already carries the group's reading.
func resourceGroupCaption(c *ui.Context, tk tokens, label string, n int) {
	ui.Row(c).FillWidth().Height(resourceCaption).Padding(0, resourceInset, 0, resourceInset).
		AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).
			TextColor(tk.Foreground).SingleLine()
		if n > 0 {
			ui.Text(c, fmt.Sprintf("%d", n)).FontSize(12).FontWeight(500).
				TextColor(tk.MutedForeground).SingleLine()
		}
	})
}

// resourceGroupTotalRow is a group's subtotal: the sum of the panes under
// it, in the same columns as the app row and the total strip. It sits at the
// same left edge as the app row so the two read as siblings in the total.
func resourceGroupTotalRow(c *ui.Context, tk tokens, m resourceMeter, label string, n int, memory int64, cpu float64) {
	ui.Row(c).FillWidth().Height(resourceRowTotal).Padding(0, resourceInset, 0, resourceInset).
		AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).Grow(1).Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(500).
				TextColor(tk.Foreground).SingleLine()
			ui.Text(c, fmt.Sprintf("%d", n)).FontSize(12).FontWeight(500).
				TextColor(tk.MutedForeground).SingleLine()
		})
		resourceMetricCell(c, tk, formatResourceBytes(memory),
			resourceMemoryRatio(memory, m.totalMemory), resourceMemoryCol,
			12.5, 500, tk.Foreground, 0.66, 3)
		resourceMetricCell(c, tk, formatResourceCPU(cpu),
			resourceCPURatio(cpu), resourceCPUCol,
			12.5, 500, tk.Foreground, 0.66, 3)
	})
}

// resourceTerminalRow is one pane: its name in the terminal face, the agent
// it runs as a quiet tag right after the name, then its two readings.
func resourceTerminalRow(c *ui.Context, tk tokens, m resourceMeter, p resourceRow) {
	ui.Row(c).FillWidth().Height(resourceRowLeaf).AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(7).Shrink(1).Grow(1).Children(func() {
			ui.Text(c, p.title).Font(resourceMonoFont).FontSize(12).
				TextColor(tk.Foreground.Alpha(0.84)).
				SingleLine().TruncateMiddle().Shrink(1).Tooltip(p.title)
			if agent := resourceAgentDisplay(p.agent, p.kernel); agent != "" {
				ui.Text(c, agent).FontSize(11).TextColor(tk.MutedForeground).
					SingleLine().Shrink(0)
			}
		})
		resourceMetricCell(c, tk, formatResourceBytes(p.memoryBytes),
			resourceMemoryRatio(p.memoryBytes, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.36, 2)
		resourceMetricCell(c, tk, formatResourceCPU(p.cpu),
			resourceCPURatio(p.cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.36, 2)
	})
}

// resourceMetricCell stacks a right-aligned reading over its ratio bar: the
// memory bar is the row's share of the total memory, the CPU bar is its
// percentage of one core, the same unit the footer explains.
func resourceMetricCell(c *ui.Context, tk tokens, value string, ratio, width, size float32, weight int, color ui.Color, fillAlpha, barH float32) {
	ui.Column(c).Width(width).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
		ui.Text(c, value).FontSize(size).FontWeight(weight).TextColor(color).
			SingleLine().TextAlign(ui.End).FontFeatures("tnum")
		ui.Box(c).Width(width).Height(barH).Draw(func(p *ui.Painter, r ui.Rect) {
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

func (w *workspace) resourceFooter(c *ui.Context, tk tokens) {
	ui.Column(c).FillWidth().Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(tk.Border)
		ui.Row(c).FillWidth().Padding(10, resourceInset, 10, resourceInset).
			AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, locales.ResourceNote()).FontSize(12).TextColor(tk.MutedForeground).
				LineHeight(1.5).Shrink(1).Grow(1)
			outlineButton(c, tk, locales.ResourceReclaim(), func() { w.reclaimIdleMemory() })
		})
	})
}
