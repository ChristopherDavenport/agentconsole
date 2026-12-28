package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"iter"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The list names each session once, a link of this store's over one that
// names an address, and counts the callees it cannot open.
func TestChildLinksAreOneASessionAndTheClosedAreCounted(t *testing.T) {
	sub, peer := agentsession.RelSubsession, agentsession.RelPeer
	at := time.Now()
	mod := view.Model{Links: []view.Link{
		{Rel: peer, Session: "a", CallID: "remote", URL: "https://x.example", Time: at},
		{Rel: peer, Session: "a", CallID: "local", Time: at},
		{Rel: peer, Session: "a", CallID: "later", Time: at},
		{Rel: sub, Session: "b", SpawnID: "first", Time: at},
		{Rel: sub, Session: "b", SpawnID: "second", Time: at},
		{Rel: peer, URL: "https://y.example", Time: at},
		{Rel: sub, URL: "https://z.example", Time: at},
		{Rel: agentsession.RelContinuedIn, Session: "c", Time: at},
	}}
	links, closed := childLinks(mod)
	if len(links) != 2 || links[0].CallID != "local" || links[1].SpawnID != "first" || closed != 2 {
		t.Fatalf("links = %+v, closed %d", links, closed)
	}
	m := &Model{view: mod, now: time.Now, width: 80, childFacts: map[string]childFacts{"b": {err: "gone"}}}
	out, _ := m.renderChildren()
	s := ansi.Strip(out)
	for _, want := range []string{"2 remote callees published no session to open", "cannot be read here", "linked "} {
		if !strings.Contains(s, want) {
			t.Errorf("the list lacks %q:\n%s", want, s)
		}
	}
}

// Only the newest linked are read, and a child that wrote nothing for a
// minute says it is quiet.
func TestTheNewestChildrenAreReadAndAQuietOneSaysSo(t *testing.T) {
	now := time.Now()
	var links []view.Link
	for i := range childReads + 3 {
		links = append(links, view.Link{Rel: agentsession.RelSubsession, Session: itoa(i), SpawnID: itoa(i), Time: now.Add(time.Duration(i) * time.Second)})
	}
	all, _ := childLinks(view.Model{Links: links})
	ids := newestChildren(all)
	if len(ids) != childReads || ids[0].Session != itoa(childReads+2) || ids[len(ids)-1].Session != "3" {
		t.Errorf("read %v", ids)
	}
	m := &Model{view: view.Model{Links: links[:1]}, now: func() time.Time { return now }, width: 80,
		childFacts: map[string]childFacts{"0": {run: view.Run{Started: now.Add(-4 * time.Minute)}, last: now.Add(-2 * time.Minute)}}}
	if list, _ := m.childList(); list[0].state != "quiet 2m" || !list[0].started.Equal(now.Add(-4*time.Minute)) || !list[0].going {
		t.Errorf("state = %q, started %v", list[0].state, list[0].started)
	}
}

// silent is a record whose follows of other sessions say nothing until
// they are cancelled, and are counted.
type silent struct {
	client.Record
	going *atomic.Int64
}

func (silent) Verified() bool { return true }

func (s silent) FollowSession(ctx context.Context, _ string, _ agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(func(agentsession.Change, error) bool) {
		s.going.Add(1)
		defer s.going.Add(-1)
		<-ctx.Done()
	}
}

