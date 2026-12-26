package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func setupBoltPrebuiltTest(t *testing.T) (base, original, prebuilt, harnessExt string) {
	t.Helper()
	base = t.TempDir()
	t.Setenv("SWEET_BOLT_HOME", base)
	t.Setenv("SWEET_BOLT_PI", "")
	original = filepath.Join(base, "pi-bolt", "pi")
	if err := os.MkdirAll(filepath.Dir(original), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "pi-bolt", "pi-bolt.txt"), []byte("Pi-Bolt 1.7.3 (Pi 1.11.0), arm64, JIT off, built 2026-12-26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	harnessExt = filepath.Join(base, "harness", "extensions")
	if err := os.MkdirAll(harnessExt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(harnessExt, "sweet-harness.ts"), []byte("// harness\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "prebuilt", sweetBoltPrebuiltKey("1.7.3", hash))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prebuilt = filepath.Join(dir, "pi")
	if err := os.WriteFile(prebuilt, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := sweetBoltPrebuiltManifest{
		Version: "1.7.3", HarnessHash: hash,
		BaseSize: info.Size(), BaseMtimeNs: info.ModTime().UnixNano(),
		Extensions: []string{"sweet-harness.ts"},
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return base, original, prebuilt, harnessExt
}

func TestSweetBoltPiPathUsesValidPrebuilt(t *testing.T) {
	base, original, prebuilt, harnessExt := setupBoltPrebuiltTest(t)
	if got := sweetBoltHarnessDir(); got != filepath.Join(base, "harness") {
		t.Fatalf("harness dir = %q", got)
	}
	if got := sweetBoltPiPath(); got != prebuilt {
		t.Fatalf("sweetBoltPiPath() = %q, want prebuilt %q", got, prebuilt)
	}
	// Harness changed: stale cache falls back to the original Pi-Bolt.
	if err := os.WriteFile(filepath.Join(harnessExt, "sweet-harness.ts"), []byte("// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sweetBoltPiPath(); got != original {
		t.Fatalf("changed harness: got %q, want original %q", got, original)
	}
	// Restoring the content makes the cache valid again (hash is content-based).
	if err := os.WriteFile(filepath.Join(harnessExt, "sweet-harness.ts"), []byte("// harness\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sweetBoltPiPath(); got != prebuilt {
		t.Fatalf("restored harness: got %q, want prebuilt %q", got, prebuilt)
	}
	// Pi-Bolt version changed: old prebuilt must not be used.
	if err := os.WriteFile(filepath.Join(base, "pi-bolt", "pi-bolt.txt"), []byte("Pi-Bolt 1.7.4 (Pi 1.11.0), arm64, JIT off, built 2026-12-27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sweetBoltPiPath(); got != original {
		t.Fatalf("changed version: got %q, want original %q", got, original)
	}
}
