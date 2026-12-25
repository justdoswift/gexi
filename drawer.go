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
	scroll ui.ScrollState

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
	tabScroll ui.ScrollState

	// Go to File's dialog: its query and the project's files.
	find fileFinderState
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
func branchPillWidth(c *ui.Context, info branchPillInfo) float32 {
	textW := func(text string, size float32) float32 {
		tw, _ := c.MeasureText(0, ui.Span{Text: text, Size: size})
		return tw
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
func (w *workspace) branchPill(c *ui.Context, tk tokens, p *pane, hint string) {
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
	el := ui.Row(c).Height(chipHeight).Radius(chipRadius).Padding(0, chipPadX).Gap(chipGap).
		AlignItems(ui.Center).Shrink(1).Cursor(ui.CursorPointer)
	if el.Hovered() {
		active = true
	}
	if active {
		color = tk.Foreground
	}
	el = badge(c, el, tk, active)
	// A remote pane's branch is the host's: its changes open on the host,
	// not here, so the pill only names it.
	pick := func() { w.toggleChangesDrawer(info.dir) }
	if p.remote != nil {
		pick = func() {}
		el = el.Cursor(ui.CursorDefault)
		if hint == "" {
			hint = info.branch
		}
	}
	if hint == "" {
		hint = locales.DrawerOpenChanges()
	}
	el.Tooltip(hint).OnClick(pick).Children(func() {
		if src := iconSource("branch", colorHex(tk.MutedForeground)); src != nil {
			ui.Image(c, src).Width(12).Height(12).IgnoreInput(true)
		}
		textColor := color
		if unmeasured {
			textColor = tk.Waiting
		}
		ui.Text(c, shortBranch(info.branch)).FontSize(chipFont).SingleLine().
			Shrink(1).TextColor(textColor).OnClick(pick)
		if info.added > 0 {
			ui.Text(c, "+"+strconv.Itoa(info.added)).FontSize(chipFontNum).Shrink(0).
				TextColor(tk.Working).OnClick(pick)
		}
		if info.deleted > 0 {
			ui.Text(c, "−"+strconv.Itoa(info.deleted)).FontSize(chipFontNum).Shrink(0).
				TextColor(tk.Danger).OnClick(pick)
		}
	})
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
		d.tabScroll = ui.ScrollState{}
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
			w.drawer.tabScroll = ui.ScrollState{}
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
	d.tabScroll = ui.ScrollState{}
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
			*file = *loaded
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
	f.focusEditor = true
	f.doc, f.source = nil, nil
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
	f.doc, f.source = nil, nil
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
			*f = *loaded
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
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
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
func (w *workspace) drawerView(c *ui.Context, tk tokens) {
	d := &w.drawer
	if !d.open && !d.closing {
		return
	}
	w.syncDrawerDir()
	c.Key("drawer")
	el := ui.Column(c).Absolute().Top(0).Bottom(0).Right(0)
	// Opening and closing slide the drawer itself, so its list is laid out
	// once at the width it keeps and its file names do not re-truncate on
	// every frame of the move. A width it takes while it is already open —
	// the diff tab is wider than the list — still eases in place.
	width := d.width()
	if d.open && d.shown {
		width = el.Animate("drawerWidth", d.width(), sidebarMotion)
	}
	// A drawer is its own surface: the theme's background and a hairline, not
	// glass. Glass over a terminal in light mode reads as a grey sheet, which
	// is not what the theme's white is meant to say.
	el = el.Width(width)
	if liquid(c) && tk.Dark {
		el = sheet(el.Material(paneGlass(tk)).BorderWidth(0, 0, 0, 1).BorderColor(tk.Border), tk)
	} else {
		el = sheet(el.Background(tk.Background).BorderWidth(0, 0, 0, 1).BorderColor(tk.Border), tk)
	}
	el = el.Clip()
	// A drawer is an overlay, so Escape closes it wherever the keyboard is.
	if el.OverlayShortcut(0, ui.KeyEscape) {
		w.closeDrawer()
	}
	pose := ui.Pose{}
	if d.closing {
		pose = ui.Pose{X: d.width()}
	} else if !d.shown {
		// The first frame starts it off the edge; the next, a millisecond
		// later, lets it slide in.
		d.shown = true
		pose = ui.Pose{X: d.width()}
		c.After(time.Millisecond)
	}
	el = el.AnimatePose(pose, ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut})
	el.Children(func() {
		w.drawerResizer(c, tk)
		w.drawerHeader(c, tk)
		if len(d.tabs) > 0 {
			w.drawerTabStrip(c, tk)
		}
		w.drawerTabShortcuts(c)
		if d.file != nil {
			w.drawerFileView(c, tk, d.file)
			return
		}
		switch {
		case w.drawerProject() == nil:
			w.drawerNote(c, tk, locales.DrawerNoProject(), "")
		case d.tab == drawerTabChanges:
			w.drawerScopeRow(c, tk)
			w.drawerChanges(c, tk)
		default:
			w.drawerFiles(c, tk)
		}
	})
}

// drawerTabStrip is the open files above the tree or the file: the active
// tab lifted, a dirty one dotted, and each with its own close.
func (w *workspace) drawerTabStrip(c *ui.Context, tk tokens) {
	d := &w.drawer
	ui.ScrollHorizontal(c).FillWidth().Height(30).Shrink(0).Gap(2).
		Padding(0, 6, 0, 6).AlignItems(ui.Center).TrackScroll(&d.tabScroll).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.Border).Children(func() {
		for _, f := range d.tabs {
			w.drawerTabItem(c, tk, f)
		}
	})
}

func (w *workspace) drawerTabItem(c *ui.Context, tk tokens, f *drawerFile) {
	d := &w.drawer
	active := d.file == f
	color := tk.MutedForeground
	if active {
		color = tk.Foreground
	}
	row := ui.ButtonBase(c).Height(24).MaxWidth(200).Padding(0, 7, 0, 7).
		Gap(5).Radius(6).Justify(ui.Start).AlignItems(ui.Center).
		Label(filepath.Base(f.Path)).Role(ui.RoleTab).AccessSelected(active).
		Cursor(ui.CursorPointer)
	if active {
		if liquid(c) {
			row = rowSkin(row, c, tk)
		} else {
			row = row.Background(tk.Active)
		}
	} else if row.Hovered() {
		row = row.Background(hoverInk(c, tk))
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
			w.drawerStatusChip(c, tk, f.Status, pick)
		} else if src := iconSource(fileIconName(filepath.Base(f.Path)), colorHex(color)); src != nil {
			ui.Image(c, src).Width(13).Height(13).IgnoreInput(true)
		}
		ui.Text(c, filepath.Base(f.Path)).FontSize(11.5).FontWeight(500).
			SingleLine().Shrink(1).TextColor(color).OnClick(pick)
		if f.dirty() {
			ui.Box(c).Width(5).Height(5).Radius(2.5).Shrink(0).
				Background(tk.Waiting).Tooltip(locales.DrawerUnsavedTitle())
		}
		close := ui.Row(c).Width(16).Height(16).Radius(4).Center().Shrink(0).
			Cursor(ui.CursorPointer).Label(locales.DrawerTabClose(filepath.Base(f.Path))).
			Tooltip(locales.DrawerTabClose(filepath.Base(f.Path)))
		close = hoverWash(c, close, tk)
		close.OnClick(func() { w.closeDrawerTab(f) }).Children(func() {
			if src := iconSource("x", colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(9).Height(9).IgnoreInput(true)
			}
		})
	})
}

