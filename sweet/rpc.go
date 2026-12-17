// Package sweet is gexi's own coding agent. It drives Pi's RPC mode: Pi owns
// the agent loop, tools, models, and sessions; sweet is the front end that
// speaks JSONL to `pi --mode rpc`.
package sweet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Version is sweet's own version, separate from the Pi it runs on.
const Version = "0.0.1"

// Config describes how to start the Pi process behind a Client.
type Config struct {
	Pi   string   // pi executable; "pi" when empty
	Args []string // extra arguments, such as --continue
	Dir  string   // working directory; the process's when empty
	Env  []string // environment; the process's when nil
}

// AssistantEvent is one content-block update inside a message_update event.
type AssistantEvent struct {
	Type         string `json:"type"`
	ContentIndex int    `json:"contentIndex,omitempty"`
	Delta        string `json:"delta,omitempty"`
	Content      string `json:"content,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// Usage is the token accounting for one assistant response.
type Usage struct {
	Input       int `json:"input"`
	Output      int `json:"output"`
	CacheRead   int `json:"cacheRead"`
	CacheWrite  int `json:"cacheWrite"`
	TotalTokens int `json:"totalTokens"`
}

// Record is one JSONL line from Pi: a command response, a session event, or
// an extension UI request. The protocol's families share a flat object, so
// the fields of all of them live here and only the matching ones are set.
type Record struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Command string          `json:"command,omitempty"`
	Success bool            `json:"success,omitempty"`
	Error   string          `json:"error,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`

	// message_update
	AssistantMessageEvent *AssistantEvent `json:"assistantMessageEvent,omitempty"`
	Usage                 *Usage          `json:"usage,omitempty"`
	// message_start, message_end, turn_end, agent_end; a string on an
	// extension UI request.
	Message json.RawMessage `json:"message,omitempty"`
	// tool_execution_start, tool_execution_update, tool_execution_end
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Args       json.RawMessage `json:"args,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	// agent_settled
	Aborted bool `json:"aborted,omitempty"`

	// extension_ui_request
	Method     string   `json:"method,omitempty"`
	Title      string   `json:"title,omitempty"`
	Options    []string `json:"options,omitempty"`
	NotifyType string   `json:"notifyType,omitempty"`
}

// UIText returns the string an extension UI request carries in its message
// field, which shares its name with a transcript message elsewhere.
func (r Record) UIText() string {
	var s string
	if len(r.Message) > 0 && json.Unmarshal(r.Message, &s) == nil {
		return s
	}
	return ""
}

// Client is one Pi RPC process. Commands go out as JSONL on stdin; responses,
// session events, and extension UI requests come back on stdout.
type Client struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	events chan Record

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan Record

	done   chan struct{}
	closed atomic.Bool
}

// Start launches `pi --mode rpc` and returns a connected client.
func Start(cfg Config) (*Client, error) {
	path := cfg.Pi
	if path == "" {
		path = "pi"
	}
	args := append([]string{"--mode", "rpc"}, cfg.Args...)
	cmd := exec.Command(path, args...)
	cmd.Dir = cfg.Dir
	cmd.Env = cfg.Env
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := newClient(stdin, stdout)
	c.cmd = cmd
	return c, nil
}

// newClient wires a client to an already-open stream. Start uses the pipes
// of a Pi process; tests use in-memory pipes with a fake Pi.
func newClient(in io.WriteCloser, out io.Reader) *Client {
	c := &Client{
		in:      in,
		events:  make(chan Record, 4096),
		pending: map[string]chan Record{},
		done:    make(chan struct{}),
	}
	go c.readLoop(out)
	return c
}

func (c *Client) readLoop(out io.Reader) {
	defer close(c.done)
	defer c.failPending()
	reader := bufio.NewReaderSize(out, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			if len(line) > 0 {
				c.handle(line)
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) handle(line []byte) {
	var rec Record
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	if rec.Type == "response" {
		c.pendingMu.Lock()
		ch, ok := c.pending[rec.ID]
		if ok {
			delete(c.pending, rec.ID)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- rec
			close(ch)
		}
		return
	}
	select {
	case c.events <- rec:
	case <-c.done:
	}
}

func (c *Client) failPending() {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = map[string]chan Record{}
	c.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

// Call sends one command and waits for the response carrying its id. Other
// commands may be in flight: responses are matched by id, not by order.
func (c *Client) Call(ctx context.Context, command map[string]any) (Record, error) {
	id := "sweet-" + strconv.FormatInt(c.nextID.Add(1), 10)
	payload := make(map[string]any, len(command)+1)
	for k, v := range command {
		payload[k] = v
	}
	payload["id"] = id
	line, err := json.Marshal(payload)
	if err != nil {
		return Record{}, err
	}
	ch := make(chan Record, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	c.writeMu.Lock()
	_, err = c.in.Write(append(line, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return Record{}, err
	}

	select {
	case rec, ok := <-ch:
		if !ok {
			return Record{}, errors.New("pi exited")
		}
		return rec, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return Record{}, ctx.Err()
	case <-c.done:
		return Record{}, errors.New("pi exited")
	}
}

// send writes one record without waiting for a response, for the extension
// UI sub-protocol whose answers are not commands.
func (c *Client) send(payload map[string]any) error {
	line, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.in.Write(append(line, '\n'))
	return err
}

// Prompt starts a run on a new user message.
func (c *Client) Prompt(ctx context.Context, text string) (Record, error) {
	return c.Call(ctx, map[string]any{"type": "prompt", "message": text})
}

// Steer queues a message for the running agent, delivered after the current
// assistant turn and its tool calls.
func (c *Client) Steer(ctx context.Context, text string) (Record, error) {
	return c.Call(ctx, map[string]any{"type": "steer", "message": text})
}

// Abort stops the current run and waits for Pi to become idle.
func (c *Client) Abort(ctx context.Context) (Record, error) {
	return c.Call(ctx, map[string]any{"type": "abort"})
}

// AnswerExtension replies to an extension UI dialog request.
func (c *Client) AnswerExtension(id string, response map[string]any) error {
	payload := make(map[string]any, len(response)+2)
	for k, v := range response {
		payload[k] = v
	}
	payload["type"] = "extension_ui_response"
	payload["id"] = id
	return c.send(payload)
}

// Events is the stream of session events and extension UI requests.
func (c *Client) Events() <-chan Record { return c.events }

// Done closes when Pi's stdout ends and the process is gone.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends Pi's stdin, which makes RPC mode exit, and waits for it. A Pi
// that does not exit within two seconds is killed.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.in.Close()
	if c.cmd == nil {
		<-c.done
		return nil
	}
	waited := make(chan error, 1)
	go func() { waited <- c.cmd.Wait() }()
	select {
	case err := <-waited:
		return err
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
		return <-waited
	}
}
