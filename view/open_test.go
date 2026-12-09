package view

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// taskCall writes a run whose call c_task, of the tool "task", started a
// task in the background, and returned.
func taskCall(t *testing.T, l *log, consent string) {
	t.Helper()
	l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
	l.append(itemEntry(openresponses.UserText("go"), ""))
	id := l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_task", CallID: "c_task", Name: "task",
		Arguments: `{"description":"review the\ndiff","prompt":"long prompt"}`}, "resp1"))
	l.append(agentsession.NewDispatch("c_task", id))
	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: agenttool.BackgroundKindTask, ID: "t1", At: bgStart, Consent: consent}))
	l.append(itemEntry(openresponses.NewFunctionCallOutput("c_task", "started task t1"), ""))
	l.append(agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))
}

// sourceRecord is a watched source's record, the session's own: it names
// no call.
func sourceRecord(t *testing.T, b agenttool.Background) *agentsession.CustomEntry {
	t.Helper()
	b.Kind = agenttool.BackgroundKindSource
	return bgRecord(t, "", b)
}

func openOf(t *testing.T, l *log) []Open {
	t.Helper()
	return l.v.Model().Open
}

func wantOpen(t *testing.T, got, want []Open) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Open =\n%+v\nwant\n%+v", got, want)
	}
}

// A task a call started is open from its started record to its ended
// one, labelled with the call's tool and the call's description, and may
// start a run whatever its consent: its late result does.
func TestATasksCallIsOpenUntilItsEndedRecord(t *testing.T) {
	l := newRecordsLog(t)
	taskCall(t, l, "")
	wantOpen(t, openOf(t, l), []Open{{Kind: "task", ID: "t1", CallID: "c_task", Tool: "task", What: "review the diff", Started: bgStart, MayStart: true}})
	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundEnded, Kind: agenttool.BackgroundKindTask, ID: "t1", At: bgEnd, Reason: "completed"}))
	wantOpen(t, openOf(t, l), nil)
}

// A delivered result that answers the call settles its work, as it does
// the call's row, when no ended record was written.
func TestADeliveredResultClosesTheCallsWork(t *testing.T) {
	l := newRecordsLog(t)
	taskCall(t, l, agenttool.ConsentPerson)
	if got := openOf(t, l); len(got) != 1 || got[0].Consent != agenttool.ConsentPerson {
		t.Fatalf("before the result: %+v", got)
	}
	answer := itemEntry(openresponses.UserText("done"), "")
	answer.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "c_task"}
	l.append(answer)
	wantOpen(t, openOf(t, l), nil)
}

// A watched source is the session's: it is open from its started record,
// says what it watches, and may start a run only with consent.
func TestASourceIsOpenAndMayStartOnlyWithConsent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		consent string
		may     bool
	}{
		{"with the user's configuration", agenttool.ConsentConfig, true},
		{"with no consent", "", false},
		{"with a rule of the user's", agenttool.ConsentRule("user"), true},
		{"with a consent no harness writes", "anyone", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newRecordsLog(t)
			l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "gh-reviews", At: bgStart, Source: "github: review comments", Consent: tc.consent}))
			wantOpen(t, openOf(t, l), []Open{{Kind: "source", ID: "gh-reviews", What: "github: review comments", Started: bgStart, Consent: tc.consent, MayStart: tc.may}})
		})
	}
}

// A source a resumed session found open is ended as lost, and the fresh
// started record the harness writes after it opens it again; one the
// configuration no longer names stays ended.
func TestALostSourceIsClosedAndAFreshStartReopensIt(t *testing.T) {
	l := newRecordsLog(t)
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "a", At: bgStart, Source: "clock", Consent: agenttool.ConsentConfig}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "b", At: bgStart.Add(time.Second), Source: "files"}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundEnded, ID: "a", At: bgEnd, Reason: "lost: the session restarted"}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundEnded, ID: "b", At: bgEnd, Reason: "lost: the session restarted"}))
	wantOpen(t, openOf(t, l), nil)
	later := bgEnd.Add(time.Minute)
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "a", At: later, Source: "clock", Consent: agenttool.ConsentConfig}))
	wantOpen(t, openOf(t, l), []Open{{Kind: "source", ID: "a", What: "clock", Started: later, Consent: "config", MayStart: true}})

	v := New()
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: l.s})
	wantOpen(t, v.Model().Open, []Open{{Kind: "source", ID: "a", What: "clock", Started: later, Consent: "config", MayStart: true}})
}

