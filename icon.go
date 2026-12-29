package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Chrome glyphs are alpha masks tinted at use, so one asset serves both
// themes. scripts/render-icons.swift draws them from Apple's SF Symbols;
// this branch swaps in IconMCP's outlines, rendered by
// scripts/render-iconmcp.mjs from the definitions in icons/iconmcp.json.
//
//go:embed icons/*.png
var iconFiles embed.FS

// Agent marks are the vendors' filled logos, not stroke icons: the pane can
// then show which agent runs there instead of a generic terminal glyph.
type logoMark struct {
	viewBox string
	body    string
}

var logoMarks = map[string]logoMark{
	// Provider marks shown by the Sweet App's model selector. OpenCode's
	// square prompt mark, Ollama's llama head and Vercel's triangle come from
	// Simple Icons' 24×24 outlines; OpenKodo's mark is its favicon, cream
	// strokes and the orange dot, drawn in its own colours.
	"opencode":    {"0 0 24 24", `<path d="M22 24H2V0h20zM17 4.8H7v14.4h10z"/>`},
	"vercel":      {"0 0 24 24", `<path d="m12 1.608 12 20.784H0Z"/>`},
	"deepseek":    {"0 0 64 64", `<path d="M9 33c0-11 9-19 20-19 9 0 15 4 18 10l7-5c2-1 3 1 2 3l-4 6c1 2 1 4 1 6 0 13-10 21-23 21S9 46 9 33z" fill="none" stroke="#4D6BFE" stroke-width="4" stroke-linejoin="round"/><circle cx="25" cy="29" r="3" fill="#4D6BFE"/><path d="M34 44c4-2 7-5 8-9" fill="none" stroke="#4D6BFE" stroke-width="3" stroke-linecap="round"/>`},
	"commandcode": {"0 0 64 64", `<path d="M16 20l12 12-12 12" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/><path d="M34 44h14" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round"/>`},
	"openkodo":    {"0 0 64 64", `<path d="M18 16v32M18 33l18-17M18 33l20 15" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/><circle cx="47" cy="17" r="5" fill="#FF6A3D"/>`},
	"ollama":      {"0 0 24 24", `<path d="M16.361 10.26a.894.894 0 0 0-.558.47l-.072.148.001.207c0 .193.004.217.059.353.076.193.152.312.291.448.24.238.51.3.872.205a.86.86 0 0 0 .517-.436.752.752 0 0 0 .08-.498c-.064-.453-.33-.782-.724-.897a1.06 1.06 0 0 0-.466 0zm-9.203.005c-.305.096-.533.32-.65.639a1.187 1.187 0 0 0-.06.52c.057.309.31.59.598.667.362.095.632.033.872-.205.14-.136.215-.255.291-.448.055-.136.059-.16.059-.353l.001-.207-.072-.148a.894.894 0 0 0-.565-.472 1.02 1.02 0 0 0-.474.007Zm4.184 2c-.131.071-.223.25-.195.383.031.143.157.288.353.407.105.063.112.072.117.136.004.038-.01.146-.029.243-.02.094-.036.194-.036.222.002.074.07.195.143.253.064.052.076.054.255.059.164.005.198.001.264-.03.169-.082.212-.234.15-.525-.052-.243-.042-.28.087-.355.137-.08.281-.219.324-.314a.365.365 0 0 0-.175-.48.394.394 0 0 0-.181-.033c-.126 0-.207.03-.355.124l-.085.053-.053-.032c-.219-.13-.259-.145-.391-.143a.396.396 0 0 0-.193.032zm.39-2.195c-.373.036-.475.05-.654.086-.291.06-.68.195-.951.328-.94.46-1.589 1.226-1.787 2.114-.04.176-.045.234-.045.53 0 .294.005.357.043.524.264 1.16 1.332 2.017 2.714 2.173.3.033 1.596.033 1.896 0 1.11-.125 2.064-.727 2.493-1.571.114-.226.169-.372.22-.602.039-.167.044-.23.044-.523 0-.297-.005-.355-.045-.531-.288-1.29-1.539-2.304-3.072-2.497a6.873 6.873 0 0 0-.855-.031zm.645.937a3.283 3.283 0 0 1 1.44.514c.223.148.537.458.671.662.166.251.26.508.303.82.02.143.01.251-.043.482-.08.345-.332.705-.672.957a3.115 3.115 0 0 1-.689.348c-.382.122-.632.144-1.525.138-.582-.006-.686-.01-.853-.042-.57-.107-1.022-.334-1.35-.68-.264-.28-.385-.535-.45-.946-.03-.192.025-.509.137-.776.136-.326.488-.73.836-.963.403-.269.934-.46 1.422-.512.187-.02.586-.02.773-.002zm-5.503-11a1.653 1.653 0 0 0-.683.298C5.617.74 5.173 1.666 4.985 2.819c-.07.436-.119 1.04-.119 1.503 0 .544.064 1.24.155 1.721.02.107.031.202.023.208a8.12 8.12 0 0 1-.187.152 5.324 5.324 0 0 0-.949 1.02 5.49 5.49 0 0 0-.94 2.339 6.625 6.625 0 0 0-.023 1.357c.091.78.325 1.438.727 2.04l.13.195-.037.064c-.269.452-.498 1.105-.605 1.732-.084.496-.095.629-.095 1.294 0 .67.009.803.088 1.266.095.555.288 1.143.503 1.534.071.128.243.393.264.407.007.003-.014.067-.046.141a7.405 7.405 0 0 0-.548 1.873c-.062.417-.071.552-.071.991 0 .56.031.832.148 1.279L3.42 24h1.478l-.05-.091c-.297-.552-.325-1.575-.068-2.597.117-.472.25-.819.498-1.296l.148-.29v-.177c0-.165-.003-.184-.057-.293a.915.915 0 0 0-.194-.25 1.74 1.74 0 0 1-.385-.543c-.424-.92-.506-2.286-.208-3.451.124-.486.329-.918.544-1.154a.787.787 0 0 0 .223-.531c0-.195-.07-.355-.224-.522a3.136 3.136 0 0 1-.817-1.729c-.14-.96.114-2.005.69-2.834.563-.814 1.353-1.336 2.237-1.475.199-.033.57-.028.776.01.226.04.367.028.512-.041.179-.085.268-.19.374-.431.093-.215.165-.333.36-.576.234-.29.46-.489.822-.729.413-.27.884-.467 1.352-.561.17-.035.25-.04.569-.04.319 0 .398.005.569.04a4.07 4.07 0 0 1 1.914.997c.117.109.398.457.488.602.034.057.095.177.132.267.105.241.195.346.374.43.14.068.286.082.503.045.343-.058.607-.053.943.016 1.144.23 2.14 1.173 2.581 2.437.385 1.108.276 2.267-.296 3.153-.097.15-.193.27-.333.419-.301.322-.301.722-.001 1.053.493.539.801 1.866.708 3.036-.062.772-.26 1.463-.533 1.854a2.096 2.096 0 0 1-.224.258.916.916 0 0 0-.194.25c-.054.109-.057.128-.057.293v.178l.148.29c.248.476.38.823.498 1.295.253 1.008.231 2.01-.059 2.581a.845.845 0 0 0-.044.098c0 .006.329.009.732.009h.73l.02-.074.036-.134c.019-.076.057-.3.088-.516.029-.217.029-1.016 0-1.258-.11-.875-.295-1.57-.597-2.226-.032-.074-.053-.138-.046-.141.008-.005.057-.074.108-.152.376-.569.607-1.284.724-2.228.031-.26.031-1.378 0-1.628-.083-.645-.182-1.082-.348-1.525a6.083 6.083 0 0 0-.329-.7l-.038-.064.131-.194c.402-.604.636-1.262.727-2.04a6.625 6.625 0 0 0-.024-1.358 5.512 5.512 0 0 0-.939-2.339 5.325 5.325 0 0 0-.95-1.02 8.097 8.097 0 0 1-.186-.152.692.692 0 0 1 .023-.208c.208-1.087.201-2.443-.017-3.503-.19-.924-.535-1.658-.98-2.082-.354-.338-.716-.482-1.15-.455-.996.059-1.8 1.205-2.116 3.01a6.805 6.805 0 0 0-.097.726c0 .036-.007.066-.015.066a.96.96 0 0 1-.149-.078A4.857 4.857 0 0 0 12 3.03c-.832 0-1.687.243-2.456.698a.958.958 0 0 1-.148.078c-.008 0-.015-.03-.015-.066a6.71 6.71 0 0 0-.097-.725C8.997 1.392 8.337.319 7.46.048a2.096 2.096 0 0 0-.585-.041Zm.293 1.402c.248.197.523.759.682 1.388.03.113.06.244.069.292.007.047.026.152.041.233.067.365.098.76.102 1.24l.002.475-.12.175-.118.178h-.278c-.324 0-.646.041-.954.124l-.238.06c-.033.007-.038-.003-.057-.144a8.438 8.438 0 0 1 .016-2.323c.124-.788.413-1.501.696-1.711.067-.05.079-.049.157.013zm9.825-.012c.17.126.358.46.498.888.28.854.36 2.028.212 3.145-.019.14-.024.151-.057.144l-.238-.06a3.693 3.693 0 0 0-.954-.124h-.278l-.119-.178-.119-.175.002-.474c.004-.669.066-1.19.214-1.772.157-.623.434-1.185.68-1.382.078-.062.09-.063.159-.012z"/>`},
}

