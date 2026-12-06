package console_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/console"
	"github.com/ChristopherDavenport/agentconsole/internal/scripted"
)

// hostSegs are host segments whose values a test sets, as a host's
// state would change under them.
type hostSegs struct {
	mu   sync.Mutex
	vals map[string]console.Segment
}

func (h *hostSegs) set(name, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.vals[name] = console.Segment{Text: text}
}

func (h *hostSegs) segments(names ...string) map[string]func() console.Segment {
	out := map[string]func() console.Segment{}
	for _, n := range names {
		out[n] = func() console.Segment {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.vals[n]
		}
	}
	return out
}

// rows are the screen's rows.
func (r *rig) rows() []string { return strings.Split(r.out.Screen(), "\n") }

// TestTheStatusLineSitsWhereItIsPut: on top, the line is the screen's
// first row; at the bottom, its last, under the input's lower bar, and
// the top row goes to the conversation.
func TestTheStatusLineSitsWhereItIsPut(t *testing.T) {
	for _, pos := range []console.StatusPosition{console.StatusTop, console.StatusBottom} {
		t.Run(string(pos), func(t *testing.T) {
			h := &hostSegs{vals: map[string]console.Segment{"where": {Text: "HOST SEGMENT"}}}
			r := start(t, scripted.New(scripted.Say("pong")), console.WithStatus(console.StatusLine{
				Position: pos,
				Segments: []string{"where", "verified"},
				Host:     h.segments("where"),
			}))
			r.waitScreen("HOST SEGMENT")
			rows := r.rows()
			for len(rows) > 1 && strings.TrimSpace(rows[len(rows)-1]) == "" {
				rows = rows[:len(rows)-1]
			}
			first, last := rows[0], rows[len(rows)-1]
			on, off := first, last
			if pos == console.StatusBottom {
				on, off = last, first
			}
			if !strings.Contains(on, "HOST SEGMENT") || strings.Contains(off, "HOST SEGMENT") {
				t.Fatalf("the line is not on the %s row:\n%s", pos, r.out.Screen())
			}
			if pos == console.StatusBottom && !strings.Contains(rows[len(rows)-2], "───") {
				t.Errorf("the line is not under the input's lower bar:\n%s", r.out.Screen())
			}
		})
	}
}

// TestAHostSegmentRedrawsWithoutAKey: a host segment's change sent on
// Updates is drawn with no key pressed, its order is the option's, and
// a segment whose text is "" leaves with its separator.
func TestAHostSegmentRedrawsWithoutAKey(t *testing.T) {
	h := &hostSegs{vals: map[string]console.Segment{"a": {Text: "alpha"}, "b": {Text: "beta"}, "c": {Text: "gamma"}}}
	updates := make(chan struct{}, 1)
	r := start(t, scripted.New(scripted.Say("pong")), console.WithStatus(console.StatusLine{
		Segments: []string{"c", "a", "b"},
		Host:     h.segments("a", "b", "c"),
		Updates:  updates,
	}))
	r.waitScreen("gamma | alpha | beta")
	h.set("a", "")
	updates <- struct{}{}
	r.waitScreen("gamma | beta")
	h.set("b", "BETA NOW")
	updates <- struct{}{}
	r.waitScreen("gamma | BETA NOW")
}

// TestAStatusLineItCannotDrawIsRefusedAtRun: a segment that is neither
// built in nor the host's, an unknown position or style, or a color for
// a segment that is neither, refuses Run before the program starts.
func TestAStatusLineItCannotDrawIsRefusedAtRun(t *testing.T) {
	for name, s := range map[string]console.StatusLine{
		"unknown segment": {Segments: []string{"model", "weather"}},
		"position":        {Position: "middle"},
		"style":           {Style: "fancy"},
		"host built-in":   {Host: map[string]func() console.Segment{"model": func() console.Segment { return console.Segment{} }}},
		"thresholds":      {Segments: []string{"session"}, Colors: map[string]console.SegmentColor{"session": {Thresholds: []console.Threshold{{At: 1, Color: "1"}}}}},
		"color unknown":   {Colors: map[string]console.SegmentColor{"contxt": {Color: "1"}}},
	} {
		err := console.Run(context.Background(), nil, nil, nil, console.WithStatus(s))
		if err == nil {
			t.Errorf("%s: Run took %+v", name, s)
		}
	}
}

// TestTheCacheCountsDownFromTheLastResponse: with the host's TTL, a
// response that read the cache starts the cache segment's countdown once
// the run ends, on the default line; the host is asked for the model the
// requests carry.
func TestTheCacheCountsDownFromTheLastResponse(t *testing.T) {
	var asked sync.Map
	cachedSay := func(_ context.Context, em *openresponses.Emitter) error {
		// Cache writes, not reads: they mark the cache used without a
		// cached split, which would push the cache segment off the
		// rig's 80 columns.
		written := openresponses.Usage{InputTokens: 1000, OutputTokens: 5, TotalTokens: 1005}
		written.InputTokensDetails.Extra = map[string]any{openresponses.MemberCacheWriteTokens: 900}
		em.Response().Usage = &written
		w, err := em.Message(openresponses.PhaseFinalAnswer)
		if err != nil {
			return err
		}
		if err := w.Text("pong"); err != nil {
			return err
		}
		return w.Close()
	}
	r := start(t, scripted.New(cachedSay), console.WithStatus(console.StatusLine{
		CacheTTL: func(model string) time.Duration { asked.Store(model, true); return time.Hour },
	}))
	r.type_("ping\r")
	r.waitScreen("pong")
	r.waitScreen("cache 59m")
	if _, ok := asked.Load("scripted"); !ok {
		t.Error("the TTL was not asked for the requests' model")
	}
}
