package render3d_test

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

// makeUVSphere builds a UV sphere of radius r with segs longitude segments and rings latitude rings,
// matching the layout of scenemodel's UV sphere (split longitude seam u=0/u=1, split pole UVs).
func makeUVSphere(segs, rings int, r float32) render3d.Mesh {
	var m render3d.Mesh
	stride := segs + 1
	radii := make([]float32, rings+1)
	for row := 0; row <= rings; row++ {
		phi := math.Pi * float64(row) / float64(rings)
		s, c := float32(math.Sin(phi)), float32(math.Cos(phi))
		rad := r * s
		if rad < 1e-6 {
			rad = 0
			s = 0
		}
		radii[row] = rad
		y := r * c
		v := float32(row) / float32(rings)
		for i := 0; i <= segs; i++ {
			a := 2 * math.Pi * float64(i) / float64(segs)
			sinA, cosA := float32(math.Sin(a)), float32(math.Cos(a))
			if i == segs {
				sinA, cosA = 0, 1
			}
			p := math3d.Vec3{X: rad * sinA, Y: y, Z: rad * cosA}
			n := math3d.Vec3{X: s * sinA, Y: c, Z: s * cosA}.Norm()
			m.Positions = append(m.Positions, p)
			m.Normals = append(m.Normals, n)
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(i) / float32(segs), Y: v})
		}
	}
	for row := 0; row < rings; row++ {
		for i := 0; i < segs; i++ {
			a := uint32(row*stride + i)
			d := uint32(row*stride + i + 1)
			c := uint32((row+1)*stride + i + 1)
			bl := uint32((row+1)*stride + i)
			if radii[row] != 0 {
				m.Indices = append(m.Indices, a, bl, d)
			}
			if radii[row+1] != 0 {
				m.Indices = append(m.Indices, d, bl, c)
			}
		}
	}
	return m
}

type uvIsland struct {
	uMin, uMax, vMin, vMax float32
}

// makeSubdividedCubeWithUVIslands builds a unit cube subdivided into subdiv x subdiv quads per face,
// where each of the 6 faces occupies its own disjoint UV island in a 3x2 atlas with padding.
func makeSubdividedCubeWithUVIslands(subdiv int) (render3d.Mesh, [6]uvIsland) {
	faces := [6]struct{ n, u, v math3d.Vec3 }{
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{X: -1}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Y: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}},
		{math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}},
		{math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Z: -1}, math3d.Vec3{X: -1}, math3d.Vec3{Y: -1}},
	}
	var m render3d.Mesh
	var islands [6]uvIsland
	const pad = float32(0.04)
	for fi, f := range faces {
		col := float32(fi % 3)
		row := float32(fi / 3)
		u0 := col/3 + pad
		u1 := (col+1)/3 - pad
		v0 := row/2 + pad
		v1 := (row+1)/2 - pad
		islands[fi] = uvIsland{uMin: u0, uMax: u1, vMin: v0, vMax: v1}

		base := uint32(len(m.Positions))
		center := f.n.Scale(0.5)
		stride := subdiv + 1
		for iy := 0; iy <= subdiv; iy++ {
			fv := float32(iy) / float32(subdiv)
			sv := fv*2 - 1
			for ix := 0; ix <= subdiv; ix++ {
				fu := float32(ix) / float32(subdiv)
				su := fu*2 - 1
				p := center.Add(f.u.Scale(su * 0.5)).Add(f.v.Scale(sv * 0.5))
				m.Positions = append(m.Positions, p)
				m.Normals = append(m.Normals, f.n)
				m.UVs = append(m.UVs, math3d.Vec2{
					X: u0 + fu*(u1-u0),
					Y: v0 + fv*(v1-v0),
				})
			}
		}
		for iy := 0; iy < subdiv; iy++ {
			for ix := 0; ix < subdiv; ix++ {
				tl := base + uint32(iy*stride+ix)
				tr := base + uint32(iy*stride+ix+1)
				bl := base + uint32((iy+1)*stride+ix)
				br := base + uint32((iy+1)*stride+ix+1)
				m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
			}
		}
	}
	return m, islands
}

// makeSubdividedPlane builds a 1x1 subdivided plane in XZ facing +Y with open borders.
func makeSubdividedPlane(subdiv int) render3d.Mesh {
	var m render3d.Mesh
	stride := subdiv + 1
	up := math3d.Vec3{Y: 1}
	for iz := 0; iz <= subdiv; iz++ {
		fz := float32(iz) / float32(subdiv)
		for ix := 0; ix <= subdiv; ix++ {
			fx := float32(ix) / float32(subdiv)
			m.Positions = append(m.Positions, math3d.Vec3{X: fx - 0.5, Z: fz - 0.5})
			m.Normals = append(m.Normals, up)
			m.UVs = append(m.UVs, math3d.Vec2{X: fx, Y: fz})
		}
	}
	for iz := 0; iz < subdiv; iz++ {
		for ix := 0; ix < subdiv; ix++ {
			tl := uint32(iz*stride + ix)
			tr := uint32(iz*stride + ix + 1)
			bl := uint32((iz+1)*stride + ix)
			br := uint32((iz+1)*stride + ix + 1)
			m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
		}
	}
	return m
}

func triCount(m render3d.Mesh) int {
	if len(m.Indices) > 0 {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

// TestSimplifyMeshUVSphereRatios checks that a ~32k-triangle UV sphere simplifies within ±2% of 0.5, 0.25, and 0.05 with no inverted or degenerate triangles.
func TestSimplifyMeshUVSphereRatios(t *testing.T) {
	src := makeUVSphere(128, 128, 1.0)
	srcTris := triCount(src)
	if srcTris < 30000 {
		t.Fatalf("test setup: srcTris = %d, want >= 30000", srcTris)
	}

	for _, ratio := range []float32{0.5, 0.25, 0.05} {
		out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: ratio})
		if err != nil {
			t.Fatalf("SimplifyMesh(ratio=%v): %v", ratio, err)
		}
		gotTris := triCount(out)
		wantTris := float64(srcTris) * float64(ratio)
		relErr := math.Abs(float64(gotTris)-wantTris) / wantTris
		if !(relErr <= 0.02) {
			t.Errorf("ratio=%v: got %d tris, want %.0f (±2%%), relErr=%.4f", ratio, gotTris, wantTris, relErr)
		}
		// Every triangle must have positive area and outward winding (normal aligned with sphere centroid).
		for i := 0; i+2 < len(out.Indices); i += 3 {
			a := out.Positions[out.Indices[i]]
			b := out.Positions[out.Indices[i+1]]
			c := out.Positions[out.Indices[i+2]]
			n := b.Sub(a).Cross(c.Sub(a))
			if n.LenSq() == 0 {
				t.Fatalf("ratio=%v: degenerate zero-area triangle %d", ratio, i/3)
			}
			centroid := a.Add(b).Add(c).Scale(1.0 / 3.0)
			if !(n.Dot(centroid) > 0) {
				t.Fatalf("ratio=%v: inverted face %d: centroid=%v normal=%v", ratio, i/3, centroid, n)
			}
		}
		if len(out.Normals) != len(out.Positions) {
			t.Errorf("ratio=%v: normals count %d != positions %d", ratio, len(out.Normals), len(out.Positions))
		}
		if len(out.UVs) != len(out.Positions) {
			t.Errorf("ratio=%v: UVs count %d != positions %d", ratio, len(out.UVs), len(out.Positions))
		}
	}
}

