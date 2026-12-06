package tui

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// wrapBreaks are the characters a line may break after, besides a space:
// the ones glamour wraps a block at.
const wrapBreaks = ",.;-+|"

// wrapWords is s, one line of styled text, wrapped to lines limit columns
// wide: at a space, which the break drops, or after one of wrapBreaks,
// and inside a word only where the word alone is wider than a line. Each
// line closes the style it leaves open and the next opens it again, as
// lipgloss.Wrap does.
//
// It stands in for lipgloss.Wrap, which glamour wraps with: that keeps a
// break character on a line it does not fit on (a word that fills the
// line, then a comma), one column past the limit.
func wrapWords(s string, limit int) string {
	if limit < 1 {
		return s
	}
	var (
		buf strings.Builder
		// word is the text since the last break, held until it is
		// placed; space the spaces before it, and the escapes among them.
		word, space, spaceEsc strings.Builder
		cur, wordW, spaceW    int
	)
	newline := func() {
		buf.WriteByte('\n')
		// The spaces at a break are dropped; what their escapes set is
		// kept for the line after it.
		buf.WriteString(spaceEsc.String())
		space.Reset()
		spaceEsc.Reset()
		cur, spaceW = 0, 0
	}
	// place puts the word on the line, or on the next when it does not
	// fit after the line's text.
	place := func() {
		if word.Len() == 0 {
			return
		}
		if wordW == 0 {
			// Escapes alone: they take no column and stay in order.
			space.WriteString(word.String())
			spaceEsc.WriteString(word.String())
			word.Reset()
			return
		}
		if cur > 0 && cur+spaceW+wordW > limit {
			newline()
		}
		buf.WriteString(space.String())
		buf.WriteString(word.String())
		cur += spaceW + wordW
		space.Reset()
		spaceEsc.Reset()
		spaceW = 0
		word.Reset()
		wordW = 0
	}
	// room is how much of a line a word can have to itself: on an empty
	// line, the spaces before it are kept (a code line's indent).
	room := func() int {
		if cur == 0 {
			return limit - spaceW
		}
		return limit
	}
	var state byte
	for rest := s; rest != ""; {
		seq, w, n, next := ansi.DecodeSequence(rest, state, nil)
		state, rest = next, rest[n:]
		r, _ := utf8.DecodeRuneInString(seq)
		switch {
		case seq == "\n":
			place()
			newline()
		case w == 0:
			word.WriteString(seq)
		case unicode.IsSpace(r) && r != '\u00a0':
			place()
			space.WriteString(seq)
			spaceW += w
		default:
			if wordW > 0 && wordW+w > room() {
				// The word is wider than a line: it breaks here.
				place()
				if cur > 0 {
					newline()
				}
			}
			word.WriteString(seq)
			wordW += w
			if strings.ContainsRune(wrapBreaks, r) {
				place()
			}
		}
	}
	place()
	buf.WriteString(spaceEsc.String())
	var out strings.Builder
	ww := lipgloss.NewWrapWriter(&out)
	_, _ = io.WriteString(ww, buf.String())
	_ = ww.Close()
	return out.String()
}
