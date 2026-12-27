package tui_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The gate of an answer (mayAnswer): a key answers only what the last frame drew
// whole, in the step it drew it in, after a pause.

// rv is a model driven by hand, synchronously: every command runs at once.
type rv struct {
	t     *testing.T
	m     *tui.Model
	ctl   *intents
	clock *fakeClock
}

func newRV(t *testing.T, size bool, opts ...tui.Option) *rv {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	ctl := &intents{}
	clock := &fakeClock{now: time.Now()}
	a.mu.Lock()
	m := tui.New(a.ctx, a.record, &handSource{}, ctl.act, append([]tui.Option{tui.WithPanelSettle(time.Second), tui.WithClock(clock.Now)}, opts...)...)
	a.mu.Unlock()
	r := &rv{t: t, m: m, ctl: ctl, clock: clock}
	if size {
		r.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	}
	return r
}

func (r *rv) send(msg tea.Msg) {
	_, cmd := r.m.Update(msg)
	r.run(cmd)
}

func (r *rv) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		switch msg := msg.(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				r.run(c)
			}
		default:
			if strings.Contains(fmt.Sprintf("%T", msg), "spinner") || strings.Contains(fmt.Sprintf("%T", msg), "Blink") {
				return
			}
			r.send(msg)
		}
	case <-time.After(30 * time.Millisecond): // a tick or a wait: left
	}
}

func (r *rv) keys(s string) {
	for _, c := range s {
		if c == '\r' {
			r.send(tea.KeyPressMsg{Code: tea.KeyEnter})
			continue
		}
		r.send(tea.KeyPressMsg{Code: c, Text: string(c)})
	}
}

func (r *rv) draw() string { return ansi.Strip(r.m.View().Content) }

// none fails the test when anything was sent, or is on its way.
func (r *rv) none(when string) {
	r.t.Helper()
	if r.m.Answered() || r.ctl.count() != 0 {
		r.t.Fatalf("%s: sent %+v", when, r.ctl.next(r.t, 1))
	}
}

func perm(id, args string) view.Permission {
	return view.Permission{CallID: id, Name: "rm", Args: args, Question: "approval required"}
}

// Nothing is answered before the terminal has a size, or while it has none.
func TestNoKeyAnswersBeforeTheFirstFrame(t *testing.T) {
	for _, zero := range []bool{false, true} {
		for name, mod := range map[string]view.Model{
			"a question":   {Questions: []agentturn.Question{*asksAbout("q1", "c1")}},
			"a permission": {Permissions: []view.Permission{perm("c1", `{"path":"/"}`)}},
		} {
			r := newRV(t, false)
			if zero {
				r.send(tea.WindowSizeMsg{})
			}
			r.send(tui.ModelMsg{Model: mod})
			for range 3 {
				r.draw()
				r.clock.Add(2 * time.Second)
				r.keys("yn\ry")
			}
			r.none(name + " never drawn")
			r.send(tea.WindowSizeMsg{Width: 100, Height: 30})
			r.keys("y")
			r.none(name + " not drawn yet")
			r.draw()
			r.clock.Add(2 * time.Second)
			r.keys("y")
			r.ctl.next(t, 1)
		}
	}
}

// The confirmation of a saved rule is a step of its own: drawn, and after a pause.
func TestASavedRuleIsConfirmedOnlyWhereItWasDrawn(t *testing.T) {
	r := newRV(t, true, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "bash(*)", Saved: true}
	}))
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("A\r")
	r.clock.Add(2 * time.Second)
	r.keys("\r")
	r.none("the confirmation not drawn")
	if s := r.draw(); !strings.Contains(s, "Save bash(*)") {
		t.Fatalf("no confirmation:\n%s", s)
	}
	r.keys("\r")
	r.none("the confirmation just drawn")
	r.clock.Add(2 * time.Second)
	r.keys("\r")
	if a, ok := r.ctl.next(t, 1).(client.Answer); !ok || a.Calls[0].Grant != client.GrantSaved || a.Calls[0].CallID != "c1" {
		t.Errorf("sent %+v", a)
	}
}

