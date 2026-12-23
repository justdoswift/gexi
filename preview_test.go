package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func previewRaw(t *testing.T, m map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for k, v := range m {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[k] = b
	}
	return out
}

func previewTestWs(t *testing.T) (*workspace, *session, *pane) {
	t.Helper()
	t.Setenv("GEXI_HOME", t.TempDir())
	sweet := &pane{ID: "sweet-1", initialDir: t.TempDir()}
	sweet.sweet = &sweetApp{ws: nil, pane: sweet}
	s := &session{ID: "s-1", Root: leaf(sweet)}
	w := &workspace{settings: defaultSettings(), Projects: []*project{{ID: "p1", Dir: sweet.initialDir, Sessions: []*session{s}}}, SelectedSession: "s-1"}
	sweet.ws = w
	sweet.sweet.ws = w
	w.previewOrigins = []previewOriginEntry{
		{Kind: "daemon", Origin: "http://127.0.0.1:4800"},
		{Kind: "frame", Pattern: "http://*.frame.localhost:4800"},
		{Kind: "url", Origin: "https://remote.example", Remote: true},
	}
	return w, s, sweet
}

func TestPreviewOriginsAllowlist(t *testing.T) {
	w := &workspace{}
	_, err := w.previewOriginsFromParams(previewRaw(t, map[string]any{"entries": []map[string]any{
		{"kind": "daemon", "origin": "http://127.0.0.1:4800"},
		{"kind": "frame", "pattern": "http://*.frame.localhost:4800"},
		{"kind": "server", "pattern": "http://design.type.localhost:4800"},
		{"kind": "url", "origin": "https://remote.example", "remote": true},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"http://127.0.0.1:4800/a/a1?oa_view=x":   true,
		"http://abc.frame.localhost:4800/editor": true,
		"http://frame.localhost:4800/editor":     true,
		"http://design.type.localhost:4800/x":    true,
		"https://remote.example/x":               false,
		"http://127.0.0.1:9999/x":                false,
		"https://evil.example/":                  false,
		"file:///etc/passwd":                     false,
	}
	for raw, want := range allowed {
		if got := w.previewURLAllowed(raw); got != want {
			t.Errorf("previewURLAllowed(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestPreviewOpenSinglePaneSwitches(t *testing.T) {
	w, s, sweet := previewTestWs(t)
	res, err := w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "url": "open-artifacts://artifact/a1",
		"embedUrl": "http://127.0.0.1:4800/a/a1?oa_view=t1", "view": "t1", "title": "Slide deck",
	}))
	if err != nil {
		t.Fatal(err)
	}
	first := res.(map[string]any)["pane"].(string)
	panes := s.Root.panes()
	if len(panes) != 2 || panes[0].ID != sweet.ID || panes[1].ID != first || panes[1].preview == nil {
		t.Fatalf("preview not split beside the Sweet pane: %+v", panes)
	}
	if got := panes[1].title(); got != "Slide deck" {
		t.Errorf("preview title = %q, want Slide deck", got)
	}
	if w.FocusedPane != first {
		t.Errorf("preview not focused: %q", w.FocusedPane)
	}

	// A second artifact opened in the same session reuses the same preview pane.
	res, err = w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "url": "open-artifacts://artifact/a2",
		"embedUrl": "http://127.0.0.1:4800/a/a2?oa_view=t2", "view": "t2", "title": "Dashboard",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if again := res.(map[string]any)["pane"].(string); again != first {
		t.Errorf("second open made pane %s, want the same preview pane %s", again, first)
	}
	if created, _ := res.(map[string]any)["created"].(bool); created {
		t.Errorf("second open reported created=true")
	}
	if got := len(s.Root.panes()); got != 2 {
		t.Errorf("panes after switching = %d, want 2", got)
	}
	pv := panes[1].preview
	if pv.artifact != "open-artifacts://artifact/a2" || pv.view != "t2" || pv.title != "Dashboard" {
		t.Errorf("preview did not switch: %+v", pv)
	}

	// A URL outside the daemon's origins is refused.
	if _, err := w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "embedUrl": "http://127.0.0.1:9999/a/x", "view": "t3",
	})); err == nil {
		t.Error("an origin outside embed origins was accepted")
	}
}

func TestPreviewSavedLayoutLeavesPreviewOut(t *testing.T) {
	w, s, sweet := previewTestWs(t)
	if _, err := w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "url": "open-artifacts://artifact/a1",
		"embedUrl": "http://127.0.0.1:4800/a/a1?oa_view=t1", "view": "t1", "title": "Deck",
	})); err != nil {
		t.Fatal(err)
	}
	saved := s.Root.saved()
	if saved.Type != "leaf" || saved.Pane == nil || saved.Pane.ID != sweet.ID {
		t.Fatalf("saved layout = %+v, want only the Sweet pane leaf", saved)
	}

	// Three panes: the preview sits between two terminals; dropping it collapses
	// only its slot and keeps the split between the others.
	a := &pane{ID: "a"}
	b := &pane{ID: "b"}
	pv := &pane{ID: "pv", preview: &previewState{}}
	tree := &splitNode{axis: axisVertical, ratio: 40, first: &splitNode{axis: axisHorizontal, ratio: 50, first: leaf(a), second: leaf(pv)}, second: leaf(b)}
	out := tree.saved()
	if out.Type != "split" || out.First == nil || out.Second == nil || out.First.Pane == nil || out.First.Pane.ID != "a" || out.Second.Pane == nil || out.Second.Pane.ID != "b" {
		t.Fatalf("saved tree with preview = %+v, want a and b split", out)
	}
}

