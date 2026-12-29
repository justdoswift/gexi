package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The app's dialogs share one frame: Liquid Glass in the chrome's own
// palette, a heading, the form, and a footer rule with the actions at its
// right edge. The members of the panel take their controls from the chrome
// rather than the toolkit's default blue, so a dialog about a warm terminal
// theme does not arrive in system gray.

type dialogActionKind int

const (
	dialogQuiet dialogActionKind = iota
	dialogPrimary
	dialogDanger
)

type dialogAction struct {
	label string
	kind  dialogActionKind
	run   func()
	// auto gives the button the keyboard as the dialog opens, so Return
	// answers what the dialog asks. A form's field takes it instead, and a
	// destructive alert leaves it on Cancel.
	auto bool
}

// alpha returns c at the given opacity.
func alpha(c s.Color, a float32) s.Color {
	return s.RGBA(c.R, c.G, c.B, a)
}

// systemDanger is the red a destructive control wears: the system's own, not
// the terminal theme's ANSI red.
//
// A theme's red is chosen to sit on that theme's background as text, so it
// comes out a muted brick (#a84b3a on Claude Light) that reads as a warning
// line in a diff. A button is not a line of text: macOS paints its
// destructive controls in system red, and a brick pill beside a blue one
// looks like a third-party widget rather than part of the sheet.
func systemDanger(tk tokens) s.Color {
	if tk.Dark {
		return s.RGB(0xff, 0x45, 0x3a) // systemRed, dark appearance
	}
	return s.RGB(0xff, 0x3b, 0x30) // systemRed, light appearance
}

// dialogTheme is the palette the toolkit's controls (fields, check boxes,
// focus rings) take in a dialog: the chrome's text over glass, with the
// accent turned over, since the rest of the chrome is monochrome too. Its
// background is transparent so the glass shows through the theme wrapper.
func dialogTheme(tk tokens) *ui.Theme {
	t := ui.LightTheme()
	if tk.Dark {
		t = ui.DarkTheme()
	}
	t.Background = s.Transparent
	// The surfaces stay opaque: with Reduce Transparency the glass draws
	// the theme's Surface as itself, and a see-through one would leave the
	// dialog over the dimmed window.
	t.Surface = tk.Background
	t.SurfaceHover = tk.Background.MixOklab(tk.Foreground, 0.06)
	t.SurfacePressed = tk.Background.MixOklab(tk.Foreground, 0.1)
	t.Border = tk.Foreground.Alpha(0.22)
	t.Text = tk.Foreground
	t.TextMuted = tk.MutedForeground
	t.Accent = tk.Foreground
	t.AccentHover = tk.Foreground
	t.AccentPressed = tk.Foreground
	t.AccentText = tk.Background
	t.Danger = systemDanger(tk)
	t.Warning = tk.Waiting
	t.Success = tk.Working
	t.Selection = alpha(tk.Foreground, 0.28)
	t.Focus = alpha(tk.Foreground, 0.45)
	t.Inverse = tk.Foreground
	t.InverseText = tk.Background
	t.Scrollbar = alpha(tk.Foreground, 0.3)
	t.Radius = chromeRadius
	t.Spacing = 4
	t.FontSize = 13
	return t
}

// dialogGlass is the material the panel is made of. It is the system's own
// glass, the same NSGlassEffectView a notification banner is: a dialog is the
// largest small surface the app draws, and an opaque paper with a hairline
// round it was what made it read as a white board laid over the work.
//
// The tint stays light. The system's material already frosts and tones what
// is behind it, so a dense tint on top would only make it opaque again, which
// is what the panel was before.
func dialogGlass(tk tokens) glass.Glass {
	density := float32(0.55)
	if tk.Dark {
		density = 0.62
	}
	// The system's own material, as a notification banner is, and the same one
	// the menu wears. The shader frosts at a control's density, which over a
	// light page comes out a flat grey board; the system's material samples
	// what is under the window and keeps its body.
	//
	// The tint is the theme's own paper, warmed: glassTint derives it, so a
	// warm theme keeps its warmth instead of being overruled by a fixed value.
	return glass.Glass{
		Native:  true,
		Tint:    glassTint(tk).Alpha(density),
		Clarity: 0,
	}
}

