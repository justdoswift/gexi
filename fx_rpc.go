package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// fxClient drives `fx acp` and presents the same command and event stream
// as piClient, so a Sweet App pane draws the same UI whichever runtime
// ("pi", "pi-rust" or "fx") the Agent setting selects. ACP's session/update
// notifications are translated into the records Sweet App already handles.

type fxJSONError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type fxEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *fxJSONError    `json:"error"`
}

type fxResponse struct {
	result json.RawMessage
	err    *fxJSONError
}

type fxConfigChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type fxConfigOption struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Category     string           `json:"category,omitempty"`
	Type         string           `json:"type,omitempty"`
	CurrentValue json.RawMessage  `json:"currentValue"`
	Options      []fxConfigChoice `json:"options"`
}

func (o fxConfigOption) current() string {
	var s string
	if len(o.CurrentValue) > 0 && json.Unmarshal(o.CurrentValue, &s) == nil {
		return s
	}
	return ""
}

type fxCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type fxHistoryEntry struct {
	Role string
	Text string
}

type fxReplayMessage struct {
	role string
	text strings.Builder
}

type fxToolState struct {
	name  string
	args  json.RawMessage
	start time.Time
}

type fxClient struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	events chan piRecord

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan fxResponse

	done   chan struct{}
	closed atomic.Bool

	stderr *boundedBuffer

	mu            sync.Mutex
	cwd           string
	sessionID     string
	sessionName   string
	configOptions []fxConfigOption
	modes         json.RawMessage
	commands      []fxCommand
	contextWindow int
	contextTokens int
	history       []fxHistoryEntry

	// replaying collects session/load's replayed chunks as plain transcript
	// messages instead of live streaming records.
	replaying bool
	replay    map[string]*fxReplayMessage
	replaySeq []string

	// suppress hides the output of Gexi's own slash commands (rename,
	// compact) so their chatter never lands in the conversation.
	suppress atomic.Bool

	// Streaming state, owned by the reader loop except where noted.
	curMsgID string
	curText  strings.Builder
	tools    map[string]fxToolState

	// Server-initiated requests (permission prompts) keyed by the id string
	// Sweet App answers through AnswerExtension.
	serverMu sync.Mutex
	serverID map[string]fxPermission
}

type fxPermission struct {
	rawID       json.RawMessage
	allowOption string
	options     []string
}

const (
	fxPlanToolCallID = "fx-plan"
)

func newFxClient(cwd string, in io.WriteCloser, out io.Reader, stderr *boundedBuffer, cmd *exec.Cmd) *fxClient {
	c := &fxClient{
		cmd:      cmd,
		cwd:      cwd,
		in:       in,
		events:   make(chan piRecord, 4096),
		pending:  map[string]chan fxResponse{},
		done:     make(chan struct{}),
		stderr:   stderr,
		tools:    map[string]fxToolState{},
		serverID: map[string]fxPermission{},
	}
	go c.readLoop(out)
	return c
}

// startFxClient launches `fx acp`, performs the ACP handshake and opens a new
// session or loads the given fx session id. The returned client is ready for
// the first RPC call.
func startFxClient(dir, resumeSession, paneID string) (*fxClient, error) {
	bin := fxExecutable()
	if bin == "" {
		return nil, errors.New("fx is not installed")
	}
	cmd := exec.Command(bin, "acp")
	cmd.Dir = dir
	cmd.Env = append(withInteractivePath(cleanEnvironment(os.Environ())),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)
	cmd.Env = append(cmd.Env, gexiPiEnv(paneID)...)
	// Gexi ships and upgrades its own fx; never let the bundled
	// experimental binary replace itself with a stable release.
	cmd.Env = append(cmd.Env, "FX_AUTO_UPGRADE=0")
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
	c := newFxClient(dir, stdin, stdout, stderr, cmd)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
	}); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("fx acp initialize: %w", err)
	}
	loaded := false
	if strings.TrimSpace(resumeSession) != "" {
		c.mu.Lock()
		c.replaying = true
		c.replay = map[string]*fxReplayMessage{}
		c.replaySeq = nil
		c.mu.Unlock()
		res, err := c.request(ctx, "session/load", map[string]any{
			"sessionId":  resumeSession,
			"cwd":        dir,
			"mcpServers": []any{},
		})
		if err == nil {
			c.mu.Lock()
			c.replaying = false
			c.sessionID = resumeSession
			c.applyConfigLocked(res)
			c.history = c.replayHistoryLocked()
			c.replay = nil
			c.replaySeq = nil
			c.mu.Unlock()
			loaded = true
		} else {
			c.mu.Lock()
			c.replaying = false
			c.replay = nil
			c.replaySeq = nil
			c.mu.Unlock()
		}
	}
	if !loaded {
		res, err := c.request(ctx, "session/new", map[string]any{
			"cwd":        dir,
			"mcpServers": []any{},
		})
		if err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("fx acp session/new: %w", err)
		}
		c.mu.Lock()
		c.applyConfigLocked(res)
		c.mu.Unlock()
	}
	return c, nil
}

