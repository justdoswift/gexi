package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The views run once in MyGo 1.0. What the app changes shows through a
// revision: every change bumps it, and the parts that read the app's own
// fields are built inside live, or read it in a binding, so they are made
// again with the values the app holds now. This keeps the app's state in the
// workspace where it always was, without a signal for every field.

// revision is the workspace's change counter.
func (w *workspace) revision() *ui.Signal[uint64] {
	if w.rev == nil {
		w.rev = ui.NewSignal(uint64(0))
	}
	return w.rev
}

// live makes fn's elements, and makes them anew whenever the app's state
// changed. Use it around a part written as plain Go over w's fields; a part
// made of values read through bindings needs no wrapper.
//
// A live inside a live is just fn: the outer one already follows the
// revision. Nesting them made a Dynamic inside a Dynamic, and when the
// outer one ran again from a handler — a terminal's output bumping the
// revision — the inner one made its elements outside a view, which panics.
func (w *workspace) live(fn func()) {
	ui.Dynamic(func() {
		w.revision().Get()
		fn()
	})
}

// pure runs fn whenever the app's state changed, for a value a binding
// follows: ui.Text(w.pure(func() string { return p.title() })).
func (w *workspace) pure(fn func()) func() {
	return func() {
		w.revision().Get()
		fn()
	}
}

// frames asks for a frame in d, which rebuilds what live made: the 1.0 shape
// of an animation asking the next frame to come round.
func (w *workspace) frames(d time.Duration) {
	ui.Current().After(d, func() { w.invalidate() })
}

// dialogOpen turns a dialog's bool into the signal 1.0 dialogs take, and
// keeps the field in step both ways: the app opens a dialog by setting the
// field and invalidating, and a press outside or Escape sets the signal,
// which sets the field. Call it once, in the part of the view that runs once.
func (w *workspace) dialogOpen(p *bool) *ui.Signal[bool] {
	sig := ui.NewSignal(*p)
	followSignal(w, sig, func() bool { return *p })
	ui.WatchFunc(sig.Get, func(v, _ bool) {
		if *p != v {
			*p = v
			w.invalidate()
		}
	}, nil)
	return sig
}

// field turns a text the app keeps in a string into the signal 1.0's inputs
// take, and writes what the user types back into the string. The revision
// writes the string's other changes into the signal; the signal does not bump
// it, so typing does not rebuild the field around the caret.
func (w *workspace) field(p *string) *ui.Signal[string] {
	sig := ui.NewSignal(*p)
	followSignal(w, sig, func() string { return *p })
	ui.WatchFunc(sig.Get, func(v, _ string) {
		*p = v
	}, nil)
	return sig
}

// layoutRev is the split tree's change counter, kept apart from rev so a
// pane's title or an agent's state changing does not remake the terminals.
func (w *workspace) layoutRev() *ui.Signal[uint64] {
	if w.layout == nil {
		w.layout = ui.NewSignal(uint64(0))
	}
	return w.layout
}

// layoutLive makes the canvas, and makes it anew when the tree changed.
func (w *workspace) layoutLive(fn func()) {
	ui.Dynamic(func() {
		w.layoutRev().Get()
		fn()
	})
}

// invalidateLayout shows a change of the split tree.
func (w *workspace) invalidateLayout() {
	if w.hidden != nil && w.hidden.Get() {
		w.hiddenStale, w.hiddenLayout = true, true
		return
	}
	w.layoutRev().Update(func(n uint64) uint64 { return n + 1 })
	w.invalidate()
}

// catchUp builds what changed while the window did not show, once it does:
// one build for all the changes, and the split tree remade if it moved.
func (w *workspace) catchUp() {
	if !w.hiddenStale {
		return
	}
	w.hiddenStale, w.hiddenLayout = false, false
	if w.hiddenLayout {
		w.layoutRev().Update(func(n uint64) uint64 { return n + 1 })
	}
	w.revision().Update(func(n uint64) uint64 { return n + 1 })
	if w.win != nil {
		w.win.Invalidate()
	}
}

// sidebarWidth is how much of the sidebar shows: its target from the
// settings, animated so the panes follow it rather than jump.
// ensureSideWidth creates the sidebar's animated width in the view body, not
// inside a style binding: a Watch made inside a binding is disposed when that
// binding runs again, leaving the animation stuck at its first target.
func (w *workspace) newSideWidth() {
	c := ui.Current()
	a := ui.Animation{Duration: sidebarMotion, Ease: ui.EaseInOut}
	if ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
		a = ui.Animation{}
	}
	w.sideWidth = ui.AnimateTo(func() float32 {
		w.revision().Get()
		if w.settings.SidebarCollapsed {
			return 0
		}
		return sidebarWidth
	}, a)
}

func (w *workspace) ensureSideWidth() {
	if w.sideWidth == nil {
		w.newSideWidth()
	}
}

func (w *workspace) sidebarWidth() float32 {
	if w.sideWidth == nil {
		w.newSideWidth()
	}
	return w.sideWidth.Get()
}

// followSignal keeps sig equal to what fn returns whenever the app's state
// changes. The write happens in a Watch's apply, where a write is a handler's:
// the signal follows the app without the view writing it as it is made.
func followSignal[T comparable](w *workspace, sig *ui.Signal[T], fn func() T) {
	ui.Watch(func() T {
		w.revision().Get()
		return fn()
	}, func(v, _ T) {
		if sig.Peek() != v {
			sig.Set(v)
		}
	})
}
