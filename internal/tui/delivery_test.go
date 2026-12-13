package tui

import (
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// resultRow is a delivered result on the record: a composed message whose
// trigger names the call it answers, drawn from d.
func resultRow(entry, call string, d *view.Delivery, src *agentsession.Trigger, text string) view.Row {
	return view.Row{EntryID: entry, Words: agentsession.WordsComposed, Provenance: &view.Provenance{Source: src}, ResultOf: call, Delivery: d,
		Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: text}}}}
}

// A background sub-agent's answer is drawn as the task's row: the mark, the
// name, the header's words and the call above it; the call's row says its
// result came back below. Collapsed, the payload's size is the hint; expanded,
// the payload, and never the framing.
func TestADeliveredSubAgentResultIsDrawnAsItsToolsRow(t *testing.T) {
	call := callRow("e1", view.Call{CallID: "toolu_1", Name: "task", Args: `{"description":"look"}`, State: view.CallEnded, Committed: true, Output: "started"})
	d := &view.Delivery{Kind: view.DeliverySubAgent, ID: "task-3", Name: "task", Outcome: "finished", Took: "3m", Payload: "# Answer\n\nthe findings\nmore"}
	res := resultRow("e2", "toolu_1", d, &agentsession.Trigger{Kind: "callee", Ref: "toolu_1"},
		"[Background task sub-agent (id task-3, call toolu_1) finished after 3m.]\nThis is the result of work you started.\n<<<delivered-data\n# Answer\n\nthe findings\nmore\ndelivered-data>>>")
	m := view.Model{Rows: []view.Row{call, res}}

	out, _ := renderRows(m, opts{}, nil, nil, 80, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
	got := plain(out)
	for _, want := range []string{"↩ task task-3 finished after 3m (call above)", "· 4 lines (ctrl+o)", "→ result below", "not your words"} {
		if !strings.Contains(got, want) {
			t.Errorf("collapsed, want %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "This is the result") || strings.Contains(got, "<<<delivered") {
		t.Errorf("the framing is drawn:\n%s", got)
	}

	out, _ = renderRows(m, opts{output: true}, nil, nil, 80, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
	got = plain(out)
	if !strings.Contains(got, "the findings") || !strings.Contains(got, "more") {
		t.Errorf("expanded, want the payload in:\n%s", got)
	}
	if strings.Contains(got, "lines (ctrl+o)") || strings.Contains(got, "This is the result") {
		t.Errorf("expanded, the hint or the framing is drawn:\n%s", got)
	}
}

// A background process's exit is drawn as the bash row, with its command
// and exit status on the line, and its output under it when expanded.
func TestABackgroundExitIsDrawnWithItsCommand(t *testing.T) {
	call := callRow("e1", view.Call{CallID: "toolu_b", Name: "bash", Args: `{"command":"make check"}`, State: view.CallEnded, Committed: true, Output: "started"})
	d := &view.Delivery{Kind: view.DeliveryProcess, ID: "4", Outcome: "exited with status 0", Took: "2s", Command: "make check", Payload: "ok\nfail"}
	res := resultRow("e2", "toolu_b", d, &agentsession.Trigger{Kind: "background-exit", Source: "background", Ref: "4"},
		"[Background process 4 exited with status 0 after 2s. Command: make check]\nThis is the result.\n<<<delivered-data\nok\nfail\ndelivered-data>>>")
	m := view.Model{Rows: []view.Row{call, res}}

	got := plain(mustRender(m, opts{}))
	for _, want := range []string{"↩ bash 4 exited with status 0 after 2s: make check (call above)", "· 2 lines (ctrl+o)", "→ result below"} {
		if !strings.Contains(got, want) {
			t.Errorf("collapsed, want %q in:\n%s", want, got)
		}
	}
	got = plain(mustRender(m, opts{output: true}))
	if !strings.Contains(got, "\n  ok\n  fail") {
		t.Errorf("expanded, want the output under the line:\n%s", got)
	}
}

// A command longer than the line's share is cut, with the rest behind
// ctrl+o; a result whose call is not drawn names no call.
func TestADeliveredResultCutsItsCommandAndNamesNoAbsentCall(t *testing.T) {
	long := strings.Repeat("x", 80)
	d := &view.Delivery{Kind: view.DeliveryProcess, ID: "4", Outcome: "exited with status 1", Took: "9s", Command: long}
	res := resultRow("e2", "toolu_gone", d, &agentsession.Trigger{Kind: "background-exit", Ref: "4"}, "[x]\nThis is the result.\n<<<delivered-data\n\ndelivered-data>>>")
	m := view.Model{Rows: []view.Row{res}}
	out, _ := renderRows(m, opts{}, nil, nil, 200, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
	got := plain(out)
	if !strings.Contains(got, strings.Repeat("x", commandRunes)+"…") || strings.Contains(got, strings.Repeat("x", commandRunes+1)) {
		t.Errorf("the command is not cut to %d runes:\n%s", commandRunes, got)
	}
	if strings.Contains(got, "(call above)") || strings.Contains(got, "lines (ctrl+o)") {
		t.Errorf("an absent call is named, or an empty payload hinted:\n%s", got)
	}
}

// A result whose text is not the framing of a known header is a message, as
// it was: the composed label, not the mark.
func TestAnUnrecognisedResultFallsBackToAMessage(t *testing.T) {
	res := view.Row{EntryID: "e2", Words: agentsession.WordsComposed, ResultOf: "toolu_1",
		Provenance: &view.Provenance{Source: &agentsession.Trigger{Kind: "callee", Ref: "toolu_1"}},
		Item:       &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "a note of some other shape"}}}}
	got := plain(mustRender(view.Model{Rows: []view.Row{res}}, opts{}))
	if strings.Contains(got, "↩") || !strings.Contains(got, "a note of some other shape") || !strings.Contains(got, "not your words") {
		t.Errorf("an unrecognised result is not a message:\n%s", got)
	}
}

// Ctrl-L moves the row cursor from a delivered result to the call it answers
// and back; with no other end drawn, the cursor stays and the note says so.
func TestCtrlLJumpsBetweenAResultAndItsCall(t *testing.T) {
	call := callRow("e1", view.Call{CallID: "toolu_1", Name: "task", State: view.CallEnded, Committed: true})
	d := &view.Delivery{Kind: view.DeliverySubAgent, ID: "task-3", Name: "task", Outcome: "finished", Took: "3m", Payload: "answer"}
	res := resultRow("e2", "toolu_1", d, &agentsession.Trigger{Kind: "callee", Ref: "toolu_1"}, "x")

	m := bare()
	m.view = view.Model{Rows: []view.Row{call, res}}
	m.curEntry = "e2"
	m.jumpResult()
	if m.curEntry != "e1" {
		t.Fatalf("from the result, the cursor is %q, want the call e1", m.curEntry)
	}
	m.jumpResult()
	if m.curEntry != "e2" {
		t.Errorf("from the call, the cursor is %q, want the result e2", m.curEntry)
	}

	lone := bare()
	lone.view = view.Model{Rows: []view.Row{res}}
	lone.curEntry = "e2"
	lone.jumpResult()
	if lone.curEntry != "e2" || lone.note == "" {
		t.Errorf("with no call drawn, the cursor is %q and the note %q", lone.curEntry, lone.note)
	}
}

// mustRender is the conversation of m drawn at 120 columns, expanded or not.
func mustRender(m view.Model, o opts) string {
	out, _ := renderRows(m, o, nil, nil, 120, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
	return out
}

// A delivered result takes the color of the call that started its work:
// the call drawn above it, or, when that call is not drawn, the one the
// record names (Delivery.CallTool); with neither it is unclassified.
func TestADeliveredResultTakesItsCallsColor(t *testing.T) {
	d := func(tool string) *view.Delivery {
		return &view.Delivery{Kind: view.DeliveryProcess, ID: "4", Outcome: "exited with status 0", CallTool: tool}
	}
	src := &agentsession.Trigger{Kind: "background-exit", Ref: "4"}
	text := "[x]\nThis is the result.\n<<<delivered-data\n\ndelivered-data>>>"
	draw := func(m view.Model) string {
		a := asksOf(m, nil)
		a.origin = origins
		out, _ := renderRows(m, opts{}, nil, nil, 120, "", "", newMarkdown(), a, outlineState{}, nil)
		return out
	}
	call := callRow("e1", view.Call{CallID: "toolu_b", Name: "bash", Args: `{"command":"make"}`, State: view.CallEnded, Committed: true, Output: "started"})
	for _, tc := range []struct {
		name  string
		rows  []view.Row
		color string
		head  string
	}{
		{"the call above", []view.Row{call, resultRow("e2", "toolu_b", d(""), src, text)}, "#b58900", resultMark + " bash"},
		{"the call not drawn", []view.Row{resultRow("e2", "toolu_b", d("memory"), src, text)}, "#cb4b16", resultMark + " memory"},
		{"no call known", []view.Row{resultRow("e2", "toolu_b", d(""), src, text)}, "#6c71c4", resultMark + " process"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := draw(view.Model{Rows: tc.rows}); !strings.Contains(got, colored(tc.color, tc.head)) {
				t.Errorf("want %q in %s:\n%q", tc.head, tc.color, got)
			}
		})
	}
}
