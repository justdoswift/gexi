package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The Sweet App pane is Sweet without a terminal. It drives the same Pi RPC
// process Sweet's own TUI does and draws the conversation with Gexi's own
// mygo views: typeset answers, a composer, and the task context folded into
// the composer as one quiet strip instead of a separate column.

type sweetChecklistItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

func (it sweetChecklistItem) completed() bool { return it.Status == "completed" }

func parseSweetChecklist(raw json.RawMessage) ([]sweetChecklistItem, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var payload struct {
		Todos   []sweetChecklistItem `json:"todos"`
		Details json.RawMessage      `json:"details"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, false
	}
	if payload.Todos != nil {
		out := make([]sweetChecklistItem, 0, len(payload.Todos))
		for _, it := range payload.Todos {
			text := strings.TrimSpace(it.Text)
			if text == "" {
				continue
			}
			status := it.Status
			if status != "in_progress" && status != "completed" {
				status = "pending"
			}
			out = append(out, sweetChecklistItem{Text: text, Status: status})
		}
		return out, true
	}
	if len(payload.Details) > 0 {
		return parseSweetChecklist(payload.Details)
	}
	return nil, false
}

func sweetContextTokens(u *piUsage) int {
	if u == nil {
		return 0
	}
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// sweetModel is one entry of Pi's model list, as get_available_models
// returns it.
type sweetModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     bool   `json:"reasoning"`
}

// sweetTurnUsage is one turn's summed provider usage.
type sweetTurnUsage struct {
	Input      int
	Output     int
	CacheRead  int
	CacheWrite int
	Total      int
	Provider   string
	Model      string
}

// sweetTurnMetrics is the completed turn's timing and usage, shown in the
// done header's tooltip and the usage popover.
type sweetTurnMetrics struct {
	Total      time.Duration
	ModelTime  time.Duration
	ToolTime   time.Duration
	FirstToken time.Duration
	Speed      float64
	SpeedOK    bool
	Usage      sweetTurnUsage
}

// sweetPaneTitle is the sidebar/title name for a Sweet App pane: a name set
// by hand (or /name), Pi's session name, else the first prompt, matching how
// TUI sessions are named.
func sweetPaneTitle(p *pane) string {
	if p == nil {
		return locales.NewSweetApp()
	}
	if title := strings.TrimSpace(p.Label); title != "" {
		return title
	}
	if p.sweet != nil {
		if name := strings.TrimSpace(p.sweet.sessionName); name != "" {
			return name
		}
		for _, m := range p.sweet.msgs {
			if m.FromUser && strings.TrimSpace(m.Text) != "" {
				title := strings.Join(strings.Fields(m.Text), " ")
				if r := []rune(title); len(r) > 36 {
					title = string(r[:36]) + "…"
				}
				return title
			}
		}
	}
	return locales.NewSweetApp()
}

// sweetAttachment is one file or image picked for the next prompt.
type sweetAttachment struct {
	Path  string
	Name  string
	Image bool
}

// sweetSlashCommand is one entry in the composer's slash-command palette.
type sweetSlashCommand struct {
	Name        string
	Description string
	ArgHint     string
	Builtin     bool
}

// sweetConversation is another Sweet App conversation the composer can
// mention with @.
type sweetConversation struct {
	Pane  *pane
	Title string
	Msgs  []paneMessage
	// SessionFile is the Pi log of a terminal Sweet session, read only when
	// that conversation is actually mentioned.
	SessionFile string
}

// sweetMention is a conversation picked from the @ picker, shown as a chip
// inside the composer instead of raw "@title" text.
type sweetMention struct {
	Title string
}

// sweetPendingPrompt is a submitted message held while automatic compaction
// runs; it is sent once compaction succeeds or returned to the composer on
// failure.
type sweetPendingPrompt struct {
	text     string
	atts     []sweetAttachment
	mentions []sweetMention
}

// sweetApp is the state of one native Sweet App pane. Everything in it is
// owned by the main thread; the RPC goroutine posts back through onMain.
type sweetStreamReveal struct {
	src   string
	shown int
	carry float64
	last  time.Time
}

type sweetApp struct {
	ws   *workspace
	pane *pane

	starting bool
	started  bool
	exited   bool
	errText  string
	rpc      *piClient
	// backend is the agent runtime this chat last ran on: sweet-go.
	backend string

	// sessionID/sessionFile name the Pi session this pane resumes, persisted
	// with the transcript so sleep and app restarts continue the same chat.
	sessionID   string
	sessionFile string
	persist     bool
	// gen invalidates callbacks from an older Pi process after sleep/close.
	gen uint64

	msgs         []paneMessage
	stream       paneMessage
	streaming    string
	streamReveal sweetStreamReveal
	// steerMsgs are user messages sent while the turn is still running. They
	// show under the streaming answer and move into msgs before the next
	// assistant step, so the transcript keeps the order the user spoke in.
	steerMsgs   []paneMessage
	sessionName string
	// turnText accumulates the assistant text of the steps already finished
	// in the current turn; the turn becomes one reply only when it settles.
	turnText        string
	turnAnswerStart int
	busy            bool
	status          string
	turnStart       time.Time

	// Current turn's timing and usage accumulation.
	turnModelTime  time.Duration
	turnToolTime   time.Duration
	turnFirstToken time.Duration
	turnSpeed      float64
	turnSpeedOK    bool
	turnUsage      sweetTurnUsage
	toolStarts     map[string]time.Time
	// outBytes counts the record bytes this pane has handled, so the idle
	// sleeper can tell a hidden Sweet App is still producing output.
	outBytes int64

	// Reply timing for the speed readout: stepStart is when the current
	// assistant reply began, firstDeltaAt the first output of any kind,
	// firstTextAt the first answer text, and speed the last measured reply's
	// output speed in tokens per second.
	stepStart     time.Time
	firstDeltaAt  time.Time
	firstTextAt   time.Time
	firstReasonAt time.Time
	speed         float64
	speedOK       bool
	// The badge holds its displayed speed, colour and icon for at least
	// sweetSpeedBadgeHold so live estimates near a band edge cannot flicker.
	speedShown   float64
	speedShownOK bool
	speedShownAt time.Time

	draft       string
	// pasteInsert is a cleaned paste waiting for the composer to insert it, as
	// OnPaste runs between frames: the view does the insert with ReplaceText.
	pasteInsert  string
	pastePending bool
	attachments []sweetAttachment
	mentions    []sweetMention
	// slashCmd is a slash command picked from the palette: it shows as a chip
	// inside the composer and goes back in front of draft when the prompt is sent.
	slashCmd                      string
	slashExtra                    []sweetSlashCommand
	slashOpen, slashDismissed     bool
	slashSel                      int
	slashQuery                    string
	slashScroll                   ui.ScrollState
	mentionOpen, mentionDismissed bool
	focusedOnce                   bool
	wantFocus                     bool

	checklist      []sweetChecklistItem
	checklistOpen  bool
	subagentCalls  []sweetSubagentCall
	subagentsOpen  bool
	files          []string
	fileSet        map[string]bool
	model          string
	modelID        string
	modelProvider  string
	modelVendor    string
	models         []sweetModel
	modelOpen      bool
	modelLoading   bool
	modelErr       string
	modelSeq       int
	modelScroll    ui.ScrollState
	thinkingLevel  string
	thinkingLevels []string
	contextTokens  int
	contextWindow  int
	// compacting covers an automatic or manual /compact in flight;
	// compactionErr remembers the last failure so auto-compaction does not
	// retry in a loop, matching Sweet's own TUI.
	compacting        bool
	compactionErr     string
	compactionStarted time.Time
	compactionPct     int
	compactionAuto    bool
	pendingPrompt     *sweetPendingPrompt

	list           ui.ListState
	listReady      bool
	toEnd          bool
	historyLoading bool
	// composerH is the measured height of the floating composer, used to keep
	// the transcript's end above the input card while its sides stay visible.
	composerH float32
}

func newSweetApp(ws *workspace, p *pane) *sweetApp {
	a := &sweetApp{ws: ws, pane: p}
	if ws != nil {
		a.composerH = ws.sweetComposerH
	}
	if p != nil {
		if p.ID == "" {
			p.ID = newID()
		}
		a.sessionID = p.ID
	}
	return a
}

func newSweetAppPane(ws *workspace, id, dir string) *pane {
	if id == "" {
		id = newID()
	}
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	p := &pane{
		ID:         id,
		openedAt:   time.Now(),
		initialDir: dir,
		ws:         ws,
	}
	p.sweet = newSweetApp(ws, p)
	p.sweet.persist = true
	p.sweet.loadHistory()
	return p
}

// newSweetAppSession opens a Sweet App pane in the project folder, beside
// the sessions in its row.
func (w *workspace) newSweetAppSession(pr *project) {
	if pr == nil || pr.remote != nil {
		return
	}
	p := newSweetAppPane(w, "", pr.Dir)
	s := &session{ID: newID(), Root: leaf(p), lastActive: time.Now()}
	pr.Sessions = append(pr.Sessions, s)
	w.SelectedSession = s.ID
	w.trimWorkspaceCaches()
	w.trimHiddenScrollback()
	w.pruneColdHistory()
	w.syncStageMirrors()
	delete(w.collapsed, pr.ID)
	w.FocusedPane = p.ID
	w.focusReq = p.ID
	w.invalidate()
	w.scheduleSave()
	w.refreshGit()
}

func (a *sweetApp) ensureStarted() {
	if a == nil || a.started || a.starting || a.exited || a.historyLoading {
		return
	}
	// A tester frame has no window: the view is drawn from state alone.
	if a.ws == nil || a.ws.win == nil {
		return
	}
	a.start()
}

func (a *sweetApp) start() {
	if a == nil || a.starting || a.started || a.historyLoading {
		return
	}
	if a.rpc != nil {
		old := a.rpc
		a.rpc = nil
		go func() { _ = old.Close() }()
	}
	if !sweetSessionIDValid(a.sessionID) && a.pane != nil && sweetSessionIDValid(a.pane.ID) {
		a.sessionID = a.pane.ID
	}
	a.gen++
	gen := a.gen
	a.starting = true
	a.errText = ""
	dir := a.pane.dir()
	sessionID, sessionFile := a.sessionID, a.sessionFile
	paneID := ""
	if a.pane != nil {
		paneID = a.pane.ID
	}
	w := a.ws
	if w == nil {
		a.starting = false
		return
	}
	go func() {
		rpc, err := startPiClient(dir, sessionID, sessionFile, paneID)
		w.onMain(func() {
			if a.gen != gen {
				if rpc != nil {
					go func() { _ = rpc.Close() }()
				}
				return
			}
			a.starting = false
			if err != nil {
				a.errText = err.Error()
				w.invalidate()
				return
			}
			if a.busy || a.status != "" || a.turnText != "" || a.streaming != "" {
				// The Pi process is a direct child and does not outlive a
				// restart, so a saved live turn has no events coming to
				// settle it. Clear it instead of leaving a stuck Stop state.
				a.clearTurn()
				a.busy = false
				a.status = ""
				a.saveHistory()
			}
			a.backend = sweetGoRuntime
			a.rpc = rpc
			a.started = true
			a.exited = false
			w.invalidate()
			go a.loadState(gen, rpc)
			go a.loadSweetHistory(gen, rpc)
			go a.pump(gen, rpc)
		})
	}()
}

func (a *sweetApp) retry() {
	if a == nil || a.starting {
		return
	}
	a.stop()
	a.errText = ""
	a.start()
}

type sweetPiState struct {
	Model *struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Provider      string `json:"provider"`
		ContextWindow int    `json:"contextWindow"`
	} `json:"model"`
	ThinkingLevel string `json:"thinkingLevel"`
	SessionName   string `json:"sessionName"`
	SessionID     string `json:"sessionId"`
	SessionFile   string `json:"sessionFile"`
}

func fetchSweetPiState(ctx context.Context, rpc *piClient) (*sweetPiState, error) {
	if rpc == nil {
		return nil, fmt.Errorf("no pi session")
	}
	resp, err := rpc.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		return nil, err
	}
	if !resp.Success {
		if resp.Error != "" {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		return nil, fmt.Errorf("get_state failed")
	}
	var state sweetPiState
	if json.Unmarshal(resp.Data, &state) != nil {
		return nil, fmt.Errorf("invalid state")
	}
	if state.Model == nil {
		return nil, fmt.Errorf("missing model")
	}
	return &state, nil
}

func (a *sweetApp) loadState(gen uint64, rpc *piClient) {
	if rpc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := fetchSweetPiState(ctx, rpc)
	if err != nil {
		return
	}
	rawName := state.Model.Name
	model, window := sweetModelDisplayName(rawName, state.Model.ID), state.Model.ContextWindow
	vendor := sweetModelVendor(state.Model.Provider, state.Model.ID, rawName)
	w := a.ws
	if w == nil || w.win == nil {
		return
	}
	w.onMain(func() {
		if a.gen != gen || a.rpc != rpc {
			return
		}
		a.model = model
		a.modelID = state.Model.ID
		a.modelProvider = state.Model.Provider
		a.modelVendor = vendor
		a.contextWindow = window
		if state.ThinkingLevel != "" {
			a.thinkingLevel = state.ThinkingLevel
		}
		a.sessionName = state.SessionName
		if sweetSessionIDValid(state.SessionID) {
			a.sessionID = state.SessionID
		}
		a.sessionFile = state.SessionFile
		a.saveHistory()
		w.invalidate()
		a.prefetchModels(gen, rpc)
		a.prefetchCommands(gen, rpc)
	})
}

func (a *sweetApp) pump(gen uint64, rpc *piClient) {
	w := a.ws
	if rpc == nil {
		return
	}
	for {
		select {
		case rec, ok := <-rpc.Events():
			if !ok {
				return
			}
			if w == nil || w.win == nil {
				continue
			}
			w.onMain(func() {
				if a.gen != gen || a.rpc != rpc {
					return
				}
				a.handle(rec)
				w.invalidate()
			})
		case <-rpc.Done():
			if w == nil || w.win == nil {
				return
			}
			w.onMain(func() {
				if a.gen != gen || a.rpc != rpc {
					return
				}
				if strings.TrimSpace(a.streaming) != "" {
					a.turnText = sweetAppendTurnText(a.turnText, a.streaming)
					a.streaming = ""
				}
				if a.turnText != "" {
					a.finalizeTurn()
				}
				a.rpc = nil
				a.exited = true
				a.busy = false
				a.status = ""
				if a.errText == "" {
					a.errText = strings.TrimSpace(rpc.stderrText())
				}
				a.saveHistory()
				w.invalidate()
			})
			return
		}
	}
}

func (a *sweetApp) close() {
	if a == nil {
		return
	}
	a.saveHistory()
	if a.rpc != nil {
		_ = a.rpc.Close()
	}
	a.stop()
}

func (a *sweetApp) isEmpty() bool {
	return len(a.msgs) == 0 && a.streaming == "" && a.turnText == "" && !a.busy && !a.compacting
}

func (a *sweetApp) checklistCounts() (done, total int) {
	for _, it := range a.checklist {
		if it.completed() {
			done++
		}
	}
	return done, len(a.checklist)
}

func sweetContextPercent(tokens, window int) (int, bool) {
	if window <= 0 || tokens <= 0 {
		return 0, false
	}
	p := (tokens*100 + window/2) / window
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return p, true
}

func (a *sweetApp) contextPercent() (int, bool) {
	return sweetContextPercent(a.contextTokens, a.contextWindow)
}

// autoCompactPercent reads Sweet's own auto-compact threshold from the
// settings file the Agent settings row edits; 0 disables it.
func (a *sweetApp) autoCompactPercent() int {
	if a == nil || a.ws == nil {
		return 0
	}
	return readSweetAutoCompact(a.ws.sweetSettingsFile)
}

// shouldAutoCompact mirrors Sweet TUI's rule: a threshold is configured, the
// pane is idle and not already compacting or failed, and the known context
// usage is at or above the threshold.
func (a *sweetApp) shouldAutoCompact() bool {
	pct := a.autoCompactPercent()
	if pct < 1 || pct > 99 || a.busy || a.compacting || a.compactionErr != "" || a.rpc == nil {
		return false
	}
	percent, ok := a.contextPercent()
	return ok && percent >= pct
}

// maybeAutoCompact starts automatic compaction when context usage has reached
// the configured threshold. It runs after a settled turn, before a submitted
// prompt, and when the threshold changes.
func (a *sweetApp) maybeAutoCompact() bool {
	if !a.shouldAutoCompact() {
		return false
	}
	a.requestCompaction("", true)
	return true
}

// requestCompaction asks Pi to compact the session in the background.
// compaction_start/end drive the visible state and release any pending prompt.
func (a *sweetApp) requestCompaction(args string, auto bool) {
	rpc := a.rpc
	if rpc == nil {
		return
	}
	w := a.ws
	gen := a.gen
	pct, _ := a.contextPercent()
	a.compacting = true
	a.compactionErr = ""
	a.compactionStarted = time.Now()
	a.compactionPct = pct
	a.compactionAuto = auto
	a.contextTokens = 0
	a.status = locales.SweetAppCompacting()
	if w != nil {
		w.invalidate()
	}
	cmd := map[string]any{"type": "compact"}
	if strings.TrimSpace(args) != "" {
		cmd["customInstructions"] = args
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, cmd)
		if w == nil {
			return
		}
		if err != nil {
			w.onMain(func() {
				if a.gen == gen && a.rpc == rpc && a.compacting {
					a.finishCompactionFailure(err.Error(), false)
				}
			})
			return
		}
		if !resp.Success {
			msg := resp.Error
			if msg == "" {
				msg = "compaction failed"
			}
			w.onMain(func() {
				if a.gen == gen && a.rpc == rpc && a.compacting {
					a.finishCompactionFailure(msg, false)
				}
			})
		}
	}()
}

// sweetCompactionBenign reports whether Pi rejected a compaction only because
// the session is already compacted, which is a completed state, not a failure.
func sweetCompactionBenign(reason string) bool {
	detail := strings.TrimSpace(reason)
	lower := strings.ToLower(detail)
	for _, prefix := range []string{"compaction failed: ", "compaction cancelled: "} {
		if strings.HasPrefix(lower, prefix) {
			detail = strings.TrimSpace(detail[len(prefix):])
			break
		}
	}
	return strings.EqualFold(detail, "already compacted")
}

// addTranscriptNotice records an app-level event in the conversation, so a
// completed or failed compaction stays visible after its status clears.
func (a *sweetApp) addTranscriptNotice(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	a.msgs = append(a.msgs, paneMessage{Agent: agentSweet, Notice: true, Text: text, At: time.Now()})
}

// finishCompaction closes a compaction request, records its outcome in the
// transcript when there is one, and sends a prompt that waited behind it.
func (a *sweetApp) finishCompaction(note string) {
	a.compacting = false
	a.status = ""
	a.compactionErr = ""
	a.contextTokens = 0
	a.compactionStarted = time.Time{}
	a.compactionPct = 0
	a.compactionAuto = false
	if note != "" {
		a.addTranscriptNotice(note)
	}
	a.saveHistory()
	p := a.pendingPrompt
	a.pendingPrompt = nil
	if p != nil {
		a.attachments = p.atts
		a.mentions = p.mentions
		a.submit(p.text)
	}
}

// finishCompactionSuccess records the completed compaction in the transcript
// and sends a prompt that waited behind it. afterPct is the estimated usage
// after compaction; it is only shown when known.
func (a *sweetApp) finishCompactionSuccess(afterPct int, hasAfter bool) {
	label := locales.SweetAppContextCompacted()
	if a.compactionAuto {
		label = locales.SweetAppAutoContextCompacted()
	}
	if before := a.compactionPct; before > 0 && hasAfter {
		label = fmt.Sprintf("%s · %d%% → %d%%", label, before, afterPct)
	}
	a.finishCompaction(label)
}

// finishCompactionAlreadyCompacted closes a benign "already compacted"
// rejection and resumes any prompt that waited behind it.
func (a *sweetApp) finishCompactionAlreadyCompacted() {
	a.finishCompaction(locales.SweetAppContextAlreadyCompacted())
}

// finishCompactionFailure records a terminal failure so auto-compaction does
// not retry in a loop, notes it in the transcript, and returns any waiting
// prompt to the composer.
func (a *sweetApp) finishCompactionFailure(reason string, aborted bool) {
	a.compacting = false
	a.status = ""
	a.compactionStarted = time.Time{}
	a.compactionPct = 0
	a.compactionAuto = false
	reason = strings.TrimSpace(reason)
	if reason == "" {
		if aborted {
			reason = "cancelled"
		} else {
			reason = "compaction failed"
		}
	}
	a.compactionErr = reason
	detail := reason
	lower := strings.ToLower(detail)
	for _, prefix := range []string{"compaction failed: ", "compaction cancelled: "} {
		if strings.HasPrefix(lower, prefix) {
			detail = strings.TrimSpace(detail[len(prefix):])
			break
		}
	}
	note := locales.SweetAppCompactionFailed()
	if aborted {
		note = locales.SweetAppCompactionCancelled()
	}
	if detail != "" && !strings.EqualFold(detail, "cancelled") && !strings.EqualFold(detail, "compaction failed") && detail != note {
		note += " · " + detail
	}
	a.addTranscriptNotice(note)
	a.saveHistory()
	if a.ws != nil {
		a.ws.flash(locales.SweetAppError() + reason)
	}
	if p := a.pendingPrompt; p != nil {
		a.pendingPrompt = nil
		if strings.TrimSpace(a.draft) != "" && p.text != "" {
			a.draft += "\n" + p.text
		} else if p.text != "" {
			a.draft = p.text
		}
		if len(p.atts) > 0 {
			a.attachments = append(append([]sweetAttachment(nil), p.atts...), a.attachments...)
		}
		if len(p.mentions) > 0 {
			a.mentions = append(append([]sweetMention(nil), p.mentions...), a.mentions...)
		}
		a.wantFocus = true
	}
}

// maybeAutoCompactSweetApps refreshes every Sweet App pane after the
// auto-compact threshold changes, so a pane already over the new threshold
// starts compacting without waiting for the next turn.
func (w *workspace) maybeAutoCompactSweetApps() {
	if w == nil {
		return
	}
	for _, pr := range w.Projects {
		if pr == nil || pr.remote != nil {
			continue
		}
		for _, ss := range pr.Sessions {
			if ss == nil || ss.Root == nil {
				continue
			}
			for _, p := range ss.Root.panes() {
				if p != nil && p.sweet != nil {
					p.sweet.maybeAutoCompact()
				}
			}
		}
	}
}

func (a *sweetApp) statusText() string {
	if strings.TrimSpace(a.status) != "" {
		return a.status
	}
	return locales.SweetAppThinking()
}

// sweetEstimateTokens approximates the token count of streamed text when the
// provider has not reported usage yet: CJK characters count as about one
// token, other text as about four characters per token.
func sweetEstimateTokens(s string) int {
	cjk, other := 0, 0
	for _, r := range s {
		if r >= 0x2E80 {
			cjk++
		} else {
			other++
		}
	}
	n := cjk + (other+3)/4
	if n < 1 && strings.TrimSpace(s) != "" {
		return 1
	}
	return n
}

// sweetMeasuredReplySpeed measures one reply's output speed the way Sweet's
// own TUI does: its output tokens over the decode window, from its first
// output to its end. Replies whose stream is too short to time tell no speed.
func sweetMeasuredReplySpeed(output, reasoning int, total, ttft, think, firstText time.Duration) (float64, bool) {
	ms, t := total.Milliseconds(), ttft.Milliseconds()
	if t <= 0 {
		return 0, false
	}
	tokens, start := output, t
	if reasoning > 0 && firstText > 0 {
		switch {
		case think <= 0:
			tokens, start = output-reasoning, firstText.Milliseconds()
		case reasoning > output:
			return 0, false
		case think.Milliseconds() < start:
			start = think.Milliseconds()
		}
	}
	w := ms - start
	if tokens <= 0 || w < 100 || int64(tokens)*1000 > 10000*w {
		return 0, false
	}
	return float64(int64(tokens)*1000) / float64(w), true
}

// measuredSpeed is the reply just finished: its usage and the timestamps the
// events recorded since its message_start.
func (a *sweetApp) measuredSpeed(output, reasoning int, end time.Time) (float64, bool) {
	if output <= 0 || a.stepStart.IsZero() || a.firstDeltaAt.IsZero() {
		return 0, false
	}
	total := end.Sub(a.stepStart)
	ttft := a.firstDeltaAt.Sub(a.stepStart)
	think := time.Duration(0)
	if !a.firstReasonAt.IsZero() {
		think = a.firstReasonAt.Sub(a.stepStart)
	}
	firstText := time.Duration(0)
	if !a.firstTextAt.IsZero() {
		firstText = a.firstTextAt.Sub(a.stepStart)
	}
	return sweetMeasuredReplySpeed(output, reasoning, total, ttft, think, firstText)
}

// currentSpeed is the live estimate while text streams, and the last measured
// reply's speed otherwise, so the readout stays put once a turn is done.
func (a *sweetApp) currentSpeed(now time.Time) (float64, bool) {
	if a.busy && a.streaming != "" && !a.firstTextAt.IsZero() {
		if elapsed := now.Sub(a.firstTextAt); elapsed >= 100*time.Millisecond {
			if tokens := sweetEstimateTokens(a.streaming); tokens > 0 {
				if sp := float64(tokens) / elapsed.Seconds(); sp > 0 && sp <= 10000 {
					return sp, true
				}
			}
		}
	}
	if a.speedOK {
		return a.speed, true
	}
	return 0, false
}

const sweetSpeedBadgeHold = 2 * time.Second

// displaySpeed latches the value the speed badge shows so its icon and colour
// switch at most once every two seconds. A single element's first reading is
// adopted at once; a new value waits for the hold to pass.
func (a *sweetApp) displaySpeed(now time.Time, speed float64, ok bool) (float64, bool) {
	if a.speedShownAt.IsZero() {
		a.speedShown, a.speedShownOK, a.speedShownAt = speed, ok, now
		return speed, ok
	}
	if elapsed := now.Sub(a.speedShownAt); elapsed >= 0 && elapsed < sweetSpeedBadgeHold {
		return a.speedShown, a.speedShownOK
	}
	a.speedShown, a.speedShownOK, a.speedShownAt = speed, ok, now
	return speed, ok
}

// sweetSpeedColor is Sweet's five-band speed palette: red below 50 tokens a
// second, orange 50-99.9, green 100-149.9, cyan 150-249.9, blue at 250 and up.
func sweetSpeedColor(speed float64) ui.Color {
	if speed < 200 {
		return ui.RGB(0x9a, 0x9a, 0xa2)
	}
	// 200–300 runs a smooth cyan → blue → violet gradient. It is quantized
	// to 5-token steps so the tinted icon cache stays bounded while the
	// colour still eases up with the measured speed.
	t := min(max((speed-200)/100, 0), 1)
	t = math.Round(t*20) / 20
	cyan := ui.RGB(0x0e, 0xa5, 0xc6)
	blue := ui.RGB(0x3b, 0x82, 0xf6)
	violet := ui.RGB(0xa8, 0x55, 0xf7)
	if t <= 0.5 {
		return cyan.MixOklab(blue, float32(t*2))
	}
	return blue.MixOklab(violet, float32((t-0.5)*2))
}

// sweetBeamColors is the pair the border beam runs for a speed: the first
// beam wears the speed's own colour, the second a lighter mix of it.
func sweetBeamColors(speed float64, ok bool, accent ui.Color) (ui.Color, ui.Color) {
	if !ok {
		return accent, accent.MixOklab(ui.RGB(255, 255, 255), 0.35)
	}
	base := sweetSpeedColor(speed)
	return base, base.MixOklab(ui.RGB(255, 255, 255), 0.35)
}

// sweetSpeedIcon names the figure icon for a speed, from slowest to fastest:
// rolling, rolling at running pace, running, outdoor cycle, car, airplane.
func sweetSpeedIcon(speed float64, ok bool) string {
	if !ok || speed < 50 {
		return "speed-roll"
	}
	switch {
	case speed < 100:
		return "speed-roll-pace"
	case speed < 150:
		return "speed-run"
	case speed < 200:
		return "speed-cycle"
	case speed < 250:
		return "speed-car"
	default:
		return "speed-plane"
	}
}

func sweetFormatSpeed(speed float64, ok bool) string {
	unit := locales.SweetAppSpeedUnit()
	if !ok {
		return "-- " + unit
	}
	switch {
	case speed < 999.5:
		return fmt.Sprintf("%.0f %s", speed, unit)
	case speed < 99950:
		return fmt.Sprintf("%.1fK %s", speed/1000, unit)
	default:
		return fmt.Sprintf("%.0fK %s", speed/1000, unit)
	}
}

func sweetElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1f%s", d.Seconds(), locales.SweetAppSecondsUnit())
	}
	total := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

func sweetShortTokens(n int) string {
	switch {
	case n >= 1000000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		v := float64(n) / 1000
		if v == math.Trunc(v) {
			return fmt.Sprintf("%.0fK", v)
		}
		return fmt.Sprintf("%.1fK", v)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// toggleModelPicker opens the list of models Pi can switch to, or closes it.
func (a *sweetApp) toggleModelPicker() {
	if a.rpc == nil || !a.started {
		return
	}
	a.modelSeq++
	seq := a.modelSeq
	if a.modelOpen {
		a.modelOpen = false
		a.modelLoading = false
		a.ws.invalidate()
		return
	}
	a.checklistOpen = false
	a.modelOpen = true
	a.modelLoading = len(a.models) == 0
	a.modelErr = ""
	a.ws.invalidate()
	rpc := a.rpc
	w := a.ws
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, map[string]any{"type": "get_available_models"})
		var models []sweetModel
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if !resp.Success {
			msg = resp.Error
		} else {
			var data struct {
				Models []sweetModel `json:"models"`
			}
			if json.Unmarshal(resp.Data, &data) == nil {
				models = data.Models
			}
			if len(models) == 0 {
				msg = locales.SweetAppNoModels()
			}
		}
		var levels []string
		if lr, lerr := rpc.Call(ctx, map[string]any{"type": "get_available_thinking_levels"}); lerr == nil && lr.Success {
			var ld struct {
				Levels []string `json:"levels"`
			}
			if json.Unmarshal(lr.Data, &ld) == nil {
				levels = ld.Levels
			}
		}
		level := ""
		if st, serr := fetchSweetPiState(ctx, rpc); serr == nil && st != nil {
			level = st.ThinkingLevel
		}
		if w.win == nil {
			return
		}
		w.onMain(func() {
			if seq != a.modelSeq || !a.modelOpen {
				return
			}
			a.modelLoading = false
			if len(models) > 0 {
				a.models = models
				a.modelErr = ""
			} else if len(a.models) == 0 {
				a.modelErr = msg
			}
			if len(levels) > 0 {
				a.thinkingLevels = levels
			}
			if level != "" {
				a.thinkingLevel = level
			}
			w.invalidate()
		})
	}()
}

// prefetchModels warms the selector's model list once the pane has started,
// so the first open is instant instead of waiting on an RPC round trip.
func (a *sweetApp) prefetchModels(gen uint64, rpc *piClient) {
	if rpc == nil {
		return
	}
	w := a.ws
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, map[string]any{"type": "get_available_models"})
		if err != nil || !resp.Success {
			return
		}
		var data struct {
			Models []sweetModel `json:"models"`
		}
		if json.Unmarshal(resp.Data, &data) != nil || len(data.Models) == 0 {
			return
		}
		if w.win == nil {
			return
		}
		w.onMain(func() {
			if a.gen != gen || a.rpc != rpc {
				return
			}
			a.models = data.Models
			if a.modelOpen {
				a.modelLoading = false
				w.invalidate()
			}
		})
	}()
}

// chooseModel switches Pi to m and remembers it for the composer's model
// button and the context window gauge.
func (a *sweetApp) chooseModel(m sweetModel) {
	rpc := a.rpc
	if rpc == nil {
		return
	}
	a.modelSeq++
	a.modelOpen = false
	a.modelLoading = false
	a.modelErr = ""
	w := a.ws
	w.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, map[string]any{
			"type":     "set_model",
			"provider": m.Provider,
			"modelId":  m.ID,
		})
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if !resp.Success {
			msg = resp.Error
		}
		if w.win == nil {
			return
		}
		w.onMain(func() {
			if msg != "" {
				w.flash(locales.SweetAppModelSwitchFailed() + msg)
				return
			}
			a.modelID, a.modelProvider = m.ID, m.Provider
			a.modelVendor = sweetModelVendor(m.Provider, m.ID, m.Name)
			a.model = sweetModelDisplayName(m.Name, m.ID)
			if m.ContextWindow > 0 {
				a.contextWindow = m.ContextWindow
			}
			w.invalidate()
		})
	}()
}

// sweetModelDisplayName is a model's display name without the provider
// suffix Pi's model list appends ("DeepSeek V4.1 Flash 1214 · OpenKodo"):
// the selector shows the provider as an icon instead.
func sweetModelDisplayName(name, id string) string {
	n := strings.TrimSpace(name)
	if i := strings.LastIndex(n, " · "); i > 0 {
		n = strings.TrimSpace(n[:i])
	}
	if n != "" {
		return n
	}
	return strings.TrimSpace(id)
}

// sweetModelVendor names the vendor whose mark the selector shows: the
// suffix of the raw model name when it carries one, else the id's gateway
// prefix ("openkodo/..." → "openkodo"), else the provider.
func sweetModelVendor(provider, id, name string) string {
	if i := strings.LastIndex(name, " · "); i >= 0 {
		if v := strings.TrimSpace(name[i+len(" · "):]); v != "" {
			return v
		}
	}
	if i := strings.Index(id, "/"); i > 0 {
		return id[:i]
	}
	return strings.TrimSpace(provider)
}

// sweetRecoloredLogo renders one of Gexi's provider marks with its cream
// strokes recoloured for the current surface: OpenKodo's and Command Code's
// marks are drawn cream for the dark usage island, which disappears on light
// paper.
func sweetRecoloredLogo(name, tint string) ui.ImageSource {
	key := "sweet-logo:" + name + "|" + tint
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	mark, ok := logoMarks[name]
	if !ok {
		return nil
	}
	body := strings.ReplaceAll(mark.body, "#F4F1EA", tint)
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="%s">%s</svg>`,
		mark.viewBox, tint, body,
	)
	src, err := ui.DecodeImage([]byte(svg))
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// sweetProviderLogo picks a provider's mark, if Gexi carries one, for the
// model selector. Unknown providers get the generic server glyph.
func sweetProviderLogo(provider string, tk tokens) ui.ImageSource {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return nil
	}
	ink := colorHex(tk.Foreground)
	switch {
	case strings.Contains(p, "anthropic"), strings.Contains(p, "claude"):
		return logoSource("claude", claudeBrand)
	case strings.Contains(p, "openai"), strings.Contains(p, "codex"):
		return logoSource("codex", ink)
	case strings.Contains(p, "deepseek"):
		return logoSource("deepseek", "#4D6BFE")
	case strings.Contains(p, "ollama"):
		return logoSource("ollama", ink)
	case strings.Contains(p, "vercel"):
		return logoSource("vercel", ink)
	case strings.Contains(p, "opencode"):
		return logoSource("opencode", ink)
	case strings.Contains(p, "openkodo"), strings.Contains(p, "kodo"):
		stroke := "#F4F1EA"
		if !tk.Dark {
			stroke = ink
		}
		return sweetRecoloredLogo("openkodo", stroke)
	case strings.Contains(p, "commandcode"):
		stroke := "#F4F1EA"
		if !tk.Dark {
			stroke = ink
		}
		return sweetRecoloredLogo("commandcode", stroke)
	case strings.Contains(p, "grok"), strings.Contains(p, "xai"):
		return logoSource("grok", ink)
	case strings.Contains(p, "devin"):
		return logoSource("devin", ink)
	case strings.Contains(p, "droid"):
		return logoSource("droid", ink)
	case strings.Contains(p, "perch"):
		return logoSource("perch", perchBrand)
	case strings.Contains(p, "amp"):
		return logoSource("amp", ink)
	case p == "pi" || strings.HasPrefix(p, "pi-") || strings.HasPrefix(p, "pi/"):
		return logoSource("pi", ink)
	}
	return nil
}

