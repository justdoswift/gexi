package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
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
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tk.Background)).Children(func() {
			w.drawerView(tk)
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
	p.conversation = []paneMessage{{FromUser: true, Agent: agentSweetBolt, Text: "hi"}}
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.addTab(f)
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

// TestDrawerTreeIndexesChanges: the files tree reads each file's status and
// each folder's dirtiness from the change list, without scanning it per row.
func TestDrawerTreeIndexesChanges(t *testing.T) {
	var d drawerState
	d.setChanges([]changedFile{
		{Path: "src/a.go", Status: 'M', Added: 2, Deleted: 1},
		{Path: "README.md", Status: 'A'},
		{Path: "docs/x/y.md", Status: 'U'},
	})
	if got := d.byPath["src/a.go"]; got.Status != 'M' || got.Added != 2 || got.Deleted != 1 {
		t.Fatalf("src/a.go = %+v", got)
	}
	for _, dir := range []string{"src", "docs", "docs/x"} {
		if !d.dirtyDirs[dir] {
			t.Fatalf("%s is not marked dirty: %v", dir, d.dirtyDirs)
		}
	}
	if d.dirtyDirs["docs/y"] {
		t.Fatal("a file was read as a folder")
	}
	d.setChanges(nil)
	if d.byPath != nil || d.dirtyDirs != nil {
		t.Fatal("an empty read kept the old index")
	}
}

// TestDrawerReloadsAChangedFile: a file another program wrote shows without
// reopening it.
func TestDrawerReloadsAChangedFile(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "note.txt", []byte("one\n"))
	w := drawerWorkspace(t, dir)
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.addTab(f)
	writeDrawerFile(t, dir, "note.txt", []byte("two\n"))
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "note.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	w.reloadDrawerFile()
	if got := f.View.Buffer.String(); got != "two\n" {
		t.Fatalf("reloaded %q", got)
	}
}

// TestDrawerReloadLeavesUnsavedEdits: the editor's unsaved words win over a
// write on disk until they are saved or dropped.
func TestDrawerReloadLeavesUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "note.txt", []byte("one\n"))
	w := drawerWorkspace(t, dir)
	f := loadDrawerFile(dir, "note.txt")
	w.drawer.addTab(f)
	f.Editing = true
	f.View.ReadOnly = false
	f.View.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "mine\n"})
	writeDrawerFile(t, dir, "note.txt", []byte("theirs\n"))
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "note.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	w.reloadDrawerFile()
	if got := f.View.Buffer.String(); got != "mine\none\n" {
		t.Fatalf("the reload dropped unsaved edits: %q", got)
	}
}

func TestSplitFileQuery(t *testing.T) {
	cases := []struct {
		in   string
		path string
		line int
	}{
		{"drawer.go", "drawer.go", 0},
		{"drawer.go:42", "drawer.go", 42},
		{"a:b", "a:b", 0},
		{"foo:0", "foo:0", 0},
		{"foo:", "foo:", 0},
		{"  main.go:7  ", "main.go", 7},
	}
	for _, c := range cases {
		path, line := splitFileQuery(c.in)
		if path != c.path || line != c.line {
			t.Errorf("splitFileQuery(%q) = %q, %d; want %q, %d", c.in, path, line, c.path, c.line)
		}
	}
}

func TestFuzzyFileScore(t *testing.T) {
	if _, ok := fuzzyFileScore("drawer_find.go", "df"); !ok {
		t.Fatal("df did not match drawer_find.go")
	}
	if _, ok := fuzzyFileScore("README.md", "zz"); ok {
		t.Fatal("zz matched README.md")
	}
	short, _ := fuzzyFileScore("drawer_find.go", "find")
	long, _ := fuzzyFileScore("docs/deep/drawer_find.go", "find")
	if short <= long {
		t.Fatalf("a shorter path did not rank first: %d vs %d", short, long)
	}
}

// TestListProjectFilesUsesGit: tracked and untracked files are offered,
// ignored ones are not.
func TestListProjectFilesUsesGit(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "a@b")
	run("config", "user.name", "a")
	writeDrawerFile(t, dir, "main.go", []byte("package main\n"))
	writeDrawerFile(t, dir, ".gitignore", []byte("secret.log\n"))
	run("add", ".")
	run("commit", "-qm", "init")
	writeDrawerFile(t, dir, "notes.md", []byte("hi\n"))
	writeDrawerFile(t, dir, "secret.log", []byte("no\n"))
	files, err := listProjectFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(files, "\n")
	for _, want := range []string{"main.go", "notes.md"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s is missing from %q", want, got)
		}
	}
	if strings.Contains(got, "secret.log") {
		t.Fatalf("an ignored file was offered: %q", got)
	}
}

// TestListProjectFilesWalksAFolder: outside Git, the finder walks the folder
// and leaves its build piles alone.
func TestListProjectFilesWalksAFolder(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "a.txt", []byte("a"))
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeDrawerFile(t, filepath.Join(dir, "node_modules", "pkg"), "x.js", []byte("x"))
	files, err := listProjectFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(files, "\n")
	if !strings.Contains(got, "a.txt") {
		t.Fatalf("a.txt is missing from %q", got)
	}
	if strings.Contains(got, "x.js") {
		t.Fatalf("node_modules was walked: %q", got)
	}
}

