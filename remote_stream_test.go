package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// streamBackend plays the host's panes for the stream test: each read hands
// out the next chunk of output, so a test can watch the frames arrive.
type streamBackend struct {
	mu     sync.Mutex
	chunks []string
	reads  int
	sizes  [][2]int
	panes  []string
	wakeCh chan struct{}
}

// remoteWake is the program writing to the pane: a closed channel wakes the
// push loop at once, and the next call parks on a fresh one.
func (s *streamBackend) remoteWake(string) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wakeCh == nil {
		s.wakeCh = make(chan struct{})
	}
	return s.wakeCh, func() {}
}

// poke stands in for the program's next write.
func (s *streamBackend) poke() {
	s.mu.Lock()
	if s.wakeCh != nil {
		close(s.wakeCh)
	}
	s.wakeCh = make(chan struct{})
	s.mu.Unlock()
}

func (s *streamBackend) remoteEnabled() bool { return true }
func (s *streamBackend) remoteCode() string  { return "123456" }
func (s *streamBackend) remoteDevices() []remoteDevice {
	return []remoteDevice{{ID: "d1", Name: "test", TokenHash: hashRemoteToken("token-1")}}
}
func (s *streamBackend) remoteAddDevice(remoteDevice) {}
func (s *streamBackend) remoteName() string           { return "stream-host" }

func (s *streamBackend) tailnetNode() *tailnetNode { return nil }

func (s *streamBackend) remoteDispatch(req controlRequest) controlResponse {
	if req.Method == "pane.send" {
		return controlResponse{ID: req.ID, OK: true, Result: map[string]any{"pane": "p1"}}
	}
	if req.Method != "pane.stream" {
		return controlResponse{ID: req.ID, Error: "method not allowed"}
	}
	var pane string
	var offset int64
	var cols, rows int
	if raw, ok := req.Params["pane"]; ok {
		_ = json.Unmarshal(raw, &pane)
	}
	if raw, ok := req.Params["offset"]; ok {
		_ = json.Unmarshal(raw, &offset)
	}
	if raw, ok := req.Params["cols"]; ok {
		_ = json.Unmarshal(raw, &cols)
	}
	if raw, ok := req.Params["rows"]; ok {
		_ = json.Unmarshal(raw, &rows)
	}
	// The host's own grid is 120x40 whatever the client's card holds: a
	// client that sent a size would show up in s.sizes, and the host never
	// takes one.
	cols, rows = 120, 40
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	s.panes = append(s.panes, pane)
	s.sizes = append(s.sizes, [2]int{cols, rows})
	var chunk string
	if len(s.chunks) > 0 {
		chunk = s.chunks[0]
		s.chunks = s.chunks[1:]
	}
	out := map[string]any{
		"pane":   pane,
		"title":  "shell",
		"cwd":    "/tmp",
		"offset": offset + int64(len(chunk)),
		"data":   base64String(chunk),
		"cols":   cols,
		"rows":   rows,
		"viewW":  float32(cols) * 8,
		"viewH":  float32(rows) * 16,
	}
	if offset == 0 {
		out["reset"] = true
		out["snapshot"] = base64String("screen")
	}
	return controlResponse{ID: req.ID, OK: true, Result: out}
}

func (s *streamBackend) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func (s *streamBackend) chunkCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.chunks)
}

