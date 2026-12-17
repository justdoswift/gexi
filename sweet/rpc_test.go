package sweet

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// fakePi is a Pi that speaks the protocol over pipes: it reads commands and
// hands each one to reply, which writes whatever records it wants back.
type fakePi struct {
	t    *testing.T
	c    *Client
	inR  *io.PipeReader
	outW *io.PipeWriter
}

func newFakePi(t *testing.T, reply func(p *fakePi, cmd map[string]any)) *fakePi {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &fakePi{t: t, inR: inR, outW: outW}
	p.c = newClient(inW, outR)
	go func() {
		reader := bufio.NewReader(inR)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				var cmd map[string]any
				if json.Unmarshal(line, &cmd) == nil {
					reply(p, cmd)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outW.Close()
	})
	return p
}

func (p *fakePi) write(v any) {
	p.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.outW.Write(append(data, '\n')); err != nil {
		p.t.Fatal(err)
	}
}

func nextEvent(t *testing.T, c *Client) Record {
	t.Helper()
	select {
	case ev := <-c.Events():
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for an event")
		return Record{}
	}
}

func TestClientPromptStreamsEvents(t *testing.T) {
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		switch cmd["type"] {
		case "prompt":
			id, _ := cmd["id"].(string)
			// The response comes first, then the run's events.
			p.write(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true,
				"data": map[string]any{"disposition": "started"}})
			p.write(map[string]any{"type": "message_update",
				"assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "Hi"}})
			p.write(map[string]any{"type": "agent_settled", "aborted": false})
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := p.c.Prompt(ctx, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Success || resp.Command != "prompt" {
		t.Fatalf("response = %+v", resp)
	}
	ev := nextEvent(t, p.c)
	if ev.Type != "message_update" || ev.AssistantMessageEvent == nil || ev.AssistantMessageEvent.Delta != "Hi" {
		t.Fatalf("first event = %+v", ev)
	}
	if ev := nextEvent(t, p.c); ev.Type != "agent_settled" {
		t.Fatalf("second event = %+v", ev)
	}
}

// Responses carry the id of the command they answer, so two commands in
// flight at once each get their own answer even when Pi answers out of order.
func TestClientMatchesResponsesByID(t *testing.T) {
	stateID := make(chan string, 1)
	var state, abort string
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case "get_state":
			state = id
			stateID <- id
		case "abort":
			abort = id
		}
		if state == "" || abort == "" {
			return
		}
		// Answer the second command first, then the first.
		p.write(map[string]any{"id": abort, "type": "response", "command": "abort", "success": true})
		p.write(map[string]any{"id": state, "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "s-1"}})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	first := make(chan Record, 1)
	go func() {
		rec, _ := p.c.Call(ctx, map[string]any{"type": "get_state"})
		first <- rec
	}()
	<-stateID
	second, err := p.c.Call(ctx, map[string]any{"type": "abort"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Command != "abort" {
		t.Fatalf("second call got %+v", second)
	}
	rec := <-first
	if rec.Command != "get_state" || !strings.Contains(string(rec.Data), "s-1") {
		t.Fatalf("first call got %+v", rec)
	}
}

func TestClientExtensionUIRequest(t *testing.T) {
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		switch cmd["type"] {
		case "prompt":
			id, _ := cmd["id"].(string)
			p.write(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true})
			p.write(map[string]any{"type": "extension_ui_request", "id": "ui-1", "method": "confirm",
				"title": "Run this?", "message": "rm -rf tmp"})
		case "extension_ui_response":
			p.write(map[string]any{"type": "agent_settled"})
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := p.c.Prompt(ctx, "go"); err != nil {
		t.Fatal(err)
	}
	ev := nextEvent(t, p.c)
	if ev.Type != "extension_ui_request" || ev.Method != "confirm" || ev.ID != "ui-1" || ev.UIText() != "rm -rf tmp" {
		t.Fatalf("event = %+v (text %q)", ev, ev.UIText())
	}
	if err := p.c.AnswerExtension(ev.ID, map[string]any{"cancelled": true}); err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, p.c); ev.Type != "agent_settled" {
		t.Fatalf("after answer = %+v", ev)
	}
}

// When Pi's stdout ends, a command still waiting for its response returns
// instead of hanging forever.
func TestClientEndsWaitingCallWhenPiExits(t *testing.T) {
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.c.Prompt(ctx, "hello")
		done <- err
	}()
	_ = p.outW.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("call succeeded after pi exited")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call hung after pi exited")
	}
	select {
	case <-p.c.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done never closed")
	}
}
