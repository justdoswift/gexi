package main

import (
	"slices"
	"testing"
)

func TestStaleAgentScanDoesNotDowngradeSweet(t *testing.T) {
	isolateSweet(t)
	sweetResume := shellCommand("sweet-bolt --session 01a2976d-60bd-7099-ae08-6a3f7fc09002")
	p := &pane{
		ID: "p", command: []string{"/bin/zsh", "-l"},
		restoreCommand: sweetResume, baseRestore: []string{"/bin/zsh", "-l"},
		lastAgentRestore: sweetResume,
		conn:             newPTYConn(),
		agent: &agentDetection{
			Kind: agentSweetBolt, SessionID: "01a2976d-60bd-7099-ae08-6a3f7fc09002", Resume: sweetResume,
		},
	}
	launch := p.launchID.Load()
	stale := &agentDetection{Kind: agentSweetBolt, Resume: shellCommand("sweet-bolt --continue")}
	p.dormant = true
	p.launchID.Add(1)
	if p.applyAgentScan(stale, launch) {
		t.Fatal("a scan from the slept launch was applied")
	}
	if p.agent == nil || p.agent.Kind != agentSweetBolt {
		t.Fatalf("agent after stale scan = %+v, want sweet-bolt", p.agent)
	}
	if got := p.savedCommand(); !slices.Equal(got, sweetResume) {
		t.Fatalf("saved command after stale scan = %v, want Sweet resume", got)
	}
	p.dormant = false
	p.closing = true
	if p.applyAgentScan(stale, launch) {
		t.Fatal("a scan from before closing was applied")
	}
	p.closing = false
	now := &agentDetection{Kind: agentSweetBolt, SessionID: "new-session", Resume: shellCommand("sweet-bolt --session new-session")}
	if !p.applyAgentScan(now, p.launchID.Load()) {
		t.Fatal("a current-launch scan was rejected")
	}
	if p.agent == nil || p.agent.Kind != agentSweetBolt {
		t.Fatalf("agent after current scan = %+v, want sweet-bolt", p.agent)
	}
}
