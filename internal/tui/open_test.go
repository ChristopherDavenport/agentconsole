package tui_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// openShort is a height the open rows are one summary line at.
const openShort = 14

var openAt = time.Date(2026, 12, 8, 9, 5, 0, 0, time.Local)

// openModel is a program over a hand-made view model, sized width by
// height, and the frame it draws for vm. Its clock reads an hour after
// openAt, the same day, unless opts set another.
func openModel(t *testing.T, width, height int, opts ...tui.Option) (*tui.Model, func(view.Model) string) {
	t.Helper()
	opts = append([]tui.Option{tui.WithClock(func() time.Time { return openAt.Add(time.Hour) })}, opts...)
	a := newApp(t, cfgWith(say(nil, nil, "hi")))
	a.mu.Lock()
	m := tui.New(a.ctx, a.record, a.ctl, client.Direct(a.ctl), opts...)
	a.mu.Unlock()
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m, func(vm view.Model) string {
		m.Update(tui.ModelMsg{Model: vm})
		return m.View().Content
	}
}

func task(id string, at time.Time) view.Open {
	return view.Open{Kind: "task", ID: id, CallID: "c_" + id, Tool: "task", What: "review the diff", Started: at, MayStart: true}
}

func source(id, what, consent string) view.Open {
	return view.Open{Kind: "source", ID: id, What: what, Started: openAt, Consent: consent, MayStart: consent != ""}
}

// openRow is the screen's first line holding sub, plain, and whether
// there is one.
func openRow(screen, sub string) (string, bool) {
	for l := range strings.SplitSeq(screen, "\n") {
		if strings.Contains(ansi.Strip(l), sub) {
			return l, true
		}
	}
	return "", false
}

// With nothing open the session is idle; with open work that may start a
// run it is listening, with how many may, and the work is listed under
// the run line. A source with no consent is listed, dim, and does not
// make the session listen.
func TestTheRunLineListensWhileOpenWorkMayStartARun(t *testing.T) {
	_, draw := openModel(t, 80, 16)
	idle := view.Model{Turn: view.Turn{State: view.Idle}}

	s := ansi.Strip(draw(idle))
	if !strings.Contains(s, "○ idle") || strings.Contains(s, "listening") {
		t.Fatalf("nothing open, want idle:\n%s", s)
	}

	quiet := idle
	quiet.Open = []view.Open{source("s1", "files: ./docs", "")}
	raw := draw(quiet)
	s = ansi.Strip(raw)
	if !strings.Contains(s, "○ idle") || strings.Contains(s, "listening") {
		t.Errorf("only a source with no consent, want idle:\n%s", s)
	}
	row, ok := openRow(raw, "source  files: ./docs  since 09:05")
	if !ok {
		t.Fatalf("the source is not listed:\n%s", s)
	}
	if !strings.Contains(row, "\x1b[2m") {
		t.Errorf("a source that may not start a run is not dim: %q", row)
	}

	listening := idle
	listening.Open = []view.Open{task("t1", openAt), source("s1", "files: ./docs", ""), source("s2", "github: reviews", "config")}
	raw = draw(listening)
	s = ansi.Strip(raw)
	if !strings.Contains(s, "◎ listening · 1 task, 1 source\n") || strings.Contains(s, "○ idle") {
		t.Fatalf("want listening · 1 task, 1 source:\n%s", s)
	}
	lines := strings.Split(s, "\n")
	at := -1
	for i, l := range lines {
		if strings.Contains(l, "◎ listening") {
			at = i
		}
	}
	want := []string{
		"  task  task · review the diff  since 09:05",
		"  source  files: ./docs  since 09:05",
		"  source  github: reviews  config  since 09:05",
	}
	for i, w := range want {
		if at+1+i >= len(lines) || lines[at+1+i] != w {
			t.Errorf("row %d under the run line = %q, want %q\n%s", i, lines[min(at+1+i, len(lines)-1)], w, s)
		}
	}
	if row, _ := openRow(raw, "task · review the diff"); strings.Contains(row, "\x1b[2m") {
		t.Errorf("a task is dim: %q", row)
	}
	if got := len(lines); got != 16 {
		t.Errorf("the frame is %d lines, want the screen's 16:\n%s", got, s)
	}
}

// A run going, an abort or a permission waiting keep the run line's word:
// listening takes only idle's place. The open work stays listed.
func TestARunTakesPrecedenceOverListening(t *testing.T) {
	_, draw := openModel(t, 80, 16)
	open := []view.Open{task("t1", openAt)}

	s := ansi.Strip(draw(view.Model{Turn: view.Turn{State: view.Running, RunID: "run1"}, Open: open}))
	if strings.Contains(s, "listening") || strings.Contains(s, "idle") {
		t.Errorf("running, the run line listens:\n%s", s)
	}
	if !strings.Contains(s, "task · review the diff") {
		t.Errorf("running, the open task is not listed:\n%s", s)
	}

	s = ansi.Strip(draw(view.Model{Turn: view.Turn{State: view.RequiresAction}, Open: open}))
	if !strings.Contains(s, "◆ requires action") || strings.Contains(s, "listening") {
		t.Errorf("a permission waiting:\n%s", s)
	}
}

// At most four items are listed, then how many more; a long label is cut
// to the width, the kind and the time kept, and no row is wider than the
// screen. Text the record holds is cleaned.
func TestTheOpenListIsCappedAndFitsTheWidth(t *testing.T) {
	_, draw := openModel(t, 50, 20)
	vm := view.Model{Turn: view.Turn{State: view.Idle}}
	for i := range 6 {
		o := task(fmt.Sprint(i), openAt.Add(time.Duration(i)*time.Minute))
		o.What = strings.Repeat("w", 80) + "\x1b[31m"
		vm.Open = append(vm.Open, o)
	}
	raw := draw(vm)
	s := ansi.Strip(raw)
	if !strings.Contains(s, "◎ listening · 6 tasks") {
		t.Errorf("want listening · 6 tasks:\n%s", s)
	}
	if n := strings.Count(s, "  task  task · "); n != 4 {
		t.Errorf("%d rows listed, want 4:\n%s", n, s)
	}
	if !strings.Contains(s, "\n  +2 more\n") {
		t.Errorf("no count of the rest:\n%s", s)
	}
	for l := range strings.SplitSeq(s, "\n") {
		if w := ansi.StringWidth(l); w > 50 {
			t.Errorf("a row of %d columns, wider than 50: %q", w, l)
		}
	}
	if !strings.Contains(s, "w…  since 09:05") || !strings.Contains(s, "since 09:08") {
		t.Errorf("a long label is not cut before the time:\n%s", s)
	}
	if strings.Contains(raw, "\x1b[31m") {
		t.Errorf("the record's escape reached the frame")
	}
	if got := len(strings.Split(s, "\n")); got != 20 {
		t.Errorf("the frame is %d lines, want 20", got)
	}
}

// The window title says listening where it would say idle.
func TestTheTitleSaysListening(t *testing.T) {
	m, draw := openModel(t, 80, 16, tui.WithTitle(func(t tui.Title) string { return string(t.State) }))
	draw(view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{task("t1", openAt)}})
	if got := m.View().WindowTitle; got != "listening" {
		t.Errorf("title %q, want listening", got)
	}
	draw(view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{source("s", "x", "")}})
	if got := m.View().WindowTitle; got != "idle" {
		t.Errorf("title %q, want idle", got)
	}
}

// A client whose feed has stopped is attached to no live harness: the
// run line and the title say no listening, and the rows stay, what was
// open when the record stopped, under a dim header saying so.
func TestAStoppedFeedIsNotListening(t *testing.T) {
	m, draw := openModel(t, 80, 16, tui.WithTitle(func(t tui.Title) string { return string(t.State) }))
	vm := view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{task("t1", openAt), source("s2", "github: reviews", "config")}}
	if s := ansi.Strip(draw(vm)); !strings.Contains(s, "◎ listening") || strings.Contains(s, "open when the record stopped") {
		t.Fatalf("live, want listening and no header:\n%s", s)
	}
	m.Update(tui.FeedErrMsg{Stream: "live", Err: errors.New("connection reset")})
	raw := m.View().Content
	s := ansi.Strip(raw)
	if strings.Contains(s, "listening") || !strings.Contains(s, "○ idle") {
		t.Errorf("feed stopped, want idle, not listening:\n%s", s)
	}
	lines := strings.Split(s, "\n")
	at := -1
	for i, l := range lines {
		if strings.Contains(l, "○ idle") {
			at = i
		}
	}
	want := []string{"  open when the record stopped", "  task  task · review the diff  since 09:05", "  source  github: reviews  config  since 09:05"}
	for i, w := range want {
		if at < 0 || at+1+i >= len(lines) || !strings.HasPrefix(lines[at+1+i], w) {
			t.Errorf("row %d under the run line, want %q:\n%s", i, w, s)
		}
	}
	if row, ok := openRow(raw, "open when the record stopped"); !ok || !strings.Contains(row, "\x1b[2m") {
		t.Errorf("the header is not dim: %q", row)
	}
	if got := m.View().WindowTitle; got == "listening" {
		t.Errorf("title %q with the feed stopped", got)
	}
	if got := len(lines); got != 16 {
		t.Errorf("the frame is %d lines, want 16:\n%s", got, s)
	}
}