// drawerTabShortcuts gives Cmd+1 through Cmd+9 to the open tabs, as a
// browser gives them to its own.
func (w *workspace) drawerTabShortcuts(c *ui.Context) {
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
		c.OnWindowShortcut(ui.Cmd, key, func() {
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
func (w *workspace) drawerResizer(c *ui.Context, tk tokens) {
	edge := ui.Box(c).Absolute().Left(-3).Top(0).Width(6).FillHeight().
		Cursor(ui.CursorResizeEW)
	if dx, _, ok := edge.Dragged(); ok && dx != 0 {
		d := &w.drawer
		next := d.width() - dx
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
}

// drawerHeader holds the drawer's two sections and the close button. The
// sections are labels standing on the header's own edge, with an ink rule
// under the one in front: the scope row below them is the quiet control, so
// the header reads as a bar rather than as a second toolbar.
func (w *workspace) drawerHeader(c *ui.Context, tk tokens) {
	d := &w.drawer
	ui.Row(c).Height(headerHeight).Shrink(0).FillWidth().Padding(0, 6, 0, 6).
		Gap(2).AlignItems(ui.Center).FocusGroup(ui.Horizontal).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.Border).Children(func() {
		count := ""
		if n := len(d.listedChanges()); n > 0 {
			count = strconv.Itoa(n)
		}
		w.drawerTab(c, tk, locales.DrawerChanges(), count, d.tab == drawerTabChanges, func() {
			w.setDrawerTab(drawerTabChanges)
		})
		w.drawerTab(c, tk, locales.DrawerFiles(), "", d.tab == drawerTabFiles, func() {
			w.setDrawerTab(drawerTabFiles)
		})
		ui.Spacer(c)
		iconButtonInFrame(c, tk, "x", func() { w.closeDrawer() }, locales.DrawerClose())
	})
}

// drawerTab is one section's name on the header, with the count of what it
// holds beside it and an ink rule under the section in front.
func (w *workspace) drawerTab(c *ui.Context, tk tokens, label, count string, active bool, pick func()) {
	color := tk.MutedForeground
	if active {
		color = tk.Foreground
	}
	el := ui.ButtonBase(c).Height(headerHeight).Padding(0, 7, 0, 7).Gap(5).
		Justify(ui.Start).AlignItems(ui.Center).
		Label(label).Role(ui.RoleTab).AccessSelected(active)
	if !active && el.Hovered() {
		color = tk.Foreground
	}
	el.OnClick(pick).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(color)
		if count != "" {
			ui.Text(c, count).FontSize(10.5).TextColor(tk.MutedForeground)
		}
		if active {
			ui.Box(c).Absolute().Left(7).Right(7).Bottom(0).Height(2).
				Radius(1).Background(tk.Foreground).IgnoreInput(true)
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
func (w *workspace) drawerScopeRow(c *ui.Context, tk tokens) {
	d := &w.drawer
	ui.Row(c).Height(32).Shrink(0).FillWidth().Padding(5, 8, 5, 5).
		Gap(2).AlignItems(ui.Center).Children(func() {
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
			el := ui.Row(c).Height(22).Padding(0, 8, 0, 8).Radius(6).
				Cursor(ui.CursorPointer)
			fill := ui.Transparent
			if selected {
				color = tk.Foreground
				// A step up from the drawer's paper: a grey on the
				// light sheet, a tenth of the ink on the dark one, as
				// the sidebar's chosen row is drawn.
				fill = tk.Active
				if tk.Dark {
					fill = tk.Foreground.Alpha(0.10)
				}
			} else if el.Hovered() {
				fill = hoverInk(c, tk)
			}
			el = el.Background(el.AnimateColor("scopeFill", fill,
				ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}))
			pick := func() { w.setDrawerScope(opt.scope) }
			el.OnClick(pick).Children(func() {
				ui.Text(c, opt.label).FontSize(11).FontWeight(500).
					TextColor(color).OnClick(pick)
			})
		}
		ui.Spacer(c)
		if d.scope == drawerScopeBranch && d.branchName != "" {
			ui.Text(c, locales.DrawerAgainst(d.branchName)).FontSize(11).
				SingleLine().TextColor(tk.MutedForeground)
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
func (w *workspace) drawerChanges(c *ui.Context, tk tokens) {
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
		w.drawerNote(c, tk, err, "")
		return
	case len(files) == 0 && busy:
		w.drawerNote(c, tk, locales.DrawerLoading(), "")
		return
	case len(files) == 0:
		if d.scope == drawerScopeBranch {
			if d.branchName == "" {
				w.drawerNote(c, tk, locales.DrawerNoBase(), "")
			} else {
				w.drawerNote(c, tk, locales.DrawerNoBranchChanges(d.branchName), "")
			}
			return
		}
		w.drawerNote(c, tk, locales.DrawerNoChanges(), locales.DrawerCleanHint())
		return
	}
	root := filepath.Base(d.dir)
	ui.Column(c).Fill().FocusGroup(ui.Vertical).Children(func() {
		ui.Scroll(c).Fill().Padding(4, 6, 10, 6).
			ScrollbarStyle(sidebarScrollbar).Children(func() {
			for _, g := range groupChanges(files) {
				label := g.dir
				if label == "" {
					// The checkout's own files read under its name, so the
					// folder they sit in is named once, as the others are.
					label = root
				}
				w.drawerGroupLabel(c, tk, label)
				for _, f := range g.files {
					w.drawerChangeRow(c, tk, f)
				}
			}
		})
		w.drawerSummary(c, tk, files)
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
func (w *workspace) drawerGroupLabel(c *ui.Context, tk tokens, label string) {
	ui.Row(c).Height(26).FillWidth().PaddingStart(8).PaddingEnd(8).Gap(8).
		AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(16).Height(16).Center().Children(func() {
			if src := iconSource("folder", colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(13).Height(13).IgnoreInput(true).Opacity(0.75)
			}
		})
		ui.Text(c, label).FontSize(11).FontWeight(500).SingleLine().
			TextColor(tk.MutedForeground)
	})
}

// drawerChangeRow is one change: its mark, its name, and what it costs in
// lines, aligned at the right so the column can be read down.
func (w *workspace) drawerChangeRow(c *ui.Context, tk tokens, f changedFile) {
	pick := func() { w.openChange(f) }
	row := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8, 0, 8).Gap(8).
		Radius(chromeRadius).Justify(ui.Start).AlignItems(ui.Center).
		Label(f.name()).Role(ui.RoleGroup)
	if row.Hovered() {
		if liquid(c) {
			row = rowSkin(row, c, tk)
		} else {
			row = row.Background(tk.Active)
		}
	}
	row.OnClick(pick).Children(func() {
		w.drawerStatusChip(c, tk, f.Status, pick)
		ui.Text(c, f.name()).FontSize(12).SingleLine().Shrink(1).
			TextColor(tk.Foreground).OnClick(pick)
		ui.Spacer(c).OnClick(pick)
		drawerLineCounts(c, tk, f.Added, f.Deleted, pick)
	})
}

// drawerStatusChip is a change's letter on its own tint: the letters stack
// into a column the eye can run down, and the letter says what the colour
// only repeats. The tint is mixed into the drawer's own paper rather than
// laid over it, so the letter can be checked against what it really sits on
// and darkened until it reads.
func (w *workspace) drawerStatusChip(c *ui.Context, tk tokens, status byte, pick func()) {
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
	ui.Row(c).Width(16).Height(16).Radius(4).Center().Shrink(0).
		Background(tint).OnClick(pick).Children(func() {
		ui.Text(c, string(status)).FontSize(9.5).FontWeight(600).
			TextColor(ink).OnClick(pick)
	})
}

// drawerLineCounts is a change's added and deleted lines, in the colours the
// branch pill uses for the same numbers. Each side keeps a column of its own,
// so the numbers line up down the list even where one side is empty.
func drawerLineCounts(c *ui.Context, tk tokens, added, deleted int, pick func()) {
	if added == 0 && deleted == 0 {
		return
	}
	column := func(value int, sign string, color ui.Color, width float32) {
		if value == 0 {
			ui.Box(c).Width(width).OnClick(pick)
			return
		}
		ui.Text(c, sign+strconv.Itoa(value)).FontSize(10).Width(width).
			TextAlign(ui.End).TextColor(color).OnClick(pick)
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		column(added, "+", tk.Working, 30)
		column(deleted, "−", tk.Danger, 24)
	})
}

// drawerSummary is the list's foot: how many files, and how the lines divide
// between what the change adds and what it takes away.
func (w *workspace) drawerSummary(c *ui.Context, tk tokens, files []changedFile) {
	added, deleted := 0, 0
	for _, f := range files {
		added += f.Added
		deleted += f.Deleted
	}
	ui.Row(c).Height(32).Shrink(0).FillWidth().Padding(0, 14, 0, 14).
		Gap(6).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.Border).Children(func() {
		ui.Text(c, locales.DrawerFileCount(len(files))).FontSize(11).
			TextColor(tk.MutedForeground)
		ui.Spacer(c)
		if added+deleted == 0 {
			return
		}
		drawerChangeBar(c, tk, added, deleted)
		if added > 0 {
			ui.Text(c, "+"+strconv.Itoa(added)).FontSize(10).TextColor(tk.Working)
		}
		if deleted > 0 {
			ui.Text(c, "−"+strconv.Itoa(deleted)).FontSize(10).TextColor(tk.Danger)
		}
	})
}

// drawerChangeBar is the summary's little measure: one bar split between the
// added and the deleted lines, so the shape of the change reads before the
// numbers do.
func drawerChangeBar(c *ui.Context, tk tokens, added, deleted int) {
	const width float32 = 46
	addW := width * float32(added) / float32(added+deleted)
	if added > 0 && addW < 2 {
		addW = 2
	}
	if deleted > 0 && width-addW < 2 {
		addW = width - 2
	}
	ui.Row(c).Width(width).Height(4).Radius(2).Background(tk.Active).
		Clip().Shrink(0).Children(func() {
		if added > 0 {
			ui.Box(c).Width(addW).FillHeight().Background(tk.Working)
		}
		if deleted > 0 {
			ui.Box(c).Width(width - addW).FillHeight().Background(tk.Danger)
		}
	})
}

// drawerFiles walks the project's folders, opening one at a time.
func (w *workspace) drawerFiles(c *ui.Context, tk tokens) {
	dir := w.drawerDir()
	if dir == "" {
		return
	}
	ui.Scroll(c).Fill().FocusGroup(ui.Vertical).Padding(6, 6, 6, 6).
		ScrollbarStyle(sidebarScrollbar).Children(func() {
		w.drawerTree(c, tk, dir, "", 0)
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
func (w *workspace) drawerTree(c *ui.Context, tk tokens, dir, rel string, depth int) {
	for _, e := range w.drawerEntries(dir, rel) {
		e := e
		row := ui.ButtonBase(c).FillWidth().Height(30).PaddingStart(8 + float32(depth)*12).
			PaddingEnd(8).Gap(6).Radius(chromeRadius).Justify(ui.Start).AlignItems(ui.Center).
			Label(e.name).Role(ui.RoleGroup)
		if row.Hovered() {
			if liquid(c) {
				row = rowSkin(row, c, tk)
			} else {
				row = row.Background(tk.Active)
			}
		}
		if e.dir {
			open := w.drawer.expanded[e.path]
			toggle := func() {
				w.drawer.expanded[e.path] = !open
				w.invalidate()
			}
			row = row.Expanded(open)
			// Right opens the folder and Left closes it, as a tree's arrows
			// do; Up and Down move between rows through the focus group.
			if row.Shortcut(0, ui.KeyRight) && !open || row.Shortcut(0, ui.KeyLeft) && open {
				toggle()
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
					ui.Image(c, src).Width(13).Height(13)
				}
				if src := iconSource("folder", colorHex(tk.MutedForeground)); src != nil {
					ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
				}
				ui.Text(c, e.name).FontSize(12).SingleLine().
					TextColor(nameColor)
				ui.Spacer(c)
			})
			if open {
				// The rows open under the folder, in the same scroll view.
				w.drawerTree(c, tk, dir, e.path, depth+1)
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
			ui.Box(c).Width(13)
			if src := iconSource(fileIconName(e.name), colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
			}
			ui.Text(c, e.name).FontSize(12).SingleLine().
				TextColor(nameColor)
			ui.Spacer(c)
			if isChanged {
				drawerLineCounts(c, tk, changed.Added, changed.Deleted, pick)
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
func (w *workspace) drawerFileView(c *ui.Context, tk tokens, file *drawerFile) {
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(headerHeight).Shrink(0).FillWidth().Padding(0, 6, 0, 6).
			Gap(6).BorderWidth(0, 0, 1, 0).BorderColor(tk.Border).Children(func() {
			back := func() { w.closeDrawerFile() }
			el := ui.Row(c).Width(iconSize).Height(iconSize).Radius(chromeRadius).
				Border(1, ui.Transparent).
				Center().Cursor(ui.CursorPointer)
			el = hoverWash(c, el, tk)
			el.OnClick(back).Tooltip(locales.DrawerBack()).Children(func() {
				if src := iconSource("chevron-right", colorHex(tk.MutedForeground)); src != nil {
					ui.Image(c, src).Width(15).Height(15).Rotate(180).OnClick(back)
				}
			})
			dir := filepath.Dir(file.Path)
			if dir == "." {
				dir = ""
			}
			w.drawerStatusChip(c, tk, file.Status, func() {})
			ui.Column(c).Gap(1).Shrink(1).Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, filepath.Base(file.Path)).FontSize(12).FontWeight(500).
						SingleLine().TextColor(tk.Foreground)
					if file.dirty() {
						ui.Box(c).Width(6).Height(6).Radius(3).Shrink(0).
							Background(tk.Waiting).Tooltip(locales.DrawerUnsavedTitle())
					}
				})
				if dir != "" {
					ui.Text(c, dir).FontSize(11).SingleLine().
						TextColor(tk.MutedForeground)
				}
			})
			ui.Spacer(c)
			if file.Markdown && !file.Editing {
				label := locales.DrawerSource()
				if file.Raw {
					label = locales.DrawerPreview()
				}
				w.drawerFileAction(c, tk, label, false, func() {
					file.Raw = !file.Raw
					w.invalidate()
				})
			}
			if file.Editable {
				if file.Editing {
					w.drawerFileAction(c, tk, locales.Save(), file.dirty(), func() {
						w.saveDrawerFile()
					})
					w.drawerFileAction(c, tk, locales.DrawerDone(), false, func() {
						w.finishDrawerEdit()
					})
				} else {
					w.drawerFileAction(c, tk, locales.DrawerEdit(), false, func() {
						w.toggleDrawerEdit()
					})
				}
			}
			drawerLineCounts(c, tk, file.Added, file.Deleted, func() {})
		})
		body := ui.Column(c).Fill()
		switch {
		case !file.Ready:
			body.Padding(16).Children(func() {
				ui.Text(c, locales.DrawerLoading()).FontSize(12).
					TextColor(tk.MutedForeground)
			})
		case file.Note != "":
			body.Padding(16).Children(func() {
				ui.Text(c, file.Note).FontSize(12).TextColor(tk.MutedForeground)
			})
		case file.Diff != nil:
			body.Children(func() { editor.DiffView(c, file.Diff).Fill() })
		case file.Image != nil:
			body.Children(func() { w.drawerImageView(c, tk, file) })
		case file.View != nil:
			if file.Markdown && !file.Raw && !file.Editing {
				body.Children(func() { w.drawerMarkdownView(c, tk, file) })
			} else {
				body.Children(func() {
					view := editor.View(c, file.View).Fill()
					if file.focusEditor {
						// Clicking Edit puts the keyboard in the text
						// without a second click in it.
						view.Focus()
						file.focusEditor = false
					}
				})
			}
		}
	})
}

// drawerFileAction is one word on a file's header, quiet until it carries
// unsaved edits or the pointer is over it.
func (w *workspace) drawerFileAction(c *ui.Context, tk tokens, label string, emphasized bool, pick func()) {
	color := tk.MutedForeground
	if emphasized {
		color = tk.Foreground
	}
	el := ui.ButtonBase(c).Height(22).Padding(0, 7, 0, 7).Radius(6).
		Label(label).Role(ui.RoleButton).Cursor(ui.CursorPointer)
	el = hoverWash(c, el, tk)
	if el.Hovered() {
		color = tk.Foreground
	}
	el.OnClick(pick).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).
			TextColor(color).OnClick(pick)
	})
}

