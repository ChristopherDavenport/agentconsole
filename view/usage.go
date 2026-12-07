package view

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/incomplete"
)

// Calls are the model calls on a path that report their usage, in order,
// each with the model it was made under: the responses and the folds,
// failed or not. A price is taken per call ([Price]), since a provider
// may price a request by its own size.
func Calls(path []agentsession.Entry) []ModelCall {
	var calls []ModelCall
	model := ""
	for _, e := range path {
		var u *openresponses.Usage
		m := model
		switch v := e.(type) {
		case *agentsession.ConfigEntry:
			if v.Replace {
				model = ""
			}
			if v.Model != "" {
				model = v.Model
			}
			continue
		case *agentsession.ResponseEntry:
			u = v.Usage
			if v.Model != "" {
				m = v.Model
			}
		case *agentsession.CompactionEntry:
			model = v.Config.Model
			u, m = v.Usage, v.Config.Model
		case *agentsession.BranchSummaryEntry:
			u = v.Usage
		case *agentsession.CustomEntry:
			if v.NS != session.FailedFoldNS {
				continue
			}
			var f session.FailedFold
			if json.Unmarshal(v.Data, &f) != nil {
				continue
			}
			u = f.Usage
			if f.Model != "" {
				m = f.Model
			}
		default:
			continue
		}
		if u == nil {
			continue
		}
		calls = append(calls, ModelCall{Model: m, Usage: *u})
	}
	return calls
}

// Usage sums the token usage of every model call on a path ([Calls]),
// split by the model each call was made under.
func Usage(path []agentsession.Entry) (openresponses.Usage, map[string]openresponses.Usage) {
	return Sum(Calls(path))
}

// Sum adds up the calls' token usage, in all and by model.
func Sum(calls []ModelCall) (openresponses.Usage, map[string]openresponses.Usage) {
	var total openresponses.Usage
	byModel := map[string]openresponses.Usage{}
	for _, c := range calls {
		add(&total, c.Usage)
		b := byModel[c.Model]
		add(&b, c.Usage)
		byModel[c.Model] = b
	}
	return total, byModel
}

func add(to *openresponses.Usage, u openresponses.Usage) {
	to.InputTokens += u.InputTokens
	to.OutputTokens += u.OutputTokens
	to.TotalTokens += u.TotalTokens
	to.InputTokensDetails.CachedTokens += u.InputTokensDetails.CachedTokens
	to.OutputTokensDetails.ReasoningTokens += u.OutputTokensDetails.ReasoningTokens
}

// Run is a run on a line, by the record: when its start entry and its
// end entry were written, and the token use of its model calls so far.
// A client shows it as the current turn's figures.
type Run struct {
	ID      string
	Started time.Time
	// Ended is zero while the line holds no end entry for the run.
	Ended time.Time
	Usage openresponses.Usage
	// Cause is what stopped the run, by its end entry: the cause an end
	// written stopped names in its ref, or one written aborted after
	// its last response ended incomplete (agentturn v0.0.40: the
	// provider's content filter, the output limit, or a stop after a
	// response the limit cut; ref "incomplete" reads as
	// max_output_tokens). It is "" with no end entry and for any other
	// end, a guard's stop included.
	Cause agentturn.StopCause
	// Incomplete is the incomplete details of the run's last response
	// when it ended incomplete and the run's end entry names a stop
	// cause (Cause), extension members such as
	// anthropic.refusal_category in Extra, and nil otherwise, an abort
	// or a failure after a cut response's calls included: the record's
	// [agentturn.RunEnd.Incomplete].
	Incomplete *openresponses.IncompleteDetails
}

// recordedCause is the stop cause a run's end entry names, as agentturn
// reads it back: a stopped end's ref, before any ":", and an aborted
// end's when it names a stop cause other than a guard's, which is
// written with its error.
func recordedCause(end *agentsession.RunEntry) agentturn.StopCause {
	cause, _, _ := strings.Cut(end.Ref, ":")
	switch end.Reason {
	case agentsession.ReasonStopped:
		return agentturn.StopCause(cause)
	case agentsession.ReasonAborted:
		switch c := agentturn.StopCause(cause); c {
		case agentturn.StopMaxTurns, agentturn.StopHook, agentturn.StopTerminate, agentturn.StopPartialTerminate,
			agentturn.StopRefused, agentturn.StopContentFilter, agentturn.StopMaxOutputTokens:
			return c
		case "incomplete":
			return agentturn.StopMaxOutputTokens
		}
	}
	return ""
}

// lastRun is the last run whose start entry is on path, zero when there
// is none. Its usage is the model calls' after the start entry, counted
// as [Usage] counts them.
func lastRun(path []agentsession.Entry) Run {
	for i := len(path) - 1; i >= 0; i-- {
		start, ok := path[i].(*agentsession.RunEntry)
		if !ok || !start.IsStart() {
			continue
		}
		r := Run{ID: start.RunID, Started: start.Timestamp}
		r.Usage, _ = Usage(path[i+1:])
		var last *agentsession.ResponseEntry
		for _, e := range path[i+1:] {
			switch x := e.(type) {
			case *agentsession.ResponseEntry:
				last = x
			case *agentsession.RunEntry:
				if x.IsEnd() && x.RunID == start.RunID {
					r.Ended, r.Cause = x.Timestamp, recordedCause(x)
					// A cut response whose calls ran before an abort or
					// a failure ended the run is no answer that was cut.
					if last != nil && r.Cause != "" {
						r.Incomplete = incomplete.Copy(last.Incomplete)
					}
					return r
				}
			}
		}
		return r
	}
	return Run{}
}

