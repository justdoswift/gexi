package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// A session may own a git worktree of its project: its own branch and folder,
// so several sessions can work on the same repository at once. Conductor's
// workspaces are the model. W names the branch when it makes the checkout, or
// picks a city name when the name is left empty; the pane header then offers
// PR, which opens the pull request and a menu to merge it.

type paneWorktree struct {
	Root   string `json:"root"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	PR     int    `json:"pr,omitempty"`
	URL    string `json:"url,omitempty"`
	State  string `json:"state,omitempty"`
	// Carried is the project folder whose uncommitted changes moved here
	// when the pane's agent was stopped for the move. The first prompt
	// mentions it once, then it is cleared.
	Carried string `json:"carried,omitempty"`
	// Detected marks a checkout gexi found by its pane's folder rather than
	// made itself. The header offers its pull request, but nothing here
	// leaves, archives, or deletes a checkout gexi does not own.
	Detected bool `json:"detected,omitempty"`
	// Restore is the command that reopens the pane's agent in this checkout.
	// Archive keeps it so Restore brings the conversation back, not a shell.
	Restore []string `json:"restore,omitempty"`
	// MergedHead is the branch's commit when its pull request merged. A
	// commit made afterwards is new work, and the header goes back to PR
	// instead of offering to archive that work away.
	MergedHead string `json:"mergedHead,omitempty"`

	// busy is the operation the header button waits on: "pr", "check", or
	// "merge". busySteps is what that operation goes through, in order, and
	// busyAt the one it is on, so the hint over the spinner can say where a
	// long wait is. checked throttles the gh lookups when a session is
	// selected.
	busy       string
	busySteps  []worktreeStep
	busyAt     worktreeStep
	checked    time.Time
	mergeable  string
	review     string
	checks     string
	mergeState string
	// prPolls counts the refresh timers spent on a pull request that is not
	// ready yet; prTimer is the one waiting.
	prPolls int
	prTimer *time.Timer
}

const (
	worktreeBusyCreate  = "create"
	worktreeBusyLeave   = "leave"
	worktreeBusyCheck   = "check"
	worktreeBusyPR      = "pr"
	worktreeBusyMerge   = "merge"
	worktreeBusyResolve = "resolve"
	worktreeBusyArchive = "archive"
	worktreeMerged      = "merged"
)

// worktreeStep is one stage of the pull request or merge the header button is
// waiting on. The header lists the stages in its hint, so a wait that runs
// long says which one it is in.
type worktreeStep int

const (
	stepNone worktreeStep = iota
	stepCommit
	stepWritePR
	stepPush
	stepCreatePR
	stepReadPR
	stepCheckPR
	stepFetchBase
	stepMergeBase
	stepResolveConflicts
	stepPushResolution
	stepWaitMergeable
	stepMergePR
	stepSyncBase
)

// clearWorktreeBusy ends the header's wait and forgets its stages. Main
// thread.
func clearWorktreeBusy(wt *paneWorktree) {
	wt.busy = ""
	wt.busySteps = nil
	wt.busyAt = stepNone
}

// advanceWorktreeStep says which stage a background operation reached, so the
// hint over the spinner follows it.
func (w *workspace) advanceWorktreeStep(wt *paneWorktree, step worktreeStep) {
	w.onMain(func() {
		wt.busyAt = step
		w.invalidate()
	})
}

// worktreeStepFunc is advanceWorktreeStep as the operation cores take it, or
// nil where nothing shows the stages.
func (w *workspace) worktreeStepFunc(wt *paneWorktree) func(worktreeStep) {
	return func(step worktreeStep) { w.advanceWorktreeStep(wt, step) }
}

// reopenCheckInterval is how often a merged checkout is looked at for work
// that landed after the merge; the header returns to PR as soon as there is
// any.
const reopenCheckInterval = 5 * time.Second

// worktreeNames are the placeholder branch names: Dota 2 heroes, items, and
// abilities, distinctive enough never to be mistaken for a task.
var worktreeNames = []string{
	"anti-mage", "axe", "bane", "bloodseeker", "bounty-hunter", "brewmaster",
	"bristleback", "broodmother", "centaur-warrunner", "chaos-knight", "chen",
	"clinkz", "clockwerk", "crystal-maiden", "dark-seer", "dark-willow",
	"dawnbreaker", "dazzle", "death-prophet", "disruptor", "doom",
	"dragon-knight", "drow-ranger", "earth-spirit", "earthshaker",
	"elder-titan", "ember-spirit", "enchantress", "enigma", "faceless-void",
	"grimstroke", "gyrocopter", "hoodwink", "huskar", "invoker", "io",
	"jakiro", "juggernaut", "keeper-of-the-light", "kez", "kunkka",
	"legion-commander", "leshrac", "lich", "lifestealer", "lina", "lion",
	"lone-druid", "luna", "lycan", "magnus", "marci", "mars", "medusa",
	"meepo", "mirana", "monkey-king", "morphling", "muerta", "naga-siren",
	"natures-prophet", "necrophos", "night-stalker", "nyx-assassin",
	"ogre-magi", "omniknight", "oracle", "outworld-destroyer", "pangolier",
	"phantom-assassin", "phantom-lancer", "phoenix", "primal-beast", "puck",
	"pudge", "pugna", "queen-of-pain", "razor", "riki", "ringmaster",
	"rubick", "sand-king", "shadow-demon", "shadow-fiend", "shadow-shaman",
	"silencer", "skywrath-mage", "slardar", "slark", "snapfire", "sniper",
	"spectre", "spirit-breaker", "storm-spirit", "sven", "techies",
	"templar-assassin", "terrorblade", "tidehunter", "timbersaw", "tinker",
	"tiny", "treant-protector", "troll-warlord", "tusk", "underlord",
	"undying", "ursa", "vengeful-spirit", "venomancer", "viper", "visage",
	"void-spirit", "warlock", "weaver", "windranger", "winter-wyvern",
	"witch-doctor", "wraith-king", "zeus",

	"abyssal-blade", "aeon-disk", "aghanims-scepter", "assault-cuirass",
	"blink-dagger", "black-king-bar", "bloodthorn", "butterfly",
	"crimson-guard", "diffusal-blade", "divine-rapier", "echo-sabre",
	"euls-scepter", "force-staff", "ghost-scepter", "glimmer-cape",
	"guardian-greaves", "hand-of-midas", "harpoon", "heart-of-tarrasque",
	"hurricane-pike", "khanda", "lotus-orb", "mage-slayer", "manta-style",
	"orchid-malevolence", "phylactery", "pipe-of-insight", "radiance",
	"refresher-orb", "sange-and-yasha", "shivas-guard", "skadi",
	"travel-boots", "witch-blade",

	"black-hole", "chain-frost", "chronosphere", "culling-blade",
	"dream-coil", "echo-slam", "finger-of-death", "fissure", "frozen-touch",
	"global-silence", "laguna-blade", "macropyre", "meat-hook", "omnislash",
	"ravage", "requiem-of-souls", "reverse-polarity", "sonic-wave",
	"thundergods-wrath", "time-lock", "vac-wall", "wall-of-replica",
}

func worktreesRoot() string {
	return filepath.Join(supportDir(), "worktrees")
}

// worktreePaneName reports the name of a checkout gexi made itself, as the
// pane header shows it. gexi puts its worktrees at
// <support>/worktrees/<repo>/<name>, so only a folder exactly that deep
// counts: a checkout found elsewhere, or a folder inside one, keeps its path.
func worktreePaneName(dir string) (string, bool) {
	root := filepath.Clean(worktreesRoot())
	rel, err := filepath.Rel(root, filepath.Clean(dir))
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

// worktreeCreateMu serializes creating and adding worktrees, so two panes
// clicked at once cannot pick the same branch.
var worktreeCreateMu sync.Mutex

// createWorktree branches from the latest origin base branch, as Conductor
// does, and gives the branch a placeholder name.
func createWorktree(projectDir string) (*paneWorktree, error) {
	return createWorktreeNamed(projectDir, "")
}

// createWorktreeNamed makes the checkout on name, or on a placeholder when
// name is empty. A name the user typed is sanitized and made unique; the
// branch and folder share it, so the header says one thing.
func createWorktreeNamed(projectDir, name string) (*paneWorktree, error) {
	worktreeCreateMu.Lock()
	defer worktreeCreateMu.Unlock()
	root, ok := gitTopLevel(projectDir)
	if !ok || !sameDir(root, projectDir) {
		return nil, nil
	}
	base := detectBaseBranch(root)
	if base == "" {
		return nil, nil
	}
	fetchBase(root, base)

	start := base
	if _, err := worktreeGit(root, "rev-parse", "--verify", "--quiet", "origin/"+base); err == nil {
		start = "origin/" + base
	}
	name = sanitizeWorktreeName(name)
	if name == "" {
		name = uniqueWorktreeName(root)
	} else {
		name = uniqueWorktreeNameFor(root, name)
	}
	path := filepath.Join(worktreesRoot(), worktreeRepoName(root), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// --no-track keeps the branch from pushing to the base it started from.
	if _, err := worktreeGit(root, "worktree", "add", "--no-track", "-b", name, path, start); err != nil {
		return nil, err
	}
	return &paneWorktree{
		Root:   root,
		Path:   path,
		Branch: name,
		Base:   base,
	}, nil
}

// newAgentSession makes a worktree for the project and opens a session in it
// running the agent. The git work runs off the UI thread, so a menu choice
// does not hold the window while a checkout is made; the session appears in
// the selected project when it is ready.
func (w *workspace) newAgentSession(pr *project, kind agentKind) {
	if pr == nil || pr.remote != nil || kind == "" || w.agentCreateBusy {
		return
	}
	dir := pr.Dir
	w.agentCreateBusy = true
	w.flash(locales.WorktreeCreating())
	w.invalidate()
	go func() {
		problem := ""
		root, ok := gitTopLevel(dir)
		switch {
		case !ok:
			problem = locales.WorktreeNotRepo()
		case !sameDir(root, dir):
			problem = locales.WorktreeNotRoot()
		case detectBaseBranch(root) == "":
			problem = locales.WorktreeNoBase()
		}
		var wt *paneWorktree
		var err error
		if problem == "" {
			wt, err = createWorktreeNamed(dir, "")
		}
		w.onMain(func() {
			w.agentCreateBusy = false
			if w.projectByID(pr.ID) != pr {
				// The project closed while git worked; the checkout has
				// nothing to belong to.
				if wt != nil {
					go func() { _ = removeWorktree(wt) }()
				}
				w.invalidate()
				return
			}
			switch {
			case problem != "":
				w.flash(problem)
			case err != nil:
				w.flash(locales.WorktreeError(err.Error()))
			case wt == nil:
				w.flash(locales.WorktreeNotRepo())
			default:
				s, err := w.newSession(pr, kind.launch(), wt.Path)
				if err != nil {
					go func() { _ = removeWorktree(wt) }()
					w.flash(locales.WorktreeError(err.Error()))
					break
				}
				if ps := s.Root.panes(); len(ps) > 0 {
					ps[0].Worktree = wt
					w.refreshWorktree(ps[0])
				}
				w.worktreesScanned = false
				w.invalidateSettings()
			}
			w.invalidate()
		})
	}()
}

// sanitizeWorktreeName turns what the user typed into a branch name git
// accepts: lowercase, words joined by single dashes, nothing else.
func sanitizeWorktreeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	dash := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case r == '-' || r == '_' || r == ' ' || r == '/':
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// uniqueWorktreeNameFor keeps a typed name when it is free, and adds a
// numeric suffix when the branch or folder already exists.
func uniqueWorktreeNameFor(root, base string) string {
	dir := filepath.Join(worktreesRoot(), worktreeRepoName(root))
	for i := 0; i < 60; i++ {
		name := base
		if i > 0 {
			name += "-" + strconv.Itoa(i+1)
		}
		if branchExists(root, "refs/heads/"+name) || branchExists(root, "refs/remotes/origin/"+name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			continue
		}
		return name
	}
	return base + "-" + newID()[:8]
}

// sameDir compares two paths as folders, so /tmp and /private/tmp are one.
func sameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

func gitTopLevel(dir string) (string, bool) {
	out, err := worktreeGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}
	top := strings.TrimSpace(out)
	if top == "" {
		return "", false
	}
	return filepath.Clean(top), true
}

// detectBaseBranch asks origin what its default branch is, then falls back to
// the two names almost every repository uses.
func detectBaseBranch(root string) string {
	if out, err := worktreeGit(root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); name != "" {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, err := worktreeGit(root, "rev-parse", "--verify", "--quiet", name); err == nil {
			return name
		}
	}
	return ""
}

// fetchBase brings the base branch up to date before branching. It is best
// effort: a slow or missing network must not stop the session from opening.
func fetchBase(root, base string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "fetch", "--quiet", "origin", base)
	_ = cmd.Run()
}

func randomWorktreeName() string {
	return worktreeNames[rand.IntN(len(worktreeNames))]
}

// uniqueWorktreeName avoids a local or remote branch, and a folder left by an
// older worktree.
func uniqueWorktreeName(root string) string {
	dir := filepath.Join(worktreesRoot(), worktreeRepoName(root))
	for i := 0; i < 60; i++ {
		name := randomWorktreeName()
		if i > 0 {
			name += "-" + strconv.Itoa(i+1)
		}
		if branchExists(root, "refs/heads/"+name) || branchExists(root, "refs/remotes/origin/"+name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			continue
		}
		return name
	}
	return "worktree-" + newID()[:8]
}

func branchExists(root, ref string) bool {
	_, err := worktreeGit(root, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// worktreeRepoName keeps two repositories with the same folder name apart.
func worktreeRepoName(root string) string {
	base := strings.TrimSpace(filepath.Base(root))
	base = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, base)
	if base == "" {
		base = "repo"
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(root))
	return fmt.Sprintf("%s-%08x", base, h.Sum32())
}

// worktreeGit runs git and returns stdout as text, sharing the drawer's
// deadline and error messages.
func worktreeGit(dir string, args ...string) (string, error) {
	out, err := gitOutput(dir, args...)
	return string(out), err
}

// errGhMissing says the GitHub CLI, which the PR and Merge buttons drive, is
// not installed. It has its own toast, since it is the one failure the user
// can fix from here.
var errGhMissing = errors.New("gh is not installed")

// errWorktreeGone says the checkout a pane's worktree names was deleted.
// Git would only answer with "cannot change to ..." there, so the PR and
// merge cores stop on this instead.
var errWorktreeGone = errors.New("the worktree folder is gone")

// errChangesInStash says the project's changes could not be put back after a
// failed move. The toast offers the stash command instead of a raw git error.
var errChangesInStash = errors.New("the changes are in git stash")

// ghInstallURL is where GitHub CLI is downloaded, with the command for every
// package manager that installs it.
const ghInstallURL = "https://cli.github.com/"

// worktreeFailed reports a worktree operation's error. A missing gh gets a
// toast with a button to its install page, since gh's own absence says
// nothing about what to do.
func (w *workspace) worktreeFailed(err error) {
	if errors.Is(err, errGhMissing) {
		w.flashAction(locales.WorktreeGhMissing(), locales.WorktreeGhInstall(), func() {
			openPath(ghInstallURL)
		})
		return
	}
	if errors.Is(err, errWorktreeGone) {
		w.flash(locales.WorktreeGoneFailed())
		return
	}
	w.flash(locales.WorktreeError(err.Error()))
}

// worktreeCheckoutExists reports whether the folder a pane's worktree lives
// in is still on disk. A checkout deleted under the running app leaves the
// pane pointing at nothing, and every git call there fails with a raw
// "cannot change to ..." exit status.
func worktreeCheckoutExists(wt *paneWorktree) bool {
	if wt == nil || wt.Path == "" {
		return false
	}
	info, err := os.Stat(wt.Path)
	return err == nil && info.IsDir()
}

// worktreeReady reports whether a pane's worktree can still run git. A
// binding whose checkout was deleted while gexi ran is cleared here, so the
// header stops offering actions that cannot work and the pane can start a
// new worktree.
func (w *workspace) worktreeReady(p *pane) bool {
	if p == nil || p.Worktree == nil {
		return false
	}
	if worktreeCheckoutExists(p.Worktree) {
		return true
	}
	w.dropGoneWorktree(p)
	return false
}

// dropGoneWorktree forgets a worktree whose checkout was deleted under the
// running app, and points the user at Settings › Worktrees.
func (w *workspace) dropGoneWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil {
		return
	}
	stopPRTimer(wt)
	p.Worktree = nil
	p.worktreeBusy = ""
	delete(w.worktreeRestores, filepath.Clean(wt.Path))
	w.worktreesScanned = false
	w.scheduleSave()
	w.invalidate()
	w.flashAction(locales.WorktreeGoneNotice(abbreviate(wt.Path)), locales.SettingsWorktrees(), func() {
		w.settingsTab = settingsWorktrees
		w.openSettings()
	})
}

// ghBinaryOnce is gh's path. An app opened from Finder inherits launchd's
// short PATH, which misses a gh installed beside the user's other tools,
// though the panes' login shell finds it; the usual install folders are asked
// as well.
var ghBinaryOnce = sync.OnceValue(func() string {
	if path, err := exec.LookPath("gh"); err == nil {
		return path
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		filepath.Join(home, ".local/bin"),
		filepath.Join(home, "bin"),
	} {
		path := filepath.Join(dir, "gh")
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
})

// ghBinaryOverride lets a test point gh at a script, or at nothing. It is
// nil in the app.
var ghBinaryOverride func() (string, bool)

func ghBinary() string {
	if ghBinaryOverride != nil {
		if path, ok := ghBinaryOverride(); ok {
			return path
		}
	}
	return ghBinaryOnce()
}

func ghOutput(dir string, args ...string) (string, error) {
	gh := ghBinary()
	if gh == "" {
		return "", errGhMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return stdout.String(), nil
}

// worktreeIsClean refuses to open or merge a PR over changes the commit does
// not carry, which would otherwise be silently left behind.
func worktreeIsClean(wt *paneWorktree) (bool, error) {
	out, err := worktreeGit(wt.Path, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

func commitsAhead(wt *paneWorktree) (int, error) {
	for _, base := range []string{"origin/" + wt.Base, wt.Base} {
		out, err := worktreeGit(wt.Path, "rev-list", "--count", base+"..HEAD")
		if err == nil {
			n, _ := strconv.Atoi(strings.TrimSpace(out))
			return n, nil
		}
	}
	return 0, fmt.Errorf("cannot find %s", wt.Base)
}

func currentBranch(dir string) string {
	out, err := worktreeGit(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(out)
	if branch == "HEAD" {
		return ""
	}
	return branch
}

func hasOriginRemote(dir string) bool {
	_, err := worktreeGit(dir, "remote", "get-url", "origin")
	return err == nil
}

// prHostRetry is how long a "no" answer stands before git and gh are asked
// again: signing in to gh after gexi started should not need a restart.
const prHostRetry = 5 * time.Minute

// canPR reports whether the checkout in dir gets the worktree and pull
// request controls. They drive gh, so a repository on a private git server,
// or with no origin at all, leaves them off. An unknown folder answers no and
// asks git and gh off the UI thread, so the answer lands a frame or two
// later; the positive answer stays for the rest of the run.
func (w *workspace) canPR(dir string) bool {
	if dir == "" {
		return false
	}
	yes, known := w.prHosts[dir]
	if known && (yes || time.Since(w.prHostProbed[dir]) < prHostRetry) {
		return yes
	}
	if !w.prHostProbing[dir] {
		if w.prHosts == nil {
			w.prHosts = map[string]bool{}
		}
		if w.prHostProbing == nil {
			w.prHostProbing = map[string]bool{}
		}
		if w.prHostProbed == nil {
			w.prHostProbed = map[string]time.Time{}
		}
		w.prHostProbing[dir] = true
		go func() {
			ok := repoIsGitHub(dir)
			w.onMain(func() {
				delete(w.prHostProbing, dir)
				w.prHostProbed[dir] = time.Now()
				if w.prHosts[dir] != ok {
					w.prHosts[dir] = ok
					w.invalidate()
				}
			})
		}()
	}
	return false
}

// repoIsGitHub reports whether dir's origin is a host gexi can open pull
// requests on: github.com itself, or a GitHub Enterprise host gh is signed in
// to. Any other host, and a repository with no origin, answers no.
func repoIsGitHub(dir string) bool {
	out, err := worktreeGit(dir, "remote", "get-url", "origin")
	if err != nil {
		return false
	}
	host := gitRemoteHost(out)
	if host == "" {
		return false
	}
	return host == "github.com" || ghSignedInHost(host)
}

// gitRemoteHost takes the host out of a clone URL, whichever of the forms it
// is in: https://host/owner/repo, git@host:owner/repo, and
// ssh://git@host:22/owner/repo. A local path, which some private setups
// clone from, has no host.
func gitRemoteHost(url string) string {
	url = strings.TrimSpace(url)
	if i := strings.Index(url, "://"); i >= 0 {
		rest := url[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		if end := strings.IndexAny(rest, "/:"); end >= 0 {
			rest = rest[:end]
		}
		return strings.ToLower(rest)
	}
	if at := strings.LastIndex(url, "@"); at >= 0 {
		rest := url[at+1:]
		if colon := strings.Index(rest, ":"); colon >= 0 {
			return strings.ToLower(rest[:colon])
		}
	}
	return ""
}

// ghSignedInHost asks gh's own account list whether host is signed in, which
// is local and takes no network. Enterprise hosts answer for their own name,
// so a private deployment is not mistaken for github.com.
func ghSignedInHost(host string) bool {
	gh := ghBinary()
	if gh == "" || host == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// gh exits non-zero when an account has trouble, and still prints the
	// list, so the output is read whatever the exit code says.
	out, _ := exec.CommandContext(ctx, gh, "auth", "status", "--json", "hosts").Output()
	if len(out) > 0 {
		var v struct {
			Hosts map[string][]struct{ State string }
		}
		if json.Unmarshal(out, &v) == nil {
			for h, accounts := range v.Hosts {
				if !strings.EqualFold(h, host) {
					continue
				}
				for _, a := range accounts {
					if strings.EqualFold(a.State, "success") {
						return true
					}
				}
			}
			return false
		}
	}
	// gh older than 2.40 has no --json; its plain listing names the hosts.
	text, _ := exec.CommandContext(ctx, gh, "auth", "status").CombinedOutput()
	for _, line := range strings.Split(string(text), "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "logged in to ") && strings.Contains(lower, strings.ToLower(host)) {
			return true
		}
	}
	return false
}

// prInfo is what the header needs to judge a pull request: the identity, and
// whether GitHub would merge it now.
type prInfo struct {
	Number     int
	URL        string
	State      string
	Mergeable  string
	Review     string
	MergeState string
	Checks     string // passing, pending, failing, none
}

type prCheck struct {
	Conclusion string
	Status     string
	State      string
}

func lookupPR(dir, branch string) (prInfo, error) {
	out, err := ghOutput(dir, "pr", "view", branch, "--json",
		"number,url,state,mergeable,reviewDecision,mergeStateStatus,statusCheckRollup")
	if err != nil {
		return prInfo{}, err
	}
	var v struct {
		Number            int
		URL               string
		State             string
		Mergeable         string
		ReviewDecision    string
		MergeStateStatus  string
		StatusCheckRollup []prCheck
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return prInfo{}, err
	}
	return prInfo{
		Number:     v.Number,
		URL:        v.URL,
		State:      strings.ToLower(v.State),
		Mergeable:  v.Mergeable,
		Review:     v.ReviewDecision,
		MergeState: v.MergeStateStatus,
		Checks:     summarizeChecks(v.StatusCheckRollup),
	}, nil
}

// summarizeChecks folds GitHub's check runs and status contexts into one
// state. A failure outranks a wait; no checks at all is not a blocker.
func summarizeChecks(checks []prCheck) string {
	failing, pending := false, false
	for _, c := range checks {
		state := strings.ToUpper(c.Conclusion)
		if state == "" {
			state = strings.ToUpper(c.State)
		}
		if state == "" {
			state = strings.ToUpper(c.Status)
		}
		switch state {
		case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			failing = true
		case "PENDING", "EXPECTED", "QUEUED", "IN_PROGRESS", "WAITING", "REQUESTED":
			pending = true
		case "SUCCESS", "NEUTRAL", "SKIPPED", "COMPLETED":
		default:
			if state != "" {
				pending = true
			}
		}
	}
	switch {
	case failing:
		return "failing"
	case pending:
		return "pending"
	case len(checks) > 0:
		return "passing"
	default:
		return "none"
	}
}

func applyPRStatus(wt *paneWorktree, info prInfo) {
	wt.PR = info.Number
	wt.URL = info.URL
	wt.State = info.State
	wt.mergeable = info.Mergeable
	wt.review = info.Review
	wt.checks = info.Checks
	wt.mergeState = info.MergeState
}

// needsPRConfirm reports whether opening the pull request stops at the
// dialog: there is something to read (a commit about to be made, or a
// description about to be published), and Settings › Worktrees has not
// asked for the automatic pipeline.
func needsPRConfirm(clean bool, body string, auto bool) bool {
	return (!clean || body != "") && !auto
}

// createPR pushes the worktree branch and opens its pull request. When one
// is already open, it returns that instead. message commits the pending
// changes under it; an empty one there is an error. body is the description
// GitHub shows with the pull request, and an empty one keeps the commits'
// own text. step, when not nil, is told which stage the operation reached.
func createPR(wt *paneWorktree, message, body string, step func(worktreeStep)) (prInfo, string, error) {
	if wt == nil {
		return prInfo{}, "", errWorktreeGone
	}
	branch := currentBranch(wt.Path)
	if branch == "" {
		branch = wt.Branch
	}
	if !worktreeCheckoutExists(wt) {
		return prInfo{}, branch, errWorktreeGone
	}
	if ghBinary() == "" {
		return prInfo{}, branch, errGhMissing
	}
	// Local checks come before gh: a repository without a GitHub remote can
	// leave gh waiting on the network, and a missing commit is a fact git
	// already knows.
	clean, err := worktreeIsClean(wt)
	if err != nil {
		return prInfo{}, branch, err
	}
	if !clean {
		if strings.TrimSpace(message) == "" {
			return prInfo{}, branch, errors.New("a commit message is needed")
		}
		if _, err := worktreeGit(wt.Path, "add", "-A"); err != nil {
			return prInfo{}, branch, err
		}
		if err := commitStaged(wt, message); err != nil {
			return prInfo{}, branch, err
		}
	}
	ahead, err := commitsAhead(wt)
	if err != nil {
		return prInfo{}, branch, err
	}
	if ahead == 0 {
		return prInfo{}, branch, errors.New("there are no commits to open a pull request with")
	}
	if hasOriginRemote(wt.Path) {
		// A merged pull request still answers for the branch: only one that
		// is open is reused, or the next press would return the old page
		// instead of opening the next pull request.
		if step != nil {
			step(stepReadPR)
		}
		if info, err := lookupPR(wt.Path, branch); err == nil && info.Number != 0 && info.State == "open" {
			return info, branch, nil
		}
	}
	if step != nil {
		step(stepPush)
	}
	if _, err := worktreeGit(wt.Path, "push", "-u", "origin", branch); err != nil {
		return prInfo{}, branch, err
	}
	if step != nil {
		step(stepCreatePR)
	}
	// --fill still names the pull request after the commits; the description
	// the user reviewed takes the place of the commits' own text.
	args := []string{"pr", "create", "--fill"}
	if body = strings.TrimSpace(body); body != "" {
		args = append(args, "--body", body)
	}
	args = append(args, "--base", wt.Base, "--head", branch)
	if _, err := ghOutput(wt.Path, args...); err != nil {
		return prInfo{}, branch, err
	}
	if step != nil {
		step(stepReadPR)
	}
	info, err := lookupPR(wt.Path, branch)
	return info, branch, err
}

func commitStaged(wt *paneWorktree, msg string) error {
	if _, err := worktreeGit(wt.Path, "commit", "-m", msg); err != nil {
		if clean, _ := worktreeIsClean(wt); clean {
			return nil
		}
		return err
	}
	return nil
}

// stagedSummary is the one-line diff stat shown above the commit message, so
// the user sees what the message describes before it is pushed.
func stagedSummary(dir string) string {
	out, err := worktreeGit(dir, "diff", "--cached", "--shortstat")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// clipped cuts s to n characters, saying so when it had to. A prompt that
// carries a whole diff needs a ceiling; the agent only needs the shape.
func clipped(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n… (truncated)"
}

// prDiffText is what a pull request will carry, for the agent that writes its
// description: the commits on the branch, and the work this press commits.
func prDiffText(wt *paneWorktree, pending string) string {
	committed := ""
	for _, base := range []string{"origin/" + wt.Base, wt.Base} {
		if out, err := worktreeGit(wt.Path, "diff", "--no-color", "--unified=1", base+"...HEAD"); err == nil {
			committed = out
			break
		}
	}
	if pending != "" {
		committed += "\nChanges this pull request commits:\n" + pending
	}
	return clipped(committed, 6000)
}

// commitPrompt asks for one line, the shape the agent and the manual prompt
// both use.
func commitPrompt(diff string) string {
	return "Write one git commit message for the staged diff below. " +
		"Use the imperative mood, keep it under 72 characters, write it in English, " +
		"and output only the message, with no quotes or markdown.\n\n" + diff
}

// prBodyPrompt asks for the pull request's description: the problem first,
// then how the change answers it, in the prose the dialog shows.
func prBodyPrompt(diff string) string {
	return "Write the description for a pull request from what it carries below. " +
		"Two or three sentences of plain prose: first the problem the change solves, " +
		"then how it solves it. No title, no headings, no bullet lists, no markdown, " +
		"no quotes around it, in English, and under 600 characters.\n\n" + diff
}

func cleanCommitMessage(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(strings.Trim(s, "`\"'"))
	lower := strings.ToLower(s)
	for _, prefix := range []string{"commit message:", "message:", "commit:"} {
		if strings.HasPrefix(lower, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			lower = strings.ToLower(s)
		}
	}
	if r := []rune(s); len(r) > 100 {
		s = strings.TrimSpace(string(r[:100]))
	}
	return s
}

