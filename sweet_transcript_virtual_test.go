package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppTranscriptVirtualizesLongHistory(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	for i := 0; i < 60; i++ {
		a.msgs = append(a.msgs, paneMessage{FromUser: true, Agent: agentSweet, Text: fmt.Sprintf("问题 %d", i), At: time.Now().Add(-time.Duration(i) * time.Minute)})
		a.msgs = append(a.msgs, paneMessage{Agent: agentSweet, Text: fmt.Sprintf("回答 %d：%s", i, strings.Repeat("内容。", 20)), At: time.Now().Add(-time.Duration(i) * time.Minute)})
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	if !tester.HasText("回答 59") {
		t.Fatal("last message not shown")
	}
	if tester.HasText("问题 0") {
		t.Fatal("oldest message was built despite being far outside the viewport")
	}
	// Scroll up far enough to leave the end, then check that the button
	// returns to the latest message.
	tester.MoveTo(ui.Point{X: 450, Y: 300})
	for range 6 {
		tester.Wheel(ui.Point{X: 450, Y: 300}, 0, -200, false, 0)
		tester.Advance(time.Second)
	}
	tester.Frame()
	if a.list.AtEnd() {
		t.Fatal("list stayed at the end after scrolling up")
	}
	if err := tester.Click(locales.SweetAppScrollToBottom()); err != nil {
		t.Fatalf("scroll-to-bottom button missing: %v", err)
	}
	tester.Frame()
	if !tester.HasText("回答 59") {
		t.Fatal("scroll-to-bottom did not show the latest message")
	}
}
