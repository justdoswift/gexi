package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestRenderSweetAppPane draws the native pane off-screen with a sample
// conversation, plan, changed files and a draft, and checks that the
// composer's compact context strip and the typeset answer are visible.
func TestRenderSweetAppPane(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-p1", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	at := time.Date(2026, 12, 21, 15, 4, 0, 0, time.Local)
	a.msgs = []paneMessage{
		{FromUser: true, Agent: agentSweet, Text: "把会话事件改成流式 RPC", At: at},
		{Agent: agentSweet, Text: "先看 `sweet/rpc.go`，再改成 **流式** 推送。", At: at},
	}
	a.checklist = []sweetChecklistItem{
		{Text: "梳理现有事件轮询", Status: "completed"},
		{Text: "实现流式会话事件", Status: "in_progress"},
		{Text: "运行测试验证", Status: "pending"},
	}
	a.files = []string{"sweet/rpc.go", "sweet/rpc_test.go"}
	a.model = "DeepSeek V4.1"
	a.contextTokens = 68000
	a.contextWindow = 200000
	a.draft = "帮我把测试也补上"

	view := func(c *ui.Context) {
		tk := themeTokens(c.Theme())
		w.sweetAppView(c, tk, p)
	}
	tester := ui.NewTester(view, 760, 640)
	tester.Frame()

	for _, want := range []string{
		"把会话事件改成流式 RPC",
		"流式",
		locales.SweetAppDone(),
		fmt.Sprintf("%s 1/3", locales.SweetAppPlan()),
		"DeepSeek V4.1",
		fmt.Sprintf("%s 34%%", locales.SweetAppContext()),
	} {
		if !tester.HasText(want) {
			t.Errorf("the Sweet App pane does not show %q", want)
		}
	}

	// The plan chip expands the checklist inside the composer.
	a.checklistOpen = true
	tester = ui.NewTester(view, 760, 640)
	tester.Frame()
	for _, want := range []string{"梳理现有事件轮询", "实现流式会话事件", "运行测试验证"} {
		if !tester.HasText(want) {
			t.Errorf("the expanded checklist does not show %q", want)
		}
	}
}

// TestSweetAppWelcomeState checks the empty conversation: the greeting, the
// suggestions and the composer are there before the first message.
func TestSweetAppWelcomeState(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-p2", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	p.sweet.started = true
	tester := ui.NewTester(func(c *ui.Context) {
		tk := themeTokens(c.Theme())
		w.sweetAppView(c, tk, p)
	}, 760, 640)
	tester.Frame()
	for _, want := range []string{
		locales.SweetAppGreeting(),
	} {
		if !tester.HasText(want) {
			t.Errorf("the welcome state does not show %q", want)
		}
	}
}

