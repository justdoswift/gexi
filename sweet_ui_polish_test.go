package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestSweetAppUserImageFitsNarrowBubble(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "red.png")
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	w := &workspace{}
	p := &pane{ID: "p", initialDir: dir, ws: w}
	p.sweet = newSweetApp(w, p)
	p.sweet.started = true
	p.sweet.msgs = []paneMessage{{FromUser: true, Agent: agentSweet,
		Text:   "一段较长的消息文字，用来确认气泡和图片一起缩进面板内",
		Images: []sweetMessageImage{{Path: path, Name: "red.png"}}, At: time.Now()}}
	w.FocusedPane = p.ID
	const width = 340
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, width, 700)
	tester.Frame()
	im := tester.Image()
	minX, maxX := width, -1
	for y := 0; y < im.Bounds().Dy(); y++ {
		for x := 0; x < im.Bounds().Dx(); x++ {
			r, g, b, _ := im.At(x, y).RGBA()
			if uint8(r>>8) > 200 && uint8(g>>8) < 60 && uint8(b>>8) < 60 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
	}
	if maxX < 0 {
		t.Fatal("image was not painted")
	}
	if minX <= 0 || maxX >= width-1 || maxX-minX+1 > 300 {
		t.Fatalf("image overflows the narrow bubble: x %d..%d in %d", minX, maxX, width)
	}
}

func TestSweetAppSendStopButtonSwitches(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.started = true
	a.rpc = &piClient{}
	a.setDraft("hello")
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	if _, ok := tester.Find(locales.SweetAppSend()); !ok {
		t.Fatal("send button not shown with a draft")
	}
	a.setDraft("")
	a.busy = true
	w.invalidate()
	tester.Frame()
	if _, ok := tester.Find(locales.SweetAppStop()); !ok {
		t.Fatal("stop button not shown while busy")
	}
	a.busy = false
	a.setDraft("hi")
	w.invalidate()
	tester.Frame()
	if _, ok := tester.Find(locales.SweetAppSend()); !ok {
		t.Fatal("send button did not come back")
	}
}

func TestSweetAppChecklistInProgressShimmers(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	p.sweet.started = true
	p.sweet.checklist = []sweetChecklistItem{{Text: "执行步骤", Status: "in_progress"}}
	p.sweet.checklistOpen = false
	w.FocusedPane = p.ID
	tester := ui.NewTester(func() { c := ui.Current(); w.sweetAppView(themeTokens(c.Theme()), p) }, 900, 760)
	tester.Frame()
	p.sweet.checklistOpen = true
	p.sweet.touchTranscript()
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if all := strings.Join(tester.Texts(), ""); !strings.Contains(all, "执行步骤") {
		t.Fatalf("in-progress plan text missing: %q", all)
	}
	p.sweet.checklistOpen = false
	p.sweet.touchTranscript()
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if all := strings.Join(tester.Texts(), ""); strings.Contains(all, "执行步骤") {
		t.Fatalf("closed plan panel still shown: %q", all)
	}
}