// dialogFrame draws the panel every dialog shares: Liquid Glass over the
// dimmed window, so whatever it covers shows through, frosted and lit at the
// rim. build adds the heading, the form, and the footer to a column that
// fills the panel. Escape and a press outside close the dialog through
// *open.
func (w *workspace) dialogFrame(tk tokens, open *bool, width float32, build func()) {
	// The panel is one sheet of the system's material, not a sheet laid on
	// another: the glass is the panel's own surface, shaped by its radius,
	// so the rim the system lights is the panel's only edge. A material on
	// a box larger than the panel puts a second rim outside it — the
	// system's glass view is placed under the window at the box's size,
	// and the panel's clip cannot cut it — which is what drew a border
	// round a border.
	shade := s.RGBA(0, 0, 0, 0.24)
	if !tk.Dark {
		shade = s.RGBA(0, 0, 0, 0.12)
	}
	shadow := alpha(s.RGB(0, 0, 0), 0.5)
	if !tk.Dark {
		shadow = alpha(s.RGB(0, 0, 0), 0.18)
	}
	ui.DialogBase(w.dialogOpen(open), func(back, panel ui.Element) {
		// The window dims as the panel arrives and clears as it leaves, so a
		// dialog reads as a layer coming over the work, not as a full-screen
		// flip. The panel itself rises a hair and settles from just under
		// full size, the way a sheet of glass would be set down.
		back.Style(s.Background(shade))
		panel.Style(
			s.Width(width), s.Overflow(s.Clip), s.Gap(0), s.Padding(0), s.Radius(22),
			s.Shadow(s.BoxShadow{Y: 40, Blur: 100, Color: shadow}),
			ui.Animate(&ui.Transition{
				Animation:    ui.Animation{Duration: dialogMotion, Ease: ui.EaseOut},
				ExitDuration: dialogExitMotion,
				Pose:         true,
				Colors:       true,
				Shadow:       true,
			}),
			s.Enter(s.Y(6), s.Scale(0.97)),
			s.Exit(s.Y(4), s.Scale(0.985)),
		).Material(dialogGlass(tk)).Children(func() {
			ui.Themed(dialogTheme(tk)).Style(s.Width(s.Fill)).Children(build)
		})
	})
}

// dialogHeading is the title that every dialog opens with, and the one line
// of explanation that belongs with it.
func dialogHeading(tk tokens, title, hint string) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(24, 24, 18, 24), s.Gap(7)).Children(func() {
		ui.Text(title).Style(s.FontSize(16), s.FontWeight(600), s.TextColor(tk.Foreground))
		if hint != "" {
			ui.Text(hint).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.Width(0), s.MinWidth(s.Percent(
				100)))
		}
	})
}

// dialogBody is the form between the heading and the footer.
func dialogBody(build func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 24, 22, 24), s.Gap(10)).Children(build)
}

// dialogMessage writes the paragraphs of an alert's message.
func dialogMessage(tk tokens, message string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		for _, para := range strings.Split(message, "\n\n") {
			if para == "" {
				continue
			}
			ui.Text(para).Style(s.FontSize(13), s.LineHeight(1.45), s.TextColor(tk.MutedForeground), s.Width(0), s.MinWidth(s.Percent(
				100)))
		}
	})
}

// dialogWarning is one consequence that costs files, marked with a danger
// dot so it reads apart from the explanation above it.
func dialogWarning(tk tokens, message string) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Margin(5, 0, 0, 0), s.Background(systemDanger(tk)))
		ui.Text(message).Style(s.FontSize(12.5), s.TextColor(systemDanger(tk)), s.Grow(1))
	})
}

// dialogInput is a text field on the glass: a faint well whose border takes
// the text colour when it has the focus.
func (w *workspace) dialogInput(tk tokens, value *string, placeholder string) *ui.TextInputElement {
	in := ui.TextInput(w.field(value))
	in.Placeholder(placeholder)
	in.Style(s.Height(34), s.FontSize(13), s.Padding(0, 10), s.Radius(chromeRadius), s.Background(tk.Foreground.Alpha(0.06)), s.BorderWidth(1), s.BorderColor(tk.Foreground.Alpha(0.12)), s.PlaceholderColor(tk.MutedForeground))
	in.FocusRingColor(alpha(tk.Foreground, 0.35))
	return in
}

// dialogLabel names a field in the muted text above it.
func dialogLabel(tk tokens, label string) {
	ui.Text(label).Style(s.FontSize(12), s.TextColor(tk.MutedForeground))
}

