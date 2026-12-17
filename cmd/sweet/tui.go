package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/justdoswift/gexi/sweet"
)

// The terminal front end follows Amp's shape: the conversation above, and a
// bordered input box pinned to the bottom. The box's top edge carries the
// token count and the model, its bottom edge the run state and the checkout;
// the transcript keeps tool calls to one line each and typesets answers as
// markdown.

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemThinking
	itemToolGroup
	itemNote
)

// toolCall is one tool execution inside a group of consecutive calls.
type toolCall struct {
	name    string
	args    string
	toolID  string
	running bool
	err     bool
}

type item struct {
	kind itemKind
	text string // user prompt, assistant markdown, or note

	tools []toolCall // itemToolGroup

	lines    []sweet.Line // assistant markdown, cached for width
	cacheW   int
	cacheFor string
}

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyBackspace
	keyDelete
	keyLeft
	keyRight
	keyUp
	keyDown
	keyHome
	keyEnd
	keyPgUp
	keyPgDn
	keyCtrlC
	keyCtrlD
	keyCtrlU
	keyCtrlL
	keyCtrlO
	keyCtrlP
	keyEsc
	keyTab
	keyMouse
)

type keyEvent struct {
	kind keyKind
	r    rune

	// mouse events: 1-based cell and SGR button number
	x, y    int
	button  int
	release bool
}

type cmdResult struct {
	kind string
	resp sweet.Record
	err  error
}

// modelInfo is one model Pi can switch to.
type modelInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     bool   `json:"reasoning"`
}

// effortHit is one effort level's cells on the picker's effort row.
type effortHit struct {
	X1, X2, Idx int
}

// modelPicker is the model chooser drawn above the input box.
type modelPicker struct {
	open    bool
	models  []modelInfo
	filter  string
	cursor  int
	scroll  int
	levels  []string
	levelIx int

	// hit regions, relative to the panel's first line
	hitModels   map[int]int
	hitEffort   int
	hitEffortAt []effortHit
}

type tui struct {
	client *sweet.Client

	width, height int
	items         []item
	streamIdx     int // index of the assistant item being streamed, -1 if none
	thinkIdx      int // index of the thinking item being streamed, -1 if none

	input   []rune
	cursor  int
	history []string
	histIdx int

	busy           bool
	statusOverride string

	model         string
	modelID       string
	modelProvider string
	thinking      string
	tokens        int
	cwd           string
	branch        string
	scroll        int

	expandTools bool
	toolRows    map[int]bool // screen rows that hold a tool group's summary
	modelHit    struct{ row, x1, x2 int }
	picker      modelPicker

	pickerModelRows  map[int]int
	pickerEffortRow  int
	pickerEffortHits []effortHit
	pickerTop        int
	pickerBottom     int

	responses chan cmdResult
	quit      bool
}

func runTUI(client *sweet.Client) int {
	fd := int(os.Stdin.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return runPlainREPL(client)
	}
	defer term.Restore(fd, oldState)

	t := &tui{client: client, model: "pi", streamIdx: -1, thinkIdx: -1, responses: make(chan cmdResult, 8)}
	t.cwd, t.branch = cwdAndBranch()
	t.loadState()

	keys := make(chan keyEvent, 64)
	go readKeys(os.Stdin, keys)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)

	// SGR mouse reporting: clicks toggle the pinned tool group and the wheel
	// scrolls the transcript.
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[?1000h\x1b[?1006h")
	defer fmt.Print("\x1b[0m\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l")
	t.size()
	t.draw()

	for !t.quit {
		select {
		case k, ok := <-keys:
			if !ok {
				t.quit = true
				break
			}
			t.onKey(k)
		case ev := <-client.Events():
			t.onEvent(ev)
		case r := <-t.responses:
			t.onResponse(r)
		case <-winch:
			t.size()
		case <-interrupt:
			if t.busy {
				t.abort()
			} else {
				t.quit = true
			}
		case <-client.Done():
			t.quit = true
		}
		if !t.quit {
			t.draw()
		}
	}
	return 0
}

func cwdAndBranch() (string, string) {
	dir, err := os.Getwd()
	if err != nil {
		return "", ""
	}
	shown := dir
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if dir == home {
			shown = "~"
		} else if strings.HasPrefix(dir, home+"/") {
			shown = "~" + strings.TrimPrefix(dir, home)
		}
	}
	branch := ""
	if out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	} else if out, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
		if branch == "HEAD" {
			branch = ""
		}
	}
	return shown, branch
}

// loadState asks Pi which model the session uses and how many tokens its
// last answer took, so a restored conversation opens with its box filled in.
func (t *tui) loadState() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_state"}); err == nil && resp.Success {
		var state struct {
			Model *struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Provider string `json:"provider"`
			} `json:"model"`
			ThinkingLevel string `json:"thinkingLevel"`
		}
		if json.Unmarshal(resp.Data, &state) == nil {
			if state.Model != nil {
				t.modelID, t.modelProvider = state.Model.ID, state.Model.Provider
				if state.Model.Name != "" {
					t.model = state.Model.Name
				} else if state.Model.ID != "" {
					t.model = state.Model.ID
				}
			}
			t.thinking = state.ThinkingLevel
		}
	}
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_messages"}); err == nil && resp.Success {
		var data struct {
			Messages []struct {
				Role  string       `json:"role"`
				Usage *sweet.Usage `json:"usage"`
			} `json:"messages"`
		}
		if json.Unmarshal(resp.Data, &data) == nil {
			for i := len(data.Messages) - 1; i >= 0; i-- {
				m := data.Messages[i]
				if m.Role == "assistant" && m.Usage != nil && m.Usage.TotalTokens > 0 {
					t.tokens = m.Usage.TotalTokens
					break
				}
			}
		}
	}
}

