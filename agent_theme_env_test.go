package main

import (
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
