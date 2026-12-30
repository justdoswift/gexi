package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The workspace is two levels: a project is a folder on disk, and the sessions
// opened in it are the shells and agents working in that folder. Each session
// holds its own split tree of panes.

// project is a folder the user works in. Label, when set, names it in the
// sidebar instead of the folder's own name.
type project struct {
	ID       string
	Dir      string
	Label    string
	Sessions []*session
	// remote is set on the project a paired Mac takes: its sessions and
	// panes live on that host, and the window draws them as local work.
	remote *remoteProjectLink
}

// session is one split tree of panes inside a project.
type session struct {
	ID   string
	Root *splitNode
	// Label, when set, is the name the user gave the session in the sidebar.
	// It outranks the branch, agent, and terminal title the session would
	// otherwise be called, so an agent renaming its branch or title cannot
	// overwrite a name typed by hand.
	Label string
	// zoomedPane fills the session on its own while set, so the other panes
	// keep their places without being drawn. It belongs to the session, not
	// the workspace: switching to another session in the sidebar and back
	// shows the pane this one was left zoomed to. Only unzooming the pane
	// clears it: everything else that wants another pane in front hands it
	// the stage with showPane, so a session stays zoomed until the user says
	// otherwise.
	zoomedPane string
	// unread marks a completion the user has not looked at yet: an agent
	// finished while another session was selected. Selecting the session
	// clears it.
	unread bool
	// lastActive is when the session was last selected or showed output;
	// hidden sessions idle past idleSessionSleepAfter go dormant to free
	// memory and resume when opened again.
	lastActive time.Time
	// idleOutput is the terminal output total last seen by the idle sleeper.
	idleOutput int64
	// remote is set on a session that lives on another Mac; title is the
	// name its host gives it.
	remote *remoteSessionLink
}

func (s *session) title() string {
	// A session on another Mac is called what its host calls it, with the
	// host's activity mark dropped: the row already wears the agent's logo.
	if s.remote != nil && s.remote.title != "" {
		return cleanTitle(s.remote.title)
	}
	if s.Root == nil {
		return locales.Terminal()
	}
	ps := s.Root.panes()
	if len(ps) == 0 {
		return locales.Terminal()
	}
	p := ps[0]
	if p.sweet != nil {
		return sweetPaneTitle(p)
	}
	if p.term == nil {
		return locales.Terminal()
	}
	if title := cleanTitle(p.term.Title()); title != "" {
		return title
	}
	shell := ""
	if len(p.command) > 0 {
		shell = filepath.Base(p.command[0])
	}
	if shell != "" {
		return shell + " " + abbreviate(p.dir())
	}
	return abbreviate(p.dir())
}

// agent returns the detection of the session's first pane, which is the pane
// the session is named after.
func (s *session) agent() *agentDetection {
	if s.Root == nil {
		return nil
	}
	if ps := s.Root.panes(); len(ps) > 0 {
		return ps[0].agent
	}
	return nil
}

// name is what the sidebar calls a project: its label, or the folder's own
// name.
func (p *project) name() string {
	if p.Label != "" {
		return p.Label
	}
	if base := filepath.Base(p.Dir); base != "" && base != "." && base != "/" {
		return base
	}
	return p.Dir
}

