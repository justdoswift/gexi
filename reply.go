package main

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"

	"github.com/justdoswift/gexi/locales"
)

// The reply reader shows the conversation an agent and the user had in the
// pane — what the user said and what the agent answered — typeset as markdown
// in a column of its own. Tool calls, their output, and the agent's working
// notes stay out of it: the pane's terminal already shows all of that.
//
// It never reads the terminal: Claude Code's UserPromptSubmit hook carries the
// prompt and its Stop hook reports last_assistant_message, which eventcmd.go
// passes on as Prompt and Message; Amp's plugin reports both ends the same way.
// Other agents keep their words in their own formats; they are not guessed at
// here. The log lives in memory, so a pane that resumes a conversation older
// than the window starts the reader at the words said since it opened.

const (
	replyWidthDefault float32 = 620
	replyWidthMin     float32 = 420
	// replyWidthMax lets the reader take almost the whole window: the text
	// keeps its measure, so a wide column is air around the words, not a
	// longer line to read.
	replyWidthMax float32 = 1400
	// replyMaxBytes caps one message the reader will lay out. A hook payload
	// can hold megabytes; a single message that large would stall the window,
	// and the end of such a message is rarely what the user is reading for.
	replyMaxBytes = 200 << 10
	// conversationMaxBytes caps the log as a whole. A session left running is
	// more prompts and answers than anyone scrolls back through, so the
	// oldest turns go first.
	conversationMaxBytes = 400 << 10
	// replyMonoFont is the terminal's family with the same fallbacks, so code
	// in a reply reads like code in the pane.
	replyMonoFont = terminalFont + terminalFallbacks
)

// sweetMessageImage is one picture attached to a user prompt. It stays in
// the saved history so the bubble still shows the picture after a restart.
type sweetMessageImage struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// sweetMessageFile is one file attached to a user prompt. Like an image it
// stays in the saved history so the bubble keeps showing its file card.
type sweetMessageFile struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// paneMessage is one side of a conversation, kept with the pane it belongs to.
// Session is the conversation that said it, so a reconnect of the same one
// does not throw the log away.
type paneMessage struct {
	// FromUser marks the user's own words rather than the agent's answer.
	FromUser bool
	Agent    agentKind
	Session  string
	Text     string
	// AnswerStart marks where the final answer begins in Text after earlier
	// assistant progress updates of the same turn; 0 means no divider.
	AnswerStart int
	At          time.Time
	Truncated   bool
	// Notice marks a centered transcript note rather than a chat message,
	// such as Sweet App's record that the context was compacted.
	Notice bool
	// Elapsed is how long the turn that produced an assistant message took,
	// for the Sweet App pane's completed line. Zero when not measured.
	Elapsed time.Duration
	// SweetMeta carries one Sweet App turn's timing and usage breakdown for
	// the reply footer's tooltip and usage popover.
	SweetMeta *sweetTurnMetrics
	// UsageOpen shows the usage breakdown in a popover anchored under the
	// reply's usage pill.
	UsageOpen    bool
	usageOpenSig *ui.Signal[bool]
	// Images are the pictures attached to a user prompt, shown as thumbnails
	// in the bubble instead of a "[图片] name" placeholder line.
	Images []sweetMessageImage
	// Files are the files attached to a user prompt, shown as file cards in
	// the bubble instead of a "[文件] name" placeholder line.
	Files []sweetMessageFile
	// doc is the parsed markdown, made when the reader first shows this
	// message and kept for the frames after it.
	doc          ast.Node
	source       []byte
	beforeDoc    ast.Node
	beforeSource []byte
	afterDoc     ast.Node
	afterSource  []byte
	// replyChunks is a long answer's top-level block plan, cached beside
	// the markdown so scrolling only rebuilds the blocks in view.
	replyChunks     []replyChunk
	replyChunksDone bool
}

// document parses the message's markdown once.
func (m *paneMessage) document() (ast.Node, []byte) {
	if m == nil {
		return nil, nil
	}
	if m.doc == nil {
		m.source = []byte(m.Text)
		m.doc = replyMarkdown.Parser().Parse(text.NewReader(m.source))
	}
	return m.doc, m.source
}

func (m *paneMessage) usageOpen() *ui.Signal[bool] {
	if m.usageOpenSig == nil {
		m.usageOpenSig = ui.NewSignal(m.UsageOpen)
	}
	return m.usageOpenSig
}

func (m *paneMessage) clearCachedDocs() {
	if m == nil {
		return
	}
	m.doc, m.source = nil, nil
	m.beforeDoc, m.beforeSource = nil, nil
	m.afterDoc, m.afterSource = nil, nil
	m.replyChunks, m.replyChunksDone = nil, false
}

// splitDocuments parses the progress text and final answer separately when
// AnswerStart marks a conclusion after earlier progress updates.
func (m *paneMessage) splitDocuments() (ast.Node, []byte, ast.Node, []byte) {
	if m == nil || m.AnswerStart <= 0 || m.AnswerStart >= len(m.Text) {
		return nil, nil, nil, nil
	}
	if m.beforeDoc == nil {
		before := strings.TrimSpace(m.Text[:m.AnswerStart])
		after := strings.TrimSpace(m.Text[m.AnswerStart:])
		if before == "" || after == "" {
			return nil, nil, nil, nil
		}
		m.beforeSource = []byte(before)
		m.beforeDoc = replyMarkdown.Parser().Parse(text.NewReader(m.beforeSource))
		m.afterSource = []byte(after)
		m.afterDoc = replyMarkdown.Parser().Parse(text.NewReader(m.afterSource))
	}
	return m.beforeDoc, m.beforeSource, m.afterDoc, m.afterSource
}

const (
	sweetReplyChunkMinBytes    = 800
	sweetReplyChunkTargetLines = 4
)

// replyChunk is one top-level markdown block laid out as its own transcript
// list row for a long answer. start/end index the top-level children of
// document part (progress text, then final answer after AnswerStart).
type replyChunk struct {
	part         uint8
	start, end   int
	first        bool
	mainRule     bool
	progressRule bool
	listSplit    bool
	listFrom     int
	listTo       int
	codeSplit    bool
	codeFrom     int
	codeTo       int
	codeValue    string
	codeLanguage string
	codeHash     uint64
}

func replyDocChildren(doc ast.Node) []ast.Node {
	if doc == nil {
		return nil
	}
	var out []ast.Node
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		out = append(out, c)
	}
	return out
}

func replyPartDocument(m *paneMessage, part uint8) (ast.Node, []byte) {
	beforeDoc, beforeSource, afterDoc, afterSource := m.splitDocuments()
	if beforeDoc != nil && afterDoc != nil {
		if part == 0 {
			return beforeDoc, beforeSource
		}
		return afterDoc, afterSource
	}
	return m.document()
}

// sweetReplyChunks returns the block rows of a long assistant answer, or nil
// for messages that stay in one row. The plan is cached on the message and
// cleared with its parsed markdown.
func replyNodeWeight(n ast.Node, source []byte) int {
	switch x := n.(type) {
	case *ast.FencedCodeBlock:
		return max(strings.Count(replyCodeValue(x, source), "\n")+1, 1)
	case *ast.CodeBlock:
		return max(strings.Count(replyCodeValue(x, source), "\n")+1, 1)
	case *ast.List:
		total := 0
		for c := x.FirstChild(); c != nil; c = c.NextSibling() {
			if _, ok := c.(*ast.ListItem); ok {
				total += replyNodeWeight(c, source)
			}
		}
		return max(total, 1)
	case *ast.ListItem, *ast.Blockquote:
		if !x.HasChildren() {
			return 1
		}
		total := 0
		for c := x.FirstChild(); c != nil; c = c.NextSibling() {
			total += replyNodeWeight(c, source)
		}
		return max(total, 1)
	case *gast.Table:
		if !x.HasChildren() {
			return 1
		}
		total := 0
		for c := x.FirstChild(); c != nil; c = c.NextSibling() {
			total += replyNodeWeight(c, source)
		}
		return max(total, 1)
	}
	if ln, ok := n.(interface{ Lines() *text.Segments }); ok {
		if segs := ln.Lines(); segs != nil && segs.Len() > 0 {
			total := 0
			for i := 0; i < segs.Len(); i++ {
				seg := segs.At(i)
				total += replyWrappedLines(seg.Value(source))
			}
			return max(total, 1)
		}
	}
	if n.HasChildren() {
		total := 0
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			total += replyNodeWeight(c, source)
		}
		if total > 0 {
			return total
		}
	}
	return 1
}

