package tui

// Attachments: a paste that is not text (an image the clipboard holds)
// is put in the input as a reference, [image #1], where the cursor is,
// and the line is sent with each attachment whose reference it still
// holds, at its place. The bytes are the host's to read (the client
// reads no file and knows no platform's clipboard of images), through
// the function WithPasteAttachment gives.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// Attachment is a paste that is not text, as the host's paste function
// made it: Part is what the line sends at the reference's place (an
// input_image), and Kind names it in the reference ("image" reads
// [image #1]).
type Attachment struct {
	Kind string
	Part openresponses.Content
}

// Attached is an attachment a submitted line holds, by the reference
// to it the line's text holds.
type Attached struct {
	Ref  string
	Kind string
	Part openresponses.Content
}

// WithPasteAttachment has a paste (the paste chords, Ctrl-V, Alt-V, or a
// terminal's paste that brings no text) ask fn first for what the
// clipboard holds that is not text. ok false is nothing of the kind: the
// clipboard's text is pasted as before. An error is shown and nothing
// is pasted. fn runs off the program's goroutine.
func WithPasteAttachment(fn func(context.Context) (a Attachment, ok bool, err error)) Option {
	return func(m *Model) { m.pasteAttach = fn }
}

// attachMsg is the paste function's answer.
type attachMsg struct {
	a   Attachment
	err error
}

// attachments are what the input's pastes put in it, by reference, for
// the program's life: a line given back to the input, or brought back
// from the history, sends what its references name.
type attachments struct {
	n    int
	refs map[string]Attachment
}

// add keeps a and returns the reference to it.
func (as *attachments) add(a Attachment) string {
	if as.refs == nil {
		as.refs = map[string]Attachment{}
	}
	as.n++
	kind := strings.ReplaceAll(view.CleanLine(a.Kind), "]", "")
	if kind == "" {
		kind = "attachment"
	}
	ref := "[" + kind + " #" + strconv.Itoa(as.n) + "]"
	as.refs[ref] = a
	return ref
}

// in are the attachments text refers to, in the order their references
// first appear in it.
func (as *attachments) in(text string) []Attached {
	type at struct {
		i int
		a Attached
	}
	var found []at
	for ref, a := range as.refs {
		if i := strings.Index(text, ref); i >= 0 {
			found = append(found, at{i, Attached{Ref: ref, Kind: a.Kind, Part: a.Part}})
		}
	}
	slices.SortFunc(found, func(x, y at) int { return x.i - y.i })
	out := make([]Attached, len(found))
	for i, f := range found {
		out[i] = f.a
	}
	return out
}

// Content is a line's text with its attachments, each just after the
// first place its reference appears: the text up to and with the
// reference, then the attachment, and so on. With none it is the text
// alone, as openresponses.UserText makes it.
func Content(text string, atts []Attached) openresponses.Contents {
	var out openresponses.Contents
	rest := text
	for _, a := range atts {
		i := strings.Index(rest, a.Ref)
		if i < 0 {
			continue
		}
		end := i + len(a.Ref)
		out = append(out, &openresponses.InputText{Text: rest[:end]}, a.Part)
		rest = rest[end:]
	}
	if rest != "" || len(out) == 0 {
		out = append(out, &openresponses.InputText{Text: rest})
	}
	return out
}

// pasteAttachment asks the host's paste function, and with nothing that
// is not text, falls back to text (the clipboard's, read by readText,
// or nothing).
func (m *Model) pasteAttachment(readText func() tea.Msg) tea.Cmd {
	fn, ctx := m.pasteAttach, m.ctx
	return func() tea.Msg {
		if fn != nil {
			a, ok, err := fn(ctx)
			if err != nil {
				return attachMsg{err: err}
			}
			if ok && a.Part != nil {
				return attachMsg{a: a}
			}
		}
		if readText == nil {
			return nil
		}
		return readText()
	}
}

// attached puts what a paste function made in the input, as its
// reference at the cursor, through the paste path: only while the
// input is on screen and taking text.
func (m *Model) attached(msg attachMsg) tea.Cmd {
	if msg.err != nil {
		m.err = "paste: " + view.CleanLine(msg.err.Error())
		m.relayout()
		return nil
	}
	if !m.typing() {
		return nil
	}
	m.err = ""
	ref := m.atts.add(msg.a)
	return m.paste(tea.PasteMsg{Content: ref})
}

// attachmentLine is the parts of a message that are not text, as one
// dim line: each an image, a file or a video, with what its URL says
// of it. "" for a message of text alone.
func attachmentLine(cs openresponses.Contents) string {
	var out []string
	for _, c := range cs {
		switch p := c.(type) {
		case *openresponses.InputImage:
			out = append(out, "▣ image"+mediaNote(p.ImageURL))
		case *openresponses.InputFile:
			s := "▣ file"
			if p.Filename != "" {
				s += " " + view.CleanLine(p.Filename)
			}
			out = append(out, s+mediaNote(p.FileData))
		case *openresponses.InputVideo:
			out = append(out, "▣ video"+mediaNote(p.VideoURL))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return dimStyle.Render(strings.Join(out, "  "))
}

// withAttachments is a message's body with the line saying its parts
// that are not text under it, cut to width.
func withAttachments(body string, cs openresponses.Contents, width int) string {
	line := attachmentLine(cs)
	if line == "" {
		return body
	}
	line = ansi.Truncate(line, max(width, 1), "…")
	if body == "" {
		return line
	}
	return body + "\n" + line
}

// mediaNote is what a part's URL says of it: a data URL's type and
// size, a web URL itself; nothing of a sidecar reference or a file id.
func mediaNote(url string) string {
	switch {
	case strings.HasPrefix(url, "data:"):
		head, data, ok := strings.Cut(url[len("data:"):], ",")
		if !ok {
			return ""
		}
		mt, _, _ := strings.Cut(head, ";")
		size := len(data)
		if strings.HasSuffix(head, ";base64") {
			size = len(data)*3/4 - (len(data) - len(strings.TrimRight(data, "=")))
		}
		return " " + view.CleanLine(mt) + " " + byteSize(size)
	case strings.HasPrefix(url, "http://"), strings.HasPrefix(url, "https://"):
		return " " + view.CleanLine(url)
	}
	return ""
}

// byteSize is n bytes as a person reads it: 900 B, 84 KB, 1.2 MB.
func byteSize(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 1000*1000:
		return fmt.Sprintf("%d KB", (n+500)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