func TestPreviewShellEvents(t *testing.T) {
	w, _, sweet := previewTestWs(t)
	if _, err := w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "url": "open-artifacts://artifact/a1",
		"embedUrl": "http://127.0.0.1:4800/a/a1?oa_view=t1", "view": "t1", "title": "Deck",
	})); err != nil {
		t.Fatal(err)
	}
	send := func(ev map[string]any) []any {
		t.Helper()
		res, err := w.previewEventFromParams(previewRaw(t, map[string]any{"view": "t1", "event": ev}))
		if err != nil {
			t.Fatal(err)
		}
		return res.(map[string]any)["commands"].([]any)
	}
	cmdOf := func(item any) map[string]any {
		entry := item.(map[string]any)
		if entry["view"] != "t1" {
			t.Fatalf("command view = %v, want t1", entry["view"])
		}
		return entry["command"].(map[string]any)
	}

	cmds := send(map[string]any{"openArtifacts": "shell_hello", "artifact": "open-artifacts://artifact/a1"})
	if len(cmds) != 1 {
		t.Fatalf("shell_hello → %d commands, want 1 host_hello", len(cmds))
	}
	hello := cmdOf(cmds[0])
	if hello["openArtifacts"] != "host_hello" || hello["harness"] != "sweet" || hello["agentName"] != "Sweet" {
		t.Errorf("host_hello = %+v", hello)
	}
	caps, _ := hello["caps"].(map[string]any)
	if caps == nil || caps["sessions"] != true || caps["toolbar"] == true {
		t.Errorf("host_hello caps = %+v (want sessions and the Shell's own toolbar kept)", caps)
	}

	send(map[string]any{"openArtifacts": "place", "artifact": "open-artifacts://artifact/a1", "hash": "#page=2"})
	cmds = send(map[string]any{"openArtifacts": "shell_ready", "artifact": "open-artifacts://artifact/a1"})
	if len(cmds) != 1 || cmdOf(cmds[0])["openArtifacts"] != "goto" || cmdOf(cmds[0])["hash"] != "#page=2" {
		t.Fatalf("shell_ready after place did not send goto: %+v", cmds)
	}

	send(map[string]any{"openArtifacts": "saved", "state": "unsaved", "leaveLosesWork": true})
	if !sweet.ws.Projects[0].Sessions[0].Root.panes()[1].preview.leaveLose {
		t.Error("saved leaveLosesWork was not recorded")
	}

	send(map[string]any{"openArtifacts": "new_session", "prompt": "/open-artifacts slides make a deck", "artifact": "open-artifacts://artifact/a1"})
	if sweet.sweet.draft != "/open-artifacts slides make a deck" {
		t.Errorf("new_session did not draft into the Sweet composer: %q", sweet.sweet.draft)
	}
	if w.FocusedPane != sweet.ID {
		t.Errorf("new_session did not focus the Sweet pane: %q", w.FocusedPane)
	}
}

func TestPreviewOnlyLeftCollapses(t *testing.T) {
	w, s, sweet := previewTestWs(t)
	if _, err := w.previewOpenFromParams(previewRaw(t, map[string]any{
		"pane": sweet.ID, "embedUrl": "http://127.0.0.1:4800/a/a1?oa_view=t1", "view": "t1",
	})); err != nil {
		t.Fatal(err)
	}
	if len(s.Root.panes()) != 2 {
		t.Fatalf("panes = %d, want 2", len(s.Root.panes()))
	}
	w.removePaneFromLayout(sweet)
	w.dropPreviewOnly(s)
	if len(s.Root.panes()) != 0 {
		t.Fatalf("preview remained alone: %+v", s.Root.panes())
	}
	if len(w.Projects[0].Sessions) != 0 {
		t.Errorf("a session with only a preview was kept")
	}
}

func TestOpenArtifactsNodeUnpacksGzBundle(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("GEXI_OPEN_ARTIFACTS_NODE", "")
	dir := t.TempDir()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte("fake node runtime")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node.gz"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	got := openArtifactsNode(dir)
	if got == "" {
		t.Fatal("node.gz was not unpacked")
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "fake node runtime" {
		t.Fatalf("unpacked node = %d bytes starting %q", len(data), data[:min(len(data), 32)])
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("unpacked node is not executable: %v", info.Mode())
	}
	if again := openArtifactsNode(dir); again != got {
		t.Fatalf("second call used %q, want %q", again, got)
	}
}
