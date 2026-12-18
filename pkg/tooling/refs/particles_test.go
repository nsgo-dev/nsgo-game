package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestSceneParticlesRefScannedAndRewrittenOnMove(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/fire.particles.yaml": &fstest.MapFile{Data: []byte("version: 1\nrate: 20\n")},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: torch
        particles:
          file: fx/fire.particles.yaml
          atlas: fx
`)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	found := false
	for _, r := range proj.Refs {
		if r.File == "scenes/level.scene.yaml" && r.Field == refs.FieldParticles && r.Target == "fx/fire.particles.yaml" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected FieldParticles ref to fx/fire.particles.yaml; got %+v", proj.Refs)
	}

	plan, err := refs.PlanMove(fsys, "fx/fire.particles.yaml", "vfx/torch.particles.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	rewrote := false
	for _, w := range plan.Writes {
		if w.Path == "scenes/level.scene.yaml" && strings.Contains(string(w.Data), "file: vfx/torch.particles.yaml") {
			rewrote = true
		}
	}
	if !rewrote {
		t.Fatalf("expected PlanMove to rewrite particles.file in scene; writes = %+v", plan.Writes)
	}
}

func TestSceneParticles3DRefScannedAndRewrittenOnMove(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\n")},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: fx
    objects:
      - id: smoke
        particles3d:
          file: fx/smoke.particles3d.yaml
`)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	found := false
	for _, r := range proj.Refs {
		if r.File == "scenes/level.scene.yaml" && r.Field == refs.FieldParticles3D && r.Target == "fx/smoke.particles3d.yaml" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected FieldParticles3D ref; got %+v", proj.Refs)
	}

	plan, err := refs.PlanMove(fsys, "fx/smoke.particles3d.yaml", "vfx/smoke.particles3d.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	for _, w := range plan.Writes {
		if w.Path == "scenes/level.scene.yaml" && strings.Contains(string(w.Data), "file: vfx/smoke.particles3d.yaml") {
			return
		}
	}
	t.Fatalf("expected PlanMove to rewrite particles3d.file; writes = %+v", plan.Writes)
}

// TestParticles3DRefsInPrefabsOverridesAndChildren covers every place a particles3d.file can sit besides a top-level scene object: a prefab, a scene-level override, an object's override, and a nested child.
func TestParticles3DRefsInPrefabsOverridesAndChildren(t *testing.T) {
	const target = "fx/smoke.particles3d.yaml"
	files := map[string]struct {
		data string
		line int
	}{
		"prefabs/torch.prefab.yaml": {"version: 1\nparticles3d:\n  file: fx/smoke.particles3d.yaml\n", 3},
		"scenes/scene-override.scene.yaml": {`version: 4
overrides:
  smoke:
    particles3d:
      file: fx/smoke.particles3d.yaml
`, 5},
		"scenes/object-override.scene.yaml": {`version: 4
layers:
  - name: fx
    objects:
      - id: inst
        scene: scenes/base.scene.yaml
        overrides:
          smoke:
            particles3d:
              file: fx/smoke.particles3d.yaml
`, 10},
		"scenes/child.scene.yaml": {`version: 4
layers:
  - name: fx
    objects:
      - id: root
        children:
          - id: smoke
            particles3d:
              file: fx/smoke.particles3d.yaml
`, 9},
	}
	fsys := fstest.MapFS{
		target:                   &fstest.MapFile{Data: []byte("version: 1\n")},
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte("version: 4\nlayers:\n  - name: fx\n    objects:\n      - id: smoke\n")},
	}
	for name, f := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(f.data)}
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for name, f := range files {
		found := false
		for _, r := range proj.Refs {
			if r.File == name && r.Field == refs.FieldParticles3D && r.Target == target && r.Line == f.line {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no FieldParticles3D ref to %s at line %d; refs = %+v", name, target, f.line, proj.Refs)
		}
	}

	const moved = "vfx/smoke.particles3d.yaml"
	plan, err := refs.PlanMove(fsys, target, moved)
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	written := map[string]string{}
	for _, w := range plan.Writes {
		written[w.Path] = string(w.Data)
	}
	for name := range files {
		data, ok := written[name]
		if !ok || strings.Contains(data, "file: "+target) || !strings.Contains(data, "file: "+moved) {
			t.Errorf("%s not rewritten by PlanMove:\n%s", name, data)
		}
	}
}
