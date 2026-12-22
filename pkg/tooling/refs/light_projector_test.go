package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestIsAssetPathIncludesIES(t *testing.T) {
	for _, p := range []string{"lights/downlight.ies", "LIGHTS/LAMP.IES"} {
		if !refs.IsAssetPath(p) {
			t.Errorf("IsAssetPath(%q) = false, want true", p)
		}
	}
}

func TestScanAndMoveLightProjectorRefs(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 2\nname: ProjectorRefs\nid: dev.example.proj\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
		"scenes/base.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: spot_lamp
        light:
          kind: spot
          projector: lights/gobo.png
      - id: point_lamp
        light:
          kind: point
          projector: lights/downlight.ies
`)},
		"scenes/variant.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/base.scene.yaml
overrides:
  point_lamp:
    light:
      kind: point
      projector: lights/override_cube.png
layers:
  - name: world
    objects:
      - id: inst
        scene: scenes/base.scene.yaml
        overrides:
          spot_lamp:
            light:
              kind: spot
              projector: lights/inst_gobo.png
`)},
		"prefabs/lantern.prefab.yaml": {Data: []byte(`version: 4
light:
  kind: point
  projector: lights/lantern.ies
`)},
		"lights/gobo.png":          {Data: []byte("stub")},
		"lights/downlight.ies":     {Data: []byte("stub")},
		"lights/override_cube.png": {Data: []byte("stub")},
		"lights/inst_gobo.png":     {Data: []byte("stub")},
		"lights/lantern.ies":       {Data: []byte("stub")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]bool{
		"lights/gobo.png":          true,
		"lights/downlight.ies":     true,
		"lights/override_cube.png": true,
		"lights/inst_gobo.png":     true,
		"lights/lantern.ies":       true,
	}
	for _, r := range proj.Refs {
		if r.Field == refs.FieldLightProjector {
			delete(want, r.Target)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing FieldLightProjector refs: %v (got %+v)", want, proj.Refs)
	}
	if probs := proj.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}

	plan, err := refs.PlanMove(fsys, "lights/downlight.ies", "lights/ies/downlight.ies")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	rewrote := false
	for _, w := range plan.Writes {
		if w.Path == "scenes/base.scene.yaml" && strings.Contains(string(w.Data), "lights/ies/downlight.ies") {
			rewrote = true
		}
	}
	if !rewrote {
		t.Fatalf("PlanMove did not rewrite lights/downlight.ies in scenes/base.scene.yaml: %+v", plan.Writes)
	}
}
