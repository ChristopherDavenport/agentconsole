package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The keys screen lists every key the client takes. It is opened with
// ctrl+/ or F1: a terminal that reports keys unambiguously (the kitty
// keyboard protocol, which bubbletea asks for) names it ctrl+/; the rest
// send it as the unit separator, which bubbletea names ctrl+_, and most
// send ctrl+? (ctrl+shift+/) the same way; the ones that send it as DEL
// cannot be told from backspace, so F1 opens it too.

// keyGroup is a heading and its keys, each a key and what it does.
type keyGroup struct {
	title string
	keys  [][2]string
}

var keyGroups = []keyGroup{
	{"Conversation", [][2]string{
		{"Enter", "send a prompt or steer the run; Shift-Enter, Alt-Enter, Ctrl-J: new line"},
		{"Ctrl-G", "edit the input in $VISUAL or $EDITOR; what is saved comes back unsent"},
		{"Ctrl-C", "copy the selection when one is drawn; otherwise cancel what is in flight (the run, input not sent yet) and a second one exits; idle, quit"},
		{copyRow, "copy the selection, where the terminal passes the chord on"},
		{pasteRow, "paste the clipboard into the input, an image as [image #n]; Ctrl-V and Alt-V too"},
		{"PgUp PgDn", "scroll a page"},
		{"Ctrl-Up Ctrl-Down", "scroll a line; Up Down on the input's first or last line: the history"},
		{"Ctrl-Home Ctrl-End", "scroll to the top or the bottom"},
		{"mouse wheel", "scroll"},
		{"mouse drag", "select in the area it starts in; it stays on the text until the next key or press"},
		{"modifier drag", "the terminal's own selection: Shift (Linux), Option or Fn (macOS)"},
		{"click the input", "put the cursor there, and leave the selected row"},
		{"Ctrl-R", "show or hide reasoning: the selected row's, or every row's"},
		{"Ctrl-O", "show tool arguments and output in full: the selected row's, or every row's"},
		{"Ctrl-S", "show what the model was sent in place of a late result or event: the selected row's, or every row's"},
		{"Tab", "with the host's completions listed over the input: put the chosen one in; Up Down choose, Esc closes the list"},
		{"Ctrl-X", "what is running: the agents, to watch one, and the work calls left running"},
		{"Shift-Tab", "ask the host for its next mode, shown on the status line; a host without modes refuses"},
		{"Ctrl-/  F1", "this list"},
	}},
	{"Rows", [][2]string{
		{"Ctrl-P Ctrl-N", "move the row cursor up or down"},
		{"click", "select the row; click it again to expand or collapse it"},
		{"system prompt", "select its row, then click it or press Ctrl-O to show or hide its parts"},
		{"instructions", "the project's AGENTS.md files: the same, to show or hide them"},
		{"Tab", "the pane: the row's detail, the session, none"},
		{"Ctrl-B", "continue from the selected row"},
		{"Ctrl-L", "from a result, its call; from a call, its result"},
		{"Esc", "clear the cursor and close the pane"},
	}},
	{"Permissions and questions", [][2]string{
		{"y", "approve, or answer yes"},
		{"a", "always: allow the host's rule this session; on a question, yes with a note"},
		{"A", "always, the rule saved beyond the session: Enter confirms, other keys go back"},
		{"n", "refuse it, and let the run go on; type an optional reason, Enter refuses, Esc goes back"},
		{"Up Down", "on a panel that shows a part of its text: read the rest, a page at a time"},
		{"Esc", "on a question gone to from what is running: leave it open, for the first one"},
		{"s", "on a permission: refuse it and stop the run; type an optional reason as for n"},
	}},
	{"Tree (Ctrl-T)", [][2]string{
		{"Up Down  k j", "select"},
		{"Enter", "view the branch, or open the session, read only"},
		{"click", "select the item; click it again to open it"},
		{"c", "continue from the branch"},
		{"Esc  q  Ctrl-T", "back to the conversation"},
	}},
	{"What is running (Ctrl-X)", [][2]string{
		{"Up Down  k j", "select"},
		{"Enter", "on an agent that waits for you, go to its question; else watch the agent, read only; on a call's work, go to the call"},
		{"click", "select the row; click it again to open it"},
		{"Esc  q  Ctrl-X", "back to the conversation"},
		{"Ctrl-C", "close the list; it cancels and quits nothing"},
	}},
	{"Read-only view", [][2]string{
		{"Esc", "back one level, and from the first to the live session"},
		{"c", "on a branch: continue from the cursor's row, or the branch's tip"},
		{"Ctrl-C", "in a view of another session: copy the selection when one is drawn, else back one level; it cancels and quits nothing"},
	}},
}

// copyRow and pasteRow stand in keyGroups for the copy and paste chords,
// which are the host's or the OS's.
const (
	copyRow  = "\x00copy"
	pasteRow = "\x00paste"
)

// ctrlShiftCaveat is what the copy row adds for a terminal not known to
// send Ctrl-Shift-C apart from Ctrl-C: it answered neither the kitty
// keyboard protocol nor the modifyOtherKeys query.
const ctrlShiftCaveat = "This terminal answered neither the kitty keyboard protocol nor modifyOtherKeys, so it may send Ctrl-Shift-C as Ctrl-C: with nothing selected, that cancels or quits."

// renderKeys is the keys screen's content, with copy and paste the
// chords copying and pasting. apart is whether the terminal is known to
// send Ctrl-Shift-C apart from Ctrl-C (Model.apart); when it is not, a
// copy chord of Ctrl-Shift-C says what Ctrl-C does instead.
func renderKeys(copyKeys, pasteKeys []string, apart bool) string {
	groups := make([]keyGroup, len(keyGroups))
	for i, g := range keyGroups {
		groups[i] = keyGroup{g.title, append([][2]string(nil), g.keys...)}
		for j, k := range groups[i].keys {
			switch k[0] {
			case copyRow:
				groups[i].keys[j][0] = chordNames(copyKeys)
				if !apart && slices.Contains(copyKeys, "ctrl+shift+c") {
					groups[i].keys[j][1] += ". " + ctrlShiftCaveat
				}
			case pasteRow:
				groups[i].keys[j][0] = chordNames(pasteKeys)
			}
		}
	}
	width := 0
	for _, g := range groups {
		for _, k := range g.keys {
			width = max(width, len(k[0]))
		}
	}
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(assistantStyle.Render(g.title) + "\n")
		for _, k := range g.keys {
			b.WriteString("  " + toolStyle.Render(k[0]) + strings.Repeat(" ", width-len(k[0])+2) + k[1] + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// isKeysKey is whether msg opens or closes the keys screen.
func isKeysKey(msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "ctrl+/", "ctrl+_", "f1":
		return true
	}
	return false
}

// isNewlineKey is whether msg breaks the input's line rather than sending
// it. Only a terminal that speaks the kitty keyboard protocol (which
// bubbletea asks for) reports Shift+Enter apart from Enter; the rest send
// both as a carriage return. Alt+Enter (ESC CR) and Ctrl+J (a line feed)
// reach the client from every terminal, so they break the line too.
func isNewlineKey(msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "shift+enter", "alt+enter", "ctrl+j":
		return true
	}
	return false
}

// keysKey handles a key on the keys screen: Esc or q goes back.
func (m *Model) keysKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.screen = screenConversation
		m.relayout()
	}
	return m, nil
}
