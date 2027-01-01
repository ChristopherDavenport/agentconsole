// Package tui is the terminal client: a Bubble Tea model over the view
// reconciler. It renders what [view.Model] says, committed rows plainly
// and in-flight rows marked as such, and turns keys into
// [client.Intent]s it sends its [client.Controller]. It holds nothing it
// can act on and keeps no runs of its own: whether a run goes is the
// view's, from the events, with a mark between sending a prompt or an
// answer and seeing its run start.
//
// # Concurrency
//
// The controller returns promptly; each intent is sent in a tea.Cmd and
// reported with an [intentDoneMsg] when it is refused. The view is fed by
// [Attach] on goroutines of its own and reaches the model only as
// [ModelMsg] values, which share nothing with the view. The model itself
// is touched by the program's goroutine alone.
package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/inspect"
	"github.com/ChristopherDavenport/agentconsole/toolview"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// The prompt grows with what is typed, up to a third of the screen, before
// it scrolls: a wrap with room to read a long prompt, instead of one line
// that scrolls sideways, while the conversation keeps two thirds. A short
// screen still gets inputMinRows, and a tall one no more than inputCapRows.
const (
	inputMinRows = 5
	inputCapRows = 15
)

// inputMaxRows is how tall the prompt grows on this screen before it
// scrolls.
func (m *Model) inputMaxRows() int {
	return min(max(m.height/3, inputMinRows), inputCapRows)
}

// intentDoneMsg says the controller took an intent, or refused it with
// err. kind names the intent for the error line.
type intentDoneMsg struct {
	kind string
	// run is set for a Prompt or an Answer, which the sent mark waits on.
	run bool
	err error
}

// replyDoneMsg is a reply to a question sent, by the question's key, or the
// error sending it.
type replyDoneMsg struct {
	key string
	err error
}

// Model is the Bubble Tea model.
type Model struct {
	ctx      context.Context
	src      client.Source
	act      client.Controller
	verified bool

	view view.Model // the latest the feed sent
	vp   pager
	in   textarea.Model
	// spinner turns on the run line and the calls in motion while a run
	// goes; spinning is whether its ticks are coming, so a second chain
	// of them is never started.
	spinner  spinner.Model
	spinning bool
	o        opts
	// md renders the assistant's markdown, and keeps what it rendered
	// for the next layout.
	md *markdown
	// flips are the rows shown the other way round from o, by entry: what
	// ctrl+r, ctrl+o and ctrl+s toggled with the row selected. Toggling a switch
	// for every row drops the rows' own flips of it.
	flips map[string]opts
	// quietOpen and turnsFolded hold what the person expanded
	// or folded in the outline (see outlineState).
	// The sets only grow: their keys are entry and response IDs, which a
	// session does not reuse, so there is nothing to prune.
	quietOpen, turnsFolded map[string]bool
	// noPrompt leaves the system prompt's rows out (WithoutSystemPrompt).
	noPrompt bool
	// spans are where the rows sit in the viewport's content, from the
	// last layout, for a click to find the row under it.
	spans []rowSpan

	width, height int
	ready         bool

	// sent is set from the moment a Prompt or an Answer is sent until
	// the view shows a run started after it (its run ID moves off
	// sentFrom) or the controller refuses it. moving is set while a head
	// move is sent. aborting is set from an Abort until the view shows
	// no run.
	sent     bool
	sentFrom string
	moving   bool
	aborting bool
	// quitArmed is set by a ctrl+c that cancelled work in flight, so the
	// next one exits (interrupt.go); armGen tells its disarm ticks apart.
	quitArmed bool
	armGen    int
	// armedFor is how long the armed exit lasts (WithArmedFor).
	armedFor time.Duration
	// cancels counts the ctrl+c presses that cancelled work: a line
	// submitted before one is not handed on (submit.go).
	cancels int
	// runErr is the last run's error the view reported, shown once.
	runErr error
	// err is the last run's error, cleared by the next action. feedErr is
	// the record or live stream that stopped: the view is frozen from then
	// on and nothing the user does revives it, so it is never cleared.
	// It is not restarted: a new feed would start from a new view and a
	// fresh Live subscription that misses what the run emitted meanwhile.
	err     string
	feedErr string

	// inflight counts the intents sent that the controller has not
	// answered, for [Model.Settle] and [Model.Drain] (intents.go).
	inflight intents
	// steers hands what is typed while a run goes to Control.Queue, in
	// the order it was typed.
	steers *steerQueue

	// submit decides what a submitted line is (WithSubmit); nil makes it
	// a prompt or a steer. waiting are the lines it has not been handed
	// yet, handling whether it has one now and handled that line, and
	// answer the rows of its last reply (submit.go).
	submit func(context.Context, Line) (Submission, error)
	// pasteAttach is the host's paste of what is not text
	// (WithPasteAttachment), and atts what its pastes put in the input
	// (attach.go).
	pasteAttach func(context.Context) (Attachment, bool, error)
	atts        attachments
	waiting     []string
	handling    bool
	handled     string
	answer      []string

	// decided are the answers given so far to the permissions out, by their
	// key (permissionKeyOf).
	decided map[string]client.CallAnswer
	// refusing is the kind of refusal whose reason is being typed, empty
	// when none is.
	refusing client.Verdict
	// saving is the call whose grant, saved beyond the session, waits
	// for the person to confirm it with Enter (A asks), empty when none.
	saving string
	// offer asks the host for the grant it offers for a permission
	// (WithGrantOffer), and questionOffer for a question about a call
	// (WithQuestionOffer); offers are their answers so far, by the
	// permission's or the question's key, and offering the ones they have
	// been asked about.
	offer         func(context.Context, view.Permission) client.GrantOffer
	questionOffer func(context.Context, agentturn.Question) client.GrantOffer
	offers        map[string]client.GrantOffer
	offering      map[string]bool
	// replied are the questions answered whose close the view has not
	// shown yet, by their key (questionKeyOf); refusingQ is set while a
	// question's refusal reason is typed, and notingQ while the note an allow
	// carries is.
	replied   map[string]bool
	refusingQ bool
	notingQ   bool
	// askFirst is the question the person went to from the list of what is
	// running, by its key, asked ahead of the ones before it until it has its
	// answer, closes or is left with esc; "" for none.
	askFirst string
	// typingFor is the key of the question or the permission whose reason or
	// note is being typed. That one stays asked, whatever comes, and when it
	// goes away the text goes with it (syncAnswer) and gone says so, in a line
	// that takes every key until Enter or Esc ends it: the person may be typing
	// on, however long they pause.
	typingFor string
	gone      string

	rec  client.Record
	insp *inspect.Inspector
	// cost prices one model call for the session pane; nil shows no
	// cost.
	cost client.Cost
	// tools are the renderers of the tools' calls, by tool name.
	tools toolview.Renderers
	// sums are the summarizers of quiet runs, by tool name.
	sums toolview.Summarizers
	// rows keeps the rendered blocks of the settled rows between layouts
	// (rowcache.go).
	rows *rowCache

	// screen is the conversation or the tree; pane the detail under the
	// conversation; frozen a read-only look at another line, nil when the
	// live view is shown (see nav.go).
	screen screen
	pane   pane
	frozen *frozen
	// back are the levels under frozen, the live view first, and follow
	// the follow of the view shown, nil for a snapshot (follow.go).
	// openSeq and followGen number the opens and the follows, so a late
	// message is told apart; follows counts the follows' goroutines,
	// which followCtx ends. convOff and convBottom are the
	// conversation's scroll as it was last left for another screen.
	back               []viewLevel
	follow             *follow
	openSeq, followGen int
	follows            *sync.WaitGroup
	followCtx          context.Context
	endFollows         context.CancelFunc
	convOff            int
	convBottom         bool
	// curEntry is the row the cursor rests on, by its entry; reveal asks
	// the next layout to scroll it into view.
	curEntry string
	reveal   bool
	panes    paneState
	treeCur  int
	// The list of what is running (children.go): childName is the host's
	// name for a child, childFacts what was read of each, childCur the row
	// the cursor is on and childLine the line it was last drawn on,
	// childLines the line of each row drawn, for a click, childGen
	// numbers the openings, and childEvery is the time between two reads.
	childName  func(view.Link) string
	childFacts map[string]childFacts
	childCur   string
	// childPos is the place of the selected row as last laid out and
	// childWaits whether it waited for the person, for the row to take after it
	// (childCursor); childOpening is set until the list has loaded, while the
	// first row is the selected one, and childJump is when the selection last
	// moved by itself.
	childPos     int
	childWaits   bool
	childOpening bool
	childJump    time.Time
	childLine    int
	childLines   []int
	childGen     int
	childEvery   time.Duration
	// feed is the follows of the open list, childFollows the cancel of
	// each child's, childSeen when each child was last linked as of the
	// last look, and childTicking whether a tick is coming.
	feed         *childFeed
	childFollows map[string]context.CancelFunc
	childSeen    map[string]time.Time
	childTicking bool
	// childSlow are the children whose load was given up waiting for, and
	// childLoad is how long one is waited for.
	childSlow map[string]bool
	childLoad time.Duration
	// tree is the usage of the sessions the one shown controls
	// (treeusage.go).
	tree treeState
	// opening is the follow of the view being opened, nil for none or a
	// snapshot, and openingNote the note said while one is being opened.
	opening     *follow
	openingNote string
	// showHidden has the views of other sessions and branches list what
	// the record marks hidden, as the live one does (WithHidden).
	showHidden bool
	// forks are the sessions forked from the followed one, as the
	// record's Lister last listed them (nav.go), for the session forksOf.
	forks   []fork
	forksOf string
	// hist is the input's history (history.go).
	hist history
	// draft is what the input held when a refusal's reason or a note
	// took it over, given back once the answer is sent or dropped.
	draft string
	// seen is what the last frame drew of what is asked (asking), its choices on
	// the screen, and since when, or since the last key it did not take: a key
	// is an answer only to that, panelSettle later (mayAnswer).
	seen struct {
		key string
		at  time.Time
	}
	box         panelBox // the panel, as last laid out (panel.go)
	panelSettle time.Duration
	now         func() time.Time
	// callTimeout is the host's limit on a call (WithCallTimeout).
	callTimeout func(view.Call) time.Duration
	// pal is the palette the rows are drawn in (WithPalette); origin
	// classifies a call's tool by name (WithToolOrigin).
	pal    Palette
	origin func(name string) toolview.Origin
	// exec suspends the program for the editor (editor.go).
	exec func(*exec.Cmd, tea.ExecCallback) tea.Cmd
	// The mouse selection (select.go): pressed is whether the left
	// button is down, pressX and pressY where it went down and pressArea
	// the area that is in, dragging whether the pointer has moved since,
	// sel the region being dragged over off the input, lines the frame's
	// lines and content the viewport's content's, for the copy to read.
	// copier is where a copy goes; nil draws but never copies.
	// copyKeys and pasteKeys are the copy and paste chords (chords.go).
	copyKeys, pasteKeys []string
	// apart is whether the terminal is known to send Ctrl-Shift-C apart
	// from Ctrl-C: it answered the kitty keyboard protocol
	// (tea.KeyboardEnhancementsMsg) or the query for xterm's
	// modifyOtherKeys (uv.ModifyOtherKeysEvent), or a Ctrl-Shift-C
	// arrived. Until then the keys screen says what Ctrl-C does with
	// Ctrl-Shift-C.
	apart          bool
	pressed        bool
	dragging       bool
	pressArea      area
	pressX, pressY int
	sel            *selection
	lines          []string
	content        []string
	copier         func(string)
	// treeLines is the content line of each item of the tree, for a click.
	treeLines []int
	// inputY is the screen line the input's first row was last drawn on,
	// -1 when it was not drawn.
	inputY int
	// drawn is the screen the viewport's content was last laid out for.
	drawn screen
	// filledWidth is the width the conversation's content was last laid
	// out at, for resize to tell whether it still fits.
	filledWidth int
	// note is the last thing a client action did, shown on the status line
	// until the next one.
	note string
	// status is the status line's make-up (status.go).
	status StatusConfig
	// cc is the cache segment's clock (cache.go).
	cc cacheClock
	// comp is the host's completion of the input (complete.go).
	comp completer
	// title makes the terminal's title (title.go); nil sets none.
	title func(Title) string
}

