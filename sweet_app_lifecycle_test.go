package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Sweet App pane with no running Pi process has nothing to sleep; a stale
// dormant flag must never route it through terminal wake/launch.
func TestSweetAppPaneWithoutProcessIsNotTreatedAsTerminal(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()

	sweet := newSweetAppPane(w, "sweet-native", t.TempDir())
	sweet.sweet.msgs = []paneMessage{{FromUser: true, Text: "keep this conversation"}}
	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hiddenSession := &session{ID: "s-sweet", Root: leaf(sweet), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() + time.Minute))
	w.sleepPane(sweet)
	if sweet.dormant || sweet.term != nil || sweet.cmd != nil || sweet.ptmx != nil {
		t.Fatalf("Sweet App pane without a process was decorated as terminal: %+v", sweet)
	}
	if sweet.conn != nil {
		t.Fatal("sleeping a Sweet App pane fabricated a PTY connection")
	}
	if sweet.sweet == nil || len(sweet.sweet.msgs) != 1 || sweet.sweet.msgs[0].Text != "keep this conversation" {
		t.Fatal("Sweet App pane lost its conversation state")
	}
	if w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory reported an idle Sweet App pane with no process as reclaimed")
	}

	// Simulate a stale dormant bit left by an older build: waking must clear
	// it without building a terminal or launching an empty argv.
	sweet.dormant = true
	sweet.wakeErr = nil
	w.wakePane(sweet)
	if sweet.dormant || sweet.term != nil || sweet.cmd != nil || sweet.ptmx != nil {
		t.Fatalf("wakePane started a terminal for a Sweet App pane: %+v", sweet)
	}
	if sweet.sweet == nil || len(sweet.sweet.msgs) != 1 {
		t.Fatal("Sweet App pane lost its state on wake")
	}

	// Even a Sweet App pane carrying stale terminal restore state must save
	// without a command, so a later restore cannot treat it as a shell.
	saved := newSweetAppPane(w, "sweet-saved", t.TempDir())
	saved.restoreCommand = []string{"/bin/sh"}
	saved.lastAgentRestore = []string{"/bin/sh", "-c", "stale"}
	if got := saved.saved(); !got.SweetApp || len(got.Command) != 0 {
		t.Fatalf("Sweet App pane saved a terminal command: SweetApp=%v command=%q", got.SweetApp, got.Command)
	}
}

