package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A small JSONL client for `pi --mode rpc`, the same protocol Sweet's own
// TUI speaks. It lives here instead of importing the Sweet module: Sweet's
// go.mod pins a newer mygo than Gexi builds against, and a module requirement
// would lift Gexi's mygo with it. The protocol is a handful of commands and
// events, so the native Sweet App pane drives Pi directly.

type piAssistantEvent struct {
	Type         string `json:"type"`
	ContentIndex int    `json:"contentIndex,omitempty"`
	Delta        string `json:"delta,omitempty"`
	Content      string `json:"content,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	Reason       string `json:"reason,omitempty"`

	// seq is set on events delivered by agentd; zero for a direct child.
	seq int64
}

type piUsage struct {
	Input       int  `json:"input"`
	Output      int  `json:"output"`
	CacheRead   int  `json:"cacheRead"`
	CacheWrite  int  `json:"cacheWrite"`
	Reasoning   *int `json:"reasoning,omitempty"`
	TotalTokens int  `json:"totalTokens"`
}

type piRecord struct {
	// at is when the record arrived from Pi, not when the UI thread handled
	// it: streaming speed needs arrival timestamps even if the main queue lags.
	at time.Time

	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Command string          `json:"command,omitempty"`
	Success bool            `json:"success,omitempty"`
	Error   string          `json:"error,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`

	AssistantMessageEvent *piAssistantEvent `json:"assistantMessageEvent,omitempty"`
	Usage                 *piUsage          `json:"usage,omitempty"`
	Message               json.RawMessage   `json:"message,omitempty"`
	ToolCallID            string            `json:"toolCallId,omitempty"`
	ParentToolCallID      string            `json:"parentToolCallId,omitempty"`
	ToolName              string            `json:"toolName,omitempty"`
	Args                  json.RawMessage   `json:"args,omitempty"`
	PartialResult         json.RawMessage   `json:"partialResult,omitempty"`
	Result                json.RawMessage   `json:"result,omitempty"`
	DurationMs            int64             `json:"durationMs,omitempty"`
	IsError               bool              `json:"isError,omitempty"`
	Aborted               bool              `json:"aborted,omitempty"`
	WillRetry             bool              `json:"willRetry,omitempty"`
	ErrorMessage          string            `json:"errorMessage,omitempty"`
	Reason                string            `json:"reason,omitempty"`

	// seq is set on events delivered by agentd; zero for a direct child.
	seq int64

	Method     string   `json:"method,omitempty"`
	Title      string   `json:"title,omitempty"`
	Text       string   `json:"text,omitempty"`
	Options    []string `json:"options,omitempty"`
	NotifyType string   `json:"notifyType,omitempty"`
}

// uiText is the message an extension UI request carries in its message
// field, which is a plain string there and an object on other events.
func (r piRecord) uiText() string {
	var s string
	if len(r.Message) > 0 && json.Unmarshal(r.Message, &s) == nil {
		return s
	}
	return ""
}

type piClient struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	events chan piRecord

	// daemon mode: the Pi process lives in agentd and this client holds a
	// subscription socket instead of the child's pipes.
	daemonConn       net.Conn
	daemonKey        string
	daemonEpoch      string
	daemonPid        int
	daemonGap        bool
	daemonIdleAttach bool
	daemonSeq        atomic.Int64

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan piRecord

	done   chan struct{}
	closed atomic.Bool

	stderr *boundedBuffer
}