// The list follows 16 children at most, loads four at a time, and a newly
// linked one takes the place of the oldest linked that is not going.
func TestTheListsFollowsAreBounded(t *testing.T) {
	var going atomic.Int64
	m := New(context.Background(), silent{going: &going}, nil, nil)
	at := time.Now().Add(-time.Hour)
	link := func(i int) view.Link {
		return view.Link{Rel: agentsession.RelSubsession, Session: itoa(i), SpawnID: itoa(i), Time: at.Add(time.Duration(i) * time.Second)}
	}
	for i := range 40 {
		m.view.Links = append(m.view.Links, link(i))
	}
	m.openChildren()
	defer func() {
		m.endFollows()
		m.follows.Wait()
	}()
	followed := func(want int, has, lacks []int) {
		t.Helper()
		if len(m.childFollows) != want {
			t.Fatalf("%d follows, want %d", len(m.childFollows), want)
		}
		for _, i := range has {
			if _, ok := m.childFollows[itoa(i)]; !ok {
				t.Errorf("%d is not followed", i)
			}
		}
		for _, i := range lacks {
			if _, ok := m.childFollows[itoa(i)]; ok {
				t.Errorf("%d is followed", i)
			}
		}
	}
	add := func(i int) {
		m.view.Links = append(m.view.Links, link(i))
		m.syncChildren()
	}
	followed(childReads, []int{24, 39}, []int{23})
	deadline := time.Now().Add(10 * time.Second)
	for going.Load() < childLoads && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := going.Load(); n != childLoads {
		t.Errorf("%d follows load at once, want %d", n, childLoads)
	}

	add(40)
	followed(childReads, []int{25, 40}, []int{24})
	// The oldest is going: the next oldest makes room.
	going25 := childFacts{run: view.Run{Started: time.Now()}, last: time.Now()}
	m.childFacts["25"] = going25
	m.childFacts["26"] = childFacts{run: view.Run{Started: at, Ended: at}, last: at}
	add(41)
	followed(childReads, []int{25, 41}, []int{26, 24})
	// What was read of the one given up stays.
	if f := m.childFacts["26"]; f.run.Ended.IsZero() {
		t.Errorf("the dropped child's state is gone: %+v", f)
	}
	m.syncChildren() // the ones given up are not taken back
	followed(childReads, []int{25, 41}, []int{26, 24})
	for id := range m.childFollows {
		m.childFacts[id] = going25
	}
	add(42)
	followed(childReads, []int{25, 41}, []int{42})

	// A session linked again is ranked by its newest link, and followed.
	for id := range m.childFacts {
		delete(m.childFacts, id)
	}
	again := link(3)
	again.Time = at.Add(time.Hour)
	m.view.Links = append(m.view.Links, again)
	links, _ := childLinks(m.view)
	if first := newestChildren(links)[0]; first.Session != "3" || !first.Time.Equal(link(3).Time) {
		t.Errorf("the newest is %+v, want session 3 with its first link kept", first)
	}
	m.syncChildren()
	followed(childReads, []int{3, 42}, []int{25})
}

