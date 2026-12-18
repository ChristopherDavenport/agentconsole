package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/inspect"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The viewing state: which screen, which pane under the conversation, and
// whether what is shown is the live session or a read-only look at
// another branch or session.
//
// # Viewing is local, continuing moves the head
//
// Opening a branch in the tree changes only what this client shows: it
// reads the session, renders the line ending at the branch's tip
// ([view.At]) and holds that as a frozen view beside the live one. The
// agent's head does not move, the feed keeps running, and Esc returns to
// the live view. The head moves on an explicit action, "continue from
// here" (c on a branch in the tree or a frozen view, ctrl+b on the
// selected row), which sends a [client.ContinueFrom] intent; the next
// prompt then continues from that entry, and the live view follows the
// head, since the follower reports it.

type screen int

const (
	screenConversation screen = iota
	screenTree
	screenKeys     // the list of keys (keys.go)
	screenChildren // the peers and sub-agents (children.go)
)

type pane int

const (
	paneNone pane = iota
	paneDetail
	paneSession
)

// frozen is a read-only view of a line the agent is not on: another
// branch of the session, or another session (the origin of a fork, a
// subsession, a successor).
type frozen struct {
	title   string
	session string
	model   view.Model
	// other is set when it is not the followed session.
	other bool
	// followed is set when the view follows the session's record
	// (follow.go), and stopped says why it no longer does.
	followed bool
	stopped  string
	// select is the row the view opens with the cursor on: the entry a
	// fork was made at, in its origin.
	selected string
}

// shown is the model the conversation renders: the frozen view, or the
// live one.
func (m *Model) shown() view.Model {
	if m.frozen != nil {
		return m.frozen.model
	}
	return m.view
}

// selectable are the entries of the shown rows a cursor can rest on, in
// order: the committed rows that render, the turns' headers and the
// quiet runs' lines. A collapsed quiet run is one stop,
// `quiet:<entry>`, and a folded turn or run of turns is its header.
func selectable(m view.Model, gp outlineState) []string {
	var out []string
	for _, it := range layout(m, gp) {
		if it.stop != "" {
			out = append(out, it.stop)
		}
	}
	return out
}

// stopItem is the drawn line a stop stands for: a header or a quiet
// run's line, and whether the stop is one.
func (m *Model) stopItem(stop string) (item, bool) {
	for _, it := range layout(m.shown(), m.outlineState()) {
		if it.stop == stop && it.kind != itemRow {
			return it, true
		}
	}
	return item{}, false
}

// toggleLine folds, unfolds, expands or collapses what a stop stands
// for, and reports whether it stands for something that does.
func (m *Model) toggleLine(stop string) bool {
	it, ok := m.stopItem(stop)
	if !ok {
		return false
	}
	switch it.kind {
	case itemTurn:
		m.toggleTurn(it.resp)
		return true
	case itemQuiet:
		m.toggleQuiet(it)
	}
	m.reveal = true
	m.relayout()
	return true
}

// toggleQuiet expands a quiet run, or collapses it: a run is open when any
// of its calls is in the set, so one that grows at its front (a call
// earlier in the response ends and joins it) stays as the person left it,
// and collapsing takes them all out.
func (m *Model) toggleQuiet(it item) {
	sh := m.shown()
	if it.open {
		for _, i := range it.quiet.Calls {
			delete(m.quietOpen, sh.Rows[i].EntryID)
		}
		return
	}
	m.quietOpen[quietKey(sh, it.quiet)] = true
}

// flip toggles key in set.
func flip(set map[string]bool, key string) {
	if set[key] {
		delete(set, key)
	} else {
		set[key] = true
	}
}

// toggleTurn folds the turn of response resp to its header, or unfolds it.
// A turn with something live or waiting is never folded, and the press
// says so, whether or not a fold was stored: the stored choice is kept, so
// the turn folds when it settles, which is what the person asked for.
func (m *Model) toggleTurn(resp string) {
	sh, gp := m.shown(), m.outlineState()
	for _, it := range layout(sh, gp) {
		if it.kind == itemTurn && it.resp == resp && it.ti != nil && it.ti.busy {
			m.setNote("this turn is still going")
			return
		}
	}
	flip(m.turnsFolded, resp)
	m.reveal = true
	m.relayout()
}

