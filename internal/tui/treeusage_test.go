package tui_test

import (
	"context"
	"errors"
	"iter"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// perThousand prices a call at a dollar for each thousand tokens it sent.
func perThousand(_ string, u openresponses.Usage) (float64, bool) {
	return float64(u.InputTokens) / 1000, true
}

// The tokens and the cost are the tree's: a child's calls join the
// session's, and so do a grandchild's.
func TestTheStatusLineSumsTheSessionsItControls(t *testing.T) {
	a := newAppWith(t, cfgWith(usageSay(1000, 100, "r1")), nil, nil, tui.WithChildRefresh(refresh), tui.WithCost(perThousand))
	a.exchange("one", "r1")
	a.waitFor("the session alone", has("1.0k↑ / 100↓", "$1.00"))

	_, done := a.child("spawn-a", "brief", usageSay(2000, 200, "a answer"))
	ended(t, done)
	a.waitFor("the child's calls", has("3.0k↑ / 300↓", "$3.00"))

	spawn := agenttool.New("spawn", "starts a child", func(ctx context.Context, _ textArgs) (string, error) {
		cctx, err := a.rec.StartChild(ctx, "grand")
		if err != nil {
			return "", err
		}
		cfg := cfgWith(usageSay(4000, 400, "grand answer"))
		ag := agentturn.New(cfg)
		ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
			a.rec.Observe(ctx, ev)
			return nil
		})
		if _, err := ag.Prompt(cctx, openresponses.UserText("grand brief")); err != nil {
			return "", err
		}
		return "spawned" + loudPad, nil
	})
	_, done = a.childWith([]agenttool.Tool{spawn}, "spawn-b", "parent brief",
		callTool("c1", "spawn", `{"text":"x"}`), usageSay(8000, 800, "parent answer"))
	ended(t, done)
	a.waitFor("the grandchild's too", has("15.0k↑ / 1.5k↓", "$15.00"))
}

// A fork child opens with its parent's line: its figures are its own
// calls, not the prefix again.
func TestAForkChildsInheritedPrefixIsNotCountedTwice(t *testing.T) {
	a := newAppWith(t, cfgWith(usageSay(1000, 100, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	cctx, err := a.rec.ForkChild(a.ctx, "forked", "")
	if err != nil {
		t.Fatal(err)
	}
	ag := agentturn.New(cfgWith(usageSay(500, 50, "fork answer")))
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	if _, err := ag.Prompt(cctx, openresponses.UserText("fork brief")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the fork's own calls once", has("1.5k↑ / 150↓"))
	time.Sleep(100 * time.Millisecond)
	if s := a.screen(); !has("1.5k↑ / 150↓")(s) {
		t.Errorf("the total changed:\n%s", s)
	}
}

// A child sent more work writes no new link in its parent: its follow
// goes on, and the total follows it.
func TestAChildThatContinuesUpdatesTheTotal(t *testing.T) {
	a := newAppWith(t, cfgWith(usageSay(1000, 100, "r1")), nil, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	cctx, err := a.rec.StartChild(a.ctx, "again")
	if err != nil {
		t.Fatal(err)
	}
	ag := agentturn.New(cfgWith(usageSay(2000, 200, "first"), usageSay(3000, 300, "second")))
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	if _, err := ag.Prompt(cctx, openresponses.UserText("one")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the first run", has("3.0k↑ / 300↓"))
	if _, err := ag.Prompt(cctx, openresponses.UserText("two")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the second", has("6.0k↑ / 600↓"))
}

// broken is a record whose follows of other sessions fail at once.
type broken struct {
	client.Record
	tried *atomic.Int64
}

func (b broken) FollowSession(ctx context.Context, id string, _ agentsession.Cursor) iter.Seq2[agentsession.Change, error] {
	return func(yield func(agentsession.Change, error) bool) {
		b.tried.Add(1)
		yield(agentsession.Change{}, errors.New("the disk went"))
	}
}

// A child that cannot be read, and a callee that published no session
// here, add nothing to the total and say nothing on the line.
func TestAnUnreadableChildChangesNothingAndShowsNoError(t *testing.T) {
	var tried atomic.Int64
	a := newAppRecord(t, nil, plainKit(cfgWith(usageSay(1000, 100, "r1"))),
		func(r client.Record) client.Record { return broken{r, &tried} }, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	_, done := a.child("spawn-a", "brief", usageSay(2000, 200, "a answer"))
	ended(t, done)
	link := agentsession.NewPeerLink("call_9", agentsession.Callee{URL: "https://agents.example/a2a", Task: "t", Session: "elsewhere"})
	if _, err := a.store.Append(a.ctx, a.rec.SessionID(), link); err != nil {
		t.Fatal(err)
	}
	until(t, "the follows tried", func() bool { return tried.Load() >= 2 })
	time.Sleep(100 * time.Millisecond)
	s := a.screen()
	if !has("1.0k↑ / 100↓")(s) || !lacks("3.0k", "the disk went", "cannot be read")(s) {
		t.Errorf("the line:\n%s", s)
	}
}

// plain is a record that cannot follow another session.
type plain struct{ client.Record }

// A record that cannot follow is read: when the children change, and
// when the session's run ends.
func TestTheTotalOfARecordThatCannotFollowIsRead(t *testing.T) {
	a := newAppRecord(t, nil, plainKit(cfgWith(usageSay(1000, 100, "r1"), usageSay(1000, 100, "r2"))),
		func(r client.Record) client.Record { return plain{r} }, nil, tui.WithChildRefresh(refresh))
	a.exchange("one", "r1")
	_, done := a.child("spawn-a", "brief", usageSay(2000, 200, "a answer"))
	ended(t, done)
	// The child ended after it was linked: the next end of a run reads it.
	a.exchange("two", "r2")
	a.waitFor("the child read", has("4.0k↑ / 400↓"))
}
