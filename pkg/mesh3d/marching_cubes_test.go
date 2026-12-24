package mesh3d_test

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func sampleFieldGrid(nx, ny, nz int, bounds math3d.AABB, fn func(p math3d.Vec3) float32) []float32 {
	out := make([]float32, nx*ny*nz)
	size := bounds.Max.Sub(bounds.Min)
	dx := size.X / float32(nx-1)
	dy := size.Y / float32(ny-1)
	dz := size.Z / float32(nz-1)
	for k := range nz {
		z := bounds.Min.Z + float32(k)*dz
		for j := range ny {
			y := bounds.Min.Y + float32(j)*dy
			for i := range nx {
				x := bounds.Min.X + float32(i)*dx
				out[i+nx*(j+ny*k)] = fn(math3d.Vec3{X: x, Y: y, Z: z})
			}
		}
	}
	return out
}

type meshStats struct {
	verts         int
	tris          int
	undirectedE   int
	euler         int
	boundaryE     int
	nonManifoldE  int
	degenerateTri int
	area          float64
	volume        float64
}

func inspectManifold(t *testing.T, m mesh3d.Mesh) meshStats {
	t.Helper()
	if err := m.Validate(); err != nil {
		t.Fatalf("Mesh.Validate failed: %v", err)
	}
	type dirEdge struct{ a, b uint32 }
	type undirEdge struct{ a, b uint32 }

	dirCounts := make(map[dirEdge]int)
	undir := make(map[undirEdge]struct{})
	usedVerts := make(map[uint32]struct{})

	st := meshStats{verts: len(m.Positions)}
	triCount := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		triCount = len(m.Indices) / 3
	}
	st.tris = triCount

	for ti := range triCount {
		var i0, i1, i2 uint32
		if len(m.Indices) > 0 {
			i0, i1, i2 = m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
		} else {
			i0, i1, i2 = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
		}
		usedVerts[i0] = struct{}{}
		usedVerts[i1] = struct{}{}
		usedVerts[i2] = struct{}{}

		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		ax, ay, az := float64(p0.X), float64(p0.Y), float64(p0.Z)
		bx, by, bz := float64(p1.X), float64(p1.Y), float64(p1.Z)
		cx, cy, cz := float64(p2.X), float64(p2.Y), float64(p2.Z)

		e1x, e1y, e1z := bx-ax, by-ay, bz-az
		e2x, e2y, e2z := cx-ax, cy-ay, cz-az
		crx := e1y*e2z - e1z*e2y
		cry := e1z*e2x - e1x*e2z
		crz := e1x*e2y - e1y*e2x
		area := 0.5 * math.Sqrt(crx*crx+cry*cry+crz*crz)
		if area <= 0 || math.IsNaN(area) {
			st.degenerateTri++
		}
		st.area += area
		// Signed tetrahedron volume (1/6) p0 · (p1 × p2).
		cpx := by*cz - bz*cy
		cpy := bz*cx - bx*cz
		cpz := bx*cy - by*cx
		st.volume += (ax*cpx + ay*cpy + az*cpz) / 6.0

		if len(m.Indices) > 0 {
			for _, e := range [3]dirEdge{{i0, i1}, {i1, i2}, {i2, i0}} {
				dirCounts[e]++
				u, v := e.a, e.b
				if u > v {
					u, v = v, u
				}
				undir[undirEdge{u, v}] = struct{}{}
			}
		}
	}

	if len(m.Indices) > 0 {
		for e, c := range dirCounts {
			if c > 1 {
				st.nonManifoldE++
			}
			twin := dirCounts[dirEdge{e.b, e.a}]
			if twin == 0 {
				st.boundaryE++
			} else if twin > 1 {
				st.nonManifoldE++
			}
		}
		st.undirectedE = len(undir)
		st.euler = len(usedVerts) - st.undirectedE + st.tris
	}
	return st
}

func connectedComponents(m mesh3d.Mesh) int {
	n := len(m.Positions)
	if n == 0 {
		return 0
	}
	adj := make([][]uint32, n)
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		adj[a] = append(adj[a], b, c)
		adj[b] = append(adj[b], a, c)
		adj[c] = append(adj[c], a, b)
	}
	seen := make([]bool, n)
	comps := 0
	queue := make([]uint32, 0, n)
	for v := range n {
		if seen[v] || len(adj[v]) == 0 {
			continue
		}
		comps++
		seen[v] = true
		queue = append(queue[:0], uint32(v))
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, nb := range adj[cur] {
				if !seen[nb] {
					seen[nb] = true
					queue = append(queue, nb)
				}
			}
		}
	}
	return comps
}

func TestMarchingCubesSphereSDF(t *testing.T) {
	const (
		n      = 33
		radius = float32(0.75)
	)
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: -1.2, Y: -1.2, Z: -1.2},
		Max: math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2},
	}
	values := sampleFieldGrid(n, n, n, bounds, func(p math3d.Vec3) float32 {
		return p.Len() - radius
	})

	var mc mesh3d.MarchingCubes
	m, err := mc.Extract(n, n, n, values, bounds, mesh3d.MarchingCubesOptions{GenerateUVs: true})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	st := inspectManifold(t, m)
	if st.boundaryE != 0 || st.nonManifoldE != 0 {
		t.Fatalf("sphere mesh is not a closed watertight manifold: boundary=%d nonManifold=%d", st.boundaryE, st.nonManifoldE)
	}
	if st.degenerateTri != 0 {
		t.Fatalf("sphere mesh has %d degenerate triangles", st.degenerateTri)
	}
	if st.euler != 2 {
		t.Fatalf("sphere Euler characteristic V-E+F = %d, want 2 (V=%d E=%d F=%d)", st.euler, st.verts, st.undirectedE, st.tris)
	}

	cellSize := float64(bounds.Max.X-bounds.Min.X) / float64(n-1)
	radTol := cellSize * 0.5
	for i, p := range m.Positions {
		r := float64(p.Len())
		if !(math.Abs(r-float64(radius)) <= radTol) {
			t.Fatalf("vertex %d radius %.5f deviates from %.5f by more than %.5f", i, r, radius, radTol)
		}
		nrm := m.Normals[i]
		nLen := float64(nrm.Len())
		if !(math.Abs(nLen-1.0) <= 1e-4) {
			t.Fatalf("vertex %d normal length %.6f, want 1", i, nLen)
		}
		outDot := nrm.Dot(p.Norm())
		if !(outDot > 0.98) {
			t.Fatalf("vertex %d outward normal alignment %.5f <= 0.98 (pos=%v nrm=%v)", i, outDot, p, nrm)
		}
		uv := m.UVs[i]
		if !(uv.X >= -1e-5) || !(uv.X <= 1+1e-5) || !(uv.Y >= -1e-5) || !(uv.Y <= 1+1e-5) {
			t.Fatalf("vertex %d UV %v out of [0, 1]", i, uv)
		}
	}

	for ti := 0; ti+2 < len(m.Indices); ti += 3 {
		p0 := m.Positions[m.Indices[ti]]
		p1 := m.Positions[m.Indices[ti+1]]
		p2 := m.Positions[m.Indices[ti+2]]
		fn := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		cen := p0.Add(p1).Add(p2).Scale(1.0 / 3.0).Norm()
		if dot := fn.Dot(cen); !(dot > 0.85) {
			t.Fatalf("triangle %d geometric normal dot radial = %.4f <= 0.85", ti/3, dot)
		}
	}

	wantArea := 4 * math.Pi * float64(radius) * float64(radius)
	wantVol := (4.0 / 3.0) * math.Pi * float64(radius) * float64(radius) * float64(radius)
	if rel := math.Abs(st.area-wantArea) / wantArea; !(rel <= 0.02) {
		t.Fatalf("sphere area %.5f differs from 4*pi*r^2 = %.5f by %.2f%%", st.area, wantArea, rel*100)
	}
	if rel := math.Abs(st.volume-wantVol) / wantVol; !(rel <= 0.02) {
		t.Fatalf("sphere volume %.5f differs from 4/3*pi*r^3 = %.5f by %.2f%%", st.volume, wantVol, rel*100)
	}
}

