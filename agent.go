package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Agent tracking notices an agent running in the pane's foreground process
// group and turns it into a command that resumes the same conversation next
// launch.
//
// This build keeps two identities: the native Sweet App pane (agentSweet, its
// mark and messages) and Sweet's Pi-Bolt TUI runtime (agentSweetBolt).

type agentKind string

const (
	agentSweet     agentKind = "sweet"
	agentSweetBolt agentKind = "sweet-bolt"
	agentSweetest  agentKind = "sweetest"
)

type agentDetection struct {
	Kind      agentKind
	SessionID string
	Resume    []string
}

// agentKinds is the agents the new-session menu offers. Sweet App is a native
// pane added separately; Pi-Bolt and Sweetest are the terminal agents.
func agentKinds() []agentKind {
	return []agentKind{agentSweetBolt, agentSweetest}
}

// name is the agent's product name. Chrome shows it instead of the terminal
// title, which carries the agent's spinner glyph.
func (k agentKind) name() string {
	switch k {
	case agentSweet:
		return "Sweet"
	case agentSweetBolt:
		return "Sweet CLI"
	case agentSweetest:
		return "Sweetest"
	}
	return string(k)
}

// launch is the command that opens a fresh conversation with the agent, for
// a pane that moves into a worktree while the agent runs.
func (k agentKind) launch() []string {
	if k == agentSweetBolt {
		return shellCommand(sweetBoltLaunchRaw())
	}
	if k == agentSweetest {
		return shellCommand(sweetestLaunchRaw())
	}
	return nil
}

// resume is the command that brings back a session an event reported.
func (k agentKind) resume(session string) []string {
	session = strings.TrimSpace(session)
	if session == "" {
		return nil
	}
	if k == agentSweetBolt {
		return shellCommand(sweetBoltLaunchRaw() + " --session " + shellQuote(session))
	}
	if k == agentSweetest {
		return shellCommand(sweetestLaunchRaw() + " --session " + shellQuote(session))
	}
	return nil
}

type resolvedCommand struct {
	launch  []string
	restore []string
}

// resolveAgentCommand injects the Pi-Bolt launcher for a saved or typed
// sweet-bolt command.
func resolveAgentCommand(command []string) resolvedCommand {
	raw, ok := rawCommand(command)
	if !ok {
		return resolvedCommand{command, command}
	}
	if agentCommandName(raw) == "sweet-bolt" {
		return resolveSweetBolt(raw, command)
	}
	if agentCommandName(raw) == "sweetest" {
		resolved := sweetestRestoreCommand(raw)
		return resolvedCommand{replaceRaw(resolved, command), replaceRaw(resolved, command)}
	}
	return resolvedCommand{command, command}
}

// sweetExecutable finds the separately installed Sweet CLI: SWEET_BIN when
// set, the managed install under ~/.local/share/sweet (or SWEET_INSTALL_ROOT),
// then ~/.local/bin, and finally the sweet on PATH. Gexi does not bundle
// Sweet; Settings › Agent installs and updates it from its own release
// channel. Both the Pi-Bolt TUI launcher and the Sweet App harness sync use
// this CLI.
func sweetExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEET_BIN")); path != "" {
		return path
	}
	if root := strings.TrimSpace(os.Getenv("SWEET_INSTALL_ROOT")); root != "" {
		if path := sweetAt(filepath.Join(root, "current", "bin", "sweet")); path != "" {
			return path
		}
		return "sweet"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "sweet"
	}
	for _, candidate := range []string{
		filepath.Join(home, ".local", "share", "sweet", "current", "bin", "sweet"),
		filepath.Join(home, ".local", "bin", "sweet"),
	} {
		if path := sweetAt(candidate); path != "" {
			return path
		}
	}
	return "sweet"
}

// sweetAt is an executable Sweet at path, or "".
func sweetAt(path string) string {
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return path
	}
	return ""
}

// sweetBoltExecutable finds the Sweet launcher for the Pi-Bolt runtime:
// SWEET_BOLT_BIN when set, the managed ~/.local/share/sweet-bolt wrapper,
// ~/.local/bin/sweet-bolt, then the bare name on PATH. The Pi-Bolt runtime
// itself lives under ~/.local/share/sweet-bolt/pi-bolt.
func sweetBoltExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEET_BOLT_BIN")); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		for _, candidate := range []string{
			filepath.Join(home, ".local", "share", "sweet-bolt", "bin", "sweet-bolt"),
			filepath.Join(home, ".local", "bin", "sweet-bolt"),
		} {
			if path := sweetAt(candidate); path != "" {
				return path
			}
		}
	}
	return "sweet-bolt"
}

// sweetestExecutable finds the Sweetest binary: SWEETEST_BIN when set, then
// ~/.local/bin/sweetest, then the sweetest on PATH.
func sweetestExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEETEST_BIN")); path != "" {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if path := sweetAt(filepath.Join(home, ".local", "bin", "sweetest")); path != "" {
			return path
		}
	}
	return "sweetest"
}