// A log replaced is read afresh: nothing of what was folded before stays.
// An end of a run the child did not start, which a fork writes to close
// the one its base left open, is not the child's run.
func TestAResetOfAChildsLogIsReadAfresh(t *testing.T) {
	session := func(entries ...agentsession.Entry) *agentsession.Session {
		s := agentsession.New(agentsession.Header{})
		for _, e := range entries {
			if _, err := s.Append(e); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	var f childFacts
	f.fold(agentsession.Change{Kind: agentsession.Snapshot, Session: session(
		agentsession.NewRunStart("run1", agentsession.SourceInput, ""),
		agentsession.NewRunEnd("run1", "done", "", nil))})
	if f.run.ID != "run1" || f.run.Ended.IsZero() {
		t.Fatalf("after the snapshot: %+v", f.run)
	}
	f.fold(agentsession.Change{Kind: agentsession.Reset, Session: session(
		agentsession.NewRunStart("run2", agentsession.SourceInput, ""))})
	if _, going := f.going(time.Now()); !going || f.run.ID != "run2" {
		t.Errorf("after the reset: %+v", f.run)
	}
	f.fold(agentsession.Change{Kind: agentsession.Reset, Session: session()})
	if !f.run.Started.IsZero() || !f.last.IsZero() {
		t.Errorf("after a reset to nothing: %+v", f)
	}
	f.fold(agentsession.Change{Kind: agentsession.Appended, Entry: agentsession.NewRunEnd("inherited", "interrupted", "", nil)})
	if !f.run.Started.IsZero() {
		t.Errorf("an end of a run not started here: %+v", f.run)
	}
}

// A peer the host runs is linked as a child with its session and as the
// call's callee with none: one child, ranked by the callee's later link,
// whatever the order. Other callees are counted once each.
func TestACalleeLinkOfAChildIsNotCountedAndRanksIt(t *testing.T) {
	sub, peer := agentsession.RelSubsession, agentsession.RelPeer
	at := time.Now()
	named := view.Link{Rel: sub, Session: "s", SpawnID: "peer_reader_main", Time: at}
	other := view.Link{Rel: sub, Session: "o", SpawnID: "other", Time: at.Add(time.Second)}
	callee := view.Link{Rel: peer, CallID: "c1", URL: "http://in.process", Task: "t1", Context: "peer_reader_main", Time: at.Add(2 * time.Second)}
	again := callee
	again.CallID, again.Task, again.Time = "c2", "t2", at.Add(3*time.Second)
	remote := view.Link{Rel: peer, CallID: "r1", URL: "https://far.example", Task: "t3", Context: "ctx", Time: at}
	remoteAgain := remote
	remoteAgain.CallID, remoteAgain.Task = "r2", "t4"
	elsewhere := remote
	elsewhere.Context = "ctx-2"

	links := []view.Link{callee, remote, named, remoteAgain, other, again, elsewhere}
	for _, reversed := range []bool{false, true} {
		in := slices.Clone(links)
		if reversed {
			slices.Reverse(in)
		}
		got, closed := childLinks(view.Model{Links: in})
		if closed != 2 {
			t.Errorf("reversed %v: %d closed, want 2", reversed, closed)
		}
		newest := newestChildren(got)
		if len(newest) != 2 || newest[0].Session != "s" || newest[0].SpawnID != "peer_reader_main" ||
			!newest[0].linked.Equal(again.Time) || newest[1].Session != "o" {
			t.Errorf("reversed %v: %+v", reversed, newest)
		}
	}
}

// drawn is the list over mod at a width, as a person reads it.
func drawn(m *Model, width int) string {
	m.width = width
	out, _ := m.renderChildren()
	return ansi.Strip(out)
}

// commandHead draws a call as its command, as a shell tool's renderer does.
type commandHead struct{}

func (commandHead) Head(c view.Call) (toolview.Line, bool) {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(c.Args), &in) != nil || in.Command == "" {
		return nil, false
	}
	return toolview.Line{toolview.S(toolview.Plain, "$ "+in.Command)}, true
}
func (commandHead) Body(view.Call, bool) ([]toolview.Line, bool) { return nil, false }

// namedHead is commandHead with the tool's name in the head, which stands for it.
type namedHead struct{ commandHead }

func (namedHead) Bare() bool { return true }
func (h namedHead) Head(c view.Call) (toolview.Line, bool) {
	l, ok := h.commandHead.Head(c)
	return append(toolview.Line{toolview.S(toolview.Dim, c.Name+" ")}, l...), ok
}

// The whole list, as a person reads it: what waits for them, what runs, the
// longest first, a call left running among the agents, and what rests.
func TestTheListOfWhatRuns(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	link := func(id string, d time.Duration) view.Link {
		return view.Link{Rel: agentsession.RelSubsession, Session: id, SpawnID: id, Time: ago(d)}
	}
	bash := view.Call{CallID: "x1", Name: "bash", Args: `{"command":"make check"}`, State: view.CallRunning}
	runs := func(d time.Duration, asked string, open ...view.Call) childFacts {
		return childFacts{run: view.Run{ID: "r", Started: ago(d)}, last: ago(time.Second), asked: asked, open: open}
	}
	rests := func(d time.Duration) childFacts {
		return childFacts{run: view.Run{ID: "r", Started: ago(d + time.Minute), Ended: ago(d)}, last: ago(d)}
	}
	waits := rests(9 * time.Minute)
	waits.waits, waits.pending, waits.asked = true, []string{"k1"}, "Review made-by-definition for what it leaves out"
	row := func(call, name, args string) view.Row {
		return view.Row{EntryID: "e-" + call, Call: &view.Call{CallID: call, Name: name, Args: args, State: view.CallEnded}}
	}
	many := view.Model{
		Questions: []agentturn.Question{{ID: "q", Call: &agentturn.AskedCall{CallID: "k1", Callee: "kit-reviewer"}}},
		Links: []view.Link{
			link("links-worker", time.Hour), link("kit-reviewer", time.Hour), link("callee-worker", 2*time.Hour),
			// The call of a child's work is the child's, by its context.
			{Rel: agentsession.RelSubsession, CallID: "c1", URL: "inprocess:", Context: "links-worker", Time: ago(22 * time.Minute)},
		},
		Rows: []view.Row{row("c1", "agent_send", `{}`), row("c2", "background", `{"command":"make check"}`), row("c3", "deploy", `{"env":"prod"}`)},
		Open: []view.Open{
			{Kind: "task", CallID: "c1", Tool: "agent_send", Started: ago(22 * time.Minute), MayStart: true},
			{Kind: "task", CallID: "c2", Tool: "background", Started: ago(70 * time.Second), MayStart: true},
			{Kind: "task", CallID: "c3", Tool: "deploy", Started: ago(65 * time.Minute), MayStart: true},
			{Kind: "source", ID: "mcp:ci", What: "ci", Started: ago(time.Hour), MayStart: true},
		},
	}
	facts := map[string]childFacts{
		"links-worker":  runs(22*time.Minute, "First land b839717 as you planned and move the rest", bash),
		"kit-reviewer":  waits,
		"callee-worker": rests(40 * time.Minute),
	}
	for i := range 6 {
		id := "old-" + itoa(i)
		many.Links = append(many.Links, link(id, 5*time.Hour))
		facts[id] = rests(time.Duration(i+1) * time.Hour)
	}
	for _, c := range []struct {
		name  string
		mod   view.Model
		width int
		cur   string
		want  string
	}{
		{"none", view.Model{}, 80, "", "no agents or background work yet"},
		{"one", view.Model{Rows: many.Rows, Open: many.Open[1:2]}, 80, "", "running now\n" +
			"▶ background  $ make check     1m"},
		{"many", many, 80, "links-worker", "running now\n" +
			"  kit-reviewer  Review made-by-definition for wha…    10m  waits for your answer\n" +
			"  deploy        env=\"prod\"                          1h05m\n" +
			"▶ links-worker  First land b839717 as you planned…    22m  bash $ make check\n" +
			"  background    $ make check                           1m\n" +
			"idle\n" +
			"  callee-worker   last worked 40m ago\n" +
			"  old-0   last worked 1h ago\n" +
			"  old-1   last worked 2h ago\n" +
			"  … 4 more"},
		{"narrow", many, 50, "", "running now\n" +
			"▶ kit-reviewer    10m  waits for your answer\n" +
			"  deploy        env=\"prod\"        1h05m\n" +
			"  links-worker  First land b839…    22m  bash $ m…\n" +
			"  background    $ make check         1m\n" +
			"idle\n" +
			"  callee-worker   last worked 40m ago\n" +
			"  old-0   last worked 1h ago\n" +
			"  old-1   last worked 2h ago\n" +
			"  … 4 more"},
		{"the cursor on one that rests further down", view.Model{Links: many.Links[4:]}, 80, "old-4", "nothing is running\n" +
			"idle\n" +
			"  old-0   last worked 1h ago\n" +
			"  old-1   last worked 2h ago\n" +
			"  old-2   last worked 3h ago\n" +
			"  old-3   last worked 4h ago\n" +
			"▶ old-4   last worked 5h ago\n" +
			"  … 1 more"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tools := toolview.Renderers{"bash": commandHead{}, "background": namedHead{}}
			m := &Model{view: c.mod, now: func() time.Time { return now }, tools: tools, childFacts: facts, childCur: c.cur}
			got := drawn(m, c.width)
			if got != c.want {
				t.Errorf("the list is\n%s\nwant\n%s", got, c.want)
			}
			for i, line := range strings.Split(got, "\n") {
				if ansi.StringWidth(line) > c.width {
					t.Errorf("line %d is %d columns wide", i, ansi.StringWidth(line))
				}
			}
		})
	}
}

