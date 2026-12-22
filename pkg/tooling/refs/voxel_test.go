package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanMoveVoxelWorldMaterials(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/hill.voxel.yaml": {Data: []byte(`version: 1
chunkSize: 4
materials:
  - id: 0
    path: hill.materials/0.material.yaml
  - id: 1
    path: ../shared/glass.material.yaml
palette:
  - id: 1
    name: stone
`)},
		"levels/hill.materials/0.material.yaml": {Data: []byte("type: material\nversion: 1\n")},
		"shared/glass.material.yaml":            {Data: []byte("type: material\nversion: 1\n")},
	}
	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]int{"levels/hill.materials/0.material.yaml": 5, "shared/glass.material.yaml": 7}
	for _, r := range proj.Refs {
		if r.File != "levels/hill.voxel.yaml" {
			continue
		}
		if r.Field != refs.FieldVoxelMaterial || !r.FromFile || want[r.Target] != r.Line {
			t.Errorf("unexpected ref %+v", r)
		}
		delete(want, r.Target)
	}
	if len(want) > 0 {
		t.Fatalf("missing voxel material refs to %v in %+v", want, proj.Refs)
	}
	kind := refs.FileKind("")
	for _, f := range proj.Files {
		if f.Path == "levels/hill.voxel.yaml" {
			kind = f.Kind
		}
	}
	if kind != refs.KindVoxel {
		t.Fatalf("world file kind = %q, want %q", kind, refs.KindVoxel)
	}

	// Moving a material rewrites the world's path relative to the world file.
	plan, err := refs.PlanMove(fsys, "shared/glass.material.yaml", "levels/hill.materials/1.material.yaml")
	if err != nil {
		t.Fatalf("PlanMove material: %v", err)
	}
	if !planWrites(plan, "levels/hill.voxel.yaml", "path: hill.materials/1.material.yaml") {
		t.Fatalf("PlanMove did not rewrite the world's material path: %+v", plan.Writes)
	}

	// Moving the world keeps its relative paths pointing at the same files.
	plan, err = refs.PlanMove(fsys, "levels/hill.voxel.yaml", "worlds/hill.voxel.yaml")
	if err != nil {
		t.Fatalf("PlanMove world: %v", err)
	}
	if !planWrites(plan, "worlds/hill.voxel.yaml", "path: ../levels/hill.materials/0.material.yaml") || !planWrites(plan, "worlds/hill.voxel.yaml", "path: ../shared/glass.material.yaml") {
		t.Fatalf("PlanMove did not rewrite the moved world's material paths: %+v", plan.Writes)
	}
}

// planWrites reports whether plan writes a file at p whose contents hold text.
func planWrites(plan *refs.Plan, p, text string) bool {
	for _, w := range plan.Writes {
		if w.Path == p && strings.Contains(string(w.Data), text) {
			return true
		}
	}
	return false
}
