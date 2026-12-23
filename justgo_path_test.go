package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBundledJustgoPath finds the justgo binary shipped inside the app, and
// the dev-tree copy, the way the pi-rust binary is found.
func TestBundledJustgoPath(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	t.Setenv("GEXI_JUSTGO", "")
	dest := filepath.Join(tmp, "resources", piRustPlatformDir(), "bin", "justgo")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := bundledJustgoPath(); got != dest {
		t.Fatalf("bundledJustgoPath = %q, want %q", got, dest)
	}
}

// TestBundledJustgoPathOverride honors GEXI_JUSTGO, which lets a development
// build point at a freshly compiled justgo.
func TestBundledJustgoPathOverride(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	bin := filepath.Join(tmp, "justgo")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEXI_JUSTGO", bin)
	if got := bundledJustgoPath(); got != bin {
		t.Fatalf("bundledJustgoPath = %q, want %q", got, bin)
	}
}

// TestSweetAppPiPathJustgo selects the bundled justgo binary, falling back to
// a justgo beside the installed Sweet.
func TestSweetAppPiPathJustgo(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	t.Setenv("GEXI_JUSTGO", "")
	t.Setenv("SWEET_PI", "")
	bundled := filepath.Join(tmp, "resources", piRustPlatformDir(), "bin", "justgo")
	if err := os.MkdirAll(filepath.Dir(bundled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sweetAppPiPath(piVersionJustgo); got != bundled {
		t.Fatalf("sweetAppPiPath(justgo) = %q, want %q", got, bundled)
	}

	root := filepath.Join(tmp, "root")
	bin := filepath.Join(root, "versions", "1.0.0", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sweet", "justgo"} {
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
	want := filepath.Join(root, "current", "bin", "justgo")
	if got := sweetAppPiPath(piVersionJustgo); got != want {
		t.Fatalf("sweetAppPiPath(justgo) = %q, want %q", got, want)
	}
}

// TestLoadSettingsKeepsJustgo: a saved justgo selection must survive a reload
// instead of being reset to the original pi.
func TestLoadSettingsKeepsJustgo(t *testing.T) {
	for _, version := range []string{piVersionOriginal, piVersionRust, piVersionFx, piVersionJustgo} {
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
		if got := loadSettings().PiVersion; got != version {
			t.Fatalf("saved %q loaded as %q", version, got)
		}
	}
}

// TestLoadSettingsResetsUnknown: an unknown value still falls back to pi.
func TestLoadSettingsResetsUnknown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := supportDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"piVersion":"bogus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings().PiVersion; got != piVersionOriginal {
		t.Fatalf("unknown version loaded as %q, want %q", got, piVersionOriginal)
	}
}

var _ = strings.TrimSpace
