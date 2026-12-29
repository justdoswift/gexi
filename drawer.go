package main

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuin/goldmark/ast"
	gtext "github.com/yuin/goldmark/text"

	"github.com/justdoswift/gexi/locales"
)

// The files drawer is the right-hand column Rex shows: a list of the working
// tree's changes or of the project's files, and, over it, one file's diff or
// text. It slides in over the canvas like a drawer, so opening it never
// reshuffles the panes.
//
// It reads local projects only.

const (
	drawerTabChanges = iota
	drawerTabFiles

	drawerListWidth float32 = 320
	drawerFileWidth float32 = 620
)

// The two scopes of the changes tab: the working tree's uncommitted work, and
// everything the branch would bring to its base.
const (
	drawerScopeWorktree = iota
	drawerScopeBranch
)

// drawerEntry is one row of the files tree. path is relative to the project,
// slash-separated as the tree walks it.
type drawerEntry struct {
	name string
	path string
	dir  bool
}

// drawerFile is the file shown over the list: a diff for a change, or a
// file from the tree — its text (editable, with a rendered Markdown preview
// when it is one), its picture, or why it has neither.
type drawerFile struct {
	Path string
	// Dir is the checkout the file was opened from, so a save still lands
	// in the right place after the drawer has moved to another project.
	Dir   string
	Diff  *editor.DiffState
	View  *editor.State
	Note  string
	Ready bool

	// What the list said about it, so the file's own header carries the same
	// mark and counts as its row did.
	Status  byte
	Added   int
	Deleted int

	// A text file can be edited in place; an image cannot.
	Editable bool
	Editing  bool
	// focusEditor asks the next frame to put the keyboard in the editor,
	// which clicking Edit should do without a second click.
	focusEditor bool

	// Markdown files open as typeset text, and Raw switches to the source.
	// doc and source are the parse, made when the preview first shows it.
	Markdown bool
	Raw      bool
	doc      ast.Node
	source   []byte

	// An image opens as its picture, fitted to the drawer's width.
	Image          ui.ImageSource
	ImageW, ImageH float32

	// scroll is where a Markdown preview or an image is scrolled.
	scroll *ui.ScrollState

	// gen counts the reads of what the body shows: a file read again, a
	// preview parsed again. The view is made once, so the body is made anew
	// when this changes, and left alone while the editor is typed in.
	gen int

	// modTime and size are the file as it was read or saved, so the poll
	// can tell an agent's edit from the frame's own state.
	modTime time.Time
	size    int64

	// rev is the commit a diff was read against; a file's tab leaves it
	// empty. Two diffs of one path against different bases are two tabs.
	rev string
}

// dirty reports unsaved edits in the open file.
func (f *drawerFile) dirty() bool {
	return f != nil && f.Editing && f.View != nil && f.View.Buffer != nil &&
		f.View.Buffer.Modified()
}

// scrollState is where the file's preview or picture is scrolled, made the
// first time it shows: 1.0's scroll is the app's own state, so it outlives the
// element a rebuild makes.
func (f *drawerFile) scrollState() *ui.ScrollState {
	if f.scroll == nil {
		f.scroll = ui.NewScrollState()
	}
	return f.scroll
}

// drawerBodyKind is which of a file's views the drawer shows over the list.
type drawerBodyKind int

const (
	drawerBodyLoading drawerBodyKind = iota
	drawerBodyNote
	drawerBodyDiff
	drawerBodyImage
	drawerBodyMarkdown
	drawerBodySource
)

// bodyKind is what the file shows now.
func (f *drawerFile) bodyKind() drawerBodyKind {
	switch {
	case f.Note != "":
		return drawerBodyNote
	case f.Diff != nil:
		return drawerBodyDiff
	case f.Image != nil:
		return drawerBodyImage
	case f.View != nil:
		if f.Markdown && !f.Raw && !f.Editing {
			return drawerBodyMarkdown
		}
		return drawerBodySource
	default:
		return drawerBodyLoading
	}
}

// bodyKey is what decides how the body is made: the file, which of its views
// shows, and the read it shows. The editor is left alone by a read of some
// other part of the app, and by the hand entering and leaving it, so typing
// keeps the keyboard and the caret.
type drawerBodyKey struct {
	file *drawerFile
	kind drawerBodyKind
	gen  int
}

func (f *drawerFile) bodyKey() drawerBodyKey {
	k := drawerBodyKey{file: f, kind: f.bodyKind()}
	if k.kind != drawerBodySource {
		// The editor follows the buffer it holds; a preview or a picture
		// is made of the read, so a new read makes it anew.
		k.gen = f.gen
	}
	return k
}

// markdownDoc parses the file's current text once for the preview.
func (f *drawerFile) markdownDoc() (ast.Node, []byte) {
	if f.doc == nil && f.View != nil && f.View.Buffer != nil {
		f.source = []byte(f.View.Buffer.String())
		f.doc = replyMarkdown.Parser().Parse(gtext.NewReader(f.source))
	}
	return f.doc, f.source
}

// drawerState is everything the drawer keeps between frames, and what the
// next launch restores.
type drawerState struct {
	open    bool
	closing bool
	shown   bool
	tab     int

	listWidth float32
	fileWidth float32

	// The list's project, and what it read there.
	dir     string
	changes []changedFile
	err     string
	// byPath and dirtyDirs are changes indexed for the files tree: each
	// changed file by its path, and every folder above one, so a row knows
	// its colour without scanning the list.
	byPath    map[string]changedFile
	dirtyDirs map[string]bool

	// The changes tab's scope, and the branch side's own read: the files the
	// branch would bring to base, the merge base their old side comes from,
	// and the base branch's name for the row's hint.
	scope       int
	branchFiles []changedFile
	branchErr   string
	branchBusy  bool
	branchGen   int
	branchName  string
	branchBase  string
	branchDir   string

	// The files tree: the folders opened, and the listings read so far.
	expanded map[string]bool
	dirs     map[string][]drawerEntry

	// tabs are the files open over the list, in the order their tab strip
	// shows them, and file is the one on screen; nil shows the list.
	tabs      []*drawerFile
	file      *drawerFile
	tabScroll *ui.ScrollState

	// Where the list under the tabs is scrolled, by tab: the view is made
	// once, so the scroll is kept here rather than in the element a rebuild
	// makes anew.
	changesScroll *ui.ScrollState
	filesScroll   *ui.ScrollState

	// Go to File's dialog: its query and the project's files.
	find fileFinderState
}

// tabStripScroll is where the open files' strip is scrolled.
func (d *drawerState) tabStripScroll() *ui.ScrollState {
	if d.tabScroll == nil {
		d.tabScroll = ui.NewScrollState()
	}
	return d.tabScroll
}

// listScroll is where the changes list or the files tree is scrolled.
func (d *drawerState) listScroll() *ui.ScrollState {
	if d.tab == drawerTabFiles {
		if d.filesScroll == nil {
			d.filesScroll = ui.NewScrollState()
		}
		return d.filesScroll
	}
	if d.changesScroll == nil {
		d.changesScroll = ui.NewScrollState()
	}
	return d.changesScroll
}

// findTab returns the open tab for a path and mode, or nil. A file and a
// diff of the same path are different tabs, as are diffs against different
// revisions.
func (d *drawerState) findTab(dir, path string, diff bool, rev string) *drawerFile {
	for _, f := range d.tabs {
		if f.Dir == dir && f.Path == path && (f.Diff != nil) == diff && f.rev == rev {
			return f
		}
	}
	return nil
}

// hasTab reports whether f is still one of the open tabs, so a read that
// lands after its tab closed is dropped.
func (d *drawerState) hasTab(f *drawerFile) bool {
	for _, have := range d.tabs {
		if have == f {
			return true
		}
	}
	return false
}

// addTab puts f at the end of the strip and on screen.
func (d *drawerState) addTab(f *drawerFile) {
	d.tabs = append(d.tabs, f)
	d.file = f
}

// removeTab takes f out of the strip, handing the screen to the tab beside
// it, or back to the list when it was the last.
func (d *drawerState) removeTab(f *drawerFile) {
	for i, have := range d.tabs {
		if have != f {
			continue
		}
		d.tabs = append(d.tabs[:i], d.tabs[i+1:]...)
		if d.file == f {
			if len(d.tabs) == 0 {
				d.file = nil
			} else {
				d.file = d.tabs[min(i, len(d.tabs)-1)]
			}
		}
		return
	}
}

// dirtyTab is the first open tab with unsaved edits, or nil.
func (d *drawerState) dirtyTab() *drawerFile {
	for _, f := range d.tabs {
		if f.dirty() {
			return f
		}
	}
	return nil
}

// dirtyTabs counts the open tabs with unsaved edits.
func (d *drawerState) dirtyTabs() int {
	n := 0
	for _, f := range d.tabs {
		if f.dirty() {
			n++
		}
	}
	return n
}

func (d *drawerState) width() float32 {
	if d.file != nil {
		if d.fileWidth <= 0 {
			return drawerFileWidth
		}
		return d.fileWidth
	}
	if d.listWidth <= 0 {
		return drawerListWidth
	}
	return d.listWidth
}

