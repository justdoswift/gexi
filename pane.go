package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"github.com/egoist/mygo/plugins/terminal"

	"github.com/justdoswift/gexi/locales"
)

// paneOutputLog is how much of a pane's recent output a remote mirror can
// ask for by offset: past it, the client is sent a fresh snapshot instead.
const paneOutputLog = 4 << 20

// paneLogIdle is how long the output log goes on after the last look at it.
// The log is there for a mirror reading after an offset, so with none
// reading, a pane keeps nothing but its screen.
const paneLogIdle = time.Minute

// ptyConn is the in-memory backend: gexi owns the PTY, so the terminal
// reads every byte the shell writes. That is also where agent detection gets
// its master fd.
type ptyConn struct {
	mu      sync.Mutex
	f       *os.File
	ready   chan struct{}
	pending *pty.Winsize

	// out is the tail of what the program wrote, which a remote mirror of
	// the pane replays from a snapshot: chunks from outStart, the offset of
	// the oldest byte kept, through outEnd. cutMu holds the log still while
	// a snapshot is taken, so the snapshot and outEnd name the same state;
	// busy says the last chunk read may not have reached the terminal yet.
	// logUntil is when the log stops being kept, pushed on by every look a
	// mirror takes: no mirror, no log.
	//
	// outEnd is atomic on its own: the view reads the count every frame, and
	// waiting on the log's lock for it would put the UI thread behind the
	// bytes the program is writing.
	cutMu    sync.Mutex
	out      [][]byte
	outBytes int
	outStart int64
	outEnd   atomic.Int64
	busy     bool
	logUntil time.Time

	// waiters are the mirrors parked on this pane's output. A write closes
	// and forgets them all, which is what wakes a long poll the moment the
	// program has something to say.
	waitMu  sync.Mutex
	waiters []chan struct{}

	// activity is the workspace's foreground-activity clock, written when
	// the user writes to the terminal so the idle heap reclaimer waits for
	// them to go quiet. Program output does not refresh it.
	activity *atomic.Int64
}

func newPTYConn() *ptyConn { return &ptyConn{ready: make(chan struct{})} }

func (c *ptyConn) touch() {
	if c.activity != nil {
		c.activity.Store(int64(time.Since(activityEpoch)))
	}
}

// attach starts the flow; reads and writes wait until it happens.
func (c *ptyConn) attach(f *os.File) {
	c.mu.Lock()
	c.f = f
	size := c.pending
	c.mu.Unlock()
	if size != nil {
		_ = pty.Setsize(f, size)
	}
	close(c.ready)
}

func (c *ptyConn) Read(p []byte) (int, error) {
	<-c.ready
	// The terminal applied the chunk read last before it reads again, so
	// the log now matches what it shows.
	c.cutMu.Lock()
	c.busy = false
	c.cutMu.Unlock()
	n, err := c.f.Read(p)
	if n > 0 {
		// Program output is not user activity: a hidden agent that keeps
		// writing must not hold the idle heap reclaimer off.
		c.cutMu.Lock()
		c.log(p[:n])
		c.busy = true
		c.cutMu.Unlock()
	}
	return n, err
}

// log keeps a chunk for the mirrors, letting go of the oldest chunks past
// paneOutputLog, and of the whole log while no mirror reads it. cutMu is
// held.
func (c *ptyConn) log(b []byte) {
	c.outEnd.Add(int64(len(b)))
	if !time.Now().Before(c.logUntil) {
		// Nothing reads it, so it is worth nothing: letting it go here is
		// what keeps a pane nobody watches to the size of its screen.
		c.out, c.outBytes, c.outStart = nil, 0, c.outEnd.Load()
		c.wake()
		return
	}
	c.out = append(c.out, append([]byte(nil), b...))
	c.outBytes += len(b)
	c.wake()
	for c.outBytes > paneOutputLog && len(c.out) > 1 {
		c.outBytes -= len(c.out[0])
		c.outStart += int64(len(c.out[0]))
		c.out = c.out[1:]
	}
}

// watchLog keeps the log for d more, as a mirror reading after an offset
// needs it to be: a poll is a look, and the last look decides when the log
// stops. Until the first look the log holds nothing.
func (c *ptyConn) watchLog(d time.Duration) {
	c.cutMu.Lock()
	c.logUntil = time.Now().Add(d)
	c.cutMu.Unlock()
}

// snapshot returns what the pane shows as escape sequences and the log
// offset they stand for, so a mirror can take the output after it without
// doubling or losing any. The cut waits for the terminal to have applied
// every chunk logged, then holds the log while it reads the screen.
func (c *ptyConn) snapshot(term *terminal.Terminal) (int64, []byte) {
	for try := 0; ; try++ {
		if try > 0 {
			time.Sleep(time.Millisecond)
		}
		c.cutMu.Lock()
		if c.busy && try < 50 {
			c.cutMu.Unlock()
			continue
		}
		off := c.outEnd.Load()
		snap := term.Snapshot()
		c.cutMu.Unlock()
		return off, snap
	}
}