func (t *tui) size() {
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 && h > 0 {
		t.width, t.height = w, h
	}
}

// readKeys decodes raw terminal bytes into keys. Escape sequences for the
// cursor and paging keys are read to their final byte; a lone ESC is ignored.
func readKeys(f *os.File, out chan<- keyEvent) {
	defer close(out)
	raw := make(chan []byte, 16)
	go func() {
		defer close(raw)
		tmp := make([]byte, 256)
		for {
			n, err := f.Read(tmp)
			if n > 0 {
				raw <- append([]byte(nil), tmp[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	var buf []byte
	wait := func() bool {
		more, ok := <-raw
		if !ok {
			return false
		}
		buf = append(buf, more...)
		return true
	}
	// waitShort gives a lone ESC (or an unfinished escape sequence) a moment
	// to be completed by the rest of the sequence, without blocking the key
	// for good.
	waitShort := func(d time.Duration) bool {
		select {
		case more, ok := <-raw:
			if !ok {
				return false
			}
			buf = append(buf, more...)
			return true
		case <-time.After(d):
			return false
		}
	}
	for {
		for len(buf) > 0 {
			b := buf[0]
			if b == 0x1b {
				if len(buf) == 1 {
					if waitShort(40 * time.Millisecond) {
						continue
					}
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				if buf[1] != '[' && buf[1] != 'O' {
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				end := -1
				for i := 2; i < len(buf); i++ {
					if buf[i] >= 0x40 && buf[i] <= 0x7e {
						end = i
						break
					}
				}
				if end < 0 {
					if waitShort(60 * time.Millisecond) {
						continue
					}
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				seq := string(buf[2 : end+1])
				buf = buf[end+1:]
				if strings.HasPrefix(seq, "<") {
					if ev, ok := mouseEvent(seq); ok {
						out <- ev
					}
					continue
				}
				if k, ok := escapeKey(seq); ok {
					out <- keyEvent{kind: k}
				}
				continue
			}
			if b == 0x7f {
				buf = buf[1:]
				out <- keyEvent{kind: keyBackspace}
				continue
			}
			if b < 0x20 {
				buf = buf[1:]
				switch b {
				case '\r', '\n':
					out <- keyEvent{kind: keyEnter}
				case 0x09:
					out <- keyEvent{kind: keyTab}
				case 0x08:
					out <- keyEvent{kind: keyBackspace}
				case 0x03:
					out <- keyEvent{kind: keyCtrlC}
				case 0x04:
					out <- keyEvent{kind: keyCtrlD}
				case 0x15:
					out <- keyEvent{kind: keyCtrlU}
				case 0x0c:
					out <- keyEvent{kind: keyCtrlL}
				case 0x0f:
					out <- keyEvent{kind: keyCtrlO}
				case 0x10:
					out <- keyEvent{kind: keyCtrlP}
				}
				continue
			}
			if b < 0x80 {
				buf = buf[1:]
				out <- keyEvent{kind: keyRune, r: rune(b)}
				continue
			}
			if !utf8.FullRune(buf) {
				break
			}
			ru, size := utf8.DecodeRune(buf)
			buf = buf[size:]
			if ru != utf8.RuneError {
				out <- keyEvent{kind: keyRune, r: ru}
			}
		}
		if !wait() {
			return
		}
	}
}

// mouseEvent reads an SGR mouse report: ESC [ < button ; x ; y M (press) or
// m (release).
func mouseEvent(seq string) (keyEvent, bool) {
	if len(seq) < 2 || (seq[len(seq)-1] != 'M' && seq[len(seq)-1] != 'm') {
		return keyEvent{}, false
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(seq[:len(seq)-1], "<"), ";"), ";")
	if len(parts) != 3 {
		return keyEvent{}, false
	}
	button, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return keyEvent{}, false
	}
	return keyEvent{kind: keyMouse, button: button, x: x, y: y, release: seq[len(seq)-1] == 'm'}, true
}

func escapeKey(seq string) (keyKind, bool) {
	if seq == "" {
		return 0, false
	}
	if seq[len(seq)-1] != '~' {
		switch seq[len(seq)-1] {
		case 'A':
			return keyUp, true
		case 'B':
			return keyDown, true
		case 'C':
			return keyRight, true
		case 'D':
			return keyLeft, true
		case 'H':
			return keyHome, true
		case 'F':
			return keyEnd, true
		}
		return 0, false
	}
	num := strings.SplitN(strings.TrimSuffix(seq, "~"), ";", 2)[0]
	switch num {
	case "1", "7":
		return keyHome, true
	case "4", "8":
		return keyEnd, true
	case "3":
		return keyDelete, true
	case "5":
		return keyPgUp, true
	case "6":
		return keyPgDn, true
	}
	return 0, false
}

func (t *tui) onKey(k keyEvent) {
	if t.picker.open && k.kind != keyMouse {
		t.onPickerKey(k)
		return
	}
	switch k.kind {
	case keyRune:
		t.input = append(t.input, 0)
		copy(t.input[t.cursor+1:], t.input[t.cursor:])
		t.input[t.cursor] = k.r
		t.cursor++
	case keyEnter:
		t.submit()
	case keyBackspace:
		if t.cursor > 0 {
			t.input = append(t.input[:t.cursor-1], t.input[t.cursor:]...)
			t.cursor--
		}
	case keyDelete:
		if t.cursor < len(t.input) {
			t.input = append(t.input[:t.cursor], t.input[t.cursor+1:]...)
		}
	case keyLeft:
		if t.cursor > 0 {
			t.cursor--
		}
	case keyRight:
		if t.cursor < len(t.input) {
			t.cursor++
		}
	case keyHome:
		t.cursor = 0
	case keyEnd:
		t.cursor = len(t.input)
	case keyUp:
		if len(t.history) > 0 {
			if t.histIdx > 0 {
				t.histIdx--
			}
			t.input = []rune(t.history[t.histIdx])
			t.cursor = len(t.input)
		}
	case keyDown:
		if t.histIdx < len(t.history)-1 {
			t.histIdx++
			t.input = []rune(t.history[t.histIdx])
			t.cursor = len(t.input)
		} else {
			t.histIdx = len(t.history)
			t.input, t.cursor = nil, 0
		}
	case keyPgUp:
		t.scroll += t.page()
	case keyPgDn:
		if t.scroll -= t.page(); t.scroll < 0 {
			t.scroll = 0
		}
	case keyCtrlC:
		if t.busy {
			t.abort()
		} else {
			t.quit = true
		}
	case keyCtrlD:
		if len(t.input) == 0 {
			t.quit = true
		} else if t.cursor < len(t.input) {
			t.input = append(t.input[:t.cursor], t.input[t.cursor+1:]...)
		}
	case keyCtrlU:
		t.input = append([]rune(nil), t.input[t.cursor:]...)
		t.cursor = 0
	case keyCtrlL:
		// The next draw repaints everything anyway.
	case keyCtrlO:
		t.expandTools = !t.expandTools
	case keyCtrlP:
		t.openPicker()
	case keyMouse:
		t.onMouse(k)
	}
}

// onPickerKey drives the model chooser: arrows move and change effort, typing
// filters, Enter or Tab chooses, Esc or Ctrl-C closes it.
func (t *tui) onPickerKey(k keyEvent) {
	p := &t.picker
	list := t.filteredModels()
	switch k.kind {
	case keyUp:
		if p.cursor > 0 {
			p.cursor--
		}
	case keyDown:
		if p.cursor < len(list)-1 {
			p.cursor++
		}
	case keyLeft:
		if p.levelIx > 0 {
			p.levelIx--
		}
	case keyRight:
		if p.levelIx < len(p.levels)-1 {
			p.levelIx++
		}
	case keyRune:
		p.filter += string(k.r)
		p.cursor, p.scroll = 0, 0
	case keyBackspace:
		if rs := []rune(p.filter); len(rs) > 0 {
			p.filter = string(rs[:len(rs)-1])
		}
		p.cursor, p.scroll = 0, 0
	case keyCtrlU:
		p.filter = ""
		p.cursor, p.scroll = 0, 0
	case keyEnter, keyTab:
		t.chooseModel()
	case keyEsc, keyCtrlC:
		p.open = false
	}
}

func (t *tui) filteredModels() []modelInfo {
	q := strings.ToLower(strings.TrimSpace(t.picker.filter))
	if q == "" {
		return t.picker.models
	}
	var out []modelInfo
	for _, m := range t.picker.models {
		if strings.Contains(strings.ToLower(m.Name+" "+m.ID+" "+m.Provider), q) {
			out = append(out, m)
		}
	}
	return out
}

// fetchThinkingLevels lists the effort levels the current model supports.
func (t *tui) fetchThinkingLevels() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := t.client.Call(ctx, map[string]any{"type": "get_available_thinking_levels"})
	if err != nil || !resp.Success {
		return nil
	}
	var data struct {
		Levels []string `json:"levels"`
	}
	if json.Unmarshal(resp.Data, &data) != nil {
		return nil
	}
	return data.Levels
}

// openPicker asks Pi for the models and effort levels it can switch to.
func (t *tui) openPicker() {
	t.picker = modelPicker{open: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_available_models"}); err == nil && resp.Success {
		var data struct {
			Models []modelInfo `json:"models"`
		}
		if json.Unmarshal(resp.Data, &data) == nil {
			t.picker.models = data.Models
		}
	}
	if len(t.picker.models) == 0 {
		t.picker.open = false
		t.items = append(t.items, item{kind: itemNote, text: "no models available"})
		return
	}
	t.picker.levels = t.fetchThinkingLevels()
	for i, l := range t.picker.levels {
		if l == t.thinking {
			t.picker.levelIx = i
		}
	}
	for i, m := range t.picker.models {
		if m.ID == t.modelID && (m.Provider == t.modelProvider || t.modelProvider == "") {
			t.picker.cursor = i
			break
		}
	}
}

// applyThinking sets one effort level on Pi and keeps the picker open, for a
// click on the effort row.
func (t *tui) applyThinking(ix int) {
	if ix < 0 || ix >= len(t.picker.levels) {
		return
	}
	t.picker.levelIx = ix
	level := t.picker.levels[ix]
	if t.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level}); err == nil && resp.Success {
		t.thinking = level
	}
}

// chooseModel switches Pi to the picked model and effort level.
func (t *tui) chooseModel() {
	list := t.filteredModels()
	if len(list) == 0 {
		t.picker.open = false
		return
	}
	if t.picker.cursor >= len(list) {
		t.picker.cursor = len(list) - 1
	}
	m := list[t.picker.cursor]
	desired := ""
	if len(t.picker.levels) > 0 {
		ix := t.picker.levelIx
		if ix >= len(t.picker.levels) {
			ix = len(t.picker.levels) - 1
		}
		desired = t.picker.levels[ix]
	}
	t.picker.open = false
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := t.client.Call(ctx, map[string]any{"type": "set_model", "provider": m.Provider, "modelId": m.ID})
	if err != nil || !resp.Success {
		msg := "could not switch model"
		if err != nil {
			msg += ": " + err.Error()
		} else if resp.Error != "" {
			msg += ": " + resp.Error
		}
		t.items = append(t.items, item{kind: itemNote, text: msg})
		return
	}
	t.modelID, t.modelProvider = m.ID, m.Provider
	t.model = m.Name
	if t.model == "" {
		t.model = m.ID
	}
	if desired == "" {
		return
	}
	levels := t.fetchThinkingLevels()
	if len(levels) == 0 {
		return
	}
	level := desired
	found := false
	for _, l := range levels {
		if l == desired {
			found = true
			break
		}
	}
	if !found {
		ix := t.picker.levelIx
		if ix >= len(levels) {
			ix = len(levels) - 1
		}
		if ix < 0 {
			ix = 0
		}
		level = levels[ix]
	}
	if r, err := t.client.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level}); err == nil && r.Success {
		t.thinking = level
	} else {
		t.items = append(t.items, item{kind: itemNote, text: "could not set effort level"})
	}
}

// onMouse toggles the pinned tool group when its summary line is clicked, and
// scrolls the transcript with the wheel.
func (t *tui) onMouse(k keyEvent) {
	if k.release {
		return
	}
	if t.picker.open {
		list := t.filteredModels()
		switch k.button {
		case 64:
			if t.picker.cursor > 0 {
				t.picker.cursor--
			}
		case 65:
			if t.picker.cursor < len(list)-1 {
				t.picker.cursor++
			}
		case 0:
			// A click outside the panel closes it, as Amp's chooser does.
			if k.y < t.pickerTop || k.y > t.pickerBottom {
				t.picker.open = false
				return
			}
			if idx, ok := t.pickerModelRows[k.y]; ok && idx < len(list) {
				t.picker.cursor = idx
				t.chooseModel()
				return
			}
			if k.y == t.pickerEffortRow {
				for _, h := range t.pickerEffortHits {
					if k.x >= h.X1 && k.x <= h.X2 {
						t.applyThinking(h.Idx)
						return
					}
				}
			}
		}
		return
	}
	switch k.button {
	case 64:
		t.scroll += 3
		return
	case 65:
		if t.scroll -= 3; t.scroll < 0 {
			t.scroll = 0
		}
		return
	case 0:
		if t.modelHit.row == k.y && k.x >= t.modelHit.x1 && k.x <= t.modelHit.x2 {
			t.openPicker()
			return
		}
		if t.toolRows[k.y] {
			t.expandTools = !t.expandTools
		}
	}
}

func (t *tui) page() int {
	h := t.height - 5
	if h < 1 {
		h = 1
	}
	return h
}

func (t *tui) submit() {
	text := strings.TrimSpace(string(t.input))
	if text == "" {
		return
	}
	t.history = append(t.history, text)
	t.histIdx = len(t.history)
	t.items = append(t.items, item{kind: itemUser, text: text})
	t.input, t.cursor, t.scroll = nil, 0, 0
	t.streamIdx, t.thinkIdx = -1, -1
	t.send(text)
}

func (t *tui) send(text string) {
	kind := "prompt"
	if t.busy {
		kind = "steer"
	} else {
		t.busy = true
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var resp sweet.Record
		var err error
		if kind == "steer" {
			resp, err = t.client.Steer(ctx, text)
		} else {
			resp, err = t.client.Prompt(ctx, text)
		}
		t.responses <- cmdResult{kind: kind, resp: resp, err: err}
	}()
}

func (t *tui) onResponse(r cmdResult) {
	if r.err != nil {
		if r.kind != "steer" {
			t.busy = false
		}
		t.items = append(t.items, item{kind: itemNote, text: "error: " + r.err.Error()})
		return
	}
	if !r.resp.Success {
		if r.kind != "steer" {
			t.busy = false
		}
		msg := r.resp.Error
		if msg == "" {
			msg = "pi rejected the command"
		}
		t.items = append(t.items, item{kind: itemNote, text: "error: " + msg})
	}
}

func (t *tui) abort() {
	t.statusOverride = "Aborting"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = t.client.Abort(ctx)
	}()
}

