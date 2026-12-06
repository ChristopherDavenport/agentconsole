package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWrapWordsFitsALineThatEndsInABreak(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		limit     int
		want      string
	}{{
		// lipgloss.Wrap keeps the comma on the first line, 37 wide.
		name:  "comma past the limit",
		src:   `func main() { println("a long string, wrapped")`,
		limit: 36,
		want:  "func main() { println(\"a long\nstring, wrapped\")",
	}, {
		name:  "comma at the limit",
		src:   "paragraph after it, long",
		limit: 19,
		want:  "paragraph after it,\nlong",
	}, {
		name:  "breaks after a break character",
		src:   "one-two-three",
		limit: 8,
		want:  "one-two-\nthree",
	}, {
		name:  "a word wider than a line",
		src:   "a verylongtokenindeed",
		limit: 8,
		want:  "a\nverylong\ntokenind\need",
	}, {
		name:  "keeps the indent it starts with",
		src:   "    return x",
		limit: 20,
		want:  "    return x",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			got := wrapWords(tc.src, tc.limit)
			if got != tc.want {
				t.Errorf("wrapWords(%q, %d) = %q, want %q", tc.src, tc.limit, got, tc.want)
			}
		})
	}
}

func TestWrapWordsCarriesStylesAndMarks(t *testing.T) {
	src := "\x1b[38;5;173mone two\x1b[m " + markPara + "three four"
	got := wrapWords(src, 8)
	if p := ansi.Strip(got); p != "one two\nthree\nfour" {
		t.Errorf("wrapped to %q", p)
	}
	if !strings.Contains(got, markPara) {
		t.Errorf("the mark is lost or split: %q", got)
	}
	for i, l := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(l); w > 8 {
			t.Errorf("line %d is %d wide: %q", i, w, l)
		}
	}
	// A color open at a break goes on in the next line.
	got = wrapWords("\x1b[38;5;173mone two three\x1b[m", 8)
	if !strings.Contains(strings.Split(got, "\n")[1], "\x1b[38;5;173m") {
		t.Errorf("the second line lost its color: %q", got)
	}
}
