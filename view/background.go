package view

import (
	"encoding/json"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
)

// CallBackground is the work a call started that goes on after the call
// returned: a process left running, a sub-agent run in the background.
// The call's result says only that the work started; the record's
// agenttool.Background entries, filed beside the call by its call_id,
// say whether it is still in motion. Call.Background is set when the
// record holds one for the call.
type CallBackground struct {
	// Kind names the work, as the tool wrote it: "process", "agent".
	Kind string
	// ID is the work's own handle (a process id), "" for none.
	ID string
	// Started is when the work started, the started record's time. Zero
	// when the record holds only an ended one.
	Started time.Time
	// Ended is set once the work has ended: the record holds an ended
	// record for the call, newer than any started one, or a delivered
	// result answers the call (a host that wrote no ended record).
	Ended bool
	// EndedAt is when the work ended, the ended record's time, or the
	// delivered result's entry's. Zero when neither says.
	EndedAt time.Time
	// Reason says how the work ended, as the ended record words it
	// ("exited 0", "stopped"), or the delivered result's outcome. "" when
	// it says none, and while the work is in motion.
	Reason string
}

// noteBackground reads a custom entry as a background record of the call
// it names, the newest record of a call deciding its phase. An entry that
// is not one, names no call or does not decode says nothing.
func (v *View) noteBackground(c *agentsession.CustomEntry) {
	if c.NS != agenttool.BackgroundNS || c.CallID == "" {
		return
	}
	var b agenttool.Background
	if json.Unmarshal(c.Data, &b) != nil {
		return
	}
	at := b.At
	if at.IsZero() {
		at = c.Timestamp
	}
	cur := v.background[c.CallID]
	if b.Kind != "" {
		cur.Kind = b.Kind
	}
	if b.ID != "" {
		cur.ID = b.ID
	}
	switch b.Phase {
	case agenttool.BackgroundStarted:
		cur.Started, cur.Ended, cur.EndedAt, cur.Reason = at, false, time.Time{}, ""
	case agenttool.BackgroundEnded:
		cur.Ended, cur.EndedAt, cur.Reason = true, at, b.Reason
	default:
		return
	}
	if v.background == nil {
		v.background = map[string]CallBackground{}
	}
	v.background[c.CallID] = cur
}

// backgroundOf is the background state of call callID, copied, with the
// delivered results on the line (results, by the call they answer)
// ending work no ended record has ended. nil for a call the record holds
// no background record of.
func (v *View) backgroundOf(callID string, results map[string]delivered) *CallBackground {
	b, ok := v.background[callID]
	if !ok {
		return nil
	}
	if r, ok := results[callID]; ok && !b.Ended {
		b.Ended, b.EndedAt, b.Reason = true, r.at, r.outcome
	}
	return &b
}

// delivered is what a delivered result says of the work it ends.
type delivered struct {
	at      time.Time
	outcome string
}
