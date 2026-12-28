package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

func (w *workspace) statsView(c *ui.Context) {
	tk := w.tokens(c)
	if !w.sweetStatsReady {
		w.refreshSweetStats()
	}
	st := w.sweetStats

	root := ui.Column(c).Fill()
	if liquid(c) && tk.Dark {
		root = root.Material(paneGlass(tk))
	} else {
		root = root.Background(tk.Background)
	}
	pose := ui.Pose{}
	if !w.statsShown {
		w.statsShown = true
		pose = ui.Pose{Fade: 1, Scale: 0.985}
		c.After(time.Millisecond)
	}
	root = root.AnimatePose(pose, ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut})
	root.Children(func() {
		ui.Row(c).Height(headerHeight).DragWindow()
		w.statsHeader(c, tk, st)
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 26, 30, 26).Gap(16).Children(func() {
				w.statsNotices(c, tk)
				if statsEmpty(st) {
					w.statsEmpty(c, tk)
					w.statsLogsFooter(c, tk, st)
					return
				}
				w.statsKPIs(c, tk, st)
				if len(st.TaskList) > 0 {
					w.statsActivityCard(c, tk, st)
				}
				if len(st.Models) > 0 || st.Requests > 0 || st.CostUSD > 0 {
					w.statsModelsCard(c, tk, st)
				}
				if len(st.Tools) > 0 {
					w.statsToolsCard(c, tk, st)
				}
				w.statsCodemodeCard(c, tk, st)
				w.statsErrorsCard(c, tk, st)
				w.statsPerformanceCard(c, tk, st)
				w.statsLogsFooter(c, tk, st)
			})
		})
	})
}

func statsEmpty(st sweetStats) bool {
	return st.Sessions == 0 && st.Calls == 0 && len(st.Models) == 0 && len(st.Tools) == 0 &&
		st.Codemode.Records == 0 && st.CodemodeOp == nil && st.Tasks == 0
}

func (w *workspace) statsHeader(c *ui.Context, tk tokens, st sweetStats) {
	ui.Row(c).FillWidth().Padding(2, 26, 12, 26).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, locales.StatsTitle()).FontSize(20).FontWeight(600).
				TextColor(tk.Foreground).SingleLine()
			sub := ""
			if !statsEmpty(st) {
				sub = locales.StatsSubtitle(formatSweetNumber(st.Sessions), formatSweetNumber(st.Calls))
				if !st.LoadedAt.IsZero() {
					sub += " · " + locales.StatsLastUpdated(st.LoadedAt.Format("15:04"))
				}
			}
			if sub != "" {
				ui.Text(c, sub).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
			}
		})
		outlineButton(c, tk, locales.SettingsSweetStatsRefresh(), func() { w.refreshStatsWindow() })
	})
}

func (w *workspace) statsNotices(c *ui.Context, tk tokens) {
	if w.sweetStatsError != "" {
		statsBanner(c, tk, w.sweetStatsError, true)
	} else if w.sweetStatsNotice != "" {
		statsBanner(c, tk, w.sweetStatsNotice, false)
	}
	if w.sweetStats.Err != "" {
		statsBanner(c, tk, locales.SettingsSweetStatsReadFailed(w.sweetStats.Err), true)
	}
}

func statsBanner(c *ui.Context, tk tokens, msg string, warn bool) {
	bg := tk.Working.Alpha(0.10)
	fg := tk.Working
	if warn {
		bg = tk.Danger.Alpha(0.10)
		fg = tk.Danger
	}
	ui.Row(c).FillWidth().Padding(8, 12, 8, 12).Radius(8).Background(bg).Children(func() {
		ui.Text(c, msg).FontSize(11.5).TextColor(fg).Selectable()
	})
}

// statsCard is one grouped surface on the statistics page: a soft fill with a
// hairline edge, the same paper the settings groups use.
func statsCard(c *ui.Context, tk tokens, build func()) {
	ui.Column(c).FillWidth().Radius(12).Background(settingsCardFill(tk)).
		Border(1, tk.Foreground.Alpha(0.05)).Clip().Children(build)
}

