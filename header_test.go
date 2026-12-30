package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestCheckoutNameIsTheLastSegment(t *testing.T) {
	t.Setenv("GEXI_HOME", "/tmp/gexi-home")
	cases := []struct {
		dir  string
		want string
	}{
		{"/Users/gepeng/src/gexi", "gexi"},
		{"/tmp/gexi-home/worktrees/Gexi/kez", "kez"},
		// Only the folder gexi itself made is a worktree name; a folder
		// inside one is a place of its own.
		{"/tmp/gexi-home/worktrees/Gexi/kez/internal", "internal"},
		// The repo's folder is not a worktree.
		{"/tmp/gexi-home/worktrees/Gexi", "Gexi"},
		{"/", "/"},
	}
	for _, c := range cases {
		if got := checkoutName(c.dir); got != c.want {
			t.Errorf("checkoutName(%q) = %q; want %q", c.dir, got, c.want)
		}
	}
}

// A pane's header reads the width the frame before laid out, so a resize that
// crosses one of its thresholds would show a part on that frame and drop it on
// the next. headerWidth holds the last width two frames agreed on, so the
// parts stay put while a resize is still settling.
func TestHeaderWidthHoldsWhileAResizeSettles(t *testing.T) {
	p := &pane{}

	// The first frame has nothing to hold: it takes what it measured.
	if got := p.headerWidth(400); got != 400 {
		t.Fatalf("first width = %v; want 400", got)
	}

	// A resize landing on one frame is not the size yet: the header keeps
	// the one it had, so a part does not appear and go.
	if got := p.headerWidth(300); got != 400 {
		t.Fatalf("width after one frame at 300 = %v; want 400", got)
	}
	// The second frame at that width settles it.
	if got := p.headerWidth(300); got != 300 {
		t.Fatalf("width after two frames at 300 = %v; want 300", got)
	}

	// A frame that measured nothing keeps the width it had.
	if got := p.headerWidth(0); got != 300 {
		t.Fatalf("width from an unmeasured frame = %v; want 300", got)
	}
}

// A pane's header is made again as the app changes, but its buttons are not:
// a click is what mygo fires on the element it pressed, and a rebuild in the
// middle of a press took the close button away, so a click on the way out of
// a pane was sometimes lost. The press now survives a change of the app.
func TestCloseButtonKeepsAPressAcrossARebuild(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	asked := make(chan mygo.MessageOptions, 1)
	prev := askNative
	askNative = func(o mygo.MessageOptions) (mygo.MessageResult, error) {
		asked <- o
		return mygo.MessageResult{Button: 0}, nil
	}
	defer func() { askNative = prev }()
	w := &workspace{settings: defaultSettings()}
	w.gitBusy = map[string]bool{}
	w.gitGen = map[string]int{}
	home := t.TempDir()
	pr := &project{ID: "p0", Dir: home, Label: "project"}
	p, err := newDormantPane(w, "", nil, home)
	if err != nil {
		t.Fatal(err)
	}
	s := &session{ID: "s0", Root: &splitNode{pane: p}, Label: "session"}
	pr.Sessions = append(pr.Sessions, s)
	w.Projects = append(w.Projects, pr)
	w.SelectedSession = s.ID
	w.FocusedPane = p.ID

	tester := ui.NewTester(w.view, 1400, 900)
	tester.Frame()
	tester.Frame()

	r, ok := tester.Find(locales.MenuClosePane() + " (⌘W)")
	if !ok {
		t.Fatalf("no close button among %q", tester.Texts())
	}
	tester.PressButton(r.Center(), 0, 1)
	// A poll, a title change or a toast: the app's state changed between the
	// press and the pointer lifting.
	w.invalidate()
	tester.Frame()
	tester.ReleaseButton(r.Center(), 0)
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Fatalf("the press was lost to a rebuild")
	}
	if p.closing {
		t.Fatal("Cancel closed the pane")
	}
}
