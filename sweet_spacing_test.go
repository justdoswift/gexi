package main

import "testing"

func TestSweetAppReadingSpacingMatchesTerminalGrid(t *testing.T) {
	family := "JetBrains Mono" + terminalFallbacks
	for _, size := range []float32{12, 16} {
		metrics := terminalGridFor(family, size, 400, false)
		want := max(metrics.room-metrics.han, 0)
		if got := replyReadingSpacing(family, size, 400, false); got != want {
			t.Fatalf("size %.0f: reading spacing = %.3f, want terminal grid %.3f", size, got, want)
		}
		if want <= 0 {
			t.Fatalf("size %.0f: terminal grid has no CJK spacing (room %.3f, han %.3f)", size, metrics.room, metrics.han)
		}
	}
}
