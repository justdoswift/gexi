package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/justdoswift/gexi/locales"
)

type sweetSubagentUsage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cacheRead"`
	CacheWrite int     `json:"cacheWrite"`
	Cost       float64 `json:"cost"`
	Turns      int     `json:"turns"`
}

type sweetSubagent struct {
	Index        int                 `json:"index"`
	Agent        string              `json:"agent,omitempty"`
	Label        string              `json:"label,omitempty"`
	Task         string              `json:"task,omitempty"`
	Status       string              `json:"status,omitempty"`
	State        string              `json:"state,omitempty"`
	ChildID      string              `json:"childId,omitempty"`
	Model        string              `json:"model,omitempty"`
	Thinking     string              `json:"thinking,omitempty"`
	ToolCount    int                 `json:"toolCount,omitempty"`
	Tokens       int                 `json:"tokens,omitempty"`
	DurationMs   int64               `json:"durationMs,omitempty"`
	RecentTools  []string            `json:"recentTools,omitempty"`
	RecentOutput []string            `json:"recentOutput,omitempty"`
	Usage        *sweetSubagentUsage `json:"usage,omitempty"`
	Output       string              `json:"finalOutput,omitempty"`
	Error        string              `json:"error,omitempty"`
	ExitCode     *int                `json:"exitCode,omitempty"`
	Progress     *sweetSubagent      `json:"progress,omitempty"`
}

type sweetSubagentCall struct {
	ToolCallID string          `json:"toolCallId,omitempty"`
	Mode       string          `json:"mode,omitempty"`
	StartedAt  time.Time       `json:"startedAt,omitempty"`
	DurationMs int64           `json:"durationMs,omitempty"`
	Ended      bool            `json:"ended,omitempty"`
	Error      bool            `json:"error,omitempty"`
	Children   []sweetSubagent `json:"children,omitempty"`
}

type sweetSubagentArgs struct {
	Agent    string          `json:"agent"`
	Task     string          `json:"task"`
	Label    string          `json:"label,omitempty"`
	Workflow json.RawMessage `json:"workflow,omitempty"`
	Args     struct {
		Tasks []struct {
			Agent string `json:"agent"`
			Task  string `json:"task"`
			Label string `json:"label,omitempty"`
		} `json:"tasks"`
	} `json:"args"`
}

type sweetSubagentPayload struct {
	Details struct {
		Mode     string          `json:"mode"`
		Progress []sweetSubagent `json:"progress"`
		Results  []sweetSubagent `json:"results"`
		Workflow *struct {
			Children []sweetSubagent `json:"children"`
		} `json:"workflowChildren"`
	} `json:"details"`
}

func (a *sweetApp) ensureSubagentCall(id string) *sweetSubagentCall {
	for i := range a.subagentCalls {
		if a.subagentCalls[i].ToolCallID == id {
			return &a.subagentCalls[i]
		}
	}
	a.subagentCalls = append(a.subagentCalls, sweetSubagentCall{ToolCallID: id, StartedAt: time.Now()})
	return &a.subagentCalls[len(a.subagentCalls)-1]
}

func (a *sweetApp) startSubagentCall(id string, raw json.RawMessage) {
	call := a.ensureSubagentCall(id)
	call.StartedAt = time.Now()
	call.Ended = false
	call.Error = false
	call.DurationMs = 0
	call.Children = nil
	var args sweetSubagentArgs
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &args)
	}
	mode := "single"
	if len(args.Workflow) > 0 {
		var wf string
		if json.Unmarshal(args.Workflow, &wf) == nil && wf != "" {
			mode = wf
		} else if string(args.Workflow) == "true" {
			mode = "workflow"
		}
	}
	call.Mode = mode
	switch {
	case len(args.Args.Tasks) > 0:
		for i, task := range args.Args.Tasks {
			call.Children = append(call.Children, sweetSubagent{
				Index: i, Agent: task.Agent, Task: task.Task, Label: task.Label, Status: "queued",
			})
		}
	case args.Agent != "":
		call.Children = []sweetSubagent{{
			Index: 0, Agent: args.Agent, Task: args.Task, Label: args.Label, Status: "running",
		}}
	default:
		call.Children = []sweetSubagent{{Index: 0, Status: "running"}}
	}
	a.syncSubagents()
}