// What a row says of a child is read off the child's own entries: the last
// message it was given, the calls of its run with no output, and that its run
// stopped for a call somebody is to allow.
func TestAChildsRowIsReadOffItsRecord(t *testing.T) {
	var f childFacts
	now := time.Now()
	run := func(e *agentsession.RunEntry) agentsession.Entry {
		e.Timestamp = now
		return e
	}
	item := func(it openresponses.Item, hidden bool) agentsession.Entry {
		e := agentsession.NewItemEntry(it)
		if hidden {
			no := false
			e.Visible = &no
		}
		return e
	}
	call := func(id, name string) openresponses.Item {
		return &openresponses.FunctionCall{CallID: id, Name: name, Arguments: `{}`}
	}
	at := func(want string) {
		t.Helper()
		open := ""
		for _, c := range f.open {
			open += " " + c.CallID
		}
		if got := f.asked + "|" + strings.TrimSpace(open) + "|" + map[bool]string{true: "waits"}[f.waits]; got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	f.add(run(agentsession.NewRunStart("r1", agentsession.SourceInput, "")))
	f.add(item(openresponses.UserText("\n  Land \x1b[2Jit.\nThen report."), false))
	f.add(item(openresponses.UserText("[Background, still running]"), true))
	at("Land [2Jit.||")
	f.add(item(call("a", "bash"), false))
	f.add(item(call("b", "read"), false))
	kept := f
	f.add(item(openresponses.NewFunctionCallOutput("b", "x"), false))
	at("Land [2Jit.|a|")
	if len(kept.open) != 2 {
		t.Errorf("what was handed on changed: %+v", kept.open)
	}
	f.add(run(agentsession.NewRunEnd("r1", agentsession.ReasonInputRequired, "", []string{"a"})))
	at("Land [2Jit.||waits")
	f.add(run(agentsession.NewRunStart("r2", agentsession.SourceInput, "")))
	at("Land [2Jit.||")
}

// What an agent writes is one line of its row, whatever it holds: nothing that
// breaks a line, moves the cursor or turns the text about, and cut by the columns
// it takes.
func TestAnAgentsWordsStayOnItsRow(t *testing.T) {
	now := time.Now()
	for name, text := range map[string]string{
		"breaks":        "one\rtwo\vthree\ffour\u0085five\u2028six\u2029seven\nnext",
		"escapes":       "\x1b[2J\x1b[31mred\x1b]0;title\a \x9b2J",
		"bidi":          "a\u202eb\u2066c\u2069\u200f\u061cd",
		"wide":          strings.Repeat("漢字", 80),
		"quotes":        `it said "done"`,
		"nothing first": " \n\t\n  then this",
	} {
		t.Run(name, func(t *testing.T) {
			var f childFacts
			start := agentsession.NewRunStart("r1", agentsession.SourceInput, "")
			start.Timestamp = now
			f.add(start)
			f.add(agentsession.NewItemEntry(openresponses.UserText(text)))
			f.add(agentsession.NewItemEntry(openresponses.AssistantText(text)))
			if f.asked == "" || f.said == "" {
				t.Fatalf("asked %q, said %q", f.asked, f.said)
			}
			m := &Model{view: view.Model{Links: []view.Link{{Rel: agentsession.RelSubsession, Session: "a", SpawnID: "a", Time: now}}},
				now: func() time.Time { return now }, childFacts: map[string]childFacts{"a": f}}
			for _, width := range []int{120, 60, 50} {
				lines := strings.Split(drawn(m, width), "\n")
				if len(lines) != 2 || ansi.StringWidth(lines[1]) > width {
					t.Errorf("at %d: %q", width, lines)
				}
				if i := strings.IndexFunc(lines[1], func(r rune) bool { return !strconv.IsPrint(r) }); i >= 0 {
					t.Errorf("at %d the row holds %q: %q", width, []rune(lines[1][i:])[0], lines[1])
				}
			}
		})
	}
}

// An agent's conversation is named only where the list has another of the same
// agent, as short as tells them apart, and the agent's name gives way to it.
func TestARowNamesItsConversationOnlyAmongOthers(t *testing.T) {
	now := time.Now()
	host := WithChildLabel(func(l view.Link) string { return l.SpawnID })
	for _, c := range []struct {
		name   string
		labels []string
		width  int
		want   []string
	}{
		{"one each", []string{"reviewer · c8283917d1", "worker · main", "memory pass"}, 80,
			[]string{"reviewer  ", "worker  ", "memory pass  "}},
		{"two of one", []string{"reviewer · c8283917d1", "reviewer · main", "worker · c8283917d1"}, 80,
			[]string{"reviewer · c8283917  ", "reviewer · main  ", "worker  "}},
		{"alike at first", []string{"reviewer · round-2-first", "reviewer · round-2-second"}, 80,
			[]string{"reviewer · round-2-f  ", "reviewer · round-2-s  "}},
		{"a long name", []string{"made-by-definition-reviewer · c8283917d1", "made-by-definition-reviewer · ca128d00d1"}, 80,
			[]string{"made-by-defi… · c8283917  ", "made-by-defi… · ca128d00  "}},
		{"another generation", []string{"scout · main", "scout (2) · main"}, 80, []string{"scout  ", "scout (2)  "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Going, and at rest: the names are the same.
			for _, ended := range []time.Time{{}, now} {
				m := &Model{now: func() time.Time { return now }, childFacts: map[string]childFacts{}}
				host(m)
				for i, l := range c.labels {
					m.view.Links = append(m.view.Links, view.Link{Rel: agentsession.RelSubsession, Session: itoa(i), SpawnID: l, Time: now})
					m.childFacts[itoa(i)] = childFacts{run: view.Run{Started: now.Add(-time.Second), Ended: ended}, last: now}
				}
				lines := strings.Split(drawn(m, c.width), "\n")
				lines = lines[len(lines)-len(c.want):]
				for i, want := range c.want {
					if ended.IsZero() || c.name != "a long name" {
						if got := lines[i][len(lines[i])-len(strings.TrimLeft(lines[i], "▶ ")):]; !strings.HasPrefix(got, want) {
							t.Errorf("row %d is %q, want %q first", i, lines[i], want)
						}
					}
				}
			}
		})
	}
}

// The four things a list holds, in a wide terminal and in narrow ones: what each
// is about stays on the rows with room for it, and the wait is never cut.
func TestTheListOfWhatRunsKeepsWhatItIsAbout(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d * time.Second) }
	m := &Model{now: func() time.Time { return now }, tools: toolview.Renderers{"background": namedHead{}}, childFacts: map[string]childFacts{},
		view: view.Model{
			Questions: []agentturn.Question{{ID: "q", Call: &agentturn.AskedCall{CallID: "k1", Callee: "kit-reviewer"}}},
			Rows:      []view.Row{{EntryID: "e", Call: &view.Call{CallID: "c", Name: "background", Args: `{"command":"sleep 60; echo make check"}`}}},
			Open:      []view.Open{{Kind: "task", CallID: "c", Tool: "background", Started: ago(5), MayStart: true}},
		}}
	WithChildLabel(func(l view.Link) string { return l.SpawnID + " · c" + l.Session + "8283917" })(m)
	for i, f := range []childFacts{
		{asked: "Bump the readers of one store together: agentconsole, agenteval", run: view.Run{Started: ago(7)}},
		{asked: "First land b839717 as you planned and move the rest after it", run: view.Run{Started: ago(9)},
			said: "The merge is in and make check is green; now the trace test."},
		{asked: "Review made-by-definition for what it leaves out", run: view.Run{Started: ago(8), Ended: ago(6)}, waits: true, pending: []string{"k1"}},
	} {
		f.last = now
		m.childFacts[itoa(i)] = f
		m.view.Links = append(m.view.Links, view.Link{Rel: agentsession.RelSubsession, Session: itoa(i),
			SpawnID: []string{"readers-worker", "links-worker", "kit-reviewer"}[i], Time: ago(10)})
	}
	for width, want := range map[int]string{
		120: "running now\n" +
			"▶ kit-reviewer    Review made-by-definition for what it leaves out                  8s  waits for your answer\n" +
			"  links-worker    First land b839717 as you planned and move the rest after it      9s  \"The merge is in and make check…\n" +
			"  readers-worker  Bump the readers of one store together: agentconsole, agente…     7s\n" +
			"  background      $ sleep 60; echo make check                                       5s",
		60: "running now\n" +
			"▶ kit-reviewer    Review made…     8s  waits for your answer\n" +
			"  links-worker    First land …     9s  \"The merge is in and…\n" +
			"  readers-worker  Bump the re…     7s\n" +
			"  background      $ sleep 60;…     5s",
	} {
		if got := drawn(m, width); got != want {
			t.Errorf("at %d the list is\n%s\nwant\n%s", width, got, want)
		}
	}
	for width := 40; width <= 140; width++ {
		lines := strings.Split(drawn(m, width), "\n")
		if !strings.Contains(lines[1], "8s  waits for your answer") {
			t.Errorf("at %d the wait is cut: %q", width, lines[1])
		}
		for i, about := range []string{"First ", "Bump ", "$ sleep"} {
			if line := lines[i+2]; !strings.Contains(line, about) || ansi.StringWidth(line) > width {
				t.Errorf("at %d the row does not say what it is about, or is too wide: %q", width, line)
			}
		}
	}
}