func statsCardHeader(c *ui.Context, tk tokens, title, meta string) {
	ui.Row(c).FillWidth().Padding(14, 18, 10, 18).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(tk.Foreground).SingleLine()
		ui.Spacer(c)
		if meta != "" {
			ui.Text(c, meta).FontSize(11).TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
		}
	})
}

func statsDivider(c *ui.Context, tk tokens) {
	ui.Row(c).FillWidth().Padding(0, 18, 0, 18).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.07))
	})
}

func statsMetric(c *ui.Context, tk tokens, label, value, hint string, valueColor ui.Color, tip string) {
	col := ui.Column(c).Grow(1).Gap(4)
	if tip == "" {
		tip = hint
	}
	if tip != "" {
		col = col.Tooltip(tip)
	}
	col.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(tk.MutedForeground).SingleLine()
		ui.Text(c, value).FontSize(23).FontWeight(600).TextColor(valueColor).SingleLine().
			FontFeatures("tnum")
		if hint != "" {
			ui.Text(c, hint).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		}
	})
}

func statsMetricDivider(c *ui.Context, tk tokens) {
	ui.Box(c).Width(1).Height(38).Shrink(0).Background(tk.Foreground.Alpha(0.08))
}

func (w *workspace) statsKPIs(c *ui.Context, tk tokens, st sweetStats) {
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

	statsCard(c, tk, func() {
		ui.Row(c).FillWidth().Padding(16, 16, 16, 16).Gap(16).AlignItems(ui.Center).Children(func() {
			statsMetric(c, tk, locales.SettingsSweetStatsTasks(), strconv.Itoa(st.Tasks), taskHint, tk.Foreground, taskTip)
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.SettingsSweetStatsRequests(), formatSweetNumber(st.ModelCalls), modelHint, tk.Foreground, modelTip)
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsTools(), formatSweetNumber(st.ToolCalls), toolHint, tk.Foreground, toolTip)
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsErrors(), formatSweetNumber(st.Failures), errorHint, errorColor,
				locales.SettingsSweetStatsHealthSummary(strconv.Itoa(max(st.Calls-st.Failures-st.OpInterruptions, 0)),
					strconv.Itoa(st.TrialFailures), strconv.Itoa(st.AttentionFailures), strconv.Itoa(st.OpInterruptions)))
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.SettingsSweetStatsCost(), formatSweetCost(st.CostUSD), tokenHint, tk.Foreground, tokenTip)
		})
	})
}

// statsActivityCard is the daily activity chart: one rounded track per day,
// accent fill for succeeded tasks, danger for failed and waiting for
// unfinished ones.
func (w *workspace) statsActivityCard(c *ui.Context, tk tokens, st sweetStats) {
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
	legend := func(color ui.Color, label string) {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(8).Height(8).Radius(4).Background(color)
			ui.Text(c, label).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		})
	}
	statsCard(c, tk, func() {
		ui.Row(c).FillWidth().Padding(14, 18, 8, 18).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.SettingsSweetStatsChartTitle()).FontSize(13).FontWeight(600).TextColor(tk.Foreground).SingleLine()
			ui.Spacer(c)
			legend(okColor, locales.SettingsSweetStatsLegendSucceeded())
			ui.Row(c).Width(8)
			legend(failedColor, locales.SettingsSweetStatsLegendFailed())
			if hasUnfinished {
				ui.Row(c).Width(8)
				legend(unfinishedColor, locales.SettingsSweetStatsLegendUnfinished())
			}
		})
		ui.Row(c).FillWidth().Padding(4, 18, 12, 18).Gap(4).AlignItems(ui.End).Children(func() {
			for i, day := range days {
				day := day
				index := i
				dcol := ui.Column(c).Grow(1).AlignItems(ui.Center).Gap(5)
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
					ui.Row(c).Height(14).AlignItems(ui.Center).Children(func() {
						if day.Total > 0 {
							ui.Text(c, strconv.Itoa(day.Total)).FontSize(10).FontWeight(500).
								TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
						}
					})
					ui.Column(c).Width(20).Height(plotH).Padding(2, 2, 2, 2).Radius(10).
						Background(tk.Foreground.Alpha(0.05)).Justify(ui.End).AlignItems(ui.Center).Gap(2).Children(func() {
						segment := func(n int, color ui.Color) {
							if n <= 0 {
								return
							}
							h := maxFill * float32(n) / float32(maxTotal)
							if h < 4 {
								h = 4
							}
							ui.Box(c).Width(16).Height(h).Radius(8).Background(color)
						}
						segment(day.Unfinished, unfinishedColor)
						segment(day.Failed, failedColor)
						segment(day.OK, okColor)
					})
					ui.Row(c).Height(14).AlignItems(ui.Center).Children(func() {
						label := ""
						if (index%4 == 0 && index < len(days)-2) || index == len(days)-1 {
							if day.Today {
								label = locales.SettingsSweetStatsToday()
							} else {
								label = day.Label
							}
						}
						if label != "" {
							ui.Text(c, label).FontSize(11).TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
						}
					})
				})
			}
		})
	})
}

