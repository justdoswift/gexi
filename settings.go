package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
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
	// ThemeLight and ThemeDark are the Rex themes picked for each
	// appearance, by name. Empty keeps the neutral chrome and the toolkit's
	// own terminal colours.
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
	// IdleSessionSleepMinutes is how long a hidden session may sit idle
	// before its terminals sleep and free memory; 0 means the default 1.
	IdleSessionSleepMinutes int `json:"idleSessionSleepMinutes"`
	// PiVersion is the agent runtime Sweet App launches. Today that is only
	// sweet-go, the Go harness shipped inside Gexi.app; older values are
	// normalized to it on load.
	PiVersion string `json:"piVersion,omitempty"`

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

	// sweetGoRuntime is the only agent runtime: the Go harness built from
	// justgo and shipped inside Gexi.app.
	sweetGoRuntime = "sweet-go"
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

const (
	idleSessionSleepMinMinutes     = 1
	idleSessionSleepMaxMinutes     = 60
	idleSessionSleepDefaultMinutes = 1
	// idleSessionSleepOffMinutes is the "never sleep hidden sessions" choice.
	idleSessionSleepOffMinutes = 0
)

// idleSessionSleepChoices are the idle-sleep durations the settings picker shows.
var idleSessionSleepChoices = []string{"1", "2", "5", "10", "15", "30", "60"}

func (s appSettings) idleSessionSleepMinutes() int {
	// Zero is the explicit "never" choice, kept apart from a hand-edited
	// out-of-range value, which still falls back to the default.
	if s.IdleSessionSleepMinutes == idleSessionSleepOffMinutes {
		return idleSessionSleepOffMinutes
	}
	if s.IdleSessionSleepMinutes < idleSessionSleepMinMinutes || s.IdleSessionSleepMinutes > idleSessionSleepMaxMinutes {
		return idleSessionSleepDefaultMinutes
	}
	return s.IdleSessionSleepMinutes
}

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
		RestoreScreen:           true,
		PaneStyle:               paneComfortable,
		PiVersion:               sweetGoRuntime,
		Notifications:           true,
		AutoMergePR:             true,
		Island:                  true,
		IdleSessionSleepMinutes: idleSessionSleepDefaultMinutes,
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
	// Only sweet-go remains: an older saved runtime (pi, pi-rust, fx,
	// justgo) is migrated rather than rejected.
	s.PiVersion = sweetGoRuntime
	if s.Appearance != appearanceLight && s.Appearance != appearanceDark {
		s.Appearance = ""
	}
	// A theme the app no longer carries, such as a Ghostty theme saved
	// before the Rex set, falls back to the neutral pair rather than leaving
	// the window without one.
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
	if s.IdleSessionSleepMinutes != idleSessionSleepOffMinutes && (s.IdleSessionSleepMinutes < idleSessionSleepMinMinutes || s.IdleSessionSleepMinutes > idleSessionSleepMaxMinutes) {
		s.IdleSessionSleepMinutes = idleSessionSleepDefaultMinutes
	}
	// Remote access needs the code clients pair with; a settings file from
	// before the feature, or a hand-edited one, gets a fresh code.
	if s.RemoteEnabled && len(s.RemoteCode) != 6 {
		s.RemoteCode = newPairingCode()
		s.RemoteCodeAt = time.Now().Format(time.RFC3339)
	}
	s.healIslandProvider()
	sidebarMaterial = s.SidebarMaterial
	return s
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
	settingsAgents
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
	{"leaf", locales.SettingsAgent},
	{"themes", locales.SettingsThemes},
	{"bell", locales.SettingsNotifications},
	{"monitor", locales.SettingsRemote},
	{"file-lock", locales.SettingsPermissions},
	{"keyboard", locales.SettingsKeyboard},
	{"branch", locales.SettingsWorktrees},
	{"folder", locales.SettingsArchive},
	{"sliders", locales.SettingsAdvanced},
}

// openSettings shows the settings window, or focuses it when it is open.
func (w *workspace) openSettings() {
	// The checkouts on disk change outside this window, so each open reads
	// them again rather than trusting the last visit.
	w.worktreesScanned = false
	// Sweet's releases and install can change while the window is closed, so
	// opening on the Agent page reads them again too.
	if w.settingsTab == settingsAgents {
		w.refreshSweet()
		w.refreshSweetStats()
		w.loadSweetAutoCompact()
	}
	if w.settingsWin != nil {
		w.settingsWin.Show()
		w.settingsWin.Focus()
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
	w.settingsWin.OnShow(func() { w.settingsWin.Invalidate() })
	w.settingsWin.OnClosed(func() {
		w.settingsWin = nil
		w.settingsShown = false
		// A confirmation left pending when the window closes must not
		// greet the next visit.
		w.clearArchivedEntries = nil
		w.archivedDeleteID = ""
	})
}

func (w *workspace) settingsView(c *ui.Context) {
	tk := w.tokens(c)
	// The rail leaves the window's material bare, as the main window's
	// sidebar does; the form's column is the theme's paper, opaque, so its
	// rows keep their contrast over the glass.
	root := ui.Row(c).Fill()
	if !liquid(c) {
		root = root.Background(tk.Background)
	}
	// The page fades and grows in as the window comes up, as the dialogs on
	// the main window do: the first frame places it a touch small, and the
	// frame after lets it settle into the window.
	pose := ui.Pose{}
	if !w.settingsShown {
		w.settingsShown = true
		pose = ui.Pose{Fade: 1, Scale: 0.985}
		c.After(time.Millisecond)
	}
	root = root.AnimatePose(pose, ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut})
	root.Children(func() {
		w.settingsSidebar(c, tk)
		// The form's paper meets the rail at a hairline, as System Settings'
		// sidebar does, so the two surfaces read as two panes of one window.
		// On dark Liquid Glass the form is its own sheet of native glass,
		// matching the pane cards of the main window.
		form := ui.Column(c).Fill()
		if liquid(c) && tk.Dark {
			form = form.Material(paneGlass(tk))
		} else {
			form = form.Background(tk.Background)
		}
		form = form.BorderWidth(0, 1, 0, 0).BorderColor(tk.Border)
		form.Children(func() {
			// The band above the form drags the window, so the whole top of
			// the window moves it, not only the sidebar.
			ui.Row(c).Height(headerHeight).DragWindow()
			ui.Scroll(c).Fill().Children(func() {
				ui.Column(c).FillWidth().Padding(20, 28, 32, 28).Gap(16).Children(func() {
					ui.Text(c, settingsTabs[w.settingsTab].title()).FontSize(17).
						FontWeight(600).TextColor(tk.Foreground)
					// A page replaces the last one with a short crossfade, as
					// the canvas swaps sessions, instead of in one frame.
					page := ui.Column(c).Key(w.settingsTab).FillWidth().Gap(16).
						Transition(ui.ElementTransition{
							Duration: settingsTabMotion,
							Ease:     ui.EaseOut,
							Enter:    &ui.Motion{Opacity: 0},
							Exit:     &ui.Motion{Opacity: 0},
							Colors:   true,
						})
					page.Children(func() { w.settingsPage(c, tk) })
				})
			})
		})
	})
	// The page's own alerts sit over it, in the same glass frame as the
	// dialogs on the main window.
	ui.Modal(c, &w.usageAddOpen, func() { w.usageAddDialog(c, tk) })
}

