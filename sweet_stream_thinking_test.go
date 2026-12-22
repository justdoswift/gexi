package main

import (
	"fmt"
	"math"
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

func TestSweetAppStatusBarPlanCenteredAboveComposer(t *testing.T) {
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
		t.Fatalf("plan chip is not above the input card: plan y=%.1f send y=%.1f", plan.Y, send.Y)
	}
	if center := plan.X + plan.W/2; math.Abs(float64(center-450)) > 50 {
		t.Fatalf("plan chip is not centered: center=%.1f", center)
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
