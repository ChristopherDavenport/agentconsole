package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// fileRenderer draws a call of a tool taking a path as the path, and its
// output as a count of lines, or as the lines themselves expanded. It
// declines arguments it cannot decode.
type fileRenderer struct{}

func (fileRenderer) Head(c view.Call) (toolview.Line, bool) {
	var a struct {
		Path string `json:"path"`
	}
	if json.Unmarshal([]byte(c.Args), &a) != nil || a.Path == "" {
		return nil, false
	}
	return toolview.Line{toolview.S(toolview.Emphasis, a.Path)}, true
}

func (fileRenderer) Body(c view.Call, expanded bool) ([]toolview.Line, bool) {
	switch c.State {
	case view.CallEnded:
		if expanded {
			return toolview.Text(toolview.Plain, "file: "+c.Output), true
		}
		return []toolview.Line{{toolview.S(toolview.Dim, "read it")}}, true
	case view.CallDeferred:
		return []toolview.Line{{toolview.S(toolview.Removed, "- old"), toolview.S(toolview.Added, " + new")}}, true
	}
	return nil, false
}

// sloppy declines its body but returns lines with it anyway.
type sloppy struct{}

func (sloppy) Head(view.Call) (toolview.Line, bool) { return nil, false }
func (sloppy) Body(view.Call, bool) ([]toolview.Line, bool) {
	return toolview.Text(toolview.Plain, "not drawn"), false
}

// panicky is a renderer with a bug.
type panicky struct{}

func (panicky) Head(view.Call) (toolview.Line, bool)         { panic("head") }
func (panicky) Body(view.Call, bool) ([]toolview.Line, bool) { panic("body") }

func callRow(id string, c view.Call) view.Row {
	return view.Row{EntryID: id, Item: &openresponses.FunctionCall{CallID: c.CallID, Name: c.Name, Arguments: c.Args}, Call: &c}
}

