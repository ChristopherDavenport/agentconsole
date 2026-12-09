package tui

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// Line is a line the user submitted in the input.
type Line struct {
	// Text is what was typed, without the space around it.
	Text string
	// Running is whether a run was going when the line was taken up.
	Running bool
	// Attachments are what the input's pastes put in it that Text still
	// refers to, in the order their references first appear.
	Attachments []Attached
}

// Submission is what the model does with a line, as the submit function
// decided: a prompt starts a run, a steer queues into the one going, a
// follow-up queues for when the run would stop, and a reply is shown
// over the input. A reply may come with any one of them; an empty
// submission does nothing.
type Submission struct {
	Prompt   []openresponses.Item
	Steer    []openresponses.Item
	FollowUp []openresponses.Item
	Reply    string
}

// WithSubmit hands each line the user submits to fn, which decides what
// it is. fn runs off the program's goroutine, one line at a time in the
// order they were submitted; its error is shown and the line is given
// back to the input. Without it, a line is a prompt when idle and a
// steer while a run goes.
func WithSubmit(fn func(context.Context, Line) (Submission, error)) Option {
	return func(m *Model) { m.submit = fn }
}

// submitDoneMsg is the submit function's answer about text.
type submitDoneMsg struct {
	text string
	s    Submission
	err  error
	// cancels is the model's count of cancelling ctrl+c presses when the
	// line was taken up: a line taken up before one is not handed on.
	cancels int
}

// errPromptAndSteer is a submission that asks for more than one of a
// prompt, a steer and a follow-up: the line would go to the model twice.
var errPromptAndSteer = errors.New("more than one of a prompt, a steer and a follow-up")

// errPromptRunning is a prompt while a run goes, which the agent would
// refuse; its refusal would end the busy state of the run that goes.
var errPromptRunning = errors.New("a prompt while a run goes; steer it instead")

// submitted takes a line up through the submit function, or keeps it
// until the line before it is answered.
func (m *Model) submitted(text string) (tea.Model, tea.Cmd) {
	m.waiting = append(m.waiting, text)
	m.err, m.answer = "", nil
	m.relayout()
	if m.handling {
		return m, nil
	}
	return m, m.handleNext()
}

// handleNext hands the oldest waiting line to the submit function. It
// is asked whether a run goes once the line before has been acted on, so
// a prompt the earlier line started makes this one a steer if fn says
// so.
func (m *Model) handleNext() tea.Cmd {
	if len(m.waiting) == 0 {
		return nil
	}
	text := m.waiting[0]
	m.waiting = m.waiting[1:]
	m.handling, m.handled = true, text
	fn, ctx, l := m.submit, m.ctx, Line{Text: text, Running: m.running(), Attachments: m.atts.in(text)}
	cancels := m.cancels
	return func() tea.Msg {
		if !m.inflight.begin() {
			return nil
		}
		defer m.inflight.end()
		s, err := fn(ctx, l)
		return submitDoneMsg{text: text, s: s, err: err, cancels: cancels}
	}
}

// submitDone acts on what the submit function decided, then takes up
// the next waiting line.
func (m *Model) submitDone(msg submitDoneMsg) (tea.Model, tea.Cmd) {
	m.handling, m.handled = false, ""
	if msg.cancels != m.cancels {
		// A ctrl+c cancelled while this line was with the submit function:
		// it is dropped, not handed on, and the lines behind it go on.
		m.relayout()
		return m, m.handleNext()
	}
	err := msg.err
	switch {
	case err != nil:
	case nonEmpty(msg.s.Prompt, msg.s.Steer, msg.s.FollowUp) > 1:
		err = errPromptAndSteer
	case len(msg.s.Prompt) > 0 && m.running():
		err = errPromptRunning
	}
	var cmds []tea.Cmd
	switch {
	case err != nil:
		m.err = "submit: " + err.Error()
		// Nothing was sent: give the line back to edit or send again,
		// unless something else is being typed.
		if m.in.Value() == "" {
			m.setInput(msg.text)
		}
	default:
		if msg.s.Reply != "" {
			m.answer = strings.Split(strings.TrimRight(msg.s.Reply, "\n"), "\n")
		}
		switch {
		case len(msg.s.Prompt) > 0:
			cmds = append(cmds, m.prompt(msg.s.Prompt...))
		case len(msg.s.Steer) > 0:
			cmds = append(cmds, m.steer(msg.text, agentturn.QueueSteer, msg.s.Steer...))
		case len(msg.s.FollowUp) > 0:
			cmds = append(cmds, m.steer(msg.text, agentturn.QueueFollowUp, msg.s.FollowUp...))
		}
	}
	cmds = append(cmds, m.handleNext())
	m.relayout()
	return m, tea.Batch(cmds...)
}

// prompt starts a run with items.
func (m *Model) prompt(items ...openresponses.Item) tea.Cmd {
	cmd := m.intend("run", client.Prompt{Items: items})
	return tea.Batch(cmd, m.spin())
}

// nonEmpty counts the lists that hold an item.
func nonEmpty(lists ...[]openresponses.Item) int {
	n := 0
	for _, l := range lists {
		if len(l) > 0 {
			n++
		}
	}
	return n
}

// answerMaxRows is the most rows a reply takes over the input, and a
// third of the screen is the most it takes on a short one.
const answerMaxRows = 12

// submitLines are the lines the submit function has not answered yet,
// and its last reply, one row each and dimmed.
func (m *Model) submitLines() []string {
	if !m.typing() {
		return nil
	}
	var rows []string
	if m.handling {
		rows = append(rows, dimStyle.Render(truncate("  sending: "+view.CleanLine(m.handled), m.width)))
	}
	for _, l := range m.waiting {
		rows = append(rows, dimStyle.Render(truncate("  waiting: "+view.CleanLine(l), m.width)))
	}
	limit := max(min(answerMaxRows, m.height/3), 1)
	for i, l := range m.answer {
		if i == limit-1 && len(m.answer) > limit {
			rows = append(rows, dimStyle.Render(truncate("  ... "+itoa(len(m.answer)-i)+" more lines", m.width)))
			break
		}
		// The host's reply may carry what a command printed.
		rows = append(rows, dimStyle.Render(truncate(view.CleanLine(l), m.width)))
	}
	return rows
}
