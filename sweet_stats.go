package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// Settings › Agent's Sweet activity view reads the compact session summaries
// Sweet appends to summary.jsonl (written when a session closes). Each line
// already aggregates the session's normalized operations — tool, request,
// turn and task — and lists its tasks, so the whole history can be reviewed
// without re-reading every raw trace file. The raw traces stay beside the
// summaries for drilling into one request afterward.

// sweetOpSummary is one operation group in a session summary.
type sweetOpSummary struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Count    int    `json:"count"`
	Failures int    `json:"failures"`
	Setup    int    `json:"setup,omitempty"`
	TotalMs  int64  `json:"total_ms"`
	MaxMs    int64  `json:"max_ms"`
}

type sweetSummaryTask struct {
	StartMs    int64  `json:"start_ms"`
	DurationMs int64  `json:"duration_ms"`
	Success    bool   `json:"success"`
	Prompt     string `json:"prompt"`
}

type sweetSessionSummary struct {
	Type         string                    `json:"type"`
	TraceFile    string                    `json:"trace_file"`
	Mode         string                    `json:"mode"`
	Version      string                    `json:"version"`
	StartedAt    string                    `json:"started_at"`
	ElapsedMs    int64                     `json:"elapsed_ms"`
	TaskCalls    int                       `json:"task_calls"`
	TaskFailures int                       `json:"task_failures"`
	TaskTimeMs   int64                     `json:"task_time_ms"`
	Operations   map[string]sweetOpSummary `json:"operations"`
	Tasks        []sweetSummaryTask        `json:"tasks"`
}

// sweetOpAggregate is one operation group across all recorded sessions.
type sweetOpAggregate struct {
	Kind     string
	Name     string
	Count    int
	Failures int
	Setup    int
	TotalMs  int64
	MaxMs    int64
}

// sweetTaskEntry is one user task across the history. StartedAt is resolved
// from the session's start time and the task's offset in it.
type sweetTaskEntry struct {
	StartedAt  time.Time
	DurationMs int64
	Success    bool
	Prompt     string
	TraceFile  string
}

// sweetStats is the Agent page's aggregated view of Sweet's history.
type sweetStats struct {
	Sessions     int
	Calls        int
	Failures     int
	OpTimeMs     int64
	Tasks        int
	TaskFailures int
	TaskTimeMs   int64
	Slowest      []sweetOpAggregate
	FailureOps   []sweetOpAggregate
	TaskList     []sweetTaskEntry
	TraceDir     string
	Err          string
}

// sweetLogsDir is where Sweet writes its trace logs and summary.jsonl:
// SWEET_LOG_DIR when set, otherwise logs/ under Sweet's install root, the
// same places Sweet's own traceDir uses.
func sweetLogsDir() string {
	if v := strings.TrimSpace(os.Getenv("SWEET_LOG_DIR")); v != "" {
		return v
	}
	root, err := sweetInstallRoot()
	if err != nil || root == "" {
		return ""
	}
	return filepath.Join(root, "logs")
}

