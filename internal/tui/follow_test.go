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
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// child starts a child of the app's session, as a host runs one, and
// prompts it with brief on a goroutine: its session is written by the
// app's recorder as it runs. It returns the child's session and a channel
// closed once its run is over.
func (a *app) child(spawnID, brief string, steps ...step) (string, <-chan struct{}) {
	a.t.Helper()
	return a.childWith([]agenttool.Tool{upperTool(nil)}, spawnID, brief, steps...)
}

// childWith is child with the child's own tools.
func (a *app) childWith(tools []agenttool.Tool, spawnID, brief string, steps ...step) (string, <-chan struct{}) {
	a.t.Helper()
	ctx, cancel := context.WithCancel(a.ctx)
	cctx, err := a.rec.StartChild(ctx, spawnID)
	if err != nil {
		a.t.Fatal(err)
	}
	cfg := cfgWith(steps...)
	cfg.Tools = tools
	ag := agentturn.New(cfg)
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := ag.Prompt(cctx, openresponses.UserText(brief)); err != nil && ctx.Err() == nil {
			a.t.Errorf("the child's run: %v", err)
		}
	}()
	a.t.Cleanup(func() { cancel(); <-done })
	return agentsession.SpawnedSessionID(a.rec.SessionID(), spawnID), done
}

func ended(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("the child's run did not end")
	}
}

// openChild opens a child from the tree: the last link listed, or the one
// back above it. The links follow the branches.
func (a *app) openChild(links, back int) {
	a.t.Helper()
	a.key("ctrl+t")
	a.waitFor("the links", func(s string) bool { return strings.Count(s, "subsession: ") >= links })
	for range 8 {
		a.key("down")
	}
	for range back {
		a.key("up")
	}
	a.key("enter")
}

// drain is the model's Drain, as a host calls it once the program ends.
func (a *app) drain(timeout time.Duration) bool { return a.m.Drain(timeout) }

// deeper opens a session over the view shown, one level down.
func (a *app) deeper(title, sessionID string) {
	a.mu.Lock()
	cmd := a.m.OpenDeeper(title, sessionID)
	a.mu.Unlock()
	a.run(cmd)
}

// numbered is n lines, "tag-00" and on.
func numbered(tag string, n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("%s-%02d", tag, i)
	}
	return strings.Join(lines, "\n")
}

// A child's record is written while its run goes, so a view that follows
// it shows its items before the run ends, and each later one as it lands.
func TestOpeningARunningChildFollowsItsRecord(t *testing.T) {
	g := newGates()
	a := newApp(t, cfgWith(say(nil, nil, "r1")))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-1", "the brief", callTool("c1", "upper", `{"text":"abc"}`),
		say(g, map[int]string{0: "mid"}, "child ", "answer"))
	g.arrive(t, "mid")

	a.openChild(1, 0)
	a.waitFor("the running child", all(
		has("VIEWING subsession", "the brief", "upper", "· running ", "(read only; esc: back)", "read only: esc back, tab detail"),
		lacks("child answer", "c: continue", "say something")))
	a.typeText("zzz")

	g.release("mid")
	a.waitFor("the later item, the run over", all(
		has("VIEWING subsession", "the brief", "child answer", "· ended "),
		lacks("· running ", "zzz")))
}

func TestAFollowedChildKeepsTheScroll(t *testing.T) {
	for _, up := range []bool{false, true} {
		t.Run(fmt.Sprintf("scrolled up %v", up), func(t *testing.T) {
			g := newGates()
			a := newApp(t, cfgWith(say(nil, nil, "r1")))
			t.Cleanup(func() { g.release("mid") })
			a.exchange("one", "r1")
			a.resize(100, 14)
			a.child("spawn-1", numbered("row", 40), callTool("c1", "upper", `{"text":"abc"}`),
				say(g, map[int]string{0: "mid"}, "child ", "answer"))
			g.arrive(t, "mid")
			a.openChild(1, 0)
			// It opens where it grows.
			a.waitFor("the child's end", all(has("VIEWING", "upper"), lacks("row-00")))
			if up {
				a.key("ctrl+home")
				a.waitFor("the top", has("row-00"))
			}
			g.release("mid")
			s := a.waitFor("the run over", has("· ended "))
			if up && (!strings.Contains(s, "row-00") || strings.Contains(s, "child answer")) {
				t.Errorf("the scroll moved:\n%s", s)
			}
			if !up && !strings.Contains(s, "child answer") {
				t.Errorf("the view did not stay at the bottom:\n%s", s)
			}
		})
	}
}

