package main

import (
	"encoding/json"
	"os"
	"strings"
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

// TestAdoptBetaChannel covers the one-way door: a release has no switch for
// the beta channel, so a beta turns it on for itself when it first runs, and
// a user who turns it off keeps it off.
func TestAdoptBetaChannel(t *testing.T) {
	tests := []struct {
		name    string
		version string
		before  appSettings
		want    bool
	}{
		{
			name:    "a beta turns the channel on",
			version: "0.1.0-beta.1",
			want:    true,
		},
		{
			name:    "a release leaves it off",
			version: "0.0.194",
			want:    false,
		},
		{
			name:    "a channel already turned off stays off",
			version: "0.1.0-beta.2",
			before:  appSettings{BetaChannelAsked: true},
			want:    false,
		},
		{
			name:    "build metadata is not a pre-release",
			version: "0.1.0+abc",
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GEXI_HOME", t.TempDir())
			s := tt.before
			adoptBetaChannel(&s, tt.version)
			if s.BetaUpdates != tt.want {
				t.Fatalf("beta updates are %v after %s, want %v", s.BetaUpdates, tt.version, tt.want)
			}
			// The adopted channel is written down, so the next run keeps
			// what the user chose instead of asking again.
			if !tt.want {
				return
			}
			data, err := os.ReadFile(settingsPath())
			if err != nil {
				t.Fatal(err)
			}
			var saved appSettings
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			if !saved.BetaUpdates || !saved.BetaChannelAsked {
				t.Fatalf("saved settings are %+v, want the channel recorded", saved)
			}
		})
	}
}

// TestStableReleaseIsTheLastOfItsLine: a beta goes back to the release it
// came before. It cannot read /releases/latest/, which names 0.1.0 itself
// once that settles.
func TestStableReleaseIsTheLastOfItsLine(t *testing.T) {
	if !strings.HasPrefix(stableReleaseTag, "v0.0.") {
		t.Fatalf("the way back names %q, not a release of the 0.0.x line", stableReleaseTag)
	}
	url := releaseManifestURL(stableReleaseTag)
	if !strings.Contains(url, "/releases/download/"+stableReleaseTag+"/") {
		t.Fatalf("the manifest of the way back is %q", url)
	}
	if strings.Contains(url, "/latest/") {
		t.Fatalf("the way back reads latest, which moves: %q", url)
	}
}