var _ tea.Model = (*Model)(nil)

// Option configures [New].
type Option func(*Model)

// WithCost sets the function that prices one model call, in US dollars;
// it feeds the session pane's total. Without it the pane shows tokens
// but no cost.
func WithCost(fn client.Cost) Option { return func(m *Model) { m.cost = fn } }

// WithExec sets how the program suspends for an external command, the
// editor Ctrl-G opens: tea.ExecProcess by default. A test with no
// program runs the command at once.
func WithExec(fn func(*exec.Cmd, tea.ExecCallback) tea.Cmd) Option {
	return func(m *Model) { m.exec = fn }
}

// WithPanelSettle sets how long a permission or question panel takes
// no answer after it opens (defaultPanelSettle).
func WithPanelSettle(d time.Duration) Option { return func(m *Model) { m.panelSettle = d } }

// WithArmedFor sets how long a second ctrl+c still exits once what the
// first one cancelled has ended (defaultArmedFor).
func WithArmedFor(d time.Duration) Option { return func(m *Model) { m.armedFor = d } }

// WithGrantOffer asks fn, for each permission out, what grant the host
// offers with an approval: the rule it would grant and whether it can
// keep it beyond the session. fn runs off the program's goroutine, once
// per call, under a context that ends after offerTimeout; until it
// answers with a rule the panel offers only "once".
func WithGrantOffer(fn func(context.Context, view.Permission) client.GrantOffer) Option {
	return func(m *Model) { m.offer = fn }
}

// WithQuestionOffer asks fn, for each open question about a call, what
// grant the host offers with an accept, as WithGrantOffer does for a
// permission. A question with no call, or that asks for a form, is not
// asked about. fn runs off the program's goroutine, once per question,
// under a context that ends after offerTimeout; until it answers with a
// rule the panel is as without it. The grant offered is for the session
// alone.
func WithQuestionOffer(fn func(context.Context, agentturn.Question) client.GrantOffer) Option {
	return func(m *Model) { m.questionOffer = fn }
}

// WithHidden has the views the model builds itself, of other sessions and
// of branches, list what the record marks hidden, as [view.WithHidden]
// does the live one.
func WithHidden() Option { return func(m *Model) { m.showHidden = true } }

// WithClock sets the clock the panel's settle and the prompt cache's
// countdown are measured on.
func WithClock(now func() time.Time) Option { return func(m *Model) { m.now = now } }

// WithHistory gives the input a history to walk with Up and Down: past,
// oldest first, and record, called with each line sent, before what it
// is is decided, so the host keeps it. The host keeps the file; the
// model keeps nothing beyond this run. record runs on the program's
// goroutine and must return promptly; nil records nothing.
func WithHistory(past []string, record func(line string)) Option {
	return func(m *Model) {
		m.hist.lines = append([]string(nil), past...)
		m.hist.at = len(m.hist.lines)
		m.hist.record = record
	}
}

// WithReasoningShown starts with every reasoning row expanded, as Ctrl-R
// with no row selected sets it; Ctrl-R still toggles it.
func WithReasoningShown() Option { return func(m *Model) { m.o.reasoning = true } }

// WithToolSummarizers sets the summarizers of the quiet runs of calls,
// by tool name.
func WithToolSummarizers(ss toolview.Summarizers) Option {
	return func(m *Model) { m.sums = maps.Clone(ss) }
}

// WithToolRenderers sets the renderers of the tools' calls, by tool
// name; a call to any other tool shows its arguments as key=value pairs.
func WithToolRenderers(rs toolview.Renderers) Option {
	return func(m *Model) { m.tools = maps.Clone(rs) }
}

// New returns the model of the agent whose session rec follows and whose
// events src gives, which sends what the user asks to act. The caller
// starts [Attach] with the program's Send; ctx is the context of every
// intent.
func New(ctx context.Context, rec client.Record, src client.Source, act client.Controller, options ...Option) *Model {
	in := textarea.New()
	in.Prompt = "> "
	in.Placeholder = "say something (ctrl+/ for keys)"
	in.ShowLineNumbers = false
	in.MaxHeight = inputMinRows // until the screen's height is known (inputMaxRows)
	in.KeyMap.InsertNewline.SetEnabled(false)
	// ctrl+v is the model's (readClipboard), so the clipboard's text
	// arrives as a tea.PasteMsg and is held to what a paste is.
	in.KeyMap.Paste.SetEnabled(false)
	in.CharLimit = 0
	in.SetStyles(inputStyles(true))
	in.Focus()
	m := &Model{
		ctx:         ctx,
		src:         src,
		act:         act,
		verified:    rec.Verified(),
		rec:         rec,
		vp:          pager{},
		in:          in,
		spinner:     spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		md:          newMarkdown(),
		rows:        &rowCache{},
		flips:       map[string]opts{},
		quietOpen:   map[string]bool{},
		turnsFolded: map[string]bool{},
		decided:     map[string]client.CallAnswer{},
		offers:      map[string]client.GrantOffer{},
		offering:    map[string]bool{},
		replied:     map[string]bool{},
		steers:      &steerQueue{},
		inputY:      -1,
		childEvery:  childRefresh,
		childLoad:   childLoadFor,
		follows:     &sync.WaitGroup{},
		exec:        tea.ExecProcess,
		now:         time.Now,
		armedFor:    defaultArmedFor,

		panelSettle: defaultPanelSettle,
	}
	for _, o := range options {
		o(m)
	}
	m.chordKeys()
	m.followCtx, m.endFollows = context.WithCancel(ctx)
	inspOpts := []inspect.Option{}
	if m.cost != nil {
		inspOpts = append(inspOpts, inspect.WithCost(m.cost))
	}
	m.insp = inspect.New(rec, inspOpts...)
	return m
}