// agentHeadless is the command that runs kind's agent once, reading the
// prompt from stdin and printing only its answer. The agents without a print
// mode gexi knows keep the manual dialog.
func agentHeadless(kind agentKind) ([]string, bool) {
	switch kind {
	case agentClaude:
		// JSON keeps the answer separate from anything Claude Code prints
		// around it, so a warning cannot become the commit message.
		return []string{"claude", "-p", "--output-format", "json"}, true
	case agentCodex:
		return []string{"codex", "exec", "-"}, true
	case agentPerch:
		// Perch takes the prompt as an argument, not on stdin, so runAgent
		// appends it. A thread of gexi's own keeps these one-shot questions
		// out of the conversation the user is having in the pane.
		return []string{"perch", "run", "--json", "--thread", "gexi-worktree"}, true
	case agentAmp:
		// Execute mode reads the prompt from stdin and prints only the last
		// assistant message. Web search and the other tools need no
		// permission for a question whose diff is already in the prompt.
		return []string{"amp", "-x"}, true
	case agentPi:
		// Print mode puts the piped prompt first and writes only the final
		// answer to stdout. --no-session keeps the one-shot out of the
		// conversation --continue would bring back.
		return []string{"pi", "-p", "--no-session"}, true
	}
	return nil, false
}

// cleanPRBody trims what an agent wrote down to the description itself: the
// code fences and quotes models add around prose, and a ceiling so one
// runaway answer cannot fill the dialog.
func cleanPRBody(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	s = strings.TrimSpace(s)
	for _, q := range []string{"\"", "'"} {
		if len(s) > 2 && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	if len(s) > 2000 {
		s = strings.TrimSpace(s[:2000])
		if i := strings.LastIndexByte(s, ' '); i > 0 {
			s = s[:i]
		}
		s += "…"
	}
	return s
}

// agentCommitMessage asks the same agent the pane already runs for one line,
// through its own binary rather than a service of gexi's: the user's login
// and model write the message, and gexi stores no provider key.
func agentCommitMessage(kind agentKind, dir, prompt string) (string, error) {
	answer, err := agentAnswer(kind, dir, prompt)
	if err != nil {
		return "", err
	}
	msg := cleanCommitMessage(answer)
	if msg == "" {
		return "", fmt.Errorf("%s returned nothing", kind.name())
	}
	return msg, nil
}

// agentPRBody asks the pane's agent for the description of the pull request
// the branch is about to open.
func agentPRBody(kind agentKind, dir, prompt string) (string, error) {
	answer, err := agentAnswer(kind, dir, prompt)
	if err != nil {
		return "", err
	}
	body := cleanPRBody(answer)
	if body == "" {
		return "", fmt.Errorf("%s returned nothing", kind.name())
	}
	return body, nil
}

// agentAnswer runs kind's one-shot agent on prompt and returns what it said,
// with the JSON envelope Claude Code and Perch wrap their answers in taken
// off.
func agentAnswer(kind agentKind, dir, prompt string) (string, error) {
	command, ok := agentHeadless(kind)
	if !ok {
		return "", fmt.Errorf("%s cannot write one automatically", kind.name())
	}
	answer, err := runAgent(kind, command, dir, prompt, 4*time.Minute)
	if err != nil {
		return "", err
	}
	switch kind {
	case agentClaude:
		var result struct {
			Result  string `json:"result"`
			IsError bool   `json:"is_error"`
		}
		if err := json.Unmarshal([]byte(answer), &result); err == nil {
			if result.IsError {
				return "", fmt.Errorf("%s: %s", kind.name(), cleanCommitMessage(result.Result))
			}
			answer = result.Result
		}
	case agentPerch:
		var result struct {
			OK            bool   `json:"ok"`
			AssistantText string `json:"assistantText"`
			Error         string `json:"error"`
		}
		if err := json.Unmarshal([]byte(answer), &result); err == nil {
			if !result.OK {
				return "", fmt.Errorf("%s: %s", kind.name(), cleanCommitMessage(result.Error))
			}
			answer = result.AssistantText
		}
	}
	return answer, nil
}

// runAgent runs one agent command with prompt on stdin, in dir, and returns
// its stdout. A headless agent has no one to answer a permission prompt, so
// the caller passes the flags its task needs.
func runAgent(kind agentKind, command []string, dir, prompt string, timeout time.Duration) (string, error) {
	path := agentBinary(command[0])
	if path == "" {
		return "", fmt.Errorf("%s is not on the PATH", kind.name())
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	args := command[1:]
	stdin := prompt
	if kind == agentPerch {
		// Perch reads the task from its arguments; `perch run -` does not
		// read stdin. The prompt goes last so the flags stay where they are.
		args = append(append([]string(nil), args...), prompt)
		stdin = ""
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = withPath(interactivePath(), cleanEnvironment(os.Environ()))
	cmd.Stdin = strings.NewReader(stdin)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s timed out", kind.name())
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		if line, _, _ := strings.Cut(message, "\n"); line != "" {
			message = line
		}
		return "", fmt.Errorf("%s: %s", kind.name(), message)
	}
	return out.String(), nil
}

// agentResolveCommand is what runs kind's agent with permission to edit the
// working tree, for a task no permission prompt can interrupt.
func agentResolveCommand(kind agentKind) ([]string, bool) {
	switch kind {
	case agentClaude:
		return []string{
			"claude", "-p", "--output-format", "json",
			"--permission-mode", "acceptEdits",
			"--allowedTools", "Read,Edit,Write,Grep,Glob",
		}, true
	case agentCodex:
		return []string{"codex", "exec", "-s", "workspace-write", "-"}, true
	case agentPerch:
		// take_the_wheel is the mode that edits without stopping to ask, which
		// is what a conflict resolution needs: nothing is there to answer a
		// prompt. The prompt itself goes on the command line, as runAgent does.
		return []string{"perch", "run", "--json", "--thread", "gexi-worktree", "--permission", "take_the_wheel"}, true
	case agentPi:
		return []string{"pi", "-p", "--no-session"}, true
	case agentAmp:
		// Execute mode edits without a permission prompt, like it does for the
		// commit message; only the files it is told about are touched.
		return []string{"amp", "-x"}, true
	}
	return nil, false
}

// agentResolveConflicts asks the pane's agent to settle the files git left in
// conflict. gexi does the git work around it; the agent only edits the files,
// so nothing it does can commit, push, or touch another branch.
func agentResolveConflicts(kind agentKind, dir string, files []string) error {
	command, ok := agentResolveCommand(kind)
	if !ok {
		return fmt.Errorf("%s cannot resolve conflicts automatically", kind.name())
	}
	prompt := "This git working tree has unresolved merge conflicts in these files:\n\n" +
		strings.Join(files, "\n") +
		"\n\nEdit only these files. Remove every conflict marker (<<<<<<<, =======, >>>>>>>) " +
		"and combine both sides so the result is coherent. Do not run git commands, do not commit, " +
		"and do not change unrelated files. When done, reply with one short line saying what you combined."
	_, err := runAgent(kind, command, dir, prompt, 5*time.Minute)
	return err
}

// agentBinary finds an agent the way the panes do: the login shell's PATH
// first, then launchd's, since an app opened from Finder cannot see a tool
// installed under the user's home.
func agentBinary(name string) string {
	for _, dir := range filepath.SplitList(mergePaths(interactivePath(), os.Getenv("PATH"))) {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

func mergePR(wt *paneWorktree) error {
	if ghBinary() == "" {
		return errGhMissing
	}
	if !worktreeCheckoutExists(wt) {
		return errWorktreeGone
	}
	clean, err := worktreeIsClean(wt)
	if err != nil {
		return err
	}
	if !clean {
		return errors.New("commit the changes first")
	}
	_, err = ghOutput(wt.Path, "pr", "merge", strconv.Itoa(wt.PR), "--merge")
	return err
}

// mergeConflicting reports whether GitHub refuses the merge because the
// branch and its base changed the same lines.
func mergeConflicting(mergeable, state string) bool {
	return strings.EqualFold(mergeable, "CONFLICTING") || strings.EqualFold(state, "DIRTY")
}

func mergeConflicts(wt *paneWorktree) bool {
	return wt != nil && mergeConflicting(wt.mergeable, wt.mergeState)
}

// canResolveConflicts reports a pane whose agent can settle the conflict.
func canResolveConflicts(p *pane) bool {
	if p == nil || p.agent == nil {
		return false
	}
	_, ok := agentResolveCommand(p.agent.Kind)
	return ok
}

// resolveConflictsAndMerge settles the conflict in the checkout with the
// pane's own agent, pushes the result, and merges once GitHub sees it.
func (w *workspace) resolveConflictsAndMerge(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.PR == 0 || wt.State != "open" ||
		!canResolveConflicts(p) || w.paneByID(p.ID) != p {
		return
	}
	stopPRTimer(wt)
	wt.busy = worktreeBusyResolve
	wt.busySteps = []worktreeStep{
		stepFetchBase, stepMergeBase, stepResolveConflicts,
		stepPushResolution, stepWaitMergeable, stepMergePR, stepSyncBase,
	}
	wt.busyAt = stepFetchBase
	w.invalidate()
	snapshot := *wt
	kind := p.agent.Kind
	go func() {
		if err := resolveConflicts(&snapshot, kind, w.worktreeStepFunc(wt)); err != nil {
			w.onMain(func() {
				clearWorktreeBusy(wt)
				w.flash(locales.WorktreeResolveFailed(err.Error()))
				w.invalidate()
				w.scheduleSave()
			})
			return
		}
		w.advanceWorktreeStep(wt, stepWaitMergeable)
		info, err := waitMergeable(snapshot.Path, snapshot.Branch)
		w.onMain(func() {
			clearWorktreeBusy(wt)
			if err != nil {
				w.worktreeFailed(err)
				w.invalidate()
				w.scheduleSave()
				return
			}
			applyPRStatus(wt, info)
			if mergeConflicts(wt) {
				// GitHub had yet to recompute when the wait ran out; the
				// conflict is resolved, so another press can go through.
				w.flash(locales.WorktreeResolvePending())
				w.schedulePRRefresh(p)
			} else if reason := w.mergeBlocker(wt); reason != "" {
				w.flash(locales.WorktreeMergeBlocked(reason))
				w.schedulePRRefresh(p)
			} else {
				w.mergePullRequest(p)
			}
			w.invalidate()
			w.scheduleSave()
		})
	}()
}

// resolveConflicts brings the base into the branch, lets the agent settle what
// git could not, commits the merge, and pushes it. A failed resolution aborts
// the merge, so the checkout goes back to how it was. step, when not nil, is
// told which stage the resolution reached.
func resolveConflicts(wt *paneWorktree, kind agentKind, step func(worktreeStep)) error {
	clean, err := worktreeIsClean(wt)
	if err != nil {
		return err
	}
	if !clean {
		return errors.New("commit the changes first")
	}
	if _, err := worktreeGit(wt.Path, "fetch", "--quiet", "origin", wt.Base); err != nil {
		return err
	}
	if step != nil {
		step(stepMergeBase)
	}
	base := "origin/" + wt.Base
	var files []string
	if _, mergeErr := worktreeGit(wt.Path, "merge", "--no-edit", base); mergeErr == nil {
		if step != nil {
			step(stepPushResolution)
		}
		return pushBranch(wt)
	} else if files, err = conflictedFiles(wt.Path); err != nil {
		return err
	} else if len(files) == 0 {
		return mergeErr
	} else if step != nil {
		step(stepResolveConflicts)
	}
	if err = agentResolveConflicts(kind, wt.Path, files); err != nil {
		abortMerge(wt)
		return err
	}
	if err = stageResolution(wt.Path, kind, files); err != nil {
		abortMerge(wt)
		return err
	}
	if step != nil {
		step(stepPushResolution)
	}
	if _, err := worktreeGit(wt.Path, "commit", "-m", "Merge "+base+" into "+wt.Branch); err != nil {
		abortMerge(wt)
		return err
	}
	return pushBranch(wt)
}

// stageResolution checks the agent's edits and stages them. The index keeps
// showing a file as conflicted until what replaced the markers is staged, so
// the markers are what tells whether the agent finished; git's unmerged list
// only clears after the add.
func stageResolution(dir string, kind agentKind, files []string) error {
	if markers := conflictMarkers(dir, files); len(markers) > 0 {
		return fmt.Errorf("%s left conflict markers in %s", kind.name(), strings.Join(markers, ", "))
	}
	if _, err := worktreeGit(dir, "add", "-A"); err != nil {
		return err
	}
	left, err := conflictedFiles(dir)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("%s left %d file(s) in conflict", kind.name(), len(left))
	}
	return nil
}

func pushBranch(wt *paneWorktree) error {
	_, err := worktreeGit(wt.Path, "push", "origin", wt.Branch)
	return err
}

func abortMerge(wt *paneWorktree) {
	_, _ = worktreeGit(wt.Path, "merge", "--abort")
}

// conflictedFiles lists what git still cannot merge, by path from the
// checkout's root.
func conflictedFiles(dir string) ([]string, error) {
	out, err := worktreeGit(dir, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, err
	}
	raw := strings.TrimRight(out, "\x00")
	if raw == "" {
		return nil, nil
	}
	return strings.Split(raw, "\x00"), nil
}

// conflictMarkers names the conflicted files that still hold git's markers,
// in case the agent adds them back without finishing the job.
func conflictMarkers(dir string, files []string) []string {
	var found []string
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "<<<<<<< ") ||
				strings.HasPrefix(line, ">>>>>>> ") || line == "=======" {
				found = append(found, name)
				break
			}
		}
	}
	return found
}

