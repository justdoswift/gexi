package main

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Agent tracking notices an agent running in the pane's foreground process
// group and turns it into a command that resumes the same conversation next
// launch.

type agentKind string

const (
	agentClaude    agentKind = "claude"
	agentCodex     agentKind = "codex"
	agentOmp       agentKind = "omp"
	agentDevin     agentKind = "devin"
	agentGrok      agentKind = "grok"
	agentDroid     agentKind = "droid"
	agentPerch     agentKind = "perch"
	agentPi        agentKind = "pi"
	agentSweet     agentKind = "sweet"
	agentSweetPig  agentKind = "sweet-pig"
	agentSweetGo   agentKind = "sweet-go"
	agentSweetBolt agentKind = "sweet-bolt"
	agentSweetBlood agentKind = "sweet-blood"
	agentAmp       agentKind = "amp"
	agentDim       agentKind = "dim"
)

type agentDetection struct {
	Kind      agentKind
	SessionID string
	Resume    []string
}

// agentKinds is the agents the new-session menu offers, in the order a new
// worktree session starts them. Sweet, its isolated PiG runtime, the Go
// runtime and the Pi-Bolt runtime are offered; the other kinds stay
// detectable for existing panes.
func agentKinds() []agentKind {
	return []agentKind{agentSweet, agentSweetPig, agentSweetGo, agentSweetBolt, agentSweetBlood}
}

// name is the agent's product name. Chrome shows it instead of the terminal
// title, which carries the agent's spinner glyph.
func (k agentKind) name() string {
	switch k {
	case agentClaude:
		return "Claude Code"
	case agentCodex:
		return "Codex"
	case agentOmp:
		return "omp"
	case agentDevin:
		return "Devin"
	case agentGrok:
		return "Grok"
	case agentDroid:
		return "Droid"
	case agentPerch:
		return "Perch"
	case agentPi:
		return "Pi"
	case agentSweet:
		return "Sweet"
	case agentSweetPig:
		return "sweet-pig"
	case agentSweetGo:
		return "sweet-go"
	case agentSweetBolt:
		return "sweet-bolt"
	case agentSweetBlood:
		return "sweet-blood"
	case agentAmp:
		return "Amp"
	case agentDim:
		return "Dim"
	}
	return string(k)
}

// launch is the command that opens a fresh conversation with the agent, for
// a pane that moves into a worktree while the agent runs. Its flags, such as
// a model or permission mode, are not carried: only the kind is known here.
func (k agentKind) launch() []string {
	switch k {
	case agentPi:
		return shellCommand(piLaunchCommand())
	case agentDim:
		return shellCommand(dimCommand)
	case agentSweet:
		return shellCommand(sweetLaunchRaw())
	case agentSweetPig:
		return shellCommand(sweetPigLaunchRaw())
	case agentSweetGo:
		return shellCommand(sweetGoLaunchRaw())
	case agentSweetBolt:
		return shellCommand(sweetBoltLaunchRaw())
	case agentSweetBlood:
		return shellCommand(sweetBloodLaunchRaw())
	case agentClaude, agentCodex, agentOmp, agentDevin, agentGrok, agentDroid, agentPerch, agentAmp:
		return shellCommand(string(k))
	}
	return nil
}

// resume is the command that brings back a session an event reported. Amp
// names a thread by id, so the pane can return to the exact conversation it
// had even when several panes share one checkout.
func (k agentKind) resume(session string) []string {
	session = strings.TrimSpace(session)
	if session == "" {
		return nil
	}
	switch k {
	case agentAmp:
		return shellCommand("amp threads continue " + shellQuote(session))
	case agentSweet:
		return shellCommand(sweetLaunchRaw() + " --session " + shellQuote(session))
	case agentSweetPig:
		return shellCommand(sweetPigLaunchRaw() + " --session " + shellQuote(session))
	case agentSweetGo:
		return shellCommand(sweetGoLaunchRaw() + " --session " + shellQuote(session))
	case agentSweetBolt:
		return shellCommand(sweetBoltLaunchRaw() + " --session " + shellQuote(session))
	case agentSweetBlood:
		return shellCommand(sweetBloodLaunchRaw() + " --session " + shellQuote(session))
	case agentDim:
		return shellCommand(dimResumeCommand(session))
	}
	return nil
}

type resolvedCommand struct {
	launch  []string
	restore []string
}

