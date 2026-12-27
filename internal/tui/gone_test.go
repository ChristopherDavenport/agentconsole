package tui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentturn"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// goneApp is the program over a source played by hand, its panels settling for a
// second on clock.
func goneApp(t *testing.T, opts ...tui.Option) (*app, *handSource, *intents, *fakeClock) {
	t.Helper()
	src, ctl := &handSource{}, &intents{}
	clock := &fakeClock{now: time.Now()}
	return newViewApp(t, src, ctl.act, append([]tui.Option{tui.WithPanelSettle(time.Second), tui.WithClock(clock.Now)}, opts...)...), src, ctl, clock
}

// none fails the test when an intent was sent, or is on its way.
func none(t *testing.T, a *app, ctl *intents, when string) {
	t.Helper()
	a.mu.Lock()
	answered := a.m.Answered()
	a.mu.Unlock()
	if answered || ctl.count() != 0 {
		t.Fatalf("%s: sent %+v", when, ctl.next(t, 1))
	}
}

const (
	goneQuestion   = "the question went away: what you typed was not sent (enter or esc to go on)"
	gonePermission = "the permission went away: what you typed was not sent (enter or esc to go on)"
)

// What is typed for a question goes with it when it closes by itself: not to
// the next question, not to the agent, whether the person stops or types on.
func TestWhatIsTypedForAQuestionGoesWithIt(t *testing.T) {
	for _, c := range []struct{ name, key, prompt, end string }{
		{"a reason", "n", "Reason for refusing", "enter"},
		{"a note", "a", "A note with the answer", "esc"},
	} {
		for _, other := range []bool{true, false} {
			name := c.name + ", and no other question"
			if other {
				name = c.name + ", and another question"
			}
			t.Run(name, func(t *testing.T) {
				a, src, ctl, clock := goneApp(t)
				a.typeText("a draft")
				src.emit(asksAbout("q1", "c1"))
				if other {
					src.emit(asksAbout("q2", "c2"))
				}
				a.waitFor("the question", has("asks q1"))
				clock.Add(2 * time.Second)
				a.typeText(c.key)
				a.typeText("because it")
				a.waitFor("the text", has(c.prompt, "because it"))
				src.emit(&agentturn.QuestionClosed{ID: "q1"})
				s := a.waitFor("that it went away", all(has(goneQuestion), lacks("asks q1")))
				if strings.Contains(s, "because") || strings.Contains(s, c.prompt) || !strings.Contains(inputLine(s), "a draft") {
					t.Errorf("after the question went away:\n%s", s)
				}
				if other != strings.Contains(s, "asks q2") {
					t.Errorf("the other question:\n%s", s)
				}
				// The person has not looked up yet, and types on, for longer than
				// a panel settles, and with pauses as long.
				for i := range 6 {
					a.typeText("yan")
					a.key("enter")
					clock.Add(time.Duration(700*(1+i%2)) * time.Millisecond)
				}
				none(t, a, ctl, "typing on")
				if s := a.screen(); !strings.Contains(s, goneQuestion) || !strings.HasSuffix(strings.TrimSpace(inputLine(s)), "a draft") {
					t.Errorf("after typing on:\n%s", s)
				}
				// Then they do. The key that ends the line does only that.
				clock.Add(2 * time.Second)
				a.key(c.end)
				none(t, a, ctl, "the key that ends the line")
				if s := a.screen(); strings.Contains(s, "went away") {
					t.Errorf("the line stayed:\n%s", s)
				}
				if other {
					a.typeText("y")
					none(t, a, ctl, "a y at once after the line")
					clock.Add(2 * time.Second)
					a.typeText("y")
					if r, ok := ctl.next(t, 1).(client.Reply); !ok || r.ID != "q2" || r.Answer.Note != "" {
						t.Errorf("answered %+v", r)
					}
					return
				}
				a.typeText(" more")
				a.key("enter")
				if p, ok := ctl.next(t, 1).(client.Prompt); !ok {
					t.Errorf("sent %+v", p)
				}
			})
		}
	}
}

