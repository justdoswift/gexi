package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The layout is what comes back on launch: projects and their sessions, split
// ratios, and each pane's restore command. The screen comes back as plain
// text, never as raw PTY bytes, which reflow into garbage at a different
// width.

type workspaceState struct {
	Version         int            `json:"version"`
	SelectedSession string         `json:"selectedSession,omitempty"`
	FocusedPane     string         `json:"focusedPane,omitempty"`
	Projects        []savedProject `json:"projects,omitempty"`

	// Version 1 had no projects: its tabs were sessions without a folder of
	// their own, so they are grouped by directory on the way in.
	SelectedTab string     `json:"selectedTabID,omitempty"`
	Tabs        []savedTab `json:"tabs,omitempty"`

	// The files drawer: whether it was open, which tab it showed, and how
	// wide it was.
	DrawerOpen      bool    `json:"drawerOpen,omitempty"`
	DrawerTab       string  `json:"drawerTab,omitempty"`
	DrawerListWidth float32 `json:"drawerListWidth,omitempty"`
	DrawerFileWidth float32 `json:"drawerFileWidth,omitempty"`

	// Merged worktrees the user cleared away with Archive. Their checkouts
	// are gone but their branches are kept, so Settings › Archived can put
	// them back.
	ArchivedWorktrees []archivedWorktree `json:"archivedWorktrees,omitempty"`
	// WorktreeRestores remembers the command of a pane whose checkout was
	// kept when the pane closed, keyed by the checkout path.
	WorktreeRestores map[string][]string `json:"worktreeRestores,omitempty"`

	// IdleSessions are the sessions waiting in the sidebar's bottom fold;
	// ArchivedSessions are the ones kept in Settings › Archive. Both hold
	// the panes' commands, so opening one runs the same work again.
	IdleSessions     []storedSession `json:"idleSessions,omitempty"`
	ArchivedSessions []storedSession `json:"archivedSessions,omitempty"`
}

// storedSession is a session that is not running: idle in the sidebar or
// archived in Settings. Title and ProjectLabel are what the row showed when
// the session was put away, so it stays recognizable after its project has
// been closed.
type storedSession struct {
	Session      savedSession `json:"session"`
	ProjectDir   string       `json:"projectDir,omitempty"`
	ProjectLabel string       `json:"projectLabel,omitempty"`
	Title        string       `json:"title,omitempty"`
}

type savedProject struct {
	ID    string `json:"id"`
	Dir   string `json:"dir"`
	Label string `json:"label,omitempty"`
	// RemoteHost is set by layouts saved while gexi had remote hosts.
	// Restore drops those projects; the field stays so old layouts load.
	RemoteHost string         `json:"remoteHost,omitempty"`
	Collapsed  bool           `json:"collapsed,omitempty"`
	Sessions   []savedSession `json:"sessions"`
}

type savedSession struct {
	ID string `json:"id"`
	// Label is the name the user gave the session, so a rename survives a
	// launch instead of falling back to the branch or terminal title.
	Label string    `json:"label,omitempty"`
	Root  savedNode `json:"root"`
	// ZoomedPane is the pane the session was left filling it, so the stage
	// comes back after a launch the way it was left.
	ZoomedPane string `json:"zoomedPane,omitempty"`
}

type savedTab struct {
	ID    string    `json:"id"`
	Title string    `json:"title,omitempty"`
	Root  savedNode `json:"root"`
}

type savedNode struct {
	Type   string     `json:"type"`
	Pane   *savedPane `json:"pane,omitempty"`
	Axis   string     `json:"axis,omitempty"`
	Ratio  float32    `json:"ratio,omitempty"`
	First  *savedNode `json:"first,omitempty"`
	Second *savedNode `json:"second,omitempty"`
}

