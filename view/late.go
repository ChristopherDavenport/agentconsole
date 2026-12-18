package view

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/openresponses"
)

// Since agentsession format 0.26 a background task's late result is a
// second function_call_output of its call (Row.Late), the first being the
// interim one the call returned at once (Row.Interim); a task's or a
// tool's event is an item of its own (Row.Event, Row.Gap), no user
// message; and how an adapter sent entries to the model where that was
// not as they stand is a presentation entry (Row.Sent). A session written
// before keeps its framed user messages, which Row.Delivery reads.

// Late is a call's late output: the true result of work the call started
// and went on without, delivered after the call's turn. The output's text
// is the row's Item.
type Late struct {
	// Status is how the work ended: agentsession.LateCompleted,
	// LateFailed or LateCancelled.
	Status string
	// Task is the callee's id for the work, "" when the record names
	// none.
	Task string
	// IsError is set when the late output is marked as an error result
	// (the tool ran and its answer says it failed): a work whose Status is
	// completed can have it, a background job that exited non-zero.
	IsError bool
	// CallTool is the tool of the call (Row's ResultOf), as the record
	// names it, wherever that call is in the session. A client draws the
	// result in that call's colors. "" when the record holds no such
	// call.
	CallTool string
}

// Interim is a call's interim output: what the call returned at once
// when its work went on in the background. Its late output, if the
// record holds one, is the call's true result.
type Interim struct {
	// Task is the callee's id for the work, "" when the record names
	// none.
	Task string
}

// EventOrigin is where an event came from, as the entry's source trigger
// names it (agentturn's tool-event and source-event kinds): the agent's to
// say, never the emitter's.
type EventOrigin struct {
	// Tool, CallID and TaskID name an emitting call and the task whose
	// work emitted it ("" for the call's own); "" for a watched source.
	Tool, CallID, TaskID string
	// Source is a watched source's own name and SourceID its id; "" for a
	// call.
	Source, SourceID string
}

// IsZero reports whether the origin names nothing: a record that says no
// source for the item.
func (o EventOrigin) IsZero() bool { return o == EventOrigin{} }

// Event is an event item (agenttool:event) read apart, as agenttool's
// EventOf reads it, with its origin. Its fields are the producer's text:
// clean them before drawing.
type Event struct {
	// ID, Name, Time, Data, Cause and Cursor are the occurrence's.
	ID, Name string
	Time     time.Time
	// Data is the payload, a JSON value, kept raw.
	Data          json.RawMessage
	Cause, Cursor string
	// Origin is read from the entry's source trigger; zero for an item
	// whose source is not one.
	Origin EventOrigin
}

// Gap is an event gap item (agenttool:event_gap): events the agent did not
// take.
type Gap struct {
	// Dropped is how many were dropped, 0 when not counted.
	Dropped int
	// Lost says events were lost before Cursor.
	Lost   bool
	Cursor string
	// Origin is as Event's.
	Origin EventOrigin
}

// Sent is what a presentation in force says the model was sent in place
// of the items of the entries it names (agentsession's PresentationEntry):
// the adapter's own rewrite of them, such as a late output sent as a user
// message. The items are the adapter's text, not the client's: clean them
// before drawing. A presentation names several entries as a rule; each
// of their rows carries the same Sent, and Last marks the one the items
// stand at.
type Sent struct {
	// By is the issuer of the adapter that presented, or the harness.
	By string
	// Items are what was sent, in order.
	Items openresponses.Items
	// Of are the entries the presentation names.
	Of []string
	// Last is set on the row of the last of Of on the line: where the
	// items were sent, and where a client draws them once.
	Last bool
}

// isEventItem reports whether item is an event or an event gap.
func isEventItem(item openresponses.Item) bool {
	if _, ok := agenttool.EventOf(item); ok {
		return true
	}
	_, ok := agenttool.EventGapOf(item)
	return ok
}

// identity is the id an item is matched by across the live stream and the
// record: its own, or for an event item what the occurrence says of itself
// (an id is the source's, so two producers may repeat one: the name and the
// time narrow it) and where it came from, the trigger the item arrived under
// (live, the provenance's source; on the record, the entry's), since two
// producers' identical events or gaps are two items. "" for an item with
// none.
func identity(item openresponses.Item, src *agentsession.Trigger) string {
	if id := client.ItemID(item); id != "" {
		return id
	}
	origin := ""
	if src != nil {
		origin = "\x00" + src.Kind + "\x00" + src.Source + "\x00" + src.Ref
	}
	if ev, ok := agenttool.EventOf(item); ok {
		return fmt.Sprintf("event\x00%s\x00%s\x00%d\x00%s%s", ev.ID, ev.Name, ev.Time.UnixNano(), ev.Cursor, origin)
	}
	if g, ok := agenttool.EventGapOf(item); ok {
		return fmt.Sprintf("gap\x00%d\x00%t\x00%s%s", g.Dropped, g.Lost, g.Cursor, origin)
	}
	return ""
}

