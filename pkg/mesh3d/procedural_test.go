package mesh3d_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

// assertProceduralValid verifies Mesh.Validate(), non-empty unit normals, finite UVs,
// and positive dot product between vertex normals and geometric triangle winding normals.
func assertProceduralValid(t *testing.T, name string, m mesh3d.Mesh) {
	t.Helper()
	if err := m.Validate(); err != nil {
		t.Fatalf("%s: Validate() failed: %v", name, err)
	}
	if len(m.Normals) != len(m.Positions) {
		t.Fatalf("%s: len(Normals)=%d != len(Positions)=%d", name, len(m.Normals), len(m.Positions))
	}
	if len(m.UVs) != len(m.Positions) {
		t.Fatalf("%s: len(UVs)=%d != len(Positions)=%d", name, len(m.UVs), len(m.Positions))
	}
	for i, n := range m.Normals {
		l := float64(n.Len())
		if math.IsNaN(l) || !(math.Abs(l-1.0) <= 1e-3) {
			t.Fatalf("%s: normal[%d]=%v length=%v, want unit", name, i, n, l)
		}
	}
	for i, uv := range m.UVs {
		if math.IsNaN(float64(uv.X)) || math.IsInf(float64(uv.X), 0) ||
			math.IsNaN(float64(uv.Y)) || math.IsInf(float64(uv.Y), 0) {
			t.Fatalf("%s: UV[%d]=%v is not finite", name, i, uv)
		}
	}
	triCount := len(m.Indices) / 3
	if triCount == 0 {
		t.Fatalf("%s: produced zero triangles", name)
	}
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		pa, pb, pc := m.Positions[a], m.Positions[b], m.Positions[c]
		fn := pb.Sub(pa).Cross(pc.Sub(pa))
		fl := float64(fn.Len())
		if fl <= 1e-9 {
			continue
		}
		fnUnit := fn.Scale(float32(1 / fl))
		avgN := m.Normals[a].Add(m.Normals[b]).Add(m.Normals[c])
		if !(fnUnit.Dot(avgN) > 0) {
			t.Fatalf("%s: triangle %d winding normal %v opposes vertex normals %v", name, i/3, fnUnit, avgN)
		}
	}
}

// meshTopology welds positions on a quantized grid and returns (V, E, F, euler, boundaryEdges, nonManifoldEdges, signedVolume).
func meshTopology(m mesh3d.Mesh) (vCount, eCount, fCount, euler, boundary, nonManifold int, volume float64) {
	const quant = 1e4
	type qKey struct{ x, y, z int64 }
	weld := make(map[qKey]int)
	vid := make([]int, len(m.Positions))
	for i, p := range m.Positions {
		k := qKey{
			x: int64(math.Round(float64(p.X) * quant)),
			y: int64(math.Round(float64(p.Y) * quant)),
			z: int64(math.Round(float64(p.Z) * quant)),
		}
		id, ok := weld[k]
		if !ok {
			id = len(weld)
			weld[k] = id
		}
		vid[i] = id
	}
	type edgeKey struct{ a, b int }
	edgeUse := make(map[edgeKey]int)
	for i := 0; i+2 < len(m.Indices); i += 3 {
		ia, ib, ic := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		pa, pb, pc := m.Positions[ia], m.Positions[ib], m.Positions[ic]
		volume += float64(pa.Dot(pb.Cross(pc))) / 6.0
		a, b, c := vid[ia], vid[ib], vid[ic]
		if a == b || b == c || c == a {
			continue
		}
		fCount++
		for _, e := range [3][2]int{{a, b}, {b, c}, {c, a}} {
			u, w := e[0], e[1]
			if u > w {
				u, w = w, u
			}
			edgeUse[edgeKey{u, w}]++
		}
	}
	vCount = len(weld)
	eCount = len(edgeUse)
	for _, cnt := range edgeUse {
		if cnt == 1 {
			boundary++
		} else if cnt > 2 {
			nonManifold++
		}
	}
	euler = vCount - eCount + fCount
	return vCount, eCount, fCount, euler, boundary, nonManifold, volume
}

func assertWatertight(t *testing.T, name string, m mesh3d.Mesh, wantEuler int) float64 {
	t.Helper()
	assertProceduralValid(t, name, m)
	v, e, f, euler, boundary, nonManifold, vol := meshTopology(m)
	if boundary != 0 || nonManifold != 0 || euler != wantEuler {
		t.Errorf("%s: V=%d E=%d F=%d euler=%d boundary=%d nonManifold=%d, want euler=%d boundary=0 nonManifold=0",
			name, v, e, f, euler, boundary, nonManifold, wantEuler)
	}
	if !(vol > 0) {
		t.Errorf("%s: signed volume = %v, want > 0 (outward winding)", name, vol)
	}
	return vol
}