func sweetSlashBuiltins() []sweetSlashCommand {
	return []sweetSlashCommand{
		{Name: "model", Description: locales.SweetAppSlashModelDesc(), ArgHint: "[provider/model]", Builtin: true},
		{Name: "compact", Description: locales.SweetAppSlashCompactDesc(), ArgHint: "[instructions]", Builtin: true},
		{Name: "new", Description: locales.SweetAppSlashNewDesc(), Builtin: true},
		{Name: "copy", Description: locales.SweetAppSlashCopyDesc(), Builtin: true},
		{Name: "name", Description: locales.SweetAppSlashNameDesc(), ArgHint: "<name>", Builtin: true},
		{Name: "switch", Description: locales.SweetAppSlashSwitchDesc(), ArgHint: "[app|cli]", Builtin: true},
		{Name: "help", Description: locales.SweetAppSlashHelpDesc(), Builtin: true},
	}
}

// prefetchCommands refreshes the palette with Pi's extension, prompt-template
// and skill commands alongside the built-ins.
func (a *sweetApp) prefetchCommands(gen uint64, rpc *piClient) {
	if rpc == nil {
		return
	}
	w := a.ws
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, map[string]any{"type": "get_commands"})
		if err != nil || !resp.Success {
			return
		}
		var data struct {
			Commands []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Source      string `json:"source"`
			} `json:"commands"`
		}
		if json.Unmarshal(resp.Data, &data) != nil || len(data.Commands) == 0 {
			return
		}
		seen := map[string]bool{}
		for _, c := range sweetSlashBuiltins() {
			seen[strings.ToLower(c.Name)] = true
		}
		var extra []sweetSlashCommand
		for _, c := range data.Commands {
			name := strings.TrimSpace(c.Name)
			if name == "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			extra = append(extra, sweetSlashCommand{Name: name, Description: c.Description})
		}
		if w.win == nil {
			return
		}
		w.onMain(func() {
			if a.gen != gen || a.rpc != rpc {
				return
			}
			a.slashExtra = extra
			w.invalidate()
		})
	}()
}

func sweetSlashQuery(draft string) (string, bool) {
	if !strings.HasPrefix(draft, "/") {
		return "", false
	}
	if strings.ContainsAny(draft[1:], " \t\n") {
		return "", false
	}
	return draft[1:], true
}

func (a *sweetApp) chooseSlashCommand(cmd sweetSlashCommand) {
	a.slashCmd = cmd.Name
	a.draft = ""
	a.slashOpen = false
	a.slashDismissed = false
	a.slashSel = 0
	a.slashQuery = ""
	a.slashScroll.Y = 0
	a.wantFocus = true
}

func (a *sweetApp) clearSlashCommand() {
	a.slashCmd = ""
	a.slashOpen = false
	a.slashQuery = ""
	a.slashSel = 0
	a.slashScroll.Y = 0
}

// revealSlashSelection keeps the highlighted slash command inside the
// palette's 320pt scroll viewport as the selection moves with the keyboard.
func (a *sweetApp) revealSlashSelection() {
	const rowHeight, viewHeight float32 = 36, 320
	top := float32(a.slashSel) * rowHeight
	bottom := top + 34
	if top < a.slashScroll.Y {
		a.slashScroll.Y = top
	}
	if bottom > a.slashScroll.Y+viewHeight {
		a.slashScroll.Y = bottom - viewHeight
	}
	if a.slashScroll.Y < 0 {
		a.slashScroll.Y = 0
	}
	if a.slashScroll.MaxY > 0 && a.slashScroll.Y > a.slashScroll.MaxY {
		a.slashScroll.Y = a.slashScroll.MaxY
	}
}

func (a *sweetApp) slashMatches(query string) []sweetSlashCommand {
	cmds := append(sweetSlashBuiltins(), a.slashExtra...)
	q := strings.ToLower(query)
	var prefix, rest []sweetSlashCommand
	for _, c := range cmds {
		n := strings.ToLower(c.Name)
		if q == "" || strings.HasPrefix(n, q) {
			prefix = append(prefix, c)
		} else if strings.Contains(n, q) {
			rest = append(rest, c)
		}
	}
	if len(prefix) > 0 {
		return prefix
	}
	return rest
}

func sweetParseSlash(text string) (string, string, bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", "", false
	}
	if len(s) == 1 {
		return "", "", true
	}
	body := s[1:]
	if i := strings.IndexAny(body, " \t\n"); i >= 0 {
		return body[:i], strings.TrimSpace(body[i+1:]), true
	}
	return body, "", true
}