// statsHeaderCell is a table's column label.
func statsHeaderCell(c *ui.Context, tk tokens, label string, width float32, grow, right bool) {
	el := ui.Row(c)
	if grow {
		el = el.Grow(1)
	} else {
		el = el.Width(width)
	}
	if right {
		el = el.Justify(ui.End)
	}
	el.Children(func() {
		ui.Text(c, label).FontSize(10.5).FontWeight(500).TextColor(tk.MutedForeground).SingleLine()
	})
}

func statsTextCell(c *ui.Context, tk tokens, label string, width float32, grow, right bool, color ui.Color, size float32, weight int) {
	el := ui.Row(c)
	if grow {
		el = el.Grow(1)
	} else {
		el = el.Width(width)
	}
	if right {
		el = el.Justify(ui.End)
	}
	el.Children(func() {
		ui.Text(c, label).FontSize(size).FontWeight(weight).TextColor(color).SingleLine().FontFeatures("tnum")
	})
}

func statsShareBar(c *ui.Context, tk tokens, fraction float32, color ui.Color) {
	const barW float32 = 44
	filled := barW * fraction
	if fraction > 0 && filled < 2 {
		filled = 2
	}
	if filled > barW {
		filled = barW
	}
	ui.Row(c).Width(barW).Height(4).Radius(2).Background(tk.Foreground.Alpha(0.07)).Children(func() {
		if filled > 0 {
			ui.Box(c).Width(filled).Height(4).Radius(2).Background(color)
		}
	})
	ui.Text(c, formatSweetRate(int(fraction*1000+0.5), 1000)).FontSize(10.5).
		TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
}

func (w *workspace) statsModelsCard(c *ui.Context, tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsCostMeta(formatSweetNumber(st.Requests), formatSweetTokenCount(st.InputTokens+st.OutputTokens))
	cacheHit := "0%"
	if total := st.InputTokens + st.CacheRead; total > 0 {
		cacheHit = formatSweetRate(st.CacheRead, total)
	}
	statsCard(c, tk, func() {
		statsCardHeader(c, tk, locales.StatsModels(), meta)
		ui.Row(c).FillWidth().Padding(0, 18, 10, 18).Children(func() {
			ui.Text(c, locales.StatsTokensLine(
				formatSweetTokenCount(st.InputTokens), formatSweetTokenCount(st.OutputTokens),
				formatSweetTokenCount(st.ReasoningTokens), cacheHit)).
				FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
		})
		statsDivider(c, tk)
		ui.Row(c).FillWidth().Padding(8, 18, 4, 18).Gap(8).AlignItems(ui.Center).Children(func() {
			statsHeaderCell(c, tk, locales.StatsModelCol(), 0, true, false)
			statsHeaderCell(c, tk, locales.StatsShareCol(), 84, false, true)
			statsHeaderCell(c, tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(c, tk, locales.StatsFailCol(), 84, false, true)
			statsHeaderCell(c, tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(c, tk, locales.StatsMaxCol(), 62, false, true)
		})
		shown := st.Models
		if len(shown) > 8 {
			shown = shown[:8]
		}
		for _, m := range shown {
			m := m
			ui.Row(c).FillWidth().Padding(8, 18, 8, 18).Gap(8).AlignItems(ui.Center).Tooltip(m.Name).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, m.Name).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).SingleLine()
					if m.Provider != "" {
						ui.Text(c, m.Provider).FontSize(10.5).TextColor(tk.MutedForeground).SingleLine()
					}
				})
				ui.Row(c).Width(84).Gap(6).AlignItems(ui.Center).Children(func() {
					statsShareBar(c, tk, float32(formatSweetShare(m.Requests, st.Requests)), tk.SystemAccent)
				})
				statsTextCell(c, tk, formatSweetNumber(m.Requests), 56, false, true, tk.Foreground, 12, 500)
				failColor := tk.MutedForeground
				if m.Failures > 0 {
					failColor = tk.Danger
				}
				statsTextCell(c, tk, formatSweetRate(m.Failures, m.Requests), 84, false, true, failColor, 12, 500)
				statsTextCell(c, tk, formatSweetDuration(m.AvgMs()), 62, false, true, tk.Foreground, 12, 400)
				statsTextCell(c, tk, formatSweetDuration(m.MaxMs), 62, false, true, tk.MutedForeground, 12, 400)
			})
		}
		if len(shown) == 0 {
			statsNoDataRow(c, tk)
		}
		ui.Row(c).Height(6)
	})
}