type fxSessionResult struct {
	SessionID     string           `json:"sessionId"`
	ConfigOptions []fxConfigOption `json:"configOptions"`
	Modes         json.RawMessage  `json:"modes"`
}

// applyConfigLocked consumes a session/new, session/load or
// session/set_config_option result under c.mu.
func (c *fxClient) applyConfigLocked(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var res fxSessionResult
	if json.Unmarshal(raw, &res) != nil {
		return
	}
	if res.SessionID != "" {
		c.sessionID = res.SessionID
	}
	if res.ConfigOptions != nil {
		c.configOptions = res.ConfigOptions
	}
	if len(res.Modes) > 0 {
		c.modes = res.Modes
	}
}

func (c *fxClient) readLoop(out io.Reader) {
	defer close(c.done)
	defer c.failPending()
	reader := bufio.NewReaderSize(out, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSpace(line)
			if len(line) > 0 {
				c.handleLine(line)
			}
		}
		if err != nil {
			return
		}
	}
}

func fxIDString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func (c *fxClient) handleLine(line []byte) {
	var env fxEnvelope
	if json.Unmarshal(line, &env) != nil {
		return
	}
	switch {
	case env.Method != "" && len(env.ID) > 0 && string(bytes.TrimSpace(env.ID)) != "null":
		c.handleServerRequest(env.ID, env.Method, env.Params)
	case env.Method != "":
		if env.Method == "session/update" {
			c.handleUpdate(env.Params)
		}
	case len(env.ID) > 0:
		id := fxIDString(env.ID)
		c.pendingMu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- fxResponse{result: env.Result, err: env.Error}
			close(ch)
		}
	}
}

func (c *fxClient) failPending() {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = map[string]chan fxResponse{}
	c.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

func (c *fxClient) emit(recs ...piRecord) {
	for _, rec := range recs {
		rec.at = time.Now()
		select {
		case c.events <- rec:
		case <-c.done:
			return
		}
	}
}

// request sends one JSON-RPC request and waits for its matching response.
func (c *fxClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := "gexi-fx-" + strconv.FormatInt(c.nextID.Add(1), 10)
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	line, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	ch := make(chan fxResponse, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()
	c.writeMu.Lock()
	_, werr := c.in.Write(append(line, '\n'))
	c.writeMu.Unlock()
	if werr != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, werr
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, errors.New("fx exited")
		}
		if resp.err != nil {
			msg := resp.err.Message
			if msg == "" {
				msg = "fx request failed"
			}
			return nil, errors.New(msg)
		}
		return resp.result, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("fx exited")
	}
}

func (c *fxClient) notify(method string, params any) error {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		payload["params"] = params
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

func (c *fxClient) handleServerRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	key := fxIDString(rawID)
	switch method {
	case "session/request_permission":
		var p struct {
			ToolCall struct {
				Title string `json:"title"`
			} `json:"toolCall"`
			Options []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		_ = json.Unmarshal(params, &p)
		perm := fxPermission{rawID: append(json.RawMessage(nil), rawID...)}
		for _, o := range p.Options {
			perm.options = append(perm.options, o.Name)
			if perm.allowOption == "" && (strings.HasPrefix(o.Kind, "allow") || strings.EqualFold(o.Kind, "allow_once")) {
				perm.allowOption = o.OptionID
			}
		}
		c.serverMu.Lock()
		c.serverID[key] = perm
		c.serverMu.Unlock()
		// Sweet App has no permission dialog for an extension prompt, the
		// same way it cancels Pi's extension UI requests; a carrier with a
		// dialog answers through AnswerExtension.
		title := strings.TrimSpace(p.ToolCall.Title)
		if title == "" {
			title = "Allow this action?"
		}
		c.emit(piRecord{
			Type:    "extension_ui_request",
			ID:      key,
			Method:  "confirm",
			Title:   title,
			Options: perm.options,
		})
	default:
		// Client capabilities advertised no fs or terminal methods; refuse
		// anything else so fx does not wait forever.
		reply, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(rawID),
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		})
		c.writeMu.Lock()
		_, _ = c.in.Write(append(reply, '\n'))
		c.writeMu.Unlock()
	}
}

