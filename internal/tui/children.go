package tui

// The list of children (Ctrl-X): the peers and sub-agents the session
// shown has linked, each with what its last run is doing, to open one and
// watch it.
//
// The list itself is the shown model's links, so one linked while the
// list is open appears by itself. What each child is doing comes from its
// own record, and only what a row needs is kept: no view is built for it.
// While the list is open the newest children are followed, when the
// record can ([client.SessionFollower]), each on a goroutine under one
// context that ends with the list; a record that cannot is read once, as
// the list opens. What the follows learn goes to the program together:
// one command waits, and a burst of changes is one redraw.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

const (
	// childReads is how many children are followed for their state, the
	// newest linked; an older one is listed by its link alone, so a
	// session with hundreds costs no more than one with a few.
	childReads = 32
	// childLoads is how many follows read their first snapshot at a time,
	// so that opening the list is no burst.
	childLoads = 4
	// childRefresh is how long the open list waits to move its times on,
	// and to try again a child whose session is not there yet.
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

// childFacts is what is kept of a child's record.
type childFacts struct {
	run  view.Run
	last time.Time
	err  string
}

// fold takes a change of the child's record. A session read whole is read
// for its own entries: a spawned fork's prefix is its parent's.
func (f *childFacts) fold(ch agentsession.Change) {
	switch ch.Kind {
	case agentsession.Snapshot, agentsession.Reset:
		*f = childFacts{}
		s := ch.Session
		h := s.Header()
		fork := h.Base != "" && h.SpawnedBy != ""
		for _, e := range s.Entries() {
			if fork && s.Prefix(e.Base().ID) {
				continue
			}
			f.add(e)
		}
	case agentsession.Appended:
		f.add(ch.Entry)
	}
}

// add takes one entry of the child's own, in the order they were written.
func (f *childFacts) add(e agentsession.Entry) {
	at := e.Base().Timestamp
	if at.After(f.last) {
		f.last = at
	}
	r, ok := e.(*agentsession.RunEntry)
	switch {
	case !ok:
	case r.IsStart():
		f.run = view.Run{ID: r.RunID, Started: at}
	case r.IsEnd():
		if f.run.Started.IsZero() || f.run.ID != r.RunID {
			f.run = view.Run{ID: r.RunID, Started: at}
		}
		f.run.Ended = at
	}
}

// childEntry is one child of the list.
type childEntry struct {
	link  view.Link
	state string
	going bool
	// activity is when the child last wrote, or when it was last linked
	// for one that has said nothing.
	activity time.Time
}

// childrenMsg is what was read of the children, for the list numbered
// gen.
type childrenMsg struct {
	gen   int
	facts map[string]childFacts
}

// childTickMsg is the time to draw the list numbered gen again.
type childTickMsg struct{ gen int }

// childFeed is the follows of one open list: what they learn waits in
// pending, and signal says there is something.
type childFeed struct {
	gen    int
	ctx    context.Context
	cancel context.CancelFunc
	loads  chan struct{} // held while a follow reads its first snapshot
	signal chan struct{} // one slot
	retry  time.Duration

	mu      sync.Mutex
	pending map[string]childFacts
}

func (c *childFeed) put(id string, f childFacts) {
	c.mu.Lock()
	c.pending[id] = f
	c.mu.Unlock()
	select {
	case c.signal <- struct{}{}:
	default:
	}
}

// wait is the command that waits for what the follows learned since it was
// last asked. It ends with no message once the list is left.
func (c *childFeed) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-c.signal:
		case <-c.ctx.Done():
			return nil
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		out := c.pending
		c.pending = map[string]childFacts{}
		return childrenMsg{gen: c.gen, facts: out}
	}
}

// follow follows one child until ctx ends. A follow that fails before it
// read anything says so; a session that is not there yet, a link written
// ahead of its child's first entry, is tried again. One that fails later
// leaves what was last read.
func (c *childFeed) follow(ctx context.Context, f client.SessionFollower, id string) {
	for {
		select {
		case c.loads <- struct{}{}:
		case <-ctx.Done():
			return
		}
		loading := true
		loaded := func() {
			if loading {
				loading = false
				<-c.loads
			}
		}
		var facts childFacts
		var failed error
		read := false
		for ch, err := range f.FollowSession(ctx, id, "") {
			if err != nil {
				failed = err
				break
			}
			facts.fold(ch)
			read = true
			loaded()
			c.put(id, facts)
		}
		loaded()
		if ctx.Err() != nil || read {
			return
		}
		why := "it cannot be read"
		if failed != nil {
			why = cmp.Or(view.CleanLine(failed.Error()), why)
		}
		c.put(id, childFacts{err: why})
		if !errors.Is(failed, agentsession.ErrNoSession) {
			return
		}
		select {
		case <-time.After(c.retry):
		case <-ctx.Done():
			return
		}
	}
}

