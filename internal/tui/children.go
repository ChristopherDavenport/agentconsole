package tui

// The list of children (Ctrl-X): the peers and sub-agents the session
// shown has linked, each with what its last run is doing, to open one and
// watch it.
//
// The list itself is the shown model's links, so one linked while the
// list is open appears by itself. What each child is doing is read from
// its own record, off the program's goroutine, and only what a row needs
// is kept. While the list is open the children that may change are read
// again every couple of seconds, one refresh at a time.

import (
	"cmp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/view"
)

const (
	// childReads is how many children are read for their state, the
	// newest linked; an older one is listed by its link alone, so a
	// session with hundreds costs no more than one with a few.
	childReads = 32
	// childRefresh is how long the open list waits between two reads.
	childRefresh = 2 * time.Second
	// quietShown is how long a running child writes nothing before its
	// row says it is quiet.
	quietShown = time.Minute
)

// WithChildLabel sets the host's name for a child, "" for none, which the
// list, the tree and the banner of its view use. fn runs on the program's
// goroutine, at each layout, and must return promptly.
func WithChildLabel(fn func(view.Link) string) Option {
	return func(m *Model) { m.childName = fn }
}

// childFacts is what is kept of a child that was read.
type childFacts struct {
	run  view.Run
	last time.Time
	err  string
}

// childEntry is one child of the list.
type childEntry struct {
	link  view.Link
	state string
	going bool
	// activity is when the child last wrote, or when it was linked for
	// one not read.
	activity time.Time
}

// childrenMsg is what a refresh read, for the list numbered gen.
type childrenMsg struct {
	gen   int
	facts map[string]childFacts
}

// childTickMsg is the time to read again, for the list numbered gen.
type childTickMsg struct{ gen int }

// parentModel is the session whose children the list shows: the view of
// another session, or the followed one, a branch of which has the
// followed one's children.
func (m *Model) parentModel() view.Model {
	if m.frozen != nil && m.frozen.other {
		return m.frozen.model
	}
	return m.view
}

// childLinks are the links of mod that name a child to open, one a
// session: the first, except that one this store's call or host made wins
// over one naming an address. closed counts the callees that published no
// session.
func childLinks(mod view.Model) (links []view.Link, closed int) {
	local := func(l view.Link) bool { return l.URL == "" && (l.CallID != "" || l.SpawnID != "") }
	at := map[string]int{}
	for _, l := range mod.Links {
		if l.Rel != agentsession.RelSubsession && l.Rel != agentsession.RelPeer {
			continue
		}
		if l.Session == "" {
			closed++
			continue
		}
		i, ok := at[l.Session]
		switch {
		case !ok:
			at[l.Session] = len(links)
			links = append(links, l)
		case local(l) && !local(links[i]):
			links[i] = l
		}
	}
	return links, closed
}

// childList is the children of the session shown: those going first, then
// the rest, each newest activity first.
func (m *Model) childList() (list []childEntry, closed int) {
	links, closed := childLinks(m.parentModel())
	now := m.now()
	for _, l := range links {
		c := childEntry{link: l, activity: l.Time}
		f, read := m.childFacts[l.Session]
		switch {
		case !read:
			c.state = "linked " + since(l.Time, now)
		case f.err != "":
			c.state = "cannot be read here"
		default:
			c.state, c.going = childState(view.Model{Run: f.run, LastEntry: f.last}, now)
			if !f.last.IsZero() {
				c.activity = f.last
			}
			if quiet := now.Sub(f.last); c.going && !f.last.IsZero() && quiet > quietShown {
				c.state += " · quiet " + roughly(quiet)
			}
		}
		list = append(list, c)
	}
	slices.SortStableFunc(list, func(a, b childEntry) int {
		if a.going != b.going {
			if a.going {
				return -1
			}
			return 1
		}
		return b.activity.Compare(a.activity)
	})
	return list, closed
}

