package tui_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// secondCtrlCExits presses ctrl+c (or sends the signal) once more and
// wants the program to end.
func secondCtrlCExits(t *testing.T, a *app, signal bool) {
	t.Helper()
	if signal {
		a.send(tui.InterruptMsg{})
	} else {
		a.key("ctrl+c")
	}
	a.waitQuit()
}

// firstCtrlCArms wants the first ctrl+c not to quit and to say a second
// one exits.
func firstCtrlCArms(t *testing.T, a *app) {
	t.Helper()
	a.key("ctrl+c")
	a.waitFor("the exit armed", has("ctrl+c again to exit"))
	if a.quitted() {
		t.Fatal("the first ctrl+c with work in flight quit")
	}
}

// With a run going the first ctrl+c drops the agent's queue, aborts the
// run and does not quit; the second exits, whether a key or a signal.
func TestTheFirstCtrlCCancelsARunAndTheSecondExits(t *testing.T) {
	for _, signal := range []bool{false, true} {
		src := &handSource{}
		ctl := &intents{}
		a := newViewApp(t, src, ctl.act)
		src.emit(&agentturn.RunStart{RunID: "run1"})
		a.waitFor("the run going", has("waiting"))
		firstCtrlCArms(t, a)
		if _, ok := ctl.next(t, 1).(client.Drop); !ok {
			t.Fatalf("the first ctrl+c sent %#v first, want a drop", ctl.next(t, 1))
		}
		if _, ok := ctl.next(t, 2).(client.Abort); !ok {
			t.Fatalf("the first ctrl+c sent %#v second, want an abort", ctl.next(t, 2))
		}
		secondCtrlCExits(t, a, signal)
		if n := ctl.count(); n != 2 {
			t.Errorf("%d intents sent, want the drop and the abort", n)
		}
	}
}

// Any other key between the two disarms the exit: the next ctrl+c
// cancels again instead of quitting.
func TestAnotherKeyDisarmsTheExit(t *testing.T) {
	src := &handSource{}
	a := newViewApp(t, src, (&intents{}).act)
	src.emit(&agentturn.RunStart{RunID: "run1"})
	a.waitFor("the run going", has("waiting"))
	firstCtrlCArms(t, a)
	a.typeText("x")
	a.waitFor("the note gone", lacks("ctrl+c again to exit"))
	firstCtrlCArms(t, a)
	secondCtrlCExits(t, a, false)
}

// With a prompt sent and its run not started yet the first ctrl+c
// aborts too.
func TestTheFirstCtrlCCancelsAPromptNotStartedYet(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	a.submit("hi")
	if _, ok := ctl.next(t, 1).(client.Prompt); !ok {
		t.Fatalf("intent 1 is not the prompt")
	}
	firstCtrlCArms(t, a)
	if _, ok := ctl.next(t, 2).(client.Drop); !ok {
		t.Fatalf("intent 2 is %#v, want a drop", ctl.next(t, 2))
	}
	if _, ok := ctl.next(t, 3).(client.Abort); !ok {
		t.Fatalf("intent 3 is %#v, want an abort", ctl.next(t, 3))
	}
	secondCtrlCExits(t, a, false)
}

// With only an input queued and no run, the first ctrl+c drops it and
// arms, and the second exits.
func TestTheFirstCtrlCWithOnlyAQueuedInputArms(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "ok")))
	if err := a.ctl.Queue(context.Background(), agentturn.QueueSteer, openresponses.UserText("later")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the input queued", has("queued for the next run: later", "idle"))
	firstCtrlCArms(t, a)
	a.waitFor("the queue dropped", lacks("queued", "later"))
	secondCtrlCExits(t, a, false)
}