// workspace mirrors gexi's model: projects, the session each holds, focus,
// and the control server that drives it all from outside the process.
type workspace struct {
	InstanceID string
	// installingRelease is set while the way back to a release downloads and
	// stages it. The download runs off the UI thread and clears it itself,
	// so it is atomic; releaseProgress is the step it is on, which only the
	// UI thread writes.
	installingRelease atomic.Bool
	releaseProgress   string
	// releaseError is why the last install failed, shown in the row it came
	// from: the toast it also raises lives in the main window, which may be
	// behind the Settings window the action was pressed in.
	releaseError string
	// ctx is the window's context, kept from the view so a change can be
	// posted to it from anywhere.
	ctx *ui.Context

	Projects        []*project
	SelectedSession string
	FocusedPane     string
	focusReq        string
	// zoomSettling asks the next frame to grow the layout in after a zoom
	// changes, and zoomGen keys that motion so each zoom starts afresh. The
	// zoom itself lives on the session, so each one keeps the pane it was
	// left zoomed to.
	zoomSettling bool
	zoomGen      int
	// appear is the look the window was last drawn in, and the dissolve of
	// an appearance change running from it.
	appear appearanceFade
	// agentThemeFile is set only by the real app, so child processes can
	// follow theme changes without tests touching the user's support dir.
	agentThemeFile string
	// sweetSettingsFile is set only by the real app, so the Agent page edits
	// Sweet's own settings.json without tests touching the user's folder.
	sweetSettingsFile string
	// stageRailShown tells that the off-stage panes' rail has drawn once since
	// the zoom began, so its cards slide in only on entry.
	stageRailShown bool
	// stageShownID is the session whose stage last played its entry. The
	// canvas is remade on every layout change, so an unconditional Enter
	// would blink the stage each time the split tree moved.
	stageShownID string
	// stageW is the stage's last layout width; a narrow stage leaves the
	// rail off rather than cover most of the terminal with it.
	stageW float32
	// stageHoldUntil is when the rail's previews may feed their terminals
	// again after the stage moves: while a pane grows out of its card or
	// shrinks back into one, a preview that pushes a frame makes its card
	// paint the whole terminal grid on that frame, and the motion stutters.
	// The previews resume at once, with the pane's current screen.
	stageHoldUntil atomic.Int64
	// stageFit is the grid the rail's panes were last moved to, when it was
	// first seen, and whether they already have it: a pane comes forward at
	// the stage's own size, so its program neither reflows nor redraws while
	// its card moves.
	stageFit stageFitState
	// closeTarget is the pane whose close is being asked about.
	closeTarget *pane
	// quitAsked is when ⌘Q last asked to quit.
	quitAsked time.Time
	// sidebarListH is the sidebar list's last layout height. The list's
	// content is at least that tall, which keeps the idle fold at the
	// list's bottom until the list outgrows the window and scrolls.
	sidebarListH float32
	// rev is the change counter the views follow: every state change the
	// window shows bumps it (see invalidate).
	rev *ui.Signal[uint64]
	// revPending coalesces invalidations that arrive before the posted bump runs.
	revPending atomic.Bool
	// layout counts the changes that remake the split tree: a session
	// chosen, a pane opened or closed, a zoom, a pane moved. The terminal
	// views hang under it, so a title or an agent's state changing does not
	// remake them.
	layout *ui.Signal[uint64]
	// hidden tells that no part of the window shows, and hiddenStale that a
	// change came while it did not. A window that draws no frames cannot
	// settle the styles each rebuild makes (the toolkit sweeps them between
	// frames), so the rebuild waits for the window to show, and one build
	// then catches up. hiddenLayout says the split tree changed too.
	hidden      ui.Reader[bool]
	hiddenStale bool
	// hiddenNow mirrors hidden for goroutines that cannot read a signal.
	hiddenNow    atomic.Bool
	hiddenLayout bool
	// sideWidth and stageScale are the sidebar's slide and the stage's zoom
	// growth, made once as the window opens; sidebarScroll keeps the list's
	// place while its rows are made again.
	sideWidth     *ui.Animated
	stageScale    *ui.Animated
	sidebarScroll *ui.ScrollState
	// updateVersion is the version the last check for updates found, "" when
	// there is none: the footer's update button shows while it is set.
	updateVersion string
	// paneCellW and paneCellH are the cell size the last laid-out pane
	// measured, which a pane restored straight into the rail takes for its
	// own grid: no view has laid it out yet, and every pane draws the same
	// terminal font.
	paneCellW, paneCellH float32
	// sweetComposerH is the height the Sweet App composer last measured. A
	// pane reopened from the rail has no frame behind it yet, so it starts
	// the transcript's end inset from this instead of 0, which would show
	// the last rows under the input and then jump them up on the next frame.
	sweetComposerH float32
	// pendingNotificationPane is the pane a clicked banner named while the
	// panes were still restoring; restoreOrCreate goes there once they are.
	pendingNotificationPane string

	win         *mygo.Window
	settingsWin *mygo.Window
	statsWin    *mygo.Window
	// statsShown tells that the statistics window has drawn once, so the
	// frame after can settle it in instead of showing it there at once.
	statsShown bool
	// keepRunning holds off App Nap while the window is hidden and an agent
	// is still working; releaseKeepRunning gives it back.
	keepRunning func()
	settings    appSettings
	// settingsShown tells that the settings page has drawn once in its
	// window, so the frame after can settle it in instead of showing it
	// there at once.
	settingsShown bool
	// settingsTab is the page the settings window shows.
	settingsTab int
	// The Agent page's Sweet state: the installed and newest release
	// versions, whether a check or an install is running, the step the
	// install is on, and the last error or confirmation the row shows.
	sweetInstalled  string
	sweetLatest     string
	sweetChecking   bool
	sweetInstalling bool
	sweetStage      sweetStage
	sweetPercent    int
	sweetCheckErr   string
	sweetActionErr  string
	sweetNotice     string
	// Automatic installation when a pane or the Sweet App needs Sweet on a
	// machine that has none. sweetAutoMu guards the in-flight attempt, its
	// result, and whether this workspace already tried.
	sweetAutoMu    sync.Mutex
	sweetAutoDone  chan struct{}
	sweetAutoErr   error
	sweetAutoTried bool
	// The Agent page's threshold picker; the value lives in Sweet's
	// settings.json, with the same Seen pair as the other pickers.
	sweetAutoCompactChoice string
	sweetAutoCompactSeen   string
	sweetAutoCompactLoaded bool
	// The Agent page's Sweet activity: the aggregate of the session summaries
	// Sweet writes under its log directory, and whether it was read yet.
	sweetStats       sweetStats
	sweetStatsReady  bool
	sweetStatsNotice string
	sweetStatsError  string
	// themeQuery filters the Themes page; themeScroll keeps where each
	// appearance's carousel is, and themeQuerySeen notices a new query so
	// both start from the beginning.
	themeQuery     string
	themeQuerySeen string
	themeScroll    [2]*ui.ScrollState
	// terminalFontChoice and terminalSizeChoice are the settings page's
	// fields; the Seen pair notices a new value so it is saved and applied
	// once, not every frame.
	terminalFontChoice string
	terminalFontSeen   string
	terminalFontFocus  bool
	// fontPickChoice is the font menu beside the terminal font field, with
	// the same Seen pair: choosing a family fills the field.
	fontPickChoice     string
	fontPickSeen       string
	terminalSizeChoice string
	terminalSizeSeen   string
	// terminalScrollbackChoice is the terminal page's history picker, with
	// the same Seen pair.
	terminalScrollbackChoice string
	terminalScrollbackSeen   string
	// idleSleepChoice is the general page's automatic sleep picker, with the
	// same Seen pair.
	idleSleepChoice string
	idleSleepSeen   string
	quitting        bool
	saveTimer       *time.Timer
	lastNotify      map[string]time.Time

	collapsed   map[string]bool
	searchQuery string
	// searchOpen shows the search over the window: while it is up, the query
	// filters the sidebar behind it and the box lists what it finds.
	searchOpen bool
	// resOpen shows the resource usage popover from the gauge button beside
	// search; resSample is the reading drawn in it, and resRunning says its
	// sampler goroutine is live. Main thread only, the sampler posting to it.
	resOpen    *ui.Signal[bool]
	resRev     *ui.Signal[uint64]
	resSample  resourceMeter
	resRunning bool
	// searchCursor is the hit the search's Up, Down, Home and End choose,
	// and Return opens.
	searchCursor int
	// sidebarFocus is the sidebar row that had the keyboard focus, and
	// sidebarFocusReq the row that takes it in the next frame, both named
	// by the session they show: a session put away hands the focus to the
	// row beside it, rather than letting it fall to the window.
	sidebarFocus    string
	sidebarFocusReq string

	// archived holds the merged worktrees cleared away with Archive. They
	// are listed in Settings › Worktrees, where they can be restored or
	// deleted for good.
	archived []archivedWorktree
	// archivedClear is the batch deletion running from Settings ›
	// Worktrees, so the page can show how far it has got instead of
	// looking stuck while git deletes each branch.
	archivedClear *archivedClearProgress
	// clearArchivedOpen is the app's own alert asking before that batch
	// goes; clearArchivedEntries is the batch it will delete, and
	// clearArchivedKept says which row asked.
	clearArchivedKept    bool
	clearArchivedMsg     string
	clearArchivedEntries []archivedWorktree

	// idleSessions wait in the sidebar's bottom fold and archivedSessions
	// in Settings › Archive. Neither runs until it is opened.
	idleSessions     []storedSession
	archivedSessions []storedSession
	idleOpen         bool

	// archivedDeleteOpen asks before one archived session is deleted;
	// archivedDeleteID names it.
	archivedDeleteID string

	// closeProjectOpen is the alert asking before a project goes;
	// closeProjectTarget is its project, and closeProjectMsg the
	// consequence it shows.
	closeProjectTarget *project
	closeProjectMsg    string

	// worktreesScan caches the checkouts under the app's worktree folder for
	// Settings › Worktrees; worktreesScanned says the cache is current.
	worktreesScan    []worktreeScanEntry
	worktreesScanned bool
	// worktreeRestores remembers how to reopen a checkout whose pane was
	// closed, keyed by the checkout path. It keeps the agent conversation
	// the pane had instead of opening a bare shell from the Worktrees page.
	worktreeRestores map[string][]string

	// The files drawer: the right-hand column of changes and files.
	drawer drawerState
	// The reply reader: the right-hand column of one agent answer.
	reply replyState

	// Each project's Git state, for the pane headers' branch pill and the
	// drawer's list, read off the UI thread.
	gitInfo map[string]gitSummary
	gitBusy map[string]bool
	gitGen  map[string]int
	// appActive says the app is the active one. The git poll reads the tree
	// slowly while it is not, and at once when it comes back: a window
	// nobody is in has no branch pill to keep current.
	appActive atomic.Bool
	// lastActivity is the monotonic time of the last foreground activity
	// that means the user is working: app activation and terminal writes.
	// Repaints and program output do not refresh it, so a working agent or a
	// running animation cannot hold the idle heap reclaimer off forever.
	lastActivity atomic.Int64

	// prHosts caches, per folder, whether its origin is a GitHub host gexi
	// can open pull requests on: the worktree and PR controls drive gh, so a
	// repository on a private git server, or with no origin, leaves them
	// off. prHostProbing says a check is running and prHostProbed when one
	// last answered, so a "no" can be asked again after a gh login.
	prHosts       map[string]bool
	prHostProbing map[string]bool
	prHostProbed  map[string]time.Time

	// pendingToast is handed to the next frame's view, which shows it. An
	// action, when set, turns it into a toast with a button.
	pendingToast       string
	pendingToastAction string
	pendingAction      func()

	// leaveOpen is the alert asking whether a checkout with unmerged work
	// should be deleted; leaveTarget is the pane it belongs to.
	leaveTarget *pane
	leaveMsg    string

	// archiveOpen is the alert asking whether a merged worktree should go;
	// archiveTarget is the pane it belongs to. The rest describe what the
	// dialog says: the branch and the files that go with the folder.
	archiveOpen    bool
	archiveTarget  *pane
	archiveBranch  string
	archiveDirty   bool
	archiveIgnored bool

	// remoteLeaveOpen is the same alert for a checkout on another Mac: its
	// host asks nothing there, so the question is asked here instead.
	remoteLeaveTarget *pane
	remoteLeaveMsg    string

	// commitOpen is the pull request prompt: the commit message when the
	// checkout holds work that has not been committed, and the description
	// GitHub shows with the pull request. It opens holding what the pane's
	// agent wrote for both.
	commitOpen   bool
	commitTarget *pane
	commitText   string
	commitNeeds  bool
	prBody       string
	commitHint   string
	commitErr    string

	// worktreeCreateOpen is the W prompt: a branch name and whether the
	// project's uncommitted changes move with the pane. The preflight reads
	// the changes and how many panes share the project before it opens.
	worktreeCreateOpen   bool
	worktreeCreateTarget *pane
	worktreeCreateName   string
	worktreeCreateCarry  bool
	worktreeCreateFiles  int
	worktreeCreateHint   string

	// renameOpen is the branch rename prompt for a checkout gexi made.
	renameOpen   bool
	renameTarget *pane
	renameText   string
	renameErr    string

	// sidebarRenameOpen is the sidebar's rename prompt;
	// sidebarRenameSession or sidebarRenameProject is the row it names.
	sidebarRenameOpen    bool
	sidebarRenameSession *session
	sidebarRenameProject *project
	sidebarRenameText    string
	sidebarRenameErr     string
	sidebarRenameSelect  bool

	// paneRenameOpen is the pane header's rename prompt; paneRenameTarget
	// is the pane it names, and paneRenameBusy is a name being made from
	// its first message.
	paneRenameOpen   bool
	paneRenameTarget *pane
	paneRenameText   string
	paneRenameErr    string
	paneRenameSelect bool
	paneRenameBusy   bool

	// Remote: the LAN server this Mac runs while it is reachable, the error
	// that kept it from starting, the add-host dialog, and the Macs this one
	// reaches. Each paired host is a project in the sidebar; its sessions
	// and panes are in remoteProjects rather than Projects, so they are
	// never saved or treated as local work.
	remoteSrv      *http.Server
	remoteErr      string
	remoteConns    map[string]*remoteConn
	remoteProjects []*project
	hostOpen       bool
	hostName       string
	// remoteFallback unfolds the code and LAN address on Settings › Remote:
	// the way in for a device the tailnet cannot vouch for.
	remoteFallback bool
	// hostNeedsCode shows the code field in the add dialog: the host asked
	// for one, which means it could not vouch for this Mac by its node.
	hostNeedsCode bool
	hostAddr      string
	hostCode      string
	hostErr       string
	hostBusy      bool
	// tailnet is the app's own node, nil while remote access is off. Its
	// peers are the Macs the add dialog offers; err is why the last read
	// failed, which the page says instead of an empty list.
	tailnet     *tailnetNode
	tailnetAt   time.Time
	tailnetErr  string
	tailnetBusy bool

	// Permissions: the rows Settings › Permissions draws, whether they have
	// been checked this run, and whether a check is in flight.
	permRows    []*permRow
	permChecked bool
	permWorking bool
}