// setChanges keeps the working tree's list and indexes it for the files
// tree: a file row reads its own status, and a folder row reads whether
// anything under it changed.
func (d *drawerState) setChanges(files []changedFile) {
	d.changes = files
	d.byPath = nil
	d.dirtyDirs = nil
	if len(files) == 0 {
		return
	}
	d.byPath = make(map[string]changedFile, len(files))
	d.dirtyDirs = make(map[string]bool)
	for _, f := range files {
		d.byPath[f.Path] = f
		if f.OldPath != "" {
			d.byPath[f.OldPath] = f
		}
		for dir := path.Dir(f.Path); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
			d.dirtyDirs[dir] = true
		}
	}
}

// syncDrawerDir follows the selection: when it moves to another project, the
// listings and the open file are read again rather than shown over the new
// project's name.
func (w *workspace) syncDrawerDir() string {
	dir := w.drawerDir()
	d := &w.drawer
	if dir != d.dir {
		d.dir = dir
		d.setChanges(nil)
		d.err = ""
		d.clearBranch()
		d.expanded = map[string]bool{}
		d.dirs = map[string][]drawerEntry{}
		// Tabs stay open across a project move; each saves to the checkout
		// it came from. A clean file steps aside for the new project's
		// list, and a dirty one stays up so its edits are not lost.
		if d.file != nil && !d.file.dirty() {
			d.file = nil
		}
	}
	return dir
}

// clearBranch drops the branch side's read for a checkout the drawer no
// longer shows.
func (d *drawerState) clearBranch() {
	d.branchFiles = nil
	d.branchErr = ""
	d.branchBusy = false
	d.branchGen++
	d.branchName = ""
	d.branchBase = ""
	d.branchDir = ""
}

// drawerProject is the folder the drawer reads: the selected session's local
// project.
func (w *workspace) drawerProject() *project {
	s := w.selected()
	if s == nil {
		return nil
	}
	return w.projectOf(s)
}

// drawerDir is what to read, and "" when there is nothing to read here. A
// focused pane that was moved into a worktree reads that checkout.
func (w *workspace) drawerDir() string {
	pr := w.drawerProject()
	if pr == nil {
		return ""
	}
	if s := w.selected(); s != nil && s.Root != nil {
		for _, p := range s.Root.panes() {
			if p.ID == w.FocusedPane && p.Worktree != nil {
				return p.Worktree.Path
			}
		}
	}
	return pr.Dir
}

// branchPillInfo is what the branch pill has to show. It holds the guards the
// pill draws by, so the header can measure the pill before deciding what fits.
type branchPillInfo struct {
	dir     string
	branch  string
	added   int
	deleted int
	changed bool
}

func (w *workspace) branchPillInfo(p *pane) (branchPillInfo, bool) {
	// A pane on another Mac brings its branch with it; the changes are its
	// host's to count.
	if p.remote != nil {
		b := p.remote.branch
		if b == nil || b.Name == "" {
			return branchPillInfo{}, false
		}
		return branchPillInfo{
			dir:     p.dir(),
			branch:  b.Name,
			added:   b.Added,
			deleted: b.Deleted,
			changed: b.Changed,
		}, true
	}
	pr := w.projectOf(w.sessionOf(p))
	if pr == nil {
		return branchPillInfo{}, false
	}
	dir := pr.Dir
	if p.Worktree != nil {
		dir = p.Worktree.Path
	}
	s, ok := w.gitInfo[dir]
	if !ok {
		w.refreshGitDir(dir)
		return branchPillInfo{}, false
	}
	if !s.OK || s.Branch == "" {
		return branchPillInfo{}, false
	}
	return branchPillInfo{
		dir:     dir,
		branch:  s.Branch,
		added:   s.Added,
		deleted: s.Deleted,
		changed: s.Changed,
	}, true
}

// branchPillWidth measures the pill before it is drawn, so the header fits it
// beside the title instead of deciding by a fixed pane width.
func branchPillWidth(info branchPillInfo) float32 {
	// 1.0 lays text out as a shape, and the layout carries the width the
	// words take at that size, wrapped at no width.
	textW := func(text string, size float32) float32 {
		return ui.ShapeText(text, style.FontSize(size), 0).Width
	}
	// The pill's padding a side, the branch mark, and the gap after each.
	width := float32(16 + 12 + 5 + textW(shortBranch(info.branch), 11))
	if info.added > 0 {
		width += 5 + textW("+"+strconv.Itoa(info.added), 10)
	}
	if info.deleted > 0 {
		width += 5 + textW("−"+strconv.Itoa(info.deleted), 10)
	}
	return width
}

// branchPill is the pane header's Git badge: the branch the project is on,
// what the working tree changes, and, on a click, their diff. It follows the
// title as Rex's does, and is the drawer's everyday way in. A hint replaces
// the pill's own tooltip when it already stands for the checkout as well.
func (w *workspace) branchPill(tk tokens, p *pane, hint string) {
	info, ok := w.branchPillInfo(p)
	if !ok {
		return
	}
	d := &w.drawer
	showing := d.open && d.tab == drawerTabChanges && d.dir == info.dir
	// A change Git counts no lines for has no +N or −N to show, so the
	// branch name itself carries the colour.
	unmeasured := info.changed && info.added+info.deleted == 0
	color := tk.MutedForeground
	active := showing
	el := ui.Row().Group().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX), style.Gap(chipGap), style.Align(style.Center), style.Shrink(1), style.Cursor(style.CursorPointer))
	if active {
		color = tk.Foreground
	}
	el = badge(el, tk, active)
	// A remote pane's branch is the host's: its changes open on the host,
	// not here, so the pill only names it.
	pick := func() { w.toggleChangesDrawer(info.dir) }
	if p.remote != nil {
		pick = func() {}
		el = el.Style(style.Cursor(style.CursorDefault))
		if hint == "" {
			hint = info.branch
		}
	}
	if hint == "" {
		hint = locales.DrawerOpenChanges()
	}
	el.Tooltip(hint).OnClick(pick).Children(func() {
		if src := iconSource("branch", colorHex(tk.MutedForeground)); src != nil {
			imageOf(src).Style(style.Width(12), style.Height(12)).IgnoreInput(true)
		}
		textColor := color
		if unmeasured {
			textColor = tk.Waiting
		}
		ui.Text(shortBranch(info.branch)).Style(style.FontSize(chipFont), style.SingleLine(true), style.Shrink(1), style.TextColor(textColor), brightOnHover(tk)).OnClick(pick)
		if info.added > 0 {
			ui.Text("+"+strconv.Itoa(info.added)).Style(style.FontSize(chipFontNum), style.NoShrink(true), style.TextColor(tk.Working)).OnClick(pick)
		}
		if info.deleted > 0 {
			ui.Text("−"+strconv.Itoa(info.deleted)).Style(style.FontSize(chipFontNum), style.NoShrink(true), style.TextColor(tk.Danger)).OnClick(pick)
		}
	})
}

// brightOnHover is what a quiet word takes under the pointer: the ink of the
// surface around it, as a hovered chip's words read before 1.0's states. It
// follows the group the control marks with Group().
func brightOnHover(tk tokens) style.Attr {
	return style.GroupHover(style.TextColor(tk.Foreground))
}

// shortBranch keeps a long branch name from crowding the header.
func shortBranch(name string) string {
	r := []rune(name)
	if len(r) > 28 {
		return string(r[:27]) + "…"
	}
	return name
}

// toggleChangesDrawer opens the drawer on the changes, or puts them away when
// they are already what it shows; a file open over the list comes back to it.
func (w *workspace) toggleChangesDrawer(dir string) {
	d := &w.drawer
	if d.open && d.tab == drawerTabChanges && d.dir == dir {
		if d.file != nil {
			w.closeDrawerFile()
			return
		}
		w.closeDrawer()
		return
	}
	if !d.open {
		w.openDrawer(drawerTabChanges)
		return
	}
	w.setDrawerTab(drawerTabChanges)
}

func (w *workspace) toggleDrawer() {
	if w.drawer.open {
		w.closeDrawer()
		return
	}
	w.openDrawer(w.drawer.tab)
}

func (w *workspace) openDrawer(tab int) {
	// The reply reader holds the same right-hand column.
	if w.reply.open || w.reply.closing {
		w.closeReply()
	}
	d := &w.drawer
	d.open = true
	d.closing = false
	d.shown = false
	d.tab = tab
	w.resetDrawer()
	w.syncStageMirrors()
	w.invalidate()
	w.scheduleSave()
	w.refreshGit()
	if tab == drawerTabChanges && w.drawer.scope == drawerScopeBranch {
		w.refreshBranch()
	}
}

func (w *workspace) closeDrawer() {
	if w.drawer.dirtyTab() != nil {
		w.askDiscardDrawerTabs(w.closeDrawerNow)
		return
	}
	w.closeDrawerNow()
}

