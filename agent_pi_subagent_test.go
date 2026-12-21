package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPiEventsIgnoreSubagentChildren: pi-subagents runs child sessions with
// PI_SUBAGENT_CHILD=1 in the pane's environment. Their lifecycle events must
// not reach the pane, or a child finishing turns the main session idle.
func TestPiEventsIgnoreSubagentChildren(t *testing.T) {
	if !strings.Contains(piEventsTemplate, `process.env.PI_SUBAGENT_CHILD === "1"`) {
		t.Fatal("Pi events template does not filter pi-subagents child sessions")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	path, err := installGlobalPiEvents()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "extensions", "gexi-events.ts"))
	if err != nil {
		t.Fatalf("global Pi events file was not installed at %s: %v", path, err)
	}
	if string(data) != piEventsTemplate {
		t.Fatal("installed Pi events extension differs from the template")
	}
}
