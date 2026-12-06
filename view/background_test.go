package view

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

var (
	bgStart = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	bgEnd   = bgStart.Add(2 * time.Minute)
)

// bgRecord is a background record of call callID, as agentturn's
// recorder files what a tool writes with agenttool.WriteRecord.
func bgRecord(t *testing.T, callID string, b agenttool.Background) *agentsession.CustomEntry {
	t.Helper()
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return &agentsession.CustomEntry{NS: agenttool.BackgroundNS, Data: data, CallID: callID}
}

// startedCall writes a run whose call c_bg started background work and
// returned, the run ended.
func startedCall(t *testing.T, l *log, started bool) {
	t.Helper()
	l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
	l.append(itemEntry(openresponses.UserText("go"), ""))
	id := l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_bg", CallID: "c_bg", Name: "background", Arguments: `{}`}, "resp1"))
	l.append(agentsession.NewDispatch("c_bg", id))
	if started {
		l.append(bgRecord(t, "c_bg", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: "process", ID: "4", At: bgStart}))
	}
	l.append(itemEntry(openresponses.NewFunctionCallOutput("c_bg", "started process 4"), ""))
	l.append(agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))
}

// A call that started background work is in motion until the record
// says the work ended: an ended record, or a delivered result that
// answers the call. A record of another call, or none, leaves a call as
// it was.
func TestACallsBackgroundWorkIsReadFromTheRecord(t *testing.T) {
	for _, tc := range []struct {
		name    string
		started bool
		after   func(t *testing.T, l *log)
		want    *CallBackground
	}{
		{"no record", false, nil, nil},
		{"a record of another call", false, func(t *testing.T, l *log) {
			l.append(bgRecord(t, "c_other", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: "process", At: bgStart}))
		}, nil},
		{"started only", true, nil, &CallBackground{Kind: "process", ID: "4", Started: bgStart}},
		{"started then ended", true, func(t *testing.T, l *log) {
			l.append(bgRecord(t, "c_bg", agenttool.Background{Phase: agenttool.BackgroundEnded, Kind: "process", ID: "4", At: bgEnd, Reason: "exited 0"}))
		}, &CallBackground{Kind: "process", ID: "4", Started: bgStart, Ended: true, EndedAt: bgEnd, Reason: "exited 0"}},
		{"started then a delivered result", true, func(t *testing.T, l *log) {
			exit := itemEntry(openresponses.UserText(frame(processExit, "tail")), "")
			exit.Timestamp = bgEnd
			exit.Source = &agentsession.Trigger{Kind: "background-exit", Source: "background", Ref: "4",
				Unknown: map[string]json.RawMessage{"call": json.RawMessage(`"c_bg"`)}}
			l.append(exit)
		}, &CallBackground{Kind: "process", ID: "4", Started: bgStart, Ended: true, EndedAt: bgEnd, Reason: "exited with status 0"}},
		{"a sub-agent's result ends it", true, func(t *testing.T, l *log) {
			answer := itemEntry(openresponses.UserText("done"), "")
			answer.Timestamp = bgEnd
			answer.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "c_bg"}
			l.append(answer)
		}, &CallBackground{Kind: "process", ID: "4", Started: bgStart, Ended: true, EndedAt: bgEnd}},
		{"ended then started again", true, func(t *testing.T, l *log) {
			l.append(bgRecord(t, "c_bg", agenttool.Background{Phase: agenttool.BackgroundEnded, At: bgEnd, Reason: "stopped"}))
			l.append(bgRecord(t, "c_bg", agenttool.Background{Phase: agenttool.BackgroundStarted, At: bgEnd.Add(time.Minute)}))
		}, &CallBackground{Kind: "process", ID: "4", Started: bgEnd.Add(time.Minute)}},
		{"a record that does not decode", true, func(t *testing.T, l *log) {
			l.append(&agentsession.CustomEntry{NS: agenttool.BackgroundNS, Data: json.RawMessage(`"x"`), CallID: "c_bg"})
		}, &CallBackground{Kind: "process", ID: "4", Started: bgStart}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newRecordsLog(t)
			startedCall(t, l, tc.started)
			if tc.after != nil {
				tc.after(t, l)
			}
			c := callRow(t, l.v.Model(), "c_bg").Call
			if c.State != CallEnded {
				t.Errorf("the call itself: state %v, want ended", c.State)
			}
			switch {
			case tc.want == nil && c.Background != nil:
				t.Errorf("Background = %+v, want nil", *c.Background)
			case tc.want != nil && c.Background == nil:
				t.Errorf("Background = nil, want %+v", *tc.want)
			case tc.want != nil && *c.Background != *tc.want:
				t.Errorf("Background = %+v\nwant %+v", *c.Background, *tc.want)
			}
		})
	}
}

// The ended record lands in a later step of the follow, after later runs
// and at the session's leaf, and flips the call; a snapshot read whole
// holds the same.
func TestABackgroundEndLandingLaterEndsTheCall(t *testing.T) {
	l := newRecordsLog(t)
	startedCall(t, l, true)
	if b := callRow(t, l.v.Model(), "c_bg").Call.Background; b == nil || b.Ended {
		t.Fatalf("before the end: %+v", b)
	}
	l.append(agentsession.NewRunStart("run2", agentsession.SourceInput, ""))
	l.append(itemEntry(openresponses.UserText("next"), ""))
	l.append(agentsession.NewRunEnd("run2", agentsession.ReasonDone, "", nil))
	if b := callRow(t, l.v.Model(), "c_bg").Call.Background; b == nil || b.Ended {
		t.Fatalf("after a later run: %+v", b)
	}
	l.append(bgRecord(t, "c_bg", agenttool.Background{Phase: agenttool.BackgroundEnded, At: bgEnd, Reason: "exited 0"}))
	if b := callRow(t, l.v.Model(), "c_bg").Call.Background; b == nil || !b.Ended || b.Reason != "exited 0" {
		t.Fatalf("after the end: %+v", b)
	}

	v := New()
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: l.s})
	if b := callRow(t, v.Model(), "c_bg").Call.Background; b == nil || !b.Ended || b.Started != bgStart {
		t.Errorf("read whole: %+v", b)
	}
}
