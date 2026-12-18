package tui

// The usage of the tree: the status line's tokens and cost are the
// session's and those of every session it controls, its sub-agents, forks
// and peers, and theirs in turn.
//
// A child is a session of its own, found by the link entries of the one
// that made it. The feed here follows every child of the session shown,
// and every child of those, from the start of the program, apart from the
// list of children's (children.go), which follows what it shows for as
// long as it is open and keeps run state only. Each follow keeps what the
// totals need of its session: the model calls of its own line, a fork's
// inherited prefix left out, and the links to its children. It is a view
// ([view.View]) fed the follow's changes, as a followed view's is
// (follow.go), and its model is taken only after an entry that can change
// the calls, the links or the run: the view keeps the path and the
// links, which the follow could not read the same way off the session
// without repeating its rules (the line's end, a fork's prefix, which
// links count).
//
// What the follows learn waits, a session's latest figures over its
// earlier ones, and one command takes the burst to the program as one
// message. The model keeps the calls of each session and sums them; it
// never touches a follow's view. A record that cannot follow is read
// once instead, in a command, each time the set of children changes and
// when the shown session's run ends.
//
// At most treeFollows sessions are followed at once. When a new one needs
// a place, the least recently changed whose last run has ended gives its
// up: its last figures stay in the totals, and it is followed again only
// if a newer link names it. A session that cannot be read, or has no
// session here (a remote peer), adds nothing and says nothing.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// treeFollows is how many sessions of the tree are followed at once.
const treeFollows = 64

// treeFacts is what is kept of one session of the tree.
type treeFacts struct {
	// calls are the model calls of the session's own line.
	calls []view.ModelCall
	// kids are the children its links name.
	kids []childLink
	// ended is whether its last run has ended, or it has none.
	ended bool
	// stopped is set when its follow ended: what was read stays.
	stopped bool
}

// treeOf is what a session's model gives the totals.
func treeOf(mod view.Model) treeFacts {
	kids, _ := childLinks(view.Model{Links: mod.Links})
	return treeFacts{
		calls: mod.Calls,
		kids:  kids,
		ended: mod.Run.Started.IsZero() || !mod.Run.Ended.IsZero(),
	}
}

// treeMsg is what was learned of the tree. read says it is the answer of
// a read of the sessions, from a record that cannot follow.
type treeMsg struct {
	facts map[string]treeFacts
	read  bool
}

// treeFeed is the follows of the tree: what they learn waits in pending,
// and signal says there is something.
type treeFeed struct {
	ctx    context.Context
	loads  chan struct{} // held while a follow reads its first snapshot
	signal chan struct{} // one slot
	retry  time.Duration
	// loadFor bounds how long a load is held.
	loadFor time.Duration

	mu      sync.Mutex
	pending map[string]treeFacts
}

func (t *treeFeed) put(id string, f treeFacts) {
	t.mu.Lock()
	t.pending[id] = f
	t.mu.Unlock()
	select {
	case t.signal <- struct{}{}:
	default:
	}
}

// wait is the command that waits for what the follows learned since it
// was last asked. It ends with no message at the program's end.
func (t *treeFeed) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.signal:
		case <-t.ctx.Done():
			return nil
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		out := treeMsg{facts: t.pending}
		t.pending = map[string]treeFacts{}
		return out
	}
}

// relevant says whether a change can alter a session's calls, links or
// run, so that its model is taken.
func relevant(ch agentsession.Change) bool {
	if ch.Kind != agentsession.Appended {
		return true
	}
	switch ch.Entry.(type) {
	case *agentsession.ResponseEntry, *agentsession.CompactionEntry, *agentsession.BranchSummaryEntry,
		*agentsession.CustomEntry, *agentsession.ConfigEntry, *agentsession.LinkEntry, *agentsession.RunEntry:
		return true
	}
	return false
}

