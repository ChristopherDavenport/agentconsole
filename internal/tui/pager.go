package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// wheelLines is how many lines a turn of the mouse wheel scrolls: the
// viewport's default, which the conversation never changed.
const wheelLines = 3

// pager shows a window of the conversation's lines: what a bubbles viewport
// does with soft wrap off, no gutter and no horizontal scroll, which is all
// the conversation uses. The content is wrapped to the width already, so the
// pager keeps no width of its longest line and scrolls only up and down; a
// line the width does not fit is cut, as the viewport cuts it, and only the
// lines on screen are measured. The lines are shared with the caller, who
// does not change them after SetContentLines.
type pager struct {
	lines   []string
	width   int
	height  int
	yOffset int
}

// SetContent splits s into lines and shows them; see SetContentLines.
func (p *pager) SetContent(s string) {
	p.SetContentLines(strings.Split(s, "\n"))
}

// SetContentLines sets the lines shown. They are kept, not copied or
// measured, so the caller splits its content once and shares the lines. The
// lines hold no newline: SetContent splits on them, and this does not. A
// content of one line with no width is no content, as the viewport has it,
// so there is nothing to scroll. When the offset is past the new last line,
// it moves to the bottom.
func (p *pager) SetContentLines(lines []string) {
	if len(lines) == 1 && ansi.StringWidth(lines[0]) == 0 {
		lines = nil
	}
	p.lines = lines
	if p.yOffset > p.maxYOffset() {
		p.GotoBottom()
	}
}

// Width is the width the lines are cut to.
func (p *pager) Width() int { return p.width }

// SetWidth sets the width the lines are cut to.
func (p *pager) SetWidth(w int) { p.width = w }

// Height is the number of lines shown.
func (p *pager) Height() int { return p.height }

// SetHeight sets the number of lines shown. The offset is not moved, as the
// viewport's is not: a view past the bottom is shown as it is.
func (p *pager) SetHeight(h int) { p.height = h }

// YOffset is the line at the top of the view.
func (p *pager) YOffset() int { return p.yOffset }

// SetYOffset moves the view to line n, kept between the first line and the
// last one that fills the view.
func (p *pager) SetYOffset(n int) {
	p.yOffset = min(max(n, 0), p.maxYOffset())
}

// maxYOffset is the offset of the last view: the one whose last line is the
// content's last line, or zero when the content fits.
func (p *pager) maxYOffset() int {
	return max(0, len(p.lines)-p.height)
}

// AtTop is whether the view is at the first line.
func (p *pager) AtTop() bool { return p.yOffset <= 0 }

// AtBottom is whether the view is at or past the last view.
func (p *pager) AtBottom() bool { return p.yOffset >= p.maxYOffset() }

// ScrollDown moves the view down n lines, and not past the last view.
func (p *pager) ScrollDown(n int) {
	if p.AtBottom() || n == 0 || len(p.lines) == 0 {
		return
	}
	p.SetYOffset(p.yOffset + n)
}

// ScrollUp moves the view up n lines, and not past the first line.
func (p *pager) ScrollUp(n int) {
	if p.AtTop() || n == 0 || len(p.lines) == 0 {
		return
	}
	p.SetYOffset(p.yOffset - n)
}

// PageDown moves the view down by its height.
func (p *pager) PageDown() {
	if p.AtBottom() {
		return
	}
	p.ScrollDown(p.height)
}

// PageUp moves the view up by its height.
func (p *pager) PageUp() {
	if p.AtTop() {
		return
	}
	p.ScrollUp(p.height)
}

// GotoTop moves the view to the first line.
func (p *pager) GotoTop() { p.SetYOffset(0) }

// GotoBottom moves the view to the last view.
func (p *pager) GotoBottom() { p.SetYOffset(p.maxYOffset()) }

// Update scrolls on a mouse wheel message: a turn of the wheel up or down
// scrolls wheelLines. A shifted wheel and the sideways buttons are left out:
// the conversation has no horizontal scroll, its lines being wrapped to the
// width. Other messages are ignored.
func (p *pager) Update(msg tea.Msg) {
	wheel, ok := msg.(tea.MouseWheelMsg)
	if !ok {
		return
	}
	switch wheel.Button {
	case tea.MouseWheelDown:
		if !wheel.Mod.Contains(tea.ModShift) {
			p.ScrollDown(wheelLines)
		}
	case tea.MouseWheelUp:
		if !wheel.Mod.Contains(tea.ModShift) {
			p.ScrollUp(wheelLines)
		}
	}
}

// View is the view's lines, each cut to the width, padded by lipgloss to the
// width and height as the viewport pads them. Only the lines on screen are
// cut and measured; the rest of the content is not touched.
func (p *pager) View() string {
	if p.width == 0 || p.height == 0 {
		return ""
	}
	top := min(p.yOffset, len(p.lines))
	bottom := min(top+p.height, len(p.lines))
	var b strings.Builder
	for i := top; i < bottom; i++ {
		if i > top {
			b.WriteByte('\n')
		}
		b.WriteString(ansi.Truncate(p.lines[i], p.width, ""))
	}
	return lipgloss.NewStyle().Width(p.width).Height(p.height).Render(b.String())
}