func (t *tui) onEvent(ev sweet.Record) {
	switch ev.Type {
	case "message_start":
		var msg struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(ev.Message, &msg) == nil && msg.Role == "assistant" {
			t.streamIdx, t.thinkIdx = -1, -1
		}
	case "message_update":
		if ev.Usage != nil && ev.Usage.TotalTokens > 0 {
			t.tokens = ev.Usage.TotalTokens
		}
		if a := ev.AssistantMessageEvent; a != nil {
			switch a.Type {
			case "thinking_start":
				t.thinkIdx = -1
			case "thinking_delta":
				if a.Delta != "" {
					t.appendThinking(a.Delta)
				}
			case "thinking_end":
				if a.Content != "" {
					if idx := t.streamingThinking(); idx >= 0 {
						t.items[idx].text = a.Content
					}
				}
			case "text_delta":
				if a.Delta != "" {
					t.appendDelta(a.Delta)
				}
			}
		}
	case "message_end":
		var msg struct {
			Role         string `json:"role"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
			Content      []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"content"`
			Usage *sweet.Usage `json:"usage"`
		}
		if json.Unmarshal(ev.Message, &msg) != nil || msg.Role != "assistant" {
			return
		}
		if msg.Usage != nil && msg.Usage.TotalTokens > 0 {
			t.tokens = msg.Usage.TotalTokens
		}
		var textB, thinkB strings.Builder
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				textB.WriteString(c.Text)
			case "thinking":
				thinkB.WriteString(c.Thinking)
			}
		}
		text, think := textB.String(), thinkB.String()
		if strings.TrimSpace(think) != "" {
			if idx := t.streamingThinking(); idx >= 0 {
				t.items[idx].text = think
			} else if idx := t.streamingAssistant(); idx >= 0 {
				// Thinking that never streamed still precedes its answer.
				t.items = append(t.items, item{})
				copy(t.items[idx+1:], t.items[idx:])
				t.items[idx] = item{kind: itemThinking, text: think}
				t.streamIdx++
			} else {
				t.items = append(t.items, item{kind: itemThinking, text: think})
			}
		} else if idx := t.streamingThinking(); idx >= 0 {
			t.removeItem(idx)
		}
		if text != "" {
			if idx := t.streamingAssistant(); idx >= 0 {
				t.items[idx].text = text
			} else {
				t.items = append(t.items, item{kind: itemAssistant, text: text})
			}
		} else if idx := t.streamingAssistant(); idx >= 0 && strings.TrimSpace(t.items[idx].text) == "" {
			t.removeItem(idx)
		}
		t.streamIdx, t.thinkIdx = -1, -1
		if msg.StopReason == "error" && msg.ErrorMessage != "" {
			t.items = append(t.items, item{kind: itemNote, text: "error: " + msg.ErrorMessage})
		}
	case "tool_execution_start":
		t.streamIdx, t.thinkIdx = -1, -1
		call := toolCall{name: ev.ToolName, args: briefArgs(ev.Args), toolID: ev.ToolCallID, running: true}
		if n := len(t.items); n > 0 && t.items[n-1].kind == itemToolGroup {
			t.items[n-1].tools = append(t.items[n-1].tools, call)
		} else {
			t.items = append(t.items, item{kind: itemToolGroup, tools: []toolCall{call}})
		}
	case "tool_execution_end":
		for i := len(t.items) - 1; i >= 0; i-- {
			if t.items[i].kind != itemToolGroup {
				continue
			}
			for j := range t.items[i].tools {
				if t.items[i].tools[j].toolID == ev.ToolCallID {
					t.items[i].tools[j].running = false
					t.items[i].tools[j].err = ev.IsError
				}
			}
		}
	case "extension_ui_request":
		switch ev.Method {
		case "notify":
			if text := ev.UIText(); text != "" {
				t.items = append(t.items, item{kind: itemNote, text: text})
			}
		case "select", "confirm", "input", "editor":
			title := ev.Title
			if msg := ev.UIText(); msg != "" {
				title = strings.TrimSpace(title + ": " + msg)
			}
			if title == "" {
				title = ev.Method
			}
			t.items = append(t.items, item{kind: itemNote, text: title + " (cancelled)"})
			_ = t.client.AnswerExtension(ev.ID, map[string]any{"cancelled": true})
		}
	case "agent_settled":
		t.busy = false
		t.statusOverride = ""
		t.streamIdx, t.thinkIdx = -1, -1
	}
}

