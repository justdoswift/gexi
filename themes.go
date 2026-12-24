package main

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/justdoswift/gexi/internal/terminal"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// A theme is one of Rex's: the terminal's palette and the chrome's semantic
// colours come from the same theme, so a theme colours the whole window
// rather than a terminal inside a neutral shell.

type themeEntry struct {
	name  string
	dark  bool
	theme *terminal.Theme
}

var (
	themeCatalogOnce sync.Once
	themeCatalog     [2][]themeEntry // light, dark, as Rex lists them
)

// catalogFor returns the themes of one appearance, in the order Rex lists
// them. The first call reads the built-in set, so the settings page builds
// the catalog on demand rather than at launch.
func catalogFor(dark bool) []themeEntry {
	themeCatalogOnce.Do(func() {
		list := rexThemes()
		for i := range list {
			r := &list[i]
			e := themeEntry{name: r.Name, dark: r.Dark, theme: r.terminalTheme()}
			i := 0
			if e.dark {
				i = 1
			}
			themeCatalog[i] = append(themeCatalog[i], e)
		}
	})
	return themeCatalog[boolInt(dark)]
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// rexThemes are the built-in themes, read once from the resource copied from
// Rex. The settings save a theme by its name.
//
//go:embed resources/rex-themes.json
var rexThemeData []byte

type rexTheme struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Dark     bool   `json:"dark"`
	Terminal struct {
		Background    string     `json:"background"`
		Foreground    string     `json:"foreground"`
		Cursor        string     `json:"cursor"`
		CursorText    string     `json:"cursorText"`
		Selection     string     `json:"selection"`
		SelectionText string     `json:"selectionText"`
		Palette       [16]string `json:"palette"`
	} `json:"terminal"`
	Chrome struct {
		Background    string `json:"background"`
		Sidebar       string `json:"sidebar"`
		Raised        string `json:"raised"`
		Border        string `json:"border"`
		BorderStrong  string `json:"borderStrong"`
		Hover         string `json:"hover"`
		Selected      string `json:"selected"`
		Control       string `json:"control"`
		Text          string `json:"text"`
		TextSecondary string `json:"textSecondary"`
		Accent        string `json:"accent"`
		Success       string `json:"success"`
		Warning       string `json:"warning"`
		Danger        string `json:"danger"`
	} `json:"chrome"`
}

var (
	rexOnce   sync.Once
	rexList   []rexTheme
	rexByName map[string]*rexTheme
)

func rexThemes() []rexTheme {
	rexOnce.Do(func() {
		if err := json.Unmarshal(rexThemeData, &rexList); err != nil {
			panic("rex themes: " + err.Error())
		}
		rexByName = make(map[string]*rexTheme, len(rexList))
		for i := range rexList {
			rexByName[rexList[i].Name] = &rexList[i]
		}
	})
	return rexList
}

// rexThemeFor finds a theme by the name the settings save, nil when the name
// is not one of Rex's.
func rexThemeFor(name string) *rexTheme {
	rexThemes()
	return rexByName[name]
}

// terminalTheme is the theme as the terminal draws it.
func (r *rexTheme) terminalTheme() *terminal.Theme {
	t := r.Terminal
	th := &terminal.Theme{
		Background:    ui.Hex(t.Background),
		Foreground:    ui.Hex(t.Foreground),
		Cursor:        ui.Hex(t.Cursor),
		CursorText:    ui.Hex(t.CursorText),
		Selection:     ui.Hex(t.Selection),
		SelectionText: ui.Hex(t.SelectionText),
	}
	for i, c := range t.Palette {
		th.Palette[i] = ui.Hex(c)
	}
	return th
}

// themeExists reports whether the built-in set has the theme: a saved pick
// may name one the app no longer carries.
func themeExists(name string) bool { return rexThemeFor(name) != nil }

// appearanceThemeName is the theme the user picked for one appearance.
func (w *workspace) appearanceThemeName(dark bool) string {
	if dark {
		return w.settings.ThemeDark
	}
	return w.settings.ThemeLight
}

// appearanceTokens is the chrome's palette for an appearance, apart from the
// window's current one: the tint and the window colour need both.
func (w *workspace) appearanceTokens(dark bool) tokens {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
	}
	return themeTokensFor(t, w.appearanceThemeName(dark))
}

// tokens is the chrome's palette for the frame: the appearance the window
// draws and the theme picked for it.
func (w *workspace) tokens(c *ui.Context) tokens {
	t := c.Theme()
	return themeTokensFor(t, w.appearanceThemeName(t.Dark))
}

func (w *workspace) chromeBackground() string {
	return windowBackground(w.appearanceTokens(false), w.appearanceTokens(true))
}

