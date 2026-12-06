package console

import (
	"time"

	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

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

// WithCallTimeout gives the time a call may run before its tool or the
// host stops it; a running call shows it after how long it has run,
// "12s / 2m", in the warn color past four fifths of it. f returns 0 for
// a call whose limit is not known, which shows its elapsed time alone.
func WithCallTimeout(f func(view.Call) time.Duration) Option {
	return func(c *config) { c.look = append(c.look, tui.WithCallTimeout(f)) }
}

// WithoutSystemPrompt leaves the system prompt out of the conversation.
// By default its first line is a condensed row, "▸ system prompt · 3
// parts, 12.3k chars", that a click or Ctrl-O on the selected row
// expands into its parts, and a config entry that changes the
// instructions in force adds a row naming the parts it added, rewrote
// and dropped.
func WithoutSystemPrompt() Option {
	return func(c *config) { c.look = append(c.look, tui.WithoutSystemPrompt()) }
}
