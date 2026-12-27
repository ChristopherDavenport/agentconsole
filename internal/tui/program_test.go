package tui_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/termtest"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// TestRunsUnderARealProgram drives the model with a tea.Program over a
// pipe: bytes in as a terminal would send them, a reply streamed through
// Attach and Send, and ctrl+c, with the agent idle, ending the program.
// The control is a bare agent, which is an agentturn.Control too.
func TestRunsUnderARealProgram(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := jsonl.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rec, _, err := session.Start(ctx, store, agentsession.Header{Records: agentsession.AllRecords})
	if err != nil {
		t.Fatal(err)
	}
	ag := agentturn.New(cfgWith(say(nil, nil, "**pong** [docs](https://example.com/docs)")))
	defer rec.Attach(ag)()
	record, err := client.RecordOf(rec)
	if err != nil {
		t.Fatal(err)
	}

	pr, pw := io.Pipe()
	defer pw.Close()
	out := termtest.New(80, 20)
	defer out.Close()
	p := tea.NewProgram(tui.New(ctx, record, ag, client.Direct(ag)), tea.WithInput(pr), tea.WithOutput(out), tea.WithContext(ctx), tea.WithWindowSize(80, 20), tea.WithColorProfile(colorprofile.ANSI))
	wait := tui.Attach(ctx, record, ag, p.Send)
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()

	// What has to happen is waited for as long as the test binary has: a clock
	// here says only how busy the machine is.
	gaveUp := make(<-chan time.Time)
	if end, ok := t.Deadline(); ok {
		gaveUp = time.After(time.Until(end) - 5*time.Second)
	}
	shows := func(what string) {
		t.Helper()
		for !strings.Contains(out.Screen(), what) {
			select {
			case <-gaveUp:
				t.Fatalf("no %q on the terminal; screen:\n%s", what, out.Screen())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}

	pw.Write([]byte("ping\r"))
	shows("pong docs")
	// The reply's link reaches the terminal as a hyperlink. (A program
	// whose output is not a terminal writes no styles, hyperlinks among
	// them, unless it is given a profile.)
	if !strings.Contains(out.Raw(), ";https://example.com/docs\a") {
		t.Errorf("the reply's link is not a hyperlink: written %q", out.Raw())
	}
	// The client has to have seen the run end, which it does after the agent
	// has: until then ctrl+c cancels the run and does not quit.
	shows("○ idle")
	pw.Write([]byte{0x03})
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("program: %v", err)
		}
	case <-gaveUp:
		t.Fatalf("ctrl+c did not end the program; screen:\n%s", out.Screen())
	}
	cancel()
	wait()
}