// TestSimplifyMeshPreservesUVSeams checks that a subdivided cube with 6 separate UV islands simplified to 0.1 keeps every triangle strictly inside one source UV island and preserves hard face normals.
func TestSimplifyMeshPreservesUVSeams(t *testing.T) {
	src, islands := makeSubdividedCubeWithUVIslands(16)
	srcTris := triCount(src)
	out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 0.1})
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	gotTris := triCount(out)
	wantTris := float64(srcTris) * 0.1
	if !(math.Abs(float64(gotTris)-wantTris)/wantTris <= 0.05) {
		t.Fatalf("got %d tris, want ~%.0f", gotTris, wantTris)
	}

	findIsland := func(uv math3d.Vec2) int {
		const eps = 1e-4
		for i, is := range islands {
			if uv.X >= is.uMin-eps && uv.X <= is.uMax+eps && uv.Y >= is.vMin-eps && uv.Y <= is.vMax+eps {
				return i
			}
		}
		return -1
	}

	for i := 0; i+2 < len(out.Indices); i += 3 {
		i0, i1, i2 := out.Indices[i], out.Indices[i+1], out.Indices[i+2]
		is0, is1, is2 := findIsland(out.UVs[i0]), findIsland(out.UVs[i1]), findIsland(out.UVs[i2])
		if is0 < 0 || is1 < 0 || is2 < 0 {
			t.Fatalf("triangle %d has UV outside all source islands: %v, %v, %v", i/3, out.UVs[i0], out.UVs[i1], out.UVs[i2])
		}
		if is0 != is1 || is1 != is2 {
			t.Fatalf("triangle %d spans multiple UV islands (%d, %d, %d): %v, %v, %v", i/3, is0, is1, is2, out.UVs[i0], out.UVs[i1], out.UVs[i2])
		}
		// Check hard normal preservation: all three vertices of the triangle share the face's exact axis-aligned normal.
		n0, n1, n2 := out.Normals[i0], out.Normals[i1], out.Normals[i2]
		if !(n0.Dot(n1) >= 0.999) || !(n0.Dot(n2) >= 0.999) {
			t.Fatalf("triangle %d lost hard face normal: %v, %v, %v", i/3, n0, n1, n2)
		}
	}
}

// TestSimplifyMeshPreservesOpenBorders checks that simplifying a subdivided plane preserves its exact outer rectangle (convex hull of border vertices equals the source rectangle).
func TestSimplifyMeshPreservesOpenBorders(t *testing.T) {
	src := makeSubdividedPlane(24)
	out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 0.05})
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	if triCount(out) >= triCount(src)/2 {
		t.Fatalf("expected significant simplification, got %d from %d", triCount(out), triCount(src))
	}

	// Find all open-border edges (edges belonging to exactly 1 triangle).
	type edge struct{ a, b uint32 }
	counts := make(map[edge]int)
	for i := 0; i+2 < len(out.Indices); i += 3 {
		tri := [3]uint32{out.Indices[i], out.Indices[i+1], out.Indices[i+2]}
		for k := range 3 {
			a, b := tri[k], tri[(k+1)%3]
			if a > b {
				a, b = b, a
			}
			counts[edge{a, b}]++
		}
	}
	borderVerts := make(map[uint32]bool)
	for e, c := range counts {
		if c == 1 {
			borderVerts[e.a] = true
			borderVerts[e.b] = true
		}
	}
	if len(borderVerts) < 4 {
		t.Fatalf("border vertex count = %d, want >= 4", len(borderVerts))
	}
	// Every border vertex must lie on the outer boundary of [-0.5, 0.5]^2, and all 4 corners must be present.
	const eps = 1e-5
	var corners [4]bool
	minX, maxX := float32(math.Inf(1)), float32(math.Inf(-1))
	minZ, maxZ := float32(math.Inf(1)), float32(math.Inf(-1))
	for vi := range borderVerts {
		p := out.Positions[vi]
		if !(math.Abs(float64(p.Y)) <= eps) {
			t.Fatalf("border vertex %v moved off plane Y=0", p)
		}
		onX := math.Abs(math.Abs(float64(p.X))-0.5) <= eps
		onZ := math.Abs(math.Abs(float64(p.Z))-0.5) <= eps
		if !onX && !onZ {
			t.Fatalf("border vertex %v is not on outer rectangle boundary", p)
		}
		minX = min(minX, p.X)
		maxX = max(maxX, p.X)
		minZ = min(minZ, p.Z)
		maxZ = max(maxZ, p.Z)
		if math.Abs(float64(p.X+0.5)) <= eps && math.Abs(float64(p.Z+0.5)) <= eps {
			corners[0] = true
		}
		if math.Abs(float64(p.X-0.5)) <= eps && math.Abs(float64(p.Z+0.5)) <= eps {
			corners[1] = true
		}
		if math.Abs(float64(p.X-0.5)) <= eps && math.Abs(float64(p.Z-0.5)) <= eps {
			corners[2] = true
		}
		if math.Abs(float64(p.X+0.5)) <= eps && math.Abs(float64(p.Z-0.5)) <= eps {
			corners[3] = true
		}
	}
	for i, ok := range corners {
		if !ok {
			t.Errorf("outer rectangle corner %d missing from simplified plane border", i)
		}
	}
	if !(math.Abs(float64(minX+0.5)) <= eps) || !(math.Abs(float64(maxX-0.5)) <= eps) || !(math.Abs(float64(minZ+0.5)) <= eps) || !(math.Abs(float64(maxZ-0.5)) <= eps) {
		t.Errorf("border bounds = [%v..%v, %v..%v], want [-0.5..0.5, -0.5..0.5]", minX, maxX, minZ, maxZ)
	}
}

// TestSimplifyMeshMaxErrorBound checks that with MaxError set, every output vertex lies within MaxError of the source surface.
func TestSimplifyMeshMaxErrorBound(t *testing.T) {
	src := makeUVSphere(64, 48, 1.0)
	maxErr := float32(0.005)
	out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{
		Ratio:    0.02,
		MaxError: maxErr,
	})
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	if triCount(out) >= triCount(src) {
		t.Fatalf("expected some simplification, got %d from %d", triCount(out), triCount(src))
	}

	// Verify every output vertex lies within MaxError of the source mesh surface (point-to-triangle distance).
	for vi, p := range out.Positions {
		minDistSq := math.Inf(1)
		for i := 0; i+2 < len(src.Indices); i += 3 {
			a := src.Positions[src.Indices[i]]
			b := src.Positions[src.Indices[i+1]]
			c := src.Positions[src.Indices[i+2]]
			dSq := testPointTriDistSq(p, a, b, c)
			minDistSq = min(minDistSq, dSq)
		}
		dist := math.Sqrt(minDistSq)
		if !(dist <= float64(maxErr)+1e-5) {
			t.Fatalf("output vertex %d (%v) lies %.6f from source surface, exceeding MaxError=%v", vi, p, dist, maxErr)
		}
	}

	// A tighter MaxError should retain at least as many triangles as a looser MaxError.
	tight, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{
		Ratio:    0.02,
		MaxError: 0.001,
	})
	if err != nil {
		t.Fatalf("SimplifyMesh tight: %v", err)
	}
	if triCount(tight) <= triCount(out) {
		t.Errorf("tighter MaxError (0.001 -> %d tris) should retain more triangles than looser MaxError (0.005 -> %d tris)", triCount(tight), triCount(out))
	}
}

