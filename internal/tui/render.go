package tui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// styles are the few the views use. Colors degrade with the terminal:
// with none, the markers and labels carry the meaning.
var (
	assistantStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
	dimStyle       = lipgloss.NewStyle().Faint(true)
	toolStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	warnStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	errStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	emphStyle      = lipgloss.NewStyle().Bold(true)
	addedStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	removedStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	statusStyle    = lipgloss.NewStyle().Reverse(true)
)

// cursor marks a row that is still streaming.
const cursor = "▍"

// outputLines is how much of a tool's output shows while it is collapsed.
const outputLines = 3

// argRunes is how many runes a collapsed row shows of one argument
// value.
const argRunes = 60

// partialLines is how much of a running call's progress shows by
// default: its last lines, the ones a live command is writing, while
// the call goes. A call that has ended shows none of them, only their
// count; Ctrl-O or a click on the row shows the whole window.
const partialLines = 5

// opts are the rendering switches the user toggles: for every row, or, as
// a row's flips, the switches that row has the other way round.
type opts struct {
	reasoning bool // reasoning rows expanded
	output    bool // tool arguments and output in full
	sent      bool // what the model was sent in place of a row's items
	// labels draws a message under a label line ("user", "agent"), where
	// the default is a colored dot inline with its first line
	// (WithRoleLabels). The host's, never flipped by a key.
	labels bool
}

// flipped is o with the switches set in f the other way round.
func (o opts) flipped(f opts) opts {
	return opts{reasoning: o.reasoning != f.reasoning, output: o.output != f.output, sent: o.sent != f.sent, labels: o.labels}
}

// rowSpan is where a selectable row's block sits in the rendered
// conversation: the lines start..start+height-1.
type rowSpan struct {
	entry         string
	start, height int
	// deco is how many columns at the start of each of the block's lines
	// are the client's decoration, not the row's text: a message's role
	// dot and the indent under it, with the cursor's gutter. A copy
	// leaves them out. A block with no entry has a span only for its
	// deco.
	deco int
	// role is the word a copy writes for the dot ("user", "agent"), as
	// "role: " before the block's first line, so a pasted conversation
	// says who spoke; "" for a block with no dot.
	role string
}

// hiddenOutputs are the rows whose call's row carries their output, by
// index.
func hiddenOutputs(m view.Model) map[int]bool {
	seen := map[string]bool{}
	hidden := map[int]bool{}
	for i, row := range m.Rows {
		if row.Call != nil && row.Call.CallID != "" {
			seen[row.Call.CallID] = true
		}
		// An output follows its call's row, which carries it. A late
		// output, the call's second, is drawn as a row of its own.
		if out, ok := row.Item.(*openresponses.FunctionCallOutput); ok && out.CallID != "" && seen[out.CallID] && row.Late == nil {
			hidden[i] = true
		}
	}
	return hidden
}

// gutter is the width of the cursor's column while a row is selected.
const gutter = 2

// inheritedLine is the line a child's view opens with when the child
// began from its parent's conversation (view.Origin.Inherited): where
// it was forked, and how much of its line is the parent's and left out.
func inheritedLine(o view.Origin) string {
	n := "entries"
	if o.Inherited == 1 {
		n = "entry"
	}
	return dimStyle.Render(fmt.Sprintf("── forked from session %s at entry %s: %d %s of its conversation inherited, shown there ──",
		shortID(o.ParentSession), shortID(o.Base), o.Inherited, n))
}

// renderRows renders the conversation, wrapped to width, each row with o
// flipped by its entry's flips, and each call by its tool's renderer in
// tools, if it has one. With a row selected (sel is its entry),
// every block gets a two-column gutter with a marker on the selected one.
// spin is the spinner's frame, drawn in the dot of the calls in
// motion. md renders the assistant's messages. The spans say where each committed row's block sits, so the
// viewport can scroll to the selected one and a click can find the row
// under it. rc keeps the blocks of settled rows between layouts (rowcache.go),
// nil for none.
func renderRows(m view.Model, o opts, flips map[string]opts, tools toolview.Renderers, width int, sel, spin string, md *markdown, ask asks, gp outlineState, rc *rowCache) (content string, spans []rowSpan) {
	if width < 10 {
		width = 10
	}
	w := width
	if sel != "" {
		w = max(width-gutter, 8)
	}
	var out strings.Builder
	at := 0
	// What was drawn last: nothing yet, a header, or a block, with its
	// height and whether it is a line of work (a call's row, a quiet
	// run's line or a reasoning row).
	var prev struct {
		any, header, work bool
		height            int
	}
	// place lays one block of h lines out, b being wrapped already: with
	// the gutter's marker when it is the selected one, and a span for
	// entry if it has one. A blank line goes between blocks, but none
	// between a header and what is under it, nor between two lines of work
	// that are one line each, collapsed: a list of calls and thoughts that
	// only say what ran reads as a list, while a message, a call that draws
	// a body (a diff, an excerpt) and reasoning shown stand apart. The
	// gutter adds no line, so h is the height before it.
	place := func(b string, h int, entry string, it item, deco int, role string) {
		header := it.kind == itemTurn
		work := it.kind == itemQuiet || (it.kind == itemRow && workRow(m.Rows[it.row]))
		if sel != "" {
			mark := "  "
			if entry != "" && entry == sel {
				mark = warnStyle.Render("▶") + " "
			}
			ls := strings.Split(b, "\n")
			for j := range ls {
				if j == 0 {
					ls[j] = mark + ls[j]
				} else {
					ls[j] = "  " + ls[j]
				}
			}
			b = strings.Join(ls, "\n")
		}
		gap := "\n\n"
		switch {
		case !prev.any:
			gap = ""
		case prev.header && !header:
			gap = "\n"
		case work && prev.work && h == 1 && prev.height == 1:
			gap = "\n"
		}
		if gap == "\n\n" {
			at++
		}
		if deco > 0 && sel != "" {
			deco += gutter
		}
		if entry != "" || deco > 0 {
			spans = append(spans, rowSpan{entry: entry, start: at, height: h, deco: deco, role: role})
		}
		out.WriteString(gap)
		out.WriteString(b)
		at += h
		prev.any, prev.header, prev.work, prev.height = true, header, work, h
	}
	// add lays out a block wrapped to w, see place.
	add := func(b, entry string, it item, deco int, role string) {
		b, h := rc.wrapped(b, w)
		place(b, h, entry, it, deco, role)
	}
	if o := m.Origin; o.Inherited > 0 {
		// A child that began from its parent's conversation: one line
		// stands for what it inherited, which the parent shows. It is no
		// row, so the cursor passes it.
		b := wrap(inheritedLine(o), w)
		if sel != "" {
			b = "  " + strings.ReplaceAll(b, "\n", "\n  ")
		}
		out.WriteString(b)
		prev.any, prev.height = true, lipgloss.Height(b)
		at += prev.height
	}
	// The conversation's text is the size of the last layout's, near
	// enough: one allocation for it, not a regrow per block.
	rc.growTo(&out)
	items := layout(m, gp)
	sentAt := lastSentRows(m, items)
	for _, it := range items {
		switch it.kind {
		case itemTurn:
			add(turnLine(it.turn, it.last, it.ti, w), it.stop, it, 0, "")
		case itemQuiet:
			add(quietLine(m, it.quiet, it.open, gp.sums, ask, w), it.stop, it, 0, "")
		default:
			r := m.Rows[it.row]
			if r.Sent != nil && len(r.Sent.Of) > 0 {
				// What was sent is drawn once, under the last of the entries
				// it names that is drawn: the view's Last may be a row that
				// is not (an output its call's row carries).
				s := *r.Sent
				s.Last = sentAt[s.Of[0]] == r.EntryID
				r.Sent = &s
			}
			if r.Prompt != nil {
				// Only the row's own flip shows it: the whole prompt is
				// too long to come with every row's output.
				add(promptRow(r.Prompt, flips[r.EntryID].output), it.stop, it, 0, "")
				continue
			}
			ro := o.flipped(flips[r.EntryID])
			if isInstructions(r) {
				// As the system prompt's: only the row's own flip shows the
				// files, which can be kilobytes.
				ro.output = flips[r.EntryID].output
			}
			// A settled row's block is kept from the layout before (rowcache.go).
			linked, hasLinked, settled := settledRow(r, ask)
			var blk rowBlock
			hit := false
			if settled {
				k := rowKey{entry: r.EntryID, o: ro, w: w, pal: ask.pal, mdGen: md.gen, resultBack: r.Call != nil && ask.results[r.Call.CallID]}
				blk, hit = rc.get(k, r, linked, hasLinked)
				if !hit {
					blk = rowBlock{row: r, linked: linked, hasLinked: hasLinked, b: renderRow(r, ro, tools, spin, w, md, ask)}
					if blk.b != "" {
						blk.b = wrap(blk.b, w)
						blk.h = lipgloss.Height(blk.b)
					}
					rc.put(k, blk)
				}
			} else {
				blk.b = renderRow(r, ro, tools, spin, w, md, ask)
				if blk.b != "" {
					blk.b = wrap(blk.b, w)
					blk.h = lipgloss.Height(blk.b)
				}
			}
			if blk.b != "" {
				deco, role := 0, roleWord(r, ro)
				if role != "" {
					deco = 2 // dotted's dot and space, or its indent
				}
				place(blk.b, blk.h, it.stop, it, deco, role)
			}
		}
	}
	if note := runEndNote(m); note != "" {
		b := wrap(note, w)
		if sel != "" {
			b = "  " + strings.ReplaceAll(b, "\n", "\n  ")
		}
		if prev.any {
			out.WriteString("\n\n")
		}
		out.WriteString(b)
	}
	md.sweep()
	rc.sweep()
	rc.noteSize(out.Len())
	return out.String(), spans
}