func newWorkspace() *workspace {
	w := &workspace{
		InstanceID:       newID(),
		settings:         loadSettings(),
		collapsed:        map[string]bool{},
		gitInfo:          map[string]gitSummary{},
		gitBusy:          map[string]bool{},
		gitGen:           map[string]int{},
		prHosts:          map[string]bool{},
		prHostProbing:    map[string]bool{},
		prHostProbed:     map[string]time.Time{},
		remoteConns:      map[string]*remoteConn{},
		worktreeRestores: map[string][]string{},
		resOpen:          ui.NewSignal(false),
	}
	w.appActive.Store(true)
	w.noteActivity()
	return w
}

func (w *workspace) selected() *session {
	if s := w.sessionByID(w.SelectedSession); s != nil {
		return s
	}
	for _, pr := range w.allProjects() {
		if len(pr.Sessions) > 0 {
			return pr.Sessions[0]
		}
	}
	return nil
}

func (w *workspace) sessionByID(id string) *session {
	for _, pr := range w.allProjects() {
		for _, s := range pr.Sessions {
			if s.ID == id {
				return s
			}
		}
	}
	return nil
}

func (w *workspace) projectByID(id string) *project {
	for _, pr := range w.Projects {
		if pr.ID == id {
			return pr
		}
	}
	return nil
}

func (w *workspace) projectOf(s *session) *project {
	if s != nil && s.remote != nil {
		return s.remote.conn.project
	}
	for _, pr := range w.Projects {
		for _, have := range pr.Sessions {
			if have == s {
				return pr
			}
		}
	}
	return nil
}

func (w *workspace) sessionOf(p *pane) *session {
	if p != nil && p.remote != nil {
		for _, s := range p.remote.conn.project.Sessions {
			for _, have := range s.Root.panes() {
				if have == p {
					return s
				}
			}
		}
		return nil
	}
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s.Root != nil && s.Root.paneByID(p.ID) != nil {
				return s
			}
		}
	}
	return nil
}

// allProjects is the projects the sidebar draws: the local ones, and the
// paired Macs under them.
func (w *workspace) allProjects() []*project {
	if len(w.remoteProjects) == 0 {
		return w.Projects
	}
	return append(append([]*project{}, w.Projects...), w.remoteProjects...)
}

func (w *workspace) visiblePanes() []*pane {
	if s := w.selected(); s != nil && s.Root != nil {
		return s.Root.panes()
	}
	return nil
}

func (w *workspace) allPanes() []*pane {
	var out []*pane
	for _, pr := range w.Projects {
		for _, s := range pr.Sessions {
			if s.Root != nil {
				out = append(out, s.Root.panes()...)
			}
		}
	}
	return out
}

// openProject picks dir up as a project, reusing the one already there, and
// starts a session in it. Main thread.
func (w *workspace) openProject(dir string) (*project, *session, error) {
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = home
	}
	dir = filepath.Clean(dir)
	pr := w.projectFor(dir)
	s, err := w.newSession(pr, nil, dir)
	if err != nil {
		return pr, nil, err
	}
	return pr, s, nil
}

// pickProject asks for a folder and opens it as a project. The native panel
// blocks, so it runs off the UI thread and comes back to it.
func (w *workspace) pickProject() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            w.win,
			Title:             locales.NewProjectTitle(),
			Message:           locales.NewProjectMessage(),
			ButtonLabel:       locales.Open(),
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		w.onMain(func() { _, _, _ = w.openProject(paths[0]) })
	}()
}

// projectFor returns the project for dir, adding one when there is none.
// Main thread.
func (w *workspace) projectFor(dir string) *project {
	for _, pr := range w.Projects {
		if pr.Dir == dir {
			return pr
		}
	}
	pr := &project{ID: newID(), Dir: dir}
	w.Projects = append(w.Projects, pr)
	delete(w.collapsed, pr.ID)
	return pr
}

