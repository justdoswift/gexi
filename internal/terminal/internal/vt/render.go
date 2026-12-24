package vt

// RenderState is a snapshot of the parts of a terminal a frame draws.
type RenderState struct {
	cols, rows int
	colors     Colors
	cursor     Cursor
	dirty      Dirty
	data       []rsRow
	cur        int
	started    bool
	baseHash   []uint64
	baseSize   [2]int
}

type rsRow struct {
	cells    []Cell
	styles   []Style
	graph    [][]rune
	wrapped  bool
	prompt   RowPrompt
	id       RowID
	selA     int
	selB     int
	selOK    bool
	dirty    bool
	hash     uint64
}

// NewRenderState makes an empty render state.
func NewRenderState() (*RenderState, error) { return &RenderState{cur: -1}, nil }

// Free frees the render state.
func (r *RenderState) Free() { *r = RenderState{} }

// BeginUpdate copies the terminal's state.
func (r *RenderState) BeginUpdate(t *Terminal) error {
	if t == nil || t.h == 0 {
		return nil
	}
	cols, rows := t.Size()
	var colors Colors
	{
		var b [780]byte
		enter()
		bvColors(t.h, 0, &b[0], uintptr(len(b)))
		colors.Foreground = RGB{b[0], b[1], b[2]}
		colors.Background = RGB{b[4], b[5], b[6]}
		colors.Cursor = RGB{b[8], b[9], b[10]}
		colors.HasCursor = b[11] != 0
		for i := 0; i < 256; i++ {
			o := 12 + i*3
			colors.Palette[i] = RGB{b[o], b[o+1], b[o+2]}
		}
	}
	var cur Cursor
	{
		var b [8]byte
		enter()
		bvCursor(t.h, &b[0], 8)
		enter()
		off := int(bvViewportOffset(t.h))
		_, totalRows := t.Size()
		y := int(u16le(b[:], 2))
		vpY := y + off
		cur.InView = vpY < totalRows
		cur.X, cur.Y = int(u16le(b[:], 0)), vpY
		st, bl := t.cursorStyle()
		cur.Style = st
		cur.Visible = b[5] != 0
		cur.Blinking = bl
	}

	// Selection state.
	var selPresent bool
	var selKind byte
	var sar, sac, sfr, sfc uint64
	{
		var b [40]byte
		enter()
		bvSelectionInfo(t.h, &b[0], uintptr(len(b)))
		if b[0] != 0 {
			selPresent = true
			selKind = b[1]
			sar, sac = u64le(b[:], 8), u64le(b[:], 16)
			sfr, sfc = u64le(b[:], 24), u64le(b[:], 32)
		}
	}
	selRow := func(absRow uint64) (int, int, bool) {
		if !selPresent {
			return 0, 0, false
		}
		ar, ac, fr, fc := sar, sac, sfr, sfc
		if ar > fr || (ar == fr && ac > fc) {
			ar, ac, fr, fc = fr, fc, ar, ac
		}
		if selKind == 3 { // block
			if absRow < ar || absRow > fr {
				return 0, 0, false
			}
			a, b := ac, fc
			if ar == fr && ac > fc {
				a, b = fc, ac
			} else if ac > fc {
				a, b = fc, ac
			}
			return int(a), int(b), true
		}
		if absRow < ar || absRow > fr {
			return 0, 0, false
		}
		if ar == fr {
			return int(ac), int(fc), true
		}
		if absRow == ar {
			return int(ac), cols - 1, true
		}
		if absRow == fr {
			return 0, int(fc), true
		}
		return 0, cols - 1, true
	}

	data := make([]rsRow, rows)
	hashes := make([]uint64, rows)
	rawBuf := make([]byte, cols*8)
	styBuf := make([]byte, cols*16)
	for y := 0; y < rows; y++ {
		enter()
		n := int(bvRowCells(t.h, uint64(y), ptrOf(rawBuf), uintptr(len(rawBuf))))
		enter()
		ns := int(bvRowStyles(t.h, uint64(y), ptrOf(styBuf), uintptr(len(styBuf))))
		cells := make([]Cell, n)
		styles := make([]Style, n)
		graph := make([][]rune, n)
		for x := 0; x < n; x++ {
			raw := u64le(rawBuf, x*8)
			payload := raw & 0xFFFFFF
			tag := (raw >> 24) & 3
			width := (raw >> 26) & 3
			hl := (raw>>28)&1 != 0
			sid := uint16((raw >> 32) & 0xFFFF)
			c := Cell{Style: sid, Wide: Wide(width), Hyperlink: hl}
			switch tag {
			case 0:
				c.Codepoint = rune(payload)
			case 1:
				s := callString(func(p *byte, m uintptr) int64 {
					return bvGraphemeAt(t.h, uint64(y), uint64(x), p, m)
				})
				rs := []rune(s)
				if len(rs) > 0 {
					c.Codepoint = rs[0]
				}
				c.Grapheme = true
				graph[x] = rs
			case 2:
				c.HasBackground = true
				c.Palette = true
				c.Background.R = uint8(payload & 0xFF)
			case 3:
				c.HasBackground = true
				c.Background = RGB{uint8(payload >> 16), uint8(payload >> 8), uint8(payload)}
			}
			cells[x] = c
		}
		for x := 0; x < n && x < ns; x++ {
			styles[x] = decodeStyle(styBuf[x*16:])
		}
		enter()
		absRow := int(bvViewportAbsRow(t.h, uint64(y)))
		enter()
		wrapped := bvRowWrapped(t.h, uint64(y)) != 0
		prompt := RowPrompt(bvRowPrompt(t.h, uint64(y)))
		idRaw := bvRowID(t.h, uint64(y))
		gen := bvRowGen(t.h, uint64(y))
		sa, sb, sok := selRow(uint64(absRow))
		// hash
		h := uint64(14695981039346656037)
		mix := func(v uint64) {
			h ^= v
			h *= 1099511628211
		}
		mix(uint64(n))
		mix(uint64(absRow))
		mix(idRaw)
		mix(uint64(gen))
		if wrapped {
			mix(1)
		}
		if prompt != NoPrompt {
			mix(uint64(prompt))
		}
		if sok {
			mix(uint64(sa)<<32 | uint64(uint32(sb)) | 1<<63)
		}
		for x := 0; x < n; x++ {
			mix(u64le(rawBuf, x*8))
			mix(u64le(styBuf, x*16))
			mix(u64le(styBuf, x*16+8))
		}
		hashes[y] = h
		data[y] = rsRow{
			cells: cells, styles: styles, graph: graph,
			wrapped: wrapped, prompt: prompt,
			id:    RowID{bits: [2]uint64{idRaw, 0}},
			selA:  sa, selB: sb, selOK: sok,
			hash: h,
		}
	}
	r.cols, r.rows = cols, rows
	r.colors = colors
	r.cursor = cur
	if !r.started || r.baseSize != [2]int{cols, rows} || len(r.baseHash) != rows {
		r.dirty = Full
		for i := range data {
			data[i].dirty = true
		}
		r.started = true
	} else {
		changed := 0
		for i := range data {
			if hashes[i] != r.baseHash[i] {
				data[i].dirty = true
				changed++
			}
		}
		switch {
		case changed == 0:
			r.dirty = Clean
		case changed == rows && rows > 0:
			r.dirty = Full
		default:
			r.dirty = Partial
		}
	}
	r.data = data
	r.cur = -1
	return nil
}

