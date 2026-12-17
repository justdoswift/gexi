package sweet

import (
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Span is a run of terminal text with one SGR style (parameters for ESC[..m,
// empty for plain). Style numbers, not colours, so the terminal's own theme
// decides what they look like.
type Span struct {
	Text  string
	Style string
}

// Line is one terminal row of styled spans.
type Line []Span

// RenderMarkdown turns markdown into styled terminal lines no wider than
// width. It covers what coding agents write: headings, paragraphs, emphasis,
// inline code, fenced code, lists, quotes, links, rules, and tables.
func RenderMarkdown(src string, width int) []Line {
	if width < 8 {
		width = 8
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	doc := markdownParser().Parser().Parse(text.NewReader([]byte(src)))
	b := &mdBuilder{src: []byte(src), width: width}
	b.block(doc)
	for len(b.lines) > 0 && len(b.lines[len(b.lines)-1]) == 0 {
		b.lines = b.lines[:len(b.lines)-1]
	}
	return b.lines
}

var mdParser = goldmark.New(goldmark.WithExtensions(extension.GFM))

func markdownParser() goldmark.Markdown { return mdParser }

// RuneWidth is the terminal cell width of one rune: 2 for East Asian wide
// characters and emoji, 0 for combining or control ones, 1 otherwise.
func RuneWidth(r rune) int { return runeWidth(r) }

// WrapText wraps plain text in one style, with prefix on the first line and
// cont on the lines after it.
func WrapText(text string, prefix, cont []Span, width int, style string) []Line {
	return wrapRunes(flatten([]Span{{Text: text, Style: style}}), prefix, cont, width)
}

// WrapSpans wraps already styled spans, with prefix on the first line and
// cont on the lines after it.
func WrapSpans(spans, prefix, cont []Span, width int) []Line {
	return wrapRunes(flatten(spans), prefix, cont, width)
}

// DisplayWidth is the number of terminal cells s takes.
func DisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

func runeWidth(r rune) int {
	switch {
	case r == 0 || r == '\u200b' || r == '\ufeff':
		return 0
	case r < 32:
		return 0
	case r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd)):
		return 2
	}
	return 1
}

// ANSI renders the line with its styles. Trailing unstyled padding is kept
// as written; callers that need an exact width pad themselves.
func (l Line) ANSI() string {
	var b strings.Builder
	for _, s := range l {
		if s.Text == "" {
			continue
		}
		if s.Style == "" {
			b.WriteString(s.Text)
		} else {
			b.WriteString("\x1b[" + s.Style + "m" + s.Text + "\x1b[0m")
		}
	}
	return b.String()
}

func (l Line) Width() int {
	w := 0
	for _, s := range l {
		w += DisplayWidth(s.Text)
	}
	return w
}

func spansWidth(spans []Span) int {
	w := 0
	for _, s := range spans {
		w += DisplayWidth(s.Text)
	}
	return w
}

type styledRune struct {
	r     rune
	style string
}

func flatten(spans []Span) []styledRune {
	var out []styledRune
	for _, s := range spans {
		for _, r := range s.Text {
			out = append(out, styledRune{r: r, style: s.Style})
		}
	}
	return out
}

func joinSpans(prefix []Span, rs []styledRune) Line {
	line := append(Line(nil), prefix...)
	for _, r := range rs {
		if n := len(line); n > 0 && line[n-1].Style == r.style {
			line[n-1].Text += string(r.r)
		} else {
			line = append(line, Span{Text: string(r.r), Style: r.style})
		}
	}
	return line
}

// wrapRunes wraps styled runes to width, with prefix on the first line and
// cont on every line after it. It breaks at a space when one is near the
// edge, and anywhere else, which is what CJK text needs.
func wrapRunes(rs []styledRune, prefix, cont []Span, width int) []Line {
	var lines []Line
	curPrefix := prefix
	avail := width - spansWidth(curPrefix)
	var cur []styledRune
	curW := 0
	emit := func(part []styledRune) {
		lines = append(lines, joinSpans(curPrefix, part))
		curPrefix = cont
		avail = width - spansWidth(curPrefix)
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r.r == '\n' {
			emit(cur)
			cur, curW = nil, 0
			continue
		}
		w := runeWidth(r.r)
		if curW+w > avail && len(cur) > 0 {
			cut := -1
			if r.r != ' ' {
				for j := len(cur) - 1; j > 0; j-- {
					if cur[j].r == ' ' {
						cut = j
						break
					}
				}
			}
			if cut > 0 {
				rest := append([]styledRune(nil), cur[cut+1:]...)
				emit(cur[:cut])
				cur = rest
				curW = 0
				for _, x := range cur {
					curW += runeWidth(x.r)
				}
				if r.r == ' ' {
					continue
				}
			} else {
				emit(cur)
				cur, curW = nil, 0
			}
		}
		cur = append(cur, r)
		curW += w
	}
	if len(cur) > 0 || len(lines) == 0 {
		emit(cur)
	}
	return lines
}

type mdBuilder struct {
	src   []byte
	width int
	lines []Line
}

func (b *mdBuilder) blank() {
	if len(b.lines) > 0 && len(b.lines[len(b.lines)-1]) > 0 {
		b.lines = append(b.lines, Line{})
	}
}

func (b *mdBuilder) add(spans []Span, prefix, cont []Span) {
	b.lines = append(b.lines, wrapRunes(flatten(spans), prefix, cont, b.width)...)
}

func (b *mdBuilder) block(n ast.Node) {
	switch t := n.(type) {
	case *ast.Document:
		for c := t.FirstChild(); c != nil; c = c.NextSibling() {
			b.block(c)
		}
	case *ast.Heading:
		b.blank()
		style := "1"
		if t.Level == 1 {
			style = "1;4"
		}
		b.add(inlineSpans(t, b.src, style), nil, nil)
		b.blank()
	case *ast.Paragraph:
		b.add(inlineSpans(t, b.src, ""), nil, nil)
	case *ast.TextBlock:
		b.add(inlineSpans(t, b.src, ""), nil, nil)
	case *ast.FencedCodeBlock:
		b.blank()
		lines := t.Lines()
		var spans []Span
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			text := strings.TrimSuffix(string(seg.Value(b.src)), "\n")
			if i > 0 {
				spans = append(spans, Span{Text: "\n"})
			}
			spans = append(spans, Span{Text: text, Style: "2"})
		}
		prefix := []Span{{Text: "  ", Style: "2"}}
		b.add(spans, prefix, prefix)
		b.blank()
	case *ast.CodeBlock:
		b.blank()
		lines := t.Lines()
		var spans []Span
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			text := strings.TrimSuffix(string(seg.Value(b.src)), "\n")
			if i > 0 {
				spans = append(spans, Span{Text: "\n"})
			}
			spans = append(spans, Span{Text: text, Style: "2"})
		}
		prefix := []Span{{Text: "  ", Style: "2"}}
		b.add(spans, prefix, prefix)
		b.blank()
	case *ast.List:
		b.blank()
		number := t.Start
		for item := t.FirstChild(); item != nil; item = item.NextSibling() {
			marker := "• "
			if t.IsOrdered() {
				marker = fmt.Sprintf("%d. ", number)
				number++
			}
			b.listItem(item, marker)
		}
		b.blank()
	case *ast.Blockquote:
		sub := &mdBuilder{src: b.src, width: b.width - 2}
		if sub.width < 4 {
			sub.width = 4
		}
		for c := t.FirstChild(); c != nil; c = c.NextSibling() {
			sub.block(c)
		}
		b.blank()
		prefix := []Span{{Text: "│ ", Style: "2"}}
		for _, line := range sub.lines {
			b.lines = append(b.lines, append(append(Line(nil), prefix...), line...))
		}
		b.blank()
	case *ast.ThematicBreak:
		b.blank()
		n := b.width
		if n > 24 {
			n = 24
		}
		b.lines = append(b.lines, Line{{Text: strings.Repeat("─", n), Style: "2"}})
		b.blank()
	case *ast.HTMLBlock:
		lines := t.Lines()
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			text := strings.TrimSuffix(string(seg.Value(b.src)), "\n")
			b.add([]Span{{Text: text, Style: "2"}}, nil, nil)
		}
	case *gast.Table:
		b.table(t)
	case *ast.ListItem:
		b.listItem(t, "• ")
	default:
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			b.block(c)
		}
	}
}

