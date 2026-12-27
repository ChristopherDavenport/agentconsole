package tui_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// lateStart is a run that called the task tool, got the interim output
// and ended: the call's work goes on in the background.
func lateStart(t *testing.T, a *app) []string {
	t.Helper()
	interim := openresponses.NewFunctionCallOutput("toolu_1", "started task t1")
	agentsession.MarkInterim(interim, "t1")
	call := agentsession.NewItemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{"description":"look around"}`})
	call.ResponseID = "resp1"
	return a.write(agentsession.NewRunStart("run1", agentsession.SourceInput, ""),
		agentsession.NewItemEntry(openresponses.UserText("go")), call,
		agentsession.NewItemEntry(interim),
		agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))
}

func lateEntry(status, text string) *agentsession.ItemEntry {
	out := openresponses.NewFunctionCallOutput("toolu_1", text)
	agentsession.MarkLate(out, status, "t1")
	e := agentsession.NewItemEntry(out)
	e.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
	return e
}

// While only the interim output exists the call is working in the
// background, under its task; the late output is then the call's result
// row, with its status, and the call says it came back below. The interim
// output is no row.
func TestALateOutputIsTheResultRowOfItsCall(t *testing.T) {
	for _, status := range []string{agentsession.LateCompleted, agentsession.LateFailed, agentsession.LateCancelled} {
		t.Run(status, func(t *testing.T) {
			a := newViewApp(t, &handSource{}, (&intents{}).act)
			a.resize(110, 40)
			lateStart(t, a)
			s := a.waitFor("the call working in the background", all(has("task", "[background]"), lacks("task t1 ")))
			if strings.Contains(s, "started task t1") && strings.Contains(s, "↩") {
				t.Errorf("a result row before the late output:\n%s", s)
			}
			if strings.Contains(s, "→ result below") {
				t.Errorf("the call says its result came back:\n%s", s)
			}

			a.write(lateEntry(status, "line one\nline two\nline three"))
			s = a.waitFor("the late result", has("↩ task "+status+" task t1 (call above)", "· 3 lines (ctrl+o)", "→ result below"))
			if strings.Contains(s, "[background]") {
				t.Errorf("the call is still in the background after its result:\n%s", s)
			}
			if strings.Contains(s, "line two") {
				t.Errorf("the collapsed result shows its text:\n%s", s)
			}
			a.key("ctrl+o")
			a.waitFor("the result expanded", has("line one", "line two", "line three"))
		})
	}
}

// An event is a row of its own: its name, where it came from with the
// call above it, its time and its payload as compact JSON; a gap is one
// dim line. Neither answers the call.
func TestAnEventAndAGapAreRowsOfTheirOwn(t *testing.T) {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	a.resize(110, 40)
	lateStart(t, a)
	trig := &agentsession.Trigger{Kind: agentturn.TriggerToolEvent, Source: "tool:task", Ref: "toolu_1"}
	if err := trig.SetMember("task_id", "t1"); err != nil {
		t.Fatal(err)
	}
	ev := agentsession.NewItemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed",
		Time: time.Date(2026, 12, 17, 10, 4, 5, 0, time.UTC), Data: json.RawMessage("{\n \"job\": \"build\",\n \"n\": 3\n}")}))
	ev.Source = trig
	gap := agentsession.NewItemEntry(agenttool.EventGapItem(agenttool.EventGap{Dropped: 3}))
	gap.Source = trig
	lost := agentsession.NewItemEntry(agenttool.EventGapItem(agenttool.EventGap{Lost: true, Cursor: "c1"}))
	lost.Source = trig
	a.write(ev, gap, lost)

	s := a.waitFor("the event", has("⚡ ci.failed from task (call above) task t1 · 10:04:05Z", `{"job":"build","n":3}`, "3 earlier events were dropped", "events may have been lost"))
	if strings.Contains(s, "→ result below") || strings.Contains(s, "[agenttool:event") {
		t.Errorf("an event answers the call, or is drawn as an unknown item:\n%s", s)
	}
	if !strings.Contains(s, "[background]") {
		t.Errorf("an event ended the call's work:\n%s", s)
	}
}

// What was sent is a collapsed line under the last row it stands at, which
// opens as reasoning does; a later presentation of the same entries
// replaces it, and a presentation written after its rows reaches them.
func TestWhatWasSentIsCollapsedLikeReasoningAndFollowsTheRecord(t *testing.T) {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	a.resize(110, 40)
	lateStart(t, a)
	late := a.write(lateEntry(agentsession.LateCompleted, "the answer"))[0]
	a.waitFor("the late result", has("↩ task completed"))

	a.write(agentsession.NewPresentation("claudecli", []string{late}, openresponses.Items{openresponses.UserText("[Background task t1 finished] the answer")}))
	s := a.waitFor("the collapsed line", has("▸ sent to the model as a user message (by claudecli, ctrl+s to show)"))
	if strings.Contains(s, "[Background task t1 finished]") {
		t.Errorf("the sent text is shown collapsed:\n%s", s)
	}
	a.key("ctrl+s")
	a.waitFor("the sent text", all(has("▾ sent to the model as a user message (by claudecli)", "[Background task t1 finished] the answer"), lacks("ctrl+s to show")))

	a.write(agentsession.NewPresentation("claudecli", []string{late}, openresponses.Items{openresponses.UserText("[second form] the answer")}))
	s = a.waitFor("the replaced text", has("[second form] the answer"))
	if strings.Contains(s, "[Background task t1 finished]") {
		t.Errorf("the replaced presentation is still shown:\n%s", s)
	}
	a.key("ctrl+s")
	a.waitFor("collapsed again", all(has("▸ sent to the model"), lacks("[second form]")))
}

// A late output delivered live is shown once, as not committed yet, until
// its entry lands, and then once as the record's row.
func TestALateOutputShowsOnceLiveAndOnceCommitted(t *testing.T) {
	src := &handSource{}
	a := newViewApp(t, src, (&intents{}).act)
	a.resize(110, 40)
	lateStart(t, a)
	a.waitFor("the call", has("[background]"))

	out := openresponses.NewFunctionCallOutput("toolu_1", "the answer")
	agentsession.MarkLate(out, agentsession.LateCompleted, "t1")
	src.emit(&agentturn.RunStart{RunID: "run2"}, &agentturn.ItemStart{RunID: "run2", Item: out}, &agentturn.ItemEnd{RunID: "run2", Item: out})
	s := a.waitFor("the live late output", has("↩ task completed", "(not committed yet)"))
	if n := strings.Count(s, "↩ task"); n != 1 {
		t.Errorf("live late output shown %d times:\n%s", n, s)
	}

	a.write(agentsession.NewRunStart("run2", agentsession.SourceInput, ""), lateEntry(agentsession.LateCompleted, "the answer"),
		agentsession.NewRunEnd("run2", agentsession.ReasonDone, "", nil))
	src.emit(&agentturn.RunEnd{RunID: "run2", Reason: agentturn.ReasonDone})
	s = a.waitFor("the committed late output", all(has("↩ task completed"), lacks("(not committed yet)")))
	if n := strings.Count(s, "↩ task"); n != 1 {
		t.Errorf("late output shown %d times after its entry:\n%s", n, s)
	}
}

// A session written before format 0.26 keeps its framed delivery, drawn as
// a result row as it always was.
func TestAnOldFramedDeliveryIsStillDrawnAsAResultRow(t *testing.T) {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	a.resize(110, 40)
	call := agentsession.NewItemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`})
	call.ResponseID = "resp1"
	framed := agentsession.NewItemEntry(openresponses.UserText("[Background task sub-agent (id task-3, call toolu_1) finished after 3m.]\nThis is the result of work you started.\n<<<delivered-data\nthe findings\ndelivered-data>>>"))
	framed.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
	a.write(agentsession.NewRunStart("run1", agentsession.SourceInput, ""), agentsession.NewItemEntry(openresponses.UserText("go")), call,
		agentsession.NewItemEntry(openresponses.NewFunctionCallOutput("toolu_1", "started task-3")), framed,
		agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))
	a.waitFor("the framed delivery", has("↩ task task-3 finished after 3m (call above)", "→ result below"))
}

