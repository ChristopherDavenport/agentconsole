package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// The person's own message is banded across its width, every line of it,
// and no other row is; the band is padding and escape codes only, so a
// copy of the message reads the same as the message without it.
func TestAPersonsMessageIsBandedAcrossItsWidth(t *testing.T) {
	user := view.Row{EntryID: "u1", Words: agentsession.WordsPerson, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "one two three four five six seven"}}}}
	agent := assistantRow("m1", "r1", "a reply that is long enough to wrap twice in this width")
	call := callRow("e1", view.Call{CallID: "c1", Name: "bash", Args: `{}`, State: view.CallEnded, Committed: true})

	open := lipgloss.NewStyle().Background(lipgloss.Color(defaultPalette.UserBackground)).Render("x")
	open = open[:strings.Index(open, "x")]
	if open == "" {
		t.Fatal("the test renders no background: the band cannot be checked")
	}

	const width = 24
	a := asks{}
	got := renderRow(user, opts{}, nil, "", width, newMarkdown(), a)
	lines := strings.Split(got, "\n")
	if len(lines) < 2 {
		t.Fatalf("the message did not wrap, so its lines are not all checked:\n%q", got)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, open) {
			t.Errorf("a line of the person's message is not in the band: %q", l)
		}
		if w := ansi.StringWidth(l); w != width {
			t.Errorf("a line of the band is %d wide, want %d: %q", w, width, l)
		}
	}

	for _, row := range []view.Row{agent, call} {
		if got := renderRow(row, opts{}, nil, "", width, newMarkdown(), a); strings.Contains(got, open) {
			t.Errorf("a row that is not the person's is banded:\n%q", got)
		}
	}

	// A copy keeps the text: the band's padding is trimmed at each line's
	// end, as the copy does, and what is left is the message without it.
	bare := renderRow(user, opts{}, nil, "", width, newMarkdown(), asks{pal: Palette{UserBackground: "none"}})
	if got := ansi.Strip(got); trimLines(got) != trimLines(ansi.Strip(bare)) {
		t.Errorf("the band changed the text:\n%q\nwant\n%q", got, bare)
	}
}

// trimLines is s with each line's trailing spaces cut, as a copy cuts them.
func trimLines(s string) string {
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(ls, "\n")
}

// A band is a palette color: "none" draws none, and an empty field keeps
// the default band.
func TestThePaletteSetsOrTurnsOffTheBand(t *testing.T) {
	user := view.Row{EntryID: "u1", Words: agentsession.WordsPerson, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "hi"}}}}
	if got := renderRow(user, opts{}, nil, "", 12, newMarkdown(), asks{pal: Palette{UserBackground: "none"}}); strings.Contains(got, "\x1b[48") {
		t.Errorf("a band with the band turned off: %q", got)
	}
	bg := lipgloss.NewStyle().Background(lipgloss.Color("208")).Render("x")
	bg = bg[:strings.Index(bg, "x")]
	if got := renderRow(user, opts{}, nil, "", 12, newMarkdown(), asks{pal: Palette{UserBackground: "208"}}); !strings.HasPrefix(got, bg) {
		t.Errorf("the palette's band color is not drawn: %q", got)
	}
}
