package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSweetKind(t *testing.T) {
	if k := agentNamed("sweet"); k != agentSweet {
		t.Errorf("agentNamed(sweet) = %q", k)
	}
	if agentSweet.name() != "Sweet" {
		t.Errorf("name = %q", agentSweet.name())
	}
	launch := agentSweet.launch()
	if len(launch) < 3 || launch[2] != "sweet" {
		t.Errorf("launch = %v", launch)
	}
	if kindOf(processSnapshot{path: "/usr/local/bin/sweet"}) != agentSweet {
		t.Error("a sweet process is not detected as Sweet")
	}
}

func TestSweetMarkIsLeaf(t *testing.T) {
	raw, err := iconFiles.ReadFile("icons/leaf.png")
	if err != nil {
		t.Fatalf("the leaf glyph is missing: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("the leaf glyph is empty")
	}
	if agentMenuIcon(agentSweet) == nil {
		t.Fatal("the new-session menu has no mark for Sweet")
	}
	if src := agentLogoSource(agentSweet, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("Sweet has no logo for the pane header")
	}
}

func TestSweetResume(t *testing.T) {
	fresh := resolveAgentCommand(shellCommand("sweet"))
	if fresh.launch[2] != "sweet" {
		t.Errorf("launch = %q, want a fresh conversation", fresh.launch[2])
	}
	if fresh.restore[2] != "sweet --continue" {
		t.Errorf("restore = %q, want --continue", fresh.restore[2])
	}
	for _, raw := range []string{"sweet --continue", "sweet -c"} {
		resolved := resolveAgentCommand(shellCommand(raw))
		if !slices.Equal(resolved.restore, resolved.launch) {
			t.Errorf("%s: restore = %q, want unchanged", raw, resolved.restore[2])
		}
	}
	// The pane is recognised as an agent so it gets the shell fallback and
	// the resume command.
	if !paneRunsAgent(shellCommand("sweet --continue")) {
		t.Error("sweet is not treated as an agent")
	}
	if !strings.HasPrefix(agentSweet.launch()[2], "sweet") {
		t.Error("sweet does not launch")
	}
}

// The bundled sweet lives in the app's Resources/bin; its path is quoted in
// the shell command, and the agent detection still has to recognise it.
func TestSweetCommandFromBundledPath(t *testing.T) {
	path := "/Applications/Gexi Dev.app/Contents/Resources/bin/sweet"
	if got := agentCommandName(shellQuote(path)); got != "sweet" {
		t.Fatalf("agentCommandName = %q, want sweet", got)
	}
	if !paneRunsAgent(shellCommand(shellQuote(path))) {
		t.Fatal("a bundled sweet path is not treated as an agent")
	}
	resolved := resolveAgentCommand(shellCommand(shellQuote(path)))
	if !strings.HasSuffix(resolved.restore[2], " --continue") {
		t.Fatalf("restore = %q", resolved.restore[2])
	}
	if !strings.Contains(resolved.launch[2], path) {
		t.Fatalf("launch = %q", resolved.launch[2])
	}
}