func decodeStyle(b []byte) Style {
	col := func(raw uint32) Color {
		tag := raw >> 24
		switch tag {
		case 0:
			return Color{}
		case 3:
			return Color{Kind: 2, RGB: RGB{uint8(raw >> 16), uint8(raw >> 8), uint8(raw)}}
		default:
			return Color{Kind: 1, Index: uint8(raw)}
		}
	}
	var s Style
	s.FG = col(u32le(b, 0))
	s.BG = col(u32le(b, 4))
	s.UnderlineColor = col(u32le(b, 8))
	attrs := u16le(b, 12)
	s.Bold = attrs&1 != 0
	s.Faint = attrs&2 != 0
	s.Italic = attrs&4 != 0
	s.Blink = attrs&16 != 0
	s.Inverse = attrs&32 != 0
	s.Invisible = attrs&64 != 0
	s.Strikethrough = attrs&128 != 0
	s.Overline = attrs&512 != 0
	s.Underline = int(b[14])
	return s
}

// EndUpdate finishes the update BeginUpdate started.
func (r *RenderState) EndUpdate() {}

// Update updates the render state from the terminal in one step.
func (r *RenderState) Update(t *Terminal) error {
	if err := r.BeginUpdate(t); err != nil {
		return err
	}
	r.EndUpdate()
	return nil
}