func (w *workspace) closeDrawerNow() {
	d := &w.drawer
	if !d.open {
		return
	}
	d.open = false
	d.closing = true
	if w.win == nil {
		// No animation without a window; the tabs are gone at once.
		d.tabs = nil
		d.file = nil
		d.tabScroll = nil
	}
	w.syncStageMirrors()
	w.invalidate()
	w.scheduleSave()
	time.AfterFunc(sidebarMotion, func() {
		w.onMain(func() {
			if w.drawer.open {
				return
			}
			w.drawer.closing = false
			w.drawer.shown = false
			// The tabs belonged to the open drawer; the next open starts
			// from the list.
			w.drawer.tabs = nil
			w.drawer.file = nil
			w.drawer.tabScroll = nil
			w.syncStageMirrors()
			w.invalidate()
		})
	})
}

// resetDrawer drops what was read from the previous project.
func (w *workspace) resetDrawer() {
	d := &w.drawer
	d.dir = ""
	d.setChanges(nil)
	d.err = ""
	d.clearBranch()
	d.expanded = map[string]bool{}
	d.dirs = map[string][]drawerEntry{}
	d.tabs = nil
	d.file = nil
	d.tabScroll = nil
}

func (w *workspace) setDrawerTab(tab int) {
	if w.drawer.tab == tab {
		return
	}
	w.setDrawerTabNow(tab)
}

func (w *workspace) setDrawerTabNow(tab int) {
	d := &w.drawer
	if d.tab == tab {
		return
	}
	d.tab = tab
	d.file = nil
	if tab == drawerTabFiles {
		// Coming back to the tree reads its folders again, so files made
		// while the changes tab was up show without a restart.
		d.dirs = map[string][]drawerEntry{}
	}
	w.invalidate()
	w.scheduleSave()
	w.refreshGit()
	if tab == drawerTabChanges && d.scope == drawerScopeBranch {
		w.refreshBranch()
	}
}

// refreshGit reads the selected project's status off the UI thread and applies
// it there: the pane headers' branch pill always, and the drawer's list while
// it shows the changes. One read feeds both, and a read already in flight is
// left to land; the next tick gets the newer one.
func (w *workspace) refreshGit() {
	w.refreshGitDir(w.syncDrawerDir())
}

// refreshGitDir is refreshGit for one checkout, so a pane's branch pill can
// read its own worktree rather than the project's main checkout.
func (w *workspace) refreshGitDir(dir string) {
	if dir == "" || w.gitBusy[dir] {
		return
	}
	w.gitBusy[dir] = true
	w.gitGen[dir]++
	gen := w.gitGen[dir]
	// The files tree colours its rows by status, so both tabs want the
	// per-file list; only a diff open over the changes list can do without
	// it. A branch pill only has to know the tree is dirty, and a folder of
	// untracked files is one record instead of thousands.
	d := &w.drawer
	full := d.open && d.dir == dir && (d.tab == drawerTabFiles || d.file == nil)
	go func() {
		files, summary, err := gitSnapshot(dir, full)
		w.onMainQuiet(func() {
			if w.gitGen[dir] != gen {
				return
			}
			delete(w.gitBusy, dir)
			changed := w.gitInfo[dir] != summary
			w.gitInfo[dir] = summary
			// Read the landing state again: the tab or file may have moved
			// while the read ran.
			wantFiles := d.open && d.dir == dir &&
				(d.tab == drawerTabFiles || (d.tab == drawerTabChanges && d.file == nil))
			showing := d.open && d.tab == drawerTabChanges && d.dir == dir && d.file == nil
			recolored := false
			if wantFiles && full {
				recolored = !sameChangedFiles(d.changes, files)
				if err != nil {
					d.setChanges(nil)
					d.err = drawerError(err)
				} else {
					if recolored {
						d.setChanges(files)
					}
					d.err = ""
				}
			}
			if changed || showing || recolored {
				w.invalidate()
			}
			// One branch read covers both reasons to refresh it: the tree
			// changed, or the drawer is now looking at another checkout.
			if showing && d.scope == drawerScopeBranch && (changed || d.branchDir != dir) {
				w.refreshBranch()
			}
		})
	}()
}

// sameChangedFiles reports whether two reads found the same changes, so a
// poll that found nothing new leaves the frame alone.
func sameChangedFiles(a, b []changedFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// refreshBranch reads what the branch would bring to its base, off the UI
// thread. The base is the pane's worktree base for that checkout, else the
// repository's own default.
func (w *workspace) refreshBranch() {
	d := &w.drawer
	dir := w.syncDrawerDir()
	if dir == "" {
		return
	}
	if d.branchBusy && d.branchDir == dir {
		return
	}
	base := w.drawerBase(dir)
	d.branchName = base
	d.branchDir = dir
	d.branchBusy = true
	d.branchGen++
	gen := d.branchGen
	go func() {
		files, mb, err := gitBranchChanges(dir, base)
		w.onMainQuiet(func() {
			if d.branchGen != gen {
				return
			}
			d.branchBusy = false
			if err != nil {
				d.branchFiles, d.branchBase, d.branchErr = nil, "", ""
				if err != errNoBase {
					d.branchErr = drawerError(err)
				}
				w.invalidate()
				return
			}
			d.branchFiles, d.branchErr, d.branchBase = files, "", mb
			w.invalidate()
		})
	}()
}

// drawerBase is the branch the drawer measures against: the focused pane's
// worktree base when that is the checkout, else the repository's default.
func (w *workspace) drawerBase(dir string) string {
	if s := w.selected(); s != nil && s.Root != nil {
		for _, p := range s.Root.panes() {
			if p.ID == w.FocusedPane && p.Worktree != nil && sameDir(p.Worktree.Path, dir) {
				if p.Worktree.Base != "" {
					return p.Worktree.Base
				}
				break
			}
		}
	}
	return detectBaseBranch(dir)
}

// drawerError is what to say when the read failed.
func drawerError(err error) string {
	if err == errNotRepo {
		return locales.DrawerNotRepo()
	}
	return err.Error()
}

// startGitMonitor keeps the branch pill, and the drawer's list while it is
// up, following the working tree, so a build or an agent's edits land without
// a click.
func (w *workspace) startGitMonitor() {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		tick := 0
		for range ticker.C {
			if w.win == nil {
				continue
			}
			tick++
			n := tick
			active := w.appActive.Load()
			// Nobody is looking at a background app, and a git read is a
			// process of its own: one every ten seconds keeps the pill
			// close enough, and appBecameActive reads it the moment the
			// app comes forward, so it is never stale when it matters.
			if !active && n%5 != 0 {
				continue
			}
			w.onMainQuiet(func() {
				// With the drawer closed only the branch pill reads the
				// tree, and its 2-second poll is finer than the pill can
				// show: take every other tick. An open drawer keeps the
				// full pace so a running build's files land promptly.
				if active && !w.drawer.open && n%2 != 0 {
					return
				}
				if w.drawer.open {
					w.reloadDrawerFile()
				}
				w.refreshGit()
			})
		}
	}()
}

// appBecameActive reads the tree the slow background poll skipped, so the
// branch pill is right the moment the app is back in front.
func (w *workspace) appBecameActive() {
	w.appActive.Store(true)
	// The selected session is now on screen: a completion from the background
	// is read, so its unread dot and Dock badge go away.
	if s := w.selected(); s != nil && s.unread {
		s.unread = false
		w.syncDockBadge()
	}
	if w.win == nil {
		return
	}
	w.onMainQuiet(func() {
		w.reloadDrawerFile()
		w.refreshGit()
	})
}

// openChange shows a change's diff over the list.
func (w *workspace) openChange(f changedFile) {
	dir := w.drawerDir()
	if dir == "" {
		return
	}
	rev := ""
	if w.drawer.scope == drawerScopeBranch {
		rev = w.drawer.branchBase
	}
	if existing := w.drawer.findTab(dir, f.Path, true, rev); existing != nil {
		existing.Status, existing.Added, existing.Deleted = f.Status, f.Added, f.Deleted
		w.drawer.file = existing
		w.invalidate()
		return
	}
	file := &drawerFile{
		Path: f.Path, Dir: dir, rev: rev,
		Status: f.Status, Added: f.Added, Deleted: f.Deleted,
	}
	w.drawer.addTab(file)
	w.invalidate()
	go func() {
		diff := loadDiff(dir, f)
		if rev != "" {
			diff = loadDiffAt(dir, f, rev)
		}
		w.onMain(func() {
			if !w.drawer.hasTab(file) {
				return
			}
			switch {
			case diff.TooLarge:
				file.Note = locales.DrawerTooLarge()
			case diff.Binary:
				file.Note = locales.DrawerBinary()
			default:
				oldText := editor.NewBuffer(diff.Old)
				newText := editor.NewBuffer(diff.New)
				if lang := editor.LanguageFor(f.Path); lang != nil {
					oldText.SetLanguage(lang)
					newText.SetLanguage(lang)
				}
				file.Diff = &editor.DiffState{
					Old:    oldText,
					New:    newText,
					Layout: editor.DiffUnified,
				}
			}
			file.Ready = true
			w.invalidate()
		})
	}()
}