// AnswerExtension answers fx's permission request, which Sweet App handles
// like Pi's extension UI prompt by cancelling it; a carrier with a dialog
// (Sweet's terminal TUI) answers confirmed true to allow it.
func (c *fxClient) AnswerExtension(id string, response map[string]any) error {
	c.serverMu.Lock()
	perm, ok := c.serverID[id]
	if ok {
		delete(c.serverID, id)
	}
	c.serverMu.Unlock()
	if !ok {
		return nil
	}
	result := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	option := ""
	if opt, ok := response["optionId"].(string); ok && opt != "" {
		option = opt
	} else if confirmed, _ := response["confirmed"].(bool); confirmed {
		option = perm.allowOption
	}
	if option != "" {
		result = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": option}}
	}
	reply, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      perm.rawID,
		"result":  result,
	})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.in.Write(append(reply, '\n'))
	return err
}

// ---------- ACP session/update translation ----------

type fxUpdateBase struct {
	SessionUpdate string          `json:"sessionUpdate"`
	MessageID     string          `json:"messageId"`
	Content       json.RawMessage `json:"content"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	RawInput      json.RawMessage `json:"rawInput"`
	Used          int             `json:"used"`
	Size          int             `json:"size"`
	Entries       []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
	AvailableCommands []fxCommand `json:"availableCommands"`
	CommandResult     *struct {
		DurationMs int64 `json:"duration_ms"`
	} `json:"command_result"`
}

type fxContentChunk struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type fxToolContentPart struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type fxToolResult struct {
	Kind       string `json:"kind"`
	ExitCode   *int   `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out"`
}

func (c *fxClient) handleUpdate(params json.RawMessage) {
	var p struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil || len(p.Update) == 0 {
		return
	}
	var base fxUpdateBase
	if json.Unmarshal(p.Update, &base) != nil {
		return
	}
	c.mu.Lock()
	var recs []piRecord
	switch base.SessionUpdate {
	case "user_message_chunk":
		c.replayChunkLocked(base, p.Update, "user")
	case "agent_message_chunk":
		recs = c.textChunkLocked(base, p.Update, false)
	case "agent_thought_chunk":
		recs = c.textChunkLocked(base, p.Update, true)
	case "tool_call":
		recs = c.toolCallLocked(base)
	case "tool_call_update":
		recs = c.toolCallUpdateLocked(base)
	case "session_info_update":
		if title := strings.TrimSpace(base.Title); title != "" {
			c.sessionName = title
			if !c.replaying {
				recs = append(recs, piRecord{Type: "session_info_update", Title: title})
			}
		}
	case "usage_update":
		if base.Size > 0 {
			c.contextWindow = base.Size
		}
		if base.Used > 0 {
			c.contextTokens = base.Used
		}
		if !c.replaying {
			recs = append(recs, piRecord{Type: "usage_update", Used: base.Used, Size: base.Size})
		}
	case "available_commands_update":
		if len(base.AvailableCommands) > 0 {
			c.commands = base.AvailableCommands
		}
	case "plan":
		recs = c.planLocked(base)
	}
	c.mu.Unlock()
	c.emit(recs...)
}

func (c *fxClient) replayChunkLocked(base fxUpdateBase, raw json.RawMessage, role string) {
	if !c.replaying {
		return
	}
	var chunk fxContentChunk
	if json.Unmarshal(base.Content, &chunk) != nil || chunk.Type != "text" || chunk.Text == "" {
		return
	}
	key := base.MessageID
	if key == "" {
		key = role + ":" + strconv.Itoa(len(c.replaySeq))
	}
	m := c.replay[key]
	if m == nil {
		m = &fxReplayMessage{role: role}
		c.replay[key] = m
		c.replaySeq = append(c.replaySeq, key)
	}
	m.text.WriteString(chunk.Text)
}