// newSession runs command (or a login shell) in the project and selects it.
// A project on another Mac has no session to make here: it asks the host for
// one, and the next poll brings it. Main thread.
func (w *workspace) newSession(pr *project, command []string, dir string) (*session, error) {
	if pr == nil {
		return nil, fmt.Errorf("No project is open")
	}
	if pr.remote != nil {
		pr.remote.conn.newSession(w.remoteTargetProject(pr.remote.conn))
		return nil, nil
	}
	if dir == "" {
		dir = pr.Dir
	}
	// Opening a project in gexi (the app or the CLI) on a GitHub repository
	// starts its own branch and folder automatically, the way Conductor's
	// workspaces do. Restored sessions and splits keep what they already have.
	// The git work runs in the background: the pane is on screen at once,
	// holds its program, and starts it in the new checkout once it is ready.
	pending := autoShipApplies(pr, dir)
	var p *pane
	var err error
	if pending {
		p, err = newDormantPane(w, "", command, dir)
	} else {
		p, err = newPane(w, "", command, dir, "")
	}
	if err != nil {
		return nil, err
	}
	if pending {
		p.worktreePending.Store(true)
	}
	s := &session{ID: newID(), Root: leaf(p), lastActive: time.Now()}
	pr.Sessions = append(pr.Sessions, s)
	w.SelectedSession = s.ID
	w.trimWorkspaceCaches()
	w.trimHiddenScrollback()
	w.pruneColdHistory()
	releaseGoHeap()
	w.syncStageMirrors()
	delete(w.collapsed, pr.ID)
	w.FocusedPane = p.ID
	w.focusReq = p.ID
	w.invalidateLayout()
	w.scheduleSave()
	w.refreshGit()
	if pending {
		w.startAutoShipWorktree(p, dir)
	}
	return s, nil
}

// splitDir is where a split beside p starts. A worktree gexi made belongs to
// p alone: another pane there would share its branch and index, so the new
// pane starts in the project folder. A checkout the pane's shell moved into
// itself is followed, since that is the folder the user is working in.
func (w *workspace) splitDir(p *pane) string {
	projectDir := ""
	if pr := w.projectOf(w.sessionOf(p)); pr != nil {
		projectDir = pr.Dir
	}
	return splitDirFor(p, projectDir, p.dir())
}

// splitDirFor decides between the folder the pane is in now and the project
// folder. It is apart from the workspace so the rule can be read and tested
// on its own.
func splitDirFor(p *pane, projectDir, current string) string {
	wt := p.Worktree
	if wt == nil || wt.Detected || projectDir == "" || !dirWithin(current, wt.Path) {
		return current
	}
	return projectDir
}

// splitPane puts a new pane beside p. Main thread.
func (w *workspace) splitPane(p *pane, ax axis, command []string, dir string) (*pane, error) {
	// A pane on another Mac splits there; the poll brings its new layout.
	if p != nil && p.remote != nil {
		p.remote.conn.splitPane(p.remote.id, ax)
		return nil, nil
	}
	auto := dir == ""
	if auto {
		dir = w.splitDir(p)
	}
	np, err := newPane(w, "", command, dir, "")
	if err != nil {
		return nil, err
	}
	host := w.sessionOf(p)
	if host == nil {
		return nil, fmt.Errorf("No such pane: %s", p.ID)
	}
	host.Root = host.Root.splitting(p.ID, ax, np)
	// A split made while zoomed opens its new pane on the stage, so the split
	// shows without the session coming back to its whole layout.
	w.showPane(np)
	w.syncStageMirrors()
	w.FocusedPane = np.ID
	w.focusReq = np.ID
	// A gexi worktree belongs to one pane. A split beside it starts in the
	// project folder so two panes never share its branch and index; say so,
	// or the new shell looks like it landed in the wrong place.
	if auto && p.Worktree != nil && !p.Worktree.Detected && dir != p.dir() {
		w.flash(locales.WorktreeSplitProject())
	}
	w.invalidateLayout()
	w.scheduleSave()
	return np, nil
}

// closeSession closes every pane under the session. Closing a session is
// always confirmed, whether or not an agent is still in it: every pane it
// holds goes with it.
func (w *workspace) closeSession(s *session) {
	if s == nil || s.Root == nil {
		return
	}
	// A session on another Mac ends there, as its host's own button would.
	if s.remote != nil {
		s.remote.conn.closeSession(s.remote.id)
		return
	}
	body := locales.PaneCloseSessionBodyPlain()
	if panesHaveAgent(s.Root.panes()) {
		body = locales.PaneCloseSessionBody()
	}
	w.confirmClose(locales.PaneCloseSessionTitle(), body, func() { w.closeSessionNow(s) })
}

// panesHaveAgent reports whether any of the panes has an agent running or
// was opened with one, which is what makes closing worth a question.
func panesHaveAgent(panes []*pane) bool {
	for _, p := range panes {
		if p.agent != nil || p.sawAgent || len(p.lastAgentRestore) > 0 {
			return true
		}
	}
	return false
}

// confirmClose asks before a session with agents goes. The native alert
// blocks, so it runs off the UI thread and comes back.
func (w *workspace) confirmClose(title, message string, action func()) {
	parent := w.win
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Title:              title,
			Message:            message,
			Buttons:            []string{locales.CloseSession(), locales.Cancel()},
			DefaultButton:      1,
			CancelButton:       1,
			DestructiveButtons: []int{0},
		})
		if err != nil || res.Button != 0 {
			return
		}
		w.onMain(action)
	}()
}

// closeSessionNow closes every pane under the session; the last closePane
// removes the session itself. Panes fade out first, as closing one from its
// header does. Main thread.
func (w *workspace) closeSessionNow(s *session) {
	if s == nil || s.Root == nil {
		return
	}
	panes := s.Root.panes()
	if len(panes) == 0 {
		return
	}
	now := time.Now()
	for _, p := range panes {
		if p.closing {
			continue
		}
		p.closing = true
		p.closingAt = now
	}
	w.invalidate()
	time.AfterFunc(paneMotion, func() {
		w.onMain(func() {
			w.stopSession(s)
			// closePane fixes focus, but a session that was selected and is
			// now gone still needs the selection moved.
			if w.sessionByID(s.ID) == nil && len(w.Projects) > 0 {
				if first := w.firstSession(); first != nil {
					w.setSelectedSession(first.ID)
				}
			}
			w.invalidate()
		})
	})
}

// stopSession closes every pane under the session now, with no fade. Putting
// a session away uses it so the saved record and the live panes never both
// answer to the same id, which would let a quick click restore the session
// into the one that is closing.
func (w *workspace) stopSession(s *session) {
	if s == nil || s.Root == nil {
		return
	}
	for _, p := range s.Root.panes() {
		if w.paneByID(p.ID) != nil {
			w.closePane(p)
		}
		w.keepClosedWorktree(p)
	}
}

func (w *workspace) firstSession() *session {
	for _, pr := range w.Projects {
		if len(pr.Sessions) > 0 {
			return pr.Sessions[0]
		}
	}
	return nil
}

func (w *workspace) requestClose(p *pane) {
	if p.closing {
		return
	}
	p.closing = true
	p.closingAt = time.Now()
	w.invalidate()
	time.AfterFunc(paneMotion, func() {
		w.onMain(func() {
			if w.paneByID(p.ID) != nil {
				w.closePane(p)
			}
			w.keepClosedWorktree(p)
		})
	})
}

