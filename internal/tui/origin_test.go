package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// origins classifies bash and read as workspace tools, memory as the
// agent's own machinery, and anything else as none.
func origins(name string) toolview.Origin {
	switch name {
	case "bash", "read":
		return toolview.Workspace
	case "memory":
		return toolview.Harness
	}
	return toolview.Unknown
}

// A call's dot and name take its origin's color in every state; running
// the spinner, the state and the clock take it too, and the deferred
// glyph keeps it. With the default palette, workspace is Solarized yellow,
// harness orange and an unclassified call violet.
func TestCallsTakeTheirOriginsColorInEveryState(t *testing.T) {
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	a := asks{origin: origins, now: start.Add(3 * time.Second)}
	draw := func(c view.Call, spin string) string {
		return renderRow(callRow("e1", c), opts{}, nil, spin, 80, newMarkdown(), a)
	}

	ended := view.Call{CallID: "c1", Name: "bash", Args: `{"command":"ls"}`, State: view.CallEnded, Output: "x", Committed: true}
	if got := draw(ended, ""); !strings.Contains(got, colored("#b58900", "○ bash")) {
		t.Errorf("an ended workspace call is not in the workspace color:\n%s", got)
	}
	memory := view.Call{CallID: "c2", Name: "memory", Args: `{}`, State: view.CallEnded, Output: "x", Committed: true}
	if got := draw(memory, ""); !strings.Contains(got, colored("#cb4b16", "○ memory")) {
		t.Errorf("an ended harness call is not in the harness color:\n%s", got)
	}
	grep := view.Call{CallID: "c3", Name: "grep", Args: `{}`, State: view.CallEnded, Output: "x", Committed: true}
	if got := draw(grep, ""); !strings.Contains(got, colored("#6c71c4", "○ grep")) {
		t.Errorf("an unclassified call is not in the unclassified color:\n%s", got)
	}

	running := view.Call{CallID: "c4", Name: "bash", Args: `{"command":"make"}`, State: view.CallRunning, Started: start}
	got := draw(running, "⠹")
	for _, want := range []string{colored("#b58900", "⠹ bash"), colored("#b58900", " [running]"), colored("#b58900", " · 3s")} {
		if !strings.Contains(got, want) {
			t.Errorf("a running workspace call is not in its color in motion, want %q:\n%q", want, got)
		}
	}

	deferred := view.Call{CallID: "c5", Name: "bash", Args: `{}`, State: view.CallDeferred}
	if got := draw(deferred, ""); !strings.Contains(got, colored("#b58900", "◆ bash")) {
		t.Errorf("a deferred workspace call lost its color:\n%s", got)
	}
}

// A palette changes an origin's color, and a call the host does not
// classify has no origin.
func TestThePaletteColorsTheOriginsCalls(t *testing.T) {
	c := view.Call{CallID: "c1", Name: "bash", Args: `{}`, State: view.CallEnded, Output: "x", Committed: true}
	a := asks{origin: origins, pal: Palette{Workspace: "1"}}
	if got := renderRow(callRow("e1", c), opts{}, nil, "", 80, newMarkdown(), a); !strings.Contains(got, colored("1", "○ bash")) {
		t.Errorf("the workspace palette color is not drawn:\n%s", got)
	}
	none := asks{pal: Palette{Unknown: "208"}}
	if got := renderRow(callRow("e1", c), opts{}, nil, "", 80, newMarkdown(), none); !strings.Contains(got, colored("208", "○ bash")) {
		t.Errorf("an unclassified call (no origin) is not in the unclassified color:\n%s", got)
	}
}

// A run of one tool's quiet calls marks its line in that tool's origin's
// color; a run of several tools marks it in the unclassified color.
func TestAQuietRunMarksItsLineInItsOriginsColor(t *testing.T) {
	a := asks{origin: origins}
	one := &view.QuietRun{Tools: []view.ToolCount{{Name: "read", N: 2}}}
	if got := quietLine(view.Model{}, one, false, nil, a, 60); !strings.HasPrefix(got, colored("#b58900", "○ ")) {
		t.Errorf("a workspace run's mark is not in the workspace color: %q", got)
	}
	mixed := &view.QuietRun{Tools: []view.ToolCount{{Name: "read", N: 1}, {Name: "grep", N: 1}}}
	if got := quietLine(view.Model{}, mixed, false, nil, a, 60); !strings.HasPrefix(got, colored("#6c71c4", "○ ")) {
		t.Errorf("a mixed run's mark is not in the unclassified color: %q", got)
	}
}
