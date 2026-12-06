package view

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// A live dispatch is stamped on the view's clock, and the record's
// dispatch entry, once it lands, says when the call started instead.
func TestARunningCallStartsAtItsDispatch(t *testing.T) {
	l := newLog(t)
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	l.v.now = func() time.Time { return at }
	call := &openresponses.FunctionCall{ID: "fc1", CallID: "c1", Name: "bash", Arguments: `{}`}
	l.v.Live(&agentturn.RunStart{RunID: "run1"})
	l.stream("run1", "resp1", call, true)
	l.v.Live(&agentturn.ToolStart{RunID: "run1", CallID: "c1", Name: "bash", Args: json.RawMessage(call.Arguments)})
	if c := l.v.Model().Rows[0].Call; !c.Started.IsZero() {
		t.Fatalf("an open call has a start: %v", c.Started)
	}
	l.v.Live(&agentturn.ToolDispatch{RunID: "run1", CallID: "c1", Name: "bash"})
	if c := l.v.Model().Rows[0].Call; !c.Started.Equal(at) {
		t.Fatalf("started = %v, want the clock's %v", c.Started, at)
	}

	callEntry := l.append(itemEntry(call, "resp1"))
	rec := at.Add(-time.Second)
	d := agentsession.NewDispatch("c1", callEntry)
	d.Timestamp = rec
	l.append(d)
	if c := l.v.Model().Rows[0].Call; c.State != CallRunning || !c.Started.Equal(rec) {
		t.Fatalf("after the dispatch entry: %+v, want started %v", c, rec)
	}
}

// Without a clock a live dispatch has no start.
func TestNoClockNoStart(t *testing.T) {
	l := newLog(t)
	call := &openresponses.FunctionCall{ID: "fc1", CallID: "c1", Name: "bash", Arguments: `{}`}
	l.v.Live(&agentturn.RunStart{RunID: "run1"})
	l.stream("run1", "resp1", call, true)
	l.v.Live(&agentturn.ToolDispatch{RunID: "run1", CallID: "c1", Name: "bash"})
	if c := l.v.Model().Rows[0].Call; c.State != CallRunning || !c.Started.IsZero() {
		t.Fatalf("running without a clock: %+v", c)
	}
}
