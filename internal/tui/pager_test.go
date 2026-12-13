package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
)

// scrollable is what the pager and a bubbles viewport share in these tests,
// with the viewport's results dropped.
type scrollable interface {
	SetContent(string)
	SetWidth(int)
	SetHeight(int)
	SetYOffset(int)
	GotoTop()
	GotoBottom()
	PageUp()
	PageDown()
	ScrollUp(int)
	ScrollDown(int)
	Update(tea.Msg)
	View() string
	YOffset() int
	AtTop() bool
	AtBottom() bool
}

// bubblesView is a viewport as a scrollable: the one the pager must match.
type bubblesView struct{ v *viewport.Model }

func (b bubblesView) SetContent(s string) { b.v.SetContent(s) }
func (b bubblesView) SetWidth(w int)      { b.v.SetWidth(w) }
func (b bubblesView) SetHeight(h int)     { b.v.SetHeight(h) }
func (b bubblesView) SetYOffset(n int)    { b.v.SetYOffset(n) }
func (b bubblesView) GotoTop()            { b.v.GotoTop() }
func (b bubblesView) GotoBottom()         { b.v.GotoBottom() }
func (b bubblesView) PageUp()             { b.v.PageUp() }
func (b bubblesView) PageDown()           { b.v.PageDown() }
func (b bubblesView) ScrollUp(n int)      { b.v.ScrollUp(n) }
func (b bubblesView) ScrollDown(n int)    { b.v.ScrollDown(n) }
func (b bubblesView) Update(msg tea.Msg)  { *b.v, _ = b.v.Update(msg) }
func (b bubblesView) View() string        { return b.v.View() }
func (b bubblesView) YOffset() int        { return b.v.YOffset() }
func (b bubblesView) AtTop() bool         { return b.v.AtTop() }
func (b bubblesView) AtBottom() bool      { return b.v.AtBottom() }

// pagerStep is one operation, applied to the pager and to the viewport. A
// side step is a sideways wheel: the viewport scrolls its lines sideways
// only when one is wider than the width, so it is run on content that fits.
type pagerStep struct {
	name string
	side bool
	do   func(s scrollable)
}

// pagerState is what the screen shows of a scrollable after a step.
type pagerState struct {
	view    string
	yOffset int
	atTop   bool
	atBot   bool
}

func stateOf(s scrollable) pagerState {
	return pagerState{view: s.View(), yOffset: s.YOffset(), atTop: s.AtTop(), atBot: s.AtBottom()}
}

// pagerScript is the operations a pager is put through over content: each
// size, each way of scrolling, content that shrinks under the view and
// grows back, and a width of nothing.
func pagerScript(content string, side bool) []pagerStep {
	short := "one\ntwo\nthree"
	steps := []pagerStep{
		{name: "SetWidth(40)", do: func(s scrollable) { s.SetWidth(40) }},
		{name: "SetHeight(5)", do: func(s scrollable) { s.SetHeight(5) }},
		{name: "SetContent", do: func(s scrollable) { s.SetContent(content) }},
		{name: "GotoBottom", do: func(s scrollable) { s.GotoBottom() }},
		{name: "ScrollUp(1)", do: func(s scrollable) { s.ScrollUp(1) }},
		{name: "ScrollUp(5)", do: func(s scrollable) { s.ScrollUp(5) }},
		{name: "ScrollDown(1)", do: func(s scrollable) { s.ScrollDown(1) }},
		{name: "ScrollDown(5)", do: func(s scrollable) { s.ScrollDown(5) }},
		{name: "PageUp", do: func(s scrollable) { s.PageUp() }},
		{name: "PageUp", do: func(s scrollable) { s.PageUp() }},
		{name: "PageUp", do: func(s scrollable) { s.PageUp() }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "GotoTop", do: func(s scrollable) { s.GotoTop() }},
		{name: "SetYOffset(-3)", do: func(s scrollable) { s.SetYOffset(-3) }},
		{name: "SetYOffset(2)", do: func(s scrollable) { s.SetYOffset(2) }},
		{name: "SetYOffset(1000)", do: func(s scrollable) { s.SetYOffset(1000) }},
		{name: "ScrollUp(5) past the bottom", do: func(s scrollable) { s.ScrollUp(5) }},
		{name: "ScrollDown(9) from the top", do: func(s scrollable) { s.GotoTop(); s.ScrollDown(9) }},
		{name: "wheel down", do: func(s scrollable) { s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown}) }},
		{name: "wheel down", do: func(s scrollable) { s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown}) }},
		{name: "wheel up", do: func(s scrollable) { s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp}) }},
		{name: "wheel up at the top", do: func(s scrollable) { s.GotoTop(); s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp}) }},
		{name: "SetHeight(12)", do: func(s scrollable) { s.SetHeight(12) }},
		{name: "GotoBottom", do: func(s scrollable) { s.GotoBottom() }},
		{name: "SetHeight(3)", do: func(s scrollable) { s.SetHeight(3) }},
		{name: "ScrollDown(1) past the bottom", do: func(s scrollable) { s.ScrollDown(1) }},
		{name: "SetWidth(20)", do: func(s scrollable) { s.SetWidth(20) }},
		{name: "GotoTop", do: func(s scrollable) { s.GotoTop() }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "SetWidth(60)", do: func(s scrollable) { s.SetWidth(60) }},
		{name: "SetContent(short) under the view", do: func(s scrollable) { s.SetContent(short) }},
		{name: "SetContent(content) again", do: func(s scrollable) { s.SetContent(content) }},
		{name: "SetHeight(1)", do: func(s scrollable) { s.SetHeight(1) }},
		{name: "PageDown", do: func(s scrollable) { s.PageDown() }},
		{name: "SetWidth(0)", do: func(s scrollable) { s.SetWidth(0) }},
		{name: "SetWidth(40)", do: func(s scrollable) { s.SetWidth(40) }},
		{name: "SetHeight(40) to show it all", do: func(s scrollable) { s.SetHeight(40) }},
		{name: "SetContent(empty)", do: func(s scrollable) { s.SetContent("") }},
		{name: "SetContent(content) once more", do: func(s scrollable) { s.SetContent(content) }},
		// Sideways: a shifted wheel, and the wheel's left and right.
		{name: "shift wheel down", side: true, do: func(s scrollable) {
			s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, Mod: tea.ModShift})
		}},
		{name: "shift wheel up", side: true, do: func(s scrollable) {
			s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp, Mod: tea.ModShift})
		}},
		{name: "wheel left", side: true, do: func(s scrollable) { s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelLeft}) }},
		{name: "wheel right", side: true, do: func(s scrollable) { s.Update(tea.MouseWheelMsg{Button: tea.MouseWheelRight}) }},
	}
	var out []pagerStep
	for _, st := range steps {
		if st.side && !side {
			continue
		}
		out = append(out, st)
	}
	return out
}

