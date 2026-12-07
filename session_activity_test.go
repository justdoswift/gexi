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
