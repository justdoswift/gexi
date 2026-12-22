package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestLoadSweetStatsDeduplicatesLayersAndSeparatesUnfinished checks that a
// failure or interruption mirrored on the request, turn and task layers is
// counted once, and that aborted or unsettled tasks stay out of both the
// succeeded and failed counts.
func TestLoadSweetStatsDeduplicatesLayersAndSeparatesUnfinished(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"layers.jsonl","mode":"tui","version":"0.0.54","started_at":"2026-12-22T10:00:00+08:00","elapsed_ms":60000,"task_calls":4,"task_failures":3,"interruptions":3,"task_time_ms":30000,"requests":4,"operations":{"request/model":{"kind":"request","name":"model","count":4,"failures":1,"interruptions":1,"failure_kinds":{"provider_error":1,"user_aborted":1},"last_error":"connection lost","total_ms":1000,"max_ms":500},"turn/turn":{"kind":"turn","name":"turn","count":4,"failures":1,"interruptions":1,"failure_kinds":{"provider_error":1,"user_aborted":1},"last_error":"connection lost","total_ms":2000,"max_ms":1000},"tool/codemode":{"kind":"tool","name":"codemode","count":2,"failures":1,"failure_kinds":{"script_error":1},"last_error":"Script failed","total_ms":300,"max_ms":200},"task/task":{"kind":"task","name":"task","count":4,"failures":0,"interruptions":2,"failure_kinds":{"user_aborted":1,"unsettled":1},"total_ms":30000,"max_ms":10000}},"tasks":[{"start_ms":0,"duration_ms":10000,"success":true,"prompt":"ok"},{"start_ms":10000,"duration_ms":10000,"success":false,"prompt":"failed","error":"boom"},{"start_ms":20000,"duration_ms":5000,"success":false,"prompt":"aborted","error":"aborted","failure_kind":"user_aborted"},{"start_ms":25000,"duration_ms":5000,"success":false,"prompt":"closed","error":"trace closed before settle","failure_kind":"unsettled"}]}`,
	)
	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats: %s", st.Err)
	}
	if st.Tasks != 4 || st.TaskFailures != 1 || st.TaskUnfinished != 2 || st.Interruptions != 2 {
		t.Fatalf("tasks=%d failures=%d unfinished=%d interruptions=%d, want 4/1/2/2",
			st.Tasks, st.TaskFailures, st.TaskUnfinished, st.Interruptions)
	}
	if st.Failures != 2 || st.AttentionFailures != 1 || st.TrialFailures != 1 || st.OpInterruptions != 1 {
		t.Fatalf("failures=%d (attention %d, trial %d) op interruptions=%d, want 2/1/1/1",
			st.Failures, st.AttentionFailures, st.TrialFailures, st.OpInterruptions)
	}
	if len(st.AttentionOps) != 1 || st.AttentionOps[0].Name != "model" {
		t.Fatalf("AttentionOps = %+v, want the request once without its parent turn", st.AttentionOps)
	}
	if len(st.TrialOps) != 1 || st.TrialOps[0].Name != "codemode" {
		t.Fatalf("TrialOps = %+v, want codemode", st.TrialOps)
	}
	for _, op := range st.FailureOps {
		if op.Kind == "turn" {
			t.Fatalf("parent turn leaked into FailureOps: %+v", op)
		}
	}
	foundKinds := map[string]string{}
	for _, task := range st.TaskList {
		foundKinds[task.Prompt] = task.FailureKind
	}
	if foundKinds["aborted"] != "user_aborted" || foundKinds["closed"] != "unsettled" || foundKinds["ok"] != "" {
		t.Fatalf("task failure kinds = %+v", foundKinds)
	}

	// The chart keeps unfinished tasks apart from failed ones.
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, loc)
	days := sweetTaskDays(st, now)
	today := days[len(days)-1]
	if today.Label != "12-22" || today.Total != 4 || today.OK != 1 || today.Failed != 1 || today.Unfinished != 2 {
		t.Fatalf("today = %+v, want 12-22 total 4 (ok 1, failed 1, unfinished 2)", today)
	}

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 1000)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	unfinishedMeta := locales.SettingsSweetStatsTasksOpenMeta(strconv.Itoa(st.TaskUnfinished))
	if !strings.Contains(joined, unfinishedMeta) {
		t.Fatalf("Agent page does not show %q; it shows:\n%s", unfinishedMeta, joined)
	}
	hasLegend := false
	for _, text := range tester.Texts() {
		if text == locales.SettingsSweetStatsLegendUnfinished() {
			hasLegend = true
			break
		}
	}
	if !hasLegend {
		t.Fatalf("chart legend does not show %q; it shows:\n%s", locales.SettingsSweetStatsLegendUnfinished(), joined)
	}
}