func replyWrappedLines(v []byte) int {
	if len(v) == 0 {
		return 1
	}
	total := 0
	for _, line := range strings.Split(string(v), "\n") {
		units := 0
		for _, r := range line {
			if r >= 0x2E80 {
				units += 10
			} else {
				units += 6
			}
		}
		n := (units + 449) / 450
		if n < 1 {
			n = 1
		}
		total += n
	}
	return max(total, 1)
}

func replyListItems(n *ast.List) []*ast.ListItem {
	var items []*ast.ListItem
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if li, ok := c.(*ast.ListItem); ok {
			items = append(items, li)
		}
	}
	return items
}

func replyListGroups(n *ast.List, source []byte) [][2]int {
	items := replyListItems(n)
	if len(items) < 2 {
		return nil
	}
	var groups [][2]int
	from, weight := 0, 0
	for i, li := range items {
		w := replyNodeWeight(li, source)
		if i > from && weight > 0 && weight+w > sweetReplyChunkTargetLines {
			groups = append(groups, [2]int{from, i})
			from, weight = i, 0
		}
		weight += w
	}
	if from < len(items) {
		groups = append(groups, [2]int{from, len(items)})
	}
	if len(groups) < 2 {
		return nil
	}
	return groups
}

func replyCodeGroups(n ast.Node, source []byte) [][2]int {
	lines := strings.Count(replyCodeValue(n, source), "\n") + 1
	if lines <= sweetReplyChunkTargetLines {
		return nil
	}
	groups := (lines + sweetReplyChunkTargetLines - 1) / sweetReplyChunkTargetLines
	if groups < 2 {
		return nil
	}
	base, rem := lines/groups, lines%groups
	out := make([][2]int, 0, groups)
	from := 0
	for i := 0; i < groups; i++ {
		size := base
		if i < rem {
			size++
		}
		out = append(out, [2]int{from, from + size})
		from += size
	}
	return out
}

func replyNodeChunks(template replyChunk, node ast.Node, source []byte) []replyChunk {
	switch n := node.(type) {
	case *ast.List:
		if groups := replyListGroups(n, source); len(groups) > 1 {
			out := make([]replyChunk, 0, len(groups))
			for i, g := range groups {
				ch := replyChunk{part: template.part, start: template.start, end: template.end,
					listSplit: true, listFrom: g[0], listTo: g[1]}
				if i == 0 {
					ch.first, ch.mainRule, ch.progressRule = template.first, template.mainRule, template.progressRule
				}
				out = append(out, ch)
			}
			return out
		}
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		if groups := replyCodeGroups(n, source); len(groups) > 1 {
			value, lang := replyCodeValue(n, source), replyCodeLanguage(n, source)
			hash := replyCodeHash(value)
			out := make([]replyChunk, 0, len(groups))
			for i, g := range groups {
				ch := replyChunk{part: template.part, start: template.start, end: template.end,
					codeSplit: true, codeFrom: g[0], codeTo: g[1],
					codeValue: value, codeLanguage: lang, codeHash: hash}
				if i == 0 {
					ch.first, ch.mainRule, ch.progressRule = template.first, template.mainRule, template.progressRule
				}
				out = append(out, ch)
			}
			return out
		}
	}
	return []replyChunk{template}
}

func sweetReplyChunks(m *paneMessage) []replyChunk {
	if m == nil || m.FromUser || m.Notice || len(m.Text) < sweetReplyChunkMinBytes {
		return nil
	}
	if m.replyChunksDone {
		return m.replyChunks
	}
	m.replyChunksDone = true
	beforeDoc, beforeSource, afterDoc, afterSource := m.splitDocuments()
	type part struct {
		doc    ast.Node
		source []byte
	}
	var parts []part
	if beforeDoc != nil && afterDoc != nil {
		parts = []part{{beforeDoc, beforeSource}, {afterDoc, afterSource}}
	} else {
		doc, source := m.document()
		if doc == nil {
			return nil
		}
		parts = []part{{doc, source}}
	}
	var chunks []replyChunk
	firstOverall := true
	for pi, pt := range parts {
		for i, node := range replyDocChildren(pt.doc) {
			template := replyChunk{part: uint8(pi), start: i, end: i + 1,
				first: pi == 0 && i == 0, mainRule: firstOverall, progressRule: pi == 1 && i == 0}
			firstOverall = false
			chunks = append(chunks, replyNodeChunks(template, node, pt.source)...)
		}
	}
	if len(chunks) < 2 {
		return nil
	}
	m.replyChunks = chunks
	return chunks
}

// sweetAppReplyChunk draws one planned block row in the same style as
// sweetAppReplyBody, with the answer's rules on the first row of each part.
func sweetAppReplyChunk(tk tokens, m *paneMessage, style replyStyle, ch replyChunk) {
	if ch.mainRule {
		// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.08)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Foreground.Alpha(0.08)), s.Margin(9, 0, 13, 0))
	}
	if ch.progressRule {
		// TODO(mygo 1.0): .Background(tk.Foreground.Alpha(0.10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Foreground.Alpha(0.10)), s.Margin(8, 0, 12, 0))
	}
	doc, source := replyPartDocument(m, ch.part)
	nodes := replyDocChildren(doc)
	if ch.start >= len(nodes) {
		return
	}
	node := nodes[ch.start]
	if ch.listSplit {
		if list, ok := node.(*ast.List); ok {
			replyListChunk(tk, source, list, style, ch.listFrom, ch.listTo)
		}
		return
	}
	if ch.codeSplit {
		switch node.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			replyCodeChunk(tk, source, node, style, ch)
		}
		return
	}
	for i := ch.start; i < ch.end && i < len(nodes); i++ {
		replyBlock(tk, source, nodes[i], style, ch.first && i == ch.start)
	}
}

var replyMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// agentTalks reports whether an agent reports both sides of its conversation,
// the prompt the user sent and the answer the turn ended with. The others
// report no words at all, and there is nothing to show for them.
func agentTalks(k agentKind) bool {
	return k == agentSweetBolt
}

// addUserMessage keeps what the user said to start a turn.
func (p *pane) addUserMessage(agent agentKind, session, text string) {
	p.addMessage(paneMessage{FromUser: true, Agent: agent, Session: session, Text: text})
}

// addReplyMessage keeps the answer a turn ended with.
func (p *pane) addReplyMessage(agent agentKind, session, text string) {
	p.addMessage(paneMessage{Agent: agent, Session: session, Text: text})
}

// addMessage appends one side of the conversation. A message with no words
// adds nothing: a turn that only ran tools has no new words, and the
// conversation before it is still what the pane can show. An agent other than
// the one the log holds is a new conversation, so its first words start one.
func (p *pane) addMessage(m paneMessage) {
	if p == nil || strings.TrimSpace(m.Text) == "" {
		return
	}
	if m.FromUser && len(p.conversation) > 0 {
		// Two sources can report one prompt: an event may name a turn from
		// the session's last message while its start event reports the same
		// words. The reports can land minutes apart and need not space
		// their words the same way. The user said it once: a prompt
		// repeating the last one, with no answer since, is that second report.
		if last := p.conversation[len(p.conversation)-1]; last.FromUser &&
			last.Agent == m.Agent &&
			(last.Session == "" || m.Session == "" || last.Session == m.Session) &&
			strings.TrimSpace(last.Text) == strings.TrimSpace(m.Text) {
			return
		}
	}
	if agent := p.conversationAgent(); agent != "" && agent != m.Agent {
		p.clearConversation()
	}
	m.Text, m.Truncated = capMessage(m.Text, replyMaxBytes)
	m.At = time.Now()
	p.conversation = append(p.conversation, m)
	p.trimConversation()
}

// conversationAgent names the agent whose words the log holds.
func (p *pane) conversationAgent() agentKind {
	if p == nil || len(p.conversation) == 0 {
		return ""
	}
	return p.conversation[len(p.conversation)-1].Agent
}

// clearConversation forgets the log, for a pane that starts another one.
func (p *pane) clearConversation() {
	p.conversation = nil
	p.conversationTrimmed = false
}

// conversationStale reports that the log belongs to another conversation of
// the same agent: a session that is known on both sides and differs, or a
// session this log never learned. Only the agent that owns the log can clear
// it, so a stray announcement from another one leaves it alone.
func (p *pane) conversationStale(agent agentKind, session string) bool {
	if len(p.conversation) == 0 {
		return false
	}
	last := p.conversation[len(p.conversation)-1]
	if last.Agent != agent {
		return false
	}
	return last.Session == "" || session == "" || last.Session != session
}

