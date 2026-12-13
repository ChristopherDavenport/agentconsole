package tui

import (
	"bytes"
	"regexp"
	"strings"

	gansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// tabWidth is how many columns a tab stands for: CommonMark's tab stop.
const tabWidth = 4

// markdown renders the assistant's messages with glamour: CommonMark with
// GitHub's tables, task lists, strikethrough and bare links, code blocks
// highlighted, wrapped to a width.
//
// What it rendered is kept by source and width until a layout does not
// ask for it again, so a frame of the spinner does not parse the
// conversation again, and a message streaming in leaves only its last
// state behind. A glamour renderer is built once per width.
//
// glamour's own goldmark set-up (glamour.NewTermRenderer) is repeated
// here around its exported renderer, so the source can be parsed, its
// tree touched (see breakItems) and its code blocks read before it is
// rendered.
type markdown struct {
	dark bool
	// profile is the colors the terminal draws, as far as the program
	// was told: all of them until it is.
	profile colorprofile.Profile
	// code draws the code in a tool's lines (see highlighter).
	code *highlighter
	// inline is the color of inline code on a dark background and on a
	// light one (WithMarkdownCode).
	inline    [2]string
	renderers map[int]goldmark.Markdown
	// gen is the theme's generation: it goes up each time the colors the
	// rendering draws in change (setDark, setInline, the terminal's
	// profile), so a row's block rendered in one theme is not kept for
	// another. The row cache keys on it (rowKey.mdGen).
	gen int
	// cache is what the last layout rendered; used what this one has so
	// far, which replaces it at the layout's end.
	cache, used map[mdKey]string
}

type mdKey struct {
	src   string
	width int
}

func newMarkdown() *markdown {
	return &markdown{
		dark:      true,
		profile:   colorprofile.TrueColor,
		code:      newHighlighter(),
		inline:    [2]string{inlineDark, inlineLight},
		renderers: map[int]goldmark.Markdown{},
		cache:     map[mdKey]string{},
		used:      map[mdKey]string{},
	}
}

// WithMarkdownCode sets the color of inline code in the agent's
// markdown on a dark background and on a light one, each a color as
// lipgloss reads it ("214", "#ffaf00"); "" keeps the default of either.
func WithMarkdownCode(dark, light string) Option {
	return func(m *Model) { m.md.setInline(dark, light) }
}

// tone is how the terminal draws color: on a dark background or a light
// one, and with how many colors.
type tone struct {
	dark    bool
	profile colorprofile.Profile
	// code draws the spans that are code, nil to draw them by their role.
	code *highlighter
}

// tone is the terminal's, as far as the program was told; a nil renderer
// takes it as dark with every color.
func (r *markdown) tone() tone {
	if r == nil {
		return tone{dark: true, profile: colorprofile.TrueColor}
	}
	return tone{dark: r.dark, profile: r.profile, code: r.code}
}

// setDark says whether the terminal's background is dark, which picks
// glamour's dark or light style.
func (r *markdown) setDark(dark bool) {
	if r.dark == dark {
		return
	}
	r.dark = dark
	r.gen++
	r.renderers = map[int]goldmark.Markdown{}
	r.cache, r.used = map[mdKey]string{}, map[mdKey]string{}
}

// setInline sets the color of inline code on a dark background and on a
// light one; "" keeps the default of either.
func (r *markdown) setInline(dark, light string) {
	if dark == "" {
		dark = r.inline[0]
	}
	if light == "" {
		light = r.inline[1]
	}
	r.inline = [2]string{dark, light}
	r.gen++
	r.renderers = map[int]goldmark.Markdown{}
	r.cache, r.used = map[mdKey]string{}, map[mdKey]string{}
}

// render is src rendered to lines width columns wide.
func (r *markdown) render(src string, width int) string {
	k := mdKey{src, width}
	if s, ok := r.used[k]; ok {
		return s
	}
	s, ok := r.cache[k]
	if !ok {
		s = r.convert(r.renderer(width), src, width)
	}
	r.used[k] = s
	return s
}

// convert is src rendered by md, width columns wide, and laid out
// again where glamour's wrap goes wrong: a code line's continuation goes
// on at its block's indent (hangCode) and a list item's text under
// itself (hangItems). Source md cannot render is shown as it is.
func (r *markdown) convert(md goldmark.Markdown, src string, width int) string {
	b := []byte(expandTabs(src))
	n := len(b)
	// The marks breakItems puts in the tree are text, which glamour
	// reads from the source: they are kept past its end, where the
	// parser does not read, after a byte of their own. A segment's value
	// is a slice of the source, and goldmark appends a newline to the
	// value of a line it ends (a code block's last, when no newline ends
	// the source): that append lands in the byte after the source, which
	// would otherwise be the mark's escape.
	b = append(b, '\n')
	b = append(b, markPara...)
	doc := md.Parser().Parse(text.NewReader(b[:n]))
	codes := breakItems(doc, b, n)
	var out bytes.Buffer
	if err := md.Renderer().Render(&out, b, doc); err != nil {
		return src
	}
	style := mdStyle(r.dark, r.inline)
	s := hangCode(out.String(), width, codes, codeMargin(style))
	s = hangItems(s, width, listMarks(style))
	return trimBlankLines(unmark(s))
}

// sweep ends a layout: what it did not render is dropped.
func (r *markdown) sweep() {
	r.cache, r.used = r.used, map[mdKey]string{}
	r.code.sweep()
}

// renderer is glamour's renderer for width, in the goldmark glamour
// sets up (GitHub's extensions, definition lists, heading ids), with
// marks around each code block (see hangCode). A resize asks for another
// width; the ones before it are dropped once there are a few.
func (r *markdown) renderer(width int) goldmark.Markdown {
	if md, ok := r.renderers[width]; ok {
		return md
	}
	style := mdStyle(r.dark, r.inline)
	style.CodeBlock.BlockPrefix += markCode
	style.CodeBlock.BlockSuffix = markCodeEnd + style.CodeBlock.BlockSuffix
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	// Set after the extensions, which add HTML renderers of their own.
	md.SetRenderer(renderer.NewRenderer(renderer.WithNodeRenderers(
		util.Prioritized(gansi.NewRenderer(gansi.Options{WordWrap: width, Styles: style}), 1000),
	)))
	if len(r.renderers) >= 4 {
		r.renderers = map[int]goldmark.Markdown{}
	}
	r.renderers[width] = md
	return md
}

// Marks the rendering carries to the layout after glamour's, each an
// application program command, which a terminal ignores and which takes
// no column: where a list item's later paragraph starts, and where a
// code block starts and ends. Text the client did not write cannot
// forge one, as view.Clean drops its escapes; unmark drops them all.
const (
	markPara    = "\x1b_agentconsole:para\x1b\\"
	markCode    = "\x1b_agentconsole:code\x1b\\"
	markCodeEnd = "\x1b_agentconsole:end\x1b\\"
)

// unmark is s without its marks.
func unmark(s string) string {
	if !strings.Contains(s, "\x1b_agentconsole:") {
		return s
	}
	return strings.NewReplacer(markPara, "", markCode, "", markCodeEnd, "").Replace(s)
}

// breakItems readies the tree doc of the source b, whose first n bytes
// are the markdown and the rest a newline and markPara, for glamour, and
// returns the lines of each code block in it, in order.
//
// glamour writes a list item's paragraphs one straight after the other,
// with no break between them ("itemsecond paragraph"), and one after a
// code block on the block's last line. Each paragraph of an item after
// its first starts with a line break, unless what it follows ends in one
// (a quote, a list), and markPara, for hangItems to set it apart under
// the item's text.
func breakItems(doc ast.Node, b []byte, n int) [][]string {
	var codes [][]string
	isText := func(k ast.NodeKind) bool { return k == ast.KindParagraph || k == ast.KindTextBlock }
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node.Kind() {
		case ast.KindFencedCodeBlock, ast.KindCodeBlock:
			var code strings.Builder
			for i := 0; i < node.Lines().Len(); i++ {
				seg := node.Lines().At(i)
				code.Write(seg.Value(b))
			}
			codes = append(codes, strings.Split(strings.TrimSuffix(code.String(), "\n"), "\n"))
		case ast.KindListItem:
			for c := node.FirstChild(); c != nil; c = c.NextSibling() {
				prev := c.PreviousSibling()
				if prev == nil || !isText(c.Kind()) {
					continue
				}
				c.InsertBefore(c, c.FirstChild(), ast.NewTextSegment(text.NewSegment(n+1, len(b))))
				if k := prev.Kind(); k != ast.KindBlockquote && k != ast.KindList {
					br := ast.NewTextSegment(text.NewSegment(n, n))
					br.SetHardLineBreak(true)
					c.InsertBefore(c, c.FirstChild(), br)
				}
			}
		}
		return ast.WalkContinue, nil
	})
	return codes
}