func mergeSweetSubagent(dst *sweetSubagent, src sweetSubagent) {
	if src.Agent != "" {
		dst.Agent = src.Agent
	}
	if src.Label != "" {
		dst.Label = src.Label
	}
	if src.Task != "" {
		dst.Task = src.Task
	}
	if src.State != "" {
		dst.Status = src.State
	}
	if src.Status != "" {
		dst.Status = src.Status
	}
	if src.ChildID != "" {
		dst.ChildID = src.ChildID
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Thinking != "" {
		dst.Thinking = src.Thinking
	}
	if src.ToolCount > 0 {
		dst.ToolCount = src.ToolCount
	}
	if src.Tokens > 0 {
		dst.Tokens = src.Tokens
	}
	if src.DurationMs > 0 {
		dst.DurationMs = src.DurationMs
	}
	if len(src.RecentTools) > 0 {
		dst.RecentTools = src.RecentTools
	}
	if len(src.RecentOutput) > 0 {
		dst.RecentOutput = src.RecentOutput
	}
	if src.Usage != nil {
		u := *src.Usage
		dst.Usage = &u
	}
	if src.Output != "" {
		dst.Output = src.Output
	}
	if src.Error != "" {
		dst.Error = src.Error
	}
	if src.ExitCode != nil {
		v := *src.ExitCode
		dst.ExitCode = &v
	}
	if src.Progress != nil {
		mergeSweetSubagent(dst, *src.Progress)
	}
}

func (a *sweetApp) applySubagentUpdate(id string, raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var payload sweetSubagentPayload
	if json.Unmarshal(raw, &payload) != nil {
		return false
	}
	det := payload.Details
	call := a.ensureSubagentCall(id)
	if det.Mode != "" {
		call.Mode = det.Mode
	}
	var children []sweetSubagent
	switch {
	case det.Workflow != nil && len(det.Workflow.Children) > 0:
		children = det.Workflow.Children
	case len(det.Progress) > 0:
		children = det.Progress
	case len(det.Results) > 0:
		children = det.Results
	}
	if len(children) == 0 {
		return false
	}
	for len(call.Children) < len(children) {
		call.Children = append(call.Children, sweetSubagent{Index: len(call.Children)})
	}
	for i := range children {
		in := children[i]
		in.Index = i
		mergeSweetSubagent(&call.Children[i], in)
	}
	return true
}

func (a *sweetApp) finishSubagentCall(id string, raw json.RawMessage, isError bool, durationMs int64) {
	call := a.ensureSubagentCall(id)
	if len(raw) > 0 {
		_ = a.applySubagentUpdate(id, raw)
	}
	call.Ended = true
	call.Error = call.Error || isError
	if durationMs > 0 {
		call.DurationMs = durationMs
	}
	if len(call.Children) == 0 {
		call.Children = []sweetSubagent{{Index: 0}}
	}
	for i := range call.Children {
		c := &call.Children[i]
		if c.ExitCode != nil && *c.ExitCode != 0 {
			c.Status = "failed"
			continue
		}
		if c.Error != "" || isError {
			c.Status = "failed"
			continue
		}
		switch strings.ToLower(c.Status) {
		case "completed", "complete", "done", "failed", "error", "cancelled", "canceled":
		default:
			c.Status = "completed"
		}
	}
	a.syncSubagents()
}

func sweetSubagentActive(c *sweetSubagent) bool {
	if c == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Status)) {
	case "completed", "complete", "done", "failed", "error", "cancelled", "canceled":
		return false
	}
	return true
}

func (a *sweetApp) expireRestoredSubagents() {
	for ci := range a.subagentCalls {
		call := &a.subagentCalls[ci]
		call.Ended = true
		for i := range call.Children {
			if sweetSubagentActive(&call.Children[i]) {
				call.Children[i].Status = "cancelled"
			}
		}
	}
	a.syncSubagents()
}

func (a *sweetApp) syncSubagents() {
	if a == nil || a.pane == nil {
		return
	}
	p := a.pane
	if p.subagents == nil {
		p.subagents = map[string]paneSubagent{}
	} else {
		clear(p.subagents)
	}
	for ci := range a.subagentCalls {
		call := &a.subagentCalls[ci]
		if call.Ended {
			continue
		}
		started := call.StartedAt
		if started.IsZero() {
			started = time.Now()
		}
		if len(call.Children) == 0 {
			p.subagents["subagent:"+call.ToolCallID] = paneSubagent{Type: "subagent", Since: started}
			continue
		}
		for i := range call.Children {
			child := &call.Children[i]
			if sweetSubagentActive(child) {
				name := sweetSubagentName(child)
				p.subagents[fmt.Sprintf("%s:%d", call.ToolCallID, i)] = paneSubagent{Type: name, Since: started}
			}
		}
	}
}

func sweetSubagentName(c *sweetSubagent) string {
	if c == nil {
		return locales.SweetAppSubagent()
	}
	if c.Label != "" {
		return c.Label
	}
	if c.Agent != "" {
		return c.Agent
	}
	return locales.SweetAppSubagent()
}

func sweetSubagentStatusKey(c *sweetSubagent, call *sweetSubagentCall) string {
	status := ""
	if c != nil {
		status = strings.ToLower(strings.TrimSpace(c.Status))
	}
	if status == "" && call != nil && !call.Ended {
		return "running"
	}
	switch status {
	case "completed", "complete", "done":
		return "completed"
	case "failed", "error":
		return "failed"
	case "cancelled", "canceled":
		return "cancelled"
	case "queued", "pending":
		return "queued"
	default:
		return "running"
	}
}