// workRow reports whether a row is work, a call's or reasoning's, and
// not a message: drawn as one line, it is a line of a list. The system
// prompt's row and the project's instructions count as work, drawn
// condensed as they are.
func workRow(r view.Row) bool {
	if r.Call != nil || r.Prompt != nil || isInstructions(r) {
		return true
	}
	_, ok := r.Item.(*openresponses.ReasoningItem)
	return ok
}

// outlineState is how the conversation draws the outline: which of its
// lines the person expanded or folded.
type outlineState struct {
	// quiet holds the quiet runs the person expanded, by their first
	// call's entry.
	quiet map[string]bool
	// folded are the responses whose turns the person folded, by ID: a
	// run of turns by its first turn's.
	folded map[string]bool
	// loud reports the calls that are never in a quiet run: those of the
	// renderers that are [toolview.Loud].
	loud func(view.Call) bool
	// all expands every line and folds none, for asking which entries
	// are in the line.
	all bool
	// sums are the embedder's summarizers, by tool name.
	sums toolview.Summarizers
	// noPrompt leaves the system prompt's rows out (WithoutSystemPrompt).
	noPrompt bool
}

// quietLine is a quiet run's line: the dot, what ran, and the key that
// opens it, or closes it when it is open.
func quietLine(m view.Model, q *view.QuietRun, open bool, sums toolview.Summarizers, a asks, width int) string {
	// The mark is the origin's color of the run's tool; a run of several
	// tools has none, and takes the unclassified color.
	style := a.pal.toolStyle(toolview.Unknown)
	if len(q.Tools) == 1 {
		style = a.toolStyle(q.Tools[0].Name)
	}
	return foldLine(summaryOf(m, q.Calls, q.Tools, sums), open, style, width)
}

