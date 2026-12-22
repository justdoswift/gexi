package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark/ast"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppTranscriptChunksLongAssistant(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{settings: defaultSettings()}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	var b strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "## 第 %d 节\n\n%s\n\n- 条目一 %d\n- 条目二 %d\n\n", i,
			strings.Repeat("这是用于拆块虚拟化的长正文说明。", 4), i, i)
		if i == 5 {
			b.WriteString("```go\nfunc f() {\n    x := 1\n    _ = x\n}\n```\n\n")
		}
	}
	msgAt := time.Now().Add(-time.Hour)
	a.msgs = []paneMessage{
		{FromUser: true, Agent: agentSweet, Text: "请分析", At: msgAt.Add(-time.Minute)},
		{Agent: agentSweet, Text: b.String(), At: msgAt},
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("第 9 节") {
		t.Fatalf("last block not shown at the end: %q", tester.Texts())
	}
	if tester.HasText("第 0 节") {
		t.Fatalf("first block was built while far outside the viewport: %q", tester.Texts())
	}
	footerTime := sweetMessageTime(msgAt)
	if !tester.HasText(footerTime) {
		t.Fatalf("reply footer not shown at the end: %q", tester.Texts())
	}

	for i := 0; i < 40 && !tester.HasText("第 0 节"); i++ {
		tester.Scroll(450, 300, 0, -600)
	}
	tester.Frame()
	if !tester.HasText("第 0 节") {
		t.Fatalf("first block not reachable after scrolling to the top: %q", tester.Texts())
	}
	if tester.HasText(footerTime) {
		t.Fatalf("footer was built while scrolled to the top: %q", tester.Texts())
	}

	m := &a.msgs[1]
	m.Collapsed = true
	tester.Frame()
	tester.Frame()
	if tester.HasText("第 0 节") {
		t.Fatalf("collapsed reply still shows its body: %q", tester.Texts())
	}
	if tester.HasText(footerTime) {
		t.Fatalf("collapsed reply still shows its footer: %q", tester.Texts())
	}
	if !tester.HasText(locales.SweetAppDone()) {
		t.Fatalf("collapsed reply lost its header: %q", tester.Texts())
	}
	m.Collapsed = false
	tester.Frame()
	tester.Frame()
	if !tester.HasText("第 9 节") || !tester.HasText(footerTime) {
		t.Fatalf("expanded reply did not return its body and footer: %q", tester.Texts())
	}
}

func TestSweetReplyChunksListAndCodePlans(t *testing.T) {
	// A long ordered list splits by item groups while keeping one gutter and
	// continuous numbering across all chunks.
	var lb strings.Builder
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&lb, "%d. 第 %d 项：%s\n", i+1, i, strings.Repeat("列表正文内容说明。", 5))
	}
	lm := &paneMessage{Text: lb.String()}
	lchunks := sweetReplyChunks(lm)
	if len(lchunks) < 2 {
		t.Fatalf("long list did not split: %d chunks", len(lchunks))
	}
	ldoc, _ := lm.document()
	lnodes := replyDocChildren(ldoc)
	list, ok := lnodes[lchunks[0].start].(*ast.List)
	if !ok {
		t.Fatalf("first list chunk does not point at a list: %T", lnodes[lchunks[0].start])
	}
	items := replyListItems(list)
	next := 0
	for i, ch := range lchunks {
		if !ch.listSplit || ch.listFrom != next || ch.listTo <= ch.listFrom {
			t.Fatalf("list chunk %d range = [%d,%d], want from %d: %+v", i, ch.listFrom, ch.listTo, next, ch)
		}
		next = ch.listTo
		if (i == 0) != ch.mainRule || ch.progressRule {
			t.Fatalf("list chunk %d rules = main %v progress %v", i, ch.mainRule, ch.progressRule)
		}
	}
	if next != len(items) || len(items) != 24 {
		t.Fatalf("list chunks cover %d of %d items", next, len(items))
	}
	markers := replyListMarkers(list, items)
	for i, got := range markers {
		if want := fmt.Sprintf("%d.", i+1); got != want {
			t.Fatalf("ordered marker %d = %q, want %q", i, got, want)
		}
	}

	// A long fenced block splits by balanced line ranges, sharing the cached
	// full source, language and hash so no chunk reparses or hashes per frame.
	var cb strings.Builder
	cb.WriteString("```go\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&cb, "line_%02d := compute(%d, \"示例值\")\n", i, i)
	}
	cb.WriteString("```\n")
	cm := &paneMessage{Text: cb.String()}
	cchunks := sweetReplyChunks(cm)
	if len(cchunks) < 2 {
		t.Fatalf("long code block did not split: %d chunks", len(cchunks))
	}
	cdoc, csource := cm.document()
	cnodes := replyDocChildren(cdoc)
	if len(cnodes) != 1 {
		t.Fatalf("code doc has %d blocks, want 1", len(cnodes))
	}
	wantValue := replyCodeValue(cnodes[0], csource)
	wantHash := replyCodeHash(wantValue)
	wantLines := strings.Count(wantValue, "\n") + 1
	lineAt := 0
	for i, ch := range cchunks {
		if !ch.codeSplit || ch.codeFrom != lineAt || ch.codeTo <= ch.codeFrom {
			t.Fatalf("code chunk %d range = [%d,%d], want from %d", i, ch.codeFrom, ch.codeTo, lineAt)
		}
		lineAt = ch.codeTo
		if ch.codeValue != wantValue || ch.codeLanguage != "go" || ch.codeHash != wantHash {
			t.Fatalf("code chunk %d missing shared cached source/language/hash: lang=%q hash=%x", i, ch.codeLanguage, ch.codeHash)
		}
		if (i == 0) != ch.mainRule || ch.progressRule {
			t.Fatalf("code chunk %d rules = main %v progress %v", i, ch.mainRule, ch.progressRule)
		}
	}
	if lineAt != wantLines {
		t.Fatalf("code chunks cover %d of %d lines", lineAt, wantLines)
	}
}

func TestSweetReplyChunksProgressAndAnswerRules(t *testing.T) {
	progress := strings.Repeat("这是执行过程中的进度说明段落。", 8) + "\n\n" + strings.Repeat("第二段进度说明。", 8) + "\n\n"
	final := strings.Repeat("这是最终回答的正文内容。", 8) + "\n\n" + strings.Repeat("最后一段回答。", 6) + "\n"
	text := progress + final
	m := &paneMessage{Text: text, AnswerStart: len(progress)}
	chunks := sweetReplyChunks(m)
	if len(chunks) < 2 {
		t.Fatalf("progress and answer did not split: %d chunks", len(chunks))
	}
	mainRules, progressRules := 0, 0
	for i, ch := range chunks {
		if ch.mainRule {
			mainRules++
			if i != 0 {
				t.Fatalf("main rule on chunk %d, want only the first", i)
			}
		}
		if ch.progressRule {
			progressRules++
			if ch.part != 1 || ch.first {
				t.Fatalf("progress rule on part=%d first=%v", ch.part, ch.first)
			}
		}
	}
	if mainRules != 1 || progressRules != 1 {
		t.Fatalf("rules: main=%d progress=%d, want 1 each", mainRules, progressRules)
	}
}