func testPointTriDistSq(p, a, b, c math3d.Vec3) float64 {
	px, py, pz := float64(p.X), float64(p.Y), float64(p.Z)
	ax, ay, az := float64(a.X), float64(a.Y), float64(a.Z)
	bx, by, bz := float64(b.X), float64(b.Y), float64(b.Z)
	cx, cy, cz := float64(c.X), float64(c.Y), float64(c.Z)

	abx, aby, abz := bx-ax, by-ay, bz-az
	acx, acy, acz := cx-ax, cy-ay, cz-az
	apx, apy, apz := px-ax, py-ay, pz-az
	d1 := abx*apx + aby*apy + abz*apz
	d2 := acx*apx + acy*apy + acz*apz
	if d1 <= 0 && d2 <= 0 {
		return apx*apx + apy*apy + apz*apz
	}
	bpx, bpy, bpz := px-bx, py-by, pz-bz
	d3 := abx*bpx + aby*bpy + abz*bpz
	d4 := acx*bpx + acy*bpy + acz*bpz
	if d3 >= 0 && d4 <= d3 {
		return bpx*bpx + bpy*bpy + bpz*bpz
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		dx, dy, dz := px-(ax+abx*v), py-(ay+aby*v), pz-(az+abz*v)
		return dx*dx + dy*dy + dz*dz
	}
	cpx, cpy, cpz := px-cx, py-cy, pz-cz
	d5 := abx*cpx + aby*cpy + abz*cpz
	d6 := acx*cpx + acy*cpy + acz*cpz
	if d6 >= 0 && d5 <= d6 {
		return cpx*cpx + cpy*cpy + cpz*cpz
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		dx, dy, dz := px-(ax+acx*w), py-(ay+acy*w), pz-(az+acz*w)
		return dx*dx + dy*dy + dz*dz
	}
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		dx, dy, dz := px-(bx+(cx-bx)*w), py-(by+(cy-by)*w), pz-(bz+(cz-bz)*w)
		return dx*dx + dy*dy + dz*dz
	}
	denom := 1.0 / (va + vb + vc)
	v := vb * denom
	w := vc * denom
	dx, dy, dz := px-(ax+abx*v+acx*w), py-(ay+aby*v+acy*w), pz-(az+abz*v+acz*w)
	return dx*dx + dy*dy + dz*dz
}

// TestSimplifyMeshDeterminism checks that simplifying the same mesh twice produces byte-identical vertex and index buffers.
func TestSimplifyMeshDeterminism(t *testing.T) {
	src := makeUVSphere(48, 32, 1.0)
	opts := render3d.SimplifyOptions{Ratio: 0.25}
	a, err := render3d.SimplifyMesh(src, opts)
	if err != nil {
		t.Fatalf("first SimplifyMesh: %v", err)
	}
	b, err := render3d.SimplifyMesh(src, opts)
	if err != nil {
		t.Fatalf("second SimplifyMesh: %v", err)
	}
	if !bytes.Equal(a.AppendVertexData(nil), b.AppendVertexData(nil)) {
		t.Fatal("vertex data differs between two identical SimplifyMesh calls")
	}
	if !bytes.Equal(a.AppendIndexData(nil), b.AppendIndexData(nil)) {
		t.Fatal("index data differs between two identical SimplifyMesh calls")
	}
}

// TestSimplifyMeshAttributesAndTangents checks that Colors, UV2s, Tangents, and SkinnedMesh joint/weight data are carried properly.
func TestSimplifyMeshAttributesAndTangents(t *testing.T) {
	src := makeUVSphere(32, 24, 1.0)
	n := len(src.Positions)
	src.Colors = make([]core.Color, n)
	src.UV2s = make([]math3d.Vec2, n)
	for i := range n {
		src.Colors[i] = core.Color(0x80a0c0ff)
		src.UV2s[i] = math3d.Vec2{X: src.UVs[i].X * 0.5, Y: src.UVs[i].Y * 0.5}
	}
	if err := src.GenerateTangents(); err != nil {
		t.Fatalf("GenerateTangents: %v", err)
	}
	out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	if len(out.Colors) != len(out.Positions) {
		t.Fatalf("Colors len = %d, want %d", len(out.Colors), len(out.Positions))
	}
	if len(out.UV2s) != len(out.Positions) {
		t.Fatalf("UV2s len = %d, want %d", len(out.UV2s), len(out.Positions))
	}
	if len(out.Tangents) != len(out.Positions) {
		t.Fatalf("Tangents len = %d, want %d", len(out.Tangents), len(out.Positions))
	}
	for i, c := range out.Colors {
		if c != core.Color(0x80a0c0ff) {
			t.Fatalf("constant color changed at vertex %d: got %#x", i, uint32(c))
		}
	}
	for i, tan := range out.Tangents {
		if tan.W != 1 && tan.W != -1 {
			t.Fatalf("tangent %d handedness W=%v, want ±1", i, tan.W)
		}
		lenSq := tan.X*tan.X + tan.Y*tan.Y + tan.Z*tan.Z
		if !(math.Abs(float64(lenSq)-1) <= 1e-3) {
			t.Fatalf("tangent %d not unit length: lenSq=%v", i, lenSq)
		}
	}

	// SkinnedMesh simplification preserves surviving vertex skin data alongside Colors, UV2s, and Tangents.
	sm := render3d.SkinnedMesh{
		Positions:  src.Positions,
		Normals:    src.Normals,
		UVs:        src.UVs,
		Colors:     src.Colors,
		UV2s:       src.UV2s,
		Tangents:   src.Tangents,
		Indices:    src.Indices,
		Joints:     make([][4]uint16, n),
		Weights:    make([]math3d.Vec4, n),
		JointCount: 4,
	}
	for i, p := range sm.Positions {
		if p.Y >= 0 {
			sm.Joints[i] = [4]uint16{1, 0, 0, 0}
			sm.Weights[i] = math3d.Vec4{X: 0.75, Y: 0.25}
		} else {
			sm.Joints[i] = [4]uint16{2, 3, 0, 0}
			sm.Weights[i] = math3d.Vec4{X: 0.5, Y: 0.5}
		}
	}
	outSkin, err := render3d.SimplifySkinnedMesh(sm, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh: %v", err)
	}
	if err := outSkin.Validate(); err != nil {
		t.Fatalf("simplified SkinnedMesh invalid: %v", err)
	}
	if len(outSkin.Indices)/3 >= len(sm.Indices)/3/2 {
		t.Fatalf("expected skinned mesh simplification, got %d tris from %d", len(outSkin.Indices)/3, len(sm.Indices)/3)
	}
	if len(outSkin.Colors) != len(outSkin.Positions) {
		t.Fatalf("skinned Colors len = %d, want %d", len(outSkin.Colors), len(outSkin.Positions))
	}
	if len(outSkin.UV2s) != len(outSkin.Positions) {
		t.Fatalf("skinned UV2s len = %d, want %d", len(outSkin.UV2s), len(outSkin.Positions))
	}
	if len(outSkin.Tangents) != len(outSkin.Positions) {
		t.Fatalf("skinned Tangents len = %d, want %d", len(outSkin.Tangents), len(outSkin.Positions))
	}
	for i, c := range outSkin.Colors {
		if c != core.Color(0x80a0c0ff) {
			t.Fatalf("skinned constant color changed at vertex %d: got %#x", i, uint32(c))
		}
	}
	for i, tan := range outSkin.Tangents {
		if tan.W != 1 && tan.W != -1 {
			t.Fatalf("skinned tangent %d handedness W=%v, want ±1", i, tan.W)
		}
		lenSq := tan.X*tan.X + tan.Y*tan.Y + tan.Z*tan.Z
		if !(math.Abs(float64(lenSq)-1) <= 1e-3) {
			t.Fatalf("skinned tangent %d not unit length: lenSq=%v", i, lenSq)
		}
		nrm := outSkin.Normals[i]
		dot := tan.X*nrm.X + tan.Y*nrm.Y + tan.Z*nrm.Z
		if !(math.Abs(float64(dot)) <= 1e-3) {
			t.Fatalf("skinned tangent %d not orthogonal to normal: dot=%v", i, dot)
		}
	}
}

