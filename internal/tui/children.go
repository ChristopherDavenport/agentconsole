package tui

// The list of what is running (Ctrl-X): the agents the session shown has
// linked, each with what it was asked and what it is at, to open one and
// watch it; the work its calls left running, to go to the call; and, under
// them, the agents that rest.
//
// The list itself is the shown model's links and open work, so what begins
// while the list is open appears by itself. What each child is doing comes from its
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
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

const (
	// childReads is how many children are followed for their state, the
	// newest linked; an older one is listed by its link alone. A live
	// follow holds its child's whole session in memory, so the bound is
	// kept small. A child whose run ended is followed still: a peer sent
	// more work writes no new link here, so nothing would start it again.
	childReads = 16
	// childLoads is how many follows read their first snapshot at a time,
	// so that opening the list is no burst.
	childLoads = 4
	// childLoadFor is how long a follow holds one of those without a first
	// snapshot: it goes on, and no longer keeps the others waiting.
	childLoadFor = 5 * time.Second
	// childRefresh is how long the open list waits to move its times on,
	// and to try again a child whose session is not there yet.
	childRefresh = 2 * time.Second
	// quietShown is how long a running child writes nothing before its
	// row says it is quiet.
	quietShown = time.Minute
	// idleShown is how many children that rest are listed, the newest; the
	// cursor brings in the ones after them.
	idleShown = 3
)

// WithChildLabel sets the host's name for a child, "" for none, which the
// list, the tree and the banner of its view use; the list leaves out the
// conversation of an "agent · conversation" that is the agent's only one there
// (rowLabels). fn runs on the program's goroutine, at each layout, and must
// return promptly.
func WithChildLabel(fn func(view.Link) string) Option {
	return func(m *Model) { m.childName = fn }
}

// childFacts is what is kept of a child's record.
type childFacts struct {
	run  view.Run
	last time.Time
	// asked is the first line of the last message the child was given, and
	// open the calls of its run with no output yet, in order.
	asked string
	open  []view.Call
	// said is the first line of what the child said last in its run.
	said string
	// waits is set while its last run stopped for calls somebody is to
	// allow, and pending are the calls, by ID.
	waits   bool
	pending []string
	// err is why the child cannot be read, when nothing was.
	err string
	// starting is set while a child of this store has no session yet: its
	// link is written ahead of its first entry.
	starting bool
	// stopped is set when the follow ended after it read: what was read
	// stays, and no more comes.
	stopped bool
}

// going is what the child's run is doing and whether it goes, which one
// no longer read never does.
func (f childFacts) going(now time.Time) (string, bool) {
	if f.stopped || f.err != "" || f.starting {
		return "", false
	}
	return childState(view.Model{Run: f.run, LastEntry: f.last}, now)
}

// busy is whether the child's work goes on, waiting for an answer included.
func (f childFacts) busy(now time.Time) bool {
	_, going := f.going(now)
	return going || f.waits && !f.stopped && f.err == ""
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
	switch e := e.(type) {
	case *agentsession.RunEntry:
		switch {
		case e.IsStart():
			f.run, f.open, f.said = view.Run{ID: e.RunID, Started: at}, nil, ""
			f.waits, f.pending = false, nil
		case e.IsEnd() && !f.run.Started.IsZero() && f.run.ID == e.RunID:
			// An end of a run not started here (a fork closes the one its
			// base left open) says nothing of the child's own.
			f.run.Ended, f.open = at, nil
			if f.waits = e.Reason == agentsession.ReasonInputRequired && len(e.Pending) > 0; f.waits {
				f.pending = slices.Clone(e.Pending)
			}
		}
	case *agentsession.ItemEntry:
		f.item(e)
	}
}

