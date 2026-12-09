package tui

import (
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The copy and the paste keys follow the OS: Cmd-C and Cmd-V on macOS,
// Ctrl-Shift-C and Ctrl-Shift-V elsewhere, the chords a person's hands
// already make in a terminal. Bubble Tea always asks the terminal for the
// kitty keyboard protocol's key disambiguation (and xterm's
// modifyOtherKeys), and a terminal that speaks either reports Cmd as
// super and Ctrl-Shift-C apart from Ctrl-C; one that speaks neither
// ignores the request and sends what it always did, so asking breaks
// nothing. Many terminals keep these chords for themselves (a macOS
// terminal's Cmd-C, a Linux terminal's Ctrl-Shift-C) and never forward
// them: there the terminal's own copy and paste work as they do anywhere,
// a modifier-drag (Shift on most Linux terminals, Option or Fn on macOS)
// bypasses the client's mouse reporting for the terminal's own selection,
// and a pasted text arrives as a bracketed paste. Ctrl-C with a selection
// drawn and Ctrl-V stay as the copy and the paste every terminal
// forwards.

// defaultCopyKeys are the copy chords of the OS goos names, as
// runtime.GOOS does.
func defaultCopyKeys(goos string) []string {
	if goos == "darwin" {
		return []string{"super+c"}
	}
	return []string{"ctrl+shift+c"}
}

// defaultPasteKeys are the paste chords of the OS goos names.
func defaultPasteKeys(goos string) []string {
	if goos == "darwin" {
		return []string{"super+v"}
	}
	return []string{"ctrl+shift+v"}
}

// WithCopyKeys sets the chords that copy the selection, in Bubble Tea's
// names ("super+c", "ctrl+shift+c"); none keeps the OS's. Ctrl-C with a
// selection drawn copies whatever they are.
func WithCopyKeys(keys ...string) Option {
	return func(m *Model) { m.copyKeys = keys }
}

// WithPasteKeys sets the chords that paste the clipboard into the input,
// in Bubble Tea's names; none keeps the OS's. Ctrl-V pastes whatever they
// are.
func WithPasteKeys(keys ...string) Option {
	return func(m *Model) { m.pasteKeys = keys }
}

// chordKeys fills in the OS's copy and paste keys where no option set
// them.
func (m *Model) chordKeys() {
	if len(m.copyKeys) == 0 {
		m.copyKeys = defaultCopyKeys(runtime.GOOS)
	}
	if len(m.pasteKeys) == 0 {
		m.pasteKeys = defaultPasteKeys(runtime.GOOS)
	}
}

// isChord is whether msg is one of keys. The letter's case is not told
// apart: a terminal reporting Ctrl-Shift-C through modifyOtherKeys may
// name the shifted letter.
func isChord(msg tea.KeyPressMsg, keys []string) bool {
	k := msg.Keystroke()
	for _, c := range keys {
		if strings.EqualFold(k, c) || strings.EqualFold(msg.String(), c) {
			return true
		}
	}
	return false
}

// isCopyKey is whether msg is a copy chord. Ctrl-C, which copies only
// while a selection is drawn, is the caller's.
func (m *Model) isCopyKey(msg tea.KeyPressMsg) bool {
	return isChord(msg, m.copyKeys)
}

// isPasteKey is whether msg pastes the clipboard: a paste chord, ctrl+v,
// or alt+v, which reaches the client where the terminal keeps ctrl+v for
// its own paste of text (Windows Terminal, and so WSL) and an image
// would never arrive.
func (m *Model) isPasteKey(msg tea.KeyPressMsg) bool {
	return msg.String() == "ctrl+v" || msg.String() == "alt+v" || isChord(msg, m.pasteKeys)
}

// chordNames is keys as the keys screen writes them: "super+c" as Cmd-C,
// "ctrl+shift+c" as Ctrl-Shift-C.
func chordNames(keys []string) string {
	var out []string
	for _, k := range keys {
		parts := strings.Split(k, "+")
		for i, p := range parts {
			switch p {
			case "super":
				parts[i] = "Cmd"
			case "ctrl", "shift", "alt", "meta", "hyper":
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			default:
				parts[i] = strings.ToUpper(p)
			}
		}
		out = append(out, strings.Join(parts, "-"))
	}
	return strings.Join(out, " ")
}