func TestMarchingCubesTorusGyroidAndRandomWatertight(t *testing.T) {
	var mc mesh3d.MarchingCubes

	t.Run("torus", func(t *testing.T) {
		const (
			n  = 33
			R  = 0.65
			r0 = 0.25
		)
		bounds := math3d.AABB{
			Min: math3d.Vec3{X: -1.2, Y: -0.6, Z: -1.2},
			Max: math3d.Vec3{X: 1.2, Y: 0.6, Z: 1.2},
		}
		values := sampleFieldGrid(n, 21, n, bounds, func(p math3d.Vec3) float32 {
			q := math.Hypot(float64(p.X), float64(p.Z)) - R
			return float32(math.Hypot(q, float64(p.Y)) - r0)
		})
		m, err := mc.Extract(n, 21, n, values, bounds, mesh3d.MarchingCubesOptions{})
		if err != nil {
			t.Fatalf("Extract torus: %v", err)
		}
		st := inspectManifold(t, m)
		if st.boundaryE != 0 || st.nonManifoldE != 0 {
			t.Fatalf("torus not watertight: boundary=%d nonManifold=%d", st.boundaryE, st.nonManifoldE)
		}
		if st.euler != 0 {
			t.Fatalf("torus Euler characteristic = %d, want 0", st.euler)
		}
		wantVol := 2 * math.Pi * math.Pi * R * r0 * r0
		if rel := math.Abs(st.volume-wantVol) / wantVol; !(rel <= 0.05) {
			t.Fatalf("torus volume %.5f vs analytical %.5f (%.2f%%)", st.volume, wantVol, rel*100)
		}
	})

	t.Run("gyroid_in_sphere", func(t *testing.T) {
		const n = 25
		bounds := math3d.AABB{
			Min: math3d.Vec3{X: -3, Y: -3, Z: -3},
			Max: math3d.Vec3{X: 3, Y: 3, Z: 3},
		}
		values := sampleFieldGrid(n, n, n, bounds, func(p math3d.Vec3) float32 {
			x, y, z := float64(p.X), float64(p.Y), float64(p.Z)
			gyroid := math.Sin(x)*math.Cos(y) + math.Sin(y)*math.Cos(z) + math.Sin(z)*math.Cos(x)
			sphere := float64(p.Len()) - 2.3
			return float32(max(gyroid, sphere))
		})
		m, err := mc.Extract(n, n, n, values, bounds, mesh3d.MarchingCubesOptions{})
		if err != nil {
			t.Fatalf("Extract gyroid: %v", err)
		}
		st := inspectManifold(t, m)
		if st.boundaryE != 0 || st.nonManifoldE != 0 || st.degenerateTri != 0 {
			t.Fatalf("gyroid not watertight: boundary=%d nonManifold=%d degen=%d", st.boundaryE, st.nonManifoldE, st.degenerateTri)
		}
		if !(st.volume > 0) {
			t.Fatalf("gyroid signed volume %.5f <= 0 (inverted winding)", st.volume)
		}
	})

	t.Run("random_padded_grid_all_saddle_cases", func(t *testing.T) {
		// Random interior signs wrapped by a positive exterior shell exercise every
		// ambiguous/complementary face pairing and verify zero holes.
		const n = 14
		rng := rand.New(rand.NewPCG(4317, 99))
		values := make([]float32, n*n*n)
		for k := range n {
			for j := range n {
				for i := range n {
					v := float32(1.0)
					if i > 0 && i < n-1 && j > 0 && j < n-1 && k > 0 && k < n-1 {
						v = rng.Float32()*2 - 1
					}
					values[i+n*(j+n*k)] = v
				}
			}
		}
		bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		m, err := mc.Extract(n, n, n, values, bounds, mesh3d.MarchingCubesOptions{})
		if err != nil {
			t.Fatalf("Extract random grid: %v", err)
		}
		st := inspectManifold(t, m)
		if st.boundaryE != 0 || st.nonManifoldE != 0 || st.degenerateTri != 0 {
			t.Fatalf("random grid not watertight: boundary=%d nonManifold=%d degen=%d", st.boundaryE, st.nonManifoldE, st.degenerateTri)
		}
		if st.tris == 0 || !(st.volume > 0) {
			t.Fatalf("random grid produced tris=%d vol=%.5f, want positive closed volume", st.tris, st.volume)
		}
	})
}

func TestMarchingCubesSignConventionsAndIsoLevel(t *testing.T) {
	const (
		n = 21
		r = float32(0.7)
	)
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: -1.2, Z: -1.2}, Max: math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2}}
	sdf := sampleFieldGrid(n, n, n, bounds, func(p math3d.Vec3) float32 { return p.Len() - r })
	dist := sampleFieldGrid(n, n, n, bounds, func(p math3d.Vec3) float32 { return p.Len() })
	neg := sampleFieldGrid(n, n, n, bounds, func(p math3d.Vec3) float32 { return r - p.Len() })

	var mc mesh3d.MarchingCubes
	mSDF, err := mc.Extract(n, n, n, sdf, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 0, InsideGreater: false})
	if err != nil {
		t.Fatalf("Extract SDF: %v", err)
	}
	mIso, err := mc.Extract(n, n, n, dist, bounds, mesh3d.MarchingCubesOptions{IsoLevel: r, InsideGreater: false})
	if err != nil {
		t.Fatalf("Extract shifted IsoLevel: %v", err)
	}
	mGreater, err := mc.Extract(n, n, n, neg, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 0, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract InsideGreater: %v", err)
	}

	sSDF := inspectManifold(t, mSDF)
	sIso := inspectManifold(t, mIso)
	sGreater := inspectManifold(t, mGreater)
	if sSDF.tris != sIso.tris || sSDF.tris != sGreater.tris {
		t.Fatalf("triangle counts differ across equivalent sign/iso conventions: sdf=%d iso=%d greater=%d", sSDF.tris, sIso.tris, sGreater.tris)
	}
	if !(math.Abs(sSDF.volume-sGreater.volume) <= 1e-4) {
		t.Fatalf("volumes differ: sdf=%.5f greater=%.5f", sSDF.volume, sGreater.volume)
	}
	for i, p := range mGreater.Positions {
		if dot := mGreater.Normals[i].Dot(p.Norm()); !(dot > 0.97) {
			t.Fatalf("InsideGreater normal %d alignment %.4f <= 0.97", i, dot)
		}
	}
}

