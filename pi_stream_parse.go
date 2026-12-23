package main

import (
	"bytes"
	"encoding/json"
)

// decodePiRecord decodes one JSONL record from Pi. Streaming message_update
// events carry a full accumulated message and assistantMessageEvent.partial on
// every delta; Sweet App only reads the event fields, so the fast path skips
// those large snapshots instead of copying and decoding them.
func decodePiRecord(line []byte) (piRecord, bool) {
	if rec, ok := decodePiMessageUpdate(line); ok {
		return rec, true
	}
	var rec piRecord
	if err := json.Unmarshal(line, &rec); err != nil {
		return piRecord{}, false
	}
	if rec.Type == "message_update" {
		rec.Message = nil
	}
	return rec, true
}

var (
	piKeyType                  = []byte(`"type"`)
	piKeyAssistantMessageEvent = []byte(`"assistantMessageEvent"`)
	piKeyUsage                 = []byte(`"usage"`)
	piKeyContentIndex          = []byte(`"contentIndex"`)
	piKeyDelta                 = []byte(`"delta"`)
	piKeyContent               = []byte(`"content"`)
	piKeyToolName              = []byte(`"toolName"`)
	piKeyReason                = []byte(`"reason"`)
)

func decodePiMessageUpdate(line []byte) (piRecord, bool) {
	typ, found, ok := topLevelJSONString(line, piKeyType)
	if !ok || !found || typ != "message_update" {
		return piRecord{}, false
	}
	rec := piRecord{Type: typ}
	bad := false
	ok = scanJSONObject(line, func(key, val []byte) {
		switch {
		case jsonKeyIs(key, piKeyAssistantMessageEvent):
			ev, evOK := decodePiAssistantEvent(val)
			if !evOK {
				bad = true
				return
			}
			rec.AssistantMessageEvent = ev
		case jsonKeyIs(key, piKeyUsage):
			if bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
				rec.Usage = nil
				return
			}
			var u piUsage
			if json.Unmarshal(val, &u) != nil {
				bad = true
				return
			}
			rec.Usage = &u
		}
	})
	if !ok || bad {
		return piRecord{}, false
	}
	return rec, true
}

func decodePiAssistantEvent(raw []byte) (*piAssistantEvent, bool) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	ev := &piAssistantEvent{}
	bad := false
	ok := scanJSONObject(trimmed, func(key, val []byte) {
		var err error
		switch {
		case jsonKeyIs(key, piKeyType):
			err = json.Unmarshal(val, &ev.Type)
		case jsonKeyIs(key, piKeyContentIndex):
			err = json.Unmarshal(val, &ev.ContentIndex)
		case jsonKeyIs(key, piKeyDelta):
			err = json.Unmarshal(val, &ev.Delta)
		case jsonKeyIs(key, piKeyContent):
			err = json.Unmarshal(val, &ev.Content)
		case jsonKeyIs(key, piKeyToolName):
			err = json.Unmarshal(val, &ev.ToolName)
		case jsonKeyIs(key, piKeyReason):
			err = json.Unmarshal(val, &ev.Reason)
		}
		if err != nil {
			bad = true
		}
	})
	if !ok || bad {
		return nil, false
	}
	return ev, true
}

func topLevelJSONString(raw []byte, wantKey []byte) (string, bool, bool) {
	var (
		value string
		found bool
		bad   bool
	)
	if !scanJSONObject(raw, func(key, val []byte) {
		if !jsonKeyIs(key, wantKey) {
			return
		}
		found = true
		if err := json.Unmarshal(val, &value); err != nil {
			bad = true
		}
	}) || bad {
		return "", false, false
	}
	return value, found, true
}

// scanJSONObject visits the direct key/value byte slices of a JSON object.
// Values are skipped without allocating or decoding them.
func scanJSONObject(raw []byte, visit func(key, val []byte)) bool {
	i := skipJSONSpace(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return false
	}
	i = skipJSONSpace(raw, i+1)
	if i < len(raw) && raw[i] == '}' {
		return skipJSONSpace(raw, i+1) == len(raw)
	}
	for {
		i = skipJSONSpace(raw, i)
		if i >= len(raw) || raw[i] != '"' {
			return false
		}
		keyEnd, ok := skipJSONString(raw, i)
		if !ok {
			return false
		}
		key := raw[i:keyEnd]
		i = skipJSONSpace(raw, keyEnd)
		if i >= len(raw) || raw[i] != ':' {
			return false
		}
		i = skipJSONSpace(raw, i+1)
		valEnd, ok := skipJSONValue(raw, i)
		if !ok {
			return false
		}
		if visit != nil {
			visit(key, raw[i:valEnd])
		}
		i = skipJSONSpace(raw, valEnd)
		if i >= len(raw) {
			return false
		}
		if raw[i] == '}' {
			return skipJSONSpace(raw, i+1) == len(raw)
		}
		if raw[i] != ',' {
			return false
		}
		i++
	}
}

func jsonKeyIs(raw, quotedASCII []byte) bool {
	if bytes.Equal(raw, quotedASCII) {
		return true
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	return s == string(quotedASCII[1:len(quotedASCII)-1])
}

func skipJSONSpace(raw []byte, i int) int {
	for i < len(raw) {
		switch raw[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONString(raw []byte, start int) (int, bool) {
	i := start + 1
	for i < len(raw) {
		q := bytes.IndexByte(raw[i:], '"')
		if q < 0 {
			return 0, false
		}
		q += i
		if b := bytes.IndexByte(raw[i:q], '\\'); b >= 0 {
			i += b + 2
			if i > len(raw) {
				return 0, false
			}
			continue
		}
		return q + 1, true
	}
	return 0, false
}

func skipJSONValue(raw []byte, i int) (int, bool) {
	i = skipJSONSpace(raw, i)
	if i >= len(raw) {
		return 0, false
	}
	switch raw[i] {
	case '"':
		return skipJSONString(raw, i)
	case '{', '[':
		return skipJSONContainer(raw, i)
	}
	start := i
	for i < len(raw) {
		switch raw[i] {
		case ',', '}', ']', ' ', '\t', '\r', '\n':
			if i == start {
				return 0, false
			}
			return i, true
		}
		i++
	}
	return i, i > start
}

func skipJSONContainer(raw []byte, start int) (int, bool) {
	open := raw[start]
	closing := byte('}')
	if open == '[' {
		closing = ']'
	}
	depth := 0
	for i := start; i < len(raw); {
		c := raw[i]
		if c == '"' {
			next, ok := skipJSONString(raw, i)
			if !ok {
				return 0, false
			}
			i = next
			continue
		}
		if c == open {
			depth++
		} else if c == closing {
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
		i++
	}
	return 0, false
}