// capMessage cuts a message to max bytes on a rune boundary.
func capMessage(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	text = text[:max]
	for len(text) > 0 && !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text, true
}

// trimConversation drops the oldest turns once the log is past its cap.
func (p *pane) trimConversation() {
	total := 0
	for _, m := range p.conversation {
		total += len(m.Text)
	}
	drop := 0
	for total > conversationMaxBytes && drop < len(p.conversation)-1 {
		total -= len(p.conversation[drop].Text)
		drop++
	}
	if drop == 0 {
		return
	}
	p.conversation = append([]paneMessage(nil), p.conversation[drop:]...)
	p.conversationTrimmed = true
}

// replyReaderSize is the size the conversation is read at: the terminal's
// own, so the reader and the pane it belongs to are set in the same type.
func (w *workspace) replyReaderSize() float32 {
	return w.terminalFontSize()
}

// replyReaderFont is the family the conversation is read in: the terminal's,
// so a reader's prose and the pane's output are the same letterforms.
func (w *workspace) replyReaderFont() string {
	return w.terminalTextFont().Family
}

// replyMeasureFor is how wide the conversation reads at size: about 49
// characters, short enough to follow a line back to its start.
func replyMeasureFor(size float32) float32 {
	measure := size * 49
	if measure > 980 {
		measure = 980
	}
	return measure
}

// replyState is the reader column, open over the canvas the way the files
// drawer is. msgs is the log as it stood when the reader opened, so a turn
// ending behind it does not move the text under the reader's eyes.
type replyState struct {
	open    bool
	closing bool
	width   float32
	pane    *pane
	agent   agentKind
	msgs    []paneMessage
	trimmed bool
	// gen restarts the reader's scroll when a different conversation opens.
	gen int
	// toEnd asks the column to open on its newest turn, which is what the
	// user came to read; scroll is where it shows the text.
	toEnd  bool
	scroll *ui.ScrollState
	// wide fills the window with the reader, for reading a long answer
	// without the panes beside it.
	wide bool
	// slide moves the column in from the right edge and out again, and
	// widthAnim eases it to the width it is dragged to. Made once, by
	// replyMotion, and read in the panel's style as they move.
	slide      *ui.Animated
	widthAnim  *ui.Animated
	resizing   bool
	resizeFrom float32
}

// replySlideOffset is how far off the right edge the reader starts and ends
// its slide: it comes in from there and goes back out to it, faded as it
// goes.
const replySlideOffset float32 = 32

// widthValue is the width the reader asks for, wide or not.
func (r *replyState) widthValue() float32 {
	if r.width <= 0 {
		return replyWidthDefault
	}
	return r.width
}

// scrollState is where the reader shows its text: one state for as long as
// the reader lives, so a conversation keeps the place it was read at until
// another one opens.
func (r *replyState) scrollState() *ui.ScrollState {
	if r.scroll == nil {
		r.scroll = ui.NewScrollState()
	}
	return r.scroll
}

// replyMotion is the reader's two animated values, made once with the window:
// the width it is dragged to, and its slide off the right edge while it is
// out.
func (w *workspace) replyMotion() {
	r := &w.reply
	if r.slide != nil && r.widthAnim != nil {
		return
	}
	a := ui.Animation{Duration: sidebarMotion, Ease: ui.EaseOut}
	if r.widthAnim == nil {
		r.widthAnim = ui.AnimateTo(func() float32 {
			w.revision().Get()
			return r.widthValue()
		}, a)
	}
	if r.slide == nil {
		r.slide = ui.AnimateTo(func() float32 {
			w.revision().Get()
			if r.open && !r.closing {
				return 0
			}
			return replySlideOffset
		}, a)
	}
}

// openReply shows p's conversation. It returns false when the pane has no
// words to show, which is the normal state of a pane the user has not talked
// to, or whose agent reports none.
func (w *workspace) openReply(p *pane) bool {
	if p == nil || p.remote != nil || len(p.conversation) == 0 {
		return false
	}
	// The files drawer and the reader are both right-hand columns; showing
	// both would stack one over the other.
	if w.drawer.open || w.drawer.closing {
		if w.drawer.dirtyTab() != nil {
			// Ask before the editor's words go, and open the reader once
			// they have. showReply skips the drawer guard: the tabs are
			// going with the drawer, so there is nothing left to ask.
			w.askDiscardDrawerTabs(func() {
				w.closeDrawerNow()
				w.showReply(p)
			})
			return true
		}
		w.closeDrawerNow()
	}
	w.showReply(p)
	return true
}

// showReply puts p's conversation in the right-hand column, the drawer
// already on its way out.
func (w *workspace) showReply(p *pane) {
	r := &w.reply
	r.open = true
	r.closing = false
	r.pane = p
	r.agent = p.conversationAgent()
	// The messages are copied so the column keeps the log it opened with; a
	// markdown document already parsed travels with the copy.
	r.msgs = append([]paneMessage(nil), p.conversation...)
	r.trimmed = p.conversationTrimmed
	r.toEnd = true
	r.scroll = ui.NewScrollState()
	r.gen++
	w.invalidate()
}

// toggleReply opens the reader, or closes it when it already shows p. A pane
// with nothing said in it says so instead of opening an empty column.
func (w *workspace) toggleReply(p *pane) {
	if w.reply.open && w.reply.pane == p {
		w.closeReply()
		return
	}
	if !w.openReply(p) {
		w.flash(locales.ReplyNone())
	}
}

// closeReply slides the reader out and forgets what it showed once the
// animation is over.
func (w *workspace) closeReply() {
	r := &w.reply
	if !r.open {
		return
	}
	r.open = false
	r.closing = true
	w.invalidate()
	time.AfterFunc(sidebarMotion, func() {
		w.onMain(func() {
			if w.reply.open {
				return
			}
			w.reply.closing = false
			w.reply.pane = nil
			w.reply.agent = ""
			w.reply.msgs = nil
			w.reply.trimmed = false
			w.reply.toEnd = false
			w.reply.scroll = ui.NewScrollState()
			w.invalidate()
		})
	})
}

// replyView is the reader column itself. Like the drawer it is built only
// while it opens, shows, or slides out.
func (w *workspace) replyView(tk tokens) {
	r := &w.reply
	// The slide and the width are made once, with the window: the panel is
	// made again as the app changes, and the values carry its motion across
	// those builds.
	w.replyMotion()
	w.live(func() {
		if !r.open && !r.closing {
			return
		}
		// The pane the snapshot belongs to can go away while the reader is
		// open: closing it, or leaving its session, makes the old
		// conversation stop being what the window is about.
		if r.open && (r.pane == nil || w.paneByID(r.pane.ID) != r.pane ||
			w.sessionOf(r.pane) != w.selected()) {
			w.closeReply()
			if !r.closing {
				return
			}
		}
		// A reply is its own surface, as the drawer is: the theme's background
		// and a hairline, not glass over the terminal. It comes in from the
		// right edge, fading as it slides, and goes back the same way.
		el := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0),
			s.Overflow(s.Clip),
			s.Width(func() float32 { return r.widthAnim.Get() }),
			s.X(func() float32 { return r.slide.Get() }),
			s.Opacity(func() float32 { return 1 - r.slide.Get()/replySlideOffset }),
			s.Background(tk.Background), s.BorderWidth(0, 0, 0, 1), s.BorderColor(tk.Border))
		if r.wide {
			el = el.Style(s.Width(s.Percent(100)))
		}
		el = sheet(el, tk)
		el.OverlayShortcut(0, ui.KeyEscape, func() {
			w.closeReply()
		})
		el.Children(func() {
			w.replyResizer(tk)
			w.replyHeader(tk)
			w.replyBody(tk)
		})
	})
}

