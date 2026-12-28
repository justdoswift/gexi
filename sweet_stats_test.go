package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// isolateSweetStats points Sweet's log directory at a temporary folder, so
// no test reads or writes the real ~/.local/share/sweet/logs.
func isolateSweetStats(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	logs := filepath.Join(home, "logs")
	if !strings.HasPrefix(logs, os.TempDir()) || strings.HasPrefix(logs, os.Getenv("HOME")+string(filepath.Separator)+".local") {
		t.Fatalf("refusing to use non-temporary Sweet log directory %q", logs)
	}
	t.Setenv("HOME", home)
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_INSTALL_ROOT", filepath.Join(home, "sweet-root"))
	t.Setenv("SWEET_BIN_DIR", filepath.Join(home, "bin"))
	t.Setenv("SWEET_BIN", "")
	t.Setenv("SWEET_LOG_DIR", logs)
	return logs
}

func writeSweetSummary(t *testing.T, logs string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "summary.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLoadSweetStatsAggregatesHistory checks that summaries from several
// sessions are folded into one view: operation totals, failure ratios, the
// slowest operations and the longest tasks (with durations and prompts).
func TestLoadSweetStatsOpTimeExcludesParentTurn(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs, `{"type":"session_summary","trace_file":"turn.jsonl","mode":"tui","version":"0.0.6","started_at":"2026-12-18T12:00:00+08:00","elapsed_ms":90000,"task_calls":1,"task_failures":0,"task_time_ms":60000,"operations":{"turn/turn":{"kind":"turn","name":"turn","count":1,"failures":0,"total_ms":60000,"max_ms":60000},"request/model-x":{"kind":"request","name":"model-x","count":1,"failures":0,"total_ms":10000,"max_ms":10000},"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":0,"total_ms":50000,"max_ms":50000}},"tasks":[]}`)
	st := loadSweetStats()
	if st.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (request + tool + turn)", st.Calls)
	}
	if st.OpTimeMs != 60000 {
		t.Fatalf("OpTimeMs = %d, want 60000 (leaf request + tool, not parent turn too)", st.OpTimeMs)
	}
}

func TestLoadSweetStatsAggregatesHistory(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","mode":"tui","version":"0.0.6","started_at":"2026-12-18T10:00:00+08:00","elapsed_ms":200000,"task_calls":2,"task_failures":1,"task_time_ms":125000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":2,"failures":1,"total_ms":12000,"max_ms":10000},"request/model-x":{"kind":"request","name":"model-x","count":2,"failures":0,"total_ms":3000,"max_ms":2000},"tool/read":{"kind":"tool","name":"read","count":5,"failures":1,"total_ms":1000,"max_ms":400}},"tasks":[{"start_ms":1000,"duration_ms":120000,"success":true,"prompt":"fix the bug"},{"start_ms":200000,"duration_ms":5000,"success":false,"prompt":"quick one"}]}`,
		`{"type":"session_summary","trace_file":"b.jsonl","mode":"tui","version":"0.0.6","started_at":"2026-12-18T11:00:00+08:00","elapsed_ms":30000,"task_calls":1,"task_failures":0,"task_time_ms":9000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":1,"total_ms":8000,"max_ms":8000},"tool/read":{"kind":"tool","name":"read","count":1,"failures":0,"total_ms":500,"max_ms":500}},"tasks":[{"start_ms":500,"duration_ms":9000,"success":true,"prompt":"second"}]}`,
		// A repeated summary for the same trace file and a malformed line must
		// not change the totals or stop the rest from being read.
		`{"type":"session_summary","trace_file":"a.jsonl","task_calls":99,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":99,"failures":99,"total_ms":999999,"max_ms":999999}}}`,
		`{not json`,
		`{"type":"trace_start"}`,
	)

	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats error: %q", st.Err)
	}
	if st.TraceDir != logs {
		t.Fatalf("TraceDir = %q, want %q", st.TraceDir, logs)
	}
	if st.Sessions != 2 {
		t.Fatalf("Sessions = %d, want 2", st.Sessions)
	}
	if st.Calls != 11 || st.Failures != 3 || st.AttentionFailures != 3 || st.TrialFailures != 0 || st.OpTimeMs != 24500 {
		t.Fatalf("operation totals = calls %d, failures %d (attention %d, trial %d), time %d; want 11, 3 (3, 0), 24500",
			st.Calls, st.Failures, st.AttentionFailures, st.TrialFailures, st.OpTimeMs)
	}
	if st.Tasks != 3 || st.TaskFailures != 1 || st.TaskTimeMs != 134000 {
		t.Fatalf("task totals = %d tasks, %d failures, %d ms; want 3, 1, 134000", st.Tasks, st.TaskFailures, st.TaskTimeMs)
	}
	if len(st.Slowest) != 3 || st.Slowest[0].Name != "bash" || st.Slowest[1].Name != "model-x" || st.Slowest[2].Name != "read" {
		t.Fatalf("Slowest order = %+v", st.Slowest)
	}
	if len(st.FailureOps) != 2 || st.FailureOps[0].Name != "bash" || st.FailureOps[1].Name != "read" {
		t.Fatalf("FailureOps order = %+v", st.FailureOps)
	}
	if len(st.AttentionOps) != 2 || st.AttentionOps[0].Name != "bash" || st.AttentionOps[1].Name != "read" {
		t.Fatalf("AttentionOps = %+v, want bash then read", st.AttentionOps)
	}
	if len(st.TrialOps) != 0 {
		t.Fatalf("TrialOps = %+v, want none", st.TrialOps)
	}
	if got := formatSweetRate(st.FailureOps[0].Failures, st.FailureOps[0].Count); got != "66.7%" {
		t.Fatalf("bash failure rate = %q, want 66.7%%", got)
	}
	if len(st.TaskList) != 3 || st.TaskList[0].Prompt != "fix the bug" || st.TaskList[0].DurationMs != 120000 ||
		st.TaskList[1].Prompt != "second" || st.TaskList[1].DurationMs != 9000 ||
		st.TaskList[2].Prompt != "quick one" || st.TaskList[2].DurationMs != 5000 {
		t.Fatalf("TaskList = %+v", st.TaskList)
	}
	if got := formatSweetDuration(st.TaskList[0].DurationMs); got != "2m00s" {
		t.Fatalf("long task duration = %q, want 2m00s", got)
	}
}