// runSlashCommand handles the Sweet App's local built-in slash commands.
// sweetSwitchToApp puts a Sweet App pane where a CLI pane was, bound to the
// same Pi session, so a switch from Sweet's own TUI keeps the conversation.
// The CLI pane closes once its answer has gone out: it is the caller, and
// closing it under the reply would lose the reply.
func (w *workspace) sweetSwitchToApp(p *pane, session, sessionFile, dir string) (*pane, error) {
	if w == nil || p == nil {
		return nil, fmt.Errorf("No such pane")
	}
	host := w.sessionOf(p)
	if host == nil || host.Root == nil {
		return nil, fmt.Errorf("No such pane: %s", p.ID)
	}
	if strings.TrimSpace(dir) == "" {
		dir = p.dir()
	}
	np := newSweetAppPane(w, "", dir)
	if id := strings.TrimSpace(session); sweetSessionIDValid(id) {
		np.sweet.sessionID = id
	}
	if file := strings.TrimSpace(sessionFile); file != "" {
		np.sweet.sessionFile = file
	}
	host.Root = host.Root.splitting(p.ID, axisVertical, np)
	w.syncStageMirrors()
	w.FocusedPane = np.ID
	w.focusReq = np.ID
	w.invalidate()
	w.scheduleSave()
	gone := p
	if w.win == nil {
		// Headless: nothing is waiting on the caller's reply.
		w.closePane(gone)
		return np, nil
	}
	time.AfterFunc(1200*time.Millisecond, func() {
		w.onMain(func() {
			if w.sessionOf(gone) != nil {
				w.closePane(gone)
			}
		})
	})
	return np, nil
}

// loadSweetHistory fills a pane that attached to a conversation it did not
// type itself, as a switch from the CLI does: the transcript comes from the
// Pi session the pane resumed, since Gexi's own chat file starts empty.
func (a *sweetApp) loadSweetHistory(gen uint64, rpc *piClient) {
	if a == nil || rpc == nil || len(a.msgs) > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := rpc.Call(ctx, map[string]any{"type": "get_messages"})
	if err != nil || !resp.Success {
		return
	}
	var data struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(resp.Data, &data) != nil {
		return
	}
	var msgs []paneMessage
	for _, m := range data.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		var text string
		for _, c := range m.Content {
			if c.Type != "text" || strings.TrimSpace(c.Text) == "" {
				continue
			}
			if text != "" {
				text += "\n\n"
			}
			text += c.Text
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		msgs = append(msgs, paneMessage{
			FromUser: m.Role == "user",
			Agent:    agentSweet,
			Session:  a.sessionID,
			Text:     text,
		})
	}
	if len(msgs) == 0 || a.ws == nil {
		return
	}
	a.ws.onMain(func() {
		if a.gen != gen || a.rpc != rpc || len(a.msgs) > 0 {
			return
		}
		a.msgs = msgs
		a.toEnd = true
		a.ws.invalidate()
	})
}

// runSwitchSlash moves the conversation to the other carrier. Both run the
// same Pi session, so only the carrier changes.
func (a *sweetApp) runSwitchSlash(args string) {
	if a == nil || a.ws == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(args)) {
	case "", "cli", "tui", "terminal":
		a.ws.sweetAppSwitchToCLI(a)
	case "app", "sweet-app", "sweetapp", "gui":
		a.ws.flash(locales.SweetAppSwitchAlreadyApp())
	default:
		a.ws.flash(locales.SweetAppSwitchFailed() + "/switch [app|cli]")
	}
}

// sweetAppSwitchToCLI hands the conversation to Sweet's CLI: a terminal pane
// opens on the same Pi session and the App pane closes, so one process owns
// the session at a time.
func (w *workspace) sweetAppSwitchToCLI(a *sweetApp) {
	if w == nil || a == nil || a.pane == nil {
		return
	}
	id := strings.TrimSpace(a.sessionID)
	if id == "" {
		id = strings.TrimSpace(a.sessionFile)
	}
	if id == "" {
		w.flash(locales.SweetAppSwitchNoSession())
		return
	}
	app := a.pane
	dir := app.dir()
	// The App's own Pi lets go of the session before the CLI takes it.
	a.close()
	np, err := w.splitPane(app, axisVertical, shellCommand("sweet --session "+shellQuote(id)), dir)
	if err != nil {
		w.flash(locales.SweetAppSwitchFailed() + err.Error())
		a.start()
		return
	}
	if np == nil {
		return
	}
	w.closePane(app)
	w.flash(locales.SweetAppSwitchToCliDone())
}

func (a *sweetApp) runSlashCommand(name, args string) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "switch":
		a.runSwitchSlash(args)
	case "model":
		if args != "" {
			for _, m := range a.models {
				if strings.EqualFold(args, m.ID) || strings.EqualFold(args, m.Name) ||
					strings.EqualFold(args, m.Provider+"/"+m.ID) {
					a.chooseModel(m)
					return
				}
			}
			if a.ws != nil {
				a.ws.flash(locales.SweetAppSlashModelNotFound() + args)
			}
			return
		}
		if !a.modelOpen {
			a.toggleModelPicker()
		}
	case "compact":
		a.requestCompaction(args, false)
	case "new":
		rpc := a.rpc
		if rpc == nil {
			return
		}
		gen := a.gen
		w := a.ws
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			resp, err := rpc.Call(ctx, map[string]any{"type": "new_session"})
			if err != nil {
				w.onMain(func() { w.flash(locales.SweetAppError() + err.Error()) })
				return
			}
			if !resp.Success {
				msg := resp.Error
				if msg == "" {
					msg = "new_session failed"
				}
				w.onMain(func() { w.flash(locales.SweetAppError() + msg) })
				return
			}
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			state, _ := fetchSweetPiState(sctx, rpc)
			scancel()
			w.onMain(func() {
				if a.gen != gen || a.rpc != rpc {
					return
				}
				a.msgs = nil
				a.stream = paneMessage{Agent: agentSweet}
				a.streaming = ""
				a.turnText = ""
				a.turnAnswerStart = 0
				a.resetStreamReveal()
				a.attachments = nil
				a.mentions = nil
				a.checklist = nil
				a.files = nil
				a.fileSet = nil
				a.subagentCalls = nil
				a.subagentsOpen = false
				if a.pane != nil {
					a.pane.clearSubagents()
				}
				a.contextTokens = 0
				if state != nil {
					if sweetSessionIDValid(state.SessionID) {
						a.sessionID = state.SessionID
					}
					a.sessionFile = state.SessionFile
					a.sessionName = state.SessionName
				}
				a.saveHistory()
				a.toEnd = true
				w.flash(locales.SweetAppSlashNewDone())
				w.invalidate()
			})
		}()
	case "copy":
		for i := len(a.msgs) - 1; i >= 0; i-- {
			m := &a.msgs[i]
			if !m.FromUser && strings.TrimSpace(m.Text) != "" {
				mygo.Clipboard.WriteText(m.Text)
				if a.ws != nil {
					a.ws.flash(locales.ReplyCopied())
				}
				return
			}
		}
	case "name":
		if strings.TrimSpace(args) == "" {
			if a.ws != nil {
				a.ws.flash(locales.SweetAppSlashNameUsage())
			}
			return
		}
		rpc := a.rpc
		if rpc == nil {
			return
		}
		w := a.ws
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			resp, err := rpc.Call(ctx, map[string]any{"type": "set_session_name", "name": args})
			if err != nil {
				w.onMain(func() { w.flash(locales.SweetAppError() + err.Error()) })
				return
			}
			if !resp.Success {
				msg := resp.Error
				if msg == "" {
					msg = "set_session_name failed"
				}
				w.onMain(func() { w.flash(locales.SweetAppError() + msg) })
				return
			}
			w.onMain(func() {
				a.sessionName = args
				if a.pane != nil {
					a.pane.Label = args
				}
				w.invalidate()
			})
		}()
	case "help":
		if a.ws != nil {
			a.ws.flash(locales.SweetAppSlashHelpText())
		}
	}
}

func sweetAttachmentIsImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".heic", ".heif", ".tif", ".tiff":
		return true
	}
	return false
}

func sweetAttachmentMime(path string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); strings.HasPrefix(t, "image/") {
		return t
	}
	return "image/png"
}

// sweetMentionQuery reports a trailing @mention the composer is typing and
// where its @ starts.
func sweetMentionQuery(draft string) (string, int, bool) {
	i := strings.LastIndex(draft, "@")
	if i < 0 {
		return "", 0, false
	}
	if i > 0 {
		switch draft[i-1] {
		case ' ', '\n', '\t':
		default:
			return "", 0, false
		}
	}
	q := draft[i+1:]
	if strings.ContainsAny(q, " \n\t") {
		return "", 0, false
	}
	return q, i, true
}

// sweetCommandSessionID pulls the session id out of a Sweet terminal
// command, whether it was given as --session id or --session=id.
func sweetCommandSessionID(command []string) string {
	raw, ok := rawCommand(command)
	if !ok {
		return ""
	}
	fields := strings.Fields(raw)
	for i, f := range fields {
		var v string
		switch {
		case f == "--session" && i+1 < len(fields):
			v = fields[i+1]
		case strings.HasPrefix(f, "--session="):
			v = strings.TrimPrefix(f, "--session=")
		default:
			continue
		}
		v = strings.Trim(v, "\"'")
		if sweetSessionIDValid(v) {
			return v
		}
	}
	return ""
}

// sweetSessionFileForPane finds the Pi log of a terminal Sweet session in
// its working directory's session folder.
func sweetSessionFileForPane(p *pane) string {
	if p == nil {
		return ""
	}
	id := sweetCommandSessionID(p.command)
	if id == "" {
		return ""
	}
	var dirs []string
	if p.initialDir != "" {
		dirs = append(dirs, p.initialDir)
	}
	if d := p.dir(); d != "" && (len(dirs) == 0 || d != dirs[0]) {
		dirs = append(dirs, d)
	}
	for _, dir := range dirs {
		sessionsDir := piSessionsDir(dir, piAgentDir())
		entries, err := os.ReadDir(sessionsDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), "_"+id+".jsonl") {
				continue
			}
			return filepath.Join(sessionsDir, e.Name())
		}
	}
	return ""
}

// sweetReadPiTranscript reads the recent text turns of a Pi session log for
// an @ mention. Only the tail is read so long sessions stay quick, and only
// the user and assistant prose is kept.
func sweetReadPiTranscript(path string) []paneMessage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	const tail = 8 << 20
	size := st.Size()
	start := int64(0)
	if size > tail {
		start = size - tail
	}
	buf := make([]byte, size-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && n == 0 {
		return nil
	}
	buf = buf[:n]
	if start > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil
		}
		buf = buf[i+1:]
	}
	var msgs []paneMessage
	for _, line := range bytes.Split(buf, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Type != "message" {
			continue
		}
		role := rec.Message.Role
		if role != "user" && role != "assistant" {
			continue
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(rec.Message.Content, &parts) != nil {
			continue
		}
		var b strings.Builder
		for _, part := range parts {
			if part.Type != "text" || strings.TrimSpace(part.Text) == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(part.Text)
		}
		text := strings.TrimSpace(b.String())
		if text == "" {
			continue
		}
		msgs = append(msgs, paneMessage{FromUser: role == "user", Agent: agentSweet, Text: text})
		if len(msgs) > 120 {
			msgs = msgs[len(msgs)-120:]
		}
	}
	return msgs
}

// sweetAppConversations lists the other Sweet conversations in the
// workspace that have something to mention: native Sweet App panes and
// terminal Sweet sessions. Terminal transcripts stay unread until picked.
func (w *workspace) sweetAppConversations(current *pane) []sweetConversation {
	var out []sweetConversation
	if w == nil {
		return out
	}
	shortTitle := func(title string) string {
		if title == "" {
			title = locales.NewSweetApp()
		}
		if r := []rune(title); len(r) > 28 {
			title = string(r[:28]) + "…"
		}
		return title
	}
	for _, pr := range w.Projects {
		if pr == nil || pr.remote != nil {
			continue
		}
		for _, ss := range pr.Sessions {
			if ss == nil || ss.Root == nil {
				continue
			}
			for _, p := range ss.Root.panes() {
				if p == nil || p == current {
					continue
				}
				if p.sweet != nil {
					msgs := append([]paneMessage(nil), p.sweet.msgs...)
					if len(msgs) == 0 {
						continue
					}
					title := ss.Label
					if title == "" {
						title = p.Label
					}
					if title == "" {
						for _, m := range msgs {
							if m.FromUser && strings.TrimSpace(m.Text) != "" {
								title = strings.Join(strings.Fields(m.Text), " ")
								break
							}
						}
					}
					out = append(out, sweetConversation{Pane: p, Title: shortTitle(title), Msgs: msgs})
					continue
				}
				if len(p.command) == 0 || !paneRunsSweet(p.command) {
					continue
				}
				file := sweetSessionFileForPane(p)
				if file == "" {
					continue
				}
				title := ss.Label
				if title == "" {
					title = p.Label
				}
				out = append(out, sweetConversation{Pane: p, Title: shortTitle(title), SessionFile: file})
			}
		}
	}
	return out
}

// sweetAppMentionContext turns @conversation references in a prompt into a
// compact transcript the model can use.
func (w *workspace) sweetAppMentionContext(current *pane, text string) string {
	if w == nil || !strings.Contains(text, "@") {
		return ""
	}
	var blocks []string
	for _, cv := range w.sweetAppConversations(current) {
		if !strings.Contains(text, "@"+cv.Title) {
			continue
		}
		msgs := cv.Msgs
		if len(msgs) == 0 && cv.SessionFile != "" {
			msgs = sweetReadPiTranscript(cv.SessionFile)
		}
		var b strings.Builder
		for _, m := range msgs {
			who := locales.SweetAppMentionAssistant()
			if m.FromUser {
				who = locales.SweetAppMentionUser()
			}
			txt := strings.TrimSpace(m.Text)
			if txt == "" {
				continue
			}
			b.WriteString(who + ": " + txt + "\n")
		}
		body := strings.TrimSpace(b.String())
		if body == "" {
			continue
		}
		if r := []rune(body); len(r) > 6000 {
			body = string(r[len(r)-6000:])
		}
		blocks = append(blocks, "["+locales.SweetAppMentionContext()+"《"+cv.Title+"》]\n"+body)
	}
	if len(blocks) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(blocks, "\n\n")
}

// sweetAddAttachments appends existing local files to the composer's
// attachments, deduplicated by path.
func sweetAddAttachments(a *sweetApp, paths []string) bool {
	if a == nil {
		return false
	}
	added := false
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		dup := false
		for _, at := range a.attachments {
			if at.Path == path {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		a.attachments = append(a.attachments, sweetAttachment{
			Path: path, Name: filepath.Base(path), Image: sweetAttachmentIsImage(path),
		})
		added = true
	}
	return added
}

// sweetStripPasteControls removes the terminal control sequences a copy can
// pick up from a pane: escape sequences, bracketed-paste markers and stray
// control bytes. Text that carries none of them comes back unchanged, so an
// ordinary paste is inserted exactly as it was copied.
func sweetStripPasteControls(text string) (string, bool) {
	if text == "" {
		return text, false
	}
	var b strings.Builder
	b.Grow(len(text))
	sawEscape := false
	for i := 0; i < len(text); {
		c := text[i]
		if c == 0x1b {
			sawEscape = true
			i++
			if i >= len(text) {
				break
			}
			switch text[i] {
			case '[': // CSI: parameters, then one final byte in 0x40..0x7e.
				i++
				for i < len(text) && (text[i] < 0x40 || text[i] > 0x7e) {
					i++
				}
				if i < len(text) {
					i++
				}
			case ']': // OSC: runs to BEL or the two-byte string terminator.
				i++
				for i < len(text) {
					if text[i] == 0x07 {
						i++
						break
					}
					if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			default: // Any other escape sequence is two bytes.
				i++
			}
			continue
		}
		// Keep the controls that mean a line or a tab; drop the rest, and
		// the delete byte.
		if (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
			sawEscape = true
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	out := b.String()
	// Bracketed-paste markers survive as bare text when only part of the
	// sequence was copied. Strip them only when the paste did carry escape
	// bytes, so text that merely spells them stays as typed.
	if sawEscape {
		for _, marker := range []string{"[200~", "[201~"} {
			if strings.Contains(out, marker) {
				out = strings.ReplaceAll(out, marker, "")
			}
		}
	}
	return out, out != text
}

// sweetPastedPaths returns the files a pasted text names, when every line is
// an existing file path: a Finder "Copy as Pathname", or a path selected in a
// terminal. Anything that is not such a list (a sentence, code, a URL) comes
// back empty and stays the input's own paste.
func sweetPastedPaths(text string) []string {
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "file://") {
			unescaped, err := url.PathUnescape(strings.TrimPrefix(line, "file://"))
			if err != nil {
				return nil
			}
			line = unescaped
		}
		line = strings.Trim(line, "'\"")
		if strings.HasPrefix(line, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil
			}
			line = filepath.Join(home, line[2:])
		}
		if !filepath.IsAbs(line) {
			return nil
		}
		if info, err := os.Stat(line); err != nil || info.IsDir() {
			return nil
		}
		paths = append(paths, line)
	}
	return paths
}

// sweetSavePastedImage writes a clipboard PNG into the app's attachment
// folder and returns its path and display name.
func (w *workspace) sweetSavePastedImage(png []byte) (string, string, error) {
	dir := filepath.Join(supportDir(), "sweet-attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	name := fmt.Sprintf("paste-%d.png", time.Now().UnixNano())
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, png, 0o600); err != nil {
		return "", "", err
	}
	return path, locales.SweetAppPastedImage() + ".png", nil
}

func (w *workspace) pickSweetAttachments(a *sweetApp) {
	if a == nil {
		return
	}
	go func() {
		opts := mygo.OpenDialogOptions{
			Title:    locales.SweetAppAttach(),
			Multiple: true,
		}
		if w.win != nil {
			opts.Parent = w.win
		}
		paths, err := mygo.Dialog.Open(opts)
		if err != nil {
			w.onMain(func() { w.flash(locales.SweetAppAttachmentFailed() + err.Error()) })
			return
		}
		if len(paths) == 0 {
			return
		}
		w.onMain(func() {
			sweetAddAttachments(a, paths)
			w.invalidate()
		})
	}()
}

func (a *sweetApp) submit(text string) {
	text = strings.TrimSpace(text)
	if a.exited && !a.starting {
		a.retry()
		return
	}
	if a.slashCmd != "" {
		if text != "" {
			text = "/" + a.slashCmd + " " + text
		} else {
			text = "/" + a.slashCmd
		}
	}
	if (text == "" && len(a.attachments) == 0 && len(a.mentions) == 0) || !a.started || a.rpc == nil {
		return
	}
	wasBusy := a.busy
	if name, args, ok := sweetParseSlash(text); ok && name != "" {
		for _, c := range sweetSlashBuiltins() {
			if strings.EqualFold(c.Name, name) {
				if wasBusy {
					return
				}
				a.attachments = nil
				a.mentions = nil
				a.clearSlashCommand()
				a.draft = ""
				a.ws.invalidate()
				a.runSlashCommand(c.Name, args)
				return
			}
		}
	}
	if !wasBusy {
		// A new user prompt starts a fresh turn; the previous turn's plan is
		// stale and must not linger above the composer while the new turn runs.
		a.checklist = nil
		a.checklistOpen = false
	}
	// Sweet's auto-compact setting applies to Sweet App too: when context
	// usage has reached the threshold, compact first and hold the message
	// until compaction finishes, as Sweet's TUI does.
	if !wasBusy && (a.compacting || a.shouldAutoCompact()) {
		atts := append([]sweetAttachment(nil), a.attachments...)
		mentions := append([]sweetMention(nil), a.mentions...)
		a.attachments = nil
		a.mentions = nil
		a.clearSlashCommand()
		a.draft = ""
		a.modelOpen = false
		a.wantFocus = true
		if a.pendingPrompt != nil {
			if text != "" {
				if a.pendingPrompt.text != "" {
					a.pendingPrompt.text += "\n" + text
				} else {
					a.pendingPrompt.text = text
				}
			}
			a.pendingPrompt.atts = append(a.pendingPrompt.atts, atts...)
			a.pendingPrompt.mentions = append(a.pendingPrompt.mentions, mentions...)
		} else {
			a.pendingPrompt = &sweetPendingPrompt{text: text, atts: atts, mentions: mentions}
		}
		if !a.compacting {
			a.requestCompaction("", true)
		} else if a.ws != nil {
			a.ws.invalidate()
		}
		return
	}
	atts := append([]sweetAttachment(nil), a.attachments...)
	mentions := append([]sweetMention(nil), a.mentions...)
	a.attachments = nil
	a.mentions = nil
	a.clearSlashCommand()
	a.draft = ""
	display := text
	if len(mentions) > 0 {
		refs := make([]string, 0, len(mentions))
		for _, mn := range mentions {
			refs = append(refs, "@"+mn.Title)
		}
		prefix := strings.Join(refs, " ")
		if strings.TrimSpace(display) != "" {
			display = prefix + " " + display
		} else {
			display = prefix
		}
	}
	var fileLines, imageNames []string
	var images []sweetMessageImage
	var files []sweetMessageFile
	for _, at := range atts {
		if at.Image {
			imageNames = append(imageNames, at.Name)
			images = append(images, sweetMessageImage{Path: at.Path, Name: at.Name})
			continue
		}
		fileLines = append(fileLines, "- "+at.Name+": "+at.Path)
		files = append(files, sweetMessageFile{Path: at.Path, Name: at.Name})
	}
	promptText := text
	if len(fileLines) > 0 {
		promptText += "\n\n" + locales.SweetAppAttachPromptFiles() + "\n" + strings.Join(fileLines, "\n")
	}
	if len(imageNames) > 0 {
		promptText += "\n\n" + locales.SweetAppAttachPromptImages() + " " + strings.Join(imageNames, ", ")
	}
	mentionText := text
	for _, mn := range mentions {
		mentionText += " @" + mn.Title
	}
	if ctx := a.ws.sweetAppMentionContext(a.pane, mentionText); ctx != "" {
		promptText += ctx
	}
	userMsg := paneMessage{FromUser: true, Agent: agentSweet, Text: display, Images: images, Files: files, At: time.Now()}
	if wasBusy {
		a.steerMsgs = append(a.steerMsgs, userMsg)
		a.modelOpen = false
		a.toEnd = true
		a.wantFocus = true
		a.saveHistory()
		a.ws.invalidate()
	} else {
		a.msgs = append(a.msgs, userMsg)
		a.saveHistory()
		a.modelOpen = false
		a.modelSeq++
		a.turnStart = time.Now()
		a.stepStart, a.firstDeltaAt, a.firstTextAt, a.firstReasonAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
		a.turnModelTime, a.turnToolTime, a.turnFirstToken = 0, 0, 0
		a.turnSpeed, a.turnSpeedOK = 0, false
		a.turnUsage = sweetTurnUsage{}
		a.toolStarts = map[string]time.Time{}
		a.busy = true
		a.status = locales.SweetAppThinking()
		a.streaming = ""
		a.turnText = ""
		a.turnAnswerStart = 0
		a.resetStreamReveal()
		a.stream = paneMessage{Agent: agentSweet, At: time.Now()}
		a.toEnd = true
		a.wantFocus = true
		a.ws.invalidate()
	}
	rpc := a.rpc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var images []map[string]any
		for _, at := range atts {
			if !at.Image {
				continue
			}
			data, err := os.ReadFile(at.Path)
			if err != nil {
				name := at.Name
				a.ws.onMain(func() {
					a.ws.flash(locales.SweetAppAttachmentFailed() + name + ": " + err.Error())
				})
				continue
			}
			images = append(images, map[string]any{
				"type":     "image",
				"data":     base64.StdEncoding.EncodeToString(data),
				"mimeType": sweetAttachmentMime(at.Path),
			})
		}
		payload := map[string]any{"type": "prompt", "message": promptText, "streamingBehavior": "steer"}
		if len(images) > 0 {
			payload["images"] = images
		}
		resp, err := rpc.Call(ctx, payload)
		if err != nil {
			a.ws.onMain(func() {
				if wasBusy {
					a.failSteer(userMsg, text, atts, err.Error())
				} else {
					a.fail(err.Error())
				}
			})
			return
		}
		if !resp.Success {
			msg := resp.Error
			if msg == "" {
				msg = "prompt failed"
			}
			a.ws.onMain(func() {
				if wasBusy {
					a.failSteer(userMsg, text, atts, msg)
				} else {
					a.fail(msg)
				}
			})
		}
	}()
}

