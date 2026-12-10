package view

import (
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"
)

// spawnedFork is a parent that made one model call and linked an
// earlier child, and a child forked from it with spawnedBy in its
// header: a subsession that began from its parent's conversation when
// spawnedBy is set, and an ordinary fork when it is not. The child made
// one model call of its own and linked a child of its own.
func spawnedFork(t *testing.T, spawnedBy string) (parent, child *agentsession.Session) {
	t.Helper()
	add := func(s *agentsession.Session, e agentsession.Entry) string {
		t.Helper()
		id, err := s.Append(e)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	usage := func(n int) *openresponses.Usage { return &openresponses.Usage{InputTokens: n, TotalTokens: n} }
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	parent = agentsession.New(agentsession.Header{ID: "parent1"})
	add(parent, &agentsession.ConfigEntry{Model: "main-model"})
	start := agentsession.NewRunStart("run_p", "input", "")
	start.Timestamp = t0
	add(parent, start)
	add(parent, itemEntry(msg("a", "user", "the parent's question"), ""))
	add(parent, itemEntry(msg("b", "assistant", "the parent's answer"), "p1"))
	add(parent, &agentsession.ResponseEntry{ResponseID: "p1", Usage: usage(100)})
	add(parent, agentsession.NewSubsessionLink("an-earlier-child", "call_0"))
	base := add(parent, itemEntry(msg("c", "user", "go"), ""))

	var err error
	child, err = agentsession.Fork(parent, base, agentsession.Header{ID: "child1", SpawnedBy: spawnedBy})
	if err != nil {
		t.Fatal(err)
	}
	end := agentsession.NewRunEnd("run_p", agentsession.ReasonInterrupted, "", nil)
	end.Timestamp = t0.Add(time.Hour)
	add(child, end)
	cstart := agentsession.NewRunStart("run_c", "input", "")
	cstart.Timestamp = t0.Add(time.Hour)
	add(child, cstart)
	add(child, itemEntry(msg("d", "user", "the brief"), ""))
	add(child, itemEntry(msg("e", "assistant", "the child's answer"), "c1"))
	add(child, &agentsession.ResponseEntry{ResponseID: "c1", Usage: usage(130)})
	add(child, agentsession.NewSubsessionLink("a-grandchild", "call_9"))
	cend := agentsession.NewRunEnd("run_c", agentsession.ReasonDone, "", nil)
	cend.Timestamp = t0.Add(time.Hour + time.Minute)
	add(child, cend)
	return parent, child
}

// TestASpawnedForkShowsItsOwnEntries: a subsession that is a fork, one
// whose header carries a base and spawned_by, opens with its parent's
// conversation on its path. The view shows the child's own entries and
// says how many it inherited; what the child spent, the run it made and
// the sessions it linked are its own, while the last call, which says
// how full its context is, is read over the whole line. An ordinary
// fork, with no spawned_by, is shown whole as before.
func TestASpawnedForkShowsItsOwnEntries(t *testing.T) {
	texts := func(m Model) (out []string) {
		for _, r := range m.Rows {
			out = append(out, text(r.Item))
		}
		return out
	}
	t.Run("a subsession that is a fork", func(t *testing.T) {
		_, child := spawnedFork(t, "call_1")
		m := At(child, "")
		if m.Origin.ParentSession != "parent1" || m.Origin.SpawnedBy != "call_1" || m.Origin.Base == "" {
			t.Fatalf("origin = %+v", m.Origin)
		}
		// The config, the run start, two items, the response, the link
		// and the base.
		if m.Origin.Inherited != 7 {
			t.Errorf("inherited = %d, want the parent's 7 entries to the base", m.Origin.Inherited)
		}
		if got := texts(m); len(got) != 2 || got[0] != "the brief" || got[1] != "the child's answer" {
			t.Errorf("rows = %q, want the child's own two", got)
		}
		if len(m.Calls) != 1 || m.Calls[0].Model != "main-model" || m.Usage.InputTokens != 130 {
			t.Errorf("calls = %+v, usage %+v; want the child's one call, under the model its prefix set", m.Calls, m.Usage)
		}
		if m.LastCall.Usage.InputTokens != 130 || m.Config != "main-model" {
			t.Errorf("last call %+v, config %q", m.LastCall, m.Config)
		}
		if m.Worked != time.Minute {
			t.Errorf("worked = %s, want the child's own run's minute, not the parent's hour", m.Worked)
		}
		if len(m.Links) != 1 || m.Links[0].Session != "a-grandchild" {
			t.Errorf("links = %+v, want the child's own", m.Links)
		}
	})
	t.Run("before its first entry", func(t *testing.T) {
		parent, _ := spawnedFork(t, "call_1")
		empty, err := agentsession.Fork(parent, parent.Leaf(), agentsession.Header{ID: "child2", SpawnedBy: "call_2"})
		if err != nil {
			t.Fatal(err)
		}
		m := At(empty, "")
		if m.Origin.Inherited != 7 || len(m.Rows) != 0 || len(m.Calls) != 0 || len(m.Links) != 0 {
			t.Errorf("inherited %d, rows %d, calls %d, links %d; want 7 and nothing of its own", m.Origin.Inherited, len(m.Rows), len(m.Calls), len(m.Links))
		}
		// The context it starts with is the parent's last call's.
		if m.LastCall.Usage.InputTokens != 100 {
			t.Errorf("last call = %+v, want the prefix's", m.LastCall)
		}
	})
	t.Run("an ordinary fork", func(t *testing.T) {
		_, fork := spawnedFork(t, "")
		m := At(fork, "")
		if m.Origin.Inherited != 0 {
			t.Errorf("inherited = %d, want 0 for a fork no call spawned", m.Origin.Inherited)
		}
		if got := texts(m); len(got) != 5 || got[0] != "the parent's question" {
			t.Errorf("rows = %q, want the whole line", got)
		}
		if len(m.Calls) != 2 || m.Usage.InputTokens != 230 || len(m.Links) != 2 {
			t.Errorf("calls %d, usage %+v, links %d; want the whole line's", len(m.Calls), m.Usage, len(m.Links))
		}
	})
}
