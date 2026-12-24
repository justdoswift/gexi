package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppSubagentParsingAndHistory(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-sub", dir)
	a := p.sweet
	a.subagentsOpen = true

	a.handle(piRecord{
		Type: "tool_execution_start", ToolCallID: "call-1", ToolName: "subagent",
		Args: json.RawMessage(`{"agent":"sweet-worker","task":"分析并发死锁的根因并给出修复方案"}`),
	})
	if len(a.subagentCalls) != 1 || len(a.subagentCalls[0].Children) != 1 {
		t.Fatalf("start subagent state = %+v", a.subagentCalls)
	}
	if got := a.subagentCalls[0].Children[0]; got.Agent != "sweet-worker" || got.Status != "running" || got.Task == "" {
		t.Fatalf("started child = %+v", got)
	}
	if p.subagentCount() != 1 {
		t.Fatalf("pane subagent count = %d, want 1", p.subagentCount())
	}

	a.handle(piRecord{
		Type: "tool_execution_update", ToolCallID: "call-1", ToolName: "subagent",
		PartialResult: json.RawMessage(`{"details":{"mode":"single","runId":"r1","progress":[{"index":0,"agent":"sweet-worker","status":"running","task":"分析并发死锁的根因并给出修复方案","toolCount":3,"tokens":2400,"model":"magpie/openkodo/deepseek-v4.1-flash-1214:max","thinking":"max","durationMs":5200,"recentTools":["read","grep"],"recentOutput":["正在检查互斥锁顺序"]}]}}`),
	})
	child := a.subagentCalls[0].Children[0]
	if child.ToolCount != 3 || child.Tokens != 2400 || child.DurationMs != 5200 || child.Status != "running" {
		t.Fatalf("updated child = %+v", child)
	}
	if len(child.RecentTools) != 2 || len(child.RecentOutput) != 1 {
		t.Fatalf("updated tool/output = %+v / %+v", child.RecentTools, child.RecentOutput)
	}

	a.handle(piRecord{
		Type: "tool_execution_end", ToolCallID: "call-1", ToolName: "subagent", DurationMs: 12300,
		Result: json.RawMessage(`{"details":{"mode":"single","runId":"r1","results":[{"index":0,"agent":"sweet-worker","exitCode":0,"status":"completed","task":"分析并发死锁的根因并给出修复方案","toolCount":5,"tokens":3200,"durationMs":12300,"finalOutput":"已定位并修复"}]}}`),
	})
	if !a.subagentCalls[0].Ended || a.subagentCalls[0].Children[0].Status != "completed" {
		t.Fatalf("finished subagent state = %+v", a.subagentCalls[0])
	}
	if a.subagentCalls[0].Children[0].Output != "已定位并修复" {
		t.Fatalf("final output = %q", a.subagentCalls[0].Children[0].Output)
	}
	if p.subagentCount() != 0 {
		t.Fatalf("pane subagent count after end = %d, want 0", p.subagentCount())
	}
	raw, err := os.ReadFile(sweetChatPath("sweet-sub"))
	if err != nil {
		t.Fatal(err)
	}
	var saved sweetSavedChat
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Subagents) != 1 || saved.Subagents[0].Children[0].Output != "已定位并修复" || !saved.SubagentsOpen {
		t.Fatalf("saved subagents = %+v open=%v", saved.Subagents, saved.SubagentsOpen)
	}

	restored := newSweetAppPane(w, "sweet-sub", dir)
	if len(restored.sweet.subagentCalls) != 1 || !restored.sweet.subagentsOpen {
		t.Fatalf("restored subagents = %+v", restored.sweet.subagentCalls)
	}
	if got := restored.sweet.subagentCalls[0].Children[0].Output; got != "已定位并修复" {
		t.Fatalf("restored output = %q", got)
	}
}

func TestSweetAppRestoredRunningSubagentIsExpired(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-sub-active", dir)
	p.sweet.subagentCalls = []sweetSubagentCall{{
		ToolCallID: "call-live", Mode: "single",
		Children: []sweetSubagent{{Agent: "sweet-worker", Status: "running", Task: "仍在运行"}},
	}}
	p.sweet.saveHistory()

	restored := newSweetAppPane(w, "sweet-sub-active", dir)
	call := restored.sweet.subagentCalls[0]
	if !call.Ended || call.Children[0].Status != "cancelled" {
		t.Fatalf("restored running subagent = %+v", call)
	}
	if restored.subagentCount() != 0 {
		t.Fatalf("restored active subagents counted as running: %d", restored.subagentCount())
	}
}