// childCursor is the row of list the cursor is on: the session it was put
// on, wherever the order has moved it, else the first.
func (m *Model) childCursor(list []childEntry) int {
	return max(slices.IndexFunc(list, func(c childEntry) bool { return c.link.Session == m.childCur }), 0)
}

// childLabel is a child's name: the host's, else the call that made it,
// as the shown model holds it, else its spawn ID, else its session.
func (m *Model) childLabel(l view.Link, parent view.Model) string {
	if s := m.hostLabel(l); s != "" {
		return s
	}
	if l.CallID != "" {
		for _, row := range parent.Rows {
			if row.Call == nil || row.Call.CallID != l.CallID {
				continue
			}
			label := view.CleanLine(row.Call.Name)
			if head, ok := toolHead(m.tools[row.Call.Name], *row.Call); ok {
				label += " " + view.CleanLine(head.String())
			}
			if label != "" {
				return label
			}
		}
	}
	if s := view.CleanLine(l.SpawnID); s != "" {
		return s
	}
	return "session " + shortID(l.Session)
}

// hostLabel is the host's name for a child, cleaned to one line, "" for
// none.
func (m *Model) hostLabel(l view.Link) string {
	if m.childName == nil {
		return ""
	}
	return strings.TrimSpace(view.CleanLine(m.childName(l)))
}

// newestChildren are the sessions of the newest children linked, the ones
// that are read.
func newestChildren(links []view.Link) []string {
	links = slices.Clone(links)
	slices.SortStableFunc(links, func(a, b view.Link) int { return b.Time.Compare(a.Time) })
	var out []string
	for _, l := range links[:min(len(links), childReads)] {
		out = append(out, l.Session)
	}
	return out
}

// dueChildren are the children a refresh reads: of the newest, those not
// read yet, those the last read of failed, and those whose run has no
// end, running or quiet.
func (m *Model) dueChildren() []string {
	links, _ := childLinks(m.parentModel())
	return slices.DeleteFunc(newestChildren(links), func(id string) bool {
		f, read := m.childFacts[id]
		return read && f.err == "" && (f.run.Started.IsZero() || !f.run.Ended.IsZero())
	})
}

// readChildren reads the sessions, one after another, off the program's
// goroutine.
func (m *Model) readChildren(ids []string) tea.Cmd {
	rec, ctx, gen := m.rec, m.ctx, m.childGen
	return func() tea.Msg {
		out := childrenMsg{gen: gen, facts: map[string]childFacts{}}
		for _, id := range ids {
			s, err := rec.Read(ctx, id)
			if err != nil {
				out.facts[id] = childFacts{err: view.CleanLine(cmp.Or(err.Error(), "it cannot be read"))}
				continue
			}
			mod := view.At(s, "")
			out.facts[id] = childFacts{run: mod.Run, last: mod.LastEntry}
		}
		return out
	}
}

// childTick asks for the next refresh of the list that is open.
func (m *Model) childTick() tea.Cmd {
	gen := m.childGen
	return tea.Tick(m.childEvery, func(time.Time) tea.Msg { return childTickMsg{gen: gen} })
}

// childrenRead takes what a refresh read and asks for the next one. One
// for a list since closed is dropped.
func (m *Model) childrenRead(msg childrenMsg) tea.Cmd {
	if msg.gen != m.childGen || m.screen != screenChildren {
		return nil
	}
	for id, f := range msg.facts {
		m.childFacts[id] = f
	}
	// The cursor starts on the top row once the states order the list,
	// and then stays on that session.
	if list, _ := m.childList(); m.childCur == "" && len(list) > 0 {
		m.childCur = list[0].link.Session
	}
	m.relayout()
	return m.childTick()
}

// childrenDue is a refresh's time: it reads what is due, or waits again.
func (m *Model) childrenDue(msg childTickMsg) tea.Cmd {
	if msg.gen != m.childGen || m.screen != screenChildren {
		return nil
	}
	m.relayout() // the times move on
	if due := m.dueChildren(); len(due) > 0 {
		return m.readChildren(due)
	}
	return m.childTick()
}