// openFile shows a file from the tree over the list: text in the editor,
// Markdown as typeset text, or an image as its picture.
func (w *workspace) openFile(path string) {
	w.openFileAt(w.drawerDir(), path, 0)
}

// openFileAt opens path in dir, scrolled to line when it is above 0. It is
// also how Go to File reaches a file outside the tree's current folder.
func (w *workspace) openFileAt(dir, path string, line int) {
	if dir == "" {
		return
	}
	if existing := w.drawer.findTab(dir, path, false, ""); existing != nil {
		w.drawer.file = existing
		if line > 0 && existing.View != nil {
			existing.View.ScrollTo(line - 1)
		}
		w.invalidate()
		return
	}
	file := &drawerFile{Path: path, Dir: dir}
	w.drawer.addTab(file)
	w.invalidate()
	go func() {
		loaded := loadDrawerFile(dir, path)
		w.onMain(func() {
			if !w.drawer.hasTab(file) {
				return
			}
			gen := file.gen + 1
			*file = *loaded
			file.gen = gen
			if line > 0 && file.View != nil {
				file.View.ScrollTo(line - 1)
			}
			w.invalidate()
		})
	}()
}

// stampDrawerFile records the file as it is on disk, so the poll can tell
// someone else's write from the state the viewer already shows.
func stampDrawerFile(f *drawerFile) {
	if st, err := os.Stat(filepath.Join(f.Dir, f.Path)); err == nil {
		f.modTime, f.size = st.ModTime(), st.Size()
	}
}

// imageExts are the pictures the viewer decodes. The list is what the
// toolkit's decoders read: PNG, JPEG, GIF, WebP, BMP and SVG.
var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".svg": true,
}

// markdownExts are the files shown typeset rather than as their source.
var markdownExts = map[string]bool{
	".md": true, ".markdown": true, ".mdown": true, ".mkd": true, ".mdx": true,
}

// loadDrawerFile reads one file for the viewer, off the UI thread.
func loadDrawerFile(dir, path string) *drawerFile {
	f := &drawerFile{Path: path, Dir: dir, Ready: true}
	if ext := strings.ToLower(filepath.Ext(path)); imageExts[ext] {
		data, err := os.ReadFile(filepath.Join(dir, path))
		switch {
		case err != nil:
			f.Note = err.Error()
		case len(data) > tooLarge:
			f.Note = locales.DrawerTooLarge()
		default:
			// Raster pictures are decoded to at most 2400 px on a side,
			// which is more than the drawer can show and keeps a huge
			// photo's pixels from sitting in memory. SVG keeps its own
			// size, which its vector draws at.
			var src ui.ImageSource
			var err error
			if ext == ".svg" {
				src, err = ui.DecodeImage(data)
			} else {
				src, err = ui.DecodeBitmapScaled(data, 2400)
			}
			if err != nil {
				f.Note = locales.DrawerImageFailed()
				break
			}
			f.Image = src
			f.ImageW, f.ImageH = ui.ImageSize(src)
		}
		stampDrawerFile(f)
		return f
	}
	text, binary, large, err := loadText(dir, path)
	switch {
	case err != nil:
		f.Note = err.Error()
	case large:
		f.Note = locales.DrawerTooLarge()
	case binary:
		f.Note = locales.DrawerBinary()
	default:
		buf := editor.NewBuffer(text)
		if lang := editor.LanguageFor(path); lang != nil {
			buf.SetLanguage(lang)
		}
		f.View = &editor.State{Buffer: buf, ReadOnly: true}
		// The gutter marks the lines this checkout changed against HEAD,
		// as IntelliJ's does. An untracked file's empty base makes every
		// line added.
		if base, ok := gitBaseText(dir, path); ok && len(base) <= tooLarge {
			f.View.DiffBase = editor.NewBuffer(base)
		}
		f.Editable = true
		f.Markdown = markdownExts[strings.ToLower(filepath.Ext(path))]
	}
	stampDrawerFile(f)
	return f
}

// closeDrawerFile puts the list back. The tab stays open in the strip; a
// dirty editor asks first, and keeps its words when the answer is no.
func (w *workspace) closeDrawerFile() {
	f := w.drawer.file
	if f == nil {
		return
	}
	if f.dirty() {
		w.askDiscardDrawerEdits(f, func() {
			w.stopDrawerEdit(f, true)
			w.hideDrawerFile()
		})
		return
	}
	w.hideDrawerFile()
}

// hideDrawerFile shows the list without closing any tab.
func (w *workspace) hideDrawerFile() {
	w.drawer.file = nil
	w.invalidate()
	if w.drawer.tab == drawerTabChanges {
		w.refreshGit()
		if w.drawer.scope == drawerScopeBranch {
			w.refreshBranch()
		}
	}
}

// toggleDrawerEdit starts editing the open text file, or finishes when it
// already is: a second click on Done, as frex's Esc.
func (w *workspace) toggleDrawerEdit() {
	f := w.drawer.file
	if f == nil || f.View == nil || !f.Editable {
		return
	}
	if f.Editing {
		w.finishDrawerEdit()
		return
	}
	f.Editing = true
	f.View.ReadOnly = false
	f.View.Refresh()
	f.focusEditor = true
	f.doc, f.source = nil, nil
	f.gen++
	w.invalidate()
}

// finishDrawerEdit leaves the editor, asking before it drops unsaved edits.
func (w *workspace) finishDrawerEdit() {
	f := w.drawer.file
	if f == nil || !f.Editing {
		return
	}
	if f.dirty() {
		w.askDiscardDrawerEdits(f, func() { w.stopDrawerEdit(f, true) })
		return
	}
	w.stopDrawerEdit(f, false)
}

// stopDrawerEdit makes the editor read-only again, putting the file back as
// it is on disk when revert is set.
func (w *workspace) stopDrawerEdit(f *drawerFile, revert bool) {
	if w.drawer.file != f || f.View == nil || f.View.Buffer == nil {
		return
	}
	if revert {
		data, err := os.ReadFile(filepath.Join(f.Dir, f.Path))
		if err != nil {
			// The file could not be read back, so the editor keeps the
			// edits rather than silently losing them.
			w.flash(err.Error())
			return
		}
		f.View.Buffer.Reset(string(data))
	}
	stampDrawerFile(f)
	f.Editing = false
	f.View.ReadOnly = true
	f.View.Refresh()
	f.doc, f.source = nil, nil
	f.gen++
	w.invalidate()
}

// saveDrawerFile writes the editor's text back to the file it came from.
func (w *workspace) saveDrawerFile() {
	f := w.drawer.file
	if f == nil || f.View == nil || f.View.Buffer == nil || !f.Editable || !f.Editing {
		return
	}
	if !f.View.Buffer.Modified() {
		return
	}
	out, err := os.OpenFile(filepath.Join(f.Dir, f.Path), os.O_WRONLY|os.O_TRUNC, 0)
	if err == nil {
		_, err = f.View.Buffer.WriteTo(out)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		w.flash(locales.DrawerSaveFailed(err.Error()))
		return
	}
	f.View.Buffer.MarkSaved()
	stampDrawerFile(f)
	// The preview reads the text again, and the tree's marks follow the file.
	f.doc, f.source = nil, nil
	f.gen++
	w.invalidate()
	w.refreshGitDir(f.Dir)
}

// reloadDrawerFile follows the open tabs on disk, so an agent's edit or a
// formatter's shows without reopening them. Unsaved edits win until they are
// saved or dropped; an image is read again only while it is on screen.
func (w *workspace) reloadDrawerFile() {
	if !w.drawer.open {
		return
	}
	changed := false
	for _, f := range w.drawer.tabs {
		if f == nil || !f.Ready || f.Dir == "" || f.Note != "" || f.Diff != nil || f.dirty() {
			continue
		}
		path := filepath.Join(f.Dir, f.Path)
		st, err := os.Stat(path)
		if err != nil || (st.ModTime().Equal(f.modTime) && st.Size() == f.size) {
			continue
		}
		if f.View == nil {
			if f.Image != nil && f == w.drawer.file {
				w.reloadDrawerImage(f)
			}
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) > tooLarge || isBinary(string(data)) {
			continue
		}
		f.modTime, f.size = st.ModTime(), st.Size()
		f.View.Buffer.Reset(string(data))
		f.doc, f.source = nil, nil
		f.gen++
		changed = true
	}
	if changed {
		w.invalidate()
	}
}

// reloadDrawerImage reads an image tab again off the UI thread.
func (w *workspace) reloadDrawerImage(f *drawerFile) {
	go func() {
		loaded := loadDrawerFile(f.Dir, f.Path)
		w.onMain(func() {
			if !w.drawer.hasTab(f) {
				return
			}
			gen := f.gen + 1
			*f = *loaded
			f.gen = gen
			w.invalidate()
		})
	}()
}

