package vt

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Terminal is a terminal emulator backed by Blood's pkg/vt.
type Terminal struct {
	h             uint64
	effects       Effects
	mu            sync.Mutex // guards non-Blood state below
	mouseShape    int
	pasteMode     bool
	extraModes    map[Mode]bool
	defaults      map[Mode]bool
	title         string
	pwd           string
	cellW         int
	cellH         int
	defCurStyle   CursorStyle
	defCurBlink   bool
	curCurStyle   CursorStyle
	curCurBlink   bool
	curIsDefault  bool
	feedPending   []byte
	inPrompt      bool
	redrawActive  bool
	promptCleared bool
	pollBuf       []byte
	scan          scanState
	pastePW       string
}

// NewTerminal makes a terminal of cols columns and rows rows.
func NewTerminal(cols, rows int, effects Effects) (*Terminal, error) {
	if !Loaded() {
		return nil, errors.New("vt: Blood library is not loaded")
	}
	enter()
	h := bvNew(uint64(max(rows, 1)), uint64(max(cols, 1)))
	if h == 0 {
		return nil, errors.New("vt: terminal creation failed")
	}
	t := &Terminal{
		h:            h,
		effects:      effects,
		extraModes:   map[Mode]bool{66: false, 67: false, 1035: false, 1036: false, 1039: false},
		defaults:     map[Mode]bool{},
		pollBuf:      make([]byte, 64*1024),
		mouseShape:   8,
		cellW:        8,
		cellH:        16,
		defCurStyle:  CursorBlock,
		defCurBlink:  true,
		curCurStyle:  CursorBlock,
		curCurBlink:  true,
		curIsDefault: true,
	}
	return t, nil
}

// Free frees the terminal.
func (t *Terminal) Free() {
	if t == nil || t.h == 0 {
		return
	}
	enter()
	bvFree(t.h)
	t.h = 0
}

// Write processes output of the program.
func (t *Terminal) Write(p []byte) {
	if t == nil || t.h == 0 || len(p) == 0 {
		return
	}
	oldTitle, oldPwd := t.Title(), t.Pwd()
	oldSync := t.Mode(ModeSyncOutput)
	if t.effects.Dark != nil {
		enter()
		bvSetColorScheme(t.h, t.effects.Dark())
	}
	t.extraWrite(p)
	feed := t.filterFeed(p)
	if len(feed) > 0 {
		enter()
		bvFeed(t.h, ptrOf(feed), uintptr(len(feed)))
	}
	// Drain reply/event queue.
	for {
		enter()
		n := bvPoll(t.h, ptrOf(t.pollBuf), uintptr(len(t.pollBuf)))
		if n <= 0 {
			break
		}
		if t.effects.WritePTY != nil {
			t.effects.WritePTY(append([]byte(nil), t.pollBuf[:n]...))
		}
		if n < int64(len(t.pollBuf)) {
			break
		}
	}
	if bvTakeBell(t.h) != 0 && t.effects.Bell != nil {
		t.effects.Bell()
	}
	if nt := t.Title(); nt != oldTitle {
		if t.effects.TitleChanged != nil {
			t.effects.TitleChanged()
		}
	}
	if np := t.Pwd(); np != oldPwd {
		if t.effects.PwdChanged != nil {
			t.effects.PwdChanged()
		}
	}
	if ns := t.Mode(ModeSyncOutput); ns != oldSync && t.effects.RenderHold != nil {
		t.effects.RenderHold(ns)
	}
	_ = oldTitle
	_ = oldPwd
}

// extraWrite runs the Go-side scanner for sequences Blood does not handle
// itself (OSC 52/5522, notifications, pointer shape, mode 5522).
func (t *Terminal) extraWrite(p []byte) {
	t.scanInput(p)
}