func TestPlaneAndBoxMesh(t *testing.T) {
	plane, err := mesh3d.PlaneMesh(4, 2, 4, 2)
	if err != nil {
		t.Fatalf("PlaneMesh: %v", err)
	}
	assertProceduralValid(t, "PlaneMesh", plane)
	if got := len(plane.Indices) / 3; got != 16 {
		t.Errorf("PlaneMesh triangles = %d, want 16", got)
	}
	b := plane.Bounds()
	if b.Min != (math3d.Vec3{X: -2, Y: 0, Z: -1}) || b.Max != (math3d.Vec3{X: 2, Y: 0, Z: 1}) {
		t.Errorf("PlaneMesh bounds = %v..%v, want (-2,0,-1)..(2,0,1)", b.Min, b.Max)
	}
	for i, n := range plane.Normals {
		if n != (math3d.Vec3{Y: 1}) {
			t.Fatalf("PlaneMesh normal[%d] = %v, want (0,1,0)", i, n)
		}
	}

	box, err := mesh3d.BoxMesh(2, 3, 4, 2, 3, 4)
	if err != nil {
		t.Fatalf("BoxMesh: %v", err)
	}
	vol := assertWatertight(t, "BoxMesh", box, 2)
	if !(math.Abs(vol-24.0) <= 1e-4) {
		t.Errorf("BoxMesh volume = %v, want 24", vol)
	}
	if got := len(box.Indices) / 3; got != 4*(2*3+3*4+4*2) {
		t.Errorf("BoxMesh triangles = %d, want %d", got, 4*(2*3+3*4+4*2))
	}
}

func TestCircleAndRingMesh(t *testing.T) {
	circle, err := mesh3d.CircleMesh(2, 16, mesh3d.CircleOptions{})
	if err != nil {
		t.Fatalf("CircleMesh: %v", err)
	}
	assertProceduralValid(t, "CircleMesh", circle)
	if got := len(circle.Indices) / 3; got != 16 {
		t.Errorf("CircleMesh triangles = %d, want 16", got)
	}

	sector, err := mesh3d.CircleMesh(1.5, 8, mesh3d.CircleOptions{ThetaStart: math.Pi / 4, ThetaLength: math.Pi / 2})
	if err != nil {
		t.Fatalf("CircleMesh sector: %v", err)
	}
	assertProceduralValid(t, "CircleMesh sector", sector)

	ring, err := mesh3d.RingMesh(1, 2, 16, 3, mesh3d.RingOptions{})
	if err != nil {
		t.Fatalf("RingMesh: %v", err)
	}
	assertProceduralValid(t, "RingMesh", ring)
	if got := len(ring.Indices) / 3; got != 16*3*2 {
		t.Errorf("RingMesh triangles = %d, want %d", got, 16*3*2)
	}

	// Zero inner radius ring skips degenerate inner triangles cleanly.
	discRing, err := mesh3d.RingMesh(0, 1, 12, 2, mesh3d.RingOptions{ThetaStart: 0.2, ThetaLength: math.Pi})
	if err != nil {
		t.Fatalf("RingMesh zero inner: %v", err)
	}
	assertProceduralValid(t, "RingMesh zero inner", discRing)
}

func TestSphereCylinderConeMesh(t *testing.T) {
	sphere, err := mesh3d.SphereMesh(1.5, 32, 16, mesh3d.SphereOptions{})
	if err != nil {
		t.Fatalf("SphereMesh: %v", err)
	}
	vol := assertWatertight(t, "SphereMesh full", sphere, 2)
	wantVol := 4.0 / 3.0 * math.Pi * 1.5 * 1.5 * 1.5
	if !(math.Abs(vol-wantVol) <= 0.35) {
		t.Errorf("SphereMesh volume = %v, want ~%v", vol, wantVol)
	}

	// Partial sphere (hemisphere wedge).
	patch, err := mesh3d.SphereMesh(1, 12, 6, mesh3d.SphereOptions{
		PhiStart:    0,
		PhiLength:   math.Pi,
		ThetaStart:  math.Pi / 6,
		ThetaLength: math.Pi / 2,
	})
	if err != nil {
		t.Fatalf("SphereMesh partial: %v", err)
	}
	assertProceduralValid(t, "SphereMesh partial", patch)

	cyl, err := mesh3d.CylinderMesh(1, 1, 3, 24, 4, mesh3d.CylinderOptions{})
	if err != nil {
		t.Fatalf("CylinderMesh: %v", err)
	}
	cylVol := assertWatertight(t, "CylinderMesh full", cyl, 2)
	if !(math.Abs(cylVol-math.Pi*3) <= 0.15) {
		t.Errorf("CylinderMesh volume = %v, want ~%v", cylVol, math.Pi*3)
	}

	openCyl, err := mesh3d.CylinderMesh(0.5, 1.0, 2, 16, 2, mesh3d.CylinderOptions{
		OpenEnded:   true,
		ThetaStart:  0.5,
		ThetaLength: math.Pi,
	})
	if err != nil {
		t.Fatalf("CylinderMesh open partial: %v", err)
	}
	assertProceduralValid(t, "CylinderMesh open partial", openCyl)

	cone, err := mesh3d.ConeMesh(1, 3, 24, 3, mesh3d.ConeOptions{})
	if err != nil {
		t.Fatalf("ConeMesh: %v", err)
	}
	coneVol := assertWatertight(t, "ConeMesh full", cone, 2)
	if !(math.Abs(coneVol-math.Pi) <= 0.1) {
		t.Errorf("ConeMesh volume = %v, want ~%v", coneVol, math.Pi)
	}

	openCone, err := mesh3d.ConeMesh(1, 2, 12, 2, mesh3d.ConeOptions{OpenEnded: true, ThetaLength: math.Pi})
	if err != nil {
		t.Fatalf("ConeMesh open partial: %v", err)
	}
	assertProceduralValid(t, "ConeMesh open partial", openCone)

	// Inverted cone (radiusTop > 0, radiusBottom == 0) is watertight.
	invCone, err := mesh3d.CylinderMesh(1, 0, 3, 24, 3, mesh3d.CylinderOptions{})
	if err != nil {
		t.Fatalf("CylinderMesh inverted cone: %v", err)
	}
	invConeVol := assertWatertight(t, "CylinderMesh inverted cone", invCone, 2)
	if !(math.Abs(invConeVol-math.Pi) <= 0.1) {
		t.Errorf("inverted cone volume = %v, want ~%v", invConeVol, math.Pi)
	}

	// Southern hemisphere via ThetaStart = pi/2, ThetaLength = 0 (defaults to pi - ThetaStart).
	southHemi, err := mesh3d.SphereMesh(1, 16, 8, mesh3d.SphereOptions{ThetaStart: math.Pi / 2})
	if err != nil {
		t.Fatalf("SphereMesh southern hemisphere: %v", err)
	}
	assertProceduralValid(t, "SphereMesh southern hemisphere", southHemi)
	if !(southHemi.Bounds().Max.Y <= 1e-5) {
		t.Errorf("southern hemisphere max Y = %v, want <= 0", southHemi.Bounds().Max.Y)
	}
}