// askDiscardDrawerEdits asks before one tab's unsaved edits are dropped.
func (w *workspace) askDiscardDrawerEdits(f *drawerFile, then func()) {
	w.askDiscardDrawerMessage(locales.DrawerUnsavedBody(filepath.Base(f.Path)), then)
}

// askDiscardDrawerTabs asks before the drawer, or the reply reader taking its
// column, drops every tab's unsaved words.
func (w *workspace) askDiscardDrawerTabs(then func()) {
	n := w.drawer.dirtyTabs()
	if n == 0 {
		then()
		return
	}
	message := locales.DrawerUnsavedBody(filepath.Base(w.drawer.dirtyTab().Path))
	if n > 1 {
		message = locales.DrawerUnsavedTabs(n)
	}
	w.askDiscardDrawerMessage(message, then)
}

func (w *workspace) askDiscardDrawerMessage(message string, then func()) {
	if w.win == nil {
		then()
		return
	}
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:             w.win,
			Type:               mygo.MessageWarning,
			Title:              locales.DrawerUnsavedTitle(),
			Message:            message,
			Buttons:            []string{locales.DrawerDiscard(), locales.Cancel()},
			DefaultButton:      1,
			CancelButton:       1,
			DestructiveButtons: []int{0},
		})
		if err != nil || res.Button != 0 {
			return
		}
		w.onMain(then)
	}()
}

// drawer is the column itself. It is built only while it opens, shows, or
// slides out, so a closed drawer costs nothing.
func (w *workspace) drawerView(tk tokens) {
	d := &w.drawer
	// The window's view runs once: what the drawer shows, and whether it
	// shows at all, is followed here by what the app holds now.
	ui.Show(func() bool {
		w.revision().Get()
		w.syncDrawerDir()
		return d.open || d.closing
	}, func() {
		w.drawerBox(tk)
	})
}

// drawerBox is the column: its edge, its sections, and what it shows under
// them. It is made once as the drawer opens, so its editor keeps the keyboard
// while the app changes; the parts that follow the app are made again within
// it.
func (w *workspace) drawerBox(tk tokens) {
	d := &w.drawer
	// Opening and closing slide the drawer itself, so its list is laid out
	// once at the width it keeps and its file names do not re-truncate on
	// every frame of the move. A width it takes while it is already open —
	// the diff tab is wider than the list — still eases in place.
	// A drawer is its own surface: the theme's background and a hairline, not
	// glass. Glass over a terminal in light mode reads as a grey sheet, which
	// is not what the theme's white is meant to say.
	// A drawer that was open at the last launch comes back where it was
	// rather than sliding in again.
	startX := float32(0)
	if !d.shown {
		d.shown = true
		startX = d.width()
	}
	el := ui.Column().Key("drawer").Style(
		style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0),
		style.Width(func() style.Length {
			w.revision().Get()
			return style.Px(d.width())
		}),
		style.Overflow(style.Clip),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut},
			Width:     true,
			Pose:      true,
		}),
		// It arrives from its edge and leaves toward it, so the list is
		// never re-laid out on the way.
		style.Enter(style.X(startX)),
		style.Dynamic(func() style.Attr {
			w.revision().Get()
			if d.closing {
				return style.X(d.width())
			}
			return style.X(0)
		}),
	)
	el = sheet(el.Style(style.Background(tk.Background), style.BorderWidth(0, 0, 0, 1), style.BorderColor(tk.Border)), tk)
	// A drawer is an overlay, so Escape closes it wherever the keyboard is.
	el.OverlayShortcut(0, ui.KeyEscape, func() {
		w.closeDrawer()
	})
	el.Children(func() {
		w.live(func() {
			w.drawerHeader(tk)
			if len(d.tabs) > 0 {
				w.drawerTabStrip(tk)
			}
			w.drawerTabShortcuts()
		})
		ui.Show(func() bool {
			w.revision().Get()
			return d.file != nil
		}, func() {
			// Each file's view is made once as it comes on screen, so the
			// editor under it is not remade by a read of something else.
			ui.DynamicOn(func() *drawerFile {
				w.revision().Get()
				return d.file
			}, func(f *drawerFile) {
				w.drawerFileView(tk, f)
			})
		}, func() {
			w.live(func() {
				// The list follows the selection, so a project move is
				// read here, before what it shows is built.
				w.syncDrawerDir()
				switch {
				case w.drawerProject() == nil:
					w.drawerNote(tk, locales.DrawerNoProject(), "")
				case d.tab == drawerTabChanges:
					w.drawerScopeRow(tk)
					w.drawerChanges(tk)
				default:
					w.drawerFiles(tk)
				}
			})
		})
		// The resizer comes last: it is a strip of the drawer's own left
		// edge, and a press there is a drag rather than a row's click.
		w.drawerResizer(tk)
	})
}

// drawerTabStrip is the open files above the tree or the file: the active
// tab lifted, a dirty one dotted, and each with its own close.
func (w *workspace) drawerTabStrip(tk tokens) {
	d := &w.drawer
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(30), style.NoShrink(true), style.Gap(2), style.Padding(0, 6, 0, 6), style.Align(style.Center), style.BorderColor(tk.Border), style.BorderWidth(0, 0, 1, 0)).TrackScroll(d.tabStripScroll()).
		Children(func() {
			for _, f := range d.tabs {
				w.drawerTabItem(tk, f)
			}
		})
}

func (w *workspace) drawerTabItem(tk tokens, f *drawerFile) {
	d := &w.drawer
	active := d.file == f
	color := tk.MutedForeground
	if active {
		color = tk.Foreground
	}
	row := ui.ButtonBase().Group().Style(style.Height(24), style.MaxWidth(200), style.Padding(0, 7, 0, 7), style.Gap(5), style.Radius(6), style.Justify(style.Start), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(filepath.Base(f.Path)).Role(ui.RoleTab).AccessSelected(active)

	if active {
		if liquid() {
			row = rowSkin(row, tk)
		} else {
			row = row.Style(style.Background(tk.Active))
		}
	} else {
		row = row.Style(style.Hover(style.Background(hoverInk(tk))), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}))
	}
	pick := func() {
		d.file = f
		w.settleDrawerTab()
		w.invalidate()
	}
	row.OnClick(pick).Children(func() {
		if f.Diff != nil {
			// A diff tab wears its change's mark, so it reads apart from a
			// file tab of the same name.
			w.drawerStatusChip(tk, f.Status, pick)
		} else if src := iconSource(fileIconName(filepath.Base(f.Path)), colorHex(color)); src != nil {
			imageOf(src).Style(style.Width(13), style.Height(13)).IgnoreInput(true)
		}
		ui.Text(filepath.Base(f.Path)).Style(style.FontSize(11.5), style.FontWeight(500), style.SingleLine(true), style.Shrink(1), style.TextColor(color)).OnClick(pick)
		if f.dirty() {
			ui.Box().Style(style.Width(5), style.Height(5), style.Radius(2.5), style.NoShrink(true), style.Background(tk.Waiting)).Tooltip(locales.DrawerUnsavedTitle())
		}
		close := ui.Row().Style(style.Width(16), style.Height(16), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer)).Label(locales.DrawerTabClose(filepath.Base(f.Path))).
			Tooltip(locales.DrawerTabClose(filepath.Base(f.Path)))
		close = hoverWash(close, tk)
		close.OnClick(func() { w.closeDrawerTab(f) }).Children(func() {
			if src := iconSource("x", colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(9), style.Height(9)).IgnoreInput(true)
			}
		})
	})
}

// drawerTabShortcuts gives Cmd+1 through Cmd+9 to the open tabs, as a
// browser gives them to its own.
func (w *workspace) drawerTabShortcuts() {
	d := &w.drawer
	if len(d.tabs) == 0 || w.drawer.find.open || w.searchOpen {
		return
	}
	keys := [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5,
		ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, key := range keys {
		if i >= len(d.tabs) {
			break
		}
		i := i
		// The shortcut lasts as long as the drawer's header does, which is
		// as long as the drawer is on screen.
		ui.Shortcut(ui.Cmd, key, func() {
			if i < len(w.drawer.tabs) {
				w.drawer.file = w.drawer.tabs[i]
				w.settleDrawerTab()
				w.invalidate()
			}
		})
	}
}

// closeDrawerTab closes one tab, asking first when it holds unsaved edits.
func (w *workspace) closeDrawerTab(f *drawerFile) {
	if f.dirty() {
		w.askDiscardDrawerEdits(f, func() {
			w.drawer.removeTab(f)
			w.settleDrawerTab()
			w.invalidate()
		})
		return
	}
	w.drawer.removeTab(f)
	w.settleDrawerTab()
	w.invalidate()
}

// settleDrawerTab puts the drawer's section where the chosen tab belongs: a
// file under Files, a diff under Changes, with the tab on screen either way.
func (w *workspace) settleDrawerTab() {
	f := w.drawer.file
	if f == nil {
		return
	}
	want := drawerTabFiles
	if f.Diff != nil {
		want = drawerTabChanges
	}
	if w.drawer.tab == want {
		return
	}
	w.setDrawerTabNow(want)
	w.drawer.file = f
}

// drawerResizer is the drawer's left edge, which the pointer drags to widen
// or narrow it. The width it lands on is the one the next launch restores.
func (w *workspace) drawerResizer(tk tokens) {
	d := &w.drawer
	// The press is measured in the window, not in the edge's own box: the
	// edge moves as the drawer widens, so a box's coordinates would follow
	// the drawer instead of the hand.
	var startX, startW float32
	edge := ui.Box().Style(style.Position(style.Absolute), style.Left(-3), style.Top(0), style.Width(6), style.Height(style.Fill), style.Cursor(style.CursorResizeEW))
	edge.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			startX, startW = ev.Window.X, d.width()
		case ui.PointerMove:
			next := startW - (ev.Window.X - startX)
			if next < 240 {
				next = 240
			}
			if next > 900 {
				next = 900
			}
			if d.file != nil {
				d.fileWidth = next
			} else {
				d.listWidth = next
			}
			w.invalidate()
			w.scheduleSave()
		}
	})
}