// openChildren opens the list and reads the children.
func (m *Model) openChildren() tea.Cmd {
	m.screen = screenChildren
	m.childGen++
	m.childCur, m.childLine = "", -1
	m.relayout()
	links, _ := childLinks(m.parentModel())
	return m.readChildren(newestChildren(links))
}

// closeChildren goes back to the conversation, where the person was.
func (m *Model) closeChildren() tea.Cmd {
	off, bottom := m.convOff, m.convBottom
	m.screen = screenConversation
	m.childGen++
	m.relayout()
	if !bottom {
		m.vp.SetYOffset(off)
	}
	return m.wantPane()
}

// childrenKey handles a key on the list.
func (m *Model) childrenKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	list, _ := m.childList()
	switch msg.String() {
	case "up", "k":
		if len(list) > 0 {
			m.childCur = list[max(m.childCursor(list)-1, 0)].link.Session
		}
	case "down", "j":
		if len(list) > 0 {
			m.childCur = list[min(m.childCursor(list)+1, len(list)-1)].link.Session
		}
	case "esc", "q":
		return m, m.closeChildren()
	case "enter":
		return m, m.openChild()
	}
	m.relayout()
	return m, nil
}

// openChild is Enter on the list, or a click on the row selected: the
// child opens over what is shown, one level deeper. One that could not be
// read says why.
func (m *Model) openChild() tea.Cmd {
	list, _ := m.childList()
	if len(list) == 0 {
		return nil
	}
	l := list[m.childCursor(list)].link
	label := m.childLabel(l, m.parentModel())
	if f := m.childFacts[l.Session]; f.err != "" {
		m.err = "open " + label + ": " + f.err
		m.relayout()
		return nil
	}
	// Asked first, while the screen is the list, so that the level left
	// keeps the scroll the conversation had.
	open := m.openDeeper(label, l.Session)
	return tea.Batch(open, m.closeChildren())
}

// clickChild is a click on line of the list's content.
func (m *Model) clickChild(line int) tea.Cmd {
	list, _ := m.childList()
	i := line - 1 // under the heading
	if i < 0 || i >= len(list) {
		return nil
	}
	if i != m.childCursor(list) {
		m.childCur = list[i].link.Session
		m.relayout()
		return nil
	}
	return m.openChild()
}

// renderChildren renders the list, and the line the cursor is on.
func (m *Model) renderChildren() (string, int) {
	list, closed := m.childList()
	parent := m.parentModel()
	heading := "children of this session"
	if m.frozen != nil && m.frozen.other {
		heading = "children of " + view.CleanLine(m.frozen.title)
	}
	lines := []string{dimStyle.Render(truncate(heading, m.width))}
	cur, line := m.childCursor(list), 0
	pal := m.pal.or()
	for i, c := range list {
		mark := "  "
		if i == cur {
			mark, line = "▶ ", len(lines)
		}
		style := dimStyle
		if c.going {
			style = pal.style(pal.Running)
		}
		lines = append(lines, style.Render(childRow(mark, m.childLabel(c.link, parent), c.state, m.width)))
	}
	if len(list) == 0 {
		lines = append(lines, "  no peers or sub-agents yet")
	}
	switch {
	case closed == 1:
		lines = append(lines, dimStyle.Render(truncate("  1 remote callee published no session to open", m.width)))
	case closed > 1:
		lines = append(lines, dimStyle.Render(truncate("  "+itoa(closed)+" remote callees published no session to open", m.width)))
	}
	return strings.Join(lines, "\n"), line
}

// childRow is a child's row cut to width: the label is cut to keep the
// state.
func childRow(mark, label, state string, width int) string {
	if state != "" {
		state = "   " + state
	}
	room := width - lipgloss.Width(mark) - lipgloss.Width(state)
	if lipgloss.Width(label) > room {
		label = truncate(label, max(room-1, 1)) + "…"
	}
	return truncate(mark+label+state, width)
}
