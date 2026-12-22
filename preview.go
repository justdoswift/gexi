package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// previewState is one session's single Open Artifacts preview pane: the
// daemon's Shell page inside a native web view. Opening another artifact
// switches this same pane rather than splitting again.
type previewState struct {
	web       *mygo.WebView
	page      *mygo.Page
	view      string // one-time view ticket for the Shell's daemon channel
	artifact  string // open-artifacts://artifact/<id>
	embedURL  string
	title     string
	ownerPane string // the Sweet App pane whose session owns the artifact
	places    map[string]string
	saved     string
	leaveLose bool
	err       string
	creating  bool
}

func (pv *previewState) titleText() string {
	if pv == nil {
		return "Preview"
	}
	if t := strings.TrimSpace(pv.title); t != "" {
		return t
	}
	return "Preview"
}

func (pv *previewState) close() {
	if pv == nil {
		return
	}
	if pv.web != nil {
		pv.web.Destroy()
	}
	pv.web = nil
	pv.page = nil
}

// previewOriginEntry is one entry of the daemon's embed.origins answer: an
// origin or a host pattern the Shell and its editors load from.
type previewOriginEntry struct {
	Kind    string `json:"kind"`
	Origin  string `json:"origin"`
	Pattern string `json:"pattern"`
	Type    string `json:"type"`
	Remote  bool   `json:"remote"`
}

// previewOriginsFromParams stores the origins the daemon allows pages to
// load. They change when types mount or unmount.
func (w *workspace) previewOriginsFromParams(p map[string]json.RawMessage) (any, error) {
	var entries []previewOriginEntry
	if raw, ok := p["entries"]; ok {
		_ = json.Unmarshal(raw, &entries)
	}
	if entries != nil {
		w.previewOrigins = entries
	}
	return map[string]any{"ok": true}, nil
}

func sameOrigin(origin string, u *url.URL) bool {
	o, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(o.Scheme, u.Scheme) && strings.EqualFold(o.Host, u.Host)
}

// matchOriginPattern matches a host wildcard pattern such as
// http://*.frame.localhost:4800 against a url.
func matchOriginPattern(pattern string, u *url.URL) bool {
	p, err := url.Parse(strings.TrimSuffix(pattern, "/"))
	if err != nil {
		return false
	}
	if !strings.EqualFold(p.Scheme, u.Scheme) {
		return false
	}
	hp := strings.ToLower(p.Host)
	h := strings.ToLower(u.Host)
	if strings.HasPrefix(hp, "*.") {
		suffix := hp[1:]
		return strings.HasSuffix(h, suffix) || h == hp[2:]
	}
	return hp == h
}

// previewURLAllowed reports whether a page may load url inside the preview.
// Only the origins the daemon listed are allowed; remote types are refused
// until the user agrees to them (they are not enabled here).
func (w *workspace) previewURLAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	for _, e := range w.previewOrigins {
		if e.Remote {
			continue
		}
		if e.Pattern != "" && matchOriginPattern(e.Pattern, u) {
			return true
		}
		if e.Origin != "" && sameOrigin(e.Origin, u) {
			return true
		}
	}
	return false
}

func (w *workspace) previewDark() bool {
	if w.appear.set {
		return w.appear.seen.Dark
	}
	return w.settings.Appearance == appearanceDark
}

