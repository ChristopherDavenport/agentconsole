package tui

// Following an opened session, and the stack of views.
//
// A child or a peer the followed session links records into the same
// store as it runs, so following its record shows it live: items appear
// as each is recorded, not word by word. A view of another session is
// followed when the record can ([client.SessionFollower]); a branch of
// the followed session, and any session when the record cannot, stays a
// snapshot.
//
// A follow runs on a goroutine of its own, under a context of its own,
// into a view of its own, and offers the latest model in a slot of one,
// where a newer model replaces an unread one, so a burst of changes costs
// one redraw. A command waits on the slot, so nothing blocks Update.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// viewUpdate is what a follow offers: the latest model, when it has read
// one, and the error that ended it, when one did.
type viewUpdate struct {
	model view.Model
	ok    bool
	err   error
}

// follow is one followed session.
type follow struct {
	// gen tells the messages of this follow from an older one's.
	gen     int
	ctx     context.Context
	cancel  context.CancelFunc
	updates chan viewUpdate // one slot, one producer
}

// followMsg is the next update of the follow gen.
type followMsg struct {
	gen int
	u   viewUpdate
}

// startFollow follows sessionID until the returned follow is cancelled.
// It is called from Update: the record is read on the goroutine.
func (m *Model) startFollow(f client.SessionFollower, sessionID string) *follow {
	m.followGen++
	ctx, cancel := context.WithCancel(m.followCtx)
	fl := &follow{gen: m.followGen, ctx: ctx, cancel: cancel, updates: make(chan viewUpdate, 1)}
	m.follows.Add(1)
	opts := append(m.viewOptions(), view.WithClock(time.Now))
	go func() {
		defer m.follows.Done()
		fl.run(f, sessionID, opts)
	}()
	return fl
}

// run applies each change of the session to a view and offers its model.
// The change's session is valid only until the next step, so the model is
// taken before the iterator goes on.
func (fl *follow) run(f client.SessionFollower, sessionID string, opts []view.Option) {
	v := view.New(opts...)
	var last viewUpdate
	for ch, err := range f.FollowSession(fl.ctx, sessionID, "") {
		if err != nil {
			last.err = err
			break
		}
		v.Record(ch)
		last.model, last.ok = v.Model(), true
		fl.offer(last)
	}
	if fl.ctx.Err() != nil {
		return
	}
	if last.err == nil {
		last.err = errors.New("the record's follow ended")
	}
	fl.offer(last)
}

// offer puts u in the slot, over an unread update. It never blocks: the
// follow's goroutine is the slot's only producer.
func (fl *follow) offer(u viewUpdate) {
	select {
	case <-fl.updates:
	default:
	}
	fl.updates <- u
}

// wait is the command that waits for the follow's next update. It ends
// with no message once the follow is cancelled.
func (fl *follow) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case u := <-fl.updates:
			return followMsg{gen: fl.gen, u: u}
		case <-fl.ctx.Done():
			return nil
		}
	}
}

// stopFollow cancels the follow of the view that is shown, if one goes.
func (m *Model) stopFollow() {
	if m.follow != nil {
		m.follow.cancel()
		m.follow = nil
	}
}

// viewOptions are the options of the views the model builds itself.
func (m *Model) viewOptions() []view.Option {
	if m.showHidden {
		return []view.Option{view.WithHidden()}
	}
	return nil
}

// viewAt is [view.At] with the model's options.
func viewAt(s *agentsession.Session, leaf string, opts []view.Option) view.Model {
	v := view.New(opts...)
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: s})
	if leaf != "" {
		v.Record(agentsession.Change{Kind: agentsession.Head, Session: s, Leaf: leaf})
	}
	return v.Model()
}

// cancelOpening gives up the view being opened, and reports whether one
// was.
func (m *Model) cancelOpening() bool {
	if m.openingNote == "" {
		return false
	}
	if m.opening != nil {
		m.opening.cancel()
	}
	m.openSeq++
	m.endOpening()
	return true
}

// endOpening forgets the view being opened, and its note.
func (m *Model) endOpening() {
	if m.note == m.openingNote {
		m.note = ""
	}
	m.opening, m.openingNote = nil, ""
}