func (t *tui) appendDelta(delta string) {
	idx := t.streamingAssistant()
	if idx < 0 {
		t.items = append(t.items, item{kind: itemAssistant, text: delta})
		t.streamIdx = len(t.items) - 1
		return
	}
	t.items[idx].text += delta
}

func (t *tui) streamingAssistant() int {
	if t.streamIdx >= 0 && t.streamIdx < len(t.items) && t.items[t.streamIdx].kind == itemAssistant {
		return t.streamIdx
	}
	return -1
}

func (t *tui) appendThinking(delta string) {
	idx := t.streamingThinking()
	if idx < 0 {
		t.items = append(t.items, item{kind: itemThinking, text: delta})
		t.thinkIdx = len(t.items) - 1
		return
	}
	t.items[idx].text += delta
}

func (t *tui) streamingThinking() int {
	if t.thinkIdx >= 0 && t.thinkIdx < len(t.items) && t.items[t.thinkIdx].kind == itemThinking {
		return t.thinkIdx
	}
	return -1
}

// removeItem drops one item and keeps the streaming indices pointing at the
// same items when they sit after it.
func (t *tui) removeItem(idx int) {
	t.items = append(t.items[:idx], t.items[idx+1:]...)
	if t.streamIdx > idx {
		t.streamIdx--
	}
	if t.thinkIdx > idx {
		t.thinkIdx--
	}
	if t.streamIdx == idx {
		t.streamIdx = -1
	}
	if t.thinkIdx == idx {
		t.thinkIdx = -1
	}
}

