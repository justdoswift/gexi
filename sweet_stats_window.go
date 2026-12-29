package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// openStats shows the statistics window, or focuses it when it is open. The
// window is its own surface beside Settings, opened from the chart button in
// the sidebar footer; it refreshes the history every time it comes up.
func (w *workspace) openStats() {
	w.sweetStatsError = ""
	w.sweetStatsNotice = ""
	w.refreshSweetStats()
	if w.statsWin != nil {
		w.statsWin.Show()
		w.statsWin.Focus()
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		w.statsWin.Invalidate()
		return
	}
	w.statsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           locales.StatsTitle(),
		Width:           1040,
		Height:          780,
		MinWidth:        760,
		MinHeight:       520,
		TitleBarStyle:   mygo.TitleBarHidden,
		Transparent:     true,
		Vibrancy:        mygo.VibrancyGlass,
		VibrancyTint:    w.glassTint(),
		BackgroundColor: w.mainBackground(),
		Content:         ui.View(w.statsView),
	})
	w.statsWin.OnShow(func() { w.statsWin.Invalidate() })
	w.statsWin.OnClosed(func() {
		w.statsWin = nil
		w.statsShown = false
	})
}

func (w *workspace) refreshStatsWindow() {
	w.sweetStatsError = ""
	w.sweetStatsNotice = ""
	w.refreshSweetStats()
	w.invalidateStats()
}

func (w *workspace) statsView() {
	tk := w.tokens()
	if !w.sweetStatsReady {
		w.refreshSweetStats()
	}
	st := w.sweetStats

	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
	if liquid() && tk.Dark {
		root = root.Material(paneGlass(tk))
	} else {
		root = root.Style(s.Background(tk.Background))
	}
	root.Children(func() {
		ui.Row().Style(s.Height(headerHeight)).DragWindow()
		w.statsHeader(tk, st)
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 26, 30, 26), s.Gap(16)).Children(func() {
				w.statsNotices(tk)
				if statsEmpty(st) {
					w.statsEmpty(tk)
					w.statsLogsFooter(tk, st)
					return
				}
				w.statsKPIs(tk, st)
				if len(st.TaskList) > 0 {
					w.statsActivityCard(tk, st)
				}
				if len(st.Models) > 0 || st.Requests > 0 || st.CostUSD > 0 {
					w.statsModelsCard(tk, st)
				}
				if len(st.Tools) > 0 {
					w.statsToolsCard(tk, st)
				}
				w.statsCodemodeCard(tk, st)
				w.statsErrorsCard(tk, st)
				w.statsPerformanceCard(tk, st)
				w.statsLogsFooter(tk, st)
			})
		})
	})
}

func statsEmpty(st sweetStats) bool {
	return st.Sessions == 0 && st.Calls == 0 && len(st.Models) == 0 && len(st.Tools) == 0 &&
		st.Codemode.Records == 0 && st.CodemodeOp == nil && st.Tasks == 0
}

func (w *workspace) statsHeader(tk tokens, st sweetStats) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(2, 26, 12, 26), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.StatsTitle()).Style(s.FontSize(20), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
			sub := ""
			if !statsEmpty(st) {
				sub = locales.StatsSubtitle(formatSweetNumber(st.Sessions), formatSweetNumber(st.Calls))
				if !st.LoadedAt.IsZero() {
					sub += " · " + locales.StatsLastUpdated(st.LoadedAt.Format("15:04"))
				}
			}
			if sub != "" {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(sub).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			}
		})
		outlineButton(tk, locales.SettingsSweetStatsRefresh(), func() { w.refreshStatsWindow() })
	})
}

func (w *workspace) statsNotices(tk tokens) {
	if w.sweetStatsError != "" {
		statsBanner(tk, w.sweetStatsError, true)
	} else if w.sweetStatsNotice != "" {
		statsBanner(tk, w.sweetStatsNotice, false)
	}
	if w.sweetStats.Err != "" {
		statsBanner(tk, locales.SettingsSweetStatsReadFailed(w.sweetStats.Err), true)
	}
}

