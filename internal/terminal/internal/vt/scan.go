package vt

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
)

var mouseShapeNames = map[string]int{
	"default": 0, "context-menu": 1, "help": 2, "pointer": 3, "progress": 4,
	"wait": 5, "cell": 6, "crosshair": 7, "text": 8, "vertical-text": 9,
	"alias": 10, "copy": 11, "move": 12, "no-drop": 13, "not-allowed": 14,
	"grab": 15, "grabbing": 16, "all-scroll": 17, "col-resize": 18,
	"row-resize": 19, "n-resize": 20, "e-resize": 21, "s-resize": 22,
	"w-resize": 23, "ne-resize": 24, "nw-resize": 25, "se-resize": 26,
	"sw-resize": 27, "ew-resize": 28, "ns-resize": 29, "nesw-resize": 30,
	"nwse-resize": 31, "zoom-in": 32, "zoom-out": 33,
}

// scanState holds partial escape-sequence bytes across Write calls.
type scanState struct {
	buf []byte
}

func (t *Terminal) scanInput(p []byte) {
	if len(p) == 0 {
		return
	}
	t.scan.buf = append(t.scan.buf, p...)
	b := t.scan.buf
	i := 0
	for i < len(b) {
		if b[i] != 0x1b {
			i++
			continue
		}
		if i+1 >= len(b) {
			break
		}
		switch b[i+1] {
		case ']':
			j := i + 2
			end := -1
			term := ""
			for j < len(b) {
				if b[j] == 0x07 {
					end = j
					term = "\x07"
					break
				}
				if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
					end = j
					term = "\x1b\\"
					break
				}
				j++
			}
			if end < 0 {
				goto keep
			}
			t.handleOSC(string(b[i+2:end]), term)
			i = end + len(term)
		case '[':
			j := i + 2
			for j < len(b) && !(b[j] >= 0x40 && b[j] <= 0x7e) {
				j++
			}
			if j >= len(b) {
				goto keep
			}
			t.handleCSI(string(b[i+2:j]), b[j])
			i = j + 1
		case 'c':
			t.resetCursor()
			i += 2
		case 'P', '_', '^', 'X':
			j := i + 2
			end := -1
			termLen := 0
			for j < len(b) {
				if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
					end = j
					termLen = 2
					break
				}
				j++
			}
			if end < 0 {
				goto keep
			}
			i = end + termLen
		default:
			if i+2 < len(b) && ((b[i+1] >= '(' && b[i+1] <= '/') || b[i+1] == '%' || b[i+1] == '#') {
				i += 3
			} else {
				i += 2
			}
		}
	}
	i = len(b)
keep:
	if i >= len(b) {
		t.scan.buf = t.scan.buf[:0]
	} else {
		t.scan.buf = append(t.scan.buf[:0], b[i:]...)
	}
}

func (t *Terminal) handleOSC(payload, term string) {
	code := payload
	rest := ""
	if k := strings.IndexByte(payload, ';'); k >= 0 {
		code, rest = payload[:k], payload[k+1:]
	}
	switch code {
	case "22":
		shape := 8
		if rest != "" {
			if v, ok := mouseShapeNames[rest]; ok {
				shape = v
			}
		}
		t.mu.Lock()
		t.mouseShape = shape
		t.mu.Unlock()
	case "52":
		t.handleClipboard52(rest, term)
	case "5522":
		t.handleClipboard5522(rest, term)
	case "133":
		t.handleOSC133(rest)
	}
}

func (t *Terminal) handleOSC133(rest string) {
	if rest == "" {
		return
	}
	kind := rest[0]
	t.mu.Lock()
	defer t.mu.Unlock()
	switch kind {
	case 'A', 'B', 'I', 'N', 'P':
		t.inPrompt = true
		t.promptCleared = false
		if kind == 'A' && strings.Contains(rest, "redraw=1") {
			t.redrawActive = true
		}
	case 'C', 'D':
		t.inPrompt = false
	}
}

func (t *Terminal) writePTY(p []byte) {
	if len(p) > 0 && t.effects.WritePTY != nil {
		t.effects.WritePTY(p)
	}
}

func (t *Terminal) handleCSI(params string, final byte) {
	if final == 'q' {
		ps := 0
		ok := true
		trimmed := 0
		for trimmed < len(params) && params[trimmed] >= '0' && params[trimmed] <= '9' {
			trimmed++
		}
		for k := trimmed; k < len(params); k++ {
			if params[k] != ' ' {
				ok = false
			}
		}
		if trimmed == 0 && len(params) > 0 && params[0] != ' ' {
			ok = false
		}
		if ok {
			for k := 0; k < trimmed; k++ {
				ps = ps*10 + int(params[k]-'0')
			}
			t.setCursorDECSCUSR(ps)
			return
		}
	}
	if final == 't' && params == "16" {
		t.mu.Lock()
		cw, ch := t.cellW, t.cellH
		t.mu.Unlock()
		if cw > 0 && ch > 0 && t.effects.WritePTY != nil {
			t.effects.WritePTY([]byte(fmt.Sprintf("\x1b[6;%d;%dt", ch, cw)))
		}
		return
	}
	if (final == 'h' || final == 'l') && strings.HasPrefix(params, "?") {
		on := final == 'h'
		for _, f := range strings.Split(params[1:], ";") {
			n := 0
			ok := len(f) > 0
			for i := 0; i < len(f); i++ {
				if f[i] < '0' || f[i] > '9' {
					ok = false
					break
				}
				n = n*10 + int(f[i]-'0')
			}
			if !ok {
				continue
			}
			m := Mode(n)
			switch n {
			case 5522:
				t.mu.Lock()
				t.pasteMode = on
				t.mu.Unlock()
			case 66, 67, 1035, 1036, 1039:
				t.mu.Lock()
				t.extraModes[m] = on
				t.mu.Unlock()
			}
		}
	}
}

