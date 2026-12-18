package console

import (
	"fmt"
	"time"

	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// StatusPosition is where the status line sits.
type StatusPosition string

// The status line's positions.
const (
	// StatusTop is the screen's first row, the default.
	StatusTop StatusPosition = "top"
	// StatusBottom is the screen's last row, under the input's lower
	// bar, and the conversation starts on the first row. The notices (a
	// read-only view's banner, a stopped feed, what the last client
	// action did) take a row of their own just over the line, while
	// there are any, so the conversation does not move as they come and
	// go.
	StatusBottom StatusPosition = "bottom"
)

// StatusStyle is how the status line is drawn.
type StatusStyle string

// The status line's styles.
const (
	// StatusPlain is one reversed line with " | " between the segments,
	// the default.
	StatusPlain StatusStyle = "plain"
	// StatusPowerline draws each segment as a block in its color, with
	// a powerline separator glyph (U+E0B0, which needs a font that has
	// it) between the blocks.
	StatusPowerline StatusStyle = "powerline"
)

// Segment is a host segment's value as the line is drawn: its text, ""
// to hide it along with its separator, and its color, "" for the one
// [StatusLine.Colors] gives it.
//
// A color is what lipgloss.Color takes: an ANSI color by number ("1"
// red, "2" green, "3" yellow, "0" to "15" the basic colors, up to
// "255"), or "#rrggbb". On the plain line it colors the segment's text,
// which the reversed line shows as its block; on the powerline line it
// is the block's, and the text is drawn light on a dark block and dark
// on a light one.
type Segment struct {
	Text  string
	Color string
}

// SegmentColor is a segment's color, and for a segment with a number
// the colors its value takes past thresholds.
type SegmentColor struct {
	Color string
	// Thresholds color a numeric built-in segment by its value: the
	// highest threshold it reaches. Only the segments with a number take
	// them: context (percent of the window), tokens (in and out
	// summed), cost (US dollars), time (seconds), turn and retry.
	Thresholds []Threshold
}

// Threshold is a color a numeric segment takes at a value of At or
// more.
type Threshold struct {
	At    float64
	Color string
}

// StatusLine is the status line's make-up. Its zero value is the line
// without [WithStatus]: the default segments, plain, on top.
type StatusLine struct {
	// Position is where the line sits; "" is [StatusTop].
	Position StatusPosition
	// Style is how it is drawn; "" is [StatusPlain].
	Style StatusStyle
	// Segments are the names shown, in order. A built-in
	// ([BuiltinSegments]) is derived from the record and the events:
	//
	//   - time: the session's time working, "time 4m05s"
	//   - tokens: its token use, every model call on the line summed with
	//     those of the sessions it controls (its sub-agents, forks and
	//     peers, and theirs),
	//     sent up and received down, "1.3M↑ / 534k↓"; once the provider
	//     served any input from its cache, the new and the cached input
	//     apart (cache writes are new), "14.0k↑ 398k⚡ / 9.1k↓"
	//   - cost: the cost of the same calls in dollars and cents, "$0.40", or the models [WithCost] has no
	//     price for (on the plain line, joined to tokens right before it
	//     with ", "); on a line too wide, the tokens go before the cost,
	//     wherever each is drawn
	//   - model: the model's name alone, "X": [StatusLine.Model]'s when it
	//     names one, with the record's beside it while they differ,
	//     "B (record: A until the next run)"
	//   - context: how full the context was at the last model call, of
	//     the window [StatusLine.Window] gives, then that call's new and
	//     cached input, "ctx 41% 12.0k↑ 398k⚡" ("ctx 41% 410k↑" when none
	//     was cached, no share when the window is not known), "-- ctx"
	//     before a call; green, yellow from 50% and red from 80% unless its
	//     color is configured
	//   - cache: the provider's prompt cache, by the time
	//     [StatusLine.CacheTTL] gives since the last model response:
	//     "cache warm" while a run goes, then the time left, "cache
	//     4m12s", yellow in its last minute, and "cache cold" (dim) once
	//     it expired, when the next prompt resends the whole context; its
	//     number is the seconds left. It says the cache's state only; the
	//     cached and new input is the tokens' and the context's. Hidden without a
	//     TTL, or while no response on the line reported caching
	//   - retry, turn: the attempt being retried, the turn of the run
	//   - session: the session's ID, cut to 12 characters
	//   - verified: "unverified" for a record that is not the agent's own
	//   - stopped: what stopped the last run
	//
	// Any other name is one of Host's. Nil is [DefaultStatusSegments].
	// A segment with nothing to say is left out, separator and all. Run
	// refuses a name that is neither.
	Segments []string
	// Host are the host's segments by name: its executor, its mode, its
	// git branch. Each is called as the line is drawn, on the program's
	// goroutine, and must return promptly and be safe to call while the
	// host changes what it returns. A name may not be a built-in's.
	Host map[string]func() Segment
	// Colors are the segments' colors, by name. A host segment's own
	// color comes first. Run refuses a name that is neither a built-in
	// nor one of Host's. A color string is not checked: lipgloss draws
	// one it cannot read as no color.
	Colors map[string]SegmentColor
	// Window is the context window of a model, in tokens, 0 when the
	// host does not know it, for the context segment; nil knows none,
	// and the segment shows the tokens alone. The segment asks it for
	// the model the requests carry, Model's when it names one, else the
	// record's. Between a switch and the next run the last call was
	// made under the record's model and is measured against the window
	// of the host's, the one the next request goes to.
	Window func(model string) int
	// Model is the model the host runs next, "" when it does not say.
	// The record names a run's model only once the run has started, so
	// after a relaunch or a switch the record's is the last run's; the
	// model segment names the host's, and the record's beside it until
	// they agree. It must return the name the requests carry (the
	// configured name agentturn records as the turn's model, not the
	// provider's echo of it), or the two never agree and the record's
	// stays beside it. It is called as Host's segments are.
	Model func() string
	// CacheTTL is how long the provider keeps a model's prompt cache
	// after the last request that read or wrote it (Anthropic's five
	// minutes, or an hour when the host asks for it), 0 when the host
	// does not know; nil knows none. The cache segment counts it down
	// from the last model response, and when it runs out while the
	// client is idle the status line notes it once, since the next prompt
	// then pays for the whole context again. It is asked for the model
	// the context segment's window is, and called as Host's segments are.
	CacheTTL func(model string) time.Duration
	// CacheBell rings the terminal's bell as well when the cache expires
	// while the client is idle, for a person who is not looking.
	CacheBell bool
	// CacheExpired is called once each time the cache expires while the
	// client is idle, exactly when the status line notes it, so the host
	// can tell a person who is not looking in a way of its own (a
	// multiplexer's notification, say). It is called on a goroutine of
	// the program's commands, never the program's own, and should return
	// promptly; nil calls nothing.
	CacheExpired func()
	// Updates redraws the line each time a value is received: the host
	// sends one after a host segment's value (or Model's) changes. Run
	// reads it until the program ends; a send that would block can be
	// dropped when one is already waiting (a channel with a buffer of
	// one, sent to without blocking), since one redraw reads every
	// segment.
	Updates <-chan struct{}
}

// BuiltinSegments are the names of the segments the client derives from
// the record and the events, as [StatusLine.Segments] lists them.
func BuiltinSegments() []string { return tui.BuiltinSegments() }

// DefaultStatusSegments are the segments of the line without
// [WithStatus], in its order: time, tokens, cost, model, cache, retry,
// turn, session, verified, stopped. The cache segment hides itself
// without [StatusLine.CacheTTL].
func DefaultStatusSegments() []string { return tui.DefaultSegments() }

// WithStatus makes up the status line: where it sits, how it is drawn,
// which segments it shows and in what colors, the host's own segments,
// and what the context and model segments read from the host. Without
// it the line is the default segments, plain, on top. Run refuses a
// make-up it cannot draw.
func WithStatus(s StatusLine) Option {
	return func(c *config) { c.status, c.statusSet = s, true }
}

// statusConfig is s as the program takes it, or why it cannot be drawn.
func statusConfig(s StatusLine) (tui.StatusConfig, error) {
	c := tui.StatusConfig{
		Segments:  s.Segments,
		Host:      map[string]func() tui.Segment{},
		Colors:    map[string]tui.Colors{},
		Window:    s.Window,
		Model:     s.Model,
		CacheTTL:  s.CacheTTL,
		CacheBell: s.CacheBell,

		CacheExpired: s.CacheExpired,
	}
	switch s.Position {
	case "", StatusTop:
	case StatusBottom:
		c.Bottom = true
	default:
		return c, fmt.Errorf("console: status line position %q is not top or bottom", s.Position)
	}
	switch s.Style {
	case "", StatusPlain:
	case StatusPowerline:
		c.Powerline = true
	default:
		return c, fmt.Errorf("console: status line style %q is not plain or powerline", s.Style)
	}
	for name, fn := range s.Host {
		if fn == nil {
			return c, fmt.Errorf("console: host segment %q has no function", name)
		}
		c.Host[name] = func() tui.Segment { return tui.Segment(fn()) }
	}
	for name, col := range s.Colors {
		ts := make([]tui.Threshold, len(col.Thresholds))
		for i, t := range col.Thresholds {
			ts[i] = tui.Threshold(t)
		}
		c.Colors[name] = tui.Colors{Color: col.Color, Thresholds: ts}
	}
	if err := c.Check(); err != nil {
		return c, fmt.Errorf("console: %w", err)
	}
	return c, nil
}
