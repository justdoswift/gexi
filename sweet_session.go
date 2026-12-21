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

func (a *sweetApp) loadHistory() {
	if a == nil || !a.persist || a.pane == nil || !sweetPaneFileSafe(a.pane.ID) {
		return
	}
	data, err := os.ReadFile(sweetChatPath(strings.TrimSpace(a.pane.ID)))
	if err != nil {
		return
	}
	var saved sweetSavedChat
	if json.Unmarshal(data, &saved) != nil {
		return
	}
	if sweetSessionIDValid(saved.SessionID) {
		a.sessionID = saved.SessionID
	}
	if strings.TrimSpace(saved.SessionFile) != "" {
		a.sessionFile = strings.TrimSpace(saved.SessionFile)
	}
	if len(saved.Msgs) > 0 && len(a.msgs) == 0 {
		a.msgs = saved.Msgs
		a.toEnd = true
	}
	a.checklist = saved.Checklist
	a.checklistOpen = saved.ChecklistOpen
	a.subagentCalls = saved.Subagents
	a.subagentsOpen = saved.SubagentsOpen
	a.expireRestoredSubagents()
}

func (a *sweetApp) saveHistory() {
	if a == nil || !a.persist || a.pane == nil || !sweetPaneFileSafe(a.pane.ID) {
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
		a.msgs[i].doc = nil
		a.msgs[i].source = nil
	}
	a.stream.doc = nil
	a.stream.source = nil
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
