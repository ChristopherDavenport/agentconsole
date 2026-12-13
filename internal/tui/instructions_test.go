package tui

import (
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// instructionsText is the message dax composes: its preamble and
// agentsmd.Render's output for the files.
func instructionsText(files ...[2]string) string {
	var b strings.Builder
	b.WriteString("The project's instructions for the directories this work reached, nearest last:\n<project_context>\n")
	for _, f := range files {
		b.WriteString(`<project_instructions path="` + f[0] + "\">\n" + f[1])
		if !strings.HasSuffix(f[1], "\n") {
			b.WriteString("\n")
		}
		b.WriteString("</project_instructions>\n")
	}
	b.WriteString("</project_context>")
	return b.String()
}

func instructionsMsg(id, text string, layers ...agentsession.LayerRef) view.Row {
	return view.Row{
		EntryID:    id,
		Words:      agentsession.WordsComposed,
		Provenance: &view.Provenance{Layers: layers},
		Item:       &openresponses.Message{Role: openresponses.RoleUser, Content: openresponses.Contents{&openresponses.InputText{Text: text}}},
	}
}

func agentsmd(path string) agentsession.LayerRef {
	return agentsession.LayerRef{ID: path, Source: "agentsmd"}
}

func TestTheProjectsInstructionsAreACondensedRow(t *testing.T) {
	text := instructionsText(
		[2]string{"agentkit/AGENTS.md", "# Kit rules\n\n- run **make check**\n- never push\n"},
		[2]string{"dax/AGENTS.md", "## Dax\n\nUse worktrees."},
	)
	row := instructionsMsg("u1", text, agentsmd("agentkit/AGENTS.md"), agentsmd("dax/AGENTS.md"))
	live := row
	live.EntryID, live.Live = "", true

	tests := []struct {
		name  string
		row   view.Row
		o     opts
		width int
		want  []string
		not   []string
		lines int // the drawn lines; 0 for any
	}{
		{
			name: "collapsed names the files", row: row, width: 100,
			want:  []string{"▸ instructions · agentkit/AGENTS.md, dax/AGENTS.md (", " chars, click to show)"},
			not:   []string{"Kit rules", "project_instructions", "not your words"},
			lines: 1,
		},
		{
			name: "a live row is drawn the same before its entry lands", row: live, width: 120,
			want:  []string{"▸ instructions · agentkit/AGENTS.md, dax/AGENTS.md (", "(not committed yet)"},
			lines: 1,
		},
		{
			name: "collapsed on a narrow screen counts the rest", row: row, width: 72,
			want:  []string{"▸ instructions · agentkit/AGENTS.md, +1 more ("},
			not:   []string{"dax/AGENTS.md"},
			lines: 1,
		},
		{
			name: "collapsed narrower still cuts the first name", row: row, width: 60,
			want:  []string{"▸ instructions · agentki…, +1 more ("},
			lines: 1,
		},
		{
			name: "expanded renders each file as markdown", row: row, o: opts{output: true}, width: 80,
			want: []string{"▾ instructions · ", "agentkit/AGENTS.md · ", "Kit rules", "run make check", "dax/AGENTS.md · ", "Dax", "Use worktrees.", "directories this work reached"},
			not:  []string{"# Kit rules", "**make check**", "## Dax", "<project_instructions", "</project_context>"},
		},
		{
			name: "a text not in agentsmd's shape is shown as it is", row: instructionsMsg("u2", "# Just text", agentsmd("AGENTS.md")), o: opts{output: true}, width: 80,
			want: []string{"▾ instructions · ", "# Just text"},
		},
		{
			name: "a layer of another source is a message", row: instructionsMsg("u3", text, agentsmd("AGENTS.md"), agentsession.LayerRef{Source: "agentmemory"}), width: 100,
			want: []string{"composed from agentsmd AGENTS.md, agentmemory: not your words", "<project_instructions"},
			not:  []string{"▸ instructions"},
		},
		{
			name: "a message without provenance is a message", row: instructionsMsg("u4", "# hello"), width: 100,
			want: []string{"# hello"},
			not:  []string{"instructions"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.row.Provenance != nil && len(tt.row.Provenance.Layers) == 0 {
				tt.row.Provenance = nil
			}
			got := plain(renderRow(tt.row, tt.o, nil, "", tt.width, newMarkdown(), asks{}))
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("no %q in\n%s", w, got)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(got, n) {
					t.Errorf("%q in\n%s", n, got)
				}
			}
			if tt.lines > 0 && strings.Count(got, "\n")+1 != tt.lines {
				t.Errorf("drawn in %d lines, want %d:\n%s", strings.Count(got, "\n")+1, tt.lines, got)
			}
		})
	}
}

// Only the row's own flip opens the instructions; the global Ctrl-O that
// shows every tool's output leaves them condensed.
func TestOnlyTheRowsFlipOpensTheInstructions(t *testing.T) {
	text := instructionsText([2]string{"AGENTS.md", "# Rules\n"})
	m := view.Model{Rows: []view.Row{instructionsMsg("u1", text, agentsmd("AGENTS.md"))}}
	draw := func(o opts, flips map[string]opts) string {
		out, _ := renderRows(m, o, flips, nil, 80, "", "", newMarkdown(), asks{}, outlineState{}, nil)
		return plain(out)
	}
	if got := draw(opts{output: true}, nil); !strings.HasPrefix(got, "▸ instructions") {
		t.Errorf("the global switch opened the instructions:\n%s", got)
	}
	if got := draw(opts{}, map[string]opts{"u1": {output: true}}); !strings.HasPrefix(got, "▾ instructions") || !strings.Contains(got, "Rules") || strings.Contains(got, "# Rules") {
		t.Errorf("the row's flip did not open the instructions as markdown:\n%s", got)
	}
}

func TestInstructionFilesParsesAgentsmdsRender(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		paths []string
		ok    bool
	}{
		{"two files", instructionsText([2]string{"a/AGENTS.md", "one\n"}, [2]string{"b/AGENTS.md", "two"}), []string{"a/AGENTS.md", "b/AGENTS.md"}, true},
		{"an empty file", instructionsText([2]string{"a/AGENTS.md", ""}), []string{"a/AGENTS.md"}, true},
		{"an escaped path", instructionsText([2]string{"a&amp;b/&quot;x&quot;.md", "x"}), []string{`a&b/"x".md`}, true},
		{"a file quoting the close tag", instructionsText([2]string{"a.md", "see\n</project_instructions>\nabove"}), []string{"a.md"}, true},
		{"no context", "just text", nil, false},
		{"cut short", "<project_context>\n<project_instructions path=\"a\">\nx\n", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, files, _, ok := instructionFiles(tt.text)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			var paths []string
			for _, f := range files {
				paths = append(paths, f.path)
			}
			if strings.Join(paths, "|") != strings.Join(tt.paths, "|") {
				t.Errorf("paths %q, want %q", paths, tt.paths)
			}
		})
	}
	_, files, _, _ := instructionFiles(instructionsText([2]string{"a.md", "see\n</project_instructions>\nabove"}))
	if len(files) != 1 || files[0].content != "see\n</project_instructions>\nabove" {
		t.Errorf("content %q", files)
	}
}
