package main

import (
	"embed"
	"log"
	"slices"
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// terminalFont is the terminal's family: Open Mono, embedded so panes look
// the same on a Mac that never installed it.
const terminalFont = "Open Mono"

// helixFont is the other embedded family, Helix Mono: JetBrains Mono's
// measurements in HelixDB's cut. It is offered in the pickers rather than
// drawn by default.
const helixFont = "Helix Mono"

// The terminal's text size, and the range the picker offers.
const (
	terminalFontSizeDefault float32 = 12
	terminalFontSizeMin     float32 = 10
	terminalFontSizeMax     float32 = 20
)

// terminalFontSizes are the choices the size picker shows, in order.
var terminalFontSizes = []string{"10", "11", "12", "13", "14", "15", "16", "17", "18", "20"}

// terminalTextFont is what a pane's terminal draws with: the family and
// size picked in Settings, else the embedded Open Mono at 12.
func (w *workspace) terminalTextFont() terminal.Font {
	family := terminalFont
	if w.settings.TerminalFont != "" {
		family = w.settings.TerminalFont
	}
	size := terminalFontSizeDefault
	if w.settings.TerminalFontSize > 0 {
		size = w.settings.TerminalFontSize
	}
	// The embedded faces have no Chinese, and Core Text's own fallback is
	// Songti, whose serifs read badly in a terminal; PingFang SC comes
	// first for those glyphs. The terminal fits them to their two cells,
	// as it does any fallback glyph wider than one.
	return terminal.Font{
		Family:     family + ", PingFang SC, SF Mono, Menlo, monospace",
		Size:       size,
		Weight:     400,
		LineHeight: 1.2,
	}
}

// terminalFontSize is the size in force, defaulted for the row that shows
// it and for a settings file from before the choice.
func (w *workspace) terminalFontSize() float32 {
	if w.settings.TerminalFontSize > 0 {
		return w.settings.TerminalFontSize
	}
	return terminalFontSizeDefault
}

// interfaceFont is the family the chrome draws in: the system's own (""),
// which has every weight it asks for, until the user picks another in
// Settings.
func (w *workspace) interfaceFont() string {
	return w.settings.InterfaceFont
}

// applyInterfaceFont gives the frame's text the family picked for the
// interface. Context.SetTheme hands it to the root and to the widgets built
// after it, which is every widget of the frame.
func (w *workspace) applyInterfaceFont(c *ui.Context) {
	family := w.interfaceFont()
	if c.Theme().Font == family {
		return
	}
	t := *c.Theme()
	t.Font = family
	c.SetTheme(&t)
}

var (
	familiesOnce sync.Once
	monoFamilies []string
	allFamilies  []string
)

// loadFamilies sorts what the font pickers offer: the embedded families
// first, then the system's, all of them once and the monospaced also on
// their own for the terminal, which needs one.
func loadFamilies() {
	monoFamilies = []string{terminalFont, helixFont}
	allFamilies = slices.Clone(monoFamilies)
	for _, f := range ui.FontFamilies() {
		if slices.Contains(allFamilies, f.Name) {
			continue
		}
		allFamilies = append(allFamilies, f.Name)
		if f.Monospaced {
			monoFamilies = append(monoFamilies, f.Name)
		}
	}
}

// terminalFontChoices lists the families the terminal's picker offers: the
// embedded one first, then the system's monospaced families. current is
// kept at the end when it is not among them, so a hand-picked family a
// font manager has since removed still shows what the file says.
func terminalFontChoices(current string) []string {
	familiesOnce.Do(loadFamilies)
	if current == "" || slices.Contains(monoFamilies, current) {
		return monoFamilies
	}
	return append(slices.Clone(monoFamilies), current)
}

// interfaceFontFamilies lists every family the interface's picker offers,
// monospaced or not. current is kept when the system no longer has it, as
// terminalFontChoices keeps it.
func interfaceFontFamilies(current string) []string {
	familiesOnce.Do(loadFamilies)
	if current == "" || slices.Contains(allFamilies, current) {
		return allFamilies
	}
	return append(slices.Clone(allFamilies), current)
}

//go:embed resources/fonts/OpenMono-*.ttf
var openMonoFontFiles embed.FS

// registerTerminalFont adds the embedded Open Mono faces under
// terminalFont: Light to Bold with their italics, which covers the chrome's
// 300 to 600 and the terminal's 400. A face that fails leaves the family
// with the rest.
func registerTerminalFont() {
	entries, err := openMonoFontFiles.ReadDir("resources/fonts")
	if err != nil {
		log.Printf("gexi: terminal font: %v", err)
		return
	}
	for _, e := range entries {
		data, err := openMonoFontFiles.ReadFile("resources/fonts/" + e.Name())
		if err != nil {
			log.Printf("gexi: terminal font %s: %v", e.Name(), err)
			continue
		}
		if err := ui.RegisterFont(data, terminalFont); err != nil {
			log.Printf("gexi: terminal font %s: %v", e.Name(), err)
		}
	}
}

//go:embed resources/fonts/HelixMono-*.ttf
var helixFontFiles embed.FS

// registerHelixFont adds every embedded Helix Mono face under helixFont:
// the six weights and their italics, so the chrome's 300 to 600 and the
// terminal's 400 each draw a real cut. A face that fails leaves the family
// with the rest.
func registerHelixFont() {
	entries, err := helixFontFiles.ReadDir("resources/fonts")
	if err != nil {
		log.Printf("gexi: helix font: %v", err)
		return
	}
	for _, e := range entries {
		data, err := helixFontFiles.ReadFile("resources/fonts/" + e.Name())
		if err != nil {
			log.Printf("gexi: helix font %s: %v", e.Name(), err)
			continue
		}
		if err := ui.RegisterFont(data, helixFont); err != nil {
			log.Printf("gexi: helix font %s: %v", e.Name(), err)
		}
	}
}