// waitMergeable gives GitHub the moment it takes to recompute a branch after
// a push, so the merge that follows sees the resolved tree.
func waitMergeable(path, branch string) (prInfo, error) {
	deadline := time.Now().Add(45 * time.Second)
	var last prInfo
	var lastErr error
	for {
		info, err := lookupPR(path, branch)
		if err == nil {
			last = info
			if !mergeConflicting(info.Mergeable, info.MergeState) {
				return info, nil
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if last.Number == 0 && lastErr != nil {
				return prInfo{}, lastErr
			}
			return last, nil
		}
		time.Sleep(2 * time.Second)
	}
}

// syncLocalBase brings the user's checkout of the base branch up to date after
// the PR merged on GitHub. When the checkout is on another branch, the local
// base ref moves instead.
func syncLocalBase(wt *paneWorktree) error {
	if _, err := worktreeGit(wt.Root, "fetch", "--quiet", "origin", wt.Base); err != nil {
		return err
	}
	if cur, err := worktreeGit(wt.Root, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		if strings.TrimSpace(cur) == wt.Base {
			_, err := worktreeGit(wt.Root, "merge", "--ff-only", "origin/"+wt.Base)
			return err
		}
	}
	_, err := worktreeGit(wt.Root, "fetch", "--quiet", "origin", wt.Base+":"+wt.Base)
	return err
}

// returnToBase puts the project's own checkout back on the branch the
// worktree was branched from once its checkout is gone, so leaving or
// archiving a worktree ends in the project on main rather than on whatever
// branch the checkout was left on. A checkout with changes of its own is
// left alone: the user's work outranks the switch.
func returnToBase(wt *paneWorktree) {
	if wt == nil || wt.Root == "" || wt.Base == "" {
		return
	}
	if clean, err := checkoutIsClean(wt.Root); err != nil || !clean {
		return
	}
	if currentBranch(wt.Root) == wt.Base {
		return
	}
	_, _ = worktreeGit(wt.Root, "checkout", wt.Base)
}

func removeWorktree(wt *paneWorktree) error {
	stopPRTimer(wt)
	if err := removeWorktreeCheckout(wt); err != nil {
		return err
	}
	_, _ = worktreeGit(wt.Root, "branch", "-D", wt.Branch)
	_, _ = worktreeGit(wt.Root, "push", "origin", "--delete", wt.Branch)
	return nil
}

// removeWorktreeKeeping removes the checkout but leaves the branch when it
// holds commits that were never merged. The remote branch is never deleted.
func removeWorktreeKeeping(wt *paneWorktree, keepBranch bool) error {
	stopPRTimer(wt)
	if err := removeWorktreeCheckout(wt); err != nil {
		return err
	}
	if !keepBranch {
		_, _ = worktreeGit(wt.Root, "branch", "-D", wt.Branch)
	}
	return nil
}

// removeWorktreeCheckout deletes the checkout with git and prunes what is
// left. Git drops a worktree's metadata before it deletes the folder, so a
// folder it cannot delete stays behind as a plain directory that no scan or
// retry can see. When that happened, the folder is removed here instead.
func removeWorktreeCheckout(wt *paneWorktree) error {
	_, err := worktreeGit(wt.Root, "worktree", "remove", "--force", wt.Path)
	if err != nil {
		if info, statErr := os.Stat(wt.Path); statErr != nil || !info.IsDir() {
			// The checkout is gone; only the command's bookkeeping failed.
		} else if branch, _ := worktreeCheckoutInfo(wt.Path); branch != "" {
			// Git still knows this checkout. Leave it on disk and listed
			// rather than delete a worktree it refused to remove.
			return err
		} else if rmErr := forceRemoveDir(wt.Path); rmErr != nil {
			return rmErr
		}
	}
	_, _ = worktreeGit(wt.Root, "worktree", "prune")
	return nil
}

// forceRemoveDir deletes a checkout git no longer manages. A folder git
// could not delete may hold read-only subdirectories, so they are made
// writable first. Symlinks are left alone: chmod would follow them out of
// the checkout.
func forceRemoveDir(path string) error {
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		mode := os.FileMode(0o600)
		if d.IsDir() {
			mode = 0o700
		}
		_ = os.Chmod(p, mode)
		return nil
	})
	return os.RemoveAll(path)
}

// worktreeHasNothingToPR reports a checkout with no work of its own to open
// a pull request with: clean, and nothing ahead of its base.
func worktreeHasNothingToPR(wt *paneWorktree) bool {
	clean, err := worktreeIsClean(wt)
	if err != nil || !clean {
		return false
	}
	ahead, err := commitsAhead(wt)
	return err == nil && ahead == 0
}

// worktreeHasIgnored reports ignored files in a checkout. Archive deletes the
// whole folder, so a .env or local data file would go with it even though git
// calls the tree clean.
func worktreeHasIgnored(wt *paneWorktree) (bool, error) {
	if wt == nil {
		return false, nil
	}
	out, err := worktreeGit(wt.Path, "status", "--porcelain", "--ignored")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "!! ") {
			return true, nil
		}
	}
	return false, nil
}

