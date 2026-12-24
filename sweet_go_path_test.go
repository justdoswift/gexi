package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestBundledSweetGoPath finds the sweet-go binary shipped inside the app,
// and the dev-tree copy.
func TestBundledSweetGoPath(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	t.Setenv("GEXI_SWEET_GO", "")
	dest := filepath.Join(tmp, "resources", resourcePlatformDir(), "bin", "sweet-go")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := bundledSweetGoPath(); got != dest {
		t.Fatalf("bundledSweetGoPath = %q, want %q", got, dest)
	}
}

// TestBundledSweetGoPathOverride honors GEXI_SWEET_GO, which lets a development
// build point at a freshly compiled sweet-go.
func TestBundledSweetGoPathOverride(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	bin := filepath.Join(tmp, "sweet-go")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEXI_SWEET_GO", bin)
	if got := bundledSweetGoPath(); got != bin {
		t.Fatalf("bundledSweetGoPath = %q, want %q", got, bin)
	}
}

// TestSweetGoPath selects SWEET_PI when set, else the bundled sweet-go.
func TestSweetGoPath(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	t.Setenv("GEXI_SWEET_GO", "")
	t.Setenv("SWEET_PI", "")
	bundled := filepath.Join(tmp, "resources", resourcePlatformDir(), "bin", "sweet-go")
	if err := os.MkdirAll(filepath.Dir(bundled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sweetGoPath(); got != bundled {
		t.Fatalf("sweetGoPath() = %q, want %q", got, bundled)
	}
	override := filepath.Join(tmp, "override")
	if err := os.WriteFile(override, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_PI", override)
	if got := sweetGoPath(); got != override {
		t.Fatalf("sweetGoPath() with SWEET_PI = %q, want %q", got, override)
	}
}
