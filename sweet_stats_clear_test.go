package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestClearSweetLogsRemovesOnlyJSONL(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs, `{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":0,"total_ms":100,"max_ms":100}}}`)
	trace := filepath.Join(logs, "20261218-100000-1-tui.jsonl")
	if err := os.WriteFile(trace, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(logs, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(logs, "nested")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(sub, "keep.jsonl")
	if err := os.WriteFile(nested, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := clearSweetLogs(logs)
	if err != nil {
		t.Fatalf("clearSweetLogs: %v", err)
	}
	if got != 2 {
		t.Fatalf("removed %d files, want 2 top-level .jsonl files", got)
	}
	for _, path := range []string{filepath.Join(logs, "summary.jsonl"), trace} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("log %q was not removed: %v", path, err)
		}
	}
	for _, path := range []string{keep, nested} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("clearSweetLogs removed %q: %v", path, err)
		}
	}
	if st := loadSweetStats(); st.Sessions != 0 || st.Calls != 0 || st.Tasks != 0 {
		t.Fatalf("stats after clearing = %+v, want empty", st)
	}
	if n, err := clearSweetLogs(filepath.Join(logs, "missing")); err != nil || n != 0 {
		t.Fatalf("missing logs directory = %d, %v; want 0, nil", n, err)
	}
	if _, err := clearSweetLogs(""); err == nil {
		t.Fatal("empty logs directory was accepted")
	}
}

func TestSweetStatsClearRefreshesAndNotices(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs, `{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":0,"total_ms":100,"max_ms":100}}}`)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	w.clearSweetStatsLogs(logs)
	if w.sweetStatsNotice != locales.SettingsSweetStatsClearLogsDone() || w.sweetStatsError != "" {
		t.Fatalf("clear result notice=%q err=%q", w.sweetStatsNotice, w.sweetStatsError)
	}
	if w.sweetStats.Sessions != 0 || w.sweetStats.Calls != 0 {
		t.Fatalf("stats were not refreshed after clearing: %+v", w.sweetStats)
	}
	tester := ui.NewTester(w.settingsView, 880, 900)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweetStatsClearLogsDone()) {
		t.Fatalf("cleared notice is not shown: %q", tester.Texts())
	}

	bad := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.clearSweetStatsLogs(bad)
	if w.sweetStatsError == "" || !strings.Contains(w.sweetStatsError, locales.SettingsSweetStatsClearLogsFailed("")) {
		t.Fatalf("failure notice = %q, want localized failure", w.sweetStatsError)
	}
	if w.sweetStatsNotice != "" {
		t.Fatalf("failure kept success notice %q", w.sweetStatsNotice)
	}
}

func TestSweetStatsClearAsksWithDestructiveAndCancelDefault(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs, `{"type":"session_summary","trace_file":"a.jsonl","started_at":"2026-12-18T10:00:00+08:00","task_calls":1,"task_failures":0,"task_time_ms":1000,"operations":{"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":0,"total_ms":100,"max_ms":100}}}`)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 900)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweetStatsClear()) {
		t.Fatalf("stats page does not show the short Clear label: %q", tester.Texts())
	}

	asked := make(chan mygo.MessageOptions, 1)
	prev := askNative
	askNative = func(o mygo.MessageOptions) (mygo.MessageResult, error) {
		asked <- o
		return mygo.MessageResult{Button: -1}, nil
	}
	defer func() { askNative = prev }()
	if err := tester.Click(locales.SettingsSweetStatsClear()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	var o mygo.MessageOptions
	select {
	case o = <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("Clear logs did not ask for confirmation")
	}
	if o.Title != locales.SettingsSweetStatsClearLogsTitle() || o.Message != locales.SettingsSweetStatsClearLogsBody() {
		t.Fatalf("confirmation = %q / %q", o.Title, o.Message)
	}
	if len(o.Buttons) != 2 || o.Buttons[0] != locales.SettingsSweetStatsClearLogs() || o.Buttons[1] != locales.Cancel() {
		t.Fatalf("confirmation buttons = %v, want [Clear logs Cancel]", o.Buttons)
	}
	if o.DefaultButton != 1 || o.CancelButton != 1 {
		t.Fatalf("Return takes button %d (cancel %d), want Cancel", o.DefaultButton, o.CancelButton)
	}
	if len(o.DestructiveButtons) != 1 || o.DestructiveButtons[0] != 0 {
		t.Fatalf("Clear logs is not marked destructive: %v", o.DestructiveButtons)
	}
	if _, err := os.Stat(filepath.Join(logs, "summary.jsonl")); err != nil {
		t.Fatalf("logs were removed before confirmation: %v", err)
	}
}
