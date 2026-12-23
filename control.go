package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/justdoswift/gexi/locales"
)

// The wire format is gexi's: one JSON request line per connection, one
// JSON response line back, then the connection closes.

type controlRequest struct {
	ID     string                     `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

type controlResponse struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Result any    `json:"result,omitempty"`
}

// streamWait is how long a pane.stream call may hold its request open while
// the program has nothing to say. A mirror that is watching a quiet pane
// then costs one request per hold instead of sixty a second, and the first
// byte the program writes still comes back at once.
const streamWait = 25 * time.Second

func (w *workspace) handle(req controlRequest) controlResponse {
	if req.Method == "pane.stream" && boolParam(req.Params, "wait") {
		return w.handleStreamWait(req)
	}
	return w.handleOnce(req)
}

// handleStreamWait holds a pane.stream request until the pane has output or
// the hold runs out, then answers with whatever it has. Parking happens off
// the main thread: the dispatch only reads the log, and the wait itself is
// the mirror's to spend.
func (w *workspace) handleStreamWait(req controlRequest) controlResponse {
	deadline := time.Now().Add(streamWait)
	for {
		wake, cancel := w.paneWake(req)
		resp := w.handleOnce(req)
		if !resp.OK || !streamIdle(resp.Result) || time.Now().After(deadline) {
			if cancel != nil {
				cancel()
			}
			return resp
		}
		if wake == nil {
			// No pane to park on: answer the empty frame rather than hang.
			return resp
		}
		select {
		case <-wake:
			// Output arrived; read it with a fresh offset.
		case <-time.After(time.Until(deadline)):
			if cancel != nil {
				cancel()
			}
			return resp
		}
	}
}

// paneWake registers a wake-up for the pane a pane.stream names.
func (w *workspace) paneWake(req controlRequest) (<-chan struct{}, func()) {
	var (
		wake   <-chan struct{}
		cancel func()
	)
	w.onMain(func() {
		p, err := w.resolvePane(str(req.Params, "pane"))
		if err != nil || p == nil || p.conn == nil {
			return
		}
		wake, cancel = p.conn.waitOutput()
	})
	return wake, cancel
}

// streamIdle reports whether a pane.stream answer carries nothing new: no
// output and no screen to resend.
func streamIdle(result any) bool {
	m, ok := result.(map[string]any)
	if !ok {
		return false
	}
	if reset, _ := m["reset"].(bool); reset {
		return false
	}
	data, _ := m["data"].(string)
	return data == ""
}

// detachedWork is a control request whose answer needs a process of its own:
// git, or a signal to a process group. It is planned on the main thread so
// the model stays single-threaded, run on the calling goroutine so the
// window keeps drawing, then applied on the main thread.
type detachedWork struct {
	// run does the slow part. It runs off the main thread and touches only
	// what plan captured.
	run func()
	// apply lands what run found. It runs on the main thread.
	apply func()
	out   any
	err   error
}

// readOnlyMethod reports whether a control request only reads the model and
// the panes. Their answers are the same frame after frame, so a poll does not
// ask for a rebuild: a mirror watching a quiet pane polls far more often than
// the window changes, and a whole-window rebuild per poll is the window
// drawing itself for an answer nobody sees. Anything that changes the model
// still redraws.
func readOnlyMethod(method string) bool {
	switch method {
	case "ping", "mem.stats", "host.info", "workspace.info",
		"project.list", "session.list", "pane.list", "pane.text",
		"pane.stream", "debug.proc":
		return true
	}
	return false
}

func (w *workspace) handleOnce(req controlRequest) controlResponse {
	var (
		result any
		err    error
		work   *detachedWork
	)
	// Reads answer without the redraw that Window.Update makes; a request
	// that changes something keeps it.
	run := w.onMain
	if readOnlyMethod(req.Method) {
		run = w.onMainQuiet
	}
	run(func() {
		// A request that runs a process of its own is only planned here;
		// everything else is answered in place, as it always was.
		if work = w.planDetached(req); work == nil {
			result, err = w.dispatch(req)
		}
	})
	if work != nil {
		if work.run != nil {
			work.run()
		}
		if work.apply != nil {
			w.onMain(work.apply)
		}
		result, err = work.out, work.err
	}
	resp := controlResponse{ID: req.ID}
	if err != nil {
		resp.Error = err.Error()
		return resp
	}
	resp.OK = true
	resp.Result = result
	return resp
}

// planDetached reports the requests whose answer needs a process of its own,
// and returns nil for every other one so the caller dispatches it in place.
// It runs on the main thread and only reads the model: what the process
// needs is captured here, so the slow half never touches shared state.
func (w *workspace) planDetached(req controlRequest) *detachedWork {
	if req.Method != "pane.worktree" {
		return nil
	}
	action := str(req.Params, "action")
	if action != "leave" && action != "leaveConfirm" {
		return nil
	}
	p, err := w.resolvePane(str(req.Params, "pane"))
	if err != nil || p.remote != nil {
		return nil
	}
	wt := p.Worktree
	if wt == nil || wt.Detected || wt.busy != "" || p.worktreeBusy != "" {
		// Nothing to read or stop. A checkout gexi did not make and one that
		// is busy are refused, as they always were.
		return &detachedWork{out: map[string]any{"left": false}}
	}
	wt.busy = worktreeBusyCheck
	w.invalidate()
	if action == "leave" {
		return w.planRemoteLeave(p, wt)
	}
	return w.planRemoteLeaveConfirm(p, wt)
}

// planRemoteLeave reads what leaving would lose and stops the pane's agent
// off the main thread. Its answer keeps the shape a paired Mac reads: gone,
// or the work that has to be confirmed before it goes.
func (w *workspace) planRemoteLeave(p *pane, wt *paneWorktree) *detachedWork {
	group := p.foregroundGroup()
	agent := p.agent != nil
	work := &detachedWork{}
	var clean, leave, stuck bool
	var ahead int
	work.run = func() {
		clean, _ = worktreeIsClean(wt)
		ahead, _ = commitsAhead(wt)
		leave = clean && ahead == 0
		if leave && agent && !stopAgentGroup(group) {
			leave, stuck = false, true
		}
		switch {
		case stuck:
			work.out = map[string]any{"left": false, "error": locales.WorktreeAgentStuck()}
		case leave:
			work.out = map[string]any{"left": true}
		default:
			work.out = map[string]any{
				"left":   false,
				"dirty":  !clean,
				"ahead":  ahead,
				"branch": wt.Branch,
			}
		}
	}
	work.apply = func() {
		wt.busy = ""
		// The pane or the checkout may have gone while git ran: the answer
		// still says what was found, but the model is left alone.
		if stuck || w.paneByID(p.ID) != p || p.Worktree != wt {
			w.invalidate()
			return
		}
		if agent {
			p.applyAgent(nil)
		}
		if leave {
			// The answer has already said yes; the client cannot answer the
			// host window's prompt if stopping the agent writes more work.
			w.leaveConfirmed(p)
		} else {
			w.invalidate()
		}
	}
	return work
}

// planRemoteLeaveConfirm stops the agent before the checkout goes, as the
// local confirm does, but off the main thread: signalling a process group
// and waiting for it to exit can take seconds.
func (w *workspace) planRemoteLeaveConfirm(p *pane, wt *paneWorktree) *detachedWork {
	group := p.foregroundGroup()
	agent := p.agent != nil
	work := &detachedWork{}
	var stuck bool
	work.run = func() {
		stuck = agent && !stopAgentGroup(group)
		if stuck {
			work.err = fmt.Errorf("%s", locales.WorktreeAgentStuck())
			return
		}
		work.out = map[string]any{"pane": p.ID}
	}
	work.apply = func() {
		wt.busy = ""
		if stuck || w.paneByID(p.ID) != p || p.Worktree != wt {
			w.invalidate()
			return
		}
		if agent {
			p.applyAgent(nil)
		}
		w.leaveConfirmed(p)
		w.invalidate()
	}
	return work
}

func (w *workspace) dispatch(req controlRequest) (any, error) {
	p := req.Params

	switch req.Method {
	case "ping":
		return map[string]any{
			"version": Version,
			"pid":     os.Getpid(),
			"socket":  socketPath(),
		}, nil

	case "mem.stats":
		// What the process holds, for a report of the app's own memory
		// rather than the shared libraries AppKit maps in. HeapAlloc is
		// what is live; HeapSys is what the runtime has taken from the
		// system, which is the number a memory reading sees.
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		coldCount, coldBytes := w.coldHistoryStats()
		return map[string]any{
			"heapAllocMB":  roundMB(m.HeapAlloc),
			"heapInuseMB":  roundMB(m.HeapInuse),
			"heapIdleMB":   roundMB(m.HeapIdle),
			"heapSysMB":    roundMB(m.HeapSys),
			"stackMB":      roundMB(m.StackInuse),
			"sysMB":        roundMB(m.Sys),
			"totalAllocMB": roundMB(m.TotalAlloc),
			"numGC":        m.NumGC,
			"numGoroutine": runtime.NumGoroutine(),
			"panes":        len(w.allPanes()),
			"livePanes":    len(w.livePanes()),
			"mirrors":      w.stageMirrorCount(),
			"sessions":     w.sessionCount(),
			"caches": map[string]any{
				"drawerTabs":         len(w.drawer.tabs),
				"drawerTabBytes":     w.drawerTabBytes(),
				"gitInfoEntries":     len(w.gitInfo),
				"prHostEntries":      len(w.prHosts),
				"coldHistoryEntries": coldCount,
				"coldHistoryBytes":   coldBytes,
			},
		}, nil

	case "host.info":
		return map[string]any{
			"name":      deviceName(),
			"version":   Version,
			"port":      remotePort,
			"addresses": lanAddresses(),
		}, nil

	case "workspace.info":
		return map[string]any{
			"instance":        w.InstanceID,
			"socket":          socketPath(),
			"version":         Version,
			"selectedSession": nullable(w.SelectedSession),
			"focusedPane":     nullable(w.FocusedPane),
			"projects":        w.projectsJSON(),
			"paneStyle":       w.settings.PaneStyle,
		}, nil

	case "project.list":
		return w.projectsJSON(), nil

	case "project.new":
		pr, s, err := w.openProject(str(p, "cwd"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"project": pr.ID, "session": s.ID, "pane": w.FocusedPane}, nil

	case "session.list":
		out := []any{}
		for _, pr := range w.Projects {
			for _, s := range pr.Sessions {
				out = append(out, w.sessionJSON(pr, s))
			}
		}
		return out, nil

	case "session.select":
		s, err := w.resolveSession(str(p, "session"))
		if err != nil {
			return nil, err
		}
		w.selectSession(s.ID)
		return map[string]any{"session": s.ID}, nil

	case "session.new":
		var err error
		var pr *project
		if raw := str(p, "project"); raw != "" {
			found, err := w.resolveProject(raw)
			if err != nil {
				return nil, err
			}
			pr = found
		} else if cur := w.selected(); cur != nil {
			pr = w.projectOf(cur)
		} else {
			pr, _, err = w.openProject(str(p, "cwd"))
			if err != nil {
				return nil, err
			}
		}
		s, err := w.newSession(pr, w.commandParam(p), str(p, "cwd"))
		if err != nil {
			return nil, err
		}
		if s == nil {
			// The project is on another Mac: the session is made there.
			return map[string]any{"remote": true}, nil
		}
		return map[string]any{"session": s.ID, "pane": w.FocusedPane}, nil

	case "pane.list":
		panes := w.visiblePanes()
		// A remote client names every session's panes, not the selected
		// session's alone.
		if boolParam(p, "all") {
			panes = w.allPanes()
		}
		out := []any{}
		for _, pane := range panes {
			if pane.preview != nil {
				continue
			}
			out = append(out, w.paneJSON(pane))
		}
		return out, nil

	case "pane.text":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		scrollback := boolParam(p, "scrollback")
		text := pane.text()
		// A client that only shows the screen asks for the tail: a long
		// session's Text() carries every line of scrollback with it.
		if limit := intParam(p, "limit"); limit > 0 && len(text) > limit {
			text = text[len(text)-limit:]
		}
		cols, rows := 0, 0
		if pane.term != nil {
			cols, rows = pane.term.Size()
		}
		return map[string]any{
			"pane":       pane.ID,
			"title":      pane.title(),
			"cwd":        pane.dir(),
			"text":       text,
			"scrollback": scrollback,
			"cols":       cols,
			"rows":       rows,
		}, nil

	case "pane.stream":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		if pane.term == nil || pane.conn == nil {
			return nil, fmt.Errorf("pane %s has no terminal", pane.ID)
		}
		// A poll is a look at the pane's log, and keeps it going: this one
		// and those that read after its offset.
		pane.conn.watchLog(paneLogIdle)
		offset := int64(intParam(p, "offset"))
		var snap []byte
		reset := offset <= 0 || boolParam(p, "snapshot")
		if reset {
			offset, snap = pane.conn.snapshot(pane.term)
		}
		data, ok := pane.conn.outputSince(offset)
		if !ok {
			// The mirror fell behind the log: start it over from the screen.
			offset, snap = pane.conn.snapshot(pane.term)
			data, _ = pane.conn.outputSince(offset)
			reset = true
		}
		cols, rows := pane.term.Size()
		// The watching Mac measures a cell from the view the host laid out.
		viewW, viewH := pane.viewW, pane.viewH
		out := map[string]any{
			"pane":   pane.ID,
			"title":  pane.title(),
			"cwd":    pane.dir(),
			"offset": offset + int64(len(data)),
			"data":   base64.StdEncoding.EncodeToString(data),
			"cols":   cols,
			"rows":   rows,
			"viewW":  viewW,
			"viewH":  viewH,
		}
		if reset {
			out["reset"] = true
			out["snapshot"] = base64.StdEncoding.EncodeToString(snap)
		}
		return out, nil

	case "preview.open":
		return w.previewOpenFromParams(p)

	case "preview.event":
		return w.previewEventFromParams(p)

	case "preview.origins":
		return w.previewOriginsFromParams(p)

	case "pane.send":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		if pane.term == nil {
			return nil, fmt.Errorf("pane %s has no terminal", pane.ID)
		}
		text := str(p, "text")
		if text == "" {
			return nil, fmt.Errorf("pane.send requires a text parameter")
		}
		pane.send(text)
		return map[string]any{"pane": pane.ID}, nil

	case "pane.split":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		ax, err := parseAxis(str(p, "axis"))
		if err != nil {
			return nil, err
		}
		np, err := w.splitPane(pane, ax, w.commandParam(p), str(p, "cwd"))
		if err != nil {
			return nil, err
		}
		name := "horizontal"
		if ax == axisVertical {
			name = "vertical"
		}
		return map[string]any{"pane": np.ID, "axis": name}, nil

	case "pane.close":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		w.requestClose(pane)
		return map[string]any{"closed": pane.ID}, nil

	case "session.close":
		s, err := w.resolveSession(str(p, "session"))
		if err != nil {
			return nil, err
		}
		// A paired Mac has no window here on this Mac to answer the prompt
		// closeSession would raise for a pane with an agent in it: its ×
		// closes outright, as the pane's own would there.
		if s.Root != nil && panesHaveAgent(s.Root.panes()) {
			w.closeSessionNow(s)
		} else {
			w.closeSession(s)
		}
		return map[string]any{"closed": s.ID}, nil

	case "pane.focus":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		w.focusPane(pane)
		return map[string]any{"pane": pane.ID}, nil

	case "pane.worktree":
		// The header's checkout controls, for a paired Mac: the checkout is
		// this Mac's, so each press runs here and the poll brings the result
		// back. Most of them work in the background; leaving one answers
		// what the checkout would lose, which is what the local prompt asks.
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		if pane.remote != nil {
			return nil, fmt.Errorf("pane.worktree works on this Mac's panes only")
		}
		switch action := str(p, "action"); action {
		case "", "create":
			// A paired Mac cannot see this window's W prompt, so its press
			// creates with the default name and no carried changes, as it
			// did before the prompt existed.
			if pane.Worktree != nil || pane.worktreeBusy != "" {
				return nil, fmt.Errorf("pane already has a worktree or is busy")
			}
			w.startPaneWorktree(pane, "", false)
		case "pr":
			w.createPullRequest(pane)
		case "merge":
			w.requestMerge(pane)
		case "archive":
			// A paired Mac cannot see this window's Archive prompt, so its
			// press archives outright, as it did before the prompt existed.
			w.archiveMergedWorktreeNow(pane, false, nil)
		case "drop":
			w.dropGoneWorktree(pane)
		case "leave", "leaveConfirm":
			// planDetached answers these off the main thread, so the git
			// reads and the agent stop never hold the window still. Getting
			// here means the action is unknown to it, which cannot happen
			// for these two names.
			return nil, fmt.Errorf("unhandled worktree action: %s", action)
		default:
			return nil, fmt.Errorf("unknown worktree action: %s", action)
		}
		return map[string]any{"pane": pane.ID}, nil

	case "sweet.switch":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		np, err := w.sweetSwitchToApp(pane, str(p, "session"), str(p, "sessionFile"), str(p, "cwd"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"pane": np.ID}, nil

	case "event":
		ev := agentEvent{
			Kind:    str(p, "kind"),
			Agent:   str(p, "agent"),
			Pane:    str(p, "pane"),
			Session: str(p, "session"),
			Message: str(p, "message"),
			Prompt:  str(p, "prompt"),
		}
		ev.Detail = p["detail"]
		return w.handleEvent(ev)

	case "debug.proc":
		pane, err := w.resolvePane(str(p, "pane"))
		if err != nil {
			return nil, err
		}
		group := pane.foregroundGroup()
		out := map[string]any{"group": group, "agent": agentJSON(pane.agent)}
		if snap, ok := snapshotOf(group); ok {
			out["leader"] = map[string]any{
				"pid":  snap.pid,
				"pgid": snap.pgid,
				"path": snap.path,
				"args": snap.args,
			}
		}
		return out, nil

	case "app.settings":
		w.openSettings()
		return map[string]any{"opened": true}, nil

	case "app.quit":
		w.quitting = true
		go func() {
			time.Sleep(150 * time.Millisecond)
			mygo.App.Quit()
		}()
		return map[string]any{"quitting": true}, nil

	default:
		return nil, fmt.Errorf("Unknown method: %s", req.Method)
	}
}

func (w *workspace) paneJSON(p *pane) map[string]any {
	sessionID, projectID := "", ""
	if s := w.sessionOf(p); s != nil {
		sessionID = s.ID
		if pr := w.projectOf(s); pr != nil {
			projectID = pr.ID
		}
	}
	return map[string]any{
		"id":             p.ID,
		"title":          p.title(),
		"cwd":            p.dir(),
		"focused":        p.ID == w.FocusedPane,
		"hasFocus":       p.ID == w.FocusedPane,
		"hasSurface":     true,
		"session":        sessionID,
		"project":        projectID,
		"command":        p.command,
		"restoreCommand": p.restoreCommand,
		"agent":          agentJSON(p.agent),
		"activity":       activityJSON(p.activity),
		"subagents":      p.subagentsJSON(),
		"branch":         w.branchJSON(p),
		"worktree":       w.worktreeJSON(p),
		"worktreeBusy":   p.worktreeBusy,
	}
}

// worktreeJSON is the checkout a pane was moved into, as a paired Mac draws
// it: the fields the header's chips decide on, and whether the checkout is
// still on disk, which only this Mac can tell. worktreeBusy, beside it, is
// the checkout being made while there is none to send yet: the W spins for
// it.
func (w *workspace) worktreeJSON(p *pane) any {
	wt := p.Worktree
	if wt == nil {
		return nil
	}
	return map[string]any{
		"path":       wt.Path,
		"branch":     wt.Branch,
		"base":       wt.Base,
		"pr":         wt.PR,
		"url":        wt.URL,
		"state":      wt.State,
		"detected":   wt.Detected,
		"missing":    !worktreeCheckoutExists(wt),
		"busy":       wt.busy,
		"checks":     wt.checks,
		"review":     wt.review,
		"mergeable":  wt.mergeable,
		"mergeState": wt.mergeState,
	}
}

// branchJSON is the branch pill's data: the branch the pane's checkout is
// on, and what its working tree changes. A remote client draws the same
// pill the host does, so it needs the same figures; they come from the
// git cache the header already keeps.
func (w *workspace) branchJSON(p *pane) any {
	info, ok := w.branchPillInfo(p)
	if !ok {
		return nil
	}
	return map[string]any{
		"name":    info.branch,
		"added":   info.added,
		"deleted": info.deleted,
		"changed": info.changed,
	}
}

// layoutJSON is a session's split tree: a branch names its axis and the
// percent its first side takes, and a leaf names its pane, so another Mac
// can draw the same arrangement the host has.
func layoutJSON(n *splitNode) any {
	if n == nil {
		return nil
	}
	if n.isLeaf() {
		return map[string]any{"pane": n.pane.ID}
	}
	axis := "horizontal"
	if n.axis == axisVertical {
		axis = "vertical"
	}
	return map[string]any{
		"axis":   axis,
		"ratio":  n.ratio,
		"first":  layoutJSON(n.first),
		"second": layoutJSON(n.second),
	}
}

func agentJSON(a *agentDetection) any {
	if a == nil {
		return nil
	}
	return map[string]any{"kind": string(a.Kind), "session": nullable(a.SessionID)}
}

func (w *workspace) sessionJSON(pr *project, s *session) map[string]any {
	ids := []string{}
	if s.Root != nil {
		for _, pane := range s.Root.panes() {
			ids = append(ids, pane.ID)
		}
	}
	projectID := ""
	if pr != nil {
		projectID = pr.ID
	}
	out := map[string]any{
		"id":       s.ID,
		"title":    s.title(),
		"project":  projectID,
		"selected": s.ID == w.SelectedSession,
		"panes":    ids,
		"layout":   layoutJSON(s.Root),
	}
	worktrees := []any{}
	if s.Root != nil {
		for _, p := range s.Root.panes() {
			if p.Worktree == nil {
				continue
			}
			worktrees = append(worktrees, map[string]any{
				"pane":   p.ID,
				"path":   p.Worktree.Path,
				"branch": p.Worktree.Branch,
				"base":   p.Worktree.Base,
				"pr":     nullableInt(p.Worktree.PR),
				"url":    nullable(p.Worktree.URL),
				"state":  nullable(p.Worktree.State),
			})
		}
	}
	if len(worktrees) > 0 {
		out["worktrees"] = worktrees
	}
	return out
}

func (w *workspace) projectsJSON() []any {
	out := []any{}
	for _, pr := range w.Projects {
		sessions := []any{}
		for _, s := range pr.Sessions {
			sessions = append(sessions, w.sessionJSON(pr, s))
		}
		out = append(out, map[string]any{
			"id":        pr.ID,
			"dir":       pr.Dir,
			"name":      pr.name(),
			"collapsed": w.collapsed[pr.ID],
			"sessions":  sessions,
		})
	}
	return out
}

// resolveProject accepts a full project id, a unique prefix, or its folder.
func (w *workspace) resolveProject(raw string) (*project, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if s := w.selected(); s != nil {
			if pr := w.projectOf(s); pr != nil {
				return pr, nil
			}
		}
		if len(w.Projects) > 0 {
			return w.Projects[0], nil
		}
		return nil, fmt.Errorf("No project is open")
	}
	lower := strings.ToLower(raw)
	var matches []*project
	for _, pr := range w.Projects {
		if pr.ID == raw || pr.Dir == raw || strings.ToLower(pr.name()) == lower {
			return pr, nil
		}
		if strings.HasPrefix(strings.ToLower(pr.ID), lower) {
			matches = append(matches, pr)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("No such project: %s", raw)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("Ambiguous project id: %s", raw)
	}
}

// commandParam turns "command" into the login-shell invocation gexi uses,
// so PATH, aliases, and shell init apply.
func (w *workspace) commandParam(p map[string]json.RawMessage) []string {
	if raw := str(p, "command"); raw != "" {
		return shellCommand(raw)
	}
	return nil
}

func parseAxis(raw string) (axis, error) {
	switch strings.ToLower(raw) {
	case "", "h", "horizontal", "right":
		return axisHorizontal, nil
	case "v", "vertical", "down":
		return axisVertical, nil
	default:
		return 0, fmt.Errorf("Unknown split axis: %s", raw)
	}
}

func str(p map[string]json.RawMessage, key string) string {
	raw, ok := p[key]
	if !ok {
		return ""
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func boolParam(p map[string]json.RawMessage, key string) bool {
	raw, ok := p[key]
	if !ok {
		return false
	}
	var b bool
	_ = json.Unmarshal(raw, &b)
	return b
}

func intParam(p map[string]json.RawMessage, key string) int {
	raw, ok := p[key]
	if !ok {
		return 0
	}
	var n int
	_ = json.Unmarshal(raw, &n)
	return n
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// startControl serves the socket. It returns a function that removes it.
func startControl(w *workspace) func() {
	dir := supportDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("control: %v", err)
		return func() {}
	}
	path := socketPath()
	// A socket that answers belongs to a live instance. Leave it alone
	// rather than take the control channel away from the app that owns it;
	// a socket nobody answers on is stale and is replaced.
	if conn, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		log.Printf("control: %s belongs to another instance", path)
		return func() {}
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		log.Printf("control: %v", err)
		return func() {}
	}
	_ = os.Chmod(path, 0o600)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveControl(w, conn)
		}
	}()

	return func() {
		_ = ln.Close()
		_ = os.Remove(path)
	}
}

func serveControl(w *workspace, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	if !scanner.Scan() {
		return
	}
	var req controlRequest
	if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
		_ = json.NewEncoder(conn).Encode(controlResponse{ID: "", Error: err.Error()})
		return
	}

	resp := w.handle(req)
	_ = json.NewEncoder(conn).Encode(resp)
}

// roundMB is a byte count in megabytes to one decimal, which is the precision
// a memory report is read at.
func roundMB(n uint64) float64 {
	return float64(n/(1<<10)) / 1024
}

// stageMirrorCount is how many previews the rail is keeping alive.
func (w *workspace) stageMirrorCount() int {
	n := 0
	for _, p := range w.allPanes() {
		if p.stageMirror != nil {
			n++
		}
	}
	return n
}

// sessionCount is how many sessions the window holds, open and idle.
func (w *workspace) sessionCount() int {
	n := len(w.idleSessions) + len(w.archivedSessions)
	for _, pr := range w.allProjects() {
		n += len(pr.Sessions)
	}
	return n
}
