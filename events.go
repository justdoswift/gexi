package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/justdoswift/gexi/locales"
)

// Agent lifecycle events arrive from Sweet's TUI over the control socket, not
// from scraping the PTY. They run inside the pane, so they already have
// GEXI_PANE and GEXI_HOME; all they do is hand one line of JSON to the socket.
//
// PTY output still says whether a pane is busy at the byte level. Events say
// what the agent thinks it is doing, which raw output cannot: an idle agent
// prompt and an agent waiting for permission look the same in the terminal.

const (
	activityIdle    = "idle"
	activityWorking = "working"
	activityWaiting = "waiting"
)

// Subagents are their own pair of events rather than a turn state: a
// background one outlives the turn that launched it, so the pane can be idle
// while an agent it spawned still works.
const (
	eventSubagentStart = "subagent.start"
	eventSubagentEnd   = "subagent.end"
)

// eventState is the pane state an event puts the agent in.
var eventState = map[string]string{
	"session.start": activityIdle,
	"turn.start":    activityWorking,
	// turn.resume reports a thread found already running, without a new
	// prompt to attach the one-time worktree note to.
	"turn.resume": activityWorking,
	"turn.end":    activityIdle,
	"needs-input": activityWaiting,
	"session.end": activityIdle,
}

// eventNotifies is where a desktop notification earns its noise. Turn ends
// and permission prompts are what the user is waiting for; the rest only
// updates state.
var eventNotifies = map[string]bool{
	"turn.end":    true,
	"needs-input": true,
}

