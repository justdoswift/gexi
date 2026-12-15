package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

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

// TestStableReleaseIsTheLastOfItsLine: a beta goes back to the newest
// release of the 0.0.x line. It is read from the feed, so it follows that
// line as it ships, and it cannot be /releases/latest/, which names 0.1.0
// itself once that settles.
func TestStableReleaseIsTheLastOfItsLine(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<feed>`+
			`<entry><title>v0.1.0-beta.8</title><link href="https://example/releases/tag/v0.1.0-beta.8"/></entry>`+
			`<entry><title>Release 0.0.199</title><link href="https://example/releases/tag/v0.0.199"/></entry>`+
			`<entry><title>v0.0.198</title><link href="https://example/releases/tag/v0.0.198"/></entry>`+
			`</feed>`)
	}))
	defer feed.Close()

	prev := stableReleaseTag
	stableReleaseTag = func() (string, error) {
		return newestStableTag(context.Background(), feed.URL)
	}
	defer func() { stableReleaseTag = prev }()

	tag, err := stableReleaseTag()
	if err != nil {
		t.Fatal(err)
	}
	if tag != "v0.0.199" {
		t.Fatalf("the way back names %q, want v0.0.199", tag)
	}
	url := releaseManifestURL(tag)
	if !strings.Contains(url, "/releases/download/v0.0.199/") {
		t.Fatalf("the manifest of the way back is %q", url)
	}
	if strings.Contains(url, "/latest/") {
		t.Fatalf("the way back reads latest, which moves: %q", url)
	}
}

// TestInstallReleaseDoesNotBlockTheMainThread: installing a release used to
// download tens of megabytes on the UI thread, which froze the app. The
// press now returns at once and the row says what it is doing.
func TestInstallReleaseDoesNotBlockTheMainThread(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	done := make(chan struct{})
	go func() {
		w.installRelease(srv.URL+"/manifest.json", "the release")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the press did not return: it is working on the UI thread")
	}
	if !w.installingRelease.Load() {
		t.Fatal("the row does not know an install is running")
	}
}

// TestInstallReleaseClearsTheProgressOnFailure: a manifest that cannot be
// read leaves the row usable again, rather than spinning forever.
func TestInstallReleaseClearsTheProgressOnFailure(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	w.installRelease(srv.URL+"/manifest.json", "the release")
	deadline := time.Now().Add(5 * time.Second)
	for w.installingRelease.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the row is still installing after the download failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestInstallReleaseShowsItsProgressInTheRow: the row that started the
// install says what it is doing. It used to keep offering the action while
// the download ran, which read as the press doing nothing.
func TestInstallReleaseShowsItsProgressInTheRow(t *testing.T) {
	prev := stableInstallOffered
	stableInstallOffered = func() bool { return true }
	defer func() { stableInstallOffered = prev }()
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	tester := ui.NewTester(w.settingsView, 880, 620)
	tester.Frame()

	w.installingRelease.Store(true)
	w.releaseProgress = locales.SettingsReleaseDownloading()
	w.invalidate()
	tester.Frame()

	if !tester.HasText(locales.SettingsReleaseDownloading()) {
		t.Fatalf("the row does not say it is downloading; texts=%q", tester.Texts())
	}
}