func (w *workspace) previewBackground() string {
	hex := func(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	return fmt.Sprintf("light-dark(%s, %s)", hex(w.appearanceTokens(false).Background), hex(w.appearanceTokens(true).Background))
}

// previewOpenFromParams handles `preview.open` from the Sweet App Open
// Artifacts extension: show the artifact in this session's preview pane,
// splitting one beside the caller when there is none yet.
func (w *workspace) previewOpenFromParams(p map[string]json.RawMessage) (any, error) {
	embedURL := strings.TrimSpace(str(p, "embedUrl"))
	if embedURL == "" {
		return nil, fmt.Errorf("preview.open needs embedUrl")
	}
	if !w.previewURLAllowed(embedURL) {
		return nil, fmt.Errorf("preview.open: %s is not one of the daemon's embed origins", embedURL)
	}
	caller := w.paneByID(str(p, "pane"))
	var s *session
	if caller != nil {
		s = w.sessionOf(caller)
	}
	if s == nil {
		s = w.selected()
	}
	if s == nil {
		return nil, fmt.Errorf("preview.open: no session")
	}
	dir := ""
	if caller != nil {
		dir = caller.dir()
	}
	var target *pane
	if s.Root != nil {
		for _, q := range s.Root.panes() {
			if q.preview != nil {
				target = q
				break
			}
		}
	}
	created := false
	if target == nil {
		target = &pane{ID: newID(), openedAt: time.Now(), initialDir: dir, ws: w, conn: newPTYConn(), preview: &previewState{}}
		switch {
		case s.Root != nil && caller != nil && w.sessionOf(caller) == s:
			s.Root = s.Root.splittingSide(caller.ID, axisHorizontal, target, false)
		case s.Root != nil:
			s.Root = s.Root.splittingSide(s.Root.panes()[0].ID, axisHorizontal, target, false)
		default:
			s.Root = leaf(target)
		}
		created = true
		w.showPane(target)
		w.syncStageMirrors()
	}
	target.preview.ownerPane = str(p, "pane")
	w.showPreview(target, str(p, "url"), embedURL, str(p, "view"), str(p, "title"))
	if w.FocusedPane != target.ID {
		w.FocusedPane = target.ID
		w.focusReq = target.ID
	}
	w.setSelectedSession(s.ID)
	w.invalidate()
	w.scheduleSave()
	return map[string]any{"opened": true, "pane": target.ID, "created": created}, nil
}

// showPreview points the preview pane at an artifact, reusing its web view
// and switching the page when another artifact is opened in the same session.
func (w *workspace) showPreview(p *pane, artifact, embedURL, view, title string) {
	pv := p.preview
	if pv == nil {
		return
	}
	sameArtifact := pv.artifact == artifact && pv.artifact != ""
	pv.view = view
	pv.artifact = artifact
	pv.embedURL = embedURL
	if t := strings.TrimSpace(title); t != "" {
		pv.title = t
	} else if !sameArtifact {
		pv.title = ""
	}
	if pv.web != nil && pv.page != nil {
		pv.err = ""
		if err := pv.page.LoadURL(embedURL); err != nil {
			pv.err = err.Error()
		}
		return
	}
	if w.win == nil || pv.creating {
		return
	}
	pv.creating = true
	defer func() { pv.creating = false }()
	v, err := w.win.NewWebView(mygo.WebViewOptions{
		URL:             embedURL,
		BackgroundColor: w.previewBackground(),
		Page:            mygo.PageOptions{Untrusted: true},
	})
	if err != nil {
		pv.err = err.Error()
		return
	}
	pv.web, pv.page = v, v.Page()
	pv.err = ""
	page := pv.page
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if w.previewURLAllowed(e.URL) {
			return
		}
		e.PreventDefault()
		openInBrowser(e.URL)
	})
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		if err != nil {
			pv.err = "Can't show the preview: " + err.Description
		}
		w.invalidate()
	})
	page.OnDidFinishLoad(func() {
		pv.err = ""
		w.invalidate()
	})
}

func (w *workspace) previewView(c *ui.Context, tk tokens, p *pane) ui.Element {
	pv := p.preview
	if pv == nil {
		return ui.Box(c).Fill()
	}
	if pv.web != nil {
		return ui.WebView(c, pv.web).Fill()
	}
	msg := "Preview is loading…"
	if pv.err != "" {
		msg = pv.err
	}
	return ui.Column(c).Fill().Padding(16, 18).Children(func() {
		ui.Text(c, msg).FontSize(12).TextColor(tk.MutedForeground)
	})
}

func (w *workspace) previewPaneByView(view string) *pane {
	if view == "" {
		return nil
	}
	for _, pr := range w.allProjects() {
		for _, s := range pr.Sessions {
			if s.Root == nil {
				continue
			}
			for _, p := range s.Root.panes() {
				if p.preview != nil && p.preview.view == view {
					return p
				}
			}
		}
	}
	return nil
}

func eventString(ev map[string]any, key string) string {
	if v, ok := ev[key].(string); ok {
		return v
	}
	return ""
}

func eventBool(ev map[string]any, key string) bool {
	if v, ok := ev[key].(bool); ok {
		return v
	}
	return false
}