// mainBackground is what the main window paints before its page does, and
// behind a transparent one. With Liquid Glass on it paints nothing, so the
// system material is what shows: a theme colour there would stand between
// the glass and the view, and the glass would read as a flat sheet.
func (w *workspace) mainBackground() string {
	if sidebarMaterial {
		return "#00000000"
	}
	return w.chromeBackground()
}

// terminalThemes is the pair every terminal takes: the light theme and the
// dark one, so the view follows the window's appearance as it changes. A
// side the user left unset is the toolkit's own for that appearance, not
// the other side repeated: a program asking for the background color must
// see the colors the window really has.
func (w *workspace) terminalThemes() (light, dark *terminal.Theme) {
	light, dark = terminal.LightTheme(), terminal.DarkTheme()
	if r := rexThemeFor(w.settings.ThemeLight); r != nil {
		light = r.terminalTheme()
	}
	if r := rexThemeFor(w.settings.ThemeDark); r != nil {
		dark = r.terminalTheme()
	}
	return
}

// setTheme saves the pick for one appearance and hands it to every terminal
// and to the windows' own backgrounds, so the change shows at once.
func (w *workspace) setTheme(dark bool, name string) {
	if w.appearanceThemeName(dark) == name {
		return
	}
	if dark {
		w.settings.ThemeDark = name
	} else {
		w.settings.ThemeLight = name
	}
	w.settings.save()

	light, darkTheme := w.terminalThemes()
	apply := func(p *pane) {
		if p.term != nil {
			p.term.SetTheme(light, darkTheme)
		}
		if p.stageMirror != nil {
			p.stageMirror.sink.SetTheme(light, darkTheme)
		}
	}
	for _, p := range w.allPanes() {
		apply(p)
	}
	w.syncAgentThemeFile()
	w.updateChrome()
	w.invalidate()
	w.invalidateSettings()
}

// chromeSurface is one of the app's windows, the part of it the theme
// paints from the outside: its background and the tint on its material.
type chromeSurface interface {
	SetBackgroundColor(string) error
	SetVibrancyTint(string) error
}

// styleChrome gives one window the current theme's paper: its background and,
// when liquid glass is on, the tint on its material. The tint carries the
// theme's paper, so every window that leans on the material needs it at
// creation and again when the theme changes; the settings window's rail is
// bare material, and a tint left from the old theme showed as its colour.
func (w *workspace) styleChrome(win chromeSurface) {
	if win == nil {
		return
	}
	_ = win.SetBackgroundColor(w.mainBackground())
	if sidebarMaterial {
		_ = win.SetVibrancyTint(w.glassTint())
	}
}

// updateChrome repaints both windows' own backgrounds after a theme changes,
// so the frame behind the page matches it too, and re-tints their materials:
// a theme change that did not reach the settings window would leave its
// sidebar rail in the old theme's colour.
func (w *workspace) updateChrome() {
	if w.win != nil {
		w.styleChrome(w.win)
	}
	if w.settingsWin != nil {
		w.styleChrome(w.settingsWin)
	}
}

// themePreview is what a card draws: the theme's own colours, as the
// terminal would show them.
type themePreview struct {
	bg, fg, accent ui.Color
	palette        [16]ui.Color
}

func previewFor(dark bool, name string) themePreview {
	r := rexThemeFor(name)
	if r == nil {
		th := terminal.LightTheme()
		accent := ui.LightTheme().Accent
		if dark {
			th = terminal.DarkTheme()
			accent = ui.DarkTheme().Accent
		}
		tk := defaultTokens(dark, accent)
		return themePreview{
			bg:      tk.Background,
			fg:      tk.Foreground,
			accent:  tk.SystemAccent,
			palette: th.Palette,
		}
	}
	th := r.terminalTheme()
	pv := themePreview{bg: th.Background, fg: th.Foreground, accent: th.Cursor, palette: th.Palette}
	if pv.accent.A == 0 {
		pv.accent = th.Palette[4]
	}
	return pv
}

const (
	themeCardW   float32 = 144
	themeCardH   float32 = 88
	themeCardGap float32 = 10
	themeNameH   float32 = 20
)

func (w *workspace) themesPage(c *ui.Context, tk tokens) {
	ui.TextInput(c, &w.themeQuery).Placeholder(locales.ThemesSearch()).
		Height(28).FontSize(12)

	// A new query starts both carousels from the beginning, where the
	// matches are. Building is the only place the field changes, so the
	// last query seen is enough to notice it.
	if w.themeQuery != w.themeQuerySeen {
		w.themeQuerySeen = w.themeQuery
		for i := range w.themeScroll {
			w.themeScroll[i].X = 0
		}
	}

	active := c.Theme().Dark
	w.themeSection(c, tk, false, !active)
	w.themeSection(c, tk, true, active)
}

