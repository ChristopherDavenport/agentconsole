package tui_test

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/termtest"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// longQuestion asks about a call whose arguments and reason fill a small window,
// with six tasks open under the run line.
func longQuestion() view.Model {
	q := asksAbout("q1", "c1")
	q.Call.Args = json.RawMessage(`{"command":"` + strings.Repeat("rm -rf /tmp/some/long/path ", 20) + `LAST"}`)
	q.Elicitation = agenttool.Elicitation{Message: strings.Repeat("the kit-reviewer sub-agent asks: no rule allows it. ", 8), URL: "https://example.com/" + strings.Repeat("a", 200)}
	m := view.Model{Questions: []agentturn.Question{*q}}
	for i := range 6 {
		m.Open = append(m.Open, view.Open{Kind: "task", ID: fmt.Sprint("t", i), CallID: fmt.Sprint("x", i), Tool: "background", MayStart: true})
	}
	return m
}

// The choices of a question are on the screen in any window they fit in, under
// as much of its text as there is room for and a line that says how to read the
// rest. In one they do not fit in the panel says so and takes no answer.
func TestTheChoicesAreDrawnInASmallWindow(t *testing.T) {
	for _, c := range []struct {
		w, h  int
		asked bool
	}{{100, 30, true}, {80, 20, true}, {60, 14, true}, {40, 10, true}, {40, 8, true}, {40, 6, false}, {20, 10, true}, {20, 6, false}, {8, 20, false}, {40, 1, false}} {
		t.Run(fmt.Sprintf("%dx%d", c.w, c.h), func(t *testing.T) {
			r := newRV(t, false)
			r.send(tea.WindowSizeMsg{Width: c.w, Height: c.h})
			r.send(tui.ModelMsg{Model: longQuestion()})
			s := r.draw()
			lines := strings.Split(s, "\n")
			if len(lines) > c.h && c.h > 2 {
				t.Errorf("the frame is %d lines:\n%s", len(lines), s)
			}
			flat := strings.Join(strings.Fields(s), " ")
			if c.asked != (strings.Contains(flat, "[y] allow") && strings.Contains(flat, "[n] refuse") && strings.Contains(flat, "Question (1/1)")) ||
				c.asked && !strings.Contains(flat, "more lines") {
				t.Errorf("the question, asked %v:\n%s", c.asked, s)
			}
			if !c.asked && c.h > 1 && !strings.Contains(flat, "too") {
				t.Errorf("it does not say why:\n%s", s)
			}
			// No row of the question's text begins as one of the panel's own.
			for _, l := range lines {
				if strings.HasPrefix(l, "rm -rf") || strings.HasPrefix(l, "  rm") {
					t.Errorf("the arguments begin a row: %q", l)
				}
			}
			r.clock.Add(2 * time.Second)
			r.keys("y")
			if got := r.ctl.count() == 1; got != c.asked {
				t.Errorf("a y answered: %v", got)
			}
		})
	}
}

// Down reads what the panel cut, all of it, with the choices where they were, and
// is no key pressed too early; Up goes back.
func TestDownReadsTheRestOfAPanel(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {40, 10}} {
		r := newRV(t, false)
		r.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		r.send(tui.ModelMsg{Model: longQuestion()})
		first := r.draw()
		r.clock.Add(2 * time.Second)
		var read []string
		for range 200 {
			r.send(tea.KeyPressMsg{Code: tea.KeyDown})
			s := r.draw()
			if !strings.Contains(s, "[n] refuse") || len(strings.Split(s, "\n")) > size[1] {
				t.Fatalf("while reading:\n%s", s)
			}
			read = append(read, s)
		}
		all := strings.Join(read, "\n")
		if last := read[len(read)-1]; !strings.Contains(all, "LAST") || !strings.Contains(last, "aaaa") || !strings.Contains(last, "lines ") {
			t.Errorf("at %v the end is not there to read:\n%s", size, last)
		}
		for range 200 {
			r.send(tea.KeyPressMsg{Code: tea.KeyUp})
		}
		if s := r.draw(); s != first {
			t.Errorf("up does not go back:\n%s\nwant\n%s", s, first)
		}
		r.keys("y")
		if _, ok := r.ctl.next(t, 1).(client.Reply); !ok {
			t.Error("reading held the answer back")
		}
	}
}

// A reason typed in a small window has its row.
func TestAReasonHasItsRowInASmallWindow(t *testing.T) {
	r := newRV(t, false)
	r.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	r.send(tui.ModelMsg{Model: longQuestion()})
	r.draw()
	r.clock.Add(2 * time.Second)
	r.keys("nwrong place")
	s := r.draw()
	if !strings.Contains(s, "wrong place") || !strings.Contains(s, "Reason for refusing") || len(strings.Split(s, "\n")) > 10 {
		t.Errorf("the reason being typed:\n%s", s)
	}
	r.clock.Add(2 * time.Second)
	r.keys("\r")
	if a, ok := r.ctl.next(t, 1).(client.Reply); !ok || a.Answer.Note != "wrong place" {
		t.Errorf("sent %+v", a)
	}
}

// realProgram runs the model under a tea.Program on a terminal of w by h.
func realProgram(t *testing.T, w, h int) (src *handSource, ctl *intents, in func(string), out func() string) {
	a := newViewApp(t, &handSource{}, (&intents{}).act)
	src, ctl = &handSource{}, &intents{}
	pr, pw := io.Pipe()
	term := termtest.New(w, h)
	a.mu.Lock()
	m := tui.New(a.ctx, a.record, src, ctl.act)
	a.mu.Unlock()
	p := tea.NewProgram(m, tea.WithInput(pr), tea.WithOutput(term), tea.WithContext(a.ctx), tea.WithWindowSize(w, h), tea.WithColorProfile(colorprofile.ANSI))
	wait := tui.Attach(a.ctx, a.record, src, p.Send)
	done := make(chan struct{})
	go func() { p.Run(); close(done) }()
	t.Cleanup(func() {
		p.Kill()
		<-done
		pw.Close()
		a.cancel()
		wait()
		term.Close()
	})
	return src, ctl, func(s string) { pw.Write([]byte(s)) }, term.Screen
}

func shown(t *testing.T, out func() string, what string) string {
	t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s := out(); strings.Contains(s, what) {
			return s
		}
	}
	t.Fatalf("no %q:\n%s", what, out())
	return ""
}

// The same under a real program, on its terminal.
func TestTheChoicesAreOnASmallTerminal(t *testing.T) {
	src, ctl, in, out := realProgram(t, 40, 10)
	q := longQuestion().Questions[0]
	src.emit(&q)
	if s := shown(t, out, "[n] refuse"); !strings.Contains(s, "Question (1/1)") || !strings.Contains(s, "[y] allow") {
		t.Errorf("the question, or its keys, is not on the screen:\n%s", s)
	}
	// Each key waits longer than the pause, which a busy machine makes longer.
	for end := time.Now().Add(time.Minute); ctl.count() == 0 && time.Now().Before(end); {
		time.Sleep(700 * time.Millisecond)
		in("y")
	}
	ctl.next(t, 1)
}
