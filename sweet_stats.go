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
	Runtime         string                    `json:"runtime,omitempty"`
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

// sweetTaskInterrupted reports whether a task stopped because the user
// aborted it or its trace closed before it settled. Those tasks are shown as
// unfinished rather than failed and are never counted as succeeded.
func sweetTaskInterrupted(success bool, failureKind, errMsg string) bool {
	if success {
		return false
	}
	return failureKind == "user_aborted" || failureKind == "unsettled" || isInterruptionError(errMsg)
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
	case "script_error", "script_build_error", "validation", "verification_failed", "environment":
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
	case strings.Contains(lower, "script failed to build") || strings.Contains(lower, "script failed before running"):
		return "script_build_error"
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
	FailureKind     string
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
	// FailureKinds splits this version's failures by reason, so a release that
	// traded script errors for build errors shows the change instead of one
	// unchanged failure count.
	FailureKinds map[string]int
	Tasks        int
	TaskTimeMs   int64
	Requests     int
	InputTokens  int
	OutputTokens int
	CostUSD      float64
}

// The one runtime shown in the Sweet activity view: sweet-go.
const sweetRuntimeSweetGo = "sweet-go"

// sweetRuntimeStats is the runtime's share of the recorded sessions.
type sweetRuntimeStats struct {
	Runtime  string
	Sessions int
}