func sweetSubagentStatusLabel(status string) string {
	switch status {
	case "completed":
		return locales.SweetAppSubagentCompleted()
	case "failed":
		return locales.SweetAppSubagentFailed()
	case "cancelled":
		return locales.SweetAppSubagentCancelled()
	case "queued":
		return locales.SweetAppSubagentQueued()
	default:
		return locales.SweetAppSubagentRunning()
	}
}

func sweetSubagentStatusColor(status string, tk tokens) s.Color {
	switch status {
	case "failed":
		return systemDanger(tk)
	case "running":
		return tk.Working
	case "queued":
		return tk.Waiting
	default:
		return tk.MutedForeground
	}
}

func sweetSubagentTokens(c *sweetSubagent) int {
	if c == nil {
		return 0
	}
	if c.Tokens > 0 {
		return c.Tokens
	}
	if c.Usage != nil {
		return c.Usage.Input + c.Usage.Output + c.Usage.CacheRead + c.Usage.CacheWrite
	}
	return 0
}

func sweetSubagentMeta(c *sweetSubagent, call *sweetSubagentCall) string {
	if c == nil {
		return ""
	}
	var parts []string
	if c.ToolCount > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", c.ToolCount, locales.SweetAppSubagentTools()))
	}
	if tokens := sweetSubagentTokens(c); tokens > 0 {
		parts = append(parts, fmt.Sprintf("%s %s", sweetShortTokens(tokens), locales.SweetAppTokens()))
	}
	dur := c.DurationMs
	if dur <= 0 && call != nil {
		if call.Ended && call.DurationMs > 0 {
			dur = call.DurationMs
		} else if !call.Ended && !call.StartedAt.IsZero() {
			dur = time.Since(call.StartedAt).Milliseconds()
		}
	}
	if dur > 0 {
		parts = append(parts, fmt.Sprintf("%.1f%s", float64(dur)/1000, locales.SweetAppSecondsUnit()))
	}
	return strings.Join(parts, " · ")
}

func sweetSubagentDetail(c *sweetSubagent) (string, string) {
	if c == nil {
		return "", ""
	}
	if err := strings.TrimSpace(c.Error); err != "" {
		return locales.SweetAppSubagentError(), err
	}
	if len(c.RecentOutput) > 0 {
		if out := strings.TrimSpace(strings.Join(c.RecentOutput, "\n")); out != "" {
			return locales.SweetAppSubagentRecentOutput(), out
		}
	}
	if out := strings.TrimSpace(c.Output); out != "" {
		return locales.SweetAppSubagentOutput(), out
	}
	return "", ""
}

func sweetClipText(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if limit > 0 && len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

func sweetSubagentCount(a *sweetApp) int {
	if a == nil {
		return 0
	}
	n := 0
	for ci := range a.subagentCalls {
		call := &a.subagentCalls[ci]
		if len(call.Children) == 0 {
			n++
			continue
		}
		n += len(call.Children)
	}
	return n
}

func sweetSubagentHasActive(a *sweetApp) bool {
	if a == nil {
		return false
	}
	for ci := range a.subagentCalls {
		call := &a.subagentCalls[ci]
		if !call.Ended {
			return true
		}
		for i := range call.Children {
			if sweetSubagentActive(&call.Children[i]) {
				return true
			}
		}
	}
	return false
}

func (w *workspace) sweetAppSubagentPanel(tk tokens, a *sweetApp, accent s.Color) {
	// TODO(mygo 1.0): .BorderColor(tk.Foreground.Alpha(0.08)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	panel := ui.Column().Key("sweet-subagent-panel").Style(s.Width(s.Fill), s.Gap(8), s.Padding(0, 0, 12, 0), s.Margin(0, 0, 4, 0), s.BorderColor(tk.Foreground.Alpha(0.08)), s.BorderWidth(0, 0, 1, 0))
	panel = panel.Style(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut}, Position: true, Size: true}),
		s.Enter(s.Collapse(true)),
		s.Exit(s.Collapse(true)),
	)
	panel.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for ci := range a.subagentCalls {
			call := &a.subagentCalls[ci]
			for i := range call.Children {
				child := &call.Children[i]
				status := sweetSubagentStatusKey(child, call)
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(sweetSubagentName(child)).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true), s.Shrink(1))
						// TODO(mygo 1.0): .TextColor(sweetSubagentStatusColor(status, tk)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(sweetSubagentStatusLabel(status)).Style(s.FontSize(11), s.TextColor(sweetSubagentStatusColor(status, tk)), s.SingleLine(true))
						ui.Spacer()
						if meta := sweetSubagentMeta(child, call); meta != "" {
							// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(meta).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
						}
					})
					if task := sweetClipText(child.Task, 180); task != "" {
						// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(task).Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true))
					}
					if len(child.RecentTools) > 0 {
						// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.SweetAppSubagentRecentTools()+": "+strings.Join(child.RecentTools, " · ")).
							Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
					}
					if label, text := sweetSubagentDetail(child); text != "" {
						// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(label+": "+sweetClipText(text, 280)).Style(s.FontSize(11.5), s.TextColor(tk.Foreground), s.LineHeight(1.35))
					}
				})
			}
		}
	})
}