func statsBanner(tk tokens, msg string, warn bool) {
	bg := tk.Working.Alpha(0.10)
	fg := tk.Working
	if warn {
		bg = tk.Danger.Alpha(0.10)
		fg = tk.Danger
	}
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12, 8, 12), s.Radius(8), s.Background(bg)).Children(func() {
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(fg)).Selectable()
	})
}

// statsCard is one grouped surface on the statistics page: a soft fill with a
// hairline edge, the same paper the settings groups use.
func statsCard(tk tokens, build func()) {
	// TODO(mygo 1.0): .Border(tk.Foreground.Alpha(0.05)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Radius(12), s.Background(settingsCardFill(tk)), s.BorderWidth(1), s.BorderColor(tk.Foreground.Alpha(0.05)), s.Overflow(s.Clip)).Children(build)
}

func statsCardHeader(tk tokens, title, meta string) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(14, 18, 10, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
		ui.Spacer()
		if meta != "" {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(meta).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
		}
	})
}

func statsDivider(tk tokens) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(0, 18, 0, 18)).Children(func() {
		// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.07)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Foreground.Alpha(0.07)))
	})
}

func statsMetric(tk tokens, label, value, hint string, valueColor s.Color, tip string) {
	col := ui.Column().Style(s.Grow(1), s.Gap(4))
	if tip == "" {
		tip = hint
	}
	if tip != "" {
		col = col.Tooltip(tip)
	}
	col.Children(func() {
		// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true))
		ui.Text(value).Style(s.FontSize(23), s.FontWeight(600), s.TextColor(valueColor), s.SingleLine(true), s.FontFeatures("tnum"))
		if hint != "" {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hint).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
		}
	})
}

func statsMetricDivider(tk tokens) {
	// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.08)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(1), s.Height(38), s.NoShrink(true), s.Background(tk.Foreground.Alpha(0.08)))
}

func (w *workspace) statsKPIs(tk tokens, st sweetStats) {
	okTasks := st.Tasks - st.TaskFailures - st.TaskUnfinished
	if okTasks < 0 {
		okTasks = 0
	}
	taskHint := locales.SettingsSweetStatsTasksSuccessMeta(strconv.Itoa(okTasks)) + " · " +
		locales.SettingsSweetStatsTasksFailureMeta(strconv.Itoa(st.TaskFailures))
	if st.TaskUnfinished > 0 {
		taskHint += " · " + locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(st.TaskUnfinished))
	}
	taskTip := taskHint

	modelAvg := int64(0)
	if st.ModelCalls > 0 {
		modelAvg = st.ModelTimeMs / int64(st.ModelCalls)
	}
	modelHint := locales.SettingsSweetStatsTasksFailureMeta(strconv.Itoa(st.ModelFailures)) + " · " +
		locales.StatsMetricAvg(formatSweetDuration(modelAvg))
	modelTip := locales.SettingsSweetStatsOpDetail(formatSweetNumber(st.ModelCalls), formatSweetDuration(modelAvg),
		formatSweetDuration(st.ModelMaxMs), strconv.Itoa(st.ModelFailures), formatSweetRate(st.ModelFailures, st.ModelCalls))

	toolAvg := int64(0)
	if st.ToolCalls > 0 {
		toolAvg = st.ToolTimeMs / int64(st.ToolCalls)
	}
	toolHint := locales.SettingsSweetStatsTasksFailureMeta(strconv.Itoa(st.ToolFailures)) + " · " +
		locales.StatsMetricAvg(formatSweetDuration(toolAvg))
	toolTip := locales.SettingsSweetStatsOpDetail(formatSweetNumber(st.ToolCalls), formatSweetDuration(toolAvg),
		formatSweetDuration(st.ToolMaxMs), strconv.Itoa(st.ToolFailures), formatSweetRate(st.ToolFailures, st.ToolCalls))

	errorColor := tk.Foreground
	if st.AttentionFailures > 0 {
		errorColor = tk.Danger
	}
	errorHint := locales.StatsErrorsHint(strconv.Itoa(st.AttentionFailures), strconv.Itoa(st.TrialFailures))

	cacheHit := "0%"
	if total := st.InputTokens + st.CacheRead; total > 0 {
		cacheHit = formatSweetRate(st.CacheRead, total)
	}
	tokenHint := locales.SettingsSweetStatsTokensMeta(formatSweetTokenCount(st.InputTokens), formatSweetTokenCount(st.OutputTokens))
	tokenTip := locales.StatsTokenTooltip(formatSweetTokenCount(st.InputTokens), formatSweetTokenCount(st.OutputTokens),
		formatSweetTokenCount(st.ReasoningTokens), formatSweetTokenCount(st.CacheRead),
		formatSweetTokenCount(st.CacheWrite), cacheHit)

	statsCard(tk, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(16, 16, 16, 16), s.Gap(16), s.Align(s.Center)).Children(func() {
			statsMetric(tk, locales.SettingsSweetStatsTasks(), strconv.Itoa(st.Tasks), taskHint, tk.Foreground, taskTip)
			statsMetricDivider(tk)
			statsMetric(tk, locales.SettingsSweetStatsRequests(), formatSweetNumber(st.ModelCalls), modelHint, tk.Foreground, modelTip)
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsTools(), formatSweetNumber(st.ToolCalls), toolHint, tk.Foreground, toolTip)
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsErrors(), formatSweetNumber(st.Failures), errorHint, errorColor,
				locales.SettingsSweetStatsHealthSummary(strconv.Itoa(max(st.Calls-st.Failures-st.OpInterruptions, 0)),
					strconv.Itoa(st.TrialFailures), strconv.Itoa(st.AttentionFailures), strconv.Itoa(st.OpInterruptions)))
			statsMetricDivider(tk)
			statsMetric(tk, locales.SettingsSweetStatsCost(), formatSweetCost(st.CostUSD), tokenHint, tk.Foreground, tokenTip)
		})
	})
}