// A hidden running Sweet App pane sleeps when idle: its Pi process is stopped,
// its markdown caches released, and its transcript and session pointer kept
// on disk for restore and for the next wake.
func TestSweetAppIdleSleepReclaimsPiAndRestoresHistory(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	dir := t.TempDir()

	sweet := newSweetAppPane(w, "sweet-idle", dir)
	a := sweet.sweet
	a.sessionID = "sweet-session-id"
	a.sessionFile = filepath.Join(dir, "pi-session.jsonl")
	a.msgs = []paneMessage{
		{FromUser: true, Agent: agentSweet, Text: "你好"},
		{Agent: agentSweet, Text: "回复正文"},
	}
	a.msgs[1].document()
	a.checklist = []sweetChecklistItem{
		{Text: "第一步", Status: "completed"},
		{Text: "第二步", Status: "in_progress"},
	}
	a.checklistOpen = true
	a.subagentCalls = []sweetSubagentCall{{
		ToolCallID: "call-1", Ended: true,
		Children: []sweetSubagent{{Agent: "sweet-worker", Task: "分析", Status: "completed"}},
	}}
	a.subagentsOpen = true
	a.started = true

	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hiddenSession := &session{ID: "s-sweet", Root: leaf(sweet), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() + time.Minute))
	if sweet.dormant {
		t.Fatal("running Sweet App pane was put to sleep automatically")
	}
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory did not reclaim the running hidden Sweet App pane")
	}
	if !sweet.dormant {
		t.Fatal("idle running Sweet App pane was not put to sleep by manual reclaim")
	}
	if a.started || a.running() || a.rpc != nil {
		t.Fatalf("sleeping Sweet App pane kept its Pi process: started=%v rpc=%v", a.started, a.rpc)
	}
	if len(a.msgs) != 2 || a.msgs[1].Text != "回复正文" {
		t.Fatalf("sleeping Sweet App pane lost its transcript: %+v", a.msgs)
	}
	if a.msgs[1].doc != nil || a.msgs[1].source != nil {
		t.Fatal("sleeping Sweet App pane kept parsed markdown")
	}
	raw, err := os.ReadFile(sweetChatPath("sweet-idle"))
	if err != nil {
		t.Fatalf("sleeping Sweet App pane did not persist history: %v", err)
	}
	var saved sweetSavedChat
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.SessionID != "sweet-session-id" || saved.SessionFile != a.sessionFile || len(saved.Msgs) != 2 {
		t.Fatalf("saved Sweet App chat = %+v", saved)
	}
	if len(saved.Checklist) != 2 || !saved.ChecklistOpen || len(saved.Subagents) != 1 || !saved.SubagentsOpen {
		t.Fatalf("saved checklist/subagents = %+v / %+v", saved.Checklist, saved.Subagents)
	}

	// Waking clears dormant without ever creating a terminal.
	sweet.wakeErr = nil
	w.wakePane(sweet)
	if sweet.dormant || sweet.term != nil || sweet.cmd != nil {
		t.Fatalf("wakePane treated sleeping Sweet App pane as a terminal: %+v", sweet)
	}

	// A fresh pane with the same id restores the transcript and Pi session.
	restored := newSweetAppPane(w, "sweet-idle", dir)
	if restored.sweet == nil {
		t.Fatal("restored Sweet App pane has no app state")
	}
	ra := restored.sweet
	if ra.sessionID != "sweet-session-id" || ra.sessionFile != a.sessionFile || !ra.toEnd {
		t.Fatalf("restored session state = id:%q file:%q toEnd:%v", ra.sessionID, ra.sessionFile, ra.toEnd)
	}
	if len(ra.msgs) != 2 || ra.msgs[1].Text != "回复正文" {
		t.Fatalf("restored transcript = %+v", ra.msgs)
	}
	if len(ra.checklist) != 2 || !ra.checklistOpen || len(ra.subagentCalls) != 1 || !ra.subagentsOpen {
		t.Fatalf("restored checklist/subagents = %+v / %+v", ra.checklist, ra.subagentCalls)
	}
	if len(ra.subagentCalls[0].Children) != 1 || ra.subagentCalls[0].Children[0].Status != "completed" {
		t.Fatalf("restored subagent = %+v", ra.subagentCalls)
	}

	// Manual reclaim sleeps a running hidden Sweet App pane too.
	manual := newSweetAppPane(w, "sweet-manual", dir)
	manual.sweet.started = true
	w.Projects[0].Sessions = append(w.Projects[0].Sessions, &session{ID: "s-manual", Root: leaf(manual), lastActive: base})
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory did not reclaim a running hidden Sweet App pane")
	}
	if !manual.dormant || manual.sweet.started {
		t.Fatal("reclaimIdleMemory left the Sweet App pane awake")
	}
}

