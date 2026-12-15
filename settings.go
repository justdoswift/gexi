package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// appSettings holds the interface settings the UI honours today.
type appSettings struct {
	RestoreScreen    bool   `json:"restoreScreen"`
	SidebarCollapsed bool   `json:"sidebarCollapsed"`
	PaneStyle        string `json:"paneStyle"`
	Notifications    bool   `json:"notifications"`
	// Language is the language the app shows: "" follows the system's
	// languages, "en" and "zh-Hans" pin one.
	Language string `json:"language"`
	// Appearance is the light/dark the app draws: "" follows the system,
	// "light" and "dark" pin one.
	Appearance string `json:"appearance"`
	// SidebarMaterial draws the sidebar in the system's translucent material.
	// Off, the sidebar takes the canvas's colour, wrapping the panes in one
	// surface.
	SidebarMaterial bool `json:"sidebarMaterial"`
	// Island shows plan usage in the black panel above the menu bar, in the
	// notch of a MacBook.
	Island bool `json:"island"`
	// IslandProvider is the plan the resting island shows: a provider ID,
	// or "" for the one closest to its limit.
	IslandProvider string `json:"islandProvider"`
	// UsageStyle is where usage shows: "notch" for the island, "menu" for a
	// menu bar item. Empty follows the Mac: the island with a notch, the
	// menu without one.
	UsageStyle string `json:"usageStyle"`
	// IslandUnit is what the notch reads: "" for the share of the allowance
	// left, "money" for what is left of it in dollars. A plan that reports
	// no dollars keeps its share.
	IslandUnit string `json:"islandUnit"`
	// UsageAccounts are the usage sources added in Settings › Usage, beside
	// the ones the CLI and Magpie already hold.
	UsageAccounts []usageAccount `json:"usageAccounts"`
	// UsagePicks remembers, per account ID, which window the usage panel
	// shows: a 5h, 7d or month label. Empty means the fullest window.
	UsagePicks map[string]string `json:"usagePicks,omitempty"`
	// AutoMergePR runs the pipeline in one pass: the pull request goes out
	// with the message and description the pane's agent wrote, without the
	// dialog, and merges as soon as GitHub allows it, with a conflict
	// settled by the agent first. Off, the dialog and the Merge button
	// wait for the user.
	AutoMergePR bool `json:"autoMergePR"`
	// ArchiveAfterMerge clears a merged worktree and its pane away as the
	// pull request merges. Off, the header offers Archive and the user
	// decides when the checkout goes.
	ArchiveAfterMerge bool `json:"archiveAfterMerge"`
	// BetaUpdates offers the pre-releases of the app as updates too, for a
	// user who wants the next version before it is stable. Off, only
	// releases are offered.
	BetaUpdates bool `json:"betaUpdates"`
	// BetaChannelAsked records that the app has asked this user about the
	// beta channel once. A release has no switch for it, so a build that
	// arrives on the beta channel turns it on by itself; the flag keeps
	// that one decision from being made again and again.
	BetaChannelAsked bool `json:"betaChannelAsked,omitempty"`
	// ThemeLight and ThemeDark are the Ghostty themes picked for each
	// appearance. Empty keeps the neutral chrome and the toolkit's own
	// terminal colours.
	ThemeLight string `json:"themeLight"`
	ThemeDark  string `json:"themeDark"`
	// TerminalFont is the family panes draw text in; "" is the embedded
	// JetBrains Mono Nerd Font Mono. TerminalFontSize is their text size;
	// 0 is the default 12. TerminalScrollback is how many megabytes of
	// output a pane keeps above its screen; 0 is the default, and panes
	// already open keep the history they were made with.
	TerminalFont       string  `json:"terminalFont"`
	TerminalFontSize   float32 `json:"terminalFontSize"`
	TerminalScrollback int     `json:"terminalScrollback"`

	// Remote access on the local network: whether this Mac can be reached,
	// the six-digit code a client pairs with, the devices paired so far, and
	// the Macs this one reaches.
	RemoteEnabled bool   `json:"remoteEnabled"`
	RemoteCode    string `json:"remoteCode"`
	// RemoteCodeAt is when the pairing code was made. A code is good for
	// pairingCodeTTL, so one left on screen stops working on its own.
	RemoteCodeAt  string         `json:"remoteCodeAt"`
	RemoteDevices []remoteDevice `json:"remoteDevices"`
	RemoteHosts   []remoteHost   `json:"remoteHosts"`
}

const (
	paneComfortable = "comfortable"
	paneCompact     = "compact"

	appearanceLight = "light"
	appearanceDark  = "dark"
)

// terminalScrollback bounds the megabytes of history a pane keeps, and
// terminalScrollbackDefault is what it keeps when the setting is untouched:
// enough to scroll back through a session, far less than the 10 MB each
// pane held before it was a choice.
const (
	terminalScrollbackMin     = 2
	terminalScrollbackMax     = 16
	terminalScrollbackDefault = 4
)

// terminalScrollbackChoices are the values the picker shows, in order.
var terminalScrollbackChoices = []string{"2", "4", "8", "16"}

// terminalScrollback is the history a pane keeps, in megabytes.
func (s appSettings) terminalScrollback() int {
	if s.TerminalScrollback < terminalScrollbackMin || s.TerminalScrollback > terminalScrollbackMax {
		return terminalScrollbackDefault
	}
	return s.TerminalScrollback
}

// terminalScrollbackBytes is terminalScrollback as the terminal counts it.
func (w *workspace) terminalScrollbackBytes() int {
	return w.settings.terminalScrollback() << 20
}

func defaultSettings() appSettings {
	return appSettings{
		RestoreScreen: true,
		PaneStyle:     paneComfortable,
		Notifications: true,
		AutoMergePR:   true,
		Island:        true,
	}
}

func settingsPath() string { return filepath.Join(supportDir(), "settings.json") }

func loadSettings() appSettings {
	s := defaultSettings()
	if data, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.PaneStyle != paneCompact {
		s.PaneStyle = paneComfortable
	}
	if s.Appearance != appearanceLight && s.Appearance != appearanceDark {
		s.Appearance = ""
	}
	// A theme that has gone — a deleted user file — falls back to the
	// neutral pair rather than leaving the window without one.
	for _, name := range []*string{&s.ThemeLight, &s.ThemeDark} {
		if *name != "" && !themeExists(*name) {
			*name = ""
		}
	}
	// The retired embedded family leaves the terminal on the default: an
	// empty family is the embedded JetBrains Mono.
	if s.TerminalFont == "Katagami Mono" {
		s.TerminalFont = ""
	}
	// A size from outside the range the picker offers falls back to the
	// default, as a hand-edited file may carry one.
	if s.TerminalFontSize < terminalFontSizeMin || s.TerminalFontSize > terminalFontSizeMax {
		s.TerminalFontSize = 0
	}
	// The same for the history: a size outside the picker's range falls
	// back to the default rather than leaving a pane with a hand-edited one.
	if s.TerminalScrollback < terminalScrollbackMin || s.TerminalScrollback > terminalScrollbackMax {
		s.TerminalScrollback = 0
	}
	// Remote access needs the code clients pair with; a settings file from
	// before the feature, or a hand-edited one, gets a fresh code.
	if s.RemoteEnabled && len(s.RemoteCode) != 6 {
		s.RemoteCode = newPairingCode()
		s.RemoteCodeAt = time.Now().Format(time.RFC3339)
	}
	s.healIslandProvider()
	adoptBetaChannel(&s, Version)
	sidebarMaterial = s.SidebarMaterial
	return s
}

// adoptBetaChannel keeps a build on the beta channel it arrived by.
//
// A release has no switch for the channel, so the beta a user installs from
// the release has no way to be offered the next one: it would read the
// release feed, find nothing newer than itself, and sit there. The first
// run of a beta therefore turns the channel on, and records that it did, so
// a user who turns it off afterwards keeps it off.
func adoptBetaChannel(s *appSettings, version string) {
	if s.BetaChannelAsked || !isBetaVersion(version) {
		return
	}
	s.BetaUpdates = true
	s.BetaChannelAsked = true
	s.save()
}

// healIslandProvider points a pin saved before accounts carried IDs of
// their own at the first account of that kind. Those files name the kind
// ("vercel"), while the accounts now carry "vercel-1796…", so the resting
// band would silently fall back to the fullest plan instead of the one the
// user picked. A pin whose account is gone goes back to automatic.
func (s *appSettings) healIslandProvider() {
	if s.IslandProvider == "" || len(s.UsageAccounts) == 0 {
		s.IslandProvider = ""
		return
	}
	for i, a := range s.UsageAccounts {
		if accountID(a, i) == s.IslandProvider {
			return
		}
	}
	for i, a := range s.UsageAccounts {
		if a.Kind == s.IslandProvider {
			s.IslandProvider = accountID(a, i)
			return
		}
	}
	s.IslandProvider = ""
}

