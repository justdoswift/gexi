package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/egoist/mygo"

	"github.com/justdoswift/gexi/locales"
)

// Going back to an earlier release.
//
// mygo's updater installs only versions newer than the one running (its
// Check compares with update.Compare and returns on anything not newer), so
// a beta that wants the release it came before cannot use it. It also
// cannot use the install script the release publishes: that script installs
// the latest release, which is the version the user is trying to leave. So
// the app installs the archive itself, from the manifest published with the
// release, checking it the way the updater does: size, then the Ed25519
// signature of the SHA-256 of the archive.
//
// The archive takes the bundle's place after this process exits, by the same
// kind of helper the updater stages: a bundle swapped under a running app
// leaves the Dock with the old tile and a new one beside it.

// stableReleaseTag is the release a beta goes back to: the newest one of
// the 0.0.x line, read from the releases feed each time. It is read rather
// than taken from /releases/latest/, which names 0.1.0 itself once that
// settles, and read rather than named, so a beta goes back to the newest
// 0.0.x release instead of the one that was newest when the beta was built.
//
// It is a variable so a test can name the release it reads.
var stableReleaseTag = func() (string, error) {
	return newestStableTag(context.Background(), updateAtomURL)
}

// releaseManifestURL is the manifest of the archive of one release for this
// Mac.
func releaseManifestURL(tag string) string {
	return "https://github.com/justdoswift/gexi/releases/download/" + tag + "/update-darwin-" + goArch() + ".json"
}

func goArch() string {
	if runtime.GOARCH == "amd64" {
		return "amd64"
	}
	return runtime.GOARCH
}

// stableBundleID is the identifier the published app has, the one the
// installer looks for. A development build has its own, so it is not the app
// the installer may replace.
const stableBundleID = "dev.gexi.app"

// betaBuild reports whether this build is a pre-release, as 0.1.0-beta.1
// is. Only a beta offers to go back to a release: a release has nothing
// below it to go back to.
func betaBuild() bool {
	return isBetaVersion(Version)
}

// isBetaVersion reports whether a version names a pre-release: a "-" before
// any build metadata, as 0.1.0-beta.1 does and 0.0.194 does not.
func isBetaVersion(version string) bool {
	return strings.Contains(strings.SplitN(version, "+", 2)[0], "-")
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

// stableInstallOffered reports whether this app may replace itself with
// another release. Only the published app may: a development build is not
// installed where the app it runs as lives.
var stableInstallOffered = func() bool {
	exe, err := os.Executable()
	return err == nil && appBundleID(exe) == stableBundleID
}

// appBundlePath is the bundle of the running app: the .app that holds its
// executable.
func appBundlePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(exe))), nil
}

// publishedUpdateKey is the Ed25519 public key the releases are signed with,
// as mygo.json publishes it. It is the key the updater checks with, so an
// archive that passes here is one the updater would install.
const publishedUpdateKey = "n2m6KYnuZ5wMY6X1ADIx2KdSY0vVjE5+BvL78/5vZsw="

// releaseManifest is the part of a published update manifest this app reads.
type releaseManifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

// installRelease downloads the release the manifest names, checks it, and
// leaves it in place of this app once this app has exited. Main thread, and
// it only starts the work: the archive is tens of megabytes, so it is
// downloaded, checked and unpacked off this thread, whose blocking is the
// whole app seizing up.
func (w *workspace) installRelease(manifestURL, what string) {
	if !w.installingRelease.CompareAndSwap(false, true) {
		return
	}
	w.releaseProgress = locales.SettingsReleaseDownloading()
	w.releaseError = ""
	w.invalidate()
	go func() {
		_, err := stageRelease(manifestURL, func(step string) {
			w.onMainQuiet(func() {
				w.releaseProgress = step
				w.invalidate()
			})
		})
		// Cleared here, not in a callback: a failed download has to leave
		// the row usable whether or not the UI loop runs.
		w.installingRelease.Store(false)
		if err != nil {
			log.Printf("gexi: installing %s: %v", what, err)
			w.onMainQuiet(func() {
				w.releaseError = locales.SettingsBackToStableFailed(err.Error())
				w.flash(w.releaseError)
				w.invalidate()
			})
			return
		}
		// The staged bundle takes this app's place once it exits, so this
		// app has to exit: the helper waits for that, swaps, and opens the
		// new one. Without this the download finished and nothing happened.
		// Quit, not Relaunch: Relaunch would open the bundle that is still
		// on disk, the old one, before the helper swaps it.
		log.Printf("gexi: %s is staged; quitting to install it", what)
		mygo.App.Quit()
	}()
}

