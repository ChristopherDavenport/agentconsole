package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// A call whose work goes on in the background is drawn in motion, the
// spinner for its dot, a [background] label and the work's clock, its
// result's hint as before; once the work ends it is a done call that says
// how it ended. A call with no background record is drawn as it was.
func TestABackgroundCallIsDrawnInMotionUntilItsWorkEnds(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	a := asks{now: start.Add(65 * time.Second)}
	base := view.Call{CallID: "c1", Name: "bash", Args: `{"command":"make check"}`, State: view.CallEnded, Committed: true, Output: "started process 4\nid 4"}
	with := func(b *view.CallBackground) view.Call { c := base; c.Background = b; return c }
	long := strings.Repeat("r", 60)
	for _, tc := range []struct {
		name    string
		call    view.Call
		want    []string
		notWant []string
	}{
		{"no record", base, []string{`○ bash command="make check"  · 2 lines (ctrl+o)`}, []string{"[background]", "ended", "· 1m05s"}},
		{"in the background", with(&view.CallBackground{Kind: "process", ID: "4", Started: start}),
			[]string{`● bash command="make check" [background] · 1m05s`, "· 2 lines (ctrl+o)"}, []string{"○", "ended"}},
		{"no start known", with(&view.CallBackground{Kind: "process", ID: "4"}),
			[]string{`bash command="make check" [background]`}, []string{"· 1m05s", "○"}},
		{"ended with a reason", with(&view.CallBackground{Started: start, Ended: true, Reason: "exited 0"}),
			[]string{`○ bash command="make check" · ended: exited 0`, "· 2 lines (ctrl+o)"}, []string{"[background]", "1m05s"}},
		{"ended with no reason", with(&view.CallBackground{Started: start, Ended: true}),
			[]string{`○ bash command="make check" · ended`}, []string{"[background]", "ended:"}},
		{"a long reason is cut", with(&view.CallBackground{Started: start, Ended: true, Reason: long + "\x1b[31m"}),
			[]string{"· ended: " + strings.Repeat("r", backgroundReasonRunes) + "…"}, []string{"\x1b[31m"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := plain(renderRow(callRow("e1", tc.call), opts{}, nil, "", 120, newMarkdown(), a))
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("want %q in:\n%s", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("do not want %q in:\n%s", w, got)
				}
			}
		})
	}

	// Expanded, the label and the clock, or the end, on the head line.
	bg := with(&view.CallBackground{Started: start})
	if got := plain(renderRow(callRow("e1", bg), opts{output: true}, nil, "", 120, newMarkdown(), a)); !strings.Contains(strings.Split(got, "\n")[0], "[background] · 1m05s") {
		t.Errorf("expanded in the background:\n%s", got)
	}
	done := with(&view.CallBackground{Started: start, Ended: true, Reason: "stopped"})
	if got := plain(renderRow(callRow("e1", done), opts{output: true}, nil, "", 120, newMarkdown(), a)); !strings.Contains(strings.Split(got, "\n")[0], "[ended] · ended: stopped") {
		t.Errorf("expanded, ended:\n%s", got)
	}

	// A call in the background is in motion for the relayout on a tick,
	// and is never quiet, so it is not folded into a quiet run's line.
	m := view.Model{Rows: []view.Row{callRow("e1", bg)}}
	if !anyMoving(m) || !anyBackground(m) {
		t.Errorf("anyMoving %v, anyBackground %v; want both", anyMoving(m), anyBackground(m))
	}
	if got := plain(mustRender(m, opts{})); !strings.Contains(got, "[background]") {
		t.Errorf("drawn in a quiet run:\n%s", got)
	}
	m = view.Model{Rows: []view.Row{callRow("e1", done)}}
	if anyMoving(m) || anyBackground(m) {
		t.Errorf("an ended background is in motion")
	}
}
