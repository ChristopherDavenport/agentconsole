package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"
)

// Since agentsession format 0.26 a background task's late result, an
// event and what an adapter sent in place of an item are rows of their
// own (view.Row's Late, Event, Gap and Sent). The late result is drawn
// as a delivery is, the tool's own row with the answer under it; an event
// has a mark of its own; what was sent is a line under its row that opens
// as a tool's output does (the output switch).

const (
	// eventMark opens an event's row.
	eventMark = "⚡"
)

// answers reports whether row is a result that answers a call: a
// delivered result or a late output. An event names the call that
// emitted it (ResultOf) but answers nothing.
func answers(row view.Row) bool {
	return row.ResultOf != "" && row.Event == nil && row.Gap == nil
}

// lateWords is the status of a late output as the row says it.
// A completed one marked as an error says both: it ended, and its answer
// reports a failure.
func lateWords(status string, isError bool) string {
	s := view.CleanLine(status)
	switch {
	case status == agentsession.LateFailed:
		return errStyle.Render(s)
	case isError && status == agentsession.LateCompleted:
		return errStyle.Render(s + " with an error")
	case status == agentsession.LateCancelled:
		return warnStyle.Render(s)
	}
	return dimStyle.Render(s)
}

// renderLate draws a call's late output, row.Late, as the row of the tool
// that did the work: the tool's color and name, the mark, the status and
// the task, and "(call above)" when the call is among the drawn rows. When
// the call's tool has a renderer it draws the result as it draws an
// ordinary one (lateByRenderer); otherwise, collapsed, one line and a hint
// of the text's size; expanded, the text under it.
func renderLate(row view.Row, o opts, tools toolview.Renderers, tag string, width int, md *markdown, ask asks) string {
	l := row.Late
	name := l.CallTool
	call, known := ask.calls[row.ResultOf]
	if known {
		name = call.Name
	}
	if name == "" {
		name = "background"
	}
	text := ""
	if out, ok := row.Item.(*openresponses.FunctionCallOutput); ok {
		text = out.Output.String()
	}
	style := ask.toolStyle(name)
	mark := style.Render(resultMark + " " + view.CleanLine(name))
	rest := " " + lateWords(l.Status, l.IsError)
	if l.Task != "" {
		rest += dimStyle.Render(" task " + shortID(l.Task))
	}
	if known {
		rest += dimStyle.Render(" (call above)")
	}
	rest += trustTag(row.Provenance) + tag

	if known && tools[call.Name] != nil {
		if s, ok := lateByRenderer(row, call, text, o, tools[call.Name], mark, style.Render(resultMark), rest, width, md); ok {
			return s
		}
	}
	return plainLate(mark+rest, strings.TrimRight(view.Clean(text), "\n"), o, width)
}

// plainLate is a late output as plain text: the head, and the text's size
// as a hint, or the text under it when expanded.
func plainLate(head, text string, o opts, width int) string {
	n := 0
	if strings.TrimSpace(text) != "" {
		n = len(strings.Split(text, "\n"))
	}
	if !o.output {
		if n == 0 {
			return head
		}
		hint := dimStyle.Render(countHint(n))
		if lipgloss.Width(head)+2+lipgloss.Width(hint) <= width {
			return head + "  " + hint
		}
		return head + "\n  " + hint
	}
	if n == 0 {
		return head
	}
	return head + "\n  " + indent(text, "  ")
}

// lateByRenderer draws a late output with its call's renderer r, as
// renderCall draws an ended call: the renderer's head after the tool's name
// (the status, task and tags follow it), its answer as a markdown block or
// its body under the line. It reports false when r gives neither an answer
// nor a body, and the plain drawing is used. The renderer is handed a copy
// of the call that has ended, with the late output as its Output and Late
// set; Failed when the work failed.
func lateByRenderer(row view.Row, call view.Call, text string, o opts, r toolview.Renderer, mark, bareMark, rest string, width int, md *markdown) (string, bool) {
	c := call
	c.Output, c.State, c.Partial, c.Children, c.Background = text, view.CallEnded, "", nil, nil
	c.Committed, c.Failed, c.Late = !row.Live, row.Late.Status == agentsession.LateFailed || row.Late.IsError, row.Late
	answer, answered, body, hasBody := toolResult(r, c, o.output)
	if !answered && !hasBody {
		return "", false
	}
	head := mark
	if rhead, ok := toolHead(r, c); ok {
		// A bare renderer's head stands in for the name, collapsed only, as
		// renderCall has it.
		if !o.output && isBare(r) {
			head = bareMark
		}
		room := width - lipgloss.Width(head) - 1 - lipgloss.Width(dimStyle.Render(" ·")) - lipgloss.Width(rest)
		head += " " + fitHead(drawLine(rhead), room) + dimStyle.Render(" ·")
	}
	head += rest
	trail := ""
	// A body that is one dim line goes on the head's line while collapsed,
	// as an ended call's does; a line too wide for it stays under.
	if !answered && !o.output && len(body) == 1 && allDim(body[0]) {
		trail, body = drawLineIn(body[0], md.tone()), nil
	}
	switch {
	case trail == "":
	case lipgloss.Width(head)+2+lipgloss.Width(trail) <= width:
		head += "  " + trail
	default:
		head += "\n  " + trail
	}
	var b strings.Builder
	b.WriteString(head)
	b.WriteString(drawBody(body, "", width, md.tone()))
	if answered {
		b.WriteString("\n\n" + answerBlock(answer, "  ", width, o.output, md))
	}
	return b.String(), true
}