// A choice offered since the frame is none yet: the key pressed as the rule
// arrives was not pressed for it.
func TestAKeyIsNoAnswerToAChoiceThatJustCame(t *testing.T) {
	offered := make(chan struct{})
	r := newRV(t, true, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		<-offered
		return client.GrantOffer{Rule: "bash(*)"}
	}))
	_, cmd := r.m.Update(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	close(offered)
	r.run(cmd)
	r.keys("a")
	r.none("the rule not drawn")
	if s := r.draw(); !strings.Contains(s, "always bash(*)") {
		t.Fatalf("the rule is not offered:\n%s", s)
	}
	r.clock.Add(2 * time.Second)
	r.keys("a")
	r.ctl.next(t, 1)
}

// A permission of the same call ID with no run seen between.
func TestOtherArgumentsUnderOneIDAreAnotherPermission(t *testing.T) {
	r := newRV(t, true)
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{"path":"build"}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{"path":"/"}`)}}})
	r.keys("y") // not drawn
	r.none("a y for the first approved the second")
}

// An answer given is not that of a later permission of the ID.
func TestAnAnswerIsNotALaterPermissions(t *testing.T) {
	r := newRV(t, true)
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{"path":"build"}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("y")
	r.ctl.next(t, 1)
	r.send(tui.IntentDone("answer", nil))
	// A reset of the record: no run seen, another call under the ID and one more.
	r.send(tui.ModelMsg{Model: view.Model{Turn: view.Turn{RunID: "other"}, Permissions: []view.Permission{perm("c1", `{"path":"/"}`), perm("c2", `{}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("y")
	if r.ctl.count() > 1 {
		t.Errorf("the second answer: %+v", r.ctl.next(t, 2))
	}
}

// Redraws and a resize do not begin the settle again, nor end it early.
func TestRedrawsNeitherRestartNorEndThePause(t *testing.T) {
	r := newRV(t, true)
	q := view.Model{Questions: []agentturn.Question{*asksAbout("q1", "c1")}}
	r.send(tui.ModelMsg{Model: q})
	r.draw()
	for i := range 5 {
		r.clock.Add(300 * time.Millisecond)
		q.Open = []view.Open{{Kind: "task", ID: "t", CallID: "x", What: fmt.Sprint("out ", i)}}
		r.send(tui.ModelMsg{Model: q})
		r.send(tea.WindowSizeMsg{Width: 90 + i, Height: 30})
		r.draw()
	}
	r.keys("y")
	if r.ctl.count() != 1 {
		t.Errorf("after 1.5s of redraws a y is no answer:\n%s", r.draw())
	}
	// And early:
	r2 := newRV(t, true)
	r2.send(tui.ModelMsg{Model: q})
	r2.draw()
	r2.clock.Add(400 * time.Millisecond)
	r2.send(tea.WindowSizeMsg{Width: 80, Height: 20})
	r2.draw()
	r2.keys("y")
	r2.none("a resize ended the settle")
}

// A paste is no answer, as the panel comes or once it settled, and is not sent.
func TestAPasteIsNoAnswer(t *testing.T) {
	r := newRV(t, true)
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{*asksAbout("q1", "c1")}}})
	r.draw()
	r.send(tea.PasteMsg{Content: "y\ny\n"})
	r.clock.Add(2 * time.Second)
	r.send(tea.PasteMsg{Content: "y\n"})
	r.keys("\r")
	r.none("a paste answered or was sent")
}

// A note typed for one question, a pause to think, and typing on.
func TestTheRestOfANoteGoesNowhereAfterAPause(t *testing.T) {
	r := newRV(t, true)
	q1, q2 := *asksAbout("q1", "c1"), *asksAbout("q2", "c2")
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q1, q2}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("aonly in the build dir, ")
	r.draw()
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q2}}}) // q1 was answered elsewhere
	r.draw()
	r.clock.Add(1100 * time.Millisecond) // the person thinks, eyes on the keys
	r.keys("and say why\r")
	r.none("the rest of the note answered the next question")
	// And with no other question: the rest goes to the input, and Enter sends it.
	r = newRV(t, true)
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q1}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("aonly in the build dir, ")
	r.send(tui.ModelMsg{Model: view.Model{}})
	r.draw()
	r.clock.Add(1100 * time.Millisecond)
	r.keys("then delete the rest\r")
	r.none("the rest of the note went to the agent")
}