// TestSimplifySkinnedMeshAttributesParityAndDeterminism checks unskinned parity, varying color/UV2 interpolation, tangent handling with/without normals and UVs, passthrough cloning, validation errors, and bit-for-bit determinism.
func TestSimplifySkinnedMeshAttributesParityAndDeterminism(t *testing.T) {
	src := makeUVSphere(32, 24, 1.0)
	n := len(src.Positions)
	src.Colors = make([]core.Color, n)
	src.UV2s = make([]math3d.Vec2, n)
	for i, uv := range src.UVs {
		r := byte(math.Round(float64(uv.X) * 200))
		g := byte(math.Round(float64(uv.Y) * 200))
		b := byte(64 + (i % 64))
		src.Colors[i] = core.Color(uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | 0xff)
		src.UV2s[i] = math3d.Vec2{X: uv.X * 0.5, Y: 0.25 + uv.Y*0.5}
	}
	if err := src.GenerateTangents(); err != nil {
		t.Fatalf("GenerateTangents: %v", err)
	}

	// 1. Uniform skinning matches SimplifyMesh identically across all attributes.
	uniformJoints := make([][4]uint16, n)
	uniformWeights := make([]math3d.Vec4, n)
	for i := range n {
		uniformJoints[i] = [4]uint16{1, 2, 0, 0}
		uniformWeights[i] = math3d.Vec4{X: 0.6, Y: 0.4}
	}
	smUniform := render3d.SkinnedMesh{
		Positions:  src.Positions,
		Normals:    src.Normals,
		UVs:        src.UVs,
		Colors:     src.Colors,
		UV2s:       src.UV2s,
		Tangents:   src.Tangents,
		Indices:    src.Indices,
		Joints:     uniformJoints,
		Weights:    uniformWeights,
		JointCount: 4,
	}
	opts := render3d.SimplifyOptions{Ratio: 0.25}
	unskinnedOut, err := render3d.SimplifyMesh(src, opts)
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	skinnedOut, err := render3d.SimplifySkinnedMesh(smUniform, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh (uniform): %v", err)
	}
	if !slices.Equal(skinnedOut.Positions, unskinnedOut.Positions) {
		t.Fatalf("uniform skinned Positions differ from SimplifyMesh (%d vs %d)", len(skinnedOut.Positions), len(unskinnedOut.Positions))
	}
	if !slices.Equal(skinnedOut.Normals, unskinnedOut.Normals) {
		t.Fatal("uniform skinned Normals differ from SimplifyMesh")
	}
	if !slices.Equal(skinnedOut.UVs, unskinnedOut.UVs) {
		t.Fatal("uniform skinned UVs differ from SimplifyMesh")
	}
	if !slices.Equal(skinnedOut.UV2s, unskinnedOut.UV2s) {
		t.Fatal("uniform skinned UV2s differ from SimplifyMesh")
	}
	if !slices.Equal(skinnedOut.Colors, unskinnedOut.Colors) {
		t.Fatal("uniform skinned Colors differ from SimplifyMesh")
	}
	if !slices.Equal(skinnedOut.Tangents, unskinnedOut.Tangents) {
		t.Fatal("uniform skinned Tangents differ from SimplifyMesh")
	}
	if !slices.Equal(skinnedOut.Indices, unskinnedOut.Indices) {
		t.Fatal("uniform skinned Indices differ from SimplifyMesh")
	}

	// 2. Multi-bone skinned mesh with varying Colors, UV2s, Tangents is bit-for-bit deterministic.
	smMulti := smUniform
	smMulti.Joints = make([][4]uint16, n)
	smMulti.Weights = make([]math3d.Vec4, n)
	for i, p := range smMulti.Positions {
		if p.Y >= 0 {
			smMulti.Joints[i] = [4]uint16{0, 1, 0, 0}
			smMulti.Weights[i] = math3d.Vec4{X: 0.7, Y: 0.3}
		} else {
			smMulti.Joints[i] = [4]uint16{2, 3, 0, 0}
			smMulti.Weights[i] = math3d.Vec4{X: 0.4, Y: 0.6}
		}
	}
	runA, err := render3d.SimplifySkinnedMesh(smMulti, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh run A: %v", err)
	}
	runB, err := render3d.SimplifySkinnedMesh(smMulti, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh run B: %v", err)
	}
	if !bytes.Equal(runA.AppendVertexData(nil), runB.AppendVertexData(nil)) ||
		!bytes.Equal(runA.AppendIndexData(nil), runB.AppendIndexData(nil)) ||
		!slices.Equal(runA.Colors, runB.Colors) ||
		!slices.Equal(runA.UV2s, runB.UV2s) ||
		!slices.Equal(runA.Tangents, runB.Tangents) {
		t.Fatal("SimplifySkinnedMesh output is not deterministic across repeated runs")
	}
	for i, uv2 := range runA.UV2s {
		if !(uv2.X >= -1e-4) || !(uv2.X <= 0.5+1e-4) || !(uv2.Y >= 0.25-1e-4) || !(uv2.Y <= 0.75+1e-4) {
			t.Fatalf("UV2[%d] = %v out of interpolated source range", i, uv2)
		}
	}

	// 3. Tangents + UVs without Normals regenerates tangents without adding Normals or misaligning skin data.
	smNoNormals := smMulti
	smNoNormals.Normals = nil
	outNoNormals, err := render3d.SimplifySkinnedMesh(smNoNormals, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh (no normals): %v", err)
	}
	if err := outNoNormals.Validate(); err != nil {
		t.Fatalf("simplified no-normals SkinnedMesh invalid: %v", err)
	}
	if len(outNoNormals.Normals) != 0 {
		t.Fatalf("Normals len = %d, want 0 when input had no normals", len(outNoNormals.Normals))
	}
	if len(outNoNormals.Tangents) != len(outNoNormals.Positions) {
		t.Fatalf("no-normals Tangents len = %d, want %d", len(outNoNormals.Tangents), len(outNoNormals.Positions))
	}
	for i, tan := range outNoNormals.Tangents {
		if tan.W != 1 && tan.W != -1 {
			t.Fatalf("no-normals tangent %d handedness W=%v, want ±1", i, tan.W)
		}
		lenSq := tan.X*tan.X + tan.Y*tan.Y + tan.Z*tan.Z
		if !(math.Abs(float64(lenSq)-1) <= 1e-3) {
			t.Fatalf("no-normals tangent %d not unit length: lenSq=%v", i, lenSq)
		}
	}

	// 4. Tangents without UVs interpolate and renormalize XYZ while preserving handedness W.
	smNoUV := smMulti
	smNoUV.UVs = nil
	smNoUV.Tangents = make([]math3d.Vec4, n)
	for i, p := range smNoUV.Positions {
		w := float32(1)
		if p.Y < 0 {
			w = -1
		}
		smNoUV.Tangents[i] = math3d.Vec4{X: src.Tangents[i].X, Y: src.Tangents[i].Y, Z: src.Tangents[i].Z, W: w}
	}
	outNoUV, err := render3d.SimplifySkinnedMesh(smNoUV, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh (no UVs): %v", err)
	}
	if len(outNoUV.Tangents) != len(outNoUV.Positions) {
		t.Fatalf("no-UV Tangents len = %d, want %d", len(outNoUV.Tangents), len(outNoUV.Positions))
	}
	var sawPosW, sawNegW bool
	for i, tan := range outNoUV.Tangents {
		switch tan.W {
		case 1:
			sawPosW = true
		case -1:
			sawNegW = true
		default:
			t.Fatalf("no-UV tangent %d handedness W=%v, want ±1", i, tan.W)
		}
		lenSq := tan.X*tan.X + tan.Y*tan.Y + tan.Z*tan.Z
		if !(math.Abs(float64(lenSq)-1) <= 1e-3) {
			t.Fatalf("no-UV tangent %d not unit length: lenSq=%v", i, lenSq)
		}
	}
	if !sawPosW || !sawNegW {
		t.Fatalf("expected both +1 and -1 tangent handedness preserved, got +1=%v -1=%v", sawPosW, sawNegW)
	}

	// 5. Ratio == 1 passthrough keeps and clones Colors, UV2s, Tangents.
	same, err := render3d.SimplifySkinnedMesh(smMulti, render3d.SimplifyOptions{Ratio: 1})
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh Ratio=1: %v", err)
	}
	if !slices.Equal(same.Colors, smMulti.Colors) || !slices.Equal(same.UV2s, smMulti.UV2s) || !slices.Equal(same.Tangents, smMulti.Tangents) {
		t.Fatal("Ratio=1 passthrough did not preserve Colors, UV2s, or Tangents")
	}
	origColor0 := smMulti.Colors[0]
	same.Colors[0] = 0
	if smMulti.Colors[0] != origColor0 {
		t.Fatal("Ratio=1 passthrough aliased input Colors slice")
	}

	// 6. Invalid attribute lengths and non-finite attribute values return ErrInvalidMesh.
	badCases := []struct {
		name   string
		mutate func(*render3d.SkinnedMesh)
	}{
		{"mismatched colors", func(m *render3d.SkinnedMesh) { m.Colors = m.Colors[:1] }},
		{"mismatched uv2s", func(m *render3d.SkinnedMesh) { m.UV2s = m.UV2s[:1] }},
		{"mismatched tangents", func(m *render3d.SkinnedMesh) { m.Tangents = m.Tangents[:1] }},
		{"nan uv2", func(m *render3d.SkinnedMesh) {
			m.UV2s = slices.Clone(m.UV2s)
			m.UV2s[0].X = float32(math.NaN())
		}},
		{"inf tangent", func(m *render3d.SkinnedMesh) {
			m.Tangents = slices.Clone(m.Tangents)
			m.Tangents[0].W = float32(math.Inf(1))
		}},
	}
	for _, tc := range badCases {
		bad := smMulti
		tc.mutate(&bad)
		if _, err := render3d.SimplifySkinnedMesh(bad, opts); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("%s: SimplifySkinnedMesh err = %v, want ErrInvalidMesh", tc.name, err)
		}
	}
}