func TestMarchingCubesExactIsoNoDegenerateTriangles(t *testing.T) {
	var mc mesh3d.MarchingCubes

	// 1. Axis-aligned sphere where (±1,0,0), (0,±1,0), (0,0,±1) land on exact grid nodes with value == 0.
	bounds := math3d.AABB{Min: math3d.Vec3{X: -2, Y: -2, Z: -2}, Max: math3d.Vec3{X: 2, Y: 2, Z: 2}}
	sphereVals := sampleFieldGrid(9, 9, 9, bounds, func(p math3d.Vec3) float32 {
		return p.Len() - 1.0
	})
	mSphere, err := mc.Extract(9, 9, 9, sphereVals, bounds, mesh3d.MarchingCubesOptions{})
	if err != nil {
		t.Fatalf("Extract exact-iso sphere: %v", err)
	}
	st := inspectManifold(t, mSphere)
	if st.boundaryE != 0 || st.nonManifoldE != 0 || st.degenerateTri != 0 {
		t.Fatalf("exact-iso sphere failed manifold/degen check: %+v", st)
	}

	// 2. Diagonal plane x + y + z = 0 hitting many grid nodes at exact 0.
	planeVals := sampleFieldGrid(9, 9, 9, bounds, func(p math3d.Vec3) float32 {
		return p.X + p.Y + p.Z
	})
	mPlane, err := mc.Extract(9, 9, 9, planeVals, bounds, mesh3d.MarchingCubesOptions{})
	if err != nil {
		t.Fatalf("Extract exact-iso diagonal plane: %v", err)
	}
	stPlane := inspectManifold(t, mPlane)
	if stPlane.degenerateTri != 0 || stPlane.tris == 0 {
		t.Fatalf("exact-iso diagonal plane: tris=%d degen=%d", stPlane.tris, stPlane.degenerateTri)
	}
	wantDir := math3d.Vec3{X: 1, Y: 1, Z: 1}.Norm()
	for i, nrm := range mPlane.Normals {
		if dot := nrm.Dot(wantDir); !(dot >= 0.99) {
			t.Fatalf("plane normal %d = %v, want near %v (dot=%.4f)", i, nrm, wantDir, dot)
		}
	}
}

func TestMarchingCubesModesColorsNonUniformAndFallbackNormals(t *testing.T) {
	var mc mesh3d.MarchingCubes

	// Non-cubic grid on shifted, anisotropic bounds with linear colors along X.
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: 10, Y: -6, Z: 20},
		Max: math3d.Vec3{X: 14, Y: 2, Z: 24},
	}
	center := bounds.Center()
	nx, ny, nz := 17, 25, 13
	vals := sampleFieldGrid(nx, ny, nz, bounds, func(p math3d.Vec3) float32 {
		return p.Sub(center).Len() - 1.2
	})
	colors := make([]math3d.Vec4, nx*ny*nz)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				u := float32(i) / float32(nx-1)
				colors[i+nx*(j+ny*k)] = math3d.Vec4{X: u, Y: 0.25, Z: 1 - u, W: 1}
			}
		}
	}

	// Smooth indexed with colors and UVs.
	mSmooth, err := mc.Extract(nx, ny, nz, vals, bounds, mesh3d.MarchingCubesOptions{
		Colors:      colors,
		GenerateUVs: true,
	})
	if err != nil {
		t.Fatalf("Extract smooth: %v", err)
	}
	stSmooth := inspectManifold(t, mSmooth)
	if stSmooth.boundaryE != 0 || stSmooth.nonManifoldE != 0 {
		t.Fatalf("anisotropic sphere not watertight: %+v", stSmooth)
	}
	if !mSmooth.Indexed() {
		t.Fatal("smooth mesh should be indexed")
	}
	if len(mSmooth.LinearColors) != len(mSmooth.Positions) {
		t.Fatalf("LinearColors len=%d, want %d", len(mSmooth.LinearColors), len(mSmooth.Positions))
	}
	for i, p := range mSmooth.Positions {
		dir := p.Sub(center).Norm()
		if dot := mSmooth.Normals[i].Dot(dir); !(dot >= 0.96) {
			t.Fatalf("anisotropic normal %d dot=%.4f < 0.96", i, dot)
		}
		wantR := (p.X - bounds.Min.X) / (bounds.Max.X - bounds.Min.X)
		c := mSmooth.LinearColors[i]
		if !(math.Abs(float64(c.X-wantR)) <= 1e-3) || !(math.Abs(float64(c.Z-(1-wantR))) <= 1e-3) {
			t.Fatalf("vertex %d interpolated color %v, want R≈%.4f B≈%.4f", i, c, wantR, 1-wantR)
		}
	}

	// Flat shaded (non-indexed).
	mFlat, err := mc.Extract(nx, ny, nz, vals, bounds, mesh3d.MarchingCubesOptions{
		FlatNormals: true,
		Colors:      colors,
		GenerateUVs: true,
	})
	if err != nil {
		t.Fatalf("Extract flat: %v", err)
	}
	stFlat := inspectManifold(t, mFlat)
	if mFlat.Indexed() {
		t.Fatal("FlatNormals mesh must be non-indexed")
	}
	if stFlat.tris != stSmooth.tris || len(mFlat.Positions) != stFlat.tris*3 {
		t.Fatalf("flat tris=%d pos=%d, want tris=%d pos=%d", stFlat.tris, len(mFlat.Positions), stSmooth.tris, stSmooth.tris*3)
	}
	for ti := range stFlat.tris {
		p0, p1, p2 := mFlat.Positions[ti*3], mFlat.Positions[ti*3+1], mFlat.Positions[ti*3+2]
		wantN := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		for c := range 3 {
			if dot := mFlat.Normals[ti*3+c].Dot(wantN); !(dot >= 0.9999) {
				t.Fatalf("flat tri %d corner %d normal %v != face normal %v", ti, c, mFlat.Normals[ti*3+c], wantN)
			}
		}
	}

	// NonIndexed with smooth gradient normals.
	mNonIdx, err := mc.Extract(nx, ny, nz, vals, bounds, mesh3d.MarchingCubesOptions{NonIndexed: true})
	if err != nil {
		t.Fatalf("Extract non-indexed smooth: %v", err)
	}
	if mNonIdx.Indexed() || len(mNonIdx.Positions) != stSmooth.tris*3 {
		t.Fatalf("NonIndexed smooth: indexed=%v verts=%d want=%d", mNonIdx.Indexed(), len(mNonIdx.Positions), stSmooth.tris*3)
	}
	if err := mNonIdx.Validate(); err != nil {
		t.Fatalf("NonIndexed smooth Validate: %v", err)
	}

	// Zero-gradient fallback test: single negative cell center inside a uniform positive grid
	// produces symmetric opposing values at some neighbors, and a checkerboard/ridge exercises fallback.
	const gn = 5
	gridVals := make([]float32, gn*gn*gn)
	for i := range gridVals {
		gridVals[i] = 1
	}
	// Symmetric 1-cell-thick sheet at y = 2: central difference df/dy at (i, 2, k) is (1 - 1)/(2*dy) == 0,
	// df/dx == 0, df/dz == 0 -> exact zero gradient at every interior node on y = 2!
	for k := 1; k < gn-1; k++ {
		for i := 1; i < gn-1; i++ {
			gridVals[i+gn*(2+gn*k)] = -1
		}
	}
	smallBounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	mFallback, err := mc.Extract(gn, gn, gn, gridVals, smallBounds, mesh3d.MarchingCubesOptions{GenerateUVs: true})
	if err != nil {
		t.Fatalf("Extract zero-gradient sheet: %v", err)
	}
	if err := mFallback.Validate(); err != nil {
		t.Fatalf("zero-gradient Validate: %v", err)
	}
	for i, nrm := range mFallback.Normals {
		if l := nrm.Len(); !(math.Abs(float64(l-1)) <= 1e-4) {
			t.Fatalf("fallback vertex %d normal %v is not unit length (len=%v)", i, nrm, l)
		}
	}

	// Empty isosurface (no crossing).
	allPos := make([]float32, 8)
	for i := range allPos {
		allPos[i] = 2
	}
	mEmpty, err := mc.Extract(2, 2, 2, allPos, smallBounds, mesh3d.MarchingCubesOptions{})
	if err != nil {
		t.Fatalf("Extract empty isosurface returned error: %v", err)
	}
	if mEmpty.VertexCount() != 0 || len(mEmpty.Indices) != 0 {
		t.Fatalf("empty isosurface produced verts=%d indices=%d", mEmpty.VertexCount(), len(mEmpty.Indices))
	}

	// Grid-boundary clipping (sphere centered on -X boundary exercises one-sided boundary gradients).
	clipVals := sampleFieldGrid(13, 13, 13, smallBounds, func(p math3d.Vec3) float32 {
		return p.Sub(math3d.Vec3{X: -1}).Len() - 0.65
	})
	mClip, err := mc.Extract(13, 13, 13, clipVals, smallBounds, mesh3d.MarchingCubesOptions{})
	if err != nil {
		t.Fatalf("Extract clipped sphere: %v", err)
	}
	if err := mClip.Validate(); err != nil {
		t.Fatalf("clipped sphere Validate: %v", err)
	}
	for i, p := range mClip.Positions {
		dir := p.Sub(math3d.Vec3{X: -1}).Norm()
		if dot := mClip.Normals[i].Dot(dir); !(dot >= 0.85) {
			t.Fatalf("clipped boundary vertex %d normal dot=%.4f < 0.85", i, dot)
		}
	}

	// Reusing dst that previously held stale optional attributes clears them cleanly.
	stale := mesh3d.Mesh{
		Positions: []math3d.Vec3{{X: 1}},
		Tangents:  []math3d.Vec4{{X: 1, W: 1}},
		UV2s:      []math3d.Vec2{{X: 0.5}},
		Custom:    map[string]mesh3d.VertexAttribute{"_MASK": {Components: 1, Data: []float32{1}}},
	}
	if err := mc.ExtractInto(&stale, 13, 13, 13, clipVals, smallBounds, mesh3d.MarchingCubesOptions{}); err != nil {
		t.Fatalf("ExtractInto over stale dst: %v", err)
	}
	if err := stale.Validate(); err != nil {
		t.Fatalf("stale dst Validate after ExtractInto: %v", err)
	}
}

