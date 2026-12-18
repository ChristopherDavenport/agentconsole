// Package view is the reconciler: a pure model that takes the record's
// changes and the agent's live events, in whatever order they arrive,
// and produces what a client renders.
//
// The rule is the plan's: the record is the truth for everything
// committed, and live events cover only what is not. So a rendering is
// the path's items from the record, then an overlay of what is in flight
// on top: items still streaming, calls opened and not answered, the state
// of the turn, the permissions that are out. An overlay item is dropped
// when the entry carrying it lands, matched on the item's ID within its
// response, or on the call ID for a function call and its output.
//
// # Order independence
//
// The record and the live stream reach a client through two paths, and
// an entry is written before the live event that follows it is queued,
// so a follower can deliver the entry first. The view therefore remembers
// what has landed and ignores a live event for an item that has: an entry
// never leaves a ghost behind it. A landed item is shown once, from the
// record; an overlay item is shown once, until its entry lands.
//
// # The recorder's lags
//
// The overlay waits for the entry, never for the event.
//   - A live item_end is not a commit. A model item that completes
//     before the stream names its response is written at response_end,
//     so its overlay copy stays through [agentturn.ItemEnd] and
//     [agentturn.ResponseEnd] until the entry lands.
//   - A config entry is written by the next entry-writing event, so the
//     record's model lags the model of the turn running. Both are
//     reported: [Model.Config] is the record's, [Turn.Model] the
//     turn's.
//   - A run's end flushes what is left of its overlay, but only once the
//     record holds the run's end entry as well, which is written after
//     everything the run wrote. Flushing at the live event alone would
//     drop an item whose entry the follower has not delivered yet.
//
// # Limits
//
// An item with no ID, which only the loop appends (a prompt, a steered
// message), has no key to reconcile on and is never overlaid: the
// recorder writes it in the barrier of its item_end, so it is on the
// record before the model is called. A function call output is not
// overlaid either; the call row carries the result until the output
// lands. A model that streams items with no ID would not show them live.
//
// A View is not safe for concurrent use; a client drives it from one
// goroutine.
package view

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/incomplete"
)

// TurnState says what the agent is doing.
type TurnState int

// Turn states.
const (
	// Idle: no run is going and nothing waits.
	Idle TurnState = iota
	// Running: a run is going.
	Running
	// RequiresAction: the last run ended with calls waiting for an
	// answer, which [Model.Permissions] lists.
	RequiresAction
)

// String names the state.
func (s TurnState) String() string {
	switch s {
	case Idle:
		return "idle"
	case Running:
		return "running"
	case RequiresAction:
		return "requires_action"
	}
	return "unknown"
}

// Turn is the state of the run, from live events alone.
type Turn struct {
	State TurnState
	RunID string
	// Number is the turn within the run, from 1, and 0 between runs.
	Number int
	// Model is the model the turn is calling, which can be ahead of
	// [Model.Config]: the config entry is written by the next
	// entry-writing event.
	Model string
	// Withheld is set when the last run ended because a guard withheld
	// a message: the text that streamed was never committed.
	Withheld bool
	// Cause is what stopped the last run, when it ended with
	// [agentturn.ReasonStopped] (a turn limit, a hook, a guard, a tool
	// that ended it, a refusal, the provider's content filter, the
	// output limit), and "" otherwise. It is the live end's; the
	// record's is [Run.Cause], which a client prefers once the run's end
	// entry is on the line.
	Cause agentturn.StopCause
	// Incomplete is the live end's [agentturn.RunEnd.Incomplete]: the
	// details of the response the provider ended incomplete, when its
	// content filter stopped the last run ([agentturn.StopContentFilter])
	// or its output limit cut it ([agentturn.StopMaxOutputTokens], or
	// another stop after the cut), extension members such as
	// anthropic.refusal_category in Extra; nil for any other end. The
	// record's is [Run.Incomplete].
	Incomplete *openresponses.IncompleteDetails
	// Err is what failed the last run, when it ended with
	// [agentturn.ReasonError], and nil otherwise: the live end's.
	Err error
	// Attempt is the number of the model call that failed and is being
	// retried, 0 when none is.
	Attempt int
}

// CallState says how far a call got.
type CallState int

// Call states.
const (
	// CallOpen: the call is on the record or the stream and has not
	// reached its tool.
	CallOpen CallState = iota
	// CallRunning: the call was handed to its tool.
	CallRunning
	// CallEnded: the call ended and Output holds what the model sees.
	CallEnded
	// CallBlocked: a policy refused the call; Output says why.
	CallBlocked
	// CallDeferred: the call waits for an answer.
	CallDeferred
	// CallCutOff: an abort or a failure ended the run with the call
	// unanswered. It is not a question; the next prompt answers it.
	CallCutOff
	// CallReturned: the call's tool returned and the record holds its
	// result (format 0.15), but the output did not join the
	// conversation before the run stopped. It ran; it is never asked
	// about or run again, and Output is the result the harness that
	// continues will append.
	CallReturned
)

// String names the state.
func (s CallState) String() string {
	switch s {
	case CallOpen:
		return "open"
	case CallRunning:
		return "running"
	case CallEnded:
		return "ended"
	case CallBlocked:
		return "blocked"
	case CallDeferred:
		return "deferred"
	case CallCutOff:
		return "cut_off"
	case CallReturned:
		return "returned"
	}
	return "unknown"
}

// Call is how a function call stands.
type Call struct {
	CallID string
	Name   string
	Args   string
	// Schema is the parameters schema of the tool the call names, as the
	// config in force where the call sits on the line holds it: the tool
	// the call was made against, which a later config may have changed
	// or dropped. A live call takes the config in force at the end of
	// the line. It is nil when the config names no such function tool,
	// and for a child call, which another agent's tools made.
	Schema json.RawMessage
	State  CallState
	// Partial is the latest progress of a running tool.
	Partial string
	// Started is when the call was last handed to its tool: the
	// record's latest dispatch entry, or, live before it lands, the
	// view's clock at the dispatch event (WithClock). Zero when neither
	// says, so a front shows a running call's elapsed time only when it
	// is known.
	Started time.Time
	// Output is what the model sees, once the call has ended.
	Output string
	// Committed is set when the output is on the record, so the call is
	// answered for good; before that Output is live.
	Committed bool
	// Failed is set when the output reports that the call failed: the
	// record's output entry is marked failed (format 0.14), or, live,
	// the tool ended with an error.
	Failed bool
	// HeldBeside marks a deferred call held only beside another call's
	// question (agentturn's ToolDecision.Held, the record's
	// agentturn:held): it is not asked about, and the answers to its
	// batch decide it.
	HeldBeside bool
	// Withdrawn is the reason of the latest withdrawal of the call's
	// dispatch (a reject carrying withdrawn): the hand-off was taken
	// back before the tool ran, and the call is read as never started.
	// "" when there is none.
	Withdrawn string
	// Verdict and Reason are the last policy decision the record holds
	// for the call, and Reason the question of a deferred one.
	Verdict string
	Reason  string
	// Children are the calls this call's tool made, live only.
	Children []Call
	// Background is the work the call started that goes on after it
	// returned, as the record's agenttool.Background entries for the
	// call say: nil for a call that started none. A call whose work has
	// not ended is in motion though the call itself has ended.
	Background *CallBackground
	// Late is set on the Call a renderer is handed to draw a call's late
	// result (agentsession format 0.26): the work the call started went on
	// after the call returned, and its true result came later. Output is
	// then the late output and State is CallEnded; a renderer that draws a
	// late result differently from an immediate one reads it. It is nil for
	// an ordinary call, and on the call's own row, which keeps showing the
	// interim output.
	Late *Late
}

// Row is one line of the conversation.
type Row struct {
	// EntryID is the entry that holds the item, and "" while the item is
	// live only.
	EntryID string
	// Live is set for an overlay row: not on the record yet.
	Live bool
	// Open is set for a live row still streaming.
	Open bool
	// KeptFromModel marks a row the record holds as a custom entry: an
	// item the filter kept out of the model's context. It is on the
	// record, so it is shown, and a renderer may say it was not sent.
	KeptFromModel bool
	ResponseID    string
	Item          openresponses.Item
	// CopiedFrom is the session a copied item was taken from (format
	// 0.15's copied_from): context this session holds, made in another
	// session, not this session's own item or call. "" for an item of
	// this session.
	CopiedFrom string
	// LeftOut says the model's context at the viewed line leaves the
	// item out or sends a placeholder for it, though the record holds
	// it: LeftOutQuarantined, LeftOutOmitted or LeftOutPlaceholder. ""
	// when the item is sent whole.
	LeftOut string
	// Words says whose words a user message is, as agentsession's
	// WordsOf reads its entry (format 0.21's trigger kind human):
	// agentsession.WordsPerson for what the person typed,
	// WordsComposed for a message the host composed (instruction
	// layers, another trigger kind), WordsUnclaimed for one whose record
	// says neither, which is never shown as the person's words. A live
	// row reads as the recorder will write it. WordsUnclaimed for any
	// row that is not a user message.
	Words agentsession.Words
	// Provenance is what the record says of where a message came from
	// when that is not the person's words: its instruction layers, its
	// source and its trust (agentturn's WithProvenance). It is set too
	// for the person's words with a trust label. nil for the person's
	// words, and for an unclaimed message the record says nothing of.
	Provenance *Provenance
	// ResultOf is the call a delivered result answers: the call that
	// started the background sub-agent or process whose result this
	// message carries (its callee trigger's Ref, or the trigger's "call"
	// member). "" for any other row. It is set whether or not the text
	// has the delivery framing, so a link to the call holds for a result
	// the client draws as a message. A client draws the call's row in
	// turn as the call with its result below it.
	ResultOf string
	// Delivery is the framed result of a delivered result (ResultOf set)
	// whose text has the framing and a recognised header. nil otherwise:
	// the row is then a message, as before.
	Delivery *Delivery
	// Late is set on the row of a call's late output: the true result of
	// background work, written after the call's turn (the output item's
	// openresponses-experimental.late member). ResultOf is its call.
	Late *Late
	// Interim is set on the row of a call's interim output: what the call
	// returned at once while its work went on (the item's
	// openresponses-experimental.interim member).
	Interim *Interim
	// Event is set on the row of an event item (agenttool:event) and Gap
	// on the row of an event gap (agenttool:event_gap). ResultOf is the
	// call the event's origin names, "" when it names none. An Event, a
	// Gap and the Sent items are shared by every model that holds the
	// row, and read-only, as Item is.
	Event *Event
	Gap   *Gap
	// Sent is what a presentation in force says the model was sent in
	// place of this row's item (agentsession's PresentationEntry), nil
	// when it was sent as the record holds it.
	Sent *Sent
	// Call is set on the row of a function call.
	Call *Call
	// Fold is set on the row of a compaction entry: the point where the
	// record folds what came before into a summary, which Item carries.
	Fold *Fold
	// Prompt is set, and Item nil, on the row of a config entry that
	// sets or changes the system prompt: the path's first instructions
	// and every later change to them.
	Prompt *Prompt
	// Hidden is set for an item the record marks hidden from view
	// (visible false), listed only by a view made [WithHidden].
	Hidden bool
}