// waitOutput parks a mirror until the program writes. The returned cancel
// drops the registration, for a poll that leaves without being woken.
func (c *ptyConn) waitOutput() (<-chan struct{}, func()) {
	c.waitMu.Lock()
	ch := make(chan struct{})
	c.waiters = append(c.waiters, ch)
	c.waitMu.Unlock()
	return ch, func() {
		c.waitMu.Lock()
		for i, w := range c.waiters {
			if w == ch {
				c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
				break
			}
		}
		c.waitMu.Unlock()
	}
}

// wake releases every parked mirror. A channel closed here is closed once:
// the waiters list is emptied as it is released.
func (c *ptyConn) wake() {
	c.waitMu.Lock()
	for _, ch := range c.waiters {
		close(ch)
	}
	c.waiters = nil
	c.waitMu.Unlock()
}

// outputTotal is how many bytes the program has written so far: unchanged
// between two looks means it has gone quiet. It takes no lock, so the view
// can ask every frame without waiting behind a write.
func (c *ptyConn) outputTotal() int64 {
	return c.outEnd.Load()
}

// outputState is outputTotal with the busy flag: bytes counted but not yet
// fed to the terminal, as Read sets before it returns the chunk to the
// reader. A caller that skips work on an unchanged count must not take a
// count the screen has not caught up with yet.
func (c *ptyConn) outputState() (int64, bool) {
	c.cutMu.Lock()
	defer c.cutMu.Unlock()
	return c.outEnd.Load(), c.busy
}

// outputSince returns the output logged from offset on, and false when the
// log no longer holds it.
func (c *ptyConn) outputSince(offset int64) ([]byte, bool) {
	c.cutMu.Lock()
	defer c.cutMu.Unlock()
	if end := c.outEnd.Load(); offset < c.outStart || offset > end {
		return nil, false
	}
	skip := offset - c.outStart
	var out []byte
	for _, chunk := range c.out {
		if skip >= int64(len(chunk)) {
			skip -= int64(len(chunk))
			continue
		}
		out = append(out, chunk[skip:]...)
		skip = 0
	}
	return out, true
}

func (c *ptyConn) Write(p []byte) (int, error) {
	<-c.ready
	n, err := c.f.Write(p)
	if n > 0 {
		c.touch()
	}
	return n, err
}

func (c *ptyConn) Close() error {
	c.mu.Lock()
	f := c.f
	c.mu.Unlock()
	if f != nil {
		return f.Close()
	}
	return nil
}

func (c *ptyConn) Resize(cols, rows int) error {
	size := &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
	c.mu.Lock()
	if c.f == nil {
		c.pending = size
		c.mu.Unlock()
		return nil
	}
	f := c.f
	c.mu.Unlock()
	return pty.Setsize(f, size)
}

