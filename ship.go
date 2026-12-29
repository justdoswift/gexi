package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The publish button is the one control for a pane's GitHub worktree. Opening
// a GitHub project makes the checkout automatically; the button commits what
// is pending, pushes the branch, opens a pull request and merges it into the
// base branch. When there is nothing left to publish it turns grey and stays
// that way until new work lands.

const worktreeBusyPublish = "publish"

// autoShipApplies reports whether a new session opened at dir may get its
// own checkout: the project's own folder, not another Mac's and not a folder
// picked elsewhere. Only this cheap local check runs on the UI thread; the
// git inspection and the checkout happen in startAutoShipWorktree.
func autoShipApplies(pr *project, dir string) bool {
	if pr == nil || pr.remote != nil || dir == "" {
		return false
	}
	return sameDir(dir, pr.Dir)
}

// shipWorktreeCreate is createShipWorktree, swapped in tests that need to
// hold the background git work open while they check the pane is already up.
var shipWorktreeCreate = createShipWorktree

// startAutoShipWorktree makes the GitHub checkout for a new session off the
// UI thread. The pane is already on screen with its program held; once git
// answers, the pane moves into the new checkout (or starts where it was when
// the project has none). A pane closed meanwhile takes its fresh checkout
// with it. Main thread starts it; the callback lands back on the main thread.
func (w *workspace) startAutoShipWorktree(p *pane, dir string) {
	go func() {
		wt, err := shipWorktreeCreate(dir)
		apply := func() {
			if w.quitting || p.closing || w.paneByID(p.ID) != p || !p.worktreePending.Load() {
				if wt != nil {
					go func() { _ = removeWorktree(wt) }()
				}
				return
			}
			if err == nil && wt != nil {
				p.Worktree = wt
				p.initialDir = wt.Path
				w.worktreesScanned = false
			}
			p.worktreePending.Store(false)
			if p.sweet == nil {
				w.wakePane(p)
			}
			// The pane view holds the spinner in place of the program until
			// this check lands: it is built with the split tree, so only a
			// layout change takes the spinner down and draws the pane.
			w.invalidateLayout()
			w.scheduleSave()
			if p.Worktree != nil {
				w.refreshGit()
			}
		}
		if w.win == nil {
			apply()
			return
		}
		w.onMain(apply)
	}()
}

