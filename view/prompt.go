package view

import (
	"slices"

	"github.com/ChristopherDavenport/agentsession"
)

// Prompt is the system prompt a config entry puts in force: the
// instructions the model is sent from that entry on, as agentsession's
// settings fold resolves them. A row carries one where the path's first
// instructions are set and where a later config entry changes them, so
// a reader sees what the model was told without opening the record.
type Prompt struct {
	// Text is the instructions in force, whole: the parts joined, or
	// the one string an entry wrote without parts.
	Text string
	// Parts are the parts the instructions are composed of, in order;
	// nil when they are one string.
	Parts []PromptPart
	// Omitted are the IDs of the parts the writer left out of the
	// instructions in force.
	Omitted []string
	// Change is set on a row after the path's first prompt: the
	// instructions in force before the entry were not these.
	Change bool
	// Added, Changed and Removed name the parts the change added,
	// rewrote (text or source) and dropped, by ID, in order.
	Added, Changed, Removed []string
	// Reordered is set on a change that only put the same parts in a new
	// order: the instructions the model is sent differ, though no part
	// was added, rewritten or dropped.
	Reordered bool
}

// PromptPart is one part of a [Prompt].
type PromptPart struct {
	ID, Source, Text string
	// Unresolved is set when the path could not rebuild the part's
	// text (agentsession.InstructionPart.Unresolved): Text is empty.
	Unresolved bool
}

// promptOf is the prompt in force after a config entry took prev to
// next, nil when the entry left the instructions as they were.
func promptOf(prev, next agentsession.Settings) *Prompt {
	before, after := promptIn(prev), promptIn(next)
	if samePrompt(before, after) {
		return nil
	}
	if before.Text == "" && len(before.Parts) == 0 && len(before.Omitted) == 0 {
		return &after
	}
	after.Change = true
	old := map[string]PromptPart{}
	for _, p := range before.Parts {
		old[p.ID] = p
	}
	now := map[string]bool{}
	for _, p := range after.Parts {
		now[p.ID] = true
		o, ok := old[p.ID]
		switch {
		case !ok:
			after.Added = append(after.Added, p.ID)
		case o != p:
			after.Changed = append(after.Changed, p.ID)
		}
	}
	for _, p := range before.Parts {
		if !now[p.ID] {
			after.Removed = append(after.Removed, p.ID)
		}
	}
	if len(after.Added)+len(after.Changed)+len(after.Removed) == 0 {
		// The same parts, unchanged, in another order: the lengths match,
		// so the IDs compare position by position.
		after.Reordered = !slices.EqualFunc(before.Parts, after.Parts, func(a, b PromptPart) bool { return a.ID == b.ID })
	}
	return &after
}

// promptIn copies the instructions in force out of s.
func promptIn(s agentsession.Settings) Prompt {
	p := Prompt{Text: s.Instructions}
	for _, x := range s.InstructionsParts {
		p.Parts = append(p.Parts, PromptPart{ID: x.ID, Source: x.Source, Text: x.Text, Unresolved: x.Unresolved()})
	}
	for _, o := range s.InstructionsOmitted {
		if o.ID != "" {
			p.Omitted = append(p.Omitted, o.ID)
		}
	}
	return p
}

func samePrompt(a, b Prompt) bool {
	return a.Text == b.Text && slices.Equal(a.Parts, b.Parts) && slices.Equal(a.Omitted, b.Omitted)
}
