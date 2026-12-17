package sweet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// toolFakeProvider answers the first request with a tool call to ego_browser
// and every later request with a short final answer, recording the bodies.
type toolFakeProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newToolFakeProvider(t *testing.T) *toolFakeProvider {
	t.Helper()
	f := &toolFakeProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		n := len(f.bodies)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any) {
			chunk := map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if n == 1 {
			write(map[string]any{
				"role": "assistant",
				"tool_calls": []map[string]any{{
					"index": 0, "id": "call_ego_1", "type": "function",
					"function": map[string]any{"name": "ego_browser", "arguments": `{"script":"console.log('hi')"}`},
				}},
			}, nil)
			write(map[string]any{}, "tool_calls")
		} else {
			write(map[string]any{"role": "assistant", "content": "done"}, nil)
			write(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *toolFakeProvider) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

func toolNames(req map[string]any) []string {
	var names []string
	tools, _ := req["tools"].([]any)
	for _, t := range tools {
		m, _ := t.(map[string]any)
		if fn, ok := m["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok {
				names = append(names, name)
			}
		}
		if name, ok := m["name"].(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func systemText(req map[string]any) string {
	msgs, _ := req["messages"].([]any)
	var b strings.Builder
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		if msg["role"] == "system" {
			switch c := msg["content"].(type) {
			case string:
				b.WriteString(c)
			case []any:
				for _, part := range c {
					if p, ok := part.(map[string]any); ok {
						if t, ok := p["text"].(string); ok {
							b.WriteString(t)
						}
					}
				}
			}
		}
	}
	return b.String()
}

// TestHarnessBrowserAndComputerTools checks the two capability extensions
// in a real Pi: ego_browser is declared to the model and runs through the
// ego-browser CLI, and Cua Driver's MCP server is registered as a codemode
// namespace without touching the user's mcp.json.
func TestHarnessBrowserAndComputerTools(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())

	fake := newToolFakeProvider(t)
	agentDir := writeFakeAgentDir(t, fake.srv.URL)

	// A fake ego-browser on PATH proves the tool reaches the CLI and passes
	// the script through.
	binDir := t.TempDir()
	fakeEgo := filepath.Join(binDir, "ego-browser")
	if err := os.WriteFile(fakeEgo, []byte("#!/bin/sh\necho \"fake-ego ran: $3\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"PI_CODING_AGENT_DIR="+agentDir,
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)

	args := append(HarnessArgs(), "--no-session")
	client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	// Let the MCP server register before the first prompt builds its system prompt.
	time.Sleep(1500 * time.Millisecond)
	if resp, err := client.Prompt(ctx, "run the browser tool"); err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				goto settled
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
settled:
	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	names := toolNames(reqs[0])
	hasEgo := false
	for _, n := range names {
		if n == "ego_browser" {
			hasEgo = true
		}
	}
	if !hasEgo {
		t.Fatalf("first request tools = %v, want ego_browser among them", names)
	}
	hasCua := map[string]bool{}
	for _, n := range names {
		if strings.HasPrefix(n, "mcp__cua_driver__") {
			hasCua[n] = true
		}
	}
	for _, want := range []string{"mcp__cua_driver__list_windows", "mcp__cua_driver__get_window_state", "mcp__cua_driver__click", "mcp__cua_driver__type_text", "mcp__cua_driver__press_key", "mcp__cua_driver__run_steps"} {
		if !hasCua[want] {
			t.Errorf("first request tools do not declare %s directly: %v", want, names)
		}
	}
	if sys := systemText(reqs[0]); !strings.Contains(sys, "cua_driver") {
		t.Errorf("system prompt does not mention the cua_driver MCP namespace:\n%s", sys[:min(len(sys), 2000)])
	}
	// The second request carries the tool result from the fake ego-browser.
	foundResult := false
	msgs, _ := reqs[1]["messages"].([]any)
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		if msg["role"] != "tool" {
			continue
		}
		content := fmt.Sprint(msg["content"])
		if strings.Contains(content, "fake-ego ran: console.log('hi')") {
			foundResult = true
		}
	}
	if !foundResult {
		t.Fatalf("tool result from ego_browser was not sent back to the model:\n%v", msgs)
	}
}
