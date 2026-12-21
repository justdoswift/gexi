package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHiddenIdleSessionSleepsAndKeepsResumeCommand(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	hidden := &pane{
		ID:               "hidden",
		command:          []string{"/bin/zsh", "-l"},
		restoreCommand:   []string{"/bin/zsh", "-l"},
		baseRestore:      []string{"/bin/zsh", "-l"},
		lastAgentRestore: []string{"claude", "--resume", "abc"},
		sawAgent:         true,
		initialDir:       t.TempDir(),
		conn:             newPTYConn(),
		ws:               w,
	}
	shown := &pane{ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	hiddenSession := &session{ID: "s-hidden", Root: leaf(hidden), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	w.sleepIdleSessions(base.Add(idleSessionSleepAfter))
	if !hidden.dormant || hidden.term != nil || hidden.cmd != nil || hidden.ptmx != nil {
		t.Fatalf("hidden idle session did not sleep: %+v", hidden)
	}
	if got := strings.Join(hidden.command, " "); got != "claude --resume abc" {
		t.Fatalf("sleeping pane command = %q, want the resume command", got)
	}
	if got := strings.Join(hidden.lastAgentRestore, " "); got != "claude --resume abc" {
		t.Fatalf("resume command was lost: %q", got)
	}
	if hidden.initialDir == "" {
		t.Fatal("sleeping pane forgot its directory")
	}
	if shown.dormant {
		t.Fatal("the selected session was put to sleep")
	}
}

func TestWorkingOrBusySessionDoesNotSleep(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	p := &pane{
		ID: "p", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
		agent:    &agentDetection{Kind: agentClaude},
		activity: &agentActivity{State: activityWorking},
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}}
	now := base.Add(idleSessionSleepAfter + time.Minute)
	w.sleepIdleSessions(now)
	if p.dormant {
		t.Fatal("a working agent session was put to sleep")
	}
	if !s.lastActive.Equal(now) {
		t.Fatalf("working session lastActive = %v, want reset to %v", s.lastActive, now)
	}
}

func TestRecentHiddenSessionDoesNotSleepUntilIdlePeriodPasses(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	p := &pane{ID: "p", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	s := &session{ID: "s", Root: leaf(p), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}}
	w.SelectedSession = "other"
	w.sleepIdleSessions(base.Add(idleSessionSleepAfter - time.Second))
	if p.dormant {
		t.Fatal("session slept before the idle period passed")
	}
	w.sleepIdleSessions(base.Add(idleSessionSleepAfter))
	if !p.dormant {
		t.Fatal("session did not sleep after the idle period passed")
	}
}

func TestWakingSleepingPaneContinuesWithResumeCommand(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	dir := t.TempDir()
	resume := []string{"/bin/sh", "-c", "printf '%s\n' \"$@\" > resumed.txt", "sh", "--resume", "abc"}
	p := &pane{
		ID: "p", command: []string{"/bin/sh", "-l"}, restoreCommand: []string{"/bin/sh", "-l"},
		baseRestore: []string{"/bin/sh", "-l"}, lastAgentRestore: resume,
		initialDir: dir, conn: newPTYConn(), ws: w, sawAgent: true,
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now().Add(-idleSessionSleepAfter - time.Minute)}
	w.Projects = []*project{{ID: "pr", Dir: dir, Sessions: []*session{s}}}
	w.SelectedSession = "other"
	w.sleepIdleSessions(time.Now())
	if !p.dormant || strings.Join(p.command, "\x00") != strings.Join(resume, "\x00") {
		t.Fatalf("pane did not sleep with resume command: dormant=%v command=%q", p.dormant, p.command)
	}
	w.wakePane(p)
	defer p.close()
	if p.dormant || p.term == nil || p.cmd == nil {
		t.Fatalf("wakePane did not restart the pane: dormant=%v term=%v cmd=%v err=%v", p.dormant, p.term, p.cmd, p.wakeErr)
	}
	path := filepath.Join(dir, "resumed.txt")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "--resume\nabc") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, _ := os.ReadFile(path)
	t.Fatalf("woken pane did not run its resume command; resumed.txt = %q", string(b))
}