type savedPane struct {
	ID               string        `json:"id"`
	Command          []string      `json:"command"`
	WorkingDirectory string        `json:"workingDirectory"`
	Worktree         *paneWorktree `json:"worktree,omitempty"`
	// Label is the name the user set or gexi made from the first message,
	// so the pane comes back with it.
	Label string `json:"label,omitempty"`
	// Agent says an agent was running in the pane when the layout was saved.
	Agent bool `json:"agent,omitempty"`
	// AgentKind records which agent's mark the pane wore, so a dormant pane
	// restored from the layout keeps its sidebar icon before its program starts.
	AgentKind string `json:"agentKind,omitempty"`
	// SweetApp marks a native Sweet App pane, which comes back as the same
	// app view rather than as a terminal running a command.
	SweetApp bool `json:"sweetApp,omitempty"`
}

func statePath() string {
	return filepath.Join(supportDir(), "workspace.json")
}

func snapshotsDir() string {
	return filepath.Join(supportDir(), "snapshots")
}

func (p *pane) saved() savedPane {
	command := p.savedCommand()
	if p.sweet != nil {
		// A Sweet App pane is restored by its flag, not by a terminal command;
		// keeping one would let a stale layout wake it as a shell.
		command = nil
	}
	return savedPane{
		ID:               p.ID,
		Command:          command,
		WorkingDirectory: p.dir(),
		Worktree:         p.Worktree,
		Label:            p.Label,
		Agent:            p.agent != nil,
		AgentKind:        string(savedAgentKind(p)),
		SweetApp:         p.sweet != nil,
	}
}

// saved turns the split tree into the form written to disk.
func (n *splitNode) saved() savedNode {
	if n == nil {
		return savedNode{Type: "none"}
	}
	if n.isLeaf() {
		pane := n.pane.saved()
		return savedNode{
			Type: "leaf",
			Pane: &pane,
		}
	}
	first, second := n.first.saved(), n.second.saved()
	if first.Type == "none" {
		return second
	}
	if second.Type == "none" {
		return first
	}
	ax := "horizontal"
	if n.axis == axisVertical {
		ax = "vertical"
	}
	return savedNode{
		Type:   "split",
		Axis:   ax,
		Ratio:  n.ratio,
		First:  &first,
		Second: &second,
	}
}

func ptr(n savedNode) *savedNode { return &n }

// dropMissingWorktrees moves panes whose checkout is gone back to the
// project folder, and forgets the worktree, instead of restoring into a
// missing path. A split pane inside a worktree has no worktree of its own,
// so its folder is checked too.
func (n *savedNode) dropMissingWorktrees(fallback string) {
	if n == nil {
		return
	}
	if n.Pane != nil {
		p := n.Pane
		missing := func(dir string) bool {
			info, err := os.Stat(dir)
			return err != nil || !info.IsDir()
		}
		if p.Worktree != nil && missing(p.Worktree.Path) {
			if filepath.Clean(p.WorkingDirectory) == filepath.Clean(p.Worktree.Path) {
				p.WorkingDirectory = fallback
			}
			p.Worktree = nil
		}
		root := filepath.Clean(worktreesRoot()) + string(os.PathSeparator)
		if p.Worktree == nil && strings.HasPrefix(filepath.Clean(p.WorkingDirectory), root) && missing(p.WorkingDirectory) {
			p.WorkingDirectory = fallback
		}
	}
	n.First.dropMissingWorktrees(fallback)
	n.Second.dropMissingWorktrees(fallback)
}

// savedAgentKind is the agent mark a pane carries, so a saved layout can
// restore the icon before the pane's program starts again.
func savedAgentKind(p *pane) agentKind {
	if p == nil {
		return ""
	}
	if p.agent != nil && p.agent.Kind != "" {
		return p.agent.Kind
	}
	if p.sweet != nil {
		return agentSweet
	}
	if k := p.sweetRuntimeKind(); k != "" {
		return k
	}
	for _, command := range [][]string{p.command, p.restoreCommand, p.baseRestore, p.lastAgentRestore} {
		if len(command) == 0 {
			continue
		}
		if raw, ok := rawCommand(command); ok {
			if agentCommandName(raw) == "sweet-bolt" || isSweetBoltArgs(strings.Fields(raw)) {
				return agentSweetBolt
			}
		}
		for _, arg := range command {
			if isSweetBoltArgs([]string{arg}) {
				return agentSweetBolt
			}
		}
	}
	return ""
}