func (w *workspace) statsToolsCard(c *ui.Context, tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsOpMeta(formatSweetNumber(st.ToolCalls), formatSweetDuration(st.ToolTimeMs/max64(int64(st.ToolCalls), 1)))
	statsCard(c, tk, func() {
		statsCardHeader(c, tk, locales.StatsToolsTitle(), meta)
		ui.Row(c).FillWidth().Padding(8, 18, 4, 18).Gap(8).AlignItems(ui.Center).Children(func() {
			statsHeaderCell(c, tk, locales.StatsToolCol(), 0, true, false)
			statsHeaderCell(c, tk, locales.StatsShareCol(), 84, false, true)
			statsHeaderCell(c, tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(c, tk, locales.StatsFailCol(), 84, false, true)
			statsHeaderCell(c, tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(c, tk, locales.StatsMaxCol(), 62, false, true)
		})
		for _, op := range st.Tools {
			op := op
			ui.Row(c).FillWidth().Padding(8, 18, 8, 18).Gap(8).AlignItems(ui.Center).Tooltip(op.Name).Children(func() {
				ui.Text(c, op.Name).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).SingleLine().
					Grow(1)
				ui.Row(c).Width(84).Gap(6).AlignItems(ui.Center).Children(func() {
					statsShareBar(c, tk, float32(formatSweetShare(op.Count, st.ToolCalls)), tk.SystemAccent)
				})
				statsTextCell(c, tk, formatSweetNumber(op.Count), 56, false, true, tk.Foreground, 12, 500)
				failColor := tk.MutedForeground
				if op.AttentionFailures > 0 {
					failColor = tk.Danger
				} else if op.TrialFailures > 0 {
					failColor = tk.Waiting
				}
				statsTextCell(c, tk, formatSweetRate(op.Failures, op.Count), 84, false, true, failColor, 12, 500)
				statsTextCell(c, tk, formatSweetDuration(op.AvgMs()), 62, false, true, tk.Foreground, 12, 400)
				statsTextCell(c, tk, formatSweetDuration(op.MaxMs), 62, false, true, tk.MutedForeground, 12, 400)
			})
		}
		ui.Row(c).Height(6)
	})
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func statsNoDataRow(c *ui.Context, tk tokens) {
	ui.Row(c).FillWidth().Padding(12, 18, 12, 18).Children(func() {
		ui.Text(c, locales.StatsNoData()).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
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

func (w *workspace) statsCodemodeCard(c *ui.Context, tk tokens, st sweetStats) {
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
	statsCard(c, tk, func() {
		statsCardHeader(c, tk, locales.StatsCodemodeTitle(), meta)
		if runs == 0 && cm.Records == 0 {
			statsNoDataRow(c, tk)
			return
		}
		ui.Row(c).FillWidth().Padding(4, 18, 12, 18).Gap(16).AlignItems(ui.Center).Children(func() {
			statsMetric(c, tk, locales.StatsCodemodeRuns(), formatSweetNumber(runs), "", tk.Foreground, "")
			statsMetricDivider(c, tk)
			failColor := tk.MutedForeground
			if failures > 0 {
				failColor = tk.Waiting
			}
			statsMetric(c, tk, locales.StatsCodemodeFailRate(), formatSweetRate(failures, runs),
				locales.SettingsSweetStatsTasksFailureMeta(strconv.Itoa(failures)), failColor, "")
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsCodemodeAvg(), formatSweetDuration(totalMs/int64(max(runs, 1))), "", tk.Foreground, "")
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsCodemodeMax(), formatSweetDuration(maxMs), "", tk.MutedForeground, "")
		})
		if op != nil && len(op.FailureKinds) > 0 {
			if line := sweetKindsLine(op.FailureKinds); line != "" {
				ui.Row(c).FillWidth().Padding(0, 18, 12, 18).Children(func() {
					ui.Text(c, locales.StatsFailureKinds()+": "+line).FontSize(11.5).
						TextColor(tk.MutedForeground).SingleLine()
				})
			}
		}
		if cm.Records > 0 {
			statsDivider(c, tk)
			ui.Row(c).FillWidth().Padding(10, 18, 2, 18).Children(func() {
				ui.Text(c, locales.StatsCodemodeNote(formatSweetNumber(cm.Records))).FontSize(11).
					TextColor(tk.MutedForeground).SingleLine()
			})
			w.statsCodemodeTiming(c, tk, cm)
			ui.Row(c).FillWidth().Padding(4, 18, 12, 18).Gap(16).AlignItems(ui.Center).Children(func() {
				statsMetric(c, tk, locales.StatsCodemodeToolCalls(), fmt.Sprintf("%.1f", cm.ToolCallsPerRun()), "", tk.Foreground, "")
				statsMetricDivider(c, tk)
				statsMetric(c, tk, locales.StatsCodemodeScript(), formatSweetBytes(cm.AvgScriptBytes()), "", tk.Foreground, "")
				statsMetricDivider(c, tk)
				statsMetric(c, tk, locales.StatsCodemodeOutput(), formatSweetBytes(cm.AvgOutputBytes()), "", tk.Foreground, "")
			})
			if len(cm.Errors) > 0 {
				last := cm.Errors[len(cm.Errors)-1]
				ui.Row(c).FillWidth().Padding(0, 18, 12, 18).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, sweetFailureKindLabel(last.Kind)).FontSize(11).FontWeight(500).
						TextColor(tk.Waiting).SingleLine()
					ui.Text(c, clipSweetText(last.Error, 90)).FontSize(11).TextColor(tk.MutedForeground).
						SingleLine().Selectable()
				})
			}
		}
	})
}