func (w *workspace) themeSection(c *ui.Context, tk tokens, dark, active bool) {
	title := locales.ThemesLightMode()
	if dark {
		title = locales.ThemesDarkMode()
	}
	ui.Row(c).Gap(6).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(tk.Foreground)
		if active {
			ui.Text(c, locales.ThemesActive()).FontSize(11).TextColor(tk.MutedForeground)
		}
	})

	// Column labels: Default over its own card, Built-in over the carousel,
	// as Rex lays the two out.
	ui.Row(c).Gap(16).Children(func() {
		ui.Row(c).Width(themeCardW).Children(func() {
			ui.Text(c, locales.ThemesDefault()).FontSize(11).TextColor(tk.MutedForeground)
		})
		ui.Text(c, locales.ThemesBuiltIn()).FontSize(11).TextColor(tk.MutedForeground)
	})

	ui.Row(c).Gap(16).Children(func() {
		selected := w.appearanceThemeName(dark) == ""
		w.themeCard(c, tk, "", previewFor(dark, ""), selected, func() {
			w.setTheme(dark, "")
		})
		ui.Box(c).Width(1).Height(themeCardH + 4 + themeNameH).Background(tk.Border)
		w.themeCarousel(c, tk, dark)
	})
}

func (w *workspace) themeCarousel(c *ui.Context, tk tokens, dark bool) {
	entries := catalogFor(dark)
	if q := strings.ToLower(strings.TrimSpace(w.themeQuery)); q != "" {
		entries = slices.DeleteFunc(slices.Clone(entries), func(e themeEntry) bool {
			return !strings.Contains(strings.ToLower(e.name), q)
		})
	}
	if len(entries) == 0 {
		ui.Text(c, locales.ThemesNone()).FontSize(11).TextColor(tk.MutedForeground).
			Padding(2, 0, 0, 0)
		return
	}

	step := themeCardW + themeCardGap
	state := &w.themeScroll[boolInt(dark)]
	// Only the cards around the viewport are built: hundreds of themes are
	// a row long enough to make laying all of them out each frame wasteful.
	// The window is wider than any settings window, so a fling never
	// outruns it between frames.
	const window = 14
	start := int(state.X/step) - 1
	if start < 0 {
		start = 0
	}
	end := min(len(entries), start+window)
	if end == len(entries) && start > 0 {
		start = max(0, end-window)
	}

	ui.ScrollHorizontal(c).Height(themeCardH + 4 + themeNameH).
		FillWidth().TrackScroll(state).Gap(themeCardGap).Children(func() {
		if start > 0 {
			ui.Box(c).Width(float32(start)*step - themeCardGap)
		}
		for _, e := range entries[start:end] {
			entry := e
			selected := w.appearanceThemeName(dark) == entry.name
			w.themeCard(c, tk, entry.name, previewFor(dark, entry.name), selected, func() {
				w.setTheme(dark, entry.name)
			})
		}
		if rest := len(entries) - end; rest > 0 {
			ui.Box(c).Width(float32(rest)*step - themeCardGap)
		}
	})
}

// themeCard is one theme's card: its background, its own text, a prompt in
// the ANSI colours, the cursor, and the sixteen palette dots, with the name
// beneath. The chosen card takes a ring in the system's accent.
func (w *workspace) themeCard(c *ui.Context, tk tokens, name string, pv themePreview, selected bool, pick func()) {
	ui.Column(c).Width(themeCardW).Gap(4).Children(func() {
		border, width := pv.bg.MixOklab(pv.fg, 0.16), float32(1)
		if selected {
			border, width = tk.SystemAccent, 2
		}
		card := ui.Column(c).Width(themeCardW).Height(themeCardH).Radius(8).
			Padding(9).Background(pv.bg).Border(width, border).
			Cursor(ui.CursorPointer)
		card.OnClick(pick).Children(func() {
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, "Aa").FontSize(16).FontWeight(600).
					TextColor(pv.fg).OnClick(pick)
				ui.Spacer(c)
				pill := ui.Row(c).Height(20).Padding(0, 6, 0, 6).Radius(4).
					Background(pv.palette[0]).OnClick(pick)
				pill.Children(func() {
					ui.Text(c, "~/").FontSize(11).TextColor(pv.palette[3]).OnClick(pick)
				})
				ui.Box(c).Width(10).Height(20).Radius(4).
					Background(pv.accent).OnClick(pick)
			})
			ui.Spacer(c)
			ui.Row(c).Gap(2).Children(func() {
				for _, col := range pv.palette {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(col)
				}
			})
		})

		label := name
		if label == "" {
			label = locales.ThemesDefault()
		}
		color := tk.MutedForeground
		if selected {
			color = tk.Foreground
		}
		ui.Text(c, label).Width(themeCardW).FontSize(11).TextColor(color).
			TextAlign(ui.Center).SingleLine()
	})
}