// codeMargin is how many columns in from its surroundings a style sets a
// code block.
func codeMargin(s gansi.StyleConfig) int {
	m := 0
	if s.CodeBlock.Margin != nil {
		m += int(*s.CodeBlock.Margin)
	}
	if s.CodeBlock.Indent != nil {
		m += int(*s.CodeBlock.Indent)
	}
	return m
}

// hangCode has each code line in glamour's output s that ran past width
// go on at its block's indent. glamour wraps a code block with the text
// around it, after indenting it, so a long line went on at the column of
// the block's surroundings (a quote's bar, a list's column, the left
// edge). codes is the source of each block in s, in order; margin how
// far in from its surroundings a block sits.
//
// A block's indent is read off the line its end mark is on, which holds
// only the indent: glamour indents the line after the code's last, and
// the wrap can leave a first line's indent on a line of its own.
func hangCode(s string, width int, codes [][]string, margin int) string {
	if !strings.Contains(s, markCode) {
		return s
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	k := 0
	for i := 0; i < len(lines); {
		if !strings.Contains(lines[i], markCode) {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i
		for j < len(lines) && !strings.Contains(lines[j], markCodeEnd) {
			j++
		}
		var src []string
		if k < len(codes) {
			src = codes[k]
		}
		k++
		if j == i {
			// An empty block (a fence a stream has just opened) has
			// both marks on one line and nothing to lay out: the line
			// goes as it is, or it would be taken for a block again,
			// forever.
			out = append(out, lines[i])
			i++
			continue
		}
		if j == len(lines) {
			out = append(out, lines[i:]...)
			break
		}
		end := lines[j][:strings.Index(lines[j], markCodeEnd)]
		code, split := unwrapCode(lines[i:j], end, src, width, margin)
		if split && len(out) > 0 && strings.TrimRight(ansi.Strip(out[len(out)-1]), " ") == strings.TrimRight(ansi.Strip(end), " ") {
			out = out[:len(out)-1]
		}
		out = append(out, code...)
		i = j
	}
	return strings.Join(out, "\n")
}

// unwrapCode is a code block's lines as glamour wrapped them, the first
// holding markCode, with each source line in src that glamour broke
// joined again and wrapped under the block's indent, which prefix (the
// start of the block's end line) draws. The pieces are matched against
// the source, for the spaces glamour dropped where it broke; a block
// that does not match is left as it is. split is whether the first line
// had lost its indent to the line before it, which the block's lines
// now hold.
func unwrapCode(block []string, prefix string, src []string, width, margin int) (lines []string, split bool) {
	col := ansi.StringWidth(prefix)
	enc := col - margin
	if len(block) == 0 || enc < 0 || width-col < 1 {
		return block, false
	}
	first := ansi.StringWidth(block[0][:strings.Index(block[0], markCode)])
	if first > col {
		return block, false
	}
	// A line glamour went on with has text where the block's margin is.
	var groups [][]string
	for n, l := range block {
		if n == 0 || strings.TrimLeft(ansi.Strip(ansi.Cut(l, enc, col)), " ") == "" {
			groups = append(groups, []string{l})
			continue
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], l)
	}
	if len(groups) != len(src) {
		return block, false
	}
	out := make([]string, 0, len(block))
	for g, lines := range groups {
		if len(lines) == 1 && (g > 0 || first == col) {
			out = append(out, lines[0])
			continue
		}
		from := enc
		if g == 0 {
			from = first
		}
		joined, ok := joinCode(lines, src[g], from, enc)
		if !ok {
			return block, false
		}
		for _, w := range strings.Split(wrapWords(joined, width-col), "\n") {
			w = prefix + trimPadding(w)
			if pad := width - ansi.StringWidth(w); pad > 0 {
				w += strings.Repeat(" ", pad)
			}
			out = append(out, w)
		}
	}
	return out, first < col
}

// joinCode is one code line glamour broke into lines, the first with its
// code from column col and the rest from column enc, joined again with
// the spaces of the source line src glamour dropped where it broke; ok
// is false when the pieces are not src's.
func joinCode(lines []string, src string, col, enc int) (string, bool) {
	var b strings.Builder
	pos := 0
	for n, l := range lines {
		from := enc
		if n == 0 {
			from = col
		}
		piece := ansi.TruncateLeft(trimPadding(l), from, "")
		v := ansi.Strip(piece)
		k := pos
		for !strings.HasPrefix(src[k:], v) {
			if n == 0 || k >= len(src) || src[k] != ' ' {
				return "", false
			}
			k++
		}
		b.WriteString(src[pos:k])
		b.WriteString(piece)
		pos = k + len(v)
	}
	return b.String(), true
}

// The default colors of inline code: an amber on a dark background and
// a brown on a light one, on glamour's grey cell (236, 254). The text
// around it is the terminal's own color, so a grey read as more of it;
// a warm accent stands apart on either background, and is not the
// green or red of a change or an error.
const (
	inlineDark  = "222"
	inlineLight = "130"
)

// mdStyle is glamour's dark or light style, fitted to the conversation:
// no margin or blank lines around the document, which sits under its
// row's label as any row does, in the terminal's own text color; no
// "##" before a heading, the markup glamour otherwise keeps (the first
// level is still a bar, the second underlined); inline code (glamour's
// Code) in inline's dark or light accent rather than glamour's red; and
// a quote's bar one column wide. A fenced block is glamour's CodeBlock,
// highlighted by its language, and keeps its colors.
func mdStyle(dark bool, inline [2]string) gansi.StyleConfig {
	s, code := styles.DarkStyleConfig, inline[0]
	if !dark {
		s, code = styles.LightStyleConfig, inline[1]
	}
	zero := uint(0)
	s.Document.Margin = &zero
	s.Document.BlockPrefix, s.Document.BlockSuffix = "", ""
	s.Document.Color = nil
	for _, h := range []*gansi.StyleBlock{&s.H2, &s.H3, &s.H4, &s.H5, &s.H6} {
		h.Prefix = ""
	}
	underline := true
	s.H2.Underline = &underline
	s.Code.Color = &code
	// glamour sets aside one column for each level of quote and draws
	// the two of "│ " in it, so a quote's lines ran a column over and
	// broke; a bar at the left of one column leaves the gap in the cell.
	bar := "▎"
	s.BlockQuote.IndentToken = &bar
	return s
}

// trimBlankLines drops the blank lines glamour leaves before and after
// what it rendered, and the spaces it pads the last line out to the
// width with, where a streaming row's cursor goes.
func trimBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	blank := func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if n := len(lines); n > 0 {
		lines[n-1] = trimPadding(lines[n-1])
	}
	return strings.Join(lines, "\n")
}