// failSteer drops a steer message Pi refused and puts the user's words and
// attachments back in the composer, leaving the running turn untouched.
func (a *sweetApp) failSteer(msg paneMessage, text string, atts []sweetAttachment, errText string) {
	removed := false
	for i := range a.steerMsgs {
		if a.steerMsgs[i].At.Equal(msg.At) && a.steerMsgs[i].Text == msg.Text {
			a.steerMsgs = append(a.steerMsgs[:i], a.steerMsgs[i+1:]...)
			removed = true
			break
		}
	}
	// A message_start or agent_settled may move steer messages into the
	// transcript before Pi answers the steer request. If Pi then rejects it,
	// take it back out instead of leaving a message that looks delivered.
	if !removed {
		for i := len(a.msgs) - 1; i >= 0; i-- {
			if a.msgs[i].At.Equal(msg.At) && a.msgs[i].Text == msg.Text {
				a.msgs = append(a.msgs[:i], a.msgs[i+1:]...)
				removed = true
				a.saveHistory()
				break
			}
		}
	}
	if removed {
		if strings.TrimSpace(a.draft) != "" && text != "" {
			a.draft += "\n" + text
		} else if text != "" {
			a.draft = text
		}
		if len(atts) > 0 {
			a.attachments = append(append([]sweetAttachment(nil), atts...), a.attachments...)
		}
		a.saveHistory()
	}
	if a.ws != nil {
		a.ws.flash(locales.SweetAppError() + errText)
	}
}

// commitSteerMsgs flushes the assistant reply that preceded queued steer
// messages, then puts those user messages before the next assistant step so
// the transcript keeps the order the user spoke in.
func (a *sweetApp) commitSteerMsgs() {
	if len(a.steerMsgs) == 0 {
		return
	}
	if strings.TrimSpace(a.streaming) != "" {
		a.turnText = sweetAppendTurnText(a.turnText, a.streaming)
		a.streaming = ""
	}
	a.finalizeTurn()
	a.msgs = append(a.msgs, a.steerMsgs...)
	a.steerMsgs = nil
	a.turnStart = time.Now()
	a.status = locales.SweetAppThinking()
	a.saveHistory()
}

func (a *sweetApp) fail(msg string) {
	a.busy = false
	a.status = ""
	if a.ws != nil {
		a.ws.flash(locales.SweetAppError() + msg)
	}
}

func (a *sweetApp) abort() {
	rpc := a.rpc
	if rpc == nil {
		if a.busy || a.turnText != "" || a.streaming != "" {
			a.clearTurn()
			a.busy = false
			a.status = ""
			a.saveHistory()
			if a.ws != nil {
				a.ws.invalidate()
			}
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = rpc.Abort(ctx)
	}()
}

// noteToolFile records files the agent edited or wrote, for the composer's
// changed-files count. It reads the same arguments whatever wrapper tool
// (codemode or a direct tool) carried them.
func (a *sweetApp) noteToolFile(name string, args json.RawMessage) {
	if len(args) == 0 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "edit", "write", "multi_edit", "multi-edit", "create", "apply_patch", "patch":
	default:
		return
	}
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return
	}
	path := ""
	for _, key := range []string{"path", "file_path", "filePath", "filename", "file"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			path = strings.TrimSpace(v)
			break
		}
	}
	if path == "" {
		return
	}
	if a.fileSet == nil {
		a.fileSet = map[string]bool{}
	}
	if !a.fileSet[path] {
		a.fileSet[path] = true
		a.files = append(a.files, path)
	}
}

// sweetAppendTurnText joins two assistant text fragments of one turn with a
// paragraph break; either side may be empty.
func sweetAppendTurnText(base, next string) string {
	b, n := strings.TrimSpace(base), strings.TrimSpace(next)
	switch {
	case b == "":
		return n
	case n == "":
		return b
	default:
		return b + "\n\n" + n
	}
}

// clearTurn drops the live turn's transient state while keeping the
// transcript. Callers persist after it so a saved chat never carries a
// finished turn's text or busy flag into the next launch.
func (a *sweetApp) clearTurn() {
	a.resetStreamReveal()
	a.turnText = ""
	a.turnAnswerStart = 0
	a.streaming = ""
	a.stream = paneMessage{Agent: agentSweet}
	a.turnStart = time.Time{}
	a.turnModelTime, a.turnToolTime, a.turnFirstToken = 0, 0, 0
	a.turnSpeed, a.turnSpeedOK = 0, false
	a.turnUsage = sweetTurnUsage{}
	a.toolStarts = nil
}

// finalizeTurn turns everything the turn's assistant steps said into one
// reply, with the turn's single "Done · took" header and timestamp.
func (a *sweetApp) finalizeTurn() {
	a.resetStreamReveal()
	text := strings.TrimSpace(a.turnText)
	if text != "" {
		elapsed := time.Duration(0)
		if !a.turnStart.IsZero() {
			elapsed = time.Since(a.turnStart)
		}
		u := a.turnUsage
		if u.Provider == "" {
			u.Provider = a.modelProvider
		}
		if u.Model == "" {
			u.Model = a.modelID
		}
		meta := &sweetTurnMetrics{
			Total:      elapsed,
			ModelTime:  a.turnModelTime,
			ToolTime:   a.turnToolTime,
			FirstToken: a.turnFirstToken,
			Speed:      a.turnSpeed,
			SpeedOK:    a.turnSpeedOK,
			Usage:      u,
		}
		msg := paneMessage{Agent: agentSweet, Text: text, AnswerStart: a.turnAnswerStart, At: time.Now(), Elapsed: elapsed, SweetMeta: meta}
		a.msgs = append(a.msgs, msg)
	}
	a.clearTurn()
	a.saveHistory()
}

func (a *sweetApp) resetStreamReveal() { a.streamReveal = sweetStreamReveal{} }

// revealStreamText paces streamed model text like mygo's markdown Reveal:
// bursts catch up within 60ms, revealing text a little each frame so replies
// come in smoothly instead of jumping in whole chunks, while small model
// deltas still reach the screen at nearly the TUI's pace.
func (a *sweetApp) revealStreamText(c *ui.Context, src string) (string, bool) {
	if strings.TrimSpace(src) == "" {
		a.resetStreamReveal()
		return "", false
	}
	r := &a.streamReveal
	now := c.Now()
	prefix := r.shown
	if prefix > len(r.src) {
		prefix = len(r.src)
	}
	if r.shown > len(src) || prefix > 0 && !strings.HasPrefix(src, r.src[:prefix]) {
		*r = sweetStreamReveal{}
		prefix = 0
	}
	r.src = src
	target := len(src)
	if r.shown >= target {
		return src, false
	}
	dt := now.Sub(r.last)
	if r.last.IsZero() || dt > 100*time.Millisecond || dt < 0 {
		dt = 16 * time.Millisecond
	}
	r.last = now
	// 60ms keeps large bursts smooth without the old 250ms delay; the
	// 4000 byte/s floor stops small replies from crawling in at 240/s. Scale
	// by the whole text, not just what is left, so a large burst does not
	// approach the end exponentially slowly.
	rate := max(float64(target)/0.060, 4000)
	r.carry += rate * dt.Seconds()
	n := int(r.carry)
	if n <= 0 {
		return src[:r.shown], true
	}
	r.carry -= float64(n)
	next := min(r.shown+n, target)
	for next > 0 && next < target && !utf8.RuneStart(src[next]) {
		next--
	}
	if next <= r.shown {
		next = r.shown + 1
		for next < target && !utf8.RuneStart(src[next]) {
			next++
		}
	}
	r.shown = next
	return src[:r.shown], r.shown < target
}

// piEventTime returns when a Pi record arrived; direct test records without an
// arrival timestamp fall back to handling time.
func piEventTime(rec piRecord) time.Time {
	if !rec.at.IsZero() {
		return rec.at
	}
	return time.Now()
}

// handle applies one Pi record to the pane's state. Main thread.
func (a *sweetApp) handle(rec piRecord) {
	a.outBytes += int64(len(rec.Message))
	switch rec.Type {
	case "message_start":
		var msg struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(rec.Message, &msg) == nil && msg.Role == "assistant" {
			a.commitSteerMsgs()
			a.streaming = ""
			a.stream.Agent = agentSweet
			if a.stream.At.IsZero() {
				a.stream.At = time.Now()
			}
			a.stepStart = piEventTime(rec)
			a.firstDeltaAt, a.firstTextAt, a.firstReasonAt = time.Time{}, time.Time{}, time.Time{}
			a.busy = true
		}
	case "message_update":
		if ev := rec.AssistantMessageEvent; ev != nil {
			now := piEventTime(rec)
			if a.turnFirstToken == 0 && !a.turnStart.IsZero() &&
				(ev.Type == "thinking_start" || ev.Type == "thinking_delta" || ev.Type == "text_delta" ||
					ev.Type == "toolcall_start" || ev.Type == "toolcall_delta") {
				a.turnFirstToken = now.Sub(a.turnStart)
			}
			switch ev.Type {
			case "thinking_start", "thinking_delta":
				if a.firstDeltaAt.IsZero() {
					a.firstDeltaAt = now
				}
				if a.firstReasonAt.IsZero() {
					a.firstReasonAt = now
				}
			case "text_delta", "toolcall_start", "toolcall_delta":
				if a.firstDeltaAt.IsZero() {
					a.firstDeltaAt = now
				}
			}
			if ev.Type == "text_delta" && ev.Delta != "" {
				if a.firstTextAt.IsZero() {
					a.firstTextAt = now
				}
				if a.streaming == "" {
					a.stream.At = now
				}
				a.streaming += ev.Delta
				a.stream.Text = sweetAppendTurnText(a.turnText, a.streaming)
				a.stream.clearCachedDocs()
			}
		}
	case "message_end":
		var msg struct {
			Role         string `json:"role"`
			Provider     string `json:"provider"`
			Model        string `json:"model"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
			Content      []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Usage *piUsage `json:"usage"`
		}
		if json.Unmarshal(rec.Message, &msg) != nil || msg.Role != "assistant" {
			return
		}
		var b strings.Builder
		hasToolCall := false
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				b.WriteString(c.Text)
			case "toolCall", "tool_call", "tool_use":
				hasToolCall = true
			}
		}
		text := b.String()
		if strings.TrimSpace(text) == "" {
			text = a.streaming
		}
		conclusion := msg.StopReason == "stop" && !hasToolCall
		prior := strings.TrimSpace(a.turnText)
		a.streaming = ""
		a.turnText = sweetAppendTurnText(a.turnText, text)
		if conclusion && a.turnAnswerStart == 0 && prior != "" && strings.TrimSpace(text) != "" {
			if idx := strings.LastIndex(a.turnText, strings.TrimSpace(text)); idx > 0 {
				a.turnAnswerStart = idx
			}
		}
		a.stream.AnswerStart = a.turnAnswerStart
		a.stream.Text = a.turnText
		a.stream.clearCachedDocs()
		if msg.Provider != "" {
			a.turnUsage.Provider = msg.Provider
		}
		if msg.Model != "" {
			a.turnUsage.Model = msg.Model
		}
		if msg.Usage != nil {
			if n := sweetContextTokens(msg.Usage); n > 0 {
				a.contextTokens = n
			}
			u := a.turnUsage
			u.Input += msg.Usage.Input
			u.Output += msg.Usage.Output
			u.CacheRead += msg.Usage.CacheRead
			u.CacheWrite += msg.Usage.CacheWrite
			total := msg.Usage.TotalTokens
			if total <= 0 {
				total = msg.Usage.Input + msg.Usage.Output + msg.Usage.CacheRead + msg.Usage.CacheWrite
			}
			u.Total += total
			a.turnUsage = u
			reasoning := 0
			if msg.Usage.Reasoning != nil {
				reasoning = *msg.Usage.Reasoning
			}
			now := piEventTime(rec)
			if sp, ok := a.measuredSpeed(msg.Usage.Output, reasoning, now); ok {
				a.speed = sp
				a.speedOK = true
				a.turnSpeed = sp
				a.turnSpeedOK = true
			}
		}
		if !a.stepStart.IsZero() {
			if d := piEventTime(rec).Sub(a.stepStart); d > 0 {
				a.turnModelTime += d
			}
			a.stepStart = time.Time{}
		}
		if msg.StopReason == "error" && msg.ErrorMessage != "" {
			a.ws.flash(locales.SweetAppError() + msg.ErrorMessage)
		}
	case "tool_execution_update":
		if rec.ParentToolCallID == "" && rec.ToolName == "subagent" {
			if a.applySubagentUpdate(rec.ToolCallID, rec.PartialResult) {
				a.syncSubagents()
			}
		}
	case "tool_execution_start":
		if rec.ParentToolCallID == "" && rec.ToolName == "subagent" {
			a.startSubagentCall(rec.ToolCallID, rec.Args)
			a.saveHistory()
		}
		if rec.ParentToolCallID == "" && rec.ToolCallID != "" {
			if a.toolStarts == nil {
				a.toolStarts = map[string]time.Time{}
			}
			a.toolStarts[rec.ToolCallID] = time.Now()
		}
		if rec.ToolName == "checklist" {
			if items, ok := parseSweetChecklist(rec.Args); ok {
				a.checklist = items
				a.saveHistory()
			}
		}
		a.noteToolFile(rec.ToolName, rec.Args)
		if rec.ParentToolCallID != "" || rec.ToolName == "checklist" {
			return
		}
		summary := sweetToolSummary(rec.ToolName, rec.Args)
		if summary != "" {
			a.status = fmt.Sprintf("%s · %s", locales.SweetAppRunning(), summary)
		} else {
			a.status = locales.SweetAppRunning()
		}
		a.busy = true
	case "tool_execution_end":
		if rec.ParentToolCallID == "" {
			dt := time.Duration(rec.DurationMs) * time.Millisecond
			if dt <= 0 {
				if st, ok := a.toolStarts[rec.ToolCallID]; ok {
					dt = time.Since(st)
				}
			}
			if dt > 0 {
				a.turnToolTime += dt
			}
			delete(a.toolStarts, rec.ToolCallID)
		}
		if rec.ParentToolCallID == "" && rec.ToolName == "subagent" {
			a.finishSubagentCall(rec.ToolCallID, rec.Result, rec.IsError, rec.DurationMs)
			a.saveHistory()
		}
		if rec.ToolName == "checklist" && !rec.IsError {
			if items, ok := parseSweetChecklist(rec.Result); ok {
				a.checklist = items
				a.saveHistory()
			}
		}
		if rec.ParentToolCallID != "" {
			return
		}
		a.status = locales.SweetAppThinking()
	case "session_info_update":
		if title := strings.TrimSpace(rec.Title); title != "" {
			a.sessionName = title
		}
	case "usage_update":
		if rec.Size > 0 {
			a.contextWindow = rec.Size
		}
		if rec.Used > 0 {
			a.contextTokens = rec.Used
		}
	case "agent_settled":
		if strings.TrimSpace(a.streaming) != "" {
			a.turnText = sweetAppendTurnText(a.turnText, a.streaming)
			a.streaming = ""
		}
		a.busy = false
		a.status = ""
		a.finalizeTurn()
		if len(a.steerMsgs) > 0 {
			a.msgs = append(a.msgs, a.steerMsgs...)
			a.steerMsgs = nil
			a.saveHistory()
		}
		if !rec.Aborted {
			a.maybeAutoCompact()
		}
	case "extension_ui_request":
		if a.rpc != nil && (rec.Method == "select" || rec.Method == "confirm" || rec.Method == "input" || rec.Method == "editor") {
			_ = a.rpc.AnswerExtension(rec.ID, map[string]any{"cancelled": true})
		}
	case "compaction_start":
		if !a.compacting || a.compactionStarted.IsZero() {
			a.compactionStarted = time.Now()
			a.compactionAuto = rec.Reason != "" && rec.Reason != "manual"
			if pct, ok := a.contextPercent(); ok {
				a.compactionPct = pct
			}
		}
		a.compacting = true
		a.contextTokens = 0
		a.status = locales.SweetAppCompacting()
	case "compaction_end":
		if rec.Aborted {
			a.finishCompactionFailure(rec.ErrorMessage, true)
			return
		}
		msg := strings.TrimSpace(rec.ErrorMessage)
		if msg != "" || rec.WillRetry {
			if sweetCompactionBenign(msg) {
				a.finishCompactionAlreadyCompacted()
				return
			}
			if msg == "" {
				msg = "compaction failed"
			}
			a.finishCompactionFailure(msg, false)
			return
		}
		var result struct {
			TokensBefore         int `json:"tokensBefore"`
			EstimatedTokensAfter int `json:"estimatedTokensAfter"`
		}
		if len(rec.Result) > 0 {
			_ = json.Unmarshal(rec.Result, &result)
		}
		if a.compactionPct == 0 {
			if pct, ok := sweetContextPercent(result.TokensBefore, a.contextWindow); ok {
				a.compactionPct = pct
			}
		}
		afterPct, hasAfter := sweetContextPercent(result.EstimatedTokensAfter, a.contextWindow)
		a.finishCompactionSuccess(afterPct, hasAfter)
	}
}

// sweetToolSummary is a tool call's most telling argument on one short line.
func sweetToolSummary(name string, args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	for _, key := range []string{"command", "path", "file_path", "pattern", "query", "url", "task"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			s := strings.Join(strings.Fields(v), " ")
			r := []rune(s)
			if len(r) > 60 {
				return string(r[:60]) + "…"
			}
			return s
		}
	}
	return ""
}

// ---------------------------------------------------------------- view

func sweetAppAccent(c *ui.Context, tk tokens) ui.Color {
	if a := c.Preferences().Accent; a.A != 0 {
		return a
	}
	return tk.SystemAccent
}

// Sweet App prose follows the TUI's terminal font at 15 with a generous
// leading and the same centered reading column geometry. Code blocks stay in
// the terminal's mono.
const (
	sweetAppReadingSize float32 = 15
	sweetAppReadingFont         = terminalFont + terminalFallbacks
	// sweetAppPadX is the visual side padding matching the TUI's reading column.
	sweetAppPadX float32 = 50
)

// sweetAppMeasure is the reading column's width cap: matching TUI's
// 116-cell centered column on wide panes, while narrow panes keep the side
// padding.
func sweetAppMeasure() float32 { return sweetAppReadingSize * 56.7 }

const sweetTextShimmerPeriod = 1600 * time.Millisecond

var sweetSendIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 18"><path d="M9 15V4M4.5 8.5 9 4l4.5 4.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var sweetStopIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 18"><rect x="4.5" y="4.5" width="9" height="9" rx="1.8" fill="currentColor"/></svg>`))
var sweetSteerIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 18 18"><path d="M4 3h10M9 15V5.5M5 9.5 9 5.5l4 4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var sweetSendIconMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.16}}
var sweetSpeedIconMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.12}}