// TestSimplifyMeshValidationAndEdgeCases checks invalid options, invalid meshes, Ratio==1, TargetTriangles, and non-indexed input.
func TestSimplifyMeshValidationAndEdgeCases(t *testing.T) {
	src := makeSubdividedPlane(8)
	badOpts := []render3d.SimplifyOptions{
		{},
		{Ratio: -0.1},
		{Ratio: 1.1},
		{Ratio: float32(math.NaN())},
		{Ratio: float32(math.Inf(1))},
		{TargetTriangles: -5},
		{Ratio: 0.5, MaxError: -0.1},
		{Ratio: 0.5, MaxError: float32(math.NaN())},
		{Ratio: 0.5, MaxError: float32(math.Inf(1))},
	}
	for _, opts := range badOpts {
		if _, err := render3d.SimplifyMesh(src, opts); !errors.Is(err, render3d.ErrInvalidSimplifyOptions) {
			t.Errorf("SimplifyMesh(%+v) err = %v, want ErrInvalidSimplifyOptions", opts, err)
		}
	}
	if _, err := render3d.SimplifyMesh(render3d.Mesh{}, render3d.SimplifyOptions{Ratio: 0.5}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("empty mesh err = %v, want ErrInvalidMesh", err)
	}

	// Ratio == 1 keeps triangle count unchanged.
	same, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 1})
	if err != nil {
		t.Fatalf("Ratio=1: %v", err)
	}
	if triCount(same) != triCount(src) {
		t.Errorf("Ratio=1 changed tri count: %d -> %d", triCount(src), triCount(same))
	}

	// TargetTriangles takes precedence.
	byTarget, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{TargetTriangles: 20})
	if err != nil {
		t.Fatalf("TargetTriangles=20: %v", err)
	}
	if triCount(byTarget) > 20 || triCount(byTarget) < 18 {
		t.Errorf("TargetTriangles=20 produced %d tris", triCount(byTarget))
	}

	// Non-indexed input simplifies cleanly.
	nonIdx := render3d.Mesh{}
	for _, idx := range src.Indices {
		nonIdx.Positions = append(nonIdx.Positions, src.Positions[idx])
		nonIdx.Normals = append(nonIdx.Normals, src.Normals[idx])
		nonIdx.UVs = append(nonIdx.UVs, src.UVs[idx])
	}
	outNonIdx, err := render3d.SimplifyMesh(nonIdx, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("non-indexed SimplifyMesh: %v", err)
	}
	if triCount(outNonIdx) > triCount(src)/3 {
		t.Errorf("non-indexed simplification produced %d tris from %d", triCount(outNonIdx), triCount(src))
	}
}