// restorePaneAgent puts the saved agent mark back on a restored pane. The
// program has not started yet when the pane is dormant, so command detection
// alone leaves the sidebar without an icon until the first scan.
func restorePaneAgent(p *pane, sp *savedPane) {
	if p == nil || sp == nil || p.sweet != nil {
		return
	}
	kind := agentKind(strings.TrimSpace(sp.AgentKind))
	if kind != "" && agentNamed(string(kind)) != kind {
		kind = ""
	}
	if kind == "" && p.agent != nil {
		kind = p.agent.Kind
	}
	if kind == "" && sp.Agent {
		kind = savedAgentKind(p)
	}
	if kind == "" {
		return
	}
	if p.agent == nil {
		p.agent = &agentDetection{Kind: kind}
	} else if p.agent.Kind == "" {
		p.agent.Kind = kind
	}
	p.sawAgent = true
	if len(p.lastAgentRestore) == 0 && resumesAgent(p.restoreCommand) {
		p.lastAgentRestore = append([]string(nil), p.restoreCommand...)
	}
}

func (w *workspace) savedState() workspaceState {
	// A session on another Mac is not this window's to restore: its host
	// brings it back next time the two are paired, and the pairing is
	// what the sidebar draws it from.
	selected, focused := w.SelectedSession, w.FocusedPane
	if s := w.sessionByID(selected); s != nil && s.remote != nil {
		selected, focused = "", ""
		if first := w.firstSession(); first != nil {
			selected = first.ID
			if first.Root != nil {
				if ps := first.Root.panes(); len(ps) > 0 {
					focused = ps[0].ID
				}
			}
		}
	}
	state := workspaceState{
		Version:           2,
		SelectedSession:   selected,
		FocusedPane:       focused,
		DrawerOpen:        w.drawer.open,
		DrawerTab:         "changes",
		DrawerListWidth:   w.drawer.listWidth,
		DrawerFileWidth:   w.drawer.fileWidth,
		ArchivedWorktrees: w.archived,
		WorktreeRestores:  w.worktreeRestores,
		IdleSessions:      w.idleSessions,
		ArchivedSessions:  w.archivedSessions,
	}
	if w.drawer.tab == drawerTabFiles {
		state.DrawerTab = "files"
	}
	for _, pr := range w.Projects {
		saved := savedProject{
			ID:        pr.ID,
			Dir:       pr.Dir,
			Label:     pr.Label,
			Collapsed: w.collapsed[pr.ID],
		}
		for _, s := range pr.Sessions {
			if s.Root == nil {
				continue
			}
			root := s.Root.saved()
			if root.Type == "none" {
				continue
			}
			saved.Sessions = append(saved.Sessions, savedSession{
				ID:         s.ID,
				Label:      s.Label,
				Root:       root,
				ZoomedPane: s.zoomedPane,
			})
		}
		// A project a session was moved out of keeps its place even when
		// that was its last one: the folder is still open here, and the
		// next launch should not lose it.
		state.Projects = append(state.Projects, saved)
	}
	return state
}

// saveNow writes snapshots and the layout. Main thread.
func (w *workspace) saveNow() {
	if err := os.MkdirAll(snapshotsDir(), 0o755); err != nil {
		return
	}
	if w.settings.RestoreScreen {
		writeSnapshots(snapshotsDir(), w.livePanes())
	}

	data, err := json.MarshalIndent(w.savedState(), "", "  ")
	if err != nil {
		return
	}
	tmp := statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, statePath())
}

// saveSnapshot writes one pane's last screen, so a session that is idle,
// archived, or closed brings its terminal back when it is opened again.
func (w *workspace) saveSnapshot(p *pane) {
	if p == nil || !w.settings.RestoreScreen {
		return
	}
	writeSnapshot(snapshotsDir(), p)
}

// writeSnapshots writes each pane's last screen off the UI thread, one pass
// at a time. Reading a pane's text has the terminal format its whole
// scrollback — tens of milliseconds on a busy agent pane — and doing that
// after every layout change stalled the frame that followed it.
func writeSnapshots(dir string, panes []*pane) {
	if len(panes) == 0 {
		return
	}
	go func() {
		snapshotWrites.Lock()
		defer snapshotWrites.Unlock()
		for _, p := range panes {
			writeSnapshot(dir, p)
		}
	}()
}

