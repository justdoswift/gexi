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

// fakeDeepSeek is an OpenAI-compatible provider that records every request
// body and answers each one with a thinking block and a short final answer.
type fakeDeepSeek struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newFakeDeepSeek(t *testing.T) *fakeDeepSeek {
	t.Helper()
	f := &fakeDeepSeek{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any, usage map[string]any) {
			chunk := map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			if usage != nil {
				chunk["usage"] = usage
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		write(map[string]any{"role": "assistant", "reasoning_content": "Let me think about it."}, nil, nil)
		write(map[string]any{"content": "ok"}, nil, nil)
		write(map[string]any{}, "stop", map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15})
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDeepSeek) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

func writeFakeAgentDir(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	models := map[string]any{
		"providers": map[string]any{
			"probe": map[string]any{
				"api": "openai-completions", "apiKey": "test", "baseUrl": baseURL + "/v1",
				"models": []map[string]any{{
					"id": "deepseek-test", "name": "DeepSeek Test", "reasoning": true,
					"contextWindow": 100000, "maxTokens": 4096, "input": []string{"text"},
					"cost":             map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
					"thinkingLevelMap": map[string]any{"off": "none", "low": "low", "high": "high", "max": "max"},
				}},
			},
		},
	}
	data, _ := json.Marshal(models)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestDeepSeekExtensionStripsReasoningAndCapsEffort runs a real Pi against a
// fake provider twice: with the harness, the second request must have no
// reasoning_content on the previous assistant message and reasoning_effort
// capped at high; without it, Pi echoes the reasoning and sends max. This is
// the regression check for the DeepSeek reasoning-loop extension.
func TestDeepSeekExtensionStripsReasoningAndCapsEffort(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())

	run := func(withHarness bool) []map[string]any {
		t.Helper()
		fake := newFakeDeepSeek(t)
		agentDir := writeFakeAgentDir(t, fake.srv.URL)
		args := []string{"--no-session"}
		if withHarness {
			args = append(HarnessArgs(), args...)
		}
		env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
		client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: env})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
			t.Fatalf("set_model: %v %+v", err, resp)
		}
		if resp, err := client.Call(ctx, map[string]any{"type": "set_thinking_level", "level": "max"}); err != nil || !resp.Success {
			t.Fatalf("set_thinking_level: %v %+v", err, resp)
		}
		settle := func(text string) {
			t.Helper()
			resp, err := client.Prompt(ctx, text)
			if err != nil || !resp.Success {
				t.Fatalf("prompt: %v %+v", err, resp)
			}
			for {
				select {
				case ev := <-client.Events():
					if ev.Type == "agent_settled" {
						return
					}
				case <-ctx.Done():
					t.Fatal("timed out waiting for agent_settled")
				}
			}
		}
		settle("first")
		settle("second")
		return fake.requests()
	}

	assistantOf := func(req map[string]any) map[string]any {
		msgs, _ := req["messages"].([]any)
		for _, m := range msgs {
			msg, _ := m.(map[string]any)
			if msg["role"] == "assistant" {
				return msg
			}
		}
		return nil
	}

	withHarness := run(true)
	if len(withHarness) < 2 {
		t.Fatalf("with harness: %d requests, want at least 2", len(withHarness))
	}
	if got := withHarness[0]["reasoning_effort"]; got != "high" {
		t.Errorf("with harness: first request effort = %v, want high (capped from max)", got)
	}
	if got := withHarness[1]["reasoning_effort"]; got != "high" {
		t.Errorf("with harness: second request effort = %v, want high", got)
	}
	if msg := assistantOf(withHarness[1]); msg == nil {
		t.Fatal("with harness: second request has no assistant message")
	} else {
		for _, field := range []string{"reasoning_content", "reasoning", "reasoning_text"} {
			if v, ok := msg[field]; ok {
				t.Errorf("with harness: assistant %s = %v, want stripped", field, v)
			}
		}
	}

	without := run(false)
	if len(without) < 2 {
		t.Fatalf("without harness: %d requests, want at least 2", len(without))
	}
	if got := without[1]["reasoning_effort"]; got != "max" {
		t.Errorf("without harness: second request effort = %v, want max", got)
	}
	if msg := assistantOf(without[1]); msg == nil {
		t.Fatal("without harness: second request has no assistant message")
	} else if v, ok := msg["reasoning_content"].(string); !ok || v == "" {
		t.Errorf("without harness: assistant reasoning_content = %v, want Pi's echoed reasoning", msg["reasoning_content"])
	}
}