func (c *fxClient) replayHistoryLocked() []fxHistoryEntry {
	out := make([]fxHistoryEntry, 0, len(c.replaySeq))
	for _, key := range c.replaySeq {
		m := c.replay[key]
		if m == nil {
			continue
		}
		text := strings.TrimSpace(m.text.String())
		if text == "" {
			continue
		}
		out = append(out, fxHistoryEntry{Role: m.role, Text: text})
	}
	return out
}

func (c *fxClient) textChunkLocked(base fxUpdateBase, raw json.RawMessage, thinking bool) []piRecord {
	var chunk fxContentChunk
	if json.Unmarshal(base.Content, &chunk) != nil || chunk.Type != "text" || chunk.Text == "" {
		return nil
	}
	if c.replaying {
		c.replayChunkLocked(base, raw, "assistant")
		return nil
	}
	if c.suppress.Load() {
		return nil
	}
	var recs []piRecord
	if c.curMsgID != base.MessageID {
		recs = append(recs, c.flushAssistantLocked("toolUse", true, nil)...)
		c.curMsgID = base.MessageID
		c.curText.Reset()
		recs = append(recs, piRecord{
			Type:    "message_start",
			Message: json.RawMessage(`{"role":"assistant"}`),
		})
	}
	if thinking {
		recs = append(recs, piRecord{
			Type:                  "message_update",
			AssistantMessageEvent: &piAssistantEvent{Type: "thinking_delta", Delta: chunk.Text},
		})
		return recs
	}
	c.curText.WriteString(chunk.Text)
	recs = append(recs, piRecord{
		Type:                  "message_update",
		AssistantMessageEvent: &piAssistantEvent{Type: "text_delta", Delta: chunk.Text},
	})
	return recs
}

// flushAssistantLocked ends the streaming assistant message as a pi
// message_end record, so Sweet App's step bookkeeping and finalisation work
// exactly as they do with pi.
func (c *fxClient) flushAssistantLocked(stopReason string, toolCall bool, usage *piUsage) []piRecord {
	if c.curMsgID == "" && c.curText.Len() == 0 && usage == nil {
		return nil
	}
	content := []map[string]any{}
	if text := c.curText.String(); text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	if toolCall {
		content = append(content, map[string]any{"type": "toolCall"})
	}
	msg := map[string]any{
		"role":       "assistant",
		"content":    content,
		"stopReason": stopReason,
	}
	if provider, model := c.modelLocked(); provider != "" {
		msg["provider"] = provider
		msg["model"] = model
	}
	if usage != nil {
		msg["usage"] = usage
	}
	data, _ := json.Marshal(msg)
	c.curMsgID = ""
	c.curText.Reset()
	return []piRecord{{Type: "message_end", Message: data}}
}

func (c *fxClient) toolName(base fxUpdateBase) string {
	if n := strings.TrimSpace(base.Name); n != "" {
		return n
	}
	if k := strings.TrimSpace(base.Kind); k != "" {
		return k
	}
	if t := strings.TrimSpace(base.Title); t != "" {
		return t
	}
	return "tool"
}

func (c *fxClient) toolCallLocked(base fxUpdateBase) []piRecord {
	if c.replaying || c.suppress.Load() {
		return nil
	}
	var recs []piRecord
	recs = append(recs, c.flushAssistantLocked("toolUse", true, nil)...)
	name := c.toolName(base)
	args := base.RawInput
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if c.tools == nil {
		c.tools = map[string]fxToolState{}
	}
	c.tools[base.ToolCallID] = fxToolState{name: name, args: args, start: time.Now()}
	recs = append(recs, piRecord{
		Type:       "tool_execution_start",
		ToolCallID: base.ToolCallID,
		ToolName:   name,
		Args:       args,
	})
	if base.Status == "completed" || base.Status == "failed" {
		recs = append(recs, c.finishToolLocked(base)...)
	}
	return recs
}

func (c *fxClient) toolCallUpdateLocked(base fxUpdateBase) []piRecord {
	if c.replaying || c.suppress.Load() {
		return nil
	}
	if base.Status != "completed" && base.Status != "failed" {
		return nil
	}
	return c.finishToolLocked(base)
}