// requestCloseByUser closes p from the window. Closing a pane is always
// confirmed, agent or not: a mistyped ⌘W or a stray click on the close button
// must not end a pane (and the work it runs) without a question first.
// Closing ends the pane's process; the session's resume command brings the
// conversation back later.
func (w *workspace) requestCloseByUser(p *pane) {
	if p == nil || p.closing {
		return
	}
	// The pane's close button on another Mac closes it there.
	if p.remote != nil {
		p.remote.conn.closePane(p.remote.id)
		return
	}
	// One question at a time: a second alert for the same pane would queue
	// behind the one showing, and then ask about a pane that is already
	// gone.
	if w.closeTarget == p {
		return
	}
	msg := locales.PaneCloseBody()
	if p.agent != nil || p.sawAgent || len(p.lastAgentRestore) > 0 {
		msg = locales.PaneCloseAgentOpened(p.title())
		if p.agent != nil {
			msg = locales.PaneCloseAgentRunning(p.title())
		}
	}
	w.askClosePane(p, msg)
}

// askClosePane asks whether to close a pane with an agent in it, in the
// system's own alert. Closing ends the pane's process; Cancel is the default
// so a mistyped shortcut leaves the session alone.
func (w *workspace) askClosePane(p *pane, msg string) {
	parent := w.win
	go func() {
		res, err := askNative(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Title:              locales.PaneCloseTitle(),
			Message:            msg,
			Buttons:            []string{locales.Cancel(), locales.MenuClosePane()},
			DefaultButton:      0,
			CancelButton:       0,
			DestructiveButtons: []int{1},
		})
		if err != nil || res.Button != 1 {
			return
		}
		w.onMain(func() {
			if w.paneByID(p.ID) == p {
				w.requestClose(p)
			}
		})
	}()
}

// askConfirm puts a question to the system's alert and runs the answer.
//
// Every confirmation in the app goes through here: the system draws the
// destructive button in system red and the default in the accent colour, and
// spaces and rounds them as every other alert on the machine. A panel drawn
// in the window beside a real one is the thing that reads as someone else's
// app.
//
// The alert blocks, so it runs off the UI thread and comes back on it.
// destructive is the index of the button whose action cannot be undone, or
// -1 for a question that costs nothing.
func (w *workspace) askConfirm(o nativeAsk, then func(button int)) {
	parent := w.win
	go func() {
		opts := mygo.MessageOptions{
			Parent:        parent,
			Type:          o.kind,
			Title:         o.title,
			Message:       o.message,
			Buttons:       o.buttons,
			DefaultButton: o.def,
			CancelButton:  o.cancel,
		}
		if o.destructive >= 0 {
			opts.DestructiveButtons = []int{o.destructive}
		}
		res, err := askNative(opts)
		if err != nil || res.Button < 0 {
			return
		}
		w.onMain(func() { then(res.Button) })
	}()
}

// nativeAsk is one question for askConfirm.
type nativeAsk struct {
	kind        mygo.MessageType
	title       string
	message     string
	buttons     []string
	def         int
	cancel      int
	destructive int
}

// askNative runs a native message box and reports the button chosen.
//
// It is a variable so a test can answer without an app: the real one needs a
// running window and blocks until someone clicks, which a headless test has
// neither the app nor the patience for.
var askNative = func(o mygo.MessageOptions) (mygo.MessageResult, error) {
	return mygo.Dialog.Message(o)
}

// projectForPane finds the project a pane belongs to: the repository its
// worktree came from, or the folder it was opened in. Main thread.
func (w *workspace) projectForPane(p *pane) *project {
	if p.Worktree != nil && p.Worktree.Root != "" {
		return w.projectFor(filepath.Clean(p.Worktree.Root))
	}
	return w.projectFor(filepath.Clean(p.initialDir))
}

func (w *workspace) hasProject(pr *project) bool {
	for _, have := range w.Projects {
		if have == pr {
			return true
		}
	}
	return false
}

// livePanes is every pane with a running program: dormant panes keep their
// place in the layout and their saved command, but hold no terminal and no
// process, so they are not live.
func (w *workspace) livePanes() []*pane {
	var out []*pane
	for _, p := range w.allPanes() {
		if p == nil || p.dormant {
			continue
		}
		out = append(out, p)
	}
	return out
}

// removePaneFromLayout drops p's leaf, and its session when that was the
// last pane. Main thread.
func (w *workspace) removePaneFromLayout(p *pane) {
	for _, pr := range w.Projects {
		for si, s := range pr.Sessions {
			if s.Root == nil || s.Root.paneByID(p.ID) == nil {
				continue
			}
			s.Root = s.Root.removing(p.ID)
			if s.Root == nil {
				pr.Sessions = append(pr.Sessions[:si], pr.Sessions[si+1:]...)
				if s.unread {
					s.unread = false
					w.syncDockBadge()
				}
			}
			return
		}
	}
}

// fixFocusAfterRemoval moves the focus and selection off p, now that its leaf
// is gone. Main thread.
func (w *workspace) fixFocusAfterRemoval(p *pane) {
	if w.FocusedPane == p.ID {
		w.FocusedPane = ""
		if s := w.selected(); s != nil {
			if ps := s.Root.panes(); len(ps) > 0 {
				w.FocusedPane = ps[0].ID
				w.focusReq = ps[0].ID
			}
		}
	}
	if w.sessionByID(w.SelectedSession) == nil {
		if first := w.firstSession(); first != nil {
			w.setSelectedSession(first.ID)
		} else {
			w.SelectedSession = ""
		}
	}
}

// closePane hangs up the pane's program and collapses its slot. Main thread.
func (w *workspace) closePane(p *pane) {
	p.close()
	s := w.sessionOf(p)
	w.removePaneFromLayout(p)
	w.stayZoomed(s, p)
	w.fixFocusAfterRemoval(p)
	w.invalidateLayout()
	w.scheduleSave()
}

// stayZoomed hands the stage to the next pane after the pane on it left the
// layout, so closing a pane inside a zoom narrows the session instead of
// dropping it back to the whole grid. s is the session the pane was in, read
// before the removal.
func (w *workspace) stayZoomed(s *session, gone *pane) {
	if s == nil || s.zoomedPane != gone.ID {
		return
	}
	// The pane that was first in the rail takes the stage.
	if s.Root != nil {
		if ps := s.Root.panes(); len(ps) > 0 && w.showPane(ps[0]) {
			return
		}
	}
	// Nothing is left to fill the stage, so the zoom goes with the panes.
	s.zoomedPane = ""
	w.syncStageMirrors()
}

// projectPanes is every pane under the project, across its sessions.
func projectPanes(pr *project) []*pane {
	panes := []*pane{}
	for _, s := range pr.Sessions {
		if s.Root != nil {
			panes = append(panes, s.Root.panes()...)
		}
	}
	return panes
}

// closeProject asks before closing every pane under the project: a project
// close takes its sessions with it, and an agent in one of them ends too.
func (w *workspace) closeProject(pr *project) {
	if pr == nil {
		return
	}
	// A host is not closed, it is forgotten: the pairing goes with it.
	if pr.remote != nil {
		w.removeRemoteHost(pr.remote.host.Address)
		return
	}
	w.closeProjectTarget = pr
	w.closeProjectMsg = locales.PaneCloseProjectBodyIdle()
	if panesHaveAgent(projectPanes(pr)) {
		w.closeProjectMsg = locales.PaneCloseProjectBody()
	}
	w.askConfirm(nativeAsk{
		kind:        mygo.MessageWarning,
		title:       locales.PaneCloseProjectTitle(),
		message:     w.closeProjectMsg,
		buttons:     []string{locales.Cancel(), locales.CloseProject()},
		def:         0,
		cancel:      0,
		destructive: 1,
	}, func(button int) {
		if button == 1 && w.hasProject(pr) {
			w.closeProjectNow(pr)
		}
		w.closeProjectTarget = nil
	})
	w.invalidate()
}

