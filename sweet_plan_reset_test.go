package main

import "testing"

// TestSweetAppNewPromptClearsPreviousPlan makes sure a new user prompt never
// leaves the previous turn's plan chip or expanded panel behind.
func TestSweetAppNewPromptClearsPreviousPlan(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	p := newSweetAppPane(w, "sweet-plan-reset", t.TempDir())
	a := p.sweet
	a.started = true
	a.rpc = &piClient{}
	a.checklist = []sweetChecklistItem{
		{Text: "旧步骤一", Status: "completed"},
		{Text: "旧步骤二", Status: "in_progress"},
	}
	a.checklistOpen = true
	// Keep the prompt waiting behind compaction so submit exercises its
	// synchronous reset without launching an RPC call.
	a.compacting = true
	a.submit("下一轮问题")

	if len(a.checklist) != 0 {
		t.Fatalf("old plan was not cleared on submit: %+v", a.checklist)
	}
	if a.checklistOpen {
		t.Fatal("old plan stayed expanded after submit")
	}
	if a.pendingPrompt == nil || a.pendingPrompt.text != "下一轮问题" {
		t.Fatalf("new prompt was not queued: %+v", a.pendingPrompt)
	}
}