// What a row's LeftOut says.
const (
	// LeftOutQuarantined: a guard quarantined the output as untrusted,
	// so the model is sent [agentturn.QuarantinedOutput] in its place.
	LeftOutQuarantined = "quarantined"
	// LeftOutOmitted: the omit in force leaves the item out of the
	// model's context (a host's trim, a quarantined item that is not an
	// output, reasoning written under another model).
	LeftOutOmitted = "omitted"
	// LeftOutPlaceholder: the model is sent a placeholder text in place
	// of the output or of image parts (a host's trim of old results).
	LeftOutPlaceholder = "placeholder"
)

// Fold is what a compaction entry says it folded.
type Fold struct {
	// FirstKept is the entry the context keeps from: everything before it
	// on the path is replaced by the summary in the model's request, and
	// stays on the record.
	FirstKept string
	// SummaryLen is the summary's text length in runes.
	SummaryLen int
	// Pinned is how many items the compaction carries over whole.
	Pinned int
	// TokensBefore is the estimate that triggered the fold, 0 if not
	// recorded.
	TokensBefore int
}

// Permission is a call that waits for the caller.
type Permission struct {
	CallID string
	Name   string
	Args   string
	// Question is the reason the call was deferred, as a front puts it
	// to the user.
	Question string
	// Subject is the part of the call the question is about, when the
	// policy decided on a part (one command of a compound line), from
	// the decision that deferred it; "" for the whole call. The record
	// holds it on the hold decision (agentturn/session's SubjectMember);
	// a hold written before that member has none.
	Subject string
	// MayHaveRun is set for a call that was handed to its tool before
	// it was left unanswered: a call held after its dispatch, or one an
	// abort cut off while it ran. Its effects may have happened.
	MayHaveRun bool
	Reason     string
}

// Queued is an input the agent accepted into its queue, a steer or a
// follow-up, that the conversation does not hold yet: a queued entry on
// the record that no item entry names as its source. It leaves the list
// in the same step its item becomes a row, so it is never shown twice.
type Queued struct {
	// EntryID is the queued entry.
	EntryID string
	// Mode is agentsession.ModeSteer or agentsession.ModeFollowUp.
	Mode string
	Item openresponses.Item
	// Words and Provenance are as on a Row, read off the queued entry.
	Words      agentsession.Words
	Provenance *Provenance
	// Hidden is set for an input the host queued hidden from view,
	// listed only by a view made [WithHidden].
	Hidden bool
}

// Provenance says where a message the host composed came from (agentturn
// v0.0.37, agentsession RFC 0001 instructions_part, trust and source):
// the instruction layers it was composed from, what sent it, and what
// the host knows of its trust, nil when it said nothing and an empty
// Reads when it judged the content clean.
type Provenance struct {
	Layers []agentsession.LayerRef
	Source *agentsession.Trigger
	Trust  *agentsession.Trust
}

// Model is what a client renders.
type Model struct {
	// Session is the followed session's ID.
	Session string
	// Leaf is the entry the rendered path ends at, and Leaves every
	// branch tip the session has.
	Leaf   string
	Leaves []string
	// Tail is the last entry of the viewed line: the leaf and the
	// bookkeeping behind it. The line is Session.Path(Tail).
	Tail string
	// Entries is how many entries the session held at this step.
	Entries int
	// Branches describes the tips a tree shows, newest first. They are
	// Leaves less a leaf label that only marks a head (see branchTips),
	// plus the viewed line.
	Branches []Branch
	// Links are the session's link entries, on any branch: its
	// subsessions, its peers, its successor. A cancel notice is folded
	// into the link it names.
	Links []Link
	// Origin is where the session came from, by its header.
	Origin Origin
	// Config is the model in force at the leaf, by the record.
	Config string
	// Calls are the viewed line's model calls that report their usage, in
	// order ([Calls]), which [Price] prices one by one. Usage is their
	// token usage summed, and UsageByModel the same split by the model
	// each call was made under.
	Calls        []ModelCall
	Usage        openresponses.Usage
	UsageByModel map[string]openresponses.Usage
	// LastCall is the viewed line's last model call that reports its
	// usage, zero before one and after a compaction since: how full the
	// context was when it was last sent.
	LastCall ModelCall
	// Cache is the provider's prompt cache on the viewed line, by the
	// record: when its last response landed, and whether any response
	// reported caching.
	Cache Cache
	// Run is the last run on the viewed line, by the record, and Worked
	// how long the line's runs that ended took, summed: the session's
	// time working.
	Run    Run
	Worked time.Duration
	// LastEntry is when the last entry of the viewed line was written, when
	// the session wrote it itself (Origin.Inherited leaves out the rest),
	// zero for none: how long a run has been quiet.
	LastEntry time.Time
	// Rows is the path's visible items, then the live rows.
	Rows        []Row
	Turn        Turn
	Permissions []Permission
	// CutOff lists the calls the last run left unanswered without asking
	// anyone: it was aborted or failed. They are shown as cut off.
	CutOff []Permission
	// Questions are the questions running calls wait on the user for,
	// in the order they were asked: a sub-agent's call its policy asks
	// about, a tool's own question.
	Questions []agentturn.Question
	// Queued are the inputs waiting to join the conversation, in the
	// order they were accepted, from the record's path to its head
	// (agentsession.Queued). An input a run did not take before it
	// ended is written again after the run's end by the recorder, so it
	// stays listed until the next run appends it.
	Queued []Queued
	// Open is the work the record holds open, on any branch, in the
	// order it started: the tasks and other work calls started that go
	// on, and the watched sources the session listens to (agenttool RFC
	// 0002). Work a delivered result on the viewed line answers is not
	// open. Nil when nothing is.
	Open []Open
}

type ovItem struct {
	run        string
	turn       int
	key        key
	responseID string
	item       openresponses.Item
	done       bool
	marks      marks
}

// marks is whose words a live item is and where it came from, as the
// recorder will write its entry.
type marks struct {
	words agentsession.Words
	prov  *Provenance
	// src is the source trigger the entry will name, with every member
	// the item arrived under (the origin of an event is read from it).
	src *agentsession.Trigger
}

type ovCall struct {
	run      string
	callID   string
	name     string
	args     string
	parent   string
	state    CallState
	partial  string
	output   string
	reason   string
	finished bool
	failed   bool
	// withdrawn is why the call's hand-off was withdrawn before the
	// tool ran (ToolEnd.Withdrawn), "" when it was not.
	withdrawn string
	// held and subject are from the decision that deferred the call:
	// held beside another call's question, and the part it is about.
	held    bool
	subject string
	// started is the view's clock when the dispatch event came, zero
	// without WithClock.
	started time.Time
}

// maxSettled caps the responses remembered as over. Past it the oldest are
// forgotten: an item with no response yet and the ID of a response that old
// would be taken for one that landed, which needs more than maxSettled
// responses between the two.
const maxSettled = 4096

// boundedSet is a set of strings that forgets its oldest when full.
type boundedSet struct {
	m     map[string]bool
	order []string
	max   int
}

func newBoundedSet(max int) *boundedSet { return &boundedSet{m: map[string]bool{}, max: max} }

func (b *boundedSet) add(s string) {
	if b.m[s] {
		return
	}
	b.m[s] = true
	b.order = append(b.order, s)
	for len(b.order) > b.max {
		delete(b.m, b.order[0])
		b.order = b.order[1:]
	}
}

func (b *boundedSet) has(s string) bool { return b.m[s] }

// maxRuns caps the runs whose line the view follows.
const maxRuns = 256

// maxEndSeen caps the run end entries remembered ahead of their live ends.
// An end entry is kept until the live RunEnded for its run settles it, so
// the cap only bites if the record runs more than maxEndSeen runs ahead of
// the live stream: then the oldest end entries are forgotten, and a run
// whose live end arrives after that is never settled by its end entry. Its
// overlay rows would stay until the start entry of a later run lands, the
// one other thing that settles it. In process, with the recorder
// subscribed ahead of the client, an entry is written before its live
// event is queued and both are consumed in order, so the record cannot be
// that far ahead; the cap bounds a session
// written by another process, which no live event ever settles.
const maxEndSeen = 64