// pane is one terminal: our PTY, mygo's Ghostty-backed terminal, and what the
// control API reports.
type pane struct {
	ID             string
	term           *terminal.Terminal
	conn           *ptyConn
	ptmx           *os.File
	cmd            *exec.Cmd
	initialDir     string
	command        []string // what this pane was launched with
	restoreCommand []string // what the next launch should run
	baseRestore    []string // restoreCommand with no agent running
	agent          *agentDetection
	// sweet is the state of a native Sweet App pane: a conversation drawn by
	// Gexi's own views over Pi RPC instead of a terminal.
	sweet *sweetApp
	// lastAgentRestore is the resume command of the last agent seen in this
	// pane. It outlives the agent: the next launch brings the conversation
	// back even when the agent had already exited when the layout was saved.
	lastAgentRestore []string
	// restored marks a pane built from the saved layout. A program that
	// fails to come up in it keeps the pane instead of closing it.
	restored bool
	sawAgent bool           // an agent was detected at some point in this pane
	activity *agentActivity // last hook event from the agent
	// conversation is what the user and the agent said to each other in this
	// pane, kept for the reply reader: the prompts, and the answers turns
	// ended with. It lives only in memory, so a pane resuming a conversation
	// older than the window starts at the words said since it opened.
	conversation []paneMessage
	// conversationTrimmed says the log has dropped its oldest turns to stay
	// within its cap.
	conversationTrimmed bool
	// Label is the name the user gave the pane, or the one gexi made from
	// its first message. It outranks the agent's name and the terminal
	// title, so neither can overwrite a name the user set.
	Label string
	// firstPrompt is the first message the user sent to the agent here,
	// kept so a name can be made from what the work is about.
	firstPrompt string
	// nameAsked says the pane's agent was already asked to name it, or the
	// user named it by hand; the first message does not ask twice.
	nameAsked bool
	// nameKind is the agent that can name the pane, kept after the agent
	// exits so its first message can still be turned into a name.
	nameKind agentKind
	// titleSeen is the title last looked at, and titleSeenAt when it last
	// changed: a spinner mark that stops moving is not work.
	titleSeen   string
	titleSeenAt time.Time
	// outSeen is how much output the pane had the last time it was looked
	// at, and outAt when that count last moved: an agent marked at work
	// that neither writes nor animates is done, whatever its hook said.
	outSeen int64
	outAt   time.Time
	// dormant says the pane is a saved layout and nothing more: no terminal,
	// no shell, no agent. A session nobody has looked at since the launch
	// restores this way, so opening a window with fourteen sessions does not
	// start fourteen shells and fourteen agents for one that shows. wake
	// builds the terminal and starts the program the first time the pane is
	// drawn, and the pane is an ordinary one from then on.
	dormant bool
	// worktreePending says a brand-new session pane is waiting for its
	// background GitHub worktree check: its program is held so it starts in
	// the checkout the check picks, or in its original folder when there is
	// none. Read from the UI and the background callback, hence atomic.
	worktreePending atomic.Bool
	// launchID identifies the current process launch; a waiter from an earlier
	// launch (a pane put to sleep and woken again) must not mark it exited.
	launchID atomic.Uint64
	// wakeErr is why a dormant pane could not come up, kept so the pane can
	// say so instead of looking like a shell that printed nothing.
	wakeErr error
	// subagents are the Task/Agent calls the agent reports running in this
	// pane, keyed by the id a start and its stop share. A background one
	// outlives its turn, which is what keeps the session visibly busy after
	// the prompt has returned.
	subagents map[string]paneSubagent
	// stageMirror is the live preview a stage rail card shows while this
	// pane is off stage: a sink terminal fed by a Mirror of this pane's.
	stageMirror *stageMirror
	// coldHistoryPath is the compressed snapshot of a hidden pane's history,
	// written when its scrollback is released; coldHistoryOutput is the
	// conn's output count then, so a pane that wrote meanwhile keeps its live
	// screen, and coldHistoryBytes is the archive's size.
	coldHistoryPath   string
	coldHistoryOutput int64
	coldHistoryBytes  int64
	// viewW and viewH are the terminal view's last layout size, which the
	// mirror is laid out at before it is scaled into its card.
	viewW, viewH float32
	// cellW and cellH are a cell's size in DIPs, measured whenever the view
	// is laid out at the card's size.
	cellW, cellH float32
	// stageEnter asks the next frame to bring this pane onto the stage with
	// a grow and fade, as a card comes forward. stageMovingAt is when that
	// move started, so every frame it runs keeps the plain ease rather than
	// the bouncy spring a card opening takes: a whole terminal growing out
	// of a card that overshoots and settles back reads as a stutter.
	stageEnter    bool
	stageMovingAt time.Time

	// stageCardShown is false until a rail card has drawn once, so a card
	// that has just joined the rail animates in. stageCardTop is the slot it
	// drew at last, so a card the rail closes up under slides from where the
	// eye last saw it instead of jumping a slot.
	stageCardShown bool
	stageCardTop   float32
	// stageCardShrink asks the card that has just left the stage to start
	// large and shrink into the rail.
	stageCardShrink bool
	// Worktree is the checkout this pane was moved into by its W button, or
	// one its folder was found in. worktreeBusy is the operation it waits
	// on: "create".
	Worktree     *paneWorktree
	worktreeBusy string
	// lastWorktreeDir is the pane folder the worktree monitor last looked
	// at; lastWorktreeRefresh throttles the pull request lookups that keep
	// a detected checkout's chip current.
	lastWorktreeDir     string
	lastWorktreeRefresh time.Time
	lastGroup           int
	lastScan            time.Time
	openedAt            time.Time
	shown               bool // the first frame has laid the pane out
	closing             bool
	closingAt           time.Time
	exited              bool
	// exitCode and exitSignal record how the pane's program ended, so an
	// unexpected exit can be told apart from a normal one and shown to the
	// user instead of silently closing the session.
	exitCode   int
	exitSignal string
	// haloStart is when the completion sweep over the terminal began; zero
	// when none runs.
	haloStart time.Time
	// beamStart is when the pane's work began, so the light on its bottom
	// edge fades in rather than appearing at full strength; zero while the
	// pane is at rest.
	beamStart time.Time
	// headerActionsW is the width the pane's action buttons took in the
	// frame before, so a header can set its path and branch pill beside the
	// room they leave rather than by fixed thresholds.
	headerActionsW float32
	// headerFit, headerCanZoom and headerShowTags are what the header's
	// last build decided its buttons take: the live part of the header
	// works them out, and the buttons are made anew only when they change,
	// so a press on one is not lost to a rebuild of the rest.
	headerFit      int
	headerCanZoom  bool
	headerShowTags bool
	// headerW is the header line's width as the frame before laid it out,
	// held across the frame a resize lands on so the header's parts do not
	// appear and disappear on alternate frames. headerWPrev is what the
	// frame before that measured, so a width is taken only once two frames
	// agree on it. See headerWidth.
	headerW     float32
	headerWPrev float32
	ws          *workspace
	// remote is set on a pane the window shows from another Mac: its
	// terminal is fed by that host's stream, and its actions go back over
	// the link.
	remote *remotePaneLink
}

// stageMoving reports whether the pane is still on its way from a rail card
// to the stage. The move keeps the plain ease while it runs, and a move that
// has run its course leaves the pane on the spring its openings use.
func (p *pane) stageMoving() bool {
	if p.stageMovingAt.IsZero() {
		return false
	}
	if time.Since(p.stageMovingAt) > paneMotion+60*time.Millisecond {
		p.stageMovingAt = time.Time{}
		return false
	}
	return true
}

// paneSubagent is one Task/Agent call running under the pane's agent. Type is
// the agent definition it runs, for the CLI to report; the sidebar only needs
// how many there are.
type paneSubagent struct {
	Type  string
	Since time.Time
}