// snapshotWrites keeps one pass of snapshots from writing over another's file.
var snapshotWrites sync.Mutex

// writeSnapshot writes p's last screen into dir.
func writeSnapshot(dir string, p *pane) {
	if p == nil || p.term == nil {
		return
	}
	text := normalizeSnapshot(p.text())
	if text == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, p.ID+".txt"), []byte(text), 0o644)
}

// scheduleSave debounces writes after model changes.
func (w *workspace) scheduleSave() {
	if w.win == nil {
		return
	}
	if w.saveTimer != nil {
		w.saveTimer.Stop()
	}
	w.saveTimer = time.AfterFunc(500*time.Millisecond, func() {
		w.onMain(func() { w.saveNow() })
	})
}

func loadState() (workspaceState, bool) {
	var state workspaceState
	data, err := os.ReadFile(statePath())
	if err != nil {
		return state, false
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, false
	}
	return state, len(state.Projects) > 0 || len(state.Tabs) > 0 ||
		len(state.ArchivedWorktrees) > 0 || len(state.WorktreeRestores) > 0 ||
		len(state.IdleSessions) > 0 || len(state.ArchivedSessions) > 0
}

func (n *savedNode) restore(w *workspace) (*splitNode, error) {
	return n.restoreAs(w, false)
}

// restoreAs lays a saved layout out. With dormant set the panes come back as
// layout only, and start their programs when they are first drawn.
func (n *savedNode) restoreAs(w *workspace, dormant bool) (*splitNode, error) {
	switch n.Type {
	case "leaf":
		if n.Pane == nil {
			return nil, fmt.Errorf("saved leaf without a pane")
		}
		var p *pane
		var err error
		// A Sweet App pane has no terminal to lay out dormant: its app state
		// starts its Pi process on the first frame it is drawn.
		if n.Pane.SweetApp {
			p = newSweetAppPane(w, n.Pane.ID, n.Pane.WorkingDirectory)
		} else if dormant {
			p, err = newDormantPane(w, n.Pane.ID, n.Pane.Command, n.Pane.WorkingDirectory)
		} else {
			snapshot := ""
			if w.settings.RestoreScreen {
				snapshot = loadSnapshot(n.Pane.ID)
			}
			p, err = newPane(w, n.Pane.ID, n.Pane.Command, n.Pane.WorkingDirectory, snapshot)
		}
		if err != nil {
			return nil, err
		}
		p.restored = true
		p.Worktree = n.Pane.Worktree
		p.Label = n.Pane.Label
		p.nameAsked = p.Label != ""
		restorePaneAgent(p, n.Pane)
		return leaf(p), nil
	case "split":
		if n.First == nil || n.Second == nil {
			return nil, fmt.Errorf("saved split without both sides")
		}
		first, err := n.First.restoreAs(w, dormant)
		if err != nil {
			return nil, err
		}
		second, err := n.Second.restoreAs(w, dormant)
		if err != nil {
			return nil, err
		}
		ax := axisHorizontal
		if n.Axis == "vertical" {
			ax = axisVertical
		}
		ratio := n.Ratio
		if ratio <= 0 || ratio >= 100 {
			ratio = 50
		}
		return &splitNode{axis: ax, ratio: ratio, first: first, second: second}, nil
	default:
		return nil, fmt.Errorf("unknown saved node %q", n.Type)
	}
}

