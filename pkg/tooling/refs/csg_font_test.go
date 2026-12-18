package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// TestSceneCSGTextFontRefScanAndMove pins that game mv follows the font a CSG text shape names, in an object and in an override.
func TestSceneCSGTextFontRefScanAndMove(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/title.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: title
        csg: {shape: text, text: NSGO, font: fonts/Title.ttf, fontSize: 1, depth: 0.25}
`)},
		"scenes/variant.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/title.scene.yaml
overrides:
  title:
    csg: {shape: text, text: OGSN, font: fonts/Title.ttf, fontSize: 1, depth: 0.25}
layers: []
`)},
		"fonts/Title.ttf": {Data: []byte("stub")},
	}
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	found := map[string]bool{}
	for _, r := range p.Refs {
		if r.Field == refs.FieldCSGFont && r.Target == "fonts/Title.ttf" {
			found[r.File] = true
		}
	}
	if !found["scenes/title.scene.yaml"] || !found["scenes/variant.scene.yaml"] {
		t.Fatalf("Scan recorded FieldCSGFont refs in %v, want both scenes: %+v", found, p.Refs)
	}

	dir := dirFS(t, fsys)
	pl := move(t, dir, "fonts/Title.ttf", "fonts/display/Title.ttf")
	if len(pl.Updated) != 2 {
		t.Fatalf("PlanMove updated = %+v, want both scenes", pl.Updated)
	}
	for _, f := range []string{"scenes/title.scene.yaml", "scenes/variant.scene.yaml"} {
		if got := read(t, dir, f); !strings.Contains(got, "font: fonts/display/Title.ttf") {
			t.Errorf("%s does not name the moved font:\n%s", f, got)
		}
	}
	clean(t, dir)
}
