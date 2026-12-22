package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// fileFinderState is Go to File: the query, the project's files read for it,
// and the rows the query keeps. It outlives the dialog so reopening it costs
// only a fresh read of the project's file list.
type fileFinderState struct {
	open    bool
	query   string
	cursor  int
	dir     string
	files   []string
	results []string
	// line is the :line a query ends with, for a jump after the open.
	line    int
	loading bool
	err     string
	gen     int
}

// fileFindLimit is how many rows the finder draws. The query ranks every
// file; only the head is worth laying out.
const fileFindLimit = 50

// fileFindSkipDirs are the folders a non-repository walk does not descend
// into: build output and dependency trees, never the files a user means.
var fileFindSkipDirs = map[string]bool{
	".git": true, "node_modules": true, ".build": true, "DerivedData": true,
	".next": true, "target": true,
}

// openFileFinder shows Go to File over the window, reading the project's
// file list for the query.
func (w *workspace) openFileFinder() {
	dir := w.drawerDir()
	if dir == "" {
		w.flash(locales.DrawerNoProject())
		return
	}
	if w.searchOpen {
		w.closeSearch()
	}
	f := &w.drawer.find
	f.open = true
	f.query = ""
	f.cursor = 0
	f.line = 0
	f.results = nil
	f.err = ""
	f.loading = true
	f.dir = dir
	f.files = nil
	f.gen++
	gen := f.gen
	go func() {
		files, err := listProjectFiles(dir)
		w.onMain(func() {
			if w.drawer.find.gen != gen {
				return
			}
			f.loading = false
			if err != nil {
				f.err = err.Error()
			} else {
				f.files = files
				w.filterFileFinder()
			}
			w.invalidate()
		})
	}()
	w.invalidate()
}

// closeFileFinder puts the box away and forgets what it found. The file list
// goes with it, so the next open reads the project as it is then.
func (w *workspace) closeFileFinder() {
	f := &w.drawer.find
	if !f.open {
		return
	}
	f.open = false
	f.query = ""
	f.results = nil
	f.files = nil
	f.cursor = 0
	f.line = 0
	f.gen++
	w.invalidate()
}