// sweetestLaunchRaw is the command that opens Sweetest's own TUI.
func sweetestLaunchRaw() string {
	if path := sweetestExecutable(); path != "sweetest" {
		return shellQuote(path) + " tui"
	}
	return "sweetest tui"
}

func sweetestRestoreCommand(raw string) string {
	install := sweetestExecutable()
	if install == "sweetest" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweetest" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweetest ") || strings.HasPrefix(trimmed, "sweetest	") {
		return shellQuote(install) + trimmed[len("sweetest"):]
	}
	return raw
}

func sweetBoltLaunchRaw() string {
	if path := sweetBoltExecutable(); path != "sweet-bolt" {
		return shellQuote(path)
	}
	return "sweet-bolt"
}

func sweetBoltRestoreCommand(raw string) string {
	install := sweetBoltExecutable()
	if install == "sweet-bolt" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweet-bolt" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweet-bolt ") || strings.HasPrefix(trimmed, "sweet-bolt	") {
		return shellQuote(install) + trimmed[len("sweet-bolt"):]
	}
	return raw
}

// resolveSweetBolt starts Sweet on the Pi-Bolt runtime and restores the newest
// conversation in the pane's directory with --continue.
func resolveSweetBolt(raw string, command []string) resolvedCommand {
	raw = sweetBoltRestoreCommand(raw)
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" || token == "--session" || strings.HasPrefix(token, "--session=") {
			return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
		}
	}
	restore := strings.TrimSpace(raw + " --continue")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
}

// withShellFallback keeps a pane alive after the agent it runs exits: the raw
// command ends by replacing itself with an interactive login shell, so the
// pane comes back to a prompt instead of closing with the agent. A pane is a
// shell first; the agent is only what runs on top of it.
func withShellFallback(command []string) []string {
	raw, ok := rawCommand(command)
	if !ok || len(command) < 3 || strings.TrimSpace(raw) == "" {
		return command
	}
	return replaceRaw(raw+" ; exec "+shellQuote(loginShell())+" -l", command)
}

// agentCommandName is the first command word of a shell command, unquoted,
// so an agent launched from a quoted path is still recognised by name.
func agentCommandName(raw string) string {
	raw = strings.TrimSpace(raw)
	var tok string
	switch {
	case strings.HasPrefix(raw, "'"):
		// A shell single-quoted word: '...' with '\'' for an embedded quote.
		rest := raw[1:]
		var b strings.Builder
		for len(rest) > 0 {
			if rest[0] == '\'' {
				if strings.HasPrefix(rest, `'\''`) {
					b.WriteByte('\'')
					rest = rest[4:]
					continue
				}
				break
			}
			b.WriteByte(rest[0])
			rest = rest[1:]
		}
		tok = b.String()
	case strings.HasPrefix(raw, `"`):
		if i := strings.IndexByte(raw[1:], '"'); i >= 0 {
			tok = raw[1 : 1+i]
		} else {
			tok = raw[1:]
		}
	default:
		tok = firstToken(raw)
	}
	return filepath.Base(tok)
}

// agentFromResume is the conversation a saved launch already names.
func agentFromResume(command []string) *agentDetection {
	raw, ok := rawCommand(command)
	if !ok {
		return nil
	}
	fields := strings.Fields(raw)
	kind := agentKind("")
	if agentCommandName(raw) == "sweet-bolt" || isSweetBoltArgs(fields) {
		kind = agentSweetBolt
	} else if agentCommandName(raw) == "sweetest" {
		kind = agentSweetest
	} else {
		return nil
	}
	for i, field := range fields {
		var id string
		switch {
		case field == "--session" && i+1 < len(fields):
			id = strings.Trim(fields[i+1], `'"`)
		case strings.HasPrefix(field, "--session="):
			id = strings.Trim(strings.TrimPrefix(field, "--session="), `'"`)
		}
		if id != "" {
			return &agentDetection{Kind: kind, SessionID: id, Resume: command}
		}
	}
	return nil
}

// paneRunsAgent reports whether the pane's own command is an agent, rather
// than a shell an agent runs inside.
func paneRunsAgent(command []string) bool {
	raw, ok := rawCommand(command)
	if !ok {
		return false
	}
	return agentNamed(agentCommandName(raw)) != ""
}

// paneRunsSweet reports whether the pane's own command launches Sweet.
func paneRunsSweet(command []string) bool {
	raw, ok := rawCommand(command)
	if !ok {
		return false
	}
	return agentNamed(agentCommandName(raw)) == agentSweetBolt || isSweetBoltArgs(strings.Fields(raw))
}

// stopAgentGroup ends the process group an agent runs in, so git can move
// the files it was working on. SIGINT is what Ctrl-C sends; the escalation
// covers a turn that ignores it and an agent that ignores both.
func stopAgentGroup(group int) bool {
	if group <= 0 {
		return true
	}
	for _, sig := range []unix.Signal{unix.SIGINT, unix.SIGINT, unix.SIGHUP, unix.SIGKILL} {
		if err := unix.Kill(-group, sig); err != nil {
			// ESRCH: the group is already gone.
			return true
		}
		if waitGroupGone(group, 700*time.Millisecond) {
			return true
		}
	}
	return !groupAlive(group)
}

