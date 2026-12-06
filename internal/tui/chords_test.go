package tui_test

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	uv "github.com/charmbracelet/ultraviolet"
)

// Without the kitty keyboard protocol or xterm's modifyOtherKeys a
// terminal may send Ctrl-Shift-C as Ctrl-C, so the keys screen says what
// that does; a terminal that answered either, or that has sent a
// Ctrl-Shift-C, needs no such line.
func TestTheKeysScreenSaysWhatCtrlShiftCDoesWithoutEnhancedKeys(t *testing.T) {
	for _, c := range []struct {
		name string
		msg  tea.Msg
	}{
		{"silent", nil},
		// A non-zero flag: the terminal supports key disambiguation.
		{"kitty", tea.KeyboardEnhancementsMsg{Flags: 1}},
		// The answer to the modifyOtherKeys query, before Bubble Tea
		// turns it on: mode 0 still says the terminal speaks it.
		{"modifyOtherKeys", uv.ModifyOtherKeysEvent{Mode: 0}},
		{"a ctrl+shift+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift}},
	} {
		a := newAppWith(t, cfgWith(say(nil, nil, "hello")), nil, nil, tui.WithCopyKeys("ctrl+shift+c"))
		if c.msg != nil {
			a.send(c.msg)
		}
		a.key("ctrl+/")
		s := a.waitFor("the keys screen", has("Ctrl-Shift-C"))
		want := c.msg == nil
		if mentions := strings.Contains(s, "modifyOtherKeys"); mentions != want {
			t.Errorf("%s: the keys screen gives the caveat: %v, want %v:\n%s", c.name, mentions, want, s)
		}
	}
}

// The copy and paste chords follow the OS: Cmd on macOS, Ctrl-Shift
// elsewhere.
func TestTheChordsFollowTheOS(t *testing.T) {
	for _, c := range []struct {
		goos        string
		copy, paste string
	}{
		{"darwin", "super+c", "super+v"},
		{"linux", "ctrl+shift+c", "ctrl+shift+v"},
		{"windows", "ctrl+shift+c", "ctrl+shift+v"},
		{"freebsd", "ctrl+shift+c", "ctrl+shift+v"},
	} {
		if got := tui.DefaultCopyKeys(c.goos); !slices.Equal(got, []string{c.copy}) {
			t.Errorf("%s copies with %q, want %q", c.goos, got, c.copy)
		}
		if got := tui.DefaultPasteKeys(c.goos); !slices.Equal(got, []string{c.paste}) {
			t.Errorf("%s pastes with %q, want %q", c.goos, got, c.paste)
		}
	}
}

// selectAnswer drags over the answer's line.
func selectAnswer(a *app) {
	s := a.screen()
	y := lineOf(s, "hello world")
	a.dragCells(0, y, 20, y)
}

func TestTheCopyChordsCopyTheSelection(t *testing.T) {
	for _, chord := range []string{"super+c", "ctrl+shift+c"} {
		t.Run(chord, func(t *testing.T) {
			a := newAppWith(t, cfgWith(say(nil, nil, "hello world")), nil, nil, tui.WithCopyKeys("super+c", "ctrl+shift+c"))
			a.submit("hi")
			a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
			selectAnswer(a)
			a.key(chord)
			if got := a.copied(); len(got) != 1 || !strings.Contains(got[0], "hello world") {
				t.Fatalf("copied %q, want the answer", got)
			}
			if a.m.Selecting() {
				t.Errorf("the copy left the selection drawn")
			}
			// With nothing selected the chord does nothing: no copy, no
			// quit, nothing typed.
			a.key(chord)
			if got := a.copied(); len(got) != 1 {
				t.Errorf("the chord with nothing selected copied %q", got)
			}
			if a.quitted() || a.inputValue() != "" {
				t.Errorf("the chord with nothing selected quit or typed %q", a.inputValue())
			}
		})
	}
}

// The OS's chord is the default: on this OS, the one it names.
func TestTheOSCopyChordIsTheDefault(t *testing.T) {
	a := newApp(t, cfgWith(say(nil, nil, "hello world")))
	a.submit("hi")
	a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
	selectAnswer(a)
	a.key(tui.DefaultCopyKeys(runtime.GOOS)[0])
	if got := a.copied(); len(got) != 1 || !strings.Contains(got[0], "hello world") {
		t.Fatalf("copied %q, want the answer", got)
	}
}

// Ctrl-C with a selection drawn copies whatever the chords are.
func TestCtrlCStillCopiesWithOtherChords(t *testing.T) {
	a := newAppWith(t, cfgWith(say(nil, nil, "hello world")), nil, nil, tui.WithCopyKeys("alt+c"))
	a.submit("hi")
	a.waitFor("the answer", all(has("hello world", "idle"), lacks("(not committed yet)")))
	selectAnswer(a)
	a.key("ctrl+c")
	if got := a.copied(); len(got) != 1 || a.quitted() {
		t.Fatalf("ctrl+c copied %q (quit %v), want the answer", got, a.quitted())
	}
	selectAnswer(a)
	a.key("alt+c")
	if got := a.copied(); len(got) != 2 {
		t.Fatalf("alt+c did not copy: %q", got)
	}
}

// The keys screen names the chords in use.
func TestTheKeysScreenNamesTheChords(t *testing.T) {
	a := newAppWith(t, cfgWith(say(nil, nil, "hello world")), nil, nil, tui.WithCopyKeys("super+c"), tui.WithPasteKeys("ctrl+shift+v"))
	a.key("f1")
	a.waitFor("the keys screen", has("Cmd-C", "Ctrl-Shift-V", "modifier drag"))
}

func TestThePasteChordPastesTheClipboard(t *testing.T) {
	if !inFakeClipboard(t, "from the clipboard") {
		return
	}
	for _, chord := range []string{"ctrl+shift+v", "super+v"} {
		src := &handSource{}
		ctl := &intents{}
		a := newViewApp(t, src, ctl.act, tui.WithPasteKeys("ctrl+shift+v", "super+v"))
		a.key(chord)
		s := a.waitFor("the clipboard pasted", func(s string) bool { return strings.Contains(inputLine(s), "clipboard") })
		if in := inputLine(s); !strings.Contains(in, "from the clipboard") {
			t.Errorf("%s: the input is %q", chord, in)
		}
	}
}