func (w *workspace) closeProjectNow(pr *project) {
	if pr == nil {
		return
	}
	panes := projectPanes(pr)
	if len(panes) == 0 {
		w.removeProject(pr)
		return
	}
	now := time.Now()
	for _, p := range panes {
		if p.closing {
			continue
		}
		p.closing = true
		p.closingAt = now
	}
	w.invalidate()
	time.AfterFunc(paneMotion, func() {
		w.onMain(func() {
			for _, p := range panes {
				if w.paneByID(p.ID) != nil {
					w.closePane(p)
				}
				w.keepClosedWorktree(p)
			}
			w.removeProject(pr)
			w.invalidate()
		})
	})
}

func (w *workspace) removeProject(pr *project) {
	for i, have := range w.Projects {
		if have == pr {
			w.Projects = append(w.Projects[:i], w.Projects[i+1:]...)
			break
		}
	}
	if w.sessionByID(w.SelectedSession) == nil {
		if first := w.firstSession(); first != nil {
			w.setSelectedSession(first.ID)
		} else {
			w.SelectedSession = ""
		}
	}
	w.scheduleSave()
}

// setSelectedSession makes id the selected session and marks it read: a
// session the window is showing is not unread.
func (w *workspace) setSelectedSession(id string) {
	now := time.Now()
	if prev := w.sessionByID(w.SelectedSession); prev != nil && prev.ID != id {
		prev.lastActive = now
		prev.idleOutput = w.sessionOutputTotal(prev)
	}
	w.SelectedSession = id
	if s := w.sessionByID(id); s != nil {
		if s.unread {
			s.unread = false
			w.syncDockBadge()
		}
		s.lastActive = now
	}
	// Selecting another session is also when the app stops being what the
	// user is looking at for the session left behind: bring back any cold
	// history of the session now shown, archive and release the hidden
	// ones, trim workspace caches, and return the unused Go heap.
	w.restoreVisibleColdHistory()
	w.trimWorkspaceCaches()
	w.trimHiddenScrollback()
	w.pruneColdHistory()
	releaseGoHeap()
}

// trimHiddenScrollback releases the scrollback held by panes in sessions
// other than the selected one. A hidden pane keeps its screen and its program
// keeps running; only the history above the screen, up to the per-pane cap,
// is dropped. Switching back shows the screen and whatever is written from
// then on.
func (w *workspace) trimHiddenScrollback() {
	visible := make(map[string]bool)
	for _, p := range w.visiblePanes() {
		visible[p.ID] = true
	}
	for _, p := range w.allPanes() {
		if visible[p.ID] || p.remote != nil || p.term == nil {
			continue
		}
		p.archiveColdHistory()
		p.term.ClearScrollback()
	}
}

// restoreVisibleColdHistory puts back the cold history of panes whose
// session is now selected, when their program wrote nothing while hidden.
func (w *workspace) restoreVisibleColdHistory() {
	for _, p := range w.visiblePanes() {
		p.restoreColdHistory()
	}
}

// markFinished records that p's session finished a task while the user was
// looking at another session, or while the app was in the background, so its
// sidebar row shows the unread dot until the session is selected and the
// Dock icon counts it.
func (w *workspace) markFinished(p *pane) {
	s := w.sessionOf(p)
	if s == nil {
		return
	}
	if w.selected() == s && w.appActive.Load() {
		return
	}
	if s.unread {
		return
	}
	s.unread = true
	w.syncDockBadge()
}

func (w *workspace) selectSession(id string) {
	s := w.sessionByID(id)
	if s == nil {
		return
	}
	w.setSelectedSession(s.ID)
	// The session keeps the pane it was zoomed to: switching away in the
	// sidebar and back shows the same stage, its rail included. Its rail's
	// panes look at the new stage's grid afresh.
	w.stageFit = stageFitState{}
	w.stageRailShown = false
	w.syncStageMirrors()
	w.syncRemoteMirrors()
	if s.Root != nil {
		for _, p := range s.Root.panes() {
			if p.Worktree != nil {
				w.refreshWorktree(p)
			}
		}
	}
	if pr := w.projectOf(s); pr != nil {
		delete(w.collapsed, pr.ID)
	}
	if p := w.zoomedIn(s); p != nil {
		w.FocusedPane = p.ID
		w.focusReq = p.ID
	} else if s.Root != nil {
		if ps := s.Root.panes(); len(ps) > 0 {
			w.FocusedPane = ps[0].ID
			w.focusReq = ps[0].ID
		}
	}
	if s.remote != nil {
		w.notifyRemoteFocus(s)
	}
	w.invalidateLayout()
	w.scheduleSave()
	w.refreshGit()
}

// notifyRemoteFocus tells the host which pane the window now has the
// keyboard in.
func (w *workspace) notifyRemoteFocus(s *session) {
	if s == nil || s.remote == nil || s.Root == nil {
		return
	}
	for _, p := range s.Root.panes() {
		if p.ID == w.FocusedPane && p.remote != nil {
			p.remote.conn.focusPane(p.remote.id)
			return
		}
	}
}

func (w *workspace) toggleProject(pr *project) {
	if w.collapsed[pr.ID] {
		delete(w.collapsed, pr.ID)
	} else {
		w.collapsed[pr.ID] = true
	}
	w.invalidate()
	w.scheduleSave()
}

// openNotification goes to the pane a banner was about. The click can arrive
// before the window exists: one that launches the app is answered while the
// panes are still coming back, so the pane it names waits for
// revealPendingNotification.
func (w *workspace) openNotification(id string) {
	paneID := notificationPaneID(id)
	if paneID == "" {
		return
	}
	if w.win == nil {
		w.pendingNotificationPane = paneID
		return
	}
	w.onMain(func() { w.openNotificationPane(paneID) })
}

// openNotificationPane brings the pane's session forward and focuses the
// pane, showing the window if it was closed.
func (w *workspace) openNotificationPane(paneID string) {
	p := w.paneByID(paneID)
	if p == nil {
		w.pendingNotificationPane = paneID
		return
	}
	w.pendingNotificationPane = ""
	w.revealPane(p)
}

// revealPendingNotification goes to the pane a click named while the panes
// were still coming back.
func (w *workspace) revealPendingNotification() {
	if id := w.pendingNotificationPane; id != "" {
		w.openNotificationPane(id)
	}
}

func (w *workspace) focusPane(p *pane) {
	prevSession := w.SelectedSession
	w.FocusedPane = p.ID
	w.focusReq = p.ID
	if p.remote != nil {
		p.remote.conn.focusPane(p.remote.id)
	}
	if s := w.sessionOf(p); s != nil {
		w.setSelectedSession(s.ID)
	}
	// A different session draws a different tree, so the canvas has to be
	// made again; focusing another pane in the same session only moves the
	// focus ring.
	if w.SelectedSession != prevSession {
		w.invalidateLayout()
	} else {
		w.invalidate()
	}
	w.scheduleSave()
	w.refreshGit()
}

// toggleZoom fills the session with p, or puts the other panes back when p
// already fills it.
func (w *workspace) toggleZoom(p *pane) {
	if p == nil {
		return
	}
	s := w.sessionOf(p)
	if s == nil {
		return
	}
	if s.zoomedPane == p.ID {
		s.zoomedPane = ""
	} else {
		s.zoomedPane = p.ID
		w.FocusedPane = p.ID
		w.focusReq = p.ID
		w.stageRailShown = false
	}
	// A zoom changes the stage's grid; the rail's panes are moved to it
	// once the stage has settled.
	w.stageFit = stageFitState{}
	w.holdStagePreviews()
	w.syncStageMirrors()
	// Only the pane on stage keeps its stream running.
	w.syncRemoteMirrors()
	if s.remote != nil {
		w.notifyRemoteFocus(s)
	}
	w.zoomSettling = true
	w.invalidateLayout()
	w.scheduleSave()
}

