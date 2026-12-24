package main

import (
	"strings"
	"testing"
)

// A version row has to answer what changed between two Sweet releases, so each
// version keeps its own call count, failure count and failure kinds: folding
// them into one total would show an unchanged failure rate while the reasons
// behind it moved.
func TestLoadSweetStatsSplitsFailuresByVersion(t *testing.T) {
	logs := isolateSweetStats(t)
	writeSweetSummary(t, logs,
		`{"type":"session_summary","trace_file":"a.jsonl","mode":"tui","version":"0.0.61","started_at":"2026-12-18T12:00:00+08:00","task_calls":1,"task_failures":0,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":10,"failures":4,"failure_kinds":{"verification_failed":3,"script_error":1},"total_ms":1000,"max_ms":100}}}`,
		`{"type":"session_summary","trace_file":"b.jsonl","mode":"tui","version":"0.0.61","started_at":"2026-12-18T13:00:00+08:00","task_calls":1,"task_failures":0,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":10,"failures":1,"failure_kinds":{"script_error":1},"total_ms":1000,"max_ms":100}}}`,
		`{"type":"session_summary","trace_file":"c.jsonl","mode":"tui","version":"0.0.63","started_at":"2026-12-18T14:00:00+08:00","task_calls":1,"task_failures":0,"operations":{"tool/codemode":{"kind":"tool","name":"codemode","count":10,"failures":1,"failure_kinds":{"script_error":1},"total_ms":1000,"max_ms":100}}}`,
	)

	st := loadSweetStats()
	if len(st.Versions) != 2 {
		t.Fatalf("Versions = %d, want 2 (0.0.61 and 0.0.63)", len(st.Versions))
	}

	var v61, v63 *sweetVersionStats
	for i := range st.Versions {
		switch st.Versions[i].Version {
		case "0.0.61":
			v61 = &st.Versions[i]
		case "0.0.63":
			v63 = &st.Versions[i]
		}
	}
	if v61 == nil || v63 == nil {
		t.Fatalf("Versions = %+v, want both 0.0.61 and 0.0.63", st.Versions)
	}

	// Two sessions of the same version merge into one row.
	if v61.Sessions != 2 {
		t.Errorf("0.0.61 sessions = %d, want 2", v61.Sessions)
	}
	if v61.Calls != 20 || v61.Failures != 5 {
		t.Errorf("0.0.61 calls/failures = %d/%d, want 20/5", v61.Calls, v61.Failures)
	}
	if got := v61.FailureKinds["verification_failed"]; got != 3 {
		t.Errorf("0.0.61 verification_failed = %d, want 3", got)
	}
	if got := v61.FailureKinds["script_error"]; got != 2 {
		t.Errorf("0.0.61 script_error = %d, want 2 (1 + 1 across sessions)", got)
	}
	if v63.Calls != 10 || v63.Failures != 1 {
		t.Errorf("0.0.63 calls/failures = %d/%d, want 10/1", v63.Calls, v63.Failures)
	}
	if _, ok := v63.FailureKinds["verification_failed"]; ok {
		t.Errorf("0.0.63 has verification_failed, want only script_error: %v", v63.FailureKinds)
	}

	// Newest version first, the order a reader compares in.
	if st.Versions[0].Version != "0.0.63" {
		t.Errorf("Versions[0] = %q, want 0.0.63 first", st.Versions[0].Version)
	}
}

// The row's reason text names the largest kinds and stops there.
func TestSweetKindSummaryTextKeepsLargestKinds(t *testing.T) {
	kinds := map[string]int{"script_error": 5, "verification_failed": 3, "timeout": 1}
	all := sweetKindSummaryText(kinds, 0)
	for _, want := range []string{"×5", "×3", "×1"} {
		if !strings.Contains(all, want) {
			t.Fatalf("unlimited summary = %q, want it to contain %q", all, want)
		}
	}
	top := sweetKindSummaryText(kinds, 2)
	if strings.Contains(top, "×1") {
		t.Fatalf("limited summary = %q, want only the two largest kinds", top)
	}
	if !strings.Contains(top, "×5") || !strings.Contains(top, "×3") {
		t.Fatalf("limited summary = %q, want the two largest kinds", top)
	}
	if got := sweetKindSummaryText(nil, 2); got != "" {
		t.Fatalf("empty kinds = %q, want empty", got)
	}
}
