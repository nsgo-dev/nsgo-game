package physics3d_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// slideCrate pushes a 0.5 m crate at 4 m/s along +X from x = -5 across a floor whose left half (x < 0, top at y 0.5) and right half (x > 0, 2 cm lower so the crate steps down instead of catching the seam) addFloor adds. It returns the crate's X position and X velocity after 0.5 s, while it is still on the left half, and after 4 s.
func slideCrate(t *testing.T, addFloor func(w *physics3d.World)) (midX, midVX, endX, endVX float32) {
	t.Helper()
	w := physics3d.NewWorld()
	addFloor(w)
	crate := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: -5, Y: 0.75}, 1)
	crate.LockRotation = true
	crate.Vel = physics3d.Vec3{X: 4}
	c := w.AddBody(crate)
	for range 30 {
		w.Step(time.Second / 60)
	}
	midX, midVX = c.Pos.X, c.Vel.X
	for range 210 {
		w.Step(time.Second / 60)
	}
	return midX, midVX, c.Pos.X, c.Vel.X
}

// twoPartFloor is a static compound of the two floor halves slideCrate expects, with left and right as their materials.
func twoPartFloor(left, right *physics3d.PhysicsMaterial) physics3d.Body {
	return physics3d.NewStaticBody(physics3d.CompoundShape(
		physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.25, Z: 2}}), Offset: physics3d.Vec3{X: -3, Y: 0.25}, Material: left},
		physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.24, Z: 2}}), Offset: physics3d.Vec3{X: 3, Y: 0.24}, Material: right},
	), physics3d.Vec3{})
}

// twoPartTriMesh is the two floor halves slideCrate expects as the top faces of one triangle mesh, built by NewTriMeshColliderWithMaterials with left on the first two triangles and right on the last two, and a degenerate triangle between them, with entry 0, that it drops along with that entry.
func twoPartTriMesh(left, right *physics3d.PhysicsMaterial) *physics3d.TriMeshCollider {
	verts := []physics3d.Vec3{
		{X: -6, Y: 0.5, Z: -2}, {X: -6, Y: 0.5, Z: 2}, {X: 0, Y: 0.5, Z: 2}, {X: 0, Y: 0.5, Z: -2},
		{X: 0, Y: 0.48, Z: -2}, {X: 0, Y: 0.48, Z: 2}, {X: 6, Y: 0.48, Z: 2}, {X: 6, Y: 0.48, Z: -2},
	}
	indices := []uint32{0, 1, 2, 0, 2, 3, 0, 0, 1, 4, 5, 6, 4, 6, 7}
	return physics3d.NewTriMeshColliderWithMaterials(verts, indices, []*physics3d.PhysicsMaterial{nil, left, right}, []uint16{1, 1, 0, 2, 2})
}

func TestCompoundChildMaterialFriction(t *testing.T) {
	ice := &physics3d.PhysicsMaterial{Name: "ice", Friction: 0}
	gravel := &physics3d.PhysicsMaterial{Name: "gravel", Friction: 1}

	// Without child materials both halves use the floor body's friction, so the crate stops on the left half.
	_, _, endX, endVX := slideCrate(t, func(w *physics3d.World) { w.AddBody(twoPartFloor(nil, nil)) })
	if !(endX <= -2) || !approx(endVX, 0, 0.05) {
		t.Fatalf("crate on a plain floor ends at x %v moving %v, want it stopped on the left half", endX, endVX)
	}

	// On ice the crate keeps its speed, then stops shortly after reaching the gravel.
	midX, midVX, endX, endVX := slideCrate(t, func(w *physics3d.World) { w.AddBody(twoPartFloor(ice, gravel)) })
	if !(midX <= -2) || !(midVX >= 3.9) {
		t.Fatalf("crate on ice is at x %v moving %v after 0.5 s, want it still on the ice at about 4 m/s", midX, midVX)
	}
	if !(endX >= 0.3) || !(endX <= 3) || !approx(endVX, 0, 0.05) {
		t.Fatalf("crate ends at x %v moving %v, want it stopped on the gravel near the seam", endX, endVX)
	}

	w := physics3d.NewWorld()
	floor := w.AddBody(twoPartFloor(ice, gravel))
	for _, tc := range []struct {
		x     float32
		child int
		name  string
	}{{-3, 0, "ice"}, {3, 1, "gravel"}} {
		hit, ok := w.RaycastFirst(physics3d.Vec3{X: tc.x, Y: 2}, physics3d.Vec3{X: tc.x, Y: -1})
		if !ok || hit.Body != floor || hit.ChildIndex != tc.child {
			t.Fatalf("ray at x %v hit %+v, want child %d", tc.x, hit, tc.child)
		}
		if m := hit.Material(); m == nil || m.Name != tc.name {
			t.Fatalf("ray at x %v reports material %+v, want %q", tc.x, m, tc.name)
		}
		if m := floor.ChildMaterial(hit.ChildIndex); m == nil || m.Name != tc.name {
			t.Fatalf("ChildMaterial(%d) = %+v, want %q", hit.ChildIndex, m, tc.name)
		}
	}
	if floor.ChildMaterial(-1) != nil || floor.ChildMaterial(2) != nil {
		t.Fatal("ChildMaterial reported a material for an index that names no child")
	}

	// A contact event's child index names the part touched.
	ball := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 3, Y: 0.72}, 1))
	w.Step(time.Second / 60)
	found := false
	for _, ev := range w.ContactEvents() {
		if ev.Kind != physics3d.ContactEnter || ev.IsTrigger {
			continue
		}
		part := ev.ChildIndexA
		if ev.BodyB == floor {
			part = ev.ChildIndexB
		}
		if ev.BodyA != ball && ev.BodyB != ball {
			continue
		}
		found = true
		if m := floor.ChildMaterial(part); m != gravel {
			t.Fatalf("contact on child %d resolves material %+v, want gravel", part, m)
		}
	}
	if !found {
		t.Fatal("no ContactEnter event between the ball and the floor")
	}

	// A body with no materials and one whose children carry the body's own values step identically.
	same := &physics3d.PhysicsMaterial{Friction: 0.5}
	_, _, plainX, plainVX := slideCrate(t, func(w *physics3d.World) { w.AddBody(twoPartFloor(nil, nil)) })
	_, _, sameX, sameVX := slideCrate(t, func(w *physics3d.World) { w.AddBody(twoPartFloor(same, same)) })
	if plainX != sameX || plainVX != sameVX {
		t.Fatalf("children with the body's own material end at (%v, %v), want (%v, %v) as without", sameX, sameVX, plainX, plainVX)
	}
}

