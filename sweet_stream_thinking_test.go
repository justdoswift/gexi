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
	stop, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatal("stop button not found")
	}
	attach, ok := tester.Find(locales.SweetAppAttach())
	if !ok {
		t.Fatalf("attach button not found: %q", tester.Texts())
	}
	speed, ok := tester.Find(sweetFormatSpeed(0, false))
	if !ok {
		t.Fatalf("speed badge not found: %q", tester.Texts())
	}
	center := func(r ui.Rect) float32 { return r.Y + r.H/2 }
	row := center(stop)
	// The model selector sits on the bottom toolbar, on the left before the
	// context gauge and the speed icon.
	if math.Abs(float64(center(model)-row)) > 10 {
		t.Fatalf("model is not on the composer toolbar row: center=%.1f row=%.1f", center(model), row)
	}
	if model.X >= speed.X {
		t.Fatalf("model is not left of the speed icon: model.x=%.1f speed.x=%.1f", model.X, speed.X)
	}
	if speed.X >= attach.X {
		t.Fatalf("speed icon is not left of the attachment button: speed.x=%.1f attach.x=%.1f", speed.X, attach.X)
	}
	// Status is centered above the card; plan sits on the right.
	top := center(status)
	statusCenter := status.X + status.W/2
	if math.Abs(float64(statusCenter-450)) > 40 || status.Y >= stop.Y {
		t.Fatalf("thinking status is not centered above the composer: %+v", status)
	}
	if math.Abs(float64(center(plan)-top)) > 8 || plan.X <= status.X+status.W {
		t.Fatalf("plan is not to the right of the thinking status: status=%+v plan=%+v", status, plan)
	}
	if plan.X < 600 || plan.Y >= stop.Y {
		t.Fatalf("plan is not on the right above the composer toolbar: plan=%+v stop.y=%.1f", plan, stop.Y)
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
	if math.Abs(float64(compaction.X+compaction.W/2-450)) > 40 || compaction.Y >= send.Y {
		t.Fatalf("compaction status is not centered above the composer: %+v send.y=%.1f", compaction, send.Y)
	}
	if _, ok := tester.Find("71%"); !ok {
		t.Fatalf("compaction percentage not shown: %q", tester.Texts())
	}
	if _, ok := tester.Find("10.6s"); !ok {
		t.Fatalf("compaction elapsed count not shown: %q", tester.Texts())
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
	if thinking.Y >= stop.Y || math.Abs(float64(thinking.X+thinking.W/2-450)) > 40 {
		t.Fatalf("thinking status is not centered above the composer: x=%.1f y=%.1f stop y=%.1f", thinking.X, thinking.Y, stop.Y)
	}
	if math.Abs(float64(compaction.Y-thinking.Y)) > 1.5 {
		t.Fatalf("compaction and thinking status are not on the same row: compaction.y=%.1f thinking.y=%.1f", compaction.Y, thinking.Y)
	}
	if math.Abs(float64(compaction.X+compaction.W/2-450)) > 60 {
		t.Fatalf("compaction status is not in the centered slot: center=%.1f", compaction.X+compaction.W/2)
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
	a.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}, {Text: "step two", Status: "pending"}}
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
	if status.Y >= send.Y || status.Y > 660 {
		t.Fatalf("compaction pill is not at the composer top-left: status y=%.1f send y=%.1f", status.Y, send.Y)
	}
	if pending.Y >= send.Y || pending.Y+8 > send.Y {
		t.Fatalf("pending prompt is not floating above the input card: pending y=%.1f send y=%.1f", pending.Y, send.Y)
	}
	if pending.X > 220 {
		t.Fatalf("pending prompt is not on the left above the input card: x=%.1f", pending.X)
	}
	if status.X <= pending.X+pending.W {
		t.Fatalf("compaction status is not in the center slot: pending right=%.1f status.x=%.1f", pending.X+pending.W, status.X)
	}
	if status.X+status.W/2 < 380 || status.X+status.W/2 > 520 {
		t.Fatalf("compaction status is not centered: center=%.1f", status.X+status.W/2)
	}
	planLabel := fmt.Sprintf("%s 0/2", locales.SweetAppPlan())
	plan, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not shown: %q", tester.Texts())
	}
	if plan.X < 600 || plan.X <= status.X+status.W {
		t.Fatalf("plan chip is not on the right: plan=%+v status=%+v", plan, status)
	}
	if math.Abs(float64(plan.Y+plan.H/2-(status.Y+status.H/2))) > 10 {
		t.Fatalf("plan chip is not on the status row: plan=%+v status=%+v", plan, status)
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
	if math.Abs(float64(thinking.X+thinking.W/2-450)) > 40 || thinking.Y >= active.Y {
		t.Fatalf("thinking status is not centered above the composer toolbar: x=%.1f y=%.1f stop y=%.1f", thinking.X, thinking.Y, active.Y)
	}
	if _, ok := tester.Find("0.0s"); !ok {
		t.Fatalf("thinking elapsed count not shown: %q", tester.Texts())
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
