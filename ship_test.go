package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// createShipWorktree only makes a checkout for a github.com repository root.
func TestCreateShipWorktreeOnlyGitHub(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := initRepoTest(t)
	runGitTest(t, root, "remote", "add", "origin", "https://github.com/example/demo.git")
	wt, err := createShipWorktree(root)
	if err != nil || wt == nil {
		t.Fatalf("create ship worktree: %+v, %v", wt, err)
	}
	if !wt.GitHub {
		t.Fatal("the checkout is not marked as GitHub")
	}
	if wt.Branch == "main" || wt.Branch == "" {
		t.Fatalf("branch = %q, want a fresh Dota name", wt.Branch)
	}
	if !sameDir(wt.Root, root) {
		t.Fatalf("root = %q, want %q", wt.Root, root)
	}
	if !strings.HasPrefix(filepath.Clean(wt.Path), filepath.Clean(worktreesRoot())+string(os.PathSeparator)) {
		t.Fatalf("checkout %q is not under the worktree root", wt.Path)
	}
	if got := currentBranch(wt.Path); got != wt.Branch {
		t.Fatalf("checkout branch %q, want %q", got, wt.Branch)
	}

	other := initRepoTest(t)
	runGitTest(t, other, "remote", "add", "origin", "https://gitlab.com/example/demo.git")
	if wt, err := createShipWorktree(other); err != nil || wt != nil {
		t.Fatalf("a GitLab repository made a worktree: %+v, %v", wt, err)
	}
}

// Opening a new session in a GitHub project enters its own checkout without
// a WD prompt.
func TestNewSweetAppSessionAutoCreatesGitHubWorktree(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := initRepoTest(t)
	runGitTest(t, root, "remote", "add", "origin", "git@github.com:example/demo.git")
	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
		gitInfo:   map[string]gitSummary{},
	}
	pr := &project{ID: "p", Dir: root}
	w.Projects = []*project{pr}
	w.newSweetAppSession(pr)
	if len(pr.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(pr.Sessions))
	}
	waitForTest(t, 5*time.Second, func() bool {
		p := pr.Sessions[0].Root.panes()[0]
		return !p.worktreePending.Load() && p.Worktree != nil
	})
	p := pr.Sessions[0].Root.panes()[0]
	if p.Worktree == nil || !p.Worktree.GitHub {
		t.Fatalf("new session has no GitHub worktree: %+v", p.Worktree)
	}
	if p.dir() != p.Worktree.Path {
		t.Fatalf("pane dir = %q, want worktree %q", p.dir(), p.Worktree.Path)
	}
}

// A new Sweet App session is on screen at once: the git check and checkout
// run behind it, and the pane moves into the checkout when they finish.
func TestNewSweetAppSessionReturnsBeforeWorktreeIsCreated(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := initRepoTest(t)
	runGitTest(t, root, "remote", "add", "origin", "git@github.com:example/demo.git")

	started := make(chan struct{})
	release := make(chan struct{})
	prev := shipWorktreeCreate
	shipWorktreeCreate = func(dir string) (*paneWorktree, error) {
		close(started)
		<-release
		return prev(dir)
	}
	t.Cleanup(func() { shipWorktreeCreate = prev })

	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
		gitInfo:   map[string]gitSummary{},
	}
	pr := &project{ID: "p", Dir: root}
	w.Projects = []*project{pr}
	w.newSweetAppSession(pr)
	if len(pr.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(pr.Sessions))
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background worktree check never started")
	}
	p := pr.Sessions[0].Root.panes()[0]
	if !p.worktreePending.Load() {
		t.Fatal("pane did not hold its program while the checkout was pending")
	}
	if p.Worktree != nil || p.initialDir != root {
		t.Fatalf("pending pane = worktree %+v dir %q, want project dir %q", p.Worktree, p.initialDir, root)
	}
	close(release)
	waitForTest(t, 5*time.Second, func() bool {
		return !p.worktreePending.Load() && p.Worktree != nil
	})
	if p.dir() != p.Worktree.Path || p.initialDir != p.Worktree.Path {
		t.Fatalf("pane did not move into its checkout: dir %q initial %q worktree %q", p.dir(), p.initialDir, p.Worktree.Path)
	}
}