// resolveAgentCommand injects a session id for Claude Code at launch, so the
// pane can restore with --resume later.
func resolveAgentCommand(command []string) resolvedCommand {
	raw, ok := rawCommand(command)
	if !ok {
		return resolvedCommand{command, command}
	}
	switch agentCommandName(raw) {
	case "claude":
		return resolveClaude(raw, command)
	case "codex":
		return resolveCodex(raw, command)
	case "omp", "devin", "grok":
		return resolveContinuing(raw, command, "--continue", "--continue", "-c")
	case "pi":
		return resolvePi(raw, command)
	case "sweet":
		return resolveSweetSessionOwner(resolveSweet(raw, command))
	case "sweet-pig":
		return resolveSweetSessionOwner(resolveSweetPig(raw, command))
	case "sweet-go":
		return resolveSweetSessionOwner(resolveSweetGo(raw, command))
	case "sweet-bolt":
		return resolveSweetSessionOwner(resolveSweetBolt(raw, command))
	case "sweet-blood":
		return resolveSweetSessionOwner(resolveSweetBlood(raw, command))
	case "amp":
		return resolveAmp(raw, command)
	case "droid":
		return resolveDroid(raw, command)
	}
	return resolvedCommand{command, command}
}

// sweetPigAgentDir is where the isolated sweet-pig runtime keeps its Pi
// agent state (settings, auth and sessions).
func sweetPigAgentDir() string {
	if home := strings.TrimSpace(os.Getenv("SWEET_PIG_HOME")); home != "" {
		return filepath.Join(home, "home", "agent")
	}
	return filepath.Join(homeDir(), ".local", "share", "sweet-pig", "home", "agent")
}

// sessionIDInStore reports whether a session with this id exists under the
// agent directory's sessions tree.
func sessionIDInStore(id, agentDir string) bool {
	if id == "" || agentDir == "" {
		return false
	}
	found := false
	_ = filepath.WalkDir(filepath.Join(agentDir, "sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == id+".jsonl" || strings.HasSuffix(name, "_"+id+".jsonl") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// sweetSessionOwner picks the runtime whose session store actually holds the
// conversation. sweet-pig has its own store; sweet, sweet-go and sweet-bolt
// share Pi's. It returns "" when the pane's current runtime already owns the
// session or when no store knows it.
func sweetSessionOwner(kind agentKind, id string) agentKind {
	id = strings.TrimSpace(id)
	if id == "" || !sweetFamily(kind) {
		return ""
	}
	if kind == agentSweetPig {
		if sessionIDInStore(id, sweetPigAgentDir()) {
			return ""
		}
		if sessionIDInStore(id, piAgentDir()) {
			return agentSweet
		}
		return ""
	}
	if sessionIDInStore(id, piAgentDir()) {
		return ""
	}
	if sessionIDInStore(id, sweetPigAgentDir()) {
		return agentSweetPig
	}
	return ""
}

func sweetLauncherFor(kind agentKind) string {
	switch kind {
	case agentSweetPig:
		return sweetPigLaunchRaw()
	case agentSweetGo:
		return sweetGoLaunchRaw()
	case agentSweetBolt:
		return sweetBoltLaunchRaw()
	case agentSweetBlood:
		return sweetBloodLaunchRaw()
	}
	return sweetLaunchRaw()
}

// replaceFirstWord swaps the launcher word of a raw shell command, keeping
// the rest of the line (session id, model flags) intact.
func replaceFirstWord(raw, word string) string {
	s := strings.TrimSpace(raw)
	i := 0
	switch {
	case strings.HasPrefix(s, "'"):
		i = 1
		for i < len(s) {
			if s[i] == '\'' {
				if strings.HasPrefix(s[i:], `'\''`) {
					i += 4
					continue
				}
				i++
				break
			}
			i++
		}
	case strings.HasPrefix(s, `"`):
		i = 1
		for i < len(s) {
			if s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if s[i] == '"' {
				i++
				break
			}
			i++
		}
	default:
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
	}
	rest := strings.TrimLeft(s[i:], " \t")
	if rest == "" {
		return word
	}
	return word + " " + rest
}

// resolveSweetSessionOwner corrects a saved Sweet-family restore command whose
// session id lives in another runtime's store, so a pane saved as plain sweet
// with a sweet-pig conversation reopens on sweet-pig instead of failing.
func resolveSweetSessionOwner(res resolvedCommand) resolvedCommand {
	fix := func(cmd []string) []string {
		raw, ok := rawCommand(cmd)
		if !ok {
			return cmd
		}
		det := agentFromResume([]string{raw})
		if det == nil || det.SessionID == "" || !sweetFamily(det.Kind) {
			return cmd
		}
		owner := sweetSessionOwner(det.Kind, det.SessionID)
		if owner == "" {
			return cmd
		}
		return replaceRaw(replaceFirstWord(raw, sweetLauncherFor(owner)), cmd)
	}
	res.launch = fix(res.launch)
	res.restore = fix(res.restore)
	return res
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

func resolveClaude(raw string, command []string) resolvedCommand {
	// The user's own settings carry the hooks after installGlobalClaudeHooks,
	// so every claude in a pane reports events — one gexi launched and one the
	// user typed alike. Only when that file could not be written does a
	// launch fall back to a private settings file.
	settings := ""
	if !globalHooksInstalled && !strings.Contains(raw, "--settings") {
		if hooks, err := installClaudeHooks(); err == nil {
			settings = " --settings " + shellQuote(hooks)
		}
	}
	if strings.Contains(raw, "--resume") || strings.Contains(raw, "--continue") || strings.Contains(raw, " -c ") {
		if settings == "" {
			return resolvedCommand{command, command}
		}
		launch := raw + settings
		return resolvedCommand{replaceRaw(launch, command), replaceRaw(launch, command)}
	}
	id := newID()
	launch := raw + " --session-id " + id + settings
	restore := strings.Replace(launch, "--session-id "+id, "--resume "+id, 1)
	return resolvedCommand{replaceRaw(launch, command), replaceRaw(restore, command)}
}

func resolveCodex(raw string, command []string) resolvedCommand {
	if strings.Contains(raw, " resume") || strings.HasSuffix(strings.TrimSpace(raw), "resume") {
		return resolvedCommand{command, command}
	}
	return resolvedCommand{command, replaceRaw("codex resume --last", command)}
}

// resolvePi starts Pi with gexi's event extension, and restores it from the
// conversation's own file on top of the same flags. The extension is
// additive (-e can be repeated), so the user's own extensions stay loaded.
//
// A continued conversation is restored before Pi's editor takes input, and
// the first message typed in that window never raises Pi's input event: the
// message runs, but gexi hears no turn and the sidebar shows no loader. A
// conversation named by file starts ready, so --continue is replaced by
// --session when the file is known.
func resolvePi(raw string, command []string) resolvedCommand {
	continues := piContinues(raw)
	launch := raw
	if path, err := installPiEvents(); err == nil {
		launch = strings.TrimSpace(raw + " -e " + shellQuote(path))
	}
	restore := launch
	if !continues {
		restore = strings.TrimSpace(launch + " --continue")
	}
	return resolvedCommand{replaceRaw(launch, command), replaceRaw(restore, command)}
}

// replacePiContinue names Pi's conversation by its file instead of letting
// --continue restore it, for a command resolved before the pane's folder was
// known. It reports whether it changed anything.
func replacePiContinue(raw, dir string) (string, bool) {
	if !piContinues(raw) || dir == "" || strings.Contains(raw, "--session") {
		return raw, false
	}
	session := newestPiSession(dir)
	if session == "" {
		return raw, false
	}
	return replacePiFlags(raw, "--session "+shellQuote(session)), true
}

// piContinues reports whether a Pi command line restores a conversation with
// --continue or its short form.
func piContinues(raw string) bool {
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" {
			return true
		}
	}
	return false
}

// replacePiFlags rewrites a Pi command line: every --continue/-c drops out
// and flags take their place.
func replacePiFlags(raw, flags string) string {
	var kept []string
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" {
			continue
		}
		kept = append(kept, token)
	}
	return strings.Join(append(kept, flags), " ")
}

