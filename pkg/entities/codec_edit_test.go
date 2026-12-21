package entities_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestWorldDecodePatchRemoveComponent(t *testing.T) {
	type stats struct {
		HP   int            `json:"hp"`
		Max  int            `json:"max"`
		Tags map[string]int `json:"tags,omitempty"`
	}

	w := entities.NewWorld()
	if err := entities.RegisterCodec[stats](w, "stats"); err != nil {
		t.Fatal(err)
	}
	if err := entities.RegisterCodec[entities.Transform2D](w, "xform"); err != nil {
		t.Fatal(err)
	}
	e := w.Spawn()
	entities.Set(w, e, stats{HP: 10, Max: 20, Tags: map[string]int{"fire": 1}})

	// Patch updates only supplied fields and preserves omitted fields.
	if err := w.PatchComponent(e, "stats", json.RawMessage(`{"hp": 7}`)); err != nil {
		t.Fatalf("PatchComponent: %v", err)
	}
	got, ok := entities.Get[stats](w, e)
	if !ok || got.HP != 7 || got.Max != 20 || got.Tags["fire"] != 1 {
		t.Fatalf("after patch = %+v, want hp=7 max=20 tags={fire:1}", got)
	}

	// Failed patch with unknown field must NOT mutate existing map/struct fields.
	if err := w.PatchComponent(e, "stats", json.RawMessage(`{"tags": {"ice": 2}, "bogus": true}`)); err == nil {
		t.Fatal("expected error for unknown field in PatchComponent")
	}
	got, _ = entities.Get[stats](w, e)
	if _, leaked := got.Tags["ice"]; leaked || got.Tags["fire"] != 1 {
		t.Fatalf("failed patch mutated existing map: %+v", got.Tags)
	}

	// DecodeComponent replaces from zero value.
	if err := w.DecodeComponent(e, "stats", json.RawMessage(`{"hp": 5}`)); err != nil {
		t.Fatalf("DecodeComponent: %v", err)
	}
	got, _ = entities.Get[stats](w, e)
	if got.HP != 5 || got.Max != 0 || len(got.Tags) != 0 {
		t.Fatalf("after DecodeComponent = %+v, want hp=5 max=0 empty tags", got)
	}

	// Reject null for struct, trailing data, unknown codec, dead entity, disposed/nil world.
	if err := w.DecodeComponent(e, "stats", json.RawMessage(`null`)); err == nil {
		t.Fatal("expected error decoding null into struct")
	}
	if err := w.DecodeComponent(e, "stats", json.RawMessage(`{"hp":1} {"hp":2}`)); err == nil {
		t.Fatal("expected error for trailing JSON data")
	}
	if err := w.DecodeComponent(e, "missing", json.RawMessage(`{}`)); !errors.Is(err, entities.ErrUnknownCodec) {
		t.Fatalf("unknown codec = %v, want ErrUnknownCodec", err)
	}

	// Decoding Transform2D codec marks Hierarchy2D dirty automatically.
	h := w.Hierarchy2D()
	h.SetLocal(e, entities.NewTransform2D(1, 2))
	h.Sync()
	if h.IsDirty(e) {
		t.Fatal("expected clean transform after Sync")
	}
	if err := w.PatchComponent(e, "xform", json.RawMessage(`{"x": 42}`)); err != nil {
		t.Fatalf("patch xform: %v", err)
	}
	if !h.IsDirty(e) {
		t.Fatal("expected Transform2D codec edit to mark Hierarchy2D dirty")
	}
	h.Sync()
	wt, ok := h.WorldTransform(e)
	if !ok || wt.X != 42 || wt.Y != 2 || wt.ScaleX != 1 || wt.ScaleY != 1 {
		t.Fatalf("world transform = %+v, want x=42 y=2 scale=(1,1)", wt)
	}

	// RemoveComponent removes present component and returns false when absent.
	removed, err := w.RemoveComponent(e, "stats")
	if err != nil || !removed || entities.Has[stats](w, e) {
		t.Fatalf("first RemoveComponent = (%v, %v), has=%v", removed, err, entities.Has[stats](w, e))
	}
	removed, err = w.RemoveComponent(e, "stats")
	if err != nil || removed {
		t.Fatalf("second RemoveComponent = (%v, %v), want (false, nil)", removed, err)
	}
	if _, err := w.RemoveComponent(e, "missing"); !errors.Is(err, entities.ErrUnknownCodec) {
		t.Fatalf("remove unknown codec = %v, want ErrUnknownCodec", err)
	}

	// Dead entity & disposed/nil world errors.
	w.Destroy(e)
	if err := w.DecodeComponent(e, "stats", json.RawMessage(`{"hp":1}`)); !errors.Is(err, entities.ErrDeadEntity) {
		t.Fatalf("dead entity decode = %v, want ErrDeadEntity", err)
	}
	if _, err := w.RemoveComponent(e, "stats"); !errors.Is(err, entities.ErrDeadEntity) {
		t.Fatalf("dead entity remove = %v, want ErrDeadEntity", err)
	}

	var nilW *entities.World
	if err := nilW.DecodeComponent(e, "stats", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected nil world decode error")
	}
	if _, err := nilW.RemoveComponent(e, "stats"); err == nil {
		t.Fatal("expected nil world remove error")
	}

	w.Dispose()
	if err := w.DecodeComponent(e, "stats", json.RawMessage(`{}`)); !errors.Is(err, entities.ErrWorldDisposed) {
		t.Fatalf("disposed world decode = %v, want ErrWorldDisposed", err)
	}
	if _, err := w.RemoveComponent(e, "stats"); !errors.Is(err, entities.ErrWorldDisposed) {
		t.Fatalf("disposed world remove = %v, want ErrWorldDisposed", err)
	}
}

