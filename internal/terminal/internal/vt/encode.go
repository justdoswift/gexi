package vt

import (
	"runtime"
	"unicode/utf8"
)

// NewKeyEncoder makes a key encoder.
func NewKeyEncoder() (*KeyEncoder, error) { return &KeyEncoder{}, nil }

// Free frees the encoder.
func (e *KeyEncoder) Free() { *e = KeyEncoder{} }

// Sync takes the terminal's modes, and whether Option is Alt on macOS.
func (e *KeyEncoder) Sync(t *Terminal, optionAsAlt bool) {
	e.term = t
	e.optionAsAlt = optionAsAlt
}

func keyToBlood(k Key, unshifted rune, text string) (kind, cp uint32) {
	switch k {
	case KeyEnter:
		return 1, 0
	case KeyTab:
		return 2, 0
	case KeyBackspace:
		return 3, 0
	case KeyEscape:
		return 4, 0
	case KeyInsert:
		return 5, 0
	case KeyDelete:
		return 6, 0
	case KeyArrowLeft:
		return 7, 0
	case KeyArrowRight:
		return 8, 0
	case KeyArrowUp:
		return 9, 0
	case KeyArrowDown:
		return 10, 0
	case KeyHome:
		return 11, 0
	case KeyEnd:
		return 12, 0
	case KeyPageUp:
		return 13, 0
	case KeyPageDown:
		return 14, 0
	case KeySpace:
		return 0, 32
	}
	if k >= KeyF1 && k <= KeyF1+11 {
		return 15, uint32(k-KeyF1) + 1
	}
	cp = uint32(unshifted)
	if cp == 0 {
		switch {
		case k >= KeyA && k <= KeyZ:
			cp = uint32('a' + int(k-KeyA))
		case k >= KeyDigit0 && k <= KeyDigit9:
			cp = uint32('0' + int(k-KeyDigit0))
		default:
			switch k {
			case KeyBackquote:
				cp = 0x60
			case KeyBackslash:
				cp = 92
			case KeyBracketLeft:
				cp = 91
			case KeyBracketRight:
				cp = 93
			case KeyComma:
				cp = 44
			case KeyEqual:
				cp = 61
			case KeyMinus:
				cp = 45
			case KeyPeriod:
				cp = 46
			case KeyQuote:
				cp = 39
			case KeySemicolon:
				cp = 59
			case KeySlash:
				cp = 47
			}
		}
	}
	if cp == 0 && text != "" {
		r, _ := utf8.DecodeRuneInString(text)
		cp = uint32(r)
	}
	return 0, cp
}

// Encode returns the bytes the program reads for k.
func (e *KeyEncoder) Encode(k KeyEvent) []byte {
	if e.term == nil || e.term.h == 0 {
		return nil
	}
	kind, cp := keyToBlood(k.Key, k.Unshifted, k.Text)
	text := []byte(k.Text)
	var oaa uint32
	if e.optionAsAlt || (k.Mods&ModAlt != 0 && k.Text == "") {
		oaa = 3
	}
	_ = runtime.GOOS
	buf := make([]byte, 128)
	for {
		enter()
		n := bvEncodeKey(e.term.h, kind, cp, uint32(k.Mods), uint32(k.Action), ptrOf(text), uintptr(len(text)), uint32(k.Unshifted), oaa, ptrOf(buf), uintptr(len(buf)))
		if n >= 0 {
			if n == 0 {
				return nil
			}
			return buf[:n]
		}
		buf = make([]byte, int(-n))
	}
}

// NewMouseEncoder makes a mouse encoder.
func NewMouseEncoder() (*MouseEncoder, error) { return &MouseEncoder{}, nil }

// Free frees the encoder.
func (m *MouseEncoder) Free() { *m = MouseEncoder{} }

// Sync takes the terminal's mouse modes, the geometry of the screen in pixels,
// and whether a button is held.
func (m *MouseEncoder) Sync(t *Terminal, width, height, cellWidth, cellHeight, padLeft, padTop int, pressed bool) {
	m.term = t
	m.width, m.height = width, height
	m.cellW, m.cellH = max(cellWidth, 1), max(cellHeight, 1)
	m.padL, m.padT = padLeft, padTop
	m.pressed = pressed
}

// Encode returns the bytes the program reads for a pointer event at x, y pixels.
func (m *MouseEncoder) Encode(action MouseAction, button int, mods Mods, x, y float32) []byte {
	if m.term == nil || m.term.h == 0 {
		return nil
	}
	col := int((float64(x) - float64(m.padL)) / float64(m.cellW))
	row := int((float64(y) - float64(m.padT)) / float64(m.cellH))
	if col < 0 {
		col = 0
	}
	if row < 0 {
		row = 0
	}
	px := uint32(max(int(x)-m.padL, 0))
	py := uint32(max(int(y)-m.padT, 0))
	buf := make([]byte, 64)
	for {
		enter()
		n := bvEncodeMouse(m.term.h, uint32(action), int32(button), uint32(mods), uint64(col), uint64(row), px, py, ptrOf(buf), uintptr(len(buf)))
		if n >= 0 {
			if n == 0 {
				return nil
			}
			return buf[:n]
		}
		buf = make([]byte, int(-n))
	}
}

// EncodeFocus returns the report of the terminal gaining or losing focus.
func EncodeFocus(gained bool) []byte {
	if !Loaded() {
		return nil
	}
	buf := make([]byte, 8)
	enter()
	n := bvEncodeFocus(gained, ptrOf(buf), uintptr(len(buf)))
	if n < 0 {
		buf = make([]byte, int(-n))
		enter()
		n = bvEncodeFocus(gained, ptrOf(buf), uintptr(len(buf)))
	}
	if n <= 0 {
		return nil
	}
	return buf[:n]
}

// EncodePaste returns text as the program reads a paste.
func EncodePaste(text string, bracketed bool) []byte {
	if text == "" || !Loaded() {
		return nil
	}
	in := []byte(text)
	buf := make([]byte, len(in)+32)
	enter()
	n := bvEncodePaste(ptrOf(in), uintptr(len(in)), bracketed, ptrOf(buf), uintptr(len(buf)))
	if n < 0 {
		buf = make([]byte, int(-n))
		enter()
		n = bvEncodePaste(ptrOf(in), uintptr(len(in)), bracketed, ptrOf(buf), uintptr(len(buf)))
	}
	if n <= 0 {
		return nil
	}
	return buf[:n]
}

// PasteIsSafe reports whether pasting text cannot run a command by itself.
func PasteIsSafe(text string) bool {
	if text == "" {
		return true
	}
	if !Loaded() {
		return true
	}
	in := []byte(text)
	enter()
	return bvPasteSafe(ptrOf(in), uintptr(len(in))) != 0
}
