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
		lastAgentRestore: []string{"sweet-bolt", "--session", "abc"},
		sawAgent:         true,
		agent:            &agentDetection{Kind: agentSweetBolt, SessionID: "abc"},
		initialDir:       t.TempDir(),
		conn:             newPTYConn(),
		ws:               w,
	}
	shown := &pane{ID: "shown", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	hiddenSession := &session{ID: "s-hidden", Root: leaf(hidden), lastActive: base}
	shownSession := &session{ID: "s-shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, shownSession}}}
	w.SelectedSession = "s-shown"

	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter()))
	if !hidden.dormant || hidden.term != nil || hidden.cmd != nil || hidden.ptmx != nil {
		t.Fatalf("hidden idle session did not sleep: %+v", hidden)
	}
	if got := strings.Join(hidden.command, " "); got != "sweet-bolt --session abc" {
		t.Fatalf("sleeping pane command = %q, want the resume command", got)
	}
	if got := strings.Join(hidden.lastAgentRestore, " "); got != "sweet-bolt --session abc" {
		t.Fatalf("resume command was lost: %q", got)
	}
	if hidden.initialDir == "" {
		t.Fatal("sleeping pane forgot its directory")
	}
	if shown.dormant {
		t.Fatal("the selected session was put to sleep")
	}
	if got := hiddenSession.agent(); got == nil || got.Kind != agentSweetBolt {
		t.Fatalf("sleeping session lost its agent icon: %+v", got)
	}
}

func TestWorkingOrBusySessionDoesNotSleep(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	p := &pane{
		ID: "p", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
		agent:    &agentDetection{Kind: agentSweetBolt},
		activity: &agentActivity{State: activityWorking},
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}}
	now := base.Add(w.idleSessionSleepAfter() + time.Minute)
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
	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter() - time.Second))
	if p.dormant {
		t.Fatal("session slept before the idle period passed")
	}
	w.sleepIdleSessions(base.Add(w.idleSessionSleepAfter()))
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
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now().Add(-w.idleSessionSleepAfter() - time.Minute)}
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

func TestIdleSessionSleepUsesSettingsAndDefaultsToOneMinute(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	if got := w.idleSessionSleepAfter(); got != time.Minute {
		t.Fatalf("default sleep after = %v, want 1 minute", got)
	}
	w.settings.IdleSessionSleepMinutes = 15
	if got := w.idleSessionSleepAfter(); got != 15*time.Minute {
		t.Fatalf("configured sleep after = %v, want 15 minutes", got)
	}
	base := time.Now()
	p := &pane{ID: "p", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	s := &session{ID: "s", Root: leaf(p), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}}
	w.SelectedSession = "other"
	w.sleepIdleSessions(base.Add(5 * time.Minute))
	if p.dormant {
		t.Fatal("session slept before the configured 15 minutes")
	}
	w.sleepIdleSessions(base.Add(15 * time.Minute))
	if !p.dormant {
		t.Fatal("session did not sleep at the configured 15 minutes")
	}
}

func TestIdleSessionSleepSettingDefaultsAndClamps(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	if err := os.MkdirAll(supportDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := defaultSettings().idleSessionSleepMinutes(); got != 1 {
		t.Fatalf("default setting = %d, want 1", got)
	}
	for _, tc := range []struct {
		saved string
		want  int
	}{
		{`{}`, 1},
		{`{"idleSessionSleepMinutes":15}`, 15},
		{`{"idleSessionSleepMinutes":999}`, 1},
		{`{"idleSessionSleepMinutes":0}`, 1},
	} {
		if err := os.WriteFile(settingsPath(), []byte(tc.saved), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings().idleSessionSleepMinutes(); got != tc.want {
			t.Errorf("loadSettings(%s) = %d, want %d", tc.saved, got, tc.want)
		}
	}
}

func TestReclaimIdleMemorySleepsHiddenIdleImmediatelyAndSkipsBusy(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	base := time.Now()
	hidden := &pane{ID: "hidden", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	busyPane := &pane{
		ID: "busy", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"},
		initialDir: t.TempDir(), conn: newPTYConn(), ws: w,
		agent: &agentDetection{Kind: agentSweetBolt}, activity: &agentActivity{State: activityWorking},
	}
	shown := &pane{ID: "shown", command: []string{"/bin/zsh"}, restoreCommand: []string{"/bin/zsh"}, initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	hiddenSession := &session{ID: "hidden", Root: leaf(hidden), lastActive: base}
	busySession := &session{ID: "busy", Root: leaf(busyPane), lastActive: base}
	shownSession := &session{ID: "shown", Root: leaf(shown), lastActive: base}
	w.Projects = []*project{{ID: "pr", Dir: t.TempDir(), Sessions: []*session{hiddenSession, busySession, shownSession}}}
	w.SelectedSession = "shown"
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaimIdleMemory reported nothing reclaimed")
	}
	if !hidden.dormant {
		t.Fatal("hidden idle session was not reclaimed immediately")
	}
	if busyPane.dormant {
		t.Fatal("session with a working agent was reclaimed")
	}
	if shown.dormant {
		t.Fatal("selected session was reclaimed")
	}
	if w.reclaimIdleMemory() {
		t.Fatal("second reclaim should not sleep anything")
	}
}