// TestSweetStatsWindowShowsReview checks the Statistics window renders the
// lifetime numbers: task totals, the activity chart, model and tool tables,
// errors and performance. The old Settings page section is gone.
func TestSweetStatsWindowShowsReview(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":2,"task_failures":1,"task_time_ms":125000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":2,"failures":1,"total_ms":12000,"max_ms":10000},"request/model-x":{"kind":"request","name":"model-x","count":2,"failures":0,"total_ms":3000,"max_ms":2000},"tool/read":{"kind":"tool","name":"read","count":5,"failures":1,"total_ms":1000,"max_ms":400}},"tasks":[{"start_ms":1000,"duration_ms":120000,"success":true,"prompt":"fix the bug"},{"start_ms":200000,"duration_ms":5000,"success":false,"prompt":"quick one"}]}`,
		`{"type":"session_summary","trace_file":"b.jsonl","started_at":"2026-12-18T11:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":9000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":1,"total_ms":8000,"max_ms":8000},"tool/read":{"kind":"tool","name":"read","count":1,"failures":0,"total_ms":500,"max_ms":500}},"tasks":[{"start_ms":500,"duration_ms":9000,"success":true,"prompt":"second"}]}`,
	)

	w := &workspace{settings: defaultSettings()}
	tester := ui.NewTester(w.statsView, 1040, 1800)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		locales.StatsTitle(),
		locales.SettingsSweetStatsTasks(),
		locales.SettingsSweetStatsRequests(),
		locales.StatsTools(),
		locales.StatsErrors(),
		"44.7s",
		"2m00s",
		locales.SettingsSweetStatsChartTitle(),
		locales.SettingsSweetStatsLegendSucceeded(),
		locales.SettingsSweetStatsLegendFailed(),
		locales.StatsModels(),
		"model-x",
		locales.StatsToolsTitle(),
		"bash",
		"read",
		locales.StatsErrorsTitle(),
		formatSweetRate(2, 3),
		formatSweetRate(1, 6),
		locales.StatsPerformanceTitle(),
		locales.SettingsSweetStatsSlowest(),
		locales.StatsLogs(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Statistics window does not show %q; it shows:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{
		locales.StatsEmptyTitle(),
		locales.SettingsSweetStatsNoSessions(),
	} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("Statistics window should not show %q; it shows:\n%s", unwanted, joined)
		}
	}
}

