package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentturn"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The panel of the question or the permission asked: its text over its choices.
// The choices are always drawn, and the text is cut above them; where they
// cannot be, the panel says so and takes no answer (mayAnswer).

// panelBox is the panel as the last layout drew it.
type panelBox struct {
	// key is what it asks (asking), and lines the rows it takes.
	key   string
	lines []string
	// whole is set when the choices are among them, cut when some of the text
	// is not, and tight when what is not needed to answer gives it its rows.
	whole, cut, tight bool
	// off is the row of the whole text the panel is read from, 0 for the panel
	// as it comes, of the question it was, since another begins as it comes, and
	// page how far a key goes on.
	off, page int
	of        string
}

const (
	// panelTextLeast is how many rows of text a panel is given before the
	// parts around it give way, and panelReadRows how many it is read in.
	panelTextLeast = 4
	panelReadRows  = 12
	// panelReadMost is how many characters of one field are there to read.
	panelReadMost = 20000
	// choicesLeast is the width under which the choices are cut.
	choicesLeast = 10
)

// panelParts is the text and the choices of what is asked, a row each, both nil
// for nothing asked. A field of the text takes most rows, which cut says when it
// had more, and the arguments are clipped too; a most of 0 is all of it. With one
// row each, a small window has who asks and why beside a long command.
func (m *Model) panelParts(most int) (text, choices []string, cut bool) {
	var b strings.Builder
	w := max(m.width, choicesLeast)
	// What a panel says is the model's, a tool's and the policy's: one line
	// each (panelText), so a carriage return, a sequence or a newline in it
	// cannot draw over the panel's own lines or add one that reads as the
	// panel's.
	head := func(title, name, args string) {
		short := clipLine(args, false)
		cut = cut || short != args
		if most == 0 {
			short = clipTo(args, panelReadMost)
		}
		line := strings.TrimSpace(title + name + " " + short)
		if most == 1 && lipgloss.Width(line) > w {
			line, cut = truncate(line, w-1)+"…", true
		} else if lipgloss.Width(line) > w {
			// The rows it goes on are indented, so none reads as a field.
			line = indent(wrap(line, max(w-4, 6)), "    ")
		}
		b.WriteString(line)
	}
	field := func(label, s string) {
		if s == "" {
			return
		}
		row := panelField(label, s, w)
		cut = cut || strings.HasSuffix(row, cutMark)
		if most == 1 && lipgloss.Width(label+s) > w-2 {
			row, cut = "\n  "+truncate(label+s, w-3)+"…", true
		} else if most == 0 {
			row = "\n  " + indent(wrap(label+clipTo(s, panelReadMost), max(w-4, 6)), "    ")
		}
		b.WriteString(row)
	}
	rows := func(s string) []string { return strings.Split("  "+indent(wrap(s, w-2), "  "), "\n") }
	if q, i, ok := m.question(); ok {
		title, name, args, subject := warnStyle.Render("Question")+" ("+itoa(i+1)+"/"+itoa(len(m.view.Questions))+")", "", "", ""
		if c := q.Call; c != nil {
			title, name, args = title+": ", panelText(c.Name), panelText(string(c.Args))
			if c.Decision != nil {
				subject = panelText(c.Decision.Subject)
			}
		}
		head(title, name, args)
		msg := panelText(q.Elicitation.Message)
		field("", msg)
		if !strings.Contains(msg, subject) {
			field("about: ", subject)
		}
		field("", panelText(q.Elicitation.URL))
		return strings.Split(b.String(), "\n"), rows(m.questionChoices(q, w)), cut
	}
	p, i, ok := m.pending()
	if !ok {
		return nil, nil, false
	}
	head(warnStyle.Render("Permission requested")+" ("+itoa(i+1)+"/"+itoa(len(m.view.Permissions))+"): ", panelText(p.Name), panelText(p.Args))
	question, subject := panelText(p.Question), panelText(p.Subject)
	field("", question)
	if !strings.Contains(question, subject) {
		// A compound call's question is about one part of it, which is
		// also where the policy says why.
		field("about: ", subject)
	}
	if p.MayHaveRun {
		b.WriteString("\n  " + warnStyle.Render("it was started before it was held, and may have run"))
	}
	return strings.Split(b.String(), "\n"), rows(m.permissionChoices(p, w)), cut
}

// questionChoices is what may be done with q, in the step it is in.
func (m *Model) questionChoices(q agentturn.Question, w int) string {
	rule := cutField(offerText(m.offers[questionKeyOf(q)]), w)
	switch {
	case m.refusingQ:
		return "Reason for refusing (optional), Enter to refuse, Esc to go back"
	case m.notingQ:
		return "A note with the answer, Enter to allow, Esc to go back"
	case asksForForm(q):
		return "It asks for a form this client cannot fill.   [n] refuse"
	case q.Call != nil && rule != "":
		return choiceRows(w-2, "[y] allow", "[f] allow, and "+rule+" this session", "[a] allow with a note", "[n] refuse")
	case q.Call != nil:
		return "[y] allow   [a] allow with a note   [n] refuse"
	}
	return "[y] yes   [a] yes with a note   [n] no"
}