// worktreeHasNewWork reports a merged checkout holding work the merge did
// not include: changes still in the tree, or a commit made after the merge.
// The header then offers the next pull request instead of Archive, which
// would throw that work away.
func worktreeHasNewWork(wt *paneWorktree) (bool, error) {
	clean, err := worktreeIsClean(wt)
	if err != nil {
		return false, err
	}
	if !clean {
		return true, nil
	}
	if wt.MergedHead == "" {
		// A merge recorded before gexi knew the commit: fall back to the
		// branch being ahead of its base.
		ahead, err := commitsAhead(wt)
		return ahead > 0, err
	}
	out, err := worktreeGit(wt.Path, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != wt.MergedHead, nil
}

// reopenMergedWorktree puts a merged checkout back in the PR state once it
// holds work the merge did not include, so the next pull request starts from
// here rather than from a new worktree.
func (w *workspace) reopenMergedWorktree(p *pane, wt *paneWorktree) {
	if w.paneByID(p.ID) != p || p.Worktree != wt || wt.State != worktreeMerged {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	stopPRTimer(wt)
	wt.PR, wt.URL, wt.State = 0, "", ""
	wt.mergeable, wt.review, wt.checks, wt.mergeState = "", "", "", ""
	wt.MergedHead = ""
	wt.checked = time.Time{}
	w.invalidate()
	w.scheduleSave()
}

// createPullRequest starts the PR in the background; the header button shows
// the operation while it runs.
func (w *workspace) createPullRequest(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.State == worktreeMerged || wt.PR != 0 {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	wt.busy = worktreeBusyPR
	w.invalidate()
	snapshot := *wt
	// Automatic merging wants the whole press to run end to end: the dialog
	// below is what would stop it to ask about a message or a description.
	auto := w.settings.AutoMergePR
	kind := agentKind("")
	if p.agent != nil {
		kind = p.agent.Kind
	}
	go func() {
		msg, body, hint := "", "", ""
		clean, err := worktreeIsClean(&snapshot)
		if err != nil {
			w.onMain(func() { w.finishPullRequest(wt, p, prInfo{}, "", err) })
			return
		}
		ahead, aheadErr := commitsAhead(&snapshot)
		if aheadErr == nil && ahead == 0 && clean {
			// Nothing to open a pull request with: createPR says so, and no
			// agent is asked to describe an empty branch.
			info, branch, err := createPR(&snapshot, "", "", w.worktreeStepFunc(wt))
			w.onMain(func() { w.finishPullRequest(wt, p, info, branch, err) })
			return
		}
		pending := ""
		if !clean {
			w.onMain(func() {
				wt.busySteps = []worktreeStep{stepCommit, stepWritePR, stepPush, stepCreatePR, stepReadPR}
				wt.busyAt = stepCommit
				w.invalidate()
			})
			// Stage first, so the diff includes untracked files.
			if _, err := worktreeGit(snapshot.Path, "add", "-A"); err != nil {
				w.onMain(func() { w.finishPullRequest(wt, p, prInfo{}, "", err) })
				return
			}
			pending, _ = worktreeGit(snapshot.Path, "diff", "--cached", "--no-color", "--unified=1")
			if kind == "" {
				hint = locales.CommitMessageNoAgent()
			} else {
				msg, err = agentCommitMessage(kind, snapshot.Path, commitPrompt(clipped(pending, 6000)))
				if err != nil {
					hint = locales.CommitMessageAgentFailed(kind.name(), err.Error())
					msg = ""
				}
			}
		} else {
			w.onMain(func() {
				wt.busySteps = []worktreeStep{stepWritePR, stepPush, stepCreatePR, stepReadPR}
				wt.busyAt = stepWritePR
				w.invalidate()
			})
		}
		if kind != "" {
			// The description covers everything the pull request carries: the
			// commits on the branch, and the work this press commits.
			w.advanceWorktreeStep(wt, stepWritePR)
			if diff := prDiffText(&snapshot, pending); diff != "" {
				body, err = agentPRBody(kind, snapshot.Path, prBodyPrompt(diff))
				if err != nil {
					body = ""
					if hint == "" {
						hint = locales.WorktreePRBodyAgentFailed(kind.name(), err.Error())
					}
				}
			}
		}
		if needsPRConfirm(clean, body, auto) {
			// Something to read before it goes out: the message about to be
			// committed, the description about to be published, or both.
			hintText := hint
			if !clean && hintText == "" {
				hintText = stagedSummary(snapshot.Path)
			}
			if !clean && msg == "" {
				msg = "Update from Gexi"
			}
			w.onMain(func() {
				clearWorktreeBusy(wt)
				w.commitTarget = p
				w.commitText = msg
				w.commitNeeds = !clean
				w.prBody = body
				w.commitHint = hintText
				w.commitErr = ""
				w.commitOpen = true
				w.invalidate()
			})
			return
		}
		if !clean && msg == "" {
			// The agent could not write the message: the same fallback the
			// dialog would have opened with goes out without a press.
			msg = "Update from Gexi"
		}
		info, branch, err := createPR(&snapshot, msg, body, w.worktreeStepFunc(wt))
		w.onMain(func() { w.finishPullRequest(wt, p, info, branch, err) })
	}()
}

func (w *workspace) createPullRequestWithDraft(p *pane, message, body string) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.PR != 0 || wt.State == worktreeMerged || w.paneByID(p.ID) != p {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	wt.busy = worktreeBusyPR
	wt.busySteps = []worktreeStep{stepPush, stepCreatePR, stepReadPR}
	wt.busyAt = stepPush
	w.invalidate()
	snapshot := *wt
	go func() {
		info, branch, err := createPR(&snapshot, message, body, w.worktreeStepFunc(wt))
		w.onMain(func() { w.finishPullRequest(wt, p, info, branch, err) })
	}()
}

func (w *workspace) finishPullRequest(wt *paneWorktree, p *pane, info prInfo, branch string, err error) {
	clearWorktreeBusy(wt)
	if err != nil {
		w.worktreeFailed(err)
	} else {
		applyPRStatus(wt, info)
		wt.Branch = branch
		w.flash(locales.WorktreePROpened())
		w.schedulePRRefresh(p)
		w.autoMerge(p)
	}
	w.invalidate()
	w.scheduleSave()
}

func (w *workspace) submitCommitMessage() {
	p := w.commitTarget
	message := strings.TrimSpace(w.commitText)
	if p == nil || w.paneByID(p.ID) != p {
		w.cancelCommitMessage()
		return
	}
	if !w.worktreeReady(p) {
		w.cancelCommitMessage()
		return
	}
	if w.commitNeeds && message == "" {
		w.commitErr = locales.CommitMessageEmpty()
		w.invalidate()
		return
	}
	body := strings.TrimSpace(w.prBody)
	needs := w.commitNeeds
	w.closeCommitDialog()
	if !needs {
		message = ""
	}
	w.createPullRequestWithDraft(p, message, body)
}

func (w *workspace) cancelCommitMessage() {
	w.closeCommitDialog()
}

// closeCommitDialog puts the pull request prompt and everything it held away.
func (w *workspace) closeCommitDialog() {
	w.commitOpen = false
	w.commitTarget = nil
	w.commitText = ""
	w.commitNeeds = false
	w.prBody = ""
	w.commitHint = ""
	w.commitErr = ""
	w.invalidate()
}

// commitDialog is the pull request prompt: the commit message when the
// checkout holds work that has not been committed, and the description
// GitHub shows with the pull request. Both open holding what the pane's
// agent wrote, so the user reads them before they are pushed.
func (w *workspace) commitDialog(tk tokens) {
	w.dialogFrame(tk, &w.commitOpen, 480, func() {
		dialogHeading(tk, locales.WorktreePRDialogTitle(), w.commitHint)
		dialogBody(func() {
			if w.commitNeeds {
				dialogLabel(tk, locales.CommitMessageTitle())
				dialogSubmit(w.dialogInput(tk, &w.commitText, locales.CommitMessagePlaceholder()).AutoFocus(),
					w.submitCommitMessage)
			}
			dialogLabel(tk, locales.WorktreePRBodyLabel())
			body := ui.TextArea(w.field(&w.prBody)).
				Placeholder(locales.WorktreePRBodyPlaceholder()).Style(style.Width(style.Fill), style.Height(88), style.FontSize(13), style.Padding(8, 10), style.Radius(chromeRadius), style.Background(tk.Foreground.Alpha(0.06)), style.BorderWidth(1), style.BorderColor(tk.Foreground.Alpha(0.12)), style.PlaceholderColor(tk.MutedForeground)).
				FocusRingColor(alpha(tk.Foreground, 0.35))
			if !w.commitNeeds {
				body.AutoFocus()
			}
			// The line a refused press wrote comes and goes while the
			// dialog stays as it is, so the fields keep the caret.
			w.live(func() { dialogError(tk, w.commitErr) })
		})
		dialogFooter(tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, run: w.cancelCommitMessage},
			dialogAction{label: locales.WorktreeOpenPR(), kind: dialogPrimary, run: w.submitCommitMessage},
		)
	})
}

// dialogSubmit makes the Return key in a dialog's field answer the dialog, as
// the field it was in 1.0's immediate-mode form did. The shared field hands
// back a plain element, so the key is taken before the field's own editing.
func dialogSubmit(el ui.Element, run func()) ui.Element {
	return el.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEnter || k.Mods != 0 {
			return false
		}
		run()
		return true
	})
}

// toggleField turns a check box's bool into the signal 1.0's check boxes take,
// as field does for a text, and writes what the user set back into the bool.
// The bool it starts from is the app's, so the box opens checked or not as the
// app made it, and what the user does is what the app reads when it answers.
func (w *workspace) toggleField(p *bool) *ui.Signal[bool] {
	sig := ui.NewSignal(*p)
	ui.WatchFunc(sig.Get, func(v, _ bool) {
		*p = v
	}, nil)
	return sig
}

// mergePullRequest merges the PR on GitHub and fast-forwards the local base
// branch. The pane and its worktree stay open by default: the header button
// becomes Archive, so clearing them away is the user's next step rather than
// a side effect of the merge. Settings › Worktrees can have the archive run
// with the merge instead, and can merge as soon as the pull request opens.
func (w *workspace) mergePullRequest(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.PR == 0 || wt.State == worktreeMerged || w.paneByID(p.ID) != p {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	if reason := w.mergeBlocker(wt); reason != "" {
		w.flash(locales.WorktreeMergeBlocked(reason))
		return
	}
	stopPRTimer(wt)
	wt.busy = worktreeBusyMerge
	wt.busySteps = []worktreeStep{stepMergePR, stepSyncBase}
	wt.busyAt = stepMergePR
	w.invalidate()
	snapshot := *wt
	go func() {
		if err := mergePR(&snapshot); err != nil {
			w.onMain(func() {
				clearWorktreeBusy(wt)
				w.worktreeFailed(err)
				w.invalidate()
			})
			return
		}
		w.advanceWorktreeStep(wt, stepSyncBase)
		syncErr := syncLocalBase(&snapshot)
		headOut, headErr := worktreeGit(snapshot.Path, "rev-parse", "HEAD")
		head := strings.TrimSpace(headOut)
		w.onMain(func() {
			clearWorktreeBusy(wt)
			wt.State = worktreeMerged
			if headErr == nil && head != "" && wt.MergedHead == "" {
				wt.MergedHead = head
			}
			if syncErr != nil {
				w.flash(locales.WorktreeMergedLocalFailed(wt.Base, syncErr.Error()))
			} else {
				w.flash(locales.WorktreeMergedInto(wt.Base))
			}
			w.invalidate()
			w.scheduleSave()
			// Archiving used to be the merge's last step; it is the user's
			// choice now, and the header's Archive button waits for it.
			if w.settings.ArchiveAfterMerge {
				w.archiveMergedAndReturn(p)
			}
		})
	}()
}

// worktreeStatus is what the Merge chip and its hint decide on: the fields
// GitHub's answer sets. A checkout on another Mac carries the same five from
// its host, so both headers colour the chip from one place.
type worktreeStatus struct {
	State      string
	MergeState string
	Mergeable  string
	Review     string
	Checks     string
}

func (wt *paneWorktree) status() worktreeStatus {
	if wt == nil {
		return worktreeStatus{}
	}
	return worktreeStatus{
		State:      wt.State,
		MergeState: wt.mergeState,
		Mergeable:  wt.mergeable,
		Review:     wt.review,
		Checks:     wt.checks,
	}
}

// mergeBlocker says why GitHub would not merge the pull request now, in the
// user's language, or "" when it is ready.
func (w *workspace) mergeBlocker(wt *paneWorktree) string {
	if wt == nil {
		return ""
	}
	return w.mergeBlockerOf(wt.status())
}

func (w *workspace) mergeBlockerOf(s worktreeStatus) string {
	switch s.State {
	case "merged":
		return locales.WorktreeBlockedMerged()
	case "closed":
		return locales.WorktreeBlockedClosed()
	}
	if strings.EqualFold(s.MergeState, "BEHIND") {
		return locales.WorktreeBlockedBehind()
	}
	if mergeConflicting(s.Mergeable, s.MergeState) {
		return locales.WorktreeBlockedConflicts()
	}
	switch strings.ToUpper(s.Mergeable) {
	case "", "UNKNOWN":
		return locales.WorktreeBlockedChecking()
	}
	switch strings.ToUpper(s.Review) {
	case "CHANGES_REQUESTED":
		return locales.WorktreeBlockedChanges()
	case "REVIEW_REQUIRED":
		return locales.WorktreeBlockedReview()
	}
	switch s.Checks {
	case "":
		return locales.WorktreeBlockedChecking()
	case "failing":
		return locales.WorktreeBlockedChecks()
	case "pending":
		return locales.WorktreeBlockedChecksPending()
	}
	if strings.ToUpper(s.MergeState) == "BLOCKED" {
		return locales.WorktreeBlockedGeneric()
	}
	return ""
}

// autoMerge carries a pull request through on its own when Settings ›
// Worktrees asks for it: a ready pull request is merged, and a conflicting
// one is settled by the pane's agent and then merged, without the Merge
// press. While GitHub is still checking, the pull request's own refresh
// brings it back here; a checkout gexi only found, and one whose agent
// cannot settle a conflict, stay on the Merge button.
func (w *workspace) autoMerge(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.Detected || !w.settings.AutoMergePR {
		return
	}
	if wt.busy != "" || wt.PR == 0 || wt.State != "open" || w.paneByID(p.ID) != p {
		return
	}
	if w.mergeBlocker(wt) != "" {
		if mergeConflicts(wt) && canResolveConflicts(p) {
			w.resolveConflictsAndMerge(p)
		}
		return
	}
	w.mergePullRequest(p)
}

// requestMerge refreshes the pull request, then merges it. The button is muted
// while GitHub would refuse it, and a press re-reads the status, so a check
// that finished since the last look still lets it through; a blocker that
// appeared since then is said in a flash instead of merging.
func (w *workspace) requestMerge(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.PR == 0 || wt.State != "open" {
		return
	}
	wt.busy = worktreeBusyCheck
	wt.busySteps = []worktreeStep{stepCheckPR}
	wt.busyAt = stepCheckPR
	w.invalidate()
	path, branch := wt.Path, wt.Branch
	go func() {
		info, err := lookupPR(path, branch)
		w.onMain(func() {
			clearWorktreeBusy(wt)
			if err != nil {
				w.worktreeFailed(err)
				w.invalidate()
				return
			}
			applyPRStatus(wt, info)
			if reason := w.mergeBlocker(wt); reason != "" {
				// A conflict the agent can settle is worth a try before the
				// press is refused: it edits the files, gexi does the git.
				if mergeConflicts(wt) && canResolveConflicts(p) {
					w.resolveConflictsAndMerge(p)
					return
				}
				w.flash(locales.WorktreeMergeBlocked(reason))
				w.schedulePRRefresh(p)
				w.invalidate()
				w.scheduleSave()
				return
			}
			w.mergePullRequest(p)
		})
	}()
}

// archiveMergedWorktree hangs up the pane and any split that shares its
// checkout, then clears the checkout away. The branch is already merged, so
// nothing is lost; the branch is kept so Settings › Archived can restore the
// worktree until the user deletes it for good. The header offers this once
// the PR is merged instead of running it on its own. It asks first, because
// the checkout (including ignored files) is deleted and an agent may still
// be running.
func (w *workspace) archiveMergedWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.Detected || wt.busy != "" || wt.State != worktreeMerged {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	w.confirmArchiveWorktree(p)
}

// confirmArchiveWorktree asks before the checkout goes. The files that make
// the answer worth asking about are read off the UI thread; the alert itself
// is the app's own, like the one Leave shows.
func (w *workspace) confirmArchiveWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil {
		return
	}
	go func() {
		ignored, _ := worktreeHasIgnored(wt)
		clean, _ := worktreeIsClean(wt)
		w.onMain(func() {
			if w.paneByID(p.ID) != p || p.Worktree != wt || wt.busy != "" {
				return
			}
			w.archiveTarget = p
			w.archiveBranch = wt.Branch
			w.archiveDirty = !clean
			w.archiveIgnored = ignored
			w.archiveOpen = true
			w.invalidate()
		})
	}()
}