// key identifies an item across the live stream and the record.
type key struct {
	call bool // a function call, keyed by call ID
	late bool // a call's late output, keyed by call ID
	id   string
}

// View reconciles the record with the live stream. It is not safe for
// concurrent use, Model included: Model keeps what it computed for the
// viewed line (what the omit leaves out), so it writes to the view too.
// A caller feeding it from several goroutines holds one lock over
// Record, Live and Model, as tui.Attach does.
type View struct {
	// leftOut is leftOutOf the viewed line, for the line leftOutKey names
	// (session, tail, length): built once per line, not per model.
	leftOut    map[string]string
	leftOutKey string
	session    string
	leaf       string
	leaves     []string
	path       []agentsession.Entry
	// branches, entries and origin are read from the session at each
	// step, links from the entries that land.
	branches []Branch
	entries  int
	origin   Origin
	links    []Link
	// parent maps the entries the view has seen to their parents, to tell
	// whether two entries are on one line.
	parent map[string]string
	// runTip is the newest entry seen on each run's own line, tipOwner its
	// inverse, runOrder the runs in the order they began, capped.
	runTip   map[string]string
	tipOwner map[string]string
	runOrder []string

	// What the record holds, by key: every entry that has landed on any
	// branch.
	landedItems map[string][]landedItem // by item ID
	landedCalls map[string]bool         // function call items, by call ID
	landedOuts  map[string]bool         // function call outputs, by call ID
	landedLate  map[string]bool         // late outputs, by call ID
	// decoded are the events and gaps read from the entries' items, by
	// item (settleLate).
	decoded map[*openresponses.UnknownItem]decodedEvent
	// background is the background state of each call the record holds
	// an agenttool.Background entry of, on any branch, by call ID.
	background map[string]CallBackground
	// works are the calls' works' records, by call, kind and id (a call
	// may start several), and sources the watched sources' records, by
	// id: what Model.Open is read from. seqOpen counts what was first
	// seen, the order of works that started at the same time.
	works   map[workKey]openCallWork
	sources map[string]openSource
	seqOpen int
	// callLabels are short labels of the record's function calls, from
	// their arguments, by call ID (callLabel).
	callLabels map[string]string
	// callTools are the tools of the function calls the record holds, on
	// any branch, by call ID: a delivered result names the call that
	// started its work, which may be far from it (Delivery.CallTool).
	callTools map[string]string
	// closed are the responses the live stream ended. A row with no
	// response yet cannot belong to one.
	closed *boundedSet
	// replaying is set while a snapshot or reset is read in.
	replaying bool

	items []*ovItem
	calls []*ovCall
	perms []Permission
	cut   []Permission
	asked []agentturn.Question
	// queued are the inputs waiting on the head's path, copied out of
	// the session.
	queued []Queued
	// liveEnded are the runs whose live end was seen and whose overlay
	// waits for the record; endSeen the end entries the record has
	// delivered, capped, since a run the live stream never mentions
	// (another process's) is never settled by it.
	liveEnded map[string]bool
	// runSeq orders the runs the live stream saw begin.
	runSeq map[string]int
	seq    int
	// liveFacts is the last run end the live stream reported.
	liveFacts *agentturn.RunEnd
	endSeen   map[string]bool
	endOrder  []string
	turn      Turn
	// showHidden lists what the record marks hidden (WithHidden).
	showHidden bool
	// now is the clock that stamps a live dispatch (WithClock), nil for
	// none.
	now func() time.Time
}

// Option configures [New].
type Option func(*View)

// WithHidden lists what the record marks hidden from a person's view,
// which the view otherwise leaves out: an input the host queued with
// visible false (Model.Queued) and an item entry with visible false
// (Model.Rows), the input's once it is drained. Each is marked Hidden,
// and a user message among them is never the person's words: its Words
// is agentsession.WordsComposed whatever its trigger says, since the
// host sent it on the person's behalf. A hidden item has no overlay:
// client.Copy drops it, so it is listed once its entry lands.
func WithHidden() Option { return func(v *View) { v.showHidden = true } }

// WithClock stamps a call's live dispatch with now's time, as
// Call.Started, until its dispatch entry lands: the event carries no
// time, and the view reads no clock of its own, so its models stay a
// function of what it was given.
func WithClock(now func() time.Time) Option { return func(v *View) { v.now = now } }

// New returns an empty view.
func New(opts ...Option) *View {
	v := &View{
		landedItems: map[string][]landedItem{},
		parent:      map[string]string{},
		runTip:      map[string]string{},
		tipOwner:    map[string]string{},
		landedCalls: map[string]bool{},
		landedOuts:  map[string]bool{},
		landedLate:  map[string]bool{},
		closed:      newBoundedSet(maxSettled),
		liveEnded:   map[string]bool{},
		runSeq:      map[string]int{},
		endSeen:     map[string]bool{},
	}
	for _, o := range opts {
		o(v)
	}
	return v
}

// hostWords is whose words a hidden input is: the host's, never the
// person's, and composed even when it has no trigger, since a message
// kept out of the person's view is not one they sent. An entry that
// holds no user message (Unclaimed by WordsOf) stays as it is.
func hostWords(words agentsession.Words, item openresponses.Item) agentsession.Words {
	if words == agentsession.WordsPerson {
		return agentsession.WordsComposed
	}
	if m, ok := item.(*openresponses.Message); ok && m.Role == openresponses.RoleUser {
		return agentsession.WordsComposed
	}
	return words
}

// Record applies a change from the record's follow.
func (v *View) Record(ch agentsession.Change) {
	switch ch.Kind {
	case agentsession.Snapshot, agentsession.Reset:
		v.rebuild(ch.Session)
		v.reconcilePending()
	case agentsession.Appended:
		v.setSession(ch.Session, leafOf(ch.Session))
		v.land(ch.Entry)
		// Any entry can move the viewed line (the follower's leaf is
		// its newest entry), so what waits is read again.
		v.reconcilePending()
	case agentsession.Head:
		v.setSession(ch.Session, ch.Leaf)
		v.reconcilePending()
	}
}

// reconcilePending decides what waits on an answer, for the path being
// viewed. The record decides: the calls the end entry of the path's last
// run lists as pending that the path still holds without an output. It
// runs on every snapshot, reset, head move, run end entry and live run
// end, so what is shown is always the viewed line's, and a view attached
// to a session that stopped at input_required shows its permissions with
// no live event. The live stream refines it (the question of a call) and
// stands in for it in two cases: a run is going, and the live stream saw a
// run end that the record has not delivered yet, whether the viewed path
// does not hold the run (the record is behind) or holds its start and the
// end is on its way. A live end the record has delivered, or one for a run
// the viewed path moved off, says nothing about the viewed line.
//
// A call its decision only held beside another call's question
// ([agentturn.ToolDecision]'s Held) is not asked about: answering the
// batch decides it, as agentkit's Control releases it with the answers.
// The live end says so while it is in hand; after a restart the record
// does, on the hold decision agentturn/session marks with
// [session.HeldMember], which also keeps the part of the call a
// question is about ([session.SubjectMember]). A hold written before
// those members is asked about.
func (v *View) reconcilePending() {
	if v.turn.State == Running {
		return
	}
	var last *agentsession.RunEntry
	for i := len(v.path) - 1; i >= 0 && last == nil; i-- {
		if r, ok := v.path[i].(*agentsession.RunEntry); ok {
			last = r
		}
	}
	old := v.perms
	v.perms, v.cut = nil, nil
	defer func() {
		v.turn.State = Idle
		if len(v.perms) > 0 {
			v.turn.State = RequiresAction
		}
	}()
	f := v.liveFacts
	if f != nil && v.liveEnded[f.RunID] && !v.endSeen[f.RunID] && (!v.runKnown(f.RunID) || (last != nil && last.RunID == f.RunID)) {
		for _, p := range f.Pending {
			if p.Call == nil || v.landedOuts[p.Call.CallID] {
				continue
			}
			next := Permission{CallID: p.Call.CallID, Name: p.Call.Name, Args: p.Call.Arguments, Reason: string(p.Reason), MayHaveRun: p.Dispatched}
			if f.Reason == agentturn.ReasonInputRequired && p.Reason == agentturn.PendingDeferred {
				if held(p.Decision) {
					continue
				}
				next.Question, next.Subject = questionOf(old, p.Call.CallID), subjectOf(p.Decision)
				if next.Question == "" && p.Decision != nil {
					next.Question = p.Decision.Reason
				}
				v.perms = append(v.perms, next)
			} else {
				v.cut = append(v.cut, next)
			}
		}
		return
	}
	if last == nil || !last.IsEnd() {
		return
	}
	// The live end of the same run, when in hand, has what the record
	// does not: which calls were only held, and the part each question
	// is about.
	var live map[string]agentturn.PendingCall
	if f != nil && f.RunID == last.RunID {
		live = map[string]agentturn.PendingCall{}
		for _, p := range f.Pending {
			if p.Call != nil {
				live[p.Call.CallID] = p
			}
		}
	}
	waiting := map[string]bool{}
	for _, id := range last.Pending {
		waiting[id] = true
	}
	for _, c := range agentsession.Calls(v.path) {
		if !c.Pending() || !waiting[c.ID()] {
			continue
		}
		p := Permission{CallID: c.ID(), Name: c.Call.Name, Args: c.Call.Arguments, MayHaveRun: len(c.Dispatches) > 0}
		if last.Reason == agentsession.ReasonInputRequired && c.Held() {
			lp, known := live[p.CallID]
			if known && held(lp.Decision) {
				continue
			}
			var hold *agentsession.DecisionEntry
			if n := len(c.Decisions); n > 0 {
				hold = c.Decisions[n-1]
			}
			if !known && holdMember(hold, session.HeldMember, false) {
				continue
			}
			p.Reason = string(agentturn.PendingDeferred)
			if hold != nil {
				p.Question = hold.Reason
				p.Subject = holdMember(hold, session.SubjectMember, "")
			}
			if q := questionOf(old, p.CallID); q != "" {
				p.Question = q
			}
			if known {
				if sub := subjectOf(lp.Decision); sub != "" {
					p.Subject = sub
				}
				p.MayHaveRun = p.MayHaveRun || lp.Dispatched
			}
			v.perms = append(v.perms, p)
			continue
		}
		p.Reason = last.Reason
		if c.Returned() {
			// It ran and its result is recorded: owed that output, never
			// an approval, which Resume refuses (ErrCallAnswered).
			p.Reason, p.MayHaveRun = string(agentturn.PendingReturned), true
		}
		v.cut = append(v.cut, p)
	}
}

