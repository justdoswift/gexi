package vt

import (
	"fmt"
	"strconv"
	"strings"
)

// SGR returns the SGR sequence that sets the style from none.
func (s Style) SGR() string {
	p := []string{"0"}
	add := func(on bool, code string) {
		if on {
			p = append(p, code)
		}
	}
	add(s.Bold, "1")
	add(s.Faint, "2")
	add(s.Italic, "3")
	switch s.Underline {
	case UnderlineNone:
	case UnderlineSingle:
		p = append(p, "4")
	default:
		p = append(p, "4:"+strconv.Itoa(s.Underline))
	}
	add(s.Blink, "5")
	add(s.Inverse, "7")
	add(s.Invisible, "8")
	add(s.Strikethrough, "9")
	add(s.Overline, "53")
	for _, c := range []struct {
		c    Color
		base string
	}{{s.FG, "38"}, {s.BG, "48"}, {s.UnderlineColor, "58"}} {
		switch c.c.Kind {
		case 1:
			p = append(p, c.base+":5:"+strconv.Itoa(int(c.c.Index)))
		case 2:
			p = append(p, fmt.Sprintf("%s:2::%d:%d:%d", c.base, c.c.RGB.R, c.c.RGB.G, c.c.RGB.B))
		}
	}
	return "\x1b[" + strings.Join(p, ";") + "m"
}
