package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// sweetAppAgentLabel is the agent shown in the Sweet App's info popover.
// The Sweet App always drives the Pi-Bolt runtime with Sweet's harness.
func sweetAppAgentLabel() string { return "Sweet-Bolt" }

// sweetAppInfoButton is the small circled i at the composer's bottom-left.
// Clicking it opens a popover with the Sweet version and the agent type.
func (w *workspace) sweetAppInfoButton(c *ui.Context, tk tokens, a *sweetApp, accent ui.Color) {
	label := locales.SweetAppInfo()
	btn := ui.ButtonBase(c.Key("sweet-info")).Width(24).Height(24).Radius(12).Center().
		Cursor(ui.CursorPointer).Tooltip(label).Label(label).OnClick(func() {
		a.infoOpen = !a.infoOpen
		if a.infoOpen {
			a.infoVersion = sweetInstalledVersion()
		}
		w.invalidate()
	})
	btn = hoverWash(c, btn, tk)
	btn = pressFeedback(btn)
	color := tk.MutedForeground
	if a.infoOpen {
		color = accent
	}
	btn.Children(func() {
		ring := ui.Box(c).Width(16).Height(16).Radius(8).Border(1.4, color).Center()
		ring.Children(func() {
			ui.Text(c, "i").FontSize(10.5).FontWeight(600).TextColor(color).SingleLine()
		})
	})
	w.sweetAppInfoPopover(c, tk, a, btn)
}

// sweetAppInfoPopover shows the Sweet version and the active agent above
// the bottom-left info button.
func (w *workspace) sweetAppInfoPopover(c *ui.Context, tk tokens, a *sweetApp, anchor ui.Element) {
	ui.PopoverBase(c, anchor, &a.infoOpen, func(panel ui.Element) {
		panel = panel.MinWidth(190).Padding(12, 14).Radius(12).Clip().
			AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0)
		panel.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if src := iconSource("sweet", colorHex(tk.Foreground)); src != nil {
					ui.Image(c, src).Width(15).Height(15).IgnoreInput(true)
				}
				ui.Text(c, locales.SweetAppInfoTitle()).FontSize(12.5).FontWeight(600).
					TextColor(tk.Foreground).SingleLine()
			})
			ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.08)).Margin(9, 0, 9, 0)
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
				el := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(16)
				if i < len(rows)-1 {
					el = el.Margin(0, 0, 7, 0)
				}
				el.Children(func() {
					ui.Text(c, row.label).FontSize(12).TextColor(tk.MutedForeground).SingleLine()
					ui.Spacer(c)
					ui.Text(c, row.value).FontSize(12).TextColor(tk.Foreground).SingleLine()
				})
			}
		})
		panel = sweetAppSurface(c, panel, tk).Border(1, tk.Foreground.Alpha(0.10))
	})
}
