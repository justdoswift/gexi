package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sweetStatsBenchmarkLog writes a synthetic summary.jsonl with n sessions of
// realistic size into a temporary directory and points Sweet's log lookup at
// it, so the benchmark never reads the user's real logs.
func sweetStatsBenchmarkLog(b *testing.B, n int) {
	b.Helper()
	logs := b.TempDir()
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "{\"type\":\"session_summary\",\"trace_file\":\"trace-%d.jsonl\",\"mode\":\"tui\",\"version\":\"0.0.%d\",\"started_at\":\"2026-12-18T10:00:00+08:00\",\"elapsed_ms\":200000,\"task_calls\":2,\"task_failures\":1,\"task_time_ms\":125000,\"requests\":12,\"input_tokens\":12345,\"output_tokens\":6789,\"cache_read\":4000,\"cache_write\":500,\"reasoning_tokens\":900,\"cost_usd\":0.1234,\"operations\":{\"tool/bash\":{\"kind\":\"tool\",\"name\":\"bash\",\"count\":2,\"failures\":1,\"total_ms\":12000,\"max_ms\":10000},\"request/model-x\":{\"kind\":\"request\",\"name\":\"model-x\",\"count\":2,\"failures\":0,\"total_ms\":3000,\"max_ms\":2000},\"tool/read\":{\"kind\":\"tool\",\"name\":\"read\",\"count\":5,\"failures\":1,\"total_ms\":1000,\"max_ms\":400}},\"tasks\":[{\"start_ms\":1000,\"duration_ms\":120000,\"success\":true,\"prompt\":\"fix the bug in the build pipeline\"},{\"start_ms\":200000,\"duration_ms\":5000,\"success\":false,\"prompt\":\"quick one\"}]}\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(logs, "summary.jsonl"), []byte(sb.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	b.Setenv("SWEET_LOG_DIR", logs)
}

func BenchmarkLoadSweetStats(b *testing.B) {
	sweetStatsBenchmarkLog(b, 2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := loadSweetStats()
		if st.Sessions != 2000 {
			b.Fatalf("sessions = %d, want 2000", st.Sessions)
		}
	}
}
