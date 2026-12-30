package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The layout follows Rex: the window has no title bar of its own, the traffic
// lights sit over the top-left corner, and a session sidebar or the top-left
// pane header takes that first row. The sidebar toggle never moves.
//
// The chrome itself follows shadcn: one neutral palette, 1px borders, 6px
// radius, quiet hover states.

// appearanceMotion is how long a change of appearance or material takes to
// dissolve the page the window was showing into the one it now has.
const appearanceMotion = 180 * time.Millisecond

// appearanceFade is the look last drawn and the dissolve running from it.
type appearanceFade struct {
	set   bool
	seen  tokens
	glass bool
	fade  bool
	from  style.Color
	at    time.Time
	alpha float32
	// alphaSig drives the scrim's paint: the view runs once in 1.0, so the
	// dissolve cannot rely on a rebuild to advance.
	alphaSig *ui.Signal[float32]
}

// trackAppearance notices a change of theme or of the glass material and
// starts the dissolve, from the page colour the eye was on rather than the one
// it is going to. Main thread.
func (w *workspace) trackAppearance(tk tokens) {
	a := &w.appear
	if a.alphaSig == nil {
		a.alphaSig = ui.NewSignal(float32(0))
	}
	if !a.set {
		a.seen, a.glass, a.set = tk, glassChrome(), true
		if w.agentThemeFile != "" {
			_ = writeAgentThemeFile(w.agentThemeFile, tk)
		}
		return
	}
	if tk != a.seen || glassChrome() != a.glass {
		if tk != a.seen && w.agentThemeFile != "" {
			_ = writeAgentThemeFile(w.agentThemeFile, tk)
		}
		if !a.fade {
			a.from = a.seen.Background
			a.at = time.Now()
			a.fade = true
			go w.runAppearanceFade()
		}
		a.seen, a.glass = tk, glassChrome()
	}
}

// runAppearanceFade drives the dissolve from the old page colour to the new
// one on its own timer: the view runs once in 1.0, so the fade cannot rely
// on a rebuild to advance.
func (w *workspace) runAppearanceFade() {
	a := &w.appear
	w.onMain(func() { a.alphaSig.Set(1) })
	for {
		time.Sleep(8 * time.Millisecond)
		p := float32(time.Since(a.at)) / float32(appearanceMotion)
		if p >= 1 {
			w.onMain(func() {
				a.fade = false
				a.alphaSig.Set(0)
			})
			return
		}
		// Fast at first, so the old page lifts away rather than lingering.
		alpha := (1 - p) * (1 - p)
		w.onMain(func() { a.alphaSig.Set(alpha) })
	}
}

// appearanceScrim is the page the window was showing, laid over the one it
// now has while the dissolve runs. It takes no input: the window underneath
// is already the new one.
func (w *workspace) appearanceScrim() {
	a := &w.appear
	ui.Box().Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0),
		style.Width(style.Percent(100)), style.Height(style.Percent(100)),
		style.Background(func() style.Color {
			if a.alphaSig == nil {
				return style.Transparent
			}
			return a.from.Alpha(a.alphaSig.Get())
		}),
	).IgnoreInput(true)
}

func (w *workspace) view() {
	c := ui.Current()
	w.ctx = c
	// A change that came while no part of the window showed builds now, in
	// one go: the theme's own rebuild of this view keeps the watch it made.
	if w.hidden == nil {
		w.hidden = c.WindowHidden()
		w.hiddenNow.Store(w.hidden.Peek())
		ui.Watch(w.hidden.Get, func(hidden, _ bool) {
			w.hiddenNow.Store(hidden)
			if !hidden {
				w.catchUp()
			}
		})
	}
	// A toast asked for after the view was made still shows: the request
	// is state like any other.
	ui.Watch(func() string {
		w.revision().Get()
		return w.pendingToast
	}, func(msg, _ string) {
		if msg == "" {
			return
		}
		if w.pendingToastAction != "" && w.pendingAction != nil {
			c.ToastAction(msg, w.pendingToastAction, w.pendingAction)
		} else {
			c.Toast(msg)
		}
		w.pendingToast, w.pendingToastAction, w.pendingAction = "", "", nil
	})
	tk := w.tokens()
	w.trackAppearance(tk)
	// The window's material shows where nothing is painted: the toolkit's
	// root would cover it with the theme's background, so it is cleared
	// first and the chrome's own sheet is what sits over the glass.
	if liquid() {
		c.Root().Style(style.Background(style.Transparent))
	}
	bar := c.TitleBar()
	root := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill))
	if !liquid() {
		root = root.Style(style.Background(w.backdrop(tk)))
	}
	root.Children(func() {
		w.sidebar(tk)
		// The sidebar and the space around the panes share one background,
		// so in comfortable a pane reads as a panel wrapped around its
		// content. The canvas keeps an extra inset from the top, right, and
		// bottom edges; while the sidebar shows, its own margin is the left
		// one, and with the sidebar hidden the canvas takes the same margin
		// on that side too, so a pane never sits on the window's edge.
		inset := float32(0)
		if w.settings.PaneStyle == paneComfortable {
			inset = canvasInset
		}
		// The left margin is what the sidebar leaves behind as it slides
		// out, so one motion carries both and the pane never sits on the
		// window's edge.
		canvas := ui.Column().Key("canvas").Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Dynamic(func() style.Attr {
				left := inset * (1 - w.sidebarWidth()/sidebarWidth)
				return style.Padding(inset, inset, inset, left)
			}),
		)
		if w.settings.PaneStyle != paneComfortable {
			if liquid() && tk.Dark {
				canvas = canvas.Style(ui.GradientFill(darkSideGradient(tk)))
			} else {
				canvas = canvas.Style(style.Background(w.backdrop(tk)))
			}
		} else if liquid() && tk.Dark {
			canvas = canvas.Style(ui.GradientFill(darkSideGradient(tk)))
		}
		canvas.Children(func() {
			w.canvas(tk)
		})
		// The toggle sits beside the traffic lights and never moves, so
		// collapsing or showing the sidebar leaves it where the hand expects
		// it.
		ui.Row().Style(style.Width(iconSize), style.Height(iconSize), style.Position(style.Absolute), style.Dynamic(func() style.Attr { return style.Left(bar.Get().Left + 6) }), style.Top(16)).Children(func() {
			w.sidebarToggle(tk)
		})
		// The drawer sits above the panes and below nothing: it is the last
		// thing drawn, so it slides over the canvas rather than resizing it.
		w.drawerView(tk)
		// The reply reader is the same kind of column, and only one of the
		// two is ever open.
		w.replyView(tk)
		// The dissolve of an appearance change covers everything drawn, so
		// a snap of the terminals comes with it.
		w.appearanceScrim()
	})
	// Dialogs are mounted for the window's life and show while their own
	// signal says so; their content is made each time they open.
	w.hostDialog(tk)
	w.fileFinderDialog(tk)
	w.searchDialog(tk)
	w.commitDialog(tk)
	w.worktreeCreateDialog(tk)
	w.renameBranchDialog(tk)
	w.sidebarRenameDialog(tk)
	w.paneRenameDialog(tk)
	ui.Show(func() bool {
		w.revision().Get()
		return w.archiveTarget != nil
	}, func() {
		w.archiveWorktreeDialog(tk)
	})
}

// dragArea is a draggable stretch of a header that also zooms the window on
// a double click. A Row centers its items, so a bare Spacer would be no
// taller than its empty content and take no press: stretching it fills the
// row's height.
// paneActionsFit is how many of the pane's controls fit in a header of this
// width, counted in the order they matter: close, split right, split down,
// zoom. A pane too narrow for all four keeps the front of that list, so the
// way out is never the thing that goes missing.
//
// Close is counted first but drawn last: it holds the far edge, where the
// window's own controls are. The count and the drawing order are two
// different questions, and this one is about what survives a narrow pane.
//
// The buttons are iconSize wide with a 2pt gap, and the header keeps a
// little air at its right edge. canZoom says whether the zoom button would
// be drawn at all: a pane with nowhere to go has nothing to zoom to, and
// counting it would cost the splits their room.
func (w *workspace) paneActionsFit(width float32, canZoom bool) int {
	total := 3
	if canZoom {
		total = 4
	}
	if width == 0 {
		// The first frame has no row to read yet; show everything and let
		// the next frame settle it.
		return total
	}
	const gap = 2
	for n := total; n >= 1; n-- {
		need := float32(n)*iconSize + float32(n-1)*gap
		if width >= need {
			return n
		}
	}
	return 1
}

// dragArea is the empty stretch of a pane header, where a drag picks the
// window up. It grows into the room the title and the chips leave, and it
// must not take the buttons' room: a Grow box painted over them swallows
// their clicks, so the split, zoom and close buttons draw but do nothing.
// It is laid out before them and shrinks to what is left.
func (w *workspace) dragArea(tk tokens) ui.Element {
	return ui.Box().Style(style.Grow(1), style.Shrink(1), style.AlignSelf(style.Stretch)).DragWindow()
}

func (w *workspace) backdrop(tk tokens) style.Color {
	if w.settings.PaneStyle == paneComfortable {
		return tk.Muted
	}
	return tk.Background
}