// archiveWorktreeDialog asks about one worktree: the branch it keeps and the
// files that go with the folder. The body is one line; the destructive
// consequences that are not obvious carry the danger colour.
func (w *workspace) archiveWorktreeDialog(tk tokens) {
	p := w.archiveTarget
	if p == nil {
		return
	}
	w.dialogFrame(tk, &w.archiveOpen, 430, func() {
		dialogHeading(tk, locales.WorktreeArchiveTitle(), w.archiveBranch)
		dialogBody(func() {
			ui.Text(locales.WorktreeArchiveBody()).
				Style(style.FontSize(13), style.TextColor(tk.MutedForeground), style.Width(0), style.MinWidth(style.Percent(100)))
			if w.archiveDirty {
				dialogWarning(tk, locales.WorktreeArchiveDirty())
			}
			if w.archiveIgnored {
				dialogWarning(tk, locales.WorktreeArchiveIgnored())
			}
		})
		dialogFooter(tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, auto: true, run: func() {
				w.archiveOpen = false
			}},
			dialogAction{label: locales.WorktreeArchive(), kind: dialogDanger, run: func() {
				w.archiveOpen = false
				w.archiveMergedWorktreeNow(p, false, nil)
			}},
		)
	})
}

// archiveMergedWorktreeNow stops any agent in the checkout, closes the panes
// that share it, and archives it. auto skips the checkout when ignored files
// would be lost: the user asked for automatic archiving, not for deleting
// local data. done runs on the main thread after the panes are gone.
func (w *workspace) archiveMergedWorktreeNow(p *pane, auto bool, done func()) {
	wt := p.Worktree
	if wt == nil || wt.Detected || wt.busy != "" || wt.State != worktreeMerged {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	stopPRTimer(wt)
	s := w.sessionOf(p)
	projectDir := ""
	if pr := w.projectOf(s); pr != nil {
		projectDir = pr.Dir
	}
	panes := w.panesInWorktree(wt)
	if len(panes) == 0 {
		panes = append(panes, p)
	}
	type agentStop struct {
		group   int
		dir     string
		running bool
	}
	stops := make([]agentStop, 0, len(panes))
	for _, other := range panes {
		stops = append(stops, agentStop{
			group: other.foregroundGroup(), dir: other.initialDir, running: other.agent != nil,
		})
	}
	wt.busy = worktreeBusyArchive
	w.invalidate()
	go func() {
		// Automatic archiving must not delete local data either. The check
		// runs off the UI thread; a large working tree can take a moment to
		// scan.
		if auto {
			ignored, _ := worktreeHasIgnored(wt)
			clean, _ := worktreeIsClean(wt)
			if ignored || !clean {
				w.onMain(func() {
					clearWorktreeBusy(wt)
					if ignored {
						w.flash(locales.WorktreeArchiveIgnoredSkipped())
					} else {
						w.flash(locales.WorktreeArchiveDirtySkipped())
					}
					w.invalidate()
				})
				return
			}
		}
		for _, st := range stops {
			det := (*agentDetection)(nil)
			if st.group > 0 {
				det = detectAgent(st.group, st.dir)
			}
			if (det != nil || st.running) && !stopAgentGroup(st.group) {
				w.onMain(func() {
					clearWorktreeBusy(wt)
					w.flash(locales.WorktreeAgentStuck())
					w.invalidate()
				})
				return
			}
		}
		w.onMain(func() {
			clearWorktreeBusy(wt)
			if w.paneByID(p.ID) != p {
				return
			}
			// Restore reopens the pane with its agent, not a bare shell.
			wt.Restore = append([]string(nil), p.savedCommand()...)
			for _, other := range panes {
				w.closeWorktreePane(other)
			}
			w.archiveWorktree(wt, projectDir)
			w.flash(locales.WorktreeArchived(wt.Branch))
			if done != nil {
				done()
			}
		})
	}()
}

// archiveMergedAndReturn archives a worktree whose pull request just merged
// and puts the project back in front of the user: a pane in the project
// folder, on the branch the merge landed on. A project checkout with changes
// is left on whatever branch it is on, since that checkout is the user's own.
func (w *workspace) archiveMergedAndReturn(p *pane) {
	wt := p.Worktree
	if wt == nil {
		return
	}
	pr := w.projectOf(w.sessionOf(p))
	if pr == nil {
		return
	}
	dir := pr.Dir
	w.archiveMergedWorktreeNow(p, true, func() {
		// The merged pane is gone; a project with nothing left to show gets
		// a fresh shell in its folder, which is where the work continues.
		// archiveWorktree puts the checkout back on the base branch once the
		// checkout it branched from is gone.
		if !projectHasPane(pr) {
			_, _ = w.newSession(pr, nil, dir)
		}
	})
}

func projectHasPane(pr *project) bool {
	for _, s := range pr.Sessions {
		if s.Root != nil && len(s.Root.panes()) > 0 {
			return true
		}
	}
	return false
}

func checkoutIsClean(dir string) (bool, error) {
	out, err := worktreeGit(dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

func inWorktree(p *pane, wt *paneWorktree) bool {
	for _, dir := range []string{p.dir(), p.initialDir} {
		if dirWithin(dir, wt.Path) {
			return true
		}
	}
	return false
}

// panesInWorktree is every pane whose terminal is inside wt, on stage or kept
// running in the background. Leaving or archiving deletes the checkout, so
// each of them has to stop before git touches it.
func (w *workspace) panesInWorktree(wt *paneWorktree) []*pane {
	if wt == nil {
		return nil
	}
	path := filepath.Clean(wt.Path)
	seen := map[string]bool{}
	var out []*pane
	for _, p := range w.livePanes() {
		if p == nil || seen[p.ID] {
			continue
		}
		bound := p.Worktree != nil && filepath.Clean(p.Worktree.Path) == path
		if !bound && !inWorktree(p, wt) {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// closeWorktreePane closes a pane in a checkout that is being deleted,
// whether it is on stage or running in the background.
func (w *workspace) closeWorktreePane(p *pane) {
	if p == nil {
		return
	}
	if i := w.detachIndex(p); i >= 0 {
		w.detached = append(w.detached[:i], w.detached[i+1:]...)
		p.close()
		w.worktreesScanned = false
		w.invalidate()
		w.invalidateSettings()
		w.scheduleSave()
		return
	}
	if w.paneByID(p.ID) != nil {
		w.closePane(p)
	}
}

// dirWithin reports whether dir is path itself or a folder inside it.
func dirWithin(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	dir, path = filepath.Clean(dir), filepath.Clean(path)
	return dir == path || strings.HasPrefix(dir, path+string(os.PathSeparator))
}

// startWorktreeMonitor follows each pane's folder. A shell moved into a
// linked git worktree gexi did not make still gets the header's pull request
// control instead of another W: the checkout is adopted once, marked as
// found, and dropped again when the pane leaves it. Git runs off the UI
// thread, and only when a pane's folder changed.
func (w *workspace) startWorktreeMonitor() {
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			type probe struct {
				p   *pane
				dir string
			}
			type reopen struct {
				p  *pane
				wt *paneWorktree
			}
			var probes []probe
			var refreshes []*pane
			var reopens []reopen
			now := time.Now()
			// This pass only picks what to probe and moves the probe clocks;
			// what it finds on screen asks for its own frame where it lands.
			w.onMainQuiet(func() {
				if w.quitting {
					return
				}
				visible := map[string]bool{}
				for _, p := range w.visiblePanes() {
					visible[p.ID] = true
				}
				refreshed := map[string]bool{}
				for _, p := range w.allPanes() {
					dir := p.dir()
					if dir == "" {
						continue
					}
					if dir != p.lastWorktreeDir {
						p.lastWorktreeDir = dir
						// A checkout gexi made itself keeps its own chip
						// and its own lifecycle.
						if p.Worktree == nil || p.Worktree.Detected {
							probes = append(probes, probe{p, dir})
						}
						continue
					}
					// Only the panes on screen need the poll: selecting a
					// session refreshes the rest.
					if wt := p.Worktree; wt != nil && wt.Detected && visible[p.ID] &&
						!refreshed[wt.Path] && now.Sub(p.lastWorktreeRefresh) > 30*time.Second {
						p.lastWorktreeRefresh = now
						refreshed[wt.Path] = true
						refreshes = append(refreshes, p)
					}
					// A merged checkout goes back to PR once work lands
					// after the merge; checking is cheap but not free, so
					// it waits a few seconds between looks.
					if wt := p.Worktree; wt != nil && wt.State == worktreeMerged && !wt.Detected &&
						now.Sub(wt.checked) > reopenCheckInterval {
						wt.checked = now
						reopens = append(reopens, reopen{p, wt})
					}
				}
			})
			for _, pr := range probes {
				wt, ok := detectWorktreeAt(pr.dir)
				w.onMain(func() {
					w.applyDetectedWorktree(pr.p, pr.dir, wt, ok)
				})
			}
			for _, p := range refreshes {
				w.onMain(func() { w.refreshWorktree(p) })
			}
			for _, re := range reopens {
				if newWork, err := worktreeHasNewWork(re.wt); err == nil && newWork {
					w.onMain(func() { w.reopenMergedWorktree(re.p, re.wt) })
				}
			}
		}
	}()
}

// applyDetectedWorktree attaches or drops the checkout a pane's shell moved
// into. The probe ran off the UI thread, so the folder is checked again here:
// a result that arrived after the pane moved on is dropped.
func (w *workspace) applyDetectedWorktree(p *pane, dir string, wt *paneWorktree, ok bool) {
	if w.quitting || w.paneByID(p.ID) != p || p.dir() != dir {
		return
	}
	if p.Worktree != nil && !p.Worktree.Detected {
		return
	}
	if !ok {
		if p.Worktree != nil && p.Worktree.Detected && !dirWithin(dir, p.Worktree.Path) {
			stopPRTimer(p.Worktree)
			p.Worktree = nil
			p.lastWorktreeRefresh = time.Time{}
			w.invalidate()
			w.scheduleSave()
		}
		return
	}
	if cur := p.Worktree; cur != nil {
		if cur.Path == wt.Path {
			if cur.Branch != wt.Branch {
				cur.Branch = wt.Branch
				w.invalidate()
				w.scheduleSave()
			}
			return
		}
		stopPRTimer(cur)
	}
	p.Worktree = wt
	p.lastWorktreeRefresh = time.Now()
	w.invalidate()
	w.scheduleSave()
	w.refreshWorktree(p)
}

// refreshWorktree picks up a branch the agent renamed and, now and then, a PR
// state that changed outside gexi.
func (w *workspace) refreshWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil || !w.worktreeReady(p) {
		return
	}
	path := wt.Path
	go func() {
		out, err := worktreeGit(path, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return
		}
		branch := strings.TrimSpace(out)
		w.onMain(func() {
			if p.Worktree != wt || branch == "" || branch == "HEAD" || branch == wt.Branch {
				return
			}
			wt.Branch = branch
			w.invalidate()
			w.scheduleSave()
		})
	}()
	// A detected checkout's pull request may appear or change outside gexi,
	// from the agent or gh itself, so it is looked up even before one exists.
	interval := 30 * time.Second
	if wt.Detected && wt.PR == 0 {
		interval = time.Minute
	}
	if wt.State == worktreeMerged || time.Since(wt.checked) <= interval {
		return
	}
	if wt.PR != 0 || wt.Detected {
		w.lookupWorktreePR(p, wt)
		return
	}
	// A checkout gexi knows no pull request for may still have one: the
	// state clears when work lands after a merge, and a branch renamed under
	// the app takes its pull request with it. Only one with nothing to offer
	// is reconciled, so a checkout with new work keeps offering PR.
	w.reconcileWorktreePR(p, wt)
}

// lookupWorktreePR rereads the branch's pull request and applies what it
// finds: the Merge chip, the checks, and the merge that closed it.
func (w *workspace) lookupWorktreePR(p *pane, wt *paneWorktree) {
	wt.checked = time.Now()
	path, branch := wt.Path, wt.Branch
	go func() {
		info, err := lookupPR(path, branch)
		if err != nil {
			return
		}
		head := ""
		if info.State == worktreeMerged {
			if out, err := worktreeGit(path, "rev-parse", "HEAD"); err == nil {
				head = strings.TrimSpace(out)
			}
		}
		w.applyWorktreePR(p, wt, info, head, "")
	}()
}

// reconcileWorktreePR finds the pull request a checkout's branch already has
// when gexi stopped knowing it. Only a clean checkout with nothing ahead of
// its base is looked at: it has no work to open a pull request with, so a
// merged one the branch already carries is what the header should show, and
// a checkout with work to offer is left to the PR button.
func (w *workspace) reconcileWorktreePR(p *pane, wt *paneWorktree) {
	wt.checked = time.Now()
	path := wt.Path
	go func() {
		branch := currentBranch(path)
		if branch == "" {
			branch = wt.Branch
		}
		if !worktreeHasNothingToPR(wt) {
			return
		}
		info, err := lookupPR(path, branch)
		if err != nil || info.Number == 0 {
			return
		}
		head := ""
		if info.State == worktreeMerged {
			if out, err := worktreeGit(path, "rev-parse", "HEAD"); err == nil {
				head = strings.TrimSpace(out)
			}
		}
		w.applyWorktreePR(p, wt, info, head, branch)
	}()
}

// applyWorktreePR puts a lookup's answer on the checkout. head is the commit
// the branch showed when the pull request was merged, which is what tells
// the next commit from the merged work. branch, when set, is the name the
// checkout is on now, which a renamed branch only the checkout knows.
func (w *workspace) applyWorktreePR(p *pane, wt *paneWorktree, info prInfo, head, branch string) {
	w.onMain(func() {
		if p.Worktree != wt {
			return
		}
		if branch != "" {
			wt.Branch = branch
		}
		applyPRStatus(wt, info)
		if head != "" && wt.MergedHead == "" {
			wt.MergedHead = head
		}
		w.invalidate()
		w.scheduleSave()
		w.schedulePRRefresh(p)
		w.autoMerge(p)
	})
}

// schedulePRRefresh keeps a pull request that is not ready yet up to date:
// checks finish and reviews land without the user reselecting the session.
// It stops once the pull request is ready, and after twenty minutes of polls.
func (w *workspace) schedulePRRefresh(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.State != "open" || wt.prPolls >= 40 {
		stopPRTimer(wt)
		return
	}
	wt.prPolls++
	// The first two looks catch checks that register just after the pull
	// request opens; after that only one that is not ready keeps polling.
	delay := 30 * time.Second
	switch wt.prPolls {
	case 1:
		delay = 5 * time.Second
	case 2:
		delay = 20 * time.Second
	default:
		if w.mergeBlocker(wt) == "" {
			stopPRTimer(wt)
			return
		}
	}
	if wt.prTimer != nil {
		wt.prTimer.Stop()
	}
	wt.prTimer = time.AfterFunc(delay, func() {
		w.onMain(func() {
			if p.Worktree != wt || w.paneByID(p.ID) != p {
				return
			}
			wt.checked = time.Time{}
			w.refreshWorktree(p)
		})
	})
}

func stopPRTimer(wt *paneWorktree) {
	if wt != nil && wt.prTimer != nil {
		wt.prTimer.Stop()
		wt.prTimer = nil
	}
}

// createPaneWorktree opens the W prompt: the branch name, and whether the
// project folder's uncommitted changes move with the pane. Reading the
// changes and how many panes share the folder runs off the UI thread.
func (w *workspace) createPaneWorktree(p *pane) {
	if p.Worktree != nil || p.worktreeBusy != "" || w.worktreeCreateOpen {
		return
	}
	s := w.sessionOf(p)
	pr := w.projectOf(s)
	if pr == nil {
		return
	}
	p.worktreeBusy = worktreeBusyCreate
	w.invalidate()
	dir := pr.Dir
	go func() {
		// A folder that is not the repository root, or a repository whose
		// base branch cannot be found, has nothing to branch from. Say why
		// before the prompt, not after the user typed a name.
		root, ok := gitTopLevel(dir)
		base := ""
		if ok && sameDir(root, dir) {
			base = detectBaseBranch(root)
		}
		if !ok {
			w.onMain(func() {
				if w.paneByID(p.ID) != p {
					return
				}
				p.worktreeBusy = ""
				w.flash(locales.WorktreeNotRepo())
				w.invalidate()
			})
			return
		}
		if !sameDir(root, dir) {
			w.onMain(func() {
				if w.paneByID(p.ID) != p {
					return
				}
				p.worktreeBusy = ""
				w.flash(locales.WorktreeNotRoot())
				w.invalidate()
			})
			return
		}
		if base == "" {
			w.onMain(func() {
				if w.paneByID(p.ID) != p {
					return
				}
				p.worktreeBusy = ""
				w.flash(locales.WorktreeNoBase())
				w.invalidate()
			})
			return
		}
		changes, _ := gitChanges(dir)
		w.onMain(func() {
			if w.paneByID(p.ID) != p {
				return
			}
			panes := w.projectPaneCount(pr)
			p.worktreeBusy = ""
			w.worktreeCreateOpen = true
			w.worktreeCreateTarget = p
			w.worktreeCreateName = ""
			w.worktreeCreateCarry = panes <= 1
			w.worktreeCreateFiles = len(changes)
			w.worktreeCreateHint = ""
			if panes > 1 {
				w.worktreeCreateHint = locales.WorktreeCreateShared(strconv.Itoa(panes - 1))
			}
			w.invalidate()
		})
	}()
}

// projectPaneCount counts the panes whose folder is inside the project. Those
// are the panes whose uncommitted changes share the working tree a W would
// move.
func (w *workspace) projectPaneCount(pr *project) int {
	if pr == nil {
		return 0
	}
	n := 0
	for _, p := range w.livePanes() {
		if dirWithin(p.dir(), pr.Dir) {
			n++
		}
	}
	return n
}

// startPaneWorktree makes the checkout, stops the pane's agent, moves the
// project's changes when carry is set, and restarts the pane in the checkout.
// Git and the stop run off the UI thread.
func (w *workspace) startPaneWorktree(p *pane, name string, carry bool) {
	s := w.sessionOf(p)
	pr := w.projectOf(s)
	if pr == nil {
		return
	}
	dir := pr.Dir
	p.worktreeBusy = worktreeBusyCreate
	w.invalidate()
	go func() {
		// The checkout is made while the agent still runs: creating a
		// worktree never reads the project's working tree. Only a project
		// that cannot have one leaves the agent untouched.
		wt, err := createWorktreeNamed(dir, name)
		if err != nil || wt == nil {
			w.onMain(func() {
				if w.paneByID(p.ID) != p {
					return
				}
				p.worktreeBusy = ""
				if err != nil {
					w.flash(locales.WorktreeError(err.Error()))
				} else {
					w.flash(locales.WorktreeNotRepo())
				}
				w.invalidate()
			})
			return
		}
		// The pane may have closed while git worked. Moving its project's
		// changes now would surprise the user, and the new checkout has
		// nothing to keep.
		open := false
		group := 0
		initialDir := ""
		w.onMain(func() {
			if w.paneByID(p.ID) != p {
				return
			}
			open = true
			group = p.foregroundGroup()
			initialDir = p.initialDir
		})
		if !open {
			go func() { _ = removeWorktree(wt) }()
			return
		}
		// What opens in the worktree is decided from the agent the pane is
		// running now, not from the monitor's last look, which may be
		// seconds old.
		var det *agentDetection
		if group > 0 {
			det = detectAgent(group, initialDir)
		}
		launch := []string(nil)
		if det != nil {
			launch = det.Kind.launch()
		}
		if det != nil && !stopAgentGroup(group) {
			go func() { _ = removeWorktree(wt) }()
			w.onMain(func() {
				if w.paneByID(p.ID) != p {
					return
				}
				p.worktreeBusy = ""
				w.flash(locales.WorktreeAgentStuck())
				w.invalidate()
			})
			return
		}
		carried := false
		if carry {
			carried, err = moveChangesToWorktree(dir, wt.Path)
			if err != nil {
				// The changes are back in the project folder, or in a stash
				// when even that failed; the fresh checkout has nothing to
				// keep.
				go func() { _ = removeWorktree(wt) }()
				wt = nil
			}
		}
		w.onMain(func() {
			if w.paneByID(p.ID) != p {
				// The pane closed while git worked. A checkout that now
				// holds the project's changes is kept, so the work is not
				// lost with it; an empty one goes.
				if wt != nil && !carried {
					go func() { _ = removeWorktree(wt) }()
				}
				return
			}
			p.worktreeBusy = ""
			// The agent's process is gone now. Forgetting it here lets the
			// pane restart either way, without waiting for the monitor.
			if p.agent != nil {
				p.applyAgent(nil)
			}
			switch {
			case errors.Is(err, errChangesInStash):
				w.flashAction(locales.WorktreeStashKept(), locales.WorktreeStashCopy(), func() {
					writeClipboard("git stash pop")
				})
				w.recoverPaneAfterWorktreeMove(p, dir, det != nil)
			case err != nil:
				w.flash(locales.WorktreeError(err.Error()))
				w.recoverPaneAfterWorktreeMove(p, dir, det != nil)
			case wt == nil:
				w.flash(locales.WorktreeNotRepo())
				w.recoverPaneAfterWorktreeMove(p, dir, det != nil)
			default:
				if carried && det != nil && (det.Kind == agentClaude || det.Kind == agentAmp) {
					wt.Carried = dir
				}
				// Perch has no hook to answer, so the note it would have got
				// from one is put in the checkout before Perch starts there.
				if det != nil && det.Kind == agentPerch {
					if carried {
						wt.Carried = dir
					}
					seedPerchWorktreeRule(wt)
				}
				w.restartPaneInWorktree(p, wt, launch, carried)
				return
			}
			w.invalidate()
		})
	}()
}

// submitWorktreeCreate starts the checkout the W prompt asked for.
func (w *workspace) submitWorktreeCreate() {
	p := w.worktreeCreateTarget
	if p == nil || w.paneByID(p.ID) != p || p.Worktree != nil || p.worktreeBusy != "" {
		w.cancelWorktreeCreate()
		return
	}
	name := sanitizeWorktreeName(w.worktreeCreateName)
	carry := w.worktreeCreateCarry && w.worktreeCreateFiles > 0
	w.worktreeCreateOpen = false
	w.worktreeCreateTarget = nil
	w.worktreeCreateName = ""
	w.worktreeCreateHint = ""
	w.invalidate()
	w.startPaneWorktree(p, name, carry)
}

func (w *workspace) cancelWorktreeCreate() {
	w.worktreeCreateOpen = false
	w.worktreeCreateTarget = nil
	w.worktreeCreateName = ""
	w.worktreeCreateHint = ""
	w.invalidate()
}

// worktreeCreateDialog is the W prompt: a branch name and whether the
// project's uncommitted changes move with the pane.
func (w *workspace) worktreeCreateDialog(tk tokens) {
	w.dialogFrame(tk, &w.worktreeCreateOpen, 480, func() {
		dialogHeading(tk, locales.WorktreeCreateTitle(), "")
		dialogBody(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				dialogLabel(tk, locales.WorktreeCreateName())
				dialogSubmit(w.dialogInput(tk, &w.worktreeCreateName,
					locales.WorktreeCreateNamePlaceholder()).AutoFocus(), w.submitWorktreeCreate)
			})
			// The check box is the app's own field, so it is given the
			// signal the toolkit sets and the field follows it.
			carry := w.toggleField(&w.worktreeCreateCarry)
			if w.worktreeCreateFiles > 0 {
				ui.Checkbox(carry,
					locales.WorktreeCreateCarry(strconv.Itoa(w.worktreeCreateFiles)))
			}
			// The line about the project's other panes is read as the
			// dialog opens; one written later shows without remaking the
			// field above it.
			w.live(func() {
				if w.worktreeCreateHint != "" {
					ui.Text(w.worktreeCreateHint).Style(style.FontSize(12), style.TextColor(tk.Waiting), style.Width(0), style.MinWidth(style.Percent(
						100)))
				}
			})
		})
		dialogFooter(tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, run: w.cancelWorktreeCreate},
			dialogAction{label: locales.WorktreeCreateConfirm(), kind: dialogPrimary, run: w.submitWorktreeCreate},
		)
	})
}