func (c *fxClient) finishToolLocked(base fxUpdateBase) []piRecord {
	st, ok := c.tools[base.ToolCallID]
	delete(c.tools, base.ToolCallID)
	name := st.name
	if name == "" {
		name = c.toolName(base)
	}
	duration := int64(0)
	if base.CommandResult != nil && base.CommandResult.DurationMs > 0 {
		duration = base.CommandResult.DurationMs
	} else if ok && !st.start.IsZero() {
		duration = time.Since(st.start).Milliseconds()
	}
	text := fxToolContentText(base.Content)
	result, _ := json.Marshal(text)
	return []piRecord{{
		Type:       "tool_execution_end",
		ToolCallID: base.ToolCallID,
		ToolName:   name,
		Result:     result,
		IsError:    base.Status == "failed",
		DurationMs: duration,
	}}
}

func fxToolContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var parts []fxToolContentPart
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var texts []string
	for _, p := range parts {
		switch {
		case p.Type == "content" && p.Content.Type == "text":
			texts = append(texts, p.Content.Text)
		case p.Type == "text" && p.Text != "":
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "")
}

func (c *fxClient) planLocked(base fxUpdateBase) []piRecord {
	if c.replaying || c.suppress.Load() || len(base.Entries) == 0 {
		return nil
	}
	todos := make([]map[string]any, 0, len(base.Entries))
	for _, e := range base.Entries {
		text := strings.TrimSpace(e.Content)
		if text == "" {
			continue
		}
		status := e.Status
		if status != "in_progress" && status != "completed" {
			status = "pending"
		}
		todos = append(todos, map[string]any{"text": text, "status": status})
	}
	if len(todos) == 0 {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"todos": todos})
	return []piRecord{
		{Type: "tool_execution_start", ToolCallID: fxPlanToolCallID, ToolName: "checklist", Args: payload},
		{Type: "tool_execution_end", ToolCallID: fxPlanToolCallID, ToolName: "checklist", Result: payload},
	}
}

// ---------- RPC commands ----------

func (c *fxClient) currentOptionLocked(id string) *fxConfigOption {
	for i := range c.configOptions {
		if c.configOptions[i].ID == id {
			return &c.configOptions[i]
		}
	}
	return nil
}

func fxModelProvider(id string) string {
	if i := strings.IndexByte(id, '/'); i > 0 {
		return id[:i]
	}
	return ""
}

func (c *fxClient) modelLocked() (provider, model string) {
	if opt := c.currentOptionLocked("model"); opt != nil {
		model = opt.current()
	}
	if model != "" {
		provider = fxModelProvider(model)
	}
	if provider == "" {
		if opt := c.currentOptionLocked("provider"); opt != nil {
			provider = opt.current()
		}
	}
	return provider, model
}