func (w *workspace) canvas(tk tokens) {
	w.layoutLive(func() {
		if tb := w.selected(); tb != nil {
			// A zoomed pane fills the session on its own: its tree is still
			// there, so putting the others back is only a matter of drawing it.
			// A zoom changes the layout in one frame, so the stage shows small
			// on that frame and grows back to its size: the pane reads as
			// growing into the window rather than the grid jumping over.
			if w.stageScale == nil {
				w.stageScale = ui.NewAnimated(1, ui.Animation{Duration: paneMotion, Ease: ui.EaseOut})
			}
			// A zoom grows the stage from a hair small into its size: the
			// target reads the layout's revision, and the write is the
			// watch's.
			ui.Watch(func() float32 {
				w.revision().Get()
				if w.zoomSettling {
					return 0.93
				}
				return 1
			}, func(v, _ float32) {
				w.stageScale.Animate(v, ui.Animation{Duration: paneMotion, Ease: ui.EaseOut})
				if w.zoomSettling {
					w.zoomSettling = false
					w.zoomGen++
					w.frames(16 * time.Millisecond)
				}
			})
			stage := ui.Column().Key(tb.ID).Style(
				style.Width(style.Fill), style.Height(style.Fill),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: paneMotion, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
				style.Scale(func() float32 { return w.stageScale.Get() }),
			)
			// The stage enters once per session: layout changes remade it on every
			// split and replaying the fade read as the window blinking.
			if w.stageShownID != tb.ID {
				w.stageShownID = tb.ID
				stage = stage.Style(style.Enter(style.Opacity(0), style.Scale(0.99)))
			}
			stage.Children(func() {
				if p := w.zoomedIn(tb); p != nil {
					w.paneView(tk, p, true)
					return
				}
				w.splitView(tk, tb.Root, true)
			})
			// The panes the zoom hides float over the stage's right edge, each
			// showing a live mirror of its terminal. They take no layout: the
			// stage keeps its size and the cards draw over its last columns.
			// The cards follow the stage's own size, not a frame's guess.
			size := stage.Size()
			ui.Dynamic(func() {
				sz := size.Get()
				if sz.Width <= 0 || sz.Height <= 0 {
					return
				}
				w.stageW = sz.Width
				if stagePane := w.zoomedIn(tb); stagePane != nil {
					// The rail's panes take the stage's grid, so a card clicked
					// forward opens a program that is already at that size, rather
					// than one that resizes and redraws its whole screen while the
					// card moves.
					w.fitRailToStage(tb, stagePane)
					if w.stageRailVisible(tb) {
						w.stageOverlay(tk, tb, sz.Height)
					}
				}
			})
			return
		}
		// The empty workspace is a session's card with nothing in it: no
		// project, or a project with no session, still reads as a place waiting
		// for work rather than a blank window.
		outer := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		if w.settings.PaneStyle == paneComfortable {
			outer = outer.Style(style.Padding(6))
		}
		outer.Children(func() {
			col := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
			// An empty session is a pane card like the ones that hold terminals:
			// the theme's own sheet, a hairline, and the card's shadow.
			if w.settings.PaneStyle == paneComfortable {
				col = col.Style(style.Radius(windowRadius), style.Overflow(style.Clip))
				if !liquid() {
					col = col.Style(style.Background(tk.Background))
				}
				col = paneSkin(col, tk)
			}
			headerBg := tk.Background
			if liquid() {
				headerBg = style.Transparent
			}
			col.Children(func() {
				lit(ui.Row().Style(style.Height(headerHeight), style.Background(headerBg)).DragWindow(), tk)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(locales.NoProject()).Style(style.FontSize(13), style.TextColor(tk.MutedForeground))
				})
			})
		})
	})
}

// sidebar lists projects, and under each one the sessions opened in that
// folder. A project is a place; a session is one piece of work there, with its
// own split tree of panes.
func (w *workspace) sidebar(tk tokens) {
	// The sidebar paints no background of its own: the root's surface runs
	// under it and under the canvas, so the two sides are one backdrop.
	// Collapsed, it takes no width and the canvas covers the surface.
	side := ui.Column().Key("sidebar").Style(
		style.Width(func() style.Length { return style.Px(w.sidebarWidth()) }),
		style.Height(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	if liquid() && tk.Dark {
		side = side.Style(ui.GradientFill(darkSideGradient(tk)))
	}
	side.Children(func() {
		usage := w.sidebarHeader(tk)
		w.resourcePopover(tk, usage)
		// MinHeight(0) lets the body give way under the header: its own
		// content never has to fit without the scroll, which is what the
		// scroll is for.
		//
		// The body keeps no right padding of its own, so the bar runs
		// along the sidebar's edge; the list's own right padding holds
		// the rows clear of it instead.
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Padding(10, 0, 8, 8), style.Gap(2)).Children(func() {
			// Projects and the idle fold scroll together, as one list:
			// a project with many sessions, or the fold opened over them,
			// would otherwise run past the window's bottom edge, where
			// the rows can no longer be reached. The footer stays under
			// the list, outside the scroll.
			//
			// A bar as wide as its thumb keeps the thumb on the sidebar's
			// last few DIPs, over the padding below rather than the rows.
			list := ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).ScrollbarStyle(sidebarScrollbar).TrackScroll(w.sidebarScrollState())
			list.Children(func() {
				// No gap: each row carries its own rowMarginY, so the air
				// between two rows is one margin, not a margin plus a gap.
				//
				// The right padding is the bar's: the rows end before it,
				// where the selected row's fill no longer runs under it.
				// One tab stop for the list: Tab enters it, the arrows
				// move between its rows, and Enter opens the row it is on,
				// as the sidebar of a Finder window does.
				//
				// The list is at least as tall as its window, so the
				// spacer below the projects still holds the idle fold at
				// the bottom while everything fits.
				col := ui.Column().Style(style.Width(style.Fill), style.PaddingEnd(6), style.Gap(0),
					style.MinHeight(func() style.Length {
						return style.Px(list.Size().Get().Height)
					})).FocusGroup(ui.Vertical)
				col.Children(func() {
					ui.DynamicOn(w.sidebarStructureKey, func(string) { w.sidebarRows(tk) })
				})
			})
			// The footer holds the sidebar's menus: remote Macs on the left,
			// settings on the right, under the list and clear of the
			// header's own controls. Its right padding takes back what the
			// body no longer has, so the gear keeps its distance from the
			// window's edge.
			ui.DynamicOn(func() string { w.revision().Get(); return w.updateVersion }, func(string) { w.sidebarFooter(tk) })
		})
	})
}

// sidebarScrollState keeps the sidebar's place while its rows are made again.
func (w *workspace) sidebarScrollState() *ui.ScrollState {
	if w.sidebarScroll == nil {
		w.sidebarScroll = ui.NewScrollState()
	}
	return w.sidebarScroll
}

// sidebarStructureKey changes only when the sidebar's list structure changes:
// projects, sessions, remote projects, search filter or idle sessions. Activity,
// titles and selection update through the row bindings without remaking the list.
func (w *workspace) sidebarStructureKey() string {
	w.revision().Get()
	var b strings.Builder
	b.WriteString(w.searchQuery)
	for _, pr := range w.Projects {
		b.WriteString("|p:")
		b.WriteString(pr.ID)
		for _, s := range pr.Sessions {
			b.WriteByte(':')
			b.WriteString(s.ID)
		}
	}
	for _, pr := range w.remoteProjects {
		b.WriteString("|r:")
		b.WriteString(pr.ID)
		for _, s := range pr.Sessions {
			b.WriteByte(':')
			b.WriteString(s.ID)
		}
	}
	for _, s := range w.idleSessions {
		b.WriteString("|i:")
		b.WriteString(s.Session.ID)
	}
	return b.String()
}

// sidebarRows is the scrolling part of the sidebar: the projects with their
// sessions, then the idle fold.
func (w *workspace) sidebarRows(tk tokens) {
	rows := w.sidebarProjectRows()
	if len(rows) == 0 {
		// An empty list means two different things: no project at all, or
		// none that match what the search box holds. Saying "No projects"
		// while the user is searching reads as though their projects were
		// gone.
		empty := locales.NoProjects()
		if strings.TrimSpace(w.searchQuery) != "" {
			empty = locales.SearchEmpty()
		}
		ui.Text(empty).Style(style.FontSize(12), style.TextColor(tk.MutedForeground), style.Padding(6, 8, 6, 8))
	} else {
		// Only the local projects are the list's rows: they are the user's
		// to order. A paired Mac sits where the settings' hosts put it, so
		// its row is drawn under the list rather than in it.
		locals := rows
		for i, pr := range rows {
			if pr.remote != nil {
				locals = rows[:i]
				break
			}
		}
		remotes := rows[len(locals):]
		if len(locals) > 0 {
			// The projects are one list, so one that comes, goes or is
			// reordered glides to its place and the rows below close the
			// gap, instead of jumping there.
			list := ui.List(locals, func(pr *project) string { return pr.ID }, func(pr *project, _ ui.ListRow) {
				w.live(func() { w.projectRow(tk, pr) })
			}).MoveAnimation(ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut}).
				Style(style.Gap(8), style.Padding(8, 0, 8, 0))
			// A drag moves a project to where it is let go. While the search
			// filters the list its rows are only the matches, not the
			// sidebar, so there is no order a drop among them could set.
			if strings.TrimSpace(w.searchQuery) == "" && len(locals) > 1 {
				// The air above the first row and below the last leaves room
				// for the line a drop draws there: against the list's edges
				// its own clip would cut it away.
				list.Reorder(func(moved []int, to int) {
					w.moveSidebarProject(locals, moved, to)
				})
			}
		}
		if len(remotes) > 0 {
			// The gap the list puts between its rows holds here too, so the
			// Macs read as its tail.
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				for _, pr := range remotes {
					w.projectRow(tk, pr)
				}
			})
		}
	}
	ui.Spacer()
	// Idle sessions sit at the very bottom, under everything that is running,
	// so putting one away clears the list without hiding the work.
	w.idleSessionSection(tk)
}

// sidebarFooter is the rule and the two menus under the list.
func (w *workspace) sidebarFooter(tk tokens) {
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tk.Border))
	ui.Row().Style(style.Height(iconSize), style.Gap(2), style.Padding(0, 8, 0, 2)).Children(func() {
		iconMenuButton(tk, "monitor", w.remoteMenu, locales.RemoteMenuHint())
		// An update that a check found sits beside the Macs, where
		// the app's own state is, and opens the update window. It
		// goes when the version it offered is skipped or installed.
		if w.updateVersion != "" {
			iconButton(tk, "update", updater.CheckForUpdates, locales.UpdateAvailableHint())
		}
		ui.Spacer()
		iconButton(tk, "chart", func() { w.openStats() }, locales.StatsTitle())
		iconButton(tk, "setting", func() { w.openSettings() }, locales.ShortcutSettings()+" (⌘,)")
	})
}

// sidebarHeader is the sidebar's top row. The window drags from it, and the
// toggle at its far left is the only control there: search and new project
// sit at its right end, against the panes, where they are out of the hand's
// way while it reads the list.
func (w *workspace) sidebarHeader(tk tokens) ui.Element {
	c := ui.Current()
	var usage ui.Element
	bar := c.TitleBar()
	// Six points taller than a pane's header: the sidebar starts at the
	// window's top, and its row shares the pane title's line, which a pane
	// card reaches through its own inset.
	ui.Row().Style(style.Height(headerHeight+6), style.Dynamic(func() style.Attr { return style.Padding(16, 8, 0, bar.Get().Left+6+iconSize+8) })).
		DragWindow().Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(iconSize), style.Align(style.Center), style.Gap(6)).Children(func() {
			w.dragArea(tk)
			usage = iconButtonSized(tk, "gauge", iconSize, 16, iconOnMaterial, w.toggleResourceMeter,
				locales.ResourceUsage())
			iconButtonSized(tk, "search", iconSize, 16, iconOnMaterial, w.toggleSearch,
				locales.SearchProjects())
			iconButtonSized(tk, "plus", iconSize, 16, iconOnMaterial, func() { w.pickProject() },
				locales.ShortcutNewProject()+" (⌘⇧N)")
		})
	})
	return usage
}

