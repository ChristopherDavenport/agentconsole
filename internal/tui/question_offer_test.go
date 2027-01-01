package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChristopherDavenport/agenttool"
	"github.com/ChristopherDavenport/agentturn"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/client"
	"github.com/ChristopherDavenport/agentconsole/internal/tui"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// A grant offered on a question about a call (WithQuestionOffer).

const offeredRule = "bash(go test:*)"

// offering offers rule on every question, saved beyond the session too, and
// counts what it is asked.
func offering(rule string, asked *[]string) tui.Option {
	return tui.WithQuestionOffer(func(_ context.Context, q agentturn.Question) client.GrantOffer {
		if asked != nil {
			*asked = append(*asked, q.ID)
		}
		return client.GrantOffer{Rule: rule, Saved: true}
	})
}

func questions(qs ...agentturn.Question) tui.ModelMsg {
	return tui.ModelMsg{Model: view.Model{Questions: qs}}
}

// settled draws the panel and lets it settle, so that a key answers it.
func (r *rv) settled() string {
	s := r.draw()
	r.clock.Add(2 * time.Second)
	return s
}

// screenRows is the screen's rows, without the space at their ends.
func screenRows(s string) []string {
	rows := strings.Split(s, "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return rows
}

// choicesOf is the rows of a question's choices on the screen s.
func choicesOf(t *testing.T, s string) []string {
	t.Helper()
	rows := screenRows(s)
	from := -1
	for i, row := range rows {
		if strings.HasPrefix(row, "  [y] allow") {
			from = i
		}
		if from >= 0 && strings.Contains(row, "[n] refuse") {
			return rows[from : i+1]
		}
	}
	t.Fatalf("no choices:\n%s", s)
	return nil
}

func accepted(id, note string) client.Reply {
	return client.Reply{ID: id, Answer: agenttool.Answer{Action: agenttool.ActionAccept, Note: note, By: agenttool.ByHuman}}
}

func granted(id, rule string) client.Reply {
	r := accepted(id, "")
	r.Grant, r.Rule = client.GrantSession, rule
	return r
}

// sent fails unless the nth intent, and the last, is want.
func (r *rv) sent(n int, want client.Intent) {
	r.t.Helper()
	if got := r.ctl.next(r.t, n); !reflect.DeepEqual(got, want) || r.ctl.count() != n {
		r.t.Fatalf("intent %d of %d = %+v, want %+v", n, r.ctl.count(), got, want)
	}
}

func TestAQuestionsPanelOffersTheHostsGrant(t *testing.T) {
	q := *asksAbout("q1", "c1")
	for _, c := range []struct {
		width int
		want  []string
	}{
		{100, []string{"  [y] allow   [f] allow, and bash(go test:*) this session   [a] allow with a note   [n] refuse"}},
		{80, []string{"  [y] allow   [f] allow, and bash(go test:*) this session", "  [a] allow with a note   [n] refuse"}},
		{40, []string{"  [y] allow", "  [f] allow, and bash(go test:*)", "      this session", "  [a] allow with a note   [n] refuse"}},
		{20, []string{"  [y] allow", "  [f] allow, and", "      bash(go", "      test:*) this", "      session", "  [a] allow with", "      a note", "  [n] refuse"}},
	} {
		r := newRV(t, true, offering(offeredRule, nil))
		r.send(tea.WindowSizeMsg{Width: c.width, Height: 30})
		r.send(questions(q))
		s := r.draw()
		if got := choicesOf(t, s); !reflect.DeepEqual(got, c.want) {
			t.Errorf("at %d columns the choices are %q, want %q:\n%s", c.width, got, c.want, s)
		}
		for _, row := range screenRows(s) {
			if ansi.StringWidth(row) > c.width {
				t.Errorf("at %d columns a row is %d wide: %q", c.width, ansi.StringWidth(row), row)
			}
		}
	}
}

// With no option, an empty offer, one that draws as nothing, or a question the
// host is not asked about, the panel and the keys are as they were.
func TestAQuestionWithNoOfferIsAsItWas(t *testing.T) {
	about := *asksAbout("q1", "c1")
	noCall := agentturn.Question{ID: "q1", Elicitation: agenttool.Elicitation{Message: "may I?"}}
	form := *asksAbout("q1", "c1")
	form.Elicitation.Schema = json.RawMessage(`{"type":"object"}`)
	var asked []string
	for name, c := range map[string]struct {
		q      agentturn.Question
		option tui.Option
		asked  int
	}{
		"an empty offer":         {about, offering("", &asked), 1},
		"a rule of white space":  {about, offering(" \n\t ", &asked), 1},
		"a rule of no character": {about, offering("\u202e\u0007", &asked), 1},
		"a question of no call":  {noCall, offering(offeredRule, &asked), 0},
		"a form":                 {form, offering(offeredRule, &asked), 0},
	} {
		asked = nil
		plain, with := newRV(t, true), newRV(t, true, c.option)
		plain.send(questions(c.q))
		with.send(questions(c.q))
		want, got := plain.settled(), with.settled()
		if got != want {
			t.Errorf("%s: the screen is\n%s\nwant\n%s", name, got, want)
		}
		if len(asked) != c.asked {
			t.Errorf("%s: the host was asked %d times, want %d", name, len(asked), c.asked)
		}
		with.keys("fF")
		with.none(name + ": f")
		if name != "a form" {
			with.keys("y")
			with.sent(1, accepted("q1", ""))
		}
	}
	// And with no option at all.
	r := newRV(t, true)
	r.send(questions(about))
	if s := r.settled(); !strings.Contains(s, "  [y] allow   [a] allow with a note   [n] refuse") || strings.Contains(s, "[f]") {
		t.Errorf("with no option:\n%s", s)
	}
	r.keys("f")
	r.none("f with no option")
}

// f accepts with a grant of the offered rule for the session, never a saved
// one; the other keys answer as they did.
func TestFAnswersWithTheOfferedGrant(t *testing.T) {
	declined := accepted("q1", "")
	declined.Answer.Action = agenttool.ActionDecline
	for _, c := range []struct {
		keys string
		want client.Intent
	}{
		{"f", granted("q1", offeredRule)},
		{"y", accepted("q1", "")},
		{"Y", accepted("q1", "")},
		{"n\r", declined},
		{"aonly here\r", accepted("q1", "only here")},
		{"A\r", accepted("q1", "")},
	} {
		r := newRV(t, true, offering(offeredRule, nil))
		r.send(questions(*asksAbout("q1", "c1")))
		r.settled()
		r.keys(c.keys[:1])
		if rest := c.keys[1:]; rest != "" {
			r.draw()
			r.keys(rest)
		}
		r.sent(1, c.want)
	}
	// F is not f, and f typed in a note is a letter of it.
	r := newRV(t, true, offering(offeredRule, nil))
	r.send(questions(*asksAbout("q1", "c1")))
	r.settled()
	r.keys("F")
	r.none("F")
	r.settled()
	r.keys("a")
	r.draw()
	r.keys("f")
	r.none("f in a note")
	if r.m.InputValue() != "f" {
		t.Errorf("the note is %q", r.m.InputValue())
	}
}

// late is an app whose host answers what it offers only once released.
type late struct {
	*rv
	release chan client.GrantOffer
}

func newLate(t *testing.T) late {
	release := make(chan client.GrantOffer, 1)
	return late{rv: newRV(t, true, tui.WithQuestionOffer(func(_ context.Context, q agentturn.Question) client.GrantOffer {
		if q.ID != "q1" {
			return client.GrantOffer{}
		}
		return <-release
	})), release: release}
}

// ask sends m and holds the command that asks the host.
func (l late) ask(m tui.ModelMsg) tea.Cmd {
	_, cmd := l.m.Update(m)
	return cmd
}

func (l late) answer(cmd tea.Cmd, rule string) {
	l.release <- client.GrantOffer{Rule: rule}
	l.run(cmd)
}

// An offer that arrives late changes what no key already on its way does.
func TestAnOfferThatArrivesLate(t *testing.T) {
	q := *asksAbout("q1", "c1")

	l := newLate(t)
	cmd := l.ask(questions(q))
	if s := l.settled(); strings.Contains(s, "[f]") {
		t.Fatalf("an offer before the host's answer:\n%s", s)
	}
	l.keys("f")
	l.none("f before the offer")
	l.answer(cmd, offeredRule)
	l.keys("y")
	l.none("a y for the panel before the offer")
	l.keys("f")
	l.none("f, the offer not drawn")
	if s := l.draw(); !strings.Contains(s, "[f] allow, and bash(go test:*) this session") {
		t.Fatalf("the offer is not drawn:\n%s", s)
	}
	l.keys("f")
	l.none("f, the offer just drawn")
	l.clock.Add(2 * time.Second)
	l.keys("f")
	l.sent(1, granted("q1", offeredRule))

	// An empty one changes nothing, and does not begin the pause again.
	l = newLate(t)
	cmd = l.ask(questions(q))
	l.settled()
	l.answer(cmd, "")
	l.keys("y")
	l.sent(1, accepted("q1", ""))

	// One that comes while a note is typed leaves the note what it was.
	l = newLate(t)
	cmd = l.ask(questions(q))
	l.settled()
	l.keys("a")
	l.draw()
	l.keys("fine")
	l.answer(cmd, offeredRule)
	l.draw()
	l.keys("\r")
	l.sent(1, accepted("q1", "fine"))

	// One for a question that went away is not the next one's.
	l = newLate(t)
	cmd = l.ask(questions(q))
	l.settled()
	l.send(questions(*asksAbout("q2", "c2")))
	l.settled()
	l.answer(cmd, offeredRule)
	if s := l.draw(); strings.Contains(s, "[f]") {
		t.Fatalf("the gone question's offer:\n%s", s)
	}
	l.keys("f")
	l.none("f on the next question")
}

// An offer goes with its question, and not with a permission.
func TestAQuestionsOfferIsDroppedWithItsQuestion(t *testing.T) {
	q := *asksAbout("q1", "c1")
	var asked []string
	n := 0
	r := newRV(t, true, tui.WithQuestionOffer(func(_ context.Context, q agentturn.Question) client.GrantOffer {
		asked = append(asked, q.ID)
		n++
		return client.GrantOffer{Rule: "rule-" + strconv.Itoa(n)}
	}))
	r.send(questions(q))
	r.send(questions(q))
	if s := r.draw(); !strings.Contains(s, "allow, and rule-1 this session") || len(asked) != 1 {
		t.Fatalf("asked %v:\n%s", asked, s)
	}
	// A permission comes and goes under it.
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q}, Permissions: []view.Permission{perm("c9", `{}`)}}})
	r.send(questions(q))
	r.send(questions(q))
	if s := r.draw(); !strings.Contains(s, "allow, and rule-1 this session") || len(asked) != 1 {
		t.Fatalf("after a permission went, asked %v:\n%s", asked, s)
	}
	// The question goes, and one like it comes: the host is asked again.
	r.send(questions())
	r.send(questions(q))
	if s := r.draw(); !strings.Contains(s, "allow, and rule-2 this session") || strings.Contains(s, "rule-1") || len(asked) != 2 {
		t.Fatalf("asked %v:\n%s", asked, s)
	}
}

