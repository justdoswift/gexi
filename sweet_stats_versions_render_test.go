package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The Agent page has to show the per-version comparison, not just one overall
// failure rate: a harness change is only judged by comparing two releases.
func TestSweetStatsPageShowsVersionRows(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"old.jsonl","started_at":"2026-12-20T15:00:00+08:00","version":"0.0.61","task_calls":1,"task_failures":0,"task_time_ms":2000,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":20,"failures":5,"failure_kinds":{"verification_failed":3,"script_error":2},"total_ms":500,"max_ms":200}},"tasks":[]}`,
		`{"type":"session_summary","trace_file":"new.jsonl","started_at":"2026-12-21T15:00:00+08:00","version":"0.0.63","task_calls":1,"task_failures":0,"task_time_ms":2000,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":10,"failures":1,"failure_kinds":{"script_error":1},"total_ms":500,"max_ms":200}},"tasks":[]}`,
	)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 1200)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")

	for _, want := range []string{
		locales.SettingsSweetStatsByVersion(),
		"0.0.61",
		"0.0.63",
		// 5 of 20 and 1 of 10, so the two rows differ on the page.
		"25%",
		"10%",
		locales.SettingsSweetStatsKindVerification(),
		locales.SettingsSweetStatsKindScriptError(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Agent page does not show %q; it shows:\n%s", want, joined)
		}
	}
}
