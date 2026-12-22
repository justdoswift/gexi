package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// agentd is the resident sidecar that owns Pi RPC processes for Sweet App
// panes. gexi attaches over a Unix socket; quitting or updating gexi only
// closes the socket, so a running turn keeps going in agentd.

const agentdRingSize = 8192

func agentdSocketPath() string {
	if v := strings.TrimSpace(os.Getenv("GEXI_AGENTD_SOCKET")); v != "" {
		return v
	}
	return filepath.Join(supportDir(), "agentd.sock")
}

// agentdFrame is one JSON line in either direction over the agentd socket.
type agentdFrame struct {
	Type string `json:"type"`
	Key  string `json:"key,omitempty"`
	ID   string `json:"id,omitempty"`

	Dir         string `json:"dir,omitempty"`
	Pane        string `json:"pane,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	SessionFile string `json:"sessionFile,omitempty"`
	Since       int64  `json:"since,omitempty"`
	Epoch       string `json:"epoch,omitempty"`

	Seq     int64           `json:"seq,omitempty"`
	Pid     int             `json:"pid,omitempty"`
	Busy    bool            `json:"busy,omitempty"`
	Gap     bool            `json:"gap,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Record  json.RawMessage `json:"record,omitempty"`
	Error   string          `json:"error,omitempty"`
	Message string          `json:"message,omitempty"`
}

// runAgentdCommand handles the "gexi agentd" subcommand before any window is
// built, like the event helper does.
func runAgentdCommand(args []string) bool {
	if len(args) == 0 || args[0] != "agentd" {
		return false
	}
	sock := agentdSocketPath()
	if err := serveAgentd(sock); err != nil {
		fmt.Fprintln(os.Stderr, "gexi agentd:", err)
	}
	return true
}

func serveAgentd(sock string) error {
	dir := filepath.Dir(sock)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lockPath := filepath.Join(dir, "agentd.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	_ = os.Chmod(sock, 0o600)
	srv := newAgentdServer()
	return srv.serve(ln)
}

type agentdServer struct {
	mu       sync.Mutex
	sessions map[string]*agentdSession
	epoch    string
	reapOnce sync.Once
}

func newAgentdServer() *agentdServer {
	return &agentdServer{sessions: map[string]*agentdSession{}, epoch: randomID()}
}

func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

type agentdEvent struct {
	seq int64
	raw []byte
}

type agentdSession struct {
	srv  *agentdServer
	key  string
	dir  string
	pid  int
	busy bool

	mu          sync.Mutex
	client      *piClient
	sessionID   string
	sessionFile string
	seq         int64
	ring        []agentdEvent
	subs        map[*agentdConn]struct{}
	lastActive  time.Time
	exited      bool
	closed      bool
}

type agentdConn struct {
	conn net.Conn
	wmu  sync.Mutex

	mtx sync.Mutex
	key string
}

func (c *agentdConn) setKey(k string) {
	c.mtx.Lock()
	c.key = k
	c.mtx.Unlock()
}

func (c *agentdConn) attachedKey() string {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	return c.key
}

func (c *agentdConn) sendFrame(f agentdFrame) error {
	line, err := json.Marshal(f)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err = c.conn.Write(line)
	return err
}

func (s *agentdServer) serve(ln net.Listener) error {
	for {
		nc, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handleConn(nc)
	}
}

func (s *agentdServer) find(key string) *agentdSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[key]
}

func (s *agentdServer) remove(key string, sess *agentdSession) {
	s.mu.Lock()
	if s.sessions[key] == sess {
		delete(s.sessions, key)
	}
	s.mu.Unlock()
}