// followed applies an update of the current follow; one from an older
// follow is dropped.
func (m *Model) followed(msg followMsg) tea.Cmd {
	if m.follow == nil || msg.gen != m.follow.gen || m.frozen == nil {
		return nil
	}
	fl := m.follow
	m.frozen.apply(msg.u)
	var next tea.Cmd
	if msg.u.err == nil {
		next = fl.wait()
	} else {
		m.stopFollow()
	}
	m.keepCursor()
	if m.screen == screenChildren {
		m.syncChildren()
	}
	m.relayout()
	return tea.Batch(next, m.wantPane(), m.spin())
}

// apply takes what a follow offered. One that failed keeps what is shown
// and says why it stopped.
func (f *frozen) apply(u viewUpdate) {
	if u.ok {
		f.model = u.model
	}
	if u.err != nil {
		f.stopped = view.CleanLine(u.err.Error())
	}
}

// quietAfter is how long a run with no end entry may write nothing before
// it is no longer taken to go. A process that died leaves no end, and
// its run would read as running for good; a live one that writes nothing
// for this long is a call or a response far past what either takes. If
// entries land again, it goes again.
const quietAfter = 30 * time.Minute

// childState says what a session's last run is doing, by the record:
// nothing for no run, when it ended, how long it has run, or that no end
// is recorded and it has been quiet too long to be taken to go. going is
// true only for "running".
func childState(mod view.Model, now time.Time) (text string, going bool) {
	run := mod.Run
	switch {
	case run.Started.IsZero():
		return "", false
	case !run.Ended.IsZero():
		return "ended " + since(run.Ended, now), false
	}
	if quiet := now.Sub(mod.LastEntry); !mod.LastEntry.IsZero() && quiet > quietAfter {
		return "no end recorded, quiet " + roughly(quiet), false
	}
	return "running " + elapsed(now.Sub(run.Started)), true
}

