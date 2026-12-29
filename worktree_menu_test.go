package main

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func renderPublishChip(t *testing.T, p *pane) *ui.Tester {
	t.Helper()
	w := &workspace{}
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.Background)).Children(func() {
			w.paneWorktreeButton(tk, p)
		})
	}
	tester := ui.NewTester(view, 220, 180)
	tester.Frame()
	return tester
}

// The header's only worktree control is the publish button, and it is
// disabled once the branch has merged into main with nothing new after it.
func TestPublishChipDisabledWhenMerged(t *testing.T) {
	dir := t.TempDir()
	p := &pane{Worktree: &paneWorktree{
		Path: dir, Branch: "kez", Base: "main", GitHub: true,
		State: worktreeMerged, MergedHead: "abc", shipHead: "abc", shipKnown: true,
	}}
	tester := renderPublishChip(t, p)
	r, ok := tester.Find(locales.ShipPublish())
	if !ok {
		t.Fatal("the publish chip is not drawn")
	}
	tester.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tester.Frame()
	if p.Worktree.busy != "" {
		t.Fatalf("a merged publish chip started %q", p.Worktree.busy)
	}
}

func TestPublishChipEnabledWithPendingWork(t *testing.T) {
	dir := t.TempDir()
	p := &pane{Worktree: &paneWorktree{
		Path: dir, Branch: "kez", Base: "main", GitHub: true,
		shipDirty: true, shipKnown: true,
	}}
	tester := renderPublishChip(t, p)
	if _, ok := tester.Find(locales.ShipPublish()); !ok {
		t.Fatal("the publish chip is not drawn")
	}
	if !shipPublishable(p.Worktree) {
		t.Fatal("a dirty checkout is not publishable")
	}
}

func TestPublishChipBusyShowsPublishing(t *testing.T) {
	dir := t.TempDir()
	p := &pane{Worktree: &paneWorktree{
		Path: dir, Branch: "kez", Base: "main", GitHub: true,
		busy: worktreeBusyPublish, shipDirty: true, shipKnown: true,
	}}
	tester := renderPublishChip(t, p)
	if _, ok := tester.Find(locales.ShipPublishing()); !ok {
		t.Fatal("the publishing spinner is not drawn")
	}
	if _, ok := tester.Find(locales.ShipPublish()); ok {
		t.Fatal("the idle publish label sits beside the spinner")
	}
}

func TestPublishChipHiddenWithoutWorktree(t *testing.T) {
	tester := renderPublishChip(t, &pane{})
	if _, ok := tester.Find(locales.ShipPublish()); ok {
		t.Fatal("a pane without a checkout drew a publish chip")
	}
}