func (w *workspace) previewHostHello() map[string]any {
	scheme := "light"
	if w.previewDark() {
		scheme = "dark"
	}
	return map[string]any{
		"openArtifacts": "host_hello",
		"caps":          map[string]any{"sessions": true, "browser": true},
		"protocol":      1,
		"agentName":     "Sweet",
		"harness":       "sweet",
		"theme":         map[string]any{"scheme": scheme},
	}
}

// previewEventFromParams handles `preview.event`: one message the artifact
// page's Shell sent. It answers with host commands the extension forwards
// back to the Shell over daemon `shell.command`.
func (w *workspace) previewEventFromParams(p map[string]json.RawMessage) (any, error) {
	view := str(p, "view")
	target := w.previewPaneByView(view)
	if target == nil {
		return nil, fmt.Errorf("preview.event: no preview view")
	}
	pv := target.preview
	var ev map[string]any
	if raw, ok := p["event"]; ok {
		_ = json.Unmarshal(raw, &ev)
	}
	name := eventString(ev, "openArtifacts")
	if name == "" {
		name = eventString(ev, "openArtifact")
	}
	commands := []any{}
	add := func(cmd map[string]any) {
		commands = append(commands, map[string]any{"view": pv.view, "command": cmd})
	}
	switch name {
	case "shell_hello":
		add(w.previewHostHello())
	case "shell_ready":
		if h := pv.places[pv.artifact]; h != "" {
			add(map[string]any{"openArtifacts": "goto", "hash": h})
		}
	case "place":
		if art := eventString(ev, "artifact"); art != "" {
			if pv.places == nil {
				pv.places = map[string]string{}
			}
			pv.places[art] = eventString(ev, "hash")
		}
	case "saved":
		pv.saved = eventString(ev, "state")
		pv.leaveLose = eventBool(ev, "leaveLosesWork")
	case "open_external", "open_browser":
		if u := eventString(ev, "url"); isHTTPURL(u) {
			openInBrowser(u)
		}
	case "close":
		w.closePreviewFromShell(target)
	case "new_session":
		if owner := w.paneByID(pv.ownerPane); owner != nil && owner.sweet != nil {
			if prompt := strings.TrimSpace(eventString(ev, "prompt")); prompt != "" {
				owner.sweet.draft = prompt
			}
			w.focusPreviewOwner(owner)
		}
	case "open_session", "comment_summon":
		if owner := w.paneByID(pv.ownerPane); owner != nil {
			w.focusPreviewOwner(owner)
		}
	}
	return map[string]any{"commands": commands}, nil
}

// dropPreviewOnly closes preview panes left alone in s after a pane was
// removed: a preview has nothing to show without the session beside it.
func (w *workspace) dropPreviewOnly(s *session) {
	if s == nil || s.Root == nil {
		return
	}
	for {
		panes := s.Root.panes()
		allPreview := len(panes) > 0
		for _, q := range panes {
			if q.preview == nil {
				allPreview = false
				break
			}
		}
		if !allPreview {
			return
		}
		q := panes[0]
		q.close()
		w.removePaneFromLayout(q)
		if s.Root == nil {
			return
		}
	}
}

// focusPreviewOwner brings the Sweet App pane an artifact belongs to forward.
func (w *workspace) focusPreviewOwner(owner *pane) {
	if owner == nil {
		return
	}
	w.FocusedPane = owner.ID
	w.focusReq = owner.ID
	if s := w.sessionOf(owner); s != nil {
		w.setSelectedSession(s.ID)
	}
	w.invalidate()
	w.scheduleSave()
}

// closePreviewFromShell closes the preview after the Shell event has been
// answered. A page that says leaving loses work asks first.
func (w *workspace) closePreviewFromShell(p *pane) {
	time.AfterFunc(0, func() {
		w.onMain(func() {
			if w.paneByID(p.ID) != p || p.closing {
				return
			}
			if p.preview != nil && p.preview.leaveLose {
				w.confirmClosePreview(p)
				return
			}
			w.requestClose(p)
		})
	})
}

