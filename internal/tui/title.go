package tui

import (
	"context"
	"errors"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// TitleState is what the agent is doing, as the terminal's title says
// it.
type TitleState string

// The title's states.
const (
	TitleIdle    TitleState = "idle"
	TitleWorking TitleState = "working"
	TitleWaiting TitleState = "waiting"
	TitleStopped TitleState = "stopped"
	TitleError   TitleState = "error"
	// TitleListening: no run goes and nothing waits, and open work may
	// start a run (agenttool RFC 0002's listening), while both feeds go.
	TitleListening TitleState = "listening"
)

// Title is what the terminal's title is made from.
type Title struct {
	Session string
	Model   string
	State   TitleState
}

// WithTitle sets the terminal's window title to what fn makes of the
// session's state, on every frame; Bubble Tea writes it only when it
// changes. Without it no title is set.
func WithTitle(fn func(Title) string) Option { return func(m *Model) { m.title = fn } }

// windowTitle is the title fn makes, cleaned of control sequences: the
// host's text goes into an OSC sequence, where an escape or a BEL in it
// would end the sequence early.
func (m *Model) windowTitle() string {
	if m.title == nil {
		return ""
	}
	return view.CleanLine(m.title(m.titleOf()))
}

// titleOf is the session's state for the title.
func (m *Model) titleOf() Title {
	v := m.view
	t := Title{Session: v.Session, Model: m.status.modelName(v)}
	switch turnState(v, m.sent || m.moving, m.aborting) {
	case stateRunning, stateAborting:
		t.State = TitleWorking
		if len(v.Questions) > 0 || len(v.Permissions) > 0 {
			t.State = TitleWaiting
		}
	case stateRequiresAction:
		t.State = TitleWaiting
	default:
		t.State = idleTitle(v, m.feedErr)
		if t.State == TitleIdle && m.live() && mayStart(v.Open) > 0 {
			t.State = TitleListening
		}
	}
	return t
}

// modelName is the model the host names, else the record's.
func (c StatusConfig) modelName(v view.Model) string {
	if c.Model != nil {
		if s := c.Model(); s != "" {
			return s
		}
	}
	return recorded(v)
}

// idleTitle is the state between runs: an error when the feed stopped or
// the last run failed (an abort is not one), stopped when it ended
// before it finished (the stopped segment's causes), idle otherwise.
func idleTitle(v view.Model, feedErr string) TitleState {
	if feedErr != "" || (v.Turn.Err != nil && !errors.Is(v.Turn.Err, context.Canceled)) {
		return TitleError
	}
	cause := v.Turn.Cause
	if c, _, ok := lastEnd(v); ok && c != "" {
		cause = c
	}
	if v.Turn.Withheld || cause != "" {
		return TitleStopped
	}
	return TitleIdle
}
