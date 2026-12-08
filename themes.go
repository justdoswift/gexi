package main

import (
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// A theme is one of Ghostty's: the terminal palette the app ships (hundreds
// of them, from iTerm2-Color-Schemes) plus the files in the user's Ghostty
// themes folder. The terminal draws with it, and the chrome derives its own
// surfaces from the theme's background, text and cursor, so a theme colours
// the whole window rather than a terminal inside a neutral shell.

type themeEntry struct {
	name  string
	dark  bool
	theme *terminal.Theme
}

var (
	themeCatalogOnce sync.Once
	themeCatalog     [2][]themeEntry // light, dark, as their backgrounds read
)

// catalogFor returns the themes of one appearance, sorted as Ghostty lists
// them. The first call reads every theme, so the settings page builds the
// catalog on demand rather than at launch.
func catalogFor(dark bool) []themeEntry {
	themeCatalogOnce.Do(func() {
		for _, name := range terminal.GhosttyThemes() {
			th, err := terminal.GhosttyTheme(name)
			if err != nil {
				continue
			}
			e := themeEntry{name: name, dark: themeIsDark(th), theme: th}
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

// themeExists reports whether Ghostty (or the user's theme folder) has the
// theme: a saved pick may outlive the file it named.
func themeExists(name string) bool {
	_, err := terminal.GhosttyTheme(name)
	return err == nil
}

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
func (w *workspace) tokens() tokens {
	c := ui.Current()
	// Read once as the frame is made: the theme it changes to rebuilds the
	// window, which reads it again.
	t := ui.Untrack(c.Theme)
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
	if name := w.settings.ThemeLight; name != "" {
		if th, err := terminal.GhosttyTheme(name); err == nil {
			light = th
		}
	}
	if name := w.settings.ThemeDark; name != "" {
		if th, err := terminal.GhosttyTheme(name); err == nil {
			dark = th
		}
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
	for _, p := range w.detached {
		apply(p)
	}
	w.updateChrome()
	w.invalidate()
	w.invalidateSettings()
}

// updateChrome repaints the windows' own backgrounds after a theme changes,
// so the frame behind the page matches it too, and re-tints the main window's
// material: the tint carries the theme's paper, so a theme change that did not
// reach it would leave the glass in the old colour.
func (w *workspace) updateChrome() {
	if w.win != nil {
		_ = w.win.SetBackgroundColor(w.mainBackground())
		if sidebarMaterial {
			_ = w.win.SetVibrancyTint(w.glassTint())
		}
	}
	if w.settingsWin != nil {
		_ = w.settingsWin.SetBackgroundColor(w.chromeBackground())
	}
}

// themePreview is what a card draws: the theme's own colours, as the
// terminal would show them.
type themePreview struct {
	bg, fg, accent s.Color
	palette        [16]s.Color
}

func previewFor(dark bool, name string) themePreview {
	if name == "" {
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
	th, err := terminal.GhosttyTheme(name)
	if err != nil {
		return previewFor(dark, "")
	}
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

func (w *workspace) themesPage(tk tokens) {
	c := ui.Current()
	query := w.field(&w.themeQuery)
	in := ui.TextInput(query).Placeholder(locales.ThemesSearch()).
		Style(s.Height(28), s.FontSize(12))
	// A new query starts both carousels from the beginning, where the
	// matches are.
	in.OnChange(func() {
		for i := range w.themeScroll {
			if st := w.themeScroll[i]; st != nil {
				st.ScrollTo(0, 0)
			}
		}
	})

	active := ui.Untrack(func() bool { return c.Theme().Dark })
	// The carousels show the theme picked and the Mac's appearance; the
	// search field above them stays as it is, so typing keeps the caret
	// while the app reads its state elsewhere.
	w.live(func() {
		w.themeSection(tk, query, false, !active)
		w.themeSection(tk, query, true, active)
	})
}

func (w *workspace) themeSection(tk tokens, query *ui.Signal[string], dark, active bool) {
	title := locales.ThemesLightMode()
	if dark {
		title = locales.ThemesDarkMode()
	}
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(tk.Foreground))
		if active {
			ui.Text(locales.ThemesActive()).Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
		}
	})

	// Column labels: Default over its own card, Built-in over the carousel,
	// as Rex lays the two out.
	ui.Row().Style(s.Gap(16)).Children(func() {
		ui.Row().Style(s.Width(themeCardW)).Children(func() {
			ui.Text(locales.ThemesDefault()).Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
		})
		ui.Text(locales.ThemesBuiltIn()).Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
	})

	ui.Row().Style(s.Gap(16)).Children(func() {
		selected := w.appearanceThemeName(dark) == ""
		w.themeCard(tk, "", previewFor(dark, ""), selected, func() {
			w.setTheme(dark, "")
		})
		ui.Box().Style(s.Width(1), s.Height(themeCardH+4+themeNameH), s.Background(tk.Border))
		w.themeCarousel(tk, query, dark)
	})
}

func (w *workspace) themeCarousel(tk tokens, query *ui.Signal[string], dark bool) {
	// The list follows the query: the rows of the themes that stopped
	// matching go, the ones that stayed keep their place, and the new ones
	// come in where they belong.
	entries := ui.NewMemoFunc(func() []themeEntry {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		all := catalogFor(dark)
		if q == "" {
			return all
		}
		return slices.DeleteFunc(slices.Clone(all), func(e themeEntry) bool {
			return !strings.Contains(strings.ToLower(e.name), q)
		})
	}, nil)

	state := w.themeScrollFor(dark)
	ui.Show(func() bool { return len(entries.Get()) == 0 }, func() {
		ui.Text(locales.ThemesNone()).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.Padding(2, 0, 0, 0))
	}, func() {
		ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Height(themeCardH+4+themeNameH), s.Width(s.Fill), s.Gap(themeCardGap)).TrackScroll(state).Children(func() {
			ui.For(entries, func(e themeEntry) string { return e.name }, func(e themeEntry) {
				selected := w.appearanceThemeName(dark) == e.name
				w.themeCard(tk, e.name, previewFor(dark, e.name), selected, func() {
					w.setTheme(dark, e.name)
				})
			})
		})
	})
}

// themeScrollFor is one appearance's carousel position, made the first time
// the page shows.
func (w *workspace) themeScrollFor(dark bool) *ui.ScrollState {
	i := boolInt(dark)
	if w.themeScroll[i] == nil {
		w.themeScroll[i] = ui.NewScrollState()
	}
	return w.themeScroll[i]
}

// themeCard is one theme's card: its background, its own text, a prompt in
// the ANSI colours, the cursor, and the sixteen palette dots, with the name
// beneath. The chosen card takes a ring in the system's accent.
func (w *workspace) themeCard(tk tokens, name string, pv themePreview, selected bool, pick func()) {
	ui.Column().Style(s.Width(themeCardW), s.Gap(4)).Children(func() {
		border, width := pv.bg.MixOklab(pv.fg, 0.16), float32(1)
		if selected {
			border, width = tk.SystemAccent, 2
		}
		card := ui.Column().Style(s.Width(themeCardW), s.Height(themeCardH), s.Radius(8), s.Padding(9), s.Background(pv.bg), s.BorderWidth(width), s.BorderColor(border), s.Cursor(s.CursorPointer))
		card.OnClick(pick).Children(func() {
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Text("Aa").Style(s.FontSize(16), s.FontWeight(600), s.TextColor(pv.fg)).OnClick(pick)
				ui.Spacer()
				pill := ui.Row().Style(s.Height(20), s.Padding(0, 6, 0, 6), s.Radius(4), s.Background(pv.palette[0])).OnClick(pick)
				pill.Children(func() {
					ui.Text("~/").Style(s.FontSize(11), s.TextColor(pv.palette[3])).OnClick(pick)
				})
				ui.Box().Style(s.Width(10), s.Height(20), s.Radius(4), s.Background(pv.accent)).OnClick(pick)
			})
			ui.Spacer()
			ui.Row().Style(s.Gap(2)).Children(func() {
				for _, col := range pv.palette {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(col))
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
		ui.Text(label).Style(s.Width(themeCardW), s.FontSize(11), s.TextColor(color), s.TextAlign(s.Center), s.SingleLine(true))
	})
}
