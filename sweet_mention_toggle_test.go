package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppMentionButtonToggles(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.setDraft("hello")
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	btn, ok := tester.Find(locales.SweetAppMention())
	if !ok {
		t.Fatal("mention button not found")
	}
	x, y := btn.X+btn.W/2, btn.Y+btn.H/2

	tester.ClickAt(ui.Point{X: x, Y: y})
	tester.Frame()
	if a.draft.Peek() != "hello @" || !a.mentionOpenSig.Peek() {
		t.Fatalf("after first click: draft=%q open=%v", a.draft.Peek(), a.mentionOpenSig.Peek())
	}
	if !tester.HasText(locales.SweetAppNoConversations()) {
		t.Fatalf("mention picker did not open: %q", tester.Texts())
	}

	tester.ClickAt(ui.Point{X: x, Y: y})
	tester.Frame()
	if a.draft.Peek() != "hello" || a.mentionOpenSig.Peek() {
		t.Fatalf("after second click: draft=%q open=%v", a.draft.Peek(), a.mentionOpenSig.Peek())
	}
	if tester.HasText(locales.SweetAppNoConversations()) {
		t.Fatalf("mention picker stayed open: %q", tester.Texts())
	}

	tester.ClickAt(ui.Point{X: x, Y: y})
	tester.Frame()
	if a.draft.Peek() != "hello @" || !a.mentionOpenSig.Peek() {
		t.Fatalf("after third click: draft=%q open=%v", a.draft.Peek(), a.mentionOpenSig.Peek())
	}
}
