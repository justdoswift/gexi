package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestLoadSweetStatsRuntime(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-23T18:20:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
		`{"type":"session_summary","trace_file":"b.jsonl","started_at":"2026-12-23T18:21:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
		`{"type":"session_summary","trace_file":"c.jsonl","started_at":"2026-12-23T18:22:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000}`,
		`{"type":"session_summary","trace_file":"d.jsonl","started_at":"2026-12-23T18:23:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
	)
	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats error: %q", st.Err)
	}
	if st.Sessions != 4 {
		t.Fatalf("Sessions = %d, want 4", st.Sessions)
	}
	want := []sweetRuntimeStats{{Runtime: sweetRuntimeSweetGo, Sessions: 4}}
	if len(st.Runtimes) != len(want) || st.Runtimes[0] != want[0] {
		t.Fatalf("Runtimes = %+v, want %+v", st.Runtimes, want)
	}
}

func TestSweetStatsPageShowsRuntime(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-23T18:20:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
		`{"type":"session_summary","trace_file":"b.jsonl","started_at":"2026-12-23T18:21:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
		`{"type":"session_summary","trace_file":"c.jsonl","started_at":"2026-12-23T18:22:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
		`{"type":"session_summary","trace_file":"d.jsonl","started_at":"2026-12-23T18:23:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"runtime":"sweet-go"}`,
	)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 900)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		locales.SettingsSweetStatsTypes(),
		locales.SettingsSweetStatsTypesValue("4"),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Agent page does not show %q; it shows:\n%s", want, joined)
		}
	}
}
