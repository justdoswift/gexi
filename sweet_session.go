package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// sweetSavedChat is the transcript and Pi session pointer persisted for a
// Sweet App pane, so sleep and app restarts resume the same conversation.
type sweetSavedChat struct {
	SessionID     string               `json:"sessionId,omitempty"`
	SessionFile   string               `json:"sessionFile,omitempty"`
	Msgs          []paneMessage        `json:"msgs,omitempty"`
	Checklist     []sweetChecklistItem `json:"checklist,omitempty"`
	ChecklistOpen bool                 `json:"checklistOpen,omitempty"`
	Subagents     []sweetSubagentCall  `json:"subagents,omitempty"`
	SubagentsOpen bool                 `json:"subagentsOpen,omitempty"`
	AgentSeq      int64                `json:"agentSeq,omitempty"`
	AgentEpoch    string               `json:"agentEpoch,omitempty"`
	// Mid-turn state, saved together with AgentSeq so a pane restored
	// while a turn is running resumes exactly where the sequence left off.
	Streaming string `json:"streaming,omitempty"`
	TurnText  string `json:"turnText,omitempty"`
	Busy      bool   `json:"busy,omitempty"`
	// SteerMsgs are user messages queued into a running turn. They are
	// displayed below the live reply and must survive a sleep or restart
	// even before message_start commits them to Msgs.
	SteerMsgs []paneMessage `json:"steerMsgs,omitempty"`
}

func sweetChatPath(id string) string {
	return filepath.Join(supportDir(), "sweet", id+".json")
}