// follow follows one session of the tree until ctx ends. A local session
// that is not there yet is tried again; one that cannot be read adds
// nothing; one that ends after it read leaves what was read, stopped.
func (t *treeFeed) follow(ctx context.Context, f client.SessionFollower, id string, local bool) {
	for {
		select {
		case t.loads <- struct{}{}:
		case <-ctx.Done():
			return
		}
		loaded := sync.OnceFunc(func() { <-t.loads })
		timer := time.AfterFunc(t.loadFor, loaded)
		v := view.New()
		var facts treeFacts
		var failed error
		read := false
		for ch, err := range f.FollowSession(ctx, id, "") {
			if err != nil {
				failed = err
				break
			}
			timer.Stop()
			loaded()
			v.Record(ch)
			if !relevant(ch) && read {
				continue
			}
			facts, read = treeOf(v.Model()), true
			t.put(id, facts)
		}
		timer.Stop()
		loaded()
		if ctx.Err() != nil {
			return
		}
		if read {
			facts.stopped = true
			t.put(id, facts)
			return
		}
		if local && errors.Is(failed, agentsession.ErrNoSession) {
			select {
			case <-time.After(t.retry):
				continue
			case <-ctx.Done():
				return
			}
		}
		t.put(id, treeFacts{ended: true, stopped: true})
		return
	}
}

// treeState is the model's part of the tree: the figures of each session
// and the follows that bring them.
type treeState struct {
	feed    *treeFeed
	facts   map[string]treeFacts
	changed map[string]time.Time
	follows map[string]context.CancelFunc
	// seen is when each session was last linked as of the last look: one
	// given up is not taken back until a newer link names it.
	seen map[string]time.Time
	// reach are the sessions that count, as of the last sum, and calls,
	// usage and price what they add up to, kept for the status line.
	reach []string
	calls []view.ModelCall
	usage openresponses.Usage
	price view.PriceSummary
	dirty bool
	// reading is set while a read of the sessions goes, and endKey and
	// readFor are the end of the shown session's run and the sessions it
	// was last started for.
	reading bool
	endKey  string
	readFor []string
}

// treeReach are the children of the session shown and theirs, each
// session once, in the order the links are met: breadth first.
func (m *Model) treeReach() []childLink {
	seen := map[string]bool{m.view.Session: true}
	queue, _ := childLinks(m.view)
	var out []childLink
	for i := 0; i < len(queue); i++ {
		l := queue[i]
		if seen[l.Session] {
			continue
		}
		seen[l.Session] = true
		out = append(out, l)
		queue = append(queue, m.tree.facts[l.Session].kids...)
	}
	return out
}

// syncTree starts what the tree needs, as far as the bound allows, and
// takes up the totals again when the children changed. It runs on the
// program's goroutine.
func (m *Model) syncTree() tea.Cmd {
	t := &m.tree
	if t.facts == nil {
		t.facts, t.changed = map[string]treeFacts{}, map[string]time.Time{}
		t.follows, t.seen = map[string]context.CancelFunc{}, map[string]time.Time{}
	}
	reach := m.treeReach()
	ids := make([]string, len(reach))
	for i, l := range reach {
		ids[i] = l.Session
	}
	if t.dirty || !slices.Equal(ids, t.reach) {
		t.reach, t.dirty = ids, false
		m.sumTree()
	}
	f, ok := m.rec.(client.SessionFollower)
	if !ok {
		return m.readTree(reach)
	}
	var cmd tea.Cmd
	if t.feed == nil {
		t.feed = &treeFeed{ctx: m.followCtx, retry: m.childEvery, loadFor: m.childLoad,
			loads: make(chan struct{}, childLoads), signal: make(chan struct{}, 1), pending: map[string]treeFacts{}}
		cmd = t.feed.wait()
	}
	// Newest first, so a burst past the bound keeps the newest.
	byNew := slices.Clone(reach)
	slices.SortStableFunc(byNew, func(a, b childLink) int { return b.linked.Compare(a.linked) })
	for _, l := range byNew {
		id := l.Session
		if seen, ok := t.seen[id]; ok && !l.linked.After(seen) {
			continue
		}
		if _, ok := t.follows[id]; !ok {
			if len(t.follows) >= treeFollows && !m.dropTree() {
				continue
			}
			ctx, cancel := context.WithCancel(m.followCtx)
			t.follows[id] = cancel
			local := l.URL == ""
			m.follows.Add(1)
			feed := t.feed
			go func() {
				defer m.follows.Done()
				feed.follow(ctx, f, id, local)
			}()
		}
		t.seen[id] = l.linked
	}
	return cmd
}