func base64String(s string) string {
	if s == "" {
		return ""
	}
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func TestRemoteStreamPushesFrames(t *testing.T) {
	backend := &streamBackend{chunks: []string{"hello ", "world"}}
	srv := httptest.NewServer(newRemoteHandler(backend))
	defer srv.Close()

	rc := &remoteConn{
		client: remoteClient{Name: "host", Address: strings.TrimPrefix(srv.URL, "http://"), Token: "token-1"},
		stop:   make(chan struct{}),
		host:   remoteHost{Address: strings.TrimPrefix(srv.URL, "http://"), Token: "token-1"},
	}
	p := &pane{remote: &remotePaneLink{conn: rc, id: "p1"}}
	defer func() {
		if s := rc.streamConn; s != nil {
			s.fail(errStreamClosed)
		}
	}()

	stop := make(chan struct{})

	// The mirror starts with a snapshot of the host's screen.
	v, ok := rc.nextPushedView(p, stop, true)
	if !ok {
		t.Fatal("first pushed view: stream did not come up")
	}
	if !v.Reset || v.Snapshot == "" {
		t.Fatalf("first frame should be a snapshot, got reset=%v snapshot=%q", v.Reset, v.Snapshot)
	}

	// The next chunk arrives over the same connection, without asking.
	next, ok := rc.nextPushedView(p, stop, false)
	if !ok {
		t.Fatal("second frame: stream did not come up")
	}
	raw, err := base64.StdEncoding.DecodeString(next.Data)
	if err != nil {
		t.Fatalf("second frame: bad data: %v", err)
	}
	if string(raw) != "world" {
		t.Fatalf("second frame = %q, want %q", raw, "world")
	}

	// A quiet pane is not polled: the push waits on the program instead.
	backend.mu.Lock()
	backend.chunks = append(backend.chunks, "quiet")
	backend.mu.Unlock()
	before := backend.count()
	time.Sleep(120 * time.Millisecond)
	if after := backend.count(); after-before != 0 {
		t.Fatalf("host read %d times while the pane was quiet, want the push to wait", after-before)
	}

	// And the next write wakes it at once, without waiting out the idle
	// check.
	start := time.Now()
	backend.poke()
	quick, ok := rc.nextPushedView(p, stop, false)
	if !ok {
		t.Fatal("write after quiet: stream did not come up")
	}
	if waited := time.Since(start); waited > 150*time.Millisecond {
		t.Fatalf("frame took %v after the program wrote, want the wake to push it", waited)
	}
	if raw, err := base64.StdEncoding.DecodeString(quick.Data); err != nil || string(raw) != "quiet" {
		t.Fatalf("frame after quiet = %q (%v), want %q", raw, err, "quiet")
	}

	close(stop)
}

func TestRemoteStreamRejectsUnpaired(t *testing.T) {
	backend := &streamBackend{}
	srv := httptest.NewServer(newRemoteHandler(backend))
	defer srv.Close()

	rc := &remoteConn{
		client: remoteClient{Address: strings.TrimPrefix(srv.URL, "http://"), Token: "wrong"},
		stop:   make(chan struct{}),
	}
	p := &pane{remote: &remotePaneLink{conn: rc, id: "p1"}}
	defer func() {
		if s := rc.streamConn; s != nil {
			s.fail(errStreamClosed)
		}
	}()
	stop := make(chan struct{})
	defer close(stop)

	if _, ok := rc.nextPushedView(p, stop, true); ok {
		t.Fatal("an unpaired device should not get frames")
	}
}

func TestMergeViews(t *testing.T) {
	a := remoteStreamView{Data: "ab", Offset: 2, Cols: 80, Rows: 24, Title: "one"}
	b := remoteStreamView{Data: "cd", Offset: 4, Cols: 100, Rows: 30, Title: "two"}
	got := mergeViews(a, b)
	if got.Data != "abcd" {
		t.Fatalf("data = %q, want the frames joined in order", got.Data)
	}
	if got.Offset != 4 || got.Cols != 100 || got.Rows != 30 || got.Title != "two" {
		t.Fatalf("merged view kept %+v, want the later frame's size and offset", got)
	}

	reset := remoteStreamView{Data: "x", Offset: 9, Reset: true, Snapshot: "screen"}
	if got := mergeViews(a, reset); got.Data != "x" || got.Snapshot != "screen" {
		t.Fatalf("a reset frame should replace what was queued, got %+v", got)
	}

	first := remoteStreamView{Data: "y", Offset: 1, Reset: true, Snapshot: "screen"}
	merged := mergeViews(first, b)
	if merged.Snapshot != "screen" {
		t.Fatalf("merging after a reset lost the snapshot: %+v", merged)
	}
	if merged.Data != "ycd" {
		t.Fatalf("data after a reset frame = %q, want the output that followed it", merged.Data)
	}
}

// The host's grid must survive: this Mac's view only supplies cell metrics.
// This builds the pane the way the app does, so a terminal created without
// ResizeByConn fails here rather than only on screen.
func TestRemoteMirrorKeepsHostGrid(t *testing.T) {
	ws := &workspace{settings: defaultSettings()}
	rc := &remoteConn{ws: ws, host: remoteHost{Address: "h:1"}}
	p := rc.newPane(&session{remote: &remoteSessionLink{panes: map[string]*pane{}}}, "p")
	if p == nil || p.term == nil {
		t.Fatal("the remote pane did not build a terminal")
	}
	defer p.term.Close()
	defer p.remote.sink.Close()

	// What the host streamed: a 100x30 screen.
	p.term.Resize(100, 30)

	// Draw it in a card far smaller than the host's screen. A view would
	// normally resize the screen to its own grid; the mirror must keep the
	// host's 100x30 so both windows hold the same lines.
	tester := ui.NewTester(func() {
		terminal.View(p.term).Style(style.Width(320), style.Height(180))
	}, 320, 180)
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	if c, r := p.term.Size(); c != 100 || r != 30 {
		t.Fatalf("the card reflowed the mirror to %dx%d, want the host's 100x30", c, r)
	}
}

// mirrorSize is the host's grid in this Mac's cells, so the drawn text is
// this Mac's font size rather than a scaled-down copy.
func TestMirrorSizeUsesLocalCells(t *testing.T) {
	ws := &workspace{paneCellW: 8, paneCellH: 17}
	p := &pane{remote: &remotePaneLink{viewW: 800, viewH: 400}}
	sink := newRemoteSink(nil, "p", make(chan struct{}, 1))
	defer sink.Close()
	term, err := terminal.New(terminal.Options{Conn: sink, ResizeByConn: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(100, 30)
	p.term = term

	w, h := mirrorSize(ws, p)
	if want := 2*panePadX + 8*100; w != want {
		t.Fatalf("width = %v, want %v (100 cols at 8pt)", w, want)
	}
	if want := 2*panePadY + 17*30; h != want {
		t.Fatalf("height = %v, want %v (30 rows at 17pt)", h, want)
	}

	// Before any grid arrives the host's own view size is used, not a guess.
	empty := &pane{remote: &remotePaneLink{viewW: 800, viewH: 400}}
	if w, h := mirrorSize(ws, empty); w != 800 || h != 400 {
		t.Fatalf("unsized mirror = %vx%v, want the host view 800x400", w, h)
	}
}
