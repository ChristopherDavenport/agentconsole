package console_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentkit"
	"github.com/ChristopherDavenport/agentpolicy"
	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/session"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/console"
	"github.com/ChristopherDavenport/agentconsole/internal/scripted"
	"github.com/ChristopherDavenport/agentconsole/internal/termtest"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// rig is an agent a kit assembles, its recorder over a store, the kit's
// Control, and a console.Run on a pipe.
type rig struct {
	t     *testing.T
	agent *agentturn.Agent
	ctl   *agentkit.Control
	in    *io.PipeWriter
	out   *termtest.Term
	done  chan error
	rec   *session.Recorder
}

func start(t *testing.T, m *scripted.Model, opts ...console.Option) *rig {
	t.Helper()
	return startKit(t, []agentkit.Option{agentkit.WithModel(m, "scripted")}, opts...)
}

// startKit is start over a kit built with kopts.
func startKit(t *testing.T, kopts []agentkit.Option, opts ...console.Option) *rig {
	t.Helper()
	return startWrapped(t, kopts, nil, opts...)
}

// startWrapped is startKit with the controller wrap makes of
// client.Direct over the kit's Control, nil for Direct itself.
func startWrapped(t *testing.T, kopts []agentkit.Option, wrap func(*rig, client.Controller) client.Controller, opts ...console.Option) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := jsonl.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	rec, _, err := session.Start(ctx, store, agentsession.Header{Records: agentsession.AllRecords})
	if err != nil {
		t.Fatal(err)
	}
	kit, err := agentkit.New(ctx, append(kopts, agentkit.WithRecorder(rec), agentkit.WithQuestionEvents())...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kit.Close() })
	ag := agentturn.New(kit.Config(), kit.AgentOptions()...)
	t.Cleanup(rec.Attach(ag))
	ctl, err := kit.Control(ag)
	if err != nil {
		t.Fatal(err)
	}
	record, err := client.RecordOf(rec)
	if err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.Close() })
	r := &rig{t: t, agent: ag, ctl: ctl, in: pw, out: termtest.New(80, 20), done: make(chan error, 1), rec: rec}
	t.Cleanup(func() { r.out.Close() })
	opts = append([]console.Option{console.WithInput(pr), console.WithOutput(r.out), console.WithoutSignalHandler(), console.WithWindowSize(80, 20)}, opts...)
	act := client.Direct(ctl)
	if wrap != nil {
		act = wrap(r, act)
	}
	go func() { r.done <- console.Run(ctx, record, ctl, act, opts...) }()
	return r
}

func (r *rig) type_(s string) {
	r.t.Helper()
	if _, err := r.in.Write([]byte(s)); err != nil {
		r.t.Fatal(err)
	}
}

// waitScreen waits until the terminal's screen shows sub.
func (r *rig) waitScreen(sub string) {
	r.t.Helper()
	r.waitFor(sub, r.out.Screen)
}

// waitRaw waits until the program has written sub, a command to the
// terminal that the screen does not show.
func (r *rig) waitRaw(sub string) {
	r.t.Helper()
	r.waitFor(sub, r.out.Raw)
}

// waitIdle waits until the client shows that no run goes, which it does after
// the agent's run has ended: until then ctrl+c cancels and does not quit.
func (r *rig) waitIdle() {
	r.t.Helper()
	r.waitScreen("○ idle")
}

func (r *rig) waitFor(sub string, read func() string) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(read(), sub) {
		if time.Now().After(deadline) {
			r.t.Fatalf("%q never written; screen:\n%s", sub, r.out.Screen())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *rig) waitEnd() error {
	r.t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(15 * time.Second):
		r.t.Fatal("Run did not return")
		return nil
	}
}

