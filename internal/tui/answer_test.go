package tui_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// waits plays a child whose run stops for the person to allow its call callID.
func waits(ctx context.Context, a *app, spawnID, callID string) {
	a.t.Helper()
	cctx, err := a.rec.StartChild(ctx, spawnID)
	if err != nil {
		a.t.Fatal(err)
	}
	cfg := cfgWith(callTool(callID, "upper", `{"text":"abc"}`))
	cfg.Tools = []agenttool.Tool{upperTool(nil)}
	cfg.BeforeToolCall = func(context.Context, agentturn.ToolCallInfo) (*agentturn.ToolDecision, error) {
		return &agentturn.ToolDecision{Action: agentturn.Defer, Reason: "may I?"}, nil
	}
	ag := agentturn.New(cfg)
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	if _, err := ag.Prompt(cctx, openresponses.UserText("brief of "+spawnID)); err != nil {
		a.t.Fatal(err)
	}
}

// asksAbout is the question id about the call callID.
func asksAbout(id, callID string) *agentturn.Question {
	return &agentturn.Question{ID: id, Call: &agentturn.AskedCall{CallID: callID, Name: "write", Args: json.RawMessage(`{}`)},
		Elicitation: agenttool.Elicitation{Message: "asks " + id}}
}

// answerApp is the program over children that wait for the calls c1, c2 and c3,
// "one", "two" and "three", with the questions evs open and the panel settling
// for a second on clock.
func answerApp(t *testing.T, evs ...agentturn.Event) (*app, *handSource, *intents, *fakeClock) {
	t.Helper()
	src, ctl := &handSource{}, &intents{}
	clock := &fakeClock{now: time.Now()}
	a := newViewApp(t, src, ctl.act, tui.WithChildRefresh(refresh), tui.WithPanelSettle(time.Second), tui.WithClock(clock.Now))
	for i, name := range []string{"one", "two", "three"} {
		waits(a.ctx, a, name, "c"+string(rune('1'+i)))
	}
	src.emit(evs...)
	return a, src, ctl, clock
}

// at opens the list and puts the cursor on the row of the child name.
func at(a *app, name string) {
	a.t.Helper()
	a.key("ctrl+x")
	a.waitFor("the list", all(has("▶", "one ", "two ", "three "), lacks("linked ")))
	for range 3 {
		a.key("up")
	}
	for range 3 {
		if strings.Contains(lineWith(a.screen(), "▶"), "▶ "+name+" ") {
			return
		}
		a.key("down")
	}
	a.t.Fatalf("no row of %s:\n%s", name, a.screen())
}

// Enter on one that waits goes to its question, ahead of the ones before it,
// which stay open in their order once it is answered.
func TestEnterOnOneThatWaitsAsksItsQuestionFirst(t *testing.T) {
	a, src, ctl, clock := answerApp(t, asksAbout("q1", "c1"), asksAbout("q2", "c2"), asksAbout("q3", "else/c3"))
	a.waitFor("the first question", has("Question (1/3)", "asks q1"))
	at(a, "two")
	if s := a.screen(); !strings.Contains(s, "enter answer") {
		t.Errorf("the keys do not say what enter does:\n%s", s)
	}
	a.key("enter")
	s := a.screen()
	if !strings.Contains(s, "Question (2/3)") || !strings.Contains(s, "asks q2") || strings.Contains(s, "VIEWING") || !strings.Contains(s, "> say something") {
		t.Fatalf("not the row's question in the conversation:\n%s", s)
	}
	clock.Add(2 * time.Second)
	a.typeText("y")
	if r, ok := ctl.next(t, 1).(client.Reply); !ok || r.ID != "q2" || r.Answer.Action != agenttool.ActionAccept {
		t.Fatalf("answered %+v", r)
	}
	a.waitFor("the first again", has("Question (1/3)", "asks q1"))
	src.emit(&agentturn.QuestionClosed{ID: "q2"})
	a.waitFor("the others in order", has("Question (1/2)", "asks q1"))

	// The question of the third is about a call the row does not know: the
	// first open one is asked, not the read-only view.
	at(a, "three")
	if s := a.screen(); !strings.Contains(s, "enter go to the questions") {
		t.Errorf("the keys say whose question it is:\n%s", s)
	}
	a.key("enter")
	if s := a.screen(); !strings.Contains(s, "asks q1") || strings.Contains(s, "VIEWING") {
		t.Errorf("not the first open question:\n%s", s)
	}

	// With none open the row opens the child, and the keys say so.
	src.emit(&agentturn.QuestionClosed{ID: "q1"}, &agentturn.QuestionClosed{ID: "q3"})
	a.waitFor("no question", lacks("Question ("))
	at(a, "two")
	if s := a.screen(); strings.Contains(s, "enter answer") || !strings.Contains(s, "enter watch an agent") || strings.Contains(s, "running now") {
		t.Errorf("the keys with no question open:\n%s", s)
	}
	a.key("enter")
	a.waitFor("the child", has("VIEWING two"))
	if n := ctl.count(); n != 1 {
		t.Errorf("%d intents were sent, want the one answer", n)
	}
}