// drawerHeader holds the drawer's two sections and the close button. The
// sections are labels standing on the header's own edge, with an ink rule
// under the one in front: the scope row below them is the quiet control, so
// the header reads as a bar rather than as a second toolbar.
func (w *workspace) drawerHeader(tk tokens) {
	d := &w.drawer
	ui.Row().Style(style.Height(headerHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 6, 0, 6), style.Gap(2), style.Align(style.Center), style.BorderColor(tk.Border), style.BorderWidth(0, 0, 1, 0)).FocusGroup(ui.Horizontal).
		Children(func() {
			count := ""
			if n := len(d.listedChanges()); n > 0 {
				count = strconv.Itoa(n)
			}
			w.drawerTab(tk, locales.DrawerChanges(), count, d.tab == drawerTabChanges, func() {
				w.setDrawerTab(drawerTabChanges)
			})
			w.drawerTab(tk, locales.DrawerFiles(), "", d.tab == drawerTabFiles, func() {
				w.setDrawerTab(drawerTabFiles)
			})
			ui.Spacer()
			iconButtonInFrame(tk, "x", func() { w.closeDrawer() }, locales.DrawerClose())
		})
}

// drawerTab is one section's name on the header, with the count of what it
// holds beside it and an ink rule under the section in front.
func (w *workspace) drawerTab(tk tokens, label, count string, active bool, pick func()) {
	color := tk.MutedForeground
	if active {
		color = tk.Foreground
	}
	el := ui.ButtonBase().Group().Style(style.Height(headerHeight), style.Padding(0, 7, 0, 7), style.Gap(5), style.Justify(style.Start), style.Align(style.Center)).
		Label(label).Role(ui.RoleTab).AccessSelected(active)
	el.OnClick(pick).Children(func() {
		words := []style.Attr{style.FontSize(12), style.FontWeight(500), style.TextColor(color)}
		if !active {
			words = append(words, brightOnHover(tk))
		}
		ui.Text(label).Style(words...)
		if count != "" {
			ui.Text(count).Style(style.FontSize(10.5), style.TextColor(tk.MutedForeground))
		}
		if active {
			ui.Box().Style(style.Position(style.Absolute), style.Left(7), style.Right(7), style.Bottom(0), style.Height(2), style.Radius(1), style.Background(tk.Foreground)).IgnoreInput(true)
		}
	})
}

// listedChanges is the change list the drawer's section count reports: the
// working tree's, or the branch's, whichever the scope row puts up.
func (d *drawerState) listedChanges() []changedFile {
	if d.scope == drawerScopeBranch {
		return d.branchFiles
	}
	return d.changes
}

// drawerScopeRow switches the changes list between the working tree and the
// branch, and names the base the branch is measured against. It is a pair of
// quiet pills: the header's tabs are the drawer's sections, this only filters
// the one they show.
func (w *workspace) drawerScopeRow(tk tokens) {
	d := &w.drawer
	ui.Row().Style(style.Height(32), style.NoShrink(true), style.Width(style.Fill), style.Padding(5, 8, 5, 5), style.Gap(2), style.Align(style.Center)).Children(func() {
		for _, opt := range []struct {
			scope int
			label string
		}{
			{drawerScopeWorktree, locales.DrawerUncommitted()},
			{drawerScopeBranch, locales.DrawerBranch()},
		} {
			opt := opt
			selected := d.scope == opt.scope
			color := tk.MutedForeground
			el := ui.Row().Group().Style(style.Height(22), style.Padding(0, 8, 0, 8), style.Radius(6), style.Cursor(style.CursorPointer))
			fill := style.Transparent
			if selected {
				color = tk.Foreground
				// A step up from the drawer's paper: a grey on the
				// light sheet, a tenth of the ink on the dark one, as
				// the sidebar's chosen row is drawn.
				fill = tk.Active
				if tk.Dark {
					fill = tk.Foreground.Alpha(0.10)
				}
			}
			// The fill eases between the two pills' looks, and the quiet
			// one takes the ink under the pointer.
			attrs := []style.Attr{
				style.Background(fill),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
			}
			if !selected {
				attrs = append(attrs, style.Hover(style.Background(hoverInk(tk))))
			}
			el = el.Style(attrs...)
			pick := func() { w.setDrawerScope(opt.scope) }
			el.OnClick(pick).Children(func() {
				words := []style.Attr{style.FontSize(11), style.FontWeight(500), style.TextColor(color)}
				if !selected {
					words = append(words, brightOnHover(tk))
				}
				ui.Text(opt.label).Style(words...).OnClick(pick)
			})
		}
		ui.Spacer()
		if d.scope == drawerScopeBranch && d.branchName != "" {
			ui.Text(locales.DrawerAgainst(d.branchName)).Style(style.FontSize(11), style.SingleLine(true), style.TextColor(tk.MutedForeground))
		}
	})
}

// setDrawerScope puts the other scope up and reads the branch side when it
// has not been read for this checkout yet.
func (w *workspace) setDrawerScope(scope int) {
	d := &w.drawer
	if d.scope == scope {
		return
	}
	d.scope = scope
	d.file = nil
	w.invalidate()
	if scope == drawerScopeBranch {
		w.refreshBranch()
	}
}

// drawerChanges lists the working tree's changes, or the branch's against its
// base, gathered by folder with the line counts Git measured, and closes with
// a foot of totals. A click opens the diff over the list.
func (w *workspace) drawerChanges(tk tokens) {
	d := &w.drawer
	files, err, busy := d.changes, d.err, w.gitBusy[d.dir]
	if d.scope == drawerScopeBranch {
		files, err, busy = d.branchFiles, d.branchErr, d.branchBusy
		// A folder Git does not track says that, rather than inventing a
		// missing base for it.
		if err == "" && d.err != "" {
			err = d.err
		}
	}
	switch {
	case err != "":
		w.drawerNote(tk, err, "")
		return
	case len(files) == 0 && busy:
		w.drawerNote(tk, locales.DrawerLoading(), "")
		return
	case len(files) == 0:
		if d.scope == drawerScopeBranch {
			if d.branchName == "" {
				w.drawerNote(tk, locales.DrawerNoBase(), "")
			} else {
				w.drawerNote(tk, locales.DrawerNoBranchChanges(d.branchName), "")
			}
			return
		}
		w.drawerNote(tk, locales.DrawerNoChanges(), locales.DrawerCleanHint())
		return
	}
	root := filepath.Base(d.dir)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).FocusGroup(ui.Vertical).Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(4, 6, 10, 6)).
			ScrollbarStyle(sidebarScrollbar).TrackScroll(d.listScroll()).Children(func() {
			for _, g := range groupChanges(files) {
				label := g.dir
				if label == "" {
					// The checkout's own files read under its name, so the
					// folder they sit in is named once, as the others are.
					label = root
				}
				w.drawerGroupLabel(tk, label)
				for _, f := range g.files {
					w.drawerChangeRow(tk, f)
				}
			}
		})
		w.drawerSummary(tk, files)
	})
}

// changeGroup is one folder's changes, as the list shows them.
type changeGroup struct {
	dir   string
	files []changedFile
}

// groupChanges gathers the changes by folder, the checkout's own files first
// and the folders after them, so a path reads once instead of on every row.
// The order within a folder is the one Git gave, which is by name.
func groupChanges(files []changedFile) []changeGroup {
	byDir := map[string][]changedFile{}
	var dirs []string
	for _, f := range files {
		dir := f.dir()
		if _, ok := byDir[dir]; !ok {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], f)
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		if (dirs[i] == "") != (dirs[j] == "") {
			return dirs[i] == ""
		}
		return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j])
	})
	groups := make([]changeGroup, 0, len(dirs))
	for _, dir := range dirs {
		groups = append(groups, changeGroup{dir: dir, files: byDir[dir]})
	}
	return groups
}