// holdMember reads the member name of a hold decision as T, def when
// the decision has none or it does not decode.
func holdMember[T any](d *agentsession.DecisionEntry, name string, def T) T {
	if d == nil {
		return def
	}
	raw, ok := d.Unknown[name]
	if !ok {
		return def
	}
	v := def
	if json.Unmarshal(raw, &v) != nil {
		return def
	}
	return v
}

// held reports whether the decision deferred its call only beside
// another call's question.
func held(d *agentturn.ToolDecision) bool { return d != nil && d.Action == agentturn.Defer && d.Held }

func subjectOf(d *agentturn.ToolDecision) string {
	if d == nil {
		return ""
	}
	return d.Subject
}

func questionOf(perms []Permission, callID string) string {
	for _, p := range perms {
		if p.CallID == callID {
			return p.Question
		}
	}
	return ""
}

// rebuild starts from a session read whole: what the view derived from
// the record before is dropped, and the overlay is pruned against what the
// session holds, so an overlay item the new session has is not shown
// twice and one it lacks stays until its entry lands.
func (v *View) rebuild(s *agentsession.Session) {
	v.landedItems = map[string][]landedItem{}
	v.landedCalls = map[string]bool{}
	v.landedOuts = map[string]bool{}
	v.landedLate = map[string]bool{}
	v.decoded = nil
	v.background, v.works, v.sources, v.seqOpen = nil, nil, nil, 0
	v.callTools, v.callLabels = nil, nil
	v.endSeen, v.endOrder = map[string]bool{}, nil
	v.parent = map[string]string{}
	v.links = nil
	v.runTip, v.tipOwner, v.runOrder = map[string]string{}, map[string]string{}, nil
	v.setSession(s, leafOf(s))
	v.replaying = true
	// A subsession that is a fork holds its parent's entries to the
	// base, which are the parent's record and not the child's: its
	// links, its runs and its open work are not replayed as the child's.
	spawnedFork := s != nil && s.Header().Base != "" && s.Header().SpawnedBy != ""
	for _, e := range s.Entries() {
		if spawnedFork && s.Prefix(e.Base().ID) {
			continue
		}
		v.land(e)
	}
	v.replaying = false
}

// leafOf is s's head, "" for none or the root.
func leafOf(s *agentsession.Session) string {
	if s == nil {
		return ""
	}
	return s.Leaf()
}

// setSession takes s with its head at leaf, "" for the universal root:
// the empty context, never "no head".
func (v *View) setSession(s *agentsession.Session, leaf string) {
	if s == nil {
		return
	}
	v.session = s.ID()
	v.leaf = resting(s, leaf)
	// The session is the follower's own and valid until the next step,
	// so the path and the leaves are copied out.
	v.path = append([]agentsession.Entry(nil), s.Path(lineEnd(s, leaf))...)
	for _, e := range v.path {
		v.parent[e.Base().ID] = e.Base().Parent
	}
	// What waits is read on the path to the head itself, not the viewed
	// line: the line runs on through the bookkeeping behind its item,
	// and a queued entry there may belong to an item further on.
	v.queued = nil
	path := s.Path(leaf)
	withdrawn := droppedQueued(path)
	for _, q := range agentsession.Queued(path) {
		if withdrawn[q.ID] {
			continue
		}
		hidden, words, prov := queuedMarks(q)
		if hidden {
			if !v.showHidden {
				// Not shown when it is drained either.
				continue
			}
			words = hostWords(words, q.Item)
		}
		v.queued = append(v.queued, Queued{EntryID: q.ID, Mode: q.Mode, Item: client.CloneItem(q.Item), Words: words, Provenance: prov, Hidden: hidden})
	}
	v.leaves = tips(s)
	v.branches = branchesOf(s, branchTips(s, v.leaf), v.leaf)
	v.entries = s.Len()
	h := s.Header()
	v.origin = Origin{ParentSession: h.ParentSession, Base: h.Base, SpawnedBy: h.SpawnedBy}
	if h.Base != "" && h.SpawnedBy != "" {
		// A subsession that is a fork: the line opens with its parent's
		// path to the base, which is the parent's to show.
		for _, e := range v.path {
			if !s.Prefix(e.Base().ID) {
				break
			}
			v.origin.Inherited++
		}
	}
}

// resting reads an entry as the item its branch rests on. A run end, a
// response and a label are bookkeeping that follows the content: each
// stands for its parent, so a bookmark appended last does not hide the
// tip it was appended behind.
func resting(s *agentsession.Session, id string) string {
	for hops := 0; hops <= s.Len(); hops++ {
		e, ok := s.Entry(id)
		if !ok {
			break
		}
		if _, isItem := e.(*agentsession.ItemEntry); isItem || e.Base().Parent == "" {
			break
		}
		id = e.Base().Parent
	}
	return id
}

// lineEnd walks from id down through the bookkeeping the run that made an
// item wrote behind it (its decisions, dispatches, response and run end),
// to the last of it. It stops at an item, and at what belongs to a later
// run or turn: a run start and a config entry. A leaf rests on an item,
// and the entries behind it still say what became of its calls and how
// its run ended; but a head moved back to an interior item must show the
// line as it stood there, with the model in force there.
func lineEnd(s *agentsession.Session, id string) string {
	if id == "" {
		return ""
	}
	for hops := 0; hops <= s.Len(); hops++ {
		next := ""
		for _, c := range s.Children(id) {
			e, ok := s.Entry(c)
			if !ok {
				continue
			}
			switch x := e.(type) {
			case *agentsession.ItemEntry, *agentsession.ConfigEntry:
				continue
			case *agentsession.RunEntry:
				if x.IsStart() {
					continue
				}
			}
			next = c
		}
		if next == "" {
			return id
		}
		id = next
	}
	return id
}

// tips are the branch tips of the session, one per branch: the childless
// entries Leaves lists, each read as the item it rests on, and branches
// that end on one item counted once. Session.Branches upstream would
// replace this (agentsession#197).
func tips(s *agentsession.Session) []string {
	return tipsOf(s)
}

// branchTips are the tips a tree shows. They differ from [tips] in two
// ways. A tip that is an ancestor of another is not a branch: the line
// went on past it. That is what a head moved back to an entry leaves when
// the next run extends it: the old line's bookkeeping (its response, its
// run end) still ends on the entry, childless, and so does the leaf label
// that marks the move. And the line being viewed is a branch even when
// nothing but a label marks it: a head moved to an entry before its run
// has written anything.
func branchTips(s *agentsession.Session, viewed string) []string {
	all := tipsOf(s)
	interior := map[string]bool{}
	for _, tip := range all {
		for id, hops := tip, 0; hops <= s.Len(); hops++ {
			e, ok := s.Entry(id)
			if !ok || e.Base().Parent == "" {
				break
			}
			id = e.Base().Parent
			if id == tip {
				continue
			}
			if interior[id] {
				break // its ancestors are marked already
			}
			interior[id] = true
		}
	}
	var out []string
	for _, tip := range all {
		if !interior[tip] {
			out = append(out, tip)
		}
	}
	if viewed != "" && !slices.Contains(out, viewed) {
		out = append(out, viewed)
	}
	return out
}

