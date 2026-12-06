package tui

import (
	"fmt"
	"strings"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// WithoutSystemPrompt leaves the system prompt's rows out of the
// conversation: the condensed row at its top and the rows that say a
// config entry changed the instructions.
func WithoutSystemPrompt() Option { return func(m *Model) { m.noPrompt = true } }

// promptRow draws a system prompt's row: one dim line collapsed, like
// collapsed reasoning; expanded, each part under a dim line naming it,
// its text as plain text, then the parts left out.
func promptRow(p *view.Prompt, open bool) string {
	head := "system prompt"
	if p.Change {
		head = "system prompt changed"
		var ds []string
		for _, set := range []struct {
			mark string
			ids  []string
		}{{"+", p.Added}, {"~", p.Changed}, {"-", p.Removed}} {
			for _, id := range set.ids {
				ds = append(ds, set.mark+partName(id))
			}
		}
		switch {
		case len(ds) > 0:
			head += " (" + strings.Join(ds, ", ") + ")"
		case p.Reordered:
			// The same parts in another order still change the text the
			// model is sent; say so rather than an empty change.
			head += " (parts reordered)"
		}
	}
	n := len([]rune(p.Text))
	size := fmt.Sprintf("%s chars", compactTokens(n))
	if len(p.Parts) > 0 {
		size = plural(len(p.Parts), "part") + ", " + size
	}
	if !open {
		return dimStyle.Render(fmt.Sprintf("▸ %s · %s (click to show)", head, size))
	}
	ls := []string{dimStyle.Render(fmt.Sprintf("▾ %s · %s", head, size))}
	if len(p.Parts) == 0 {
		ls = append(ls, view.Clean(p.Text))
	}
	for _, x := range p.Parts {
		meta := partName(x.ID)
		if x.Source != "" {
			meta += " · " + view.CleanLine(x.Source)
		}
		if x.Unresolved {
			ls = append(ls, dimStyle.Render(meta+" · text not on the record"))
			continue
		}
		ls = append(ls, dimStyle.Render(fmt.Sprintf("%s · %d chars", meta, len([]rune(x.Text)))), view.Clean(x.Text))
	}
	if len(p.Omitted) > 0 {
		names := make([]string, len(p.Omitted))
		for i, id := range p.Omitted {
			names[i] = partName(id)
		}
		ls = append(ls, dimStyle.Render("omitted: "+strings.Join(names, ", ")))
	}
	return strings.Join(ls, "\n")
}

// partName is a part's ID as shown, cleaned, and a stand-in for none.
func partName(id string) string {
	if id == "" {
		return "(unnamed)"
	}
	return view.CleanLine(id)
}
