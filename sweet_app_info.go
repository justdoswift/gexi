package main

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"github.com/justdoswift/gexi/locales"
)

// sweetAppAgentLabel is the agent shown in the Sweet App's info popover.
// The Sweet App always drives the Pi-Bolt runtime with Sweet's harness.
func sweetAppAgentLabel() string { return "Sweet-Bolt" }

// sweetAppInfoButton is the small circled i at the composer's bottom-left.
// Clicking it opens a popover with the Sweet version and the agent type.
func (w *workspace) sweetAppInfoButton(tk tokens, a *sweetApp, accent s.Color) {
	label := locales.SweetAppInfo()
	btn := ui.ButtonBase().Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Tooltip(label).Label(label).OnClick(func() {
		open := !a.infoOpenSig.Peek()
		if open {
			a.infoVersion = sweetInstalledVersion()
		}
		a.infoOpenSig.Set(open)
		w.invalidate()
	})
	btn = hoverWash(btn, tk)
	btn = pressFeedback(btn)
	btn.Children(func() {
		ui.Dynamic(func() {
			color := tk.MutedForeground
			if a.infoOpenSig.Get() {
				color = accent
			}
			ring := ui.Box().Style(s.Width(16), s.Height(16), s.Radius(8), s.BorderWidth(1.4), s.BorderColor(color), s.Align(s.Center), s.Justify(s.Center))
			ring.Children(func() {
				ui.Text("i").Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(color), s.SingleLine(true))
			})
		})
	})
	w.sweetAppInfoPopover(tk, a, btn)
}

// sweetAppInfoPopover shows the Sweet version and the active agent above
// the bottom-left info button.
func (w *workspace) sweetAppInfoPopover(tk tokens, a *sweetApp, anchor ui.Element) {
	ui.PopoverBase(anchor, a.infoOpenSig, func(panel ui.Element) {
		panel = panel.Style(s.MinWidth(190), s.Padding(12, 14), s.Radius(12), s.Overflow(s.Clip))
		panel.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				if src := iconSource("sweet", colorHex(tk.Foreground)); src != nil {
					imageOf(src).Style(s.Width(15), s.Height(15)).IgnoreInput(true)
				}
				ui.Text(locales.SweetAppInfoTitle()).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true))
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Foreground.Alpha(0.08)), s.Margin(9, 0, 9, 0))
			version := a.infoVersion
			if version == "" {
				version = "—"
			}
			rows := []struct{ label, value string }{
				{locales.SweetAppInfoVersion(), version},
				{locales.SweetAppInfoAgent(), sweetAppAgentLabel()},
			}
			for i, row := range rows {
				row := row
				el := ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(16))
				if i < len(rows)-1 {
					el = el.Style(s.Margin(0, 0, 7, 0))
				}
				el.Children(func() {
					ui.Text(row.label).Style(s.FontSize(12), s.TextColor(tk.MutedForeground), s.SingleLine(true))
					ui.Spacer()
					ui.Text(row.value).Style(s.FontSize(12), s.TextColor(tk.Foreground), s.SingleLine(true))
				})
			}
		})
		panel = sweetAppSurface(panel, tk).Style(s.BorderWidth(1), s.BorderColor(tk.Foreground.Alpha(0.10)))
	}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 6})
}