// In a mixed session, a busy or starting Sweet App pane keeps the terminal
// sibling awake. Once idle, both the terminal and the Sweet App pane sleep,
// with the Sweet App transcript preserved.
func TestSweetAppBusyKeepsMixedSessionAwake(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()

	term := &pane{
		ID: "term", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	sweet := newSweetAppPane(w, "sweet", t.TempDir())
	sweet.sweet.started = true
	sweet.sweet.msgs = []paneMessage{{FromUser: true, Agent: agentSweet, Text: "继续"}}
	root := &splitNode{axis: axisHorizontal, ratio: 50, first: leaf(term), second: leaf(sweet)}
	shown := &pane{
		ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
	}
	hiddenSession := &session{ID: "s-mixed", Root: root, lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	now := base.Add(w.idleSessionSleepAfter() + time.Minute)
	sweet.sweet.busy = true
	w.sleepIdleSessions(now)
	if term.dormant || sweet.dormant {
		t.Fatal("a session with a busy Sweet App pane was put to sleep")
	}
	if !hiddenSession.lastActive.Equal(now) {
		t.Fatalf("busy Sweet App session lastActive = %v, want %v", hiddenSession.lastActive, now)
	}

	sweet.sweet.busy = false
	sweet.sweet.starting = true
	startingAt := now.Add(time.Second)
	w.sleepIdleSessions(startingAt)
	if term.dormant || sweet.dormant {
		t.Fatal("a session with a starting Sweet App pane was put to sleep")
	}
	if !hiddenSession.lastActive.Equal(startingAt) {
		t.Fatalf("starting Sweet App session lastActive = %v, want %v", hiddenSession.lastActive, startingAt)
	}

	sweet.sweet.starting = false
	w.sleepIdleSessions(startingAt.Add(w.idleSessionSleepAfter()))
	if term.dormant || sweet.dormant {
		t.Fatal("a running Sweet App pane was put to sleep automatically")
	}
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory did not reclaim the idle mixed session")
	}
	if !term.dormant {
		t.Fatal("the idle terminal sibling of a Sweet App pane did not sleep")
	}
	if !sweet.dormant || sweet.term != nil || sweet.sweet == nil {
		t.Fatalf("idle Sweet App pane in a mixed session did not sleep cleanly: %+v", sweet)
	}
	if len(sweet.sweet.msgs) != 1 || sweet.sweet.msgs[0].Text != "继续" {
		t.Fatalf("sleeping Sweet App pane lost its transcript: %+v", sweet.sweet.msgs)
	}
}

// A finalized turn is written to the pane's history immediately, so an app
// restart restores it even without a sleep.
func TestSweetAppFinalizeTurnPersistsHistory(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-final", dir)
	p.sweet.sessionID = "sweet-session-final"
	p.sweet.turnStart = time.Now()
	p.sweet.turnText = "最终回答"
	p.sweet.finalizeTurn()
	if len(p.sweet.msgs) != 1 || p.sweet.msgs[0].Text != "最终回答" {
		t.Fatalf("finalized messages = %+v", p.sweet.msgs)
	}
	raw, err := os.ReadFile(sweetChatPath("sweet-final"))
	if err != nil {
		t.Fatalf("finalized turn was not persisted: %v", err)
	}
	var saved sweetSavedChat
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.SessionID != "sweet-session-final" || len(saved.Msgs) != 1 || saved.Msgs[0].Text != "最终回答" {
		t.Fatalf("saved chat = %+v", saved)
	}
	restored := newSweetAppPane(w, "sweet-final", dir)
	if len(restored.sweet.msgs) != 1 || restored.sweet.msgs[0].Text != "最终回答" {
		t.Fatalf("restored transcript = %+v", restored.sweet.msgs)
	}
}

// A legacy layout saved with "sweetApp": true and no command (or command:null)
// must restore as a native app pane and not start Pi just because it is hidden.
func TestLegacySweetAppLayoutWithoutCommandRestoresNative(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEXI_HOME", home)
	dir := t.TempDir()
	state := workspaceState{
		SelectedSession: "s-sweet",
		Projects: []savedProject{{
			ID: "p1", Dir: dir,
			Sessions: []savedSession{{
				ID: "s-sweet",
				Root: savedNode{Type: "leaf", Pane: &savedPane{
					ID:               "sweet-legacy",
					WorkingDirectory: dir,
					SweetApp:         true,
				}},
			}},
		}},
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "workspace.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	w.restoreOrCreate()
	var p *pane
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if ps := s.Root.panes(); len(ps) == 1 && ps[0].ID == "sweet-legacy" {
				p = ps[0]
			}
		}
	}
	if p == nil {
		t.Fatal("legacy Sweet App pane was not restored")
	}
	if p.sweet == nil || p.dormant || len(p.command) != 0 || p.term != nil {
		t.Fatalf("restored legacy pane = %+v, want live native Sweet App", p)
	}
	if saved := p.saved(); !saved.SweetApp || len(saved.Command) != 0 {
		t.Fatalf("saved legacy pane = SweetApp:%v Command:%v", saved.SweetApp, saved.Command)
	}
	// A restored Sweet App pane with no running Pi is not started by the sleeper.
	w.SelectedSession = "another-session"
	base := time.Now()
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			s.lastActive = base
		}
	}
	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() + time.Minute))
	w.reclaimIdleMemory()
	if p.dormant || p.term != nil || p.sweet == nil {
		t.Fatalf("legacy restored Sweet App pane was slept while not running: %+v", p)
	}
}