// stageRelease downloads and checks the release the manifest names, and
// starts the helper that puts it in place once this process exits.
func stageRelease(manifestURL string, progress func(string)) (string, error) {
	if progress == nil {
		progress = func(string) {}
	}
	target, err := appBundlePath()
	if err != nil {
		return "", err
	}
	m, err := fetchManifest(manifestURL)
	if err != nil {
		return "", err
	}
	work, err := os.MkdirTemp("", "gexi-release-")
	if err != nil {
		return "", err
	}
	progress(locales.SettingsReleaseDownloading())
	archive := filepath.Join(work, "release.tar.gz")
	if err := downloadVerified(m, archive); err != nil {
		os.RemoveAll(work)
		return "", err
	}
	progress(locales.SettingsReleaseInstalling())
	newBundle := filepath.Join(work, "Gexi.app")
	if err := extractBundle(archive, newBundle); err != nil {
		os.RemoveAll(work)
		return "", err
	}
	// The bundle it replaces must be the app this one runs as, not another
	// app that happens to sit where this one does.
	if id := bundleIDAt(target); id != "" && id != stableBundleID {
		os.RemoveAll(work)
		return "", fmt.Errorf("%s is not gexi", target)
	}
	cmd := exec.Command("/bin/sh", "-c", installAfterExit, "gexi-release", fmt.Sprint(os.Getpid()), target, newBundle, work)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if out, err := os.Create(filepath.Join(supportDir(), "install-release.log")); err == nil {
		cmd.Stdout, cmd.Stderr = out, out
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(work)
		return "", err
	}
	return work, nil
}

// installAfterExit is the script that swaps the staged bundle in once the
// app exits, putting the old one back if the new one cannot take its place,
// and opens the app again. The app is opened after the swap, so the Dock
// gives the new version the app's own tile.
const installAfterExit = `pid=$1 target=$2 new=$3 work=$4
trap '' HUP
while kill -0 "$pid" 2>/dev/null; do sleep 0.05; done
if mv "$target" "$work/old"; then
	mv "$new" "$target" || mv "$work/old" "$target"
fi
rm -rf "$work"
exec /usr/bin/open "$target"
`

// fetchManifest reads a release's manifest.
func fetchManifest(url string) (releaseManifest, error) {
	var m releaseManifest
	resp, err := httpGet(url)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("%s: %s", url, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return m, fmt.Errorf("reading %s: %w", url, err)
	}
	if m.URL == "" || m.Signature == "" || m.Size <= 0 {
		return m, fmt.Errorf("the manifest at %s names no signed archive", url)
	}
	return m, nil
}

// downloadVerified fetches the archive the manifest names into path, and
// fails unless it has the manifest's size and signature: a partial or
// altered archive is never installed.
func downloadVerified(m releaseManifest, path string) error {
	resp, err := httpGet(m.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", m.URL, resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, m.Size+1))
	if err != nil {
		return err
	}
	if n != m.Size {
		return fmt.Errorf("%s has %d bytes, the manifest names %d", m.URL, n, m.Size)
	}
	key, err := base64.StdEncoding.DecodeString(publishedUpdateKey)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(key), h.Sum(nil), sig) {
		return fmt.Errorf("%s is not signed with the key of gexi", m.URL)
	}
	return nil
}

// extractBundle unpacks the archive into dir. Every entry has to sit inside
// the one app bundle, as the updater requires of an archive it installs.
func extractBundle(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var root string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := filepath.ToSlash(h.Name)
		if root == "" {
			if i := strings.IndexByte(name, '/'); i > 0 {
				root = name[:i]
			} else {
				return fmt.Errorf("the archive starts with %q, not an app bundle", name)
			}
			if !strings.HasSuffix(root, ".app") {
				return fmt.Errorf("the archive holds %q, not an app bundle", root)
			}
		}
		if name != root && !strings.HasPrefix(name, root+"/") {
			return fmt.Errorf("the archive holds %q, outside %s", name, root)
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(name, root), "/")
		dest := filepath.Join(dir, rel)
		if !strings.HasPrefix(dest, dir) {
			return fmt.Errorf("the archive holds %q, outside the bundle", name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(h.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(h.Linkname, dest); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "Contents", "MacOS")); err != nil {
		return fmt.Errorf("the archive holds no app bundle")
	}
	return nil
}

// bundleIDAt is the identifier a bundle reports, or "" when it has no
// Info.plist.
func bundleIDAt(bundle string) string {
	plist, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	return plistValue(plist, "CFBundleIdentifier")
}

func httpGet(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}