// isZoomed reports whether p is the pane its session fills with.
func (w *workspace) isZoomed(p *pane) bool {
	s := w.sessionOf(p)
	return s != nil && s.zoomedPane == p.ID
}

// zoomedIn returns the pane the session is zoomed to. A pane that is gone
// leaves the session unzoomed rather than blank.
func (w *workspace) zoomedIn(s *session) *pane {
	if s == nil || s.zoomedPane == "" || s.Root == nil {
		return nil
	}
	p := s.Root.paneByID(s.zoomedPane)
	if p == nil {
		s.zoomedPane = ""
	}
	return p
}

// resolveSession accepts a full session id or any unique prefix.
func (w *workspace) resolveSession(raw string) (*session, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var all []*session
	for _, pr := range w.Projects {
		all = append(all, pr.Sessions...)
	}
	var matches []*session
	for _, s := range all {
		id := strings.ToLower(s.ID)
		if id == raw {
			return s, nil
		}
		if raw != "" && strings.HasPrefix(id, raw) {
			matches = append(matches, s)
		}
	}
	switch {
	case raw == "":
		if s := w.selected(); s != nil {
			return s, nil
		}
		return nil, fmt.Errorf("No session is available")
	case len(matches) == 0:
		return nil, fmt.Errorf("No such session: %s", raw)
	case len(matches) > 1:
		return nil, fmt.Errorf("Ambiguous session id: %s", raw)
	}
	return matches[0], nil
}

// resolvePane accepts a full pane id or any unique prefix, as gexi does.
func (w *workspace) resolvePane(raw string) (*pane, error) {
	all := w.allPanes()
	if raw == "" {
		if p := w.paneByID(w.FocusedPane); p != nil {
			return p, nil
		}
		if ps := w.visiblePanes(); len(ps) > 0 {
			return ps[0], nil
		}
		if len(all) > 0 {
			return all[0], nil
		}
		return nil, fmt.Errorf("No pane is available")
	}
	raw = strings.ToLower(raw)
	var matches []*pane
	for _, p := range all {
		if strings.ToLower(p.ID) == raw {
			return p, nil
		}
		if strings.HasPrefix(strings.ToLower(p.ID), raw) {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("No such pane: %s", raw)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("Ambiguous pane id: %s", raw)
	}
}

func (w *workspace) paneByID(id string) *pane {
	if id == "" {
		return nil
	}
	for _, p := range w.allPanes() {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// paneExited closes a pane whose program has ended.
func (w *workspace) paneExited(p *pane) {
	if w.quitting || w.win == nil {
		return
	}
	w.onMain(func() {
		// A pane moved into a worktree is replaced by a new pane with the
		// same id; the old process exiting must not close its successor.
		if w.quitting || p.dormant || w.paneByID(p.ID) != p {
			return
		}
		// The worktree button stops the agent before it moves or leaves the
		// checkout, so the program can exit mid-flow. The slot stays until
		// the flow replaces the pane or brings it back in the project folder.
		if p.worktreeBusy == worktreeBusyCreate || p.worktreeBusy == worktreeBusyLeave ||
			p.Worktree != nil && p.Worktree.busy == worktreeBusyArchive {
			p.exited = true
			w.invalidate()
			return
		}
		// A restored pane whose resume never came up keeps its place: a
		// failed resume must not take the session with it.
		if p.restored && !p.sawAgent && len(p.lastAgentRestore) > 0 {
			p.exited = true
			w.invalidate()
			w.scheduleSave()
			return
		}
		// A pane that carried an agent keeps its place when its program ends,
		// whether it crashed, was killed, or exited on its own. Ending the
		// process is not the user closing the pane: the session stays in the
		// sidebar with its resume command, the pane says why it stopped, and
		// Restart brings the same conversation back in place. Only an explicit
		// close (with its confirmation) removes a pane or its session.
		if keepExitedPane(p) {
			p.exited = true
			p.activity = nil
			p.subagents = nil
			w.invalidate()
			w.scheduleSave()
			return
		}
		w.requestClose(p)
	})
}

// keepExitedPane reports whether a pane whose program ended must keep its
// place and its session instead of closing. A pane that ever carried an
// agent always does: its program ending is not the user closing the pane.
func keepExitedPane(p *pane) bool {
	return p != nil && panesHaveAgent([]*pane{p})
}

// restartExitedPane relaunches a pane whose program ended, resuming the
// conversation it last ran, without closing the pane or dropping its session.
// The pane keeps its slot, id, focus and name. Main thread.
func (w *workspace) restartExitedPane(p *pane) {
	if p == nil || p.remote != nil || p.sweet != nil || !p.exited || p.closing {
		return
	}
	command := p.savedCommand()
	if len(command) == 0 {
		command = p.command
	}
	if len(command) == 0 {
		command = []string{loginShell(), "-l"}
	}
	// Tear the dead terminal down the same way sleep does, then let wake
	// build a fresh one and start the saved resume command in the same slot.
	p.dormant = true
	p.launchID.Add(1)
	p.close()
	p.term = nil
	p.ptmx = nil
	p.cmd = nil
	p.conn = newPTYConn()
	p.conn.activity = &w.lastActivity
	p.exited = false
	p.exitCode = 0
	p.exitSignal = ""
	p.wakeErr = nil
	p.activity = nil
	p.subagents = nil
	p.command = append([]string(nil), command...)
	w.wakePane(p)
	w.invalidate()
	w.scheduleSave()
}

// cyclePane moves focus through the selected session's panes.
func (w *workspace) cyclePane(delta int) {
	panes := w.visiblePanes()
	if len(panes) < 2 {
		return
	}
	index := 0
	for i, p := range panes {
		if p.ID == w.FocusedPane {
			index = i
			break
		}
	}
	next := (index + delta + len(panes)) % len(panes)
	// The pane the focus lands on is the one in front, so cycling inside a
	// zoom walks the stage through the session rather than dropping back to
	// the whole layout.
	moved := w.showPane(panes[next])
	w.focusPane(panes[next])
	if moved {
		w.invalidateLayout()
	}
}

func (w *workspace) invalidate() {
	if w.hidden != nil && w.hiddenNow.Load() {
		w.hiddenStale = true
		return
	}
	if w.win != nil {
		w.win.Invalidate()
	}
	// The views follow the revision by binding to it. Bumping it here, in
	// the middle of whatever asked for the change — a terminal's output, a
	// view's own body — made the views that follow it run there and then,
	// inside that frame, and the engine's stack of views came out of step.
	// Posted, the bump runs as a handler of its own, between frames. Several
	// changes before that handler runs share one bump.
	if !w.revPending.CompareAndSwap(false, true) {
		return
	}
	bump := func() {
		w.revPending.Store(false)
		w.revision().Update(func(n uint64) uint64 { return n + 1 })
	}
	if w.ctx != nil {
		w.ctx.Post(bump)
		return
	}
	bump()
}

// noteUpdate reads the version the last check found and repaints when it
// changed, so the footer's update button comes and goes with it. Main thread.
func (w *workspace) noteUpdate() {
	v := updater.AvailableVersion()
	if v == w.updateVersion {
		return
	}
	w.updateVersion = v
	w.invalidate()
}

// holdKeepRunning keeps the app out of App Nap while its window is hidden and
// an agent is still working. macOS lowers a hidden app's priority within a
// minute and coalesces its timers, which slows a background turn. Main thread.
func (w *workspace) holdKeepRunning() {
	if w.keepRunning != nil || !w.agentPaneRunning() {
		return
	}
	w.keepRunning = mygo.Power.KeepRunning("An agent is working in a hidden window")
}

// releaseKeepRunning lets App Nap return. Main thread.
func (w *workspace) releaseKeepRunning() {
	if w.keepRunning == nil {
		return
	}
	w.keepRunning()
	w.keepRunning = nil
}

// agentPaneRunning reports whether a pane holds an agent that has not exited,
// whether the pane was opened with the agent's command or the agent was
// started inside its shell. Main thread.
func (w *workspace) agentPaneRunning() bool {
	for _, p := range w.livePanes() {
		if p.dormant || p.exited {
			continue
		}
		if p.agent != nil || paneRunsAgent(p.command) {
			return true
		}
	}
	return false
}

// quitConfirmWindow is how soon ⌘Q must be pressed again to quit. A second
// press inside it confirms; a later one asks again.
const quitConfirmWindow = 2 * time.Second

// requestQuit runs the ⌘Q menu item. The first press only asks, so a stray
// shortcut while an agent is working does not end every session at once; a
// second press within quitConfirmWindow quits. Main thread.
func (w *workspace) requestQuit() {
	if w.quitting {
		return
	}
	if w.confirmQuit(time.Now()) {
		w.quitting = true
		mygo.App.Quit()
		return
	}
	// The window hides rather than closes, so ⌘Q often arrives with nothing
	// on screen to show the answer: bring it back to carry the hint.
	if w.win != nil && !w.win.IsVisible() {
		w.win.Show()
		w.win.Focus()
	}
	w.flash(locales.QuitConfirm())
}

// confirmQuit reports whether a quit asked at now is the second press that
// confirms one. The first press only records the time. Main thread.
func (w *workspace) confirmQuit(now time.Time) bool {
	if !w.quitAsked.IsZero() && now.Sub(w.quitAsked) <= quitConfirmWindow {
		w.quitAsked = time.Time{}
		return true
	}
	w.quitAsked = now
	return false
}

// flash queues a toast for the next frame. Main thread.
func (w *workspace) flash(message string) {
	if message == "" {
		return
	}
	w.pendingToast = message
	w.pendingToastAction, w.pendingAction = "", nil
	w.invalidate()
}

// flashAction queues a toast with a button, as the one that offers to install
// a missing tool. Main thread.
func (w *workspace) flashAction(message, label string, action func()) {
	if message == "" {
		return
	}
	w.pendingToast, w.pendingToastAction, w.pendingAction = message, label, action
	w.invalidate()
}

// onMain runs fn on the UI thread and waits, so the control server can read
// and change the model without touching it off-thread. The UI thread's own
// callbacks call it too, as a page's own read does: RunOnMain runs fn on the
// spot there instead of posting it to a queue only that thread can drain,
// which would wait forever. The redraw is posted either way.
func (w *workspace) onMain(fn func()) {
	mygo.RunOnMain(fn)
	w.win.Update(func() {})
}

// onMainQuiet is onMain without the redraw, for a poll that mostly moves
// bookkeeping nobody sees. Its callback asks for a frame itself when it
// changes something on screen; asking every tick would rebuild the whole
// window a couple of times a second for nothing.
func (w *workspace) onMainQuiet(fn func()) {
	mygo.RunOnMain(fn)
}

func loginShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/zsh"
}

func shellCommand(raw string) []string {
	return []string{loginShell(), "-lc", raw}
}

// installedSupportDir is the installed app's folder, whichever build is
// asking.
func installedSupportDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "Gexi")
}