// Esc leaves the question gone to, open and unanswered, for the first in order.
func TestEscLeavesTheQuestionGoneTo(t *testing.T) {
	a, _, ctl, clock := answerApp(t, asksAbout("q1", "c1"), asksAbout("q2", "c2"))
	at(a, "two")
	a.key("enter")
	a.waitFor("its question", has("Question (2/2)", "asks q2"))
	clock.Add(2 * time.Second)
	a.key("esc")
	a.waitFor("the first", has("Question (1/2)", "asks q1"))
	a.typeText("y") // it has just been drawn
	if s := a.screen(); !strings.Contains(s, "asks q1") {
		t.Errorf("the first was answered as it came up:\n%s", s)
	}
	none(t, a, ctl, "a y as it came up")
}

// Keys pressed in haste on the way to a question are not its answer: neither
// before it was drawn, however long that takes, nor just after, and they are not
// left in the input. It holds for the one question open too, which was drawn
// long ago, before the list covered it.
func TestHasteOnTheWayToAQuestionAnswersNothing(t *testing.T) {
	for name, open := range map[string][]agentturn.Event{
		"the one asked already": {asksAbout("q1", "c1")},
		"another":               {asksAbout("q0", "c0"), asksAbout("q1", "c1")},
		"none of the row's":     {asksAbout("q0", "c0")},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, ctl, clock := answerApp(t, open...)
			a.waitFor("the question", has("Question (1/"))
			clock.Add(time.Minute)
			at(a, "one")
			a.setBlind(true)
			haste := func(when string) {
				t.Helper()
				for _, k := range []string{"enter", "y", "a", "n", "enter"} {
					if len(k) == 1 {
						a.typeText(k)
					} else {
						a.key(k)
					}
				}
				none(t, a, ctl, when)
			}
			a.key("enter")
			haste("before it was drawn")
			clock.Add(time.Minute)
			haste("a minute on, still not drawn")
			a.setBlind(false)
			s := a.screen()
			if !strings.Contains(s, "[y] allow") || strings.Contains(s, "Reason for") || !strings.Contains(s, "> say something") {
				t.Fatalf("the question as it is first drawn:\n%s", s)
			}
			haste("just drawn")
			clock.Add(2 * time.Second)
			if s := a.screen(); !strings.Contains(s, "> say something") {
				t.Errorf("a key was left in the input:\n%s", s)
			}
			a.typeText("y")
			if _, ok := ctl.next(t, 1).(client.Reply); !ok {
				t.Error("a key pressed after it settled is no answer")
			}
		})
	}
}

// A refusal's reason being typed for one question is not sent to another: it is
// dropped on the way there, and the draft it stood over comes back.
func TestAReasonHalfTypedIsNoAnswerToTheQuestionGoneTo(t *testing.T) {
	a, _, ctl, clock := answerApp(t, asksAbout("q1", "c1"), asksAbout("q2", "c2"))
	a.waitFor("the first question", has("asks q1"))
	clock.Add(2 * time.Second)
	a.typeText("n")
	a.waitFor("the reason prompt", has("Reason for refusing"))
	a.typeText("because")
	at(a, "two")
	a.key("enter")
	s := a.waitFor("its question", has("asks q2", "[y] allow"))
	if strings.Contains(s, "because") || strings.Contains(s, "Reason for refusing") {
		t.Errorf("the other question's reason is there:\n%s", s)
	}
	clock.Add(2 * time.Second)
	a.key("enter")
	none(t, a, ctl, "enter")
}

// From a view of another session the way is the same: the views are left for the
// live conversation, since no question is answered in one.
func TestEnterOnOneThatWaitsLeavesAView(t *testing.T) {
	a, src, ctl, clock := answerApp(t)
	// A child with a child of its own that waits.
	cctx, err := a.rec.StartChild(a.ctx, "parent")
	if err != nil {
		t.Fatal(err)
	}
	spawn := agenttool.New("spawn", "starts a child", func(ctx context.Context, _ textArgs) (string, error) {
		waits(ctx, a, "grand", "g1")
		return "spawned", nil
	})
	cfg := cfgWith(callTool("s1", "spawn", `{"text":"x"}`), say(nil, nil, "parent answer"))
	cfg.Tools = []agenttool.Tool{spawn}
	ag := agentturn.New(cfg)
	ag.Subscribe(func(ctx context.Context, ev agentturn.Event) error {
		a.rec.Observe(ctx, ev)
		return nil
	})
	if _, err := ag.Prompt(cctx, openresponses.UserText("parent brief")); err != nil {
		t.Fatal(err)
	}
	a.openListed("parent")
	a.key("ctrl+x")
	a.waitFor("its child", func(s string) bool { return strings.Contains(lineWith(s, "grand"), "it waited for an answer") })
	src.emit(asksAbout("q1", "c1"), asksAbout("q2", "g1"))
	a.waitFor("the keys", has("enter answer"))
	a.key("enter")
	s := a.waitFor("the question, live", all(has("Question (2/2)", "asks q2"), lacks("VIEWING")))
	if !strings.Contains(s, "> say something") {
		t.Errorf("not the live conversation:\n%s", s)
	}
	clock.Add(2 * time.Second)
	a.typeText("y")
	if r, ok := ctl.next(t, 1).(client.Reply); !ok || r.ID != "q2" {
		t.Errorf("answered %+v", r)
	}
}

// openListed opens the child named title from the list.
func (a *app) openListed(title string) {
	a.t.Helper()
	a.key("ctrl+x")
	a.waitFor("the list", has(title))
	for range 6 {
		if strings.Contains(lineWith(a.screen(), "▶"), title) {
			a.key("enter")
			a.waitFor("the view", has("VIEWING "+title))
			return
		}
		a.key("down")
	}
	a.t.Fatalf("no row of %s:\n%s", title, a.screen())
}
