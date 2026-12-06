package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// The person's words and the agent's answer start with a dot inline, the
// body indented two columns under it; a composed message keeps its label
// line; with labels on, both are drawn under "user" and "agent" again.
func TestAMessageStartsWithItsRolesDot(t *testing.T) {
	user := view.Row{EntryID: "u1", Words: agentsession.WordsPerson, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "one two three four five six"}}}}
	agent := assistantRow("m1", "r1", "First paragraph that runs on past the width.\n\n- a list item")
	composed := view.Row{EntryID: "u2", Words: agentsession.WordsComposed, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "a reminder"}}}}

	if got, want := plain(renderRow(user, opts{}, nil, "", 16, newMarkdown(), asks{})), "● one two three\n  four five six"; got != want {
		t.Errorf("user drawn\n%s\nwant\n%s", got, want)
	}
	got := plain(renderRow(agent, opts{}, nil, "", 24, newMarkdown(), asks{}))
	lines := strings.Split(got, "\n")
	if !strings.HasPrefix(lines[0], "● First paragraph") || len(lines) < 3 {
		t.Fatalf("agent drawn\n%s", got)
	}
	for _, l := range lines[1:] {
		if l != "" && !strings.HasPrefix(l, "  ") {
			t.Errorf("a line of the answer is not under the dot: %q\n%s", l, got)
		}
		if ansi.StringWidth(l) > 24 {
			t.Errorf("a line runs past the width: %q", l)
		}
	}
	if got := plain(renderRow(composed, opts{}, nil, "", 40, newMarkdown(), asks{})); strings.Contains(got, "●") || !strings.Contains(got, "not your words\na reminder") {
		t.Errorf("a composed message lost its label:\n%s", got)
	}

	// Streaming, the cursor ends the text and the tag follows it.
	live := assistantRow("m2", "r2", "hel")
	live.Live, live.Open = true, true
	if got := plain(renderRow(live, opts{}, nil, "", 40, newMarkdown(), asks{})); got != "● hel"+cursor+" (streaming)" {
		t.Errorf("streaming drawn %q", got)
	}

	// The option draws the labels as before.
	if got := plain(renderRow(user, opts{labels: true}, nil, "", 40, newMarkdown(), asks{})); got != "user\none two three four five six" {
		t.Errorf("labelled user drawn\n%s", got)
	}
	if got := plain(renderRow(agent, opts{labels: true}, nil, "", 40, newMarkdown(), asks{})); !strings.HasPrefix(got, "agent\nFirst paragraph") {
		t.Errorf("labelled agent drawn\n%s", got)
	}
	// Flipping a row's switches keeps the host's choice.
	if !(opts{labels: true}).flipped(opts{reasoning: true}).labels {
		t.Error("a flip dropped the labels")
	}
}
