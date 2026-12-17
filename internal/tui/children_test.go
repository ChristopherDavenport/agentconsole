package tui_test

import (
	"context"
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
	a.waitFor("an empty list", has("children of this session", "no peers or sub-agents yet", "children: up/down select, enter watch it (read only), esc back"))
	a.key("ctrl+x")
	a.waitFor("closed", all(has("r1", "say something"), lacks("children of")))

	// The going one is linked first, and still listed first.
	a.child("spawn-run", "brief-run", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	_, done := a.child("spawn-done", "brief-done", say(nil, nil, "done answer"))
	ended(t, done)
	a.typeText("half")
	a.key("ctrl+x")
	s := a.waitFor("the states", has("running ", "ended "))
	run, over := rowOf(s, "spawn-run"), rowOf(s, "spawn-done")
	if run < 0 || over < 0 || run > over {
		t.Fatalf("order: the running child at %d, the ended one at %d:\n%s", run, over, s)
	}
	if l := lineWith(s, "spawn-run"); !strings.Contains(l, "▶") || !strings.Contains(l, "running ") {
		t.Errorf("the running row is %q", l)
	}
	if l := lineWith(s, "spawn-done"); !strings.Contains(l, "ended ") {
		t.Errorf("the ended row is %q", l)
	}

	// One linked while the list is open appears, and one that ends changes.
	_, done = a.child("spawn-late", "brief-late", say(nil, nil, "late answer"))
	ended(t, done)
	a.waitFor("the new child, read", func(s string) bool { return strings.Contains(lineWith(s, "spawn-late"), "ended ") })
	g.release("mid")
	s = a.waitFor("the run over", all(has("spawn-run"), lacks("running ")))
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
	a.waitFor("the list", has("running "))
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
	a.waitFor("the list", all(has("parent", "ended "), lacks("grand")))
	a.key("enter")
	a.waitFor("the child", has("VIEWING parent", "parent answer"))
	a.key("ctrl+x")
	a.waitFor("its children", has("children of parent", "grand", "ended "))
	// ctrl+c goes back to the view, and cancels nothing.
	a.key("ctrl+c")
	a.waitFor("the view", all(has("VIEWING parent", "parent answer"), lacks("children of")))
	a.key("ctrl+x")
	a.waitFor("its children", has("grand", "ended "))
	a.key("enter")
	a.waitFor("the grandchild", has("VIEWING grand", "grand answer"))
	a.key("esc")
	a.waitFor("the child", has("VIEWING parent", "parent answer"))
	a.key("esc")
	a.waitFor("live", all(has("r1", "say something"), lacks("VIEWING")))
	// It opens from the tree and the keys screen too.
	a.key("ctrl+t")
	a.key("ctrl+x")
	a.waitFor("from the tree", has("children of this session"))
	a.key("esc")
	a.key("f1")
	a.key("ctrl+x")
	a.waitFor("from the keys", has("children of this session"))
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
	s = a.waitFor("the list", has("reviewer", "ended "))
	if l := lineWith(s, "reviewer"); !strings.Contains(l, "main") || !strings.Contains(l, "ended ") || strings.Contains(l, "\x1b") {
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
	s := a.waitFor("the list", has("ended "))
	if l := lineWith(s, "a long"); !strings.Contains(l, "…") || !strings.Contains(l, "ended ") {
		t.Errorf("the row is %q", l)
	}
}

// reads is a record that counts the reads of other sessions.
type reads struct {
	client.Record
	n *atomic.Int64
}

func (r reads) Read(ctx context.Context, id string) (*agentsession.Session, error) {
	if id != "" {
		r.n.Add(1)
	}
	return r.Record.Read(ctx, id)
}

func TestNoReadGoesOnOnceTheListIsClosed(t *testing.T) {
	g := newGates()
	var n atomic.Int64
	a := newAppRecord(t, nil, plainKit(cfgWith(say(nil, nil, "r1"))),
		func(r client.Record) client.Record { return reads{r, &n} }, nil, tui.WithChildRefresh(refresh))
	t.Cleanup(func() { g.release("mid") })
	a.exchange("one", "r1")
	a.child("spawn-run", "brief-run", say(g, map[int]string{0: "mid"}, "run ", "answer"))
	g.arrive(t, "mid")
	a.key("ctrl+x")
	a.waitFor("the list", has("running "))
	// The running child is read again and again.
	deadline := time.Now().Add(wait)
	for n.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("%d reads", n.Load())
		}
		time.Sleep(refresh)
	}
	a.key("esc")
	time.Sleep(5 * refresh) // one in flight may finish
	before := n.Load()
	time.Sleep(10 * refresh)
	if after := n.Load(); after != before {
		t.Errorf("%d reads after the list closed", after-before)
	}
}

func TestAPendingPermissionIsStillAnsweredAfterTheList(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	askAbout(src, "run1", "c1")
	a.waitFor("the panel", has("Permission requested"))
	a.key("ctrl+x")
	a.waitFor("the list", all(has("children of this session"), lacks("Permission requested")))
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