// subagentKey pairs a start with its stop.
// the type stands in when an event arrives without one.
func subagentKey(id, typ string) string {
	if id != "" {
		return id
	}
	return "type:" + typ
}

func (p *pane) startSubagent(id, typ string) {
	if p.subagents == nil {
		p.subagents = map[string]paneSubagent{}
	}
	p.subagents[subagentKey(id, typ)] = paneSubagent{Type: typ, Since: time.Now()}
}

func (p *pane) endSubagent(id, typ string) {
	delete(p.subagents, subagentKey(id, typ))
}

func (p *pane) clearSubagents() {
	clear(p.subagents)
}

func (p *pane) subagentCount() int { return len(p.subagents) }

// subagentsJSON lists the running subagents oldest first, so the CLI's output
// stays stable between calls.
func (p *pane) subagentsJSON() []map[string]any {
	out := make([]map[string]any, 0, len(p.subagents))
	for id, a := range p.subagents {
		out = append(out, map[string]any{
			"id":    id,
			"type":  a.Type,
			"since": a.Since.Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i]["since"] != out[j]["since"] {
			return out[i]["since"].(string) < out[j]["since"].(string)
		}
		return out[i]["id"].(string) < out[j]["id"].(string)
	})
	return out
}

func newPane(ws *workspace, id string, command []string, dir string, snapshot string) (*pane, error) {
	return buildPane(ws, id, command, dir, snapshot, false)
}

// newDormantPane lays a saved pane out without starting anything: the pane
// keeps its id, its command and its folder, and takes a terminal the first
// time it is drawn. Restoring a window this way costs a struct per pane
// instead of a shell and an agent per pane.
func newDormantPane(ws *workspace, id string, command []string, dir string) (*pane, error) {
	return buildPane(ws, id, command, dir, "", true)
}

func buildPane(ws *workspace, id string, command []string, dir string, snapshot string, dormant bool) (*pane, error) {
	if id == "" {
		id = newID()
	}
	if len(command) == 0 {
		command = []string{loginShell(), "-l"}
	}
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	// A shell reports its own path through OSC 7, and that path may not exist
	// here. The pane still has to start in a folder that does.
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	// Pi-Bolt sessions belong to the folder they were recorded in. A saved
	// or resumed --session from another folder would make Pi ask whether to
	// fork it and exit with "Aborted." in the TUI; start in this folder
	// instead.
	command = dropForeignSweetSession(command, dir)
	resolved := resolveAgentCommand(command)
	// A pane whose own program is an agent keeps a shell behind it: when the
	// agent exits, the shell takes the pane over instead of the pane closing
	// with the process. p.command stays the agent's, so agent detection,
	// worktree moves, and the control API still see an agent pane.
	launch := resolved.launch
	if paneRunsAgent(resolved.launch) {
		launch = withShellFallback(resolved.launch)
	}

	p := &pane{
		ID:             id,
		openedAt:       time.Now(),
		initialDir:     dir,
		command:        resolved.launch,
		restoreCommand: resolved.restore,
		baseRestore:    resolved.restore,
		ws:             ws,
		conn:           newPTYConn(),
	}
	if ws != nil {
		p.conn.activity = &ws.lastActivity
	}
	// A command that resumes an agent on launch is already what the next
	// launch should run, even before the monitor ever sees the process.
	if resumesAgent(resolved.restore) {
		p.lastAgentRestore = append([]string(nil), resolved.restore...)
	}
	// A saved command that names an exact session keeps its mark now, so a
	// session-less detection cannot replace it.
	if det := agentFromResume(resolved.restore); det != nil {
		p.agent = det
		p.sawAgent = true
	}

	if dormant {
		p.dormant = true
		return p, nil
	}
	if ws != nil && sweetExecutable() == "sweet" && paneRunsSweet(launch) {
		p.dormant = true
		ws.wakePane(p)
		return p, nil
	}
	if err := p.wake(launch, dir, snapshot); err != nil {
		return nil, err
	}
	return p, nil
}

