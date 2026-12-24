package vt

import "unicode"

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func cellAtAbs(t *Terminal, absRow, col int) rune {
	enter()
	vp := bvViewportRowAbs(t.h, uint64(absRow))
	if vp < 0 {
		return 0
	}
	raw := bvCellRaw(t.h, uint64(vp), uint64(col))
	tag := (raw >> 24) & 3
	payload := raw & 0xFFFFFF
	switch tag {
	case 0:
		return rune(payload)
	case 1:
		s := callString(func(p *byte, n uintptr) int64 {
			return bvGraphemeAt(t.h, uint64(vp), uint64(col), p, n)
		})
		rs := []rune(s)
		if len(rs) > 0 {
			return rs[0]
		}
		return 0
	}
	return 0
}

func wordBounds(t *Terminal, absRow, col int) (int, int) {
	cols, _ := t.Size()
	if col < 0 {
		col = 0
	}
	if col >= cols {
		col = cols - 1
	}
	r := cellAtAbs(t, absRow, col)
	if !isWordRune(r) {
		return col, col
	}
	start := col
	for start > 0 && isWordRune(cellAtAbs(t, absRow, start-1)) {
		start--
	}
	end := col
	for end < cols-1 && isWordRune(cellAtAbs(t, absRow, end+1)) {
		end++
	}
	return start, end
}

// NewGesture makes a gesture.
func NewGesture(interval uint64, distance float64) (*Gesture, error) {
	return &Gesture{interval: interval, distance: distance}, nil
}

// Free frees the gesture.
func (g *Gesture) Free(t *Terminal) { *g = Gesture{} }

func (g *Gesture) makeSelection(t *Terminal) Selection {
	cols, _ := t.Size()
	anchor, focus := g.press, g.focus
	if g.clicks == 2 {
		as, ae := wordBounds(t, anchor.row, anchor.col)
		fs, fe := wordBounds(t, focus.row, focus.col)
		if focus.row < anchor.row || (focus.row == anchor.row && focus.col < anchor.col) {
			return Selection{start: GridRef{row: focus.row, col: fs}, end: GridRef{row: anchor.row, col: ae}, rectangle: g.rect}
		}
		return Selection{start: GridRef{row: anchor.row, col: as}, end: GridRef{row: focus.row, col: fe}, rectangle: g.rect}
	}
	if g.clicks >= 3 {
		a, f := anchor, focus
		if f.row < a.row {
			a, f = f, a
		}
		return Selection{
			start: GridRef{row: a.row, col: 0},
			end:   GridRef{row: f.row, col: cols - 1},
			rectangle: g.rect,
		}
	}
	return Selection{start: anchor, end: focus, rectangle: g.rect}
}

// Press presses the pointer on cell ref at x, y pixels, at time ns.
func (g *Gesture) Press(t *Terminal, ref GridRef, x, y float64, ns uint64) (Selection, bool) {
	if g.term != t {
		g.term = t
		g.clicks = 0
	}
	if g.clicks > 0 && ns-g.pressNS <= g.interval && absf(x-g.pressX) <= g.distance && absf(y-g.pressY) <= g.distance {
		g.clicks++
	} else {
		g.clicks = 1
	}
	g.pressNS = ns
	g.pressX, g.pressY = x, y
	g.press, g.focus = ref, ref
	g.rect = false
	g.dragged = false
	g.autoscroll = 0
	if g.clicks < 2 {
		return Selection{}, false
	}
	return g.makeSelection(t), true
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// Drag moves the pressed pointer to cell ref at x, y pixels.
func (g *Gesture) Drag(t *Terminal, ref GridRef, x, y float64, geo Geometry, rect bool) (Selection, bool) {
	if g.clicks == 0 {
		return Selection{}, false
	}
	g.focus = ref
	g.rect = rect
	if ref != g.press {
		g.dragged = true
	}
	g.autoscroll = 0
	if y < 0 {
		g.autoscroll = -1
	} else if y >= float64(geo.Height) {
		g.autoscroll = 1
	}
	return g.makeSelection(t), true
}

// Tick continues a drag past an edge after the viewport scrolled.
func (g *Gesture) Tick(t *Terminal, col, row int, x, y float64, geo Geometry, rect bool) (Selection, bool) {
	if g.clicks == 0 {
		return Selection{}, false
	}
	if ref, ok := t.CellAt(col, row); ok {
		g.focus = ref
	}
	g.rect = rect
	g.dragged = true
	g.autoscroll = 0
	if y < 0 {
		g.autoscroll = -1
	} else if y >= float64(geo.Height) {
		g.autoscroll = 1
	}
	return g.makeSelection(t), true
}

// Release releases the pointer over cell ref, or outside the grid when ref is nil.
func (g *Gesture) Release(t *Terminal, ref *GridRef) {
	if ref != nil {
		g.focus = *ref
	}
	g.autoscroll = 0
}

// Dragged reports whether the pointer moved to another cell since it was pressed.
func (g *Gesture) Dragged(t *Terminal) bool { return g.dragged }

// Autoscroll reports whether a drag past an edge asks to scroll up (-1) or down (1).
func (g *Gesture) Autoscroll(t *Terminal) int { return g.autoscroll }

// Reset forgets the gesture's clicks.
func (g *Gesture) Reset(t *Terminal) {
	g.clicks = 0
	g.term = nil
	g.dragged = false
	g.autoscroll = 0
}
