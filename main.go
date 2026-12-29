package main

import (
	_ "embed"
	"log"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// updateIcon is the app's three prism panes without the dark tile: the update
// window draws the mark against the system's own background.
//
//go:embed resources/icon-update.png
var updateIcon []byte

// Version is what ping and info report.
const Version = "0.0.286"

func main() {
	// Archives of hidden panes belong to a run; start clean.
	resetColdHistoryDir()

	// A bundle can hold a newer version than the process that is running;
	// start it rather than report and update as the older one.
	relaunchIntoUpdatedBundle()

	// Panes start their shells with the interactive shell's PATH; look it up
	// off the UI thread so the first restored pane does not wait on it.
	go interactivePath()

	// Background checks in the manner of Sparkle; the menu item below
	// opens the same window on demand. The window shows the mark without the
	// paper backdrop of the app icon, so it sits on the system background.
	// Checks soon after launch and then every minute, rather than the
	// updater's day-long default: a release goes out several times a day,
	// and a running app would otherwise keep the footer's button dark until
	// the next day. The manifest is small and served from the release's
	// own download, so a minute costs little.
	mygo.Use(updater.New(updater.Options{Icon: updateIcon, Interval: time.Minute}))
	// Background checks are part of how the app keeps itself current. A
	// stale updater.json (from an older build, or a run whose in-memory
	// state was saved after the file changed) must not leave them off.
	updater.SetAutomaticChecks(true)
	// The published manifest carries every version's notes; read it through
	// a source that keeps only the versions after this one, so updating
	// across several releases shows what each of them changed. The source
	// also knows the beta channel: a pre-release is never the latest
	// release, so its manifest is found by its tag.
	mygo.Updater.SetSource(updateNotesSource{manifestURL: updateManifestURL, atomURL: updateAtomURL})

	w := newWorkspace()
	w.agentThemeFile = agentThemeFilePath()
	w.sweetSettingsFile = sweetSettingsFilePath()
	w.syncAgentThemeFile()

	// A user who chose the beta channel sees its pre-releases, which a
	// stable-only check never offers. The choice lives in the settings, so
	// the channel is the one they left.

	// The check for updates runs on its own; when it finds a version, the
	// sidebar grows a button beside the remote Macs that opens its window.
	updater.OnChange(w.noteUpdate)

	// A banner names the pane it is about: clicking it opens that pane, also
	// when the click is what launched the app.
	mygo.App.OnNotificationClick(func(id string) { w.openNotification(id) })

	// Start in the appearance the user pinned, so the first frame is right
	// instead of flashing the system's. "" follows the system.
	mygo.Theme.SetSource(appearanceSource(w.settings.Appearance))

	// Panes are built after the window is ready; the fonts have to be in
	// Core Text before the first terminal measures a cell.
	registerTerminalFont()
	registerOpenMonoFont()
	registerHelixFont()

	var win *mygo.Window

	mygo.App.WhenReady(func() {
		// The language the app shows: the one the user picked, or the
		// system's when they follow it.
		mygo.App.SetLocale(w.settings.Language)

		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Gexi",
			Width:     1180,
			Height:    760,
			MinWidth:  760,
			MinHeight: 440,
			StateKey:  "gexi",
			Content:   ui.View(w.chromeView),
			// Rex chrome: no title bar; the view draws under the traffic
			// lights, which the layout leaves room for.
			TitleBarStyle: mygo.TitleBarHidden,
			// The lights share the line of the pane header beside them: its
			// title sits at about 29 from the top, and a button is 14 tall.
			TrafficLightPosition: &mygo.Point{X: 20, Y: 22},
			// The window carries the system's Liquid Glass. NSGlassEffectView
			// is what macOS 26 and later draw, and it is the only thing that
			// can sample the desktop behind the window: the shader glass in
			// plugins/glass reads the page's own pixels, so over an empty
			// window it has nothing to bend and tones to a flat milky sheet.
			// VibrancySidebar, the old frosted material, is not glass at all.
			// The view leaves the window's surface bare where the material
			// should show (see workspace.view), and tints it through
			// VibrancyTint rather than painting a colour over it.
			Transparent: true,
			Vibrancy:    mygo.VibrancyGlass,
			// The theme's paper, as a tint on the material rather than a
			// colour painted over it. Only macOS 26's glass takes one, and
			// it is what seats the theme's warmth on the system's frost
			// without standing between the glass and the desktop.
			VibrancyTint: w.glassTint(),
			// Still the window color on the platforms whose material shows
			// none, where the view paints the same backdrop itself.
			BackgroundColor: w.mainBackground(),
		})
		w.win = win
		w.syncDockBadge()
		win.OnShow(func() {
			// A window on screen no longer naps, so the hold is not needed.
			w.releaseKeepRunning()
			win.Invalidate()
		})

		// gexi: closing the window hides it; shells keep running.
		win.OnClose(func(e *mygo.CloseEvent) {
			if w.quitting {
				return
			}
			e.PreventDefault()
			win.Hide()
			w.holdKeepRunning()
		})

		mygo.App.SetMenu(mainMenu(w))
		w.restoreOrCreate()
		w.revealPendingNotification()
		w.refreshGit()
		w.startHeapReclaimer()
		w.startIdleSessionSleeper()
		w.startAgentMonitor()
		w.startWorktreeMonitor()
		w.startShipMonitor()
		w.startGitMonitor()
		w.startRemoteServer()
		w.startTailnet()
		w.startRemoteClients()
		stop := startControl(w)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			w.releaseKeepRunning()
			w.quitting = true
			w.stopRemoteServer()
			w.stopRemoteClients()
			w.saveNow()
			stop()
		})
	})

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { w.quitting = true })
	mygo.App.OnWindowAllClosed(func() {})
	// The git poll slows while the app is in the background and reads the
	// tree again the moment it comes forward, so the branch pill is never
	// stale under the hand.
	mygo.App.OnDidBecomeActive(func() {
		w.noteActivity()
		w.appBecameActive()
	})
	mygo.App.OnDidResignActive(func() {
		w.appActive.Store(false)
		releaseGoHeap()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && win != nil {
			win.Show()
			win.Focus()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// startHeapReclaimer releases the Go heap while the app sits in the
// background, and during a quiet foreground stretch: the allocator holds
// on to spans until asked, so a window nobody is looking at would otherwise
// keep the peak a busy session reached. Background stays once a minute;
// foreground checks every 15 seconds and only returns memory after 15
// seconds without state changes or terminal I/O.
func (w *workspace) startHeapReclaimer() {
	go func() {
		foreground := time.NewTicker(idleHeapCheckEvery)
		background := time.NewTicker(time.Minute)
		defer foreground.Stop()
		defer background.Stop()
		for {
			select {
			case <-background.C:
				if !w.appActive.Load() {
					w.onMainQuiet(func() { w.trimWorkspaceCaches() })
					releaseGoHeap()
				}
			case <-foreground.C:
				if w.appActive.Load() {
					w.releaseIdleHeap()
				}
			}
		}
	}()
}

// mainMenu adds the app shortcuts: new project, new session, split, close
// pane, and moving between panes.
func mainMenu(w *workspace) *mygo.Menu {
	split := func(ax axis) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			p, err := w.resolvePane("")
			if err != nil {
				return
			}
			_, _ = w.splitPane(p, ax, nil, "")
		}
	}
	movePane := func(dx, dy int) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if p, err := w.resolvePane(""); err == nil {
				w.swapPaneIn(p, dx, dy)
			}
		}
	}
	// A session needs a project: the one being worked in, or a folder the
	// user picks when there is none.
	newSession := func(*mygo.MenuItem, *mygo.Window) {
		if s := w.selected(); s != nil {
			if pr := w.projectOf(s); pr != nil {
				_, _ = w.newSession(pr, nil, pr.Dir)
				return
			}
		}
		w.pickProject()
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Gexi", Submenu: []*mygo.MenuItem{
			// The system's about panel, with what the app is built on beside
			// its version: a beta is reported with what it runs, and which
			// mygo and Go built it says which of them to look at.
			{Label: "About Gexi", Click: func(*mygo.MenuItem, *mygo.Window) { showAbout() }},
			updater.MenuItem(),
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			// Quit asks twice: a stray ⌘Q while a session is working would
			// otherwise end every agent at once, and the window hides rather
			// than closes, so nothing looks like a quit until it happens.
			{Label: locales.ShortcutQuit(), Accelerator: "CmdOrCtrl+Q", Click: func(*mygo.MenuItem, *mygo.Window) { w.requestQuit() }},
		}},
		{Label: locales.MenuFile(), Submenu: []*mygo.MenuItem{
			{Label: locales.MenuNewSession(), Accelerator: "CmdOrCtrl+T", Click: newSession},
			{Label: locales.MenuNewProject(), Accelerator: "CmdOrCtrl+Shift+N", Click: func(*mygo.MenuItem, *mygo.Window) { w.pickProject() }},
			{Label: locales.Save(), Accelerator: "CmdOrCtrl+S", Click: func(*mygo.MenuItem, *mygo.Window) { w.saveDrawerFile() }},
			mygo.Separator(),
			{Label: locales.MenuClosePane(), Accelerator: "CmdOrCtrl+W", Click: func(*mygo.MenuItem, *mygo.Window) {
				if p, err := w.resolvePane(""); err == nil {
					w.requestCloseByUser(p)
				}
			}},
			// No Close Window item: it answers to ⌘W too, and a menu with
			// two ⌘W items leaves one of them dead and the other to the
			// order AppKit happens to search in. ⌘W closes the pane here,
			// as it does in the terminal apps gexi sits beside.
		}},
		{Role: mygo.RoleEditMenu},
		{Label: locales.MenuView(), Submenu: []*mygo.MenuItem{
			{Label: locales.MenuSplitRight(), Accelerator: "CmdOrCtrl+D", Click: split(axisHorizontal)},
			{Label: locales.MenuSplitDown(), Accelerator: "CmdOrCtrl+Shift+D", Click: split(axisVertical)},
			{Label: locales.MenuZoomPane(), Accelerator: "CmdOrCtrl+Shift+Return", Click: func(*mygo.MenuItem, *mygo.Window) {
				if p, err := w.resolvePane(""); err == nil {
					w.toggleZoom(p)
				}
			}},
			mygo.Separator(),
			{Label: locales.MenuPreviousPane(), Accelerator: "CmdOrCtrl+[", Click: func(*mygo.MenuItem, *mygo.Window) { w.cyclePane(-1) }},
			{Label: locales.MenuNextPane(), Accelerator: "CmdOrCtrl+]", Click: func(*mygo.MenuItem, *mygo.Window) { w.cyclePane(1) }},
			mygo.Separator(),
			// The keyboard's way to move a pane between splits, which a
			// drag does with the pointer.
			{Label: locales.MenuMovePaneLeft(), Accelerator: "CmdOrCtrl+Ctrl+Left", Click: movePane(-1, 0)},
			{Label: locales.MenuMovePaneRight(), Accelerator: "CmdOrCtrl+Ctrl+Right", Click: movePane(1, 0)},
			{Label: locales.MenuMovePaneUp(), Accelerator: "CmdOrCtrl+Ctrl+Up", Click: movePane(0, -1)},
			{Label: locales.MenuMovePaneDown(), Accelerator: "CmdOrCtrl+Ctrl+Down", Click: movePane(0, 1)},
			mygo.Separator(),
			{Label: locales.MenuToggleSidebar(), Accelerator: "CmdOrCtrl+B", Click: func(*mygo.MenuItem, *mygo.Window) {
				w.settings.SidebarCollapsed = !w.settings.SidebarCollapsed
				w.settings.save()
				w.invalidate()
			}},
			{Label: locales.MenuToggleFiles(), Accelerator: "CmdOrCtrl+Shift+E", Click: func(*mygo.MenuItem, *mygo.Window) {
				w.toggleDrawer()
			}},
			{Label: locales.MenuGoToFile(), Accelerator: "CmdOrCtrl+Shift+O", Click: func(*mygo.MenuItem, *mygo.Window) {
				w.openFileFinder()
			}},
			{Label: locales.MenuShowReply(), Accelerator: "CmdOrCtrl+Shift+R", Click: func(*mygo.MenuItem, *mygo.Window) {
				if p, err := w.resolvePane(""); err == nil {
					w.toggleReply(p)
				}
			}},
			{Label: locales.MenuLanguage(), Submenu: languageMenu(w)},
			{Label: locales.MenuSettings(), Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) { w.openSettings() }},
		}},
		{Role: mygo.RoleWindowMenu},
	})
}

