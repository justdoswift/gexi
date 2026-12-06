package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// drawerWorkspace is a workspace with one project and a session, and the
// files drawer open on it, which is what the viewer draws over.
func drawerWorkspace(t *testing.T, dir string) *workspace {
	t.Helper()
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{
		settings:        defaultSettings(),
		Projects:        []*project{{ID: "p", Dir: dir, Sessions: []*session{{ID: "s", Root: leaf(&pane{ID: "pane"})}}}},
		SelectedSession: "s",
		gitInfo:         map[string]gitSummary{},
		gitBusy:         map[string]bool{},
		gitGen:          map[string]int{},
	}
	w.drawer.open = true
	w.drawer.shown = true
	w.drawer.tab = drawerTabFiles
	w.syncDrawerDir()
	return w
}

// drawerTester draws only the drawer, at the width a file opens at.
func drawerTester(w *workspace) *ui.Tester {
	view := func(c *ui.Context) {
		tk := themeTokens(c.Theme())
		ui.Row(c).Fill().Background(tk.Background).Children(func() {
			w.drawerView(c, tk)
		})
	}
	return ui.NewTester(view, 760, 640)
}

func writeDrawerFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeDrawerPNG(t *testing.T, dir, name string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{200, 40, 40, 255})
	var b strings.Builder
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	writeDrawerFile(t, dir, name, []byte(b.String()))
}

// TestDrawerLoadsTextMarkdownAndImages: the viewer reads a text file into the
// editor, a Markdown file into the editor with the preview flag, and a
// picture into an image; binary files keep the note they had.
func TestDrawerLoadsTextMarkdownAndImages(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "README.md", []byte("# Notes\n"))
	writeDrawerFile(t, dir, "main.go", []byte("package main\n"))
	writeDrawerFile(t, dir, "blob.bin", []byte("a\x00b"))
	writeDrawerPNG(t, dir, "pic.png", 3, 2)

	md := loadDrawerFile(dir, "README.md")
	if md.View == nil || !md.Editable || !md.Markdown {
		t.Fatalf("markdown: view %v editable %v markdown %v", md.View, md.Editable, md.Markdown)
	}
	if !md.View.ReadOnly {
		t.Fatal("markdown opened editable before Edit")
	}
	text := loadDrawerFile(dir, "main.go")
	if text.View == nil || !text.Editable || text.Markdown {
		t.Fatalf("text: view %v editable %v markdown %v", text.View, text.Editable, text.Markdown)
	}
	pic := loadDrawerFile(dir, "pic.png")
	if pic.Image == nil || pic.ImageW != 3 || pic.ImageH != 2 {
		t.Fatalf("image: %v at %vx%v", pic.Image, pic.ImageW, pic.ImageH)
	}
	blob := loadDrawerFile(dir, "blob.bin")
	if blob.View != nil || blob.Note == "" {
		t.Fatalf("binary: view %v note %q", blob.View, blob.Note)
	}
}

// TestDrawerMarkdownOpensTypesetAndTogglesToSource: a Markdown file opens as
// its text, not its markers, and Source puts the editor back.
func TestDrawerMarkdownOpensTypesetAndTogglesToSource(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "README.md", []byte("# Notes\n\nA paragraph with **bold**.\n"))
	w := drawerWorkspace(t, dir)
	w.drawer.file = loadDrawerFile(dir, "README.md")
	tester := drawerTester(w)
	tester.Frame()
	if !tester.HasText("Notes") || !tester.HasText("A paragraph with bold.") {
		t.Fatalf("the preview is not typeset: %q", tester.Texts())
	}
	if err := tester.Click("Source"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("A paragraph with bold.") {
		t.Fatalf("Source kept the preview: %q", tester.Texts())
	}
	if err := tester.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("A paragraph with bold.") {
		t.Fatalf("Preview did not come back: %q", tester.Texts())
	}
}

// TestDrawerEditsAndSavesInPlace: Edit gives the editor the keyboard, typing
// changes the file, and Save writes it back.
func TestDrawerEditsAndSavesInPlace(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "main.go", []byte("package main\n"))
	w := drawerWorkspace(t, dir)
	w.drawer.file = loadDrawerFile(dir, "main.go")
	tester := drawerTester(w)
	tester.Frame()
	if err := tester.Click("Edit"); err != nil {
		t.Fatal(err)
	}
	tester.Type("// typed\n")
	if !w.drawer.file.dirty() {
		t.Fatal("typing left the file clean")
	}
	if err := tester.Click("Save"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "// typed\npackage main\n" {
		t.Fatalf("saved %q", got)
	}
	if w.drawer.file.View.Buffer.Modified() {
		t.Fatal("the buffer is still modified after Save")
	}
}

// TestDrawerSaveUsesTheFilesOwnCheckout: a file keeps the folder it was
// opened from, so a save after the drawer moved to another project still
// lands in the right checkout.
func TestDrawerSaveUsesTheFilesOwnCheckout(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	writeDrawerFile(t, dir, "note.txt", []byte("one\n"))
	w := drawerWorkspace(t, dir)
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.file = f
	f.Editing = true
	f.View.ReadOnly = false
	f.View.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "two\n"})
	w.drawer.dir = other
	w.saveDrawerFile()
	data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "two\none\n" {
		t.Fatalf("saved %q", got)
	}
	if _, err := os.Stat(filepath.Join(other, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("the save touched the other checkout: %v", err)
	}
}

// TestDrawerKeepsDirtyFileWhenTheProjectMoves: switching projects with
// unsaved edits leaves the file open rather than dropping the edits.
func TestDrawerKeepsDirtyFileWhenTheProjectMoves(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "note.txt", []byte("one\n"))
	w := drawerWorkspace(t, dir)
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.file = f
	f.Editing = true
	f.View.ReadOnly = false
	f.View.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "two\n"})
	w.Projects[0].Dir = t.TempDir()
	w.syncDrawerDir()
	if w.drawer.file != f {
		t.Fatal("the project move dropped unsaved edits")
	}
}

// TestReplyTakesTheColumnFromADirtyDrawer: opening the reader over the
// drawer puts the file away first, so the two right-hand columns never
// stack. Without a window the discard is immediate.
func TestReplyTakesTheColumnFromADirtyDrawer(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "note.txt", []byte("one\n"))
	w := drawerWorkspace(t, dir)
	p := w.Projects[0].Sessions[0].Root.pane
	p.conversation = []paneMessage{{FromUser: true, Agent: agentClaude, Text: "hi"}}
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.file = f
	f.Editing = true
	f.View.ReadOnly = false
	f.View.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "two\n"})
	if !w.openReply(p) {
		t.Fatal("the reply reader did not open")
	}
	if !w.reply.open {
		t.Fatal("the reader is not open")
	}
	if w.drawer.open || w.drawer.file != nil {
		t.Fatal("the drawer stayed under the reader")
	}
}