// cursorEntry is the entry of the row the cursor stands for: its own, or
// for a turn's header the turn's first committed row.
func (m *Model) cursorEntry() string {
	resp, ok := strings.CutPrefix(m.curEntry, turnStop)
	if e, isQuiet := strings.CutPrefix(m.curEntry, quietStop); isQuiet {
		return e
	}
	if !ok {
		return m.curEntry
	}
	for _, row := range m.shown().Rows {
		if row.ResponseID == resp && row.EntryID != "" {
			return row.EntryID
		}
	}
	return ""
}

// outlineState is how the conversation draws the outline now: what the
// person expanded and folded, and the embedder's summarizers.
func (m *Model) outlineState() outlineState {
	return outlineState{quiet: m.quietOpen, folded: m.turnsFolded, sums: m.sums, loud: loudOf(m.tools), noPrompt: m.noPrompt}
}

// moveCursor moves the row cursor by delta, starting from the last row
// when it is not set, and opens the detail pane's data for it.
func (m *Model) moveCursor(delta int) tea.Cmd {
	ids := selectable(m.shown(), m.outlineState())
	if len(ids) == 0 {
		return nil
	}
	at := len(ids) // none: one past the end, so up lands on the last
	if m.curEntry != "" {
		for i, id := range ids {
			if id == m.curEntry {
				at = i
			}
		}
	} else if delta > 0 {
		return nil
	}
	at = min(max(at+delta, 0), len(ids)-1)
	m.curEntry = ids[at]
	m.reveal = true
	m.relayout()
	return m.wantPane()
}

// toggle is ctrl+r or ctrl+o, the switch set in sw: on the selected row
// alone when one is, otherwise on every row, which also drops the rows'
// own flips of it.
func (m *Model) toggle(sw opts) {
	if m.screen == screenConversation && m.curEntry != "" {
		if _, ok := m.stopItem(m.curEntry); ok {
			if sw.output {
				m.toggleLine(m.curEntry)
			}
			return
		}
		m.flipRow(m.curEntry, sw)
		return
	}
	m.o = m.o.flipped(sw)
	for id, f := range m.flips {
		f = opts{reasoning: f.reasoning && !sw.reasoning, output: f.output && !sw.output, sent: f.sent && !sw.sent}
		if f == (opts{}) {
			delete(m.flips, id)
		} else {
			m.flips[id] = f
		}
	}
	m.relayout()
}

// flipRow shows the entry's row with the switches in sw the other way
// round, keeping it in view.
func (m *Model) flipRow(entry string, sw opts) {
	f := m.flips[entry].flipped(sw)
	if f == (opts{}) {
		delete(m.flips, entry)
	} else {
		m.flips[entry] = f
	}
	m.reveal = true
	m.relayout()
}

// click is a left click on screen cell (x, y), on what the last frame
// showed there. On the input it leaves the rows for the input, as Esc
// does, and puts the input's cursor where the click was (input.go). On a
// row of the conversation it selects the row, as ctrl+p and ctrl+n
// would; on the row already selected it expands or collapses it: the
// reasoning of a reasoning row, the arguments and output of any other.
// On an item of the tree it selects the item, as up and down would; on
// the item already selected it opens it, as Enter does.
func (m *Model) click(x, y int) tea.Cmd {
	if m.inputY >= 0 && y >= m.inputY && y < m.inputY+m.in.Height() {
		m.clickInput(x, y-m.inputY)
		return nil
	}
	// The viewport starts on row vpTop: under the status line on top,
	// the first row with the line at the bottom.
	top := m.vpTop()
	if y < top || y >= top+m.vp.Height() {
		return nil
	}
	line := m.vp.YOffset() + y - top
	switch m.screen {
	case screenTree:
		return m.clickTree(line)
	case screenConversation:
		return m.clickRow(line)
	case screenChildren:
		return m.clickChild(line)
	}
	return nil
}