// TestRunDrivesAnAgentOverAPipe: a prompt typed as a terminal sends it,
// the reply streams through Attach into the program, and ctrl+c with the
// agent idle ends Run cleanly.
func TestRunDrivesAnAgentOverAPipe(t *testing.T) {
	r := start(t, scripted.New(scripted.Say("po", "ng")))
	r.type_("ping\r")
	r.waitScreen("pong")
	r.waitIdle()
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestRunEndsARunItQuitsOver: the user quits (ctrl+c aborts, the second
// quits) while the model is still streaming. Run aborts the run and
// waits for its end before returning, so the caller can close the store.
func TestRunEndsARunItQuitsOver(t *testing.T) {
	r := start(t, scripted.New(scripted.SayThenBlock("part")))
	r.type_("go\r")
	r.waitScreen("part")
	r.type_("\x03")
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if r.agent.State().Running {
		t.Error("Run returned with the run still going")
	}
}

// TestRunEndsARunASteerStartsAtExit: a steer agentturn's Accept takes
// while no run goes starts a run under ctx's values without its
// cancellation, so canceling ctx does not end it. A steer accepted
// before Run's abort at exit is agentturn's: since v0.0.39 (#312) the
// abort settles its delivery and starts no run. One accepted after that
// abort (an intent still in flight as the program ended) starts a run
// the abort missed, so Run aborts again before its last wait, and does
// not return, and let the caller close the store, with the run still
// writing. The controller here sends the steer to the idle agent right
// after the first abort.
func TestRunEndsARunASteerStartsAtExit(t *testing.T) {
	var aborts atomic.Int32
	r := startWrapped(t, []agentkit.Option{agentkit.WithModel(scripted.New(scripted.SayThenBlock("late")), "scripted")},
		func(r *rig, act client.Controller) client.Controller {
			return func(ctx context.Context, in client.Intent) error {
				err := act(ctx, in)
				if _, ok := in.(client.Abort); !ok || aborts.Add(1) != 1 {
					return err
				}
				steer := client.Queue{Mode: agentturn.QueueSteer, Items: []openresponses.Item{openresponses.UserText("missed the drain")}}
				if err := act(ctx, steer); err != nil {
					t.Errorf("the steer: %v", err)
					return err
				}
				deadline := time.Now().Add(10 * time.Second)
				for !r.agent.State().Running {
					if time.Now().After(deadline) {
						t.Error("the steer started no run")
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				return err
			}
		},
		console.WithDrainTimeout(200*time.Millisecond),
		console.WithWarn(func(string) {}))
	t.Cleanup(r.agent.Abort)
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if aborts.Load() == 0 {
		t.Fatal("Run sent no abort at exit")
	}
	if r.agent.State().Running {
		t.Error("Run returned with the steer's run still going")
	}
}

// TestRunLetsALateSteerLandBeforeItsAbort: a steer typed just before the
// quit is still in flight when the program ends. Run waits for it to
// land before its abort at exit, so that abort reaches the run the
// steer starts (or settles its delivery, agentturn#312), and Run returns
// without waiting out the drain timeout or warning that a run did not
// end.
func TestRunLetsALateSteerLandBeforeItsAbort(t *testing.T) {
	var warned atomic.Value
	drain := 3 * time.Second
	r := startWrapped(t, []agentkit.Option{agentkit.WithModel(scripted.New(scripted.SayThenBlock("part"), scripted.SayThenBlock("late")), "scripted")},
		func(r *rig, act client.Controller) client.Controller {
			return func(ctx context.Context, in client.Intent) error {
				if _, ok := in.(client.Queue); !ok {
					return act(ctx, in)
				}
				// The steer is slow to land: the quit overtakes it, and
				// the run aborted ends before it is accepted. Its own run
				// has started by the time the intent returns, which
				// makes the timing the test needs certain.
				time.Sleep(300 * time.Millisecond)
				err := act(ctx, in)
				deadline := time.Now().Add(5 * time.Second)
				for err == nil && !r.agent.State().Running {
					if time.Now().After(deadline) {
						t.Error("the late steer started no run")
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				return err
			}
		},
		console.WithDrainTimeout(drain),
		console.WithWarn(func(s string) { warned.Store(s) }))
	t.Cleanup(r.agent.Abort)
	r.type_("go\r")
	r.waitScreen("part")
	began := time.Now()
	r.type_("more\r")
	r.type_("\x03")
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if took := time.Since(began); took >= drain {
		t.Errorf("Run took %v to return, the whole drain timeout", took)
	}
	if w := warned.Load(); w != nil {
		t.Errorf("Run warned %q", w)
	}
	if r.agent.State().Running {
		t.Error("Run returned with the steer's run still going")
	}
}

// TestRunCopiesASelectionToTheClipboard: a drag sent as a terminal sends
// it in SGR mouse mode draws the selection, and ctrl+c copies it to the
// terminal's clipboard with OSC 52, written to the output the program
// renders to.
func TestRunCopiesASelectionToTheClipboard(t *testing.T) {
	r := start(t, scripted.New(scripted.Say("po", "ng")))
	r.type_("ping\r")
	r.waitScreen("pong")
	// The status line copied is the one at the copy, and the run that
	// printed pong is still ending: wait for it to be over before the
	// drag, or the copy races the relayout to idle.
	r.waitIdle()
	// A drag over the status line, always the first line of the screen.
	r.type_("\x1b[<0;1;1M")   // press the left button at (0, 0)
	r.type_("\x1b[<32;80;1M") // drag to (79, 0)
	r.type_("\x1b[<0;80;1m")  // release: the selection stays, nothing copied
	r.type_("\x03")           // ctrl+c: the copy is a choice
	r.waitRaw("\x1b]52;c;")   // the clipboard was set
	out := r.out.Raw()
	i := strings.Index(out, "\x1b]52;c;")
	if i < 0 {
		t.Fatalf("no OSC 52 in the output:\n%q", out)
	}
	rest := out[i+len("\x1b]52;c;"):]
	end := strings.Index(rest, "\x07")
	if end < 0 {
		t.Fatalf("OSC 52 is not terminated:\n%q", out)
	}
	text, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("the clipboard text is not base64: %v", err)
	}
	if !strings.Contains(string(text), "scripted") {
		t.Errorf("the status line was not copied: %q", text)
	}
	if strings.TrimRight(string(text), " ") != string(text) {
		t.Errorf("the status line's padding was copied: %q", text)
	}
}

// TestRunWarnsWhenARunWillNotEnd: a run that ignores its abort is
// reported through WithWarn after the drain timeout and Run still
// returns.
func TestRunWarnsWhenARunWillNotEnd(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	reached := make(chan struct{})
	stuck := func(_ context.Context, em *openresponses.Emitter) error {
		close(reached)
		<-release
		return context.Canceled
	}
	var mu sync.Mutex
	var warned []string
	r := start(t, scripted.New(stuck),
		console.WithDrainTimeout(100*time.Millisecond),
		console.WithWarn(func(s string) { mu.Lock(); warned = append(warned, s); mu.Unlock() }))
	r.type_("go\r")
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the model was never called")
	}
	r.type_("\x03")
	r.type_("\x03")
	r.waitEnd()
	mu.Lock()
	defer mu.Unlock()
	if len(warned) == 0 {
		t.Error("no warning for a run that did not end")
	}
}

// TestRunHandsALineToTheProgramRunningIt: with WithSubmit the program
// running the client decides what a line is. A command it answers with a
// reply never reaches the agent; a prompt it hands back does.
func TestRunHandsALineToTheProgramRunningIt(t *testing.T) {
	submit := func(_ context.Context, l console.Line) (console.Submit, error) {
		if strings.HasPrefix(l.Text, "/") {
			return console.Submit{Reply: "ran " + l.Text}, nil
		}
		return console.Submit{Prompt: []openresponses.Item{openresponses.UserText(l.Text)}}, nil
	}
	r := start(t, scripted.New(scripted.Say("po", "ng")), console.WithSubmit(submit))
	r.type_("/help\r")
	r.waitScreen("ran /help")
	if r.agent.State().Running || len(r.agent.State().Transcript) != 0 {
		t.Fatalf("the command reached the agent: %+v", r.agent.State())
	}
	r.type_("ping\r")
	r.waitScreen("pong")
}

// TestRunApprovesAPolicysQuestionFromTheTerminal: Run over a kit's
// Control with a policy that asks about one tool. The permission is
// shown, y approves it through the kit (the engine's release, the
// person's decision on the record), and the tool's reply reaches the
// screen.
func TestRunApprovesAPolicysQuestionFromTheTerminal(t *testing.T) {
	var ran atomic.Int32
	danger := agenttool.New("danger", "needs approval", func(context.Context, struct{}) (string, error) {
		ran.Add(1)
		return "did it", nil
	})
	ask, err := agentpolicy.ParseRules("danger")
	if err != nil {
		t.Fatal(err)
	}
	r := startKit(t, []agentkit.Option{
		agentkit.WithModel(scripted.New(scripted.Call("c1", "danger", `{}`), scripted.Say("tool said ok")), "scripted"),
		agentkit.WithTools(danger),
		agentkit.WithPolicy(agentpolicy.Policy{Ask: ask, Default: agentpolicy.Allow()}, nil),
	})
	r.type_("run it\r")
	r.waitScreen("Permission requested")
	if ran.Load() != 0 {
		t.Fatal("the tool ran before approval")
	}
	// A panel takes no answer until it has settled, as a person reads it.
	time.Sleep(700 * time.Millisecond)
	r.type_("y")
	r.waitScreen("tool said ok")
	if ran.Load() != 1 {
		t.Fatalf("tool ran %d times", ran.Load())
	}
	r.waitIdle()
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestWithQuestionOfferOffersAGrantOnAQuestion: a tool asks about a call of
// another, the host offers a rule for it, f answers, and the controller
// gets the grant while Direct answers the question once, and the screen says
// that it made no grant.
func TestWithQuestionOfferOffersAGrantOnAQuestion(t *testing.T) {
	decided := make(chan agentturn.ToolAction, 1)
	spawn := agenttool.New("spawn", "asks about a call", func(ctx context.Context, _ struct{}) (string, error) {
		d, ok := agentturn.Ask(ctx, agentturn.AskedCall{CallID: "child-1", Name: "rm", Args: json.RawMessage(`{}`),
			Decision: &agentturn.ToolDecision{Action: agentturn.Defer, Reason: "approval required"}})
		if !ok {
			return "not asked", nil
		}
		decided <- d.Action
		return "done", nil
	})
	replies := make(chan client.Reply, 1)
	r := startWrapped(t, []agentkit.Option{
		agentkit.WithModel(scripted.New(scripted.Call("c1", "spawn", `{}`), scripted.Say("tool said ok")), "scripted"),
		agentkit.WithTools(spawn),
	}, func(_ *rig, act client.Controller) client.Controller {
		return func(ctx context.Context, in client.Intent) error {
			if reply, ok := in.(client.Reply); ok {
				replies <- reply
			}
			return act(ctx, in)
		}
	}, console.WithQuestionOffer(func(_ context.Context, q agentturn.Question) client.GrantOffer {
		return client.GrantOffer{Rule: q.Call.Name + "(build)"}
	}))
	r.type_("run it\r")
	r.waitScreen("[f] allow, and rm(build) this session")
	// A panel takes no answer until it has settled, as a person reads it.
	time.Sleep(700 * time.Millisecond)
	r.type_("f")
	r.waitScreen("tool said ok")
	r.waitScreen("no grant was made")
	if got := <-replies; got.Grant != client.GrantSession || got.Rule != "rm(build)" || got.Answer.Action != agenttool.ActionAccept {
		t.Errorf("reply %+v", got)
	}
	if got := <-decided; got != agentturn.Allow {
		t.Errorf("the asked call was decided %v", got)
	}
	r.waitIdle()
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestWithChildLabelNamesTheChildrenListed: ctrl+x lists what the session
// linked, under the host's name for it.
func TestWithChildLabelNamesTheChildrenListed(t *testing.T) {
	r := start(t, scripted.New(scripted.Say("ok")), console.WithChildLabel(func(l view.Link) string {
		return "host name of " + l.SpawnID
	}))
	if _, err := r.rec.StartChild(context.Background(), "spawn-1"); err != nil {
		t.Fatal(err)
	}
	r.type_("ping\r")
	r.waitScreen("ok")
	r.type_("\x18")
	r.waitScreen("host name of spawn-1")
	r.type_("\x1b[27u")
	r.waitScreen("say something") // the list is closed, where ctrl+c only closes it
	r.waitIdle()
	r.type_("\x03")
	if err := r.waitEnd(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}