func sweetRuntimeSessions(st sweetStats) (sweetGo int) {
	for _, r := range st.Runtimes {
		if r.Runtime == sweetRuntimeSweetGo {
			sweetGo = r.Sessions
		}
	}
	return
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
	Runtimes          []sweetRuntimeStats
	OpTimeMs          int64
	Tasks             int
	TaskFailures      int
	TaskUnfinished    int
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
	runtimes := map[string]*sweetRuntimeStats{}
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

			// Summaries name the runtime that produced them; older ones wrote
			// none, and those sessions all ran under the sweet-go binary.
			runtimeName := strings.TrimSpace(session.Runtime)
			if runtimeName == "" {
				runtimeName = sweetRuntimeSweetGo
			}
			rs := runtimes[runtimeName]
			if rs == nil {
				rs = &sweetRuntimeStats{Runtime: runtimeName}
				runtimes[runtimeName] = rs
			}
			rs.Sessions++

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
				mergeCountMaps(&vs.FailureKinds, op.FailureKinds)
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
			// Aborted and unsettled tasks are unfinished, never failures or
			// successes. Count them once from the task entries; old summaries
			// had also folded them into task_failures.
			taskUnfinished := 0
			for _, t := range session.Tasks {
				if sweetTaskInterrupted(t.Success, t.FailureKind, t.Error) {
					taskUnfinished++
				}
			}
			if taskFailures > 0 && len(session.Tasks) > 0 {
				interruptedTasks := taskUnfinished
				if interruptedTasks > taskFailures {
					interruptedTasks = taskFailures
				}
				taskFailures -= interruptedTasks
			}
			st.Tasks += taskCalls
			st.TaskUnfinished += taskUnfinished
			if len(session.Tasks) > 0 {
				// session.Interruptions sums the request, turn and task layers;
				// the task entries already record each interruption once.
				st.Interruptions += taskUnfinished
			} else {
				st.Interruptions += session.Interruptions
			}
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
					TraceFile: session.TraceFile, Error: t.Error, FailureKind: t.FailureKind,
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
	// Versions order as semantic versions do. Plain string comparison would
	// list 0.0.10 before 0.0.9, which reads as a mis-sorted release list.
	sort.Slice(st.Versions, func(i, j int) bool {
		return compareVersions(st.Versions[i].Version, st.Versions[j].Version) > 0
	})
	for _, r := range runtimes {
		st.Runtimes = append(st.Runtimes, *r)
	}
	sort.Slice(st.Runtimes, func(i, j int) bool {
		if st.Runtimes[i].Sessions != st.Runtimes[j].Sessions {
			return st.Runtimes[i].Sessions > st.Runtimes[j].Sessions
		}
		return st.Runtimes[i].Runtime < st.Runtimes[j].Runtime
	})

	all := make([]sweetOpAggregate, 0, len(ops))
	for _, op := range ops {
		op.AttentionFailures, op.TrialFailures = sweetFailureBuckets(*op)
		all = append(all, *op)
		st.Calls += op.Count
		// A turn spans its requests and tool calls. Its time, failures and
		// interruptions mirror those children, so totals count the leaf
		// (non-turn) operations only to avoid counting one event twice.
		if op.Kind == "turn" {
			continue
		}
		st.Failures += op.Failures
		st.AttentionFailures += op.AttentionFailures
		st.TrialFailures += op.TrialFailures
		st.OpInterruptions += op.Interruptions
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
	for i := range all {
		if len(all[i].FailureSamples) > 5 {
			all[i].FailureSamples = all[i].FailureSamples[len(all[i].FailureSamples)-5:]
		}
	}
	st.Slowest = all
	for _, op := range all {
		if op.Kind != "turn" && op.Failures > 0 {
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
		if op.Kind == "turn" {
			continue
		}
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
	sweetChartDays      = 14
	sweetAttentionLimit = 2
	// sweetVersionLimit caps the version rows; older releases stay in the log
	// but lose the comparison they are only read for.
	sweetVersionLimit = 6
	// sweetVersionKindLimit keeps each version row to its largest reasons, so
	// one long tail cannot push the failure rate off the row.
	sweetVersionKindLimit = 2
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

// sweetDayCount is one calendar day in the activity chart.
type sweetDayCount struct {
	Date       time.Time
	Total      int
	OK         int
	Failed     int
	Unfinished int
	Label      string
	Today      bool
}

// sweetTaskDays buckets dated tasks into sweetChartDays calendar days. The
// window ends today when there is recent activity; when the newest task is
// older, it ends at that task so the chart never looks empty.
func sweetTaskDays(st sweetStats, now time.Time) []sweetDayCount {
	loc := now.Location()
	var latest time.Time
	for _, task := range st.TaskList {
		if task.StartedAt.IsZero() {
			continue
		}
		t := task.StartedAt.In(loc)
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		if d.After(latest) {
			latest = d
		}
	}
	if latest.IsZero() {
		return nil
	}
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	end := today
	start := end.AddDate(0, 0, -(sweetChartDays - 1))
	if latest.Before(start) {
		end = latest
		start = end.AddDate(0, 0, -(sweetChartDays - 1))
	}
	todayEnd := end.Equal(today)
	days := make([]sweetDayCount, sweetChartDays)
	index := make(map[time.Time]int, sweetChartDays)
	for i := range days {
		d := start.AddDate(0, 0, i)
		days[i] = sweetDayCount{Date: d, Label: fmt.Sprintf("%02d-%02d", int(d.Month()), d.Day())}
		index[d] = i
	}
	for _, task := range st.TaskList {
		if task.StartedAt.IsZero() {
			continue
		}
		t := task.StartedAt.In(loc)
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		i, ok := index[d]
		if !ok {
			continue
		}
		days[i].Total++
		switch {
		case task.Success:
			days[i].OK++
		case sweetTaskInterrupted(false, task.FailureKind, task.Error):
			days[i].Unfinished++
		default:
			days[i].Failed++
		}
	}
	if todayEnd && len(days) > 0 {
		days[len(days)-1].Today = true
	}
	return days
}

// sweetStatsSection draws Settings › Agent's summary of Sweet's history:
// three headline numbers, a daily task chart, anything that needs attention
// and the trace log controls.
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
			ui.Row(c).FillWidth().Padding(12, 18, 12, 18).AlignItems(ui.Center).
				Tooltip(locales.SettingsSweetStatsNoSessions()).Children(func() {
				ui.Text(c, locales.SettingsSweetStatsEmptyShort()).FontSize(12).TextColor(tk.MutedForeground).SingleLine()
			})
		} else {
			okTasks := st.Tasks - st.TaskFailures - st.TaskUnfinished
			if okTasks < 0 {
				okTasks = 0
			}
			avgTask := int64(0)
			if st.Tasks > 0 {
				avgTask = st.TaskTimeMs / int64(st.Tasks)
			}
			showCost := st.Requests > 0 || st.InputTokens+st.OutputTokens > 0 || st.CostUSD > 0
			taskHint := locales.SettingsSweetStatsTasksMeta(strconv.Itoa(okTasks), strconv.Itoa(st.TaskFailures))
			if st.TaskUnfinished > 0 {
				taskHint += " · " + locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(st.TaskUnfinished))
			}
			ui.Row(c).FillWidth().Padding(14, 18, 14, 18).Gap(18).AlignItems(ui.Center).Children(func() {
				sweetMetric(c, tk, locales.SettingsSweetStatsTasks(), strconv.Itoa(st.Tasks), taskHint)
				sweetMetricDivider(c, tk)
				timeHint := ""
				if st.Tasks > 0 {
					timeHint = locales.SettingsSweetStatsTaskAvg(formatSweetDuration(avgTask))
				}
				sweetMetric(c, tk, locales.SettingsSweetStatsTaskTime(), formatSweetDuration(st.TaskTimeMs), timeHint)
				if showCost {
					sweetMetricDivider(c, tk)
					tokens := formatSweetTokenCount(st.InputTokens + st.OutputTokens)
					sweetMetric(c, tk, locales.SettingsSweetStatsCost(), formatSweetCost(st.CostUSD),
						locales.SettingsSweetStatsCostMeta(strconv.Itoa(st.Requests), tokens))
				}
			})
			sweetGoSessions := sweetRuntimeSessions(st)
			ui.Row(c).FillWidth().Padding(0, 18, 10, 18).Gap(8).AlignItems(ui.Center).
				Tooltip(locales.SettingsSweetStatsTypesHint()).Children(func() {
				ui.Text(c, locales.SettingsSweetStatsTypes()).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				ui.Spacer(c)
				ui.Text(c, locales.SettingsSweetStatsTypesValue(strconv.Itoa(sweetGoSessions))).
					FontSize(11).TextColor(tk.MutedForeground).FontFeatures("tnum").SingleLine()
			})

			if st.TaskUnfinished > 0 {
				ui.Row(c).FillWidth().Padding(0, 18, 4, 18).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(tk.Waiting)
					ui.Text(c, locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(st.TaskUnfinished))).
						FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				})
			}
			sweetStatsChart(c, tk, sweetTaskDays(st, time.Now()))
			sweetStatsVersions(c, tk, st)
			sweetStatsAttention(c, tk, st)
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
}

