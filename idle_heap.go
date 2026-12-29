package main

import (
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"
)

const (
	// idleHeapCheckEvery is how often a foreground app checks whether a
	// quiet stretch has left collectable memory behind.
	idleHeapCheckEvery = 15 * time.Second
	// idleHeapQuietFor is how long the user must have been quiet (no app
	// activation or terminal input) before a forced collection is safe.
	idleHeapQuietFor = 15 * time.Second
	// idleHeapMinIdle keeps truly small heaps out of the forced-collection
	// path; the allocator can reclaim those on its own without a pause.
	idleHeapMinIdle = 8 << 20
	// idleHeapForceRelease is how much unreleased idle heap is worth
	// returning even while the app is active. A working agent keeps the
	// activity clock warm, but pages the heap is not using should not sit
	// resident until the whole app goes quiet.
	idleHeapForceRelease = 32 << 20
)

// activityEpoch gives activity timestamps a monotonic base. Storing elapsed
// time rather than wall-clock nanoseconds keeps a clock jump from making the
// workspace look idle or busy for the wrong stretch.
var activityEpoch = time.Now()

// heapReleaseInFlight collapses overlapping release requests (background
// transition, session switch, and idle ticker can all ask together).
var heapReleaseInFlight atomic.Bool

// releaseGoHeap returns unused Go heap pages to the system after the app
// stops being the window the user works in (backgrounded, or switched to
// another session), so the heap a burst of output grew does not sit
// resident for the rest of the day. It runs on its own goroutine: a forced
// collection can pause briefly and must not hold up the window.
func releaseGoHeap() {
	if !heapReleaseInFlight.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer heapReleaseInFlight.Store(false)
		debug.FreeOSMemory()
	}()
}

// idleHeapDue is the pure decision behind releaseIdleHeap. Keeping it apart
// lets tests cover every gate without forcing a collection or waiting on a
// real ticker.
func idleHeapDue(appActive bool, quietFor time.Duration, heapIdle, heapReleased uint64) bool {
	if !appActive {
		return false
	}
	// HeapReleased is part of HeapIdle: pages marked MADV_FREE_REUSABLE
	// still count as idle. Only the part not already returned can be
	// reclaimed again without a useless forced collection every tick.
	var unreleased uint64
	if heapIdle > heapReleased {
		unreleased = heapIdle - heapReleased
	}
	if unreleased < idleHeapMinIdle {
		return false
	}
	if quietFor >= idleHeapQuietFor {
		return true
	}
	return unreleased >= idleHeapForceRelease
}

// noteActivity records foreground activity on the monotonic activity clock:
// the app becoming active and the user writing to a terminal. Repaints,
// animations and program output deliberately do not call it.
func (w *workspace) noteActivity() {
	w.lastActivity.Store(int64(time.Since(activityEpoch)))
}

// releaseIdleHeap returns the unused Go heap during a quiet foreground
// stretch, or when enough idle pages have piled up while the app is still
// active. It rechecks the activity clock after ReadMemStats so input that
// arrived during the sample is not collected underneath the user.
func (w *workspace) releaseIdleHeap() bool {
	if !w.appActive.Load() {
		return false
	}
	if w.lastActivity.Load() == 0 {
		return false
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	// Read the clock again after sampling: input that arrived during the
	// sample closes the quiet gate, unless the idle heap is large enough to
	// force a release anyway.
	quietFor := time.Duration(int64(time.Since(activityEpoch)) - w.lastActivity.Load())
	if !idleHeapDue(true, quietFor, m.HeapIdle, m.HeapReleased) {
		return false
	}
	releaseGoHeap()
	return true
}
