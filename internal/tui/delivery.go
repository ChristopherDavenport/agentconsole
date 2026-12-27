package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// A delivered result is the work the model started and went on without: a
// background sub-agent's answer, a background process's exit. It comes back
// into the conversation as a message, but it is drawn as the tool's row,
// opened by a result mark, with the call it answers named on it; and the
// call's row says its result came back, below. The person reads the answer
// where it belongs, beside the call that asked for it, and the framing is
// not drawn at all.

const (
	// resultMark opens a delivered result's row.
	resultMark = "↩"
	// resultBelowMark is on a call's row whose result came back later.
	resultBelowMark = " → result below"
	// commandRunes is how much of a background process's command the
	// result's line says; the rest is behind ctrl+o.
	commandRunes = 60
	// notYours is the dim note a delivered result carries, so the person
	// knows the words are the host's and the work's, not theirs.
	notYours = " · not your words"
)

// renderDelivery draws a delivered result, row.Delivery, as the row of the
// tool that did the work: its origin's color and name, the mark, the header's
// words, and "(call above)" when the call is among the drawn rows. Collapsed,
// one line and a hint of the payload's size; expanded, the payload under it,
// a sub-agent's answer as markdown and a process's output as plain text. tag
// is the row's own dim tags, as a message draws them.
func renderDelivery(row view.Row, o opts, tag string, width int, md *markdown, ask asks) string {
	d := row.Delivery
	name := d.Name
	// The result is drawn as the call that started its work, in that
	// call's colors: the call drawn above, or wherever the record holds
	// it, folded away or on an earlier stretch.
	call, linked := ask.calls[row.ResultOf]
	switch {
	case linked:
		name = call.Name
	case d.CallTool != "":
		name = d.CallTool
	}
	if name == "" {
		name = "process"
	}
	head := ask.toolStyle(name).Render(resultMark+" "+view.CleanLine(name)) + " " + dimStyle.Render(deliverySummary(*d))
	if linked {
		head += dimStyle.Render(" (call above)")
	}
	head += trustTag(row.Provenance) + dimStyle.Render(notYours) + tag

	payload := strings.TrimRight(view.Clean(d.Payload), "\n")
	n := 0
	if strings.TrimSpace(payload) != "" {
		n = len(strings.Split(payload, "\n"))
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
	var b strings.Builder
	b.WriteString(head)
	b.WriteString("\n  " + provenanceText(row.Provenance))
	switch {
	case n == 0:
	case d.Kind == view.DeliverySubAgent:
		b.WriteString("\n" + answerBlock(d.Payload, "  ", width, true, md))
	default:
		b.WriteString("\n  " + indent(payload, "  "))
	}
	return b.String()
}

// deliverySummary is the words of a result's header after its tool's name:
// "task-3 finished after 3m", or for a process "4 exited with status 0 after
// 2s: make check". The header's words are dax's, and are cleaned here.
func deliverySummary(d view.Delivery) string {
	s := view.CleanLine(d.ID) + " " + view.CleanLine(d.Outcome)
	if d.Took != "" {
		s += " after " + view.CleanLine(d.Took)
	}
	if d.Command != "" {
		s += ": " + cutRunes(view.CleanLine(d.Command), commandRunes)
	}
	return s
}

// cutRunes is s cut to n runes, with an ellipsis when it is cut.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// loudWithResults is loud with the calls whose results came back later
// kept out of quiet runs: such a call's row carries the mark and the link to
// its result, which a run's summary line would hide.
func loudWithResults(m view.Model, loud func(view.Call) bool) func(view.Call) bool {
	answered := map[string]bool{}
	for _, row := range m.Rows {
		if answers(row) {
			answered[row.ResultOf] = true
		}
	}
	if len(answered) == 0 {
		return loud
	}
	return func(c view.Call) bool { return answered[c.CallID] || (loud != nil && loud(c)) }
}

// jumpResult moves the row cursor across a delivered result and the call it
// answers: from a result to its call, and from a call to the result that came
// back for it. The cursor stays where it is, with a note, when the other end
// is not drawn or is folded away.
func (m *Model) jumpResult() tea.Cmd {
	rows := m.shown().Rows
	entry := m.cursorEntry()
	var cur *view.Row
	for i := range rows {
		if rows[i].EntryID != "" && rows[i].EntryID == entry {
			cur = &rows[i]
			break
		}
	}
	if cur == nil {
		m.setNote("select a delivered result or a call first")
		return nil
	}
	var other func(view.Row) bool
	switch {
	case cur.ResultOf != "":
		call := cur.ResultOf
		other = func(r view.Row) bool { return r.Call != nil && r.Call.CallID == call }
	case cur.Call != nil && cur.Call.CallID != "":
		call := cur.Call.CallID
		other = func(r view.Row) bool { return answers(r) && r.ResultOf == call }
	default:
		m.setNote("this row is neither a delivered result nor a call")
		return nil
	}
	return m.goToRow(other)
}

// goToRow moves the row cursor to the first row drawn that is the one asked for.
// It stays where it is, with a note, when that is not drawn or is folded away.
func (m *Model) goToRow(is func(view.Row) bool) tea.Cmd {
	for _, r := range m.shown().Rows {
		if r.EntryID == "" || !is(r) {
			continue
		}
		if !slices.Contains(selectable(m.shown(), m.outlineState()), r.EntryID) {
			m.setNote("it is folded away: expand its turn or run (ctrl+o)")
			return nil
		}
		m.curEntry = r.EntryID
		m.reveal = true
		m.relayout()
		return m.wantPane()
	}
	m.setNote("it is not in the conversation")
	return nil
}