// wake gives the pane its terminal and starts its program. A pane restored
// from a saved layout that nobody has looked at yet skips this at launch and
// takes it the first time it is drawn, which is what keeps a window with many
// sessions from starting a shell and an agent for each of them.
func (p *pane) wake(launch []string, dir, snapshot string) error {
	if p.sweet != nil {
		// A native Sweet App pane owns its Pi RPC process through sweetApp;
		// it has no terminal to build and must never be woken as one.
		return nil
	}
	// A pane that slept after its shell moved to another folder wakes with
	// the resume command it saved; drop a session that belongs elsewhere.
	launch = dropForeignSweetSession(launch, dir)
	ws := p.ws
	lightTheme, darkTheme := ws.terminalThemes()
	term, err := terminal.New(terminal.Options{
		Conn: connOf(p),
		Env: []string{
			"GEXI_PANE=" + p.ID,
			"GEXI_INSTANCE=" + ws.InstanceID,
			"GEXI_SOCKET=" + socketPath(),
			"GEXI_HOME=" + supportDir(),
		},
		Scrollback: ws.terminalScrollbackBytes(),
		// Agents occasionally print images; keep a pane's image store
		// well under the library's 320 MB default per pane.
		ImageLimit: 32 << 20,
		Padding:    terminal.Padding{X: panePadX, Y: panePadY},
		// The pane card is the terminal's own surface, and leaving the grid's
		// background undrawn lets the card change colour while its pane is
		// picked up, without the grid covering it.
		Transparent: true,
		Font:        ws.terminalTextFont(),
		// The user's themes, one for each appearance: the view takes the
		// dark one in a dark window, so switching appearance keeps it.
		Theme:     lightTheme,
		DarkTheme: darkTheme,
		OnTitle: func(string) {
			ws.invalidate()
		},
		OnExit: func(int) {
			p.exited = true
			ws.invalidate()
		},
	})
	if err != nil {
		return err
	}
	p.term = term

	// Paint the last screen above the new shell, before it writes anything.
	// Plain text, not raw PTY bytes: replaying those reflows with the width.
	if snapshot != "" {
		term.Feed([]byte(strings.ReplaceAll(snapshot, "\n", "\r\n") + "\r\n"))
	}

	if err := p.start(launch, dir); err != nil {
		_ = term.Close()
		p.term = nil
		return err
	}
	return nil
}

func connOf(p *pane) *ptyConn { return p.conn }

// resumesAgent tells a command that brings a conversation back from one that
// starts fresh: claude --resume, codex resume --last, omp --continue, and the
// like.
func resumesAgent(command []string) bool {
	for _, arg := range command {
		if strings.Contains(arg, "--resume") || strings.Contains(arg, "--continue") ||
			strings.Contains(arg, "--session ") || strings.Contains(arg, "--session=") ||
			strings.Contains(arg, " resume") || strings.Contains(arg, "threads continue") {
			return true
		}
	}
	return false
}

func (p *pane) start(argv []string, dir string) error {
	if len(argv) == 0 {
		return errors.New("pane has no command to start")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(withInteractivePath(cleanEnvironment(os.Environ())),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=gexi",
		"GEXI_PANE="+p.ID,
		"GEXI_INSTANCE="+p.ws.InstanceID,
		"GEXI_SOCKET="+socketPath(),
		"GEXI_HOME="+supportDir(),
	)
	cmd.Env = append(cmd.Env, p.ws.agentThemeEnv()...)

	launchID := p.launchID.Add(1)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 100, Rows: 30})
	if err != nil {
		return err
	}
	p.cmd = cmd
	p.ptmx = f
	p.conn.attach(f)

	go func(cmd *exec.Cmd, launchID uint64) {
		waitErr := cmd.Wait()
		if p.launchID.Load() != launchID {
			return
		}
		p.exitCode = 0
		p.exitSignal = ""
		if state := cmd.ProcessState; state != nil {
			p.exitCode = state.ExitCode()
			if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				p.exitSignal = ws.Signal().String()
			}
		}
		if waitErr != nil && p.exitCode == 0 && p.exitSignal == "" {
			p.exitCode = 1
		}
		p.exited = true
		p.ws.paneExited(p)
	}(cmd, launchID)
	return nil
}

// foregroundGroup reads the PTY's foreground process group; 0 once it is gone.
func (p *pane) foregroundGroup() int {
	if p.ptmx == nil {
		return 0
	}
	return foregroundGroupOf(p.ptmx.Fd())
}

// titleSpinners are the marks an agent puts in front of the terminal title:
// working agents cycle through these frames while they work. Chrome already
// says an agent is working with the spinner in the session's mark, so the
// mark is noise beside the agent's logo and is dropped.
const titleSpinners = "◐◑◒◓✳✻✶✢✦✧✱✲✽·"

// isTitleSpinner reports whether r is one of those marks: a listed glyph, or
// a braille pattern.
func isTitleSpinner(r rune) bool {
	return strings.ContainsRune(titleSpinners, r) || (r >= 0x2800 && r <= 0x28FF)
}

// titleShowsWork reports whether a terminal title opens with the animated
// part of an agent's spinner. The rest glyph is not work; the frames it
// cycles through are.
// Hooks are the primary source of the sidebar state, but a pane opened
// mid-turn can miss agent.start; its title still moves.
func titleShowsWork(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(t)
	return strings.ContainsRune("◐◑◒◓", r) || (r >= 0x2800 && r <= 0x28FF)
}

// titleShowsWork is the pane's current title, when it has a terminal.
func (p *pane) titleShowsWork() bool {
	return p != nil && p.term != nil && titleShowsWork(p.term.Title())
}

// titleShowsWaiting reports whether an agent's title says it waits on the
// user. Dim stands a still dot in front of the title while a permission
// request or a question holds the run; nothing moves there, so the spinner
// rules cannot see it, and the dot is the one mark that means waiting.
func titleShowsWaiting(title string) bool {
	return strings.HasPrefix(strings.TrimSpace(title), "●")
}

// titleWaiting is titleShowsWaiting for the pane's terminal.
func (p *pane) titleWaiting() bool {
	return p != nil && p.term != nil && titleShowsWaiting(p.term.Title())
}

// titleWorkWindow is how long a mark in the title counts as work without
// moving. A working agent's mark changes every few hundred milliseconds, so
// one that has stood still this long is the last frame it left behind.
const titleWorkWindow = 2 * time.Second

