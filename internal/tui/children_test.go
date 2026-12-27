package tui_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

const refresh = 30 * time.Millisecond

// rowOf is the number of the screen line holding sub, -1 for none.
func rowOf(screen, sub string) int {
	for i, l := range strings.Split(screen, "\n") {
		if strings.Contains(l, sub) {
			return i
		}
	}
	return -1
}

func TestTheListOfChildrenShowsStatesAndRefreshes(t *testing.T) {
	g := newGates()
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.key("ctrl+x")
	a.waitFor("an empty list", has("no agents or background work yet", "running: esc back, up/down select, enter watch an agent (read only) or go to a call"))
	a.key("ctrl+x")
	a.waitFor("closed", all(has("r1", "say something"), lacks("no agents or")))

	// The going one is linked first, and still listed first.
	a.child("spawn-run", "brief-run", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	_, done := a.child("spawn-done", "brief-done", say(nil, nil, "done answer"))
	ended(t, done)
	a.typeText("half")
	a.key("ctrl+x")
	s := a.waitFor("the states", has("running now", "brief-run", "idle", "last worked just now"))
	run, over := rowOf(s, "spawn-run"), rowOf(s, "spawn-done")
	if run < 0 || over < 0 || run > over {
		t.Fatalf("order: the running child at %d, the ended one at %d:\n%s", run, over, s)
	}
	if l := lineWith(s, "spawn-run"); !strings.Contains(l, "▶") || !strings.Contains(l, "brief-run  ") {
		t.Errorf("the running row is %q", l)
	}
	if l := lineWith(s, "spawn-done"); !strings.Contains(l, "last worked ") {
		t.Errorf("the ended row is %q", l)
	}

	// One linked while the list is open appears, and one that ends changes.
	_, done = a.child("spawn-late", "brief-late", say(nil, nil, "late answer"))
	ended(t, done)
	a.waitFor("the new child, read", func(s string) bool { return strings.Contains(lineWith(s, "spawn-late"), "last worked ") })
	g.release("mid")
	s = a.waitFor("the run over", all(has("spawn-run", "nothing is running"), lacks("running now")))
	// The cursor stayed on the session as the order changed.
	if l := lineWith(s, "▶"); !strings.Contains(l, "spawn-run") {
		t.Errorf("the cursor moved to %q", l)
	}

	// Enter watches it, followed, and Esc is the live session again.
	a.key("enter")
	a.waitFor("the child", has("VIEWING spawn-run", "brief-run", "run answer", "· ended "))
	a.key("esc")
	a.waitFor("the live session", all(has("r1", "> half"), lacks("VIEWING")))
}

func TestOpeningARunningChildFromTheListFollowsIt(t *testing.T) {
	g := newGates()
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-run", "brief-run", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	a.key("ctrl+x")
	a.waitFor("the list", has("running now", "brief-run"))
	// A click selects, a second one opens.
	a.click("spawn-run")
	a.waitFor("the child", has("VIEWING spawn-run", "brief-run", "· running "))
	g.release("mid")
	a.waitFor("what lands later", has("run answer", "· ended "))
}

func TestCtrlXInAChildViewListsItsOwnChildren(t *testing.T) {
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	spawn := agenttool.New("spawn", "starts a child", func(ctx context.Context, _ textArgs) (string, error) {
		cctx, err := a.rec.StartChild(ctx, "grand")
		if err != nil {
			return "", err
		}
		ag := agentturn.New(cfgWith(say(nil, nil, "grand answer")))
		ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
			a.rec.Observe(ctx, ev)
			return nil
		})
		if _, err := ag.Prompt(cctx, openresponses.UserText("grand brief")); err != nil {
			return "", err
		}
		return "spawned" + loudPad, nil
	})
	_, done := a.childWith([]agenttool.Tool{spawn}, "parent", "parent brief",
		callTool("c1", "spawn", `{"text":"x"}`), say(nil, nil, "parent answer"))
	ended(t, done)

	a.key("ctrl+x")
	a.waitFor("the list", all(has("parent", "last worked "), lacks("grand")))
	a.key("enter")
	a.waitFor("the child", has("VIEWING parent", "parent answer"))
	a.key("ctrl+x")
	a.waitFor("its children", has("nothing is running in parent", "grand", "last worked "))
	// ctrl+c goes back to the view, and cancels nothing.
	a.key("ctrl+c")
	a.waitFor("the view", all(has("VIEWING parent", "parent answer"), lacks("nothing is running")))
	a.key("ctrl+x")
	a.waitFor("its children", has("grand", "last worked "))
	a.key("enter")
	a.waitFor("the grandchild", has("VIEWING grand", "grand answer"))
	a.key("esc")
	a.waitFor("the child", has("VIEWING parent", "parent answer"))
	a.key("esc")
	a.waitFor("live", all(has("r1", "say something"), lacks("VIEWING")))
	// It opens from the tree and the keys screen too.
	a.key("ctrl+t")
	a.key("ctrl+x")
	a.waitFor("from the tree", has("nothing is running", "parent"))
	a.key("esc")
	a.key("f1")
	a.key("ctrl+x")
	a.waitFor("from the keys", has("nothing is running", "parent"))
}