// originOf reads the origin a trigger names: agentturn's tool-event
// trigger (source "tool:<name>", ref the call, extra task_id) and
// source-event trigger (source the watched source, extra source_id). A
// trigger of any other kind, or none, is the zero origin.
func originOf(t *agentsession.Trigger) EventOrigin {
	if t == nil {
		return EventOrigin{}
	}
	switch t.Kind {
	case "tool-event":
		return EventOrigin{Tool: strings.TrimPrefix(t.Source, "tool:"), CallID: t.Ref, TaskID: memberString(t, "task_id")}
	case "source-event":
		id := memberString(t, "source_id")
		o := EventOrigin{SourceID: id, Source: t.Source}
		if id == "" {
			o.SourceID = t.Source
		}
		return o
	}
	return EventOrigin{}
}

// memberString is a string member of a trigger the format does not define.
func memberString(t *agentsession.Trigger, name string) string {
	raw, ok := t.Unknown[name]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// settleLate sets what a row's item says of the late result, interim
// output or event it is, with the trigger its entry names as source. The
// row's Item must be set. cached says the item is an entry's, which never
// changes, so what is read of an event or a gap is kept (v.decoded) and
// shared by every model, read-only, as Row.Item is: an event's payload is
// up to the agent's EventDataBytes and a model is built at every step.
func (v *View) settleLate(r *Row, src *agentsession.Trigger, cached bool) {
	switch x := r.Item.(type) {
	case *openresponses.FunctionCallOutput:
		if l, ok := openresponses.ItemLate(x); ok {
			r.Late = &Late{Status: l.Status, Task: l.Task, IsError: agentsession.IsErrorOf(x)}
			r.ResultOf = x.CallID
		} else if in, ok := openresponses.ItemInterim(x); ok {
			r.Interim = &Interim{Task: in.Task}
		}
	case *openresponses.UnknownItem:
		d, ok := v.decoded[x]
		if !cached || !ok {
			d = decodeEvent(x, src)
			if cached && (d.ev != nil || d.gap != nil) {
				if v.decoded == nil {
					v.decoded = map[*openresponses.UnknownItem]decodedEvent{}
				}
				v.decoded[x] = d
			}
		}
		switch {
		case d.ev != nil:
			r.Event, r.ResultOf = d.ev, d.ev.Origin.CallID
		case d.gap != nil:
			r.Gap, r.ResultOf = d.gap, d.gap.Origin.CallID
		}
	}
}

// decodedEvent is an event or a gap read from its item, one of the two set.
type decodedEvent struct {
	ev  *Event
	gap *Gap
}

func decodeEvent(x *openresponses.UnknownItem, src *agentsession.Trigger) decodedEvent {
	if ev, ok := agenttool.EventOf(x); ok {
		return decodedEvent{ev: &Event{ID: ev.ID, Name: ev.Name, Time: ev.Time, Data: ev.Data, Cause: ev.Cause, Cursor: ev.Cursor, Origin: originOf(src)}}
	}
	if g, ok := agenttool.EventGapOf(x); ok {
		return decodedEvent{gap: &Gap{Dropped: g.Dropped, Lost: g.Lost, Cursor: g.Cursor, Origin: originOf(src)}}
	}
	return decodedEvent{}
}

// settleSent gives the rows the presentations in force on the path say
// the model was sent in place of them. It reads the path whole each time,
// so a presentation written after its rows reaches them, and a later one
// that replaces an earlier one replaces it.
func settleSent(rows []Row, path []agentsession.Entry) {
	has := false
	for _, e := range path {
		if _, ok := e.(*agentsession.PresentationEntry); ok {
			has = true
			break
		}
	}
	if !has {
		return
	}
	byEntry := map[string]*agentsession.PresentationEntry{}
	for _, p := range agentsession.PresentationsInForce(path) {
		for _, id := range p.Of {
			byEntry[id] = p
		}
	}
	// The last of a presentation's entries on the line is where it was
	// sent.
	last := map[*agentsession.PresentationEntry]string{}
	for _, e := range path {
		if p := byEntry[e.Base().ID]; p != nil {
			last[p] = e.Base().ID
		}
	}
	for i := range rows {
		p := byEntry[rows[i].EntryID]
		if p == nil {
			continue
		}
		// The items and the names are the entry's own, shared read-only as
		// Row.Item is: nothing is copied per model, and a row cache that
		// compares rows finds them the same.
		rows[i].Sent = &Sent{By: p.By, Items: p.Items, Of: p.Of, Last: last[p] == rows[i].EntryID}
	}
}