// titleWorking reports whether the pane's title says the agent is at work.
// The mark has to keep changing: an agent that stops can leave its last
// spinner frame in the title, and that frame is not work.
func (p *pane) titleWorking() bool {
	if p == nil || p.term == nil {
		return false
	}
	return p.titleWorkingFor(p.term.Title())
}

func (p *pane) titleWorkingFor(title string) bool {
	if !titleShowsWork(title) {
		p.titleSeen, p.titleSeenAt = title, time.Time{}
		return false
	}
	if title != p.titleSeen {
		p.titleSeen, p.titleSeenAt = title, time.Now()
		return true
	}
	return time.Since(p.titleSeenAt) < titleWorkWindow
}

// cleanTitle trims a terminal title and drops the agent's leading activity
// marks, leaving the words themselves.
func cleanTitle(title string) string {
	t := strings.TrimSpace(title)
	for t != "" {
		r, size := utf8.DecodeRuneInString(t)
		if !isTitleSpinner(r) {
			break
		}
		t = strings.TrimSpace(t[size:])
		// An emoji presentation selector belongs to the mark it followed.
		t = strings.TrimSpace(strings.TrimPrefix(t, "\uFE0F"))
	}
	return t
}

func (p *pane) title() string {
	// A name set by hand, or made from the first message, is the pane's own
	// and outranks whatever the agent or the terminal calls itself.
	if p.Label != "" {
		return p.Label
	}
	// A pane on another Mac is called what its host calls it, with the
	// host's activity mark dropped as a local title's is.
	if p.remote != nil && p.remote.title != "" {
		return cleanTitle(p.remote.title)
	}
	if p.term != nil {
		if t := cleanTitle(p.term.Title()); t != "" {
			return t
		}
	}
	if len(p.command) > 0 {
		return filepath.Base(p.command[0])
	}
	return "Terminal"
}

// dir prefers the directory the shell reported (OSC 7), as gexi does.
func (p *pane) dir() string {
	if p.term != nil {
		if d := p.term.Dir(); d != "" {
			return d
		}
	}
	if p.initialDir != "" {
		return p.initialDir
	}
	home, _ := os.UserHomeDir()
	return home
}

// noteFirstPrompt keeps the first message the user sent to the agent, so a
// name can be made from what the work is about. It reports whether this was
// that first message.
func (p *pane) noteFirstPrompt(prompt string) bool {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || p.firstPrompt != "" {
		return false
	}
	p.firstPrompt = prompt
	return true
}

// sweetRuntimeKind is the Sweet runtime this pane actually runs: the one
// named by its launch command or saved restore command, else the one already
// detected. A plain shell pane that started an agent keeps the detected kind.
// It returns "" when nothing marks the pane as one of the Sweet runtimes.
func (p *pane) sweetRuntimeKind() agentKind {
	if p == nil {
		return ""
	}
	for _, command := range [][]string{p.command, p.baseRestore, p.restoreCommand, p.lastAgentRestore} {
		if len(command) == 0 {
			continue
		}
		// A pane launches its agent through `shell -lc "..."`, so the
		// launcher's name is in the raw string, not in argv[0].
		if raw, ok := rawCommand(command); ok {
			if agentCommandName(raw) == "sweet-bolt" || isSweetBoltArgs([]string{raw}) {
				return agentSweetBolt
			}
		}
		if isSweetBoltArgs(command) {
			return agentSweetBolt
		}
	}
	if p.agent != nil && sweetFamily(p.agent.Kind) {
		return p.agent.Kind
	}
	return ""
}

// sweetFamily reports whether a kind is the Pi-Bolt runtime. Sweet App is
// native (p.sweet) and the other Sweet runtimes were removed from Gexi.
func sweetFamily(k agentKind) bool {
	return k == agentSweetBolt
}

// exactSweetDetection keeps an exact session id on a detection that carries
// none, when the pane already knew it.
func exactSweetDetection(det *agentDetection, previous *agentDetection) *agentDetection {
	if previous == nil || previous.SessionID == "" || previous.Kind == det.Kind || !sweetFamily(previous.Kind) || !sweetFamily(det.Kind) {
		return det
	}
	resume := det.Kind.resume(previous.SessionID)
	if len(resume) == 0 {
		return det
	}
	return &agentDetection{Kind: det.Kind, SessionID: previous.SessionID, Resume: resume}
}

// applyAgent records a detection on the main thread and reports whether the
// restore command changed.
func (p *pane) applyAgent(det *agentDetection) bool {
	if det != nil {
		p.sawAgent = true
		if det.SessionID == "" {
			// A detection without a thread id must not throw away the exact
			// one the plugin reported, or the one the restored command
			// already named.
			if p.agent != nil && p.agent.SessionID != "" {
				if p.agent.Kind == det.Kind {
					return false
				}
				det = exactSweetDetection(det, p.agent)
			}
			if det.SessionID == "" {
				if exact := agentFromResume(p.lastAgentRestore); exact != nil {
					if exact.Kind == det.Kind && exact.SessionID != "" {
						p.agent = exact
						p.restoreCommand = exact.Resume
						return false
					}
					det = exactSweetDetection(det, exact)
				}
			}
		}
		if p.agent != nil && p.agent.Kind == det.Kind && p.agent.SessionID == det.SessionID {
			return false
		}
		p.agent = det
		p.restoreCommand = det.Resume
		p.lastAgentRestore = det.Resume
		return true
	}
	if p.agent != nil {
		p.agent = nil
		p.restoreCommand = p.baseRestore
		return true
	}
	return false
}