// sweetShimmerText draws a line of status text with a soft highlight that
// sweeps left to right, matching Sweet's own TUI status shimmer. The peak
// follows the system accent and the resting colour is the muted foreground.
func sweetShimmerSpans(base, peak ui.Color, label string, now time.Time, size float32, weight int) []ui.Span {
	runes := []rune(label)
	if len(runes) == 0 {
		return nil
	}
	period := sweetTextShimmerPeriod.Milliseconds()
	p := now.UnixMilli() % period
	if p < 0 {
		p += period
	}
	center := -1 + float64(p)/float64(period)*float64(len(runes)+2)
	const sigma = 0.55
	spans := make([]ui.Span, 0, len(runes))
	for i, r := range runes {
		d := float64(i) - center
		intensity := math.Exp(-(d * d) / (2 * sigma * sigma))
		if intensity > 1 {
			intensity = 1
		}
		spans = append(spans, ui.Span{
			Text:   string(r),
			Size:   size,
			Weight: weight,
			Color:  base.MixOklab(peak, float32(intensity)),
		})
	}
	return spans
}

func sweetShimmerText(c *ui.Context, base, peak ui.Color, label string, now time.Time, size float32) {
	spans := sweetShimmerSpans(base, peak, label, now, size, 0)
	if len(spans) == 0 {
		return
	}
	ui.RichText(c, spans...).SingleLine()
}

// sweetAppSurface gives a floating card the app's own surface: the system's
// glass on the glass chrome, the theme's paper lifted with raised() otherwise.
// Gexi has two materials, glass and paper; a third, self-mixed grey slab does
// not belong in either.
func sweetAppSurface(c *ui.Context, e ui.Element, tk tokens) ui.Element {
	if liquid(c) {
		// The pane's own glass, with the system's rim and no cast shadow:
		// the warm dialog tint read as a beige-grey slab on white paper, and
		// a shadow under native glass smears a grey band below it.
		return e.Material(paneGlass(tk))
	}
	return lit(raised(e.Background(tk.Background), tk), tk)
}

// sweetAppChip is a small resting control on the pane: glass on the glass
// chrome, a lifted paper chip with the app's hairline otherwise.
func sweetAppChip(c *ui.Context, e ui.Element, tk tokens) ui.Element {
	if liquid(c) {
		return e.Material(noticeGlass(tk))
	}
	return lit(lifted(e.Background(tk.Background), tk), tk)
}

func (a *sweetApp) checklistRunning() bool {
	for _, it := range a.checklist {
		if it.Status == "in_progress" {
			return true
		}
	}
	return false
}

func (w *workspace) sweetAppView(c *ui.Context, tk tokens, p *pane) ui.Element {
	a := p.sweet
	a.ensureStarted()
	font := w.terminalTextFont()
	size := font.Size
	family := font.Family
	if a.busy || a.compacting || a.checklistRunning() {
		// The beam animates in paint frames; the shimmering status, elapsed
		// clock and live speed are laid-out text, so refresh them at the
		// shimmer's 80ms cadence (which also keeps the tenths smooth).
		c.After(80 * time.Millisecond)
	}
	col := ui.Column(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Clip()
	col.Children(func() {
		if !a.started && !a.starting && a.rpc == nil && a.errText != "" {
			w.sweetAppLaunchError(c, tk, a)
			return
		}
		if a.historyLoading {
			ui.Row(c).FillWidth().Grow(1).Shrink(1).Center().Children(func() {
				loading.Eclipse(c, loading.Options{Size: 18, Color: tk.MutedForeground}).IgnoreInput(true)
			})
		} else if a.isEmpty() {
			w.sweetAppWelcome(c, tk, a)
		} else {
			w.sweetAppTranscript(c, tk, a, size, family)
		}
		w.sweetAppComposer(c, tk, a, p, w, size, family)
	})
	if !a.historyLoading && !a.isEmpty() {
		a.listReady = true
	}
	return col
}

func (w *workspace) sweetAppLaunchError(c *ui.Context, tk tokens, a *sweetApp) {
	col := ui.Column(c.Key("sweet-launch-error")).FillWidth().Grow(1).Shrink(1).Center().Gap(8).Padding(24).
		Transition(ui.ElementTransition{
			Duration: 220 * time.Millisecond,
			Ease:     ui.EaseOut,
			Enter:    &ui.Motion{Y: 8, Opacity: 0},
		})
	col.Children(func() {
		if src := agentLogoSource(agentSweet, tk); src != nil {
			ui.Image(c, src).Width(44).Height(44).Margin(0, 0, 8, 0)
		}
		ui.Text(c, locales.SweetAppCannotStart()).FontSize(16).FontWeight(600).TextColor(tk.Foreground)
		if a.errText != "" {
			ui.Text(c, a.errText).FontSize(12.5).TextColor(tk.MutedForeground).
				MaxWidth(460).TextAlign(ui.Center).LineHeight(1.55)
		}
		accent := sweetAppAccent(c, tk)
		b := ui.ButtonBase(c).Label(locales.SweetAppRetry()).Height(32).Padding(0, 16).
			Radius(16).Center().Cursor(ui.CursorPointer).Margin(8, 0, 0, 0).OnClick(a.retry)
		b = b.Background(accent)
		b = pressFeedback(b)
		b.Children(func() {
			ui.Text(c, locales.SweetAppRetry()).FontSize(12.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
		})
	})
}

func (w *workspace) sweetAppWelcome(c *ui.Context, tk tokens, a *sweetApp) {
	col := ui.Column(c.Key("sweet-welcome")).FillWidth().Grow(1).Shrink(1).Center().Padding(24, 32, 24, 32).
		Transition(ui.ElementTransition{
			Duration: 240 * time.Millisecond,
			Ease:     ui.EaseOut,
			Enter:    &ui.Motion{Y: 8, Opacity: 0},
		})
	col.Children(func() {
		if src := agentLogoSource(agentSweet, tk); src != nil {
			ui.Image(c, src).Width(56).Height(56).IgnoreInput(true)
		}
		ui.Text(c, locales.SweetAppGreeting()).FontSize(21).FontWeight(600).
			TextColor(tk.Foreground).TextAlign(ui.Center).Margin(18, 0, 0, 0)
	})
}

func (w *workspace) sweetAppTranscript(c *ui.Context, tk tokens, a *sweetApp, size float32, family string) {
	a.list.FollowEnd = true
	// The composer stays measured above the transcript; its floating card
	// leaves the sides of the last rows visible.
	bottomInset := a.composerH
	if bottomInset < 0 {
		bottomInset = 0
	}
	if a.toEnd {
		a.list.ScrollToEnd()
		a.toEnd = false
	}
	rows := a.transcriptRows(c)
	lastVisible := len(rows) - 1
	ui.List(c, &a.list, len(rows), func(i int) {
		r := rows[i]
		last := i == lastVisible
		recent := false
		if r.msg != nil {
			recent = !r.msg.At.IsZero() && time.Since(r.msg.At) < 800*time.Millisecond
		}
		row := ui.Column(c).FillWidth().Selectable()
		if r.kind == sweetRowAssistantFooter && !last {
			row = row.Margin(0, 0, 26, 0)
		}
		if recent {
			row = row.Transition(ui.ElementTransition{
				Duration: 220 * time.Millisecond,
				Ease:     ui.EaseOut,
				Enter:    &ui.Motion{Y: 10, Opacity: 0, Scale: 0.985},
			})
		}
		if r.kind == sweetRowAssistantChunk && r.streaming {
			row = row.Transition(ui.ElementTransition{
				Duration: 180 * time.Millisecond,
				Ease:     ui.EaseOut,
				Enter:    &ui.Motion{Y: 5, Opacity: 0},
			})
		}
		row.Children(func() {
			switch r.kind {
			case sweetRowMessage, sweetRowSteer:
				w.sweetAppMessage(c, tk, a, r.msg, size, family, false, "", last)
			case sweetRowStream:
				w.sweetAppMessage(c, tk, a, r.msg, size, family, true, a.statusText(), last)
			case sweetRowStreamStatus:
				w.sweetAppStreamStatus(c, tk, size)
			case sweetRowAssistantChunk:
				style := replyStyle{size: size, family: family, color: tk.Foreground, syntax: true,
					reading: true, lineHeight: 1.8, paraGap: 18}
				sweetAppReplyChunk(c, tk, r.msg, style, r.chunk)
			case sweetRowAssistantFooter:
				w.sweetAppAssistantFooterPart(c, tk, a, r.msg)
			case sweetRowExited:
				ui.Row(c).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(8).Margin(14, 0, 0, 0).Children(func() {
					ui.Text(c, locales.SweetAppExited()).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
					retry := ui.ButtonBase(c).Height(24).Padding(0, 10).Radius(12).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).Label(locales.SweetAppRetry()).OnClick(a.retry)
					retry = hoverWash(c, retry, tk)
					retry.Children(func() {
						ui.Text(c, locales.SweetAppRetry()).FontSize(11.5).TextColor(tk.Foreground).SingleLine()
					})
				})
			}
		})
	}).FillWidth().Grow(1).Shrink(1).MinHeight(0).
		Padding(56, sweetAppPadX, bottomInset, sweetAppPadX)
}

type sweetTranscriptRowKind uint8

const (
	sweetRowMessage sweetTranscriptRowKind = iota
	sweetRowAssistantChunk
	sweetRowAssistantFooter
	sweetRowStream
	sweetRowStreamStatus
	sweetRowSteer
	sweetRowExited
)

type sweetTranscriptRow struct {
	kind      sweetTranscriptRowKind
	msg       *paneMessage
	chunk     replyChunk
	streaming bool
}

// transcriptRows flattens messages and long answers' block rows for the
// virtual List: only the rows in view are built on each scroll frame.
func (a *sweetApp) transcriptRows(c *ui.Context) []sweetTranscriptRow {
	rows := make([]sweetTranscriptRow, 0, len(a.msgs)+4)
	for i := range a.msgs {
		m := &a.msgs[i]
		if chunks := sweetReplyChunks(m); len(chunks) > 0 {
			for _, ch := range chunks {
				rows = append(rows, sweetTranscriptRow{kind: sweetRowAssistantChunk, msg: m, chunk: ch})
			}
			rows = append(rows, sweetTranscriptRow{kind: sweetRowAssistantFooter, msg: m})
			continue
		}
		rows = append(rows, sweetTranscriptRow{kind: sweetRowMessage, msg: m})
	}
	if a.busy {
		shown, revealing := a.revealStreamText(c, a.stream.Text)
		if revealing {
			c.After(16 * time.Millisecond)
		}
		streamMsg := &a.stream
		if shown != a.stream.Text {
			partial := a.stream
			partial.Text = shown
			partial.clearCachedDocs()
			streamMsg = &partial
		}
		if chunks := sweetReplyChunks(streamMsg); len(chunks) > 0 {
			for _, ch := range chunks {
				rows = append(rows, sweetTranscriptRow{kind: sweetRowAssistantChunk, msg: streamMsg, chunk: ch, streaming: true})
			}
			rows = append(rows, sweetTranscriptRow{kind: sweetRowStreamStatus})
		} else {
			rows = append(rows, sweetTranscriptRow{kind: sweetRowStream, msg: streamMsg})
		}
	}
	for i := range a.steerMsgs {
		rows = append(rows, sweetTranscriptRow{kind: sweetRowSteer, msg: &a.steerMsgs[i]})
	}
	if a.exited {
		rows = append(rows, sweetTranscriptRow{kind: sweetRowExited})
	}
	return rows
}

// sweetAppElapsedLabel formats a completed turn's duration for the reply
// footer, e.g. "用时 0.5 秒" / "took 0.5s".
func sweetAppElapsedLabel(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return fmt.Sprintf("%s %.1f%s", locales.SweetAppUsed(), d.Seconds(), locales.SweetAppSecondsUnit())
}

// sweetMessageTime formats a message's timestamp: today shows only the
// hour and minute, older messages keep the date.
func sweetMessageTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return t.Format("15:04")
	}
	return t.Format("01/02 15:04")
}

func sweetFormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	unit := locales.SweetAppSecondsUnit()
	if d >= time.Minute {
		total := int(math.Round(d.Seconds()))
		if strings.Contains(unit, "秒") {
			return fmt.Sprintf("%d分%02d秒", total/60, total%60)
		}
		return fmt.Sprintf("%dm%02ds", total/60, total%60)
	}
	return fmt.Sprintf("%.1f%s", d.Seconds(), unit)
}

func sweetCommaInt(n int) string {
	s := fmt.Sprintf("%d", n)
	neg := ""
	if strings.HasPrefix(s, "-") {
		neg, s = "-", s[1:]
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return neg + string(out)
}

// sweetTurnBreakdown is the done header's tooltip: the whole turn's wall time
// and where it went.
func sweetTurnBreakdown(meta *sweetTurnMetrics) string {
	if meta == nil {
		return ""
	}
	var parts []string
	if meta.Total > 0 {
		parts = append(parts, locales.SweetAppTurnTotal()+sweetFormatDuration(meta.Total))
	}
	if meta.ModelTime > 0 {
		parts = append(parts, locales.SweetAppModelTime()+" "+sweetFormatDuration(meta.ModelTime))
	}
	if meta.ToolTime > 0 {
		parts = append(parts, locales.SweetAppToolTime()+" "+sweetFormatDuration(meta.ToolTime))
	}
	if meta.FirstToken > 0 {
		parts = append(parts, locales.SweetAppFirstToken()+" "+sweetFormatDuration(meta.FirstToken))
	}
	if meta.SpeedOK {
		parts = append(parts, locales.SweetAppOutputSpeed()+" "+sweetFormatSpeed(meta.Speed, true))
	}
	return strings.Join(parts, " · ")
}

// sweetAppVendorGlyph draws a vendor's logo in a fixed slot; an unknown
// vendor gets a horizontal dash instead of a made-up icon.
func sweetAppVendorGlyph(c *ui.Context, tk tokens, vendor string) {
	slot := ui.Box(c).Width(15).Height(15).Center()
	slot.Children(func() {
		if src := sweetProviderLogo(vendor, tk); src != nil {
			ui.Image(c, src).Width(15).Height(15).IgnoreInput(true)
			return
		}
		ui.Box(c).Width(11).Height(1.5).Radius(1).Background(tk.MutedForeground.Alpha(0.75))
	})
}

// sweetAppIconAction is a small muted icon button for a message's footer.
func (w *workspace) sweetAppIconAction(c *ui.Context, tk tokens, icon, label string, action func()) {
	w.sweetAppIconActionSized(c, tk, icon, label, 14, action)
}

func (w *workspace) sweetAppIconActionSized(c *ui.Context, tk tokens, icon, label string, iconSize float32, action func()) {
	b := ui.Row(c).Width(24).Height(24).Radius(6).Center().Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Tooltip(label).Label(label).OnClick(action)
	b = hoverWash(c, b, tk)
	b = pressFeedback(b)
	b.Children(func() {
		if src := iconSource(icon, colorHex(tk.MutedForeground)); src != nil {
			ui.Image(c, src).Width(iconSize).Height(iconSize).IgnoreInput(true)
		}
	})
}

// sweetAppUsagePanel is the popover opened by the reply's usage pill: this
// turn's summed provider usage and cache hit rate, anchored under the pill
// and lined up with its left edge, opening to the right.
func (w *workspace) sweetAppUsagePanel(c *ui.Context, tk tokens, anchor ui.Element, m *paneMessage) {
	if m == nil || m.SweetMeta == nil {
		return
	}
	u := m.SweetMeta.Usage
	ui.PopoverBase(c, anchor, &m.UsageOpen, func(panel ui.Element) {
		panel = panel.Width(420).Gap(0).Padding(13, 16).Radius(12).Clip().
			AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(6, 0, 0, 0)
		panel.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if src := iconSource("database", colorHex(tk.Foreground)); src != nil {
					ui.Image(c, src).Width(15).Height(15).IgnoreInput(true)
				}
				ui.Text(c, locales.SweetAppTurnUsage()).FontSize(12.5).FontWeight(500).
					TextColor(tk.Foreground).SingleLine()
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("%s tok", sweetCommaInt(u.Total))).FontSize(12.5).
					TextColor(tk.Foreground).SingleLine()
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.08)).Margin(10, 0, 10, 0)
			hits := 0
			if denom := u.Input + u.CacheRead + u.CacheWrite; denom > 0 {
				hits = int(math.Round(float64(u.CacheRead) / float64(denom) * 100))
			}
			providerModel := u.Model
			if u.Provider != "" && u.Model != "" {
				providerModel = u.Provider + "/" + u.Model
			}
			rows := []struct{ label, value string }{
				{locales.SweetAppUsageProviderModel(), providerModel},
				{locales.SweetAppUsageCacheHit(), fmt.Sprintf("%d%%", hits)},
				{locales.SweetAppUsageUncachedInput(), fmt.Sprintf("%s tok", sweetCommaInt(u.Input))},
				{locales.SweetAppUsageCacheRead(), fmt.Sprintf("%s tok", sweetCommaInt(u.CacheRead))},
				{locales.SweetAppUsageCacheWrite(), fmt.Sprintf("%s tok", sweetCommaInt(u.CacheWrite))},
				{locales.SweetAppUsageOutput(), fmt.Sprintf("%s tok", sweetCommaInt(u.Output))},
			}
			for _, row := range rows {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Margin(0, 0, 7, 0).Children(func() {
					ui.Text(c, row.label).FontSize(12).TextColor(tk.MutedForeground).SingleLine()
					ui.Spacer(c)
					ui.Text(c, row.value).FontSize(12).TextColor(tk.Foreground).SingleLine()
				})
			}
		})
		panel = sweetAppSurface(c, panel, tk)
		panel = panel.Border(1, tk.Foreground.Alpha(0.10))
	})
}

type sweetForkMessage struct {
	EntryID string `json:"entryId"`
	Text    string `json:"text"`
}