// clickRow is a click on line of the conversation's content.
func (m *Model) clickRow(line int) tea.Cmd {
	for _, sp := range m.spans {
		if sp.entry == "" || line < sp.start || line >= sp.start+sp.height {
			continue
		}
		if sp.entry != m.curEntry {
			m.curEntry = sp.entry
			m.reveal = true
			m.relayout()
			return m.wantPane()
		}
		if m.toggleLine(sp.entry) {
			return nil
		}
		sw := opts{output: true}
		for _, row := range m.shown().Rows {
			if _, ok := row.Item.(*openresponses.ReasoningItem); ok && row.EntryID == sp.entry {
				sw = opts{reasoning: true}
			}
		}
		m.flipRow(sp.entry, sw)
		return nil
	}
	return nil
}

// clickTree is a click on line of the tree's content.
func (m *Model) clickTree(line int) tea.Cmd {
	for i, l := range m.treeLines {
		if l != line {
			continue
		}
		if i != m.treeCur {
			m.treeCur = i
			m.relayout()
			return nil
		}
		return m.openTreeItem()
	}
	return nil
}

// keepCursor keeps the cursor on a stop of the drawn view: the one it is
// on, or when that is not drawn any more (a row or a line a collapsed line
// or a folded turn took in, or one that went into a run), the nearest line
// that stands for it. It drops a cursor that nothing stands for.
func (m *Model) keepCursor() {
	if m.curEntry == "" {
		return
	}
	sh := m.shown()
	stops := selectable(sh, m.outlineState())
	if slices.Contains(stops, m.curEntry) {
		return
	}
	for _, c := range coverers(sh, loudOf(m.tools))[m.curEntry] {
		if slices.Contains(stops, c) {
			m.curEntry = c
			return
		}
	}
	m.curEntry = ""
	if m.pane == paneDetail {
		m.pane = paneNone
	}
}

// coverers are the stops that stand for a row or a line when it is not
// drawn, by its entry or its stop, the nearest first: a row's quiet run,
// then its header; a quiet run's line stands in its header; the header of
// a turn that joined a run of turns in the run's.
func coverers(m view.Model, loud func(view.Call) bool) map[string][]string {
	out := map[string][]string{}
	for _, b := range view.Outline(m, view.WithLoud(loud)) {
		var parents []string
		if first, _ := turnsOf(b); first > 0 {
			parents = append(parents, turnStop+b.ResponseID)
		}
		for _, t := range b.Turns {
			if t.ResponseID != b.ResponseID {
				out[turnStop+t.ResponseID] = parents
			}
		}
		for _, it := range b.Items {
			var cs []string
			if it.Quiet != nil {
				q := quietStop + quietKey(m, it.Quiet)
				out[q] = parents
				cs = append(cs, q)
			}
			cs = append(cs, parents...)
			for _, i := range it.Rows() {
				if id := m.Rows[i].EntryID; id != "" {
					out[id] = cs
				}
			}
		}
	}
	return out
}

// paneState is what the pane under the conversation holds.
type paneState struct {
	// want is the key of what the pane should show; have the key of what
	// lines is. A pane whose have differs is loading.
	want, have string
	lines      []string
	err        string
	seq        int
}

// paneMsg is a computed pane.
type paneMsg struct {
	key   string
	seq   int
	lines []string
	err   error
}