// appearanceSource turns the saved preference into what mygo wants: ""
// follows the system.
func appearanceSource(value string) mygo.ThemeSource {
	switch value {
	case appearanceLight:
		return mygo.ThemeLight
	case appearanceDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

func (s appSettings) save() {
	_ = os.MkdirAll(supportDir(), 0o755)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(settingsPath(), data, 0o600)
	_ = os.Chmod(settingsPath(), 0o600)
}

const (
	usageStyleNotch = "notch"
	usageStyleMenu  = "menu"
	// islandUnitMoney makes the notch read what is left in dollars; the
	// default empty value reads the share left.
	islandUnitMoney = "money"
)

// usageStyle is where usage shows on this Mac: the island in a notch, or a
// menu bar item. A Mac without a notch always gets the menu bar.
func (w *workspace) usageStyle() string {
	if !nativeNotch().Has || w.settings.UsageStyle == usageStyleMenu {
		return usageStyleMenu
	}
	return usageStyleNotch
}

// islandMoney is whether the notch reads in dollars.
func (s appSettings) islandMoney() bool {
	return s.IslandUnit == islandUnitMoney
}

// The settings window is one page per tab: a symbol and a name in the sidebar,
// a grouped form on the right, as macOS's own settings read.
const (
	settingsGeneral = iota
	settingsUsage
	settingsThemes
	settingsNotifications
	settingsRemote
	settingsPermissions
	settingsKeyboard
	settingsWorktrees
	settingsArchive
	settingsAdvanced
)

var settingsTabs = []struct {
	icon  string
	title func() string
}{
	{"setting", locales.SettingsGeneral},
	{"chart", locales.SettingsUsage},
	{"themes", locales.SettingsThemes},
	{"bell", locales.SettingsNotifications},
	{"monitor", locales.SettingsRemote},
	{"file-lock", locales.SettingsPermissions},
	{"keyboard", locales.SettingsKeyboard},
	{"branch", locales.SettingsWorktrees},
	{"folder", locales.SettingsArchive},
	{"sliders", locales.SettingsAdvanced},
}

// settingsGlass is the look the settings window is made in. The Liquid Glass
// switch turns it over, and the window is made again in the other look, as it
// was when the view ran every frame; opening the window keeps it current.
var settingsGlass = ui.NewSignal(false)

// openSettings shows the settings window, or focuses it when it is open.
func (w *workspace) openSettings() {
	// The checkouts on disk change outside this window, so each open reads
	// them again rather than trusting the last visit.
	w.worktreesScanned = false
	settingsGlass.Set(sidebarMaterial)
	if w.settingsWin != nil {
		w.settingsWin.Show()
		w.settingsWin.Focus()
		// The page follows the app's revision, so a window focused again is
		// built again with what changed while it was in the background.
		w.invalidateSettings()
		return
	}
	w.settingsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Settings",
		Width:     880,
		Height:    620,
		MinWidth:  720,
		MinHeight: 460,
		// The window carries the same system glass as the main one, so the
		// rail is the desktop seen through the material, as System Settings'
		// sidebar is, instead of a flat grey panel painted inside an opaque
		// window. The form's paper is opaque and covers the material on its
		// side, so only the rail is translucent.
		TitleBarStyle:   mygo.TitleBarHidden,
		Transparent:     true,
		Vibrancy:        mygo.VibrancyGlass,
		VibrancyTint:    w.glassTint(),
		BackgroundColor: w.mainBackground(),
		Content:         ui.View(w.settingsView),
	})
	w.settingsWin.OnShow(func() {
		// The page follows the app's revision, so a window shown again is
		// built again with what changed while it was closed.
		w.invalidate()
	})
	w.settingsWin.OnClosed(func() {
		w.settingsWin = nil
		w.settingsShown = false
		// A confirmation left pending when the window closes must not
		// greet the next visit.
		w.clearArchivedEntries = nil
		w.archivedDeleteID = ""
	})
}

func (w *workspace) settingsView() {
	// The frame is made again as the theme changes, so the window's paper and
	// ink are the appearance it is in, and as the glass is turned over, so the
	// rail is drawn in the other look; everything else follows the app's own
	// revision, through the parts that read it.
	ui.Dynamic(func() {
		ui.Current().Theme()
		settingsGlass.Get()
		w.settingsFrame()
	})
}

// boundText returns fn's text, read again whenever the app's state changed.
func (w *workspace) boundText(fn func() string) func() string {
	return func() string {
		w.revision().Get()
		return fn()
	}
}

// boundBool returns fn's answer for a binding that has to follow the app.
func (w *workspace) boundBool(fn func() bool) func() bool {
	return func() bool {
		w.revision().Get()
		return fn()
	}
}

// settingsFrame is the window in one theme: the rail, the form's paper, and
// the page the rail chose.
func (w *workspace) settingsFrame() {
	tk := w.tokens()
	// The rail leaves the window's material bare, as the main window's
	// sidebar does; the form's column is the theme's paper, opaque, so its
	// rows keep their contrast over the glass.
	attrs := []style.Attr{style.Width(style.Fill), style.Height(style.Fill)}
	if !liquid() {
		attrs = append(attrs, style.Background(tk.Background))
	}
	// The page fades and grows in as the window comes up, as the dialogs on
	// the main window do: it settles into the window from a touch small
	// rather than appearing there outright.
	attrs = append(attrs,
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut}, Pose: true}),
		style.Enter(style.Scale(0.985)),
	)
	ui.Row().Style(attrs...).Children(func() {
		w.settingsSidebar(tk)
		// The form's paper meets the rail at a hairline, as System Settings'
		// sidebar does, so the two surfaces read as two panes of one window.
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tk.Background), style.BorderColor(tk.Border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
			// The band above the form drags the window, so the whole top of
			// the window moves it, not only the sidebar.
			ui.Row().Style(style.Height(headerHeight)).DragWindow()
			ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(20, 28, 32, 28), style.Gap(16)).Children(func() {
					ui.Text(w.boundText(func() string { return settingsTabs[w.settingsTab].title() })).
						Style(style.FontSize(17), style.FontWeight(600), style.TextColor(tk.Foreground))
					w.settingsPageSlot(tk)
				})
			})
		})
	})
	// The page's own alerts sit over it, in the same glass frame as the
	// dialogs on the main window. The dialog is made once, and its content
	// each time it opens.
	w.usageAddDialog(tk)
}

// settingsPageSlot is the chosen page, made anew as the rail's choice
// changes: a page replaces the last one with a short crossfade, as the canvas
// swaps sessions, instead of in one frame. It is apart from the rest of the
// frame so that a page is not made again by every change the app reports.
func (w *workspace) settingsPageSlot(tk tokens) {
	tab := ui.NewSignal(w.settingsTab)
	followSignal(w, tab, func() int { return w.settingsTab })
	ui.DynamicOn(tab.Get, func(int) {
		page := ui.Column().Style(
			style.Width(style.Fill), style.Gap(16),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: settingsTabMotion, Ease: ui.EaseOut}, Colors: true}),
			style.Enter(style.Opacity(0)),
			style.Exit(style.Opacity(0)),
		)
		page.Children(func() { w.settingsPage(tk) })
	})
}

// settingsSidebar is the window's left rail: the pages above, the config
// file's door below.
func (w *workspace) settingsSidebar(tk tokens) {
	side := ui.Column().Style(style.Width(196), style.Height(style.Fill), style.Padding(0, 10, 10, 10))
	if !liquid() {
		side = side.Style(style.Background(tk.Muted))
	}
	side.Children(func() {
		ui.Row().Style(style.Height(headerHeight)).DragWindow()
		// One tab stop for the pages: Tab enters the list, the arrows move
		// between the pages, and Enter opens the one it is on.
		ui.Column().Style(style.Width(style.Fill), style.Gap(1)).FocusGroup(ui.Vertical).Children(func() {
			w.settingsTabCapsule(tk)
			for i := range settingsTabs {
				w.settingsTabRow(tk, i)
			}
		})
		ui.Spacer()
		w.sidebarAction(tk, locales.SettingsOpenConfig(), func() { openPath(settingsPath()) })
	})
}

// settingsTabCapsule is the chosen page's surface: one element that slides
// between the rows, as a segmented control's thumb does. Each row used to
// paint its own, so the selection jumped a slot while the app's segmented
// controls slid.
func (w *workspace) settingsTabCapsule(tk tokens) {
	const pitch = sidebarRowHeight + 1 // the list's gap
	// The capsule follows the rail's choice, sliding from the row it was on
	// to the one chosen.
	top := ui.AnimateTo(func() float32 {
		w.revision().Get()
		return float32(w.settingsTab) * pitch
	}, ui.Animation{Duration: settingsTabMotion, Ease: ui.EaseOut})
	// The capsule is a box with nothing in it, and the system's material over
	// an empty box samples nothing: it drew as a neutral grey rather than the
	// warm paper a chosen row wears. It takes that paper's own recipe instead,
	// as the rows do when the window is not glass.
	fill := tk.Raised
	if tk.Dark {
		fill = tk.Foreground.Alpha(0.10)
	}
	cap := ui.Box().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0),
		style.Top(func() style.Length { return style.Px(top.Get()) }),
		style.Height(sidebarRowHeight), style.Radius(sidebarRowRadius()), style.ZIndex(-1),
		style.Background(fill),
	)
	lit(lifted(cap, tk), tk)
}

func (w *workspace) settingsTabRow(tk tokens, i int) {
	// The tab is the main sidebar's row: a 32pt capsule, so the rail's
	// chosen page reads as the same kind of control as a chosen session.
	// Its surface is the capsule above the rows, so this one only says the
	// page is chosen; the pointer's wash would paint over that capsule.
	selected := func() bool {
		w.revision().Get()
		return w.settingsTab == i
	}
	hover := ui.NewSignal(false)
	// 400 rather than 300: the pages are 13pt, and the weight that
	// separated them from the content made them look faded instead.
	tint := func() style.Color {
		if selected() || hover.Get() {
			return tk.Foreground
		}
		return tk.MutedForeground
	}
	row := ui.ButtonBase().Style(
		style.Height(sidebarRowHeight), style.Width(style.Fill), style.Padding(0, 8, 0, 8),
		style.Gap(8), style.Radius(sidebarRowRadius()), style.Justify(style.Start), style.Align(style.Center),
	).Label(settingsTabs[i].title()).Role(ui.RoleTab).AccessSelected(selected).OnHover(hover.Set)
	if liquid() {
		// The row's wash is the system's glass, as a session row's is; it
		// arrives under the pointer and goes with it.
		row = row.MaterialFunc(func() ui.Material {
			if !hover.Get() {
				return nil
			}
			return noticeGlass(tk)
		})
	} else {
		row = row.Style(style.Hover(style.Background(tk.Active)))
	}
	pick := func() {
		if w.settingsTab == i {
			return
		}
		w.settingsTab = i
		w.invalidateSettings()
	}
	row.OnClick(pick).Children(func() {
		// The mark follows the row's ink, so the chosen page's symbol reads
		// as bright as its name.
		ui.Image(func() ui.ImageSource {
			return iconSource(settingsTabs[i].icon, colorHex(tint()))
		}).Style(style.Width(15), style.Height(15))
		ui.Text(settingsTabs[i].title()).Style(style.FontSize(13), style.FontWeight(400), style.TextColor(tint))
		ui.Spacer()
	})
}