// TestSweetAppEventFlow drives the state machine the way Pi's JSONL records
// arrive: streamed deltas, the final message and its usage, the checklist
// and edited files.
func TestSweetAppEventFlow(t *testing.T) {
	a := newSweetApp(&workspace{}, &pane{ID: "p"})
	a.turnStart = time.Now()
	mustJSON := func(s string) json.RawMessage { return json.RawMessage(s) }

	a.handle(piRecord{Type: "message_start", Message: mustJSON(`{"role":"assistant"}`)})
	a.handle(piRecord{Type: "message_update", AssistantMessageEvent: &piAssistantEvent{Type: "text_delta", Delta: "你好"}})
	a.handle(piRecord{Type: "message_update", AssistantMessageEvent: &piAssistantEvent{Type: "text_delta", Delta: "，世界"}})
	if a.streaming != "你好，世界" {
		t.Fatalf("streaming = %q", a.streaming)
	}
	a.handle(piRecord{
		Type:    "message_end",
		Message: mustJSON(`{"role":"assistant","content":[{"type":"text","text":"你好，世界"}],"usage":{"totalTokens":1200}}`),
	})
	if len(a.msgs) != 0 || a.turnText != "你好，世界" {
		t.Fatalf("after first step: msgs=%+v turnText=%q", a.msgs, a.turnText)
	}
	if a.streaming != "" || a.contextTokens != 1200 {
		t.Fatalf("after message_end: streaming=%q tokens=%d", a.streaming, a.contextTokens)
	}
	if !a.busy {
		t.Fatal("the turn settled before agent_settled")
	}
	// A second assistant step in the same turn (after a tool call) merges
	// into the same reply and still gets no Done header of its own.
	a.handle(piRecord{Type: "message_start", Message: mustJSON(`{"role":"assistant"}`)})
	a.handle(piRecord{Type: "message_update", AssistantMessageEvent: &piAssistantEvent{Type: "text_delta", Delta: "继续"}})
	a.handle(piRecord{
		Type:    "message_end",
		Message: mustJSON(`{"role":"assistant","content":[{"type":"text","text":"继续"}]}`),
	})
	a.handle(piRecord{Type: "agent_settled"})
	if a.busy {
		t.Fatal("agent_settled did not end the turn")
	}
	if len(a.msgs) != 1 || a.msgs[0].Text != "你好，世界\n\n继续" || a.msgs[0].Elapsed <= 0 {
		t.Fatalf("final turn reply = %+v", a.msgs)
	}
	if a.turnText != "" || a.stream.Text != "" {
		t.Fatalf("turn text was not cleared: %q", a.turnText)
	}

	a.handle(piRecord{Type: "tool_execution_start", ToolName: "checklist",
		Args: mustJSON(`{"todos":[{"text":"第一步","status":"completed"},{"text":"第二步","status":"in_progress"}]}`)})
	if len(a.checklist) != 2 {
		t.Fatalf("checklist = %+v", a.checklist)
	}
	a.handle(piRecord{Type: "tool_execution_start", ToolName: "edit", Args: mustJSON(`{"path":"sweet/rpc.go"}`)})
	a.handle(piRecord{Type: "tool_execution_start", ToolName: "edit", Args: mustJSON(`{"file_path":"sweet/rpc.go"}`)})
	if len(a.files) != 1 || a.files[0] != "sweet/rpc.go" {
		t.Fatalf("files = %+v", a.files)
	}
	if !strings.Contains(a.status, locales.SweetAppRunning()) || !strings.Contains(a.status, "sweet/rpc.go") {
		t.Fatalf("status = %q", a.status)
	}
	if strings.Contains(a.status, "edit") {
		t.Fatalf("status leaks the raw tool name: %q", a.status)
	}
	a.handle(piRecord{Type: "tool_execution_end", ToolName: "edit"})
	if strings.Contains(a.status, "edit") {
		t.Fatalf("status after tool end = %q", a.status)
	}
	a.handle(piRecord{Type: "tool_execution_end", ToolName: "checklist", Result: mustJSON(`{"details":{"todos":[{"text":"第一步","status":"completed"}]}}`)})
	if len(a.checklist) != 1 {
		t.Fatalf("checklist after result = %+v", a.checklist)
	}

	a.contextWindow = 200000
	a.contextTokens = 68000
	if pct, ok := a.contextPercent(); !ok || pct != 34 {
		t.Fatalf("context percent = %d, %v", pct, ok)
	}
}

// TestSweetAppPersistsAsItsOwnKind: saving and restoring a layout keeps the
// pane a Sweet App pane rather than turning it into a terminal.
func TestSweetAppPersistsAsItsOwnKind(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{}
	p := newSweetAppPane(w, "sweet-saved", dir)
	saved := p.saved()
	if !saved.SweetApp {
		t.Fatal("a Sweet App pane did not save as one")
	}
	raw, err := json.Marshal(saved)
	if err != nil || !strings.Contains(string(raw), `"sweetApp":true`) {
		t.Fatalf("saved JSON = %s (%v)", raw, err)
	}
	node, err := (&savedNode{Type: "leaf", Pane: &saved}).restore(w)
	if err != nil {
		t.Fatal(err)
	}
	if node.pane == nil || node.pane.sweet == nil || node.pane.ID != "sweet-saved" {
		t.Fatalf("restored pane = %#v", node.pane)
	}
	if node.pane.dir() != dir {
		t.Fatalf("restored dir = %q, want %q", node.pane.dir(), dir)
	}
	// A working Sweet App pane reads as busy for the sidebar loader and beam.
	p.sweet.busy = true
	if !p.working() {
		t.Fatal("a busy Sweet App pane is not marked working")
	}
}