// paneKey identifies what a pane shows. The detail of an entry is
// recomputed when the entry changes, or while the call it shows is still
// moving; the session pane when the line or the session's size does.
func (m *Model) paneKey() string {
	sh := m.shown()
	switch m.pane {
	case paneDetail:
		entry := m.cursorEntry()
		if entry == "" {
			return ""
		}
		// A followed child that runs moves its tail with every entry:
		// the detail waits for its row's call to move, or the run's end.
		tail, child := sh.Tail, m.followGoing()
		if child {
			tail = "going"
		}
		key := sh.Session + "|" + tail + "|" + entry
		for _, row := range sh.Rows {
			if row.EntryID != entry || row.Call == nil {
				continue
			}
			if !row.Call.Committed && !child {
				key += fmt.Sprintf("|%d", sh.Entries)
			}
			if child {
				key += fmt.Sprintf("|%v", row.Call.State)
			}
		}
		return key
	case paneSession:
		// While a run goes the pane would be recomputed for every entry;
		// it waits for the run, and the model's own status shows progress.
		size := sh.Entries
		if (m.frozen == nil && m.running() || m.followGoing()) && m.panes.have != "" {
			size = -1
		}
		return fmt.Sprintf("session|%s|%s|%d", sh.Session, sh.Tail, size)
	}
	return ""
}

// wantPane asks for the pane's data if what it shows is not what it
// should: the command computes it off the program's goroutine.
func (m *Model) wantPane() tea.Cmd {
	key := m.paneKey()
	if key == "" || m.pane == paneNone {
		m.panes.want = ""
		return nil
	}
	if key == m.panes.want {
		return nil
	}
	if strings.HasSuffix(key, "|-1") {
		return nil // a run goes: keep what is shown
	}
	m.panes.want = key
	m.panes.seq++
	seq, sh, entry, pn, ctx, insp := m.panes.seq, m.shown(), m.cursorEntry(), m.pane, m.ctx, m.insp
	return func() tea.Msg {
		var lines []string
		var err error
		switch pn {
		case paneDetail:
			var e inspect.Entry
			if e, err = insp.Entry(ctx, sh.Session, sh.Tail, entry, sh.Entries); err == nil {
				lines = e.Lines()
			}
		case paneSession:
			var s inspect.Session
			if s, err = insp.Session(ctx, sh.Session, sh.Tail, sh.Entries); err == nil {
				lines = s.Lines()
			}
		}
		return paneMsg{key: key, seq: seq, lines: lines, err: err}
	}
}

// cyclePane is Tab: no pane, the detail of the selected row, the session
// summary, and round again.
func (m *Model) cyclePane() tea.Cmd {
	switch m.pane {
	case paneNone:
		m.pane = paneDetail
		if m.curEntry == "" {
			if ids := selectable(m.shown(), m.outlineState()); len(ids) > 0 {
				m.curEntry = ids[len(ids)-1]
				m.reveal = true
			}
		}
	case paneDetail:
		m.pane = paneSession
	default:
		m.pane = paneNone
	}
	m.panes.want, m.panes.have, m.panes.lines, m.panes.err = "", "", nil, ""
	m.relayout()
	return m.wantPane()
}

// paneLines is what the pane shows now, clipped to the room it has.
func (m *Model) paneLines() []string {
	if m.pane == paneNone || !m.ready {
		return nil
	}
	title := "record detail"
	hint := "tab: session, ctrl+p/ctrl+n: row, esc: close"
	if m.pane == paneSession {
		title, hint = "session", "tab: close"
	}
	var body []string
	switch {
	case m.panes.err != "":
		body = []string{errStyle.Render(m.panes.err)}
	case m.pane == paneDetail && m.curEntry == "":
		body = []string{dimStyle.Render("no row selected: ctrl+p selects one")}
	case m.panes.have == "" || m.panes.have != m.panes.want:
		body = []string{dimStyle.Render("loading...")}
	default:
		body = m.panes.lines
	}
	room := max(m.height/2-2, 3)
	if len(body) > room {
		more := len(body) - (room - 1)
		body = append(append([]string(nil), body[:room-1]...), dimStyle.Render(fmt.Sprintf("... %d more lines", more)))
	}
	out := []string{dimStyle.Render("── " + title + " (" + hint + ") ──")}
	for _, l := range body {
		out = append(out, truncate(l, m.width))
	}
	return out
}

