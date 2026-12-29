package main

import (
	"os"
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
		{"still receiving activity with a small idle heap", true, idleHeapQuietFor - time.Millisecond, idleHeapForceRelease - 1, 0, false},
		{"busy with a large idle heap releases anyway", true, 0, 200 << 20, 0, true},
		{"quiet but little to return", true, idleHeapQuietFor, idleHeapMinIdle - 1, 0, false},
		{"quiet long enough with idle heap", true, idleHeapQuietFor, idleHeapMinIdle, 0, true},
		{"idle pages already returned to the system", true, idleHeapQuietFor, 200 << 20, 200 << 20, false},
		{"only unreleased idle part counts", true, idleHeapQuietFor, 200 << 20, 200<<20 - idleHeapMinIdle, true},
		{"busy with only a small unreleased part", true, 0, 200 << 20, 200<<20 - idleHeapMinIdle, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := idleHeapDue(tc.active, tc.quietFor, tc.heapIdle, tc.released); got != tc.want {
				t.Fatalf("idleHeapDue = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInvalidateDoesNotHoldHeapRelease(t *testing.T) {
	w := &workspace{}
	w.lastActivity.Store(0)
	w.invalidate()
	if w.lastActivity.Load() != 0 {
		t.Fatal("invalidate refreshed the activity clock; repaints must not hold the heap release")
	}
}

func TestLivePanesExcludesDormant(t *testing.T) {
	w := &workspace{}
	live := &pane{ID: "live"}
	asleep := &pane{ID: "asleep", dormant: true}
	w.Projects = []*project{{ID: "pr", Sessions: []*session{
		{ID: "s1", Root: leaf(live)},
		{ID: "s2", Root: leaf(asleep)},
	}}}
	if got := w.livePanes(); len(got) != 1 || got[0] != live {
		t.Fatalf("livePanes = %v, want only the running pane", got)
	}
	if got := len(w.allPanes()); got != 2 {
		t.Fatalf("allPanes = %d, want both layout panes", got)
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

func TestPTYReadDoesNotHoldHeapRelease(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	c := newPTYConn()
	c.attach(r)
	var clock atomic.Int64
	c.activity = &clock
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	buf := make([]byte, 1)
	if _, err := c.Read(buf); err != nil {
		t.Fatal(err)
	}
	if clock.Load() != 0 {
		t.Fatal("program output refreshed the activity clock")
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