func TestCompoundChildMaterialRestitutionOnFastImpact(t *testing.T) {
	// The ball covers 1 m per step, so it reaches the thin floor through the continuous sweep.
	drop := func(m *physics3d.PhysicsMaterial) float32 {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.CompoundShape(
			physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.05, Z: 2}}), Material: m},
		), physics3d.Vec3{}))
		ball := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{Y: 1}, 1)
		ball.Vel = physics3d.Vec3{Y: -60}
		b := w.AddBody(ball)
		for range 3 {
			w.Step(time.Second / 60)
		}
		return b.Vel.Y
	}
	if vy := drop(nil); !(vy <= 1) {
		t.Fatalf("ball dropped on a plain floor moves up at %v, want no bounce", vy)
	}
	if vy := drop(&physics3d.PhysicsMaterial{Friction: 0.5, Restitution: 0.9}); !(vy >= 20) {
		t.Fatalf("ball dropped on a bouncy child moves at %v, want it bouncing back up", vy)
	}
}

func TestNewTriMeshColliderWithMaterials(t *testing.T) {
	ice := &physics3d.PhysicsMaterial{Name: "ice", Friction: 0}
	gravel := &physics3d.PhysicsMaterial{Name: "gravel", Friction: 1}

	tm := twoPartTriMesh(ice, gravel)
	if len(tm.Triangles) != 4 || len(tm.TriangleMaterials) != 4 {
		t.Fatalf("trimesh has %d triangles and %d material entries, want 4 of each after dropping the degenerate one", len(tm.Triangles), len(tm.TriangleMaterials))
	}
	if got := tm.TriangleMaterials; got[0] != 1 || got[1] != 1 || got[2] != 2 || got[3] != 2 {
		t.Fatalf("TriangleMaterials = %v, want [1 1 2 2]", got)
	}

	if empty := physics3d.NewTriMeshColliderWithMaterials(nil, nil, nil, []uint16{1}); empty.TriangleMaterials != nil || empty.Materials != nil {
		t.Fatalf("empty mesh kept materials %v / %v", empty.Materials, empty.TriangleMaterials)
	}
	// Kept triangles past the end of triangleMaterials get no entry.
	verts := []physics3d.Vec3{{X: 0}, {X: 1}, {Z: 1}, {X: 1, Z: 1}}
	partial := physics3d.NewTriMeshColliderWithMaterials(verts, []uint32{0, 1, 2, 1, 3, 2}, []*physics3d.PhysicsMaterial{ice}, []uint16{0})
	if len(partial.Triangles) != 2 || len(partial.TriangleMaterials) != 1 || partial.TriangleMaterials[0] != 0 {
		t.Fatalf("partial table gave %d triangles with entries %v, want 2 triangles and [0]", len(partial.Triangles), partial.TriangleMaterials)
	}

	_, _, endX, _ := slideCrate(t, func(w *physics3d.World) { w.AddTriMesh(twoPartTriMesh(nil, nil)) })
	if !(endX <= -2) {
		t.Fatalf("crate on a plain mesh ends at x %v, want it stopped on the left half", endX)
	}
	midX, midVX, endX, endVX := slideCrate(t, func(w *physics3d.World) { w.AddTriMesh(twoPartTriMesh(ice, gravel)) })
	if !(midX <= -2) || !(midVX >= 3.9) {
		t.Fatalf("crate on icy triangles is at x %v moving %v after 0.5 s, want about 4 m/s", midX, midVX)
	}
	if !(endX >= 0.3) || !(endX <= 3) || !approx(endVX, 0, 0.05) {
		t.Fatalf("crate ends at x %v moving %v, want it stopped on the gravel triangles", endX, endVX)
	}

	w := physics3d.NewWorld()
	stored := w.AddTriMesh(twoPartTriMesh(ice, gravel))
	if hit, ok := w.RaycastFirst(physics3d.Vec3{X: -3, Y: 2}, physics3d.Vec3{X: -3, Y: -1}); !ok || hit.TriMesh != stored || hit.Material() != ice {
		t.Fatalf("ray onto the ice hit %+v, want material ice", hit)
	}
	if hit, ok := w.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 3, Y: 2}, physics3d.Quat{}, physics3d.Vec3{Y: -3}); !ok || hit.Material() != gravel {
		t.Fatalf("sphere cast onto the gravel hit %+v, want material gravel", hit)
	}
	plain := physics3d.NewWorld()
	plain.AddTriMesh(twoPartTriMesh(nil, nil))
	if hit, ok := plain.RaycastFirst(physics3d.Vec3{X: -3, Y: 2}, physics3d.Vec3{X: -3, Y: -1}); !ok || hit.Material() != nil || hit.MaterialIndex != -1 {
		t.Fatalf("ray onto a mesh with nil materials hit %+v, want no material", hit)
	}
}