// openMsg is a read-only view that is ready, or why it is not.
type openMsg struct {
	frozen *frozen
	err    error
	// seq is the open's number: one overtaken is dropped.
	seq int
	// from is where the person was when it was asked for, and deeper
	// that it opens over that view rather than in place of the stack.
	from   viewLevel
	deeper bool
	// follow is the follow the view goes on with, nil for a snapshot.
	follow *follow
}

// continueMsg says ContinueFrom returned.
type continueMsg struct {
	entry string
	err   error
}

// continueFrom moves the agent's head to the entry.
func (m *Model) continueFrom(entry string) tea.Cmd {
	if entry == "" {
		return nil
	}
	if m.running() {
		m.err = "cannot move the head while a run goes"
		m.relayout()
		return nil
	}
	if m.frozen != nil && m.frozen.other {
		m.err = "this is another session: it can be read here, and resumed with --session"
		m.relayout()
		return nil
	}
	act, ctx := m.act, m.ctx
	m.moving = true // the head moves under the writer: no prompt meanwhile
	return func() tea.Msg {
		if !m.inflight.begin() {
			return nil
		}
		defer m.inflight.end()
		return continueMsg{entry: entry, err: act(ctx, client.ContinueFrom{EntryID: entry})}
	}
}

// treeItem is one line of the tree screen.
type treeItem struct {
	text string
	// group heads the items after the branches: "" for a branch.
	group string
	// leaf is the branch tip, for a branch; session and at for a session
	// the line opens.
	leaf    string
	session string
	at      string
	title   string
	branch  bool
	// closed is set for a link that names no session, a callee that
	// published none: it opens nothing, and this says so.
	closed string
}

// treeItems lists what the tree shows, from the live view: the branches
// first, then where the session came from and the sessions it linked.
func (m *Model) treeItems() []treeItem {
	var out []treeItem
	for _, b := range m.view.Branches {
		when := ""
		if !b.Time.IsZero() {
			when = b.Time.Local().Format("15:04:05") + " "
		}
		mark := "  "
		if b.Current {
			mark = "* "
		}
		run := ""
		if b.RunID != "" {
			run = "  run " + shortID(b.RunID)
		}
		switch {
		case b.Open == 1:
			run += "  1 call waiting"
		case b.Open > 1:
			run += "  " + itoa(b.Open) + " calls waiting"
		}
		out = append(out, treeItem{
			text:   mark + when + b.Label + run,
			leaf:   b.Leaf,
			title:  "branch " + shortID(b.Leaf),
			branch: true,
		})
	}
	if o := m.view.Origin; o.ParentSession != "" {
		text := "  origin: session " + shortID(o.ParentSession)
		if o.Base != "" {
			text += " (forked at entry " + shortID(o.Base) + ")"
		} else {
			text += " (parent)"
		}
		out = append(out, treeItem{group: "other sessions", text: text, session: o.ParentSession, at: o.Base, title: "origin " + shortID(o.ParentSession)})
	}
	linked := map[string]bool{}
	for _, l := range m.view.Links {
		linked[l.Session] = true
	}
	if m.forksOf == m.view.Session {
		for _, f := range m.forks {
			if linked[f.session] {
				continue
			}
			// A fork is a conversation of its own: it opens read only,
			// and is never continued from here.
			out = append(out, treeItem{group: "sessions made from this one", text: "  session " + f.session + " (made at entry " + shortID(f.base) + ")",
				session: f.session, title: "fork " + shortID(f.session)})
		}
	}
	for _, l := range m.view.Links {
		name := cmp.Or(shortID(l.Session), "no session")
		var text string
		switch l.Rel {
		case agentsession.RelSubsession, agentsession.RelPeer:
			text = "  " + calleeText(l, m.hostLabel(l))
		case agentsession.RelContinuedIn:
			text = "  continued in: " + name
		case agentsession.RelForkOf:
			text = "  fork: " + name
		default:
			text = "  " + l.Rel + ": " + name
		}
		it := treeItem{group: "other sessions", text: text, session: l.Session, title: l.Rel + " " + name}
		if l.Rel == agentsession.RelSubsession || l.Rel == agentsession.RelPeer {
			if s := m.hostLabel(l); s != "" {
				it.title = s
			}
		}
		switch {
		case l.URL != "":
			if m.hostLabel(l) == "" {
				it.title = l.Rel + " at " + l.URL
			}
			if l.Session == "" {
				it.closed = "the " + l.Rel + " at " + l.URL + " published no session to open"
			}
		case l.Session == "":
			it.closed = "this " + l.Rel + " link names no session to open"
		}
		out = append(out, it)
	}
	return out
}

