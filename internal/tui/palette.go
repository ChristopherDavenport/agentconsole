package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentconsole/toolview"
)

// Palette is the colors the conversation draws its rows in. A color is an
// ANSI color string as the status line's colors take it ("4", "208",
// "#rrggbb"); an empty field keeps its default. Every row an item draws is
// in its own item's color: the person's and the agent's messages in User
// and Agent; a call in its tool's origin's color, in every state, the
// spinner and the state and the clock included. Running colors the run
// line, which is the run's and not one item's.
type Palette struct {
	// User is the person's dot and label; Agent the agent's.
	User, Agent string
	// Workspace is a call of a tool that acts in the workspace (bash,
	// read, write...); Harness a call of the agent's own machinery
	// (sub-agents, memory, skills...); Unknown a call the host did not
	// classify (WithToolOrigin).
	Workspace, Harness, Unknown string
	// Running is the run line while the run goes: its spinner, phase and
	// the run's figures' lead.
	Running string
	// UserBackground is the band behind the person's own messages,
	// across the width. "none" draws no band.
	UserBackground string
}

// defaultPalette is what a Palette's empty fields keep: Solarized's accent
// colors (the hex values are Solarized's, which terminals without truecolor
// degrade to the nearest ANSI color). Unknown is violet, so an unclassified
// call is told from both the workspace's and the harness's.
var defaultPalette = Palette{
	User:           "#268bd2", // blue
	Agent:          "#2aa198", // cyan
	Workspace:      "#b58900", // yellow
	Harness:        "#cb4b16", // orange
	Unknown:        "#6c71c4", // violet
	Running:        "#d33682", // magenta
	UserBackground: "#073642", // base02
}

// or is p with its empty fields set to their defaults. The zero Palette is
// the default one.
func (p Palette) or() Palette {
	def := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	return Palette{
		User:           def(p.User, defaultPalette.User),
		Agent:          def(p.Agent, defaultPalette.Agent),
		Workspace:      def(p.Workspace, defaultPalette.Workspace),
		Harness:        def(p.Harness, defaultPalette.Harness),
		Unknown:        def(p.Unknown, defaultPalette.Unknown),
		Running:        def(p.Running, defaultPalette.Running),
		UserBackground: def(p.UserBackground, defaultPalette.UserBackground),
	}
}

// style is the foreground of color c.
func (p Palette) style(c string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(c))
}

// user is the style of the person's dot and label.
func (p Palette) user() lipgloss.Style { return p.style(p.or().User) }

// agent is the style of the agent's dot and label.
func (p Palette) agent() lipgloss.Style { return p.style(p.or().Agent) }

// toolStyle is the style of a call whose tool has origin o.
func (p Palette) toolStyle(o toolview.Origin) lipgloss.Style {
	p = p.or()
	switch o {
	case toolview.Workspace:
		return p.style(p.Workspace)
	case toolview.Harness:
		return p.style(p.Harness)
	}
	return p.style(p.Unknown)
}

// originOf is the origin of the tool named name.
func (a asks) originOf(name string) toolview.Origin {
	if a.origin == nil {
		return toolview.Unknown
	}
	return a.origin(name)
}

// toolStyle is the style of the call of the tool named name.
func (a asks) toolStyle(name string) lipgloss.Style {
	return a.pal.toolStyle(a.originOf(name))
}

// WithPalette draws the rows in p's colors; its empty fields keep the
// defaults.
func WithPalette(p Palette) Option { return func(m *Model) { m.pal = p.or() } }

// WithToolOrigin classifies a call by its tool's name, so its row is drawn
// in its origin's color; nil, or a name it gives Unknown, is drawn in the
// Unknown color.
func WithToolOrigin(f func(name string) toolview.Origin) Option {
	return func(m *Model) { m.origin = f }
}

// bandLines is s with each of its lines padded with spaces to width, in
// the background color bg, so the band reads as a block across the width.
// A reset inside a line (a dot's, a label's) would end the background at
// its column, so each is followed by the background again. The padding is
// spaces at the line's end, which a copy trims. "none" or "" is no band.
func bandLines(s string, width int, bg string) string {
	if bg == "" || bg == "none" {
		return s
	}
	open := lipgloss.NewStyle().Background(lipgloss.Color(bg)).Render("x")
	open = open[:strings.Index(open, "x")]
	reset := ""
	if open != "" {
		reset = "\x1b[0m"
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if open != "" {
			l = strings.ReplaceAll(strings.ReplaceAll(l, reset, reset+open), "\x1b[m", "\x1b[m"+open)
		}
		pad := max(width-lipgloss.Width(l), 0)
		lines[i] = open + l + strings.Repeat(" ", pad) + reset
	}
	return strings.Join(lines, "\n")
}
