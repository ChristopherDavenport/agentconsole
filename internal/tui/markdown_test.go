package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// plain is s with its escape codes stripped and each line's trailing
// spaces trimmed, as a reader sees it.
func plain(s string) string {
	lines := strings.Split(ansi.Strip(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}

func TestMarkdownDrawsTheMarkupNotItsMarkers(t *testing.T) {
	src := strings.Join([]string{
		"# Plan",
		"",
		"Some **bold**, *italic*, ~~gone~~ and `code`.",
		"",
		"## Steps",
		"",
		"- one",
		"  - nested",
		"",
		"1. first",
		"2. second",
		"",
		"> quoted",
		"",
		"```go",
		"func main() {}",
		"```",
	}, "\n")
	got := plain(newMarkdown().render(src, 40))
	for _, want := range []string{"Plan", "Some bold, italic, gone and \u00a0code\u00a0.", "Steps", "• one", "  • nested", "1. first", "2. second", "▎quoted", "  func main() {}"} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered without %q:\n%s", want, got)
		}
	}
	for _, marker := range []string{"#", "**", "~~", "`", "> "} {
		if strings.Contains(got, marker) {
			t.Errorf("rendered with the marker %q:\n%s", marker, got)
		}
	}
	if lines := strings.Split(got, "\n"); lines[0] != " Plan" || lines[len(lines)-1] != "  func main() {}" {
		t.Errorf("rendered with blank lines around it:\n%q", got)
	}
}

func TestMarkdownInlineCodeIsAnAccent(t *testing.T) {
	for _, tc := range []struct {
		dark   bool
		fg, bg string
	}{{true, "38;5;222", "48;5;236"}, {false, "38;5;130", "48;5;254"}} {
		md := newMarkdown()
		md.setDark(tc.dark)
		if out := md.render("`code`", 40); !strings.Contains(out, tc.fg) || !strings.Contains(out, tc.bg) {
			t.Errorf("dark %v: inline code rendered %q, want %s on %s", tc.dark, out, tc.fg, tc.bg)
		}
		// The text around it is the terminal's own color.
		if out := md.render("plain words", 40); strings.Contains(out, tc.fg) {
			t.Errorf("dark %v: plain text rendered in the code's color: %q", tc.dark, out)
		}
	}
}

func TestMarkdownInlineCodeColorIsTheHosts(t *testing.T) {
	m := &Model{md: newMarkdown()}
	WithMarkdownCode("#00afaf", "")(m)
	if out := m.md.render("`code`", 40); !strings.Contains(out, "38;2;0;175;175") {
		t.Errorf("dark: inline code rendered %q, want the host's #00afaf", out)
	}
	m.md.setDark(false)
	if out := m.md.render("`code`", 40); !strings.Contains(out, "38;5;130") {
		t.Errorf("light: inline code rendered %q, want the default 130 the host left", out)
	}
	// A fenced block keeps its highlighting, not the inline color.
	m.md.setDark(true)
	if out := m.md.render("```go\nfunc main() {}\n```", 40); strings.Contains(out, "38;2;0;175;175") {
		t.Errorf("a code block took the inline color: %q", out)
	}
}

func TestMarkdownLinksAreHyperlinks(t *testing.T) {
	out := newMarkdown().render("see [the docs](https://example.com/docs)", 80)
	if !strings.Contains(out, ansi.SetHyperlink("https://example.com/docs")) && !strings.Contains(out, "\x1b]8;id=") {
		t.Errorf("no hyperlink in %q", out)
	}
	if got := plain(out); !strings.Contains(got, "the docs") || !strings.Contains(got, "https://example.com/docs") {
		t.Errorf("rendered %q, want the link's text and its address", got)
	}
}

func TestMarkdownExpandsTabs(t *testing.T) {
	out := newMarkdown().render("```\nif x {\n\ty\n}\n```", 40)
	if strings.Contains(out, "\t") {
		t.Errorf("a tab is left in %q", out)
	}
	if got := plain(out); !strings.Contains(got, "      y") {
		t.Errorf("the tab is not four columns:\n%s", got)
	}
	if got := expandTabs("ab\tc\n\td"); got != "ab  c\n    d" {
		t.Errorf("expandTabs = %q", got)
	}
}

