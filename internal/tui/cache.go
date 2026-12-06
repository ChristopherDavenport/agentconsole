package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// cacheState is how the provider's prompt cache stands, for the cache
// segment.
type cacheState int

const (
	// cacheHidden: no TTL is known for the model, or no response on the
	// line reported caching.
	cacheHidden cacheState = iota
	// cacheWarm: a run goes, and its requests keep the cache.
	cacheWarm
	// cacheLeft: idle, with time left before the cache expires.
	cacheLeft
	// cacheCold: idle, and the cache has expired; the next prompt resends
	// the whole context.
	cacheCold
)

// cacheReading is the cache segment's state at one moment: left is the
// time before it expires and refreshed when it was last refreshed, both
// set while idle; split is the last request's input split, set only
// while idle with time left, since a cold cache's next request is all
// new and a warm one has no request to split.
type cacheReading struct {
	state     cacheState
	left      time.Duration
	refreshed time.Time
	split     string
}

// cacheClock is what the model keeps for the cache segment: whether its
// ticks are coming, the refresh whose expiry it noted, and the note it
// showed for it.
type cacheClock struct {
	ticking bool
	noted   time.Time
	note    string
}

// cacheTickMsg redraws the cache's countdown, and notes its expiry.
type cacheTickMsg struct{}

// text is the segment's text, and its seconds left for the thresholds:
// "cache warm" while a run goes, "cache 4m12s · 41.0k cached, 7.2k new"
// idle, "cache cold" once it expired.
func (r cacheReading) text() (string, float64, bool) {
	switch r.state {
	case cacheWarm:
		return "cache warm", 0, false
	case cacheLeft:
		s := r.countdown()
		if r.split != "" {
			s += " · " + r.split
		}
		return s, r.seconds().Seconds(), true
	case cacheCold:
		return "cache cold", 0, true
	}
	return "", 0, false
}

// short is the segment's text with its split shed: "cache 4m12s", and ""
// when there is no split to shed.
func (r cacheReading) short() string {
	if r.state != cacheLeft || r.split == "" {
		return ""
	}
	return r.countdown()
}

// countdown is "cache 4m12s" for the time left while idle.
func (r cacheReading) countdown() string { return "cache " + elapsed(r.seconds()) }

// seconds is the time left, rounded up, so the countdown reads 0s only
// when it is cold.
func (r cacheReading) seconds() time.Duration {
	return (r.left + time.Second - 1).Truncate(time.Second)
}

// showsCache is whether the cache segment is on the line: without it
// nothing ticks and no expiry is noted.
func (c StatusConfig) showsCache() bool {
	if c.Segments == nil {
		return true
	}
	for _, name := range c.Segments {
		if name == "cache" {
			return true
		}
	}
	return false
}

// cacheBusy is whether a run's requests keep the cache now: a run goes
// and waits on no question to the person.
func (m *Model) cacheBusy() bool {
	if s := turnState(m.view, m.sent || m.moving, m.aborting); s != stateRunning && s != stateAborting {
		return false
	}
	for _, q := range m.view.Questions {
		if !m.replied[q.ID] {
			return false
		}
	}
	return true
}

// cacheNow reads the cache at m's clock. It counts from the start of the
// last request the record holds (Cache.Refreshed). While a run's end has
// not landed after that, the run may be settling: its last request may
// be in flight with its response not yet written, and the live end may
// beat the response's entry. Then the count starts from the run's start
// when that is later. Both are no later than the in-flight request's
// start (it is sent after the run started and after the last response
// was written), so the count does not start after the cache was written.
func (m *Model) cacheNow() cacheReading {
	c := m.status
	if c.CacheTTL == nil || !c.showsCache() || !m.view.Cache.Used {
		return cacheReading{state: cacheHidden}
	}
	ttl := c.CacheTTL(c.nextModel(m.view))
	if ttl <= 0 {
		return cacheReading{state: cacheHidden}
	}
	if m.cacheBusy() {
		return cacheReading{state: cacheWarm}
	}
	at := m.view.Cache.Refreshed
	if r := m.view.Run; r.ID != "" && r.Ended.IsZero() && r.Started.After(at) {
		at = r.Started
	}
	if at.IsZero() {
		return cacheReading{state: cacheHidden}
	}
	if left := at.Add(ttl).Sub(m.now()); left > 0 {
		return cacheReading{state: cacheLeft, left: left, refreshed: at, split: lastSplit(m.view.LastCall)}
	}
	return cacheReading{state: cacheCold, refreshed: at}
}

// lastSplit is the last request's input as the cache segment shows it,
// "41.0k cached, 7.2k new": the input the provider served from the cache
// and the rest. Cache writes are counted in input and are not cached, so
// they are new. "" when the last call read nothing from the cache (its
// whole input is new, as the segment's bare countdown already says) or
// reported no input.
func lastSplit(c view.ModelCall) string {
	in := c.Usage.InputTokens
	cached := min(max(c.Usage.InputTokensDetails.CachedTokens, 0), in)
	if in <= 0 || cached == 0 {
		return ""
	}
	return fmt.Sprintf("%s cached, %s new", compactTokens(cached), compactTokens(in-cached))
}

// cacheStep runs after every message: it marks a run going, takes the
// expiry's note away once the cache is warm again, and starts the
// countdown's ticks while the segment shows time left and they are not
// coming already. Cold, warm or hidden, nothing ticks, so an idle client
// does not redraw forever.
func (m *Model) cacheStep() tea.Cmd {
	if m.status.CacheTTL == nil || !m.status.showsCache() {
		return nil
	}
	if m.cacheBusy() {
		if m.cc.note != "" && m.note == m.cc.note {
			m.setNote("")
		}
		m.cc.note = ""
	}
	r := m.cacheNow()
	if m.cc.ticking || r.state != cacheLeft {
		return nil
	}
	m.cc.ticking = true
	// The next tick comes when the countdown's second changes, and the
	// last one as the cache expires.
	wait := r.left % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return cacheTickMsg{} })
}

// cacheTicked notes, once per refresh, that the cache expired while the
// client was idle: the next prompt resends the whole context, as many
// tokens as the last call's input when it is known. The bell rings with
// it when the host asked for it, and the host's CacheExpired is called,
// in a command, when it gave one.
func (m *Model) cacheTicked() tea.Cmd {
	m.cc.ticking = false
	r := m.cacheNow()
	if r.state != cacheCold || r.refreshed.Equal(m.cc.noted) {
		return nil
	}
	m.cc.noted = r.refreshed
	note := "prompt cache expired: the next prompt resends the whole context"
	if n := m.view.LastCall.Usage.InputTokens; n > 0 {
		note += fmt.Sprintf(" (≈%s tokens)", compactTokens(n))
	}
	m.cc.note = note
	m.setNote(note)
	var cmds []tea.Cmd
	if m.status.CacheBell {
		cmds = append(cmds, tea.Raw("\a"))
	}
	if f := m.status.CacheExpired; f != nil {
		cmds = append(cmds, func() tea.Msg { f(); return nil })
	}
	return tea.Batch(cmds...)
}