func (w *workspace) confirmClosePreview(p *pane) {
	parent := w.win
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Title:              p.title(),
			Message:            "Close the preview? Unsaved work in this page may be lost.",
			Buttons:            []string{"Cancel", "Close"},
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

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// openExternalURL opens an http(s) address in the computer's browser.
var openInBrowser = openExternalURL

func openExternalURL(raw string) {
	if !isHTTPURL(raw) {
		return
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	_ = exec.Command(name, raw).Start()
}

// openArtifactsRuntimeDir locates the bundled @openartifactsai/cli package:
// its scripts/open-artifacts.mjs is the runtime the Sweet App extension runs
// through the Pi binary's Bun runtime.
func openArtifactsRuntimeDir() string {
	has := func(dir string) bool {
		if strings.TrimSpace(dir) == "" {
			return false
		}
		info, err := os.Stat(filepath.Join(dir, "scripts", "open-artifacts.mjs"))
		return err == nil && !info.IsDir()
	}
	if dir := strings.TrimSpace(os.Getenv("GEXI_OPEN_ARTIFACTS_RUNTIME")); has(dir) {
		return filepath.Clean(dir)
	}
	var candidates []string
	if dir, err := mygo.App.Path(mygo.PathResources); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, "open-artifacts"))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "..", "Resources", "open-artifacts"),
			filepath.Join(dir, "resources", "open-artifacts"),
			filepath.Join(dir, "open-artifacts"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "resources", "open-artifacts"),
			filepath.Join(wd, "..", "Resources", "open-artifacts"),
		)
	}
	for _, c := range candidates {
		if has(c) {
			return filepath.Clean(c)
		}
	}
	return ""
}

var openArtifactsNodeMu sync.Mutex

// openArtifactsNode finds the self-contained Node runtime bundled beside the
// open-artifacts package: the daemon's WebSocket server needs it (Bun's does
// not complete the upgrade). The repository ships it compressed as node.gz so
// it fits GitHub's file-size limit; it is unpacked once into the support
// directory, keeping the original signed binary intact.
func openArtifactsNode(dir string) string {
	executable := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
	}
	if raw := strings.TrimSpace(os.Getenv("GEXI_OPEN_ARTIFACTS_NODE")); raw != "" && executable(raw) {
		return filepath.Clean(raw)
	}
	for _, name := range []string{"node", filepath.Join("bin", "node")} {
		p := filepath.Join(dir, name)
		if executable(p) {
			return p
		}
	}
	for _, name := range []string{"node.gz", filepath.Join("bin", "node.gz")} {
		if p := unpackOpenArtifactsNode(filepath.Join(dir, name)); p != "" {
			return p
		}
	}
	return ""
}

// unpackOpenArtifactsNode extracts the gzipped Node runtime to the support
// directory the first time it is needed, or again when the bundle changes.
func unpackOpenArtifactsNode(gzPath string) string {
	gzInfo, err := os.Stat(gzPath)
	if err != nil || gzInfo.IsDir() {
		return ""
	}
	dstDir := filepath.Join(supportDir(), "open-artifacts")
	dst := filepath.Join(dstDir, "node")
	if info, err := os.Stat(dst); err == nil && !info.IsDir() &&
		info.Mode()&0o111 != 0 && !gzInfo.ModTime().After(info.ModTime()) {
		return dst
	}
	openArtifactsNodeMu.Lock()
	defer openArtifactsNodeMu.Unlock()
	if info, err := os.Stat(dst); err == nil && !info.IsDir() &&
		info.Mode()&0o111 != 0 && !gzInfo.ModTime().After(info.ModTime()) {
		return dst
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return ""
	}
	in, err := os.Open(gzPath)
	if err != nil {
		return ""
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return ""
	}
	defer zr.Close()
	tmp, err := os.CreateTemp(dstDir, ".node-*")
	if err != nil {
		return ""
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, zr); err != nil {
		_ = tmp.Close()
		return ""
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return ""
	}
	if err := tmp.Close(); err != nil {
		return ""
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return ""
	}
	ok = true
	return dst
}

// gexiPiEnv is the Gexi context handed to a Sweet App Pi child: its pane id,
// the control socket, and the bundled Open Artifacts runtime for the
// open-artifacts harness extension.
func gexiPiEnv(paneID string) []string {
	var env []string
	if sock := socketPath(); sock != "" {
		env = append(env, "GEXI_SOCKET="+sock)
	}
	if paneID != "" {
		env = append(env, "GEXI_PANE="+paneID)
	}
	if dir := openArtifactsRuntimeDir(); dir != "" {
		env = append(env, "GEXI_OPEN_ARTIFACTS_RUNTIME="+dir)
		if node := openArtifactsNode(dir); node != "" {
			env = append(env, "GEXI_OPEN_ARTIFACTS_NODE="+node)
		}
	}
	return env
}