// A child waits for the person only while a question of its own is open, and the
// row leads to that one: by its call, by the agent's name in front of it, or to
// the questions where whose it is cannot be told.
func TestAChildWaitsForItsOwnQuestion(t *testing.T) {
	now := time.Now()
	stopped := func(pending ...string) childFacts {
		return childFacts{run: view.Run{ID: "r", Started: now.Add(-time.Hour), Ended: now.Add(-time.Minute)}, last: now, waits: true, pending: pending}
	}
	q := func(id, callee, call string) agentturn.Question {
		return agentturn.Question{ID: id, Call: &agentturn.AskedCall{CallID: call, Callee: callee}}
	}
	const rests, some = "rests", "some question"
	for _, c := range []struct {
		name  string
		facts map[string]childFacts // by the label
		open  []agentturn.Question
		perms []view.Permission
		want  map[string]string // the question by its ID, or rests, or some
	}{
		{"none open", map[string]childFacts{"a": stopped("1")}, nil, nil, map[string]string{"a": rests}},
		{"by its call", map[string]childFacts{"a": stopped("1"), "b": stopped("2", "3")},
			[]agentturn.Question{q("x", "", "3"), q("y", "", "1")}, nil, map[string]string{"a": "y", "b": "x"}},
		{"one call ID, two agents", map[string]childFacts{"a": stopped("1"), "b": stopped("1")},
			[]agentturn.Question{q("x", "a", "1"), q("y", "b", "1")}, nil, map[string]string{"a": "x", "b": "y"}},
		{"another's question", map[string]childFacts{"a": stopped("1"), "b": stopped("1")},
			[]agentturn.Question{q("y", "b", "1")}, nil, map[string]string{"a": rests, "b": "y"}},
		{"the name in front", map[string]childFacts{"far · main": stopped("1"), "far · other": stopped("2"), "near": stopped("2")},
			[]agentturn.Question{q("x", "far", "far/2"), q("y", "far", "far/1")}, nil, map[string]string{"far · main": "y", "far · other": "x", "near": rests}},
		{"the name alone", map[string]childFacts{"far (2) · main": stopped("1"), "near": stopped("2")},
			[]agentturn.Question{q("x", "far", "far/cut short"), q("y", "near", "2")}, nil, map[string]string{"far (2) · main": "x", "near": "y"}},
		{"two of one name", map[string]childFacts{"a · m": stopped("1"), "a · n": stopped("1")},
			[]agentturn.Question{q("x", "a", "1")}, nil, map[string]string{"a · m": some, "a · n": some}},
		{"a call nobody knows", map[string]childFacts{"a": stopped("1"), "b": stopped("2")},
			[]agentturn.Question{q("x", "", "9"), q("y", "", "2")}, nil, map[string]string{"a": some, "b": "y"}},
		{"a tool's own question", map[string]childFacts{"a": stopped("1")}, []agentturn.Question{{ID: "x"}}, nil, map[string]string{"a": rests}},
		{"a permission", map[string]childFacts{"a": stopped("1"), "b": stopped("2")}, nil, []view.Permission{{CallID: "1"}}, map[string]string{"a": some, "b": rests}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := &Model{now: func() time.Time { return now }, childFacts: map[string]childFacts{}, view: view.Model{Questions: c.open, Permissions: c.perms}}
			WithChildLabel(func(l view.Link) string { return l.SpawnID })(m)
			for label, f := range c.facts {
				m.childFacts[label] = f
				m.view.Links = append(m.view.Links, rvLink(label, now))
			}
			list, _ := m.childList()
			for _, row := range list {
				got := rests
				if row.waits {
					got = some
				}
				for _, q := range c.open {
					if row.asks == questionKeyOf(q) {
						got = q.ID
					}
				}
				if got != c.want[row.key] || row.going != row.waits {
					t.Errorf("%s: %s (going %v), want %s", row.key, got, row.going, c.want[row.key])
				}
				m.childCur = row.key
				hint := map[string]string{rests: "enter watch", some: "enter go to the questions"}[got]
				if s := m.childrenHint(); !strings.Contains(s, cmp.Or(hint, "enter answer")) {
					t.Errorf("%s: the keys are %q", row.key, s)
				}
				if got == rests && row.state != "stopped: it waited for an answer" {
					t.Errorf("%s rests as %q", row.key, row.state)
				}
			}
		})
	}
}

