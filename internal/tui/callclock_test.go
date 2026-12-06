package tui_test

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// A running call's elapsed time is drawn on the model's clock and goes
// on with the spinner's ticks.
func TestARunningCallsClockAdvancesWithTheSpinner(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hi")))
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	now := start.Add(12 * time.Second)
	a.mu.Lock()
	m := tui.New(a.ctx, a.record, a.ctl, client.Direct(a.ctl), tui.WithClock(func() time.Time { return now }),
		tui.WithCallTimeout(func(view.Call) time.Duration { return 2 * time.Minute }))
	a.mu.Unlock()
	c := view.Call{CallID: "c1", Name: "bash", Args: `{"command":"make check"}`, State: view.CallRunning, Started: start}
	vm := view.Model{Turn: view.Turn{State: view.Running, RunID: "run1"},
		Rows: []view.Row{{EntryID: "e1", Live: true, Item: &openresponses.FunctionCall{CallID: "c1", Name: "bash", Arguments: c.Args}, Call: &c}}}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	m.Update(tui.ModelMsg{Model: vm})
	if s := m.View().Content; !strings.Contains(s, "· 12s / 2m") {
		t.Fatalf("no clock on the running call:\n%s", s)
	}
	now = start.Add(40 * time.Second)
	m.Update(spinner.TickMsg{})
	if s := m.View().Content; !strings.Contains(s, "· 40s / 2m") {
		t.Fatalf("the tick did not advance the clock:\n%s", s)
	}
}
