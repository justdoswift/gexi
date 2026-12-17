// Command sweet is gexi's own coding agent: a small terminal front end over
// Pi's RPC mode. Pi runs the agent; sweet talks to it as `pi --mode rpc`.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/justdoswift/gexi/sweet"
)

func main() {
	fs := flag.NewFlagSet("sweet", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	version := fs.Bool("version", false, "print the version")
	cont := fs.Bool("continue", false, "resume the newest conversation in this folder")
	contShort := fs.Bool("c", false, "resume the newest conversation in this folder")
	noSession := fs.Bool("no-session", false, "do not save the conversation")
	model := fs.String("model", "", "model pattern passed to pi")
	provider := fs.String("provider", "", "provider passed to pi")
	piPath := fs.String("pi", "", "pi executable (default: SWEET_PI, the pi next to sweet, then PATH)")
	dir := fs.String("cwd", "", "working directory")
	noHarness := fs.Bool("no-harness", false, "start pi without the sweet harness extensions")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *version {
		fmt.Println("sweet " + sweet.Version)
		return
	}

	var piArgs []string
	if !*noHarness {
		piArgs = append(piArgs, sweet.HarnessArgs()...)
	}
	if *cont || *contShort {
		piArgs = append(piArgs, "--continue")
	}
	if *noSession {
		piArgs = append(piArgs, "--no-session")
	}
	if *model != "" {
		piArgs = append(piArgs, "--model", *model)
	}
	if *provider != "" {
		piArgs = append(piArgs, "--provider", *provider)
	}

	pi := *piPath
	if pi == "" {
		pi = resolvePi()
	}
	client, err := sweet.Start(sweet.Config{Pi: pi, Args: piArgs, Dir: *dir})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sweet:", err)
		os.Exit(1)
	}

	code := 0
	if prompt := strings.TrimSpace(strings.Join(fs.Args(), " ")); prompt != "" {
		code = runOnce(client, prompt)
	} else {
		code = runREPL(client)
	}
	_ = client.Close()
	os.Exit(code)
}

// resolvePi picks the pi to run: SWEET_PI when set, the pi that sits beside
// sweet inside the app bundle, and the pi on PATH otherwise.
func resolvePi() string {
	if v := os.Getenv("SWEET_PI"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		if p := piBeside(filepath.Dir(exe)); p != "" {
			return p
		}
	}
	return "pi"
}

// piBeside is an executable pi in dir, or "".
func piBeside(dir string) string {
	candidate := filepath.Join(dir, "pi")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return candidate
	}
	return ""
}

// turnState is what the printer remembers across the events of one run: a
// streamed line with no newline yet, so the next block starts on its own.
type turnState struct {
	mid bool
}

func (s *turnState) newline() {
	if s.mid {
		fmt.Println()
		s.mid = false
	}
}

