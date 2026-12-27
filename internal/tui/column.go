package tui

import (
	"strings"
	"unicode"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// marksMost is how many combining marks one character of a column keeps: what a
// pointed and accented letter of a real word has.
const marksMost = 4

// column is text from elsewhere as one column of a row: view.CleanLine, and with
// nothing in it that reads as the space between two columns, that is not seen, or
// that is drawn over its neighbours. Each run of white space is one space, blank
// letters included, and none is at an end. Characters of no width go, but for a
// joiner between two letters of a script that spells with it (Persian, the
// scripts of India) or two parts of an emoji. A character keeps marksMost marks,
// and a mark with nothing under it goes.
//
// It is for the rows alone. Code and output are drawn with view.Clean, which
// keeps all of this: what is hidden in them is theirs to show or to copy.
func column(s string) string {
	in := []rune(view.CleanLine(s))
	out := make([]rune, 0, len(in))
	marks := 0
	for i, r := range in {
		last := rune(0)
		if len(out) > 0 {
			last = out[len(out)-1]
		}
		switch {
		case blank(r):
			if last == 0 || last == ' ' {
				continue
			}
			r, marks = ' ', 0
		case r == zwj || r == zwnj:
			if last == 0 || i+1 == len(in) || !joined(last, r, in[i+1]) {
				continue
			}
		case unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r):
			continue
		case unicode.In(r, unicode.Mn, unicode.Me):
			if marks++; last == 0 || last == ' ' || marks > marksMost {
				continue
			}
		default:
			marks = 0
		}
		out = append(out, r)
	}
	return strings.TrimRight(string(out), " ")
}

const (
	zwnj = '\u200c'
	zwj  = '\u200d'
)

// blank is whether r is drawn as empty cells: white space, and the letters that
// look like it (the Braille blank, the fillers of Hangul).
func blank(r rune) bool {
	return unicode.IsSpace(r) || unicode.In(r, unicode.Z) || strings.ContainsRune("\u2800\u3164\uffa0\u115f\u1160", r)
}

// joined is whether the joiner j means something between a and b.
func joined(a, j, b rune) bool {
	emoji := func(r rune) bool { return unicode.In(r, unicode.So, unicode.Sk) || r == '\ufe0f' }
	if j == zwj && emoji(a) && emoji(b) {
		return true
	}
	spells := func(r rune) bool {
		return unicode.In(r, unicode.L, unicode.M) && !unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic,
			unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Inherited)
	}
	return spells(a) && spells(b)
}

// quoted is a column's text as somebody's words, an inner quote escaped.
func quoted(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }
