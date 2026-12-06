package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// armedFor is how long a second ctrl+c still exits once what the first
// cancelled has ended. A var so the tests need not wait it out.
var armedFor = 3 * time.Second

// armedNote is the note a ctrl+c that cancelled leaves on the status line.
const armedNote = "ctrl+c again to exit"

// disarmMsg ends the armed exit of the ctrl+c numbered gen, unless a
// later one armed it again.
type disarmMsg struct{ gen int }

// inFlight is whether anything the user started has not ended: a run
// going or about to (the sent and moving marks), an abort not seen
// through, calls waiting on an answer, a question open, input queued on
// the agent, or lines and steers the client has not handed on yet.
func (m *Model) inFlight() bool {
	if m.running() || m.aborting || m.handling || len(m.waiting) > 0 {
		return true
	}
	if m.view.Turn.State == view.RequiresAction || len(m.view.Questions) > 0 || len(m.view.Queued) > 0 {
		return true
	}
	m.steers.mu.Lock()
	defer m.steers.mu.Unlock()
	return len(m.steers.items) > 0
}

// interrupt is ctrl+c with nothing selected, and a signal. With work in
// flight the first one cancels it: it drops the input queued on the
// agent (a Drop), aborts the run, drops the lines and steers the client
// still holds, and arms the exit, which the next one takes. Idle, or
// armed, it quits.
//
// The Drop goes whenever anything is in flight, not only when the view
// lists queued input: the view lists what the record holds, and a steer
// just handed on, or one queued on an agent with no recorder, is on the
// agent before (or without) its entry; a drop of nothing is nothing. It
// goes before the Abort, on the same command, since a steer delivered behind a
// run starts a run of its own once that one ends, which an abort
// landing first would let happen.
func (m *Model) interrupt() (tea.Model, tea.Cmd) {
	if m.quitArmed || !m.inFlight() {
		return m, tea.Quit
	}
	abort := m.running() && !m.aborting
	if abort {
		m.aborting = true
	}
	cmds := []tea.Cmd{m.cancel(abort)}
	m.waiting = nil
	m.steers.mu.Lock()
	m.steers.items = nil
	m.steers.mu.Unlock()
	m.quitArmed = true
	m.armGen++
	m.setNote(armedNote)
	return m, tea.Batch(append(cmds, disarmAfter(m.armGen))...)
}

// cancel sends a Drop and then, when abort, an Abort, in that order on
// one command, and answers each as [Model.intend] does.
func (m *Model) cancel(abort bool) tea.Cmd {
	act, ctx := m.act, m.ctx
	m.inflight.Add(1)
	return func() tea.Msg {
		defer m.inflight.Done()
		done := intentDoneMsg{kind: "drop", err: act(ctx, client.Drop{})}
		msgs := tea.BatchMsg{func() tea.Msg { return done }}
		if abort {
			aborted := intentDoneMsg{kind: "abort", err: act(ctx, client.Abort{})}
			msgs = append(msgs, func() tea.Msg { return aborted })
		}
		return msgs
	}
}

// disarmAfter sends the disarm of ctrl+c gen after armedFor.
func disarmAfter(gen int) tea.Cmd {
	return tea.Tick(armedFor, func(time.Time) tea.Msg { return disarmMsg{gen: gen} })
}

// disarmLater ends the armed exit when msg is the latest arming's and
// what it cancelled has ended; while a run or its abort still goes it
// waits another armedFor, so the exit stays armed until the cancel
// completes and a little after.
func (m *Model) disarmLater(msg disarmMsg) tea.Cmd {
	if !m.quitArmed || msg.gen != m.armGen {
		return nil
	}
	if m.running() || m.aborting {
		return disarmAfter(msg.gen)
	}
	m.disarmQuit()
	return nil
}

// disarmQuit ends the armed exit, and its note with it.
func (m *Model) disarmQuit() {
	if !m.quitArmed {
		return
	}
	m.quitArmed = false
	if m.note == armedNote {
		m.setNote("")
	}
}