// A refusal's reason for a permission goes with the permission too, as a run
// that starts takes it away, and a permission of the same call ID asked later is
// a new one.
func TestWhatIsTypedForAPermissionGoesWithIt(t *testing.T) {
	for _, key := range []string{"n", "s"} {
		t.Run(key, func(t *testing.T) {
			a, src, ctl, clock := goneApp(t)
			askAbout(src, "run1", "c1")
			a.waitFor("the permission", has("Permission requested"))
			clock.Add(2 * time.Second)
			a.typeText(key)
			a.typeText("because")
			a.waitFor("the text", has("Reason for refusing", "because"))
			src.emit(&agentturn.RunStart{RunID: "run2"})
			s := a.waitFor("that it went away", all(has(gonePermission), lacks("Permission requested")))
			if strings.Contains(s, "because") {
				t.Errorf("the reason stayed:\n%s", s)
			}
			a.typeText("y")
			a.key("enter")
			none(t, a, ctl, "typing on")
			src.emit(&agentturn.RunEnd{RunID: "run2", Reason: agentturn.ReasonDone})
			askAbout(src, "run3", "c1")
			s = a.waitFor("the later permission", has("Permission requested", "[y] approve"))
			if strings.Contains(s, "Reason for") || strings.Contains(s, "because") {
				t.Errorf("the reason came to the later permission:\n%s", s)
			}
			a.typeText("y")
			a.key("enter")
			none(t, a, ctl, "as the later one came up")
		})
	}
}

// A question that comes while a permission's refusal is being typed waits: the
// keys are the reason's, and none of them answers it.
func TestAQuestionWaitsForTheReasonBeingTyped(t *testing.T) {
	a, src, ctl, clock := goneApp(t)
	askAbout(src, "run1", "c1")
	a.waitFor("the permission", has("Permission requested"))
	clock.Add(2 * time.Second)
	a.typeText("n")
	a.typeText("no, ")
	src.emit(asksAbout("q1", "c9"))
	until(t, "the question to have come", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.m.Questions() == 1
	})
	a.typeText("any other way")
	s := a.screen()
	if !strings.Contains(s, "Reason for refusing") || !strings.Contains(s, "no, any other way") || strings.Contains(s, "asks q1") {
		t.Fatalf("the reason being typed:\n%s", s)
	}
	none(t, a, ctl, "typing the reason")
	clock.Add(2 * time.Second)
	a.key("enter")
	if r, ok := ctl.next(t, 1).(client.Answer); !ok || len(r.Calls) != 1 || r.Calls[0].Reason != "no, any other way" {
		t.Errorf("answered %+v", r)
	}
	a.waitFor("the question", has("asks q1", "[y] allow"))
}

// An ID used again is another question: nothing typed for the first, no key
// pressed for it and no answer it had is the second's. The feed shows the close
// between them; a model that does not is no different.
func TestAnIDUsedAgainIsAnotherQuestion(t *testing.T) {
	again := func() *agentturn.Question {
		q := asksAbout("q1", "c2")
		q.Elicitation.Message = "asks something else"
		return q
	}
	for name, swap := range map[string]func(*app, *handSource){
		"its close seen": func(a *app, src *handSource) { src.emit(&agentturn.QuestionClosed{ID: "q1"}, again()) },
		"at once": func(a *app, _ *handSource) {
			a.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{*again()}}})
		},
	} {
		t.Run(name+", while a reason is typed", func(t *testing.T) {
			a, src, ctl, clock := goneApp(t)
			src.emit(asksAbout("q1", "c1"))
			a.waitFor("the question", has("asks q1"))
			clock.Add(2 * time.Second)
			a.typeText("nbecause")
			swap(a, src)
			s := a.waitFor("the second", has("asks something else"))
			if strings.Contains(s, "because") || !strings.Contains(s, goneQuestion) || !strings.Contains(s, "[y] allow") {
				t.Errorf("the second question:\n%s", s)
			}
			a.key("enter")
			clock.Add(2 * time.Second)
			a.key("enter")
			none(t, a, ctl, "enter")
		})
		t.Run(name+", as y is pressed", func(t *testing.T) {
			a, src, ctl, clock := goneApp(t)
			src.emit(asksAbout("q1", "c1"))
			a.waitFor("the question", has("asks q1"))
			clock.Add(2 * time.Second)
			swap(a, src)
			a.waitFor("the second", has("asks something else"))
			a.typeText("y")
			none(t, a, ctl, "a y for the first")
		})
		t.Run(name+", once the first was answered", func(t *testing.T) {
			a, src, ctl, clock := goneApp(t)
			src.emit(asksAbout("q1", "c1"))
			a.waitFor("the question", has("asks q1"))
			clock.Add(2 * time.Second)
			a.typeText("y")
			ctl.next(t, 1)
			swap(a, src)
			a.waitFor("the second is asked", has("asks something else"))
		})
	}
}