// replyResizer is the reader's left edge, dragged to widen or narrow it for
// this session. It starts at the width the drawer uses for a file.
func (w *workspace) replyResizer(tk tokens) {
	r := &w.reply
	edge := ui.Box().Style(s.Position(s.Absolute), s.Left(-3), s.Top(0), s.Width(6), s.Height(s.Fill), s.Cursor(s.CursorResizeEW))
	// The press captures the pointer, so its moves come here wherever it
	// goes: the edge follows the hand instead of waiting for the pointer to
	// stay on it.
	edge.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			r.resizing = true
			r.resizeFrom = ev.Window.X
		case ui.PointerMove:
			if !r.resizing {
				return
			}
			// The edge itself moves as the width changes, so the hand's
			// place in the window is what the drag measures.
			dx := ev.Window.X - r.resizeFrom
			r.resizeFrom = ev.Window.X
			if dx == 0 {
				return
			}
			// Dragging the edge is asking for a width again, not for the window.
			r.wide = false
			next := r.widthValue() - dx
			if next < replyWidthMin {
				next = replyWidthMin
			}
			if next > replyWidthMax {
				next = replyWidthMax
			}
			r.width = next
			if r.widthAnim != nil {
				r.widthAnim.Set(next)
			}
		case ui.PointerRelease, ui.PointerCancel:
			r.resizing = false
		}
	})
}

// replyHeader names the agent and whose conversation this is, with copy and
// close on the right.
func (w *workspace) replyHeader(tk tokens) {
	r := &w.reply
	// The logo sits at 9 so the title's 28 is the same rail the conversation
	// hangs from; the panel reads as one column, header included.
	ui.Row().Style(s.Height(headerHeight), s.NoShrink(true), s.Width(s.Fill), s.Padding(0, 8, 0, 9), s.BorderColor(tk.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(1)).Children(func() {
			if len(r.msgs) > 0 {
				if src := agentLogoSource(r.agent, tk); src != nil {
					imageOf(src).Style(s.Width(13), s.Height(13))
				}
				title := locales.ReplyTitle(r.agent.name())
				ui.Text(title).Style(s.FontSize(12), s.FontWeight(500), s.SingleLine(true), s.Shrink(1), s.TextColor(tk.Foreground))
				meta := locales.ReplyMeta(strconv.Itoa(len(r.msgs)))
				ui.Text(meta).Style(s.FontSize(10.5), s.SingleLine(true), s.TextColor(tk.MutedForeground))
			}
		})
		ui.Spacer()
		if len(r.msgs) > 0 {
			w.replyCopyButton(tk, conversationMarkdown(r.msgs))
		}
		w.replyWideButton(tk)
		iconButtonInFrame(tk, "x", func() { w.closeReply() }, locales.ReplyClose())
	})
}

// replyWideButton fills the window with the reader, and gives the panes back
// when the answer is read.
func (w *workspace) replyWideButton(tk tokens) {
	r := &w.reply
	name, hint := "expand", locales.ReplyExpand()
	if r.wide {
		name, hint = "collapse", locales.ReplyCollapse()
	}
	iconButtonInFrame(tk, name, func() {
		r.wide = !r.wide
		w.invalidate()
	}, hint)
}

// conversationMarkdown is the whole conversation as one document, each side
// named, so a copy reads as a transcript rather than as loose prose.
func conversationMarkdown(msgs []paneMessage) string {
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n\n---\n\n")
		}
		name := m.Agent.name()
		if m.FromUser {
			name = locales.ReplyUser()
		}
		b.WriteString("**" + name + "**\n\n")
		b.WriteString(strings.TrimSpace(m.Text))
	}
	return b.String()
}

// replyCopyButton puts the conversation's markdown on the clipboard, which is
// more useful than copying its typeset words.
func (w *workspace) replyCopyButton(tk tokens, text string) {
	el := ui.Row().Style(s.Height(22), s.Padding(0, 8), s.Radius(5), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(tk.Control.Alpha(0.2))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}, Colors: true})).
		Role(ui.RoleButton).Label(locales.ReplyCopy())
	el.OnClick(func() {
		mygo.Clipboard.WriteText(text)
		w.flash(locales.ReplyCopied())
	}).Children(func() {
		ui.Text(locales.ReplyCopy()).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tk.MutedForeground))
	})
}

// replyBody is the scrolling column of typeset markdown: the user's turns and
// the agent's answers in the order they were said, in the terminal's own type
// and size. The text keeps its measure however wide the reader is dragged.
func (w *workspace) replyBody(tk tokens) {
	r := &w.reply
	r.scrollState()
	size, family := w.replyReaderSize(), w.replyReaderFont()
	scroll := ui.ScrollView().Key(r.gen).Style(s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(r.scroll)
	if r.toEnd && r.scroll.MaxY() > 0 {
		// The column knows how tall the conversation is only after it has
		// laid it out, so the scroll to its end waits for that frame.
		r.toEnd = false
		r.scroll.ScrollTo(0, r.scroll.MaxY())
	}
	scroll.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(replyMeasureFor(size)), s.Padding(22, 28, 36, 28)).Selectable().Children(func() {
				if len(r.msgs) == 0 {
					ui.Text(locales.ReplyEmpty()).Style(s.Font(family), s.FontSize(size-4), s.TextColor(tk.MutedForeground))
					return
				}
				if r.trimmed {
					ui.Text(locales.ReplyTrimmed()).Style(s.Font(family), s.FontSize(size-4), s.Margin(0, 0, 16, 0), s.TextColor(tk.MutedForeground))
				}
				for i := range r.msgs {
					w.replyMessage(tk, &r.msgs[i], i == 0, size, family)
				}
			})
		})
	})
}

// replyMessage lays out one side of the conversation. What the user said hangs
// on a rule at the left under its own label; the answer hangs on the same rule
// at the right, so the two speakers are told apart at a glance.
func (w *workspace) replyMessage(tk tokens, m *paneMessage, first bool, size float32, family string) {
	doc, source := m.document()
	if !m.FromUser {
		if doc == nil {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Shrink(1)).Children(func() {
				replyBlocks(tk, source, doc, replyStyle{
					size: size, family: family, color: tk.Foreground,
				}, true)
				if m.Truncated {
					ui.Text(locales.ReplyTruncated()).Style(s.Font(family), s.FontSize(size-4), s.Margin(8, 0, 0, 0), s.TextColor(tk.MutedForeground))
				}
			})
			ui.Box().Style(s.Width(2), s.Radius(1), s.Background(tk.Control), s.AlignSelf(s.Stretch))
		})
		return
	}
	top := float32(28)
	if first {
		top = 0
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(12), s.Margin(top, 0, 10, 0)).Children(func() {
		ui.Box().Style(s.Width(2), s.Radius(1), s.Background(tk.Control), s.AlignSelf(s.Stretch))
		ui.Column().Style(s.Grow(1), s.Shrink(1)).Children(func() {
			label := locales.ReplyUser() + " · " + m.At.Format("15:04")
			ui.Text(label).Style(s.Font(family), s.FontSize(size-4.5), s.FontWeight(500), s.TextColor(tk.MutedForeground), s.Margin(0, 0, 5, 0))
			if doc == nil {
				return
			}
			replyBlocks(tk, source, doc, replyStyle{
				size: size - 0.5, family: family, color: tk.Foreground,
			}, true)
			if m.Truncated {
				ui.Text(locales.ReplyTruncated()).Style(s.Font(family), s.FontSize(size-4), s.Margin(6, 0, 0, 0), s.TextColor(tk.MutedForeground))
			}
		})
	})
}

// replyStyle is how inline text reads inside one block. Zero fields inherit
// from the RichText around them.
type replyStyle struct {
	size      float32
	family    string
	weight    int
	italic    bool
	color     s.Color
	underline bool
	strike    bool
	code      bool
	// syntax turns on source colouring (chroma for fenced code, semantic
	// colours for inline code) the way Sweet's own markdown renderer does.
	syntax bool
	// reading marks prose set in a proportional reading font: it takes no
	// terminal grid correction or kern=0, and uses lineHeight and paraGap
	// when they are set.
	reading    bool
	streaming  bool
	lineHeight float32
	paraGap    float32
}

// replyEmphasisFont returns the family a weighted run should use. The
// terminal's Chinese fallback TsangerJinKai02 ships a single weight, and the
// renderer does not embolden a fallback that lacks a bold face; dropping it
// lets PingFang SC draw the bold Chinese while the primary terminal font and
// its other fallbacks stay in place.
func replyEmphasisFont(family string) string {
	if family == "" || !strings.Contains(family, "TsangerJinKai02") {
		return family
	}
	parts := strings.Split(family, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" || strings.EqualFold(name, "TsangerJinKai02") {
			continue
		}
		out = append(out, name)
	}
	return strings.Join(out, ", ")
}