func (b *mdBuilder) listItem(item ast.Node, marker string) {
	prefix := []Span{{Text: marker, Style: "2"}}
	cont := []Span{{Text: strings.Repeat(" ", DisplayWidth(marker)), Style: "2"}}
	first := true
	for c := item.FirstChild(); c != nil; c = c.NextSibling() {
		switch c.(type) {
		case *ast.TextBlock, *ast.Paragraph:
			spans := inlineSpans(c, b.src, "")
			if first {
				b.add(spans, prefix, cont)
				first = false
			} else {
				b.add(spans, cont, cont)
			}
		default:
			// A nested list or code block keeps its own structure, indented
			// by the marker's width.
			sub := &mdBuilder{src: b.src, width: b.width - spansWidth(cont)}
			if sub.width < 4 {
				sub.width = 4
			}
			sub.block(c)
			for _, line := range sub.lines {
				b.lines = append(b.lines, append(append(Line(nil), cont...), line...))
			}
			first = false
		}
	}
}

// table draws a GFM table as a grid with box-drawing borders, padding each
// cell to its column's width and following the column alignment. Columns
// shrink and cells wrap when the table is wider than the pane.
func (b *mdBuilder) table(t *gast.Table) {
	type row [][]Span
	var rows []row
	for n := t.FirstChild(); n != nil; n = n.NextSibling() {
		header := false
		if _, ok := n.(*gast.TableHeader); ok {
			header = true
		}
		var cells [][]Span
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			style := ""
			if header {
				style = "1"
			}
			cells = append(cells, inlineSpans(c, b.src, style))
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return
	}
	ncols := 0
	for _, r := range rows {
		if len(r) > ncols {
			ncols = len(r)
		}
	}
	widths := make([]int, ncols)
	for _, r := range rows {
		for i := 0; i < ncols && i < len(r); i++ {
			if w := spansWidth(r[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}
	// The grid is 1 + sum(width+3) cells wide: two spaces of padding and one
	// border per column.
	total := func() int {
		n := 1
		for _, w := range widths {
			n += w + 3
		}
		return n
	}
	for total() > b.width {
		widest := -1
		for i, w := range widths {
			if w > 1 && (widest < 0 || w > widths[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			break
		}
		widths[widest]--
	}
	border := func(left, mid, right string) Line {
		line := Line{{Text: left, Style: "2"}}
		for i, w := range widths {
			if i > 0 {
				line = append(line, Span{Text: mid, Style: "2"})
			}
			line = append(line, Span{Text: strings.Repeat("─", w+2), Style: "2"})
		}
		line = append(line, Span{Text: right, Style: "2"})
		return line
	}
	align := func(i int) gast.Alignment {
		if i < len(t.Alignments) {
			return t.Alignments[i]
		}
		return gast.AlignNone
	}
	b.blank()
	b.lines = append(b.lines, border("┌", "┬", "┐"))
	for ri, r := range rows {
		cellLines := make([][]Line, ncols)
		height := 1
		for i := 0; i < ncols; i++ {
			var cell []Span
			if i < len(r) {
				cell = r[i]
			}
			ls := wrapRunes(flatten(cell), nil, nil, max(widths[i], 1))
			cellLines[i] = ls
			if len(ls) > height {
				height = len(ls)
			}
		}
		for li := 0; li < height; li++ {
			line := Line{{Text: "│", Style: "2"}}
			for i := 0; i < ncols; i++ {
				var content Line
				if li < len(cellLines[i]) {
					content = cellLines[i][li]
				}
				pad := widths[i] - content.Width()
				if pad < 0 {
					pad = 0
				}
				leftPad, rightPad := 0, pad
				switch align(i) {
				case gast.AlignRight:
					leftPad, rightPad = pad, 0
				case gast.AlignCenter:
					leftPad = pad / 2
					rightPad = pad - leftPad
				}
				line = append(line, Span{Text: " "})
				if leftPad > 0 {
					line = append(line, Span{Text: strings.Repeat(" ", leftPad)})
				}
				line = append(line, content...)
				if rightPad > 0 {
					line = append(line, Span{Text: strings.Repeat(" ", rightPad)})
				}
				line = append(line, Span{Text: " "}, Span{Text: "│", Style: "2"})
			}
			b.lines = append(b.lines, line)
		}
		if ri == 0 && len(rows) > 1 {
			b.lines = append(b.lines, border("├", "┼", "┤"))
		}
	}
	b.lines = append(b.lines, border("└", "┴", "┘"))
	b.blank()
}

// inlineSpans renders the inline content of n with base style.
func inlineSpans(n ast.Node, src []byte, style string) []Span {
	var out []Span
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		out = append(out, nodeSpans(c, src, style)...)
	}
	return out
}

func withStyle(base, extra string) string {
	switch {
	case base == "":
		return extra
	case extra == "":
		return base
	default:
		return base + ";" + extra
	}
}

func textOf(n ast.Node, src []byte) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Value(src))
		case *ast.String:
			b.Write(t.Value)
		default:
			b.WriteString(textOf(c, src))
		}
	}
	return b.String()
}

