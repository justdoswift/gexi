package vt

import (
	"encoding/binary"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Supported reports whether the platform can load the Blood library.
const Supported = true

var lib struct {
	mu     sync.Mutex
	loaded bool
	err    error
}

var (
	bvEnter          func() int32
	bvLeave          func()
	bvLastTrap       func() int32
	bvLastTrapMsg    func() *byte
	bvNew            func(rows, cols uint64) uint64
	bvFree           func(h uint64)
	bvFeed           func(h uint64, p *byte, n uintptr)
	bvPoll           func(h uint64, out *byte, n uintptr) int64
	bvTakeBell       func(h uint64) uint32
	bvResize         func(h uint64, cols, rows uint64, cw, ch uint32)
	bvReset          func(h uint64)
	bvSize           func(h uint64) uint64
	bvRows           func(h uint64) uint64
	bvCols           func(h uint64) uint64
	bvCursor         func(h uint64, out *byte, n uintptr) int64
	bvTitle          func(h uint64, out *byte, n uintptr) int64
	bvPwd            func(h uint64, out *byte, n uintptr) int64
	bvMode           func(h uint64, m uint16) uint32
	bvSetMode        func(h uint64, m uint16, v bool)
	bvMouseTracking  func(h uint64) uint32
	bvModifyOther    func(h uint64) uint32
	bvAltScreen      func(h uint64) uint32
	bvSetColors      func(h uint64, spec *byte, n uintptr)
	bvSetColorScheme func(h uint64, dark bool)
	bvColors         func(h uint64, defaults uint32, out *byte, n uintptr) int64
	bvRowText        func(h uint64, row uint64, out *byte, n uintptr) int64
	bvRowCells       func(h uint64, row uint64, out *byte, n uintptr) int64
	bvCellRaw        func(h uint64, row, col uint64) uint64
	bvStyleAt        func(h uint64, row, col uint64, out *byte, n uintptr) int64
	bvRowStyles      func(h uint64, row uint64, out *byte, n uintptr) int64
	bvGraphemeAt     func(h uint64, row, col uint64, out *byte, n uintptr) int64
	bvHyperlinkAt    func(h uint64, row, col uint64, out *byte, n uintptr) int64
	bvRowWrapped     func(h uint64, row uint64) uint32
	bvRowID          func(h uint64, row uint64) uint64
	bvRowGen         func(h uint64, row uint64) uint32
	bvRowPrompt      func(h uint64, row uint64) int32
	bvPromptRow      func(h uint64) int64
	bvScrollbackRows func(h uint64) uint64
	bvScrollbar      func(h uint64, out *byte, n uintptr) int64
	bvAtBottom       func(h uint64) uint32
	bvScroll         func(h uint64, tag uint32, arg int64)
	bvClearDirty     func(h uint64)
	bvHasDirty       func(h uint64) uint32
	bvRowDirty       func(h uint64, row uint64) uint32
	bvKittyFlags     func(h uint64) uint32
	bvSetScrollback  func(h uint64, n uint64)
	bvTotalRows      func(h uint64) uint64
	bvViewportOffset func(h uint64) uint64
	bvViewportAbsRow func(h uint64, row uint64) uint64
	bvViewportRowAbs func(h uint64, abs uint64) int64
	bvSetSelection   func(h uint64, ar, ac, fr, fc uint64, rect bool)
	bvClearSelection func(h uint64)
	bvSelectedText   func(h uint64, out *byte, n uintptr) int64
	bvSelectionInfo  func(h uint64, out *byte, n uintptr) int64
	bvSearchAll      func(h uint64, np *byte, nl uintptr, op *byte, ol uintptr) int64
	bvText           func(h uint64, out *byte, n uintptr) int64
	bvVT             func(h uint64, out *byte, n uintptr) int64
	bvEncodeKey      func(h uint64, kind, cp, mods, action uint32, tp *byte, tl uintptr, unshifted, oaa uint32, op *byte, ol uintptr) int64
	bvEncodeMouse    func(h uint64, action uint32, button int32, mods uint32, col, row uint64, px, py uint32, op *byte, ol uintptr) int64
	bvEncodePaste    func(tp *byte, tl uintptr, bracketed bool, op *byte, ol uintptr) int64
	bvEncodeFocus    func(gained bool, op *byte, ol uintptr) int64
	bvPasteSafe      func(tp *byte, tl uintptr) uint32
	bvSetImageLimit  func(h, n uint64)
	bvImageGen       func(h uint64, id uint32) uint64
	bvImageInfo      func(h uint64, id uint32, out *byte, n uintptr) int64
	bvImageData      func(h uint64, id uint32, out *byte, n uintptr) int64
	bvPlacements     func(h uint64, out *byte, n uintptr) int64
)

// Load opens the Blood vtshim dylib and binds its exports.
func Load(path string) error {
	lib.mu.Lock()
	defer lib.mu.Unlock()
	if lib.loaded {
		return nil
	}
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		lib.err = err
		return err
	}
	reg := func(name string, f any) {
		purego.RegisterLibFunc(f, h, name)
	}
	reg("blood_thread_enter", &bvEnter)
	reg("blood_thread_leave", &bvLeave)
	reg("blood_last_trap_code", &bvLastTrap)
	reg("blood_last_trap_msg", &bvLastTrapMsg)
	reg("bv_new", &bvNew)
	reg("bv_free", &bvFree)
	reg("bv_feed", &bvFeed)
	reg("bv_poll", &bvPoll)
	reg("bv_take_bell", &bvTakeBell)
	reg("bv_resize", &bvResize)
	reg("bv_reset", &bvReset)
	reg("bv_size", &bvSize)
	reg("bv_rows", &bvRows)
	reg("bv_cols", &bvCols)
	reg("bv_cursor", &bvCursor)
	reg("bv_title", &bvTitle)
	reg("bv_pwd", &bvPwd)
	reg("bv_mode", &bvMode)
	reg("bv_set_mode", &bvSetMode)
	reg("bv_mouse_tracking", &bvMouseTracking)
	reg("bv_modify_other_keys", &bvModifyOther)
	reg("bv_alt_screen", &bvAltScreen)
	reg("bv_set_colors", &bvSetColors)
	reg("bv_set_color_scheme", &bvSetColorScheme)
	reg("bv_colors", &bvColors)
	reg("bv_row_text", &bvRowText)
	reg("bv_row_cells", &bvRowCells)
	reg("bv_cell_raw", &bvCellRaw)
	reg("bv_style_at", &bvStyleAt)
	reg("bv_row_styles", &bvRowStyles)
	reg("bv_grapheme_at", &bvGraphemeAt)
	reg("bv_hyperlink_at", &bvHyperlinkAt)
	reg("bv_row_wrapped", &bvRowWrapped)
	reg("bv_row_id", &bvRowID)
	reg("bv_row_gen", &bvRowGen)
	reg("bv_row_prompt", &bvRowPrompt)
	reg("bv_prompt_row", &bvPromptRow)
	reg("bv_scrollback_rows", &bvScrollbackRows)
	reg("bv_scrollbar", &bvScrollbar)
	reg("bv_at_bottom", &bvAtBottom)
	reg("bv_scroll", &bvScroll)
	reg("bv_clear_dirty", &bvClearDirty)
	reg("bv_has_dirty", &bvHasDirty)
	reg("bv_row_dirty", &bvRowDirty)
	reg("bv_kitty_flags", &bvKittyFlags)
	reg("bv_set_scrollback", &bvSetScrollback)
	reg("bv_total_rows", &bvTotalRows)
	reg("bv_viewport_offset", &bvViewportOffset)
	reg("bv_viewport_abs_row", &bvViewportAbsRow)
	reg("bv_viewport_row_of_abs", &bvViewportRowAbs)
	reg("bv_set_selection", &bvSetSelection)
	reg("bv_clear_selection", &bvClearSelection)
	reg("bv_selected_text", &bvSelectedText)
	reg("bv_selection_info", &bvSelectionInfo)
	reg("bv_search_all", &bvSearchAll)
	reg("bv_text", &bvText)
	reg("bv_vt", &bvVT)
	reg("bv_encode_key", &bvEncodeKey)
	reg("bv_encode_mouse", &bvEncodeMouse)
	reg("bv_encode_paste", &bvEncodePaste)
	reg("bv_encode_focus", &bvEncodeFocus)
	reg("bv_paste_is_safe", &bvPasteSafe)
	reg("bv_set_image_limit", &bvSetImageLimit)
	reg("bv_image_gen", &bvImageGen)
	reg("bv_image_info", &bvImageInfo)
	reg("bv_image_data", &bvImageData)
	reg("bv_placements", &bvPlacements)
	// Enter the main thread once.
	_ = bvEnter()
	lib.loaded = true
	return nil
}

