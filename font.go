package main

import (
	"embed"
	"log"
	"slices"
	"sync"

	"github.com/justdoswift/gexi/internal/terminal"
	"github.com/egoist/mygo/ui"
)

// terminalFont is the terminal's family: JetBrains Mono with Nerd Font
// icons, embedded so panes look the same on a Mac that never installed it.
const terminalFont = "JetBrains Mono Nerd Font Mono"

// openMonoFont is another embedded family, Open Mono: the open Iosevka cut
// from openmono.com, offered in the pickers beside Helix Mono.
const openMonoFont = "Open Mono"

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

// terminalFallbacks follow the terminal's family for what it lacks: the
// Chinese in TsangerJinKai02 when the Mac has the licensed font, else
// PingFang SC, whose sans reads better than Core Text's own Songti
// fallback. The terminal fits them to their two cells, as it does any
// fallback glyph wider than one.
const terminalFallbacks = ", TsangerJinKai02, PingFang SC, SF Mono, Menlo, monospace"

var (
	familiesOnce sync.Once
	monoFamilies []string
)

// loadFamilies lists what the terminal's font menu offers: the embedded
// families first, then every monospaced family the system has, each once.
// FontFamilies is slow the first time, so the list is built once.
func loadFamilies() {
	monoFamilies = []string{terminalFont, openMonoFont, helixFont}
	for _, f := range ui.FontFamilies() {
		if !f.Monospaced || slices.Contains(monoFamilies, f.Name) {
			continue
		}
		monoFamilies = append(monoFamilies, f.Name)
	}
}

// terminalFontChoices lists the families the terminal's menu offers.
// current is kept at the end when it is not among them, so a stack typed by
// hand still shows what the field says.
func terminalFontChoices(current string) []string {
	familiesOnce.Do(loadFamilies)
	if current == "" || slices.Contains(monoFamilies, current) {
		return monoFamilies
	}
	return append(slices.Clone(monoFamilies), current)
}

// terminalTextFont is what a pane's terminal draws with: the family and
// size picked in Settings, else the embedded JetBrains Mono at 12.
func (w *workspace) terminalTextFont() terminal.Font {
	family := terminalFont
	if w.settings.TerminalFont != "" {
		family = w.settings.TerminalFont
	}
	size := terminalFontSizeDefault
	if w.settings.TerminalFontSize > 0 {
		size = w.settings.TerminalFontSize
	}
	return terminal.Font{
		Family:     family + terminalFallbacks,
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

// The four faces cover regular, bold, italic and bold italic; Core Text
// picks between them by weight and slant. OFL.txt beside them licenses them.
var (
	//go:embed resources/fonts/JetBrainsMonoNerdFontMono-Regular.ttf
	fontRegular []byte

	//go:embed resources/fonts/JetBrainsMonoNerdFontMono-Bold.ttf
	fontBold []byte

	//go:embed resources/fonts/JetBrainsMonoNerdFontMono-Italic.ttf
	fontItalic []byte

	//go:embed resources/fonts/JetBrainsMonoNerdFontMono-BoldItalic.ttf
	fontBoldItalic []byte
)

// registerTerminalFont adds the embedded faces under terminalFont. A face
// that fails leaves the terminal on the fallbacks above.
func registerTerminalFont() {
	for _, data := range [][]byte{fontRegular, fontBold, fontItalic, fontBoldItalic} {
		if err := ui.RegisterFont(data, terminalFont); err != nil {
			log.Printf("gexi: terminal font: %v", err)
		}
	}
}

//go:embed resources/fonts/OpenMono-*.ttf
var openMonoFontFiles embed.FS

// registerOpenMonoFont adds the embedded Open Mono faces under
// openMonoFont: Light to Bold with their italics. A face that fails leaves
// the family with the rest.
func registerOpenMonoFont() {
	entries, err := openMonoFontFiles.ReadDir("resources/fonts")
	if err != nil {
		log.Printf("gexi: open mono font: %v", err)
		return
	}
	for _, e := range entries {
		data, err := openMonoFontFiles.ReadFile("resources/fonts/" + e.Name())
		if err != nil {
			log.Printf("gexi: open mono font %s: %v", e.Name(), err)
			continue
		}
		if err := ui.RegisterFont(data, openMonoFont); err != nil {
			log.Printf("gexi: open mono font %s: %v", e.Name(), err)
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
