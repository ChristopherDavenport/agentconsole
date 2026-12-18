package tui

import (
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The call's expanded row shows the interim receipt until the late result
// is a row of its own; after that its head is all the call draws of it.
func TestACallsInterimReceiptIsNotDrawnOnceItsLateResultIsThere(t *testing.T) {
	call := view.Call{CallID: "toolu_1", Name: "task", State: view.CallEnded, Output: "running for 1s, task t1", Committed: true}
	row := callRow("e1", call)
	o := opts{output: true}

	before := plain(renderRow(row, o, nil, "", 80, newMarkdown(), asks{calls: map[string]view.Call{"toolu_1": call}}))
	if !strings.Contains(before, "running for 1s, task t1") {
		t.Errorf("no receipt before the late result:\n%s", before)
	}
	after := plain(renderRow(row, o, nil, "", 80, newMarkdown(), asks{calls: map[string]view.Call{"toolu_1": call}, results: map[string]bool{"toolu_1": true}}))
	if strings.Contains(after, "running for 1s") || strings.Contains(after, "↳") || strings.Contains(after, "\n") {
		t.Errorf("the receipt is drawn after the late result:\n%s", after)
	}
}

// A long head is clipped in its middle, so the tag after it stays on its
// line instead of wrapping onto one of its own.
func TestALongHeadIsClippedSoItsTagStaysOnItsLine(t *testing.T) {
	tools := toolview.Renderers{"read": fileRenderer{}}
	call := view.Call{CallID: "c1", Name: "read", Args: `{"path":"` + strings.Repeat("dir/", 40) + `file.go"}`, State: view.CallEnded, Output: "x", Committed: true}
	tag := trustTag(&view.Provenance{Trust: &agentsession.Trust{Reads: []string{"untrusted"}}})
	for _, o := range []opts{{}, {output: true}} {
		got := plain(renderCall(call, o, tools, tag, 0, "", asks{}, 40, newMarkdown()))
		first := strings.Split(got, "\n")[0]
		if !strings.HasSuffix(first, "(untrusted)") || !strings.Contains(first, "…") || ansi.StringWidth(first) > 40 {
			t.Errorf("output=%v: head not one clipped line with its tag:\n%s", o.output, got)
		}
	}
}

// The late row's head is clipped the same way.
func TestALongLateHeadIsClippedSoItsTagStaysOnItsLine(t *testing.T) {
	tools := toolview.Renderers{"read": fileRenderer{}}
	call := view.Call{CallID: "c1", Name: "read", Args: `{"path":"` + strings.Repeat("dir/", 40) + `file.go"}`, State: view.CallEnded, Committed: true}
	out := openresponses.NewFunctionCallOutput("c1", "text")
	row := view.Row{EntryID: "e2", Item: out, ResultOf: "c1", Late: &view.Late{Status: agentsession.LateCompleted, Task: "t1"},
		Provenance: &view.Provenance{Trust: &agentsession.Trust{Reads: []string{"untrusted"}}}}
	ask := asks{calls: map[string]view.Call{"c1": call}}
	got := plain(renderRow(row, opts{}, tools, "", 60, newMarkdown(), ask))
	first := strings.Split(got, "\n")[0]
	if !strings.HasSuffix(first, "(untrusted)") || !strings.Contains(first, "…") || ansi.StringWidth(first) > 60 {
		t.Errorf("late head not one clipped line with its tag:\n%s", got)
	}
}

// recorder keeps the call it was last handed to draw a result.
type recorder struct{ got *view.Call }

func (recorder) Head(view.Call) (toolview.Line, bool) { return nil, false }
func (r recorder) Body(c view.Call, _ bool) ([]toolview.Line, bool) {
	*r.got = c
	return toolview.Text(toolview.Plain, "body"), true
}

// A completed late result marked as an error says both and is drawn as
// failed, plain or by its renderer; one without the member is as it was.
func TestACompletedLateResultThatIsAnErrorIsDrawnAsFailed(t *testing.T) {
	call := view.Call{CallID: "c1", Name: "bash", State: view.CallEnded, Committed: true}
	late := func(isError bool) view.Row {
		return view.Row{EntryID: "e2", Item: openresponses.NewFunctionCallOutput("c1", "exit 2"), ResultOf: "c1",
			Late: &view.Late{Status: agentsession.LateCompleted, Task: "t1", IsError: isError}}
	}
	ask := asks{calls: map[string]view.Call{"c1": call}}
	var seen view.Call
	for name, tools := range map[string]toolview.Renderers{"plain": nil, "renderer": {"bash": recorder{&seen}}} {
		seen = view.Call{}
		got := plain(renderRow(late(true), opts{}, tools, "", 80, newMarkdown(), ask))
		if !strings.Contains(got, "completed with an error") {
			t.Errorf("%s: no error wording:\n%s", name, got)
		}
		if name == "renderer" && !seen.Failed {
			t.Errorf("the renderer's call is not Failed")
		}
		seen = view.Call{}
		got = plain(renderRow(late(false), opts{}, tools, "", 80, newMarkdown(), ask))
		if strings.Contains(got, "with an error") || seen.Failed {
			t.Errorf("%s: a late result without the member is drawn as an error:\n%s", name, got)
		}
	}
	if lateWords(agentsession.LateCompleted, true) == lateWords(agentsession.LateCompleted, false) || lateWords(agentsession.LateCompleted, true) != errStyle.Render("completed with an error") {
		t.Errorf("the error wording is not drawn in the failed style")
	}
}
