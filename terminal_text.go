package main

import (
	"sync"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// terminalGridKey identifies the font a grid measurement was made for.
type terminalGridKey struct {
	family string
	size   float32
	weight int
	italic bool
}

// terminalGridMetrics are the metrics of the terminal's character grid as the
// UI text engine sees the same font: one ASCII cell and the two cells a wide
// East Asian character occupies. han is the natural advance of a uniform wide
// ideograph, such as 中.
type terminalGridMetrics struct {
	key  terminalGridKey
	cell float32
	room float32
	han  float32
}

var terminalGridCache sync.Map // map[terminalGridKey]terminalGridMetrics

// terminalGridFor measures the grid of family at size. The terminal snaps CJK
// runes to two cells; rich text normally uses natural advances, which makes
// Chinese tighter and spaces around Latin words look wider than in a pane.
func terminalGridFor(family string, size float32, weight int, italic bool) terminalGridMetrics {
	if size <= 0 {
		size = 13
	}
	if weight <= 0 {
		weight = 400
	}
	key := terminalGridKey{family: family, size: size, weight: weight, italic: italic}
	if v, ok := terminalGridCache.Load(key); ok {
		return v.(terminalGridMetrics)
	}
	font := style.Of(style.Font(family), style.FontSize(size), style.FontWeight(weight), style.Italic(italic), style.FontFeatures("kern=0"))
	cell := ui.ShapeText("0", font, 0).Width
	han := ui.ShapeText("中", font, 0).Width
	m := terminalGridMetrics{key: key, cell: cell, room: 2 * cell, han: han}
	terminalGridCache.Store(key, m)
	return m
}

// isUniformWide reports wide runes that share one full-width advance in CJK
// fonts, so a whole run can be tracked at once instead of rune by rune.
func isUniformWide(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo)
}

func hasUniformWide(value string) bool {
	for _, r := range value {
		if isUniformWide(r) {
			return true
		}
	}
	return false
}

type terminalTextKind int

const (
	terminalNarrow terminalTextKind = iota
	terminalWideRun
)

type terminalTextChunk struct {
	kind terminalTextKind
	text string
}

// splitTerminalText splits text into uniform CJK runs and everything else.
// CJK runs take the terminal's two cells; punctuation and symbols keep their
// natural glyph advances so parentheses and commas do not open wide gaps.
func splitTerminalText(value string) []terminalTextChunk {
	runes := []rune(value)
	out := make([]terminalTextChunk, 0, 4)
	for i := 0; i < len(runes); {
		if !isUniformWide(runes[i]) {
			j := i + 1
			for j < len(runes) && !isUniformWide(runes[j]) {
				j++
			}
			out = append(out, terminalTextChunk{kind: terminalNarrow, text: string(runes[i:j])})
			i = j
			continue
		}
		j := i + 1
		for j < len(runes) && isUniformWide(runes[j]) {
			j++
		}
		out = append(out, terminalTextChunk{kind: terminalWideRun, text: string(runes[i:j])})
		i = j
	}
	return out
}