func TestEachQuestionHasItsOwnOffer(t *testing.T) {
	r := newRV(t, true, tui.WithQuestionOffer(func(_ context.Context, q agentturn.Question) client.GrantOffer {
		return client.GrantOffer{Rule: "rule-of-" + q.ID}
	}))
	r.send(questions(*asksAbout("q1", "c1"), *asksAbout("q2", "c2")))
	if s := r.settled(); !strings.Contains(s, "allow, and rule-of-q1 this session") || strings.Contains(s, "rule-of-q2") {
		t.Fatalf("the first question:\n%s", s)
	}
	r.keys("f")
	r.sent(1, granted("q1", "rule-of-q1"))
	r.keys("f")
	r.sent(1, granted("q1", "rule-of-q1")) // the second's is not drawn yet
	if s := r.settled(); !strings.Contains(s, "allow, and rule-of-q2 this session") || strings.Contains(s, "rule-of-q1") {
		t.Fatalf("the second question:\n%s", s)
	}
	r.keys("f")
	r.sent(2, granted("q2", "rule-of-q2"))
}

func TestAPermissionAndAQuestionEachHaveTheirOffer(t *testing.T) {
	r := newRV(t, true, offering("of-the-question", nil), tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer {
		return client.GrantOffer{Rule: "of-the-permission"}
	}))
	r.send(tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{*asksAbout("q1", "c9")}, Permissions: []view.Permission{perm("c1", `{}`)}}})
	if s := r.settled(); !strings.Contains(s, "[f] allow, and of-the-question this session") || strings.Contains(s, "of-the-permission") {
		t.Fatalf("the question:\n%s", s)
	}
	r.keys("f")
	r.sent(1, granted("q1", "of-the-question"))
	if s := r.settled(); !strings.Contains(s, "[a] always of-the-permission this session") || strings.Contains(s, "[f]") {
		t.Fatalf("the permission:\n%s", s)
	}
	r.keys("f")
	r.sent(1, granted("q1", "of-the-question"))
	r.settled()
	r.keys("a")
	r.sent(2, client.Answer{Calls: []client.CallAnswer{{CallID: "c1", Verdict: client.VerdictApprove, Grant: client.GrantSession, Rule: "of-the-permission"}}})
}

