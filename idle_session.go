package main

import (
	"os"
	"time"

	"github.com/justdoswift/gexi/locales"
)

// idleSessionSleepAfter is how long a hidden session may sit quiet before it
// is put to sleep: its terminals and processes are closed, saving the memory
// they held, and the session is resumed when it is shown again.
func (w *workspace) idleSessionSleepAfter() time.Duration {
	return time.Duration(w.settings.idleSessionSleepMinutes()) * time.Minute
}

// idleSessionCheckEvery is how often the workspace checks hidden sessions
// for idle time.
const idleSessionCheckEvery = 15 * time.Second

// startIdleSessionSleeper runs the periodic check that puts hidden, idle
// sessions to sleep so their terminals and agents do not keep memory all day.
func (w *workspace) startIdleSessionSleeper() {
	go func() {
		ticker := time.NewTicker(idleSessionCheckEvery)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			w.onMain(func() { w.sleepIdleSessions(now) })
		}
	}()
}

// sleepIdleSessions puts every hidden session that has been quiet long enough
// to sleep. The selected session and sessions still working are left alone.
func (w *workspace) sleepIdleSessions(now time.Time) {
	if w == nil || w.quitting {
		return
	}
	// Zero turns automatic sleeping off; the manual reclaim still works.
	if w.idleSessionSleepAfter() <= 0 {
		return
	}
	changed := false
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s == nil || s.ID == w.SelectedSession {
				continue
			}
			if w.sleepIdleSession(s, now, false) {
				changed = true
			}
		}
	}
	if changed {
		w.invalidate()
		w.scheduleSave()
		releaseGoHeap()
	}
}

// reclaimIdleMemory puts every hidden session with no running agent turn,
// subagent or foreground command to sleep now, ignoring the idle delay. It is
// the manual reclaim button in the resource usage popover.
func (w *workspace) reclaimIdleMemory() bool {
	if w == nil || w.quitting {
		return false
	}
	now := time.Now()
	changed := false
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s == nil || s.ID == w.SelectedSession {
				continue
			}
			if w.sleepIdleSession(s, now, true) {
				changed = true
			}
		}
	}
	if changed {
		w.invalidate()
		w.scheduleSave()
		releaseGoHeap()
		w.flash(locales.ResourceReclaimed())
	} else {
		w.flash(locales.ResourceReclaimNone())
	}
	return changed
}

// sessionOutputTotal sums the live terminal output of a session, so the
// sleeper notices a hidden pane that is still producing output.
func (w *workspace) sessionOutputTotal(s *session) int64 {
	if s == nil || s.Root == nil {
		return 0
	}
	var total int64
	for _, p := range s.Root.panes() {
		if p == nil || p.dormant || p.remote != nil {
			continue
		}
		if p.sweet != nil {
			if p.sweet.running() {
				total += p.sweet.outBytes
			}
			continue
		}
		if p.conn == nil {
			continue
		}
		total += p.conn.outputTotal()
	}
	return total
}

// sleepIdleSession puts one hidden session to sleep when every pane is
// dormant-safe: no agent turn, subagent, foreground command or worktree
// operation is running, and the session has been unused for the full period.
func (w *workspace) sleepIdleSession(s *session, now time.Time, force bool) bool {
	if s == nil || s.Root == nil || s.remote != nil {
		return false
	}
	panes := s.Root.panes()
	live := 0
	for _, p := range panes {
		if p == nil || p.dormant || p.remote != nil {
			continue
		}
		if p.sweet != nil {
			if p.sweet.running() {
				live++
			}
			continue
		}
		live++
	}
	if live == 0 {
		return false
	}
	if s.lastActive.IsZero() && !force {
		s.lastActive = now
		s.idleOutput = w.sessionOutputTotal(s)
		return false
	}
	if out := w.sessionOutputTotal(s); out != s.idleOutput {
		s.idleOutput = out
		s.lastActive = now
	}
	busy := false
	for _, p := range panes {
		if p == nil || p.dormant || p.remote != nil {
			continue
		}
		if p.busyForSleep() {
			busy = true
			break
		}
	}
	if busy {
		s.lastActive = now
		return false
	}
	if !force {
		// An agent conversation never sleeps on its own: stopping its Pi
		// process ends the turn in flight, and a hidden conversation would
		// come back as a different session. Only the manual reclaim does
		// that, on purpose, with the user watching.
		for _, p := range panes {
			if p == nil || p.dormant || p.remote != nil {
				continue
			}
			if p.sweet != nil && p.sweet.running() {
				return false
			}
		}
	}
	if !force && now.Sub(s.lastActive) < w.idleSessionSleepAfter() {
		return false
	}
	for _, p := range panes {
		if p == nil || p.dormant || p.remote != nil {
			continue
		}
		if p.sweet != nil {
			if p.sweet.running() {
				w.sleepSweetAppPane(p)
			}
			continue
		}
		w.sleepPane(p)
	}
	s.idleOutput = 0
	return true
}