func TestSimplifyMeshLinearColorsPrecisionSeamsAndDeterminism(t *testing.T) {
	// 1. Passthrough (Ratio == 1) preserves LinearColors bit-for-bit and clones the slice.
	plane := makeSubdividedPlane(8)
	plane.LinearColors = make([]math3d.Vec4, len(plane.Positions))
	linearColorAt := func(p math3d.Vec3) math3d.Vec4 {
		// Linearly varying sub-8-bit and HDR channels + fractional alpha so any 8-bit quantization fails immediately.
		u := (p.X + 0.5)
		v := (p.Z + 0.5)
		return math3d.Vec4{
			X: 0.001 + 0.002*u,
			Y: 0.0005 + 0.0015*v,
			Z: 1.25 + 1.5*u,
			W: 0.123456 + 0.5*v,
		}
	}
	for i, p := range plane.Positions {
		plane.LinearColors[i] = linearColorAt(p)
	}
	same, err := render3d.SimplifyMesh(plane, render3d.SimplifyOptions{Ratio: 1})
	if err != nil {
		t.Fatalf("Ratio=1 SimplifyMesh: %v", err)
	}
	if !reflect.DeepEqual(same.LinearColors, plane.LinearColors) {
		t.Fatal("Ratio=1 did not preserve LinearColors bit-for-bit")
	}
	same.LinearColors[0].X = 99
	if plane.LinearColors[0].X == 99 {
		t.Fatal("Ratio=1 aliased input LinearColors slice")
	}

	// 2. Simplifying a linear gradient preserves float32 precision across collapses (no 8-bit quantization).
	gradOut, err := render3d.SimplifyMesh(plane, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("gradient SimplifyMesh: %v", err)
	}
	if len(gradOut.LinearColors) != len(gradOut.Positions) {
		t.Fatalf("LinearColors len = %d, want %d", len(gradOut.LinearColors), len(gradOut.Positions))
	}
	if triCount(gradOut) >= triCount(plane)/2 {
		t.Fatalf("expected simplification, got %d tris from %d", triCount(gradOut), triCount(plane))
	}
	for i, p := range gradOut.Positions {
		want := linearColorAt(p)
		got := gradOut.LinearColors[i]
		if !got.ApproxEqual(want, 1e-5) {
			t.Fatalf("vertex %d at %v: LinearColor = %v, want %v (within 1e-5)", i, p, got, want)
		}
	}

	// 3. Constant high-precision linear color survives sphere edge collapses exactly.
	sphere := makeUVSphere(24, 16, 1.0)
	constCol := math3d.Vec4{X: 0.001234, Y: 0.000567, Z: 2.345678, W: 0.432109}
	sphere.LinearColors = make([]math3d.Vec4, len(sphere.Positions))
	for i := range sphere.LinearColors {
		sphere.LinearColors[i] = constCol
	}
	sphereOutA, err := render3d.SimplifyMesh(sphere, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("sphere SimplifyMesh A: %v", err)
	}
	sphereOutB, err := render3d.SimplifyMesh(sphere, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("sphere SimplifyMesh B: %v", err)
	}
	if !reflect.DeepEqual(sphereOutA, sphereOutB) {
		t.Fatal("SimplifyMesh with LinearColors is not deterministic")
	}
	if len(sphereOutA.LinearColors) != len(sphereOutA.Positions) {
		t.Fatalf("sphere LinearColors len = %d, want %d", len(sphereOutA.LinearColors), len(sphereOutA.Positions))
	}
	for i, got := range sphereOutA.LinearColors {
		if got != constCol {
			t.Fatalf("sphere vertex %d constant LinearColor changed: got %v, want %v", i, got, constCol)
		}
	}

	// 4. Hard LinearColors seam along X == 0 stays split with zero bleeding across sides.
	leftCol := math3d.Vec4{X: 0.001111, Y: 0.002222, Z: 0.003333, W: 0.9}
	rightCol := math3d.Vec4{X: 1.8, Y: 0.004444, Z: 0.75, W: 0.35}
	var seam render3d.Mesh
	const divs = 6
	addHalf := func(xStart, xEnd float32, col math3d.Vec4) {
		base := uint32(len(seam.Positions))
		stride := divs + 1
		for iz := 0; iz <= divs; iz++ {
			z := -0.5 + float32(iz)/float32(divs)
			for ix := 0; ix <= divs; ix++ {
				x := xStart + (xEnd-xStart)*float32(ix)/float32(divs)
				seam.Positions = append(seam.Positions, math3d.Vec3{X: x, Y: 0, Z: z})
				seam.Normals = append(seam.Normals, math3d.Vec3Up())
				seam.LinearColors = append(seam.LinearColors, col)
			}
		}
		for iz := range divs {
			for ix := range divs {
				a := base + uint32(iz*stride+ix)
				b := a + 1
				c := a + uint32(stride)
				d := c + 1
				seam.Indices = append(seam.Indices, a, c, b, b, c, d)
			}
		}
	}
	addHalf(-0.5, 0.0, leftCol)
	addHalf(0.0, 0.5, rightCol)
	seamOut, err := render3d.SimplifyMesh(seam, render3d.SimplifyOptions{Ratio: 0.3})
	if err != nil {
		t.Fatalf("seam SimplifyMesh: %v", err)
	}
	if triCount(seamOut) >= triCount(seam)/2 {
		t.Fatalf("expected seam mesh simplification, got %d from %d tris", triCount(seamOut), triCount(seam))
	}
	for ti := 0; ti < len(seamOut.Indices); ti += 3 {
		i0, i1, i2 := seamOut.Indices[ti], seamOut.Indices[ti+1], seamOut.Indices[ti+2]
		cx := (seamOut.Positions[i0].X + seamOut.Positions[i1].X + seamOut.Positions[i2].X) / 3
		want := leftCol
		if cx > 0 {
			want = rightCol
		}
		for _, vi := range [3]uint32{i0, i1, i2} {
			if seamOut.LinearColors[vi] != want {
				t.Fatalf("seam tri %d (cx=%v) vertex %d LinearColor = %v, want %v", ti/3, cx, vi, seamOut.LinearColors[vi], want)
			}
		}
	}

	// 5. Validation rejects mismatched length and non-finite LinearColors.
	badLen := plane
	badLen.LinearColors = []math3d.Vec4{constCol}
	if _, err := render3d.SimplifyMesh(badLen, render3d.SimplifyOptions{Ratio: 0.5}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("bad LinearColors length err = %v, want ErrInvalidMesh", err)
	}
	badNaN := plane
	badNaN.LinearColors = append([]math3d.Vec4(nil), plane.LinearColors...)
	badNaN.LinearColors[0].Y = float32(math.NaN())
	if _, err := render3d.SimplifyMesh(badNaN, render3d.SimplifyOptions{Ratio: 0.5}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("NaN LinearColors err = %v, want ErrInvalidMesh", err)
	}
}

// BenchmarkSimplifyMesh100k simplifies a ~100k-triangle UV sphere to 25% of its triangles.
func BenchmarkSimplifyMesh100k(b *testing.B) {
	src := makeUVSphere(224, 224, 1.0)
	if n := triCount(src); n < 99000 {
		b.Fatalf("benchmark setup: %d tris, want >= 99000", n)
	}
	opts := render3d.SimplifyOptions{Ratio: 0.25}
	b.ResetTimer()
	for range b.N {
		out, err := render3d.SimplifyMesh(src, opts)
		if err != nil {
			b.Fatal(err)
		}
		if triCount(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

// BenchmarkSimplifyMeshDense measures dense-mesh decimation scaling across CPU cores (run with -cpu=1,4,8,...).
func BenchmarkSimplifyMeshDense(b *testing.B) {
	cases := []struct {
		name  string
		segs  int
		rings int
		ratio float32
	}{
		{"100k_to_25k", 224, 224, 0.25},
		{"300k_to_30k", 388, 388, 0.10},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			src := makeUVSphere(tc.segs, tc.rings, 1.0)
			opts := render3d.SimplifyOptions{Ratio: tc.ratio}
			b.ResetTimer()
			for range b.N {
				out, err := render3d.SimplifyMesh(src, opts)
				if err != nil {
					b.Fatal(err)
				}
				if triCount(out) == 0 {
					b.Fatal("empty output")
				}
			}
		})
	}
}

// TestSimplifySkinnedMeshCarriesLinearColors checks that SimplifySkinnedMesh interpolates LinearColors exactly as SimplifyMesh does for the same geometry under uniform skinning, keeps sub-8-bit and HDR values, and clones them on a passthrough.
func TestSimplifySkinnedMeshCarriesLinearColors(t *testing.T) {
	src := makeUVSphere(32, 24, 1.0)
	n := len(src.Positions)
	src.LinearColors = make([]math3d.Vec4, n)
	for i, p := range src.Positions {
		src.LinearColors[i] = math3d.Vec4{X: 0.0005 + 0.001*(p.X+1), Y: 2 + p.Y, Z: 0.5 + 0.5*p.Z, W: 1}
	}
	joints := make([][4]uint16, n)
	weights := make([]math3d.Vec4, n)
	for i := range n {
		joints[i] = [4]uint16{1, 2, 0, 0}
		weights[i] = math3d.Vec4{X: 0.6, Y: 0.4}
	}
	sm := render3d.SkinnedMesh{
		Positions:    src.Positions,
		Normals:      src.Normals,
		UVs:          src.UVs,
		LinearColors: src.LinearColors,
		Indices:      src.Indices,
		Joints:       joints,
		Weights:      weights,
		JointCount:   3,
	}
	opts := render3d.SimplifyOptions{Ratio: 0.25}
	want, err := render3d.SimplifyMesh(src, opts)
	if err != nil {
		t.Fatalf("SimplifyMesh: %v", err)
	}
	got, err := render3d.SimplifySkinnedMesh(sm, opts)
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh: %v", err)
	}
	if len(want.LinearColors) == 0 || len(want.LinearColors) != len(want.Positions) {
		t.Fatalf("SimplifyMesh LinearColors = %d for %d positions", len(want.LinearColors), len(want.Positions))
	}
	if !slices.Equal(got.Positions, want.Positions) || !slices.Equal(got.Indices, want.Indices) {
		t.Fatal("uniform skinned geometry differs from SimplifyMesh")
	}
	if !slices.Equal(got.LinearColors, want.LinearColors) {
		t.Fatal("SimplifySkinnedMesh LinearColors differ from SimplifyMesh")
	}
	if len(got.Colors) != 0 {
		t.Fatalf("Colors = %d, want none when the input had only LinearColors", len(got.Colors))
	}
	hdr := false
	for _, c := range got.LinearColors {
		if c.Y > 1 {
			hdr = true
		}
	}
	if !hdr {
		t.Fatal("HDR linear colors were clamped")
	}

	same, err := render3d.SimplifySkinnedMesh(sm, render3d.SimplifyOptions{Ratio: 1})
	if err != nil {
		t.Fatalf("SimplifySkinnedMesh passthrough: %v", err)
	}
	if !slices.Equal(same.LinearColors, sm.LinearColors) {
		t.Fatal("passthrough changed LinearColors")
	}
	if len(same.LinearColors) > 0 && &same.LinearColors[0] == &sm.LinearColors[0] {
		t.Fatal("passthrough shares the input's LinearColors")
	}

	bad := sm
	bad.LinearColors = sm.LinearColors[:1]
	if _, err := render3d.SimplifySkinnedMesh(bad, opts); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("mismatched LinearColors err = %v, want ErrInvalidMesh", err)
	}
}