// boundedBuffer keeps the last few kilobytes a child wrote to stderr, so an
// exit can say why instead of only that it happened.
type boundedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	if b.buf.Len() > 4096 {
		s := b.buf.String()
		b.buf.Reset()
		b.buf.WriteString(s[len(s)-2048:])
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// sweetAppPiPath is the Pi executable beside the installed Sweet, the one an
// installed Sweet launches, or pi on PATH.
func sweetAppPiPath() string {
	if p := strings.TrimSpace(os.Getenv("SWEET_PI")); p != "" {
		return p
	}
	if sweet := sweetExecutable(); sweet != "sweet" {
		candidate := filepath.Join(filepath.Dir(sweet), "pi")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return "pi"
}

// sweetHarnessFiles are the extensions Sweet embeds and passes to Pi. Only
// files the installed harness wrote are loaded; anything else in the folder
// is someone's experiment and stays out of a fresh session.
var sweetHarnessFiles = []string{
	"computer-use.ts",
	"deepseek-reasoning.ts",
	"ego-browser.ts",
	"fusion.ts",
	"open-artifacts.ts",
	"plan-f.ts",
	"session-tree.ts",
	"subagents.ts",
	"sweet-checklist.ts",
	"sweet-codemode-timeout.ts",
	"sweet-harness.ts",
	"sweet-identity.ts",
	"sweet-problem-solving.ts",
	"sweet-progress.ts",
	"sweet-tools.ts",
}

// sweetCuaDriverOnPath reports whether Pi will find cua-driver with the PATH
// startPiClient gives it. Sweet's computer-use extension registers that MCP
// server unconditionally, so loading it on a machine without cua-driver only
// produces an MCP attention error.
func cuaDriverOnPath(path string) bool {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "cua-driver")
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

func sweetCuaDriverOnPath() bool {
	path := os.Getenv("PATH")
	for _, kv := range withInteractivePath(cleanEnvironment(os.Environ())) {
		if strings.HasPrefix(kv, "PATH=") {
			path = kv[len("PATH="):]
			break
		}
	}
	return cuaDriverOnPath(path)
}

// sweetHarnessArgs loads the Sweet harness extensions Pi can find on disk.
func sweetHarnessArgs() []string {
	dir := strings.TrimSpace(os.Getenv("SWEET_HARNESS_DIR"))
	if dir != "" {
		dir = filepath.Join(dir, "extensions")
	} else {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(base, "sweet", "harness", "extensions")
	}
	var args []string
	for _, name := range sweetHarnessFiles {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			if name == "computer-use.ts" && !sweetCuaDriverOnPath() {
				continue
			}
			args = append(args, "-e", path)
		}
	}
	return args
}

// startPiClient launches `pi --mode rpc` with Sweet's harness extensions in
// dir and returns a connected client.
func startPiClient(dir, sessionID, sessionFile, paneID string) (*piClient, error) {
	args := append([]string{"--mode", "rpc"}, sweetHarnessArgs()...)
	if sessionFile = strings.TrimSpace(sessionFile); sessionFile != "" {
		if info, err := os.Stat(sessionFile); err == nil && !info.IsDir() {
			args = append(args, "--session", sessionFile)
		} else if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
			args = append(args, "--session-id", sessionID)
		}
	} else if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		args = append(args, "--session-id", sessionID)
	}
	cmd := exec.Command(sweetAppPiPath(), args...)
	cmd.Dir = dir
	cmd.Env = append(withInteractivePath(cleanEnvironment(os.Environ())),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)
	cmd.Env = append(cmd.Env, gexiPiEnv(paneID)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &boundedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := newPiClient(stdin, stdout)
	c.cmd = cmd
	c.stderr = stderr
	return c, nil
}

// newPiClient wires a client to an already-open stream; tests use pipes.
func newPiClient(in io.WriteCloser, out io.Reader) *piClient {
	c := &piClient{
		in:      in,
		events:  make(chan piRecord, 4096),
		pending: map[string]chan piRecord{},
		done:    make(chan struct{}),
	}
	go c.readLoop(out)
	return c
}

