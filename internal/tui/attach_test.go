package tui_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/internal/tui"
)

// pngPart is an image as a host's paste function makes one.
func pngPart(b string) *openresponses.InputImage {
	return &openresponses.InputImage{ImageURL: "data:image/png;base64," + b}
}

// imagePaste is a paste function that gives the images in order, then
// nothing; calls counts its calls.
func imagePaste(calls *atomic.Int32, imgs ...*openresponses.InputImage) func(context.Context) (tui.Attachment, bool, error) {
	return func(context.Context) (tui.Attachment, bool, error) {
		n := int(calls.Add(1))
		if n > len(imgs) {
			return tui.Attachment{}, false, nil
		}
		return tui.Attachment{Kind: "image", Part: imgs[n-1]}, true, nil
	}
}

// A paste of an image puts [image #n] in the input where the cursor is,
// each paste its own; the line goes with each image just after its
// reference, and the person's row says what it holds.
func TestPastedImagesGoInTheLineAtTheirPlace(t *testing.T) {
	var seen []tui.Line
	var mu sync.Mutex
	var calls atomic.Int32
	one, two := pngPart("iVBORw0KGgoAAAA="), pngPart("iVBORw0KGgoBBBB=")
	a := newAppWith(t, cfgWith(say(nil, nil, "two screenshots")), nil, nil,
		tui.WithPasteAttachment(imagePaste(&calls, one, two)),
		tui.WithSubmit(func(_ context.Context, l tui.Line) (tui.Submission, error) {
			mu.Lock()
			seen = append(seen, l)
			mu.Unlock()
			return tui.Submission{Prompt: []openresponses.Item{openresponses.UserMessage(tui.Content(l.Text, l.Attachments)...)}}, nil
		}))
	a.typeText("compare ")
	a.key("alt+v")
	a.waitFor("the first reference", func(s string) bool { return strings.Contains(inputLine(s), "compare [image #1]") })
	a.typeText(" with ")
	a.key("ctrl+v")
	a.waitFor("the second reference", func(s string) bool { return strings.Contains(inputLine(s), "with [image #2]") })
	a.typeText(" please")
	a.key("enter")
	a.waitFor("the row and the answer", has("compare [image #1] with [image #2] please", "▣ image image/png 11 B  ▣ image image/png 11 B", "two screenshots", "idle"))

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("the submit function saw %d lines", len(seen))
	}
	l := seen[0]
	if len(l.Attachments) != 2 || l.Attachments[0].Ref != "[image #1]" || l.Attachments[1].Ref != "[image #2]" || l.Attachments[0].Part != one {
		t.Fatalf("attachments %+v", l.Attachments)
	}
	got := tui.Content(l.Text, l.Attachments)
	want := []string{"compare [image #1]", "image", " with [image #2]", "image", " please"}
	if len(got) != len(want) {
		t.Fatalf("content %d parts, want %d", len(got), len(want))
	}
	for i, p := range got {
		switch p := p.(type) {
		case *openresponses.InputText:
			if p.Text != want[i] {
				t.Errorf("part %d is %q, want %q", i, p.Text, want[i])
			}
		case *openresponses.InputImage:
			if want[i] != "image" {
				t.Errorf("part %d is an image, want %q", i, want[i])
			}
		}
	}
}

// A reference deleted before the line is sent sends nothing; a paste
// function's error is shown and pastes nothing; a terminal's paste with
// no text asks the paste function.
func TestAPastedImageIsTheInputsWhileItsReferenceIs(t *testing.T) {
	var seen []tui.Line
	var mu sync.Mutex
	var calls atomic.Int32
	src := &handSource{}
	ctl := &intents{}
	fail := errors.New("the clipboard holds no \x1b[2Jimage")
	var failing atomic.Bool
	paste := imagePaste(&calls, pngPart("AA=="), pngPart("BB=="))
	a := newViewApp(t, src, ctl.act,
		tui.WithPasteAttachment(func(ctx context.Context) (tui.Attachment, bool, error) {
			if failing.Load() {
				return tui.Attachment{}, false, fail
			}
			return paste(ctx)
		}),
		tui.WithSubmit(func(_ context.Context, l tui.Line) (tui.Submission, error) {
			mu.Lock()
			seen = append(seen, l)
			mu.Unlock()
			return tui.Submission{Reply: "ok"}, nil
		}))
	a.paste("")
	a.waitFor("the empty paste's image", func(s string) bool { return strings.Contains(inputLine(s), "[image #1]") })
	for range len("[image #1]") {
		a.key("backspace")
	}
	a.typeText("hi")
	a.key("enter")
	a.waitFor("the reply", has("ok"))

	failing.Store(true)
	a.key("ctrl+v")
	s := a.waitFor("the error", has("paste: the clipboard holds no"))
	if strings.Contains(s, "\x1b[2J") {
		t.Error("the error was drawn uncleaned")
	}
	if in := inputLine(s); strings.Contains(in, "[image") {
		t.Errorf("a failed paste put %q in the input", in)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0].Text != "hi" || len(seen[0].Attachments) != 0 {
		t.Errorf("the submit function saw %+v", seen)
	}
}

func TestContentPutsEachAttachmentAfterItsReference(t *testing.T) {
	img := pngPart("AA==")
	for _, tc := range []struct {
		name string
		text string
		atts []tui.Attached
		want []string
	}{
		{"text alone", "hello", nil, []string{"hello"}},
		{"leading", "[image #1] what is this", []tui.Attached{{Ref: "[image #1]", Part: img}}, []string{"[image #1]", "image", " what is this"}},
		{"trailing", "see [image #3]", []tui.Attached{{Ref: "[image #3]", Part: img}}, []string{"see [image #3]", "image"}},
		{"named twice, attached once", "[image #1] and [image #1]", []tui.Attached{{Ref: "[image #1]", Part: img}}, []string{"[image #1]", "image", " and [image #1]"}},
		{"a reference not in the text", "plain", []tui.Attached{{Ref: "[image #9]", Part: img}}, []string{"plain"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tui.Content(tc.text, tc.atts)
			var kinds []string
			for _, p := range got {
				if tx, ok := p.(*openresponses.InputText); ok {
					kinds = append(kinds, tx.Text)
				} else {
					kinds = append(kinds, "image")
				}
			}
			if strings.Join(kinds, "|") != strings.Join(tc.want, "|") {
				t.Errorf("got %q, want %q", kinds, tc.want)
			}
		})
	}
}