// sidebarAction is the quiet text button under the pages.
func (w *workspace) sidebarAction(tk tokens, label string, action func()) {
	hover := ui.NewSignal(false)
	el := ui.Row().Style(
		style.Height(28), style.Width(style.Fill), style.Padding(0, 8, 0, 8),
		style.Radius(chromeRadius), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(tk.Active)),
	).OnHover(hover.Set)
	el.OnClick(action).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(400), style.TextColor(func() style.Color {
			if hover.Get() {
				return tk.Foreground
			}
			return tk.MutedForeground
		})).OnClick(action)
	})
}

// settingsPage is the page the rail chose. The pages that read the app's
// fields in plain Go make those parts anew as the app changes; the general
// page keeps its font field mounted, since a field's caret does not survive
// being made again.
func (w *workspace) settingsPage(tk tokens) {
	switch w.settingsTab {
	case settingsUsage:
		w.usagePage(tk)
	case settingsThemes:
		w.themesPage(tk)
	case settingsNotifications:
		w.notificationsPage(tk)
	case settingsRemote:
		w.remotePage(tk)
	case settingsPermissions:
		w.live(func() { w.permissionsPage(tk) })
	case settingsKeyboard:
		w.keyboardPage(tk)
	case settingsWorktrees:
		w.live(func() { w.worktreesPage(tk) })
	case settingsArchive:
		w.live(func() { w.archiveSessionsPage(tk) })
	case settingsAdvanced:
		w.advancedPage(tk)
	default:
		w.generalPage(tk)
	}
}

func (w *workspace) generalPage(tk tokens) {
	sectionLabel(tk, locales.SettingsGeneralSessions())
	settingsCard(tk, func() {
		w.toggleRowView(tk, toggleRow{
			title:  locales.SettingsRestoreScreen(),
			detail: locales.SettingsRestoreScreenDetail(),
			on:     func() bool { return w.settings.RestoreScreen },
			toggle: func() {
				w.settings.RestoreScreen = !w.settings.RestoreScreen
				w.settings.save()
				w.scheduleSave()
			},
		})
	})

	sectionLabel(tk, locales.SettingsGeneralInterface())
	settingsCard(tk, func() {
		w.paneStyleRow(tk)
		cardDivider(tk)
		w.appearanceRow(tk)
		cardDivider(tk)
		w.toggleRowView(tk, toggleRow{
			title:  locales.SettingsLiquidGlass(),
			detail: locales.SettingsLiquidGlassDetail(),
			on:     func() bool { return w.settings.SidebarMaterial },
			toggle: func() {
				w.settings.SidebarMaterial = !w.settings.SidebarMaterial
				sidebarMaterial = w.settings.SidebarMaterial
				// The window is made again in the look it was turned to.
				settingsGlass.Set(sidebarMaterial)
				w.settings.save()
				w.updateChrome()
				w.invalidate()
				w.invalidateSettings()
			},
		})
		cardDivider(tk)
		w.toggleRowView(tk, toggleRow{
			title:  locales.SettingsShowSidebar(),
			detail: locales.SettingsShowSidebarDetail(),
			on:     func() bool { return !w.settings.SidebarCollapsed },
			toggle: func() {
				w.settings.SidebarCollapsed = !w.settings.SidebarCollapsed
				w.settings.save()
				w.invalidate()
			},
		})
		cardDivider(tk)
		w.languageRow(tk)
	})

	sectionLabel(tk, locales.SettingsTerminal())
	settingsCard(tk, func() {
		w.terminalFontRow(tk)
		cardDivider(tk)
		w.terminalFontSizeRow(tk)
		cardDivider(tk)
		w.terminalScrollbackRow(tk)
	})
}

func (w *workspace) usagePage(tk tokens) {
	sectionLabel(tk, locales.SettingsUsageDisplay())
	settingsCard(tk, func() {
		w.toggleRowView(tk, toggleRow{
			title:  locales.SettingsUsageIsland(),
			detail: locales.SettingsUsageIslandDetail(),
			on:     func() bool { return w.settings.Island },
			toggle: func() {
				w.settings.Island = !w.settings.Island
				w.settings.save()
				if w.settings.Island {
					w.startUsage()
				} else {
					w.stopUsage()
				}
				w.invalidateSettings()
			},
		})
		if nativeNotch().Has {
			cardDivider(tk)
			w.usageStyleRow(tk)
			ui.Show(w.boundBool(func() bool { return w.usageStyle() == usageStyleNotch }), func() {
				cardDivider(tk)
				w.islandUnitRow(tk)
			})
		}
	})
	// The accounts are their own group, apart from how the usage is shown.
	sectionLabel(tk, locales.SettingsUsageProviders())
	settingsCard(tk, func() {
		// The list is made anew as an account is added or removed.
		w.live(func() {
			for i, account := range w.settings.UsageAccounts {
				if i > 0 {
					cardDivider(tk)
				}
				w.usageAccountRow(tk, account)
			}
			if len(w.settings.UsageAccounts) > 0 {
				cardDivider(tk)
			}
		})
		ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
			ui.Text(locales.SettingsUsageAddRow()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Spacer()
			outlineButton(tk, locales.SettingsUsageAddConfirm(), w.openUsageAdd)
		})
	})
}

func (w *workspace) notificationsPage(tk tokens) {
	sectionLabel(tk, locales.SettingsNotifications())
	settingsCard(tk, func() {
		w.toggleRowView(tk, toggleRow{
			title:  locales.SettingsDesktopNotifications(),
			detail: locales.SettingsDesktopNotificationsDetail(),
			on:     func() bool { return w.settings.Notifications },
			toggle: func() {
				w.settings.Notifications = !w.settings.Notifications
				w.settings.save()
			},
		})
		cardDivider(tk)
		w.settingActionView(tk,
			locales.SettingsNotifyTest(),
			locales.SettingsNotifyTestDetail(),
			locales.SettingsSendTest(),
			func() { notifyUser("", locales.TestNotificationTitle(), "Gexi", locales.TestNotificationBody()) },
		)
	})
}

// remotePage is Settings › Remote. Two questions, each one row: may another
// device reach this Mac, and which Macs may this one open. A Mac on the
// tailnet is trusted by its node, so it needs no code and no address; the
// code and the LAN address appear only when the tailnet cannot vouch for a
// device, which is the phone case and the no-tailnet case.
func (w *workspace) remotePage(tk tokens) {
	sectionLabel(tk, locales.SettingsRemoteThisMac())
	settingsCard(tk, func() {
		w.toggleRowView(tk, toggleRow{
			title: locales.SettingsRemoteAllow(),
			// A listener that could not open is only the whole story when
			// the tailnet is not serving either: with it up, the LAN port is
			// one of two ways in, and a taken port is not "remote access is
			// broken".
			detailFn: func() string {
				w.revision().Get()
				detail := locales.SettingsRemoteAllowDetail()
				if w.remoteErr != "" {
					if _, on := w.tailnetState(); !on {
						detail = locales.SettingsRemoteFailed(w.remoteErr)
					}
				}
				return detail
			},
			on:     func() bool { return w.settings.RemoteEnabled },
			toggle: func() { w.setRemoteEnabled(!w.settings.RemoteEnabled) },
		})
		ui.Show(w.boundBool(w.remoteServerNeeded), func() {
			cardDivider(tk)
			w.live(func() { w.tailnetRow(tk) })
			// A tailnet that is up needs nothing else here. One that is not
			// keeps the code and the LAN address folded behind a single row:
			// the usual answer is "sign in", and the other two are the way in
			// when the tailnet is not an option.
			ui.Show(w.boundBool(func() bool {
				_, on := w.tailnetState()
				return !on
			}), func() {
				cardDivider(tk)
				w.remoteFallbackRow(tk)
				ui.Show(w.boundBool(func() bool { return w.remoteFallback }), func() {
					cardDivider(tk)
					w.live(func() { w.remoteCodeRow(tk) })
					cardDivider(tk)
					w.live(func() { w.remoteAddressRow(tk) })
				})
			})
		})
	})

	// One list of Macs: the tailnet's, the ones already paired, and the door
	// to another one. Splitting them into three sections made the page read
	// like a form when the answer is usually one row.
	sectionLabel(tk, locales.SettingsRemoteHosts())
	settingsCard(tk, func() {
		// The list follows the tailnet and the hosts the app holds.
		w.live(func() { w.remoteHostRows(tk) })
		cardDivider(tk)
		ui.Row().Style(style.Padding(10, 16, 10, 16)).Children(func() {
			ui.Text(locales.SettingsRemoteAddHost()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Spacer()
			outlineButton(tk, locales.SettingsRemoteAdd(), func() { w.openHostDialog() })
		})
	})

	// Paired devices are what may reach this Mac: a Mac on the tailnet still
	// needs one, so the list stays where it can be revoked.
	ui.Show(w.boundBool(func() bool { return len(w.settings.RemoteDevices) > 0 }), func() {
		sectionLabel(tk, locales.SettingsRemoteDevices())
		settingsCard(tk, func() {
			w.live(func() {
				for i, device := range w.settings.RemoteDevices {
					if i > 0 {
						cardDivider(tk)
					}
					id := device.ID
					ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
						ui.Column().Style(style.Gap(1)).Children(func() {
							ui.Text(device.Name).Style(style.FontSize(13), style.TextColor(tk.Foreground))
							ui.Text(remotePairedLabel(device.PairedAt)).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
						})
						ui.Spacer()
						outlineButton(tk, locales.SettingsRemoteRemove(), func() {
							w.removeRemoteDevice(id)
							w.invalidateSettings()
						})
					})
				}
			})
		})
	})
}