func rvLink(id string, at time.Time) view.Link {
	return view.Link{Rel: agentsession.RelSubsession, Session: id, SpawnID: id, Time: at}
}

// The time of a row is said when it is known, and fits its column however long
// it is; work with no start time is last of what runs.
func TestATimeOnlyWhereOneIsKnown(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	m := &Model{now: func() time.Time { return now }, view: view.Model{Open: []view.Open{
		{Kind: "task", CallID: "x1", Tool: "unknown"},
		{Kind: "task", CallID: "x2", Tool: "ahead", Started: now.Add(time.Minute)},
		{Kind: "task", CallID: "x3", Tool: "long", Started: now.Add(-73 * time.Hour)},
	}}}
	if got, want := drawn(m, 80), "running now\n▶ long       73h\n  ahead       0s\n  unknown"; got != want {
		t.Errorf("the list is\n%s\nwant\n%s", got, want)
	}
	for d, want := range map[time.Duration]string{0: "0s", 59 * time.Second: "59s", 90 * time.Minute: "1h30m", 11 * time.Hour: "11h", 99 * time.Hour: "99h", 100 * time.Hour: "4d", 9000 * 24 * time.Hour: "9000d"} {
		if got := briefly(d); got != want || len(got) > tookWidth {
			t.Errorf("%v is %q, want %q", d, got, want)
		}
	}
}