// parentModel is the session whose children the list shows: the view of
// another session, or the followed one, a branch of which has the
// followed one's children.
func (m *Model) parentModel() view.Model {
	if m.frozen != nil && m.frozen.other {
		return m.frozen.model
	}
	return m.view
}

// childLink is a child to open: the link that names it, and when it was
// last linked.
type childLink struct {
	view.Link
	linked time.Time
}

// childLinks are the links of mod that name a child to open, one a
// session: the first, except that one this store's call or host made wins
// over one naming an address, each ranked by the newest link of the
// session. closed counts the callees that published no session.
func childLinks(mod view.Model) (links []childLink, closed int) {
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
		if !ok {
			at[l.Session] = len(links)
			links = append(links, childLink{Link: l, linked: l.Time})
			continue
		}
		if local(l) && !local(links[i].Link) {
			links[i].Link = l
		}
		if l.Time.After(links[i].linked) {
			links[i].linked = l.Time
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
		c := childEntry{link: l.Link, activity: l.linked}
		f, read := m.childFacts[l.Session]
		switch {
		case !read:
			c.state = "linked " + since(l.linked, now)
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
// by calls (callsOf the model that links it), else its spawn ID, else its
// session.
func (m *Model) childLabel(l view.Link, calls map[string]view.Call) string {
	if s := m.hostLabel(l); s != "" {
		return s
	}
	if c, ok := calls[l.CallID]; ok && l.CallID != "" {
		label := view.CleanLine(c.Name)
		if head, ok := toolHead(m.tools[c.Name], c); ok {
			label += " " + view.CleanLine(head.String())
		}
		if label != "" {
			return label
		}
	}
	if s := view.CleanLine(l.SpawnID); s != "" {
		return s
	}
	return "session " + shortID(l.Session)
}

// callsOf are mod's calls by their ID.
func callsOf(mod view.Model) map[string]view.Call {
	out := map[string]view.Call{}
	for _, row := range mod.Rows {
		if row.Call != nil {
			out[row.Call.CallID] = *row.Call
		}
	}
	return out
}

// hostLabel is the host's name for a child, cleaned to one line, "" for
// none.
func (m *Model) hostLabel(l view.Link) string {
	if m.childName == nil {
		return ""
	}
	return strings.TrimSpace(view.CleanLine(m.childName(l)))
}

// newestChildren are the newest children linked, the ones that are read,
// newest first.
func newestChildren(links []childLink) []childLink {
	links = slices.Clone(links)
	slices.SortStableFunc(links, func(a, b childLink) int { return b.linked.Compare(a.linked) })
	return links[:min(len(links), childReads)]
}

// syncChildren starts the follows of the children linked since it last
// looked, as far as the bound allows: a full list gives up the oldest
// linked that is not going.
func (m *Model) syncChildren() {
	f, ok := m.rec.(client.SessionFollower)
	if m.feed == nil || !ok {
		return
	}
	links, _ := childLinks(m.parentModel())
	// Newest first, so a burst past the bound keeps the newest. One given
	// up for another is seen, so it is not taken back until it is linked
	// again.
	for _, l := range newestChildren(links) {
		id := l.Session
		if seen, ok := m.childSeen[id]; ok && !l.linked.After(seen) {
			continue
		}
		if _, ok := m.childFollows[id]; !ok {
			if len(m.childFollows) >= childReads && !m.dropChild(links, l.linked) {
				continue
			}
			ctx, cancel := context.WithCancel(m.feed.ctx)
			m.childFollows[id] = cancel
			m.follows.Add(1)
			feed := m.feed
			go func() {
				defer m.follows.Done()
				feed.follow(ctx, f, id)
			}()
		}
		m.childSeen[id] = l.linked
	}
}

// dropChild stops following the oldest linked child that is not going and
// was linked before at, and reports whether there was one.
func (m *Model) dropChild(links []childLink, at time.Time) bool {
	now := m.now()
	var drop string
	for _, l := range links {
		if _, ok := m.childFollows[l.Session]; !ok || !l.linked.Before(at) {
			continue
		}
		f := m.childFacts[l.Session]
		if _, going := childState(view.Model{Run: f.run, LastEntry: f.last}, now); going {
			continue
		}
		drop, at = l.Session, l.linked
	}
	if drop == "" {
		return false
	}
	m.childFollows[drop]()
	delete(m.childFollows, drop)
	delete(m.childFacts, drop)
	return true
}

// readChildren reads the children once, one after another, off the
// program's goroutine: what a record that cannot follow gives.
func (m *Model) readChildren() tea.Cmd {
	rec, ctx, gen := m.rec, m.ctx, m.childGen
	links, _ := childLinks(m.parentModel())
	var ids []string
	for _, l := range newestChildren(links) {
		ids = append(ids, l.Session)
		m.childFollows[l.Session] = func() {}
	}
	return func() tea.Msg {
		out := childrenMsg{gen: gen, facts: map[string]childFacts{}}
		for _, id := range ids {
			s, err := rec.Read(ctx, id)
			if err != nil {
				out.facts[id] = childFacts{err: cmp.Or(view.CleanLine(err.Error()), "it cannot be read")}
				continue
			}
			var f childFacts
			f.fold(agentsession.Change{Kind: agentsession.Snapshot, Session: s})
			out.facts[id] = f
		}
		return out
	}
}

// childTick asks for the list to be drawn again, while a child runs and
// no tick is coming already: the times move on.
func (m *Model) childTick() tea.Cmd {
	list, _ := m.childList()
	if m.childTicking || !slices.ContainsFunc(list, func(c childEntry) bool { return c.going }) {
		return nil
	}
	m.childTicking = true
	gen := m.childGen
	return tea.Tick(m.childEvery, func(time.Time) tea.Msg { return childTickMsg{gen: gen} })
}

// childrenRead takes what was learned of the children. What is for a list
// since closed is dropped.
func (m *Model) childrenRead(msg childrenMsg) tea.Cmd {
	if msg.gen != m.childGen || m.screen != screenChildren {
		return nil
	}
	for id, f := range msg.facts {
		if _, ok := m.childFollows[id]; ok {
			m.childFacts[id] = f
		}
	}
	// The cursor starts on the top row once every state has ordered the
	// list, and then stays on that session.
	if list, _ := m.childList(); m.childCur == "" && len(list) > 0 && len(m.childFacts) >= len(m.childFollows) {
		m.childCur = list[0].link.Session
	}
	m.relayout()
	var next tea.Cmd
	if m.feed != nil {
		next = m.feed.wait()
	}
	return tea.Batch(next, m.childTick())
}

// childrenDue is a tick's time: the list is drawn again.
func (m *Model) childrenDue(msg childTickMsg) tea.Cmd {
	if msg.gen != m.childGen || m.screen != screenChildren {
		return nil
	}
	m.childTicking = false
	m.relayout()
	return m.childTick()
}

// endChildren ends the follows of the list.
func (m *Model) endChildren() {
	if m.feed != nil {
		m.feed.cancel()
		m.feed = nil
	}
}

// openChildren opens the list and follows, or reads, the children.
func (m *Model) openChildren() tea.Cmd {
	m.endChildren()
	m.screen = screenChildren
	m.childGen++
	m.childCur, m.childLine, m.childTicking = "", -1, false
	m.childFacts, m.childSeen = map[string]childFacts{}, map[string]time.Time{}
	m.childFollows = map[string]context.CancelFunc{}
	m.relayout()
	if _, ok := m.rec.(client.SessionFollower); !ok {
		return m.readChildren()
	}
	ctx, cancel := context.WithCancel(m.followCtx)
	m.feed = &childFeed{gen: m.childGen, ctx: ctx, cancel: cancel, retry: m.childEvery,
		loads: make(chan struct{}, childLoads), signal: make(chan struct{}, 1), pending: map[string]childFacts{}}
	m.syncChildren()
	return m.feed.wait()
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
	label := m.childLabel(l, callsOf(m.parentModel()))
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
	pal, calls := m.pal.or(), callsOf(parent)
	for i, c := range list {
		mark := "  "
		if i == cur {
			mark, line = "▶ ", len(lines)
		}
		style := dimStyle
		if c.going {
			style = pal.style(pal.Running)
		}
		lines = append(lines, style.Render(childRow(mark, m.childLabel(c.link, calls), c.state, m.width)))
	}
	if len(list) == 0 {
		lines = append(lines, truncate("  no peers or sub-agents yet", m.width))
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
