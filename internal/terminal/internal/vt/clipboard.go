package vt

import (
	"bytes"
	"encoding/base64"
)

func appendBase64(dst, src []byte) []byte {
	return base64.StdEncoding.AppendEncode(dst, src)
}

// DeferredClipboardRead is a read the embedder answers after its effect
// returned (ClipboardDeferred).
type DeferredClipboardRead struct {
	kitty                      bool
	prefix, terminator, refusal []byte
	mimes                      []string
	list, primary              bool
	id                         string
}

const readChunkSize = 4096

func (d *DeferredClipboardRead) kittyAnswer(contents map[string][]byte, available []string) []byte {
	out := make([]byte, 0, 64)
	packet := func(out []byte, status string, loc bool) []byte {
		out = append(out, "\x1b]5522;type=read:status="...)
		out = append(out, status...)
		if loc && d.primary {
			out = append(out, ":loc=primary"...)
		}
		if d.id != "" {
			out = append(out, ":id="...)
			out = append(out, d.id...)
		}
		return out
	}
	out = packet(out, "OK", true)
	out = append(out, d.terminator...)
	if d.list {
		out = packet(out, "DATA", false)
		out = append(out, ":mime="...)
		out = base64.StdEncoding.AppendEncode(out, []byte("."))
		if len(available) > 0 {
			var raw []byte
			for i, mime := range available {
				sep := 0
				if i > 0 {
					sep = 1
				}
				if len(raw)+sep+len(mime)+1 > readChunkSize {
					break
				}
				if i > 0 {
					raw = append(raw, ' ')
				}
				raw = append(raw, mime...)
			}
			raw = append(raw, '\n')
			out = append(out, ';')
			out = base64.StdEncoding.AppendEncode(out, raw)
		}
		out = append(out, d.terminator...)
	}
	for _, mime := range d.mimes {
		data := contents[mime]
		for i := 0; i < len(data); i += readChunkSize {
			n := min(len(data)-i, readChunkSize)
			out = packet(out, "DATA", false)
			out = append(out, ":mime="...)
			out = base64.StdEncoding.AppendEncode(out, []byte(mime))
			out = append(out, ';')
			out = base64.StdEncoding.AppendEncode(out, data[i:i+n])
			out = append(out, d.terminator...)
		}
	}
	out = packet(out, "DONE", false)
	out = append(out, d.terminator...)
	return out
}

func (d *DeferredClipboardRead) setRefusal(p []byte) bool {
	switch {
	case bytes.HasPrefix(p, []byte("\x1b]52;")):
		first := bytes.IndexByte(p, ';')
		if first < 0 {
			return false
		}
		second := bytes.IndexByte(p[first+1:], ';')
		if second < 0 {
			return false
		}
		second += first + 1
		d.kitty = false
		d.prefix = append([]byte(nil), p[:second+1]...)
		d.terminator = append([]byte(nil), p[second+1:]...)
		d.refusal = append([]byte(nil), p...)
		return true
	case bytes.HasPrefix(p, []byte("\x1b]5522;type=read:status=")):
		d.kitty = true
		d.refusal = append([]byte(nil), p...)
		switch {
		case bytes.HasSuffix(p, []byte("\x1b\\")):
			d.terminator = append([]byte(nil), p[len(p)-2:]...)
		case len(p) > 0 && p[len(p)-1] == '\x07':
			d.terminator = append([]byte(nil), p[len(p)-1:]...)
		default:
			d.terminator = append([]byte(nil), "\x1b\\"...)
		}
		d.id = ""
		if i := bytes.Index(p, []byte(":id=")); i >= 0 {
			rest := p[i+len(":id="):]
			if j := bytes.IndexAny(rest, ":\x1b\x07"); j >= 0 {
				rest = rest[:j]
			}
			d.id = string(rest)
		}
		if bytes.Contains(p, []byte(":loc=primary")) {
			d.primary = true
		}
		return true
	}
	return false
}