// inputStyles are the textarea's default styles for a dark or a light
// terminal, less the background they give the line the cursor is on: the
// input is drawn on the terminal's own background, as the rest of the
// screen is.
func inputStyles(isDark bool) textarea.Styles {
	s := textarea.DefaultStyles(isDark)
	s.Focused.CursorLine = s.Focused.CursorLine.UnsetBackground()
	return s
}

// Init implements tea.Model. The textarea's styles and the markdown's
// (glamour's dark or light) depend on whether the terminal's background
// is dark, which the terminal is asked for.
// Init also asks the terminal whether it speaks xterm's modifyOtherKeys
// (see apart): Bubble Tea asks only for the kitty keyboard protocol.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, tea.RequestBackgroundColor, tea.Raw(ansi.QueryModifyOtherKeys))
}

func (m *Model) running() bool {
	return m.sent || m.moving || m.view.Turn.State == view.Running
}

// intend sends in to the controller in a command; the result comes back
// as an [intentDoneMsg] named kind.
func (m *Model) intend(kind string, in client.Intent) tea.Cmd {
	act, ctx := m.act, m.ctx
	_, run := in.(client.Prompt)
	if _, ok := in.(client.Answer); ok {
		run = true
	}
	if run {
		m.sent, m.sentFrom = true, m.view.Turn.RunID
	}
	return func() tea.Msg {
		if !m.inflight.begin() {
			return nil
		}
		defer m.inflight.end()
		return intentDoneMsg{kind: kind, run: run, err: act(ctx, in)}
	}
}

// settle reads the run's state off a new view: the sent mark goes once a
// run started after it, aborting once no run goes, and a run's error is
// shown once.
func (m *Model) settle() {
	t := m.view.Turn
	if m.sent && (t.State == view.Running || t.RunID != m.sentFrom) {
		m.sent = false
	}
	if m.aborting && !m.running() {
		m.aborting = false
	}
	if t.Err != nil && t.Err != m.runErr {
		m.runErr = t.Err
		if !errors.Is(t.Err, context.Canceled) {
			m.err = "run: " + t.Err.Error()
		}
	}
}

// ticking is whether the spinner's ticks are wanted: a run goes, or a
// call shown has work in the background, whose row spins and counts
// while nothing runs, or a followed session runs, whose banner counts.
func (m *Model) ticking() bool {
	return m.running() || anyBackground(m.shown()) || m.followGoing()
}

// spin starts the spinner's ticks when a run goes, or a call's work goes
// on in the background, and they are not coming already. They stop at
// the first tick after both.
func (m *Model) spin() tea.Cmd {
	if m.spinning || !m.ticking() {
		return nil
	}
	m.spinning = true
	return m.spinner.Tick
}

// question is the question being asked: the first a running call waits
// on that has no reply yet, or the one the person went to (askFirst). It is
// asked while the run goes, on the conversation, ahead of any permission, but
// for one whose refusal is being typed; one an answer is being typed for stays.
func (m *Model) question() (agentturn.Question, int, bool) {
	if m.frozen != nil || m.screen != screenConversation {
		return agentturn.Question{}, 0, false
	}
	if m.refusing != "" {
		return agentturn.Question{}, 0, false
	}
	for _, key := range []string{m.typingFor, m.askFirst} {
		if q, i, ok := m.openQuestion(key); ok {
			return q, i, true
		}
	}
	return m.unreplied()
}

// openQuestion is the question of the followed session with this key, while it
// is open with no reply yet.
func (m *Model) openQuestion(key string) (agentturn.Question, int, bool) {
	if key != "" && !m.replied[key] {
		for i, q := range m.view.Questions {
			if questionKeyOf(q) == key {
				return q, i, true
			}
		}
	}
	return agentturn.Question{}, 0, false
}

// questionKeyMark begins a question's key, and no permission's.
const questionKeyMark = "q\x00"

// questionKeyOf names a question: by its ID and all its panel draws of it, since
// an ID used again is another question.
func questionKeyOf(q agentturn.Question) string {
	parts := []string{q.ID, q.RunID, q.CallID, q.Elicitation.Message, q.Elicitation.URL, string(q.Elicitation.Schema)}
	if c := q.Call; c != nil {
		parts = append(parts, c.Parent, c.CallID, c.Name, string(c.Args), c.Callee)
		if c.Decision != nil {
			parts = append(parts, c.Decision.Subject)
		}
	}
	return questionKeyMark + strings.Join(parts, "\x00")
}

// offerText is what a panel shows of the grant o offers: its label, or its
// rule without one, cleaned. "" is no grant offered: there is no rule, or the
// text draws as nothing, and a key the panel does not show grants nothing.
func offerText(o client.GrantOffer) string {
	switch {
	case o.Rule == "":
		return ""
	case o.Label != "":
		return panelText(o.Label)
	}
	return panelText(o.Rule)
}

// permissionKeyOf names a permission, as questionKeyOf does a question.
func permissionKeyOf(p view.Permission) string {
	return strings.Join([]string{"p", p.CallID, p.Name, p.Args, p.Question, p.Subject, strconv.FormatBool(p.MayHaveRun)}, "\x00")
}

// asking names what waits for a key on the conversation, in its step: the line
// that an answer went away, or the question or the permission asked, being
// chosen on, having its reason or note typed or its saved grant confirmed, and
// the rule offered with it. "" for none.
func (m *Model) asking() string {
	switch {
	case m.frozen != nil || m.screen != screenConversation:
		return ""
	case m.goneRows() != nil:
		return "gone"
	}
	if q, _, ok := m.question(); ok {
		return fmt.Sprint(questionKeyOf(q), m.offers[questionKeyOf(q)], m.step())
	}
	if p, _, ok := m.pending(); ok {
		return fmt.Sprint(permissionKeyOf(p), m.offers[permissionKeyOf(p)], m.step())
	}
	return ""
}

// step names what is being done with what is asked: choosing, typing a reason or
// a note, or confirming a saved grant.
func (m *Model) step() string {
	return fmt.Sprint(m.notingQ, m.refusingQ, m.refusing, m.saving != "")
}

// mayAnswer is the one gate of an answer: what is asked now is what the last
// frame drew, whole, and there was a pause since. The Enter of a reason or a note
// needs no pause: it sends what was chosen, past this gate, on the panel whose
// field it is, while that is open.
func (m *Model) mayAnswer() bool {
	key := m.asking()
	if key == "" || key != m.seen.key {
		return false
	}
	_, _, question := m.openQuestion(m.typingFor)
	_, _, permission := m.openPermission(m.typingFor)
	return (question || permission) && m.saving == "" || m.now().Sub(m.seen.at) >= m.panelSettle
}

// tooEarly takes a key that may not answer what is asked. The pause begins
// again: a person typing a line as a panel comes may take longer over it than
// the panel's settle. The key goes on with the line in the input, if there is
// one; Enter sends nothing.
func (m *Model) tooEarly(msg tea.KeyPressMsg) tea.Cmd {
	m.seen.at = m.now()
	if msg.Code == tea.KeyEnter || m.typingFor != "" || m.asking() == "gone" || m.in.Value() == "" {
		return nil
	}
	m.in.Focus()
	cmd := m.updateInput(msg)
	m.relayout()
	return cmd
}

// unreplied is the first question of the followed session with no reply
// yet, whatever is shown.
func (m *Model) unreplied() (agentturn.Question, int, bool) {
	for i, q := range m.view.Questions {
		if !m.replied[questionKeyOf(q)] {
			return q, i, true
		}
	}
	return agentturn.Question{}, 0, false
}

// pending is the permission being asked about: the first of the ones out
// that has no answer yet, or the one whose refusal is being typed.
func (m *Model) pending() (view.Permission, int, bool) {
	if m.frozen != nil || m.screen != screenConversation {
		return view.Permission{}, 0, false
	}
	if p, i, ok := m.openPermission(m.typingFor); ok {
		return p, i, true
	}
	return m.undecided()
}

// openPermission is the permission of the followed session with this key, while
// it is out with no answer yet and no run goes.
func (m *Model) openPermission(key string) (view.Permission, int, bool) {
	if key == "" || m.running() {
		return view.Permission{}, 0, false
	}
	for i, p := range m.view.Permissions {
		if _, decided := m.decided[key]; !decided && permissionKeyOf(p) == key {
			return p, i, true
		}
	}
	return view.Permission{}, 0, false
}