func (c *fxClient) Call(ctx context.Context, command map[string]any) (piRecord, error) {
	typ, _ := command["type"].(string)
	id := ""
	if v, ok := command["id"].(string); ok {
		id = v
	}
	if id == "" {
		id = "gexi-sweet-" + strconv.FormatInt(c.nextID.Add(1), 10)
	}
	okResponse := func(data any) (piRecord, error) {
		var raw json.RawMessage
		if data != nil {
			raw, _ = json.Marshal(data)
		}
		return piRecord{Type: "response", ID: id, Command: typ, Success: true, Data: raw}, nil
	}
	failResponse := func(msg string) (piRecord, error) {
		return piRecord{Type: "response", ID: id, Command: typ, Success: false, Error: msg}, nil
	}
	switch typ {
	case "get_state":
		c.mu.Lock()
		provider, model := c.modelLocked()
		state := map[string]any{
			"model": map[string]any{
				"id":            model,
				"name":          model,
				"provider":      provider,
				"contextWindow": c.contextWindow,
			},
			"thinkingLevel": "",
			"sessionName":   c.sessionName,
			"sessionId":     c.sessionID,
			"sessionFile":   "",
		}
		c.mu.Unlock()
		return okResponse(state)
	case "get_available_models":
		c.mu.Lock()
		provider, current := c.modelLocked()
		var models []sweetModel
		if opt := c.currentOptionLocked("model"); opt != nil {
			for _, ch := range opt.Options {
				mid := strings.TrimSpace(ch.Value)
				if mid == "" {
					continue
				}
				name := strings.TrimSpace(ch.Name)
				if name == "" {
					name = mid
				}
				p := fxModelProvider(mid)
				if p == "" {
					p = provider
				}
				models = append(models, sweetModel{ID: mid, Name: name, Provider: p})
			}
		}
		if len(models) == 0 && current != "" {
			models = append(models, sweetModel{ID: current, Name: current, Provider: provider})
		}
		c.mu.Unlock()
		return okResponse(map[string]any{"models": models})
	case "get_available_thinking_levels":
		return okResponse(map[string]any{"levels": []string{}})
	case "get_commands":
		c.mu.Lock()
		cmds := append([]fxCommand(nil), c.commands...)
		c.mu.Unlock()
		return okResponse(map[string]any{"commands": cmds})
	case "get_messages":
		c.mu.Lock()
		entries := append([]fxHistoryEntry(nil), c.history...)
		c.mu.Unlock()
		msgs := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			msgs = append(msgs, map[string]any{
				"role":    e.Role,
				"content": []map[string]any{{"type": "text", "text": e.Text}},
			})
		}
		return okResponse(map[string]any{"messages": msgs})
	case "prompt":
		return c.callPrompt(ctx, id, command)
	case "abort":
		c.mu.Lock()
		sid := c.sessionID
		c.mu.Unlock()
		_ = c.notify("session/cancel", map[string]any{"sessionId": sid})
		return piRecord{Type: "response", ID: id, Command: typ, Success: true}, nil
	case "new_session":
		if err := c.newSession(ctx); err != nil {
			return failResponse(err.Error())
		}
		return okResponse(nil)
	case "set_model":
		modelID, _ := command["modelId"].(string)
		modelID = strings.TrimSpace(modelID)
		if modelID == "" {
			return failResponse("missing modelId")
		}
		if err := c.setConfigOption(ctx, "model", modelID); err != nil {
			return failResponse(err.Error())
		}
		return okResponse(nil)
	case "set_thinking_level":
		return failResponse("fx does not expose thinking levels here")
	case "set_session_name":
		name, _ := command["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			return failResponse("missing name")
		}
		if _, err := c.internalPrompt(ctx, "/rename "+name); err != nil {
			return failResponse(err.Error())
		}
		c.mu.Lock()
		c.sessionName = name
		c.mu.Unlock()
		return okResponse(nil)
	case "compact":
		instr, _ := command["customInstructions"].(string)
		return c.compact(ctx, id, instr)
	case "get_fork_messages", "fork":
		return failResponse("fork is not supported with fx")
	}
	return failResponse("unsupported command: " + typ)
}

func (c *fxClient) Prompt(ctx context.Context, text string) (piRecord, error) {
	return c.Call(ctx, map[string]any{"type": "prompt", "message": text})
}

// Abort cancels the running turn on fx; the pending session/prompt response
// arrives with stopReason "cancelled" and settles the turn.
func (c *fxClient) Abort(ctx context.Context) (piRecord, error) {
	return c.Call(ctx, map[string]any{"type": "abort"})
}

