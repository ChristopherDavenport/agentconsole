package view

import (
	"encoding/json"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// frame is a delivery as the dax session writes it: the header, the
// notice, the payload between the markers.
func frame(header, payload string) string {
	return header + "\nThis is the result of work you started.\n" + deliveredOpen + "\n" + payload + "\n" + deliveredClose
}

const (
	subAgentDone = "[Background task sub-agent (id task-3, call toolu_1) finished after 3m.]"
	processExit  = "[Background process 4 exited with status 0 after 2s. Command: make check]"
)

func TestParseDelivery(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want Delivery
		ok   bool
	}{
		{"sub-agent finished", frame(subAgentDone, "the answer\nin two lines"), Delivery{Kind: DeliverySubAgent, Name: "task", ID: "task-3", Outcome: "finished", Took: "3m", Payload: "the answer\nin two lines"}, true},
		{"sub-agent failed", frame("[Background explore sub-agent (id explore-2, call toolu_9) failed after 1m0.5s.]", "boom"), Delivery{Kind: DeliverySubAgent, Name: "explore", ID: "explore-2", Outcome: "failed", Took: "1m0.5s", Payload: "boom"}, true},
		{"sub-agent stopped, its words with a colon", frame("[Background task sub-agent (id task-1, call toolu_2) stopped: it needs approval for a call; run the task in the foreground after 2m.]", "[waiting on: bash]"), Delivery{Kind: DeliverySubAgent, Name: "task", ID: "task-1", Outcome: "stopped: it needs approval for a call; run the task in the foreground", Took: "2m", Payload: "[waiting on: bash]"}, true},
		{"process exit", frame(processExit, "tail"), Delivery{Kind: DeliveryProcess, ID: "4", Outcome: "exited with status 0", Took: "2s", Command: "make check", Payload: "tail"}, true},
		{"process exit with a command holding after", frame("[Background process 5 ended abnormally (status 1: boom) after 9s. Command: sleep 1 after x]", "[no unread output]"), Delivery{Kind: DeliveryProcess, ID: "5", Outcome: "ended abnormally (status 1: boom)", Took: "9s", Command: "sleep 1 after x", Payload: "[no unread output]"}, true},
		{"empty payload", frame(processExit, ""), Delivery{Kind: DeliveryProcess, ID: "4", Outcome: "exited with status 0", Took: "2s", Command: "make check"}, true},
		{"a message that is not a delivery", "hello there", Delivery{}, false},
		{"a header of another shape", frame("[Something else entirely.]", "x"), Delivery{}, false},
		{"no open marker", subAgentDone + "\nnotice\njust text\ndelivered-data>>>", Delivery{}, false},
		{"no close marker", subAgentDone + "\nnotice\n" + deliveredOpen + "\ncut off", Delivery{}, false},
		{"header only", subAgentDone, Delivery{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseDelivery(tc.text)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tc.ok, got)
			}
			if got != tc.want {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// A callee's result is a row that names the call it answers and carries
// the framed result; a background process's exit names its call by the
// "call" member of its trigger. A message under another trigger names no
// call and is no result.
func TestADeliveredResultNamesItsCall(t *testing.T) {
	l := newRecordsLog(t)
	// The call that started the sub-agent, which the result names; its
	// tool is the result's CallTool.
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	l.append(itemEntry(openresponses.NewFunctionCallOutput("toolu_1", "started task-3"), ""))
	callee := itemEntry(openresponses.UserText(frame(subAgentDone, "the answer")), "")
	callee.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
	calleeID := l.append(callee)

	exit := itemEntry(openresponses.UserText(frame(processExit, "tail")), "")
	exit.Source = &agentsession.Trigger{Kind: "background-exit", Source: "background", Ref: "4",
		Unknown: map[string]json.RawMessage{"call": json.RawMessage(`"toolu_7"`), "command": json.RawMessage(`"make check"`)}}
	exitID := l.append(exit)

	notCall := itemEntry(openresponses.UserText(frame(processExit, "tail")), "")
	notCall.Source = &agentsession.Trigger{Kind: "background-exit", Source: "background", Ref: "4"}
	notCallID := l.append(notCall)

	malformed := itemEntry(openresponses.UserText("[Background task sub-agent (id task-9) odd]"), "")
	malformed.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_3"}
	malformedID := l.append(malformed)

	byEntry := map[string]Row{}
	for _, r := range l.v.Model().Rows {
		byEntry[r.EntryID] = r
	}

	if r := byEntry[calleeID]; r.ResultOf != "toolu_1" || r.Delivery == nil || r.Delivery.Kind != DeliverySubAgent || r.Delivery.ID != "task-3" || r.Delivery.Payload != "the answer" || r.Delivery.CallTool != "task" {
		t.Errorf("callee result: ResultOf %q, Delivery %+v", r.ResultOf, r.Delivery)
	}
	if r := byEntry[exitID]; r.ResultOf != "toolu_7" || r.Delivery == nil || r.Delivery.Command != "make check" || r.Delivery.Payload != "tail" || r.Delivery.CallTool != "" {
		t.Errorf("exit result: ResultOf %q, Delivery %+v", r.ResultOf, r.Delivery)
	}
	if r := byEntry[notCallID]; r.ResultOf != "" || r.Delivery != nil {
		// A result that names no call is a message: no link, and its
		// framing is not read.
		t.Errorf("exit without a call: ResultOf %q, Delivery %+v", r.ResultOf, r.Delivery)
	}
	if r := byEntry[malformedID]; r.ResultOf != "toolu_3" || r.Delivery != nil {
		t.Errorf("unknown shape: ResultOf %q, Delivery %+v; want the link and no delivery", r.ResultOf, r.Delivery)
	}
}

// A person's own message names no call and is no result.
func TestAPersonsMessageIsNoResult(t *testing.T) {
	l := newRecordsLog(t)
	typed := itemEntry(openresponses.UserText("hello"), "")
	typed.Source = &agentsession.Trigger{Kind: agentsession.TriggerHuman}
	id := l.append(typed)
	for _, r := range l.v.Model().Rows {
		if r.EntryID == id && (r.ResultOf != "" || r.Delivery != nil) {
			t.Errorf("the person's message: ResultOf %q, Delivery %+v", r.ResultOf, r.Delivery)
		}
	}
}