func TestTheHostNamesAChild(t *testing.T) {
	name := func(l view.Link) string {
		if l.SpawnID == "spawn-1" {
			return "reviewer\x1b[31m ·\n main\u202e"
		}
		return ""
	}
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildLabel(name), tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.key("ctrl+t")
	s := a.waitFor("the tree", has("subsession: reviewer"))
	if l := lineWith(s, "subsession:"); !strings.Contains(l, "main (") || strings.ContainsRune(s, '\u202e') {
		t.Errorf("the tree's line is %q", l)
	}
	a.key("esc")
	a.key("ctrl+x")
	s = a.waitFor("the list", has("reviewer", "last worked "))
	// The agent's only conversation is not named there.
	if l := lineWith(s, "reviewer"); strings.Contains(l, "main") || !strings.Contains(l, "last worked ") || strings.Contains(l, "\x1b") {
		t.Errorf("the list's row is %q", l)
	}
	a.key("enter")
	s = a.waitFor("the view", has("VIEWING reviewer", "child answer"))
	if l := lineWith(s, "VIEWING"); !strings.Contains(l, "main") || strings.ContainsRune(s, '\u202e') {
		t.Errorf("the banner is %q", l)
	}
}

func TestANarrowListKeepsTheState(t *testing.T) {
	name := func(view.Link) string { return strings.Repeat("a long name ", 8) }
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildLabel(name), tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.resize(40, 20)
	a.key("ctrl+x")
	s := a.waitFor("the list", has("last worked "))
	if l := lineWith(s, "a long"); !strings.Contains(l, "…") || !strings.Contains(l, "last worked just now") {
		t.Errorf("the row is %q", l)
	}
}

// counted is a record that counts the reads of other sessions, and the
// follows of them that go.
type counted struct {
	client.Record
	read, live, started *atomic.Int64
}

func counting(r client.Record) counted {
	return counted{r, &atomic.Int64{}, &atomic.Int64{}, &atomic.Int64{}}
}

func (c counted) Read(ctx context.Context, id string) (*agentsession.Session, error) {
	if id != "" {
		c.read.Add(1)
	}
	return c.Record.Read(ctx, id)
}

