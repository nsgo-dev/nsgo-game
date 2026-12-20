package flow_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func newSaveMachine() *flow.Machine[string] {
	m := flow.NewMachine("idle")
	m.AddState("idle", flow.State{})
	m.AddState("walk", flow.State{})
	return m
}

// TestMachinePartRoundTripsThroughGame checks that Machine.Part and the deprecated Machine.SavePart both register with save.Game, restore the saved state, and reset the machine when a slot omits the part.
func TestMachinePartRoundTripsThroughGame(t *testing.T) {
	cases := []struct {
		name string
		part func(*flow.Machine[string]) save.Part
	}{
		{"Part", func(m *flow.Machine[string]) save.Part { return m.Part() }},
		//lint:ignore SA1019 the deprecated method must keep working until it is removed
		{"SavePart", func(m *flow.Machine[string]) save.Part { return m.SavePart() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newSaveMachine()
			part := tc.part(m)
			if _, ok := part.(save.StagedPart); !ok {
				t.Fatalf("%s returned %T, want save.StagedPart", tc.name, part)
			}
			if _, ok := part.(save.Resetter); !ok {
				t.Fatalf("%s returned %T, want save.Resetter", tc.name, part)
			}
			m.SetState("walk")

			store := save.NewFileStore(t.TempDir())
			g := save.NewGame()
			g.Register("machine", 1, part)
			if err := g.Save(store, "slot"); err != nil {
				t.Fatalf("Save: %v", err)
			}

			m2 := newSaveMachine()
			g2 := save.NewGame()
			g2.Register("machine", 1, tc.part(m2))
			if err := g2.Load(store, "slot"); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := m2.Snapshot(); got.Current != "walk" || !got.Started {
				t.Fatalf("restored snapshot = %+v, want started in walk", got)
			}

			if err := save.NewGame().Save(store, "empty"); err != nil {
				t.Fatalf("Save empty slot: %v", err)
			}
			if err := g2.Load(store, "empty"); err != nil {
				t.Fatalf("Load empty slot: %v", err)
			}
			if got := m2.Snapshot(); got.Current != "idle" || got.Started {
				t.Fatalf("reset snapshot = %+v, want unstarted idle", got)
			}
		})
	}
}
