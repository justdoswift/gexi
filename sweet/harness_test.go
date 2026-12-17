package sweet

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallHarnessIsStable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_HARNESS_DIR", dir)

	paths, err := InstallHarness()
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no harness extensions were written")
	}
	first := paths[0]
	if filepath.Dir(first) != filepath.Join(dir, "extensions") {
		t.Fatalf("extension written to %q, want under %q", first, dir)
	}
	foundHarness := false
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `registerCommand("harness"`) {
			foundHarness = true
		}
	}
	if !foundHarness {
		t.Fatalf("the harness skeleton extension was not written: %v", paths)
	}

	// A second install leaves an unchanged file alone, so Pi's watcher does
	// not see a reload on every launch.
	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallHarness(); err != nil {
		t.Fatal(err)
	}
	again, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if !again.ModTime().Equal(info.ModTime()) {
		t.Fatal("an unchanged harness extension was rewritten")
	}

	args := HarnessArgs()
	if len(args) != len(paths)*2 {
		t.Fatalf("HarnessArgs = %v, want one -e per extension", args)
	}
	if args[0] != "-e" || args[1] != first {
		t.Fatalf("HarnessArgs = %v, want -e %s first", args, first)
	}
}

// TestHarnessLoadsInRealPi is the smoke test to run after a Pi update: Pi
// starts with sweet's embedded extensions in an isolated agent directory
// (never the user's own), and the harness command shows up in its command
// list. A Pi release that breaks the extension API fails here first.
func TestHarnessLoadsInRealPi(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	agentDir := t.TempDir() // isolated: never the real ~/.pi/agent
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	dir := t.TempDir()

	harnessCommands := func(args []string) map[string]string {
		t.Helper()
		client, err := Start(Config{Pi: piPath, Args: args, Dir: dir, Env: env})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := client.Call(ctx, map[string]any{"type": "get_commands"})
		if err != nil {
			t.Fatalf("get_commands: %v", err)
		}
		if !resp.Success {
			t.Fatalf("get_commands failed: %s", resp.Error)
		}
		var data struct {
			Commands []struct {
				Name   string `json:"name"`
				Source string `json:"source"`
			} `json:"commands"`
		}
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			t.Fatal(err)
		}
		found := map[string]string{}
		for _, cmd := range data.Commands {
			found[cmd.Name] = cmd.Source
		}
		return found
	}

	withHarness := harnessCommands(append([]string{"--no-session"}, HarnessArgs()...))
	if src, ok := withHarness["harness"]; !ok || src != "extension" {
		t.Fatalf("harness command = %q (present %v), want source extension", src, ok)
	}

	// Without the harness flag the same Pi has no harness command, so the
	// test is proving the extension loaded rather than a builtin.
	without := harnessCommands([]string{"--no-session"})
	if _, ok := without["harness"]; ok {
		t.Fatal("harness command exists without the harness extensions")
	}
}