// sgr matches one SGR sequence.
var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestMarkdownLinesFitAndCloseWhatTheyOpen(t *testing.T) {
	code := "func main() { println(\"a long string, wrapped\") } // and a comment"
	src := "# A heading long enough to wrap\n\nText with **bold that runs on**, a [link that wraps](https://example.com) and `some code`.\n\n- a list item that wraps with **bold words that run on** and `code`\n  - a nested item that wraps as well\n\n10. a tenth item that wraps\n\n> a quote that wraps over a few lines at the narrow widths\n\n| col | other |\n|--|--|\n| cell text | more cell text |\n\n```go\n" + code + "\n```\n\n" +
		"- an item with a code block\n\n  ```go\n  " + code + "\n  ```\n\n  and a second paragraph after it, long enough to wrap\n- next\n\n" +
		"3. a numbered item\n\n   with a second paragraph long enough to wrap\n\n       and indented code too: " + code
	for width := 12; width <= 60; width++ {
		out := newMarkdown().render(src, width)
		if strings.Contains(out, "\x1b_") {
			t.Errorf("width %d: a mark is left in %q", width, out)
		}
		// Every character of the code is drawn: a wrap drops only spaces.
		squeeze := strings.NewReplacer(" ", "", "\n", "")
		if got, want := strings.Count(squeeze.Replace(plain(out)), squeeze.Replace(code)), 3; got != want {
			t.Errorf("width %d: the code is drawn whole %d times, want %d:\n%s", width, got, want, plain(out))
		}
		for i, l := range strings.Split(out, "\n") {
			if w := lipgloss.Width(l); w > width {
				t.Errorf("width %d: line %d is %d wide: %q", width, i, w, l)
			}
			if seqs := sgr.FindAllString(l, -1); len(seqs) > 0 {
				if last := seqs[len(seqs)-1]; last != "\x1b[m" && last != "\x1b[0m" {
					t.Errorf("width %d: line %d leaves a style open: %q", width, i, l)
				}
			}
			if p := plain(l); strings.Contains(p, "quote") || strings.Contains(p, "narrow") {
				if !strings.HasPrefix(p, "▎") {
					t.Errorf("width %d: a quote's line %q has no bar", width, p)
				}
			}
		}
	}
}

func TestMarkdownListItemsWrapUnderTheirText(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
		// same: the rendering is glamour's, untouched.
		same bool
	}{{
		name: "bullet",
		src:  "- first item with quite a lot of text so that it wraps onto another line",
		want: "• first item with quite a lot of text so\n  that it wraps onto another line",
	}, {
		name: "nested bullet",
		src:  "- parent\n  - nested item that also carries enough words to wrap around\n- next",
		want: "• parent\n  • nested item that also carries enough\n    words to wrap around\n• next",
	}, {
		name: "numbered",
		src:  "1. numbered item with enough words to wrap around the width\n2. short",
		want: "1. numbered item with enough words to\n   wrap around the width\n2. short",
	}, {
		name: "two-digit number",
		src:  "10. tenth item with enough words to wrap around the width",
		want: "10. tenth item with enough words to wrap\n    around the width",
	}, {
		name: "task",
		src:  "- [ ] a task with enough words to wrap around the width",
		want: "[ ] a task with enough words to wrap\n    around the width",
	}, {
		name: "inline code and bold",
		src:  "- **bold start** item with `code` and enough **bold words** to wrap around",
		want: "• bold start item with \u00a0code\u00a0 and enough\n  bold words to wrap around",
	}, {
		name: "soft break",
		src:  "- one line\n  and the next",
		want: "• one line and the next",
	}, {
		name: "quote",
		src:  "> a quote with enough words to wrap around the width here",
		want: "▎a quote with enough words to wrap\n▎around the width here",
		same: true,
	}, {
		name: "paragraph",
		src:  "Here the first line is filled up to the 1. and then more words follow on the next line ok",
		want: "Here the first line is filled up to the\n1. and then more words follow on the\nnext line ok",
		same: true,
	}, {
		name: "code block",
		src:  "```\n- a code line that is long enough to wrap\n1. and another code line long enough to wrap\n```",
		same: true,
	}, {
		name: "table",
		src:  "| a | b |\n|---|---|\n| 1. x | - y |\n| 2. z | w |",
		same: true,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			const width = 40
			md := newMarkdown()
			out := md.render(tc.src, width)
			got := plain(out)
			if tc.want != "" && got != tc.want {
				t.Errorf("rendered\n%s\nwant\n%s", got, tc.want)
			}
			if tc.same {
				tr, err := glamour.NewTermRenderer(glamour.WithStyles(mdStyle(md.dark, md.inline)), glamour.WithWordWrap(width))
				if err != nil {
					t.Fatal(err)
				}
				raw, err := tr.Render(tc.src)
				if err != nil {
					t.Fatal(err)
				}
				if raw = trimBlankLines(raw); out != raw {
					t.Errorf("rendered\n%q\nglamour's own\n%q", out, raw)
				}
			}
			for i, l := range strings.Split(out, "\n") {
				if w := ansi.StringWidth(l); w > width {
					t.Errorf("line %d is %d wide: %q", i, w, l)
				}
			}
		})
	}
}