// remoteHostRows is the Macs the hosts card lists: the ones the tailnet
// offers that are not paired yet, the ones already paired, and the line that
// says why the list is empty.
func (w *workspace) remoteHostRows(tk tokens) {
	peers := w.tailnetPeers()
	pickable := make([]tailscalePeerHost, 0, len(peers))
	for _, peer := range peers {
		if !peer.Self {
			pickable = append(pickable, peer)
		}
	}
	added := map[string]bool{}
	for _, host := range w.settings.RemoteHosts {
		added[host.Address] = true
	}
	rows := 0
	for _, peer := range pickable {
		entry := peer
		// A Mac already paired is listed once, under the hosts below: the
		// tailnet list is what can be added, and a name that appears twice
		// with two different buttons reads as two Macs.
		if added[entry.Address] {
			continue
		}
		if rows > 0 {
			cardDivider(tk)
		}
		rows++
		ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
			ui.Column().Style(style.Gap(1)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(entry.Name).Style(style.FontSize(13), style.TextColor(tk.Foreground), style.SingleLine(true))
					if !entry.Online {
						ui.Text(locales.SettingsTailnetOffline()).Style(style.FontSize(10), style.TextColor(tk.MutedForeground))
					}
				})
				ui.Text(entry.Address).Style(style.FontSize(11), style.TextColor(tk.MutedForeground), style.SingleLine(true))
			})
			ui.Spacer()
			outlineButton(tk, locales.SettingsTailnetAdd(), func() {
				w.addTailnetHost(entry)
			})
		})
	}
	for _, entry := range w.settings.RemoteHosts {
		host := entry
		if rows > 0 {
			cardDivider(tk)
		}
		rows++
		ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
			ui.Column().Style(style.Gap(1)).Children(func() {
				ui.Text(host.Name).Style(style.FontSize(13), style.TextColor(tk.Foreground))
				ui.Text(remoteAddressLabel(host)).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
			})
			ui.Spacer()
			outlineButton(tk, locales.SettingsRemoteOpen(), func() {
				w.openRemoteHost(host)
			})
			outlineButton(tk, locales.SettingsRemoteRemove(), func() {
				w.removeRemoteHost(host.Address)
				w.invalidateSettings()
			})
		})
	}
	if rows == 0 {
		ui.Row().Style(style.Padding(10, 16, 10, 16)).Children(func() {
			ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
				ui.Text(locales.SettingsRemoteNoHosts()).Style(style.FontSize(12), style.TextColor(tk.MutedForeground))
				// Say which half is missing: no tailnet list, or a
				// tailnet with no other Mac on it yet.
				if state, on := w.tailnetState(); on {
					ui.Text(locales.SettingsTailnetEmpty()).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
				} else {
					ui.Text(state).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
				}
			})
		})
	}
	// A click on a row that could not connect says why here: the row has
	// no dialog of its own to report into.
	if w.hostErr != "" && !w.hostOpen {
		cardDivider(tk)
		ui.Row().Style(style.Padding(10, 16, 10, 16)).Children(func() {
			ui.Text(w.hostErr).Style(style.FontSize(11), style.TextColor(tk.Waiting), style.SingleLine(true))
		})
	}
}

// remoteCodeRow shows the six digits a client pairs with, or one button that
// makes them: an expired code has nothing to show, so the row does not draw
// dashes and an apology for them.
func (w *workspace) remoteCodeRow(tk tokens) {
	fresh := codeFresh(w.settings.RemoteCodeAt)
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(locales.SettingsRemoteCode()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			detail := locales.SettingsRemoteCodeDetail()
			if fresh {
				detail += " " + locales.SettingsRemoteCodeValid()
			}
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		if fresh {
			ui.Text(w.settings.RemoteCode).Style(style.Font("SF Mono, Menlo, monospace"), style.FontSize(18), style.TextColor(tk.Foreground))
			outlineButton(tk, locales.SettingsRemoteRegenerate(), func() {
				w.regenerateRemoteCode()
			})
			return
		}
		outlineButton(tk, locales.SettingsRemoteRegenerate(), func() {
			w.regenerateRemoteCode()
		})
	})
}

// remoteFallbackRow is the one line that opens the other way in: a code and
// a LAN address, for a device the tailnet cannot vouch for. It is folded by
// default so the page stays two rows on the usual path.
func (w *workspace) remoteFallbackRow(tk tokens) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			ui.Text(locales.SettingsRemoteFallback()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Show(w.boundBool(func() bool { return !w.remoteFallback }), func() {
				ui.Text(locales.SettingsRemoteFallbackDetail()).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
			})
		})
		ui.Spacer()
		outlineButtonFunc(tk, w.boundText(func() string {
			if w.remoteFallback {
				return locales.SettingsRemoteFallbackHide()
			}
			return locales.SettingsRemoteFallbackShow()
		}), func() {
			w.remoteFallback = !w.remoteFallback
			w.invalidateSettings()
		})
	})
}

// remoteAddressRow says where another Mac dials this one. Without it the
// page told the user to allow access and gave a code, but never an address
// to type on the other side, so the same network could not be used by hand
// when the tailnet was not there.
func (w *workspace) remoteAddressRow(tk tokens) {
	addrs := lanAddresses()
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(12)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			ui.Text(locales.SettingsRemoteAddress()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			detail := locales.SettingsRemoteAddressDetail()
			if len(addrs) == 0 {
				detail = locales.SettingsRemoteNoAddress()
			}
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		if len(addrs) > 0 {
			ui.Text(addrs[0]).Style(style.Font("SF Mono, Menlo, monospace"), style.FontSize(12), style.TextColor(tk.Foreground), style.SingleLine(true))
		}
	})
}

func (w *workspace) keyboardPage(tk tokens) {
	sectionLabel(tk, locales.SettingsShortcuts())
	settingsCard(tk, func() {
		rows := [][2]string{
			{locales.ShortcutNewSession(), "⌘T"},
			{locales.ShortcutNewProject(), "⌘⇧N"},
			{locales.ShortcutSplitRight(), "⌘D"},
			{locales.ShortcutSplitDown(), "⌘⇧D"},
			{locales.ShortcutZoomPane(), "⌘⇧↩"},
			{locales.ShortcutPreviousPane(), "⌘["},
			{locales.ShortcutNextPane(), "⌘]"},
			{locales.ShortcutClosePane(), "⌘W"},
			{locales.ShortcutToggleSidebar(), "⌘B"},
			{locales.ShortcutToggleFiles(), "⌘⇧E"},
			{locales.MenuGoToFile(), "⌘⇧O"},
			{locales.ShortcutSettings(), "⌘,"},
			{locales.ShortcutQuit(), "⌘Q"},
		}
		for i, row := range rows {
			if i > 0 {
				cardDivider(tk)
			}
			ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
				ui.Text(row[0]).Style(style.FontSize(13), style.TextColor(tk.Foreground))
				ui.Spacer()
				ui.Text(row[1]).Style(style.FontSize(12), style.TextColor(tk.MutedForeground))
			})
		}
	})
}

// dismissSettings closes the settings window after a row's action has put a
// pane on stage behind it.
func (w *workspace) dismissSettings() {
	if w.settingsWin != nil {
		w.settingsWin.Close()
	}
}

// confirmDeleteArchived asks before a branch and its checkout go for good.
// The native alert blocks, so it runs off the UI thread and comes back.
func (w *workspace) confirmDeleteArchived(a archivedWorktree) {
	parent := w.settingsWin
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Title:              locales.ArchiveDeleteTitle(),
			Message:            locales.ArchiveDeleteBody(a.Branch),
			Buttons:            []string{locales.ArchiveDelete(), locales.Cancel()},
			DefaultButton:      1,
			CancelButton:       1,
			DestructiveButtons: []int{0},
		})
		if err != nil || res.Button != 0 {
			return
		}
		w.onMain(func() { w.deleteArchivedWorktree(a) })
	}()
}

func (w *workspace) advancedPage(tk tokens) {
	sectionLabel(tk, locales.SettingsStorage())
	settingsCard(tk, func() {
		w.pathRow(tk, locales.SettingsSocketPath(), socketPath())
		cardDivider(tk)
		ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
			ui.Column().Style(style.Gap(2)).Children(func() {
				ui.Text(locales.SettingsDataFolder()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
				ui.Text(abbreviate(supportDir())).Style(style.FontSize(11), style.TextColor(tk.MutedForeground), style.SingleLine(true)).Selectable()
			})
			ui.Spacer()
			outlineButton(tk, locales.SettingsOpenFolder(), func() { openPath(supportDir()) })
		})
		cardDivider(tk)
		ui.Row().Style(style.Padding(10, 16, 10, 16)).Children(func() {
			ui.Text(locales.SettingsVersion()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Spacer()
			ui.Text(Version).Style(style.FontSize(12), style.TextColor(tk.MutedForeground)).Selectable()
		})
	})

	sectionLabel(tk, locales.SettingsUpdates())
	settingsCard(tk, func() {
		w.betaUpdatesRow(tk)
		// A beta goes back to the release it came before; a release, which
		// has no switch of its own for the channel, offers the beta instead.
		// Both replace the app, so both are offered only by the app a user
		// installed.
		if stableInstallOffered() {
			cardDivider(tk)
			// The install runs off the main thread and reports each step
			// through the revision, so this row has to be made again as it
			// moves: a row built once kept offering the action while the
			// download ran, and the app looked stuck.
			w.live(func() {
				// A beta goes back to the release it came before; a release,
				// which has no switch of its own for the channel, offers the
				// beta instead. Both replace the app, and the one this build
				// offers is also the one a failed install goes back to.
				title, detail := locales.SettingsBackToStable(), locales.SettingsBackToStableDetail()
				label, action := locales.SettingsBackToStableAction(), w.confirmBackToStable
				if !betaBuild() {
					title, detail = locales.SettingsTryBeta(), locales.SettingsTryBetaDetail()
					label, action = locales.SettingsTryBetaAction(), w.confirmTryBeta
				}
				if w.installingRelease.Load() {
					w.settingProgressView(tk, title, detail, w.releaseProgress)
					return
				}
				if w.releaseError != "" {
					detail = w.releaseError
				}
				w.settingActionView(tk, title, detail, label, action)
			})
		}
	})
}

