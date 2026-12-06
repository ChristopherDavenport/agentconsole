package client

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/agentturn/front/control"
	"github.com/ChristopherDavenport/openresponses"
)

// dropper is a control whose DropQueued answers err and counts calls.
type dropper struct {
	agentturn.Control
	calls int
	err   error
}

func (d *dropper) DropQueued(context.Context) (openresponses.Items, error) {
	d.calls++
	return nil, d.err
}

// A Drop goes to the control's DropQueued; a control without one, or a
// server without the route, is not a refusal, and any other error is.
func TestDirectDrop(t *testing.T) {
	ctx := context.Background()
	if err := Direct(struct{ agentturn.Control }{})(ctx, Drop{}); err != nil {
		t.Errorf("a control without DropQueued refused a drop: %v", err)
	}
	d := &dropper{}
	if err := Direct(d)(ctx, Drop{}); err != nil || d.calls != 1 {
		t.Errorf("drop: err %v, %d calls, want nil and 1", err, d.calls)
	}
	d = &dropper{err: fmt.Errorf("%w: POST drop: 501", control.ErrNoDrop)}
	if err := Direct(d)(ctx, Drop{}); err != nil {
		t.Errorf("a server without the drop refused it: %v", err)
	}
	failed := errors.New("disk full")
	d = &dropper{err: failed}
	if err := Direct(d)(ctx, Drop{}); !errors.Is(err, failed) {
		t.Errorf("drop error %v, want %v", err, failed)
	}
}
