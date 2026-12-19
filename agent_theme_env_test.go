package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestThemeEnvCarriesRexSemanticColors(t *testing.T) {
	tk := themeTokensFor(ui.DarkTheme(), "Juniper Smoke")
	want := map[string]string{
		themeEnvAccent:  "#a9c7ad",
		themeEnvSuccess: "#99bd9b",
		themeEnvWarning: "#d3bb8b",
		themeEnvDanger:  "#d59090",
	}
	got := map[string]string{}
	for _, kv := range themeEnv(tk) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed environment entry %q", kv)
		}
		got[k] = v
	}
	if len(got) != len(want) {
		t.Fatalf("themeEnv entries = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestAgentThemeEnvUsesTrackedAppearanceWithoutAppLoop(t *testing.T) {
	w := &workspace{settings: appSettings{ThemeDark: "Juniper Smoke"}}
	w.appear.set = true
	w.appear.seen = w.appearanceTokens(true)
	entries := w.agentThemeEnv()
	for _, kv := range entries {
		if kv == themeEnvAccent+"=#a9c7ad" {
			return
		}
	}
	t.Fatalf("agentThemeEnv = %v, want tracked dark accent #a9c7ad", entries)
}

func TestAgentThemeSnapshotFollowsThemeAndIncludesFileEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-theme.json")
	w := &workspace{agentThemeFile: path, settings: appSettings{ThemeDark: "Juniper Smoke"}}
	w.appear.set = true
	w.appear.seen = w.appearanceTokens(true)
	if err := writeAgentThemeFile(path, w.appear.seen); err != nil {
		t.Fatalf("writeAgentThemeFile: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snap agentThemeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Accent != "#a9c7ad" || snap.Success != "#99bd9b" || snap.Warning != "#d3bb8b" || snap.Danger != "#d59090" {
		t.Fatalf("snapshot = %+v, want Juniper Smoke palette", snap)
	}
	found := false
	for _, kv := range w.agentThemeEnv() {
		if kv == themeEnvFile+"="+path {
			found = true
		}
	}
	if !found {
		t.Fatalf("agentThemeEnv = %v, missing %s", w.agentThemeEnv(), themeEnvFile)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temporary snapshot left behind: %v", err)
	}
}

func TestThemeEnvUsesDefaultThemeWhenNoRexPick(t *testing.T) {
	tk := themeTokensFor(ui.LightTheme(), "")
	entries := themeEnv(tk)
	if len(entries) != 4 {
		t.Fatalf("themeEnv entries = %v, want 4", entries)
	}
	for _, kv := range entries {
		_, v, ok := strings.Cut(kv, "=")
		if !ok || len(v) != 7 || !strings.HasPrefix(v, "#") {
			t.Errorf("theme color entry %q is not #rrggbb", kv)
		}
	}
}