// replyBlocks lays out the block children of n in order. first marks the one
// that opens a message, which takes the room it needs from the question above
// rather than from the space between turns.
func replyBlocks(tk tokens, source []byte, n ast.Node, base replyStyle, first bool) {
	stream := base.streaming
	base.streaming = false
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		if stream {
			block := ui.Column().Style(s.Width(s.Fill),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
				s.Enter(s.Y(5), s.Opacity(0)),
			)
			block.Children(func() {
				replyBlock(tk, source, child, base, first)
			})
		} else {
			replyBlock(tk, source, child, base, first)
		}
		first = false
	}
}

func replyBlock(tk tokens, source []byte, n ast.Node, base replyStyle, first bool) {
	switch n := n.(type) {
	case *ast.Heading:
		replyHeading(tk, source, n, base, first)
	case *ast.Paragraph:
		replyParagraph(tk, source, n, base)
	case *ast.TextBlock:
		replyParagraph(tk, source, n, base)
	case *ast.List:
		replyList(tk, source, n, base)
	case *ast.Blockquote:
		replyBlockquote(tk, source, n, base)
	case *ast.FencedCodeBlock:
		replyCode(tk, source, n, string(n.Language(source)), base)
	case *ast.CodeBlock:
		replyCode(tk, source, n, "", base)
	case *ast.ThematicBreak:
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.Border), s.Margin(12, 0, 2, 0))
	case *ast.HTMLBlock:
		replyRawHTML(tk, source, n)
	case *gast.Table:
		replyTable(tk, source, n, base)
	default:
		if n.HasChildren() {
			replyBlocks(tk, source, n, base, false)
		}
	}
}

// replyHeading is a heading at one of the reader's three sizes, with room
// above it so sections separate without a rule.
func replyHeading(tk tokens, source []byte, n *ast.Heading, base replyStyle, first bool) {
	body := base.size
	if body == 0 {
		body = 13
	}
	size, weight, top := body, 600, float32(12)
	switch n.Level {
	case 1:
		size, top = body+5, 6
	case 2:
		size, top = body+3, 18
	case 3:
		size, top = body+1, 14
	}
	if first {
		top = 4
	}
	family := base.family
	if weight >= 600 {
		family = replyEmphasisFont(family)
	}
	el := ui.RichText(func() {}).Style(s.FontSize(size), s.FontWeight(s.Weight(weight)), s.TextColor(tk.Foreground), s.LineHeight(1.3), s.Margin(top, 0, 2, 0))
	if family != "" {
		el = el.Style(s.Font(family))
	}
	el.Children(func() {
		replyInlineChildren(tk, source, n, replyStyle{
			size: size, family: family, weight: weight, color: tk.Foreground,
			reading: base.reading, lineHeight: base.lineHeight, paraGap: base.paraGap,
		})
	})
}

// replyParagraph is running text: a paragraph, or the tight item of a list.
func replyParagraph(tk tokens, source []byte, n ast.Node, base replyStyle) {
	if !n.HasChildren() {
		return
	}
	style := base
	if style.size == 0 {
		style.size = 13
	}
	if style.color.A == 0 {
		style.color = tk.Foreground
	}
	lh := style.lineHeight
	if lh <= 0 {
		lh = 1.6
	}
	attrs := []s.Attr{s.FontSize(style.size), s.TextColor(style.color), s.LineHeight(lh)}
	if style.family != "" {
		attrs = append(attrs, s.Font(style.family))
	}
	if _, tight := n.Parent().(*ast.ListItem); !tight && n.NextSibling() != nil {
		gap := style.paraGap
		if gap <= 0 {
			gap = 8
		}
		attrs = append(attrs, s.Margin(0, 0, gap, 0))
	}
	if style.weight > 0 {
		attrs = append(attrs, s.FontWeight(style.weight))
	}
	el := ui.RichText(func() {}).Style(attrs...)
	el.Children(func() {
		replyInlineChildren(tk, source, n, style)
	})
}

// listTask reports whether an item opens with a GFM task box, and whether
// that box is checked. The box is the item's marker instead of its bullet.
func listTask(li *ast.ListItem) (checked, ok bool) {
	block := li.FirstChild()
	if block == nil {
		return false, false
	}
	box, ok := block.FirstChild().(*gast.TaskCheckBox)
	if !ok {
		return false, false
	}
	return box.IsChecked, true
}

// replyList indents each item under its marker. A nested list is a block in
// the item's own column, so its markers step in with the content.
func replyList(tk tokens, source []byte, n *ast.List, base replyStyle) {
	ordered := n.IsOrdered()
	size := base.size
	if size <= 0 {
		size = 13
	}
	// The gutter fits the widest marker at the body's size. A marker shares
	// the paragraph's font, size and line height so its baseline sits with the
	// first line instead of riding above it.
	markerW := float32(18)
	if ordered {
		items := 0
		for item := n.FirstChild(); item != nil; item = item.NextSibling() {
			if _, ok := item.(*ast.ListItem); ok {
				items++
			}
		}
		if items > 0 {
			widest := fmt.Sprintf("%d.", n.Start+items-1)
			if need := size * 0.65 * float32(utf8.RuneCountInString(widest)); need > markerW {
				markerW = need
			}
		}
	}
	markerLabel := func(label string, color s.Color) {
		lh := base.lineHeight
		if lh <= 0 {
			lh = 1.6
		}
		attrs := []s.Attr{s.FontSize(size), s.LineHeight(lh), s.TextColor(color)}
		if base.family != "" {
			attrs = append(attrs, s.Font(base.family))
			if !base.reading {
				attrs = append(attrs, s.FontFeatures("kern=0"))
			}
		}
		ui.Text(label).Style(attrs...)
	}
	number := n.Start
	list := ui.Column().Style(s.Gap(4), s.Margin(2, 0, 4, 0))
	list.Children(func() {
		for item := n.FirstChild(); item != nil; item = item.NextSibling() {
			li, ok := item.(*ast.ListItem)
			if !ok {
				continue
			}
			row := ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8))
			row.Children(func() {
				marker := ui.Column().Style(s.Width(markerW), s.NoShrink(true), s.Align(s.End))
				marker.Children(func() {
					if checked, task := listTask(li); task {
						// A task's box is its marker; the checkbox itself
						// is not drawn again in the text.
						label, color := "○", tk.MutedForeground
						if checked {
							label, color = "✓", tk.Working
						}
						markerLabel(label, color)
						return
					}
					label := "•"
					if ordered {
						label = fmt.Sprintf("%d.", number)
						number++
					}
					markerLabel(label, tk.MutedForeground)
				})
				content := ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4))
				content.Children(func() {
					// TODO(mygo 1.0): replyBlocks reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
					replyBlocks(tk, source, li, base, false)
				})
			})
		}
	})
}

func replyListMarkers(n *ast.List, items []*ast.ListItem) []string {
	markers := make([]string, len(items))
	number := n.Start
	for i, li := range items {
		if _, task := listTask(li); task {
			continue
		}
		if n.IsOrdered() {
			markers[i] = fmt.Sprintf("%d.", number)
			number++
		} else {
			markers[i] = "•"
		}
	}
	return markers
}

func replyListMarkerWidth(n *ast.List, count int, size float32) float32 {
	w := float32(18)
	if n.IsOrdered() && count > 0 {
		widest := fmt.Sprintf("%d.", n.Start+count-1)
		if need := size * 0.65 * float32(utf8.RuneCountInString(widest)); need > w {
			w = need
		}
	}
	return w
}

// replyListChunk draws a range of one list's items. The gutter is measured
// over the whole list, and margins reproduce the original list's gaps across
// the row boundaries.
func replyListChunk(tk tokens, source []byte, n *ast.List, base replyStyle, from, to int) {
	items := replyListItems(n)
	if len(items) == 0 {
		return
	}
	if from < 0 {
		from = 0
	}
	if to > len(items) {
		to = len(items)
	}
	if from >= to {
		return
	}
	ordered := n.IsOrdered()
	size := base.size
	if size <= 0 {
		size = 13
	}
	markers := replyListMarkers(n, items)
	markerW := replyListMarkerWidth(n, len(items), size)
	markerLabel := func(label string, color s.Color) {
		lh := base.lineHeight
		if lh <= 0 {
			lh = 1.6
		}
		attrs := []s.Attr{s.FontSize(size), s.LineHeight(lh), s.TextColor(color)}
		if base.family != "" {
			attrs = append(attrs, s.Font(base.family))
			if !base.reading {
				attrs = append(attrs, s.FontFeatures("kern=0"))
			}
		}
		ui.Text(label).Style(attrs...)
	}
	top := float32(4)
	if from == 0 {
		top = 2
	}
	bottom := float32(0)
	if to >= len(items) {
		bottom = 4
	}
	list := ui.Column().Style(s.Gap(4), s.Margin(top, 0, bottom, 0))
	list.Children(func() {
		for i := from; i < to; i++ {
			li := items[i]
			row := ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8))
			row.Children(func() {
				// TODO(mygo 1.0): .Width(markerW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				marker := ui.Column().Style(s.Width(markerW), s.NoShrink(true), s.Align(s.End))
				marker.Children(func() {
					if checked, task := listTask(li); task {
						label, color := "○", tk.MutedForeground
						if checked {
							label, color = "✓", tk.Working
						}
						markerLabel(label, color)
						return
					}
					label := markers[i]
					if !ordered {
						label = "•"
					}
					markerLabel(label, tk.MutedForeground)
				})
				content := ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4))
				content.Children(func() {
					replyBlocks(tk, source, li, base, false)
				})
			})
		}
	})
}