// sweetAppFork forks Pi's session at the user message that started this
// reply, then trims the transcript to the forked branch.
func (w *workspace) sweetAppFork(a *sweetApp, m *paneMessage) {
	rpc := a.rpc
	if rpc == nil || a.busy {
		return
	}
	gen := a.gen
	idx := -1
	for i := range a.msgs {
		if &a.msgs[i] == m {
			idx = i
			break
		}
	}
	if idx <= 0 {
		return
	}
	userIdx := -1
	for i := idx - 1; i >= 0; i-- {
		if a.msgs[i].FromUser {
			userIdx = i
			break
		}
	}
	if userIdx < 0 {
		return
	}
	userText := a.msgs[userIdx].Text
	ordinal := 0
	for i := 0; i <= userIdx; i++ {
		if a.msgs[i].FromUser {
			ordinal++
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		fail := func(msg string) {
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			state, _ := fetchSweetPiState(sctx, rpc)
			scancel()
			w.onMain(func() {
				if a.gen != gen || a.rpc != rpc {
					return
				}
				if userIdx+1 <= len(a.msgs) {
					a.msgs = append([]paneMessage(nil), a.msgs[:userIdx+1]...)
				}
				a.streaming = ""
				a.turnText = ""
				a.turnAnswerStart = 0
				a.stream = paneMessage{Agent: agentSweet}
				if state != nil {
					if sweetSessionIDValid(state.SessionID) {
						a.sessionID = state.SessionID
					}
					a.sessionFile = state.SessionFile
					a.sessionName = state.SessionName
				}
				a.saveHistory()
				a.toEnd = true
				w.flash(locales.SweetAppForkDone())
				w.invalidate()
			})
		}
		resp, err := rpc.Call(ctx, map[string]any{"type": "get_fork_messages"})
		if err != nil {
			fail(err.Error())
			return
		}
		if !resp.Success {
			msg := resp.Error
			if msg == "" {
				msg = "get_fork_messages failed"
			}
			fail(msg)
			return
		}
		var data struct {
			Messages []sweetForkMessage `json:"messages"`
		}
		if json.Unmarshal(resp.Data, &data) != nil {
			fail("invalid fork list")
			return
		}
		entryID := ""
		want := strings.TrimSpace(userText)
		if ordinal-1 >= 0 && ordinal-1 < len(data.Messages) {
			cand := data.Messages[ordinal-1]
			if strings.TrimSpace(cand.Text) == want {
				entryID = cand.EntryID
			}
		}
		if entryID == "" {
			for _, fm := range data.Messages {
				if strings.TrimSpace(fm.Text) == want {
					entryID = fm.EntryID
					break
				}
			}
		}
		if entryID == "" {
			fail("message not found")
			return
		}
		fresp, ferr := rpc.Call(ctx, map[string]any{"type": "fork", "entryId": entryID})
		if ferr != nil {
			fail(ferr.Error())
			return
		}
		if !fresp.Success {
			msg := fresp.Error
			if msg == "" {
				msg = "fork failed"
			}
			fail(msg)
			return
		}
		var fd struct {
			Cancelled bool `json:"cancelled"`
		}
		if json.Unmarshal(fresp.Data, &fd) == nil && fd.Cancelled {
			fail("cancelled")
			return
		}
		w.onMain(func() {
			if userIdx+1 <= len(a.msgs) {
				a.msgs = append([]paneMessage(nil), a.msgs[:userIdx+1]...)
			}
			a.streaming = ""
			a.turnText = ""
			a.turnAnswerStart = 0
			a.stream = paneMessage{Agent: agentSweet}
			a.toEnd = true
			w.flash(locales.SweetAppForkDone())
			w.invalidate()
		})
	}()
}

// sweetImagePreview is one user message picture decoded for the bubble.
type sweetImagePreview struct {
	src  ui.ImageSource
	w, h float32
}

var sweetImagePreviewCache sync.Map   // path -> sweetImagePreview (zero src on failure)
var sweetImagePreviewLoading sync.Map // path -> struct{}, a decode queued

// decodeSweetImagePreview loads and decodes one attached picture, scaled
// down to a thumbnail's worth of pixels. It runs off the UI thread in the
// window, so opening a conversation with several screenshots does not
// stall the first frame.
func decodeSweetImagePreview(path string) sweetImagePreview {
	var out sweetImagePreview
	if data, err := os.ReadFile(path); err == nil {
		var src ui.ImageSource
		if s, err := ui.DecodeBitmapScaled(data, 960); err == nil {
			src = s
		} else if s, err := ui.DecodeImage(data); err == nil {
			src = s
		}
		if src != nil {
			if w, h := ui.ImageSize(src); w > 0 && h > 0 {
				out = sweetImagePreview{src: src, w: w, h: h}
			}
		}
	}
	return out
}

// sweetMessageImagePreview returns the cached picture, or nil while the
// background decode is still on its way; the window repaints when it lands.
// A headless workspace (tests, offscreen renders) decodes synchronously.
func (w *workspace) sweetMessageImagePreview(path string) *sweetImagePreview {
	if v, ok := sweetImagePreviewCache.Load(path); ok {
		prev := v.(sweetImagePreview)
		if prev.src == nil {
			return nil
		}
		return &prev
	}
	if w == nil || w.win == nil {
		out := decodeSweetImagePreview(path)
		sweetImagePreviewCache.Store(path, out)
		if out.src == nil {
			return nil
		}
		return &out
	}
	if _, running := sweetImagePreviewLoading.LoadOrStore(path, struct{}{}); !running {
		go func() {
			out := decodeSweetImagePreview(path)
			sweetImagePreviewCache.Store(path, out)
			sweetImagePreviewLoading.Delete(path)
			w.onMain(func() { w.invalidate() })
		}()
	}
	return nil
}

// sweetAppMessageImage draws one picture attached to a user prompt as a
// rounded thumbnail, keeping its aspect ratio inside a compact box. A picture
// that cannot be read or decoded falls back to a file chip, not a placeholder
// line in the message text.
func (w *workspace) sweetAppMessageImage(c *ui.Context, tk tokens, img sweetMessageImage) {
	const maxW, maxH float32 = 320, 240
	if prev := w.sweetMessageImagePreview(img.Path); prev != nil {
		scale := maxW / prev.w
		if h := maxH / prev.h; h < scale {
			scale = h
		}
		if scale > 1 {
			scale = 1
		}
		width, height := prev.w*scale, prev.h*scale
		el := ui.Image(c, prev.src).Width(width).Height(height).MaxWidthPercent(100).Radius(12).Clip().Fit(ui.Contain).IgnoreInput(true)
		if liquid(c) {
			el = el.Material(noticeGlass(tk))
		}
		if img.Name != "" {
			el = el.Tooltip(img.Name)
		}
		return
	}
	chip := ui.Row(c).Height(24).Padding(0, 7).Radius(7).AlignItems(ui.Center).Gap(5)
	chip = sweetAppChip(c, chip, tk)
	chip.Children(func() {
		if src := iconSource("file-image", colorHex(tk.MutedForeground)); src != nil {
			ui.Image(c, src).Width(12).Height(12).IgnoreInput(true)
		}
		ui.Text(c, img.Name).FontSize(11.5).TextColor(tk.Foreground).SingleLine().Shrink(1)
	})
}

// sweetAppMessageFile draws one file attached to a user prompt as a compact
// file card with its name, not a "[文件] name" placeholder line in the text.
func (w *workspace) sweetAppMessageFile(c *ui.Context, tk tokens, file sweetMessageFile) {
	chip := ui.Row(c).Height(28).Padding(0, 9).Radius(8).AlignItems(ui.Center).Gap(6)
	chip = sweetAppChip(c, chip, tk)
	if file.Path != "" {
		chip = chip.Tooltip(file.Path)
	}
	chip.Children(func() {
		if src := iconSource("file", colorHex(tk.MutedForeground)); src != nil {
			ui.Image(c, src).Width(13).Height(13).IgnoreInput(true)
		}
		ui.Text(c, file.Name).FontSize(12).TextColor(tk.Foreground).SingleLine().Shrink(1)
	})
}

// sweetAppReplyBody renders a reply's markdown; when AnswerStart marks a
// final conclusion after earlier progress text, it draws the TUI's dim rule
// between them.
func sweetAppReplyBody(c *ui.Context, tk tokens, m *paneMessage, style replyStyle) {
	beforeDoc, beforeSource, afterDoc, afterSource := m.splitDocuments()
	if beforeDoc != nil && afterDoc != nil {
		replyBlocks(c, tk, beforeSource, beforeDoc, style, true)
		ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.10)).Margin(8, 0, 12, 0)
		replyBlocks(c, tk, afterSource, afterDoc, style, false)
		return
	}
	doc, source := m.document()
	if doc == nil {
		return
	}
	replyBlocks(c, tk, source, doc, style, true)
}

func (w *workspace) sweetAppAssistantFooterPart(c *ui.Context, tk tokens, a *sweetApp, m *paneMessage) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Start).Gap(2).
		Margin(10, 0, 0, 0).Children(func() {
		w.sweetAppIconAction(c, tk, "copy", locales.SweetAppCopy(), func() {
			mygo.Clipboard.WriteText(m.Text)
			w.flash(locales.ReplyCopied())
		})
		w.sweetAppIconAction(c, tk, "branch", locales.SweetAppFork(), func() {
			w.sweetAppFork(a, m)
		})
		if m.SweetMeta != nil && m.SweetMeta.Usage.Total > 0 {
			label := fmt.Sprintf("%s %s tok", locales.SweetAppUsage(), sweetShortTokens(m.SweetMeta.Usage.Total))
			ub := ui.ButtonBase(c).Height(24).Padding(0, 6).Radius(6).AlignItems(ui.Center).Gap(4).
				Cursor(ui.CursorPointer).Tooltip(label).Label(label).OnClick(func() {
				m.UsageOpen = !m.UsageOpen
				w.invalidate()
			})
			ub = hoverWash(c, ub, tk)
			if m.UsageOpen && !ub.Hovered() {
				if glassChrome() && liquid(c) {
					ub = ub.Material(noticeGlass(tk))
				} else {
					ub = ub.Background(tk.Foreground.Alpha(0.07))
				}
			}
			ub.Children(func() {
				if src := iconSource("database", colorHex(tk.MutedForeground)); src != nil {
					ui.Image(c, src).Width(13).Height(13).IgnoreInput(true)
				}
				ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
			})
			w.sweetAppUsagePanel(c, tk, ub, m)
		}
		if label := sweetAppElapsedLabel(m.Elapsed); label != "" {
			ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).
				Margin(0, 0, 0, 8).SingleLine()
		}
	})
}

// sweetStreamStatusSize keeps the live thinking line quieter than the reply
// body while it shares the same text system.
func sweetStreamStatusSize(size float32) float32 {
	if size <= 0 {
		size = 13
	}
	return max(size*0.85, min(10.5, size-0.5))
}

// sweetAppStreamStatus renders the live thinking line under a streaming
// reply: the Eclipse mark, shimmering status, and elapsed time.
func (w *workspace) sweetAppStreamStatus(c *ui.Context, tk tokens, size float32) {
	statusSize := sweetStreamStatusSize(size)
	ui.Row(c).Key("sweet-stream-loading").FillWidth().Justify(ui.Start).AlignItems(ui.Center).Margin(4, 0, 4, 0).Children(func() {
		loading.Eclipse(c, loading.Options{Size: max(statusSize-1, 8), Color: tk.MutedForeground}).
			Label(locales.SweetAppThinking()).IgnoreInput(true)
	})
}

func (w *workspace) sweetAppMessage(c *ui.Context, tk tokens, a *sweetApp, m *paneMessage, size float32, family string, streaming bool, status string, last bool) {
	tail := float32(22)
	if last {
		tail = 0
	}
	if m.Notice {
		ui.Row(c).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(8).Margin(8, 0, tail, 0).Children(func() {
			ui.Text(c, m.Text).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
			if !m.At.IsZero() {
				ui.Text(c, sweetMessageTime(m.At)).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
			}
		})
		return
	}
	if m.FromUser {
		ui.Column(c).FillWidth().AlignItems(ui.End).Margin(0, 0, tail, 0).Children(func() {
			// The user's own message sits on the same liquid surface as the
			// composer, with a lifted paper card where glass is off.
			bubble := ui.Column(c).MaxWidthPercent(100).MaxWidth(520).Padding(6, 13).Radius(18).Gap(8)
			bubble = sweetAppSurface(c, bubble, tk).Clip()
			bubble.Children(func() {
				if len(m.Images) > 0 {
					ui.Row(c).Wrap().Gap(6).Children(func() {
						for _, img := range m.Images {
							w.sweetAppMessageImage(c, tk, img)
						}
					})
				}
				if len(m.Files) > 0 {
					ui.Row(c).Wrap().Gap(6).Children(func() {
						for _, file := range m.Files {
							w.sweetAppMessageFile(c, tk, file)
						}
					})
				}
				if strings.TrimSpace(m.Text) != "" {
					ui.RichText(c).Font(family).FontSize(size).LineHeight(1.7).TextColor(tk.Foreground).Children(func() {
						replyInlineText(c, m.Text, replyStyle{size: size, family: family, color: tk.Foreground, reading: true})
					})
				}
			})
		})
		return
	}
	if streaming {
		ui.Column(c).FillWidth().Children(func() {
			if strings.TrimSpace(m.Text) != "" {
				body := ui.Column(c.Key("sweet-stream-body")).FillWidth().
					Transition(ui.ElementTransition{
						Duration: 200 * time.Millisecond,
						Ease:     ui.EaseOut,
						Enter:    &ui.Motion{Y: 6, Opacity: 0},
					})
				body.Children(func() {
					style := replyStyle{size: size, family: family, color: tk.Foreground, syntax: true,
						reading: true, streaming: true, lineHeight: 1.8, paraGap: 18}
					sweetAppReplyBody(c, tk, m, style)
				})
			}
			w.sweetAppStreamStatus(c, tk, size)
		})
		return
	}
	doc, _ := m.document()
	if doc == nil {
		return
	}
	hasContent := strings.TrimSpace(m.Text) != ""
	if last {
		tail = 0
	} else {
		tail = 26
	}
	ui.Column(c).FillWidth().Margin(0, 0, tail, 0).Children(func() {
		if hasContent {
			body := ui.Column(c.Key("sweet-msg-body")).FillWidth().
				Transition(ui.ElementTransition{
					Duration: 220 * time.Millisecond,
					Ease:     ui.EaseOut,
					Enter:    &ui.Motion{Collapse: true},
					Exit:     &ui.Motion{Collapse: true},
				})
			body.Children(func() {
				sweetAppReplyBody(c, tk, m, replyStyle{size: size, family: family, color: tk.Foreground, syntax: true,
					reading: true, lineHeight: 1.8, paraGap: 18})
				// One quiet row under the reply, left-aligned with its text:
				// 24pt actions on a 2pt gap, a compact usage chip, then the time.
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Start).Gap(2).
					Margin(10, 0, 0, 0).Children(func() {
					w.sweetAppIconAction(c, tk, "copy", locales.SweetAppCopy(), func() {
						mygo.Clipboard.WriteText(m.Text)
						w.flash(locales.ReplyCopied())
					})
					w.sweetAppIconAction(c, tk, "branch", locales.SweetAppFork(), func() {
						w.sweetAppFork(a, m)
					})
					if m.SweetMeta != nil && m.SweetMeta.Usage.Total > 0 {
						label := fmt.Sprintf("%s %s tok", locales.SweetAppUsage(), sweetShortTokens(m.SweetMeta.Usage.Total))
						ub := ui.ButtonBase(c).Height(24).Padding(0, 6).Radius(6).AlignItems(ui.Center).Gap(4).
							Cursor(ui.CursorPointer).Tooltip(label).Label(label).OnClick(func() {
							m.UsageOpen = !m.UsageOpen
							w.invalidate()
						})
						ub = hoverWash(c, ub, tk)
						if m.UsageOpen && !ub.Hovered() {
							if glassChrome() && liquid(c) {
								ub = ub.Material(noticeGlass(tk))
							} else {
								ub = ub.Background(tk.Foreground.Alpha(0.07))
							}
						}
						ub.Children(func() {
							if src := iconSource("database", colorHex(tk.MutedForeground)); src != nil {
								ui.Image(c, src).Width(13).Height(13).IgnoreInput(true)
							}
							ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
						})
						w.sweetAppUsagePanel(c, tk, ub, m)
					}
					if label := sweetAppElapsedLabel(m.Elapsed); label != "" {
						ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).
							Margin(0, 0, 0, 8).SingleLine()
					}
				})
			})
		}
	})
}