// The key that leaves the confirmation of a saved rule, as a question comes back
// that the controller refused the answer to, does not answer it.
func TestTheKeyThatLeavesAConfirmationOnlyLeaves(t *testing.T) {
	r := newRV(t, true, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "bash(*)", Saved: true}
	}))
	r.ctl.setRefuse(fmt.Errorf("not now"))
	mod := view.Model{Questions: []agentturn.Question{*asksAbout("q1", "c9")}, Permissions: []view.Permission{perm("c1", `{}`)}}
	_, cmd := r.m.Update(tui.ModelMsg{Model: mod})
	r.run(cmd)
	r.draw()
	r.clock.Add(2 * time.Second)
	_, reply := r.m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"}) // the answer to q1, not yet refused
	s := r.draw()
	if !strings.Contains(s, "Permission requested") {
		t.Fatalf("no permission after the answer:\n%s", s)
	}
	r.clock.Add(2 * time.Second)
	r.keys("A")
	if s = r.draw(); !strings.Contains(s, "Save bash(*)") {
		t.Fatalf("no confirmation:\n%s", s)
	}
	r.clock.Add(2 * time.Second)
	n := r.ctl.count()
	r.run(reply) // the controller refuses the reply: q1 is asked again
	r.keys("y")  // "any other key goes back"
	if r.ctl.count() > n+1 {
		t.Errorf("the key that left the confirmation answered the question that came back, not drawn: %+v", r.ctl.next(t, r.ctl.count()))
	}
	// Once it was drawn, and after a pause, a y answers it.
	r.ctl.setRefuse(nil)
	r.draw()
	r.clock.Add(2 * time.Second)
	n = r.ctl.count()
	r.keys("y")
	if a, ok := r.ctl.next(t, n+1).(client.Reply); !ok || a.ID != "q1" {
		t.Errorf("sent %+v", a)
	}
}

