package main

import (
	"slices"
	"testing"
)

// TestStaleAgentScanDoesNotDowngradeSweet: reclaim puts a Sweet pane to sleep
// while a process scan is still running off the main thread. By the time that
// scan answers, Sweet has exited and only its Pi child is left in the group;
// the stale answer must not overwrite the pane's agent or its resume command.
func TestStaleAgentScanDoesNotDowngradeSweet(t *testing.T) {
	sweetResume := shellCommand("sweet --session 01a2976d-60bd-7099-ae08-6a3f7fc09002")
	p := &pane{
		ID: "p", command: []string{"/bin/zsh", "-l"},
		restoreCommand: sweetResume, baseRestore: []string{"/bin/zsh", "-l"},
		lastAgentRestore: sweetResume,
		conn:             newPTYConn(),
		agent: &agentDetection{
			Kind: agentSweet, SessionID: "01a2976d-60bd-7099-ae08-6a3f7fc09002", Resume: sweetResume,
		},
	}
	launch := p.launchID.Load()
	piStale := &agentDetection{Kind: agentPi, Resume: shellCommand("pi --session /tmp/x.jsonl")}

	// Reclaim: the pane sleeps and its launch generation moves on.
	p.dormant = true
	p.launchID.Add(1)

	if p.applyAgentScan(piStale, launch) {
		t.Fatal("a scan from the slept launch was applied")
	}
	if p.agent == nil || p.agent.Kind != agentSweet {
		t.Fatalf("agent after stale scan = %+v, want Sweet", p.agent)
	}
	if got := p.savedCommand(); !slices.Equal(got, sweetResume) {
		t.Fatalf("saved command after stale scan = %v, want Sweet resume", got)
	}
	// The same stale answer is ignored while a pane is closing as well.
	p.dormant = false
	p.closing = true
	if p.applyAgentScan(piStale, launch) {
		t.Fatal("a scan from before closing was applied")
	}
	// A current-launch scan that sees only the Pi child must not downgrade
	// an already Sweet pane; the Pi child outliving Sweet is not a new Pi.
	p.closing = false
	piNow := &agentDetection{Kind: agentPi, Resume: shellCommand("pi --session /tmp/new.jsonl")}
	if p.applyAgentScan(piNow, p.launchID.Load()) {
		t.Fatal("a current-launch Pi child scan replaced Sweet")
	}
	if p.agent == nil || p.agent.Kind != agentSweet {
		t.Fatalf("agent after current Pi child scan = %+v, want Sweet", p.agent)
	}
	if got := p.savedCommand(); !slices.Equal(got, sweetResume) {
		t.Fatalf("saved command after Pi child scan = %v, want Sweet resume", got)
	}
	// A pane that really is running Pi still detects Pi normally.
	q := &pane{
		ID: "q", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		baseRestore: []string{"/bin/zsh", "-l"}, conn: newPTYConn(),
	}
	if !q.applyAgentScan(piNow, q.launchID.Load()) {
		t.Fatal("a fresh Pi pane did not detect Pi")
	}
	if q.agent == nil || q.agent.Kind != agentPi {
		t.Fatalf("agent on fresh Pi pane = %+v, want Pi", q.agent)
	}
}
