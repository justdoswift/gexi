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
	before, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found: %q", tester.Texts())
	}

	a.checklistOpen = true
	tester.Frame()
	start, ok := tester.Find(planLabel)
	if !ok {
		t.Fatalf("plan chip not found after open: %q", tester.Texts())
	}
	if math.Abs(float64(start.Y-before.Y)) > 0.5 {
		t.Fatalf("plan chip jumped on the first open frame: %.1f -> %.1f", before.Y, start.Y)
	}
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	mid, _ := tester.Find(planLabel)
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	opened, _ := tester.Find(planLabel)
	if !(mid.Y < start.Y-1 && mid.Y > opened.Y+1) {
		t.Fatalf("plan chip did not glide open: start=%.1f mid=%.1f opened=%.1f", start.Y, mid.Y, opened.Y)
	}
	if before.Y-opened.Y < 30 {
		t.Fatalf("plan panel did not take room: before=%.1f opened=%.1f", before.Y, opened.Y)
	}
	if !tester.HasText("步骤三") {
		t.Fatalf("last plan step not visible after opening: %q", tester.Texts())
	}

	a.checklistOpen = false
	tester.Frame()
	closeStart, _ := tester.Find(planLabel)
	if math.Abs(float64(closeStart.Y-opened.Y)) > 0.5 {
		t.Fatalf("plan chip jumped on the first close frame: %.1f -> %.1f", opened.Y, closeStart.Y)
	}
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	closeMid, _ := tester.Find(planLabel)
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	closed, _ := tester.Find(planLabel)
	if !(closeMid.Y > opened.Y+1 && closeMid.Y < closed.Y-1) {
		t.Fatalf("plan chip did not glide closed: opened=%.1f mid=%.1f closed=%.1f", opened.Y, closeMid.Y, closed.Y)
	}
	if math.Abs(float64(closed.Y-before.Y)) > 0.5 {
		t.Fatalf("plan chip did not return after close: before=%.1f closed=%.1f", before.Y, closed.Y)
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

	// A completed step keeps a plain accent-blue dot.
	completed, ok := tester.Find("已完成步骤")
	if !ok {
		t.Fatal("completed step text not found")
	}
	img := tester.Image()
	dotX := int(math.Round(float64(completed.X - 15.5)))
	dotY := int(math.Round(float64(completed.Y + completed.H/2)))
	r, g, b, _ := img.At(dotX, dotY).RGBA()
	if b <= r+2000 || b <= g+2000 {
		t.Fatalf("completed dot is not blue at (%d,%d): r=%d g=%d b=%d", dotX, dotY, r, g, b)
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