func TestPlatonicSolidsWatertight(t *testing.T) {
	builders := []struct {
		name     string
		fn       func(float32, int) (mesh3d.Mesh, error)
		baseTris int
	}{
		{"Tetrahedron", mesh3d.TetrahedronMesh, 4},
		{"Octahedron", mesh3d.OctahedronMesh, 8},
		{"Dodecahedron", mesh3d.DodecahedronMesh, 36},
		{"Icosahedron", mesh3d.IcosahedronMesh, 20},
	}

	for _, b := range builders {
		for _, detail := range []int{0, 1, 2, 3} {
			m, err := b.fn(2.0, detail)
			if err != nil {
				t.Fatalf("%s(detail=%d): %v", b.name, detail, err)
			}
			assertWatertight(t, b.name, m, 2)
			wantTris := b.baseTris * (detail + 1) * (detail + 1)
			if got := len(m.Indices) / 3; got != wantTris {
				t.Errorf("%s(detail=%d) tris = %d, want %d", b.name, detail, got, wantTris)
			}
			for i, p := range m.Positions {
				if !(math.Abs(float64(p.Len())-2.0) <= 1e-4) {
					t.Fatalf("%s(detail=%d) vertex %d radius = %v, want 2.0", b.name, detail, i, p.Len())
				}
			}
		}
	}
}

func TestTorusKnotWatertight(t *testing.T) {
	for _, pq := range [][2]int{{2, 3}, {3, 5}, {1, 2}} {
		m, err := mesh3d.TorusKnotMesh(1.5, 0.25, 64, 12, pq[0], pq[1])
		if err != nil {
			t.Fatalf("TorusKnotMesh(%d,%d): %v", pq[0], pq[1], err)
		}
		// A torus knot is topologically a torus (genus 1 -> Euler characteristic 0).
		assertWatertight(t, "TorusKnotMesh", m, 0)
	}
}

func TestLatheMeshAnalyticPositionsAndNormals(t *testing.T) {
	// 1. Open cylinder profile (R=2, Y from -1 to +1): exact analytic radial normals.
	cylProf := []math3d.Vec2{{X: 2, Y: -1}, {X: 2, Y: 0}, {X: 2, Y: 1}}
	cyl, err := mesh3d.LatheMesh(cylProf, 24, mesh3d.LatheOptions{})
	if err != nil {
		t.Fatalf("LatheMesh cylinder: %v", err)
	}
	assertProceduralValid(t, "LatheMesh cylinder", cyl)
	for i, p := range cyl.Positions {
		r := math.Hypot(float64(p.X), float64(p.Z))
		if !(math.Abs(r-2.0) <= 1e-4) {
			t.Fatalf("vertex %d radius = %v, want 2", i, r)
		}
		wantN := math3d.Vec3{X: p.X / 2, Y: 0, Z: p.Z / 2}
		if !(cyl.Normals[i].Sub(wantN).Len() <= 1e-4) {
			t.Fatalf("vertex %d normal = %v, want %v", i, cyl.Normals[i], wantN)
		}
	}

	// 2. Open vase profile starting on the axis (bottom center -> belly -> neck -> rim).
	vaseProf := []math3d.Vec2{
		{X: 0, Y: 0},
		{X: 0.6, Y: 0},
		{X: 1.0, Y: 0.5},
		{X: 0.5, Y: 1.2},
		{X: 0.7, Y: 1.5},
	}
	vase, err := mesh3d.LatheMesh(vaseProf, 32, mesh3d.LatheOptions{PhiStart: 0.2, PhiLength: math.Pi * 1.5})
	if err != nil {
		t.Fatalf("LatheMesh vase: %v", err)
	}
	assertProceduralValid(t, "LatheMesh vase", vase)

	// 3. Closed sphere profile (from south pole (0,-R) to north pole (0,+R)) is watertight and matches analytic sphere normals.
	const steps = 16
	const R = 1.5
	sphereProf := make([]math3d.Vec2, steps+1)
	for i := 0; i <= steps; i++ {
		theta := math.Pi * float64(i) / float64(steps)
		r := R * math.Sin(theta)
		if i == 0 || i == steps {
			r = 0
		}
		sphereProf[i] = math3d.Vec2{X: float32(r), Y: float32(-R * math.Cos(theta))}
	}
	latheSphere, err := mesh3d.LatheMesh(sphereProf, 32, mesh3d.LatheOptions{})
	if err != nil {
		t.Fatalf("LatheMesh sphere: %v", err)
	}
	assertWatertight(t, "LatheMesh sphere", latheSphere, 2)
	for i, p := range latheSphere.Positions {
		wantN := p.Norm()
		if !(latheSphere.Normals[i].Dot(wantN) >= 0.99) {
			t.Fatalf("LatheMesh sphere vertex %d normal %v diverges from analytic %v", i, latheSphere.Normals[i], wantN)
		}
	}
}

