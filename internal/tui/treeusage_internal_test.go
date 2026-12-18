package tui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// The tree's follows are bounded at 64; a new session takes the place of
// the least recently changed one whose run ended, whose figures stay and
// which is not taken back until a newer link names it.
func TestTheTreesFollowsAreBounded(t *testing.T) {
	var going atomic.Int64
	m := New(context.Background(), silent{going: &going}, nil, nil)
	defer func() {
		m.endFollows()
		m.follows.Wait()
	}()
	at := time.Now().Add(-time.Hour)
	link := func(i int) view.Link {
		return view.Link{Rel: agentsession.RelSubsession, Session: itoa(i), SpawnID: itoa(i), Time: at.Add(time.Duration(i) * time.Second)}
	}
	for i := range 70 {
		m.view.Links = append(m.view.Links, link(i))
	}
	m.syncTree()
	if n := len(m.tree.follows); n != treeFollows {
		t.Fatalf("%d follows, want %d", n, treeFollows)
	}
	if _, ok := m.tree.follows["69"]; !ok {
		t.Error("the newest is not followed")
	}
	if _, ok := m.tree.follows["5"]; ok {
		t.Error("an old one is followed past the bound")
	}
	// Nothing ended, so nothing gives way.
	m.view.Links = append(m.view.Links, link(70))
	m.syncTree()
	if _, ok := m.tree.follows["70"]; ok {
		t.Error("a follow whose run goes was given up")
	}
	// Two ended; the least recently changed gives way, and its figures stay.
	calls := []view.ModelCall{{Model: "m"}}
	m.tree.facts["10"] = treeFacts{ended: true, calls: calls}
	m.tree.facts["11"] = treeFacts{ended: true}
	m.tree.changed["10"], m.tree.changed["11"] = at, at.Add(time.Minute)
	m.syncTree()
	if _, ok := m.tree.follows["10"]; ok {
		t.Error("the least recently changed ended follow stays")
	}
	if _, ok := m.tree.follows["70"]; !ok {
		t.Error("the new session took no place")
	}
	if len(m.tree.facts["10"].calls) != 1 {
		t.Error("the figures of the one given up are gone")
	}
	m.syncTree()
	if _, ok := m.tree.follows["10"]; ok {
		t.Error("a session given up was taken back with no newer link")
	}
	if len(m.tree.follows) != treeFollows {
		t.Errorf("%d follows, want %d", len(m.tree.follows), treeFollows)
	}
}

// A session that links its parent, or a link cycle, is counted once.
func TestTheTreeCountsEachSessionOnce(t *testing.T) {
	m := &Model{view: view.Model{Session: "main", Links: []view.Link{
		{Rel: agentsession.RelSubsession, Session: "a", SpawnID: "a"},
		{Rel: agentsession.RelSubsession, Session: "a", SpawnID: "a"},
	}}, tree: treeState{facts: map[string]treeFacts{
		"a": {kids: []childLink{{Link: view.Link{Session: "b"}}, {Link: view.Link{Session: "main"}}}},
		"b": {kids: []childLink{{Link: view.Link{Session: "a"}}}},
	}}}
	var got []string
	for _, l := range m.treeReach() {
		got = append(got, l.Session)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("reach %v, want a, b", got)
	}
}
