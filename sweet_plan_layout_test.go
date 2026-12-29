package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppPlanAreaReservesSpace(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	p.sweet.started = true
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	before, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatalf("send button not found")
	}
	p.sweet.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}}
	tester.Frame()
	after, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatalf("send button not found after plan")
	}
	if d := after.Y - before.Y; d > 0.5 || d < -0.5 {
		t.Fatalf("composer moved when plan appeared: y %.2f -> %.2f", before.Y, after.Y)
	}
	p.sweet.checklistOpen = true
	tester.Frame()
	opened, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatalf("send button not found after opening plan")
	}
	if d := opened.Y - before.Y; d > 0.5 || d < -0.5 {
		t.Fatalf("composer moved when plan panel opened: y %.2f -> %.2f", before.Y, opened.Y)
	}
}
