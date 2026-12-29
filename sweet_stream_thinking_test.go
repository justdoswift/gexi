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
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	if tester.HasText(full) {
		t.Fatal("streamed text appeared all at once on the first frame")
	}
	for i := 0; i < 80 && !tester.HasText(full); i++ {
		a.touchTranscript()
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
	}
	if !tester.HasText(full) {
		t.Fatalf("streamed text did not catch up: %q", tester.Texts())
	}
	if tester.HasText("正在思考") {
		t.Fatalf("thinking label should no longer be shown: %q", tester.Texts())
	}
	if !tester.HasText("0.0s") {
		t.Fatalf("elapsed timer not shown above the composer: %q", tester.Texts())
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
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	planLabel := fmt.Sprintf("%s 0/2", locales.SweetAppPlan())
	plan, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found: %q", tester.Texts())
	}
	if tester.HasText("正在思考") {
		t.Fatalf("thinking label should no longer be shown: %q", tester.Texts())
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
	// The elapsed timer sits centered above the composer; the plan chip sits
	// in the toolbar on the right beside attach.
	if math.Abs(float64(center(plan)-row)) > 10 || plan.X <= 450 || plan.X+plan.W > attach.X+0.5 || attach.X-(plan.X+plan.W) > 20 {
		t.Fatalf("plan is not beside the attachment button on the toolbar row: plan=%+v attach=%+v row=%.1f", plan, attach, row)
	}
	elapsed, ok := tester.Find("0.0s")
	if !ok {
		t.Fatalf("elapsed timer not shown above the composer: %q", tester.Texts())
	}
	if math.Abs(float64(elapsed.X+elapsed.W/2-450)) > 40 || elapsed.Y >= stop.Y {
		t.Fatalf("elapsed timer is not centered above the composer: elapsed=%+v stop.y=%.1f", elapsed, stop.Y)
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
	a.modelOpenSig.Set(true)
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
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
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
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
	elapsed, ok := tester.Find("10.6s")
	if !ok {
		t.Fatalf("compaction elapsed count not shown: %q", tester.Texts())
	}
	if math.Abs(float64(elapsed.Y+elapsed.H/2-(compaction.Y+compaction.H/2))) > 10 || elapsed.X <= compaction.X+compaction.W {
		t.Fatalf("compaction elapsed count is not beside the compaction status: elapsed=%+v compaction=%+v", elapsed, compaction)
	}

	a.compacting = false
	a.compactionPct = 0
	a.compactionStarted = time.Time{}
	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	w.invalidate()
	tester.Frame()
	if tester.HasText("正在思考") {
		t.Fatalf("thinking label should no longer be shown: %q", tester.Texts())
	}
	stop, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatalf("stop button not found: %q", tester.Texts())
	}
	if tester.HasText(title) {
		t.Fatalf("compaction status still shown after compaction ended: %q", tester.Texts())
	}
	elapsed, ok = tester.Find("0.0s")
	if !ok {
		t.Fatalf("thinking elapsed count not shown: %q", tester.Texts())
	}
	if math.Abs(float64(elapsed.X+elapsed.W/2-450)) > 40 || elapsed.Y >= stop.Y {
		t.Fatalf("elapsed timer is not centered above the composer: elapsed=%+v stop.y=%.1f", elapsed, stop.Y)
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
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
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
	if plan.X <= 450 || plan.Y <= status.Y {
		t.Fatalf("plan chip is not on the toolbar to the right: plan=%+v status=%+v", plan, status)
	}
	if math.Abs(float64(plan.Y+plan.H/2-(send.Y+send.H/2))) > 10 {
		t.Fatalf("plan chip is not on the toolbar row: plan=%+v send=%+v", plan, send)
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
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	idle, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found while idle")
	}

	a.busy = true
	a.status = "正在思考"
	a.turnStart = time.Now()
	a.checklist = []sweetChecklistItem{{Text: "step one", Status: "in_progress"}}
	w.invalidate()
	tester.Frame()
	active, ok := tester.Find(locales.SweetAppStop())
	if !ok {
		t.Fatal("stop button not found while busy")
	}
	if tester.HasText("正在思考") {
		t.Fatalf("thinking label should no longer be shown: %q", tester.Texts())
	}
	if math.Abs(float64(active.Y-idle.Y)) > 0.5 {
		t.Fatalf("composer moved when status appeared: send y %.1f -> %.1f", idle.Y, active.Y)
	}
	elapsed, ok := tester.Find("0.0s")
	if !ok {
		t.Fatalf("thinking elapsed count not shown: %q", tester.Texts())
	}
	if math.Abs(float64(elapsed.X+elapsed.W/2-450)) > 40 || elapsed.Y >= active.Y {
		t.Fatalf("elapsed timer is not centered above the composer: elapsed=%+v stop y=%.1f", elapsed, active.Y)
	}

	a.busy = false
	a.status = ""
	a.turnStart = time.Time{}
	a.checklist = nil
	w.invalidate()
	tester.Frame()
	idleAgain, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found after clearing status")
	}
	if math.Abs(float64(idleAgain.Y-idle.Y)) > 0.5 {
		t.Fatalf("composer moved when status cleared: send y %.1f -> %.1f", idle.Y, idleAgain.Y)
	}
}

func TestSweetAppStreamStatusUsesSmallerFont(t *testing.T) {
	for _, size := range []float32{10, 12, 13, 16, 20} {
		got := sweetStreamStatusSize(size)
		if got >= size {
			t.Fatalf("status font %.2f is not smaller than body %.2f", got, size)
		}
		if got < 9.5 {
			t.Fatalf("status font %.2f is below the readable minimum", got)
		}
	}
}