// middle is the conversation's first rows, under the status line.
func middle(screen string) string {
	lines := strings.Split(screen, "\n")
	return strings.Join(lines[1:min(6, len(lines))], "\n")
}

func TestEscFromAChildRestoresTheLiveView(t *testing.T) {
	for _, scrolled := range []bool{false, true} {
		t.Run(fmt.Sprintf("scrolled up %v", scrolled), func(t *testing.T) {
			a := newApp(t, cfgWith(say(nil, nil, numbered("main", 40))))
			a.submit("one")
			a.waitFor("the answer", has("main-39", "idle"))
			a.resize(100, 16)
			_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
			ended(t, done)
			a.typeText("half")
			if scrolled {
				a.press("ctrl+p", "ctrl+home")
			}
			before := a.waitFor("before", has("> half"))

			a.openChild(1, 0)
			a.waitFor("the child", has("VIEWING", "child answer"))
			a.key("esc")
			after := a.waitFor("the live view", all(has("> half"), lacks("VIEWING")))
			if middle(before) != middle(after) {
				t.Errorf("the scroll or the cursor changed:\n%s\n---\n%s", before, after)
			}
			if scrolled {
				// The cursor's row is still selected, at the bottom.
				a.key("ctrl+end")
				if s := a.screen(); !strings.Contains(s, "▶") {
					t.Errorf("the cursor is gone:\n%s", s)
				}
			}
		})
	}
}

func TestViewsStackOneLevelAtATime(t *testing.T) {
	g := newGates()
	a := newApp(t, cfgWith(say(nil, nil, "r1")))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-a", "brief-a", callTool("c1", "upper", `{"text":"abc"}`),
		say(g, map[int]string{0: "mid"}, "a-", "answer"))
	g.arrive(t, "mid")
	idB, done := a.child("spawn-b", "brief-b", say(nil, nil, "b-answer"))
	ended(t, done)

	a.openChild(2, 1)
	a.waitFor("the first level", has("VIEWING subsession", "brief-a"))
	a.press("ctrl+p", "ctrl+p")
	cursorA := lineWith(a.waitFor("the cursor", has("▶")), "▶")

	a.deeper("child b", idB)
	a.waitFor("the second level", all(has("VIEWING child b", "brief-b", "b-answer"), lacks("brief-a")))
	a.key("esc")
	s := a.waitFor("back one level", all(has("VIEWING subsession", "brief-a"), lacks("brief-b")))
	if got := lineWith(s, "▶"); got != cursorA {
		t.Errorf("the cursor's row is %q, want %q", got, cursorA)
	}
	// It is followed again: what lands now shows.
	g.release("mid")
	a.waitFor("the level followed again", has("a-answer", "· ended "))
	a.key("esc")
	a.waitFor("the live view", all(has("r1", "say something"), lacks("VIEWING", "brief-a")))

	// The tree opened from a view replaces the whole stack.
	a.openChild(2, 1)
	a.waitFor("the first level", has("VIEWING subsession", "brief-a"))
	a.deeper("child b", idB)
	a.waitFor("the second level", has("VIEWING child b"))
	a.openChild(2, 0)
	a.waitFor("the other child", all(has("VIEWING subsession", "brief-b"), lacks("brief-a")))
	a.key("esc")
	a.waitFor("the live view", all(has("r1", "say something"), lacks("VIEWING")))
}