func (w *workspace) statsCodemodeTiming(c *ui.Context, tk tokens, cm sweetCodemodeStats) {
	total := cm.AvgBuildMs() + cm.AvgRunMs() + cm.AvgToolWaitMs()
	buildCol := tk.Foreground.Alpha(0.30)
	runCol := tk.SystemAccent
	waitCol := tk.Waiting
	legend := func(color ui.Color, label, value string) {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(7).Height(7).Radius(3.5).Background(color)
			ui.Text(c, label+" "+value).FontSize(11).TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
		})
	}
	ui.Column(c).FillWidth().Padding(8, 18, 8, 18).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(8).Radius(4).Clip().Background(tk.Foreground.Alpha(0.05)).Gap(1).Children(func() {
			weight := func(ms int64) float32 {
				if total <= 0 || ms <= 0 {
					return 0
				}
				return float32(ms)
			}
			if b := weight(cm.AvgBuildMs()); b > 0 {
				ui.Box(c).Grow(b).Height(8).Background(buildCol)
			}
			if r := weight(cm.AvgRunMs()); r > 0 {
				ui.Box(c).Grow(r).Height(8).Background(runCol)
			}
			if w := weight(cm.AvgToolWaitMs()); w > 0 {
				ui.Box(c).Grow(w).Height(8).Background(waitCol)
			}
		})
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
			legend(buildCol, locales.StatsCodemodeBuild(), formatSweetDuration(cm.AvgBuildMs()))
			legend(runCol, locales.StatsCodemodeRun(), formatSweetDuration(cm.AvgRunMs()))
			legend(waitCol, locales.StatsCodemodeWait(), formatSweetDuration(cm.AvgToolWaitMs()))
		})
	})
}

