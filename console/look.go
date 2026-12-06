package console

import (
	"time"

	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/toolview"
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

// Palette is the colors the conversation is drawn in (WithPalette). Each
// field is an ANSI color string as the status line's colors take it: "4",
// "208", "#rrggbb". An empty field keeps its default, which is:
//
//   - User "4" (blue): the person's dot and "user" label.
//   - Agent "2" (green): the agent's dot and "agent" label.
//   - Workspace "3" (yellow): a call of a workspace tool, in every state.
//   - Harness "5" (magenta): a call of a harness tool, in every state.
//   - Unknown "5" (magenta): a call the host did not classify.
//   - Running "12" (bright blue): the run line while a run goes.
//   - UserBackground "236": the band behind the person's own messages;
//     "none" draws no band.
type Palette struct {
	User, Agent                 string
	Workspace, Harness, Unknown string
	Running                     string
	UserBackground              string
}

// WithPalette draws the conversation in p's colors.
func WithPalette(p Palette) Option {
	return func(c *config) { c.look = append(c.look, tui.WithPalette(tui.Palette(p))) }
}

// WithToolOrigin classifies each call by its tool's name, so a call of a
// workspace tool and a call of a harness tool are drawn in their own
// colors (Palette.Workspace, Palette.Harness), in every state. A tool fn
// gives toolview.Unknown, and every call when fn is nil, is drawn in
// Palette.Unknown.
func WithToolOrigin(fn func(name string) toolview.Origin) Option {
	return func(c *config) { c.look = append(c.look, tui.WithToolOrigin(fn)) }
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
