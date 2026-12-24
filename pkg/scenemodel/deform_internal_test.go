package scenemodel

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func deformed(t *testing.T, mesh render3d.Mesh, docs ...sceneformat.DeformDoc) render3d.Mesh {
	t.Helper()
	for _, d := range docs {
		df, ok := newMeshDeform(d, mesh.Bounds())
		if !ok {
			continue
		}
		mesh = df.apply(mesh)
	}
	if err := mesh.Validate(); err != nil {
		t.Fatalf("deformed mesh: %v", err)
	}
	return mesh
}

func near(a, b, tol float32) bool { return float32(math.Abs(float64(a-b))) <= tol }

// rotateY turns p about +Y by deg degrees counter-clockwise, as a twist about axis y does.
func rotateY(p math3d.Vec3, deg float64) math3d.Vec3 {
	s, c := math.Sincos(deg * math.Pi / 180)
	z, x := float64(p.Z), float64(p.X)
	return math3d.Vec3{X: float32(z*s + x*c), Y: p.Y, Z: float32(z*c - x*s)}
}

// checkNormals fails unless every normal of m is unit length and faces the same way as each triangle that uses it, within tol of the triangle's own normal (as the cosine of the angle between them).
func checkNormals(t *testing.T, m render3d.Mesh, minCos float32) {
	t.Helper()
	for i, n := range m.Normals {
		if l := n.Len(); !near(l, 1, 1e-3) {
			t.Fatalf("normal %d length %v, want 1", i, l)
		}
	}
	for k := 0; k+2 < len(m.Indices); k += 3 {
		a, b, c := m.Positions[m.Indices[k]], m.Positions[m.Indices[k+1]], m.Positions[m.Indices[k+2]]
		face := b.Sub(a).Cross(c.Sub(a))
		if face.Len() < 1e-6 {
			continue
		}
		face = face.Norm()
		for _, vi := range m.Indices[k : k+3] {
			if d := face.Dot(m.Normals[vi]); !(d >= minCos) {
				t.Fatalf("triangle %d vertex %d normal %v is %v from its face normal %v", k/3, vi, m.Normals[vi], d, face)
			}
		}
	}
}

