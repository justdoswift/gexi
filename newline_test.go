package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestNewLineRowOffersTheInstall: the settings page carries the one way from
// this line to 0.1.0, with the button that takes it.
func TestNewLineRowOffersTheInstall(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAdvanced}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	texts := tester.Texts()
	for _, want := range []string{locales.SettingsNewLine(), locales.SettingsNewLineAction()} {
		found := false
		for _, have := range texts {
			if have == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("the advanced page does not show %q; it shows %q", want, texts)
		}
	}
	if tester.HasText(locales.SettingsNewLineDetail()) {
		t.Fatalf("the advanced page still shows the long NewLine detail: %q", texts)
	}
}

// TestStageReleaseRejectsUnverifiedArchive: an archive that does not carry
// the manifest's signature is never unpacked into a bundle.
func TestStageReleaseRejectsUnverifiedArchive(t *testing.T) {
	var body bytes.Buffer
	gz := gzip.NewWriter(&body)
	tw := tar.NewWriter(gz)
	content := []byte("not the app")
	tw.WriteHeader(&tar.Header{Name: "Gexi.app/Contents/MacOS/Gexi", Mode: 0o755, Size: int64(len(content))})
	tw.Write(content)
	tw.Close()
	gz.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			json.NewEncoder(w).Encode(map[string]any{
				"version": "0.1.0-beta.1",
				"url":     "http://" + r.Host + "/archive.tar.gz",
				"size":    body.Len(),
				// A signature over something else.
				"signature": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			})
		case "/archive.tar.gz":
			w.Write(body.Bytes())
		}
	}))
	defer srv.Close()

	m, err := fetchManifest(srv.URL + "/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a.tar.gz")
	err = downloadVerified(m, path)
	if err == nil {
		t.Fatal("an archive with a wrong signature was accepted")
	}
	if _, statErr := os.Stat(path); statErr == nil {
		if _, err := os.Stat(path + ".bundle"); err == nil {
			t.Fatal("the unverified archive was unpacked")
		}
	}
}

// TestExtractBundleRefusesEntriesOutsideTheApp keeps a crafted archive from
// writing outside the bundle it claims to hold.
func TestExtractBundleRefusesEntriesOutsideTheApp(t *testing.T) {
	var body bytes.Buffer
	gz := gzip.NewWriter(&body)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "Gexi.app/Contents/MacOS/Gexi", Mode: 0o755, Size: 1})
	tw.Write([]byte("x"))
	tw.WriteHeader(&tar.Header{Name: "../evil", Mode: 0o644, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(archive, body.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractBundle(archive, filepath.Join(t.TempDir(), "Gexi.app")); err == nil {
		t.Fatal("an archive with an entry outside the bundle was unpacked")
	}
}

// TestNewestReleaseTagPicksTheNewLine: the entry reads the feed by version,
// so it lands on the newest release of the new line rather than on the
// newest release it lists, and skips an entry that names no version.
func TestNewestReleaseTagPicksTheNewLine(t *testing.T) {
	feed := `<feed>
<entry><title>Release notes</title></entry>
<entry><title>v0.0.195</title></entry>
<entry><title>v0.1.0-beta.9</title></entry>
<entry><title>v0.1.0-beta.10</title></entry>
</feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, feed)
	}))
	defer srv.Close()
	prev := releasesFeedURL
	defer func() { releasesFeedURL = prev }()
	releasesFeedURL = srv.URL
	tag, err := newestReleaseTag()
	if err != nil {
		t.Fatal(err)
	}
	if tag != "v0.1.0-beta.10" {
		t.Fatalf("the entry reads %q, want the newest of the new line", tag)
	}
}
