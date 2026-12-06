package view

import (
	"slices"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
)

// The path's first instructions are a prompt row at the config entry
// that sets them, with the parts the settings fold resolves; a later
// delta that names an unchanged part by its hash is a change row with
// that part's text resolved; a config entry that leaves the
// instructions alone adds no row.
func TestTheSystemPromptIsARowWhereItIsSetAndWhereItChanges(t *testing.T) {
	l := newLog(t)
	first := &agentsession.ConfigEntry{Model: "m1", InstructionsParts: []agentsession.InstructionPart{
		{ID: "product", Source: "product", Text: "You are dax."},
		{ID: "agents", Source: "agents.md", Text: "Run make check."},
		{ID: "skills", Source: "skills", Text: "No skills."},
	}}
	l.append(first)
	l.append(itemEntry(msg("u1", "user", "one"), ""))
	m := l.v.Model()
	if len(m.Rows) != 2 || m.Rows[0].Prompt == nil || m.Rows[0].Item != nil {
		t.Fatalf("rows %+v: want the prompt row, then the message", m.Rows)
	}
	p := m.Rows[0].Prompt
	if p.Change || len(p.Parts) != 3 || p.Parts[0] != (PromptPart{ID: "product", Source: "product", Text: "You are dax."}) {
		t.Errorf("prompt %+v", p)
	}
	if p.Text != agentsession.JoinInstructions(first.InstructionsParts) {
		t.Errorf("text %q", p.Text)
	}

	settings := agentsession.Settings{}.Apply(first)
	delta := settings.InstructionsDelta([]agentsession.InstructionPart{
		{ID: "product", Source: "product", Text: "You are dax."},
		{ID: "agents", Source: "agents.md", Text: "Run make test."},
		{ID: "memory", Source: "memory", Text: "Remember."},
	})
	if delta == nil {
		t.Fatal("no delta")
	}
	l.append(delta)
	l.append(&agentsession.ConfigEntry{Model: "m2"})
	l.append(itemEntry(msg("u2", "user", "two"), ""))
	m = l.v.Model()
	if len(m.Rows) != 4 || m.Rows[2].Prompt == nil {
		t.Fatalf("rows %+v: want a change row before the second message and none for the model's change", m.Rows)
	}
	c := m.Rows[2].Prompt
	if !c.Change || !slices.Equal(c.Added, []string{"memory"}) || !slices.Equal(c.Changed, []string{"agents"}) || !slices.Equal(c.Removed, []string{"skills"}) {
		t.Errorf("change %+v", c)
	}
	if c.Parts[0].Text != "You are dax." || c.Parts[0].Unresolved {
		t.Errorf("the part the delta named by hash was not resolved: %+v", c.Parts[0])
	}
	// The model's rows are copies: changing them changes nothing kept.
	c.Parts[0].Text = "changed"
	if again := l.v.Model(); again.Rows[2].Prompt.Parts[0].Text != "You are dax." {
		t.Error("the model shares the prompt with the view")
	}
}

// Instructions written as one string, with no parts, are a prompt row
// of the string alone.
func TestOneStringOfInstructionsIsAPromptRow(t *testing.T) {
	l := newLog(t)
	s := "Be brief."
	l.append(&agentsession.ConfigEntry{Instructions: &s})
	m := l.v.Model()
	if len(m.Rows) != 1 || m.Rows[0].Prompt == nil || m.Rows[0].Prompt.Text != s || m.Rows[0].Prompt.Parts != nil {
		t.Fatalf("rows %+v", m.Rows)
	}
}

// A config entry that lists the same parts in another order changes the
// instructions the model is sent, and no part is added, rewritten or
// dropped: the change row says it reordered them.
func TestAReorderedPromptIsAChangeRowThatSaysSo(t *testing.T) {
	l := newLog(t)
	l.append(&agentsession.ConfigEntry{Model: "m1", InstructionsParts: []agentsession.InstructionPart{
		{ID: "product", Source: "product", Text: "You are dax."},
		{ID: "agents", Source: "agents.md", Text: "Run make check."},
	}})
	l.append(&agentsession.ConfigEntry{Model: "m1", InstructionsParts: []agentsession.InstructionPart{
		{ID: "agents", Source: "agents.md", Text: "Run make check."},
		{ID: "product", Source: "product", Text: "You are dax."},
	}})
	l.append(itemEntry(msg("u1", "user", "one"), ""))
	m := l.v.Model()
	if len(m.Rows) != 3 || m.Rows[1].Prompt == nil {
		t.Fatalf("rows %+v: want the prompt, a change row, the message", m.Rows)
	}
	c := m.Rows[1].Prompt
	if !c.Change || !c.Reordered || len(c.Added)+len(c.Changed)+len(c.Removed) != 0 {
		t.Errorf("reorder %+v: want Change and Reordered, no part added, changed or removed", c)
	}
}