// betaUpdatesRow is the channel switch: off, only releases are offered, and
// on, the pre-releases too, as the next version before it settles.
func (w *workspace) betaUpdatesRow(tk tokens) {
	w.toggleRowView(tk, toggleRow{
		title:  locales.SettingsBetaUpdates(),
		detail: locales.SettingsBetaUpdatesDetail(),
		on:     func() bool { return w.settings.BetaUpdates },
		toggle: func() {
			w.settings.BetaUpdates = !w.settings.BetaUpdates
			w.settings.save()
			mygo.Updater.SetPrereleases(w.settings.BetaUpdates)
			updater.CheckForUpdates()
		},
	})
}

func (w *workspace) confirmTryBeta() {
	parent := w.win
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:        parent,
			Type:          mygo.MessageWarning,
			Title:         locales.SettingsTryBeta(),
			Message:       locales.SettingsTryBetaMessage(),
			Buttons:       []string{locales.SettingsTryBetaAction(), locales.Cancel()},
			DefaultButton: 1,
			CancelButton:  1,
		})
		if err != nil || res.Button != 0 {
			return
		}
		w.onMain(func() {
			// The channel first, so the version just installed is offered the
			// beta after it.
			w.settings.BetaUpdates = true
			w.settings.BetaChannelAsked = true
			w.settings.save()
			mygo.Updater.SetPrereleases(true)
			tag := newestBetaTag()
			if tag == "" {
				w.flash(locales.SettingsBackToStableFailed(locales.SettingsNoReleases()))
				return
			}
			w.installRelease(releaseManifestURL(tag), "the beta")
		})
	}()
}

// newestBetaTag is the tag of the newest release in the feed, pre-releases
// included; "" when the feed cannot be read, which leaves the update check
// to offer only releases.
func newestBetaTag() string {
	tag, err := newestReleaseTag(context.Background(), updateAtomURL)
	if err != nil {
		log.Printf("gexi: reading the releases: %v", err)
		return ""
	}
	return tag
}

func (w *workspace) confirmBackToStable() {
	parent := w.win
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:        parent,
			Type:          mygo.MessageWarning,
			Title:         locales.SettingsBackToStable(),
			Message:       locales.SettingsBackToStableMessage(),
			Buttons:       []string{locales.SettingsBackToStableAction(), locales.Cancel()},
			DefaultButton: 1,
			CancelButton:  1,
		})
		if err != nil || res.Button != 0 {
			return
		}
		w.onMain(func() {
			// The stable channel first: a beta the user leaves is not one
			// they want offered again the moment the app comes back.
			w.settings.BetaUpdates = false
			w.settings.BetaChannelAsked = true
			w.settings.save()
			mygo.Updater.SetPrereleases(false)
			// The newest release of the 0.0.x line, as the feed lists it
			// now: a beta built when 0.0.198 was the newest still goes back
			// to whatever has shipped since.
			tag, err := stableReleaseTag()
			if err != nil {
				log.Printf("gexi: reading the stable release: %v", err)
				w.flash(locales.SettingsBackToStableFailed(err.Error()))
				return
			}
			w.installRelease(releaseManifestURL(tag), "the stable version")
		})
	}()
}

// pathRow shows a path the user can copy, with no control beside it.
func (w *workspace) pathRow(tk tokens, title, path string) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Text(abbreviate(path)).Style(style.FontSize(11), style.TextColor(tk.MutedForeground), style.SingleLine(true)).Selectable()
		})
	})
}

// paneStyleRow is the segmented switch between the two pane layouts.
func (w *workspace) paneStyleRow(tk tokens) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Text(locales.SettingsPaneStyle()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
		ui.Spacer()
		w.segmented(tk, []segment{
			{value: paneComfortable, label: locales.PaneComfortable()},
			{value: paneCompact, label: locales.PaneCompact()},
		}, func() string {
			w.revision().Get()
			return w.settings.PaneStyle
		}, func(value string) {
			w.settings.PaneStyle = value
			w.settings.save()
			w.invalidate()
		})
	})
}

// appearanceRow pins the app's light or dark look, or follows the system's.
func (w *workspace) appearanceRow(tk tokens) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Text(locales.SettingsAppearance()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
		ui.Spacer()
		w.segmented(tk, []segment{
			{value: "", label: locales.AppearanceAutomatic()},
			{value: appearanceLight, label: locales.AppearanceLight()},
			{value: appearanceDark, label: locales.AppearanceDark()},
		}, func() string {
			w.revision().Get()
			return w.settings.Appearance
		}, w.setAppearance)
	})
}

// setAppearance saves the choice and hands it to mygo, which restyles every
// window — the main one and this settings window — on the spot.
func (w *workspace) setAppearance(value string) {
	w.settings.Appearance = value
	w.settings.save()
	mygo.Theme.SetSource(appearanceSource(value))
	// The agents' own themes are a preference, not a path into this build, so
	// a dev build hands the switch on too.
	syncAgentThemes()
}

// languageRow pins the app's language, or leaves it to the system's.
func (w *workspace) languageRow(tk tokens) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Text(locales.SettingsLanguage()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
		ui.Spacer()
		w.segmented(tk, []segment{
			{value: "", label: locales.MenuLanguageSystem()},
			{value: "en", label: "English"},
			{value: "zh-Hans", label: "简体中文"},
		}, func() string {
			w.revision().Get()
			return w.settings.Language
		}, w.setLanguage)
	})
}

// usageStyleRow picks where usage shows: the notch island, or a menu bar
// menu. Only a Mac with a notch offers the island.
func (w *workspace) usageStyleRow(tk tokens) {
	notch := locales.UsageStyleNotch()
	menu := locales.UsageStyleMenu()
	labels := []string{notch, menu}
	ids := map[string]string{notch: usageStyleNotch, menu: usageStyleMenu}
	// The picker says where usage shows now, and follows the Mac's own
	// answer when the app changes it.
	current := func() string {
		w.revision().Get()
		if w.usageStyle() == usageStyleNotch {
			return notch
		}
		return menu
	}
	// It starts at what the app holds now, and the effect keeps it there.
	choice := ui.NewSignal(ui.Untrack(current))
	followSignal(w, choice, current)
	ui.WatchFunc(choice.Get, func(v, _ string) {
		id, ok := ids[v]
		if !ok || w.usageStyle() == id {
			return
		}
		w.settings.UsageStyle = id
		w.settings.save()
		w.stopUsage()
		if w.settings.Island {
			w.startUsage()
		}
		w.invalidateSettings()
	}, nil)
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(locales.SettingsUsageStyle()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Text(locales.SettingsUsageStyleDetail()).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		settingSelect(tk, choice, labels)
	})
}

// islandUnitRow picks what the notch reads: the share of the allowance
// left, or what is left of it in dollars. A plan that reports no dollars
// keeps its share whichever way this is set.
func (w *workspace) islandUnitRow(tk tokens) {
	percent := locales.IslandUnitPercent()
	dollars := locales.IslandUnitDollars()
	labels := []string{percent, dollars}
	// The notch's own toggle on the panel sets the same choice, so the
	// picker follows the setting rather than holding what it was made with.
	current := func() string {
		w.revision().Get()
		if w.settings.islandMoney() {
			return dollars
		}
		return percent
	}
	// It starts at what the app holds now, and the effect keeps it there.
	choice := ui.NewSignal(ui.Untrack(current))
	followSignal(w, choice, current)
	ui.WatchFunc(choice.Get, func(v, _ string) {
		if (v == dollars) == w.settings.islandMoney() {
			return
		}
		w.setIslandMoney(v == dollars)
	}, nil)
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(locales.SettingsIslandUnit()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Text(locales.SettingsIslandUnitDetail()).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		settingSelect(tk, choice, labels)
	})
}

// setIslandMoney switches what the notch reads and keeps both places that
// offer the choice — the settings row and the panel's own toggle — in step.
func (w *workspace) setIslandMoney(money bool) {
	w.settings.IslandUnit = ""
	if money {
		w.settings.IslandUnit = islandUnitMoney
	}
	w.settings.save()
	if w.island != nil {
		// The island's own window follows its own revision, so it is told
		// the unit changed rather than only repainted.
		w.island.invalidate()
	}
	w.invalidateSettings()
}

// settingSelect is the pop-up button a settings row uses, as Rex and System
// Settings draw one on macOS: the chosen value and a small round up/down
// arrow at the row's end, with the app's own glass menu below it rather than
// the toolkit's flat panel.
func settingSelect(tk tokens, selected *ui.Signal[string], options []string) {
	sel := ui.SelectBase(selected)
	hover := ui.NewSignal(false)
	// A settings row's pop-up is not a bezel: it is the chosen value and a
	// small round arrow at the row's end, as Rex and System Settings draw it.
	trigger := sel.Trigger.Style(
		style.Height(26), style.Padding(0, 2), style.Gap(8),
		style.Justify(style.SpaceBetween), style.Align(style.Center),
	).OnHover(hover.Set)
	trigger.Children(func() {
		ui.Text(func() string { return selected.Get() }).
			Style(style.FontSize(12.5), style.TextColor(tk.Foreground), style.SingleLine(true))
		// The arrow's disc steps up under the pointer, as the button it
		// stands for would.
		circle := ui.Row().Style(
			style.Width(20), style.Height(20), style.Radius(10), style.Align(style.Center), style.Justify(style.Center),
			style.Background(func() style.Color {
				if hover.Get() {
					return tk.Foreground.Alpha(0.10)
				}
				return tk.Foreground.Alpha(0.05)
			}),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
		)
		circle.Children(func() {
			// The two chevrons of a pop-up button, drawn in one box so they
			// share a width, a height and the gap between them; two stacked
			// icons clipped unevenly above and below the mark.
			ui.Box().Style(style.Width(10), style.Height(10)).Draw(func(p *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				var up, down ui.Path
				up.MoveTo(cx-3.5, cy-1.4).LineTo(cx, cy-4.4).LineTo(cx+3.5, cy-1.4)
				down.MoveTo(cx-3.5, cy+1.4).LineTo(cx, cy+4.4).LineTo(cx+3.5, cy+1.4)
				p.StrokePath(&up, 1.2, tk.MutedForeground)
				p.StrokePath(&down, 1.2, tk.MutedForeground)
			})
		})
	})
	selectMenu(tk, sel, func() []string { return options }, selected)
}