type codecNaN struct {
	V float64 `json:"v"`
}

func (c *codecNaN) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil && s == "nan" {
		c.V = math.NaN()
		return nil
	}
	type plain codecNaN
	return json.Unmarshal(data, (*plain)(c))
}

func TestWorldPatchComponentPreservesRuntimeFieldsAndRefusesUnencodable(t *testing.T) {
	type handle struct{ id int }
	type ai struct {
		State   string         `json:"state"`
		Mods    map[string]int `json:"mods,omitempty"`
		Path    *handle        `json:"-"`
		Scratch map[string]int `json:"-"`
		cache   *handle
	}

	w := entities.NewWorld()
	if err := entities.RegisterCodec[ai](w, "ai"); err != nil {
		t.Fatal(err)
	}
	if err := entities.RegisterCodec[codecNaN](w, "nan"); err != nil {
		t.Fatal(err)
	}
	e := w.Spawn()
	path, cache := &handle{id: 1}, &handle{id: 2}
	entities.Set(w, e, ai{State: "idle", Mods: map[string]int{"a": 1}, Path: path, Scratch: map[string]int{"n": 3}, cache: cache})

	if err := w.PatchComponent(e, "ai", json.RawMessage(`{"state":"chase"}`)); err != nil {
		t.Fatalf("PatchComponent: %v", err)
	}
	got, _ := entities.Get[ai](w, e)
	if got.State != "chase" || got.Path != path || got.cache != cache || got.Scratch["n"] != 3 || got.Mods["a"] != 1 {
		t.Fatalf("patch lost runtime fields: %+v", got)
	}

	entities.Set(w, e, codecNaN{V: 1})
	if err := w.PatchComponent(e, "nan", json.RawMessage(`"nan"`)); err == nil {
		t.Fatal("PatchComponent stored an unencodable NaN value")
	}
	if err := w.DecodeComponent(e, "nan", json.RawMessage(`"nan"`)); err == nil {
		t.Fatal("DecodeComponent stored an unencodable NaN value")
	}
	if v, _ := entities.Get[codecNaN](w, e); v.V != 1 {
		t.Fatalf("refused edit changed the component: %+v", v)
	}
	if _, err := w.Snapshot(); err != nil {
		t.Fatalf("Snapshot after refused NaN edit: %v", err)
	}
}

