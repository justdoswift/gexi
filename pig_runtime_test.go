package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSweetAppLaunchSpecDefaultsToBolt(t *testing.T) {
	boltHome := t.TempDir()
	boltPi := filepath.Join(boltHome, "pi-bolt", "pi")
	if err := os.MkdirAll(filepath.Dir(boltPi), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boltPi, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	harness := filepath.Join(boltHome, "harness", "extensions")
	if err := os.MkdirAll(harness, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(harness, "sweet-harness.ts"), []byte("// x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sweet App uses the canonical sweet-bolt harness dir, not this override.
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_BOLT_HOME", boltHome)
	t.Setenv("SWEET_PI", "/tmp/should-not-be-used")
	t.Setenv("GEXI_SWEET_RUNTIME", "")
	t.Setenv("GEXI_PIG_PATH", "/tmp/should-not-be-used")
	t.Setenv("GEXI_PIG_EXTENSIONS", "/tmp/nope")

	path, args := sweetAppLaunchSpec("sid-1", "")
	if path != boltPi {
		t.Fatalf("default path = %q, want %q", path, boltPi)
	}
	if len(args) < 2 || args[0] != "--mode" || args[1] != "rpc" {
		t.Fatalf("default args = %q", args)
	}
	if !slices.Contains(args, filepath.Join(harness, "sweet-harness.ts")) {
		t.Fatalf("default args missing TS harness: %q", args)
	}
	if !slices.Contains(args, "--session-id") {
		t.Fatalf("default args missing --session-id: %q", args)
	}
	if slices.Contains(args, "/tmp/nope") || slices.Contains(args, "-e") && slices.Contains(args, "/tmp/nope") {
		t.Fatalf("default args leaked pig extensions: %q", args)
	}
}

func TestSweetAppLaunchSpecExplicitPi(t *testing.T) {
	harness := t.TempDir()
	t.Setenv("SWEET_HARNESS_DIR", harness)
	t.Setenv("SWEET_PI", "/tmp/fake-pi")
	t.Setenv("GEXI_SWEET_RUNTIME", "pi")

	path, args := sweetAppLaunchSpec("sid-pi", "")
	if path != "/tmp/fake-pi" {
		t.Fatalf("explicit pi path = %q, want /tmp/fake-pi", path)
	}
	if len(args) < 2 || args[0] != "--mode" || args[1] != "rpc" {
		t.Fatalf("explicit pi args = %q", args)
	}
}

func TestSweetAppLaunchSpecFallsBackToPiWithoutBolt(t *testing.T) {
	harness := t.TempDir()
	t.Setenv("SWEET_HARNESS_DIR", harness)
	t.Setenv("SWEET_BOLT_HOME", t.TempDir())
	t.Setenv("SWEET_BOLT_PI", "")
	t.Setenv("SWEET_PI", "/tmp/bundled-pi")
	t.Setenv("GEXI_SWEET_RUNTIME", "")

	path, args := sweetAppLaunchSpec("sid-fallback", "")
	if path != "/tmp/bundled-pi" {
		t.Fatalf("fallback path = %q, want /tmp/bundled-pi", path)
	}
	if len(args) < 2 || args[0] != "--mode" || args[1] != "rpc" {
		t.Fatalf("fallback args = %q", args)
	}
}

func TestSweetAppLaunchSpecPigOptIn(t *testing.T) {
	ext1 := t.TempDir()
	ext2 := t.TempDir()
	t.Setenv("GEXI_SWEET_RUNTIME", "pig")
	t.Setenv("GEXI_PIG_PATH", "/tmp/fake-pig")
	t.Setenv("GEXI_PIG_EXTENSIONS", ext1+string(os.PathListSeparator)+ext2+string(os.PathListSeparator)+"/does/not/exist")
	t.Setenv("SWEET_PI", "/tmp/should-not-be-used")

	path, args := sweetAppLaunchSpec("sid-2", "")
	if path != "/tmp/fake-pig" {
		t.Fatalf("pig path = %q", path)
	}
	want := []string{"--mode", "rpc", "-e", ext1, "-e", ext2, "--session-id", "sid-2"}
	if !slices.Equal(args, want) {
		t.Fatalf("pig args = %q, want %q", args, want)
	}
}

func TestSweetAppPigDefaultsUseIsolatedDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := filepath.Join(home, ".local", "share", "sweet-pig")
	if err := os.MkdirAll(filepath.Join(base, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	pig := filepath.Join(base, "bin", "pig")
	if err := os.WriteFile(pig, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ext1 := filepath.Join(base, "extensions", "sweet-harness")
	ext2 := filepath.Join(base, "extensions", "pi-subagents")
	if err := os.MkdirAll(ext1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ext2, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEXI_SWEET_RUNTIME", "pig")
	t.Setenv("GEXI_PIG_PATH", "")
	t.Setenv("GEXI_PIG_EXTENSIONS", "")
	t.Setenv("PIG_HOME", "")
	t.Setenv("PIG_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")

	path, args := sweetAppLaunchSpec("sid-3", "")
	if path != pig {
		t.Fatalf("default pig path = %q, want %q", path, pig)
	}
	want := []string{"--mode", "rpc", "-e", ext1, "-e", ext2, "--session-id", "sid-3"}
	if !slices.Equal(args, want) {
		t.Fatalf("default pig args = %q, want %q", args, want)
	}
	if got, want := sweetAppAgentDir(), filepath.Join(base, "home", "agent"); got != want {
		t.Fatalf("sweetAppAgentDir() = %q, want %q", got, want)
	}
}

func TestWithPigEnvDefaultsRespectsExplicitValues(t *testing.T) {
	out := withPigEnvDefaults([]string{"PIG_HOME=/custom/pig"})
	if got := envListValue(out, "PIG_HOME"); got != "/custom/pig" {
		t.Errorf("PIG_HOME = %q, want /custom/pig", got)
	}
	if got := envListValue(out, "PIG_CODING_AGENT_DIR"); got != "/custom/pig/agent" {
		t.Errorf("PIG_CODING_AGENT_DIR = %q", got)
	}
	if got := envListValue(out, "PI_CODING_AGENT_DIR"); got != "/custom/pig/agent" {
		t.Errorf("PI_CODING_AGENT_DIR = %q", got)
	}
	out2 := withPigEnvDefaults([]string{"PIG_CODING_AGENT_DIR=/agent2", "PI_CODING_AGENT_DIR=/pi-agent2"})
	if got := envListValue(out2, "PIG_CODING_AGENT_DIR"); got != "/agent2" {
		t.Errorf("explicit PIG_CODING_AGENT_DIR = %q", got)
	}
	if got := envListValue(out2, "PI_CODING_AGENT_DIR"); got != "/pi-agent2" {
		t.Errorf("explicit PI_CODING_AGENT_DIR = %q", got)
	}
}

func TestSweetAppAgentDirDefaultsToPi(t *testing.T) {
	t.Setenv("GEXI_SWEET_RUNTIME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "/tmp/pi-agent-dir")
	if got := sweetAppAgentDir(); got != "/tmp/pi-agent-dir" {
		t.Fatalf("sweetAppAgentDir() = %q, want pi agent dir", got)
	}
}
