package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSavedWorkspace(t *testing.T, home string, state workspaceState) {
	t.Helper()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "workspace.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func findRestoredPane(w *workspace, id string) *pane {
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s.Root == nil {
				continue
			}
			for _, p := range s.Root.panes() {
				if p.ID == id {
					return p
				}
			}
		}
	}
	return nil
}

// An old layout could lose sweetApp and save the pane as /bin/zsh -l. Its
// sweet/<paneID>.json transcript still proves it was a Sweet App pane.
func TestRestoreSweetAppFromHistoryWhenFlagMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "sweet"), 0o755); err != nil {
		t.Fatal(err)
	}
	history := rewardTestChatJSON
	if err := os.WriteFile(sweetChatPath("sweet-legacy-shell"), []byte(history), 0o644); err != nil {
		t.Fatal(err)
	}
	state := workspaceState{
		SelectedSession: "s-sweet",
		Projects: []savedProject{{
			ID: "p1", Dir: dir,
			Sessions: []savedSession{{
				ID: "s-sweet",
				Root: savedNode{Type: "leaf", Pane: &savedPane{
					ID:               "sweet-legacy-shell",
					Command:          []string{"/bin/zsh", "-l"},
					WorkingDirectory: dir,
				}},
			}},
		}},
	}
	writeSavedWorkspace(t, home, state)

	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()
	p := findRestoredPane(w, "sweet-legacy-shell")
	if p == nil {
		t.Fatal("restored Sweet App pane not found")
	}
	if p.sweet == nil {
		t.Fatal("pane with Sweet App history restored as a terminal")
	}
	if got := p.saved(); !got.SweetApp || len(got.Command) != 0 {
		t.Fatalf("repaired pane saved = SweetApp:%v Command:%v", got.SweetApp, got.Command)
	}
}

const rewardTestChatJSON = `{"sessionId":"sweet-session-old","msgs":[{"FromUser":true,"Agent":"sweet","Text":"hello"}]}`

// A Sweet CLI conversation could be saved as plain Pi resume after the Pi
// child outlived Sweet. Its session file still has sweet_* system sections,
// so restore brings it back as Sweet --session instead of Pi.
func TestRestoreRepairsSweetSessionSavedAsPi(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	dir := t.TempDir()
	sessionID := "01a2a247-9bae-7030-8d49-01b308791fdf"
	sessionFile := filepath.Join(t.TempDir(), "2026-12-23T09-42-11-630Z_"+sessionID+".jsonl")
	lines := strings.Join([]string{
		`{"type":"session","version":3,"id":"` + sessionID + `","cwd":"` + dir + `"}`,
		`{"type":"message","message":{"role":"system","content":"","sections":{"preamble":"You are a coding assistant","sweet_progress":"progress","codemode":"tools"}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(sessionFile, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	command := []string{"/bin/zsh", "-lc", "pi -e '/tmp/gexi-events.ts' --session " + shellQuote(sessionFile)}
	state := workspaceState{
		SelectedSession: "s-sweet-pi",
		Projects: []savedProject{{
			ID: "p1", Dir: dir,
			Sessions: []savedSession{{
				ID: "s-sweet-pi",
				Root: savedNode{Type: "leaf", Pane: &savedPane{
					ID:               "p-sweet-pi",
					Command:          command,
					WorkingDirectory: dir,
					Agent:            true,
				}},
			}},
		}},
	}
	writeSavedWorkspace(t, home, state)

	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()
	p := findRestoredPane(w, "p-sweet-pi")
	if p == nil {
		t.Fatal("restored pane not found")
	}
	saved := strings.Join(p.savedCommand(), " ")
	if !strings.Contains(saved, "sweet") || !strings.Contains(saved, "--session") || !strings.Contains(saved, sessionID) {
		t.Fatalf("saved command = %q, want Sweet --session %s", saved, sessionID)
	}
	if strings.Contains(saved, " -e ") || strings.Contains(saved, "pi -e") {
		t.Fatalf("saved command still launches Pi with event extension: %q", saved)
	}
}