func TestParametricMeshAnalyticPositionsAndNormals(t *testing.T) {
	// 1. Paraboloid z = x^2 + y^2 mapped to Y = X^2 + Z^2: exact analytic normal (-2x, 1, -2z)/sqrt(4x^2+4z^2+1).
	paraboloid := func(u, v float32) math3d.Vec3 {
		x := 2*u - 1
		// z = 1 - 2*v gives du x dv = (-2x, 1, -2z) * 4 (+Y upward normal).
		z := 1 - 2*v
		return math3d.Vec3{X: x, Y: x*x + z*z, Z: z}
	}
	m, err := mesh3d.ParametricMesh(paraboloid, 16, 16)
	if err != nil {
		t.Fatalf("ParametricMesh paraboloid: %v", err)
	}
	assertProceduralValid(t, "ParametricMesh paraboloid", m)
	for i, p := range m.Positions {
		uv := m.UVs[i]
		wantP := paraboloid(uv.X, uv.Y)
		if !(p.Sub(wantP).Len() <= 1e-6) {
			t.Fatalf("vertex %d pos = %v, want %v", i, p, wantP)
		}
		wantN := math3d.Vec3{X: -2 * p.X, Y: 1, Z: -2 * p.Z}.Norm()
		if !(m.Normals[i].Sub(wantN).Len() <= 2e-3) {
			t.Fatalf("vertex %d normal = %v, want analytic %v", i, m.Normals[i], wantN)
		}
	}

	// 2. Parametric sphere (tests pole singularity handling at v=0 and v=1).
	paramSphere := func(u, v float32) math3d.Vec3 {
		phi := float64(u) * 2 * math.Pi
		theta := float64(v) * math.Pi
		st, ct := math.Sin(theta), math.Cos(theta)
		// du along +phi (+Z at phi=0), dv along +theta (-Y at equator) -> du x dv = +X (outward).
		return math3d.Vec3{
			X: float32(st * math.Cos(phi)),
			Y: float32(ct),
			Z: float32(st * math.Sin(phi)),
		}
	}
	sm, err := mesh3d.ParametricMesh(paramSphere, 24, 12)
	if err != nil {
		t.Fatalf("ParametricMesh sphere: %v", err)
	}
	assertProceduralValid(t, "ParametricMesh sphere", sm)
	for i, p := range sm.Positions {
		wantN := p.Norm()
		if !(sm.Normals[i].Dot(wantN) >= 0.995) {
			t.Fatalf("ParametricMesh sphere vertex %d pos=%v normal=%v, want %v", i, p, sm.Normals[i], wantN)
		}
	}
}

func TestShapeMeshAndShape2DMesh(t *testing.T) {
	outer := []math3d.Vec2{
		{X: -2, Y: -2}, {X: 2, Y: -2}, {X: 2, Y: 2}, {X: -2, Y: 2},
	}
	hole1 := []math3d.Vec2{
		{X: -1.5, Y: -0.5}, {X: -0.5, Y: -0.5}, {X: -0.5, Y: 0.5}, {X: -1.5, Y: 0.5},
	}
	hole2 := []math3d.Vec2{
		{X: 0.5, Y: -0.5}, {X: 1.5, Y: -0.5}, {X: 1.5, Y: 0.5}, {X: 0.5, Y: 0.5},
	}
	m, err := mesh3d.ShapeMesh(outer, [][]math3d.Vec2{hole1, hole2})
	if err != nil {
		t.Fatalf("ShapeMesh: %v", err)
	}
	assertProceduralValid(t, "ShapeMesh", m)
	// Area = 4*4 - 1*1 - 1*1 = 14.
	var area float64
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]
		area += float64(b.Sub(a).Cross(c.Sub(a)).Z) * 0.5
	}
	if !(math.Abs(area-14.0) <= 1e-4) {
		t.Errorf("ShapeMesh area = %v, want 14", area)
	}

	// Curved Shape2D with hole via Shape2DMesh.
	s := math2d.NewShape2D()
	s.Arc(0, 0, 2, 0, 2*math.Pi, false).ClosePath()
	h := math2d.NewPath2D()
	h.Arc(0, 0, 1, 0, 2*math.Pi, true).ClosePath()
	s.AddHole(h)
	sm, err := mesh3d.Shape2DMesh(s, 16)
	if err != nil {
		t.Fatalf("Shape2DMesh: %v", err)
	}
	assertProceduralValid(t, "Shape2DMesh", sm)
}

