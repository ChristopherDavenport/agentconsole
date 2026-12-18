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
// as reasoning does.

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
func lateWords(status string) string {
	s := view.CleanLine(status)
	switch status {
	case agentsession.LateFailed:
		return errStyle.Render(s)
	case agentsession.LateCancelled:
		return warnStyle.Render(s)
	}
	return dimStyle.Render(s)
}

// renderLate draws a call's late output, row.Late, as the row of the tool
// that did the work, as renderDelivery draws a delivered result: the
// tool's color and name, the mark, the status and the task, and "(call
// above)" when the call is among the drawn rows. Collapsed, one line and
// a hint of the text's size; expanded, the text under it.
func renderLate(row view.Row, o opts, tag string, width int, ask asks) string {
	l := row.Late
	name := l.CallTool
	if call, ok := ask.calls[row.ResultOf]; ok {
		name = call.Name
	}
	if name == "" {
		name = "background"
	}
	head := ask.toolStyle(name).Render(resultMark+" "+view.CleanLine(name)) + " " + lateWords(l.Status)
	if l.Task != "" {
		head += dimStyle.Render(" task " + shortID(l.Task))
	}
	if _, ok := ask.calls[row.ResultOf]; ok {
		head += dimStyle.Render(" (call above)")
	}
	head += trustTag(row.Provenance) + tag

	text := ""
	if out, ok := row.Item.(*openresponses.FunctionCallOutput); ok {
		text = strings.TrimRight(view.Clean(out.Output.String()), "\n")
	}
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
// model was sent in place of the rows' items, collapsed like reasoning
// and opened the same way (ctrl+r, or the row's own flip). "" for a row
// that carries none, or is not where the presentation's items stand.
func sentLine(row view.Row, o opts) string {
	s := row.Sent
	if s == nil || !s.Last {
		return ""
	}
	by := view.CleanLine(s.By)
	what := sentWhat(s.Items)
	if !o.reasoning {
		return dimStyle.Render(fmt.Sprintf("▸ sent to the model as %s (by %s, ctrl+r to show)", what, by))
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