// sweetExecutable finds the separately installed Sweet: SWEET_BIN when set,
// the managed install under ~/.local/share/sweet (or SWEET_INSTALL_ROOT),
// then ~/.local/bin, and finally the sweet on PATH. Gexi does not bundle
// Sweet; Settings › Agent installs and updates it from its own release
// channel.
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

// sweetLaunchRaw is sweet's shell command word: the installed path quoted
// for the shell, or the bare name on PATH.
func sweetLaunchRaw() string {
	if path := sweetExecutable(); path != "sweet" {
		return shellQuote(path)
	}
	return "sweet"
}

// sweetPigExecutable finds the isolated Sweet PiG launcher: SWEET_PIG_BIN when
// set, the managed ~/.local/share/sweet-pig wrapper, ~/.local/bin/sweet-pig,
// then the bare name on PATH.
func sweetPigExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEET_PIG_BIN")); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		for _, candidate := range []string{
			filepath.Join(home, ".local", "share", "sweet-pig", "bin", "sweet-pig"),
			filepath.Join(home, ".local", "bin", "sweet-pig"),
		} {
			if path := sweetAt(candidate); path != "" {
				return path
			}
		}
	}
	return "sweet-pig"
}

// sweetPigLaunchRaw is the isolated Sweet PiG launcher as a shell word.
func sweetPigLaunchRaw() string {
	if path := sweetPigExecutable(); path != "sweet-pig" {
		return shellQuote(path)
	}
	return "sweet-pig"
}