// labelled offers o for every question and every permission.
func labelled(o client.GrantOffer) []tui.Option {
	return []tui.Option{
		tui.WithQuestionOffer(func(context.Context, agentturn.Question) client.GrantOffer { return o }),
		tui.WithGrantOffer(func(context.Context, view.Permission) client.GrantOffer { return o }),
	}
}

// aQuestionAndAPermission are the two panels, each on the row of its call.
func aQuestionAndAPermission() (question, permission tui.ModelMsg) {
	call := view.Call{CallID: "c1", Name: "agent_send", Args: `{}`}
	rows := []view.Row{{EntryID: "e1", Item: &openresponses.FunctionCall{CallID: "c1", Name: "agent_send", Arguments: `{}`}, Call: &call}}
	q := *asksAbout("q1", "c1")
	q.CallID = "c1"
	return tui.ModelMsg{Model: view.Model{Questions: []agentturn.Question{q}, Rows: rows}},
		tui.ModelMsg{Model: view.Model{Permissions: []view.Permission{perm("c1", `{}`)}, Rows: rows}}
}

var ctrlO = tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}

// An offer's label is what the panels show, and its rule what is sent back;
// ctrl+o shows both.
func TestALabelIsShownAndTheRuleSent(t *testing.T) {
	question, permission := aQuestionAndAPermission()
	o := client.GrantOffer{Rule: "exec(^go)", Label: "go\u202e commands", Saved: true}
	approved := func(g client.Grant) client.Intent {
		return client.Answer{Calls: []client.CallAnswer{{CallID: "c1", Verdict: client.VerdictApprove, Grant: g, Rule: o.Rule}}}
	}
	for name, c := range map[string]struct {
		model tui.ModelMsg
		shown string
		keys  []string
		want  client.Intent
	}{
		"a question":   {question, "[f] allow, and go commands this session", []string{"f"}, granted("q1", o.Rule)},
		"a permission": {permission, "[a] always go commands this session", []string{"a"}, approved(client.GrantSession)},
		"a saved one":  {permission, "[a] always go commands this session", []string{"A", "\r"}, approved(client.GrantSaved)},
	} {
		r := newRV(t, true, labelled(o)...)
		r.send(c.model)
		if s := r.settled(); !strings.Contains(s, c.shown) || strings.Contains(s, o.Rule) {
			t.Fatalf("%s:\n%s", name, s)
		}
		r.send(ctrlO)
		if s := r.settled(); !strings.Contains(s, "rule offered: go commands (rule: exec(^go))") {
			t.Errorf("%s: ctrl+o:\n%s", name, s)
		}
		for i, k := range c.keys {
			r.keys(k)
			if i < len(c.keys)-1 {
				if s := r.settled(); !strings.Contains(s, "Save go commands beyond this session?") {
					t.Fatalf("%s: the confirmation:\n%s", name, s)
				}
			}
		}
		r.sent(1, c.want)
	}
}

