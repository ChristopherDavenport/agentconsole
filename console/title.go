package console

import "github.com/ChristopherDavenport/agentconsole/internal/tui"

// TitleState is what the agent is doing, for the terminal's title.
type TitleState string

// The title's states.
const (
	// TitleIdle: no run goes, and the last one, if any, finished.
	TitleIdle TitleState = "idle"
	// TitleWorking: a run goes.
	TitleWorking TitleState = "working"
	// TitleWaiting: a run waits on the user, a permission or a question.
	TitleWaiting TitleState = "waiting"
	// TitleStopped: no run goes, and the last one stopped before it
	// finished (a turn limit, a hook, a guard, a refusal, the provider's
	// filter or output limit), as the stopped segment says.
	TitleStopped TitleState = "stopped"
	// TitleError: the last run failed (an abort is not a failure), or
	// the record's or the live stream's feed stopped.
	TitleError TitleState = "error"
	// TitleListening: no run goes and nothing waits, and work the
	// session holds open may start one: a task a call started, whose
	// late result starts a run, or a watched source with consent
	// (agenttool RFC 0002's listening), while the client is attached to
	// a live harness: once a feed has stopped it is error, never
	// listening. It takes idle's place, never stopped's or error's.
	TitleListening TitleState = "listening"
)

// Title is what the terminal's title is made from: the session's ID (the
// host knows its own name for it), the model, the host's when
// [StatusLine.Model] names one and else the record's, and the state.
type Title struct {
	Session string
	Model   string
	State   TitleState
}

// WithTitle sets the terminal's window title to what fn makes of the
// [Title], so a multiplexer's pane or a tab shows what the agent is
// doing. fn runs on the program's goroutine on every frame and must
// return promptly; the title is written only when it changes, cleaned of
// control characters, and reset at exit. Without it no title is set.
func WithTitle(fn func(Title) string) Option { return func(c *config) { c.title = fn } }

// titleOption is WithTitle's fn over the tui's title.
func titleOption(fn func(Title) string) tui.Option {
	return tui.WithTitle(func(t tui.Title) string {
		return fn(Title{Session: t.Session, Model: t.Model, State: TitleState(t.State)})
	})
}
