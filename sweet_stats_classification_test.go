package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSweetStatsExcludeInterruptionsAndNormalizeOldSummaries(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	line := `{"type":"session_summary","trace_file":"old-tui.jsonl","mode":"tui","version":"0.0.23","started_at":"2026-12-19T20:00:00+08:00","elapsed_ms":1000,"task_calls":3,"task_failures":2,"task_time_ms":300,"requests":1,"operations":{"request/model":{"kind":"request","name":"model","count":1,"failures":1,"last_error":"The operation was aborted."},"tool/codemode":{"kind":"tool","name":"codemode","count":3,"failures":1,"interruptions":1,"failure_kinds":{"timeout":1,"user_aborted":1},"root_tools":{"bash":1},"total_ms":300,"max_ms":200},"tool/bash":{"kind":"tool","name":"bash","count":1,"failures":1,"last_error":"--- FAIL: TestThing ... [exit code 1]","failure_kinds":{"verification_failed":1},"total_ms":10,"max_ms":10}},"tasks":[{"start_ms":0,"duration_ms":100,"success":true,"prompt":"ok"},{"start_ms":100,"duration_ms":100,"success":false,"prompt":"cancel","error":"aborted","failure_kind":"user_aborted"},{"start_ms":200,"duration_ms":100,"success":false,"prompt":"closed","error":"trace closed before settle"}]}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "summary.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	st := loadSweetStats()
	if st.Err != "" {
		t.Fatalf("loadSweetStats: %s", st.Err)
	}
	if st.Tasks != 3 || st.TaskFailures != 0 || st.TaskUnfinished != 2 || st.Interruptions != 2 {
		t.Fatalf("tasks=%d failures=%d unfinished=%d interruptions=%d, want 3, 0, 2, 2 (aborted/unsettled excluded from failures and counted once)",
			st.Tasks, st.TaskFailures, st.TaskUnfinished, st.Interruptions)
	}
	if st.Calls != 5 || st.Failures != 2 || st.AttentionFailures != 1 || st.TrialFailures != 1 || st.OpInterruptions != 2 {
		t.Fatalf("calls=%d failures=%d (attention %d, trial %d, interruptions %d), want 5, 2, 1, 1, 2",
			st.Calls, st.Failures, st.AttentionFailures, st.TrialFailures, st.OpInterruptions)
	}
	if len(st.AttentionOps) != 1 || st.AttentionOps[0].Name != "codemode" {
		t.Fatalf("AttentionOps = %+v, want codemode timeout only", st.AttentionOps)
	}
	if len(st.TrialOps) != 1 || st.TrialOps[0].Name != "bash" {
		t.Fatalf("TrialOps = %+v, want bash verification only", st.TrialOps)
	}
	for _, op := range st.FailureOps {
		if op.Name == "model" {
			t.Fatalf("aborted request leaked into FailureOps: %+v", op)
		}
		if op.Name == "codemode" {
			if op.Failures != 1 || op.Interruptions != 1 || op.AttentionFailures != 1 || op.TrialFailures != 0 {
				t.Fatalf("codemode failures=%d interruptions=%d buckets=%d/%d, want 1/1 and 1/0", op.Failures, op.Interruptions, op.AttentionFailures, op.TrialFailures)
			}
			if op.FailureKinds["timeout"] != 1 || op.RootTools["bash"] != 1 {
				t.Fatalf("codemode kinds=%v roots=%v", op.FailureKinds, op.RootTools)
			}
		}
		if op.Name == "bash" && (op.FailureKinds["verification_failed"] != 1 || op.AttentionFailures != 0 || op.TrialFailures != 1) {
			t.Fatalf("bash failure kinds=%v buckets=%d/%d, want verification_failed trial 1", op.FailureKinds, op.AttentionFailures, op.TrialFailures)
		}
	}
}
