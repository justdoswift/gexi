package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

const (
	// resourcePanelWidth follows the chosen "compact instrument" direction:
	// wide enough for a monospace terminal name, the agent type, the kernel
	// label and two inline ratios.
	resourcePanelWidth float32 = 552
	// resourceAgentCol names the agent product (Sweet, Claude Code, ...);
	// resourceKernelCol names the runtime kernel (pig/pi); the two metric
	// columns are right-aligned; the name column takes what is left.
	resourceAgentCol  float32 = 86
	resourceKernelCol float32 = 44
	resourceMemoryCol float32 = 88
	resourceCPUCol    float32 = 62
	resourceColGap    float32 = 10
	resourceInset     float32 = 15
	resourceMonoFont          = "SF Mono, Menlo, monospace"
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
		panel = panel.Width(resourcePanelWidth).Clip().Radius(16).
			Border(1, tk.Border).Background(floatingFill(tk)).
			Shadow(0, 6, 20, 0, shadow)
		panel.Children(func() { w.resourcePanel(c, tk) })
	})
}

// resourcePanel draws one reading of the popover in the compact instrument
// layout: an inverted total strip, then the app, each live terminal under a
// tree rail, and the subtotal, every numeric column with an inline ratio bar.
// The figures are replaced every second while the popover stays open.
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
// sit back at 64-66%, so 973 MB and 45.6% CPU read first in either theme.
func resourceTotalStrip(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Column(c).FillWidth().Padding(0, 12, 10, 12).Children(func() {
		ui.Row(c).FillWidth().Padding(9, 12).Radius(12).Background(tk.Foreground).
			AlignItems(ui.Center).Gap(11).Children(func() {
			ui.Text(c, locales.ResourceTotal()).FontSize(12).FontWeight(500).
				TextColor(tk.Background.Alpha(0.64)).SingleLine()
			memValue, memUnit := splitResourceQuantity(formatResourceBytes(m.totalMemory))
			resourceSummaryMetric(c, memValue, memUnit, tk.Background)
			ui.Box(c).Width(1).Height(15).Shrink(0).Background(tk.Background.Alpha(0.18))
			ui.Spacer(c)
			cpuValue, _ := splitResourceQuantity(formatResourceCPU(m.totalCPU))
			resourceSummaryMetric(c, cpuValue, locales.ResourceCPU(), tk.Background)
		})
	})
}

func resourceSummaryMetric(c *ui.Context, value, unit string, color ui.Color) {
	ui.Row(c).AlignItems(ui.Baseline).Gap(4).Children(func() {
		ui.Text(c, value).FontSize(18).FontWeight(600).TextColor(color).SingleLine()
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

func resourceProcesses(c *ui.Context, tk tokens, m resourceMeter) {
	ui.Column(c).FillWidth().Padding(1, 0, 4, 0).Children(func() {
		ui.Row(c).FillWidth().Padding(0, resourceInset, 5, resourceInset).
			AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
			ui.Text(c, locales.ResourceProcess()).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().Shrink(1).Grow(1)
			ui.Text(c, locales.ResourceAgent()).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().TextAlign(ui.End).Width(resourceAgentCol).Shrink(0)
			ui.Text(c, locales.ResourceKernel()).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().TextAlign(ui.End).Width(resourceKernelCol).Shrink(0)
			ui.Text(c, locales.ResourceMemory()).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().TextAlign(ui.End).Width(resourceMemoryCol).Shrink(0)
			ui.Text(c, locales.ResourceCPU()).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().TextAlign(ui.End).Width(resourceCPUCol).Shrink(0)
		})
		ui.Row(c).FillWidth().Height(34).Padding(0, resourceInset).
			AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
			ui.Text(c, m.gexi.title).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).
				SingleLine().TruncateMiddle().Shrink(1).Grow(1)
			ui.Box(c).Width(resourceAgentCol).Shrink(0)
			ui.Box(c).Width(resourceKernelCol).Shrink(0)
			resourceMetricCell(c, tk, formatResourceBytes(m.gexi.memoryBytes),
				resourceMemoryRatio(m.gexi.memoryBytes, m.totalMemory), resourceMemoryCol,
				12.5, 500, tk.Foreground, 0.72)
			resourceMetricCell(c, tk, formatResourceCPU(m.gexi.cpu),
				resourceCPURatio(m.gexi.cpu), resourceCPUCol,
				12.5, 500, tk.Foreground, 0.58)
		})
		resourceTerminalGroup(c, tk, m)
		if len(m.sweetPanes) > 0 {
			resourceSweetGroup(c, tk, m)
		}
	})
}