// settingsSidebar is the window's left rail: the pages above, the config
// file's door below.
func (w *workspace) settingsSidebar(c *ui.Context, tk tokens) {
	side := ui.Column(c).Width(196).FillHeight().Padding(0, 10, 10, 10)
	if !liquid(c) {
		side = side.Background(tk.Muted)
	} else if tk.Dark {
		side = side.LinearGradient(darkSideGradient(tk))
	}
	side.Children(func() {
		ui.Row(c).Height(headerHeight).DragWindow()
		// One tab stop for the pages: Tab enters the list, the arrows move
		// between the pages, and Enter opens the one it is on.
		ui.Column(c).FillWidth().Gap(1).FocusGroup(ui.Vertical).Children(func() {
			w.settingsTabCapsule(c, tk)
			for i := range settingsTabs {
				w.settingsTabRow(c, tk, i)
			}
		})
		ui.Spacer(c)
		w.sidebarAction(c, tk, locales.SettingsOpenConfig(), func() { openPath(settingsPath()) })
	})
}

// settingsTabCapsule is the chosen page's surface: one element that slides
// between the rows, as a segmented control's thumb does. Each row used to
// paint its own, so the selection jumped a slot while the app's segmented
// controls slid.
func (w *workspace) settingsTabCapsule(c *ui.Context, tk tokens) {
	const pitch = sidebarRowHeight + 1 // the list's gap
	cap := ui.Box(c).Absolute().Left(0).Right(0).Height(sidebarRowHeight).
		Radius(sidebarRowRadius()).ZIndex(-1)
	top := float32(w.settingsTab) * pitch
	cap = cap.Top(cap.Animate("settingsTab", top, settingsTabMotion))
	// The capsule is a box with nothing in it, and the system's material over
	// an empty box samples nothing: it drew as a neutral grey rather than the
	// warm paper a chosen row wears. It takes that paper's own recipe instead,
	// as the rows do when the window is not glass.
	fill := tk.Raised
	if tk.Dark {
		fill = tk.Foreground.Alpha(0.10)
	}
	cap = lit(lifted(cap.Background(fill), tk), tk)
}

func (w *workspace) settingsTabRow(c *ui.Context, tk tokens, i int) {
	selected := w.settingsTab == i
	color := tk.MutedForeground
	// The tab is the main sidebar's row: a 32pt capsule, so the rail's
	// chosen page reads as the same kind of control as a chosen session.
	// Its surface is the capsule above the rows, so this one only says the
	// page is chosen; the pointer's wash would paint over that capsule.
	row := ui.ButtonBase(c).Height(sidebarRowHeight).FillWidth().Padding(0, 8, 0, 8).Gap(8).
		Radius(sidebarRowRadius()).Justify(ui.Start).AlignItems(ui.Center).
		Label(settingsTabs[i].title()).Role(ui.RoleTab).AccessSelected(selected)
	switch {
	case selected:
		color = tk.Foreground
	case row.Hovered():
		color = tk.Foreground
		if liquid(c) {
			row = rowSkin(row, c, tk)
		} else {
			row = row.Background(tk.Active)
		}
	}
	pick := func() {
		if w.settingsTab == i {
			return
		}
		w.settingsTab = i
		if i == settingsAgents {
			w.refreshSweet()
			w.refreshSweetStats()
			w.loadSweetAutoCompact()
		}
		w.invalidateSettings()
	}
	row.OnClick(pick).Children(func() {
		if src := iconSource(settingsTabs[i].icon, colorHex(color)); src != nil {
			ui.Image(c, src).Width(15).Height(15)
		}
		// 400 rather than 300: the pages are 13pt, and the weight that
		// separated them from the content made them look faded instead.
		ui.Text(c, settingsTabs[i].title()).FontSize(13).FontWeight(400).
			TextColor(color)
		ui.Spacer(c)
	})
}

// sidebarAction is the quiet text button under the pages.
func (w *workspace) sidebarAction(c *ui.Context, tk tokens, label string, action func()) {
	color := tk.MutedForeground
	el := ui.Row(c).Height(28).FillWidth().Padding(0, 8, 0, 8).
		Radius(chromeRadius).Cursor(ui.CursorPointer)
	if el.Hovered() {
		color = tk.Foreground
		el = controlWash(c, el, tk, 0.08, tk.Active)
	}
	el.OnClick(action).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(400).TextColor(color).OnClick(action)
	})
}

func (w *workspace) settingsPage(c *ui.Context, tk tokens) {
	switch w.settingsTab {
	case settingsUsage:
		w.usagePage(c, tk)
	case settingsAgents:
		w.agentsPage(c, tk)
	case settingsThemes:
		w.themesPage(c, tk)
	case settingsNotifications:
		w.notificationsPage(c, tk)
	case settingsRemote:
		w.remotePage(c, tk)
	case settingsPermissions:
		w.permissionsPage(c, tk)
	case settingsKeyboard:
		w.keyboardPage(c, tk)
	case settingsWorktrees:
		w.worktreesPage(c, tk)
	case settingsArchive:
		w.archiveSessionsPage(c, tk)
	case settingsAdvanced:
		w.advancedPage(c, tk)
	default:
		w.generalPage(c, tk)
	}
}

func (w *workspace) generalPage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsGeneralSessions())
	settingsCard(c, tk, func() {
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsRestoreScreen(),
			detail: locales.SettingsRestoreScreenDetail(),
			on:     w.settings.RestoreScreen,
			toggle: func() {
				w.settings.RestoreScreen = !w.settings.RestoreScreen
				w.settings.save()
				w.scheduleSave()
			},
		})
		cardDivider(c, tk)
		w.idleSessionSleepRow(c, tk)
	})

	sectionLabel(c, tk, locales.SettingsGeneralInterface())
	settingsCard(c, tk, func() {
		w.paneStyleRow(c, tk)
		cardDivider(c, tk)
		w.appearanceRow(c, tk)
		cardDivider(c, tk)
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsLiquidGlass(),
			detail: locales.SettingsLiquidGlassDetail(),
			on:     w.settings.SidebarMaterial,
			toggle: func() {
				w.settings.SidebarMaterial = !w.settings.SidebarMaterial
				sidebarMaterial = w.settings.SidebarMaterial
				w.settings.save()
				w.updateChrome()
				w.invalidate()
				w.invalidateSettings()
			},
		})
		cardDivider(c, tk)
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsShowSidebar(),
			detail: locales.SettingsShowSidebarDetail(),
			on:     !w.settings.SidebarCollapsed,
			toggle: func() {
				w.settings.SidebarCollapsed = !w.settings.SidebarCollapsed
				w.settings.save()
				w.invalidate()
			},
		})
		cardDivider(c, tk)
		w.languageRow(c, tk)
	})

	sectionLabel(c, tk, locales.SettingsTerminal())
	settingsCard(c, tk, func() {
		w.terminalFontRow(c, tk)
		cardDivider(c, tk)
		w.terminalFontSizeRow(c, tk)
		cardDivider(c, tk)
		w.terminalScrollbackRow(c, tk)
	})
}