// undecided is the first permission of the followed session with no
// answer yet, with no run going, whatever is shown.
func (m *Model) undecided() (view.Permission, int, bool) {
	for _, p := range m.view.Permissions {
		if p, i, ok := m.openPermission(permissionKeyOf(p)); ok {
			return p, i, true
		}
	}
	return view.Permission{}, 0, false
}

// Update implements tea.Model. After every message the cache segment's
// clock takes a step (cache.go): its countdown ticks only while it shows
// time left.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var (
		next tea.Model = m
		cmd  tea.Cmd
	)
	if _, ok := msg.(cacheTickMsg); ok {
		cmd = m.cacheTicked()
	} else {
		next, cmd = m.update(msg)
	}
	// Leaving the list by any way ends its follows.
	if m.screen != screenChildren {
		m.endChildren()
	}
	if c := m.cacheStep(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	return next, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// A program whose output is not a terminal and was given no size
		// reports 0x0 at its start: wait for a size to lay out in.
		if msg.Width <= 0 || msg.Height <= 0 {
			return m, nil
		}
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		m.in.SetWidth(max(msg.Width-4, 1))
		m.relayout()
		return m, nil
	case ModelMsg:
		m.view = msg.Model
		m.settle()
		m.syncPermissions()
		m.syncQuestions()
		m.syncAnswer()
		m.keepCursor()
		if m.screen == screenChildren {
			m.syncChildren()
		}
		tree := m.syncTree()
		m.relayout()
		return m, tea.Batch(m.wantPane(), m.spin(), m.askOffers(), tree)
	case treeMsg:
		return m, m.treeLearned(msg)
	case offerMsg:
		if m.offering[msg.key] {
			m.offers[msg.key] = msg.offer
			m.relayout()
		}
		return m, nil
	case spinner.TickMsg:
		if !m.ticking() {
			m.spinning = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		// The run line reads the spinner as it is drawn; the calls in
		// motion are in the viewport's content, laid out again for them.
		if anyMoving(m.shown()) {
			m.relayout()
		}
		return m, cmd
	case paneMsg:
		if msg.seq == m.panes.seq && msg.key == m.panes.want {
			// The panes show what the record holds: arguments,
			// outputs, reasons and text the model and tools wrote.
			lines := make([]string, len(msg.lines))
			for i, l := range msg.lines {
				lines[i] = view.Clean(l)
			}
			m.panes.have, m.panes.lines, m.panes.err = msg.key, lines, ""
			if msg.err != nil {
				m.panes.err = view.Clean(msg.err.Error())
			}
			m.relayout()
		}
		return m, nil
	case editedMsg:
		m.edited(msg)
		return m, nil
	case forksMsg:
		if msg.err != nil {
			m.err = "listing the forks: " + msg.err.Error()
		}
		if msg.session == m.view.Session {
			m.forks, m.forksOf = msg.forks, msg.session
		}
		m.relayout()
		return m, nil
	case openMsg:
		return m, m.opened(msg)
	case childrenMsg:
		return m, m.childrenRead(msg)
	case childTickMsg:
		return m, m.childrenDue(msg)
	case followMsg:
		return m, m.followed(msg)
	case continueMsg:
		m.moving = false
		m.err = ""
		if msg.err != nil {
			m.err = "continue from here: " + msg.err.Error()
		} else {
			m.dropViews()
			m.curEntry = ""
			m.noteHead(msg.entry)
			m.screen = screenConversation
		}
		m.in.Focus()
		m.relayout()
		return m, m.wantPane()
	case replyDoneMsg:
		if msg.err != nil {
			// A refusal asks the question again. An answer given without the
			// grant asked for (client.ErrNoGrant) is given, and stays so.
			if !errors.Is(msg.err, client.ErrNoGrant) {
				delete(m.replied, msg.key)
				m.saving = "" // the question is asked again, over the confirmation
			}
			m.err = "reply: " + msg.err.Error()
		}
		m.relayout()
		return m, nil
	case disarmMsg:
		return m, m.disarmLater(msg)
	case steerDoneMsg:
		if msg.err != nil {
			m.err = "steer: " + msg.err.Error()
			// The steer was not queued: give its text back to edit or
			// send again, unless something else is being typed.
			if m.in.Value() == "" {
				m.setInput(msg.text)
			}
		}
		m.relayout()
		return m, nil
	case submitDoneMsg:
		return m.submitDone(msg)
	case completedMsg:
		m.completed(msg)
		return m, nil
	case StatusMsg:
		m.relayout()
		return m, nil
	case FeedErrMsg:
		m.feedErr = msg.Stream + " stream: " + msg.Err.Error()
		m.relayout()
		return m, nil
	case intentDoneMsg:
		if msg.kind == modeKind {
			return m, m.modeDone(msg.err)
		}
		if msg.kind == "drop" {
			m.dropAnswered(msg.err)
		}
		if msg.err == nil {
			return m, nil
		}
		// A refusal: nothing was started. The answers given have to be
		// given again, and the sent mark goes; the answers otherwise
		// stay until the view stops listing their permissions
		// (syncPermissions), since it lags the run's start.
		if msg.run {
			m.sent = false
			clear(m.decided)
		}
		if msg.kind == "abort" {
			m.aborting = false
		}
		if m.refusing != "" {
			// The reason being typed goes, as Esc would drop it, and the
			// draft the input held comes back. The rest of it is no answer.
			m.dropAnswerText("")
		}
		m.err = msg.kind + ": " + msg.err.Error()
		m.in.Focus()
		m.relayout()
		return m, m.wantPane()
	case tea.ColorProfileMsg:
		m.md.profile = msg.Profile
		m.md.gen++ // the colors drawn change: the row cache must not keep them
		m.relayout()
		return m, nil
	case tea.KeyboardEnhancementsMsg:
		m.apart = m.apart || msg.SupportsKeyDisambiguation()
		return m, nil
	case uv.ModifyOtherKeysEvent:
		// The answer to the query Init sends. Any answer, whatever mode it
		// reports, says the terminal speaks modifyOtherKeys, which Bubble
		// Tea turns on (mode 2) as it renders: the query may well be
		// answered before that, with mode 0. A terminal without it does
		// not answer. Bubble Tea passes the event through untranslated.
		m.apart = true
		return m, nil
	case tea.BackgroundColorMsg:
		m.in.SetStyles(inputStyles(msg.IsDark()))
		m.md.setDark(msg.IsDark())
		m.relayout()
		return m, nil
	case tea.MouseMsg:
		if _, ok := msg.(tea.MouseClickMsg); ok {
			// A press goes on to other things, as a key does: the
			// confirmation goes, and so does the armed exit.
			if m.saving != "" {
				m.saving = ""
				m.relayout()
			}
			m.disarmQuit()
		}
		return m, m.mouse(msg)
	case InterruptMsg:
		return m.interrupt()
	case tea.PasteMsg:
		m.clearSelection()
		if msg.Content == "" && m.pasteAttach != nil {
			// A terminal's paste with no text: the clipboard may hold
			// an image, which no terminal pastes.
			return m, m.pasteAttachment(nil)
		}
		return m, m.paste(msg)
	case attachMsg:
		return m, m.attached(msg)
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+shift+c" {
			m.apart = true
		}
		// A copy chord (chords.go) copies the selection and drops it; with
		// none drawn it does nothing. Ctrl+c with a selection drawn copies
		// it too, as a desktop's copy does, and drops it, so the next ctrl+c
		// is the interrupt again. Any other key drops the selection.
		if m.isCopyKey(msg) || (m.selected() && msg.String() == "ctrl+c") {
			if m.selected() {
				m.copySelection()
				m.relayout()
			}
			return m, nil
		}
		m.clearSelection()
		if msg.String() != "ctrl+c" {
			m.disarmQuit()
		}
		return m.key(msg)
	}
	return m, m.updateInput(msg)
}

// syncQuestions forgets replies and offers for questions the view no longer
// lists, and the question gone to once it is not listed.
func (m *Model) syncQuestions() {
	if len(m.replied) == 0 && len(m.offering) == 0 && m.askFirst == "" {
		return
	}
	open := map[string]bool{}
	for _, q := range m.view.Questions {
		open[questionKeyOf(q)] = true
	}
	for key := range m.replied {
		if !open[key] {
			delete(m.replied, key)
		}
	}
	for key := range m.offering {
		if strings.HasPrefix(key, questionKeyMark) && !open[key] {
			delete(m.offering, key)
			delete(m.offers, key)
		}
	}
	if !open[m.askFirst] {
		m.askFirst = ""
	}
}

// syncAnswer drops the reason or the note being typed once the question or the
// permission it is for is no longer open (it was answered elsewhere, its call
// gave up, a run took it away), and says so in a line. The text is that one's
// alone: it does not go to another, nor to the agent.
func (m *Model) syncAnswer() {
	if _, _, asked := m.unreplied(); asked {
		m.saving = "" // the confirmation was another panel's
	}
	what, open := "", false
	switch {
	case m.refusing != "":
		what = "permission"
		_, _, open = m.openPermission(m.typingFor)
	case m.refusingQ || m.notingQ:
		what = "question"
		_, _, open = m.openQuestion(m.typingFor)
	default:
		return
	}
	if open {
		return
	}
	m.dropAnswerText(", the " + what + " went away")
}

