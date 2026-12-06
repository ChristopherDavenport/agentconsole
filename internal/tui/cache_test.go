package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// cacheRig is a model with the cache segment alone, a five-minute TTL
// and a clock the test moves.
type cacheRig struct {
	t   *testing.T
	m   *Model
	now time.Time
}

func newCacheRig(t *testing.T, bell bool) *cacheRig {
	r := &cacheRig{t: t}
	r.m = &Model{
		width: 200,
		now:   func() time.Time { return r.now },
		status: StatusConfig{
			Segments:  []string{"cache"},
			CacheTTL:  func(string) time.Duration { return 5 * time.Minute },
			CacheBell: bell,
		},
	}
	return r
}

// feed sends the view the record and the events give, as the feed does.
func (r *cacheRig) feed(v view.Model) tea.Cmd {
	_, cmd := r.m.Update(ModelMsg{Model: v})
	return cmd
}

// tick delivers the countdown's tick.
func (r *cacheRig) tick() tea.Cmd {
	_, cmd := r.m.Update(cacheTickMsg{})
	return cmd
}

// segment is the cache segment's text and color, "" when it hides.
func (r *cacheRig) segment() (string, string) {
	ps := r.m.status.pieces(statusIn{v: r.m.view, cache: r.m.cacheNow()})
	if len(ps) == 0 {
		return "", ""
	}
	return ps[0].text, ps[0].color
}

func (r *cacheRig) want(text, color string) {
	r.t.Helper()
	if got, c := r.segment(); got != text || c != color {
		r.t.Errorf("at %v: segment %q in %q, want %q in %q", r.now.Format("15:04:05.000"), got, c, text, color)
	}
}

// cached is a view whose last response landed at at and reported a
// cache read, idle after its run ended.
func cached(at time.Time) view.Model {
	return view.Model{
		Cache:    view.Cache{Refreshed: at, Used: true},
		LastCall: view.ModelCall{Usage: openresponses.Usage{InputTokens: 41_000}},
		Run:      view.Run{ID: "r1", Started: at.Add(-time.Minute), Ended: at.Add(time.Second)},
		Turn:     view.Turn{RunID: "r1", State: view.Idle},
	}
}

// running is v with a run going.
func running(v view.Model) view.Model {
	v.Turn.State, v.Turn.RunID = view.Running, "r2"
	v.Run = view.Run{ID: "r2", Started: v.Cache.Refreshed}
	return v
}

// The cache counts down from the last response while idle, warns in its
// last minute, goes cold at its TTL and says so once; warm while a run
// goes. Its ticks come only while it shows time left.
func TestTheCacheCountsDownAndNotesItsExpiryOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	r.now = t0

	r.feed(running(cached(t0)))
	r.want("cache warm", "")
	if r.m.cc.ticking {
		t.Error("ticking while a run keeps the cache")
	}

	r.now = t0.Add(2 * time.Second)
	if cmd := r.feed(cached(t0)); cmd == nil || !r.m.cc.ticking {
		t.Fatal("the run ended and the countdown does not tick")
	}
	r.want("cache 4m58s", "")
	r.now = t0.Add(47*time.Second + 700*time.Millisecond)
	r.want("cache 4m13s", "")

	// A tick restarts the next; a message while one is coming does not.
	if r.tick() == nil || !r.m.cc.ticking {
		t.Error("a tick with time left did not ask for the next")
	}
	if _, cmd := r.m.Update(StatusMsg{}); cmd != nil {
		t.Error("a second chain of ticks started")
	}

	r.now = t0.Add(3*time.Minute + 59*time.Second)
	r.want("cache 1m01s", "")
	r.now = t0.Add(4 * time.Minute)
	r.want("cache 1m00s", "3")
	r.now = t0.Add(4*time.Minute + 50*time.Second)
	r.want("cache 10s", "3")
	if r.m.note != "" {
		t.Errorf("a note before the expiry: %q", r.m.note)
	}

	r.now = t0.Add(5 * time.Minute)
	if cmd := r.tick(); cmd != nil {
		t.Error("the cold cache still ticks, or rang the bell unasked")
	}
	r.want("cache cold", "8")
	want := "prompt cache expired: the next prompt resends the whole context (≈41.0k tokens)"
	if r.m.note != want || r.m.cc.ticking {
		t.Errorf("at the expiry: note %q, ticking %v; want %q and no ticks", r.m.note, r.m.cc.ticking, want)
	}
	// Once: a late tick, a redraw or a new view of the same line say it
	// no more.
	r.m.note = "something since"
	r.tick()
	r.m.Update(StatusMsg{})
	r.feed(cached(t0))
	if r.m.note != "something since" || r.m.cc.ticking {
		t.Errorf("noted again: %q, ticking %v", r.m.note, r.m.cc.ticking)
	}

	// The next run warms it and takes the note away; its end counts down
	// from its own response.
	r.m.note = want
	r.now = t0.Add(10 * time.Minute)
	r.feed(running(cached(t0)))
	r.want("cache warm", "")
	if r.m.note != "" {
		t.Errorf("the note stays while the cache is warm: %q", r.m.note)
	}
	r.now = t0.Add(11 * time.Minute)
	r.feed(cached(t0.Add(11 * time.Minute)))
	r.want("cache 5m00s", "")
	if !r.m.cc.ticking {
		t.Error("the second countdown does not tick")
	}
}

