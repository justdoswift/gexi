package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// sweetTestArchive builds a release archive shaped like Sweet's own:
// bin/sweet, with the sweet script printing version.
func sweetTestArchive(t *testing.T, version string) []byte {
	t.Helper()
	return sweetTestArchiveFiles(t, map[string]string{
		"bin/sweet": "#!/bin/sh\necho sweet " + version + "\n",
		"bin/pi":    "#!/bin/sh\nexit 0\n",
	})
}

func sweetTestArchiveFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"bin/sweet", "bin/pi", "bin/pi-rust", "bin/extra"} {
		body, ok := files[name]
		if !ok {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// isolateSweetInstall points Sweet's install root, launcher and update feed
// at temporary paths, so no test reads or changes the real installation.
func isolateSweetInstall(t *testing.T) (home, root, binDir string) {
	t.Helper()
	home = t.TempDir()
	root = filepath.Join(home, ".local", "share", "sweet")
	binDir = filepath.Join(home, ".local", "bin")
	t.Setenv("HOME", home)
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_INSTALL_ROOT", root)
	t.Setenv("SWEET_BIN_DIR", binDir)
	t.Setenv("SWEET_BIN", "")
	t.Setenv("SWEET_LOG_DIR", filepath.Join(root, "logs"))
	return home, root, binDir
}

// TestAgentPageSweetStates checks the row the Agent tab shows in each state:
// missing, installable, outdated, current, checking and installing.
func TestAgentPageSweetStates(t *testing.T) {
	isolateSweetInstall(t)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	render := func() *ui.Tester {
		t.Helper()
		tester := ui.NewTester(w.settingsView, 880, 700)
		tester.Frame()
		tester.Frame()
		return tester
	}
	wantTexts := func(tester *ui.Tester, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !tester.HasText(want) {
				t.Fatalf("Agent page does not show %q; it shows %q", want, tester.Texts())
			}
		}
	}

	// Sidebar carries the Agent tab, and the page shows Sweet missing.
	tester := render()
	wantTexts(tester, locales.SettingsAgent(), locales.SettingsSweet(),
		locales.SettingsSweetNotInstalled(), locales.SettingsSweetInstall())

	w.sweetInstalled, w.sweetLatest = "", "0.0.4"
	tester = render()
	wantTexts(tester, locales.SettingsSweetNotInstalledLatest("0.0.4"), locales.SettingsSweetInstall())

	visibleText := func(tester *ui.Tester, text string) bool {
		for _, a := range tester.AccessAll() {
			if a.Role == ui.RoleText && a.Name == text {
				return true
			}
		}
		return false
	}

	w.sweetInstalled = "0.0.3"
	tester = render()
	wantTexts(tester, locales.SettingsSweetAvailable("0.0.3", "0.0.4"))
	if visibleText(tester, locales.SettingsSweetUpdate()) {
		t.Fatalf("the update action should be icon-only; page shows visible text %q", locales.SettingsSweetUpdate())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, locales.SettingsSweetUpdate()); !ok {
		t.Fatalf("the update icon button is missing; accessible nodes: %+v", tester.AccessAll())
	}

	w.sweetInstalled = "0.0.4"
	tester = render()
	wantTexts(tester, locales.SettingsSweetUpToDate("0.0.4"))
	if visibleText(tester, locales.SettingsSweetCheckAgain()) {
		t.Fatalf("the check-again action should be icon-only; page shows visible text %q", locales.SettingsSweetCheckAgain())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, locales.SettingsSweetCheckAgain()); !ok {
		t.Fatalf("the check-again icon button is missing; accessible nodes: %+v", tester.AccessAll())
	}
	if iconSource("refresh", "#000000") == nil {
		t.Fatal("the refresh icon asset is missing")
	}

	w.sweetChecking = true
	tester = render()
	if visibleText(tester, locales.SettingsSweetChecking()) {
		t.Fatalf("checking should show a loading mark without text")
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, locales.SettingsSweetChecking()); !ok {
		t.Fatalf("the checking loading mark is missing; accessible nodes: %+v", tester.AccessAll())
	}
	w.sweetChecking = false

	w.sweetInstalling, w.sweetStage, w.sweetPercent = true, sweetStageDownloading, 42
	tester = render()
	wantTexts(tester, "42%")
	if visibleText(tester, locales.SettingsSweetDownloadingPercent("42")) {
		t.Fatalf("downloading should show only the percentage, not the downloading sentence")
	}
	w.sweetStage = sweetStageInstalling
	tester = render()
	if visibleText(tester, locales.SettingsSweetInstalling()) {
		t.Fatalf("installing should show a loading mark without text")
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, locales.SettingsSweetInstalling()); !ok {
		t.Fatalf("the installing loading mark is missing; accessible nodes: %+v", tester.AccessAll())
	}
	w.sweetInstalling = false

	w.sweetNotice = locales.SettingsSweetNoticeInstalled("0.0.4")
	tester = render()
	wantTexts(tester, locales.SettingsSweetNoticeInstalled("0.0.4"))
	w.sweetNotice = ""
}

// TestSweetInstallAndUpdate drives the whole Agent flow against a local
// release feed: first visit finds no Sweet, Install unpacks it, the next
// check offers an update, and Update flips the install to the newer release.
func TestSweetInstallAndUpdate(t *testing.T) {
	_, root, binDir := isolateSweetInstall(t)
	version := "0.0.4"
	archive := sweetTestArchive(t, version)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			sum := sha256.Sum256(archive)
			_ = json.NewEncoder(w).Encode(sweetRelease{
				Version: version,
				URL:     "/sweet.tar.gz",
				Size:    int64(len(archive)),
				SHA256:  hex.EncodeToString(sum[:]),
			})
		case "/sweet.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("SWEET_UPDATE_MANIFEST", srv.URL+"/manifest.json")

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	if !w.beginSweetCheck() {
		t.Fatal("the first check did not start")
	}
	w.runSweetCheck()
	if w.sweetChecking {
		t.Fatal("the check is still marked running after it finished")
	}
	if w.sweetInstalled != "" || w.sweetLatest != "0.0.4" || w.sweetCheckErr != "" {
		t.Fatalf("after check: installed=%q latest=%q err=%q", w.sweetInstalled, w.sweetLatest, w.sweetCheckErr)
	}

	if !w.beginSweetInstall() {
		t.Fatal("install did not start")
	}
	w.runSweetInstall()
	if w.sweetInstalling || w.sweetActionErr != "" {
		t.Fatalf("after install: installing=%v err=%q", w.sweetInstalling, w.sweetActionErr)
	}
	if w.sweetInstalled != "0.0.4" || w.sweetLatest != "0.0.4" {
		t.Fatalf("after install: installed=%q latest=%q", w.sweetInstalled, w.sweetLatest)
	}
	if want := locales.SettingsSweetNoticeInstalled("0.0.4"); w.sweetNotice != want {
		t.Fatalf("notice = %q, want %q", w.sweetNotice, want)
	}
	if got := sweetInstalledVersion(); got != "0.0.4" {
		t.Fatalf("sweetInstalledVersion = %q, want 0.0.4", got)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != filepath.Join("versions", "0.0.4") {
		t.Fatalf("current -> %q, err %v", link, err)
	}
	out, err := exec.Command(filepath.Join(binDir, "sweet"), "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "sweet 0.0.4" {
		t.Fatalf("installed launcher says %q, err %v", out, err)
	}

	// A newer release appears: the check offers it and Update installs it.
	version = "0.0.5"
	archive = sweetTestArchive(t, version)
	if !w.beginSweetCheck() {
		t.Fatal("the second check did not start")
	}
	w.runSweetCheck()
	if w.sweetInstalled != "0.0.4" || w.sweetLatest != "0.0.5" || w.sweetCheckErr != "" {
		t.Fatalf("after update check: installed=%q latest=%q err=%q", w.sweetInstalled, w.sweetLatest, w.sweetCheckErr)
	}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweetAvailable("0.0.4", "0.0.5")) {
		t.Fatalf("the page does not offer the update: %q", tester.Texts())
	}
	for _, a := range tester.AccessAll() {
		if a.Role == ui.RoleText && a.Name == locales.SettingsSweetUpdate() {
			t.Fatalf("the update action should be icon-only, but visible text %q is drawn", a.Name)
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, locales.SettingsSweetUpdate()); !ok {
		t.Fatalf("the update icon button is missing: %+v", tester.AccessAll())
	}

	if !w.beginSweetInstall() {
		t.Fatal("update did not start")
	}
	w.runSweetInstall()
	if w.sweetInstalling || w.sweetActionErr != "" {
		t.Fatalf("after update: installing=%v err=%q", w.sweetInstalling, w.sweetActionErr)
	}
	if w.sweetInstalled != "0.0.5" || w.sweetLatest != "0.0.5" {
		t.Fatalf("after update: installed=%q latest=%q", w.sweetInstalled, w.sweetLatest)
	}
	// An update leaves no note: the row already shows the version it runs.
	if w.sweetNotice != "" {
		t.Fatalf("an update should leave no notice, got %q", w.sweetNotice)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != filepath.Join("versions", "0.0.5") {
		t.Fatalf("current -> %q, err %v", link, err)
	}
	out, err = exec.Command(filepath.Join(binDir, "sweet"), "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "sweet 0.0.5" {
		t.Fatalf("updated launcher says %q, err %v", out, err)
	}
	// The old version stays for panes that are still running it.
	if _, err := os.Stat(filepath.Join(root, "versions", "0.0.4", "bin", "sweet")); err != nil {
		t.Fatalf("the previous version was removed: %v", err)
	}
}

// TestSweetInstallRejectsBadChecksum: an archive that does not match the
// manifest's SHA-256 is never unpacked and leaves the install untouched.
func TestSweetInstallRejectsBadChecksum(t *testing.T) {
	_, root, _ := isolateSweetInstall(t)
	archive := sweetTestArchive(t, "0.0.4")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_ = json.NewEncoder(w).Encode(sweetRelease{
				Version: "0.0.4",
				URL:     "/sweet.tar.gz",
				Size:    int64(len(archive)),
				SHA256:  strings.Repeat("0", 64),
			})
		case "/sweet.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("SWEET_UPDATE_MANIFEST", srv.URL+"/manifest.json")

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	if !w.beginSweetInstall() {
		t.Fatal("install did not start")
	}
	w.runSweetInstall()
	if w.sweetInstalling {
		t.Fatal("a failed install is still marked running")
	}
	if w.sweetInstalled != "" {
		t.Fatalf("a failed install reported version %q", w.sweetInstalled)
	}
	if !strings.Contains(w.sweetActionErr, "checksum mismatch") {
		t.Fatalf("error = %q, want a checksum mismatch", w.sweetActionErr)
	}
	if _, err := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(err) {
		t.Fatalf("a rejected archive changed the install: %v", err)
	}
}

// TestSweetArchiveSkipsMacOSMetadata: archives created on macOS can carry
// AppleDouble resource-fork entries such as bin/._sweet and __MACOSX. They are
// ignored instead of failing the install, and never extracted.
func TestSweetArchiveSkipsMacOSMetadata(t *testing.T) {
	root, binDir := t.TempDir(), t.TempDir()
	archive := filepath.Join(t.TempDir(), "sweet.tar.gz")
	body := sweetTestArchiveFiles(t, map[string]string{
		"bin/sweet":            "#!/bin/sh\necho sweet 0.0.4\n",
		"bin/pi":               "#!/bin/sh\nexit 0\n",
		"bin/._sweet":          "appledouble",
		"bin/._pi":             "appledouble",
		".DS_Store":            "finder",
		"__MACOSX/bin/._sweet": "appledouble",
	})
	if err := os.WriteFile(archive, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installSweetRelease(archive, "0.0.4", root, binDir); err != nil {
		t.Fatalf("installSweetRelease rejected macOS metadata: %v", err)
	}
	for _, metadata := range []string{"bin/._sweet", "bin/._pi", ".DS_Store", "__MACOSX"} {
		if _, err := os.Stat(filepath.Join(root, "versions", "0.0.4", metadata)); !os.IsNotExist(err) {
			t.Errorf("metadata entry %q was extracted", metadata)
		}
	}
	out, err := exec.Command(filepath.Join(binDir, "sweet"), "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "sweet 0.0.4" {
		t.Fatalf("installed launcher says %q, err %v", out, err)
	}
}

// TestSweetArchiveIgnoresLegacyPiBinaries: older Sweet archives may still
// carry pi/pi-rust; the installer skips them and keeps only bin/sweet.
func TestSweetArchiveIgnoresLegacyPiBinaries(t *testing.T) {
	root, binDir := t.TempDir(), t.TempDir()
	archive := filepath.Join(t.TempDir(), "sweet.tar.gz")
	body := sweetTestArchiveFiles(t, map[string]string{
		"bin/sweet":   "#!/bin/sh\necho sweet 0.0.4\n",
		"bin/pi":      "#!/bin/sh\nexit 0\n",
		"bin/pi-rust": "#!/bin/sh\nexit 0\n",
	})
	if err := os.WriteFile(archive, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installSweetRelease(archive, "0.0.4", root, binDir); err != nil {
		t.Fatalf("installSweetRelease rejected archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "versions", "0.0.4", "bin", "sweet")); err != nil {
		t.Fatalf("Sweet launcher was not installed: %v", err)
	}
	for _, name := range []string{"pi", "pi-rust"} {
		if _, err := os.Stat(filepath.Join(root, "versions", "0.0.4", "bin", name)); !os.IsNotExist(err) {
			t.Fatalf("legacy %s was extracted: %v", name, err)
		}
	}
}

// TestSweetArchiveRejectsUnexpectedEntry: Sweet's archive carries only the
// two binaries, and anything else is refused before current flips.
func TestSweetArchiveRejectsUnexpectedEntry(t *testing.T) {
	root, binDir := t.TempDir(), t.TempDir()
	archive := filepath.Join(t.TempDir(), "sweet.tar.gz")
	body := sweetTestArchiveFiles(t, map[string]string{
		"bin/sweet": "#!/bin/sh\necho sweet 0.0.4\n",
		"bin/pi":    "#!/bin/sh\nexit 0\n",
		"bin/extra": "#!/bin/sh\nexit 0\n",
	})
	if err := os.WriteFile(archive, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installSweetRelease(archive, "0.0.4", root, binDir); err == nil {
		t.Fatal("an archive with an unexpected entry was accepted")
	}
	if _, err := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(err) {
		t.Fatalf("a rejected archive changed current: %v", err)
	}
}

// TestAgentPageSweetPiVersionRow checks the Pi runtime picker is on the
// Agent page.
func TestAgentPageSweetPiVersionRow(t *testing.T) {
	isolateSweetInstall(t)
	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweetPiVersion()) {
		t.Fatalf("Agent page does not show %q; it shows %q", locales.SettingsSweetPiVersion(), tester.Texts())
	}
}

// TestSweetCheckFailureShowsReason: a manifest that cannot be read says why
// and leaves the row's button in place instead of spinning forever.
func TestSweetCheckFailureShowsReason(t *testing.T) {
	isolateSweetInstall(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("SWEET_UPDATE_MANIFEST", srv.URL+"/manifest.json")

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	if !w.beginSweetCheck() {
		t.Fatal("check did not start")
	}
	w.runSweetCheck()
	if w.sweetChecking {
		t.Fatal("the failed check is still marked running")
	}
	if w.sweetCheckErr == "" {
		t.Fatal("a 404 manifest reported no error")
	}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweetCheckFailed(w.sweetCheckErr)) {
		t.Fatalf("the page hides the check error: %q", tester.Texts())
	}
	if !tester.HasText(locales.SettingsSweetInstall()) {
		t.Fatalf("the page offers no way to install after a failed check: %q", tester.Texts())
	}
}

// TestSweetInstallDoesNotBlockTheMainThread: pressing Install returns at
// once while the manifest request hangs, and the row says it is checking.
func TestSweetInstallDoesNotBlockTheMainThread(t *testing.T) {
	isolateSweetInstall(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)
	t.Setenv("SWEET_UPDATE_MANIFEST", srv.URL+"/manifest.json")

	w := &workspace{settings: defaultSettings(), settingsTab: settingsAgents}
	done := make(chan struct{})
	go func() {
		w.installSweet()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the press did not return: it is working on the UI thread")
	}
	if !w.sweetInstalling {
		t.Fatal("the row does not know an install is running")
	}
	tester := ui.NewTester(w.settingsView, 880, 700)
	tester.Frame()
	tester.Frame()
	if !tester.HasText(locales.SettingsSweet()) {
		t.Fatalf("the row is gone while it installs: %q", tester.Texts())
	}
	for _, a := range tester.AccessAll() {
		if a.Role == ui.RoleText && a.Name == locales.SettingsSweetChecking() {
			t.Fatalf("checking should show a loading mark without text, but %q is drawn", a.Name)
		}
	}
	if w.sweetStage != sweetStageChecking {
		t.Fatalf("install stage = %v, want checking", w.sweetStage)
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, locales.SettingsSweetChecking()); !ok {
		t.Fatalf("the checking loading mark is missing: %+v", tester.AccessAll())
	}
}
