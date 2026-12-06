package view

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/ChristopherDavenport/agentturn"
)

// A delivered result is the work the model started and went on without:
// a background sub-agent's answer, a background process's exit. The
// session hands it back as a user message whose trigger names the call
// that started the work (agentturn's callee trigger's Ref; a background
// process's exit carries the call as its "call" member). A client draws
// that row as the tool's own row, linked to the call, not as a message:
// the call is what the person asked for, and the result is its answer
// coming back late.
//
// The framing is the one the dax session writes (dax agent/deliver.go): a
// header line, a notice, the payload between two marker lines. The
// header is what says what finished, and only the shapes below are read;
// any other text is a message, as it always was.

// Delivery is a delivered result, read apart from its framing. Row.Delivery
// is set on the row of a result whose text has the framing and a header
// this package knows; a result whose text does not is drawn as a message.
type Delivery struct {
	// Kind is DeliverySubAgent for a background sub-agent's answer, or
	// DeliveryProcess for a background process's exit.
	Kind string
	// ID is the sub-agent's id ("task-3") or the process's number ("4").
	ID string
	// Name is the sub-agent's tool ("task", "explore"); "" for a process.
	Name string
	// CallTool is the tool of the call that started the work (Row's
	// ResultOf), as the record names it, wherever that call is in the
	// session: "background", "task". A client draws the result in that
	// call's colors. "" when the record holds no such call.
	CallTool string
	// Outcome is how the work ended, as the header words it: "finished",
	// "failed", "exited with status 0".
	Outcome string
	// Took is how long the work ran, as the header words it ("3m"). ""
	// when the header says none.
	Took string
	// Command is a process's command as the header states it. "" for a
	// sub-agent.
	Command string
	// Payload is the text between the markers: the sub-agent's answer or
	// the process's unread output. It is the model's or a program's text;
	// a client cleans it before it draws it.
	Payload string
}

// What a Delivery's Kind is.
const (
	// DeliverySubAgent: a background sub-agent's answer, delivered under
	// agentturn's callee trigger.
	DeliverySubAgent = "sub-agent"
	// DeliveryProcess: a background process's exit.
	DeliveryProcess = "process"
)

// The markers the dax session frames a delivery with.
const (
	deliveredOpen  = "<<<delivered-data"
	deliveredClose = "delivered-data>>>"
)

// The header lines the dax session writes for a delivery, which are the
// only ones read as a result.
var (
	// [Background task sub-agent (id task-3, call toolu_1) finished after 3m.]
	subAgentHeader = regexp.MustCompile(`^\[Background (\S+) sub-agent \(id ([^,()]+), call [^()]+\) (.+) after (\S+)\.\]$`)
	// [Background process 4 exited with status 0 after 2s. Command: make check]
	processHeader = regexp.MustCompile(`^\[Background process (\d+) (.+) after (\S+)\. Command: (.*)\]$`)
)

// parseDelivery reads text as a delivered result. It reports false for
// any text that is not one: no header of a known shape, or no marker
// pair around the payload. It never reads past the text it is given.
func parseDelivery(text string) (Delivery, bool) {
	head, rest, ok := strings.Cut(text, "\n")
	if !ok {
		return Delivery{}, false
	}
	var d Delivery
	switch {
	case subAgentHeader.MatchString(head):
		m := subAgentHeader.FindStringSubmatch(head)
		d = Delivery{Kind: DeliverySubAgent, Name: m[1], ID: m[2], Outcome: m[3], Took: m[4]}
	case processHeader.MatchString(head):
		m := processHeader.FindStringSubmatch(head)
		d = Delivery{Kind: DeliveryProcess, ID: m[1], Outcome: m[2], Took: m[3], Command: m[4]}
	default:
		return Delivery{}, false
	}
	// The notice line sits between the header and the open marker; the
	// first open marker is the frame's, since the payload's own markers
	// are neutralised before they are written.
	_, after, ok := strings.Cut(rest, deliveredOpen+"\n")
	if !ok {
		return Delivery{}, false
	}
	payload, ok := strings.CutSuffix(after, "\n"+deliveredClose)
	if !ok {
		return Delivery{}, false
	}
	d.Payload = payload
	return d, true
}

// resultOf is the call a message answers: the callee trigger's Ref, or
// any trigger's "call" member (a background process's exit names the call
// that started the process). "" for a message that names none, which is
// every message but a delivered result.
func resultOf(p *Provenance) string {
	if p == nil || p.Source == nil {
		return ""
	}
	if p.Source.Kind == agentturn.TriggerCallee && p.Source.Ref != "" {
		return p.Source.Ref
	}
	var call string
	if raw, ok := p.Source.Unknown["call"]; ok && json.Unmarshal(raw, &call) == nil {
		return call
	}
	return ""
}

// settleResult sets a row's ResultOf and, when the row is a delivered
// result whose text has the framing, its Delivery. The row's Item and
// Provenance must be set.
func (r *Row) settleResult() {
	r.ResultOf = resultOf(r.Provenance)
	if r.ResultOf == "" {
		return
	}
	if text, ok := textOf(r.Item); ok {
		if d, ok := parseDelivery(text); ok {
			r.Delivery = &d
		}
	}
}
