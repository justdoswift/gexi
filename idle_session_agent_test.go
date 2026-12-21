package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// startInteractivePane starts a pane running an interactive shell (no rc
// files) so a typed command becomes a foreground job with its own process
// group, as the pane of this bug did after it was restored.
func startInteractivePane(t *testing.T, w *workspace, id string) *pane {
	t.Helper()
	dir := t.TempDir()
	p := &pane{
		ID: id, initialDir: dir, ws: w, conn: newPTYConn(), dormant: true,
		command:        []string{"/bin/zsh", "-f", "-i"},
		restoreCommand: []string{"/bin/zsh", "-f", "-i"},
		baseRestore:    []string{"/bin/zsh", "-f", "-i"},
	}
	w.wakePane(p)
	if p.dormant || p.ptmx == nil || p.cmd == nil || p.cmd.Process == nil {
		t.Fatalf("interactive pane did not start: dormant=%v err=%v", p.dormant, p.wakeErr)
	}
	t.Cleanup(func() {
		p.closing = true
		p.close()
	})
	return p
}

func waitForegroundJob(t *testing.T, p *pane) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fg := p.foregroundGroup(); fg != 0 && fg != p.cmd.Process.Pid {
			return fg
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("typed command never became its own foreground group (fg=%d shell=%d)", p.foregroundGroup(), p.cmd.Process.Pid)
	return 0
}

// TestIdleSleepAllowsAgentInOwnForegroundGroup covers a pane restored into an
// interactive shell: the agent runs as a foreground job in its own process
// group, idle at its prompt. Manual and automatic reclaim must not mistake
// that group for a foreground command and leave the session awake forever.
func TestIdleSleepAllowsAgentInOwnForegroundGroup(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	p := startInteractivePane(t, w, "interactive-agent")
	// A binary named like the agent kind, so kindOf identifies the job.
	fake := filepath.Join(t.TempDir(), "sweet")
	if err := os.Symlink("/bin/sleep", fake); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ptmx.Write([]byte(fake + " 30\n")); err != nil {
		t.Fatal(err)
	}
	fg := waitForegroundJob(t, p)
	if kind := foregroundAgentKind(fg); kind != agentSweet {
		t.Fatalf("foreground group kind = %q, want sweet", kind)
	}
	p.agent = &agentDetection{Kind: agentSweet}
	p.activity = &agentActivity{State: activityIdle, Kind: "turn.end"}
	if p.busyForSleep() {
		t.Fatal("an idle agent in its own foreground group is still treated as busy")
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	w.Projects = []*project{{ID: "pr", Dir: p.initialDir, Sessions: []*session{s}}}
	w.SelectedSession = "other"
	if !w.reclaimIdleMemory() {
		t.Fatal("reclaim did not put the idle agent session to sleep")
	}
	if !p.dormant {
		t.Fatal("pane stayed awake after reclaim")
	}
}

// TestIdleSleepKeepsForeignForegroundCommandBusy is the other side: a plain
// command the user is running in the shell still stops reclaim.
func TestIdleSleepKeepsForeignForegroundCommandBusy(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{InstanceID: "test", settings: defaultSettings()}
	p := startInteractivePane(t, w, "interactive-command")
	if _, err := p.ptmx.Write([]byte("sleep 30\n")); err != nil {
		t.Fatal(err)
	}
	waitForegroundJob(t, p)
	p.agent = &agentDetection{Kind: agentSweet}
	p.activity = &agentActivity{State: activityIdle, Kind: "turn.end"}
	if !p.busyForSleep() {
		t.Fatal("a foreign foreground command was treated as idle")
	}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	w.Projects = []*project{{ID: "pr", Dir: p.initialDir, Sessions: []*session{s}}}
	w.SelectedSession = "other"
	if w.reclaimIdleMemory() {
		t.Fatal("reclaim slept a pane with a foreground command")
	}
	if p.dormant {
		t.Fatal("pane with a foreground command went dormant")
	}
}
