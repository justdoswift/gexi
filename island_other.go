//go:build !darwin

package main

// notchInfo has no meaning away from a Mac, and the island is a macOS panel.
type notchInfo struct {
	Width  int
	Height int
	Has    bool
}

func nativeNotch() notchInfo { return notchInfo{} }

func nativeIslandStyle(uintptr) {}

func nativeIslandPlace(uintptr, int, int, int, int, int) {}

func nativeIslandClickThrough(uintptr, bool) {}

func nativeMouse() (x, yFromTop float64, ok bool) { return 0, 0, false }

func nativeGlassAvailable() bool { return false }
