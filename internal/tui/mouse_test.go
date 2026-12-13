package tui_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// The mouse acts where it starts: the wheel scrolls what it is over, and
// a drag selects in the area it began in, the conversation or the input,
// never across the two.

// longAnswer is an answer of lines line 1..n, a blank line between, so
// the conversation scrolls.
func longAnswer(n int) string {
	s := "first words"
	for i := 1; i <= n; i++ {
		s += fmt.Sprintf("\n\nline %d", i)
	}
	return s
}

// inputValue is the input's text, read under the lock the messages are
// applied under.
func (a *app) inputValue() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.m.InputValue()
}

// inputSelection is the text selected in the input.
func (a *app) inputSelection() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.m.InputSelection()
}

// inputLines pastes n lines, in1..inN, into the input, and returns them
// as the input's value.
func (a *app) inputLines(n int) string {
	var ls []string
	for i := 1; i <= n; i++ {
		ls = append(ls, fmt.Sprintf("in%d", i))
	}
	v := strings.Join(ls, "\n")
	a.paste(v)
	return v
}

func TestTheWheelOverAnInputThatOverflowsScrollsTheInput(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, longAnswer(40))))
	a.submit("hi")
	a.waitFor("the answer", all(has("line 40", "idle"), lacks("(not committed yet)")))
	n := inputRows + 4 // more than the input's rows show
	last := fmt.Sprintf("in%d", n)
	want := a.inputLines(n)
	s := a.screen()
	if showsRow(s, "in1") || !showsRow(s, last) {
		t.Fatalf("the input does not show its last rows; the test proves nothing:\n%s", s)
	}
	y := lineOf(s, last)
	for range n - 1 {
		a.send(tea.MouseWheelMsg{X: 4, Y: y, Button: tea.MouseWheelUp})
	}
	s = a.screen()
	if !showsRow(s, "in1") {
		t.Errorf("the wheel over the input did not scroll it to its top:\n%s", s)
	}
	if !strings.Contains(s, "line 40") {
		t.Errorf("the wheel over the input scrolled the conversation:\n%s", s)
	}
	for range n - 1 {
		a.send(tea.MouseWheelMsg{X: 4, Y: y, Button: tea.MouseWheelDown})
	}
	if s := a.screen(); !showsRow(s, last) || showsRow(s, "in1") {
		t.Errorf("the wheel down over the input did not scroll it back to its end:\n%s", s)
	}
	if got := a.inputValue(); got != want {
		t.Errorf("the wheel changed the input to %q", got)
	}
}

// inputRow is a screen line showing one of inputLines' rows.
var inputRow = regexp.MustCompile(`\bin\d+\b`)

// showsRow is whether the screen shows the input row holding row alone,
// so in1 is not taken for in10.
func showsRow(s, row string) bool {
	for _, l := range strings.Split(s, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == ">" && f[1] == row {
			return true
		}
	}
	return false
}

// The input grows with its value to a third of the screen, no fewer than
// five rows on a short one and no more than fifteen on a tall one.
func TestTheInputGrowsToAThirdOfTheScreen(t *testing.T) {
	for _, c := range []struct{ height, rows int }{{30, 10}, {12, 5}, {60, 15}} {
		a := newApp(t, cfgWith(say(nil, nil, "hi")))
		a.resize(100, c.height)
		a.inputLines(20)
		s := a.screen()
		shown := 0
		for _, l := range strings.Split(s, "\n") {
			if inputRow.MatchString(l) {
				shown++
			}
		}
		if shown != c.rows {
			t.Errorf("on a screen of %d rows the input shows %d rows of 20, want %d:\n%s", c.height, shown, c.rows, s)
		}
	}
}

// An input that shows the whole of its value has nothing to scroll: the
// wheel over it scrolls the conversation, as a page scrolls under a field
// that cannot.
func TestTheWheelOverAnInputThatFitsScrollsTheConversation(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, longAnswer(40))))
	a.submit("hi")
	a.waitFor("the answer", all(has("line 40", "idle"), lacks("(not committed yet)")))
	a.typeText("short")
	y := lineOf(a.screen(), "> short")
	for range 5 {
		a.send(tea.MouseWheelMsg{X: 4, Y: y, Button: tea.MouseWheelUp})
	}
	if s := a.screen(); strings.Contains(s, "line 40") {
		t.Errorf("the wheel over an input that fits did not scroll the conversation:\n%s", s)
	}
}

