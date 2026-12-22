package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ensureAgentd makes sure a daemon listens on the socket, starting one from
// this same executable when needed. The daemon outlives gexi.
func ensureAgentd() error {
	sock := agentdSocketPath()
	if c, err := net.DialTimeout("unix", sock, 300*time.Millisecond); err == nil {
		_ = c.Close()
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "agentd")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = os.Environ()
	logPath := filepath.Join(supportDir(), "agentd.log")
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		cmd.Stdout = lf
		cmd.Stderr = lf
		defer lf.Close()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.DialTimeout("unix", sock, 200*time.Millisecond); err == nil {
			_ = c.Close()
			return nil
		}
		time.Sleep(40 * time.Millisecond)
	}
	return fmt.Errorf("agentd did not start on %s", sock)
}

func writeAgentdFrame(w net.Conn, f agentdFrame) error {
	line, err := json.Marshal(f)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	_, err = w.Write(line)
	return err
}

// attachAgentdPiClient dials agentd (spawning it when needed) and attaches to
// the session for key. since/epoch let the daemon replay events the previous
// client missed.
func attachAgentdPiClient(dir, key, sessionID, sessionFile string, since int64, epoch string, paneID ...string) (*piClient, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("agentd attach needs a key")
	}
	if err := ensureAgentd(); err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", agentdSocketPath(), 2*time.Second)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(conn, 64*1024)
	pane := ""
	if len(paneID) > 0 {
		pane = paneID[0]
	}
	req := agentdFrame{
		Type: "attach", Key: key, Dir: dir, Pane: pane,
		SessionID: sessionID, SessionFile: sessionFile,
		Since: since, Epoch: epoch,
	}
	if err := writeAgentdFrame(conn, req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	line, err := br.ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Time{})
	var reply agentdFrame
	if err := json.Unmarshal(bytes.TrimSpace(line), &reply); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if reply.Type != "attached" {
		_ = conn.Close()
		msg := reply.Message
		if msg == "" {
			msg = reply.Error
		}
		if msg == "" {
			msg = reply.Type
		}
		return nil, fmt.Errorf("agentd attach: %s", msg)
	}
	c := &piClient{
		events:           make(chan piRecord, 4096),
		pending:          map[string]chan piRecord{},
		done:             make(chan struct{}),
		daemonConn:       conn,
		daemonKey:        key,
		daemonEpoch:      reply.Epoch,
		daemonPid:        reply.Pid,
		daemonGap:        reply.Gap,
		daemonIdleAttach: !reply.Gap && !reply.Busy && reply.Seq == since,
	}
	if reply.Gap {
		c.daemonSeq.Store(reply.Seq)
	} else {
		c.daemonSeq.Store(since)
	}
	go c.readLoopDaemon(br)
	return c, nil
}

func (c *piClient) readLoopDaemon(br *bufio.Reader) {
	defer close(c.done)
	defer c.failPending()
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var f agentdFrame
			if json.Unmarshal(trimmed, &f) == nil {
				switch f.Type {
				case "event":
					var rec piRecord
					if json.Unmarshal(f.Record, &rec) == nil {
						rec.seq = f.Seq
						c.daemonSeq.Store(f.Seq)
						c.dispatch(rec)
					}
				case "response":
					var rec piRecord
					if json.Unmarshal(f.Record, &rec) == nil {
						c.dispatch(rec)
					}
				case "exited":
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}