type agentActivity struct {
	State   string `json:"state"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Since   string `json:"since,omitempty"`
}

type agentEvent struct {
	Kind    string          `json:"kind"`
	Agent   string          `json:"agent,omitempty"`
	Pane    string          `json:"pane,omitempty"`
	Session string          `json:"session,omitempty"`
	Detail  json.RawMessage `json:"detail,omitempty"`
	// Message is what the agent's own report said in its words: the final
	// reply on turn.end or the prompt an agent waits on. A banner shows its
	// first line, and the reply reader lays out the whole answer.
	Message string `json:"message,omitempty"`
	// Prompt is the message the user sent for a turn that just started,
	// when the agent's hooks carry it. A pane names itself from it.
	Prompt string `json:"prompt,omitempty"`
	// Subagent is the id of one subagent call, so the pane can pair a start
	// with the stop that ends the same run. SubagentType is its definition.
	Subagent     string `json:"subagent,omitempty"`
	SubagentType string `json:"subagentType,omitempty"`
}

// handleEvent records one hook event on its pane. Main thread.
func (w *workspace) handleEvent(ev agentEvent) (any, error) {
	if ev.Kind == "" {
		return nil, fmt.Errorf("event needs a kind")
	}
	state, known := eventState[ev.Kind]
	subagent := ev.Kind == eventSubagentStart || ev.Kind == eventSubagentEnd
	if !known && !subagent {
		return nil, fmt.Errorf("unknown event kind: %s", ev.Kind)
	}

	var p *pane
	if ev.Pane != "" {
		resolved, err := w.resolvePane(ev.Pane)
		if err != nil {
			return nil, err
		}
		p = resolved
	}
	// Sweet's TUI reports itself as "sweet" whatever runtime it runs on. The
	// pane knows better, so it reports the Pi-Bolt runtime it actually runs.
	if p != nil && agentKind(ev.Agent) == agentSweet {
		if actual := p.sweetRuntimeKind(); actual != "" {
			ev.Agent = string(actual)
		}
	}

	// A subagent only changes the pane's set of running agents: the turn it
	// belongs to keeps its own state, because a background subagent can still
	// run after that turn ended.
	if subagent {
		if p == nil {
			return map[string]any{}, nil
		}
		switch ev.Kind {
		case eventSubagentStart:
			p.startSubagent(ev.Subagent, ev.SubagentType)
		case eventSubagentEnd:
			p.endSubagent(ev.Subagent, ev.SubagentType)
		}
		// A turn that ended while its children still ran finishes now: the
		// last child's stop is the moment the task is really over.
		if ev.Kind == eventSubagentEnd && p.subagentCount() == 0 &&
			p.activity != nil && p.activity.State == activityIdle && p.activity.Kind == "turn.end" {
			p.startHalo()
			w.markFinished(p)
		}
		w.invalidate()
		return map[string]any{"pane": p.ID, "subagents": p.subagentCount()}, nil
	}

	result := map[string]any{"state": state}
	if p == nil {
		return result, nil
	}
	// An event that names its conversation pins the pane's restore to it.
	// An event may report a conversation id; the process arguments carry
	// none. The
	// end events only close a turn, so they must not bring the agent back
	// after it has exited.
	if ev.Session != "" && ev.Kind != "turn.end" && ev.Kind != "session.end" {
		if kind := agentKind(ev.Agent); kind != "" {
			p.adoptSession(kind, ev.Session)
		}
	}
	switch ev.Kind {
	case "turn.start":
		// The hook's stdout becomes context for this prompt, which is where
		// the one-time carried-changes note reaches the agent.
		if ctx := w.worktreeCarriedContext(p); ctx != "" {
			result["context"] = ctx
		}
		// The first message says what the work is about; the pane names
		// itself from it once, unless the user already named it. It also
		// opens the reader's conversation, with the answer at its end.
		prompt := ev.Prompt
		if prompt == "" {
			prompt = ev.Message
		}
		if kind := agentKind(ev.Agent); agentTalks(kind) {
			p.addUserMessage(kind, ev.Session, prompt)
		}
		if p.noteFirstPrompt(prompt) {
			if kind := agentKind(ev.Agent); kind != "" {
				p.nameKind = kind
			}
			w.namePaneWithAgent(p, agentKind(ev.Agent))
		}
		// New work takes the stage from the last completion's light.
		p.stopHalo()
	case "turn.resume":
		// A thread found mid-turn has work running, but no prompt for the
		// carried-changes note.
		p.stopHalo()
	case "turn.end":
		// The turn end carries the final answer in the agent's own words.
		// Keep it for the reply reader.
		if kind := agentKind(ev.Agent); agentTalks(kind) {
			p.addReplyMessage(kind, ev.Session, ev.Message)
		}
		if p.Worktree != nil {
			w.refreshWorktree(p)
		}
	case "needs-input":
		// A turn that stops to ask is not a finished task: no light for it.
		p.stopHalo()
	case "session.start", "session.end":
		// A fresh conversation has nothing from the last one to show. Only
		// the agent that owns the log can clear it, and only when its
		// session really changed: a plugin re-announcing the same thread
		// must not throw the conversation away.
		if ev.Kind == "session.start" {
			if kind := agentKind(ev.Agent); kind != "" && p.conversationStale(kind, ev.Session) {
				p.clearConversation()
				if w.reply.pane == p {
					w.closeReply()
				}
			}
		}
		// A fresh session has no running subagents, and a finished one leaves
		// none behind even if a stop hook was missed.
		p.clearSubagents()
	}

	p.activity = &agentActivity{
		State:   state,
		Agent:   ev.Agent,
		Session: ev.Session,
		Kind:    ev.Kind,
		Since:   time.Now().Format(time.RFC3339),
	}
	// A finished turn is a finished task only when nothing it spawned still
	// runs; a background subagent's last stop begins the sweep instead.
	if ev.Kind == "turn.end" && p.subagentCount() == 0 {
		p.startHalo()
		w.markFinished(p)
	}
	result["pane"] = p.ID
	w.invalidate()

	if w.settings.Notifications && eventNotifies[ev.Kind] && w.shouldNotify(p, ev.Kind) {
		title, subtitle, body := notificationCopy(ev, w.panePlace(p))
		notifyUser(notificationID(p), title, subtitle, body)
	}
	return result, nil
}

// notificationCopy is what a banner says. The agent's own words head the
// body when the hook carried them; the place stays in the subtitle, so two
// agents finishing at once are still told apart.
func notificationCopy(ev agentEvent, place string) (title, subtitle, body string) {
	title = eventTitle(ev.Kind)
	subtitle = agentName(ev.Agent)
	body = place
	if line := notificationLine(ev.Message); line != "" {
		body = line
		switch {
		case subtitle == "":
			subtitle = place
		case place != "":
			subtitle += " · " + place
		}
	}
	return title, subtitle, body
}

// notificationLineMax is how much of a reply a banner holds. Anything longer
// is cut with an ellipsis; the notification is a pointer, not the reply.
const notificationLineMax = 120

// notificationLine is the first line of the agent's own words that reads on a
// banner: markdown markers dropped, whitespace collapsed, long lines cut. A
// reply that opens with a code block shows its first line of code rather than
// the fence.
func notificationLine(text string) string {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "#>-*+|"))
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		if runes := []rune(line); len(runes) > notificationLineMax {
			line = strings.TrimSpace(string(runes[:notificationLineMax-1])) + "…"
		}
		return line
	}
	return ""
}

// shouldNotify throttles repeats, so a burst of Notifications from the same
// agent does not become a wall of banners. Main thread.
func (w *workspace) shouldNotify(p *pane, kind string) bool {
	key := p.ID + "/" + kind
	now := time.Now()
	if last, ok := w.lastNotify[key]; ok && now.Sub(last) < 10*time.Second {
		return false
	}
	if w.lastNotify == nil {
		w.lastNotify = map[string]time.Time{}
	}
	w.lastNotify[key] = now
	return true
}

func eventTitle(kind string) string {
	switch kind {
	case "turn.end":
		return locales.NotifyTurnFinished()
	case "needs-input":
		return locales.NotifyWaiting()
	default:
		return locales.NotifyAgent()
	}
}

// agentName is the agent's product name, or the pane's own title when the
// event did not say which agent it came from.
func agentName(agent string) string {
	if agent == "" {
		return ""
	}
	return agentKind(agent).name()
}

// panePlace is where the pane runs: the project, and the worktree branch
// when it has one. The branch alone names a checkout but not the project,
// and the project alone does not say which checkout.
func (w *workspace) panePlace(p *pane) string {
	project := ""
	if s := w.sessionOf(p); s != nil {
		if pr := w.projectOf(s); pr != nil {
			project = pr.Label
			if project == "" {
				project = filepath.Base(pr.Dir)
			}
		}
	}
	place := project
	if p.Worktree != nil && p.Worktree.Branch != "" {
		if place == "" {
			place = p.Worktree.Branch
		} else {
			place += " · " + p.Worktree.Branch
		}
	}
	if place == "" {
		place = filepath.Base(p.dir())
	}
	return place
}

// notifyUser posts a banner through the app's notification center, so it
// carries gexi's name and icon. osascript is the fallback for a build that
// runs outside a bundle: it works, but the banner shows up as Script
// Editor, with its icon.
func notifyUser(id, title, subtitle, body string) {
	if mygo.NotificationsSupported() {
		go func() {
			n := mygo.NewNotification(mygo.NotificationOptions{
				ID:       id,
				Title:    title,
				Subtitle: subtitle,
				Body:     body,
			})
			_ = n.Show()
		}()
		return
	}
	line := body
	if subtitle != "" {
		line = subtitle + " · " + body
	}
	script := fmt.Sprintf(
		"display notification %s with title %s",
		appleScriptString(line),
		appleScriptString("gexi · "+title),
	)
	go func() { _ = exec.Command("osascript", "-e", script).Run() }()
}

// notificationID names the pane a banner is about, so a click on it can open
// that pane, also in a launch the click started: the ID outlives the run.
func notificationID(p *pane) string {
	if p == nil || p.ID == "" {
		return ""
	}
	return "pane:" + p.ID
}

// notificationPaneID is the pane a banner's ID names, or "".
func notificationPaneID(id string) string {
	paneID, ok := strings.CutPrefix(id, "pane:")
	if !ok {
		return ""
	}
	return paneID
}

func appleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func activityJSON(a *agentActivity) any {
	if a == nil {
		return nil
	}
	return a
}
