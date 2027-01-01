# Plan: the client contract

agentconsole is a terminal client for agents. It has two aims. The
first is modularity: the same client drives an agentturn agent in
process, one behind a wire, or a foreign agent over ACP. The second is
transparency: what the client shows is what the session records, so a
conversation, its branches, its policy decisions and its verification
are one view, live or months later. Written 2026-10-02, after the
release wave that shipped agentsession format 0.11 and agentturn
v0.0.16.

This plan settles what the client depends on. The TUI is the first
consumer, and the contract stays an internal package until a second
consumer needs it.

## The two projections

The stack already defines both halves of a running agent, over one
vocabulary.

| layer | defined by | what it is |
|---|---|---|
| vocabulary | openresponses `Item` | messages, reasoning, function calls and outputs: shared by the model wire, the loop and the record |
| turn | `agentturn.Agent` | **control**: `Prompt`, `Steer`, `Deliver`, `Resume(answers)`, `Abort`, `SetConfig`, `SetTranscript`, `State`. **live**: `Subscribe(Event)` — item and tool lifecycle, turn and run boundaries, queued input |
| session | agentsession format (RFC 0001, 0002) | **record**: entries over Items, hashed, branched, verifiable; config, decisions, dispatches, grants, folds |

ACP is a projection of the turn: prompts, streamed chunks, tool calls,
permission requests and cancel. `front/acp` serves it, and drops the
record. openresponses is the model's wire, a layer below the turn. A
client built on it would rebuild agentturn inside itself. agentturn#80
records why `front/responses` cannot serve a person.

What was missing was a way to watch the record as it is written. That
is agentsession's `Follow` (`agentsession/docs/plans/follow.md`), and
this plan depends on it.

## The rule

**The record is the truth for everything committed. Live events carry
only what is not committed yet.**

A client renders a conversation from session entries, and overlays the
in-flight events until each one lands as an entry. The recorder already
draws the line:
- `item_start` and `item_update` write nothing;
- `item_end` writes the item;
- `tool_dispatch` writes the dispatch before the tool runs;
- `tool_end` writes the output;
- `response_end` writes the response.

So the overlay is exactly:
- the text and reasoning streaming in;
- a tool call opened and not yet ended, with its progress;
- the state of the turn: running, requires action, idle;
- a permission request that is out.

Reconciliation is by key. An overlay item is dropped when an entry
lands carrying it, matched on the item's ID within its response, or on
the call ID for a function call or its output. Two lags in the recorder
mean the overlay must wait for the entry rather than for the event:
- a config change is written by the next entry-writing event;
- a model's item that completes before the stream names its response
  is written at `response_end`.

The overlay holds an item until its entry lands, and a run's end
flushes whatever is left.

This gives one rendering path for a live run, a history, a replay, a
fork and a resumed session. The record carries the transparency
without a second view: branches, `Verify`, policy verdicts, skill
grants, memory manifests and folds are all entries.

## The contract

A package, `client`, written against the stack's own
types:

```go
// Backend is one agent the client drives.
type Backend interface {
	Control() Control
	// Live streams the uncommitted part of the agent's activity:
	// deltas, open tool calls, turn state, permission requests.
	Live(ctx context.Context) iter.Seq2[LiveEvent, error]
	// Record follows the agent's session. Verified reports whether
	// the record is the agent's own, hashed and checkable, or one
	// the backend synthesized from what it was told.
	Record() Record
}

type Control interface {
	Prompt(ctx context.Context, items ...openresponses.Item) error
	Steer(items ...openresponses.Item)
	Abort()
	Answer(ctx context.Context, answers ...agentturn.Answer) error
	State() agentturn.State
}

type Record interface {
	Follow(ctx context.Context, from agentsession.Cursor) iter.Seq2[agentsession.Change, error]
	Verified() bool
}
```

`LiveEvent` is a narrowed view of `agentturn.Event`: the events that
carry no committed fact. The contract grows as the TUI needs it, and
`SetConfig` and forking are added when a feature needs them.

## Backends

1. **Native, in process.** An agentkit `Kit` or an `agentturn.Agent`,
   with its recorder's store. Control is the agent's. Live is
   `Subscribe`, filtered. Record is `Follow` on the same store value,
   which wakes on each append with no polling. This is the first
   backend and the reference for the others.
2. **ACP client.** A foreign agent over ACP (stdio or a pipe). Control
   maps to `session/prompt`, `session/cancel`, and the answers to
   `session/request_permission`. Live maps from `session/update`.
   Record is synthesized from completed chunks and tool calls: one path,
   no hashes, no decisions. `Verified()` is false, and the TUI says so
   on screen.

   This is the consume side of ACP. agentturn's composition rule says a
   protocol earns its place with both sides, and `front/acp` is the
   serve side. The ACP client may belong in agentturn later, as the
   piece the rule asks for. It starts here, because only this client
   needs it.