func (w *workspace) sweetAppComposer(c *ui.Context, tk tokens, a *sweetApp, p *pane, ws *workspace, size float32, family string) {
	// The composer's highlights wear the ink colour rather than the system
	// accent: black on the light card, white on the dark one.
	accent := tk.Foreground
	composer := ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Padding(0, sweetAppPadX, 0, sweetAppPadX)
	composer = composer.Draw(func(pt *ui.Painter, r ui.Rect) {
		if r.H > 0 && math.Abs(float64(r.H-a.composerH)) > 0.01 {
			a.composerH = r.H
			if ws != nil {
				ws.sweetComposerH = r.H
			}
			pt.AnimationFrame()
		} else if r.H > 0 && ws != nil && ws.sweetComposerH != r.H {
			ws.sweetComposerH = r.H
		}
	})
	composer.Children(func() {
		inner := ui.Column(c).FillWidth().MaxWidth(sweetAppMeasure()).Padding(8, 0, 12, 0)
		inner = inner.Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			if liquid(c) && pt.NativeGlassSupported() {
				pt.Hole(r, [4]float32{})
				return
			}
			pt.Fill(r, tk.Background, 0)
		})
		inner.Children(func() {
			// While the reader is scrolled up from the end, a small centered
			// button floats just above the editor and returns to the bottom,
			// taking no room from the conversation's layout.
			if !a.historyLoading && !a.isEmpty() && a.listReady && !a.list.AtEnd() {
				jump := ui.Row(c.Key("sweet-jump-bottom")).Absolute().Left(0).Right(0).Top(-38).Height(28).Justify(ui.Center).ZIndex(1)
				jump = jump.Transition(ui.ElementTransition{
					Duration: 180 * time.Millisecond,
					Ease:     ui.EaseOut,
					Enter:    &ui.Motion{Y: 6, Opacity: 0, Scale: 0.9},
					Exit:     &ui.Motion{Y: 6, Opacity: 0, Scale: 0.9},
				})
				jump.Children(func() {
					b := ui.ButtonBase(c).Width(28).Height(28).Radius(14).Center().
						Cursor(ui.CursorPointer).Tooltip(locales.SweetAppScrollToBottom()).
						Label(locales.SweetAppScrollToBottom()).OnClick(func() {
						a.list.ScrollToEnd()
						w.invalidate()
					})
					b = sweetAppChip(c, b, tk)
					b = hoverWash(c, b, tk)
					b = pressFeedback(b)
					b.Children(func() {
						if src := iconSource("chevron-down", colorHex(tk.MutedForeground)); src != nil {
							ui.Image(c, src).Width(20).Height(20).IgnoreInput(true)
						}
					})
				})
			}
			w.sweetAppComposerPills(c, tk, a, size, family, accent)
			var in ui.Element
			var card ui.Element
			frame := ui.Column(c).FillWidth()
			frame.Children(func() {
				card = ui.Column(c).FillWidth().Gap(4).Padding(14, 18, 12, 18).Radius(22)
				card.Children(func() {
					if a.subagentsOpen && len(a.subagentCalls) > 0 {
						w.sweetAppSubagentPanel(c, tk, a, accent)
					}
					w.sweetAppChecklist(c, tk, a, accent)
					if a.slashCmd != "" {
						row := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).
							Transition(ui.ElementTransition{
								Duration: 180 * time.Millisecond,
								Ease:     ui.EaseOut,
								Enter:    &ui.Motion{Collapse: true},
								Exit:     &ui.Motion{Collapse: true},
							})
						row.Children(func() {
							chip := ui.Row(c.Key("sweet-slash-command:"+a.slashCmd)).Height(24).Padding(0, 6).Radius(7).AlignItems(ui.Center).Gap(5)
							chip = chip.Transition(ui.ElementTransition{
								Duration: 160 * time.Millisecond,
								Ease:     ui.EaseOut,
								Enter:    &ui.Motion{Y: 4, Opacity: 0, Scale: 0.92},
								Exit:     &ui.Motion{Y: -2, Opacity: 0, Scale: 0.92},
							})
							chip = sweetAppChip(c, chip, tk)
							chip = chip.Tooltip("/" + a.slashCmd)
							chip.Children(func() {
								ui.Text(c, "/"+a.slashCmd).FontSize(11.5).FontWeight(600).TextColor(accent).SingleLine().Shrink(1)
								rm := ui.ButtonBase(c).Width(16).Height(16).Radius(4).Center().
									Cursor(ui.CursorPointer).Tooltip(locales.Cancel()).
									Label(locales.Cancel()).OnClick(func() {
									a.clearSlashCommand()
									a.wantFocus = true
									w.invalidate()
								})
								rm.Children(func() {
									if src := iconSource("x", colorHex(tk.MutedForeground)); src != nil {
										ui.Image(c, src).Width(9).Height(9).IgnoreInput(true)
									}
								})
							})
						})
					}
					if len(a.mentions) > 0 {
						row := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).
							Transition(ui.ElementTransition{
								Duration: 180 * time.Millisecond,
								Ease:     ui.EaseOut,
								Enter:    &ui.Motion{Collapse: true},
								Exit:     &ui.Motion{Collapse: true},
							})
						row.Children(func() {
							for i := range a.mentions {
								mn := a.mentions[i]
								idx := i
								chip := ui.Row(c.Key("sweet-mention:"+mn.Title)).Height(24).Padding(0, 6).Radius(7).AlignItems(ui.Center).Gap(5)
								chip = chip.Transition(ui.ElementTransition{
									Duration: 160 * time.Millisecond,
									Ease:     ui.EaseOut,
									Enter:    &ui.Motion{Y: 4, Opacity: 0, Scale: 0.92},
									Exit:     &ui.Motion{Y: -2, Opacity: 0, Scale: 0.92},
								})
								chip = sweetAppChip(c, chip, tk)
								chip = chip.Tooltip(mn.Title)
								chip.Children(func() {
									if src := agentLogoSource(agentSweet, tk); src != nil {
										ui.Image(c, src).Width(13).Height(13).IgnoreInput(true)
									}
									ui.Text(c, "@"+mn.Title).FontSize(11.5).TextColor(tk.Foreground).SingleLine().Shrink(1)
									rm := ui.ButtonBase(c).Width(16).Height(16).Radius(4).Center().
										Cursor(ui.CursorPointer).Tooltip(locales.SweetAppRemoveMention()).
										Label(locales.SweetAppRemoveMention()).OnClick(func() {
										if idx >= 0 && idx < len(a.mentions) {
											a.mentions = append(a.mentions[:idx], a.mentions[idx+1:]...)
										}
										a.wantFocus = true
										w.invalidate()
									})
									rm.Children(func() {
										if src := iconSource("x", colorHex(tk.MutedForeground)); src != nil {
											ui.Image(c, src).Width(9).Height(9).IgnoreInput(true)
										}
									})
								})
							}
						})
					}
					if len(a.attachments) > 0 {
						row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).
							Transition(ui.ElementTransition{
								Duration: 180 * time.Millisecond,
								Ease:     ui.EaseOut,
								Enter:    &ui.Motion{Collapse: true},
								Exit:     &ui.Motion{Collapse: true},
							})
						row.Children(func() {
							for i := range a.attachments {
								at := a.attachments[i]
								idx := i
								iconName := "file"
								if at.Image {
									iconName = "file-image"
								}
								chip := ui.Row(c.Key("sweet-attachment:"+at.Path)).Height(24).Padding(0, 6).Radius(7).AlignItems(ui.Center).Gap(5)
								chip = chip.Transition(ui.ElementTransition{
									Duration: 160 * time.Millisecond,
									Ease:     ui.EaseOut,
									Enter:    &ui.Motion{Y: 4, Opacity: 0, Scale: 0.92},
									Exit:     &ui.Motion{Y: -2, Opacity: 0, Scale: 0.92},
								})
								chip = sweetAppChip(c, chip, tk)
								chip = chip.Tooltip(at.Path)
								chip.Children(func() {
									if src := iconSource(iconName, colorHex(tk.MutedForeground)); src != nil {
										ui.Image(c, src).Width(12).Height(12).IgnoreInput(true)
									}
									ui.Text(c, at.Name).FontSize(11.5).TextColor(tk.Foreground).SingleLine().Shrink(1)
									rm := ui.ButtonBase(c).Width(16).Height(16).Radius(4).Center().
										Cursor(ui.CursorPointer).Tooltip(locales.SweetAppAttachRemove()).
										Label(locales.SweetAppAttachRemove()).OnClick(func() {
										if idx >= 0 && idx < len(a.attachments) {
											a.attachments = append(a.attachments[:idx], a.attachments[idx+1:]...)
										}
										w.invalidate()
									})
									rm.Children(func() {
										if src := iconSource("x", colorHex(tk.MutedForeground)); src != nil {
											ui.Image(c, src).Width(9).Height(9).IgnoreInput(true)
										}
									})
								})
							}
						})
					}
					in = ui.TextAreaBase(c.Key("sweet-input:"+p.ID), &a.draft).FillWidth().Lines(1, 8).MinHeight(26).
						Font("").FontSize(size).LineHeight(1.5).Padding(2, 2).Radius(10).
						Placeholder(locales.SweetAppPlaceholder()).PlaceholderColor(tk.MutedForeground).
						TextColor(tk.Foreground)
					if p.ID == ws.FocusedPane && (!a.focusedOnce || a.wantFocus) {
						focusNow := true
						if a.focusedOnce {
							// The keyed input outlives frames, and AutoFocus only acts
							// on a control born this frame; Focus brings the caret back
							// after a paste, a removed chip, or a closed popover.
							// Refocusing while the input method composes resets its
							// context and drops the pinyin being typed, so a pending
							// focus waits for the composition to commit.
							focusNow = !in.Composing()
							if focusNow {
								in = in.Focus(ui.FocusOptions{PreventScroll: true})
							}
						} else {
							in = in.AutoFocus()
						}
						if focusNow {
							a.focusedOnce = true
							a.wantFocus = false
						}
					}
					svc := c.Services()
					in = in.OnPaste(func(text string) bool {
						// A Finder copy or a copied screenshot pastes as
						// attachments; plain text keeps the input's own paste.
						added := false
						if data := svc.ReadClipboardData(transfer.FileList, transfer.URIList); len(data.Items()) > 0 {
							if files, err := data.Files(); err == nil && len(files) > 0 {
								added = sweetAddAttachments(a, files)
							}
						}
						if !added {
							// Copy as Pathname, or a path selected in a terminal,
							// arrives as text: it belongs on a chip, not in the draft.
							if paths := sweetPastedPaths(text); len(paths) > 0 {
								added = sweetAddAttachments(a, paths)
							}
						}
						if !added {
							if data := svc.ReadClipboardData(transfer.PNG); len(data.Items()) > 0 {
								if png, err := data.Read(transfer.PNG); err == nil && len(png) > 0 {
									if path, name, err := w.sweetSavePastedImage(png); err == nil {
										a.attachments = append(a.attachments, sweetAttachment{
											Path: path, Name: name, Image: true,
										})
										added = true
									}
								}
							}
						}
						// Text copied out of a terminal can carry the escape
						// sequences a pane printed, bracketed-paste markers among
						// them, and inserting those leaves visible junk in the
						// draft. Clean ones are inserted by the view instead, at
						// the caret, so the paste still lands where it was pasted.
						if !added {
							if cleaned, changed := sweetStripPasteControls(text); changed {
								a.pasteInsert = cleaned
								a.pastePending = true
								added = true
							}
						}
						// Keep the caret in the input after any paste: a pasted file
						// or screenshot adds an attachment row above it, and plain
						// text pasted from another app can leave it unfocused too.
						if p.ID == ws.FocusedPane {
							a.wantFocus = true
							w.invalidate()
						}
						return added
					})
					if a.pastePending {
						start, end := in.TextSelection()
						in = in.ReplaceText(start, end, a.pasteInsert)
						a.pasteInsert, a.pastePending = "", false
					}
					in.OnTextKey(func(k ui.TextKey) bool {
						if a.slashOpen && !a.modelOpen && !a.slashDismissed {
							if q, ok := sweetSlashQuery(k.Text()); ok {
								if matches := a.slashMatches(q); len(matches) > 0 {
									if a.slashQuery != q {
										a.slashQuery = q
										a.slashSel = 0
										a.slashScroll.Y = 0
									}
									if a.slashSel < 0 || a.slashSel >= len(matches) {
										a.slashSel = 0
									}
									switch {
									case k.Key == ui.KeyUp && k.Mods == 0:
										a.slashSel = (a.slashSel - 1 + len(matches)) % len(matches)
										a.revealSlashSelection()
										w.invalidate()
										return true
									case k.Key == ui.KeyDown && k.Mods == 0:
										a.slashSel = (a.slashSel + 1) % len(matches)
										a.revealSlashSelection()
										w.invalidate()
										return true
									case k.Key == ui.KeyTab && k.Mods == 0, k.Key == ui.KeyEnter && k.Mods == 0:
										a.chooseSlashCommand(matches[a.slashSel])
										k.SetText("")
										a.slashDismissed, a.mentionDismissed = false, false
										w.invalidate()
										return true
									}
								}
							}
						}
						a.slashDismissed, a.mentionDismissed = false, false
						if k.Key == ui.KeyBackspace && k.Mods == 0 && a.slashCmd != "" && k.Text() == "" {
							a.clearSlashCommand()
							a.wantFocus = true
							w.invalidate()
							return true
						}
						if k.Key != ui.KeyEnter || k.Mods != 0 {
							return false
						}
						text := strings.TrimSpace(k.Text())
						if a.exited && !a.starting {
							a.retry()
							return true
						}
						if (text == "" && len(a.attachments) == 0 && len(a.mentions) == 0 && a.slashCmd == "") || !a.started || a.rpc == nil {
							return true
						}
						k.SetText("")
						a.submit(text)
						return true
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Margin(4, 0, 0, 0).Children(func() {
						w.sweetAppModelButton(c, tk, a, accent)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
							w.sweetAppContextGauge(c, tk, a, accent)
							now := time.Now()
							speed, ok := a.currentSpeed(now)
							speed, ok = a.displaySpeed(now, speed, ok)
							label := sweetFormatSpeed(speed, ok)
							color := tk.MutedForeground
							if ok {
								// Same five bands as Sweet's TUI speed badge.
								color = sweetSpeedColor(speed)
							}
							badge := ui.ButtonBase(c).Height(24).Padding(0, 2).Radius(6).
								AlignItems(ui.Center).Tooltip(label).Label(label)
							badge = hoverWash(c, badge, tk)
							badge.Children(func() {
								if src := iconSource(sweetSpeedIcon(speed, ok), colorHex(color)); src != nil {
									ui.Image(c, src).Key("sweet-speed-icon").Width(19).Height(19).IgnoreInput(true).
										ContentTransition(ui.ContentTransition{Animation: &sweetSpeedIconMotion})
								}
							})
						})
						ui.Spacer(c)
						w.sweetAppPlanChips(c, tk, a, accent)
						w.sweetAppIconActionSized(c, tk, "paperclip", locales.SweetAppAttach(), 19, func() {
							w.pickSweetAttachments(a)
						})
						w.sweetAppIconActionSized(c, tk, "at", locales.SweetAppMention(), 19, func() {
							a.toggleMentionPicker()
						})
						ready := (strings.TrimSpace(a.draft) != "" || a.slashCmd != "" || len(a.attachments) > 0 || len(a.mentions) > 0) && a.started && a.rpc != nil
						stopping := a.busy && !ready
						label := locales.SweetAppSend()
						if stopping {
							label = locales.SweetAppStop()
						}
						b := ui.ButtonBase(c.Key("sweet-send")).Width(32).Height(32).Radius(16).Center().
							Cursor(ui.CursorPointer).Label(label).Disabled(!stopping && !ready).
							OnClick(func() {
								if a.exited && !a.starting {
									a.retry()
									return
								}
								if stopping {
									a.abort()
									return
								}
								if ready {
									a.submit(a.draft)
								}
							})
						iconColor := tk.MutedForeground.Alpha(0.6)
						icon := sweetSendIcon
						if stopping {
							iconColor = tk.Foreground
							icon = sweetStopIcon
						} else if ready {
							// The send button fills with the ink, so its mark
							// is the surface colour, not white on white.
							iconColor = tk.Background
							if glassChrome() && liquid(c) {
								iconColor = tk.Foreground
							}
							if a.busy {
								icon = sweetSteerIcon
							}
						}
						if glassChrome() && liquid(c) {
							b = b.Border(1, ui.Transparent).Material(noticeGlass(tk))
							if stopping || ready {
								b = hoverWash(c, b, tk)
							}
						} else {
							border := ui.Transparent
							bg := tk.Foreground.Alpha(0.06)
							switch {
							case stopping:
								border = tk.Border
								bg = tk.Foreground.Alpha(0.07)
								if b.Hovered() {
									bg = tk.Foreground.Alpha(0.11)
								}
							case ready:
								bg = accent
								if b.Hovered() {
									bg = accent.MixOklab(tk.Background, 0.14)
								}
							}
							b = b.Border(1, border)
							b = b.Background(b.AnimateColor("sweetSendBg", bg, ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}))
						}
						if stopping || ready {
							b = pressFeedback(b)
						}
						b.Children(func() {
							ui.Icon(c, icon).Width(18).Height(18).TextColor(iconColor).
								ContentTransition(ui.ContentTransition{Animation: &sweetSendIconMotion})
						})
					})
				})
				card = sweetAppSurface(c, card, tk)
				if (in.Focused() || a.wantFocus) && !liquid(c) {
					card = card.Border(1, tk.Foreground.Alpha(0.22))
				}
			})
			// The command and mention palettes are popovers anchored to the
			// input, so a click anywhere outside or Escape closes them.
			if q, ok := sweetSlashQuery(a.draft); ok && !a.modelOpen && !a.slashDismissed {
				if matches := a.slashMatches(q); len(matches) > 0 {
					if !a.slashOpen || a.slashQuery != q {
						a.slashQuery = q
						a.slashSel = 0
						a.slashScroll.Y = 0
					}
					a.slashOpen = true
					w.sweetAppSlashPicker(c, tk, a, in, q)
					if !a.slashOpen {
						// PopoverBase closed it from an outside click or Escape.
						a.slashDismissed = true
						if p.ID == ws.FocusedPane {
							a.wantFocus = true
						}
						w.invalidate()
					}
				} else {
					a.slashOpen = false
				}
			} else {
				a.slashOpen = false
			}
			mentionQuery, mentionAt, hasMention := sweetMentionQuery(a.draft)
			if hasMention && !a.modelOpen && !a.slashOpen && !a.mentionDismissed {
				a.mentionOpen = true
				w.sweetAppMentionPicker(c, tk, a, card, mentionQuery, mentionAt)
				if !a.mentionOpen {
					// PopoverBase closed it from an outside click or Escape:
					// drop the trailing @query that opened it.
					if mentionAt >= 0 && mentionAt <= len(a.draft) {
						cut := len([]rune(a.draft[:mentionAt]))
						runes := []rune(a.draft)
						if cut <= len(runes) {
							a.draft = strings.TrimRight(string(runes[:cut]), " ")
						}
					}
					if p.ID == ws.FocusedPane {
						a.wantFocus = true
					}
					a.mentionDismissed = true
					w.invalidate()
				}
			} else {
				a.mentionOpen = false
			}
		})
	})
}

// sweetAppComposerPills lays out the row just above the input card: a queued
// prompt on the left and the live elapsed timer, or compaction status, in the
// center.
func (w *workspace) sweetAppComposerPills(c *ui.Context, tk tokens, a *sweetApp, size float32, family string, accent ui.Color) {
	compacting := a.compacting
	busy := a.busy || compacting
	pending := a.pendingPrompt != nil
	if !busy && !pending {
		return
	}
	ui.Row(c).Key("sweet-composer-pills").FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 6, 2).Children(func() {
		ui.Row(c).Key("sweet-composer-left").Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
			if pending {
				w.sweetAppPendingPrompt(c, tk, a, size, family)
			}
		})
		ui.Row(c).Key("sweet-composer-center").Shrink(0).AlignItems(ui.Center).Children(func() {
			if compacting {
				w.sweetAppThinkingStatus(c, tk, a, accent)
			} else if elapsed, ok := sweetAppElapsed(a); ok {
				ui.Text(c, elapsed).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
			}
		})
		ui.Row(c).Key("sweet-composer-right").Grow(1).Shrink(1).MinWidth(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {})
	})
}

// sweetAppThinkingStatus is the compaction status above the input card: the
// shimmering title and its percentage. The elapsed clock sits beside the
// speed badge in the bottom toolbar.
func (w *workspace) sweetAppThinkingStatus(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	if !a.compacting {
		return
	}
	pill := ui.Row(c).Key("sweet-thinking-status").Height(24).AlignItems(ui.Center).Gap(5).Shrink(0)
	pill.Children(func() {
		title := strings.TrimRight(a.statusText(), "…. ")
		if title == "" {
			title = strings.TrimRight(locales.SweetAppCompacting(), "…. ")
		}
		sweetShimmerText(c, tk.MutedForeground, accent, title, time.Now(), 12.5)
		if a.compactionPct > 0 {
			ui.Text(c, fmt.Sprintf("%d%%", a.compactionPct)).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
		}
		if elapsed, ok := sweetAppElapsed(a); ok {
			ui.Text(c, elapsed).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
		}
	})
}

// sweetAppElapsed reports the live elapsed time on the thinking line while a
// turn or compaction runs, and in the compaction status above the composer.
func sweetAppElapsed(a *sweetApp) (string, bool) {
	if a == nil || (!a.busy && !a.compacting) {
		return "", false
	}
	var start time.Time
	if a.compacting && !a.compactionStarted.IsZero() {
		start = a.compactionStarted
	}
	if start.IsZero() {
		start = a.turnStart
	}
	if start.IsZero() {
		start = a.stepStart
	}
	if start.IsZero() {
		return sweetElapsed(0), true
	}
	return sweetElapsed(time.Since(start)), true
}

// sweetAppPlanChips shows the plan and subagent badges in the composer's
// bottom row, beside the model and attachment controls.
func (w *workspace) sweetAppPlanChips(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	if len(a.checklist) == 0 && len(a.subagentCalls) == 0 {
		return
	}
	ui.Row(c).Key("sweet-plan-bar").AlignItems(ui.Center).Gap(6).Children(func() {
		if len(a.checklist) > 0 {
			done, total := a.checklistCounts()
			pct := float32(0)
			if total > 0 {
				pct = float32(done) / float32(total)
			}
			label := fmt.Sprintf("%s %d/%d", locales.SweetAppPlan(), done, total)
			chip := ui.ButtonBase(c.Key("sweet-plan-chip")).Height(22).Padding(0, 6).Radius(6).
				AlignItems(ui.Center).Gap(5).Shrink(0).Cursor(ui.CursorPointer).Label(label).OnClick(func() {
				a.checklistOpen = !a.checklistOpen
				a.saveHistory()
				w.invalidate()
			})
			rot := float32(0)
			if a.checklistOpen {
				rot = 180
			}
			rot = chip.AnimateTo("sweet-plan-chevron", rot, ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut})
			bar := chip.AnimateTo("sweet-plan-progress", pct, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
			chip = chip.Border(1, ui.Transparent)
			chip = hoverWash(c, chip, tk)
			chip.Children(func() {
				ui.Row(c).Width(30).Height(4).Radius(2).Background(tk.Foreground.Alpha(0.12)).Children(func() {
					if bar > 0.001 {
						ui.Box(c).Width(max(30*bar, 3)).Height(4).Radius(2).Background(accent)
					}
				})
				ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
				if src := iconSource("chevron-down", colorHex(tk.MutedForeground)); src != nil {
					ui.Image(c, src).Width(10).Height(10).Rotate(rot).IgnoreInput(true)
				}
			})
		}
		if len(a.subagentCalls) > 0 {
			total := sweetSubagentCount(a)
			label := fmt.Sprintf("%s %d", locales.SweetAppSubagents(), total)
			chip := ui.ButtonBase(c.Key("sweet-subagent-chip")).Height(22).Padding(0, 6).Radius(6).
				AlignItems(ui.Center).Gap(5).Shrink(0).Cursor(ui.CursorPointer).Label(label).OnClick(func() {
				a.subagentsOpen = !a.subagentsOpen
				a.saveHistory()
				w.invalidate()
			})
			chip = chip.Border(1, ui.Transparent)
			chip = hoverWash(c, chip, tk)
			chip.Children(func() {
				dot := tk.MutedForeground
				if sweetSubagentHasActive(a) {
					dot = tk.Working
				}
				ui.Box(c).Width(6).Height(6).Radius(3).Background(dot)
				ui.Text(c, label).FontSize(11.5).TextColor(tk.MutedForeground).SingleLine()
				if src := iconSource("chevron-down", colorHex(tk.MutedForeground)); src != nil {
					ui.Image(c, src).Width(10).Height(10).IgnoreInput(true)
				}
			})
		}
	})
}

