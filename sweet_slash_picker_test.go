package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func newSweetSlashTester(t *testing.T) (*workspace, *sweetApp, *ui.Tester) {
	t.Helper()
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.rpc = &piClient{}
	a.slashExtra = []sweetSlashCommand{
		{Name: "skill-alpha", Description: "Alpha skill"},
		{Name: "skill-beta", Description: "Beta skill"},
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Frame()
	return w, a, tester
}

func TestSweetSlashPickerKeyboardSelectsChip(t *testing.T) {
	_, a, tester := newSweetSlashTester(t)
	tester.Type("/co")
	tester.Frame()
	if !a.slashOpenSig.Peek() {
		t.Fatalf("slash picker did not open: draft=%q", a.draft.Peek())
	}
	matches := a.slashMatches("co")
	if len(matches) < 2 || matches[0].Name != "compact" || matches[1].Name != "copy" {
		t.Fatalf("unexpected matches for /co: %+v", matches)
	}
	if a.slashSel != 0 {
		t.Fatalf("default selection = %d, want first item 0", a.slashSel)
	}

	// Up from the first item wraps to the last; Down wraps back to the first.
	tester.Key(0, ui.KeyUp)
	if a.slashSel != len(matches)-1 {
		t.Fatalf("selection after Up = %d, want last %d", a.slashSel, len(matches)-1)
	}
	tester.Key(0, ui.KeyDown)
	if a.slashSel != 0 {
		t.Fatalf("selection after Down wrap = %d, want 0", a.slashSel)
	}
	tester.Key(0, ui.KeyDown)
	if a.slashSel != 1 {
		t.Fatalf("selection after Down = %d, want 1", a.slashSel)
	}
	tester.Frame()

	// Tab picks the highlighted command into a chip and clears the raw query.
	tester.Key(0, ui.KeyTab)
	tester.Frame()
	if a.slashCmd != "copy" || a.draft.Peek() != "" || a.slashOpenSig.Peek() {
		t.Fatalf("after Tab: cmd=%q draft=%q open=%v", a.slashCmd, a.draft, a.slashOpenSig.Peek())
	}
	if !tester.HasText("/copy") {
		t.Fatalf("command chip not shown: %q", tester.Texts())
	}

	// Backspace in an empty draft removes the chip.
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	if a.slashCmd != "" {
		t.Fatalf("Backspace did not remove the command chip: cmd=%q", a.slashCmd)
	}
}

func TestSweetSlashPickerEnterSelectsCommandAndSubmitsArgs(t *testing.T) {
	w, a, tester := newSweetSlashTester(t)
	tester.Type("/m")
	tester.Frame()
	if !a.slashOpenSig.Peek() || a.slashSel != 0 {
		t.Fatalf("picker for /m: open=%v sel=%d", a.slashOpenSig.Peek(), a.slashSel)
	}
	if got := a.slashMatches("m"); len(got) == 0 || got[0].Name != "model" {
		t.Fatalf("/m matches = %+v, want model first", got)
	}

	// Enter picks the highlighted command without sending the draft yet.
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if a.slashCmd != "model" || a.draft.Peek() != "" {
		t.Fatalf("after Enter: cmd=%q draft=%q", a.slashCmd, a.draft)
	}
	if !tester.HasText("/model") {
		t.Fatalf("command chip not shown after Enter: %q", tester.Texts())
	}

	// Typed text is now the command's arguments, and Enter submits the
	// composed "/model nonexistent-model" to the built-in command.
	tester.Type("nonexistent-model")
	tester.Frame()
	if a.draft.Peek() != "nonexistent-model" {
		t.Fatalf("arguments draft = %q", a.draft)
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if a.slashCmd != "" || a.draft.Peek() != "" {
		t.Fatalf("after submit: cmd=%q draft=%q", a.slashCmd, a.draft)
	}
	if !strings.Contains(w.pendingToast, "nonexistent-model") {
		t.Fatalf("built-in /model did not receive the composed arguments: toast=%q", w.pendingToast)
	}
}

func TestSweetSlashPickerClickSelectsChip(t *testing.T) {
	_, a, tester := newSweetSlashTester(t)
	tester.Type("/sk")
	tester.Frame()
	if !a.slashOpenSig.Peek() {
		t.Fatalf("slash picker did not open: draft=%q", a.draft.Peek())
	}
	if err := tester.Click("/skill-beta"); err != nil {
		t.Fatalf("clicking skill row: %v; texts=%q", err, tester.Texts())
	}
	tester.Frame()
	if a.slashCmd != "skill-beta" || a.draft.Peek() != "" || a.slashOpenSig.Peek() {
		t.Fatalf("after click: cmd=%q draft=%q open=%v", a.slashCmd, a.draft, a.slashOpenSig.Peek())
	}
	if !tester.HasText("/skill-beta") {
		t.Fatalf("command chip not shown after click: %q", tester.Texts())
	}
}

func TestSweetSlashPickerKeepsSelectionInView(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	for i := 0; i < 16; i++ {
		a.slashExtra = append(a.slashExtra, sweetSlashCommand{Name: fmt.Sprintf("skill-%02d", i)})
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Frame()
	tester.Type("/skill")
	tester.Frame()
	if !a.slashOpenSig.Peek() || a.slashScroll.MaxY() <= 0 {
		t.Fatalf("long slash palette did not become scrollable: open=%v maxY=%.1f", a.slashOpenSig.Peek(), a.slashScroll.MaxY())
	}
	for i := 0; i < 14; i++ {
		tester.Key(0, ui.KeyDown)
	}
	tester.Frame()
	if a.slashSel != 14 {
		t.Fatalf("selection = %d, want 14", a.slashSel)
	}
	if a.slashScroll.Y() <= 0 {
		t.Fatalf("selected command stayed out of view: scrollY=%.1f", a.slashScroll.Y())
	}
	for i := 0; i < 14; i++ {
		tester.Key(0, ui.KeyUp)
	}
	tester.Frame()
	if a.slashSel != 0 || a.slashScroll.Y() != 0 {
		t.Fatalf("moving back to the first command: sel=%d scrollY=%.1f", a.slashSel, a.slashScroll.Y())
	}
}
