package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func subLevelTestRegistry(t *testing.T) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "lever",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
		},
		Events: []sceneformat.Event{{Name: "pulled"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name:     "door",
		Handlers: []sceneformat.Handler{{Name: "open"}},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestCheckSubLevelsCrossReferencesValidAndErrors(t *testing.T) {
	reg := subLevelTestRegistry(t)

	t.Run("valid_composed_sublevels", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: SubLevels\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")},
			"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: geo
    file: levels/geo.scene.yaml
  - name: gameplay
    file: levels/gameplay.layer.yaml
layers:
  - name: main
    objects:
      - id: player
connections:
  - from: lever
    event: pulled
    to: door
    handler: open
`)},
			"levels/geo.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: door
        components:
          door: {}
`)},
			"levels/gameplay.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: lever
        components:
          lever:
            target: door
`)},
		}
		report, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
		if err != nil {
			t.Fatalf("CheckWith: %v", err)
		}
		if len(report.Problems) != 0 {
			t.Fatalf("unexpected problems: %v", report.Problems)
		}
	})

	t.Run("broken_cross_sublevel_object_field_ref", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: SubLevels\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")},
			"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: gameplay
    file: levels/gameplay.layer.yaml
`)},
			"levels/gameplay.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: lever
        components:
          lever:
            target: missing_door
`)},
		}
		report, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
		if err != nil {
			t.Fatalf("CheckWith: %v", err)
		}
		found := false
		for _, p := range report.Problems {
			if p.File == "levels/gameplay.layer.yaml" && strings.Contains(p.Message, "missing_door") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected broken cross-sublevel FieldObject ref problem on gameplay.layer.yaml, got %v", report.Problems)
		}
	})

	t.Run("broken_cross_sublevel_connection", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: SubLevels\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")},
			"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: gameplay
    file: levels/gameplay.layer.yaml
connections:
  - from: lever
    event: pulled
    to: missing_door
    handler: open
`)},
			"levels/gameplay.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: lever
        components:
          lever: {}
`)},
		}
		report, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
		if err != nil {
			t.Fatalf("CheckWith: %v", err)
		}
		found := false
		for _, p := range report.Problems {
			if p.File == "levels/root.scene.yaml" && strings.Contains(p.Message, "missing_door") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected broken cross-sublevel connection problem, got %v", report.Problems)
		}
	})

	t.Run("duplicate_id_across_sublevels", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: SubLevels\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")},
			"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: a
    file: levels/a.layer.yaml
  - name: b
    file: levels/b.layer.yaml
`)},
			"levels/a.layer.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: shared_id\n")},
			"levels/b.layer.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: shared_id\n")},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		found := false
		for _, p := range report.Problems {
			if p.File == "levels/root.scene.yaml" && strings.Contains(p.Message, "duplicate object id") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected duplicate object id problem, got %v", report.Problems)
		}
	})

	t.Run("cross_sublevel_cycle", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: SubLevels\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")},
			"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: a
    file: levels/a.layer.yaml
`)},
			"levels/a.layer.yaml": {Data: []byte("version: 4\ndataLayers:\n  - name: b\n    file: levels/b.layer.yaml\n")},
			"levels/b.layer.yaml": {Data: []byte("version: 4\ndataLayers:\n  - name: a\n    file: levels/a.layer.yaml\n")},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		found := false
		for _, p := range report.Problems {
			if strings.Contains(p.Message, "cycle") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected cycle problem, got %v", report.Problems)
		}
	})
}
