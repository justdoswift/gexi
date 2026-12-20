package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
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
	Kind           string               `json:"kind"`
	Name           string               `json:"name"`
	Count          int                  `json:"count"`
	Failures       int                  `json:"failures"`
	Interruptions  int                  `json:"interruptions,omitempty"`
	Setup          int                  `json:"setup,omitempty"`
	TotalMs        int64                `json:"total_ms"`
	MaxMs          int64                `json:"max_ms"`
	LastError      string               `json:"last_error,omitempty"`
	FailureKinds   map[string]int       `json:"failure_kinds,omitempty"`
	RootTools      map[string]int       `json:"root_tools,omitempty"`
	FailureSamples []sweetFailureSample `json:"failure_samples,omitempty"`
}

type sweetFailureSample struct {
	At          string `json:"at"`
	FailureKind string `json:"failure_kind"`
	Tool        string `json:"tool,omitempty"`
	Error       string `json:"error,omitempty"`
}

type sweetSummaryTask struct {
	StartMs         int64   `json:"start_ms"`
	DurationMs      int64   `json:"duration_ms"`
	Success         bool    `json:"success"`
	Prompt          string  `json:"prompt"`
	Error           string  `json:"error"`
	InputTokens     int     `json:"input_tokens"`
	OutputTokens    int     `json:"output_tokens"`
	CacheRead       int     `json:"cache_read"`
	CacheWrite      int     `json:"cache_write"`
	ReasoningTokens int     `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	Requests        int     `json:"requests"`
	FailureKind     string  `json:"failure_kind,omitempty"`
}

type sweetSessionSummary struct {
	Type            string                    `json:"type"`
	TraceFile       string                    `json:"trace_file"`
	Mode            string                    `json:"mode"`
	Version         string                    `json:"version"`
	StartedAt       string                    `json:"started_at"`
	ElapsedMs       int64                     `json:"elapsed_ms"`
	Open            bool                      `json:"open,omitempty"`
	TaskCalls       int                       `json:"task_calls"`
	TaskFailures    int                       `json:"task_failures"`
	TaskTimeMs      int64                     `json:"task_time_ms"`
	Requests        int                       `json:"requests"`
	InputTokens     int                       `json:"input_tokens"`
	OutputTokens    int                       `json:"output_tokens"`
	CacheRead       int                       `json:"cache_read"`
	CacheWrite      int                       `json:"cache_write"`
	ReasoningTokens int                       `json:"reasoning_tokens"`
	CostUSD         float64                   `json:"cost_usd"`
	RequestP95Ms    int64                     `json:"request_p95_ms"`
	Interruptions   int                       `json:"interruptions,omitempty"`
	Operations      map[string]sweetOpSummary `json:"operations"`
	Tasks           []sweetSummaryTask        `json:"tasks"`
}

// sweetOpAggregate is one operation group across all recorded sessions.
type sweetOpAggregate struct {
	Kind              string
	Name              string
	Count             int
	Failures          int
	AttentionFailures int
	TrialFailures     int
	Interruptions     int
	Setup             int
	TotalMs           int64
	MaxMs             int64
	LastError         string
	FailureKinds      map[string]int
	RootTools         map[string]int
	FailureSamples    []sweetFailureSample
}

func isInterruptionError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "aborted") || strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled") || strings.Contains(lower, "trace closed before settle")
}

func mergeCountMaps(dst *map[string]int, src map[string]int) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]int{}
	}
	for k, v := range src {
		(*dst)[k] += v
	}
}

func isSweetInterruptionKind(kind string) bool {
	return kind == "user_aborted" || kind == "unsettled"
}

// Tool retries are normal feedback while Sweet works: a mistyped script, a
// stale edit anchor, or a failed test is handed back to the model to fix.
// Everything else is surfaced as needing attention.
func isSweetTrialFailureKind(kind string) bool {
	switch kind {
	case "script_error", "validation", "verification_failed", "environment":
		return true
	}
	return false
}

// classifySweetSummaryFailure mirrors Sweet's failure buckets for older
// summaries that counted failures without writing failure_kinds.
func classifySweetSummaryFailure(kind, name, msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "operation was aborted") || strings.Contains(lower, "script aborted") || lower == "aborted" || strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled"):
		return "user_aborted"
	case strings.Contains(lower, "trace closed before settle"):
		return "unsettled"
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout"):
		return "timeout"
	case strings.Contains(lower, "validation failed") || strings.Contains(lower, "missing required") || strings.Contains(lower, "could not find the exact text") || strings.Contains(lower, "invalid timeout") || strings.Contains(lower, "usage:"):
		return "validation"
	case strings.Contains(lower, "enoent") || strings.Contains(lower, "no such file") || strings.Contains(lower, "modulenotfound") || strings.Contains(lower, "command not found"):
		return "environment"
	case strings.Contains(lower, "--- fail") || strings.Contains(lower, "fail\t") || strings.Contains(lower, "build failed") || strings.Contains(lower, "failed to compile") || strings.Contains(lower, "exit code 1"):
		return "verification_failed"
	case kind == "request" || kind == "turn":
		return "provider_error"
	case strings.Contains(lower, "script failed") || strings.Contains(lower, "script error") || (kind == "tool" && name == "codemode"):
		return "script_error"
	case kind == "tool":
		return "tool_error"
	default:
		return "unknown"
	}
}

func sweetFailureKindBreakdown(op sweetOpAggregate) (attention, trial map[string]int) {
	attention, trial = map[string]int{}, map[string]int{}
	counted := 0
	for kind, n := range op.FailureKinds {
		if n <= 0 || isSweetInterruptionKind(kind) {
			continue
		}
		counted += n
		if isSweetTrialFailureKind(kind) {
			trial[kind] += n
		} else {
			attention[kind] += n
		}
	}
	if missing := op.Failures - counted; missing > 0 {
		kind := classifySweetSummaryFailure(op.Kind, op.Name, op.LastError)
		if isSweetInterruptionKind(kind) {
			kind = "unknown"
		}
		if isSweetTrialFailureKind(kind) {
			trial[kind] += missing
		} else {
			attention[kind] += missing
		}
	}
	return attention, trial
}

func countSweetFailureKinds(kinds map[string]int) int {
	total := 0
	for _, n := range kinds {
		total += n
	}
	return total
}

func sweetFailureBuckets(op sweetOpAggregate) (attention, trial int) {
	attentionKinds, trialKinds := sweetFailureKindBreakdown(op)
	return countSweetFailureKinds(attentionKinds), countSweetFailureKinds(trialKinds)
}

func sortSweetFailureOps(ops []sweetOpAggregate, failures func(sweetOpAggregate) int) {
	sort.Slice(ops, func(i, j int) bool {
		a, b := ops[i], ops[j]
		af, bf := failures(a), failures(b)
		if af*b.Count != bf*a.Count {
			return af*b.Count > bf*a.Count
		}
		if af != bf {
			return af > bf
		}
		if a.TotalMs != b.TotalMs {
			return a.TotalMs > b.TotalMs
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
}

// sweetTaskEntry is one user task across the history. StartedAt is resolved
// from the session's start time and the task's offset in it.
type sweetTaskEntry struct {
	StartedAt       time.Time
	DurationMs      int64
	Success         bool
	Prompt          string
	TraceFile       string
	Error           string
	InputTokens     int
	OutputTokens    int
	CacheRead       int
	CacheWrite      int
	ReasoningTokens int
	CostUSD         float64
	Requests        int
}

// sweetStats is the Agent page's aggregated view of Sweet's history.
type sweetVersionStats struct {
	Version      string
	Sessions     int
	Calls        int
	Failures     int
	Tasks        int
	TaskTimeMs   int64
	Requests     int
	InputTokens  int
	OutputTokens int
	CostUSD      float64
}

type sweetStats struct {
	Sessions          int
	Calls             int
	Failures          int
	AttentionFailures int
	TrialFailures     int
	Interruptions     int
	OpInterruptions   int
	Versions          []sweetVersionStats
	OpTimeMs          int64
	Tasks             int
	TaskFailures      int
	TaskTimeMs        int64
	Requests          int
	InputTokens       int
	OutputTokens      int
	CacheRead         int
	CacheWrite        int
	ReasoningTokens   int
	CostUSD           float64
	Slowest           []sweetOpAggregate
	FailureOps        []sweetOpAggregate
	AttentionOps      []sweetOpAggregate
	TrialOps          []sweetOpAggregate
	TaskList          []sweetTaskEntry
	TraceDir          string
	Err               string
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

// splitSweetSummaryLines returns summary.jsonl's non-empty trimmed lines,
// newest first. Each line is a subslice of data, so no line is copied.
func splitSweetSummaryLines(data []byte) [][]byte {
	lines := make([][]byte, 0, len(data)/512+1)
	for end := len(data); end > 0; {
		start := bytes.LastIndexByte(data[:end], '\n') + 1
		if line := bytes.TrimSpace(data[start:end]); len(line) > 0 {
			lines = append(lines, line)
		}
		end = start - 1
	}
	return lines
}

// parseSweetSummaries decodes the valid session summaries across workers.
// Each worker keeps its lines in file order, so reading the returned blocks
// in order gives the same newest-first sequence as a serial scan.
func parseSweetSummaries(lines [][]byte, workers int) [][]sweetSessionSummary {
	if len(lines) == 0 {
		return nil
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(lines) {
		workers = len(lines)
	}
	if workers == 1 || len(lines) < 48 {
		block := make([]sweetSessionSummary, 0, len(lines))
		for _, line := range lines {
			var s sweetSessionSummary
			if json.Unmarshal(line, &s) != nil || s.Type != "session_summary" || s.StartedAt == "" {
				continue
			}
			block = append(block, s)
		}
		return [][]sweetSessionSummary{block}
	}
	blocks := make([][]sweetSessionSummary, workers)
	var wg sync.WaitGroup
	per := (len(lines) + workers - 1) / workers
	for w := 0; w < workers; w++ {
		from := w * per
		if from >= len(lines) {
			break
		}
		to := min(from+per, len(lines))
		wg.Add(1)
		go func(slot int, chunk [][]byte) {
			defer wg.Done()
			out := make([]sweetSessionSummary, 0, len(chunk))
			for _, line := range chunk {
				var s sweetSessionSummary
				if json.Unmarshal(line, &s) != nil || s.Type != "session_summary" || s.StartedAt == "" {
					continue
				}
				out = append(out, s)
			}
			blocks[slot] = out
		}(w, lines[from:to])
	}
	wg.Wait()
	return blocks
}

// loadSweetStats reads summary.jsonl from the Sweet logs directory and folds
// all sessions into one view. A missing file is an empty history, not an
// error; a malformed line is skipped so one bad write cannot hide the rest.
func loadSweetStats() sweetStats {
	st := sweetStats{TraceDir: sweetLogsDir()}
	if st.TraceDir == "" {
		return st
	}
	data, err := os.ReadFile(filepath.Join(st.TraceDir, "summary.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return st
	}
	if err != nil {
		st.Err = err.Error()
		return st
	}

	ops := map[string]*sweetOpAggregate{}
	versions := map[string]*sweetVersionStats{}
	seen := map[string]bool{}
	// Sweet appends updated snapshots while a task runs and again on close.
	// Walk newest first so the latest valid snapshot wins for each trace file.
	// Reading the file once and slicing its lines backwards avoids copying
	// every line into a string and unmarshalling it a second time. Decoding
	// runs across all cores; folding stays in file order below so which
	// snapshot wins (and which LastError is kept) is deterministic.
	blocks := parseSweetSummaries(splitSweetSummaryLines(data), runtime.GOMAXPROCS(0))
	for _, block := range blocks {
		for i := range block {
			session := &block[i]
			// The same session can only have one summary; polish snapshots for a
			// trace are appended over time and the latest one is authoritative.
			if session.TraceFile != "" {
				if seen[session.TraceFile] {
					continue
				}
				seen[session.TraceFile] = true
			}
			// Old versions wrote a summary for even empty short-lived sessions;
			// closed sessions without tasks would dilute the stats. Keep live
			// snapshots even before their first task settles.
			if !session.Open && session.TaskCalls == 0 && len(session.Tasks) == 0 {
				continue
			}
			st.Sessions++

			ver := session.Version
			if ver == "" {
				ver = "unknown"
			}
			vs := versions[ver]
			if vs == nil {
				vs = &sweetVersionStats{Version: ver}
				versions[ver] = vs
			}
			vs.Sessions++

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
				if kind == "task" {
					continue
				}
				k := kind + "\x00" + name
				agg := ops[k]
				if agg == nil {
					agg = &sweetOpAggregate{Kind: kind, Name: name}
					ops[k] = agg
				}
				failures := op.Failures
				interruptions := op.Interruptions
				if failures > 0 && interruptions == 0 && len(op.FailureKinds) == 0 &&
					(op.Kind == "task" || op.Kind == "request" || op.Kind == "turn") && isInterruptionError(op.LastError) {
					interruptions = failures
					failures = 0
				}
				agg.Count += op.Count
				agg.Failures += failures
				agg.Interruptions += interruptions
				agg.Setup += op.Setup
				mergeCountMaps(&agg.FailureKinds, op.FailureKinds)
				mergeCountMaps(&agg.RootTools, op.RootTools)
				agg.FailureSamples = append(agg.FailureSamples, op.FailureSamples...)
				if len(agg.FailureSamples) > 5 {
					agg.FailureSamples = agg.FailureSamples[len(agg.FailureSamples)-5:]
				}
				agg.TotalMs += op.TotalMs
				if op.MaxMs > agg.MaxMs {
					agg.MaxMs = op.MaxMs
				}
				vs.Calls += op.Count
				vs.Failures += failures
				if op.LastError != "" {
					agg.LastError = op.LastError
				}
			}

			taskCalls, taskFailures, taskTime := session.TaskCalls, session.TaskFailures, session.TaskTimeMs
			if taskCalls == 0 && len(session.Tasks) > 0 {
				taskCalls = len(session.Tasks)
				for _, t := range session.Tasks {
					taskTime += t.DurationMs
					if !t.Success && !isInterruptionError(t.Error) && t.FailureKind != "user_aborted" && t.FailureKind != "unsettled" {
						taskFailures++
					}
				}
			}
			// Old summaries counted aborted or unsettled tasks as failures.
			if taskFailures > 0 && len(session.Tasks) > 0 {
				interruptedTasks := 0
				for _, t := range session.Tasks {
					if !t.Success && (isInterruptionError(t.Error) || t.FailureKind == "user_aborted" || t.FailureKind == "unsettled") {
						interruptedTasks++
					}
				}
				if interruptedTasks > taskFailures {
					interruptedTasks = taskFailures
				}
				taskFailures -= interruptedTasks
			}
			st.Tasks += taskCalls
			st.Interruptions += session.Interruptions
			st.TaskFailures += taskFailures
			st.TaskTimeMs += taskTime
			st.Requests += session.Requests
			st.InputTokens += session.InputTokens
			st.OutputTokens += session.OutputTokens
			st.CacheRead += session.CacheRead
			st.CacheWrite += session.CacheWrite
			st.ReasoningTokens += session.ReasoningTokens
			st.CostUSD += session.CostUSD
			vs.Tasks += taskCalls
			vs.TaskTimeMs += taskTime
			vs.Requests += session.Requests
			vs.InputTokens += session.InputTokens
			vs.OutputTokens += session.OutputTokens
			vs.CostUSD += session.CostUSD

			var startedAt time.Time
			if len(session.Tasks) > 0 {
				startedAt, _ = time.Parse(time.RFC3339Nano, session.StartedAt)
			}
			for _, t := range session.Tasks {
				entry := sweetTaskEntry{
					DurationMs: t.DurationMs, Success: t.Success, Prompt: t.Prompt,
					TraceFile: session.TraceFile, Error: t.Error,
					InputTokens: t.InputTokens, OutputTokens: t.OutputTokens,
					CacheRead: t.CacheRead, CacheWrite: t.CacheWrite,
					ReasoningTokens: t.ReasoningTokens, CostUSD: t.CostUSD,
					Requests: t.Requests,
				}
				if !startedAt.IsZero() {
					entry.StartedAt = startedAt.Add(time.Duration(t.StartMs) * time.Millisecond)
				}
				st.TaskList = append(st.TaskList, entry)
			}
		}
	}
	for _, v := range versions {
		st.Versions = append(st.Versions, *v)
	}
	sort.Slice(st.Versions, func(i, j int) bool { return st.Versions[i].Version > st.Versions[j].Version })

	all := make([]sweetOpAggregate, 0, len(ops))
	for _, op := range ops {
		op.AttentionFailures, op.TrialFailures = sweetFailureBuckets(*op)
		all = append(all, *op)
		st.Calls += op.Count
		st.Failures += op.Failures
		st.AttentionFailures += op.AttentionFailures
		st.TrialFailures += op.TrialFailures
		st.OpInterruptions += op.Interruptions
		// A turn spans its requests and tool calls. Adding both the parent
		// turn and its children double-counts the same wall time, so the
		// operations total is the sum of the leaf (non-turn) operations.
		if op.Kind != "turn" {
			st.OpTimeMs += op.TotalMs
		}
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
	for i := range all {
		if len(all[i].FailureSamples) > 5 {
			all[i].FailureSamples = all[i].FailureSamples[len(all[i].FailureSamples)-5:]
		}
	}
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
	for _, op := range all {
		if op.AttentionFailures > 0 {
			st.AttentionOps = append(st.AttentionOps, op)
		}
		if op.TrialFailures > 0 {
			st.TrialOps = append(st.TrialOps, op)
		}
	}
	sortSweetFailureOps(st.AttentionOps, func(op sweetOpAggregate) int { return op.AttentionFailures })
	sortSweetFailureOps(st.TrialOps, func(op sweetOpAggregate) int { return op.TrialFailures })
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

// clearSweetLogs removes Sweet's JSONL trace logs and summary from dir. Only
// regular .jsonl files are removed; directories and unrelated files stay.
func clearSweetLogs(dir string) (int, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return 0, errors.New("Sweet logs directory is unavailable")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	var firstErr error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

func (w *workspace) clearSweetStatsLogs(dir string) {
	if _, err := clearSweetLogs(dir); err != nil {
		w.sweetStatsError = locales.SettingsSweetStatsClearLogsFailed(err.Error())
		w.sweetStatsNotice = ""
		w.invalidateSettings()
		return
	}
	w.refreshSweetStats()
	w.sweetStatsError = ""
	w.sweetStatsNotice = locales.SettingsSweetStatsClearLogsDone()
	w.invalidateSettings()
}

// confirmClearSweetLogs asks before deleting Sweet's logs, then refreshes
// the stats card so the cleared history is reflected immediately.
func (w *workspace) confirmClearSweetLogs(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	w.sweetStatsNotice = ""
	w.sweetStatsError = ""
	w.askConfirm(nativeAsk{
		kind:        mygo.MessageWarning,
		title:       locales.SettingsSweetStatsClearLogsTitle(),
		message:     locales.SettingsSweetStatsClearLogsBody(),
		buttons:     []string{locales.SettingsSweetStatsClearLogs(), locales.Cancel()},
		def:         1,
		cancel:      1,
		destructive: 0,
	}, func(button int) {
		if button == 0 {
			w.clearSweetStatsLogs(dir)
		}
	})
}

const (
	sweetSlowLimit    = 4
	sweetFailureLimit = 3
	sweetTaskLimit    = 4
)

func sweetStatsHeading(c *ui.Context, tk tokens, title, meta string) {
	ui.Row(c).FillWidth().Padding(2, 2, 0, 2).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(tk.MutedForeground)
		ui.Spacer(c)
		if meta != "" {
			ui.Text(c, meta).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		}
	})
}

// sweetStatsSection draws Settings › Agent's review of Sweet's history:
// overview metrics, visual comparisons for slow operations and failure
// hotspots, and the longest tasks with their raw trace entry points.
func (w *workspace) sweetStatsSection(c *ui.Context, tk tokens) {
	if !w.sweetStatsReady {
		w.refreshSweetStats()
	}
	st := w.sweetStats
	meta := ""
	if st.Sessions > 0 {
		meta = locales.SettingsSweetStatsSessionsCount(strconv.Itoa(st.Sessions))
	}
	sweetStatsHeading(c, tk, locales.SettingsSweetStats(), meta)

	settingsCard(c, tk, func() {
		if st.Err != "" {
			sweetStatsNote(c, tk, locales.SettingsSweetStatsReadFailed(st.Err), true)
			cardDivider(c, tk)
		}
		if st.Sessions == 0 {
			sweetStatsNote(c, tk, locales.SettingsSweetStatsNoSessions(), false)
		} else {
			ui.Row(c).FillWidth().Padding(14, 16, 10, 16).Gap(14).Children(func() {
				attentionColor := tk.Foreground
				if st.AttentionFailures > 0 {
					attentionColor = tk.Danger
				}
				trialColor := tk.Foreground
				if st.TrialFailures > 0 {
					trialColor = tk.Waiting
				}
				taskColor := tk.Foreground
				if st.TaskFailures > 0 {
					taskColor = tk.Danger
				}
				sweetMetric(c, tk, locales.SettingsSweetStatsCalls(), strconv.Itoa(st.Calls),
					locales.SettingsSweetStatsOpsMeta(formatSweetDuration(st.OpTimeMs)), tk.Foreground)
				sweetMetric(c, tk, locales.SettingsSweetStatsAttention(), strconv.Itoa(st.AttentionFailures),
					locales.SettingsSweetStatsShareOfOps(formatSweetRate(st.AttentionFailures, st.Calls)), attentionColor)
				sweetMetric(c, tk, locales.SettingsSweetStatsTrial(), strconv.Itoa(st.TrialFailures),
					locales.SettingsSweetStatsShareOfOps(formatSweetRate(st.TrialFailures, st.Calls)), trialColor)
				sweetMetric(c, tk, locales.SettingsSweetStatsTasks(), strconv.Itoa(st.Tasks),
					locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(st.TaskFailures)), taskColor)
				avgTask := int64(0)
				if st.Tasks > 0 {
					avgTask = st.TaskTimeMs / int64(st.Tasks)
				}
				sweetMetric(c, tk, locales.SettingsSweetStatsTaskTime(), formatSweetDuration(st.TaskTimeMs),
					locales.SettingsSweetStatsTaskAvg(formatSweetDuration(avgTask)), tk.Foreground)
			})
			if st.Requests > 0 || st.InputTokens+st.OutputTokens > 0 || st.CostUSD > 0 {
				ui.Row(c).FillWidth().Padding(0, 16, 12, 16).Gap(14).Children(func() {
					sweetMetric(c, tk, locales.SettingsSweetStatsRequests(), strconv.Itoa(st.Requests), "", tk.Foreground)
					sweetMetric(c, tk, locales.SettingsSweetStatsTokens(), formatSweetTokenCount(st.InputTokens+st.OutputTokens),
						locales.SettingsSweetStatsTokensMeta(strconv.Itoa(st.InputTokens), strconv.Itoa(st.OutputTokens)), tk.Foreground)
					sweetMetric(c, tk, locales.SettingsSweetStatsCost(), "$"+strconv.FormatFloat(st.CostUSD, 'f', 4, 64), "", tk.Foreground)
				})
			}
			if st.Calls > 0 {
				sweetStatsComposition(c, tk, st)
			}
		}
		cardDivider(c, tk)
		sweetStatsLogsRow(c, tk, w, st)
		if w.sweetStatsError != "" {
			cardDivider(c, tk)
			sweetStatsNote(c, tk, w.sweetStatsError, true)
		} else if w.sweetStatsNotice != "" {
			cardDivider(c, tk)
			sweetStatsNote(c, tk, w.sweetStatsNotice, false)
		}
	})

	if len(st.Versions) > 0 {
		shown := st.Versions
		if len(shown) > 6 {
			shown = shown[:6]
		}
		sweetStatsHeading(c, tk, locales.SettingsSweetStatsVersions(), "")
		settingsCard(c, tk, func() {
			for i, v := range shown {
				if i > 0 {
					cardDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(11, 16, 11, 16).Gap(10).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Sweet "+v.Version).FontSize(13).FontWeight(500).TextColor(tk.Foreground).SingleLine()
							ui.Spacer(c)
							ui.Text(c, locales.SettingsSweetStatsSessionsCount(strconv.Itoa(v.Sessions))).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
						})
						tokens := formatSweetTokenCount(v.InputTokens + v.OutputTokens)
						cost := "$" + strconv.FormatFloat(v.CostUSD, 'f', 4, 64)
						ui.Text(c, locales.SettingsSweetStatsVersionMeta(strconv.Itoa(v.Calls), strconv.Itoa(v.Tasks), formatSweetDuration(v.TaskTimeMs), tokens, cost)).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
					})
				})
			}
		})
	}

	if len(st.Slowest) > 0 {
		shown := sweetTopOps(st.Slowest, sweetSlowLimit)
		meta := ""
		if len(st.Slowest) > len(shown) {
			meta = locales.SettingsSweetStatsTopOf(strconv.Itoa(len(shown)), strconv.Itoa(len(st.Slowest)))
		}
		sweetStatsHeading(c, tk, locales.SettingsSweetStatsSlowest(), meta)
		settingsCard(c, tk, func() {
			maxMs := st.Slowest[0].MaxMs
			for i, op := range shown {
				if i > 0 {
					cardDivider(c, tk)
				}
				sweetOpBarRow(c, tk, op, maxMs, i == 0, sweetOpRowSlow)
			}
		})
	}
	if st.Sessions > 0 {
		shown := sweetTopOps(st.AttentionOps, sweetFailureLimit)
		meta := ""
		if len(st.AttentionOps) > len(shown) {
			meta = locales.SettingsSweetStatsTopOf(strconv.Itoa(len(shown)), strconv.Itoa(len(st.AttentionOps)))
		}
		sweetStatsHeading(c, tk, locales.SettingsSweetStatsFailures(), meta)
		settingsCard(c, tk, func() {
			if len(shown) == 0 {
				sweetStatsNote(c, tk, locales.SettingsSweetStatsNoFailures(), false)
				return
			}
			for i, op := range shown {
				if i > 0 {
					cardDivider(c, tk)
				}
				sweetOpBarRow(c, tk, op, 0, i == 0, sweetOpFailureAttention)
			}
		})
	}
	if len(st.TrialOps) > 0 {
		shown := sweetTopOps(st.TrialOps, sweetFailureLimit)
		meta := ""
		if len(st.TrialOps) > len(shown) {
			meta = locales.SettingsSweetStatsTopOf(strconv.Itoa(len(shown)), strconv.Itoa(len(st.TrialOps)))
		}
		sweetStatsHeading(c, tk, locales.SettingsSweetStatsTrialOps(), meta)
		settingsCard(c, tk, func() {
			sweetStatsNote(c, tk, locales.SettingsSweetStatsTrialNote(), false)
			for _, op := range shown {
				cardDivider(c, tk)
				sweetOpBarRow(c, tk, op, 0, false, sweetOpFailureTrial)
			}
		})
	}
	if len(st.TaskList) > 0 {
		shown := sweetTopTasks(st.TaskList, sweetTaskLimit)
		meta := ""
		if len(st.TaskList) > len(shown) {
			meta = locales.SettingsSweetStatsTopOf(strconv.Itoa(len(shown)), strconv.Itoa(len(st.TaskList)))
		}
		sweetStatsHeading(c, tk, locales.SettingsSweetStatsLongestTasks(), meta)
		settingsCard(c, tk, func() {
			maxMs := st.TaskList[0].DurationMs
			for i, task := range shown {
				if i > 0 {
					cardDivider(c, tk)
				}
				sweetTaskBarRow(c, tk, st.TraceDir, task, maxMs, i == 0)
			}
		})
	}
}

func sweetMetric(c *ui.Context, tk tokens, label, value, sub string, valueColor ui.Color) {
	ui.Column(c).Grow(1).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(tk.MutedForeground).SingleLine()
		ui.Text(c, value).FontSize(21).FontWeight(600).TextColor(valueColor).SingleLine()
		if sub != "" {
			ui.Text(c, sub).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		}
	})
}

func sweetStatsComposition(c *ui.Context, tk tokens, st sweetStats) {
	calls := st.Calls
	if calls <= 0 {
		return
	}
	ok := calls - st.AttentionFailures - st.TrialFailures - st.OpInterruptions
	if ok < 0 {
		ok = 0
	}
	ui.Row(c).FillWidth().Padding(0, 16, 12, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 {
				return
			}
			p.Fill(r, tk.Foreground.Alpha(0.06), 3)
			x := r.X
			draw := func(count int, color ui.Color) {
				if count <= 0 || x >= r.X+r.W {
					return
				}
				w := r.W * float32(count) / float32(calls)
				if w < 1 {
					w = 1
				}
				if x+w > r.X+r.W {
					w = r.X + r.W - x
				}
				p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, color, 3)
				x += w
			}
			draw(ok, tk.Working)
			draw(st.TrialFailures, tk.Waiting)
			draw(st.AttentionFailures, tk.Danger)
		})
		ui.Text(c, locales.SettingsSweetStatsHealthSummary(strconv.Itoa(ok), strconv.Itoa(st.TrialFailures), strconv.Itoa(st.AttentionFailures), strconv.Itoa(st.OpInterruptions))).
			FontSize(11).TextColor(tk.MutedForeground).SingleLine()
	})
}

func sweetStatsLogsRow(c *ui.Context, tk tokens, w *workspace, st sweetStats) {
	ui.Row(c).FillWidth().Padding(9, 16, 9, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, locales.SettingsSweetStatsTraceLogs()).FontSize(12).FontWeight(500).TextColor(tk.Foreground).SingleLine()
			path := "—"
			if st.TraceDir != "" {
				path = abbreviate(st.TraceDir)
			}
			ui.Text(c, path).FontSize(11).TextColor(tk.MutedForeground).SingleLine().Selectable()
		})
		ui.Row(c).Shrink(0).Gap(6).Children(func() {
			outlineButton(c, tk, locales.SettingsSweetStatsRefresh(), func() {
				w.sweetStatsNotice = ""
				w.sweetStatsError = ""
				w.refreshSweetStats()
				w.invalidateSettings()
			})
			if st.TraceDir != "" {
				dir := st.TraceDir
				outlineButton(c, tk, locales.SettingsSweetStatsOpenLogs(), func() { openPath(dir) })
				outlineButton(c, tk, locales.SettingsSweetStatsClearLogs(), func() { w.confirmClearSweetLogs(dir) })
			}
		})
	})
}

type sweetOpRowMode int

const (
	sweetOpRowSlow sweetOpRowMode = iota
	sweetOpFailureAttention
	sweetOpFailureTrial
)

func sweetFailureKindLabel(kind string) string {
	switch kind {
	case "script_error":
		return locales.SettingsSweetStatsKindScriptError()
	case "validation":
		return locales.SettingsSweetStatsKindValidation()
	case "verification_failed":
		return locales.SettingsSweetStatsKindVerification()
	case "environment":
		return locales.SettingsSweetStatsKindEnvironment()
	case "provider_error":
		return locales.SettingsSweetStatsKindProvider()
	case "timeout":
		return locales.SettingsSweetStatsKindTimeout()
	case "tool_error":
		return locales.SettingsSweetStatsKindTool()
	case "unknown":
		return locales.SettingsSweetStatsKindUnknown()
	default:
		return kind
	}
}

func sweetFailureKindSummary(op sweetOpAggregate, attention bool) string {
	attentionKinds, trialKinds := sweetFailureKindBreakdown(op)
	kinds := trialKinds
	if attention {
		kinds = attentionKinds
	}
	type pair struct {
		kind  string
		count int
	}
	pairs := make([]pair, 0, len(kinds))
	for kind, count := range kinds {
		if count > 0 {
			pairs = append(pairs, pair{kind: kind, count: count})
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

func sweetOpBarRow(c *ui.Context, tk tokens, op sweetOpAggregate, maxMs int64, highlight bool, mode sweetOpRowMode) {
	avg := int64(0)
	if op.Count > 0 {
		avg = op.TotalMs / int64(op.Count)
	}
	failureMode := mode != sweetOpRowSlow
	failureCount := op.AttentionFailures
	if mode == sweetOpFailureTrial {
		failureCount = op.TrialFailures
	}
	ratio := 0.0
	if failureMode {
		if op.Count > 0 {
			ratio = float64(failureCount) / float64(op.Count)
		}
	} else if maxMs > 0 {
		ratio = float64(op.MaxMs) / float64(maxMs)
	}
	ui.Row(c).FillWidth().Padding(11, 16, 11, 16).Gap(10).Children(func() {
		ui.Column(c).Grow(1).Gap(5).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, clipSweetText(op.Name, 30)).FontSize(13).FontWeight(500).TextColor(tk.Foreground).SingleLine()
				ui.Text(c, op.Kind).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				ui.Spacer(c)
				if failureMode {
					color := tk.Danger
					if mode == sweetOpFailureTrial {
						color = tk.Waiting
					}
					ui.Text(c, formatSweetRate(failureCount, op.Count)).FontSize(13).FontWeight(600).TextColor(color).SingleLine()
				} else {
					ui.Text(c, locales.SettingsSweetStatsOpMax(formatSweetDuration(op.MaxMs))).FontSize(13).FontWeight(600).TextColor(tk.Foreground).SingleLine()
				}
			})
			ui.Box(c).FillWidth().Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 {
					return
				}
				p.Fill(r, tk.Foreground.Alpha(0.06), 3)
				if ratio <= 0 {
					return
				}
				width := r.W * float32(ratio)
				if width < 3 {
					width = 3
				}
				if width > r.W {
					width = r.W
				}
				color := tk.MutedForeground.Alpha(0.55)
				if failureMode {
					color = tk.Danger
					if mode == sweetOpFailureTrial {
						color = tk.Waiting
					}
				} else if highlight {
					color = tk.SystemAccent
				}
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: width, H: r.H}, color, 3)
			})
			if failureMode {
				detail := sweetFailureKindSummary(op, mode == sweetOpFailureAttention)
				specific := ""
				if len(op.FailureSamples) > 0 {
					sample := op.FailureSamples[len(op.FailureSamples)-1]
					specific = strings.TrimSpace(sample.Error)
					if specific == "" {
						specific = sample.FailureKind
					}
				} else if mode == sweetOpFailureAttention && op.LastError != "" {
					specific = op.LastError
				}
				if specific != "" {
					suffix := clipSweetText(specific, 72)
					if detail != "" && detail != suffix {
						detail += " · " + suffix
					} else if detail == "" {
						detail = suffix
					}
				}
				if detail != "" {
					ui.Text(c, clipSweetText(detail, 110)).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				}
			}
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if failureMode {
					meta := locales.SettingsSweetStatsFailuresMeta(strconv.Itoa(op.AttentionFailures), strconv.Itoa(op.Count))
					if mode == sweetOpFailureTrial {
						meta = locales.SettingsSweetStatsTrialRowMeta(strconv.Itoa(op.TrialFailures), strconv.Itoa(op.Count))
					}
					ui.Text(c, meta).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
					ui.Spacer(c)
					ui.Text(c, locales.SettingsSweetStatsAvg(formatSweetDuration(avg))).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				} else {
					ui.Text(c, locales.SettingsSweetStatsOpMeta(strconv.Itoa(op.Count), formatSweetDuration(avg))).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
					ui.Spacer(c)
					if op.AttentionFailures > 0 {
						ui.Text(c, locales.SettingsSweetStatsOpAttention(strconv.Itoa(op.AttentionFailures), formatSweetRate(op.AttentionFailures, op.Count))).FontSize(11).TextColor(tk.Danger).SingleLine()
					}
					if op.TrialFailures > 0 {
						ui.Text(c, locales.SettingsSweetStatsOpTrial(strconv.Itoa(op.TrialFailures), formatSweetRate(op.TrialFailures, op.Count))).FontSize(11).TextColor(tk.Waiting).SingleLine()
					}
				}
			})
		})
	})
}

func sweetTaskBarRow(c *ui.Context, tk tokens, traceDir string, task sweetTaskEntry, maxMs int64, highlight bool) {
	prompt := strings.TrimSpace(task.Prompt)
	if prompt == "" {
		prompt = locales.SettingsSweetStatsNoPrompt()
	}
	ratio := 0.0
	if maxMs > 0 {
		ratio = float64(task.DurationMs) / float64(maxMs)
	}
	clickable := traceDir != "" && task.TraceFile != ""
	row := ui.Row(c).FillWidth().Padding(11, 16, 11, 16).Gap(10)
	if clickable {
		path := filepath.Join(traceDir, task.TraceFile)
		row = row.Cursor(ui.CursorPointer).OnClick(func() { openPath(path) })
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Gap(5).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				glyph, glyphColor := "✓", tk.Working
				if !task.Success {
					glyph, glyphColor = "✕", tk.Danger
				}
				ui.Text(c, glyph).FontSize(12).FontWeight(600).TextColor(glyphColor).SingleLine()
				ui.Text(c, clipSweetText(prompt, 36)).FontSize(13).FontWeight(500).TextColor(tk.Foreground).SingleLine()
				ui.Spacer(c)
				ui.Text(c, formatSweetDuration(task.DurationMs)).FontSize(13).FontWeight(600).TextColor(tk.Foreground).SingleLine()
			})
			ui.Box(c).FillWidth().Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 {
					return
				}
				p.Fill(r, tk.Foreground.Alpha(0.06), 3)
				if ratio <= 0 {
					return
				}
				width := r.W * float32(ratio)
				if width < 3 {
					width = 3
				}
				if width > r.W {
					width = r.W
				}
				color := tk.MutedForeground.Alpha(0.55)
				if highlight {
					color = tk.SystemAccent
				}
				if !task.Success {
					color = tk.Danger
				}
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: width, H: r.H}, color, 3)
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				status, color := locales.SettingsSweetStatsTaskOk(), tk.MutedForeground
				if !task.Success {
					status, color = locales.SettingsSweetStatsTaskFailed(), tk.Danger
				}
				when := "—"
				if !task.StartedAt.IsZero() {
					when = task.StartedAt.Local().Format("01-02 15:04")
				}
				ui.Text(c, locales.SettingsSweetStatsTaskMeta(status, when)).FontSize(11).TextColor(color).SingleLine()
				ui.Spacer(c)
				if clickable {
					ui.Text(c, locales.SettingsSweetStatsOpenTrace()).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				}
			})
		})
	})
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

func sweetStatsNote(c *ui.Context, tk tokens, msg string, warn bool) {
	color := tk.MutedForeground
	if warn {
		color = tk.Waiting
	}
	ui.Row(c).Padding(10, 16, 10, 16).Children(func() {
		ui.Text(c, msg).FontSize(11).TextColor(color).Selectable()
	})
}

func formatSweetTokenCount(n int) string {
	if n >= 1_000_000 {
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	}
	if n >= 1_000 {
		return strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "K"
	}
	return strconv.Itoa(n)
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