// A label is cleaned and cut as a rule is, with the whole under ctrl+o.
func TestAnOfferedLabelIsCut(t *testing.T) {
	question, permission := aQuestionAndAPermission()
	o := client.GrantOffer{Rule: "RULE_SENT", Label: "run\x1b[31m\r\n" + strings.Repeat("abc ", 150) + "LABEL_TAIL"}
	for name, model := range map[string]tui.ModelMsg{"a question": question, "a permission": permission} {
		r := newRV(t, true, labelled(o)...)
		r.send(tea.WindowSizeMsg{Width: 100, Height: 40})
		r.send(model)
		if s := r.draw(); !strings.Contains(s, "(ctrl+o)") || strings.Contains(s, "LABEL_TAIL") || strings.Contains(s, "RULE_SENT") || strings.ContainsAny(s, "\r\x1b") {
			t.Errorf("%s:\n%s", name, s)
		}
		r.send(ctrlO)
		if s := r.draw(); !strings.Contains(s, "LABEL_TAIL") || !strings.Contains(s, "RULE_SENT") {
			t.Errorf("%s: ctrl+o:\n%s", name, s)
		}
	}
}

// An offer whose shown text cleans to nothing offers no key: a key the panel
// does not show grants nothing, on either panel.
func TestAnOfferThatShowsNothingHasNoKey(t *testing.T) {
	question, permission := aQuestionAndAPermission()
	for name, o := range map[string]client.GrantOffer{
		"a rule of no character":  {Rule: "\u202e\u0007", Saved: true},
		"a rule of white space":   {Rule: " \n\t ", Saved: true},
		"a label of no character": {Rule: "bash(*)", Label: "\u202e\u0007", Saved: true},
		"a label of white space":  {Rule: "bash(*)", Label: " \n ", Saved: true},
		"a label with no rule":    {Label: "everything", Saved: true},
		"a label over no rule":    {Rule: "\u202e\u0007", Label: "everything", Saved: true},
	} {
		for panel, model := range map[string]tui.ModelMsg{"question": question, "permission": permission} {
			r := newRV(t, true, labelled(o)...)
			r.send(model)
			r.send(ctrlO)
			s := r.settled()
			if strings.Contains(s, "this session") || strings.Contains(s, "save it") || strings.Contains(s, "rule offered") {
				t.Errorf("%s, %s:\n%s", name, panel, s)
			}
			r.keys("fa")
			if panel == "question" {
				// a begins a note, which Esc leaves.
				r.send(tea.KeyPressMsg{Code: tea.KeyEscape})
				r.none(name + ", " + panel)
				continue
			}
			r.keys("A")
			if s := r.settled(); strings.Contains(s, "beyond this session") {
				t.Errorf("%s: A asks to save:\n%s", name, s)
			}
			r.keys("\r")
			r.none(name + ", " + panel)
		}
	}
}

