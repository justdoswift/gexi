package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// isolateSweet keeps tests away from a real Sweet install and PATH state.
func isolateSweet(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SWEET_INSTALL_ROOT", "")
	t.Setenv("SWEET_BIN", "")
	t.Setenv("SWEET_BOLT_BIN", "")
	t.Setenv("SWEET_BOLT_HOME", "")
	t.Setenv("SWEET_BOLT_PI", "")
	return home
}

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestSweetBoltKind(t *testing.T) {
	isolateSweet(t)
	if k := agentNamed("sweet-bolt"); k != agentSweetBolt {
		t.Errorf("agentNamed(sweet-bolt) = %q", k)
	}
	if agentSweetBolt.name() != "Sweet CLI" {
		t.Errorf("name = %q", agentSweetBolt.name())
	}
	if agentSweet.name() != "Sweet" {
		t.Errorf("Sweet App name = %q", agentSweet.name())
	}
	launch := agentSweetBolt.launch()
	if len(launch) < 3 || launch[2] != "sweet-bolt" {
		t.Errorf("launch = %v", launch)
	}
	if kindOf(processSnapshot{path: "/usr/local/bin/sweet-bolt"}) != agentSweetBolt {
		t.Error("a sweet-bolt process is not detected as Pi-Bolt")
	}
	if kindOf(processSnapshot{path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", "/Users/me/.local/share/sweet-bolt/pi-bolt/pi"}}) != agentSweetBolt {
		t.Error("Sweet launched on the Pi-Bolt runtime is not detected as Pi-Bolt")
	}
}

func TestAgentKindsPiBoltAndSweetest(t *testing.T) {
	got := agentKinds()
	want := []agentKind{agentSweetBolt, agentSweetest}
	if !slices.Equal(got, want) {
		t.Fatalf("agentKinds() = %v, want %v", got, want)
	}
}

func TestSweetestKind(t *testing.T) {
	home := isolateSweet(t)
	if k := agentNamed("sweetest"); k != agentSweetest {
		t.Errorf("agentNamed(sweetest) = %q", k)
	}
	if agentSweetest.name() != "Sweetest" {
		t.Errorf("name = %q", agentSweetest.name())
	}
	bin := filepath.Join(home, ".local", "bin", "sweetest")
	writeExecutable(t, bin)
	launch := agentSweetest.launch()
	if len(launch) < 3 || !strings.Contains(launch[2], "sweetest") || !strings.Contains(launch[2], " tui") {
		t.Errorf("launch = %v, want sweetest tui", launch)
	}
	if !paneRunsAgent(launch) {
		t.Error("a sweetest pane is not treated as an agent")
	}
	if got := kindOf(processSnapshot{path: bin, args: []string{"sweetest", "tui"}}); got != agentSweetest {
		t.Errorf("kindOf(sweetest tui) = %q, want sweetest", got)
	}
	if got := kindOf(processSnapshot{path: "/usr/local/bin/sweetest"}); got != agentSweetest {
		t.Errorf("kindOf(sweetest) = %q, want sweetest", got)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 1, path: "/bin/zsh", args: []string{"zsh", "-lc", "sweetest tui"}},
		{pid: 2, path: bin, args: []string{"sweetest", "tui"}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetest {
		t.Fatalf("detection = %+v, want sweetest", det)
	}
	if got := strings.Join(agentSweetest.resume("abc"), "\x00"); !strings.Contains(got, "--session") || !strings.Contains(got, "abc") {
		t.Errorf("resume = %q, want --session abc", got)
	}
	if agentMenuIcon(agentSweetest) == nil {
		t.Fatal("the new-session menu has no mark for sweetest")
	}
	if src := agentLogoSource(agentSweetest, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweetest has no logo for the pane header")
	}
}

func TestSweetBoltLauncherInstalled(t *testing.T) {
	home := isolateSweet(t)
	wrapper := filepath.Join(home, ".local", "share", "sweet-bolt", "bin", "sweet-bolt")
	writeExecutable(t, wrapper)
	if got := sweetBoltExecutable(); got != wrapper {
		t.Fatalf("sweetBoltExecutable() = %q, want %q", got, wrapper)
	}
	if !paneRunsAgent(shellCommand(wrapper)) || !paneRunsSweet(shellCommand(wrapper)) {
		t.Fatal("sweet-bolt is not treated as a Sweet agent")
	}
	fresh := resolveAgentCommand(shellCommand("sweet-bolt"))
	if len(fresh.launch) < 3 || !strings.Contains(fresh.launch[2], "sweet-bolt") {
		t.Fatalf("launch = %q, want sweet-bolt", fresh.launch)
	}
	if len(fresh.restore) < 3 || !strings.HasSuffix(fresh.restore[2], " --continue") {
		t.Fatalf("restore = %q, want sweet-bolt --continue", fresh.restore)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 2, path: "/usr/local/bin/pi", args: []string{"pi", "--mode", "rpc"}},
		{pid: 1, path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-bolt", "pi-bolt", "pi")}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetBolt {
		t.Fatalf("detection = %+v, want sweet-bolt", det)
	}
	if agentMenuIcon(agentSweetBolt) == nil {
		t.Fatal("the new-session menu has no mark for sweet-bolt")
	}
	if src := agentLogoSource(agentSweetBolt, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweet-bolt has no logo for the pane header")
	}
}

func TestSweetMarkIsBrandIcon(t *testing.T) {
	if agentMenuIcon(agentSweet) == nil {
		t.Fatal("the new-session menu has no mark for Sweet App")
	}
	if src := agentLogoSource(agentSweet, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("Sweet App has no logo")
	}
}

func TestSweetExecutableStandalone(t *testing.T) {
	home := isolateSweet(t)
	bin := filepath.Join(home, ".local", "bin", "sweet")
	writeExecutable(t, bin)
	if got := sweetExecutable(); got != bin {
		t.Fatalf("sweetExecutable() = %q, want %q", got, bin)
	}
}

func TestSweetBoltResumeBySession(t *testing.T) {
	isolateSweet(t)
	got := strings.Join(agentSweetBolt.resume("abc"), "\x00")
	want := strings.Join(shellCommand("sweet-bolt --session 'abc'"), "\x00")
	if got != want {
		t.Fatalf("resume = %q, want %q", got, want)
	}
}