// toggleSearch opens the search over the window's middle, as a palette
// opens, or closes it and drops the filter, so the list comes back whole.
func (w *workspace) toggleSearch() {
	if w.searchOpen {
		w.closeSearch()
		return
	}
	if w.drawer.find.open {
		w.closeFileFinder()
	}
	w.searchOpen = true
	w.invalidate()
}

// closeSearch puts the box away and drops the query with it: a filter no
// field shows would outlive the search that made it.
func (w *workspace) closeSearch() {
	w.searchOpen = false
	w.searchQuery = ""
	w.invalidate()
}

// searchHit is one session the query finds, under the project it belongs to.
type searchHit struct {
	project *project
	session *session
}

// searchHits lists what the query finds, in the order the box shows it.
func (w *workspace) searchHits() []searchHit {
	q := strings.ToLower(strings.TrimSpace(w.searchQuery))
	var hits []searchHit
	for _, pr := range w.allProjects() {
		hit := strings.Contains(strings.ToLower(pr.name()), q) ||
			strings.Contains(strings.ToLower(pr.Dir), q)
		for _, s := range pr.Sessions {
			if hit || strings.Contains(strings.ToLower(sessionLabel(s)), q) {
				hits = append(hits, searchHit{project: pr, session: s})
			}
		}
	}
	return hits
}

// searchDialog is the search: one field over the middle of the window, and
// under it the sessions the query finds, each under its project. Choosing one
// opens it as its sidebar row would; Escape or a press outside the panel
// closes the box.
//
// The field keeps the keyboard while Up, Down, Home and End move the choice
// under it, as a combo box's do, and Return opens the choice: typing and
// choosing are one motion, without reaching for the pointer.
func (w *workspace) searchDialog(tk tokens) {
	ui.DialogBase(w.dialogOpen(&w.searchOpen), func(back, panel ui.Element) {
		// A light scrim: the list behind is what the query changes, so the
		// window stays readable under the box.
		shade := style.RGBA(0, 0, 0, 0.10)
		if tk.Dark {
			shade = style.RGBA(0, 0, 0, 0.32)
		}
		back.Style(style.Background(shade))
		// The box rises and fades in over the window, as the drawer and the
		// reply reader slide in. It leaves the same way, so closing the search
		// does not blink the window back in one frame.
		panel.Style(
			style.Width(520), style.Overflow(style.Clip), style.Radius(12),
			ui.Animate(&ui.Transition{
				Animation:    ui.Animation{Duration: dialogMotion, Ease: ui.EaseOut},
				ExitDuration: dialogExitMotion,
				Pose:         true,
				Opacity:      true,
				Colors:       true,
				Shadow:       true,
			}),
			style.Enter(style.Y(-10), style.Scale(0.98)),
			style.Exit(style.Y(-6), style.Scale(0.99)),
		)
		if liquid() && tk.Dark {
			panel = panel.Style(style.Background(style.Transparent), style.Shadow(style.BoxShadow{Y: 40, Blur: 100, Color: style.RGBA(0, 0, 0, 0.5)})).Material(dialogGlass(tk))
		} else {
			panel = panel.Style(style.Background(tk.Background))
			panel = raised(panel, tk)
		}
		panel.Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				query := w.field(&w.searchQuery)
				field := ui.Row().Style(style.Height(52), style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.PaddingStart(16), style.PaddingEnd(16), style.Cursor(style.CursorText))
				var in *ui.TextInputElement
				field.OnClick(func() { in.Focus() }).Children(func() {
					ui.Image(func() ui.ImageSource { return iconSource("search", colorHex(tk.MutedForeground)) }).Style(style.Width(16), style.Height(16)).IgnoreInput(true)
					in = ui.TextInputBase(query)
					in.Placeholder(locales.SearchPlaceholder()).Label(locales.SearchProjects())
					in.Style(style.PlaceholderColor(tk.MutedForeground), style.FontSize(14), style.FontWeight(300), style.Width(style.Fill))
					in.AutoFocus()
				})
				// Typing filters the list under the field; Up, Down, Home
				// and End move the choice; Return opens it.
				in.OnChange(func() {
					w.searchCursor = 0
					w.invalidate()
				})
				in.OnKey(func(ev ui.KeyEvent) bool {
					hits := w.searchHits()
					n := len(hits)
					if n == 0 {
						return false
					}
					switch ev.Key {
					case ui.KeyDown:
						w.searchCursor = min(w.searchCursor+1, n-1)
					case ui.KeyUp:
						w.searchCursor = max(w.searchCursor-1, 0)
					case ui.KeyHome:
						w.searchCursor = 0
					case ui.KeyEnd:
						w.searchCursor = n - 1
					default:
						return false
					}
					w.invalidate()
					return true
				})
				in.OnSubmit(func() {
					hits := w.searchHits()
					if len(hits) == 0 {
						return
					}
					w.selectSession(hits[w.searchCursor].session.ID)
					w.closeSearch()
				})
				// The field has the keyboard as the box opens, so the
				// search begins with the typing that follows the click.
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tk.Border))
				ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(360), style.Padding(6)).
					ScrollbarStyle(sidebarScrollbar).Children(func() {
					w.live(func() {
						hits := w.searchHits()
						if w.searchCursor >= len(hits) {
							w.searchCursor = max(0, len(hits)-1)
						}
						w.searchResults(tk, hits)
					})
				})
			})
		})
	})
}

// searchResults lists what the query finds, the way the sidebar would: a
// project's name over the sessions it holds.
func (w *workspace) searchResults(tk tokens, hits []searchHit) {
	if len(hits) == 0 {
		ui.Text(locales.SearchEmpty()).Style(style.FontSize(13), style.TextColor(tk.MutedForeground), style.Padding(10, 8, 10, 8))
		return
	}
	for i, h := range hits {
		if i == 0 || hits[i-1].project != h.project {
			// The name of a group stands clear of the group above it, so the
			// hits read as groups rather than one long column.
			padTop := float32(3)
			if i > 0 {
				padTop = 12
			}
			ui.Text(h.project.name()).Style(style.FontSize(11), style.FontWeight(400), style.SingleLine(true), style.Shrink(1), style.TextColor(tk.MutedForeground), style.Padding(padTop, 8, 3, 8))
		}
		w.searchResultRow(tk, h.session, i == w.searchCursor)
	}
}

// searchResultRow is one session the search found: the mark its sidebar row
// wears, and its name. A press or Return opens it, as that row's press would.
func (w *workspace) searchResultRow(tk tokens, s *session, chosen bool) {
	row := ui.ButtonBase().Style(style.Height(32), style.Width(style.Fill), style.Justify(style.Start), style.Align(style.Center), style.Gap(8), style.PaddingStart(10), style.PaddingEnd(10), style.Radius(sidebarRowRadius()), style.Margin(2, 2, 2, 2),
		style.Hover(style.Background(tk.Foreground.Alpha(0.08)))).
		Label(sessionLabel(s)).Role(ui.RoleGroup).AccessSelected(chosen)
	if chosen {
		if liquid() {
			row = rowSkin(row, tk)
		} else {
			row = row.Style(style.Background(tk.Foreground.Alpha(0.08)))
		}
	}
	pick := func() {
		w.selectSession(s.ID)
		w.closeSearch()
	}
	row.OnClick(pick).Children(func() {
		if agent := s.agent(); agent != nil {
			if src := agentLogoSource(agent.Kind, tk); src != nil {
				imageOf(src).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
			}
		} else {
			ui.Image(func() ui.ImageSource { return iconSource("terminal", colorHex(tk.MutedForeground)) }).Style(style.Width(14), style.Height(14)).IgnoreInput(true)
		}
		ui.Text(sessionLabel(s)).Style(style.FontSize(sidebarRowFont), style.FontWeight(400), style.SingleLine(true), style.TextColor(tk.Foreground))
	})
}

func (w *workspace) sidebarToggle(tk tokens) {
	iconButton(tk, "panel-left", func() {
		w.settings.SidebarCollapsed = !w.settings.SidebarCollapsed
		w.settings.save()
		w.invalidate()
	}, locales.ShortcutToggleSidebar()+" (⌘B)")
}