// replyBlockquote sets its contents off with a vertical rule and the quieter
// text colour, as a quotation reads on the web.
func replyBlockquote(tk tokens, source []byte, n *ast.Blockquote, base replyStyle) {
	quote := base
	quote.color = tk.MutedForeground
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(12), s.Margin(4, 0, 6, 0)).
		Children(func() {
			ui.Box().Style(s.Width(2), s.Background(tk.Control), s.AlignSelf(s.Stretch))
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(8)).Children(func() {
				replyBlocks(tk, source, n, quote, false)
			})
		})
}

// replyCode is a fenced or indented code block: its language, when it has
// one, over a monospaced surface that keeps blank lines and leading spaces.
func replyCodeValue(n ast.Node, source []byte) string {
	value := ""
	if lines := n.Lines(); lines != nil && lines.Len() > 0 {
		value = string(lines.Value(source))
	} else if text, ok := n.(*ast.FencedCodeBlock); ok {
		value = string(text.Text(source))
	} else if text, ok := n.(*ast.CodeBlock); ok {
		value = string(text.Text(source))
	}
	return strings.TrimRight(value, "\n")
}

func replyCodeLanguage(n ast.Node, source []byte) string {
	if f, ok := n.(*ast.FencedCodeBlock); ok {
		return string(f.Language(source))
	}
	return ""
}

// replyCode is a fenced or indented code block: its language, when it has
// one, over a monospaced surface that keeps blank lines and leading spaces.
func replyCode(tk tokens, source []byte, n ast.Node, language string, base replyStyle) {
	mono := base.size
	if mono == 0 {
		mono = 13
	}
	mono -= 1.5
	value := replyCodeValue(n, source)
	if value == "" {
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Radius(chromeRadius), s.Background(tk.Muted), s.BorderWidth(1), s.BorderColor(tk.Border), s.Padding(9, 11), s.Margin(6, 0, 8, 0)).
		Children(func() {
			if lang := strings.TrimSpace(language); lang != "" {
				ui.Text(lang).Style(s.Font(replyMonoFont), s.FontSize(mono-1), s.TextColor(tk.MutedForeground), s.Margin(0, 0, 6, 0))
			}
			if base.syntax {
				replyCodeHighlighted(tk, value, language, mono)
				return
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, line := range strings.Split(value, "\n") {
				if line == "" {
					// An empty Text measures nothing; a space keeps the
					// line's height, and the gap inside the code.
					line = " "
				}
				ui.Text(line).Style(s.Font(replyMonoFont), s.FontSize(mono), s.TextColor(tk.Foreground), s.FixedLineHeight(mono*1.5))
			}
		})
}

// replySyntaxStyle is the chroma style the code colours come from: One
// Dark for dark panes, GitHub for light ones so the colours stay readable on
// paper.
func replySyntaxStyle(dark bool) *chroma.Style {
	name := "github"
	if dark {
		name = "onedark"
	}
	if st := styles.Get(name); st != nil {
		return st
	}
	return styles.Get("onedark")
}

type replyCodeSpan struct {
	text   string
	color  s.Color
	weight int
	italic bool
}

type replyCodeCacheKey struct {
	hash uint64
	size int
	lang string
	dark bool
}

var replyCodeCache struct {
	sync.Mutex
	entries map[replyCodeCacheKey][][]replyCodeSpan
}

func replyCodeHash(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

// replyCachedCodeLines tokenises one fenced block once per (language, dark)
// and caches its coloured lines. The transcript keeps these lines across
// frames and reuses them while scrolling or typing in the composer.
func replyCachedCodeLines(value, language string, dark bool) [][]replyCodeSpan {
	return replyCachedCodeLinesHash(value, language, dark, replyCodeHash(value))
}

func replyCachedCodeLinesHash(value, language string, dark bool, hash uint64) [][]replyCodeSpan {
	lang := strings.TrimSpace(strings.ToLower(language))
	if lang == "" {
		return nil
	}
	style := replySyntaxStyle(dark)
	if style == nil {
		return nil
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		return nil
	}
	key := replyCodeCacheKey{hash: hash, size: len(value), lang: lang, dark: dark}
	replyCodeCache.Lock()
	if lines, ok := replyCodeCache.entries[key]; ok {
		replyCodeCache.Unlock()
		return lines
	}
	replyCodeCache.Unlock()
	var lines [][]replyCodeSpan
	cur := []replyCodeSpan{}
	push := func(text string, col s.Color, weight int, italic bool) {
		if text == "" {
			return
		}
		for i, part := range strings.Split(text, "\n") {
			if i > 0 {
				lines = append(lines, cur)
				cur = nil
			}
			if part == "" {
				continue
			}
			cur = append(cur, replyCodeSpan{text: part, color: col, weight: weight, italic: italic})
		}
	}
	toks, err := chroma.Tokenise(chroma.Coalesce(lexer), nil, value)
	if err != nil || len(toks) == 0 {
		return nil
	}
	for _, tok := range toks {
		if tok.Value == "" {
			continue
		}
		entry := style.Get(tok.Type)
		col := s.Color{}
		if entry.Colour.IsSet() {
			col = s.RGB(entry.Colour.Red(), entry.Colour.Green(), entry.Colour.Blue())
		}
		weight := 0
		if entry.Bold == chroma.Yes {
			weight = 600
		}
		push(tok.Value, col, weight, entry.Italic == chroma.Yes)
	}
	if len(lines) == 0 && len(cur) == 0 {
		return nil
	}
	lines = append(lines, cur)
	replyCodeCache.Lock()
	if replyCodeCache.entries == nil || len(replyCodeCache.entries) >= 256 {
		replyCodeCache.entries = map[replyCodeCacheKey][][]replyCodeSpan{}
	}
	replyCodeCache.entries[key] = lines
	replyCodeCache.Unlock()
	return lines
}

// replyCodeHighlighted draws one fenced code block with chroma's tokens,
// keeping the same one-element-per-line layout as the plain path. Unknown
// languages, or a lexer error, fall back to the plain foreground.
func replyCodeHighlighted(tk tokens, value, language string, mono float32) {
	lines := replyCachedCodeLines(value, language, tk.Dark)
	if len(lines) == 0 {
		lines = replyPlainCodeLines(value)
	}
	replyCodeDrawLines(tk, lines, mono)
}

func replyPlainCodeLines(value string) [][]replyCodeSpan {
	lines := make([][]replyCodeSpan, 0, strings.Count(value, "\n")+1)
	for _, part := range strings.Split(value, "\n") {
		if part == "" {
			lines = append(lines, nil)
		} else {
			lines = append(lines, []replyCodeSpan{{text: part}})
		}
	}
	return lines
}

func replyCodeDrawLines(tk tokens, lines [][]replyCodeSpan, mono float32) {
	lineH := mono * 1.5
	for _, line := range lines {
		if len(line) == 0 {
			// An empty row measures nothing; a space keeps its height.
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(" ").Style(s.Font(replyMonoFont), s.FontSize(mono), s.TextColor(tk.Foreground), s.FixedLineHeight(lineH))
			continue
		}
		spans := make([]ui.Span, 0, len(line))
		for _, sp := range line {
			font := replyMonoFont
			if sp.weight >= 600 {
				font = replyEmphasisFont(font)
			}
			col := sp.color
			if col.A == 0 {
				col = tk.Foreground
			}
			spans = append(spans, ui.Span{
				Text: sp.text, Style: s.Of(s.Font(font), s.FontSize(mono),
					s.TextColor(col), s.FontWeight(s.Weight(
						sp.weight)), s.Italic(sp.italic)),
			})
		}
		ui.Spans(spans).Style(s.FixedLineHeight(lineH))
	}
}

// replyCodeChunk draws a line range of one code block as rows that keep one
// continuous surface: side borders and padding run throughout, with the
// radius and outer margins only on the first and last pieces.
func replyCodeChunk(tk tokens, source []byte, n ast.Node, base replyStyle, ch replyChunk) {
	mono := base.size
	if mono == 0 {
		mono = 13
	}
	mono -= 1.5
	value, language, hash := ch.codeValue, ch.codeLanguage, ch.codeHash
	if value == "" {
		value = replyCodeValue(n, source)
		language = replyCodeLanguage(n, source)
		hash = replyCodeHash(value)
	}
	if value == "" {
		return
	}
	from, to := ch.codeFrom, ch.codeTo
	total := strings.Count(value, "\n") + 1
	if from < 0 {
		from = 0
	}
	if to > total {
		to = total
	}
	if from >= to {
		return
	}
	first, last := from == 0, to >= total
	topPad, bottomPad := float32(0), float32(0)
	if first {
		topPad = 9
	}
	if last {
		bottomPad = 9
	}
	topBorder, bottomBorder := float32(0), float32(0)
	if first {
		topBorder = 1
	}
	if last {
		bottomBorder = 1
	}
	tl, tr, br, bl := float32(0), float32(0), float32(0), float32(0)
	if first {
		tl, tr = chromeRadius, chromeRadius
	}
	if last {
		br, bl = chromeRadius, chromeRadius
	}
	topMargin, bottomMargin := float32(0), float32(0)
	if first {
		topMargin = 6
	}
	if last {
		bottomMargin = 8
	}
	// TODO(mygo 1.0): .Background(tk.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	col := ui.Column().Style(s.Width(s.Fill), s.Background(tk.Muted), s.BorderColor(tk.Border), s.Padding(topPad, 11, bottomPad, 11), s.Margin(topMargin, 0, bottomMargin, 0), s.BorderWidth(topBorder, 1, bottomBorder, 1), s.Radius(tl, tr, br, bl))
	col.Children(func() {
		if first && strings.TrimSpace(language) != "" {
			// TODO(mygo 1.0): .FontSize(mono - 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(tk.MutedForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(language).Style(s.Font(replyMonoFont), s.FontSize(mono-1), s.TextColor(tk.MutedForeground), s.Margin(0, 0, 6, 0))
		}
		if base.syntax {
			lines := replyCachedCodeLinesHash(value, language, tk.Dark, hash)
			if len(lines) == 0 {
				lines = replyPlainCodeLines(value)
			}
			a, b := from, to
			if b > len(lines) {
				b = len(lines)
			}
			if a > b {
				a = b
			}
			replyCodeDrawLines(tk, lines[a:b], mono)
			return
		}
		all := strings.Split(value, "\n")
		a, b := from, to
		if b > len(all) {
			b = len(all)
		}
		if a > b {
			a = b
		}
		for _, line := range all[a:b] {
			if line == "" {
				line = " "
			}
			// TODO(mygo 1.0): .FontSize(mono) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(tk.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FixedLineHeight(mono * 1.5) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(line).Style(s.Font(replyMonoFont), s.FontSize(mono), s.TextColor(tk.Foreground), s.FixedLineHeight(mono*1.5))
		}
	})
}

var replyCommandPrefixes = []string{
	"go ", "git ", "gh ", "npm ", "pnpm ", "yarn ", "bun ", "node ", "python", "pip ",
	"make ", "cargo ", "docker ", "kubectl ", "brew ", "ls ", "cat ", "cd ", "cp ",
	"mv ", "rm ", "mkdir ", "grep ", "rg ", "sed ", "awk ", "curl ", "wget ", "ssh ",
	"scp ", "tar ", "zip ", "unzip ", "open ", "defaults ", "plutil ", "codesign ",
	"xcrun ", "spctl ", "hdiutil ", "mygo ", "sweet ", "pi ", "swift ", "xcodebuild ",
	"gofmt ", "sh ", "bash ", "zsh ", "env ", "sudo ", "chmod ", "kill ", "ps ",
	"lsof ", "df ", "du ",
}

// replyInlineCodeColor gives inline code a semantic colour the way Sweet's
// markdown does: URLs blue, versions and hashes purple, paths green, commands
// and shortcuts cyan, and everything else warm orange.
func replyInlineCodeColor(tk tokens, raw string) s.Color {
	code := strings.TrimSpace(raw)
	orange := s.RGB(0xd1, 0x9a, 0x66)
	green := s.RGB(0x98, 0xc3, 0x79)
	cyan := s.RGB(0x56, 0xb6, 0xc2)
	purple := s.RGB(0xc6, 0x78, 0xdd)
	blue := s.RGB(0x61, 0xaf, 0xef)
	if !tk.Dark {
		orange = s.RGB(0xa8, 0x54, 0x00)
		green = s.RGB(0x2e, 0x7d, 0x32)
		cyan = s.RGB(0x00, 0x6d, 0x80)
		purple = s.RGB(0x7b, 0x2d, 0xa8)
		blue = s.RGB(0x1d, 0x4e, 0xd8)
	}
	if code == "" {
		return orange
	}
	if strings.HasPrefix(code, "http://") || strings.HasPrefix(code, "https://") || strings.HasPrefix(code, "ftp://") {
		return blue
	}
	if replyLooksVersion(code) || replyLooksHash(code) {
		return purple
	}
	if replyLooksPath(code) {
		return green
	}
	if replyLooksCommand(code) {
		return cyan
	}
	return orange
}

func replyLooksVersion(s string) bool {
	t := strings.TrimPrefix(s, "v")
	if t == s {
		t = strings.TrimPrefix(s, "V")
	}
	if len(t) < 3 {
		return false
	}
	dots, digits := 0, 0
	for _, r := range t {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '.' && digits > 0:
			dots++
		case r == '-' || r == '+':
			return digits > 0 && dots >= 1
		default:
			return false
		}
	}
	return digits > 0 && dots >= 1
}

func replyLooksHash(s string) bool {
	if len(s) < 7 || len(s) > 40 {
		return false
	}
	letters, digits := 0, 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F':
			letters++
		default:
			return false
		}
	}
	return digits > 0 && letters > 0
}