// Each row shows its consent after the label, dimmed: config, person or
// a rule. A row with none shows nothing there. On a narrow screen the
// label is cut first, then the consent goes, and the kind and time stay.
func TestTheOpenRowsShowTheirConsent(t *testing.T) {
	_, draw := openModel(t, 80, 16)
	withRule := task("t2", openAt)
	withRule.Consent = "rule:user"
	withPerson := task("t3", openAt)
	withPerson.Consent = "person"
	raw := draw(view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{task("t1", openAt), withPerson, withRule, source("s", "github: reviews", "config")}})
	s := ansi.Strip(raw)
	for _, w := range []string{
		"  task  task · review the diff  since 09:05\n",
		"  task  task · review the diff  person  since 09:05\n",
		"  task  task · review the diff  rule:user  since 09:05\n",
		"  source  github: reviews  config  since 09:05\n",
	} {
		if !strings.Contains(s, w) {
			t.Errorf("no row %q:\n%s", w, s)
		}
	}
	row, _ := openRow(raw, "rule:user")
	if !strings.Contains(row, "\x1b[2m  rule:user") {
		t.Errorf("the consent is not dim: %q", row)
	}
	if strings.Contains(strings.SplitN(row, "rule:user", 2)[0], "\x1b[2m  task") {
		t.Errorf("a task that may start a run is dim: %q", row)
	}

	_, narrow := openModel(t, 30, 16)
	s = ansi.Strip(narrow(view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{withRule}}))
	if !strings.Contains(s, "\n  task  task · r…  since 09:05\n") {
		t.Errorf("narrow:\n%s", s)
	}
	for l := range strings.SplitSeq(s, "\n") {
		if w := ansi.StringWidth(l); w > 30 {
			t.Errorf("a row of %d columns, wider than 30: %q", w, l)
		}
		if strings.HasPrefix(l, "  task") && !strings.HasSuffix(l, "since 09:05") {
			t.Errorf("the time is cut: %q", l)
		}
	}
}

// The run line counts what may start a run by kind, singular and plural,
// tasks first, then sources; a process run as no task, listed, may not
// and is not counted. On a narrow screen the count is cut before the
// word.
func TestTheRunLineCountsByKind(t *testing.T) {
	proc := task("p", openAt)
	proc.Kind, proc.MayStart = "process", false
	quiet := source("q", "files", "")
	vm := view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{
		proc, source("s1", "github", "config"), task("t1", openAt), quiet, task("t2", openAt), proc,
	}}
	_, draw := openModel(t, 80, 20)
	s := ansi.Strip(draw(vm))
	if !strings.Contains(s, "\n◎ listening · 2 tasks, 1 source\n") {
		t.Errorf("want the count by kind:\n%s", s)
	}
	for _, c := range []struct {
		width int
		want  string
	}{
		{30, "◎ listening · 2 tasks, 1 sour…"},
		{16, "◎ listening · 2…"},
		{13, "◎ listening"},
		{8, "◎ listen"},
	} {
		_, draw := openModel(t, c.width, 20)
		lines := strings.Split(ansi.Strip(draw(vm)), "\n")
		found := false
		for _, l := range lines {
			if strings.HasPrefix(l, "◎") {
				found = true
				if l != c.want {
					t.Errorf("width %d: run line %q, want %q", c.width, l, c.want)
				}
			}
			if w := ansi.StringWidth(l); w > c.width {
				t.Errorf("width %d: a line of %d columns: %q", c.width, w, l)
			}
		}
		if !found {
			t.Errorf("width %d: no run line", c.width)
		}
	}
}