// projectRow is a folder header: it folds its sessions in and out, and offers
// another session or closing the project on hover. The header reads as a
// label above its sessions, lighter and smaller than them, with no fill of
// its own: the session card is the only thing that takes a surface.
func (w *workspace) projectRow(tk tokens, pr *project) {
	open := !w.collapsed[pr.ID] || strings.TrimSpace(w.searchQuery) != ""
	hover := ui.NewSignal(false)
	focus := ui.NewSignal(false)
	active := func() bool { return hover.Get() || focus.Get() }
	label := func() style.Color {
		if active() {
			return tk.Foreground
		}
		return groupLabelColor(tk)
	}
	row := ui.ButtonBase().Style(
		style.Height(sidebarRowHeight), style.Padding(0, sidebarRowEnd, 0, sidebarRowInset), style.Gap(sidebarRowGap),
		style.Radius(sidebarRowRadius()), style.Margin(rowMarginY, 2, rowMarginY, 2),
		style.BorderWidth(1), style.BorderColor(style.Transparent), style.Justify(style.Start), style.Align(style.Center),
		style.Hover(style.Background(tk.Foreground.Alpha(0.045))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
	).Label(pr.name()).Role(ui.RoleGroup).Expanded(open)
	row.OnHover(func(in bool) { hover.Set(in) }).OnFocus(func(in bool) { focus.Set(in) })
	toggle := func() { w.toggleProject(pr) }
	// A session let go on the header goes first in this project: a project
	// folded shut has no rows to drop on, and its header is the way in. It
	// opens, so the session it took is the one the gesture made.
	header := ui.NewSignal(sessionDropNone)
	if pr.remote == nil {
		row.OnDragMove(func(sessionMoved, ui.Point) { header.Set(sessionDropAfter) })
		row.OnDragOver(func(sessionMoved, over bool) {
			if !over {
				header.Set(sessionDropNone)
			}
		})
		row.OnDrop(func(v sessionMoved, at ui.Point) {
			var first *session
			if len(pr.Sessions) > 0 {
				first = pr.Sessions[0]
			}
			w.moveSession(v.Project, v.Session, pr, first, sessionDropBefore)
			delete(w.collapsed, pr.ID)
		})
	}
	row.OnClick(toggle).ContextMenu(func(m *ui.Menu) { w.projectRowMenu(m, pr) }).Children(func() {
		chevron := "chevron-right"
		if open {
			chevron = "chevron-down"
		}
		ui.Image(func() ui.ImageSource { return iconSource(chevron, colorHex(label())) }).Style(style.Width(12), style.Height(12)).OnClick(toggle)
		// A paired Mac wears the monitor its menu does, so it reads as a
		// host rather than another checkout.
		if pr.remote != nil {
			ui.Image(func() ui.ImageSource { return iconSource("monitor", colorHex(label())) }).Style(style.Width(13), style.Height(13)).OnClick(toggle)
		}
		ui.Text(func() string { return pr.name() }).Style(style.FontSize(sidebarRowFont), style.FontWeight(400), style.SingleLine(true), style.Shrink(1), style.TextColor(label)).OnClick(toggle)
		ui.Spacer().OnClick(toggle)
		if pr.remote != nil && pr.remote.conn.err != "" {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(tk.Waiting)).
				Tooltip(pr.remote.conn.err).OnClick(toggle)
		}
		// The + makes the session where it belongs: here for a local
		// project, on the host for a paired Mac. A local one offers the
		// agents under the same button. It stays in the row while it is
		// not hovered, so the menu it opened still has a button to report
		// its choice to after the pointer moves onto the menu.
		if pr.remote != nil {
			ui.Show(active, func() {
				iconButtonSmall(tk, "plus", func() { _, _ = w.newSession(pr, nil, pr.Dir) },
					locales.ShortcutNewSession()+" (⌘T)")
			})
		} else {
			plus := iconMenuButtonSmall(tk, "plus", func(m *ui.Menu) {
				w.newSessionMenu(m, pr)
			}, locales.ShortcutNewSession()+" (⌘T)")
			// The pointer's arrival reveals the button; the keyboard's does
			// the same, so a row reached by Tab is not a row without a menu.
			plus.Style(style.Opacity(func() float32 {
				if active() {
					return 1
				}
				return 0
			})).AccessHidden(func() bool { return !active() })
		}
		// The menu stays in the row while it is not hovered, for the same
		// reason the + does: the pointer moves onto the menu to choose an
		// item, and the button has to be there to report the choice.
		more := iconMenuButtonSmall(tk, "ellipsis", func(m *ui.Menu) {
			w.projectRowMenu(m, pr)
		}, locales.More())
		more.Style(style.Opacity(func() float32 {
			if active() {
				return 1
			}
			return 0
		})).AccessHidden(func() bool { return !active() })
		ui.Show(active, func() {
			iconButtonSmall(tk, "x", func() { w.closeProject(pr) }, locales.CloseProject())
		})
		ui.Dynamic(func() { sessionDropLine(header.Get(), sidebarRowHeight) })
	})
	if !open {
		return
	}
	// A host's projects are folders of their own under its row: sessions sit
	// under the folder they run in, and each folder's + makes a session
	// there, so the new shell starts in that project rather than in whichever
	// one the host happened to have selected. A host that sends no projects
	// keeps its sessions flat under its row, as before.
	if pr.remote != nil {
		for _, g := range pr.remote.conn.groups(pr.Sessions) {
			w.remoteProjectRow(tk, pr, g, 0)
		}
		return
	}
	for _, s := range pr.Sessions {
		w.sessionRow(tk, pr, s, 0)
	}
}

// newSessionMenu is the project row's +: the terminal the button used to
// make straight away, then the agents. An agent starts in a worktree of its
// own, so choosing one both opens the checkout and enters the agent there.
func (w *workspace) newSessionMenu(m *ui.Menu, pr *project) {
	terminal := m.Item(locales.NewTerminal()).ID("terminal").
		Shortcut(ui.Cmd, ui.KeyT)
	if icon := terminalMenuIcon(); icon != nil {
		terminal = terminal.Icon(icon)
	}
	terminal.OnClick(func() { _, _ = w.newSession(pr, nil, pr.Dir) })
	app := m.Item(locales.NewSweetApp()).ID("sweet-app")
	if icon := agentMenuIcon(agentSweet); icon != nil {
		app = app.Icon(icon)
	}
	app.OnClick(func() { w.newSweetAppSession(pr) })
	m.Separator()
	for _, kind := range agentKinds() {
		kind := kind
		item := m.Item(kind.name()).ID(string(kind))
		if icon := agentMenuIcon(kind); icon != nil {
			item = item.Icon(icon)
		}
		item.OnClick(func() { w.newAgentSession(pr, kind) })
	}
}

// remoteProjectRow is one of a host's folders under its row: its sessions,
// the + that makes another there, and the fold that hides them. A host that
// named no project draws its sessions with no folder row of their own.
func (w *workspace) remoteProjectRow(tk tokens, pr *project, g remoteProjectGroup, indent float32) {
	if g.project.ID == "" && g.project.Name == "" {
		for _, s := range g.sessions {
			w.sessionRow(tk, pr, s, indent)
		}
		return
	}
	key := remoteGroupKey(pr.ID, g.project.ID)
	open := !w.collapsed[key] || strings.TrimSpace(w.searchQuery) != ""
	hover := ui.NewSignal(false)
	focus := ui.NewSignal(false)
	active := func() bool { return hover.Get() || focus.Get() }
	label := func() style.Color {
		if active() {
			return tk.Foreground
		}
		return groupLabelColor(tk)
	}
	row := ui.ButtonBase().Style(style.Height(sidebarRowHeight), style.PaddingStart(sidebarRowInset+indent), style.PaddingEnd(sidebarRowEnd), style.Gap(sidebarRowGap), style.Radius(sidebarRowRadius()), style.Margin(rowMarginY, 2, rowMarginY, 2), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Justify(style.Start), style.Align(style.Center),
		style.Hover(style.Background(tk.Foreground.Alpha(0.045)))).
		Label(g.project.Name).Role(ui.RoleGroup).Expanded(open)
	row.OnHover(func(in bool) { hover.Set(in) }).OnFocus(func(in bool) { focus.Set(in) })
	toggle := func() {
		if w.collapsed[key] {
			delete(w.collapsed, key)
		} else {
			w.collapsed[key] = true
		}
		w.invalidate()
	}
	row.OnClick(toggle).Children(func() {
		chevron := "chevron-right"
		if open {
			chevron = "chevron-down"
		}
		ui.Image(func() ui.ImageSource { return iconSource(chevron, colorHex(label())) }).Style(style.Width(12), style.Height(12)).OnClick(toggle)
		ui.Image(func() ui.ImageSource { return iconSource("folder", colorHex(label())) }).Style(style.Width(13), style.Height(13)).IgnoreInput(true).OnClick(toggle)
		ui.Text(func() string { return g.project.Name }).Style(style.FontSize(sidebarRowFont), style.FontWeight(400), style.SingleLine(true), style.Shrink(1), style.TextColor(label)).Tooltip(g.project.Dir).OnClick(toggle)
		ui.Spacer().OnClick(toggle)
		ui.Show(active, func() {
			iconButtonSmall(tk, "plus", func() {
				delete(w.collapsed, pr.ID)
				pr.remote.conn.newSession(g.project.ID)
			}, locales.ShortcutNewSession()+" (⌘T)")
		})
	})
	if !open {
		return
	}
	for _, s := range g.sessions {
		w.sessionRow(tk, pr, s, indent+12)
	}
}

