package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func sweetGapTestFixture(t *testing.T, busy bool) (*ui.Tester, *sweetApp) {
	t.Helper()
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	w.settings.TerminalFontSize = 16
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = busy
	a.status = "正在思考"
	if busy {
		a.turnStart = time.Now()
	}
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 20; i++ {
		a.msgs = append(a.msgs, paneMessage{FromUser: true, Agent: agentSweet, Text: fmt.Sprintf("用户问题 %d", i), At: base.Add(time.Duration(i) * time.Minute)})
		a.msgs = append(a.msgs, paneMessage{Agent: agentSweet, Text: "## 小节\n\n" + strings.Repeat("这是助手回答的正文内容，用来测量底部间距。", 3) + fmt.Sprintf("末尾 %d。", i), At: base.Add(time.Duration(i)*time.Minute + 30*time.Second)})
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Frame()
	return tester, a
}

func sweetLowestRect(tester *ui.Tester, substr string) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, s := range tester.Texts() {
		if !strings.Contains(s, substr) {
			continue
		}
		r, ok := tester.Find(s)
		if !ok || r.H <= 0 {
			continue
		}
		if !found || r.Y+r.H > best.Y+best.H {
			best, found = r, true
		}
	}
	return best, found
}

func TestSweetAppReplyTrailingGapIsCompact(t *testing.T) {
	// Streaming reply: the last paragraph's trailing gap and list padding add
	// up to a quiet gap above the composer, not a blank band.
	tester, a := sweetGapTestFixture(t, true)
	tail := "流式末尾段落标记，用来确认最后一段贴近输入框。"
	a.stream = paneMessage{Agent: agentSweet, Text: strings.Repeat("这是流式回答的正文段落。", 8) + "\n\n" + tail}
	for i := 0; i < 120 && !tester.HasText(tail); i++ {
		a.touchTranscript()
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
	}
	last, ok := sweetLowestRect(tester, "流式末尾段落标记")
	if !ok {
		t.Fatalf("streaming tail not rendered: %q", tester.Texts())
	}
	stop, ok := tester.Find("Stop")
	if !ok {
		t.Fatal("stop button not found while streaming")
	}
	// The composer is anchored to the view's bottom; its measured height
	// gives the card's top edge (8 DIP of inner top padding).
	cardTop := float32(760) - a.composerH + 8
	if gap := cardTop - (last.Y + last.H); gap > 80 {
		t.Fatalf("streaming reply leaves %.1f DIP blank above the input card", gap)
	}
	if gap := stop.Y - (last.Y + last.H); gap > 150 {
		t.Fatalf("streaming reply leaves %.1f DIP blank before the composer toolbar", gap)
	}

	// Completed reply: the footer time stays right under the body and the same
	// compact gap holds above the composer.
	tester, a = sweetGapTestFixture(t, false)
	a.msgs[len(a.msgs)-1].Elapsed = 2500 * time.Millisecond
	a.touchTranscript()
	tester.Frame()
	tester.Frame()
	footerLabel := sweetAppElapsedLabel(2500 * time.Millisecond)
	footer, ok := sweetLowestRect(tester, footerLabel)
	if !ok {
		t.Fatalf("completed reply footer duration not rendered: %q", tester.Texts())
	}
	send, ok := tester.Find("Send")
	if !ok {
		t.Fatal("send button not found when idle")
	}
	cardTop = float32(760) - a.composerH + 8
	if gap := cardTop - (footer.Y + footer.H); gap > 80 {
		t.Fatalf("completed reply leaves %.1f DIP blank above the input card", gap)
	}
	if gap := send.Y - (footer.Y + footer.H); gap > 150 {
		t.Fatalf("completed reply leaves %.1f DIP blank before the composer toolbar", gap)
	}
}
