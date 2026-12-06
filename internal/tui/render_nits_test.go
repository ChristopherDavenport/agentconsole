package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// A call's start later than the time now (an event's time from another
// host) is no time running: the clock reads zero, and the timeout's warn
// color does not come on for a negative span.
func TestAClockThatReadsBeforeTheStartShowsNone(t *testing.T) {
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	running := view.Call{CallID: "c1", Name: "bash", State: view.CallRunning, Started: start}
	early := asks{now: start.Add(-5 * time.Second), timeout: func(view.Call) time.Duration { return 2 * time.Minute }}
	if got := clockOf(running, early); got != early.toolStyle("bash").Render(" · 0s / 2m") {
		t.Errorf("clock %q, want the zero elapsed time, in the call's color", got)
	}
}

// A run that reads as ended before it started, or a turn whose clock
// reads before its start, shows no negative time: its figures read zero.
func TestARunThatReadsBackwardsShowsNoNegativeTime(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	m := view.Model{Run: view.Run{ID: "r1", Started: t0, Ended: t0.Add(-time.Minute)}, Turn: view.Turn{State: view.Idle}}
	// Waiting on a permission, the run's figures show whatever its end.
	if got := runFigures(m, stateRequiresAction, t0); !strings.HasPrefix(got, "(0s ·") {
		t.Errorf("ended before it started: %q, want zero time", got)
	}
	live := view.Model{Run: view.Run{ID: "r1", Started: t0}, Turn: view.Turn{State: view.Running, RunID: "r1"}}
	if got := sessionTime(live, stateRunning, t0.Add(-time.Second)); got != "0s" {
		t.Errorf("the clock behind the start: %q, want 0s", got)
	}
}

// A pure reorder of the parts is a change the row says is a reorder, not
// an empty list of changes.
func TestAPromptReorderSaysItReordered(t *testing.T) {
	p := &view.Prompt{Text: "a\n\nb", Change: true, Reordered: true, Parts: []view.PromptPart{{ID: "b", Text: "b"}, {ID: "a", Text: "a"}}}
	if got := ansi.Strip(promptRow(p, false)); !strings.Contains(got, "▸ system prompt changed (parts reordered) · 2 parts") {
		t.Errorf("reorder row: %q", got)
	}
}

// A row with neither an item nor a prompt, fold or call draws as an
// empty row, not as a panic on its nil item.
func TestAnEmptyRowDrawsWithoutItsItem(t *testing.T) {
	if got := plain(renderRow(view.Row{}, opts{}, nil, "", 80, nil, asks{})); got != "[empty row]" {
		t.Errorf("empty row: %q", got)
	}
}
