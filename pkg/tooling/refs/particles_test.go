package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/tooling/refs"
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
		"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nrate: 20\n")},
		"scenes/campfire.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d:
          file: fx/sparks.particles3d.yaml
          autostart: true
`)},
		"scenes/variant.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
inherits: scenes/campfire.scene.yaml
overrides:
  sparks:
    particles3d:
      file: fx/sparks.particles3d.yaml
`)},
		"prefabs/torch.prefab.yaml": &fstest.MapFile{Data: []byte(`version: 4
id: torch
particles3d:
  file: fx/sparks.particles3d.yaml
`)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	wantFiles := map[string]bool{
		"scenes/campfire.scene.yaml": false,
		"scenes/variant.scene.yaml":  false,
		"prefabs/torch.prefab.yaml":  false,
	}
	for _, r := range proj.Refs {
		if r.Field == refs.FieldParticles3D && r.Target == "fx/sparks.particles3d.yaml" {
			if _, ok := wantFiles[r.File]; ok {
				wantFiles[r.File] = true
			}
		}
	}
	for file, seen := range wantFiles {
		if !seen {
			t.Fatalf("expected FieldParticles3D ref in %s; got %+v", file, proj.Refs)
		}
	}

	plan, err := refs.PlanMove(fsys, "fx/sparks.particles3d.yaml", "vfx/embers.particles3d.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	rewrote := map[string]bool{
		"scenes/campfire.scene.yaml": false,
		"scenes/variant.scene.yaml":  false,
		"prefabs/torch.prefab.yaml":  false,
	}
	for _, w := range plan.Writes {
		if _, ok := rewrote[w.Path]; ok && strings.Contains(string(w.Data), "file: vfx/embers.particles3d.yaml") {
			rewrote[w.Path] = true
		}
	}
	for file, ok := range rewrote {
		if !ok {
			t.Fatalf("expected PlanMove to rewrite particles3d.file in %s; writes = %+v", file, plan.Writes)
		}
	}
}