// Clean marks everything drawn.
func (r *RenderState) Clean() {
	r.dirty = Clean
	r.baseHash = make([]uint64, len(r.data))
	for i := range r.data {
		r.baseHash[i] = r.data[i].hash
		r.data[i].dirty = false
	}
	r.baseSize = [2]int{r.cols, r.rows}
}

// Dirty reports how much changed since the last Clean.
func (r *RenderState) Dirty() Dirty { return r.dirty }

// Size returns the size of the viewport in cells.
func (r *RenderState) Size() (cols, rows int) { return r.cols, r.rows }

// Colors returns the colors of the frame.
func (r *RenderState) Colors() Colors { return r.colors }

// Cursor returns the cursor of the frame.
func (r *RenderState) Cursor() Cursor { return r.cursor }

// Rows starts going through the rows of the frame.
func (r *RenderState) Rows() { r.cur = -1 }

// NextRow moves to the next row.
func (r *RenderState) NextRow() bool {
	r.cur++
	return r.cur >= 0 && r.cur < len(r.data)
}

func (r *RenderState) row() *rsRow {
	if r.cur < 0 || r.cur >= len(r.data) {
		return nil
	}
	return &r.data[r.cur]
}

// RowDirty reports whether the current row changed since Clean.
func (r *RenderState) RowDirty() bool {
	if row := r.row(); row != nil {
		return row.dirty
	}
	return false
}

// RowWrapped reports whether the current row soft-wraps into the next.
func (r *RenderState) RowWrapped() bool {
	if row := r.row(); row != nil {
		return row.wrapped
	}
	return false
}

// RowPrompt returns how the current row belongs to a shell's prompt.
func (r *RenderState) RowPrompt() RowPrompt {
	if row := r.row(); row != nil {
		return row.prompt
	}
	return NoPrompt
}

// RowID returns the identity of the current row.
func (r *RenderState) RowID() RowID {
	if row := r.row(); row != nil {
		return row.id
	}
	return RowID{}
}

// RowSelection returns the selected columns of the current row.
func (r *RenderState) RowSelection() (start, end int, ok bool) {
	if row := r.row(); row != nil && row.selOK {
		return row.selA, row.selB, true
	}
	return 0, 0, false
}

// RowCells returns the cells of the current row.
func (r *RenderState) RowCells() []Cell {
	if row := r.row(); row != nil {
		return row.cells
	}
	return nil
}

// CellStyle returns the style of cell x of the current row.
func (r *RenderState) CellStyle(x int) Style {
	if row := r.row(); row != nil && x >= 0 && x < len(row.styles) {
		return row.styles[x]
	}
	return Style{}
}

// CellGraphemes appends the codepoints of cell x of the current row to buf.
func (r *RenderState) CellGraphemes(x int, buf []rune) []rune {
	if row := r.row(); row != nil && x >= 0 && x < len(row.graph) {
		return append(buf, row.graph[x]...)
	}
	return buf
}