func resourceTerminalGroup(c *ui.Context, tk tokens, m resourceMeter) {
	const headerH float32 = 32
	const rowH float32 = 29
	n := len(m.panes)
	railH := headerH + float32(n)*rowH
	ui.Row(c).FillWidth().Padding(0, resourceInset).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Width(11).Height(railH).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.H <= 32 || r.W < 8 {
				return
			}
			rail := tk.Foreground.Alpha(0.16)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 16, W: 1, H: r.H - 32}, rail, 0)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 15, W: 6, H: 1}, rail, 0)
		})
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			resourceTerminalHeaderRow(c, tk, m, n, headerH)
			if n == 0 {
				ui.Text(c, locales.ResourceNoTerminals()).FontSize(12).TextColor(tk.MutedForeground).
					Padding(0, 0, 4, 0)
				return
			}
			for _, pane := range m.panes {
				resourceTerminalRow(c, tk, m, pane, rowH)
			}
		})
	})
}

func resourceTerminalHeaderRow(c *ui.Context, tk tokens, m resourceMeter, n int, height float32) {
	resourcePaneHeaderRow(c, tk, m, locales.ResourceTerminals(), n, m.termMemory, m.termCPU, height)
}

func resourcePaneHeaderRow(c *ui.Context, tk tokens, m resourceMeter, label string, n int, memory int64, cpu float64, height float32) {
	ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).Grow(1).Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(500).
				TextColor(tk.Foreground).SingleLine()
			if n > 0 {
				ui.Text(c, fmt.Sprintf("%d", n)).FontSize(12).FontWeight(500).
					TextColor(tk.MutedForeground).SingleLine()
			}
		})
		ui.Box(c).Width(resourceAgentCol).Shrink(0)
		ui.Box(c).Width(resourceKernelCol).Shrink(0)
		resourceMetricCell(c, tk, formatResourceBytes(memory),
			resourceMemoryRatio(memory, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.38)
		resourceMetricCell(c, tk, formatResourceCPU(cpu),
			resourceCPURatio(cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.30)
	})
}

func resourceSweetGroup(c *ui.Context, tk tokens, m resourceMeter) {
	const headerH float32 = 32
	const rowH float32 = 29
	n := len(m.sweetPanes)
	railH := headerH + float32(n)*rowH
	ui.Row(c).FillWidth().Padding(0, resourceInset).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Width(11).Height(railH).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.H <= 32 || r.W < 8 {
				return
			}
			rail := tk.Foreground.Alpha(0.16)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 16, W: 1, H: r.H - 32}, rail, 0)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 15, W: 6, H: 1}, rail, 0)
		})
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			resourcePaneHeaderRow(c, tk, m, locales.ResourceSweetApp(), n, m.sweetMemory, m.sweetCPU, headerH)
			for _, pane := range m.sweetPanes {
				resourceTerminalRow(c, tk, m, pane, rowH)
			}
		})
	})
}

func resourceTerminalRow(c *ui.Context, tk tokens, m resourceMeter, p resourceRow, height float32) {
	ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center).Gap(resourceColGap).Children(func() {
		ui.Text(c, p.title).Font(resourceMonoFont).FontSize(12).TextColor(tk.MutedForeground).
			SingleLine().TruncateMiddle().Shrink(1).Grow(1).Tooltip(p.title)
		agent := p.agent
		agentColor := tk.Foreground.Alpha(0.78)
		if agent == "" {
			agent = "—"
			agentColor = tk.MutedForeground
		}
		ui.Text(c, agent).FontSize(12).TextColor(agentColor).
			SingleLine().TextAlign(ui.End).Width(resourceAgentCol).Shrink(0)
		kernel := p.kernel
		kernelColor := tk.Foreground.Alpha(0.78)
		if kernel == "" {
			kernel = "—"
			kernelColor = tk.MutedForeground
		}
		ui.Text(c, kernel).Font(resourceMonoFont).FontSize(12).TextColor(kernelColor).
			SingleLine().TextAlign(ui.End).Width(resourceKernelCol).Shrink(0)
		resourceMetricCell(c, tk, formatResourceBytes(p.memoryBytes),
			resourceMemoryRatio(p.memoryBytes, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.38)
		resourceMetricCell(c, tk, formatResourceCPU(p.cpu),
			resourceCPURatio(p.cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.30)
	})
}

// resourceMetricCell stacks a right-aligned reading over its 2pt ratio bar.
// Bars share the total-memory or 100%-CPU scale across rows.
func resourceMetricCell(c *ui.Context, tk tokens, value string, ratio, width, size float32, weight int, color ui.Color, fillAlpha float32) {
	ui.Column(c).Width(width).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
		ui.Text(c, value).FontSize(size).FontWeight(weight).TextColor(color).
			SingleLine().TextAlign(ui.End)
		ui.Box(c).Width(width).Height(2).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 {
				return
			}
			p.Fill(r, tk.Foreground.Alpha(0.075), 1)
			if ratio <= 0 {
				return
			}
			if ratio > 1 {
				ratio = 1
			}
			w := r.W * ratio
			if w < 2 {
				w = 2
			}
			if w > r.W {
				w = r.W
			}
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, tk.Foreground.Alpha(fillAlpha), 1)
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