// A steer queued on a real agent behind a running run is dropped by the
// first ctrl+c with the run: the queued list clears, and the next run
// does not take it.
func TestTheFirstCtrlCDropsASteerQueuedOnTheAgent(t *testing.T) {
	g := newGates()
	a := newApp(t, cfgWith(say(g, map[int]string{0: "mid"}, "first"), say(nil, nil, "second")))
	t.Cleanup(func() { g.release("mid") })
	a.submit("go")
	g.arrive(t, "mid")
	if err := a.ctl.Queue(context.Background(), agentturn.QueueSteer, openresponses.UserText("later")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the steer queued", has("queued", "later"))
	firstCtrlCArms(t, a)
	a.waitFor("the run aborted and the queue dropped", all(has("idle"), lacks("queued", "later")))
	a.submit("again")
	s := a.waitFor("the next run", has("second", "idle"))
	if strings.Contains(s, "later") {
		t.Errorf("the dropped steer reached the next run:\n%s", s)
	}
}

// noDrop is a control that offers no drop of queued input.
type noDrop struct{ agentturn.Control }

// A controller whose control cannot drop still cancels the run on the
// first ctrl+c, and shows no error for the drop.
func TestTheFirstCtrlCCancelsWithoutADropper(t *testing.T) {
	g := newGates()
	a := newAppWith(t, cfgWith(say(g, map[int]string{0: "mid"}, "first")), nil,
		func(c agentturn.Control) agentturn.Control { return noDrop{c} })
	t.Cleanup(func() { g.release("mid") })
	a.submit("go")
	g.arrive(t, "mid")
	firstCtrlCArms(t, a)
	s := a.waitFor("the run aborted", has("idle"))
	if strings.Contains(s, "drop:") {
		t.Errorf("the drop showed an error:\n%s", s)
	}
	secondCtrlCExits(t, a, false)
}

// heldSteer starts a run and sends it two steers, the second held by the
// client: the first steer's Queue is held on the controller, so the
// second waits behind it in the steer queue, not yet handed on. dropErr is
// what the controller answers a Drop with.
func heldSteer(t *testing.T, dropErr error) (*app, *handSource, *intents, func()) {
	t.Helper()
	src := &handSource{}
	ctl := &intents{}
	ctl.refuseDrop(dropErr)
	a := newViewApp(t, src, ctl.act)
	// Registered after the app, so the release runs before the app's
	// cleanup waits for the held command.
	release := ctl.holdQueue()
	t.Cleanup(release)
	src.emit(&agentturn.RunStart{RunID: "run1"})
	a.waitFor("the run going", has("waiting"))
	a.submit("first")
	if _, ok := ctl.next(t, 1).(client.Queue); !ok {
		t.Fatalf("intent 1 is %#v, want the first steer", ctl.next(t, 1))
	}
	a.submit("second")
	deadline := time.Now().Add(wait)
	for a.steerCount() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the second steer never waited in the client")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return a, src, ctl, release
}

// The drop goes: the steer the client held is cleared, and when the
// controller's queue is let go it is not handed on. The exit stays armed.
func TestTheFirstCtrlCClearsTheHeldSteersOnceTheDropGoes(t *testing.T) {
	a, src, ctl, release := heldSteer(t, nil)
	firstCtrlCArms(t, a)
	if _, ok := ctl.next(t, 2).(client.Drop); !ok {
		t.Fatalf("intent 2 is %#v, want a drop", ctl.next(t, 2))
	}
	deadline := time.Now().Add(wait)
	for a.steerCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the drop went, but the held steer stayed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	release()
	src.emit(&agentturn.RunEnd{RunID: "run1", Reason: agentturn.ReasonAborted, Err: context.Canceled})
	a.waitFor("the run aborted", has("idle"))
	// The steer's command, held behind the first, finds nothing to send.
	time.Sleep(50 * time.Millisecond)
	if n := ctl.count(); n != 3 {
		t.Errorf("%d intents sent, want the first steer, the drop and the abort", n)
	}
	secondCtrlCExits(t, a, false)
}

// The drop is refused: the held steer is shown as a waiting line, with the
// error, and is not handed on; the exit stays armed.
func TestTheFirstCtrlCKeepsTheHeldSteersWhenTheDropFails(t *testing.T) {
	a, src, ctl, release := heldSteer(t, errors.New("no queue"))
	firstCtrlCArms(t, a)
	if _, ok := ctl.next(t, 2).(client.Drop); !ok {
		t.Fatalf("intent 2 is %#v, want a drop", ctl.next(t, 2))
	}
	s := a.waitFor("the drop's error and the steer kept", all(has("drop: no queue", "waiting: second"), has("ctrl+c again to exit")))
	if a.steerCount() != 0 {
		t.Errorf("the steer is still in the client's queue:\n%s", s)
	}
	release()
	src.emit(&agentturn.RunEnd{RunID: "run1", Reason: agentturn.ReasonAborted, Err: context.Canceled})
	a.waitFor("the run aborted", has("idle"))
	// The kept steer is sent only when the person submits again.
	time.Sleep(50 * time.Millisecond)
	if n := ctl.count(); n != 3 {
		t.Errorf("%d intents sent, want the first steer, the drop and the abort", n)
	}
	secondCtrlCExits(t, a, false)
}

// A line the submit function was given before a ctrl+c is not handed on
// when its answer comes: the ctrl+c cancelled it.
func TestALineSubmittedBeforeACtrlCIsNotHandedOn(t *testing.T) {
	gate := make(chan struct{})
	ctl := &intents{}
	src := &handSource{}
	a := newViewApp(t, src, ctl.act, tui.WithSubmit(func(context.Context, tui.Line) (tui.Submission, error) {
		<-gate
		return tui.Submission{Prompt: []openresponses.Item{openresponses.UserText("hi")}}, nil
	}))
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	a.submit("hi")
	a.waitFor("the line with the submit function", has("sending: hi"))
	firstCtrlCArms(t, a)
	if _, ok := ctl.next(t, 1).(client.Drop); !ok {
		t.Fatalf("intent 1 is %#v, want a drop", ctl.next(t, 1))
	}
	release()
	a.waitFor("the line let go", lacks("sending"))
	time.Sleep(50 * time.Millisecond)
	if n := ctl.count(); n != 1 {
		t.Errorf("%d intents sent, want only the drop", n)
	}
	secondCtrlCExits(t, a, false)
}

// A press cancels the armed exit as a key does: the note goes, and the next
// ctrl+c, which would have exited, cancels and arms again instead.
func TestAClickDisarmsTheArmedExit(t *testing.T) {
	src := &handSource{}
	ctl := &intents{}
	a := newViewApp(t, src, ctl.act)
	src.emit(&agentturn.RunStart{RunID: "run1"})
	a.waitFor("the run going", has("waiting"))
	firstCtrlCArms(t, a)
	a.send(tea.MouseClickMsg{X: 3, Y: 10, Button: tea.MouseLeft})
	a.waitFor("the exit disarmed", lacks("ctrl+c again to exit"))
	a.key("ctrl+c")
	a.waitFor("the exit armed again", has("ctrl+c again to exit"))
	if a.quitted() {
		t.Fatal("a ctrl+c after a click quit: the click left the exit armed")
	}
	src.emit(&agentturn.RunEnd{RunID: "run1", Reason: agentturn.ReasonAborted, Err: context.Canceled})
	a.waitFor("the run aborted", has("idle"))
	secondCtrlCExits(t, a, false)
}

// Idle with nothing in flight, ctrl+c exits at once, as a signal does.
func TestIdleCtrlCExitsAtOnce(t *testing.T) {
	for _, signal := range []bool{false, true} {
		a := newViewApp(t, &handSource{}, (&intents{}).act)
		a.waitFor("idle", has("idle"))
		secondCtrlCExits(t, a, signal)
		if s := a.screen(); strings.Contains(s, "ctrl+c again") {
			t.Errorf("an idle ctrl+c armed instead of exiting:\n%s", s)
		}
	}
}
