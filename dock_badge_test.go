package main

import (
	"testing"
)

// captureDockBadge replaces the Dock badge writer for one test and returns
// the last value it was given.
func captureDockBadge(t *testing.T) *[]int {
	t.Helper()
	prev := setDockBadge
	var got []int
	setDockBadge = func(n int) { got = append(got, n) }
	t.Cleanup(func() { setDockBadge = prev })
	return &got
}

func lastBadge(got []int) int {
	if len(got) == 0 {
		return -1
	}
	return got[len(got)-1]
}

func dockBadgeWorkspace(t *testing.T) (*workspace, *pane, *pane) {
	t.Helper()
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
	w.appActive.Store(true)
	return w, done, watching
}

// A finished turn in another session adds one to the Dock badge; selecting
// that session reads it and clears the badge.
func TestDockBadgeCountsUnreadSessionsUntilSelected(t *testing.T) {
	w, done, _ := dockBadgeWorkspace(t)
	got := captureDockBadge(t)
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if lastBadge(*got) != 1 {
		t.Fatalf("badge after finish = %v, want 1", *got)
	}
	// A second finish in the same unread session does not double count.
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if lastBadge(*got) != 1 {
		t.Fatalf("badge after repeat finish = %v, want 1", *got)
	}
	w.selectSession("finished")
	if lastBadge(*got) != 0 {
		t.Fatalf("badge after selecting = %v, want 0", *got)
	}
}

// While the app is in the background, a finish in the selected session also
// counts; returning to the app reads it and clears the badge.
func TestDockBadgeCountsBackgroundFinishAndClearsOnActivate(t *testing.T) {
	w, _, watching := dockBadgeWorkspace(t)
	got := captureDockBadge(t)
	w.appActive.Store(false)
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: watching.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: watching.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if lastBadge(*got) != 1 {
		t.Fatalf("badge after background finish = %v, want 1", *got)
	}
	w.appBecameActive()
	if lastBadge(*got) != 0 {
		t.Fatalf("badge after becoming active = %v, want 0", *got)
	}
	if s := w.selected(); s == nil || s.unread {
		t.Fatalf("selected session after activate = %+v, want read", s)
	}
}

// Closing an unread session takes it off the Dock badge.
func TestDockBadgeDropsClosedUnreadSession(t *testing.T) {
	w, done, _ := dockBadgeWorkspace(t)
	got := captureDockBadge(t)
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: done.ID, Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if lastBadge(*got) != 1 {
		t.Fatalf("badge after finish = %v, want 1", *got)
	}
	w.removePaneFromLayout(done)
	if lastBadge(*got) != 0 {
		t.Fatalf("badge after closing session = %v, want 0", *got)
	}
}
