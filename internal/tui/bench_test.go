package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The benchmarks below measure what one message costs the TUI as the
// conversation grows: a key typed in the input, a spinner tick while a
// call runs, and a ModelMsg carrying the view. Each runs against a view
// of the given number of turns, built by bigView.

var benchSizes = []int{50, 200, 800}

// benchSource is an event source with no events and no run going.
type benchSource struct{}

func (benchSource) Subscribe(func(context.Context, agentturn.Event) error) func() { return func() {} }
func (benchSource) State() agentturn.State                                        { return agentturn.State{} }

// benchController takes every intent and does nothing with it.
func benchController(context.Context, client.Intent) error { return nil }

// benchModel is the TUI as the program would have it after its first
// size and its first model: a real record over an empty session, the
// given view shown.
func benchModel(b *testing.B, v view.Model) *Model {
	b.Helper()
	ctx := context.Background()
	store, err := jsonl.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := store.Close(); err != nil {
			b.Errorf("close the store: %v", err)
		}
	})
	rec, _, err := session.Start(ctx, store, agentsession.Header{Records: agentsession.AllRecords})
	if err != nil {
		b.Fatal(err)
	}
	record, err := client.RecordOf(rec)
	if err != nil {
		b.Fatal(err)
	}
	m := New(ctx, record, benchSource{}, benchController)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(ModelMsg{Model: v})
	if !m.ready {
		b.Fatal("the model is not ready after its size")
	}
	return m
}

// bigView is a conversation of turns turns. Each turn is a person's
// message, an answer of three paragraphs with a list and a code block, two
// loud bash calls whose output is forty lines, and two quiet reads.
func bigView(turns int) view.Model {
	var rows []view.Row
	for n := 1; n <= turns; n++ {
		resp := fmt.Sprintf("r%d", n)
		rows = append(rows, view.Row{
			EntryID: fmt.Sprintf("u%d", n),
			Words:   agentsession.WordsPerson,
			Item:    openresponses.UserText(fmt.Sprintf("Turn %d: look at the retry path and tell me what changed.", n)),
		})
		rows = append(rows, assistantRow(fmt.Sprintf("m%d", n), resp, benchAnswer(n)))
		for k := 1; k <= 2; k++ {
			loud := callRow(fmt.Sprintf("e_b%d_%d", n, k), view.Call{
				CallID:    fmt.Sprintf("cb%d_%d", n, k),
				Name:      "bash",
				Args:      fmt.Sprintf(`{"command":"go test ./pkg/%d/..."}`, n),
				State:     view.CallEnded,
				Output:    benchOutput(n, k),
				Committed: true,
			})
			loud.ResponseID = resp
			rows = append(rows, loud)
		}
		for k := 1; k <= 2; k++ {
			rows = append(rows, quietRow(fmt.Sprintf("q%d_%d", n, k), "read", resp))
		}
	}
	return view.Model{Rows: rows, Turn: view.Turn{State: view.Idle}}
}

// liveView is bigView with a bash call in motion at its end and a run going:
// the state the spinner ticks in.
func liveView(turns int) view.Model {
	v := bigView(turns)
	live := callRow("e_live", view.Call{
		CallID: "clive",
		Name:   "bash",
		Args:   `{"command":"go test ./..."}`,
		State:  view.CallRunning,
	})
	live.ResponseID = "rlive"
	v.Rows = append(v.Rows, live)
	return running(v)
}

// benchAnswer is turn n's answer: it differs from every other turn's, so
// the markdown renderer cannot take one text for all of them.
func benchAnswer(n int) string {
	blocks := []string{
		fmt.Sprintf("Turn %d looked at the retry path in the client. The first attempt fails when the store is slow, and the second usually succeeds, so the caller sees a delay and no error.", n),
		fmt.Sprintf("The change moves the backoff out of the store and into the caller. Run %d took %d ms over %d attempts, down from %d, and the tests no longer sleep.", n, 40+n%60, 2+n%3, 4+n%5),
		"Open questions for the next turn:",
		strings.Join([]string{
			fmt.Sprintf("- the backoff cap for attempt %d", n%7),
			"- whether the store returns ErrBusy under load",
			"- the log line that names the session",
		}, "\n"),
		strings.Join([]string{
			"```go",
			fmt.Sprintf("func retry%d(ctx context.Context, n int) error {", n),
			"\tfor i := 0; i < n; i++ {",
			"\t\tif err := try(ctx, i); err == nil {",
			"\t\t\treturn nil",
			"\t\t}",
			"\t\tif err := sleep(ctx, backoff(i)); err != nil {",
			"\t\t\treturn err",
			"\t\t}",
			"\t}",
			"\treturn errGaveUp",
			"}",
			"```",
		}, "\n"),
		fmt.Sprintf("Summary for turn %d: **no change** for callers, and a `retry` span in the trace.", n),
	}
	return strings.Join(blocks, "\n\n")
}

// benchOutput is forty lines of a bash call's output: loud, not quiet.
func benchOutput(n, k int) string {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("turn %d call %d: ok  pkg/%02d  %4d ms", n, k, i, (n*31+i*17)%900)
	}
	return strings.Join(lines, "\n")
}

// BenchmarkKeystroke is a printable key typed in the input, at rest.
func BenchmarkKeystroke(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("turns=%d", n), func(b *testing.B) {
			m := benchModel(b, bigView(n))
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				if (i+1)%100 == 0 {
					// Keep the input short; the reset is not timed.
					b.StopTimer()
					m.in.SetValue("")
					b.StartTimer()
				}
			}
			b.StopTimer()
			if got, want := m.in.Value(), strings.Repeat("a", b.N%100); got != want {
				b.Fatalf("the input holds %q, want %q: the keys did not reach it", got, want)
			}
			b.Logf("content lines: %d", len(m.content))
		})
	}
}

// BenchmarkSpinnerTick is a spinner tick while a call runs.
func BenchmarkSpinnerTick(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("turns=%d", n), func(b *testing.B) {
			m := benchModel(b, liveView(n))
			if !m.ticking() {
				b.Fatal("the model is not ticking: a tick would return early")
			}
			if !anyMoving(m.shown()) {
				b.Fatal("no call is in motion: the tick would not relayout")
			}
			before := m.spinner.View()
			m.Update(m.spinner.Tick())
			if m.spinner.View() == before {
				b.Fatal("a tick did not advance the spinner")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				m.Update(m.spinner.Tick())
			}
			b.StopTimer()
			b.Logf("content lines: %d", len(m.content))
		})
	}
}

// BenchmarkModelMsg is an incoming ModelMsg carrying the view again.
func BenchmarkModelMsg(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("turns=%d", n), func(b *testing.B) {
			v := bigView(n)
			m := benchModel(b, v)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				m.Update(ModelMsg{Model: v})
			}
			b.StopTimer()
			if len(m.content) == 0 {
				b.Fatal("no content after the model")
			}
			b.Logf("content lines: %d", len(m.content))
		})
	}
}