// selectMenu is a select's popup: the app's own glass rather than the
// toolkit's flat panel, with a check beside the chosen option.
func selectMenu(tk tokens, sel *ui.SelectParts[string], options func() []string, selected *ui.Signal[string]) {
	c := ui.Current()
	accent := ui.Untrack(func() style.Color { return c.Preferences().Accent })
	if accent.A == 0 {
		accent = tk.SystemAccent
	}
	sel.Popup(func(panel ui.Element) {
		attrs := []style.Attr{
			style.Radius(12),
			style.Shadow(style.BoxShadow{Y: 8, Blur: 24, Spread: -4, Color: style.RGB(0, 0, 0).Alpha(0.18)}),
			style.BorderWidth(1),
			style.Padding(4),
		}
		if liquid() {
			// A menu floats over the page, not over the desktop: the shader
			// glass frosts the settings form behind it, as a native menu
			// frosts the window under it, where the system's own glass would
			// sample what is under the window and come out the colour of the
			// app behind it.
			attrs = append(attrs, style.BorderColor(style.Transparent))
			panel = lit(panel.Style(style.Of(attrs...)).Material(noticeGlassLit(tk)), tk)
		} else {
			attrs = append(attrs, style.Background(tk.Background), style.BorderColor(tk.Border))
			panel = panel.Style(style.Of(attrs...))
		}
		panel.Children(func() {
			ui.ScrollView().Style(style.MaxHeight(420), style.Width(style.Fill)).Children(func() {
				for _, opt := range options() {
					opt := opt
					item := sel.Item(opt).Style(
						style.Height(24), style.Width(style.Fill), style.Padding(0, 8), style.Radius(7),
						style.Gap(6), style.Align(style.Center),
						style.Focused(style.Background(accent)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
					)
					// The option the pointer or the keys are on is the one
					// highlighted, as a menu's rows are.
					tint := func() style.Color {
						if item.Focused() {
							return style.RGB(255, 255, 255)
						}
						return tk.Foreground
					}
					item.Children(func() {
						ui.Text(func() string {
							if selected.Get() == opt {
								return "✓"
							}
							return ""
						}).Style(style.Width(12), style.FontSize(11), style.TextColor(tint))
						ui.Text(opt).Style(style.FontSize(12.5), style.TextColor(tint), style.SingleLine(true))
					})
				}
			})
		})
	})
}

// terminalFontRow is the terminal's family: a field for a stack the way a
// terminal emulator takes one — "JetBrains Mono, TsangerJinKai02" draws the
// Latin in the first and the Chinese in the second — and a menu beside it
// that lists the families this Mac can draw, so a name never has to be
// typed from memory. Enter or leaving the field applies it; the embedded
// family is the default when it is empty.
func (w *workspace) terminalFontRow(tk tokens) {
	if w.terminalFontChoice == "" {
		w.terminalFontChoice = terminalFont
	}
	// The field is made once and holds the app's string: typing writes it,
	// and a change from elsewhere arrives through the revision.
	family := w.field(&w.terminalFontChoice)
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(locales.SettingsTerminalFont()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Text(locales.SettingsTerminalFontDetail()).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		ui.TextInput(family).
			Placeholder(terminalFont).
			OnSubmit(func() { w.applyTerminalFontChoice() }).
			OnFocusLeave(func() { w.applyTerminalFontChoice() }).
			Style(style.Width(240), style.Height(26), style.FontSize(12), style.Padding(0, 8), style.Radius(7), style.Background(tk.Foreground.Alpha(0.05)), style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.12)), style.PlaceholderColor(tk.MutedForeground)).
			FocusRingColor(alpha(tk.Foreground, 0.35))
		// The menu lists the families this Mac can draw, so a name never has
		// to be typed from memory; choosing one fills the field and applies
		// it, as Enter does.
		pick := ui.NewSignal(w.terminalFontChoice)
		followSignal(w, pick, func() string { return w.terminalFontChoice })
		ui.WatchFunc(pick.Get, func(v, _ string) {
			if v == w.terminalFontChoice {
				return
			}
			w.terminalFontChoice = v
			w.applyTerminalFontChoice()
		}, nil)
		sel := ui.SelectBase(pick)
		hover := ui.NewSignal(false)
		trigger := sel.Trigger.Style(
			style.Width(26), style.Height(26), style.Radius(7), style.Justify(style.Center), style.Align(style.Center),
			style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.12)),
			style.Background(func() style.Color {
				if hover.Get() {
					return tk.Foreground.Alpha(0.10)
				}
				return tk.Foreground.Alpha(0.05)
			}),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
		).Label(locales.SettingsTerminalFontPick()).OnHover(hover.Set)
		trigger.Children(func() {
			ui.Image(func() ui.ImageSource {
				return iconSource("chevron-down", colorHex(tk.MutedForeground))
			}).Style(style.Width(11), style.Height(11)).IgnoreInput(true)
		})
		selectMenu(tk, sel, func() []string { return terminalFontChoices(w.terminalFontChoice) }, pick)
	})
}

// applyTerminalFontChoice keeps the stack the field holds and hands it to
// every pane, unless it is the one the settings already carry.
func (w *workspace) applyTerminalFontChoice() {
	family := strings.TrimSpace(w.terminalFontChoice)
	if family == "" {
		family = terminalFont
	}
	w.terminalFontChoice = family
	family = strings.TrimSpace(family)
	if family == terminalFont {
		family = ""
	}
	if family == w.settings.TerminalFont {
		return
	}
	w.settings.TerminalFont = family
	w.settings.save()
	w.applyTerminalFont()
}

// terminalFontSizeRow is the terminal's text size, in the range the picker
// offers.
func (w *workspace) terminalFontSizeRow(tk tokens) {
	size := ui.NewSignal(strconv.Itoa(int(w.terminalFontSize())))
	followSignal(w, size, func() string { return strconv.Itoa(int(w.terminalFontSize())) })
	ui.WatchFunc(size.Get, func(v, _ string) {
		n, err := strconv.Atoi(v)
		if err != nil || float32(n) == w.settings.TerminalFontSize {
			return
		}
		w.settings.TerminalFontSize = float32(n)
		w.settings.save()
		w.applyTerminalFont()
	}, nil)
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Text(locales.SettingsTerminalFontSize()).Style(style.FontSize(13), style.TextColor(tk.Foreground))
		ui.Spacer()
		settingSelect(tk, size, terminalFontSizes)
	})
}

// terminalScrollbackRow picks how much output a pane keeps above its
// screen. The terminals already open hold the history they were made with,
// so the choice lands in the panes opened from then on.
func (w *workspace) terminalScrollbackRow(tk tokens) {
	back := ui.NewSignal(strconv.Itoa(w.settings.terminalScrollback()))
	followSignal(w, back, func() string { return strconv.Itoa(w.settings.terminalScrollback()) })
	ui.WatchFunc(back.Get, func(v, _ string) {
		mb, err := strconv.Atoi(v)
		if err != nil || mb == w.settings.TerminalScrollback {
			return
		}
		w.settings.TerminalScrollback = mb
		w.settings.save()
	}, nil)
	w.settingActionRow(tk,
		locales.SettingsTerminalScrollback(),
		locales.SettingsTerminalScrollbackDetail(), func() {
			settingSelect(tk, back, terminalScrollbackChoices)
		})
}

// applyTerminalFont hands a new font or size to every terminal on screen,
// so the choice shows at once in the panes that are already open.
func (w *workspace) applyTerminalFont() {
	font := w.terminalTextFont()
	apply := func(p *pane) {
		if p.term != nil {
			p.term.SetFont(font)
		}
		if p.stageMirror != nil && p.stageMirror.sink != nil {
			p.stageMirror.sink.SetFont(font)
		}
	}
	for _, p := range w.allPanes() {
		apply(p)
	}
	for _, p := range w.detached {
		apply(p)
	}
	w.invalidate()
	w.invalidateSettings()
}

type segment struct {
	value string
	label string
}

// segmented is the system's segmented picker, as SwiftUI draws one on macOS:
// a muted track sunk into the panel, with the chosen option lifted on a white
// card.
func (w *workspace) segmented(tk tokens, options []segment, current func() string, pick func(string)) {
	// The track is one tab stop and its options a radio group: Tab enters
	// at the chosen one, the arrows move between them, and Enter chooses.
	sunken(ui.Row().Style(style.Height(28), style.Padding(2), style.Radius(14), style.Background(settingsTrackFill(tk)), style.Gap(2)).
		FocusGroup(ui.Horizontal), tk).
		Children(func() {
			for _, opt := range options {
				w.segmentButton(tk, opt, current, pick)
			}
		})
}