func TestCtrlCInAChildViewOnlyGoesBack(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	src.emit(&agentturn.RunStart{RunID: "run1"})
	a.waitFor("the main run", lacks("○ idle"))

	a.openChild(1, 0)
	a.waitFor("the child", has("VIEWING", "child answer"))
	a.key("ctrl+c")
	a.waitFor("back", lacks("VIEWING", "child answer"))

	// From the tree of a child view it leaves the tree, then the view.
	a.openChild(1, 0)
	a.waitFor("the child", has("VIEWING"))
	a.key("ctrl+t")
	a.key("ctrl+c")
	a.waitFor("the child again", has("VIEWING"))
	a.key("ctrl+c")
	a.waitFor("back", lacks("VIEWING"))

	// The main session's permission shows over a child too.
	a.openChild(1, 0)
	a.waitFor("the child", has("VIEWING"))
	src.emit(&agentturn.RunEnd{RunID: "run1", Reason: agentturn.ReasonDone})
	askAbout(src, "run2", "c1")
	a.waitFor("the wait", has("the main session waits for your answer | VIEWING"))
	a.typeText("y")
	a.key("ctrl+c")
	a.waitFor("the permission", all(has("Permission requested"), lacks("VIEWING")))

	if n := ctl.count(); n != 0 || a.quitted() {
		t.Errorf("ctrl+c in a child view sent %d intents, quit %v", n, a.quitted())
	}
}

func TestAMainQuestionShowsOverAChildAndIsAnsweredAfterEsc(t *testing.T) {
	g := newGates()
	ask := agenttool.New("ask", "asks", func(ctx context.Context, _ textArgs) (string, error) {
		if err := g.hold(ctx, "ask"); err != nil {
			return "", err
		}
		elicit, ok := agenttool.ElicitorFrom(ctx)
		if !ok {
			return "", errors.New("no elicitor")
		}
		if _, err := elicit(ctx, agenttool.Elicitation{Message: "a tool asks: continue?"}); err != nil {
			return "", err
		}
		return "answered", nil
	})
	cfg := cfgWith(callTool("c1", "ask", `{"text":"x"}`), say(nil, nil, "main done"))
	cfg.Tools = []agenttool.Tool{ask}
	a := newApp(t, cfg)
	a.submit("go")
	g.arrive(t, "ask")
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.openChild(1, 0)
	a.waitFor("the child", all(has("VIEWING", "child answer"), lacks("waits")))

	g.release("ask")
	a.waitFor("the wait in the banner", all(has("the main session waits for your answer | VIEWING"), lacks("Question")))
	a.resize(50, 30)
	a.waitFor("on a narrow line", has("the main session waits for your answer"))
	a.resize(100, 30)
	a.typeText("y") // the view is read only: this answers nothing
	a.key("esc")
	a.waitFor("the panel", has("Question", "a tool asks: continue?"))
	a.typeText("y")
	a.waitFor("the answer taken", has("main done", "idle"))
}

// watched is a record whose follows of other sessions the test sees end,
// and can fail: closing fail fails every follow that goes with err, the
// view's and the tree's usage follow of the same session alike, since the
// record cannot tell them apart.
type watched struct {
	client.Record
	ended chan string
	fail  chan struct{}
	err   error
}

func (w *watched) FollowSession(ctx context.Context, id string, from agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(yield func(agentsession.Change, error) bool) {
		// Only a follow that read its session is seen to end: the tree's
		// usage follow may try a child before its session is there, and
		// tries again.
		read := false
		defer func() {
			if read {
				w.ended <- id
			}
		}()
		next, stop := context.WithCancel(ctx)
		defer stop()
		// The store's snapshot, then nothing until the test fails it.
		for ch, err := range w.Record.(client.SessionFollower).FollowSession(next, id, from) {
			read = err == nil
			if !yield(ch, err) {
				return
			}
			break
		}
		select {
		case <-w.fail:
			yield(agentsession.Change{}, w.err)
		case <-ctx.Done():
		}
	}
}

// watchedApp is an app over a record w wraps, with a finished child.
func watchedApp(t *testing.T, wrap func(client.Record) client.Record) (*app, string, string) {
	t.Helper()
	cfg := cfgWith(say(nil, nil, "r1"))
	a := newAppRecord(t, nil, plainKit(cfg), wrap, nil)
	a.exchange("one", "r1")
	idA, done := a.child("spawn-a", "brief-a", say(nil, nil, "a-answer"))
	ended(t, done)
	idB, done := a.child("spawn-b", "brief-b", say(nil, nil, "b-answer"))
	ended(t, done)
	return a, idA, idB
}

