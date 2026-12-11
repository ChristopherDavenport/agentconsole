package tui

import (
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentconsole/view"
	"github.com/ChristopherDavenport/agentsession"
)

// openFullHeight is the fewest terminal rows the open items are listed
// one a row in; below it they are one summary line ("3 open: 2 tasks, 1
// source"), so the conversation keeps its room.
const openFullHeight = 16

// stoppedHeader heads the open rows once the feed has stopped.
const stoppedHeader = "open when the record stopped"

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
// listening while open work may start a run and the client is attached
// to a live harness (live). Without one nothing can start a run, so the
// session reads as idle, whatever the record holds open (agenttool RFC
// 0002, What a client shows).
func shownState(s runState, m view.Model, live bool) runState {
	if s == stateIdle && live && mayStart(m.Open) > 0 {
		return stateListening
	}
	return s
}

// openCount counts the open items by kind, in words: "2 tasks, 1
// source". Tasks come first, then sources, then the other kinds in the
// order the list first names them, each named as its rows name it
// (openLine), singular or plural. With mayOnly it counts only the items
// that may start a run. "" when it counts none.
func openCount(open []view.Open, mayOnly bool) string {
	n := map[string]int{}
	order := []string{"task", "source"}
	for _, o := range open {
		if mayOnly && !o.MayStart {
			continue
		}
		k := kindOf(o)
		if n[k] == 0 && !slices.Contains(order, k) {
			order = append(order, k)
		}
		n[k]++
	}
	var parts []string
	for _, k := range order {
		if c := n[k]; c > 0 {
			parts = append(parts, itoa(c)+" "+kindPlural(k, c))
		}
	}
	return strings.Join(parts, ", ")
}

// peerCount counts the callees in other systems the session has reached
// (a subsession or peer link with a URL: an A2A agent, a peer made in
// process), each endpoint once, in words: "2 peers". They are not work
// that may start a run, so they never make the session listen, and they
// are no open items. "" when it counts none.
func peerCount(links []view.Link) string {
	seen := map[string]bool{}
	for _, l := range links {
		if l.URL != "" && (l.Rel == agentsession.RelPeer || l.Rel == agentsession.RelSubsession) {
			seen[l.URL] = true
		}
	}
	switch n := len(seen); n {
	case 0:
		return ""
	case 1:
		return "1 peer"
	default:
		return itoa(n) + " peers"
	}
}

// kindOf is an open item's kind as its row names it, "work" for none.
func kindOf(o view.Open) string {
	if k := strings.Join(strings.Fields(view.CleanLine(o.Kind)), " "); k != "" {
		return k
	}
	return "work"
}

// kindPlural is kind for n of it: "work" stays as it is, a word ending in
// s, x, z, ch or sh takes "es", any other "s".
func kindPlural(kind string, n int) string {
	switch {
	case n == 1 || kind == "work":
		return kind
	case strings.HasSuffix(kind, "s"), strings.HasSuffix(kind, "x"), strings.HasSuffix(kind, "z"),
		strings.HasSuffix(kind, "ch"), strings.HasSuffix(kind, "sh"):
		return kind + "es"
	}
	return kind + "s"
}

// live reports whether the client is attached to a live harness: both
// of its feeds still go. Once one has stopped (feedErr) the view is
// frozen and nothing it shows is in motion any more, as far as the
// client can tell; the live stream itself ends only with the client.
func (m *Model) live() bool { return m.feedErr == "" }

// openLines lists what the record holds open, under the run line, one row
// each, whatever the conversation's scroll and whether a run goes or not:
// the kind, what it is (the call's tool and its label, a source's name)
// and when it started, as clock time. An item that may not start a run is
// dim. At most openMax are listed, then how many more there are. It is
// the followed session's, read from the live view (m.view) and never
// from a read-only view of another line or session (m.frozen), which
// changes only what the conversation shows. Once the feed has stopped
// the rows are what was open when the record stopped, under a dim
// header that says so: nothing is listening to them. On a terminal under
// openFullHeight rows they are one summary line instead, counted by kind,
// dim when none may start a run. relayout counts these lines.
func (m *Model) openLines() []string {
	open := m.view.Open
	if len(open) == 0 {
		return nil
	}
	if m.height < openFullHeight {
		text := " open: "
		if !m.live() {
			text = " " + stoppedHeader + ": "
		}
		line := truncate("  "+itoa(len(open))+text+openCount(open, false), m.width)
		if !m.live() || mayStart(open) == 0 {
			line = dimStyle.Render(line)
		}
		return []string{line}
	}
	var lines []string
	if !m.live() {
		lines = append(lines, dimStyle.Render(truncate("  "+stoppedHeader, m.width)))
	}
	for i, o := range open {
		if i == openMax {
			lines = append(lines, dimStyle.Render(truncate("  +"+itoa(len(open)-openMax)+" more", m.width)))
			break
		}
		lines = append(lines, openLine(o, m.width, m.now()))
	}
	return lines
}

// since is when an open item started, in local time: the clock time
// when it is today by now, with the day ("Dec 7 15:04") when it is not,
// and the year as well when it is not this year. It does not tick.
func since(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	switch {
	case at.Year() != now.Year():
		return at.Format("Jan 2 2006 15:04")
	case at.YearDay() != now.YearDay():
		return at.Format("Jan 2 15:04")
	}
	return at.Format("15:04")
}

// openLine is one open item's row, cut to width: the kind, the label
// (the call's tool and its label, a source's name, else its id), the
// consent that lets it start a run, dimmed (nothing for none: the row is
// dim already when it may not start one), and when it started (since).
// The label is cut first, then the consent goes, so the kind and the
// time stay.
func openLine(o view.Open, width int, now time.Time) string {
	head := "  " + kindOf(o) + "  "
	cons := ""
	if c := strings.Join(strings.Fields(view.CleanLine(o.Consent)), " "); c != "" {
		cons = "  " + c
	}
	tail := ""
	if !o.Started.IsZero() {
		tail = "  since " + since(o.Started, now)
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
	room := width - lipgloss.Width(head) - lipgloss.Width(cons) - lipgloss.Width(tail)
	if room < 8 {
		cons = ""
		room = width - lipgloss.Width(head) - lipgloss.Width(tail)
	}
	if room < 8 {
		text = truncate(head+text+tail, width)
		if !o.MayStart {
			return dimStyle.Render(text)
		}
		return text
	}
	if lipgloss.Width(text) > room {
		text = truncate(text, room-1) + "…"
	}
	if !o.MayStart {
		return dimStyle.Render(truncate(head+text+cons+tail, width))
	}
	out := head + text
	if cons != "" {
		out += dimStyle.Render(cons)
	}
	return out + tail
}
