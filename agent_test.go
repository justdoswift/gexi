package main

import (
	"strings"
	"testing"
)

func TestAgentLaunch(t *testing.T) {
	isolateSweet(t)
	got := strings.Join(agentSweetBolt.launch(), "\x00")
	want := strings.Join(shellCommand("sweet-bolt"), "\x00")
	if got != want {
		t.Fatalf("sweet-bolt launch = %q, want %q", got, want)
	}
	if unknown := agentKind("unknown").launch(); unknown != nil {
		t.Fatalf("unknown agent launch = %v, want nil", unknown)
	}
}

func TestPaneRunsAgent(t *testing.T) {
	cases := []struct {
		command []string
		want    bool
	}{
		{shellCommand("sweet-bolt --resume 11111111-1111-4111-8111-111111111111"), true},
		{shellCommand("sweet-bolt --continue"), true},
		{[]string{"sweet-bolt"}, true},
		{shellCommand("npm test"), false},
		{[]string{"/bin/zsh", "-l"}, false},
	}
	for _, c := range cases {
		if got := paneRunsAgent(c.command); got != c.want {
			t.Errorf("paneRunsAgent(%v) = %v, want %v", c.command, got, c.want)
		}
	}
}

func TestAgentPaneFallsBackToShell(t *testing.T) {
	launch := withShellFallback(shellCommand("sweet-bolt --session abc"))
	raw, ok := rawCommand(launch)
	if !ok {
		t.Fatalf("fallback launch %v is not a shell command", launch)
	}
	want := "sweet-bolt --session abc ; exec " + shellQuote(loginShell()) + " -l"
	if raw != want {
		t.Fatalf("fallback raw = %q, want %q", raw, want)
	}
	if !paneRunsAgent(launch) {
		t.Fatalf("paneRunsAgent(%q) = false, want true", raw)
	}
	if got := withShellFallback([]string{"sweet-bolt"}); len(got) != 1 || got[0] != "sweet-bolt" {
		t.Fatalf("bare command = %v, want unchanged", got)
	}
}