func (w *workspace) usagePage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsUsageDisplay())
	settingsCard(c, tk, func() {
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsUsageIsland(),
			detail: locales.SettingsUsageIslandDetail(),
			on:     w.settings.Island,
			toggle: func() {
				w.settings.Island = !w.settings.Island
				w.settings.save()
				if w.settings.Island {
					w.startUsage()
				} else {
					w.stopUsage()
				}
			},
		})
		if nativeNotch().Has {
			cardDivider(c, tk)
			w.usageStyleRow(c, tk)
			if w.usageStyle() == usageStyleNotch {
				cardDivider(c, tk)
				w.islandUnitRow(c, tk)
			}
		}
	})
	// The accounts are their own group, apart from how the usage is shown.
	sectionLabel(c, tk, locales.SettingsUsageProviders())
	settingsCard(c, tk, func() {
		for i, account := range w.settings.UsageAccounts {
			if i > 0 {
				cardDivider(c, tk)
			}
			w.usageAccountRow(c, tk, account)
		}
		if len(w.settings.UsageAccounts) > 0 {
			cardDivider(c, tk)
		}
		ui.Row(c).Padding(10, 16, 10, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.SettingsUsageAddRow()).FontSize(13).TextColor(tk.Foreground)
			ui.Spacer(c)
			outlineButton(c, tk, locales.SettingsUsageAddConfirm(), w.openUsageAdd)
		})
	})
}

func (w *workspace) notificationsPage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsNotifications())
	settingsCard(c, tk, func() {
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsDesktopNotifications(),
			detail: locales.SettingsDesktopNotificationsDetail(),
			on:     w.settings.Notifications,
			toggle: func() {
				w.settings.Notifications = !w.settings.Notifications
				w.settings.save()
			},
		})
		cardDivider(c, tk)
		w.settingActionView(c, tk,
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
func (w *workspace) remotePage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsRemoteThisMac())
	settingsCard(c, tk, func() {
		// A listener that could not open is only the whole story when the
		// tailnet is not serving either: with it up, the LAN port is one of
		// two ways in, and a taken port is not "remote access is broken".
		detail := locales.SettingsRemoteAllowDetail()
		if w.remoteErr != "" {
			if _, on := w.tailnetState(); !on {
				detail = locales.SettingsRemoteFailed(w.remoteErr)
			}
		}
		w.settingRowView(c, tk, settingRow{
			title:  locales.SettingsRemoteAllow(),
			detail: detail,
			on:     w.settings.RemoteEnabled,
			toggle: func() { w.setRemoteEnabled(!w.settings.RemoteEnabled) },
		})
		if !w.remoteServerNeeded() {
			return
		}
		cardDivider(c, tk)
		w.tailnetRow(c, tk)
		// A tailnet that is up needs nothing else here. One that is not
		// keeps the code and the LAN address folded behind a single row:
		// the usual answer is "sign in", and the other two are the way in
		// when the tailnet is not an option.
		if _, on := w.tailnetState(); on {
			return
		}
		cardDivider(c, tk)
		w.remoteFallbackRow(c, tk)
		if w.remoteFallback {
			cardDivider(c, tk)
			w.remoteCodeRow(c, tk)
			cardDivider(c, tk)
			w.remoteAddressRow(c, tk)
		}
	})

	// One list of Macs: the tailnet's, the ones already paired, and the door
	// to another one. Splitting them into three sections made the page read
	// like a form when the answer is usually one row.
	sectionLabel(c, tk, locales.SettingsRemoteHosts())
	settingsCard(c, tk, func() {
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
			// A Mac already paired is listed once, under the hosts below:
			// the tailnet list is what can be added, and a name that appears
			// twice with two different buttons reads as two Macs.
			if added[entry.Address] {
				continue
			}
			if rows > 0 {
				cardDivider(c, tk)
			}
			rows++
			ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
				ui.Column(c).Gap(1).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, entry.Name).FontSize(13).TextColor(tk.Foreground).SingleLine()
						if !entry.Online {
							ui.Text(c, locales.SettingsTailnetOffline()).FontSize(10).
								TextColor(tk.MutedForeground)
						}
					})
					ui.Text(c, entry.Address).FontSize(11).
						TextColor(tk.MutedForeground).SingleLine()
				})
				ui.Spacer(c)
				outlineButton(c, tk, locales.SettingsTailnetAdd(), func() {
					w.addTailnetHost(entry)
				})
			})
		}
		for _, entry := range w.settings.RemoteHosts {
			host := entry
			if rows > 0 {
				cardDivider(c, tk)
			}
			rows++
			ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
				ui.Column(c).Gap(1).Children(func() {
					ui.Text(c, host.Name).FontSize(13).TextColor(tk.Foreground)
					ui.Text(c, remoteAddressLabel(host)).FontSize(11).TextColor(tk.MutedForeground)
				})
				ui.Spacer(c)
				outlineButton(c, tk, locales.SettingsRemoteOpen(), func() {
					w.openRemoteHost(host)
				})
				outlineButton(c, tk, locales.SettingsRemoteRemove(), func() {
					w.removeRemoteHost(host.Address)
					w.invalidateSettings()
				})
			})
		}
		if rows == 0 {
			hint := ""
			if state, on := w.tailnetState(); on {
				hint = locales.SettingsTailnetEmpty()
			} else {
				hint = state
			}
			r := ui.Row(c).Padding(10, 16, 10, 16).AlignItems(ui.Center)
			if hint != "" {
				r = r.Tooltip(hint)
			}
			r.Children(func() {
				ui.Text(c, locales.SettingsRemoteNoHosts()).FontSize(12).
					TextColor(tk.MutedForeground).SingleLine()
			})
		}
		// A click on a row that could not connect says why here: the row has
		// no dialog of its own to report into.
		if w.hostErr != "" && !w.hostOpen {
			cardDivider(c, tk)
			ui.Row(c).Padding(10, 16, 10, 16).Children(func() {
				ui.Text(c, w.hostErr).FontSize(11).TextColor(tk.Waiting).SingleLine()
			})
		}
		cardDivider(c, tk)
		ui.Row(c).Padding(10, 16, 10, 16).Children(func() {
			ui.Text(c, locales.SettingsRemoteAddHost()).FontSize(13).
				TextColor(tk.Foreground)
			ui.Spacer(c)
			outlineButton(c, tk, locales.SettingsRemoteAdd(), func() { w.openHostDialog() })
		})
	})

	// Paired devices are what may reach this Mac: a Mac on the tailnet still
	// needs one, so the list stays where it can be revoked.
	if len(w.settings.RemoteDevices) > 0 {
		sectionLabel(c, tk, locales.SettingsRemoteDevices())
		settingsCard(c, tk, func() {
			for i, device := range w.settings.RemoteDevices {
				if i > 0 {
					cardDivider(c, tk)
				}
				id := device.ID
				ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
					ui.Column(c).Gap(1).Children(func() {
						ui.Text(c, device.Name).FontSize(13).TextColor(tk.Foreground)
						ui.Text(c, remotePairedLabel(device.PairedAt)).FontSize(11).
							TextColor(tk.MutedForeground)
					})
					ui.Spacer(c)
					outlineButton(c, tk, locales.SettingsRemoteRemove(), func() {
						w.removeRemoteDevice(id)
						w.invalidateSettings()
					})
				})
			}
		})
	}
}