// Resize sets the size of the screen in cells, and of a cell in pixels.
func (t *Terminal) Resize(cols, rows, cellWidth, cellHeight int) error {
	if t == nil || t.h == 0 {
		return errors.New("vt: terminal is freed")
	}
	cw, ch := max(cellWidth, 1), max(cellHeight, 1)
	t.mu.Lock()
	t.cellW, t.cellH = cw, ch
	t.mu.Unlock()
	t.mu.Lock()
	doClear := t.redrawActive && t.inPrompt && !t.promptCleared
	t.mu.Unlock()
	if doClear && !t.AltScreen() {
		enter()
		sz := bvSize(t.h)
		oldCols, oldRows := int(sz&0xFFFFFFFF), int(sz>>32)
		if max(cols, 1) != oldCols || max(rows, 1) != oldRows {
			t.clearPrompt()
			t.mu.Lock()
			t.promptCleared = true
			t.mu.Unlock()
		}
	}
	enter()
	bvResize(t.h, uint64(max(cols, 1)), uint64(max(rows, 1)), uint32(cw), uint32(ch))
	return nil
}

// Size returns the size of the screen in cells.
func (t *Terminal) Size() (cols, rows int) {
	if t == nil || t.h == 0 {
		return 0, 0
	}
	enter()
	v := bvSize(t.h)
	return int(v & 0xFFFFFFFF), int(v >> 32)
}

// Cursor returns the cursor's column and row in the active screen.
func (t *Terminal) Cursor() (x, y int) {
	var b [8]byte
	enter()
	bvCursor(t.h, &b[0], 8)
	return int(u16le(b[:], 0)), int(u16le(b[:], 2))
}

// Reset resets the terminal fully (RIS).
func (t *Terminal) Reset() {
	t.mu.Lock()
	t.curCurStyle, t.curCurBlink, t.curIsDefault = t.defCurStyle, t.defCurBlink, true
	t.mu.Unlock()
	if t == nil || t.h == 0 {
		return
	}
	enter()
	bvReset(t.h)
	t.mu.Lock()
	defs := make(map[Mode]bool, len(t.defaults))
	for k, v := range t.defaults {
		defs[k] = v
	}
	t.mu.Unlock()
	for m, v := range defs {
		t.SetMode(m, v)
	}
}

// SetColors sets the default colors, which programs may change.
func (t *Terminal) SetColors(fg, bg RGB, cursor *RGB, palette *[256]RGB) {
	if t == nil || t.h == 0 {
		return
	}
	spec := make([]byte, 11)
	spec[0], spec[1], spec[2] = fg.R, fg.G, fg.B
	spec[3], spec[4], spec[5] = bg.R, bg.G, bg.B
	if cursor != nil {
		spec[6] = 1
		spec[7], spec[8], spec[9] = cursor.R, cursor.G, cursor.B
	}
	if palette != nil {
		spec = make([]byte, 11+256*3)
		spec[0], spec[1], spec[2] = fg.R, fg.G, fg.B
		spec[3], spec[4], spec[5] = bg.R, bg.G, bg.B
		if cursor != nil {
			spec[6] = 1
			spec[7], spec[8], spec[9] = cursor.R, cursor.G, cursor.B
		}
		spec[10] = 1
		for i := 0; i < 256; i++ {
			o := 11 + i*3
			spec[o], spec[o+1], spec[o+2] = palette[i].R, palette[i].G, palette[i].B
		}
	}
	enter()
	bvSetColors(t.h, ptrOf(spec), uintptr(len(spec)))
}

// SetScrollback limits the scrollback to about n bytes.
func (t *Terminal) SetScrollback(n int) {
	if t == nil || t.h == 0 {
		return
	}
	enter()
	bvSetScrollback(t.h, uint64(max(n, 0)))
}

// SetTerminfoName sets the name of the terminfo entry the terminal reports.
func (t *Terminal) SetTerminfoName(name string) {}

// SetDefaultCursor sets the cursor that programs reset to (DECSCUSR 0).
func (t *Terminal) SetDefaultCursor(s CursorStyle, blink bool) {
	t.mu.Lock()
	t.defCurStyle, t.defCurBlink = s, blink
	if t.curIsDefault {
		t.curCurStyle, t.curCurBlink = s, blink
	}
	t.mu.Unlock()
}

func (t *Terminal) cursorStyle() (CursorStyle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.curCurStyle, t.curCurBlink
}

func (t *Terminal) resetCursor() {
	t.mu.Lock()
	t.curCurStyle, t.curCurBlink, t.curIsDefault = t.defCurStyle, t.defCurBlink, true
	t.mu.Unlock()
}

