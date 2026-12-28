package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestColumn(t *testing.T) {
	marks := func(n int) string { return strings.Repeat("\u0301", n) }
	for name, c := range map[string][2]string{
		"spaces":             {"  Tidy up" + strings.Repeat(" ", 30) + "3m  waits ", "Tidy up 3m waits"},
		"other spaces":       {"a\u00a0\u00a0b\u3000\u3000c\u2003 d\u2028e\tf", "a b c d e f"},
		"blank letters":      {"a\u2800\u2800b\u3164\u3164c\uffa0\u115f\u1160d", "a b c d"},
		"no width":           {"a\u200bb\u200cc\u200dd\ufeffe\u00adf\u2060g\U000e0041h", "abcdefgh"},
		"no width in blanks": {"a \u200b \u200d \u2060 b", "a b"},
		"marks":              {"x" + marks(300) + "y", "x" + marks(4) + "y"},
		"marks on nothing":   {marks(3) + "x " + marks(2) + "y", "x y"},
		// Real words and emoji stay as they are written.
		"accents":     {"café cafe\u0301 Việt Vie\u0323\u0302t", "café cafe\u0301 Việt Vie\u0323\u0302t"},
		"Hebrew":      {"\u05e9\u05c1\u05bc\u05b8\u0591", "\u05e9\u05c1\u05bc\u05b8\u0591"},
		"Persian":     {"می\u200cخواهم", "می\u200cخواهم"},
		"Sinhala":     {"ශ\u0dca\u200dර\u0dd3", "ශ\u0dca\u200dර\u0dd3"},
		"Devanagari":  {"क\u094d\u200dष", "क\u094d\u200dष"},
		"wide":        {"漢字 かな 한국어", "漢字 かな 한국어"},
		"emoji":       {"👨\u200d👩\u200d👧 👍🏽 ❤\ufe0f\u200d🔥", "👨\u200d👩\u200d👧 👍🏽 ❤\ufe0f\u200d🔥"},
		"a word \"\"": {`say "hi"`, `say "hi"`},
	} {
		if got := column(c[0]); got != c[1] || column(got) != got {
			t.Errorf("%s: %q, want %q", name, got, c[1])
		}
	}
	if got := quoted(column(`it said "👨‍👩‍👧"`)); got != `"it said \"👨‍👩‍👧\""` || ansi.StringWidth(got) != 16 {
		t.Errorf("quoted %s, %d wide", got, ansi.StringWidth(got))
	}
}
