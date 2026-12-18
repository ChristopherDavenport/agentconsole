package view

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

func interimOutput(callID, text, task string) *openresponses.FunctionCallOutput {
	out := openresponses.NewFunctionCallOutput(callID, text)
	agentsession.MarkInterim(out, task)
	return out
}

func lateOutput(callID, text, status, task string) *openresponses.FunctionCallOutput {
	out := openresponses.NewFunctionCallOutput(callID, text)
	agentsession.MarkLate(out, status, task)
	return out
}

func rowOf(t *testing.T, m Model, entry string) Row {
	t.Helper()
	for _, r := range m.Rows {
		if r.EntryID == entry {
			return r
		}
	}
	t.Fatalf("no row for entry %s", entry)
	return Row{}
}

// A call that returned an interim output has work open until its late
// output lands, and the late output is its result in the call's tool.
func TestALateOutputEndsTheWorkTheInterimOutputLeftOpen(t *testing.T) {
	for _, status := range []string{agentsession.LateCompleted, agentsession.LateFailed, agentsession.LateCancelled} {
		t.Run(status, func(t *testing.T) {
			l := newRecordsLog(t)
			l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{"description":"look around"}`}, "resp1"))
			interimID := l.append(itemEntry(interimOutput("toolu_1", "started task-3", "task-3"), ""))

			m := l.v.Model()
			if r := rowOf(t, m, interimID); r.Interim == nil || r.Interim.Task != "task-3" || r.Late != nil || r.ResultOf != "" {
				t.Fatalf("interim row: %+v", r)
			}
			c := callRow(t, m, "toolu_1").Call
			if c.Background == nil || c.Background.Ended || c.Background.ID != "task-3" {
				t.Fatalf("while only the interim output exists: Background = %+v", c.Background)
			}
			if len(m.Open) != 1 || m.Open[0].ID != "task-3" || m.Open[0].CallID != "toolu_1" || m.Open[0].Tool != "task" || m.Open[0].What != "look around" {
				t.Fatalf("Open = %+v, want the task the interim output names", m.Open)
			}

			late := itemEntry(lateOutput("toolu_1", "the answer", status, "task-3"), "")
			late.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
			lateID := l.append(late)
			m = l.v.Model()
			r := rowOf(t, m, lateID)
			if r.Late == nil || r.Late.Status != status || r.Late.Task != "task-3" || r.Late.CallTool != "task" || r.ResultOf != "toolu_1" || r.Interim != nil {
				t.Fatalf("late row: ResultOf %q, Late %+v", r.ResultOf, r.Late)
			}
			c = callRow(t, m, "toolu_1").Call
			if c.Background == nil || !c.Background.Ended || c.Background.Reason != status {
				t.Errorf("after the late output: Background = %+v", c.Background)
			}
			if len(m.Open) != 0 {
				t.Errorf("after the late output Open = %+v, want none", m.Open)
			}
			// The call's own output stays the first one.
			if c.Output != "started task-3" || !c.Committed {
				t.Errorf("call output %q committed %v", c.Output, c.Committed)
			}
		})
	}
}

// A task's late output closes the work a background record opened too.
func TestALateOutputEndsAWorkTheRecordOpened(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "c_bg", Name: "task", Arguments: `{}`}, "resp1"))
	l.append(bgRecord(t, "c_bg", agenttool.Background{Kind: agenttool.BackgroundKindTask, ID: "t1", Phase: agenttool.BackgroundStarted, At: bgStart}))
	l.append(itemEntry(interimOutput("c_bg", "started", "t1"), ""))
	m := l.v.Model()
	if len(m.Open) != 1 {
		t.Fatalf("Open = %+v, want the one work, not two", m.Open)
	}
	l.append(itemEntry(lateOutput("c_bg", "done", agentsession.LateCompleted, "t1"), ""))
	m = l.v.Model()
	if len(m.Open) != 0 || !callRow(t, m, "c_bg").Call.Background.Ended {
		t.Errorf("Open = %+v, Background = %+v", m.Open, callRow(t, m, "c_bg").Call.Background)
	}
}

func eventTrigger(t *testing.T, kind, source, ref string, members map[string]string) *agentsession.Trigger {
	t.Helper()
	tr := &agentsession.Trigger{Kind: kind, Source: source, Ref: ref}
	for k, v := range members {
		if err := tr.SetMember(k, v); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

// An event is a row of its own that names its origin, and it never
// answers the call it came from.
func TestAnEventRowNamesItsOriginAndAnswersNothing(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "watch", Arguments: `{}`}, "resp1"))
	l.append(itemEntry(interimOutput("toolu_1", "watching", "w1"), ""))
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	ev := itemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed", Time: at, Data: json.RawMessage(`{"job":"build"}`), Cursor: "c9", Cause: "toolu_0"}), "")
	ev.Source = eventTrigger(t, agentturn.TriggerToolEvent, "tool:watch", "toolu_1", map[string]string{"task_id": "w1", "event_id": "e1"})
	evID := l.append(ev)
	src := itemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e2", Name: "file.changed"}), "")
	src.Source = eventTrigger(t, agentturn.TriggerSourceEvent, "inotify:/tmp", "e2", map[string]string{"source_id": "src-1"})
	srcID := l.append(src)
	gap := itemEntry(agenttool.EventGapItem(agenttool.EventGap{Dropped: 3}), "")
	gap.Source = ev.Source
	gapID := l.append(gap)
	lost := itemEntry(agenttool.EventGapItem(agenttool.EventGap{Lost: true, Cursor: "c1"}), "")
	lost.Source = src.Source
	lostID := l.append(lost)

	m := l.v.Model()
	r := rowOf(t, m, evID)
	want := EventOrigin{Tool: "watch", CallID: "toolu_1", TaskID: "w1"}
	if r.Event == nil || r.Event.ID != "e1" || r.Event.Name != "ci.failed" || !r.Event.Time.Equal(at) || string(r.Event.Data) != `{"job":"build"}` ||
		r.Event.Cause != "toolu_0" || r.Event.Cursor != "c9" || r.Event.Origin != want || r.ResultOf != "toolu_1" || r.Late != nil || r.Delivery != nil {
		t.Errorf("tool event row: ResultOf %q, Event %+v", r.ResultOf, r.Event)
	}
	if r := rowOf(t, m, srcID); r.Event == nil || r.Event.Origin != (EventOrigin{Source: "inotify:/tmp", SourceID: "src-1"}) || r.ResultOf != "" {
		t.Errorf("source event row: ResultOf %q, Event %+v", r.ResultOf, r.Event)
	}
	if r := rowOf(t, m, gapID); r.Gap == nil || r.Gap.Dropped != 3 || r.Gap.Lost || r.Gap.Origin != want || r.ResultOf != "toolu_1" || r.Event != nil {
		t.Errorf("gap row: %+v", r.Gap)
	}
	if r := rowOf(t, m, lostID); r.Gap == nil || !r.Gap.Lost || r.Gap.Cursor != "c1" {
		t.Errorf("lost gap row: %+v", r.Gap)
	}
	// The call's work is still open: an event is not its result.
	if len(m.Open) != 1 || m.Open[0].CallID != "toolu_1" {
		t.Errorf("Open = %+v, want the call's work still open", m.Open)
	}
	if b := callRow(t, m, "toolu_1").Call.Background; b == nil || b.Ended {
		t.Errorf("Background = %+v, want not ended", b)
	}
}

func textItems(items openresponses.Items) []string {
	var out []string
	for _, it := range items {
		if m, ok := it.(*openresponses.Message); ok {
			out = append(out, m.Text())
		}
	}
	return out
}

// What was sent follows the record: it reaches rows built before the
// presentation was written, is drawn once at the last of the entries it
// names, and a later presentation of the same entries replaces it.
func TestWhatWasSentFollowsThePresentationsInForce(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	l.append(itemEntry(interimOutput("toolu_1", "started", "t1"), ""))
	lateID := l.append(itemEntry(lateOutput("toolu_1", "the answer", agentsession.LateCompleted, "t1"), ""))
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_2", CallID: "toolu_2", Name: "task", Arguments: `{}`}, "resp1"))
	otherID := l.append(itemEntry(lateOutput("toolu_2", "x", agentsession.LateCompleted, "t2"), ""))
	if r := rowOf(t, l.v.Model(), lateID); r.Sent != nil {
		t.Fatalf("before any presentation: %+v", r.Sent)
	}

	l.append(agentsession.NewPresentation("claudecli", []string{lateID, otherID}, openresponses.Items{openresponses.UserText("[late] the answer")}))
	m := l.v.Model()
	a, b := rowOf(t, m, lateID), rowOf(t, m, otherID)
	if a.Sent == nil || b.Sent == nil || a.Sent.By != "claudecli" || textItems(a.Sent.Items)[0] != "[late] the answer" {
		t.Fatalf("rows built before the presentation: %+v / %+v", a.Sent, b.Sent)
	}
	if a.Sent.Last || !b.Sent.Last {
		t.Errorf("Last: first %v, second %v; want the items at the last entry", a.Sent.Last, b.Sent.Last)
	}

	l.append(agentsession.NewPresentation("claudecli", []string{lateID, otherID}, openresponses.Items{openresponses.UserText("[late, again] the answer")}))
	m = l.v.Model()
	if a := rowOf(t, m, lateID); a.Sent == nil || textItems(a.Sent.Items)[0] != "[late, again] the answer" {
		t.Errorf("after a replacing presentation: %+v", a.Sent)
	}

	l.append(agentsession.NewPresentationWithdrawn("claudecli", lateID, otherID))
	m = l.v.Model()
	if a := rowOf(t, m, lateID); a.Sent != nil {
		t.Errorf("after a withdrawal: %+v", a.Sent)
	}

	// A session read whole holds the same.
	v := New()
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: l.s})
	if a := rowOf(t, v.Model(), lateID); a.Sent != nil {
		t.Errorf("read whole: %+v", a.Sent)
	}
}

// Live, a late output and an event are shown once as overlay until their
// entries land, then dropped exactly once; the interim output's landing
// is not the late output's.
func TestALateOutputAndAnEventShowOnceLiveUntilTheirEntriesLand(t *testing.T) {
	l := newRecordsLog(t)
	l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	interimID := l.append(itemEntry(interimOutput("toolu_1", "started", "t1"), ""))
	l.append(agentsession.NewRunEnd("run1", agentsession.ReasonDone, "", nil))

	late := lateOutput("toolu_1", "the answer", agentsession.LateCompleted, "t1")
	ev := agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed", Data: json.RawMessage(`{}`)})
	evProv := liveProv(agentturn.TriggerToolEvent, "tool:task", "toolu_1", nil)
	l.v.Live(&agentturn.RunStart{RunID: "run2"})
	for i := 0; i < 2; i++ { // start and end of one item
		l.v.Live(&agentturn.ItemStart{RunID: "run2", Item: late})
		l.v.Live(&agentturn.ItemEnd{RunID: "run2", Item: late})
		// An event is delivered with the trigger it arrived under.
		l.v.Live(&agentturn.ItemStart{RunID: "run2", Item: ev, Provenance: evProv})
		l.v.Live(&agentturn.ItemEnd{RunID: "run2", Item: ev, Provenance: evProv})
	}
	count := func(m Model) (lates, events, other int) {
		for _, r := range m.Rows {
			switch {
			case r.Late != nil:
				lates++
				if r.ResultOf != "toolu_1" {
					t.Errorf("late row: %+v", r)
				}
			case r.Event != nil:
				events++
			case r.Live:
				other++
			}
		}
		return
	}
	if a, b, c := count(l.v.Model()); a != 1 || b != 1 || c != 0 {
		t.Fatalf("live: %d late, %d event, %d other overlay rows; want 1, 1, 0", a, b, c)
	}
	for _, r := range l.v.Model().Rows {
		if r.Late != nil && !r.Live {
			t.Errorf("the late output is committed before its entry: %+v", r)
		}
	}
	// The interim output is on the record already, so the late output
	// is no landed one.
	if r := rowOf(t, l.v.Model(), interimID); r.Live {
		t.Errorf("interim row live")
	}

	lateEntry := itemEntry(late, "")
	lateEntry.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
	l.append(lateEntry)
	if a, b, c := count(l.v.Model()); a != 1 || b != 1 || c != 0 {
		t.Fatalf("late landed: %d late rows (one, committed), %d event overlay, %d other", a, b, c)
	}
	for _, r := range l.v.Model().Rows {
		if r.Late != nil && r.Live {
			t.Errorf("the late output is still shown as overlay beside its entry")
		}
	}
	evEntry := itemEntry(ev, "")
	evEntry.Source = eventTrigger(t, agentturn.TriggerToolEvent, "tool:task", "toolu_1", nil)
	l.append(evEntry)
	m := l.v.Model()
	var lates, events int
	for _, r := range m.Rows {
		if r.Late != nil {
			lates++
		}
		if r.Event != nil {
			events++
		}
		if r.Live {
			t.Errorf("overlay row left: %+v", r)
		}
	}
	if lates != 1 || events != 1 {
		t.Errorf("after both landed: %d late rows, %d event rows; want one each", lates, events)
	}
	// The record ahead of the live stream: an event whose entry landed
	// before its live item is never shown as overlay.
	l.v.Live(&agentturn.ItemEnd{RunID: "run2", Item: ev, Provenance: evProv})
	l.v.Live(&agentturn.ItemEnd{RunID: "run2", Item: late})
	for _, r := range l.v.Model().Rows {
		if r.Live {
			t.Errorf("a landed item shown again as overlay: %+v", r)
		}
	}
}

// A record that holds a trigger's members as JSON (read back from a file)
// names the same origin.
// An event's origin survives a real file: the session is written to a
// jsonl store, opened again, and the trigger's members come back as JSON
// the view reads.
func TestAnEventOriginSurvivesAFileRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Create(ctx, agentsession.Header{Records: agentsession.AllRecords})
	if err != nil {
		t.Fatal(err)
	}
	ev := agentsession.NewItemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed"}))
	ev.Source = eventTrigger(t, agentturn.TriggerToolEvent, "tool:watch", "toolu_1", map[string]string{"task_id": "w1"})
	src := agentsession.NewItemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e2", Name: "file.changed"}))
	src.Source = eventTrigger(t, agentturn.TriggerSourceEvent, "inotify:/tmp", "e2", map[string]string{"source_id": "src-1"})
	for _, e := range []agentsession.Entry{ev, src} {
		if _, err := store.Append(ctx, s.ID(), e); err != nil {
			t.Fatal(err)
		}
	}
	// A second store over the same directory reads the file afresh.
	again, err := jsonl.Open(store.Root())
	if err != nil {
		t.Fatal(err)
	}
	read, err := again.Read(ctx, s.ID())
	if err != nil {
		t.Fatal(err)
	}
	v := New()
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: read})
	got := map[string]EventOrigin{}
	for _, r := range v.Model().Rows {
		if r.Event != nil {
			got[r.Event.ID] = r.Event.Origin
		}
	}
	if want := (EventOrigin{Tool: "watch", CallID: "toolu_1", TaskID: "w1"}); got["e1"] != want {
		t.Errorf("tool event origin read back = %+v, want %+v", got["e1"], want)
	}
	if want := (EventOrigin{Source: "inotify:/tmp", SourceID: "src-1"}); got["e2"] != want {
		t.Errorf("source event origin read back = %+v, want %+v", got["e2"], want)
	}
	if o := originOf(&agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "x"}); !o.IsZero() {
		t.Errorf("a callee trigger names an origin: %+v", o)
	}
}

// liveProv is the provenance an event item is delivered with: the trigger
// it arrived under as its source.
func liveProv(kind, source, ref string, extra map[string]any) *agentturn.Provenance {
	return &agentturn.Provenance{Source: agentturn.Trigger{Kind: kind, Source: source, Ref: ref, Extra: extra}}
}

func liveItem(l *log, run string, item openresponses.Item, p *agentturn.Provenance) {
	l.v.Live(&agentturn.ItemStart{RunID: run, Item: item, Provenance: p})
	l.v.Live(&agentturn.ItemEnd{RunID: run, Item: item, Provenance: p})
}

// rowsOf counts the event and gap rows, live and committed.
func eventRows(m Model) (live, committed int) {
	for _, r := range m.Rows {
		if r.Event == nil && r.Gap == nil {
			continue
		}
		if r.Live {
			live++
		} else {
			committed++
		}
	}
	return
}

// Two producers' identical gaps, or events with one id, are two items: each
// is shown once while it is live, and an entry landing drops its own
// overlay and no other.
func TestTwoProducersIdenticalItemsAreTwoItems(t *testing.T) {
	for _, tc := range []struct {
		name string
		item func() openresponses.Item
	}{
		{"gaps", func() openresponses.Item { return agenttool.EventGapItem(agenttool.EventGap{Dropped: 3}) }},
		{"events", func() openresponses.Item {
			return agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed", Data: json.RawMessage(`{}`)})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newRecordsLog(t)
			l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
			l.v.Live(&agentturn.RunStart{RunID: "run1"})
			a := liveProv(agentturn.TriggerToolEvent, "tool:a", "call_a", map[string]any{"task_id": "ta"})
			b := liveProv(agentturn.TriggerToolEvent, "tool:b", "call_b", map[string]any{"task_id": "tb"})
			liveItem(l, "run1", tc.item(), a)
			liveItem(l, "run1", tc.item(), b)
			if live, committed := eventRows(l.v.Model()); live != 2 || committed != 0 {
				t.Fatalf("both live: %d live, %d committed rows; want 2, 0", live, committed)
			}
			land := func(p *agentturn.Provenance) {
				e := itemEntry(tc.item(), "")
				e.Source = eventTrigger(t, p.Source.Kind, p.Source.Source, p.Source.Ref, nil)
				l.append(e)
			}
			land(a)
			if live, committed := eventRows(l.v.Model()); live != 1 || committed != 1 {
				t.Fatalf("after the first entry: %d live, %d committed; want 1, 1 (the other producer's item is not yet on the record)", live, committed)
			}
			// The live item of the producer whose entry landed is not shown
			// again, and the other still is, once.
			liveItem(l, "run1", tc.item(), a)
			if live, _ := eventRows(l.v.Model()); live != 1 {
				t.Fatalf("a landed item was shown again: %d live rows", live)
			}
			land(b)
			if live, committed := eventRows(l.v.Model()); live != 0 || committed != 2 {
				t.Fatalf("after both entries: %d live, %d committed; want 0, 2", live, committed)
			}
		})
	}
}

// A live event row reads its origin as its landed row does: the task of a
// tool's event and the id of a watched source's.
func TestALiveEventRowHasTheOriginItsLandedRowWill(t *testing.T) {
	l := newRecordsLog(t)
	l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
	l.v.Live(&agentturn.RunStart{RunID: "run1"})
	tool := agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed"})
	src := agenttool.EventItem(agenttool.EventOccurrence{ID: "e2", Name: "file.changed"})
	toolProv := liveProv(agentturn.TriggerToolEvent, "tool:watch", "toolu_1", map[string]any{"task_id": "w1", "event_id": "e1"})
	srcProv := liveProv(agentturn.TriggerSourceEvent, "inotify:/tmp", "e2", map[string]any{"source_id": "src-1"})
	liveItem(l, "run1", tool, toolProv)
	liveItem(l, "run1", src, srcProv)
	origins := func() map[string]EventOrigin {
		out := map[string]EventOrigin{}
		for _, r := range l.v.Model().Rows {
			if r.Event != nil {
				out[r.Event.ID] = r.Event.Origin
			}
		}
		return out
	}
	live := origins()
	if want := (EventOrigin{Tool: "watch", CallID: "toolu_1", TaskID: "w1"}); live["e1"] != want {
		t.Errorf("live tool event origin = %+v, want %+v", live["e1"], want)
	}
	if want := (EventOrigin{Source: "inotify:/tmp", SourceID: "src-1"}); live["e2"] != want {
		t.Errorf("live source event origin = %+v, want %+v", live["e2"], want)
	}
	e1, e2 := itemEntry(tool, ""), itemEntry(src, "")
	e1.Source = eventTrigger(t, agentturn.TriggerToolEvent, "tool:watch", "toolu_1", map[string]string{"task_id": "w1", "event_id": "e1"})
	e2.Source = eventTrigger(t, agentturn.TriggerSourceEvent, "inotify:/tmp", "e2", map[string]string{"source_id": "src-1"})
	l.append(e1)
	l.append(e2)
	landed := origins()
	if landed["e1"] != live["e1"] || landed["e2"] != live["e2"] {
		t.Errorf("landed origins %+v differ from live %+v", landed, live)
	}
}

// Building the model again copies no event and no presented item: they
// are the record's own, shared read-only as Row.Item is, so a row cache
// that compares rows finds the rows of two models the same without
// walking them.
func TestBuildingTheModelAgainCopiesNoEventNorPresentedItem(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	late := l.append(itemEntry(lateOutput("toolu_1", "the answer", agentsession.LateCompleted, "t1"), ""))
	ev := itemEntry(agenttool.EventItem(agenttool.EventOccurrence{ID: "e1", Name: "ci.failed", Data: json.RawMessage(`{"blob":"` + strings.Repeat("x", 4096) + `"}`)}), "")
	ev.Source = eventTrigger(t, agentturn.TriggerToolEvent, "tool:task", "toolu_1", nil)
	evID := l.append(ev)
	l.append(agentsession.NewPresentation("claudecli", []string{late}, openresponses.Items{openresponses.UserText("sent")}))

	a, b := l.v.Model(), l.v.Model()
	ra, rb := rowOf(t, a, late), rowOf(t, b, late)
	if &ra.Sent.Items[0] != &rb.Sent.Items[0] || &ra.Sent.Of[0] != &rb.Sent.Of[0] {
		t.Errorf("the presented items or names were copied for the second model")
	}
	ea, eb := rowOf(t, a, evID), rowOf(t, b, evID)
	if ea.Event != eb.Event {
		t.Errorf("the event was decoded again for the second model")
	}
	if !reflect.DeepEqual(ra, rb) || !reflect.DeepEqual(ea, eb) {
		t.Errorf("the rows of two models of one record differ")
	}
}

// A presentation is replaced whole when a later one names any of its
// entries: the entries it named that the later one does not are sent as
// they are, and show none of the earlier items.
func TestALaterPresentationReplacesAnEarlierOneWhole(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_2", CallID: "toolu_2", Name: "task", Arguments: `{}`}, "resp1"))
	a := l.append(itemEntry(lateOutput("toolu_1", "one", agentsession.LateCompleted, "t1"), ""))
	b := l.append(itemEntry(lateOutput("toolu_2", "two", agentsession.LateCompleted, "t2"), ""))
	l.append(agentsession.NewPresentation("claudecli", []string{a, b}, openresponses.Items{openresponses.UserText("both")}))
	m := l.v.Model()
	if rowOf(t, m, a).Sent == nil || rowOf(t, m, b).Sent == nil {
		t.Fatalf("the first presentation is not in force")
	}
	l.append(agentsession.NewPresentation("claudecli", []string{b}, openresponses.Items{openresponses.UserText("only b")}))
	m = l.v.Model()
	if r := rowOf(t, m, a); r.Sent != nil {
		t.Errorf("the entry the later presentation does not name still shows the earlier items: %+v", r.Sent)
	}
	if r := rowOf(t, m, b); r.Sent == nil || textItems(r.Sent.Items)[0] != "only b" || !r.Sent.Last || len(r.Sent.Of) != 1 {
		t.Errorf("the replaced entry: %+v", r.Sent)
	}
	// A withdrawal of one entry takes the whole presentation with it.
	l2 := newRecordsLog(t)
	l2.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	l2.append(itemEntry(&openresponses.FunctionCall{ID: "fc_2", CallID: "toolu_2", Name: "task", Arguments: `{}`}, "resp1"))
	a2 := l2.append(itemEntry(lateOutput("toolu_1", "one", agentsession.LateCompleted, "t1"), ""))
	b2 := l2.append(itemEntry(lateOutput("toolu_2", "two", agentsession.LateCompleted, "t2"), ""))
	l2.append(agentsession.NewPresentation("claudecli", []string{a2, b2}, openresponses.Items{openresponses.UserText("both")}))
	l2.append(agentsession.NewPresentationWithdrawn("claudecli", b2))
	m = l2.v.Model()
	if rowOf(t, m, a2).Sent != nil || rowOf(t, m, b2).Sent != nil {
		t.Errorf("a withdrawal of one entry left the presentation in force for the other")
	}
}

// A late output that arrives live in the run whose interim output has
// landed already is shown once, and its entry replaces it once.
func TestALateOutputAfterTheInterimLandedInOneRunIsShownOnce(t *testing.T) {
	l := newRecordsLog(t)
	l.append(agentsession.NewRunStart("run1", agentsession.SourceInput, ""))
	l.v.Live(&agentturn.RunStart{RunID: "run1"})
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	l.append(itemEntry(interimOutput("toolu_1", "started", "t1"), ""))
	out := lateOutput("toolu_1", "the answer", agentsession.LateCompleted, "t1")
	count := func() (live, committed int) {
		for _, r := range l.v.Model().Rows {
			if r.Late != nil {
				if r.Live {
					live++
				} else {
					committed++
				}
			}
		}
		return
	}
	liveItem(l, "run1", out, nil)
	liveItem(l, "run1", out, nil)
	if live, committed := count(); live != 1 || committed != 0 {
		t.Fatalf("live: %d overlay, %d committed late rows; want 1, 0", live, committed)
	}
	e := itemEntry(out, "")
	e.Source = &agentsession.Trigger{Kind: agentturn.TriggerCallee, Ref: "toolu_1"}
	l.append(e)
	if live, committed := count(); live != 0 || committed != 1 {
		t.Fatalf("landed: %d overlay, %d committed late rows; want 0, 1", live, committed)
	}
	liveItem(l, "run1", out, nil)
	if live, _ := count(); live != 0 {
		t.Errorf("the landed late output is shown again as overlay")
	}
}

// A presentation is of the line viewed: on a branch from before it, the
// entries are sent as they are, and a presentation of the branch's own is
// the one shown there.
func TestAPresentationIsOfTheBranchViewed(t *testing.T) {
	l := newRecordsLog(t)
	call := l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "task", Arguments: `{}`}, "resp1"))
	main := l.append(itemEntry(lateOutput("toolu_1", "main", agentsession.LateCompleted, "t1"), ""))
	l.append(agentsession.NewPresentation("claudecli", []string{main}, openresponses.Items{openresponses.UserText("main form")}))
	mainLeaf := l.s.Leaf()

	sideLate := itemEntry(lateOutput("toolu_1", "side", agentsession.LateCompleted, "t1"), "")
	sideLate.Parent = call
	side := l.append(sideLate)
	view := func(leaf string) Model {
		if err := l.s.Branch(leaf); err != nil {
			t.Fatal(err)
		}
		l.v.Record(agentsession.Change{Kind: agentsession.Head, Session: l.s, Leaf: leaf})
		return l.v.Model()
	}
	m := view(side)
	if r := rowOf(t, m, side); r.Sent != nil {
		t.Errorf("the side branch shows the main branch's presentation: %+v", r.Sent)
	}
	for _, r := range m.Rows {
		if r.EntryID == main {
			t.Errorf("the main branch's entry is on the side branch's line")
		}
	}
	pres := agentsession.NewPresentation("claudecli", []string{side}, openresponses.Items{openresponses.UserText("side form")})
	pres.Parent = side
	l.append(pres)
	sideLeaf := l.s.Leaf()
	m = view(sideLeaf)
	if r := rowOf(t, m, side); r.Sent == nil || textItems(r.Sent.Items)[0] != "side form" {
		t.Errorf("the side branch's own presentation: %+v", r.Sent)
	}
	m = view(mainLeaf)
	if r := rowOf(t, m, main); r.Sent == nil || textItems(r.Sent.Items)[0] != "main form" {
		t.Errorf("back on the main branch: %+v", r.Sent)
	}
}

// A late output marked as an error result is a completed work whose row
// says so; one without the member does not.
func TestALateOutputMarkedAsAnErrorSaysSo(t *testing.T) {
	for _, isError := range []bool{false, true} {
		l := newRecordsLog(t)
		l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "bash", Arguments: `{}`}, "resp1"))
		l.append(itemEntry(interimOutput("toolu_1", "started task-3", "task-3"), ""))
		out := lateOutput("toolu_1", "exit 2", agentsession.LateCompleted, "task-3")
		if isError {
			agentsession.MarkError(out)
		}
		id := l.append(itemEntry(out, ""))
		if r := rowOf(t, l.v.Model(), id); r.Late == nil || r.Late.IsError != isError || r.Late.Status != agentsession.LateCompleted {
			t.Errorf("marked %v: %+v", isError, r.Late)
		}
	}
}

// An inline output marked as an error result is a failed call though its
// entry does not say failed.
func TestAnInlineOutputMarkedAsAnErrorIsAFailedCall(t *testing.T) {
	l := newRecordsLog(t)
	l.append(itemEntry(&openresponses.FunctionCall{ID: "fc_1", CallID: "toolu_1", Name: "bash", Arguments: `{}`}, "resp1"))
	out := openresponses.NewFunctionCallOutput("toolu_1", "exit 2")
	agentsession.MarkError(out)
	l.append(itemEntry(out, ""))
	if c := callRow(t, l.v.Model(), "toolu_1").Call; !c.Failed {
		t.Errorf("Failed = false for an output marked as an error")
	}
}