// drawerMarkdownView typesets a Markdown file the way the reply reader
// typesets an agent's answer: one scrolling column, at a readable measure.
func (w *workspace) drawerMarkdownView(c *ui.Context, tk tokens, file *drawerFile) {
	doc, source := file.markdownDoc()
	scroll := ui.Scroll(c.Key("markdown:" + file.Path)).Fill().TrackScroll(&file.scroll)
	scroll.Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(760).Padding(18, 22, 36, 22).
				Selectable().Children(func() {
				if doc == nil {
					return
				}
				replyBlocks(c, tk, source, doc, replyStyle{
					size: 12.5, color: tk.Foreground,
				}, true)
			})
		})
	})
}

// drawerImageView shows a picture at its own size, or the drawer's width
// when it is wider.
func (w *workspace) drawerImageView(c *ui.Context, tk tokens, file *drawerFile) {
	if file.Image == nil || file.ImageW <= 0 || file.ImageH <= 0 {
		return
	}
	scroll := ui.Scroll(c.Key("image:" + file.Path)).Fill().TrackScroll(&file.scroll)
	scroll.Children(func() {
		ui.Column(c).FillWidth().Padding(16).AlignItems(ui.Center).Children(func() {
			ui.Image(c, file.Image).WidthPercent(100).MaxWidth(file.ImageW).
				AspectRatio(file.ImageW / file.ImageH).Fit(ui.Contain)
		})
	})
}

// drawerNote is a centered pair of lines in place of a list: what is missing,
// and what that means, quieter than the list it stands in for.
func (w *workspace) drawerNote(c *ui.Context, tk tokens, title, hint string) {
	ui.Column(c).Fill().Padding(24).Center().Gap(5).Children(func() {
		ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(tk.Foreground).
			TextAlign(ui.Center)
		if hint != "" {
			ui.Text(c, hint).FontSize(11).TextColor(tk.MutedForeground).
				TextAlign(ui.Center)
		}
	})
}

// changeColor tints a change's letter: amber for a modification, green for
// something new, red for something gone or in conflict.
func changeColor(tk tokens, status byte) ui.Color {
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
