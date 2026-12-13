package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// A child that began from its parent's conversation opens with one line
// saying where it was forked and how much it inherited: no row, so no
// span and no stop for the cursor, with the child's rows under it. A
// session that inherited nothing draws none.
func TestAForkedChildOpensWithALineForWhatItInherited(t *testing.T) {
	row := view.Row{EntryID: "e1", Item: &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: "the brief"}}}}
	origin := view.Origin{ParentSession: "0193aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee", Base: "sha256:0123456789abcdef", SpawnedBy: "call_1", Inherited: 7}
	for _, tc := range []struct {
		name string
		m    view.Model
		sel  string
		line bool
	}{
		{name: "a forked child", m: view.Model{Origin: origin, Rows: []view.Row{row}}, line: true},
		{name: "with the cursor on a row", m: view.Model{Origin: origin, Rows: []view.Row{row}}, sel: "e1", line: true},
		{name: "before its first entry", m: view.Model{Origin: origin}, line: true},
		{name: "an ordinary fork", m: view.Model{Origin: view.Origin{ParentSession: origin.ParentSession, Base: origin.Base}, Rows: []view.Row{row}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, spans := renderRows(tc.m, opts{}, nil, nil, 120, tc.sel, "", newMarkdown(), asks{}, outlineState{}, nil)
			lines := strings.Split(ansi.Strip(out), "\n")
			has := strings.Contains(lines[0], "forked from session 0193aaaa at entry 01234567: 7 entries")
			if has != tc.line {
				t.Fatalf("first line %q; want the inherited line %v", lines[0], tc.line)
			}
			if n := strings.Count(ansi.Strip(out), "forked from session"); tc.line && n != 1 {
				t.Errorf("the line is drawn %d times", n)
			}
			for _, sp := range spans {
				if tc.line && sp.start == 0 {
					t.Errorf("a span starts on the inherited line: %+v", sp)
				}
				// The row's block starts under the line and a blank one.
				want := 0
				if tc.line {
					want = 2
				}
				if sp.entry == "e1" && (sp.start != want || !strings.Contains(lines[sp.start], "user")) {
					t.Errorf("the row's span is at line %d, %q; want line %d", sp.start, lines[sp.start], want)
				}
			}
			if len(tc.m.Rows) > 0 && !strings.Contains(ansi.Strip(out), "the brief") {
				t.Errorf("the child's row is not drawn:\n%s", ansi.Strip(out))
			}
		})
	}
}