func (c *piClient) readLoop(out io.Reader) {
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

func (c *piClient) handle(line []byte) {
	var rec piRecord
	if err := json.Unmarshal(line, &rec); err != nil {
		return
	}
	rec.at = time.Now()
	// Pi repeats the whole accumulated message (and assistantMessageEvent.
	// partial, already ignored by piAssistantEvent) on every streaming update.
	// Sweet App only consumes the delta, so drop that snapshot before agentd
	// caches or forwards it; message_start/message_end keep their full message.
	if rec.Type == "message_update" {
		rec.Message = nil
	}
	c.dispatch(rec)
}

func (c *piClient) dispatch(rec piRecord) {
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

func (c *piClient) failPending() {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = map[string]chan piRecord{}
	c.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

// Call sends one command and waits for the response carrying its id.
func (c *piClient) Call(ctx context.Context, command map[string]any) (piRecord, error) {
	id := "gexi-sweet-" + strconv.FormatInt(c.nextID.Add(1), 10)
	payload := make(map[string]any, len(command)+1)
	for k, v := range command {
		payload[k] = v
	}
	payload["id"] = id
	line, err := json.Marshal(payload)
	if err != nil {
		return piRecord{}, err
	}
	ch := make(chan piRecord, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	if c.daemonConn != nil {
		err = c.writeDaemonFrame("cmd", id, payload)
	} else {
		c.writeMu.Lock()
		_, err = c.in.Write(append(line, '\n'))
		c.writeMu.Unlock()
	}
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return piRecord{}, err
	}

	select {
	case rec, ok := <-ch:
		if !ok {
			return piRecord{}, errors.New("pi exited")
		}
		return rec, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return piRecord{}, ctx.Err()
	case <-c.done:
		return piRecord{}, errors.New("pi exited")
	}
}

func (c *piClient) writeDaemonFrame(kind, id string, payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	f := agentdFrame{Type: kind, Key: c.daemonKey, ID: id, Payload: raw}
	line, err := json.Marshal(f)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.daemonConn.Write(line)
	return err
}

func (c *piClient) send(payload map[string]any) error {
	if c.daemonConn != nil {
		return c.writeDaemonFrame("send", "", payload)
	}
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
func (c *piClient) Prompt(ctx context.Context, text string) (piRecord, error) {
	return c.Call(ctx, map[string]any{"type": "prompt", "message": text})
}

// Abort stops the current run and waits for Pi to become idle.
func (c *piClient) Abort(ctx context.Context) (piRecord, error) {
	return c.Call(ctx, map[string]any{"type": "abort"})
}

// AnswerExtension replies to an extension UI request. The native pane has no
// dialog for one yet, so a blocking request is cancelled rather than left
// hanging.
func (c *piClient) AnswerExtension(id string, response map[string]any) error {
	payload := make(map[string]any, len(response)+2)
	for k, v := range response {
		payload[k] = v
	}
	payload["type"] = "extension_ui_response"
	payload["id"] = id
	return c.send(payload)
}

// pid is the running Pi child's process id, or 0 when not started.
func (c *piClient) pid() int {
	if c == nil {
		return 0
	}
	if c.daemonConn != nil {
		return c.daemonPid
	}
	if c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

// Epoch identifies the daemon instance that owns the session; it changes
// when agentd restarts and no older events can be replayed.
func (c *piClient) Epoch() string {
	if c == nil {
		return ""
	}
	return c.daemonEpoch
}

// LastSeq is the last daemon event sequence this client has processed.
func (c *piClient) LastSeq() int64 {
	if c == nil {
		return 0
	}
	return c.daemonSeq.Load()
}

// Gap reports that the daemon could not replay the events since the saved
// sequence, so the UI must rebuild from state rather than apply increments.
func (c *piClient) Gap() bool {
	if c == nil {
		return false
	}
	return c.daemonGap
}

// IdleCaughtUp reports that agentd attached at exactly the saved sequence
// with no replay pending and its Pi session is idle. A stale busy flag in
// the saved chat then has no turn event coming to clear it.
func (c *piClient) IdleCaughtUp() bool {
	if c == nil {
		return false
	}
	return c.daemonIdleAttach
}

func (c *piClient) Events() <-chan piRecord { return c.events }
func (c *piClient) Done() <-chan struct{}   { return c.done }

// Close detaches a daemon-backed client without stopping Pi, or ends a
// direct child's stdin so RPC mode exits, killing it if it lingers.
func (c *piClient) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	if c.daemonConn != nil {
		c.writeMu.Lock()
		_, _ = c.daemonConn.Write([]byte("{\"type\":\"detach\"}\n"))
		c.writeMu.Unlock()
		return c.daemonConn.Close()
	}
	_ = c.in.Close()
	if c.cmd == nil {
		return nil
	}
	waited := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(waited) }()
	select {
	case <-waited:
		return nil
	case <-time.After(2 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-waited
		return nil
	}
}

// Terminate ends the session for good: a daemon-backed session's Pi process
// is closed by agentd; a direct child is closed as Close does.
func (c *piClient) Terminate() error {
	if c == nil {
		return nil
	}
	if c.daemonConn == nil {
		return c.Close()
	}
	if c.closed.Swap(true) {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"type": "close", "key": c.daemonKey})
	c.writeMu.Lock()
	_, _ = c.daemonConn.Write(append(raw, '\n'))
	c.writeMu.Unlock()
	return c.daemonConn.Close()
}

func (c *piClient) stderrText() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}
