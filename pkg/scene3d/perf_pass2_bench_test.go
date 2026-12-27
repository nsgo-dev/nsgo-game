package scene3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func BenchmarkPass2_SceneBuildAndSetLocal_1000(b *testing.B) {
	box := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(30))
	scale := math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sc := scene3d.NewScene()
		for g := range 20 {
			grp := scene3d.NewNode("group")
			_ = sc.Add(grp)
			grp.SetPosition(math3d.Vec3{X: float32(g) * 10, Y: 0, Z: 0})
			grp.SetRotation(rot)
			grp.SetScale(scale)
			for c := range 50 {
				ch := scene3d.NewNode("child")
				_ = grp.AddChild(ch)
				ch.SetPosition(math3d.Vec3{X: float32(c), Y: 1, Z: float32(g)})
				ch.SetRotation(rot)
				ch.SetScale(math3d.Vec3One())
				ch.SetLocalBounds(box)
			}
		}
		sc.UpdateTransforms()
	}
}

func BenchmarkPass2_SetLocalRepeatedDirtyParent(b *testing.B) {
	sc := scene3d.NewScene()
	parent := scene3d.NewNode("parent")
	_ = sc.Add(parent)
	box := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	for range 100 {
		ch := scene3d.NewNode("child")
		ch.SetLocalBounds(box)
		_ = parent.AddChild(ch)
	}
	sc.UpdateTransforms()
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.25)
	scale := math3d.Vec3{X: 1.1, Y: 1.1, Z: 1.1}
	var x float32
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		x += 0.01
		// Common pattern: Position, Rotation, Scale set sequentially before UpdateTransforms.
		parent.SetPosition(math3d.Vec3{X: x, Y: 0, Z: 0})
		parent.SetRotation(rot)
		parent.SetScale(scale)
		sc.UpdateTransforms()
	}
}

func BenchmarkPass2_HierarchyWorldMatrix_Deep64(b *testing.B) {
	root := scene3d.NewNode("root")
	cur := root
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.05)
	for range 63 {
		next := scene3d.NewNode("joint")
		next.Local = math3d.Transform{Pos: math3d.Vec3{Y: 0.1}, Rot: rot, Scale: math3d.Vec3One()}
		_ = cur.AddChild(next)
		cur = next
	}
	leaf := cur
	var x float32
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		x += 0.001
		root.SetPosition(math3d.Vec3{X: x})
		_ = leaf.WorldMatrix()
	}
}

func BenchmarkPass2_SceneRaycastFirst_1kNodes(b *testing.B) {
	sc := scene3d.NewScene()
	tris := []math3d.Vec3{
		{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0},
		{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0}, {X: -0.5, Y: 0.5, Z: 0},
		{X: -0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: 0.5, Z: 0.5},
		{X: -0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: 0.5, Z: 0.5}, {X: -0.5, Y: 0.5, Z: 0.5},
		{X: -0.5, Y: 0, Z: -0.5}, {X: 0.5, Y: 0, Z: -0.5}, {X: 0.5, Y: 0, Z: 0.5},
		{X: -0.5, Y: 0, Z: -0.5}, {X: 0.5, Y: 0, Z: 0.5}, {X: -0.5, Y: 0, Z: 0.5},
		{X: 0, Y: -0.5, Z: -0.5}, {X: 0, Y: 0.5, Z: -0.5}, {X: 0, Y: 0.5, Z: 0.5},
		{X: 0, Y: -0.5, Z: -0.5}, {X: 0, Y: 0.5, Z: 0.5}, {X: 0, Y: -0.5, Z: 0.5},
		{X: -0.3, Y: -0.3, Z: 0.2}, {X: 0.3, Y: -0.3, Z: 0.2}, {X: 0.3, Y: 0.3, Z: 0.2},
		{X: -0.3, Y: -0.3, Z: 0.2}, {X: 0.3, Y: 0.3, Z: 0.2}, {X: -0.3, Y: 0.3, Z: 0.2},
	}
	for i := range 1000 {
		n := scene3d.NewNode("mesh")
		n.SetPosition(math3d.Vec3{X: float32(i%10) * 3, Y: float32((i/10)%10) * 3, Z: float32(i/100) * 3})
		n.SetCollider(&scene3d.MeshCollider{Triangles: tris})
		n.FitBoundsToCollider()
		_ = sc.Add(n)
	}
	sc.RebuildBVH()
	rays := make([]math3d.Ray, 16)
	for i := range rays {
		rays[i] = math3d.Ray{
			Origin: math3d.Vec3{X: float32(i%10) * 3, Y: float32((i/2)%10) * 3, Z: -5},
			Dir:    math3d.Vec3{X: 0.02, Y: -0.01, Z: 1}.Norm(),
		}
	}
	// Warm lazy triangle BVHs.
	for _, r := range rays {
		_, _ = sc.RaycastFirst(r, scene3d.LayerAll)
	}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_, _ = sc.RaycastFirst(rays[i&15], scene3d.LayerAll)
		i++
	}
}