func TestConvexMeshWatertightAndUnbounded(t *testing.T) {
	// 1. Unit cube + interior points -> exact cube volume 8.
	cubePts := []math3d.Vec3{
		{X: -1, Y: -1, Z: -1}, {X: 1, Y: -1, Z: -1}, {X: -1, Y: 1, Z: -1}, {X: 1, Y: 1, Z: -1},
		{X: -1, Y: -1, Z: 1}, {X: 1, Y: -1, Z: 1}, {X: -1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1},
		{X: 0, Y: 0, Z: 0}, {X: 0.2, Y: -0.3, Z: 0.4}, {X: 0, Y: 0, Z: 1}, // interior + coplanar face point
	}
	cubeHull, err := mesh3d.ConvexMesh(cubePts)
	if err != nil {
		t.Fatalf("ConvexMesh cube: %v", err)
	}
	vol := assertWatertight(t, "ConvexMesh cube", cubeHull, 2)
	if !(math.Abs(vol-8.0) <= 1e-4) {
		t.Errorf("ConvexMesh cube volume = %v, want 8", vol)
	}

	// 2. Unbounded quickhull test: 400 Fibonacci-sphere points (exceeds physics3d's 256-vertex cap!).
	const nSphere = 400
	spherePts := make([]math3d.Vec3, nSphere)
	golden := math.Pi * (3 - math.Sqrt(5))
	for i := range nSphere {
		y := 1 - 2*(float64(i)+0.5)/float64(nSphere)
		rad := math.Sqrt(max(0, 1-y*y))
		theta := golden * float64(i)
		spherePts[i] = math3d.Vec3{
			X: float32(rad * math.Cos(theta)),
			Y: float32(y),
			Z: float32(rad * math.Sin(theta)),
		}
	}
	sphereHull, err := mesh3d.ConvexMesh(spherePts)
	if err != nil {
		t.Fatalf("ConvexMesh 400-pt sphere: %v", err)
	}
	vCount, _, _, euler, boundary, nonManifold, sVol := meshTopology(sphereHull)
	assertProceduralValid(t, "ConvexMesh 400-pt sphere", sphereHull)
	if boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Fatalf("ConvexMesh 400-pt sphere topology: V=%d euler=%d boundary=%d nonManifold=%d", vCount, euler, boundary, nonManifold)
	}
	if vCount <= 256 {
		t.Errorf("ConvexMesh 400-pt sphere kept only %d unique vertices, want > 256 (unbounded)", vCount)
	}
	wantSphereVol := 4.0 / 3.0 * math.Pi
	if !(math.Abs(sVol-wantSphereVol) <= 0.15) {
		t.Errorf("ConvexMesh 400-pt sphere volume = %v, want ~%v", sVol, wantSphereVol)
	}
	// Every input point must lie on or inside every face plane of the convex hull.
	for i := 0; i+2 < len(sphereHull.Indices); i += 3 {
		ia := sphereHull.Indices[i]
		p0 := sphereHull.Positions[ia]
		n := sphereHull.Normals[ia]
		for pi, q := range spherePts {
			if dist := q.Sub(p0).Dot(n); !(dist <= 1e-4) {
				t.Fatalf("input point %d lies outside hull face %d by %v", pi, i/3, dist)
			}
		}
	}
}

func TestProceduralDeterminism(t *testing.T) {
	check := func(name string, build func() (mesh3d.Mesh, error)) {
		t.Helper()
		m1, err := build()
		if err != nil {
			t.Fatalf("%s run 1: %v", name, err)
		}
		m2, err := build()
		if err != nil {
			t.Fatalf("%s run 2: %v", name, err)
		}
		if !bytes.Equal(m1.AppendVertexData(nil), m2.AppendVertexData(nil)) ||
			!bytes.Equal(m1.AppendIndexData(nil), m2.AppendIndexData(nil)) {
			t.Errorf("%s output is not bit-deterministic across runs", name)
		}
	}

	check("TorusKnot", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, 0.3, 32, 8, 2, 3) })
	check("Dodecahedron", func() (mesh3d.Mesh, error) { return mesh3d.DodecahedronMesh(1, 2) })
	check("ConvexMesh", func() (mesh3d.Mesh, error) {
		return mesh3d.ConvexMesh([]math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0},
			{X: 0, Y: 0, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 0.2, Y: 0.8, Z: 0.9},
		})
	})
}