func groupAlive(group int) bool {
	return unix.Kill(-group, 0) == nil
}

func waitGroupGone(group int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !groupAlive(group) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// rawCommand is the raw string of a `shell -lc "..."` wrapper.
func rawCommand(command []string) (string, bool) {
	if len(command) < 3 {
		if len(command) == 1 {
			return command[0], true
		}
		return "", false
	}
	switch filepath.Base(command[0]) {
	case "zsh", "bash", "sh", "fish", "dash":
	default:
		return "", false
	}
	if command[1] != "-lc" && command[1] != "-c" {
		return "", false
	}
	return command[2], true
}

func replaceRaw(raw string, command []string) []string {
	if len(command) < 3 {
		return []string{raw}
	}
	out := append([]string(nil), command...)
	out[2] = raw
	return out
}

func firstToken(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// foregroundGroupOf returns the PTY's foreground process group, 0 if gone.
func foregroundGroupOf(fd uintptr) int {
	n, err := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	if err != nil {
		return 0
	}
	return n
}

type processSnapshot struct {
	pid  int
	ppid int
	pgid int
	path string
	args []string
}

func snapshotOf(pid int) (processSnapshot, bool) {
	kinfo, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return processSnapshot{}, false
	}
	path, args := procArgs(pid)
	if path == "" && len(args) > 0 {
		path = args[0]
	}
	return processSnapshot{
		pid:  int(kinfo.Proc.P_pid),
		ppid: int(kinfo.Eproc.Ppid),
		pgid: int(kinfo.Eproc.Pgid),
		path: path,
		args: args,
	}, true
}

// snapshotsInGroup lists every process in pgid, for `shell -lc "agent"`,
// where the group leader is the shell and the agent is one level down.
func snapshotsInGroup(pgid int) []processSnapshot {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	var out []processSnapshot
	for _, k := range all {
		if int(k.Eproc.Pgid) != pgid || k.Proc.P_pid <= 0 {
			continue
		}
		if snap, ok := snapshotOf(int(k.Proc.P_pid)); ok {
			out = append(out, snap)
		}
	}
	return out
}

// procArgs parses KERN_PROCARGS2: argc, the executable path, then argv.
func procArgs(pid int) (string, []string) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) <= 4 {
		return "", nil
	}
	argc := int(int32(binary.LittleEndian.Uint32(raw[:4])))
	if argc <= 0 {
		return "", nil
	}
	i := 4
	for i < len(raw) && raw[i] != 0 {
		i++
	}
	path := string(raw[4:i])
	for i < len(raw) && raw[i] == 0 {
		i++
	}
	var args []string
	for n := 0; n < argc && i < len(raw); n++ {
		end := i
		for end < len(raw) && raw[end] != 0 {
			end++
		}
		args = append(args, string(raw[i:end]))
		i = end + 1
	}
	return path, args
}

func detectAgent(pgid int, fallbackCWD string) *agentDetection {
	if pgid <= 0 {
		return nil
	}
	var candidates []processSnapshot
	if leader, ok := snapshotOf(pgid); ok && kindOf(leader) != "" {
		candidates = []processSnapshot{leader}
	} else {
		candidates = snapshotsInGroup(pgid)
	}
	return detectAgentInCandidates(candidates, fallbackCWD)
}

// detectAgentInCandidates turns the processes of one foreground group into
// the agent running there.
func detectAgentInCandidates(candidates []processSnapshot, fallbackCWD string) *agentDetection {
	_ = fallbackCWD
	for _, proc := range candidates {
		switch kindOf(proc) {
		case agentSweetBolt:
			return &agentDetection{Kind: agentSweetBolt, Resume: shellCommand(sweetBoltLaunchRaw() + " --continue")}
		case agentSweetest:
			return &agentDetection{Kind: agentSweetest, Resume: shellCommand(sweetestLaunchRaw())}
		}
	}
	return nil
}

func kindOf(proc processSnapshot) agentKind {
	if isSweetBoltArgs(proc.args) || strings.Contains(filepath.ToSlash(proc.path), "/sweet-bolt/") {
		return agentSweetBolt
	}
	if k := agentNamed(filepath.Base(proc.path)); k != "" {
		return k
	}
	if len(proc.args) > 0 {
		if k := agentNamed(filepath.Base(proc.args[0])); k != "" {
			return k
		}
	}
	return ""
}

// isSweetBoltArgs reports whether a process is Sweet launched on the Pi-Bolt
// runtime (--pi .../sweet-bolt/pi-bolt/pi) or the sweet-bolt launcher itself.
func isSweetBoltArgs(args []string) bool {
	for _, arg := range args {
		base := filepath.Base(arg)
		if base == "sweet-bolt" || strings.Contains(filepath.ToSlash(arg), "/sweet-bolt/") {
			return true
		}
	}
	return false
}

func agentNamed(name string) agentKind {
	switch strings.ToLower(name) {
	case "sweet-bolt":
		return agentSweetBolt
	case "sweetest":
		return agentSweetest
	}
	return ""
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}
