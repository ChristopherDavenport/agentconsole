package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// The list names each session once, a link of this store's over one that
// names an address, and counts the callees it cannot open.
func TestChildLinksAreOneASessionAndTheClosedAreCounted(t *testing.T) {
	sub, peer := agentsession.RelSubsession, agentsession.RelPeer
	at := time.Now()
	mod := view.Model{Links: []view.Link{
		{Rel: peer, Session: "a", CallID: "remote", URL: "https://x.example", Time: at},
		{Rel: peer, Session: "a", CallID: "local", Time: at},
		{Rel: peer, Session: "a", CallID: "later", Time: at},
		{Rel: sub, Session: "b", SpawnID: "first", Time: at},
		{Rel: sub, Session: "b", SpawnID: "second", Time: at},
		{Rel: peer, URL: "https://y.example", Time: at},
		{Rel: sub, URL: "https://z.example", Time: at},
		{Rel: agentsession.RelContinuedIn, Session: "c", Time: at},
	}}
	links, closed := childLinks(mod)
	if len(links) != 2 || links[0].CallID != "local" || links[1].SpawnID != "first" || closed != 2 {
		t.Fatalf("links = %+v, closed %d", links, closed)
	}
	m := &Model{view: mod, now: time.Now, width: 80, childFacts: map[string]childFacts{"b": {err: "gone"}}}
	out, _ := m.renderChildren()
	s := ansi.Strip(out)
	for _, want := range []string{"2 remote callees published no session to open", "cannot be read here", "linked "} {
		if !strings.Contains(s, want) {
			t.Errorf("the list lacks %q:\n%s", want, s)
		}
	}
}

// Only the newest linked are read, and a child that wrote nothing for a
// minute says it is quiet.
func TestTheNewestChildrenAreReadAndAQuietOneSaysSo(t *testing.T) {
	now := time.Now()
	var links []view.Link
	for i := range childReads + 3 {
		links = append(links, view.Link{Rel: agentsession.RelSubsession, Session: itoa(i), SpawnID: itoa(i), Time: now.Add(time.Duration(i) * time.Second)})
	}
	ids := newestChildren(links)
	if len(ids) != childReads || ids[0] != itoa(childReads+2) || ids[len(ids)-1] != "3" {
		t.Errorf("read %v", ids)
	}
	m := &Model{view: view.Model{Links: links[:1]}, now: func() time.Time { return now }, width: 80,
		childFacts: map[string]childFacts{"0": {run: view.Run{Started: now.Add(-4 * time.Minute)}, last: now.Add(-2 * time.Minute)}}}
	if list, _ := m.childList(); list[0].state != "running 4m00s · quiet 2m" || !list[0].going {
		t.Errorf("state = %q", list[0].state)
	}
}
