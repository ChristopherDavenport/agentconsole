package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// openMax is how many open items are listed under the run line; the rest
// are counted.
const openMax = 4

// mayStart is how many of the open items may start a run: a session with
// no run going and none waiting on the person is listening while any
// does (agenttool RFC 0002), and the run line says so, never idle.
func mayStart(open []view.Open) int {
	n := 0
	for _, o := range open {
		if o.MayStart {
			n++
		}
	}
	return n
}

// shownState is the run line's state: the run's, with idle read as
// listening while open work may start a run.
func shownState(s runState, m view.Model) runState {
	if s == stateIdle && mayStart(m.Open) > 0 {
		return stateListening
	}
	return s
}

// openLines lists what the record holds open, under the run line, one row
// each, whatever the conversation's scroll and whether a run goes or not:
// the kind, what it is (the call's tool and its label, a source's name)
// and when it started, as clock time. An item that may not start a run is
// dim. At most openMax are listed, then how many more there are. The
// session's, not a read-only view's: it is what is in motion now.
func (m *Model) openLines() []string {
	open := m.view.Open
	if len(open) == 0 {
		return nil
	}
	var lines []string
	for i, o := range open {
		if i == openMax {
			lines = append(lines, dimStyle.Render(truncate("  +"+itoa(len(open)-openMax)+" more", m.width)))
			break
		}
		lines = append(lines, openLine(o, m.width))
	}
	return lines
}

// openLine is one open item's row, cut to width: its label is cut first,
// so the kind and the time stay.
func openLine(o view.Open, width int) string {
	kind := view.CleanLine(o.Kind)
	if kind == "" {
		kind = "work"
	}
	head := "  " + kind + "  "
	tail := ""
	if !o.Started.IsZero() {
		tail = "  since " + o.Started.Local().Format("15:04")
	}
	var label []string
	for _, s := range []string{o.Tool, o.What} {
		if s = strings.Join(strings.Fields(view.CleanLine(s)), " "); s != "" {
			label = append(label, s)
		}
	}
	if len(label) == 0 && o.ID != "" {
		label = append(label, view.CleanLine(o.ID))
	}
	text := strings.Join(label, " · ")
	if room := width - lipgloss.Width(head) - lipgloss.Width(tail); room >= 8 {
		if lipgloss.Width(text) > room {
			text = truncate(text, room-1) + "…"
		}
		text = head + text + tail
	} else {
		text = truncate(head+text+tail, width)
	}
	text = truncate(text, width)
	if !o.MayStart {
		return dimStyle.Render(text)
	}
	return text
}
