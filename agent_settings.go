package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// Settings › Agent lists the agents Gexi launches and keeps each one up to
// date. Sweet is the first: it ships from its own release channel, separate
// from Gexi, so installing and updating it lives here rather than in Gexi's
// own updater.

// sweetRelease is one Sweet release as its update manifest publishes it.
type sweetRelease struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes,omitempty"`
}

// sweetHTTPClient bounds a stalled manifest or archive request, as Sweet's
// own updater does: a download that never finishes must not leave the row
// spinning forever.
var sweetHTTPClient = &http.Client{Timeout: 2 * time.Minute}

// sweetStage is the step an install or update is on. Checking and unpacking
// show an indeterminate loading mark; downloading shows the measured
// percentage alone.
type sweetStage uint8

const (
	sweetStageChecking sweetStage = iota
	sweetStageDownloading
	sweetStageInstalling
)

// sweetManifestURL is where Sweet publishes the newest release's manifest.
// SWEET_UPDATE_MANIFEST overrides it, as it does for Sweet's own updater, so
// tests never reach the network.
func sweetManifestURL() string {
	if u := strings.TrimSpace(os.Getenv("SWEET_UPDATE_MANIFEST")); u != "" {
		return u
	}
	return "https://github.com/justdoswift/sweet/releases/latest/download/update-" + runtime.GOOS + "-" + runtime.GOARCH + ".json"
}

// sweetInstallRoot is where Sweet's releases unpack. SWEET_INSTALL_ROOT
// overrides it, as it does for Sweet's own installer.
func sweetInstallRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("SWEET_INSTALL_ROOT")); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "sweet"), nil
}

// sweetSettingsFilePath is the settings.json Sweet reads under its install
// root, the same file its /autocompact command writes.
func sweetSettingsFilePath() string {
	root, err := sweetInstallRoot()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "settings.json")
}

// sweetBinDir is where the sweet launcher symlink lives. SWEET_BIN_DIR
// overrides it, as it does for Sweet's own installer.
func sweetBinDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("SWEET_BIN_DIR")); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin"), nil
}

// sweetInstalledVersion is the Sweet Gexi would launch, or "" when none is
// installed. Asking the binary itself covers every install Gexi finds: the
// managed one under ~/.local/share/sweet, ~/.local/bin, SWEET_BIN and the
// sweet on PATH.
func sweetInstalledVersion() string {
	bin := sweetExecutable()
	if bin == "sweet" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 || fields[0] != "sweet" {
		return ""
	}
	return strings.TrimPrefix(fields[1], "v")
}

// fetchSweetRelease reads Sweet's update manifest.
func fetchSweetRelease(manifestURL string) (sweetRelease, error) {
	var m sweetRelease
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, manifestURL, nil)
	if err != nil {
		return m, err
	}
	resp, err := sweetHTTPClient.Do(req)
	if err != nil {
		return m, fmt.Errorf("reading Sweet's update manifest: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("reading Sweet's update manifest: %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return m, fmt.Errorf("reading Sweet's update manifest: %w", err)
	}
	if m.Version == "" || m.URL == "" || m.Size <= 0 || len(m.SHA256) != 64 {
		return m, errors.New("Sweet's update manifest is missing version, url, size or sha256")
	}
	return m, nil
}

// resolveSweetAssetURL accepts the absolute archive URL Sweet publishes, and
// the relative one tests use.
func resolveSweetAssetURL(manifestURL, asset string) (string, error) {
	u, err := url.Parse(asset)
	if err != nil {
		return "", fmt.Errorf("Sweet's update manifest has an invalid url: %w", err)
	}
	if u.IsAbs() {
		return asset, nil
	}
	base, err := url.Parse(manifestURL)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(u).String(), nil
}

// sweetProgressWriter reports the whole-percent progress of a download as
// bytes pass through it, so the Agent row can show measured progress instead
// of an indefinite spinner. It never reports the same percentage twice.
type sweetProgressWriter struct {
	w       io.Writer
	total   int64
	done    int64
	percent int
	report  func(int)
}