// calleeText describes a subsession or a peer: a subsession is work the
// call started and ends when it gives up, a peer's work outlives the
// call. One in another system says where it is and its task. A cancel
// the caller sent is said as sent, since it did not wait to learn
// whether the work stopped. name is the host's name for the callee, ""
// for none.
func calleeText(l view.Link, name string) string {
	kind := "subsession"
	if l.Rel == agentsession.RelPeer {
		kind = "peer"
	}
	var text string
	if l.URL == "" && name != "" {
		text = kind + ": " + name + " (" + cmp.Or(shortID(l.Session), "no session") + ")"
	} else if l.URL == "" {
		text = kind + ": " + cmp.Or(shortID(l.Session), "no session")
		if l.CallID != "" {
			text += " (call " + l.CallID + ")"
		}
	} else {
		if name != "" {
			kind += ": " + name
		}
		text = kind + " at " + l.URL + ": no task"
		if l.Task != "" {
			text = kind + " at " + l.URL + ": task " + l.Task
		}
		if l.CallID != "" {
			text += " (call " + l.CallID + ")"
		}
		if l.Session != "" {
			text += ", session " + shortID(l.Session)
		} else {
			text += ", no session to open"
		}
	}
	if l.CancelSent {
		text += ", cancel sent"
	}
	return text
}

// shortID is an ID cut to eight runes for a line, cleaned to one line
// (view.CleanLine): an ID on the record is whatever the writer wrote. It
// is cut between runes, never inside one, so no stray byte of a rune
// reaches the terminal.
func shortID(id string) string {
	id = view.CleanLine(strings.TrimPrefix(id, "sha256:"))
	if r := []rune(id); len(r) > 8 {
		return string(r[:8])
	}
	return id
}

// renderTree renders the tree screen, the line the cursor is on and the
// line each item is on, for a click to find.
func (m *Model) renderTree() (string, int, []int) {
	items := m.treeItems()
	var b strings.Builder
	b.WriteString(dimStyle.Render("branches of session "+shortID(m.view.Session)+" (* is where the agent's head is)") + "\n")
	line := 0
	group := ""
	rows := 1
	lines := make([]int, 0, len(items))
	for i, it := range items {
		if it.group != group {
			group = it.group
			b.WriteString("\n" + dimStyle.Render(group) + "\n")
			rows += 2
		}
		cur := "  "
		if i == m.treeCur {
			cur = "▶ "
			line = rows
		}
		// A branch's label, a peer's address and task are the record's.
		b.WriteString(cur + view.CleanLine(it.text) + "\n")
		lines = append(lines, rows)
		rows++
	}
	if len(items) == 0 {
		b.WriteString("  no branches yet\n")
	}
	return strings.TrimRight(b.String(), "\n"), line, lines
}

// treeKey handles a key on the tree screen.
func (m *Model) treeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	items := m.treeItems()
	switch msg.String() {
	case "up", "k":
		m.treeCur = max(m.treeCur-1, 0)
	case "down", "j":
		m.treeCur = min(m.treeCur+1, max(len(items)-1, 0))
	case "esc", "ctrl+t", "q":
		m.screen = screenConversation
	case "enter":
		return m, m.openTreeItem()
	case "c":
		if m.treeCur >= len(items) || !items[m.treeCur].branch {
			return m, nil
		}
		return m, m.continueFrom(items[m.treeCur].leaf)
	}
	m.relayout()
	return m, nil
}