// sessionRow is one piece of work in a project: an agent's mark or a terminal
// glyph, its name, a spinner in the mark's slot while its agent works, and a
// menu button on hover. The selected row is a card on the sidebar's surface, so
// the eye finds it without an accent colour. The button's place is kept
// while the pointer is away, so the name does not move as it comes and goes.
func (w *workspace) sessionRow(tk tokens, pr *project, s *session, indent float32) {
	sel := s.ID == w.SelectedSession
	hover := ui.NewSignal(false)
	focus := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	active := func() bool { return hover.Get() || focus.Get() }
	row := ui.ButtonBase().Style(
		style.Height(sidebarRowHeight), style.PaddingStart(sidebarRowInset+indent+sidebarRowStep), style.PaddingEnd(sidebarRowEnd),
		style.Gap(sidebarRowGap), style.Radius(sidebarRowRadius()), style.Margin(rowMarginY, 2, rowMarginY, 2),
		style.BorderWidth(1), style.BorderColor(style.Transparent), style.Justify(style.Start), style.Align(style.Center),
		style.Hover(style.Background(tk.Foreground.Alpha(0.045))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
		style.Opacity(func() float32 {
			if dragging.Get() {
				// The row stays where it was, dimmed, while its copy
				// follows the pointer to the place it will take.
				return 0.4
			}
			return 1
		}),
	).Label(sessionLabel(s)).Role(ui.RoleGroup).AccessSelected(sel)
	if w.sidebarFocusReq == s.ID {
		row = row.AutoFocus()
		w.sidebarFocusReq = ""
	}
	row.OnHover(func(in bool) { hover.Set(in) }).OnFocus(func(in bool) {
		focus.Set(in)
		if in {
			w.sidebarFocus = s.ID
		}
	}).OnDragging(func(in bool) { dragging.Set(in) })
	// The hairline is reserved on every row, so selecting one does not shift
	// its contents by a pixel. The chosen row is a card on the sidebar's
	// surface; the pointer's row keeps the quiet ink wash.
	if sel {
		if liquid() {
			row = rowSkin(row, tk)
		} else {
			fill := tk.Raised
			if tk.Dark {
				fill = tk.Foreground.Alpha(0.10)
			}
			row = lit(lifted(row.Style(style.Background(fill)), tk), tk)
		}
	}
	pick := func() { w.selectSession(s.ID) }
	activity := sessionActivityState(s)
	markColor := func() style.Color {
		if sel || active() {
			return tk.Foreground
		}
		return tk.MutedForeground
	}
	// The row drags its session, and takes another one let go above or
	// below its middle: one gesture orders a project's work and takes a
	// session to another project. A host's rows are its own, and move for
	// neither.
	placeSig := ui.NewSignal(sessionDropNone)
	if pr.remote == nil {
		row = row.Drag(sessionMoved{Project: pr, Session: s})
		row.OnDragMove(func(v sessionMoved, at ui.Point) {
			placeSig.Set(sessionDropAtRow(row, at, v, s))
		})
		row.OnDragOver(func(v sessionMoved, over bool) {
			if !over {
				placeSig.Set(sessionDropNone)
			}
		})
		row.OnDrop(func(v sessionMoved, at ui.Point) {
			w.moveSession(v.Project, v.Session, pr, s, sessionDropAtRow(row, at, v, s))
		})
	}
	row.OnClick(pick).ContextMenu(func(m *ui.Menu) { w.sessionRowMenu(m, s) }).Children(func() {
		agent := s.agent()
		// Every mark takes the same slot, so selecting a row or an agent
		// changing its state never moves the label beside it.
		const markSize float32 = 18
		mark := func(child func()) {
			ui.Box().Style(style.Width(markSize), style.Height(markSize), style.Align(style.Center), style.Justify(style.Center)).OnClick(pick).Children(child)
		}
		sweetPane := s.sweetApp()
		switch {
		case activity == activityWorking:
			// A spinner where the session's mark sits, so a glance reads the
			// session as working.
			mark(func() {
				loading.Dual(loading.Options{Size: 15, Color: tk.Foreground}).IgnoreInput(true)
			})
		case sweetPane != nil:
			if src := agentLogoSource(agentSweet, tk); src != nil {
				mark(func() {
					imageOf(src).Style(style.Width(sidebarRowMark), style.Height(sidebarRowMark)).IgnoreInput(true)
				})
			}
		case agent != nil:
			if src := agentLogoSource(agent.Kind, tk); src != nil {
				mark(func() {
					imageOf(src).Style(style.Width(sidebarRowMark), style.Height(sidebarRowMark)).IgnoreInput(true)
				})
			}
		default:
			if sel && glassChrome() {
				// Rex's chosen terminal: a small ink chip with a light glyph,
				// so the selected row reads before its label does.
				if src := iconSource("terminal", colorHex(tk.Background)); src != nil {
					ui.Box().Style(style.Width(markSize), style.Height(markSize), style.Radius(4), style.Background(tk.Foreground), style.Align(style.Center), style.Justify(style.Center)).OnClick(pick).Children(func() {
						imageOf(src).Style(style.Width(11), style.Height(11)).IgnoreInput(true)
					})
				}
			} else {
				ui.Image(func() ui.ImageSource {
					return iconSource("terminal", colorHex(markColor()))
				}).Style(style.Width(sidebarRowMark), style.Height(sidebarRowMark)).IgnoreInput(true)
			}
		}
		label := sessionLabel(s)
		// The name reads still: the spinner in the mark's slot is what says
		// the session works, and a name that moves beside it says nothing
		// more while it asks for a frame every step.
		// The name keeps its head and its tail: the naming convention puts
		// the date first and the work it is about last, and a sidebar this
		// wide would otherwise cut the half that tells two sessions apart.
		labelEl := ui.Text(func() string { return label }).Style(style.FontSize(sidebarRowFont), style.FontWeight(400), style.SingleLine(true), style.Shrink(1), style.TextColor(func() style.Color {
			switch activity {
			case activityWorking, activityWaiting:
				return tk.Foreground
			}
			if sel || active() {
				return tk.Foreground
			}
			return tk.MutedForeground
		})).TruncateMiddle()
		labelEl.OnClick(pick)
		ui.Spacer().OnClick(pick)
		if s.unread && !sel && activity == "" {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(tk.Working)).
				Role(ui.RoleStatus).Label(locales.SessionUnread()).Tooltip(locales.SessionUnread()).OnClick(pick)
		}
		// The row's menu, where the close button used to be: renaming
		// and the two ways a session goes are one press away, exactly
		// as the right-click offers them. It keeps its place while the
		// row is not hovered, so the menu it opened still has a button
		// to report its choice to after the pointer moves onto it.
		more := iconMenuButtonSmall(tk, "ellipsis", func(m *ui.Menu) {
			w.sessionRowMenu(m, s)
		}, locales.More())
		more.Style(style.Opacity(func() float32 {
			if active() {
				return 1
			}
			return 0
		})).AccessHidden(func() bool { return !active() })
		ui.Dynamic(func() {
			sessionDropLine(placeSig.Get(), sidebarRowHeight)
		})
	})
}

// sessionHasSweetApp reports whether any pane of the session is a native
// Sweet App pane, so the sidebar uses the Sweet mark and title.
func (s *session) sweetApp() *pane {
	if s == nil || s.Root == nil {
		return nil
	}
	for _, p := range s.Root.panes() {
		if p != nil && p.sweet != nil {
			return p
		}
	}
	return nil
}

// sessionLabel is what the sidebar calls a session: the name the user gave
// it, else its branch, its agent when one runs there, or the terminal title.
// The manual name comes first, so an agent renaming the branch or the title
// cannot change a name the user set.
func sessionLabel(s *session) string {
	if s.Label != "" {
		return s.Label
	}
	// A session on another Mac is called what its host calls it, with the
	// host's activity mark dropped: the row already wears the agent's logo.
	if s.remote != nil && s.remote.title != "" {
		return cleanTitle(s.remote.title)
	}
	// The first pane is the work the row stands for, so its name names the
	// session too: one named by hand, or made from its first message.
	if s.Root != nil {
		ps := s.Root.panes()
		if len(ps) > 0 && ps[0].Label != "" {
			return ps[0].Label
		}
		for _, p := range ps {
			if p.Worktree != nil && p.Worktree.Branch != "" {
				return p.Worktree.Branch
			}
		}
	}
	if agent := s.agent(); agent != nil {
		return agent.Kind.name()
	}
	return s.title()
}

// sidebarProjectRows is what the sidebar lists: the projects open here, then
// the paired Macs, whose sessions are sessions of the same code, filtered by
// the search box.
func (w *workspace) sidebarProjectRows() []*project {
	rows := make([]*project, 0, len(w.Projects)+len(w.remoteProjects))
	for _, pr := range w.Projects {
		if w.projectVisible(pr) {
			rows = append(rows, pr)
		}
	}
	for _, pr := range w.remoteProjects {
		if w.projectVisible(pr) {
			rows = append(rows, pr)
		}
	}
	return rows
}

// moveSidebarProject puts the dragged project rows where the list let them
// go: rows are the local projects as the list drew them, moved the rows it
// dragged, and to the row they go before, the number of rows for the end.
// What it leaves is the sidebar's order, and the layout keeps it.
//
// The rows are the whole local list — the list reorders only while nothing
// filters it — so the order it makes is the one the projects keep.
func (w *workspace) moveSidebarProject(rows []*project, moved []int, to int) {
	if len(moved) == 0 || to < 0 || to > len(rows) {
		return
	}
	moving := make(map[*project]bool, len(moved))
	for _, i := range moved {
		if i < 0 || i >= len(rows) {
			return
		}
		moving[rows[i]] = true
	}
	rest := make([]*project, 0, len(rows)-len(moving))
	for _, pr := range rows {
		if !moving[pr] {
			rest = append(rest, pr)
		}
	}
	// The rows a drop goes before count its dragged ones too, so take them
	// out of the place the rest go in.
	pos := to
	for _, i := range moved {
		if i < to {
			pos--
		}
	}
	pos = max(0, min(pos, len(rest)))
	order := make([]*project, 0, len(rows))
	order = append(order, rest[:pos]...)
	for _, pr := range rows {
		if moving[pr] {
			order = append(order, pr)
		}
	}
	order = append(order, rest[pos:]...)
	w.Projects = order
	w.invalidate()
	w.scheduleSave()
}

// projectVisible matches the search box against the folder and its sessions.
func (w *workspace) projectVisible(pr *project) bool {
	q := strings.ToLower(strings.TrimSpace(w.searchQuery))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(pr.name()), q) ||
		strings.Contains(strings.ToLower(pr.Dir), q) {
		return true
	}
	for _, s := range pr.Sessions {
		if strings.Contains(strings.ToLower(sessionLabel(s)), q) {
			return true
		}
	}
	return false
}

// sessionActivityState folds the panes' hook events and terminal title marks
// into one sidebar indicator. A running subagent counts as work even when its
// pane's turn has ended: a background one is exactly the case where the prompt
// has returned but the session is still busy.
func sessionActivityState(s *session) string {
	working := false
	if s.Root == nil {
		return ""
	}
	for _, p := range s.Root.panes() {
		if p.conn != nil {
			if n := p.conn.outputTotal(); n != p.outSeen {
				p.outSeen, p.outAt = n, time.Now()
			}
		}
		if p.outAt.IsZero() {
			p.outAt = time.Now()
		}
		if p.activity != nil && p.activity.State == activityWaiting {
			return activityWaiting
		}
		// An agent that waits on a permission request or a question says so
		// in its title too, and a pane opened mid-wait has no event to read.
		if p.titleWaiting() {
			return activityWaiting
		}
		if p.working() {
			working = true
		}
	}
	if working {
		return activityWorking
	}
	return ""
}

// activityQuiet is how long a pane marked at work may say nothing at all
// before the mark is taken as stale: a hook that never came, or one the
// other Mac told us about and never corrected.
const activityQuiet = 90 * time.Second

// working reports whether an agent is at work in the pane: a turn its hooks
// have not ended, a subagent still running, or a title whose spinner still
// moves. A pane opened or switched mid-turn can miss agent.start; its title
// still carries the animated spinner while it works, so the session loader
// does not stop under a running terminal. The sidebar's mark and the pane's
// beam both read it.
func (p *pane) paneBeam() bool {
	return p.sweet == nil && p.working()
}

func (p *pane) working() bool {
	working := p.subagentCount() > 0 || p.titleWorking() ||
		p.sweet != nil && (p.sweet.busy || p.sweet.compacting) ||
		p.activity != nil && p.activity.State == activityWorking && !p.activityLapsed()
	if !working {
		p.beamStart = time.Time{}
		return false
	}
	if p.beamStart.IsZero() {
		p.beamStart = time.Now()
	}
	return true
}

// beamOn reports whether the light should still paint in a frame that only
// paints. It reads the pane's state without the time windows working() uses:
// those judge a title's spinner and a quiet turn when the view is built, and
// the sidebar's loader keeps that answer until the next build. A paint frame
// that judged them again would drop the light before the loader beside it
// goes, and the two would read as split apart.
func (p *pane) beamOn() bool {
	if p.subagentCount() > 0 {
		return true
	}
	if p.activity != nil && (p.activity.State == activityIdle || p.activity.State == activityWaiting) {
		return p.titleWorking()
	}
	return true
}