func TestADragInTheInputSelectsTheInputsTextOnly(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.submit("hi")
	a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
	a.typeText("alpha beta gamma")
	s := a.screen()
	y := lineOf(s, "> alpha")
	// From before "beta" up into the conversation: the selection stays in
	// the input and runs to its start.
	a.dragCells(8, y, 3, lineOf(s, "hello world"))
	if a.m.Selecting() {
		t.Errorf("a drag from the input drew a selection on the screen:\n%s", a.screen())
	}
	if got := a.inputSelection(); got != "alpha " {
		t.Errorf("the input's selection is %q, want %q", got, "alpha ")
	}
	a.key("ctrl+c")
	if got := a.copied(); len(got) != 1 || got[0] != "alpha " {
		t.Errorf("copied %q, want [\"alpha \"]", got)
	}
	if a.quitted() {
		t.Errorf("ctrl+c with the input's text selected quit")
	}
	if got := a.inputValue(); got != "alpha beta gamma" {
		t.Errorf("the copy changed the input to %q", got)
	}

	// Within one row: the columns dragged over, without the prompt.
	a.dragCells(0, y, 7, y)
	a.key("ctrl+c")
	if got := a.copied(); len(got) != 2 || got[1] != "alpha" {
		t.Errorf("copied %q, want the second to be \"alpha\"", got)
	}
}

// Typing over the input's selection replaces it, as in any text field.
func TestTypingReplacesTheInputsSelection(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.typeText("alpha beta gamma")
	y := lineOf(a.screen(), "> alpha")
	a.dragCells(8, y, 12, y)
	if got := a.inputSelection(); got != "beta" {
		t.Fatalf("the input's selection is %q, want \"beta\"", got)
	}
	a.typeText("B")
	if got := a.inputValue(); got != "alpha B gamma" {
		t.Errorf("typing over the selection made %q, want \"alpha B gamma\"", got)
	}
}

func TestADragInTheConversationStaysOnTheConversation(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.submit("hi")
	a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
	a.typeText("typed")
	s := a.screen()
	// From the answer down past the input, to the screen's last row.
	a.dragCells(0, lineOf(s, "hello world"), 50, strings.Count(s, "\n"))
	if got := a.inputSelection(); got != "" {
		t.Errorf("a drag from the conversation selected %q in the input", got)
	}
	a.key("ctrl+c")
	got := a.copied()
	// The answer's role dot is copied as its word.
	if len(got) != 1 || !strings.HasPrefix(got[0], "agent: hello world") {
		t.Fatalf("copied %q, want the answer first", got)
	}
	for _, not := range []string{"typed", "> ", "─", "idle"} {
		if strings.Contains(got[0], not) {
			t.Errorf("the copy ran past the conversation into %q: %q", not, got[0])
		}
	}
}

// A copied message says who spoke: the role's dot on its first line is
// written as its word ("user: ", "agent: ") and the indent under it on
// the others is left out, so a pasted conversation reads as a
// transcript.
func TestACopyWritesTheRoleDotAsItsWord(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "First **bold** line.\n\nSecond paragraph.")))
	long := strings.Repeat("word ", 20) + "end"
	human := agentturn.ContextWithTrigger(a.ctx, agentturn.Trigger{Kind: agentsession.TriggerHuman, Source: "terminal"})
	if _, err := a.ctl.Prompt(human, openresponses.UserText(long)); err != nil {
		t.Fatal(err)
	}
	s := a.waitFor("the answer", all(has("Second paragraph.", "idle"), lacks("(not committed yet)")))
	from, to := lineOf(s, "● word"), lineOf(s, "Second paragraph.")
	if from < 0 || to < 0 {
		t.Fatalf("no message on the screen:\n%s", s)
	}
	a.dragCells(0, from, 80, to)
	a.key("ctrl+c")
	got := a.copied()
	if len(got) != 1 {
		t.Fatalf("copied %q, want one copy", got)
	}
	t.Logf("copied:\n%s", got[0])
	if strings.Contains(got[0], "●") {
		t.Errorf("the copy kept a role dot: %q", got[0])
	}
	for _, l := range strings.Split(got[0], "\n") {
		if strings.HasPrefix(l, " ") {
			t.Errorf("the copy kept the indent under a dot: %q", l)
		}
	}
	if !strings.HasPrefix(got[0], "user: word word") || !strings.Contains(got[0], "end\n") {
		t.Errorf("copied %q, want the person's message as typed first, after \"user: \"", got[0])
	}
	if !strings.Contains(got[0], "\nagent: First bold line.") || !strings.HasSuffix(got[0], "\nSecond paragraph.") {
		t.Errorf("copied %q, want the answer's two lines, after \"agent: \"", got[0])
	}
}

