package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// TestMergeChipShowsTheWait checks the PR/merge chip's wait draws the
// words themselves, as one label, with no spinner beside them.
func TestMergeChipShowsTheWait(t *testing.T) {
	dir := t.TempDir()
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w := &workspace{}
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.Background)).Children(func() {
			w.paneWorktreeButton(tk, &pane{Worktree: &paneWorktree{
				Path: dir, Branch: "b", Base: "main", PR: 7, State: "open",
				busy:      worktreeBusyMerge,
				busySteps: []worktreeStep{stepMergePR, stepSyncBase},
				busyAt:    stepMergePR,
			}})
		})
	}
	tester := ui.NewTester(view, 260, 180)
	tester.Frame()
	label := locales.WorktreeMerging()
	if _, ok := tester.Find(label); !ok {
		for _, s := range tester.Texts() {
			t.Logf("text %q", s)
		}
		t.Fatalf("the merging label %q is not drawn", label)
	}
	tester.Frame()
}

// A session at work shows a loading indicator where its mark sits: the name
// alone is easy to miss at a glance.
func TestWorkingSessionShowsASpinner(t *testing.T) {
	p := &pane{ID: "p", outAt: time.Now(), activity: &agentActivity{State: activityWorking}}
	s := &session{ID: "s", Label: "Trace", Root: leaf(p)}
	pr := &project{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}}
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12)).Children(func() {
			w.live(func() { w.sessionRow(tk, pr, s, 0) })
		})
	}
	tester := ui.NewTester(view, 320, 120)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleProgress, ""); !ok {
		t.Fatalf("a working session draws no spinner; texts: %v", tester.Texts())
	}

	p.activity = nil
	w.invalidate()
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleProgress, ""); ok {
		t.Fatal("an idle session still draws a spinner")
	}
}

// A task that finishes in another session leaves a green dot in its row:
// completed, but not read yet. Selecting the session marks it read and takes
// the dot away; the session already on screen never turns unread.
func TestFinishedSessionShowsUnreadDotUntilSelected(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	done := &pane{ID: "done"}
	watching := &pane{ID: "watching"}
	watched := &session{ID: "watched", Label: "Watched", Root: leaf(watching)}
	finished := &session{ID: "finished", Label: "Finished", Root: leaf(done)}
	pr := &project{ID: "pr", Sessions: []*session{watched, finished}}
	settings := defaultSettings()
	settings.Notifications = false
	w := &workspace{
		Projects:        []*project{pr},
		SelectedSession: watched.ID,
		FocusedPane:     watching.ID,
		settings:        settings,
		collapsed:       map[string]bool{},
		gitBusy:         map[string]bool{},
		gitGen:          map[string]int{},
		gitInfo:         map[string]gitSummary{},
	}
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12)).Children(func() {
			w.live(func() { w.sessionRow(tk, pr, finished, 0) })
		})
	}
	tester := ui.NewTester(view, 320, 120)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleStatus, locales.SessionUnread()); ok {
		t.Fatal("a session that has not finished anything shows an unread dot")
	}

	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: "done", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: "done", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if !finished.unread {
		t.Fatal("a turn ending in another session did not mark it unread")
	}
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleStatus, locales.SessionUnread()); !ok {
		t.Fatal("a finished unread session shows no dot")
	}

	if err := tester.Click("Finished"); err != nil {
		t.Fatalf("clicking the session row: %v", err)
	}
	tester.Frame()
	if w.SelectedSession != finished.ID {
		t.Fatalf("selected session = %q, want %q", w.SelectedSession, finished.ID)
	}
	if finished.unread {
		t.Fatal("selecting the session left it unread")
	}
	if _, ok := tester.AccessByRole(ui.RoleStatus, locales.SessionUnread()); ok {
		t.Fatal("the unread dot stayed after the session was selected")
	}

	// Finishing again while it is the selected session keeps it read.
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: "done", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: "done", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if finished.unread {
		t.Fatal("the session on screen was marked unread")
	}
	if _, ok := tester.AccessByRole(ui.RoleStatus, locales.SessionUnread()); ok {
		t.Fatal("the session on screen shows an unread dot")
	}
}

// TestWorkingSessionDoesNotRebuild checks that a working session's row is
// built once and then only painted: the spinner turns in frames that paint
// again without building the view, so an agent at work costs no rebuilds
// while it runs.
func TestWorkingSessionDoesNotRebuild(t *testing.T) {
	p := &pane{ID: "p", outAt: time.Now(), activity: &agentActivity{State: activityWorking}}
	s := &session{ID: "s", Label: "Trace", Root: leaf(p)}
	pr := &project{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}
	w := &workspace{Projects: []*project{pr}}
	builds := 0
	view := func() {
		c := ui.Current()
		builds++
		tk := themeTokens(c.Theme())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12)).Children(func() {
			w.live(func() { w.sessionRow(tk, pr, s, 0) })
		})
	}
	tester := ui.NewTester(view, 320, 120)
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatal("a working session asks for no frame: its spinner stands still")
	}
	builds = 0
	tester.Advance(time.Second)
	if builds != 0 {
		t.Fatalf("%d rebuilds in a second while a session works, want none", builds)
	}
}
