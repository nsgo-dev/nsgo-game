package navbake3d

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestRemoveKeepsSolidsAdjacentToTheRemovedSource pins the solid range boundaries around a removed source: a solid whose exclusive end is the removed source's first triangle ends there, so the two ranges are adjacent rather than overlapping and the solid keeps its range, and a solid that starts at the removed source's end shifts down by the removed triangle count. Removing a one-triangle source between two boxes used to drop the box before it, leaving its triangles a hollow surface (#1719).
func TestRemoveKeepsSolidsAdjacentToTheRemovedSource(t *testing.T) {
	var g Geometry
	addBox := func(x float32) SourceID {
		t.Helper()
		id, err := g.AddPrimitive(sceneformat.MeshBox, math3d.TRS(math3d.Vec3{X: x}, math3d.QuatIdentity(), math3d.Vec3{X: 2, Y: 2, Z: 2}), LayerAll)
		if err != nil {
			t.Fatalf("AddPrimitive: %v", err)
		}
		return id
	}
	before := addBox(0)
	// A one-triangle source between the boxes, at triangle index 12.
	middle := g.AddTriangle(math3d.Vec3{Z: 4}, math3d.Vec3{X: 1, Z: 4}, math3d.Vec3{Z: 5}, LayerAll)
	after := addBox(4)
	if want := [][2]int{{0, 12}, {13, 25}}; !slices.Equal(g.solids, want) {
		t.Fatalf("solids with both boxes = %v, want %v", g.solids, want)
	}
	if !g.Remove(middle) {
		t.Fatal("Remove did not find the middle source")
	}
	want := [][2]int{{0, 12}, {12, 24}}
	if !slices.Equal(g.solids, want) {
		t.Fatalf("solids after removing the middle source = %v, want the box before to keep its range and the box after to shift down by one: %v", g.solids, want)
	}
	if n := g.TriangleCount(); n != 24 {
		t.Fatalf("removing the middle triangle left %d triangles, want the two boxes' 24", n)
	}
	if src := g.source(before); src == nil || src.start != 0 || src.end != 12 {
		t.Fatalf("the box before the removed source has range %+v, want [0 12)", src)
	}
	if src := g.source(after); src == nil || src.start != 12 || src.end != 24 {
		t.Fatalf("the box after the removed source has range %+v, want [12 24)", src)
	}
}