// renderEvent draws an event: its mark, its name, where it came from, and
// when, then its payload as compact JSON under it, cut to a line while
// collapsed. The names and the payload are the producer's, and are
// cleaned here.
func renderEvent(row view.Row, o opts, tag string, ask asks) string {
	ev := row.Event
	name := view.CleanLine(ev.Name)
	if name == "" {
		name = "event"
	}
	style := ask.pal.toolStyle(toolview.Unknown)
	if ev.Origin.Tool != "" {
		style = ask.toolStyle(ev.Origin.Tool)
	}
	head := style.Render(eventMark+" "+name) + dimStyle.Render(originText(ev.Origin, ask, row.ResultOf))
	if !ev.Time.IsZero() {
		head += dimStyle.Render(" · " + ev.Time.UTC().Format("15:04:05Z"))
	}
	if c := view.CleanLine(ev.Cause); c != "" {
		head += dimStyle.Render(" · caused by " + shortID(c))
	}
	head += trustTag(row.Provenance) + tag
	if p := payloadText(ev.Data); p != "" {
		return head + "\n  " + dimStyle.Render(indent(clipLine(p, o.output), "  "))
	}
	return head
}

// originText is where an event came from, as its row says it: " from
// <tool> (call above)", " from source <name>"; "" when the record names
// none.
func originText(o view.EventOrigin, ask asks, callID string) string {
	switch {
	case o.Tool != "":
		s := " from " + view.CleanLine(o.Tool)
		if _, ok := ask.calls[callID]; ok {
			s += " (call above)"
		}
		if o.TaskID != "" {
			s += " task " + shortID(o.TaskID)
		}
		return s
	case o.SourceID != "" || o.Source != "":
		src := o.Source
		if src == "" {
			src = o.SourceID
		}
		return " from source " + view.CleanLine(src)
	}
	return ""
}

// payloadText is an event's data as one line of compact JSON; a payload
// that is not valid JSON is shown as it is, on one line. "" for none.
func payloadText(data json.RawMessage) string {
	if len(bytes.TrimSpace(data)) == 0 || string(bytes.TrimSpace(data)) == "null" {
		return ""
	}
	var b bytes.Buffer
	if json.Compact(&b, data) != nil {
		return view.CleanLine(string(data))
	}
	return view.Clean(b.String())
}

// renderGap is the dim line of events the agent did not take.
func renderGap(row view.Row, tag string) string {
	g := row.Gap
	var parts []string
	switch {
	case g.Dropped == 1:
		parts = append(parts, "1 earlier event was dropped")
	case g.Dropped > 1:
		parts = append(parts, fmt.Sprintf("%d earlier events were dropped", g.Dropped))
	}
	if g.Lost {
		parts = append(parts, "events may have been lost")
	}
	if len(parts) == 0 {
		parts = append(parts, "events were dropped")
	}
	return dimStyle.Render(eventMark+" "+strings.Join(parts, "; ")) + tag
}

// lastSentRows is, for each presentation (by the first entry it names),
// the last row of the layout that carries it: where its items are drawn.
func lastSentRows(m view.Model, items []item) map[string]string {
	var out map[string]string
	for _, it := range items {
		if it.kind != itemRow {
			continue
		}
		if r := m.Rows[it.row]; r.Sent != nil && len(r.Sent.Of) > 0 {
			if out == nil {
				out = map[string]string{}
			}
			out[r.Sent.Of[0]] = r.EntryID
		}
	}
	return out
}

// sentLine is the line under the last row of a presentation: what the
// model was sent in place of the rows' items, collapsed like a tool's output
// and opened the same way (ctrl+o, or the row's own flip). "" for a row
// that carries none, or is not where the presentation's items stand.
func sentLine(row view.Row, o opts) string {
	s := row.Sent
	if s == nil || !s.Last {
		return ""
	}
	by := view.CleanLine(s.By)
	what := sentWhat(s.Items)
	if !o.output {
		return dimStyle.Render(fmt.Sprintf("▸ sent to the model as %s (by %s, ctrl+o to show)", what, by))
	}
	var parts []string
	for _, it := range s.Items {
		if m, ok := it.(*openresponses.Message); ok {
			parts = append(parts, view.Clean(m.Text()))
			continue
		}
		if it != nil {
			parts = append(parts, "["+view.CleanLine(it.ItemType())+"]")
		}
	}
	text := strings.TrimRight(strings.Join(parts, "\n\n"), "\n")
	line := dimStyle.Render(fmt.Sprintf("▾ sent to the model as %s (by %s)", what, by))
	if text == "" {
		return line
	}
	return line + "\n" + dimStyle.Render(text)
}

// sentWhat says what the items were: "a user message", "2 user messages",
// or a count of items of other kinds, and "nothing" for none.
func sentWhat(items openresponses.Items) string {
	if len(items) == 0 {
		return "nothing"
	}
	users := 0
	for _, it := range items {
		if m, ok := it.(*openresponses.Message); ok && m.Role == openresponses.RoleUser {
			users++
		}
	}
	switch {
	case users == len(items) && users == 1:
		return "a user message"
	case users == len(items):
		return fmt.Sprintf("%d user messages", users)
	case len(items) == 1:
		return "1 item"
	}
	return fmt.Sprintf("%d items", len(items))
}
