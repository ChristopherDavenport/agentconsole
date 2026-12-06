package tui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ChristopherDavenport/agentconsole/view"
	"github.com/ChristopherDavenport/agentturn"
)

// The title follows the session's state, a run's start and end, a
// question, a stop and a failure, and its model, the host's over the
// record's.
func TestTheTitleFollowsTheState(t *testing.T) {
	var host string
	m := &Model{
		width:  80,
		status: StatusConfig{Model: func() string { return host }},
		title: func(t Title) string {
			return fmt.Sprintf("dax %s %s %s\x1b]0;evil\a", t.Session, t.Model, t.State)
		},
	}
	idle := view.Model{Session: "s1", Config: "m-rec", Turn: view.Turn{State: view.Idle}}
	steps := []struct {
		name string
		v    view.Model
		host string
		want string
	}{
		{"idle", idle, "", "dax s1 m-rec idle"},
		{"running", with(idle, func(v *view.Model) { v.Turn.State, v.Turn.Model = view.Running, "m-turn" }), "", "dax s1 m-turn working"},
		{"a question", with(idle, func(v *view.Model) {
			v.Turn.State, v.Questions = view.Running, []agentturn.Question{{}}
		}), "", "dax s1 m-rec waiting"},
		{"a permission", with(idle, func(v *view.Model) { v.Turn.State = view.RequiresAction }), "m-host", "dax s1 m-host waiting"},
		{"stopped", with(idle, func(v *view.Model) { v.Turn.Cause = agentturn.StopMaxTurns }), "m-host", "dax s1 m-host stopped"},
		{"withheld", with(idle, func(v *view.Model) { v.Turn.Withheld = true }), "", "dax s1 m-rec stopped"},
		{"failed", with(idle, func(v *view.Model) { v.Turn.Err = errors.New("boom") }), "", "dax s1 m-rec error"},
		{"aborted", with(idle, func(v *view.Model) { v.Turn.Err = context.Canceled }), "", "dax s1 m-rec idle"},
		{"idle again", idle, "", "dax s1 m-rec idle"},
	}
	for _, s := range steps {
		host = s.host
		m.Update(ModelMsg{Model: s.v})
		// The host's text is cleaned: an escape or a BEL would end the
		// title's own sequence.
		if got := m.View().WindowTitle; got != s.want+"]0;evil" {
			t.Errorf("%s: title %q, want %q", s.name, got, s.want+"]0;evil")
		}
	}

	m.Update(FeedErrMsg{Stream: "record", Err: errors.New("gone")})
	if got := m.titleOf().State; got != TitleError {
		t.Errorf("after the feed stopped: state %q, want error", got)
	}
}

// Without the option no title is set.
func TestNoTitleWithoutTheOption(t *testing.T) {
	m := &Model{width: 80}
	m.Update(ModelMsg{Model: view.Model{Session: "s1", Turn: view.Turn{State: view.Running}}})
	if got := m.View().WindowTitle; got != "" {
		t.Errorf("title %q, want none", got)
	}
}

func with(v view.Model, f func(*view.Model)) view.Model {
	f(&v)
	return v
}
