package terminal

import (
	"slices"
	"strings"
	"testing"

	"github.com/justdoswift/gexi/internal/terminal/internal/vt"
)

// TestFeedSplitAcrossReads checks that escape sequences split across PTY reads
// are held until complete instead of dropping the leading ESC.
func TestFeedSplitAcrossReads(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	loadLib(t)
	frame := []byte("\x1b[?25l\x1b[?2026h" +
		"\x1b[1;1H\x1b[0m\x1b[K\x1b[38;2;14;165;198m思考中\x1b[0m" +
		"\x1b[2;1H\x1b[0m\x1b[K│ hello │\x1b[0m" +
		"\x1b[3;1H\x1b[0m\x1b[K\x1b(0lqk\x1b(B\x1b[0m" +
		"\x1b[4;1H\x1b[0m\x1b[K\x1b]133;A;k=c\x07prompt\x1b[0m" +
		"\x1b[?25h\x1b[?2026l")
	feed := func(chunk int) ([]cellRow, string) {
		t.Helper()
		term, err := vt.NewTerminal(20, 5, vt.Effects{WritePTY: func([]byte) {}})
		if err != nil {
			t.Fatal(err)
		}
		for off := 0; off < len(frame); off += chunk {
			end := off + chunk
			if end > len(frame) {
				end = len(frame)
			}
			term.Write(frame[off:end])
		}
		rows := cellRows(term)
		var text strings.Builder
		for y := 0; y < 5; y++ {
			r, _ := term.RowText(y)
			text.WriteString(string(r))
			text.WriteByte('\n')
		}
		term.Free()
		return rows, text.String()
	}
	want, wantText := feed(len(frame))
	if !strings.Contains(wantText, "思考中") || !strings.Contains(wantText, "hello") {
		t.Fatalf("frame did not render: %q", wantText)
	}
	for _, chunk := range []int{1, 2, 3, 5, 7, 16} {
		got, gotText := feed(chunk)
		if !slices.Equal(got, want) || gotText != wantText {
			t.Errorf("chunk=%d rendered different rows than a whole read", chunk)
		}
	}
}
