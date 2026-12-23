package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentNamedFx(t *testing.T) {
	for _, name := range []string{"fx", "FX", "fx-sweet"} {
		if got := agentNamed(name); got != agentFx {
			t.Errorf("agentNamed(%q) = %q, want %q", name, got, agentFx)
		}
	}
}

func TestAgentKindsDoesNotOfferFxDirectly(t *testing.T) {
	for _, k := range agentKinds() {
		if k == agentFx {
			t.Fatal("agentKinds() offers fx as a terminal agent; fx runs under Sweet's UI through the Agent setting")
		}
	}
	if agentFx.name() != "fx" {
		t.Fatalf("agentFx.name() = %q", agentFx.name())
	}
	if mark, ok := logoMarks["fx"]; !ok || mark.body == "" {
		t.Fatal("logoMarks has no fx mark")
	}
}

func TestFxLaunchUsesBundledOverride(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fx")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEXI_FX", bin)
	if got := bundledFxPath(); got != bin {
		t.Fatalf("bundledFxPath() = %q, want %q", got, bin)
	}
	if got, want := fxLaunchRaw(), shellQuote(bin); got != want {
		t.Fatalf("fxLaunchRaw() = %q, want %q", got, want)
	}
	if got, want := fxResumeCommand(), shellQuote(bin)+" -c"; got != want {
		t.Fatalf("fxResumeCommand() = %q, want %q", got, want)
	}
}

func TestFxLaunchFallsBackToPath(t *testing.T) {
	t.Setenv("GEXI_FX", "")
	// The test binary's working dir is the repo; make sure no dev bundle
	// answers so the fallback branch is exercised.
	t.Chdir(t.TempDir())
	if p := bundledFxPath(); p != "" {
		t.Skipf("found a system fx bundle at %q", p)
	}
	if got := fxLaunchRaw(); got != "fx" {
		t.Fatalf("fxLaunchRaw() fallback = %q, want fx", got)
	}
}

func TestDetectAgentFx(t *testing.T) {
	proc := processSnapshot{path: "/tmp/fx", args: []string{"fx"}}
	got := detectAgentInCandidates([]processSnapshot{proc}, t.TempDir())
	if got == nil || got.Kind != agentFx {
		t.Fatalf("detectAgentInCandidates(fx) = %#v", got)
	}
	if len(got.Resume) == 0 {
		t.Fatal("fx detection has no resume command")
	}
}