func TestMetaballFieldPrimitivesMergingAndColors(t *testing.T) {
	var (
		field mesh3d.MetaballField
		mc    mesh3d.MarchingCubes
	)
	const n = 25
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: -1.5, Z: -1.5}, Max: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}}
	red := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
	blue := math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}

	// 1. Two close balls merge into 1 connected component with smoothly blended colors.
	field.AddBall(math3d.Vec3{X: -0.35}, 0.35, 1, red)
	field.AddBall(math3d.Vec3{X: 0.35}, 0.35, 1, blue)
	vals, cols, err := field.EvaluateWithColors(n, n, n, bounds, nil, nil)
	if err != nil {
		t.Fatalf("EvaluateWithColors close balls: %v", err)
	}
	mMerged, err := mc.Extract(n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{
		IsoLevel:      1,
		InsideGreater: true,
		Colors:        cols,
	})
	if err != nil {
		t.Fatalf("Extract merged metaballs: %v", err)
	}
	stMerged := inspectManifold(t, mMerged)
	if stMerged.boundaryE != 0 || stMerged.nonManifoldE != 0 {
		t.Fatalf("merged metaballs not watertight: %+v", stMerged)
	}
	if comps := connectedComponents(mMerged); comps != 1 {
		t.Fatalf("close metaballs connected components = %d, want 1", comps)
	}
	sawBlended := false
	for i, p := range mMerged.Positions {
		c := mMerged.LinearColors[i]
		if math.Abs(float64(p.X)) < 0.15 && c.X > 0.25 && c.Z > 0.25 {
			sawBlended = true
		}
	}
	if !sawBlended {
		t.Fatal("expected blended red+blue vertex colors across metaball neck")
	}

	// 2. Two far balls stay 2 separate connected components.
	field.Reset()
	field.AddBall(math3d.Vec3{X: -0.75}, 0.30, 1)
	field.AddBall(math3d.Vec3{X: 0.75}, 0.30, 1)
	vals, err = field.Evaluate(n, n, n, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate far balls: %v", err)
	}
	mSplit, err := mc.Extract(n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract far balls: %v", err)
	}
	if comps := connectedComponents(mSplit); comps != 2 {
		t.Fatalf("far metaballs connected components = %d, want 2", comps)
	}

	// 3. Capsule + Box + Plane primitives.
	field.Reset()
	field.AddCapsule(math3d.Vec3{X: -0.4, Y: 0.2}, math3d.Vec3{X: 0.4, Y: 0.2}, 0.25, 1)
	field.AddBox(math3d.Vec3{Y: -0.4}, math3d.Vec3{X: 0.3, Y: 0.2, Z: 0.3}, 1)
	vals, err = field.Evaluate(n, n, n, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate capsule+box: %v", err)
	}
	mCombo, err := mc.Extract(n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract capsule+box: %v", err)
	}
	stCombo := inspectManifold(t, mCombo)
	if stCombo.boundaryE != 0 || stCombo.nonManifoldE != 0 || !(stCombo.volume > 0) {
		t.Fatalf("capsule+box invalid manifold: %+v", stCombo)
	}

	// 4. PlaneY floor at y = 0.1.
	field.Reset()
	field.AddPlaneY(0.1, 1)
	vals, err = field.Evaluate(11, 11, 11, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate planeY: %v", err)
	}
	mFloor, err := mc.Extract(11, 11, 11, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract planeY: %v", err)
	}
	if err := mFloor.Validate(); err != nil {
		t.Fatalf("planeY Validate: %v", err)
	}
	for i, p := range mFloor.Positions {
		if !(math.Abs(float64(p.Y-0.1)) <= 0.05) {
			t.Fatalf("planeY vertex %d Y=%.4f, want ≈0.1", i, p.Y)
		}
		if !(mFloor.Normals[i].Y >= 0.99) {
			t.Fatalf("planeY vertex %d normal %v, want +Y", i, mFloor.Normals[i])
		}
	}

	// PlaneX and PlaneZ smoke check.
	field.Reset()
	field.AddPlaneX(0, 1)
	field.AddPlaneZ(0, 1)
	if field.Len() != 2 {
		t.Fatalf("field.Len() = %d, want 2", field.Len())
	}
	vals, err = field.Evaluate(9, 9, 9, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate planeX+planeZ: %v", err)
	}
	if _, err := mc.Extract(9, 9, 9, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true}); err != nil {
		t.Fatalf("Extract planeX+planeZ: %v", err)
	}

	// 5. Negative-strength ball carves a cavity and shrinks volume while remaining watertight.
	field.Reset()
	field.AddBall(math3d.Vec3{}, 0.7, 1)
	vals, err = field.Evaluate(n, n, n, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate full ball: %v", err)
	}
	mFull, err := mc.Extract(n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract full ball: %v", err)
	}
	fullStats := inspectManifold(t, mFull)
	field.AddBall(math3d.Vec3{X: 0.55}, 0.35, -0.8)
	vals, err = field.Evaluate(n, n, n, bounds, vals)
	if err != nil {
		t.Fatalf("Evaluate carved ball: %v", err)
	}
	mCarved, err := mc.Extract(n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
	if err != nil {
		t.Fatalf("Extract carved ball: %v", err)
	}
	carvedStats := inspectManifold(t, mCarved)
	if carvedStats.boundaryE != 0 || carvedStats.nonManifoldE != 0 {
		t.Fatalf("carved metaball not watertight: %+v", carvedStats)
	}
	if !(carvedStats.volume < fullStats.volume*0.95) {
		t.Fatalf("carved volume %.5f did not shrink below full volume %.5f", carvedStats.volume, fullStats.volume)
	}
}