func sweetMetric(c *ui.Context, tk tokens, label, value, hint string) {
	col := ui.Column(c).Grow(1).Gap(4)
	if hint != "" {
		col = col.Tooltip(hint)
	}
	col.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(tk.MutedForeground).SingleLine()
		ui.Text(c, value).FontSize(25).FontWeight(600).TextColor(tk.Foreground).SingleLine().
			FontFeatures("tnum").ContentTransition(ui.ContentTransition{Numeric: true})
	})
}

func sweetMetricDivider(c *ui.Context, tk tokens) {
	ui.Box(c).Width(1).Height(42).Shrink(0).Background(tk.Foreground.Alpha(0.08))
}

// sweetStatsChart is a small capsule chart of the last two weeks: one
// rounded track per day, accent fill for succeeded tasks and the danger
// tone for failed ones.
func sweetStatsChart(c *ui.Context, tk tokens, days []sweetDayCount) {
	if len(days) == 0 {
		return
	}
	maxTotal := 0
	for _, d := range days {
		if d.Total > maxTotal {
			maxTotal = d.Total
		}
	}
	if maxTotal == 0 {
		return
	}
	const plotH float32 = 88
	const maxFill float32 = 82
	okColor := tk.SystemAccent
	failedColor := tk.Danger
	unfinishedColor := tk.Waiting
	hasUnfinished := false
	for _, d := range days {
		if d.Unfinished > 0 {
			hasUnfinished = true
			break
		}
	}
	legend := func(color ui.Color, label string) {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(8).Height(8).Radius(4).Background(color)
			ui.Text(c, label).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		})
	}
	ui.Column(c).FillWidth().Padding(0, 18, 14, 18).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.SettingsSweetStatsChartTitle()).FontSize(12).FontWeight(500).TextColor(tk.Foreground).SingleLine()
			ui.Spacer(c)
			legend(okColor, locales.SettingsSweetStatsLegendSucceeded())
			ui.Row(c).Width(8)
			legend(failedColor, locales.SettingsSweetStatsLegendFailed())
			if hasUnfinished {
				ui.Row(c).Width(8)
				legend(unfinishedColor, locales.SettingsSweetStatsLegendUnfinished())
			}
		})
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.End).Children(func() {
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
							ui.Text(c, strconv.Itoa(day.Total)).FontSize(10).FontWeight(500).TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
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

// sweetStatsAttention lists the few operations that failed for a reason
// worth a look; tool retries are normal feedback and are not shown here.
// sweetStatsVersions lists each Sweet release with its own call and failure
// counts. A harness change shows up here as a failure-rate or failure-kind
// shift between two versions, which is the comparison a single overall number
// cannot make.
func sweetStatsVersions(c *ui.Context, tk tokens, st sweetStats) {
	if len(st.Versions) == 0 {
		return
	}
	shown := st.Versions
	if len(shown) > sweetVersionLimit {
		shown = shown[:sweetVersionLimit]
	}
	ui.Column(c).FillWidth().Padding(0, 18, 14, 18).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, 0, 6, 0).Children(func() {
			ui.Text(c, locales.SettingsSweetStatsByVersion()).FontSize(12).FontWeight(600).
				TextColor(tk.Foreground).SingleLine()
			ui.Spacer(c)
			ui.Text(c, locales.SettingsSweetStatsByVersionHint()).FontSize(11).
				TextColor(tk.MutedForeground).SingleLine()
		})
		for i, v := range shown {
			v := v
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.07))
			}
			detail := sweetKindSummaryText(v.FailureKinds, sweetVersionKindLimit)
			row := ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).
				Tooltip(locales.SettingsSweetStatsVersionValue(strconv.Itoa(v.Sessions),
					strconv.Itoa(v.Calls), strconv.Itoa(v.Failures), formatSweetRate(v.Failures, v.Calls)))
			row.Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, v.Version).FontSize(13).FontWeight(500).
						TextColor(tk.Foreground).SingleLine()
					if detail != "" {
						ui.Text(c, detail).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
					}
				})
				ui.Text(c, formatSweetRate(v.Failures, v.Calls)).FontSize(12).FontWeight(600).
					TextColor(tk.MutedForeground).SingleLine().FontFeatures("tnum")
			})
		}
	})
}

