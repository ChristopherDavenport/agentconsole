package view

import (
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

func TestLastRunIsTheLastStartAndWhatFollowsIt(t *testing.T) {
	t0 := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	at := func(s int) agentsession.EntryBase {
		return agentsession.EntryBase{Timestamp: t0.Add(time.Duration(s) * time.Second)}
	}
	usage := func(in, out int) *openresponses.Usage {
		return &openresponses.Usage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
	}
	path := []agentsession.Entry{
		&agentsession.RunEntry{EntryBase: at(0), RunID: "r1", Phase: agentsession.RunStart},
		&agentsession.ResponseEntry{EntryBase: at(1), ResponseID: "a", Usage: usage(100, 10)},
		&agentsession.RunEntry{EntryBase: at(2), RunID: "r1", Phase: agentsession.RunEnd},
		&agentsession.RunEntry{EntryBase: at(10), RunID: "r2", Phase: agentsession.RunStart},
		&agentsession.ResponseEntry{EntryBase: at(12), ResponseID: "b", Usage: usage(300, 20)},
		&agentsession.ResponseEntry{EntryBase: at(15), ResponseID: "c", Usage: usage(400, 30)},
	}
	if got := lastRun(nil); got.ID != "" || !got.Started.IsZero() || !got.Ended.IsZero() || got.Usage.TotalTokens != 0 {
		t.Errorf("no run on the line: %+v", got)
	}

	got := lastRun(path)
	if got.ID != "r2" || !got.Started.Equal(t0.Add(10*time.Second)) || !got.Ended.IsZero() {
		t.Errorf("the run going: %+v", got)
	}
	if got.Usage.InputTokens != 700 || got.Usage.OutputTokens != 50 {
		t.Errorf("the run going counts %d in, %d out, want 700 in, 50 out", got.Usage.InputTokens, got.Usage.OutputTokens)
	}

	path = append(path, &agentsession.RunEntry{EntryBase: at(19), RunID: "r2", Phase: agentsession.RunEnd})
	if got := lastRun(path); got.ID != "r2" || !got.Ended.Equal(t0.Add(19*time.Second)) || got.Usage.InputTokens != 700 {
		t.Errorf("the run ended: %+v", got)
	}
}

func TestWorkedSumsTheRunsThatEnded(t *testing.T) {
	t0 := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	run := func(id, phase string, s int) *agentsession.RunEntry {
		return &agentsession.RunEntry{EntryBase: agentsession.EntryBase{Timestamp: t0.Add(time.Duration(s) * time.Second)}, RunID: id, Phase: phase}
	}
	path := []agentsession.Entry{
		run("r1", agentsession.RunStart, 0), run("r1", agentsession.RunEnd, 2),
		// A run whose process died: no end, and nothing counted.
		run("r2", agentsession.RunStart, 10),
		run("r3", agentsession.RunStart, 100), run("r3", agentsession.RunEnd, 165),
		// The run going.
		run("r4", agentsession.RunStart, 200),
	}
	if got, want := worked(path), 67*time.Second; got != want {
		t.Errorf("worked %v, want %v", got, want)
	}
	if got := worked(nil); got != 0 {
		t.Errorf("no runs worked %v", got)
	}
}

func TestLastCallIsTheLastModelCallSinceACompaction(t *testing.T) {
	usage := func(in, out int) *openresponses.Usage {
		return &openresponses.Usage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
	}
	if got := lastCall(nil); got.Model != "" || got.Usage.InputTokens != 0 {
		t.Errorf("no call on the line: %+v", got)
	}
	path := []agentsession.Entry{
		&agentsession.ConfigEntry{Model: "a"},
		&agentsession.ResponseEntry{ResponseID: "1", Usage: usage(100, 10)},
		&agentsession.ResponseEntry{ResponseID: "2", Usage: usage(300, 20)},
		// A response with no usage says nothing of the context.
		&agentsession.ResponseEntry{ResponseID: "3"},
	}
	if got := lastCall(path); got.Model != "a" || got.Usage.InputTokens != 300 {
		t.Errorf("the last call: %+v, want model a, 300 in", got)
	}
	path = append(path, &agentsession.ResponseEntry{ResponseID: "4", Model: "b", Usage: usage(500, 5)})
	if got := lastCall(path); got.Model != "b" || got.Usage.InputTokens != 500 {
		t.Errorf("a call naming its model: %+v, want model b, 500 in", got)
	}
	// A compaction replaces the context: nothing is known of its size
	// until the next call.
	path = append(path, &agentsession.CompactionEntry{Config: agentsession.Settings{Model: "a"}, Usage: usage(900, 40)})
	if got := lastCall(path); got.Usage.InputTokens != 0 {
		t.Errorf("after a compaction: %+v, want no call", got)
	}
	path = append(path, &agentsession.ResponseEntry{ResponseID: "5", Usage: usage(60, 6)})
	if got := lastCall(path); got.Model != "a" || got.Usage.InputTokens != 60 {
		t.Errorf("the call after a compaction: %+v, want model a, 60 in", got)
	}
}

// TestACutResponseCountsOnlyUnderAStop (#54): the last response's
// incomplete details are the run's end only when the run ended stopped
// with a cause; a cut response whose calls ran before an abort or a
// failure ended the run gave no answer to call cut.
func TestACutResponseCountsOnlyUnderAStop(t *testing.T) {
	cut := &openresponses.IncompleteDetails{Reason: openresponses.IncompleteReasonMaxOutputTokens}
	path := func(reason, ref string) []agentsession.Entry {
		return []agentsession.Entry{
			agentsession.NewRunStart("r1", "", ""),
			&agentsession.ResponseEntry{ResponseID: "a", Incomplete: cut},
			agentsession.NewRunEnd("r1", reason, ref, nil),
		}
	}
	for _, tc := range []struct {
		name, reason, ref string
		cause             agentturn.StopCause
		details           bool
	}{
		{"cut answer", agentsession.ReasonAborted, "max_output_tokens", agentturn.StopMaxOutputTokens, true},
		{"hook after a cut", agentsession.ReasonAborted, "hook", agentturn.StopHook, true},
		{"aborted after its calls", agentsession.ReasonAborted, "", "", false},
		{"failed after its calls", agentsession.ReasonError, "boom", "", false},
	} {
		r := lastRun(path(tc.reason, tc.ref))
		if r.Cause != tc.cause || (r.Incomplete != nil) != tc.details {
			t.Errorf("%s: cause %q, incomplete %+v; want %q, details %v", tc.name, r.Cause, r.Incomplete, tc.cause, tc.details)
		}
	}
}

func TestCacheIsTheLastResponseAndWhetherAnyCached(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	at := func(s int) agentsession.EntryBase {
		return agentsession.EntryBase{Timestamp: t0.Add(time.Duration(s) * time.Second)}
	}
	if got := cacheOf(nil); got.Used || !got.Refreshed.IsZero() {
		t.Errorf("no response on the line: %+v", got)
	}
	path := []agentsession.Entry{
		&agentsession.ResponseEntry{EntryBase: at(1), ResponseID: "a", Usage: &openresponses.Usage{InputTokens: 100}},
	}
	if got := cacheOf(path); got.Used || !got.Refreshed.Equal(t0.Add(time.Second)) {
		t.Errorf("a response that cached nothing: %+v", got)
	}
	written := &openresponses.Usage{InputTokens: 100}
	written.InputTokensDetails.Extra = map[string]any{openresponses.MemberCacheWriteTokens: 90}
	path = append(path, &agentsession.ResponseEntry{EntryBase: at(5), ResponseID: "b", Usage: written})
	if got := cacheOf(path); !got.Used || !got.Refreshed.Equal(t0.Add(5*time.Second)) {
		t.Errorf("a cache write: %+v", got)
	}
	// A later response that reports no cache figures still refreshed it,
	// and the caching seen before stands.
	path = append(path,
		&agentsession.ResponseEntry{EntryBase: at(9), ResponseID: "c"},
		&agentsession.RunEntry{EntryBase: at(10), RunID: "r", Phase: agentsession.RunEnd})
	if got := cacheOf(path); !got.Used || !got.Refreshed.Equal(t0.Add(9*time.Second)) {
		t.Errorf("a response with no usage after: %+v", got)
	}
	read := []agentsession.Entry{&agentsession.ResponseEntry{EntryBase: at(2), ResponseID: "d",
		Usage: &openresponses.Usage{InputTokens: 100, InputTokensDetails: openresponses.InputTokensDetails{CachedTokens: 80}}}}
	if got := cacheOf(read); !got.Used {
		t.Errorf("a cache read: %+v", got)
	}
}

// The cache counts from the request's start: the response's timestamp,
// the write, less its latency_ms. A response with no latency, an older
// record's, counts from its timestamp.
func TestCacheIsTheRequestsStart(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	timed := []agentsession.Entry{&agentsession.ResponseEntry{
		EntryBase: agentsession.EntryBase{Timestamp: t0.Add(90 * time.Second)}, ResponseID: "a", LatencyMS: 90_000,
	}}
	if got := cacheOf(timed); !got.Refreshed.Equal(t0) {
		t.Errorf("a 90s request ending at 90s: refreshed %v, want the request's start %v", got.Refreshed, t0)
	}
	untimed := []agentsession.Entry{&agentsession.ResponseEntry{
		EntryBase: agentsession.EntryBase{Timestamp: t0.Add(90 * time.Second)}, ResponseID: "b",
	}}
	if got := cacheOf(untimed); !got.Refreshed.Equal(t0.Add(90 * time.Second)) {
		t.Errorf("no latency: refreshed %v, want the response's timestamp", got.Refreshed)
	}
}

// TestPriceTakesEachCallOnItsOwn: a provider may price a request by its
// size, so the line's cost is each call's priced alone, not the sum of
// the calls priced as one; a model with no price names the line unpriced
// once, whatever its calls.
func TestPriceTakesEachCallOnItsOwn(t *testing.T) {
	usage := func(in int) *openresponses.Usage {
		return &openresponses.Usage{InputTokens: in, TotalTokens: in}
	}
	// $1 per million up to 100k tokens of prompt, $5 per million past it.
	tiered := func(model string, u openresponses.Usage) (float64, bool) {
		if model != "small" {
			return 0, false
		}
		rate := 1.0
		if u.InputTokens > 100_000 {
			rate = 5
		}
		return float64(u.InputTokens) * rate / 1e6, true
	}
	path := []agentsession.Entry{
		&agentsession.ConfigEntry{Model: "small"},
		&agentsession.ResponseEntry{ResponseID: "1", Usage: usage(60_000)},
		&agentsession.ResponseEntry{ResponseID: "2", Usage: usage(60_000)},
		&agentsession.ResponseEntry{ResponseID: "3"}, // no usage, no call
		&agentsession.ResponseEntry{ResponseID: "4", Usage: usage(200_000)},
	}
	calls := Calls(path)
	if len(calls) != 3 || calls[2].Model != "small" {
		t.Fatalf("calls: %+v", calls)
	}
	// 2 x 60k at $1 and 200k at $5: $1.12, where the 320k summed would
	// be $1.60.
	if p := Price(calls, tiered); !p.Priced || p.Total < 1.1199 || p.Total > 1.1201 {
		t.Errorf("priced %+v, want $1.12", p)
	}
	if total, byModel := Sum(calls); total.InputTokens != 320_000 || byModel["small"].InputTokens != 320_000 {
		t.Errorf("sum %+v by model %+v", total, byModel)
	}
	path = append(path,
		&agentsession.ResponseEntry{ResponseID: "5", Model: "big", Usage: usage(10)},
		&agentsession.ResponseEntry{ResponseID: "6", Model: "big", Usage: usage(10)})
	if p := Price(Calls(path), tiered); p.Priced || len(p.Unpriced) != 1 || p.Unpriced[0] != "big" {
		t.Errorf("an unpriced model: %+v", p)
	}
	if p := Price(calls, nil); p.Priced || p.Unpriced != nil {
		t.Errorf("no cost: %+v", p)
	}
}
