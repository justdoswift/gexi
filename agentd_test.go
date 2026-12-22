package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startTestAgentd serves the daemon on a short temp socket in-process. Nothing
// touches the real support directory: GEXI_HOME and the socket are per-test.
func startTestAgentd(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "gexi-agentd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := newAgentdServer()
	go func() { _ = srv.serve(ln) }()
	t.Cleanup(func() { _ = ln.Close() })
	t.Setenv("GEXI_AGENTD_SOCKET", sock)
	return sock
}

// writeFakePi writes an RPC-speaking fake Pi. On a prompt it streams "A",
// waits long enough for the client to detach mid-turn, then streams "B" and
// settles, so a reconnecting client must receive both later events.
func writeFakePi(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-pi")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | tr ',' '\n' | grep '"id"' | head -1 | cut -d'"' -f4)
  case "$line" in
    *'"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"model":{"name":"Fake Model","contextWindow":200000}}}\n' "$id" ;;
    *'"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_start","message":{"role":"assistant"}}\n'
      printf '{"type":"message_update","message":{"role":"assistant","content":[{"type":"text","text":"A"}]},"assistantMessageEvent":{"type":"text_delta","delta":"A"}}\n'
      sleep 0.4
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"B"}}\n'
      printf '{"type":"agent_settled"}\n' ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func nextAgentdEvent(t *testing.T, c *piClient, timeout time.Duration, match func(piRecord) bool) piRecord {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case rec := <-c.Events():
			if match(rec) {
				return rec
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event")
		}
	}
}

// TestAgentdDetachReplayKeepsPiAlive drives the sidecar across a mid-stream
// client disconnect: Pi keeps running, and the next attach replays the missed
// events from the saved sequence while the process id stays the same.
func TestAgentdDetachReplayKeepsPiAlive(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PI", writeFakePi(t))
	startTestAgentd(t)

	dir := t.TempDir()
	c1, err := attachAgentdPiClient(dir, "pane-1", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	pid1 := c1.pid()
	if pid1 == 0 {
		t.Fatal("attached client has no pi pid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c1.Prompt(ctx, "hi"); err != nil {
		t.Fatal(err)
	}
	first := nextAgentdEvent(t, c1, 5*time.Second, func(r piRecord) bool {
		return r.Type == "message_update" && r.AssistantMessageEvent != nil && r.AssistantMessageEvent.Delta == "A"
	})
	if first.seq == 0 {
		t.Fatal("daemon event has no sequence")
	}
	if len(first.Message) != 0 {
		t.Fatalf("daemon forwarded full message_update snapshot: %s", first.Message)
	}
	epoch := c1.Epoch()
	lastSeq := first.seq
	// Detach mid-turn: this must not stop Pi in the daemon.
	if err := c1.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)

	c2, err := attachAgentdPiClient(dir, "pane-1", "", "", lastSeq, epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if c2.Gap() {
		t.Fatal("unexpected gap on same-epoch resume")
	}
	if c2.pid() != pid1 {
		t.Fatalf("reconnect started a new pi: %d -> %d", pid1, c2.pid())
	}
	b := nextAgentdEvent(t, c2, 5*time.Second, func(r piRecord) bool {
		return r.Type == "message_update" && r.AssistantMessageEvent != nil && r.AssistantMessageEvent.Delta == "B"
	})
	if b.seq <= lastSeq {
		t.Fatalf("replayed event seq = %d, want > %d", b.seq, lastSeq)
	}
	settled := nextAgentdEvent(t, c2, 5*time.Second, func(r piRecord) bool { return r.Type == "agent_settled" })
	if settled.seq <= b.seq {
		t.Fatalf("settled seq = %d, want > %d", settled.seq, b.seq)
	}
	// The Pi process answers new RPC calls after the reattach.
	if resp, err := c2.Call(ctx, map[string]any{"type": "get_state"}); err != nil || !resp.Success {
		t.Fatalf("get_state after reattach: %+v, %v", resp, err)
	}
}

// TestAgentdEpochMismatchReportsGap checks that a saved sequence from a dead
// daemon instance is never replayed as if it belonged to the new one.
func TestAgentdEpochMismatchReportsGap(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PI", writeFakePi(t))
	startTestAgentd(t)

	dir := t.TempDir()
	c, err := attachAgentdPiClient(dir, "pane-gap", "", "", 100, "dead-epoch")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.Gap() {
		t.Fatal("epoch mismatch must report a gap")
	}
}

// TestAgentdTerminateRestartsSession verifies explicit close ends the Pi
// process and the next attach spawns a fresh one for the same key.
func TestAgentdTerminateRestartsSession(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PI", writeFakePi(t))
	startTestAgentd(t)

	dir := t.TempDir()
	c1, err := attachAgentdPiClient(dir, "pane-close", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	pid1 := c1.pid()
	if err := c1.Terminate(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	c2, err := attachAgentdPiClient(dir, "pane-close", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if c2.pid() == pid1 || c2.pid() == 0 {
		t.Fatalf("session not restarted: pid1=%d pid2=%d", pid1, c2.pid())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := c2.Call(ctx, map[string]any{"type": "get_state"}); err != nil || !resp.Success || !strings.Contains(string(resp.Data), "Fake Model") {
		t.Fatalf("get_state after restart: %+v, %v", resp, err)
	}
}

// TestSweetSavedChatCarriesAgentSeq checks the persisted sequence fields.
func TestSweetSavedChatCarriesAgentSeq(t *testing.T) {
	var a sweetApp
	a.applySavedChat(sweetSavedChat{AgentSeq: 42, AgentEpoch: "ep-1", Streaming: "A", TurnText: "T", Busy: true})
	if a.agentSeq != 42 || a.agentEpoch != "ep-1" || a.streaming != "A" || a.turnText != "T" || !a.busy {
		t.Fatalf("applySavedChat = (%d, %q, %q, %q, %v)", a.agentSeq, a.agentEpoch, a.streaming, a.turnText, a.busy)
	}
}

// TestAgentdAttachDifferentDirRestartsSession checks a Sweet App pane moved
// into a worktree does not keep the Pi process from its old checkout.
func TestAgentdAttachDifferentDirRestartsSession(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PI", writeFakePi(t))
	startTestAgentd(t)

	dir1, dir2 := t.TempDir(), t.TempDir()
	c1, err := attachAgentdPiClient(dir1, "pane-moved", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	pid1 := c1.pid()
	c2, err := attachAgentdPiClient(dir2, "pane-moved", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if c2.pid() == 0 || c2.pid() == pid1 {
		t.Fatalf("same key with a new folder reused old Pi: pid1=%d pid2=%d", pid1, c2.pid())
	}
}

// TestAgentdCaughtUpIdleAttach checks the attach state used to heal a stale
// saved busy flag: only a caught-up idle attach reports IdleCaughtUp.
func TestAgentdCaughtUpIdleAttach(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PI", writeFakePi(t))
	startTestAgentd(t)

	dir := t.TempDir()
	c1, err := attachAgentdPiClient(dir, "pane-idle", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	if !c1.IdleCaughtUp() {
		t.Fatal("fresh caught-up idle attach did not report IdleCaughtUp")
	}

	c2, err := attachAgentdPiClient(dir, "pane-idle", "", "", 5, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if !c2.Gap() || c2.IdleCaughtUp() {
		t.Fatalf("ahead-of-daemon attach: gap=%v idle=%v, want gap and not idle", c2.Gap(), c2.IdleCaughtUp())
	}
}