// applyAgentScan applies a process-table detection only when it still
// belongs to the pane's current launch and the pane is awake. A scan that
// began before the pane slept, closed or relaunched can finish after the
// agent exits, when only its child is left in the group; that stale answer
// must not replace the agent or its resume command.
func (p *pane) applyAgentScan(det *agentDetection, launch uint64) bool {
	if p == nil || p.dormant || p.closing || p.launchID.Load() != launch {
		return false
	}
	return p.applyAgent(det)
}

// adoptSession records the conversation an agent says it is in, so the pane
// can come back to that exact session rather than the newest one in the
// directory.
func (p *pane) adoptSession(kind agentKind, session string) {
	resume := kind.resume(session)
	if len(resume) == 0 {
		return
	}
	p.sawAgent = true
	p.agent = &agentDetection{Kind: kind, SessionID: session, Resume: resume}
	p.restoreCommand = resume
	p.lastAgentRestore = resume
}

// savedCommand is what the next launch runs. An agent's resume command wins
// even after the agent exited: an update restart kills the agents first, and
// saving the bare shell there is what made every pane come back empty.
func (p *pane) savedCommand() []string {
	if len(p.lastAgentRestore) > 0 {
		return p.lastAgentRestore
	}
	return p.restoreCommand
}

// exitAbnormal reports whether the pane's program ended with a non-zero exit
// code or a signal, rather than exiting normally.
func (p *pane) exitAbnormal() bool {
	return p.exitSignal != "" || p.exitCode != 0
}

// exitReason describes how the pane's program ended, for the exited banner.
func (p *pane) exitReason() string {
	if p.exitSignal != "" {
		return locales.PaneExitSignal(p.exitSignal)
	}
	if p.exitCode != 0 {
		return locales.PaneExitCode(strconv.Itoa(p.exitCode))
	}
	return locales.PaneExitNormal()
}

// A dormant pane has no terminal to type into yet: the text waits for the
// frame that wakes it, so a command sent to a session nobody has opened is
// not lost to a nil terminal.
func (p *pane) send(text string) {
	if p.term == nil {
		return
	}
	p.term.Send([]byte(text))
}

func (p *pane) text() string {
	if p.term == nil {
		return ""
	}
	return p.term.Text()
}

func (p *pane) close() {
	if p.ws != nil {
		p.ws.stopStageMirror(p)
	}
	if p.sweet != nil {
		p.sweet.close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(syscall.SIGHUP)
	}
	if p.ptmx != nil {
		_ = p.ptmx.Close()
	}
	if p.term != nil {
		_ = p.term.Close()
	}
}

// cleanEnvironment drops stale host markers when the app was
// started from inside one. Without this every pane inherits them, and a
// `claude` started there believes it is a child session: it keeps the host's
// provider variables instead of loading ~/.claude/settings.json.
func cleanEnvironment(env []string) []string {
	host := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "CLAUDECODE=") {
			host = true
			break
		}
	}
	if !host {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch {
		case key == "CLAUDECODE", key == "CLAUDE_PID", key == "CLAUDE_EFFORT",
			strings.HasPrefix(key, "CLAUDE_CODE_"),
			strings.HasPrefix(key, "CLAUDE_AGENT_SDK_"),
			strings.HasPrefix(key, "ANTHROPIC_"):
			continue
		}
		out = append(out, kv)
	}
	return out
}

// A pane runs `zsh -lc`, a login shell: it reads profile files but not
// ~/.zshrc, where many tools (claude among them) add their directory to
// PATH. Opened from Finder, gexi also inherits launchd's short PATH, so
// those tools vanish from every pane. The user's interactive shell knows
// the real PATH; ask it once, with a deadline, and keep the inherited PATH
// if it does not answer.
//
// Only an answer is kept. The probe runs as the app launches, which after a
// cold boot is while every login file is still being read for the first
// time; a shell that missed its deadline there used to leave the empty
// answer cached for the life of the app, so every restored pane ran
// `zsh -lc` with launchd's PATH and lost the tools ~/.zshrc adds — amp
// among them — until gexi was relaunched. A miss now asks again, after a
// pause long enough that a slow or broken rc cannot stall each pane start.

const (
	pathProbeStart = "__GEXI_PATH__"
	pathProbeEnd   = "__GEXI_PATH_END__"
	pathProbeRetry = 30 * time.Second
)

type pathProbeCache struct {
	sync.Mutex
	path     string
	failedAt time.Time
}

// get answers with the interactive shell's PATH, asking the probe until one
// answers and keeping that answer for the rest of the run.
func (c *pathProbeCache) get(probe func() string) string {
	c.Lock()
	defer c.Unlock()
	if c.path != "" {
		return c.path
	}
	if !c.failedAt.IsZero() && time.Since(c.failedAt) < pathProbeRetry {
		return ""
	}
	c.path = probe()
	if c.path == "" {
		c.failedAt = time.Now()
	}
	return c.path
}

