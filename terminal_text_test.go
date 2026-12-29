package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSplitTerminalText(t *testing.T) {
	chunks := splitTerminalText("我先确认 open-artifacts 仓库，再定位 Sweet 应用。")
	want := []terminalTextChunk{
		{kind: terminalWideRun, text: "我先确认"},
		{kind: terminalNarrow, text: " open-artifacts "},
		{kind: terminalWideRun, text: "仓库"},
		{kind: terminalNarrow, text: "，"},
		{kind: terminalWideRun, text: "再定位"},
		{kind: terminalNarrow, text: " Sweet "},
		{kind: terminalWideRun, text: "应用"},
		{kind: terminalNarrow, text: "。"},
	}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %+v, want %+v", chunks, want)
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Fatalf("chunk %d = %+v, want %+v", i, chunks[i], want[i])
		}
	}
}

func TestPunctuationKeepsNaturalWidth(t *testing.T) {
	chunks := splitTerminalText("（Dynamic Programming）：「分治」")
	want := []terminalTextChunk{
		{kind: terminalNarrow, text: "（Dynamic Programming）：「"},
		{kind: terminalWideRun, text: "分治"},
		{kind: terminalNarrow, text: "」"},
	}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %+v, want %+v", chunks, want)
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Fatalf("chunk %d = %+v, want %+v", i, chunks[i], want[i])
		}
	}
}

func TestTerminalGridCJKRunsKeepTwoCellWidth(t *testing.T) {
	metrics := terminalGridFor("monospace", 16, 400, false)
	if metrics.cell <= 0 || metrics.han <= 0 || math.Abs(float64(metrics.room-2*metrics.cell)) > 1e-4 {
		t.Fatalf("grid metrics = %+v, want room = 2 cells", metrics)
	}
	spacing := metrics.room - metrics.han
	if spacing < 0 {
		spacing = 0
	}
	font := style.Of(style.Font("monospace"), style.FontSize(16), style.FontWeight(400), style.FontFeatures("kern=0"))
	shape := func(s string) float32 {
		return ui.ShapeText(s, font, 0).Width
	}
	for _, run := range []string{"我先确认", "仓库", "应用"} {
		n := float32(len([]rune(run)))
		got := shape(run) + n*spacing
		want := n * metrics.room
		if math.Abs(float64(got-want)) > 0.02 {
			t.Fatalf("CJK run %q width = %v, terminal cells = %v", run, got, want)
		}
	}
}