// filterFileFinder ranks the project's files against the query. A trailing
// :line is kept out of the match and becomes the jump after the open.
func (w *workspace) filterFileFinder() {
	f := &w.drawer.find
	query, line := splitFileQuery(f.query)
	f.line = line
	query = strings.ToLower(query)
	type hit struct {
		path  string
		score int
	}
	hits := make([]hit, 0, len(f.files))
	for _, p := range f.files {
		if score, ok := fuzzyFileScore(p, query); ok {
			hits = append(hits, hit{path: p, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if len(hits[i].path) != len(hits[j].path) {
			return len(hits[i].path) < len(hits[j].path)
		}
		return hits[i].path < hits[j].path
	})
	if len(hits) > fileFindLimit {
		hits = hits[:fileFindLimit]
	}
	f.results = f.results[:0]
	for _, h := range hits {
		f.results = append(f.results, h.path)
	}
	if f.cursor >= len(f.results) {
		f.cursor = len(f.results) - 1
	}
	if f.cursor < 0 {
		f.cursor = 0
	}
}

// splitFileQuery separates the :line a query may end with, as frex's finder
// does. A colon that is not a line number stays part of the path.
func splitFileQuery(q string) (string, int) {
	q = strings.TrimSpace(q)
	i := strings.LastIndexByte(q, ':')
	if i < 0 || i == len(q)-1 {
		return q, 0
	}
	n, err := strconv.Atoi(q[i+1:])
	if err != nil || n < 1 {
		return q, 0
	}
	return q[:i], n
}

// fuzzyFileScore matches query's characters in order through path, rewarding
// runs and matches at the start of a segment, and a match in the file's own
// name. query is already lowercased.
func fuzzyFileScore(path, query string) (int, bool) {
	if query == "" {
		return 0, true
	}
	p := strings.ToLower(path)
	score, at, prev := 0, 0, -2
	for _, r := range query {
		i := strings.IndexRune(p[at:], r)
		if i < 0 {
			return 0, false
		}
		i += at
		score++
		if i == prev+1 {
			score += 4
		}
		if i == 0 || strings.ContainsRune("/_.- ", rune(p[i-1])) {
			score += 8
		}
		prev = i
		at = i + len(string(r))
	}
	if base := p[strings.LastIndexByte(p, '/')+1:]; strings.Contains(base, query) {
		score += 10
	}
	score -= len(path) / 20
	return score, true
}

// listProjectFiles reads the files Go to File offers: what Git tracks and
// what it does not ignore, which leaves build output out. A folder outside a
// repository is walked instead, with the usual build piles skipped.
func listProjectFiles(dir string) ([]string, error) {
	if out, err := gitOutput(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"); err == nil {
		files := make([]string, 0, bytes.Count(out, []byte{0}))
		for _, p := range strings.Split(string(out), "\x00") {
			// A tracked file deleted from the working tree is still in the
			// index; it is not a file the finder can open.
			if p == "" {
				continue
			}
			if st, err := os.Stat(filepath.Join(dir, p)); err == nil && st.Mode().IsRegular() {
				files = append(files, p)
			}
		}
		sort.Strings(files)
		return files, nil
	}
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if fileFindSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) >= 20000 {
			return fs.SkipAll
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// openFoundFile opens the finder's choice in the drawer, at the query's line
// when it named one.
func (w *workspace) openFoundFile(path string) {
	line := w.drawer.find.line
	w.closeFileFinder()
	w.openDrawerPath(path, line)
}

// openDrawerPath shows path in the files tab as another tab, leaving any
// unsaved work where it is.
func (w *workspace) openDrawerPath(path string, line int) {
	w.openDrawerPathNow(path, line)
}

func (w *workspace) openDrawerPathNow(path string, line int) {
	dir := w.drawerDir()
	if dir == "" {
		return
	}
	if !w.drawer.open {
		w.openDrawer(drawerTabFiles)
	} else if w.drawer.tab != drawerTabFiles {
		w.setDrawerTabNow(drawerTabFiles)
	}
	w.openFileAt(dir, path, line)
}

// fileFinderDialog is Go to File: one field, the ranked paths under it, and
// the line a query can name after a colon.
func (w *workspace) fileFinderDialog(c *ui.Context, tk tokens) {
	f := &w.drawer.find
	panel := ui.DialogBase(c, &f.open, func(back, panel ui.Element) {
		shade := ui.RGBA(0, 0, 0, 0.10)
		if tk.Dark {
			shade = ui.RGBA(0, 0, 0, 0.32)
		}
		back.Background(shade).Transition(ui.ElementTransition{
			Duration:     dialogMotion,
			Ease:         ui.EaseOut,
			ExitDuration: dialogExitMotion,
			Enter:        &ui.Motion{},
			Exit:         &ui.Motion{},
		})
		panel.Transition(ui.ElementTransition{
			Duration:     dialogMotion,
			Ease:         ui.EaseOut,
			ExitDuration: dialogExitMotion,
			Enter:        &ui.Motion{Y: -10, Scale: 0.98},
			Exit:         &ui.Motion{Y: -6, Scale: 0.99},
		})
		if liquid(c) && tk.Dark {
			panel = panel.Width(560).Clip().Radius(12).Material(dialogGlass(tk)).
				Shadow(0, 40, 100, 0, ui.RGB(0, 0, 0).Alpha(0.5))
		} else {
			panel = raised(panel.Width(560).Clip().Radius(12).Background(tk.Background), tk)
		}
		panel.Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				field := ui.Row(c).Height(52).FillWidth().AlignItems(ui.Center).Gap(8).
					PaddingStart(16).PaddingEnd(16).Cursor(ui.CursorText)
				var in ui.Element
				field.OnClick(func() { in.Focus() }).Children(func() {
					if src := iconSource("search", colorHex(tk.MutedForeground)); src != nil {
						ui.Image(c, src).Width(16).Height(16).IgnoreInput(true)
					}
					in = ui.TextInputBase(c, &f.query).Label(locales.MenuGoToFile()).
						Placeholder(locales.FileFindPlaceholder()).
						PlaceholderColor(tk.MutedForeground).
						FontSize(14).FontWeight(300).FillWidth().AutoFocus()
				})
				ui.Box(c).Height(1).FillWidth().Background(tk.Border)
				if in.Changed() {
					f.cursor = 0
					w.filterFileFinder()
				}
				switch {
				case f.loading:
					ui.Text(c, locales.DrawerLoading()).FontSize(13).
						TextColor(tk.MutedForeground).Padding(14, 12, 14, 12)
				case f.err != "":
					ui.Text(c, locales.FileFindFailed(f.err)).FontSize(12).
						TextColor(tk.MutedForeground).Padding(14, 12, 14, 12)
				case len(f.results) == 0:
					ui.Text(c, locales.FileFindEmpty()).FontSize(13).
						TextColor(tk.MutedForeground).Padding(14, 12, 14, 12)
				default:
					n := len(f.results)
					switch {
					case c.Shortcut(0, ui.KeyDown):
						f.cursor = min(f.cursor+1, n-1)
						w.invalidate()
					case c.Shortcut(0, ui.KeyUp):
						f.cursor = max(f.cursor-1, 0)
						w.invalidate()
					case c.Shortcut(0, ui.KeyHome):
						f.cursor = 0
						w.invalidate()
					case c.Shortcut(0, ui.KeyEnd):
						f.cursor = n - 1
						w.invalidate()
					}
					if in.Submitted() {
						w.openFoundFile(f.results[f.cursor])
					}
					ui.Scroll(c).FillWidth().MaxHeight(360).Padding(6).
						ScrollbarStyle(sidebarScrollbar).Children(func() {
						w.fileFinderRows(c, tk)
					})
				}
				ui.Box(c).Height(1).FillWidth().Background(tk.Border)
				ui.Text(c, locales.FileFindHint()).FontSize(10.5).
					TextColor(tk.MutedForeground).Padding(7, 12, 8, 12)
			})
		})
	})
	if panel.Dismissed() {
		w.closeFileFinder()
	}
}