func nodeSpans(n ast.Node, src []byte, style string) []Span {
	switch t := n.(type) {
	case *ast.Text:
		text := string(t.Value(src))
		if t.SoftLineBreak() {
			text += " "
		}
		if t.HardLineBreak() {
			text += "\n"
		}
		return []Span{{Text: text, Style: style}}
	case *ast.String:
		return []Span{{Text: string(t.Value), Style: style}}
	case *ast.CodeSpan:
		return []Span{{Text: textOf(n, src), Style: "36"}}
	case *ast.Emphasis:
		if t.Level >= 2 {
			return inlineSpans(t, src, withStyle(style, "1"))
		}
		return inlineSpans(t, src, withStyle(style, "3"))
	case *ast.Link:
		inner := inlineSpans(t, src, withStyle(style, "4"))
		url := string(t.Destination)
		if url != "" && url != textOf(t, src) {
			inner = append(inner, Span{Text: " (" + url + ")", Style: "2"})
		}
		return inner
	case *ast.AutoLink:
		url := string(t.URL(src))
		return []Span{{Text: url, Style: withStyle(style, "4")}}
	case *ast.Image:
		return []Span{{Text: "🖼 " + textOf(t, src), Style: withStyle(style, "2")}}
	case *gast.Strikethrough:
		return inlineSpans(t, src, withStyle(style, "9"))
	case *ast.RawHTML:
		return nil
	default:
		return inlineSpans(n, src, style)
	}
}