func TestMarkdownWrapsCodeAndParagraphsUnderTheirIndent(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
		// keeps: a color the continuation of a code line is drawn in.
		keeps string
	}{{
		name:  "fenced code line",
		src:   "```go\nfunc main() { println(\"a code line that is long enough to wrap around the forty columns\") }\nx := 1\n```",
		want:  "  func main() { println(\"a code line\n  that is long enough to wrap around the\n  forty columns\") }\n  x := 1",
		keeps: "\x1b[38;5;173mthat is long",
	}, {
		name: "indented code line",
		src:  "    indented code line that is long enough to wrap around the forty",
		want: "  indented code line that is long enough\n  to wrap around the forty",
	}, {
		name: "code line with no space to break at",
		src:  "```\nverylongtokenwithoutanyspacesatallthatmustbehardwrappedsomewhere\n```",
		want: "  verylongtokenwithoutanyspacesatallthat\n  mustbehardwrappedsomewhere",
	}, {
		name: "code line in a list item",
		src:  "- item\n\n  ```\n  a code line that is long enough to wrap around the forty columns\n  ```\n- next",
		want: "• item\n  a code line that is long enough to\n  wrap around the forty columns\n\n• next",
	}, {
		name: "code line in a quote",
		src:  "> ```\n> a code line that is long enough to wrap around the forty columns\n> ```",
		want: "▎\n▎  a code line that is long enough to\n▎  wrap around the forty columns\n▎",
	}, {
		name: "two paragraphs in an item",
		src:  "- item\n\n  second paragraph that is long enough to wrap around the width\n- next",
		want: "• item\n\n  second paragraph that is long enough\n  to wrap around the width\n• next",
	}, {
		name: "two paragraphs in a numbered item",
		src:  "1. item\n\n   second paragraph that is long enough to wrap around the width\n\n   third\n2. next",
		want: "1. item\n\n   second paragraph that is long enough\n   to wrap around the width\n\n   third\n2. next",
	}, {
		name: "two paragraphs in a nested item",
		src:  "- a\n  - nested item\n\n    nested second paragraph long enough to wrap\n- next",
		want: "• a\n  • nested item\n\n    nested second paragraph long enough\n    to wrap\n• next",
	}, {
		name: "paragraph after a code block in an item",
		src:  "- item\n\n  ```\n  code\n  ```\n\n  after the code\n- next",
		want: "• item\n  code\n\n  after the code\n• next",
	}, {
		name: "paragraph after a quote in an item",
		src:  "- item\n\n  > a quote inside an item long enough to wrap around the width\n\n  after the quote\n- next",
		want: "• item\n▎a quote inside an item long enough to\n▎wrap around the width\n\n  after the quote\n• next",
	}, {
		name: "paragraph after a nested list",
		src:  "- item\n  - nested\n\n  after the nested list\n- next",
		want: "• item\n  • nested\n\n  after the nested list\n• next",
	}, {
		// goldmark ends the code's last line with a newline of its own,
		// which it appends past the source: where the marks are kept.
		name: "paragraph in an item before code that ends the source",
		src:  "- item\n\n  second paragraph\n\n```\ncode",
		want: "• item\n\n  second paragraph\n\n  code",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			const width = 40
			out := newMarkdown().render(tc.src, width)
			if got := plain(out); got != tc.want {
				t.Errorf("rendered\n%s\nwant\n%s", got, tc.want)
			}
			if tc.keeps != "" && !strings.Contains(out, tc.keeps) {
				t.Errorf("the continuation lost its color %q: %q", tc.keeps, out)
			}
			if strings.Contains(out, "\x1b_") {
				t.Errorf("a mark is left in %q", out)
			}
			for i, l := range strings.Split(out, "\n") {
				if w := ansi.StringWidth(l); w > width {
					t.Errorf("line %d is %d wide: %q", i, w, l)
				}
			}
		})
	}
}