func (t *tui) status() string {
	if t.statusOverride != "" {
		return t.statusOverride
	}
	if !t.busy {
		return ""
	}
	for _, it := range t.items {
		if it.kind != itemToolGroup {
			continue
		}
		for _, tool := range it.tools {
			if tool.running {
				return "Running Tools"
			}
		}
	}
	return "Thinking"
}

func (it *item) render(width int, expandTools bool) []sweet.Line {
	switch it.kind {
	case itemUser:
		return sweet.WrapText(it.text, []sweet.Span{{Text: "› ", Style: "2"}}, []sweet.Span{{Text: "  ", Style: "2"}}, width, "")
	case itemAssistant:
		if it.lines == nil || it.cacheW != width || it.cacheFor != it.text {
			it.lines = sweet.RenderMarkdown(it.text, width)
			it.cacheW, it.cacheFor = width, it.text
		}
		return it.lines
	case itemThinking:
		if strings.TrimSpace(it.text) == "" {
			return nil
		}
		if it.lines == nil || it.cacheW != width || it.cacheFor != it.text {
			it.lines = sweet.WrapText(it.text, []sweet.Span{{Text: "✻ ", Style: "2"}}, []sweet.Span{{Text: "  ", Style: "2"}}, width, "2")
			it.cacheW, it.cacheFor = width, it.text
		}
		return it.lines
	case itemToolGroup:
		if len(it.tools) == 0 {
			return nil
		}
		running, failed := 0, 0
		for _, tool := range it.tools {
			if tool.running {
				running++
			}
			if tool.err {
				failed++
			}
		}
		marker, markerStyle := "✓", "32"
		if running > 0 {
			marker, markerStyle = "●", "2"
		} else if failed > 0 {
			marker, markerStyle = "✗", "31"
		}
		noun := "commands"
		if len(it.tools) == 1 {
			noun = "command"
		}
		summary := fmt.Sprintf("Ran %d %s", len(it.tools), noun)
		if failed > 0 {
			summary += fmt.Sprintf(" (%d failed)", failed)
		}
		arrow := "▸"
		if expandTools {
			arrow = "▾"
		}
		out := []sweet.Line{{{Text: marker + " ", Style: markerStyle}, {Text: summary, Style: ""}, {Text: " " + arrow, Style: "2"}}}
		if expandTools {
			for _, tool := range it.tools {
				spans := []sweet.Span{{Text: "  ● ", Style: "2"}, {Text: tool.name, Style: "1"}}
				if tool.args != "" {
					spans = append(spans, sweet.Span{Text: " " + tool.args})
				}
				out = append(out, sweet.WrapSpans(spans, nil, []sweet.Span{{Text: "    "}}, width)...)
				if tool.err {
					out = append(out, sweet.Line{{Text: "    ✗ ", Style: "31"}, {Text: tool.name, Style: "31"}})
				}
			}
		}
		return out
	case itemNote:
		return sweet.WrapText(it.text, []sweet.Span{{Text: "· ", Style: "2"}}, []sweet.Span{{Text: "  ", Style: "2"}}, width, "2")
	}
	return nil
}