// busyForSleep reports whether a pane has work that must not be interrupted
// by automatic sleeping. An agent at its prompt is idle and may sleep; a
// running turn, subagent, foreground command or worktree operation is not.
func (p *pane) busyForSleep() bool {
	if p == nil {
		return false
	}
	if p.closing || p.worktreeBusy != "" || p.remote != nil {
		return true
	}
	if p.sweet != nil {
		// A Sweet App pane sleeps only between turns; its active turn or
		// startup must also keep sibling terminal panes in the same hidden
		// session awake.
		return p.sweet.busy || p.sweet.starting || p.working() || len(p.sweet.toolStarts) > 0
	}
	if p.working() || p.subagentCount() > 0 {
		return true
	}
	if p.ptmx != nil && p.cmd != nil && p.cmd.Process != nil {
		if fg := p.foregroundGroup(); fg != 0 && fg != p.cmd.Process.Pid {
			// An interactive login shell gives its foreground job a process
			// group of its own, so the pane's own agent at its prompt has a
			// different pgid than the shell. That agent is not a command to
			// protect: working() and subagentCount() above already cleared
			// it. Any other foreground job still keeps the pane awake.
			if p.agent == nil || foregroundAgentKind(fg) != p.agent.Kind {
				return true
			}
		}
	}
	return false
}

// foregroundAgentKind returns the agent kind running in the foreground
// process group pgid, if any. It reads the process table only; it never
// looks up a session on disk.
func foregroundAgentKind(pgid int) agentKind {
	if pgid <= 0 {
		return ""
	}
	if leader, ok := snapshotOf(pgid); ok {
		if kind := kindOf(leader); kind != "" {
			return kind
		}
	}
	var found agentKind
	for _, proc := range snapshotsInGroup(pgid) {
		kind := kindOf(proc)
		if kind == agentSweet {
			return kind
		}
		if kind != "" && found == "" {
			found = kind
		}
	}
	return found
}

// sleepPane frees a live pane's memory while keeping its place in the layout:
// the screen is saved as a snapshot, the resume command is kept for the next
// wake, and the process and terminal are closed. The pane becomes dormant
// and wakes automatically when its session is drawn again.
// sleepSweetAppPane closes a hidden Sweet App pane's idle Pi process while
// keeping its transcript and session pointer for the next frame that shows it.
func (w *workspace) sleepSweetAppPane(p *pane) {
	if p == nil || p.dormant || p.remote != nil || p.sweet == nil {
		return
	}
	// A turn or tool in flight must never be cut by a check that raced it
	// since busyForSleep looked.
	if !p.sweet.running() || p.sweet.busy || p.sweet.starting || len(p.sweet.toolStarts) > 0 {
		return
	}
	p.dormant = true
	p.wakeErr = nil
	p.sweet.sleep()
}

func (w *workspace) sleepPane(p *pane) {
	if p == nil || p.dormant || p.remote != nil {
		return
	}
	if p.sweet != nil {
		w.sleepSweetAppPane(p)
		return
	}
	if w.settings.RestoreScreen {
		w.saveSnapshot(p)
	}
	if p.coldHistoryPath != "" {
		_ = os.Remove(p.coldHistoryPath)
		p.coldHistoryPath = ""
		p.coldHistoryBytes = 0
		p.coldHistoryOutput = 0
	}
	if dir := p.dir(); dir != "" {
		p.initialDir = dir
	}
	// Wake should continue what was running here: an agent's resume command,
	// or the pane's own command for a plain shell.
	if cmd := p.savedCommand(); len(cmd) > 0 {
		p.command = append([]string(nil), cmd...)
	}
	p.dormant = true
	// Invalidate the launch before closing so its Wait goroutine cannot treat
	// the old process exiting as the pane finishing and close the slot.
	p.launchID.Add(1)
	p.close()
	p.term = nil
	p.ptmx = nil
	p.cmd = nil
	p.conn = newPTYConn()
	p.conn.activity = &w.lastActivity
	p.exited = false
	p.wakeErr = nil
	// p.agent stays so the sidebar and pane header keep showing the agent's
	// logo while the pane is asleep; wake resumes the same conversation.
	p.activity = nil
	p.subagents = nil
	p.outSeen = 0
	p.outAt = time.Time{}
	p.titleSeen = ""
	p.titleSeenAt = time.Time{}
	p.beamStart = time.Time{}
}
