package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestLoadSweetStatsParallelMatchesSerial exercises the multi-core decode
// path (more than the small-file threshold) and checks the result is the same
// as the serial path, including newest-snapshot-wins and malformed lines.
func TestLoadSweetStatsParallelMatchesSerial(t *testing.T) {
	logs := isolateSweetStats(t)
	var lines []string
	mustMarshal := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for i := 0; i < 120; i++ {
		session := sweetSessionSummary{
			Type:       "session_summary",
			TraceFile:  fmt.Sprintf("trace-%d.jsonl", i),
			Version:    fmt.Sprintf("0.0.%d", i%3),
			StartedAt:  "2026-12-18T10:00:00+08:00",
			TaskCalls:  1,
			TaskTimeMs: int64(1000 + i),
			Operations: map[string]sweetOpSummary{"tool/bash": {Kind: "tool", Name: "bash", Count: i%5 + 1, TotalMs: int64(100 + i), MaxMs: int64(90 + i)}},
			Tasks:      []sweetSummaryTask{{StartMs: 1, DurationMs: int64(1000 + i), Success: true, Prompt: fmt.Sprintf("task %d", i)}},
		}
		lines = append(lines, mustMarshal(session))
		if i%17 == 0 {
			// A newer duplicate snapshot for the same trace file must win.
			newer := session
			newer.Version = "9.9.9"
			newer.TaskCalls = 99
			newer.TaskTimeMs = 999999
			newer.Operations = map[string]sweetOpSummary{"tool/bash": {Kind: "tool", Name: "bash", Count: 99, TotalMs: 999999, MaxMs: 999999}}
			lines = append(lines, mustMarshal(newer))
		}
		if i%23 == 0 {
			lines = append(lines, "{not json")
		}
	}
	writeSweetSummary(t, logs, lines...)

	got := loadSweetStats()
	if got.Err != "" {
		t.Fatalf("loadSweetStats error: %q", got.Err)
	}
	if got.Sessions != 120 {
		t.Fatalf("Sessions = %d, want 120", got.Sessions)
	}
	if len(got.TaskList) != 120 {
		t.Fatalf("TaskList len = %d, want 120", len(got.TaskList))
	}
	if len(got.Versions) != 4 {
		t.Fatalf("Versions = %+v, want 4 versions", got.Versions)
	}
	foundNewer := false
	for _, v := range got.Versions {
		if v.Version == "9.9.9" {
			foundNewer = true
			if v.Sessions != 8 || v.Tasks != 792 || v.Calls != 792 {
				t.Fatalf("newest duplicate snapshot did not win: %+v", v)
			}
		}
	}
	if !foundNewer {
		t.Fatalf("the newer duplicate snapshot is missing: %+v", got.Versions)
	}

	// The multi-worker decode must produce exactly the session sequence the
	// single-worker decode does.
	data, err := os.ReadFile(filepath.Join(logs, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	linesBack := splitSweetSummaryLines(data)
	serial := parseSweetSummaries(linesBack, 1)
	parallel := parseSweetSummaries(linesBack, 8)
	flatten := func(blocks [][]sweetSessionSummary) []sweetSessionSummary {
		var out []sweetSessionSummary
		for _, b := range blocks {
			out = append(out, b...)
		}
		return out
	}
	serialFlat, parallelFlat := flatten(serial), flatten(parallel)
	if len(serialFlat) != 128 || len(parallelFlat) != len(serialFlat) {
		t.Fatalf("parallel sessions = %d, serial = %d, want 128", len(parallelFlat), len(serialFlat))
	}
	if !reflect.DeepEqual(parallelFlat, serialFlat) {
		t.Fatal("parallel decode produced a different session sequence than serial decode")
	}
	if len(parallelFlat) != 128 || parallelFlat[0].Operations["tool/bash"].Name != "bash" {
		t.Fatalf("parallel decode returned unexpected records: %+v", parallelFlat[0])
	}
}

// TestScanWorktreesParallel checks that scanning many checkouts at once
// returns every entry with its branch and a deterministic path order.
func TestScanWorktreesParallel(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := worktreesRoot()
	const count = 24
	var want []string
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("checkout-%02d", i)
		path := filepath.Join(root, fmt.Sprintf("repo-%02d", i%4), name)
		gitdir := filepath.Join(t.TempDir(), fmt.Sprintf("git-%02d", i))
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(gitdir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gitdir, "HEAD"), []byte("ref: refs/heads/branch-"+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		want = append(want, path)
	}
	// A leftover folder with no git metadata must still be listed as broken.
	broken := filepath.Join(root, "repo-00", "zz-leftover")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	want = append(want, broken)
	sort.Strings(want)

	entries := scanWorktrees()
	if len(entries) != len(want) {
		t.Fatalf("entries = %d, want %d", len(entries), len(want))
	}
	for i, e := range entries {
		if e.Path != want[i] {
			t.Fatalf("entry %d path = %q, want %q", i, e.Path, want[i])
		}
		if e.Path == broken {
			if !e.Broken || e.Branch != "zz-leftover" {
				t.Fatalf("broken entry = %+v", e)
			}
			continue
		}
		if e.Broken || !strings.HasPrefix(e.Branch, "branch-") {
			t.Fatalf("entry %d = %+v, want a real branch", i, e)
		}
	}
}
