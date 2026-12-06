package tui

import "sync"

// intents counts the intents sent to the controller and not yet answered,
// for [Model.Settle] and [Model.Drain]. An intent is counted when its
// command starts, not when Update returns the command: bubbletea drops
// the commands it has not started when the program quits (a ctrl+c that
// cancels and the one that quits right behind it), and a count taken in
// Update for a command that never runs would hold every wait at exit to
// its timeout.
//
// Once a host settles (the program has ended), the count is closed: a
// command that starts after that sends nothing, since the program it
// belonged to is over and the host's own abort at exit follows.
type intents struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// begin counts an intent about to be sent and reports whether to send it:
// false once the count is closed. A true begin is paired with an end.
func (g *intents) begin() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.wg.Add(1)
	return true
}

// end marks a begun intent answered.
func (g *intents) end() { g.wg.Done() }

// close stops counting: no begin succeeds after it, so a wait that
// follows sees only the intents already sent.
func (g *intents) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
}

// wait returns once every begun intent has ended. Call it after close.
func (g *intents) wait() { g.wg.Wait() }