// sweetPigRestoreCommand points a saved bare sweet-pig command at the
// installed launcher, so restoring a pane does not depend on the shell PATH.
func sweetPigRestoreCommand(raw string) string {
	install := sweetPigExecutable()
	if install == "sweet-pig" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweet-pig" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweet-pig ") || strings.HasPrefix(trimmed, "sweet-pig\t") {
		return shellQuote(install) + trimmed[len("sweet-pig"):]
	}
	return raw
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

// sweetRestoreCommand points a saved bare sweet command at the installed
// launcher, so a restored pane starts even when ~/.local/bin is not on the
// shell's PATH.
func sweetRestoreCommand(raw string) string {
	install := sweetExecutable()
	if install == "sweet" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweet" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweet ") || strings.HasPrefix(trimmed, "sweet\t") {
		return shellQuote(install) + trimmed[len("sweet"):]
	}
	return raw
}

// resolveSweet starts sweet as typed and restores the newest conversation in
// the pane's directory with --continue. Sweet keeps its conversation in Pi's
// session store, so --continue is all the pane needs to bring it back.
func resolveSweet(raw string, command []string) resolvedCommand {
	raw = sweetRestoreCommand(raw)
	restore := raw
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" || token == "--session" || strings.HasPrefix(token, "--session=") {
			return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
		}
	}
	restore = strings.TrimSpace(raw + " --continue")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
}

// resolveSweetPig starts the isolated Sweet PiG launcher and restores the
// newest conversation in the pane's directory with --continue.
func resolveSweetPig(raw string, command []string) resolvedCommand {
	raw = sweetPigRestoreCommand(raw)
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" || token == "--session" || strings.HasPrefix(token, "--session=") {
			return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
		}
	}
	restore := strings.TrimSpace(raw + " --continue")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
}

// sweetGoExecutable finds the Sweet TUI launcher for the sweet-go runtime:
// SWEET_GO_BIN when set, ~/.local/bin/sweet-go, then the bare name on PATH.
// The RPC runtime itself lives at ~/.local/share/sweet-go/bin/sweet-go.
func sweetGoExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEET_GO_BIN")); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if path := sweetAt(filepath.Join(home, ".local", "bin", "sweet-go")); path != "" {
			return path
		}
	}
	return "sweet-go"
}

func sweetGoLaunchRaw() string {
	if path := sweetGoExecutable(); path != "sweet-go" {
		return shellQuote(path)
	}
	return "sweet-go"
}

func sweetGoRestoreCommand(raw string) string {
	install := sweetGoExecutable()
	if install == "sweet-go" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweet-go" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweet-go ") || strings.HasPrefix(trimmed, "sweet-go\t") {
		return shellQuote(install) + trimmed[len("sweet-go"):]
	}
	return raw
}

// resolveSweetGo starts Sweet on the sweet-go runtime and restores the newest
// conversation in the pane's directory with --continue.
func resolveSweetGo(raw string, command []string) resolvedCommand {
	raw = sweetGoRestoreCommand(raw)
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" || token == "--session" || strings.HasPrefix(token, "--session=") {
			return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
		}
	}
	restore := strings.TrimSpace(raw + " --continue")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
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
	if strings.HasPrefix(trimmed, "sweet-bolt ") || strings.HasPrefix(trimmed, "sweet-bolt\t") {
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

// sweetBloodExecutable finds the sweet-blood launcher: SWEET_BLOOD_BIN when
// set, the managed ~/.local/share/sweet-blood wrapper, ~/.local/bin/sweet-blood,
// then the bare name on PATH.
func sweetBloodExecutable() string {
	if path := strings.TrimSpace(os.Getenv("SWEET_BLOOD_BIN")); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		for _, candidate := range []string{
			filepath.Join(home, ".local", "share", "sweet-blood", "bin", "sweet-blood"),
			filepath.Join(home, ".local", "bin", "sweet-blood"),
		} {
			if path := sweetAt(candidate); path != "" {
				return path
			}
		}
	}
	return "sweet-blood"
}

func sweetBloodLaunchRaw() string {
	if path := sweetBloodExecutable(); path != "sweet-blood" {
		return shellQuote(path)
	}
	return "sweet-blood"
}