func (t *tui) draw() {
	w, h := t.width, t.height
	if w <= 0 || h <= 0 {
		t.size()
		w, h = t.width, t.height
	}
	if w < 24 || h < 6 {
		return
	}
	innerW := w - 4
	if innerW < 1 {
		innerW = 1
	}
	inputLines := wrapInput(t.input, innerW)
	if len(inputLines) > 6 {
		inputLines = inputLines[len(inputLines)-6:]
	}
	boxH := len(inputLines) + 2
	boxTop := h - boxH + 1
	panel := t.pickerLines(w)
	panelH := len(panel)
	transH := boxTop - 1
	if panelH > 0 {
		transH = boxTop - 2 - panelH
	}
	if transH < 1 {
		transH = 1
	}

	var lines []sweet.Line
	var toolLines []int
	for i := range t.items {
		if i > 0 {
			lines = append(lines, sweet.Line{})
		}
		if t.items[i].kind == itemToolGroup {
			toolLines = append(toolLines, len(lines))
		}
		lines = append(lines, t.items[i].render(w, t.expandTools)...)
	}

	total := len(lines)
	maxScroll := 0
	if total > transH {
		maxScroll = total - transH
	}
	if t.scroll > maxScroll {
		t.scroll = maxScroll
	}
	if t.scroll < 0 {
		t.scroll = 0
	}
	end := total - t.scroll
	start := end - transH
	if start < 0 {
		start = 0
	}

	t.toolRows = map[int]bool{}
	for _, idx := range toolLines {
		if row := idx - start + 1; row >= 1 && row <= transH {
			t.toolRows[row] = true
		}
	}

	var buf strings.Builder
	for row := 0; row < transH; row++ {
		buf.WriteString("\x1b[" + strconv.Itoa(row+1) + ";1H\x1b[0m\x1b[K")
		if idx := start + row; idx >= 0 && idx < total {
			buf.WriteString(lines[idx].ANSI())
			buf.WriteString("\x1b[0m")
		}
	}
	t.pickerModelRows = map[int]int{}
	t.pickerEffortRow = 0
	t.pickerEffortHits = nil
	t.pickerTop, t.pickerBottom = 0, 0
	if panelH > 0 {
		panelTop := boxTop - 1 - panelH
		t.pickerTop, t.pickerBottom = panelTop, panelTop+panelH-1
		for rel, idx := range t.picker.hitModels {
			t.pickerModelRows[panelTop+rel] = idx
		}
		if t.picker.hitEffort > 0 {
			t.pickerEffortRow = panelTop + t.picker.hitEffort
			t.pickerEffortHits = t.picker.hitEffortAt
		}
		for i, line := range panel {
			row := panelTop + i
			buf.WriteString("\x1b[" + strconv.Itoa(row) + ";1H\x1b[0m\x1b[K")
			buf.WriteString(line.ANSI())
			buf.WriteString("\x1b[0m")
		}
	}
	t.drawBox(&buf, boxTop, w, inputLines)
	curRow, curCol := inputCursor(inputLines, t.cursor)
	buf.WriteString("\x1b[" + strconv.Itoa(boxTop+1+curRow) + ";" + strconv.Itoa(3+curCol) + "H\x1b[?25h")
	fmt.Print(buf.String())
}