func TestProceduralInvalidInputs(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name string
		fn   func() (mesh3d.Mesh, error)
	}{
		{"plane zero width", func() (mesh3d.Mesh, error) { return mesh3d.PlaneMesh(0, 1, 1, 1) }},
		{"plane neg height", func() (mesh3d.Mesh, error) { return mesh3d.PlaneMesh(1, -1, 1, 1) }},
		{"plane NaN", func() (mesh3d.Mesh, error) { return mesh3d.PlaneMesh(nan, 1, 1, 1) }},
		{"plane zero seg", func() (mesh3d.Mesh, error) { return mesh3d.PlaneMesh(1, 1, 0, 1) }},
		{"box zero depth", func() (mesh3d.Mesh, error) { return mesh3d.BoxMesh(1, 1, 0, 1, 1, 1) }},
		{"box zero seg", func() (mesh3d.Mesh, error) { return mesh3d.BoxMesh(1, 1, 1, 1, 0, 1) }},
		{"circle seg < 3", func() (mesh3d.Mesh, error) { return mesh3d.CircleMesh(1, 2, mesh3d.CircleOptions{}) }},
		{"circle neg thetaLen", func() (mesh3d.Mesh, error) { return mesh3d.CircleMesh(1, 8, mesh3d.CircleOptions{ThetaLength: -1}) }},
		{"circle thetaLen > 2pi", func() (mesh3d.Mesh, error) { return mesh3d.CircleMesh(1, 8, mesh3d.CircleOptions{ThetaLength: 7}) }},
		{"ring inner >= outer", func() (mesh3d.Mesh, error) { return mesh3d.RingMesh(2, 1, 8, 1, mesh3d.RingOptions{}) }},
		{"ring neg inner", func() (mesh3d.Mesh, error) { return mesh3d.RingMesh(-1, 2, 8, 1, mesh3d.RingOptions{}) }},
		{"ring phiSegs 0", func() (mesh3d.Mesh, error) { return mesh3d.RingMesh(1, 2, 8, 0, mesh3d.RingOptions{}) }},
		{"sphere widthSegs < 3", func() (mesh3d.Mesh, error) { return mesh3d.SphereMesh(1, 2, 4, mesh3d.SphereOptions{}) }},
		{"sphere heightSegs < 2", func() (mesh3d.Mesh, error) { return mesh3d.SphereMesh(1, 8, 1, mesh3d.SphereOptions{}) }},
		{"sphere theta overflow", func() (mesh3d.Mesh, error) {
			return mesh3d.SphereMesh(1, 8, 4, mesh3d.SphereOptions{ThetaStart: 2, ThetaLength: 2})
		}},
		{"cylinder both radii zero", func() (mesh3d.Mesh, error) { return mesh3d.CylinderMesh(0, 0, 1, 8, 1, mesh3d.CylinderOptions{}) }},
		{"cylinder neg height", func() (mesh3d.Mesh, error) { return mesh3d.CylinderMesh(1, 1, -1, 8, 1, mesh3d.CylinderOptions{}) }},
		{"cone zero radius", func() (mesh3d.Mesh, error) { return mesh3d.ConeMesh(0, 1, 8, 1, mesh3d.ConeOptions{}) }},
		{"tetra neg detail", func() (mesh3d.Mesh, error) { return mesh3d.TetrahedronMesh(1, -1) }},
		{"octa Inf radius", func() (mesh3d.Mesh, error) { return mesh3d.OctahedronMesh(inf, 0) }},
		{"dodeca huge detail", func() (mesh3d.Mesh, error) { return mesh3d.DodecahedronMesh(1, 100) }},
		{"icosa zero radius", func() (mesh3d.Mesh, error) { return mesh3d.IcosahedronMesh(0, 0) }},
		{"torus knot zero p", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, 0.2, 16, 8, 0, 3) }},
		{"torus knot neg tube", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, -0.2, 16, 8, 2, 3) }},
		{"lathe 1 point", func() (mesh3d.Mesh, error) {
			return mesh3d.LatheMesh([]math3d.Vec2{{X: 1, Y: 0}}, 8, mesh3d.LatheOptions{})
		}},
		{"lathe negative X", func() (mesh3d.Mesh, error) {
			return mesh3d.LatheMesh([]math3d.Vec2{{X: -1, Y: 0}, {X: 1, Y: 1}}, 8, mesh3d.LatheOptions{})
		}},
		{"lathe all axis", func() (mesh3d.Mesh, error) {
			return mesh3d.LatheMesh([]math3d.Vec2{{X: 0, Y: 0}, {X: 0, Y: 1}}, 8, mesh3d.LatheOptions{})
		}},
		{"parametric nil fn", func() (mesh3d.Mesh, error) { return mesh3d.ParametricMesh(nil, 4, 4) }},
		{"parametric zero slices", func() (mesh3d.Mesh, error) {
			return mesh3d.ParametricMesh(func(u, v float32) math3d.Vec3 { return math3d.Vec3{X: u, Z: v} }, 0, 4)
		}},
		{"parametric NaN output", func() (mesh3d.Mesh, error) {
			return mesh3d.ParametricMesh(func(u, v float32) math3d.Vec3 { return math3d.Vec3{X: nan} }, 2, 2)
		}},
		{"parametric zero area", func() (mesh3d.Mesh, error) {
			return mesh3d.ParametricMesh(func(u, v float32) math3d.Vec3 { return math3d.Vec3{} }, 2, 2)
		}},
		{"shape too few points", func() (mesh3d.Mesh, error) {
			return mesh3d.ShapeMesh([]math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}}, nil)
		}},
		{"shape2d nil", func() (mesh3d.Mesh, error) { return mesh3d.Shape2DMesh(nil, 4) }},
		{"shape2d zero divisions", func() (mesh3d.Mesh, error) {
			s := math2d.NewShape2D().MoveTo(0, 0).LineTo(1, 0).LineTo(0, 1).ClosePath()
			return mesh3d.Shape2DMesh(s, 0)
		}},
		{"convex < 4 points", func() (mesh3d.Mesh, error) {
			return mesh3d.ConvexMesh([]math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}})
		}},
		{"convex NaN point", func() (mesh3d.Mesh, error) {
			return mesh3d.ConvexMesh([]math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: nan}})
		}},
		{"convex collinear", func() (mesh3d.Mesh, error) {
			return mesh3d.ConvexMesh([]math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}, {X: 3, Y: 3, Z: 3}})
		}},
		{"convex coplanar", func() (mesh3d.Mesh, error) {
			return mesh3d.ConvexMesh([]math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}, {X: 2, Y: 2, Z: 0}, {X: 0, Y: 2, Z: 0}, {X: 1, Y: 1, Z: 0}})
		}},
		// Overflow / budget guards across all procedural generators.
		{"plane seg overflow", func() (mesh3d.Mesh, error) { return mesh3d.PlaneMesh(1, 1, (1<<62)+1, 2) }},
		{"box seg overflow", func() (mesh3d.Mesh, error) { return mesh3d.BoxMesh(1, 1, 1, (1<<61)+1, 1, 1) }},
		{"circle seg over budget", func() (mesh3d.Mesh, error) { return mesh3d.CircleMesh(1, (1<<20)+1, mesh3d.CircleOptions{}) }},
		{"ring seg overflow", func() (mesh3d.Mesh, error) { return mesh3d.RingMesh(1, 2, (1<<62)+1, 2, mesh3d.RingOptions{}) }},
		{"sphere seg overflow", func() (mesh3d.Mesh, error) { return mesh3d.SphereMesh(1, (1<<62)+1, 2, mesh3d.SphereOptions{}) }},
		{"cylinder seg overflow", func() (mesh3d.Mesh, error) {
			return mesh3d.CylinderMesh(1, 1, 1, (1<<62)+1, 2, mesh3d.CylinderOptions{})
		}},
		{"torus knot seg overflow", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, 0.2, (1<<62)+1, 4, 2, 3) }},
		{"torus knot non-coprime 2,2", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, 0.2, 32, 8, 2, 2) }},
		{"torus knot non-coprime 4,6", func() (mesh3d.Mesh, error) { return mesh3d.TorusKnotMesh(1, 0.2, 32, 8, 4, 6) }},
		{"lathe seg overflow", func() (mesh3d.Mesh, error) {
			return mesh3d.LatheMesh([]math3d.Vec2{{X: 1, Y: 0}, {X: 1, Y: 1}}, (1<<62)+1, mesh3d.LatheOptions{})
		}},
		{"parametric seg overflow", func() (mesh3d.Mesh, error) {
			return mesh3d.ParametricMesh(func(u, v float32) math3d.Vec3 { return math3d.Vec3{X: u, Z: v} }, (1<<62)+1, 2)
		}},
		{"sphere tiny thetaLength at pole", func() (mesh3d.Mesh, error) {
			return mesh3d.SphereMesh(1, 8, 2, mesh3d.SphereOptions{ThetaStart: 0, ThetaLength: 1e-8})
		}},
		{"shape2d huge divisions", func() (mesh3d.Mesh, error) {
			s := math2d.NewShape2D().Arc(0, 0, 1, 0, 2*math.Pi, false).ClosePath()
			return mesh3d.Shape2DMesh(s, 1<<30)
		}},
	}

	for _, tc := range cases {
		if _, err := tc.fn(); !errors.Is(err, mesh3d.ErrInvalidMesh) {
			t.Errorf("%s: err = %v, want ErrInvalidMesh", tc.name, err)
		}
	}
}

