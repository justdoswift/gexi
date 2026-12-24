package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A session id that matches a file name resumes that file.
func TestResumeArgsUsesSessionFileByFileName(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	dir := t.TempDir()
	sessionsDir := piSessionsDir(dir, agentDir)
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(sessionsDir, "20261224-130836_abc123.jsonl")
	if err := os.WriteFile(want, []byte("{\"type\":\"session\",\"id\":\"abc123\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := resumeArgs(dir, "abc123")
	if len(args) != 2 || args[0] != "--session" || args[1] != want {
		t.Fatalf("resumeArgs = %v, want --session %s", args, want)
	}
}

// A session whose file name carries another id is still resumed by its header
// id: older builds wrote those, and starting a new session under the id instead
// looks like a lost conversation.
func TestResumeArgsMatchesHeaderID(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	dir := t.TempDir()
	sessionsDir := piSessionsDir(dir, agentDir)
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(sessionsDir, "20261224-134011_fileID-only.jsonl")
	header := "{\"type\":\"session\",\"version\":3,\"id\":\"headerID-only\"}\n"
	if err := os.WriteFile(want, []byte(header), 0o644); err != nil {
		t.Fatal(err)
	}
	args := resumeArgs(dir, "headerID-only")
	if len(args) != 2 || args[0] != "--session" || args[1] != want {
		t.Fatalf("resumeArgs = %v, want --session %s", args, want)
	}
	// The id in the file name still resolves to the same file.
	args = resumeArgs(dir, "fileID-only")
	if len(args) != 2 || args[1] != want {
		t.Fatalf("resumeArgs by file name = %v, want --session %s", args, want)
	}
}

// An unknown id is a new pane, so it still starts under --session-id.
func TestResumeArgsFallsBackForNewSession(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	dir := t.TempDir()
	args := resumeArgs(dir, "brand-new-id")
	if len(args) != 2 || args[0] != "--session-id" || args[1] != "brand-new-id" {
		t.Fatalf("resumeArgs = %v, want --session-id brand-new-id", args)
	}
}
