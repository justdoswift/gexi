package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// hasElapsedTimer reports the composer's elapsed clock, whatever tenth it
// has reached: the test runs on the real clock, so a slow frame can turn
// 0.0s into 0.1s while the timer itself is there.
func hasElapsedTimer(texts []string) bool {
	for _, s := range texts {
		if !strings.HasSuffix(s, "s") || !strings.Contains(s, ".") {
			continue
		}
		if _, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64); err == nil {
			return true
		}
	}
	return false
}

func TestSweetAppStreamChunksVirtuallyRendersLongReply(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEXI_HOME", dir)
	t.Setenv("HOME", dir)

	var b strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "## 第 %d 节\n\n%s\n\n- 条目一 %d\n- 条目二 %d\n\n", i, strings.Repeat("这是用于流式分块虚拟渲染的长正文说明文字。", 6), i, i)
	}
	text := b.String()
	if chunks := sweetReplyChunks(&paneMessage{Text: text}); len(chunks) < 2 {
		t.Fatalf("long stream reply was not split into chunks: %d", len(chunks))
	}

	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: dir, ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true
	a.status = locales.SweetAppThinking()
	a.turnStart = time.Now()
	a.stream.Text = text
	a.streamReveal = sweetStreamReveal{shown: len(text), src: text, last: time.Now()}
	w.FocusedPane = p.ID

	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("第 39 节") {
		t.Fatalf("last streamed section not shown at the end: %q", tester.Texts())
	}
	if tester.HasText("第 0 节") {
		t.Fatalf("first streamed section was built while far outside the viewport: %q", tester.Texts())
	}
	if tester.HasText("正在思考") {
		t.Fatalf("thinking label should no longer be shown: %q", tester.Texts())
	}
	if !hasElapsedTimer(tester.Texts()) {
		t.Fatalf("elapsed timer missing above the composer: %q", tester.Texts())
	}

	for i := 0; i < 40 && !tester.HasText("第 0 节"); i++ {
		tester.Scroll(ui.Point{X: 450, Y: 300}, 0, -600)
	}
	tester.Frame()
	if !tester.HasText("第 0 节") {
		t.Fatalf("first streamed section not reachable after scrolling to the top: %q", tester.Texts())
	}
}