// dialogError is the line a form shows when its last answer did not work.
// It drops in under the field and fades away when the next try clears it, so
// a failed attempt does not push the footer down and back in one frame.
func dialogError(tk tokens, message string) {
	if message == "" {
		return
	}
	ui.Text(message).Style(s.FontSize(12), s.TextColor(systemDanger(tk)), s.Width(0), s.MinWidth(s.Percent(100)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Pose: true}),
		s.Enter(s.Y(-2)), s.Exit(s.Y(-2)))
}

// dialogFooter is the rule and the actions at the bottom of a dialog. The
// quiet actions come first, and the one the dialog exists for last, where
// the eye and the Return key expect it.
func dialogFooter(tk tokens, actions ...dialogAction) {
	// A dialog carries one filled button. Where a primary action is among
	// them, a destructive one is the way out of that action rather than the
	// point of the dialog, and steps back to the quiet glass: two saturated
	// pills side by side leave the eye to guess which one Return takes.
	demoteDanger := false
	for _, a := range actions {
		if a.kind == dialogPrimary {
			demoteDanger = true
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Padding(0, 18), s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
		// The rule fades out toward the corners, so it reads as a fold in
		// the glass rather than a line drawn across it.
		ui.Box().Style(s.Position(s.Absolute), s.Left(18), s.Right(18), s.Top(0), s.Height(1), ui.GradientFill(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
			{Color: s.Transparent, At: 0},
			{Color: tk.Foreground.Alpha(0.14), At: 0.5},
			{Color: s.Transparent, At: 1},
		}})).IgnoreInput(true)

		for _, a := range actions {
			dialogButton(tk, a, demoteDanger)
		}
	})
}

// dialogButton is one action in the footer: quiet for Cancel and the like,
// the accent for the action that carries the dialog, and the danger colour
// for one that throws work away.
//
// These are flat fills, not glass. The panel behind them is already the
// system's material, and a glass button on top of it samples the hole that
// material paints: a shader's frost has nothing under it but transparency,
// which comes out a flat grey board. A control on a sheet of glass is a
// control, not a second sheet.
func dialogButton(tk tokens, a dialogAction, demoteDanger bool) {
	c := ui.Current()
	kind := a.kind
	if kind == dialogDanger && demoteDanger {
		kind = dialogQuiet
	}
	// The accent is the one macOS reports, not the terminal theme's cursor
	// colour: a dialog's default button is the system's blue on a Mac set to
	// blue, as a menu's chosen row is.
	// Read once as the dialog is made: a system accent change while it is
	// open is rare, and it closes on its answer.
	accent := ui.Untrack(func() s.Color { return c.Preferences().Accent })
	if accent.A == 0 {
		accent = tk.SystemAccent
	}
	base := s.Of(s.Height(32), s.Padding(0, 16), s.Radius(16), s.Cursor(s.CursorPointer),
		s.TextColor(tk.Foreground),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}))
	var hover s.Attr
	switch kind {
	case dialogPrimary:
		base = s.Of(base, s.Background(accent), s.TextColor(s.RGB(255, 255, 255)))
		hover = s.Of(s.Background(accent.MixOklab(s.RGB(255, 255, 255), 0.14)), s.TextColor(s.RGB(255, 255, 255)))
	case dialogDanger:
		red := systemDanger(tk)
		base = s.Of(base, s.Background(red), s.TextColor(s.RGB(255, 255, 255)))
		hover = s.Of(s.Background(red.MixOklab(s.RGB(255, 255, 255), 0.14)), s.TextColor(s.RGB(255, 255, 255)))
	default:
		// A demoted destructive action keeps the danger colour on its
		// words: still legible as the one that costs something, without
		// competing with the default.
		text := tk.Foreground
		if a.kind == dialogDanger {
			text = systemDanger(tk)
		}
		// The quiet button is the panel's own paper, a step darker under
		// the pointer: a filled control, not a wash that vanishes into the
		// glass behind it.
		base = s.Of(base, s.Background(tk.Foreground.Alpha(0.07)), s.TextColor(text), s.BorderWidth(1), s.BorderColor(tk.Foreground.Alpha(0.12)))
		hover = s.Of(s.Background(tk.Foreground.Alpha(0.12)), s.TextColor(text))
	}
	b := ui.Button("").Label(a.label).Style(base, s.Hover(hover)).OnClick(a.run).
		Children(func() {
			ui.Text(a.label).Style(s.FontSize(12.5), s.FontWeight(500))
		})
	if a.auto {
		b = b.AutoFocus()
	}
	// The press is the same on every kind: the fill says what the button
	// does, the shrink says the click landed.
	pressFeedback(b)
}