// roughly is a long time to one unit, "3m" or "3h": how long something
// has been quiet.
func roughly(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(max(d, 0).Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

// followGoing is whether the view shown is followed and its run goes.
func (m *Model) followGoing() bool {
	if m.follow == nil || m.frozen == nil || m.frozen.stopped != "" {
		return false
	}
	_, going := childState(m.frozen.model, m.now())
	return going
}

// viewLevel is where the person was on one level: the view (nil for the
// live one), the cursor's row and the scroll.
type viewLevel struct {
	frozen *frozen
	cur    string
	off    int
	bottom bool
}

// place is where the person is now. Off the conversation it is where they
// were when they left it.
func (m *Model) place() viewLevel {
	l := viewLevel{frozen: m.frozen, cur: m.curEntry, off: m.convOff, bottom: m.convBottom}
	if m.drawn == screenConversation {
		l.off, l.bottom = m.vp.YOffset(), m.vp.AtBottom()
	}
	return l
}

// open shows a session or a branch from the tree, read only, in place of
// whatever stack of views there is: Esc goes back to the live session,
// where from says the person was. An empty leaf is the session's own
// head; mark, when the line holds it, is where the cursor starts, and
// when it does not the line is the one ending at mark, so a fork's origin
// opens on its own head with the fork point marked, or on the fork point
// when the origin has gone on elsewhere.
func (m *Model) open(title, sessionID, leaf, mark string, from viewLevel) tea.Cmd {
	return m.openView(title, sessionID, leaf, mark, from, false)
}

// openDeeper opens another session over what is shown, one level deeper:
// Esc goes back to it.
func (m *Model) openDeeper(title, sessionID string) tea.Cmd {
	return m.openView(title, sessionID, "", "", m.place(), true)
}

// openView reads or follows the session off the program's goroutine and
// answers with an [openMsg]. Another session is followed when the record
// can follow one, unless the line asked for ends at mark, off its head.
func (m *Model) openView(title, sessionID, leaf, mark string, from viewLevel, deeper bool) tea.Cmd {
	m.cancelOpening()
	m.openSeq++
	out := openMsg{seq: m.openSeq, from: from, deeper: deeper}
	rec, ctx, live := m.rec, m.ctx, m.view.Session
	var fl *follow
	if f, ok := rec.(client.SessionFollower); ok && leaf == "" && sessionID != "" && sessionID != live {
		fl = m.startFollow(f, sessionID)
	}
	m.opening, m.openingNote = fl, "opening "+view.CleanLine(title)+"…"
	m.setNote(m.openingNote)
	opts := m.viewOptions()
	fail := func(err error) tea.Msg {
		if fl != nil {
			fl.cancel()
		}
		out.err = fmt.Errorf("open %s: %w", title, err)
		return out
	}
	return func() tea.Msg {
		sel := ""
		if fl == nil || mark != "" {
			s, err := rec.Read(ctx, sessionID)
			if err != nil {
				return fail(err)
			}
			mod := viewAt(s, leaf, opts)
			atMark := false
			if mark != "" {
				if slices.Contains(selectable(mod, outlineState{all: true}), mark) {
					sel = mark
				} else if _, ok := s.Entry(mark); ok {
					mod = viewAt(s, mark, opts)
					sel, atMark = mark, true
				}
			}
			if fl == nil || atMark {
				if fl != nil {
					fl.cancel()
				}
				out.frozen = &frozen{title: title, session: s.ID(), model: mod, other: s.ID() != live, selected: sel}
				return out
			}
		}
		select {
		case u := <-fl.updates:
			if !u.ok {
				return fail(u.err)
			}
			out.frozen = &frozen{title: title, session: u.model.Session, other: true, followed: true, selected: sel}
			out.frozen.apply(u)
			out.follow = fl
			return out
		case <-fl.ctx.Done():
			return nil
		}
	}
}

// opened shows the view an [openMsg] brings. One that a later open, or a
// move to another level, has overtaken is dropped.
func (m *Model) opened(msg openMsg) tea.Cmd {
	if msg.seq != m.openSeq {
		if msg.follow != nil {
			msg.follow.cancel()
		}
		return nil
	}
	m.endOpening()
	if msg.err != nil {
		m.err = msg.err.Error()
		m.relayout()
		return m.wantPane()
	}
	m.stopFollow()
	if msg.deeper {
		m.back = append(m.back, msg.from)
	} else {
		base := msg.from
		if len(m.back) > 0 {
			base = m.back[0]
		}
		m.back = []viewLevel{base}
	}
	m.frozen, m.err, m.curEntry = msg.frozen, "", msg.frozen.selected
	m.panes = paneState{}
	var next tea.Cmd
	if m.follow = msg.follow; m.follow != nil {
		if m.frozen.stopped == "" {
			next = m.follow.wait()
		} else {
			m.stopFollow()
		}
	}
	// The selected row may be one a collapsed line draws: the cursor
	// goes to the stop that stands for it.
	m.keepCursor()
	m.reveal = m.curEntry != ""
	m.relayout()
	if m.curEntry == "" && m.screen == screenConversation {
		m.vp.GotoBottom() // where a session that runs grows
	}
	var list tea.Cmd
	if m.screen == screenChildren {
		list = m.openChildren() // the session shown has changed
	}
	return tea.Batch(next, list, m.wantPane(), m.spin())
}

// up goes back one level of views, to where the person was on it, and
// follows it again if it was followed.
func (m *Model) up() tea.Cmd {
	m.stopFollow()
	m.cancelOpening()
	m.openSeq++
	l := viewLevel{bottom: true}
	if n := len(m.back); n > 0 {
		l, m.back = m.back[n-1], m.back[:n-1]
	}
	m.frozen, m.curEntry, m.panes = l.frozen, l.cur, paneState{}
	var next tea.Cmd
	if f, ok := m.rec.(client.SessionFollower); ok && m.frozen != nil && m.frozen.followed {
		m.frozen.stopped = ""
		m.follow = m.startFollow(f, m.frozen.session)
		next = m.follow.wait()
	}
	m.keepCursor()
	m.relayout()
	if l.bottom {
		m.vp.GotoBottom()
	} else {
		m.vp.SetYOffset(l.off)
	}
	return tea.Batch(next, m.wantPane(), m.spin())
}

// dropViews leaves every view for the live one.
func (m *Model) dropViews() {
	m.stopFollow()
	m.cancelOpening()
	m.openSeq++
	m.frozen, m.back = nil, nil
}
