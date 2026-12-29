package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

const (
	// resourcePanelWidth follows the chosen "compact instrument" direction:
	// wide enough for a monospace terminal name, the agent label and two
	// inline ratios.
	resourcePanelWidth float32 = 498
	// resourceAgentCol names the agent (sweet, sweet-bolt, ...); the
	// metric columns are right-aligned; the name column takes what is left.
	resourceAgentCol  float32 = 86
	resourceMemoryCol float32 = 88
	resourceCPUCol    float32 = 62
	resourceColGap    float32 = 10
	resourceInset     float32 = 15
	resourceMonoFont          = "SF Mono, Menlo, monospace"
)

// resourcePopover anchors the resource usage panel under the gauge button
// beside search. PopoverBase closes it on a click outside or Escape and
// hands the button back the press that closes an open popover.
func (w *workspace) resourcePopover(tk tokens, anchor ui.Element) {
	ui.PopoverBase(anchor, w.resOpen, func(panel ui.Element) {
		// A floating surface takes the paper stepped off the page, not the
		// page's own colour: the same recipe as the checkpoints card, so a
		// hairline and a soft shadow are what lift it rather than a grey
		// outline on warm paper.
		shadow := alpha(s.RGB(0, 0, 0), 0.14)
		if tk.Dark {
			shadow = alpha(s.RGB(0, 0, 0), 0.42)
		}
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		panel = panel.Style(s.Width(resourcePanelWidth), s.Overflow(s.Clip), s.Radius(16),
			s.BorderWidth(1), s.BorderColor(tk.Border), s.Background(floatingFill(tk)),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: shadow}))
		panel.Children(func() { w.resourcePanel(tk) })
	})
}

// resourcePanel draws one reading of the popover in the compact instrument
// layout: an inverted total strip, then the app, each live terminal under a
// tree rail, and the subtotal, every numeric column with an inline ratio bar.
// The figures are replaced every second while the popover stays open.
func (w *workspace) resourcePanel(tk tokens) {
	m := w.resSample
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		resourceHeader(tk, m)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.loading {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceSampling()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.Padding(0, resourceInset, 14, resourceInset))
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.err != "" {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, resourceInset, 14, resourceInset), s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.ResourceFailed()).Style(s.FontSize(12), s.TextColor(tk.Foreground))
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.err).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.Width(0), s.MinWidth(s.Percent(100)))
			})
			return
		}
		resourceTotalStrip(tk, m)
		resourceProcesses(tk, m)
		w.resourceFooter(tk)
	})
}

func resourceHeader(tk tokens, m resourceMeter) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(15, resourceInset, 11, resourceInset), s.Align(s.Center), s.Gap(9)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if src := iconSource("gauge", colorHex(tk.Background)); src != nil {
			// TODO(mygo 1.0): .Background(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(24), s.Height(24), s.Radius(7), s.Background(tk.Foreground), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				imageOf(src).Style(s.Width(14), s.Height(14)).IgnoreInput(true)
			})
		}
		// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.ResourceUsage()).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
		ui.Spacer()
		if !m.loading && m.err == "" {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .Background(tk.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(tk.Working))
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.ResourceLive()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			})
		}
	})
}

// resourceTotalStrip puts both totals on the ink ground. The label and unit
// sit back at 64-66%, so 973 MB and 45.6% CPU read first in either theme.
func resourceTotalStrip(tk tokens, m resourceMeter) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 12, 10, 12)).Children(func() {
		// TODO(mygo 1.0): .Background(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(s.Fill), s.Padding(9, 12), s.Radius(12), s.Background(tk.Foreground), s.Align(s.Center), s.Gap(11)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Background.Alpha(0.64)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceTotal()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(tk.Background.Alpha(0.64)), s.SingleLine(true))
			memValue, memUnit := splitResourceQuantity(formatResourceBytes(m.totalMemory))
			resourceSummaryMetric(memValue, memUnit, tk.Background)
			// TODO(mygo 1.0): .Background(tk.Background.Alpha(0.18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(1), s.Height(15), s.NoShrink(true), s.Background(tk.Background.Alpha(0.18)))
			ui.Spacer()
			cpuValue, _ := splitResourceQuantity(formatResourceCPU(m.totalCPU))
			resourceSummaryMetric(cpuValue, locales.ResourceCPU(), tk.Background)
		})
	})
}

func resourceSummaryMetric(value, unit string, color s.Color) {
	ui.Row().Style(s.Align(s.Baseline), s.Gap(4)).Children(func() {
		ui.Text(value).Style(s.FontSize(18), s.FontWeight(600), s.TextColor(color), s.SingleLine(true))
		if unit != "" {
			// TODO(mygo 1.0): .TextColor(color.Alpha(0.66)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(unit).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(color.Alpha(0.66)), s.SingleLine(true))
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

func resourceProcesses(tk tokens, m resourceMeter) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(1, 0, 4, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, resourceInset, 5, resourceInset), s.Align(s.Center), s.Gap(resourceColGap)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceProcess()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.Shrink(1), s.Grow(1))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceAgent()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.TextAlign(s.End), s.Width(resourceAgentCol), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceMemory()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.TextAlign(s.End), s.Width(resourceMemoryCol), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceCPU()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.TextAlign(s.End), s.Width(resourceCPUCol), s.NoShrink(true))
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(34), s.Padding(0, resourceInset), s.Align(s.Center), s.Gap(resourceColGap)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.gexi.title).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true), s.Shrink(1), s.Grow(1)).TruncateMiddle()
			ui.Box().Style(s.Width(resourceAgentCol), s.NoShrink(true))
			resourceMetricCell(tk, formatResourceBytes(m.gexi.memoryBytes),
				resourceMemoryRatio(m.gexi.memoryBytes, m.totalMemory), resourceMemoryCol,
				12.5, 500, tk.Foreground, 0.72)
			resourceMetricCell(tk, formatResourceCPU(m.gexi.cpu),
				resourceCPURatio(m.gexi.cpu), resourceCPUCol,
				12.5, 500, tk.Foreground, 0.58)
		})
		resourceTerminalGroup(tk, m)
		if len(m.sweetPanes) > 0 {
			resourceSweetGroup(tk, m)
		}
	})
}