// The cache says nothing without a TTL or before a response reported
// caching, and a session opened after its cache expired is cold with no
// note and no ticks.
func TestTheCacheHidesOrStartsColdQuietly(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	r.now = t0.Add(time.Hour)

	never := cached(t0)
	never.Cache.Used = false
	if r.feed(never); r.m.cc.ticking {
		t.Error("ticking for a session that never cached")
	}
	r.want("", "")

	r.m.status.CacheTTL = func(string) time.Duration { return 0 }
	r.feed(cached(t0))
	r.want("", "")

	r.m.status.CacheTTL = func(string) time.Duration { return 5 * time.Minute }
	r.m.status.Segments = []string{"time"}
	r.now = t0.Add(time.Minute)
	if r.feed(cached(t0)); r.m.cc.ticking {
		t.Error("ticking for a line without the cache segment")
	}
	r.m.status.Segments = []string{"cache"}
	r.now = t0.Add(time.Hour)
	if r.feed(cached(t0)); r.m.cc.ticking || r.m.note != "" {
		t.Errorf("resumed cold: ticking %v, note %q", r.m.cc.ticking, r.m.note)
	}
	r.want("cache cold", "8")
}

// While the run's end has not landed, the cache counts from the later of
// the last request the record holds and the run's start: the response
// that ended the run may land after the live end, and its request is no
// earlier than the run's start. It never counts from the moment the
// client saw the run going, which is later than the request was sent.
func TestTheCacheSettlesFromTheRunsStart(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	r.now = t0.Add(10 * time.Minute)
	started := running(cached(t0))
	started.Run.Started = t0.Add(10 * time.Minute)
	r.feed(started)

	settling := started
	settling.Turn.State = view.Idle
	r.now = t0.Add(10*time.Minute + time.Second)
	r.feed(settling)
	r.want("cache 4m59s", "")
	if r.tick(); r.m.note != "" {
		t.Errorf("noted while the run settles: %q", r.m.note)
	}
}

// The view's refresh is the last request's start, which is the response's
// timestamp less its latency. With that refresh and a five-minute TTL,
// the countdown reads 3m30s at the response's timestamp, after a 90s
// request.
func TestTheCacheCountsFromTheRequestNotTheResponse(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	end := t0.Add(90 * time.Second)
	r := newCacheRig(t, false)
	r.now = end
	v := cached(t0)
	v.Cache.Refreshed = t0
	v.Run = view.Run{}
	v.Turn = view.Turn{}
	r.feed(v)
	r.want("cache 3m30s", "")
}