// remoteCodeRow shows the six digits a client pairs with, or one button that
// makes them: an expired code has nothing to show, so the row does not draw
// dashes and an apology for them.
func (w *workspace) remoteCodeRow(c *ui.Context, tk tokens) {
	fresh := codeFresh(w.settings.RemoteCodeAt)
	detail := locales.SettingsRemoteCodeDetail()
	if fresh {
		detail += " " + locales.SettingsRemoteCodeValid()
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(12).AlignItems(ui.Center).
		Tooltip(detail).Children(func() {
		ui.Text(c, locales.SettingsRemoteCode()).FontSize(13).
			TextColor(tk.Foreground)
		ui.Spacer(c)
		if fresh {
			ui.Text(c, w.settings.RemoteCode).Font("SF Mono, Menlo, monospace").
				FontSize(18).TextColor(tk.Foreground)
		}
		outlineButton(c, tk, locales.SettingsRemoteRegenerate(), func() {
			w.regenerateRemoteCode()
		})
	})
}

// remoteFallbackRow is the one line that opens the other way in: a code and
// a LAN address, for a device the tailnet cannot vouch for. It is folded by
// default so the page stays two rows on the usual path.
func (w *workspace) remoteFallbackRow(c *ui.Context, tk tokens) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(12).AlignItems(ui.Center).
		Tooltip(locales.SettingsRemoteFallbackDetail()).Children(func() {
		ui.Text(c, locales.SettingsRemoteFallback()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		label := locales.SettingsRemoteFallbackShow()
		if w.remoteFallback {
			label = locales.SettingsRemoteFallbackHide()
		}
		outlineButton(c, tk, label, func() {
			w.remoteFallback = !w.remoteFallback
			w.invalidateSettings()
		})
	})
}

// remoteAddressRow says where another Mac dials this one. Without it the
// page told the user to allow access and gave a code, but never an address
// to type on the other side, so the same network could not be used by hand
// when the tailnet was not there.
func (w *workspace) remoteAddressRow(c *ui.Context, tk tokens) {
	addrs := lanAddresses()
	detail := locales.SettingsRemoteAddressDetail()
	if len(addrs) == 0 {
		detail = locales.SettingsRemoteNoAddress()
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(12).AlignItems(ui.Center).
		Tooltip(detail).Children(func() {
		ui.Text(c, locales.SettingsRemoteAddress()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		if len(addrs) > 0 {
			ui.Text(c, addrs[0]).Font("SF Mono, Menlo, monospace").
				FontSize(12).TextColor(tk.Foreground).SingleLine()
		} else {
			ui.Text(c, "—").FontSize(12).TextColor(tk.MutedForeground).SingleLine()
		}
	})
}
func (w *workspace) keyboardPage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsShortcuts())
	settingsCard(c, tk, func() {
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
				cardDivider(c, tk)
			}
			ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
				ui.Text(c, row[0]).FontSize(13).TextColor(tk.Foreground)
				ui.Spacer(c)
				ui.Text(c, row[1]).FontSize(12).TextColor(tk.MutedForeground)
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
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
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

func (w *workspace) advancedPage(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsStorage())
	settingsCard(c, tk, func() {
		w.pathRow(c, tk, locales.SettingsSocketPath(), socketPath())
		cardDivider(c, tk)
		ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, locales.SettingsDataFolder()).FontSize(13).TextColor(tk.Foreground)
				ui.Text(c, abbreviate(supportDir())).FontSize(11).
					TextColor(tk.MutedForeground).SingleLine().Selectable()
			})
			ui.Spacer(c)
			outlineButton(c, tk, locales.SettingsOpenFolder(), func() { openPath(supportDir()) })
		})
		cardDivider(c, tk)
		ui.Row(c).Padding(10, 16, 10, 16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.SettingsVersion()).FontSize(13).TextColor(tk.Foreground)
			ui.Spacer(c)
			ui.Text(c, Version).FontSize(12).TextColor(tk.MutedForeground).Selectable()
		})
	})

	// 0.1.0 is a new line, published as a pre-release, so the update check
	// never offers it. This is the way across, and 0.1.0 offers the way
	// back.
	sectionLabel(c, tk, locales.SettingsNewLine())
	settingsCard(c, tk, func() {
		if w.installingNewLine.Load() {
			w.settingProgressView(c, tk,
				locales.SettingsNewLine(),
				locales.SettingsNewLineDetail(),
				w.newLineProgress,
			)
			return
		}
		w.settingActionView(c, tk,
			locales.SettingsNewLine(),
			locales.SettingsNewLineDetail(),
			locales.SettingsNewLineAction(),
			w.installNewLine,
		)
	})
}

// pathRow shows a path the user can copy, with no control beside it.
func (w *workspace) pathRow(c *ui.Context, tk tokens, title, path string) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).TextColor(tk.Foreground)
			ui.Text(c, abbreviate(path)).FontSize(11).TextColor(tk.MutedForeground).
				SingleLine().Selectable()
		})
	})
}

// paneStyleRow is the segmented switch between the two pane layouts.
func (w *workspace) paneStyleRow(c *ui.Context, tk tokens) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
		ui.Text(c, locales.SettingsPaneStyle()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		w.segmented(c, tk, []segment{
			{value: paneComfortable, label: locales.PaneComfortable()},
			{value: paneCompact, label: locales.PaneCompact()},
		}, w.settings.PaneStyle, func(value string) {
			w.settings.PaneStyle = value
			w.settings.save()
			w.invalidate()
		})
	})
}

// appearanceRow pins the app's light or dark look, or follows the system's.
func (w *workspace) appearanceRow(c *ui.Context, tk tokens) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
		ui.Text(c, locales.SettingsAppearance()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		w.segmented(c, tk, []segment{
			{value: "", label: locales.AppearanceAutomatic()},
			{value: appearanceLight, label: locales.AppearanceLight()},
			{value: appearanceDark, label: locales.AppearanceDark()},
		}, w.settings.Appearance, w.setAppearance)
	})
}

// setAppearance saves the choice and hands it to mygo, which restyles every
// window — the main one and this settings window — on the spot.
func (w *workspace) setAppearance(value string) {
	w.settings.Appearance = value
	w.settings.save()
	mygo.Theme.SetSource(appearanceSource(value))
	w.syncAgentThemeFile()
	// The agents' own themes are a preference, not a path into this build, so
	// a dev build hands the switch on too.
	syncAgentThemes()
}

// languageRow pins the app's language, or leaves it to the system's.
func (w *workspace) languageRow(c *ui.Context, tk tokens) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
		ui.Text(c, locales.SettingsLanguage()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		w.segmented(c, tk, []segment{
			{value: "", label: locales.MenuLanguageSystem()},
			{value: "en", label: "English"},
			{value: "zh-Hans", label: "简体中文"},
		}, w.settings.Language, w.setLanguage)
	})
}