// createShipWorktree makes the branch and folder for a GitHub repository
// without touching the network. It returns nil, nil when the folder is not a
// GitHub repository root.
func createShipWorktree(projectDir string) (*paneWorktree, error) {
	worktreeCreateMu.Lock()
	defer worktreeCreateMu.Unlock()
	root, ok := gitTopLevel(projectDir)
	if !ok || !sameDir(root, projectDir) {
		return nil, nil
	}
	if !isGitHubRemote(root) {
		return nil, nil
	}
	base := detectBaseBranch(root)
	if base == "" {
		return nil, nil
	}
	// Branch from the local origin ref when there is one; fetching waits for
	// the network and must not hold a new session from opening.
	start := base
	if _, err := worktreeGit(root, "rev-parse", "--verify", "--quiet", "origin/"+base); err == nil {
		start = "origin/" + base
	}
	name := uniqueWorktreeName(root)
	path := filepath.Join(worktreesRoot(), worktreeRepoName(root), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// --no-track keeps the branch from pushing to the base it started from.
	if _, err := worktreeGit(root, "worktree", "add", "--no-track", "-b", name, path, start); err != nil {
		return nil, err
	}
	wt := &paneWorktree{
		Root:   root,
		Path:   path,
		Branch: name,
		Base:   base,
		GitHub: true,
	}
	if head, err := worktreeGit(path, "rev-parse", "HEAD"); err == nil {
		wt.shipHead = strings.TrimSpace(head)
	}
	wt.shipKnown = true
	return wt, nil
}

// isGitHubRemote limits automatic checkouts and the publish button to
// github.com itself, as the user asked.
func isGitHubRemote(dir string) bool {
	out, err := worktreeGit(dir, "remote", "get-url", "origin")
	if err != nil {
		return false
	}
	return gitRemoteHost(out) == "github.com"
}

// shipPublishable reports whether the publish button has something to do.
// A merged pull request stays disabled while the checkout sits at the commit
// that merged; new changes or commits after that turn it on again.
func shipPublishable(wt *paneWorktree) bool {
	if wt == nil {
		return false
	}
	if wt.State == "open" && wt.PR != 0 {
		return true
	}
	if wt.State == worktreeMerged {
		if wt.shipDirty {
			return true
		}
		if wt.MergedHead != "" && wt.shipHead != "" {
			return wt.shipHead != wt.MergedHead
		}
		return false
	}
	return wt.shipDirty || wt.shipAhead > 0
}

// shipForm names the button's form for its cross-fade transition.
func (w *workspace) shipForm(p *pane) string {
	wt := p.Worktree
	if wt == nil {
		return "none"
	}
	if wt.busy == worktreeBusyPublish {
		return "publishing"
	}
	if !worktreeCheckoutExists(wt) {
		return "gone"
	}
	if wt.State == worktreeMerged && !shipPublishable(wt) {
		return "published"
	}
	if shipPublishable(wt) {
		return "ready"
	}
	return "idle"
}

// shipButton draws the pane header's publish control, in place of the old
// WD / PR / Merge / Archive chips.
func (w *workspace) shipButton(tk tokens, p *pane) {
	wt := p.Worktree
	if wt == nil || wt.Detected || !wt.GitHub {
		return
	}
	busy := wt.busy == worktreeBusyPublish
	enabled := !busy && worktreeCheckoutExists(wt) && shipPublishable(wt)
	label := locales.ShipPublish()
	hint := locales.ShipPublishHint()
	textColor := tk.Foreground
	switch {
	case busy:
		label = locales.ShipPublishing()
	case !worktreeCheckoutExists(wt):
		hint = locales.WorktreeGoneHint()
		textColor = tk.MutedForeground
	case wt.State == worktreeMerged && !shipPublishable(wt):
		hint = locales.ShipPublishedHint()
		textColor = tk.MutedForeground
	case !shipPublishable(wt):
		hint = locales.ShipNothingHint()
		textColor = tk.MutedForeground
	}
	attrs := []s.Attr{s.Height(chipHeight), s.Padding(0, chipPadX), s.Radius(chipRadius), s.BorderWidth(1), s.BorderColor(s.Transparent), s.Align(s.Center), s.Justify(s.Center)}
	if enabled {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
	}
	el := ui.Row().Style(attrs...).Tooltip(hint)
	if enabled {
		el = badge(el, tk, false)
	}
	action := func() {}
	if enabled {
		action = func() { w.publishWorktree(p) }
	}
	el = el.OnClick(action)
	el.Children(func() {
		if busy {
			worktreeSpinner(tk, label)
			return
		}
		ui.Text(label).Style(s.FontSize(chipFont), s.FontWeight(600), s.TextColor(textColor), s.SingleLine(true))
	})
}

// publishWorktree runs the whole publish chain in the background: commit,
// push, open the pull request (or reuse its open one), merge it into base.
func (w *workspace) publishWorktree(p *pane) {
	wt := p.Worktree
	if wt == nil || wt.busy != "" || wt.Detected || !wt.GitHub ||
		!worktreeCheckoutExists(wt) || !shipPublishable(wt) || w.paneByID(p.ID) != p {
		return
	}
	wt.busy = worktreeBusyPublish
	w.invalidate()
	snap := *wt
	go func() {
		err := publishWorktreeRun(&snap)
		w.onMain(func() {
			if p.Worktree != wt {
				return
			}
			wt.Branch = snap.Branch
			wt.PR = snap.PR
			wt.URL = snap.URL
			wt.State = snap.State
			wt.MergedHead = snap.MergedHead
			if err == nil {
				if snap.MergedHead != "" {
					wt.shipHead = snap.MergedHead
				}
				wt.shipDirty = false
			}
			clearWorktreeBusy(wt)
			// Ask the monitor for a fresh status straight away.
			wt.shipChecked = time.Time{}
			wt.shipPRChecked = time.Time{}
			if err != nil {
				w.worktreeFailed(err)
			} else {
				w.flash(locales.ShipPublished())
			}
			w.invalidate()
			w.scheduleSave()
		})
	}()
}

// publishWorktreeRun does the git and gh work for one press. It keeps the
// pull request fields in wt as soon as the PR exists, so a merge that cannot
// finish yet leaves the button able to retry the merge.
func publishWorktreeRun(wt *paneWorktree) error {
	if !worktreeCheckoutExists(wt) {
		return errWorktreeGone
	}
	if ghBinary() == "" {
		return errGhMissing
	}
	branch := currentBranch(wt.Path)
	if branch == "" {
		branch = wt.Branch
	}
	if branch == "" {
		return fmt.Errorf("the checkout has no branch")
	}
	wt.Branch = branch

	// 1. Stage and commit whatever is pending.
	if _, err := worktreeGit(wt.Path, "add", "-A"); err != nil {
		return err
	}
	if out, err := worktreeGit(wt.Path, "status", "--porcelain"); err == nil && strings.TrimSpace(out) != "" {
		if _, err := worktreeGit(wt.Path, "commit", "-m", publishCommitMessage(wt, branch)); err != nil {
			return err
		}
	}

	// 2. Push the branch upstream.
	if _, err := worktreeGit(wt.Path, "push", "-u", "origin", branch); err != nil {
		return err
	}

	// 3. Find an open pull request, or open one.
	prNum, prURL := 0, ""
	if wt.State == "open" && wt.PR != 0 {
		prNum, prURL = wt.PR, wt.URL
	}
	if prNum == 0 {
		if n, u, ok := findOpenPR(wt.Path, branch); ok {
			prNum, prURL = n, u
		} else {
			title := publishPRTitle(wt, branch)
			out, err := ghOutput(wt.Path, "pr", "create",
				"--base", wt.Base, "--head", branch,
				"--title", title, "--body", "Created by Gexi.")
			if err != nil {
				// It may already have been opened a moment ago.
				if n, u, ok := findOpenPR(wt.Path, branch); ok {
					prNum, prURL = n, u
				} else {
					return err
				}
			} else {
				prNum, prURL = parsePRFromURL(out)
				if prNum == 0 {
					if n, u, ok := findOpenPR(wt.Path, branch); ok {
						prNum, prURL = n, u
					}
				}
			}
		}
	}
	if prNum == 0 {
		return fmt.Errorf("could not open a pull request")
	}
	wt.PR, wt.URL, wt.State = prNum, prURL, "open"

	// 4. Merge the pull request into the base branch.
	if _, err := mergeShipPR(wt.Path, prNum); err != nil {
		return err
	}
	wt.State = worktreeMerged
	if head, err := worktreeGit(wt.Path, "rev-parse", "HEAD"); err == nil {
		wt.MergedHead = strings.TrimSpace(head)
	}
	wt.shipDirty = false
	return nil
}

func publishCommitMessage(wt *paneWorktree, branch string) string {
	_ = wt
	return "Update " + branch
}

func publishPRTitle(wt *paneWorktree, branch string) string {
	if out, err := worktreeGit(wt.Path, "log", "-1", "--pretty=%s"); err == nil {
		if s := strings.TrimSpace(out); s != "" {
			return s
		}
	}
	return branch
}

// mergeShipPR merges the pull request, falling back to a squash merge when
// the repository does not allow merge commits.
func mergeShipPR(dir string, number int) (string, error) {
	out, err := ghOutput(dir, "pr", "merge", strconv.Itoa(number), "--merge")
	if err == nil {
		return out, nil
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "merge commits are not allowed") || strings.Contains(low, "squash") {
		if out2, err2 := ghOutput(dir, "pr", "merge", strconv.Itoa(number), "--squash"); err2 == nil {
			return out2, nil
		}
	}
	return "", err
}

func findOpenPR(dir, branch string) (int, string, bool) {
	out, err := ghOutput(dir, "pr", "list", "--head", branch, "--state", "open",
		"--json", "number,url", "--limit", "1")
	if err != nil {
		return 0, "", false
	}
	var rows []struct {
		Number int
		URL    string
	}
	if json.Unmarshal([]byte(out), &rows) != nil || len(rows) == 0 || rows[0].Number == 0 {
		return 0, "", false
	}
	return rows[0].Number, rows[0].URL, true
}

func parsePRFromURL(out string) (int, string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "/pull/") {
			continue
		}
		url := line
		if i := strings.Index(url, "http"); i > 0 {
			url = url[i:]
		}
		rest := url[strings.LastIndex(url, "/pull/")+len("/pull/"):]
		digits := ""
		for _, r := range rest {
			if r < '0' || r > '9' {
				break
			}
			digits += string(r)
		}
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			return n, url
		}
	}
	return 0, ""
}