// sweetAppModelButton is the model selector in the composer's bottom row,
// right beside the attachment button and on its left.
func (w *workspace) sweetAppModelButton(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	model := a.model
	if model == "" {
		model = locales.NewSweetApp()
	}
	mbtn := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(8).AlignItems(ui.Center).Gap(5).
		Cursor(ui.CursorPointer).Label(model).Tooltip(locales.SweetAppModels()).
		OnClick(a.toggleModelPicker)
	mbtn = mbtn.Border(1, ui.Transparent)
	mbtn = hoverWash(c, mbtn, tk)
	if a.modelOpen && !mbtn.Hovered() {
		if glassChrome() && liquid(c) {
			mbtn = mbtn.Material(noticeGlass(tk))
		} else {
			mbtn = mbtn.Background(tk.Foreground.Alpha(0.07))
		}
	}
	mbtn.Children(func() {
		vendor := a.modelVendor
		if vendor == "" {
			vendor = sweetModelVendor(a.modelProvider, a.modelID, a.model)
		}
		sweetAppVendorGlyph(c, tk, vendor)
		ui.Text(c, model).FontSize(12.5).TextColor(tk.MutedForeground).SingleLine().Shrink(1)
		icon := "chevron-down"
		if a.modelOpen {
			icon = "chevron-up"
		}
		src := iconSource(icon, colorHex(tk.MutedForeground))
		if src == nil {
			src = iconSource("chevron-down", colorHex(tk.MutedForeground))
		}
		if src != nil {
			ui.Image(c, src).Width(10).Height(10).IgnoreInput(true)
		}
	})
	w.sweetAppModelPicker(c, tk, a, accent, mbtn)
}

// sweetAppPendingPrompt draws a small centered preview of a prompt waiting
// behind compaction, close above the composer so it reads as part of the
// input rather than another chat bubble. It does not cut the input border.
func (w *workspace) sweetAppPendingPrompt(c *ui.Context, tk tokens, a *sweetApp, size float32, family string) {
	p := a.pendingPrompt
	if p == nil {
		return
	}
	display := p.text
	if len(p.mentions) > 0 {
		refs := make([]string, 0, len(p.mentions))
		for _, mn := range p.mentions {
			refs = append(refs, "@"+mn.Title)
		}
		prefix := strings.Join(refs, " ")
		if strings.TrimSpace(display) != "" {
			display = prefix + " " + display
		} else {
			display = prefix
		}
	}
	var images []sweetMessageImage
	var files []sweetMessageFile
	for _, at := range p.atts {
		if at.Image {
			images = append(images, sweetMessageImage{Path: at.Path, Name: at.Name})
		} else {
			files = append(files, sweetMessageFile{Path: at.Path, Name: at.Name})
		}
	}
	if strings.TrimSpace(display) == "" && len(images) == 0 && len(files) == 0 {
		return
	}
	previewSize := size - 3
	if previewSize > 12.5 {
		previewSize = 12.5
	}
	if previewSize < 11 {
		previewSize = 11
	}
	ui.Row(c).Key("sweet-pending-prompt").Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		bubble := ui.Column(c).MaxWidthPercent(100).MaxWidth(420).Padding(5, 10).Radius(12).Gap(4).Shrink(1).MinWidth(0)
		bubble = sweetAppSurface(c, bubble, tk).Border(1, tk.Foreground.Alpha(0.08)).Clip()
		bubble.Children(func() {
			if len(images) > 0 || len(files) > 0 {
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
					chip := func(icon, name string) {
						el := ui.Row(c).Height(20).Padding(0, 6).Radius(6).AlignItems(ui.Center).Gap(4)
						el = sweetAppChip(c, el, tk)
						el.Children(func() {
							if src := iconSource(icon, colorHex(tk.MutedForeground)); src != nil {
								ui.Image(c, src).Width(10).Height(10).IgnoreInput(true)
							}
							ui.Text(c, name).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
						})
					}
					for _, img := range images {
						chip("file-image", img.Name)
					}
					for _, file := range files {
						chip("file", file.Name)
					}
				})
			}
			if strings.TrimSpace(display) != "" {
				ui.Row(c).AlignItems(ui.Start).Gap(5).Children(func() {
					if src := iconSource("arrow-right", colorHex(tk.MutedForeground)); src != nil {
						ui.Row(c).Height(previewSize * 1.45).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Image(c, src).Width(12).Height(12).IgnoreInput(true)
						})
					}
					ui.Text(c, display).FontSize(previewSize).LineHeight(1.45).TextColor(tk.Foreground).Shrink(1)
				})
			}
		})
	})
}

// sweetAppSlashPicker lists the slash commands matching the query being
// typed after a leading /, in a popover anchored to the input.
func (w *workspace) sweetAppSlashPicker(c *ui.Context, tk tokens, a *sweetApp, anchor ui.Element, query string) {
	matches := a.slashMatches(query)
	if len(matches) == 0 {
		a.slashOpen = false
		return
	}
	if a.slashQuery != query {
		a.slashQuery = query
		a.slashSel = 0
	}
	if a.slashSel < 0 || a.slashSel >= len(matches) {
		a.slashSel = 0
	}
	accent := tk.Foreground
	ui.PopoverBase(c, anchor, &a.slashOpen, func(panel ui.Element) {
		panel = panel.Width(540).MaxWidthPercent(92).Padding(6).Clip().Radius(14)
		panel = sweetAppSurface(c, panel, tk)
		panel = panel.Border(1, tk.Foreground.Alpha(0.10))
		panel.Children(func() {
			ui.Text(c, locales.SweetAppCommands()).FontSize(11.5).TextColor(tk.MutedForeground).
				Padding(6, 8).SingleLine()
			key := "sweet-slash"
			if a.pane != nil {
				key += "-" + a.pane.ID
			}
			scroll := ui.Scroll(c.Key(key)).FillWidth().MaxHeight(320).TrackScroll(&a.slashScroll)
			scroll.Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for i, cmd := range matches {
						cmdCopy := cmd
						selected := i == a.slashSel
						row := ui.ButtonBase(c).FillWidth().Height(34).Padding(0, 10).Radius(8).
							AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).Label("/" + cmd.Name)
						row = hoverWash(c, row, tk)
						if selected {
							row = row.Background(accent.Alpha(0.14))
						}
						row.OnClick(func() {
							a.chooseSlashCommand(cmdCopy)
							w.invalidate()
						})
						row.Children(func() {
							nameColor := tk.Foreground
							weight := 500
							if selected {
								nameColor = accent
								weight = 600
							}
							ui.Text(c, "/"+cmd.Name).FontSize(12.5).FontWeight(weight).
								TextColor(nameColor).SingleLine().Shrink(0)
							if cmd.ArgHint != "" {
								ui.Text(c, cmd.ArgHint).FontSize(11).TextColor(tk.MutedForeground).SingleLine().Shrink(0)
							}
							if cmd.Description != "" {
								ui.Text(c, cmd.Description).FontSize(11.5).TextColor(tk.MutedForeground).
									SingleLine().Shrink(1)
							}
							ui.Spacer(c)
						})
					}
				})
			})
		})
	})
}

// toggleMentionPicker toggles the @ mention popup from the composer button:
// closed shows it (adding a trailing @ when needed), open closes it and
// drops the trailing @query the same way Escape/outside click does.
func (a *sweetApp) toggleMentionPicker() {
	_, at, hasMention := sweetMentionQuery(a.draft)
	showing := hasMention && !a.mentionDismissed && !a.modelOpen && !a.slashOpen
	if showing {
		a.mentionDismissed = true
		a.mentionOpen = false
		if at >= 0 && at <= len(a.draft) {
			cut := len([]rune(a.draft[:at]))
			runes := []rune(a.draft)
			if cut <= len(runes) {
				a.draft = strings.TrimRight(string(runes[:cut]), " ")
			}
		}
		a.wantFocus = true
		if a.ws != nil {
			a.ws.invalidate()
		}
		return
	}
	a.slashDismissed, a.mentionDismissed = false, false
	a.modelOpen = false
	a.mentionOpen = false
	if !hasMention {
		if a.draft != "" {
			runes := []rune(a.draft)
			if r := runes[len(runes)-1]; r != ' ' && r != 10 && r != 9 {
				a.draft += " "
			}
		}
		a.draft += "@"
	}
	a.wantFocus = true
	if a.ws != nil {
		a.ws.invalidate()
	}
}

// sweetAppMentionPicker lists the other Sweet App conversations matching the
// @query being typed, in a popover anchored to the input.
func (w *workspace) sweetAppMentionPicker(c *ui.Context, tk tokens, a *sweetApp, anchor ui.Element, query string, at int) {
	q := strings.ToLower(strings.TrimSpace(query))
	var filtered []sweetConversation
	for _, cv := range w.sweetAppConversations(a.pane) {
		if q == "" || strings.Contains(strings.ToLower(cv.Title), q) {
			filtered = append(filtered, cv)
		}
	}
	ui.PopoverBase(c, anchor, &a.mentionOpen, func(panel ui.Element) {
		// Float above the input box, so the list never covers the editor.
		panel = panel.Width(420).Padding(6).Clip().Radius(14).
			AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0)
		panel = sweetAppSurface(c, panel, tk)
		panel = panel.Border(1, tk.Foreground.Alpha(0.10))
		panel.Children(func() {
			ui.Text(c, locales.SweetAppMention()).FontSize(11.5).TextColor(tk.MutedForeground).
				Padding(6, 8).SingleLine()
			if len(filtered) == 0 {
				ui.Text(c, locales.SweetAppNoConversations()).FontSize(12).
					TextColor(tk.MutedForeground).Padding(8, 10).SingleLine()
				return
			}
			key := "sweet-mention"
			if a.pane != nil {
				key += "-" + a.pane.ID
			}
			scroll := ui.Scroll(c.Key(key)).FillWidth().MaxHeight(220)
			scroll.Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, cv := range filtered {
						cvCopy := cv
						row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 10).Radius(8).
							AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).Label(cv.Title)
						row = hoverWash(c, row, tk)
						row.OnClick(func() {
							// Drop the trailing @query and show the conversation as
							// a chip inside the composer instead of raw "@title"
							// text.
							r := []rune(a.draft)
							if at >= 0 && at <= len(a.draft) {
								n := len([]rune(a.draft[:at]))
								if n >= 0 && n <= len(r) {
									a.draft = string(r[:n])
								}
							}
							found := false
							for _, mn := range a.mentions {
								if mn.Title == cvCopy.Title {
									found = true
									break
								}
							}
							if !found {
								a.mentions = append(a.mentions, sweetMention{Title: cvCopy.Title})
							}
							a.mentionOpen = false
							a.wantFocus = true
							w.invalidate()
						})
						row.Children(func() {
							if src := agentLogoSource(agentSweet, tk); src != nil {
								ui.Image(c, src).Width(16).Height(16).IgnoreInput(true)
							}
							ui.Text(c, cv.Title).FontSize(12.5).TextColor(tk.Foreground).SingleLine().Shrink(1)
							ui.Spacer(c)
						})
					}
				})
			})
		})
	})
}

func sweetThinkingLevelLabel(level string) string {
	switch level {
	case "off":
		return "关闭"
	case "minimal":
		return "最低"
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	case "xhigh":
		return "超高"
	case "max":
		return "最大"
	}
	return level
}

func (a *sweetApp) chooseThinkingLevel(level string) {
	if level == "" || level == a.thinkingLevel || a.rpc == nil {
		return
	}
	rpc := a.rpc
	w := a.ws
	old := a.thinkingLevel
	a.thinkingLevel = level
	if w != nil {
		w.invalidate()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := rpc.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level})
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if !resp.Success {
			msg = resp.Error
		}
		if w == nil || w.win == nil {
			return
		}
		w.onMain(func() {
			if msg != "" {
				if a.thinkingLevel == level {
					a.thinkingLevel = old
				}
				w.flash(locales.SweetAppError() + msg)
			}
			w.invalidate()
		})
	}()
}

// sweetAppModelPicker is the list of models Pi can switch to, in a popover
// anchored to the model button in the composer.
func (w *workspace) sweetAppModelPicker(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color, anchor ui.Element) {
	ui.PopoverBase(c, anchor, &a.modelOpen, func(panel ui.Element) {
		panel = panel.Width(420).Padding(6).Clip().Radius(14)
		panel = sweetAppSurface(c, panel, tk)
		panel = panel.Border(1, tk.Foreground.Alpha(0.10))
		panel.Children(func() {
			if a.modelLoading {
				ui.Text(c, locales.SweetAppModels()).FontSize(12).TextColor(tk.MutedForeground).
					Padding(8, 10).SingleLine()
			} else if a.modelErr != "" {
				ui.Text(c, a.modelErr).FontSize(12).TextColor(systemDanger(tk)).Padding(8, 10).LineHeight(1.5)
			} else {
				key := "sweet-models"
				if a.pane != nil {
					key += "-" + a.pane.ID
				}
				scroll := ui.Scroll(c.Key(key)).FillWidth().MaxHeight(260).TrackScroll(&a.modelScroll)
				scroll.Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, m := range a.models {
							mm := m
							current := mm.ID == a.modelID && (a.modelProvider == "" || mm.Provider == a.modelProvider)
							name := sweetModelDisplayName(mm.Name, mm.ID)
							vendor := sweetModelVendor(mm.Provider, mm.ID, mm.Name)
							row := ui.ButtonBase(c).FillWidth().Height(34).Padding(0, 10).Radius(9).
								AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).Label(name)
							if row.Hovered() && !current {
								row = row.Background(tk.Foreground.Alpha(0.055))
							}
							if current && liquid(c) {
								row = rowSkin(row, c, tk)
							}
							row.OnClick(func() {
								if current {
									a.modelSeq++
									a.modelOpen = false
									w.invalidate()
									return
								}
								a.chooseModel(mm)
							})
							row.Children(func() {
								sweetAppVendorGlyph(c, tk, vendor)
								ui.Text(c, name).FontSize(12.5).TextColor(tk.Foreground).SingleLine().Shrink(1)
								if vendor != "" {
									ui.Text(c, vendor).FontSize(11).TextColor(tk.MutedForeground).SingleLine()
								}
								ui.Spacer(c)
								if current {
									ui.Text(c, "✓").FontSize(12).FontWeight(600).TextColor(accent)
								}
							})
						}
					})
				})
			}
			if len(a.thinkingLevels) > 0 {
				ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.08)).Margin(2, 0, 4, 0)
				vals := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Padding(4, 6)
				vals.Children(func() {
					ui.Text(c, "思考强度").FontSize(11.5).TextColor(tk.MutedForeground).SingleLine().
						Margin(0, 2, 0, 0)
					for _, lv := range a.thinkingLevels {
						level := lv
						label := sweetThinkingLevelLabel(level)
						selected := level == a.thinkingLevel
						btn := ui.ButtonBase(c).Height(26).Padding(0, 9).Radius(7).AlignItems(ui.Center).
							Cursor(ui.CursorPointer).Label(label).OnClick(func() { a.chooseThinkingLevel(level) })
						if selected {
							if liquid(c) {
								btn = rowSkin(btn, c, tk)
							} else {
								btn = btn.Background(accent)
							}
						} else {
							btn = hoverWash(c, btn, tk)
						}
						btn.Children(func() {
							color := tk.MutedForeground
							if selected {
								if liquid(c) {
									color = tk.Foreground
								} else {
									color = tk.Background
								}
							}
							ui.Text(c, label).FontSize(11.5).TextColor(color).SingleLine()
						})
					}
				})
			}
		})
	})
}

// sweetAppContextGauge is the context window as a small ring gauge, with the
// exact tokens and share in its tooltip instead of a line of text.
func (w *workspace) sweetAppContextGauge(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	pct, ok := a.contextPercent()
	if !ok {
		pct = 0
	}
	fill := accent
	if pct >= 70 {
		fill = tk.Waiting
	}
	tip := fmt.Sprintf("%s --", locales.SweetAppContext())
	if a.contextWindow > 0 {
		tip = fmt.Sprintf("%s %d%% · %s / %s %s", locales.SweetAppContext(), pct,
			sweetShortTokens(a.contextTokens), sweetShortTokens(a.contextWindow), locales.SweetAppTokens())
	}
	gauge := ui.ButtonBase(c.Key("sweet-context-gauge")).Height(24).Padding(0, 4).Radius(6).
		AlignItems(ui.Center).Gap(5).Tooltip(tip).Label(tip)
	animPct := gauge.AnimateTo("context-pct", float32(pct), ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
	gauge = hoverWash(c, gauge, tk)
	gauge.Children(func() {
		g := ui.Box(c).Width(15).Height(15)
		g = g.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			radius := min(r.W, r.H)/2 - 2
			var track ui.Path
			track.Circle(cx, cy, radius)
			pt.StrokePath(&track, 2.5, tk.Foreground.Alpha(0.14))
			if !ok || animPct <= 0 {
				return
			}
			var arc ui.Path
			steps := max(int(math.Ceil(float64(animPct)/100*40)), 2)
			span := float64(animPct) / 100 * 2 * math.Pi
			for i := 0; i <= steps; i++ {
				ang := -math.Pi/2 + span*float64(i)/float64(steps)
				x := cx + float32(math.Cos(ang))*radius
				y := cy + float32(math.Sin(ang))*radius
				if i == 0 {
					arc.MoveTo(x, y)
				} else {
					arc.LineTo(x, y)
				}
			}
			pt.StrokePath(&arc, 2.5, fill)
		})
	})
}

const (
	sweetPlanRowHeight float32 = 16
	sweetPlanGap       float32 = 6
)

func sweetPlanSlotTarget(n int) float32 {
	if n <= 0 {
		return 0
	}
	rows := float32(n)*sweetPlanRowHeight + float32(max(n-1, 0))*sweetPlanGap
	// Bottom padding, divider border, and the margin before the next child.
	return rows + 12 + 1 + 4
}

func (w *workspace) sweetAppChecklist(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	target := float32(0)
	if a.checklistOpen && len(a.checklist) > 0 {
		target = sweetPlanSlotTarget(len(a.checklist))
	}
	slot := ui.Column(c.Key("sweet-plan-slot")).FillWidth().Clip()
	h := slot.AnimateTo("height", target, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
	slot = slot.Height(h)
	slot.Children(func() {
		if h <= 0.01 || len(a.checklist) == 0 {
			return
		}
		panel := ui.Column(c).FillWidth().Gap(sweetPlanGap).Padding(0, 0, 12, 0).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.Foreground.Alpha(0.08))
		panel.Children(func() {
			for _, it := range a.checklist {
				ui.Row(c).FillWidth().Height(sweetPlanRowHeight).AlignItems(ui.Center).Gap(8).Children(func() {
					switch it.Status {
					case "completed":
						ui.Box(c).Width(15).Height(15).Radius(8).Center().Children(func() {
							ui.Box(c).Width(7).Height(7).Radius(4).Background(accent)
						})
						ui.Text(c, it.Text).FontSize(12.5).TextColor(tk.MutedForeground).Grow(1).SingleLine()
					case "in_progress":
						loading.Pulse(c, loading.Options{Size: 15, Color: accent}).IgnoreInput(true)
						if spans := sweetShimmerSpans(tk.MutedForeground, accent, it.Text, time.Now(), 12.5, 0); len(spans) > 0 {
							ui.RichText(c, spans...).Grow(1).SingleLine()
						} else {
							ui.Text(c, it.Text).FontSize(12.5).TextColor(tk.MutedForeground).Grow(1).SingleLine()
						}
					default:
						ui.Box(c).Width(15).Height(15).Radius(8).Center().Children(func() {
							ui.Box(c).Width(7).Height(7).Radius(4).Border(1.5, tk.MutedForeground.Alpha(0.65))
						})
						ui.Text(c, it.Text).FontSize(12.5).TextColor(tk.MutedForeground).Grow(1).SingleLine()
					}
				})
			}
		})
	})
}
