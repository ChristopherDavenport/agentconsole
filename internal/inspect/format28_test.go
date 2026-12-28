package inspect_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ChristopherDavenport/agentsession"
	"github.com/ChristopherDavenport/agentsession/jsonl"
	"github.com/ChristopherDavenport/openresponses"

	"github.com/ChristopherDavenport/agentconsole/internal/inspect"
	"github.com/ChristopherDavenport/agentconsole/view"
)

// A session of format 0.28 (agentsession's own fixtures) opens from a store,
// is followed as it grows, and shows every entry: a compaction that records
// the request of its summary, and events whose from_link names a sub-agent's
// link.
func TestASessionOfFormat28OpensAndIsFollowed(t *testing.T) {
	for _, name := range []string{"summary-request", "callee-events"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			data, err := os.ReadFile("testdata/agentsession/" + name + ".jsonl")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte(`"format":"agentsession/0.28"`)) {
				t.Fatal("the fixture is not of format 0.28")
			}
			store, err := jsonl.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			s, err := store.Import(ctx, bytes.NewReader(data), true)
			if err != nil {
				t.Fatal(err)
			}
			id, held := s.ID(), s.Len()

			v, steps := view.New(), 0
			for ch, err := range store.Follow(ctx, id, "") {
				if err != nil {
					t.Fatal(err)
				}
				v.Record(ch)
				if steps++; steps == 1 {
					if len(v.Model().Rows) == 0 {
						t.Fatal("the snapshot shows nothing")
					}
					if _, err := store.Append(ctx, id, agentsession.NewItemEntry(openresponses.UserText("and this, followed"))); err != nil {
						t.Fatal(err)
					}
					continue
				}
				break
			}
			rows := v.Model().Rows
			if m, ok := rows[len(rows)-1].Item.(*openresponses.Message); !ok || m.Text() != "and this, followed" {
				t.Errorf("the entry followed is not the last row: %+v", rows[len(rows)-1])
			}

			read, err := store.Read(ctx, id)
			if err != nil || read.Len() != held+1 {
				t.Fatalf("%d entries read, %v; want %d", read.Len(), err, held+1)
			}
			in := inspect.New(fileSource{read})
			sp, err := in.Session(ctx, id, read.Leaf(), read.Len())
			if err != nil {
				t.Fatal(err)
			}
			if text := joined(sp.Lines()); strings.Contains(text, "FAILED") || strings.Contains(text, "mismatch") {
				t.Errorf("the session pane:\n%s", text)
			}
			for _, e := range read.Path(read.Leaf()) {
				p, err := in.Entry(ctx, id, read.Leaf(), e.Base().ID, read.Len())
				if err != nil {
					t.Errorf("%s: %v", e.EntryType(), err)
					continue
				}
				if text := joined(p.Lines()); text == "" || strings.Contains(text, "FAILED") {
					t.Errorf("the pane of a %s:\n%s", e.EntryType(), text)
				}
			}
		})
	}
}