// testBuild reports whether this binary is not the installed app: a
// `mygo dev` build, or one made in a worktree gexi manages. Its folder goes
// away when the worktree is archived, so its state, socket and agent hooks
// must stay away from the installed app's.
func testBuild() bool {
	if os.Getenv("MYGO_DEV") != "" {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exe = filepath.Clean(exe)
	root := filepath.Clean(installedSupportDir()) + string(os.PathSeparator)
	if strings.HasPrefix(exe, root) {
		return true
	}
	// A build run where mygo put it — build/darwin-arm64/gexi.app, or the
	// .mygo/dev folder — is a test build too, wherever its repo lives.
	for _, part := range strings.Split(exe, string(os.PathSeparator)) {
		if part == "build" || part == ".mygo" {
			return true
		}
	}
	return false
}

// inheritedHome reports whether home came from the pane this build was
// started in: the pane's GEXI_SOCKET names that app's folder too. Such a
// GEXI_HOME belongs to the app that owns the pane, not to this build.
func inheritedHome(home string) bool {
	sock := os.Getenv("GEXI_SOCKET")
	return sock != "" && filepath.Dir(sock) == filepath.Clean(home)
}

// testBinary reports whether this process is a go test run. A test binary
// ends in .test, and its support folder must never be the app's own: a test
// that forgot GEXI_HOME once wrote its defaults over the user's settings.
func testBinary() bool {
	return strings.HasSuffix(os.Args[0], ".test")
}

func supportDir() string {
	// An explicit GEXI_HOME outside gexi is taken at its word; one inherited
	// from a pane is the other app's.
	if v := os.Getenv("GEXI_HOME"); v != "" && !inheritedHome(v) {
		return v
	}
	if testBinary() {
		return filepath.Join(os.TempDir(), fmt.Sprintf("gexi-test-%d", os.Getpid()))
	}
	if testBuild() {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", "Gexi Dev")
	}
	return installedSupportDir()
}

func socketPath() string {
	return filepath.Join(supportDir(), "control.sock")
}

// startAgentMonitor re-checks every pane's foreground group every few
// seconds. Process inspection is slow, so it runs off the UI thread; only the
// result is applied there.
func (w *workspace) startAgentMonitor() {
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			type job struct {
				p      *pane
				group  int
				launch uint64
			}
			var jobs []job
			// This pass only moves the scan's own bookkeeping: nothing it
			// touches is on screen, so it asks for no frame.
			w.onMainQuiet(func() {
				// Quitting closes the windows first, so every agent looks
				// gone while the layout is still to be saved. Forgetting the
				// resume here is what emptied the panes on an update restart.
				if w.quitting {
					return
				}
				now := time.Now()
				for _, p := range w.livePanes() {
					group := p.foregroundGroup()
					if group <= 0 {
						continue
					}
					if group == p.lastGroup && now.Sub(p.lastScan) < 5*time.Second {
						continue
					}
					p.lastGroup, p.lastScan = group, now
					jobs = append(jobs, job{p, group, p.launchID.Load()})
				}
			})
			if len(jobs) == 0 {
				continue
			}
			detections := make([]*agentDetection, len(jobs))
			for i, j := range jobs {
				detections[i] = detectAgent(j.group, j.p.initialDir)
			}
			w.onMainQuiet(func() {
				if w.quitting {
					return
				}
				changed := false
				for i, j := range jobs {
					// A scan that began before the pane slept, closed or
					// relaunched describes a launch that is gone; applying it
					// would misread the dying Pi child as the pane's agent.
					if j.p.dormant || j.p.closing || j.p.launchID.Load() != j.launch {
						continue
					}
					if j.p.applyAgent(detections[i]) {
						changed = true
					}
				}
				if changed {
					w.invalidate()
					w.scheduleSave()
				}
				// A hidden window whose last agent ended can nap again.
				if w.keepRunning != nil && !w.agentPaneRunning() {
					w.releaseKeepRunning()
				}
			})
		}
	}()
}
