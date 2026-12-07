package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/justdoswift/gexi/locales"
)

// A beta can go back to the release it came before.
//
// mygo's updater only ever installs a newer version (Check compares with
// update.Compare), so a downgrade cannot go through it. It goes through the
// installer the release publishes instead: `mygo build` writes install.sh
// with the update public key compiled in, the script checks the archive's
// Ed25519 signature against that key, and puts the bundle in place of the
// running one once the app quits. A beta therefore does what a user would do
// from a shell, with the script the project published.

// stableInstallerURL is the install script of the latest release, which is
// always a stable one: GitHub makes a release the latest only when it is
// neither a draft nor a pre-release.
const stableInstallerURL = "https://github.com/justdoswift/gexi/releases/latest/download/install.sh"

// stableBundleID is the identifier the published app has, the one the
// installer looks for. A development build has its own, so it is not the app
// the installer may replace.
const stableBundleID = "dev.gexi.app"

// betaBuild reports whether this build is a pre-release, as 0.1.0-beta.1
// is. Only a beta offers to go back to a release: a release has nothing
// below it to go back to.
func betaBuild() bool {
	return strings.Contains(strings.SplitN(Version, "+", 2)[0], "-")
}

// appBundleID is the identifier the bundle holding exe reports: the running
// app's own, which tells the release app from a development build.
func appBundleID(exe string) string {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	plist, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	return plistValue(plist, "CFBundleIdentifier")
}

// stableInstallOffered reports whether this app may replace itself with the
// latest release. Only the published app may: the installer replaces the app
// it finds by the published identifier, so a development build would hand it
// the user's installed one.
var stableInstallOffered = func() bool {
	exe, err := os.Executable()
	return err == nil && appBundleID(exe) == stableBundleID
}

// installStableRelease runs the installer of the latest release. It quits
// this app, replaces the bundle with the release and opens it, so this
// process is expected to end: the app the user runs next is the release the
// beta came before. Main thread.
func (w *workspace) installStableRelease() {
	path, err := downloadStableInstaller()
	if err != nil {
		log.Printf("gexi: going back to a release: %v", err)
		w.flash(locales.SettingsBackToStableFailed(err.Error()))
		return
	}
	// In a session of its own: the installer quits this app, and a child
	// that stays in the app's process group would be killed with it. Its
	// output goes to a log, since the app it reports to is quitting.
	logPath := filepath.Join(supportDir(), "install-stable.log")
	cmd := exec.Command("/bin/sh", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	logFile, err := os.Create(logPath)
	if err == nil {
		cmd.Stdout, cmd.Stderr = logFile, logFile
	}
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			logFile.Close()
		}
		log.Printf("gexi: going back to a release: %v", err)
		os.Remove(path)
		w.flash(locales.SettingsBackToStableFailed(err.Error()))
		return
	}
	// The installer holds its own descriptor; this one is only how it
	// started.
	if logFile != nil {
		logFile.Close()
	}
	go func() {
		cmd.Wait()
		os.Remove(path)
	}()
}

// downloadStableInstaller writes the installer of the latest release to a
// temporary file and returns its path.
func downloadStableInstaller() (string, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, stableInstallerURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", stableInstallerURL, resp.Status)
	}
	f, err := os.CreateTemp("", "gexi-install-*.sh")
	if err != nil {
		return "", err
	}
	path := f.Name()
	// The script checks the signature of what it installs, so a truncated
	// download fails there; the bound keeps a wrong URL from filling the
	// disk.
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 1<<20)); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	if err := os.Chmod(path, 0o755); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}