// startShipMonitor keeps the publish button's state fresh: local git state
// every couple of seconds, and the pull request's state every fifteen.
func (w *workspace) startShipMonitor() {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			type localProbe struct {
				p           *pane
				wt          *paneWorktree
				branch      string
				checkGitHub bool
			}
			type prProbe struct {
				p      *pane
				wt     *paneWorktree
				branch string
			}
			var locals []localProbe
			var prs []prProbe
			now := time.Now()
			w.onMainQuiet(func() {
				if w.quitting {
					return
				}
				for _, p := range w.visiblePanes() {
					wt := p.Worktree
					if wt == nil || wt.Detected || wt.Path == "" {
						continue
					}
					if now.Sub(wt.shipChecked) >= 2*time.Second {
						wt.shipChecked = now
						locals = append(locals, localProbe{
							p: p, wt: wt, branch: wt.Branch,
							checkGitHub: !wt.GitHub && !wt.shipGitHubChecked,
						})
					}
					if wt.GitHub && now.Sub(wt.shipPRChecked) >= 15*time.Second {
						wt.shipPRChecked = now
						prs = append(prs, prProbe{p: p, wt: wt, branch: wt.Branch})
					}
				}
			})
			for _, lp := range locals {
				wt := lp.wt
				path, branch, base := wt.Path, lp.branch, wt.Base
				dirty, head, ahead, liveBranch, err := probeShipLocal(path, branch, base)
				github := wt.GitHub
				if lp.checkGitHub {
					github = isGitHubRemote(wt.Root)
				}
				w.onMain(func() {
					if w.quitting || lp.p.Worktree != wt {
						return
					}
					if lp.checkGitHub {
						wt.shipGitHubChecked = true
						if github != wt.GitHub {
							wt.GitHub = github
							w.scheduleSave()
						}
					}
					if err != nil {
						return
					}
					changed := wt.shipDirty != dirty || wt.shipAhead != ahead ||
						wt.shipHead != head || wt.shipKnown != true ||
						(liveBranch != "" && wt.Branch != liveBranch)
					wt.shipKnown = true
					wt.shipDirty, wt.shipAhead, wt.shipHead = dirty, ahead, head
					if liveBranch != "" {
						wt.Branch = liveBranch
					}
					if changed {
						w.invalidate()
					}
				})
			}
			if len(prs) > 0 {
				go func(probes []prProbe) {
					for _, pp := range probes {
						wt := pp.wt
						path, branch := wt.Path, pp.branch
						if branch == "" {
							branch = currentBranch(path)
						}
						info, err := lookupShipPR(path, branch)
						if err != nil || info.Number == 0 {
							continue
						}
						w.onMain(func() {
							if w.quitting || pp.p.Worktree != wt {
								return
							}
							// A merged PR whose head is behind the checkout is the
							// previous publish; new work is waiting for a fresh PR.
							if info.State == worktreeMerged && info.HeadRefOid != "" &&
								wt.shipHead != "" && info.HeadRefOid != wt.shipHead {
								return
							}
							applyPRStatus(wt, info)
							if info.State == worktreeMerged && wt.MergedHead == "" {
								if info.HeadRefOid != "" {
									wt.MergedHead = info.HeadRefOid
								} else if wt.shipHead != "" {
									wt.MergedHead = wt.shipHead
								}
							}
							w.invalidate()
							w.scheduleSave()
						})
					}
				}(prs)
			}
		}
	}()
}