// activityLapsed reports whether a working mark has gone stale: no output,
// no animating title, and no subagent still running.
func (p *pane) activityLapsed() bool {
	if p == nil || p.subagentCount() > 0 {
		return false
	}
	if p.titleWorking() {
		return false
	}
	// A local agent still in the foreground owns its turn. Thinking, a long
	// build or a slow tool call writes nothing to the terminal for minutes,
	// and the quiet rule used to drop the loader in the middle of that
	// work. The process scan clears the agent when it exits, and the rule
	// applies again from there.
	if p.remote == nil && p.agent != nil {
		return false
	}
	return time.Since(p.outAt) > activityQuiet
}

// subagentPillWidth measures the running-subagent chip before it is drawn, so
// the header can give it room beside the branch pill.
func (w *workspace) subagentPillWidth(p *pane) float32 {
	n := p.subagentCount()
	if n <= 0 {
		return 0
	}
	tw := ui.ShapeText(fmt.Sprint(n), style.Of(style.FontSize(10)), 0).Width
	return 12 + 6 + 4 + tw
}

// subagentPill is the pane header's running-subagent count, after the branch
// pill: the dot is the activity colour, so a child still running after its
// turn ended reads as work even when the pane itself is idle.
func (w *workspace) subagentPill(tk tokens, p *pane) {
	n := p.subagentCount()
	if n <= 0 {
		return
	}
	el := ui.Row().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX), style.Gap(4), style.Align(style.Center))
	dot := tk.Working
	if p.activity == nil || p.activity.State != activityWorking {
		// The turn is over but a child still runs: amber says the work
		// continued past the prompt that started it.
		dot = tk.Waiting
	}
	el = badge(el, tk, false)
	el.Tooltip(subagentHint(p)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
		ui.Text(fmt.Sprint(n)).Style(style.FontSize(chipFontNum), style.FontWeight(500), style.TextColor(tk.MutedForeground))
	})
}

// subagentHint names what the chip counts and whether any of it outlived the
// turn, which is the only "background" the header can see.
func subagentHint(p *pane) string {
	kinds := []string{}
	seen := map[string]bool{}
	for _, a := range p.subagentsJSON() {
		kind, _ := a["type"].(string)
		if kind != "" && !seen[kind] {
			seen[kind] = true
			kinds = append(kinds, kind)
		}
	}
	hint := locales.PaneSubagents(fmt.Sprint(p.subagentCount()))
	if len(kinds) > 0 {
		hint += " · " + strings.Join(kinds, ", ")
	}
	if p.activity == nil || p.activity.State != activityWorking {
		hint += " · " + locales.PaneSubagentsBackground()
	}
	return hint
}

// splitView mirrors gexi's recursive split tree. leading marks the child
// that touches the content's top-left corner: when the sidebar is collapsed,
// that one pane header makes room for the traffic lights and the toggle.
func (w *workspace) splitView(tk tokens, n *splitNode, leading bool) {
	if n == nil {
		return
	}
	if n.isLeaf() {
		w.paneView(tk, n.pane, leading)
		return
	}
	// Comfortable panes are cards with no seam between them: the gap is the
	// divider. mygo's split always draws a line, so this lays the cards out
	// by percentage instead.
	if w.settings.PaneStyle == paneComfortable {
		// The split's share moves on a spring, so a pane that opens or closes
		// takes its slot from the pane beside it instead of the layout
		// jumping to the new sizes in one frame. The ratio is the tree's own
		// value; the animated value only draws it, so a drag still writes the
		// ratio directly and the spring follows it.
		if n.anim == nil {
			n.anim = ui.AnimateTo(func() float32 {
				w.revision().Get()
				return n.ratio
			}, paneSpring)
		}
		ratio := func() style.Length {
			return style.Percent(n.anim.Get())
		}
		rest := func() style.Length {
			return style.Percent(100 - n.anim.Get())
		}
		if n.axis == axisHorizontal {
			ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Row().Style(style.Width(ratio), style.Height(style.Fill)).
					Children(func() { w.splitView(tk, n.first, leading) })
				ui.Row().Style(style.Width(rest), style.Height(style.Fill)).
					Children(func() { w.splitView(tk, n.second, false) })
			})
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Column().Style(style.Height(ratio), style.Width(style.Fill)).
					Children(func() { w.splitView(tk, n.first, leading) })
				ui.Column().Style(style.Height(rest), style.Width(style.Fill)).
					Children(func() { w.splitView(tk, n.second, false) })
			})
		}
		return
	}
	// A compact split keeps mygo's own divider, which the pointer drags. The
	// signal is the tree's ratio in the shape the split takes; a drag writes
	// it back to the tree, and the tree's own changes are copied in.
	if n.sig == nil {
		n.sig = ui.NewSignal(n.ratio)
		followSignal(w, n.sig, func() float32 { return n.ratio })
		ui.WatchFunc(n.sig.Get, func(v, _ float32) {
			if n.ratio != v {
				n.ratio = v
				w.scheduleSave()
			}
		}, nil)
	}
	if n.axis == axisHorizontal {
		ui.SplitPercent(n.sig,
			func() { w.splitView(tk, n.first, leading) },
			func() { w.splitView(tk, n.second, false) },
		).Style(style.Width(style.Fill), style.Height(style.Fill))
	} else {
		ui.SplitVerticalPercent(n.sig,
			func() { w.splitView(tk, n.first, leading) },
			func() { w.splitView(tk, n.second, false) },
		).Style(style.Width(style.Fill), style.Height(style.Fill))
	}
}

// zoomShortcut is the accelerator the menu and the pane's zoom button show,
// written as macOS writes it on a Mac keyboard.
const zoomShortcut = "⇧⌘↩"

// headerWidth is the width the header lays its parts out against. The frame
// that lands on a new size reads the one before it, so a resize that crosses
// one of the header's thresholds would show a part on that frame and drop it
// on the next, or the reverse, and the title would jump between them. A
// width is taken once two frames agree on it, so a size still settling
// cannot flip the header's parts, and a size the user has stopped at is
// followed on the frame after it settles.
func (p *pane) headerWidth(measured float32) float32 {
	if measured <= 0 {
		return p.headerW
	}
	// The first frame has nothing to hold against: it takes what it
	// measured, so a pane opens at its real width instead of at nothing.
	if p.headerW == 0 {
		p.headerW, p.headerWPrev = measured, measured
		return measured
	}
	if measured == p.headerW {
		p.headerWPrev = measured
		return p.headerW
	}
	// Two frames in a row at the new width: it is the size the pane has.
	if measured == p.headerWPrev {
		p.headerW = measured
	}
	p.headerWPrev = measured
	return p.headerW
}