// loudOf reports the calls whose tool's renderer is [toolview.Loud], or
// nil when no renderer is.
func loudOf(tools toolview.Renderers) func(view.Call) bool {
	names := map[string]bool{}
	for name, r := range tools {
		if isLoud(r) {
			names[name] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	return func(c view.Call) bool { return names[c.Name] }
}

// isLoud reports whether r keeps its tool's calls out of quiet runs. A
// renderer whose Loud panics does not.
func isLoud(r toolview.Renderer) (loud bool) {
	l, ok := r.(toolview.Loud)
	if !ok {
		return false
	}
	defer func() {
		if recover() != nil {
			loud = false
		}
	}()
	return l.Loud()
}

// foldLine is a quiet run's line: one line, cut to width, so a long
// summary never wraps.
func foldLine(text string, open bool, style lipgloss.Style, width int) string {
	text = strings.ReplaceAll(text, "\n", " ")
	hint, mark := " (ctrl+o to expand)", style.Render("○ ")
	if open {
		hint, mark = " (ctrl+o to collapse)", dimStyle.Render("▾ ")
	}
	// The text gives way, not the hint; a screen too narrow for the hint
	// cuts the whole line.
	text = ansi.Truncate(text, max(width-2-lipgloss.Width(hint), 8), "…")
	return ansi.Truncate(mark+text+dimStyle.Render(hint), width, "")
}

// summaryOf is what calls ran: their tool's summarizer's line when every
// call is of one tool that has one and gives a line, otherwise the
// counts by tool name in first-use order.
func summaryOf(m view.Model, calls []int, tools []view.ToolCount, sums toolview.Summarizers) string {
	if len(tools) == 1 {
		cs := make([]view.Call, len(calls))
		for k, i := range calls {
			cs[k] = *m.Rows[i].Call
		}
		if l, ok := summarize(sums[tools[0].Name], cs); ok {
			return drawLine(l)
		}
	}
	parts := make([]string, len(tools))
	for k, t := range tools {
		parts[k] = fmt.Sprintf("%d %s", t.N, view.CleanLine(t.Name))
	}
	line := "ran " + strings.Join(parts, ", ")
	// What was folded away: the short outputs the person has not looked at.
	n := 0
	for _, i := range calls {
		if out := strings.TrimSpace(m.Rows[i].Call.Output); out != "" {
			n += strings.Count(out, "\n") + 1
		}
	}
	if n > 0 {
		line += " · " + plural(n, "line") + " out"
	}
	return line
}

// summarize is s's line for calls, and whether it gave one. It gave none
// when s is nil, declined, returned an empty line or panicked.
func summarize(s toolview.Summarizer, calls []view.Call) (l toolview.Line, ok bool) {
	if s == nil {
		return nil, false
	}
	defer func() {
		if recover() != nil {
			l, ok = nil, false
		}
	}()
	l, ok = s.Summarize(calls)
	return l, ok && len(l) > 0
}

func wrap(s string, width int) string {
	return lipgloss.NewStyle().Width(width).Render(s)
}

// asks are what the panels ask about calls, by the call's ID: the
// permission a call waits on, and the questions a running call asked.
// A panel cuts each field to a few rows and says ctrl+o shows the whole;
// the call's expanded row is where it does.
type asks struct {
	perms     map[string]view.Permission
	questions map[string][]agentturn.Question
	// rules are the grants the host offers, by call (WithGrantOffer), and
	// questionRules those it offers for a question, by the question's key
	// (WithQuestionOffer).
	rules         map[string]client.GrantOffer
	questionRules map[string]client.GrantOffer
	// now is the time a running call's elapsed is drawn against, zero
	// to draw none; timeout is the host's limit on a call
	// (WithCallTimeout), nil for none. They ride here because they reach
	// every call row the way the asks do.
	now     time.Time
	timeout func(view.Call) time.Duration
	// pal is the palette the rows are drawn in, and origin classifies a
	// call's tool by name (WithToolOrigin); both ride here as the rest do.
	pal    Palette
	origin func(name string) toolview.Origin
	// calls are the calls on the drawn rows by call ID, and results the
	// call IDs a delivered result on the drawn rows answers: a result's
	// row names its call, and the call's row says its result came back.
	calls   map[string]view.Call
	results map[string]bool
}

// asksOf is what m's panels ask, with the host's rules offered so far.
func asksOf(m view.Model, offers map[string]client.GrantOffer) asks {
	a := asks{perms: map[string]view.Permission{}, questions: map[string][]agentturn.Question{}, rules: map[string]client.GrantOffer{}, questionRules: map[string]client.GrantOffer{}}
	for _, p := range m.Permissions {
		a.perms[p.CallID] = p
		if o, ok := offers[permissionKeyOf(p)]; ok {
			a.rules[p.CallID] = o
		}
	}
	for _, q := range m.Questions {
		a.questions[q.CallID] = append(a.questions[q.CallID], q)
		if o, ok := offers[questionKeyOf(q)]; ok {
			a.questionRules[questionKeyOf(q)] = o
		}
	}
	a.calls, a.results = map[string]view.Call{}, map[string]bool{}
	for _, row := range m.Rows {
		if row.Call != nil && row.Call.CallID != "" {
			a.calls[row.Call.CallID] = *row.Call
		}
		if answers(row) {
			a.results[row.ResultOf] = true
		}
	}
	return a
}

// asked is what the panels ask about c, whole, for its expanded row:
// the permission's question when the row does not say it already and
// its subject, and each question the call asked, with the call it asks
// about, that call's subject, and its address.
func (a asks) asked(c view.Call) []string {
	var ls []string
	if p, ok := a.perms[c.CallID]; ok {
		if q := view.CleanLine(p.Question); q != "" && q != c.Reason {
			ls = append(ls, "question: "+q)
		}
		if s := view.CleanLine(p.Subject); s != "" {
			ls = append(ls, "about: "+s)
		}
		ls = appendOffer(ls, a.rules[c.CallID])
	}
	for _, q := range a.questions[c.CallID] {
		if ac := q.Call; ac != nil {
			ls = append(ls, "asks about: "+view.CleanLine(ac.Name+" "+string(ac.Args)))
		}
		if s := view.CleanLine(q.Elicitation.Message); s != "" {
			ls = append(ls, "question: "+s)
		}
		if ac := q.Call; ac != nil && ac.Decision != nil {
			if s := view.CleanLine(ac.Decision.Subject); s != "" {
				ls = append(ls, "about: "+s)
			}
		}
		if s := view.CleanLine(q.Elicitation.URL); s != "" {
			ls = append(ls, "address: "+s)
		}
		ls = appendOffer(ls, a.questionRules[questionKeyOf(q)])
	}
	return ls
}

// appendOffer adds the line of the grant o offers, if it offers one: what the
// panel shows, whole, and beside a label the rule that would be granted.
func appendOffer(ls []string, o client.GrantOffer) []string {
	if offerText(o) == "" {
		return ls
	}
	s := view.CleanLine(o.Rule)
	if o.Label != "" {
		s = view.CleanLine(o.Label) + " (rule: " + s + ")"
	}
	return append(ls, "rule offered: "+s)
}

func renderRow(row view.Row, o opts, tools toolview.Renderers, spin string, width int, md *markdown, ask asks) string {
	s := renderBody(row, o, tools, spin, width, md, ask)
	if sent := sentLine(row, o); sent != "" && s != "" {
		s += "\n" + sent
	}
	if personal(row) {
		return bandLines(s, width, ask.pal.or().UserBackground)
	}
	return s
}

// personal is whether row is the person's own message: a user message
// whose record says its words are the person's. A message the host or a
// program composed (a delivered background result, a reminder) is not,
// and gets no band, nor do the agent's messages and the calls.
func personal(row view.Row) bool {
	it, ok := row.Item.(*openresponses.Message)
	return ok && row.Prompt == nil && it.Role == openresponses.RoleUser && row.Words == agentsession.WordsPerson
}

// renderBody is the row as drawn, before the band of the person's own
// messages (renderRow).
func renderBody(row view.Row, o opts, tools toolview.Renderers, spin string, width int, md *markdown, ask asks) string {
	if row.Prompt != nil {
		return promptRow(row.Prompt, false)
	}
	if f := row.Fold; f != nil {
		s := fmt.Sprintf("[compaction] context from %s on, summary %d chars", shortID(f.FirstKept), f.SummaryLen)
		if f.Pinned > 0 {
			s += fmt.Sprintf(", %d pinned", f.Pinned)
		}
		return dimStyle.Render(s)
	}
	tag := ""
	switch {
	case row.KeptFromModel:
		tag = dimStyle.Render(" (kept from the model: not sent)")
	case row.CopiedFrom != "":
		tag = dimStyle.Render(" (context copied from " + shortID(row.CopiedFrom) + ", not this session's)")
	case row.LeftOut == view.LeftOutQuarantined:
		tag = warnStyle.Render(" (quarantined: the model is sent a placeholder)")
	case row.LeftOut == view.LeftOutOmitted:
		tag = dimStyle.Render(" (left out of the model's context)")
	case row.LeftOut == view.LeftOutPlaceholder:
		tag = dimStyle.Render(" (the model is sent a placeholder)")
	case row.Live && row.Open:
		tag = dimStyle.Render(" (streaming)")
	case row.Live:
		tag = dimStyle.Render(" (not committed yet)")
	}
	if row.Hidden {
		// Beside the other tag, not in its place: a hidden row that is
		// also quarantined keeps its warning.
		tag = dimStyle.Render(" (hidden)") + tag
	}
	tail := ""
	if row.Live && row.Open {
		tail = cursor
	}
	if isInstructions(row) {
		// The project's instructions, condensed as the prompt's row is.
		return instructionsRow(row, o.output, tag, width, md)
	}
	switch {
	case row.Late != nil:
		return renderLate(row, o, tools, tag, width, md, ask)
	case row.Event != nil:
		return renderEvent(row, o, tag, ask)
	case row.Gap != nil:
		return renderGap(row, tag)
	}
	if row.Delivery != nil {
		// A background result is the call's row, not a message (delivery.go).
		return renderDelivery(row, o, tag, width, md, ask)
	}
	switch it := row.Item.(type) {
	case *openresponses.Message:
		// The agent writes markdown, and is shown it rendered; what the
		// user typed is shown as typed.
		var label string
		body := view.Clean(it.Text())
		dot := roleDot(row, o, ask.pal)
		if dot != "" && it.Role == openresponses.RoleUser {
			tag = trustTag(row.Provenance) + tag
		}
		if dot != "" {
			if it.Role == openresponses.RoleAssistant {
				body = md.render(body, max(width-2, 1))
			} else {
				body = ansi.Wrap(body, max(width-2, 1), "")
			}
			body = withAttachments(body, it.Content, width-2)
			if r := view.Clean(refusals(it)); r != "" {
				if body != "" {
					body += "\n"
				}
				body += warnStyle.Render("refusal:") + " " + r
			}
			return dotted(dot, body+tail, tag)
		}
		switch {
		case it.Role == openresponses.RoleUser:
			label = wordsLabel(row.Words, row.Provenance, ask.pal)
		case row.Provenance != nil:
			label = dimStyle.Render(provenanceText(row.Provenance))
		case it.Role == openresponses.RoleAssistant:
			label = ask.pal.agent().Bold(true).Render("agent")
			body = md.render(body, width)
		default:
			// A role this client does not know is the record's string.
			label = dimStyle.Render(view.CleanLine(string(it.Role)))
		}
		body = withAttachments(body, it.Content, width)
		if r := view.Clean(refusals(it)); r != "" {
			if body != "" {
				body += "\n"
			}
			body += warnStyle.Render("refusal:") + " " + r
		}
		return label + tag + "\n" + body + tail
	case *openresponses.ReasoningItem:
		text := it.Summary.Text()
		if text == "" {
			text = it.Content.Text()
		}
		text = view.Clean(text)
		if !o.reasoning {
			n := len([]rune(text))
			if row.Live && row.Open {
				return dimStyle.Render(fmt.Sprintf("▸ thinking%s (%d chars, ctrl+r to show)", cursor, n))
			}
			return dimStyle.Render(fmt.Sprintf("▸ reasoning (%d chars, ctrl+r to show)", n)) + tag
		}
		return dimStyle.Render("▾ reasoning"+tail) + tag + "\n" + dimStyle.Render(text)
	case *openresponses.FunctionCall:
		if row.Call != nil {
			if ask.results[row.Call.CallID] {
				tag += dimStyle.Render(resultBelowMark)
			}
			return renderCall(*row.Call, o, tools, tag, 0, spin, ask, width, md)
		}
		return ask.toolStyle(it.Name).Render("○ "+view.CleanLine(it.Name)) + tag + " " + view.Clean(it.Arguments)
	case *openresponses.FunctionCallOutput:
		// A result whose call is not on the record has no tool to name.
		return ask.pal.toolStyle(toolview.Unknown).Render("↳ result "+view.CleanLine(it.CallID)) + tag + "\n" + clip(view.Clean(it.Output.String()), o.output)
	case *openresponses.Compaction:
		return dimStyle.Render("[compaction]") + tag
	}
	if row.Item == nil {
		// A row with neither an item nor a prompt, fold or call says
		// nothing of its own; the type switch above is safe on nil, the
		// ItemType call below is not.
		return dimStyle.Render("[empty row]") + tag
	}
	return dimStyle.Render("["+view.CleanLine(row.Item.ItemType())+"]") + tag
}

// roleDot is the dot a message's row is drawn with, "" for a row that is
// no message or keeps its label line. The person's words and the agent's
// answer are marked by a dot inline; any other message keeps its label
// line, which says where it came from.
func roleDot(row view.Row, o opts, p Palette) string {
	switch roleWord(row, o) {
	case "user":
		return p.user().Render("●")
	case "agent":
		return p.agent().Render("●")
	}
	return ""
}

// roleWord is the word for the role a message's row is dotted with,
// "user" or "agent", which a copy writes in the dot's place; "" for a
// row roleDot draws no dot on.
func roleWord(row view.Row, o opts) string {
	it, ok := row.Item.(*openresponses.Message)
	switch {
	case !ok || o.labels:
		return ""
	case it.Role == openresponses.RoleUser && row.Words == agentsession.WordsPerson:
		return "user"
	case it.Role == openresponses.RoleAssistant && row.Provenance == nil:
		return "agent"
	}
	return ""
}

// WithRoleLabels draws each message under a label line, "user" or
// "agent", as before the dots: for a host whose people read the words
// better than the colors, or copy a message with its label.
func WithRoleLabels() Option { return func(m *Model) { m.o.labels = true } }

// WithCallTimeout gives the time a call may run, which a running call
// shows after its elapsed time; 0 for a call whose limit is not known.
func WithCallTimeout(f func(view.Call) time.Duration) Option {
	return func(m *Model) { m.callTimeout = f }
}

// dotted is a message's body with its role's dot inline: the dot and a
// space before the first line and two spaces before each line after it,
// so the body keeps its own wrapping and indent at two columns less,
// and the row's tags at the end of the first line.
func dotted(dot, body, tag string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		if i == 0 {
			lines[i] = dot + " " + trimPadding(l) + tag
			continue
		}
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}

// refusals is the text of a message's refusal parts, joined by
// newlines, which its Text leaves out.
func refusals(m *openresponses.Message) string {
	var parts []string
	for _, c := range m.Content {
		if r, ok := c.(*openresponses.Refusal); ok && r.Refusal != "" {
			parts = append(parts, r.Refusal)
		}
	}
	return strings.Join(parts, "\n")
}

// runEndNote says how the last run on the line ended when the provider
// ended its last response incomplete: refused by its content filter, or
// its answer cut at the output limit, whatever stop came after the cut,
// each with the members the provider added to the details (such as
// anthropic.refusal_category). It reads the run's end ([lastEnd]), and
// is "" for any other end and while a run goes.
func runEndNote(m view.Model) string {
	cause, d, ok := lastEnd(m)
	if !ok {
		return ""
	}
	var s string
	switch {
	case cause == agentturn.StopContentFilter:
		s = "⊘ the provider refused: content filter"
	case cause == agentturn.StopMaxOutputTokens, d != nil:
		s = "✂ the answer was cut at the model's output limit"
	default:
		return ""
	}
	if d != nil && len(d.Extra) > 0 {
		keys := make([]string, 0, len(d.Extra))
		for k := range d.Extra {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			keys[i] = fmt.Sprintf("%s: %v", k, d.Extra[k])
		}
		s += " (" + strings.Join(keys, ", ") + ")"
	}
	return warnStyle.Render(view.CleanLine(s))
}

// lastEnd is how the last run on the viewed line ended, while nothing
// goes: the record's end once its end entry is on the line, else the
// live end when it is that run's, and false when neither has it or a
// run goes (the next run's start entry may not have landed yet, so the
// record's last run is still the one before it).
func lastEnd(m view.Model) (agentturn.StopCause, *openresponses.IncompleteDetails, bool) {
	switch r, t := m.Run, m.Turn; {
	case r.ID == "", t.State != view.Idle:
		return "", nil, false
	case !r.Ended.IsZero():
		return r.Cause, r.Incomplete, true
	case t.RunID == r.ID:
		return t.Cause, t.Incomplete, true
	}
	return "", nil, false
}

// moving is whether a call is in motion: its arguments still streaming,
// or the tool running.
func moving(c view.Call) bool { return c.State == view.CallOpen || c.State == view.CallRunning }

// inBackground is whether the work a call started goes on after the call
// returned: the record holds its started record and no end. The call is
// drawn in motion, but it is not the run's: nothing goes because of it.
func inBackground(c view.Call) bool { return c.Background != nil && !c.Background.Ended }

// anyMoving is whether a call of the rows, or one under it, is in motion,
// its work in the background included.
func anyMoving(m view.Model) bool {
	return anyCall(m, func(c view.Call) bool { return moving(c) || inBackground(c) })
}

// anyBackground is whether a call of the rows has work in the background.
func anyBackground(m view.Model) bool { return anyCall(m, inBackground) }

// anyCall is whether a call of the rows, or one under it, is one pred
// holds for.
func anyCall(m view.Model, pred func(view.Call) bool) bool {
	var in func(c view.Call) bool
	in = func(c view.Call) bool {
		if pred(c) {
			return true
		}
		for _, ch := range c.Children {
			if in(ch) {
				return true
			}
		}
		return false
	}
	for _, row := range m.Rows {
		if row.Call != nil && in(*row.Call) {
			return true
		}
	}
	return false
}

// minHead is the least width of a clipped head: a head is not cut to
// less, and a line too narrow for it wraps as it did.
const minHead = 8

// fitHead is a drawn head cut to room cells, with an ellipsis, so the
// notes and tags that follow it stay on its line. A head that fits, or a
// room under minHead, leaves it whole.
func fitHead(head string, room int) string {
	if room < minHead || lipgloss.Width(head) <= room {
		return head
	}
	return ansi.Truncate(head, room, "…")
}

// renderCall renders a call and the calls under it.
// Its dot reads as the run line's does: the spinner (spin) in motion, ◆
// waiting on a permission, ○ at rest, so a call's name starts in the
// column the run's state does. A call in motion is drawn in the run
// line's color. A call whose tool
// has a renderer in tools shows the renderer's head after its name and
// its body under the line, each where the renderer gives one; the dot,
// the name, the state and the client's notes are the client's always.
//
// A call whose renderer is a toolview.Answerer (a sub-agent's) is laid
// out apart: ended, its answer in a block of its own, rendered as
// markdown, and the calls it made hidden behind their count while
// collapsed; running, those calls one line each, the newest few.
func renderCall(c view.Call, o opts, tools toolview.Renderers, tag string, depth int, spin string, ask asks, width int, md *markdown) string {
	pad := strings.Repeat("  ", depth)
	tn := md.tone()
	// The renderer reads the call as recorded; what the client draws of
	// it is cleaned (view.Clean), and the renderer's spans in drawLine.
	// The arguments, output and progress are cleaned where they are
	// drawn, and only as much of them as is: the conversation is laid
	// out on every spinner frame, and a collapsed row draws none of its
	// output and a running one its last lines.
	raw := c
	c.Name = view.CleanLine(c.Name)
	c.Reason, c.Withdrawn, c.Verdict = view.CleanLine(c.Reason), view.CleanLine(c.Withdrawn), view.CleanLine(c.Verdict)
	// The dot, the state and the name are the call's origin's color in
	// every state, in motion too: the spinner says it moves, the color
	// says whose tool it is.
	dotCh, style, state := "○", ask.toolStyle(raw.Name), " ["+c.State.String()+"]"
	// A call whose work goes on in the background is drawn in motion,
	// with the work's clock, though the call itself has ended; once the
	// work ends it is a done call that says how the work ended.
	bg, bgNote := inBackground(c), backgroundNote(c)
	switch {
	case moving(c):
		dotCh, state = dot(spin), style.Render(state)
	case bg:
		dotCh, state = dot(spin), style.Render(" [background]")+backgroundClock(raw, ask)
	case c.State == view.CallDeferred && !c.HeldBeside:
		dotCh = "◆"
	}
	name := style.Render(dotCh + " " + c.Name)
	r := tools[raw.Name]
	rhead, custom := toolHead(r, raw)
	// A bare renderer's head stands in for the name, collapsed only: the
	// expanded line is where the person reads which tool it is.
	if custom && !o.output && isBare(r) {
		name = style.Render(dotCh)
	}
	// A sub-agent's call: its answer once it ended, and, while it runs
	// collapsed, its calls one line each.
	answer, answered, body, hasBody := toolResult(r, raw, o.output)
	brief := !answered && !o.output && moving(c) && len(c.Children) > 0 && isAnswerer(r)
	// Collapsed, what an ended call says in one dim line (a count, a
	// note) goes on the call's own line, so a call that only reports how
	// much it produced is one line. A line it would push past the width
	// keeps it under the call, whole, so a long command does not wrap
	// through its count.
	trail := ""
	if answered || brief {
		trail = callCount(len(c.Children))
	} else if !o.output && c.State == view.CallEnded {
		switch {
		case hasBody && len(body) == 1 && allDim(body[0]):
			trail, body = drawLineIn(body[0], tn), nil
		case !hasBody && c.Output != "":
			n := len(strings.Split(strings.TrimRight(c.Output, "\n"), "\n"))
			trail = dimStyle.Render(countHint(n))
		}
	}
	var b strings.Builder
	if o.output {
		// Expanded: the raw arguments on their own line, and the whole
		// output, the way the model saw them. A renderer's head and body
		// are shown with them, never instead of the arguments: what the
		// call does is read from what it was given.
		after := state + clockOf(raw, ask) + bgNote + tag
		if (hasBody || answered) && c.State == view.CallEnded && !c.Committed {
			after += dimStyle.Render(" (live)")
		}
		line := name
		if custom {
			line += " " + fitHead(drawLine(rhead), width-lipgloss.Width(pad+name)-1-lipgloss.Width(after))
		}
		line += after
		if trail != "" {
			line += "  " + trail
		}
		b.WriteString(pad + line)
		// A sub-agent's raw arguments come last, after its answer and its
		// calls: what it was asked is read after what it found.
		if c.Args != "" && !answered {
			b.WriteString("\n" + pad + "  args: " + view.Clean(c.Args))
		}
	} else {
		// Collapsed: one line, the name and the arguments compact, the
		// state only while the call has not ended. What the call
		// produced is behind ctrl+o or a second click; the hint says
		// how much of it there is, so a row stays one line however
		// much output it carries.
		after := ""
		if c.State != view.CallEnded || bg {
			after += state + clockOf(raw, ask)
		}
		after += bgNote
		if c.State == view.CallEnded && !c.Committed {
			after += dimStyle.Render(" (live)")
		}
		after += tag
		line := name
		switch {
		case custom:
			line += " " + fitHead(drawLine(rhead), width-lipgloss.Width(pad+name)-1-lipgloss.Width(after))
		case c.Args != "":
			line += " " + compactArgs(c.Args)
		}
		line = pad + line + after
		switch {
		case trail == "":
		case lipgloss.Width(line)+2+lipgloss.Width(trail) <= width:
			line += "  " + trail
		default:
			line += "\n" + pad + "  " + trail
		}
		b.WriteString(line)
	}
	b.WriteString(drawBody(body, pad, width, tn))
	if answered {
		b.WriteString("\n\n" + answerBlock(answer, pad+"  ", width, o.output, md))
	}
	switch c.State {
	case view.CallDeferred:
		if c.HeldBeside {
			b.WriteString("\n" + pad + "  " + dimStyle.Render("waits on its batch's question: the answers decide it"))
			break
		}
		q := c.Reason
		if q == "" {
			q = "waiting for permission"
		}
		b.WriteString("\n" + pad + "  " + warnStyle.Render("? "+q))
	case view.CallRunning:
		if !hasBody && c.Partial != "" {
			// What a running call shows of its progress is its end:
			// the lines it is writing now, not the ones it wrote at
			// the start. Expanded, the whole window the tool last
			// reported.
			n := partialLines
			if o.output {
				n = 0
			}
			b.WriteString("\n" + pad + "  " + dimStyle.Render("..."))
			for _, l := range lastLines(c.Partial, n) {
				l = clipOne(view.Clean(l), o.output)
				b.WriteString("\n" + pad + "    " + dimStyle.Render(l))
			}
		}
	case view.CallBlocked:
		b.WriteString("\n" + pad + "  " + errStyle.Render("blocked: ") + clip(view.Clean(c.Output), o.output))
	case view.CallCutOff:
		b.WriteString("\n" + pad + "  " + warnStyle.Render("cut off before it was answered"))
	case view.CallReturned:
		b.WriteString("\n" + pad + "  " + dimStyle.Render("ran; its result is recorded and is given to the model when the conversation goes on"))
		if o.output && c.Output != "" {
			b.WriteString("\n" + pad + "  ↳ " + indent(clip(view.Clean(c.Output), o.output), pad+"    "))
		}
	case view.CallEnded:
		switch {
		case hasBody, answered:
			// The renderer's body or answer stands for the output.
		case ask.results[c.CallID]:
			// The late result is its own row below: the interim receipt
			// is not drawn again under the call's head.
		case o.output:
			out := view.Clean(c.Output)
			if !c.Committed {
				out += dimStyle.Render(" (live)")
			}
			b.WriteString("\n" + pad + "  ↳ " + indent(clip(out, o.output), pad+"    "))
		}
	}
	if o.output {
		// Expanded, the whole of what a panel asks about the call: the
		// panel cuts it, and its "… (ctrl+o)" sends the person here.
		for _, l := range ask.asked(c) {
			b.WriteString("\n" + pad + "  " + warnStyle.Render(l))
		}
	}
	if c.Failed && c.State == view.CallEnded {
		b.WriteString("\n" + pad + "  " + errStyle.Render("failed: the output reports the failure"))
	}
	if c.Withdrawn != "" && c.State != view.CallRunning {
		b.WriteString("\n" + pad + "  " + dimStyle.Render("never started: its hand-off was withdrawn ("+c.Withdrawn+")"))
	}
	if c.Verdict != "" && c.Verdict != "proceed" {
		b.WriteString("\n" + pad + "  " + dimStyle.Render("policy: "+c.Verdict))
	}
	switch {
	case answered && !o.output:
		// The calls are behind the count on the call's line.
	case brief:
		// While a sub-agent runs, what it is doing: its newest calls, one
		// line each.
		kids := c.Children
		if n := len(kids) - agentCalls; n > 0 {
			b.WriteString("\n" + pad + "  " + dimStyle.Render("… "+plural(n, "earlier call")))
			kids = kids[n:]
		}
		for _, ch := range kids {
			first, _, _ := strings.Cut(renderCall(ch, o, tools, "", depth+1, spin, ask, width, md), "\n")
			b.WriteString("\n" + first)
		}
	default:
		if answered && len(c.Children) > 0 {
			b.WriteString("\n")
		}
		for _, ch := range c.Children {
			b.WriteString("\n" + renderCall(ch, o, tools, "", depth+1, spin, ask, width, md))
		}
	}
	if answered && o.output && c.Args != "" {
		b.WriteString("\n" + pad + "  args: " + view.Clean(c.Args))
	}
	return b.String()
}

// toolResult is what r draws of the ended call c: its answer, and, when it
// gave none, its body. A call that has not ended has no answer.
func toolResult(r toolview.Renderer, c view.Call, expanded bool) (answer string, answered bool, body []toolview.Line, hasBody bool) {
	if c.State == view.CallEnded {
		answer, answered = toolAnswer(r, c)
	}
	if !answered {
		body, hasBody = toolBody(r, c, expanded)
	}
	return answer, answered, body, hasBody
}

// drawBody draws a renderer's body lines under a line, each on its own
// line after a newline, indented under pad.
func drawBody(body []toolview.Line, pad string, width int, tn tone) string {
	var b strings.Builder
	for _, l := range body {
		if band, ok := bandLine(l, width-lipgloss.Width(pad)-2, tn); ok {
			b.WriteString("\n" + pad + "  " + indent(band, pad+"  "))
			continue
		}
		b.WriteString("\n" + pad + "  " + drawLineIn(l, tn))
	}
	return b.String()
}

// agentCalls is how many of a running sub-agent's calls show under it:
// the newest, one line each.
const agentCalls = 4

// answerLines is how many rendered lines of a sub-agent's answer show
// while its call is collapsed.
const answerLines = 6

// callCount is the dim note of how many calls a sub-agent made, "" for
// none.
func callCount(n int) string {
	if n == 0 {
		return ""
	}
	return dimStyle.Render("· " + plural(n, "call"))
}

// answerBlock is a sub-agent's answer rendered as the agent's messages
// are, at pad, the width left after it; collapsed, its first lines and
// the count of the rest.
func answerBlock(answer, pad string, width int, full bool, md *markdown) string {
	w := max(width-lipgloss.Width(pad), 1)
	src := view.Clean(answer)
	var out string
	if md != nil {
		out = md.render(src, w)
	} else {
		out = ansi.Wrap(src, w, "")
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if more := len(lines) - answerLines; !full && more > 0 {
		lines = append(lines[:answerLines:answerLines], dimStyle.Render("… "+plural(more, "more line")+" (ctrl+o)"))
	}
	return pad + strings.Join(lines, "\n"+pad)
}

// isAnswerer reports whether r draws its calls' answers. A renderer whose
// Answer panics still is: the panic is a decline of the one call.
func isAnswerer(r toolview.Renderer) bool {
	_, ok := r.(toolview.Answerer)
	return ok
}

// toolAnswer is r's answer for c, and whether r gave one. It gave none
// when r is no toolview.Answerer, declined, gave only blanks or panicked.
func toolAnswer(r toolview.Renderer, c view.Call) (s string, ok bool) {
	a, is := r.(toolview.Answerer)
	if !is {
		return "", false
	}
	defer func() {
		if recover() != nil {
			s, ok = "", false
		}
	}()
	s, ok = a.Answer(c)
	return s, ok && strings.TrimSpace(view.Clean(s)) != ""
}

// allDim reports whether every span of a line that has text is dim.
func allDim(l toolview.Line) bool {
	any := false
	for _, s := range l {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		if s.Role != toolview.Dim {
			return false
		}
		any = true
	}
	return any
}

// isBare reports whether r's head stands in for its tool's name. A
// renderer whose Bare panics is not.
func isBare(r toolview.Renderer) (bare bool) {
	b, ok := r.(toolview.Bare)
	if !ok {
		return false
	}
	defer func() {
		if recover() != nil {
			bare = false
		}
	}()
	return b.Bare()
}

// toolHead is r's head for c, and whether r gave one. It gave none when
// r is nil, declined, returned an empty line or panicked.
func toolHead(r toolview.Renderer, c view.Call) (l toolview.Line, ok bool) {
	if r == nil {
		return nil, false
	}
	defer func() {
		if recover() != nil {
			l, ok = nil, false
		}
	}()
	l, ok = r.Head(c)
	return l, ok && strings.TrimSpace(view.Clean(l.String())) != ""
}

// toolBody is r's body for c, and whether r gave one. It gave none when
// r is nil, declined or panicked; an empty body it gave is one, and
// shows nothing under the line.
func toolBody(r toolview.Renderer, c view.Call, expanded bool) (ls []toolview.Line, ok bool) {
	if r == nil {
		return nil, false
	}
	defer func() {
		if recover() != nil {
			ls, ok = nil, false
		}
	}()
	if ls, ok = r.Body(c, expanded); !ok {
		return nil, false
	}
	return ls, true
}

// drawLine draws a renderer's line in the client's styles, a newline in
// a span as a space. A span's text is cleaned (view.Clean): a renderer
// draws the call's arguments and output, which the model and the tool
// wrote.
func drawLine(l toolview.Line) string { return drawLineIn(l, tone{}) }

// drawLineIn is drawLine with the spans that are code (Span.Syntax) in
// their language's colors, when tn highlights and knows the language. A
// span a change adds or removes keeps its green or red here: this draws
// it only where it has no band, and the color is then what says so.
func drawLineIn(l toolview.Line, tn tone) string {
	var b strings.Builder
	for _, s := range l {
		t := view.Clean(strings.ReplaceAll(s.Text, "\n", " "))
		if s.Syntax != "" && s.Role != toolview.Added && s.Role != toolview.Removed {
			if code, ok := tn.code.draw(view.CleanLine(s.Syntax), t, tn.dark, nil); ok {
				b.WriteString(code)
				continue
			}
		}
		switch s.Role {
		case toolview.Dim:
			t = dimStyle.Render(t)
		case toolview.Emphasis:
			t = emphStyle.Render(t)
		case toolview.Added:
			t = addedStyle.Render(t)
		case toolview.Removed:
			t = removedStyle.Render(t)
		case toolview.Error:
			t = errStyle.Render(t)
		}
		b.WriteString(t)
	}
	return b.String()
}

// The bands of a change: the background of a line a change adds or
// removes, by how the terminal draws color. With every color the tints
// are muted, a little of the green or red in the background's own shade,
// so a screen of diffs is not a screen of color. With 256 the palette has
// no such shade, and the nearest to a muted one is a grey that says
// nothing, so its plain dark and pale greens and reds are named. The
// text keeps the terminal's own color, so it reads on either background.
var (
	addedDark    = [2]color.Color{lipgloss.Color("22"), lipgloss.Color("#1f3a29")}
	removedDark  = [2]color.Color{lipgloss.Color("52"), lipgloss.Color("#432326")}
	addedLight   = [2]color.Color{lipgloss.Color("194"), lipgloss.Color("#e3f1e5")}
	removedLight = [2]color.Color{lipgloss.Color("224"), lipgloss.Color("#f6e1e1")}
)

// bandLine draws a body line that is wholly added or wholly removed as a
// band: its text on a tinted background that runs to width, wrapped
// inside it when it is longer, as a diff reads elsewhere. ok is false
// for any other line (context, a count, a line of mixed roles), which is
// drawn span by span, and for a terminal of 16 colors or none, whose
// backgrounds are too loud for a band or missing: there a change is
// green or red text, and with no color its + or - carries the meaning.
func bandLine(l toolview.Line, width int, tn tone) (string, bool) {
	at := 0
	switch tn.profile {
	case colorprofile.TrueColor:
		at = 1
	case colorprofile.ANSI256:
	default:
		return "", false
	}
	role, any := toolview.Plain, false
	for _, s := range l {
		if s.Text == "" {
			continue
		}
		if any && s.Role != role {
			return "", false
		}
		role, any = s.Role, true
	}
	if !any || (role != toolview.Added && role != toolview.Removed) {
		return "", false
	}
	bg := addedDark
	switch {
	case role == toolview.Added && !tn.dark:
		bg = addedLight
	case role == toolview.Removed && tn.dark:
		bg = removedDark
	case role == toolview.Removed:
		bg = removedLight
	}
	// The band is the background of every span and of the room after
	// them; a span that is code has its language's colors over it.
	on := lipgloss.NewStyle().Background(bg[at])
	var b strings.Builder
	for _, s := range l {
		t := view.Clean(strings.ReplaceAll(s.Text, "\n", " "))
		if code, ok := tn.code.draw(view.CleanLine(s.Syntax), t, tn.dark, bg[at]); ok {
			b.WriteString(code)
			continue
		}
		b.WriteString(on.Render(t))
	}
	return on.Width(max(width, 8)).Render(b.String()), true
}

// countHint is the collapsed hint of an output's size.
func countHint(n int) string {
	if n == 1 {
		return "· 1 line (ctrl+o)"
	}
	return fmt.Sprintf("· %d lines (ctrl+o)", n)
}

// compactArgs is the arguments on a collapsed row's line: the key=value
// pairs of a JSON object, each value one line, sorted by key so a row
// reads the same however the model ordered them. A value longer than
// argRunes runes is cut, whatever it is: the arguments of a write carry
// a file's whole content. Anything that is not a JSON object is shown
// as it is.
func compactArgs(raw string) string {
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return clipLine(view.Clean(raw), false)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := fmt.Sprint(m[k])
		if r := []rune(v); len(r) > argRunes {
			v = string(r[:argRunes]) + "…"
		}
		parts = append(parts, fmt.Sprintf("%s=%q", k, v))
	}
	return view.Clean(strings.Join(parts, " "))
}

// lastLines is the last n lines of s, in the order they read, with the
// trailing empty ones dropped; n of 0 is all of them. It is what a
// running call shows of its progress, newest last.
func lastLines(s string, n int) []string {
	s = strings.TrimRight(s, "\n")
	lines := strings.Split(s, "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// clipOne shortens one line of a running call's progress to 120 runes
// unless the row is expanded.
func clipOne(s string, full bool) string {
	if full {
		return s
	}
	if r := []rune(s); len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return s
}

// clip shortens s to a few lines unless full.
func clip(s string, full bool) string {
	s = strings.TrimRight(s, "\n")
	if full {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= outputLines {
		return s
	}
	more := len(lines) - outputLines
	return strings.Join(lines[:outputLines], "\n") + "\n" + dimStyle.Render(fmt.Sprintf("... %d more lines (ctrl+o)", more))
}

// clipLine shortens s to one line unless full.
func clipLine(s string, full bool) string {
	if full {
		return s
	}
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) > 120 {
		return string(r[:120]) + "... (ctrl+o)"
	}
	return s
}

func indent(s, pad string) string {
	return strings.ReplaceAll(s, "\n", "\n"+pad)
}

// runState is how the run stands, for the run line.
type runState int

const (
	stateIdle runState = iota
	stateRunning
	stateAborting
	stateRequiresAction
	// stateListening is idle while open work may start a run
	// (shownState); turnState never returns it.
	stateListening
)

func turnState(m view.Model, busy, aborting bool) runState {
	switch {
	case aborting:
		return stateAborting
	case m.Turn.State == view.Running || busy:
		return stateRunning
	case m.Turn.State == view.RequiresAction:
		return stateRequiresAction
	}
	return stateIdle
}

// runLine is the line over the input (or the hint that takes its place),
// about the current turn as the status line is about the session. While
// the run goes it is the spinner in place of its dot, the turn's figures
// and then what the run is doing (phase, from [runPhase]), in the run's
// color: the word changes as the loop goes on, so it comes last and the
// figures stay put. Otherwise it is the state in words and color and the
// figures after it. It is one line at any width: the phase is cut down
// to the room the figures leave it, and below minPhase columns the
// figures go first; the state's words are cut only when the figures are
// gone. Listening, it is "◎ listening" and what open items may start
// a run, counted by kind (listening, from [openCount]: "2 tasks, 1
// source"), in the run's color: a run may start with nobody prompting
// it, so the session is not idle. The figures go first, then the count
// is cut, and the word last.
func runLine(pal Palette, s runState, phase, figures, spin, listening string, width int) string {
	pal = pal.or()
	var word string
	style := pal.style(pal.Running)
	switch s {
	case stateIdle:
		word, style = "○ idle", dimStyle
	case stateListening:
		word = "◎ listening"
	case stateRequiresAction:
		word, style = "◆ requires action", warnStyle
	case stateAborting:
		phase, style = "aborting", warnStyle
	default:
		if phase == "" {
			phase = "running"
		}
	}
	if s == stateRunning || s == stateAborting {
		lead := dot(spin) + " "
		if figures != "" {
			if room := width - lipgloss.Width(lead+figures+" "); room >= minPhase || room >= lipgloss.Width(phase) {
				return style.Render(lead) + dimStyle.Render(figures+" ") + style.Render(truncate(phase, room))
			}
		}
		return style.Render(truncate(lead+phase, width))
	}
	if s == stateListening && listening != "" {
		count := " · " + listening
		if figures != "" && lipgloss.Width(word+count+" "+figures) > width {
			figures = ""
		}
		if room := width - lipgloss.Width(word); lipgloss.Width(count) > room {
			count = ""
			if room >= 5 {
				count = truncate(" · "+listening, room-1) + "…"
			}
		}
		word += count
	}
	if figures != "" {
		figures = " " + figures
	}
	if lipgloss.Width(word+figures) > width {
		figures = ""
	}
	return style.Render(truncate(word, width)) + dimStyle.Render(figures)
}

// minPhase is the fewest columns the run line cuts its phase down to
// before it drops the figures instead.
const minPhase = 8

// runPhase is what a going run is doing, read from the live view, the
// first of: tools running ("running read", "running 3 tools"), calls
// the model made and that have not run yet, their arguments streaming
// or done ("calling read"), the model writing a message or thinking
// (reasoning streams), a failed model call being tried again, and
// waiting on the model. Only the conversation's own calls count; a
// call's children are under a tool that is running already.
func runPhase(m view.Model) string {
	var running, calling []string
	writing, thinking := false, false
	for _, row := range m.Rows {
		if c := row.Call; c != nil {
			switch c.State {
			case view.CallRunning:
				running = append(running, view.CleanLine(c.Name))
			case view.CallOpen:
				calling = append(calling, view.CleanLine(c.Name))
			}
			continue
		}
		if !row.Live || !row.Open {
			continue
		}
		switch it := row.Item.(type) {
		case *openresponses.Message:
			writing = writing || it.Role == openresponses.RoleAssistant
		case *openresponses.ReasoningItem:
			thinking = true
		}
	}
	tools := func(verb string, names []string) string {
		if len(names) == 1 {
			return verb + " " + names[0]
		}
		return fmt.Sprintf("%s %d tools", verb, len(names))
	}
	switch {
	case len(running) > 0:
		return tools("running", running)
	case len(calling) > 0:
		return tools("calling", calling)
	case writing:
		return "writing"
	case thinking:
		return "thinking"
	case m.Turn.Attempt > 0:
		return "retrying"
	}
	return "waiting"
}

// dot is the dot of a run or a call in motion: the spinner's frame, or
// ● without one. Each frame is one column, as ● is, so the words after it
// stay put as it turns.
func dot(spin string) string {
	if spin == "" {
		return "●"
	}
	return spin
}

// runFigures is what the run line says of the current turn, in parens:
// how long it has run and the tokens its model calls took in and gave
// out, as "(19s · 1.3M↑ / 534k↓)", with the new and the cached input
// apart once any was cached, "(19s · 100k↑ 1.2M⚡ / 534k↓)" ([tokensText]). They are the
// record's figures for the last run on the line, shown while it goes (once its start entry has
// landed, so a run before it is never taken for it) and while it waits
// on a permission, its clock stopped at its end. Idle, there is no
// current turn and nothing is said.
func runFigures(m view.Model, s runState, now time.Time) string {
	r, ok := currentRun(m, s)
	if !ok {
		return ""
	}
	tokens := tokensText(r.Usage)
	if r.Started.IsZero() {
		return "(" + tokens + ")"
	}
	end := r.Ended
	if end.IsZero() {
		end = now
	}
	return "(" + elapsed(max(end.Sub(r.Started), 0)) + " · " + tokens + ")"
}

// currentRun is the record's last run on the line when it is the current
// turn: going, with its start entry landed, or waiting on a permission.
func currentRun(m view.Model, s runState) (view.Run, bool) {
	r := m.Run
	switch {
	case r.ID == "", s == stateIdle:
		return r, false
	case s != stateRequiresAction && (m.Turn.State != view.Running || r.ID != m.Turn.RunID):
		return r, false
	}
	return r, true
}

// sessionTime is the session's time working for the status line: the
// runs on the line that ended, and the current turn's time so far. It is
// "" before the line holds a run.
func sessionTime(m view.Model, s runState, now time.Time) string {
	d, ok := sessionWorked(m, s, now)
	if !ok {
		return ""
	}
	return elapsed(d)
}

// sessionWorked is the session's time working, as [sessionTime] says it,
// and whether the line holds a run.
func sessionWorked(m view.Model, s runState, now time.Time) (time.Duration, bool) {
	if m.Run.ID == "" {
		return 0, false
	}
	d := m.Worked
	if r, ok := currentRun(m, s); ok && r.Ended.IsZero() && !r.Started.IsZero() {
		d += max(now.Sub(r.Started), 0)
	}
	return d, true
}

// elapsed is a turn's running time to the second: 19s, 4m05s, 1h02m.
func elapsed(d time.Duration) string {
	d = max(d, 0).Truncate(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// clockOf is how long a running call has run, " · 12s", and the
// host's timeout for it after a slash, " · 12s / 2m", in the call's
// origin's color, and in the warn color past four fifths of the timeout
// (a warning, not a state). It is "" for a call not
// running or when its start or the time now is not known.
func clockOf(c view.Call, a asks) string {
	if c.State != view.CallRunning || c.Started.IsZero() || a.now.IsZero() {
		return ""
	}
	// The start and the time now are two clocks (an event's time from
	// another host can be later than now): a negative span is none.
	d := max(a.now.Sub(c.Started), 0)
	s := " · " + elapsed(d)
	style := a.toolStyle(c.Name)
	if a.timeout != nil {
		if t := a.timeout(c); t > 0 {
			s += " / " + span(t)
			if d*5 > t*4 {
				style = warnStyle
			}
		}
	}
	return style.Render(s)
}

// backgroundClock is how long a call's work has gone on in the
// background, " · 3m05s", in the call's origin's color: there is no
// timeout to it. "" when its start or the time now is not known.
func backgroundClock(c view.Call, a asks) string {
	if !inBackground(c) || c.Background.Started.IsZero() || a.now.IsZero() {
		return ""
	}
	return a.toolStyle(c.Name).Render(" · " + elapsed(max(a.now.Sub(c.Background.Started), 0)))
}

// backgroundNote is what a call whose background work ended says of it,
// dim: " · ended: exited 0", the reason cut short; "" for a call that
// started none or whose work goes on.
func backgroundNote(c view.Call) string {
	b := c.Background
	if b == nil || !b.Ended {
		return ""
	}
	note := " · ended"
	if r := view.CleanLine(b.Reason); r != "" {
		if rs := []rune(r); len(rs) > backgroundReasonRunes {
			r = string(rs[:backgroundReasonRunes]) + "…"
		}
		note += ": " + r
	}
	return dimStyle.Render(note)
}

// backgroundReasonRunes is how much of a background end's reason a row
// shows.
const backgroundReasonRunes = 40

// span is a duration as elapsed writes it, without the zero units at
// its end: 2m, 1m30s, 1h.
func span(d time.Duration) string {
	s := elapsed(d)
	for _, z := range []string{"00s", "00m"} {
		if t := strings.TrimSuffix(s, z); t != s && t != "" {
			return t
		}
	}
	return s
}

// causeText says in words what stopped a run.
func causeText(c agentturn.StopCause) string {
	switch c {
	case agentturn.StopMaxTurns:
		return "turn limit"
	case agentturn.StopHook:
		return "by a hook"
	case agentturn.StopGuard:
		return "by a guard"
	case agentturn.StopTerminate, agentturn.StopPartialTerminate:
		return "a tool ended it"
	case agentturn.StopRefused:
		return "a refusal ended it"
	case agentturn.StopContentFilter:
		return "the provider refused"
	case agentturn.StopMaxOutputTokens:
		return "answer cut at the output limit"
	}
	return string(c)
}

// compactTokens shortens a token count for the status and run lines: the
// full count in the panes would push the dollar figure past the
// terminal's edge. Three figures are enough: 1.3M, 534k, 12.5k.
func compactTokens(n int) string {
	switch {
	case n >= 99_950_000:
		return fmt.Sprintf("%.0fM", float64(n)/1_000_000)
	case n >= 999_500:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 99_950:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

// wordsLabel labels a user message by whose words the record says it
// is (agentsession's WordsOf): "user" for the person's, with a trust
// label when it carries one; where it came from for a message the host
// composed, never shown as the person's words; and "user (unclaimed)",
// dimmed, for one whose record makes no claim either way, which is not
// shown as the person's words either.
func wordsLabel(words agentsession.Words, p *view.Provenance, pal Palette) string {
	switch words {
	case agentsession.WordsPerson:
		return pal.user().Bold(true).Render("user") + trustTag(p)
	case agentsession.WordsComposed:
		return dimStyle.Render(provenanceText(p))
	}
	return dimStyle.Render("user (unclaimed)") + trustTag(p)
}

// trustTag is a message's trust labels, " (untrusted)", "" for none.
func trustTag(p *view.Provenance) string {
	if p == nil || p.Trust == nil || len(p.Trust.Reads) == 0 {
		return ""
	}
	return dimStyle.Render(view.CleanLine(" (" + strings.Join(p.Trust.Reads, ", ") + ")"))
}

// provenanceText says where a message the host composed came from, and
// that the person did not write it: "composed from agentsmd sub/AGENTS.md,
// sent by hook dax.agentsmd, untrusted: not your words".
func provenanceText(p *view.Provenance) string {
	if p == nil {
		p = &view.Provenance{}
	}
	var parts []string
	if len(p.Layers) > 0 {
		var ls []string
		for _, l := range p.Layers {
			ls = append(ls, strings.TrimSpace(l.Source+" "+l.ID))
		}
		parts = append(parts, "composed from "+strings.Join(ls, ", "))
	}
	if s := p.Source; s != nil && (s.Kind != "" || s.Source != "") {
		parts = append(parts, "sent by "+strings.TrimSpace(s.Kind+" "+s.Source))
	}
	if t := p.Trust; t != nil && len(t.Reads) > 0 {
		parts = append(parts, strings.Join(t.Reads, ", "))
	}
	if len(parts) == 0 {
		parts = append(parts, "composed by the host")
	}
	return view.CleanLine(strings.Join(parts, ", ") + ": not your words")
}
