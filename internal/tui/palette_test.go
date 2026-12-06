package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// colored is s drawn in the foreground color c, as the palette draws it.
func colored(c, s string) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(s)
}

// The defaults are Solarized's accents, as hex strings lipgloss takes.
func TestTheDefaultPaletteIsSolarized(t *testing.T) {
	want := Palette{
		User:           "#268bd2",
		Agent:          "#2aa198",
		Workspace:      "#b58900",
		Harness:        "#cb4b16",
		Unknown:        "#6c71c4",
		Running:        "#d33682",
		UserBackground: "#073642",
	}
	if got := (Palette{}).or(); got != want {
		t.Errorf("the default palette is not Solarized's accents:\n%+v\nwant\n%+v", got, want)
	}
}

// The person's and the agent's dots take their palette colors; an empty
// field keeps the default, and the palette's fields are independent.
func TestPaletteColorsTheRoleDots(t *testing.T) {
	user := view.Row{EntryID: "u1", Words: agentsession.WordsPerson, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "hi"}}}}
	agent := assistantRow("m1", "r1", "hello")

	for _, tc := range []struct {
		name string
		pal  Palette
		row  view.Row
		want string
	}{
		{"default user dot is Solarized blue", Palette{}, user, colored("#268bd2", "●")},
		{"user dot takes the palette", Palette{User: "1"}, user, colored("1", "●")},
		{"agent dot keeps its default", Palette{User: "1"}, agent, colored("#2aa198", "●")},
		{"agent dot takes the palette", Palette{Agent: "208"}, agent, colored("208", "●")},
	} {
		// The person's band is drawn before the dot; it has its own tests
		// (band_test.go), so these look at the dot with no band.
		tc.pal.UserBackground = "none"
		got := renderRow(tc.row, opts{}, nil, "", 40, newMarkdown(), asks{pal: tc.pal})
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: the row does not start with its dot\n%q\nwant prefix\n%q", tc.name, got, tc.want)
		}
	}
}

// With labels on, the person's and the agent's labels take the palette
// colors too.
func TestPaletteColorsTheRoleLabels(t *testing.T) {
	user := view.Row{EntryID: "u1", Words: agentsession.WordsPerson, Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "hi"}}}}
	agent := assistantRow("m1", "r1", "hello")
	pal := asks{pal: Palette{User: "1", Agent: "6", UserBackground: "none"}}
	o := opts{labels: true}

	if got, want := renderRow(user, o, nil, "", 40, newMarkdown(), pal), lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true).Render("user"); !strings.HasPrefix(got, want) {
		t.Errorf("the user label is not in the user color: %q", got)
	}
	if got, want := renderRow(agent, o, nil, "", 40, newMarkdown(), pal), lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true).Render("agent"); !strings.HasPrefix(got, want) {
		t.Errorf("the agent label is not in the agent color: %q", got)
	}
}

// Every field of a palette an embedder leaves empty keeps its default,
// and the zero palette is the default one.
func TestPaletteEmptyFieldsKeepTheDefaults(t *testing.T) {
	if got := (Palette{}).or(); got != defaultPalette {
		t.Errorf("the zero palette is not the default: %+v", got)
	}
	got := (Palette{User: "1"}).or()
	if got.User != "1" || got.Agent != defaultPalette.Agent || got.Workspace != defaultPalette.Workspace || got.Harness != defaultPalette.Harness || got.Unknown != defaultPalette.Unknown || got.Running != defaultPalette.Running || got.UserBackground != defaultPalette.UserBackground {
		t.Errorf("a palette with one field set lost the others: %+v", got)
	}
}
