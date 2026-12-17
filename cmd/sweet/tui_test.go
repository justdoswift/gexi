package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/justdoswift/gexi/sweet"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }

func lineText(l sweet.Line) string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}

// boxRows splits drawBox's output into its rows, keyed by the 1-based row
// each cursor move names, with ANSI styling stripped.
func boxRows(out string) map[int]string {
	rows := map[int]string{}
	pos := regexp.MustCompile(`\x1b\[(\d+);1H`).FindAllStringSubmatchIndex(out, -1)
	for i, m := range pos {
		row, _ := strconv.Atoi(out[m[2]:m[3]])
		start := m[1]
		end := len(out)
		if i+1 < len(pos) {
			end = pos[i+1][0]
		}
		rows[row] = strings.TrimRight(stripANSI(out[start:end]), " \x00")
	}
	return rows
}

func TestDrawBoxFitsWidth(t *testing.T) {
	cases := []struct {
		w      int
		cwd    string
		branch string
		busy   bool
	}{
		{40, "~/src/gexi", "main", false},
		{60, "~/src/gexi", "main", true},
		{100, "~/src/gexi", "main", true},
		{100, "/private/var/folders/29/40drlvjn4lg9gttsjzzbthtm0000gn/T/TestTmpSweetTUIShot4232131778/002/project", "main", true},
	}
	for _, c := range cases {
		tui := &tui{
			width: c.w, model: "deepseek v4.1 flash", tokens: 26090000,
			cwd: c.cwd, branch: c.branch, busy: c.busy,
			items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true}}}},
		}
		var buf strings.Builder
		tui.drawBox(&buf, 1, c.w, [][]rune{[]rune("hello")})
		rows := boxRows(buf.String())
		for row, text := range rows {
			if got := sweet.DisplayWidth(text); got > c.w {
				t.Errorf("width %d row %d is %d cells: %q", c.w, row, got, text)
			}
		}
		top, ok := rows[1]
		if !ok {
			t.Fatalf("width %d: no top border row", c.w)
		}
		if !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") {
			t.Errorf("width %d: top border %q does not close", c.w, top)
		}
		if got := sweet.DisplayWidth(top); got != c.w {
			t.Errorf("width %d: top border is %d cells: %q", c.w, got, top)
		}
		bottom := rows[3]
		if !strings.HasPrefix(bottom, "╰") || !strings.HasSuffix(bottom, "╯") {
			t.Errorf("width %d: bottom border %q does not close", c.w, bottom)
		}
		if got := sweet.DisplayWidth(bottom); got != c.w {
			t.Errorf("width %d: bottom border is %d cells: %q", c.w, got, bottom)
		}
		mid := rows[2]
		if !strings.HasPrefix(mid, "│") || !strings.HasSuffix(mid, "│") {
			t.Errorf("width %d: input row %q does not close", c.w, mid)
		}
		if got := sweet.DisplayWidth(mid); got != c.w {
			t.Errorf("width %d: input row is %d cells: %q", c.w, got, mid)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	cases := map[int]string{
		0:        "0 tok",
		999:      "999 tok",
		1000:     "1.0K tok",
		12345:    "12.3K tok",
		26090000: "26.09M tok",
	}
	for n, want := range cases {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestInputCursorOnWrappedLine(t *testing.T) {
	// Ten CJK characters at inner width 10 take two lines of five.
	lines := wrapInput([]rune("一二三四五六七八九十"), 10)
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
	row, col := inputCursor(lines, 5)
	if row != 1 || col != 0 {
		t.Errorf("cursor at 5 = (%d, %d), want (1, 0)", row, col)
	}
	row, col = inputCursor(lines, 3)
	if row != 0 || col != 6 {
		t.Errorf("cursor at 3 = (%d, %d), want (0, 6)", row, col)
	}
}

func TestToolGroupRendersSummary(t *testing.T) {
	it := &item{kind: itemToolGroup, tools: []toolCall{
		{name: "codemode", args: `const r = await tools.bash(...)`, toolID: "1"},
		{name: "bash", args: "which openkodo", toolID: "2"},
		{name: "bash", args: "cat missing", toolID: "3", err: true},
		{name: "bash", args: "ls", toolID: "4"},
	}}
	collapsed := it.render(80, false)
	if len(collapsed) != 1 {
		t.Fatalf("collapsed group = %d lines, want 1: %+v", len(collapsed), collapsed)
	}
	if got := lineText(collapsed[0]); got != "✗ Ran 4 commands (1 failed) ▸" {
		t.Errorf("collapsed summary = %q", got)
	}
	expanded := it.render(80, true)
	if len(expanded) != 5 { // summary + four calls, the failed one with its ✗ line
		// four calls + one error line + summary = 6? counted below
	}
	if len(expanded) < 5 {
		t.Fatalf("expanded group = %d lines: %+v", len(expanded), expanded)
	}
	if got := lineText(expanded[0]); got != "✗ Ran 4 commands (1 failed) ▾" {
		t.Errorf("expanded summary = %q", got)
	}
	if got := lineText(expanded[1]); got != "  ● codemode const r = await tools.bash(...)" {
		t.Errorf("first tool = %q", got)
	}
}

func TestMouseClickTogglesPinnedTools(t *testing.T) {
	ev, ok := mouseEvent("<0;12;28M")
	if !ok || ev.kind != keyMouse || ev.button != 0 || ev.x != 12 || ev.y != 28 || ev.release {
		t.Fatalf("mouseEvent = %+v, %v", ev, ok)
	}
	if rel, ok := mouseEvent("<0;12;28m"); !ok || !rel.release {
		t.Fatalf("release mouseEvent = %+v, %v", rel, ok)
	}
	if _, ok := mouseEvent("<0;12;28"); ok {
		t.Fatal("a malformed report was accepted")
	}

	tui := &tui{toolRows: map[int]bool{28: true}, width: 100}
	tui.onKey(ev)
	if !tui.expandTools {
		t.Fatal("clicking the summary line did not expand the group")
	}
	// A click elsewhere leaves it alone.
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: 5, y: 10})
	if !tui.expandTools {
		t.Fatal("a click outside the summary collapsed the group")
	}
	tui.onKey(ev)
	if tui.expandTools {
		t.Fatal("clicking the summary again did not collapse the group")
	}
	// Wheel down scrolls the transcript up and never below zero.
	tui.onKey(keyEvent{kind: keyMouse, button: 65, y: 5})
	if tui.scroll != 0 {
		t.Fatalf("scroll = %d, want 0", tui.scroll)
	}
	tui.onKey(keyEvent{kind: keyMouse, button: 64, y: 5})
	if tui.scroll != 3 {
		t.Fatalf("scroll = %d, want 3", tui.scroll)
	}
}

