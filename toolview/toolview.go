// Package toolview is how a client learns to show one tool's calls: a
// renderer per tool name, which an embedder hands the client, and the
// lines a renderer returns.
//
// A renderer reads only what the record holds of a call, through
// [view.Call]: its name and arguments, its state, its progress and its
// output, and the parameters schema of the tool as the config in force
// at the call names it. It never reaches the tool or the agent. So one
// renderer draws a call streaming in, waiting on a permission, running,
// replayed from a session months old or read from a store another
// process writes, and it works for a tool that knows nothing of the
// client: an MCP server's, or any other.
//
// A renderer may always decline, and the client then shows the call as
// it shows any tool's: the name and the arguments as key=value pairs.
// Arguments still streaming, arguments of another shape (an old session,
// a tool of the same name from elsewhere) or a schema that is not the
// one the renderer was written for are all reasons to decline.
//
// Lines carry roles, not styles: the client keeps the colors, the
// width and the wrapping, so a renderer is the same for any client that
// renders [view.Model].
//
// A renderer may also be handed a call's late result: the work a call
// started went on after it returned, and its true result came later. The
// call then has ended, its Output is the late output, and [view.Call.Late]
// is set; a renderer that draws it as an immediate result need not read it.
package toolview

import (
	"strings"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// Renderer shows the calls of one tool.
//
// The client calls it on its own goroutine each time it lays the
// conversation out, which may be every frame of a spinner, so it is
// quick and has no side effects. It must not keep the call: what the
// call holds is valid for the one call. A renderer that panics is taken
// to have declined. It may be handed a call's late result, marked by
// [view.Call.Late], and draws it as it draws the call's ended state.
type Renderer interface {
	// Head is what follows the tool's name on the call's line: what the
	// call does, from its arguments alone, so it reads the same while
	// the arguments stream, under a permission and once the call has
	// ended. The client draws the dot (a spinner in motion), the name
	// and the state around it. ok is false to show the arguments as the
	// client does.
	Head(c view.Call) (head Line, ok bool)
	// Body is what shows under the call's line: the progress of a
	// running call, the result of one that ended, or what a call waiting
	// on a permission would do. expanded is set when the user asked to
	// see the call in full; collapsed, a body is best kept to a line or
	// two. The client's own notes (the question of a deferred call, why
	// a call was blocked or cut off, the policy's verdict) stay, and
	// expanded the raw arguments are always shown above the body. ok is
	// false to show what the client does: the progress tail of a
	// running call and the size or the whole of an output.
	Body(c view.Call, expanded bool) (body []Line, ok bool)
}

// Bare is an optional interface of a [Renderer]: when Bare reports true,
// the head it gives stands in for the tool's name on the call's
// collapsed line, so a shell tool's call reads `○ $ ls` and not `○ bash
// $ ls`. The client still draws the dot and the state around the head
// and the notes under it; only the name goes. The head must then say what
// the tool is by itself. A call whose head is declined (ok false, empty,
// or a panic) has no head to stand in, and is drawn with its name and
// its arguments as key=value pairs. Expanded (ctrl+o) the name is always
// drawn: the raw view is where the person reads what will run, and the
// permission panel is never changed by a renderer.
type Bare interface {
	Bare() bool
}

// Loud is an optional interface of a [Renderer]: when Loud reports true,
// the tool's calls are never folded into a quiet run (see
// [view.Outline]), however short their output. It is for a tool whose
// row shows what the call did and whose output says nothing: an edit
// answers "edited x.go", and its row draws the diff. A renderer whose
// Loud panics is not.
type Loud interface {
	Loud() bool
}

// Answerer is an optional interface of a [Renderer], for a tool whose
// output is an answer in Markdown and whose call makes calls of its own:
// a sub-agent's, whose report would read as a mix of prose and data if
// drawn as raw lines among the calls it made ([view.Call.Children]).
//
// Answer is asked only of a call that has ended. When it gives an
// answer (ok true), the client draws it as it draws the agent's own
// messages, rendered, in a block of its own under the call's line, and
// the renderer's Body is not drawn: the answer stands for the output.
// Collapsed, the call's line carries the count of the calls it made,
// which are hidden, and the answer shows its first lines; expanded, the
// whole answer, then the calls, then the raw arguments. While such a
// call runs, its calls are drawn one line each under its line, the
// newest few. ok is false (a failure the body reports, an output that is
// no answer) to draw the call as any renderer's. The text is the
// record's; the client cleans it ([view.Clean]). An Answer that panics
// has declined.
type Answerer interface {
	Answer(c view.Call) (markdown string, ok bool)
}

// Renderers are the renderers a client uses, by tool name as the model
// calls it, an MCP tool's prefix included. A call to a tool with no
// renderer is shown as the client shows any tool's.
type Renderers map[string]Renderer

// Summarizer says what a run of calls of one tool did, in one line: the
// line a collapsed quiet run shows (see [view.Outline]). It
// reads the calls as [view.Call] values, the name and arguments
// the record holds and never the tool, and is quick and pure, as a
// [Renderer] is: it runs whenever the conversation is laid out. A
// summarizer that panics has declined.
type Summarizer interface {
	// Summarize is the line for calls, all of the tool the summarizer is
	// registered for, in the order they ran. ok is false to show the
	// client's own line: the counts by tool name and the lines of output
	// the run folded. A quiet call has ended and its Output is on the
	// record, and short (at most 5 lines and 400 runes), so a summarizer
	// may show a first line of it.
	Summarize(calls []view.Call) (line Line, ok bool)
}

// Summarizers are the summarizers a client uses, by tool name as the
// model calls it. A run takes its tool's summarizer when every one of
// its calls is that tool's; a run of several tools has the client's
// line.
type Summarizers map[string]Summarizer

// Origin is where a tool acts, which the client colors the calls of the
// tool by (console.WithToolOrigin). A workspace tool acts on the
// workspace (bash, read, write, edit...); a harness tool is the agent's
// own machinery (sub-agents, memory, skills, background...). Unknown is
// a tool the host did not classify, and the zero value.
type Origin int

const (
	Unknown Origin = iota
	Workspace
	Harness
)

// Role is what a span of a line is, which the client draws in its own
// way.
type Role int

const (
	// Plain is text drawn as the client draws text.
	Plain Role = iota
	// Dim is text of less weight: a count, a note, context around a
	// change.
	Dim
	// Emphasis is the part of a line the eye should find first: a path,
	// a command, a pattern.
	Emphasis
	// Added is a line or a part a change adds.
	Added
	// Removed is a line or a part a change removes.
	Removed
	// Error is a failure: a non-zero exit, a refused write.
	Error
)

// Span is a run of text with one role. Its text is one line; a client
// draws a newline in it as a space.
type Span struct {
	Text string
	Role Role
	// Syntax says the text is code, and in what: a file's name (`main.go`,
	// `Makefile`) or a language's (`go`). A client that highlights code
	// draws the text in that language's colors when it knows it, keeping
	// what the role says of the line (a change's added or removed line
	// stays one); any other client, and any syntax a client does not
	// know, draws the text by its role. Empty for text that is not code.
	Syntax string
}

// Line is one line of spans.
type Line []Span

// S is a span of text with role r.
func S(r Role, text string) Span { return Span{Text: text, Role: r} }

// Code is a span of text with role r that is code in syntax (see
// [Span.Syntax]).
func Code(r Role, syntax, text string) Span { return Span{Text: text, Role: r, Syntax: syntax} }

// Text is s as lines, each one span of role r, with a trailing newline
// dropped: what a renderer returns for a block of output.
func Text(r Role, s string) []Line {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	lines := make([]Line, len(parts))
	for i, p := range parts {
		lines[i] = Line{S(r, p)}
	}
	return lines
}

// String is the line's text, its roles dropped.
func (l Line) String() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}