// A person typing a line as a panel comes up may take longer over it than the
// panel settles: it takes an answer only after a pause.
func TestAPanelWaitsForAPauseInTheTyping(t *testing.T) {
	a, src, ctl, clock := goneApp(t)
	a.typeText("sta")
	src.emit(asksAbout("q1", "c1"))
	a.waitFor("the question", has("asks q1"))
	for _, r := range "y any way" {
		clock.Add(300 * time.Millisecond)
		a.typeText(string(r))
		a.screen()
	}
	none(t, a, ctl, "typing on")
	if s := a.screen(); !strings.Contains(inputLine(s), "stay any way") {
		t.Errorf("the line being typed:\n%s", s)
	}
	clock.Add(2 * time.Second)
	a.typeText("y")
	if _, ok := ctl.next(t, 1).(client.Reply); !ok {
		t.Error("a y after the pause is no answer")
	}
}

// The confirmation of a saved rule is for the panel it was begun on: a question
// that comes between ends it, and the next Enter saves nothing.
func TestAConfirmationEndsWhenAQuestionComes(t *testing.T) {
	a, src, ctl, clock := goneApp(t, tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "rm(build)", Saved: true}
	}))
	askAbout(src, "run1", "c1")
	a.waitFor("the offer", has("[A] and save it"))
	clock.Add(2 * time.Second)
	a.typeText("A")
	a.waitFor("the confirmation", has("Save rm(build)"))
	src.emit(asksAbout("q1", "c9"))
	a.waitFor("the question", has("asks q1"))
	src.emit(&agentturn.QuestionClosed{ID: "q1"})
	s := a.waitFor("the permission again", has("Permission requested"))
	if strings.Contains(s, "Save rm(build)") {
		t.Errorf("the confirmation is still there:\n%s", s)
	}
	clock.Add(2 * time.Second)
	a.key("enter")
	none(t, a, ctl, "enter")
}

// An intent the controller refuses drops the reason being typed, and the rest of
// it is no answer to the panel that is then back.
func TestTheRestOfAReasonDroppedIsNoAnswer(t *testing.T) {
	a, src, ctl, clock := goneApp(t)
	askAbout(src, "run1", "c1")
	a.waitFor("the permission", has("Permission requested"))
	clock.Add(2 * time.Second)
	a.typeText("nbecause it is m")
	a.send(tui.IntentDone("abort", errors.New("no run")))
	a.waitFor("the panel back", all(has("[y] approve", "what you typed was not sent (enter or esc to go on)"), lacks("because")))
	a.typeText("y")
	clock.Add(2 * time.Second)
	a.typeText("y way")
	a.key("enter")
	none(t, a, ctl, "typing on")
	clock.Add(2 * time.Second)
	a.key("enter")
	a.waitFor("why", has("abort: no run"))
	if s := a.screen(); !strings.Contains(s, "[y] approve") {
		t.Errorf("a key of the reason chose:\n%s", s)
	}
}