func TestMarchingCubesLiquidDomainSurfaceSDF(t *testing.T) {
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 18,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Seed:       7,
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}

	var mc mesh3d.MarchingCubes
	// Empty liquid domain produces empty mesh cleanly.
	emptyMesh, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{})
	if err != nil {
		t.Fatalf("ExtractLiquidSurface empty: %v", err)
	}
	if emptyMesh.VertexCount() != 0 {
		t.Fatalf("empty liquid domain produced %d vertices, want 0", emptyMesh.VertexCount())
	}

	// Fill water column pressed against -X and -Y walls and step a few frames.
	if _, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.3, -0.2, 0},
		HalfExtents: [3]float32{0.2, 0.3, 0.2},
	}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	for range 6 {
		dom.Step()
	}

	m, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{GenerateUVs: true})
	if err != nil {
		t.Fatalf("ExtractLiquidSurface: %v", err)
	}
	st := inspectManifold(t, m)
	if st.boundaryE != 0 || st.nonManifoldE != 0 || st.degenerateTri != 0 {
		t.Fatalf("liquid surface mesh not closed watertight manifold: %+v", st)
	}

	sdf := dom.SurfaceSDF(nil, 0)
	wantVol := dom.SurfaceVolume(sdf)
	if !(st.volume > 0) {
		t.Fatalf("liquid surface volume %.5f <= 0", st.volume)
	}
	if rel := math.Abs(st.volume-wantVol) / wantVol; !(rel <= 0.25) {
		t.Fatalf("liquid mesh volume %.5f deviates too far from SurfaceVolume %.5f (%.1f%%)", st.volume, wantVol, rel*100)
	}

	// Verify the extracted mesh AABB encloses all liquid particles within one cell margin.
	meshBounds := m.Bounds()
	nx, ny, nz := dom.Dims()
	cfg := dom.Config()
	margin := math3d.Vec3{
		X: cfg.Size[0] / float32(nx),
		Y: cfg.Size[1] / float32(ny),
		Z: cfg.Size[2] / float32(nz),
	}
	expanded := math3d.AABB{
		Min: meshBounds.Min.Sub(margin),
		Max: meshBounds.Max.Add(margin),
	}
	for i, p := range dom.Positions() {
		v := math3d.Vec3{X: p[0], Y: p[1], Z: p[2]}
		if !expanded.Contains(v) {
			t.Fatalf("liquid particle %d at %v lies outside extracted surface bounds %v (margin %v)", i, v, meshBounds, margin)
		}
	}

	// Colored liquid surface extraction exercises color padding.
	lColors := make([]math3d.Vec4, nx*ny*nz)
	for i := range lColors {
		lColors[i] = math3d.Vec4{X: 0.1, Y: 0.5, Z: 0.9, W: 1}
	}
	mCol, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{Colors: lColors})
	if err != nil {
		t.Fatalf("ExtractLiquidSurface with colors: %v", err)
	}
	if err := mCol.Validate(); err != nil {
		t.Fatalf("colored liquid mesh Validate: %v", err)
	}
	if len(mCol.LinearColors) != mCol.VertexCount() {
		t.Fatalf("colored liquid LinearColors=%d, want %d", len(mCol.LinearColors), mCol.VertexCount())
	}
}

func TestMarchingCubesZeroSteadyStateAllocations(t *testing.T) {
	const n = 16
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: -1.2, Z: -1.2}, Max: math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2}}
	red := math3d.Vec4{X: 1, Y: 0.2, Z: 0.1, W: 1}
	blue := math3d.Vec4{X: 0.1, Y: 0.3, Z: 1, W: 1}

	var (
		field mesh3d.MetaballField
		mc    mesh3d.MarchingCubes
		dst   mesh3d.Mesh
		vals  []float32
		cols  []math3d.Vec4
		err   error
	)

	// Warm up MetaballField + indexed smooth MarchingCubes.
	evalAndExtract := func() {
		field.Reset()
		field.AddBall(math3d.Vec3{X: -0.3}, 0.4, 1, red)
		field.AddCapsule(math3d.Vec3{X: 0.2, Y: -0.2}, math3d.Vec3{X: 0.4, Y: 0.3}, 0.25, 1, blue)
		vals, cols, err = field.EvaluateWithColors(n, n, n, bounds, vals, cols)
		if err != nil {
			t.Fatalf("EvaluateWithColors: %v", err)
		}
		if err := mc.ExtractInto(&dst, n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{
			IsoLevel:      1,
			InsideGreater: true,
			Colors:        cols,
			GenerateUVs:   true,
		}); err != nil {
			t.Fatalf("ExtractInto: %v", err)
		}
	}
	// Pre-warm twice so slice capacities stabilize.
	evalAndExtract()
	evalAndExtract()
	if dst.VertexCount() == 0 {
		t.Fatal("warm-up produced empty mesh")
	}

	if allocs := testing.AllocsPerRun(10, evalAndExtract); allocs != 0 {
		t.Fatalf("MetaballField + ExtractInto (indexed smooth) allocated %.1f times/run, want 0", allocs)
	}

	// Flat normals zero-alloc check.
	extractFlat := func() {
		if err := mc.ExtractInto(&dst, n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{
			IsoLevel:      1,
			InsideGreater: true,
			FlatNormals:   true,
			Colors:        cols,
			GenerateUVs:   true,
		}); err != nil {
			t.Fatalf("ExtractInto flat: %v", err)
		}
	}
	extractFlat()
	extractFlat()
	if allocs := testing.AllocsPerRun(10, extractFlat); allocs != 0 {
		t.Fatalf("ExtractInto (flat normals) allocated %.1f times/run, want 0", allocs)
	}

	// LiquidDomain SurfaceSDF extraction zero-alloc check.
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{Resolution: 10, Size: [3]float32{1, 1, 1}})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := dom.Fill(fluid3d.LiquidSource{Shape: fluid3d.SourceSphere, HalfExtents: [3]float32{0.3, 0.3, 0.3}}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	var liquidDst mesh3d.Mesh
	extractLiquid := func() {
		if err := mc.ExtractLiquidSurfaceInto(&liquidDst, dom, 0, mesh3d.MarchingCubesOptions{GenerateUVs: true}); err != nil {
			t.Fatalf("ExtractLiquidSurfaceInto: %v", err)
		}
	}
	extractLiquid()
	extractLiquid()
	if liquidDst.VertexCount() == 0 {
		t.Fatal("liquid warm-up produced empty mesh")
	}
	if allocs := testing.AllocsPerRun(10, extractLiquid); allocs != 0 {
		t.Fatalf("ExtractLiquidSurfaceInto allocated %.1f times/run, want 0", allocs)
	}

	// LiquidDomain SurfaceSDF extraction with Colors zero-alloc check.
	lnx, lny, lnz := dom.Dims()
	liquidCols := make([]math3d.Vec4, lnx*lny*lnz)
	for i := range liquidCols {
		liquidCols[i] = math3d.Vec4{X: 0.2, Y: 0.6, Z: 1, W: 1}
	}
	extractLiquidColors := func() {
		if err := mc.ExtractLiquidSurfaceInto(&liquidDst, dom, 0, mesh3d.MarchingCubesOptions{
			GenerateUVs: true,
			Colors:      liquidCols,
		}); err != nil {
			t.Fatalf("ExtractLiquidSurfaceInto with colors: %v", err)
		}
	}
	extractLiquidColors()
	extractLiquidColors()
	if allocs := testing.AllocsPerRun(10, extractLiquidColors); allocs != 0 {
		t.Fatalf("ExtractLiquidSurfaceInto (with colors) allocated %.1f times/run, want 0", allocs)
	}
}

