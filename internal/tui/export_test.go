package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ChristopherDavenport/agentturn"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// Reads is how many times the model's inspector read the session, for a
// test that the panes are computed only when asked for.
func (m *Model) Reads() int { return m.insp.Reads() }

// CutLine is select.go's line splitter, for tests.
var CutLine = cutLine

// Selecting is whether a selection is drawn, for tests, which read the
// screen with its styles stripped.
func (m *Model) Selecting() bool { return m.sel != nil }

// IntentDone is the message an intent's command returns, refused with
// err, for a test to play a refusal that lands at a moment of its
// choosing.
func IntentDone(kind string, err error) tea.Msg { return intentDoneMsg{kind: kind, err: err} }

// SteerCount is how many steers the client holds and has not handed on
// yet, for tests that cut in before a hand-off.
func (m *Model) SteerCount() int {
	m.steers.mu.Lock()
	defer m.steers.mu.Unlock()
	return len(m.steers.items)
}

// ShortID is nav.go's ID cutter, for tests.
var ShortID = shortID

// NoBidi is input.go's bidi filter, for tests.
var NoBidi = noBidi

// InputValue is the input's text, for tests.
func (m *Model) InputValue() string { return m.in.Value() }

// InputSelection is the text selected in the input, for tests: the
// textarea draws it with a background the stripped screen does not show.
func (m *Model) InputSelection() string { return m.in.SelectedText() }

// DefaultCopyKeys and DefaultPasteKeys are the OS's chords, for tests
// that name the OS.
var (
	DefaultCopyKeys  = defaultCopyKeys
	DefaultPasteKeys = defaultPasteKeys
)

// The armed exit lasts a moment in the tests, whose cleanup waits for
// every command, the disarm's tick included.
var ShortArmed = WithArmedFor(500 * time.Millisecond)

// OpenDeeper opens another session over the view shown, for a test of the
// stack of views.
func (m *Model) OpenDeeper(title, sessionID string) tea.Cmd { return m.openDeeper(title, sessionID) }

// FollowUpdate is the message of the follow numbered gen bringing mod,
// for a test to play one that lands after its view was left.
func FollowUpdate(gen int, mod view.Model) tea.Msg {
	return followMsg{gen: gen, u: viewUpdate{model: mod, ok: true}}
}

// WithChildLoad sets how long a child's load is waited for.
func WithChildLoad(d time.Duration) Option { return func(m *Model) { m.childLoad = d } }

// WithChildRefresh sets the tick of the open list of children and the
// wait before a child's session is tried again, for a test that does not
// wait for the real one.
func WithChildRefresh(d time.Duration) Option { return func(m *Model) { m.childEvery = d } }

// Answered is whether an answer or a prompt has left the model that the view has
// not caught up with. An intent is sent in a command, so a test that looks for
// none has to look here too.
func (m *Model) Answered() bool { return len(m.replied) > 0 || len(m.decided) > 0 || m.sent }

// Questions is how many questions the view holds open, drawn or not.
func (m *Model) Questions() int { return len(m.view.Questions) }

// PutQuestionOffer keeps o as the host's offer for q, which askOffers may
// never have asked about, for a test of what the key does by itself.
func (m *Model) PutQuestionOffer(q agentturn.Question, o client.GrantOffer) {
	m.offers[questionKeyOf(q)] = o
	m.relayout() // so the next frame is of what is asked with it
}