func (w *workspace) paneView(tk tokens, p *pane, leading bool) {
	c := ui.Current()
	bar := c.TitleBar()
	card := w.settings.PaneStyle == paneComfortable

	hover := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	place := ui.NewSignal(paneDropNone)
	focused := func() bool {
		w.revision().Get()
		return p.ID == w.FocusedPane
	}
	full := func() bool { return focused() || hover.Get() }

	outer := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
	if card {
		outer = outer.Style(style.Padding(6))
	}
	// A pane takes another pane dropped on it: the side it lands on splits
	// toward that side, the middle trades the two. A pane on another Mac is
	// not moved by this window's drags: its layout belongs to the host.
	if p.remote == nil {
		outer.OnDragMove(func(v paneMoved, at ui.Point) {
			place.Set(dropPlaceOf(outer, at, v.Pane, p))
		})
		outer.OnDragOver(func(v paneMoved, over bool) {
			if !over {
				place.Set(paneDropNone)
			}
		})
		outer.OnDrop(func(v paneMoved, at ui.Point) {
			if dst := dropPlaceOf(outer, at, v.Pane, p); dst != paneDropNone {
				w.movePane(v.Pane, p, dst)
			}
			place.Set(paneDropNone)
		})
	}
	outer.OnHover(func(in bool) { hover.Set(in) })
	outer.Children(func() {
		// The card itself is the glass: its own sheet carries the pane's
		// surface, so a fade or an unfocused pane shows the same paper, not
		// an opaque backing box around it.
		panelBg := tk.Background
		if liquid() {
			panelBg = style.Transparent
		}
		col := ui.Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			// A pane at full strength is the one being typed into or the one
			// the pointer is over; the rest step back so the split reads as
			// one work surface with depth, not as equal peers.
			style.Opacity(func() float32 {
				w.revision().Get()
				if p.closing {
					return 0
				}
				return w.focusAmount(full())
			}),
			style.Hover(style.Opacity(1)),
			style.Background(func() style.Color {
				if dragging.Get() {
					return w.backdrop(tk)
				}
				return panelBg
			}),
			style.Scale(func() float32 {
				w.revision().Get()
				if p.closing {
					return 0.98
				}
				if dragging.Get() {
					return 1 - 0.025
				}
				return 1
			}),
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: focusMotion, Ease: ui.EaseOut},
				Opacity:   true,
				Pose:      true,
				Colors:    true,
				Shadow:    true,
			}),
		)
		// A pane enters only the first time it is drawn: the canvas is remade
		// whenever the split tree moves, and an unconditional Enter would
		// replay the arrival on every split, swap or new session.
		if !p.shown {
			p.shown = true
			col = col.Style(style.Enter(style.Opacity(0), style.Scale(0.97)))
		}
		if card {
			col = col.Style(style.Radius(windowRadius), style.Overflow(style.Clip))
			if !liquid() {
				col = col.Style(style.Background(tk.Background))
			}
			col = paneSkin(col, tk)
		}
		col.Children(func() {
			// Headers are always there: hiding them would leave the collapsed
			// sidebar toggle over bare terminal content.
			w.paneHeader(tk, p, leading, bar, hover, dragging, focused)
			// A native Sweet App pane is never a dormant terminal: clear any
			// stale flag and let sweetAppView start its Pi RPC on this frame.
			// Terminal panes restored as layout alone start here the first time
			// they are drawn: the frame that wakes one draws the empty card, and
			// the shell's first output brings the next one.
			if p.worktreePending.Load() {
				// A brand-new session waiting on its background worktree
				// check: its program is held, so neither the terminal nor the
				// Sweet App composer may start on this frame.
			} else if p.sweet != nil {
				p.dormant = false
				p.wakeErr = nil
			} else if p.dormant {
				w.wakePane(p)
			}
			// A pane whose program ended keeps its place and says why. The
			// banner sits above the terminal, which keeps its last screen,
			// and Restart resumes the same conversation in this slot.
			ui.Show(func() bool {
				w.revision().Get()
				return p.exited && !p.dormant && p.remote == nil && p.sweet == nil && keepExitedPane(p)
			}, func() {
				dot := tk.MutedForeground
				if p.exitAbnormal() {
					dot = tk.Danger
				}
				ui.Row().Style(
					style.Width(style.Fill), style.Height(32), style.Padding(0, panePadX),
					style.Gap(8), style.Align(style.Center),
					style.Background(tk.Foreground.Alpha(0.035)),
					style.BorderWidth(0, 0, 1, 0), style.BorderColor(tk.Border),
				).Tooltip(locales.PaneExitedNote(p.exitReason())).Children(func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
					ui.Text(locales.PaneExitedLabel()).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.TextColor(tk.Foreground))
					ui.Text(func() string {
						w.revision().Get()
						return p.exitReason()
					}).Style(style.FontSize(11.5), style.SingleLine(true), style.Shrink(1), style.TextColor(tk.MutedForeground))
					ui.Spacer()
					restart := func() { w.restartExitedPane(p) }
					ui.Row().Style(
						style.Height(chipHeight), style.NoShrink(true), style.Padding(0, chipPadX), style.Radius(chipRadius),
						style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.10)),
						style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
						style.Hover(style.Background(floatingFill(tk))),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true}),
					).Tooltip(locales.PaneRestartHint()).OnClick(restart).Children(func() {
						ui.Text(locales.PaneRestart()).Style(style.FontSize(11.5), style.FontWeight(500), style.SingleLine(true), style.TextColor(tk.Foreground)).OnClick(restart)
					})
				})
			})
			var el ui.Element
			if p.worktreePending.Load() {
				// The pane is already on screen; a centred spinner stands in
				// for the program until its worktree check finishes.
				el = ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					loading.Eclipse(loading.Options{Size: 18, Color: tk.MutedForeground}).IgnoreInput(true)
				})
			} else if p.sweet != nil {
				// A native Sweet App pane: its conversation and composer are
				// drawn by Gexi's own views, not a terminal grid.
				el = w.sweetAppView(tk, p)
			} else if p.term == nil {
				// A pane that has no terminal yet, or one whose program
				// would not start: the card is there and says so, rather
				// than the view reading a nil terminal.
				el = ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
				if p.wakeErr != nil {
					el = ui.Text(p.wakeErr.Error()).Style(style.Width(style.Fill), style.Height(style.Fill))
				}
			} else if p.remote != nil {
				// A pane on another Mac holds that Mac's grid in this Mac's
				// cells: same rows and columns, same line breaks, drawn at
				// this Mac's own font size rather than scaled to fit. The
				// screen is centred when the card is larger and scrolls when
				// it is smaller, so text is never shrunk into illegibility.
				area := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip))
				area.Children(func() {
					ui.Dynamic(func() {
						aw, ah := area.Size().Get().Width, area.Size().Get().Height
						natW, natH := mirrorSize(w, p)
						left, top := float32(0), float32(0)
						if natW > 0 && natH > 0 && aw > natW && ah > natH {
							left, top = (aw-natW)/2, (ah-natH)/2
						}
						terminal.View(p.term).Style(style.Width(natW), style.Height(natH), style.Position(style.Absolute), style.Left(left), style.Top(top))
					})
				})
				el = area
			} else {
				// The pane keeps its own card's grid: a watching Mac fits
				// the screen it gets into its card, rather than the host
				// resizing a pane someone here is looking at.
				el = terminal.View(p.term).Style(style.Width(style.Fill), style.Height(style.Fill))
				term := el
				ui.Effect(func() {
					b := term.Size().Get()
					if b.Width > 0 && b.Height > 0 {
						p.viewW, p.viewH = b.Width, b.Height
						if cols, rows := p.term.Size(); cols > 0 && rows > 0 {
							if cw := (b.Width - 2*panePadX) / float32(cols); cw > 0 {
								p.cellW = cw
								w.paneCellW = cw
							}
							if ch := (b.Height - 2*panePadY) / float32(rows); ch > 0 {
								p.cellH = ch
								w.paneCellH = ch
							}
						}
					}
				})
			}
			el.OnFocus(func(in bool) {
				if in && w.FocusedPane != p.ID {
					w.FocusedPane = p.ID
					if p.remote != nil {
						p.remote.conn.focusPane(p.remote.id)
					}
					w.invalidate()
				}
			})
			if w.focusReq == p.ID {
				el.Focus()
				w.focusReq = ""
			}
			// The completion sweep bends and lights the terminal itself;
			// the header above it takes no part.
			if fx := p.haloEffect(tk); fx != nil {
				el = el.Effect(fx)
			}
			// A running pull request or merge says its stages here, in the
			// corner, rather than in a hint that needs a hover.
			if p.remote == nil {
				w.live(func() { w.worktreeCheckpoints(tk, p) })
			}
			// The drop hint reads where the dragged pane would land.
			ui.Dynamic(func() {
				pl := place.Get()
				if pl != paneDropNone {
					paneDropHint(pl, card)
				}
			})
		})
		// A working pane's light rides the bottom edge of its card. It paints
		// after the terminal so the glow sits over the last rows, as the
		// library's does, instead of under the terminal's opaque background.
		if p.paneBeam() {
			still := ui.Untrack(func() bool { return c.Preferences().ReduceMotion || !w.appActive.Load() })
			start := p.beamStart
			// A title's mark is work only while it moves. Ask for a build
			// once its window is up, so a spinner that has stopped takes
			// the sidebar's loader and the light together, instead of
			// leaving the loader turning beside a light that went out.
			if p.titleWorking() {
				w.frames(titleWorkWindow)
			}
			col = col.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				// The beam paints in frames that only paint, so no frame
				// that builds the view comes round to notice the work is
				// over. Ask again here, every frame: a turn that ended
				// without its hook then takes the light with it instead of
				// leaving it running.
				if !p.beamOn() {
					return
				}
				pt.RepaintNext()
				paintPaneBeam(pt, r, tk, card, pt.Now(), still, start)
			})
		}
	})
}

// paneHeader is a pane's title row: the title's chip, the checkout and the
// branch, the running subagents, and the pane's own buttons.
//
// The frame and the buttons are made once, and only the part that names the
// pane is made again as the app changes. A header made again whole would
// take a button away in the middle of a press — mygo clicks what it pressed
// only while that element is still there — so a click on the way out of a
// pane was sometimes lost to a title change or a poll.
func (w *workspace) paneHeader(tk tokens, p *pane, leading bool, bar ui.Reader[ui.TitleBar], hover, dragging *ui.Signal[bool], focused func() bool) {
	left := func() float32 {
		// Follows the sidebar's state through the revision: the pane view is
		// not remade when the sidebar folds, so a bool captured at build time
		// would keep the header clear of traffic lights that no longer matter,
		// or under them when it folds.
		w.revision().Get()
		if leading && w.settings.SidebarCollapsed {
			return bar.Get().Left + 6 + iconSize + 8
		}
		return panePadX
	}
	headerH := w.paneHeaderHeight()
	headerBg := tk.Background
	if liquid() {
		headerBg = style.Transparent
	}
	// The line sits centered in the band: a 4pt bottom padding leaves the
	// content 4pt shorter than the band, so the 32pt line's center lands on
	// the traffic lights' and the sidebar toggle's (28pt), not below them.
	header := lit(ui.Row().Style(style.Height(headerH), style.Dynamic(func() style.Attr { return style.Padding(headerH-headerHeight, 6, 4, left()) }), style.Background(headerBg), style.Overflow(style.ClipY)).DragWindow(), tk)
	// The pane's name is renamed from anywhere on its header bar, not only
	// the few points the title itself covers.
	if p.remote == nil {
		header = header.ContextMenu(func(m *ui.Menu) { w.paneHeaderMenu(m, p) })
	}
	showActions := func() bool { return focused() || hover.Get() }
	header.Children(func() {
		line := ui.Row().Style(style.Width(style.Fill), style.Height(chromeLine(ui.Untrack(bar.Get))), style.Align(style.Center), style.Gap(4))
		line.Children(func() {
			w.paneHeaderName(tk, p, line, dragging, focused)
			w.dragArea(tk)
			w.paneActions(tk, p, ui.Untrack(bar.Get), showActions)
		})
	})
}