// statsActivityCard is the daily activity chart: one rounded track per day,
// accent fill for succeeded tasks, danger for failed and waiting for
// unfinished ones.
func (w *workspace) statsActivityCard(tk tokens, st sweetStats) {
	days := sweetTaskDays(st, time.Now())
	if len(days) == 0 {
		return
	}
	maxTotal := 0
	hasUnfinished := false
	for _, d := range days {
		if d.Total > maxTotal {
			maxTotal = d.Total
		}
		if d.Unfinished > 0 {
			hasUnfinished = true
		}
	}
	if maxTotal == 0 {
		return
	}
	const plotH float32 = 92
	const maxFill float32 = 84
	okColor := tk.SystemAccent
	failedColor := tk.Danger
	unfinishedColor := tk.Waiting
	legend := func(color s.Color, label string) {
		ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(color))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
		})
	}
	statsCard(tk, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(14, 18, 8, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.SettingsSweetStatsChartTitle()).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
			ui.Spacer()
			legend(okColor, locales.SettingsSweetStatsLegendSucceeded())
			ui.Row().Style(s.Width(8))
			legend(failedColor, locales.SettingsSweetStatsLegendFailed())
			if hasUnfinished {
				ui.Row().Style(s.Width(8))
				legend(unfinishedColor, locales.SettingsSweetStatsLegendUnfinished())
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Padding(4, 18, 12, 18), s.Gap(4), s.Align(s.End)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, day := range days {
				day := day
				index := i
				dcol := ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Gap(5))
				if day.Total > 0 {
					dayLabel := day.Label
					if day.Today {
						dayLabel = locales.SettingsSweetStatsToday()
					}
					tip := locales.SettingsSweetStatsDayTooltip(dayLabel, strconv.Itoa(day.OK), strconv.Itoa(day.Failed))
					if day.Unfinished > 0 {
						tip += " · " + locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(day.Unfinished))
					}
					dcol = dcol.Tooltip(tip)
				}
				dcol.Children(func() {
					ui.Row().Style(s.Height(14), s.Align(s.Center)).Children(func() {
						if day.Total > 0 {
							// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(strconv.Itoa(day.Total)).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
						}
					})
					// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.05)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Column().Style(s.Width(20), s.Height(plotH), s.Padding(2, 2, 2, 2), s.Radius(10), s.Background(tk.Foreground.Alpha(0.05)), s.Justify(s.End), s.Align(s.Center), s.Gap(2)).Children(func() {
						segment := func(n int, color s.Color) {
							if n <= 0 {
								return
							}
							h := maxFill * float32(n) / float32(maxTotal)
							if h < 4 {
								h = 4
							}
							ui.Box().Style(s.Width(16), s.Height(h), s.Radius(8), s.Background(color))
						}
						segment(day.Unfinished, unfinishedColor)
						segment(day.Failed, failedColor)
						segment(day.OK, okColor)
					})
					ui.Row().Style(s.Height(14), s.Align(s.Center)).Children(func() {
						label := ""
						if (index%4 == 0 && index < len(days)-2) || index == len(days)-1 {
							if day.Today {
								label = locales.SettingsSweetStatsToday()
							} else {
								label = day.Label
							}
						}
						if label != "" {
							// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(label).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
						}
					})
				})
			}
		})
	})
}

