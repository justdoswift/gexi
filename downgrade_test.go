package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func renderAdvanced(t *testing.T) (bool, bool) {
	os.Setenv("GEXI_HOME", t.TempDir())
	s := defaultSettings()
	w := &workspace{settings: s, settingsTab: settingsAdvanced}
	tester := ui.NewTester(w.settingsView, 880, 620)
	tester.Frame()
	return tester.HasText(locales.SettingsBetaUpdates()), tester.HasText(locales.SettingsBackToStable())
}

func TestBackToStableRowOfferedForPublishedApp(t *testing.T) {
	prev := stableInstallOffered
	stableInstallOffered = func() bool { return true }
	defer func() { stableInstallOffered = prev }()
	if _, ok := renderAdvanced(t); !ok {
		t.Fatalf("the published beta build does not offer going back to the release")
	}
}

func TestBackToStableRowHiddenForDevelopmentBuild(t *testing.T) {
	prev := stableInstallOffered
	stableInstallOffered = func() bool { return false }
	defer func() { stableInstallOffered = prev }()
	beta, back := renderAdvanced(t)
	if !beta {
		t.Fatalf("the beta switch should stay")
	}
	if back {
		t.Fatalf("a development build offers to replace the installed app")
	}
}
