package vt

// RGB is a color.
type RGB struct{ R, G, B uint8 }

// Scrollbar describes the rows of the screen and its scrollback.
type Scrollbar struct {
	Total, Offset, Len uint64
}

// RowID identifies a row across updates.
type RowID struct{ bits [2]uint64 }

// GridRef references a terminal cell.
type GridRef struct {
	row int // absolute row
	col int
}

// Selection is two cells of the terminal, inclusive.
type Selection struct {
	start, end GridRef
	rectangle  bool
}

// Ends returns the cells a selection starts and ends at.
func (s *Selection) Ends() (start, end *GridRef) { return &s.start, &s.end }

// TermColors are a terminal's colors.
type TermColors struct {
	Foreground, Background, Cursor          RGB
	HasForeground, HasBackground, HasCursor bool
	Palette                                 [256]RGB
}

// CursorStyle is the shape of the cursor.
type CursorStyle int32

const (
	CursorBar CursorStyle = iota
	CursorBlock
	CursorUnderline
	CursorBlockHollow
)

// Mode is a DEC private mode, or an ANSI one with bit 15.
type Mode uint16

const (
	ModeCursorKeys     Mode = 1
	ModeCursorVisible  Mode = 25
	ModeFocusEvent     Mode = 1004
	ModeAltScroll      Mode = 1007
	ModeBracketedPaste Mode = 2004
	ModePasteEvents    Mode = 5522
	ModeSyncOutput     Mode = 2026
	ModeGraphemes      Mode = 2027
	ModeColorScheme    Mode = 2031
)

// RowPrompt is how a row belongs to a shell's prompt (OSC 133).
type RowPrompt int32

const (
	NoPrompt RowPrompt = iota
	PromptStart
	PromptContinuation
)

// Wide is how wide a cell's character is.
type Wide uint8

const (
	Narrow Wide = iota
	WideChar
	SpacerTail
	SpacerHead
)

// Cell is a cell of a row.
type Cell struct {
	Codepoint     rune
	Grapheme      bool
	Style         uint16
	Wide          Wide
	Hyperlink     bool
	Background    RGB
	HasBackground bool
	Palette       bool
}

// Color is a style color: none, palette index, or RGB.
type Color struct {
	Kind  uint8
	Index uint8
	RGB   RGB
}

