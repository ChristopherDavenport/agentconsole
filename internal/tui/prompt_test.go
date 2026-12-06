package tui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// promptModel is a conversation that opens with the system prompt and
// later changes it.
func promptModel() view.Model {
	parts := []view.PromptPart{
		{ID: "product", Source: "product", Text: "You are dax."},
		{ID: "agents", Source: "agents.md", Text: "Run make check."},
	}
	msg := func(id, role, text string) view.Row {
		return view.Row{EntryID: id, Item: &openresponses.Message{Role: openresponses.Role(role), Content: openresponses.Contents{&openresponses.OutputText{Text: text}}}}
	}
	return view.Model{Session: "s1", Rows: []view.Row{
		{EntryID: "c1", Prompt: &view.Prompt{Text: "You are dax.\n\nRun make check.", Parts: parts, Omitted: []string{"memory"}}},
		msg("u1", "user", "hello"),
		{EntryID: "c2", Prompt: &view.Prompt{Text: "You are dax.", Parts: parts[:1], Change: true, Removed: []string{"agents"}}},
		msg("u2", "user", "again"),
	}}
}

func newPromptTUI(t *testing.T, options ...tui.Option) *tui.Model {
	t.Helper()
	a := newApp(t, cfgWith(say(nil, nil, "hi")))
	a.mu.Lock()
	m := tui.New(a.ctx, a.record, a.ctl, client.Direct(a.ctl), options...)
	a.mu.Unlock()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tui.ModelMsg{Model: promptModel()})
	return m
}

func clickText(t *testing.T, m *tui.Model, sub string) {
	t.Helper()
	for y, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if i := strings.Index(l, sub); i >= 0 {
			x := ansi.StringWidth(l[:i])
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
			return
		}
	}
	t.Fatalf("no line holds %q:\n%s", sub, ansi.Strip(m.View().Content))
}

// The system prompt is one condensed line at the top, a change to it
// one line where it happened; a click on the selected row shows its
// parts, the omitted ones named; the option leaves both rows out.
func TestTheSystemPromptIsACondensedRow(t *testing.T) {
	m := newPromptTUI(t)
	s := ansi.Strip(m.View().Content)
	if !strings.Contains(s, "▸ system prompt · 2 parts, 29 chars (click to show)") {
		t.Fatalf("no condensed prompt row:\n%s", s)
	}
	if !strings.Contains(s, "▸ system prompt changed (-agents) · 1 part, 12 chars (click to show)") {
		t.Fatalf("no change row:\n%s", s)
	}
	if strings.Contains(s, "Run make check.") {
		t.Fatalf("the prompt's text is shown collapsed:\n%s", s)
	}

	clickText(t, m, "▸ system prompt ·")
	clickText(t, m, "▸ system prompt ·")
	// Each line without the cursor's gutter and the padding.
	ls := strings.Split(ansi.Strip(m.View().Content), "\n")
	for i, l := range ls {
		ls[i] = strings.TrimSpace(strings.TrimPrefix(l, "▶"))
	}
	s = strings.Join(ls, "\n")
	for _, want := range []string{
		"▾ system prompt · 2 parts, 29 chars",
		"product · product · 12 chars\nYou are dax.",
		"agents · agents.md · 15 chars\nRun make check.",
		"omitted: memory",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("expanded prompt lacks %q:\n%s", want, s)
		}
	}
	if !strings.Contains(s, "▸ system prompt changed") {
		t.Errorf("expanding one prompt row expanded the other:\n%s", s)
	}

	h := newPromptTUI(t, tui.WithoutSystemPrompt())
	if s := ansi.Strip(h.View().Content); strings.Contains(s, "system prompt") || !strings.Contains(s, "hello") {
		t.Errorf("hidden, drawn:\n%s", s)
	}
}
