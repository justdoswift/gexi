package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppPaneHeaderShowsWorktreeControl(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{
		settings: defaultSettings(),
		prHosts:  map[string]bool{dir: true},
	}
	p := newSweetAppPane(w, "", dir)
	p.Worktree = &paneWorktree{Path: dir, Branch: "kez", Base: "main", GitHub: true, shipHead: "abc"}
	p.sweet.started = true
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w.paneView(tk, p, false)
	}, 900, 760)
	for i := 0; i < 3; i++ {
		tester.Frame()
	}
	if _, ok := tester.Find(locales.ShipPublish()); !ok {
		t.Fatalf("Sweet App pane header has no publish control: %q", tester.Texts())
	}
}

func TestSweetAppMovesBetweenWorktreesWithoutTurningIntoTerminal(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	wtDir := t.TempDir()
	w := &workspace{settings: defaultSettings(), collapsed: map[string]bool{}}
	p := newSweetAppPane(w, "sweet-wt", dir)
	a := p.sweet
	a.msgs = []paneMessage{
		{FromUser: true, Agent: agentSweet, Text: "保留在 worktree 里的问题"},
		{Agent: agentSweet, Text: "保留的回答"},
	}
	a.setDraft("迁移后保留的草稿")
	a.checklist = []sweetChecklistItem{{Text: "保留计划", Status: "in_progress"}}
	a.started = true
	pr := &project{ID: "pr", Dir: dir}
	s := &session{ID: "s", Root: leaf(p), lastActive: time.Now()}
	pr.Sessions = []*session{s}
	w.Projects = []*project{pr}
	w.FocusedPane = p.ID

	wt := &paneWorktree{Path: wtDir, Branch: "feat-wd", Base: "main"}
	if !w.restartPaneInDir(p, wtDir, wt, nil, "") {
		t.Fatal("moving Sweet App into a worktree failed")
	}
	np := w.paneByID("sweet-wt")
	if np == nil || np == p {
		t.Fatalf("moved pane missing or not replaced: %p", np)
	}
	if np.sweet == nil {
		t.Fatal("worktree move turned the Sweet App pane into a terminal")
	}
	if np.initialDir != wtDir || np.dir() != wtDir || np.Worktree != wt {
		t.Fatalf("worktree pane state = dir %q, worktree %v", np.dir(), np.Worktree)
	}
	if got := np.sweet.draft.Peek(); got != "迁移后保留的草稿" {
		t.Fatalf("draft lost across worktree move: %q", got)
	}
	if len(np.sweet.msgs) != 2 || np.sweet.msgs[0].Text != "保留在 worktree 里的问题" || np.sweet.msgs[1].Text != "保留的回答" {
		t.Fatalf("transcript lost across worktree move: %+v", np.sweet.msgs)
	}
	if len(np.sweet.checklist) != 1 || np.sweet.checklist[0].Text != "保留计划" {
		t.Fatalf("plan lost across worktree move: %+v", np.sweet.checklist)
	}
	if w.FocusedPane != np.ID {
		t.Fatalf("focused pane = %q, want %q", w.FocusedPane, np.ID)
	}

	if !w.restartPaneInDir(np, dir, nil, nil, "") {
		t.Fatal("leaving the worktree for a Sweet App failed")
	}
	bp := w.paneByID("sweet-wt")
	if bp == nil || bp == np || bp.sweet == nil {
		t.Fatalf("Sweet App pane did not survive leaving the worktree: %+v", bp)
	}
	if bp.initialDir != dir || bp.Worktree != nil {
		t.Fatalf("pane after leaving = dir %q worktree %v", bp.dir(), bp.Worktree)
	}
	if bp.sweet.draft.Peek() != "迁移后保留的草稿" || len(bp.sweet.msgs) != 2 {
		t.Fatalf("state lost leaving worktree: draft=%q msgs=%d", bp.sweet.draft.Peek(), len(bp.sweet.msgs))
	}
}

func TestNewSweetAppSessionOpensProjectDirNotWorktree(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := newWorkspace()
	w.settings = defaultSettings()
	pr := &project{ID: "pr", Dir: dir}
	w.Projects = []*project{pr}
	w.newSweetAppSession(pr)
	if len(pr.Sessions) != 1 {
		t.Fatalf("new Sweet App session count = %d", len(pr.Sessions))
	}
	panes := pr.Sessions[0].Root.panes()
	if len(panes) != 1 || panes[0].sweet == nil {
		t.Fatalf("new Sweet App session panes = %+v", panes)
	}
	p := panes[0]
	waitForTest(t, 5*time.Second, func() bool { return !p.worktreePending.Load() })
	if p.Worktree != nil {
		t.Fatal("creating Sweet App from the menu auto-entered a worktree")
	}
	if p.initialDir != dir || p.dir() != dir {
		t.Fatalf("new Sweet App opened in %q, want project dir %q", p.dir(), dir)
	}
}

func TestSweetAppComposerHeaderKeepsWorktreeControlInPaneHeader(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	w := &workspace{settings: defaultSettings(), prHosts: map[string]bool{dir: true}}
	p := newSweetAppPane(w, "sweet-wd-header", dir)
	a := p.sweet
	a.started = true
	a.model = "Input Header Model"
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	if _, ok := tester.Find("WD"); ok {
		t.Fatalf("WD worktree control was placed inside the input card: %q", tester.Texts())
	}
	model, ok := tester.Find(a.model)
	if !ok {
		t.Fatalf("Sweet App input header has no model button: %q", tester.Texts())
	}
	send, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found")
	}
	if model.Y < 600 || math.Abs(float64(model.Y+model.H/2-(send.Y+send.H/2))) > 10 {
		t.Fatalf("model is not on the composer toolbar row: model.y=%.1f send.y=%.1f", model.Y, send.Y)
	}
	attach, ok := tester.Find(locales.SweetAppAttach())
	if !ok {
		t.Fatalf("attachment button not found: %q", tester.Texts())
	}
	if model.X+model.W > attach.X+1 {
		t.Fatalf("model is not immediately left of the attachment button: model right=%.1f attach.x=%.1f", model.X+model.W, attach.X)
	}
}