func (t *tui) drawBox(buf *strings.Builder, top, w int, inputLines [][]rune) {
	t.modelHit.row, t.modelHit.x1, t.modelHit.x2 = 0, 0, 0
	inner := w - 2
	if inner < 1 {
		inner = 1
	}
	// Top border: tokens and model sit on the right of the line.
	var label []sweet.Span
	if t.tokens > 0 {
		label = append(label, sweet.Span{Text: formatTokens(t.tokens), Style: "2"})
		label = append(label, sweet.Span{Text: " — ", Style: "2"})
	}
	label = append(label, sweet.Span{Text: t.model, Style: "32"})
	labelW := spansWidth(label)
	if labelW > inner-5 {
		// Too narrow for the full label: keep the model alone.
		label = []sweet.Span{{Text: t.model, Style: "32"}}
		labelW = spansWidth(label)
	}
	if labelW > inner-5 {
		label = nil
		labelW = 0
	}
	left := inner
	if labelW > 0 {
		left = inner - labelW - 3 // a space either side and one dash after
	}
	if left < 0 {
		left = 0
	}
	buf.WriteString("\x1b[" + strconv.Itoa(top) + ";1H\x1b[0m\x1b[K\x1b[2m╭" + strings.Repeat("─", left))
	if labelW > 0 {
		t.modelHit.row, t.modelHit.x1, t.modelHit.x2 = top, left+3, left+2+labelW
		buf.WriteString("\x1b[0m\x1b[2m \x1b[0m")
		for _, s := range label {
			buf.WriteString("\x1b[" + s.Style + "m" + s.Text + "\x1b[0m")
		}
		buf.WriteString("\x1b[2m ─╮\x1b[0m")
	} else {
		buf.WriteString("╮\x1b[0m")
	}

	// Input lines between the borders.
	for i, line := range inputLines {
		buf.WriteString("\x1b[" + strconv.Itoa(top+1+i) + ";1H\x1b[0m\x1b[K\x1b[2m│\x1b[0m ")
		col := 0
		for _, r := range line {
			buf.WriteRune(r)
			col += sweet.RuneWidth(r)
		}
		if pad := inner - 2 - col; pad > 0 {
			buf.WriteString(strings.Repeat(" ", pad))
		}
		buf.WriteString(" \x1b[2m│\x1b[0m")
	}

	// Bottom border: run state on the left, folder and branch on the right.
	status := t.status()
	var right []sweet.Span
	if t.cwd != "" {
		text := t.cwd
		if t.branch != "" {
			text += " (" + t.branch + ")"
		}
		right = append(right, sweet.Span{Text: text, Style: "2"})
	}
	rightW := spansWidth(right)
	if rightW > inner-8 {
		right = nil
		rightW = 0
	}
	statusW := 0
	if status != "" {
		statusW = 2 + sweet.DisplayWidth(status) // "~ " + status
	}
	// Inside the corners: a leading dash, then the status label with a space
	// around it and a dash after it, the folder label the same way, and the
	// rest as dashes.
	used := 1
	if statusW > 0 {
		used += statusW + 3 // " ~ status ─"
	}
	if rightW > 0 {
		used += rightW + 2 // " folder "
	}
	dashes := inner - used
	if dashes < 0 {
		dashes = 0
	}
	row := top + 1 + len(inputLines)
	buf.WriteString("\x1b[" + strconv.Itoa(row) + ";1H\x1b[0m\x1b[K\x1b[2m╰─")
	if statusW > 0 {
		buf.WriteString("\x1b[0m \x1b[36m~ " + status + "\x1b[0m\x1b[2m ─")
	}
	buf.WriteString(strings.Repeat("─", dashes))
	if rightW > 0 {
		buf.WriteString("\x1b[0m ")
		for _, s := range right {
			buf.WriteString("\x1b[" + s.Style + "m" + s.Text + "\x1b[0m")
		}
		buf.WriteString("\x1b[0m ")
	}
	buf.WriteString("\x1b[2m╯\x1b[0m")
}

func spansWidth(spans []sweet.Span) int {
	w := 0
	for _, s := range spans {
		w += sweet.DisplayWidth(s.Text)
	}
	return w
}

func formatTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM tok", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK tok", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d tok", n)
	}
}

