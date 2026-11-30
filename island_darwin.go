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
	return true
}

func nsSelector(name string) uintptr {
	return objcSel(objcCString(name))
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

// nativeIslandPlace keeps the window's top edge at top (from the top of the
// screen), because AppKit measures a window's origin from the bottom.
func nativeIslandPlace(handle uintptr, x, top, width, height, screenHeight int) {
	if handle == 0 || !loadObjc() {
		return
	}
	msgSendVoidPoint(handle, nsSelector("setFrameOrigin:"),
		float64(x), float64(screenHeight-top-height))
}