// trailingPad is a line's end of spaces and SGR sequences.
var trailingPad = regexp.MustCompile(`(?:\x1b\[[0-9;]*m| )+$`)

// trimPadding drops the spaces at the end of a styled line, and closes
// any style the cut left open.
func trimPadding(l string) string {
	end := trailingPad.FindString(l)
	if !strings.Contains(end, " ") {
		return l
	}
	l = strings.TrimSuffix(l, end)
	if strings.Contains(end, "\x1b[") {
		l += "\x1b[m"
	}
	return l
}

// marks is how glamour draws the start of a list item in a style: the
// bullets and task boxes it puts before an item's text, what follows an
// ordinal's number, how many columns further in a nested list sits, and
// the bar at the left of a quote's lines.
type marks struct {
	bullets []string
	ordinal string
	step    int
	quote   string
}

func listMarks(s gansi.StyleConfig) marks {
	m := marks{ordinal: s.Enumeration.BlockPrefix, step: int(s.List.LevelIndent)}
	if s.BlockQuote.IndentToken != nil {
		m.quote = *s.BlockQuote.IndentToken
	}
	for _, b := range []string{s.Item.BlockPrefix, s.Task.Ticked, s.Task.Unticked} {
		if b != "" {
			m.bullets = append(m.bullets, b)
		}
	}
	if m.step < 1 {
		m.step = 1
	}
	return m
}

