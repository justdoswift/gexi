package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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
//
// The dialog is mounted for the window's life and shows while its signal says
// so; its content is made each time it opens. What changes while it is open —
// the read of the project, the query's head, the row the keys are on — is
// made again within it, and the field itself stays where it is so typing
// keeps the caret.
func (w *workspace) fileFinderDialog(tk tokens) {
	f := &w.drawer.find
	ui.DialogBase(w.dialogOpen(&f.open), func(back, panel ui.Element) {
		shade := s.RGBA(0, 0, 0, 0.10)
		if tk.Dark {
			shade = s.RGBA(0, 0, 0, 0.32)
		}
		back.Style(s.Background(shade), ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: dialogMotion, Ease: ui.EaseOut},
			Colors:    true,
		}))
		panel.Style(
			s.Width(560), s.Overflow(s.Clip), s.Radius(12),
			ui.Animate(&ui.Transition{
				Animation:    ui.Animation{Duration: dialogMotion, Ease: ui.EaseOut},
				ExitDuration: dialogExitMotion,
				Colors:       true,
				Pose:         true,
				Shadow:       true,
			}),
			s.Enter(s.Y(-10), s.Scale(0.98)),
			s.Exit(s.Y(-6), s.Scale(0.99)),
		)
		if liquid() && tk.Dark {
			panel = panel.Style(s.Background(s.Transparent), s.Shadow(s.BoxShadow{Y: 40, Blur: 100, Color: s.RGBA(0, 0, 0, 0.5)})).Material(dialogGlass(tk))
		} else {
			panel = panel.Style(s.Background(tk.Background))
			panel = raised(panel, tk)
		}
		panel.Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				query := w.field(&f.query)
				field := ui.Row().Style(s.Height(52), s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingStart(16), s.PaddingEnd(16), s.Cursor(s.CursorText))
				var in ui.Element
				field.OnClick(func() { in.Focus() }).Children(func() {
					if src := iconSource("search", colorHex(tk.MutedForeground)); src != nil {
						imageOf(src).Style(s.Width(16), s.Height(16)).IgnoreInput(true)
					}
					input := ui.TextInputBase(query).Placeholder(locales.FileFindPlaceholder())
					input.Label(locales.MenuGoToFile())
					// The keys the field would move its caret with move
					// the choice instead, as a finder's list does.
					input.OnTextKey(func(k ui.TextKey) bool {
						n := len(f.results)
						switch k.Key {
						case ui.KeyDown:
							if n > 0 {
								f.cursor = min(f.cursor+1, n-1)
								w.invalidate()
							}
							return true
						case ui.KeyUp:
							if n > 0 {
								f.cursor = max(f.cursor-1, 0)
								w.invalidate()
							}
							return true
						case ui.KeyHome:
							f.cursor = 0
							w.invalidate()
							return true
						case ui.KeyEnd:
							if n > 0 {
								f.cursor = n - 1
								w.invalidate()
							}
							return true
						}
						return false
					})
					input.OnSubmit(func() {
						if n := len(f.results); n > 0 {
							w.openFoundFile(f.results[min(f.cursor, n-1)])
						}
					})
					input.OnChange(func() {
						f.query = query.Peek()
						f.cursor = 0
						w.filterFileFinder()
						w.invalidate()
					})
					in = input.Style(s.PlaceholderColor(tk.MutedForeground), s.FontSize(14), s.FontWeight(300), s.Width(s.Fill)).AutoFocus()
				})
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.Border))
				w.live(func() {
					w.fileFinderResults(tk)
				})
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.Border))
				ui.Text(locales.FileFindHint()).Style(s.FontSize(10.5), s.TextColor(tk.MutedForeground), s.Padding(7, 12, 8, 12))
			})
		})
	})
}

// fileFinderResults is what the box shows under its field: the read, the
// query's head, or why there is neither.
func (w *workspace) fileFinderResults(tk tokens) {
	f := &w.drawer.find
	switch {
	case f.loading:
		ui.Text(locales.DrawerLoading()).Style(s.FontSize(13), s.TextColor(tk.MutedForeground), s.Padding(14, 12, 14, 12))
	case f.err != "":
		ui.Text(locales.FileFindFailed(f.err)).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.Padding(14, 12, 14, 12))
	case len(f.results) == 0:
		ui.Text(locales.FileFindEmpty()).Style(s.FontSize(13), s.TextColor(tk.MutedForeground), s.Padding(14, 12, 14, 12))
	default:
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(360), s.Padding(6)).
			ScrollbarStyle(sidebarScrollbar).Children(func() {
			w.fileFinderRows(tk)
		})
	}
}

// fileFinderRows lists the query's head, the chosen row marked as the
// search's results are.
func (w *workspace) fileFinderRows(tk tokens) {
	f := &w.drawer.find
	for i, p := range f.results {
		chosen := i == f.cursor
		row := ui.ButtonBase().Style(s.Height(30), s.Width(s.Fill), s.Justify(s.Start), s.Align(s.Center), s.Gap(8), s.PaddingStart(10), s.PaddingEnd(10), s.Radius(chromeRadius), s.Margin(1, 2, 1, 2)).
			Label(p).Role(ui.RoleGroup).AccessSelected(chosen)
		row = hoverWash(row, tk)
		if chosen {
			row = row.Style(s.Background(tk.Foreground.Alpha(0.08)))
		}
		pick := func() { w.openFoundFile(p) }
		row.OnClick(pick).Children(func() {
			if src := iconSource(fileIconName(filepath.Base(p)), colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(s.Width(14), s.Height(14)).IgnoreInput(true)
			}
			name, dir := filepath.Base(p), filepath.Dir(p)
			if dir == "." {
				dir = ""
			}
			color := tk.Foreground
			if ch, ok := w.drawer.byPath[p]; ok {
				color = changeColor(tk, ch.Status)
			}
			ui.Text(name).Style(s.FontSize(12.5), s.FontWeight(500), s.SingleLine(true), s.TextColor(color), s.Shrink(1)).OnClick(pick)
			if dir != "" {
				ui.Text(dir).Style(s.FontSize(11), s.SingleLine(true), s.TextColor(tk.MutedForeground), s.Shrink(2)).OnClick(pick)
			}
			ui.Spacer().OnClick(pick)
		})
	}
}
