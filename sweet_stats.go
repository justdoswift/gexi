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

	"github.com/justdoswift/gexi/locales"
)

// Sweet writes one summary line per session (and periodic snapshots while a
// session is open) to summary.jsonl under its log directory. Each line already
// aggregates that session's operations — model requests, tool calls, turns and
// tasks — with counts, failures, failure kinds and timings, so the statistics
// window can fold the whole history without re-reading raw traces. The
// Statistics window is the only consumer; the settings page no longer shows it.

// sweetOpSummary is one operation group in a session summary.
type sweetOpSummary struct {
	Kind           string               `json:"kind"`
	Name           string               `json:"name"`
	Count          int                  `json:"count"`
	Failures       int                  `json:"failures"`
	Interruptions  int                  `json:"interruptions,omitempty"`
	Setup          int                  `json:"setup,omitempty"`
	Recovered      int                  `json:"recovered,omitempty"`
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
	Recovered         int
	TotalMs           int64
	MaxMs             int64
	LastError         string
	FailureKinds      map[string]int
	RootTools         map[string]int
	FailureSamples    []sweetFailureSample
}

func (op sweetOpAggregate) AvgMs() int64 {
	if op.Count <= 0 {
		return 0
	}
	return op.TotalMs / int64(op.Count)
}

// sweetModelAggregate is one model's lifetime slice of the statistics. Token
// totals are attributed to a model when a session used only that model; mixed
// sessions still count toward calls and latency here, while the global token
// totals remain exact.
type sweetModelAggregate struct {
	Name            string
	Provider        string
	Requests        int
	Failures        int
	Interruptions   int
	TotalMs         int64
	MaxMs           int64
	InputTokens     int
	OutputTokens    int
	CacheRead       int
	CacheWrite      int
	ReasoningTokens int
	CostUSD         float64
}

func (m sweetModelAggregate) AvgMs() int64 {
	if m.Requests <= 0 {
		return 0
	}
	return m.TotalMs / int64(m.Requests)
}

// sweetCodemodeError is a failed codemode script recorded in codemode.jsonl.
type sweetCodemodeError struct {
	At    string
	Kind  string
	Error string
}

// sweetCodemodeStats folds codemode.jsonl, written by the sweet-go runtime
// beside Sweet's other logs. It splits codemode's wall time into compile, run
// and waiting on the tools the script called, which a single tool duration
// cannot show.
type sweetCodemodeStats struct {
	Records     int
	Failed      int
	BuildMs     int64
	RunMs       int64
	ToolWaitMs  int64
	TotalMs     int64
	MaxMs       int64
	MaxBuildMs  int64
	MaxRunMs    int64
	ToolCalls   int
	ScriptBytes int
	OutputBytes int
	ErrorKinds  map[string]int
	Toolchains  map[string]int
	Errors      []sweetCodemodeError
	Err         string
}

func (c sweetCodemodeStats) AvgBuildMs() int64 {
	if c.Records <= 0 {
		return 0
	}
	return c.BuildMs / int64(c.Records)
}

func (c sweetCodemodeStats) AvgRunMs() int64 {
	if c.Records <= 0 {
		return 0
	}
	return c.RunMs / int64(c.Records)
}

func (c sweetCodemodeStats) AvgToolWaitMs() int64 {
	if c.Records <= 0 {
		return 0
	}
	return c.ToolWaitMs / int64(c.Records)
}

func (c sweetCodemodeStats) AvgTotalMs() int64 {
	if c.Records <= 0 {
		return 0
	}
	return c.TotalMs / int64(c.Records)
}

func (c sweetCodemodeStats) AvgScriptBytes() int {
	if c.Records <= 0 {
		return 0
	}
	return c.ScriptBytes / c.Records
}

func (c sweetCodemodeStats) AvgOutputBytes() int {
	if c.Records <= 0 {
		return 0
	}
	return c.OutputBytes / c.Records
}

func (c sweetCodemodeStats) ToolCallsPerRun() float64 {
	if c.Records <= 0 {
		return 0
	}
	return float64(c.ToolCalls) / float64(c.Records)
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
	case "script_error", "validation", "verification_failed", "environment":
		return true
	}
	return false
}

// classifySweetSummaryFailure mirrors Sweet's failure buckets for summaries
// that counted failures without writing failure_kinds.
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
	FailureKind     string
	InputTokens     int
	OutputTokens    int
	CacheRead       int
	CacheWrite      int
	ReasoningTokens int
	CostUSD         float64
	Requests        int
}