// Empty launch commands must fail as errors, never panic in exec.Command.
func TestWakePaneWithMissingCommandFallsBackToLoginShell(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	p := &pane{
		ID: "corrupt", initialDir: t.TempDir(), conn: newPTYConn(), ws: w, dormant: true,
	}
	w.wakePane(p)
	defer p.close()
	if p.dormant || p.term == nil || p.cmd == nil || len(p.command) == 0 {
		t.Fatalf("wakePane did not fall back to a login shell: dormant=%v term=%v cmd=%v command=%v err=%v",
			p.dormant, p.term, p.cmd, p.command, p.wakeErr)
	}
	if err := (&pane{}).start(nil, t.TempDir()); err == nil {
		t.Fatal("pane.start accepted an empty argv")
	}
}

// A settled turn must be written with its busy flag cleared and no live
// turnText left behind, so a restart cannot restore an idle conversation as
// executing with a stop button that has no turn to abort.
func TestSweetAppSettledTurnPersistsIdleState(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	p := newSweetAppPane(w, "sweet-settled", dir)
	a := p.sweet
	a.sessionID = "sweet-session-settled"
	a.busy = true
	a.status = "running"
	a.turnStart = time.Now().Add(-time.Second)
	a.turnText = "最终回答"
	a.handle(piRecord{Type: "agent_settled"})

	raw, err := os.ReadFile(sweetChatPath("sweet-settled"))
	if err != nil {
		t.Fatalf("settled turn was not persisted: %v", err)
	}
	var saved sweetSavedChat
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Busy || saved.TurnText != "" || saved.Streaming != "" {
		t.Fatalf("settled save kept live state: busy=%v turnText=%q streaming=%q", saved.Busy, saved.TurnText, saved.Streaming)
	}
	if len(saved.Msgs) != 1 || saved.Msgs[0].Text != "最终回答" {
		t.Fatalf("saved finalized messages = %+v", saved.Msgs)
	}

	restored := newSweetAppPane(w, "sweet-settled", dir)
	if restored.sweet.busy || restored.sweet.turnText != "" || restored.sweet.streaming != "" {
		t.Fatalf("restored settled pane came back busy: busy=%v turnText=%q streaming=%q", restored.sweet.busy, restored.sweet.turnText, restored.sweet.streaming)
	}
}

// Old saves could carry a completed reply in msgs together with that same
// live turnText and Busy=true. Restoring one must clear the stale live turn
// state and write the healed state back to disk.
func TestSweetSavedChatHealsFinalizedBusyState(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	id := "sweet-poisoned"
	path := sweetChatPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	poisoned := sweetSavedChat{
		SessionID: "sweet-session-poisoned",
		Msgs: []paneMessage{
			{FromUser: true, Agent: agentSweet, Text: "改完发布"},
			{Agent: agentSweet, Text: "已经发布完成"},
		},
		Busy:     true,
		TurnText: "已经发布完成",
	}
	data, err := json.Marshal(poisoned)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	restored := newSweetAppPane(w, id, t.TempDir())
	a := restored.sweet
	if a.busy || a.turnText != "" || a.streaming != "" || a.stream.Text != "" {
		t.Fatalf("poisoned save restored as busy: busy=%v turnText=%q streaming=%q stream=%q", a.busy, a.turnText, a.streaming, a.stream.Text)
	}
	if len(a.msgs) != 2 || a.msgs[1].Text != "已经发布完成" {
		t.Fatalf("poisoned save lost its transcript: %+v", a.msgs)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var healed sweetSavedChat
	if err := json.Unmarshal(raw, &healed); err != nil {
		t.Fatal(err)
	}
	if healed.Busy || healed.TurnText != "" || healed.Streaming != "" {
		t.Fatalf("healed save still carries live state: busy=%v turnText=%q streaming=%q", healed.Busy, healed.TurnText, healed.Streaming)
	}
}
