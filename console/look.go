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