// dropAnswerText drops the reason or the note being typed, and has a line say
// so, and why, which Enter or Esc ends.
func (m *Model) dropAnswerText(why string) {
	m.gone = "nothing was sent" + why
	if strings.TrimSpace(m.in.Value()) != "" {
		m.gone = "what you typed was not sent" + why
	}
	m.refusing, m.refusingQ, m.notingQ = "", false, false
	m.endAnswerText()
}

// goneRows is the line that an answer went away, which holds the keyboard, as it
// is drawn on the conversation: the key that ends it first, on as many rows as it
// takes, and short where there are not as many. The status, a row of the
// conversation and the run line are left, but for the run line when it is that or
// no line at all. nil where there is no room even so: then nothing is held.
func (m *Model) goneRows() []string {
	if m.gone == "" || m.frozen != nil || m.screen != screenConversation {
		return nil
	}
	room := m.height - m.statusRowsUsed() - 2
	if line := wrap("enter to go on: "+m.gone, max(m.width, 1)); lipgloss.Height(line) <= room && m.width >= 20 {
		return strings.Split(line, "\n")
	}
	short := []string{"enter: not sent"}
	if m.width < len(short[0]) {
		short = []string{"enter:", "not sent"}
	}
	if m.width < len("not sent") || len(short) > room+1 {
		return nil
	}
	return short
}

// errRows is what stands over the run line: that an answer went away, else the
// last error, a row; nil for neither.
func (m *Model) errRows() []string {
	line := m.gone
	if rows := m.goneRows(); rows != nil {
		return rows
	} else if line == "" || m.frozen == nil && m.screen == screenConversation {
		line = m.err
	}
	if line == "" {
		return nil
	}
	// An error's text is a provider's, a tool's or a controller's.
	return []string{truncate(view.CleanLine(line), m.width)}
}

// syncPermissions forgets answers and offers for calls no longer out:
// the permission came back, or the run moved on. A question's offer is
// syncQuestions' to forget.
func (m *Model) syncPermissions() {
	if len(m.decided) == 0 && len(m.offering) == 0 {
		return
	}
	out := map[string]bool{}
	for _, p := range m.view.Permissions {
		out[permissionKeyOf(p)] = true
	}
	for key := range m.decided {
		if !out[key] {
			delete(m.decided, key)
		}
	}
	for key := range m.offering {
		if !strings.HasPrefix(key, questionKeyMark) && !out[key] {
			delete(m.offering, key)
			delete(m.offers, key)
		}
	}
	if !out[m.saving] {
		m.saving = ""
	}
}

// offerTimeout bounds the host's answer to what grant it offers for a
// permission or a question: past it, the panel offers only "once".
const offerTimeout = 2 * time.Second

// offerMsg is the grant the host offers for the permission or the question
// of this key.
type offerMsg struct {
	key   string
	offer client.GrantOffer
}

// askOffers asks the host, off the program's goroutine, for the grant it
// offers for each permission out, and each open question about a call,
// that it has not been asked about. The panel shows the keys of a grant
// once an answer with a rule is in.
func (m *Model) askOffers() tea.Cmd {
	var cmds []tea.Cmd
	ask := func(key string, offer func(context.Context) client.GrantOffer) {
		if m.offering[key] {
			return
		}
		m.offering[key] = true
		ctx := m.ctx
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(ctx, offerTimeout)
			defer cancel()
			return offerMsg{key: key, offer: offer(ctx)}
		})
	}
	if fn := m.offer; fn != nil {
		for _, p := range m.view.Permissions {
			ask(permissionKeyOf(p), func(ctx context.Context) client.GrantOffer { return fn(ctx, p) })
		}
	}
	if fn := m.questionOffer; fn != nil {
		for _, q := range m.view.Questions {
			// A form cannot be accepted here, so there is no yes to add to.
			if q.Call != nil && !asksForForm(q) {
				ask(questionKeyOf(q), func(ctx context.Context) client.GrantOffer { return fn(ctx, q) })
			}
		}
	}
	return tea.Batch(cmds...)
}

// InterruptMsg is an interrupt from outside the terminal, SIGINT or
// SIGTERM: it does what Ctrl-C does with nothing selected — a signal
// always interrupts, never copies. The host turns the program's own
// signal handling off (tea.WithoutSignalHandler) and sends this
// instead, since bubbletea's ends the program with an error and no
// abort.
type InterruptMsg struct{}