func TestARendererDrawsItsToolsCalls(t *testing.T) {
	tools := toolview.Renderers{"read": fileRenderer{}, "bad": panicky{}, "grep": sloppy{}}
	m := view.Model{Rows: []view.Row{
		callRow("e1", view.Call{CallID: "c1", Name: "read", Args: `{"path":"a.go"}`, State: view.CallEnded, Output: "x\ny", Committed: true, Verdict: "ask"}),
		callRow("e2", view.Call{CallID: "c2", Name: "read", Args: `{"pa`, State: view.CallOpen}),
		callRow("e3", view.Call{CallID: "c3", Name: "bad", Args: `{"k":"v"}`, State: view.CallEnded, Output: "out", Committed: true, Verdict: "ask"}),
		callRow("e4", view.Call{CallID: "c4", Name: "read", Args: `{"path":"b.go"}`, State: view.CallDeferred, Reason: "may I?"}),
		callRow("e5", view.Call{CallID: "c5", Name: "grep", Args: `{"pattern":"p"}`, State: view.CallEnded, Output: "hit", Committed: true, Verdict: "ask",
			Children: []view.Call{{CallID: "c6", Name: "read", Args: `{"path":"c.go"}`, State: view.CallRunning, Partial: "going"}}}),
		callRow("e7", view.Call{CallID: "c7", Name: "read", Args: `{"path":"d.go"}`, State: view.CallEnded, Output: "z"}),
	}}
	out, _ := renderRows(m, opts{}, nil, tools, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
	got := plain(out)
	for _, want := range []string{
		"○ read a.go  read it\n",                  // the head for the arguments, and the body's one dim line for the output on the call's line
		"read {\"pa",                              // arguments still streaming: declined, the raw arguments
		"○ bad k=\"v\"  · 1 line (ctrl+o)\n",      // a panic is a decline, and the client's count is on the line too
		"◆ read b.go [deferred]",                  // the client's state after the head
		"  - old + new\n  ? may I?",               // a body that is not dim is under the line, then the client's question
		"○ grep pattern=\"p\"  · 1 line (ctrl+o)", // declined both: as before
		"  ● read c.go [running]",                 // a child call by its tool's renderer
		"    ...\n      going",                    // whose body declined: the progress tail
		"○ read d.go (live)  read it",             // an output not on the record yet
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, `path="a.go"`) || strings.Contains(got, "2 lines") || strings.Contains(got, "not drawn") {
		t.Errorf("the client's own head or body is drawn beside the renderer's:\n%s", got)
	}

	// Expanded, the raw arguments are shown above the renderer's body,
	// always: what a call does is read from what it was given.
	out, _ = renderRows(m, opts{output: true}, nil, tools, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
	got = plain(out)
	if !strings.Contains(got, "○ read a.go [ended]\n  args: {\"path\":\"a.go\"}\n  file: x\n  y") {
		t.Errorf("the expanded call is not the head, the arguments and the body:\n%s", got)
	}
	if !strings.Contains(got, "○ read d.go [ended] (live)\n  args: {\"path\":\"d.go\"}\n  file: z") {
		t.Errorf("an expanded call whose output is not on the record does not say so:\n%s", got)
	}
}

// shell draws its head as `$ command` and stands in for the tool's name.
type shell struct{}

func (shell) Head(c view.Call) (toolview.Line, bool) {
	var a struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(c.Args), &a) != nil || a.Command == "" {
		return nil, false
	}
	return toolview.Line{toolview.S(toolview.Dim, "$ "), toolview.S(toolview.Emphasis, a.Command)}, true
}
func (shell) Body(view.Call, bool) ([]toolview.Line, bool) { return nil, false }
func (shell) Bare() bool                                   { return true }

// brokenBare is bare, and panics in both its head and its Bare.
type brokenBare struct{ shell }

func (brokenBare) Head(view.Call) (toolview.Line, bool) { panic("head") }

type brokenFlag struct{ shell }

func (brokenFlag) Bare() bool { panic("bare") }

func TestABareRendererStandsInForTheName(t *testing.T) {
	tools := toolview.Renderers{"bash": shell{}, "read": fileRenderer{}, "broken": brokenBare{}, "flag": brokenFlag{}}
	m := view.Model{Rows: []view.Row{
		callRow("e1", view.Call{CallID: "c1", Name: "bash", Args: `{"command":"ls -l"}`, State: view.CallEnded, Output: "x\ny", Committed: true, Verdict: "ask"}),
		callRow("e2", view.Call{CallID: "c2", Name: "bash", Args: `{"co`, State: view.CallOpen}),
		callRow("e3", view.Call{CallID: "c3", Name: "read", Args: `{"path":"a.go"}`, State: view.CallEnded, Output: "x\ny", Committed: true, Verdict: "ask"}),
		callRow("e4", view.Call{CallID: "c4", Name: "broken", Args: `{"command":"pwd"}`, State: view.CallEnded, Output: "x", Committed: true, Verdict: "ask"}),
		callRow("e5", view.Call{CallID: "c5", Name: "flag", Args: `{"command":"id"}`, State: view.CallEnded, Output: "x", Committed: true, Verdict: "ask"}),
		callRow("e6", view.Call{CallID: "c6", Name: "bash", Args: `{"command":"make"}`, State: view.CallDeferred, Reason: "may I?"}),
		callRow("e7", view.Call{CallID: "c7", Name: "bash", Args: `{"command":"top"}`, State: view.CallRunning,
			Children: []view.Call{{CallID: "c8", Name: "bash", Args: `{"command":"ps"}`, State: view.CallRunning}}}),
	}}
	got := plain(func() string {
		s, _ := renderRows(m, opts{}, nil, tools, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
		return s
	}())
	for _, want := range []string{
		"○ $ ls -l  · 2 lines (ctrl+o)\n", // the head alone after the dot, then the count
		"bash {\"co",                      // arguments still streaming: declined, the name and the arguments
		"○ read a.go",                     // a renderer that is not bare keeps its name
		`○ broken command="pwd"`,          // a panicking head declines: name and key=value
		"○ flag $ id",                     // a panicking Bare is not bare
		"◆ $ make [deferred]",             // the dot and the state stay the client's
		"● $ top [running]",               // a spinner in the dot
		"  ● $ ps [running]",              // a child call is drawn by its renderer too
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "bash $") || strings.Contains(got, "bash ls") {
		t.Errorf("the name is drawn before a bare head:\n%s", got)
	}
	// Expanded, the name is drawn: the raw view says which tool it is.
	out, _ := renderRows(m, opts{output: true}, nil, tools, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
	if got := plain(out); !strings.Contains(got, "○ bash $ ls -l [ended]\n  args: {\"command\":\"ls -l\"}") {
		t.Errorf("the expanded call does not keep its name:\n%s", got)
	}
}

// subAgent draws a sub-agent's call as its brief, and gives its output as
// the answer once it ended; its body is the raw output, which an answer
// replaces.
type subAgent struct{}

func (subAgent) Head(c view.Call) (toolview.Line, bool) {
	var a struct {
		Input string `json:"input"`
	}
	if json.Unmarshal([]byte(c.Args), &a) != nil || a.Input == "" {
		return nil, false
	}
	return toolview.Line{toolview.S(toolview.Emphasis, a.Input)}, true
}
func (subAgent) Body(c view.Call, _ bool) ([]toolview.Line, bool) {
	return toolview.Text(toolview.Plain, "raw: "+c.Output), true
}
func (subAgent) Answer(c view.Call) (string, bool) { return c.Output, !c.Failed }

func TestASubAgentsCallReadsAsAnAnswer(t *testing.T) {
	tools := toolview.Renderers{"explore": subAgent{}, "read": fileRenderer{}}
	kids := func(n int, st view.CallState) []view.Call {
		var cs []view.Call
		for i := range n {
			p := string(rune('a'+i)) + ".go"
			cs = append(cs, view.Call{CallID: "k" + p, Name: "read", Args: `{"path":"` + p + `"}`, State: st, Output: "x", Partial: "going\non", Committed: true})
		}
		return cs
	}
	answer := "## Found\n\nThe **loop** lives in `run.go`.\n\n- one\n- two\n- three\n- four\n- five\n- six"
	render := func(o opts, cs ...view.Call) string {
		var rows []view.Row
		for i, c := range cs {
			rows = append(rows, callRow("e"+string(rune('1'+i)), c))
		}
		out, _ := renderRows(view.Model{Rows: rows}, o, nil, tools, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
		return plain(out)
	}
	has := func(t *testing.T, got string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("missing %q in:\n%s", w, got)
			}
		}
	}
	hasNot := func(t *testing.T, got string, nots ...string) {
		t.Helper()
		for _, w := range nots {
			if strings.Contains(got, w) {
				t.Errorf("%q drawn in:\n%s", w, got)
			}
		}
	}

	t.Run("running", func(t *testing.T) {
		got := render(opts{}, view.Call{CallID: "c1", Name: "explore", Args: `{"input":"find the loop"}`, State: view.CallRunning, Children: kids(6, view.CallEnded)})
		// The head, the count, then the newest calls one line each.
		has(t, got, "● explore find the loop [running]", "· 6 calls", "  … 2 earlier calls\n  ○ read c.go  read it\n  ○ read d.go  read it\n  ○ read e.go  read it\n  ○ read f.go  read it")
		hasNot(t, got, "read a.go", "read b.go")
		got = render(opts{}, view.Call{CallID: "c1", Name: "explore", Args: `{"input":"find the loop"}`, State: view.CallRunning, Children: kids(1, view.CallRunning)})
		has(t, got, "  ● read a.go [running]")
		hasNot(t, got, "going") // a child's progress is not drawn: one line each
	})

	ended := view.Call{CallID: "c1", Name: "explore", Args: `{"input":"find the loop"}`, State: view.CallEnded, Output: answer, Committed: true, Children: kids(3, view.CallEnded)}
	t.Run("ended collapsed", func(t *testing.T) {
		got := render(opts{}, ended)
		// The head and the count on one line, a blank line, the answer as
		// markdown, cut with the hint.
		has(t, got, "○ explore find the loop  · 3 calls\n\n", "Found", "The loop lives in ", "more line", "(ctrl+o)")
		hasNot(t, got, "read a.go", "**loop**", "## Found", "raw:", "args:", "[ended]")
		if strings.Contains(got, "six") {
			t.Errorf("the collapsed answer is not cut:\n%s", got)
		}
	})
	t.Run("expanded", func(t *testing.T) {
		got := render(opts{output: true}, ended)
		has(t, got, "○ explore find the loop [ended]  · 3 calls\n\n", "six", "○ read a.go [ended]", "○ read c.go [ended]")
		hasNot(t, got, "raw:", "more line")
		// The answer, then the calls, then the raw arguments last.
		ia, ic, iarg := strings.Index(got, "six"), strings.Index(got, "read a.go"), strings.Index(got, `  args: {"input":"find the loop"}`)
		if ia < 0 || ic < ia || iarg < ic {
			t.Errorf("not answer, calls, arguments in that order:\n%s", got)
		}
	})
	t.Run("declined", func(t *testing.T) {
		failed := ended
		failed.Failed, failed.Output = true, "boom"
		// A declined answer draws as today: the body and the calls.
		has(t, render(opts{}, failed), "  raw: boom", "  ○ read a.go  read it")
		// No children, an answer: the answer block, no count.
		lone := ended
		lone.Children = nil
		got := render(opts{}, lone)
		has(t, got, "○ explore find the loop\n\n", "The loop lives in ")
		hasNot(t, got, "calls")
	})
}