func TestSweetSpeedAndColorBands(t *testing.T) {
	// 100 output tokens over a 1.5s decode window (2s total, 0.5s TTFT).
	sp, ok := sweetMeasuredReplySpeed(100, 0, 2*time.Second, 500*time.Millisecond, 0, 0)
	if !ok || sp < 66 || sp > 67 {
		t.Fatalf("measured speed = %v, %v (want ~66.7)", sp, ok)
	}
	// A decode window under 100ms cannot tell a speed.
	if _, ok := sweetMeasuredReplySpeed(100, 0, 120*time.Millisecond, 100*time.Millisecond, 0, 0); ok {
		t.Fatal("a 20ms window told a speed")
	}
	if !strings.Contains(sweetFormatSpeed(226, true), "226") {
		t.Fatalf("formatted speed = %q", sweetFormatSpeed(226, true))
	}
	if strings.Contains(sweetFormatSpeed(0, false), "0 ") {
		t.Fatalf("unknown speed should be a dash: %q", sweetFormatSpeed(0, false))
	}
	// Below 200 is one neutral light gray; 200–300 eases through a gradient.
	gray := sweetSpeedColor(20)
	if gray != sweetSpeedColor(80) || gray != sweetSpeedColor(199) {
		t.Fatal("speeds below 200 should share the neutral light gray")
	}
	for _, speed := range []float64{200, 220, 240, 260, 280, 300} {
		if sweetSpeedColor(speed) == gray {
			t.Fatalf("speed %.0f should leave the neutral gray", speed)
		}
	}
	if sweetSpeedColor(200) == sweetSpeedColor(250) || sweetSpeedColor(250) == sweetSpeedColor(300) {
		t.Fatal("200–300 should ease through distinct gradient colours")
	}
	wantIcons := map[float64]string{
		10: "speed-roll", 49: "speed-roll",
		50: "speed-roll-pace", 99: "speed-roll-pace",
		100: "speed-run", 149: "speed-run",
		150: "speed-cycle", 199: "speed-cycle",
		200: "speed-car", 249: "speed-car",
		250: "speed-plane", 500: "speed-plane",
	}
	for speed, want := range wantIcons {
		if got := sweetSpeedIcon(speed, true); got != want {
			t.Fatalf("speed icon at %.0f = %q, want %q", speed, got, want)
		}
	}
	if got := sweetSpeedIcon(0, false); got != "speed-roll" {
		t.Fatalf("unknown speed icon = %q", got)
	}
	if n := sweetEstimateTokens("你好abc"); n != 3 {
		t.Fatalf("estimateTokens = %d, want 3", n)
	}
}

func TestReplyEmphasisFontDropsSingleWeightFallback(t *testing.T) {
	full := terminalFont + terminalFallbacks
	got := replyEmphasisFont(full)
	if strings.Contains(got, "TsangerJinKai02") {
		t.Fatalf("emphasis font still contains single-weight fallback: %q", got)
	}
	if !strings.Contains(got, terminalFont) || !strings.Contains(got, "PingFang SC") {
		t.Fatalf("emphasis font lost its terminal family or bold fallback: %q", got)
	}
	if got := replyEmphasisFont(""); got != "" {
		t.Fatalf("empty family changed to %q", got)
	}
	if got := replyEmphasisFont("Helvetica"); got != "Helvetica" {
		t.Fatalf("unrelated family changed to %q", got)
	}
}
