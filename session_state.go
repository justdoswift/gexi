package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// A session has three places to be. Active sessions run in the sidebar under
// their project. Idle sessions wait in a fold at the bottom of the sidebar:
// stopped, and started again only from their menu, so a stray click cannot
// resume work. Archived sessions are kept in Settings › Archive, out of the
// everyday list until they are restored or deleted. Both idle and archived
// sessions keep their panes' commands and last screens, so opening one
// resumes the same work.

// putSessionAway records the session's panes, stops them, and files the
// record in the idle fold or the archive.
func (w *workspace) putSessionAway(s *session, archive bool) bool {
	if s == nil || s.Root == nil || s.remote != nil || w.sessionByID(s.ID) != s {
		return false
	}
	pr := w.projectOf(s)
	if pr == nil {
		return false
	}
	// A row that leaves with the keyboard focus hands it to its neighbour,
	// rather than letting it fall to the window.
	if w.sidebarFocus == s.ID {
		w.sidebarFocusReq = w.neighborSession(s.ID)
		w.sidebarFocus = ""
	}
	rec := storedSessionFor(s, pr)
	for _, p := range s.Root.panes() {
		w.saveSnapshot(p)
	}
	// Stop the panes before the record appears, so no row can be clicked
	// while the session it names is still in the layout.
	w.stopSession(s)
	if archive {
		w.archivedSessions = append([]storedSession{rec}, w.archivedSessions...)
	} else {
		w.idleSessions = append([]storedSession{rec}, w.idleSessions...)
	}
	if archive {
		w.flash(locales.SessionArchivedFlash())
	} else {
		w.flash(locales.SessionIdleFlash())
	}
	w.scheduleSave()
	w.invalidate()
	w.invalidateSettings()
	return true
}

// neighborSession names the session beside id in the sidebar: the one after
// it, else the one before. It is where the focus goes when id's row leaves.
func (w *workspace) neighborSession(id string) string {
	var ids []string
	for _, pr := range w.allProjects() {
		for _, s := range pr.Sessions {
			ids = append(ids, s.ID)
		}
	}
	for i, sid := range ids {
		if sid != id {
			continue
		}
		if i+1 < len(ids) {
			return ids[i+1]
		}
		if i > 0 {
			return ids[i-1]
		}
	}
	return ""
}

// storedSessionFor freezes everything opening the session again needs.
func storedSessionFor(s *session, pr *project) storedSession {
	return storedSession{
		Session: savedSession{
			ID:         s.ID,
			Label:      s.Label,
			Root:       s.Root.saved(),
			ZoomedPane: s.zoomedPane,
		},
		ProjectDir:   pr.Dir,
		ProjectLabel: pr.name(),
		Title:        sessionLabel(s),
	}
}

// restoreIdleSession opens a session from the sidebar's fold and takes it
// out of the fold.
func (w *workspace) restoreIdleSession(id string) {
	rec, ok := findStoredSession(w.idleSessions, id)
	if !ok {
		return
	}
	if w.openStoredSession(rec) == nil {
		return
	}
	w.idleSessions = removeStoredSession(w.idleSessions, id)
	w.scheduleSave()
	w.invalidate()
}

// restoreArchivedSession opens a session from Settings and brings the window
// forward, as a worktree's Restore does.
func (w *workspace) restoreArchivedSession(id string) {
	rec, ok := findStoredSession(w.archivedSessions, id)
	if !ok {
		return
	}
	if w.openStoredSession(rec) == nil {
		return
	}
	w.archivedSessions = removeStoredSession(w.archivedSessions, id)
	w.scheduleSave()
	w.dismissSettings()
	w.invalidateSettings()
	if w.win != nil {
		w.win.Show()
		w.win.Focus()
	}
}

// archiveIdleSession moves a waiting session from the sidebar's fold into
// Settings › Archive. Nothing is running, so only the list changes.
func (w *workspace) archiveIdleSession(id string) {
	rec, ok := findStoredSession(w.idleSessions, id)
	if !ok {
		return
	}
	w.idleSessions = removeStoredSession(w.idleSessions, id)
	w.archivedSessions = append([]storedSession{rec}, w.archivedSessions...)
	w.flash(locales.SessionArchivedFlash())
	w.scheduleSave()
	w.invalidate()
	w.invalidateSettings()
}