func (c counted) FollowSession(ctx context.Context, id string, from agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(yield func(agentsession.Change, error) bool) {
		c.started.Add(1)
		c.live.Add(1)
		defer c.live.Add(-1)
		c.Record.(client.SessionFollower).FollowSession(ctx, id, from)(yield)
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The list follows its children: nothing is read, and leaving it by any
// way ends every follow.
func TestClosingTheListEndsItsFollowsAndNothingIsRead(t *testing.T) {
	g := newGates()
	var c counted
	a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))),
		func(r client.Record) client.Record { c = counting(r); return c }, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-run", "brief-run", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	_, done := a.child("spawn-done", "brief-done", say(nil, nil, "done answer"))
	ended(t, done)
	// The usage of the tree follows both children for as long as the
	// program runs, and the list's follows come over them.
	const tree = 2
	until(t, "the tree's follows", func() bool { return c.live.Load() == tree })
	for _, leave := range []string{"esc", "ctrl+x", "ctrl+c", "ctrl+t", "f1"} {
		a.key("ctrl+x")
		a.waitFor("the states", has("running now", "brief-run", "last worked "))
		until(t, "two follows", func() bool { return c.live.Load() == tree+2 })
		a.key(leave)
		until(t, "only the tree's after "+leave, func() bool { return c.live.Load() == tree })
		if leave == "ctrl+t" || leave == "f1" {
			a.key("esc")
		}
		a.waitFor("the conversation", has("say something"))
	}
	if n := c.read.Load(); n != 0 {
		t.Errorf("%d reads with a follower", n)
	}
	// Opening a child ends the list's follows, and follows the child.
	a.key("ctrl+x")
	a.waitFor("the states", has("running now", "brief-run", "last worked "))
	a.key("enter")
	a.waitFor("the child", has("VIEWING spawn-run"))
	until(t, "the view's follow over the tree's", func() bool { return c.live.Load() == tree+1 })
	// The program's end.
	a.key("ctrl+x")
	until(t, "the list of its children", func() bool { return c.live.Load() == tree+1 })
	a.key("esc")
	a.key("esc")
	a.key("ctrl+x")
	until(t, "two follows", func() bool { return c.live.Load() == tree+2 })
	if !a.drain(wait) {
		t.Error("Drain timed out")
	}
	until(t, "no follow after Drain", func() bool { return c.live.Load() == 0 })
}

// A child with no run yet, linked ahead of its session, starts one, and
// one that ended runs again: both change while the list is open.
func TestTheListSeesAChildStartAndRunAgain(t *testing.T) {
	g := newGates()
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("first"); g.release("again") })
	a.exchange("one", "r1")
	cctx, err := a.rec.StartChild(a.ctx, "spawn-1")
	if err != nil {
		t.Fatal(err)
	}
	a.key("ctrl+x")
	a.waitFor("no session yet", all(has("spawn-1", "starting"), lacks("cannot be read", "last worked")))
	a.key("enter")
	a.waitFor("why", all(has("it has not started yet", "running now"), lacks("VIEWING")))

	ag := agentturn.New(cfgWith(say(g, map[int]string{0: "first"}, "one ", "done"), say(g, map[int]string{0: "again"}, "two ", "done")))
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	prompt := func(text string) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, err := ag.Prompt(cctx, openresponses.UserText(text)); err != nil && a.ctx.Err() == nil {
				t.Errorf("the child's run: %v", err)
			}
		}()
		return done
	}
	done := prompt("first")
	g.arrive(t, "first")
	a.waitFor("it runs", all(has("spawn-1", "first  "), lacks("starting")))
	g.release("first")
	ended(t, done)
	a.waitFor("it ended", has("spawn-1", "last worked "))

	done = prompt("again")
	g.arrive(t, "again")
	a.waitFor("it runs again", has("spawn-1", "again  "))
	g.release("again")
	ended(t, done)
	a.waitFor("it ended again", has("spawn-1", "last worked "))
}

// stuck is a record whose follows yield nothing until they are cancelled.
type stuck struct {
	client.Record
	started, ended chan string
}

func (s stuck) FollowSession(ctx context.Context, id string, _ agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(func(agentsession.Change, error) bool) {
		s.started <- id
		<-ctx.Done()
		s.ended <- id
	}
}

func receive(t *testing.T, ch chan string, what string) string {
	t.Helper()
	select {
	case id := <-ch:
		return id
	case <-time.After(wait):
		t.Fatalf("no %s", what)
		return ""
	}
}

func TestAnOpenThatNeverComesIsCancelled(t *testing.T) {
	s := stuck{started: make(chan string, 8), ended: make(chan string, 8)}
	a, idA, idB := watchedApp(t, func(r client.Record) client.Record { s.Record = r; return s })

	a.openChild(2, 1)
	a.waitFor("the note", has("opening subsession "))
	receive(t, s.started, "follow")
	a.openChild(2, 0) // a second open cancels the first
	receive(t, s.started, "second follow")
	if got := receive(t, s.ended, "cancel"); got != idA {
		t.Errorf("%s was cancelled, want %s", got, idA)
	}
	a.key("esc")
	if got := receive(t, s.ended, "cancel by Esc"); got != idB {
		t.Errorf("%s was cancelled, want %s", got, idB)
	}
	a.waitFor("no note", all(has("say something"), lacks("opening", "VIEWING")))

	a.openChild(2, 0)
	receive(t, s.started, "follow")
	if !a.drain(wait) {
		t.Error("Drain timed out")
	}
	receive(t, s.ended, "cancel by Drain")
}