// openTreeItem is Enter on the tree, or a click on the item selected:
// the head's own branch is the live view, any other branch or session
// opens read only, and a link with no session, to a callee that
// published none, opens nothing.
func (m *Model) openTreeItem() tea.Cmd {
	items := m.treeItems()
	if m.treeCur >= len(items) {
		return nil
	}
	it := items[m.treeCur]
	if it.closed != "" {
		m.setNote(it.closed)
		return nil
	}
	from := m.place()
	m.screen = screenConversation
	if it.branch && it.leaf == m.view.Leaf {
		m.dropViews() // the head's own line is the live view
		m.keepCursor()
		m.relayout()
		return nil
	}
	m.relayout()
	if it.branch {
		return m.open(it.title, m.view.Session, it.leaf, "", from)
	}
	return m.open(it.title, it.session, "", it.at, from)
}

// frozenBanner is the status line's note on a read-only view. That the
// main session waits comes first, so a narrow line does not cut it off.
func (m *Model) frozenBanner() string {
	if m.frozen == nil {
		return ""
	}
	var waits string
	if m.mainWaits() {
		waits = "the main session waits for your answer | "
	}
	if !m.frozen.other {
		return waits + "VIEWING " + m.frozen.title + " (read only; esc: back, c: continue from here)"
	}
	return waits + "VIEWING " + m.frozen.title + m.frozenState() + " (read only; esc: back)"
}

// frozenState is what the banner says of another session's run: that the
// view stopped updating, or the run's state (childState). Only a followed
// view can tell that a run goes or has gone quiet, so a snapshot says
// only when one ended.
func (m *Model) frozenState() string {
	if m.frozen.stopped != "" {
		return " · stopped updating: " + m.frozen.stopped
	}
	text, _ := childState(m.frozen.model, m.now())
	if text == "" || !m.frozen.followed && m.frozen.model.Run.Ended.IsZero() {
		return ""
	}
	return " · " + text
}

// mainWaits is whether the followed session waits on the person: what
// question and pending would ask on the live view.
func (m *Model) mainWaits() bool {
	if _, _, ok := m.unreplied(); ok {
		return true
	}
	_, _, ok := m.undecided()
	return ok
}

// noteHead is the status line's note that the head moved.
func (m *Model) noteHead(entry string) {
	m.setNote("head moved to " + shortID(entry) + " at " + time.Now().Format("15:04:05"))
}

// setNote sets the client's note on the status line and lays the screen
// out again: with the line at the bottom a note takes a row of its own,
// and the viewport has to give it up.
func (m *Model) setNote(note string) {
	m.note = note
	m.relayout()
}

// fork is a session made from the followed one at a base: a listed
// session whose header has a base and no spawned_by, and that no link of
// the session names. A header cannot tell a fork from a judge or a
// subagent (agentsession's ListFilter); the links can, and a session
// they name is shown with them, so what is left is most likely a fork,
// and is labelled no more than "made from this one".
type fork struct {
	session, base string
}

// forksMsg is the record's listing of the forks of session.
type forksMsg struct {
	session string
	forks   []fork
	err     error
}

// listForks lists the forks of the followed session, in a command off
// the program's goroutine, when the record can list (client.Lister); a
// record that cannot lists none.
func (m *Model) listForks() tea.Cmd {
	l, ok := m.rec.(client.Lister)
	if !ok {
		return nil
	}
	ctx, id := m.ctx, m.view.Session
	return func() tea.Msg {
		sums, err := l.List(ctx, id)
		var out []fork
		for _, s := range sums {
			if h := s.Header; h.Base != "" && h.SpawnedBy == "" {
				out = append(out, fork{session: h.ID, base: h.Base})
			}
		}
		return forksMsg{session: id, forks: out, err: err}
	}
}