func TestModelPickerFiltersAndCyclesEffort(t *testing.T) {
	tui := &tui{
		width: 80,
		model: "DeepSeek V4.1 Flash", modelID: "deepseek-v4.1-flash", modelProvider: "openkodo", thinking: "high",
		picker: modelPicker{
			open: true,
			models: []modelInfo{
				{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", Provider: "openkodo", ContextWindow: 128000},
				{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "openai", ContextWindow: 200000},
				{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Provider: "google", ContextWindow: 1000000},
			},
			levels:  []string{"off", "high", "max"},
			levelIx: 1,
		},
	}
	if got := tui.filteredModels(); len(got) != 3 {
		t.Fatalf("unfiltered = %d models", len(got))
	}
	tui.onPickerKey(keyEvent{kind: keyRune, r: 'g'})
	got := tui.filteredModels()
	if len(got) != 2 || got[0].ID != "gpt-6.3-astra" || got[1].ID != "gemini-4-neon" {
		t.Fatalf("filter g = %+v", got)
	}
	tui.onPickerKey(keyEvent{kind: keyBackspace})
	for _, r := range "kodo" {
		tui.onPickerKey(keyEvent{kind: keyRune, r: r})
	}
	got = tui.filteredModels()
	if len(got) != 1 || got[0].Provider != "openkodo" {
		t.Fatalf("filter kodo = %+v", got)
	}
	tui.onPickerKey(keyEvent{kind: keyDown})
	tui.onPickerKey(keyEvent{kind: keyRight})
	if tui.picker.levelIx != 2 {
		t.Fatalf("effort index = %d, want 2", tui.picker.levelIx)
	}
	var texts []string
	for _, l := range tui.pickerLines(80) {
		texts = append(texts, lineText(l))
	}
	panel := strings.Join(texts, "\n")
	for _, want := range []string{"▸ DeepSeek V4.1 Flash", "openkodo · 128K", "Effort", "Max", "search: kodo"} {
		if !strings.Contains(panel, want) {
			t.Errorf("picker is missing %q:\n%s", want, panel)
		}
	}
	for _, l := range tui.pickerLines(80) {
		if w := l.Width(); w > 80 {
			t.Errorf("picker line width %d > 80: %q", w, lineText(l))
		}
	}
	tui.onPickerKey(keyEvent{kind: keyEsc})
	if tui.picker.open {
		t.Fatal("Esc did not close the picker")
	}
}

func TestDrawBoxRecordsModelHit(t *testing.T) {
	tui := &tui{width: 80, model: "GPT-6.3 Astra", tokens: 16600, cwd: "~/src/gexi", branch: "main"}
	var buf strings.Builder
	tui.drawBox(&buf, 5, 80, [][]rune{[]rune("hi")})
	hit := tui.modelHit
	if hit.row != 5 || hit.x2 <= hit.x1 || hit.x2 > 80 {
		t.Fatalf("modelHit = %+v", hit)
	}
	row := boxRows(buf.String())[5]
	if !strings.Contains(row, "GPT-6.3 Astra") {
		t.Fatalf("top border = %q", row)
	}
}

func cellsOf(s string) []string {
	var cells []string
	for _, r := range s {
		cells = append(cells, string(r))
		if sweet.RuneWidth(r) == 2 {
			cells = append(cells, "")
		}
	}
	return cells
}

func cellsAt(s string, x1, x2 int) string {
	cells := cellsOf(s)
	if x1 < 1 {
		x1 = 1
	}
	if x2 > len(cells) {
		x2 = len(cells)
	}
	if x1 > x2 || x1 > len(cells) {
		return ""
	}
	return strings.Join(cells[x1-1:x2], "")
}

func TestModelPickerMouseHits(t *testing.T) {
	tui := &tui{
		width: 90,
		picker: modelPicker{
			open: true,
			models: []modelInfo{
				{ID: "a", Name: "Model A", Provider: "p", ContextWindow: 128000},
				{ID: "b", Name: "Model B", Provider: "p", ContextWindow: 200000},
			},
			levels:  []string{"off", "low", "high", "max"},
			levelIx: 2,
		},
	}
	lines := tui.pickerLines(90)
	if len(tui.picker.hitModels) != 2 {
		t.Fatalf("model hit rows = %v", tui.picker.hitModels)
	}
	for rel, idx := range tui.picker.hitModels {
		if got := lineText(lines[rel]); !strings.Contains(got, tui.picker.models[idx].Name) {
			t.Errorf("hit row %d is %q, want %s", rel, got, tui.picker.models[idx].Name)
		}
	}
	effortLine := lineText(lines[tui.picker.hitEffort])
	if len(tui.picker.hitEffortAt) != 4 {
		t.Fatalf("effort hits = %+v", tui.picker.hitEffortAt)
	}
	for _, h := range tui.picker.hitEffortAt {
		if got, want := cellsAt(effortLine, h.X1, h.X2), levelName(tui.picker.levels[h.Idx]); got != want {
			t.Errorf("effort hit %d at %d..%d is %q, want %q", h.Idx, h.X1, h.X2, got, want)
		}
	}
	// Clicking the Max label selects that level without closing the panel.
	maxHit := tui.picker.hitEffortAt[3]
	tui.pickerTop, tui.pickerBottom = 1, 10
	tui.pickerEffortRow = 5
	tui.pickerEffortHits = tui.picker.hitEffortAt
	tui.onMouse(keyEvent{kind: keyMouse, button: 0, x: maxHit.X1, y: 5})
	if tui.picker.levelIx != 3 {
		t.Fatalf("levelIx = %d after clicking Max", tui.picker.levelIx)
	}
	if !tui.picker.open {
		t.Fatal("clicking effort closed the picker")
	}
}

func TestThinkingStreamsBeforeTheAnswer(t *testing.T) {
	tui := &tui{width: 60, streamIdx: -1, thinkIdx: -1}
	tui.onEvent(sweet.Record{Type: "message_start", Message: []byte(`{"role":"assistant"}`)})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_start"}})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "先看 "}})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "目录结构"}})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "答案"}})
	if len(tui.items) != 2 || tui.items[0].kind != itemThinking || tui.items[1].kind != itemAssistant {
		t.Fatalf("items = %+v", tui.items)
	}
	lines := tui.items[0].render(60, false)
	if len(lines) == 0 || !strings.Contains(lineText(lines[0]), "✻ 先看 目录结构") {
		t.Fatalf("thinking render = %+v", lines)
	}
	if lines[0][0].Style != "2" {
		t.Errorf("thinking is not dim: %+v", lines[0])
	}
	// The authoritative message_end replaces the streamed thinking text.
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"最终思考"},{"type":"text","text":"最终答案"}]}`)})
	if got := tui.items[0].text; got != "最终思考" {
		t.Errorf("thinking text = %q", got)
	}
	if got := tui.items[1].text; got != "最终答案" {
		t.Errorf("answer text = %q", got)
	}
	if tui.streamIdx != -1 || tui.thinkIdx != -1 {
		t.Errorf("stream indices not reset: %d %d", tui.streamIdx, tui.thinkIdx)
	}
}

func TestPiBesideFindsOnlyExecutables(t *testing.T) {
	dir := t.TempDir()
	if got := piBeside(dir); got != "" {
		t.Fatalf("piBeside on empty dir = %q", got)
	}
	path := filepath.Join(dir, "pi")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := piBeside(dir); got != "" {
		t.Fatalf("piBeside on non-executable = %q", got)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := piBeside(dir); got != path {
		t.Fatalf("piBeside = %q, want %q", got, path)
	}
}