// loadSweetStats reads summary.jsonl from the Sweet logs directory and folds
// all sessions into one view. A missing file is an empty history, not an
// error; a malformed line is skipped so one bad write cannot hide the rest.
func loadSweetStats() sweetStats {
	st := sweetStats{TraceDir: sweetLogsDir()}
	if st.TraceDir == "" {
		return st
	}
	f, err := os.Open(filepath.Join(st.TraceDir, "summary.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return st
	}
	if err != nil {
		st.Err = err.Error()
		return st
	}
	defer f.Close()

	ops := map[string]*sweetOpAggregate{}
	seen := map[string]bool{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var session sweetSessionSummary
		if err := json.Unmarshal([]byte(line), &session); err != nil {
			continue
		}
		if session.Type != "session_summary" {
			continue
		}
		// The same session can only have one summary; tolerate a file that
		// was appended to twice without counting its work twice.
		if session.TraceFile != "" {
			if seen[session.TraceFile] {
				continue
			}
			seen[session.TraceFile] = true
		}
		st.Sessions++

		for key, op := range session.Operations {
			kind, name := op.Kind, op.Name
			if kind == "" || name == "" {
				if i := strings.IndexByte(key, '/'); i >= 0 {
					if kind == "" {
						kind = key[:i]
					}
					if name == "" {
						name = key[i+1:]
					}
				}
			}
			if kind == "" {
				kind = "operation"
			}
			if name == "" {
				name = key
			}
			if op.Count <= 0 {
				continue
			}
			k := kind + "\x00" + name
			agg := ops[k]
			if agg == nil {
				agg = &sweetOpAggregate{Kind: kind, Name: name}
				ops[k] = agg
			}
			agg.Count += op.Count
			agg.Failures += op.Failures
			agg.Setup += op.Setup
			agg.TotalMs += op.TotalMs
			if op.MaxMs > agg.MaxMs {
				agg.MaxMs = op.MaxMs
			}
		}

		taskCalls, taskFailures, taskTime := session.TaskCalls, session.TaskFailures, session.TaskTimeMs
		if taskCalls == 0 && len(session.Tasks) > 0 {
			taskCalls = len(session.Tasks)
			for _, t := range session.Tasks {
				taskTime += t.DurationMs
				if !t.Success {
					taskFailures++
				}
			}
		}
		st.Tasks += taskCalls
		st.TaskFailures += taskFailures
		st.TaskTimeMs += taskTime

		startedAt, _ := time.Parse(time.RFC3339Nano, session.StartedAt)
		for _, t := range session.Tasks {
			entry := sweetTaskEntry{
				DurationMs: t.DurationMs,
				Success:    t.Success,
				Prompt:     t.Prompt,
				TraceFile:  session.TraceFile,
			}
			if !startedAt.IsZero() {
				entry.StartedAt = startedAt.Add(time.Duration(t.StartMs) * time.Millisecond)
			}
			st.TaskList = append(st.TaskList, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		st.Err = err.Error()
	}

	all := make([]sweetOpAggregate, 0, len(ops))
	for _, op := range ops {
		all = append(all, *op)
		st.Calls += op.Count
		st.Failures += op.Failures
		st.OpTimeMs += op.TotalMs
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.MaxMs != b.MaxMs {
			return a.MaxMs > b.MaxMs
		}
		if a.TotalMs != b.TotalMs {
			return a.TotalMs > b.TotalMs
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	st.Slowest = all
	for _, op := range all {
		if op.Failures > 0 {
			st.FailureOps = append(st.FailureOps, op)
		}
	}
	sort.Slice(st.FailureOps, func(i, j int) bool {
		a, b := st.FailureOps[i], st.FailureOps[j]
		// Compare failure ratios without floating point rounding.
		if a.Failures*b.Count != b.Failures*a.Count {
			return a.Failures*b.Count > b.Failures*a.Count
		}
		if a.Failures != b.Failures {
			return a.Failures > b.Failures
		}
		if a.TotalMs != b.TotalMs {
			return a.TotalMs > b.TotalMs
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	sort.Slice(st.TaskList, func(i, j int) bool {
		a, b := st.TaskList[i], st.TaskList[j]
		if a.DurationMs != b.DurationMs {
			return a.DurationMs > b.DurationMs
		}
		return a.StartedAt.After(b.StartedAt)
	})
	return st
}

// refreshSweetStats re-reads Sweet's summaries for the Agent page.
func (w *workspace) refreshSweetStats() {
	w.sweetStats = loadSweetStats()
	w.sweetStatsReady = true
}

const sweetStatsLimit = 6

// sweetStatsSection draws Settings › Agent's review of Sweet's history:
// overall totals, where time is going, where failures concentrate, and the
// longest tasks (the user's multi-step chains) with their total durations.
func (w *workspace) sweetStatsSection(c *ui.Context, tk tokens) {
	if !w.sweetStatsReady {
		w.refreshSweetStats()
	}
	st := w.sweetStats
	sectionLabel(c, tk, locales.SettingsSweetStats())
	settingsCard(c, tk, func() {
		if st.Err != "" {
			sweetStatsNote(c, tk, locales.SettingsSweetStatsReadFailed(st.Err), true)
			cardDivider(c, tk)
		}
		if st.Sessions == 0 {
			sweetStatsNote(c, tk, locales.SettingsSweetStatsNoSessions(), false)
		} else {
			sweetStatsValueRow(c, tk, locales.SettingsSweetStatsSessions(), strconv.Itoa(st.Sessions))
			cardDivider(c, tk)
			sweetStatsRow(c, tk, locales.SettingsSweetStatsCalls(),
				locales.SettingsSweetStatsCallsValue(
					strconv.Itoa(st.Calls),
					strconv.Itoa(st.Failures),
					formatSweetRate(st.Failures, st.Calls),
					formatSweetDuration(st.OpTimeMs),
				), false)
			cardDivider(c, tk)
			sweetStatsRow(c, tk, locales.SettingsSweetStatsTasks(),
				locales.SettingsSweetStatsTasksValue(
					strconv.Itoa(st.Tasks),
					strconv.Itoa(st.TaskFailures),
					formatSweetDuration(st.TaskTimeMs),
				), st.TaskFailures > 0)
		}
		cardDivider(c, tk)
		ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, locales.SettingsSweetStatsTraceLogs()).FontSize(13).TextColor(tk.Foreground)
				path := st.TraceDir
				if path == "" {
					path = "—"
				} else {
					path = abbreviate(path)
				}
				ui.Text(c, path).FontSize(11).TextColor(tk.MutedForeground).SingleLine().Selectable()
			})
			ui.Spacer(c)
			ui.Row(c).Gap(6).Children(func() {
				outlineButton(c, tk, locales.SettingsSweetStatsRefresh(), func() {
					w.refreshSweetStats()
					w.invalidateSettings()
				})
				if st.TraceDir != "" {
					dir := st.TraceDir
					outlineButton(c, tk, locales.SettingsSweetStatsOpenLogs(), func() { openPath(dir) })
				}
			})
		})
	})

	if len(st.Slowest) > 0 {
		sectionLabel(c, tk, locales.SettingsSweetStatsSlowest())
		settingsCard(c, tk, func() {
			for i, op := range sweetTopOps(st.Slowest, sweetStatsLimit) {
				if i > 0 {
					cardDivider(c, tk)
				}
				sweetOpRow(c, tk, op, false)
			}
		})
	}
	if st.Sessions > 0 {
		sectionLabel(c, tk, locales.SettingsSweetStatsFailures())
		settingsCard(c, tk, func() {
			if len(st.FailureOps) == 0 {
				sweetStatsNote(c, tk, locales.SettingsSweetStatsNoFailures(), false)
				return
			}
			for i, op := range sweetTopOps(st.FailureOps, sweetStatsLimit) {
				if i > 0 {
					cardDivider(c, tk)
				}
				sweetOpRow(c, tk, op, true)
			}
		})
	}
	if len(st.TaskList) > 0 {
		sectionLabel(c, tk, locales.SettingsSweetStatsLongestTasks())
		settingsCard(c, tk, func() {
			for i, task := range sweetTopTasks(st.TaskList, sweetStatsLimit) {
				if i > 0 {
					cardDivider(c, tk)
				}
				prompt := strings.TrimSpace(task.Prompt)
				if prompt == "" {
					prompt = locales.SettingsSweetStatsNoPrompt()
				}
				status := locales.SettingsSweetStatsTaskOk()
				if !task.Success {
					status = locales.SettingsSweetStatsTaskFailed()
				}
				when := "—"
				if !task.StartedAt.IsZero() {
					when = task.StartedAt.Local().Format("01-02 15:04")
				}
				sweetTaskRow(c, tk, st.TraceDir, task,
					clipSweetText(prompt, 52),
					locales.SettingsSweetStatsTaskDetail(status, formatSweetDuration(task.DurationMs), when))
			}
		})
	}
}

func sweetTopOps(ops []sweetOpAggregate, limit int) []sweetOpAggregate {
	if len(ops) > limit {
		return ops[:limit]
	}
	return ops
}

func sweetTopTasks(tasks []sweetTaskEntry, limit int) []sweetTaskEntry {
	if len(tasks) > limit {
		return tasks[:limit]
	}
	return tasks
}

func sweetOpRow(c *ui.Context, tk tokens, op sweetOpAggregate, warn bool) {
	avg := int64(0)
	if op.Count > 0 {
		avg = op.TotalMs / int64(op.Count)
	}
	detail := locales.SettingsSweetStatsOpDetail(
		strconv.Itoa(op.Count),
		formatSweetDuration(avg),
		formatSweetDuration(op.MaxMs),
		strconv.Itoa(op.Failures),
		formatSweetRate(op.Failures, op.Count),
	)
	sweetStatsRow(c, tk, clipSweetText(op.Kind+" · "+op.Name, 52), detail, warn && op.Failures > 0)
}

func sweetStatsValueRow(c *ui.Context, tk tokens, label, value string) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		ui.Text(c, value).FontSize(12).TextColor(tk.MutedForeground)
	})
}

