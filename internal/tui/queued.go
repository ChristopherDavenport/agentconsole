package tui

import (
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// steerQueue keeps the steers and follow-ups typed and not yet handed
// to the controller. Each is sent as a Queue intent, off the program's
// goroutine, and one command per input pops the oldest while it holds
// send, so two typed in quick succession are queued in the order they
// were typed.
type steerQueue struct {
	send  sync.Mutex
	mu    sync.Mutex
	items []steerItem
	// held counts the drops not yet answered: while one is, no steer is
	// handed on (interrupt.go).
	held int
}

type steerItem struct {
	text  string
	mode  agentturn.QueueMode
	items []openresponses.Item
}

// steerDoneMsg is a steer or follow-up handed to the controller; err says it was not
// queued, and text is what was typed.
type steerDoneMsg struct {
	text string
	err  error
}

// steer queues items, typed as text, into the run in a command, as mode
// says: a steer or a follow-up. What waits is shown from the record,
// once the queued entry lands (agentkit's Control writes it before its
// Queue returns).
//
// While a drop is unanswered (interrupt.go) the command hands on
// nothing: the steer stays in the queue, and the drop's answer clears it
// or takes it back.
func (m *Model) steer(text string, mode agentturn.QueueMode, items ...openresponses.Item) tea.Cmd {
	q, act, ctx := m.steers, m.act, m.ctx
	q.mu.Lock()
	q.items = append(q.items, steerItem{text: text, mode: mode, items: items})
	q.mu.Unlock()
	return func() tea.Msg {
		if !m.inflight.begin() {
			return nil
		}
		defer m.inflight.end()
		q.send.Lock()
		defer q.send.Unlock()
		q.mu.Lock()
		if len(q.items) == 0 || q.held > 0 {
			// A ctrl+c dropped it before its turn, or a drop is unanswered.
			q.mu.Unlock()
			return steerDoneMsg{}
		}
		next := q.items[0]
		q.items = q.items[1:]
		q.mu.Unlock()
		if err := act(ctx, client.Queue{Mode: next.mode, Items: next.items}); err != nil {
			return steerDoneMsg{text: next.text, err: err}
		}
		return steerDoneMsg{}
	}
}

// queuedMax is how many waiting inputs are listed over the input; the
// rest are counted.
const queuedMax = 3

// queuedLines lists the inputs the agent accepted that the conversation
// does not hold yet, from the record, one line each: a steer waits for
// the run's next model call, a follow-up for the run's end, and either
// for the next run once none is going.
func (m *Model) queuedLines() []string {
	if !m.typing() || len(m.view.Queued) == 0 {
		return nil
	}
	var lines []string
	for i, q := range m.view.Queued {
		if i == queuedMax {
			lines = append(lines, dimStyle.Render(truncate("  ... "+itoa(len(m.view.Queued)-queuedMax)+" more queued", m.width)))
			break
		}
		label := "queued"
		switch {
		case !m.running():
			label = "queued for the next run"
		case q.Mode == agentsession.ModeFollowUp:
			label = "queued for the end of the run"
		}
		text := "(" + q.Item.ItemType() + ")"
		if msg, ok := q.Item.(*openresponses.Message); ok {
			text = msg.Text()
		}
		text = strings.Join(strings.Fields(text), " ")
		switch {
		case q.Words == agentsession.WordsComposed:
			label += " (" + provenanceText(q.Provenance) + ")"
		case q.Provenance != nil && q.Provenance.Trust != nil && len(q.Provenance.Trust.Reads) > 0:
			label += " (" + strings.Join(q.Provenance.Trust.Reads, ", ") + ")"
		}
		if q.Hidden {
			label = "hidden, " + label
		}
		lines = append(lines, dimStyle.Render(truncate(view.CleanLine("  "+label+": "+text), m.width)))
	}
	return lines
}
