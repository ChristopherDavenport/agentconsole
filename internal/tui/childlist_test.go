package tui

import (
	"context"
	"iter"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/client"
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
	if list, _ := m.childList(); list[0].state != "running 4m00s · quiet 2m" || !list[0].going {
		t.Errorf("state = %q", list[0].state)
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