// usageStyleRow picks where usage shows: the notch island, or a menu bar
// menu. Only a Mac with a notch offers the island.
func (w *workspace) usageStyleRow(c *ui.Context, tk tokens) {
	notch := locales.UsageStyleNotch()
	menu := locales.UsageStyleMenu()
	labels := []string{notch, menu}
	ids := map[string]string{notch: usageStyleNotch, menu: usageStyleMenu}
	if w.usageStyleSeen == "" {
		w.usageStyleChoice = menu
		if w.usageStyle() == usageStyleNotch {
			w.usageStyleChoice = notch
		}
		w.usageStyleSeen = w.usageStyleChoice
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center).
		Tooltip(locales.SettingsUsageStyleDetail()).Children(func() {
		ui.Text(c, locales.SettingsUsageStyle()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		settingSelect(c, tk, &w.usageStyleChoice, labels)
	})
	if w.usageStyleChoice == w.usageStyleSeen {
		return
	}
	w.usageStyleSeen = w.usageStyleChoice
	w.settings.UsageStyle = ids[w.usageStyleChoice]
	w.settings.save()
	w.stopUsage()
	if w.settings.Island {
		w.startUsage()
	}
	w.invalidateSettings()
}

// islandUnitRow picks what the notch reads: the share of the allowance
// left, or what is left of it in dollars. A plan that reports no dollars
// keeps its share whichever way this is set.
func (w *workspace) islandUnitRow(c *ui.Context, tk tokens) {
	percent := locales.IslandUnitPercent()
	dollars := locales.IslandUnitDollars()
	labels := []string{percent, dollars}
	if w.islandUnitSeen == "" {
		w.islandUnitChoice = percent
		if w.settings.islandMoney() {
			w.islandUnitChoice = dollars
		}
		w.islandUnitSeen = w.islandUnitChoice
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center).
		Tooltip(locales.SettingsIslandUnitDetail()).Children(func() {
		ui.Text(c, locales.SettingsIslandUnit()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		settingSelect(c, tk, &w.islandUnitChoice, labels)
	})
	if w.islandUnitChoice == w.islandUnitSeen {
		return
	}
	w.setIslandMoney(w.islandUnitChoice == dollars)
}

// setIslandMoney switches what the notch reads and keeps both places that
// offer the choice — the settings row and the panel's own toggle — in step.
func (w *workspace) setIslandMoney(money bool) {
	w.settings.IslandUnit = ""
	w.islandUnitChoice = locales.IslandUnitPercent()
	if money {
		w.settings.IslandUnit = islandUnitMoney
		w.islandUnitChoice = locales.IslandUnitDollars()
	}
	w.islandUnitSeen = w.islandUnitChoice
	w.settings.save()
	if w.island != nil && w.island.win != nil {
		w.island.win.Invalidate()
	}
	w.invalidateSettings()
}

// settingSelect is the pop-up button a settings row uses, as Rex and System
// Settings draw one on macOS: the chosen value and a small round up/down
// arrow at the row's end, with the app's own glass menu below it rather than
// the toolkit's flat panel.
func settingSelect(c *ui.Context, tk tokens, selected *string, options []string) {
	sel := ui.SelectBase(c, selected)
	// A settings row's pop-up is not a bezel: it is the chosen value and a
	// small round arrow at the row's end, as Rex and System Settings draw it.
	trigger := sel.Trigger.Height(26).Padding(0, 2).Gap(8).
		Justify(ui.SpaceBetween).AlignItems(ui.Center)
	trigger.Children(func() {
		ui.Text(c, *selected).FontSize(12.5).TextColor(tk.Foreground).SingleLine()
		circle := ui.Row(c).Width(20).Height(20).Radius(10).Center().
			Background(tk.Foreground.Alpha(0.05))
		if trigger.Hovered() {
			circle = circle.Background(tk.Foreground.Alpha(0.10))
		}
		circle.Children(func() {
			// The two chevrons of a pop-up button, drawn in one box so they
			// share a width, a height and the gap between them; two stacked
			// icons clipped unevenly above and below the mark.
			ui.Box(c).Width(10).Height(10).Draw(func(p *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				var up, down ui.Path
				up.MoveTo(cx-3.5, cy-1.4).LineTo(cx, cy-4.4).LineTo(cx+3.5, cy-1.4)
				down.MoveTo(cx-3.5, cy+1.4).LineTo(cx, cy+4.4).LineTo(cx+3.5, cy+1.4)
				p.StrokePath(&up, 1.2, tk.MutedForeground)
				p.StrokePath(&down, 1.2, tk.MutedForeground)
			})
		})
	})
	selectMenu(c, tk, sel, options, selected)
}

// selectMenu is a select's popup: the app's own glass rather than the
// toolkit's flat panel, with a check beside the chosen option.
func selectMenu(c *ui.Context, tk tokens, sel ui.SelectParts[string], options []string, selected *string) {
	accent := c.Preferences().Accent
	if accent.A == 0 {
		accent = tk.SystemAccent
	}
	sel.Popup(func(panel ui.Element) {
		panel = panel.Radius(12).NoShadow().
			Shadow(0, 8, 24, -4, ui.RGB(0, 0, 0).Alpha(0.18))
		if liquid(c) {
			// A menu floats over the page, not over the desktop: the shader
			// glass frosts the settings form behind it, as a native menu
			// frosts the window under it, where the system's own glass would
			// sample what is under the window and come out the colour of the
			// app behind it.
			panel = panel.Border(1, ui.Transparent).Material(noticeGlassLit(tk))
			panel = lit(panel, tk)
		} else {
			panel = panel.Background(tk.Background).Border(1, tk.Border)
		}
		panel = panel.Padding(4)
		panel.Children(func() {
			ui.Scroll(c).MaxHeight(420).FillWidth().Children(func() {
				for _, opt := range options {
					item := sel.Item(opt).Height(24).FillWidth().Padding(0, 8).Radius(7).
						Gap(6).AlignItems(ui.Center)
					color := tk.Foreground
					if item.Highlighted() {
						item = item.Background(accent)
						color = ui.RGB(255, 255, 255)
					}
					mark := ""
					if opt == *selected {
						mark = "✓"
					}
					item.Children(func() {
						ui.Text(c, mark).Width(12).FontSize(11).TextColor(color)
						ui.Text(c, opt).FontSize(12.5).TextColor(color).SingleLine()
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
func (w *workspace) terminalFontRow(c *ui.Context, tk tokens) {
	if w.terminalFontSeen == "" {
		w.terminalFontChoice = w.settings.TerminalFont
		if w.terminalFontChoice == "" {
			w.terminalFontChoice = terminalFont
		}
		w.terminalFontSeen = w.terminalFontChoice
	}
	apply := false
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center).
		Tooltip(locales.SettingsTerminalFontDetail()).Children(func() {
		ui.Text(c, locales.SettingsTerminalFont()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		in := ui.TextInput(c, &w.terminalFontChoice).Width(240).Height(26).
			FontSize(12).Padding(0, 8).Radius(7).
			Background(tk.Foreground.Alpha(0.05)).
			Border(1, tk.Foreground.Alpha(0.12)).
			Placeholder(terminalFont).PlaceholderColor(tk.MutedForeground).
			FocusRingColor(alpha(tk.Foreground, 0.35))
		apply = in.Submitted() || (w.terminalFontFocus && !in.Focused())
		w.terminalFontFocus = in.Focused()
		if w.fontPickSeen == "" {
			w.fontPickChoice = w.terminalFontChoice
			w.fontPickSeen = w.fontPickChoice
		}
		sel := ui.SelectBase(c, &w.fontPickChoice)
		trigger := sel.Trigger.Width(26).Height(26).Radius(7).Center().
			Background(tk.Foreground.Alpha(0.05)).
			Border(1, tk.Foreground.Alpha(0.12)).
			Label(locales.SettingsTerminalFontPick())
		if trigger.Hovered() {
			trigger = trigger.Background(tk.Foreground.Alpha(0.10))
		}
		trigger.Children(func() {
			if src := iconSource("chevron-down", colorHex(tk.MutedForeground)); src != nil {
				ui.Image(c, src).Width(11).Height(11).IgnoreInput(true)
			}
		})
		selectMenu(c, tk, sel, terminalFontChoices(w.terminalFontChoice), &w.fontPickChoice)
		if w.fontPickChoice != w.fontPickSeen {
			w.fontPickSeen = w.fontPickChoice
			w.terminalFontChoice = w.fontPickChoice
			apply = true
		}
	})
	if !apply || w.terminalFontChoice == w.terminalFontSeen {
		return
	}
	family := strings.TrimSpace(w.terminalFontChoice)
	if family == terminalFont {
		family = ""
	}
	if family == "" {
		w.terminalFontChoice = terminalFont
	}
	w.terminalFontSeen = w.terminalFontChoice
	w.fontPickChoice = w.terminalFontChoice
	w.fontPickSeen = w.terminalFontChoice
	w.settings.TerminalFont = family
	w.settings.save()
	w.applyTerminalFont()
}

// terminalFontSizeRow is the terminal's text size, in the range the picker
// offers.
func (w *workspace) terminalFontSizeRow(c *ui.Context, tk tokens) {
	if w.terminalSizeSeen == "" {
		w.terminalSizeChoice = strconv.Itoa(int(w.terminalFontSize()))
		w.terminalSizeSeen = w.terminalSizeChoice
	}
	ui.Row(c).Padding(10, 16, 10, 16).Gap(16).Children(func() {
		ui.Text(c, locales.SettingsTerminalFontSize()).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		settingSelect(c, tk, &w.terminalSizeChoice, terminalFontSizes)
	})
	if w.terminalSizeChoice == w.terminalSizeSeen {
		return
	}
	w.terminalSizeSeen = w.terminalSizeChoice
	size, err := strconv.Atoi(w.terminalSizeChoice)
	if err != nil {
		return
	}
	w.settings.TerminalFontSize = float32(size)
	w.settings.save()
	w.applyTerminalFont()
}

// terminalScrollbackRow picks how much output a pane keeps above its
// screen. The terminals already open hold the history they were made with,
// so the choice lands in the panes opened from then on.
func (w *workspace) terminalScrollbackRow(c *ui.Context, tk tokens) {
	if w.terminalScrollbackSeen == "" {
		w.terminalScrollbackChoice = strconv.Itoa(w.settings.terminalScrollback())
		w.terminalScrollbackSeen = w.terminalScrollbackChoice
	}
	w.settingActionRow(c, tk,
		locales.SettingsTerminalScrollback(),
		locales.SettingsTerminalScrollbackDetail(), func() {
			settingSelect(c, tk, &w.terminalScrollbackChoice, terminalScrollbackChoices)
		})
	if w.terminalScrollbackChoice == w.terminalScrollbackSeen {
		return
	}
	w.terminalScrollbackSeen = w.terminalScrollbackChoice
	mb, err := strconv.Atoi(w.terminalScrollbackChoice)
	if err != nil {
		return
	}
	w.settings.TerminalScrollback = mb
	w.settings.save()
}

// idleSessionSleepRow picks how long hidden sessions stay in memory before
// they sleep and free their terminals. The sleeper reads this setting on its
// next check, so a change applies without restarting.
func (w *workspace) idleSessionSleepRow(c *ui.Context, tk tokens) {
	if w.idleSleepSeen == "" {
		w.idleSleepChoice = strconv.Itoa(w.settings.idleSessionSleepMinutes())
		w.idleSleepSeen = w.idleSleepChoice
	}
	w.settingActionRow(c, tk,
		locales.SettingsIdleSleep(),
		locales.SettingsIdleSleepDetail(), func() {
			settingSelect(c, tk, &w.idleSleepChoice, idleSessionSleepChoices)
		})
	if w.idleSleepChoice == w.idleSleepSeen {
		return
	}
	w.idleSleepSeen = w.idleSleepChoice
	minutes, err := strconv.Atoi(w.idleSleepChoice)
	if err != nil {
		return
	}
	w.settings.IdleSessionSleepMinutes = minutes
	w.settings.save()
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
func (w *workspace) segmented(c *ui.Context, tk tokens, options []segment, selected string, pick func(string)) {
	// The track is one tab stop and its options a radio group: Tab enters
	// at the chosen one, the arrows move between them, and Enter chooses.
	sunken(ui.Row(c).Height(28).Padding(2).Radius(14).Background(settingsTrackFill(tk)).Gap(2).
		FocusGroup(ui.Horizontal), tk).
		Children(func() {
			for _, opt := range options {
				w.segmentButton(c, tk, opt, opt.value == selected, pick)
			}
		})
}

func (w *workspace) segmentButton(c *ui.Context, tk tokens, opt segment, selected bool, pick func(string)) {
	color := tk.MutedForeground
	weight := 400
	el := ui.ButtonBase(c).Height(24).Padding(0, 10, 0, 10).Radius(12).
		Label(opt.label).Role(ui.RoleRadio).AccessSelected(selected)
	if selected {
		color = tk.Foreground
		weight = 500
		// The chosen segment is the one white capsule in the track, as
		// SwiftUI's segmented picker draws it: a short contact shadow and no
		// outline, which would read as a border round a button. In the dark
		// the capsule sits a step above the track rather than below it.
		fill := tk.Raised
		if tk.Dark {
			fill = settingsTrackFill(tk).MixOklab(ui.RGB(0xff, 0xff, 0xff), 0.08)
		}
		el = el.Background(fill).
			Shadow(0, 1, 2, 0, ui.RGB(0, 0, 0).Alpha(0.12))
	}
	choose := func() {
		if selected {
			return
		}
		pick(opt.value)
		w.invalidateSettings()
	}
	el.OnClick(choose).Children(func() {
		ui.Text(c, opt.label).FontSize(12.5).FontWeight(weight).
			TextColor(color)
	})
}

// usageAccountRow is one extra usage source: its name, its kind and a remove
// button.
func (w *workspace) usageAccountRow(c *ui.Context, tk tokens, account usageAccount) {
	ui.Row(c).Padding(10, 16, 10, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		// The marks are drawn for the island's dark chip: OpenKodo's strokes
		// are light and would vanish on a light one, so the chip stays dark.
		ui.Row(c).Width(24).Height(24).Radius(6).Background(ui.RGBA(0x14, 0x14, 0x18, 1)).
			Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			if src := logoSource(account.Kind, "#ffffff"); src != nil {
				ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
			} else if src := iconSource("server", "#ffffff"); src != nil {
				ui.Image(c, src).Width(14).Height(14).IgnoreInput(true)
			}
		})
		name := account.Label
		if name == "" {
			name = accountKindName(account.Kind)
		}
		detail := accountKindName(account.Kind)
		if account.URL != "" {
			detail += " · " + account.URL
		}
		ui.Text(c, name).FontSize(13).TextColor(tk.Foreground).Tooltip(detail)
		ui.Spacer(c)
		id := account.ID
		outlineButton(c, tk, locales.SettingsUsageRemove(), func() {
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
func (w *workspace) usageAddDialog(c *ui.Context, tk tokens) {
	dialogFrame(c, tk, &w.usageAddOpen, 470, func() {
		dialogHeading(c, tk, locales.SettingsUsageAddTitle(), "")
		dialogBody(c, func() {
			dialogLabel(c, tk, locales.SettingsUsageName())
			dialogInput(c, tk, &w.usageAddName, locales.SettingsUsageNamePlaceholder()).AutoFocus()
			dialogLabel(c, tk, locales.SettingsUsageKind())
			w.usageKindPicker(c, tk)
			dialogLabel(c, tk, locales.SettingsUsageKey())
			dialogInput(c, tk, &w.usageAddKey, locales.SettingsUsageKeyPlaceholder())
			if w.usageAddKind == "custom" {
				dialogLabel(c, tk, locales.SettingsUsageURL())
				dialogInput(c, tk, &w.usageAddURL, locales.SettingsUsageURLPlaceholder())
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					label := locales.SettingsUsageTest()
					if w.usageTestBusy {
						label = locales.SettingsUsageTesting()
					}
					outlineButton(c, tk, label, w.testUsageAccount)
					if w.usageTestMsg != "" {
						color := tk.MutedForeground
						if w.usageTestErr {
							color = systemDanger(tk)
						}
						ui.Text(c, w.usageTestMsg).FontSize(11.5).TextColor(color).SingleLine()
					}
				})
			}
			dialogError(c, tk, w.usageAddErr)
		})
		dialogFooter(c, tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, run: func() { w.usageAddOpen = false }},
			dialogAction{label: locales.SettingsUsageAddConfirm(), kind: dialogPrimary, run: w.submitUsageAccount},
		)
	})
}

// usageKindPicker is the account's provider, as a pop-up of the kinds. It is
// a dialog field, so it takes the form's field shape — the chosen kind and a
// chevron — instead of the settings rows' compact pop-up.
func (w *workspace) usageKindPicker(c *ui.Context, tk tokens) {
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
	sel := ui.SelectBase(c, &w.usageKindChoice)
	trigger := sel.Trigger.Height(34).FillWidth().Padding(0, 10).Radius(chromeRadius).
		Background(tk.Foreground.Alpha(0.06)).
		Border(1, tk.Foreground.Alpha(0.12)).
		Justify(ui.SpaceBetween).AlignItems(ui.Center)
	trigger.Children(func() {
		ui.Text(c, w.usageKindChoice).FontSize(13).TextColor(tk.Foreground).SingleLine()
		if src := iconSource("chevron-down", colorHex(tk.MutedForeground)); src != nil {
			ui.Image(c, src).Width(12).Height(12).IgnoreInput(true)
		}
	})
	selectMenu(c, tk, sel, labels, &w.usageKindChoice)
	if id, ok := idOf[w.usageKindChoice]; ok && id != w.usageAddKind {
		w.usageAddKind = id
		w.usageAddErr = ""
		w.usageTestMsg = ""
		w.usageTestErr = false
		w.invalidateSettings()
	}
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
func settingsCardFill(tk tokens) ui.Color {
	if tk.Dark {
		return tk.Background.MixOklab(ui.RGB(0xff, 0xff, 0xff), 0.08)
	}
	return tk.Background.MixOklab(tk.Foreground, 0.05)
}

// settingsTrackFill is the shallow well a switch or a segmented control sits
// in: a step under the card, not the control track's grey. Rex's track is only
// a few levels below its card; tk.Control on a warm theme is near mid grey and
// read as a grey slab under the white capsule.
func settingsTrackFill(tk tokens) ui.Color {
	card := settingsCardFill(tk)
	if tk.Dark {
		return card.MixOklab(ui.RGB(0xff, 0xff, 0xff), 0.08)
	}
	return card.MixOklab(tk.Foreground, 0.08)
}

// settingsCard is one group of rows: a soft grey panel with a divider between
// each two rows, inset from the panel's sides the way macOS insets them.
//
// It takes neither a border nor the raised shadow stack. System Settings
// groups are surfaces ruled on the page, not cards floating over it; the
// hairline and the shadow under each one read as borders round a border.
func settingsCard(c *ui.Context, tk tokens, rows func()) {
	ui.Column(c).FillWidth().Radius(10).Background(settingsCardFill(tk)).Children(rows)
}

// settingsCardMotion is a settings card whose height follows its rows: a row
// restored, deleted, or cleaned up leaves with a fading copy while the
// remaining rows slide up into the gap, instead of the whole card snapping
// one row shorter.
func settingsCardMotion(c *ui.Context, tk tokens, id string, rows func()) {
	card := ui.Column(c.Key("settings-card:" + id)).FillWidth().Radius(10).
		Clip().Background(settingsCardFill(tk))
	// The card is clipped to its bounds, so the leaving copy does not paint
	// over the section label below it while the height eases down.
	card.Transition(ui.ElementTransition{
		Duration: rowMotion,
		Ease:     ui.EaseOut,
		Enter:    &ui.Motion{},
		Exit:     &ui.Motion{},
		Height:   true,
	})
	card.Children(rows)
}

// settingControlSlotKey is a settings row's control identity: its button and
// its progress line are two forms of one control, so a started action fades
// its press into the spinner instead of swapping them between two frames.
type settingControlSlotKey struct{ id string }

func settingControlSlot(c *ui.Context, id, form string, build func()) {
	el := ui.Row(c.Key("setting-control:" + id + ":" + form)).Shrink(0)
	el.Transition(ui.ElementTransition{
		Duration: chipMotion,
		Ease:     ui.EaseOut,
		Enter:    &ui.Motion{Y: 2},
		Exit:     &ui.Motion{Y: -2},
		Match:    settingControlSlotKey{id},
	})
	el.Children(build)
}

func cardDivider(c *ui.Context, tk tokens) {
	// The rule starts at the rows' text and runs to the card's edge, as the
	// divider of a System Settings group does.
	ui.Row(c).Height(1).Padding(0, 16, 0, 0).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(tk.Foreground.Alpha(0.08))
	})
}

func sectionLabel(c *ui.Context, tk tokens, title string) {
	ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(tk.MutedForeground).
		Padding(2, 2, 0, 2)
}

type settingRow struct {
	title  string
	detail string
	on     bool
	toggle func()
}

func (w *workspace) settingRowView(c *ui.Context, tk tokens, row settingRow) {
	r := ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center)
	if row.detail != "" {
		r = r.Tooltip(row.detail)
	}
	r.Children(func() {
		ui.Text(c, row.title).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		w.switchControl(c, tk, row.on, row.toggle)
	})
}

// settingActionView is a setting row whose control is a button: same
// title/detail pair, no switch to hold.
func (w *workspace) settingActionView(c *ui.Context, tk tokens, title, detail, label string, action func()) {
	w.settingActionRow(c, tk, title, detail, func() {
		settingActionSlot(c, tk, title, label, action)
	})
}

// settingActionSlot is the button form of a setting row's control.
func settingActionSlot(c *ui.Context, tk tokens, id, label string, action func()) {
	settingControlSlot(c, id, "action", func() {
		outlineButton(c, tk, label, action)
	})
}

// settingIconActionSlot is the icon-only form of a setting row's control.
// The label becomes its tooltip and accessible name.
func settingIconActionSlot(c *ui.Context, tk tokens, id, icon, label string, action func()) {
	settingControlSlot(c, id, "action", func() {
		outlineIconButton(c, tk, icon, label, action)
	})
}

// settingProgressView is settingActionView while its action runs: the button
// gives way to a spinner and the progress it has made, so a batch that takes
// a while says where it is instead of looking stuck.
func (w *workspace) settingProgressView(c *ui.Context, tk tokens, title, detail, progress string) {
	w.settingActionRow(c, tk, title, detail, func() {
		settingProgressSlot(c, tk, title, progress)
	})
}

// settingProgressSlot is the spinner-and-step form of a setting row's
// control while its action runs.
func settingProgressSlot(c *ui.Context, tk tokens, id, progress string) {
	settingControlSlot(c, id, "progress", func() {
		ui.Row(c).Height(28).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			worktreeSpinner(c, tk, progress)
			ui.Text(c, progress).FontSize(12).TextColor(tk.MutedForeground).
				SingleLine().ContentTransition(ui.ContentTransition{Numeric: true})
		})
	})
}

// settingActionRow is the title/detail pair both forms share, with the
// control at the row's right edge.
func (w *workspace) settingActionRow(c *ui.Context, tk tokens, title, detail string, control func()) {
	r := ui.Row(c).Padding(10, 16, 10, 16).Gap(16).AlignItems(ui.Center)
	if detail != "" {
		r = r.Tooltip(detail)
	}
	r.Children(func() {
		ui.Text(c, title).FontSize(13).TextColor(tk.Foreground)
		ui.Spacer(c)
		control()
	})
}

// outlineButton is the system's push button, sized to sit beside a switch:
// 24pt high, the page's paper with a hairline and a contact shadow, and a
// quiet grey under the pointer. It keeps its size when the row is tight, so
// the label never wraps.
func outlineButton(c *ui.Context, tk tokens, label string, action func()) {
	outlineButtonHint(c, tk, label, "", action)
}

// outlineButtonHint is outlineButton with a tooltip that explains a short label.
func outlineButtonHint(c *ui.Context, tk tokens, label, hint string, action func()) {
	el := ui.Row(c).Height(24).Shrink(0).Padding(0, 10, 0, 10).Radius(6).
		Border(1, tk.Foreground.Alpha(0.10)).Cursor(ui.CursorPointer).
		Shadow(0, 1, 1, 0, ui.RGB(0, 0, 0).Alpha(0.06))
	fill := tk.Raised
	if tk.Dark {
		fill = tk.Control
	}
	bg := fill
	if el.Hovered() {
		bg = fill.MixOklab(tk.Foreground, 0.06)
	}
	el = el.Background(el.AnimateColor("outlineFill", bg,
		ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}))
	if hint != "" {
		el = el.Tooltip(hint)
	}
	el.OnClick(action).Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(400).
			TextColor(tk.Foreground).SingleLine().OnClick(action)
	})
}

// outlineIconButton is outlineButton with a glyph instead of a label. hint is
// both its tooltip and its accessible name, since nothing else names it.
func outlineIconButton(c *ui.Context, tk tokens, icon, hint string, action func()) {
	el := ui.Row(c).Width(24).Height(24).Shrink(0).Center().Radius(6).
		Border(1, tk.Foreground.Alpha(0.10)).Cursor(ui.CursorPointer).
		Shadow(0, 1, 1, 0, ui.RGB(0, 0, 0).Alpha(0.06))
	fill := tk.Raised
	if tk.Dark {
		fill = tk.Control
	}
	bg := fill
	if el.Hovered() {
		bg = fill.MixOklab(tk.Foreground, 0.06)
	}
	el = el.Background(el.AnimateColor("outlineFill", bg,
		ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}))
	el = el.OnClick(action).Focusable().Role(ui.RoleButton).Tooltip(hint).Label(hint)
	el.Children(func() {
		if src := iconSource(icon, colorHex(tk.Foreground)); src != nil {
			ui.Image(c, src).Width(13).Height(13).OnClick(action)
		}
	})
}

// switchControl is the system's switch, as SwiftUI draws one on macOS: a
// 38×22 track that is the accent when on and a neutral grey when off, with a
// white thumb that slides over 150ms and carries a contact shadow. The ink
// track it had was a monochrome choice; a macOS switch is the accent, and a
// black one read as a control from another system.
func (w *workspace) switchControl(c *ui.Context, tk tokens, on bool, toggle func()) {
	anim := ui.Animation{Duration: 150 * time.Millisecond}

	track := ui.Row(c).Width(38).Height(22).Radius(11).Padding(2).
		Cursor(ui.CursorPointer)

	trackColor := settingsTrackFill(tk)
	if on {
		accent := c.Preferences().Accent
		if accent.A == 0 {
			accent = tk.SystemAccent
		}
		trackColor = accent
	}
	track = track.Background(track.AnimateColor("track", trackColor, anim))

	var target float32
	if on {
		target = 1
	}
	pos := track.Animate("thumb", target, 150*time.Millisecond)

	track.OnClick(toggle).Children(func() {
		// The whole track is the hit area: the thumb alone left the empty
		// half unclickable.
		ui.Box(c).Absolute().Left(0).Top(0).Width(38).Height(22).OnClick(toggle)
		if pos > 0 {
			ui.Box(c).Width(pos * 16).Height(1).OnClick(toggle)
		}
		thumb := ui.Box(c).Width(18).Height(18).Radius(9).OnClick(toggle).
			Shadow(0, 1, 2, 0, ui.RGB(0, 0, 0).Alpha(0.18)).
			Shadow(0, 0, 0, 0.5, ui.RGB(0, 0, 0).Alpha(0.06))
		thumb.Background(thumb.AnimateColor("switchThumb", ui.RGB(255, 255, 255), anim))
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

func (w *workspace) invalidateSettings() {
	if w.settingsWin != nil {
		w.settingsWin.Invalidate()
	}
}

// refreshSettings rebuilds the settings page after a background change.
// Unlike Invalidate, it does not coalesce, so a batch that reports every
// entry does not lose its last update while an earlier frame is pending.
func (w *workspace) refreshSettings() {
	if w.settingsWin != nil {
		w.settingsWin.Update(func() {})
	}
}

// openPath hands a file or folder to the Finder, which opens it the way a
// double click would.
func openPath(path string) {
	go func() { _ = exec.Command("open", path).Run() }()
}
