package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func isolateIconTestEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SWEET_PIG_HOME", "")
	t.Setenv("SWEET_GO_HOME", "")
	t.Setenv("SWEET_BOLT_HOME", "")
	t.Setenv("SWEET_PIG_BIN", "")
	t.Setenv("SWEET_GO_BIN", "")
	t.Setenv("SWEET_BOLT_BIN", "")
	t.Setenv("SWEET_BIN", "")
	return home
}

func TestRestoredDormantPanesKeepSweetAgentKind(t *testing.T) {
	home := isolateIconTestEnv(t)
	dir := t.TempDir()
	cmd := func(word string) []string {
		return []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/" + word + "' --continue"}
	}
	state := workspaceState{
		SelectedSession: "shown",
		Projects: []savedProject{{ID: "p1", Dir: dir, Sessions: []savedSession{
			{ID: "shown", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "shown-pane", Command: []string{"/bin/sh"}, WorkingDirectory: dir}}},
			{ID: "pig", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "pig-pane", Command: cmd("sweet-pig/bin/sweet-pig"), WorkingDirectory: dir, Agent: true}}},
			{ID: "go", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "go-pane", Command: cmd("sweet-go/bin/sweet-go"), WorkingDirectory: dir, Agent: true}}},
			{ID: "bolt", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "bolt-pane", Command: cmd("sweet-bolt/bin/sweet-bolt"), WorkingDirectory: dir, Agent: true}}},
			{ID: "sweet", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "sweet-pane", Command: cmd("sweet/current/bin/sweet"), WorkingDirectory: dir, Agent: true}}},
		}}},
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "workspace.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()

	want := map[string]agentKind{
		"pig-pane":   agentSweetPig,
		"go-pane":    agentSweetGo,
		"bolt-pane":  agentSweetBolt,
		"sweet-pane": agentSweet,
	}
	seen := map[string]bool{}
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			for _, p := range s.Root.panes() {
				kind, ok := want[p.ID]
				if !ok {
					continue
				}
				seen[p.ID] = true
				if !p.dormant {
					t.Errorf("%s started even though its session is hidden", p.ID)
				}
				if p.agent == nil || p.agent.Kind != kind {
					t.Errorf("%s restored agent = %+v, want %q", p.ID, p.agent, kind)
				}
				if sp := p.saved(); !sp.Agent || sp.AgentKind != string(kind) {
					t.Errorf("%s saved agent = %v/%q, want true/%q", p.ID, sp.Agent, sp.AgentKind, kind)
				}
			}
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("restored pane %s not found", id)
		}
	}
}

func TestSleepingSweetPigPaneKeepsSidebarIconKind(t *testing.T) {
	home := isolateIconTestEnv(t)
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	resume := []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/sweet-pig/bin/sweet-pig' --session 's1'"}
	p := &pane{
		ID: "p", initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
		command: resume, restoreCommand: resume, baseRestore: resume, lastAgentRestore: resume,
		agent: &agentDetection{Kind: agentSweetPig, SessionID: "s1", Resume: resume}, sawAgent: true,
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	w.Projects = []*project{{ID: "pr", Dir: p.initialDir, Sessions: []*session{s}}}
	w.SelectedSession = "shown"
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaim did not sleep the hidden Sweet pig pane")
	}
	if !p.dormant {
		t.Fatal("pane stayed awake after reclaim")
	}
	if got := s.agent(); got == nil || got.Kind != agentSweetPig {
		t.Fatalf("session icon agent after reclaim = %+v, want sweet-pig", got)
	}
	if sp := p.saved(); !sp.Agent || sp.AgentKind != string(agentSweetPig) {
		t.Fatalf("saved pane after reclaim = agent %v kind %q, want true/sweet-pig", sp.Agent, sp.AgentKind)
	}
	_ = home
}

func TestStoredSessionAgentKindForIdleRows(t *testing.T) {
	cases := []struct {
		name string
		rec  storedSession
		want agentKind
	}{
		{
			name: "saved kind",
			rec:  storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "p", AgentKind: "sweet-go"}}}},
			want: agentSweetGo,
		},
		{
			name: "command fallback",
			rec: storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{
				ID: "p", Command: []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/sweet-pig/bin/sweet-pig' --continue"},
			}}}},
			want: agentSweetPig,
		},
		{
			name: "sweet app",
			rec:  storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "p", SweetApp: true}}}},
			want: agentSweet,
		},
		{
			name: "plain terminal",
			rec:  storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "p", Command: []string{"/bin/sh"}}}}},
			want: "",
		},
	}
	for _, tc := range cases {
		if got := storedSessionAgentKind(tc.rec); got != tc.want {
			t.Errorf("%s: storedSessionAgentKind = %q, want %q", tc.name, got, tc.want)
		}
	}
}
