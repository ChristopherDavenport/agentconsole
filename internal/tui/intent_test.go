package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// handSource is an event source the test feeds by hand: no agent.
type handSource struct {
	mu    sync.Mutex
	subs  map[int]func(context.Context, agentturn.Event) error
	n     int
	state agentturn.State
}

func (s *handSource) Subscribe(fn func(context.Context, agentturn.Event) error) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == nil {
		s.subs = map[int]func(context.Context, agentturn.Event) error{}
	}
	s.n++
	id := s.n
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
	}
}

func (s *handSource) State() agentturn.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// emit delivers evs to every subscriber, keeping State's Running in step
// with the runs they start and end.
func (s *handSource) emit(evs ...agentturn.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range evs {
		switch ev.(type) {
		case *agentturn.RunStart:
			s.state.Running = true
		case *agentturn.RunEnd:
			s.state.Running = false
		}
		for _, fn := range s.subs {
			_ = fn(context.Background(), ev)
		}
	}
}

// intents is a controller that keeps what it is sent, and refuses it
// while refuse is set.
type intents struct {
	mu     sync.Mutex
	got    []client.Intent
	refuse error
	// dropErr refuses a Drop; block, when set, holds a Queue after it is
	// recorded until it is closed (holdQueue).
	dropErr error
	block   chan struct{}
}

func (c *intents) act(_ context.Context, in client.Intent) error {
	c.mu.Lock()
	c.got = append(c.got, in)
	err, block := c.refuse, c.block
	if _, ok := in.(client.Drop); ok && c.dropErr != nil {
		err = c.dropErr
	}
	c.mu.Unlock()
	if _, ok := in.(client.Queue); ok && block != nil {
		<-block
	}
	return err
}

// holdQueue holds every Queue the controller is sent after it is recorded,
// until the returned release is called (once; a cleanup calls it too).
func (c *intents) holdQueue() (release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan struct{})
	c.block = ch
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

// refuseDrop makes the controller refuse every Drop with err.
func (c *intents) refuseDrop(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropErr = err
}

func (c *intents) setRefuse(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refuse = err
}

// count is the number of intents sent so far.
func (c *intents) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.got)
}