// A new terminal session likewise appears before git runs, holds its shell,
// and starts it in the fresh checkout once the background work finishes.
func TestNewSessionReturnsBeforeWorktreeIsCreated(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := initRepoTest(t)
	runGitTest(t, root, "remote", "add", "origin", "git@github.com:example/demo.git")

	started := make(chan struct{})
	release := make(chan struct{})
	prev := shipWorktreeCreate
	shipWorktreeCreate = func(dir string) (*paneWorktree, error) {
		close(started)
		<-release
		return prev(dir)
	}
	t.Cleanup(func() { shipWorktreeCreate = prev })

	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
		gitInfo:   map[string]gitSummary{},
	}
	pr := &project{ID: "p", Dir: root}
	w.Projects = []*project{pr}
	s, err := w.newSession(pr, []string{"/bin/sh", "-c", "true"}, root)
	if err != nil {
		t.Fatalf("newSession: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background worktree check never started")
	}
	p := s.Root.panes()[0]
	if !p.worktreePending.Load() || p.term != nil || p.Worktree != nil {
		t.Fatalf("pending pane = pending %v term %v worktree %+v", p.worktreePending.Load(), p.term, p.Worktree)
	}
	if p.initialDir != root {
		t.Fatalf("pending pane dir = %q, want project dir %q", p.initialDir, root)
	}
	close(release)
	waitForTest(t, 5*time.Second, func() bool {
		return !p.worktreePending.Load() && p.Worktree != nil
	})
	if p.Worktree == nil || p.initialDir != p.Worktree.Path {
		t.Fatalf("pane did not move into its checkout: dir %q worktree %+v", p.initialDir, p.Worktree)
	}
}

func TestShipPublishable(t *testing.T) {
	cases := []struct {
		name string
		wt   paneWorktree
		want bool
	}{
		{"fresh empty branch", paneWorktree{shipKnown: true}, false},
		{"uncommitted work", paneWorktree{shipDirty: true}, true},
		{"commits ahead", paneWorktree{shipAhead: 2}, true},
		{"open pull request", paneWorktree{PR: 7, State: "open"}, true},
		{"merged with nothing new", paneWorktree{State: worktreeMerged, PR: 7, MergedHead: "abc", shipHead: "abc"}, false},
		{"merged then new commit", paneWorktree{State: worktreeMerged, PR: 7, MergedHead: "abc", shipHead: "def"}, true},
		{"merged then dirty", paneWorktree{State: worktreeMerged, PR: 7, MergedHead: "abc", shipHead: "abc", shipDirty: true}, true},
	}
	for _, tc := range cases {
		got := shipPublishable(&tc.wt)
		if got != tc.want {
			t.Errorf("%s: shipPublishable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// One publish press commits, pushes, opens the pull request and merges it,
// leaving the checkout marked published at that commit.
func TestPublishWorktreeRunEndToEnd(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	root := initRepoWithOriginTest(t)
	origin := runGitTest(t, root, "remote", "get-url", "origin")

	wt, err := createWorktree(root)
	if err != nil || wt == nil {
		t.Fatalf("create worktree: %+v, %v", wt, err)
	}
	wt.GitHub = true
	if err := os.WriteFile(filepath.Join(wt.Path, "feature.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "gh.log")
	script := filepath.Join(t.TempDir(), "gh")
	body := "#!/bin/sh\n" +
		"echo \"$*\" >> \"$FAKE_GH_LOG\"\n" +
		"case \"$1 $2\" in\n" +
		"\"pr list\") echo '[]' ;;\n" +
		"\"pr create\") echo 'https://github.com/example/demo/pull/42' ;;\n" +
		"\"pr merge\") exit 0 ;;\n" +
		"*) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := ghBinaryOverride
	ghBinaryOverride = func() (string, bool) { return script, true }
	t.Cleanup(func() { ghBinaryOverride = prev })
	t.Setenv("FAKE_GH_LOG", logFile)

	if err := publishWorktreeRun(wt); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if wt.State != worktreeMerged || wt.PR != 42 || wt.URL == "" {
		t.Fatalf("publish result = state %q pr %d url %q", wt.State, wt.PR, wt.URL)
	}
	if wt.MergedHead == "" {
		t.Fatal("merged head was not recorded")
	}
	if clean, err := worktreeIsClean(wt); err != nil || !clean {
		t.Fatalf("checkout not clean after publish: %v, %v", clean, err)
	}
	if got := runGitTest(t, origin, "rev-parse", "refs/heads/"+wt.Branch); got != wt.MergedHead {
		t.Fatalf("remote branch at %s, want %s", got, wt.MergedHead)
	}
	logged, _ := os.ReadFile(logFile)
	logText := string(logged)
	if !strings.Contains(logText, "pr create") || !strings.Contains(logText, "pr merge 42 --merge") {
		t.Fatalf("gh calls = %q, want create and merge", logText)
	}
	if shipPublishable(wt) {
		t.Fatal("a just-merged checkout still offers publishing")
	}
}