// openStoredSession starts an idle or archived session's panes again, in the
// project it came from, and selects it. It returns nil when the saved tree
// cannot be opened.
func (w *workspace) openStoredSession(rec storedSession) *session {
	if s := w.sessionByID(rec.Session.ID); s != nil {
		w.selectSession(s.ID)
		return s
	}
	if rec.Session.Root.Type == "" {
		return nil
	}
	dir := rec.ProjectDir
	if dir == "" {
		dir = savedSessionDir(rec.Session.Root)
	}
	if info, err := os.Stat(dir); dir == "" || err != nil || !info.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	pr := w.projectFor(filepath.Clean(dir))
	if pr.Label == "" && rec.ProjectLabel != "" && rec.ProjectLabel != filepath.Base(pr.Dir) {
		pr.Label = rec.ProjectLabel
	}
	rec.Session.Root.dropMissingWorktrees(pr.Dir)
	root, err := rec.Session.Root.restore(w)
	if err != nil {
		w.flash(locales.SessionOpenFailed(err.Error()))
		return nil
	}
	s := &session{ID: rec.Session.ID, Label: rec.Session.Label, Root: root}
	if root.paneByID(rec.Session.ZoomedPane) != nil {
		s.zoomedPane = rec.Session.ZoomedPane
	}
	pr.Sessions = append(pr.Sessions, s)
	delete(w.collapsed, pr.ID)
	w.selectSession(s.ID)
	w.scheduleSave()
	return s
}

// confirmDeleteArchivedSession asks before an archived session is forgotten
// for good.
func (w *workspace) confirmDeleteArchivedSession(id string) {
	if _, ok := findStoredSession(w.archivedSessions, id); !ok {
		return
	}
	rec, ok := findStoredSession(w.archivedSessions, id)
	if !ok {
		return
	}
	w.archivedDeleteID = id
	w.askConfirm(nativeAsk{
		kind:        mygo.MessageWarning,
		title:       locales.ArchiveSessionDeleteTitle(),
		message:     locales.ArchiveSessionDeleteBody(storedSessionTitle(rec)),
		buttons:     []string{locales.Cancel(), locales.ArchiveDelete()},
		def:         0,
		cancel:      0,
		destructive: 1,
	}, func(button int) {
		if button == 1 {
			w.deleteArchivedSession(id)
		}
		w.archivedDeleteID = ""
	})
	w.invalidateSettings()
}

// deleteArchivedSession forgets the saved session and the screens kept for
// its panes.
func (w *workspace) deleteArchivedSession(id string) {
	rec, ok := findStoredSession(w.archivedSessions, id)
	if !ok {
		return
	}
	w.archivedSessions = removeStoredSession(w.archivedSessions, id)
	for _, paneID := range savedPaneIDs(rec.Session.Root) {
		_ = os.Remove(filepath.Join(snapshotsDir(), paneID+".txt"))
	}
	w.archivedDeleteID = ""
	w.flash(locales.ArchiveSessionDeleted(storedSessionTitle(rec)))
	w.scheduleSave()
	w.invalidate()
	w.invalidateSettings()
}

// idleSessionSection is the fold at the bottom of the sidebar. It is there
// only while something is idle, closed by default, and opens to the rows
// that bring their sessions back.
func (w *workspace) idleSessionSection(tk tokens) {
	// The section is made as the app's state changes: the fold comes and
	// goes with the sessions in it, and the count follows them.
	w.live(func() {
		if len(w.idleSessions) == 0 {
			return
		}
		open := w.idleOpen
		toggle := func() {
			w.idleOpen = !w.idleOpen
			w.invalidate()
		}
		// The fold's header is a row of the sidebar like any other: the
		// pointer washes it with the theme's ink and brightens its name, as
		// the session rows above it do.
		row := ui.Row().Style(style.Height(sidebarRowHeight), style.Padding(0, sidebarRowEnd, 0, sidebarRowInset), style.Gap(sidebarRowGap), style.Radius(sidebarRowRadius()), style.Margin(rowMarginY, 2, rowMarginY, 2), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Background(style.Transparent), style.TextColor(tk.MutedForeground),
			style.Hover(style.TextColor(tk.Foreground), style.Background(hoverInk(tk))),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
		)
		row.OnClick(toggle).Children(func() {
			chevron := "chevron-right"
			if open {
				chevron = "chevron-down"
			}
			if src := iconSource(chevron, colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(12), style.Height(12)).OnClick(toggle)
			}
			if src := iconSource("folder", colorHex(tk.MutedForeground)); src != nil {
				imageOf(src).Style(style.Width(13), style.Height(13)).IgnoreInput(true).OnClick(toggle)
			}
			ui.Text(locales.SessionIdle()).Style(style.FontSize(sidebarRowFont), style.FontWeight(600), style.SingleLine(true)).OnClick(toggle)
			ui.Spacer().OnClick(toggle)
			ui.Text(strconv.Itoa(len(w.idleSessions))).Style(style.FontSize(10.5), style.TextColor(tk.MutedForeground)).OnClick(toggle)
		})
		if !open {
			return
		}
		// A row is its height, the gap under it, and the room its margins
		// take: the same margins the session rows keep, so the fold's rows
		// line up with the list above them.
		rowStride := rowHeightPx + 2*rowMarginY + 2
		height := float32(len(w.idleSessions))*rowStride - 2
		fold := ui.Column().Style(style.Height(height), style.Overflow(style.Clip), style.Gap(2))
		fold.Children(func() {
			for _, rec := range w.idleSessions {
				rec := rec
				w.idleSessionRow(tk, rec)
			}
		})
		// The rows open under the list's bottom edge, so the list follows
		// them: opening the fold shows what it opened instead of leaving it
		// past the window.
		fold.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.End})
	})
}