// The selected row goes: the selection is on the one that took its place, not on
// the one that waits for the person, which is first.
func TestTheSelectionTakesTheNextRowNotTheOneThatWaits(t *testing.T) {
	now := time.Now()
	waits := childFacts{run: view.Run{ID: "r", Started: now.Add(-time.Hour), Ended: now.Add(-time.Minute)}, last: now.Add(-time.Minute), waits: true, pending: []string{"c1"}, asked: "review"}
	runs := childFacts{run: view.Run{ID: "r", Started: now.Add(-time.Minute)}, last: now, asked: "work"}
	mod := view.Model{
		Questions: []agentturn.Question{{ID: "q", Call: &agentturn.AskedCall{CallID: "c1"}}},
		Links:     []view.Link{rvLink("waiter", now), rvLink("worker", now)},
		Rows:      []view.Row{{EntryID: "e", Call: &view.Call{CallID: "x1", Name: "bash", Args: `{"command":"make"}`}}},
		Open:      []view.Open{{Kind: "task", CallID: "x1", Tool: "bash", Started: now.Add(-time.Second)}},
	}
	m := &Model{view: mod, now: func() time.Time { return now }, childFacts: map[string]childFacts{"waiter": waits, "worker": runs}, childCur: "call x1"}
	drawn(m, 80)
	m.view.Open = nil // the command ended
	list, _ := m.childList()
	at := list[m.childCursor(list)]
	if at.key != "worker" {
		t.Errorf("the cursor was on the last row (the command); it ended, and the cursor is on %q, waits=%v", at.key, at.waits)
	}
	// It was drawn there by itself: an Enter pressed for the row that went does
	// nothing.
	m.panelSettle = time.Second
	drawn(m, 80)
	if m.openChild(); m.childCur != "worker" || m.askFirst != "" || m.screen != screenConversation {
		t.Errorf("an Enter at once did something, on %q", m.childCur)
	}
	if !m.childJump.Equal(now) {
		t.Error("the jump is not noted")
	}
	// With nothing else left there is no selection, until the person makes one.
	m.view.Links = m.view.Links[:1]
	if s := drawn(m, 80); strings.Contains(s, "▶") || !strings.Contains(s, "waits for your answer") {
		t.Errorf("the selection went to the one that waits:\n%s", s)
	}
	m.childrenKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if s := drawn(m, 80); !strings.Contains(s, "▶ waiter") {
		t.Errorf("down does not select it:\n%s", s)
	}
}