// TestOpenDrawerPathOpensTheFilesTab: Go to File's choice opens the drawer
// on the tree, with the file over it.
func TestOpenDrawerPathOpensTheFilesTab(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "main.go", []byte("package main\n"))
	w := drawerWorkspace(t, dir)
	w.drawer.open = false
	w.openDrawerPathNow("main.go", 0)
	if !w.drawer.open || w.drawer.tab != drawerTabFiles {
		t.Fatal("the drawer did not open on the files tab")
	}
	if w.drawer.file == nil || w.drawer.file.Path != "main.go" {
		t.Fatalf("the file did not open: %+v", w.drawer.file)
	}
}

// TestFileFinderDialogListsMatches: the dialog draws the query's head.
func TestFileFinderDialogListsMatches(t *testing.T) {
	w := &workspace{}
	w.drawer.find.open = true
	w.drawer.find.files = []string{"main.go", "README.md", "docs/main.md"}
	w.drawer.find.query = "main"
	w.filterFileFinder()
	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w.fileFinderDialog(tk)
	}, 700, 500)
	tester.Frame()
	if !tester.HasText("main.go") || !tester.HasText("docs/main.md") {
		t.Fatalf("the finder's rows are missing: %q", tester.Texts())
	}
	if tester.HasText("README.md") {
		t.Fatalf("a non-match was drawn: %q", tester.Texts())
	}
}

// TestDrawerFilesOpenInTabs: opening a file adds a tab, opening it again
// selects the tab it already has, and closing one hands the screen to its
// neighbour.
func TestDrawerFilesOpenInTabs(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "a.go", []byte("package a\n"))
	writeDrawerFile(t, dir, "b.go", []byte("package b\n"))
	w := drawerWorkspace(t, dir)
	w.openFileAt(dir, "a.go", 0)
	w.openFileAt(dir, "b.go", 0)
	if len(w.drawer.tabs) != 2 || w.drawer.file == nil || w.drawer.file.Path != "b.go" {
		t.Fatalf("tabs = %d, active = %+v", len(w.drawer.tabs), w.drawer.file)
	}
	w.openFileAt(dir, "a.go", 0)
	if len(w.drawer.tabs) != 2 || w.drawer.file.Path != "a.go" {
		t.Fatalf("reopening made a tab: %d, active %+v", len(w.drawer.tabs), w.drawer.file)
	}
	w.closeDrawerTab(w.drawer.file)
	if len(w.drawer.tabs) != 1 || w.drawer.file == nil || w.drawer.file.Path != "b.go" {
		t.Fatalf("closing a tab left %d, active %+v", len(w.drawer.tabs), w.drawer.file)
	}
	w.closeDrawerTab(w.drawer.file)
	if len(w.drawer.tabs) != 0 || w.drawer.file != nil {
		t.Fatalf("the last tab left %d, active %+v", len(w.drawer.tabs), w.drawer.file)
	}
}

// TestDrawerBackKeepsTabs: the back arrow shows the list but leaves the open
// tabs in the strip.
func TestDrawerBackKeepsTabs(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "a.go", []byte("package a\n"))
	w := drawerWorkspace(t, dir)
	w.openFileAt(dir, "a.go", 0)
	w.closeDrawerFile()
	if w.drawer.file != nil {
		t.Fatal("back left the file on screen")
	}
	if len(w.drawer.tabs) != 1 {
		t.Fatalf("back dropped the tab: %d", len(w.drawer.tabs))
	}
}

// TestDrawerTextComparesWithHead: a file's editor gets HEAD as its base, so
// the gutter marks the lines the checkout changed.
func TestDrawerTextComparesWithHead(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "a@b")
	run("config", "user.name", "a")
	writeDrawerFile(t, dir, "a.txt", []byte("one\n"))
	run("add", ".")
	run("commit", "-qm", "init")
	writeDrawerFile(t, dir, "a.txt", []byte("two\n"))
	f := loadDrawerFile(dir, "a.txt")
	if f.View == nil || f.View.DiffBase == nil {
		t.Fatal("the editor has no base to mark changes against")
	}
	if got := f.View.DiffBase.String(); got != "one\n" {
		t.Fatalf("base = %q, want HEAD's text", got)
	}
}

// TestDrawerTabShortcutSelectsATab: Cmd+2 brings the second tab forward.
func TestDrawerTabShortcutSelectsATab(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "a.go", []byte("package a\n"))
	writeDrawerFile(t, dir, "b.go", []byte("package b\n"))
	w := drawerWorkspace(t, dir)
	a := loadDrawerFile(dir, "a.go")
	b := loadDrawerFile(dir, "b.go")
	w.drawer.addTab(a)
	w.drawer.addTab(b)
	tester := drawerTester(w)
	tester.Frame()
	tester.Key(ui.Cmd, ui.Key1)
	tester.Frame()
	if w.drawer.file != a {
		t.Fatalf("Cmd+1 chose %+v, want a.go", w.drawer.file)
	}
	tester.Key(ui.Cmd, ui.Key2)
	tester.Frame()
	if w.drawer.file != b {
		t.Fatalf("Cmd+2 chose %+v, want b.go", w.drawer.file)
	}
}