// languageMenu lists the languages the app ships, and the system's choice
// above them. Picking one shows it at once and keeps it for the next
// launches; the menu is rebuilt so its labels are in the new language.
func languageMenu(w *workspace) []*mygo.MenuItem {
	item := func(label, tag string) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:   label,
			Type:    mygo.MenuItemRadio,
			Checked: w.settings.Language == tag,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				w.setLanguage(tag)
			},
		}
	}
	return []*mygo.MenuItem{
		item(locales.MenuLanguageSystem(), ""),
		item("English", "en"),
		item("简体中文", "zh-Hans"),
	}
}

// showAbout opens the system's about panel with the versions the app runs
// on: its own, and the mygo and Go that built it.
func showAbout() {
	mygo.App.ShowAboutPanel(mygo.AboutPanelOptions{
		ApplicationName:    "Gexi",
		ApplicationVersion: Version,
		Credits:            locales.AboutEngine(mygoVersion(), goVersion()),
	})
}

// mygoVersion is the mygo the app was built with, read from the build's own
// dependency list: "v1.0.0-beta.13", or "" when the build kept no such list.
func mygoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/egoist/mygo" {
			return strings.TrimPrefix(dep.Version, "v")
		}
	}
	return ""
}

// goVersion is the Go toolchain that built the app, as "1.27.4".
func goVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "GOVERSION" && s.Value != "" {
				return strings.TrimPrefix(s.Value, "go")
			}
		}
	}
	return strings.TrimPrefix(runtime.Version(), "go")
}