// Settle waits until the controller has answered every intent the model
// sent, or timeout, and reports whether it did. A host calls it after
// the program ends and before its abort at exit, so an intent still in
// flight (a steer typed just before the quit) lands first and the abort
// reaches the run it starts. Only intents whose commands started are
// waited for: a command the program never ran (one it dropped as it
// quit) sends nothing, and from this call on no command sends anything.
// The timeout bounds the wait for a controller slow to answer.
func (m *Model) Settle(timeout time.Duration) bool {
	m.inflight.close()
	done := make(chan struct{})
	go func() { m.inflight.wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// Drain waits until the controller has answered every intent the model
// sent and the source reports no run going, or timeout, and reports
// whether both happened. A host calls it after the program ends and the
// run was aborted, before it closes the store the run is writing its end
// to. Call it only once the program has stopped sending messages to the
// model.
func (m *Model) Drain(timeout time.Duration) bool {
	start := time.Now()
	// A follow reads the store, which the host closes after this, so
	// they are cancelled now and waited for last, within what is left of
	// the timeout: a follower that does not heed its context must not
	// hold the exit.
	m.endFollows()
	defer func() {
		gone := make(chan struct{})
		go func() { m.follows.Wait(); close(gone) }()
		select {
		case <-gone:
		case <-time.After(timeout - time.Since(start)):
		}
	}()
	if !m.Settle(timeout) {
		return false
	}
	deadline := time.After(timeout - time.Since(start))
	for m.src.State().Running {
		select {
		case <-deadline:
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
	return true
}

func (m *Model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// A's confirmation of a saved grant goes on any key but Enter, before
	// anything else reads the key: a key the client takes first (Tab, Esc
	// closing a pane, a screen's key) does what it does and cancels it,
	// and one that reaches the panel only cancels it.
	unsaved := false
	if m.saving != "" && msg.Code != tea.KeyEnter {
		m.saving, unsaved = "", true
		m.relayout()
	}
	if isKeysKey(msg) {
		if m.screen == screenKeys {
			m.screen = screenConversation
		} else {
			m.screen = screenKeys
		}
		m.relayout()
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		// On the list of children ctrl+c closes it, and cancels nothing.
		if m.screen == screenChildren {
			m.disarmQuit()
			return m, m.closeChildren()
		}
		// In a view of another session ctrl+c leaves it, and cancels
		// nothing of the followed one.
		if m.frozen != nil && m.frozen.other {
			m.disarmQuit()
			if m.screen != screenConversation {
				m.screen = screenConversation
				m.relayout()
				return m, nil
			}
			return m, m.up()
		}
		return m.interrupt()
	case "ctrl+x":
		if m.screen == screenChildren {
			return m, m.closeChildren()
		}
		return m, m.openChildren()
	case "shift+tab":
		// The mode is the followed session's: changing it from a view of
		// another would not be seen.
		if m.frozen != nil && m.frozen.other {
			m.setNote("the mode is the main session's: esc first")
			return m, nil
		}
		return m, m.intend(modeKind, client.NextMode{})
	case "ctrl+t":
		if m.screen == screenTree {
			m.screen = screenConversation
		} else {
			m.screen, m.treeCur = screenTree, 0
			for i, it := range m.treeItems() {
				if it.branch && it.leaf == m.view.Leaf {
					m.treeCur = i
				}
			}
			m.relayout()
			return m, m.listForks()
		}
		m.relayout()
		return m, nil
	case "pgup":
		m.vp.PageUp()
		return m, nil
	case "pgdown":
		m.vp.PageDown()
		return m, nil
	case "ctrl+up":
		m.vp.ScrollUp(1)
		return m, nil
	case "ctrl+down":
		m.vp.ScrollDown(1)
		return m, nil
	case "ctrl+home":
		m.vp.GotoTop()
		return m, nil
	case "ctrl+end":
		m.vp.GotoBottom()
		return m, nil
	case "ctrl+r":
		m.toggle(opts{reasoning: true})
		return m, nil
	case "ctrl+o":
		m.toggle(opts{output: true})
		return m, nil
	case "ctrl+s":
		m.toggle(opts{sent: true})
		return m, nil
	}
	switch m.screen {
	case screenTree:
		return m.treeKey(msg)
	case screenKeys:
		return m.keysKey(msg)
	case screenChildren:
		return m.childrenKey(msg)
	}
	if m.asking() == "gone" {
		// Enter or Esc ends the line, and does nothing else; no other key
		// does anything.
		if !m.mayAnswer() || msg.Code != tea.KeyEnter && msg.Code != tea.KeyEscape {
			return m, m.tooEarly(msg)
		}
		m.gone = ""
		m.relayout()
		return m, nil
	}
	if m.frozen == nil {
		if cmd, ok := m.completionKey(msg); ok {
			return m, cmd
		}
	}
	switch msg.String() {
	case "tab":
		return m, m.cyclePane()
	case "ctrl+p":
		return m, m.moveCursor(-1)
	case "ctrl+n":
		return m, m.moveCursor(1)
	case "ctrl+b":
		return m, m.continueFrom(m.cursorEntry())
	case "ctrl+l":
		return m, m.jumpResult()
	}
	// Esc gives up an open that waits, whatever view is shown, and nothing
	// else: the next one goes up.
	if msg.String() == "esc" && m.cancelOpening() {
		m.relayout()
		return m, nil
	}
	if m.frozen != nil {
		switch msg.String() {
		case "esc":
			return m, m.up()
		case "c":
			if m.curEntry != "" {
				return m, m.continueFrom(m.cursorEntry())
			}
			return m, m.continueFrom(m.frozen.model.Leaf)
		}
		return m, nil // read only: the input is off
	}
	if msg.String() == "esc" && (m.curEntry != "" || m.pane != paneNone) {
		m.curEntry, m.pane, m.panes = "", paneNone, paneState{}
		m.relayout()
		return m, nil
	}
	if msg.String() == "ctrl+g" {
		return m, m.editInput()
	}
	if unsaved {
		return m, nil // it left the confirmation, and that is all it does
	}
	if m.box.cut && m.typingFor == "" && (msg.String() == "up" || msg.String() == "down") {
		m.readPanel(msg.String() == "down")
		return m, nil
	}
	// What goes on to a reason or a note is no answer until Enter.
	if text := m.typingFor != "" && (msg.Code != tea.KeyEnter || isNewlineKey(msg)); !text && m.asking() != "" && !m.mayAnswer() {
		return m, m.tooEarly(msg)
	}
	if m.isPasteKey(msg) {
		return m, m.pasteAttachment(readClipboard)
	}
	if q, _, ok := m.question(); ok {
		return m.questionKey(msg, q)
	}
	if p, _, ok := m.pending(); ok {
		return m.permissionKey(msg, p)
	}
	if isNewlineKey(msg) {
		return m, m.newline()
	}
	if msg.Code == tea.KeyEnter {
		return m.send()
	}
	if cmd, ok := m.walkHistory(msg); ok {
		return m, cmd
	}
	return m, m.updateInput(msg)
}

// readClipboard reads the system clipboard, as the textarea's own ctrl+v
// did, and hands its text back as a tea.PasteMsg: the read takes a
// command (xclip, wl-paste, pbpaste), and the person may have left the
// conversation by the time it answers, so the text goes through paste,
// which puts it in the input only while the input is on screen. A
// clipboard that cannot be read pastes nothing, as before. It runs in
// the paste's tea.Cmd, after the host's paste function found nothing
// that is not text (pasteAttachment).
func readClipboard() tea.Msg {
	s, err := clipboard.ReadAll()
	if err != nil || s == "" {
		return nil
	}
	return tea.PasteMsg{Content: s}
}

// newline breaks the input's line at the cursor, as a pasted line break
// does: through the paste path, which replaces a selection and is not
// held to the textarea's MaxHeight lines, as its own newline key is.
func (m *Model) newline() tea.Cmd { return m.updateInput(tea.PasteMsg{Content: "\n"}) }

// paste puts a paste in the input where a typed key would reach it: on
// the conversation and not read only. A paste is never a y or an n: while
// a question or a permission waits for one the input is blurred and takes
// nothing, until a refusal's reason is being typed.
func (m *Model) paste(msg tea.PasteMsg) tea.Cmd {
	if !m.typing() || m.asking() == "gone" {
		return nil
	}
	return m.updateInput(msg)
}

// permissionKey handles a key while a permission is asked: y approves
// this call; a approves it with a grant of the rule the host offers for
// the session, when the host offers one, and A asks to confirm the grant
// saved beyond the session, which Enter then makes and any other key
// drops, so one slip saves no rule; n starts a refusal that lets the run
// go on and s one that stops it, whose optional reason is typed in the
// input, and Enter then refuses with it. The keys are dax's REPL's (a
// and A always, n continues, s stops), so the fronts agree; on a
// question's panel a is "allow with a note".
func (m *Model) permissionKey(msg tea.KeyPressMsg, p view.Permission) (tea.Model, tea.Cmd) {
	if m.refusing != "" {
		if isNewlineKey(msg) {
			return m, m.newline()
		}
		switch msg.Code {
		case tea.KeyEnter:
			reason := strings.TrimSpace(m.in.Value())
			verdict := m.refusing
			m.endAnswerText()
			m.refusing = ""
			return m.decide(p, client.CallAnswer{Verdict: verdict, Reason: reason})
		case tea.KeyEscape:
			m.endAnswerText()
			m.refusing = ""
			m.relayout()
			return m, nil
		}
		return m, m.updateInput(msg)
	}
	key := permissionKeyOf(p)
	offer := m.offers[key]
	if m.saving == key {
		// The confirmation of a saved grant: Enter makes it, any other
		// key goes back to the panel, answering nothing.
		m.saving = ""
		if msg.Code == tea.KeyEnter && offerText(offer) != "" && offer.Saved {
			return m.decide(p, client.CallAnswer{Verdict: client.VerdictApprove, Grant: client.GrantSaved, Rule: offer.Rule})
		}
		m.relayout()
		return m, nil
	}
	switch msg.String() {
	case "y", "Y":
		return m.decide(p, client.CallAnswer{Verdict: client.VerdictApprove})
	case "a":
		if offerText(offer) != "" {
			return m.decide(p, client.CallAnswer{Verdict: client.VerdictApprove, Grant: client.GrantSession, Rule: offer.Rule})
		}
	case "A":
		if offerText(offer) != "" && offer.Saved {
			m.saving = key
			m.relayout()
		}
	case "n", "N":
		m.refusing = client.VerdictRefuse
		m.beginAnswerText(key)
		m.relayout()
	case "s", "S":
		m.refusing = client.VerdictStop
		m.beginAnswerText(key)
		m.relayout()
	}
	return m, nil
}

// questionKey handles a key while a question is asked, as permissionKey
// does a permission's: y allows, f, when the host offers a rule for the
// question, allows with a grant of it for the session, a starts an allow
// with a note, n starts a refusal whose optional reason is typed, Enter
// sends either and Esc goes back. a is not the grant's key here, since it
// is the note's. The note, either way, is the answer's Note: the user's
// words, which reach the model with a call's answer and the record. A
// question with a form to fill ([agenttool.Elicitation]'s Schema) can
// only be refused here: the client has no form to fill it with.
func (m *Model) questionKey(msg tea.KeyPressMsg, q agentturn.Question) (tea.Model, tea.Cmd) {
	if m.refusingQ || m.notingQ {
		if isNewlineKey(msg) {
			return m, m.newline()
		}
		switch msg.Code {
		case tea.KeyEnter:
			note := strings.TrimSpace(m.in.Value())
			action := agenttool.ActionDecline
			if m.notingQ {
				action = agenttool.ActionAccept
			}
			m.endAnswerText()
			m.refusingQ, m.notingQ = false, false
			return m.reply(q, client.Reply{Answer: agenttool.Answer{Action: action, Note: note, By: agenttool.ByHuman}})
		case tea.KeyEscape:
			m.endAnswerText()
			m.refusingQ, m.notingQ = false, false
			m.relayout()
			return m, nil
		}
		return m, m.updateInput(msg)
	}
	switch msg.String() {
	case "esc":
		// Leaves the question gone to, open, for the first in order.
		m.askFirst = ""
		m.relayout()
	case "y", "Y":
		if !asksForForm(q) {
			return m.reply(q, client.Reply{Answer: agenttool.Answer{Action: agenttool.ActionAccept, By: agenttool.ByHuman}})
		}
	case "f":
		// The panel's own condition for showing the key (questionChoices).
		if o := m.offers[questionKeyOf(q)]; q.Call != nil && !asksForForm(q) && offerText(o) != "" {
			return m.reply(q, client.Reply{Answer: agenttool.Answer{Action: agenttool.ActionAccept, By: agenttool.ByHuman}, Grant: client.GrantSession, Rule: o.Rule})
		}
	case "a", "A":
		if !asksForForm(q) {
			m.notingQ = true
			m.beginAnswerText(questionKeyOf(q))
			m.relayout()
		}
	case "n", "N":
		m.refusingQ = true
		m.beginAnswerText(questionKeyOf(q))
		m.relayout()
	}
	return m, nil
}

// asksForForm reports whether q asks for a form, which this client cannot
// fill.
func asksForForm(q agentturn.Question) bool { return len(q.Elicitation.Schema) > 0 }

// reply sends the reply in to q. The call that asked goes on at once, so
// nothing waits on it here; the panel moves to the next question.
func (m *Model) reply(q agentturn.Question, in client.Reply) (tea.Model, tea.Cmd) {
	in.ID = q.ID
	key := questionKeyOf(q)
	m.replied[key] = true
	m.askFirst = ""
	m.err = ""
	m.relayout()
	act, ctx := m.act, m.ctx
	return m, func() tea.Msg {
		if !m.inflight.begin() {
			return nil
		}
		defer m.inflight.end()
		return replyDoneMsg{key: key, err: act(ctx, in)}
	}
}

// decide records the answer a to the permission p, and once every
// permission out has one, sends them all.
func (m *Model) decide(p view.Permission, a client.CallAnswer) (tea.Model, tea.Cmd) {
	a.CallID = p.CallID
	m.decided[permissionKeyOf(p)] = a
	if _, _, more := m.pending(); more {
		m.relayout()
		return m, nil
	}
	var answers []client.CallAnswer
	for _, p := range m.view.Permissions {
		answers = append(answers, m.decided[permissionKeyOf(p)])
	}
	m.err = ""
	cmd := m.intend("answer", client.Answer{Calls: answers})
	m.relayout()
	return m, tea.Batch(cmd, m.spin())
}

// send takes the input: what the submit function makes of it, or without
// one a prompt when idle and a steer while a run goes.
func (m *Model) send() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.in.Value())
	if text == "" {
		return m, nil
	}
	m.in.Reset()
	m.hist.sent(text)
	if m.submit != nil {
		return m.submitted(text)
	}
	item := openresponses.UserMessage(Content(text, m.atts.in(text))...)
	m.err = ""
	if m.running() {
		m.relayout()
		return m, m.steer(text, agentturn.QueueSteer, item)
	}
	cmd := m.prompt(item)
	m.relayout()
	return m, cmd
}

// relayout sizes the parts and refills the viewport, keeping it at the
// bottom if it was there.
func (m *Model) relayout() { m.layoutParts(true) }

// resize sizes the parts and keeps the viewport's content when nothing it
// is drawn from has changed: a key in the input changes only how tall the
// input is, and laying the whole conversation out again for it costs
// what the session's length costs. The conversation's content is filled
// again when it was last filled at another width, or on another screen.
func (m *Model) resize() { m.layoutParts(false) }

// layoutParts sizes the parts and, with fill or when the content on hand
// was not laid out for this screen and width, refills the viewport.
func (m *Model) layoutParts(fill bool) {
	if !m.ready {
		return
	}
	atBottom := m.vp.AtBottom() || m.drawn != m.screen
	if m.drawn == screenConversation && m.screen != screenConversation {
		m.convOff, m.convBottom = m.vp.YOffset(), m.vp.AtBottom()
	}
	pane := m.paneLines()
	rows := inputRowsUsed(m.in.Value(), m.in.Width())
	m.in.MaxHeight = m.inputMaxRows()
	visible := min(rows, m.in.MaxHeight)
	m.in.SetHeight(visible)
	used := 3 // the run line and the blank over it, the hint the input's place takes
	if m.typing() {
		used = 2 + 1 + visible + 2 // the run line and the blank over it, the buffer, the input's rows, its bars
	}
	used += m.statusRowsUsed()
	if m.screen == screenConversation {
		used += len(pane)
	}
	used += len(m.errRows())
	used += len(m.openLines()) + len(m.queuedLines()) + len(m.submitLines()) + len(m.completionLines())
	// The panel leaves the conversation a row. Tight, it leaves the status, the
	// run line, the error's and, for a reason or a note, the input's.
	tight := m.statusRowsUsed() + 1 + len(m.errRows())
	if m.typingFor != "" {
		tight += visible
	}
	m.fitPanel(m.height-used-1, m.height-tight-1)
	if m.box.tight {
		used = tight
	}
	used += len(m.box.lines)
	m.vp.SetWidth(m.width)
	m.vp.SetHeight(max(m.height-used, 1))
	if !fill && m.screen == screenConversation && m.drawn == m.screen && m.filledWidth == m.width {
		if atBottom {
			m.vp.GotoBottom()
		}
		return
	}
	if m.screen == screenKeys {
		m.setContent(wrap(renderKeys(m.copyKeys, m.pasteKeys, m.apart), max(m.width, 10)))
		if m.drawn != m.screen {
			m.vp.GotoTop()
		}
		m.drawn = m.screen
		return
	}
	if m.screen == screenTree {
		content, line, lines := m.renderTree()
		m.setContent(content)
		m.treeLines = lines
		m.reveal = false
		m.showLine(line, 1)
		m.drawn = m.screen
		return
	}
	if m.screen == screenChildren {
		content, line := m.renderChildren()
		m.setContent(content)
		m.reveal = false
		// Scrolled to the cursor when it moves, not at each refresh, so
		// the wheel's scroll stays.
		if m.drawn != m.screen {
			m.vp.GotoTop()
		}
		if line != m.childLine {
			m.childLine = line
			m.showLine(line, 1)
		}
		m.drawn = m.screen
		return
	}
	ask := asksOf(m.shown(), m.offers)
	ask.now, ask.timeout = m.now(), m.callTimeout
	ask.pal, ask.origin = m.pal, m.origin
	content, spans := renderRows(m.shown(), m.o, m.flips, m.tools, m.width, m.curEntry, m.spinner.View(), m.md, ask, m.outlineState(), m.rows)
	m.setContent(content)
	m.spans = spans
	m.filledWidth = m.width
	switch {
	case m.reveal && m.curEntry != "":
		for _, sp := range spans {
			if sp.entry == m.curEntry {
				m.showLine(sp.start, sp.height)
			}
		}
	case atBottom:
		m.vp.GotoBottom()
	}
	m.reveal = false
	m.drawn = m.screen
	_, _, asking := m.question()
	_, _, permitting := m.pending()
	if (asking && !m.refusingQ && !m.notingQ) || (!asking && permitting && m.refusing == "") {
		m.in.Blur()
	} else {
		m.in.Focus()
	}
}

// setContent fills the viewport and keeps its lines, for a selection on
// them to copy. The content is split once, and the viewport and the
// selection share the lines: neither changes them.
func (m *Model) setContent(s string) {
	lines := strings.Split(s, "\n")
	m.vp.SetContentLines(lines)
	m.content = lines
}

// showLine scrolls the viewport so lines line..line+height-1 are visible,
// as far as the viewport is tall enough to show them.
func (m *Model) showLine(line, height int) {
	switch {
	case line < m.vp.YOffset():
		m.vp.SetYOffset(line)
	case line+height > m.vp.YOffset()+m.vp.Height():
		m.vp.SetYOffset(min(line, line+height-m.vp.Height()))
	}
}

// panelRows is how many rows one field of a panel (a question, what it
// is about, an address) takes at most.
const panelRows = 3

// panelText is a panel's field as drawn: cleaned (view.Clean), and each
// run of white space, newlines and tabs among it, one space, so a run of
// spaces cannot push the tail of a command past the panel's cut.
func panelText(s string) string { return strings.Join(strings.Fields(view.Clean(s)), " ") }

// cutMark ends a field the panel cut: the conversation's row of the
// call has the whole of it under ctrl+o.
const cutMark = "… (ctrl+o)"

// panelField is a panel's field on rows of its own: a newline, label
// and s (one line, from panelText) wrapped to width under a
// two-column indent, the rows it wraps onto indented four, so none
// reads as a field of the panel's own, and cut to panelRows rows, so
// the panel leaves the input its place however long the field is.
func panelField(label, s string, width int) string {
	ls := strings.Split(wrap(label+s, max(width-4, 6)), "\n")
	for i := range ls {
		ls[i] = strings.TrimRight(ls[i], " ")
	}
	if len(ls) > panelRows {
		ls = ls[:panelRows]
		ls[panelRows-1] = truncate(ls[panelRows-1], max(width-4-lipgloss.Width(cutMark), 5)) + cutMark
	}
	return "\n  " + strings.Join(ls, "\n    ")
}

// cutField is s (one line) cut to about panelRows rows of width, for a
// field inside a panel's line.
func cutField(s string, width int) string {
	n := panelRows * max(width-4, 6)
	if lipgloss.Width(s) <= n {
		return s
	}
	return truncate(s, n-lipgloss.Width(cutMark)) + cutMark
}

// feedNote prefixes the status line when a stream stopped.
func feedNote(feedErr string) string {
	if feedErr == "" {
		return ""
	}
	return "FEED STOPPED (" + feedErr + "), quit and resume the session | "
}

func itoa(n int) string { return strconv.Itoa(n) }

// View implements tea.Model. The program takes the whole screen and
// reports the mouse, motion with a button down included, for selecting,
// and titles the window when the host makes a title.
func (m *Model) View() tea.View {
	v := tea.NewView(m.frame())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = m.windowTitle()
	return v
}

// frame is the screen's content.
//
// It changes nothing but the notes of what it drew: m.lines, m.inputY and
// m.seen, the panel whose choices are on the screen.
func (m *Model) frame() string {
	seen := ""
	defer func() {
		if seen != m.seen.key {
			m.seen.key, m.seen.at = seen, m.now()
		}
	}()
	if !m.ready {
		return "starting..."
	}
	state, now := turnState(m.view, m.sent || m.moving, m.aborting), time.Now()
	top, bottom := m.statusRows(state, now)
	var parts []string
	if top != "" {
		parts = append(parts, top)
	}
	parts = append(parts, m.vp.View())
	inputY := -1
	if m.screen == screenConversation && !m.box.tight {
		parts = append(parts, m.paneLines()...)
	}
	parts = append(parts, m.box.lines...)
	for _, row := range m.errRows() {
		parts = append(parts, errStyle.Render(row))
	}
	// What is asked is drawn when the parts so far, which end with its choices,
	// are on the screen.
	key, rows := m.asking(), strings.Count(strings.Join(parts, "\n"), "\n")+1
	if key == m.box.key && (m.box.whole || key == "gone") && rows <= m.height {
		seen = key
	}
	if !m.box.tight {
		parts = append(parts, "") // keeps the run line off what is above it
	}
	if key != "gone" || rows < m.height { // the line that holds the keyboard goes before it
		parts = append(parts, runLine(m.pal, shownState(state, m.view, m.live()), runPhase(m.view), runFigures(m.view, state, now), m.spinner.View(), m.openCount(true), m.width))
	}
	if !m.box.tight {
		// What is open stays under the run line, whatever has scrolled.
		parts = append(parts, m.openLines()...)
		// What waits to join the conversation sits under the run it waits
		// on, over the input it was typed in.
		parts = append(parts, m.queuedLines()...)
		// What the submit function has not answered, and its last reply,
		// sit over the input too: neither is on the record.
		parts = append(parts, m.submitLines()...)
		// The host's completions of the word being typed sit just over it.
		parts = append(parts, m.completionLines()...)
	}
	switch {
	case m.box.tight:
		if m.typingFor != "" {
			inputY = strings.Count(strings.Join(parts, "\n"), "\n") + 1
			parts = append(parts, m.in.View())
		}
	case m.screen == screenTree:
		parts = append(parts, dimStyle.Render(truncate("tree: esc back, up/down select, enter view the branch, c continue from here", m.width)))
	case m.screen == screenKeys:
		parts = append(parts, dimStyle.Render(truncate("keys: esc, q or ctrl+/ back; pgup/pgdn scroll", m.width)))
	case m.screen == screenChildren:
		parts = append(parts, dimStyle.Render(truncate(m.childrenHint(), m.width)))
	case m.frozen != nil && m.frozen.other:
		parts = append(parts, dimStyle.Render(truncate("read only: esc back, tab detail", m.width)))
	case m.frozen != nil:
		parts = append(parts, dimStyle.Render(truncate("read only: esc back to the live session, c continue from here, tab detail", m.width)))
	default:
		bar := dimStyle.Render(strings.Repeat("─", max(m.width, 1)))
		// A blank line keeps the input off the run line. The input
		// starts under the bar, below every line so far.
		parts = append(parts, "")
		inputY = strings.Count(strings.Join(parts, "\n"), "\n") + 2
		parts = append(parts, bar, m.in.View(), bar)
	}
	if bottom != "" {
		parts = append(parts, bottom)
	}
	m.inputY = inputY
	s := strings.Join(parts, "\n")
	// The frame's lines, for a selection's copy to read; the selection is
	// drawn over them without changing the text.
	m.lines = strings.Split(s, "\n")
	if m.sel != nil {
		s = strings.Join(m.markSelection(m.lines), "\n")
	}
	return s
}

// typing is whether the input line is shown, between its bars: not on the
// tree or the keys, nor on a read-only view, whose last line is a hint
// instead.
func (m *Model) typing() bool {
	return m.screen == screenConversation && m.frozen == nil
}

// updateInput edits the input and then lays the screen out again. The
// textarea is given its full height first, so its own scroll follows the
// cursor while the key is applied; relayout shrinks the box to what the
// value actually needs. Whatever the message put in (a typed key, a
// paste, ctrl+v's read of the clipboard) then loses its bidi controls
// (dropBidi).
func (m *Model) updateInput(msg tea.Msg) tea.Cmd {
	m.in.MaxHeight = m.inputMaxRows()
	m.in.SetHeight(m.in.MaxHeight)
	var cmd tea.Cmd
	m.in, cmd = m.in.Update(msg)
	m.dropBidi()
	m.resize()
	return tea.Batch(cmd, m.askCompletion())
}

// inputRowsUsed is how many screen rows the input needs for value at
// width columns: each logical line contributes its soft-wrapped rows. A
// pasted value keeps its newlines, so blank input is one row and a
// four-line paste is four rows (more when a line wraps). A value ending
// in a newline ends on an empty row, where the cursor sits after a line
// break, so the lines are split on the newline, as the textarea keeps
// them, and not taken by strings.Lines, which has no row after the last.
func inputRowsUsed(value string, width int) int {
	rows := 0
	for line := range strings.SplitSeq(value, "\n") {
		rows += wrapRows([]rune(line), width)
	}
	return max(rows, 1)
}

// wrapRows counts the rows wrap admits for one logical line.
func wrapRows(runes []rune, width int) int { return len(wrapLine(runes, width)) }

// wrapLine is the rows one logical line soft-wraps into, with the same
// algorithm the textarea applies. It is a copy of the unexported wrap
// function in charm.land/bubbles/v2@v2.2.1's textarea package (the same
// as bubbles v1.0.0's); bubbles exposes nothing better, so keep this in
// step when bubbles is upgraded.
func wrapLine(runes []rune, width int) [][]rune {
	var (
		lines  = [][]rune{{}}
		word   []rune
		row    int
		spaces int
	)
	for _, r := range runes {
		if unicode.IsSpace(r) {
			spaces++
		} else {
			word = append(word, r)
		}

		if spaces > 0 {
			if uniseg.StringWidth(string(lines[row]))+uniseg.StringWidth(string(word))+spaces > width {
				row++
				lines = append(lines, []rune{})
				lines[row] = append(lines[row], word...)
				lines[row] = append(lines[row], repeatSpaces(spaces)...)
				spaces = 0
				word = nil
			} else {
				lines[row] = append(lines[row], word...)
				lines[row] = append(lines[row], repeatSpaces(spaces)...)
				spaces = 0
				word = nil
			}
		} else {
			lastCharLen := runewidth.RuneWidth(word[len(word)-1])
			if uniseg.StringWidth(string(word))+lastCharLen > width {
				if len(lines[row]) > 0 {
					row++
					lines = append(lines, []rune{})
				}
				lines[row] = append(lines[row], word...)
				word = nil
			}
		}
	}

	if uniseg.StringWidth(string(lines[row]))+uniseg.StringWidth(string(word))+spaces >= width {
		lines = append(lines, []rune{})
		lines[row+1] = append(lines[row+1], word...)
		spaces++
		lines[row+1] = append(lines[row+1], repeatSpaces(spaces)...)
	} else {
		lines[row] = append(lines[row], word...)
		spaces++
		lines[row] = append(lines[row], repeatSpaces(spaces)...)
	}

	return lines
}

func repeatSpaces(n int) []rune { return []rune(strings.Repeat(" ", n)) }

// truncate is s, one line, cut to w columns; a w of none cuts nothing. It
// reads no further than the cut, so a long line (a provider's error, a
// host's reply) costs a frame no more than a short one.
func truncate(s string, w int) string {
	if w <= 0 {
		return s
	}
	return ansi.Truncate(s, w, "")
}

// beginAnswerText clears the input for a refusal's reason or a note, for the
// question or the permission with this key, keeping what was in it: a draft, a
// prompt composed in the editor.
func (m *Model) beginAnswerText(key string) {
	m.typingFor = key
	if v := m.in.Value(); v != "" {
		m.draft = v
	}
	m.in.Reset()
}

// endAnswerText gives the input back its draft once the answer is sent
// or dropped.
func (m *Model) endAnswerText() {
	m.typingFor = ""
	m.in.Reset()
	if m.draft != "" {
		m.setInput(m.draft)
		m.draft = ""
	}
}

// defaultPanelSettle is how long a panel takes no answer after it opens:
// longer than the gap between two keys of a word, shorter than reading
// the question.
const defaultPanelSettle = 500 * time.Millisecond