func TestSimplifyMeshCarriesCustomAttributes(t *testing.T) {
	plane := withCustomMask(makeSubdividedPlane(8))

	// Ratio 1 returns the input's custom attributes bit for bit, in a copy.
	same, err := render3d.SimplifyMesh(plane, render3d.SimplifyOptions{Ratio: 1})
	if err != nil {
		t.Fatalf("Ratio=1 SimplifyMesh: %v", err)
	}
	if !reflect.DeepEqual(same.Custom, plane.Custom) {
		t.Fatal("Ratio=1 did not keep the custom attributes bit for bit")
	}
	same.Custom["_MASK"].Data[0] = 99
	if plane.Custom["_MASK"].Data[0] == 99 {
		t.Fatal("Ratio=1 aliased the input's custom attribute data")
	}

	// A linear gradient stays linear across collapses, in range, and exact at vertices that kept an input position.
	out, err := render3d.SimplifyMesh(plane, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("gradient SimplifyMesh: %v", err)
	}
	if triCount(out) >= triCount(plane)/2 {
		t.Fatalf("expected simplification, got %d tris from %d", triCount(out), triCount(plane))
	}
	checkCustomCarried(t, plane, out)
	inputAt := make(map[math3d.Vec3]int, len(plane.Positions))
	for i, p := range plane.Positions {
		inputAt[p] = i
	}
	kept := 0
	for i, p := range out.Positions {
		mask, wind := customMask(p)
		got := out.Custom["_MASK"].Data[i*4 : i*4+4]
		for c := range 4 {
			if !(math.Abs(float64(got[c]-mask[c])) <= 1e-5) {
				t.Fatalf("vertex %d at %v: _MASK = %v, want %v (within 1e-5)", i, p, got, mask)
			}
		}
		if w := out.Custom["_WIND"].Data[i]; !(math.Abs(float64(w-wind)) <= 1e-5) {
			t.Fatalf("vertex %d at %v: _WIND = %v, want %v (within 1e-5)", i, p, w, wind)
		}
		src, ok := inputAt[p]
		if !ok {
			continue
		}
		kept++
		if want := plane.Custom["_MASK"].Data[src*4 : src*4+4]; !slices.Equal(got, want) {
			t.Fatalf("vertex %d kept input position %v but _MASK = %v, want exactly %v", i, p, got, want)
		}
	}
	if kept == 0 {
		t.Fatal("no output vertex kept an input position")
	}

	// Output is deterministic.
	sphere := makeUVSphere(24, 16, 1)
	sphereMask := render3d.VertexAttribute{Format: render3d.VertexAttributeUnorm16, Components: 2}
	for _, p := range sphere.Positions {
		sphereMask.Data = append(sphereMask.Data, min(max((p.Y+1)/2, 0), 1), min(max((p.X+1)/2, 0), 1))
	}
	sphere.Custom = map[string]render3d.VertexAttribute{"_MASK": sphereMask}
	a, err := render3d.SimplifyMesh(sphere, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("sphere SimplifyMesh: %v", err)
	}
	b, err := render3d.SimplifyMesh(sphere, render3d.SimplifyOptions{Ratio: 0.25})
	if err != nil {
		t.Fatalf("sphere SimplifyMesh again: %v", err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("SimplifyMesh with custom attributes is not deterministic")
	}
	checkCustomCarried(t, sphere, a)

	// A hard _MASK seam along X == 0 on a mesh with no other split attribute stays split, with no bleeding across it.
	left := []float32{0.001111, 0.25, 1.5, 0.9}
	right := []float32{0.75, 0.004444, -0.5, 0.35}
	var seam render3d.Mesh
	mask := render3d.VertexAttribute{Components: 4}
	const divs = 6
	addHalf := func(xStart, xEnd float32, value []float32) {
		base := uint32(len(seam.Positions))
		stride := divs + 1
		for iz := 0; iz <= divs; iz++ {
			z := -0.5 + float32(iz)/float32(divs)
			for ix := 0; ix <= divs; ix++ {
				x := xStart + (xEnd-xStart)*float32(ix)/float32(divs)
				seam.Positions = append(seam.Positions, math3d.Vec3{X: x, Z: z})
				seam.Normals = append(seam.Normals, math3d.Vec3Up())
				mask.Data = append(mask.Data, value...)
			}
		}
		for iz := range divs {
			for ix := range divs {
				a := base + uint32(iz*stride+ix)
				c := a + uint32(stride)
				seam.Indices = append(seam.Indices, a, c, a+1, a+1, c, c+1)
			}
		}
	}
	addHalf(-0.5, 0, left)
	addHalf(0, 0.5, right)
	seam.Custom = map[string]render3d.VertexAttribute{"_MASK": mask}
	seamOut, err := render3d.SimplifyMesh(seam, render3d.SimplifyOptions{Ratio: 0.3})
	if err != nil {
		t.Fatalf("seam SimplifyMesh: %v", err)
	}
	if triCount(seamOut) >= triCount(seam)/2 {
		t.Fatalf("expected seam mesh simplification, got %d from %d tris", triCount(seamOut), triCount(seam))
	}
	checkCustomCarried(t, seam, seamOut)
	for ti := 0; ti < len(seamOut.Indices); ti += 3 {
		i0, i1, i2 := seamOut.Indices[ti], seamOut.Indices[ti+1], seamOut.Indices[ti+2]
		want := left
		if (seamOut.Positions[i0].X+seamOut.Positions[i1].X+seamOut.Positions[i2].X)/3 > 0 {
			want = right
		}
		for _, v := range [3]uint32{i0, i1, i2} {
			if got := seamOut.Custom["_MASK"].Data[v*4 : v*4+4]; !slices.Equal(got, want) {
				t.Fatalf("seam triangle %d vertex %d _MASK = %v, want %v (bleed across seam)", ti/3, v, got, want)
			}
		}
	}
}

type borderPosKey [3]uint32

func makeBorderPosKey(p math3d.Vec3) borderPosKey {
	norm := func(f float32) uint32 {
		if f == 0 {
			return 0
		}
		return math.Float32bits(f)
	}
	return borderPosKey{norm(p.X), norm(p.Y), norm(p.Z)}
}

type borderEdgeKey struct {
	a, b borderPosKey
}

func makeBorderEdgeKey(a, b borderPosKey) borderEdgeKey {
	for i := range 3 {
		if a[i] < b[i] {
			return borderEdgeKey{a: a, b: b}
		}
		if a[i] > b[i] {
			return borderEdgeKey{a: b, b: a}
		}
	}
	return borderEdgeKey{a: a, b: b}
}

func collectOpenBorders(m render3d.Mesh) (map[borderPosKey]struct{}, map[borderEdgeKey]struct{}) {
	edgeCounts := make(map[borderEdgeKey]int, len(m.Indices))
	for i := 0; i+2 < len(m.Indices); i += 3 {
		tri := [3]borderPosKey{
			makeBorderPosKey(m.Positions[m.Indices[i]]),
			makeBorderPosKey(m.Positions[m.Indices[i+1]]),
			makeBorderPosKey(m.Positions[m.Indices[i+2]]),
		}
		for k := range 3 {
			edgeCounts[makeBorderEdgeKey(tri[k], tri[(k+1)%3])]++
		}
	}
	verts := make(map[borderPosKey]struct{})
	edges := make(map[borderEdgeKey]struct{})
	for e, c := range edgeCounts {
		if c == 1 {
			edges[e] = struct{}{}
			verts[e.a] = struct{}{}
			verts[e.b] = struct{}{}
		}
	}
	return verts, edges
}

func makeSubdividedPlaneWithHole(subdiv, holeMin, holeMax int) render3d.Mesh {
	var m render3d.Mesh
	stride := subdiv + 1
	up := math3d.Vec3{Y: 1}
	for iz := 0; iz <= subdiv; iz++ {
		fz := float32(iz) / float32(subdiv)
		for ix := 0; ix <= subdiv; ix++ {
			fx := float32(ix) / float32(subdiv)
			m.Positions = append(m.Positions, math3d.Vec3{X: fx - 0.5, Z: fz - 0.5})
			m.Normals = append(m.Normals, up)
			m.UVs = append(m.UVs, math3d.Vec2{X: fx, Y: fz})
		}
	}
	for iz := 0; iz < subdiv; iz++ {
		for ix := 0; ix < subdiv; ix++ {
			if ix >= holeMin && ix < holeMax && iz >= holeMin && iz < holeMax {
				continue
			}
			tl := uint32(iz*stride + ix)
			tr := uint32(iz*stride + ix + 1)
			bl := uint32((iz+1)*stride + ix)
			br := uint32((iz+1)*stride + ix + 1)
			m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
		}
	}
	return m
}

func assertOpenBordersUnchanged(t *testing.T, label string, src, out render3d.Mesh) {
	t.Helper()
	srcVerts, srcEdges := collectOpenBorders(src)
	outVerts, outEdges := collectOpenBorders(out)
	if len(outVerts) != len(srcVerts) {
		t.Fatalf("%s: open-border vertex count = %d, want %d", label, len(outVerts), len(srcVerts))
	}
	for v := range srcVerts {
		if _, ok := outVerts[v]; !ok {
			t.Fatalf("%s: input open-border vertex %v missing or moved in output", label, v)
		}
	}
	if len(outEdges) != len(srcEdges) {
		t.Fatalf("%s: open-border edge count = %d, want %d", label, len(outEdges), len(srcEdges))
	}
	for e := range srcEdges {
		if _, ok := outEdges[e]; !ok {
			t.Fatalf("%s: input open-border edge %v missing or split in output", label, e)
		}
	}
}

// TestSimplifyMeshLockBorder verifies that LockBorder keeps every open-border vertex and edge intact on a grid patch and a mesh with an interior hole, preserves byte-identical default behavior when false, and validates cleanly with Ratio, TargetTriangles, and MaxError.
func TestSimplifyMeshLockBorder(t *testing.T) {
	t.Run("grid_patch_ratios", func(t *testing.T) {
		src := makeSubdividedPlane(16)
		for _, ratio := range []float32{0.5, 0.25, 0.1, 0.01} {
			out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{
				Ratio:      ratio,
				LockBorder: true,
			})
			if err != nil {
				t.Fatalf("ratio=%v: SimplifyMesh: %v", ratio, err)
			}
			if triCount(out) >= triCount(src) {
				t.Fatalf("ratio=%v: expected interior simplification, got %d from %d", ratio, triCount(out), triCount(src))
			}
			assertOpenBordersUnchanged(t, "grid_patch", src, out)
		}
	})

	t.Run("mesh_with_hole", func(t *testing.T) {
		src := makeSubdividedPlaneWithHole(16, 6, 10)
		// Outer perimeter has 64 edges and inner 4x4 hole perimeter has 16 edges (80 total).
		srcVerts, srcEdges := collectOpenBorders(src)
		if len(srcVerts) != 80 || len(srcEdges) != 80 {
			t.Fatalf("setup: expected 80 border verts/edges, got %d/%d", len(srcVerts), len(srcEdges))
		}
		for _, ratio := range []float32{0.5, 0.2, 0.05} {
			out, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{
				Ratio:      ratio,
				LockBorder: true,
			})
			if err != nil {
				t.Fatalf("ratio=%v: SimplifyMesh: %v", ratio, err)
			}
			if triCount(out) >= triCount(src) {
				t.Fatalf("ratio=%v: expected interior simplification, got %d from %d", ratio, triCount(out), triCount(src))
			}
			assertOpenBordersUnchanged(t, "mesh_with_hole", src, out)
		}
	})

	t.Run("lock_border_false_regression", func(t *testing.T) {
		src := makeSubdividedPlane(16)
		a, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 0.05})
		if err != nil {
			t.Fatalf("default SimplifyMesh: %v", err)
		}
		b, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{Ratio: 0.05, LockBorder: false})
		if err != nil {
			t.Fatalf("LockBorder=false SimplifyMesh: %v", err)
		}
		if !bytes.Equal(a.AppendVertexData(nil), b.AppendVertexData(nil)) {
			t.Fatal("LockBorder=false vertex data differs from default")
		}
		if !bytes.Equal(a.AppendIndexData(nil), b.AppendIndexData(nil)) {
			t.Fatal("LockBorder=false index data differs from default")
		}
		srcVerts, _ := collectOpenBorders(src)
		unlockedVerts, _ := collectOpenBorders(a)
		if len(unlockedVerts) >= len(srcVerts) {
			t.Fatalf("expected LockBorder=false to collapse along border, got %d border verts from %d", len(unlockedVerts), len(srcVerts))
		}
	})

	t.Run("validate_and_option_combinations", func(t *testing.T) {
		valid := []render3d.SimplifyOptions{
			{Ratio: 0.5, LockBorder: true},
			{TargetTriangles: 100, LockBorder: true},
			{Ratio: 0.5, MaxError: 0.01, LockBorder: true},
			{TargetTriangles: 100, MaxError: 0.01, LockBorder: true},
		}
		for _, opts := range valid {
			if err := opts.Validate(); err != nil {
				t.Errorf("Validate(%+v) = %v, want nil", opts, err)
			}
		}
		invalid := []render3d.SimplifyOptions{
			{LockBorder: true},
			{Ratio: -0.1, LockBorder: true},
			{Ratio: 0.5, MaxError: -0.1, LockBorder: true},
		}
		for _, opts := range invalid {
			if err := opts.Validate(); !errors.Is(err, render3d.ErrInvalidSimplifyOptions) {
				t.Errorf("Validate(%+v) = %v, want ErrInvalidSimplifyOptions", opts, err)
			}
		}

		// End-to-end check with TargetTriangles and MaxError on a wavy patch.
		wavy := makeSubdividedPlane(16)
		for i, p := range wavy.Positions {
			wavy.Positions[i].Y = 0.05 * float32(math.Sin(float64(p.X)*math.Pi)*math.Cos(float64(p.Z)*math.Pi))
		}
		for _, opts := range []render3d.SimplifyOptions{
			{TargetTriangles: 120, LockBorder: true},
			{Ratio: 0.25, MaxError: 0.01, LockBorder: true},
		} {
			out, err := render3d.SimplifyMesh(wavy, opts)
			if err != nil {
				t.Fatalf("SimplifyMesh(%+v): %v", opts, err)
			}
			assertOpenBordersUnchanged(t, "wavy", wavy, out)
		}
	})
}