func (w *workspace) segmentButton(tk tokens, opt segment, current func() string, pick func(string)) {
	selected := func() bool { return current() == opt.value }
	// The chosen segment is the one white capsule in the track, as SwiftUI's
	// segmented picker draws it: a short contact shadow and no outline, which
	// would read as a border round a button. In the dark the capsule sits a
	// step above the track rather than below it.
	fill := tk.Raised
	if tk.Dark {
		fill = settingsTrackFill(tk).MixOklab(style.RGB(0xff, 0xff, 0xff), 0.08)
	}
	el := ui.ButtonBase().Style(
		style.Height(24), style.Padding(0, 10, 0, 10), style.Radius(12),
		style.Dynamic(func() style.Attr {
			if !selected() {
				return style.Attr{}
			}
			return style.Of(
				style.Background(fill),
				style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: style.RGB(0, 0, 0).Alpha(0.12)}),
			)
		}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true, Shadow: true}),
	).Label(opt.label).Role(ui.RoleRadio).AccessSelected(selected)
	choose := func() {
		if selected() {
			return
		}
		pick(opt.value)
		w.invalidateSettings()
	}
	el.OnClick(choose).Children(func() {
		ui.Text(opt.label).Style(
			style.FontSize(12.5),
			style.FontWeight(func() style.Weight {
				if selected() {
					return 500
				}
				return 400
			}),
			style.TextColor(func() style.Color {
				if selected() {
					return tk.Foreground
				}
				return tk.MutedForeground
			}),
		)
	})
}

// usageAccountRow is one extra usage source: its name, its kind and a remove
// button.
func (w *workspace) usageAccountRow(tk tokens, account usageAccount) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(10)).Children(func() {
		// The marks are drawn for the island's dark chip: OpenKodo's strokes
		// are light and would vanish on a light one, so the chip stays dark.
		ui.Row().Style(style.Width(24), style.Height(24), style.Radius(6), style.Background(style.RGBA(0x14, 0x14, 0x18, 1)), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			if src := logoSource(account.Kind, "#ffffff"); src != nil {
				imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
			} else if src := iconSource("server", "#ffffff"); src != nil {
				imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
			}
		})
		ui.Column().Style(style.Gap(2)).Children(func() {
			name := account.Label
			if name == "" {
				name = accountKindName(account.Kind)
			}
			ui.Text(name).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			detail := accountKindName(account.Kind)
			if account.URL != "" {
				detail += " · " + account.URL
			}
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(tk.MutedForeground), style.SingleLine(true))
		})
		ui.Spacer()
		id := account.ID
		outlineButton(tk, locales.SettingsUsageRemove(), func() {
			w.removeUsageAccount(id)
		})
	})
}

// openUsageAdd starts a new account at the dialog's defaults.
func (w *workspace) openUsageAdd() {
	w.usageAddOpen = true
	w.usageAddName = ""
	w.usageAddKind = "opencode"
	w.usageKindChoice = "OpenCode"
	w.usageAddKey = ""
	w.usageAddURL = ""
	w.usageAddErr = ""
	w.usageTestBusy = false
	w.usageTestMsg = ""
	w.usageTestErr = false
	w.invalidateSettings()
}

// usageAddDialog asks for an account: a kind and a key, plus an endpoint for
// a custom one.
func (w *workspace) usageAddDialog(tk tokens) {
	w.dialogFrame(tk, &w.usageAddOpen, 470, func() {
		dialogHeading(tk, locales.SettingsUsageAddTitle(), locales.SettingsUsageAddHint())
		dialogBody(func() {
			dialogLabel(tk, locales.SettingsUsageName())
			w.dialogInput(tk, &w.usageAddName, locales.SettingsUsageNamePlaceholder()).AutoFocus()
			dialogLabel(tk, locales.SettingsUsageKind())
			w.usageKindPicker(tk)
			dialogLabel(tk, locales.SettingsUsageKey())
			w.dialogInput(tk, &w.usageAddKey, locales.SettingsUsageKeyPlaceholder())
			// The endpoint is the custom kind's alone. The section arrives
			// as the kind changes, and its own line follows the test that
			// runs in it, so the fields above keep what they hold.
			ui.Show(w.boundBool(func() bool { return w.usageAddKind == "custom" }), func() {
				dialogLabel(tk, locales.SettingsUsageURL())
				w.dialogInput(tk, &w.usageAddURL, locales.SettingsUsageURLPlaceholder())
				w.live(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						outlineButtonFunc(tk, func() string {
							if w.usageTestBusy {
								return locales.SettingsUsageTesting()
							}
							return locales.SettingsUsageTest()
						}, w.testUsageAccount)
						if w.usageTestMsg != "" {
							color := tk.MutedForeground
							if w.usageTestErr {
								color = systemDanger(tk)
							}
							ui.Text(w.usageTestMsg).Style(style.FontSize(11.5), style.TextColor(color), style.SingleLine(true))
						}
					})
				})
			})
			// The line a failed answer wrote, made anew as it changes.
			w.live(func() { dialogError(tk, w.usageAddErr) })
		})
		dialogFooter(tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, run: func() {
				w.usageAddOpen = false
				w.invalidate()
			}},
			dialogAction{label: locales.SettingsUsageAddConfirm(), kind: dialogPrimary, run: w.submitUsageAccount},
		)
	})
}

// usageKindPicker is the account's provider, as a pop-up of the kinds. It is
// a dialog field, so it takes the form's field shape — the chosen kind and a
// chevron — instead of the settings rows' compact pop-up.
func (w *workspace) usageKindPicker(tk tokens) {
	kinds := []struct{ id, label string }{
		{"opencode", "OpenCode"},
		{"openkodo", "OpenKodo"},
		{"vercel", "Vercel"},
		{"ollama", "Ollama"},
		{"deepseek", "DeepSeek"},
		{"commandcode", "Command Code"},
		{"custom", locales.SettingsUsageCustom()},
	}
	labels := make([]string, len(kinds))
	idOf := make(map[string]string, len(kinds))
	for i, kind := range kinds {
		labels[i] = kind.label
		idOf[kind.label] = kind.id
	}
	// The chosen kind is the dialog's own state: the picker writes it, and
	// the dialog is made anew as it changes to show what the kind needs.
	choice := ui.NewSignal(w.usageKindChoice)
	ui.WatchFunc(choice.Get, func(v, _ string) {
		id, ok := idOf[v]
		if !ok || id == w.usageAddKind {
			return
		}
		w.usageAddKind = id
		w.usageAddErr = ""
		w.usageTestMsg = ""
		w.usageTestErr = false
		w.invalidateSettings()
	}, nil)
	sel := ui.SelectBase(choice)
	trigger := sel.Trigger.Style(
		style.Height(34), style.Width(style.Fill), style.Padding(0, 10), style.Radius(chromeRadius),
		style.Background(tk.Foreground.Alpha(0.06)),
		style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.12)),
		style.Justify(style.SpaceBetween), style.Align(style.Center),
	)
	trigger.Children(func() {
		ui.Text(func() string { return choice.Get() }).
			Style(style.FontSize(13), style.TextColor(tk.Foreground), style.SingleLine(true))
		ui.Image(func() ui.ImageSource {
			return iconSource("chevron-down", colorHex(tk.MutedForeground))
		}).Style(style.Width(12), style.Height(12)).IgnoreInput(true)
	})
	selectMenu(tk, sel, func() []string { return labels }, choice)
}

// testUsageAccount reads the custom endpoint with the dialog's key, so a
// wrong address or key is known before the account is kept.
func (w *workspace) testUsageAccount() {
	url := strings.TrimSpace(w.usageAddURL)
	key := strings.TrimSpace(w.usageAddKey)
	switch {
	case url == "":
		w.usageTestErr = true
		w.usageTestMsg = locales.SettingsUsageURLRequired()
		w.invalidateSettings()
		return
	case key == "":
		w.usageTestErr = true
		w.usageTestMsg = locales.SettingsUsageKeyRequired()
		w.invalidateSettings()
		return
	}
	w.usageTestBusy = true
	w.usageTestMsg = ""
	w.invalidateSettings()
	go func() {
		p := fetchCustomUsage(usageProvider{Name: "test"}, key, url)
		w.onMain(func() {
			w.usageTestBusy = false
			if p.Err != "" {
				w.usageTestErr = true
				w.usageTestMsg = p.Err
			} else {
				w.usageTestErr = false
				w.usageTestMsg = locales.SettingsUsageTestOK(strconv.Itoa(len(p.Windows)))
			}
			w.invalidateSettings()
		})
	}()
}

// submitUsageAccount validates the dialog and keeps the account.
func (w *workspace) submitUsageAccount() {
	key := strings.TrimSpace(w.usageAddKey)
	url := strings.TrimSpace(w.usageAddURL)
	switch {
	case key == "":
		w.usageAddErr = locales.SettingsUsageKeyRequired()
		w.invalidateSettings()
		return
	case w.usageAddKind == "custom" && url == "":
		w.usageAddErr = locales.SettingsUsageURLRequired()
		w.invalidateSettings()
		return
	}
	account := usageAccount{
		ID:    fmt.Sprintf("%s-%d", w.usageAddKind, time.Now().UnixMilli()),
		Kind:  w.usageAddKind,
		Label: strings.TrimSpace(w.usageAddName),
		Key:   key,
		URL:   url,
	}
	w.settings.UsageAccounts = append(w.settings.UsageAccounts, account)
	w.settings.save()
	w.usageAddOpen = false
	w.refreshUsage()
	w.invalidateSettings()
}

// removeUsageAccount drops an account and reads the plans again.
func (w *workspace) removeUsageAccount(id string) {
	kept := w.settings.UsageAccounts[:0]
	for _, account := range w.settings.UsageAccounts {
		if account.ID != id {
			kept = append(kept, account)
		}
	}
	w.settings.UsageAccounts = kept
	w.settings.save()
	w.refreshUsage()
	w.invalidateSettings()
}

// refreshUsage reads the plans again after the accounts change.
func (w *workspace) refreshUsage() {
	if w.island != nil {
		w.island.usage.refresh()
	}
	if w.usageMenu != nil {
		w.usageMenu.usage.refresh()
	}
}

// settingsCardFill is a grouped card's surface: a step off the page, grey on
// paper and lifted in the dark, as System Settings and Rex group their rows.
// The card is defined by that step, not by a drawn edge.
//
// It is a light step, not the control track's grey: Rex's card measures about
// 5% under its page, where tk.Active is closer to 9% on a warm theme and read
// as a deep grey panel. A dark card lifts 8% toward white, so it stays a step
// above the page rather than a block sunk into it.
func settingsCardFill(tk tokens) style.Color {
	if tk.Dark {
		return tk.Background.MixOklab(style.RGB(0xff, 0xff, 0xff), 0.08)
	}
	return tk.Background.MixOklab(tk.Foreground, 0.05)
}

