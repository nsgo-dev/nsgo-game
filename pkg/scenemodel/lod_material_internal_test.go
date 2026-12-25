package scenemodel

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestSkinnedDrawableLeavesOutUnboundFewerPartLevel(t *testing.T) {
	// #4076: a level with fewer parts hides the base parts beyond them only when it is a level of the drawable; a level whose joint influences could not be bound to its skin is left out for every part.
	tri := render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Indices: []uint32{0, 1, 2}}
	skin := func() *PartSkin {
		return &PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}
	}
	base := func() []Part {
		return []Part{{Mesh: tri, MeshID: 0, MaterialID: 0, Skin: skin()}, {Mesh: tri, MeshID: 1, MaterialID: 1, Skin: skin()}}
	}
	ratios, dists := []float32{0.25, 0}, []float32{0, 0}

	parts := base()
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 2, MaterialID: 2, skinUnbound: true}}}, ratios, dists)
	for pi := range parts {
		if n := len(parts[pi].LODs); n != 0 {
			t.Errorf("unbound level: part %d has %d levels, want none", pi, n)
		}
	}

	parts = base()
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 2, MaterialID: 2, Skin: skin()}}}, ratios, dists)
	if len(parts[0].LODs) != 2 || parts[0].LODs[1].hidden() || parts[0].LODs[1].Material == nil || parts[0].LODs[1].MaterialID != 2 {
		t.Fatalf("bound level: part 0 levels = %+v, want level 1 drawn with material 2", parts[0].LODs)
	}
	if len(parts[1].LODs) != 2 || !parts[1].LODs[1].hidden() {
		t.Fatalf("bound level: part 1 levels = %+v, want level 1 hidden", parts[1].LODs)
	}

	// #5159: a rigid level, one card for both parts, is a level of the drawable too, drawn as an item of its own.
	parts = base()
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 2, MaterialID: 0}}}, ratios, dists)
	if len(parts[0].LODs) != 2 || !parts[0].rigidLOD(1) || parts[0].drawsLOD(1) || parts[0].LODs[1].Material == nil {
		t.Fatalf("rigid level: part 0 levels = %+v, want level 1 rigid with its material", parts[0].LODs)
	}
	if len(parts[1].LODs) != 2 || !parts[1].LODs[1].hidden() || parts[1].rigidLOD(1) {
		t.Fatalf("rigid level: part 1 levels = %+v, want level 1 hidden", parts[1].LODs)
	}
}

func TestSkinnedDrawableKeepsExtraLevelParts(t *testing.T) {
	// #5097: the parts of a bound level beyond the base's keep their skin; an unbound level adds none.
	tri := render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Indices: []uint32{0, 1, 2}}
	skin := func() *PartSkin {
		return &PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}
	}
	ratios, dists := []float32{0.25, 0}, []float32{0, 0}

	parts := []Part{{Mesh: tri, Skin: skin()}}
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 1, Skin: skin()}, {Mesh: tri, MeshID: 2, Skin: skin()}}}, ratios, dists)
	if len(parts[0].LODs) != 2 || len(parts[0].LODs[1].Extra) != 1 {
		t.Fatalf("levels = %+v, want level 1 with one extra part", parts[0].LODs)
	}
	ex := &parts[0].LODs[1].Extra[0]
	if ex.MeshID != 2 || ex.Material == nil || ex.Skin == nil || len(ex.Skin.Joints) != 3 {
		t.Fatalf("extra part = %+v, want mesh 2 with a material and its skin", ex)
	}
	rec := lodItemPart(&parts[0], 1, 1)
	if rec.MeshID != 2 || rec.LODs[1].MeshID != 2 || rec.LODs[0].MeshID != 0 || parts[0].LODs[1].MeshID != 1 {
		t.Fatalf("record = %+v, want the extra part standing for level 1 of a chain of its own", rec)
	}

	parts = []Part{{Mesh: tri, Skin: skin()}}
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 1, skinUnbound: true}, {Mesh: tri, MeshID: 2, skinUnbound: true}}}, ratios, dists)
	if len(parts[0].LODs) != 0 {
		t.Fatalf("unbound level: %d levels, want none", len(parts[0].LODs))
	}
}

func TestLevelPoseIgnoresUnlistedJoints(t *testing.T) {
	// #5098: a level is skinned again only when the pose of a joint it lists changes.
	pose := func(x0, x1 float32) []math3d.Mat4 {
		joints := []math3d.Mat4{math3d.Translate(math3d.Vec3{X: x0}), math3d.Translate(math3d.Vec3{X: x1})}
		keepListedJoints(joints, []int{1})
		return joints
	}
	if !slices.Equal(pose(1, 2), pose(5, 2)) {
		t.Error("moving a joint the level does not list changes its pose")
	}
	if slices.Equal(pose(1, 2), pose(1, 3)) {
		t.Error("moving a joint the level lists does not change its pose")
	}
}
