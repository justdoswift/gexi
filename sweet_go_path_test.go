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
	dest := filepath.Join(tmp, "resources", piRustPlatformDir(), "bin", "sweet-go")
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

// TestSweetAppPiPathSweetGo selects the bundled sweet-go binary, falling back to
// a sweet-go beside the installed Sweet.
func TestSweetAppPiPathSweetGo(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	t.Setenv("GEXI_SWEET_GO", "")
	t.Setenv("SWEET_PI", "")
	bundled := filepath.Join(tmp, "resources", piRustPlatformDir(), "bin", "sweet-go")
	if err := os.MkdirAll(filepath.Dir(bundled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sweetAppPiPath(piVersionSweetGo); got != bundled {
		t.Fatalf("sweetAppPiPath(sweet-go) = %q, want %q", got, bundled)
	}

	root := filepath.Join(tmp, "root")
	bin := filepath.Join(root, "versions", "1.0.0", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sweet", "sweet-go"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("versions", "1.0.0"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_INSTALL_ROOT", root)
	if err := os.RemoveAll(filepath.Join(tmp, "resources")); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "current", "bin", "sweet-go")
	if got := sweetAppPiPath(piVersionSweetGo); got != want {
		t.Fatalf("sweetAppPiPath(sweet-go) = %q, want %q", got, want)
	}
}

// TestLoadSettingsMigratesRuntime: old saved runtimes (pi, pi-rust, fx, justgo)
// and unknown values all load as sweet-go.
func TestLoadSettingsMigratesRuntime(t *testing.T) {
	for _, version := range []string{"pi", "pi-rust", "fx", "justgo", "bogus", ""} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		dir := supportDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := `{"piVersion":"` + version + `"}`
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings().PiVersion; got != piVersionSweetGo {
			t.Fatalf("saved %q loaded as %q, want %q", version, got, piVersionSweetGo)
		}
	}
}
