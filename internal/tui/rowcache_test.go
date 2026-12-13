package tui

import (
	"reflect"
	"testing"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// rowCacheView is a conversation of four turns with a bash call in motion
// at its end, and a delivered result answering one of the turn-two calls.
func rowCacheView() view.Model {
	v := liveView(4)
	d := &view.Delivery{Kind: view.DeliverySubAgent, ID: "task-3", Name: "task", Outcome: "finished", Took: "3m", Payload: "# Answer\n\nthe findings\nmore"}
	v.Rows = append(v.Rows, resultRow("eres", "cb2_1", d, &agentsession.Trigger{Kind: "callee", Ref: "cb2_1"}, "the findings are in"))
	return v
}

// checkRowCache renders v with the cache rc and without one, and fails
// unless the two agree in content and spans.
func checkRowCache(t *testing.T, what string, v view.Model, o opts, flips map[string]opts, width int, sel string, md *markdown, rc *rowCache) string {
	t.Helper()
	ask := asksOf(v, nil)
	want, wantSpans := renderRows(v, o, flips, nil, width, sel, "", md, ask, outlineState{}, nil)
	got, gotSpans := renderRows(v, o, flips, nil, width, sel, "", md, ask, outlineState{}, rc)
	if got != want {
		t.Fatalf("%s: the cached layout differs from a fresh one:\ncached:\n%s\nfresh:\n%s", what, got, want)
	}
	if !reflect.DeepEqual(gotSpans, wantSpans) {
		t.Fatalf("%s: the cached spans %v differ from the fresh %v", what, gotSpans, wantSpans)
	}
	return got
}

func TestRowCacheRendersWhatAFreshLayoutDraws(t *testing.T) {
	v := rowCacheView()
	md := newMarkdown()
	rc := &rowCache{}

	// (a) The first layout: nothing is cached yet, and what is drawn is
	// what a fresh layout draws.
	checkRowCache(t, "first layout", v, opts{}, nil, 80, "", md, rc)
	settled := len(rc.cache)
	if settled == 0 {
		t.Fatal("the first layout cached no settled row")
	}
	for k := range rc.cache {
		if k.entry == "e_live" {
			t.Fatal("the call in motion was cached")
		}
	}

	// (b) The same inputs again: every settled row is served from the cache.
	hits := rc.hits
	drawn := checkRowCache(t, "same inputs", v, opts{}, nil, 80, "", md, rc)
	if got := rc.hits - hits; got != settled {
		t.Fatalf("the second layout hit %d of its %d settled rows", got, settled)
	}

	// (c) A settled call's output changes, with the same opts: its row and
	// the result linked to it must be drawn again, and the new output must
	// show.
	for i, r := range v.Rows {
		if r.Call != nil && r.Call.CallID == "cb2_1" {
			c := *r.Call
			c.Output = "changed output\nline two"
			v.Rows[i].Call = &c
		}
	}
	before := rc.hits
	got := checkRowCache(t, "changed output", v, opts{}, nil, 80, "", md, rc)
	if got == drawn {
		t.Fatal("the change to the output does not change the layout: the check proves nothing")
	}
	if rc.hits-before >= settled {
		t.Fatalf("the layout after a change hit %d of %d rows: the changed call's rows were not drawn again", rc.hits-before, settled)
	}

	// (d) A row's opts flipped: the row is drawn in its own opts, not the
	// block the other opts left.
	flips := map[string]opts{"e_b2_1": {output: true}}
	checkRowCache(t, "flipped row", v, opts{}, flips, 80, "", md, rc)
	checkRowCache(t, "flipped row, back", v, opts{output: true}, nil, 80, "", md, rc)

	// (e) Another width: the blocks are wrapped to the width they were drawn at.
	before = rc.hits
	checkRowCache(t, "width 60", v, opts{}, nil, 60, "", md, rc)
	if rc.hits != before {
		t.Fatalf("a new width hit %d cached blocks drawn at another width", rc.hits-before)
	}

	// (f) A row selected: every block gets the gutter.
	checkRowCache(t, "selected row", v, opts{}, nil, 80, "e_b3_2", md, rc)

	// (g) The markdown theme changes: the blocks are drawn again in it.
	md.setDark(false)
	before = rc.hits
	checkRowCache(t, "light theme", v, opts{}, nil, 80, "", md, rc)
	if rc.hits != before {
		t.Fatalf("a new theme hit %d blocks drawn in the dark one", rc.hits-before)
	}
}