func (w *workspace) statsErrorsCard(c *ui.Context, tk tokens, st sweetStats) {
	statsCard(c, tk, func() {
		statsCardHeader(c, tk, locales.StatsErrorsTitle(), "")
		if st.Failures == 0 && st.OpInterruptions == 0 {
			ui.Row(c).FillWidth().Padding(10, 18, 16, 18).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Width(16).Height(16).Radius(8).Center().Background(tk.Working.Alpha(0.14)).Children(func() {
					ui.Text(c, "✓").FontSize(9).FontWeight(600).TextColor(tk.Working).SingleLine()
				})
				ui.Text(c, locales.SettingsSweetStatsHealthy()).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
			})
			return
		}
		if len(st.FailureKinds) > 0 {
			ui.Row(c).FillWidth().Padding(2, 18, 6, 18).Children(func() {
				ui.Text(c, locales.StatsFailureKinds()).FontSize(11).FontWeight(500).
					TextColor(tk.MutedForeground).SingleLine()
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
			for _, p := range pairs {
				color := tk.Danger
				if isSweetTrialFailureKind(p.kind) {
					color = tk.Waiting
				}
				ui.Row(c).FillWidth().Padding(4, 18, 4, 18).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(color)
					ui.Row(c).Grow(1).Children(func() {
						ui.Text(c, sweetFailureKindLabel(p.kind)).FontSize(12).TextColor(tk.Foreground).SingleLine()
					})
					const trackW float32 = 120
					filled := trackW * float32(p.count) / float32(max(maxCount, 1))
					if filled < 3 {
						filled = 3
					}
					ui.Row(c).Width(trackW).Height(4).Radius(2).Background(tk.Foreground.Alpha(0.06)).Children(func() {
						ui.Box(c).Width(filled).Height(4).Radius(2).Background(color)
					})
					statsTextCell(c, tk, formatSweetNumber(p.count), 52, false, true, tk.Foreground, 12, 500)
				})
			}
		}
		ops := make([]sweetOpAggregate, 0, len(st.AttentionOps)+len(st.TrialOps))
		ops = append(ops, st.AttentionOps...)
		ops = append(ops, st.TrialOps...)
		if len(ops) > 0 {
			statsDivider(c, tk)
			ui.Row(c).FillWidth().Padding(8, 18, 4, 18).Children(func() {
				ui.Text(c, locales.StatsTopFailures()).FontSize(11).FontWeight(500).
					TextColor(tk.MutedForeground).SingleLine()
			})
			if len(ops) > 5 {
				ops = ops[:5]
			}
			for i, op := range ops {
				op := op
				if i > 0 {
					statsDivider(c, tk)
				}
				attention := op.AttentionFailures > 0
				color := tk.Waiting
				group := locales.SettingsSweetStatsTrial()
				if attention {
					color = tk.Danger
					group = locales.SettingsSweetStatsAttention()
				}
				ui.Row(c).FillWidth().Padding(8, 18, 10, 18).Gap(12).AlignItems(ui.Center).Tooltip(op.LastError).Children(func() {
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, op.Name).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).SingleLine()
							ui.Row(c).Padding(1, 6, 1, 6).Radius(4).Background(color.Alpha(0.12)).Children(func() {
								ui.Text(c, group).FontSize(10).FontWeight(500).TextColor(color).SingleLine()
							})
						})
						detail := ""
						if op.LastError != "" {
							detail = clipSweetText(op.LastError, 96)
						} else if s := sweetFailureKindSummary(op, attention); s != "" {
							detail = s
						}
						if detail != "" {
							ui.Text(c, detail).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
						}
					})
					ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(2).Children(func() {
						ui.Text(c, formatSweetRate(op.Failures, op.Count)).FontSize(12).FontWeight(600).
							TextColor(color).SingleLine().FontFeatures("tnum")
						ui.Text(c, fmt.Sprintf("%d / %d", op.Failures, op.Count)).FontSize(10.5).
							TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
					})
				})
			}
		}
		ui.Row(c).Height(6)
	})
}