// settingsTrackFill is the shallow well a switch or a segmented control sits
// in: a step under the card, not the control track's grey. Rex's track is only
// a few levels below its card; tk.Control on a warm theme is near mid grey and
// read as a grey slab under the white capsule.
func settingsTrackFill(tk tokens) style.Color {
	card := settingsCardFill(tk)
	if tk.Dark {
		return card.MixOklab(style.RGB(0xff, 0xff, 0xff), 0.08)
	}
	return card.MixOklab(tk.Foreground, 0.08)
}

// settingsCard is one group of rows: a soft grey panel with a divider between
// each two rows, inset from the panel's sides the way macOS insets them.
//
// It takes neither a border nor the raised shadow stack. System Settings
// groups are surfaces ruled on the page, not cards floating over it; the
// hairline and the shadow under each one read as borders round a border.
func settingsCard(tk tokens, rows func()) {
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardFill(tk))).Children(rows)
}

// settingsCardMotion is a settings card whose height follows its rows: a row
// restored, deleted, or cleaned up leaves with a fading copy while the
// remaining rows slide up into the gap, instead of the whole card snapping
// one row shorter.
func settingsCardMotion(tk tokens, id string, rows func()) {
	card := ui.Column().Key("settings-card:"+id).Style(
		style.Width(style.Fill), style.Radius(10), style.Overflow(style.Clip),
		style.Background(settingsCardFill(tk)),
		// The card is clipped to its bounds, so the leaving copy does not
		// paint over the section label below it while the height eases down.
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: rowMotion, Ease: ui.EaseOut}, Height: true}),
	)
	card.Children(rows)
}

// settingControlSlotKey is a settings row's control identity: its button and
// its progress line are two forms of one control, so a started action fades
// its press into the spinner instead of swapping them between two frames.
type settingControlSlotKey struct{ id string }

func settingControlSlot(id, form string, build func()) {
	el := ui.Row().Key("setting-control:"+id+":"+form).Style(
		style.NoShrink(true),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: chipMotion, Ease: ui.EaseOut},
			Pose:      true,
			Match:     settingControlSlotKey{id},
		}),
		style.Enter(style.Y(2)),
		style.Exit(style.Y(-2)),
	)
	el.Children(build)
}

func cardDivider(tk tokens) {
	// The rule starts at the rows' text and runs to the card's edge, as the
	// divider of a System Settings group does.
	ui.Row().Style(style.Height(1), style.Padding(0, 16, 0, 0)).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(tk.Foreground.Alpha(0.08)))
	})
}

func sectionLabel(tk tokens, title string) {
	ui.Text(title).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(tk.MutedForeground), style.Padding(2, 2, 0, 2))
}

type settingRow struct {
	title  string
	detail string
	on     bool
	toggle func()
}

// toggleRow is a row whose control is a switch. Its state is read as the app
// holds it now, so the switch follows a change made anywhere — the panel's
// own toggle, a file edited by hand — and not only the one it was made with.
type toggleRow struct {
	title  string
	detail string
	// detailFn, when set, is the row's detail as the app has it now.
	detailFn func() string
	on       func() bool
	toggle   func()
}

func (w *workspace) settingRowView(tk tokens, row settingRow) {
	w.toggleRowView(tk, toggleRow{
		title:  row.title,
		detail: row.detail,
		on:     func() bool { return row.on },
		toggle: row.toggle,
	})
}

func (w *workspace) toggleRowView(tk tokens, row toggleRow) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(row.title).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			if row.detailFn != nil {
				ui.Text(w.boundText(row.detailFn)).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
				return
			}
			ui.Text(row.detail).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		w.switchFollow(tk, row.on, row.toggle)
	})
}

// settingActionView is a setting row whose control is a button: same
// title/detail pair, no switch to hold.
func (w *workspace) settingActionView(tk tokens, title, detail, label string, action func()) {
	w.settingActionRow(tk, title, detail, func() {
		settingControlSlot(title, "action", func() {
			outlineButton(tk, label, action)
		})
	})
}

// settingProgressView is settingActionView while its action runs: the button
// gives way to a spinner and the progress it has made, so a batch that takes
// a while says where it is instead of looking stuck.
func (w *workspace) settingProgressView(tk tokens, title, detail, progress string) {
	w.settingActionRow(tk, title, detail, func() {
		settingControlSlot(title, "progress", func() {
			ui.Row().Style(style.Height(28), style.NoShrink(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				worktreeSpinner(tk, progress)
				ui.Text(progress).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.SingleLine(true)).ContentTransition(ui.ContentTransition{Numeric: true})
			})
		})
	})
}

// settingActionRow is the title/detail pair both forms share, with the
// control at the row's right edge.
func (w *workspace) settingActionRow(tk tokens, title, detail string, control func()) {
	ui.Row().Style(style.Padding(10, 16, 10, 16), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.TextColor(tk.Foreground))
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(tk.MutedForeground))
		})
		ui.Spacer()
		control()
	})
}

// outlineButton is the system's push button, sized to sit beside a switch:
// 24pt high, the page's paper with a hairline and a contact shadow, and a
// quiet grey under the pointer. It keeps its size when the row is tight, so
// the label never wraps.
func outlineButton(tk tokens, label string, action func()) {
	outlineButtonFunc(tk, func() string { return label }, action)
}

// outlineButtonFunc is outlineButton whose label follows the app, as a
// button that says it is testing now.
func outlineButtonFunc(tk tokens, label func() string, action func()) {
	fill := tk.Raised
	if tk.Dark {
		fill = tk.Control
	}
	el := ui.Row().Style(
		style.Height(24), style.NoShrink(true), style.Padding(0, 10, 0, 10), style.Radius(6),
		style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.10)),
		style.Cursor(style.CursorPointer),
		style.Shadow(style.BoxShadow{Y: 1, Blur: 1, Color: style.RGB(0, 0, 0).Alpha(0.06)}),
		style.Background(fill),
		style.Hover(style.Background(fill.MixOklab(tk.Foreground, 0.06))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
	)
	el.OnClick(action).Children(func() {
		ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(400), style.TextColor(tk.Foreground), style.SingleLine(true)).OnClick(action)
	})
}

// switchFollow is the system's switch, as SwiftUI draws one on macOS: a
// 38×22 track that is the accent when on and a neutral grey when off, with a
// white thumb that slides over 150ms and carries a contact shadow. The ink
// track it had was a monochrome choice; a macOS switch is the accent, and a
// black one read as a control from another system.
//
// on is the app's answer as it is now, so the switch follows a change made
// anywhere and not only the one it was made with.
func (w *workspace) switchFollow(tk tokens, on func() bool, toggle func()) {
	// The switch starts at the app's answer and keeps the state the user
	// gave it, following the app's own as it changes anywhere else.
	state := ui.NewSignal(ui.Untrack(on))
	followSignal(w, state, on)
	w.switchTrack(tk, state, toggle)
}

func (w *workspace) switchTrack(tk tokens, state *ui.Signal[bool], toggle func()) {
	c := ui.Current()
	anim := ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	accent := ui.Untrack(func() style.Color { return c.Preferences().Accent })
	if accent.A == 0 {
		accent = tk.SystemAccent
	}
	track := ui.Row().Style(
		style.Width(38), style.Height(22), style.Radius(11), style.Padding(2),
		style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			if state.Get() {
				return accent
			}
			return settingsTrackFill(tk)
		}),
		ui.Animate(&ui.Transition{Animation: anim, Colors: true}),
	)
	// The thumb slides between the track's two ends as the state changes,
	// and the whole track is the hit area: the thumb alone left the empty
	// half unclickable.
	pos := ui.AnimateTo(func() float32 {
		if state.Get() {
			return 1
		}
		return 0
	}, anim)
	click := func() {
		state.Set(!state.Peek())
		toggle()
	}
	track.OnClick(click).Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(38), style.Height(22)).OnClick(click)
		ui.Box().Style(style.Width(func() style.Length { return style.Px(pos.Get() * 16) }), style.Height(1)).OnClick(click)
		ui.Box().Style(
			style.Width(18), style.Height(18), style.Radius(9),
			style.Background(style.RGB(255, 255, 255)),
			style.Shadow(
				style.BoxShadow{Y: 1, Blur: 2, Color: style.RGB(0, 0, 0).Alpha(0.18)},
				style.BoxShadow{Blur: 0, Spread: 0.5, Color: style.RGB(0, 0, 0).Alpha(0.06)},
			),
		).OnClick(click)
	})
}

// setLanguage shows the app in the chosen language at once, and keeps it for
// the next launches. The menu is rebuilt so its own labels follow.
func (w *workspace) setLanguage(tag string) {
	if w.settings.Language == tag {
		return
	}
	w.settings.Language = tag
	w.settings.save()
	mygo.App.SetLocale(tag)
	mygo.App.SetMenu(mainMenu(w))
	w.invalidate()
	w.invalidateSettings()
}

// invalidateSettings shows a change of the app's state in the settings
// window: the page follows the revision, so the parts that read the fields
// are made again, and the window paints what is drawn onto it.
func (w *workspace) invalidateSettings() {
	w.revision().Update(func(n uint64) uint64 { return n + 1 })
	if w.settingsWin != nil {
		w.settingsWin.Invalidate()
	}
}

// refreshSettings rebuilds the settings page after a background change.
// Unlike Invalidate, it does not coalesce, so a batch that reports every
// entry does not lose its last update while an earlier frame is pending.
func (w *workspace) refreshSettings() {
	w.revision().Update(func(n uint64) uint64 { return n + 1 })
	if w.settingsWin != nil {
		w.settingsWin.Update(func() {})
	}
}

// openPath hands a file or folder to the Finder, which opens it the way a
// double click would.
func openPath(path string) {
	go func() { _ = exec.Command("open", path).Run() }()
}
