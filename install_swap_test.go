package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestHelperSwapsAndOpens drives the helper script the way the app does: a
// process that exits, a staged bundle, and the target. It proves the swap
// happens and the helper opens the new bundle, which is the step that was
// missing when the install downloaded and then did nothing.
func TestHelperSwapsAndOpens(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Gexi.app")
	if err := os.MkdirAll(filepath.Join(target, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(target, "Contents", "MacOS", "old"), []byte("old"), 0o755)

	work := filepath.Join(dir, "work")
	newBundle := filepath.Join(work, "Gexi.app")
	os.MkdirAll(filepath.Join(newBundle, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(newBundle, "Contents", "MacOS", "new"), []byte("new"), 0o755)

	// A process that exits on its own, standing in for the app.
	proc := exec.Command("/bin/sleep", "0.3")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	// The app is reaped as it exits, as launchd does for the real one: a
	// zombie still answers kill -0, and the helper would wait on it forever.
	go proc.Wait()
	script := installAfterExit
	// The helper opens the app at the end; point that at a marker so the
	// test does not launch anything.
	script = replaceOpen(script, filepath.Join(dir, "opened"))
	cmd := exec.Command("/bin/sh", "-c", script, "gexi-release", strconv.Itoa(proc.Process.Pid), target, newBundle, work)
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper: %v", err)
	}

	if _, err := os.Stat(filepath.Join(target, "Contents", "MacOS", "new")); err != nil {
		t.Fatalf("the staged bundle did not take the app's place: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "opened")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper did not open the app again")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func replaceOpen(script, marker string) string {
	return strings.Replace(script, `exec /usr/bin/open "$target"`, `: > "`+marker+`"`, 1)
}

// TestRealReleaseSwapsInTempDir downloads a real release, checks it, and
// runs the helper against a copy of an app bundle in a temp directory, with
// the open step pointed at a marker. It proves the whole chain ends with a
// swapped bundle and an app that is opened, without touching /Applications.
func TestRealReleaseSwapsInTempDir(t *testing.T) {
	if os.Getenv("GEXI_LIVE") == "" {
		t.Skip("set GEXI_LIVE=1")
	}
	m, err := fetchManifest(releaseManifestURL("v0.0.196"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The work directory is the app's own, beside the bundle in the real
	// run; the helper removes it once it is done, so it must not hold the
	// app it installs.
	work := filepath.Join(dir, "work")
	os.MkdirAll(work, 0o755)
	archive := filepath.Join(work, "r.tar.gz")
	if err := downloadVerified(m, archive); err != nil {
		t.Fatalf("verify: %v", err)
	}
	newBundle := filepath.Join(work, "Gexi.app")
	if err := extractBundle(archive, newBundle); err != nil {
		t.Fatalf("extract: %v", err)
	}
	// The bundle being replaced: an old copy of the same app.
	target := filepath.Join(dir, "installed", "Gexi.app")
	os.MkdirAll(filepath.Join(target, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(target, "Contents", "MacOS", "old"), []byte("old"), 0o755)

	proc := startSleep(t)
	script := strings.Replace(installAfterExit, `exec /usr/bin/open "$target"`, `: > "`+filepath.Join(dir, "opened")+`"`, 1)
	cmd := execCommand("/bin/sh", "-c", script, "gexi-release", strconv.Itoa(proc.Process.Pid), target, newBundle, work)
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "Contents", "MacOS", "old")); !os.IsNotExist(err) {
		t.Fatal("the old bundle is still in place")
	}
	if v := bundleVersion(filepath.Join(target, "Contents", "MacOS", "Gexi")); v != "0.0.196" {
		t.Fatalf("the app in place is %q, want 0.0.196", v)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "opened")); err == nil {
			t.Log("swapped and opened")
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper did not open the app")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func execCommand(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

// startSleep starts a process that exits by itself, standing in for the app,
// and reaps it as it goes: a zombie still answers kill -0.
func startSleep(t *testing.T) *exec.Cmd {
	t.Helper()
	proc := exec.Command("/bin/sleep", "0.4")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	go proc.Wait()
	return proc
}

// TestInvalidateRebuildsTheSidebar: a change posted by invalidate reaches
// the view on the next frame, which is what the sidebar follows. Before the
// change was posted it was bumped in place, and a bump from a terminal's
// output rebuilt the views inside that frame: the app panicked on launch.
func TestInvalidateRebuildsTheSidebar(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	w.Projects = []*project{{ID: "p1", Dir: t.TempDir(), Label: "before"}}
	tester := ui.NewTester(w.view, 900, 600)
	tester.Frame()
	if !tester.HasText("before") {
		t.Fatalf("the sidebar does not show the project: %v", tester.Texts())
	}
	w.Projects[0].Label = "after"
	w.invalidate()
	tester.Frame()
	tester.Frame()
	if !tester.HasText("after") {
		t.Fatalf("the sidebar did not follow the change: %v", tester.Texts())
	}
}
