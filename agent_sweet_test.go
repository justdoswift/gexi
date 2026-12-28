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
	t.Setenv("SWEET_BLOOD_BIN", "")
	return home
}

func TestSweetKind(t *testing.T) {
	isolateSweet(t)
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

func TestAgentKindsOnlySweetAgents(t *testing.T) {
	got := agentKinds()
	want := []agentKind{agentSweet, agentSweetPig, agentSweetGo, agentSweetBolt, agentSweetBlood}
	if !slices.Equal(got, want) {
		t.Fatalf("agentKinds() = %v, want %v", got, want)
	}
	if agentSweetPig.name() != "sweet-pig" {
		t.Fatalf("sweet-pig name = %q", agentSweetPig.name())
	}
	if agentSweetGo.name() != "sweet-go" {
		t.Fatalf("sweet-go name = %q", agentSweetGo.name())
	}
	if agentSweetBolt.name() != "sweet-bolt" {
		t.Fatalf("sweet-bolt name = %q", agentSweetBolt.name())
	}
	if agentSweetBlood.name() != "sweet-blood" {
		t.Fatalf("sweet-blood name = %q", agentSweetBlood.name())
	}
}

func TestSweetPigKind(t *testing.T) {
	home := isolateSweet(t)
	t.Setenv("SWEET_PIG_BIN", "")
	if k := agentNamed("sweet-pig"); k != agentSweetPig {
		t.Fatalf("agentNamed(sweet-pig) = %q, want sweet-pig", k)
	}
	wrapper := filepath.Join(home, ".local", "share", "sweet-pig", "bin", "sweet-pig")
	writeExecutable(t, wrapper)
	if got := sweetPigExecutable(); got != wrapper {
		t.Fatalf("sweetPigExecutable() = %q, want %q", got, wrapper)
	}
	launch := agentSweetPig.launch()
	if len(launch) < 3 || !strings.Contains(launch[2], "sweet-pig") {
		t.Fatalf("launch = %v, want sweet-pig", launch)
	}
	if !paneRunsAgent(shellCommand("sweet-pig")) || !paneRunsSweet(shellCommand("sweet-pig")) {
		t.Fatal("sweet-pig is not treated as a Sweet agent")
	}
	fresh := resolveAgentCommand(shellCommand("sweet-pig"))
	if len(fresh.launch) < 3 || !strings.Contains(fresh.launch[2], "sweet-pig") {
		t.Fatalf("launch = %q, want sweet-pig", fresh.launch)
	}
	if len(fresh.restore) < 3 || !strings.HasSuffix(fresh.restore[2], " --continue") {
		t.Fatalf("restore = %q, want sweet-pig --continue", fresh.restore)
	}
	if !strings.Contains(fresh.restore[2], "sweet-pig") {
		t.Fatalf("restore = %q, want sweet-pig launcher", fresh.restore)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 2, path: "/usr/local/bin/pig", args: []string{"pig", "--mode", "rpc"}},
		{pid: 1, path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-pig", "bin", "pig-sweet"), "--no-harness"}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetPig {
		t.Fatalf("detection = %+v, want sweet-pig", det)
	}
	if agentMenuIcon(agentSweetPig) == nil {
		t.Fatal("the new-session menu has no mark for sweet-pig")
	}
	if src := agentLogoSource(agentSweetPig, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweet-pig has no logo for the pane header")
	}
}

func TestSweetGoKind(t *testing.T) {
	home := isolateSweet(t)
	t.Setenv("SWEET_GO_BIN", "")
	if k := agentNamed("sweet-go"); k != agentSweetGo {
		t.Fatalf("agentNamed(sweet-go) = %q, want sweet-go", k)
	}
	wrapper := filepath.Join(home, ".local", "bin", "sweet-go")
	writeExecutable(t, wrapper)
	if got := sweetGoExecutable(); got != wrapper {
		t.Fatalf("sweetGoExecutable() = %q, want %q", got, wrapper)
	}
	launch := agentSweetGo.launch()
	if len(launch) < 3 || !strings.Contains(launch[2], "sweet-go") {
		t.Fatalf("launch = %v, want sweet-go", launch)
	}
	if !paneRunsAgent(shellCommand("sweet-go")) || !paneRunsSweet(shellCommand("sweet-go")) {
		t.Fatal("sweet-go is not treated as a Sweet agent")
	}
	fresh := resolveAgentCommand(shellCommand("sweet-go"))
	if len(fresh.launch) < 3 || !strings.Contains(fresh.launch[2], "sweet-go") {
		t.Fatalf("launch = %q, want sweet-go", fresh.launch)
	}
	if len(fresh.restore) < 3 || !strings.HasSuffix(fresh.restore[2], " --continue") {
		t.Fatalf("restore = %q, want sweet-go --continue", fresh.restore)
	}
	if !strings.Contains(fresh.restore[2], "sweet-go") {
		t.Fatalf("restore = %q, want sweet-go launcher", fresh.restore)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 2, path: "/usr/local/bin/pig", args: []string{"pig", "--mode", "rpc"}},
		{pid: 1, path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-go", "bin", "sweet-go"), "--no-harness"}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetGo {
		t.Fatalf("detection = %+v, want sweet-go", det)
	}
	if agentMenuIcon(agentSweetGo) == nil {
		t.Fatal("the new-session menu has no mark for sweet-go")
	}
	if src := agentLogoSource(agentSweetGo, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweet-go has no logo for the pane header")
	}
}

func TestSweetBoltKind(t *testing.T) {
	home := isolateSweet(t)
	t.Setenv("SWEET_BOLT_BIN", "")
	if k := agentNamed("sweet-bolt"); k != agentSweetBolt {
		t.Fatalf("agentNamed(sweet-bolt) = %q, want sweet-bolt", k)
	}
	wrapper := filepath.Join(home, ".local", "bin", "sweet-bolt")
	writeExecutable(t, wrapper)
	if got := sweetBoltExecutable(); got != wrapper {
		t.Fatalf("sweetBoltExecutable() = %q, want %q", got, wrapper)
	}
	launch := agentSweetBolt.launch()
	if len(launch) < 3 || !strings.Contains(launch[2], "sweet-bolt") {
		t.Fatalf("launch = %v, want sweet-bolt", launch)
	}
	if !paneRunsAgent(shellCommand("sweet-bolt")) || !paneRunsSweet(shellCommand("sweet-bolt")) {
		t.Fatal("sweet-bolt is not treated as a Sweet agent")
	}
	fresh := resolveAgentCommand(shellCommand("sweet-bolt"))
	if len(fresh.launch) < 3 || !strings.Contains(fresh.launch[2], "sweet-bolt") {
		t.Fatalf("launch = %q, want sweet-bolt", fresh.launch)
	}
	if len(fresh.restore) < 3 || !strings.HasSuffix(fresh.restore[2], " --continue") {
		t.Fatalf("restore = %q, want sweet-bolt --continue", fresh.restore)
	}
	if !strings.Contains(fresh.restore[2], "sweet-bolt") {
		t.Fatalf("restore = %q, want sweet-bolt launcher", fresh.restore)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 2, path: "/usr/local/bin/pi", args: []string{"pi", "--mode", "rpc"}},
		{pid: 1, path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-bolt", "pi-bolt", "pi")}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetBolt {
		t.Fatalf("detection = %+v, want sweet-bolt", det)
	}
	if got := kindOf(processSnapshot{path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-bolt", "pi-bolt", "pi")}}); got != agentSweetBolt {
		t.Fatalf("kindOf(sweet-bolt args) = %q, want sweet-bolt", got)
	}
	if got := resourceAgentDisplay(agentSweetBolt.name(), "pi"); got != "sweet-bolt" {
		t.Fatalf("resourceAgentDisplay(sweet-bolt) = %q", got)
	}
	if agentMenuIcon(agentSweetBolt) == nil {
		t.Fatal("the new-session menu has no mark for sweet-bolt")
	}
	if src := agentLogoSource(agentSweetBolt, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweet-bolt has no logo for the pane header")
	}
}

func TestSweetBloodKind(t *testing.T) {
	home := isolateSweet(t)
	if k := agentNamed("sweet-blood"); k != agentSweetBlood {
		t.Fatalf("agentNamed(sweet-blood) = %q, want sweet-blood", k)
	}
	wrapper := filepath.Join(home, ".local", "bin", "sweet-blood")
	writeExecutable(t, wrapper)
	if got := sweetBloodExecutable(); got != wrapper {
		t.Fatalf("sweetBloodExecutable() = %q, want %q", got, wrapper)
	}
	launch := agentSweetBlood.launch()
	if len(launch) < 3 || !strings.Contains(launch[2], "sweet-blood") {
		t.Fatalf("launch = %v, want sweet-blood", launch)
	}
	if !paneRunsAgent(shellCommand("sweet-blood")) || !paneRunsSweet(shellCommand("sweet-blood")) {
		t.Fatal("sweet-blood is not treated as a Sweet agent")
	}
	fresh := resolveAgentCommand(shellCommand("sweet-blood"))
	if len(fresh.launch) < 3 || !strings.Contains(fresh.launch[2], "sweet-blood") {
		t.Fatalf("launch = %q, want sweet-blood", fresh.launch)
	}
	if len(fresh.restore) < 3 || !strings.HasSuffix(fresh.restore[2], " --continue") {
		t.Fatalf("restore = %q, want sweet-blood --continue", fresh.restore)
	}
	if !strings.Contains(fresh.restore[2], "sweet-blood") {
		t.Fatalf("restore = %q, want sweet-blood launcher", fresh.restore)
	}
	det := detectAgentInCandidates([]processSnapshot{
		{pid: 2, path: "/usr/local/bin/pi-blood", args: []string{"pi-blood", "--mode", "rpc"}},
		{pid: 1, path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-blood", "bin", "pi-blood-harness"), "--no-harness"}},
	}, "/tmp")
	if det == nil || det.Kind != agentSweetBlood {
		t.Fatalf("detection = %+v, want sweet-blood", det)
	}
	if got := kindOf(processSnapshot{path: "/usr/local/bin/sweet", args: []string{"sweet", "--pi", filepath.Join(home, ".local", "share", "sweet-blood", "bin", "pi-blood-harness"), "--no-harness"}}); got != agentSweetBlood {
		t.Fatalf("kindOf(sweet-blood args) = %q, want sweet-blood", got)
	}
	if got := resourceAgentDisplay(agentSweetBlood.name(), "pi"); got != "sweet-blood" {
		t.Fatalf("resourceAgentDisplay(sweet-blood) = %q", got)
	}
	if agentMenuIcon(agentSweetBlood) == nil {
		t.Fatal("the new-session menu has no mark for sweet-blood")
	}
	if src := agentLogoSource(agentSweetBlood, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("sweet-blood has no logo for the pane header")
	}
}

func TestSweetMarkIsBrandIcon(t *testing.T) {
	raw, err := iconFiles.ReadFile("icons/sweet.png")
	if err != nil {
		t.Fatalf("the Sweet brand icon is missing: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("the Sweet brand icon is empty")
	}
	if agentMenuIcon(agentSweet) == nil {
		t.Fatal("the new-session menu has no mark for Sweet")
	}
	if src := agentLogoSource(agentSweet, themeTokens(&ui.Theme{})); src == nil {
		t.Fatal("Sweet has no logo for the pane header")
	}
}

func TestSweetResume(t *testing.T) {
	isolateSweet(t)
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

// Sweet is installed and updated on its own; Gexi launches the installed
// path, and the agent detection still has to recognise it by name.
func TestSweetCommandFromInstalledPath(t *testing.T) {
	path := "/Users/x/.local/share/sweet/versions/0.0.1/bin/sweet"
	if got := agentCommandName(shellQuote(path)); got != "sweet" {
		t.Fatalf("agentCommandName = %q, want sweet", got)
	}
	if !paneRunsAgent(shellCommand(shellQuote(path))) {
		t.Fatal("an installed sweet path is not treated as an agent")
	}
	resolved := resolveAgentCommand(shellCommand(shellQuote(path)))
	if !strings.HasSuffix(resolved.restore[2], " --continue") {
		t.Fatalf("restore = %q", resolved.restore[2])
	}
	if !strings.Contains(resolved.launch[2], path) {
		t.Fatalf("launch = %q", resolved.launch[2])
	}
}

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestSweetFindsStandaloneInstall(t *testing.T) {
	home := isolateSweet(t)
	root := filepath.Join(home, ".local", "share", "sweet")
	bin := filepath.Join(root, "versions", "0.1.0", "bin", "sweet")
	writeExecutable(t, bin)
	if err := os.Symlink(filepath.Join("versions", "0.1.0"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "current", "bin", "sweet")
	if got := sweetExecutable(); got != want {
		t.Fatalf("sweetExecutable = %q, want %q", got, want)
	}
	launch := agentSweet.launch()
	if !strings.Contains(launch[2], shellQuote(want)) {
		t.Errorf("launch = %q, want installed sweet %q", launch[2], want)
	}

	// ~/.local/bin is the launcher symlink from install.sh, and works even
	// when that directory is not in a GUI app's PATH.
	home2 := t.TempDir()
	t.Setenv("HOME", home2)
	link := filepath.Join(home2, ".local", "bin", "sweet")
	writeExecutable(t, link)
	if got := sweetExecutable(); got != link {
		t.Errorf("sweetExecutable with only ~/.local/bin = %q, want %q", got, link)
	}

	// An explicit SWEET_BIN wins, and SWEET_INSTALL_ROOT keeps tests and
	// custom installs away from the home directory.
	t.Setenv("SWEET_BIN", "/opt/sweet/bin/sweet")
	if got := sweetExecutable(); got != "/opt/sweet/bin/sweet" {
		t.Errorf("SWEET_BIN override = %q", got)
	}
	t.Setenv("SWEET_BIN", "")
	custom := t.TempDir()
	t.Setenv("SWEET_INSTALL_ROOT", custom)
	if got := sweetExecutable(); got != "sweet" {
		t.Errorf("empty install root = %q, want bare PATH lookup", got)
	}
}
func TestDetectAgentPrefersSweetOverItsPiChild(t *testing.T) {
	isolateSweet(t)
	// The kernel's process table can list the Pi child before its Sweet
	// parent; detection still has to choose Sweet.
	candidates := []processSnapshot{
		{pid: 200, path: "/Users/x/.local/share/sweet/versions/0.0.1/bin/pi", args: []string{"/Users/x/.local/share/sweet/versions/0.0.1/bin/pi", "--mode", "rpc"}},
		{pid: 100, path: "/Users/x/.local/share/sweet/versions/0.0.1/bin/sweet", args: []string{"sweet"}},
	}
	det := detectAgentInCandidates(candidates, "/tmp")
	if det == nil || det.Kind != agentSweet {
		t.Fatalf("detection = %+v, want Sweet", det)
	}
	if len(det.Resume) < 3 || det.Resume[2] != "sweet --continue" {
		t.Errorf("resume = %q, want sweet --continue", det.Resume)
	}
}

func TestSweetResumeBySession(t *testing.T) {
	isolateSweet(t)
	resume := agentSweet.resume("abc123")
	if len(resume) < 3 || resume[2] != "sweet --session "+shellQuote("abc123") {
		t.Fatalf("resume = %q", resume)
	}
	det := agentFromResume(shellCommand("sweet --session abc123"))
	if det == nil || det.Kind != agentSweet || det.SessionID != "abc123" {
		t.Fatalf("agentFromResume = %+v", det)
	}
	resolved := resolveAgentCommand(shellCommand("sweet --session abc123"))
	if resolved.restore[2] != "sweet --session abc123" {
		t.Errorf("restore = %q, should not append --continue", resolved.restore[2])
	}
	if !paneRunsAgent(shellCommand("sweet --session abc123")) {
		t.Error("sweet --session is not treated as an agent")
	}
}