func replyLooksPath(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return false
	}
	if strings.Contains(s, "/") {
		return true
	}
	l := strings.ToLower(s)
	for _, ext := range []string{
		".go", ".md", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".txt", ".sh",
		".py", ".js", ".ts", ".tsx", ".jsx", ".css", ".html", ".rs", ".java",
		".swift", ".sql", ".png", ".jpg", ".jpeg", ".svg", ".pdf", ".lock", ".log",
		".mod", ".sum",
	} {
		if strings.HasSuffix(l, ext) {
			return true
		}
	}
	return false
}

func replyLooksCommand(s string) bool {
	for _, prefix := range replyCommandPrefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	for _, mod := range []string{"Ctrl+", "Cmd+", "Command+", "Alt+", "Option+", "Shift+", "Meta+", "⌘", "⌥", "⇧", "⌃"} {
		if strings.HasPrefix(s, mod) || strings.Contains(s, mod) {
			return true
		}
	}
	return false
}

// replyTable draws a GFM table as a static grid: equal columns, a tinted
// header, and hairlines between cells. It does not scroll on its own; the
// reader's column is the one scroll.
func replyTable(tk tokens, source []byte, n *gast.Table, base replyStyle) {
	cellSize := base.size
	if cellSize == 0 {
		cellSize = 13
	}
	cellSize--
	var rows [][]*gast.TableCell
	add := func(row ast.Node) {
		var cells []*gast.TableCell
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			if tc, ok := cell.(*gast.TableCell); ok {
				cells = append(cells, tc)
			}
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		switch child.(type) {
		case *gast.TableHeader, *gast.TableRow:
			add(child)
		}
	}
	if len(rows) == 0 {
		return
	}
	cols := 0
	for _, row := range rows {
		if len(row) > cols {
			cols = len(row)
		}
	}
	aligns := n.Alignments
	ui.Column().Style(s.Width(s.Fill), s.Radius(chromeRadius), s.BorderWidth(1), s.BorderColor(tk.Border), s.Overflow(s.Clip), s.Margin(6, 0, 8, 0)).Children(func() {
		for i, row := range rows {
			header := i == 0
			lineAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Stretch)}
			if header {
				lineAttrs = append(lineAttrs, s.Background(tk.Muted))
			}
			if i < len(rows)-1 {
				lineAttrs = append(lineAttrs, s.BorderWidth(0, 0, 1, 0), s.BorderColor(tk.Border))
			}
			line := ui.Row().Style(lineAttrs...)
			line.Children(func() {
				for j := 0; j < cols; j++ {
					cellAttrs := []s.Attr{s.Grow(1), s.Shrink(1), s.Padding(7, 10)}
					if j < cols-1 {
						cellAttrs = append(cellAttrs, s.BorderWidth(0, 1, 0, 0), s.BorderColor(tk.Border))
					}
					cell := ui.Column().Style(cellAttrs...)
					var tc *gast.TableCell
					if j < len(row) {
						tc = row[j]
					}
					cell.Children(func() {
						if tc == nil {
							return
						}
						size, weight := cellSize, 0
						if header {
							weight = 600
						}
						cellAttrs := []s.Attr{s.FontSize(size), s.LineHeight(1.45), s.TextColor(tk.Foreground)}
						if base.family != "" {
							cellAttrs = append(cellAttrs, s.Font(base.family))
						}
						if weight > 0 {
							cellAttrs = append(cellAttrs, s.FontWeight(weight))
						}
						switch {
						case tc.Alignment == gast.AlignCenter || (tc.Alignment == gast.AlignNone && j < len(aligns) && aligns[j] == gast.AlignCenter):
							cellAttrs = append(cellAttrs, s.TextAlign(s.Center))
						case tc.Alignment == gast.AlignRight || (tc.Alignment == gast.AlignNone && j < len(aligns) && aligns[j] == gast.AlignRight):
							cellAttrs = append(cellAttrs, s.TextAlign(s.End))
						}
						el := ui.RichText(func() {}).Style(cellAttrs...)
						el.Children(func() {
							replyInlineChildren(tk, source, tc, replyStyle{
								size: size, family: base.family, weight: weight,
								color: tk.Foreground, reading: base.reading,
							})
						})
					})
				}
			})
		}
	})
}

