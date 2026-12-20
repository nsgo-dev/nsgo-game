package dialogue_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// TestRunnerPartRoundTripsThroughGame checks that Runner.Part and the deprecated Runner.SavePart both register with save.Game, restore variables and visit counts, and clear them when a slot omits the part.
func TestRunnerPartRoundTripsThroughGame(t *testing.T) {
	script, err := dialogue.ParseYarn("title: Start\n---\nHello.\n===\n")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		part func(*dialogue.Runner) save.Part
	}{
		{"Part", func(r *dialogue.Runner) save.Part { return r.Part() }},
		//lint:ignore SA1019 the deprecated method must keep working until it is removed
		{"SavePart", func(r *dialogue.Runner) save.Part { return r.SavePart() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := dialogue.NewRunner(script, dialogue.Options{})
			part := tc.part(r)
			if _, ok := part.(save.StagedPart); !ok {
				t.Fatalf("%s returned %T, want save.StagedPart", tc.name, part)
			}
			if _, ok := part.(save.Resetter); !ok {
				t.Fatalf("%s returned %T, want save.Resetter", tc.name, part)
			}
			r.SetVar("$gold", 7)
			if _, err := r.Start("Start"); err != nil {
				t.Fatalf("Start: %v", err)
			}

			store := save.NewFileStore(t.TempDir())
			g := save.NewGame()
			g.Register("dialogue", 1, part)
			if err := g.Save(store, "slot"); err != nil {
				t.Fatalf("Save: %v", err)
			}

			r2 := dialogue.NewRunner(script, dialogue.Options{})
			g2 := save.NewGame()
			g2.Register("dialogue", 1, tc.part(r2))
			if err := g2.Load(store, "slot"); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if v, ok := r2.Var("gold"); !ok || v != float64(7) {
				t.Fatalf("restored gold = %v, %v; want 7, true", v, ok)
			}
			if n := r2.Visited("Start"); n != 1 {
				t.Fatalf("restored Visited(Start) = %d, want 1", n)
			}

			if err := save.NewGame().Save(store, "empty"); err != nil {
				t.Fatalf("Save empty slot: %v", err)
			}
			if err := g2.Load(store, "empty"); err != nil {
				t.Fatalf("Load empty slot: %v", err)
			}
			if _, ok := r2.Var("gold"); ok {
				t.Fatal("gold survived loading a slot without the dialogue part")
			}
			if n := r2.Visited("Start"); n != 0 {
				t.Fatalf("Visited(Start) after reset = %d, want 0", n)
			}
		})
	}
}