// statsHeaderCell is a table's column label.
func statsHeaderCell(tk tokens, label string, width float32, grow, right bool) {
	attrs := []s.Attr{}
	if grow {
		attrs = append(attrs, s.Grow(1))
	} else {
		attrs = append(attrs, s.Width(width))
	}
	if right {
		attrs = append(attrs, s.Justify(s.End))
	}
	el := ui.Row().Style(attrs...)
	el.Children(func() {
		ui.Text(label).Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true))
	})
}

func statsTextCell(tk tokens, label string, width float32, grow, right bool, color s.Color, size float32, weight int) {
	attrs := []s.Attr{}
	if grow {
		attrs = append(attrs, s.Grow(1))
	} else {
		attrs = append(attrs, s.Width(width))
	}
	if right {
		attrs = append(attrs, s.Justify(s.End))
	}
	el := ui.Row().Style(attrs...)
	el.Children(func() {
		ui.Text(label).Style(s.FontSize(size), s.FontWeight(s.Weight(weight)), s.TextColor(color), s.SingleLine(true), s.FontFeatures("tnum"))
	})
}

func statsShareBar(tk tokens, fraction float32, color s.Color) {
	const barW float32 = 44
	filled := barW * fraction
	if fraction > 0 && filled < 2 {
		filled = 2
	}
	if filled > barW {
		filled = barW
	}
	// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.07)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(barW), s.Height(4), s.Radius(2), s.Background(tk.Foreground.Alpha(0.07))).Children(func() {
		if filled > 0 {
			ui.Box().Style(s.Width(filled), s.Height(4), s.Radius(2), s.Background(color))
		}
	})
	// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(formatSweetRate(int(fraction*1000+0.5), 1000)).Style(s.FontSize(10.5), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
}

func (w *workspace) statsModelsCard(tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsCostMeta(formatSweetNumber(st.Requests), formatSweetTokenCount(st.InputTokens+st.OutputTokens))
	cacheHit := "0%"
	if total := st.InputTokens + st.CacheRead; total > 0 {
		cacheHit = formatSweetRate(st.CacheRead, total)
	}
	statsCard(tk, func() {
		statsCardHeader(tk, locales.StatsModels(), meta)
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 18, 10, 18)).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.StatsTokensLine(
				formatSweetTokenCount(st.InputTokens), formatSweetTokenCount(st.OutputTokens),
				formatSweetTokenCount(st.ReasoningTokens), cacheHit)).
				Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
		})
		statsDivider(tk)
		ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 4, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
			statsHeaderCell(tk, locales.StatsModelCol(), 0, true, false)
			statsHeaderCell(tk, locales.StatsShareCol(), 84, false, true)
			statsHeaderCell(tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(tk, locales.StatsFailCol(), 84, false, true)
			statsHeaderCell(tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(tk, locales.StatsMaxCol(), 62, false, true)
		})
		shown := st.Models
		if len(shown) > 8 {
			shown = shown[:8]
		}
		for _, m := range shown {
			m := m
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 8, 18), s.Gap(8), s.Align(s.Center)).Tooltip(m.Name).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.Name).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true))
					if m.Provider != "" {
						// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.Provider).Style(s.FontSize(10.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
					}
				})
				ui.Row().Style(s.Width(84), s.Gap(6), s.Align(s.Center)).Children(func() {
					statsShareBar(tk, float32(formatSweetShare(m.Requests, st.Requests)), tk.SystemAccent)
				})
				statsTextCell(tk, formatSweetNumber(m.Requests), 56, false, true, tk.Foreground, 12, 500)
				failColor := tk.MutedForeground
				if m.Failures > 0 {
					failColor = tk.Danger
				}
				statsTextCell(tk, formatSweetRate(m.Failures, m.Requests), 84, false, true, failColor, 12, 500)
				statsTextCell(tk, formatSweetDuration(m.AvgMs()), 62, false, true, tk.Foreground, 12, 400)
				statsTextCell(tk, formatSweetDuration(m.MaxMs), 62, false, true, tk.MutedForeground, 12, 400)
			})
		}
		if len(shown) == 0 {
			statsNoDataRow(tk)
		}
		ui.Row().Style(s.Height(6))
	})
}