func TestMarkdownKeepsWhatTheLastLayoutRendered(t *testing.T) {
	md := newMarkdown()
	md.render("one", 40)
	md.sweep()
	if _, ok := md.cache[mdKey{"one", 40}]; !ok {
		t.Fatal("a rendering is not kept for the next layout")
	}
	md.render("two", 40)
	md.sweep()
	if _, ok := md.cache[mdKey{"one", 40}]; ok {
		t.Error("a rendering the last layout did not use is still kept")
	}
	if _, ok := md.cache[mdKey{"two", 40}]; !ok {
		t.Error("the last layout's rendering is not kept")
	}
}

func TestOnlyTheAssistantsMessagesAreMarkdown(t *testing.T) {
	msg := func(role openresponses.Role, text string) view.Row {
		return view.Row{EntryID: string(role), Item: &openresponses.Message{Role: role, Content: openresponses.Contents{&openresponses.OutputText{Text: text}}}}
	}
	m := view.Model{Rows: []view.Row{
		msg(openresponses.RoleUser, "**as typed**"),
		msg(openresponses.RoleAssistant, "**rendered** [link](https://example.com)"),
	}}
	out, _ := renderRows(m, opts{}, nil, nil, 40, "", "", newMarkdown(), asks{}, outlineState{}, nil)
	got := plain(out)
	if !strings.Contains(got, "**as typed**") {
		t.Errorf("the user's message is not shown as typed:\n%s", got)
	}
	if !strings.Contains(got, "rendered link") || strings.Contains(got, "**rendered**") {
		t.Errorf("the assistant's message is not rendered:\n%s", got)
	}
	// The row's wrap to the conversation's width keeps the hyperlink.
	if !strings.Contains(out, "\x1b]8;") || !strings.Contains(out, ";https://example.com\a") {
		t.Errorf("the hyperlink is lost in the conversation: %q", out)
	}
}

// A code block with no lines, which every fence is as a stream opens it,
// is rendered: laying it out once took the line holding both of its
// marks for a block again, forever, and the program's goroutine with it.
func TestMarkdownRendersAnEmptyCodeBlock(t *testing.T) {
	for _, src := range []string{
		"a\n\n```",
		"a\n\n```sh",
		"a\n\n```sh\n",
		"a\n\n```sh\n```",
		"a\n\n```sh\n```\n\nb",
		"- a\n\n  ```sh\n",
		"> ```\n",
		"```\n```\n\n```\nx\n```",
	} {
		t.Run(src, func(t *testing.T) {
			done := make(chan string, 1)
			go func() { done <- newMarkdown().render(src, 40) }()
			select {
			case out := <-done:
				if strings.Contains(out, "agentconsole:") {
					t.Errorf("a mark is left in %q", out)
				}
				if !strings.Contains(src, "a") {
					return
				}
				if !strings.Contains(ansi.Strip(out), "a") {
					t.Errorf("the text before the block is gone: %q", out)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the render did not return")
			}
		})
	}
}
