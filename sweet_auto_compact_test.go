package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func renderAgentSettings(w *workspace) *ui.Tester {
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()
	return tester
}

func TestSweetSettingsFilePathUsesInstallRoot(t *testing.T) {
	_, root, _ := isolateSweetInstall(t)
	if got, want := sweetSettingsFilePath(), filepath.Join(root, "settings.json"); got != want {
		t.Fatalf("sweetSettingsFilePath = %q, want %q", got, want)
	}
}

func TestAgentPageSweetAutoCompactSetting(t *testing.T) {
	_, root, _ := isolateSweetInstall(t)
	path := filepath.Join(root, "settings.json")
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents, sweetSettingsFile: path}

	tester := renderAgentSettings(w)
	for _, want := range []string{
		locales.SettingsSweetAutoCompact(),
		locales.SettingsSweetAutoCompactOff(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("Agent page missing %q; shows %q", want, tester.Texts())
		}
	}
	if tester.HasText(locales.SettingsSweetAutoCompactDetail()) {
		t.Fatalf("Agent page still shows the long auto-compact detail: %q", tester.Texts())
	}

	if err := writeSweetAutoCompact(path, 70); err != nil {
		t.Fatalf("writeSweetAutoCompact: %v", err)
	}
	w.loadSweetAutoCompact()
	tester = renderAgentSettings(w)
	if !tester.HasText("70%") {
		t.Fatalf("Agent page does not show saved threshold 70%%; shows %q", tester.Texts())
	}

	w.sweetAutoCompactChoice = "80%"
	_ = renderAgentSettings(w)
	if got := readSweetAutoCompact(path); got != 80 {
		t.Fatalf("threshold after choosing 80%% = %d, want 80", got)
	}

	w.sweetAutoCompactChoice = locales.SettingsSweetAutoCompactOff()
	_ = renderAgentSettings(w)
	if got := readSweetAutoCompact(path); got != 0 {
		t.Fatalf("threshold after choosing Off = %d, want 0", got)
	}
}

func TestWriteSweetAutoCompactPreservesOtherSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{\"showTools\":true,\"autoCompactPercent\":50,\"future\":\"keep\"}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSweetAutoCompact(path, 70); err != nil {
		t.Fatalf("writeSweetAutoCompact: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode settings: %v (%s)", err, data)
	}
	if string(fields["showTools"]) != "true" || string(fields["autoCompactPercent"]) != "70" || string(fields["future"]) != "\"keep\"" {
		t.Fatalf("updated settings = %s, want other fields preserved and threshold 70", data)
	}
	if err := writeSweetAutoCompact(path, 0); err != nil {
		t.Fatalf("writeSweetAutoCompact off: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["autoCompactPercent"]; ok || string(fields["showTools"]) != "true" || string(fields["future"]) != "\"keep\"" {
		t.Fatalf("settings after off = %s, want threshold removed and other fields preserved", data)
	}
}
