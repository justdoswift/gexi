package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Pi has no hook settings file the way Claude Code does. Its lifecycle
// reaches the window through an extension gexi passes with `-e`; the
// extension speaks the control socket directly rather than running a helper
// binary, so Pi never has to fork gexi to report anything.
const piEventsTemplate = `// Written by gexi. Reports Pi's lifecycle to the window over its control
// socket, the way Claude Code's hooks do.
import { connect } from "node:net";

// report hands one event to the window and resolves with its result.
// turn.start answers with the one-time worktree note, which goes into the
// prompt; every other event only updates the pane's state.
function report(kind: string, message = ""): Promise<any> {
	const socket = process.env.GEXI_SOCKET || "";
	const pane = process.env.GEXI_PANE || "";
	if (!socket || !pane) return Promise.resolve(null);
	const params: any = { kind, agent: "pi", pane };
	if (message) params.message = message;
	return new Promise((resolve) => {
		let settled = false;
		let buffer = "";
		const conn = connect(socket);
		const done = (value: any) => {
			if (settled) return;
			settled = true;
			conn.destroy();
			resolve(value);
		};
		conn.setTimeout(1500, () => done(null));
		conn.on("connect", () => {
			const id = "pi-" + process.pid + "-" + Date.now();
			conn.write(JSON.stringify({ id, method: "event", params }) + "\n");
		});
		conn.on("data", (chunk) => {
			buffer += chunk.toString();
			if (!buffer.includes("\n")) return;
			try {
				done(JSON.parse(buffer.split("\n")[0]).result ?? null);
			} catch {
				done(null);
			}
		});
		conn.on("error", () => done(null));
		conn.on("close", () => done(null));
	});
}

function textOf(content: any): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	const parts: string[] = [];
	for (const part of content) {
		if (part && part.type === "text" && typeof part.text === "string") parts.push(part.text);
	}
	return parts.join("\n");
}

export default function (pi: any) {
	// Only a gexi pane has a window to report to. The same file is
	// installed globally for hand-started Pi and passed with -e for the
	// ones gexi launches; outside a pane it does nothing, and inside one
	// the copies collapse into a single set of handlers.
	if (!process.env.GEXI_PANE) return;
	// A pi-subagents child session inherits the pane's GEXI_PANE and
	// GEXI_SOCKET, but its lifecycle is not the pane's main agent. Without
	// this guard a child finishing reports session.end, which marks the
	// pane idle and drops the loader while the main Sweet agent still works.
	if (process.env.PI_SUBAGENT_CHILD === "1") return;
	const g = globalThis as any;
	if (g.__gexiPiEvents) return;
	g.__gexiPiEvents = true;

	let last = "";

	pi.on("session_start", () => {
		report("session.start");
	});

	pi.on("input", async (event: any) => {
		if (event.source === "extension") return;
		last = "";
		// The text is the pane's first message when this is a new
		// conversation; gexi names the pane from it.
		const result = await report("turn.start", event.text);
		const context = result && typeof result.context === "string" ? result.context : "";
		if (context) return { action: "transform", text: event.text + "\n\n" + context };
	});

	pi.on("message_end", (event: any) => {
		if (event.message?.role !== "assistant") return;
		const text = textOf(event.message.content);
		if (text) last = text;
	});

	// agent_end can still be followed by retries, compaction, or queued work;
	// agent_settled is where Pi will not continue on its own.
	pi.on("agent_settled", () => {
		report("turn.end", last);
	});

	// Only extensions that ask the user through ctx.ui raise these: stock Pi
	// has no permission prompt.
	pi.on("ui_prompt_start", () => {
		report("needs-input");
	});
	pi.on("ui_prompt_end", () => {
		report("turn.start");
	});

	pi.on("session_shutdown", () => {
		report("session.end");
	});
}
`

var (
	piEventsOnce sync.Once
	piEventsPath string
	piEventsErr  error
)

// installPiEvents writes the extension once per process and returns its path.
func installPiEvents() (string, error) {
	piEventsOnce.Do(func() {
		piEventsPath, piEventsErr = writePiEvents()
	})
	return piEventsPath, piEventsErr
}

