package health_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/examples/fieldmedic/health"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestReadFillsDefaultsAndClampsToMax(t *testing.T) {
	cases := []struct {
		name string
		comp any
		want health.Stats
	}{
		{"unset", map[string]any{}, health.Stats{HP: health.DefaultHP, Max: health.DefaultMax}},
		{"empty", nil, health.Stats{HP: health.DefaultHP, Max: health.DefaultMax}},
		{"hp only", map[string]any{"hp": 4}, health.Stats{HP: 4, Max: health.DefaultMax}},
		{"both", map[string]any{"hp": 3, "max": 12}, health.Stats{HP: 3, Max: 12}},
		{"above max", map[string]any{"hp": 20, "max": 12}, health.Stats{HP: 12, Max: 12}},
	}
	for _, c := range cases {
		o := &sceneformat.ObjectDoc{ID: "p", Components: map[string]any{health.Name: c.comp}}
		got, ok, err := health.Read(o)
		if err != nil || !ok || got != c.want {
			t.Errorf("%s: Read = %+v, %v, %v; want %+v, true, nil", c.name, got, ok, err, c.want)
		}
	}
}

func TestReadReportsObjectsWithoutHealthAndBadComponents(t *testing.T) {
	if _, ok, err := health.Read(&sceneformat.ObjectDoc{ID: "rock"}); ok || err != nil {
		t.Fatalf("Read of an object without health = %v, %v; want false, nil", ok, err)
	}
	for name, comp := range map[string]any{
		"not a mapping": 3,
		"unknown field": map[string]any{"armor": 2},
		"out of range":  map[string]any{"hp": -1},
		"wrong kind":    map[string]any{"max": "lots"},
	} {
		_, ok, err := health.Read(&sceneformat.ObjectDoc{ID: "p", Components: map[string]any{health.Name: comp}})
		if !ok || err == nil || !strings.Contains(err.Error(), `"p"`) {
			t.Errorf("%s: Read = %v, %v; want true and an error naming the object", name, ok, err)
		}
	}
}

func TestComponentsChecksScenesOnLoad(t *testing.T) {
	_, err := sceneformat.ParseWith([]byte("version: 1\nlayers:\n  - name: ward\n    objects:\n      - id: p\n        components:\n          health:\n            hpp: 3\n"), sceneformat.ParseOptions{File: "ward.yaml", Components: health.Components()})
	if err == nil || !strings.Contains(err.Error(), "hpp") || !strings.Contains(err.Error(), "ward.yaml") {
		t.Fatalf("a misspelled field loaded: %v", err)
	}
}

func TestObjectsListsTopLevelPatientsInDocumentOrder(t *testing.T) {
	doc := &sceneformat.SceneDoc{Layers: []sceneformat.LayerDoc{
		{Name: "a", Objects: []sceneformat.ObjectDoc{
			{ID: "bed", Children: []sceneformat.ObjectDoc{{ID: "child", Components: map[string]any{health.Name: map[string]any{}}}}},
			{ID: "ada", Components: map[string]any{health.Name: map[string]any{}}},
		}},
		{Name: "b", Objects: []sceneformat.ObjectDoc{{ID: "bram", Components: map[string]any{health.Name: map[string]any{}}}}},
	}}
	if got, want := health.Objects(doc), []string{"ada", "bram"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Objects = %v, want %v", got, want)
	}
	if got := health.Objects(nil); got != nil {
		t.Fatalf("Objects(nil) = %v", got)
	}
}

func TestSpawnAttachesStatsToWorld(t *testing.T) {
	reg := health.Components()
	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: patients
    objects:
      - id: defaults
        components:
          health: {}
      - id: clamped
        components:
          health:
            hp: 20
            max: 12
      - id: rock
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntitiesWith(doc, w, sceneformat.SpawnOptions{Components: reg})
	if err != nil {
		t.Fatalf("SpawnEntitiesWith: %v", err)
	}
	if s, ok := entities.Get[health.Stats](w, spawned["defaults"]); !ok || *s != (health.Stats{HP: health.DefaultHP, Max: health.DefaultMax}) {
		t.Fatalf("defaults stats = %+v, %v", s, ok)
	}
	if s, ok := entities.Get[health.Stats](w, spawned["clamped"]); !ok || *s != (health.Stats{HP: 12, Max: 12}) {
		t.Fatalf("clamped stats = %+v, %v", s, ok)
	}
	if entities.Has[health.Stats](w, spawned["rock"]) {
		t.Fatal("rock unexpectedly got a health.Stats component")
	}
}

func TestPluginInstallsComponentAndCodec(t *testing.T) {
	host := &gameplugin.Host{
		Components: sceneformat.NewComponentRegistry(),
	}
	if err := gameplugin.Install(host, health.Plugin()); err != nil {
		t.Fatalf("gameplugin.Install: %v", err)
	}
	if !host.Has(health.Name) {
		t.Fatal("host missing health plugin")
	}
	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: patients
    objects:
      - id: ada
        components:
          health:
            hp: 7
            max: 10
`), sceneformat.ParseOptions{Components: host.Components})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	w1 := entities.NewWorld()
	if err := host.OnWorld(w1); err != nil {
		t.Fatalf("OnWorld(w1): %v", err)
	}
	spawned, err := sceneformat.SpawnEntitiesWith(doc, w1, sceneformat.SpawnOptions{Components: host.Components})
	if err != nil {
		t.Fatalf("SpawnEntitiesWith: %v", err)
	}
	snap, err := w1.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	w2 := entities.NewWorld()
	if err := host.OnWorld(w2); err != nil {
		t.Fatalf("OnWorld(w2): %v", err)
	}
	if err := w2.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, ok := entities.Get[health.Stats](w2, spawned["ada"])
	if !ok || *got != (health.Stats{HP: 7, Max: 10}) {
		t.Fatalf("restored stats = %+v, %v", got, ok)
	}
}