func TestMarchingCubesValidationErrors(t *testing.T) {
	var mc mesh3d.MarchingCubes
	validBounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	validVals := []float32{-1, 1, 1, 1, 1, 1, 1, 1}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	var nilMC *mesh3d.MarchingCubes
	var dst mesh3d.Mesh
	if err := nilMC.ExtractInto(&dst, 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil mc: err=%v, want ErrInvalidMesh", err)
	}
	if err := mc.ExtractInto(nil, 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil dst: err=%v, want ErrInvalidMesh", err)
	}

	cases := []struct {
		name       string
		nx, ny, nz int
		vals       []float32
		bounds     math3d.AABB
		opts       mesh3d.MarchingCubesOptions
	}{
		{"nx<2", 1, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{}},
		{"ny<2", 2, 1, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{}},
		{"nz<2", 2, 2, 0, validVals, validBounds, mesh3d.MarchingCubesOptions{}},
		{"overflow_dims", 1 << 24, 1 << 24, 1 << 24, validVals, validBounds, mesh3d.MarchingCubesOptions{}},
		{"exceeds_max_cells", 257, 257, 257, validVals, validBounds, mesh3d.MarchingCubesOptions{}},
		{"short_values", 2, 2, 2, validVals[:7], validBounds, mesh3d.MarchingCubesOptions{}},
		{"nan_value", 2, 2, 2, []float32{-1, nan, 1, 1, 1, 1, 1, 1}, validBounds, mesh3d.MarchingCubesOptions{}},
		{"inf_value", 2, 2, 2, []float32{-1, inf, 1, 1, 1, 1, 1, 1}, validBounds, mesh3d.MarchingCubesOptions{}},
		{"nan_isolevel", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{IsoLevel: nan}},
		{"inf_isolevel", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{IsoLevel: inf}},
		{"inverted_bounds", 2, 2, 2, validVals, math3d.AABB{Min: math3d.Vec3{X: 1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}, mesh3d.MarchingCubesOptions{}},
		{"nan_bounds", 2, 2, 2, validVals, math3d.AABB{Min: math3d.Vec3{X: nan, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}, mesh3d.MarchingCubesOptions{}},
		{"overflow_bounds", 2, 2, 2, validVals, math3d.AABB{Min: math3d.Vec3{X: -math.MaxFloat32, Y: -1, Z: -1}, Max: math3d.Vec3{X: math.MaxFloat32, Y: 1, Z: 1}}, mesh3d.MarchingCubesOptions{}},
		{"short_colors", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{Colors: make([]math3d.Vec4, 4)}},
		{"nan_color", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{Colors: []math3d.Vec4{{X: nan}, {}, {}, {}, {}, {}, {}, {}}}},
		{"neg_max_tris", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{MaxTriangles: -1}},
		{"huge_max_tris", 2, 2, 2, validVals, validBounds, mesh3d.MarchingCubesOptions{MaxTriangles: mesh3d.MaxMarchingCubesTriangles + 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mc.Extract(tc.nx, tc.ny, tc.nz, tc.vals, tc.bounds, tc.opts); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Errorf("%s: err=%v, want ErrInvalidMesh", tc.name, err)
			}
		})
	}

	// Triangle budget cap exceeded mid-extraction leaves dst cleanly reset.
	sphereVals := sampleFieldGrid(10, 10, 10, validBounds, func(p math3d.Vec3) float32 { return p.Len() - 0.6 })
	if err := mc.ExtractInto(&dst, 10, 10, 10, sphereVals, validBounds, mesh3d.MarchingCubesOptions{MaxTriangles: 5}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Fatalf("triangle budget exceeded: err=%v, want ErrInvalidMesh", err)
	}
	if dst.VertexCount() != 0 || len(dst.Indices) != 0 {
		t.Fatalf("dst was not reset on budget error: verts=%d indices=%d", dst.VertexCount(), len(dst.Indices))
	}

	// Liquid surface validation errors.
	if err := nilMC.ExtractLiquidSurfaceInto(&dst, nil, 0, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil mc on ExtractLiquidSurfaceInto: err=%v, want ErrInvalidMesh", err)
	}
	if err := mc.ExtractLiquidSurfaceInto(nil, nil, 0, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil dst on ExtractLiquidSurfaceInto: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(nil, 0, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil LiquidDomain: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(&fluid3d.LiquidDomain{}, 0, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("zero-value LiquidDomain: err=%v, want ErrInvalidMesh", err)
	}
	dom, _ := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{Resolution: 4})
	if _, err := mc.ExtractLiquidSurface(dom, -0.1, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("negative liquid radius: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(dom, nan, mesh3d.MarchingCubesOptions{}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("NaN liquid radius: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{IsoLevel: nan}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("NaN liquid isoLevel: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{MaxTriangles: -1}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("negative liquid MaxTriangles: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{MaxTriangles: mesh3d.MaxMarchingCubesTriangles + 1}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("excessive liquid MaxTriangles: err=%v, want ErrInvalidMesh", err)
	}
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{Colors: make([]math3d.Vec4, 4)}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("short liquid colors: err=%v, want ErrInvalidMesh", err)
	}
	lnx, lny, lnz := dom.Dims()
	nanLiquidCols := make([]math3d.Vec4, lnx*lny*lnz)
	nanLiquidCols[3] = math3d.Vec4{X: nan}
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{Colors: nanLiquidCols}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("NaN liquid colors: err=%v, want ErrInvalidMesh", err)
	}
	// Extreme finite IsoLevel must clamp ghost values cleanly without overflowing to Inf.
	if _, err := mc.ExtractLiquidSurface(dom, 0, mesh3d.MarchingCubesOptions{IsoLevel: 3e38}); err != nil {
		t.Errorf("extreme finite liquid isoLevel returned error: %v", err)
	}

	// MetaballField validation errors.
	badFields := []struct {
		name string
		add  func(f *mesh3d.MetaballField)
	}{
		{"ball_neg_radius", func(f *mesh3d.MetaballField) { f.AddBall(math3d.Vec3{}, -1, 1) }},
		{"ball_nan_center", func(f *mesh3d.MetaballField) { f.AddBall(math3d.Vec3{X: nan}, 1, 1) }},
		{"ball_inf_strength", func(f *mesh3d.MetaballField) { f.AddBall(math3d.Vec3{}, 1, inf) }},
		{"ball_nan_color", func(f *mesh3d.MetaballField) { f.AddBall(math3d.Vec3{}, 1, 1, math3d.Vec4{W: nan}) }},
		{"capsule_zero_radius", func(f *mesh3d.MetaballField) { f.AddCapsule(math3d.Vec3{}, math3d.Vec3{X: 1}, 0, 1) }},
		{"box_zero_extent", func(f *mesh3d.MetaballField) { f.AddBox(math3d.Vec3{}, math3d.Vec3{X: 1, Y: 0, Z: 1}, 1) }},
		{"plane_zero_normal", func(f *mesh3d.MetaballField) { f.AddPlane(math3d.Vec3{}, 0, 1) }},
	}
	for _, tc := range badFields {
		t.Run(tc.name, func(t *testing.T) {
			var f mesh3d.MetaballField
			tc.add(&f)
			if _, err := f.Evaluate(4, 4, 4, validBounds, nil); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Errorf("%s: err=%v, want ErrInvalidMesh", tc.name, err)
			}
		})
	}
}

func TestMarchingCubesReviewRegressions(t *testing.T) {
	var mc mesh3d.MarchingCubes

	t.Run("high_aspect_ratio_anisotropic_normals", func(t *testing.T) {
		// 10x1x2 bounds on an 11x11x11 grid -> dx=1.0, dy=0.1, dz=0.2 (10:1:2 cell aspect).
		// An index-space gradient would point ~10x off; true world-space gradient matches plane normal.
		bounds := math3d.AABB{
			Min: math3d.Vec3{X: -5, Y: -0.5, Z: -1},
			Max: math3d.Vec3{X: 5, Y: 0.5, Z: 1},
		}
		wantN := math3d.Vec3{X: 1, Y: 2, Z: 1}.Norm()
		vals := sampleFieldGrid(11, 11, 11, bounds, func(p math3d.Vec3) float32 {
			return p.Dot(wantN)
		})
		m, err := mc.Extract(11, 11, 11, vals, bounds, mesh3d.MarchingCubesOptions{})
		if err != nil {
			t.Fatalf("Extract anisotropic plane: %v", err)
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		for i, nrm := range m.Normals {
			if dot := nrm.Dot(wantN); !(dot >= 0.999) {
				t.Fatalf("vertex %d anisotropic normal %v, want %v (dot=%.6f)", i, nrm, wantN, dot)
			}
		}
	})

	t.Run("reuse_across_varying_dims_and_options", func(t *testing.T) {
		var dst mesh3d.Mesh
		bounds := math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: -1.2, Z: -1.2}, Max: math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2}}
		steps := []struct {
			nx, ny, nz int
			uv         bool
			colors     bool
			flat       bool
		}{
			{16, 16, 16, true, true, false},
			{8, 12, 6, false, false, true},
			{24, 10, 18, true, false, false},
			{10, 14, 12, false, true, false},
		}
		for si, step := range steps {
			vals := sampleFieldGrid(step.nx, step.ny, step.nz, bounds, func(p math3d.Vec3) float32 {
				return p.Len() - 0.65
			})
			opts := mesh3d.MarchingCubesOptions{
				GenerateUVs: step.uv,
				FlatNormals: step.flat,
			}
			if step.colors {
				cols := make([]math3d.Vec4, step.nx*step.ny*step.nz)
				for i := range cols {
					cols[i] = math3d.Vec4{X: 0.3, Y: 0.6, Z: 0.9, W: 1}
				}
				opts.Colors = cols
			}
			if err := mc.ExtractInto(&dst, step.nx, step.ny, step.nz, vals, bounds, opts); err != nil {
				t.Fatalf("step %d ExtractInto: %v", si, err)
			}
			st := inspectManifold(t, dst)
			if !step.flat && (st.boundaryE != 0 || st.nonManifoldE != 0) {
				t.Fatalf("step %d indexed mesh not watertight: %+v", si, st)
			}
			if step.uv != (len(dst.UVs) > 0) {
				t.Fatalf("step %d UVs present=%v, want %v", si, len(dst.UVs) > 0, step.uv)
			}
			if step.colors != (len(dst.LinearColors) > 0) {
				t.Fatalf("step %d LinearColors present=%v, want %v", si, len(dst.LinearColors) > 0, step.colors)
			}
			if step.flat == dst.Indexed() {
				t.Fatalf("step %d flat=%v but Indexed()=%v", si, step.flat, dst.Indexed())
			}
		}
	})

	t.Run("extreme_opposite_sign_colors_no_overflow", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		vals := []float32{-1, 1, 1, 1, 1, 1, 1, 1}
		cols := make([]math3d.Vec4, 8)
		cols[0] = math3d.Vec4{X: -2e38, Y: 2e38, Z: -3e38, W: 3e38}
		for i := 1; i < 8; i++ {
			cols[i] = math3d.Vec4{X: 2e38, Y: -2e38, Z: 3e38, W: -3e38}
		}
		m, err := mc.Extract(2, 2, 2, vals, bounds, mesh3d.MarchingCubesOptions{Colors: cols})
		if err != nil {
			t.Fatalf("Extract extreme colors: %v", err)
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("Validate extreme colors: %v", err)
		}
		if len(m.LinearColors) != m.VertexCount() || m.VertexCount() == 0 {
			t.Fatalf("extreme colors produced verts=%d colors=%d", m.VertexCount(), len(m.LinearColors))
		}
	})

	t.Run("metaball_small_and_large_radius_and_edge_cases", func(t *testing.T) {
		// Small radius (0.0005) ball & capsule must extract watertight surfaces (not vanish under unscaled eps).
		const rSmall = float32(0.0005)
		smallBounds := math3d.AABB{
			Min: math3d.Vec3{X: -0.001, Y: -0.001, Z: -0.001},
			Max: math3d.Vec3{X: 0.001, Y: 0.001, Z: 0.001},
		}
		var f mesh3d.MetaballField
		f.AddBall(math3d.Vec3{}, rSmall, 1)
		vals, err := f.Evaluate(17, 17, 17, smallBounds, nil)
		if err != nil {
			t.Fatalf("Evaluate small ball: %v", err)
		}
		mSmallBall, err := mc.Extract(17, 17, 17, vals, smallBounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
		if err != nil {
			t.Fatalf("Extract small ball: %v", err)
		}
		stSmall := inspectManifold(t, mSmallBall)
		if stSmall.tris == 0 || stSmall.boundaryE != 0 || stSmall.nonManifoldE != 0 {
			t.Fatalf("small ball failed: %+v", stSmall)
		}
		for i, p := range mSmallBall.Positions {
			if !(math.Abs(float64(p.Len()-rSmall)) <= 0.0001) {
				t.Fatalf("small ball vertex %d radius %.6f, want ≈%.6f", i, p.Len(), rSmall)
			}
		}

		// Small capsule with radius 0.0005.
		f.Reset()
		f.AddCapsule(math3d.Vec3{X: -0.0002}, math3d.Vec3{X: 0.0002}, rSmall, 1)
		vals, err = f.Evaluate(17, 17, 17, smallBounds, vals)
		if err != nil {
			t.Fatalf("Evaluate small capsule: %v", err)
		}
		mSmallCap, err := mc.Extract(17, 17, 17, vals, smallBounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
		if err != nil {
			t.Fatalf("Extract small capsule: %v", err)
		}
		stCap := inspectManifold(t, mSmallCap)
		if stCap.tris == 0 || stCap.boundaryE != 0 || stCap.nonManifoldE != 0 {
			t.Fatalf("small capsule failed: %+v", stCap)
		}

		// Zero-length capsule (a == b) matches ball of same center and radius.
		unitBounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		f.Reset()
		f.AddBall(math3d.Vec3{X: 0.1, Y: -0.1, Z: 0.05}, 0.4, 1)
		ballVals, err := f.Evaluate(9, 9, 9, unitBounds, nil)
		if err != nil {
			t.Fatalf("Evaluate ref ball: %v", err)
		}
		f.Reset()
		f.AddCapsule(math3d.Vec3{X: 0.1, Y: -0.1, Z: 0.05}, math3d.Vec3{X: 0.1, Y: -0.1, Z: 0.05}, 0.4, 1)
		capVals, err := f.Evaluate(9, 9, 9, unitBounds, nil)
		if err != nil {
			t.Fatalf("Evaluate zero-len capsule: %v", err)
		}
		for i := range ballVals {
			if !(math.Abs(float64(ballVals[i]-capVals[i])) <= 1e-5) {
				t.Fatalf("zero-len capsule sample %d = %v, ball = %v", i, capVals[i], ballVals[i])
			}
		}

		// Large radius (1e17) & large strength clamp cleanly to finite float32 (never Inf/NaN).
		f.Reset()
		f.AddBall(math3d.Vec3{}, 1e17, 1e35)
		largeVals, err := f.Evaluate(5, 5, 5, unitBounds, nil)
		if err != nil {
			t.Fatalf("Evaluate large ball: %v", err)
		}
		for i, v := range largeVals {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("large ball sample %d is non-finite: %v", i, v)
			}
		}
		if _, err := mc.Extract(5, 5, 5, largeVals, unitBounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true}); err != nil {
			t.Fatalf("Extract large ball values failed: %v", err)
		}

		// EvaluateWithColors with negative-strength carving + all-negative primitives (white fallback).
		f.Reset()
		f.AddBall(math3d.Vec3{}, 0.6, 1, math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1})
		f.AddBall(math3d.Vec3{X: 0.4}, 0.3, -0.7, math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1})
		_, carvedCols, err := f.EvaluateWithColors(9, 9, 9, unitBounds, nil, nil)
		if err != nil {
			t.Fatalf("EvaluateWithColors carved: %v", err)
		}
		for i, c := range carvedCols {
			if !(math.Abs(float64(c.X-1)) <= 1e-5) || !(math.Abs(float64(c.Y)) <= 1e-5) || !(math.Abs(float64(c.W-1)) <= 1e-5) {
				t.Fatalf("carved sample %d color %v, want pure positive red (1,0,0,1)", i, c)
			}
		}

		f.Reset()
		f.AddBall(math3d.Vec3{}, 0.5, -1, math3d.Vec4{X: 0.2, Y: 0.3, Z: 0.4, W: 1})
		_, negCols, err := f.EvaluateWithColors(5, 5, 5, unitBounds, nil, nil)
		if err != nil {
			t.Fatalf("EvaluateWithColors all-negative: %v", err)
		}
		for i, c := range negCols {
			if c != math3d.Vec4One() {
				t.Fatalf("all-negative sample %d color %v, want white fallback (1,1,1,1)", i, c)
			}
		}

		// Oblique non-unit AddPlane normal matches normalized plane orientation and offset.
		f.Reset()
		f.AddPlane(math3d.Vec3{X: 2, Y: 3, Z: 6}, 0.1, 1)
		obliqueVals, err := f.Evaluate(17, 17, 17, unitBounds, nil)
		if err != nil {
			t.Fatalf("Evaluate oblique plane: %v", err)
		}
		mOblique, err := mc.Extract(17, 17, 17, obliqueVals, unitBounds, mesh3d.MarchingCubesOptions{IsoLevel: 1, InsideGreater: true})
		if err != nil {
			t.Fatalf("Extract oblique plane: %v", err)
		}
		if err := mOblique.Validate(); err != nil {
			t.Fatalf("Validate oblique plane: %v", err)
		}
		wantPlaneN := math3d.Vec3{X: 2.0 / 7.0, Y: 3.0 / 7.0, Z: 6.0 / 7.0}
		for i, p := range mOblique.Positions {
			if dist := math.Abs(float64(p.Dot(wantPlaneN) - 0.1)); !(dist <= 0.02) {
				t.Fatalf("oblique plane vertex %d signed distance %.5f > 0.02", i, dist)
			}
			if dot := mOblique.Normals[i].Dot(wantPlaneN); !(dot >= 0.98) {
				t.Fatalf("oblique plane vertex %d normal %v, want %v (dot=%.4f)", i, mOblique.Normals[i], wantPlaneN, dot)
			}
		}

		// Empty MetaballField returns zeros and white colors.
		f.Reset()
		emptyVals, emptyCols, err := f.EvaluateWithColors(4, 4, 4, unitBounds, nil, nil)
		if err != nil {
			t.Fatalf("EvaluateWithColors empty: %v", err)
		}
		for i := range emptyVals {
			if emptyVals[i] != 0 || emptyCols[i] != math3d.Vec4One() {
				t.Fatalf("empty field sample %d = (%v, %v), want (0, (1,1,1,1))", i, emptyVals[i], emptyCols[i])
			}
		}

		// Nil MetaballField receiver: safe no-op mutators and ErrInvalidMesh on Evaluate.
		var nilField *mesh3d.MetaballField
		nilField.Reset()
		nilField.AddBall(math3d.Vec3{}, 1, 1)
		nilField.AddCapsule(math3d.Vec3{}, math3d.Vec3{X: 1}, 1, 1)
		nilField.AddBox(math3d.Vec3{}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 1)
		nilField.AddPlane(math3d.Vec3{Y: 1}, 0, 1)
		if nilField.Len() != 0 {
			t.Fatalf("nil MetaballField.Len() = %d, want 0", nilField.Len())
		}
		if _, err := nilField.Evaluate(4, 4, 4, unitBounds, nil); !errors.Is(err, mesh3d.ErrInvalidMesh) {
			t.Fatalf("nil MetaballField.Evaluate err=%v, want ErrInvalidMesh", err)
		}
	})
}
