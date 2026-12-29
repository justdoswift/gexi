package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestAgentPageFollowsRevisionAfterCheck: the Agent page is built once and
// must rebuild when the background check or install finishes. The row's
// spinner was stuck forever because agentsPage read the workspace fields in
// plain Go without subscribing to the revision.
func TestAgentPageFollowsRevisionAfterCheck(t *testing.T) {
	isolateSweetInstall(t)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()

	hasProgress := func() bool {
		for _, a := range tester.AccessAll() {
			if a.Role == ui.RoleProgress {
				return true
			}
		}
		return false
	}
	hasInstall := func() bool {
		return tester.HasText(locales.SettingsSweetInstall())
	}
	if !hasInstall() {
		t.Fatalf("initial Agent page has no install button; texts=%q", tester.Texts())
	}

	// A background install starts and finishes: the page must show the
	// loading mark, then the install button again.
	w.sweetInstalling = true
	w.sweetStage = sweetStageChecking
	w.invalidateSettings()
	tester.Frame()
	tester.Frame()
	if !hasProgress() {
		t.Fatalf("page did not rebuild to show the loading mark after sweetInstalling was set")
	}

	w.sweetInstalling = false
	w.sweetInstalled = "0.0.4"
	w.invalidateSettings()
	tester.Frame()
	tester.Frame()
	if hasProgress() {
		t.Fatalf("loading mark stayed after the install finished")
	}
	if !tester.HasText(locales.SettingsSweetVersion("0.0.4")) && !tester.HasText(locales.SettingsSweetUpToDate("0.0.4")) {
		t.Fatalf("page did not rebuild with the installed version; texts=%q", tester.Texts())
	}
}