// drawerGroupLabel names a folder above its rows: a quiet line, quieter than
// the files it holds. Its mark fills the same 16pt slot a change's mark does,
// and its name starts where a file's name does, so the column reads straight
// down.
func (w *workspace) drawerGroupLabel(tk tokens, label string) {
	ui.Row().Style(style.Height(26), style.Width(style.Fill), style.PaddingStart(8), style.PaddingEnd(8), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			if src := iconSource("folder", colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(13), style.Height(13), style.Opacity(0.75)).IgnoreInput(true)
			}
		})
		ui.Text(label).Style(style.FontSize(11), style.FontWeight(500), style.SingleLine(true), style.TextColor(tk.MutedForeground))
	})
}

// drawerChangeRow is one change: its mark, its name, and what it costs in
// lines, aligned at the right so the column can be read down.
func (w *workspace) drawerChangeRow(tk tokens, f changedFile) {
	pick := func() { w.openChange(f) }
	row := ui.ButtonBase().Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 8, 0, 8), style.Gap(8), style.Radius(chromeRadius), style.Justify(style.Start), style.Align(style.Center)).
		Label(f.name()).Role(ui.RoleGroup)
	// A row takes the ink under the pointer, as the sidebar's rows do.
	row = hoverWash(row, tk)
	row.OnClick(pick).Children(func() {
		w.drawerStatusChip(tk, f.Status, pick)
		ui.Text(f.name()).Style(style.FontSize(12), style.SingleLine(true), style.Shrink(1), style.TextColor(tk.Foreground)).OnClick(pick)
		ui.Spacer().OnClick(pick)
		drawerLineCounts(tk, f.Added, f.Deleted, pick)
	})
}

// drawerStatusChip is a change's letter on its own tint: the letters stack
// into a column the eye can run down, and the letter says what the colour
// only repeats. The tint is mixed into the drawer's own paper rather than
// laid over it, so the letter can be checked against what it really sits on
// and darkened until it reads.
func (w *workspace) drawerStatusChip(tk tokens, status byte, pick func()) {
	if status == 0 {
		return
	}
	color := changeColor(tk, status)
	share := float32(0.12)
	if tk.Dark {
		share = 0.18
	}
	tint := tk.Background.MixOklab(color, share)
	ink := legible(color, tint, tk.Foreground, 4.5)
	ui.Row().Style(style.Width(16), style.Height(16), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(tint)).OnClick(pick).Children(func() {
		ui.Text(string(status)).Style(style.FontSize(9.5), style.FontWeight(600), style.TextColor(ink)).OnClick(pick)
	})
}

// drawerLineCounts is a change's added and deleted lines, in the colours the
// branch pill uses for the same numbers. Each side keeps a column of its own,
// so the numbers line up down the list even where one side is empty.
func drawerLineCounts(tk tokens, added, deleted int, pick func()) {
	if added == 0 && deleted == 0 {
		return
	}
	column := func(value int, sign string, color style.Color, width float32) {
		if value == 0 {
			ui.Box().Style(style.Width(width)).OnClick(pick)
			return
		}
		ui.Text(sign+strconv.Itoa(value)).Style(style.FontSize(10), style.Width(width), style.TextAlign(style.End), style.TextColor(color)).OnClick(pick)
	}
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		column(added, "+", tk.Working, 30)
		column(deleted, "−", tk.Danger, 24)
	})
}

// drawerSummary is the list's foot: how many files, and how the lines divide
// between what the change adds and what it takes away.
func (w *workspace) drawerSummary(tk tokens, files []changedFile) {
	added, deleted := 0, 0
	for _, f := range files {
		added += f.Added
		deleted += f.Deleted
	}
	ui.Row().Style(style.Height(32), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 14, 0, 14), style.Gap(6), style.Align(style.Center), style.BorderColor(tk.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Text(locales.DrawerFileCount(len(files))).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		ui.Spacer()
		if added+deleted == 0 {
			return
		}
		drawerChangeBar(tk, added, deleted)
		if added > 0 {
			ui.Text("+"+strconv.Itoa(added)).Style(style.FontSize(10), style.TextColor(tk.Working))
		}
		if deleted > 0 {
			ui.Text("−"+strconv.Itoa(deleted)).Style(style.FontSize(10), style.TextColor(tk.Danger))
		}
	})
}

// drawerChangeBar is the summary's little measure: one bar split between the
// added and the deleted lines, so the shape of the change reads before the
// numbers do.
func drawerChangeBar(tk tokens, added, deleted int) {
	const width float32 = 46
	addW := width * float32(added) / float32(added+deleted)
	if added > 0 && addW < 2 {
		addW = 2
	}
	if deleted > 0 && width-addW < 2 {
		addW = width - 2
	}
	ui.Row().Style(style.Width(width), style.Height(4), style.Radius(2), style.Background(tk.Active), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
		if added > 0 {
			ui.Box().Style(style.Width(addW), style.Height(style.Fill), style.Background(tk.Working))
		}
		if deleted > 0 {
			ui.Box().Style(style.Width(width-addW), style.Height(style.Fill), style.Background(tk.Danger))
		}
	})
}

// drawerFiles walks the project's folders, opening one at a time.
func (w *workspace) drawerFiles(tk tokens) {
	dir := w.drawerDir()
	if dir == "" {
		return
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(6, 6, 6, 6)).FocusGroup(ui.Vertical).
		ScrollbarStyle(sidebarScrollbar).TrackScroll(w.drawer.listScroll()).Children(func() {
		w.drawerTree(tk, dir, "", 0)
	})
}

// fileIconName is the mark a drawer row wears for a file, chosen by its
// extension. Every name here has a PNG in icons/; anything unknown is a plain
// document.
func fileIconName(name string) string {
	base := strings.ToLower(filepath.Base(name))
	switch base {
	case "readme", "license", "dockerfile", "makefile",
		".gitignore", ".gitattributes", ".npmrc", ".editorconfig":
		return "file-text"
	}
	switch filepath.Ext(base) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rb", ".rs",
		".c", ".h", ".cc", ".cpp", ".hpp", ".java", ".kt", ".kts", ".swift", ".php",
		".cs", ".scala", ".m", ".mm", ".lua", ".dart", ".vue", ".svelte":
		return "file-code"
	case ".md", ".markdown", ".txt", ".rst", ".log":
		return "file-text"
	case ".json", ".jsonc", ".yaml", ".yml", ".toml", ".xml", ".plist", ".conf", ".ini":
		return "file-braces"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".bmp", ".tiff", ".heic":
		return "file-image"
	case ".lock", ".pem", ".key", ".crt", ".cer":
		return "file-lock"
	case ".sh", ".bash", ".zsh", ".fish":
		return "terminal"
	}
	return "file"
}

// drawerTree adds rel's entries under the rows already drawn for its parent.
func (w *workspace) drawerTree(tk tokens, dir, rel string, depth int) {
	for _, e := range w.drawerEntries(dir, rel) {
		e := e
		row := ui.ButtonBase().Style(style.Width(style.Fill), style.Height(30), style.PaddingStart(8+float32(depth)*12), style.PaddingEnd(8), style.Gap(6), style.Radius(chromeRadius), style.Justify(style.Start), style.Align(style.Center)).
			Label(e.name).Role(ui.RoleGroup)
		row = hoverWash(row, tk)
		if e.dir {
			open := w.drawer.expanded[e.path]
			toggle := func() {
				w.drawer.expanded[e.path] = !open
				w.invalidate()
			}
			row = row.Expanded(open)
			// Right opens the folder and Left closes it, as a tree's arrows
			// do; Up and Down move between rows through the focus group.
			if !open {
				row = row.OnShortcut(0, ui.KeyRight, toggle)
			} else {
				row = row.OnShortcut(0, ui.KeyLeft, toggle)
			}
			nameColor := tk.Foreground
			if w.drawer.dirtyDirs[e.path] {
				// A folder with changes under it wears the modified colour,
				// as IntelliJ marks a dirty directory.
				nameColor = changeColor(tk, 'M')
			}
			row.OnClick(toggle).Children(func() {
				name := "chevron-right"
				if open {
					name = "chevron-down"
				}
				if src := iconSource(name, colorHex(tk.MutedForeground)); src != nil {
					imageOf(src).Style(style.Width(13), style.Height(13))
				}
				if src := iconSource("folder", colorHex(tk.MutedForeground)); src != nil {
					imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
				}
				ui.Text(e.name).Style(style.FontSize(12), style.SingleLine(true), style.TextColor(nameColor))
				ui.Spacer()
			})
			if open {
				// The rows open under the folder, in the same scroll view.
				w.drawerTree(tk, dir, e.path, depth+1)
			}
			continue
		}
		pick := func() { w.openFile(e.path) }
		changed, isChanged := w.drawer.byPath[e.path]
		nameColor := tk.Foreground
		if isChanged {
			nameColor = changeColor(tk, changed.Status)
		}
		row.OnClick(pick).Children(func() {
			// A file leaves the arrow's room empty and wears its own mark,
			// so every name starts at one edge. A Box, not a Spacer: a
			// Spacer would grow and push the name to the middle.
			ui.Box().Style(style.Width(13))
			if src := iconSource(fileIconName(e.name), colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
			}
			ui.Text(e.name).Style(style.FontSize(12), style.SingleLine(true), style.TextColor(nameColor))
			ui.Spacer()
			if isChanged {
				drawerLineCounts(tk, changed.Added, changed.Deleted, pick)
			}
		})
	}
}