// f grants only where the panel shows it, whatever offer is kept.
func TestFGrantsNothingOnAQuestionWithoutTheKey(t *testing.T) {
	form := *asksAbout("q1", "c1")
	form.Elicitation.Schema = json.RawMessage(`{"type":"object"}`)
	for name, q := range map[string]agentturn.Question{
		"a question of no call": {ID: "q1", Elicitation: agenttool.Elicitation{Message: "may I?"}},
		"a form":                form,
	} {
		r := newRV(t, true)
		r.send(questions(q))
		r.m.PutQuestionOffer(q, client.GrantOffer{Rule: offeredRule})
		if s := r.settled(); strings.Contains(s, "[f]") {
			t.Fatalf("%s:\n%s", name, s)
		}
		r.keys("f")
		r.none(name)
	}
}

// An answer given without its grant is shown and stays given: the question is
// not asked again, as a refused one is.
func TestAReplyWithNoGrantMadeStaysAnswered(t *testing.T) {
	r := newRV(t, true, offering(offeredRule, nil))
	r.send(questions(*asksAbout("q1", "c1"), *asksAbout("q2", "c2")))
	r.settled()
	r.ctl.setRefuse(fmt.Errorf("%w: the policy is read only", client.ErrNoGrant))
	r.keys("f")
	r.sent(1, granted("q1", offeredRule))
	s := r.settled()
	if !strings.Contains(s, "no grant was made: the policy is read only") || !strings.Contains(s, "Question (2/2)") {
		t.Fatalf("after an answer with no grant:\n%s", s)
	}
	r.ctl.setRefuse(nil)
	r.keys("y")
	r.sent(2, accepted("q2", ""))
	if s := r.settled(); strings.Contains(s, "[y] allow") {
		t.Errorf("a question is asked again:\n%s", s)
	}

	// A refusal asks it again.
	r = newRV(t, true, offering(offeredRule, nil))
	r.send(questions(*asksAbout("q1", "c1")))
	r.settled()
	r.ctl.setRefuse(errors.New("not now"))
	r.keys("f")
	if s := r.settled(); !strings.Contains(s, "reply: not now") || !strings.Contains(s, "[f] allow") {
		t.Errorf("after a refusal:\n%s", s)
	}
}