func (p *sweetProgressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.report != nil && p.total > 0 {
		percent := int(p.done * 100 / p.total)
		if percent > 100 {
			percent = 100
		}
		if percent != p.percent {
			p.percent = percent
			p.report(percent)
		}
	}
	return n, err
}

// downloadSweetRelease saves the archive into dest and fails unless it has
// the manifest's size and SHA-256: a partial or altered archive is never
// unpacked. progress, when not nil, receives whole percentages from 0 to 100.
func downloadSweetRelease(m sweetRelease, manifestURL, dest string, progress func(int)) error {
	assetURL, err := resolveSweetAssetURL(manifestURL, m.URL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	resp, err := sweetHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading Sweet %s: %w", m.Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading Sweet %s: %s", m.Version, resp.Status)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	writer := io.MultiWriter(f, h)
	tracked := &sweetProgressWriter{w: writer, total: m.Size, percent: -1, report: progress}
	if progress != nil {
		progress(0)
	}
	n, copyErr := io.Copy(tracked, io.LimitReader(resp.Body, m.Size+1))
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("downloading Sweet %s: %w", m.Version, copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if n != m.Size {
		return fmt.Errorf("Sweet %s archive is %d bytes, want %d", m.Version, n, m.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, m.SHA256) {
		return fmt.Errorf("Sweet %s archive checksum mismatch", m.Version)
	}
	return nil
}

// validSweetVersion keeps a manifest version safe to use as a directory name.
func validSweetVersion(v string) bool {
	if v == "" || strings.HasPrefix(v, ".") {
		return false
	}
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '+' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// installSweetRelease unpacks a verified archive into versions/<version> and
// then flips current and the launcher symlink, as Sweet's own installer does.
// Nothing visible changes until the whole archive has unpacked.
func installSweetRelease(archive, version, root, binDir string) (string, error) {
	if !validSweetVersion(version) {
		return "", fmt.Errorf("invalid Sweet version %q", version)
	}
	launcher := filepath.Join(binDir, "sweet")
	if info, err := os.Lstat(launcher); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return "", fmt.Errorf("%s already exists and is not a symlink; add %s to PATH instead", launcher, filepath.Join(root, "current", "bin"))
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	versions := filepath.Join(root, "versions")
	if err := os.MkdirAll(versions, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(versions, ".stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err := os.Chmod(stage, 0o755); err != nil {
		return "", err
	}
	if err := extractSweetArchive(archive, stage); err != nil {
		return "", err
	}
	final := filepath.Join(versions, version)
	if err := os.RemoveAll(final); err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", fmt.Errorf("installing Sweet %s: %w", version, err)
	}
	current := filepath.Join(root, "current")
	tmpLink := filepath.Join(root, ".current-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := os.Symlink(filepath.Join("versions", version), tmpLink); err != nil {
		return "", err
	}
	if err := os.Rename(tmpLink, current); err != nil {
		os.Remove(tmpLink)
		return "", err
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(root, "current", "bin", "sweet")
	if info, err := os.Lstat(launcher); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(launcher); err != nil {
			return "", err
		}
	}
	rel, err := filepath.Rel(binDir, target)
	if err != nil {
		rel = target
	}
	if err := os.Symlink(rel, launcher); err != nil {
		return "", err
	}
	return filepath.Join(final, "bin", "sweet"), nil
}

// isSweetArchiveMetadata reports entries macOS's tar adds for Finder metadata
// and extended attributes: AppleDouble files (bin/._sweet, bin/._pi), a
// .DS_Store, or the __MACOSX folder. They hold no program data and must not
// fail an otherwise valid release archive.
func isSweetArchiveMetadata(name string) bool {
	if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
		return true
	}
	base := path.Base(name)
	return base == ".DS_Store" || strings.HasPrefix(base, "._")
}

// extractSweetArchive unpacks the two binaries Sweet's release carries and
// refuses anything else, so a malformed archive cannot write outside its
// version folder.
func extractSweetArchive(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("reading Sweet archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	gotSweet, gotPi := false, false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading Sweet archive: %w", err)
		}
		name := path.Clean(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if isSweetArchiveMetadata(name) {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return fmt.Errorf("Sweet archive has an unsupported entry %q", hdr.Name)
		}
		if name != "bin/sweet" && name != "bin/pi" && name != "bin/pi-rust" {
			return fmt.Errorf("Sweet archive has an unexpected entry %q", hdr.Name)
		}
		out := filepath.Join(dest, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, io.LimitReader(tr, 512<<20)); err != nil {
			w.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		if err := os.Chmod(out, 0o755); err != nil {
			return err
		}
		if name == "bin/sweet" {
			gotSweet = true
		} else if name == "bin/pi" {
			gotPi = true
		}
	}
	if !gotSweet || !gotPi {
		return errors.New("Sweet archive is missing bin/sweet or bin/pi")
	}
	return nil
}

// sweetAgentDetail is the line under Sweet's name: what is installed and,
// once the manifest has answered, whether a newer release is out.
func (w *workspace) sweetAgentDetail() string {
	installed, latest := w.sweetInstalled, w.sweetLatest
	switch {
	case installed == "" && latest != "":
		return locales.SettingsSweetNotInstalledLatest(latest)
	case installed == "":
		return locales.SettingsSweetNotInstalled()
	case latest != "" && versionNewer(latest, installed):
		return locales.SettingsSweetAvailable(installed, latest)
	case latest != "" && compareVersions(installed, latest) == 0:
		return locales.SettingsSweetUpToDate(installed)
	default:
		return locales.SettingsSweetVersion(installed)
	}
}

// sweetAgentAction is the control beside Sweet: install it when it is
// missing, update it when the manifest has a newer release, and otherwise
// check again. Update and check again are icon buttons named by their label;
// install stays a labelled button.
func (w *workspace) sweetAgentAction() (label, icon string, action func()) {
	if w.sweetInstalled == "" {
		return locales.SettingsSweetInstall(), "", w.installSweet
	}
	if w.sweetLatest != "" && versionNewer(w.sweetLatest, w.sweetInstalled) {
		return locales.SettingsSweetUpdate(), "update", w.installSweet
	}
	return locales.SettingsSweetCheckAgain(), "refresh", w.checkSweetUpdates
}

// sweetAgentStatus is the note under the row: an install or check that
// failed, or the confirmation of one that went through. warn colours a
// failure.
func (w *workspace) sweetAgentStatus() (msg string, warn bool) {
	switch {
	case w.sweetActionErr != "":
		return w.sweetActionErr, true
	case w.sweetCheckErr != "":
		return locales.SettingsSweetCheckFailed(w.sweetCheckErr), true
	case w.sweetNotice != "":
		return w.sweetNotice, false
	}
	return "", false
}

// refreshSweet checks Sweet's release manifest and installed version off the
// main thread. Concurrent checks collapse into one, as the tailnet's do.
func (w *workspace) refreshSweet() {
	if !w.beginSweetCheck() {
		return
	}
	go w.runSweetCheck()
}

// checkSweetUpdates is the Check again button: a fresh check drops the
// confirmation of the last update, since the row now shows its result.
func (w *workspace) checkSweetUpdates() {
	w.sweetNotice = ""
	w.refreshSweet()
}

func (w *workspace) beginSweetCheck() bool {
	if w.sweetChecking || w.sweetInstalling {
		return false
	}
	w.sweetChecking = true
	w.sweetCheckErr = ""
	w.sweetActionErr = ""
	w.invalidateSettings()
	return true
}

func (w *workspace) runSweetCheck() {
	installed := sweetInstalledVersion()
	w.agentOnMain(func() {
		w.sweetInstalled = installed
		w.invalidateSettings()
	})
	release, err := fetchSweetRelease(sweetManifestURL())
	w.agentOnMain(func() {
		w.sweetChecking = false
		if err != nil {
			w.sweetCheckErr = err.Error()
		} else {
			w.sweetLatest = release.Version
		}
		w.invalidateSettings()
	})
}

// installSweet installs the newest Sweet release, or updates the installed
// one, off the main thread. The row shows the step it is on, as the new-line
// entry does.
func (w *workspace) installSweet() {
	if !w.beginSweetInstall() {
		return
	}
	go w.runSweetInstall()
}

func (w *workspace) beginSweetInstall() bool {
	if w.sweetInstalling || w.sweetChecking {
		return false
	}
	w.sweetInstalling = true
	w.sweetStage = sweetStageChecking
	w.sweetPercent = 0
	w.sweetActionErr = ""
	w.sweetNotice = ""
	w.sweetCheckErr = ""
	w.invalidateSettings()
	return true
}

func (w *workspace) runSweetInstall() {
	before := sweetInstalledVersion()
	installed, latest, updated, err := installLatestSweet(before, func(stage sweetStage, percent int) {
		w.agentOnMain(func() {
			w.sweetStage = stage
			w.sweetPercent = percent
			w.invalidateSettings()
		})
	})
	w.agentOnMain(func() {
		w.sweetInstalling = false
		w.sweetInstalled = installed
		if latest != "" {
			w.sweetLatest = latest
		}
		// An update says nothing: the row already shows the version it now
		// runs. Only a first install, which puts Sweet there at all, is worth
		// a note.
		if updated && before == "" {
			w.sweetNotice = locales.SettingsSweetNoticeInstalled(installed)
		}
		if err != nil {
			if before != "" {
				w.sweetActionErr = locales.SettingsSweetUpdateFailed(err.Error())
			} else {
				w.sweetActionErr = locales.SettingsSweetInstallFailed(err.Error())
			}
		}
		w.invalidateSettings()
	})
}

// installLatestSweet downloads, verifies and unpacks the newest Sweet release.
// before is the version already installed; progress, when not nil, receives
// each stage and download percentage. It returns the installed version (before
// when there was nothing newer), the manifest's newest version and whether the
// install changed anything.
func installLatestSweet(before string, progress func(stage sweetStage, percent int)) (installed, latest string, updated bool, err error) {
	installed = before
	manifestURL := sweetManifestURL()
	release, e := fetchSweetRelease(manifestURL)
	if e != nil {
		return installed, "", false, e
	}
	if !validSweetVersion(release.Version) {
		return installed, "", false, fmt.Errorf("Sweet's update manifest has an invalid version %q", release.Version)
	}
	latest = release.Version
	if before != "" && !versionNewer(latest, before) {
		return installed, latest, false, nil
	}
	notify := func(stage sweetStage, percent int) {
		if progress != nil {
			progress(stage, percent)
		}
	}
	notify(sweetStageDownloading, 0)
	work, e := os.MkdirTemp("", "gexi-sweet-*")
	if e != nil {
		return installed, latest, false, e
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "sweet.tar.gz")
	if e := downloadSweetRelease(release, manifestURL, archive, func(percent int) {
		notify(sweetStageDownloading, percent)
	}); e != nil {
		return installed, latest, false, e
	}
	notify(sweetStageInstalling, 0)
	root, e := sweetInstallRoot()
	if e != nil {
		return installed, latest, false, e
	}
	binDir, e := sweetBinDir()
	if e != nil {
		return installed, latest, false, e
	}
	installedBin, e := installSweetRelease(archive, release.Version, root, binDir)
	if e != nil {
		return installed, latest, false, e
	}
	syncSweetHarness(installedBin)
	return latest, latest, true, nil
}

// syncSweetHarness lets the newly installed Sweet write its embedded Pi
// harness extensions into the user's config folder. Sweet has no flag that
// only installs the harness, and --version exits before doing it, so run the
// real CLI once with a harmless Pi and closed stdin: HarnessArgs runs before
// Pi starts, and the plain REPL exits immediately on EOF.
func syncSweetHarness(sweetBin string) {
	trueBin := "/usr/bin/true"
	if _, err := os.Stat(trueBin); err != nil {
		trueBin = "/bin/true"
	}
	if _, err := os.Stat(trueBin); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sweetBin, "--no-session", "--pi", trueBin)
	cmd.Env = cleanEnvironment(os.Environ())
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	_ = cmd.Run()
}

// agentOnMain runs a background Sweet check's state change on the UI thread,
// or inline where there is no window, as tests have none.
func (w *workspace) agentOnMain(fn func()) {
	if w.win == nil {
		fn()
		return
	}
	w.onMain(fn)
}

// sweetAutoCompactPercents are the thresholds offered in Settings › Agent.
var sweetAutoCompactPercents = []int{50, 60, 70, 80, 90}

func sweetAutoCompactLabel(percent int) string {
	if percent < 1 || percent > 99 {
		return locales.SettingsSweetAutoCompactOff()
	}
	return strconv.Itoa(percent) + "%"
}

func readSweetAutoCompact(path string) int {
	if path == "" {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var prefs struct {
		AutoCompactPercent int `json:"autoCompactPercent"`
	}
	if json.Unmarshal(data, &prefs) != nil || prefs.AutoCompactPercent < 1 || prefs.AutoCompactPercent > 99 {
		return 0
	}
	return prefs.AutoCompactPercent
}

// writeSweetAutoCompact updates only autoCompactPercent in Sweet's settings
// file, preserving other preferences such as showTools, and replaces the file
// atomically so a running Sweet never reads a partial write.
func writeSweetAutoCompact(path string, percent int) error {
	if path == "" {
		return nil
	}
	if percent < 1 || percent > 99 {
		percent = 0
	}
	fields := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(strings.TrimSpace(string(data))) > 0 {
			if err := json.Unmarshal(data, &fields); err != nil {
				return fmt.Errorf("reading Sweet settings: %w", err)
			}
		}
	case os.IsNotExist(err):
	default:
		return fmt.Errorf("reading Sweet settings: %w", err)
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	if _, ok := fields["showTools"]; !ok {
		fields["showTools"] = json.RawMessage("false")
	}
	if percent == 0 {
		delete(fields, "autoCompactPercent")
	} else {
		value, _ := json.Marshal(percent)
		fields["autoCompactPercent"] = value
	}
	data, err = json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(path, 0o600)
}

func (w *workspace) loadSweetAutoCompact() {
	w.sweetAutoCompactLoaded = true
	w.sweetAutoCompactChoice = sweetAutoCompactLabel(readSweetAutoCompact(w.sweetSettingsFile))
	w.sweetAutoCompactSeen = w.sweetAutoCompactChoice
}

func (w *workspace) sweetAutoCompactRow(c *ui.Context, tk tokens) {
	if !w.sweetAutoCompactLoaded {
		w.loadSweetAutoCompact()
	}
	off := locales.SettingsSweetAutoCompactOff()
	options := []string{off}
	for _, percent := range sweetAutoCompactPercents {
		options = append(options, strconv.Itoa(percent)+"%")
	}
	if w.sweetAutoCompactChoice != off {
		found := false
		for _, option := range options {
			if option == w.sweetAutoCompactChoice {
				found = true
				break
			}
		}
		if !found {
			options = append(options, w.sweetAutoCompactChoice)
		}
	}
	w.settingActionRow(c, tk,
		locales.SettingsSweetAutoCompact(),
		locales.SettingsSweetAutoCompactDetail(), func() {
			settingSelect(c, tk, &w.sweetAutoCompactChoice, options)
		})
	if w.sweetAutoCompactChoice == w.sweetAutoCompactSeen {
		return
	}
	percent := 0
	if w.sweetAutoCompactChoice != off {
		if n, err := strconv.Atoi(strings.TrimSuffix(w.sweetAutoCompactChoice, "%")); err == nil && n >= 1 && n <= 99 {
			percent = n
		}
	}
	if err := writeSweetAutoCompact(w.sweetSettingsFile, percent); err != nil {
		w.loadSweetAutoCompact()
		return
	}
	w.sweetAutoCompactSeen = w.sweetAutoCompactChoice
	w.maybeAutoCompactSweetApps()
}

// sweetPiVersionRow selects the agent runtime Sweet App launches: the
// original pi, the pi-rust port shipped beside it, or the bundled fx
// speaking ACP through the same Sweet UI.
func (w *workspace) sweetPiVersionRow(c *ui.Context, tk tokens) {
	// justgo is offered only when the binary is there, since it is not part of
	// every build.
	options := []string{piVersionOriginal, piVersionRust, piVersionFx}
	if bundledJustgoPath() != "" {
		options = append(options, piVersionJustgo)
	}
	if w.sweetPiVersionSeen == "" {
		w.sweetPiVersionChoice = piVersionOriginal
		switch w.settings.PiVersion {
		case piVersionRust, piVersionFx, piVersionJustgo:
			w.sweetPiVersionChoice = w.settings.PiVersion
		}
		w.sweetPiVersionSeen = w.sweetPiVersionChoice
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center).
		Tooltip(locales.SettingsSweetPiVersionDetail()).Children(func() {
		ui.Text(c, locales.SettingsSweetPiVersion()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		settingSelect(c, tk, &w.sweetPiVersionChoice, options)
	})
	if w.sweetPiVersionChoice == w.sweetPiVersionSeen {
		return
	}
	w.sweetPiVersionSeen = w.sweetPiVersionChoice
	w.settings.PiVersion = w.sweetPiVersionChoice
	w.settings.save()
	w.invalidateSettings()
}

// agentsPage is Settings › Agent: the agents Gexi launches and the one
// control each needs here. Today that is Sweet, which ships from its own
// release channel, so this page installs it and keeps it current.
func (w *workspace) agentsPage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsAgentAgents())
	settingsCard(c, tk, func() {
		w.sweetAgentRow(c, tk)
		if msg, warn := w.sweetAgentStatus(); msg != "" {
			cardDivider(c, tk)
			ui.Row(c).Padding(10, 16, 10, 16).Children(func() {
				color := tk.MutedForeground
				if warn {
					color = tk.Waiting
				}
				ui.Text(c, msg).FontSize(11).TextColor(color).Selectable()
			})
		}
		cardDivider(c, tk)
		w.sweetAutoCompactRow(c, tk)
		cardDivider(c, tk)
		w.sweetPiVersionRow(c, tk)
	})
	w.sweetStatsSection(c, tk)
}

func (w *workspace) sweetAgentRow(c *ui.Context, tk tokens) {
	title := locales.SettingsSweet()
	ui.Row(c).Padding(10, 16, 10, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		if src := agentLogoSource(agentSweet, tk); src != nil {
			ui.Image(c, src).Width(16).Height(16).IgnoreInput(true)
		}
		ui.Text(c, title).FontSize(13).TextColor(tk.Foreground).SingleLine()
		ui.Text(c, w.sweetAgentDetail()).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
		ui.Spacer(c)
		switch {
		case w.sweetInstalling:
			switch w.sweetStage {
			case sweetStageDownloading:
				settingPercentSlot(c, tk, title, w.sweetPercent)
			case sweetStageInstalling:
				settingLoadingSlot(c, tk, title, locales.SettingsSweetInstalling())
			default:
				settingLoadingSlot(c, tk, title, locales.SettingsSweetChecking())
			}
		case w.sweetChecking:
			settingLoadingSlot(c, tk, title, locales.SettingsSweetChecking())
		default:
			label, icon, action := w.sweetAgentAction()
			if icon != "" {
				settingIconActionSlot(c, tk, title, icon, label, action)
			} else {
				settingActionSlot(c, tk, title, label, action)
			}
		}
	})
}

// settingLoadingSlot is the Agent row's indeterminate working state: a
// loading mark where the button was, with no visible status text. label
// names the operation for assistive technology.
func settingLoadingSlot(c *ui.Context, tk tokens, id, label string) {
	settingControlSlot(c, id, "progress", func() {
		ui.Row(c).Height(28).Width(24).Shrink(0).Center().Children(func() {
			worktreeSpinner(c, tk, label)
		})
	})
}

// settingPercentSlot is a measured download: just the percentage, with no
// words, so the row stays quiet while it counts up.
func settingPercentSlot(c *ui.Context, tk tokens, id string, percent int) {
	percent = max(0, min(percent, 100))
	settingControlSlot(c, id, "progress", func() {
		ui.Row(c).Height(28).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Text(c, strconv.Itoa(percent)+"%").FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().ContentTransition(ui.ContentTransition{Numeric: true})
		})
	})
}