func TestSweetAppRunningSubagentProtectsSleepAndClearsAfterEnd(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-bg", dir)
	a := p.sweet
	a.started = true
	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hidden := &session{ID: "s-bg", Root: leaf(p), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hidden, shownSession}}}
	w.SelectedSession = "s-shown"

	a.handle(piRecord{
		Type: "tool_execution_start", ToolCallID: "call-bg", ToolName: "subagent",
		Args: json.RawMessage(`{"agent":"sweet-worker","task":"后台任务"}`),
	})
	a.handle(piRecord{Type: "agent_settled"})
	if a.busy {
		t.Fatal("agent_settled did not clear busy")
	}
	awakeAt := base.Add(w.idleSessionSleepAfter() + time.Minute)
	w.sleepIdleSessions(awakeAt)
	if p.dormant {
		t.Fatal("a hidden Sweet App pane with a running background subagent was slept")
	}
	if !hidden.lastActive.Equal(awakeAt) {
		t.Fatalf("session with running subagent lastActive = %v, want %v", hidden.lastActive, awakeAt)
	}

	a.handle(piRecord{
		Type: "tool_execution_end", ToolCallID: "call-bg", ToolName: "subagent", DurationMs: 1000,
		Result: json.RawMessage(`{"details":{"results":[{"index":0,"agent":"sweet-worker","exitCode":0,"status":"completed"}]}}`),
	})
	if p.subagentCount() != 0 {
		t.Fatalf("subagent count after end = %d", p.subagentCount())
	}
	w.sleepIdleSessions(awakeAt.Add(w.idleSessionSleepAfter() + time.Minute))
	if p.dormant {
		t.Fatal("running Sweet App pane was put to sleep automatically")
	}
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory did not reclaim the idle Sweet App pane")
	}
	if !p.dormant {
		t.Fatal("idle Sweet App pane without subagents did not sleep")
	}
}

func TestSweetAppChecklistPersistsOnUpdate(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-todo", dir)
	a := p.sweet

	a.handle(piRecord{
		Type: "tool_execution_start", ToolCallID: "todo-1", ToolName: "checklist",
		Args: json.RawMessage(`{"todos":[{"text":"第一步","status":"completed"},{"text":"第二步","status":"in_progress"}]}`),
	})
	done, total := a.checklistCounts()
	if len(a.checklist) != 2 || done != 1 || total != 2 {
		t.Fatalf("checklist after start = %+v (%d/%d)", a.checklist, done, total)
	}
	readSaved := func() sweetSavedChat {
		raw, err := os.ReadFile(sweetChatPath("sweet-todo"))
		if err != nil {
			t.Fatal(err)
		}
		var saved sweetSavedChat
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	if saved := readSaved(); len(saved.Checklist) != 2 {
		t.Fatalf("checklist was not persisted on start: %+v", saved.Checklist)
	}

	a.handle(piRecord{
		Type: "tool_execution_end", ToolCallID: "todo-1", ToolName: "checklist",
		Result: json.RawMessage(`{"details":{"todos":[{"text":"第一步","status":"completed"},{"text":"第二步","status":"completed"}]}}`),
	})
	if done, total := a.checklistCounts(); done != 2 || total != 2 {
		t.Fatalf("checklist after end = %d/%d", done, total)
	}
	if saved := readSaved(); len(saved.Checklist) != 2 || saved.Checklist[1].Status != "completed" {
		t.Fatalf("checklist was not persisted on end: %+v", saved.Checklist)
	}
	restored := newSweetAppPane(w, "sweet-todo", dir)
	if len(restored.sweet.checklist) != 2 || restored.sweet.checklist[1].Status != "completed" {
		t.Fatalf("restored checklist = %+v", restored.sweet.checklist)
	}
}

func TestRenderSweetAppSubagentPanel(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "sweet-sub-ui", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.subagentsOpen = true
	a.subagentCalls = []sweetSubagentCall{{
		ToolCallID: "call-1", Mode: "single", StartedAt: time.Now(),
		Children: []sweetSubagent{{
			Index: 0, Agent: "sweet-worker", Status: "running",
			Task: "分析并发死锁的根因并给出修复方案", ToolCount: 3, Tokens: 2400, DurationMs: 5200,
			RecentTools:  []string{"read", "grep"},
			RecentOutput: []string{"正在检查互斥锁顺序"},
		}},
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		tk := themeTokens(c.Theme())
		w.sweetAppView(c, tk, p)
	}, 760, 640)
	tester.Frame()
	for _, want := range []string{
		locales.SweetAppSubagents(),
		"sweet-worker",
		locales.SweetAppSubagentRunning(),
		"分析并发死锁",
		locales.SweetAppSubagentRecentTools(),
		locales.SweetAppSubagentRecentOutput(),
		"正在检查互斥锁顺序",
	} {
		if !tester.HasText(want) {
			// Some labels include the value with a colon; check the value alone.
			if !strings.Contains(want, ":") && tester.HasText(want) {
				continue
			}
			t.Errorf("Sweet App subagent panel does not show %q", want)
		}
	}
}