3. **Native over a wire**, later. A daemon (dexclaw's shape) serves
   Control, Live and Record to a remote client. Choosing the wire waits
   for this backend:
   - the record half is RFC 0001 JSONL lines;
   - live and control can reuse ACP's method names where they overlap,
     so speaking ACP stays cheap;
   - openresponses' `sse` and `websocket` packages are the transports
     at hand.

## What the TUI shows

- **Conversation:** the path's messages, reasoning, and tool calls with
  their outputs, from the record, with the overlay streaming in.
- **Turn:** running, waiting on a permission, or idle. Permissions are
  answered in place, as allow once, reject, or edit and allow where the
  backend allows edits.
- **Tree:** the session's branches and forks, with switching between
  them. A fork's origin is reached through `parent_session`.
- **Record detail:** `Verify` status per response; each call's policy
  decision and the rule behind it; skill grants in force and when they
  ended; the memory manifest; folds and what each one dropped.

A backend without a verified record shows the conversation and turn
views only, labelled as unverified.

## Order of work

1. **agentsession `Follow`**, per its plan, released before this repo
   requires it.
2. **The contract and the native backend,** tested headless: a scripted
   model, a store, and assertions on what the client would render,
   including the reconciliation lags above.
3. **The TUI:** conversation and turn views first, then the tree, then
   record detail.
4. **The ACP client backend,** tested against `front/acp` over a pipe,
   so both sides of ACP are exercised by stack code.
5. **Extract the contract** once the wire backend or a second client
   needs it. Done for the first embedder, dax: see "Decided in
   implementation, step 5 (the library)".

## Decided in implementation

Step 2 (the contract, the native backend and the reconciler, tested
headless) changed the sketch in these places.

- **Prompt and Answer block.** They return when the run ends, as
  `Agent.Prompt` and `Agent.Resume` do, with the error that kept the run
  from starting or ended it. A TUI calls them from a goroutine and reads
  the outcome from the live `RunEnded`. `Steer` and `Abort` return at
  once.
- **Live subscribes when called.** A lazy iterator would subscribe when
  first ranged over, and a client that starts a run right after calling
  `Live` could miss its first events. Events queue without bound for the
  one reader: the agent delivers as a barrier, and a slow terminal must
  not stall the run or the recorder.
- **LiveEvent is a set of concrete types** (`RunStarted`, `ItemOpened`,
  `ItemUpdated`, `ItemCompleted`, `ResponseCompleted`, `ToolOpened`,
  `ToolDispatched`, `ToolProgress`, `ToolFinished`, `RunEnded`, and two
  for turns), each a copy. `item_end` stays a live event even though the
  recorder writes it: the entry lags the event (the two lags), so the
  overlay needs the completed item until the entry lands. The agent's
  item is its accumulator and keeps changing, so the copy is taken in the
  subscriber, which the barrier makes safe.
- **A permission request is not an event of its own.** It is a
  `ToolFinished` with `Deferred` (carrying the question), settled by the
  `Pending` list on `RunEnded`, which is authoritative.
- **tool_end does not write the output.** The output is an item entry
  written at its own `item_end`, after the batch, in the call order. The
  call's overlay therefore lives from `tool_start` until the output
  entry lands, and carries the result in between.
- **Run end flushes on both halves.** The live `run_end` can beat the
  followed entries, so the overlay is flushed when the record's run end
  entry has landed as well, never on the event alone. A run that never
  writes its end entry is flushed by the next run's start.
- **Order independence.** An entry is written before the live event that
  follows it is queued, so the follower can deliver the entry first. The
  view remembers what has landed (items by ID, calls and outputs by call
  ID) and ignores a late live event for it.
- **Items with no ID are not overlaid.** Only the loop appends them (a
  prompt, a steered message), and the recorder writes them in the barrier
  of their `item_end`. A function call output is not overlaid either: its
  call row carries the result.
- **The two models.** The record's model in force and the turn's model
  are reported apart (`Model.Config`, `Turn.Model`), since a config entry
  is written by the next entry-writing event.
- **Branch tips are not `Session.Leaves`.** That list holds a branch's
  last run end, and a leaf label, as childless entries. The view reads
  each as the item the branch rests on, and counts a branch once.
- **Tests use a jsonl store.** The memory store shares its entries with
  its followers, and the recorder sets a config entry's ID after
  appending it, which the race detector reports (see the findings in the
  build report).
- **Pending calls come from the record, live events refine them.** The
  run end entry lists the calls left pending, and
  `Session.PendingCalls` (agentsession v0.0.21) reads the ones without
  an output with no tools. A view takes them on a snapshot, a reset, a
  head move and each run end entry: a deferred call (its latest decision
  is a hold) of an input_required run is a permission, with the hold's
  reason as the question; any other is cut off. A view attached to a
  session already at input_required therefore shows the permission with
  no live event. The record's last run speaks only when the live stream
  has said nothing of a later one and no run is going. (An earlier note
  here said nothing exposed this; `PendingCalls` does.)
- **Cut-off calls are not questions.** A call an abort or a failure
  left unanswered is `CutOff`, with its own call state.
- **Response IDs are compared strictly.** A row whose stream has not
  named its response is identified by run and turn, and matches an entry
  only while that entry's response is open. A response ends when its
  live end arrives or its response entry was in the snapshot.
- **A row still streaming when its response ends is dropped.** Only
  `item_end` commits, so a message a guard withheld, or one a failed
  response cut off, has no entry coming.
- **Items kept from the model are rows.** The recorder writes an item
  its filter hides from the model as a custom entry. It is on the
  record, so it is rendered, flagged `KeptFromModel`.
- **Branch tips and the leaf rest on items.** A label, a run end and a
  response stand for their parent. The path is read to the end of the
  bookkeeping behind the leaf, so run ends and decisions after the last
  item still inform the calls and the turn.

- **The run-end memory is capped at 64.** The view remembers the run end
  entries the record delivered ahead of the live stream's `RunEnded`, to
  settle a run when the second half arrives. The set holds 64. What is
  lost past it: a run whose end entry was evicted before its live end
  arrived is not settled by that entry, so its leftover overlay rows stay
  until the start entry of a later run lands. That needs the record to be
  more than 64 runs ahead of the live stream, which the native backend
  cannot be (the entry is written before its event is queued, and both
  are consumed in order). The cap exists for sessions another process
  writes, where no live end ever comes and the set would otherwise grow
  for ever.

- **Response identity changed after the interleaving test.** Marking a
  response over by its response entry was wrong: the record can be a whole
  run ahead of the live stream, with the entry and the response entry in
  before the stream's first event for the item. The view now settles a
  response only on the live stream's end of it (`closed`), and matches a
  live item that has no response yet to an entry by ID and text: what the
  stream has is the start of what the entry holds, and an entry in a
  response the stream ended is not the item's. A reused ID with other text
  is another item; the same ID and the same text in a response the stream
  never saw is taken for landed until the stream names the response.
- **What waits is decided from the viewed path, always.** The record's
  last run on the viewed line decides, and a live run end stands in for it
  only until the record delivers its end entry (`reconcilePending`, run on
  every record change and every live run end). A live end for a run the
  viewed path has moved off says nothing about the viewed line.
- **A run's start entry settles an earlier run only if the stream saw it
  begin later** (`runSeq`), not any start entry: a reset replays older
  starts.
- **The interleaving test** (`view/prop_test.go`) plays scripted
  runs as the agent and recorder would, delivers the record's changes and
  the live events in random interleavings with resets and head moves, and
  checks the view after each step. `AGENTCONSOLE_SEEDS` and
  `AGENTCONSOLE_SEED0` run more seeds or replay one.

- **Known limit: a reused ID, an unnamed stream and a snapshot attach.** A
  live item with no response yet is matched to an entry by ID and text. A
  view attached from a snapshot that holds an earlier response the stream
  never saw, with a new item that reuses its ID on an unnamed stream whose
  text starts like the old one, shows nothing until the text diverges, and
  drops a completed row equal to the old text until its own entry lands.
  All four conditions are needed, and it ends when the response is named or
  its entry lands. It is cosmetic and transient, and the fix would be a
  turn number on the record's response entries, which the format does not
  carry.
- **Live rows belong to their run's line.** The view follows each run's
  own line through the entries that land and shows the run's overlay rows
  only while the viewed line extends the run's newest entry, so a head
  moved back does not show another branch's streaming row under the path,
  and the row returns with the view.
- **The property test sees liveness and call state.** Every item the
  stream opened whose entry has not landed must be shown, on the line it
  belongs to and no other; call rows are checked for state, output,
  progress and children; the turn's number, model and attempt are checked.
  The generator plays what the recorder does: reasoning ended when the
  loop commits, a stream that names its response part-way, a cut stream
  whose response has no ID, a failed response, marked and hidden items,
  bookmarks, head records without an entry, progress, child calls and
  steered input, and a recorder that settles the config late.

## Decided in implementation, step 3 (conversation and turn views)

- **The toolkit is Bubble Tea**, with `bubbles` (viewport, textinput) and
  `lipgloss`, and nothing else direct: bubbletea v1.3.10, bubbles v1.0.0
  (which requires exactly that bubbletea and lipgloss v1.1.0), lipgloss
  v1.1.0. Why these: they are the de facto Go TUI stack, their Update and
  View are plain functions, so the model is tested headless by sending
  messages and reading `View()`, with no teatest; and the transitive
  weight is the terminal basics (termenv, x/ansi, runewidth, uniseg). No
  testing dependency was added. (Since moved to v2: see "Bubble Tea
  v2".)
- **The view is fed under one lock, and the model is taken inside it.**
  `tui.Attach` follows Live and Record on two goroutines. The view is not
  safe for concurrent use, and a `Change.Session` is valid only until the
  follow takes its next step, so the change must be applied before the
  iterator resumes: it cannot be handed to the program's goroutine. Each
  step is applied, the `view.Model` taken (it shares nothing with the
  view) and sent to the program as a `ModelMsg` inside the lock, so the
  program sees the models in the order they were applied.
- **Prompt and Answer run in tea.Cmds.** The model keeps its own `busy`
  flag from the moment the command starts until it returns, since the
  view's turn state lags at both ends. Enter prompts when idle and steers
  when busy or the view says running; Ctrl-C aborts a running run (a second
  one quits, in case the abort never ends the run) and quits when idle.
- **Permissions are answered one at a time, sent together.** Each
  permission out is asked in turn (y approves, n asks for an optional
  reason and Enter refuses); once every one has an answer, one
  `Control.Answer` carries them all, since a resume has to settle what
  is pending. A refusal is `agentturn.Refuse`, so it ends the run without
  calling the model, and its output says the user refused and why. Answers
  are recorded `By` "human".
- **Keys.** The conversation scrolls on PgUp, PgDn, Ctrl-Up, Ctrl-Down,
  Ctrl-Home, Ctrl-End and the wheel; the arrows, Home and End edit the
  input line. SIGINT and SIGTERM from outside are an `InterruptMsg`, the
  same as Ctrl-C (the program's own handling is off).
- **A feed that stops is not restarted.** The status line says so and
  says to resume the session; a new feed would start from a new view and
  a Live subscription that misses what the run emitted meanwhile.
- **Quitting waits for the run's write.** After the program ends, main
  aborts and waits up to three seconds for the in-flight Prompt or Answer
  (`Model.Drain`) before cancelling and closing the store.
- **Collapsing is global, or the selected row's.** Ctrl-R shows or hides
  all reasoning, Ctrl-O shows tool arguments and output in full (one
  line, the arguments compact, otherwise). With a row selected they flip
  that row alone: a row keeps which switches it has the other way round
  from the global ones, by entry, and toggling a switch with no row
  selected drops every row's flip of it, so a global toggle leaves the
  rows alike.
- **The binary.** `cmd/agentconsole` runs an `agentturn.Agent` in
  process. `--session ID` or `--session ref:NAME` resumes,
  `--conversation NAME` resolves or creates the ref with
  agentsession's `SessionFor` and resumes the session, neither starts a
  new one. A resumed agent is seeded with `session.AgentOptions`. Tools are
  none or a clock; `--confirm-tools` defers every call so the permission
  path can be driven by hand. agentkit integration (real tools, policy,
  skills, memory) is a later step.
- **What the contract and the view did not carry.**
  - A hidden item never reaches the view, so a row cannot be shown as
    hidden: only `KeptFromModel` rows are distinguished.
  - A live reasoning row shows no text while it streams (its length reads
    0 until the entry lands), so a streaming reasoning row shows only that
    the model is thinking.
  - `Model.Rows` is the whole path on each step and the TUI renders all of
    it on each step; a long conversation will want a per-row cache.

## Decided in implementation, step 3 (the tree and record detail)

- **Viewing is local; continuing moves the head.** Opening a branch in the
  tree reads the session and renders the line ending at its tip
  (`view.At`), as a frozen read-only view beside the live one. The agent's
  head does not move, the feed keeps running and Esc returns to the live
  view. The head moves on an explicit action, "continue from here" (`c` on a
  branch in the tree or in a frozen view, `ctrl+b` on the selected row),
  which is the contract's new `Control.ContinueFrom(entry)`. The next
  prompt continues from that entry and the live view follows the head,
  since the follower reports it.
- **How the native backend moves the head.** `Recorder.Rebase` onto the
  entry (it reseeds the recorder and reserves call IDs, and closes a run
  the entry sits inside as interrupted), then the agent is given the
  branch's transcript, pending calls and reasoning attribution
  (`SetTranscript`, `SetPending`, `ContextWithReasoningModels`), and a leaf
  label is appended. agentsession v0.0.21 has no head move on its `Store`
  interface (the cas store keeps a head, nothing on `Store` sets it, and
  `Rebase` moves the writer's session leaf without recording anything), so
  the leaf label is the only durable form, and it is what a follower and a
  reopened session read. It is refused while a run goes. Another session
  (an origin, a subsession) can be read in the client and not continued:
  that is `--session`.
- **The contract grew by three methods.** `Control.ContinueFrom`,
  `Record.Read(ctx, id)` (a session whole, as the caller's own: the panes
  and the read-only views of branches are computed from snapshots, never
  from the follower's session; another session is followed, see
  "Decided in implementation, following another session") and `Record.Refs(ctx, id)` (the refs that point at a
  session; `ErrNoRefs` when the store keeps none).
- **What the view added.** `Model.Branches` (each tip labelled by its
  newest message, its run and its time; newest first), `Links` (the
  session's link entries: subsessions, the successor), `Origin` (the
  header's parent session, base and spawning call), `Tail` (the end of the
  viewed line, which the panes read the path to) and `Entries`;
  compaction entries are rows (`Row.Fold`); `view.At` renders any line of a
  session read-only. `Leaves` keeps its meaning. `Branches` does not use
  it, since a tree needs fewer tips: a tip that is an ancestor of another
  is not a branch (after a head moved back and extended, the old line's
  response and run end still end on the entry, childless, as does the
  leaf label that marks the move), and the viewed line is always one.
- **Branches, forks and links in the tree.** The tree lists the branches,
  then the origin (`parent_session`, with the `base` entry, from the
  header, and the session's own link entries for subsessions and
  `continued_in` successors). Opening the origin shows it read-only at its
  own head with the cursor on the fork point, or at the fork point when
  the origin has gone on elsewhere. Forks *made from* this session are not
  listed: nothing on the session says so (its link entries are only for
  subsessions and successors), and finding them is a store `List`.
- **Detail is computed on demand, off the feed.** `internal/inspect` reads
  a snapshot (`Record.Read`), reused while the session holds no more
  entries, and computes one entry's detail or the session summary in a
  `tea.Cmd` only when a pane is open and what it shows changed: another
  row, or a call still moving. A response's `Verify` is cached for good
  (its entry and the path behind it never change), so the session
  summary's check over the path costs one `Verify` per new response. While
  a run goes the session pane keeps what it shows and refreshes when the
  run ends, so it is not recomputed per entry. Two panes asked for at once
  read the session once.
- **What the detail says.** For a row: the entry's ID and time; for a call
  its decision entries (verdict, `by`, reason, replaced arguments), the
  policy verdict records written for it (`agentpolicy:verdict`: action,
  rule, source, note), the questions put to the user
  (`agentturn:elicitation`), its dispatch, its output and the skill grants
  in force when it was made, and whether one was revoked later; for the
  response behind an item its model, status, usage, latency, attempts and
  `Verify`: verified, **unhashed** with the cause the record names (the
  nearest `agentturn:unhashed` entry behind it), or a mismatch; for a
  compaction what it folded (the entry kept from, how many items before it
  stay on the record, the summary's length and start, the pinned items, the
  tokens before, the fold's own model call). The session pane: id, name,
  cwd, harness, format, origin, the tally of `Verify` over the viewed line
  with the responses that did not verify, the viewed line's token usage
  (by model, and its cost when a price source is supplied), the config in
  force (model, instruction parts, tools), the refs that point at it and
  the memory manifest in force.
- **A cost is taken call by call (v0.0.34).** A provider may price a
  request by its own size (Claude Haiku 5.5 charges more past a 100k
  prompt), so a sum of calls priced as one overcharges the small ones.
  `view.Calls(path) []ModelCall` lists the line's model calls with their
  model, `view.Sum` adds them up (what `view.Usage` returns, in all and
  by model), and `view.Price(calls, cost)` prices each alone; `Model.Calls`
  carries them for the status line, and the session pane takes its own
  from its snapshot. (Until v0.0.34 `Price` took the usage by model and
  assumed a cost hook linear over it.)
- **Other products' records are decoded here, from their JSON.** The
  client depends on none of agentpolicy, agentkit or agentmemory. It reads
  `agentpolicy:verdict` (the shape in agentpolicy's `record.go`), takes a
  skill grant to be an allow verdict whose reason starts "granted " from a
  source named `agentskill:...` and its revocation to be the verdict whose
  reason starts "revoked the rules granted by " (agentkit v0.0.7), and
  folds `agentmemory:render` records, whole or delta, as agentmemory's
  `ManifestFold` does (the bases among the last eight manifests in force).
  The reasons are text conventions of those products and not a format; a
  change there silently empties the grants line. A record that does not
  decode is left out of the pane.
- **The root session's header names the client.** `session.WithHarness`
  names the writer only in the headers of child sessions; the binary now
  puts the harness and the working directory in the header of a session it
  starts (the summary pane showed neither).
- **Keys.** `ctrl+/` (or `f1`) shows the list of keys and takes no input
  until `esc`, `q` or `ctrl+/` closes it. A terminal that speaks the
  kitty keyboard protocol names Ctrl-/ itself; the rest send it as the
  unit separator, which bubbletea names `ctrl+_`; Ctrl-? (Ctrl-Shift-/)
  comes the same way in most terminals and as DEL in the rest, where it
  cannot be told from backspace, so F1 opens it too. `ctrl+t` switches
  between the conversation and the tree (in
  the tree: up/down or k/j, `enter` views the branch or opens the origin,
  `c` continues from the branch, `esc` goes back). In the conversation
  `ctrl+p` and `ctrl+n` move a row cursor (a marker in the gutter; `esc`
  clears it), a left click puts it on the row under the pointer and a
  click on the row it is on expands or collapses that row (the rows'
  places come from the last layout, so the click lands on what was
  drawn), `tab` cycles the pane under the conversation: the selected
  row's detail, the session summary, none; `ctrl+b` continues from the
  selected row; in a read-only view `esc` goes back a level, `c` on a
  branch continues from the cursor row or the viewed branch's tip, and the
  input is off.
- **ContinueFrom validates, refuses and undoes.** It refuses a leaf label
  and an entry on a fork's prefix above the base before anything moves
  (agentsession's `mayRestOn` is unexported, so the rule is repeated), and
  an entry that leaves function calls without an output: the agent would
  hold pending calls nothing in the client can answer. A failure after
  `Rebase` puts the leaf, transcript, pending calls and reasoning
  attribution back and appends a leaf label. `Rebase` into a run still
  appends that run's interrupted end. The run check and the move are not
  atomic (agentturn has no lock to hold across them); the TUI is busy for
  the whole move, and `Rebase`/`SetTranscript` refuse once a run has
  started.
- **Revocations and manifests follow their writers' checks.** A
  `revoked the rules granted under <scope>` (or `without a scope`) verdict
  ends every grant, as agentkit reads its own scope (a grant's verdict has
  no scope of its own). A manifest delta is refused, and shown as refused
  with why, unless its result hashes to the hash it states and its
  elements are well formed. Grants in force for a call are measured at its
  last decision, not its item.
- **Not done.** Per-row collapse is still global. A forks-of-this-session
  list needs the store's `List`. A call's dispatches on a fork's origin
  (`agentsession.OriginDispatches`) are not followed in the detail. The
  pane is clipped to half the screen and does not scroll.
- **A child that began from its parent's conversation shows its own
  entries.** A subsession that is a fork, one whose header carries both
  `base` and `spawned_by`, has its parent's path to the base on its
  line. The view leaves those entries out of the rows, the calls, the
  usage, the last run and time worked, and the links, which are the
  child's own; the last call and the cache read the whole line, since
  the child's requests carry it. `view.Origin.Inherited` says how many
  entries were left out, and the TUI draws one line for them above the
  rows, which is no row and no stop for the cursor. The parent's
  entries are not replayed as the child's either, so its links, its
  runs and its open work stay the parent's. An ordinary fork, with no
  `spawned_by`, is shown whole: a person forked it to go on from the
  conversation, and it is that conversation's continuation. The record
  detail's session pane still counts a child's whole path.

## Decided in implementation, step 5 (the library)

dax, a coding agent in its own repository, is the second consumer: it
imports agentconsole and runs the client over its own agentkit kit.

- **The public surface.** `client`, `client/native`,
  `client/kitbackend`, `view` and `console`. `internal/tui` and
  `internal/inspect` stay internal: nothing an embedder does needs a
  Bubble Tea model or a record pane, and `console.Run` is the one entry.
  `view` is public because it is the contract's other half (a different
  client, a web one, renders `view.Model`), not because `console` needs
  it. The packages moved by `git mv`, so their history follows, and
  every import path changed once, before there was a release.
- **`console.Run(ctx, backend, ...Option) error`** is the body of the
  binary's `run`, moved: build the model, start the program with the
  alt screen and the mouse, turn SIGINT and SIGTERM into
  `tui.InterruptMsg`, `tui.Attach` before `p.Run`, and after it ends
  `Abort`, `Drain`, cancel, `Drain`, wait. An embedder gets the same
  behaviour, including that Run returns only once the run it was driving
  has written its end, so closing the store behind it is safe. It does not
  print the session ID (the binary does): `Backend` has no session ID, and
  an embedder knows its own. Options are the ones a test or an embedder
  needed and nothing more: `WithInput`, `WithOutput`, `WithWindowSize`
  (a pipe reports no size, and the program draws nothing until it knows
  one), `WithDrainTimeout`, `WithWarn` (the one warning Run has), and
  `WithoutSignalHandler` (an embedder that owns signals). The alt screen
  and the mouse are not options: they are the client.
- **The window size is sent from a goroutine.** `Program.Send` blocks until
  the program runs, so sending it inline before `p.Run` deadlocks.
- **Why `client/kitbackend` and not `native.FromKit`.** agentkit imports
  every library of the stack, an MCP client and a policy engine among
  them. `native` needs the agent and the recorder, which agentconsole
  already required, so an embedder that builds its agent by hand pays
  nothing for a backend over a kit. agentconsole depends on agentkit as a
  module, which is cheap; what a package pulls into a build is the cost
  worth keeping out. The kit backend embeds `*native.Backend`, so the
  contract, `Agent()` and `SessionID()` are one implementation, and adds
  what the kit expects of a front.
- **`native.New` takes options, `WithRunContext`, `WithRelease` and
  `WithHeadMove`,** instead of the kit backend reimplementing `control`.
  They are the three places a host's state meets Control:
  - the run context: every `Prompt`, `Answer` and head move runs under
    `agentkit.ContextWithRecorder(rec)`, `session.ContextWithSessionID`
    and `agentmemory.WithSession`. With the recorder on the context the
    kit's grant scope is the session's ID (`Kit.GrantScope`), the verdicts
    and a tool's questions land in the session the client follows, and a
    skill read is granted to this conversation. A conversation is one
    session, so the scope never changes under a `ContinueFrom`: a branch
    is not another conversation.
  - `Answer`: the backend keeps the `RunEnd` of the last run that
    returned one, and `Answer` passes it with the answers to the kit
    engine's `Release`. That releases the calls the engine only held for
    another call's ask (the TUI answers the calls it shows, and the
    engine holds the rest), and turns a call nobody answered into
    `ErrUnanswered`, which names it, instead of the loop's own error. The
    end is used only if an answer is about one of its calls: pending calls
    restored from a record after a restart belong to no run of this process
    and are released with `end == nil`, which returns the answers as given.
    A run that fails before it begins leaves the earlier end in place; a
    head move clears it.
  - `ContinueFrom`: a skill's grants follow the path, so the move ends them
    before the recorder leaves the branch (`Kit.RevokeSkillGrants`, which
    records its revocation on the branch being left) and grants again what
    the new branch's reads granted after the transcript and the pending
    calls are set (`Kit.RegrantSkills` on the session at the new leaf). The
    order matters: a revocation written after the move would sit on the new
    path and the replay would read it as ending the grants it is about to
    make. The undo of a failed move runs the same pair the other way, with
    the revocation at the new head before the rebase back, so it is on a
    side branch, and the regrant at the old one. A failing before hook
    refuses the move.
- **The elicitor is the embedder's.** `agentkit.WithToolElicitor(by, fn)`
  takes the function that answers a tool's question; the kit files the
  question and answer under the call, in the recorder of the run's context,
  which the backend puts there, and the detail pane shows them. The
  embedder's `fn` puts the question to the client through `Ask` (below).

## Decided in implementation, step 6 (questions)

- **A question is asked while the run goes.** A sub-agent's call its
  policy holds, or a tool's own question, waits inside a running call;
  the run cannot end input-required and resume, as a permission does,
  without cutting the call off. So a question is its own thing in the
  contract: `client.Question` (an ID, the call it is about when there is
  one, the text) and `client.Reply` (accept, and a note). The extension
  the step 5 note left waiting is this one.
- **The host asks through the backend.** `native.Backend.Ask(ctx, q)`
  blocks until a client replies or ctx ends; `kitbackend` has it by
  embedding. It is not on `Control`: the asking side is the host's code
  (dax's sub-agent policy, its tool elicitor), not the client's. The
  answer is: `Control.Reply(id, r)` returns at once, since the call goes
  on by itself.
- **Questions travel as live events and are not recorded here.**
  `QuestionAsked` and `QuestionClosed` (with the reply, or nil when the
  asking call gave up, an abort) reach every `Live` subscriber, and a
  subscriber that attaches while one waits is sent it, unlike past agent
  events: it still wants an answer. What the user decided is the asker's
  to record, as a decision of the sub-agent's call or the kit's filed
  elicitation; the client shows it from the record like any other.
- **Their `Run` is empty.** The asker may not know the run, and a
  question is answered by its ID; nothing filters live events by run.
- **The TUI asks a question ahead of a permission**, on the conversation,
  while the run goes: `y` allows (or says yes, for a tool's own question),
  `n` refuses with an optional reason typed in the input, `Esc` goes back.
  A reply hides its panel at once; the close event, when the view shows
  it, drops the question.
- **Resume is the kit's.** An embedder passes a kit built with
  `WithResumedSession`; `kit.AgentOptions()` seeds the agent with the
  transcript and the calls pending at the leaf, and `New` already granted
  again the skill grants the session's reads made. The backend adds
  nothing: a pending call is in `Control.State().Pending`, so the client
  asks about it as it does a live one, and the answer, with no `RunEnd` of
  this process, resumes it.
- **`inspect` reads a product's own skill source names.** dax names its
  grant sources `skill:NAME`, not agentkit's default `agentskill:NAME`, and
  the pane showed no grants. A source is now a skill's when it has the
  default prefix, or when its last segment is the name of a skill the path
  holds an `agentskill:read` record of.
- **Not done.** `kitbackend.New` needs a session; a kit with none has no
  record to show. Under `agentkit.WithRecorder` the owner of the recorder
  attaches it (the kit does not), to `Backend.Agent()`, before the first
  run. The binary still builds its agent by hand over `native`; moving it
  onto a kit would add flags for every kit option and no behaviour.
  Releases are cut with `make release`; the guard accepts any `vX.Y.Z` as
  the first release.

## Decided in implementation, step 7 (selection and copy)

The client took the whole screen and the mouse with it (cell motion
tracking, for the wheel and the row click), so nothing on the screen was
selectable: the terminal's own selection cannot reach a program that has
the mouse, and which modifier bypasses mouse reporting (shift in xterm,
option in iTerm2) is the terminal's choice, not the client's. The client
selects itself.

- **A left drag is the client's own selection.** The press anchors a
  cell; motion with the button down extends the region, in reading
  order (whole lines between the first and the last, columns on those
  two, the topmost cell first whatever way the drag went); the release
  ends the drag and leaves the selection drawn. A click, a press and a
  release with no motion between, still selects the row under it and a
  second click on that row expands it, as before: only the release acts,
  so a drag never selects a row.
- **The region is of the frame, not the model.** The selection is cut
  from the lines the last `View` rendered, so it covers anything on the
  screen — the conversation, the panes, the tree, the status line — and
  not the conversation's rows alone. Cutting a rendered line at display
  columns keeps the escape sequences where they sit (they carry no
  width), and a wide rune or a combining mark cut at its boundary stays
  whole.
- **Copy is a choice, ctrl+c, as a desktop's copy.** The terminal's own
  copy chords (Cmd-C, Ctrl-Shift-C) are the terminal's, for the
  terminal's own selection, and never reach the client; ctrl+c is the
  one copy key the client sees. With a selection drawn it sends the
  region's plain text to the clipboard with OSC 52, the one channel a
  program in the alternate screen has to the clipboard (it works over
  ssh too), and drops the selection, so the next ctrl+c is the interrupt
  again: a selection makes the first ctrl+c the copy and the second the
  abort or the quit, the rhythm a second ctrl+c already had; while a run
  goes the copy still comes first, or it would be unreachable mid-run.
  A signal from outside (SIGINT, SIGTERM) always interrupts. The copied
  text is the region's plain text, escape codes stripped and each line
  trimmed of the padding the layout adds, so a dragged status line
  copies its words, not its spaces, and the status line says "copied".
  A terminal that does not take OSC 52 (iTerm2 needs "Applications in
  terminal may access clipboard" on) silently copies nothing; the note
  is still "copied", since the client cannot ask a terminal whether it
  took the sequence.
- **The selection stays drawn**, reversed like a terminal's own, until
  the next key or the next press. It is not cleared by the frames under
  it: a streaming conversation reflows under the selection, as a
  terminal's own does.
- **Where a copy goes is the host's.** `tui.WithCopier` sets it
  (without it a selection is drawn but nothing is copied, which is what
  a test wants) and `tui.Clipboard(w)` is the copier over the writer the
  program renders to: the OSC 52 sequence is a command the terminal
  executes, not output, so writing it beside a frame cannot corrupt the
  frame. `console.Run` passes the program's own output writer, or
  standard output, so an embedder's test sees the sequence in the buffer
  it reads.
- **Not done.** A selection that scrolls the viewport when the drag
  reaches the screen's edge, and extending one with shift-click, are not
  there.
- **Later: the selection is held on the text.** Held on the screen, a
  selection on the conversation lost its text as soon as a run
  streaming below scrolled the conversation up, and ctrl+c copied
  whatever had come under it. An end of the selection on the viewport is
  now kept as a line of the viewport's content, so the selection moves
  with its text (a run streaming, the wheel), is drawn only where the
  viewport shows it, and a selection with both ends there copies from
  the content, the part scrolled out of sight too. An end anywhere else
  (the status line, the panes, the input) stays a line of the screen,
  and a selection with one there is cut from the frame as before. A
  line number follows a scroll and text added below, not a row inserted
  above (the prompt's row landing after the answer started streaming,
  in the first moments of a run) nor a rewrap at a resize: those move
  the text and leave the selection. Holding an end by its row and a line
  within the row would cover them.
- **Later: copy and paste follow the OS.** Ctrl-C (with a selection)
  and Ctrl-V were the only chords, which no macOS hand reaches for.
  The defaults are now Cmd-C and Cmd-V on macOS and Ctrl-Shift-C and
  Ctrl-Shift-V elsewhere (`runtime.GOOS`); Ctrl-C with a selection drawn
  and Ctrl-V stay, since every terminal passes them on. Bubble Tea
  always asks for the kitty protocol's key disambiguation and xterm's
  modifyOtherKeys, which report Cmd as super and Ctrl-Shift-C apart
  from Ctrl-C; a terminal that speaks neither ignores the request, so
  nothing more is asked (`View.KeyboardEnhancements` stays zero). Many
  terminals keep these chords for their own copy and paste and never
  pass them on; their own paste still arrives as a bracketed paste, and
  a modifier-drag (Shift on most Linux terminals, Option or Fn on
  macOS) still bypasses mouse reporting for their own selection, which
  the keys screen says. A copy chord with nothing selected does nothing.
  `console.WithCopyKeys` and `console.WithPasteKeys` (and the tui
  options of the same names) take other chords in Bubble Tea's key
  names; none keeps the OS's.
- **Later: the Ctrl-Shift-C caveat asks about modifyOtherKeys too.**
  The keys screen's note that a terminal may send Ctrl-Shift-C as
  Ctrl-C showed whenever the kitty query went unanswered, so on an
  xterm-style terminal that speaks only modifyOtherKeys (which Bubble
  Tea turns on, and which delivers Ctrl-Shift-C apart) it was wrong.
  `Init` now also sends `ansi.QueryModifyOtherKeys`; any answer
  (`uv.ModifyOtherKeysEvent`, which Bubble Tea passes through
  untranslated, so ultraviolet is a direct dependency), a kitty answer,
  or a Ctrl-Shift-C arriving drops the note. Any mode counts: the query
  can be answered before Bubble Tea's first render turns mode 2 on.
- **Later: ctrl+c cancels, the second exits.** Ctrl-C aborted only
  when the view said a run went, so with a prompt sent and its run not
  started, an input queued, calls waiting on an answer or an abort under
  way it quit at once. Now anything in flight makes the first ctrl+c (or
  `InterruptMsg`) the cancel: an Abort when a run goes or is about to,
  the submit lines and steers the client has not handed on dropped, and
  the note "ctrl+c again to exit". The second exits while armed, which
  lasts until no run or abort goes and three seconds more; any other key
  disarms it. Idle with nothing in flight it quits, as before.
- **Later: the first ctrl+c drops the agent's queue too.** Inputs the
  agent had queued stayed queued, since `agentturn.Control` had no way
  to drop them, and the next run took what the person meant to cancel.
  agentturn's `Dropper` (`DropQueued`, offered by `*agentturn.Agent`,
  agentkit's Control through the recorder, which writes an
  `agentturn:dropped` entry, and `front/control`'s Client) does, so the
  first ctrl+c sends a new intent, `client.Drop{}`, ahead of the Abort,
  on one command, in that order: a steer delivered behind a run starts
  a run of its own once that one ends, which an Abort landing first
  would let happen. It goes whenever anything is in flight, not only
  when the view lists queued input, since the view lists what the
  record holds and a steer just handed on, or one on an agent with no
  recorder, is on the agent before or without its entry; a drop of
  nothing is nothing. `Direct` answers it with the control's
  `DropQueued` when it is a `Dropper`, and with nil when it is not or
  the server answers `control.ErrNoDrop`: there is nothing the user
  could act on. The queued list stays the record's: the view skips the
  queued entries an `agentturn:dropped` entry on the head's path names
  (agentturn/session's `DroppedNS`, `Dropped`, an interim member), so it
  clears when the drop is written, and a session read later lists
  nothing the drop withdrew. The live `QueueDropped` event changes
  nothing in the view; what it reports lands as the entry.
- **Later: the mouse acts in the area it starts in.** The wheel went to
  the conversation wherever the pointer was, so a wheel over a long
  input scrolled the conversation, and a drag selected in reading order
  across any rows, so one started in the input ran up into the
  conversation and copied the prompt and the bars with it. An event now
  acts in its area, from the last frame: the viewport, the input, or the
  rows around them. A drag in the input is the textarea's own selection
  (bubbles v2.2), held to the input's rows: it moves the cursor, typing
  replaces it, and ctrl+c copies its plain text without the prompt or
  padding. A drag anywhere else is the client's, held to the rows of the
  area it started in (it runs to the area's edge when the pointer
  leaves). The wheel over an input taller than its rows scrolls the
  input and only it, even at its top or end, so the conversation never
  jumps under a pointer resting on the input; over an input that shows
  all of its value there is nothing to scroll and the wheel scrolls the
  conversation, as a page scrolls under a field that cannot. On a
  permission or a question the input is off: a drag on it selects
  nothing, a click only leaves the rows. No mouse event reaches the
  textarea as a key.

## Decided in implementation, step 9 (clicking into things)

- **A click acts on what the last frame showed under it**, as the row
  click did: on a row it selects the row and again expands it; on an
  item of the tree it selects the item (the tree records each item's
  line as it renders) and again opens it, the same path as Enter; on the
  input it leaves the rows, as Esc does (the cursor and its pane go),
  and puts the input's cursor on the cell clicked. A drag is still a
  selection and never any of these.
- **The input's cursor goes to the rune under the pointer.** Past the
  text of a row it goes to the row's end; past the end of a row that
  soft-wraps it stops on the space the row wrapped at, since a cursor
  after it is on the next row. On a permission or question waiting for
  y or n the input is off and the click only leaves the rows.
- **The textarea's scroll is read from the frame.** (Superseded by
  bubbles v2, which keeps the scroll on the cursor as it updates and
  says where it is: see "Bubble Tea v2".) A value taller than
  the input's five rows scrolls inside the textarea, which does not say
  where; nor can the scroll be worked out from the keys, since the
  textarea clamps it against the content it last rendered, and when it
  renders is the program's frame rate (right after a paste it still
  shows the first rows, with the cursor below them). So the click
  matches the value's rows, wrapped with the textarea's own algorithm
  (the copy `wrapLine`), against the input's rows on the frame clicked;
  of two scrolls that both match (rows that repeat), the one showing
  the cursor's row. The cursor moves by soft-wrapped rows to the row
  clicked, which is shown, so the scroll does not move.

## Decided in implementation, step 8 (tool rows)

- **A collapsed call is one line.** The row of a function call showed the
  raw JSON of its arguments and three lines of its output by default,
  which for a coding session is the bulk of the screen: a read, a grep
  and a bash are most of what a model does. Collapsed, the row is now
  the tool's name and its arguments compact — the `key=value` pairs of
  the arguments object, sorted by key, each value clipped to 60 runes so
  the content of a write never takes the line — with the state suffix
  only while the call has not ended, and a hint of how many lines the
  output holds. The output is behind Ctrl-O or a second click on the
  row, which show the raw arguments and the whole output as before. A
  running call keeps a progress tail under the row's line — the last
  lines of what the tool reported, five by default, and all of them
  expanded — so a tool that streams its output (a running bash) reads
  live; a call that has ended shows only the count.
- **The arguments' key=value form is the client's, not the tool's.** The
  client knows no tool; it knows the arguments are a JSON object. A tool
  that wanted its own line (the command alone, say) would need a
  per-tool renderer, which the client would then have to grow per tool,
  and dax's print front has shown the generic form is readable enough.
  (Superseded: the embedder grows them, not the client. See "tool
  renderers".)

## Decided in implementation, Bubble Tea v2

- **The toolkit is Bubble Tea v2**: `charm.land/bubbletea/v2` v2.0.10,
  `charm.land/bubbles/v2` v2.2.1 and `charm.land/lipgloss/v2` v2.0.6,
  under their new module paths. bubbletea v2.0.10 requires Go 1.26, so
  that is the floor now (v2.0.9 was the last on 1.25). No exported name
  changed: `console` never showed a bubbletea type, so an embedder that
  uses bubbletea v1 itself builds beside it.
- **The screen's modes are the view's.** v2 drops the program options
  for the alternate screen and the mouse; `View` returns a `tea.View`
  that asks for both on every frame. `console.WithWindowSize` is
  bubbletea's `WithWindowSize` now, rather than a size sent once the
  program runs. A program whose output is not a terminal and that was
  given no size reports 0x0 at its start, which the model takes for no
  size and keeps waiting on.
- **A paste is not a key.** v1 delivered a paste as a key message, so it
  went the way of keys; v2 has `PasteMsg`. It reaches the input only on
  the conversation and not read only, and it never answers a question
  or a permission: while one waits for y or n the input is blurred and
  takes nothing, until a refusal's reason is being typed.
- **The input's scroll is the textarea's.** bubbles v2 keeps the
  textarea's scroll on the cursor in every Update and says where it is
  (`ScrollYOffset`); the program draws after every Update, so at a click
  it is the scroll of the frame clicked on. The matching of the value's
  rows against the frame is gone. One quirk is the textarea's: rows
  deleted from the end leave the scroll where it was, with blank rows
  under the value, until the cursor moves up past them; the click lands
  on what is drawn.
- **Styles are always written; the program fits them.** lipgloss v2 no
  longer asks the terminal what it can show: a style always writes its
  escape codes, and bubbletea fits the colors to the terminal it writes
  to. The tests read the screen with the codes stripped. The textarea's
  styles depend on a dark or light background, which the model asks the
  terminal for at its start.
- **The tests that run the program read a terminal's screen.** v1
  redrew a changed line whole, so a test over a pipe could look for a
  word in the bytes written. v2's renderer writes only the cells that
  change between frames (moving the cursor, inserting characters), so a
  word streamed over two frames is seldom whole in them, which failed CI
  and passed locally by the timing. Those tests (`console`'s and
  `TestRunsUnderARealProgram`) now write the program's output into
  `internal/termtest`, a terminal emulator from `x/vt`, and read its
  screen; the clipboard, a command and not something shown, is still
  read from the bytes. This is the first testing dependency (step 3 had
  none). `x/vt` has no tagged release and is required at a
  pseudo-version; it is charm's own, built on the ultraviolet already
  in the graph, and only `internal/termtest` imports it, so a library
  build does not compile it. The terminal makes a newline a carriage
  return and a line feed, as a line discipline's ONLCR does: a program
  whose input is not a terminal takes its output to be cooked and moves
  to the start of a line below with a bare newline, which an emulator
  taking it literally drew a line's width over, when a frame's diff
  happened to use it.

## Decided in implementation, the run line

- **The turn has a line of its own; the status line is the session's.**
  The run's state left the status line for a run line above the input:
  its words in color, the current turn's figures after them, and a
  spinner in place of its dot while the run goes. The status line keeps
  the session's figures (tokens, cost, model, turn, session). The run
  line's figures say how much of the turn's input was cached once any
  was, "(19s · 98.0k↑ 1.2M⚡ / 534k↓)", in the notation the tokens
  segment uses (new input, then cached; before that "1.3M↑ (1.2M⚡) /
  534k↓" and, until v0.0.34, "1.3M↑ = 1.2M cached + 98.0k uncached /
  534k↓"). A tool
  call in motion carries the run line's spinner in its dot and the run
  line's color.
- **The spinner turns in the dot, not at the right edge.** The eye is on
  the bottom left, on the run line and the input, so a spinner at the
  far right was seldom seen. A frame is one column, as ● is, so the
  words after it hold still; a call's dot becomes ○ when it ends, and
  the run line's when the run does.
- **While the run goes, the run line says what it is doing.** The
  spinner says the run is moving, so the word "running" said nothing
  more; the word is now the loop's phase, read from the live view in
  the TUI with nothing new in `view` or the contract: "running read"
  (or "running 3 tools") while a tool runs, "calling read" while the
  model's call is streaming or not dispatched yet, "writing" while a
  message streams, "thinking" while reasoning does, "retrying" after a
  failed model call, and "waiting" otherwise, on the model. They are
  taken in that order when more than one holds. Only the conversation's
  calls count, not a call's children. The phase comes after the figures
  so that, as it changes, the figures stay put; "aborting" takes its
  place, and idle and requires action are as they were. A phase as short
  as one frame shows for that frame: nothing holds a word on screen.
- **The turn's figures are the record's.** `view.Model.Run` (of the new
  exported type `view.Run`) is the last run whose start entry is on the
  viewed line: when its start and end entries were written, and the
  usage of the model calls after the start, counted as `view.Usage`
  counts a line's. The run line shows them as "(19s · 1.3M↑ / 534k↓)"
  while the run goes and while it waits on a permission, with the clock
  stopped at the end entry. A run whose start entry has not landed yet
  shows none rather than the run before it's, and the tokens move when
  a response entry lands, not as the stream reports them: the live
  stream carries what is not committed yet, and usage is committed with
  its response. Idle, there is no current turn and the line says so
  alone.
- **The session's time is its time working.** `view.Model.Worked` sums
  the line's runs that ended, each from its start entry to its end
  entry; a run with no end on the line (one whose process died) adds
  nothing. The status line leads with it as "time 4m12s", the current
  turn's time so far added while it goes, so it moves with the run
  line's clock. Wall time since the session began was the other
  reading; it grows while idle and spans days for a resumed session,
  which says little about the session.

## Decided in implementation, markdown

- **The assistant's messages are markdown, drawn.** Models write
  markdown; shown as source, a reply is its asterisks, fences and
  pipes. An assistant message is now rendered: CommonMark with GitHub's
  tables, task lists, strikethrough and bare links. What the user typed
  stays as typed, and reasoning and tool output stay plain.
- **glamour draws it.** glamour v2 (charm's renderer, on lipgloss v2)
  is the renderer, with its dark or light style by the background the
  terminal reports. A renderer of the client's own over goldmark was
  written first and dropped: it differed from glamour mostly in not
  writing a link's address, and glamour brings code highlighting
  (chroma) and leaves the client no renderer to keep. The price is the
  weight: chroma, bluemonday, goldmark, goldmark-emoji, regexp2,
  gorilla/css, douceur and x/net come with it. The goldmark, x/text and
  x/net glamour asks for have advisories govulncheck finds reachable,
  and are required at versions past them (goldmark v1.8.6, x/text and
  x/net at their latest).
- **glamour's style, fitted.** The changes from its defaults are few:
  no margin and no blank lines around the document, which sits under
  its row's label as any row does, in the terminal's own text color; no
  "##" before a heading (the markup glamour keeps by default: H1 is
  still its bar, H2 is underlined, the color and weight do the rest);
  inline code a gray a shade off the text (250 dark, 238 light) on
  glamour's background rather than its red (superseded: an accent, see
  "the conversation's look"); and a quote's bar `▎`, one
  column, where glamour's `│ ` is two in the one column it sets aside
  for it, which ran a quote's lines a column over and broke them.
- **What the client does around it.** Tabs are expanded to four-column
  stops before glamour sees the source, since it keeps a code block's
  tabs and a cell renderer cannot measure them. The blank lines glamour
  writes before and after are dropped, and the spaces it pads the last
  line to the width with, where a streaming row's cursor goes.
- **What glamour does that stays.** A link is its text and then its
  address, both an OSC 8 hyperlink. Every line is padded to the width
  with styled spaces, and every token styled and reset on its own, so a
  line cut by the viewport or a selection leaves no style open. Inline
  code is padded with no-break spaces, which a copy carries. Its
  limits stay too: a wrapped list item does not hang under its text, a
  code line too long for the width wraps to the left edge rather than
  the block's indent, and a hard line break (two spaces, a backslash)
  is joined like a soft one.
- **Rendered once per state.** The conversation is laid out on every
  spinner frame, and glamour is slow to build and to run. A renderer is
  built once per width; what it rendered is kept by source and width,
  and a layout keeps only what it asked for, so the spinner renders
  nothing and a streaming message leaves only its last state behind.
- **Streaming markdown is markdown so far.** An unclosed fence is a code
  block to the end, a `**` not yet closed reads as asterisks until it
  is, and a paragraph's trailing space is not drawn, so a word streaming
  in sits against the cursor.

## Decided in implementation, queued input

- **A steer is on the record before the run takes it.** `Control.Steer`
  used to call the agent's `Steer`. The recorder writes that queued
  event as a queued entry only at the run's next event, and the message
  itself reached the record when the run appended it, after the tool
  batch. A steer typed during a quiet tool showed nothing until then.
  The native backend's `Steer` now goes through the recorder's `Queue`,
  which writes the queued entry durably before it hands the item to the
  agent, so the entry is in the store when `Steer` returns.
- **`Steer` returns an error and takes a context.** It is now
  `Steer(ctx, items...) error`: an item whose queued entry cannot be
  written is not queued, and the error says so. The context carries a
  trigger (`agentturn.ContextWithTrigger`), written as what brought the
  input in; nothing else is read from it. Embedders change with it.
- **What waits is the record's.** `view.Model.Queued` (of the new
  exported type `view.Queued`: the entry, its mode, its item) is
  `agentsession.Queued` over the path to the record's head: the queued
  entries no item entry names in `QueuedFrom` and no run end has closed.
  The item that drains one names it, so the input leaves the list in
  the same step its row appears: shown once, and never neither. It is
  read on the path to the head, not the viewed line, which runs on
  through the bookkeeping behind its item and could hold a queued entry
  that an item further on took. No live event is needed: the agent's
  `Queued` event comes no sooner than the entry.
- **An input a run did not take stays listed.** A steer that arrives
  past the run's last drain waits for the next run. The run's end
  closes its queued entry, and the recorder writes it again after the
  end for an input the agent still holds, so the list shows it, except
  for the one step between those two entries.
- **What was queued is delivered, abort and quit included.** A queued
  input is part of the history, and replaying or forking a session is
  cheap, so nothing the user sent is dropped. An abort leaves the
  agent's queues alone, and the next run takes the input after its
  prompt. A quit ends the agent's queue, which lives in memory, but the
  record still owes the input, so `native.New` hands the agent what the
  session owes (`Recorder.Requeue`), on a resumed session and on a
  fork's base. The next run takes each input as the first process would
  have, and the item names the queued entry written before the quit.
  Without this, the list would show an input the agent did not hold,
  and the next run's end would close it unsent. `New` has to be called
  before the agent's first run, as the recorder's attach already had
  to be.
- **The TUI lists it over the input.** Under the run line, one dimmed
  line each: "queued: …", "queued for the end of the run: …" for a
  follow-up, "queued for the next run: …" once no run goes; three at
  most, the rest counted. A steer is written in a command, off the
  program's goroutine; one command per steer pops the oldest under a
  lock held across the write, so steers reach the record in the order
  typed. A steer that fails puts its text back in an empty input and
  shows the error. An input cannot be taken back out of the queue:
  agentturn has no unqueue.

## Decided in implementation, tool renderers

Issue #25. A coding session is mostly tool calls, and the key=value row
reads a command, an edit or a read as the JSON the model wrote.

- **The render never reaches the tool or the agent.** Pi and Claude Code
  draw a call with code the tool carries, run in the process beside it.
  That cannot work here: the client draws from the record, which may be
  a session months old, a branch being viewed, or a store another
  process writes, with no tool to ask. And it must work for a tool that
  knows nothing of the client, an MCP server's. So a tool describes
  nothing and nothing is recorded for display.
- **A renderer reads the record's facts about a call.** `view.Call`
  already held the name, the arguments, the state, the progress and the
  output, from the record or the overlay. It gains `Schema`: the tool's
  parameters as the config in force at the call holds it
  (`Settings.Tools`, applied in path order), a live call taking the
  config at the end of the line, nil for a tool the config does not name
  and for a child call, which another agent's tools made. With it a
  renderer can tell its tool from another of the same name (an old
  session, an MCP server's prefix) and decline. Pre and post are one
  thing: what a renderer can say from the arguments alone, before the
  output exists, and with the output once it does.
- **The embedder grows the renderers, not the client.**
  `console.WithToolRenderers(toolview.Renderers)` takes them by tool
  name; dax registers its own tools', and anyone can register one for an
  MCP tool. The client ships none: built-ins matched by the shape of a
  schema (a `command` string as a shell line) wait until two tools want
  the same one.
- **`toolview.Renderer` is a head and a body.** The head is what follows
  the name on the call's line; the body is what shows under it. Each can
  be declined (`ok` false), and is: arguments still streaming, of another
  shape or for another schema. A declined head is the key=value form, a
  declined body the client's own (the progress tail, the line count or
  the whole output). A renderer that panics has declined. The dot, the
  name, the state, the dot (a spinner in motion) and the client's notes (a deferred call's
  question, why a call was blocked or cut off, the policy's verdict) are
  the client's always; the body sits between the line and the notes.
  Child calls are drawn by their tool's renderer too.
- **Lines with roles, not styled strings.** A renderer returns
  `toolview.Line`s of spans with a role (plain, dim, emphasis, added,
  removed, error), and the TUI styles them, so the colors, the width and
  the wrapping stay in `internal/tui/render.go` and a renderer serves any
  client that renders `view.Model`.
- **The raw arguments stay one keystroke away.** A renderer's head is
  the call describing itself through code the embedder wrote, and a
  decision is made on what will run. Expanded (ctrl+o) a call shows its
  head, then the raw arguments, then the body; the permission panel
  shows the arguments as given, untouched by any renderer.
- **Renderers run on every layout.** A layout is per spinner frame, so a
  renderer is meant to be quick and pure; nothing is cached for it.
- **Exported names added:** the package `toolview` (`Renderer`,
  `Renderers`, `Line`, `Span`, `Role` and its six values, `S`, `Text`,
  `Line.String`), `view.Call.Schema` and `console.WithToolRenderers`.
- **A bare renderer stands in for the name** (`toolview.Bare`, an
  optional interface with `Bare() bool`). The client draws the dot, the
  tool's name and then the head, so a shell renderer's `$ ls` read `○
  bash $ ls`. A renderer that is bare has its head replace the name on the
  collapsed line (`○ $ ls`): the dot and the state stay the client's, and
  a call whose head is declined, empty or panics is drawn with its name
  and key=value arguments as before, as is a call whose `Bare` panics.
  Expanded (ctrl+o) the name is drawn, since the raw view is where the
  person reads which tool will run, and the permission panel is not
  changed. Child calls follow their tool's renderer. Added name:
  `toolview.Bare`.

## Decided in implementation, submitted lines

- **The input is the embedder's.** What a submitted line means is the
  product's to say, not the client's: dax has commands of its own
  (model, reasoning, MCP servers, session info) that its REPL takes as
  slash lines, and a line typed into this client used to go to the
  agent whatever it said. `console.WithSubmit(fn)` hands each line to
  the program running the client, as `console.Line` (the text and
  whether a run was going), and `fn` returns a `console.Submit`: a
  prompt, a steer, or neither, with a reply shown over the input. The
  client gives a slash no meaning: a command is the product's, and so
  is how it is spelled. Without the option nothing changes.
- **The client still starts the run.** `fn` returns a decision rather
  than calling `Control.Prompt` itself, so the client sets its busy
  state before the run's first event, as it does for a prompt it starts
  on its own; the spinner, the steer queue and ctrl+c read it. A product
  that does more (switch the model, then prompt) does the rest in `fn`.
  A submission with both a prompt and a steer is refused: the line
  would reach the model twice. So is a prompt while a run goes: the
  agent would refuse it, and its refusal, ending like a run, would clear
  the busy state of the run that goes.
- **One line at a time, in order.** `fn` runs in a command, off the
  program's goroutine, since a product's command may block (starting an
  MCP server). A line submitted while one is with `fn` waits, and is
  handed over once the one before has been acted on, so a prompt the
  first started makes `Running` true for the second. Both show over the
  input ("sending: ...", "waiting: ..."), dimmed, since neither is on the
  record. An error is shown and the line given back to an empty input,
  as a failed steer's is.
- **A reply is not on the record.** It is the product's answer to its
  own command, shown dimmed over the input until the next line is
  submitted, at most a third of the screen (twelve rows), the rest
  counted. It never enters the conversation, which is the record's.
- **It outlives the contract.** The client is narrowing to a view of the
  record over agentturn's control contract (dax's
  `docs/plans/proposals/agentconsole-view.md`): `Run` taking a control
  and a record in place of a `Backend`. `WithSubmit` is an option of
  `Run`, not a method of the contract, and its prompt and steer go
  through whichever control the client drives, so it carries over
  unchanged; over a wire a product's commands are its own to send
  (agentturn's `front/control` commands), and the client sends nothing
  but what `fn` returns. The head move (`Control.ContinueFrom`) is not
  input and stays on the contract until the kit's control carries it.
  (It is an intent now: see "the view over agentturn's events, intents
  out".)

## Decided in implementation, the view over agentturn's events, intents out

agentconsole#33 and #34, from dax's
`docs/plans/proposals/agentconsole-view.md`. The client is the view and
is not the controller: it takes the record and agentturn's events in,
sends intents out to whoever controls it, and holds nothing it can act
on. What `client/native` and `client/kitbackend` did around a run is
agentturn's and agentkit's now.

- **Why intents.** dax drives every front through its own controller:
  `Drive` answers some questions by rule, its slash commands are its
  own, an answer is recorded as the person's, and `dax attach` forwards
  to `control.Dial`. A view that held an `agentturn.Control` would make
  each of those a wrapper around the control the view calls; with
  intents the product's controller is the one place they are decided,
  and the view is the same over any of them.
- **`console.Run(ctx, rec client.Record, src client.Source, act
  client.Controller, ...)`.** `tui.New` and `tui.Attach` take the same.
  `client.Source` is `Subscribe` and `State`, which an
  `agentturn.Control` has; the view names only the Source.
  `client.Backend`, `client.Control`, `client.LiveEvent` and its event
  types, `FromEvent`, `Question`, `Reply` and the two backend packages
  are gone. `Record` stays as it was: the view's own reading of the
  record.
- **Intents are plain values.** `client.Prompt{Items}`,
  `Queue{Mode, Items}` (a steer or a follow-up), `Abort{}`,
  `Answer{Answers}` (the permission panel's answers, the run's resume;
  `Answer{Calls}` since #41/#42, see "the permission panel's answers"),
  `Reply{ID, Answer}` (a question's answer, its Note the user's words)
  and `ContinueFrom{EntryID}`. A `client.Controller` is
  `func(ctx, Intent) error` and returns promptly: nil says the intent
  was taken, an error is a refusal the TUI shows. What happens next
  arrives as events and record entries, never as a return value.
- **The TUI keeps no runs.** Runs are not tea.Cmds that block on
  Prompt or Resume any more. Whether a run goes is the view's (the
  events, `Turn.State`), with one mark of the TUI's own: sent, from a
  Prompt or an Answer until the view shows a run started after it (its
  run ID moved) or the controller refused it. A run's error is the
  view's too (`Turn.Err`, from a run end with `ReasonError`), shown once.
  An abort is the `Abort` intent; aborting lasts until the view shows no
  run. `Drain` waits for the intents sent to be answered and for the
  source's State to say no run goes; `Run` sends `Abort` at exit before
  it drains.
- **`client.Direct(c agentturn.Control)`** is the default controller
  and the only call of a Control in the library packages. Prompt and
  Answer start `c.Prompt` and `c.Resume` on a goroutine under the
  intent's context and return once the run has started (a run_start
  seen through a subscription to c) or the call failed before starting
  (`agentturn.ErrRunning`, say); an error after the start reaches the
  view in the run's end. Queue, Abort and Reply are c's own.
  ContinueFrom goes to c when it has a `ContinueFrom(ctx, entryID)`
  method (agentkit's `Control` has) and is refused with
  `client.ErrNoHeadMove` otherwise. A run_start seen first may be
  another client's run, in which case a refusal of this one is lost; it
  is the price of returning before the run ends, and over one agent with
  one person at the keys it does not arise.
- **The view reads agentturn's events.** `View.Live` takes an
  `agentturn.Event`. The live stream is the Source's `Subscribe`, through
  `client.Live(ctx, src)`, which subscribes when called, copies each
  event in the subscriber (`client.Copy`) and queues without bound, as
  native's `Live` did. `Copy` clones items (the agent's accumulators)
  and leaves out what the view does not read and could be large: a run
  end's transcript, a request's input (its model is kept), an update's
  raw stream event, a response's output (its ID, model, status and
  usage are kept), a pending call's tool. A hidden item, a response end
  without its response and the loop's own bookkeeping events
  (`turn_end`, `queued`, `model_blocked`) are not copied, so not seen.
  A tool result is kept whole; the view reads its text.
- **Questions are agentturn's.** `Model.Questions` is
  `[]agentturn.Question`, deduplicated by ID, since a subscriber that
  attaches while one waits is sent it again; `QuestionClosed` takes one
  off. The TUI answers with a `Reply` intent: `y`
  allows, `a` allows with a note, `n` refuses with an optional reason,
  the typed words being the answer's `Note` either way. A nested
  call's question names the call (`AskedCall`) and, when its decision
  has one, the part asked about. A question with a form to fill
  (`Elicitation.Schema`) can only be refused here, and a URL question
  shows its URL.
- **Moving the head is an intent.** The tree's continue key sends
  `ContinueFrom` and shows a refusal: `Direct` over a bare agent or
  over `front/control` refuses it until the head move is a command
  there.
- **The permission panel reads the run's end.** A pending call whose
  decision only held it beside another call's question
  (`ToolDecision.Held`) is not asked about while the live end of the
  viewed line's last run is in hand, on the live path and once the
  record's end entry has landed: the answers to the batch decide it,
  and agentkit's `Control.Resume`, behind `Direct`, releases it through
  the engine. This
  is the first part of agentconsole#9. Without that end (a restart),
  the record says it: agentturn/session marks the hold decision
  `agentturn:held` and keeps the subject as `agentturn:subject`, the
  view reads both off the hold, and agentkit's `Control.Resume` releases
  a held call from that decision (the rest of #9). A hold written
  before those members is asked about. The members are only Go
  constants in agentturn/session so far; agentturn's RFC should state
  them. A question
  shows its decision's `Subject`, the part of a compound call it is
  about, unless the reason names it already. A call
  dispatched before it was held (`PendingCall.Dispatched`, or a
  dispatch entry on the record) says it may have run
  (`Permission.MayHaveRun`). The answers leave as one `Answer` intent.
- **The stop cause is the turn's.** `Turn.Cause` is the live end's
  `StopCause`, cleared by the next run; the status line says "last run
  stopped: ..." for it, after "last reply withheld" which it does not
  repeat.
- **Steer and follow-up are `Queue`.** A steer is a `Queue` intent with
  `agentturn.QueueSteer`. `console.Submit` and
  `tui.Submission` gain `FollowUp`, queued with `QueueFollowUp`; a
  submission with more than one of a prompt, a steer and a follow-up is
  refused. `WithSubmit` stays as it was: the embedder decides what a
  typed line is, and the TUI turns the submission into `Prompt` or
  `Queue` intents. The queued entry is written before `Queue` returns by
  agentkit's `Control`; a bare agent writes it at its queued event.
- **`client.RecordOf(rec)`** is the glue left: a `Record` over a
  `session.Recorder`'s store, followed on the same store value, verified,
  with native's `Read` and `Refs`. Over a wire a store client is a
  `Record`, and `control.Dial` is a `Control`.
- **The binary drives a `Kit.Control`.** `cmd/agentconsole` builds a kit
  over the recorder it opened (`agentkit.WithRecorder`), attaches the
  recorder and hands `console.Run` the kit's control as the source and
  `client.Direct` of it as the controller. No library package imports
  agentkit; the tests do, and run the TUI through `Direct` over a kit's
  control, over a bare agent and over `front/control` in `httptest`,
  and with no agent at all: a source fed events by hand and a
  controller that keeps the intents.
- **Left for later.** A response's usage before its entry lands (the
  status line counts the record's alone, so a running turn's tokens
  appear once its response entry does) and a turn's inputs
  (`TurnStart.Inputs`, `Arrived`) have no place in the view yet; they
  are on the events the view receives when one is made.

## Decided in implementation, callee links

agentsession v0.0.24 (format 0.12) names a call's callee in another
system, reached over A2A, on a `subsession` or `peer` link (`url`,
`task`, `context`, and `session` only when the callee publishes one),
and records a cancel the caller sent as a later link of the same call
that names the callee's link. The relation follows the callee's
lifetime: a subsession is work the call started and ends, or asks to
stop, when it gives the call up; a peer's work outlives the call.

The links come from agentturn's session recorder once agentturn#252 is
released. Until then (agentturn v0.0.28), agentturn's `tools/a2a`
records a real A2A run's callee and its cancel as custom entries (`agentturn:a2a_callee`,
`agentturn:a2a_cancel`), which the client does not read, so the tree
shows no callee for it. The view is ready for the links and is tested on
sessions built by hand.

- **`view.Link` carries the callee.** Exported fields added: `URL`,
  `Task`, `Context` (empty for a subsession of this store) and
  `CancelSent`. `Rel` may now be `agentsession.RelPeer`, and `Session`
  is empty for a callee that published no session. Answered and the
  dispatch a link belongs to are not on `Link`: they are path readings
  (`Session.Callees`), and `Links` is the session's, on any branch; the
  call's detail pane shows them.
- **A cancel notice is folded into its link, never listed.** It marks
  the link its target names `CancelSent`, which says the cancel was
  sent, not that the work stopped: the caller did not wait. It marks
  only a link that landed before it, as `Callees` reads a path: a notice
  that comes before its link (the format and the store's append keep
  the link first, so only a foreign or re-pointed file has one) marks
  nothing, on the follow and after a reset alike. A notice naming a
  link of another relation is passed over, as `Callees` does, and one
  naming no link never shows: there is no link to mark.
- **The tree's mark is the session's; the call pane reads the viewed
  path.** `Links` is every branch's, so a link marked by a notice on
  any branch shows "cancel sent" in the tree, whichever branch is
  viewed: a cancel sent to work in another system was sent. The call's
  detail pane reads `Callees` on the viewed line, so for a link on a
  shared prefix whose notice is on another branch the pane shows no
  mark where the tree does. The view does not check that a notice is on
  a path through its link (the store's append does); a foreign file's
  notice on one branch naming a link only on another marks it in the
  tree, where `Callees` would not.
- **The tree says what each callee is.** A subsession of this store
  reads as before, "subsession: SESSION (call C)". A callee in another
  system reads "subsession at URL" or "peer at URL", with its task ("no
  task" when it answered without one), its call, its session or "no
  session to open"; a peer named by its session alone reads "peer:
  SESSION". Every subsession and peer label ends "cancel sent" when
  marked. A link that names no session reads "no session" in its place
  and opens nothing: Enter or a click says so on the status line and
  stays on the tree. One with a session opens it read only, as before,
  when the store holds it.
- **A call's detail lists its callees,** from `agentsession.Callees`
  over the viewed line: relation, URL, task, context, session, the link
  and the dispatch it belongs to, then "cancel sent" or "answered the
  call". The client has no pane for a link entry of its own: links are
  not rows.
- **The binary writes format 0.12.** agentturn/session v0.0.28 asks for
  agentsession v0.0.20 only; this release's floor of v0.0.24 is what
  raises every session the binary appends to to format 0.12, and an
  embedder that takes this floor (dax, by version selection) with it. A
  reader built on agentsession before v0.0.24 refuses those files.

## Decided in implementation, the record's new call and item facts

The sibling bump to agentsession v0.0.37 (format 0.20) and agentturn
v0.0.36 brought facts the record now carries; the view keeps each.

- **`view.CallReturned`.** A call with a `result` and no output ran;
  agentturn's `Pending` gives it as `PendingReturned` and `Resume`
  refuses an approval of it. The view lists it with `CutOff`, reason
  `returned`, `MayHaveRun` set, never among `Permissions`, and its row
  shows the result as its output.
- **`view.Call.Failed` and `Withdrawn`.** The failed call on the record,
  an open question until format 0.14, is the output entry's `failed`.
  A withdrawal (`reject` with `withdrawn` after a dispatch) is read as
  agentsession reads it, a hand-off never made; the row says so and
  keeps the reason.
- **`view.Row.CopiedFrom` and `LeftOut`.** A copied item is context made
  in another session. What the model is not sent is computed from the
  `omit` in force at the end of the viewed line
  (`agentsession.BuildContext`, only when the line holds an `omit`, and
  once per line: the view keeps it while the session, the tail and the
  line's length are the same, so a streamed delta builds nothing): an
  output sent as `agentturn.QuarantinedOutput` is
  `LeftOutQuarantined`, any other placeholder `LeftOutPlaceholder`, an
  item left out `LeftOutOmitted`. The live `QuarantineAdded` event is
  not read: the recorder writes its `omit`, and the record is the
  truth.
- **A steer does not go through `agentturn.Deliverer`.** Deliver waits
  until the run takes the steer, and the agent's queued event is held
  off by a quiet tool, so a controller built on it could not answer
  promptly: the TUI's ordered send of a second steer would wait out the
  tool call. `Direct` keeps `Queue` until a delivery that returns once
  it is accepted exists. (It exists now, agentturn's `Accept`: see
  "steer through Accept, and who claims the person's words".)

## Decided in implementation, a panel settles before it answers

- **A permission or question panel takes no answer for 500 ms after it
  opens.** Bubble Tea renders after each update, so "the panel was
  drawn" says nothing about whether the person saw it: a key already
  typed (a `y` mid-word of a steer) reaches the panel on the next
  update. The model notes when the panel on screen changed (a question's
  ID, a permission's call ID) and, inside the settle, puts a key in the
  input line where it was being typed, and drops Enter so the line is
  not sent beside the question. A reason or a note being typed is not
  held back. (Since the list of what is running, one gate at the moment of the
  key says all of this: below.) The settle and the clock are internal options of the
  model, 0 in the tests that press keys as soon as a panel shows.

## Decided in implementation, provenance

- **A composed message is not the person's.** agentturn v0.0.37 lets a
  host mark a message it composed (`WithProvenance`): the instruction
  layers, what sent it, its trust. The view carries it as
  `view.Provenance` (agentsession's `LayerRef`, `Trigger` and `Trust`)
  on a `Row` and a `Queued`, from the item entry's `instructions_part`
  and `trust` (a copied item's trust is its copy's, not a mark), from
  the queued entry's `agentturn:*` members, and from the live item
  events; the TUI labels the message with it in place of "user". A
  message with neither layers nor trust is the person's, whatever its
  `source`, which every input carries as the run's trigger. (Superseded
  by format 0.21's trigger kind `human`: see "whose words, and format
  0.21's queued members".)

## Decided in implementation, whose words, and format 0.21's queued members

agentconsole#49, on the bump to agentsession v0.0.38 (format 0.21) and
agentturn v0.0.38.

- **Whose words a message is, is agentsession's `WordsOf`.** Format
  0.21 defines one trigger kind, `human`: a person sent the input. A
  `user` message is the person's words under it, composed under any
  other kind or when it names `instructions_part` or `from_link`, and
  unclaimed with no trigger, which a reader must not present as the
  person's either. `view.Row.Words` and `view.Queued.Words` (exported,
  of agentsession's type `Words`) carry the reading, `WordsUnclaimed`
  for a row that is not a user message. `Provenance` is now what the
  record says of a message that is not the person's words (its layers,
  its source, its trust), or a trust label on the person's words; nil
  otherwise. A message whose trigger is a hook's, a schedule's or
  `control` (agentturn's front/control without `WithTriggerClaims`) now
  reads as composed, where before a source alone marked nothing.
- **The TUI labels by it.** "user" for the person's words, with any
  trust label after it; where it came from and "not your words" for a
  composed message; "user (unclaimed)", dimmed, for a message no
  trigger claims, as every message a host sends with no trigger is
  (the claim is the embedder's to make: see "steer through Accept").
  The queued list says where a composed input came from and a trust
  label, and nothing for an unclaimed one, since its line is not
  labelled as anyone's.
- **A live item reads as its entry will.** The item's source is the
  provenance's when it names one and otherwise the run's trigger
  (`ItemEnd.Trigger`), without the kind `human` for an item composed
  from layers or copied, as agentturn/session's recorder writes it, so
  the row does not change hands when its entry lands. An `item_start`
  carries no trigger, and its `item_end` sets the reading again. A
  drained input's `item_end` carries none either: its trigger rode on
  its queued entry, which the recorder writes before the drain and
  which stays on the path until the item's own entry lands. So an item
  with no trigger that a queued entry holds, matched by the item's ID,
  takes that entry's words and provenance, and the row does not change
  hands when its entry lands. An item with no ID is not shown live at
  all (the view keys the overlay by ID; a line the TUI sends has none),
  so it is the queued list's until its entry lands.
- **Queued members: format 0.21's first, the interim ones after.**
  agentturn v0.0.38 writes a queued input's `visible`, `trust` and
  `instructions_part` as 0.21's own members of the `queued` entry. The
  view reads those, and for each the entry does not carry the
  `agentturn:` member agentturn v0.0.37 wrote, as agentturn/session's
  recorder reads them back, then judges the words with `WordsOf` over
  what it read, so a v0.0.37 template queued under the person's trigger
  is composed. The interim members are named by their strings, since
  agentturn/session deprecated its constants.
- **`Queued.Copied` is the recorder's to read.** A copied input queued
  under the person's trigger is reported with `Copied`, and the
  recorder writes its queued entry without the kind `human`, so the
  queued list, which reads the record and not the live `queued` event
  (`client.Copy` drops it), shows it as not the person's. The view
  reads no live `queued` event: the entry lands no later.

## Decided in implementation, steer through Accept, and who claims the person's words

agentconsole#50, on the bump to agentturn v0.0.38 (agentturn#302,
#303) and agentkit v0.0.17 (`Control.Accept`).

- **A steer is a delivery the agent accepts.** `Direct` sends a `Queue`
  intent of mode steer through the control's `Accept` when the control
  is an `agentturn.Accepter`: agentkit's `Control` (which writes the
  queued entry, carrying `deliver`, before the agent accepts), front/
  control's `Client` (`POST /accept`) and a bare `*agentturn.Agent`.
  `Accept` returns once the items are queued; `Direct` drops the
  `Delivery`, whose outcome arrives as events and entries like any
  run's. A follow-up, and a steer to a control without `Accept` (a
  wrapper that embeds the `agentturn.Control` interface hides it), go
  through `Queue` as before. What changes for the person: a steer that
  misses the run's last drain is answered by a run the agent starts once
  that run has ended, where `Queue` left it waiting for the next prompt;
  an abort before the run takes it still leaves it queued, starting
  nothing (agentturn v0.0.38), and since agentturn v0.0.39 (#312) so
  does an abort that finds no run to stop because the run in flight had
  ended and the delivery's had not started yet: the delivery settles
  with `ErrAborted` and the items wait for the next prompt. `Direct`
  drops the `Delivery`, so nothing here reads that outcome. The issue's premise, that a second steer
  waited out a quiet tool, was `Deliver`'s, which `Direct` never used;
  with `Queue` and with `Accept` alike both steers are on the record
  while the tool runs, which a test over a bare agent and the TUI's
  queued-steer test check.
- **A run Accept starts ends only on an abort, so Run aborts twice at
  exit.** agentturn starts the run for a steer that missed the last
  drain on the context's values without its cancellation, so canceling
  `console.Run`'s context, its last resort at exit, does not end it.
  Run aborts, drains, cancels and aborts again (on a context without the
  cancel, so a host's controller takes it) before its last drain. With
  agentturn v0.0.38 the first abort stopped nothing when it landed
  between the run that ended and the one the delivery starts, and the
  second only narrowed that gap. agentturn v0.0.39 (#312) closes it: an
  abort after a delivery is accepted and before its run starts settles
  the delivery aborted and starts no run. The second abort stays, for a
  steer the agent accepts after the first one, whose run that abort
  could not reach; with no run and no delivery it does nothing. Before
  the first abort Run waits, at most a second (`tui.Model.Settle`), for
  the intents the TUI sent in commands still in flight as the program
  ended, so a steer typed just before the quit lands first and the
  first abort reaches its run; without the wait the drain waited that
  run out and warned before the second abort ended it. A command the
  program never ran is never answered, hence the bound.
- **The person's words are the embedder's claim.** The view sends
  intents and holds no identity, so `Direct` puts no trigger on a
  context: a prompt or a steer sent through it alone is recorded with no
  trigger, unclaimed, and shown "user (unclaimed)". The embedder, which
  knows a person is at the keys, wraps its `Controller` and puts a
  trigger of kind `human` on a `Prompt`'s and a `Queue`'s context
  (`agentturn.ContextWithTrigger`), and the answerer on a `Reply`'s
  (`ContextWithAnswerer`). `cmd/agentconsole` does (`typedAt`, with
  kind `human`, source `terminal`), since every line it takes is typed;
  dax must do the same for terminal input (today it puts its
  `AtTerminal` trigger only on replies) and decide for its own slash
  commands, which may compose. A message the host composes
  from layers is recorded without the kind whatever the trigger, by
  agentturn/session. Over front/control the claim is the server's to
  grant (`WithTriggerClaims`). No library helper: one wrapper is a few
  lines and its identity is the embedder's.

## Decided in implementation, a policy replacement in the panes

agentconsole#51, on the bump to agentpolicy v0.0.20 (RFC 0001 draft
0.5, Grants). `Engine.SetPolicy(ctx, p, reason)` records the
replacement as a verdict of kind `replace`, its action the new
default's, its reason "replaced the policy" and the host's words after
a colon, and its `policy` member the default, the default's note and
the sources by name and hash.

- **A replacement ends the plain grants.** The rules `Engine.Grant` and
  `GrantOver` added joined the policy replaced, so the grants pane ends
  each as of the replacement's entry, "ended by the policy's
  replacement at ...", in the session summary and, for a call made
  before it, "ended later by ...". Grant sets (an activation's
  `grant_set`) stay. Internal to `inspect`: `Grant.PolicyReplaced`.
- **The replacement shows where the grants do.** The session summary
  lists each replacement on the line (the last eight, the rest
  counted), "policy: replaced at ENTRY, default D (NOTE), from SOURCES:
  REASON", and a call's detail the replacement in force when it was
  decided, the last before its last decision. The rules a replacement's
  record lists are not shown: its sources name where they are. No
  exported name: `inspect` is internal.

## Decided in implementation, the status line

agentconsole#31, reshaped 2026-11-04: a configurable status line, which
also carries the host's own segments (dax's executor line, #43's mode,
#7's model). Implementation, no RFC rule. The user's decisions: the
make-up is declarative (no command fed JSON, as Claude Code's is), the
styles are plain and powerline, and the line sits on top or at the
bottom.

- **`console.WithStatus(console.StatusLine)`.** New exported names:
  `StatusLine` {`Position`, `Style`, `Segments`, `Host`, `Colors`,
  `Window`, `Updates`}, `StatusPosition` (`StatusTop` "top",
  `StatusBottom` "bottom"), `StatusStyle` (`StatusPlain` "plain",
  `StatusPowerline` "powerline"), `Segment` {`Text`, `Color`},
  `SegmentColor` {`Color`, `Thresholds`}, `Threshold` {`At`,
  `Color`}, `BuiltinSegments()`, `DefaultStatusSegments()`; in `view`,
  `Model.LastCall` and its type `ModelCall` {`Model`, `Usage`}. Position
  and style are strings so a host's config file maps onto them as
  written; "" is the default. The names spell "Color", as Go and
  lipgloss do (renamed from "Colour" before the first release).
- **Left unset, the line is today's.** Without `WithStatus` (and with a
  zero `StatusLine`) the segments are the default ones in today's order
  (time, tokens, cost, model, retry, turn, session, verified, stopped),
  plain, on top, and say what they said: on the plain line a cost right
  after the tokens joins them with ", ", as before. One change: a line
  wider than the terminal now loses whole segments from the right (the
  notices around them stay) where it was cut at a column.
- **Built-in segments come from the view model alone:** time, tokens,
  cost (the `WithCost` price), model, context, retry, turn, session,
  verified (shows "unverified" only), stopped. `context` is the last
  model call's input tokens (`view.Model.LastCall`: the last response
  on the viewed line reporting usage, with its model, zeroed by a
  compaction or a branch summary after it, since the context's size is
  then unknown until the next call) over the window the host's
  `Window(model)` gives, then that call's new and cached input: "ctx 41%
  12.0k↑ 398k⚡" ("ctx 41% 410k↑" when none was cached); "-- ctx" before a
  call; "ctx 12.0k↑ 398k⚡" when the window is not known. The window's size
  is no longer printed (it showed "410k/1.0M"; v0.0.32 split the input,
  v0.0.33 dropped that, and the two figures are back here). The model asked for is the
  one the requests carry: the host's (`StatusLine.Model`) when it names
  one, else the record's (the turn's, then the config's), falling back
  to the call's. Between a switch and the next run the last call was
  made under the record's model and is measured against the host's
  window, the one the next request goes to.
- **Host segments are the host's state, read at each draw.** `Host`
  maps a name to `func() Segment`, called on the program's goroutine as
  the line is drawn; "" hides the segment and its separator. The host
  sends on `Updates` when a value changes and the program redraws
  without a key press (Run forwards each receive as a message until the
  program ends; a closed channel stops it). A host segment may not take
  a built-in's name. The console reads no product state.
- **Colors.** A color is what lipgloss takes ("1".."255", "#rrggbb").
  A host segment's own color comes first, then `Colors[name]`. A
  numeric built-in (context in percent, tokens summed, cost in dollars,
  time in seconds, turn, retry) takes the highest threshold its value
  reaches; context is green, yellow from 50 and red from 80 unless
  `Colors["context"]` is set. Plain: the line is reversed, and a
  colored segment's text is drawn in its color, which the reversal
  shows as its block. Powerline: each segment a block (its color, or
  bright black), U+E0B0 between blocks in the color of the one it
  leaves on the one it enters. A block's text is white on a dark block
  and black on a light one (#53): of the basic colors 0, 1, 4, 5, 8
  and 12 are dark, and 16 to 255 and `#rrggbb` are judged by relative
  luminance. 12 is xterm's #5c5cff, luminance 0.17, under the 0.179
  point where white and black contrast alike; 8 (#7f7f7f, 0.21) is
  over it but stays dark as vetted, so the uncolored block keeps 8
  with 15.
- **Position.** Top: the first row, as today, with the notices (the
  read-only banner, a stopped feed, the client's note) around the
  segments as before. Bottom: the last row, under the input's lower bar
  (under the hint on the tree, keys and read-only screens); the
  conversation then starts on the first row, and the notices take a row
  of their own just over the line while there is one, so the
  conversation's first row never moves as they come and go. A click, a
  drag's selection and its copy count rows from where the conversation
  starts (`vpTop`), and every change of the client's note lays the
  screen out again, since at the bottom it adds or takes away a row.
- **The host's model (#7).** `StatusLine.Model func() string` (a new
  exported name) is the model the host runs next. agentturn RFC 0001
  leaves a configuration's switch between runs to the host, and the
  config entry is written when the next run starts, so after a relaunch
  or a switch the record names the last run's model. The model segment
  names the host's, and while the record's (the turn's, then the
  config's) differs, the record's beside it: "B (record: A until the
  next run)"; once a run under B lands, "B". The segment's text is the
  name alone, with no "model " label. `Model` must
  return the name the requests carry (`Request.Model`, which agentturn
  records as the turn's model, not the provider's echo), or the two
  never agree and the record's stays beside it. The view gets no
  configuration of its own: the console compares two names, and the
  context segment's window is looked up for the host's model. The
  binary passes its `-model`.
- **The mode (#43).** The indicator is a host segment, not a field of
  its own: the host names it ("mode" in its `Segments`), returns the
  mode's name, and colors a mode that asks nothing (bypass) as a
  warning with `Segment.Color`. Shift-Tab sends a new intent,
  `client.NextMode{}`, which names no mode: the console knows none.
  `client.Direct` refuses it with the new `client.ErrNoModes`, since a
  bare agentturn Control has no modes; the embedder's controller
  handles it before Direct, moves to its next mode (agentpolicy's
  `SetPolicy(ctx, p, reason)`, a switch during a run applying at the
  next turn boundary, as dax#145's vetting says) and sends on
  `Updates`; the program also draws after the intent's answer, so the
  new mode shows either way. A refusal is shown on the status line, as
  the client's note "mode: ..." (where the mode is), not on the error
  line, and a mode taken later clears it. Shift-Tab works on every
  screen, as Ctrl-C does.
- **The prompt cache (`cache`).** New exported names:
  `StatusLine.CacheTTL func(model string) time.Duration` and
  `StatusLine.CacheBell`; in `view`, `Model.Cache` and its type `Cache`
  {`Refreshed`, `Used`}. The TTL is the host's (dax knows whether it
  asked for five minutes or an hour), asked for the model the context
  segment's window is; 0 or nil hides the segment, as does a line where
  no response reported cached input or cache-write tokens, so the
  segment says nothing of a provider that does not cache. The cache's
  last refresh is the line's last request's start: the last response
  entry's timestamp less its `latency_ms` (agentturn measures it from
  the request's last attempt's start to the entry's write), or the
  timestamp when no latency is recorded. A provider's window runs from
  when it processed the request, so a long streamed answer does not
  shorten the count. One that reports no cache figures still counts,
  since every request reads or writes the cache. While the record has
  no end for the run after that refresh, the countdown starts from the
  run's start when that is later: the run's last request may be in
  flight with its response unwritten, and a live end can beat the
  response's entry. It never starts from the moment the client saw the
  run going, which is later than the request. While a run goes and waits on no question the
  segment says "cache warm"; idle (a permission or a question waiting
  is idle: no request goes) it counts down, rounded up to the second,
  yellow from one minute left, and "cache cold" in dim gray after. Its
  number for thresholds is the seconds left. The segment says the
  cache's state only, no token figures: "cache warm", "cache 4m12s",
  "cache cold". The cached input is the `tokens` segment's, over the
  session's totals (`view.Usage` over the line, the calls the cost
  prices one by one), in the run line's notation: "14.0k↑ 398k⚡ / 9.1k↓",
  the new input (not served from the cache; cache writes are new), the
  cached input, marked ⚡ for the room the word took, and what was
  received down; "412k↑ / 9.1k↓" when nothing was cached. The
  figures are independent: the tokens segment has no short form, so a
  narrow line drops it whole (the cost is kept over it) and ↑ never
  means something else. (Until then "412k↑ (398k⚡) / 9.1k↓", ↑ all
  input and ⚡ a part of it, with a short form that dropped the cached
  part) (v0.0.34; until then "tokens 412k sent =
  398k cached + 14.0k uncached · 9.1k received", and until v0.0.33 "in",
  "new" and "out"). One mark, one scope: ⚡ is the session's,
  and the cache segment, which reads the last request, names no tokens.
  (Until v0.0.28 the cache segment carried the last request's split
  beside the countdown and the tokens segment the session's cached
  count in parentheses, so "cached" meant two scopes on one line.) Its
  threshold number is unchanged. On a line too wide for the terminal,
  detail is shed before segments: the rightmost piece with a short form
  left takes its next one first (the tokens' cached part, leaving
  "412k↑ / 9.1k↓"), and only then does the line drop whole segments
  from the right, except that the tokens go before the cost that prices
  them wherever the cost is drawn (v0.0.34): the cost is the figure a
  narrow line keeps, and the segments' order stays the user's. A countdown ticks the
  program once a second, timed to the second it shows, only while the
  segment shows time left: warm, cold or hidden, nothing ticks. The
  tick that finds it cold notes it once per refresh ("prompt cache
  expired: the next prompt resends the whole context (≈41.0k
  tokens)", the size the last call's input, left out after a
  compaction), with the bell if `CacheBell` asks; a session opened
  after its cache expired shows cold with no note. The note goes when
  the cache is warm again, unless another note replaced it. The
  segment sits in the default line after the model (context, which
  comes before it in `BuiltinSegments`, is not in the default line).
- **Later: a hook at the cache's expiry.** New exported name:
  `StatusLine.CacheExpired func()`, which dax wants for a herdr
  notification. It is called exactly when the expiry's note is shown,
  so once per refresh and never for a session opened cold, in a
  command beside the bell's, off the program's goroutine, so a host
  that does I/O in it does not stall a frame; nil calls nothing.
- **The terminal's title (`WithTitle`).** New exported names:
  `console.WithTitle(func(Title) string)`, `Title` {`Session`, `Model`,
  `State`} and `TitleState` with `TitleIdle`, `TitleWorking`,
  `TitleWaiting`, `TitleStopped`, `TitleError`. The host formats the
  title, since a multiplexer's pane (herdr, tmux) or a tab has its own
  room and the host its own name for the agent; the client gives only
  what it knows. Session is the ID: the view has no session title, and
  the host that names sessions knows the name. Model is the model
  segment's, the host's over the record's. Working is a run going;
  waiting is a permission or a question out (the run is blocked on the
  user); stopped and error are idle states after the last run, stopped
  for the stopped segment's causes and a withheld reply, error for a
  failed run (not an abort) or a stopped feed. Bubble Tea's
  `View.WindowTitle` writes it only when it changes and resets it at
  exit; the host's text goes through `view.CleanLine`, since an escape
  or a BEL in it would end the title's sequence. Without the option no
  title is written.
- **Refused at Run.** An unknown segment name, position or style, a
  host segment with a built-in's name or no function, a color for a
  segment that is neither a built-in nor the host's, and thresholds on
  a segment with no number make `Run` return an error before it starts
  anything, never a segment silently dropped or a mistyped name
  ignored. A color string itself is not checked.

## Decided in implementation, forks in the tree

- **Listing is an optional `client.Lister`.** `client.Record` follows
  and reads one session at a time; the tree also wants the sessions
  forked from it, which only a store can list (agentsession RFC 0003,
  List, the `parent_session` filter). `Lister` is
  `List(ctx, parentSession) ([]agentsession.Summary, error)`, the empty
  ID the followed session, separate from `Record` so a record with no
  store (a foreign agent's synthesized one) need not offer it. It
  returns summaries, not sessions: the header says what each is, and
  nothing is read whole until the tree opens one. `RecordOf` returns a
  `Lister` (a recorder's store always lists), capped at 256 sessions. A
  record that scopes what `Read` may read must scope `List` alike, or not
  offer it.
- **A listed session with a `base`, no `spawned_by` and no link is read
  as made from this one.** A header cannot tell a fork from a judge or
  a subagent (agentsession's `ListFilter`); only the parent's links
  can. Subsessions, children a host started and judges are reached
  through those links, and a listed session a link already names is
  not listed again; what is left is most likely a fork, and the tree
  says no more than that: "sessions made from this one", by their full
  ID (two forks made
  in one millisecond share the 8 characters the tree shows of other
  sessions) and the entry each was forked at, in a command when the
  tree opens, never from `Update`. A fork is a conversation of its own:
  it opens read only, and continuing from it here is refused as for any
  other session.

## Decided in implementation, input history and the editor

- **`console.WithHistory(past, record)`.** The host keeps the history
  file (dax's `~/.dax/history`); the client keeps the lines of this
  run beside `past` and hands each line sent to `record` as Enter takes
  it, before the submit function decides what it is, so a slash line
  and a line the host refuses are kept too. Up on the input's first row
  and Down on its last walk it, newest first; the draft is kept and
  comes back past the newest. A recalled line is only put in the input.
  Without the option Up and Down only move the input's cursor. A line
  may hold a secret, and the client does not judge which: `record` is
  where the host leaves out what it will not keep (its redaction rules,
  a slash command it knows takes a token); the walk keeps every line of
  this run in memory only.
  `record` runs on the program's goroutine, like a renderer, and must
  return promptly.
- **Ctrl-G edits the input in the user's editor.** `$VISUAL`, or
  `$EDITOR` when it is unset, split into words as a shell splits them
  (quotes and backslashes; no expansion), is run on a private file
  (0600, in a directory of its own, removed afterwards whatever
  happened, with the swap files an editor keeps beside it; undo files
  an editor keeps elsewhere, such as vim's undodir, and a directory left
  by a process killed during the edit are beyond it) while Bubble Tea's
  `tea.ExecProcess` suspends the program. What is saved goes back in
  the input, unsent. The editor must wait for the file to close (`code
  --wait`, not `code`). What the input held when a refusal's reason or
  a question's note takes it over comes back once the answer is sent or
  dropped, so a prompt composed in the editor survives a permission
  that came meanwhile. No editor, a failing editor, and Ctrl-G while a
  question or a permission is answered are said on the status line and
  leave the input as it was. The exec is an internal option of the
  model, so a test without a program runs the editor at once.

## Decided in implementation, the permission panel's answers

agentconsole#41 and #42, vetted against agentpolicy RFC 0001 (Grants,
Grant sets) and agentturn RFC 0001 (Pending calls and resume: an
answer's `Terminate`, `StopRefused`). Implementation, no RFC rule.

- **The panel sends what the person meant.** `client.Answer` is
  `{Calls []CallAnswer}`: per call its ID, a `Verdict`
  (`VerdictApprove`; `VerdictRefuse`, which lets the run go on;
  `VerdictStop`, which ends it), the person's typed `Reason`, and for
  an approval a `Grant` (`GrantOnce`, the zero value; `GrantSession`;
  `GrantSaved`) with the `Rule` the host offered. Before, the TUI built
  `agentturn.Answer`s itself, with its own refusal text: the control
  value, which left a product's controller no say in the words the
  model reads and no way to see an "always". The view sends intents,
  not controls.
- **`client.Direct` builds the control's answers.** `client.AnswerOf`
  is its default: an approval, or an output "The user refused this
  call." with " Reason: ..." after it, as `agentturn.Output` for a
  refusal and `agentturn.Refuse` (Terminate, so `StopRefused`) for a
  stop, each `By` "human" (the panel's keys are a person's, as before)
  and the reason on `Reason`. `client.WithAnswers(fn)`, a
  `DirectOption` (`Direct(c, ...DirectOption)`), puts a product's own
  answers in its place, so dax's `Refusal(callID, note, stop)` gives
  every front the same words (dax#150). A verdict of none of the three
  is refused. Direct makes no grant: a control has none to make.
- **The grant is the controller's.** dax makes it (dax#146): a
  `GrantSet` under `Kit.GrantScope` for the session, and for saved a
  rule in its own per-project source, then hands the Answer on.
- **The host offers the rule.** `console.WithGrantOffer(fn)` (and
  `tui.WithGrantOffer`): `fn(ctx, view.Permission)` returns a
  `client.GrantOffer{Rule, Saved}`; dax predicts it with agentpolicy's
  `Engine.Would`, which may run hooks, and over `dax attach` the
  prediction is remote, so `fn` runs in a tea.Cmd, once per call out,
  under a context that ends after two seconds. The answers are kept by
  call and forgotten with the permission. Until one with a Rule is in,
  the panel offers only "once". Not a field on `view.Permission`: the
  view is the record's and the events', and the offer is neither.
- **The keys.** y approves once; a approves with a session grant and A
  with a saved one, shown with the rule ("[a] always bash(go test:*)
  this session   [A] and save it", A only when `Saved`), the refusals
  then on a line of their own; n refuses and lets the run go on, s
  refuses and stops it, each taking an optional reason typed in the
  input. All four are dax's REPL's (a and A dax#146, n and s dax#150),
  so the fronts agree, and n changed meaning: it used to stop. The user
  chose a/A over g/G (2026-11-06) to match the REPL; a keeps meaning
  "allow with a note" on a question's panel, which never shows at the
  same time as a permission's.
- **A saved grant is confirmed.** A alone answers nothing: the panel
  asks "Save bash(go test:*) beyond this session?", Enter makes the
  grant and approves the call, and any other key, Esc or y included,
  goes back to the panel without answering. The confirmation is
  dropped before anything else reads the key, so a key the client takes
  first (Tab cycling the pane, Esc closing it, Ctrl-T, a click) does
  what it does and cancels it too; no Enter after it saves the rule. A rule kept beyond the
  session outlives the slip that made it (a stray Shift, Caps Lock),
  so it takes two deliberate keys; a session grant, which ends with
  the conversation, takes one. The confirmation is forgotten when the
  permission goes.

## Decided in implementation, a grant on a question

A host that makes agents is asked about their calls as questions, not
permissions, so a yes there could not cover the next one. Implementation, no
RFC rule.

- **`console.WithQuestionOffer(fn)`** (and `tui.WithQuestionOffer`):
  `fn(ctx, agentturn.Question) client.GrantOffer`, beside `WithGrantOffer`
  and asked as it is: off the program's goroutine, once per question about a
  call, under a context that ends after two seconds. A question with no call,
  or that asks for a form, is not asked about. The answer is kept by the
  question's key and forgotten with the question, never with a permission.
- **`client.Reply` carries the grant.** `Grant` and `Rule`, as `CallAnswer`
  has; zero means what a Reply meant before. They are not part of
  `agenttool.Answer`, which is all a control takes: `Direct`, and a control
  over a wire, answer the question once, so a server that knows nothing of
  grants reads a plain accept. The grant is the controller's to make, and one
  that makes it hands `Direct` the Reply with `Grant` and `Rule` cleared.
- **`client.ErrNoGrant`.** `Direct` given a Reply with a grant answers the
  question and then returns it: the person said yes to the call and to a
  rule, and must learn that only the first holds. It is no refusal, so the
  TUI shows it and leaves the question answered (`errors.Is`), where any
  other error of a Reply asks the question again. A controller that answers
  and then fails to make the grant wraps it. A refusal by the control is
  returned as it is. `CallAnswer`'s grant is still dropped without a word.
- **`client.GrantOffer.Label`** is shown in place of `Rule`, on both panels,
  cleaned and cut as a rule is; ctrl+o shows "label (rule: rule)". It is
  never sent back: `CallAnswer.Rule` and `Reply.Rule` are the rule.
- **No key without its text.** An offer with no rule, or whose shown text
  (the label, else the rule) cleans to nothing, offers no key on either
  panel: a key the panel does not show must grant nothing.
- **A client attached to a session elsewhere** shows an offer only where the
  program running the client sets the option; without it the panel is the
  plain one.
- **f, for the session only.** a is a question's "allow with a note" and
  stays it, so the grant has f, lower case alone. There is no saved grant
  here, whatever `Saved` says: what another agent asks is not a rule to keep
  for the project from one key.
- **The offer is part of what is asked** (`asking`), as a permission's is, so
  one that arrives late starts the panel's pause again and no key already on
  its way chooses on the new panel. An empty one changes nothing.
- **The choices break between one another** when the row is too narrow, a
  choice wider than the row going on indented, so no row of the host's rule
  reads as a choice. The rule is cleaned and cut as a permission's is, and
  ctrl+o on the call's row shows it whole.

## Decided in implementation, completion from the host

agentconsole#45. Implementation, no RFC rule.

- **`console.WithCompletion(fn)`.** `fn(ctx, console.Completing)
  []console.Completion`. `Completing` is `Before` (the input up to the
  cursor), `Word` (its end back to the last space or line break: what a
  completion replaces) and `Running`; a `Completion` is `Text`, put in
  place of the word, and `Help`, one line shown beside it. A struct of
  its own rather than `Line`: the host needs the word and where the
  cursor is, which a submitted line does not have.
- **The host decides what a word is.** The client asks about every
  word that ends at the cursor as it changes, and gives a slash or an @
  no meaning, as it gives a submitted line none ("submitted lines"): a
  slash command is the host's, and so are the paths, since the files
  may be in a workspace elsewhere. dax returns its commands with their
  help for a slash word at the input's start, and its workspace's paths
  for an @ word; nothing for any other.
- **Off the program's goroutine.** `fn` runs in a tea.Cmd under a
  context that ends after a second (a remote workspace can be slow).
  Each request is numbered, and an answer for a word since changed is
  dropped; the list for the old word goes as soon as the word changes,
  so Tab never puts a completion of another word in. There is no
  debounce: `fn` is asked on every keystroke that changes the word,
  prose included, and an answer slower than the typing leaves several
  calls in flight at once, so the docs require `fn` to be safe for
  concurrent use and quick to return nothing for a word it does not
  complete. A debounce would be the client's to add if a host needs it.
- **The list.** Over the input, under the submit lines, at most eight
  rows around the chosen one (a count past that), the chosen one
  marked, the help lined up in a column measured in terminal cells
  (`lipgloss.Width`), so a wide character does not shift it. Tab takes
  it, Up and Down choose (the history walk yields
  while a list is open), Esc closes it until the word changes. A word
  just completed is not asked about again, so a full completion does
  not reopen the list on itself; typing on (after a directory) asks.
  No list while a refusal's reason or a note is typed, on a read-only
  view or another screen. With no list open, Tab cycles the pane.
- **The empty word after a space is asked about.** A host with
  commands that take subcommands lists them before any is typed
  (`/mcp ` shows `add` and `remove`), so a command that is nothing
  without one does not leave the user at a blank. `Word` is then empty
  and `Before` ends in the space or tab. An empty input and the start
  of a line are not asked about: nothing there says what would follow.
  A completion whose `Text` ends in a space has started that next word,
  so Tab asks about it at once rather than leaving the list closed as
  it does after any other completion. What was last asked about is
  kept as `Before`, not the word: the empty word is the same text
  wherever it is. Until v0.0.24 a host was never asked about an empty
  word; one that completes only words it knows (a slash, an @) returns
  nothing for it as before.
- **`@path` is text.** The line is sent as typed. What an @path sends
  (the path, or the file's content) is the host's, in its submit
  function; the client reads no file.

## Decided in implementation, view follow-ups

agentconsole#47, from the fix batch review. Implementation, no RFC
rule.

- **The show-hidden switch.** `view.WithHidden()`, a `view.Option`
  (`view.New(...Option)`), and `console.WithHidden()`, which passes it
  through `tui.Attach(..., ...view.Option)`. With it the view lists
  what the record marks hidden from a person's view: a queued input
  with `visible` false (`Queued.Hidden`) and an item entry with
  `visible` false (`Row.Hidden`), the drained input among them. Each is
  the host's: a user message's `Words` is `WordsComposed` even under
  the person's trigger, and with no trigger at all (not "unclaimed": a
  message kept from the person's view is not one they sent), so no
  client shows it as their words. The TUI says "hidden, queued ..."
  over the input and "(hidden)" on a row, beside the row's other tag
  (copied, kept from the model, quarantined), never in its place. A
  hidden item has no overlay (`client.Copy` drops it) and is listed
  once its entry lands. A static option, not a key: a key would have
  to reach the view under the feed's lock, and no one has asked for
  one.
- **`Model()` concurrency.** Documented, not made safe: a View is not
  safe for concurrent use, Model included, since Model keeps the viewed
  line's left-out cache; a caller holds one lock over Record, Live and
  Model, as `tui.Attach` does (v0.0.15, 5053355).
- **Calls waiting on another branch.** The tree marks them.
  `view.Branch.Open` counts, for a branch the view is not on, the calls
  its line left owed an output: walking back from the line's end to its
  last run entry, an end's pending calls with no output after it, or,
  for a start with no end (the process stopped mid-run), the calls
  dispatched since with no output. The TUI adds "1 call waiting" ("N
  calls waiting") to the branch. 0 on the viewed branch, whose calls are
  `Permissions` and `CutOff`. The walk stops at the first run entry, so
  it is short for a branch with runs; a branch with none walks to the
  root, once per branch per step.

## Decided in implementation, a provider's refusal and a cut answer

agentconsole#54, on agentturn v0.0.40 (agentturn#314). Implementation,
no RFC rule.

- **A refusal part is shown.** `Message.Text` leaves out `refusal`
  parts, so a provider's refusal read as an empty assistant turn. A
  message's row now shows its text, then each refusal part after
  "refusal:", committed or live.
- **The end is the record's, under the conversation.** `view.Run`
  gains `Cause` and `Incomplete`, read from the line's last run: the
  cause its end entry names (a `stopped` end's ref, or an `aborted`
  end's after a response ended incomplete, which agentturn v0.0.40
  writes with the cause as ref; ref `incomplete` reads as
  `max_output_tokens`, as agentturn reads it back; from agentturn v0.0.41
  an answer ended incomplete with an empty reason ends so too), and,
  when the end
  names such a cause, the details of its last response entry when that
  ended incomplete, extension members included: a cut response whose
  calls ran before an abort or a failure ended the run is no cut
  answer. `view.Turn` gains `Incomplete`, the live end's
  `RunEnd.Incomplete`, cleared by the next run as `Cause` is. The TUI
  reads the record's end once the run's end entry is on the line and
  the live end until then, so a reopened session or a viewer that
  attaches late shows what the one that saw the run did. While nothing
  goes it writes the end under the last row: "the provider refused:
  content filter" with every extension member of the details
  (`anthropic.refusal_category: cyber`), or "the answer was cut at the
  model's output limit", also when another stop (the stop hook, the
  turn limit) followed the cut. The status line's `stopped` segment
  says "the provider refused" or "answer cut at the output limit", the
  record's cause first; a guard's stop names no cause on the record and
  is the live end's. A line too narrow drops the segment, and the
  conversation keeps the category. Each model's details are copies
  (`internal/incomplete`, which `client.Copy` shares).
- **`client.Copy` copies `RunEnd.Incomplete`.** The details and their
  extension members are the agent's.

## Decided in implementation, control characters in untrusted text

agentconsole#56. The rule, from its vetting: a client MUST NOT write
text it did not author (model, tool, provider, MCP-server and peer text,
and what the record holds of it) to a terminal with any C0 control
except newline and tab, with DEL, with a C1 control, or with a
bidirectional formatting character (U+061C, U+200E-F, U+202A-E,
U+2066-9). It removes each one before it styles or renders Markdown.
No RFC holds it; it is this plan's.

- **Why the renderer is not enough.** Bubble Tea v2's cell renderer
  (ultraviolet) acts on SGR and OSC 8 in any text, takes `\r` as a
  return to the row's start, and passes bidi controls through. It drops
  cursor moves, erases, titles and OSC 52 only because of its own TODO,
  which a dependency bump could undo. A `\r` in a call's policy subject
  rewrote the permission panel's "about:" line.
- **`view.Clean`, exported.** One function, dax's `internal/render.Clean`
  set, so dax imports it and drops its copy. It lives in `view` because
  `view` is what a client renders, and the TUI and `console` can both
  reach it (`console` imports `internal/tui`, so it could not live
  there). A removed character is dropped, as dax does, not shown as
  `^[` or a glyph: dropping the ESC alone leaves a sequence's body as
  inert text, and keeps a sequence cut in two by streaming deltas from
  working. A byte that is not UTF-8 becomes U+FFFD (a raw 0x9b is CSI to
  a terminal in 8-bit mode), which dax's copy did not do. A string with
  nothing to remove is returned as it is.
- **At each leaf, before styling.** The cleaning is where an untrusted
  string meets the client's styles: a message's text before glamour
  (glamour's own OSC 8 links and styles still render), refusals,
  reasoning, a call's name, arguments, output, progress, reason,
  verdict and withdrawal (the renderer is handed the call as recorded,
  and each span it returns is cleaned in `drawLine`), the run's end
  note, both panels (name, arguments, question, subject, URL, the
  host's rule), `m.err`, the status line's segments and notices (the
  feed's error, a viewed session's title), the tree's lines, the record
  panes' lines (cleaned when they arrive), `shortID`, and the queued,
  submit and completion lines. The model is not cleaned as a whole:
  the record keeps what was written, a pane or a copy of the transcript
  reads the view's strings, and the view stays the record's projection.
- **One row, one line: `view.CleanLine`.** Clean keeps newlines and
  tabs, which a leaf laid out as one row cannot: a `\n` in a policy's
  subject added an "about: harmless" line under the real one, and a
  multi-line provider error took rows `relayout` had not given it,
  pushing the input off the screen. `CleanLine` is Clean with each
  newline and tab as a space, exported beside it for dax. It is used for
  names, IDs (`shortID`), labels, the run-end note, a call's reason,
  `m.err`, the status line's segments and notices, the tree's lines,
  completions and the queued and submit lines. A panel's question,
  subject, address and the elicitation's message are one line each,
  wrapped under a two-column indent with the rows they wrap onto
  indented four, so no row of theirs reads as the panel's own, and cut
  to three rows (`panelRows`), so a long one leaves the input its
  place, ending "… (ctrl+o)": the call's row has the whole of it. A
  panel draws each run of white space in its fields, the arguments
  included, as one space (`panelText`), so 500 spaces between `ls` and
  `&& rm -rf ~/src` cannot push the tail past the cut. The hint is
  true for every field: the call's row, expanded, shows the whole of
  what its panel asks (`asks`, from the model's permissions and
  questions and the host's offers): the permission's question when the
  row's "? reason" does not say it, its subject, the rule offered, and
  each question the call asked, with the call it asks about, that
  call's subject and the address. Multi-line text keeps its lines where it is shown as a block:
  messages, reasoning, arguments expanded, outputs.
- **What the input keeps.** The person's input is the textarea's, whose
  sanitizer removes C0 and C1 controls from typing, a paste and a
  completion put in with Tab, but not bidi controls. So the model takes
  Clean's bidi set out of the input after every message the textarea
  takes (`dropBidi`, in `updateInput`), whatever its type: a typed key
  (an RLM key, an IME, a paste arriving as keys without bracketed
  paste) and a `tea.PasteMsg`. The cursor stays where the person's
  text puts it. ctrl+v is the model's, not the textarea's (whose own
  binding is off): it reads the clipboard in a command and hands the
  text back as a `tea.PasteMsg`, so it goes through `paste` and its
  `typing()` check when it arrives, and a clipboard answering after
  the person left the conversation does not fill the hidden input. What the model
  puts in itself does not pass through the textarea's Update, so a
  completion Tab inserts and every value it sets (`setInput`: the
  host's history, the editor's text, a refused line or steer given
  back, the draft) are filtered as they go in. A bidi override there
  would make the line about to be sent read as another. A test holds
  the filter's set to Clean's.

## Decided in implementation, the outline

The run of turns, what makes a call quiet and where a count is drawn
were changed later: see "the work block" below, which wins where the two
differ.

A coding session is long chains of calls whose outputs are empty: a
`mkdir`, a `cd`, a `git add`. Each takes a row and says nothing. The
user's decisions: summarize them by what ran, keep every call
reachable, and show the turn structure of the loop.

History. The first design grouped runs of quiet calls across turns, one
group slicing through several responses. The user found the layers
mixed: a turn's header ended up inside a tool block, and a turn number
went missing behind a group. The design below replaced it: levels
nested one in another, the same shape at every depth, nothing slicing
across.

The user first said a call is quiet when its output is empty. Short
outputs (an `ls`, a `git status -s`) then broke the structure, though the
model needs them and the person only when they look. So quiet is by
size: a short output is quiet and is counted in the summary, a long one
is loud and shown in full. The cutoff is 5 lines and 400 characters.

- **A layer above the rows, not a change to them.** `view.Model.Rows`
  stays one row per item, in the record's order, so the Open Responses
  view is as it was and every rule about the overlay and the record
  holds. `view.Outline(Model) []Block` is a pure, linear projection of a
  model: no state, no I/O, same input and same output. The TUI renders
  blocks; an embedder that wants the turn structure calls it too.
- **A turn is one model response and always has its header.** A
  `BlockTurn` holds the rows that share a `ResponseID` (the outputs the
  harness sent back for its calls following them) as `Items`, in order:
  a loud row to show in full (a message, reasoning with no call around
  it, a call that says something, any output of one), or a quiet run. A
  row with no response (a user message) is a turn block of its own,
  numbered 0, with no header. `Turn` counts the responses from 1 in the
  order they first appear.
- **A quiet call** has ended, its output is on the record, it did not
  fail, its output is short, and nothing about it needs the person. Short
  is at most 5 lines and at most 400 runes, after trimming whitespace
  (a trailing newline is not a line; an empty output is short), fixed
  constants with no option. A longer output is loud and shown in full as
  before, and so is a failed call whatever its output. Nothing about it
  may need the person: no question, no hold, no withdrawal, no cut-off,
  no policy verdict but proceed, whatever reason it carries (a rule that
  allows a call records one, "allowed by read"; a call with a reason and
  no verdict is read as proceed), no left-out mark. A row that is live,
  hidden or a fold is never quiet, so a running or waiting call is
  never hidden.
- **A quiet run** (`QuietRun`) is each maximal stretch inside a turn of
  quiet calls, their outputs and the reasoning around them, with at
  least one call, even for a single call. Order is kept: quiet, loud,
  quiet is a summary, a row, a summary. A run is shown as one line by
  default, the counts by tool name in first-use order and the lines of
  output it folded (`ran 3 bash · 6 lines out`, the part left out when
  there are none), or its tool's summarizer's line when every call is
  that tool's; the summarizer reads the calls with their `Output`, which
  on a quiet call is short, so it may show a first line. Expanded it shows its rows as they are drawn outside a run.
- **A run of turns** (`BlockRun`) is two or more consecutive turns that
  are quiet through and through: every item a quiet run, so no message,
  no loud row, no live row, nothing asked. It is one line, `turns 2–3 ·
  ran 2 bash, 1 read · 6 lines out`, with the same summary rules over all its calls.
  Expanded it shows its turns exactly as a turn is drawn outside a
  run: header, then its quiet summary line, itself expandable. One
  quiet turn alone is not a run: its header and its summary line. A
  turn with a message is never in one, so an intro text and a `mkdir`
  keep the header, the message and a `ran 1 bash` line.
- **Quietness is a row's.** A call row is quiet by its own state, never
  by its call ID: an ID may be reused (a provider's, a copied context) or
  empty. An output belongs to the nearest call row before it with its ID,
  in that row's turn, and an output with no such row, or a call with no
  ID, is loud.
- **Summaries are one line.** A quiet run's line and a run of turns' line
  are cut to the width, the text giving way to the hint, and never wrap.
- **A bare renderer's head and a pending call.** `toolview.Bare` drops the
  name from a call's collapsed line, so a call waiting for permission
  reads `◆ $ rm -rf x`. That is by design: the line is the call's own,
  and the permission panel, where the decision is made, always names the
  tool and shows the arguments as given; no renderer changes it.
- **Nothing is lost, no number goes missing.** Every row is in exactly
  one block, and expanding reaches every call. A run of turns stands for
  the headers of the turns it covers by naming the range, so every turn
  number from 1 to the last is on the screen as a header or inside a
  run's range, in any collapse state.
- **The TUI's header, folds and stops.** A header is one line of dim
  text, no rule, `turn 3 · 2 calls → 2 outputs · 1 failed` (the failed
  count in the error colour), or `turn 4 · answer`, with no blank row
  under it (the rows follow; a folded header, with nothing under it, is
  followed by the blank line every block has). It never wraps, and
  narrow, its end is cut. The counts read the whole turn through the
  outline. The model holds usage for the line and for its last call, not
  per response, so a header has counts only and invents no tokens or
  time. Ctrl-O or a second click on a header folds the turn to it
  (`▸ turn 3 · … (ctrl+o to expand)`); a turn with a live row, a call in
  motion or waiting, or a permission or question on one of its calls is
  never folded: the choice is kept, and the turn stays drawn until it
  settles, and a press on it says "this turn is still going" whether or
  not a fold was stored. A turn the record cut off (a call a run left
  unanswered) counts as waiting. A response whose rows are not
  contiguous (an output after a user message) has one header, at its
  first block, and counts over the whole response. The cursor's stops are the run's line, a turn's header, a
  quiet run's line and the rows, expanded quiet runs' calls included, so
  a call's output is one ctrl+o away on its row as ever. A row's stop is
  its entry; a line's is synthetic, `turn:<response ID>`,
  `run:<first response ID>` or `quiet:<first call's entry>`, the pane
  and the head move reading the entry (the first call's, the turn's
  first committed row). What
  the person expanded is kept by key so it survives growth: a turn's fold
  and a run of turns by the first response ID, and a quiet run by its
  calls: it is open when any of its calls' entries is in the set, so a
  run that grows at its front (an earlier parallel call ends and joins
  it) stays as the person left it, and one that splits or merges keeps
  the state of the calls it still holds; collapsing takes all of them
  out. The sets only grow, keyed by IDs a session does not reuse. A
  cursor on a row or a line that a collapsed line, a folded turn or a run
  of turns now stands for (a row, a quiet run's line, a turn's header)
  moves to the nearest stop that does, nearest first (quiet run, run of
  turns, turn), also when a fork's view opens on such a row; it is
  dropped only when nothing does. Copy of a collapsed run or line is that line, and of a header its
  text.
- **Summaries are the embedder's, with a fallback.**
  `toolview.Summarizer` reads the calls (`[]view.Call`: the tool's name
  and arguments, never the tool) and returns a line with roles, or
  declines; a panic is a decline. `Summarizers` is by tool name; a quiet
  run or a run of turns takes the summarizer of its tool when every call
  is that tool's, and the client's own line otherwise. For a run of
  turns the line is `turns 2–3 · ` and the summary.
  `console.WithToolSummarizers` hands them in, beside
  `WithToolRenderers`. The client ships none.
- **Exported names added:** `view.Outline`, `view.Block` (`Kind`, `Turn`,
  `ResponseID`, `Items`, `Turns`, `FirstTurn`, `LastTurn`, `Calls`,
  `Tools`, and `Rows()`), `view.BlockKind` with `BlockTurn` and
  `BlockRun`, `view.Item` (`Row`, `Quiet`, and `Rows()`), `view.QuietRun`
  (`Rows`, `Calls`, `Tools`), `view.ToolCount`, `toolview.Summarizer`
  (an interface with `Summarize(calls []view.Call) (Line, bool)`, as
  `Renderer` is), `toolview.Summarizers` and
  `console.WithToolSummarizers`.

## Decided in implementation, the work block

The user, reading a real dax session: the outline was still a column of
`turn N` headers with a command under each and nothing else, and an
edit's diff, which dax's renderer draws, was never on the screen. Two
causes. A turn joined a run of turns only when every call in it was
quiet, and a read or a command of more than five lines is not, so most
turns kept their own header over a one-line count. And quiet was by the
size of the output alone: an edit answers `edited x.go`, so every edit
that worked was folded, its diff two expansions away.

- **A run of turns is turns of work, not quiet turns.** `BlockRun` is
  two or more consecutive turns that each hold a call and no message of
  the assistant's: nothing in them is said to the person. A turn with a
  message is never in one, as before, so the turn where the agent speaks
  keeps its own header. A turn that only reasons is not work, and a live
  turn is, once it has a call.
- **A run is one header and its rows.** `turns 1–8 · 10 calls` (and
  `· 2 failed`), then the run's items in order, with no header inside
  it. The run's `Items` are cut over all its turns' rows, so a quiet run
  may cross from one turn into the next; `Turns` keeps the turns apart
  for a client that wants them. This is the first design's grouping
  across turns with what was wrong with it put right: the header names
  the range, so no turn number goes missing and no header sits inside a
  block of calls. One level of expansion is gone with it: a quiet run's
  line opens onto its calls.
- **The header folds the run.** Its stop is `turn:<first response ID>`,
  the same as a turn's, so a turn that becomes a run when the next
  arrives keeps the person's fold, and `run:` is no stop any more.
  Ctrl-O or a second click folds the run to `▸ turns 1–8 · 10 calls`; a
  run with something live or waiting is never folded, as a turn is not.
  A cursor on the header of a turn that joined a run moves to the
  run's.
- **A renderer may keep its tool loud** (`toolview.Loud`, an optional
  interface with `Loud() bool`, as `Bare` is). Its calls are never in a
  quiet run, however short their output: the row shows what the call
  did. `view.Outline` takes it as an option, `view.WithLoud(func(Call)
  bool)`, since the view knows no renderer; the TUI builds it from the
  renderers it was handed. Quiet stays by size for every other tool, and
  the constants stay fixed. A renderer whose `Loud` panics is not loud.
- **A count is on the call's line.** Collapsed, what an ended call says
  in one dim line (a renderer's `· 118 lines`, the client's own
  `· 43 lines (ctrl+o)`) follows the call on its line after two spaces.
  A body of more than one line, or one that is not dim (a diff's one
  added line, an error), stays under the call, and so does a count that
  would push the line past the width: a long command does not wrap
  through it.
- **Lines of work are a list.** Under one header, two one-line lines of
  work (a call's row, a quiet run's line) have no blank line between
  them; a call with a body under it, a message or reasoning stands apart
  with a blank line as every block did.
- **A change is drawn as bands.** A body line that is wholly added or
  wholly removed has a tinted background that runs to the width, green
  or red, darker on a dark terminal and paler on a light one (the
  program is told which, as the Markdown style is), and a long line
  wraps inside its band. The tints go by the colors the terminal draws
  (`tea.ColorProfileMsg`): with every color they are muted, a little of
  the green or red in the background's own shade, which the user asked
  for after seeing the first ones; with 256 the palette has no such
  shade and the nearest is a grey, so its plain dark and pale greens and
  reds are named; with 16 or none there is no band and a change is green
  or red text, as it was. The text keeps the terminal's own color so it
  reads on either; with no color the `+` and `-` carry the meaning, as
  before. A span of those roles inside another line (an edit's `+3 −1`
  on its call's line) keeps its green or red text and has no band.
  Copy drops the band's padding, as it drops any trailing spaces.
- **Not done: one line for neighbours of one tool.** Three reads in a
  row are three lines. A summarizer could take them, but dax's reads now
  draw an excerpt under each, and nothing else asked.
- **Exported names added:** `toolview.Loud`, `view.OutlineOption`,
  `view.WithLoud`; `view.Outline` takes options. **Changed:**
  `view.BlockRun`'s meaning, a run block's `Items` (now set),
  `ResponseID` (its first turn's) and `Calls` and `Tools` (every call,
  not the quiet ones), and `Block.Rows()` of a run reads its `Items`.

## Decided in implementation, code in a tool's lines

The user, once diffs and short reads were on the screen: color the code
in them as an editor would.

- **A span says it is code; the client colors it.** `toolview.Span`
  gains `Syntax`: a file's name (`main.go`, `Makefile`) or a language's
  (`go`). A renderer still returns roles and no styles, and knows no
  theme; it only says what the text is, which it has from the call's
  path. `toolview.Code(role, syntax, text)` makes one. A client that
  does not highlight, and a syntax a client does not know, draw the
  span by its role, as before.
- **The role stays.** An added or removed line of code is still a band
  with the language's colors over it; context is the code in its colors
  on the terminal's background. With 16 colors or none, where a change
  has no band, a changed line stays green or red and is not highlighted:
  the color is then what says it changed.
- **A line is lexed alone**, with chroma, which glamour already brings.
  A collapsed diff or the start of a read is seldom a whole file, so a
  string or a comment that runs over lines is colored as code past its
  first line. The theme is chroma's `github-dark` or `github` by the
  terminal's background, its foregrounds only, and not its color for
  plain text: what the language does not mark keeps the terminal's own
  color, as the text around it does.
- **Kept while drawn.** The conversation is laid out on every frame of
  the spinner, so a drawn line is kept by its text until a layout does
  not ask for it again, as rendered Markdown is. A lexer that panics or
  fails has not colored the line.
- **Exported names added:** `toolview.Span.Syntax`, `toolview.Code`.

## Decided in implementation, reasoning collapsed or shown

The user, comparing dax on Claude with pi, missed the thinking in dax:
reasoning starts collapsed to its length, and between quiet calls it
folds with them. A first cut made reasoning with text a loud row, and
another drew it in full whenever its quiet run was expanded; the user
chose neither. Reasoning appears where it naturally is, in the turn or
in the quiet run it folds into, and one setting says whether it starts
expanded or collapsed.

- **A host can start reasoning shown.** `console.WithReasoningShown`
  starts the conversation with every reasoning row expanded, as Ctrl-R
  with no row selected sets it, its text drawn as it streams, inside an
  expanded quiet run too; Ctrl-R toggles it as without the option, and
  on a selected row flips that row. Without it reasoning starts
  collapsed to its length, as before. The outline is unchanged. dax
  sets it from its config.
- **Exported names added:** `console.WithReasoningShown`.

## Decided in implementation, the conversation's look

The user, reading dax's conversation, asked for four things in one go;
each is its own change.

- **Inline code is an accent.** The grey a shade off the text read as
  more of the text. Inline code (glamour's `Code`, not `CodeBlock`,
  which is a fenced block and keeps chroma's colors) is now an amber,
  222, on a dark terminal and a brown, 130, on a light one, on
  glamour's grey cell (236, 254): warm, so it is neither a change's
  green or red nor an error's, and readable on both cells. The host may
  set its own: `console.WithMarkdownCode(dark, light)`, each a color as
  lipgloss reads it, "" for the default. It is an option of its own and
  not part of `StatusLine.Colors`: those are the status line's, and the
  markdown's style is picked by the terminal's background, so a host
  gives two colors, not one.
- **Condensed rows are a list.** The work block made two one-line calls
  under one header a list; a collapsed reasoning row between them still
  had a blank line on each side, so a turn that thinks and then calls
  read as three blocks. Now a line of work is a call's row, a quiet
  run's line or a reasoning row, and two of them that are one line each
  have no blank line between them, whatever header they are under (a
  header always breaks the list, since it is not work). A message, a
  call with a body under it and reasoning shown keep the blank line.
- **A role is a dot.** The label line over each message ("user",
  "agent") cost a line per message and said with a word what its color
  already said. Now the person's words start with a blue `●` and the
  agent's answer with a green one, inline with the first line, the body
  drawn two columns narrower and indented under it, so glamour's
  wrapping and indent hold. The row's tags (streaming, hidden, trust)
  end the first line. Only those two are dotted: a message the host
  composed, an unclaimed one and a role the client does not know keep
  their dim label line, which says where the message came from.
  `console.WithRoleLabels()` draws the labels as before; it is the
  host's, a field of the render switches a key never flips. The layout's
  spans say which columns are decoration (`rowSpan.deco`) and the
  dot's word (`rowSpan.role`): a copy leaves the indent out and writes
  a dot it takes in as `user: ` or `agent: `, so pasted text says who
  spoke.
- **A running call's clock.** A running call's line ends with how
  long it has run and, when the host knows it, the call's timeout:
  `bash command="make check" [running] · 12s / 2m`, dim, in the warn
  color past four fifths of the timeout. `view.Call.Started` is the
  record's latest dispatch entry's time; live, before it lands, the
  dispatch event carries no time, so the view stamps it on a clock the
  embedder injects (`view.WithClock`; `console.Run` passes
  `time.Now`), and the view itself reads none. The timeout is the
  host's, `console.WithCallTimeout(func(view.Call) time.Duration)`, 0
  for unknown, which shows the elapsed time alone. The time it is drawn
  against is the TUI's clock at layout, and the spinner's ticks lay a
  moving call out again, so it advances with them. An ended call shows
  nothing new.
- **Exported names added:** `console.WithMarkdownCode`,
  `console.WithRoleLabels`, `console.WithCallTimeout`,
  `view.WithClock`, `view.Call.Started`.

## Decided in implementation, the system prompt

The record holds what the model was told (a config entry's
`instructions_parts`, or one `instructions` string) and the
conversation showed none of it.

- **A row where it is set and where it changes.** The view folds the
  path's config entries with agentsession's own `Settings.Apply`, so a
  delta that names an unchanged part by its hash or a keep reads as the
  text in force, and compares the instructions in force before and
  after each entry. Where they differ, the entry is a row with
  `Row.Prompt` set and no item: the first is the prompt, a later one a
  change, with the parts it added, rewrote and dropped by ID. An entry
  that changes only the model adds no row. The view copies the parts'
  IDs, sources and texts out of the settings; it keeps nothing of the
  session.
- **Condensed like reasoning.** `▸ system prompt · 3 parts, 12.3k
  chars (click to show)`, dim, one line, a line of work for the
  condensed-row spacing; a change says `▸ system prompt changed
  (+memory, ~agents, -skills)`. Shown, each part is a dim line
  `id · source · N chars` and its text, plain and cleaned, not
  markdown: it is the host's prompt, not the agent's answer. A part
  whose text the path cannot rebuild says so; omitted parts are listed
  by ID.
- **No new key.** The row expands as any row does: selected, a click
  or Ctrl-O flips it. The global Ctrl-O does not expand it, since a
  prompt of many kilobytes would come with every tool's output; the
  keys screen names it under Rows.
- **`console.WithoutSystemPrompt()`** leaves the rows out: the layout
  skips them, so the cursor never stops on them.
- **Exported names added:** `view.Prompt`, `view.PromptPart`,
  `view.Row.Prompt`, `console.WithoutSystemPrompt`.
- **A reorder is a change, and says so.** The instructions the model is
  sent differ when the same parts come in another order, so a reorder
  keeps its row; with no part added, rewritten or dropped, `view.Prompt.Reordered`
  is set and the head reads `system prompt changed (parts reordered)`.
  An empty list of changes is not drawn. Added name: `view.Prompt.Reordered`.
- **The project's instructions are condensed the same way.** A host
  such as dax sends the AGENTS.md files as a user message (a preamble
  and agentsmd's `Render`: one `project_instructions` element per file
  inside `project_context`), its record marked with an
  `instructions_part` per file. A user message whose
  `Row.Provenance.Layers` are all of source `agentsmd` (compared as a
  string; agentsmd is not imported) is drawn
  `▸ instructions · agentkit/AGENTS.md, dax/AGENTS.md (2.1k chars, click
  to show)`, the paths the layers' IDs, cut to the width with `+K more`,
  plus its trust tag and the row's tags (live, hidden). It is told by
  the marks, never the text, so a live row (its marks come from the
  event's provenance) draws the same before its entry lands. Only the
  row's own flip shows it, as the prompt's: each file under a dim
  `path · N chars` line, its content rendered as Markdown. That is the
  one user-role text rendered as Markdown: the files are Markdown their
  authors wrote to be read, not words the person typed. A text not in
  agentsmd's shape is shown plain and whole. `WithoutSystemPrompt` does
  not hide the row: the message is in the conversation, not the
  prompt. No exported name added.

## Open questions

- **Edit-and-allow over ACP.** ACP's permission is allow once or reject
  once. A reviewer's argument edit, which agentpolicy supports, has no
  ACP shape. It shows only on native backends until ACP has one.
- **The repository's name.** `agentconsole` is a working name. It is
  fixed before the first push, since it is the module path.

## Decided in implementation, a sub-agent's answer

A sub-agent's call (dax's explore, task) was drawn as its renderer's
raw lines of the report among the calls it made, prose and data mixed.

- **`toolview.Answerer`, an optional interface of a renderer,** as
  `Bare` and `Loud` are: `Answer(view.Call) (markdown string, ok
  bool)`, asked only of an ended call. The smallest addition: no role
  for markdown in a `Line` (a span is one line, markdown is a block),
  and the renderer's other methods are unchanged. An answer replaces
  the body; ok false (a failure, which the body reports) draws the call
  as any renderer's.
- **The layout.** Ended and collapsed: the head and a dim `· N calls`,
  the calls hidden, a blank line, then the answer through the same
  markdown renderer as the agent's messages (cleaned first), at the
  call's indent, cut to 6 rendered lines with `… N more lines
  (ctrl+o)`. Expanded: the whole answer, the calls in full, the raw
  arguments last. Running: the count and the newest 4 calls one line
  each, under `… N earlier calls`. A call with an answer and no calls
  has the block and no count; a renderer that is no Answerer draws as
  before.

## Decided in implementation, the tool colors

- **Origin is the host's classification, on the console, not a
  Renderer method.** `console.WithToolOrigin(func(name string)
  toolview.Origin)`: the origin of a call is a property of the tool's
  name that only the embedder knows (bash and read act on the workspace,
  sub-agents and memory are the agent's machinery). A Renderer sees one
  call and exists only for tools that have a renderer, so an origin on it
  would leave most harness tools (no renderer) unclassified. The host's
  function is called per row layout, so it is quick and pure.
- **`toolview.Origin`** is `Unknown` (the zero value), `Workspace`,
  `Harness`. An embedder's tool the function does not name is Unknown.
- **`console.Palette`** is a struct of ANSI color strings (the status
  line's colors); `console.WithPalette` converts it to the tui's Palette,
  identical in shape. An empty field keeps its default, and the defaults
  are Solarized's accents as hex (a terminal without truecolor degrades
  them): User "#268bd2" (blue), Agent "#2aa198" (cyan), Workspace
  "#b58900" (yellow), Harness "#cb4b16" (orange), Unknown "#6c71c4"
  (violet), Running "#d33682" (magenta), UserBackground "#073642" (base02,
  the band; "none" for no band). Any color string overrides its field.
  The defaults are documented on the type.
- **Role dots and labels** take User and Agent; the person's label is
  bold in the user color, the agent's bold in the agent color.
- **A call is its origin's color in every state**, the spinner, the
  `[running]` state and the clock included; motion is the spinner's
  glyph alone. Two places are decided, not left to the brief: the
  deferred glyph `◆` takes the origin color too (it was the warn color;
  the glyph says the state), and the elapsed clock is the origin color
  rather than dim, with the warn color kept past four fifths of the
  timeout because it is a warning. `runStyle` is gone: the run line's
  color is `Palette.Running`.
- **A quiet run's mark** is the origin color of its one tool; a run of
  several tools takes the Unknown color.

## Decided in implementation, delivered results

- **A delivered result is a row linked to its call.** The session hands a
  background sub-agent answer and a background process exit back as a user
  message under the trigger that names the call (agentturn callee trigger
  Ref; a process exit carries the trigger member call). The view reads the
  call and the framing and says so on the row. view.Row.ResultOf is the
  call ID, set whether or not the text has the framing. view.Row.Delivery,
  a *view.Delivery (Kind DeliverySubAgent or DeliveryProcess, ID, Name,
  Outcome, Took, Command, Payload), is set when the text has the dax
  framing and a header of a known shape. Otherwise the row is a message,
  as it was.
- **The framing is parsed in the view.** The header and the markers are
  the dax session's (dax agent/deliver.go); one unexported function reads
  them, and a result it does not recognise keeps its message rendering.
  Provenance.Source keeps the trigger member call and no other harness
  member.
- **The call's side is resolved by the TUI from the rows it draws.** A
  result's reference (name, args) and a call's result-below mark are looked
  up among the conversation rows; the view carries only the IDs. A call is
  always above its result in the line, so it is on the path whenever its
  result is.
- **The TUI draws a result as its call's tool row.** `renderDelivery`
  (internal/tui/delivery.go): the mark `↩`, the name in the call's origin's
  color (the call's tool name when the call is drawn, else the header's, else
  "process"), the header's words, `(call above)` when the call is drawn, and
  the trust tags with `· not your words`. Collapsed, that line and the
  payload's size (`· N lines (ctrl+o)`); expanded, the payload under it, a
  sub-agent's answer as markdown (answerBlock), a process's output as plain
  text. The command is cut to 60 runes; the framing is never drawn.
- **A call with a result is never in a quiet run.** Its `→ result below`
  mark and its link must show, and a run's summary line hides both: the
  outline's loud predicate keeps such calls out (layout's loudWithResults).
- **No toolview hook for delivered results.** The default rendering is the
  call's own row; there is no `Delivered` optional interface on toolview
  yet. An embedder whose tool's result needs its own styling adds one when a
  renderer asks for it.
- **The jump is a key, not a click.** Ctrl-L moves the row cursor from a
  result to its call and back. A click on the reference does nothing new:
  a click selects the row, as on any row. Ctrl-L, not g: g would be typed
  into the input while the cursor is on a row. When the other end is not
  drawn, or sits in a folded turn, the cursor stays and a note says so.

## Decided in implementation, background calls

A call that starts work going on after it returns (a process left
running, a sub-agent in the background) used to read as done the moment
its result landed, so nothing showed which backgrounded work was still
in motion. The record now says so: the tool writes agenttool's
`Background` record beside the call (`agenttool.background`, a started
phase while the call runs, an ended one when the work ends by any path),
and the view reads it.

- **`view.Call.Background`** (`*view.CallBackground`: Kind, ID,
  Started, Ended, EndedAt, Reason) is set from those custom entries by
  call_id, the newest deciding the phase. A delivered result that
  answers the call (`Row.ResultOf`) ends work no ended record has, so a
  host that writes no ended record still settles. The call's `State`
  stays `CallEnded`: the call did end; only the draw changes.
- **Drawn in motion.** A call whose work is started and not ended takes
  the running dot and its origin's color, ` [background]` and how long
  the work has gone on (no timeout to it). Once ended it is a done call
  with ` · ended: <reason>`, dim, the reason cut to 40 runes.
- **Not the run's.** The run line and the turn's status are the run's
  alone: background work does not make the session read as running.
  The spinner ticks while a shown call is in the background, so its
  clock moves while nothing runs.
- **Never quiet.** A call whose work is in motion is kept out of a
  quiet run, as a running call is.
- **What is open is listed apart, and the session listens.** See
  "Decided in implementation, listening": the same records, with the
  watched sources' (agenttool RFC 0002), also make a list under the run
  line and the run line's listening state. The call's row is drawn as
  above.

## Decided in implementation, listening

agenttool RFC 0002 (draft 0.5) gives the `Background` record the kinds
`task` and `source`, a `Consent` and a `Source`, and asks a client to
list what is open apart from the conversation and never to show a
listening session as idle. Both are read from the record alone.

- **`view.Open`, listed in `view.Model.Open`** (Kind, ID, CallID, Tool,
  What, Started, Consent, MayStart). Every `agenttool.background` custom
  entry on any branch is folded: a call's by call ID, as
  `Call.Background` is, and the session's own (no call ID) of kind
  `source` by its id; a session record of another kind, or a source
  with no id, says nothing. An item is open while its latest record is a
  started one; the latest started record decides its time, consent and
  what it is, so a `Ref` rewrite lists it once. An ended record closes
  it, a `lost: ...` one on resume included, and a call's work is also
  closed by a delivered result on the viewed line that answers the call
  (`backgroundOf`, as for the row). Ordered by start time, then by when
  the view first saw the record. Tool is the call's tool name when the
  record holds the call; What is a source's `Source` (its id when it
  has none) or, for a call, the first string of `description`,
  `command`, `cmd`, `prompt`, `task`, `query`, `path`, `url`, `name`
  in its arguments, on one line and cut to 80 runes. Both are the
  record's text and the TUI cleans them where it draws them.
- **MayStart is the RFC's.** True for an open task (kind `task`),
  whatever its consent, since a task's late result may always start a
  run; for a source only when its consent is non-empty. Other work a
  call left running (kind `process`, a process run as no task) is listed
  but dim: what it delivers waits for a run something else starts, under
  the RFC's rule that a run nobody asked for comes from a declared
  producer. Consent is carried for a reader, not judged.
- **Listening is the TUI's, not a `view.TurnState`.** The view's turn
  state is the run's alone ("background calls": not the run's), and
  reconcilePending and every reader of `Turn.State` keep their meaning.
  The TUI reads idle as listening (`shownState`, `stateListening`) when
  an open item may start a run and the client is attached to a live
  harness (both feeds go: no `feedErr`): the run line says
  `◎ listening · 2 tasks, 1 source`, counting by kind only the items
  that may, the count cut before the word on a narrow line, in the
  run's color with no spinner (nothing moves until something arrives).
  Once a feed has stopped nothing can start a run as far as the client
  can tell, so it reads idle, and the rows stay under a dim
  `open when the record stopped`. Running, aborting and requires action
  keep precedence; listening takes idle's place only.
- **`console.TitleListening`** ("listening"), a new title state, takes
  `TitleIdle`'s place on the same condition, never stopped's or
  error's. `console.Title` gains no field: the title carries the state,
  not the count, until a host needs it. A host that maps title states
  (dax's herdr report) meets a new value.
- **The rows under the run line.** Between the run line and the queued
  inputs, on every screen, so they stay whatever has scrolled and
  whether a run goes or not: at most four, then a dim `+N more`. A row
  is `  <kind>  <tool> · <what>  <consent>  since HH:MM` (local time), the
  label cut with `…` to the room the kind and the time leave it, and the
  whole row cut to the width when there is no room. A row that may not
  start a run is dim (the dim style). A row shows its consent after the
  label, dim (`config`, `person`, `rule:user`), nothing for none. The
  time is `since HH:MM` today and `since Dec 7 15:04` otherwise, never
  ticking. On a short terminal the rows collapse to one summary line
  (`3 open: 2 tasks, 1 source`). They are the followed session's
  (`m.view`), never a read-only view's (`m.frozen`). relayout counts
  them, collapsed or not.
- **A call's works are keyed by call, kind and id**, so a call that
  started two works lists both; the call's row (`CallBackground`) is
  still one per call.

## Decided in implementation, pasted images

A person shows the agent a screenshot by pasting it, as they would in a
chat. No terminal pastes an image (a bracketed paste is text), so the
client asks the host for one when a paste is pressed, and the host reads
the platform's clipboard (dax reads Windows' through powershell.exe
under WSL, wl-paste, xclip, osascript).

- **`console.WithPasteAttachment(fn)`**: a paste (the paste chords,
  Ctrl-V, Alt-V, a terminal's paste with no text) asks `fn` first;
  `ok` false pastes the clipboard's text as before, an error is shown
  over the input as `paste: ...`. Alt-V is a paste key everywhere
  because Windows Terminal keeps Ctrl-V for its own paste of text and
  never passes it on.
- **A reference in the input.** What `fn` gives (`console.Attachment`:
  Kind, Part) goes in the input as `[image #n]` at the cursor, through
  the paste path, so a selection is replaced and nothing is pasted while
  a panel waits. The count runs for the program's life and the
  references stay good for it: a line given back after a refusal, or
  walked back from the history, still sends what it names. The input
  is text only; a reference is edited, and deleted, as text.
- **`console.Line.Attachments`** (`[]console.Attached`: Ref, Kind,
  Part) are the attachments the line's text still refers to, in the
  order their references first appear. **`Line.Content()`** is the
  message's content: the text up to and with each reference, then its
  part, so the model reads the person's own words about each image
  beside it. Without `WithSubmit` the client sends that content itself.
- **The client reads no file and no image clipboard.** Whether the
  model takes images, and the size and type it accepts, is the host's
  to judge in `fn`, where the person learns it at the paste.
- **The person's row** says the parts that are not text on one dim
  line under the words: `▣ image image/png 84 KB` (a data URL's type
  and size, a web URL itself, nothing more of a sidecar reference),
  `▣ file name`, `▣ video`, for any message, an image attached by a
  host's own syntax (dax's `@shot.png`) included.

## Decided in implementation, following another session

A child or a peer records into the same store as it runs, so following its
record shows it live, read only: items appear as each is recorded, not
word by word, and the client needs no events of the child's.

- **`client.SessionFollower`** is an optional `Record`
  (`FollowSession(ctx, id, from)`), tested for as `Lister` is; `RecordOf`
  implements it with the store's `Follow`. A record that scopes what
  `Read` may read scopes this alike. Without it another session is the
  snapshot it was.
- **`view.Link`** gains `SpawnID` (a child the host started, not a call)
  and `Time` (the link entry's).
- **A followed view** is its own goroutine, context and `view.View`, which
  offers the latest model in a slot of one, so a burst of changes is one
  redraw; `Update` never calls the feed or the follow. Another session is
  followed; a branch is a snapshot, as is a fork's origin opened off its
  head, at the fork point. A run goes while the model's last run has
  started and not ended, which the banner counts (a snapshot says only
  when a run ended). A follow that fails keeps what is shown and says why.
  `Drain` cancels the follows and waits for them, before the host closes
  the store. The follow's view does not list what the record marks hidden,
  whatever the host's `WithHidden`.
- **A stack of views.** Opening a session over a view of another goes one
  level deeper, Esc goes up one level and from the first to the live
  session, and each level keeps its scroll and row. Only the top level is
  followed; returning to one follows it again. Opening from the tree
  replaces the stack. The list of children opens a level deeper.
- **The main session's ask** (an unreplied question, or an undecided
  permission with no run going) is said at the front of every read-only
  view's banner, so a narrow line keeps it; it is answered after Esc.
- **ctrl+c** in a view of another session copies a selection, else goes
  back a level (from the tree or the keys screen, back to the view), and
  never drops, aborts or quits. On the list of children it closes the
  list, whatever is under it. A signal interrupts as before, and in a view
  of a branch ctrl+c is as before.
- **shift+tab** in a view of another session only says the mode is the main
  session's: a change there would not be seen.
- **An open that waits** says "opening ..."; a later open, a move between
  levels, Esc or `Drain` cancels its follow. The views the client builds
  itself list what the record marks hidden as the live one does. Esc gives
  up only that open; the next goes up a level.

## Decided in implementation, the list of children

The tree is about this session's lines and links; watching what the agent
has set going is its own screen. The section after this one says what the
list became; where the two differ, that one holds.

- **Ctrl-X** opens and closes it, from the conversation (live or a view),
  the tree and the keys screen, whatever is pending; the input keeps its
  text. It lists the peer and subsession links of the session shown (a
  branch has the followed one's) that name a session, one a session, and
  counts those that name none. A link with no session whose context is the
  spawn ID of one with a session (the callee link of a peer the host runs
  itself) is that child's: it is not counted, and it ranks the child as its
  newest link. The rest are counted by callee, one an address and context,
  not by link. Enter opens one a level deeper, followed.
- **What a row says** comes from following, not polling, so a child sent
  more work changes while the list is open. The 16 newest linked (a session
  ranked by its newest link) are followed while the list is open, four
  loading at a time and each waited for 5 s at most, under one context that ends however the list is left;
  no `view.Model` is built, only the last run entry and the newest time of
  the session's own entries. A newly linked one takes the place of the
  oldest linked that is not going; an older one says only when it was
  linked. What they learn reaches the program together, one redraw a burst,
  and a 2 s tick only moves the times while a child runs. A follow that
  fails after it read says "stopped updating" and is not running; one that
  read nothing says "cannot be read here"; both are tried when the list is
  opened again. A child of this store whose session is not there yet (a
  link written ahead of its first entry) is "starting" and tried every
  2 s. A live follow holds its whole session, hence the bound; an ended
  child is still followed, since a peer sent more work writes no new link.
  A record with no `SessionFollower` is read once, as the list opens.
  Running ones come first, each group newest activity first, and the cursor
  stays on its session.
- **`view.Model.LastEntry`** is when the last entry of the line that the
  session wrote itself was written.
  **A quiet run:** a run with no end that has written nothing for 30
  minutes is "no end recorded", not running: a process that died leaves no
  end. It does not tick; if entries land again it is running again. A
  running child quiet for a minute says so in the list.
- **`console.WithChildLabel(fn)`** is the host's name for a link's child,
  used by the list, the tree and the banner. Without one: the call that
  made it (name and renderer's head), else its spawn ID, else its session.

## Decided in implementation, the list of what is running

- **Ctrl-X is the one place for what runs.** Its rows are the children and
  the open work of the session's calls (`Model.Open`), one a call, but for the
  calls whose work is a child's (`childCalls`: the call's link names the
  child's session, or has its spawn ID as context). Enter on a child opens it
  as before; on a call the list closes and the row cursor goes to the call.
  While it is shown the rows of open work under the run line are not, since
  they are the same work; the run line's count stays. What a source or
  other work of no call holds open is only counted there.
- **A child's row** is its label, the first line of the last message it was
  given, how long its run has gone (nothing where that is not known, and at most
  5 columns: "9h59m", "73h", "12d") and what it is at: "waits for your answer"
  while a question of its own is open, else its newest call with no output as
  the call's own row says it, else "quiet 3m", else what it said last in the run,
  quoted. All are read off the child's own entries as the follow brings them
  (`childFacts`), and no more is kept.
- **A child waits for the person while a question of its own is open**
  (`childAsks`), and is then first of what runs. Its last run stopping for an
  answer is not enough, since the question may have gone to somebody else, or be
  of a session long left: that child rests, "stopped: it waited for an answer". A
  question is a child's by its call, which that run's end lists (`Pending`), with
  the agent's name in front of the ID where the host puts it (another machine's
  agent), or by that name alone; a question that names another callee is never
  its own, and one two children fit alike, or no child is known for, is not told
  apart. A question a tool asks for itself, with no call, is no child's.
- **Enter on one that waits goes to its question**, in the live conversation,
  since a read-only view answers nothing. That question is asked first
  (`askFirst`) until it is answered, closes or is left with Esc, and the others
  keep their order. The line of keys says "enter answer" there; where whose it is
  cannot be told it says "enter go to the questions", and the first open is
  asked. Going there answers nothing: an answer being typed is dropped, and the
  question has to be drawn like any other.
- **One gate of an answer** (`mayAnswer`), asked as the key comes. What is asked
  has a name (`asking`): the question or permission with its content (an ID used
  again, or other arguments under one, is another), its step (choosing, typing a
  note, typing a refusal, confirming a saved grant) and the rule offered. A frame
  notes the name of what it drew when its choices were on the screen, and
  nothing else of the model (`seen`); a key is an answer only to what has that
  name now, half a second after it was first drawn and after the last key that
  was refused. The Enter of a reason or a note needs only its field drawn, no
  pause: it sends what was chosen past the gate, for the question still open
  whose field it is. So nothing is answered with no window size, a panel that comes
  back opens anew, and a choice that has just come is none yet. A key refused
  goes on with the line in the input, if there is one, else nowhere.
- **The choices of a panel are always drawn** (panel.go). The layout gives them
  their rows first and cuts the text above them, with "… n more lines (down to
  read)"; Down and Up page through all of it, up to 20,000 characters a field,
  and are no key pressed too early. Where fewer than four rows are left for the
  text the panel is tight: the pane, the open and queued rows, the completions
  and the input (but for the row of a reason being typed) give it theirs, and
  each field has one row, so who asks and why is there beside a long command.
  Under 10 columns, or with no row for the text, it takes no answer, and says
  that the window is too small where a row is left for that. At 40x10 a question has three rows of text.
- **An answer being typed is for one question or permission** (`typingFor`, its
  key). That one stays asked until the text is sent or left, so a question that
  comes meanwhile waits. When it is no longer open the text is dropped and the
  input's draft comes back, and a line says "enter to go on: what you typed was
  not sent, the question went away" (`gone`; Esc does too), on as many rows as it
  takes, or "enter: not sent" where those are too few. With no room for that
  either it does not hold the keyboard. The person may be typing
  on, with any pause, so nothing is taken until Enter or Esc, which the same gate
  holds and which does only that; what is asked next then has its own pause. The
  confirmation of a saved grant ends when a question comes.
- **A label names the conversation only where that tells rows apart.** A
  host's label "agent · conversation" (the last " · " parts it) is the agent
  alone, unless the list, its counted rows included, has another conversation
  of the agent: then the first 8 runes of each conversation, or as many as
  differ, and a narrow column cuts the agent before them. The tree and the
  banner keep the host's whole label.
- **The order**: what goes before what rests; of what goes, those that wait
  for an answer first, then the longest going; of what rests, the newest
  activity first, three shown and the others counted, with the cursor
  bringing in the ones it goes on to.
- **A narrow terminal**: the label (24 columns at most) and the time stay.
  What a row is at gives way first, to a third of the room, then what it is
  about; under 8 columns either goes. "waits for your answer" is never cut:
  what the rows are about is cut to 8 columns for it, and where that is not
  enough that row alone leaves out what it is about, and the others are laid
  out as if it were not there.
- **The selection stays on its row**, wherever the order moves it. When the row
  goes, it is on the one that took its place, but never by itself on one that
  waits for the person when it was not on one: then on the nearest that does
  not, or on none. Enter does nothing for as long as a panel's settle after the
  selection moved by itself, which it also does while the list first loads.
- **What another wrote is one line of its row** (`column`): the first line that
  is not blank, cut by the columns it takes, with no way to look like the row's
  own columns. Each run of white space is one space, letters drawn blank
  included; characters of no width go, tag characters and soft hyphens too, but
  for a joiner between two letters of a script that spells with it or two parts
  of an emoji (a flag made of tags is its plain flag); a character keeps four
  combining marks. `view.Clean` and `view.CleanLine` do none of this, since code
  and output are drawn with them and what is hidden there is for the reader to
  find or copy.

## Decided in implementation, late outputs, events and what was sent

Since agentsession format 0.26 (agentturn v0.0.56) a background task's late
result, a task's or tool's event and how an adapter sent an item are no
longer a framed user message but record members of their own. The framed
`Delivery` stays for sessions written before.

- **A late output is a second `function_call_output` of its call.** The first
  carries the `openresponses-experimental.interim` member and stays the
  call's own output (`Call.Output`, agentsession's `Calls` binds the first
  one). The late one carries `.late` (status, task). `view.Row.Late`
  (`*view.Late`: Status, Task, CallTool) is set on its row and `Row.ResultOf`
  is its call ID, read from the item and not from the trigger;
  `Row.Interim` (`*view.Interim`: Task) on the interim output's row. The
  late row ends the call's work as a delivered result does (the `delivered`
  results of `Model`: its outcome is the status), and the outline leaves it
  out of its call's turn (it stands where it was written).
- **A call with only an interim output has work open.** With no background
  record of its own, `Call.Background` is synthesised (Kind "task", ID the
  interim's task, Started the entry's time) and `Model.Open` lists the task
  (`MayStart`, since its late result may start a run), until the late output
  lands. A background record of kind task for the call stands in place of
  the synthesised one.
- **An event is an item entry; its origin is read from the entry's source
  trigger.** `view.Row.Event` (`*view.Event`: ID, Name, Time, Data raw,
  Cause, Cursor, Origin) and `Row.Gap` (`*view.Gap`: Dropped, Lost, Cursor,
  Origin); `view.EventOrigin` (Tool, CallID, TaskID, Source, SourceID, with
  `IsZero`) from agentturn's `tool-event` (source `tool:<name>`, ref the
  call, extra `task_id`) and `source-event` (source, extra `source_id`)
  triggers, read from `agentsession.Trigger` members in `view` since
  agentturn's `originOf` is unexported. `Row.ResultOf` is the origin's call
  (the jump and the "(call above)" link), but an event answers nothing: it
  does not end the call's work and does not make the call loud or say
  "result below" (`answers` in the TUI).
- **What was sent is a view of the presentations in force.** `view.Row.Sent`
  (`*view.Sent`: By, Items, Of, Last) on each row a presentation in force names,
  computed in `Model` from the viewed line (so a presentation written
  after its rows, a replacing one and a withdrawal need no state); `Last`
  marks the row of the last entry, where the items were sent and where the
  TUI draws them once.
- **Live, a late output and an event are overlay until their entry lands.**
  `ItemID` names no unknown item, so the view's `identity` keys an event item
  by id, name, time and cursor and a gap by its numbers, and a late output by
  its call ID in a key of its own (`key.late`), so the first output's landing
  (`landedOuts`, which ends the call's overlay) is not the late one's
  (`landedLate`). Known limit: two producers that use one event id, name and
  time for different events are one overlay row until the first entry lands.
- **The TUI.** A late output is the result row `renderLate`
  (internal/tui/late.go) as `renderDelivery` draws a delivery (the mark, the
  call's tool's colors, "(call above)"), with the status (failed in the
  error color, cancelled in warn) and the short task id; no "not your
  words" note, since it is a tool's output; text through `view.Clean`,
  collapsed to the line count hint, expanded as plain text under it, when
  no renderer draws it (next bullet). `hiddenOutputs`
  hides only an output that is not late. The call's own row says
  "[background]" while it works and "→ result below" once its late
  output exists. An event is `⚡ <name> from <tool> (call above) task <id> ·
  <time>` with the payload as compact JSON on a line under it (cut at 120
  runes with `... (ctrl+o)` as `clipLine` does); a watched source is "from
  source <name>"; a gap is the one dim line "n earlier events were dropped" /
  "events may have been lost". What was sent is the line "▸ sent to the model
  as a user message (by <issuer>, ctrl+r to show)" under the row, opened
  with the reasoning switch (ctrl+r, on the selected row alone or on all)
  to the sent items' text, each through `view.Clean`. Events never join a
  quiet run (they are no calls); a call with a late result stays loud
  as one with a delivery does.
- **A late result is drawn by its tool's renderer.** The new exported field
  `view.Call.Late` (`*view.Late`) is set only on the copy of the call that
  `renderLate` hands the call's renderer: `Output` is the late output,
  `State` is `CallEnded`, `Partial`, `Children` and `Background` are
  cleared, `Failed` is set when the status is failed, and `Late` is the row's.
  The call's own row keeps the interim output and its renderer is not handed
  `Late`. A renderer that draws a late result differently from an immediate
  one reads the field. `renderLate` draws it with the helpers `renderCall`
  uses (`toolResult`, `drawBody`, `answerBlock`): the line is the tool's
  name with the renderer's head, then " · ", the status, task, "(call above)"
  and tags; one dim body line goes on that line while collapsed; an
  `Answerer`'s answer is the markdown block under it; else the body lines.
  Where the head declines the client's head stays, and where the answer and
  the body both decline, or there is no renderer or call, the plain drawing
  above stands. The "sent to the model" line still follows the row. Framed
  deliveries of old sessions, events and gaps are drawn as before.
- **An embedder (dax)** that composes late results or events into messages
  itself keeps the old rows; one that writes the 0.26 items needs nothing,
  and its toolview renderers see the call's first output as before.
- **Review round.** An event or gap overlay is keyed by its origin too (the
  trigger's kind, source and ref: live, the provenance's source, with its
  members carried through `liveMarks` as JSON; on the record, the entry's), so
  two producers' identical items are two. A live row's origin is read from the
  same members (`task_id`, `source_id`) as its landed row's. A presentation's
  items and names, and a decoded event, are shared read-only between models
  (`View.decoded`); the row cache's `DeepEqual` stops at the shared pointers.
  `Sent.Last` is the view's last named row; the TUI draws the line under the
  last named row that is drawn (`lastSentRows`). A presentation a later one
  names any entry of is replaced whole, as `agentsession.PresentationsInForce`
  has it: the entries the later one leaves out are sent as they are.

## Decided in implementation, the usage of the tree

- **The tokens and cost segments are the tree's.** They sum the shown
  session's own calls and those of every session it controls: the
  children its links name (`childLinks`: sub-agents, forks and peers that
  name a session) and theirs, each session once (by ID, the shown session
  and cycles skipped). `context`, `cache`, the run line and the rest stay
  the shown session's, and a child view leaves the line the main tree's.
- **One feed, apart from the list's** (`treeusage.go`). It starts with the
  program, follows each session of the tree on a goroutine of the follows'
  context (so the exit's drain cancels and waits for it), and keeps per
  session a `view.View` fed the follow's changes, taking `Model()` only
  after an entry that can change the calls, links or run. A view, not the
  session's entries: its path rules decide which line counts (the head's,
  not every branch's), a fork's inherited prefix is left out as the model's
  own `Calls` leaves it out, and its links are the ones the view lands. A
  child that goes on after its link (a peer sent more work writes no new
  link in its parent) stays followed, so its new calls count. What the
  follows learn waits per session, the latest over earlier, and one
  command brings the burst as one message; the model keeps the calls and
  the sum, and touches no follow's state. Loads share a semaphore of four,
  as the list's do.
- **The bound.** At most 64 sessions are followed at once. A new one takes
  the place of the least recently changed whose last run has ended (or
  whose follow stopped); its figures stay in the totals, and it is followed
  again only when a newer link names it. When none can give way, the new
  session is not followed and adds nothing.
- **Not counted**: a callee that published no session here (a remote peer),
  a session that cannot be read or is not started, and sessions past the
  bound with no place. None of them shows an error on the line.
- **A record that cannot follow** is read once in a command, each session
  once and its children after it (at most 64), when a linked session has
  not been read and when the shown session's run ends.