// item is where the list item that l starts does: the column of its
// marker and the bytes of l up to its text (the indent and the marker,
// which glamour writes unstyled); ok is false when l starts none.
//
// The marker has to stand in l itself after plain spaces, so a code
// block's line, which opens with its color, is never an item, and at a
// column a list can sit at, so a table's cell, one column in, is not.
func (m marks) item(l string) (col, head int, ok bool) {
	rest := strings.TrimLeft(l, " ")
	col = len(l) - len(rest)
	if col%m.step != 0 {
		return 0, 0, false
	}
	for _, b := range m.bullets {
		if strings.HasPrefix(rest, b) && strings.TrimSpace(ansi.Strip(rest[len(b):])) != "" {
			return col, col + len(b), true
		}
	}
	if m.ordinal == "" {
		return 0, 0, false
	}
	digits := len(rest) - len(strings.TrimLeft(rest, "0123456789"))
	if digits == 0 || !strings.HasPrefix(rest[digits:], m.ordinal) {
		return 0, 0, false
	}
	return col, col + digits + len(m.ordinal), true
}

// para is where the later paragraph of a list item that l starts does
// (see breakItems): the column of its text and the bytes of l up to it
// (the indent and markPara); ok is false when l starts none.
func para(l string) (col, head int, ok bool) {
	at := strings.Index(l, markPara)
	if at < 0 {
		return 0, 0, false
	}
	before := ansi.Strip(l[:at])
	if strings.TrimLeft(before, " ") != "" {
		return 0, 0, false
	}
	return len(before), at + len(markPara), true
}

