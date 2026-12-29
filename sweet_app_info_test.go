package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppInfoButtonShowsVersionAndAgent(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	fake := filepath.Join(dir, "sweet")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho 'sweet 0.0.88'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_BIN", fake)

	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: dir, ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.rpc = &piClient{}
	w.FocusedPane = p.ID
	view := func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		w.sweetAppView(tk, p)
	}
	tester := ui.NewTester(view, 900, 760)
	tester.Frame()
	tester.Frame()

	if _, ok := tester.Find(locales.SweetAppInfo()); !ok {
		t.Fatal("info button not shown in the composer")
	}
	if a.infoOpenSig.Get() {
		t.Fatal("info popover open before clicking the i button")
	}
	if err := tester.Click(locales.SweetAppInfo()); err != nil {
		t.Fatalf("click info button: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if !a.infoOpenSig.Get() {
		t.Fatal("clicking the i button did not open the info popover")
	}
	for _, want := range []string{"0.0.88", "Sweet-Bolt", locales.SweetAppInfoVersion(), locales.SweetAppInfoAgent()} {
		if _, ok := tester.Find(want); !ok {
			t.Fatalf("info popover missing %q", want)
		}
	}
}
