package modsurface_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding/modsurface"
)

func TestValidators(t *testing.T) {
	if !modsurface.ValidHostCapability("inventory.read") {
		t.Fatal("inventory.read should be valid")
	}
	for _, bad := range []string{"", "nodot", "Upper.cap", "inv.bad-seg", "inv..read"} {
		if modsurface.ValidHostCapability(bad) {
			t.Errorf("ValidHostCapability(%q) = true, want false", bad)
		}
	}

	if err := modsurface.ValidateModuleName("mygame/inventory"); err != nil {
		t.Fatalf("ValidateModuleName(valid): %v", err)
	}
	for _, bad := range []string{"", "game", "nsgo", "nsgo/core", "nsgo:ui", "/abs", "a/../b", "a b"} {
		if err := modsurface.ValidateModuleName(bad); err == nil {
			t.Errorf("ValidateModuleName(%q) = nil, want error", bad)
		}
	}

	validMod := modsurface.ModModule{
		Name:       "mygame/inventory",
		Capability: "inventory.read",
		Funcs:      map[string]any{"count": func() int { return 0 }},
	}
	if err := modsurface.ValidateModModule(validMod); err != nil {
		t.Fatalf("ValidateModModule(valid): %v", err)
	}
	var typedNilFn func() int
	badMods := []modsurface.ModModule{
		{Name: "mygame/empty", Capability: "inventory.read"},
		{Name: "mygame/nonfunc", Capability: "inventory.read", Funcs: map[string]any{"x": 42}},
		{Name: "mygame/nilfunc", Capability: "inventory.read", Funcs: map[string]any{"x": nil}},
		{Name: "mygame/typednil", Capability: "inventory.read", Funcs: map[string]any{"x": typedNilFn}},
		{Name: "mygame/nocap", Funcs: map[string]any{"f": func() {}}},
		{Name: "mygame/both", Capability: "a.b", Capabilities: []string{"c.d"}, Funcs: map[string]any{"f": func() {}}},
		{Name: "mygame/dupcaps", Capabilities: []string{"a.b", "a.b"}, Funcs: map[string]any{"f": func() {}}},
		{Name: "mygame/badcap", Capability: "invalid", Funcs: map[string]any{"f": func() {}}},
	}
	for _, m := range badMods {
		if err := modsurface.ValidateModModule(m); err == nil {
			t.Errorf("ValidateModModule(%+v) = nil, want error", m)
		}
	}

	if err := modsurface.ValidateEventSpec(modsurface.EventSpec{
		Name:    "loot.dropped",
		Payload: []modsurface.FieldSpec{{Name: "item", Type: "string"}},
	}); err != nil {
		t.Fatalf("ValidateEventSpec(valid): %v", err)
	}
	if err := modsurface.ValidateEventSpec(modsurface.EventSpec{Name: ""}); err == nil {
		t.Error("ValidateEventSpec(empty) = nil, want error")
	}
	if err := modsurface.ValidateEventSpec(modsurface.EventSpec{
		Name:    "dup",
		Payload: []modsurface.FieldSpec{{Name: "a", Type: "string"}, {Name: "a", Type: "number"}},
	}); err == nil {
		t.Error("ValidateEventSpec(dup payload field) = nil, want error")
	}

	if err := modsurface.ValidatePrefabSpec(modsurface.PrefabSpec{
		Name:  "chest",
		Props: []modsurface.FieldSpec{{Name: "locked", Type: "boolean", Optional: true}},
	}); err != nil {
		t.Fatalf("ValidatePrefabSpec(valid): %v", err)
	}
	if err := modsurface.ValidatePrefabSpec(modsurface.PrefabSpec{Name: ""}); err == nil {
		t.Error("ValidatePrefabSpec(empty) = nil, want error")
	}

	if err := modsurface.ValidateStateKeySpec(modsurface.StateKeySpec{Key: "gold", Type: "number", Writable: true}); err != nil {
		t.Fatalf("ValidateStateKeySpec(valid): %v", err)
	}
	for _, bad := range []modsurface.StateKeySpec{
		{Key: "", Type: "number"},
		{Key: "gold", Type: ""},
		{Key: "gold", Type: "number\nexport const x = 1"},
	} {
		if err := modsurface.ValidateStateKeySpec(bad); err == nil {
			t.Errorf("ValidateStateKeySpec(%+v) = nil, want error", bad)
		}
	}

	var empty modsurface.Contributions
	if !empty.Empty() {
		t.Error("zero Contributions should be Empty")
	}
	empty.Events = []modsurface.EventSpec{{Name: "ev"}}
	if empty.Empty() {
		t.Error("non-empty Contributions reported Empty")
	}
}