// quoted is whether l is a quote's line: its bar is the first it draws.
func (m marks) quoted(l string) bool {
	return m.quote != "" && strings.HasPrefix(strings.TrimLeft(ansi.Strip(l), " "), m.quote)
}

// hangItems gives each list item in glamour's output s a hanging
// indent. glamour wraps a list as one block, so an item's text that ran
// past width went on at the list's own column, under its marker; the
// item's lines are joined again and wrapped under its text, as glamour
// wraps (wrapWords, at the same breakpoints), and padded to width as its
// lines are.
//
// An item counts only first in s, after a blank line or among a list's
// lines, so a paragraph's line that wrapped to start with "1. " stays as
// it is. Its text goes on over the lines after it that sit at its column
// and start no item, quote or paragraph; a line further in (a nested
// list, a code block) or a blank one ends it. glamour also breaks an
// item's text at each line break of its source; joining makes those
// spaces, as CommonMark has a soft break be.
//
// An item's later paragraph (marked by breakItems) is set apart by a
// blank line and wrapped under the text of the last item at its column.
func hangItems(s string, width int, m marks) string {
	lines := strings.Split(s, "\n")
	blank := func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" }
	indent := func(l string) int {
		p := ansi.Strip(l)
		return len(p) - len(strings.TrimLeft(p, " "))
	}
	// text runs on from lines[i] to the first line that is not more of
	// it, at column col.
	text := func(i, col int) int {
		j := i + 1
		for j < len(lines) && !blank(lines[j]) && indent(lines[j]) == col && !m.quoted(lines[j]) {
			if _, _, next := m.item(lines[j]); next {
				break
			}
			if _, _, next := para(lines[j]); next {
				break
			}
			j++
		}
		return j
	}
	// leads is how far in the text of the last item at each column is.
	leads := map[int]int{}
	out := make([]string, 0, len(lines))
	open, inList := true, false
	for i := 0; i < len(lines); {
		l := lines[i]
		if blank(l) {
			out = append(out, l)
			open = true
			i++
			continue
		}
		if col, head, ok := para(l); ok {
			if lead, ok := leads[col]; ok && width-lead >= 1 {
				if n := len(out); n > 0 && !blank(out[n-1]) {
					out = append(out, strings.Repeat(" ", width))
				}
				j := text(i, col)
				out = append(out, hang(strings.Repeat(" ", lead), lines[i:j], col, head, width)...)
				open, inList = false, true
				i = j
				continue
			}
		}
		col, head, ok := m.item(l)
		if !ok || !open && !inList {
			out = append(out, l)
			if indent(l) == 0 {
				inList = false
			}
			open = false
			i++
			continue
		}
		j := text(i, col)
		leads[col] = ansi.StringWidth(l[:head])
		out = append(out, hang(l[:head], lines[i:j], col, head, width)...)
		open, inList = false, true
		i = j
	}
	return strings.Join(out, "\n")
}

// hang is one item's lines, the first starting with its marker (or a
// later paragraph's mark), which ends head bytes in, and the rest going
// on at column col, with the item's text wrapped to width under itself
// and the first line led by lead in place of its first head bytes.
func hang(lead string, item []string, col, head, width int) []string {
	in := ansi.StringWidth(lead)
	if len(item) == 1 && lead == item[0][:head] || width-in < 1 {
		return item
	}
	parts := []string{trimPadding(item[0][head:])}
	for _, l := range item[1:] {
		parts = append(parts, trimPadding(ansi.TruncateLeft(l, col, "")))
	}
	text := wrapWords(strings.Join(parts, " "), width-in)
	under := strings.Repeat(" ", in)
	var out []string
	for n, w := range strings.Split(text, "\n") {
		w = trimPadding(w)
		if n == 0 {
			w = lead + w
		} else {
			w = under + w
		}
		if pad := width - ansi.StringWidth(w); pad > 0 {
			w += strings.Repeat(" ", pad)
		}
		out = append(out, w)
	}
	return out
}

// expandTabs replaces each tab with the spaces to the next tab stop, line
// by line: glamour keeps a code block's tabs, which a terminal's cells
// cannot measure.
func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		switch c := g.Str(); c {
		case "\t":
			n := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case "\n", "\r\n":
			b.WriteString(c)
			col = 0
		default:
			b.WriteString(c)
			col += ansi.StringWidth(c)
		}
	}
	return b.String()
}