// checkTwistNormals fails unless every side-face normal of a unit box twisted 90 degrees about Y is unit length and matches the normal of the analytically twisted surface: the cross product of the surface's partial derivatives along the face's two directions.
func checkTwistNormals(t *testing.T, m render3d.Mesh) {
	t.Helper()
	twist := func(p [3]float64) [3]float64 {
		v := rotateY(math3d.Vec3{X: float32(p[0]), Y: float32(p[1]), Z: float32(p[2])}, 90*(p[1]+0.5))
		return [3]float64{float64(v.X), float64(v.Y), float64(v.Z)}
	}
	checked := 0
	for i, p := range m.Positions {
		n := m.Normals[i]
		if !near(n.Len(), 1, 1e-3) {
			t.Fatalf("normal %d length %v, want 1", i, n.Len())
		}
		u := rotateY(p, -90*float64(p.Y+0.5))
		// Only vertices inside one side face (not on its edges) have a single surface normal.
		var face int
		switch {
		case near(abs32(u.X), 0.5, 1e-4) && abs32(u.Z) < 0.49 && abs32(u.Y) < 0.49:
			face = 0
		case near(abs32(u.Z), 0.5, 1e-4) && abs32(u.X) < 0.49 && abs32(u.Y) < 0.49:
			face = 2
		default:
			continue
		}
		other := 2 - face
		base := [3]float64{float64(u.X), float64(u.Y), float64(u.Z)}
		partial := func(axis int) [3]float64 {
			a, b := base, base
			a[axis] += 1e-4
			b[axis] -= 1e-4
			pa, pb := twist(a), twist(b)
			return [3]float64{pa[0] - pb[0], pa[1] - pb[1], pa[2] - pb[2]}
		}
		want, _ := normalize3(cross3(partial(1), partial(other)))
		if dot3(want, [3]float64{float64(n.X), float64(n.Y), float64(n.Z)}) < 0 {
			want = [3]float64{-want[0], -want[1], -want[2]}
		}
		if d := dot3(want, [3]float64{float64(n.X), float64(n.Y), float64(n.Z)}); !(d >= 0.999) {
			t.Fatalf("vertex %v normal %v, want the twisted surface's %v", p, n, want)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no side-face vertex checked")
	}
}

func TestDeformTwistBox(t *testing.T) {
	box := boxMesh()
	got := deformed(t, box, sceneformat.DeformDoc{Kind: sceneformat.DeformTwist, Axis: "y", Angle: 90, Slices: 4})
	var top, mid int
	for _, p := range got.Positions {
		// Undo the twist at the vertex's height; the result must lie on the unit box's surface.
		u := rotateY(p, -90*float64(p.Y+0.5))
		onSide := near(max(abs32(u.X), abs32(u.Z)), 0.5, 1e-4)
		onCap := near(abs32(u.Y), 0.5, 1e-5)
		if !onSide && !onCap {
			t.Fatalf("vertex %v untwists to %v, off the box", p, u)
		}
		if near(p.Y, 0.5, 1e-5) {
			top++
			if !near(max(abs32(p.X), abs32(p.Z)), 0.5, 1e-4) || !near(abs32(p.X), 0.5, 1e-4) && !near(abs32(p.Z), 0.5, 1e-4) {
				t.Fatalf("top vertex %v is not a box corner turned 90 degrees", p)
			}
		}
		if near(p.Y, 0, 1e-5) {
			mid++
			if onSide && near(abs32(p.X), 0.5, 1e-4) && near(abs32(p.Z), 0.5, 1e-4) {
				t.Fatalf("mid-height vertex %v was not turned 45 degrees", p)
			}
		}
	}
	if top == 0 || mid == 0 {
		t.Fatalf("top %d, mid-height %d vertices; want both", top, mid)
	}
	// The top face's corner (0.5, 0.5, 0.5) moves to (0.5, 0.5, -0.5), and the mid-height ring's (0.5, 0, 0) to 45 degrees.
	if !slices.ContainsFunc(got.Positions, func(p math3d.Vec3) bool {
		return near(p.X, 0.5, 1e-4) && near(p.Y, 0.5, 1e-5) && near(p.Z, -0.5, 1e-4)
	}) {
		t.Error("no top vertex at (0.5, 0.5, -0.5)")
	}
	r := float32(0.5 / math.Sqrt2)
	if !slices.ContainsFunc(got.Positions, func(p math3d.Vec3) bool {
		return near(p.X, r, 1e-4) && near(p.Y, 0, 1e-5) && near(p.Z, -r, 1e-4)
	}) {
		t.Error("no mid-height vertex at (0.5, 0, 0) turned 45 degrees")
	}
	checkTwistNormals(t, got)
	if !slices.Equal(box.Positions, boxMesh().Positions) {
		t.Error("deforming changed the input mesh")
	}
}

func TestDeformBendCylinder(t *testing.T) {
	got := deformed(t, cylinderMesh(), sceneformat.DeformDoc{Kind: sceneformat.DeformBend, Axis: "y", Angle: 90, Slices: 32})
	r := float32(1 / (math.Pi / 2))
	topCentre := -1
	for i, p := range got.Positions {
		if near(p.X, r, 1e-3) && near(p.Y, -0.5+r, 1e-3) && near(p.Z, 0, 1e-4) {
			topCentre = i
		}
	}
	if topCentre < 0 {
		t.Fatalf("no vertex at the arc end (%v, %v, 0)", r, -0.5+r)
	}
	if n := got.Normals[topCentre]; !near(n.X, 1, 1e-3) {
		t.Errorf("top cap normal %v, want +X at the arc end", n)
	}
	// The centreline keeps its length: every axis vertex lies on the arc of radius r about (r, -0.5).
	for _, p := range got.Positions {
		if !near(p.Z, 0, 1e-5) || p.X > r+1e-3 {
			continue
		}
		d := math3d.Vec3{X: p.X - r, Y: p.Y + 0.5}.Len()
		if !(d >= r-0.51) || !(d <= r+0.51) {
			t.Fatalf("vertex %v is %v from the bend centre, outside the bent cylinder", p, d)
		}
	}
	checkNormals(t, got, 0.5)
}

func TestDeformTaper(t *testing.T) {
	got := deformed(t, boxMesh(), sceneformat.DeformDoc{Kind: sceneformat.DeformTaper, Axis: "y", Factor: -1})
	for _, p := range got.Positions {
		if near(p.Y, 0.5, 1e-5) && (!near(p.X, 0, 1e-5) || !near(p.Z, 0, 1e-5)) {
			t.Fatalf("top vertex %v, want it collapsed onto the axis", p)
		}
		if near(p.Y, -0.5, 1e-5) && (!near(abs32(p.X), 0.5, 1e-5) || !near(abs32(p.Z), 0.5, 1e-5)) {
			t.Fatalf("bottom vertex %v moved", p)
		}
	}
	for i, n := range got.Normals {
		if !near(n.Len(), 1, 1e-3) {
			t.Fatalf("normal %d %v is not unit length", i, n)
		}
	}
	box := boxMesh()
	for _, d := range []sceneformat.DeformDoc{
		{Kind: sceneformat.DeformTaper, Factor: 0, Slices: 1},
		{Kind: sceneformat.DeformTwist, Angle: 0},
	} {
		if _, ok := newMeshDeform(d, box.Bounds()); ok {
			t.Errorf("%+v changes the mesh, want it left as is", d)
		}
	}
}

func TestDeformLimits(t *testing.T) {
	box := boxMesh()
	got := deformed(t, box, sceneformat.DeformDoc{Kind: sceneformat.DeformTwist, Angle: 90, Limits: &[2]float32{0.25, 0.75}, Slices: 4})
	for _, p := range got.Positions {
		if math.IsNaN(float64(p.Y)) {
			t.Fatalf("vertex %v has a NaN height", p)
		}
		switch {
		case p.Y < -0.25-1e-5:
			if !near(max(abs32(p.X), abs32(p.Z)), 0.5, 1e-5) || (!near(abs32(p.X), 0.5, 1e-5) && !near(abs32(p.Z), 0.5, 1e-5)) {
				t.Fatalf("vertex %v below the limit moved", p)
			}
		case p.Y > 0.25+1e-5:
			// Above the limits the box follows rigidly, turned the full 90 degrees.
			u := rotateY(p, -90)
			if !near(max(abs32(u.X), abs32(u.Z)), 0.5, 1e-4) {
				t.Fatalf("vertex %v above the limit is not the box turned 90 degrees (%v)", p, u)
			}
		}
	}
	bend := deformed(t, cylinderMesh(), sceneformat.DeformDoc{Kind: sceneformat.DeformBend, Angle: 90, Limits: &[2]float32{0.5, 1}, Slices: 8})
	for _, p := range bend.Positions {
		if !(p.Y >= -1e-5) && !((math3d.Vec3{X: p.X, Z: p.Z}).Len() <= 0.5+1e-4) {
			t.Fatalf("vertex %v in the lower half moved", p)
		}
	}
}

func TestDeformSliceInterpolatesAttributes(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{Y: 0}, {X: 1, Y: 1}, {Y: 1}},
		UV2s:      []math3d.Vec2{{Y: 0}, {X: 1, Y: 1}, {Y: 1}},
		Tangents:  []math3d.Vec4{{X: 1, W: -1}, {X: 1, W: -1}, {X: 1, W: -1}},
		Colors:    []core.Color{0x000000ff, 0xffffffff, 0xffffffff},
		Indices:   []uint32{0, 1, 2},
	}
	got := slicePlane(m, 1, 0)
	if err := got.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(got.Indices) != 9 || len(got.Positions) != 5 {
		t.Fatalf("%d indices, %d positions; want 9 and 5", len(got.Indices), len(got.Positions))
	}
	for i := 3; i < 5; i++ {
		if !near(got.Positions[i].Y, 0, 1e-6) || !near(got.UVs[i].Y, 0.5, 1e-6) || !near(got.UV2s[i].Y, 0.5, 1e-6) || got.Tangents[i].W != -1 {
			t.Errorf("cut vertex %d: position %v uv %v uv2 %v tangent %v", i, got.Positions[i], got.UVs[i], got.UV2s[i], got.Tangents[i])
		}
		if got.Colors[i] != 0x808080ff {
			t.Errorf("cut vertex %d colour %#x, want 0x808080ff", i, uint32(got.Colors[i]))
		}
	}
	// Winding is kept: every triangle still faces +Z.
	for k := 0; k < len(got.Indices); k += 3 {
		a, b, c := got.Positions[got.Indices[k]], got.Positions[got.Indices[k+1]], got.Positions[got.Indices[k+2]]
		if !(b.Sub(a).Cross(c.Sub(a)).Z > 0) {
			t.Errorf("triangle %d flipped", k/3)
		}
	}
}