func sweetStatsAttention(c *ui.Context, tk tokens, st sweetStats) {
	if len(st.AttentionOps) == 0 {
		ui.Row(c).FillWidth().Padding(0, 18, 14, 18).Gap(7).AlignItems(ui.Center).
			Tooltip(locales.SettingsSweetStatsNoFailures()).Children(func() {
			ui.Row(c).Width(16).Height(16).Radius(8).Center().Background(tk.Working.Alpha(0.14)).Children(func() {
				ui.Text(c, "✓").FontSize(9).FontWeight(600).TextColor(tk.Working).SingleLine()
			})
			ui.Text(c, locales.SettingsSweetStatsHealthy()).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		})
		return
	}
	shown := st.AttentionOps
	if len(shown) > sweetAttentionLimit {
		shown = shown[:sweetAttentionLimit]
	}
	ui.Column(c).FillWidth().Padding(0, 18, 14, 18).Children(func() {
		ui.Column(c).FillWidth().Padding(10, 12, 10, 12).Radius(8).Background(tk.Danger.Alpha(0.08)).Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.SettingsSweetStatsAttention()).FontSize(12).FontWeight(600).TextColor(tk.Danger).SingleLine()
				ui.Spacer(c)
				if extra := len(st.AttentionOps) - len(shown); extra > 0 {
					ui.Text(c, locales.SettingsSweetStatsMoreAttention(strconv.Itoa(extra))).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
				}
			})
			for i, op := range shown {
				op := op
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.07))
				}
				row := ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Tooltip(op.Kind + " · " +
					locales.SettingsSweetStatsFailuresMeta(strconv.Itoa(op.AttentionFailures), strconv.Itoa(op.Count)))
				row.Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, clipSweetText(op.Name, 30)).FontSize(13).FontWeight(500).TextColor(tk.Foreground).SingleLine()
						detail := sweetFailureKindSummary(op, true)
						if detail == "" && op.LastError != "" {
							detail = clipSweetText(op.LastError, 80)
						}
						if detail != "" {
							ui.Text(c, detail).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
						}
					})
					ui.Text(c, formatSweetRate(op.AttentionFailures, op.Count)).
						FontSize(12).FontWeight(600).TextColor(tk.Danger).SingleLine().FontFeatures("tnum")
				})
			}
		})
	})
}

func sweetStatsLogsRow(c *ui.Context, tk tokens, w *workspace, st sweetStats) {
	ui.Row(c).FillWidth().Padding(9, 16, 9, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, locales.SettingsSweetStatsLogs()).FontSize(12).FontWeight(500).TextColor(tk.Foreground).SingleLine()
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
				outlineButtonHint(c, tk, locales.SettingsSweetStatsOpen(), locales.SettingsSweetStatsOpenLogs(), func() { openPath(dir) })
				outlineButtonHint(c, tk, locales.SettingsSweetStatsClear(), locales.SettingsSweetStatsClearLogs(), func() { w.confirmClearSweetLogs(dir) })
			}
		})
	})
}

func sweetFailureKindLabel(kind string) string {
	switch kind {
	case "script_error":
		return locales.SettingsSweetStatsKindScriptError()
	case "script_build_error":
		return locales.SettingsSweetStatsKindScriptBuild()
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


// sweetKindSummaryText names the largest failure kinds in a map. It backs the
// per-version rows, where the question is which reason a release traded for
// another rather than which single operation was worst.
func sweetKindSummaryText(kinds map[string]int, limit int) string {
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
	if limit > 0 && len(pairs) > limit {
		pairs = pairs[:limit]
	}
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, locales.SettingsSweetStatsKindCount(sweetFailureKindLabel(p.kind), strconv.Itoa(p.count)))
	}
	return strings.Join(parts, " · ")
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

// formatSweetCost keeps small amounts readable without trailing zeros.
func formatSweetCost(usd float64) string {
	if usd <= 0 {
		return "$0"
	}
	switch {
	case usd >= 100:
		return fmt.Sprintf("$%.0f", usd)
	case usd >= 1:
		return fmt.Sprintf("$%.2f", usd)
	default:
		return fmt.Sprintf("$%.4f", usd)
	}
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