// idleSessionRow is one waiting session: its name, the project it belongs
// to, and the menu that starts it again. A click alone does nothing, so a
// stray click on the fold cannot start work by accident; Restore in the
// menu is the only way back.
func (w *workspace) idleSessionRow(tk tokens, rec storedSession) {
	// The hairline is reserved here too, so a row of the fold is exactly as
	// wide as a session row above it.
	row := ui.Row().Style(style.Height(sidebarRowHeight), style.PaddingStart(sidebarRowInset+sidebarRowStep), style.PaddingEnd(sidebarRowEnd), style.Gap(sidebarRowGap), style.Radius(sidebarRowRadius()), style.Margin(rowMarginY, 2, rowMarginY, 2), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Background(style.Transparent), style.TextColor(tk.MutedForeground),
		style.Hover(style.TextColor(tk.Foreground), style.Background(hoverInk(tk))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
	)
	pick := func() { w.restoreIdleSession(rec.Session.ID) }
	row.Tooltip(storedSessionDetail(rec)).ContextMenu(func(m *ui.Menu) {
		m.Item(locales.SessionRestore()).OnClick(pick)
		m.Separator()
		m.Item(locales.SessionArchive()).OnClick(func() {
			w.archiveIdleSession(rec.Session.ID)
		})
	}).Children(func() {
		if kind := storedSessionAgentKind(rec); kind != "" {
			if src := agentLogoSource(kind, tk); src != nil {
				imageOf(src).Style(style.Width(sidebarRowMark), style.Height(sidebarRowMark))
			}
		} else if src := iconSource("terminal", colorHex(tk.MutedForeground)); src != nil {
			imageOf(src).Style(style.Width(sidebarRowMark), style.Height(sidebarRowMark))
		}
		ui.Text(storedSessionTitle(rec)).Style(style.FontSize(sidebarRowFont), style.FontWeight(500), style.SingleLine(true))
		ui.Spacer()
	})
}

// archiveSessionsPage is Settings › Archive: the sessions put away from the
// sidebar, with the two things that can happen to them.
func (w *workspace) archiveSessionsPage(tk tokens) {
	sectionLabel(tk, locales.SettingsArchiveSessions())
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(w.archivedSessions) == 0 {
		settingsCard(tk, func() {
			ui.Row().Style(style.Padding(10, 16, 10, 16)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SettingsArchiveEmpty()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground))
			})
		})
		return
	}
	settingsCard(tk, func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, rec := range w.archivedSessions {
			if i > 0 {
				cardDivider(tk)
			}
			rec := rec
			r := ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16), style.Align(style.Center))
			if detail := storedSessionDetail(rec); detail != "" {
				r = r.Tooltip(detail)
			}
			r.Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(storedSessionTitle(rec)).Style(style.FontSize(13), style.TextColor(tk.Foreground), style.SingleLine(true))
				ui.Spacer()
				outlineButton(tk, locales.SessionRestore(), func() {
					w.restoreArchivedSession(rec.Session.ID)
				})
				outlineButton(tk, locales.ArchiveDelete(), func() {
					w.confirmDeleteArchivedSession(rec.Session.ID)
				})
			})
			return
		}
		settingsCard(tk, func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, rec := range w.archivedSessions {
				if i > 0 {
					cardDivider(tk)
				}
				rec := rec
				ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
					ui.Column().Style(style.Gap(2)).Children(func() {
						ui.Text(storedSessionTitle(rec)).Style(style.FontSize(13), style.TextColor(tk.Foreground))
						ui.Text(storedSessionDetail(rec)).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
					})
					ui.Spacer()
					outlineButton(tk, locales.SessionRestore(), func() {
						w.restoreArchivedSession(rec.Session.ID)
					})
					outlineButton(tk, locales.ArchiveDelete(), func() {
						w.confirmDeleteArchivedSession(rec.Session.ID)
					})
				})
			}
		})
	})
}