func probeShipLocal(path, branch, base string) (dirty bool, head string, ahead int, liveBranch string, err error) {
	out, err := worktreeGit(path, "status", "--porcelain")
	if err != nil {
		return
	}
	dirty = strings.TrimSpace(out) != ""
	if h, herr := worktreeGit(path, "rev-parse", "HEAD"); herr == nil {
		head = strings.TrimSpace(h)
	}
	liveBranch = currentBranch(path)
	if liveBranch == "" {
		liveBranch = branch
	}
	if base != "" {
		if n, aerr := commitsAhead(&paneWorktree{Path: path, Base: base}); aerr == nil {
			ahead = n
		}
	}
	return
}

// lookupShipPR prefers an open pull request for the branch, else the latest
// one, so a merged page does not hide the next open pull request.
func lookupShipPR(dir, branch string) (prInfo, error) {
	if branch == "" {
		return prInfo{}, fmt.Errorf("no branch")
	}
	out, err := ghOutput(dir, "pr", "list", "--head", branch, "--state", "all", "--limit", "10",
		"--json", "number,url,state,mergeable,reviewDecision,mergeStateStatus,statusCheckRollup,headRefOid")
	if err != nil {
		return prInfo{}, err
	}
	var rows []struct {
		Number            int
		URL               string
		State             string
		Mergeable         string
		ReviewDecision    string
		MergeStateStatus  string
		HeadRefOid        string
		StatusCheckRollup []prCheck
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return prInfo{}, err
	}
	if len(rows) == 0 {
		return prInfo{}, nil
	}
	pick := rows[0]
	for _, r := range rows {
		if strings.EqualFold(r.State, "OPEN") {
			pick = r
			break
		}
	}
	return prInfo{
		Number:     pick.Number,
		URL:        pick.URL,
		State:      strings.ToLower(pick.State),
		Mergeable:  pick.Mergeable,
		Review:     pick.ReviewDecision,
		MergeState: pick.MergeStateStatus,
		Checks:     summarizeChecks(pick.StatusCheckRollup),
		HeadRefOid: pick.HeadRefOid,
	}, nil
}
