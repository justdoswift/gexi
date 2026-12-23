package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A path pasted as text belongs on an attachment chip, never in the draft.
func TestSweetPastedPaths(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"one path", file, []string{file}},
		{"quoted", "'" + file + "'", []string{file}},
		{"file url", "file://" + file, []string{file}},
		{"two paths", file + "\n" + other, []string{file, other}},
		{"prose", "帮我看看这个函数", nil},
		{"code", "fmt.Println(\"hi\")", nil},
		{"missing file", filepath.Join(dir, "nope.png"), nil},
		{"directory", dir, nil},
		{"mixed", file + "\nhello", nil},
	}
	for _, tc := range cases {
		got := sweetPastedPaths(tc.text)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
			}
		}
	}
}

// A pane reopened from the rail starts the transcript's end inset from the
// height the composer last measured, so its last rows do not show under the
// input for a frame and then jump up.
func TestSweetComposerHeightCarriesToNewPane(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{sweetComposerH: 132}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	a := newSweetApp(w, p)
	if a.composerH != 132 {
		t.Fatalf("composerH = %v, want the measured 132", a.composerH)
	}
	empty := newSweetApp(&workspace{}, &pane{ID: "q", ws: &workspace{}})
	if empty.composerH != 0 {
		t.Fatalf("fresh workspace composerH = %v, want 0", empty.composerH)
	}
}