// replyRawHTML keeps raw markup visible as text. The reader has no HTML
// engine, and a line of markup is more honest than dropping it.
func replyRawHTML(tk tokens, source []byte, n *ast.HTMLBlock) {
	var b strings.Builder
	if lines := n.Lines(); lines != nil {
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			b.Write(seg.Value(source))
		}
	}
	value := strings.TrimSpace(b.String())
	if value == "" {
		return
	}
	ui.Text(value).Style(s.Font(replyMonoFont), s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.FixedLineHeight(17), s.Margin(2, 0, 4, 0))
}

// replyInlineChildren emits the inline content of a block into the RichText
// that is being built.
func replyInlineChildren(tk tokens, source []byte, n ast.Node, style replyStyle) {
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		replyInline(tk, source, child, style)
	}
}

func replyInline(tk tokens, source []byte, n ast.Node, style replyStyle) {
	switch n := n.(type) {
	case *ast.Text:
		value := string(n.Segment.Value(source))
		if n.SoftLineBreak() {
			value += " "
		}
		if n.HardLineBreak() {
			value += "\n"
		}
		replyInlineText(value, style)
	case *ast.String:
		replyInlineText(string(n.Value), style)
	case *ast.CodeSpan:
		code := style
		code.code = true
		code.size = style.size - 0.5
		code.color = tk.Foreground
		if style.syntax {
			code.color = replyInlineCodeColor(tk, string(n.Text(source)))
		}
		// TODO(mygo 1.0): replyInlineText reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
		replyInlineText(string(n.Text(source)), code)
	case *ast.Emphasis:
		next := style
		switch {
		case n.Level >= 2:
			next.weight = 600
		case replyItalic(source, n):
			next.italic = true
		default:
			// PingFang has no true italic: a shear through Chinese reads as
			// a mistake, so a run with Han in it is emphasized by weight.
			next.weight = 600
		}
		replyInlineChildren(tk, source, n, next)
	case *ast.Link:
		link := ui.Link("", string(n.Destination)).
			Tooltip(string(n.Destination))
		link.Children(func() {
			next := style
			next.underline = true
			next.color = s.Color{}
			replyInlineChildren(tk, source, n, next)
		})
	case *ast.AutoLink:
		url := string(n.URL(source))
		label := string(n.Label(source))
		if label == "" {
			label = url
		}
		link := ui.Link("", url).Tooltip(url)
		link.Children(func() {
			next := style
			next.underline = true
			next.color = s.Color{}
			replyInlineText(label, next)
		})
	case *ast.Image:
		// No image engine: keep the alt text and the URL, which is what the
		// text was carrying anyway.
		alt := style
		alt.italic = true
		replyInlineChildren(tk, source, n, alt)
		if dest := string(n.Destination); dest != "" {
			replyInlineText(" (", style)
			link := ui.Link("", dest).Tooltip(dest)
			link.Children(func() {
				next := style
				next.underline = true
				next.color = s.Color{}
				replyInlineText(dest, next)
			})
			replyInlineText(")", style)
		}
	case *gast.TaskCheckBox:
		// The list item's marker carries the box; drawing it again would
		// read as two checkboxes.
		return
	case *ast.RawHTML:
		for i := 0; i < n.Segments.Len(); i++ {
			seg := n.Segments.At(i)
			replyInlineText(string(seg.Value(source)), style)
		}
	default:
		if n.HasChildren() {
			replyInlineChildren(tk, source, n, style)
		}
	}
}

// replyItalic reports whether an emphasis run reads as italic: one that holds
// Han does not, because the interface font would only slant it.
func replyItalic(source []byte, n *ast.Emphasis) bool {
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		switch t := child.(type) {
		case *ast.Text:
			if hasHan(string(t.Segment.Value(source))) {
				return false
			}
		case *ast.String:
			if hasHan(string(t.Value)) {
				return false
			}
		}
	}
	return true
}

// hasHan reports whether text holds a Han character.
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// replyReadingSpacing is the extra advance a terminal CJK glyph takes to
// occupy its two cells in Sweet's TUI, measured for the font in force. Latin
// already has its natural single-cell advance, so it takes none.
func replyReadingSpacing(family string, size float32, weight int, italic bool) float32 {
	metrics := terminalGridFor(family, size, weight, italic)
	return max(metrics.room-metrics.han, 0)
}

func replyInlineText(value string, style replyStyle) {
	if value == "" {
		return
	}
	grid := style.code || style.family != ""
	if !grid || !hasUniformWide(value) {
		replyInlineTextRun(value, style, 0)
		return
	}
	family := style.family
	if style.code {
		family = replyMonoFont
	}
	size := style.size
	if size <= 0 {
		size = 13
	}
	metrics := terminalGridFor(family, size, style.weight, style.italic)
	spacing := metrics.room - metrics.han
	if spacing < 0 {
		spacing = 0
	}
	for _, chunk := range splitTerminalText(value) {
		if chunk.kind == terminalWideRun {
			// LetterSpacing adds after every character, so n full-width
			// characters take n * room: the same two cells each takes in
			// the terminal.
			replyInlineTextRun(chunk.text, style, spacing)
		} else {
			replyInlineTextRun(chunk.text, style, 0)
		}
	}
}

// replyInlineTextRun emits one inline text element. spacing is the terminal
// grid correction for a CJK run, zero when it needs none.
func replyInlineTextRun(value string, style replyStyle, spacing float32) {
	if value == "" {
		return
	}
	attrs := []s.Attr{}
	if style.size > 0 {
		attrs = append(attrs, s.FontSize(style.size))
	}
	family := style.family
	if style.weight >= 600 {
		family = replyEmphasisFont(family)
	}
	if family != "" {
		attrs = append(attrs, s.Font(family))
	}
	if style.weight > 0 {
		attrs = append(attrs, s.FontWeight(style.weight))
	}
	if style.italic {
		attrs = append(attrs, s.Italic(true))
	}
	if style.color.A > 0 {
		attrs = append(attrs, s.TextColor(style.color))
	}
	if style.underline {
		attrs = append(attrs, s.Underline(true))
	}
	if style.strike {
		attrs = append(attrs, s.Strikethrough(true))
	}
	if style.code {
		attrs = append(attrs, s.Font(replyMonoFont))
	}
	if style.code || style.family != "" {
		attrs = append(attrs, s.FontFeatures("kern=0"))
	}
	if spacing != 0 {
		attrs = append(attrs, s.LetterSpacing(spacing))
	}
	ui.Text(value).Style(attrs...)
}
