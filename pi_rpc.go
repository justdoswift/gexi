package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	"session-tree.ts",
	"subagents.ts",
	"sweet-checklist.ts",
	"sweet-codemode-timeout.ts",
	"sweet-harness.ts",
	"sweet-identity.ts",
	"sweet-problem-solving.ts",
	"sweet-progress.ts",
	"sweet-reasoning.ts",
	"sweet-stream-retry.ts",
	"sweet-tools.ts",
}

// gexiPiEnv is the Gexi context handed to a Sweet App Pi child: its pane id
// and the control socket.
func gexiPiEnv(paneID string) []string {
	var env []string
	if sock := socketPath(); sock != "" {
		env = append(env, "GEXI_SOCKET="+sock)
	}
	if paneID != "" {
		env = append(env, "GEXI_PANE="+paneID)
	}
	return env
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
	return sweetHarnessArgsInDir(dir)
}

// sweetHarnessArgsAt loads the harness under a specific harness root.
func sweetHarnessArgsAt(harnessRoot string) []string {
	if strings.TrimSpace(harnessRoot) == "" {
		return nil
	}
	return sweetHarnessArgsInDir(filepath.Join(harnessRoot, "extensions"))
}

func sweetHarnessArgsInDir(dir string) []string {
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

// sweetAppRuntime selects the Sweet App runtime. The default is sweet-bolt
// (the Pi-Bolt binary); GEXI_SWEET_RUNTIME can explicitly select pi or pig.
// The default falls back to pi when Pi-Bolt is not installed on this Mac.
func sweetAppRuntime() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GEXI_SWEET_RUNTIME"))) {
	case "pig", "1", "true":
		return "pig"
	case "pi", "plain", "sweet":
		return "pi"
	case "bolt", "pi-bolt", "pi_bolt", "pibolt", "sweet-bolt", "sweet_bolt", "sweetbolt":
		return "bolt"
	default:
		if sweetBoltAvailable() {
			return "bolt"
		}
		return "pi"
	}
}

// sweetBoltAvailable reports whether the configured Pi-Bolt executable is usable.
func sweetBoltAvailable() bool {
	path := sweetBoltPiPath()
	if path == "pi-bolt" {
		_, err := exec.LookPath(path)
		return err == nil
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// sweetAppUsesPig reports whether the Sweet App should launch PiG.
func sweetAppUsesPig() bool {
	return sweetAppRuntime() == "pig"
}

// sweetBoltPiPath is the Pi-Bolt executable for the sweet-bolt runtime: the
// valid precompiled binary for the current version + canonical harness, else
// the original Pi-Bolt. SWEET_BOLT_PI is an explicit executable override.
func sweetBoltPiPath() string {
	if p := strings.TrimSpace(os.Getenv("SWEET_BOLT_PI")); p != "" {
		return p
	}
	base := sweetBoltBase()
	orig := sweetBoltOriginalPiPath()
	if base == "" {
		return orig
	}
	if p := sweetBoltPrebuiltPath(base, orig); p != "" {
		return p
	}
	return orig
}

// defaultPigRoot is where the isolated PiG runtime lives, beside (not inside)
// the existing Sweet install and ~/.pi.
func defaultPigRoot() string {
	return filepath.Join(homeDir(), ".local", "share", "sweet-pig")
}

// defaultPigHome is PiG's PIG_HOME for the isolated runtime.
func defaultPigHome() string {
	return filepath.Join(defaultPigRoot(), "home")
}

// sweetAppPigPath is the PiG executable used when the pig runtime is selected:
// GEXI_PIG_PATH, the isolated ~/.local/share/sweet-pig/bin/pig when present,
// else pig on PATH.
func sweetAppPigPath() string {
	if p := strings.TrimSpace(os.Getenv("GEXI_PIG_PATH")); p != "" {
		return p
	}
	candidate := filepath.Join(defaultPigRoot(), "bin", "pig")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return candidate
	}
	return "pig"
}

// pigHarnessArgs loads the Go extensions named by GEXI_PIG_EXTENSIONS (a
// filepath.ListSeparator-separated list of extension directories). When unset
// or empty it defaults to the isolated extensions installed under
// ~/.local/share/sweet-pig/extensions. Missing directories are skipped.
func pigHarnessArgs() []string {
	var dirs []string
	if raw := strings.TrimSpace(os.Getenv("GEXI_PIG_EXTENSIONS")); raw != "" {
		dirs = filepath.SplitList(raw)
	} else {
		dirs = []string{
			filepath.Join(defaultPigRoot(), "extensions", "sweet-harness"),
			filepath.Join(defaultPigRoot(), "extensions", "pi-subagents"),
		}
	}
	var args []string
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			args = append(args, "-e", dir)
		}
	}
	return args
}