// logoSource draws a brand mark as a filled path. Unlike iconSource it has
// no stroke, so the logo's own shape carries the weight.
func logoSource(name, color string) ui.ImageSource {
	key := "logo:" + name + "|" + color
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	mark, ok := logoMarks[name]
	if !ok {
		return nil
	}
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="%s">%s</svg>`,
		mark.viewBox, color, mark.body,
	)
	src, err := ui.DecodeImage([]byte(svg))
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// agentLogoSource picks an agent's mark and its colour, fitted to the box it
// is drawn in. Vendors pad their marks by different amounts in their own
// viewBoxes, so the mark is centred on its ink and scaled to one target: a
// full-bleed square and a thin glyph then read as the same size in a row.
func agentLogoSource(kind agentKind, tk tokens) ui.ImageSource {
	_ = tk
	if kind != agentSweet && kind != agentSweetBolt {
		return nil
	}
	if v, ok := iconCache.Load("brand:sweet"); ok {
		return v.(ui.ImageSource)
	}
	raw, err := iconFiles.ReadFile("icons/sweet.png")
	if err != nil {
		return nil
	}
	src, err := ui.DecodeImage(raw)
	if err != nil {
		return nil
	}
	iconCache.Store("brand:sweet", src)
	return src
}

// menuIconCache keeps the menu's images, which mygo makes once and shares
// across the menus that show them: an agent's mark, and the terminal glyph.
var menuIconCache sync.Map // "agent:claude", "terminal" -> *mygo.MenuIcon

// agentMenuIcon is the mark a new-session menu item shows for an agent. The
// vendors' marks keep their own colours; a monochrome mark is a template, so
// it follows the menu's text colour in a light or dark menu.
func agentMenuIcon(kind agentKind) *mygo.MenuIcon {
	if kind != agentSweet && kind != agentSweetBolt {
		return nil
	}
	key := "agent:sweet"
	if v, ok := menuIconCache.Load(key); ok {
		return v.(*mygo.MenuIcon)
	}
	raw, err := iconFiles.ReadFile("icons/sweet.png")
	if err != nil {
		return nil
	}
	icon, err := mygo.NewMenuIcon(raw, false)
	if err != nil {
		return nil
	}
	menuIconCache.Store(key, icon)
	return icon
}

// terminalMenuIcon is the terminal glyph beside the menu's default item,
// drawn as a template so it takes the menu's own text colour.
func terminalMenuIcon() *mygo.MenuIcon {
	if v, ok := menuIconCache.Load("terminal"); ok {
		return v.(*mygo.MenuIcon)
	}
	raw, err := iconFiles.ReadFile("icons/terminal.png")
	if err != nil {
		return nil
	}
	icon, err := mygo.NewMenuIcon(raw, true)
	if err != nil {
		return nil
	}
	menuIconCache.Store("terminal", icon)
	return icon
}

var iconCache sync.Map // "name|color" -> ui.ImageSource

func iconSource(name, tint string) ui.ImageSource {
	key := name + "|" + tint
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	raw, err := iconFiles.ReadFile("icons/" + name + ".png")
	if err != nil {
		return nil
	}
	mask, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	r, g, b := hexColor(tint)
	bounds := mask.Bounds()
	tinted := image.NewNRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, a := mask.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			tinted.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: uint8(a >> 8)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, tinted); err != nil {
		return nil
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// hexColor parses the "#rrggbb" colour iconSource is given.
func hexColor(s string) (r, g, b uint8) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v)
}

func colorHex(c style.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// sidebarMaterial mirrors the user's choice to draw the sidebar in the
// system's material. It starts off: the sidebar then takes the canvas's
// colour, so one surface wraps the panes. loadSettings and the switch in
// Settings keep it current.
var sidebarMaterial bool

// liquid reports whether the window leaves the sidebar's surface bare for the
// system's material: the setting and a window the system gives a material to.
// Off, the sidebar and the canvas paint the theme's own colours.
func liquid() bool {
	c := ui.Current()
	return sidebarMaterial && ui.Untrack(func() bool { return c.Vibrancy().Get() })
}

// image shows a source picked as the view is made: 1.0's Image takes a
// concrete bitmap or SVG, not the interface a lookup returns, so it is
// handed over through the function it follows.
func imageOf(src ui.ImageSource) *ui.ImageElement {
	return ui.Image(func() ui.ImageSource { return src })
}

// controlWash paints el with the theme's own ink: a hovered button, the
// search field or the selected row reads as the theme's wash on the sidebar's
// material. It is not a second glass view: a tinted glass there samples the
// already-frozen window and its regular style lightens whatever it sits on,
// so in light mode the wash vanishes into the material and in dark mode it
// lifts into a flat, desaturated grey. wash is how much ink: a hover is
// 0.045, a selection 0.09. Where the sidebar is painted, fallback fills it as
// before.
func controlWash(el ui.Element, tk tokens, wash float32, fallback style.Color) ui.Element {
	if !liquid() {
		return el.Style(style.Background(fallback))
	}
	return el.Style(style.Background(tk.Foreground.Alpha(wash)))
}

// pressScale is how far a control shrinks while the pointer holds it down:
// enough to feel the press, not enough to read as a bounce. The same value
// the button in a dialog takes, so the whole app answers a press alike.
const pressScale float32 = 0.97

// pressFeedback makes a control answer the press that is holding it down.
// A hover says the pointer found the control; a press says the click landed,
// and without it a button that acts on release reads as though nothing
// happened between the press and the result. The scale is a drawn transform,
// so the row it sits in keeps its size and its neighbours do not move.
func pressFeedback(el ui.Element) ui.Element {
	return el.Style(style.Pressed(style.Scale(pressScale)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}, Pose: true}))
}

// hoverWash is what a control takes under the pointer. On the glass chrome it
// is the system's own material, as a notification banner is: it frosts what
// is behind it and lights its own rim, instead of being a flat wash of ink
// that reads as a grey block laid on the surface. The material cannot be
// animated the way a colour can, so it is always there and its opacity is
// what eases: at rest it is fully transparent, and the pointer brings it in.
//
// With the glass chrome off it is the ink wash the app had before, so the
// switch still turns the whole look over at once.
func hoverWash(el ui.Element, tk tokens) ui.Element {
	// A native glass cannot be a state attribute: the style only paints a
	// colour, so a control under the pointer takes the ink wash on every
	// surface. It is the same tint the wash had under the material.
	return el.Style(
		style.Background(style.Transparent),
		style.Hover(style.Background(hoverInk(tk))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
	)
}

// hoverInk is the colour hoverWash settles on for this surface.
func hoverInk(tk tokens) style.Color {
	if !glassChrome() {
		// The old flat hover: a quiet step of the control surface, not the
		// ink wash the glass chrome uses.
		return tk.Active
	}
	if !liquid() {
		return tk.Foreground.Alpha(0.05)
	}
	return tk.Foreground.Alpha(0.08)
}

// iconButton is a 26pt hit area with an SF Symbol and a quiet hover state,
// in place of mygo's default button chrome. A hint, when given, is the
// tooltip the pointer shows over it.
func iconButton(tk tokens, name string, action func(), hint ...string) {
	// TODO(mygo 1.0): iconButtonSized reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	iconButtonSized(tk, name, iconSize, 17, iconOnMaterial, action, hint...)
}

// iconGlass is what a button's hover sits on.
type iconGlass uint8

const (
	// iconOnMaterial is the window's material, as a sidebar's.
	iconOnMaterial iconGlass = iota
	// iconOnCard is a pane card's own surface.
	iconOnCard
	// iconInFrame is a surface the frame paints, as the drawer's.
	iconInFrame
)

// iconButtonOnCard is iconButton over a pane card.
func iconButtonOnCard(tk tokens, name string, action func(), hint ...string) {
	// TODO(mygo 1.0): iconButtonSized reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	iconButtonSized(tk, name, iconSize, 17, iconOnCard, action, hint...)
}

// iconButtonInFrame is iconButton over a surface the frame paints, as the
// drawer's.
func iconButtonInFrame(tk tokens, name string, action func(), hint ...string) {
	// TODO(mygo 1.0): iconButtonSized reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	iconButtonSized(tk, name, iconSize, 17, iconInFrame, action, hint...)
}

// iconButtonSmall is the list-row size: it sits quieter beside 12pt text.
// A hint, when given, is the tooltip the pointer shows over it.
func iconButtonSmall(tk tokens, name string, action func(), hint ...string) {
	// TODO(mygo 1.0): iconButtonSized reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	iconButtonSized(tk, name, iconSmallSize, 15, iconOnMaterial, action, hint...)
}

// iconMenuButton is iconButton that opens a menu. The menu is built when it
// opens, so the host list is read fresh instead of at startup. A hint, when
// given, is the tooltip the pointer shows over it.
func iconMenuButton(tk tokens, name string, build func(m *ui.Menu), hint ...string) ui.Element {
	return iconMenuButtonSized(tk, name, iconSize, 17, build, hint...)
}

// iconMenuButtonSmall is iconMenuButton at the list-row size, beside 12pt
// text: the menu opens from the glyph itself, as the row has no button chrome
// to show.
func iconMenuButtonSmall(tk tokens, name string, build func(m *ui.Menu), hint ...string) ui.Element {
	return iconMenuButtonSized(tk, name, iconSmallSize, 15, build, hint...)
}

func iconMenuButtonSized(tk tokens, name string, size, glyph float32, build func(m *ui.Menu), hint ...string) ui.Element {
	el := ui.Row().Style(style.Width(size), style.Height(size), style.Radius(chromeRadius), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer))
	el = hoverWash(el, tk)
	el = pressFeedback(el)
	if len(hint) > 0 && hint[0] != "" {
		// The glyph is the button's only content, so the hint is also the
		// name assistive technology reads for it.
		el = el.Tooltip(hint[0]).Label(hint[0])
	}
	el.Menu(build).Children(func() {
		if src := iconSource(name, colorHex(tk.MutedForeground)); src != nil {
			// The glyph sits inside the button: the press has to reach the
			// button so its menu opens.
			imageOf(src).Style(style.Width(glyph), style.Height(glyph)).IgnoreInput(true)
		}
	})
	return el
}

func iconButtonSized(tk tokens, name string, size, glyph float32, place iconGlass, action func(), hint ...string) ui.Element {
	el := ui.Row().Style(style.Width(size), style.Height(size), style.Radius(chromeRadius), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer))
	if place != iconOnMaterial {
		// The hairline the hover adds is reserved while it is away, so the
		// glyph does not move as the pointer comes and goes.
		el = el.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
	}
	// Every surface takes the same wash: a card, the drawer's frame and the
	// window's material differ in what shows through, not in how a control
	// answers the pointer. It eases in and out, so the glyph does not flash.
	el = hoverWash(el, tk)
	el = pressFeedback(el)
	// A button, not just a picture: it takes the keyboard focus, Enter and
	// Space press it, and assistive technology reads the hint as its name.
	el = el.OnClick(action).Focusable().Role(ui.RoleButton)
	if len(hint) > 0 && hint[0] != "" {
		el = el.Tooltip(hint[0]).Label(hint[0])
	}
	el.Children(func() {
		if src := iconSource(name, colorHex(tk.MutedForeground)); src != nil {
			// The image is its own hit target: a click on it does not
			// reach the row behind it.
			imageOf(src).Style(style.Width(glyph), style.Height(glyph)).OnClick(action)
		}
	})
	return el
}
