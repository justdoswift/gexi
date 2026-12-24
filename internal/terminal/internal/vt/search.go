package vt

import (
	"encoding/binary"
	"sort"
)

// NewSearch makes a search of t.
func NewSearch(t *Terminal) (*Search, error) {
	return &Search{t: t, status: SearchComplete}, nil
}

// Free frees the search.
func (s *Search) Free() { s.t = nil }

// SetText searches for text from scratch, or keeps the matches when it is
// the text searched already.
func (s *Search) SetText(text string) {
	if s.text == text {
		return
	}
	s.text = text
	s.matches = nil
	s.hasSel = false
	s.status = SearchFeedRequired
}

func (s *Search) recompute() {
	s.matches = s.matches[:0]
	s.status = SearchComplete
	if s.t == nil || s.t.h == 0 || s.text == "" {
		return
	}
	cols, _ := s.t.Size()
	if cols <= 0 {
		return
	}
	in := []byte(s.text)
	var out []byte
	enter()
	r := bvSearchAll(s.t.h, ptrOf(in), uintptr(len(in)), nil, 0)
	if r < 0 {
		out = make([]byte, int(-r)*24)
		enter()
		r = bvSearchAll(s.t.h, ptrOf(in), uintptr(len(in)), ptrOf(out), uintptr(len(out)))
	}
	if r <= 0 {
		return
	}
	n := int(r)
	ms := make([]searchMatch, 0, n)
	for i := 0; i < n && (i+1)*24 <= len(out); i++ {
		o := i * 24
		srow := binary.LittleEndian.Uint64(out[o:])
		scol := binary.LittleEndian.Uint64(out[o+8:])
		flatEnd := binary.LittleEndian.Uint64(out[o+16:])
		if flatEnd == 0 {
			continue
		}
		delta := (flatEnd - 1) / uint64(cols)
		endExcl := flatEnd - delta*uint64(cols)
		ms = append(ms, searchMatch{
			absRow: int(srow), start: scol,
			endRow: int(srow + delta), end: endExcl - 1,
		})
	}
	sort.Slice(ms, func(i, j int) bool {
		if ms[i].absRow != ms[j].absRow {
			return ms[i].absRow < ms[j].absRow
		}
		return ms[i].start < ms[j].start
	})
	s.matches = ms
	if s.hasSel && s.selected >= len(ms) {
		s.selected = len(ms) - 1
		if s.selected < 0 {
			s.hasSel = false
		}
	}
}

// Feed reads what changed of the terminal.
func (s *Search) Feed() { s.recompute() }

// Tick makes a bounded amount of progress, without the terminal.
func (s *Search) Tick() SearchStatus { return s.status }

// Status returns how far the search went.
func (s *Search) Status() SearchStatus { return s.status }

// Total returns how many matches the search found so far.
func (s *Search) Total() int { return len(s.matches) }

// Selected returns the index of the selected match, 0 the newest.
func (s *Search) Selected() (int, bool) {
	if !s.hasSel || len(s.matches) == 0 {
		return 0, false
	}
	return len(s.matches) - 1 - s.selected, true
}

func (s *Search) sel() (Selection, bool) {
	if !s.hasSel || s.selected < 0 || s.selected >= len(s.matches) {
		return Selection{}, false
	}
	m := s.matches[s.selected]
	return Selection{
		start: GridRef{row: m.absRow, col: int(m.start)},
		end:   GridRef{row: m.endRow, col: int(m.end)},
	}, true
}

// SelectedMatch returns the selected match.
func (s *Search) SelectedMatch() (Selection, bool) { return s.sel() }

// Select selects the next match toward older output, or toward newer output
// when back, wrapping around.
func (s *Search) Select(back bool) bool {
	n := len(s.matches)
	if n == 0 {
		return false
	}
	if !s.hasSel {
		s.hasSel = true
		if back {
			s.selected = 0
		} else {
			s.selected = n - 1
		}
		return true
	}
	if back {
		s.selected++
		if s.selected >= n {
			s.selected = 0
		}
	} else {
		s.selected--
		if s.selected < 0 {
			s.selected = n - 1
		}
	}
	return true
}

// ViewportMatches returns the matches on the pages the viewport shows.
func (s *Search) ViewportMatches(buf []Selection) []Selection {
	buf = buf[:0]
	if s.t == nil || s.t.h == 0 {
		return buf
	}
	cols, rows := s.t.Size()
	enter()
	sb := bvScrollbackRows(s.t.h)
	off := bvViewportOffset(s.t.h)
	var base uint64
	if off >= sb {
		base = 0
	} else {
		base = sb - off
	}
	endBase := base + uint64(rows)
	for _, m := range s.matches {
		if uint64(m.endRow) < base || uint64(m.absRow) >= endBase {
			continue
		}
		endCol := m.end
		if endCol >= endExclMax(cols) {
			endCol = endExclMax(cols) - 1
		}
		buf = append(buf, Selection{
			start: GridRef{row: m.absRow, col: int(m.start)},
			end:   GridRef{row: m.endRow, col: int(endCol)},
		})
	}
	return buf
}

func endExclMax(cols int) uint64 {
	if cols <= 0 {
		return 0
	}
	return uint64(cols)
}
