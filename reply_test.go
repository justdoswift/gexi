package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestAgentConversationKeepsBothSides(t *testing.T) {
	p := &pane{ID: "p1"}
	s := &session{ID: "s1", Root: leaf(p)}
	w := &workspace{Projects: []*project{{Sessions: []*session{s}}}}
	if _, err := w.handleEvent(agentEvent{
		Kind: "turn.start", Pane: "p1", Agent: "sweet-bolt", Prompt: "把登录跳转修一下",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{
		Kind: "turn.end", Pane: "p1", Agent: "sweet-bolt", Message: "## 结论\n\n修好了。",
	}); err != nil {
		t.Fatal(err)
	}
	if len(p.conversation) != 2 {
		t.Fatalf("conversation = %+v, want the prompt and the answer", p.conversation)
	}
	if first := p.conversation[0]; !first.FromUser || first.Text != "把登录跳转修一下" || first.Agent != agentSweetBolt {
		t.Fatalf("first message = %+v, want the user's prompt", first)
	}
	if last := p.conversation[1]; last.FromUser || last.Text != "## 结论\n\n修好了。" {
		t.Fatalf("second message = %+v, want Sweet's answer", last)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.end", Pane: "p1", Agent: "sweet-bolt"}); err != nil {
		t.Fatal(err)
	}
	if len(p.conversation) != 2 {
		t.Fatalf("an empty turn added a message: %+v", p.conversation)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "turn.start", Pane: "p1", Agent: "other", Prompt: "engine question"}); err != nil {
		t.Fatal(err)
	}
	if len(p.conversation) != 2 {
		t.Fatalf("an agent without a text channel reached the log: %+v", p.conversation)
	}
}