// Loaded reports whether Load has succeeded.
func Loaded() bool {
	lib.mu.Lock()
	defer lib.mu.Unlock()
	return lib.loaded
}

func enter() {
	if bvEnter != nil {
		_ = bvEnter()
	}
}

func ptrOf(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}

// callString calls a Blood export that follows the negative-needed-length
// convention: a non-negative result is the byte count written, a negative
// one is -(bytes needed).
func callString(fn func(out *byte, n uintptr) int64) string {
	buf := make([]byte, 256)
	for {
		n := fn(ptrOf(buf), uintptr(len(buf)))
		if n >= 0 {
			return string(buf[:n])
		}
		buf = make([]byte, int(-n))
	}
}

func callBytes(fn func(out *byte, n uintptr) int64) []byte {
	buf := make([]byte, 64)
	for {
		n := fn(ptrOf(buf), uintptr(len(buf)))
		if n >= 0 {
			return buf[:n]
		}
		buf = make([]byte, int(-n))
	}
}

func u64le(b []byte, off int) uint64 {
	return binary.LittleEndian.Uint64(b[off:])
}
func u32le(b []byte, off int) uint32 {
	return binary.LittleEndian.Uint32(b[off:])
}
func u16le(b []byte, off int) uint16 {
	return binary.LittleEndian.Uint16(b[off:])
}

var _ = unsafe.Pointer(nil)
var _ = fmt.Sprintf
