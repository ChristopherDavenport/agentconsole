package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

func TestTruncateCutsToTheWidth(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		w        int
		want     string
	}{
		{"shorter", "abc", 5, "abc"},
		{"as wide", "abc", 3, "abc"},
		{"longer", "abcdef", 3, "abc"},
		{"no width cuts nothing", "abc", 0, "abc"},
		{"a wide rune that does not fit", "ab\u754c", 3, "ab"},
		{"a wide rune that fits", "a\u754cb", 3, "a\u754c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := truncate(tc.in, tc.w)
			if got != tc.want {
				t.Errorf("truncate(%q, %d) = %q, want %q", tc.in, tc.w, got, tc.want)
			}
			if tc.w > 0 && lipgloss.Width(got) > tc.w {
				t.Errorf("truncate(%q, %d) is %d wide", tc.in, tc.w, lipgloss.Width(got))
			}
		})
	}
}

// A line is cut in one pass: measuring what is left after each rune taken
// off took minutes for a line of this length, at every frame.
func TestTruncateOfALongLineIsOnePass(t *testing.T) {
	done := make(chan string, 1)
	go func() { done <- truncate(strings.Repeat("error ", 100_000), 80) }()
	select {
	case got := <-done:
		if w := lipgloss.Width(got); w != 80 {
			t.Errorf("cut to %d columns, want 80", w)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a long line was not cut in 10s")
	}
}