func (t *Terminal) setCursorDECSCUSR(ps int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ps == 0 {
		t.curCurStyle, t.curCurBlink, t.curIsDefault = t.defCurStyle, t.defCurBlink, true
		return
	}
	t.curIsDefault = false
	switch ps {
	case 1:
		t.curCurStyle, t.curCurBlink = CursorBlock, true
	case 2:
		t.curCurStyle, t.curCurBlink = CursorBlock, false
	case 3:
		t.curCurStyle, t.curCurBlink = CursorUnderline, true
	case 4:
		t.curCurStyle, t.curCurBlink = CursorUnderline, false
	case 5:
		t.curCurStyle, t.curCurBlink = CursorBar, true
	case 6:
		t.curCurStyle, t.curCurBlink = CursorBar, false
	}
}

// filterFeed holds an incomplete escape sequence at the end of a read until
// its remaining bytes arrive, then forwards it untouched.
func (t *Terminal) filterFeed(p []byte) []byte {
	if len(t.feedPending) == 0 && len(p) == 0 {
		return nil
	}
	b := append(t.feedPending, p...)
	out := make([]byte, 0, len(b))
	i := 0
	for i < len(b) {
		if b[i] != 0x1b {
			out = append(out, b[i])
			i++
			continue
		}
		if i+1 >= len(b) {
			goto hold
		}
		switch b[i+1] {
		case ']':
			j := i + 2
			end := -1
			for j < len(b) {
				if b[j] == 0x07 {
					end = j
					break
				}
				if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
					end = j
					break
				}
				j++
			}
			if end < 0 {
				goto hold
			}
			{
				payload := string(b[i+2 : end])
				term := b[end : end+1]
				if end < len(b)-1 && b[end] == 0x1b {
					term = b[end : end+2]
				}
				_ = payload
				out = append(out, b[i:end+len(term)]...)
				i = end + len(term)
			}
		case '[':
			j := i + 2
			for j < len(b) && !(b[j] >= 0x40 && b[j] <= 0x7e) {
				j++
			}
			if j >= len(b) {
				goto hold
			}
			out = append(out, b[i:j+1]...)
			i = j + 1
		case 'P', '_', '^', 'X':
			j := i + 2
			for j < len(b) && !(b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\') {
				j++
			}
			if j+1 >= len(b) {
				goto hold
			}
			out = append(out, b[i:j+2]...)
			i = j + 2
		default:
			if b[i+1] >= 0x20 && b[i+1] <= 0x2f {
				if i+2 >= len(b) {
					goto hold
				}
				out = append(out, b[i:i+3]...)
				i += 3
			} else {
				out = append(out, b[i:i+2]...)
				i += 2
			}
		}
	}
	i = len(b)
hold:
	t.feedPending = append(t.feedPending[:0], b[i:]...)
	return out
}

func (t *Terminal) showResetCursor() {}

func (t *Terminal) str(fn func(*byte, uintptr) int64) string {
	enter()
	return callString(fn)
}

// Title returns the title programs set (OSC 0, OSC 2).
func (t *Terminal) Title() string {
	if t == nil || t.h == 0 {
		return ""
	}
	return t.str(func(p *byte, n uintptr) int64 { return bvTitle(t.h, p, n) })
}

// Pwd returns the working directory the shell reported (OSC 7).
func (t *Terminal) Pwd() string {
	if t == nil || t.h == 0 {
		return ""
	}
	return t.str(func(p *byte, n uintptr) int64 { return bvPwd(t.h, p, n) })
}

