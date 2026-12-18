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
