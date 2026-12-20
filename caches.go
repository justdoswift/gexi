package main

// maxGitCacheEntries bounds the per-directory git summaries kept for the
// branch pills and the drawer. The cache is also pruned to directories
// that some project or pane still uses; this cap only trims what a long
// run over many temporary checkouts would otherwise keep forever.
const maxGitCacheEntries = 64

// trimWorkspaceCaches drops workspace caches that are only worth keeping
// while the directory or tab that explains them is in use. It runs on the
// UI thread at session switches and while the app sits in the background.
func (w *workspace) trimWorkspaceCaches() {
	live := make(map[string]bool)
	for _, p := range w.allPanes() {
		if d := p.dir(); d != "" {
			live[d] = true
		}
	}
	for _, pr := range w.allProjects() {
		if pr != nil && pr.Dir != "" {
			live[pr.Dir] = true
		}
	}
	for d := range w.gitInfo {
		if !live[d] {
			delete(w.gitInfo, d)
		}
	}
	for d := range w.prHosts {
		if !live[d] {
			delete(w.prHosts, d)
		}
	}
	for d := range w.prHostProbed {
		if !live[d] {
			delete(w.prHostProbed, d)
		}
	}
	for len(w.gitInfo) > maxGitCacheEntries {
		for d := range w.gitInfo {
			delete(w.gitInfo, d)
			break
		}
	}
	for len(w.prHosts) > maxGitCacheEntries {
		for d := range w.prHosts {
			delete(w.prHosts, d)
			break
		}
	}
	// Parsed Markdown and raw source of tabs that are not on screen are
	// rebuilt on demand; the editor buffer itself stays, unsaved edits and
	// all.
	for _, f := range w.drawer.tabs {
		if f == nil || f == w.drawer.file {
			continue
		}
		f.doc = nil
		f.source = nil
	}
	if !w.drawer.open {
		w.drawer.dirs = nil
	}
}

// drawerTabBytes is the text held by the drawer's open tabs: the live
// editor buffers plus any parsed source. It is reported by mem.stats so
// the memory breakdown is not a single opaque total.
func (w *workspace) drawerTabBytes() int64 {
	var n int64
	for _, f := range w.drawer.tabs {
		if f == nil {
			continue
		}
		if f.View != nil && f.View.Buffer != nil {
			n += int64(f.View.Buffer.Len())
		}
		n += int64(len(f.source))
	}
	return n
}