// item takes an item of the child's: a message it was given, a call it makes
// or a call's output. What is kept is new each time, since a follow hands the
// facts on while it goes on reading.
func (f *childFacts) item(e *agentsession.ItemEntry) {
	switch it := e.Item.(type) {
	case *openresponses.Message:
		switch line := firstLine(it.Text()); {
		case line == "" || !e.IsVisible():
		case it.Role == openresponses.RoleUser:
			f.asked = line
		case it.Role == openresponses.RoleAssistant:
			f.said = line
		}
	case *openresponses.FunctionCall:
		f.open = append(slices.Clone(f.open), view.Call{CallID: it.CallID, Name: it.Name, Args: it.Arguments, State: view.CallRunning})
	case *openresponses.FunctionCallOutput:
		f.open = slices.DeleteFunc(slices.Clone(f.open), func(c view.Call) bool { return c.CallID == it.CallID })
	}
}

// firstLine is the first line of a text that is not blank, cleaned, and no more
// of it than a row could show.
func firstLine(text string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(view.CleanLine(line)); line != "" {
			return truncate(line, 200)
		}
	}
	return ""
}

// childEntry is one row of the list: a child, or a call whose work goes on in
// the background.
type childEntry struct {
	// key names the row for the cursor, wherever the order moves it.
	key  string
	link view.Link
	// call is the call whose work it is, nil for a child.
	call *view.Call
	// about is what the work is, and state where it is: what it is at, or how
	// it rests.
	about, state string
	// going rows are first, and those that wait for an answer first of them.
	// started is since when, zero when that is not known.
	going, waits bool
	started      time.Time
	// asks is the open question that is this one's, by its key, "" when it
	// waits and which one it waits on cannot be told.
	asks string
	// activity is when the child last wrote, or when it was last linked
	// for one that has said nothing.
	activity time.Time
}

// childrenMsg is what was read of the children, for the list numbered
// gen.
type childrenMsg struct {
	gen   int
	facts map[string]childFacts
	// slow are the children whose first snapshot is taking too long to be
	// waited for.
	slow []string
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
	// loadFor bounds how long a load is held.
	loadFor time.Duration

	mu      sync.Mutex
	pending map[string]childFacts
	slow    []string
}

func (c *childFeed) put(id string, f childFacts) {
	c.mu.Lock()
	c.pending[id] = f
	c.mu.Unlock()
	c.ring()
}

// gaveUp says the child's load is no longer waited for.
func (c *childFeed) gaveUp(id string) {
	c.mu.Lock()
	c.slow = append(c.slow, id)
	c.mu.Unlock()
	c.ring()
}

// ring says there is something to take.
func (c *childFeed) ring() {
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
		out := childrenMsg{gen: c.gen, facts: c.pending, slow: c.slow}
		c.pending, c.slow = map[string]childFacts{}, nil
		return out
	}
}