func TestCtrlCOnTheListOnlyClosesIt(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	src.emit(&agentturn.RunStart{RunID: "run1"})
	a.waitFor("the main run", lacks("○ idle"))
	a.key("ctrl+x")
	a.waitFor("the list", has("no agents or background work yet"))
	a.key("ctrl+c")
	a.waitFor("closed", all(has("say something"), lacks("no agents or")))
	if n := ctl.count(); n != 0 || a.quitted() {
		t.Errorf("%d intents, quit %v", n, a.quitted())
	}
}

func TestShiftTabInAViewOfAnotherSessionChangesNoMode(t *testing.T) {
	ctl := &intents{}
	a := newViewApp(t, &handSource{}, ctl.act)
	a.resize(160, 30)
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.openChild(1, 0)
	a.waitFor("the child", has("VIEWING", "child answer"))
	a.key("shift+tab")
	a.waitFor("the note", has("the mode is the main session's: esc first"))
	a.key("ctrl+x")
	a.key("shift+tab")
	a.key("esc")
	a.key("esc")
	if n := ctl.count(); n != 0 {
		t.Fatalf("%d intents from the view", n)
	}
	a.key("shift+tab")
	if _, ok := ctl.next(t, 1).(client.NextMode); !ok {
		t.Error("no NextMode on the live view")
	}
}

func TestABranchViewListsTheMainSessionsChildren(t *testing.T) {
	a, _ := branched(t)
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.key("ctrl+t")
	a.waitFor("the tree", has("agent: r2"))
	a.press("down", "enter")
	a.waitFor("the branch", has("VIEWING branch"))
	a.key("ctrl+x")
	a.waitFor("the list", has("nothing is running", "spawn-1", "last worked "))
}

// Views of another session list what the record marks hidden only when the
// client was asked to, followed or read.
func TestViewsHonourWithHidden(t *testing.T) {
	for _, shown := range []bool{false, true} {
		for _, follows := range []bool{false, true} {
			t.Run(fmt.Sprintf("hidden %v, followed %v", shown, follows), func(t *testing.T) {
				var opts []tui.Option
				if shown {
					opts = append(opts, tui.WithHidden())
				}
				var wrap func(client.Record) client.Record
				if !follows {
					wrap = func(r client.Record) client.Record { return snapshots{r} }
				}
				a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))), wrap, nil, opts...)
				a.exchange("one", "r1")
				id, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
				ended(t, done)
				no := false
				e := agentsession.NewItemEntry(openresponses.UserText("a hidden reminder"))
				e.Visible = &no
				if _, err := a.store.Append(a.ctx, id, e); err != nil {
					t.Fatal(err)
				}
				a.openChild(1, 0)
				s := a.waitFor("the child", has("VIEWING", "child answer"))
				if got := strings.Contains(s, "a hidden reminder"); got != shown {
					t.Errorf("the hidden item is shown: %v, want %v\n%s", got, shown, s)
				}
			})
		}
	}
}

func TestAPendingPermissionIsStillAnsweredAfterTheList(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	askAbout(src, "run1", "c1")
	a.waitFor("the panel", has("Permission requested"))
	a.key("ctrl+x")
	a.waitFor("the list", all(has("no agents or background work yet"), lacks("Permission requested")))
	a.send(tea.KeyPressMsg{Code: 'y', Text: "y"}) // the list takes no answer
	a.key("esc")
	a.waitFor("the panel again", has("Permission requested"))
	if n := ctl.count(); n != 0 {
		t.Fatalf("%d intents from the list", n)
	}
	a.typeText("y")
	if _, ok := ctl.next(t, 1).(client.Answer); !ok {
		t.Error("no answer was sent")
	}
}

// hushed is a record whose follows of the sessions in mute never yield.
type hushed struct {
	client.Record
	mute func(id string) bool
}

func (h hushed) FollowSession(ctx context.Context, id string, from agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	if h.mute(id) {
		return func(func(agentsession.Change, error) bool) { <-ctx.Done() }
	}
	return h.Record.(client.SessionFollower).FollowSession(ctx, id, from)
}

