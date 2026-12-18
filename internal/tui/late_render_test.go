package tui

import (
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/toolview"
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

// lateSeer draws a call's body as "body: <output>" (a late one as "late
// body: ..."), its head as the command, and records the calls it is handed.
type lateSeer struct {
	seen *[]view.Call
	// noHead declines the head, noBody the body.
	noHead, noBody bool
}

func (s lateSeer) Head(c view.Call) (toolview.Line, bool) {
	*s.seen = append(*s.seen, c)
	if s.noHead {
		return nil, false
	}
	return toolview.Line{toolview.S(toolview.Emphasis, "make check")}, true
}

func (s lateSeer) Body(c view.Call, expanded bool) ([]toolview.Line, bool) {
	if s.noBody {
		return nil, false
	}
	p := "body: "
	if c.Late != nil {
		p = "late body: "
	}
	if expanded {
		return toolview.Text(toolview.Plain, p+c.Output), true
	}
	return []toolview.Line{{toolview.S(toolview.Dim, p+"first")}}, true
}

// lateAnswerer is lateSeer that also answers in markdown.
type lateAnswerer struct{ lateSeer }

func (a lateAnswerer) Answer(c view.Call) (string, bool) { return c.Output, !c.Failed }

func lateModel(status, text string) view.Model {
	late := outRow("eL", "toolu_y", text)
	late.Late, late.ResultOf = &view.Late{Status: status, Task: "t12345678", CallTool: "bash"}, "toolu_y"
	late.Sent = &view.Sent{By: "claudecli", Of: []string{"eL"}, Last: true, Items: openresponses.Items{openresponses.UserText("sent text")}}
	return view.Model{Rows: []view.Row{
		callRow("ey", view.Call{CallID: "toolu_y", Name: "bash", Args: `{"command":"make check"}`, State: view.CallEnded, Committed: true, Output: "started t1"}),
		late,
	}}
}

func drawLate(m view.Model, tools toolview.Renderers, o opts) string {
	out, _ := renderRows(m, o, nil, tools, 80, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
	return plain(out)
}

func TestALateResultIsDrawnByItsToolsRenderer(t *testing.T) {
	var seen []view.Call
	tools := toolview.Renderers{"bash": lateSeer{seen: &seen}}
	m := lateModel(agentsession.LateCompleted, "line one\nline two")
	got := drawLate(m, tools, opts{})
	for _, w := range []string{
		"↩ bash make check · completed task t1234567 (call above)  late body: first",
		"▸ sent to the model as a user message (by claudecli",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	if strings.Index(got, "↩ bash") > strings.Index(got, "▸ sent") {
		t.Errorf("the sent line is not after the late row:\n%s", got)
	}
	// The call's own row shows the interim output and was handed no Late.
	for _, c := range seen {
		if c.Late == nil && c.Output != "started t1" {
			t.Errorf("the call row's renderer saw output %q", c.Output)
		}
		if c.Late != nil && (c.Output != "line one\nline two" || c.State != view.CallEnded || c.Args != `{"command":"make check"}` || c.Failed) {
			t.Errorf("the late call handed to the renderer is %+v", c)
		}
	}
	if !strings.Contains(got, "body: first") || strings.Count(got, "late body") != 1 {
		t.Errorf("the call row does not show its own body once:\n%s", got)
	}

	got = drawLate(m, tools, opts{output: true})
	if !strings.Contains(got, "↩ bash make check · completed task t1234567 (call above)\n  late body: line one\n  line two") {
		t.Errorf("expanded late result:\n%s", got)
	}
	got = drawLate(lateModel(agentsession.LateFailed, "boom"), tools, opts{})
	if !strings.Contains(got, "↩ bash make check · failed") {
		t.Errorf("failed late result:\n%s", got)
	}
	if !seenFailed(seen) {
		t.Errorf("a failed late result is not handed as Failed")
	}
}

func seenFailed(cs []view.Call) bool {
	for _, c := range cs {
		if c.Late != nil && c.Late.Status == agentsession.LateFailed && c.Failed {
			return true
		}
	}
	return false
}

func TestALateAnswerIsDrawnAsMarkdown(t *testing.T) {
	var seen []view.Call
	tools := toolview.Renderers{"bash": lateAnswerer{lateSeer{seen: &seen}}}
	m := lateModel(agentsession.LateCompleted, "## Found\n\nThe **loop** is here.")
	for _, o := range []opts{{}, {output: true}} {
		got := drawLate(m, tools, o)
		if !strings.Contains(got, "↩ bash make check · completed task t1234567 (call above)\n\n  Found") || !strings.Contains(got, "The loop is here.") {
			t.Errorf("opts %+v: answer not drawn as a block:\n%s", o, got)
		}
		if strings.Contains(got, "**loop**") || strings.Contains(got, "## Found") || strings.Contains(got, "late body") {
			t.Errorf("opts %+v: markdown shown raw, or the body drawn too:\n%s", o, got)
		}
	}
}

func TestALateResultFallsBackToTheClientsDrawing(t *testing.T) {
	var seen []view.Call
	m := lateModel(agentsession.LateCompleted, "line one\nline two")
	// No renderer: today's head and hint.
	got := drawLate(m, nil, opts{})
	if !strings.Contains(got, "↩ bash completed task t1234567 (call above)  · 2 lines (ctrl+o)") {
		t.Errorf("no renderer:\n%s", got)
	}
	// Head declined: the body is the renderer's, the head today's.
	got = drawLate(m, toolview.Renderers{"bash": lateSeer{seen: &seen, noHead: true}}, opts{})
	if !strings.Contains(got, "↩ bash completed task t1234567 (call above)  late body: first") {
		t.Errorf("head declined:\n%s", got)
	}
	// Answer and body declined: the plain text under the head.
	tools := toolview.Renderers{"bash": lateSeer{seen: &seen, noBody: true}}
	got = drawLate(m, tools, opts{})
	if !strings.Contains(got, "↩ bash completed task t1234567 (call above)  · 2 lines (ctrl+o)") {
		t.Errorf("body declined, collapsed:\n%s", got)
	}
	got = drawLate(m, tools, opts{output: true})
	if !strings.Contains(got, "(call above)\n  line one\n  line two") {
		t.Errorf("body declined, expanded:\n%s", got)
	}
}

func TestHostileTextInALateResultDrawnByARendererIsInert(t *testing.T) {
	var seen []view.Call
	m := lateModel(agentsession.LateCompleted, evil)
	for _, tools := range []toolview.Renderers{
		{"bash": lateSeer{seen: &seen}},
		{"bash": lateAnswerer{lateSeer{seen: &seen}}},
	} {
		for _, o := range []opts{{}, {output: true}} {
			r, _ := renderRows(m, o, nil, tools, 80, "", "", newMarkdown(), asksOf(m, nil), outlineState{}, nil)
			for _, bad := range []string{"\r", "\u202e", "\u2066", "\a", "\x1b]"} {
				if strings.Contains(r, bad) {
					t.Errorf("opts %+v: the frame writes %q:\n%q", o, bad, r)
				}
			}
		}
	}
}

// bareSeer is lateSeer whose head stands in for the tool's name.
type bareSeer struct{ lateSeer }

func (bareSeer) Bare() bool { return true }

func TestABareRenderersLateHeadStandsInForTheName(t *testing.T) {
	var seen []view.Call
	m := lateModel(agentsession.LateCompleted, "line one\nline two")
	got := drawLate(m, toolview.Renderers{"bash": bareSeer{lateSeer{seen: &seen}}}, opts{})
	if !strings.Contains(got, "↩ make check · completed task t1234567 (call above)  late body: first") || strings.Contains(got, "↩ bash") {
		t.Errorf("bare, collapsed:\n%s", got)
	}
	got = drawLate(m, toolview.Renderers{"bash": bareSeer{lateSeer{seen: &seen}}}, opts{output: true})
	if !strings.Contains(got, "↩ bash make check · completed task t1234567 (call above)") {
		t.Errorf("bare, expanded keeps the name:\n%s", got)
	}
	got = drawLate(m, toolview.Renderers{"bash": lateSeer{seen: &seen}}, opts{})
	if !strings.Contains(got, "↩ bash make check · completed") {
		t.Errorf("non-bare changed:\n%s", got)
	}
}

// The sent line follows the output switch, not the reasoning one: reasoning
// on with output off leaves it collapsed, output on opens it.
func TestTheSentLineFollowsTheOutputSwitchNotTheReasoningOne(t *testing.T) {
	m := lateModel(agentsession.LateCompleted, "line one")
	got := drawLate(m, nil, opts{reasoning: true})
	if !strings.Contains(got, "▸ sent to the model as a user message (by claudecli, ctrl+o to show)") || strings.Contains(got, "sent text") {
		t.Errorf("reasoning on, output off, the sent line is not collapsed:\n%s", got)
	}
	got = drawLate(m, nil, opts{output: true})
	if !strings.Contains(got, "▾ sent to the model as a user message (by claudecli)") || !strings.Contains(got, "sent text") {
		t.Errorf("output on, the sent line is not open:\n%s", got)
	}
}