// wrapInput breaks the input into display lines at innerW cells.
func wrapInput(rs []rune, innerW int) [][]rune {
	if len(rs) == 0 {
		return [][]rune{{}}
	}
	var lines [][]rune
	var cur []rune
	curW := 0
	for _, r := range rs {
		if r == '\n' {
			lines = append(lines, cur)
			cur, curW = nil, 0
			continue
		}
		rw := sweet.RuneWidth(r)
		if curW+rw > innerW && len(cur) > 0 {
			lines = append(lines, cur)
			cur, curW = nil, 0
		}
		cur = append(cur, r)
		curW += rw
	}
	lines = append(lines, cur)
	return lines
}

func inputCursor(lines [][]rune, cursor int) (row, col int) {
	left := cursor
	for i, line := range lines {
		if left < len(line) || i == len(lines)-1 {
			for j := 0; j < left && j < len(line); j++ {
				col += sweet.RuneWidth(line[j])
			}
			return i, col
		}
		left -= len(line)
	}
	return len(lines) - 1, 0
}

// pickerLines draws the model chooser panel: the model list, the effort
// row, and the hint line, in a bordered box above the input box.
func (t *tui) pickerLines(w int) []sweet.Line {
	if !t.picker.open {
		return nil
	}
	inner := w - 2
	if inner < 16 {
		return nil
	}
	usable := inner - 4
	p := &t.picker
	p.hitModels = map[int]int{}
	p.hitEffort = 0
	p.hitEffortAt = nil
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	addRow := func(spans []sweet.Span) {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, line)
	}
	models := t.filteredModels()
	if len(models) == 0 {
		addRow([]sweet.Span{{Text: "No models match", Style: "2"}})
	} else {
		const maxRows = 6
		cursor := p.cursor
		if cursor >= len(models) {
			cursor = len(models) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		start := p.scroll
		if cursor < start {
			start = cursor
		}
		if cursor >= start+maxRows {
			start = cursor - maxRows + 1
		}
		if start > len(models)-maxRows {
			start = len(models) - maxRows
		}
		if start < 0 {
			start = 0
		}
		p.scroll = start
		nameW := usable * 45 / 100
		if nameW < 12 {
			nameW = 12
		}
		descW := usable - nameW - 4
		if descW < 4 {
			descW = 4
		}
		for i := start; i < len(models) && i < start+maxRows; i++ {
			m := models[i]
			marker, nameStyle := "  ", ""
			if i == cursor {
				marker, nameStyle = "▸ ", "1"
			}
			name := m.Name
			if name == "" {
				name = m.ID
			}
			desc := m.Provider
			if m.ContextWindow > 0 {
				desc += " · " + formatContext(m.ContextWindow)
			}
			name = fitText(name, nameW)
			desc = fitText(desc, descW)
			pad := nameW - sweet.DisplayWidth(name) + 2
			if pad < 2 {
				pad = 2
			}
			p.hitModels[len(out)] = i
			addRow([]sweet.Span{
				{Text: marker, Style: "2"},
				{Text: name, Style: nameStyle},
				{Text: strings.Repeat(" ", pad)},
				{Text: desc, Style: "2"},
			})
		}
	}
	if len(p.levels) > 1 {
		out = append(out, border("├", "┤"))
		spans := []sweet.Span{{Text: "Effort", Style: "1"}}
		var lv []sweet.Span
		var widths []int
		total := 0
		for i, l := range p.levels {
			if i > 0 {
				lv = append(lv, sweet.Span{Text: "  "})
				total += 2
			}
			style := "2"
			if i == p.levelIx {
				style = "1"
			}
			name := levelName(l)
			lv = append(lv, sweet.Span{Text: name, Style: style})
			widths = append(widths, sweet.DisplayWidth(name))
			total += sweet.DisplayWidth(name)
		}
		pad := usable - sweet.DisplayWidth("Effort") - total
		if pad > 0 {
			spans = append(spans, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		// The content starts at column 3 (border and a space); record where
		// each level sits for mouse clicks.
		x := 3 + sweet.DisplayWidth("Effort") + max(pad, 0)
		p.hitEffort = len(out)
		for i := range p.levels {
			p.hitEffortAt = append(p.hitEffortAt, effortHit{X1: x, X2: x + widths[i] - 1, Idx: i})
			x += widths[i] + 2
		}
		spans = append(spans, lv...)
		addRow(spans)
	}
	hint := "↑↓ model   ←→ effort   type to search   Tab to choose   Esc to close"
	if p.filter != "" {
		hint = "search: " + p.filter + "▏"
	}
	addRow([]sweet.Span{{Text: fitText(hint, usable), Style: "2"}})
	out = append(out, border("╰", "╯"))
	return out
}

func formatContext(n int) string {
	switch {
	case n >= 1_000_000:
		v := float64(n) / 1e6
		if v == float64(int(v)) {
			return fmt.Sprintf("%dM", int(v))
		}
		return fmt.Sprintf("%.1fM", v)
	case n >= 1_000:
		return fmt.Sprintf("%dK", n/1_000)
	default:
		return strconv.Itoa(n)
	}
}

func levelName(level string) string {
	switch level {
	case "off":
		return "None"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	case "max":
		return "Max"
	}
	return level
}

// fitText trims s to width cells, with an ellipsis when it had to cut.
func fitText(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if sweet.DisplayWidth(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := sweet.RuneWidth(r)
		if w+rw > width-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}
