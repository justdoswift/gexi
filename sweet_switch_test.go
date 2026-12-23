package main

import (
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/gexi/locales"
)

// /switch from the App names the carrier: "app" is where it already is, an
// unknown one lists both, and cli needs a started conversation.
func TestSweetAppSwitchSlashRoutes(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: t.TempDir(), conn: newPTYConn(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet

	a.runSwitchSlash("app")
	if w.pendingToast != locales.SweetAppSwitchAlreadyApp() {
		t.Fatalf("app branch toast = %q", w.pendingToast)
	}

	a.runSwitchSlash("web")
	if !strings.Contains(w.pendingToast, "/switch [app|cli]") {
		t.Fatalf("unknown carrier toast = %q", w.pendingToast)
	}

	a.sessionID, a.sessionFile = "", ""
	a.runSwitchSlash("cli")
	if w.pendingToast != locales.SweetAppSwitchNoSession() {
		t.Fatalf("unstarted cli toast = %q", w.pendingToast)
	}
}

// Switching from the CLI puts a Sweet App pane in its place, bound to the
// same Pi conversation, so the carrier changes and the content does not.
func TestSweetSwitchToAppKeepsConversation(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	dir := t.TempDir()
	cli := &pane{
		ID: "cli", command: []string{"/bin/zsh", "-l"}, restoreCommand: []string{"/bin/zsh", "-l"},
		initialDir: dir, conn: newPTYConn(), ws: w,
	}
	s := &session{ID: "s1", Root: leaf(cli), lastActive: time.Now()}
	w.Projects = []*project{{ID: "pr", Dir: dir, Sessions: []*session{s}}}
	w.SelectedSession = "s1"
	w.FocusedPane = cli.ID

	np, err := w.sweetSwitchToApp(cli, "sess-1", "/tmp/pi-session.jsonl", dir)
	if err != nil {
		t.Fatal(err)
	}
	if np == nil || np.sweet == nil {
		t.Fatal("no Sweet App pane came back")
	}
	if np.sweet.sessionID != "sess-1" || np.sweet.sessionFile != "/tmp/pi-session.jsonl" {
		t.Fatalf("App pane bound to %q / %q", np.sweet.sessionID, np.sweet.sessionFile)
	}
	if np.sweet.pane != np {
		t.Fatal("App pane does not know its own pane")
	}
	panes := s.Root.panes()
	if len(panes) != 1 || panes[0] != np {
		t.Fatalf("layout kept %d panes, want the App pane alone", len(panes))
	}
	if w.FocusedPane != np.ID {
		t.Fatalf("focus = %q, want the App pane", w.FocusedPane)
	}
}