func resourceTerminalGroup(tk tokens, m resourceMeter) {
	const headerH float32 = 32
	const rowH float32 = 29
	n := len(m.panes)
	railH := headerH + float32(n)*rowH
	ui.Row().Style(s.Width(s.Fill), s.Padding(0, resourceInset), s.Align(s.Start)).Children(func() {
		// TODO(mygo 1.0): .Height(railH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(11), s.Height(railH), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.H <= 32 || r.W < 8 {
				return
			}
			rail := tk.Foreground.Alpha(0.16)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 16, W: 1, H: r.H - 32}, rail, 0)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 15, W: 6, H: 1}, rail, 0)
		})
		ui.Column().Style(s.Grow(1), s.Shrink(1)).Children(func() {
			resourceTerminalHeaderRow(tk, m, n, headerH)
			if n == 0 {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.ResourceNoTerminals()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.Padding(0, 0, 4, 0))
				return
			}
			for _, pane := range m.panes {
				resourceTerminalRow(tk, m, pane, rowH)
			}
		})
	})
}

func resourceTerminalHeaderRow(tk tokens, m resourceMeter, n int, height float32) {
	resourcePaneHeaderRow(tk, m, locales.ResourceTerminals(), n, m.termMemory, m.termCPU, height)
}

func resourcePaneHeaderRow(tk tokens, m resourceMeter, label string, n int, memory int64, cpu float64, height float32) {
	ui.Row().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Gap(resourceColGap)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(1), s.Grow(1)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true))
			if n > 0 {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d", n).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			}
		})
		ui.Box().Style(s.Width(resourceAgentCol), s.NoShrink(true))
		resourceMetricCell(tk, formatResourceBytes(memory),
			resourceMemoryRatio(memory, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.38)
		resourceMetricCell(tk, formatResourceCPU(cpu),
			resourceCPURatio(cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.30)
	})
}

func resourceSweetGroup(tk tokens, m resourceMeter) {
	const headerH float32 = 32
	const rowH float32 = 29
	n := len(m.sweetPanes)
	railH := headerH + float32(n)*rowH
	ui.Row().Style(s.Width(s.Fill), s.Padding(0, resourceInset), s.Align(s.Start)).Children(func() {
		// TODO(mygo 1.0): .Height(railH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(11), s.Height(railH), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.H <= 32 || r.W < 8 {
				return
			}
			rail := tk.Foreground.Alpha(0.16)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 16, W: 1, H: r.H - 32}, rail, 0)
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 15, W: 6, H: 1}, rail, 0)
		})
		ui.Column().Style(s.Grow(1), s.Shrink(1)).Children(func() {
			resourcePaneHeaderRow(tk, m, locales.ResourceSweetApp(), n, m.sweetMemory, m.sweetCPU, headerH)
			for _, pane := range m.sweetPanes {
				resourceTerminalRow(tk, m, pane, rowH)
			}
		})
	})
}

func resourceTerminalRow(tk tokens, m resourceMeter, p resourceRow, height float32) {
	ui.Row().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Gap(resourceColGap)).Children(func() {
		// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(p.title).Style(s.Font(resourceMonoFont), s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.Shrink(1), s.Grow(1)).TruncateMiddle().Tooltip(p.title)
		agent := resourceAgentDisplay(p.agent, p.kernel)
		agentColor := tk.Foreground.Alpha(0.78)
		if agent == "" {
			agent = "—"
			agentColor = tk.MutedForeground
		}
		// TODO(mygo 1.0): .TextColor(agentColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(agent).Style(s.FontSize(12), s.TextColor(agentColor), s.SingleLine(true), s.TextAlign(s.End), s.Width(resourceAgentCol), s.NoShrink(true))
		resourceMetricCell(tk, formatResourceBytes(p.memoryBytes),
			resourceMemoryRatio(p.memoryBytes, m.totalMemory), resourceMemoryCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.38)
		resourceMetricCell(tk, formatResourceCPU(p.cpu),
			resourceCPURatio(p.cpu), resourceCPUCol,
			12, 400, tk.Foreground.Alpha(0.78), 0.30)
	})
}

// resourceMetricCell stacks a right-aligned reading over its 2pt ratio bar.
// Bars share the total-memory or 100%-CPU scale across rows.
func resourceMetricCell(tk tokens, value string, ratio, width, size float32, weight int, color s.Color, fillAlpha float32) {
	ui.Column().Style(s.Width(width), s.NoShrink(true), s.Align(s.End), s.Gap(4)).Children(func() {
		ui.Text(value).Style(s.FontSize(size), s.FontWeight(s.Weight(weight)), s.TextColor(color), s.SingleLine(true), s.TextAlign(s.End))
		ui.Box().Style(s.Width(width), s.Height(2)).Draw(func(p *ui.Painter, r ui.Rect) {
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

func (w *workspace) resourceFooter(tk tokens) {
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Border))
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, resourceInset, 10, resourceInset), s.Align(s.Center), s.Gap(10)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.ResourceNote()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.LineHeight(1.5), s.Shrink(1), s.Grow(1))
			outlineButton(tk, locales.ResourceReclaim(), func() { w.reclaimIdleMemory() })
		})
	})
}
