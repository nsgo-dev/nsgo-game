package savepart_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
)

// Compile-time structural compatibility with github.com/nsgo-dev/nsgo-game/pkg/save.
var (
	_ save.Part           = savepart.Part(nil)
	_ save.StagedPart     = savepart.StagedPart(nil)
	_ save.Resetter       = savepart.Resetter(nil)
	_ savepart.Part       = save.Part(nil)
	_ savepart.StagedPart = save.StagedPart(nil)
	_ savepart.Resetter   = save.Resetter(nil)
)

func TestStagedFuncPartWorksWithSaveGame(t *testing.T) {
	type state struct {
		HP int `json:"hp"`
	}
	live := 100
	part := savepart.StagedFuncPart(
		func() (state, error) { return state{HP: live}, nil },
		func(st state) (func(), error) {
			if st.HP < 0 {
				return nil, errors.New("negative hp")
			}
			return func() { live = st.HP }, nil
		},
		func() { live = 50 },
	)

	if _, ok := part.(save.StagedPart); !ok {
		t.Fatalf("StagedFuncPart returned %T, want save.StagedPart", part)
	}
	if _, ok := part.(save.Resetter); !ok {
		t.Fatalf("StagedFuncPart returned %T, want save.Resetter", part)
	}

	store := save.NewFileStore(t.TempDir())
	g1 := save.NewGame()
	g1.Register("hero", 1, part)
	if err := g1.Save(store, "slot1"); err != nil {
		t.Fatalf("Save: %v", err)
	}

	live = 1
	g2 := save.NewGame()
	g2.Register("hero", 1, part)
	if err := g2.Load(store, "slot1"); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if live != 100 {
		t.Fatalf("live = %d, want 100", live)
	}

	// PrepareLoad rejects invalid state without mutating live.
	raw, _ := json.Marshal(state{HP: -5})
	if _, err := part.PrepareLoad(raw); err == nil {
		t.Fatal("PrepareLoad(-5) succeeded, want error")
	}
	if live != 100 {
		t.Fatalf("live mutated to %d after failed PrepareLoad", live)
	}

	// Reset restores default when slot omits part.
	gEmpty := save.NewGame()
	if err := gEmpty.Save(store, "empty"); err != nil {
		t.Fatalf("Save empty: %v", err)
	}
	if err := g2.Load(store, "empty"); err != nil {
		t.Fatalf("Load empty: %v", err)
	}
	if live != 50 {
		t.Fatalf("live after missing-part reset = %d, want 50", live)
	}
}

func TestFuncPartRoundTripAndReset(t *testing.T) {
	val := "alpha"
	p := savepart.FuncPart(
		func() (string, error) { return val, nil },
		func(s string) error { val = s; return nil },
		func() { val = "reset" },
	)
	got, err := p.SaveState()
	if err != nil || got != "alpha" {
		t.Fatalf("SaveState = %v, %v; want alpha", got, err)
	}
	if err := p.LoadState(json.RawMessage(`"beta"`)); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if val != "beta" {
		t.Fatalf("val = %q, want beta", val)
	}
	p.(savepart.Resetter).ResetState()
	if val != "reset" {
		t.Fatalf("val after reset = %q, want reset", val)
	}
}
