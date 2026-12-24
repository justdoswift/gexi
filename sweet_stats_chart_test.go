package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetTaskDaysBucketsRecentTasks(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, loc)
	st := sweetStats{TaskList: []sweetTaskEntry{
		{StartedAt: time.Date(2026, 12, 21, 9, 0, 0, 0, loc), Success: true},
		{StartedAt: time.Date(2026, 12, 21, 10, 0, 0, 0, loc), Success: false},
		{StartedAt: time.Date(2026, 12, 20, 23, 30, 0, 0, loc), Success: true},
		{StartedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, loc), Success: true},
		{Success: true},
	}}
	days := sweetTaskDays(st, now)
	if len(days) != sweetChartDays {
		t.Fatalf("days = %d, want %d", len(days), sweetChartDays)
	}
	if got := days[len(days)-1]; got.Label != "12-21" || got.Total != 2 || got.OK != 1 || got.Failed != 1 {
		t.Fatalf("today = %+v, want 12-21 total 2 (1 ok, 1 failed)", got)
	}
	if got := days[len(days)-2]; got.Label != "12-20" || got.Total != 1 || got.OK != 1 {
		t.Fatalf("yesterday = %+v, want 12-20 total 1 ok", got)
	}
	if got := days[0]; got.Label != "12-08" {
		t.Fatalf("first label = %q, want 12-08", got.Label)
	}
}

func TestSweetTaskDaysAnchorsAtNewestTaskWhenStale(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, loc)
	st := sweetStats{TaskList: []sweetTaskEntry{
		{StartedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, loc), Success: true},
		{StartedAt: time.Date(2026, 11, 1, 13, 0, 0, 0, loc), Success: false},
	}}
	days := sweetTaskDays(st, now)
	if len(days) == 0 {
		t.Fatal("stale tasks produced no chart days")
	}
	last := days[len(days)-1]
	if last.Label != "11-01" || last.Total != 2 || last.OK != 1 || last.Failed != 1 {
		t.Fatalf("last = %+v, want 11-01 total 2 (1 ok, 1 failed)", last)
	}
	if sweetTaskDays(sweetStats{}, now) != nil {
		t.Fatal("no dated tasks should produce no chart")
	}
}

func TestFormatSweetCost(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want string
	}{
		{0, "$0"},
		{0.0042, "$0.0042"},
		{0.1234, "$0.1234"},
		{2.946, "$2.95"},
		{123.4, "$123"},
	} {
		if got := formatSweetCost(tc.in); got != tc.want {
			t.Errorf("formatSweetCost(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestSweetStatsQuietWhenHealthy checks the calm state: no attention block
// items, a quiet confirmation line, and trial retries left out.
func TestSweetStatsQuietWhenHealthy(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"ok.jsonl","started_at":"2026-12-20T15:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":2000,"requests":4,"input_tokens":1200,"output_tokens":300,"cost_usd":0.0123,"operations":{"request/model":{"kind":"request","name":"model","count":4,"failures":0,"total_ms":800,"max_ms":300},"tool/codemode":{"kind":"tool","name":"codemode","count":5,"failures":3,"failure_kinds":{"script_error":3},"last_error":"Script failed","total_ms":500,"max_ms":200}},"tasks":[{"start_ms":0,"duration_ms":2000,"success":true,"prompt":"ok"}]}`,
	)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 900)
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		locales.SettingsSweetStatsCost(),
		"$0.0123",
		locales.SettingsSweetStatsHealthy(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("calm Agent page does not show %q; it shows:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{
		locales.SettingsSweetStatsAttention(),
		locales.SettingsSweetStatsCostMeta("4", "1.5K"),
		locales.SettingsSweetStatsNoFailures(),
	} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("calm Agent page shows %q; it shows:\n%s", unwanted, joined)
		}
	}
	// The attention block stays quiet about trial-only codemode failures. The
	// version rows below it do name those kinds, because comparing two releases
	// is the reason they exist, so this assertion reads the attention block
	// alone instead of the whole page.
	attentionOnly := renderSweetStatsAttention(t, loadSweetStats())
	for _, unwanted := range []string{
		locales.SettingsSweetStatsKindScriptError(),
		locales.SettingsSweetStatsKindCount(locales.SettingsSweetStatsKindScriptError(), "3"),
	} {
		if strings.Contains(attentionOnly, unwanted) {
			t.Fatalf("calm attention block shows %q; it shows:\n%s", unwanted, attentionOnly)
		}
	}
}
