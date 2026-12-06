package tui

import (
	"testing"
	"time"
)

// TestSettleIgnoresACommandTheProgramNeverRan: a command returned from
// Update that the program dropped as it quit is not counted, so Settle
// returns at once; one that starts after Settle sends nothing.
func TestSettleIgnoresACommandTheProgramNeverRan(t *testing.T) {
	m := &Model{}
	sent := 0
	cmd := func() {
		if !m.inflight.begin() {
			return
		}
		defer m.inflight.end()
		sent++
	}
	_ = cmd // returned from Update, never run
	start := time.Now()
	if !m.Settle(time.Second) {
		t.Fatal("Settle timed out on a command that never ran")
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("Settle took %v", took)
	}
	cmd() // the program's last command, started after the settle
	if sent != 0 {
		t.Error("a command that started after Settle sent its intent")
	}
}

// TestSettleWaitsForACommandThatStarted: an intent whose command has
// started is waited for.
func TestSettleWaitsForACommandThatStarted(t *testing.T) {
	m := &Model{}
	if !m.inflight.begin() {
		t.Fatal("begin refused before any settle")
	}
	if m.Settle(50 * time.Millisecond) {
		t.Fatal("Settle returned with an intent unanswered")
	}
	m.inflight.end()
	if !m.Settle(time.Second) {
		t.Fatal("Settle did not see the intent answered")
	}
}