func TestLeavingAViewCancelsItsFollow(t *testing.T) {
	w := &watched{ended: make(chan string, 16), fail: make(chan struct{})}
	a, idA, idB := watchedApp(t, func(r client.Record) client.Record { w.Record = r; return w })
	cancelled := func(want string) {
		t.Helper()
		select {
		case got := <-w.ended:
			if got != want {
				t.Fatalf("the follow of %s ended, want %s", got, want)
			}
		case <-time.After(wait):
			t.Fatalf("the follow of %s was not cancelled", want)
		}
	}

	a.openChild(2, 1)
	a.waitFor("child a", has("VIEWING", "a-answer"))
	a.deeper("child b", idB) // opening another
	a.waitFor("child b", has("VIEWING child b", "b-answer"))
	cancelled(idA)
	a.key("esc") // leaving
	cancelled(idB)
	a.waitFor("child a", has("a-answer"))
	a.key("esc")
	cancelled(idA)
	a.waitFor("live", lacks("VIEWING"))

	// What the first follow sends late changes nothing, on the live view
	// or on another's.
	late := view.Model{Session: idA, Rows: []view.Row{{EntryID: "late", Item: openresponses.UserText("late-row")}}}
	a.send(tui.FollowUpdate(1, late))
	a.openChild(2, 0)
	a.waitFor("child b", has("VIEWING", "b-answer"))
	a.send(tui.FollowUpdate(1, late))
	if s := a.screen(); strings.Contains(s, "late-row") || !strings.Contains(s, "b-answer") {
		t.Errorf("a late update was applied:\n%s", s)
	}
}

func TestAFailedFollowKeepsWhatIsShownAndSaysSo(t *testing.T) {
	w := &watched{ended: make(chan string, 16), fail: make(chan struct{})}
	a, _, _ := watchedApp(t, func(r client.Record) client.Record { w.Record = r; return w })
	a.openChild(2, 0)
	a.waitFor("child b", has("VIEWING", "b-answer"))
	w.err = errors.New("the disk\x1b\nwent")
	close(w.fail)
	a.waitFor("the failure", has("stopped updating: the disk", "went", "b-answer", "(read only; esc: back)"))
}

// snapshots is a record that reads other sessions and cannot follow them.
type snapshots struct{ client.Record }

func TestARecordThatCannotFollowOpensASnapshot(t *testing.T) {
	g := newGates()
	a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))), func(r client.Record) client.Record { return snapshots{r} }, nil)
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	_, done := a.child("spawn-1", "the brief", callTool("c1", "upper", `{"text":"abc"}`),
		say(g, map[int]string{0: "mid"}, "child ", "answer"))
	g.arrive(t, "mid")
	a.openChild(1, 0)
	a.waitFor("the snapshot", all(has("VIEWING", "the brief", "(read only; esc: back)"), lacks("· running ", "child answer")))
	g.release("mid")
	ended(t, done)
	if s := a.screen(); strings.Contains(s, "child answer") {
		t.Errorf("a snapshot changed:\n%s", s)
	}
}

// shifted is a clock the test moves ahead of the wall clock, which the
// record's entries are stamped on.
type shifted struct{ by atomic.Int64 }

func (c *shifted) now() time.Time          { return time.Now().Add(time.Duration(c.by.Load())) }
func (c *shifted) forward(d time.Duration) { c.by.Add(int64(d)) }

// A run with no end entry that has written nothing for long is not taken
// to go: a process that died leaves none. When entries land it goes again.
func TestAQuietRunWithNoEndIsNotRunning(t *testing.T) {
	g := newGates()
	clock := &shifted{}
	a := newAppWith(t, cfgWith(say(nil, nil, "r1")), nil, nil, tui.WithClock(clock.now))
	t.Cleanup(func() { g.release("mid"); g.release("end") })
	a.exchange("one", "r1")
	a.child("spawn-1", "the brief", callTool("c1", "upper", `{"text":"abc"}`),
		say(g, map[int]string{0: "mid"}, "child ", "answer"))
	g.arrive(t, "mid")
	a.openChild(1, 0)
	a.waitFor("running", has("VIEWING", "upper", "· running "))

	clock.forward(3 * time.Hour)
	a.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	a.waitFor("quiet", all(has("· no end recorded, quiet 3h"), lacks("· running ")))

	// Back to a clock the next entry is fresh on.
	clock.forward(-3 * time.Hour)
	a.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	a.waitFor("running again", has("· running "))
	g.release("mid")
	a.waitFor("ended", has("child answer", "· ended "))
}