// Underline styles.
const (
	UnderlineNone = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// Style is how a cell's text shows.
type Style struct {
	FG, BG, UnderlineColor                                                  Color
	Bold, Italic, Faint, Blink, Inverse, Invisible, Strikethrough, Overline bool
	Underline                                                               int
}

// Colors are the colors of a frame.
type Colors struct {
	Background, Foreground RGB
	Cursor                 RGB
	HasCursor              bool
	Palette                [256]RGB
}

// Cursor is the cursor of a frame.
type Cursor struct {
	InView                      bool
	X, Y                        int
	WideTail                    bool
	Visible, Blinking, Password bool
	Style                       CursorStyle
}

// Dirty is how much of a frame changed.
type Dirty int32

const (
	Clean Dirty = iota
	Partial
	Full
)

// Key is a key by its place on the keyboard.
type Key int32

const (
	KeyUnidentified Key = iota
	KeyBackquote
	KeyBackslash
	KeyBracketLeft
	KeyBracketRight
	KeyComma
	KeyDigit0
	KeyDigit1
	KeyDigit2
	KeyDigit3
	KeyDigit4
	KeyDigit5
	KeyDigit6
	KeyDigit7
	KeyDigit8
	KeyDigit9
	KeyEqual
	KeyIntlBackslash
	KeyIntlRo
	KeyIntlYen
	KeyA
	KeyB
	KeyC
	KeyD
	KeyE
	KeyF
	KeyG
	KeyH
	KeyI
	KeyJ
	KeyK
	KeyL
	KeyM
	KeyN
	KeyO
	KeyP
	KeyQ
	KeyR
	KeyS
	KeyT
	KeyU
	KeyV
	KeyW
	KeyX
	KeyY
	KeyZ
	KeyMinus
	KeyPeriod
	KeyQuote
	KeySemicolon
	KeySlash
	KeyAltLeft
	KeyAltRight
	KeyBackspace
	KeyCapsLock
	KeyContextMenu
	KeyControlLeft
	KeyControlRight
	KeyEnter
	KeyMetaLeft
	KeyMetaRight
	KeyShiftLeft
	KeyShiftRight
	KeySpace
	KeyTab
	KeyConvert
	KeyKanaMode
	KeyNonConvert
	KeyDelete
	KeyEnd
	KeyHelp
	KeyHome
	KeyInsert
	KeyPageDown
	KeyPageUp
	KeyArrowDown
	KeyArrowLeft
	KeyArrowRight
	KeyArrowUp
)

const (
	KeyEscape Key = KeyArrowUp + 1 + 41 + iota
	KeyF1
)

// Mods are modifier keys.
type Mods uint16

const (
	ModShift Mods = 1 << iota
	ModCtrl
	ModAlt
	ModSuper
)

// KeyAction is what happened to a key.
type KeyAction int32

const (
	KeyRelease KeyAction = iota
	KeyPress
	KeyRepeat
)

// KeyEvent is a key to encode for the program.
type KeyEvent struct {
	Action    KeyAction
	Key       Key
	Mods      Mods
	Consumed  Mods
	Text      string
	Unshifted rune
	Composing bool
}

// KeyEncoder encodes keys as the terminal's modes ask.
type KeyEncoder struct {
	term        *Terminal
	optionAsAlt bool
}

// MouseAction is what the pointer did.
type MouseAction int32

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// Mouse buttons.
const (
	ButtonNone   = 0
	ButtonLeft   = 1
	ButtonRight  = 2
	ButtonMiddle = 3
	WheelUp      = 4
	WheelDown    = 5
	WheelLeft    = 6
	WheelRight   = 7
)

// MouseEncoder encodes pointer events.
type MouseEncoder struct {
	term                       *Terminal
	width, height              int
	cellW, cellH, padL, padT   int
	pressed                    bool
}

// Geometry is the grid in pixels, for drags.
type Geometry struct {
	Columns, CellWidth, PadLeft, Height int
}

// Gesture turns pointer gestures into selections.
type Gesture struct {
	interval   uint64
	distance   float64
	term       *Terminal
	press      GridRef
	focus      GridRef
	pressX     float64
	pressY     float64
	pressNS    uint64
	clicks     int
	rect       bool
	word       bool
	line       bool
	dragged    bool
	autoscroll int
}

// Search searches a terminal.
type Search struct {
	t        *Terminal
	text     string
	matches  []searchMatch
	selected int
	hasSel   bool
	status   SearchStatus
}

type searchMatch struct {
	absRow, endRow int
	start, end uint64
}

// SearchStatus is how far a search went.
type SearchStatus int32

const (
	SearchRunning SearchStatus = iota
	SearchFeedRequired
	SearchComplete
)

// ImageFormat is how an image's pixels are laid out.
type ImageFormat int32

const (
	ImageRGB       ImageFormat = 0
	ImageRGBA      ImageFormat = 1
	ImageGrayAlpha ImageFormat = 3
	ImageGray      ImageFormat = 4
)

// Image is an image of the Kitty graphics protocol.
type Image struct {
	ID            uint32
	Width, Height int
	Format        ImageFormat
	Pixels        []byte
	Generation    uint64
}

// Placement is where a program placed an image.
type Placement struct {
	ImageID, ID                                       uint32
	Virtual                                           bool
	Col, Row                                          int
	Visible                                           bool
	XOffset, YOffset                                  int
	Width, Height                                     int
	Cols, Rows                                        int
	SrcX, SrcY, SrcW, SrcH                            int
	Z                                                 int32
	ParamCols, ParamRows                              int
	ParamSrcX, ParamSrcY, ParamSrcW, ParamSrcH        int
}

// Result is a Ghostty-like result code.
type Result int32

const (
	Success     Result = 0
	OutOfMemory Result = -1
	InvalidValue Result = -2
	OutOfSpace  Result = -3
)

func (r Result) Error() string { return "vt: result " + itoa(int(r)) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Effects are what a terminal asks of its embedder.
type Effects struct {
	WritePTY      func(p []byte)
	Bell          func()
	TitleChanged  func()
	PwdChanged    func()
	RenderHold    func(held bool)
	Clipboard     func(text string, primary bool) bool
	ClipboardRead func(req ClipboardRead) (reply ClipboardReply, answer ClipboardAnswer)
	Size          func() (cols, rows, cellWidth, cellHeight int)
	Dark          func() bool
	Notify        func(title, body string)
	Progress      func(state, progress int)
}

// ClipboardRead is a program's request to read the clipboard.
type ClipboardRead struct {
	Mimes       []string
	List        bool
	Primary     bool
	Granted     bool
	CanRemember bool
}

// ClipboardAnswer is how the ClipboardRead effect answers a program's read.
type ClipboardAnswer int

const (
	ClipboardRefused ClipboardAnswer = iota
	ClipboardAnswered
	ClipboardDeferred
)

// ClipboardReply answers a ClipboardRead.
type ClipboardReply struct {
	Contents  map[string][]byte
	Available []string
	Deferred  *DeferredClipboardRead
}