func TestWorldQueryCodec(t *testing.T) {
	type pos struct{ X, Y float64 }
	type vel struct{ DX, DY float64 }
	type frozen struct{}
	type tag struct{ Name string }

	w := entities.NewWorld()
	for _, fn := range []func() error{
		func() error { return entities.RegisterCodec[pos](w, "pos") },
		func() error { return entities.RegisterCodec[vel](w, "vel") },
		func() error { return entities.RegisterCodec[frozen](w, "frozen") },
		func() error { return entities.RegisterCodec[tag](w, "tag") },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}

	// Empty world still validates unknown codecs in both with and without.
	if _, err := w.QueryCodec([]string{"unknown"}, nil); !errors.Is(err, entities.ErrUnknownCodec) {
		t.Fatalf("unknown with = %v, want ErrUnknownCodec", err)
	}
	if _, err := w.QueryCodec(nil, []string{"unknown"}); !errors.Is(err, entities.ErrUnknownCodec) {
		t.Fatalf("unknown without = %v, want ErrUnknownCodec", err)
	}
	if _, err := w.QueryCodec([]string{"pos"}, []string{"unknown"}); !errors.Is(err, entities.ErrUnknownCodec) {
		t.Fatalf("unknown without on empty store = %v, want ErrUnknownCodec", err)
	}

	e1 := w.Spawn()
	e2 := w.Spawn()
	e3 := w.Spawn()
	e4 := w.Spawn()
	eDead := w.Spawn()

	entities.Set(w, e1, pos{X: 1})
	entities.Set(w, e2, pos{X: 2})
	entities.Set(w, e3, pos{X: 3})
	entities.Set(w, e4, pos{X: 4})
	entities.Set(w, eDead, pos{X: 99})

	// vel store has fewer entries than pos store, so QueryCodec drives from vel in dense order.
	entities.Set(w, e3, vel{DX: 3})
	entities.Set(w, e1, vel{DX: 1})
	entities.Set(w, eDead, vel{DX: 99})

	entities.Set(w, e3, frozen{})
	entities.Set(w, e4, tag{Name: "npc"})

	// Destroy eDead before querying; destroyed entities must never appear.
	w.Destroy(eDead)

	// Single with matches dense order of pos (eDead swap-removed with e4).
	var wantPos []entities.Entity
	entities.Each1[pos](w, func(e entities.Entity, _ *pos) bool {
		wantPos = append(wantPos, e)
		return true
	})
	gotPos, err := w.QueryCodec([]string{"pos"}, nil)
	if err != nil {
		t.Fatalf("QueryCodec(pos): %v", err)
	}
	if !slices.Equal(gotPos, wantPos) {
		t.Fatalf("QueryCodec(pos) = %v, want %v", gotPos, wantPos)
	}

	// Multiple with matches Each2 deterministic dense order (driven by smallest store).
	var wantPosVel []entities.Entity
	entities.Each2[pos, vel](w, func(e entities.Entity, _ *pos, _ *vel) bool {
		wantPosVel = append(wantPosVel, e)
		return true
	})
	gotPosVel, err := w.QueryCodec([]string{"pos", "vel"}, nil)
	if err != nil {
		t.Fatalf("QueryCodec(pos, vel): %v", err)
	}
	if !slices.Equal(gotPosVel, wantPosVel) {
		t.Fatalf("QueryCodec(pos, vel) = %v, want %v", gotPosVel, wantPosVel)
	}

	// Duplicate names in with / without are deduplicated cleanly.
	gotDup, err := w.QueryCodec([]string{"pos", "vel", "pos"}, []string{"frozen", "frozen"})
	if err != nil {
		t.Fatalf("QueryCodec(dup): %v", err)
	}
	if !slices.Equal(gotDup, []entities.Entity{e1}) {
		t.Fatalf("QueryCodec(pos+vel - frozen) = %v, want [%v]", gotDup, e1)
	}

	// Overlapping with and without yields empty result (no error for valid codecs).
	gotConflict, err := w.QueryCodec([]string{"pos"}, []string{"pos"})
	if err != nil || len(gotConflict) != 0 {
		t.Fatalf("QueryCodec(pos - pos) = (%v, %v), want empty nil err", gotConflict, err)
	}

	// Empty with returns all live entities not excluded by without in ascending slot-index order.
	gotAll, err := w.QueryCodec(nil, []string{"frozen"})
	if err != nil {
		t.Fatalf("QueryCodec(nil, frozen): %v", err)
	}
	if !slices.Equal(gotAll, []entities.Entity{e1, e2, e4}) {
		t.Fatalf("QueryCodec(nil, frozen) = %v, want [%v %v %v]", gotAll, e1, e2, e4)
	}

	// Unpopulated registered store returns empty result without error.
	type unused struct{ V int }
	if err := entities.RegisterCodec[unused](w, "unused"); err != nil {
		t.Fatal(err)
	}
	gotUnused, err := w.QueryCodec([]string{"pos", "unused"}, nil)
	if err != nil || len(gotUnused) != 0 {
		t.Fatalf("QueryCodec(pos, unused) = (%v, %v), want empty nil err", gotUnused, err)
	}

	// Nil and disposed world errors.
	var nilW *entities.World
	if _, err := nilW.QueryCodec([]string{"pos"}, nil); err == nil {
		t.Fatal("expected error for nil world")
	}
	w.Dispose()
	if _, err := w.QueryCodec([]string{"pos"}, nil); !errors.Is(err, entities.ErrWorldDisposed) {
		t.Fatalf("disposed world QueryCodec = %v, want ErrWorldDisposed", err)
	}
}

func TestWorldQueryCodecSkipsDestroyingEntityDuringCascadeHook(t *testing.T) {
	type marker struct{ ID int }

	w := entities.NewWorld()
	if err := entities.RegisterCodec[marker](w, "marker"); err != nil {
		t.Fatal(err)
	}
	h := w.Hierarchy2D()
	h.SetRemovePolicy(entities.RemoveCascade)

	parent := w.Spawn()
	child := w.Spawn()
	survivor := w.Spawn()
	entities.Set(w, parent, marker{ID: 1})
	entities.Set(w, child, marker{ID: 2})
	entities.Set(w, survivor, marker{ID: 3})
	if err := h.SetParent(child, parent, false); err != nil {
		t.Fatal(err)
	}

	var duringChildDestroy []entities.Entity
	var queryErr error
	entities.OnRemove[marker](w, func(e entities.Entity, _ *marker) {
		if e == child {
			// At this moment parent is in slotDestroying while still in marker's dense slice.
			duringChildDestroy, queryErr = w.QueryCodec([]string{"marker"}, nil)
		}
	})

	w.Destroy(parent)
	if queryErr != nil {
		t.Fatalf("QueryCodec during cascade hook: %v", queryErr)
	}
	if !slices.Equal(duringChildDestroy, []entities.Entity{survivor}) {
		t.Fatalf("QueryCodec during cascade hook = %v, want [%v] (must skip slotDestroying parent)", duringChildDestroy, survivor)
	}
}
