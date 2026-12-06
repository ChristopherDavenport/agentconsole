package tui_test

import (
	"context"
	"strings"
	"testing"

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

// With a run going the first ctrl+c aborts it and does not quit; the
// second exits, whether a key or a signal.
func TestTheFirstCtrlCCancelsARunAndTheSecondExits(t *testing.T) {
	for _, signal := range []bool{false, true} {
		src := &handSource{}
		ctl := &intents{}
		a := newViewApp(t, src, ctl.act)
		src.emit(&agentturn.RunStart{RunID: "run1"})
		a.waitFor("the run going", has("waiting"))
		firstCtrlCArms(t, a)
		if _, ok := ctl.next(t, 1).(client.Abort); !ok {
			t.Fatalf("the first ctrl+c sent %#v, want an abort", ctl.next(t, 1))
		}
		secondCtrlCExits(t, a, signal)
		if n := ctl.count(); n != 1 {
			t.Errorf("%d intents sent, want the one abort", n)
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
	if _, ok := ctl.next(t, 2).(client.Abort); !ok {
		t.Fatalf("intent 2 is %#v, want an abort", ctl.next(t, 2))
	}
	secondCtrlCExits(t, a, false)
}

// With only an input queued and no run, the first ctrl+c arms and the
// second exits.
func TestTheFirstCtrlCWithOnlyAQueuedInputArms(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "ok")))
	if err := a.ctl.Queue(context.Background(), agentturn.QueueSteer, openresponses.UserText("later")); err != nil {
		t.Fatal(err)
	}
	a.waitFor("the input queued", has("queued for the next run: later", "idle"))
	firstCtrlCArms(t, a)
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