// TestPagerMatchesViewport runs the same operations on a pager and on a
// bubbles viewport with soft wrap off, and asserts the screen and the scroll
// state agree after each one.
func TestPagerMatchesViewport(t *testing.T) {
	cases := []struct {
		name    string
		content string
		// side is whether every line fits the width the sideways steps run
		// at: a viewport scrolls sideways when one line is wider, and the
		// pager does not.
		side bool
	}{
		{"lines of varying length", varyingLines(30), true},
		{"styled lines", styledLines(20), false},
		{"lines wider than the width", wideLines(20), false},
		{"tabs, carriage returns and blank lines", "\tindented\tcode\ntext\r\na\rb\n\x1b[7m\x1b[0m\n\n   \nlast", true},
		{"shorter than the height", "one\ntwo\nthree", true},
		{"ends in a newline", "a\nb\nc\n", true},
		{"no content", "", true},
		{"one blank line", "   ", true},
		{"one line of escapes and no text", "\x1b[0m", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p pager
			v := viewport.New()
			for i, st := range pagerScript(tc.content, tc.side) {
				st.do(&p)
				st.do(bubblesView{&v})
				want, got := stateOf(bubblesView{&v}), stateOf(&p)
				if got != want {
					t.Fatalf("step %d (%s):\nviewport %#v\npager    %#v", i, st.name, want, got)
				}
			}
		})
	}
}

// TestPagerKeepsItsLines is the pager's share of the copy path: the lines
// SetContentLines is given are the lines the pager shows, not a copy, and
// showing them changes none.
func TestPagerKeepsItsLines(t *testing.T) {
	lines := []string{"short", strings.Repeat("w", 90), "tail"}
	before := strings.Join(lines, "\n")
	var p pager
	p.SetWidth(10)
	p.SetHeight(3)
	p.SetContentLines(lines)
	if &p.lines[0] != &lines[0] {
		t.Error("SetContentLines copied the lines")
	}
	_ = p.View()
	if got := strings.Join(lines, "\n"); got != before {
		t.Errorf("View changed the lines: %q, want %q", got, before)
	}
}

// varyingLines is n lines of growing length, none wider than 40 columns.
func varyingLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = strings.Repeat("x", i*7%37) + fmt.Sprint(i)
	}
	return strings.Join(lines, "\n")
}

// styledLines is n lines of ANSI-styled text, a few wider than the
// narrower widths the script sets.
func styledLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("\x1b[1mbold %d\x1b[0m and \x1b[38;5;2mgreen\x1b[0m plain text %s", i, strings.Repeat("y", i%5*4))
	}
	return strings.Join(lines, "\n")
}

// wideLines is n lines of which a third are wider than 40 columns, with a
// wide-character line and a styled one among them.
func wideLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		switch i % 3 {
		case 0:
			lines[i] = strings.Repeat("w", 90)
		case 1:
			lines[i] = "\x1b[31m" + strings.Repeat("界", 30) + "\x1b[0m"
		default:
			lines[i] = fmt.Sprintf("row %d", i)
		}
	}
	return strings.Join(lines, "\n")
}