// next waits for the n-th intent (from 1) and returns it.
func (c *intents) next(t *testing.T, n int) client.Intent {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		c.mu.Lock()
		if len(c.got) >= n {
			in := c.got[n-1]
			c.mu.Unlock()
			return in
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("intent %d never sent", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// newViewApp is the TUI over a record of an empty session, src and act:
// a view with no agent behind it.
func newViewApp(t *testing.T, src client.Source, act client.Controller, opts ...tui.Option) *app {
	t.Helper()
	return newViewAppOf(t, src, act, nil, opts...)
}

// newViewAppOf is newViewApp with a view made with vopts.
func newViewAppOf(t *testing.T, src client.Source, act client.Controller, vopts []view.Option, opts ...tui.Option) *app {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	store, err := jsonl.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := session.Start(ctx, store, agentsession.Header{Records: agentsession.AllRecords})
	if err != nil {
		t.Fatal(err)
	}
	record, err := client.RecordOf(rec)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{t: t, ctx: ctx, cancel: cancel, store: store, rec: rec, record: record}
	a.m = tui.New(ctx, record, src, act, append([]tui.Option{tui.WithPanelSettle(0), tui.ShortArmed}, opts...)...)
	a.wait = tui.Attach(ctx, record, src, a.send, vopts...)
	t.Cleanup(func() {
		cancel()
		a.wait()
		a.wg.Wait()
		if err := store.Close(); err != nil {
			t.Errorf("close the store: %v", err)
		}
	})
	a.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	return a
}

// askAbout plays a run that ends asking about one call.
func askAbout(src *handSource, run, callID string) {
	call := &openresponses.FunctionCall{CallID: callID, Name: "rm", Arguments: `{"path":"build"}`}
	d := &agentturn.ToolDecision{Action: agentturn.Defer, Reason: "approval required by rm"}
	src.emit(
		&agentturn.RunStart{RunID: run},
		&agentturn.ToolStart{RunID: run, CallID: callID, Name: "rm", Args: json.RawMessage(call.Arguments), Decision: d},
		&agentturn.ToolEnd{RunID: run, CallID: callID, Name: "rm", Deferred: true, Reason: d.Reason},
		&agentturn.RunEnd{RunID: run, Reason: agentturn.ReasonInputRequired,
			Pending: []agentturn.PendingCall{{Call: call, Reason: agentturn.PendingDeferred, Decision: d}}},
	)
}

// TestTheViewSendsIntentsAndHoldsNoControl: the client with no agent at
// all, fed events by hand. What the user does leaves as intents to the
// controller, and a refusal is shown; what follows is what the events
// say.
func TestTheViewSendsIntentsAndHoldsNoControl(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	n := 0
	next := func() client.Intent { n++; return ctl.next(t, n) }

	// A prompt the controller refuses: the refusal is shown, and nothing
	// is going.
	ctl.setRefuse(errors.New("busy elsewhere"))
	a.submit("hi")
	if in, ok := next().(client.Prompt); !ok || len(in.Items) != 1 {
		t.Fatalf("intent = %#v, want the prompt", in)
	}
	a.waitFor("the refusal", has("run: busy elsewhere", "idle"))
	ctl.setRefuse(nil)

	// A permission approved: y gives Answer with the call approved.
	askAbout(src, "run1", "c1")
	a.waitFor("the permission", has("Permission requested (1/1): rm", "approval required by rm"))
	a.typeText("y")
	in, ok := next().(client.Answer)
	if !ok || len(in.Calls) != 1 || in.Calls[0] != (client.CallAnswer{CallID: "c1", Verdict: client.VerdictApprove}) {
		t.Fatalf("intent = %#v, want c1 approved once", in)
	}

	// Refused with a reason: a refusal carrying it, the run to go on.
	askAbout(src, "run2", "c2")
	a.waitFor("the second permission", has("Permission requested (1/1): rm"))
	a.typeText("n")
	a.typeText("too risky")
	a.key("enter")
	in, ok = next().(client.Answer)
	if !ok || len(in.Calls) != 1 || in.Calls[0] != (client.CallAnswer{CallID: "c2", Verdict: client.VerdictRefuse, Reason: "too risky"}) {
		t.Fatalf("intent = %#v, want c2 refused with the reason", in)
	}

	// A question allowed with a note: Reply with accept and the note.
	src.emit(&agentturn.RunStart{RunID: "run3"}, &agentturn.Question{ID: "q1", RunID: "run3",
		Elicitation: agenttool.Elicitation{Message: "may it write notes.md?"}})
	a.waitFor("the question", has("Question (1/1)", "may it write notes.md?"))
	a.typeText("a")
	a.typeText("only the notes")
	a.key("enter")
	if in, ok := next().(client.Reply); !ok || in.ID != "q1" || in.Answer.Action != agenttool.ActionAccept || in.Answer.Note != "only the notes" || in.Answer.By != agenttool.ByHuman {
		t.Fatalf("intent = %#v, want q1 accepted with the note", in)
	}
	src.emit(&agentturn.QuestionClosed{ID: "q1", RunID: "run3"})

	// A line typed while the run goes: a steer.
	a.waitFor("the run going", all(has("waiting"), lacks("Question (1/1)")))
	a.submit("also this")
	if in, ok := next().(client.Queue); !ok || in.Mode != agentturn.QueueSteer || len(in.Items) != 1 {
		t.Fatalf("intent = %#v, want a steer", in)
	}

	// The abort key: Drop, then Abort, and the view goes idle when the
	// run's end says so, not before.
	a.key("ctrl+c")
	if _, ok := next().(client.Drop); !ok {
		t.Fatalf("intent %d is not a drop", n)
	}
	if _, ok := next().(client.Abort); !ok {
		t.Fatalf("intent %d is not an abort", n)
	}
	a.waitFor("aborting", has("aborting"))
	src.emit(&agentturn.RunEnd{RunID: "run3", Reason: agentturn.ReasonAborted, Err: context.Canceled})
	a.waitFor("idle again", all(has("idle"), lacks("aborting")))
}

// TestTheSaveConfirmGoesOnAnyOtherKey: a key that the client handles
// before the panel (Tab cycling the pane, Esc closing it) still cancels
// A's confirmation, so the Enter after it saves no rule (#41).
func TestTheSaveConfirmGoesOnAnyOtherKey(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	offer := func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "bash(go test:*)", Saved: true}
	}
	a := newViewApp(t, src, ctl.act, tui.WithGrantOffer(offer))
	askAbout(src, "run1", "c1")
	a.waitFor("the offer", has("[A] and save it"))

	// A, then Tab: the pane opens and the confirmation goes.
	a.typeText("A")
	a.waitFor("the confirmation", has("beyond this session?"))
	a.key("tab")
	a.waitFor("the confirmation gone", all(has("[A] and save it"), lacks("beyond this session?")))
	a.key("enter")

	// A, then Esc with the pane open: the pane closes and the
	// confirmation goes.
	a.typeText("A")
	a.waitFor("the confirmation", has("beyond this session?"))
	a.key("esc")
	a.waitFor("the confirmation gone", all(has("[A] and save it"), lacks("beyond this session?")))
	a.key("enter")

	// Neither Enter answered: the first answer is the y after them.
	a.typeText("y")
	in, ok := ctl.next(t, 1).(client.Answer)
	if !ok || len(in.Calls) != 1 || in.Calls[0] != (client.CallAnswer{CallID: "c1", Verdict: client.VerdictApprove}) {
		t.Fatalf("intent = %#v, want c1 approved once, nothing saved", in)
	}
}

// TestThePanelOffersTheHostsGrant: with a host that offers a rule, the
// panel shows it beside a and A, and a sends the approval with a session
// grant of that rule; A asks to confirm before it saves the grant beyond
// the session, so one slip saves nothing; with no rule offered the panel
// offers only once (#41). n refuses and lets the run go on, s refuses and
// stops it, each with a reason (#42).
func TestThePanelOffersTheHostsGrant(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	offer := func(_ context.Context, p view.Permission) client.GrantOffer {
		if p.CallID == "c1" {
			return client.GrantOffer{Rule: "bash(go test:*)", Saved: true}
		}
		return client.GrantOffer{}
	}
	a := newViewApp(t, src, ctl.act, tui.WithGrantOffer(offer))
	n := 0
	next := func() client.Intent { n++; return ctl.next(t, n) }

	askAbout(src, "run1", "c1")
	a.waitFor("the offer", has("Permission requested (1/1): rm", "[a] always bash(go test:*) this session", "[A] and save it", "[n] refuse", "[s] refuse and stop"))
	a.typeText("a")
	in, ok := next().(client.Answer)
	want := client.CallAnswer{CallID: "c1", Verdict: client.VerdictApprove, Grant: client.GrantSession, Rule: "bash(go test:*)"}
	if !ok || len(in.Calls) != 1 || in.Calls[0] != want {
		t.Fatalf("intent = %#v, want c1 approved with a session grant", in)
	}

	// No rule offered: no a or A, and neither does anything.
	askAbout(src, "run2", "c2")
	s := a.waitFor("the plain panel", all(has("Permission requested (1/1): rm", "[y] approve"), lacks("[a]", "[A]")))
	a.typeText("a")
	a.typeText("A")
	if s2 := a.screen(); !strings.Contains(s2, "[y] approve") || strings.Contains(s2, "beyond this session") {
		t.Fatalf("a or A answered with no rule offered:\n%s\nwas\n%s", s2, s)
	}

	// s refuses and stops, with a reason.
	a.typeText("s")
	a.waitFor("the stop's reason", has("Reason for refusing and stopping the run"))
	a.typeText("I will do it")
	a.key("enter")
	in, ok = next().(client.Answer)
	if !ok || len(in.Calls) != 1 || in.Calls[0] != (client.CallAnswer{CallID: "c2", Verdict: client.VerdictStop, Reason: "I will do it"}) {
		t.Fatalf("intent = %#v, want c2 refused and stopped", in)
	}

	// A alone saves nothing: it asks to confirm, and any key but Enter
	// goes back to the panel, answering nothing.
	askAbout(src, "run3", "c1")
	a.waitFor("the offer again", has("[A] and save it"))
	a.typeText("A")
	a.waitFor("the confirmation", all(has("Save bash(go test:*) beyond this session?", "Enter saves it"), lacks("[y] approve")))
	a.typeText("y")
	a.waitFor("the panel again", all(has("[A] and save it", "[y] approve"), lacks("beyond this session?")))
	if got := ctl.count(); got != n {
		t.Fatalf("%d intents after A and a key that is not Enter, want %d: nothing answered", got, n)
	}

	// A, then Enter, saves the grant.
	a.typeText("A")
	a.waitFor("the confirmation", has("Save bash(go test:*) beyond this session?"))
	a.key("enter")
	in, ok = next().(client.Answer)
	want.Grant = client.GrantSaved
	if !ok || len(in.Calls) != 1 || in.Calls[0] != want {
		t.Fatalf("intent = %#v, want c1 approved with a saved grant", in)
	}
}
