package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Pi-Bolt (sweet-bolt) sessions belong to the folder they were recorded in.
// Running `sweet-bolt --session <id>` in another folder makes Pi ask
// "Session found in different project ... Fork this session into current
// directory? [y/N]" on stdin; the Sweet TUI has no way to answer, so Pi
// prints "Aborted." and exits, and Gexi shows "连接已断开". The same dead end
// happens when the named session is gone ("No session found matching").
// Never hand Pi a session that cannot be opened in the folder the pane is in.

// sweetSessionFlag matches "--session <arg>" or "--session=<arg>" in the raw
// shell command, keeping the argument's quotes.
var sweetSessionFlag = regexp.MustCompile(`(?:^|\s)--session(?:=|\s+)(?:'[^']*'|"[^"]*"|[^\s]+)`)

var sweetSessionArg = regexp.MustCompile(`(?:^|\s)--session(?:=|\s+)('([^']*)'|"([^"]*)"|([^\s]+))`)

// sweetAgentDir mirrors Sweet's AgentDir(): SWEET_AGENT_DIR, then
// PI_CODING_AGENT_DIR, then ~/.sweet/agent. Sweet hands that folder to Pi as
// PI_CODING_AGENT_DIR, so its sessions live in <agentDir>/sessions.
func sweetAgentDir() string {
	expand := func(dir string) string {
		dir = strings.TrimSpace(dir)
		if dir == "~" || strings.HasPrefix(dir, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
			}
		}
		return dir
	}
	for _, key := range []string{"SWEET_AGENT_DIR", "PI_CODING_AGENT_DIR"} {
		if v := expand(os.Getenv(key)); v != "" {
			return v
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".sweet", "agent")
}

// readSweetSessionCwd reads the working directory recorded in a Pi session
// file header. It returns false when the file is not a readable session.
func readSweetSessionCwd(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64*1024)
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return "", false
	}
	var header struct {
		Cwd string `json:"cwd"`
	}
	if json.Unmarshal(line, &header) != nil || strings.TrimSpace(header.Cwd) == "" {
		return "", false
	}
	return header.Cwd, true
}

// sweetSessionCwd finds the session named by arg (an id, a prefix, or a
// session file path) in Sweet's sessions folder and returns the working
// directory its header records.
func sweetSessionCwd(arg, dir string) (string, bool) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "", false
	}
	var candidates []string
	if strings.ContainsAny(arg, `/\`) || strings.HasSuffix(arg, ".jsonl") {
		p := arg
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
			}
		}
		if !filepath.IsAbs(p) && dir != "" {
			p = filepath.Join(dir, p)
		}
		candidates = append(candidates, p)
	} else if agentDir := sweetAgentDir(); agentDir != "" {
		root := filepath.Join(agentDir, "sessions")
		if matches, _ := filepath.Glob(filepath.Join(root, "*", "*_"+arg+".jsonl")); len(matches) > 0 {
			candidates = append(candidates, matches...)
		} else if matches, _ := filepath.Glob(filepath.Join(root, "*", "*_"+arg+"*.jsonl")); len(matches) > 0 {
			candidates = append(candidates, matches...)
		}
	}
	for _, path := range candidates {
		if cwd, ok := readSweetSessionCwd(path); ok {
			return cwd, true
		}
	}
	return "", false
}

// sameFolderPath compares two folder paths after resolving relative paths
// and symlinks, so /tmp and /private/tmp name the same folder.
func sameFolderPath(a, b string) bool {
	norm := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
			}
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		return filepath.Clean(p)
	}
	a, b = norm(a), norm(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

// sweetSessionInCommand returns the --session argument of a Sweet launcher
// command, or "" when the command is not Sweet or names no session. Both the
// current sweet-bolt launcher and older saved `sweet --session` commands are
// covered: both start Pi, which refuses a session from another folder.
func sweetSessionInCommand(command []string) string {
	raw, ok := rawCommand(command)
	if !ok {
		return ""
	}
	name := agentCommandName(raw)
	if name != "sweet-bolt" && name != "sweet" && !isSweetBoltArgs(strings.Fields(raw)) {
		return ""
	}
	m := sweetSessionArg.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	switch {
	case m[2] != "":
		return m[2]
	case m[3] != "":
		return m[3]
	default:
		return m[4]
	}
}

// sweetResumeLeavesFolder reports whether command asks Sweet to resume a
// session that cannot open in dir: the session is gone or unreadable, or its
// header records another folder.
func sweetResumeLeavesFolder(command []string, dir string) bool {
	if len(command) == 0 || dir == "" {
		return false
	}
	arg := sweetSessionInCommand(command)
	if arg == "" {
		return false
	}
	cwd, ok := sweetSessionCwd(arg, dir)
	if !ok {
		return true
	}
	return !sameFolderPath(cwd, dir)
}

// dropForeignSweetSession removes the --session flag from a Sweet command
// when that session cannot open in dir, so the pane starts a fresh
// conversation in dir instead of exiting with "Aborted." or "No session
// found".
func dropForeignSweetSession(command []string, dir string) []string {
	if !sweetResumeLeavesFolder(command, dir) {
		return command
	}
	raw, ok := rawCommand(command)
	if !ok {
		return command
	}
	cleaned := strings.TrimSpace(sweetSessionFlag.ReplaceAllString(raw, ""))
	if cleaned == "" || cleaned == raw {
		return command
	}
	return replaceRaw(cleaned, command)
}
