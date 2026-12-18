package save_test

import (
	"encoding/json"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"testing"
)

func TestMigrationRegistryPlanApply(t *testing.T) {
	r, err := save.NewMigrationRegistry(map[int]save.Migration{1: func(b json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{"v":2}`), nil }, 2: func(b json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{"v":3}`), nil }})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := r.Plan(1, 3)
	if len(plan) != 2 {
		t.Fatal(plan)
	}
	got, err := r.Apply(json.RawMessage(`{"v":1}`), 1, 3)
	if err != nil || string(got) != `{"v":3}` {
		t.Fatalf("%s %v", got, err)
	}
}
func TestMigrationRegistryRejectsGapAndInvalidJSON(t *testing.T) {
	r, _ := save.NewMigrationRegistry(nil)
	if _, err := r.Plan(1, 2); err == nil {
		t.Fatal("gap accepted")
	}
	r, _ = save.NewMigrationRegistry(map[int]save.Migration{1: func(json.RawMessage) (json.RawMessage, error) { return json.RawMessage("bad"), nil }})
	if _, err := r.Apply(json.RawMessage(`{}`), 1, 2); err == nil {
		t.Fatal("invalid json accepted")
	}
	if _, err := r.Apply(json.RawMessage(`bad`), 1, 1); err == nil {
		t.Fatal("invalid input accepted without migrations")
	}
}