// TestDeformObjectLODs checks deformObject bends every LOD level with the finest level's bounds, gives each level a fresh MeshID and no shared mesh key, and updates the node bounds.
func TestDeformObjectLODs(t *testing.T) {
	b := newBuilder(&Built{}, nil)
	fine := cylinderMesh()
	coarse := boxMesh()
	fk, ck := meshKey{primitive: "cylinder", uvFrom: -1, valid: true}, meshKey{primitive: "box", uvFrom: -1, valid: true}
	parts := []Part{{Mesh: fine, MeshID: b.meshID(fk), meshKey: fk}}
	attachPartLODs(parts, [][]Part{{{Mesh: coarse, MeshID: b.meshID(ck), meshKey: ck}}}, []float32{0.25, 0}, []float32{0, 0})
	n := scene3d.NewNode("o")
	b.attach("o", n, parts)
	o := &sceneformat.ObjectDoc{ID: "o", Deform: []sceneformat.DeformDoc{{Kind: sceneformat.DeformBend, Angle: 90}}}
	b.deformObject(o, 0, 0)
	p := b.built.Drawables[0].Parts[0]
	if p.meshKey.valid || p.MeshID < 2 {
		t.Fatalf("deformed part keeps mesh key %+v / MeshID %d", p.meshKey, p.MeshID)
	}
	if p.LODs[0].MeshID != p.MeshID || p.lodLevels[0].MeshID != p.MeshID || p.LODs[1].MeshID == p.MeshID || p.LODs[1].MeshID < 2 || p.lodLevels[1].MeshID != p.LODs[1].MeshID {
		t.Fatalf("LOD mesh IDs %d, %d (levels %d, %d), part %d", p.LODs[0].MeshID, p.LODs[1].MeshID, p.lodLevels[0].MeshID, p.lodLevels[1].MeshID, p.MeshID)
	}
	if p.LODs[1].Vertices != uint32(len(p.LODs[1].Mesh.Positions)) || p.lodLevels[1].Triangles != meshTriCount(p.LODs[1].Mesh) {
		t.Fatal("LOD counts not updated")
	}
	wantFine := deformed(t, fine, o.Deform[0])
	if !slices.Equal(p.Mesh.Positions, wantFine.Positions) {
		t.Fatal("finest level differs from the deformed cylinder")
	}
	if c := p.LODs[1].Mesh.Bounds(); !(c.Max.X >= 0.6) {
		t.Fatalf("coarse level bounds %v, want it bent like the finest", c)
	}
	if got, want := n.LocalBounds, wantFine.Bounds(); got != want {
		t.Fatalf("node bounds %v, want %v", got, want)
	}
	if !slices.Equal(fine.Positions, cylinderMesh().Positions) || !slices.Equal(coarse.Positions, boxMesh().Positions) {
		t.Fatal("deformObject changed the input meshes")
	}
}