// A question to the person stops the run's requests: the cache counts
// down while it waits.
func TestTheCacheCountsDownWhileAQuestionWaits(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	r.now = t0.Add(time.Minute)
	v := running(cached(t0))
	v.Questions = append(v.Questions, agentturn.Question{ID: "q1", RunID: "r2"})
	r.feed(v)
	r.want("cache 4m00s", "")
}

// Idle with time left, the cache segment shows the last request's input
// split: the cached tokens and the rest, cache writes among the rest,
// since they are input the cache did not serve. Warm there is no request
// to split, and cold the next request is all new, so neither shows one;
// a request that read nothing from the cache shows no split either.
func TestTheCacheSplitsTheLastRequestsInput(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	r.now = t0.Add(2 * time.Minute)
	written := openresponses.Usage{InputTokens: 48_200}
	written.InputTokensDetails.CachedTokens = 41_000
	written.InputTokensDetails.Extra = map[string]any{openresponses.MemberCacheWriteTokens: 5_000}
	v := cached(t0)
	v.LastCall = view.ModelCall{Usage: written}
	r.feed(v)
	r.want("cache 3m00s · 41.0k cached, 7.2k new", "")

	r.feed(running(v))
	r.want("cache warm", "")

	r.now = t0.Add(5 * time.Minute)
	r.feed(v)
	r.want("cache cold", "8")

	r.now = t0.Add(2 * time.Minute)
	unread := v
	unread.LastCall = view.ModelCall{Usage: openresponses.Usage{InputTokens: 48_200}}
	r.feed(unread)
	r.want("cache 3m00s", "")
}

// The bell rings with the note when the host asks for it.
func TestTheCacheRingsTheBellWhenAsked(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, true)
	r.now = t0.Add(time.Second)
	r.feed(cached(t0))
	r.now = t0.Add(5 * time.Minute)
	cmd := r.tick()
	if cmd == nil {
		t.Fatal("no bell")
	}
	if raw, ok := cmd().(tea.RawMsg); !ok || raw.Msg != "\a" {
		t.Errorf("the bell is %#v", cmd())
	}
	if cmd := r.tick(); cmd != nil {
		t.Error("the bell rang twice")
	}
}

// runCmd runs cmd and the commands of the batches it returns, and
// returns the messages they give that are not batches.
func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, runCmd(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

// The host's CacheExpired is called once, as the expiry is noted, and
// not before.
func TestTheCacheCallsTheHostOnceAtItsExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	r := newCacheRig(t, false)
	calls := 0
	r.m.status.CacheExpired = func() { calls++ }
	r.now = t0.Add(time.Second)
	runCmd(r.feed(cached(t0)))
	r.now = t0.Add(4 * time.Minute)
	runCmd(r.tick())
	if calls != 0 {
		t.Fatalf("called %d times before the expiry", calls)
	}
	r.now = t0.Add(5 * time.Minute)
	runCmd(r.tick())
	if calls != 1 {
		t.Fatalf("called %d times at the expiry, want 1", calls)
	}
	if !strings.Contains(r.m.note, "prompt cache expired") {
		t.Errorf("the note is %q", r.m.note)
	}
	r.now = t0.Add(6 * time.Minute)
	runCmd(r.tick())
	runCmd(r.feed(cached(t0)))
	if calls != 1 {
		t.Errorf("called %d times, want once", calls)
	}
}

// The cache segment sits in the default line and hides without a TTL.
func TestTheDefaultLineHasTheCache(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	m := &Model{view: cached(t0), width: 300, now: func() time.Time { return t0.Add(time.Minute) }}
	line := func() string { top, _ := m.statusRows(stateIdle, t0); return ansi.Strip(top) }
	if strings.Contains(line(), "cache") {
		t.Errorf("a cache without a TTL: %q", line())
	}
	m.status.CacheTTL = func(string) time.Duration { return time.Hour }
	if !strings.Contains(line(), "cache 59m00s") {
		t.Errorf("an hour's cache: %q", line())
	}
}
