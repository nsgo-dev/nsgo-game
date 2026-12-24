package gltf_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestDrawableTriangles(t *testing.T) {
	// One right triangle facing +Y as a triangle list, the same quad as a two-triangle strip, and a point primitive.
	mesh := gltf.Mesh{Primitives: []gltf.Primitive{
		{Mode: gltf.ModeTriangles, Positions: []math3d.Vec3{{}, {Z: 1}, {X: 1}}},
		{Mode: gltf.ModeTriangleStrip, Positions: []math3d.Vec3{{}, {Z: 1}, {X: 1}, {X: 1, Z: 1}}, Indices: []uint32{0, 1, 2, 3}},
		{Mode: gltf.ModePoints, Positions: []math3d.Vec3{{Y: 9}}},
	}}
	node := func(world math3d.Mat4) gltf.Node {
		return gltf.Node{Parent: -1, Mesh: 0, Skin: -1, Camera: -1, Light: -1, WorldMatrix: world}
	}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Meshes: []gltf.Mesh{mesh},
		Nodes: []gltf.Node{
			node(math3d.Translate(math3d.Vec3{Y: 5})),
			node(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})),
			node(math3d.Translate(math3d.Vec3{Y: 100})), // outside the default scene
		},
	}

	positions, indices := doc.DrawableTriangles()
	if len(indices) != 2*3*3 {
		t.Fatalf("got %d indices, want 18 (three triangles from each of two nodes)", len(indices))
	}
	if len(positions) != 2*(3+4) {
		t.Fatalf("got %d positions, want 14", len(positions))
	}
	for i := 0; i < len(indices); i += 3 {
		a, b, c := positions[indices[i]], positions[indices[i+1]], positions[indices[i+2]]
		if n := b.Sub(a).Cross(c.Sub(a)); !(n.Y > 0) {
			t.Errorf("triangle %d (%v, %v, %v) faces %v, want +Y", i/3, a, b, c, n)
		}
		wantY := float32(5)
		if i >= 9 {
			wantY = 0
		}
		for _, p := range []math3d.Vec3{a, b, c} {
			if p.Y != wantY {
				t.Errorf("triangle %d vertex %v, want y = %v", i/3, p, wantY)
			}
		}
	}
	for _, p := range positions[7:] {
		if !(p.X <= 0) {
			t.Errorf("mirrored node vertex %v, want x <= 0", p)
		}
	}

	if p, idx := (&gltf.Document{}).DrawableTriangles(); p != nil || idx != nil {
		t.Fatalf("empty document = (%v, %v), want nil slices", p, idx)
	}
}