// twoSent is two background calls, each with its late result and a
// presentation of it.
func twoSent(t *testing.T, a *app) {
	t.Helper()
	var es []agentsession.Entry
	es = append(es, agentsession.NewRunStart("run1", agentsession.SourceInput, ""), agentsession.NewItemEntry(openresponses.UserText("go")))
	for _, id := range []string{"toolu_1", "toolu_2"} {
		call := agentsession.NewItemEntry(&openresponses.FunctionCall{ID: "fc_" + id, CallID: id, Name: "task", Arguments: `{}`})
		call.ResponseID = "resp_" + id
		interim := openresponses.NewFunctionCallOutput(id, "started")
		agentsession.MarkInterim(interim, "t_"+id)
		out := openresponses.NewFunctionCallOutput(id, "answer "+id)
		agentsession.MarkLate(out, agentsession.LateCompleted, "t_"+id)
		le := agentsession.NewItemEntry(out)
		le.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: id}
		es = append(es, call, agentsession.NewItemEntry(interim), le)
	}
	ids := a.write(es...)
	a.write(agentsession.NewPresentation("claudecli", []string{ids[4]}, openresponses.Items{openresponses.UserText("SENT-ONE")}),
		agentsession.NewPresentation("claudecli", []string{ids[7]}, openresponses.Items{openresponses.UserText("SENT-TWO")}),
		agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))
}

// ctrl+s opens every sent line, and again closes them; with a row selected
// it flips that row's alone. ctrl+o and ctrl+r leave them be.
func TestCtrlSShowsTheSentLinesAllOrOneRow(t *testing.T) {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	a.resize(110, 60)
	twoSent(t, a)
	a.waitFor("both collapsed", func(s string) bool { return strings.Count(s, "ctrl+s to show") == 2 })

	a.key("ctrl+r")
	a.key("ctrl+o")
	a.waitFor("still collapsed", func(s string) bool { return strings.Count(s, "ctrl+s to show") == 2 && !strings.Contains(s, "SENT-") })
	a.key("ctrl+o")
	a.key("ctrl+r")

	a.key("ctrl+s")
	a.waitFor("both open", has("SENT-ONE", "SENT-TWO"))
	a.key("ctrl+s")
	a.waitFor("both closed", func(s string) bool { return strings.Count(s, "ctrl+s to show") == 2 && !strings.Contains(s, "SENT-") })

	a.key("ctrl+p")
	a.key("ctrl+s")
	a.waitFor("one open", func(s string) bool {
		return strings.Count(s, "ctrl+s to show") == 1 && strings.Count(s, "SENT-") == 1
	})
}
