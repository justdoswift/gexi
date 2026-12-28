package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPiClientRoundTrip drives the RPC client against a fake pi process that
// speaks the same JSONL protocol: get_state answers with the model, a prompt
// streams a delta and settles. It touches no real Pi, model or user files.
func TestPiClientRoundTrip(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_BOLT_PI", "")
	t.Setenv("HOME", t.TempDir())

	script := filepath.Join(t.TempDir(), "fake-pi")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | tr ',' '\n' | grep '"id"' | cut -d'"' -f4)
  case "$line" in
    *'"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"model":{"name":"Fake Model","contextWindow":200000}}}\n' "$id" ;;
    *'"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_start","message":{"role":"assistant"}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"你好"}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"你好"}]}}\n'
      printf '{"type":"agent_settled"}\n' ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_BOLT_PI", script)

	client, err := startPiClient(t.TempDir(), "sweet-roundtrip", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil || !resp.Success {
		t.Fatalf("get_state: %+v, %v", resp, err)
	}
	if !strings.Contains(string(resp.Data), "Fake Model") || !strings.Contains(string(resp.Data), "200000") {
		t.Fatalf("get_state data = %s", resp.Data)
	}
	if _, err := client.Prompt(ctx, "hi"); err != nil {
		t.Fatal(err)
	}
	var delta strings.Builder
	sawSettled := false
	timeout := time.After(5 * time.Second)
	for !sawSettled {
		select {
		case rec := <-client.Events():
			switch rec.Type {
			case "message_update":
				if rec.AssistantMessageEvent != nil {
					delta.WriteString(rec.AssistantMessageEvent.Delta)
				}
			case "agent_settled":
				sawSettled = true
			}
		case <-timeout:
			t.Fatalf("no agent_settled; delta=%q", delta.String())
		}
	}
	if delta.String() != "你好" {
		t.Fatalf("delta = %q", delta.String())
	}
}

func TestPiClientHandleDropsMessageUpdateSnapshot(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	c := &piClient{events: make(chan piRecord, 4), done: make(chan struct{})}
	c.handle([]byte(`{"type":"message_update","message":{"role":"assistant","content":[{"type":"text","text":"累计正文"}]},"assistantMessageEvent":{"type":"text_delta","delta":"后续","partial":{"role":"assistant","content":[{"type":"text","text":"累计正文后续"}]}}}`))
	update := <-c.events
	if len(update.Message) != 0 {
		t.Fatalf("message_update kept full message snapshot: %s", update.Message)
	}
	if update.AssistantMessageEvent == nil || update.AssistantMessageEvent.Delta != "后续" {
		t.Fatalf("delta = %+v, want 后续", update.AssistantMessageEvent)
	}
	for _, typ := range []string{"message_start", "message_end"} {
		c.handle([]byte(`{"type":"` + typ + `","message":{"role":"assistant","content":[{"type":"text","text":"最终正文"}]}}`))
		rec := <-c.events
		if len(rec.Message) == 0 || !strings.Contains(string(rec.Message), "最终正文") {
			t.Fatalf("%s lost full message: %s", typ, rec.Message)
		}
	}
}

// TestStartPiClientSessionArgs checks that a pane resumes by explicit session
// file when it exists, else by the stable session id.
func TestStartPiClientSessionArgs(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_BOLT_PI", "")
	t.Setenv("HOME", t.TempDir())

	script := filepath.Join(t.TempDir(), "fake-pi")
	body := `#!/bin/sh
printf '%s\n' "$@" > "$SWEET_PI_ARGS_FILE"
cat >/dev/null
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_BOLT_PI", script)

	argsFile := filepath.Join(t.TempDir(), "args-id")
	t.Setenv("SWEET_PI_ARGS_FILE", argsFile)
	c, err := startPiClient(t.TempDir(), "sweet-session-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "--session-id\nsweet-session-1\n") {
		t.Fatalf("startPiClient args = %q, want --session-id", data)
	}
	if strings.Contains(string(data), "--session\n") {
		t.Fatalf("startPiClient passed --session unexpectedly: %q", data)
	}

	sessionFile := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(sessionFile, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	argsFile2 := filepath.Join(t.TempDir(), "args-file")
	t.Setenv("SWEET_PI_ARGS_FILE", argsFile2)
	c2, err := startPiClient(t.TempDir(), "sweet-session-1", sessionFile, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = c2.Close()
	data, err = os.ReadFile(argsFile2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "--session\n"+sessionFile+"\n") {
		t.Fatalf("startPiClient args = %q, want --session file", data)
	}
	if strings.Contains(string(data), "--session-id") {
		t.Fatalf("startPiClient passed both session flags: %q", data)
	}
}
