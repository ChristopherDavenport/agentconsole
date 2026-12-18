package tui_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/ChristopherDavenport/agentkit"
	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"
)

// presentingModel is a model behind an adapter that takes one output per
// call: it runs openresponses.Present under the issuer "echo" on each
// request and reports what it made, as the adapters do. It calls the
// "slow" tool on "go" and answers anything else.
type presentingModel struct {
	mu   sync.Mutex
	last []string
}

func (m *presentingModel) CreateStream(_ context.Context, req openresponses.Request, sink openresponses.EventSink) error {
	sent, made, err := openresponses.Present(req, "echo")
	if err != nil {
		return err
	}
	resp := openresponses.NewResponse(req)
	openresponses.SetResponsePresentations(resp, made)
	e := openresponses.NewEmitter(sink, resp)
	if err := e.Start(); err != nil {
		return err
	}
	text := ""
	if msg, ok := sent.Input[len(sent.Input)-1].(*openresponses.Message); ok {
		text = msg.Text()
	}
	m.mu.Lock()
	m.last = append(m.last, text)
	m.mu.Unlock()
	turn := say(nil, nil, "seen")
	if text == "go" {
		turn = callTool("c1", "slow", `{}`)
	}
	if err := turn(context.Background(), e); err != nil {
		return err
	}
	return e.Complete()
}

// A task the agent started ends after its call returned: the real loop and
// recorder write the interim output, the late output and the presentation,
// and the screen follows them: the call is in the background while only
// the interim exists, then the result row stands once, with its status,
// and under it the line of what the model was sent, which opens.
func TestATasksLateResultAndItsPresentationFromTheRealLoop(t *testing.T) {
	release := make(chan struct{})
	slow := agenttool.NewFunc("slow", "slow work", nil, func(ctx context.Context, _ agenttool.Call) (agenttool.Result, error) {
		return agenttool.RunAsTask(ctx, agenttool.Result{Output: openresponses.FunctionCallOutputData{Text: "started"}}, func(ctx context.Context) (agenttool.Result, error) {
			select {
			case <-release:
				return agenttool.Result{Output: openresponses.FunctionCallOutputData{Text: "the answer is 42\nsecond line\nthird line\nfourth line"}}, nil
			case <-ctx.Done():
				return agenttool.Result{}, ctx.Err()
			}
		})
	})
	frame := func(l agentturn.LateResult) (openresponses.Item, error) {
		return openresponses.UserText("LATE-FRAME " + l.State.Result.Output.Text), nil
	}
	a := newKitApp(t, []agentkit.Option{
		agentkit.WithModel(&presentingModel{}, "m"),
		agentkit.WithTools(slow), agentkit.WithTasks(), agentkit.WithLateResultFrame(frame),
	}, nil)
	a.resize(110, 50)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	a.submit("go")
	s := a.waitFor("the call in the background", all(has("slow", "[background]"), lacks("(not committed yet)")))
	if strings.Contains(s, "↩") || strings.Contains(s, "→ result below") || strings.Contains(s, "sent to the model") {
		t.Errorf("a result before the task ended:\n%s", s)
	}

	close(release)
	// The result row is never drawn twice, live or committed, on the way
	// to the settled screen.
	s = a.waitFor("the result row", func(s string) bool {
		if n := strings.Count(s, "↩ slow"); n > 1 {
			t.Fatalf("the result row is drawn %d times:\n%s", n, s)
		}
		return strings.Contains(s, "↩ slow completed") && strings.Contains(s, "→ result below") &&
			strings.Contains(s, "sent to the model") && strings.Contains(s, "idle") && !strings.Contains(s, "(not committed yet)")
	})
	if strings.Contains(s, "[background]") {
		t.Errorf("the call is still in the background after its result:\n%s", s)
	}
	for _, want := range []string{"↩ slow completed task ", "(call above) (untrusted)", "· 4 lines (ctrl+o)", "▸ sent to the model as a user message (by echo, ctrl+s to show)"} {
		if !strings.Contains(s, want) {
			t.Errorf("want %q on the screen:\n%s", want, s)
		}
	}
	if strings.Contains(s, "LATE-FRAME") {
		t.Errorf("the sent text is shown collapsed:\n%s", s)
	}

	a.key("ctrl+s")
	s = a.waitFor("the sent text", has("▾ sent to the model as a user message (by echo)", "LATE-FRAME the answer is 42"))
	if n := strings.Count(s, "↩ slow"); n != 1 {
		t.Errorf("the result row is drawn %d times after expanding:\n%s", n, s)
	}
}
