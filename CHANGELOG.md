# Changelog

All user-visible changes to this library and binary. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project
uses [Semantic Versioning](https://semver.org/); before v1.0.0 minor
versions may break the API.

## v0.0.49 - 2027-01-01

### Added

- A host can offer a grant on a question about a call, as it can on a
  permission, so that one yes covers what another agent asks next.
  `console.WithQuestionOffer` gives the client a
  `func(ctx, agentturn.Question) client.GrantOffer`, asked once for each open
  question about a call that asks for no form. With a rule, the panel reads
  "[y] allow   [f] allow, and <rule> this session   [a] allow with a note
  [n] refuse", and f answers with an accept. `client.Reply` has two new fields,
  `Grant` (`client.GrantSession` here) and `Rule`; the grant is the
  controller's to make. `client.Direct`, which has none to make, answers the
  question once and then returns the new `client.ErrNoGrant`, which the
  client shows without asking the question again; so a controller that makes
  the grant and passes the reply on to `Direct` clears `Grant` and `Rule`
  first. The grant is offered for the session alone, whatever
  `GrantOffer.Saved` says. The other keys answer as before, and a stays
  "allow with a note". Without the option, or with no rule, the panel and the
  keys are unchanged.
- `client.GrantOffer.Label`: what a permission's panel and a question's show
  in place of `Rule`, for a host whose rule is not fit to read. It is cleaned
  and cut as a rule is, ctrl+o shows it with the rule beside it, and what is
  sent back is the rule.

### Fixed

- An offered rule that is nothing but control and bidi characters or space
  showed no key on the permission panel, and a still granted it (A still
  asked to save it). An offer whose shown text cleans to nothing now offers
  no key.

## v0.0.48 - 2026-12-28

- Dependencies: agentkit v0.0.36, up from v0.0.34; agentmemory v0.0.17, up
  from v0.0.16; agentpolicy v0.0.25, up from v0.0.23; agentsession v0.0.50,
  up from v0.0.49; agenttool v0.0.52, up from v0.0.51; agentturn and
  agentturn/session v0.0.68, up from v0.0.66; openresponses v0.0.28, up from
  v0.0.27. agentpolicy v0.0.24 decides a waiting call again when the rules
  have changed.

## v0.0.47 - 2026-12-27

### Changed

- Ctrl-X lists what is running, agents and background work together, in place
  of the peers and sub-agents alone. An agent's row says what it was asked, how
  long it has gone and what it is at: that it waits for your answer (these come
  first), the call it makes, that it is quiet, or what it said last, quoted.
  Work a call left in the background has a row too, and Enter on it goes to the
  call. The agents that rest are under a heading of their own, the newest three
  and a count of the others. A host's label "agent · conversation"
  (`console.WithChildLabel`) is the agent alone there, unless the list has two
  conversations of that agent.
- Enter on an agent that waits for your answer goes from the list to its
  question, in the live conversation, ahead of the other open ones; Esc leaves
  it for the first. The list's line of keys says "enter answer" on such a row,
  and "enter go to the questions" where which one is the agent's cannot be told.
  An agent waits while a question is open that is its own, or may be, since
  whose it is cannot be told: one that stopped for an answer, with no such
  question open, rests and says so.
- The choices of a question or a permission are on the screen in every window
  they fit in: its text is cut above them, with "… n more lines (down to read)"
  and Up and Down to read all of it, and in a small window the open rows, the
  input and the pane give way to it. A window too small for the choices takes no
  answer, and says so where it has a row for that; before, the choices could be under the last line and take
  keys all the same. Arguments that take more rows are indented.
- What others wrote cannot look like the columns of a row in the list or under
  the run line: each run of white space is one space, characters of no width go
  (the joiners real words and emoji need stay), and a character keeps four
  combining marks. Code and output are shown as they were.
- The list's selection stays by its place when its row goes, but not by itself
  on an agent that waits for you, and Enter does nothing for a moment after it
  moved by itself.
- A key answers a question or a permission only as the last frame drew it, its
  choices included, and after a pause, which the Enter of a reason or a note
  chosen there does not need: not before the terminal has a size, not
  under other arguments than were drawn, and not in the confirmation of a saved
  rule before that was drawn, each of which a key pressed ahead could do.
- A reason or a note being typed is for the question or the permission it was
  begun for. When that one goes away by itself (answered elsewhere, its call
  gave up, a run began) the text goes with it and a line says that it was not
  sent, which takes every key until Enter or Esc ends it, as it says first, in
  any window with room to say so; before, Enter sent
  the text to the next question, or to the agent as a prompt. A question that
  comes while a permission's reason is typed waits for it.
- The run line counts an agent's work as an agent ("3 agents, 1 task"), and
  the rows under it say a call as the call's own row does, and give way to
  the Ctrl-X list while that is open. A call working in
  the background no longer names its task's id.
- `view.CleanLine` makes a space of the line and paragraph separators U+2028
  and U+2029 too.
- Dependencies: agentsession v0.0.49, up from v0.0.48, which writes format 0.28,
  agentturn v0.0.66, agentkit v0.0.34, agenttool v0.0.51, agentmemory v0.0.16
  and agentpolicy v0.0.23. An earlier version refuses a session a 0.28 writer
  touched. The request a compaction records of its summary, and the
  link of any agent an event names, are read and have no view.

## v0.0.46 - 2026-12-18

### Changed

- The tokens and cost segments are the tree's: the session's own model calls
  and those of every session it controls (its sub-agents, forks and peers,
  and theirs, each once, a fork's inherited prefix left out), read from the
  start of the program, up to 64 followed at once; a record that cannot
  follow is read when the children change and when a run ends. A remote peer
  with no session here, and a session that cannot be read, add nothing and
  show no error. The context segment, the cache segment and the run line stay
  the session's.
- The tokens segment and the run line show new and cached input as two
  independent figures once any was cached, "14.0k↑ 398k⚡ / 9.1k↓" (was
  "412k↑ (398k⚡) / 9.1k↓", ↑ all input and ⚡ a part of it); without cached
  input they read as before. The tokens segment no longer has a short form: a
  narrow line drops it whole, the cost still outlasting it.
- The context segment shows the share of the window and then the last call's
  new and cached input, "ctx 41% 12.0k↑ 398k⚡" ("ctx 41% 410k↑" with none
  cached, "ctx 12.0k↑ 398k⚡" with no window known), in place of used/window
  size.
- The "sent to the model" line has a key of its own, Ctrl-S (the selected
  row's, or every row's), instead of following Ctrl-O; Ctrl-O and Ctrl-R no
  longer open it. A click on a row still flips its output.

## v0.0.45 - 2026-12-18

### Changed

- The "sent to the model" line follows the output switch (ctrl+o, or a
  selected row's own flip) instead of the reasoning one, so keeping reasoning
  expanded no longer opens every sent line.

## v0.0.44 - 2026-12-18

### Added

- `view.Late.IsError`: the late output is marked as an error result (the tool
  ran and its answer says it failed), read with `agentsession.IsErrorOf`.

### Changed

- A call whose output is marked as an error result is failed, as one whose
  entry says `failed` is. A completed late result marked so reads
  `completed with an error` in the failed color, and its renderer is handed a
  failed call.
- Requires agentturn v0.0.57, agentsession v0.0.48, openresponses v0.0.27 and
  agenttool v0.0.40.

### Fixed

- A background call's expanded row no longer repeats its interim receipt once
  the late result has arrived: it draws its head only.
- A long tool head is clipped in its middle, with an ellipsis, so the tags after
  it (such as `(untrusted)`) stay on its line; the late result's head too.

## v0.0.43 - 2026-12-18

### Fixed

- A collapsed late result whose renderer is bare no longer draws the tool's
  name twice: the renderer's head stands in for the name, as on the call's row.

## v0.0.42 - 2026-12-18

### Added

- `view.Call.Late`: set on the call a renderer is handed to draw a call's late
  result, whose `Output` is then the late output and `State` is ended.

### Changed

- A late result is drawn by its tool's renderer, as an ordinary result of that
  tool is (a command's output, a peer's answer as markdown), with its status
  and task on the head line; the "sent to the model" line still follows it.
  Where no renderer draws it, it is plain text as before.

## v0.0.41 - 2026-12-17

### Added

- A late output of a call (agentsession format 0.26) is drawn as the call's
  result row, as a delivered result is, with its status (completed, failed,
  cancelled) and task; the call shows "[background] · task <id>" while only
  its interim output exists and "→ result below" after, and a call with only
  an interim output is listed in `Model.Open`.
- An event is a row of its own (name, origin with the call above, time,
  payload as compact JSON), and a gap is one dim line.
- What an adapter sent the model in place of an item (a presentation) is a
  collapsed line under its row ("sent to the model as a user message (by
  claudecli)") that opens with ctrl+r as reasoning does.
- `view.Row.Late`, `Interim`, `Event`, `Gap` and `Sent`, and the types
  `view.Late`, `Interim`, `Event`, `EventOrigin`, `Gap` and `Sent`.

### Changed

- Dependencies: agentsession v0.0.47, agentturn and agentturn/session v0.0.56, agenttool and agenttool/mcpclient v0.0.39, openresponses v0.0.26, agentkit v0.0.32. The binary's adapter takes `WithAcceptedIssuers()` for the removed `WithProviderSlugs()`.

## v0.0.40 - 2026-12-16

### Added

- Ctrl-X lists the peers and sub-agents of the session shown, running
  ones first, with how long each has run or when it ended, kept current as
  their records grow; Enter watches one, and in its view Ctrl-X lists its
  own. Ctrl-C closes the list.
- `console.WithChildLabel`, for the host's name of a child in the list,
  the tree and the banner.
- `view.Model.LastEntry`. A run with no end that has written nothing for
  half an hour is shown as "no end recorded", not as running.
- A session opened from the tree (a child, a peer, an origin) is
  followed as it is recorded, when the record can: its items appear as
  each is written, and the banner says whether its run goes and for how
  long, when it ended, or that the view stopped updating and why.
- `client.SessionFollower`, an optional `Record` that follows another
  session of its store, and which `client.RecordOf` returns.
- `view.Link.SpawnID` and `view.Link.Time`.
- A read-only view says when the main session waits for your answer.

### Changed

- Esc goes back one level of views and restores the scroll and the
  selected row of the level it returns to.
- In a view of another session, shift+tab says the mode is the main
  session's and changes nothing.
- In a view of another session, ctrl+c goes back (or copies a
  selection) and never cancels the run or quits. Its banner and hint no
  longer offer "continue from here", which was refused there.

### Fixed

- A long line cut to the screen, such as an error of several kilobytes,
  no longer slows every key and redraw. It was cut a character at a time,
  measuring the whole rest each time; it is now cut in one pass.

## v0.0.39 - 2026-12-13

### Changed

- A long session no longer slows typing, the spinner or scrolling. A
  key in the input resizes the conversation's viewport and keeps its
  content, where it laid the whole conversation out again. A layout
  keeps the drawn blocks of settled rows (committed, with no call in
  motion, in the background or asked about) and the wrapping of turn
  headers and quiet lines, so a spinner tick or a streamed delta draws
  only what changed. The conversation is paged by the TUI's own
  viewport, which measures only the lines on screen; bubbles' measured
  every line on each refill for a horizontal scroll the TUI never uses.
  At 800 turns (26,000 lines) a key went from 267 ms to 0.06 ms, a
  spinner tick or a model update from 267 ms to 13 ms.
- The input grows with what is typed to a third of the screen before it
  scrolls, where it stopped at five rows: no fewer than five on a short
  screen, no more than fifteen on a tall one.

## v0.0.38 - 2026-12-10

### Added

- A child that began from its parent's conversation is drawn by its
  own entries. A subsession that is a fork, one whose header carries
  both `base` and `spawned_by`, opens with its parent's path to the
  base, and the view showed that conversation as the child's.
  `view.Origin.Inherited` is how many entries the viewed line inherited;
  the model leaves them out of `Rows`, `Calls`, `Usage`, `Run`, `Worked`
  and `Links`, so the child's cost and tokens are what it spent, while
  `LastCall` and `Cache` read the whole line, since its requests carry
  it. The TUI draws one line above the rows, "forked from session … at
  entry …: N entries of its conversation inherited, shown there", which
  the cursor passes. An ordinary fork, with no `spawned_by`, is shown
  whole as before.

### Changed

- Dependencies: agentsession v0.0.45 (format 0.24, in which delegated
  work is counted once across a session and the children that inherit
  its conversation), and agentturn and agentturn/session v0.0.49 (a
  call's child as a fork of its caller).

## v0.0.37 - 2026-12-08

### Added

- Listening, and the open work under the run line (agenttool RFC 0002,
  draft 0.5). The view folds every `agenttool.background` record into
  `view.Model.Open` (`[]view.Open`: Kind, ID, CallID, Tool, What,
  Started, Consent, MayStart): the work a call started, a task or a
  process, until its ended record or a delivered result settles it, and
  the session's watched sources (kind `source`, beside no call) until
  their ended record, `lost: the session restarted` included. The latest
  started record wins, so a `Ref` rewrite lists the work once. While no
  run goes and nothing waits on the person, open work that may start a
  run (a task, a source only with consent) makes the run line say
  `◎ listening · 2 tasks, 1 source` instead of `○ idle`, and the
  title's state `console.TitleListening`, but only while the client is
  attached to a live harness: once a feed stops it reads idle, and the
  rows stay under `open when the record stopped`. Whatever is open is listed under the run
  line, whatever the conversation's scroll and whether a run goes or
  not: four rows, then `+N more`, each its kind, the call's tool and a
  label from its arguments or the source, its consent, and `since
  HH:MM` (with the date when not today); a row that may not start a run
  is dim. A short terminal collapses the rows to one summary line. A
  call that started several works lists each. Needs agenttool v0.0.36
  (`Background.Consent`, `Background.Source`, `ValidConsent`).
- Dependencies: agenttool v0.0.36 (the `Background` record's consent
  and source), agentturn and agentturn/session v0.0.48, and agentkit
  v0.0.28 (the binary and the tests).

## v0.0.36 - 2026-12-08

### Fixed

- The client no longer freezes on an empty code block. A fence with no
  lines under it, which every code block is for a moment as a reply
  streams, sent the layout of its lines into a loop that never ended,
  on the program's goroutine: the screen stopped on a half-written
  reply and no key, Ctrl-C included, was read. Since v0.0.30.

## v0.0.35 - 2026-12-08

### Added

- Pasted images. `console.WithPasteAttachment` has a paste (the paste
  chords, Ctrl-V, and now Alt-V, which Windows Terminal passes on where
  it keeps Ctrl-V; or a terminal's paste with no text) ask the host for
  what the clipboard holds that is not text, and puts it in the input
  as `[image #1]` at the cursor; paste again for `[image #2]`. A line
  sends each attachment its text still refers to:
  `console.Line.Attachments` (`console.Attached`) and
  `console.Line.Content`, the text with each image just after its
  reference. Without `WithSubmit` the client sends that content.
- The person's row says what a message holds besides text, on a dim
  line under it: `▣ image image/png 84 KB`, `▣ file name`, `▣ video`.

### Changed

- Dependencies: agentkit v0.0.27, agentsession v0.0.44, agenttool
  v0.0.35 and agentturn v0.0.47 (tasks and tool events, agenttool RFC
  0002); the client's contract is unchanged.

## v0.0.34 - 2026-12-06

### Changed

- The tokens segment and the run line say the tokens in one short
  notation, sent up, cached in parentheses marked ⚡, received down:
  "412k↑ (398k⚡) / 9.1k↓" (was "tokens 412k sent = 398k cached + 14.0k
  uncached · 9.1k received"), and "(19s · 1.3M↑ (1.2M⚡) / 534k↓)"
  on the run line (was "1.3M↑ = 1.2M cached + 98.0k uncached / 534k↓").
  On a line too narrow the cached part goes first, "412k↑ / 9.1k↓".
- On a status line too narrow for every segment, the tokens go before
  the cost that prices them, though the cost is drawn after them. The
  segments keep their configured order.
- The cost is taken call by call, not over each model's summed usage, so
  a price that depends on a request's size (a higher rate past a prompt
  length) is right. `view.Price` takes the calls, `[]view.ModelCall`
  (was the usage by model); `view.Calls` lists a line's model calls,
  `view.Sum` adds them up, and `view.Model.Calls` carries them.
- The cost segment says dollars and cents, "$0.40" (was "$0.4000"). The
  session pane's cost line does too.

## v0.0.33 - 2026-12-06

### Changed

- The context segment no longer splits its input into cached and new:
  it says how much of the window is in use, "ctx 41% 410k/1.0M". The
  session's cached and uncached input, and its output, are the `tokens`
  segment's.
- The tokens segment says what was sent and received, and the input it
  splits is cached and uncached: "tokens 412k sent = 398k cached +
  14.0k uncached · 9.1k received" (was "tokens 412k in = 398k cached +
  14.0k new · 9.1k out"). The run line's split says "uncached" too,
  "(19s · 1.3M↑ = 1.2M cached + 98.0k uncached / 534k↓)".

## v0.0.32 - 2026-12-06

### Changed

- The model segment names the model by its name alone, "X", with the
  record's beside it while they differ, "B (record: A until the next
  run)"; the `model ` label is dropped.
- The context segment splits the last model call's input into the
  cached and the new once that call was served any from its cache, as
  the tokens segment does: "ctx 41% 410k/1.0M = 398k cached + 12.0k
  new". On a line too wide for the terminal the split is shed first, so
  "ctx 41% 410k/1.0M" stays before any segment is dropped.
- The run line's figures split the turn's input into cached and new once
  any was cached: "(19s · 1.3M↑ = 1.2M cached + 98.0k new / 534k↓)".
- Dependencies: agentkit v0.0.26 (the binary and the tests).

## v0.0.31 - 2026-12-06

### Changed

- A copy writes a message's role dot as its word: the copied message
  starts `user: ` or `agent: `, so pasted text says who spoke. The
  indent under the dot is still left out, and a selection that starts
  after the dot copies the text alone.

## v0.0.30 - 2026-12-06

### Added

- A call that starts work going on after it returns (a process left
  running, a sub-agent run in the background) is drawn in motion until
  that work ends: the running dot, ` [background]` and how long the
  work has gone on; then as a done call that says how it ended
  (` · ended: exited 0`). It is read from the agenttool `Background`
  records the tool writes beside the call (`view.Call.Background`,
  `view.CallBackground`); a delivered result that answers the call ends
  it too. The run line does not count it: background work does not make
  the session read as running.
- A delivered background result is drawn in the color of the call that
  started its work even when that call is not on the screen (folded, or
  on an earlier stretch): the view names that call's tool from the
  record (`view.Delivery.CallTool`). Before, such a result fell back to
  the unclassified color.

### Fixed

- A code line in the agent's markdown that runs past the width now goes
  on at its block's indent, in its colors, not back at the column of
  what the block sits in (the left edge, a list's column, a quote's
  bar). glamour wraps a code block with the text around it, after
  indenting it; the client joins each broken line again and wraps it
  under the block, keeping the spaces the break dropped.
- A list item's second paragraph is drawn on lines of its own under the
  item's text, set apart by a blank line, not run into the end of the
  first paragraph ("itemsecond paragraph") or onto the last line of a
  code block before it.
- A wrapped line of a list item or a code block no longer runs one
  column past the width when it ends in a comma, a period or another
  character glamour breaks after: lipgloss's wrap kept that character
  on a line it did not fit on.

## v0.0.29 - 2026-12-06

### Added

- The project's instructions a host composes into a user message (a
  message whose record names its instruction layers, every one an
  `agentsmd` file) are a condensed row like the system prompt's:
  `▸ instructions · agentkit/AGENTS.md, dax/AGENTS.md (2.1k chars, click
  to show)`, dim, one line, the paths cut to the width with `+K more`.
  Selected, a click or Ctrl-O shows each file under a dim line with its
  path, its content rendered as Markdown; the global Ctrl-O leaves it
  condensed. The row is told by the record's marks, never by its text;
  a text not in agentsmd's shape is shown as it is.

### Changed

- The status line names cached and new input in one place, with one
  scope. The `tokens` segment is the session's totals and splits their
  input, "tokens 412k in = 398k cached + 14.0k new · 9.1k out" (cache
  writes counted as new), or "tokens 412k in · 9.1k out" when nothing
  was cached; on a narrow line it sheds the split and keeps the totals.
  Out is now joined with " · " in place of ", ". The `cache` segment
  says only the cache's state, "cache warm", "cache 4m12s" or "cache
  cold": it no longer shows the last request's "41.0k cached, 7.2k new"
  beside the countdown, which used "cached" for a different scope than
  the tokens segment did. The expiry note is unchanged.

### Fixed

- A list item in the agent's markdown that runs past the width now goes
  on under its own text, not back at the list's column under its bullet
  or number; a nested item's lines stay at its own level. glamour wraps
  a list as one block, so the client wraps each item's lines again
  after it. A line break inside an item's source now reads as a space,
  as CommonMark has it; paragraphs, quotes, code blocks and tables are
  drawn as before.

## v0.0.28 - 2026-12-06

### Fixed

- Quitting with ctrl+c twice in quick succession while a run went could
  hold the exit for the whole drain timeout, twice, and warn that a run
  did not end. The program quit before it ran the first ctrl+c's cancel
  command, and that command was counted as an intent still in flight,
  so the waits at exit could never see every intent answered. An intent
  is now counted when its command starts, and none is sent once the host
  settles at exit. This was the flaky `TestRunLetsALateSteerLandBeforeItsAbort`.
- The keys screen's note that the terminal may send Ctrl-Shift-C as
  Ctrl-C no longer shows on a terminal that speaks xterm's
  modifyOtherKeys without the kitty keyboard protocol. The client now
  asks the terminal about modifyOtherKeys at start; an answer to that,
  or to the kitty query, or a Ctrl-Shift-C arriving, drops the note.
  `github.com/charmbracelet/ultraviolet` is now a direct dependency (the
  answer arrives as its event type).

## v0.0.27 - 2026-12-06

- Dependencies: agentturn v0.0.46 (its `session` module too) and
  openresponses v0.0.23. `client` recognises a Control that offers no
  drop by agentturn's root `ErrNoDrop` and no longer imports agentturn's
  `front/control`, the HTTP front it had taken only that error from; a
  remote drop that meets a bare 404 or 405 (a proxy, a wrong URL) is
  now an error the client reports, not a drop it silently skips.

### Changed

- The cache segment's countdown runs from when the last request was
  sent, not when its response ended: the response's timestamp less its
  `latency_ms`, so a long streamed answer no longer overstates the time
  left. A run still settling counts from its start, not from the moment
  the client last saw it going. `view.Cache.Refreshed` now holds the
  request's start; a response with no latency counts from its timestamp.
- The `tokens` segment names the input the provider served from its cache,
  "tokens 48.2k in (41.0k⚡), 1.3k out", once any was. The `cache`
  segment, idle with time left, shows the last request's split after the
  countdown: "cache 4m12s · 41.0k cached, 7.2k new", cache writes counted
  as new. Warm or cold, no split.
- On a line too wide for the terminal, detail goes before segments: the
  cache split first, then the tokens' cached count, and only then whole
  segments from the right. On an 80-column terminal with cached input the
  cache countdown no longer drops off the line.

### Fixed

- The first ctrl+c clears the steers the client holds only once the
  drop has gone. A refused drop puts their texts back in the waiting
  lines, shown with the drop's error, instead of losing them while the
  agent may still run them. Nothing held is handed on in between.
- A mouse press cancels the "ctrl+c again to exit" arming, as a key
  does, so the next ctrl+c cancels again rather than exiting.
- The keys screen says that, on a terminal that did not answer the kitty
  keyboard protocol, Ctrl-Shift-C arrives as Ctrl-C: with nothing
  selected it cancels or quits. The line is left out when the protocol
  was answered.
- A row with no item, neither a message nor a call, a fold or a prompt,
  is drawn as `[empty row]`: the renderer no longer calls a method on
  its nil item.
- A clock that reads before a call's or a run's start (an event time
  from another host) is clamped where the span is taken, so it shows
  zero and never a negative time.

### Added

- `view.Row.ResultOf` and `view.Row.Delivery` (`*view.Delivery`): a
  background sub-agent's answer or process's exit, delivered back into the
  conversation, names the call that started it, and its framed result is
  read apart from the framing (kind, id, outcome, command, payload). A
  client can draw it as the call's own row, linked to it, rather than as a
  message; a result whose text is not recognised is still a message.
- A delivered result is drawn as the tool's row, not a message: `↩`, the
  tool's name in its origin's color, the header's words (`task-3 finished
  after 3m`, or a process's command and exit status), `(call above)`, and
  the payload behind ctrl+o (a sub-agent's answer as markdown). The call
  it answers says `→ result below`, and ctrl+l moves the cursor between
  the two. Such a call is never folded into a quiet run.
- `view.Prompt.Reordered`: a config entry that lists the same system
  prompt parts in another order is a change row, and the row says
  `system prompt changed (parts reordered)` where it said an empty
  change before. The model is sent different instructions, so the row
  stays.
- `toolview.Origin` (`Unknown`, `Workspace`, `Harness`) and
  `console.WithToolOrigin`, which classifies a call by its tool's name
  so the host can say which tools act on the workspace and which are the
  agent's own machinery; `console.Palette` and `console.WithPalette`, the
  colors the conversation is drawn in (role dots and labels first; each
  field documented with its default). The person's and the agent's dots
  and labels take `Palette.User` and `Palette.Agent`. The defaults are
  Solarized's accents as hex (user blue, agent cyan, workspace yellow,
  harness orange, unknown violet, running magenta, the band base02); any
  color string overrides its field.
- A call's row is drawn in its tool's origin's color in every state: the
  dot, the name, and while it runs the spinner, the `[running]` state and
  the elapsed clock (no longer the run's blue; the timeout's warn color
  past four fifths of it stays). A quiet run of one tool marks its line
  in that tool's color. `Palette.Running` (default Solarized magenta)
  replaces the run line's blue and is the only color the run line takes.
- The person's own messages are banded: every line of one is drawn on
  `Palette.UserBackground` (default Solarized base02), padded to the
  width, so it reads apart from the automated rows. Delivered results, reminders and
  the agent's and the calls' rows get no band; `"none"` turns it off.
  Copy still yields the plain text.

## v0.0.26 - 2026-12-05

### Added

- A sub-agent's call reads as an answer: a renderer that is the new
  `toolview.Answerer` hands back the call's answer as markdown, which is
  drawn rendered, in a block of its own under the call's line, its
  first lines and `… N more lines (ctrl+o)` while collapsed. The calls
  the sub-agent made are a `· N calls` count on that line, shown one
  line each, the newest few, while it runs, and whole, before the raw
  arguments, when the call is expanded. A renderer that is no
  Answerer, or declines, draws the call as before.
- The system prompt is a condensed row at the top of the conversation,
  `▸ system prompt · 3 parts, 12.3k chars`, and a config entry that
  changes it adds a row naming the parts it added, rewrote and dropped.
  Clicking the selected row, or Ctrl-O on it, shows each part's ID,
  source, size and text, and the parts left out. `view.Row.Prompt`
  (`view.Prompt`, `view.PromptPart`) carries it, resolved by
  agentsession's settings fold; `console.WithoutSystemPrompt()` hides
  the rows.

- Copy and paste follow the OS: Cmd-C and Cmd-V on macOS, Ctrl-Shift-C
  and Ctrl-Shift-V elsewhere, where the terminal passes the chord on.
  Ctrl-C with a selection drawn and Ctrl-V still copy and paste. The
  keys screen names the chords and the modifier-drag that gives the
  terminal its own selection. `console.WithCopyKeys` and
  `console.WithPasteKeys` set other chords.
- `console.WithMarkdownCode(dark, light)`: the host sets the color of
  inline code in the agent's markdown, on a dark terminal and on a light
  one; an empty color keeps the default.
- `console.WithRoleLabels()`: each message is drawn under a "user" or
  "agent" label line, as before the role dots.
- A running call shows how long it has run, and its timeout when the
  host gives one with `console.WithCallTimeout(f)`: `· 12s / 2m` after
  `[running]`, in the warn color past four fifths of the timeout.
  `view.Call.Started` holds when the call was handed to its tool, from
  the record's dispatch entry or, live, a clock given with
  `view.WithClock`.
- A `cache` status segment for the provider's prompt cache, from the
  time the host gives in the new `StatusLine.CacheTTL` and the last
  model response on the record: "cache warm" while a run goes, a
  countdown while idle ("cache 4m12s", yellow in its last minute), and
  "cache cold" once it expired. At the expiry, while idle, the status
  line notes once that the next prompt resends the whole context, with
  its size, `StatusLine.CacheBell` rings the bell too, and
  `StatusLine.CacheExpired`, when the host gives it, is called then,
  once, off the program's goroutine (dax raises a herdr notification). The segment
  is in the default line after the model and hides without a TTL or
  while no response has reported caching, so an embedder that sets no
  TTL sees no change. `view.Model.Cache` (`view.Cache`) is what the
  record says of the cache.
- `console.WithTitle` sets the terminal's window title to what the host
  makes of a `console.Title`: the session's ID, the model and what the
  agent is doing (`TitleIdle`, `TitleWorking`, `TitleWaiting` on a
  permission or a question, `TitleStopped`, `TitleError`), so a
  multiplexer's pane or a tab shows it. Without it no title is set.

### Changed

- Inline code in the agent's markdown is an accent, an amber on a dark
  terminal and a brown on a light one, on its grey cell, where it was a
  grey a shade off the text and read as more of it. A fenced block keeps
  its highlighting.
- Collapsed reasoning is a line of the list it sits in: a reasoning
  row of one line and the one-line calls and quiet runs' lines around it
  have no blank line between them, under any header. A message, a call
  with a body and reasoning shown still stand apart.
- A message's role is a dot inline with its first line, where it was a
  label line over it: blue for the person's words, green for the
  agent's, the text indented under it. A message the host composed
  keeps its label, which says where it came from. A copy leaves the dot
  and the indent under it out: a copied message reads as its text.
- Dependencies: agentkit v0.0.24, agentsession v0.0.43, agentskill
  v0.0.14, agenttool v0.0.32, agentturn and agentturn/session v0.0.45,
  openresponses v0.0.22.
- The mouse acts in the area it starts in. The wheel over an input
  taller than its rows scrolls the input, not the conversation; a drag
  in the input selects the input's text alone (typing replaces it,
  ctrl+c copies it without the prompt); a drag in the conversation or
  on the status line stays on the rows it started in.
- Ctrl-C cancels before it exits. With anything in flight (a run going
  or about to start, an abort, calls or a question waiting, an input
  queued) the first one drops the input queued on the agent (a new
  intent, `client.Drop`, which `client.Direct` answers with the
  control's `DropQueued` when it is an `agentturn.Dropper`, and with nil
  otherwise), aborts the run, drops the lines not yet handed on and
  says "ctrl+c again to exit"; a second one exits, until the
  cancel has ended and three seconds more, or another key. A signal does
  the same. Before, a prompt sent and not yet started, or a queued
  input, quit at the first, and the input queued on the agent stayed
  for the next run to take. The queued list leaves out what an
  `agentturn:dropped` entry withdrew.

## v0.0.25 - 2026-11-27

### Changed

- `console.WithCompletion`: the host is asked about the empty word
  after a space or a tab that follows a word, so it can list what may
  follow (a command's subcommands) before any of it is typed.
  `Completing.Word` is then empty and `Before` ends in the space. A
  completion whose `Text` ends in a space asks about the next word at
  once. An empty input and the start of a line are still not asked
  about. A host that returns nothing for a word it does not know needs
  no change.

## v0.0.24 - 2026-11-27

### Added

- `toolview.Span.Syntax` and `toolview.Code`: a renderer says a span is
  code, by a file's name (`main.go`) or a language's (`go`), and the
  conversation draws it in that language's colors, on a change's band
  for an added or removed line. A span with no syntax, or one no lexer
  knows, is drawn by its role as before; with 16 colors or none a
  changed line stays green or red and is not highlighted.

## v0.0.23 - 2026-11-27

### Added

- `toolview.Loud`: an optional interface of a renderer. When `Loud()` is
  true the tool's calls are never folded into a quiet run, however short
  their output, so a call whose row shows what it did (an edit's diff)
  is always drawn. `view.WithLoud` is the same for `view.Outline`, which
  now takes options.

### Changed

- Consecutive turns of work are one block. Two or more turns in a row
  that each hold a call and no message of the assistant's are drawn
  under one header, `turns 1–8 · 10 calls`, with their calls in order
  and no header between them; before, only turns whose every call was
  quiet joined, so a session was a column of `turn N` headers over one
  call each. A quiet run may now cross the turns of a block, and its
  line opens straight onto its calls. Ctrl-O or a second click on the
  header folds the block. The `turns 2–3 · ran …` line and the `run:`
  stop are gone.
- A collapsed call's count is on its own line: `○ read a.go  · 118
  lines`, not a second line under it. This holds for a renderer's body
  of one dim line and for the client's own `· N lines (ctrl+o)`; a
  count that does not fit the width stays under its call.
- A line a change adds or removes is a band: a tinted background, green
  or red, that runs to the width, fitted to a dark or a light terminal,
  where it was green or red text. The tints are muted where the terminal
  draws every color and the palette's own where it draws 256; with 16
  colors or none a change is green or red text as before. An edit's `+3 −1` on its call's line
  is text as before.
- Two one-line calls, or quiet runs' lines, under one header have no
  blank line between them; a call with a body under it still stands
  apart.
- `view.BlockRun` is a run of turns of work, not of quiet turns. A run
  block's `Items` are set, cut over all its turns' rows; its
  `ResponseID` is its first turn's; and its `Calls` and `Tools` count
  every call in it, not the quiet ones.

## v0.0.22 - 2026-11-26

### Added

- `console.WithReasoningShown()` starts the conversation with every
  reasoning row expanded, its text shown as it streams, instead of
  collapsed to its length; that includes reasoning inside an expanded
  quiet run. Ctrl-R still toggles it.

## v0.0.21 - 2026-11-25

### Fixed

- A call the policy allowed with a reason (dax's "allowed by read") now
  folds as quiet. `view.Outline` took any `Call.Reason` as loud, and a
  rule that allows a call records one, so in a real session no call was
  quiet and nothing folded. Only a verdict other than proceed, a hold, a
  withdrawal, a cut-off or a question makes a call loud.

## v0.0.20 - 2026-11-25

### Added

- `view.Outline(Model) []Block`: a pure projection of a model's rows into
  turns (one model response each, with the outputs sent back for its
  calls) holding loud rows and quiet runs (each maximal stretch of quiet
  calls, their outputs and the reasoning around them, even one call), and
  runs of turns (two or more consecutive turns that are quiet through and
  through). A call is quiet when it ended, its output is on the record,
  short (at most 5 lines and 400 runes), not failed, and nothing is
  asked of the person. `Model.Rows` is
  unchanged.
- The conversation shows the outline. Every response has a one-line dim
  header (`turn 3 · 2 calls → 2 outputs · 1 failed`, `turn 4 · answer`),
  counts only: the model holds usage per line, not per response. Inside a
  turn a quiet run is one line (`ran 2 bash, 1 read · 6 lines out`, with
  the lines of output it folded), in order with the rows around it; a run
  of quiet turns is one line (`turns 2–3 · ran 2 bash · 3 lines out`) in place of their headers, and expands to the turns as they are
  drawn elsewhere. Ctrl-O or a second click expands a line, or folds a
  turn to its header; a turn with a running or waiting call, or a live
  row, is never folded, and a running call is never inside a summary.
  Headers and lines are stops of the row cursor, and copy takes a
  collapsed line.
- `toolview.Bare`: an optional interface of a renderer. When `Bare()` is
  true its head stands in for the tool's name on the collapsed call line
  (`○ $ ls`, not `○ bash $ ls`); a declined head falls back to the name
  and arguments, and expanded the name is always drawn.
- `toolview.Summarizer` and `toolview.Summarizers`, and
  `console.WithToolSummarizers`: an embedder sums up a quiet run, or a run
  of turns, whose calls are all of one tool in a line of its own; the
  client's counts by tool name are the fallback when the summarizer
  declines or panics, and for several tools.

## v0.0.19 - 2026-11-16

- Security: the input line no longer takes a bidi control. The
  textarea's own sanitizer drops C0 and C1 controls but kept U+061C,
  U+200E-F, U+202A-E and U+2066-9, so a typed key, a paste (ctrl+v's
  read of the clipboard included), a host's completion put in with Tab
  or a line from the host's history could put a right-to-left override
  in the line about to be sent. Each now loses the bidi set
  `view.Clean` removes, as do the editor's text and a line given back
  after a refusal, and the cursor stays where the text puts it; every
  other character is kept.
- Fixed: ctrl+v's paste of the clipboard is the client's, not the
  textarea's: the clipboard's text, read in a command, arrives as a
  paste and is put in the input only if the input is still on screen,
  so switching to the tree or a read-only view before it answers no
  longer fills the hidden input.

## v0.0.18 - 2026-11-16

- Dependencies: agentkit v0.0.20, agentmemory v0.0.14, agentsession
  v0.0.40, agentturn and agentturn/session v0.0.41, openresponses
  v0.0.21. A kit's `WithAfterToolCall` now chains and a compaction
  budget of 0 is no budget; the binary sets neither.
- Changed: with agentturn v0.0.41 an answer the provider ended
  incomplete with an empty reason ends the run stopped at the output
  limit, where v0.0.40 ended it done, so the conversation says "the
  answer was cut at the model's output limit" under it and the
  `stopped` segment names the cut, live and from the record.
- Added: a compaction's record detail names the budget the fold was
  made under ("budget 4000 tokens", "no budget"), from the `fold`
  member agentturn/session v0.0.41 writes; an older record says
  nothing of it.
- Security (#56): text the client did not write no longer reaches the
  terminal with control characters in it. A carriage return or an SGR
  in a call's policy subject could draw over the permission panel's
  "about:" line, and an OSC 8 link, a cursor move, a window title or a
  clipboard write in model or tool text was passed to the terminal's
  renderer. Every C0 control but newline and tab, DEL, every C1 control
  and the bidirectional formatting characters are now dropped before
  styling or Markdown, in the transcript (messages, refusals, reasoning,
  calls and outputs, a renderer's spans), the run's end note, the
  permission and question panels, run and stream errors, the tree, the
  record panes, the status line, the queued, submit and completion
  lines. Added `view.Clean`, the one cleaner, for an embedder to use
  too, and `view.CleanLine`, which also turns newlines and tabs into
  spaces: the client uses it where it lays text out as one row (names,
  IDs, errors, the status line, the tree, completions, a panel's
  fields), so a newline in a policy's subject can no longer add an
  "about:" line to the permission panel, and a multi-line error no
  longer pushes the input off the screen. A panel's question, subject
  and address are cut to three rows, ending "… (ctrl+o)", and each
  run of white space in a panel's fields, its arguments included, is
  drawn as one space, so padding cannot push a command's tail past the
  cut. Expanded with ctrl+o, a call's row shows the whole of what its
  panel asks: the permission's question and subject, the host's
  offered rule, and a tool's question, the call it asks about, that
  call's subject and the question's address.

## v0.0.17 - 2026-11-15

- Dependencies: agentkit v0.0.19, agentmemory v0.0.13, agentsession
  v0.0.39, agentturn and agentturn/session v0.0.40, openresponses
  v0.0.20, agentsmd v0.0.6 (indirect).
- Changed: with agentturn v0.0.40 a run the provider's content filter
  stopped, or whose answer its output limit cut, ends stopped with the
  cause `content_filter` or `max_output_tokens`, where v0.0.39 ended it
  done; the status line's `stopped` segment says the last run stopped,
  as for any other cause.
- Added (#54): the transcript shows a message's `refusal` parts after
  "refusal:", where it showed only the text, so a provider's refusal
  read as an empty assistant turn. A run the provider's content filter
  stopped ends with "the provider refused: content filter" under the
  conversation, with the details' extension members such as
  `anthropic.refusal_category`, and one whose answer the output limit
  cut with "the answer was cut at the model's output limit"; the
  `stopped` status segment names both. Both are read from the record
  once the run's end entry lands (the new `view.Run.Cause` and
  `view.Run.Incomplete`), so a reopened session or a late viewer shows
  them too; `view.Turn.Incomplete` carries the live end's details until
  then. A cut answer says so under another stop that followed it (the
  stop hook, the turn limit), and the inspect panes and the tree
  describe a refusal-only message by its refusal.
- Fixed (#53): the powerline status line draws a block's text light on
  a dark block and dark on a light one, where it drew every colored
  block's text black, which could not be read on black (dax's default
  `user` color) or blue. Of the basic colors 0, 1, 4, 5, 8 and 12
  count as dark; 16 to 255 and `#rrggbb` are judged by relative
  luminance.
- Fixed: `client.Copy` copies a run end's new `Incomplete` details,
  their extension members included, and leaves out its `Notes` and
  `Quarantined` and a pending call's `Notes`, which the view does not
  read, so a copy keeps nothing the agent holds.

## v0.0.16 - 2026-11-06

- Dependencies: agentturn and agentturn/session v0.0.39, agentsession
  v0.0.38, agentkit v0.0.17, agentpolicy v0.0.20, agenttool v0.0.30,
  openresponses v0.0.19.
- Changed: with agentsession v0.0.38 the binary raises every session it
  appends to to format 0.21, and so does an embedder that takes this
  release's floor by version selection (dax). A reader built on
  agentsession before v0.0.38 refuses those files until it is upgraded.
- Changed (#49): whose words a user message is comes from agentsession's
  `WordsOf` (format 0.21's trigger kind `human`), as the new
  `view.Row.Words` and `view.Queued.Words`. The TUI labels the person's
  words "user", a message the host composed by where it came from ("not
  your words"), now including one sent under another trigger kind with
  no layers or trust, and a message no trigger claims "user
  (unclaimed)". Sessions recorded before format 0.21 claim nothing, so
  their typed lines now read "user (unclaimed)"; lines sent over
  agentturn's front/control without `WithTriggerClaims` read as
  composed ("sent by control: not your words"). A live row reads as its
  entry will, a drained queued input's from its queued entry. A queued
  input's `visible`, `trust` and `instructions_part` are read from
  format 0.21's members first and agentturn v0.0.37's interim
  `agentturn:` members after, so a hidden owed input stays hidden after the bump; a copied
  input queued under the person's trigger (agentturn's `Queued.Copied`)
  is not shown as theirs.
- Changed (#50): `client.Direct` sends a steer through the control's
  `Accept` when it is an `agentturn.Accepter` (agentkit's `Control`,
  front/control's `Client`, a bare agent): it returns once the steer is
  queued, and a steer that misses the run's last drain is taken by a
  run the agent starts after it, where before it waited for the next
  prompt. A follow-up still goes through `Queue`. `Direct` sets no
  trigger: the embedder claims the person's words.
- Fixed (#50): `console.Run` aborts again after canceling its context
  at exit, so a run the agent started for a steer it accepted after the
  first abort, which the cancel does not end, is not left writing to the
  store the caller closes. A steer accepted before that abort starts no
  run since agentturn v0.0.39 (agentturn#312), which settles its
  delivery aborted. Run first waits, at most a second, for intents
  still in flight, so a steer typed just before the quit lands before
  the first abort, and exit does not wait out the drain timeout and
  warn that a run did not end.
- Changed (#50): the binary claims what is typed at its terminal as the
  person's (a trigger of kind `human`, source `terminal`, on prompts and
  steers, and the answerer of a reply), so its sessions record typed
  lines as the person's words.
- Added (#51): the inspect panes read agentpolicy v0.0.20's `replace`
  verdict. A replacement of the policy ends the plain grants
  (`Engine.Grant`, `GrantOver`) as of its entry, "ended by the policy's
  replacement", and leaves grant sets in force; the session summary
  lists each replacement with its new default, the default's note, its
  sources and its reason, and a call's detail the replacement in force
  when it was decided.
- Added (#31): `console.WithStatus` makes up the status line:
  `StatusLine` with a position (`StatusTop`, `StatusBottom`, under the
  input's lower bar, its notices on a row just over it), a style (`StatusPlain`, `StatusPowerline`), the
  segments in order (built-ins `BuiltinSegments()`: time, tokens, cost,
  model, context, retry, turn, session, verified, stopped; and the
  host's, `Host` by name as `func() Segment`, "" hiding one), colors
  per segment with thresholds for the numeric ones (`SegmentColor`,
  `Threshold`), the window the `context` segment divides by (`Window`)
  and `Updates`, which redraws the line when a host segment changes.
  `Run` refuses a segment it does not know, and a color for one. Without the option the line
  is today's (`DefaultStatusSegments()`), except that a line too wide
  for the terminal drops whole segments rather than being cut at a
  column. `view.Model.LastCall` (`view.ModelCall`) is the viewed line's
  last model call with its usage, which the context segment reads.
- Changed (#31): the status line left unconfigured, too wide for the
  terminal, now drops whole segments from the right and keeps its
  notices (a read-only view's banner, a stopped feed, the client's note),
  where before the whole line was cut at the last column.
- Added (#7): `console.StatusLine.Model`, the model the host runs next.
  The model segment names it from the start, with the record's model
  beside it until a run under the host's lands ("model B (record: A
  until the next run)"), so a resumed session shows the configured
  model before the first prompt. The binary passes its `-model`.
- Added (#43): Shift-Tab sends `client.NextMode`, an intent that names
  no mode, for the host to move to its next one and show it in a status
  line segment of its own. `client.Direct` refuses it with
  `client.ErrNoModes`; the refusal shows on the status line.
- Changed, breaking (#41, #42): the permission panel's `client.Answer`
  carries what the person meant per call, not the control's answer:
  `Answer.Calls` is a list of `client.CallAnswer` (the call, a `Verdict`
  of `VerdictApprove`, `VerdictRefuse` or `VerdictStop`, the typed
  reason, and for an approval a `Grant`, `GrantOnce`, `GrantSession` or
  `GrantSaved`, with the host's `Rule`), where `Answer.Answers` held
  `agentturn.Answer`s. `client.Direct` builds the answers with
  `client.AnswerOf` (an approval, or "The user refused this call." with
  the reason, as an output for a refusal and `agentturn.Refuse` for a
  stop, each by "human") and makes no grant; `client.WithAnswers`, a
  new `DirectOption`, gives it a product's own words.
- Changed (#42): in the panel, n refuses and lets the run go on (the
  model reads the refusal), where it ended the run; s refuses and
  stops it. Both take an optional typed reason. These are dax's REPL's
  keys.
- Added (#41): `console.WithGrantOffer` asks the host, per permission
  and off the program's goroutine, for a `client.GrantOffer` (the rule
  an approval would grant, and whether it can be kept beyond the
  session). With one, the panel shows the rule beside a (approve with a
  session grant) and A (approve with the grant kept), and the intent
  carries the grant for the host's controller to make. These are dax's
  REPL's keys; a keeps meaning "allow with a note" on a question. A
  asks to confirm before it answers (Enter saves the rule, any other key
  goes back, a key the client takes first such as Tab or Esc included),
  so one slip cannot keep a rule beyond the session.
- Added (#45): `console.WithCompletion` completes the input from the
  host. As the word that ends at the cursor changes, the host's
  function is asked (`console.Completing`: the input up to the cursor,
  the word, whether a run goes), off the program's goroutine with a
  one-second timeout, and its `console.Completion`s (text and a line of
  help) are listed over the input: Up and Down choose, Tab puts the
  chosen text in place of the word, Esc closes the list. With no list
  open Tab cycles the pane as before. The client gives a slash or an @
  no meaning, and sends an `@path` as typed. The function is asked on
  every keystroke that changes the word, with no debounce, so calls may
  overlap: it must be safe for concurrent use.
- Added (#47): `view.WithHidden` (a `view.Option`; `view.New` takes
  options) and `console.WithHidden` list what the record marks hidden:
  an input the host queued with `visible` false (`view.Queued.Hidden`)
  and a hidden item entry (`view.Row.Hidden`), marked "hidden" and
  never the person's words (a user message's `Words` is composed
  whatever the trigger says, and with no trigger). The "(hidden)" tag
  goes beside a row's other tag, so a hidden quarantined output keeps
  its warning. Without it nothing changes.
- Added (#47): `view.Branch.Open` counts the calls a branch the view is
  not on left owed an output (its last run's pending calls, or the
  calls a run that never ended dispatched), and the tree shows it ("1
  call waiting"), so a dispatch left on another branch after a restart
  is seen before the head moves there.

## v0.0.15 - 2026-11-04

- Dependencies: agentturn and agentturn/session v0.0.37, agentsession
  v0.0.37, agentkit v0.0.16, agentpolicy v0.0.19, agenttool v0.0.29,
  openresponses v0.0.18, agentmemory v0.0.12 (now direct).
- Changed: with agentsession v0.0.37 the binary raises every session it
  appends to to format 0.20, and so does an embedder that takes this
  release's floor by version selection (dax). A reader built on
  agentsession before v0.0.37 refuses those files until it is upgraded.
- Changed, breaking: `view.Run` holds an `openresponses.Usage`, which
  openresponses v0.0.18 made not comparable, so a `Run` can no longer
  be compared with `==`.
- Changed: the inspect panes read a skill grant from what agentpolicy
  v0.0.19 records as members (`grant`, `source`, `scope`), no longer
  from the reason: a revocation ends only its source's set under its
  scope, a scope's revocation only that scope's sets, and an activation
  replaces its source's set under its scope ("replaced at"). A grant
  shows the scope it was made under. A record written before v0.0.19 is
  still read by its reason.
- Added: a call the record holds a `result` for and no output (agentturn
  v0.0.36's `PendingReturned`: its tool returned and the process
  stopped before the batch's outputs were appended) is
  `view.CallReturned`, "ran; its result is recorded", with the result
  as its output. It is listed with the cut-off calls, never asked
  about, since agentturn's Resume refuses an approval of it; before, it
  read as cut off and may have run.
- Added: `view.Call.Failed`, an output the record marks `failed` or a
  tool that ended with an error live, shown as "failed"; and
  `view.Call.Withdrawn`, the reason of a dispatch withdrawn before the
  tool ran (a `reject` with `withdrawn`), shown as never started; a live
  `tool_end` marked `Withdrawn` says so at once, and is not a failed
  call. A live `tool_end` that agentturn marks `Cut` reads as cut off,
  not ended.
- Added: `view.Row.CopiedFrom`, the session a copied item (format 0.15
  `copied_from`) was taken from, shown as context copied from another
  session; and `view.Row.LeftOut`, `LeftOutQuarantined`,
  `LeftOutOmitted` or `LeftOutPlaceholder`, from the `omit` in force at
  the viewed line, so an output a guard quarantined is shown as sent to
  the model as the quarantine's placeholder, and a trimmed item as left
  out.
- Changed: answers to a running call's question name `agenttool.ByHuman`,
  as the permission panel's answers already do.
- Changed: the binary's model adapter leaves out other providers'
  slug-prefixed items (`openresponses.WithProviderSlugs()`), since its
  endpoint is a provider's own API.
- Changed: the session pane folds memory manifests with agentmemory's
  `ManifestFold` (v0.0.12) in place of a local copy that had drifted
  (#4). A manifest recording a block the product left out whole
  (`dropped`) hashes and folds as agentmemory's does, where the copy
  refused a delta carrying it, and reads "memory block left out this
  turn"; a refused record says whether its base was unresolved or it
  was malformed.
- Fixed: after a restart, a call its hold marks held (agentturn/session's
  `agentturn:held`), deferred only beside another call's question, is
  no longer asked about, and the asked call's question names the part
  of it the hold records (`agentturn:subject`), as the live end already
  did (#9). The view reads the hold decision's members, so no media is
  resolved and a sidecar session needs no blob reader for it. A held
  call is drawn deferred after a restart as on the live path, never as
  open or running, and `view.Call.HeldBeside` marks one held only beside
  another's question: "waits on its batch's question".
- Fixed: a call's detail in a fork shows the dispatch of a call in the
  fork's prefix, which the session the fork was made from holds
  (`agentsession.OriginDispatches`, read through the record): "dispatched
  in origin SESSION, off this path: may have run", with its key, where
  it said "dispatch: none recorded" (#5). An origin the store does not
  hold shows none; a chain of forks that does not end is shown. The
  call's state is read through the session, so a prefix call is no
  longer "never_started" under the fork's records promise.
- Added: `client.Lister`, an optional capability of a `client.Record`:
  `List(ctx, parentSession)` gives the summaries of the sessions whose
  header names the session as parent (agentsession RFC 0003, List).
  `RecordOf`'s record offers it.
- Added: the tree lists the sessions made from the followed one under
  "sessions made from this one", each with the entry it was made at,
  when the record can list them (#6): a listed session with a base, no
  spawned_by and no link of this session naming it, most likely a fork,
  since a header alone cannot tell a fork from a judge. Subsessions and
  children a host started stay with the links. Such a session opens
  read only.
- Added: `console.WithHistory(past, record)`: Up on the input's first
  line and Down on its last walk the lines sent, newest first, from the
  host's history on, and bring the draft back (#44). The host keeps the
  file; `record` is handed each line as it is sent, a slash line or one
  the submit function refuses included. A recalled line is sent only
  with Enter.
- Added: Ctrl-G opens the input in `$VISUAL`, or `$EDITOR`, on a private
  temporary file, and puts what was saved back in the input without
  sending it (#46). The file is removed afterwards; no editor or a
  failing one is said on the status line, and the key is refused while
  a question or a permission is answered. The editor must wait for the
  file (`code --wait`). What the input held when a refusal's reason or
  a question's note takes it over comes back after the answer, and
  after an intent's refusal that lands while a reason is being typed,
  which drops the half-typed reason as Esc does.
- Added: a message the host composed from text the person did not write
  (agentturn v0.0.37's `WithProvenance`: instruction layers, a source,
  trust) is shown as such, "composed from LAYERS, sent by SOURCE, LABELS:
  not your words", never under "user": on the record (the item's
  `instructions_part` and `trust`), live (`ItemStart`/`ItemEnd`'s
  `Provenance`, copied by `client.Copy`) and in the queued list (the
  queued entry's `agentturn:instructions_part` and `agentturn:trust`).
  `view.Row.Provenance` and `view.Queued.Provenance` carry it. Live and
  on the record alike a message is marked by its layers or its trust;
  a provenance naming only a source marks nothing, as the record cannot
  tell it from the run's trigger (agentturn#303). A queued
  input marked hidden (`agentturn:visible` false) is not listed, as its
  item is not shown once drained.
- Fixed (security): a key pressed as a permission or question panel
  opened was taken as its answer, so a `y` typed in the middle of a
  steer approved the call at once. A panel takes no answer for half a
  second after it opens: keys typed meanwhile stay with the input line,
  and Enter sends nothing until the panel is answered.
- Fixed: a head on the universal root is the empty line, never read as
  "no head" (the view now takes the follower's leaf as given).
- Dependencies: agentsession v0.0.28, up from v0.0.27, and agentkit
  v0.0.14, up from v0.0.13. A redacted session now hashes
  independently: a redactor gives each redacted response the
  `request_hash` of the request the redacted session rebuilds for it,
  so readers verify it with no exception for redacted entries. The
  inspect pane's verify tally, which has none, no longer reports a
  redacted session made under that rule as FAILED, which answers the
  report in #38.
- Added: the session pane of a redacted session says so (#38): "redacted
  from PSEUDONYM (profile P)", with its counts of redacted and native
  entries. Since format 0.19 `redacted_from.session` is the original's
  keyed pseudonym, so the pane never offers it as a session to open. A
  session whose ID is not the one its `redacted_from` derives
  (`agentsession.CheckRedactedID`) is noted, as `agentsession verify`
  notes it, and does not fail. An entry's pane gives the original
  entries a redacted entry was made from ("made from original entries
  3-7"), or says the redaction added it.

## v0.0.14 - 2026-10-18

- Dependencies: agentsession v0.0.27 (format 0.13), agentturn and
  agentturn/session v0.0.30, agenttool v0.0.23, agentpolicy v0.0.17,
  agentkit v0.0.13, openresponses v0.0.15.
- Fixed: agentturn v0.0.29 → v0.0.30 clears an entry's `redacted`
  member when the recorder copies an entry it read (a callee link copied
  onto another branch, the env a child is written with), so a redacted
  session the binary resumes takes its run as native entries.
- Changed: with agentsession v0.0.27 the binary raises every session it
  appends to to format 0.13, and so does an embedder that takes this
  release's floor by version selection (dax). A reader built on
  agentsession before v0.0.27 refuses those files until it is upgraded.

## v0.0.13 - 2026-10-13

- Dependencies: agentsession v0.0.24 (format 0.12), agentturn and
  agentturn/session v0.0.28.
- Changed: with agentsession v0.0.24 the binary raises every session it
  appends to to format 0.12, and so does an embedder that takes this
  release's floor by version selection (dax). A reader built on
  agentsession before v0.0.24 refuses those files until it is upgraded.
- Added: `view.Link` names a callee in another system (`URL`, `Task`,
  `Context`) on a subsession or peer link, and `CancelSent` when a
  cancel notice names the link. A cancel notice is folded into the link
  it names and never listed as a link of its own. As in agentsession's
  `Callees`, it marks only a link that landed before it.
- Changed: the tree labels a peer as a peer and a subsession in another
  system apart from one of this store, with its URL, task, call and
  session, and any subsession or peer with "cancel sent" when one was
  sent. A link that names no session cannot be opened: selecting it
  says so and stays on the tree. A real A2A run shows its callees once
  agentturn's recorder writes them as links (agentturn#252, not yet
  released).
- Added: a call's detail pane lists its callees, with the dispatch each
  belongs to and whether a cancel was sent or the callee answered the
  call.

## v0.0.12 - 2026-10-11

- Dependencies: agentturn and agentturn/session v0.0.27, agentpolicy
  v0.0.16, agentkit v0.0.12.
- Changed: `client.Direct` sends a `Reply` with the Controller's
  context, as agentturn's `Control.Reply` now takes one. The view holds
  no identity: an embedder that knows who answered wraps the Controller
  and adds `agentturn.ContextWithAnswerer` to a `Reply`'s context, and
  the record names them; without it the answer is unattributed.
- Changed: the binary and the tests build their kits with
  `agentkit.WithQuestionEvents()`. Since agentkit v0.0.12 a kit puts a
  tool's question as an event only when asked to; without it the
  question goes unasked.
- Changed: a note given with an accept of a question about a call
  reaches the model as the person's own message after the batch's
  outputs (agentturn v0.0.24), no longer appended to the decision's
  note the call reads.

## v0.0.11 - 2026-10-10

- Changed: agentconsole is the view and is not the controller (#33,
  #34). It takes the session through a `client.Record` and agentturn's
  events through a `client.Source` (`Subscribe` and `State`, which an
  `agentturn.Control` has), and sends what the user asks as intents to a
  `client.Controller`: `console.Run(ctx, record, source, controller,
  ...)`. The TUI keeps no runs of its own and nothing blocks on one:
  whether a run goes, and a run's error, are the view's, from the
  events. The view reads agentturn's events (`view.View.Live` takes an
  `agentturn.Event`), copied by `client.Copy` and queued by
  `client.Live`, so it sees what they carry: whether a pending call was
  only held, the part of a call a question is about, whether a held call
  was dispatched before, what stopped a run (`view.Turn.Cause`) and what
  failed it (`view.Turn.Err`).
- Added: the intents, plain values in `client`: `Prompt`, `Queue`
  (steer or follow-up), `Abort`, `Answer` (the permission panel's),
  `Reply` (a question's, the note included) and `ContinueFrom`. A
  `client.Controller` returns promptly, nil or a refusal the client
  shows. `client.Direct(control)` maps them onto an `agentturn.Control`:
  a prompt or an answer returns once its run has started, or with the
  error that kept it from starting; `ContinueFrom` goes to a control
  with a `ContinueFrom` method (agentkit's) and is refused with
  `client.ErrNoHeadMove` otherwise. A product writes its own controller
  for intents it handles itself.
- Added: `client.RecordOf`, a `Record` over a `session.Recorder`'s
  store.
- Added: the permission panel shows the part of a compound call the
  policy asked about (`view.Permission.Subject`) and says when a call
  was started before it was held and may have run
  (`view.Permission.MayHaveRun`). The status line says what stopped
  the last run (`view.Turn.Cause`).
- Added: a question's answer carries the user's words: `a` allows with
  a note, and a refusal's reason is the answer's `Note`
  (`agenttool.Answer`). A question with a form to fill can only be
  refused; a URL question shows its URL.
- Added: `console.Submit.FollowUp` queues a line for when the run would
  stop (`agentturn.QueueFollowUp`). A submission with more than one of
  a prompt, a steer and a follow-up is refused.
- Fixed: a call the policy only held beside another call's question is
  no longer asked about while the run's end is in hand; the answers to
  the batch release it (the first part of #9). After a restart every
  pending call is still asked about, since the record cannot tell them
  apart.
- Removed: `client/native` and `client/kitbackend`, and `client.Backend`,
  `client.Control`, `client.LiveEvent` and its event types,
  `client.FromEvent`, `client.Question` and `client.Reply`. What the
  backends did around a run is agentkit's `Kit.Control`, and a
  question is agentturn's `Question` event answered with `Reply`.
- Changed: `cmd/agentconsole` assembles its agent with agentkit and
  drives it through `Kit.Control`.
- Changed: requires agentturn v0.0.22, agentkit v0.0.10, agentpolicy
  v0.0.15 and agenttool v0.0.22.

## v0.0.10 - 2026-10-10

- Added: `console.WithSubmit`, which hands each line the user submits to
  the program running the client, which decides what it is: a prompt
  (`Submit.Prompt`), a steer (`Submit.Steer`) or neither, with a reply
  shown over the input (`Submit.Reply`). `console.Line` carries the text
  and whether a run was going. The function runs off the program's
  goroutine, one line at a time; a line submitted meanwhile is shown
  waiting, and an error is shown with the line given back to the input.
  Without the option a line is a prompt or a steer, as before. The
  client gives a slash no meaning of its own: a product's commands are
  the product's.

## v0.0.9 - 2026-10-06

- Changed: the model's messages are labelled "agent", not "assistant",
  in the conversation, in the tree's branch labels (`view.Branch.Label`)
  and in the detail pane's title, and the user's messages in the
  conversation "user", not "you", as the tree and the pane name them. `view.Branch.Role` still holds the
  record's role.

## v0.0.8 - 2026-10-06

- Added: per-tool rendering of calls. `console.WithToolRenderers` takes
  a `toolview.Renderer` by tool name (new package `toolview`); a
  renderer gives the head after the call's name and the body under its
  line, as lines with roles the client styles, and may decline either,
  which shows the call as before. It reads only `view.Call`, so it draws
  a call streaming, under a permission, running and from a session's
  history alike, and needs nothing from the tool: an MCP tool's calls
  can be drawn too. Expanded (ctrl+o) the raw arguments are still shown
  above the body, and the permission panel still shows them as given.
- Added: `view.Call.Schema`, the parameters schema of the call's tool as
  the config in force at the call holds it, so a renderer can tell the
  tool it was written for from another of the same name.
- Changed: the spinner turns in the dot of the run line and of each call
  in motion, in place of ●, instead of at the right edge, where it was
  far from the eye. A call's dot goes back to ○ when it ends, and the
  run line's when the run does.
- Changed: while a run goes, the run line says what it is doing, after
  the turn's figures, in place of "running": "waiting" on the model,
  "thinking", "writing", "calling read" while a call's arguments stream
  or it waits to run, "running read" (or "running 3 tools") while tools
  run, and "retrying" after a failed model call.

- Added: a steer typed while a run goes is listed over the input,
  "queued: …", from the moment it is sent until the run takes it into
  the conversation, and an input left for the next run as "queued for
  the next run: …". The list is the record's queued entries
  (`view.Model.Queued`, new type `view.Queued`); the native backend's
  steer now writes its queued entry before the agent takes it, so it
  shows at once even while a tool runs quietly. A steer that cannot be
  written says so and gives its text back to the input.
- Changed (breaking): `client.Control.Steer` is
  `Steer(ctx, items...) error`. The context carries a trigger for the
  record; the error says the input was not queued.
- Changed: `native.New` (and so `kitbackend.New`) hands the agent the
  inputs a resumed session, or a fork's base, still owes: a steer or
  follow-up queued before an abort and a quit is listed as queued and
  taken by the next run, after its prompt, rather than dropped.
- Added: Shift-Enter puts a new line in the input, where Enter sends it;
  in a refusal's reason too. A terminal reports Shift-Enter apart from
  Enter only over the kitty keyboard protocol, so Alt-Enter and Ctrl-J
  do the same for the rest. The keys screen lists them.
- Fixed: an input ending in a line break (a paste that ends in one, now
  a typed one too) was sized a row short, and scrolled its first line
  out of view.

## v0.0.7 - 2026-10-06

- Added: the assistant's messages are rendered as markdown with glamour
  (CommonMark with GitHub's tables, task lists, strikethrough and bare
  links, code blocks highlighted), in its dark or light style by the
  terminal's background, wrapped to the conversation's width. Its style
  is fitted to the conversation: no margin, no "##" before headings,
  inline code a muted gray, a one-column quote bar. Links are OSC 8
  hyperlinks. What the user typed is shown as typed. New dependency:
  `charm.land/glamour/v2`; `github.com/yuin/goldmark`,
  `golang.org/x/text` and `golang.org/x/net` are required past the
  advisories in the versions glamour asks for.
- Changed: the run's state (running, aborting, requires action, idle)
  moves from the status line at the top to a run line of its own above
  the input, in color, with a spinner at its right edge while
  a run goes. A tool call's row starts with a dot as the run line does,
  in place of its gear: ● in motion (its arguments streaming, or the tool
  running), ◆ waiting on a permission, ○ at rest, so its name lines up
  with the run's state. A call in motion is drawn in the run line's color,
  with the same spinner at the right edge, in the run line's spinner's
  column. A blank line sits on each side of the run line.
- Added: the run line shows the current turn's figures after its state,
  while the run goes or waits on a permission: how long it has run and
  the tokens its model calls took in and gave out, as
  "(19s · 1.3M↑ / 534k↓)". `view.Model.Run`, of the new type `view.Run`,
  carries them: the last run on the viewed line, by its start and end
  entries, and the usage of its model calls. Token counts keep three
  figures (534k, not 534.0k), on the status line too.
- Added: the status line leads with the session's time working, as
  "time 4m12s": the runs on the line, each from its start entry to its
  end entry, and the current turn's time so far. `view.Model.Worked`
  carries the runs that ended.
- Fixed: the input is drawn on the terminal's own background. bubbles'
  textarea gave the line the cursor is on a background of its own (ANSI
  black on a dark terminal, color 255 on a light one), a band of another
  color across the input on most terminals.
- Changed: the terminal toolkit is Bubble Tea v2 (`charm.land/bubbletea/v2`
  v2.0.10, with bubbles v2 and lipgloss v2), and Go 1.26 is the floor. No
  exported name changed. Ctrl-/ opens the keys on terminals that speak the
  kitty keyboard protocol, which name it as itself. A paste never answers
  a permission or a question, and goes nowhere on the tree, the keys or a
  read-only view.
- Added: the MIT license.
- Fixed: a mouse selection on the conversation stays on the text it
  covers. Before, it was fixed to the screen, so a run streaming below it
  (or the wheel) moved the text out from under it and ctrl+c copied
  whatever had scrolled into its place. Now it moves with the text, and
  ctrl+c copies the selected text even when it has scrolled out of sight.
  A selection on the status line, panes or input stays fixed to the
  screen.
- Added: a click on the input puts its cursor on the cell clicked (the
  end of the row when past its text), and leaves the selected row and
  its pane, as Esc does.
- Added: a click on an item of the tree selects it, and a click on the
  item already selected opens it, as Enter does.

## v0.0.6 - 2026-10-04

- Changed: a function call's row is one line while it is collapsed. The
  arguments show as their key=value pairs, each value clipped to 60
  runes, instead of the raw JSON, and a call that has ended shows none
  of its output, only a hint of how many lines it holds; Ctrl-O or a
  second click on the row shows the raw arguments and the whole output
  as before. The state suffix stays only while the call has not ended,
  and a running call shows the last lines of the output a tool reports
  as it goes, five by default, instead of only the first.
- Fixed: the session pane did not refresh when a run ended: the final
  update of the run's view could arrive while the prompt was still
  returning, with the pane still held for the run, and nothing after
  that asked for its data again. It is recomputed when the prompt
  returns.

## v0.0.5 - 2026-10-04

- Added: a mouse drag selects text on any part of the terminal client's
  screen — the conversation, the panes, the top bar — and the selection
  stays drawn until the next key or press; the terminal's own selection
  cannot reach the client, since the client has the mouse. Ctrl-C with
  a selection drawn copies it to the terminal's clipboard with OSC 52,
  which works over ssh too, as a desktop's copy does; it drops the
  selection, so the next Ctrl-C is the abort or the quit it always was,
  and with nothing selected Ctrl-C is that interrupt. A click with no
  drag between the press and the release still selects the row under it
  (a second one expands it). The copied text is what the selection holds
  with the layout's padding trimmed; a terminal that does not take
  OSC 52 (iTerm2 needs "Applications in terminal may access clipboard"
  on) copies nothing. `tui.WithCopier` and `tui.Clipboard`, where a copy
  goes, are the console's: `console.Run` writes the sequence to the
  output the program renders to.

## v0.0.4 - 2026-10-04

- Added: `client.Cost` names the price hook, and `console.WithCost` /
  `tui.WithCost` feed it to the client. The status line shows a running
  total of token usage and the session's cost, and the session pane shows
  usage split by model; a model without a price is named as unpriced.
- Changed: the prompt is a wrapping text area that grows to five rows,
  then scrolls, instead of one line that scrolled sideways, and a pasted
  value keeps its newlines.

## v0.0.3 - 2026-10-04

- Added: questions a running call puts to the user. A host asks with
  `native.Backend.Ask` (and `kitbackend.Backend`, by embedding), which
  blocks until the client replies or the call's context ends; live
  subscribers get `client.QuestionAsked` and `client.QuestionClosed`, one
  that attaches while a question waits included, and `Control.Reply`
  answers. The view lists them as `Model.Questions`.
- Added: the terminal client asks a question while the run goes, ahead
  of a permission: `y` allows, `n` refuses with an optional reason, `Esc`
  goes back. A sub-agent's call its policy holds and a tool's own yes/no
  question are both asked this way.
- Changed: `client.Control` has `Reply`; a backend of an embedder's own
  implements it.

## v0.0.2 - 2026-10-03

- Added: with a row selected, Ctrl-O and Ctrl-R expand or collapse that
  row alone; with none they still apply to every row, and doing so drops
  the rows' own toggles.
- Added: a left click selects the row under it, as Ctrl-P and Ctrl-N do;
  a click on the row already selected expands or collapses it.
- Changed: a bar above and below the input line marks where you type.
- Added: Ctrl-/ (or F1) shows every key the client takes; the input's
  placeholder says so.

## v0.0.1 - 2026-10-03

First release. agentconsole is a terminal client for agents on the
transparent-ai stack, and a library a coding agent embeds to get that
client. The design of record is `docs/plans/client.md`. The rule that
shapes it: the session record is the truth for what is committed, and
live events carry only what is not committed yet.

- Added: the contract, package `client`. `Backend` gives a client
  `Control` to act on the agent (`Prompt`, `Steer`, `Abort`, `Answer`,
  `State`, `ContinueFrom`), `Live` for what is not committed yet, and
  `Record` for what is (`Follow`, `Read`, `Refs`, `Verified`). It speaks
  the stack's own types, `openresponses.Item`, `agentturn.Answer` and
  `agentsession.Change`. `LiveEvent` narrows `agentturn.Event` to the
  events that carry no committed fact.
- Added: the reconciler, package `view`. A pure model that takes record
  changes and live events in and gives what a client renders out: the
  conversation's rows, with an in-flight item shown as overlay until the
  entry carrying it lands and then dropped, once; the turn's state; the
  permissions to answer; the calls a run left cut off; the branches. It
  waits for the entry and never for the event, and a run's end flushes
  the overlay only once the record has the run's end. A property test
  plays scripted runs against random interleavings of the two streams,
  resets and head moves.
- Added: the in-process backend, package `client/native`, over an
  `agentturn.Agent` and the `session.Recorder` writing its store. `Live`
  is the agent's subscription with an unbounded queue, so a slow client
  never stalls a run; `Record` follows the store with no polling.
  `ContinueFrom` moves the agent's head: it rebases the recorder, seeds
  the agent with the transcript and the pending calls of the branch,
  carries the reasoning attribution of the models, records the move as a
  leaf label, and puts everything back if any step fails. A leaf label, a
  fork's prefix and an entry that leaves a call without an output are
  refused.
- Added: the terminal client, a Bubble Tea model. The conversation, with
  streaming messages, reasoning (ctrl+r) and tool arguments and output
  (ctrl+o); the turn's state; permissions answered in place (y approves,
  n refuses with an optional reason); Enter prompts, or steers while a run
  goes; ctrl+c aborts a run and quits when idle; scrolling by keys and the
  mouse wheel.
- Added: the tree (ctrl+t). The session's branches, its origin when it is
  a fork and the sessions it linked. Up and down select, Enter views a
  branch or opens the origin read-only, and `c` continues from the
  selected branch, which moves the agent's head. A cursor over the
  conversation's rows (ctrl+p, ctrl+n) continues from a row with ctrl+b.
- Added: the record detail (tab). The selected row's entry, whether its
  request verifies and why not, the response's model and usage, a call's
  policy decision and who decided it, its dispatch, output and the skill
  grants in force, what a compaction folded; then the session summary
  (header, verification over the line, config, refs, the memory manifest
  with its checks and refusals). It is computed on demand from a snapshot
  of the session, never from the follower's.
- Added: package `console`, `Run(ctx, backend, ...Option) error`. It runs
  the program over any backend and does what the binary does: attaches
  the feeds before the program starts so no event of the first run is
  missed, turns SIGINT and SIGTERM into the client's interrupt, and after
  the program ends aborts a run still going and waits for it to write its
  end, so the caller can close its store. Options: `WithInput`,
  `WithOutput`, `WithWindowSize`, `WithDrainTimeout`, `WithWarn`,
  `WithoutSignalHandler`.
- Added: package `client/kitbackend`, `New(kit *agentkit.Kit, ...Option)`.
  The native backend over an `agentkit.Kit`: it builds the agent from the
  kit's config and options, attaches the kit's recorder and follows its
  store. Every run carries the kit's recorder and session, so the verdicts,
  the memory manifest, folds, a tool's question and its answer, and the
  skill grants of the conversation land in the session the client shows.
  `Answer` releases the calls the kit's engine held through
  `Engine.Release`; `ContinueFrom` ends the conversation's skill grants
  before the head leaves a branch and grants again those of the new one. A
  kit built with `agentkit.WithResumedSession` restores its pending calls,
  so a call held for approval before a restart is answered after it.
- Added: `native.New` takes options for a host that needs more than the
  agent: `WithRunContext`, `WithRelease` and `WithHeadMove`.
- Added: the binary, `cmd/agentconsole`, an agent in process against an
  OpenAI-compatible Responses endpoint (Ollama by default), recorded in a
  jsonl or content-addressed store, resumable by session ID or by ref, or
  by a named conversation.
- Changed: `client`, `client/native` and `view` are public packages and
  the stable surface of the library; the terminal model (`internal/tui`)
  and the record panes (`internal/inspect`) stay internal.
- Fixed: the detail pane recognises a skill's grants when the product
  names the rule source itself (`skill:NAME`) and not only agentkit's
  default (`agentskill:NAME`).
- Dependencies: agentkit v0.0.7, agentsession v0.0.21, agentturn and
  agentturn/session v0.0.16, agenttool v0.0.15, openresponses v0.0.14.