// The rule is the host's text: it is cleaned, cut to a few rows with the whole
// of it under ctrl+o, and no row of it reads as a choice.
func TestAnOfferedRuleIsCleanedAndCut(t *testing.T) {
	q := *asksAbout("q1", "c1")
	q.CallID = "c1"
	call := view.Call{CallID: "c1", Name: "agent_send", Args: `{}`}
	model := view.Model{Questions: []agentturn.Question{q},
		Rows: []view.Row{{EntryID: "e1", Item: &openresponses.FunctionCall{CallID: "c1", Name: "agent_send", Arguments: `{}`}, Call: &call}}}

	rule := "run\u202e(\x1b[31m\r\n" + strings.Repeat("abc ", 150) + "RULE-TAIL)"
	r := newRV(t, true, offering(rule, nil))
	r.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	r.send(tui.ModelMsg{Model: model})
	s := r.draw()
	rows := choicesOf(t, s)
	if len(rows) > 6 || !strings.Contains(s, "(ctrl+o)") || strings.Contains(s, "RULE-TAIL") || strings.ContainsAny(s, "\u202e\r\x1b") {
		t.Errorf("%d rows of choices:\n%s", len(rows), s)
	}
	if got := rows[len(rows)-1]; got != "  [a] allow with a note   [n] refuse" {
		t.Errorf("the last choices: %q", got)
	}
	r.send(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if s := r.draw(); !strings.Contains(s, "rule offered: run") || !strings.Contains(s, "RULE-TAIL") {
		t.Errorf("ctrl+o does not show the whole rule:\n%s", s)
	}

	// A row the rule wraps onto is indented past the choices'.
	r = newRV(t, true, offering(strings.Repeat("a", 33)+" [n] refuse", nil))
	r.send(tea.WindowSizeMsg{Width: 40, Height: 30})
	r.send(questions(q))
	want := []string{"  [y] allow", "  [f] allow, and", "      " + strings.Repeat("a", 33), "      [n] refuse this session"}
	if got := screenRows(r.draw()); !strings.Contains(strings.Join(got, "\n"), strings.Join(want, "\n")) {
		t.Errorf("the rows:\n%s", strings.Join(got, "\n"))
	}
}
