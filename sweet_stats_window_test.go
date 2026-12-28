package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestSweetStatsCodemodeAndModelAggregates checks the statistics include
// codemode's split timing from codemode.jsonl, per-model token/cost totals
// and every tool table.
func TestSweetStatsCodemodeAndModelAggregates(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"cm.jsonl","started_at":"2026-12-28T10:00:00+08:00","elapsed_ms":5000,"task_calls":1,"task_failures":0,"task_time_ms":4000,"requests":2,"input_tokens":1000,"output_tokens":200,"cache_read":3000,"cache_write":100,"reasoning_tokens":50,"cost_usd":0.02,"operations":{"request/openkodo/model-a":{"kind":"request","name":"openkodo/model-a","count":2,"failures":0,"total_ms":1500,"max_ms":900},"tool/codemode":{"kind":"tool","name":"codemode","count":2,"failures":1,"failure_kinds":{"script_error":1},"last_error":"boom","total_ms":1700,"max_ms":1100},"tool/bash":{"kind":"tool","name":"bash","count":3,"failures":0,"total_ms":600,"max_ms":300}},"tasks":[{"start_ms":0,"duration_ms":4000,"success":true,"prompt":"ok"}]}`,
	)
	codemodeLog := strings.Join([]string{
		`{"at":"2026-12-28T10:00:00Z","script_bytes":400,"toolchain":"path","build_ms":300,"run_ms":700,"tool_calls":2,"tool_wait_ms":100,"total_ms":1100,"output_bytes":2048,"failed":false,"timeout_ms":330000}`,
		`{"at":"2026-12-28T10:01:00Z","script_bytes":200,"toolchain":"path","build_ms":100,"run_ms":200,"tool_calls":1,"tool_wait_ms":300,"total_ms":600,"output_bytes":512,"failed":true,"error_kind":"script_error","error":"boom","timeout_ms":330000}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logs, "codemode.jsonl"), []byte(codemodeLog), 0o644); err != nil {
		t.Fatal(err)
	}

	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats: %s", st.Err)
	}
	if st.Sessions != 1 || st.ElapsedMs != 5000 || st.Requests != 2 {
		t.Fatalf("session totals = %d/%d/%d, want 1/5000/2", st.Sessions, st.ElapsedMs, st.Requests)
	}
	if len(st.Models) != 1 {
		t.Fatalf("models = %+v, want one", st.Models)
	}
	m := st.Models[0]
	if m.Name != "openkodo/model-a" || m.Provider != "openkodo" || m.Requests != 2 || m.TotalMs != 1500 || m.MaxMs != 900 {
		t.Fatalf("model = %+v", m)
	}
	if m.InputTokens != 1000 || m.OutputTokens != 200 || m.CacheRead != 3000 || m.CacheWrite != 100 || m.ReasoningTokens != 50 || m.CostUSD != 0.02 {
		t.Fatalf("model token attribution = %+v", m)
	}
	if st.ToolCalls != 5 || st.ToolFailures != 1 || st.ToolTimeMs != 2300 || st.ToolMaxMs != 1100 {
		t.Fatalf("tool totals = calls %d failures %d time %d max %d", st.ToolCalls, st.ToolFailures, st.ToolTimeMs, st.ToolMaxMs)
	}
	if len(st.Tools) != 2 || st.Tools[0].Name != "bash" || st.Tools[1].Name != "codemode" {
		t.Fatalf("tools = %+v, want bash then codemode", st.Tools)
	}
	if st.CodemodeOp == nil || st.CodemodeOp.Count != 2 || st.CodemodeOp.Failures != 1 {
		t.Fatalf("codemode op = %+v", st.CodemodeOp)
	}
	cm := st.Codemode
	if cm.Records != 2 || cm.Failed != 1 || cm.AvgBuildMs() != 200 || cm.AvgRunMs() != 450 ||
		cm.AvgToolWaitMs() != 200 || cm.AvgTotalMs() != 850 || cm.MaxMs != 1100 {
		t.Fatalf("codemode stats = %+v", cm)
	}
	if cm.ToolCallsPerRun() != 1.5 || cm.AvgScriptBytes() != 300 || cm.AvgOutputBytes() != 1280 {
		t.Fatalf("codemode per-run = %v/%d/%d", cm.ToolCallsPerRun(), cm.AvgScriptBytes(), cm.AvgOutputBytes())
	}
	if cm.ErrorKinds["script_error"] != 1 || len(cm.Errors) != 1 || cm.Errors[0].Error != "boom" {
		t.Fatalf("codemode errors = %+v / %+v", cm.ErrorKinds, cm.Errors)
	}

	w := &workspace{settings: defaultSettings()}
	tester := ui.NewTester(w.statsView, 1040, 1900)
	tester.SetLocale("en")
	tester.Frame()
	tester.Frame()
	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		locales.StatsCodemodeTitle(),
		locales.StatsCodemodeNote("2"),
		locales.StatsCodemodeBuild(),
		locales.StatsCodemodeRun(),
		locales.StatsCodemodeWait(),
		locales.StatsCodemodeToolCalls(),
		"1.5",
		locales.StatsCodemodeScript(),
		locales.StatsCodemodeOutput(),
		"KB",
		"openkodo/model-a",
		"bash",
		"codemode",
		locales.StatsTokensLine("1.0K", "200", "50", "75%"),
		locales.SettingsSweetStatsKindScriptError(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Statistics window does not show %q; it shows:\n%s", want, joined)
		}
	}
}

// TestStatsSidebarButtonOpensBesideSettings checks the chart button sits in
// the sidebar footer directly left of the settings button.
func TestStatsSidebarButtonOpensBesideSettings(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitInfo:   map[string]gitSummary{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
	}
	tester := ui.NewTester(w.chromeView, 760, 500)
	tester.SetLocale("en")
	tester.Frame()

	statsBtn, ok := tester.Find(locales.StatsTitle())
	if !ok {
		t.Fatalf("statistics button is not drawn; texts = %q", tester.Texts())
	}
	settingsBtn, ok := tester.Find(locales.ShortcutSettings() + " (⌘,)")
	if !ok {
		t.Fatalf("settings button is not drawn; texts = %q", tester.Texts())
	}
	if statsBtn.X+statsBtn.W > settingsBtn.X+0.5 {
		t.Fatalf("statistics button x=%.1f..%.1f is not left of settings x=%.1f..%.1f",
			statsBtn.X, statsBtn.X+statsBtn.W, settingsBtn.X, settingsBtn.X+settingsBtn.W)
	}
	if statsBtn.X > 240 {
		t.Fatalf("statistics button x=%.1f is not in the sidebar footer", statsBtn.X)
	}
	if d := statsBtn.Y - settingsBtn.Y; d < -0.5 || d > 0.5 {
		t.Fatalf("statistics button y=%.1f is not aligned with settings y=%.1f", statsBtn.Y, settingsBtn.Y)
	}
}