// promptRenameBranch opens the rename prompt for a local checkout. Renaming
// after a pull request exists would leave the PR behind, so the menu keeps it
// disabled then.
func (w *workspace) promptRenameBranch(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.Detected || wt.busy != "" || wt.PR != 0 || wt.State == worktreeMerged {
		return
	}
	w.renameOpen = true
	w.renameTarget = p
	w.renameText = wt.Branch
	w.renameErr = ""
	w.invalidate()
}

func (w *workspace) submitRenameBranch() {
	p := w.renameTarget
	if p == nil || p.Worktree == nil || w.paneByID(p.ID) != p {
		w.cancelRenameBranch()
		return
	}
	name := sanitizeWorktreeName(w.renameText)
	if name == "" {
		w.renameErr = locales.WorktreeRenameEmpty()
		w.invalidate()
		return
	}
	wt := p.Worktree
	if name == wt.Branch {
		w.cancelRenameBranch()
		return
	}
	w.renameOpen = false
	w.renameTarget = nil
	w.renameText = ""
	w.renameErr = ""
	w.invalidate()
	path := wt.Path
	go func() {
		_, err := worktreeGit(path, "branch", "-m", name)
		w.onMain(func() {
			if err != nil {
				w.flash(locales.WorktreeRenameFailed(err.Error()))
				return
			}
			if p.Worktree == wt {
				wt.Branch = name
				w.invalidate()
				w.scheduleSave()
			}
		})
	}()
}

func (w *workspace) cancelRenameBranch() {
	w.renameOpen = false
	w.renameTarget = nil
	w.renameText = ""
	w.renameErr = ""
	w.invalidate()
}

func (w *workspace) renameBranchDialog(tk tokens) {
	w.dialogFrame(tk, &w.renameOpen, 420, func() {
		dialogHeading(tk, locales.WorktreeRenameTitle(), "")
		dialogBody(func() {
			dialogSubmit(w.dialogInput(tk, &w.renameText, "").AutoFocus(), w.submitRenameBranch)
			// A name already taken is said under the field, which stays
			// where it is so the next try keeps the caret.
			w.live(func() { dialogError(tk, w.renameErr) })
		})
		dialogFooter(tk,
			dialogAction{label: locales.Cancel(), kind: dialogQuiet, run: w.cancelRenameBranch},
			dialogAction{label: locales.WorktreeRenameConfirm(), kind: dialogPrimary, run: w.submitRenameBranch},
		)
	})
}

// worktreeMoveMu keeps two panes from pushing and popping each other's
// stash while the working tree's changes move into a checkout.
var worktreeMoveMu sync.Mutex

// moveChangesToWorktree moves the project folder's uncommitted changes into
// a fresh worktree. Stashes live in the repository rather than in a
// checkout, so the push made here pops there. It reports whether there was
// anything to move; on failure the changes go back to the project folder,
// or stay in a stash when even that fails.
func moveChangesToWorktree(projectDir, worktreeDir string) (bool, error) {
	worktreeMoveMu.Lock()
	defer worktreeMoveMu.Unlock()
	files, err := gitChanges(projectDir)
	if err != nil {
		return false, err
	}
	if len(files) == 0 {
		return false, nil
	}
	if _, err := worktreeGit(projectDir, "stash", "push", "-u", "-m", "gexi worktree"); err != nil {
		return false, err
	}
	if _, err := worktreeGit(worktreeDir, "stash", "pop", "--index"); err != nil {
		// A failed pop keeps the stash entry. Clear the half-applied
		// checkout and put the changes back where they came from.
		_, _ = worktreeGit(worktreeDir, "reset", "--hard", "--quiet")
		_, _ = worktreeGit(worktreeDir, "clean", "-fd", "--quiet")
		if _, back := worktreeGit(projectDir, "stash", "pop", "--index"); back != nil {
			return false, fmt.Errorf("%w: %v", errChangesInStash, err)
		}
		return false, err
	}
	return true, nil
}

// recoverPaneAfterWorktreeMove gives back a pane whose own program the stop
// ended when the worktree could not take it, so the move does not leave a
// dead terminal behind. It resumes the conversation the pane had: the fresh
// start is for the worktree, which the failed move never reached. stopped
// says an agent was signalled, so a shell the agent merely ran inside is
// left alone.
func (w *workspace) recoverPaneAfterWorktreeMove(p *pane, dir string, stopped bool) {
	if !stopped {
		return
	}
	if !p.exited && !paneRunsAgent(p.command) {
		return
	}
	w.restartPaneInDir(p, dir, nil, p.lastAgentRestore, "")
}

// restartPaneInWorktree swaps the pane's terminal for command (a shell when
// nil) in the worktree, keeping its slot, id, and focus. keep says the
// checkout holds changes that a failed restart must not throw away.
func (w *workspace) restartPaneInWorktree(p *pane, wt *paneWorktree, command []string, keep bool) {
	if w.restartPaneInDir(p, wt.Path, wt, command, locales.WorktreeCreated()) {
		w.worktreesScanned = false
		return
	}
	if keep {
		w.flash(locales.WorktreeKeptClose(wt.Path))
		return
	}
	go func() { _ = removeWorktree(wt) }()
}

// restartPaneInDir swaps the pane's terminal for command in dir, keeping its
// slot, id, and focus. It reports whether the pane restarted.
func (w *workspace) restartPaneInDir(p *pane, dir string, wt *paneWorktree, command []string, message string) bool {
	s := w.sessionOf(p)
	if s == nil || s.Root == nil || w.paneByID(p.ID) != p {
		return false
	}
	if p.agent != nil {
		w.flash(locales.WorktreeAgentRunning())
		return false
	}
	np, err := newPane(w, p.ID, command, dir, "")
	if err != nil {
		w.flash(locales.WorktreeError(err.Error()))
		return false
	}
	np.Worktree = wt
	// The work keeps its name when its pane moves: a new checkout is the
	// same piece of work, so the label goes with it, and the new session
	// does not name itself again over it.
	np.Label = p.Label
	np.nameAsked = p.nameAsked || np.Label != ""
	s.Root = s.Root.replacing(p.ID, leaf(np))
	p.close()
	w.FocusedPane = np.ID
	w.focusReq = np.ID
	if message != "" {
		w.flash(message)
	}
	w.invalidate()
	w.scheduleSave()
	return true
}

// promptLeaveWorktree asks before deleting a checkout that holds uncommitted
// changes or commits that were never merged. A checkout with nothing to lose
// goes straight back to the project.
func (w *workspace) promptLeaveWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.Detected || p.worktreeBusy != "" || wt.busy != "" {
		return
	}
	p.worktreeBusy = worktreeBusyLeave
	w.invalidate()
	go func() {
		clean, _ := worktreeIsClean(wt)
		ahead, _ := commitsAhead(wt)
		w.onMain(func() {
			p.worktreeBusy = ""
			if w.paneByID(p.ID) != p {
				w.invalidate()
				return
			}
			if clean && ahead == 0 {
				w.leaveWorktree(p)
				return
			}
			w.askLeaveWorktree(p, wt, clean, ahead)
		})
	}()
}