func (c *fxClient) callPrompt(ctx context.Context, id string, command map[string]any) (piRecord, error) {
	msg, _ := command["message"].(string)
	blocks := []map[string]any{{"type": "text", "text": msg}}
	if images, ok := command["images"].([]map[string]any); ok {
		for _, img := range images {
			if img["type"] == "image" {
				blocks = append(blocks, img)
			}
		}
	}
	c.mu.Lock()
	sid := c.sessionID
	c.mu.Unlock()
	res, err := c.request(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    blocks,
	})
	if err != nil {
		return piRecord{Type: "response", ID: id, Command: "prompt", Success: false, Error: err.Error()}, nil
	}
	var out struct {
		StopReason string `json:"stopReason"`
		Usage      *struct {
			TotalTokens   int `json:"totalTokens"`
			InputTokens   int `json:"inputTokens"`
			OutputTokens  int `json:"outputTokens"`
			CachedRead    int `json:"cachedReadTokens"`
			ThoughtTokens int `json:"thoughtTokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(res, &out)
	var usage *piUsage
	if out.Usage != nil {
		u := &piUsage{
			Input:       out.Usage.InputTokens,
			Output:      out.Usage.OutputTokens,
			CacheRead:   out.Usage.CachedRead,
			TotalTokens: out.Usage.TotalTokens,
		}
		if out.Usage.ThoughtTokens > 0 {
			reasoning := out.Usage.ThoughtTokens
			u.Reasoning = &reasoning
		}
		usage = u
	}
	c.finishTurn(out.StopReason, usage)
	return piRecord{Type: "response", ID: id, Command: "prompt", Success: true}, nil
}

// finishTurn closes the live assistant message and settles the turn, the way
// pi's message_end and agent_settled events do.
func (c *fxClient) finishTurn(stopReason string, usage *piUsage) {
	c.mu.Lock()
	recs := c.flushAssistantLocked("stop", false, usage)
	used, size := c.contextTokens, c.contextWindow
	// Forget a finished tool set so a reused id never keeps a stale name.
	c.tools = map[string]fxToolState{}
	c.mu.Unlock()
	c.emit(recs...)
	if used > 0 {
		c.emit(piRecord{Type: "usage_update", Used: used, Size: size})
	}
	aborted := strings.EqualFold(stopReason, "cancelled")
	c.emit(piRecord{Type: "agent_settled", Aborted: aborted})
}

func (c *fxClient) internalPrompt(ctx context.Context, text string) (json.RawMessage, error) {
	c.mu.Lock()
	sid := c.sessionID
	c.mu.Unlock()
	c.suppress.Store(true)
	defer c.suppress.Store(false)
	return c.request(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []map[string]any{{"type": "text", "text": text}},
	})
}

func (c *fxClient) compact(ctx context.Context, id, instr string) (piRecord, error) {
	c.mu.Lock()
	before := c.contextTokens
	c.mu.Unlock()
	c.emit(piRecord{Type: "compaction_start", Reason: "manual"})
	text := "/compact"
	if strings.TrimSpace(instr) != "" {
		text += " " + strings.TrimSpace(instr)
	}
	res, err := c.internalPrompt(ctx, text)
	if err != nil {
		c.emit(piRecord{Type: "compaction_end", ErrorMessage: err.Error()})
		return piRecord{Type: "response", ID: id, Command: "compact", Success: false, Error: err.Error()}, nil
	}
	var out struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(res, &out)
	if strings.EqualFold(out.StopReason, "cancelled") {
		c.emit(piRecord{Type: "compaction_end", Aborted: true, ErrorMessage: "compaction cancelled"})
		return piRecord{Type: "response", ID: id, Command: "compact", Success: true}, nil
	}
	result, _ := json.Marshal(map[string]any{"tokensBefore": before})
	c.mu.Lock()
	c.contextTokens = 0
	c.mu.Unlock()
	c.emit(piRecord{Type: "compaction_end", Result: result})
	return piRecord{Type: "response", ID: id, Command: "compact", Success: true}, nil
}

func (c *fxClient) newSession(ctx context.Context) error {
	c.mu.Lock()
	cwd := c.cwd
	c.mu.Unlock()
	res, err := c.request(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.sessionName = ""
	c.history = nil
	c.contextTokens = 0
	c.contextWindow = 0
	c.curMsgID = ""
	c.curText.Reset()
	c.tools = map[string]fxToolState{}
	c.applyConfigLocked(res)
	c.mu.Unlock()
	return nil
}

func (c *fxClient) setConfigOption(ctx context.Context, configID, value string) error {
	c.mu.Lock()
	sid := c.sessionID
	c.mu.Unlock()
	res, err := c.request(ctx, "session/set_config_option", map[string]any{
		"sessionId": sid,
		"configId":  configID,
		"value":     value,
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.applyConfigLocked(res)
	c.mu.Unlock()
	return nil
}

// AnswerExtension's counterpart for aborting a running turn: ACP cancels
// through a notification, and the pending session/prompt response settles it.

func (c *fxClient) pid() int {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

func (c *fxClient) Events() <-chan piRecord { return c.events }
func (c *fxClient) Done() <-chan struct{}   { return c.done }

func (c *fxClient) Close() error {
	if c.closed.Swap(true) {
		return nil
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

func (c *fxClient) stderrText() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}
