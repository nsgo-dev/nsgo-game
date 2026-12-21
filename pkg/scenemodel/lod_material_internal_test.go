package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestSkinnedDrawableLeavesOutUnboundFewerPartLevel(t *testing.T) {
	// #4076: a level with fewer parts hides the base parts beyond them only when it is a level of the drawable; a rigid level a skinned drawable cannot follow is left out for every part, as before.
	tri := render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Indices: []uint32{0, 1, 2}}
	skin := func() *PartSkin {
		return &PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}
	}
	base := func() []Part {
		return []Part{{Mesh: tri, MeshID: 0, MaterialID: 0, Skin: skin()}, {Mesh: tri, MeshID: 1, MaterialID: 1, Skin: skin()}}
	}
	ratios, dists := []float32{0.25, 0}, []float32{0, 0}

	parts := base()
	attachPartLODs(parts, [][]Part{{{Mesh: tri, MeshID: 2, MaterialID: 2}}}, ratios, dists)
	for pi := range parts {
		if n := len(parts[pi].LODs); n != 0 {
			t.Errorf("unbound rigid level: part %d has %d levels, want none", pi, n)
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
}