func (w *workspace) statsToolsCard(tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsOpMeta(formatSweetNumber(st.ToolCalls), formatSweetDuration(st.ToolTimeMs/max64(int64(st.ToolCalls), 1)))
	statsCard(tk, func() {
		statsCardHeader(tk, locales.StatsToolsTitle(), meta)
		ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 4, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
			statsHeaderCell(tk, locales.StatsToolCol(), 0, true, false)
			statsHeaderCell(tk, locales.StatsShareCol(), 84, false, true)
			statsHeaderCell(tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(tk, locales.StatsFailCol(), 84, false, true)
			statsHeaderCell(tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(tk, locales.StatsMaxCol(), 62, false, true)
		})
		for _, op := range st.Tools {
			op := op
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 8, 18), s.Gap(8), s.Align(s.Center)).Tooltip(op.Name).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(op.Name).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true), s.Grow(1))
				ui.Row().Style(s.Width(84), s.Gap(6), s.Align(s.Center)).Children(func() {
					statsShareBar(tk, float32(formatSweetShare(op.Count, st.ToolCalls)), tk.SystemAccent)
				})
				statsTextCell(tk, formatSweetNumber(op.Count), 56, false, true, tk.Foreground, 12, 500)
				failColor := tk.MutedForeground
				if op.AttentionFailures > 0 {
					failColor = tk.Danger
				} else if op.TrialFailures > 0 {
					failColor = tk.Waiting
				}
				statsTextCell(tk, formatSweetRate(op.Failures, op.Count), 84, false, true, failColor, 12, 500)
				statsTextCell(tk, formatSweetDuration(op.AvgMs()), 62, false, true, tk.Foreground, 12, 400)
				statsTextCell(tk, formatSweetDuration(op.MaxMs), 62, false, true, tk.MutedForeground, 12, 400)
			})
		}
		ui.Row().Style(s.Height(6))
	})
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func statsNoDataRow(tk tokens) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(12, 18, 12, 18)).Children(func() {
		// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.StatsNoData()).Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
	})
}

func sweetKindsLine(kinds map[string]int) string {
	type pair struct {
		kind  string
		count int
	}
	pairs := make([]pair, 0, len(kinds))
	for kind, n := range kinds {
		if n > 0 && !isSweetInterruptionKind(kind) {
			pairs = append(pairs, pair{kind, n})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count != pairs[j].count {
			return pairs[i].count > pairs[j].count
		}
		return pairs[i].kind < pairs[j].kind
	})
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, locales.SettingsSweetStatsKindCount(sweetFailureKindLabel(p.kind), strconv.Itoa(p.count)))
	}
	return strings.Join(parts, " · ")
}

