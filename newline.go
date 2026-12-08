package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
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

// Moving to 0.1.0 from this line.
//
// 0.1.0 is a new version line, published as a pre-release, so the update
// check never offers it: a pre-release is never the latest release, and the
// check reads the latest one. A user on this line therefore has no way to
// reach it, which is what this one entry is for.
//
// It does what the updater does, from the manifest of the release: download
// the archive, check its size and the Ed25519 signature of its SHA-256, and
// put it in place of this app once this process exits. Going back is the
// business of 0.1.0, which offers the release it came before.

// goArch is the architecture suffix of this Mac's release archives.
func goArch() string {
	if runtime.GOARCH == "amd64" {
		return "amd64"
	}
	return runtime.GOARCH
}

// releaseManifestURL is the manifest of the archive of one release for this
// Mac. "" names the latest release, which is always a stable one.
var releaseManifestURL = func(tag string) string {
	if tag == "" {
		return "https://github.com/justdoswift/gexi/releases/latest/download/update-darwin-" + goArch() + ".json"
	}
	return "https://github.com/justdoswift/gexi/releases/download/" + tag + "/update-darwin-" + goArch() + ".json"
}

// releasesFeedURL is the repository's releases feed. A release is picked
// from it by version rather than from /releases/latest/: that path names the
// newest release of all once 0.1.0 settles, and the app would install the
// version it is running.
var releasesFeedURL = "https://github.com/justdoswift/gexi/releases.atom"

// newestReleaseTag is the tag of the newest release in the feed, pre-release
// or not: the entry is about the new line, whose releases are pre-releases
// until it settles.
func newestReleaseTag() (string, error) {
	resp, err := httpGet(releasesFeedURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", releasesFeedURL, resp.Status)
	}
	var feed struct {
		Entries []struct {
			Title string `xml:"title"`
			Links []struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&feed); err != nil {
		return "", fmt.Errorf("reading %s: %w", releasesFeedURL, err)
	}
	best, bestVersion := "", ""
	for _, e := range feed.Entries {
		// The tag, from the entry's link: a release's title is its name,
		// which mygo sets from the commit, as "v0.1.0-beta.4: Move to …".
		tag := strings.TrimSpace(e.Title)
		for _, l := range e.Links {
			if i := strings.LastIndex(l.Href, "/releases/tag/"); i >= 0 {
				tag = strings.TrimSpace(l.Href[i+len("/releases/tag/"):])
				break
			}
		}
		v := strings.TrimPrefix(tag, "v")
		if v == "" || v[0] < '0' || v[0] > '9' || !strings.Contains(v, ".") {
			continue
		}
		if best == "" || versionNewer(v, bestVersion) {
			best, bestVersion = tag, v
		}
	}
	if best == "" {
		return "", fmt.Errorf("%s lists no release", releasesFeedURL)
	}
	return best, nil
}

// publishedUpdateKey is the Ed25519 public key the releases are signed with,
// as mygo.json publishes it: the key the updater checks with, so an archive
// that passes here is one the updater would install.
const publishedUpdateKey = "n2m6KYnuZ5wMY6X1ADIx2KdSY0vVjE5+BvL78/5vZsw="

// releaseManifest is the part of a published update manifest this app reads.
type releaseManifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

// installNewLine installs the newest release of the next line, after the
// user agreed to it. The tag is read when the button is pressed, so the
// entry leads to whatever the newest beta is at the time. Main thread, and
// it only starts the work: the archive is tens of megabytes, so it is
// downloaded, checked and unpacked off this thread, whose blocking is the
// whole app seizing up.
func (w *workspace) installNewLine() {
	if !w.installingNewLine.CompareAndSwap(false, true) {
		return
	}
	w.newLineProgress = locales.SettingsNewLineDownloading()
	w.invalidate()
	go func() {
		err := func() error {
			tag, err := newestReleaseTag()
			if err != nil {
				return err
			}
			return stageRelease(releaseManifestURL(tag), func(step string) {
				w.onMainQuiet(func() {
					w.newLineProgress = step
					w.invalidate()
				})
			})
		}()
		// Cleared here, not in a callback: a failed download has to leave
		// the row usable whether or not the UI loop runs.
		w.installingNewLine.Store(false)
		if err != nil {
			log.Printf("gexi: installing the new line: %v", err)
			w.onMainQuiet(func() {
				w.flash(locales.SettingsNewLineFailed(err.Error()))
				w.invalidate()
			})
			return
		}
		// The staged bundle takes this app's place once it exits, so this
		// app has to exit: the helper waits for that, swaps, and opens the
		// new one. Without this the download finished and nothing happened.
		// Quit, not Relaunch: Relaunch would open the bundle that is still
		// on disk, the old one, before the helper swaps it.
		log.Printf("gexi: the new line is staged; quitting to install it")
		mygo.App.Quit()
	}()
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

// stageRelease downloads and checks the release the manifest names, and
// starts the helper that puts it in place once this process exits. progress,
// when set, is told each step it takes. Off the UI thread: it downloads tens
// of megabytes.
func stageRelease(manifestURL string, progress func(string)) error {
	if progress == nil {
		progress = func(string) {}
	}
	target, err := appBundlePath()
	if err != nil {
		return err
	}
	m, err := fetchManifest(manifestURL)
	if err != nil {
		return err
	}
	progress(locales.SettingsNewLineDownloading())
	work, err := os.MkdirTemp("", "gexi-release-")
	if err != nil {
		return err
	}
	archive := filepath.Join(work, "release.tar.gz")
	if err := downloadVerified(m, archive); err != nil {
		os.RemoveAll(work)
		return err
	}
	progress(locales.SettingsNewLineInstalling())
	newBundle := filepath.Join(work, "Gexi.app")
	if err := extractBundle(archive, newBundle); err != nil {
		os.RemoveAll(work)
		return err
	}
	cmd := exec.Command("/bin/sh", "-c", installAfterExit, "gexi-release", fmt.Sprint(os.Getpid()), target, newBundle, work)
	// In a session of its own: the helper waits for this app to exit, and a
	// child in the app's process group would go with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if out, err := os.Create(filepath.Join(supportDir(), "install-release.log")); err == nil {
		cmd.Stdout, cmd.Stderr = out, out
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(work)
		return err
	}
	return nil
}

// installAfterExit is the script that swaps the staged bundle in once the
// app exits, putting the old one back if the new one cannot take its place,
// and opens the app again. Opening it after the swap gives the new version
// the app's own tile in the Dock.
const installAfterExit = `pid=$1 target=$2 new=$3 work=$4
trap '' HUP
while kill -0 "$pid" 2>/dev/null; do sleep 0.05; done
if mv "$target" "$work/old"; then
	mv "$new" "$target" || mv "$work/old" "$target"
fi
rm -rf "$work"
exec /usr/bin/open "$target"
`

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
			i := strings.IndexByte(name, '/')
			if i <= 0 || !strings.HasSuffix(name[:i], ".app") {
				return fmt.Errorf("the archive does not start with an app bundle: %q", name)
			}
			root = name[:i]
		}
		if name != root && !strings.HasPrefix(name, root+"/") {
			return fmt.Errorf("the archive holds %q, outside %s", name, root)
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(name, root), "/")
		dest := filepath.Join(dir, rel)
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
			os.Remove(dest)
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

func httpGet(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}