func (w *workspace) statsPerformanceCard(c *ui.Context, tk tokens, st sweetStats) {
	meta := locales.SettingsSweetStatsOpsMeta(formatSweetDuration(st.OpTimeMs))
	avgTask := int64(0)
	if st.Tasks > 0 {
		avgTask = st.TaskTimeMs / int64(st.Tasks)
	}
	statsCard(c, tk, func() {
		statsCardHeader(c, tk, locales.StatsPerformanceTitle(), meta)
		ui.Row(c).FillWidth().Padding(4, 18, 12, 18).Gap(16).AlignItems(ui.Center).Children(func() {
			statsMetric(c, tk, locales.StatsModelLatency(), formatSweetDuration(st.ModelTimeMs/int64(max(st.ModelCalls, 1))),
				locales.StatsMetricMax(formatSweetDuration(st.ModelMaxMs)), tk.Foreground, "")
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsSessionP95(), formatSweetDuration(st.RequestP95Ms),
				locales.StatsMetricMax(formatSweetDuration(st.RequestP95Max)), tk.Foreground, "")
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsTaskDuration(), formatSweetDuration(avgTask),
				locales.StatsMetricMax(formatSweetDuration(st.TaskMaxMs)), tk.Foreground, "")
			statsMetricDivider(c, tk)
			statsMetric(c, tk, locales.StatsActiveTime(), formatSweetDuration(st.ElapsedMs),
				locales.SettingsSweetStatsSessionsCount(formatSweetNumber(st.Sessions)), tk.Foreground, "")
		})
		statsDivider(c, tk)
		ui.Row(c).FillWidth().Padding(8, 18, 4, 18).Gap(8).AlignItems(ui.Center).Children(func() {
			statsHeaderCell(c, tk, locales.SettingsSweetStatsSlowest(), 0, true, false)
			statsHeaderCell(c, tk, locales.StatsCallsCol(), 56, false, true)
			statsHeaderCell(c, tk, locales.StatsAvgCol(), 62, false, true)
			statsHeaderCell(c, tk, locales.StatsMaxCol(), 62, false, true)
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
			ui.Row(c).FillWidth().Padding(7, 18, 7, 18).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Padding(1, 5, 1, 5).Radius(4).Background(badgeColor.Alpha(0.12)).Children(func() {
					ui.Text(c, badge).FontSize(9.5).FontWeight(500).TextColor(badgeColor).SingleLine()
				})
				ui.Text(c, op.Name).FontSize(12).FontWeight(500).TextColor(tk.Foreground).SingleLine().Grow(1)
				statsTextCell(c, tk, formatSweetNumber(op.Count), 56, false, true, tk.MutedForeground, 11.5, 400)
				statsTextCell(c, tk, formatSweetDuration(op.AvgMs()), 62, false, true, tk.Foreground, 11.5, 400)
				statsTextCell(c, tk, formatSweetDuration(op.MaxMs), 62, false, true, tk.Foreground, 12, 500)
			})
		}
		if shown == 0 {
			statsNoDataRow(c, tk)
		}
		ui.Row(c).Height(6)
	})
}

func (w *workspace) statsEmpty(c *ui.Context, tk tokens) {
	statsCard(c, tk, func() {
		ui.Column(c).FillWidth().Padding(36, 24, 36, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			if src := iconSource("chart", colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(26).Height(26).IgnoreInput(true)
			}
			ui.Text(c, locales.StatsEmptyTitle()).FontSize(15).FontWeight(600).TextColor(tk.Foreground).SingleLine()
			ui.Text(c, locales.StatsEmptyBody()).FontSize(12).TextColor(tk.MutedForeground)
		})
	})
}

func (w *workspace) statsLogsFooter(c *ui.Context, tk tokens, st sweetStats) {
	statsCard(c, tk, func() {
		ui.Row(c).FillWidth().Padding(10, 18, 10, 18).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, locales.StatsLogs()).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).SingleLine()
				path := "—"
				if st.TraceDir != "" {
					path = abbreviate(st.TraceDir)
				}
				ui.Text(c, path).FontSize(11).TextColor(tk.MutedForeground).SingleLine().Selectable()
			})
			if st.TraceDir != "" {
				dir := st.TraceDir
				outlineButton(c, tk, locales.SettingsSweetStatsOpenLogs(), func() { openPath(dir) })
				outlineButtonHint(c, tk, locales.SettingsSweetStatsClear(), locales.SettingsSweetStatsClearLogsTitle(), func() { w.confirmClearSweetLogs(dir) })
			}
		})
	})
}