func tipsOf(s *agentsession.Session) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range s.Leaves() {
		id = resting(s, id)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// land records an entry that has landed and drops what it replaces.
func (v *View) land(e agentsession.Entry) {
	v.trackRun(e)
	switch x := e.(type) {
	case *agentsession.LinkEntry:
		v.landLink(x)
	case *agentsession.ItemEntry:
		v.landItem(x.Item, x.ResponseID, x.Source)
	case *agentsession.CustomEntry:
		// An item the filter keeps from the model is written as a custom
		// entry, which is still the item landing.
		if item, resp, ok := session.MarkedItem(x); ok {
			v.landItem(item, resp, nil)
		}
		v.noteBackground(x)
	case *agentsession.RunEntry:
		if x.IsEnd() {
			v.noteEnd(x.RunID)
			v.flushIfSettled(x.RunID)
			return
		}
		// A run's start lands behind everything the runs before it
		// wrote, so a run that ended live and wrote no end entry is
		// settled by the start of a run the live stream saw begin after
		// it. A start entry of any other run says nothing of the order:
		// a reset replays older runs' starts, and a run the live stream
		// never saw may be anywhere.
		later, known := v.runSeq[x.RunID]
		if v.replaying || !known {
			return
		}
		for id := range v.liveEnded {
			if seq, ok := v.runSeq[id]; ok && id != x.RunID && seq < later {
				v.flush(id)
				delete(v.liveEnded, id)
				delete(v.endSeen, id)
				delete(v.runSeq, id)
			}
		}
	}
}

// landLink records a link entry once. A cancel notice is not a link: it
// marks the callee link its target names, one that landed before it, as
// agentsession's Callees does, which passes over a notice naming a link
// of another relation or one not seen yet.
func (v *View) landLink(x *agentsession.LinkEntry) {
	if x.Cancel == agentsession.CancelSent && callee(x.Rel) {
		if i := slices.IndexFunc(v.links, func(l Link) bool { return l.Entry == x.Target }); i >= 0 && callee(v.links[i].Rel) {
			v.links[i].CancelSent = true
		}
		return
	}
	if slices.ContainsFunc(v.links, func(l Link) bool { return l.Entry == x.ID }) {
		return
	}
	v.links = append(v.links, Link{Rel: x.Rel, Session: x.Session, CallID: x.CallID, SpawnID: x.SpawnID, Entry: x.ID, Time: x.Timestamp, URL: x.URL, Task: x.Task, Context: x.Context})
}

// callee reports whether a link of the relation names a call's callee.
func callee(rel string) bool {
	return rel == agentsession.RelSubsession || rel == agentsession.RelPeer
}

func (v *View) noteEnd(id string) {
	if v.endSeen[id] {
		return
	}
	v.endSeen[id] = true
	v.endOrder = append(v.endOrder, id)
	for len(v.endOrder) > maxEndSeen {
		delete(v.endSeen, v.endOrder[0])
		v.endOrder = v.endOrder[1:]
	}
}

func (v *View) landItem(item openresponses.Item, responseID string, src *agentsession.Trigger) {
	switch x := item.(type) {
	case *openresponses.FunctionCall:
		v.landedCalls[x.CallID] = true
		if v.callTools == nil {
			v.callTools = map[string]string{}
		}
		v.callTools[x.CallID] = x.Name
		if l := callLabel(x.Arguments); l != "" {
			if v.callLabels == nil {
				v.callLabels = map[string]string{}
			}
			v.callLabels[x.CallID] = l
		}
		v.dropItems(func(o *ovItem) bool { return o.key.call && o.key.id == x.CallID })
	case *openresponses.FunctionCallOutput:
		if _, late := openresponses.ItemLate(x); late {
			// The late output is a second output of the call: the first
			// one's landing is not this, and this is not the first's.
			v.landedLate[x.CallID] = true
			v.dropItems(func(o *ovItem) bool { return o.key.late && o.key.id == x.CallID })
			return
		}
		v.landedOuts[x.CallID] = true
		v.dropCall(x.CallID)
	default:
		id := identity(item, src)
		if id == "" {
			return
		}
		v.landedItems[id] = append(v.landedItems[id], landedItem{resp: responseID, item: item})
		v.dropItems(func(o *ovItem) bool {
			return !o.key.call && o.key.id == id && v.match(o.responseID, o.item, responseID, item)
		})
	}
}

type landedItem struct {
	resp string
	item openresponses.Item
}

// match reports whether a live item of response liveResp is the item an
// entry of response entryResp holds. Response IDs are compared strictly.
// The one case that is not an equality is a live item whose stream has not
// named its response yet. The record can be ahead of the live stream, so
// the entry of such an item may land before the stream has said a word of
// it; then the item is the entry's if the entry's response is not one the
// stream has ended, and what the stream has of the item is the start of
// what the entry holds. A response ended on the stream cannot be the one
// the row is in, and a reused ID with other text is another item.
func (v *View) match(liveResp string, live openresponses.Item, entryResp string, entry openresponses.Item) bool {
	if liveResp != "" || entryResp != "" {
		if liveResp == entryResp {
			return true
		}
		if liveResp != "" {
			return false
		}
	}
	// An item whose response is named nowhere yet, or never (an entry
	// with no response), has only its ID and its text to go on.
	return !v.closed.has(entryResp) && startOf(live, entry)
}

// Known limit: a view attached from a snapshot that holds an earlier
// response the live stream never saw (so it is never in closed), reusing an
// item ID with an unnamed stream whose text starts the same way, takes the
// new item for the old one while it is a prefix of it: the row is hidden
// until the text diverges, and a completed row whose text equals the old
// one is dropped, as landed, until its own entry arrives. It needs a
// snapshot attach, a reused ID, an unnamed stream and prefix text at once,
// and ends when the response is named or its entry lands.
//
// startOf reports whether live can be the item entry so far: for text, a
// prefix of it; for an item that has none, any.
func startOf(live, entry openresponses.Item) bool {
	lt, lok := textOf(live)
	et, eok := textOf(entry)
	if !lok || !eok {
		return true
	}
	return strings.HasPrefix(et, lt)
}

func textOf(item openresponses.Item) (string, bool) {
	switch v := item.(type) {
	case *openresponses.Message:
		return v.Text(), true
	case *openresponses.ReasoningItem:
		return v.Summary.Text(), true
	}
	return "", false
}

// sameTurn reports whether two rows of one run and turn can be one item:
// their response IDs agree, or one of them is not known yet. The run and
// turn identify a row until the stream names its response.
func sameTurn(a, b string) bool { return a == b || a == "" || b == "" }

func (v *View) landed(k key, responseID string, item openresponses.Item) bool {
	if k.call {
		return v.landedCalls[k.id]
	}
	if k.late {
		return v.landedLate[k.id]
	}
	for _, l := range v.landedItems[k.id] {
		if v.match(responseID, item, l.resp, l.item) {
			return true
		}
	}
	return false
}

func (v *View) dropItems(match func(*ovItem) bool) {
	kept := v.items[:0]
	for _, o := range v.items {
		if !match(o) {
			kept = append(kept, o)
		}
	}
	clear(v.items[len(kept):])
	v.items = kept
}

// dropCall ends the overlay of a call whose output has landed: its state,
// the calls its tool made, and the permission that asked about it.
func (v *View) dropCall(callID string) {
	kept := v.calls[:0]
	for _, c := range v.calls {
		if c.callID != callID && c.parent != callID {
			kept = append(kept, c)
		}
	}
	clear(v.calls[len(kept):])
	v.calls = kept
	perms := v.perms[:0]
	for _, p := range v.perms {
		if p.CallID != callID {
			perms = append(perms, p)
		}
	}
	v.perms = perms
	cut := v.cut[:0]
	for _, p := range v.cut {
		if p.CallID != callID {
			cut = append(cut, p)
		}
	}
	v.cut = cut
	if len(v.perms) == 0 && v.turn.State == RequiresAction {
		v.turn.State = Idle
	}
}

// flushIfSettled flushes a run's leftovers once both halves of its end
// are in: the live event and the record's end entry.
func (v *View) flushIfSettled(runID string) {
	if !v.liveEnded[runID] || !v.endSeen[runID] {
		return
	}
	v.flush(runID)
	delete(v.liveEnded, runID)
	delete(v.endSeen, runID)
	delete(v.runSeq, runID)
}

// flush drops what a finished run left in the overlay, except the calls
// that still wait for an answer.
func (v *View) flush(runID string) {
	v.dropItems(func(o *ovItem) bool { return o.run == runID })
	waiting := map[string]bool{}
	for _, p := range v.perms {
		waiting[p.CallID] = true
	}
	kept := v.calls[:0]
	for _, c := range v.calls {
		if c.run != runID || waiting[c.callID] || waiting[c.parent] {
			kept = append(kept, c)
		}
	}
	clear(v.calls[len(kept):])
	v.calls = kept
}

// Live applies a live event: one of agentturn's, as
// a [client.Source] delivers it and [client.Copy] copies it.
// The view keeps what it is given, so an event must share nothing the
// agent goes on changing. An event the view does not read is ignored.
func (v *View) Live(ev agentturn.Event) {
	switch e := ev.(type) {
	case *agentturn.Question:
		if !slices.ContainsFunc(v.asked, func(q agentturn.Question) bool { return q.ID == e.ID }) {
			v.asked = append(v.asked, *e)
		}
	case *agentturn.QuestionClosed:
		v.asked = slices.DeleteFunc(v.asked, func(q agentturn.Question) bool { return q.ID == e.ID })
	case *agentturn.RunStart:
		v.seq++
		v.runSeq[e.RunID] = v.seq
		for id, q := range v.runSeq {
			if q < v.seq-maxEndSeen {
				delete(v.runSeq, id)
			}
		}
		// A run that starts has answered every call that waited, since
		// the agent refuses it otherwise.
		v.perms, v.cut = nil, nil
		kept := v.calls[:0]
		for _, c := range v.calls {
			if c.state != CallDeferred {
				kept = append(kept, c)
			}
		}
		clear(v.calls[len(kept):])
		v.calls = kept
		v.turn = Turn{State: Running, RunID: e.RunID}
	case *agentturn.TurnStart:
		v.turn.Number, v.turn.Attempt = e.Turn, 0
		v.turn.Model = e.Request.Model
	case *agentturn.ModelRetry:
		// The failed attempt's items are dropped with it.
		v.turn.Attempt = e.Attempt
		v.dropItems(func(o *ovItem) bool { return o.run == e.RunID && o.turn == e.Turn })
	case *agentturn.ItemStart:
		if !e.Hidden {
			// The start carries no trigger: the end does, and sets
			// whose words the item is again.
			v.item(e.RunID, e.ResponseID, e.Item, false, v.itemMarks(e.Item, e.Provenance, agentturn.Trigger{}, e.Copied))
		}
	case *agentturn.ItemUpdate:
		v.item(e.RunID, e.ResponseID, e.Item, false, nil)
	case *agentturn.ItemEnd:
		if !e.Hidden {
			v.item(e.RunID, e.ResponseID, e.Item, true, v.itemMarks(e.Item, e.Provenance, e.Trigger, e.Copied))
		}
	case *agentturn.ResponseEnd:
		responseID := ""
		if e.Response != nil {
			responseID = e.Response.ID
		}
		// The response names the items that completed before the stream
		// did, and is over: an item with no response yet is not its.
		if responseID != "" {
			v.closed.add(responseID)
			for _, o := range v.items {
				if o.run == e.RunID && o.turn == v.turn.Number && o.responseID == "" {
					o.responseID = responseID
				}
			}
			// One whose entry landed first is the entry's.
			v.dropItems(func(o *ovItem) bool {
				if o.key.call || o.responseID != responseID {
					return false
				}
				for _, l := range v.landedItems[o.key.id] {
					if l.resp == responseID {
						return true
					}
				}
				return false
			})
		}
		// An item still streaming when its response ends never got an
		// item_end, so the record will not hold it: a message the guard
		// withheld, or one a failed response cut off.
		v.dropItems(func(o *ovItem) bool { return o.run == e.RunID && o.turn == v.turn.Number && !o.done })
	case *agentturn.ToolStart:
		if v.landedOuts[e.CallID] {
			return
		}
		c := v.call(e.RunID, e.CallID)
		c.name, c.args, c.parent = e.Name, string(e.Args), e.Parent
		c.held, c.subject = held(e.Decision), subjectOf(e.Decision)
	case *agentturn.ToolDispatch:
		if v.landedOuts[e.CallID] {
			return
		}
		c := v.call(e.RunID, e.CallID)
		c.name, c.state = e.Name, CallRunning
		if v.now != nil {
			c.started = v.now()
		}
	case *agentturn.ToolUpdate:
		if v.landedOuts[e.CallID] {
			return
		}
		c := v.call(e.RunID, e.CallID)
		c.name, c.partial = e.Name, e.Partial.Output.String()
	case *agentturn.ToolEnd:
		v.toolFinished(e)
	case *agentturn.RunEnd:
		v.runEnded(e)
	}
}

func (v *View) item(runID, responseID string, item openresponses.Item, done bool, mk *marks) {
	if item == nil {
		return
	}
	var k key
	switch x := item.(type) {
	case *openresponses.FunctionCallOutput:
		// An output is the call's own row's, from the tool's end; only
		// a late output, a second one, is an item of its own.
		if _, late := openresponses.ItemLate(x); !late {
			return
		}
		k = key{late: true, id: x.CallID}
	case *openresponses.FunctionCall:
		k = key{call: true, id: x.CallID}
	default:
		var src *agentsession.Trigger
		if mk != nil {
			src = mk.src
		}
		k = key{id: identity(item, src)}
		if mk == nil && isEventItem(item) {
			// An update carries no marks: it is the overlay row of the
			// same item, whatever origin its start named.
			for _, o := range v.items {
				if o.run == runID && o.key.id != "" && identity(o.item, nil) == identity(item, nil) {
					k = o.key
					break
				}
			}
		}
	}
	if k.id == "" || v.landed(k, responseID, item) {
		return
	}
	for _, o := range v.items {
		if o.key == k && o.run == runID && o.turn == v.turn.Number && sameTurn(o.responseID, responseID) {
			o.item = item
			if responseID != "" {
				o.responseID = responseID
			}
			o.done = o.done || done
			if mk != nil {
				o.marks = *mk
			}
			return
		}
	}
	o := &ovItem{run: runID, turn: v.turn.Number, key: k, responseID: responseID, item: item, done: done}
	if mk != nil {
		o.marks = *mk
	}
	v.items = append(v.items, o)
}

func (v *View) call(runID, callID string) *ovCall {
	for _, c := range v.calls {
		if c.callID == callID {
			return c
		}
	}
	c := &ovCall{run: runID, callID: callID}
	v.calls = append(v.calls, c)
	return c
}

func (v *View) toolFinished(e *agentturn.ToolEnd) {
	if v.landedOuts[e.CallID] {
		return
	}
	c := v.call(e.RunID, e.CallID)
	c.name, c.parent, c.finished = e.Name, e.Parent, true
	c.output, c.reason = e.Result.Output.String(), e.Reason
	switch {
	case e.Deferred:
		c.state, c.output = CallDeferred, ""
		// A call held beside another's question is not asked about:
		// the answers to the batch decide it.
		if !c.held {
			v.permit(Permission{CallID: e.CallID, Name: e.Name, Args: c.args, Question: e.Reason, Subject: c.subject, Reason: "deferred"})
		}
	case e.Blocked:
		c.state = CallBlocked
	case e.Cut:
		// A cancellation or a failure cut the call off before it had
		// a result of its own: no output is appended for it.
		c.state, c.failed = CallCutOff, e.Err != nil
		if e.Err != nil && c.output == "" {
			c.output = e.Err.Error()
		}
	default:
		c.state, c.failed = CallEnded, e.Err != nil
		if e.Err != nil && c.output == "" {
			c.output = e.Err.Error()
		}
	}
	if e.Withdrawn {
		// The tool never ran: its error is the subscriber's refusal of
		// the hand-off, no failure of the tool.
		c.failed, c.withdrawn = false, "withdrawn"
		if e.Err != nil {
			c.withdrawn = e.Err.Error()
		}
	}
}

func (v *View) permit(p Permission) {
	for i := range v.perms {
		if v.perms[i].CallID == p.CallID {
			if p.Question == "" {
				p.Question = v.perms[i].Question
			}
			if p.Subject == "" {
				p.Subject = v.perms[i].Subject
			}
			v.perms[i] = p
			return
		}
	}
	v.perms = append(v.perms, p)
}

func (v *View) runEnded(e *agentturn.RunEnd) {
	v.turn.RunID, v.turn.Number, v.turn.Attempt, v.turn.Withheld, v.turn.Cause = e.RunID, 0, 0, e.Withheld, e.Cause
	v.turn.Incomplete = e.Incomplete
	v.turn.Err = nil
	if e.Reason == agentturn.ReasonError {
		v.turn.Err = e.Err
	}
	v.turn.State = Idle
	v.liveFacts = e
	v.liveEnded[e.RunID] = true
	// What waits is the run's own list while the record has not delivered
	// its end, and the record's after.
	v.reconcilePending()
	v.flushIfSettled(e.RunID)
}

// Model returns what to render now. It shares nothing with the view. It
// updates the view's cache of the viewed line, so it is called under the
// same lock as Record and Live, never beside them.
func (v *View) Model() Model {
	m := Model{
		Session: v.session,
		Leaf:    v.leaf,
		Leaves:  append([]string(nil), v.leaves...),
		Turn:    v.turn,
		Tail:    v.tail(),
		Entries: v.entries,
		Origin:  v.origin,
		Links:   append([]Link(nil), v.links...),
	}
	m.Turn.Incomplete = incomplete.Copy(v.turn.Incomplete)
	m.Branches = append([]Branch(nil), v.branches...)
	// What the session spent and did is its own entries'; what its next
	// request holds is the whole line's (Origin.Inherited).
	own := v.path[min(v.origin.Inherited, len(v.path)):]
	m.Calls = Calls(v.path)
	// The calls are in path order, so the inherited ones come first;
	// taken over the whole path, each keeps the model in force for it.
	m.Calls = m.Calls[len(Calls(v.path[:len(v.path)-len(own)])):]
	m.Usage, m.UsageByModel = Sum(m.Calls)
	m.LastCall = lastCall(v.path)
	m.Cache = cacheOf(v.path)
	m.Run, m.Worked = lastRun(own), worked(own)
	if len(own) > 0 {
		m.LastEntry = own[len(own)-1].Base().Timestamp
	}
	committed := map[string]*agentsession.Call{}
	for _, c := range agentsession.Calls(v.path) {
		committed[c.Entry.ID] = c
	}
	leftOut := v.leftOutNow()
	at := map[string]time.Time{} // the item entries' times, by entry ID
	var settings agentsession.Settings
	for i, e := range v.path {
		if i < v.origin.Inherited {
			// Inherited: no row, but the settings in force for the
			// session's own entries start from these.
			if x, ok := e.(*agentsession.ConfigEntry); ok {
				settings = settings.Apply(x)
			}
			continue
		}
		switch x := e.(type) {
		case *agentsession.ConfigEntry:
			prev := settings
			settings = settings.Apply(x)
			if p := promptOf(prev, settings); p != nil {
				m.Rows = append(m.Rows, Row{EntryID: x.ID, Prompt: p})
			}
		case *agentsession.ItemEntry:
			if !x.IsVisible() && !v.showHidden {
				continue
			}
			row := Row{EntryID: x.ID, ResponseID: x.ResponseID, Item: x.Item, LeftOut: leftOut[x.ID], Hidden: !x.IsVisible()}
			row.Words, row.Provenance = itemMarks(x)
			row.settleResult()
			v.settleLate(&row, x.Source, true)
			if row.ResultOf != "" || row.Interim != nil {
				at[x.ID] = x.Timestamp
			}
			if row.Hidden {
				row.Words = hostWords(row.Words, x.Item)
			}
			if x.CopiedFrom != nil {
				row.CopiedFrom = x.CopiedFrom.Session
			}
			if fc, ok := x.Item.(*openresponses.FunctionCall); ok {
				row.Call = v.callView(fc, committed[x.ID])
				row.Call.Schema = schemaOf(settings.Tools, fc.Name)
			}
			m.Rows = append(m.Rows, row)
		case *agentsession.CompactionEntry:
			summary, _ := textOf(x.Summary)
			m.Rows = append(m.Rows, Row{EntryID: x.ID, Item: x.Summary, Fold: &Fold{
				FirstKept: x.FirstKept, SummaryLen: len([]rune(summary)), Pinned: len(x.Pinned), TokensBefore: x.TokensBefore}})
		case *agentsession.CustomEntry:
			// An item the filter keeps from the model is on the record
			// as a custom entry. It is a row all the same: the record
			// holds it, and the overlay row it replaced was shown.
			if item, resp, ok := session.MarkedItem(x); ok {
				m.Rows = append(m.Rows, Row{EntryID: x.ID, ResponseID: resp, Item: item, KeptFromModel: true})
			}
		}
	}
	m.Config = settings.Model
	for _, o := range v.items {
		if !v.onLine(o.run) {
			continue
		}
		row := Row{Live: true, Open: !o.done, ResponseID: o.responseID, Item: client.CloneItem(o.item), Words: o.marks.words, Provenance: o.marks.prov.clone()}
		row.settleResult()
		v.settleLate(&row, o.marks.src, false)
		if fc, ok := o.item.(*openresponses.FunctionCall); ok {
			row.Call = v.callView(fc, nil)
			row.Call.Schema = schemaOf(settings.Tools, fc.Name)
		}
		m.Rows = append(m.Rows, row)
	}
	for i := range m.Rows {
		if d := m.Rows[i].Delivery; d != nil && m.Rows[i].ResultOf != "" {
			cp := *d
			cp.CallTool = v.callTools[m.Rows[i].ResultOf]
			m.Rows[i].Delivery = &cp
		}
		if l := m.Rows[i].Late; l != nil {
			cp := *l
			cp.CallTool = v.callTools[m.Rows[i].ResultOf]
			m.Rows[i].Late = &cp
		}
	}
	settleSent(m.Rows, v.path)
	results := map[string]delivered{}
	// interim are the calls whose only output so far is the interim one:
	// their work is open though no background record says so.
	interim := map[string]interimWork{}
	for _, r := range m.Rows {
		if r.Interim == nil {
			continue
		}
		if out, ok := r.Item.(*openresponses.FunctionCallOutput); ok {
			if _, seen := interim[out.CallID]; !seen {
				interim[out.CallID] = interimWork{task: r.Interim.Task, at: at[r.EntryID]}
			}
		}
	}
	for _, r := range m.Rows {
		if r.ResultOf == "" || r.Event != nil || r.Gap != nil {
			// An event names the call that emitted it; it does not answer it.
			continue
		}
		d := delivered{at: at[r.EntryID]}
		switch {
		case r.Delivery != nil:
			d.outcome = r.Delivery.Outcome
		case r.Late != nil:
			d.outcome = r.Late.Status
		}
		if _, seen := results[r.ResultOf]; !seen {
			results[r.ResultOf] = d
		}
	}
	if len(v.background) > 0 || len(interim) > 0 {
		for i := range m.Rows {
			c := m.Rows[i].Call
			if c == nil {
				continue
			}
			c.Background = v.backgroundOf(c.CallID, results)
			if in, ok := interim[c.CallID]; ok && c.Background == nil {
				_, done := results[c.CallID]
				b := CallBackground{Kind: agenttool.BackgroundKindTask, ID: in.task, Started: in.at, Ended: done}
				if r, ok := results[c.CallID]; ok {
					b.EndedAt, b.Reason = r.at, r.outcome
				}
				c.Background = &b
			}
		}
	}
	m.Open = v.openWork(results, interim)
	m.Permissions = append([]Permission(nil), v.perms...)
	m.CutOff = append([]Permission(nil), v.cut...)
	m.Questions = append([]agentturn.Question(nil), v.asked...)
	for _, q := range v.queued {
		m.Queued = append(m.Queued, Queued{EntryID: q.EntryID, Mode: q.Mode, Item: client.CloneItem(q.Item), Words: q.Words, Provenance: q.Provenance.clone(), Hidden: q.Hidden})
	}
	return m
}

// itemMarks reads whose words an item entry's message is, with
// agentsession's WordsOf, and the provenance the entry records for it:
// its instruction layers, its source and its trust, for a message that
// is not the person's words or that carries a trust. A copied item's
// trust is the copy's, not a mark.
func itemMarks(e *agentsession.ItemEntry) (agentsession.Words, *Provenance) {
	words := agentsession.WordsOf(e)
	trust := e.Trust
	if e.CopiedFrom != nil {
		trust = nil
	}
	return words, provenanceOf(words, e.Layers(), e.Source, trust)
}

// provenanceOf is what a client is told of where a message came from:
// nil for the person's words without a trust, and for a message the
// record says nothing of.
func provenanceOf(words agentsession.Words, layers []agentsession.LayerRef, source *agentsession.Trigger, trust *agentsession.Trust) *Provenance {
	if len(layers) == 0 && trust == nil && (words != agentsession.WordsComposed || source == nil) {
		return nil
	}
	p := &Provenance{Layers: slices.Clone(layers), Trust: cloneTrust(trust)}
	if source != nil {
		src := *source
		src.Unknown = nil
		// The call a delivered result answers (see resultOf) and what an
		// event's origin is read from (see originOf); the trigger's other
		// members are the harness's own.
		for _, name := range sourceMembers {
			if raw, ok := source.Unknown[name]; ok {
				if src.Unknown == nil {
					src.Unknown = map[string]json.RawMessage{}
				}
				src.Unknown[name] = raw
			}
		}
		p.Source = &src
	}
	return p
}

// The members in which agentturn v0.0.37 kept a queued input's marks
// before format 0.21 gave the queued entry its own (agentturn/session's
// VisibleMember, TrustMember and InstructionsPartMember, deprecated and
// kept for a reader of such a session).
const (
	interimVisible          = "agentturn:visible"
	interimTrust            = "agentturn:trust"
	interimInstructionsPart = "agentturn:instructions_part"
)

// droppedQueued is the queued entries the agentturn:dropped entries
// (agentturn/session's DroppedNS) on path withdraw: input a cancel took
// out of the agent's queues, which no run will take, so the view no
// longer lists it as waiting. A drop entry that does not decode
// withdraws nothing.
func droppedQueued(path []agentsession.Entry) map[string]bool {
	var gone map[string]bool
	for _, e := range path {
		c, ok := e.(*agentsession.CustomEntry)
		if !ok || c.NS != session.DroppedNS {
			continue
		}
		var d session.Dropped
		if json.Unmarshal(c.Data, &d) != nil {
			continue
		}
		for _, id := range d.Queued {
			if gone == nil {
				gone = map[string]bool{}
			}
			gone[id] = true
		}
	}
	return gone
}

// queuedMarks reads a queued entry's marks as agentturn/session reads
// them back: format 0.21's visible, trust and instructions_part, and,
// for each the entry does not carry, the interim member agentturn
// v0.0.37 wrote for it. Whose words the input is is agentsession's
// WordsOf over what was read, so an interim template queued under the
// person's trigger is composed.
func queuedMarks(q *agentsession.QueuedEntry) (hidden bool, words agentsession.Words, prov *Provenance) {
	read := *q
	if read.Visible == nil {
		var visible bool
		if raw, ok := q.Unknown[interimVisible]; ok && json.Unmarshal(raw, &visible) == nil {
			read.Visible = &visible
		}
	}
	hidden = read.Visible != nil && !*read.Visible
	if read.Trust == nil {
		var t agentsession.Trust
		if raw, ok := q.Unknown[interimTrust]; ok && json.Unmarshal(raw, &t) == nil {
			read.Trust = &t
		}
	}
	if read.Layers() == nil {
		if raw, ok := q.Unknown[interimInstructionsPart]; ok {
			var one agentsession.LayerRef
			var many []agentsession.LayerRef
			if json.Unmarshal(raw, &one) == nil && one.Source != "" {
				read.InstructionsLayers = []agentsession.LayerRef{one}
			} else if json.Unmarshal(raw, &many) == nil {
				read.InstructionsLayers = many
			}
		}
	}
	words = agentsession.WordsOf(&read)
	return hidden, words, provenanceOf(words, read.Layers(), read.Trigger, read.Trust)
}

// itemMarks is whose words a live item is. A queued input's item_end
// carries no trigger, since what brought it in is on its queued entry,
// written before the drain: an item with no trigger that a queued entry
// on the path holds, by its ID, takes that entry's words and
// provenance, as its own entry will. Any other item is [liveMarks]'s.
func (v *View) itemMarks(item openresponses.Item, lp *agentturn.Provenance, trigger agentturn.Trigger, copied bool) *marks {
	if id := client.ItemID(item); id != "" && trigger.IsZero() {
		for _, q := range v.queued {
			if client.ItemID(q.Item) == id {
				return &marks{words: q.Words, prov: q.Provenance.clone()}
			}
		}
	}
	return liveMarks(item, lp, trigger, copied)
}

// liveMarks is whose words an item event's item is and its provenance,
// as agentturn/session will write its entry and WordsOf read it: the
// source is the provenance's when it names one and the run's trigger
// otherwise, without the kind human for an item composed from layers or
// copied (a hidden one is not shown), and nothing left is no source.
func liveMarks(item openresponses.Item, lp *agentturn.Provenance, trigger agentturn.Trigger, copied bool) *marks {
	t := trigger
	if lp != nil && !lp.Source.IsZero() {
		t = lp.Source
	}
	var layers []agentsession.LayerRef
	var trust *agentsession.Trust
	if lp != nil {
		for _, l := range lp.Layers {
			layers = append(layers, agentsession.LayerRef{ID: l.ID, Source: l.Source})
		}
		if lp.Trust != nil {
			trust = &agentsession.Trust{Reads: make([]string, len(lp.Trust.Reads))}
			for i, l := range lp.Trust.Reads {
				trust.Reads[i] = string(l)
			}
		}
	}
	if t.Kind == agentsession.TriggerHuman && (copied || len(layers) > 0) {
		t.Kind = ""
	}
	var source *agentsession.Trigger
	if t.Kind != "" || t.Ref != "" || t.Source != "" || len(t.Extra) > 0 {
		source = &agentsession.Trigger{Kind: t.Kind, Ref: t.Ref, Source: t.Source}
		// The members beside kind, ref and source, as the record reads
		// them back: JSON.
		for name, v := range t.Extra {
			if raw, err := json.Marshal(v); err == nil {
				if source.Unknown == nil {
					source.Unknown = map[string]json.RawMessage{}
				}
				source.Unknown[name] = raw
			}
		}
	}
	words := agentsession.WordsUnclaimed
	if m, ok := item.(*openresponses.Message); ok && m.Role == openresponses.RoleUser {
		switch {
		case len(layers) > 0:
			words = agentsession.WordsComposed
		case source == nil:
		case source.Kind == agentsession.TriggerHuman:
			words = agentsession.WordsPerson
		default:
			words = agentsession.WordsComposed
		}
	}
	if copied {
		// A copy's trust is the copy's, as on the record.
		trust = nil
	}
	return &marks{words: words, prov: provenanceOf(words, layers, source, trust), src: cloneTrigger(source)}
}

// sourceMembers are the members of a trigger beside kind, ref and source
// that a row's Provenance.Source keeps.
var sourceMembers = []string{"call", "task_id", "source_id", "event_id", "event_type", "event_time", "cause"}

// cloneTrigger copies t, which a live row's marks hold beside the agent's.
func cloneTrigger(t *agentsession.Trigger) *agentsession.Trigger {
	if t == nil {
		return nil
	}
	c := *t
	c.Unknown = maps.Clone(t.Unknown)
	return &c
}

func cloneTrust(t *agentsession.Trust) *agentsession.Trust {
	if t == nil {
		return nil
	}
	return &agentsession.Trust{Reads: slices.Clone(t.Reads)}
}

// clone copies p, so a Model shares nothing with the view.
func (p *Provenance) clone() *Provenance {
	if p == nil {
		return nil
	}
	c := &Provenance{Layers: slices.Clone(p.Layers), Trust: cloneTrust(p.Trust)}
	if p.Source != nil {
		s := *p.Source
		c.Source = &s
	}
	return c
}

// leftOutNow is leftOutOf the viewed line, from the cache while the line
// is the one it was computed for. An entry's ID is its content's hash,
// so the tail and the length name the line.
func (v *View) leftOutNow() map[string]string {
	key := v.session + "\x00" + v.tail() + "\x00" + strconv.Itoa(len(v.path))
	if key != v.leftOutKey {
		v.leftOut, v.leftOutKey = leftOutOf(v.path), key
	}
	return v.leftOut
}

// buildContext is agentsession.BuildContext, a variable so a test counts
// the rebuilds.
var buildContext = agentsession.BuildContext

// leftOutOf maps the item entries the model's context at the end of
// path leaves out or sends a placeholder for to what it does, as the
// omit in force says. A path with no omit costs a walk and no context.
func leftOutOf(path []agentsession.Entry) map[string]string {
	omits := false
	for _, e := range path {
		if c, ok := e.(*agentsession.ConfigEntry); ok && c.Omit != nil {
			omits = true
			break
		}
	}
	if !omits {
		return nil
	}
	ctx, err := buildContext(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, o := range ctx.OmittedItems {
		out[o.Entry.ID] = LeftOutOmitted
	}
	sent := map[string]openresponses.Item{}
	for i, e := range ctx.ItemEntries {
		if i < len(ctx.Items) {
			sent[e.Base().ID] = ctx.Items[i]
		}
	}
	for _, r := range ctx.ReplacedItems {
		why := LeftOutPlaceholder
		if o, ok := sent[r.Entry.ID].(*openresponses.FunctionCallOutput); ok && o.Output.String() == agentturn.QuarantinedOutput {
			why = LeftOutQuarantined
		}
		out[r.Entry.ID] = why
	}
	return out
}

// schemaOf is the parameters of the function tool named name in tools,
// nil when there is none, copied: a Model shares nothing with the view.
func schemaOf(tools openresponses.Tools, name string) json.RawMessage {
	for _, t := range tools {
		if f, ok := t.(*openresponses.FunctionTool); ok && f.Name == name {
			return slices.Clone(f.Parameters)
		}
	}
	return nil
}

// callView merges what the record holds of a call with its overlay.
func (v *View) callView(fc *openresponses.FunctionCall, rec *agentsession.Call) *Call {
	c := &Call{CallID: fc.CallID, Name: fc.Name, Args: fc.Arguments}
	if rec != nil {
		if rec.Dispatch != nil {
			c.State = CallRunning
			if n := len(rec.Dispatches); n > 0 {
				c.Started = rec.Dispatches[n-1].Timestamp
			}
		}
		if n := len(rec.Decisions); n > 0 {
			d := rec.Decisions[n-1]
			c.Verdict, c.Reason = d.Verdict, d.Reason
		}
		if n := len(rec.Withdrawn); n > 0 && rec.Dispatch == nil {
			if r := rec.Withdrawn[n-1].Reject; r != nil {
				c.Withdrawn = r.Reason
			}
			if c.Withdrawn == "" {
				c.Withdrawn = "withdrawn"
			}
		}
		if rec.Output != nil {
			if out, ok := rec.Output.Item.(*openresponses.FunctionCallOutput); ok {
				c.State, c.Output, c.Committed, c.Failed = CallEnded, out.Output.String(), true, rec.Failed() || agentsession.IsErrorOf(out)
				return c
			}
		}
		if rec.Returned() {
			c.State = CallReturned
			if out, ok := rec.Result.Item.(*openresponses.FunctionCallOutput); ok {
				c.Output = out.Output.String()
			}
			return c
		}
		if rec.Held() {
			// Waiting on an answer, as the record says after a restart
			// too: never drawn as open or running.
			c.State = CallDeferred
			c.HeldBeside = holdMember(rec.Decisions[len(rec.Decisions)-1], session.HeldMember, false)
		}
	}
	for _, o := range v.calls {
		switch {
		case o.callID == fc.CallID:
			if o.state > c.State {
				c.State = o.state
			}
			c.Partial, c.Output, c.Failed = o.partial, o.output, o.failed
			if c.Started.IsZero() {
				c.Started = o.started
			}
			if o.withdrawn != "" && c.Withdrawn == "" {
				c.Withdrawn = o.withdrawn
			}
			if o.state == CallDeferred && o.held {
				c.HeldBeside = true
			}
			if o.reason != "" {
				c.Reason = o.reason
			}
		case o.parent == fc.CallID:
			c.Children = append(c.Children, Call{CallID: o.callID, Name: o.name, Args: o.args,
				State: o.state, Partial: o.partial, Output: o.output, Started: o.started})
		}
	}
	for _, p := range v.perms {
		if p.CallID == fc.CallID && c.State < CallDeferred {
			c.State, c.Reason = CallDeferred, p.Question
		}
	}
	for _, p := range v.cut {
		if p.CallID == fc.CallID && c.State != CallEnded && c.State != CallReturned {
			c.State = CallCutOff
		}
	}
	return c
}

// tail is the end of the viewed line.
func (v *View) tail() string {
	if len(v.path) == 0 {
		return ""
	}
	return v.path[len(v.path)-1].Base().ID
}

// onLine reports whether the rows of a live run belong under the viewed
// line: the line extends the newest entry of the run's own that the view
// has seen. A line that stops short of it has been moved back, by a head,
// and the run is not extending it; the rows are shown again when the view
// returns. A run whose entries have not landed yet extends whatever is
// viewed, and so does one a reset took out of the log.
// runKnown reports whether the record has delivered the run's start entry,
// on any branch. A live run end for a run it has not is ahead of the
// record; one for a run it has, that the viewed path does not hold, is for
// a line the view has moved off.
func (v *View) runKnown(runID string) bool {
	_, ok := v.runTip[runID]
	return ok
}

func (v *View) onLine(runID string) bool {
	tip, ok := v.runTip[runID]
	if !ok {
		return true
	}
	return v.extends(v.tail(), tip)
}

// trackRun follows each run's own line through the entries that land: its
// start entry, then each entry written under the last. A label is
// bookkeeping off the line and does not move it.
func (v *View) trackRun(e agentsession.Entry) {
	b := e.Base()
	if r, ok := e.(*agentsession.RunEntry); ok && r.IsStart() {
		if _, seen := v.runTip[r.RunID]; !seen {
			v.runOrder = append(v.runOrder, r.RunID)
			for len(v.runOrder) > maxRuns {
				if tip, ok := v.runTip[v.runOrder[0]]; ok {
					delete(v.tipOwner, tip)
				}
				delete(v.runTip, v.runOrder[0])
				v.runOrder = v.runOrder[1:]
			}
		}
		v.runTip[r.RunID] = b.ID
		v.tipOwner[b.ID] = r.RunID
		return
	}
	if _, isLabel := e.(*agentsession.LabelEntry); isLabel {
		return
	}
	if run, ok := v.tipOwner[b.Parent]; ok {
		delete(v.tipOwner, b.Parent)
		v.runTip[run] = b.ID
		v.tipOwner[b.ID] = run
	}
}

// extends reports whether descendant is below ancestor in the entries seen.
func (v *View) extends(descendant, ancestor string) bool {
	for hops := 0; descendant != "" && hops <= len(v.parent); hops++ {
		if descendant == ancestor {
			return true
		}
		descendant = v.parent[descendant]
	}
	return false
}
