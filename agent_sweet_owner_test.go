package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestSession(t *testing.T, dir, id string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "2026-12-25T08-22-30-971Z_"+id+".jsonl")
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveSweetSessionOwnerSwitchesLauncher(t *testing.T) {
	home := isolateSweet(t)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("SWEET_PIG_HOME", "")
	t.Setenv("SWEET_PIG_BIN", "")

	const id = "01a2ac4b-613b-7465-8182-b15f384da841"
	pigSessions := filepath.Join(home, ".local", "share", "sweet-pig", "home", "agent", "sessions", "--tmp--")
	piSessions := filepath.Join(home, ".pi", "agent", "sessions", "--tmp--")
	writeTestSession(t, pigSessions, id)

	// Saved as plain sweet but the conversation lives in sweet-pig's store.
	res := resolveAgentCommand(shellCommand("sweet --session " + id))
	raw, _ := rawCommand(res.restore)
	if !strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, "--session") || !strings.Contains(raw, id) {
		t.Fatalf("restore = %q, want sweet-pig --session %s", raw, id)
	}
	if det := agentFromResume(res.restore); det == nil || det.Kind != agentSweetPig {
		t.Fatalf("detected %+v, want sweet-pig", det)
	}

	// The reverse: saved as sweet-pig but the session is in Pi's shared store.
	const piID = "01a2ada8-e25e-76b2-b742-8c6fb9499ca7"
	writeTestSession(t, piSessions, piID)
	res = resolveAgentCommand(shellCommand("sweet-pig --session " + piID))
	raw, _ = rawCommand(res.restore)
	if !strings.Contains(raw, "sweet") || strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, piID) {
		t.Fatalf("restore = %q, want plain sweet --session %s", raw, piID)
	}

	// A session already in the pane's own store keeps its launcher.
	res = resolveAgentCommand(shellCommand("sweet-pig --session " + id))
	raw, _ = rawCommand(res.restore)
	if !strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, id) {
		t.Fatalf("restore = %q, want sweet-pig --session %s unchanged", raw, id)
	}
}

func TestAdoptSessionCorrectsRuntimeByStore(t *testing.T) {
	home := isolateSweet(t)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("SWEET_PIG_HOME", "")
	t.Setenv("SWEET_PIG_BIN", "")

	const id = "01a2ac4b-613b-7465-8182-b15f384da841"
	writeTestSession(t, filepath.Join(home, ".local", "share", "sweet-pig", "home", "agent", "sessions", "--tmp--"), id)

	p := &pane{ID: "aaaa"}
	p.adoptSession(agentSweet, id)
	if p.agent == nil || p.agent.Kind != agentSweetPig || p.agent.SessionID != id {
		t.Fatalf("agent = %+v, want sweet-pig with %s", p.agent, id)
	}
	raw, _ := rawCommand(p.savedCommand())
	if !strings.Contains(raw, "sweet-pig") || !strings.Contains(raw, id) {
		t.Fatalf("saved = %q, want sweet-pig --session %s", raw, id)
	}
}