// choiceRows joins choices on rows of width, breaking between them and not
// within one. A choice wider than a row has its own, the rows it goes on
// indented, so that none of a host's text reads as a choice of the panel's.
func choiceRows(width int, choices ...string) string {
	const gap = "   "
	var b strings.Builder
	used := 0
	for i, c := range choices {
		n := lipgloss.Width(c)
		switch {
		case i == 0:
		case used+len(gap)+n > width:
			b.WriteString("\n")
			used = 0
		default:
			b.WriteString(gap)
			used += len(gap)
		}
		if n > width {
			ls := strings.Split(wrap(c, max(width-4, 1)), "\n")
			for j := range ls {
				ls[j] = strings.TrimRight(ls[j], " ")
			}
			c = strings.Join(ls, "\n    ")
		}
		b.WriteString(c)
		used += n
	}
	return b.String()
}

// permissionChoices is what may be done with p, in the step it is in.
func (m *Model) permissionChoices(p view.Permission, w int) string {
	o := m.offers[permissionKeyOf(p)]
	rule := cutField(offerText(o), w)
	switch {
	case m.refusing == client.VerdictRefuse:
		return "Reason for refusing (optional), Enter to refuse, Esc to go back"
	case m.refusing == client.VerdictStop:
		return "Reason for refusing and stopping the run (optional), Enter to refuse, Esc to go back"
	case m.saving == permissionKeyOf(p):
		return warnStyle.Render("Save "+rule+" beyond this session?") +
			"\nEnter saves it and approves the call; any other key goes back"
	case rule == "":
		return "[y] approve   [n] refuse   [s] refuse and stop"
	}
	// The grant's rule may be long: the refusals go on a line of their own.
	saved := ""
	if o.Saved {
		saved = "   [A] and save it"
	}
	return "[y] approve   [a] always " + rule + " this session" + saved + "\n[n] refuse   [s] refuse and stop"
}

// fitPanel lays the panel out in room rows, or, where those are too few, in the
// tight ones there are with the parts around it gone.
func (m *Model) fitPanel(room, tight int) {
	text, choices, cut := m.panelParts(panelRows)
	b := &m.box
	*b = panelBox{key: m.asking(), of: b.of, off: b.off}
	if text == nil {
		return
	}
	of := strings.TrimSuffix(b.key, m.step())
	if b.of != of {
		b.of, b.off = of, 0
	}
	if room -= len(choices); room < min(len(text), panelTextLeast) || cut && room < panelTextLeast {
		b.tight, room = true, tight-len(choices)
		if len(text) > room {
			text, _, cut = m.panelParts(1)
		}
	}
	b.whole = m.width >= choicesLeast && (room > 1 || room == 1 && len(text) == 1 && !cut)
	if !b.whole {
		b.lines = strings.Split(wrap(warnStyle.Render("This window is too small for the question asked: make it larger."), max(m.width, 1)), "\n")
		b.lines = b.lines[:max(min(len(b.lines), room+len(choices)), 0)]
		return
	}
	if b.cut = cut || len(text) > room; b.cut {
		all, _, _ := m.panelParts(0)
		text = text[:min(len(text), room-1)]
		more := "  … " + itoa(max(len(all)-len(text), 1)) + " more lines (down to read)"
		n := min(room-1, max(panelReadRows, len(text)))
		b.page = max(n-1, 1)
		if b.off = min(b.off, max(len(all)-n, 0)+1); b.off > 0 {
			from := b.off - 1
			text = all[from:min(from+n, len(all))]
			more = "  … lines " + itoa(from+1) + "-" + itoa(from+len(text)) + " of " + itoa(len(all)) + " (up, down to read)"
		}
		text = append(text[:len(text):len(text)], dimStyle.Render(truncate(more, m.width)))
	}
	b.lines = append(text, choices...)
}

// readPanel is Down, or Up, on a panel with more text than its rows: a page on,
// or back, with a row of the last.
func (m *Model) readPanel(down bool) {
	b := &m.box
	switch {
	case down && b.off == 0:
		b.off = 1
	case down:
		b.off += b.page
	default:
		b.off = max(b.off, b.page) - b.page
	}
	if !down && b.off == 1 {
		b.off = 0
	}
	m.relayout()
}

// clipTo is s cut to n characters, saying how many are not there.
func clipTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "… (" + itoa(len(r)-n) + " more characters, not shown)"
	}
	return s
}