// worked sums how long the runs on path took, each from its start entry
// to its end entry. A run with no end on the path (the one going, or one
// whose process died) adds nothing.
func worked(path []agentsession.Entry) time.Duration {
	var total time.Duration
	started := map[string]time.Time{}
	for _, e := range path {
		r, ok := e.(*agentsession.RunEntry)
		switch {
		case !ok:
		case r.IsStart():
			started[r.RunID] = r.Timestamp
		case r.IsEnd():
			if t, ok := started[r.RunID]; ok && !t.IsZero() && !r.Timestamp.IsZero() {
				total += max(r.Timestamp.Sub(t), 0)
				delete(started, r.RunID)
			}
		}
	}
	return total
}

type PriceSummary struct {
	// Total is the line's cost in US dollars, valid when Priced is true.
	Total float64
	// Priced says every model with usage on the line was priced.
	Priced bool
	// Unpriced lists the models the cost source has no price for, sorted.
	Unpriced []string
}

// Price prices the calls under cost, each on its own: a provider may
// price a request by its size (a higher rate past a prompt length), so a
// sum of calls is not priced as one. A nil cost leaves the line unpriced
// and unnamed.
func Price(calls []ModelCall, cost client.Cost) PriceSummary {
	if cost == nil {
		return PriceSummary{}
	}
	p := PriceSummary{Priced: true}
	unpriced := map[string]bool{}
	for _, c := range calls {
		usd, priced := cost(c.Model, c.Usage)
		if !priced {
			p.Priced = false
			unpriced[labelModel(c.Model)] = true
			continue
		}
		p.Total += usd
	}
	if !p.Priced {
		p.Total = 0
		for m := range unpriced {
			p.Unpriced = append(p.Unpriced, m)
		}
		sort.Strings(p.Unpriced)
	}
	return p
}

func labelModel(m string) string {
	if m == "" {
		return "(unknown)"
	}
	return m
}

// ModelCall is a model call on a line, by the record: the model it was
// made under and its token usage. A client reads the context's size off
// the last one, whose input tokens are how much the model was sent.
type ModelCall struct {
	Model string
	Usage openresponses.Usage
}

// lastCall is the last response on path that reports its usage, with
// the model it was made under: the response's own, or the config's in
// force there. A compaction or a branch summary after it replaces the
// context, whose size is then unknown until the next call: zero.
func lastCall(path []agentsession.Entry) ModelCall {
	var last ModelCall
	model := ""
	for _, e := range path {
		switch v := e.(type) {
		case *agentsession.ConfigEntry:
			if v.Replace {
				model = ""
			}
			if v.Model != "" {
				model = v.Model
			}
		case *agentsession.CompactionEntry:
			model = v.Config.Model
			last = ModelCall{}
		case *agentsession.BranchSummaryEntry:
			last = ModelCall{}
		case *agentsession.ResponseEntry:
			if v.Usage == nil {
				continue
			}
			last = ModelCall{Model: model, Usage: *v.Usage}
			if v.Model != "" {
				last.Model = v.Model
			}
		}
	}
	return last
}

// Cache is what the record says of a provider's prompt cache on a line:
// when it was last refreshed, and whether the provider caches at all. A
// provider that caches a prompt keeps it for a while after the last
// request that read or wrote it, so a client that knows that while
// (Anthropic's five minutes, or an hour) can tell when the next prompt
// resends the whole context.
type Cache struct {
	// Refreshed is when the line's last model request was sent, zero
	// before one: a provider's cache window runs from when it processed
	// the request, not from when the response ended. The record holds the
	// start as the response entry's timestamp less its latency_ms, which
	// agentturn measures from the request's (last attempt's) start to the
	// entry's write; a response with no latency is taken at its
	// timestamp. A response that reports no cache figures counts too,
	// since a provider may cache and not say.
	Refreshed time.Time
	// Used says a response on the line reported cached input tokens or
	// tokens written to the cache: caching happened. Without it a client
	// says nothing of a cache.
	Used bool
}

// cacheOf is the prompt cache's state on path, by its responses.
func cacheOf(path []agentsession.Entry) Cache {
	var c Cache
	for _, e := range path {
		r, ok := e.(*agentsession.ResponseEntry)
		if !ok {
			continue
		}
		c.Refreshed = requestStart(r)
		if u := r.Usage; u != nil {
			written, _ := u.InputTokensDetails.CacheWriteTokens()
			if u.InputTokensDetails.CachedTokens > 0 || written > 0 {
				c.Used = true
			}
		}
	}
	return c
}

// requestStart is when the request a response entry answers was sent:
// its timestamp, the response's write, less its latency when the record
// holds one. Zero for a response with no timestamp.
func requestStart(r *agentsession.ResponseEntry) time.Time {
	if r.Timestamp.IsZero() || r.LatencyMS <= 0 {
		return r.Timestamp
	}
	return r.Timestamp.Add(-time.Duration(r.LatencyMS) * time.Millisecond)
}
