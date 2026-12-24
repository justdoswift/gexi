package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetStatsSeparatesAttentionFromTrial(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		"{\"type\":\"session_summary\",\"trace_file\":\"mixed.jsonl\",\"mode\":\"tui\",\"version\":\"0.0.34\",\"started_at\":\"2026-12-20T15:00:00+08:00\",\"task_calls\":1,\"task_failures\":0,\"task_time_ms\":2000,\"operations\":{\"request/model\":{\"kind\":\"request\",\"name\":\"model\",\"count\":10,\"failures\":1,\"failure_kinds\":{\"provider_error\":1},\"last_error\":\"HTTP 502\",\"total_ms\":10000,\"max_ms\":2000},\"tool/codemode\":{\"kind\":\"tool\",\"name\":\"codemode\",\"count\":5,\"failures\":3,\"failure_kinds\":{\"script_error\":3},\"last_error\":\"Script failed\\nWall time 0.1 seconds\\nOutput:\",\"total_ms\":500,\"max_ms\":200},\"tool/edit\":{\"kind\":\"tool\",\"name\":\"edit\",\"count\":2,\"failures\":1,\"last_error\":\"Could not find the exact text in foo.go.\",\"total_ms\":100,\"max_ms\":60},\"tool/bash\":{\"kind\":\"tool\",\"name\":\"bash\",\"count\":4,\"failures\":2,\"failure_kinds\":{\"verification_failed\":2},\"last_error\":\"--- FAIL: TestThing\",\"total_ms\":800,\"max_ms\":300},\"tool/read\":{\"kind\":\"tool\",\"name\":\"read\",\"count\":2,\"failures\":1,\"failure_kinds\":{\"environment\":1},\"last_error\":\"ENOENT\",\"total_ms\":50,\"max_ms\":30},\"tool/web\":{\"kind\":\"tool\",\"name\":\"web\",\"count\":3,\"failures\":2,\"failure_kinds\":{\"script_error\":1,\"timeout\":1},\"last_error\":\"timed out after 3s\",\"total_ms\":900,\"max_ms\":600},\"tool/wait\":{\"kind\":\"tool\",\"name\":\"wait\",\"count\":1,\"failures\":0,\"interruptions\":1,\"failure_kinds\":{\"user_aborted\":1},\"total_ms\":20,\"max_ms\":20}},\"tasks\":[{\"start_ms\":0,\"duration_ms\":2000,\"success\":true,\"prompt\":\"mixed\"}]}",
	)
	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats: %s", st.Err)
	}
	if st.Calls != 27 || st.Failures != 10 || st.AttentionFailures != 2 || st.TrialFailures != 8 || st.OpInterruptions != 1 {
		t.Fatalf("totals = calls %d failures %d attention %d trial %d interruptions %d; want 27, 10, 2, 8, 1",
			st.Calls, st.Failures, st.AttentionFailures, st.TrialFailures, st.OpInterruptions)
	}
	attention := map[string]int{}
	for _, op := range st.AttentionOps {
		attention[op.Name] = op.AttentionFailures
	}
	if len(st.AttentionOps) != 2 || attention["model"] != 1 || attention["web"] != 1 {
		t.Fatalf("AttentionOps = %+v, want model 1 and web 1", st.AttentionOps)
	}
	trial := map[string]int{}
	for _, op := range st.TrialOps {
		trial[op.Name] = op.TrialFailures
	}
	if len(st.TrialOps) != 5 || trial["codemode"] != 3 || trial["edit"] != 1 || trial["bash"] != 2 || trial["read"] != 1 || trial["web"] != 1 {
		t.Fatalf("TrialOps = %+v, want codemode 3, edit 1, bash 2, read 1, web 1", st.TrialOps)
	}
	for _, op := range st.TrialOps {
		if op.Name == "codemode" {
			got := sweetFailureKindSummary(op, false)
			want := locales.SettingsSweetStatsKindCount(locales.SettingsSweetStatsKindScriptError(), "3")
			if got != want {
				t.Fatalf("codemode trial summary = %q, want %q", got, want)
			}
		}
		if op.Name == "web" {
			if op.AttentionFailures != 1 || op.TrialFailures != 1 {
				t.Fatalf("mixed web buckets = attention %d trial %d, want 1/1", op.AttentionFailures, op.TrialFailures)
			}
		}
	}

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 1300)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		locales.SettingsSweetStatsAttention(),
		formatSweetRate(1, 3),
		formatSweetRate(1, 10),
		locales.SettingsSweetStatsKindCount(locales.SettingsSweetStatsKindProvider(), "1"),
		locales.SettingsSweetStatsKindCount(locales.SettingsSweetStatsKindTimeout(), "1"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Agent page does not show %q; it shows:\n%s", want, joined)
		}
	}
	// The attention block must not show trial-only script errors; the version
	// block legitimately does show them, because comparing failure kinds
	// between releases is the whole point of that row.
	attentionOnly := renderSweetStatsAttention(t, st)
	if strings.Contains(attentionOnly, locales.SettingsSweetStatsKindScriptError()) {
		t.Fatalf("trial-only script errors should not be shown in the attention block: %s", attentionOnly)
	}
	for _, gone := range []string{locales.SettingsSweetStatsTrialOps(), locales.SettingsSweetStatsTrialNote(), locales.SettingsSweetStatsSlowest(), locales.SettingsSweetStatsLongestTasks()} {
		if strings.Contains(joined, gone) {
			t.Fatalf("trial-only detail %q should not be shown: %s", gone, joined)
		}
	}
}

// renderSweetStatsAttention renders only the attention block. A test that
// asserts trial-only failure kinds stay out of the attention list has to read
// that block alone: the version rows deliberately name failure kinds, because
// which reason a release traded for another is what those rows exist to show.
func renderSweetStatsAttention(t *testing.T, st sweetStats) string {
	t.Helper()
	tk := defaultTokens(true, ui.RGB(0x1c, 0x1c, 0x20))
	tester := ui.NewTester(func(c *ui.Context) {
		sweetStatsAttention(c, tk, st)
	}, 880, 400)
	tester.Frame()
	tester.Frame()
	return strings.Join(tester.Texts(), "\n")
}