func (w *workspace) statsCodemodeCard(tk tokens, st sweetStats) {
	cm := st.Codemode
	op := st.CodemodeOp
	runs := 0
	failures := 0
	totalMs := int64(0)
	maxMs := int64(0)
	if op != nil {
		runs = op.Count
		failures = op.Failures
		totalMs = op.TotalMs
		maxMs = op.MaxMs
	} else if cm.Records > 0 {
		runs = cm.Records
		failures = cm.Failed
		totalMs = cm.TotalMs
		maxMs = cm.MaxMs
	}
	meta := ""
	if runs > 0 {
		meta = locales.SettingsSweetStatsOpMeta(formatSweetNumber(runs), formatSweetDuration(totalMs/int64(max(runs, 1))))
	}
	statsCard(tk, func() {
		statsCardHeader(tk, locales.StatsCodemodeTitle(), meta)
		if runs == 0 && cm.Records == 0 {
			statsNoDataRow(tk)
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(4, 18, 12, 18), s.Gap(16), s.Align(s.Center)).Children(func() {
			statsMetric(tk, locales.StatsCodemodeRuns(), formatSweetNumber(runs), "", tk.Foreground, "")
			statsMetricDivider(tk)
			failColor := tk.MutedForeground
			if failures > 0 {
				failColor = tk.Waiting
			}
			statsMetric(tk, locales.StatsCodemodeFailRate(), formatSweetRate(failures, runs),
				locales.SettingsSweetStatsTasksFailureMeta(strconv.Itoa(failures)), failColor, "")
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsCodemodeAvg(), formatSweetDuration(totalMs/int64(max(runs, 1))), "", tk.Foreground, "")
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsCodemodeMax(), formatSweetDuration(maxMs), "", tk.MutedForeground, "")
		})
		if op != nil && len(op.FailureKinds) > 0 {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if line := sweetKindsLine(op.FailureKinds); line != "" {
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 18, 12, 18)).Children(func() {
					// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.StatsFailureKinds()+": "+line).Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
				})
			}
		}
		if cm.Records > 0 {
			statsDivider(tk)
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 18, 2, 18)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.StatsCodemodeNote(formatSweetNumber(cm.Records))).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			})
			w.statsCodemodeTiming(tk, cm)
			ui.Row().Style(s.Width(s.Fill), s.Padding(4, 18, 12, 18), s.Gap(16), s.Align(s.Center)).Children(func() {
				statsMetric(tk, locales.StatsCodemodeToolCalls(), fmt.Sprintf("%.1f", cm.ToolCallsPerRun()), "", tk.Foreground, "")
				statsMetricDivider(tk)
				statsMetric(tk, locales.StatsCodemodeScript(), formatSweetBytes(cm.AvgScriptBytes()), "", tk.Foreground, "")
				statsMetricDivider(tk)
				statsMetric(tk, locales.StatsCodemodeOutput(), formatSweetBytes(cm.AvgOutputBytes()), "", tk.Foreground, "")
			})
			if len(cm.Errors) > 0 {
				last := cm.Errors[len(cm.Errors)-1]
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 18, 12, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(tk.Waiting) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(sweetFailureKindLabel(last.Kind)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tk.Waiting), s.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(clipSweetText(last.Error, 90)).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true)).Selectable()
				})
			}
		}
	})
}

func (w *workspace) statsCodemodeTiming(tk tokens, cm sweetCodemodeStats) {
	total := cm.AvgBuildMs() + cm.AvgRunMs() + cm.AvgToolWaitMs()
	buildCol := tk.Foreground.Alpha(0.30)
	runCol := tk.SystemAccent
	waitCol := tk.Waiting
	legend := func(color s.Color, label, value string) {
		ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(color))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label+" "+value).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 18, 8, 18), s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.05)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(s.Fill), s.Height(8), s.Radius(4), s.Overflow(s.Clip), s.Background(tk.Foreground.Alpha(0.05)), s.Gap(1)).Children(func() {
			weight := func(ms int64) float32 {
				if total <= 0 || ms <= 0 {
					return 0
				}
				return float32(ms)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b := weight(cm.AvgBuildMs()); b > 0 {
				// TODO(mygo 1.0): .Grow(b) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(buildCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Grow(b), s.Height(8), s.Background(buildCol))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r := weight(cm.AvgRunMs()); r > 0 {
				// TODO(mygo 1.0): .Grow(r) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(runCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Grow(r), s.Height(8), s.Background(runCol))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if w := weight(cm.AvgToolWaitMs()); w > 0 {
				// TODO(mygo 1.0): .Grow(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(waitCol) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Grow(w), s.Height(8), s.Background(waitCol))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Center)).Children(func() {
			legend(buildCol, locales.StatsCodemodeBuild(), formatSweetDuration(cm.AvgBuildMs()))
			legend(runCol, locales.StatsCodemodeRun(), formatSweetDuration(cm.AvgRunMs()))
			legend(waitCol, locales.StatsCodemodeWait(), formatSweetDuration(cm.AvgToolWaitMs()))
		})
	})
}