func sweetBloodRestoreCommand(raw string) string {
	install := sweetBloodExecutable()
	if install == "sweet-blood" {
		return raw
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "sweet-blood" {
		return shellQuote(install)
	}
	if strings.HasPrefix(trimmed, "sweet-blood ") || strings.HasPrefix(trimmed, "sweet-blood\t") {
		return shellQuote(install) + trimmed[len("sweet-blood"):]
	}
	return raw
}

// resolveSweetBlood starts Sweet on the sweet-blood runtime and restores the
// newest conversation in the pane's directory with --continue.
func resolveSweetBlood(raw string, command []string) resolvedCommand {
	raw = sweetBloodRestoreCommand(raw)
	for _, token := range strings.Fields(raw) {
		if token == "--continue" || token == "-c" || token == "--session" || strings.HasPrefix(token, "--session=") {
			return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
		}
	}
	restore := strings.TrimSpace(raw + " --continue")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
}

// resolveAmp starts Amp as the user typed it and restores the newest thread
// in the pane's directory. Amp has no launch flag that names a new thread, so
// the exact id arrives later from gexi's plugin and replaces this fallback.
func resolveAmp(raw string, command []string) resolvedCommand {
	if ampContinues(raw) {
		return resolvedCommand{command, command}
	}
	restore := strings.TrimSpace(raw + " threads continue --last")
	return resolvedCommand{command, replaceRaw(restore, command)}
}

// ampContinues reports whether the command already resumes a thread, either
// as `amp threads continue` or through Amp's `amp last` alias.
func ampContinues(raw string) bool {
	fields := strings.Fields(raw)
	if len(fields) > 1 && fields[1] == "last" {
		return true
	}
	for i, token := range fields {
		switch token {
		case "threads", "thread", "t":
			if i+1 < len(fields) && (fields[i+1] == "continue" || fields[i+1] == "c") {
				return true
			}
		}
	}
	return false
}

// agentFromResume is the conversation a saved launch already names. Amp is
// the only agent whose resume command carries the exact thread, so a restored
// pane can show its mark and keep the thread before the process is detected.
func agentFromResume(command []string) *agentDetection {
	raw, ok := rawCommand(command)
	if !ok {
		return nil
	}
	name := agentCommandName(raw)
	if name == "sweet" || name == "sweet-pig" || name == "sweet-go" || name == "sweet-bolt" || name == "sweet-blood" {
		kind := agentSweet
		if name == "sweet-pig" {
			kind = agentSweetPig
		} else if name == "sweet-go" {
			kind = agentSweetGo
		} else if name == "sweet-bolt" {
			kind = agentSweetBolt
		} else if name == "sweet-blood" {
			kind = agentSweetBlood
		}
		fields := strings.Fields(raw)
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
	}
	id := ampThreadID(raw)
	if id == "" {
		return nil
	}
	return &agentDetection{Kind: agentAmp, SessionID: id, Resume: command}
}

// ampThreadID reads the thread from `amp threads continue <id>`. The `--last`
// fallback names no thread and returns "".
func ampThreadID(raw string) string {
	fields := strings.Fields(raw)
	for i := 0; i+2 < len(fields); i++ {
		switch fields[i] {
		case "threads", "thread", "t":
		default:
			continue
		}
		if fields[i+1] != "continue" && fields[i+1] != "c" {
			continue
		}
		id := strings.Trim(fields[i+2], `'"`)
		if strings.HasPrefix(id, "T-") && isUUID(id[2:]) {
			return id
		}
	}
	return ""
}

// resolveDroid starts Droid with gexi's hook settings as a runtime overlay,
// and restores the newest session in the pane's directory with
// `--resume --last` on top of the same flags. The overlay is injected only
// into a Droid gexi launches: the user's own configuration is never written.
// `--settings` is a runtime flag for both the interactive command and its
// subcommands, so it goes right after `droid`, before `resume`.
func resolveDroid(raw string, command []string) resolvedCommand {
	if !strings.Contains(raw, "--settings") {
		if hooks, err := installDroidHooks(); err == nil {
			raw = withLeadingFlag(raw, "--settings "+shellQuote(hooks))
		}
	}
	if droidContinues(raw) {
		return resolvedCommand{replaceRaw(raw, command), replaceRaw(raw, command)}
	}
	restore := strings.TrimSpace(raw + " --resume --last")
	return resolvedCommand{replaceRaw(raw, command), replaceRaw(restore, command)}
}

// droidRestoreCommand is the command a pane saves for Droid: the newest
// conversation in the pane's directory, carried by the same hooks overlay the
// launch used. Droid reports nothing without --settings, so a restore that
// dropped it came back with no events and no sidebar loader.
func droidRestoreCommand() string {
	raw := "droid"
	if hooks, err := installDroidHooks(); err == nil {
		raw = withLeadingFlag(raw, "--settings "+shellQuote(hooks))
	}
	return raw + " --resume --last"
}

// droidContinues reports whether the command already resumes a conversation,
// as `droid --resume`, `droid -r`, or `droid resume`.
func droidContinues(raw string) bool {
	for _, token := range strings.Fields(raw) {
		switch {
		case token == "--resume", token == "-r", token == "resume",
			strings.HasPrefix(token, "--resume="):
			return true
		}
	}
	return false
}

// withLeadingFlag puts a flag right after the command word, where a CLI's
// options and subcommands both accept it: `droid --settings <file> resume`.
func withLeadingFlag(raw, flag string) string {
	raw = strings.TrimSpace(raw)
	flag = strings.TrimSpace(flag)
	if raw == "" || flag == "" {
		return raw
	}
	token := firstToken(raw)
	if token == "" || !strings.HasPrefix(raw, token) {
		return raw + " " + flag
	}
	return token + " " + flag + strings.TrimPrefix(raw, token)
}

// resolveContinuing appends the flags that resume the newest session in the
// pane's directory. Flags are added to the command rather than replacing it,
// so model and permission flags survive the restore.
func resolveContinuing(raw string, command []string, add string, already ...string) resolvedCommand {
	for _, token := range strings.Fields(raw) {
		for _, flag := range already {
			if token == flag || strings.HasPrefix(token, flag+"=") {
				return resolvedCommand{command, command}
			}
		}
	}
	restore := strings.TrimSpace(raw + " " + add)
	return resolvedCommand{command, replaceRaw(restore, command)}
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

// paneRunsSweet reports whether the pane's own command launches Sweet,
// whether written as the bare name, the installed path, or the isolated PiG
// launcher.
func paneRunsSweet(command []string) bool {
	raw, ok := rawCommand(command)
	if !ok {
		return false
	}
	name := agentCommandName(raw)
	return name == "sweet" || name == "sweet-pig" || name == "sweet-go" || name == "sweet-bolt" || name == "sweet-blood"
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
// the agent running there. Sweet runs Pi as a child in the same group; the
// kernel's process table is not ordered by process age, so prefer Sweet over
// its Pi child explicitly instead of relying on which comes first.
func detectAgentInCandidates(candidates []processSnapshot, fallbackCWD string) *agentDetection {
	for _, proc := range candidates {
		switch kindOf(proc) {
		case agentSweet:
			return &agentDetection{Kind: agentSweet, Resume: shellCommand(sweetLaunchRaw() + " --continue")}
		case agentSweetPig:
			return &agentDetection{Kind: agentSweetPig, Resume: shellCommand(sweetPigLaunchRaw() + " --continue")}
		case agentSweetGo:
			return &agentDetection{Kind: agentSweetGo, Resume: shellCommand(sweetGoLaunchRaw() + " --continue")}
		case agentSweetBolt:
			return &agentDetection{Kind: agentSweetBolt, Resume: shellCommand(sweetBoltLaunchRaw() + " --continue")}
		case agentSweetBlood:
			return &agentDetection{Kind: agentSweetBlood, Resume: shellCommand(sweetBloodLaunchRaw() + " --continue")}
		}
	}
	for _, proc := range candidates {
		switch kindOf(proc) {
		case agentClaude:
			id := sessionIDFromArgs(proc.args)
			if id == "" {
				id = newestClaudeSessionID(fallbackCWD)
			}
			if id == "" {
				return nil
			}
			return &agentDetection{Kind: agentClaude, SessionID: id, Resume: shellCommand("claude --resume " + id)}
		case agentCodex:
			return &agentDetection{Kind: agentCodex, Resume: shellCommand("codex resume --last")}
		case agentOmp:
			return &agentDetection{Kind: agentOmp, Resume: shellCommand("omp --continue")}
		case agentDevin:
			return &agentDetection{Kind: agentDevin, Resume: shellCommand("devin --continue")}
		case agentGrok:
			return &agentDetection{Kind: agentGrok, Resume: shellCommand("grok --continue")}
		case agentDroid:
			// A restored droid runs from a command the pane saved, not from
			// resolveDroid, so the hooks overlay has to be put back here:
			// without --settings a resumed droid reports no events at all.
			return &agentDetection{Kind: agentDroid, Resume: shellCommand(droidRestoreCommand())}
		case agentPerch:
			// Perch keeps one conversation per directory, keyed by the working
			// directory itself, so the bare command resumes it: no session id
			// to carry, and none to go stale.
			return &agentDetection{Kind: agentPerch, Resume: shellCommand("perch")}
		case agentPi:
			// Pi keys sessions by directory. It is named by file rather than
			// --continue so a restored conversation takes its first message
			// with its input events intact (see piResumeCommand).
			return &agentDetection{Kind: agentPi, Resume: shellCommand(piResumeCommand(fallbackCWD))}
		case agentSweet, agentSweetPig, agentSweetGo, agentSweetBolt, agentSweetBlood:
			// Already handled above, ahead of the Pi child it runs.
			continue
		case agentAmp:
			// Amp remembers the last thread for a checkout; the plugin's
			// session event replaces this with the exact thread id once the
			// conversation knows it.
			return &agentDetection{Kind: agentAmp, Resume: shellCommand("amp threads continue --last")}
		case agentDim:
			// Dim names a session by id and has no "the last one here" flag,
			// so the id comes from the pane's own --resume, or from the last
			// session dim wrote for this directory.
			id := sessionIDFromArgs(proc.args)
			if id == "" {
				id = newestDimSessionID(fallbackCWD)
			}
			if id == "" {
				return &agentDetection{Kind: agentDim}
			}
			return &agentDetection{Kind: agentDim, SessionID: id, Resume: shellCommand(dimResumeCommand(id))}
		}
	}
	return nil
}

func kindOf(proc processSnapshot) agentKind {
	if kind := agentNamed(filepath.Base(proc.path)); kind != "" {
		if kind == agentSweet && isSweetPigArgs(proc.args) {
			return agentSweetPig
		}
		if kind == agentSweet && isSweetGoArgs(proc.args) {
			return agentSweetGo
		}
		if kind == agentSweet && isSweetBoltArgs(proc.args) {
			return agentSweetBolt
		}
		if kind == agentSweet && isSweetBloodArgs(proc.args) {
			return agentSweetBlood
		}
		return kind
	}
	// A launcher or symlink may sit in front of the real binary (omp, for
	// one, runs from a versioned Tern executable), so check argv[0] too.
	if len(proc.args) > 0 {
		if kind := agentNamed(filepath.Base(proc.args[0])); kind != "" {
			if kind == agentSweet && isSweetPigArgs(proc.args) {
				return agentSweetPig
			}
			if kind == agentSweet && isSweetGoArgs(proc.args) {
				return agentSweetGo
			}
			if kind == agentSweet && isSweetBoltArgs(proc.args) {
				return agentSweetBolt
			}
			if kind == agentSweet && isSweetBloodArgs(proc.args) {
				return agentSweetBlood
			}
			return kind
		}
	}
	// Perch is a Node program: the process is `node .../bin/perch`, so the
	// binary and argv[0] are both node. The script it runs is the only place
	// its name appears.
	if perchScript(proc.args) != "" {
		return agentPerch
	}
	// Pi is a Node program too, running the package's bundled cli.js through
	// the bin/pi shim.
	if piScript(proc.args) != "" {
		return agentPi
	}
	if isSweetPigArgs(proc.args) {
		return agentSweetPig
	}
	if isSweetGoArgs(proc.args) {
		return agentSweetGo
	}
	if isSweetBoltArgs(proc.args) {
		return agentSweetBolt
	}
	if isSweetBloodArgs(proc.args) {
		return agentSweetBlood
	}
	return ""
}

// isSweetPigArgs reports whether a process is the isolated Sweet PiG runtime:
// Sweet launched with --pi .../pig-sweet, or PiG itself running the harness
// under the sweet-pig directory.
func isSweetPigArgs(args []string) bool {
	for _, arg := range args {
		base := filepath.Base(arg)
		if base == "pig-sweet" || base == "sweet-pig" {
			return true
		}
		if strings.Contains(filepath.ToSlash(arg), "/sweet-pig/") {
			return true
		}
	}
	return false
}

// isSweetGoArgs reports whether a process is Sweet launched on the sweet-go
// runtime (--pi .../sweet-go) or the sweet-go runtime binary itself.
func isSweetGoArgs(args []string) bool {
	for _, arg := range args {
		if filepath.Base(arg) == "sweet-go" || strings.Contains(filepath.ToSlash(arg), "/sweet-go/") {
			return true
		}
	}
	return false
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

func isSweetBloodArgs(args []string) bool {
	for _, arg := range args {
		base := filepath.Base(arg)
		if base == "sweet-blood" || base == "pi-blood-harness" || base == "pi-blood" || strings.Contains(filepath.ToSlash(arg), "/sweet-blood/") {
			return true
		}
	}
	return false
}

// perchScript returns the Perch script among a node process's arguments, or
// "" when the process is not Perch. The npm shim is `bin/perch`, and the
// package it belongs to is perchai-cli; nothing else is taken for Perch, so a
// node program that merely mentions the word does not match.
func perchScript(args []string) string {
	for i, arg := range args {
		if i > 3 {
			break
		}
		base := filepath.Base(arg)
		if base != "perch" && base != "perch.mjs" {
			continue
		}
		if strings.Contains(arg, "perchai-cli") || strings.HasSuffix(filepath.Dir(arg), "bin") {
			return arg
		}
	}
	return ""
}

// piScript returns the Pi script among a node process's arguments, or ""
// when the process is not Pi. The managed install execs the package's
// bin/pi shim, a symlink to the bundled cli.js; a node program that merely
// has a file named pi does not match.
func piScript(args []string) string {
	for i, arg := range args {
		if i > 3 {
			break
		}
		base := filepath.Base(arg)
		if strings.Contains(arg, "pi-coding-agent") && (base == "cli.js" || base == "pi") {
			return arg
		}
		if base != "pi" && base != "pi.mjs" {
			continue
		}
		dir := filepath.Dir(arg)
		if filepath.Base(dir) == ".bin" || strings.HasSuffix(dir, "/bin") {
			return arg
		}
	}
	return ""
}

func agentNamed(name string) agentKind {
	name = strings.ToLower(name)
	switch {
	case strings.HasPrefix(name, "claude"):
		return agentClaude
	case strings.HasPrefix(name, "codex"):
		return agentCodex
	case name == "omp":
		return agentOmp
	case name == "devin":
		return agentDevin
	case name == "grok":
		return agentGrok
	case name == "droid":
		return agentDroid
	case name == "perch":
		return agentPerch
	case name == "pi":
		return agentPi
	case name == "sweet-go":
		return agentSweetGo
	case name == "sweet-bolt":
		return agentSweetBolt
	case name == "sweet-blood":
		return agentSweetBlood
	case name == "sweet-pig":
		return agentSweetPig
	case name == "sweet":
		return agentSweet
	case name == "amp":
		return agentAmp
	case name == "dima", name == "dimcode", name == "dim-nightly":
		return agentDim
	}
	return ""
}

func sessionIDFromArgs(args []string) string {
	for i, arg := range args {
		for _, flag := range []string{"--resume", "--session-id"} {
			if strings.HasPrefix(arg, flag+"=") {
				value := strings.TrimPrefix(arg, flag+"=")
				if isUUID(value) {
					return value
				}
			}
			if arg == flag && i+1 < len(args) && isUUID(args[i+1]) {
				return args[i+1]
			}
		}
	}
	return ""
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
				return false
			}
		}
	}
	return true
}

// newestClaudeSessionID finds the transcript Claude Code is writing for cwd.
func newestClaudeSessionID(cwd string) string {
	root := filepath.Join(homeDir(), ".claude", "projects")
	if override := os.Getenv("CLAUDE_CONFIG_DIR"); override != "" {
		root = filepath.Join(override, "projects")
	}
	dir := filepath.Join(root, claudeProjectSlug(cwd))

	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type candidate struct {
		id  string
		mod time.Time
	}
	var list []candidate
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		if isUUID(id) {
			list = append(list, candidate{id, info.ModTime()})
		}
	}
	if len(list) == 0 {
		return ""
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod.After(list[j].mod) })
	return list[0].id
}

