package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func isolatedSweetFeed(t *testing.T, version string) (root, binDir string) {
	t.Helper()
	_, root, binDir = isolateSweetInstall(t)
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
	t.Cleanup(srv.Close)
	t.Setenv("SWEET_UPDATE_MANIFEST", srv.URL+"/manifest.json")
	return root, binDir
}

func waitForSweetAutoInstall(t *testing.T, w *workspace) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.sweetAutoMu.Lock()
		done := w.sweetAutoDone
		err := w.sweetAutoErr
		w.sweetAutoMu.Unlock()
		if done != nil {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for Sweet automatic install")
			}
		}
		if err != nil {
			t.Fatalf("Sweet automatic install failed: %v", err)
		}
		if sweetExecutable() != "sweet" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Sweet automatic install did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSweetAutoInstallForNewSweetPane(t *testing.T) {
	_, binDir := isolatedSweetFeed(t, "0.0.4")
	w := &workspace{settings: defaultSettings()}
	p, err := newPane(w, "auto-sweet", shellCommand("sweet --continue"), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !p.dormant || p.term != nil {
		t.Fatalf("pane launched before Sweet was installed: dormant=%v term=%v", p.dormant, p.term)
	}
	if p.wakeErr == nil {
		t.Fatal("pane has no waiting note while Sweet installs")
	}
	waitForSweetAutoInstall(t, w)
	if got := sweetInstalledVersion(); got != "0.0.4" {
		t.Fatalf("sweetInstalledVersion = %q, want 0.0.4", got)
	}
	if _, err := os.Stat(filepath.Join(binDir, "sweet")); err != nil {
		t.Fatalf("Sweet launcher was not installed: %v", err)
	}
	resolved := resolveAgentCommand(shellCommand("sweet --continue"))
	wantPrefix := shellQuote(sweetExecutable())
	if !strings.HasPrefix(resolved.launch[2], wantPrefix) {
		t.Fatalf("restored Sweet command = %q, want installed path %q", resolved.launch[2], wantPrefix)
	}
	if !strings.HasSuffix(resolved.launch[2], "--continue") {
		t.Fatalf("restored Sweet command lost --continue: %q", resolved.launch[2])
	}
}

func TestSweetAutoInstallWaitForApp(t *testing.T) {
	isolatedSweetFeed(t, "0.0.4")
	w := &workspace{}
	if err := w.waitSweetInstalled(); err != nil {
		t.Fatal(err)
	}
	if got := sweetInstalledVersion(); got != "0.0.4" {
		t.Fatalf("sweetInstalledVersion = %q, want 0.0.4", got)
	}
}

func TestSweetRestoreCommandUsesInstalledPath(t *testing.T) {
	home := isolateSweet(t)
	root := filepath.Join(home, ".local", "share", "sweet")
	bin := filepath.Join(root, "versions", "0.1.0", "bin", "sweet")
	writeExecutable(t, bin)
	if err := os.Symlink(filepath.Join("versions", "0.1.0"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	path := sweetExecutable()
	for _, raw := range []string{"sweet", "sweet --continue", "sweet --session abc123"} {
		resolved := resolveAgentCommand(shellCommand(raw))
		if !strings.HasPrefix(resolved.launch[2], shellQuote(path)) {
			t.Fatalf("%q resolved to %q, want installed path %q", raw, resolved.launch[2], path)
		}
	}
}

func TestCuaDriverOnPath(t *testing.T) {
	dir := t.TempDir()
	if cuaDriverOnPath(dir) {
		t.Fatal("empty directory reported cua-driver present")
	}
	writeExecutable(t, filepath.Join(dir, "cua-driver"))
	if !cuaDriverOnPath(dir) {
		t.Fatal("executable cua-driver was not found on PATH")
	}
}