func (w *workspace) statsErrorsCard(tk tokens, st sweetStats) {
	statsCard(tk, func() {
		statsCardHeader(tk, locales.StatsErrorsTitle(), "")
		if st.Failures == 0 && st.OpInterruptions == 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 18, 16, 18), s.Gap(7), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(tk.Working.Alpha(0.14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(s.Width(16), s.Height(16), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.Background(tk.Working.Alpha(0.14))).Children(func() {
					// TODO(mygo 1.0): .TextColor(tk.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("✓").Style(s.FontSize(9), s.FontWeight(600), s.TextColor(tk.Working), s.SingleLine(true))
				})
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SettingsSweetStatsHealthy()).Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			})
			return
		}
		if len(st.FailureKinds) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(2, 18, 6, 18)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.StatsFailureKinds()).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			})
			type pair struct {
				kind  string
				count int
			}
			pairs := make([]pair, 0, len(st.FailureKinds))
			maxCount := 0
			for kind, n := range st.FailureKinds {
				if n <= 0 {
					continue
				}
				pairs = append(pairs, pair{kind, n})
				if n > maxCount {
					maxCount = n
				}
			}
			sort.Slice(pairs, func(i, j int) bool {
				if pairs[i].count != pairs[j].count {
					return pairs[i].count > pairs[j].count
				}
				return pairs[i].kind < pairs[j].kind
			})
			if len(pairs) > 8 {
				pairs = pairs[:8]
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, p := range pairs {
				color := tk.Danger
				if isSweetTrialFailureKind(p.kind) {
					color = tk.Waiting
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 18, 4, 18), s.Gap(10), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .Background(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(color))
					ui.Row().Style(s.Grow(1)).Children(func() {
						// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(sweetFailureKindLabel(p.kind)).Style(s.FontSize(12), s.TextColor(tk.Foreground), s.SingleLine(true))
					})
					const trackW float32 = 120
					filled := trackW * float32(p.count) / float32(max(maxCount, 1))
					if filled < 3 {
						filled = 3
					}
					// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(s.Width(trackW), s.Height(4), s.Radius(2), s.Background(tk.Foreground.Alpha(0.06))).Children(func() {
						// TODO(mygo 1.0): .Width(filled) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Background(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(filled), s.Height(4), s.Radius(2), s.Background(color))
					})
					statsTextCell(tk, formatSweetNumber(p.count), 52, false, true, tk.Foreground, 12, 500)
				})
			}
		}
		ops := make([]sweetOpAggregate, 0, len(st.AttentionOps)+len(st.TrialOps))
		ops = append(ops, st.AttentionOps...)
		ops = append(ops, st.TrialOps...)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(ops) > 0 {
			statsDivider(tk)
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 4, 18)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.StatsTopFailures()).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			})
			if len(ops) > 5 {
				ops = ops[:5]
			}
			for i, op := range ops {
				op := op
				if i > 0 {
					statsDivider(tk)
				}
				attention := op.AttentionFailures > 0
				color := tk.Waiting
				group := locales.SettingsSweetStatsTrial()
				if attention {
					color = tk.Danger
					group = locales.SettingsSweetStatsAttention()
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 10, 18), s.Gap(12), s.Align(s.Center)).Tooltip(op.LastError).Children(func() {
					ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(op.Name).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true))
							// TODO(mygo 1.0): .Background(color.Alpha(0.12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Row().Style(s.Padding(1, 6, 1, 6), s.Radius(4), s.Background(color.Alpha(0.12))).Children(func() {
								// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(group).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(color), s.SingleLine(true))
							})
						})
						detail := ""
						if op.LastError != "" {
							detail = clipSweetText(op.LastError, 96)
						} else if s := sweetFailureKindSummary(op, attention); s != "" {
							detail = s
						}
						if detail != "" {
							// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(detail).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
						}
					})
					ui.Column().Style(s.NoShrink(true), s.Align(s.End), s.Gap(2)).Children(func() {
						// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(formatSweetRate(op.Failures, op.Count)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(color), s.SingleLine(true), s.FontFeatures("tnum"))
						// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%d / %d", op.Failures, op.Count).Style(s.FontSize(10.5), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.FontFeatures("tnum"))
					})
				})
			}
		}
		ui.Row().Style(s.Height(6))
	})
}