// storedSessionTitle is the name the row showed when the session was idle
// or archived, kept even after its project is gone.
func storedSessionTitle(rec storedSession) string {
	if rec.Title != "" {
		return rec.Title
	}
	if rec.Session.Label != "" {
		return rec.Session.Label
	}
	if dir := savedSessionDir(rec.Session.Root); dir != "" {
		return filepath.Base(dir)
	}
	return locales.Terminal()
}

func storedSessionProject(rec storedSession) string {
	if rec.ProjectLabel != "" {
		return rec.ProjectLabel
	}
	if rec.ProjectDir != "" {
		return filepath.Base(filepath.Clean(rec.ProjectDir))
	}
	return ""
}

func storedSessionDetail(rec storedSession) string {
	count := len(savedPaneIDs(rec.Session.Root))
	detail := locales.SessionPaneCountOne()
	if count != 1 {
		detail = locales.SessionPaneCount(strconv.Itoa(count))
	}
	if project := storedSessionProject(rec); project != "" {
		return project + " · " + detail
	}
	return detail
}

// savedSessionDir is where a saved session starts: its first pane's checkout,
// or the folder the pane was working in.
func savedSessionDir(n savedNode) string {
	if n.Pane != nil {
		if n.Pane.Worktree != nil && n.Pane.Worktree.Root != "" {
			return n.Pane.Worktree.Root
		}
		return n.Pane.WorkingDirectory
	}
	if n.First != nil {
		if dir := savedSessionDir(*n.First); dir != "" {
			return dir
		}
	}
	if n.Second != nil {
		return savedSessionDir(*n.Second)
	}
	return ""
}

// savedPaneIDs names every pane in a saved layout, so the snapshots written
// for them can be dropped when the session is deleted.
func savedPaneIDs(n savedNode) []string {
	if n.Pane != nil {
		return []string{n.Pane.ID}
	}
	var ids []string
	if n.First != nil {
		ids = append(ids, savedPaneIDs(*n.First)...)
	}
	if n.Second != nil {
		ids = append(ids, savedPaneIDs(*n.Second)...)
	}
	return ids
}

// storedSessionAgentKind is the mark an idle or archived session's row
// wears, recovered from its saved panes so it does not fall back to the
// terminal glyph after the session was put away or asleep.
func storedSessionAgentKind(rec storedSession) agentKind {
	return savedNodeAgentKind(rec.Session.Root)
}

func savedNodeAgentKind(n savedNode) agentKind {
	if n.Pane != nil {
		if n.Pane.SweetApp {
			return agentSweet
		}
		kind := agentKind(strings.TrimSpace(n.Pane.AgentKind))
		if kind != "" && agentNamed(string(kind)) == kind {
			return kind
		}
		if raw, ok := rawCommand(n.Pane.Command); ok {
			if agentCommandName(raw) == "sweet-bolt" || isSweetBoltArgs(strings.Fields(raw)) {
				return agentSweetBolt
			}
		}
		for _, arg := range n.Pane.Command {
			if isSweetBoltArgs([]string{arg}) {
				return agentSweetBolt
			}
		}
	}
	if n.First != nil {
		if k := savedNodeAgentKind(*n.First); k != "" {
			return k
		}
	}
	if n.Second != nil {
		return savedNodeAgentKind(*n.Second)
	}
	return ""
}

func findStoredSession(list []storedSession, id string) (storedSession, bool) {
	for _, rec := range list {
		if rec.Session.ID == id {
			return rec, true
		}
	}
	return storedSession{}, false
}

func removeStoredSession(list []storedSession, id string) []storedSession {
	for i, rec := range list {
		if rec.Session.ID == id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}