func TestSweetStatsEmptyState(t *testing.T) {
	isolateSweetStats(t)
	w := &workspace{settings: defaultSettings()}
	tester := ui.NewTester(w.statsView, 1040, 760)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{locales.StatsTitle(), locales.StatsEmptyTitle(), locales.StatsEmptyBody(), locales.StatsLogs()} {
		if !strings.Contains(joined, want) {
			t.Fatalf("empty Statistics window does not show %q; it shows:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, locales.SettingsSweetStatsTasks()) {
		t.Fatalf("empty Statistics window should not draw KPI cards: %q", joined)
	}
	if strings.Contains(joined, locales.SettingsSweetStatsNoSessions()) {
		t.Fatalf("Statistics window still shows the old long empty copy: %q", tester.Texts())
	}
}

// TestSettingsAgentPageHasNoStats checks the old Settings › Agent statistics
// section was removed; statistics live only in their own window.
func TestSettingsAgentPageHasNoStats(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":0,"total_ms":100,"max_ms":100}},"tasks":[{"start_ms":0,"duration_ms":1000,"success":true,"prompt":"ok"}]}`,
	)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 1000)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, gone := range []string{
		locales.StatsTitle(),
		locales.SettingsSweetStatsChartTitle(),
		locales.SettingsSweetStatsOpenLogs(),
		locales.StatsErrorsTitle(),
	} {
		if strings.Contains(joined, gone) {
			t.Fatalf("Settings › Agent still shows %q: %s", gone, joined)
		}
	}
}

func TestSweetLogsDirFallsBackToInstallRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", "")
	t.Setenv("SWEET_INSTALL_ROOT", root)
	if got, want := sweetLogsDir(), filepath.Join(root, "logs"); got != want {
		t.Fatalf("sweetLogsDir = %q, want %q", got, want)
	}
}

func TestSweetProgressWriterReportsWholePercent(t *testing.T) {
	var got []int
	p := &sweetProgressWriter{w: io.Discard, total: 100, percent: -1, report: func(v int) { got = append(got, v) }}
	for _, n := range []int{10, 15, 24, 1, 50} {
		if _, err := p.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	want := []int{10, 25, 49, 50, 100}
	if len(got) != len(want) {
		t.Fatalf("percent updates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("percent updates = %v, want %v", got, want)
		}
	}
}

func TestDownloadSweetReleaseReportsPercent(t *testing.T) {
	archive := sweetTestArchive(t, "0.0.4")
	sum := sha256.Sum256(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sweet.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	var got []int
	err := downloadSweetRelease(sweetRelease{
		Version: "0.0.4",
		URL:     "/sweet.tar.gz",
		Size:    int64(len(archive)),
		SHA256:  hex.EncodeToString(sum[:]),
	}, srv.URL+"/manifest.json", filepath.Join(t.TempDir(), "sweet.tar.gz"), func(percent int) {
		got = append(got, percent)
	})
	if err != nil {
		t.Fatalf("downloadSweetRelease: %v", err)
	}
	if len(got) < 2 || got[0] != 0 || got[len(got)-1] != 100 {
		t.Fatalf("percent updates = %v, want 0 … 100", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] < got[i-1] || got[i] < 0 || got[i] > 100 {
			t.Fatalf("percent updates not monotonic: %v", got)
		}
	}
}

// Keep encoding/json referenced in case the fixtures above are later built
// from values; the summaries are raw JSONL like Sweet writes.
var _ = json.Valid

func TestLoadSweetStatsFailureSamples(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":1,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":3,"failures":2,"failure_kinds":{"script_error":2},"last_error":"Script failed","failure_samples":[{"at":"2026-12-20T15:00:00Z","failure_kind":"script_error","tool":"edit","error":"old text not found"},{"at":"2026-12-20T15:00:01Z","failure_kind":"script_error","tool":"bash","error":"timeout 330s"}]}}}`,
		`{"type":"session_summary","trace_file":"b.jsonl","started_at":"2026-12-18T11:00:00+08:00","task_calls":1,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":1,"failures":1,"failure_kinds":{"script_error":1},"last_error":"legacy error without samples"}}}`,
	)
	st := loadSweetStats()
	if len(st.FailureOps) != 1 {
		t.Fatalf("failure ops = %d, want 1", len(st.FailureOps))
	}
	op := st.FailureOps[0]
	if len(op.FailureSamples) != 2 {
		t.Fatalf("failure samples = %d, want 2", len(op.FailureSamples))
	}
	if op.FailureSamples[1].Error != "timeout 330s" || op.FailureSamples[1].Tool != "bash" {
		t.Fatalf("failure sample = %+v", op.FailureSamples[1])
	}
	if op.LastError == "" {
		t.Fatalf("last error should be retained")
	}
}