// paneHeaderName is the part of a pane's header that names it: its mark and
// title, the folder or checkout it is in, the branch it is on and the
// subagents running in it. It follows the app, so it is made again whenever
// the app's state changed, while the buttons beside it stay where they are.
func (w *workspace) paneHeaderName(tk tokens, p *pane, line ui.Element, dragging *ui.Signal[bool], focused func() bool) {
	w.live(func() {
		// The header keeps the title and the pane's buttons; the branch pill
		// and the path fit around them by what each one measures, so a
		// narrowing pane gives them up in that order and a wide one shows
		// them all.
		width := p.headerWidth(line.Bounds().W)
		if measured := line.Bounds().W; measured > 0 && measured != p.headerW {
			// A width the header has not settled on yet: one more build
			// takes it, and the parts fit to it.
			w.frames(16 * time.Millisecond)
		}
		movable := len(w.visiblePanes()) > 1 && p.remote == nil
		stripPad := float32(6)
		if width > 0 && width < 200 {
			stripPad = 3
		}
		agent := p.agent
		title := p.title()
		if p.sweet != nil {
			title = locales.NewSweetApp()
			if p.Label != "" {
				title = p.Label
			}
		} else if agent != nil && p.Label == "" {
			title = agent.Kind.name()
		}
		showMark := width == 0 || width >= 160
		markW := float32(0)
		if showMark {
			markW = 16
			if agent != nil || p.sweet != nil {
				markW = 13
			}
			markW += 4
		}
		titleW := ui.ShapeText(title, style.Of(style.FontSize(12), style.FontWeight(500)), 0).Width
		actionsW := p.headerActionsW
		if actionsW == 0 {
			actionsW = 120
			if width > 0 && width < 380 {
				actionsW = 56
			}
		}
		kept := 2*stripPad + markW + titleW + actionsW + 4*4
		info, hasPill := w.branchPillInfo(p)
		pillW := float32(0)
		if hasPill {
			pillW = branchPillWidth(info)
		}
		roomy := width == 0 || width >= paneHeaderRoomy
		showPill := hasPill && roomy && kept+pillW <= width
		pillSpace := float32(0)
		if showPill {
			pillSpace = pillW + 4
		}
		subW := w.subagentPillWidth(p)
		showSub := subW > 0 && roomy && kept+pillSpace+subW <= width
		subSpace := float32(0)
		if showSub {
			subSpace = subW + 4
		}
		pathRoom := width - kept - pillSpace - subSpace - 4
		if capRoom := width * 0.4; pathRoom > capRoom {
			pathRoom = capRoom
		}
		dir := p.dir()
		_, managed := worktreePaneName(dir)
		name := checkoutName(dir)
		merged := showPill && name == info.branch
		path := ""
		if !merged && roomy {
			room := pathRoom - 10
			tw := ui.ShapeText(name, style.Of(style.FontSize(11)), 0).Width
			if width == 0 || (room > 0 && tw <= room) {
				path = name
			}
		}
		// The buttons beside this are laid out by what it leaves: the fit
		// is worked out here and the buttons are made to it.
		canZoom := len(w.visiblePanes()) > 1 || w.isZoomed(p)
		left := width
		if width > 0 {
			left = width - markW - titleW - 2*stripPad - 8
			if left < 0 {
				left = 0
			}
		}
		fit := w.paneActionsFit(left, canZoom)
		need := float32(fit)*iconSize + float32(fit-1)*2
		showTags := width == 0 || left >= need+tagRoom
		if p.headerFit != fit || p.headerCanZoom != canZoom || p.headerShowTags != showTags {
			p.headerFit, p.headerCanZoom, p.headerShowTags = fit, canZoom, showTags
			// The buttons are made to this on the next frame, which lays
			// the path and the pill out beside the room they really take.
			w.frames(16 * time.Millisecond)
		}
		ui.Row().Style(style.Shrink(1), style.Align(style.Center), style.Gap(4)).Children(func() {
			strip := ui.Row().Style(style.Height(chipHeight), style.Align(style.Center), style.Shrink(1), style.Gap(4), style.Padding(0, stripPad), style.Radius(chipRadius), style.BorderWidth(1), style.BorderColor(style.Transparent))
			if movable {
				strip = strip.Style(style.Cursor(style.CursorGrab)).Drag(paneMoved{Pane: p}).Tooltip(locales.PaneDragHint())
				strip.OnDragging(func(in bool) { dragging.Set(in) })
			} else {
				strip = strip.DragWindow()
			}
			strip = badge(strip, tk, false)
			strip.Children(func() {
				if p.sweet != nil {
					if src := agentLogoSource(agentSweet, tk); src != nil && showMark {
						imageOf(src).Style(style.Width(13), style.Height(13))
					}
				} else if agent != nil && showMark {
					if src := agentLogoSource(agent.Kind, tk); src != nil {
						imageOf(src).Style(style.Width(13), style.Height(13))
					}
				} else if showMark {
					ui.Image(func() ui.ImageSource { return iconSource("terminal", colorHex(tk.MutedForeground)) }).Style(style.Width(16), style.Height(16))
				}
				titleShrink := float32(0)
				if width > 0 && width < 200 {
					titleShrink = 1
				}
				ui.Text(func() string {
					w.revision().Get()
					t := p.title()
					if p.sweet != nil {
						t = locales.NewSweetApp()
						if p.Label != "" {
							t = p.Label
						}
					} else if p.agent != nil && p.Label == "" {
						t = p.agent.Kind.name()
					}
					return t
				}).Style(style.FontSize(12), style.SingleLine(true), style.Shrink(titleShrink), style.TextColor(func() style.Color {
					if focused() {
						return tk.Foreground
					}
					return tk.MutedForeground
				}))
			})
			if path != "" {
				chip := ui.Row().Style(style.Height(chipHeight), style.Radius(chipRadius), style.Padding(0, chipPadX), style.Align(style.Center), style.Shrink(1))
				chip = badge(chip, tk, false)
				color := tk.MutedForeground
				if managed {
					color = tk.SystemAccent
				}
				chip.Tooltip(dir).Children(func() {
					ui.Text(path).Style(style.FontSize(chipFont), style.SingleLine(true), style.Shrink(1), style.TextColor(color))
				})
			}
			if showPill {
				hint := ""
				if merged {
					hint = locales.DrawerOpenChanges() + " · " + dir
				}
				w.branchPill(tk, p, hint)
			}
			if showSub {
				w.subagentPill(tk, p)
			}
		})
	})
}

// paneActionsShape is what decides which of a pane's buttons exist.
type paneActionsShape struct {
	fit      int
	canZoom  bool
	zoomed   bool
	showTags bool
	remote   bool
}

// paneActions is a pane's own buttons. They keep their room and fade, so the
// row does not jump as the pointer comes and goes, and they stay clickable
// while faded: a button that draws but takes no call is worse than one that
// is plainly absent, and the fade only says the header is idle.
//
// They are made anew only when the set of them changes, so the app changing
// while one is held does not take it away before the pointer lifts.
func (w *workspace) paneActions(tk tokens, p *pane, bar ui.TitleBar, showActions func() bool) {
	actions := ui.Row().Style(style.Gap(2), style.Height(chromeLine(bar)), style.Align(style.Center), style.NoShrink(true),
		style.Opacity(func() float32 {
			if showActions() {
				return 1
			}
			return 0
		}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}, Opacity: true}))
	actions.Children(func() {
		ui.DynamicOn(func() paneActionsShape {
			w.revision().Get()
			return paneActionsShape{
				fit:      p.headerFit,
				canZoom:  p.headerCanZoom,
				zoomed:   w.isZoomed(p),
				showTags: p.headerShowTags,
				remote:   p.remote != nil,
			}
		}, func(s paneActionsShape) {
			if s.showTags {
				if !s.remote {
					w.paneWorktreeButton(tk, p)
				} else {
					w.remoteWorktreeButton(tk, p)
				}
			}
			if s.fit >= 2 {
				iconButtonOnCard(tk, "columns-2", func() { _, _ = w.splitPane(p, axisHorizontal, nil, "") },
					locales.MenuSplitRight()+" (⌘D)")
			}
			if s.fit >= 3 {
				iconButtonOnCard(tk, "rows-2", func() { _, _ = w.splitPane(p, axisVertical, nil, "") },
					locales.MenuSplitDown()+" (⌘⇧D)")
			}
			// A pane with nowhere to go has nothing to zoom to.
			if s.fit >= 4 && s.canZoom {
				name, hint := "expand", locales.PaneZoom()+" ("+zoomShortcut+")"
				if s.zoomed {
					name, hint = "collapse", locales.PaneUnzoom()+" ("+zoomShortcut+")"
				}
				iconButtonOnCard(tk, name, func() { w.toggleZoom(p) }, hint)
			}
			// Close sits at the far edge, where the window's own controls
			// are and where the hand goes to shut a thing.
			iconButtonOnCard(tk, "x", func() { w.requestCloseByUser(p) },
				locales.MenuClosePane()+" (⌘W)")
			// The row's width follows the buttons it holds, so the next
			// build sets the path and the pill beside it.
			if actionsW := actions.Bounds().W; actionsW > 0 && actionsW != p.headerActionsW {
				p.headerActionsW = actionsW
				w.frames(16 * time.Millisecond)
			}
		})
	})
}

// focusDim is how far the other panes recede once a tab is split, so one pane
// holds the eye. The pointer restores the pane it is over, so looking at
// another pane does not mean focusing it. The sidebar keeps its own strength:
// it is navigation, not a peer of the panes.
const focusDim float32 = 0.55

// dimming reports whether the selected tab holds focus in one of several
// panes, which is when the other panes step back.
func (w *workspace) dimming() bool {
	tb := w.selected()
	if tb == nil {
		return false
	}
	panes := tb.Root.panes()
	if len(panes) < 2 {
		return false
	}
	for _, p := range panes {
		if p.ID == w.FocusedPane {
			return true
		}
	}
	return false
}

// focusAmount is a part of a pane's opacity: full when the pane holds focus
// or the pointer is over it, dimmed otherwise in a split.
func (w *workspace) focusAmount(full bool) float32 {
	if full || !w.dimming() {
		return 1
	}
	return focusDim
}

func abbreviate(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(path, home) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	parts := strings.Split(path, string(filepath.Separator))
	if len(parts) > 4 {
		return "…/" + strings.Join(parts[len(parts)-3:], "/")
	}
	return path
}

// checkoutName is what the header calls a checkout: the short name gexi gave
// its worktree, or the last segment of any other path.
func checkoutName(dir string) string {
	if name, ok := worktreePaneName(dir); ok {
		return name
	}
	return filepath.Base(dir)
}

// chromeLine is the height of the window controls' row: titles and buttons
// sit on that line, even though the header band is taller.
func chromeLine(bar ui.TitleBar) float32 {
	return 32
}

// paneHeaderHeight is the band a pane's title takes. A compact pane starts at
// the window's top edge, where a comfortable card is set down by the canvas
// and its own inset, so the band carries that room itself.
func (w *workspace) paneHeaderHeight() float32 {
	if w.settings.PaneStyle == paneComfortable {
		return headerHeight
	}
	return headerHeight + compactHeaderTop
}

// chromeView is the window's view under the chrome's own theme: the window's
// theme with the scroll bar the chrome wears, so every list in the app takes
// it, including the panels the toolkit draws itself.
//
// A scroll bar set on a container only reaches that container. The toolkit's
// default is a 12 DIP track around a 6 DIP thumb, which leaves a 3 DIP gutter
// on either side: on a narrow sidebar or a menu that reads as a thick bar.
func (w *workspace) chromeView() {
	c := ui.Current()
	w.newSideWidth()
	// The chrome's look is read once as the window opens. A change of the
	// theme, of its terminal palette, of the glass or of the language makes
	// the whole page again, which is what the old per-frame view did for
	// every one of them.
	ui.DynamicOn(func() string {
		w.revision().Get()
		t := c.Theme()
		return fmt.Sprintf("%v\x00%s\x00%s\x00%v\x00%s\x00%s",
			t.Dark, w.settings.ThemeLight, w.settings.ThemeDark,
			sidebarMaterial, w.settings.PaneStyle, c.Locale())
	}, func(string) {
		t := *ui.Untrack(c.Theme)
		t.ScrollbarStyle = sidebarScrollbar
		// The wrapper paints nothing: the window's material shows where
		// nothing is drawn, and a background here would stand between the
		// glass and the view, as the root's own would. A tip or a toast
		// writes on the inverse of the theme, whose text is the theme's
		// background: it keeps the colour the window paints, or the tip is
		// a box with no words in it.
		t.Inverse, t.InverseText = t.Text, t.Background
		t.Background = style.Transparent
		// Menus and dialogs highlight in the accent the desktop reports,
		// not the terminal palette's cursor colour.
		if accent := ui.Untrack(func() style.Color { return c.Preferences().Accent }); accent.A != 0 {
			t.Accent = accent
		}
		ui.Themed(&t).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			w.view()
		})
	})
}
