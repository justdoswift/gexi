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
	t.Setenv("SWEET_BOLT_HOME", "")
	t.Setenv("SWEET_BOLT_BIN", "")
	t.Setenv("SWEET_BIN", "")
	return home
}

func TestRestoredDormantPanesKeepPiBoltAgentKind(t *testing.T) {
	home := isolateIconTestEnv(t)
	dir := t.TempDir()
	boltCmd := []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/sweet-bolt/bin/sweet-bolt' --continue"}
	state := workspaceState{
		SelectedSession: "shown",
		Projects: []savedProject{{ID: "p1", Dir: dir, Sessions: []savedSession{
			{ID: "shown", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "shown-pane", Command: []string{"/bin/sh"}, WorkingDirectory: dir}}},
			{ID: "bolt", Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "bolt-pane", Command: boltCmd, WorkingDirectory: dir, Agent: true}}},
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
	seen := false
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			for _, p := range s.Root.panes() {
				if p.ID != "bolt-pane" {
					continue
				}
				seen = true
				if !p.dormant {
					t.Errorf("bolt pane started even though its session is hidden")
				}
				if p.agent == nil || p.agent.Kind != agentSweetBolt {
					t.Errorf("bolt restored agent = %+v, want sweet-bolt", p.agent)
				}
				if sp := p.saved(); !sp.Agent || sp.AgentKind != string(agentSweetBolt) {
					t.Errorf("bolt saved agent = %v/%q, want true/%q", sp.Agent, sp.AgentKind, agentSweetBolt)
				}
			}
		}
	}
	if !seen {
		t.Error("restored bolt pane not found")
	}
}

func TestSleepingPiBoltPaneKeepsSidebarIconKind(t *testing.T) {
	isolateIconTestEnv(t)
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	resume := []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/sweet-bolt/bin/sweet-bolt' --session 's1'"}
	p := &pane{
		ID: "p", initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
		command: resume, restoreCommand: resume, baseRestore: resume, lastAgentRestore: resume,
		agent: &agentDetection{Kind: agentSweetBolt, SessionID: "s1", Resume: resume}, sawAgent: true,
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	w.Projects = []*project{{ID: "pr", Dir: p.initialDir, Sessions: []*session{s}}}
	w.SelectedSession = "shown"
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaim did not sleep the hidden Pi-Bolt pane")
	}
	if !p.dormant {
		t.Fatal("pane stayed awake after reclaim")
	}
	if got := s.agent(); got == nil || got.Kind != agentSweetBolt {
		t.Fatalf("session icon agent after reclaim = %+v, want sweet-bolt", got)
	}
	if sp := p.saved(); !sp.Agent || sp.AgentKind != string(agentSweetBolt) {
		t.Fatalf("saved pane after reclaim = agent %v kind %q, want true/sweet-bolt", sp.Agent, sp.AgentKind)
	}
}

func TestStoredSessionAgentKindForIdleRows(t *testing.T) {
	cases := []struct {
		name string
		rec  storedSession
		want agentKind
	}{
		{
			name: "saved kind",
			rec:  storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{ID: "p", AgentKind: "sweet-bolt"}}}},
			want: agentSweetBolt,
		},
		{
			name: "command fallback",
			rec: storedSession{Session: savedSession{Root: savedNode{Type: "leaf", Pane: &savedPane{
				ID: "p", Command: []string{"/bin/zsh", "-lc", "'/Users/me/.local/share/sweet-bolt/bin/sweet-bolt' --continue"},
			}}}},
			want: agentSweetBolt,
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