// deaf is a record whose follows do not heed their context.
type deaf struct {
	client.Record
	release chan struct{}
}

func (d deaf) FollowSession(_ context.Context, id string, from agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(yield func(agentsession.Change, error) bool) {
		for ch, err := range d.Record.(client.SessionFollower).FollowSession(context.Background(), id, from) {
			yield(ch, err)
			break
		}
		<-d.release
	}
}

func TestDrainDoesNotWaitForAFollowThatIgnoresItsContext(t *testing.T) {
	release := make(chan struct{})
	a, _, _ := watchedApp(t, func(r client.Record) client.Record { return deaf{r, release} })
	t.Cleanup(func() { close(release) })
	a.openChild(2, 0)
	a.waitFor("child b", has("VIEWING", "b-answer"))

	const timeout = 300 * time.Millisecond
	start := time.Now()
	if !a.m.Drain(timeout) {
		t.Error("Drain reports a run going")
	}
	if took := time.Since(start); took < timeout || took > wait {
		t.Errorf("Drain took %v, want about %v", took, timeout)
	}
}

func TestCtrlCCopiesASelectionInAChildView(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "r1")))
	a.exchange("one", "r1")
	_, done := a.child("spawn-1", "the brief", say(nil, nil, "child answer"))
	ended(t, done)
	a.openChild(1, 0)
	a.waitFor("the child", has("VIEWING", "child answer"))
	a.drag("child answer", 0, 4)
	a.key("ctrl+c")
	if got := a.copied(); len(got) == 0 || !strings.Contains(got[len(got)-1], "ch") {
		t.Errorf("copied %q", got)
	}
	if s := a.screen(); !strings.Contains(s, "VIEWING") {
		t.Errorf("ctrl+c with a selection left the view:\n%s", s)
	}
}

// A fork's origin that has gone on elsewhere opens on the line ending at
// the fork point, which a follow of its head would not show: a snapshot.
func TestAForksOriginOffItsHeadStaysASnapshot(t *testing.T) {
	var originID string
	var store agentsession.Store
	add := func(ctx context.Context, parent, text string) string {
		t.Helper()
		e := agentsession.NewItemEntry(openresponses.UserText(text))
		e.Parent = parent
		id, err := store.Append(ctx, originID, e)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	var away string
	start := func(ctx context.Context, s agentsession.Store) (*session.Recorder, error) {
		store = s
		origin, err := store.Create(ctx, agentsession.Header{Records: agentsession.AllRecords})
		if err != nil {
			return nil, err
		}
		originID = origin.ID()
		root := add(ctx, "", "origin question")
		base := add(ctx, root, "origin fork point")
		away = add(ctx, root, "origin elsewhere")
		rec, _, err := session.Start(ctx, store, agentsession.Header{Records: agentsession.AllRecords, ParentSession: originID, Base: base})
		return rec, err
	}
	a := newAppOn(t, cfgWith(), start)
	a.waitFor("the fork's prefix", has("origin fork point"))
	a.key("ctrl+t")
	a.waitFor("the origin in the tree", has("origin: session"))
	for range 4 {
		a.key("down")
	}
	a.key("enter")
	a.waitFor("the origin at the fork point", all(has("VIEWING origin", "origin fork point"), lacks("origin elsewhere")))
	add(a.ctx, away, "origin later")
	time.Sleep(200 * time.Millisecond) // a follow would have brought it by now
	if s := a.screen(); strings.Contains(s, "origin elsewhere") || strings.Contains(s, "origin later") {
		t.Errorf("the snapshot at the fork point was followed:\n%s", s)
	}
}
