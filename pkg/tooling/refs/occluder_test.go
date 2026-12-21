package refs_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// TestSceneOccluderModelRefsScanAndMove pins that game mv follows the model file a mesh occluder names in an object, a child, an object's override and a scene's override, and that game check reports it missing.
func TestSceneOccluderModelRefsScanAndMove(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/town.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: hall
        occluder: {mode: mesh, model: models/hall_occluder.glb}
        children:
          - id: annex
            occluder: {mode: mesh, model: models/hall_occluder.glb, node: Annex}
      - id: block
        scene: scenes/block.scene.yaml
        overrides:
          hall:
            occluder: {mode: mesh, model: models/hall_occluder.glb}
`)},
		"scenes/block.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: hall
        occluder: {mode: box}
`)},
		"scenes/night.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/town.scene.yaml
overrides:
  hall:
    occluder: {mode: mesh, model: models/hall_occluder.glb, node: Night}
layers: []
`)},
		"models/hall_occluder.glb": {Data: []byte("stub")},
	}
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	want := map[string]bool{"scenes/town.scene.yaml:6": true, "scenes/town.scene.yaml:9": true, "scenes/town.scene.yaml:14": true, "scenes/night.scene.yaml:5": true}
	for _, r := range p.Refs {
		if r.Field == refs.FieldOccluderModel {
			delete(want, r.File+":"+strconv.Itoa(r.Line))
		}
	}
	if len(want) != 0 {
		t.Fatalf("Scan missed occluder models at %v; refs: %+v", want, p.Refs)
	}

	missing := fstest.MapFS{}
	for k, v := range fsys {
		if k != "models/hall_occluder.glb" {
			missing[k] = v
		}
	}
	mp, err := refs.Scan(missing)
	if err != nil {
		t.Fatalf("Scan without the model: %v", err)
	}
	var found bool
	for _, pr := range mp.Check() {
		if pr.File == "scenes/town.scene.yaml" && pr.Line == 6 && strings.Contains(pr.Message, `occluder model "models/hall_occluder.glb": not found`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("Check does not report the missing occluder model: %v", mp.Check())
	}

	dir := dirFS(t, fsys)
	move(t, dir, "models/hall_occluder.glb", "models/proxies/hall.glb")
	for f, n := range map[string]int{"scenes/town.scene.yaml": 3, "scenes/night.scene.yaml": 1} {
		if got := read(t, dir, f); strings.Count(got, "models/proxies/hall.glb") != n {
			t.Errorf("%s names the moved occluder model %d times, want %d:\n%s", f, strings.Count(got, "models/proxies/hall.glb"), n, got)
		}
	}
	clean(t, dir)
}