func TestChildMaterialSnapshotRoundTrip(t *testing.T) {
	ice := &physics3d.PhysicsMaterial{Name: "ice", Friction: 0}
	floorSum := func(left, right *physics3d.PhysicsMaterial) uint64 {
		pw := physics3d.NewWorld()
		pw.AddBody(twoPartFloor(left, right))
		return pw.Checksum()
	}
	if floorSum(nil, nil) == floorSum(ice, ice) {
		t.Fatal("child materials did not change the world checksum")
	}

	w := physics3d.NewWorld()
	floor := w.AddBody(twoPartFloor(ice, ice))
	w.AddTriMesh(twoPartTriMesh(ice, nil))

	snap := w.Save()
	if got := snap.Bodies[0].ChildMaterialIndices; len(got) != 2 || got[0] != got[1] || got[0] < 0 {
		t.Fatalf("ChildMaterialIndices = %v, want both children on one shared entry", got)
	}
	if snap.Bodies[0].Shape.Children[0].Material != nil || floor.Shape.Children[0].Material != ice {
		t.Fatal("Save left a material pointer in the snapshot's shape or cleared the live child's")
	}
	if len(snap.Materials) != 1 {
		t.Fatalf("snapshot has %d materials, want the one shared by the children and the mesh", len(snap.Materials))
	}
	ice.Friction = 0.3
	if snap.Materials[0].Friction != 0 {
		t.Fatal("a later change to the material reached the snapshot")
	}

	// Rolling back in place restores the values into new materials, since the live one diverged.
	if err := w.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if m := floor.ChildMaterial(0); m == ice || m == nil || m.Friction != 0 || m != floor.ChildMaterial(1) || m != w.TriMeshes()[0].Materials[1] {
		t.Fatalf("in-place restore gave child material %+v, want a fresh friction-0 material shared by both children and the mesh", m)
	}
	// With matching values the caller's pointer is kept.
	ice.Friction = 0
	w2 := physics3d.NewWorld()
	floor2 := w2.AddBody(twoPartFloor(ice, ice))
	snap2 := w2.Save()
	if err := w2.Restore(snap2); err != nil {
		t.Fatal(err)
	}
	if floor2.ChildMaterial(0) != ice || floor2.ChildMaterial(1) != ice {
		t.Fatal("in-place restore replaced a material whose values still match")
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	restored := physics3d.NewWorld()
	if err := restored.Restore(decoded); err != nil {
		t.Fatal(err)
	}
	if got, want := restored.Checksum(), w.Checksum(); got != want {
		t.Fatalf("restored checksum = %#x, want %#x", got, want)
	}
	rb := restored.Bodies()[0]
	if m := rb.ChildMaterial(0); m == nil || m.Name != "ice" || m != rb.ChildMaterial(1) || m != restored.TriMeshes()[0].Materials[1] {
		t.Fatalf("restored child material = %+v, want one ice material shared by both children and the mesh", m)
	}

	for _, tc := range []struct {
		name    string
		indices []int
		want    string
	}{
		{"out of range", []int{0, 5}, "out-of-range"},
		{"below -1", []int{-2, 0}, "out-of-range"},
		{"length mismatch", []int{0}, "childMaterialIndices"},
	} {
		bad := w.Save()
		bad.Bodies[0].ChildMaterialIndices = tc.indices
		if err := physics3d.NewWorld().Restore(bad); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: Restore error = %v, want one mentioning %q", tc.name, err, tc.want)
		}
	}
}
