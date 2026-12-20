package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestIdleHeapDue(t *testing.T) {
	cases := []struct {
		name     string
		active   bool
		quietFor time.Duration
		heapIdle uint64
		released uint64
		want     bool
	}{
		{"background is handled by its own ticker", false, time.Minute, 200 << 20, 0, false},
		{"still receiving activity", true, idleHeapQuietFor - time.Millisecond, 200 << 20, 0, false},
		{"quiet but little to return", true, idleHeapQuietFor, idleHeapMinIdle - 1, 0, false},
		{"quiet long enough with idle heap", true, idleHeapQuietFor, idleHeapMinIdle, 0, true},
		{"idle pages already returned to the system", true, idleHeapQuietFor, 200 << 20, 200 << 20, false},
		{"only unreleased idle part counts", true, idleHeapQuietFor, 200 << 20, 200<<20 - idleHeapMinIdle, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := idleHeapDue(tc.active, tc.quietFor, tc.heapIdle, tc.released); got != tc.want {
				t.Fatalf("idleHeapDue = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInvalidateNotesActivity(t *testing.T) {
	w := &workspace{}
	w.lastActivity.Store(0)
	w.invalidate()
	if w.lastActivity.Load() == 0 {
		t.Fatal("invalidate did not record activity")
	}
}

func TestPTYConnNotesActivity(t *testing.T) {
	c := newPTYConn()
	c.touch() // no workspace attached yet: must be a no-op
	var clock atomic.Int64
	c.activity = &clock
	c.touch()
	if clock.Load() == 0 {
		t.Fatal("PTY touch did not record activity")
	}
}

func TestReleaseIdleHeapSkipsInactive(t *testing.T) {
	w := &workspace{}
	w.appActive.Store(false)
	w.lastActivity.Store(1)
	if w.releaseIdleHeap() {
		t.Fatal("inactive workspace released heap on the foreground path")
	}
}