// askLeaveWorktree shows the alert for a checkout holding work that leaving
// would lose. Main thread.
func (w *workspace) askLeaveWorktree(p *pane, wt *paneWorktree, clean bool, ahead int) {
	msg := ""
	if ahead > 0 {
		msg = locales.WorktreeLeaveUnmerged(strconv.Itoa(ahead), wt.Branch)
	}
	if !clean {
		if msg != "" {
			msg += "\n\n"
		}
		msg += locales.WorktreeLeaveDirty()
	}
	w.leaveTarget = p
	w.leaveMsg = msg
	w.askConfirm(nativeAsk{
		kind:        mygo.MessageWarning,
		title:       locales.WorktreeLeaveTitle(),
		message:     msg,
		buttons:     []string{locales.WorktreeLeaveConfirm(), locales.Cancel()},
		def:         1,
		cancel:      1,
		destructive: 0,
	}, func(button int) {
		if button == 0 {
			w.leaveConfirmed(p)
		}
		w.leaveTarget = nil
	})
	w.invalidate()
}

// agentResumeCommand is the command that reopens the pane's conversation in
// another folder. Amp threads are global, so its exact thread id can follow
// the pane back to the project. Claude Code, Perch and Pi key sessions by
// folder, and Codex's --last is folder-scoped, so those get a shell and a
// message instead of a wrong conversation.
func agentResumeCommand(p *pane) []string {
	if p == nil || p.agent == nil || p.agent.Kind != agentAmp || p.agent.SessionID == "" {
		return nil
	}
	return p.agent.Kind.resume(p.agent.SessionID)
}

// leaveWorktree deletes the checkout and restarts the pane in the project
// folder. An agent in the pane is stopped first, as W stops it to move the
// pane, so leaving does not ask the user to quit the agent by hand. A branch
// with commits that were never merged is kept.
func (w *workspace) leaveWorktree(p *pane) {
	w.leaveWorktreeAfter(p, false)
}

// leaveConfirmed is leaveWorktree after the user agreed to lose the changes
// or unmerged commits the checkout held.
func (w *workspace) leaveConfirmed(p *pane) {
	w.leaveWorktreeAfter(p, true)
}

func (w *workspace) leaveWorktreeAfter(p *pane, confirmed bool) {
	wt := p.Worktree
	if wt == nil || wt.Detected {
		return
	}
	if !w.worktreeReady(p) {
		return
	}
	s := w.sessionOf(p)
	pr := w.projectOf(s)
	if pr == nil {
		return
	}
	stopPRTimer(wt)
	dir := pr.Dir
	// Every terminal in the checkout is read now, while the panes still have
	// them: stopping an agent can end the pane's own program.
	others := w.panesInWorktree(wt)
	type agentStop struct {
		pane    *pane
		group   int
		dir     string
		running bool
	}
	stops := make([]agentStop, 0, len(others))
	for _, other := range others {
		stops = append(stops, agentStop{
			pane: other, group: other.foregroundGroup(), dir: other.initialDir, running: other.agent != nil,
		})
	}
	pStopped := p.agent != nil
	resume := agentResumeCommand(p)
	restore := p.savedCommand()
	p.worktreeBusy = worktreeBusyLeave
	w.invalidate()
	go func() {
		for _, st := range stops {
			det := (*agentDetection)(nil)
			if st.group > 0 {
				det = detectAgent(st.group, st.dir)
			}
			// A pane whose agent the monitor has already seen is stopped
			// even if this look missed it: leaving replaces the pane anyway,
			// and the checkout cannot go while a program still writes in it.
			if det != nil || st.running {
				if st.pane.ID == p.ID {
					pStopped = true
				}
				if !stopAgentGroup(st.group) {
					w.onMain(func() {
						if w.paneByID(p.ID) != p {
							return
						}
						p.worktreeBusy = ""
						w.flash(locales.WorktreeAgentStuck())
						w.invalidate()
					})
					return
				}
			}
		}
		// The agent is stopped, so this is the state leaving would discard.
		clean, _ := worktreeIsClean(wt)
		ahead, _ := commitsAhead(wt)
		w.onMain(func() {
			if w.paneByID(p.ID) != p {
				return
			}
			p.worktreeBusy = ""
			// The agent's process is gone now. Forgetting it here lets the
			// pane restart either way, without waiting for the monitor.
			if p.agent != nil {
				p.applyAgent(nil)
			}
			// A clean checkout can gain work while its agent is stopped. Ask
			// about that work rather than throw it away unasked.
			if !confirmed && (!clean || ahead > 0) {
				w.askLeaveWorktree(p, wt, clean, ahead)
				return
			}
			message := locales.WorktreeLeft()
			if pStopped && len(resume) == 0 {
				message = locales.WorktreeLeftAgentStopped()
			}
			if !w.restartPaneInDir(p, dir, nil, resume, message) {
				w.invalidate()
				return
			}
			w.worktreesScanned = false
			// Splits and background panes in the checkout would be left
			// with a deleted folder; close them with it.
			for _, other := range others {
				if other.ID == p.ID {
					continue
				}
				w.closeWorktreePane(other)
			}
			wt.Restore = append([]string(nil), restore...)
			go func() {
				err := removeWorktreeKeeping(wt, ahead > 0)
				if err == nil {
					// The merged or abandoned branch is gone from the disk;
					// the project's own checkout goes back to the branch it
					// was branched from.
					returnToBase(wt)
				}
				w.onMain(func() {
					w.worktreesScanned = false
					w.invalidateSettings()
					if err != nil {
						w.flash(locales.WorktreeError(err.Error()))
						return
					}
					delete(w.worktreeRestores, filepath.Clean(wt.Path))
					w.scheduleSave()
					// A branch with unmerged commits is kept. Record it so
					// the Worktrees page can show and clear it, rather than
					// leaving it only in git.
					if ahead > 0 {
						w.keepLeftBranch(wt, dir)
					}
				})
			}()
			w.invalidate()
			w.scheduleSave()
		})
	}()
}

// worktreeActionChip draws the pane header's worktree control as one chip
// split in two: the label runs action on the left, a chevron on the right
// opens the worktree menu, where leaving the checkout sits. Leaving is
// rare, so it shares the chip instead of holding a button of its own, and
// while it runs the whole chip becomes the spinner. bg is the chip's fill,
// style.Transparent for the quiet chip that tints as the pointer crosses it,
// and fg colours its label and chevron.
func (w *workspace) worktreeActionChip(tk tokens, p *pane, bg, fg style.Color,
	hint string, action func(), label func()) {
	quiet := bg == style.Transparent
	group := ui.Row().Style(style.Height(22), style.Radius(headerRadius), style.Align(style.Center), style.Justify(style.Center), style.BorderWidth(1), style.BorderColor(style.Transparent))
	if quiet {
		// The quiet chip is a raised tag of its own, as leaf's chips are,
		// rather than a surface that only appears under the pointer: the
		// header always says where the checkout is.
		group = badge(group, tk, false)
	} else {
		// The merge chip's fill is its status: green can merge, amber is
		// still checking, red is blocked. Easing the fill lets a check
		// finishing turn the button rather than swap it.
		group = group.Style(style.Background(bg),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
	}
	// Leaving is the chip's own work, not the menu's: the label and the
	// chevron give way to the spinner in the middle, so the wait reads the
	// same on every chip that carries the menu instead of sitting in the
	// chevron's narrow half.
	if p.worktreeBusy == worktreeBusyLeave {
		group.Style(style.Padding(0, 7, 0, 7)).Tooltip(locales.WorktreeLeaving()).
			Children(func() { worktreeSpinner(tk, locales.WorktreeLeaving()) })
		return
	}
	group.Children(func() {
		// A checkout gexi only found has no Leave menu: the chip is one
		// press, so it takes the whole pill.
		detected := p.Worktree != nil && p.Worktree.Detected
		main := ui.Row().Style(style.Height(22), style.Padding(0, 6, 0, 8), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Tooltip(hint).OnClick(action)
		if detected {
			main = main.Style(style.Padding(0, 8, 0, 8), style.Radius(headerRadius))
		} else {
			main = main.Style(style.Radius(headerRadius))
		}
		main.Children(label)
		if detected {
			return
		}
		// The rule separates the two presses: each half does its own
		// thing, and the chip still reads as one control.
		rule := tk.Control
		if !quiet {
			rule = fg.Alpha(0.28)
		}
		ui.Box().Style(style.Width(1), style.Height(12), style.Background(rule))
		chevron := fg
		if quiet {
			// The chevron is a secondary press: it stays quieter than
			// the label it follows.
			chevron = tk.MutedForeground
		}
		w.worktreeMenuSegment(tk, p, chevron)
	})
}

// worktreeMenuSegment is the chevron half of worktreeActionChip.
func (w *workspace) worktreeMenuSegment(tk tokens, p *pane, fg style.Color) {
	seg := ui.Row().Style(style.Width(18), style.Height(22), style.Radius(headerRadius), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Tooltip(locales.WorktreeLeaveHint())
	wt := p.Worktree
	seg.PopoverMenuButton(func(m *ui.Menu) {
		// Renaming after a pull request exists would detach the branch from
		// its PR, so it is only offered while the branch is still local.
		m.Item(locales.WorktreeRename()).
			Disabled(wt == nil || wt.busy != "" || wt.PR != 0 || wt.State == worktreeMerged).
			OnClick(func() { w.promptRenameBranch(p) })
		m.Separator()
		m.Item(locales.WorktreeLeave()).Disabled(wt == nil || wt.busy != "").
			OnClick(func() { w.promptLeaveWorktree(p) })
	}, ui.PopoverMenuButtonOptions{
		Panel: menuPanelStyle(tk),
		Item:  menuItemStyle(),
	}).Children(func() {
		if src := iconSource("chevron-down", colorHex(fg)); src != nil {
			// The glyph sits inside the button: the press has to reach
			// the segment so its menu opens.
			imageOf(src).Style(style.Width(10), style.Height(10)).IgnoreInput(true)
		}
	})
}

// keepClosedWorktree leaves a pane's checkout on disk when its panel closes.
// Closing is not deleting: Settings › Worktrees lists the checkout, where it
// can be opened again, and Clean up is the one action that removes unused
// ones. Nothing is silently thrown away by a mistyped ⌘W.
func (w *workspace) keepClosedWorktree(p *pane) {
	wt := p.Worktree
	// A checkout gexi only found belongs to the user, not to this pane.
	if wt == nil || wt.Detected {
		return
	}
	// Remember how the pane was opened: Open in the Worktrees page should
	// resume its agent, not start a bare shell.
	if w.worktreeRestores == nil {
		w.worktreeRestores = map[string][]string{}
	}
	w.worktreeRestores[filepath.Clean(wt.Path)] = append([]string(nil), p.savedCommand()...)
	stopPRTimer(wt)
	w.scheduleSave()
	w.flash(locales.WorktreeKeptClose(wt.Path))
}

// cleanupOrphanWorktrees removes checkouts under the app's worktree folder
// that no pane uses and that have nothing to lose. It runs only from the
// Worktrees page, since closing a panel keeps its checkout.
func (w *workspace) cleanupOrphanWorktrees() {
	referenced := map[string]bool{}
	for _, p := range w.livePanes() {
		if p.Worktree != nil {
			referenced[filepath.Clean(p.Worktree.Path)] = true
		}
	}
	// A split pane inside a checkout has no worktree of its own; its folder
	// still marks the checkout as used.
	used := func(path string) bool {
		for _, p := range w.livePanes() {
			for _, dir := range []string{p.dir(), p.initialDir} {
				if dir == path || strings.HasPrefix(dir, path+string(os.PathSeparator)) {
					return true
				}
			}
		}
		return false
	}
	root := worktreesRoot()
	repos, err := os.ReadDir(root)
	if err != nil {
		w.flash(locales.WorktreeCleanupNothing())
		return
	}
	var candidates []string
	for _, repo := range repos {
		if !repo.IsDir() {
			continue
		}
		names, err := os.ReadDir(filepath.Join(root, repo.Name()))
		if err != nil {
			continue
		}
		for _, name := range names {
			if !name.IsDir() {
				continue
			}
			path := filepath.Join(root, repo.Name(), name.Name())
			if referenced[filepath.Clean(path)] || used(path) {
				continue
			}
			candidates = append(candidates, path)
		}
	}
	roots := w.worktreeRoots()
	go func() {
		// A checkout deleted outside gexi leaves git's own worktree record
		// behind; prune it before looking at what is on disk.
		w.pruneWorktrees(roots)
		removed := 0
		var removedPaths []string
		for _, path := range candidates {
			if orphanWorktreeSafe(path) && removeOrphanWorktree(path) == nil {
				removed++
				removedPaths = append(removedPaths, path)
			}
		}
		w.onMain(func() {
			for _, path := range removedPaths {
				delete(w.worktreeRestores, filepath.Clean(path))
			}
			w.worktreesScanned = false
			w.invalidateSettings()
			switch {
			case removed > 0:
				w.flash(locales.WorktreeCleanupDone(strconv.Itoa(removed)))
			default:
				w.flash(locales.WorktreeCleanupNothing())
			}
		})
	}()
}

// worktreeRepoRoot is the main checkout of the repository a worktree belongs
// to, found through the shared git directory.
func worktreeRepoRoot(path string) (string, bool) {
	out, err := worktreeGit(path, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", false
	}
	common := strings.TrimSpace(out)
	if common == "" {
		return "", false
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(path, common)
	}
	root := filepath.Dir(filepath.Clean(common))
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", false
	}
	return root, true
}

// detectWorktreeAt reports the linked git worktree a folder belongs to. The
// repository's main checkout is not one: W still makes a worktree from it.
// A pane that was opened or moved into a worktree this way is shown its pull
// request instead of another W.
func detectWorktreeAt(dir string) (*paneWorktree, bool) {
	top, ok := gitTopLevel(dir)
	if !ok {
		return nil, false
	}
	root, ok := worktreeRepoRoot(top)
	if !ok || sameDir(root, top) {
		return nil, false
	}
	branch := currentBranch(top)
	if branch == "" {
		return nil, false
	}
	base := detectBaseBranch(root)
	if base == "" {
		return nil, false
	}
	return &paneWorktree{
		Root:     root,
		Path:     top,
		Branch:   branch,
		Base:     base,
		Detected: true,
	}, true
}

// orphanWorktreeSafe reports a checkout with no session that has nothing to
// lose: clean, and no commits ahead of its base branch.
func orphanWorktreeSafe(path string) bool {
	out, err := worktreeGit(path, "status", "--porcelain")
	if err != nil || strings.TrimSpace(out) != "" {
		return false
	}
	root, ok := worktreeRepoRoot(path)
	if !ok {
		return false
	}
	base := detectBaseBranch(root)
	if base == "" {
		return false
	}
	ahead, err := commitsAhead(&paneWorktree{Path: path, Base: base})
	return err == nil && ahead == 0
}

func removeOrphanWorktree(path string) error {
	root, ok := worktreeRepoRoot(path)
	if !ok {
		return errors.New("not a worktree")
	}
	branch := currentBranch(path)
	if err := removeWorktreeCheckout(&paneWorktree{Root: root, Path: path, Branch: branch}); err != nil {
		return err
	}
	if branch != "" {
		_, _ = worktreeGit(root, "branch", "-D", branch)
	}
	_ = os.Remove(filepath.Dir(path))
	return nil
}

// worktreeCarriedContext is the one-time note that tells the agent its working
// tree already holds changes carried from the project. Claude Code adds a
// UserPromptSubmit hook's stdout to the prompt, so this reaches the model with
// the first request. Perch has no hook to answer, so it reads the note from a
// rule file instead; see writePerchWorktreeRule.
func (w *workspace) worktreeCarriedContext(p *pane) string {
	wt := p.Worktree
	if wt == nil {
		return ""
	}
	note := worktreeCarriedNote(wt)
	if note == "" {
		return ""
	}
	// The note is one-shot: it is delivered once, whichever channel the agent
	// has.
	wt.Carried = ""
	w.scheduleSave()
	return note
}

// worktreeCarriedNote is the text both channels carry: the hook's stdout for
// Claude Code, and the rule file for Perch. Keeping one string means the two
// agents are told the same thing.
func worktreeCarriedNote(wt *paneWorktree) string {
	if wt == nil || wt.Carried == "" {
		return ""
	}
	return fmt.Sprintf(
		"gexi workspace: the uncommitted changes that were in %s moved into this worktree "+
			"before this session started, so the project folder is clean and the work is here.",
		wt.Carried)
}

// seedPerchWorktreeRule writes the carried-changes note where Perch will read
// it. It runs when a pane restarts in a fresh checkout, before Perch has
// started, so the note is already in place for the first turn.
func seedPerchWorktreeRule(wt *paneWorktree) {
	if wt == nil {
		return
	}
	_ = writePerchWorktreeRule(wt, worktreeCarriedNote(wt))
}

// perchRuleName is the rule file gexi writes into a worktree for Perch to
// read. It is named for gexi so a later run can replace exactly its own file.
const perchRuleName = "gexi-worktree.md"

// writePerchWorktreeRule hands Perch the note Claude Code gets through a
// hook. Perch loads .perch/rules/*.md as project instructions before the
// first turn, so a rule file is the one channel that reaches the model
// without a hook. The file is written into the checkout's .git/info/exclude
// so it never shows up as a change of its own.
func writePerchWorktreeRule(wt *paneWorktree, note string) error {
	if wt == nil || wt.Path == "" {
		return nil
	}
	dir := filepath.Join(wt.Path, ".perch", "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, perchRuleName)
	if strings.TrimSpace(note) == "" {
		_ = os.Remove(path)
		return nil
	}
	body := "# gexi worktree\n\n" + strings.TrimSpace(note) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return err
	}
	excludePerchRule(wt.Path)
	return nil
}

// excludePerchRule keeps gexi's own rule file out of the checkout's changes,
// so the note never becomes part of a commit or a diff the user reviews.
func excludePerchRule(worktreePath string) {
	root, ok := worktreeRepoRoot(worktreePath)
	if !ok {
		return
	}
	// A worktree's own exclude file lives under the common git dir.
	out, err := worktreeGit(worktreePath, "rev-parse", "--git-common-dir")
	if err != nil {
		return
	}
	common := strings.TrimSpace(out)
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	path := filepath.Join(common, "info", "exclude")
	entry := ".perch/rules/" + perchRuleName
	current, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(current), "\n") {
		if strings.TrimSpace(line) == entry {
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	body := string(current)
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	_ = os.WriteFile(path, []byte(body+entry+"\n"), 0o644)
}

// worktreeSlot names the pane header's worktree control across the forms it
// takes: worktree, creating, PR, Merge, Archive, and the gone checkout. A
// new form gets its own node key so the old one can leave and the new enter;
// Match lets the two cross over in the same place instead of the wider or
// narrower form snapping in under the pointer.
type worktreeSlot struct{ pane string }

// paneWorktreeButton is the worktree control in the pane header. It makes a
// worktree for the pane; once it has one, the same slot shows PR / Merge
// instead.
func (w *workspace) paneWorktreeButton(tk tokens, p *pane) {
	// The W button makes a checkout for the pull request that follows it. A
	// repository gexi has no pull requests on keeps the button off. A pane
	// already in a checkout keeps its chip, so it can still leave.
	ui.Show(func() bool {
		w.revision().Get()
		return p.Worktree != nil || w.canPR(p.dir())
	}, func() {
		slot := ui.Row().Key("worktree-slot:"+p.ID).Style(
			// The control rises into the header and settles away from it as
			// the work gives it a checkout or takes it back.
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: chipMotion, Ease: ui.EaseOut},
				Pose:      true,
				Opacity:   true,
				Match:     worktreeSlot{p.ID},
			}),
			style.Enter(style.Opacity(0), style.Y(2)),
			style.Exit(style.Opacity(0), style.Y(-2)),
		)
		slot.Children(func() {
			// The control is one form while the pane has no checkout, and
			// another once it has: W, a wait, the branch, PR, Merge,
			// Archive. A form is made as the pane reaches it, and takes its
			// place in the same slot.
			ui.DynamicOn(func() string {
				w.revision().Get()
				return w.worktreeChipKey(p)
			}, func(string) {
				w.paneWorktreeForm(tk, p)
			})
		})
	})
}

