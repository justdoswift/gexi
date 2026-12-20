package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// coldHistoryMaxBytes bounds the compressed snapshots kept on disk for
// hidden panes. A snapshot is a pane's scrollback and screen, so a handful
// of terminals fit well inside it; older archives are let go first.
const coldHistoryMaxBytes = 32 << 20

func coldHistoryDir() string { return filepath.Join(supportDir(), "history") }

// resetColdHistoryDir starts a run with no archives left from the last:
// they name panes that no longer exist after a relaunch.
func resetColdHistoryDir() { _ = os.RemoveAll(coldHistoryDir()) }

func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipBytes(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// archiveColdHistory writes the pane's whole terminal snapshot (scrollback,
// screen, cursor and modes) to a compressed file while the pane is hidden.
// The caller then clears the live scrollback: the pane's program keeps
// running and its screen stays, only the history above it leaves memory.
func (p *pane) archiveColdHistory() {
	if p == nil || p.term == nil || p.conn == nil {
		return
	}
	snap := p.term.Snapshot()
	if len(snap) == 0 {
		return
	}
	gz, err := gzipBytes(snap)
	if err != nil {
		return
	}
	dir := coldHistoryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, p.ID+".snap.gz")
	if err := os.WriteFile(path, gz, 0o600); err != nil {
		return
	}
	p.coldHistoryPath = path
	p.coldHistoryOutput = p.conn.outputTotal()
	p.coldHistoryBytes = int64(len(gz))
}

// restoreColdHistory puts a hidden pane's history back when the pane is
// shown again, but only if its program wrote nothing while hidden: the
// live screen is then still what the snapshot shows. A pane that kept
// working keeps its live screen instead, and the archive is dropped.
func (p *pane) restoreColdHistory() {
	path := p.coldHistoryPath
	if path == "" {
		return
	}
	p.coldHistoryPath = ""
	p.coldHistoryBytes = 0
	out := p.coldHistoryOutput
	p.coldHistoryOutput = 0
	defer os.Remove(path)
	if p.term == nil || p.conn == nil || p.conn.outputTotal() != out {
		return
	}
	gz, err := os.ReadFile(path)
	if err != nil {
		return
	}
	snap, err := gunzipBytes(gz)
	if err != nil {
		return
	}
	// Reset the display to a cold state, then put the snapshot into it; the
	// snapshot carries the styles, cursor and modes to draw it again.
	p.term.Feed([]byte("\x1bc"))
	p.term.Feed(snap)
}

// coldHistoryStats counts the archives currently kept for panes.
func (w *workspace) coldHistoryStats() (count int, bytes int64) {
	for _, p := range w.allPanes() {
		if p.coldHistoryPath != "" {
			count++
			bytes += p.coldHistoryBytes
		}
	}
	return
}

// pruneColdHistory keeps the archive directory under coldHistoryMaxBytes,
// dropping the oldest files first and forgetting them on their panes.
func (w *workspace) pruneColdHistory() {
	type item struct {
		p  *pane
		at time.Time
	}
	var total int64
	var items []item
	for _, p := range w.allPanes() {
		if p.coldHistoryPath == "" {
			continue
		}
		total += p.coldHistoryBytes
		at := time.Time{}
		if st, err := os.Stat(p.coldHistoryPath); err == nil {
			at = st.ModTime()
		}
		items = append(items, item{p, at})
	}
	if total <= coldHistoryMaxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	for _, it := range items {
		if total <= coldHistoryMaxBytes {
			break
		}
		_ = os.Remove(it.p.coldHistoryPath)
		total -= it.p.coldHistoryBytes
		it.p.coldHistoryPath = ""
		it.p.coldHistoryBytes = 0
		it.p.coldHistoryOutput = 0
	}
}
