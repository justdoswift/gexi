package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestInstallNewLineDoesNotBlockTheMainThread: pressing the button used to
// download tens of megabytes on the UI thread, which froze the app. The
// press now returns at once and the row says what it is doing.
func TestInstallNewLineDoesNotBlockTheMainThread(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	// A server that never answers, so the download cannot finish: the point
	// is that the press returns while it hangs.
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	prevFeed, prevManifest := releasesFeedURL, releaseManifestURL
	defer func() { releasesFeedURL, releaseManifestURL = prevFeed, prevManifest }()
	releasesFeedURL = srv.URL + "/releases.atom"
	releaseManifestURL = func(string) string { return srv.URL + "/manifest.json" }

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	done := make(chan struct{})
	go func() {
		w.installNewLine()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the press did not return: it is working on the UI thread")
	}
	if !w.installingNewLine.Load() {
		t.Fatal("the row does not know an install is running")
	}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	if !tester.HasText(locales.SettingsNewLine()) {
		t.Fatalf("the row is gone while it installs: %q", tester.Texts())
	}
}

// TestInstallNewLineClearsTheProgressOnFailure: a manifest that cannot be
// read leaves the row usable again, rather than spinning forever.
func TestInstallNewLineClearsTheProgressOnFailure(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	prevFeed, prevManifest := releasesFeedURL, releaseManifestURL
	defer func() { releasesFeedURL, releaseManifestURL = prevFeed, prevManifest }()
	releasesFeedURL = srv.URL + "/releases.atom"
	releaseManifestURL = func(string) string { return srv.URL + "/manifest.json" }

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	w.installNewLine()
	deadline := time.Now().Add(5 * time.Second)
	for w.installingNewLine.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the row is still installing after the download failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