// handleEvent prints one record from Pi and reports whether the run has
// settled, which is when Pi will not continue on its own.
func handleEvent(client *sweet.Client, ev sweet.Record, s *turnState) bool {
	switch ev.Type {
	case "message_update":
		if a := ev.AssistantMessageEvent; a != nil && a.Type == "text_delta" && a.Delta != "" {
			fmt.Print(a.Delta)
			s.mid = !strings.HasSuffix(a.Delta, "\n")
		}
	case "message_end":
		var msg struct {
			Role         string `json:"role"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
		}
		_ = json.Unmarshal(ev.Message, &msg)
		if msg.Role == "assistant" {
			s.newline()
			if msg.StopReason == "error" && msg.ErrorMessage != "" {
				fmt.Fprintln(os.Stderr, "sweet:", msg.ErrorMessage)
			}
		}
	case "tool_execution_start":
		s.newline()
		fmt.Printf("⏺ %s %s\n", ev.ToolName, briefArgs(ev.Args))
	case "tool_execution_end":
		if ev.IsError {
			s.newline()
			fmt.Printf("  ✗ %s\n", ev.ToolName)
		}
	case "extension_ui_request":
		handleExtensionUI(client, ev, s)
	case "agent_settled":
		s.newline()
		return true
	}
	return false
}

// handleExtensionUI prints what an extension wants and answers its dialogs.
// sweet 0.0.1 has no dialogs of its own, so every blocking request is
// cancelled rather than left hanging.
func handleExtensionUI(client *sweet.Client, ev sweet.Record, s *turnState) {
	switch ev.Method {
	case "notify":
		if text := ev.UIText(); text != "" {
			s.newline()
			fmt.Printf("· %s\n", text)
		}
	case "select", "confirm", "input", "editor":
		s.newline()
		title := ev.Title
		if msg := ev.UIText(); msg != "" {
			title = strings.TrimSpace(title + ": " + msg)
		}
		if title == "" {
			title = ev.Method
		}
		fmt.Printf("? %s (cancelled: no dialog in sweet %s yet)\n", title, sweet.Version)
		_ = client.AnswerExtension(ev.ID, map[string]any{"cancelled": true})
	}
}

// briefArgs is a tool call's arguments on one short line.
func briefArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return ""
	}
	for _, key := range []string{"command", "path", "file_path", "pattern", "query"} {
		if v, ok := args[key].(string); ok && v != "" {
			return truncate(oneLine(v), 100)
		}
	}
	data, _ := json.Marshal(args)
	return truncate(oneLine(string(data)), 100)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// runOnce sends one prompt, streams the answer, and returns when the run
// settles.
func runOnce(client *sweet.Client, prompt string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	resp, err := client.Prompt(ctx, prompt)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sweet:", err)
		return 1
	}
	if !resp.Success {
		fmt.Fprintln(os.Stderr, "sweet:", responseError(resp))
		return 1
	}
	s := &turnState{}
	for {
		select {
		case ev := <-client.Events():
			if handleEvent(client, ev, s) {
				return 0
			}
		case <-client.Done():
			fmt.Fprintln(os.Stderr, "sweet: pi exited")
			return 1
		}
	}
}

func responseError(resp sweet.Record) string {
	if resp.Error != "" {
		return resp.Error
	}
	return "pi rejected the command"
}

// runREPL picks the interactive front end: the Amp-style terminal UI on a
// terminal, and a plain line loop when input is piped.
func runREPL(client *sweet.Client) int {
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		return runTUI(client)
	}
	return runPlainREPL(client)
}

// runPlainREPL is the line loop for piped input: one line is a prompt,
// another line while the agent works steers it.
func runPlainREPL(client *sweet.Client) int {
	fmt.Printf("sweet %s\n", sweet.Version)
	lines := make(chan string)
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	s := &turnState{}
	busy := false
	prompt := func() { fmt.Print("› ") }
	prompt()

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				// End of input: leave at once when idle, and let a run in
				// flight finish printing when one is going.
				if !busy {
					return 0
				}
				lines = nil
				continue
			}
			text := strings.TrimSpace(line)
			if text == "" {
				prompt()
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			var resp sweet.Record
			var err error
			if busy {
				resp, err = client.Steer(ctx, text)
			} else {
				resp, err = client.Prompt(ctx, text)
			}
			cancel()
			if err != nil {
				fmt.Fprintln(os.Stderr, "sweet:", err)
				prompt()
				continue
			}
			if !resp.Success {
				fmt.Fprintln(os.Stderr, "sweet:", responseError(resp))
				prompt()
				continue
			}
			busy = true
		case ev := <-client.Events():
			if handleEvent(client, ev, s) {
				busy = false
				if lines == nil {
					return 0
				}
				prompt()
			}
		case <-sig:
			if !busy {
				return 0
			}
			fmt.Println("\n(aborting)")
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, _ = client.Abort(ctx)
			}()
		case <-client.Done():
			fmt.Fprintln(os.Stderr, "sweet: pi exited")
			return 1
		}
	}
}
