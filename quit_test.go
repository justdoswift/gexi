package main

import (
	"testing"
	"time"
)

// Quit needs two ⌘Q presses: the first only asks, a second inside the window
// quits, and one that comes too late asks again instead of quitting.
func TestConfirmQuitNeedsTwoPresses(t *testing.T) {
	w := &workspace{}
	start := time.Now()

	if w.confirmQuit(start) {
		t.Fatal("first press quit; want it to only ask")
	}
	if !w.confirmQuit(start.Add(time.Second)) {
		t.Fatal("second press a second later did not quit")
	}

	// A confirmed quit clears the ask, so the next one starts over.
	if w.confirmQuit(start.Add(2 * time.Second)) {
		t.Fatal("press after a confirmed quit quit; want it to ask again")
	}

	// A second press outside the window asks again rather than quitting.
	w = &workspace{}
	if w.confirmQuit(start) {
		t.Fatal("first press quit; want it to only ask")
	}
	if w.confirmQuit(start.Add(quitConfirmWindow + time.Millisecond)) {
		t.Fatal("press after the window quit; want it to ask again")
	}
	// The late press became the new ask, so one inside its window quits.
	if !w.confirmQuit(start.Add(quitConfirmWindow + time.Second)) {
		t.Fatal("press inside the new window did not quit")
	}
}