func TestProceduralReviewRegressions(t *testing.T) {
	// 1. SphereMesh small valid ThetaLength near north pole emits valid non-empty triangles.
	polarCap, err := mesh3d.SphereMesh(1, 8, 2, mesh3d.SphereOptions{ThetaStart: 0, ThetaLength: 1e-4})
	if err != nil {
		t.Fatalf("SphereMesh small polar cap: %v", err)
	}
	assertProceduralValid(t, "SphereMesh small polar cap", polarCap)

	// 2. TorusKnotMesh with tiny positive radius keeps unit normals (scale-independent frame).
	tinyKnot, err := mesh3d.TorusKnotMesh(1e-13, 2e-14, 32, 8, 2, 3)
	if err != nil {
		t.Fatalf("TorusKnotMesh tiny radius: %v", err)
	}
	if err := tinyKnot.Validate(); err != nil {
		t.Fatalf("TorusKnotMesh tiny Validate: %v", err)
	}
	for i, n := range tinyKnot.Normals {
		if !(math.Abs(float64(n.Len())-1) <= 1e-3) {
			t.Fatalf("tiny TorusKnot normal[%d]=%v len=%v, want unit", i, n, n.Len())
		}
	}

	// 3. LatheMesh with duplicate consecutive points and descending profile (inner wall).
	dupLathe, err := mesh3d.LatheMesh([]math3d.Vec2{
		{X: 1, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: -1},
	}, 16, mesh3d.LatheOptions{})
	if err != nil {
		t.Fatalf("LatheMesh duplicate/descending: %v", err)
	}
	assertProceduralValid(t, "LatheMesh duplicate/descending", dupLathe)
	// Descending vertical segment (1,1)->(1,0) must have inward (-radial) normals.
	if !(dupLathe.Normals[0].Dot(math3d.Vec3{X: dupLathe.Positions[0].X, Z: dupLathe.Positions[0].Z}) < 0) {
		t.Errorf("descending lathe profile normal %v at %v should point inward", dupLathe.Normals[0], dupLathe.Positions[0])
	}

	// 4. ParametricMesh small-scale surface (scale <= 5e-4) keeps accurate analytic normals.
	const smallScale = float32(1e-4)
	smallPlane := func(u, v float32) math3d.Vec3 {
		return math3d.Vec3{X: smallScale * u, Y: smallScale * (u*u + v*v), Z: -smallScale * v}
	}
	sm, err := mesh3d.ParametricMesh(smallPlane, 8, 8)
	if err != nil {
		t.Fatalf("ParametricMesh small scale: %v", err)
	}
	assertProceduralValid(t, "ParametricMesh small scale", sm)
	for i, uv := range sm.UVs {
		// du = s*(1, 2u, 0), dv = s*(0, 2v, -1) -> du x dv = s^2*(-2u, 1, 2v)
		wantN := math3d.Vec3{X: -2 * uv.X, Y: 1, Z: 2 * uv.Y}.Norm()
		if !(sm.Normals[i].Sub(wantN).Len() <= 2e-3) {
			t.Fatalf("small-scale parametric normal[%d]=%v, want %v", i, sm.Normals[i], wantN)
		}
	}

	// 5. ShapeMesh normalizes CW outer + CCW hole into valid +Z facing mesh.
	cwOuter := []math3d.Vec2{{X: -2, Y: -2}, {X: -2, Y: 2}, {X: 2, Y: 2}, {X: 2, Y: -2}}
	ccwHole := []math3d.Vec2{{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5}}
	shapeNorm, err := mesh3d.ShapeMesh(cwOuter, [][]math3d.Vec2{ccwHole})
	if err != nil {
		t.Fatalf("ShapeMesh CW outer + CCW hole: %v", err)
	}
	assertProceduralValid(t, "ShapeMesh CW outer + CCW hole", shapeNorm)

	// 6. ConvexMesh on rotated float32 3x3x3 coplanar grid + duplicates.
	rot := math3d.QuatFromEuler(0.37, 0.81, -0.53)
	gridPts := make([]math3d.Vec3, 0, 54)
	for ix := -1; ix <= 1; ix++ {
		for iy := -1; iy <= 1; iy++ {
			for iz := -1; iz <= 1; iz++ {
				p := rot.RotateVec3(math3d.Vec3{X: float32(ix), Y: float32(iy), Z: float32(iz)})
				gridPts = append(gridPts, p, p) // duplicate every point
			}
		}
	}
	gridHull, err := mesh3d.ConvexMesh(gridPts)
	if err != nil {
		t.Fatalf("ConvexMesh rotated 3x3x3 grid: %v", err)
	}
	gridVol := assertWatertight(t, "ConvexMesh rotated 3x3x3 grid", gridHull, 2)
	if !(math.Abs(gridVol-8.0) <= 1e-3) {
		t.Errorf("ConvexMesh rotated 3x3x3 volume = %v, want 8", gridVol)
	}

	// 7. ConvexMesh on small 0.5-unit cube translated far off-origin to (1e6, 0, 0).
	const offX = float32(1e6)
	farCube := []math3d.Vec3{
		{X: offX, Y: 0, Z: 0}, {X: offX + 0.5, Y: 0, Z: 0},
		{X: offX, Y: 0.5, Z: 0}, {X: offX + 0.5, Y: 0.5, Z: 0},
		{X: offX, Y: 0, Z: 0.5}, {X: offX + 0.5, Y: 0, Z: 0.5},
		{X: offX, Y: 0.5, Z: 0.5}, {X: offX + 0.5, Y: 0.5, Z: 0.5},
	}
	farHull, err := mesh3d.ConvexMesh(farCube)
	if err != nil {
		t.Fatalf("ConvexMesh translated small cube: %v", err)
	}
	assertProceduralValid(t, "ConvexMesh translated small cube", farHull)
	if _, _, _, euler, boundary, nonManifold, _ := meshTopology(farHull); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("ConvexMesh translated small cube topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// 8. Pole-seam UV test on Octahedron (has exact poles (0,±1,0) and seam at X=0, Z>=0):
	// no triangle touching a pole should span > 0.5 in U.
	octa, err := mesh3d.OctahedronMesh(1, 1)
	if err != nil {
		t.Fatalf("OctahedronMesh: %v", err)
	}
	for i := 0; i+2 < len(octa.Indices); i += 3 {
		u0 := float64(octa.UVs[octa.Indices[i]].X)
		u1 := float64(octa.UVs[octa.Indices[i+1]].X)
		u2 := float64(octa.UVs[octa.Indices[i+2]].X)
		span := max(u0, u1, u2) - min(u0, u1, u2)
		if !(span <= 0.55) {
			t.Fatalf("Octahedron triangle %d UVs (%v, %v, %v) span %v across seam", i/3, u0, u1, u2, span)
		}
	}
}