func piEventsFile() string {
	return filepath.Join(supportDir(), "pi", "gexi-events.ts")
}

func writePiEvents() (string, error) {
	return writeEventsFile(piEventsFile(), piEventsTemplate)
}

// writeEventsFile writes an extension and leaves an unchanged file alone:
// Pi watches its extensions, and rewriting the same bytes would look like a
// reload.
func writeEventsFile(path, content string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return path, nil
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// piAgentDir follows Pi's own config location: $PI_CODING_AGENT_DIR, or
// ~/.pi/agent when it is unset.
func piAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(homeDir(), ".pi", "agent")
}

// piGlobalEventsFile is where Pi auto-discovers extensions for every
// conversation on this Mac, without a flag.
func piGlobalEventsFile() string {
	return filepath.Join(piAgentDir(), "extensions", "gexi-events.ts")
}

// installGlobalPiEvents puts the event extension in Pi's own extensions
// folder, so a Pi the user starts by hand inside a pane reports its turns
// the same way one gexi launches does. The extension is inert when GEXI_PANE
// is unset, so Pi anywhere else on the Mac is left alone.
func installGlobalPiEvents() (string, error) {
	return writeEventsFile(piGlobalEventsFile(), piEventsTemplate)
}

// piLaunchCommand opens a fresh Pi conversation with the event extension. If
// the extension cannot be written, Pi still runs, just without a live state.
func piLaunchCommand() string {
	command := "pi"
	if path, err := installPiEvents(); err == nil {
		command += " -e " + shellQuote(path)
	}
	return command
}

// piResumeCommand brings back the newest conversation in the directory, with
// the same extension so it keeps reporting.
//
// It names the conversation's file rather than passing --continue. Pi
// restores a continued conversation before its editor takes input, and the
// first message typed in that window is dropped before Pi's input event
// fires: the message runs in the terminal, but gexi never hears the turn and
// the sidebar shows no loader. A session named by file starts fully ready,
// so the first message reports like any other. When no file is found the
// fallback is the old --continue, which is no worse than before.
func piResumeCommand(dir string) string {
	if session := newestPiSession(dir); session != "" {
		return piLaunchCommand() + " --session " + shellQuote(session)
	}
	return piLaunchCommand() + " --continue"
}

// piSessionsDir is where Pi keeps one folder per working directory, named
// after the path with its separators turned into dashes.
func piSessionsDir(dir, agentDir string) string {
	dir = filepath.Clean(dirOrHome(dir))
	safe := "--" + strings.NewReplacer("/", "-", ":", "-").Replace(strings.TrimLeft(dir, "/")) + "--"
	return filepath.Join(agentDir, "sessions", safe)
}

// newestPiSession is the conversation file Pi's --continue would pick in
// dir: the most recently written session file there, or "" when the folder
// has none.
func newestPiSession(dir string) string {
	sessionsDir := piSessionsDir(dir, piAgentDir())
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return ""
	}
	var newest string
	var newestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(newestTime) {
			newest, newestTime = e.Name(), info.ModTime()
		}
	}
	if newest == "" {
		return ""
	}
	return filepath.Join(sessionsDir, newest)
}

func dirOrHome(dir string) string {
	if dir != "" {
		return dir
	}
	return homeDir()
}

// rawPiCommand is a command line's raw text when it runs Pi. A pane that
// restores with --continue runs it as its first command too, so the rename
// keeps both in step.
func rawPiCommand(command []string) string {
	raw, ok := rawCommand(command)
	if !ok || firstToken(raw) != "pi" {
		return ""
	}
	return raw
}

// renamePiRestore names a Pi pane's conversation by file in both the restore
// command and, when it is the same line, the launch command.
func renamePiRestore(resolved resolvedCommand, dir string) resolvedCommand {
	raw := rawPiCommand(resolved.restore)
	if raw == "" {
		return resolved
	}
	fixed, ok := replacePiContinue(raw, dir)
	if !ok {
		return resolved
	}
	resolved.restore = replaceRaw(fixed, resolved.restore)
	if launchRaw, ok := rawCommand(resolved.launch); ok && launchRaw == raw {
		resolved.launch = replaceRaw(fixed, resolved.launch)
	}
	return resolved
}