var interactivePathCache pathProbeCache

func interactivePath() string {
	return interactivePathCache.get(func() string {
		if v := probeInteractivePath(); v != "" {
			saveInteractivePath(v)
			return v
		}
		return savedInteractivePath()
	})
}

// savedInteractivePath is the answer the probe last gave on this Mac. The
// deadline is not a promise about a machine's first minute, and a pane that
// starts on launchd's PATH runs `zsh -lc "amp threads continue …"` straight
// into `command not found`. Last run's answer is the right one until a fresh
// one replaces it.
func savedInteractivePath() string {
	b, err := os.ReadFile(interactivePathFile())
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if !strings.Contains(v, "/") {
		return ""
	}
	return v
}

func saveInteractivePath(v string) {
	path := interactivePathFile()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(v), 0o600)
}

func interactivePathFile() string {
	return filepath.Join(supportDir(), "interactive-path")
}

func probeInteractivePath() string {
	// A pane waits for this answer rather than starting without the tools it
	// adds, and a cold boot has been seen to need more than the 3s this used
	// to allow.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probe := "printf '" + pathProbeStart + "%s" + pathProbeEnd + "' \"$PATH\""
	cmd := exec.CommandContext(ctx, loginShell(), "-ilc", probe)
	cmd.Env = cleanEnvironment(os.Environ())
	cmd.WaitDelay = time.Second
	cmd.Stderr = io.Discard
	out, _ := cmd.Output()

	s := string(out)
	start := strings.Index(s, pathProbeStart)
	end := strings.Index(s, pathProbeEnd)
	if start < 0 || end <= start {
		return ""
	}
	if v := s[start+len(pathProbeStart) : end]; strings.Contains(v, "/") {
		return v
	}
	return ""
}

// mergePaths puts the shell's directories first, then any the inherited
// environment has and the shell did not, so a probe that came back short
// never removes what already worked.
func mergePaths(shell, inherited string) string {
	if shell == "" {
		return inherited
	}
	seen := make(map[string]bool)
	out := make([]string, 0, strings.Count(shell, ":")+1)
	for _, path := range []string{shell, inherited} {
		for _, dir := range strings.Split(path, ":") {
			if dir == "" || seen[dir] {
				continue
			}
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return strings.Join(out, ":")
}

// withPath rewrites env's PATH to what the interactive shell sets up.
func withPath(shellPath string, env []string) []string {
	if shellPath == "" {
		return env
	}
	for i, kv := range env {
		if key, value, ok := strings.Cut(kv, "="); ok && key == "PATH" {
			env[i] = "PATH=" + mergePaths(shellPath, value)
			return env
		}
	}
	return append(env, "PATH="+mergePaths(shellPath, ""))
}

func withInteractivePath(env []string) []string {
	return withPath(interactivePath(), env)
}

// wakePane starts a dormant pane's program. It runs on the frame that first
// draws the pane, so the cost of a shell and an agent lands on the session the
// user opened rather than on the launch. A pane that fails to start keeps its
// place and says why, instead of vanishing from the layout.
func (w *workspace) wakePane(p *pane) {
	if p == nil || !p.dormant || p.worktreePending.Load() {
		return
	}
	if p.sweet != nil {
		// Native Sweet App panes are started by sweetApp.ensureStarted on the
		// first drawn frame; they have no terminal command to resume.
		p.dormant = false
		p.exited = false
		p.wakeErr = nil
		return
	}
	command := p.command
	if len(command) == 0 {
		// A corrupted saved layout can lose a terminal pane's command; fall
		// back to a login shell instead of launching an empty argv.
		command = []string{loginShell(), "-l"}
		p.command = append([]string(nil), command...)
	}
	// A sleeping pane keeps the command it had before; its folder may have
	// moved since (a shell cd, a worktree change), so drop a session that
	// belongs to another folder before resolving the launch.
	command = dropForeignSweetSession(command, p.initialDir)
	p.command = append([]string(nil), command...)
	resolved := resolveAgentCommand(command)
	launch := resolved.launch
	if paneRunsAgent(resolved.launch) {
		launch = withShellFallback(resolved.launch)
	}
	if sweetExecutable() == "sweet" && paneRunsSweet(launch) {
		done := w.ensureSweetAutoInstall(false)
		_, err := w.sweetAutoInstallStatus()
		switch {
		case done != nil:
			p.wakeErr = errors.New(locales.SettingsSweetInstalling())
		case err != nil:
			p.wakeErr = errors.New(locales.SettingsSweetInstallFailed(err.Error()))
		default:
			p.wakeErr = errors.New(locales.SettingsSweetInstalling())
		}
		return
	}
	p.dormant = false
	p.exited = false
	p.exitCode = 0
	p.exitSignal = ""
	p.wakeErr = nil
	snapshot := ""
	if w.settings.RestoreScreen {
		snapshot = loadSnapshot(p.ID)
	}
	if err := p.wake(launch, p.initialDir, snapshot); err != nil {
		p.wakeErr = err
		w.invalidate()
	}
}
