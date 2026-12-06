package console_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agentconsole/console"
	"github.com/ChristopherDavenport/agentconsole/internal/scripted"
)

// The terminal's title is the host's, made from the session's state: it
// names the model the record has once a run used it, and the state.
func TestTheTitleIsTheHosts(t *testing.T) {
	r := start(t, scripted.New(scripted.Say("pong")), console.WithTitle(func(t console.Title) string {
		return "dax " + t.Model + " " + string(t.State)
	}))
	r.type_("ping\r")
	r.waitScreen("pong")
	r.waitRaw(ansi.SetWindowTitle("dax scripted idle"))
}

// Without WithTitle the program sets no title.
func TestNoTitleByDefault(t *testing.T) {
	r := start(t, scripted.New(scripted.Say("pong")))
	r.type_("ping\r")
	r.waitScreen("pong")
	if strings.Contains(r.out.Raw(), "\x1b]2;") {
		t.Error("a title was set")
	}
}