// What an agent wrote, forging the columns.
func TestNoTextForgesTheColumns(t *testing.T) {
	now := time.Now()
	forged := "Tidy up" + strings.Repeat(" ", 30) + "3m  waits for your answer"
	texts := map[string]string{
		"spaces":     forged,
		"nbsp":       strings.ReplaceAll(forged, " ", "\u00a0"),
		"zero width": "a\u200bb\u200cc\u200dd\ufeffe\u00adf\u2060g\U000e0041h",
		"combining":  "x" + strings.Repeat("\u0301", 300) + "y",
		"wide space": "Tidy\u3000\u3000\u3000\u3000\u3000\u3000\u3000\u3000\u3000\u3000up",
		"emoji":      strings.Repeat("👨‍👩‍👧‍👦", 30),
	}
	for name, text := range texts {
		var f childFacts
		start := agentsession.NewRunStart("r1", agentsession.SourceInput, "")
		start.Timestamp = now
		f.add(start)
		f.add(agentsession.NewItemEntry(openresponses.UserText(text)))
		f.add(agentsession.NewItemEntry(openresponses.AssistantText(text)))
		mod := view.Model{
			Links: []view.Link{rvLink("a", now)},
			Rows:  []view.Row{{EntryID: "e", Call: &view.Call{CallID: "x1", Name: "bash", Args: `{"command":"true` + strings.Repeat(" ", 40) + `9m  waits for your answer"}`}}},
			Open:  []view.Open{{Kind: "task", CallID: "x1", Tool: "bash", Started: now.Add(-time.Second)}},
		}
		m := &Model{view: mod, now: func() time.Time { return now }, childFacts: map[string]childFacts{"a": f},
			tools:     toolview.Renderers{"bash": commandHead{}},
			childName: func(l view.Link) string { return "helper" + strings.Repeat(" ", 4) + "idle" }}
		for _, w := range []int{120, 60} {
			s := drawn(m, w)
			for _, l := range strings.Split(s, "\n") {
				if ansi.StringWidth(l) > w {
					t.Errorf("%s at %d: a line is %d wide", name, w, ansi.StringWidth(l))
				}
			}
			// The label and what a row is about have no blank in them wider
			// than one, so what reads as a column is the row's own.
			for i, row := range strings.Split(s, "\n")[1:] {
				if !strings.HasPrefix(row[len(row)-len(strings.TrimLeft(row, "▶ ")):], []string{"bash  ", "helper idle  "}[i]) ||
					strings.Contains(row, "  3m") || strings.Contains(row, "  9m") || strings.Contains(row, "  waits for") {
					t.Errorf("%s at %d: the row is %q", name, w, row)
				}
			}
		}
	}
}

// A few words said last are on the row too, short as they are.
func TestAShortWordIsNotLeftOut(t *testing.T) {
	now := time.Now()
	m := &Model{now: func() time.Time { return now }, view: view.Model{Links: []view.Link{rvLink("a", now)}},
		childFacts: map[string]childFacts{"a": {run: view.Run{Started: now}, last: now, asked: "work", said: "ok"}}}
	if s := drawn(m, 80); !strings.HasSuffix(s, `a  work     0s  "ok"`) {
		t.Errorf("the list is\n%s", s)
	}
}