// An item that started today shows the clock time; one that started on
// another day shows the day too, in local time, and another year's the
// year.
func TestTheAgeHasADateWhenNotToday(t *testing.T) {
	_, draw := openModel(t, 80, 20, tui.WithClock(func() time.Time { return openAt.Add(24 * time.Hour) }))
	vm := view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{
		task("t1", openAt.Add(23*time.Hour)), task("t2", openAt), task("t3", openAt.AddDate(-1, 0, 0)),
	}}
	s := ansi.Strip(draw(vm))
	for _, w := range []string{
		"  task  task · review the diff  since 08:05\n",
		"  task  task · review the diff  since Dec 8 09:05\n",
		"  task  task · review the diff  since Dec 8 2025 09:05\n",
	} {
		if !strings.Contains(s, w) {
			t.Errorf("no row %q:\n%s", w, s)
		}
	}
}

// On a short terminal the open items are one summary line, counted by
// kind, and the frame still fills the screen exactly: relayout counts the
// collapsed form. Stopped, the line says what was open.
func TestAShortTerminalCollapsesTheOpenRows(t *testing.T) {
	m, draw := openModel(t, 80, 12)
	vm := view.Model{Turn: view.Turn{State: view.Idle}, Open: []view.Open{
		task("t1", openAt), source("s1", "files: ./docs", ""), task("t2", openAt),
	}}
	raw := draw(vm)
	s := ansi.Strip(raw)
	lines := strings.Split(s, "\n")
	if got := len(lines); got != 12 {
		t.Errorf("the frame is %d lines, want 12:\n%s", got, s)
	}
	at := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "◎ listening · 2 tasks") {
			at = i
		}
	}
	if at < 0 || at+1 >= len(lines) || lines[at+1] != "  3 open: 2 tasks, 1 source" {
		t.Fatalf("want one summary line under the run line:\n%s", s)
	}
	if strings.Contains(s, "review the diff") {
		t.Errorf("a row is listed on a short terminal:\n%s", s)
	}
	if row, _ := openRow(raw, "3 open:"); strings.Contains(row, "\x1b[2m") {
		t.Errorf("the summary is dim while items may start a run: %q", row)
	}

	m.Update(tui.FeedErrMsg{Stream: "record", Err: errors.New("closed")})
	s = ansi.Strip(m.View().Content)
	if !strings.Contains(s, "\n  3 open when the record stopped: 2 tasks, 1 source\n") || strings.Contains(s, "listening") {
		t.Errorf("stopped, want the stopped summary and no listening:\n%s", s)
	}
	if got := len(strings.Split(s, "\n")); got != 12 {
		t.Errorf("stopped, the frame is %d lines, want 12", got)
	}

	_, tall := openModel(t, 80, 16)
	if s := ansi.Strip(tall(vm)); strings.Contains(s, "3 open:") || strings.Count(s, "review the diff") != 2 {
		t.Errorf("16 rows lists them one a row:\n%s", s)
	}
}

// The list of what is running shows the open work itself: while it is shown
// the rows under the run line are gone, the count stays, and the list has
// their room. They are back with the conversation.
func TestTheOpenRowsGiveWayToTheListOfWhatRuns(t *testing.T) {
	for _, height := range []int{30, openShort} {
		m, draw := openModel(t, 100, height)
		draw(view.Model{Open: []view.Open{task("t1", openAt), source("s1", "ci", "granted")}})
		key := func(k tea.KeyPressMsg) string {
			m.Update(k)
			return ansi.Strip(m.View().Content)
		}
		ctrlX := tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}
		has := func(s string) bool { return strings.Contains(s, "since 09:05") || strings.Contains(s, "2 open:") }
		if s := ansi.Strip(m.View().Content); !has(s) {
			t.Fatalf("no open rows at first:\n%s", s)
		}
		s := key(ctrlX)
		if has(s) || !strings.Contains(s, "running now") || !strings.Contains(s, "◎ listening · 1 task, 1 source") {
			t.Errorf("the list at height %d:\n%s", height, s)
		}
		if n := strings.Count(s, "\n") + 1; n != height {
			t.Errorf("the list's screen is %d rows, want %d", n, height)
		}
		if s = key(ctrlX); !has(s) {
			t.Errorf("no open rows after the list:\n%s", s)
		}
	}
}

// The way back stands where a narrow terminal does not cut it, on the tree and
// on the list of what is running.
func TestTheKeysSayTheWayBackAt60Columns(t *testing.T) {
	m, draw := openModel(t, 60, 30)
	draw(view.Model{})
	for _, k := range []rune{'t', 'x'} {
		m.Update(tea.KeyPressMsg{Code: k, Mod: tea.ModCtrl})
		if s := ansi.Strip(m.View().Content); !strings.Contains(s, "esc back") {
			t.Errorf("ctrl+%c does not say the way back:\n%s", k, s)
		}
	}
}