func TestConversationClearsForANewOne(t *testing.T) {
	p := &pane{ID: "p1"}
	s := &session{ID: "s1", Root: leaf(p)}
	w := &workspace{Projects: []*project{{Sessions: []*session{s}}}}
	if _, err := w.handleEvent(agentEvent{
		Kind: "turn.end", Pane: "p1", Agent: "sweet-bolt", Session: "s1", Message: "回答",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "session.start", Pane: "p1", Agent: "sweet-bolt", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	if got := p.conversationAgent(); got != agentSweetBolt {
		t.Fatalf("the same session's announcement cleared the log: %+v", p.conversation)
	}
	if _, err := w.handleEvent(agentEvent{Kind: "session.start", Pane: "p1", Agent: "sweet-bolt", Session: "s2"}); err != nil {
		t.Fatal(err)
	}
	if len(p.conversation) != 0 {
		t.Fatalf("a different session kept the log: %+v", p.conversation)
	}
}

func TestPromptEchoIsSaidOnce(t *testing.T) {
	p := &pane{ID: "p1"}
	p.addUserMessage(agentSweetBolt, "s1", "看一下登录跳转")
	p.addUserMessage(agentSweetBolt, "s1", "看一下登录跳转")
	if len(p.conversation) != 1 {
		t.Fatalf("conversation = %+v, want the echo dropped", p.conversation)
	}
	p.conversation[0].At = time.Now().Add(-time.Hour)
	p.addUserMessage(agentSweetBolt, "s1", "  看一下登录跳转\n")
	if len(p.conversation) != 1 {
		t.Fatalf("conversation = %+v, want the late echo dropped", p.conversation)
	}
	p.addReplyMessage(agentSweetBolt, "s1", "看过了，没问题。")
	p.addUserMessage(agentSweetBolt, "s1", "看一下登录跳转")
	if len(p.conversation) != 3 {
		t.Fatalf("conversation = %d messages, want the new question kept", len(p.conversation))
	}
	p.addUserMessage(agentSweetBolt, "s1", "再看一下注册")
	if len(p.conversation) != 4 {
		t.Fatalf("conversation = %d messages, want both prompts", len(p.conversation))
	}
}

func TestLongMessageIsCapped(t *testing.T) {
	full := strings.Repeat("长", replyMaxBytes)
	p := &pane{ID: "p1"}
	p.addUserMessage(agentSweetBolt, "s1", full)
	p.addReplyMessage(agentSweetBolt, "s1", full)
	if len(p.conversation) != 2 {
		t.Fatalf("conversation = %d messages, want 2", len(p.conversation))
	}
	for _, m := range p.conversation {
		if !m.Truncated {
			t.Fatalf("message = %+v, want a truncated one", m)
		}
		if len(m.Text) > replyMaxBytes {
			t.Fatalf("kept %d bytes, cap is %d", len(m.Text), replyMaxBytes)
		}
		if !strings.HasPrefix(full, m.Text) {
			t.Fatal("the cut changed the text before it")
		}
	}
}

func TestConversationDropsItsOldestTurns(t *testing.T) {
	p := &pane{ID: "p1"}
	chunk := strings.Repeat("a", conversationMaxBytes/2)
	for i := 0; i < 4; i++ {
		p.addReplyMessage(agentSweetBolt, "s1", chunk)
	}
	total := 0
	for _, m := range p.conversation {
		total += len(m.Text)
	}
	if total > conversationMaxBytes {
		t.Fatalf("kept %d bytes, cap is %d", total, conversationMaxBytes)
	}
	if len(p.conversation) != 2 {
		t.Fatalf("conversation = %d messages, want the 2 newest", len(p.conversation))
	}
	if !p.conversationTrimmed {
		t.Fatal("the reader cannot say the oldest turns are gone")
	}
}

func TestReplyReaderLaysOutMarkdown(t *testing.T) {
	text := strings.Join([]string{
		"# 修复登录重定向",
		"",
		"登录现在会回到原来的页面，而不是首页。",
		"",
		"## 改动",
		"",
		"- `session.go` 里的 **cookie** 过期时间",
		"- *刷新* 时保留 `next` 参数",
		"",
		"1. 第一步",
		"2. 第二步",
		"",
		"> 这是一段引用，里面有 `代码`。",
		"",
		"```go",
		"func main() {",
		"\tfmt.Println(\"hi\")",
		"}",
		"```",
		"",
		"| 文件 | 状态 |",
		"| --- | --- |",
		"| session.go | 已修复 |",
		"| auth_test.go | 新增 |",
		"",
		"- [x] 回归测试",
		"- [ ] 发布",
	}, "\n")
	p := &pane{ID: "p1"}
	p.addUserMessage(agentSweetBolt, "s1", "登录后跳回了首页，把 `next` 参数带上")
	p.addReplyMessage(agentSweetBolt, "s1", text)
	s := &session{ID: "s1", Root: leaf(p)}
	pr := &project{ID: "pr", Dir: t.TempDir(), Sessions: []*session{s}}
	w := &workspace{
		Projects:        []*project{pr},
		SelectedSession: s.ID,
		FocusedPane:     p.ID,
		reply: replyState{
			open: true, pane: p, agent: agentSweetBolt, msgs: p.conversation,
		},
	}
	tester := ui.NewTester(func() {
		c := ui.Current()
		tk := themeTokens(c.Theme())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			w.replyView(tk)
		})
	}, 820, 760)
	tester.Frame()
	for _, want := range []string{
		locales.ReplyUser(),
		"登录后跳回了首页",
		"修复登录重定向",
		"登录现在会回到原来的页面",
		"改动",
		"session.go",
		"cookie",
		"第一步",
		"这是一段引用",
		"func main()",
		"fmt.Println",
		"已修复",
		"回归测试",
		"发布",
		"Sweet CLI",
	} {
		if !tester.HasText(want) {
			t.Errorf("the reader does not show %q", want)
		}
	}
	if !tester.HasText(locales.ReplyCopy()) {
		t.Error("the reader has no copy button")
	}
	got := conversationMarkdown(p.conversation)
	for _, want := range []string{locales.ReplyUser(), "登录后跳回了首页", "修复登录重定向", "已修复"} {
		if !strings.Contains(got, want) {
			t.Errorf("the copy does not hold %q: %q", want, got)
		}
	}
}