// On the permission's own panel the key only leaves too, whatever it is there,
// and does not go into the input's line.
func TestLeavingAConfirmationChoosesNothing(t *testing.T) {
	for _, key := range []string{"y", "a", "n", "s", "A", "x"} {
		r := newRV(t, true, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
			return client.GrantOffer{Rule: "bash(*)", Saved: true}
		}))
		r.keys("draft")
		r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{}`)}}})
		r.draw()
		r.clock.Add(2 * time.Second)
		r.keys("A")
		r.draw()
		r.clock.Add(2 * time.Second)
		r.keys(key)
		r.none("leaving with " + key)
		if s := r.draw(); !strings.Contains(s, "[y] approve") || strings.Contains(s, "Save bash(*)") || r.m.InputValue() != "draft" {
			t.Errorf("after leaving with %s, the input %q:\n%s", key, r.m.InputValue(), s)
		}
	}
}

func top(frame string, h int) string {
	ls := strings.Split(frame, "\n")
	return strings.Join(ls[:min(len(ls), h)], "\n")
}

// The line that an answer went away says how it is ended, in a small window too,
// and is ended only where it was on the screen.
func TestTheLineThatHoldsTheKeyboardSaysHowItEnds(t *testing.T) {
	for _, size := range [][2]int{{80, 20}, {40, 10}, {40, 6}, {40, 4}, {20, 5}, {12, 4}, {9, 6}} {
		r := newRV(t, true)
		q1, q2 := *asksAbout("q1", "c1"), *asksAbout("q2", "c2")
		r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q1, q2}}})
		r.draw()
		r.clock.Add(2 * time.Second)
		r.keys("abecause")
		r.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q2}}})
		s := top(r.draw(), size[1])
		told := strings.Contains(s, "went away") || strings.Contains(s, "not sent")
		r.clock.Add(2 * time.Second)
		r.keys("\r")
		ended := !strings.Contains(r.draw(), "enter")
		if told != strings.Contains(s, "enter") || !told {
			t.Errorf("%dx%d: the line, and how to end it:\n%s", size[0], size[1], s)
		}
		if ended && !told {
			t.Errorf("%dx%d: the line was ended and was not on the screen", size[0], size[1])
		}
	}
}

// At every width the key that ends the line is the first thing on it, and all of
// the line is there to read, on a window high enough; where not even the short
// one fits, no key is held.
func TestTheLineThatHoldsTheKeyboardAtEveryWidth(t *testing.T) {
	q1, q2 := *asksAbout("q1", "c1"), *asksAbout("q2", "c2")
	gone := func(w, h int, rest ...agentturn.Question) *rv {
		r := newRV(t, true)
		r.send(tui.ModelMsg{Model: view.Model{Questions: append([]agentturn.Question{q1}, rest...)}})
		r.draw()
		r.clock.Add(2 * time.Second)
		r.keys("ano")
		r.send(tea.WindowSizeMsg{Width: w, Height: h})
		r.send(tui.ModelMsg{Model: view.Model{Questions: rest}})
		return r
	}
	r := gone(80, 20, q2)
	for w := 20; w <= 80; w++ {
		r.send(tea.WindowSizeMsg{Width: w, Height: 20})
		s := r.draw()
		if flat := strings.Join(strings.Fields(s), " "); !strings.Contains(flat, goneQuestion) || !strings.Contains(s, "\nenter to go on:") {
			t.Fatalf("at %d columns:\n%s", w, s)
		}
		for _, l := range strings.Split(s, "\n") {
			if ansi.StringWidth(l) > w {
				t.Errorf("at %d a row is %d wide: %q", w, ansi.StringWidth(l), l)
			}
		}
	}
	for _, w := range []int{1, 7, 8, 14, 15, 20, 40} {
		for h := 1; h <= 7; h++ {
			r := gone(w, h)
			held := strings.Contains(top(r.draw(), h), "enter")
			r.clock.Add(2 * time.Second)
			r.keys("x")
			if taken := r.m.InputValue() == "x"; taken == held {
				t.Errorf("%dx%d: how to end it is said: %v, and a key is taken: %v\n%s", w, h, held, taken, r.draw())
			}
			r.keys("\r")
			r.draw()
			r.clock.Add(2 * time.Second)
			if r.keys("\r"); held && strings.Contains(r.draw(), "enter") {
				t.Errorf("%dx%d: enter does not end it:\n%s", w, h, r.draw())
			}
		}
	}
}

// The same permission, now saying that its call may have run: a key pressed before
// that was drawn does not approve it.
func TestAWarningThatItMayHaveRunIsAnotherPermission(t *testing.T) {
	r := newRV(t, true)
	p := perm("c1", `{"path":"build"}`)
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{p}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	p.MayHaveRun = true
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{p}}})
	r.keys("y")
	if r.m.Answered() {
		t.Errorf("approved with the warning that it may have run never drawn:\n%s", r.draw())
	}
}

// Whatever a panel draws of what it asks is in its name, so that no answer is
// one to a part of it that was not drawn.
func TestAllThatAPanelDrawsIsInItsName(t *testing.T) {
	p := perm("c1", `{"path":"build"}`)
	q := *asksAbout("q1", "c1")
	q.Call.Decision = &agentturn.ToolDecision{Subject: "one part"}
	ask := func(change func(*view.Permission, *agentturn.AskedCall, *agenttool.Elicitation)) (view.Model, view.Model) {
		p, q := p, q
		c := *q.Call
		d := *c.Decision
		c.Decision = &d
		q.Call = &c
		change(&p, &c, &q.Elicitation)
		return view.Model{Permissions: []view.Permission{p}}, view.Model{Questions: []agentturn.Question{q}}
	}
	for name, change := range map[string]func(*view.Permission, *agentturn.AskedCall, *agenttool.Elicitation){
		"name": func(p *view.Permission, c *agentturn.AskedCall, _ *agenttool.Elicitation) {
			p.Name, c.Name = "other", "other"
		},
		"args": func(p *view.Permission, c *agentturn.AskedCall, _ *agenttool.Elicitation) {
			p.Args, c.Args = `{"x":1}`, []byte(`{"x":1}`)
		},
		"message": func(p *view.Permission, _ *agentturn.AskedCall, e *agenttool.Elicitation) {
			p.Question, e.Message = "other", "other"
		},
		"subject": func(p *view.Permission, c *agentturn.AskedCall, _ *agenttool.Elicitation) {
			p.Subject, c.Decision.Subject = "another part", "another part"
		},
	} {
		before, other := ask(func(*view.Permission, *agentturn.AskedCall, *agenttool.Elicitation) {})
		after, otherAfter := ask(change)
		for _, m := range [][2]view.Model{{before, after}, {other, otherAfter}} {
			r := newRV(t, true)
			r.send(tui.ModelMsg{Model: m[0]})
			r.draw()
			r.clock.Add(2 * time.Second)
			r.send(tui.ModelMsg{Model: m[1]})
			r.keys("y")
			r.none("another " + name + ", not drawn")
		}
	}
}

// Enter in the field of a reason or a note sends what was chosen on a panel that
// had settled: it needs the field drawn, and no pause of its own.
func TestEnterInAFieldNeedsNoPause(t *testing.T) {
	q := view.Model{Questions: []agentturn.Question{*asksAbout("q1", "c1")}}
	p := view.Model{Permissions: []view.Permission{perm("c1", `{}`)}}
	for _, c := range []struct {
		name string
		mod  view.Model
		key  string
		text string
		want client.Intent
	}{
		{"refuse", q, "n", "", client.Reply{ID: "q1", Answer: agenttool.Answer{Action: agenttool.ActionDecline, By: agenttool.ByHuman}}},
		{"refuse, why", q, "n", "wrong place", client.Reply{ID: "q1", Answer: agenttool.Answer{Action: agenttool.ActionDecline, Note: "wrong place", By: agenttool.ByHuman}}},
		{"a note", q, "a", "only there", client.Reply{ID: "q1", Answer: agenttool.Answer{Action: agenttool.ActionAccept, Note: "only there", By: agenttool.ByHuman}}},
		{"refuse a permission", p, "n", "", client.Answer{Calls: []client.CallAnswer{{CallID: "c1", Verdict: client.VerdictRefuse}}}},
		{"refuse a permission, why", p, "n", "wrong place", client.Answer{Calls: []client.CallAnswer{{CallID: "c1", Verdict: client.VerdictRefuse, Reason: "wrong place"}}}},
		{"stop", p, "s", "enough", client.Answer{Calls: []client.CallAnswer{{CallID: "c1", Verdict: client.VerdictStop, Reason: "enough"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRV(t, true)
			r.send(tui.ModelMsg{Model: c.mod})
			r.draw()
			r.keys(c.key)
			r.none("the choice in haste")
			r.clock.Add(2 * time.Second)
			r.keys(c.key + "\r")
			r.none("the field not drawn")
			r.draw()
			r.keys(c.text + "\r")
			if !r.m.Answered() {
				t.Fatalf("Enter at once was not taken:\n%s", r.draw())
			}
			if got := r.ctl.next(t, 1); !reflect.DeepEqual(got, c.want) {
				t.Errorf("sent %+v, want %+v", got, c.want)
			}
		})
	}
}

// What has no such field keeps its pause: a saved rule's confirmation, and the
// line that the question of a field went away, with another under it.
func TestAFieldsEnterIsNoOthers(t *testing.T) {
	r := newRV(t, true, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "bash(*)", Saved: true}
	}))
	r.send(tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{}`)}}})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("A\r")
	r.none("A and Enter in a burst")
	r.draw()
	r.clock.Add(500 * time.Millisecond)
	r.keys("\r")
	r.none("Enter within the pause of the confirmation")

	q1, q2 := *asksAbout("q1", "c1"), *asksAbout("q2", "c2")
	for name, left := range map[string][]agentturn.Question{"another": {q2}, "none": nil} {
		for _, drawn := range []bool{true, false} {
			r := newRV(t, true)
			r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q1, q2}}})
			r.draw()
			r.clock.Add(2 * time.Second)
			r.keys("n")
			r.draw()
			r.keys("why")
			r.send(tui.ModelMsg{Model: view.Model{Questions: left}})
			if drawn {
				r.draw()
			}
			r.keys("\r")
			r.none("the field's question gone, " + name + " left")
			r.draw()
			r.keys("\r")
			r.none("again, " + name + " left")
		}
	}
}
