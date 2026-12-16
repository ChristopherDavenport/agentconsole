package view

import (
	"strings"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"
)

// Branch is one branch tip of the session, for a tree view.
type Branch struct {
	// Leaf is the item the branch rests on (Model.Leaves holds the same
	// IDs).
	Leaf string
	// Label names the branch by its newest message: who wrote it ("agent"
	// for the assistant role) and its first words. A branch with no
	// message on it is labelled "(no message)".
	Label string
	// Role is the role of that message.
	Role string
	// RunID is the run of the nearest run entry at or behind the tip.
	RunID string
	// Time is when the tip entry was written.
	Time time.Time
	// Current is set for the branch the view is on.
	Current bool
	// Open counts the calls the branch's line left owed an output, which
	// moving the head there would show (as permissions or cut-off
	// calls): those its last run's end lists as pending with no output
	// after, or, for a last run with no end (the process stopped during
	// it), those dispatched with no output. 0 on the branch the view is
	// on, whose calls are the Model's Permissions and CutOff.
	Open int
}

// Link is a link entry of the session: a subsession it spawned, a
// callee in another system, a successor it was continued in, a fork or a
// judge. A cancel notice is not a link of its own: it marks the callee
// link it names (CancelSent).
type Link struct {
	// Rel is the link's relation: agentsession.RelSubsession, RelPeer,
	// RelContinuedIn, RelForkOf or RelJudgedBy.
	Rel string
	// Session is the other session. It is empty for a callee in another
	// system that published no session ID.
	Session string
	// CallID is the call that spawned a subsession or reached a peer,
	// when the link says.
	CallID string
	// SpawnID is set instead of CallID on the link to a child the host
	// started itself, and not a call.
	SpawnID string
	// Entry is the link entry's own ID.
	Entry string
	// Time is when the link entry was written.
	Time time.Time
	// URL, Task and Context name a callee in another system, reached
	// over a protocol such as A2A, on a subsession or peer link: the
	// endpoint the call was sent to, the callee's task (empty when it
	// answered without one) and its conversation. URL is empty for a
	// subsession of this store.
	URL     string
	Task    string
	Context string
	// CancelSent is set when a cancel notice names this link: the caller
	// told the callee it no longer wanted the work and did not wait. It
	// does not say the work stopped.
	CancelSent bool
}

// Origin is where a session came from, from its header: the session it
// was forked, continued or spawned from, and the entry it was forked at.
type Origin struct {
	// ParentSession is the header's parent_session: the origin of a
	// fork, the predecessor of a continuation, or the parent of a
	// subsession.
	ParentSession string
	// Base is the entry of ParentSession the session was forked at, "" for
	// a session that is not a fork.
	Base string
	// SpawnedBy is the header's spawned_by: the call that spawned the
	// session, for a subsession.
	SpawnedBy string
	// Inherited is how many entries the viewed line opens with that the
	// session did not write, for a subsession that is a fork: one whose
	// header carries both Base and SpawnedBy, a child that began from
	// its parent's conversation. They are the parent's, shown in the
	// parent, and the model leaves them out of Rows, Calls, Usage, Run,
	// Worked and Links, which are the child's own; LastCall and Cache
	// read them, since the child's requests carry them. It is zero for
	// every other session, an ordinary fork included, whose line is
	// shown whole.
	Inherited int
}

// labelHops bounds the walk behind a tip that looks for a message and a
// run: a branch of nothing but tool calls is labelled by what it has.
const labelHops = 64

// labelWords bounds a branch label.
const (
	labelWords = 8
	labelRunes = 60
)

// branchesOf describes the tips, newest first (the order of the file,
// reversed). The session is read and not kept.
func branchesOf(s *agentsession.Session, tips []string, current string) []Branch {
	out := make([]Branch, 0, len(tips))
	for i := len(tips) - 1; i >= 0; i-- {
		out = append(out, describe(s, tips[i], tips[i] == current))
	}
	return out
}

func describe(s *agentsession.Session, tip string, current bool) Branch {
	b := Branch{Leaf: tip, Current: current, Label: "(no message)"}
	if !current {
		b.Open = openCalls(s, lineEnd(s, tip))
	}
	if e, ok := s.Entry(tip); ok {
		b.Time = e.Base().Timestamp
	}
	haveMsg, haveRun := false, false
	for id, hops := tip, 0; id != "" && hops < labelHops && !(haveMsg && haveRun); hops++ {
		e, ok := s.Entry(id)
		if !ok {
			break
		}
		switch x := e.(type) {
		case *agentsession.ItemEntry:
			if m, ok := x.Item.(*openresponses.Message); ok && !haveMsg && x.IsVisible() {
				haveMsg = true
				b.Role = string(m.Role)
				who := string(m.Role)
				if m.Role == openresponses.RoleAssistant {
					who = "agent"
				}
				b.Label = who + ": " + firstWords(m.Text())
			}
		case *agentsession.RunEntry:
			if !haveRun {
				haveRun, b.RunID = true, x.RunID
			}
		}
		id = e.Base().Parent
	}
	return b
}

// firstWords is the start of a text, on one line.
func firstWords(text string) string {
	words := strings.Fields(text)
	more := false
	if len(words) > labelWords {
		words, more = words[:labelWords], true
	}
	out := strings.Join(words, " ")
	if r := []rune(out); len(r) > labelRunes {
		out, more = string(r[:labelRunes]), true
	}
	if more {
		out += "…"
	}
	if out == "" {
		return "(empty)"
	}
	return out
}

// At renders the line of s that ends at leaf, as a view attached to the
// session with its head there would, and nothing live: no overlay, and
// no turn. It reads s and keeps nothing, so a caller can pass a session
// it read for the purpose, the session a fork came from or one a link
// names, and show it without following it. Its Permissions and CutOff
// are the record's reading of the line, which a read-only display does
// not offer to answer.
func At(s *agentsession.Session, leaf string) Model {
	v := New()
	v.Record(agentsession.Change{Kind: agentsession.Snapshot, Session: s})
	if leaf != "" {
		v.Record(agentsession.Change{Kind: agentsession.Head, Session: s, Leaf: leaf})
	}
	return v.Model()
}

// openCalls counts the calls the line ending at end left owed an
// output, walking back from end to its last run entry: an end's pending
// calls with no output after it, or, when the last is a start (a run
// that never ended), the calls dispatched since with no output.
func openCalls(s *agentsession.Session, end string) int {
	outs := map[string]bool{}
	dispatched := map[string]bool{}
	for id, hops := end, 0; id != "" && hops <= s.Len(); hops++ {
		e, ok := s.Entry(id)
		if !ok {
			break
		}
		switch x := e.(type) {
		case *agentsession.ItemEntry:
			if o, ok := x.Item.(*openresponses.FunctionCallOutput); ok {
				outs[o.CallID] = true
			}
		case *agentsession.DispatchEntry:
			dispatched[x.CallID] = true
		case *agentsession.RunEntry:
			n := 0
			if x.IsEnd() {
				for _, c := range x.Pending {
					if !outs[c] {
						n++
					}
				}
				return n
			}
			if x.IsStart() {
				for c := range dispatched {
					if !outs[c] {
						n++
					}
				}
				return n
			}
		}
		id = e.Base().Parent
	}
	return 0
}