// restoreOrCreate rebuilds the saved workspace, or starts one project with a
// session in it.
func (w *workspace) restoreOrCreate() {
	state, ok := loadState()
	if !ok {
		_, _, _ = w.openProject("")
		return
	}

	w.archived = state.ArchivedWorktrees
	w.worktreeRestores = state.WorktreeRestores
	w.idleSessions = state.IdleSessions
	w.archivedSessions = state.ArchivedSessions
	if w.worktreeRestores == nil {
		w.worktreeRestores = map[string][]string{}
	}

	// Only the session the window comes back to starts its programs. Every
	// other one comes back as its layout, and takes a shell when it is first
	// shown: a window with fourteen sessions used to start fourteen shells
	// and the agents behind them, for the one the user is looking at.
	live := state.SelectedSession
	if live == "" {
		live = state.SelectedTab
	}
	for _, sp := range state.Projects {
		// Remote projects are gone; their panes were ssh sessions.
		if sp.RemoteHost != "" {
			continue
		}
		pr := &project{ID: sp.ID, Dir: sp.Dir, Label: sp.Label}
		for _, ss := range sp.Sessions {
			ss.Root.dropMissingWorktrees(sp.Dir)
			root, err := ss.Root.restoreAs(w, ss.ID != live)
			if err != nil {
				continue
			}
			s := &session{ID: ss.ID, Label: ss.Label, Root: root}
			// A zoom that names a pane the layout no longer has would leave
			// the session blank, so it is dropped.
			if root.paneByID(ss.ZoomedPane) != nil {
				s.zoomedPane = ss.ZoomedPane
			}
			pr.Sessions = append(pr.Sessions, s)
		}
		if len(pr.Sessions) == 0 {
			// A project whose sessions could not come back has nothing to
			// show. One saved without any is a project the user emptied by
			// moving its sessions elsewhere: its folder is still open here,
			// so its row comes back with no sessions under it.
			if len(sp.Sessions) > 0 {
				continue
			}
			if info, err := os.Stat(sp.Dir); err != nil || !info.IsDir() {
				continue
			}
		}
		if sp.Collapsed {
			w.collapsed[pr.ID] = true
		}
		w.Projects = append(w.Projects, pr)
	}

	// Version 1: tabs group into projects by the folder they ran in.
	if len(w.Projects) == 0 {
		for _, st := range state.Tabs {
			root, err := st.Root.restore(w)
			if err != nil {
				continue
			}
			ps := root.panes()
			if len(ps) == 0 {
				continue
			}
			pr := w.projectFor(ps[0].dir())
			pr.Sessions = append(pr.Sessions, &session{ID: st.ID, Root: root})
		}
	}

	if len(w.Projects) == 0 &&
		len(w.idleSessions) == 0 && len(w.archivedSessions) == 0 {
		_, _, _ = w.openProject("")
		return
	}

	w.SelectedSession = state.SelectedSession
	if w.SelectedSession == "" {
		w.SelectedSession = state.SelectedTab
	}
	if w.sessionByID(w.SelectedSession) == nil {
		if first := w.firstSession(); first != nil {
			w.SelectedSession = first.ID
		}
	}
	w.FocusedPane = state.FocusedPane
	if w.paneByID(w.FocusedPane) == nil {
		if s := w.selected(); s != nil && s.Root != nil {
			if p := w.zoomedIn(s); p != nil {
				w.FocusedPane = p.ID
			} else if ps := s.Root.panes(); len(ps) > 0 {
				w.FocusedPane = ps[0].ID
			}
		}
	}
	w.focusReq = w.FocusedPane
	// A session restored zoomed needs its rail's previews started before the
	// first frame draws them.
	w.syncStageMirrors()
	// The drawer comes back as it was left, without sliding in.
	w.drawer.listWidth = state.DrawerListWidth
	w.drawer.fileWidth = state.DrawerFileWidth
	if state.DrawerTab == "files" {
		w.drawer.tab = drawerTabFiles
	}
	if state.DrawerOpen {
		w.drawer.open = true
		w.drawer.shown = true
		w.resetDrawer()
		w.refreshGit()
		if w.drawer.tab == drawerTabChanges && w.drawer.scope == drawerScopeBranch {
			w.refreshBranch()
		}
	}

	if s := w.selected(); s != nil && s.Root != nil {
		for _, p := range s.Root.panes() {
			if p.Worktree != nil {
				w.refreshWorktree(p)
			}
		}
	}
}

func loadSnapshot(id string) string {
	data, err := os.ReadFile(filepath.Join(snapshotsDir(), id+".txt"))
	if err != nil {
		return ""
	}
	return string(data)
}

// normalizeSnapshot trims trailing blanks and keeps the last 200 lines.
func normalizeSnapshot(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	return strings.Join(lines, "\n")
}
