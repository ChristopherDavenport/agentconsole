package view

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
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

// Open is work the record holds open (agenttool RFC 0002's "open"): a
// task, a process or other work a call started that goes on after the
// call returned, or a watched source the session listens to. Its latest
// record is a started one. [Model.Open] lists them.
type Open struct {
	// Kind names the work, as its record does: "task", "source", or what
	// a tool wrote ("process", "agent").
	Kind string
	// ID is the work's own handle, or the source's id; "" for none.
	ID string
	// CallID is the call that started the work, "" for a watched source,
	// which is the session's.
	CallID string
	// Tool is the tool of the call that started it, when the record
	// holds the call; "" for a source.
	Tool string
	// What says what it is, for a reader: a source's Source, or a short
	// label from the call's arguments (its command, its description).
	// It is the record's text, not the client's: clean it before
	// drawing it.
	What string
	// Started is when the work or the watch started, by its latest
	// started record.
	Started time.Time
	// Consent is who allowed its events to start runs, as its latest
	// started record declares it ("config", "person", "rule:..."), ""
	// for none.
	Consent string
	// MayStart is whether it may start a run: true for a task a call
	// started (kind "task"), since its late result may, and for a
	// source only when it has a consent agenttool.ValidConsent takes.
	// Other work a call left running (a process run as no task) is
	// listed but may not: what it delivers waits for a run something
	// else starts (agenttool RFC 0002, Every run nobody asked for is
	// declared).
	MayStart bool
}

// openSource is what the view keeps of a watched source's records.
type openSource struct {
	id, source, consent string
	started             time.Time
	ended               bool
	seq                 int
}

// noteBackground reads a custom entry as a background record of the call
// it names, the newest record of a call deciding its phase, or as a
// watched source's, the session's own. An entry that is not one, names
// no call and is no source's, or does not decode says nothing.
func (v *View) noteBackground(c *agentsession.CustomEntry) {
	if c.NS != agenttool.BackgroundNS {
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
	if c.CallID == "" {
		v.noteSource(b, at)
		return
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
	v.noteWork(c.CallID, b, at)
}

// workKey names one piece of work a call started: a call may start
// several (a process and a task), each with its own records.
type workKey struct{ call, kind, id string }

// openCallWork is what the view keeps of one piece of a call's work.
type openCallWork struct {
	started time.Time
	ended   bool
	consent string
	seq     int
}

// noteWork reads a call's background record as the record of the work
// it names, by its kind and id. A started record opens that work, its
// consent the record's. An ended one ends every work of the call it
// matches: the call's works of its kind and id, a field it leaves out
// matching any, so an ended record naming neither ends them all; one
// that matches none is kept as ended.
func (v *View) noteWork(callID string, b agenttool.Background, at time.Time) {
	if v.works == nil {
		v.works = map[workKey]openCallWork{}
	}
	key := workKey{callID, b.Kind, b.ID}
	if b.Phase == agenttool.BackgroundStarted {
		w, seen := v.works[key]
		if !seen {
			v.seqOpen++
			w.seq = v.seqOpen
		}
		w.started, w.ended, w.consent = at, false, b.Consent
		v.works[key] = w
		return
	}
	matched := false
	for k, w := range v.works {
		if k.call != callID || (b.Kind != "" && k.kind != b.Kind) || (b.ID != "" && k.id != b.ID) {
			continue
		}
		w.ended, matched = true, true
		v.works[k] = w
	}
	if !matched {
		v.seqOpen++
		v.works[key] = openCallWork{ended: true, seq: v.seqOpen}
	}
}

// noteSource reads a session-scoped background record, one of kind
// source: the latest record of a source's id decides whether it is open,
// and a started one rewrites what it is and its consent.
func (v *View) noteSource(b agenttool.Background, at time.Time) {
	if b.Kind != agenttool.BackgroundKindSource || b.ID == "" {
		return
	}
	cur, seen := v.sources[b.ID]
	if !seen {
		v.seqOpen++
		cur = openSource{id: b.ID, seq: v.seqOpen}
	}
	switch b.Phase {
	case agenttool.BackgroundStarted:
		cur.started, cur.ended, cur.consent = at, false, b.Consent
		if b.Source != "" {
			cur.source = b.Source
		}
	case agenttool.BackgroundEnded:
		cur.ended = true
	default:
		return
	}
	if v.sources == nil {
		v.sources = map[string]openSource{}
	}
	v.sources[b.ID] = cur
}

// openWork is what is open, by the records on any branch: each work a
// call started (by its kind and id: a call may start several) whose
// latest record is started and that no delivered result on the line
// (results) has settled, and each source whose latest record is
// started, in the order they started. A delivered result answers the
// call, so it settles every work of the call no ended record has.
func (v *View) openWork(results map[string]delivered, interim map[string]interimWork) []Open {
	type item struct {
		o   Open
		seq int
	}
	var all []item
	for k, w := range v.works {
		if _, settled := results[k.call]; w.ended || settled || w.started.IsZero() {
			continue
		}
		all = append(all, item{Open{Kind: k.kind, ID: k.id, CallID: k.call, Tool: v.callTools[k.call], What: v.callLabels[k.call],
			Started: w.started, Consent: w.consent, MayStart: k.kind == agenttool.BackgroundKindTask}, w.seq})
	}
	for call, in := range interim {
		// A call that returned an interim output and has no late output
		// yet has work open, whether or not a background record says so.
		if _, settled := results[call]; settled {
			continue
		}
		known := false
		for k := range v.works {
			known = known || (k.call == call && k.kind == agenttool.BackgroundKindTask)
		}
		if known {
			continue
		}
		all = append(all, item{Open{Kind: agenttool.BackgroundKindTask, ID: in.task, CallID: call, Tool: v.callTools[call], What: v.callLabels[call],
			Started: in.at, MayStart: true}, 0})
	}
	for _, s := range v.sources {
		if s.ended {
			continue
		}
		what := s.source
		if what == "" {
			what = s.id
		}
		all = append(all, item{Open{Kind: agenttool.BackgroundKindSource, ID: s.id, What: what, Started: s.started,
			Consent: s.consent, MayStart: s.consent != "" && agenttool.ValidConsent(s.consent)}, s.seq})
	}
	slices.SortFunc(all, func(a, b item) int {
		if c := a.o.Started.Compare(b.o.Started); c != 0 {
			return c
		}
		if c := cmp.Compare(a.seq, b.seq); c != 0 {
			return c
		}
		return cmp.Compare(a.o.ID, b.o.ID)
	})
	var out []Open
	for _, it := range all {
		out = append(out, it.o)
	}
	return out
}

// labelKeys are the arguments a call's label is read from, the first a
// call has as a string: what most tools that start work take.
var labelKeys = []string{"description", "command", "cmd", "prompt", "task", "query", "path", "url", "name"}

// maxLabel is how many runes of an argument a call's label keeps.
const maxLabel = 80

// callLabel is a short label for a call from its arguments, a JSON
// object: the first of labelKeys it holds as a string, on one line and
// cut to maxLabel runes; "" when it holds none.
func callLabel(args string) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &obj) != nil {
		return ""
	}
	for _, k := range labelKeys {
		var s string
		if raw, ok := obj[k]; !ok || json.Unmarshal(raw, &s) != nil {
			continue
		}
		s = strings.Join(strings.Fields(s), " ")
		if s == "" {
			continue
		}
		if r := []rune(s); len(r) > maxLabel {
			s = string(r[:maxLabel-1]) + "…"
		}
		return s
	}
	return ""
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

// interimWork is a call whose output so far is its interim one.
type interimWork struct {
	task string
	at   time.Time
}