// getOrCreate returns the live session for key, starting a Pi RPC process
// when none exists. An alive session is reused while its working folder is
// the same; a pane moved to a worktree sends a different folder, so the old
// Pi process is closed and a fresh one starts in the new checkout.
func (s *agentdServer) getOrCreate(f agentdFrame) (*agentdSession, error) {
	var stale *agentdSession
	s.mu.Lock()
	old := s.sessions[f.Key]
	if old != nil {
		old.mu.Lock()
		alive := !old.exited && !old.closed
		moved := alive && f.Dir != "" && old.dir != "" && !sameDir(f.Dir, old.dir)
		if alive && !moved {
			if f.SessionID != "" {
				old.sessionID = f.SessionID
			}
			if f.SessionFile != "" {
				old.sessionFile = f.SessionFile
			}
		}
		old.mu.Unlock()
		if alive && !moved {
			s.mu.Unlock()
			return old, nil
		}
		delete(s.sessions, f.Key)
		if alive {
			stale = old
		}
	}
	s.mu.Unlock()
	if stale != nil {
		stale.terminate()
	}
	cli, err := startPiClient(f.Dir, f.SessionID, f.SessionFile, f.Pane)
	if err != nil {
		return nil, err
	}
	sess := &agentdSession{
		srv: s, key: f.Key, dir: f.Dir, client: cli, pid: cli.pid(),
		sessionID: f.SessionID, sessionFile: f.SessionFile,
		subs: map[*agentdConn]struct{}{}, lastActive: time.Now(),
	}
	s.mu.Lock()
	if cur := s.sessions[f.Key]; cur == nil {
		s.sessions[f.Key] = sess
	} else {
		sess = cur
	}
	s.mu.Unlock()
	go sess.eventLoop()
	s.reapIdle()
	return sess, nil
}

func (s *agentdServer) reapIdle() {
	s.reapOnce.Do(func() {
		go func() {
			interval := 30 * time.Second
			if v := strings.TrimSpace(os.Getenv("GEXI_AGENTD_REAP_SEC")); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					interval = time.Duration(n) * time.Second
				}
			}
			idle := 10 * time.Minute
			if v := strings.TrimSpace(os.Getenv("GEXI_AGENTD_IDLE_SEC")); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					idle = time.Duration(n) * time.Second
				}
			}
			for range time.Tick(interval) {
				now := time.Now()
				s.mu.Lock()
				list := make([]*agentdSession, 0, len(s.sessions))
				for _, sess := range s.sessions {
					list = append(list, sess)
				}
				s.mu.Unlock()
				for _, sess := range list {
					sess.mu.Lock()
					idleFor := len(sess.subs) == 0 && !sess.busy && now.Sub(sess.lastActive) > idle
					sess.mu.Unlock()
					if idleFor {
						sess.terminate()
					}
				}
			}
		}()
	})
}

func (sess *agentdSession) eventLoop() {
	c := sess.client
	for {
		select {
		case rec, ok := <-c.Events():
			if !ok {
				continue
			}
			sess.logEvent(rec)
		case <-c.Done():
			sess.markExited(errors.New("pi exited"))
			return
		}
	}
}

func (sess *agentdSession) logEvent(rec piRecord) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	sess.mu.Lock()
	if sess.exited || sess.closed {
		sess.mu.Unlock()
		return
	}
	sess.seq++
	seq := sess.seq
	sess.ring = append(sess.ring, agentdEvent{seq: seq, raw: raw})
	if len(sess.ring) > agentdRingSize {
		sess.ring = sess.ring[len(sess.ring)-agentdRingSize:]
	}
	switch rec.Type {
	case "message_start", "tool_execution_start":
		sess.busy = true
	case "agent_settled", "agent_end", "turn_end":
		sess.busy = false
	}
	sess.lastActive = time.Now()
	frame := agentdFrame{Type: "event", Key: sess.key, Seq: seq, Record: raw}
	var broken []*agentdConn
	for c := range sess.subs {
		if err := c.sendFrame(frame); err != nil {
			broken = append(broken, c)
		}
	}
	for _, c := range broken {
		delete(sess.subs, c)
		_ = c.conn.Close()
	}
	sess.mu.Unlock()
}

func (sess *agentdSession) markExited(reason error) {
	sess.mu.Lock()
	if sess.exited {
		sess.mu.Unlock()
		return
	}
	sess.exited = true
	sess.busy = false
	subs := make([]*agentdConn, 0, len(sess.subs))
	for c := range sess.subs {
		subs = append(subs, c)
	}
	msg := ""
	if reason != nil {
		msg = reason.Error()
	}
	sess.mu.Unlock()
	frame := agentdFrame{Type: "exited", Key: sess.key, Message: msg}
	for _, c := range subs {
		_ = c.sendFrame(frame)
	}
	sess.srv.remove(sess.key, sess)
}

func (sess *agentdSession) terminate() {
	sess.mu.Lock()
	if sess.closed || sess.exited {
		sess.mu.Unlock()
		return
	}
	sess.closed = true
	sess.exited = true
	c := sess.client
	subs := make([]*agentdConn, 0, len(sess.subs))
	for sub := range sess.subs {
		subs = append(subs, sub)
	}
	sess.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	frame := agentdFrame{Type: "exited", Key: sess.key, Message: "session closed"}
	for _, sub := range subs {
		_ = sub.sendFrame(frame)
	}
	sess.srv.remove(sess.key, sess)
}