// Follows that never yield give their loading slots up, so the others are
// read.
func TestFollowsThatNeverYieldStarveNoOther(t *testing.T) {
	var fifth atomic.Value
	mute := func(id string) bool { s, _ := fifth.Load().(string); return id != s }
	a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))),
		func(r client.Record) client.Record { return hushed{r, mute} }, nil,
		tui.WithChildLoad(50*time.Millisecond), tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	id, done := a.child("spawn-read", "brief", say(nil, nil, "answer"))
	ended(t, done)
	fifth.Store(id)
	// Linked after it, so followed, and loading, ahead of it.
	for _, name := range []string{"mute-1", "mute-2", "mute-3", "mute-4"} {
		_, done := a.child(name, "brief", say(nil, nil, "answer"))
		ended(t, done)
	}
	a.key("ctrl+x")
	// It was linked first, so the cursor goes past the others to it.
	a.press("down", "down", "down", "down")
	a.waitFor("the fifth read", func(s string) bool { return strings.Contains(lineWith(s, "spawn-read"), "last worked ") })
	// The cursor settled, on the top row, with four still silent.
	a.key("up")
	a.waitFor("a cursor that moves", func(s string) bool { return strings.Contains(s, "▶") })
}

// failing is a record whose follows yield the snapshot and then fail.
type failing struct{ client.Record }

func (f failing) FollowSession(ctx context.Context, id string, from agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(yield func(agentsession.Change, error) bool) {
		for ch, err := range f.Record.(client.SessionFollower).FollowSession(ctx, id, from) {
			if yield(ch, err) {
				yield(agentsession.Change{}, errors.New("the disk went"))
			}
			return
		}
	}
}

func TestAChildWhoseFollowFailedStoppedUpdating(t *testing.T) {
	g := newGates()
	a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))),
		func(r client.Record) client.Record { return failing{r} }, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-run", "brief", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	a.key("ctrl+x")
	a.waitFor("stopped", all(has("spawn-run", "stopped updating", "nothing is running"), lacks("running now")))
	a.key("enter")
	a.waitFor("it opens", has("VIEWING spawn-run"))
}

// A remote callee's session that is not there is not one that starts.
func TestARemoteCalleeWithNoSessionHereIsNotStarting(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "r1")))
	a.exchange("one", "r1")
	link := agentsession.NewPeerLink("call_9", agentsession.Callee{URL: "https://agents.example/a2a", Task: "t", Session: "elsewhere"})
	if _, err := a.store.Append(a.ctx, a.rec.SessionID(), link); err != nil {
		t.Fatal(err)
	}
	a.key("ctrl+x")
	a.waitFor("cannot be read", all(has("cannot be read here"), lacks("starting")))
}

// A forked child's inherited runs are its parent's: before its own run it
// has none.
func TestAForkedChildsInheritedRunsAreNotItsOwn(t *testing.T) {
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	if _, err := a.rec.ForkChild(a.ctx, "forked", ""); err != nil {
		t.Fatal(err)
	}
	// One that ran says it ended, so the list has read by then.
	_, done := a.child("spawn-done", "brief", say(nil, nil, "answer"))
	ended(t, done)
	a.key("ctrl+x")
	s := a.waitFor("both read", func(s string) bool {
		f := lineWith(s, "forked")
		return f != "" && !strings.Contains(f, "linked ") && strings.Contains(lineWith(s, "spawn-done"), "last worked ")
	})
	if f := lineWith(s, "forked"); !strings.Contains(f, "has not run") {
		t.Errorf("the fork's row is %q", f)
	}
}

func TestEscCancelsOnlyTheOpenThatWaits(t *testing.T) {
	var quiet atomic.Bool
	a, _, idB := watchedApp(t, func(r client.Record) client.Record {
		return hushed{r, func(string) bool { return quiet.Load() }}
	})
	a.openChild(2, 1)
	a.waitFor("child a", has("VIEWING", "a-answer"))
	quiet.Store(true)
	a.deeper("child b", idB)
	a.waitFor("the note", has("opening child b"))
	a.key("esc")
	a.waitFor("only the open given up", all(has("VIEWING", "a-answer"), lacks("opening")))
	a.key("esc")
	a.waitFor("up", all(has("say something"), lacks("VIEWING")))
}
