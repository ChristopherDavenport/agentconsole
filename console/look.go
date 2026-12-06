package console

import "github.com/ChristopherDavenport/agentconsole/internal/tui"

// WithMarkdownCode sets the color of inline code in the agent's
// markdown, on a dark background and on a light one, each a color as
// lipgloss reads it: an ANSI 256 index ("214") or a hex color
// ("#ffaf00"). "" keeps the default of either, an amber (222) on dark
// and a brown (130) on light, both on glamour's grey cell. A fenced
// code block keeps its highlighting.
func WithMarkdownCode(dark, light string) Option {
	return func(c *config) { c.look = append(c.look, tui.WithMarkdownCode(dark, light)) }
}

// WithRoleLabels draws each message under a label line, "user" or
// "agent", in place of the default: a filled dot inline with the
// message's first line, blue for the person's words and green for the
// agent's. A message the host composed keeps its label line, which
// says where it came from, either way.
func WithRoleLabels() Option {
	return func(c *config) { c.look = append(c.look, tui.WithRoleLabels()) }
}