func (w *workspace) statsPerformanceCard(tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsOpsMeta(formatSweetDuration(st.OpTimeMs))
	avgTask := int64(0)
	if st.Tasks > 0 {
		avgTask = st.TaskTimeMs / int64(st.Tasks)
	}
	statsCard(tk, func() {
		statsCardHeader(tk, locales.StatsPerformanceTitle(), meta)
		ui.Row().Style(s.Width(s.Fill), s.Padding(4, 18, 12, 18), s.Gap(16), s.Align(s.Center)).Children(func() {
			statsMetric(tk, locales.StatsModelLatency(), formatSweetDuration(st.ModelTimeMs/int64(max(st.ModelCalls, 1))),
				locales.StatsMetricMax(formatSweetDuration(st.ModelMaxMs)), tk.Foreground, "")
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsSessionP95(), formatSweetDuration(st.RequestP95Ms),
				locales.StatsMetricMax(formatSweetDuration(st.RequestP95Max)), tk.Foreground, "")
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsTaskDuration(), formatSweetDuration(avgTask),
				locales.StatsMetricMax(formatSweetDuration(st.TaskMaxMs)), tk.Foreground, "")
			statsMetricDivider(tk)
			statsMetric(tk, locales.StatsActiveTime(), formatSweetDuration(st.ElapsedMs),
				locales.SettingsSweetStatsSessionsCount(formatSweetNumber(st.Sessions)), tk.Foreground, "")
		})
		statsDivider(tk)
		ui.Row().Style(s.Width(s.Fill), s.Padding(8, 18, 4, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
			statsHeaderCell(tk, locales.SettingsSweetStatsSlowest(), 0, true, false)
			statsHeaderCell(tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(tk, locales.StatsMaxCol(), 62, false, true)
		})
		shown := 0
		for _, op := range st.Slowest {
			if op.Kind == "turn" || op.Kind == "task" {
				continue
			}
			if shown >= 6 {
				break
			}
			shown++
			op := op
			badge := "tool"
			badgeColor := tk.MutedForeground
			if op.Kind == "request" {
				badge = "model"
				badgeColor = tk.SystemAccent
			}
			ui.Row().Style(s.Width(s.Fill), s.Padding(7, 18, 7, 18), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(badgeColor.Alpha(0.12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(s.Padding(1, 5, 1, 5), s.Radius(4), s.Background(badgeColor.Alpha(0.12))).Children(func() {
					// TODO(mygo 1.0): .TextColor(badgeColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(badge).Style(s.FontSize(9.5), s.FontWeight(500), s.TextColor(badgeColor), s.SingleLine(true))
				})
				// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(op.Name).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true), s.Grow(1))
				statsTextCell(tk, formatSweetNumber(op.Count), 56, false, true, tk.MutedForeground, 11.5, 400)
				statsTextCell(tk, formatSweetDuration(op.AvgMs()), 62, false, true, tk.Foreground, 11.5, 400)
				statsTextCell(tk, formatSweetDuration(op.MaxMs), 62, false, true, tk.Foreground, 12, 500)
			})
		}
		if shown == 0 {
			statsNoDataRow(tk)
		}
		ui.Row().Style(s.Height(6))
	})
}

func (w *workspace) statsEmpty(tk tokens) {
	statsCard(tk, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(36, 24, 36, 24), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if src := iconSource("chart", colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(s.Width(26), s.Height(26)).IgnoreInput(true)
			}
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.StatsEmptyTitle()).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.StatsEmptyBody()).Style(s.FontSize(12), s.TextColor(tk.MutedForeground))
		})
	})
}

func (w *workspace) statsLogsFooter(tk tokens, st sweetStats) {
	statsCard(tk, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 18, 10, 18), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.StatsLogs()).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true))
				path := "—"
				if st.TraceDir != "" {
					path = abbreviate(st.TraceDir)
				}
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(path).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true)).Selectable()
			})
			if st.TraceDir != "" {
				dir := st.TraceDir
				outlineButton(tk, locales.SettingsSweetStatsOpenLogs(), func() { openPath(dir) })
				outlineButtonHint(tk, locales.SettingsSweetStatsClear(), locales.SettingsSweetStatsClearLogsTitle(), func() { w.confirmClearSweetLogs(dir) })
			}
		})
	})
}