// sweetStats is the statistics window's aggregated view of Sweet's history.
type sweetStats struct {
	Sessions          int
	OpenSessions      int
	Calls             int
	ToolCalls         int
	ToolFailures      int
	ToolTimeMs        int64
	ToolMaxMs         int64
	ModelCalls        int
	ModelFailures     int
	ModelTimeMs       int64
	ModelMaxMs        int64
	Failures          int
	AttentionFailures int
	TrialFailures     int
	Interruptions     int
	OpInterruptions   int
	OpTimeMs          int64
	ElapsedMs         int64
	Tasks             int
	TaskFailures      int
	TaskUnfinished    int
	TaskTimeMs        int64
	TaskMaxMs         int64
	Requests          int
	InputTokens       int
	OutputTokens      int
	CacheRead         int
	CacheWrite        int
	ReasoningTokens   int
	CostUSD           float64
	RequestP95Ms      int64
	RequestP95Max     int64
	Models            []sweetModelAggregate
	Tools             []sweetOpAggregate
	Slowest           []sweetOpAggregate
	FailureOps        []sweetOpAggregate
	AttentionOps      []sweetOpAggregate
	TrialOps          []sweetOpAggregate
	FailureKinds      map[string]int
	CodemodeOp        *sweetOpAggregate
	Codemode          sweetCodemodeStats
	TaskList          []sweetTaskEntry
	TraceDir          string
	Err               string
	LoadedAt          time.Time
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

func sweetOpKindName(key string, op sweetOpSummary) (string, string) {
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
	return kind, name
}

// loadSweetCodemodeStats folds codemode.jsonl from dir. A missing file is an
// empty set of records, not an error.
func loadSweetCodemodeStats(dir string) sweetCodemodeStats {
	st := sweetCodemodeStats{ErrorKinds: map[string]int{}, Toolchains: map[string]int{}}
	if dir == "" {
		return st
	}
	data, err := os.ReadFile(filepath.Join(dir, "codemode.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return st
	}
	if err != nil {
		st.Err = err.Error()
		return st
	}
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var rec struct {
			At          string `json:"at"`
			ScriptBytes int    `json:"script_bytes"`
			Toolchain   string `json:"toolchain"`
			BuildMs     int64  `json:"build_ms"`
			RunMs       int64  `json:"run_ms"`
			ToolCalls   int    `json:"tool_calls"`
			ToolWaitMs  int64  `json:"tool_wait_ms"`
			TotalMs     int64  `json:"total_ms"`
			OutputBytes int    `json:"output_bytes"`
			Failed      bool   `json:"failed"`
			ErrorKind   string `json:"error_kind"`
			Error       string `json:"error"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		st.Records++
		st.BuildMs += rec.BuildMs
		st.RunMs += rec.RunMs
		st.ToolWaitMs += rec.ToolWaitMs
		st.TotalMs += rec.TotalMs
		st.ToolCalls += rec.ToolCalls
		st.ScriptBytes += rec.ScriptBytes
		st.OutputBytes += rec.OutputBytes
		if rec.TotalMs > st.MaxMs {
			st.MaxMs = rec.TotalMs
		}
		if rec.BuildMs > st.MaxBuildMs {
			st.MaxBuildMs = rec.BuildMs
		}
		if rec.RunMs > st.MaxRunMs {
			st.MaxRunMs = rec.RunMs
		}
		if rec.Toolchain != "" {
			st.Toolchains[rec.Toolchain]++
		}
		if rec.Failed {
			st.Failed++
			kind := strings.TrimSpace(rec.ErrorKind)
			if kind == "" {
				kind = "unknown"
			}
			st.ErrorKinds[kind]++
			st.Errors = append(st.Errors, sweetCodemodeError{
				At: rec.At, Kind: kind, Error: truncateSweetText(rec.Error, 240),
			})
			if len(st.Errors) > 5 {
				st.Errors = st.Errors[len(st.Errors)-5:]
			}
		}
	}
	return st
}

func truncateSweetText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// loadSweetStats reads summary.jsonl and codemode.jsonl from the Sweet logs
// directory and folds all sessions into one view. A missing file is an empty
// history, not an error; a malformed line is skipped so one bad write cannot
// hide the rest.
func loadSweetStats() sweetStats {
	st := sweetStats{
		TraceDir:     sweetLogsDir(),
		LoadedAt:     time.Now(),
		FailureKinds: map[string]int{},
	}
	if st.TraceDir == "" {
		return st
	}
	st.Codemode = loadSweetCodemodeStats(st.TraceDir)
	data, err := os.ReadFile(filepath.Join(st.TraceDir, "summary.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return st
	}
	if err != nil {
		st.Err = err.Error()
		return st
	}

	ops := map[string]*sweetOpAggregate{}
	modelTokens := map[string]sweetModelAggregate{}
	seen := map[string]bool{}
	sessionRequests := 0
	var p95Weighted, p95Weight int64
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
			if session.TraceFile != "" {
				if seen[session.TraceFile] {
					continue
				}
				seen[session.TraceFile] = true
			}
			// Closed sessions without tasks would dilute the stats. Keep live
			// snapshots even before their first task settles.
			if !session.Open && session.TaskCalls == 0 && len(session.Tasks) == 0 {
				continue
			}
			st.Sessions++
			if session.Open {
				st.OpenSessions++
			}
			st.ElapsedMs += session.ElapsedMs
			sessionRequests += session.Requests
			if session.Requests > 0 && session.RequestP95Ms > 0 {
				p95Weighted += int64(session.Requests) * session.RequestP95Ms
				p95Weight += int64(session.Requests)
				if session.RequestP95Ms > st.RequestP95Max {
					st.RequestP95Max = session.RequestP95Ms
				}
			}
			st.InputTokens += session.InputTokens
			st.OutputTokens += session.OutputTokens
			st.CacheRead += session.CacheRead
			st.CacheWrite += session.CacheWrite
			st.ReasoningTokens += session.ReasoningTokens
			st.CostUSD += session.CostUSD

			requestModels := map[string]bool{}
			sessionRequestOps := 0
			for key, op := range session.Operations {
				kind, name := sweetOpKindName(key, op)
				if op.Count <= 0 {
					continue
				}
				if kind == "request" {
					requestModels[name] = true
					sessionRequestOps += op.Count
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
				agg.Recovered += op.Recovered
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
				if op.LastError != "" {
					agg.LastError = op.LastError
				}
			}
			// Attribute session token and cost totals to its model when the
			// session used exactly one. Mixed sessions still count calls.
			if len(requestModels) == 1 {
				for name := range requestModels {
					m := modelTokens[name]
					m.Name = name
					m.InputTokens += session.InputTokens
					m.OutputTokens += session.OutputTokens
					m.CacheRead += session.CacheRead
					m.CacheWrite += session.CacheWrite
					m.ReasoningTokens += session.ReasoningTokens
					m.CostUSD += session.CostUSD
					modelTokens[name] = m
				}
			} else if len(requestModels) == 0 && session.Requests > 0 {
				m := modelTokens["unknown"]
				m.Name = "unknown"
				m.InputTokens += session.InputTokens
				m.OutputTokens += session.OutputTokens
				m.CacheRead += session.CacheRead
				m.CacheWrite += session.CacheWrite
				m.ReasoningTokens += session.ReasoningTokens
				m.CostUSD += session.CostUSD
				modelTokens["unknown"] = m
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
			// successes. Count them once from the task entries.
			taskUnfinished := 0
			for _, t := range session.Tasks {
				if sweetTaskInterrupted(t.Success, t.FailureKind, t.Error) {
					taskUnfinished++
				}
				if t.DurationMs > st.TaskMaxMs {
					st.TaskMaxMs = t.DurationMs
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
				st.Interruptions += taskUnfinished
			} else {
				st.Interruptions += session.Interruptions
			}
			st.TaskFailures += taskFailures
			st.TaskTimeMs += taskTime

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
	_ = sessionRequests
	if p95Weight > 0 {
		st.RequestP95Ms = p95Weighted / p95Weight
	}

	all := make([]sweetOpAggregate, 0, len(ops))
	modelsByName := map[string]*sweetModelAggregate{}
	for _, op := range ops {
		op.AttentionFailures, op.TrialFailures = sweetFailureBuckets(*op)
		all = append(all, *op)
		st.Calls += op.Count
		switch op.Kind {
		case "tool":
			st.ToolCalls += op.Count
			st.ToolFailures += op.Failures
			st.ToolTimeMs += op.TotalMs
			if op.MaxMs > st.ToolMaxMs {
				st.ToolMaxMs = op.MaxMs
			}
		case "request":
			st.ModelCalls += op.Count
			st.ModelFailures += op.Failures
			st.ModelTimeMs += op.TotalMs
			if op.MaxMs > st.ModelMaxMs {
				st.ModelMaxMs = op.MaxMs
			}
			m := sweetModelAggregate{
				Name: op.Name, Requests: op.Count, Failures: op.Failures,
				Interruptions: op.Interruptions, TotalMs: op.TotalMs, MaxMs: op.MaxMs,
			}
			if i := strings.IndexByte(m.Name, '/'); i > 0 {
				m.Provider = m.Name[:i]
			}
			if extra, ok := modelTokens[op.Name]; ok {
				m.InputTokens = extra.InputTokens
				m.OutputTokens = extra.OutputTokens
				m.CacheRead = extra.CacheRead
				m.CacheWrite = extra.CacheWrite
				m.ReasoningTokens = extra.ReasoningTokens
				m.CostUSD = extra.CostUSD
			}
			modelsByName[op.Name] = &m
		}
		if op.Kind == "turn" {
			continue
		}
		st.Failures += op.Failures
		st.AttentionFailures += op.AttentionFailures
		st.TrialFailures += op.TrialFailures
		st.OpInterruptions += op.Interruptions
		st.OpTimeMs += op.TotalMs
		attentionKinds, trialKinds := sweetFailureKindBreakdown(*op)
		mergeCountMaps(&st.FailureKinds, attentionKinds)
		mergeCountMaps(&st.FailureKinds, trialKinds)
	}
	if st.ModelCalls > 0 {
		st.Requests = st.ModelCalls
	} else if sessionRequests > 0 {
		st.Requests = sessionRequests
	}
	for _, m := range modelsByName {
		st.Models = append(st.Models, *m)
	}
	for i := range st.Models {
		if slash := strings.IndexByte(st.Models[i].Name, '/'); slash > 0 && st.Models[i].Provider == "" {
			st.Models[i].Provider = st.Models[i].Name[:slash]
		}
	}
	// A request-model entry with no operations (only tokens attributed) still
	// deserves a row when the summary had requests but no operations map.
	for name, extra := range modelTokens {
		if _, ok := modelsByName[name]; ok {
			continue
		}
		m := sweetModelAggregate{Name: name, InputTokens: extra.InputTokens, OutputTokens: extra.OutputTokens,
			CacheRead: extra.CacheRead, CacheWrite: extra.CacheWrite, ReasoningTokens: extra.ReasoningTokens, CostUSD: extra.CostUSD}
		st.Models = append(st.Models, m)
	}
	sort.Slice(st.Models, func(i, j int) bool {
		a, b := st.Models[i], st.Models[j]
		if a.Requests != b.Requests {
			return a.Requests > b.Requests
		}
		if a.TotalMs != b.TotalMs {
			return a.TotalMs > b.TotalMs
		}
		return a.Name < b.Name
	})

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
		if op.Kind == "turn" {
			continue
		}
		if op.Failures > 0 {
			st.FailureOps = append(st.FailureOps, op)
		}
		if op.Kind == "tool" {
			st.Tools = append(st.Tools, op)
			if op.Name == "codemode" {
				cp := op
				st.CodemodeOp = &cp
			}
		}
		if op.AttentionFailures > 0 {
			st.AttentionOps = append(st.AttentionOps, op)
		}
		if op.TrialFailures > 0 {
			st.TrialOps = append(st.TrialOps, op)
		}
	}
	sort.Slice(st.Tools, func(i, j int) bool {
		a, b := st.Tools[i], st.Tools[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.TotalMs != b.TotalMs {
			return a.TotalMs > b.TotalMs
		}
		return a.Name < b.Name
	})
	sort.Slice(st.FailureOps, func(i, j int) bool {
		a, b := st.FailureOps[i], st.FailureOps[j]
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

// refreshSweetStats re-reads Sweet's summaries and codemode stats.
func (w *workspace) refreshSweetStats() {
	w.sweetStats = loadSweetStats()
	w.sweetStatsReady = true
}

// invalidateStats repaints the statistics window when it is open.
func (w *workspace) invalidateStats() {
	if w.statsWin != nil {
		w.statsWin.Invalidate()
	}
}

// clearSweetLogs removes Sweet's JSONL logs and summaries from dir. Only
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
		w.invalidateStats()
		return
	}
	w.refreshSweetStats()
	w.sweetStatsError = ""
	w.sweetStatsNotice = locales.SettingsSweetStatsClearLogsDone()
	w.invalidateStats()
}

// confirmClearSweetLogs asks before deleting Sweet's logs, then refreshes
// the statistics window so the cleared history is reflected immediately.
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
	sweetAttentionLimit = 5
)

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

func formatSweetTokenCount(n int) string {
	if n >= 1_000_000 {
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	}
	if n >= 1_000 {
		return strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "K"
	}
	return strconv.Itoa(n)
}

func formatSweetNumber(n int) string {
	// Thousands separators keep large counts readable without losing digits.
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
		if len(s) > pre {
			b.WriteByte(',')
		}
	}
	for i := pre; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

func formatSweetBytes(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " KB"
	default:
		return strconv.Itoa(n) + " B"
	}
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

func formatSweetShare(count, total int) float64 {
	if total <= 0 || count <= 0 {
		return 0
	}
	return float64(count) / float64(total)
}