// drawerEntries reads one folder once and keeps the listing; opening and
// closing a folder in a frame never touches the disk again.
func (w *workspace) drawerEntries(dir, rel string) []drawerEntry {
	if list, ok := w.drawer.dirs[rel]; ok {
		return list
	}
	entries, err := readDrawerDir(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		entries = nil
	}
	for i := range entries {
		entries[i].path = path.Join(rel, entries[i].name)
	}
	w.drawer.dirs[rel] = entries
	return entries
}

// readDrawerDir lists a folder the way the tree shows it: folders first, then
// files, each alphabetical, with .git left out so the repository's own noise
// stays out of the way.
func readDrawerDir(dir string) ([]drawerEntry, error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []drawerEntry
	for _, it := range items {
		if it.Name() == ".git" {
			continue
		}
		out = append(out, drawerEntry{
			name: it.Name(),
			path: it.Name(),
			dir:  it.IsDir(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].dir != out[j].dir {
			return out[i].dir
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out, nil
}

// drawerFileView is one file over the list: its diff, its text (typeset for
// Markdown, editable in place), its picture, or why it has none.
//
// The header follows the app; the body below it is made once for what it
// shows, and made anew only when that changes. An editor made again on every
// poll of the working tree would lose the keyboard in the middle of a
// sentence, so what it shows is left alone while the app reads elsewhere.
func (w *workspace) drawerFileView(tk tokens, file *drawerFile) {
	// The editor made for this file, so Edit can put the keyboard in it
	// without the element being made anew under the hand.
	var editorEl ui.Element
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		w.live(func() {
			w.drawerFileHeader(tk, file, &editorEl)
		})
		ui.DynamicOn(func() drawerBodyKey {
			w.revision().Get()
			return file.bodyKey()
		}, func(k drawerBodyKey) {
			if k.kind == drawerBodySource {
				w.drawerEditorBody(tk, k.file, &editorEl)
				return
			}
			w.live(func() {
				w.drawerReadBody(tk, k.file, k.kind)
			})
		})
	})
}

// drawerFileHeader is the strip above a file: the way back to the list, the
// file's name and folder, and what can be done with it.
func (w *workspace) drawerFileHeader(tk tokens, file *drawerFile, editorEl *ui.Element) {
	ui.Row().Style(style.Height(headerHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 6, 0, 6), style.Gap(6), style.BorderColor(tk.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		back := func() { w.closeDrawerFile() }
		el := ui.Row().Group().Style(style.Width(iconSize), style.Height(iconSize), style.Radius(chromeRadius), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer))
		el = hoverWash(el, tk)
		el.OnClick(back).Tooltip(locales.DrawerBack()).Children(func() {
			if src := iconSource("chevron-right", colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(15), style.Height(15), style.Rotate(180)).OnClick(back)
			}
		})
		dir := filepath.Dir(file.Path)
		if dir == "." {
			dir = ""
		}
		w.drawerStatusChip(tk, file.Status, func() {})
		ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.Text(filepath.Base(file.Path)).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.TextColor(tk.Foreground))
				if file.dirty() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(tk.Waiting)).Tooltip(locales.DrawerUnsavedTitle())
				}
			})
			if dir != "" {
				ui.Text(dir).Style(style.FontSize(11), style.SingleLine(true), style.TextColor(tk.MutedForeground))
			}
		})
		ui.Spacer()
		if file.Markdown && !file.Editing {
			label := locales.DrawerSource()
			if file.Raw {
				label = locales.DrawerPreview()
			}
			w.drawerFileAction(tk, label, false, func() {
				file.Raw = !file.Raw
				w.invalidate()
			})
		}
		if file.Editable {
			if file.Editing {
				w.drawerFileAction(tk, locales.Save(), file.dirty(), func() {
					w.saveDrawerFile()
				})
				w.drawerFileAction(tk, locales.DrawerDone(), false, func() {
					w.finishDrawerEdit()
				})
			} else {
				w.drawerFileAction(tk, locales.DrawerEdit(), false, func() {
					w.toggleDrawerEdit()
					// The text is on screen already: the keyboard
					// goes into it without a second click in it.
					if editorEl.Valid() {
						file.focusEditor = false
						// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
						editorEl.Focus()
					}
				})
			}
		}
		drawerLineCounts(tk, file.Added, file.Deleted, func() {})
	})
}

// drawerEditorBody is the file's text in the editor. The editor is retained:
// it holds the text, the carets and the scroll itself, so it is made once and
// then left alone.
func (w *workspace) drawerEditorBody(tk tokens, file *drawerFile, editorEl *ui.Element) {
	if file.View == nil {
		return
	}
	// Editing puts the file on disk at risk; the editor's own option says
	// whether the hand may type in it.
	file.View.ReadOnly = !file.Editing
	view := editor.View(file.View).Style(style.Width(style.Fill), style.Height(style.Fill))
	*editorEl = view
	focus := file.focusEditor
	file.focusEditor = false
	if focus {
		// A Markdown file that was typeset has no editor on screen: the
		// one just made takes the keyboard as Edit asked.
		view.AutoFocus()
	}
}

// drawerReadBody is what a file shows when it is not its editable text: a
// diff, a typeset Markdown preview, a picture, or why it has none of them.
func (w *workspace) drawerReadBody(tk tokens, file *drawerFile, kind drawerBodyKind) {
	body := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
	switch kind {
	case drawerBodyLoading:
		body.Style(style.Padding(16)).Children(func() {
			ui.Text(locales.DrawerLoading()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground))
		})
	case drawerBodyNote:
		body.Style(style.Padding(16)).Children(func() {
			ui.Text(file.Note).Style(style.FontSize(12), style.TextColor(tk.MutedForeground))
		})
	case drawerBodyDiff:
		body.Children(func() {
			editor.DiffView(file.Diff).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	case drawerBodyImage:
		body.Children(func() { w.drawerImageView(tk, file) })
	case drawerBodyMarkdown:
		body.Children(func() { w.drawerMarkdownView(tk, file) })
	}
}

// drawerFileAction is one word on a file's header, quiet until it carries
// unsaved edits or the pointer is over it.
func (w *workspace) drawerFileAction(tk tokens, label string, emphasized bool, pick func()) {
	color := tk.MutedForeground
	if emphasized {
		color = tk.Foreground
	}
	el := ui.ButtonBase().Group().Style(style.Height(22), style.Padding(0, 7, 0, 7), style.Radius(6), style.Cursor(style.CursorPointer)).Label(label).Role(ui.RoleButton)
	el = hoverWash(el, tk)
	el.OnClick(pick).Children(func() {
		words := []style.Attr{style.FontSize(11), style.FontWeight(500), style.TextColor(color)}
		if !emphasized {
			words = append(words, brightOnHover(tk))
		}
		ui.Text(label).Style(words...).OnClick(pick)
	})
}

// drawerMarkdownView typesets a Markdown file the way the reply reader
// typesets an agent's answer: one scrolling column, at a readable measure.
func (w *workspace) drawerMarkdownView(tk tokens, file *drawerFile) {
	doc, source := file.markdownDoc()
	scroll := ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(file.scrollState())
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(760), style.Padding(18, 22, 36, 22)).
				Selectable().Children(func() {
				if doc == nil {
					return
				}
				replyBlocks(tk, source, doc, replyStyle{
					size: 12.5, color: tk.Foreground,
				}, true)
			})
		})
	})
}

// drawerImageView shows a picture at its own size, or the drawer's width
// when it is wider.
func (w *workspace) drawerImageView(tk tokens, file *drawerFile) {
	if file.Image == nil || file.ImageW <= 0 || file.ImageH <= 0 {
		return
	}
	scroll := ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(file.scrollState())
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Align(style.Center)).Children(func() {
			imageOf(file.Image).
				Fit(ui.Contain).Style(style.Width(style.Percent(100)), style.MaxWidth(file.ImageW), style.AspectRatio(file.ImageW/file.ImageH))
		})
	})
}

// drawerNote is a centered pair of lines in place of a list: what is missing,
// and what that means, quieter than the list it stands in for.
func (w *workspace) drawerNote(tk tokens, title, hint string) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24), style.Align(style.Center), style.Justify(style.Center), style.Gap(5)).Children(func() {
		ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(tk.Foreground), style.TextAlign(style.Center))
		if hint != "" {
			ui.Text(hint).Style(style.FontSize(11), style.TextColor(tk.MutedForeground), style.TextAlign(style.Center))
		}
	})
}

// changeColor tints a change's letter: amber for a modification, green for
// something new, red for something gone or in conflict.
func changeColor(tk tokens, status byte) style.Color {
	switch status {
	case 'U', 'A':
		return tk.Working
	case 'D', '!':
		return tk.Danger
	case 'R', 'C':
		return tk.MutedForeground
	default:
		return tk.Waiting
	}
}
