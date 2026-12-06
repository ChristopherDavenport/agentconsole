package tui

import (
	"fmt"
	"html"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// agentsmdSource is the layer source of an instruction file (agentturn's
// Layer: "agentsmd" for an instruction file, its ID the file's path).
const agentsmdSource = "agentsmd"

// isInstructions reports whether row is the project's instructions the
// host composed into a user message: a user message whose provenance
// names instruction layers, every one an instruction file. It is told
// by the record's marks, never by the text.
func isInstructions(row view.Row) bool {
	it, ok := row.Item.(*openresponses.Message)
	if !ok || it.Role != openresponses.RoleUser || row.Prompt != nil || row.Words == agentsession.WordsPerson {
		return false
	}
	p := row.Provenance
	if p == nil || len(p.Layers) == 0 {
		return false
	}
	for _, l := range p.Layers {
		if l.Source != agentsmdSource {
			return false
		}
	}
	return true
}

// instructionFile is one file of the instructions as the message holds
// it: its path, unescaped, and its content.
type instructionFile struct {
	path, content string
}

// The pieces agentsmd.Render writes around each file.
const (
	contextOpen  = "<project_context>\n"
	contextClose = "</project_context>"
	fileOpen     = `<project_instructions path="`
	fileOpenEnd  = "\">\n"
	fileClose    = "\n</project_instructions>\n"
)

// instructionFiles parses the files out of the text agentsmd.Render
// wrote: one project_instructions element per file inside
// project_context, with what the host wrote before and after it. ok is
// false for a text that is not in that shape.
//
// A file's content is not escaped, so a file that quotes the closing
// tag would end early; a closing tag counts only where the next file's
// opening tag or the end of the context follows it.
func instructionFiles(text string) (before string, files []instructionFile, after string, ok bool) {
	i := strings.Index(text, contextOpen)
	if i < 0 {
		return "", nil, "", false
	}
	before, rest := text[:i], text[i+len(contextOpen):]
	for strings.HasPrefix(rest, fileOpen) {
		rest = rest[len(fileOpen):]
		end := strings.Index(rest, fileOpenEnd)
		if end < 0 {
			return "", nil, "", false
		}
		path := html.UnescapeString(rest[:end])
		rest = rest[end+len(fileOpenEnd):]
		// The content ends with a newline Render ensures; the close
		// follows it. Search from just before the content so an empty
		// file's close is found too.
		body := "\n" + rest
		at, from := -1, 0
		for {
			k := strings.Index(body[from:], fileClose)
			if k < 0 {
				break
			}
			k += from
			next := body[k+len(fileClose):]
			if strings.HasPrefix(next, fileOpen) || strings.HasPrefix(next, contextClose) {
				at = k
				break
			}
			from = k + 1
		}
		if at < 0 {
			return "", nil, "", false
		}
		files = append(files, instructionFile{path: path, content: body[1:max(at, 1)]})
		rest = body[at+len(fileClose):]
	}
	if !strings.HasPrefix(rest, contextClose) || len(files) == 0 {
		return "", nil, "", false
	}
	return before, files, rest[len(contextClose):], true
}

// instructionsRow draws the project's instructions the host composed
// into a user message (isInstructions): collapsed, one dim line naming
// the files, like the system prompt's row; open, each file under a dim
// line naming it, its content rendered as Markdown, as the files are
// written. A text not in agentsmd's shape is shown as it is, plain.
func instructionsRow(row view.Row, open bool, tag string, width int, md *markdown) string {
	it := row.Item.(*openresponses.Message)
	text := it.Text()
	before, files, after, ok := instructionFiles(text)
	var names []string
	for _, l := range row.Provenance.Layers {
		if l.ID != "" {
			names = append(names, partName(l.ID))
		}
	}
	if len(names) == 0 {
		for _, f := range files {
			names = append(names, partName(f.path))
		}
	}
	size := compactTokens(len([]rune(text))) + " chars"
	tag = trustTag(row.Provenance) + tag
	if !open {
		suffix := " (" + size + ", click to show)"
		head := "▸ instructions"
		// The names give way to the width, the rest of the line does not.
		room := width - lipgloss.Width(head+suffix+tag) - len(" · ")
		return dimStyle.Render(head+namesIn(names, room)+suffix) + tag
	}
	ls := []string{dimStyle.Render("▾ instructions · "+size) + tag}
	if !ok {
		return strings.Join(append(ls, ansi.Wrap(view.Clean(text), max(width, 1), "")), "\n")
	}
	if s := strings.TrimSpace(view.Clean(before)); s != "" {
		ls = append(ls, dimStyle.Render(ansi.Wrap(s, max(width, 1), "")))
	}
	for _, f := range files {
		ls = append(ls, dimStyle.Render(fmt.Sprintf("%s · %d chars", partName(f.path), len([]rune(f.content)))))
		if body := md.render(view.Clean(f.content), max(width, 1)); body != "" {
			ls = append(ls, body)
		}
	}
	if s := strings.TrimSpace(view.Clean(after)); s != "" {
		ls = append(ls, ansi.Wrap(s, max(width, 1), ""))
	}
	return strings.Join(ls, "\n")
}

// namesIn is " · " and names joined by commas, as many as fit in room
// columns with "+K more" for the rest; "" for no names.
func namesIn(names []string, room int) string {
	if len(names) == 0 {
		return ""
	}
	for n := len(names); n > 0; n-- {
		s := strings.Join(names[:n], ", ")
		if n < len(names) {
			s += fmt.Sprintf(", +%d more", len(names)-n)
		}
		if n == 1 || ansi.StringWidth(s) <= room {
			if ansi.StringWidth(s) > room {
				// Not even one name fits: cut it, keeping the count.
				more := ""
				if len(names) > 1 {
					more = fmt.Sprintf(", +%d more", len(names)-1)
				}
				s = ansi.Truncate(names[0], max(room-ansi.StringWidth(more), 8), "…") + more
			}
			return " · " + s
		}
	}
	return ""
}
