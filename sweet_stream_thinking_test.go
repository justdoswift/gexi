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

func TestSweetAppComposerHeaderPlacesStatusPlanAndModel(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	a.model = "TopBar Model"
	a.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}, {Text: "step two", Status: "pending"}}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	planLabel := fmt.Sprintf("%s 0/2", locales.SweetAppPlan())
	plan, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found: %q", tester.Texts())
	}
	status, ok := tester.Find("正在思考")
	if !ok {
		t.Fatalf("thinking status not found: %q", tester.Texts())
	}
	model, ok := tester.Find(a.model)
	if !ok {
		t.Fatalf("model button not found: %q", tester.Texts())
	}
	send, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatal("stop button not found")
	}
	if plan.Y < 500 || status.Y < 500 || model.Y < 500 {
		t.Fatalf("header items are not inside the input card: plan.y=%.1f status.y=%.1f model.y=%.1f", plan.Y, status.Y, model.Y)
	}
	if send.Y-(plan.Y+plan.H) < 20 || send.Y-(status.Y+status.H) < 20 || send.Y-(model.Y+model.H) < 20 {
		t.Fatalf("header items are not above the input toolbar: plan=%.1f status=%.1f model=%.1f send=%.1f", plan.Y+plan.H, status.Y+status.H, model.Y+model.H, send.Y)
	}
	if status.X >= 180 {
		t.Fatalf("thinking status is not at the input's top-left: x=%.1f", status.X)
	}
	if center := plan.X + plan.W/2; math.Abs(float64(center-450)) > 45 {
		t.Fatalf("plan chip is not centered in the input header: center=%.1f x=%.1f w=%.1f", center, plan.X, plan.W)
	}
	if model.X < 650 {
		t.Fatalf("model button is not at the input's top-right: x=%.1f", model.X)
	}
	row := plan.Y + plan.H/2
	if math.Abs(float64(status.Y+status.H/2-row)) > 8 || math.Abs(float64(model.Y+model.H/2-row)) > 8 {
		t.Fatalf("status/plan/model are not on the input header row: status=%.1f plan=%.1f model=%.1f", status.Y+status.H/2, row, model.Y+model.H/2)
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

func TestSweetAppCompactionStatusTopLeftLikeThinking(t *testing.T) {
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
	send, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatalf("send button not found: %q", tester.Texts())
	}
	if compaction.Y < 500 || compaction.Y >= send.Y || send.Y-compaction.Y > 150 || compaction.X >= 180 {
		t.Fatalf("compaction status is not at the input's top-left: x=%.1f y=%.1f send y=%.1f", compaction.X, compaction.Y, send.Y)
	}
	if _, ok := tester.Find("71%"); !ok {
		t.Fatalf("compaction percentage not shown: %q", tester.Texts())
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
	stop, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatalf("stop button not found: %q", tester.Texts())
	}
	if thinking.Y < 500 || thinking.Y >= stop.Y || stop.Y-thinking.Y > 150 {
		t.Fatalf("thinking status is not in the input header: y=%.1f stop y=%.1f", thinking.Y, stop.Y)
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
	if status.Y < 500 || status.Y >= send.Y {
		t.Fatalf("compaction status is not inside the input card: status y=%.1f send y=%.1f", status.Y, send.Y)
	}
	if pending.Y >= status.Y || pending.Y >= send.Y {
		t.Fatalf("pending prompt is not floating above the input card: pending y=%.1f status y=%.1f send y=%.1f", pending.Y, status.Y, send.Y)
	}
	if center := pending.X + pending.W/2; math.Abs(float64(center-450)) > 40 {
		t.Fatalf("pending prompt preview is not centered: center=%.1f", center)
	}
	if pending.H > 18 {
		t.Fatalf("pending prompt preview is too tall: h=%.1f", pending.H)
	}
}

func TestSweetAppTopBarStatusKeepsComposerFixed(t *testing.T) {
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
	if thinking.Y < 500 || thinking.Y >= active.Y || thinking.X >= 180 {
		t.Fatalf("thinking status is not at the input's top-left: x=%.1f y=%.1f send y=%.1f", thinking.X, thinking.Y, active.Y)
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
