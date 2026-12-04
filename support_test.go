package main

import "testing"

// A GEXI_HOME that names the pane's own app folder was inherited from the
// shell the build was started in, not chosen for this instance.
func TestInheritedHome(t *testing.T) {
	t.Setenv("GEXI_SOCKET", "/x/Gexi/control.sock")
	if !inheritedHome("/x/Gexi") {
		t.Fatal("the pane's own folder reads as chosen")
	}
	if inheritedHome("/tmp/gexi-test") {
		t.Fatal("a folder the pane does not use reads as inherited")
	}
}

// An explicit GEXI_HOME outside gexi still chooses the folder, as a test
// harness relies on.
func TestSupportDirHonorsAnExplicitHome(t *testing.T) {
	t.Setenv("GEXI_HOME", "/tmp/gexi-test")
	t.Setenv("GEXI_SOCKET", "/x/Gexi/control.sock")
	if got := supportDir(); got != "/tmp/gexi-test" {
		t.Fatalf("support dir: %q", got)
	}
}

// An inherited GEXI_HOME is the other app's, so the build does not take it at
// its word. In a test the fallback is the test's own folder, which is never
// the installed app's: a test must not write over the user's settings.
func TestSupportDirIgnoresAnInheritedHome(t *testing.T) {
	t.Setenv("GEXI_HOME", "/x/Gexi")
	t.Setenv("GEXI_SOCKET", "/x/Gexi/control.sock")
	got := supportDir()
	if got == "/x/Gexi" {
		t.Fatalf("an inherited home was taken at its word: %q", got)
	}
	if got == installedSupportDir() {
		t.Fatalf("a test resolved to the app's own folder: %q", got)
	}
}
