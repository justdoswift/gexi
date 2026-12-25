package main

import "github.com/egoist/mygo"

// setDockBadge shows the unread count on the Dock icon; zero clears it.
// Tests replace it to observe updates without a running app.
var setDockBadge = func(n int) {
	if mygo.App.IsReady() {
		mygo.App.SetBadgeCount(n)
	}
}

// unreadCount is how many sessions have finished work the user has not
// looked at yet, matching the unread dots in the sidebar.
func (w *workspace) unreadCount() int {
	n := 0
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s.unread {
				n++
			}
		}
	}
	return n
}

// syncDockBadge mirrors the unread sessions onto the app icon, like QQ's
// unread count on its Dock icon.
func (w *workspace) syncDockBadge() {
	setDockBadge(w.unreadCount())
}