func sweetSessionIDValid(id string) bool {
	if id == "" {
		return false
	}
	alnum := func(c byte) bool {
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	if !alnum(id[0]) || !alnum(id[len(id)-1]) {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(alnum(c) || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func sweetPaneFileSafe(id string) bool {
	id = strings.TrimSpace(id)
	return id != "" && !strings.ContainsAny(id, "/\\")
}

func readSweetSavedChat(path string) (sweetSavedChat, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return sweetSavedChat{}, false
	}
	var saved sweetSavedChat
	if json.Unmarshal(data, &saved) != nil {
		return sweetSavedChat{}, false
	}
	return saved, true
}

func (a *sweetApp) applySavedChat(saved sweetSavedChat) {
	if sweetSessionIDValid(saved.SessionID) {
		a.sessionID = saved.SessionID
	}
	if strings.TrimSpace(saved.SessionFile) != "" {
		a.sessionFile = strings.TrimSpace(saved.SessionFile)
	}
	if len(saved.Msgs) > 0 && len(a.msgs) == 0 {
		a.msgs = saved.Msgs
		a.toEnd = true
		for i := len(a.msgs) - 1; i >= 0; i-- {
			if m := a.msgs[i].SweetMeta; m != nil && m.SpeedOK && m.Speed > 0 {
				a.speed = m.Speed
				a.speedOK = true
				break
			}
		}
	}
	if len(saved.SteerMsgs) > 0 && len(a.steerMsgs) == 0 {
		a.steerMsgs = saved.SteerMsgs
		a.toEnd = true
	}
	a.checklist = saved.Checklist
	a.checklistOpen = saved.ChecklistOpen
	a.subagentCalls = saved.Subagents
	a.subagentsOpen = saved.SubagentsOpen
	if saved.AgentSeq > 0 {
		a.agentSeq = saved.AgentSeq
	}
	if saved.AgentEpoch != "" {
		a.agentEpoch = saved.AgentEpoch
	}
	healedFinalized := sweetSavedTurnFinalized(saved)
	if healedFinalized {
		a.clearTurn()
		a.busy = false
	} else {
		if saved.Streaming != "" || saved.TurnText != "" {
			a.streaming = saved.Streaming
			a.turnText = saved.TurnText
			a.stream = paneMessage{Agent: agentSweet, Text: sweetAppendTurnText(a.turnText, a.streaming)}
			if saved.Streaming != "" {
				a.stream.At = time.Now()
			}
		}
		a.busy = saved.Busy
	}
	a.expireRestoredSubagents()
	if healedFinalized {
		a.saveHistory()
	}
}

// sweetSavedTurnFinalized recognizes the old save ordering that wrote the
// completed reply to msgs while still carrying its live turnText and busy
// flag. Without this, a restart restores an idle completed session as busy
// and its stop button has no running Pi turn to abort.
func sweetSavedTurnFinalized(saved sweetSavedChat) bool {
	if !saved.Busy || saved.Streaming != "" {
		return false
	}
	turn := strings.TrimSpace(saved.TurnText)
	if turn == "" {
		return false
	}
	for i := len(saved.Msgs) - 1; i >= 0; i-- {
		m := &saved.Msgs[i]
		if m.FromUser || m.Notice {
			continue
		}
		return m.Agent == agentSweet && strings.TrimSpace(m.Text) == turn
	}
	return false
}

func (a *sweetApp) loadHistory() {
	if a == nil || !a.persist || a.pane == nil || !sweetPaneFileSafe(a.pane.ID) {
		return
	}
	id := strings.TrimSpace(a.pane.ID)
	path := sweetChatPath(id)
	// Headless renderers and tests have no window event loop: load in place.
	// With a real window the JSON parse runs off the UI thread; the pane can
	// paint its frame while a big transcript comes in, and Pi waits for it so
	// the saved session pointer is applied before start().
	if w := a.ws; w != nil && w.win != nil {
		a.historyLoading = true
		go func() {
			saved, ok := readSweetSavedChat(path)
			w.onMain(func() {
				if a.pane == nil || strings.TrimSpace(a.pane.ID) != id {
					return
				}
				a.historyLoading = false
				if ok {
					a.applySavedChat(saved)
				}
				w.invalidate()
			})
		}()
		return
	}
	if saved, ok := readSweetSavedChat(path); ok {
		a.applySavedChat(saved)
	}
}

func (a *sweetApp) saveHistory() {
	if a == nil || !a.persist || a.pane == nil || !sweetPaneFileSafe(a.pane.ID) || a.historyLoading {
		return
	}
	path := sweetChatPath(strings.TrimSpace(a.pane.ID))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.Marshal(sweetSavedChat{
		SessionID:     a.sessionID,
		SessionFile:   a.sessionFile,
		Msgs:          a.msgs,
		Checklist:     a.checklist,
		ChecklistOpen: a.checklistOpen,
		Subagents:     a.subagentCalls,
		SubagentsOpen: a.subagentsOpen,
		AgentSeq:      a.agentSeq,
		AgentEpoch:    a.agentEpoch,
		Streaming:     a.streaming,
		TurnText:      a.turnText,
		Busy:          a.busy,
		SteerMsgs:     a.steerMsgs,
	})
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// running reports whether the pane owns a live (or starting) Pi RPC process.
func (a *sweetApp) running() bool {
	return a != nil && (a.started || a.starting || a.rpc != nil)
}

// releaseMarkdownCaches drops parsed markdown while keeping the message text,
// so a sleeping pane frees the ASTs and reparses them lazily when shown again.
func (a *sweetApp) releaseMarkdownCaches() {
	if a == nil {
		return
	}
	for i := range a.msgs {
		a.msgs[i].clearCachedDocs()
	}
	a.stream.clearCachedDocs()
}

// stop detaches and closes the current Pi process and invalidates callbacks
// from it. The transcript and session pointer stay for the next start.
func (a *sweetApp) stop() {
	if a == nil {
		return
	}
	a.gen++
	rpc := a.rpc
	a.rpc = nil
	a.starting = false
	a.started = false
	a.exited = false
	a.busy = false
	a.status = ""
	a.streaming = ""
	a.turnText = ""
	a.turnAnswerStart = 0
	a.stream = paneMessage{Agent: agentSweet}
	a.toolStarts = nil
	a.turnStart = time.Time{}
	a.errText = ""
	if a.pane != nil {
		a.pane.clearSubagents()
	}
	if rpc != nil {
		go func() { _ = rpc.Close() }()
	}
}

// sleep saves the conversation, releases parsed caches and closes Pi while
// leaving the pane's messages ready to paint on wake.
func (a *sweetApp) sleep() {
	if a == nil {
		return
	}
	a.saveHistory()
	a.releaseMarkdownCaches()
	a.stop()
}