// A producer that learns its Ref after starting writes the started record
// again: the latest started record is the one read, and the work is
// listed once.
func TestARefRewriteIsReadAsTheLatestStartedRecord(t *testing.T) {
	l := newRecordsLog(t)
	taskCall(t, l, agenttool.ConsentPerson)
	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: agenttool.BackgroundKindTask, ID: "t1", At: bgStart,
		Ref: json.RawMessage(`{"pgid":42}`), Consent: agenttool.ConsentRule("user")}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "s", At: bgStart.Add(-time.Minute), Source: "clock"}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, ID: "s", At: bgStart.Add(-time.Minute), Source: "clock", Ref: json.RawMessage(`1`), Consent: agenttool.ConsentConfig}))
	wantOpen(t, openOf(t, l), []Open{
		{Kind: "source", ID: "s", What: "clock", Started: bgStart.Add(-time.Minute), Consent: "config", MayStart: true},
		{Kind: "task", ID: "t1", CallID: "c_task", Tool: "task", What: "review the diff", Started: bgStart, Consent: "rule:user", MayStart: true},
	})
}

// A session-scoped record of another kind, or one with no id, is no
// source's and lists nothing.
func TestASessionRecordThatIsNoSourcesListsNothing(t *testing.T) {
	l := newRecordsLog(t)
	l.append(bgRecord(t, "", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: "process", ID: "1", At: bgStart}))
	l.append(sourceRecord(t, agenttool.Background{Phase: agenttool.BackgroundStarted, At: bgStart, Source: "nameless"}))
	wantOpen(t, openOf(t, l), nil)
}

func TestCallLabel(t *testing.T) {
	for args, want := range map[string]string{
		`{"command":"go  test\n./..."}`:     "go test ./...",
		`{"description":"d","command":"c"}`: "d",
		`{"command":""}`:                    "",
		`{"other":"x"}`:                     "",
		`not json`:                          "",
		`{"path":7,"url":"u"}`:              "u",
	} {
		if got := callLabel(args); got != want {
			t.Errorf("callLabel(%s) = %q, want %q", args, got, want)
		}
	}
	long := `{"command":"` + strings.Repeat("x", 100) + `"}`
	if got := []rune(callLabel(long)); len(got) != maxLabel || got[maxLabel-1] != '…' {
		t.Errorf("a long label: %d runes, %q", len(got), string(got))
	}
}

// A call that starts two works lists both, each by its kind and id; an
// ended record ends only the work it names, and one naming neither kind
// nor id ends every work of the call. The call's own background state
// stays one per call.
func TestACallsSeveralWorksAreListedApart(t *testing.T) {
	l := newRecordsLog(t)
	taskCall(t, l, "person")
	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: "process", ID: "4242", At: bgStart.Add(time.Second)}))
	both := []Open{
		{Kind: "task", ID: "t1", CallID: "c_task", Tool: "task", What: "review the diff", Started: bgStart, Consent: "person", MayStart: true},
		{Kind: "process", ID: "4242", CallID: "c_task", Tool: "task", What: "review the diff", Started: bgStart.Add(time.Second)},
	}
	wantOpen(t, openOf(t, l), both)

	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundEnded, Kind: agenttool.BackgroundKindTask, ID: "t1", At: bgEnd, Reason: "completed"}))
	wantOpen(t, openOf(t, l), both[1:])

	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundStarted, Kind: agenttool.BackgroundKindTask, ID: "t2", At: bgEnd}))
	if got := openOf(t, l); len(got) != 2 || got[1].ID != "t2" {
		t.Fatalf("a second task of the call: %+v", got)
	}
	l.append(bgRecord(t, "c_task", agenttool.Background{Phase: agenttool.BackgroundEnded, At: bgEnd.Add(time.Minute), Reason: "stopped"}))
	wantOpen(t, openOf(t, l), nil)
}
