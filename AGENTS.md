# agentconsole

A terminal client for agents on the transparent-ai stack. The design of
record is `docs/plans/client.md`; read it before writing code. The rule
that shapes everything: the session record is the truth for what is
committed, and live events carry only what is not committed yet.

## Module

- Module path: `github.com/ChristopherDavenport/agentconsole`.
- Go 1.26 is the floor.
- The library surface is `client`, `view`, `toolview` and `console`;
  `tui` and `inspect` stay under `internal/`. An embedder (dax) imports
  the public ones and calls `console.Run`. Adding an exported name is a
  decision for the plan's "Decided in implementation", since embedders
  pin it.
- agentconsole is the view and is not the controller. It takes the
  record (`client.Record`) and agentturn's events (`client.Source`) in,
  and sends what the user asks out as intents (`client.Intent`) to a
  `client.Controller`, which decides what they do; it holds nothing it
  can act on. agentturn's events and answers are its vocabulary, types
  only. `client.Direct` maps intents onto an `agentturn.Control`
  (agentkit's `Kit.Control` in process, agentturn's `front/control`
  `Dial` over a wire) and is the only call of a Control in the library
  packages. What a run needs around it (the recorder on its context, the
  engine's release of held calls, a question's elicitor, the head move's
  skill grants) is the kit's. No library package imports agentkit; the
  binary and tests do.
  - `client`: what the client reads through and says. `Record` (the
    session), `Source` (the events and the state), the intents
    (`Prompt`, `Queue`, `Abort`, `Drop`, `Answer`, `Reply`,
    `ContinueFrom`, `NextMode`) and
    `Controller`, `Direct`, `Live` (a source's events, copied, queued),
    `Copy` (what the view keeps of an event), `RecordOf` (a `Record`
    over a `session.Recorder`'s store), `Lister` (a `Record` that lists
    the sessions made from one, optional), `SessionFollower` (a `Record`
    that follows another session, optional), `Cost`.
  - `view`: the reconciler. A pure model: record `Change`s and
    agentturn's events in, what a client renders out. No goroutines, no
    I/O, no terminal. `Clean` drops the control and bidi characters
    from text the client did not write.
  - `toolview`: per-tool renderers of calls and summarizers of runs of
    quiet calls, which an embedder hands `console.Run`. A renderer reads a `view.Call` (the record's facts
    about the call and its tool's schema), never the tool, and returns
    lines with roles; the TUI styles them.
  - `console`: `Run(ctx, record, source, controller, ...Option)`, the program, the feeds,
    signals and the drain at exit. The input is the embedder's:
    `WithSubmit` hands it each submitted line to decide what it is,
    `WithHistory` gives the input the host's history to walk,
    `WithStatus` makes up the status line, the host's segments included,
    `WithCompletion` completes the input's word from the host,
    `WithChildLabel` names the peers and sub-agents it lists, and
    `WithGrantOffer` has the permission panel offer the host's rule, and
    `WithQuestionOffer` a question's.
  - `internal/inspect`: the record-detail panes, computed on demand from
    a snapshot of the session (`Record.Read`), never from the follower's
    session. It decodes the records other products write (policy
    verdicts, skill grants) from their JSON, and folds memory manifests
    with agentmemory's own `ManifestFold`.
  - `internal/tui`: the Bubble Tea model (conversation, turn status,
    permissions, input, the tree, the row cursor and the panes) and
    `Attach`, which feeds the view from the record and live streams and
    sends each `view.Model` to the program.
  - `internal/scripted`: the scripted model the tests share.
  - `internal/termtest`: a terminal emulator (`x/vt`) for the tests
    that run the program over a pipe, to read its screen.
  - `cmd/agentconsole`: the binary, an agent agentkit assembles in
    process, driven through its `Kit.Control`, a thin user of
    `console.Run`.
- No ACP backend yet. A later step.

## Rules

- The record is the truth. The view never invents a committed fact from
  a live event: it shows an in-flight item as overlay until the entry
  carrying it lands, then drops the overlay copy, exactly once. An item
  is never shown twice and never dropped before its entry exists.
- The view waits for the entry, never for the event. The recorder lags
  its events in two places (a config entry is written by the next
  entry-writing event; a model item that completes before the stream
  names its response is written at `response_end`), so a live
  `item_end` does not mean the record holds the item.
- A run's end flushes what is left of the overlay, but only once the
  record has the run's end entry too: the live event can beat the
  followed entries, and flushing early would drop an item its entry is
  about to replace.
- A live event's item is the agent's accumulator and keeps changing.
  Copy it in the subscriber, before the callback returns.
- `Change.Session` is valid until the next step of the follow. The view
  copies what it keeps, never the session.
- The contract grows when a feature needs it, not before.
- Text the client did not write goes through `view.Clean` before it is
  styled or rendered as Markdown, at the leaf where it meets a style:
  never write a model's, a tool's, a provider's or the record's string
  to the frame without it.

## The TUI

- The view is fed on goroutines under one lock (`tui.Attach`); the model
  only ever receives `ModelMsg` values and touches no view state.
- The TUI keeps no runs of its own. An intent is sent in a tea.Cmd and
  the controller answers promptly: taken, or refused with an error the
  TUI shows. Whether a run goes is the view's, from the events and the
  source's State, with a mark between sending a prompt or an answer and
  seeing its run start. Nothing blocks on a run.
- Tests drive `Update` and read `View()` against a real agent with a
  scripted model; no teatest.
- Anything that reads the session beyond the feed's steps (the tree's
  read-only views, the panes) runs in a `tea.Cmd` on a snapshot from
  `Record.Read`. Calling the feed from `Update` would deadlock: a step
  sends its model while holding the feed's lock, and the program's
  goroutine would be waiting for that lock.
- Viewing is local and continuing sends a `ContinueFrom` intent (with
  `Direct`, the control's head move, a rebase and a leaf label, when it
  has one); a refusal is shown. See the plan.

## Everyday commands

```sh
make check      # fmt, tidy-check, vet, staticcheck, govulncheck, race tests
make release VERSION=vX.Y.Z   # see below; pushes
```

## Releases

Annotated `v*` tags, as in the siblings: `CHANGELOG.md` keeps an
`## Unreleased` section in Keep a Changelog form, and `make release
VERSION=vX.Y.Z` dates it, runs `make check`, commits, runs
`scripts/release-guard.sh` (clean tree, tag new locally and on origin,
version above everything published, the first release being any vX.Y.Z),
tags with the changelog section as the message and pushes the branch and
tag atomically. `make release-guard TAG=vX.Y.Z` runs the guard alone.
Never run `make release` from an agent session without being asked.

Every sibling is required at a released version. To try an unreleased
sibling, use a workspace file kept outside the repository
(`GOWORK=/path/to/agentconsole.work make check`); never commit a
`go.work` or a `replace`. Run make targets with `GOFLAGS=-mod=readonly`
where the Go environment sets `-mod=mod`.

## Tests

Headless, offline and under `-race`: a scripted model (an
`openresponses.Streamer` built on the emitter), a store from
`agentsession`, a real `agentturn.Agent` with a real recorder, driven
through `client.Direct` over a kit's `Control` (or a bare agent, or
`front/control` in `httptest`); or no agent at all, a source fed events
by hand and a controller that keeps the intents. Assert
the rendered model at each step, not the event stream. A test that runs
the program over a pipe reads the screen through `internal/termtest`,
never the bytes written: the renderer writes only the cells that change,
so a streamed word is seldom whole in them.
