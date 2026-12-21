package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestAutoMergePRSetting checks the one-pass pipeline's switch: a fresh
// install starts with it on, turning it off is what the file keeps, and the
// Worktrees page shows the row that turns it.
func TestAutoMergePRSetting(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	if !defaultSettings().AutoMergePR {
		t.Fatal("a fresh install does not open and merge pull requests automatically")
	}
	s := defaultSettings()
	s.save()
	if !loadSettings().AutoMergePR {
		t.Fatal("the automatic merge was lost when the settings file was written")
	}
	s.AutoMergePR = false
	s.save()
	if loadSettings().AutoMergePR {
		t.Fatal("turning the automatic merge off was not kept")
	}

	w := &workspace{settingsTab: settingsWorktrees, settings: defaultSettings()}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	if !tester.HasText(locales.SettingsAutoMergePR()) {
		t.Fatalf("the merging settings have no automatic row; the page shows %q", tester.Texts())
	}
	if tester.HasText(locales.SettingsAutoMergePRDetail()) {
		t.Fatalf("the merging row still shows its long detail: %q", tester.Texts())
	}
}

// Every settings page has to build without a window: the tabs are only
// reached by hand in the app, so a broken one would close the settings
// window instead of showing itself.
func TestSettingsPagesRender(t *testing.T) {
	w := &workspace{settings: defaultSettings()}
	for i, tab := range settingsTabs {
		t.Run(tab.icon, func(t *testing.T) {
			w.settingsTab = i
			tester := ui.NewTester(w.settingsView, 720, 540)
			tester.Frame()
			tester.Frame()
		})
	}
}

// TestIslandProviderPinSurvivesAccountIDs: the resting band's pin used to
// name a kind ("vercel"), while accounts now carry IDs of their own
// ("vercel-1796…"). A file from before that change keeps showing the plan
// the user picked instead of falling back to the fullest one, and a pin
// whose account is gone goes back to automatic.
func TestIslandProviderPinSurvivesAccountIDs(t *testing.T) {
	accounts := []usageAccount{
		{ID: "opencode-1", Kind: "opencode"},
		{ID: "vercel-1796", Kind: "vercel"},
	}
	s := defaultSettings()
	s.UsageAccounts = accounts
	s.IslandProvider = "vercel"
	s.healIslandProvider()
	if s.IslandProvider != "vercel-1796" {
		t.Fatalf("an old kind pin stayed %q, want the account's own ID", s.IslandProvider)
	}
	s.IslandProvider = "vercel-1796"
	s.healIslandProvider()
	if s.IslandProvider != "vercel-1796" {
		t.Fatalf("a current pin was rewritten to %q", s.IslandProvider)
	}
	s.IslandProvider = "ollama"
	s.healIslandProvider()
	if s.IslandProvider != "" {
		t.Fatalf("a pin with no account stayed %q, want automatic", s.IslandProvider)
	}
}

// TestUsagePickIsKept: the window a plan was switched to is part of the
// settings file, so the panel and the band come back on it after a restart
// instead of falling back to the fullest window.
func TestUsagePickIsKept(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	s := defaultSettings()
	s.UsagePicks = map[string]string{"openkodo-1": "Month"}
	s.save()
	if got := loadSettings().UsagePicks["openkodo-1"]; got != "Month" {
		t.Fatalf("the picked window came back as %q, want Month", got)
	}
}

// TestTestsUseTheirOwnSupportFolder: a test that forgot GEXI_HOME used to
// resolve to the installed app's folder, where one wrote its default
// settings over the user's. A test now gets a folder of its own.
func TestTestsUseTheirOwnSupportFolder(t *testing.T) {
	t.Setenv("GEXI_HOME", "")
	if got := supportDir(); got == installedSupportDir() {
		t.Fatalf("a test's support folder is the app's own: %s", got)
	}
}
