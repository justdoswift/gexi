//go:build darwin

package main

import (
	"github.com/ebitengine/purego"
)

// notchInfo is the physical cutout of the built-in display. Has is false on a
// Mac without one, and Width and Height are zero then.
type notchInfo struct {
	Width  int
	Height int
	Has    bool
}

type nsRect struct {
	X, Y, W, H float64
}

type nsPoint struct {
	X, Y float64
}

type nsInsets struct {
	Top, Left, Bottom, Right float64
}

var (
	objcGetClass     func(*byte) uintptr
	objcSel          func(*byte) uintptr
	msgSendID        func(uintptr, uintptr) uintptr
	msgSendIDUInt    func(uintptr, uintptr, uintptr) uintptr
	msgSendVoidUInt  func(uintptr, uintptr, uintptr)
	msgSendVoidBool  func(uintptr, uintptr, bool)
	msgSendVoidPoint func(uintptr, uintptr, float64, float64)
	msgSendInsets    func(uintptr, uintptr) nsInsets
	msgSendRect      func(uintptr, uintptr) nsRect
	msgSendPoint     func(uintptr, uintptr) nsPoint
	objcOnce         bool
)

func objcCString(s string) *byte {
	b := append([]byte(s), 0)
	return &b[0]
}

func loadObjc() bool {
	if objcOnce {
		return objcGetClass != nil
	}
	objcOnce = true
	lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW)
	if err != nil {
		return false
	}
	purego.RegisterLibFunc(&objcGetClass, lib, "objc_getClass")
	purego.RegisterLibFunc(&objcSel, lib, "sel_registerName")
	purego.RegisterLibFunc(&msgSendID, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendIDUInt, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendVoidUInt, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendVoidBool, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendVoidPoint, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendInsets, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendRect, lib, "objc_msgSend")
	purego.RegisterLibFunc(&msgSendPoint, lib, "objc_msgSend")
	return true
}

func nsSelector(name string) uintptr {
	return objcSel(objcCString(name))
}

// nativeGlassAvailable reports whether this macOS draws the system's glass
// (NSGlassEffectView, macOS 26 and later). The island asks before it offers
// the material: without it the renderer falls back to the shader, which has
// nothing to blur on this window and comes out a flat grey.
func nativeGlassAvailable() bool {
	if !loadObjc() {
		return false
	}
	return objcGetClass(objcCString("NSGlassEffectView")) != 0
}

// nativeNotch reads the built-in screen's cutout from AppKit. The areas on
// either side of the notch exist only on a display that has one; their gap is
// the black hardware.
func nativeNotch() notchInfo {
	if !loadObjc() {
		return notchInfo{}
	}
	screenClass := objcGetClass(objcCString("NSScreen"))
	screens := msgSendID(screenClass, nsSelector("screens"))
	if screens == 0 {
		return notchInfo{}
	}
	screen := msgSendIDUInt(screens, nsSelector("objectAtIndex:"), 0)
	if screen == 0 {
		return notchInfo{}
	}
	insets := msgSendInsets(screen, nsSelector("safeAreaInsets"))
	left := msgSendRect(screen, nsSelector("auxiliaryTopLeftArea"))
	right := msgSendRect(screen, nsSelector("auxiliaryTopRightArea"))
	height := int(insets.Top + 0.5)
	if left.W <= 0 || right.W <= 0 {
		return notchInfo{Height: height}
	}
	width := right.X - (left.X + left.W)
	if width <= 0 {
		return notchInfo{Height: height}
	}
	return notchInfo{Width: int(width + 0.5), Height: height, Has: true}
}

// nativeIslandStyle turns a mygo panel into something that can cover the menu
// bar: a borderless window above the menu bar, on every Space, out of the
// window cycle, without the system's rectangular shadow.
func nativeIslandStyle(handle uintptr) {
	if handle == 0 || !loadObjc() {
		return
	}
	msgSendVoidUInt(handle, nsSelector("setStyleMask:"), 0)
	msgSendVoidUInt(handle, nsSelector("setLevel:"), 26) // NSStatusWindowLevel + 1
	msgSendVoidUInt(handle, nsSelector("setCollectionBehavior:"), 1|16|64|256)
	msgSendVoidBool(handle, nsSelector("setHasShadow:"), false)
	msgSendVoidBool(handle, nsSelector("setMovable:"), false)
	msgSendVoidBool(handle, nsSelector("setAcceptsMouseMovedEvents:"), true)
}

// nativeIslandClickThrough lets a collapsed island's transparent frame pass
// clicks to the menu bar and windows under it. The window keeps its full
// open size and never resizes: only its black shape grows, so no frame is
// ever stretched by a window resize.
func nativeIslandClickThrough(handle uintptr, on bool) {
	if handle == 0 || !loadObjc() {
		return
	}
	msgSendVoidBool(handle, nsSelector("setIgnoresMouseEvents:"), on)
}

// nativeIslandPlace keeps the window's top edge at top (from the top of the
// screen), because AppKit measures a window's origin from the bottom.
func nativeIslandPlace(handle uintptr, x, top, width, height, screenHeight int) {
	if handle == 0 || !loadObjc() {
		return
	}
	msgSendVoidPoint(handle, nsSelector("setFrameOrigin:"),
		float64(x), float64(screenHeight-top-height))
}

// nativeMouse is where the pointer is, measured from the top-left of the
// main screen as the island's placement is. The island asks it because a
// window that grows under a still pointer sends no move that would keep the
// toolkit's hover chain: the pointer is over the notch, and the panel must
// stay open.
func nativeMouse() (x, yFromTop float64, ok bool) {
	if !loadObjc() {
		return 0, 0, false
	}
	p := msgSendPoint(objcGetClass(objcCString("NSEvent")), nsSelector("mouseLocation"))
	screen := msgSendID(objcGetClass(objcCString("NSScreen")), nsSelector("mainScreen"))
	frame := msgSendRect(screen, nsSelector("frame"))
	return p.X, frame.Y + frame.H - p.Y, true
}
