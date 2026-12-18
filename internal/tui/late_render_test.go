package tui

import (
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

func outRow(entry, call, text string) view.Row {
	return view.Row{EntryID: entry, Item: openresponses.NewFunctionCallOutput(call, text)}
}

// What was sent is drawn under the last of the entries it names that is
// drawn: when the view's last one is an output its call's row carries, the
// line stays under the one before.
func TestWhatWasSentIsDrawnAtTheLastDrawnRow(t *testing.T) {
	sent := func(last bool) *view.Sent {
		return &view.Sent{By: "claudecli", Of: []string{"eL", "eO"}, Items: openresponses.Items{openresponses.UserText("sent text")}, Last: last}
	}
	late := outRow("eL", "toolu_y", "the answer")
	late.Late, late.ResultOf, late.Sent = &view.Late{Status: agentsession.LateCompleted}, "toolu_y", sent(false)
	hidden := outRow("eO", "toolu_x", "first output")
	hidden.Sent = sent(true)
	m := view.Model{Rows: []view.Row{
		callRow("ex", view.Call{CallID: "toolu_x", Name: "bash", Args: `{}`, State: view.CallEnded, Committed: true, Output: "first output"}),
		callRow("ey", view.Call{CallID: "toolu_y", Name: "task", Args: `{}`, State: view.CallEnded, Committed: true, Output: "started"}),
		hidden, late,
	}}
	got := plain(mustRender(m, opts{}))
	if n := strings.Count(got, "▸ sent to the model as a user message (by claudecli"); n != 1 {
		t.Fatalf("the sent line is drawn %d times, want once:\n%s", n, got)
	}
	// The hidden output is last in the view's order, so the line goes
	// under the late row, the last of the two drawn.
	if i, j := strings.Index(got, "↩ task"), strings.Index(got, "▸ sent"); i < 0 || j < i {
		t.Errorf("the sent line is not under the late row:\n%s", got)
	}
}

// evil is text that would rewrite the screen if it reached it whole: an OSC
// that sets the title, a carriage return, a bidi override and a bell.
const evil = "x\x1b]0;pwned\a\r\u202e\u2066y"

// Whatever a producer, an adapter or a tool wrote into a late output, an
// event or a presentation is cleaned before it is drawn, collapsed or
// expanded.
func TestHostileTextInLateRowsIsInert(t *testing.T) {
	late := outRow("eL", "toolu_y", evil)
	late.Late, late.ResultOf = &view.Late{Status: evil, Task: evil, CallTool: evil}, "toolu_y"
	late.Sent = &view.Sent{By: evil, Of: []string{"eL"}, Last: true, Items: openresponses.Items{openresponses.UserText(evil)}}
	ev := view.Row{EntryID: "ee", Item: openresponses.UserText("event"), Event: &view.Event{ID: evil, Name: evil, Cause: evil, Cursor: evil,
		Data:   []byte(`{"a":"` + strings.ReplaceAll(evil, "\x1b", `\u001b`) + `","raw":"` + evil + `"}`),
		Origin: view.EventOrigin{Tool: evil, CallID: "toolu_y", TaskID: evil, Source: evil, SourceID: evil}}}
	src := view.Row{EntryID: "es", Item: openresponses.UserText("event"), Event: &view.Event{Name: "n", Origin: view.EventOrigin{Source: evil, SourceID: evil}}}
	m := view.Model{Rows: []view.Row{late, ev, src}}
	for _, o := range []opts{{}, {output: true, reasoning: true}} {
		out := mustRender(m, o)
		for _, bad := range []string{"\r", "\u202e", "\u2066", "\a", "\x1b]"} {
			if strings.Contains(out, bad) {
				t.Errorf("opts %+v: the frame writes %q:\n%q", o, bad, out)
			}
		}
	}
}
