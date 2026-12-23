package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppPlanOpenCloseAnimatesSmoothly(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.checklist = []sweetChecklistItem{
		{Text: "步骤一", Status: "in_progress"},
		{Text: "步骤二", Status: "pending"},
		{Text: "步骤三", Status: "pending"},
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	planLabel := fmt.Sprintf("%s 0/3", locales.SweetAppPlan())
	planBefore, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found: %q", tester.Texts())
	}
	sendBefore, ok := tester.Find(locales.SweetAppSend())
	if !ok {
		t.Fatal("send button not found")
	}

	a.checklistOpen = true
	tester.Frame()
	planStart, _ := tester.Find(planLabel)
	if math.Abs(float64(planStart.Y-planBefore.Y)) > 0.5 {
		t.Fatalf("plan chip moved on the first open frame: %.1f -> %.1f", planBefore.Y, planStart.Y)
	}
	if tester.HasText("步骤一") {
		t.Fatal("plan block appeared before its height animation started")
	}
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	midOpen, ok := tester.Find("步骤一")
	if !ok {
		t.Fatalf("plan block missing midway through opening: %q", tester.Texts())
	}
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	opened, ok := tester.Find("步骤一")
	if !ok {
		t.Fatalf("plan block missing after opening: %q", tester.Texts())
	}
	if opened.Y >= midOpen.Y-1 {
		t.Fatalf("plan block did not glide into place: midway=%.1f opened=%.1f", midOpen.Y, opened.Y)
	}
	if !tester.HasText("步骤三") {
		t.Fatalf("last plan step not visible after opening: %q", tester.Texts())
	}
	planOpen, _ := tester.Find(planLabel)
	sendOpen, _ := tester.Find(locales.SweetAppSend())
	if math.Abs(float64(sendOpen.Y-sendBefore.Y)) > 0.5 {
		t.Fatalf("composer shifted while planning opened: send %.1f->%.1f", sendBefore.Y, sendOpen.Y)
	}
	if math.Abs(float64(planOpen.Y-planBefore.Y)) > 0.5 {
		t.Fatalf("plan pill moved while the fixed toolbar stayed put: plan %.1f->%.1f", planBefore.Y, planOpen.Y)
	}

	a.checklistOpen = false
	tester.Frame()
	planCloseStart, _ := tester.Find(planLabel)
	if math.Abs(float64(planCloseStart.Y-planOpen.Y)) > 0.5 {
		t.Fatalf("plan chip jumped on the first close frame: %.1f -> %.1f", planOpen.Y, planCloseStart.Y)
	}
	if _, ok := tester.Find("步骤一"); !ok {
		t.Fatal("plan block vanished before its close animation started")
	}
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	midClose, ok := tester.Find("步骤一")
	if !ok {
		t.Fatalf("plan block missing midway through closing: %q", tester.Texts())
	}
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	if tester.HasText("步骤一") {
		t.Fatalf("plan block still shown after closing: %q", tester.Texts())
	}
	planClosed, _ := tester.Find(planLabel)
	if math.Abs(float64(planClosed.Y-planBefore.Y)) > 0.5 {
		t.Fatalf("plan chip did not return after closing: before=%.1f closed=%.1f", planBefore.Y, planClosed.Y)
	}
	if midClose.Y <= opened.Y {
		t.Fatalf("closing block did not ease out: opened=%.1f midway=%.1f", opened.Y, midClose.Y)
	}
}

func TestSweetAppPlanCompletedDotAndRunningPulse(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.checklistOpen = true
	a.checklist = []sweetChecklistItem{
		{Text: "已完成步骤", Status: "completed"},
		{Text: "执行中步骤", Status: "in_progress"},
		{Text: "待办步骤", Status: "pending"},
	}
	w.FocusedPane = p.ID
	tester := ui.NewTester(func(c *ui.Context) { w.sweetAppView(c, themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	tester.Frame()
	for _, text := range []string{"已完成步骤", "执行中步骤", "待办步骤"} {
		if !tester.HasText(text) {
			t.Fatalf("plan step %q missing: %q", text, tester.Texts())
		}
	}
	if tester.HasText("✓") {
		t.Fatalf("completed plan still shows a check mark: %q", tester.Texts())
	}

	// A completed step keeps a plain dot in the card's ink.
	completed, ok := tester.Find("已完成步骤")
	if !ok {
		t.Fatal("completed step text not found")
	}
	img := tester.Image()
	dotX := int(math.Round(float64(completed.X - 15.5)))
	dotY := int(math.Round(float64(completed.Y + completed.H/2)))
	r, g, b, _ := img.At(dotX, dotY).RGBA()
	// The dot is the ink colour: near black on the light card.
	if r>>8 > 0x60 || g>>8 > 0x60 || b>>8 > 0x60 {
		t.Fatalf("completed dot is not the dark ink at (%d,%d): r=%d g=%d b=%d", dotX, dotY, r, g, b)
	}

	// The running step's Pulse keeps changing pixels inside its 15px slot,
	// while the text shimmer sits to the right of this crop.
	running, ok := tester.Find("执行中步骤")
	if !ok {
		t.Fatal("running step text not found")
	}
	x0, y0 := int(math.Floor(float64(running.X-24))), int(math.Floor(float64(running.Y-2)))
	x1, y1 := int(math.Ceil(float64(running.X-6))), int(math.Ceil(float64(running.Y+18)))
	snapshot := func() []byte {
		buf := make([]byte, 0, (x1-x0)*(y1-y0)*4)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				buf = append(buf, img.Pix[off:off+4]...)
			}
		}
		return buf
	}
	before := snapshot()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	img = tester.Image()
	after := snapshot()
	changed := 0
	for i := range before {
		if before[i] != after[i] {
			changed++
		}
	}
	if changed == 0 {
		t.Fatalf("running plan indicator did not animate in (%d,%d)-(%d,%d)", x0, y0, x1, y1)
	}
}
