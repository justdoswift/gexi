package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppStreamRevealAnimation(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	full := "这是流式输出的测试文本，需要一小段一小段显示出来。"
	a.stream.Text = full
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	if tester.HasText(full) {
		t.Fatal("streamed text appeared all at once on the first frame")
	}
	for i := 0; i < 80 && !tester.HasText(full); i++ {
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
	}
	if !tester.HasText(full) {
		t.Fatalf("streamed text did not catch up: %q", tester.Texts())
	}
}

func TestSweetAppStatusBarPlanRightInsideComposerEdge(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	a.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}, {Text: "step two", Status: "pending"}}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	planLabel := fmt.Sprintf("%s 0/2", locales.SweetAppPlan())
	plan, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found: %q", tester.Texts())
	}
	send, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatal("stop button not found")
	}
	if plan.Y >= send.Y {
		t.Fatalf("plan chip is not embedded above the input toolbar: plan y=%.1f send y=%.1f", plan.Y, send.Y)
	}
	if send.Y-plan.Y > 120 {
		t.Fatalf("plan chip is not on the input card's top edge: plan y=%.1f send y=%.1f", plan.Y, send.Y)
	}
	if plan.X <= 450 {
		t.Fatalf("plan chip is not on the right: x=%.1f", plan.X)
	}
	if right := plan.X + plan.W; right < 780 {
		t.Fatalf("plan chip is not right-aligned: right=%.1f", right)
	}
}

func TestSweetAppModelPickerShowsThinkingLevels(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.model = "DeepSeek V4.1"
	a.thinkingLevels = []string{"off", "low", "high"}
	a.thinkingLevel = "low"
	a.modelOpen = true
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	for _, want := range []string{"思考强度", "关闭", "低", "高"} {
		if !tester.HasText(want) {
			t.Fatalf("model picker missing %q: %q", want, tester.Texts())
		}
	}
	if got := sweetThinkingLevelLabel("xhigh"); got != "超高" {
		t.Fatalf("thinking label = %q", got)
	}
}

func TestSweetAppCompactionStatusEmbeddedLikeThinking(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.compacting = true
	a.compactionPct = 71
	a.compactionStarted = time.Now().Add(-10600 * time.Millisecond)
	a.status = locales.SweetAppCompacting()
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	title := strings.TrimRight(locales.SweetAppCompacting(), "…. ")
	compaction, ok := tester.Find(title)
	if !ok {
		t.Fatalf("compaction status not shown: %q", tester.Texts())
	}
	if _, ok := tester.Find("71%"); !ok {
		t.Fatalf("compaction percentage not shown: %q", tester.Texts())
	}
	send, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found")
	}
	if compaction.Y >= send.Y {
		t.Fatalf("compaction status is not embedded above the input toolbar: status y=%.1f send y=%.1f", compaction.Y, send.Y)
	}
	if send.Y-compaction.Y > 120 {
		t.Fatalf("compaction status is not on the input card's top edge: status y=%.1f send y=%.1f", compaction.Y, send.Y)
	}
	if compaction.X >= send.X || compaction.X > 150 {
		t.Fatalf("compaction status is not at the input's top-left: status x=%.1f send x=%.1f", compaction.X, send.X)
	}

	a.compacting = false
	a.compactionPct = 0
	a.compactionStarted = time.Time{}
	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	tester.Frame()
	thinking, ok := tester.Find("正在思考")
	if !ok {
		t.Fatalf("thinking status not shown: %q", tester.Texts())
	}
	if math.Abs(float64(compaction.X-thinking.X)) > 1.5 {
		t.Fatalf("compaction and thinking status are not left-aligned: compaction x=%.1f thinking x=%.1f", compaction.X, thinking.X)
	}
}

func TestSweetAppPendingPromptSitsAboveComposer(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.compacting = true
	a.compactionPct = 71
	a.compactionStarted = time.Now().Add(-10600 * time.Millisecond)
	a.status = locales.SweetAppCompacting()
	a.pendingPrompt = &sweetPendingPrompt{text: "插队写的消息"}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	pending, ok := tester.Find("插队写的消息")
	if !ok {
		t.Fatalf("pending prompt bubble not shown: %q", tester.Texts())
	}
	title := strings.TrimRight(locales.SweetAppCompacting(), "…. ")
	status, ok := tester.Find(title)
	if !ok {
		t.Fatalf("compaction status not shown: %q", tester.Texts())
	}
	send, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found")
	}
	if pending.Y >= status.Y {
		t.Fatalf("pending prompt is not above the card edge status: pending y=%.1f status y=%.1f", pending.Y, status.Y)
	}
	if status.Y >= send.Y {
		t.Fatalf("compaction status is not embedded above the input toolbar: status y=%.1f send y=%.1f", status.Y, send.Y)
	}
	if center := pending.X + pending.W/2; math.Abs(float64(center-450)) > 40 {
		t.Fatalf("pending prompt preview is not centered: center=%.1f", center)
	}
	if pending.H > 18 {
		t.Fatalf("pending prompt preview is too tall: h=%.1f", pending.H)
	}
}

func TestSweetAppStatusRowEmbeddedKeepsComposerFixed(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	idle, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found while idle")
	}

	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	a.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}}
	tester.Frame()
	active, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatal("stop button not found while busy")
	}
	thinking, ok := tester.Find("正在思考")
	if !ok {
		t.Fatalf("thinking status not shown: %q", tester.Texts())
	}
	if math.Abs(float64(active.Y-idle.Y)) > 0.5 {
		t.Fatalf("composer moved when status appeared: send y %.1f -> %.1f", idle.Y, active.Y)
	}
	if thinking.Y >= active.Y {
		t.Fatalf("thinking status is not embedded above the input toolbar: thinking y=%.1f send y=%.1f", thinking.Y, active.Y)
	}
	if active.Y-thinking.Y > 120 {
		t.Fatalf("thinking status is not on the input card's top edge: thinking y=%.1f send y=%.1f", thinking.Y, active.Y)
	}

	a.busy = false
	a.status = ""
	a.turnStart = time.Time{}
	a.checklist = nil
	tester.Frame()
	idleAgain, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found after clearing status")
	}
	if math.Abs(float64(idleAgain.Y-idle.Y)) > 0.5 {
		t.Fatalf("composer moved when status cleared: send y %.1f -> %.1f", idle.Y, idleAgain.Y)
	}
}