// worktreeChipKey is everything the header control shows: the form it is in
// and the words in it, so it is made again as either changes and left alone
// while both stay as they are.
func (w *workspace) worktreeChipKey(p *pane) string {
	key := w.worktreeChipForm(p)
	if p.Worktree == nil {
		return key
	}
	return key + "|" + p.Worktree.Branch + "|" + strconv.Itoa(p.Worktree.PR)
}

// worktreeChipForm is which of the header control's forms the pane is in.
// The busy operations come first: while a pull request is opening or a merge
// is running, that is what the chip says, not the state it is working on.
func (w *workspace) worktreeChipForm(p *pane) string {
	if p.Worktree == nil {
		if p.worktreeBusy != "" {
			return "creating"
		}
		return "none"
	}
	wt := p.Worktree
	if !worktreeCheckoutExists(wt) {
		return "gone"
	}
	if p.worktreeBusy == worktreeBusyLeave {
		return "leave"
	}
	if wt.busy != "" {
		return "busy:" + wt.busy
	}
	if !w.canPR(wt.Path) {
		return "local"
	}
	if wt.State == worktreeMerged {
		if wt.Detected {
			return "detected"
		}
		return "archive"
	}
	if wt.PR == 0 {
		return "pr"
	}
	return "pr:" + wt.State
}

// paneWorktreeForm is one form of the header control, made as the pane reaches
// it (worktreeChipKey).
func (w *workspace) paneWorktreeForm(tk tokens, p *pane) {
	if p.Worktree == nil {
		// WD, not the whole word: the control sits in a row of icons and
		// tags, and two letters keep it the width of the ones beside it.
		label := "WD"
		action := func() { w.createPaneWorktree(p) }
		hint := locales.WorktreeCreateHint()
		busy := ""
		if p.worktreeBusy != "" {
			busy = locales.WorktreeCreating()
			action = func() {}
		}
		el := ui.Row().Style(style.Height(chipHeight), style.Padding(0, chipPadX), style.Radius(chipRadius), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Tooltip(hint)
		el = badge(el, tk, false)
		el.OnClick(action).Children(func() {
			if busy != "" {
				worktreeSpinner(tk, busy)
				return
			}
			ui.Text(label).Style(style.FontSize(chipFont), style.FontWeight(600), style.TextColor(tk.Foreground)).OnClick(action)
		})
		return
	}
	w.worktreeButtonView(tk, p)
}

// worktreeButtonView is the PR control in the pane header, left of the pane
// actions. The first press opens a pull request. Once one exists, PR opens
// the page and a separate Merge button appears; Merge is muted while GitHub
// would not merge it, and otherwise merges on the press. After the merge it
// becomes Archive, which clears the pane and its checkout away. Each form
// carries the worktree menu on its right, where leaving the checkout sits.
func (w *workspace) worktreeButtonView(tk tokens, p *pane) {
	wt := p.Worktree
	// The checkout can be deleted while gexi runs. There is no git work to
	// offer then, only a way to clear the binding and find the worktree page.
	if !worktreeCheckoutExists(wt) {
		action := func() { w.dropGoneWorktree(p) }
		el := ui.Row().Style(style.Height(chipHeight), style.Padding(0, chipPadX), style.Radius(chipRadius), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Tooltip(locales.WorktreeGoneHint())
		el = badge(el, tk, false)
		el.OnClick(action).Children(func() {
			ui.Text(locales.WorktreeGone()).Style(style.FontSize(chipFont), style.FontWeight(600), style.TextColor(tk.MutedForeground)).OnClick(action)
		})
		return
	}
	if busy := worktreeBusyLabel(wt); busy != "" {
		// The wait says what it is doing in words, rather than a spinner
		// sitting beside them: the label is the button's own and reads as
		// one control while it works. Archiving runs while the checkout is
		// already merged, so this comes before the Archive form.
		worktreeChip(tk).OnClick(func() {}).
			Tooltip(busy).Children(func() {
			ui.Text(busy).Style(style.FontSize(chipFont), style.FontWeight(600), style.TextColor(tk.Foreground), style.SingleLine(true))
		})
		return
	}
	if !w.canPR(wt.Path) {
		// There is no pull request to open, so the chip is the checkout
		// itself: its branch, and the menu that renames or leaves it. The
		// branch's own press shows the folder, which is where the work is.
		w.worktreeActionChip(tk, p, style.Transparent, tk.Foreground, wt.Path,
			func() { openPath(wt.Path) }, func() {
				ui.Text(wt.Branch).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(tk.Foreground), style.SingleLine(true))
			})
		return
	}
	if wt.State == worktreeMerged {
		if wt.Detected {
			// gexi does not own this checkout, so there is nothing to
			// archive; the merged pull request itself stays reachable.
			w.pullRequestChip(tk, p, true)
			return
		}
		action := func() { w.archiveMergedWorktree(p) }
		w.worktreeActionChip(tk, p, style.Transparent, tk.Foreground,
			locales.WorktreeArchiveHint(), action, func() {
				ui.Text(locales.WorktreeArchive()).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(tk.Foreground)).OnClick(action)
			})
		return
	}
	if wt.PR == 0 {
		action := func() { w.createPullRequest(p) }
		w.worktreeActionChip(tk, p, style.Transparent, tk.Foreground,
			wt.Branch+" → "+wt.Base, action, func() {
				ui.Text(locales.WorktreePR()).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(tk.Foreground)).OnClick(action)
			})
		return
	}
	// The menu sits on the chip farthest right: Merge while it shows, the
	// pull request itself otherwise. What the pull request's own means — the
	// checks, the review, whether GitHub would merge it — changes while the
	// chip says it, so the chips are read as the app has it now.
	w.live(func() {
		wt := p.Worktree
		if wt == nil {
			return
		}
		w.pullRequestChip(tk, p, wt.State != "open")
		if wt.State == "open" {
			w.mergeChip(tk, p)
		}
	})
}

func worktreeChip(tk tokens) ui.Element {
	el := ui.Row().Style(style.Height(chipHeight), style.Padding(0, chipPadX), style.Radius(chipRadius), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer))
	return badge(el, tk, false)
}

func worktreeBusyLabel(wt *paneWorktree) string {
	if wt == nil {
		return ""
	}
	return worktreeBusyLabelOf(wt.busy)
}

func worktreeBusyLabelOf(busy string) string {
	switch busy {
	case worktreeBusyPR:
		return locales.WorktreePROpening()
	case worktreeBusyCheck:
		return locales.WorktreeCheckingPR()
	case worktreeBusyMerge:
		return locales.WorktreeMerging()
	case worktreeBusyResolve:
		return locales.WorktreeResolving()
	case worktreeBusyArchive:
		return locales.WorktreeArchiving()
	}
	return ""
}

// pullRequestChip shows the number and opens the page, as Conductor's #8376 ↗.
// onItsOwn says no Merge button follows it, so the chip carries the
// worktree menu itself.
func (w *workspace) pullRequestChip(tk tokens, p *pane, onItsOwn bool) {
	wt := p.Worktree
	action := func() {
		w.refreshWorktree(p)
		if wt.URL != "" {
			openPath(wt.URL)
		}
	}
	content := func() {
		ui.Text("#"+strconv.Itoa(wt.PR)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(tk.Foreground)).OnClick(action)
		ui.Text("↗").Style(style.FontSize(10), style.TextColor(tk.MutedForeground)).OnClick(action)
	}
	if onItsOwn {
		w.worktreeActionChip(tk, p, style.Transparent, tk.Foreground,
			prStatusHint(wt), action, content)
		return
	}
	worktreeChip(tk).Tooltip(prStatusHint(wt)).OnClick(action).Children(content)
}

// mergeStatus is the short label Conductor puts beside the pull request:
// ready, or the first thing standing in the way.
func (w *workspace) mergeStatus(wt *paneWorktree) (label string, ready, danger bool) {
	return w.mergeStatusOf(wt.status())
}

func (w *workspace) mergeStatusOf(s worktreeStatus) (label string, ready, danger bool) {
	switch s.State {
	case "merged":
		return locales.WorktreeMerged(), false, false
	case "closed":
		return locales.WorktreeStatusClosed(), false, false
	}
	switch {
	case strings.EqualFold(s.MergeState, "BEHIND"):
		return locales.WorktreeStatusBehind(), false, false
	case mergeConflicting(s.Mergeable, s.MergeState):
		return locales.WorktreeStatusConflicts(), false, true
	case strings.EqualFold(s.Review, "CHANGES_REQUESTED"):
		return locales.WorktreeStatusChanges(), false, true
	case strings.EqualFold(s.Review, "REVIEW_REQUIRED"):
		return locales.WorktreeStatusReview(), false, false
	case s.Checks == "failing":
		return locales.WorktreeStatusChecks(), false, true
	case s.Checks == "pending":
		return locales.WorktreeStatusChecksPending(), false, false
	case s.Checks == "":
		return locales.WorktreeStatusChecking(), false, false
	}
	switch strings.ToUpper(s.Mergeable) {
	case "", "UNKNOWN":
		return locales.WorktreeStatusChecking(), false, false
	}
	if strings.EqualFold(s.MergeState, "BLOCKED") {
		return locales.WorktreeStatusBlocked(), false, false
	}
	return locales.WorktreeStatusReady(), true, false
}

// mergeChip is Conductor's filled Merge button: it merges on the press, and
// stays disabled while GitHub would refuse the merge. A press refreshes the
// status first, so a check that finished since the last look still lets it
// through, and one that started failing is said in a flash instead.
func (w *workspace) mergeChip(tk tokens, p *pane) {
	wt := p.Worktree
	label, ready, danger := w.mergeStatus(wt)
	// The button's colour is the status: green can merge, amber is still
	// checking, red is blocked. No separate dot or label is needed.
	bg := tk.Waiting
	if ready {
		bg = tk.Working
	} else if danger {
		bg = tk.Danger
	}
	fg := tk.Background
	blocker := w.mergeBlocker(wt)
	hint := label
	if blocker != "" {
		hint = locales.WorktreeMergeBlocked(blocker)
		if mergeConflicts(wt) && canResolveConflicts(p) {
			hint = locales.WorktreeResolveConflicts(p.agent.Kind.name())
		}
	}
	action := func() { w.requestMerge(p) }
	w.worktreeActionChip(tk, p, bg, fg, hint, action, func() {
		ui.Text(locales.WorktreeMerge()).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg)).OnClick(action)
	})
}

func prStatusHint(wt *paneWorktree) string {
	parts := []string{}
	if wt.checks != "" {
		parts = append(parts, "checks: "+wt.checks)
	}
	if wt.review != "" {
		parts = append(parts, "review: "+strings.ToLower(wt.review))
	}
	if wt.mergeable != "" {
		parts = append(parts, "mergeable: "+strings.ToLower(wt.mergeable))
	}
	if wt.mergeState != "" {
		parts = append(parts, "state: "+strings.ToLower(wt.mergeState))
	}
	hint := strings.Join(parts, " · ")
	if hint == "" {
		hint = wt.Branch + " → " + wt.Base
	}
	if wt.URL != "" {
		hint = wt.URL + "\n" + hint
	}
	return hint
}

// worktreeSpinner is a header button at work: loading.dev's morphing square
// where the label was, so the wait reads as work rather than a truncated
// word. label names the operation for assistive technology.
func worktreeSpinner(tk tokens, label string) {
	loading.Morph(loading.Options{Size: 12, Color: tk.MutedForeground}).Label(label)
}

// worktreeStepLabel names one stage in the user's language.
func worktreeStepLabel(p *pane, step worktreeStep) string {
	base, agent := "", ""
	if p.Worktree != nil {
		base = p.Worktree.Base
	}
	if p.agent != nil {
		agent = p.agent.Kind.name()
	}
	switch step {
	case stepCommit:
		return locales.WorktreeStepCommit()
	case stepWritePR:
		return locales.WorktreeStepWritePR()
	case stepPush:
		return locales.WorktreeStepPush()
	case stepCreatePR:
		return locales.WorktreeStepCreatePR()
	case stepReadPR:
		return locales.WorktreeStepReadPR()
	case stepCheckPR:
		return locales.WorktreeStepCheckPR()
	case stepFetchBase:
		return locales.WorktreeStepFetchBase(base)
	case stepMergeBase:
		return locales.WorktreeStepMergeBase(base)
	case stepResolveConflicts:
		return locales.WorktreeStepResolveConflicts(agent)
	case stepPushResolution:
		return locales.WorktreeStepPushResolution()
	case stepWaitMergeable:
		return locales.WorktreeStepWaitMergeable()
	case stepMergePR:
		return locales.WorktreeStepMergePR()
	case stepSyncBase:
		return locales.WorktreeStepSyncBase(base)
	}
	return ""
}