// envListValue returns the value of key in a KEY=VALUE environment list.
func envListValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return kv[len(prefix):]
		}
	}
	return ""
}

// withEnvDefault appends key=value only when env has no non-empty key.
func withEnvDefault(env []string, key, value string) []string {
	if strings.TrimSpace(envListValue(env, key)) != "" {
		return env
	}
	return append(env, key+"="+value)
}

// withPigEnvDefaults fills PIG_HOME, PIG_CODING_AGENT_DIR and
// PI_CODING_AGENT_DIR for the isolated pig runtime when the caller left them
// unset; explicit values win. PI_CODING_AGENT_DIR mirrors the pig agent dir so
// the Go pi-subagents port finds the sweet-* agents there.
func withPigEnvDefaults(env []string) []string {
	pigHome := strings.TrimSpace(envListValue(env, "PIG_HOME"))
	if pigHome == "" {
		pigHome = defaultPigHome()
		env = append(env, "PIG_HOME="+pigHome)
	}
	agentDir := strings.TrimSpace(envListValue(env, "PIG_CODING_AGENT_DIR"))
	if agentDir == "" {
		agentDir = filepath.Join(pigHome, "agent")
		env = append(env, "PIG_CODING_AGENT_DIR="+agentDir)
	}
	return withEnvDefault(env, "PI_CODING_AGENT_DIR", agentDir)
}

// sweetAppAgentDir is Pi's agent directory for the Sweet App's sessions and
// extensions: piAgentDir for the default pi runtime, or the isolated pig agent
// directory when GEXI_SWEET_RUNTIME selects pig.
func sweetAppAgentDir() string {
	if !sweetAppUsesPig() {
		return piAgentDir()
	}
	if dir := strings.TrimSpace(os.Getenv("PIG_CODING_AGENT_DIR")); dir != "" {
		return dir
	}
	pigHome := strings.TrimSpace(os.Getenv("PIG_HOME"))
	if pigHome == "" {
		pigHome = defaultPigHome()
	}
	return filepath.Join(pigHome, "agent")
}

// sweetAppLaunchSpec is the executable and argument list the Sweet App uses
// for a session. The default runtime is sweet-bolt (Pi-Bolt) with Sweet's TS
// harness; GEXI_SWEET_RUNTIME=pi selects the plain Pi runtime and
// GEXI_SWEET_RUNTIME=pig swaps in PiG and its Go extension directories.
func sweetAppLaunchSpec(sessionID, sessionFile string) (string, []string) {
	path := sweetBoltPiPath()
	args := []string{"--mode", "rpc"}
	switch sweetAppRuntime() {
	case "pig":
		path = sweetAppPigPath()
		args = append(args, pigHarnessArgs()...)
	case "pi":
		path = sweetAppPiPath()
		args = append(args, sweetHarnessArgs()...)
	default:
		path = sweetBoltPiPath()
		args = append(args, sweetHarnessArgsAt(sweetBoltHarnessDir())...)
	}
	if sessionFile = strings.TrimSpace(sessionFile); sessionFile != "" {
		if info, err := os.Stat(sessionFile); err == nil && !info.IsDir() {
			args = append(args, "--session", sessionFile)
			return path, args
		}
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		args = append(args, "--session-id", sessionID)
	}
	return path, args
}

// startPiClient launches `pi --mode rpc` with Sweet's harness extensions in
// dir and returns a connected client.
func startPiClient(dir, sessionID, sessionFile, paneID string) (*piClient, error) {
	path, args := sweetAppLaunchSpec(sessionID, sessionFile)
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	env := append(withInteractivePath(cleanEnvironment(os.Environ())),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)
	if sweetAppUsesPig() {
		env = withPigEnvDefaults(env)
	}
	env = append(env, gexiPiEnv(paneID)...)
	cmd.Env = env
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
	rec, ok := decodePiRecord(line)
	if !ok {
		return
	}
	rec.at = time.Now()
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

	c.writeMu.Lock()
	_, err = c.in.Write(append(line, '\n'))
	c.writeMu.Unlock()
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

func (c *piClient) send(payload map[string]any) error {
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
	if c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

func (c *piClient) Events() <-chan piRecord { return c.events }
func (c *piClient) Done() <-chan struct{}   { return c.done }

// Close ends the child's stdin so RPC mode exits, killing it if it lingers.
func (c *piClient) Close() error {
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

func (c *piClient) stderrText() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}