func (sess *agentdSession) unsubscribe(c *agentdConn) {
	sess.mu.Lock()
	delete(sess.subs, c)
	sess.lastActive = time.Now()
	sess.mu.Unlock()
}

func (s *agentdServer) attach(conn *agentdConn, f agentdFrame) error {
	if strings.TrimSpace(f.Key) == "" {
		return errors.New("attach needs a key")
	}
	sess, err := s.getOrCreate(f)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.subs[conn] = struct{}{}
	conn.setKey(f.Key)
	gap := false
	var replay []agentdEvent
	if f.Epoch != "" && f.Epoch != s.epoch {
		gap = true
	} else if len(sess.ring) == 0 {
		if f.Since > sess.seq {
			gap = true
		}
	} else if f.Since < sess.ring[0].seq-1 {
		gap = true
	}
	if !gap {
		for _, ev := range sess.ring {
			if ev.seq > f.Since {
				replay = append(replay, ev)
			}
		}
	}
	reply := agentdFrame{Type: "attached", Key: sess.key, Seq: sess.seq, Epoch: s.epoch, Pid: sess.pid, Busy: sess.busy, Gap: gap}
	if err := conn.sendFrame(reply); err != nil {
		delete(sess.subs, conn)
		return err
	}
	for _, ev := range replay {
		if err := conn.sendFrame(agentdFrame{Type: "event", Key: sess.key, Seq: ev.seq, Record: ev.raw}); err != nil {
			delete(sess.subs, conn)
			return err
		}
	}
	sess.lastActive = time.Now()
	return nil
}

func (s *agentdServer) detachConn(c *agentdConn) {
	key := c.attachedKey()
	if key == "" {
		return
	}
	if sess := s.find(key); sess != nil {
		sess.unsubscribe(c)
	}
}

func (s *agentdServer) handleConn(nc net.Conn) {
	c := &agentdConn{conn: nc}
	defer func() {
		s.detachConn(c)
		_ = nc.Close()
	}()
	br := bufio.NewReaderSize(nc, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var f agentdFrame
			if json.Unmarshal(trimmed, &f) == nil {
				s.dispatchFrame(c, f)
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *agentdServer) dispatchFrame(c *agentdConn, f agentdFrame) {
	switch f.Type {
	case "attach":
		if err := s.attach(c, f); err != nil {
			_ = c.sendFrame(agentdFrame{Type: "error", Key: f.Key, Message: err.Error()})
		}
	case "detach":
		s.detachConn(c)
		c.setKey("")
	case "cmd":
		sess := s.find(c.attachedKey())
		if sess == nil || sess.client == nil {
			raw, _ := json.Marshal(piRecord{Type: "response", ID: f.ID, Success: false, Error: "session not attached"})
			_ = c.sendFrame(agentdFrame{Type: "response", ID: f.ID, Record: raw})
			return
		}
		sess.handleCommand(c, f)
	case "send":
		sess := s.find(c.attachedKey())
		if sess == nil || sess.client == nil {
			return
		}
		var payload map[string]any
		if json.Unmarshal(f.Payload, &payload) == nil {
			_ = sess.client.send(payload)
		}
	case "close":
		key := f.Key
		if key == "" {
			key = c.attachedKey()
		}
		if sess := s.find(key); sess != nil {
			sess.terminate()
		}
	default:
		_ = c.sendFrame(agentdFrame{Type: "error", Key: f.Key, Message: "unknown frame " + f.Type})
	}
}

func (sess *agentdSession) handleCommand(c *agentdConn, f agentdFrame) {
	var payload map[string]any
	if err := json.Unmarshal(f.Payload, &payload); err != nil {
		raw, _ := json.Marshal(piRecord{Type: "response", ID: f.ID, Success: false, Error: "bad payload"})
		_ = c.sendFrame(agentdFrame{Type: "response", Key: sess.key, ID: f.ID, Record: raw})
		return
	}
	go func() {
		cli := sess.client
		if cli == nil {
			return
		}
		rec, err := cli.Call(context.Background(), payload)
		if err != nil {
			rec = piRecord{Type: "response", ID: f.ID, Success: false, Error: err.Error()}
		}
		rec.ID = f.ID
		raw, _ := json.Marshal(rec)
		_ = c.sendFrame(agentdFrame{Type: "response", Key: sess.key, ID: f.ID, Record: raw})
	}()
}
