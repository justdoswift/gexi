package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// fxPiProxy makes fx quack like `pi --mode rpc` for Sweet's own terminal
// TUI. Gexi writes a tiny script that execs this binary with fxPiProxyArg,
// Sweet launches it through SWEET_PI, and every Pi RPC command is forwarded
// to `fx acp` while ACP updates come back as Pi's JSONL records. That way
// Sweet App and Sweet's terminal TUI run the same selected agent with the
// same Sweet UI.

const fxPiProxyArg = "__fx-pi-proxy"

// fxPiProxyScript returns the executable Sweet should launch as its pi. It
// is a one-line sh script because SWEET_PI takes a path, not an argv.
func fxPiProxyScript() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	dir := supportDir()
	if dir == "" {
		return ""
	}
	path := filepath.Join(dir, "fx-pi-proxy.sh")
	body := "#!/bin/sh\nexec " + shellQuote(exe) + " " + fxPiProxyArg + " \"$@\"\n"
	if cur, err := os.ReadFile(path); err == nil && string(cur) == body {
		return path
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		return ""
	}
	_ = os.Chmod(path, 0o755)
	return path
}

// fxProxyResumeSession reads the fx session id from Pi's command line.
func fxProxyResumeSession(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		var v string
		switch {
		case a == "--session" || a == "--session-id":
			if i+1 < len(args) {
				i++
				v = args[i]
			}
		case strings.HasPrefix(a, "--session="):
			v = strings.TrimPrefix(a, "--session=")
		case strings.HasPrefix(a, "--session-id="):
			v = strings.TrimPrefix(a, "--session-id=")
		default:
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" || strings.ContainsAny(v, "/\\") {
			// A Pi session file is not an fx session; let fx start fresh.
			continue
		}
		if sweetSessionIDValid(v) {
			return v
		}
	}
	return ""
}

// runFxPiProxyCommand answers the hidden proxy mode before any window is
// built. It returns true when the process was this proxy.
func runFxPiProxyCommand(args []string) bool {
	if len(args) == 0 || args[0] != fxPiProxyArg {
		return false
	}
	os.Exit(fxPiProxyMain(args[1:]))
	return true
}

func fxPiProxyMain(args []string) int {
	dir, err := os.Getwd()
	if err != nil || dir == "" {
		dir, _ = os.UserHomeDir()
	}
	c, err := startFxClient(dir, fxProxyResumeSession(args), os.Getenv("GEXI_PANE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var outMu sync.Mutex
	writeLine := func(v any) {
		line, err := json.Marshal(v)
		if err != nil {
			return
		}
		outMu.Lock()
		_, _ = os.Stdout.Write(append(line, '\n'))
		outMu.Unlock()
	}
	go func() {
		for {
			select {
			case rec, ok := <-c.Events():
				if !ok {
					return
				}
				writeLine(rec)
			case <-c.Done():
				return
			}
		}
	}()
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	var wg sync.WaitGroup
	for {
		line, rerr := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var cmd map[string]any
			if json.Unmarshal(line, &cmd) == nil {
				wg.Add(1)
				go func(cmd map[string]any) {
					defer wg.Done()
					typ, _ := cmd["type"].(string)
					if typ == "extension_ui_response" {
						id, _ := cmd["id"].(string)
						_ = c.AnswerExtension(id, cmd)
						return
					}
					resp, callErr := c.Call(context.Background(), cmd)
					if callErr != nil {
						cmdID, _ := cmd["id"].(string)
						resp = piRecord{Type: "response", ID: cmdID, Command: typ, Success: false, Error: callErr.Error()}
					}
					writeLine(resp)
				}(cmd)
			}
		}
		if rerr != nil {
			// Let commands already read finish answering before fx exits,
			// so a piped request stream is not cut off by its own EOF.
			wg.Wait()
			_ = c.Close()
			return 0
		}
	}
}