// fileFinderRows lists the query's head, the chosen row marked as the
// search's results are.
func (w *workspace) fileFinderRows(c *ui.Context, tk tokens) {
	f := &w.drawer.find
	for i, p := range f.results {
		chosen := i == f.cursor
		row := ui.ButtonBase(c).Height(30).FillWidth().Justify(ui.Start).
			AlignItems(ui.Center).Gap(8).PaddingStart(10).PaddingEnd(10).
			Radius(chromeRadius).MarginX(2).MarginY(1).
			Label(p).Role(ui.RoleGroup).AccessSelected(chosen)
		if chosen || row.Hovered() {
			if liquid(c) {
				row = rowSkin(row, c, tk)
			} else {
				row = row.Background(tk.Foreground.Alpha(0.08))
			}
		}
		pick := func() { w.openFoundFile(p) }
		row.OnClick(pick).Children(func() {
			if src := iconSource(fileIconName(filepath.Base(p)), colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
			}
			name, dir := filepath.Base(p), filepath.Dir(p)
			if dir == "." {
				dir = ""
			}
			color := tk.Foreground
			if ch, ok := w.drawer.byPath[p]; ok {
				color = changeColor(tk, ch.Status)
			}
			ui.Text(c, name).FontSize(12.5).FontWeight(500).SingleLine().
				TextColor(color).Shrink(1).OnClick(pick)
			if dir != "" {
				ui.Text(c, dir).FontSize(11).SingleLine().
					TextColor(tk.MutedForeground).Shrink(2).OnClick(pick)
			}
			ui.Spacer(c).OnClick(pick)
		})
	}
}
