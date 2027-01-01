package client

import (
	"context"
	"errors"
	"testing"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses/echo"
)

// replying keeps what Reply was given and answers err.
type replying struct {
	agentturn.Control
	got []string
	err error
}

func (c *replying) Reply(_ context.Context, id string, a agenttool.Answer) error {
	c.got = append(c.got, id+" "+string(a.Action))
	return c.err
}

// TestDirectSaysThatItMadeNoGrant: a Reply that asks for a grant is answered,
// since the person said yes, and then returns ErrNoGrant, so they learn that
// the yes covered this call alone.
func TestDirectSaysThatItMadeNoGrant(t *testing.T) {
	c := &replying{Control: agentturn.New(agentturn.Config{Model: &echo.Adapter{}, ModelName: "echo"})}
	act := Direct(c)
	yes := agenttool.Answer{Action: agenttool.ActionAccept}

	if err := act(context.Background(), Reply{ID: "q1", Answer: yes, Grant: GrantSession, Rule: "bash(*)"}); !errors.Is(err, ErrNoGrant) {
		t.Errorf("with a grant: %v, want ErrNoGrant", err)
	}
	if err := act(context.Background(), Reply{ID: "q2", Answer: yes}); err != nil {
		t.Errorf("with none: %v", err)
	}
	// A refusal of the answer is the control's own: nothing was given.
	c.err = agentturn.ErrNoQuestion
	if err := act(context.Background(), Reply{ID: "q3", Answer: yes, Grant: GrantSession, Rule: "bash(*)"}); !errors.Is(err, agentturn.ErrNoQuestion) || errors.Is(err, ErrNoGrant) {
		t.Errorf("refused: %v", err)
	}
	if len(c.got) != 3 || c.got[0] != "q1 "+string(agenttool.ActionAccept) {
		t.Errorf("replied %q", c.got)
	}
}