// dropTree stops the follow of the least recently changed session whose
// last run has ended, and reports whether there was one. Its figures
// stay.
func (m *Model) dropTree() bool {
	t := &m.tree
	drop, at := "", time.Time{}
	for id := range t.follows {
		f, ok := t.facts[id]
		if !ok || !(f.ended || f.stopped) {
			continue
		}
		if when := t.changed[id]; drop == "" || when.Before(at) {
			drop, at = id, when
		}
	}
	if drop == "" {
		return false
	}
	t.follows[drop]()
	delete(t.follows, drop)
	return true
}

// readTree reads the tree once, off the program's goroutine, when a
// session of it has not been read or the shown session's run ended since:
// what a record that cannot follow gives.
func (m *Model) readTree(reach []childLink) tea.Cmd {
	t := &m.tree
	end := m.view.Run.ID + "/" + strconv.FormatInt(m.view.Run.Ended.UnixNano(), 10)
	// The sessions the last read was started for, not those it read: one
	// past the bound is never read, and must not start a read each time.
	ids := make([]string, len(reach))
	for i, l := range reach {
		ids[i] = l.Session
	}
	if t.reading || (end == t.endKey && slices.Equal(ids, t.readFor)) {
		return nil
	}
	t.reading, t.endKey, t.readFor = true, end, ids
	rec, ctx := m.rec, m.followCtx
	roots, _ := childLinks(m.view)
	self := m.view.Session
	return func() tea.Msg {
		out := treeMsg{facts: map[string]treeFacts{}, read: true}
		seen := map[string]bool{self: true}
		for len(roots) > 0 && len(out.facts) < treeFollows {
			l := roots[0]
			roots = roots[1:]
			if seen[l.Session] {
				continue
			}
			seen[l.Session] = true
			s, err := rec.Read(ctx, l.Session)
			if err != nil {
				out.facts[l.Session] = treeFacts{ended: true, stopped: true}
				continue
			}
			v := view.New()
			v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: s})
			f := treeOf(v.Model())
			f.stopped = true
			out.facts[l.Session] = f
			roots = append(roots, f.kids...)
		}
		return out
	}
}

// treeLearned takes what was learned of the tree and goes on waiting.
func (m *Model) treeLearned(msg treeMsg) tea.Cmd {
	t := &m.tree
	if t.facts == nil {
		return nil
	}
	now := m.now()
	for id, f := range msg.facts {
		t.facts[id], t.changed[id] = f, now
	}
	t.dirty = true
	var cmd tea.Cmd
	if msg.read {
		t.reading = false
	} else if t.feed != nil {
		cmd = t.feed.wait()
	}
	next := m.syncTree()
	m.relayout()
	return tea.Batch(cmd, next)
}

// sumTree adds up the calls of the tree's sessions, each once.
func (m *Model) sumTree() {
	t := &m.tree
	t.calls = nil
	for _, id := range t.reach {
		t.calls = append(t.calls, t.facts[id].calls...)
	}
	t.usage, _ = view.Sum(t.calls)
	t.price = view.Price(t.calls, m.cost)
}

// plus is a and b added, as [view.Sum] adds.
func plus(a, b openresponses.Usage) openresponses.Usage {
	a.InputTokens += b.InputTokens
	a.OutputTokens += b.OutputTokens
	a.TotalTokens += b.TotalTokens
	a.InputTokensDetails.CachedTokens += b.InputTokensDetails.CachedTokens
	a.OutputTokensDetails.ReasoningTokens += b.OutputTokensDetails.ReasoningTokens
	return a
}

// plusPrice is two priced sets of calls as one.
func plusPrice(a, b view.PriceSummary) view.PriceSummary {
	out := view.PriceSummary{Priced: a.Priced && b.Priced}
	if out.Priced {
		out.Total = a.Total + b.Total
		return out
	}
	out.Unpriced = slices.Compact(slices.Sorted(slices.Values(slices.Concat(a.Unpriced, b.Unpriced))))
	return out
}

// treeTotals are what the tree's sessions under the one shown add to the
// status line.
type treeTotals struct {
	usage openresponses.Usage
	price view.PriceSummary
	// has is set when some session under the one shown has made a call.
	has bool
}

// totals are the figures of the sessions under the one shown.
func (m *Model) totals() treeTotals {
	t := &m.tree
	if len(t.calls) == 0 {
		return treeTotals{}
	}
	return treeTotals{usage: t.usage, price: t.price, has: true}
}
