package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPiResumeNamesTheConversationFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	dir := filepath.Join(home, "work", "project")
	sessions := piSessionsDir(dir, filepath.Join(home, ".pi", "agent"))
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(sessions, "2026-12-10T09-00-00-000Z_aaa.jsonl")
	newer := filepath.Join(sessions, "2026-12-11T09-00-00-000Z_bbb.jsonl")
	for _, f := range []string{older, newer} {
		if err := os.WriteFile(f, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(older, past, past); err != nil {
		t.Fatal(err)
	}

	if got := newestPiSession(dir); got != newer {
		t.Fatalf("newestPiSession = %q, want %q", got, newer)
	}

	resume := piResumeCommand(dir)
	if !strings.Contains(resume, "--session "+shellQuote(newer)) {
		t.Fatalf("resume = %q, want the newest session file", resume)
	}
	if strings.Contains(resume, "--continue") {
		t.Fatalf("resume still continues: %q", resume)
	}

	empty := filepath.Join(home, "work", "empty")
	if got := newestPiSession(empty); got != "" {
		t.Fatalf("newestPiSession in an empty folder = %q", got)
	}
	if got := piResumeCommand(empty); !strings.HasSuffix(got, "--continue") {
		t.Fatalf("resume without a session file = %q, want --continue", got)
	}
}

func TestPiRestoreCommandSwapsContinue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	dir := filepath.Join(home, "repo")
	sessions := piSessionsDir(dir, filepath.Join(home, ".pi", "agent"))
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sessions, "2026-12-11T09-00-00-000Z_ccc.jsonl")
	if err := os.WriteFile(file, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	resolved := resolveAgentCommand(shellCommand("pi --continue"))
	resolved = renamePiRestore(resolved, dir)
	for _, command := range [][]string{resolved.launch, resolved.restore} {
		raw, ok := rawCommand(command)
		if !ok {
			t.Fatalf("not a shell command: %v", command)
		}
		if strings.Contains(raw, "--continue") {
			t.Fatalf("command still continues: %q", raw)
		}
		if !strings.Contains(raw, "--session "+shellQuote(file)) {
			t.Fatalf("command = %q, want the session file", raw)
		}
		if !strings.Contains(raw, piEventsFile()) {
			t.Fatalf("command = %q, want the event extension", raw)
		}
	}
}

func TestDroidDetectedResumeKeepsHooks(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("GEXI_BIN", filepath.Join(t.TempDir(), "gexi"))

	raw := droidRestoreCommand()
	if got := strings.Count(raw, "--settings"); got != 1 {
		t.Fatalf("detected restore has %d --settings flags: %q", got, raw)
	}
	if !strings.Contains(raw, shellQuote(droidHookSettingsPath())) {
		t.Fatalf("detected restore does not name the hook settings: %q", raw)
	}
	if !strings.HasSuffix(raw, " --resume --last") {
		t.Fatalf("detected restore does not resume the newest session: %q", raw)
	}
	if strings.Index(raw, "--settings") > strings.Index(raw, "--resume") {
		t.Fatalf("--settings is not before --resume: %q", raw)
	}
}