// claudeProjectSlug is the folder Claude Code files a directory's transcripts
// under: every character that is not a letter, a digit, or a hyphen becomes a
// hyphen. A path with a space is the one that matters here, since gexi keeps
// its own worktrees under "Application Support", and a missing folder there
// left the agent undetected, showing a terminal glyph beside the glyph the
// title already carried.
func claudeProjectSlug(dir string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			return r
		default:
			return '-'
		}
	}, dir)
}

// dimCommand is the launcher the Rust alpha is installed under. The npm
// package ships `dima`, and the nightly channel ships `dim-nightly`; a pane
// that starts fresh is given the documented one, while detection reads the
// binary the pane actually runs.
const dimCommand = "dima"

// dimResumeCommand is how a pane returns to the conversation it had. Dim
// keeps a session by id and has no flag for the last one in a directory, so
// the id is always named.
func dimResumeCommand(session string) string {
	return dimCommand + " --resume " + shellQuote(session)
}

// dimHome is the product home Dim keeps its sessions under, which
// DIMCODE_HOME moves.
func dimHome() string {
	if home := strings.TrimSpace(os.Getenv("DIMCODE_HOME")); home != "" {
		return home
	}
	return filepath.Join(homeDir(), ".dimcode-alpha")
}

// newestDimSessionID finds the session Dim last wrote for cwd, the way
// newestClaudeSessionID finds Claude Code's newest transcript. The home
// records each session's directory and when it last moved in a SQLite
// database, and the system's own sqlite3 answers one indexed query against it
// — the pane needs the id, not a dependency on Dim's storage format, and a
// missing binary or an older schema simply leaves the pane without one.
func newestDimSessionID(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	database := filepath.Join(dimHome(), "rust", "dimcode.sqlite")
	if _, err := os.Stat(database); err != nil {
		return ""
	}
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		return ""
	}
	query := "select session_id from session_catalog where cwd = '" +
		strings.ReplaceAll(cwd, "'", "''") +
		"' order by updated_at_ms desc limit 1;"
	// Read-only, with a short busy timeout: the daemon holds the database
	// while it writes, and a pane must not wait on it.
	out, err := exec.Command(sqlite, "-readonly", "-cmd", ".timeout 500", database, query).Output()
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(out))
	if !isUUID(id) {
		return ""
	}
	return id
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}