func sweetStatsRow(c *ui.Context, tk tokens, title, detail string, warn bool) {
	color := tk.MutedForeground
	if warn {
		color = tk.Waiting
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).TextColor(tk.Foreground).SingleLine()
			ui.Text(c, detail).FontSize(11).TextColor(color)
		})
		ui.Spacer(c)
	})
}

func sweetStatsNote(c *ui.Context, tk tokens, msg string, warn bool) {
	color := tk.MutedForeground
	if warn {
		color = tk.Waiting
	}
	ui.Row(c).Padding(10, 16, 10, 16).Children(func() {
		ui.Text(c, msg).FontSize(11).TextColor(color).Selectable()
	})
}

// sweetTaskRow is one recorded task; when its session's raw trace is known,
// clicking the row opens that trace in the default handler.
func sweetTaskRow(c *ui.Context, tk tokens, traceDir string, task sweetTaskEntry, title, detail string) {
	color := tk.MutedForeground
	if !task.Success {
		color = tk.Waiting
	}
	row := ui.Row(c).Padding(10, 16, 10, 16).Gap(12)
	if traceDir != "" && task.TraceFile != "" {
		path := filepath.Join(traceDir, task.TraceFile)
		row = row.Cursor(ui.CursorPointer).OnClick(func() { openPath(path) })
	}
	row.Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).TextColor(tk.Foreground).SingleLine()
			ui.Text(c, detail).FontSize(11).TextColor(color)
		})
		ui.Spacer(c)
	})
}

func clipSweetText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func formatSweetDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	switch {
	case ms < 1000:
		return fmt.Sprintf("%dms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	case ms < 3_600_000:
		s := ms / 1000
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	default:
		m := ms / 60_000
		return fmt.Sprintf("%dh%02dm", m/60, m%60)
	}
}

func formatSweetRate(failures, count int) string {
	if count <= 0 {
		return "0%"
	}
	pct := float64(failures) * 100 / float64(count)
	if math.Abs(pct-math.Round(pct)) < 0.05 {
		return fmt.Sprintf("%.0f%%", math.Round(pct))
	}
	return fmt.Sprintf("%.1f%%", pct)
}