// Mode reports whether a mode is set.
func (t *Terminal) Mode(m Mode) bool {
	if t == nil || t.h == 0 {
		return false
	}
	t.mu.Lock()
	if m == ModePasteEvents {
		v := t.pasteMode
		t.mu.Unlock()
		return v
	}
	if v, ok := t.extraModes[m]; ok {
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	enter()
	return bvMode(t.h, uint16(m)) != 0
}

// SetMode sets a mode.
func (t *Terminal) SetMode(m Mode, v bool) {
	if t == nil || t.h == 0 {
		return
	}
	t.mu.Lock()
	if m == ModePasteEvents {
		t.pasteMode = v
		t.mu.Unlock()
		return
	}
	if _, ok := t.extraModes[m]; ok {
		t.extraModes[m] = v
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	enter()
	bvSetMode(t.h, uint16(m), v)
}

// SetModeDefault sets a mode, and the value a reset restores.
func (t *Terminal) SetModeDefault(m Mode, v bool) {
	t.mu.Lock()
	t.defaults[m] = v
	t.mu.Unlock()
	t.SetMode(m, v)
}

// MouseTracking reports whether a program asked for mouse events.
func (t *Terminal) MouseTracking() bool {
	if t == nil || t.h == 0 {
		return false
	}
	enter()
	return bvMouseTracking(t.h) != 0
}

// MouseShape returns the pointer shape a program asked for (OSC 22).
func (t *Terminal) MouseShape() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.mouseShape
}

// TermColors are a terminal's colors.
func (t *Terminal) Colors(defaults bool) TermColors {
	var b [780]byte
	enter()
	var def uint32
	if defaults {
		def = 1
	}
	bvColors(t.h, def, &b[0], uintptr(len(b)))
	return termColorsFrom(&b)
}

func termColorsFrom(b *[780]byte) TermColors {
	var c TermColors
	c.Foreground = RGB{b[0], b[1], b[2]}
	c.HasForeground = b[3] != 0
	c.Background = RGB{b[4], b[5], b[6]}
	c.HasBackground = b[7] != 0
	c.Cursor = RGB{b[8], b[9], b[10]}
	c.HasCursor = b[11] != 0
	for i := 0; i < 256; i++ {
		o := 12 + i*3
		c.Palette[i] = RGB{b[o], b[o+1], b[o+2]}
	}
	return c
}

// AltScreen reports whether the alternate screen shows.
func (t *Terminal) AltScreen() bool {
	enter()
	return bvAltScreen(t.h) != 0
}

// Scrollbar returns where the viewport is in the scrollback.
func (t *Terminal) Scrollbar() Scrollbar {
	var b [24]byte
	enter()
	bvScrollbar(t.h, &b[0], uintptr(len(b)))
	return Scrollbar{Total: u64le(b[:], 0), Offset: u64le(b[:], 8), Len: u64le(b[:], 16)}
}

// AtBottom reports whether the viewport follows the active screen.
func (t *Terminal) AtBottom() bool {
	enter()
	return bvAtBottom(t.h) != 0
}

func (t *Terminal) scroll(tag uint32, arg int64) {
	enter()
	bvScroll(t.h, tag, arg)
}

// ScrollToTop, ScrollToBottom, ScrollBy and ScrollToRow move the viewport.
func (t *Terminal) ScrollToTop()    { t.scroll(0, 0) }
func (t *Terminal) ScrollToBottom() { t.scroll(1, 0) }
func (t *Terminal) ScrollBy(rows int) {
	t.scroll(2, int64(rows))
}
func (t *Terminal) ScrollToRow(row int) {
	t.scroll(3, int64(max(row, 0)))
}

// CellAt returns the cell at column x of row y of the viewport.
func (t *Terminal) CellAt(x, y int) (GridRef, bool) {
	cols, rows := t.Size()
	if x < 0 || y < 0 || x >= cols || y >= rows {
		return GridRef{}, false
	}
	enter()
	abs := bvViewportAbsRow(t.h, uint64(y))
	return GridRef{row: int(abs), col: x}, true
}

// SetResizePullBack sets whether growing the screen pulls rows back.
func (t *Terminal) SetResizePullBack(v bool) {}

// RowText returns the text of row y of the viewport, and the column of each rune.
func (t *Terminal) RowText(y int) (text []rune, cols []int) {
	c, rows := t.Size()
	if y < 0 || y >= rows {
		return nil, nil
	}
	raw := make([]byte, c*8)
	enter()
	n := int(bvRowCells(t.h, uint64(y), ptrOf(raw), uintptr(len(raw))))
	cells := make([]uint64, n)
	for i := 0; i < n; i++ {
		cells[i] = u64le(raw, i*8)
	}
	for x := 0; x < c; x++ {
		if x < len(cells) {
			rawv := cells[x]
			width := (rawv >> 26) & 3
			if width == 2 || width == 3 { // SpacerTail/SpacerHead
				continue
			}
			tag := (rawv >> 24) & 3
			switch tag {
			case 0:
				cp := rune(rawv & 0x1FFFFF)
				if cp == 0 {
					text, cols = append(text, ' '), append(cols, x)
				} else {
					text, cols = append(text, cp), append(cols, x)
				}
				continue
			case 1:
				var buf []byte
				enter()
				s := callString(func(p *byte, n uintptr) int64 { return bvGraphemeAt(t.h, uint64(y), uint64(x), p, n) })
				buf = []byte(s)
				rs := []rune(string(buf))
				if len(rs) == 0 {
					text, cols = append(text, ' '), append(cols, x)
				} else {
					for _, r := range rs {
						text, cols = append(text, r), append(cols, x)
					}
				}
				continue
			}
		}
		text, cols = append(text, ' '), append(cols, x)
	}
	return text, cols
}

// Row returns how row y of the viewport belongs to a shell's prompt, and
// whether it soft-wraps into the next.
func (t *Terminal) Row(y int) (prompt RowPrompt, wrap bool) {
	enter()
	return RowPrompt(bvRowPrompt(t.h, uint64(y))), bvRowWrapped(t.h, uint64(y)) != 0
}

// Hyperlink returns the URI of the hyperlink (OSC 8) of a cell, or "".
func (t *Terminal) Hyperlink(ref GridRef) string {
	enter()
	vp := bvViewportRowAbs(t.h, uint64(ref.row))
	if vp < 0 {
		return ""
	}
	return callString(func(p *byte, n uintptr) int64 {
		return bvHyperlinkAt(t.h, uint64(vp), uint64(ref.col), p, n)
	})
}

// SetSelection selects s, or nothing when s is nil.
func (t *Terminal) SetSelection(s *Selection) {
	enter()
	if s == nil {
		bvClearSelection(t.h)
		return
	}
	bvSetSelection(t.h, uint64(s.start.row), uint64(s.start.col), uint64(s.end.row), uint64(s.end.col), s.rectangle)
}

// ExtendSelection moves the selection's logical end to ref.
func (t *Terminal) ExtendSelection(ref GridRef) bool {
	var b [40]byte
	enter()
	bvSelectionInfo(t.h, &b[0], 40)
	if b[0] == 0 {
		return false
	}
	ar, ac := u64le(b[:], 8), u64le(b[:], 16)
	bvSetSelection(t.h, ar, ac, uint64(ref.row), uint64(ref.col), false)
	return true
}

// SelectAll returns a selection of everything, scrollback included.
func (t *Terminal) SelectAll() (Selection, bool) {
	cols, _ := t.Size()
	enter()
	total := bvTotalRows(t.h)
	if total == 0 || cols == 0 {
		return Selection{}, false
	}
	return Selection{
		start: GridRef{row: 0, col: 0},
		end:   GridRef{row: int(total - 1), col: cols - 1},
	}, true
}

// SelectionText returns the text of the selection.
func (t *Terminal) SelectionText() (string, bool) {
	var b [40]byte
	enter()
	bvSelectionInfo(t.h, &b[0], 40)
	if b[0] == 0 {
		return "", false
	}
	s := callString(func(p *byte, n uintptr) int64 { return bvSelectedText(t.h, p, n) })
	s = strings.TrimRight(s, "\n\r")
	return s, true
}

// Text returns the text of the screen and its scrollback.
func (t *Terminal) Text() string {
	enter()
	s := callString(func(p *byte, n uintptr) int64 { return bvText(t.h, p, n) })
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t\r")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func (t *Terminal) clearPrompt() {
	enter()
	top := bvPromptRow(t.h)
	if top < 0 {
		return
	}
	var cb [8]byte
	bvCursor(t.h, &cb[0], uintptr(len(cb)))
	curRow := int(u16le(cb[:], 2))
	if curRow < 0 {
		return
	}
	var sb strings.Builder
	sb.WriteString("\x1b7")
	for r := int(top); r <= curRow; r++ {
		fmt.Fprintf(&sb, "\x1b[%d;1H\x1b[2K", r+1)
	}
	sb.WriteString("\x1b8")
	seq := []byte(sb.String())
	bvFeed(t.h, ptrOf(seq), uintptr(len(seq)))
}

// VT returns the terminal's state as escape sequences.
func (t *Terminal) VT() []byte {
	buf := make([]byte, 4096)
	for {
		enter()
		n := bvVT(t.h, ptrOf(buf), uintptr(len(buf)))
		if n >= 0 {
			buf = buf[:n]
			break
		}
		buf = make([]byte, int(-n))
	}
	var out []byte
	if t.AltScreen() {
		out = append(out, "[?1049h"...)
	}
	out = append(out, buf...)
	// Blood's format_vt does not emit most DEC modes; restore the ones we track.
	modes := []Mode{1, 5, 1004, 1007, 2004, 2026, 2031, 9, 1000, 1002, 1003, 1005, 1006, 1015, 1016, 5522}
	for _, m := range modes {
		if t.Mode(m) {
			out = append(out, fmt.Sprintf("[?%dh", m)...)
		} else if m == 1007 {
			out = append(out, "[?1007l"...)
		}
	}
	return out
}

// Compress compresses some of the scrollback.
func (t *Terminal) Compress() bool { return false }

// Activity returns a token that changes when the scrollback may compress.
func (t *Terminal) Activity() uint64 { return 0 }

// ScrollbackRows returns how many rows the scrollback holds.
func (t *Terminal) ScrollbackRows() int {
	enter()
	return int(bvScrollbackRows(t.h))
}

// KittyKeyboardFlags returns the flags of the kitty keyboard protocol.
func (t *Terminal) KittyKeyboardFlags() int {
	enter()
	return int(bvKittyFlags(t.h))
}

// ModifyOtherKeys reports whether xterm's modifyOtherKeys mode 2 is on.
func (t *Terminal) ModifyOtherKeys() bool {
	enter()
	return bvModifyOther(t.h) != 0
}

// PasteEvent tells the program what the clipboard offers a paste.
func (t *Terminal) PasteEvent(mimes []string) bool {
	if t == nil || t.h == 0 || !t.Mode(ModePasteEvents) || t.effects.ClipboardRead == nil {
		return false
	}
	pw := t.newPastePassword()
	t.mu.Lock()
	t.pastePW = pw
	t.mu.Unlock()
	listing := strings.Join(mimes, " ") + "\n"
	b64 := base64.StdEncoding.EncodeToString
	out := []byte("\x1b]5522;type=read:status=OK:pw=" + pw + "\x1b\\")
	out = append(out, "\x1b]5522;type=read:status=DATA:mime=Lg==:pw="+pw+";"...)
	out = append(out, b64([]byte(listing))...)
	out = append(out, "\x1b\\\x1b]5522;type=read:status=DONE:pw="+pw+"\x1b\\"...)
	t.writePTY(out)
	return true
}

// AnswerClipboard answers a deferred clipboard read.
func (t *Terminal) AnswerClipboard(d *DeferredClipboardRead, allowed bool, contents map[string][]byte, available []string) {
	if d == nil || t.effects.WritePTY == nil {
		return
	}
	if !allowed {
		t.effects.WritePTY(d.refusal)
		return
	}
	if d.kitty {
		t.effects.WritePTY(d.kittyAnswer(contents, available))
		return
	}
	out := make([]byte, 0, len(d.prefix)+len(d.terminator)+16)
	out = append(out, d.prefix...)
	out = appendBase64(out, contents["text/plain"])
	out = append(out, d.terminator...)
	t.effects.WritePTY(out)
}

// ViewportPoint returns the column and row of the viewport of a cell.
func (t *Terminal) ViewportPoint(ref *GridRef) (x, y int, shown bool) {
	enter()
	vp := bvViewportRowAbs(t.h, uint64(ref.row))
	if vp < 0 {
		return 0, 0, false
	}
	return ref.col, int(vp), true
}

// ScreenRow returns the row of a cell among those of the screen and its scrollback.
func (t *Terminal) ScreenRow(ref *GridRef) (int, bool) {
	return ref.row, true
}