// follow follows one child until ctx ends. A follow that fails before it
// read anything says so; a child of this store (local) whose session is
// not there yet is starting, and is tried again. One that ends after it
// read leaves what was read, stopped.
func (c *childFeed) follow(ctx context.Context, f client.SessionFollower, id string, local bool) {
	for {
		select {
		case c.loads <- struct{}{}:
		case <-ctx.Done():
			return
		}
		loaded := sync.OnceFunc(func() { <-c.loads })
		timer := time.AfterFunc(c.loadFor, func() {
			loaded()
			c.gaveUp(id)
		})
		var facts childFacts
		var failed error
		read := false
		for ch, err := range f.FollowSession(ctx, id, "") {
			if err != nil {
				failed = err
				break
			}
			timer.Stop()
			facts.fold(ch)
			read = true
			loaded()
			c.put(id, facts)
		}
		timer.Stop()
		loaded()
		if ctx.Err() != nil {
			return
		}
		if read {
			facts.stopped = true
			c.put(id, facts)
			return
		}
		if local && errors.Is(failed, agentsession.ErrNoSession) {
			c.put(id, childFacts{starting: true})
			select {
			case <-time.After(c.retry):
				continue
			case <-ctx.Done():
				return
			}
		}
		why := "it cannot be read"
		if failed != nil {
			why = cmp.Or(view.CleanLine(failed.Error()), why)
		}
		c.put(id, childFacts{err: why})
		return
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
// session.
//
// A host that runs a peer itself links it twice: the child, by its spawn
// ID and session, and the call's callee, by an address and no session,
// whose context is that spawn ID. A link with no session whose context is
// the spawn ID of one with a session is that child's, and says when it
// was last reached, so it counts for the child's newest link. closed
// counts the other callees that published no session, one an address and
// context, however often each was linked.
func childLinks(mod view.Model) (links []childLink, closed int) {
	local := func(l view.Link) bool { return l.URL == "" && (l.CallID != "" || l.SpawnID != "") }
	child := func(l view.Link) bool { return l.Rel == agentsession.RelSubsession || l.Rel == agentsession.RelPeer }
	at := map[string]int{}
	spawned := map[string]string{} // the session, by spawn ID
	var unnamed []view.Link
	for _, l := range mod.Links {
		if !child(l) {
			continue
		}
		if l.Session == "" {
			unnamed = append(unnamed, l)
			continue
		}
		if l.SpawnID != "" {
			spawned[l.SpawnID] = l.Session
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
	// After the named ones, so a callee's link may come before its
	// child's.
	callees := map[[2]string]bool{}
	for _, l := range unnamed {
		session, ok := spawned[l.Context]
		if !ok {
			callees[[2]string{l.URL, l.Context}] = true
			continue
		}
		if i := at[session]; l.Time.After(links[i].linked) {
			links[i].linked = l.Time
		}
	}
	return links, len(callees)
}

// childCalls are the calls whose work is a child's to open, which has a row of
// its own.
func childCalls(mod view.Model) map[string]bool {
	spawned := map[string]bool{}
	for _, l := range mod.Links {
		if l.SpawnID != "" && l.Session != "" {
			spawned[l.SpawnID] = true
		}
	}
	out := map[string]bool{}
	for _, l := range mod.Links {
		if l.CallID != "" && (l.Session != "" || l.Context != "" && spawned[l.Context]) {
			out[l.CallID] = true
		}
	}
	return out
}

// childList is what the session shown has running, the ones that wait for an
// answer first and then the longest going, and after them the children that
// rest, the newest activity first.
func (m *Model) childList() (list []childEntry, closed int) {
	mod := m.parentModel()
	links, closed := childLinks(mod)
	now := m.now()
	for _, l := range links {
		c := childEntry{key: l.Session, link: l.Link, activity: l.linked}
		f, read := m.childFacts[l.Session]
		switch {
		case !read:
			c.state = "linked " + since(l.linked, now)
		case f.err != "":
			c.state = "cannot be read here"
		case f.starting:
			c.state, c.going = "starting", true
		default:
			c.about, c.started = f.asked, f.run.Started
			if _, c.going = f.going(now); c.going {
				c.state = m.childAt(f, now)
			} else if c.asks, c.waits = m.childAsks(l.Link, links); c.waits {
				c.going, c.state = true, "waits for your answer"
			} else {
				c.state = restsSince(f, now)
			}
			if !f.last.IsZero() {
				c.activity = f.last
			}
		}
		list = append(list, c)
	}
	calls, theirs := callsOf(mod), childCalls(mod)
	for _, o := range mod.Open {
		call, held := calls[o.CallID]
		if o.CallID == "" || theirs[o.CallID] {
			continue
		}
		theirs[o.CallID] = true // a call may have more than one work open
		if !held {
			call = view.Call{CallID: o.CallID, Name: cmp.Or(o.Tool, kindOf(o))}
		}
		list = append(list, childEntry{key: "call " + o.CallID, call: &call, about: m.callAbout(call), going: true,
			started: o.Started, activity: o.Started})
	}
	slices.SortStableFunc(list, func(a, b childEntry) int {
		first := func(a, b bool) int {
			switch {
			case a == b:
				return 0
			case a:
				return -1
			}
			return 1
		}
		if c := cmp.Or(first(a.going, b.going), first(a.waits, b.waits)); c != 0 || !a.going {
			return cmp.Or(c, b.activity.Compare(a.activity))
		}
		return cmp.Or(first(!a.started.IsZero(), !b.started.IsZero()), a.started.Compare(b.started))
	})
	return list, closed
}

// childAsks is whether the child l, of the children links, waits for the
// person, and the open question it waits on, "" when that cannot be told. Its
// last run stopping for an answer is not enough: the question may have been
// asked of somebody else, or long ago.
//
// A question is the child's by its call, which that run left pending, with the
// child's name in front where the host puts it there (another machine's agent),
// or by that name alone. One about a call no child is known to have made may be
// any's that waits. The callee a question names is never another's.
func (m *Model) childAsks(l view.Link, links []childLink) (key string, waits bool) {
	fits := func(l view.Link, q agentturn.Question) int {
		f, name := m.childFacts[l.Session], m.agentName(l)
		switch {
		case !f.waits || f.stopped || q.Call == nil || q.Call.Callee != "" && q.Call.Callee != name:
			return 0
		case slices.Contains(f.pending, q.Call.CallID), slices.Contains(f.pending, strings.TrimPrefix(q.Call.CallID, name+"/")):
			return 3
		case strings.HasPrefix(q.Call.CallID, name+"/"):
			return 2
		}
		return 1
	}
	for _, q := range m.view.Questions {
		mine, others := fits(l, q), 0
		for _, o := range links {
			if o.Session != l.Session {
				others = max(others, fits(o.Link, q))
			}
		}
		if mine == 0 || mine < others || m.replied[questionKeyOf(q)] {
			continue
		}
		if waits = true; mine > 1 && mine > others {
			return questionKeyOf(q), true
		}
	}
	return "", waits || slices.ContainsFunc(m.view.Permissions, func(p view.Permission) bool {
		return fits(l, agentturn.Question{Call: &agentturn.AskedCall{CallID: p.CallID}}) == 3
	})
}

// agentName is the name of the agent a child is, as a question names its callee:
// the host's label with no conversation, and no "(2)" of an agent made again.
func (m *Model) agentName(l view.Link) string {
	name := m.childLabel(l, nil)
	if at := strings.LastIndex(name, convSep); at > 0 {
		name = name[:at]
	}
	if at := strings.LastIndex(name, " ("); at > 0 && strings.HasSuffix(name, ")") {
		name = name[:at]
	}
	return name
}

// childAt is what a child that goes is at: its newest call with no output yet,
// that it has written nothing for a while, or what it said last.
func (m *Model) childAt(f childFacts, now time.Time) string {
	quiet := now.Sub(f.last)
	switch {
	case len(f.open) > 0:
		return m.callText(f.open[len(f.open)-1])
	case !f.last.IsZero() && quiet > quietShown:
		return "quiet " + roughly(quiet)
	case f.said != "":
		return strconv.Quote(f.said)
	}
	return ""
}

// restsSince is how a child that does not go rests.
func restsSince(f childFacts, now time.Time) string {
	text, _ := childState(view.Model{Run: f.run, LastEntry: f.last}, now)
	switch {
	case f.stopped:
		return "stopped updating"
	case f.waits:
		return "stopped: it waited for an answer"
	case text == "":
		return "has not run"
	case f.run.Ended.IsZero():
		return text
	}
	if d := now.Sub(f.run.Ended); d >= time.Minute {
		return "last worked " + roughly(d) + " ago"
	}
	return "last worked just now"
}

// callHead is what a call does, as its tool's renderer says it on the call's own
// line, else its arguments, on one line.
func (m *Model) callHead(c view.Call) string {
	if head, ok := toolHead(m.tools[c.Name], c); ok {
		return strings.TrimSpace(view.CleanLine(head.String()))
	}
	if c.Args == "" {
		return ""
	}
	return view.CleanLine(compactArgs(c.Args))
}

// callAbout is callHead for a row that has the tool's name already, which a head
// that stands for the name begins with ("background $ make check").
func (m *Model) callAbout(c view.Call) string {
	head := m.callHead(c)
	if rest, ok := strings.CutPrefix(head, view.CleanLine(c.Name)+" "); ok {
		return strings.TrimSpace(rest)
	}
	return head
}

// callText is a call in a few words: its tool's name, where the head does not
// stand for it, and what it does.
func (m *Model) callText(c view.Call) string {
	name, head := view.CleanLine(c.Name), m.callHead(c)
	if r := m.tools[c.Name]; r != nil && isBare(r) && head != "" {
		name = ""
	}
	return strings.TrimSpace(name + " " + head)
}

// childCursor is the row of list the cursor is on: the one it was put on,
// wherever the order has moved it, else the one that took its place. One that
// waits for the person does not when the row that went did not wait, since the
// person looked at no question: then it is the nearest that does not wait, the
// waiting ones being first, and -1 for none.
func (m *Model) childCursor(list []childEntry) int {
	i := slices.IndexFunc(list, func(c childEntry) bool { return c.key == m.childCur })
	if i >= 0 || len(list) == 0 {
		return i
	}
	if i = min(m.childPos, len(list)-1); list[i].waits && !m.childWaits && m.childCur != "" {
		return slices.IndexFunc(list, func(c childEntry) bool { return !c.waits })
	}
	return i
}

// followCursor puts the cursor on the row that took the place of its own, as the
// list is laid out, and on the first for as long as the list loads.
func (m *Model) followCursor(list []childEntry) int {
	at := m.childCursor(list)
	if m.childOpening {
		at = min(0, len(list)-1)
	}
	if at < 0 {
		return at
	}
	if m.childCur != list[at].key && m.childCur != "" {
		m.childJump = m.now()
	}
	m.childCur, m.childPos, m.childWaits = list[at].key, at, list[at].waits
	return at
}

// putCursor is the person putting the cursor on row i of list.
func (m *Model) putCursor(list []childEntry, i int) {
	if len(list) > 0 {
		m.childCur, m.childOpening, m.childJump = list[min(max(i, 0), len(list)-1)].key, false, time.Time{}
	}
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

// rowLabel is the name of a row of the list, and which conversation of that
// name's it is, "" where no other row has the name.
type rowLabel struct{ name, conv string }

func (l rowLabel) String() string {
	if l.conv == "" {
		return l.name
	}
	return l.name + convSep + l.conv
}

// fit is the label cut to n columns: the name gives way before the
// conversation, which is what tells it from the other rows of the name.
func (l rowLabel) fit(n int) string {
	if room := n - lipgloss.Width(convSep+l.conv); l.conv != "" && room >= textLeast/2 {
		return fitted(l.name, room) + convSep + l.conv
	}
	return fitted(l.String(), n)
}

// convSep is what a host puts between an agent's name and its conversation's
// in a child's label.
const convSep = " · "

// rowLabels are the names of the list's rows. A host's label of an agent and
// its conversation ("reviewer · c8283917d1…") is the agent alone, unless the
// list has another conversation of that agent: then as much of each
// conversation's name as tells them apart, and no less than an id's short form.
func (m *Model) rowLabels(list []childEntry) []rowLabel {
	labels, calls := make([]rowLabel, len(list)), callsOf(m.parentModel())
	convs := map[string][]string{}
	for i, c := range list {
		if c.call != nil {
			labels[i].name = view.CleanLine(c.call.Name)
			continue
		}
		labels[i].name = m.childLabel(c.link, calls)
		host := m.hostLabel(c.link)
		if at := strings.LastIndex(host, convSep); at > 0 {
			name, conv := host[:at], host[at+len(convSep):]
			labels[i] = rowLabel{name, conv}
			if !slices.Contains(convs[name], conv) {
				convs[name] = append(convs[name], conv)
			}
		}
	}
	short := map[string]int{}
	for name, all := range convs {
		short[name] = apart(all)
	}
	for i, l := range labels {
		if l.conv != "" {
			labels[i].conv = firstRunes(l.conv, short[l.name])
		}
	}
	return labels
}

// apart is how many of their first runes tell names, each different, apart: 8
// (shortID) or more, and 0 for a name alone.
func apart(names []string) int {
	if len(names) < 2 {
		return 0
	}
	for n := 8; ; n++ {
		seen := map[string]bool{}
		for _, s := range names {
			seen[firstRunes(s, n)] = true
		}
		if len(seen) == len(names) {
			return n
		}
	}
}

// firstRunes is the first n runes of s.
func firstRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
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
			local := l.URL == ""
			m.follows.Add(1)
			feed := m.feed
			go func() {
				defer m.follows.Done()
				feed.follow(ctx, f, id, local)
			}()
		}
		m.childSeen[id] = l.linked
	}
}

// dropChild stops following the oldest linked child that is not going and
// was linked before at, and reports whether there was one. What was last
// read of it stays, and is not of a run that goes.
func (m *Model) dropChild(links []childLink, at time.Time) bool {
	now := m.now()
	var drop string
	for _, l := range links {
		if _, ok := m.childFollows[l.Session]; !ok || !l.linked.Before(at) {
			continue
		}
		if m.childFacts[l.Session].busy(now) {
			continue
		}
		drop, at = l.Session, l.linked
	}
	if drop == "" {
		return false
	}
	m.childFollows[drop]()
	delete(m.childFollows, drop)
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
	for _, id := range msg.slow {
		m.childSlow[id] = true
	}
	// The cursor starts on the top row once every child has loaded, failed
	// or been given up waiting for, and then stays on that session.
	m.relayout()
	m.childOpening = m.childOpening && !m.childrenSettled()
	var next tea.Cmd
	if m.feed != nil {
		next = m.feed.wait()
	}
	return tea.Batch(next, m.childTick())
}

// childrenSettled is whether every child followed has said something, or
// is no longer waited for.
func (m *Model) childrenSettled() bool {
	for id := range m.childFollows {
		if _, ok := m.childFacts[id]; !ok && !m.childSlow[id] {
			return false
		}
	}
	return true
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
	m.childOpening, m.childJump = true, time.Time{}
	m.childFacts, m.childSeen = map[string]childFacts{}, map[string]time.Time{}
	m.childSlow = map[string]bool{}
	m.childFollows = map[string]context.CancelFunc{}
	m.relayout()
	if _, ok := m.rec.(client.SessionFollower); !ok {
		cmd := m.readChildren()
		m.childOpening = !m.childrenSettled()
		return cmd
	}
	ctx, cancel := context.WithCancel(m.followCtx)
	m.feed = &childFeed{gen: m.childGen, ctx: ctx, cancel: cancel, retry: m.childEvery, loadFor: m.childLoad,
		loads: make(chan struct{}, childLoads), signal: make(chan struct{}, 1), pending: map[string]childFacts{}}
	m.syncChildren()
	m.childOpening = !m.childrenSettled()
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
		m.putCursor(list, m.childCursor(list)-1)
	case "down", "j":
		m.putCursor(list, m.childCursor(list)+1)
	case "esc", "q":
		return m, m.closeChildren()
	case "enter":
		return m, m.openChild()
	}
	m.relayout()
	return m, nil
}

// openChild is Enter on the list, or a click on the row selected: one that
// waits for an answer brings the person to its question; another child opens over what is shown, one level deeper, and one that could
// not be read says why; for a call left running the list closes on it.
func (m *Model) openChild() tea.Cmd {
	list, _ := m.childList()
	i := m.childCursor(list)
	if i < 0 || !m.childJump.IsZero() && m.now().Sub(m.childJump) < m.panelSettle {
		return nil // no row, or one the person did not go to and may not have seen
	}
	at := list[i]
	if at.call != nil {
		back, id := m.closeChildren(), at.call.CallID
		return tea.Batch(back, m.goToRow(func(r view.Row) bool { return r.Call != nil && r.Call.CallID == id }))
	}
	if at.waits {
		return m.goToQuestion(at.asks)
	}
	l := at.link
	label := m.childLabel(l, callsOf(m.parentModel()))
	f := m.childFacts[l.Session]
	if f.starting {
		m.setNote("it has not started yet")
		return nil
	}
	if f.err != "" {
		m.err = "open " + label + ": " + f.err
		m.relayout()
		return nil
	}
	// Asked first, while the screen is the list, so that the level left
	// keeps the scroll the conversation had.
	open := m.openDeeper(label, l.Session)
	return tea.Batch(open, m.closeChildren())
}

// goToQuestion leaves the list, and any view under it, for the followed
// session's conversation, where questions are answered, and asks first the one
// with this key; with "" the first open is asked, as ever. It answers nothing:
// what was being typed as an answer to a question or a permission is dropped, or
// the next Enter would send it, and the question takes no key before it was
// drawn and a pause (mayAnswer).
func (m *Model) goToQuestion(key string) tea.Cmd {
	if m.refusingQ || m.notingQ || m.refusing != "" {
		m.refusingQ, m.notingQ, m.refusing = false, false, ""
		m.endAnswerText()
	}
	m.saving, m.askFirst = "", key
	if m.frozen != nil {
		m.back = m.back[:min(len(m.back), 1)] // the live level
		m.screen = screenConversation
		m.childGen++
		return m.up()
	}
	m.cancelOpening() // a view still opening would come over the question
	m.openSeq++
	return m.closeChildren()
}

// childrenHint is the line of keys under the list: what Enter does on the row
// selected, after the way back, which a narrow terminal then does not cut.
func (m *Model) childrenHint() string {
	enter := "enter watch an agent (read only) or go to a call"
	list, _ := m.childList()
	if i := m.childCursor(list); i >= 0 {
		if at := list[i]; at.asks != "" {
			enter = "enter answer"
		} else if at.waits {
			enter = "enter go to the questions"
		}
	}
	return "running: esc back, up/down select, " + enter
}

// clickChild is a click on line of the list's content.
func (m *Model) clickChild(line int) tea.Cmd {
	list, _ := m.childList()
	i := slices.Index(m.childLines, line)
	if i < 0 || i >= len(list) {
		return nil
	}
	if i != m.childCursor(list) {
		m.putCursor(list, i)
		m.relayout()
		return nil
	}
	return m.openChild()
}

// renderChildren renders the list, and the line the cursor is on, and keeps
// the line of each row for a click.
func (m *Model) renderChildren() (string, int) {
	list, closed := m.childList()
	cur, line := m.followCursor(list), 0
	pal, labels := m.pal.or(), m.rowLabels(list)
	going := len(slices.DeleteFunc(slices.Clone(list), func(c childEntry) bool { return !c.going }))
	heading := "running now"
	switch {
	case len(list) == 0:
		heading = "no agents or background work yet"
	case going == 0:
		heading = "nothing is running"
	}
	if m.frozen != nil && m.frozen.other {
		heading += " in " + view.CleanLine(m.frozen.title)
	}
	lines := []string{dimStyle.Render(truncate(heading, m.width))}
	m.childLines = m.childLines[:0]
	cols := runningColsOf(list[:going], labels, m.width)
	for i, c := range list {
		if i == going {
			lines = append(lines, dimStyle.Render("idle"))
		}
		if i >= going+max(idleShown, cur-going+1) {
			lines = append(lines, dimStyle.Render(truncate("  … "+itoa(len(list)-i)+" more", m.width)))
			break
		}
		mark := "  "
		if i == cur {
			mark, line = "▶ ", len(lines)
		}
		style, text := dimStyle, ""
		if c.going {
			if style = pal.style(pal.Running); c.waits {
				style = warnStyle
			}
			text = runningRow(mark, labels[i], c, cols, m.width, m.now())
		} else {
			text = childRow(mark, labels[i], c.state, m.width)
		}
		m.childLines = append(m.childLines, len(lines))
		lines = append(lines, style.Render(text))
	}
	switch {
	case closed == 1:
		lines = append(lines, dimStyle.Render(truncate("  1 remote callee published no session to open", m.width)))
	case closed > 1:
		lines = append(lines, dimStyle.Render(truncate("  "+itoa(closed)+" remote callees published no session to open", m.width)))
	}
	return strings.Join(lines, "\n"), line
}

const (
	// labelMost is the most columns the labels of the running rows line up at.
	labelMost = 24
	markWidth = 2
	// tookWidth is the columns of how long a row has gone: "1h05m".
	tookWidth = 5
	// textLeast is the fewest columns what a row is about, or at, is worth.
	textLeast = 8
)

// runningCols are the columns the rows of what goes share: of the label, of what
// it is about and of what it is at, 0 for one there is no room for.
type runningCols struct{ label, about, at int }

// runningColsOf lays out rows in width. The label and the time stay, and what a
// row is at gives way before what it is about. An answer waited for is never
// cut: what the rows are about gives way to it down to textLeast columns, and
// where that is not enough the rows that wait leave the columns to the others
// (waitingRow).
func runningColsOf(rows []childEntry, labels []rowLabel, width int) runningCols {
	var c runningCols
	waits, about, at := 0, 0, 0
	for i, r := range rows {
		c.label = max(c.label, min(lipgloss.Width(labels[i].String()), labelMost))
		about = max(about, lipgloss.Width(r.about))
		if r.waits {
			waits = lipgloss.Width(r.state)
		} else {
			at = max(at, lipgloss.Width(r.state))
		}
	}
	room := max(width-markWidth-c.label-tookWidth-2, 0) // for "about  " and "  at"
	lay := func(at, least int) {
		most := max(room/3, room-about-4)
		if c.at = min(at, max(most, 0)); c.at < textLeast {
			c.at = 0
		}
		c.at = max(c.at, least)
		if c.about = room - 2; c.at > 0 {
			c.about -= c.at + 2
		}
		if c.about = min(c.about, about); c.about < textLeast && c.about < about {
			c.about = 0
		}
	}
	if lay(max(at, waits), waits); waits > 0 && (c.about == 0 && about > 0 || c.at+2 > room) {
		lay(at, 0)
	}
	return c
}

// runningRow is the row of what goes.
func runningRow(mark string, label rowLabel, c childEntry, cols runningCols, width int, now time.Time) string {
	took := ""
	if !c.started.IsZero() {
		took = briefly(max(now.Sub(c.started), 0))
	}
	took = strings.Repeat(" ", max(tookWidth-lipgloss.Width(took), 0)) + took
	if c.waits && lipgloss.Width(c.state) > cols.at {
		return waitingRow(mark, label, took+"  "+c.state, cols, width)
	}
	out := mark + padded(label.fit(cols.label), cols.label) + "  "
	if cols.about > 0 {
		out += padded(fitted(c.about, cols.about), cols.about) + "  "
	}
	out += took
	if cols.at > 0 {
		out += "  " + fitted(c.state, cols.at)
	}
	return truncate(strings.TrimRight(out, " "), width)
}

// waitingRow is the row of one that waits for an answer, where the columns have
// no room for its wait: the label, cut to keep the wait whole, and the wait.
func waitingRow(mark string, label rowLabel, wait string, cols runningCols, width int) string {
	n := min(cols.label, max(width-markWidth-2-lipgloss.Width(wait), textLeast))
	return truncate(mark+padded(label.fit(n), n)+"  "+wait, width)
}

// fitted is s cut to n columns, … standing for what was cut.
func fitted(s string, n int) string {
	if lipgloss.Width(s) <= n {
		return s
	}
	return truncate(s, max(n-1, 0)) + "…"
}

// padded is s filled to n columns.
func padded(s string, n int) string {
	return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
}

// briefly is how long something has gone, to the minute after the first, in
// tookWidth columns.
func briefly(d time.Duration) string {
	switch {
	case d < time.Minute:
		return itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return itoa(int(d.Minutes())) + "m"
	case d < 10*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d < 100*time.Hour:
		return itoa(int(d.Hours())) + "h"
	}
	return itoa(int(d.Hours()/24)) + "d"
}

// childRow is the row of a child that rests, cut to width: the label is cut to keep the
// state.
func childRow(mark string, label rowLabel, state string, width int) string {
	if state != "" {
		state = "   " + state
	}
	room := width - lipgloss.Width(mark) - lipgloss.Width(state)
	return truncate(mark+label.fit(max(room, 2))+state, width)
}
