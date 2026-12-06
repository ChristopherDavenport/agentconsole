package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// A running call shows how long it has run and the host's timeout; past
// four fifths of it, the warn color; with no timeout, the elapsed time
// alone; an ended call, open call or unknown start, nothing new.
func TestARunningCallShowsItsElapsedAndTimeout(t *testing.T) {
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	running := view.Call{CallID: "c1", Name: "bash", Args: `{"command":"make check"}`, State: view.CallRunning, Started: start}
	two := func(view.Call) time.Duration { return 2 * time.Minute }
	draw := func(c view.Call, a asks, o opts) string {
		return renderRow(callRow("e1", c), o, nil, "", 80, newMarkdown(), a)
	}

	a := asks{now: start.Add(12 * time.Second), timeout: two}
	if got := plain(draw(running, a, opts{})); !strings.Contains(got, `bash command="make check" [running] · 12s / 2m`) {
		t.Errorf("collapsed:\n%s", got)
	}
	if got := plain(draw(running, a, opts{output: true})); !strings.HasSuffix(strings.Split(got, "\n")[0], "[running] · 12s / 2m") {
		t.Errorf("expanded:\n%s", got)
	}
	if got := clockOf(running, a); got != a.toolStyle("bash").Render(" · 12s / 2m") {
		t.Errorf("early: %q, want the call's color", got)
	}
	late := asks{now: start.Add(100 * time.Second), timeout: two}
	if got := clockOf(running, late); got != warnStyle.Render(" · 1m40s / 2m") {
		t.Errorf("late: %q, want warn", got)
	}
	if got := plain(draw(running, asks{now: start.Add(12 * time.Second)}, opts{})); !strings.HasSuffix(got, "[running] · 12s") {
		t.Errorf("no timeout:\n%s", got)
	}
	unknown := asks{now: a.now, timeout: func(view.Call) time.Duration { return 0 }}
	if got := plain(draw(running, unknown, opts{})); !strings.HasSuffix(got, "[running] · 12s") {
		t.Errorf("timeout 0:\n%s", got)
	}

	ended := running
	ended.State, ended.Output, ended.Committed = view.CallEnded, "ok", true
	open := running
	open.State = view.CallOpen
	noStart := running
	noStart.Started = time.Time{}
	for name, c := range map[string]view.Call{"ended": ended, "open": open, "no start": noStart} {
		if got := plain(draw(c, a, opts{})); strings.Contains(got, "·") && strings.Contains(got, "/ 2m") {
			t.Errorf("%s shows a clock:\n%s", name, got)
		}
	}
	if got := plain(draw(running, asks{timeout: two}, opts{})); strings.Contains(got, "/ 2m") {
		t.Errorf("no time now shows a clock:\n%s", got)
	}

	for d, want := range map[time.Duration]string{2 * time.Minute: "2m", 90 * time.Second: "1m30s", time.Hour: "1h", 45 * time.Second: "45s", 0: "0s"} {
		if got := span(d); got != want {
			t.Errorf("span(%v) = %q, want %q", d, got, want)
		}
	}
}