func (t *Terminal) handleClipboard52(rest, term string) {
	sel := "c"
	data := ""
	if k := strings.IndexByte(rest, ';'); k >= 0 {
		sel, data = rest[:k], rest[k+1:]
	} else {
		sel = rest
	}
	primary := sel == "p"
	prefix := "\x1b]52;" + sel + ";"
	if data == "?" {
		req := ClipboardRead{Mimes: []string{"text/plain"}, Primary: primary}
		if t.effects.ClipboardRead == nil {
			t.writePTY([]byte(prefix + term))
			return
		}
		reply, answer := t.effects.ClipboardRead(req)
		switch answer {
		case ClipboardAnswered:
			out := append([]byte(nil), prefix...)
			out = appendBase64(out, reply.Contents["text/plain"])
			out = append(out, term...)
			t.writePTY(out)
		case ClipboardDeferred:
			if d := reply.Deferred; d != nil {
				d.kitty = false
				d.prefix = []byte(prefix)
				d.terminator = []byte(term)
				d.refusal = append(append([]byte(nil), prefix...), term...)
				d.mimes = append([]string(nil), req.Mimes...)
				d.list = req.List
				d.primary = req.Primary
			} else {
				t.writePTY([]byte(prefix + term))
			}
		default: // ClipboardRefused
			t.writePTY([]byte(prefix + term))
		}
		return
	}
	if data == "" {
		if t.effects.Clipboard != nil {
			t.effects.Clipboard("", primary)
		}
		return
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return
	}
	if t.effects.Clipboard != nil {
		t.effects.Clipboard(string(raw), primary)
	}
}

func kittyRefusal(id string, primary bool, term string) []byte {
	out := []byte("\x1b]5522;type=read:status=EPERM")
	if primary {
		out = append(out, ":loc=primary"...)
	}
	if id != "" {
		out = append(out, ":id="...)
		out = append(out, id...)
	}
	out = append(out, term...)
	return out
}

func (t *Terminal) handleClipboard5522(rest, term string) {
	meta := rest
	data := ""
	if k := strings.IndexByte(rest, ';'); k >= 0 {
		meta, data = rest[:k], rest[k+1:]
	}
	typ := ""
	id := ""
	primary := false
	pw := ""
	hasPW := false
	for _, kv := range strings.Split(meta, ":") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "type":
			typ = v
		case "id":
			id = v
		case "loc":
			primary = v == "primary"
		case "pw":
			pw = v
			hasPW = true
		}
	}
	if typ != "read" {
		return
	}
	var mimes []string
	list := false
	if data != "" {
		raw, err := base64.StdEncoding.DecodeString(data)
		if err == nil {
			for _, tok := range strings.Fields(string(raw)) {
				if tok == "." {
					list = true
				} else {
					mimes = append(mimes, tok)
				}
			}
		}
	}
	granted := false
	if hasPW && pw != "" {
		t.mu.Lock()
		if t.pastePW != "" && t.pastePW == pw {
			granted = true
			t.pastePW = ""
		}
		t.mu.Unlock()
	}
	req := ClipboardRead{Mimes: mimes, List: list, Primary: primary, Granted: granted, CanRemember: hasPW}
	if t.effects.ClipboardRead == nil {
		if !hasPW {
			t.writePTY(kittyRefusal(id, primary, term))
		}
		return
	}
	reply, answer := t.effects.ClipboardRead(req)
	switch answer {
	case ClipboardAnswered:
		if req.List || len(reply.Contents) > 0 {
			d := &DeferredClipboardRead{kitty: true, terminator: []byte(term), mimes: req.Mimes, list: req.List, primary: req.Primary, id: id}
			t.writePTY(d.kittyAnswer(reply.Contents, reply.Available))
		} else {
			t.writePTY(kittyRefusal(id, primary, term))
		}
	case ClipboardDeferred:
		if d := reply.Deferred; d != nil {
			d.kitty = true
			d.terminator = []byte(term)
			d.refusal = kittyRefusal(id, primary, term)
			d.mimes = append([]string(nil), req.Mimes...)
			d.list = req.List
			d.primary = req.Primary
			d.id = id
		} else {
			t.writePTY(kittyRefusal(id, primary, term))
		}
	default: // ClipboardRefused: silent for Kitty protocol
	}
}

func (t *Terminal) newPastePassword() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return base64.StdEncoding.EncodeToString(b[:])
}