// A selection that starts after the dot, in the message's text, copies
// the text alone: the word stands for the dot, so only a selection that
// takes the dot in writes it.
func TestACopyFromInsideAMessageHasNoRoleWord(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.submit("hi")
	s := a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
	y := lineOf(s, "● hello world")
	if y < 0 {
		t.Fatalf("no dotted answer on the screen:\n%s", s)
	}
	a.dragCells(2, y, 80, y)
	a.key("ctrl+c")
	if got := a.copied(); len(got) != 1 || got[0] != "hello world" {
		t.Errorf("copied %q, want \"hello world\"", got)
	}
}

// A drag that starts on the status line stays on the rows it started in.
func TestADragOnTheStatusLineStaysOnIt(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.submit("hi")
	a.waitFor("the answer", all(has("hello world", "idle")))
	a.dragCells(0, 0, 20, lineOf(a.screen(), "hello world"))
	a.key("ctrl+c")
	got := a.copied()
	if len(got) != 1 || strings.Contains(got[0], "\n") || !strings.Contains(got[0], "scripted") {
		t.Errorf("copied %q, want the status line alone", got)
	}
}

// No mouse event types into the input: a press, a motion, a release, a
// wheel and the other buttons leave its text as it was.
func TestMouseEventsNeverTypeIntoTheInput(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.typeText("abc")
	y := lineOf(a.screen(), "> abc")
	for _, msg := range []tea.Msg{
		tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseRight},
		tea.MouseReleaseMsg{X: 3, Y: y, Button: tea.MouseRight},
		tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseMiddle},
		tea.MouseReleaseMsg{X: 3, Y: y, Button: tea.MouseMiddle},
		tea.MouseMotionMsg{X: 5, Y: y},
		tea.MouseReleaseMsg{X: 5, Y: y},
		tea.MouseWheelMsg{X: 3, Y: y, Button: tea.MouseWheelUp},
		tea.MouseWheelMsg{X: 3, Y: y, Button: tea.MouseWheelDown},
		tea.MouseWheelMsg{X: 3, Y: y, Button: tea.MouseWheelLeft},
		tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: 4, Y: y, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft},
	} {
		a.send(msg)
		if got := a.inputValue(); got != "abc" {
			t.Fatalf("%T %+v changed the input to %q", msg, msg, got)
		}
	}
}

// While a permission waits for y or n the input is off: a click or a drag
// on it neither answers, nor types, nor selects.
func TestTheMouseOnTheInputLeavesAPermissionWaiting(t *testing.T) {
	cfg := cfgWith(callTool("call_1", "upper", `{"text":"abc"}`), say(nil, nil, "done"))
	cfg.Tools = []agenttool.Tool{upperTool(nil)}
	cfg.BeforeToolCall = deferAll("may I run upper?")
	a := newApp(t, cfg)
	a.submit("go")
	s := a.waitFor("the permission", has("Permission requested", "[y] approve"))
	lines := strings.Split(s, "\n")
	y := -1
	for i := len(lines) - 1; i > 0; i-- {
		if strings.HasPrefix(lines[i-1], "─") && strings.HasPrefix(lines[i+1], "─") {
			y = i
			break
		}
	}
	if y < 0 {
		t.Fatalf("no input row between the bars:\n%s", s)
	}
	a.dragCells(2, y, 30, y)
	a.send(tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft})
	a.send(tea.MouseReleaseMsg{X: 3, Y: y, Button: tea.MouseLeft})
	a.send(tea.MouseWheelMsg{X: 3, Y: y, Button: tea.MouseWheelUp})
	if got := a.inputValue(); got != "" {
		t.Errorf("the mouse typed %q into the input", got)
	}
	if got := a.inputSelection(); got != "" {
		t.Errorf("a drag selected %q in the off input", got)
	}
	if s := a.screen(); !strings.Contains(s, "Permission requested") {
		t.Errorf("the mouse answered the permission:\n%s", s)
	}
}
