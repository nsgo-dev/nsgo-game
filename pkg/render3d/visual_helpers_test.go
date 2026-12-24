package render3d_test

import (
	"errors"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func assertAllLinesFinite(t *testing.T, lines []render3d.DebugLine) {
	t.Helper()
	for i, ln := range lines {
		for _, f := range []float32{ln.A.X, ln.A.Y, ln.A.Z, ln.B.X, ln.B.Y, ln.B.Z, ln.Width} {
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				t.Fatalf("line %d contains non-finite value: %+v", i, ln)
			}
		}
	}
}

type stubSkeleton struct {
	mats    []math3d.Mat4
	parents []int
}

func (s stubSkeleton) WorldJointMatrices() []math3d.Mat4 { return s.mats }
func (s stubSkeleton) JointParents() []int               { return s.parents }

func TestDebugDrawHelpersGeometryAndDegenerates(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	col := core.RGB(0x22c55e)

	t.Run("Arrow", func(t *testing.T) {
		var dd render3d.DebugDraw
		dd.Arrow(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{X: 0, Y: 2, Z: 0}, 4, 0.8, 0.3, col)
		if got := len(dd.Lines()); got != 9 {
			t.Fatalf("Arrow line count = %d, want 9", got)
		}
		assertAllLinesFinite(t, dd.Lines())
		shaft := dd.Lines()[0]
		wantTip := math3d.Vec3{X: 1, Y: 6, Z: 3}
		if !shaft.B.ApproxEqual(wantTip, 1e-4) {
			t.Fatalf("Arrow tip = %v, want %v", shaft.B, wantTip)
		}

		// headLength > length clamps cleanly to length.
		dd.Clear()
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3UnitX(), 2, 10, 0, col)
		if len(dd.Lines()) != 9 {
			t.Fatalf("Arrow clamped headLength count = %d, want 9", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())

		// Degenerates emit zero lines.
		dd.Clear()
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3Zero(), 2, 0.4, 0.2, col)
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3UnitX(), 0, 0.4, 0.2, col)
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3UnitX(), -1, 0.4, 0.2, col)
		dd.Arrow(math3d.Vec3{X: nan}, math3d.Vec3UnitX(), 2, 0.4, 0.2, col)
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3{Y: inf}, 2, 0.4, 0.2, col)
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3UnitX(), nan, 0.4, 0.2, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("degenerate Arrows emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("OBB", func(t *testing.T) {
		var dd render3d.DebugDraw
		rot := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), math.Pi/2)
		dd.OBB(math3d.Vec3{X: 1, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 1, Z: 0.5}, rot, col)
		if len(dd.Lines()) != 12 {
			t.Fatalf("OBB line count = %d, want 12", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		// After 90 deg rotation about +Y, local X extent (2) maps to Z extent (2) and local Z (0.5) maps to X (0.5).
		var maxAbsZ float32
		for _, ln := range dd.Lines() {
			if az := float32(math.Abs(float64(ln.A.Z))); math.IsNaN(float64(az)) || az > maxAbsZ {
				maxAbsZ = az
			}
		}
		if !math3d.ApproxEqual(maxAbsZ, 2, 1e-4) {
			t.Fatalf("rotated OBB max |Z| = %v, want 2", maxAbsZ)
		}

		// Zero quaternion treated as identity.
		dd.Clear()
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Quat{}, col)
		if len(dd.Lines()) != 12 {
			t.Fatalf("zero-quat OBB line count = %d, want 12", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())

		// Degenerates emit zero lines.
		dd.Clear()
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3Zero(), math3d.QuatIdentity(), col)
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3{X: -1, Y: 1, Z: 1}, math3d.QuatIdentity(), col)
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3{X: nan, Y: 1, Z: 1}, math3d.QuatIdentity(), col)
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Quat{W: nan}, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("degenerate OBBs emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("Plane", func(t *testing.T) {
		var dd render3d.DebugDraw
		dd.Plane(math3d.Vec3{Y: 2}, math3d.Vec3UnitY(), 4, col)
		if len(dd.Lines()) != 15 {
			t.Fatalf("Plane line count = %d, want 15", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())

		// Degenerates emit 0 lines.
		dd.Clear()
		dd.Plane(math3d.Vec3Zero(), math3d.Vec3Zero(), 4, col)
		dd.Plane(math3d.Vec3Zero(), math3d.Vec3UnitY(), 0, col)
		dd.Plane(math3d.Vec3{X: inf}, math3d.Vec3UnitY(), 4, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("degenerate Planes emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("PolarGrid", func(t *testing.T) {
		var dd render3d.DebugDraw
		dd.PolarGrid(math3d.Vec3{X: 1, Y: 3, Z: -2}, 5, 8, 4, col)
		// 4 circles * max(8, 24) + 8 radials = 4*24 + 8 = 104.
		if len(dd.Lines()) != 104 {
			t.Fatalf("PolarGrid line count = %d, want 104", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		for i, ln := range dd.Lines() {
			if !math3d.ApproxEqual(ln.A.Y, 3, 1e-4) || !math3d.ApproxEqual(ln.B.Y, 3, 1e-4) {
				t.Fatalf("PolarGrid line %d not on Y=3 plane: %+v", i, ln)
			}
		}

		// Excessive counts are capped safely.
		dd.Clear()
		dd.PolarGrid(math3d.Vec3Zero(), 10, 100000, 100000, col)
		if len(dd.Lines()) == 0 || len(dd.Lines()) > 256*128+256 {
			t.Fatalf("PolarGrid capped count = %d, out of expected cap", len(dd.Lines()))
		}

		// Degenerates emit 0 lines.
		dd.Clear()
		dd.PolarGrid(math3d.Vec3Zero(), 0, 8, 4, col)
		dd.PolarGrid(math3d.Vec3Zero(), -2, 8, 4, col)
		dd.PolarGrid(math3d.Vec3Zero(), nan, 8, 4, col)
		dd.PolarGrid(math3d.Vec3Zero(), 5, 0, 0, col)
		dd.PolarGrid(math3d.Vec3Zero(), 5, -4, -2, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("degenerate PolarGrids emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("LightsAndProbeAndFrustum", func(t *testing.T) {
		var dd render3d.DebugDraw
		dd.DirectionalLight(math3d.Vec3{Y: 5}, math3d.Vec3{Y: -1}, 2, col)
		if len(dd.Lines()) == 0 {
			t.Fatal("DirectionalLight emitted 0 lines")
		}
		assertAllLinesFinite(t, dd.Lines())

		dd.Clear()
		dd.SpotLight(math3d.Vec3{Y: 4}, math3d.Vec3{Y: -1}, math3d.DegToRad(15), math3d.DegToRad(35), 8, col)
		spotWithInner := len(dd.Lines())
		assertAllLinesFinite(t, dd.Lines())
		dd.Clear()
		dd.SpotLight(math3d.Vec3{Y: 4}, math3d.Vec3{Y: -1}, 0, math3d.DegToRad(120), 0, col) // clamped angle & default range
		if len(dd.Lines()) == 0 || len(dd.Lines()) >= spotWithInner {
			t.Fatalf("SpotLight without inner count = %d, with inner = %d", len(dd.Lines()), spotWithInner)
		}
		assertAllLinesFinite(t, dd.Lines())

		dd.Clear()
		dd.PointLight(math3d.Vec3{X: 1, Y: 2, Z: 3}, 3, col)
		if len(dd.Lines()) != 12+3*24 {
			t.Fatalf("PointLight count = %d, want %d", len(dd.Lines()), 12+3*24)
		}
		assertAllLinesFinite(t, dd.Lines())

		dd.Clear()
		dd.RectAreaLight(math3d.Vec3{Y: 3}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), 2, 1, col)
		if len(dd.Lines()) != 6+9 {
			t.Fatalf("RectAreaLight count = %d, want 15", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		// Normal arrow shaft should point along up x right = (0,1,0) x (1,0,0) = (0,0,-1).
		arrowShaft := dd.Lines()[6]
		arrowDir := arrowShaft.B.Sub(arrowShaft.A).Norm()
		if !arrowDir.ApproxEqual(math3d.Vec3{Z: -1}, 1e-4) {
			t.Fatalf("RectAreaLight normal dir = %v, want (0,0,-1)", arrowDir)
		}

		// Collinear right/up rejected.
		dd.Clear()
		dd.RectAreaLight(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3{X: -2}, 2, 1, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("collinear RectAreaLight emitted %d lines, want 0", len(dd.Lines()))
		}

		dd.Clear()
		dd.ReflectionProbe(math3d.Vec3{Y: 1}, math3d.Vec3{X: -2, Y: 0, Z: -2}, math3d.Vec3{X: 2, Y: 3, Z: 2}, col)
		if len(dd.Lines()) != 12+12+3+2 {
			t.Fatalf("ReflectionProbe count = %d, want 29", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		// Inverted box rejected.
		dd.Clear()
		dd.ReflectionProbe(math3d.Vec3Zero(), math3d.Vec3{X: 2}, math3d.Vec3{X: -2}, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("inverted ReflectionProbe emitted %d lines, want 0", len(dd.Lines()))
		}

		// CameraFrustum: forward-Z and reversed-Z both produce 15 segments (12 frustum + 3 up-triangle).
		for _, revZ := range []bool{false, true} {
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.5, 50)
			cam.Projection.ReversedZ = revZ
			invVP, ok := cam.ViewProj().Inverse()
			if !ok {
				t.Fatalf("revZ=%v: ViewProj not invertible", revZ)
			}
			dd.Clear()
			dd.CameraFrustum(invVP, col)
			if len(dd.Lines()) != 15 {
				t.Fatalf("revZ=%v: CameraFrustum count = %d, want 15", revZ, len(dd.Lines()))
			}
			assertAllLinesFinite(t, dd.Lines())
			// Up-triangle apex (last line's A) must lie strictly above the near plane top edge (+Y).
			nearTopY := dd.Lines()[2].A.Y
			apexY := dd.Lines()[14].A.Y
			if !(apexY > nearTopY) {
				t.Fatalf("revZ=%v: CameraFrustum up-triangle apex Y (%v) not above near top (%v)", revZ, apexY, nearTopY)
			}
		}

		// Singular/NaN invViewProj rejected.
		dd.Clear()
		dd.CameraFrustum(math3d.Mat4{}, col)
		dd.CameraFrustum(math3d.Mat4{nan}, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("singular CameraFrustum emitted %d lines, want 0", len(dd.Lines()))
		}

		// Legacy Frustum remains backward compatible.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.5, 20)
		invVP, _ := cam.ViewProj().Inverse()
		dd.Clear()
		dd.Frustum(invVP, col)
		if len(dd.Lines()) != 12 {
			t.Fatalf("legacy Frustum count = %d, want 12", len(dd.Lines()))
		}
	})

	t.Run("Skeleton", func(t *testing.T) {
		var dd render3d.DebugDraw
		mats := []math3d.Mat4{
			math3d.Translate(math3d.Vec3{Y: 0}),
			math3d.Translate(math3d.Vec3{Y: 1}),
			math3d.Translate(math3d.Vec3{X: 0.5, Y: 2}),
		}
		parents := []int{-1, 0, 1}
		dd.Skeleton(mats, parents, col)
		// 3 joints * 3 ticks + 2 bones * 12 edges = 33 segments.
		if len(dd.Lines()) != 33 {
			t.Fatalf("Skeleton count = %d, want 33", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())

		// SkeletonFrom wrapper.
		dd.Clear()
		dd.SkeletonFrom(stubSkeleton{mats: mats, parents: parents}, col)
		if len(dd.Lines()) != 33 {
			t.Fatalf("SkeletonFrom count = %d, want 33", len(dd.Lines()))
		}
		dd.SkeletonFrom(nil, col)

		// Pathological inputs: cyclic parents, self-parent, out-of-range, coincident joints, non-finite joint, nil parents.
		badMats := []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: 0}),
			math3d.Translate(math3d.Vec3{X: 0}), // coincident with 0
			math3d.Translate(math3d.Vec3{X: 1}),
			{nan}, // non-finite
		}
		badParents := []int{0, 0, 99, 2} // self-parent, coincident, out-of-range, non-finite child
		dd.Clear()
		dd.Skeleton(badMats, badParents, col)
		assertAllLinesFinite(t, dd.Lines())
		// 3 finite joints * 3 ticks = 9 segments (no valid non-degenerate bones).
		if len(dd.Lines()) != 9 {
			t.Fatalf("pathological Skeleton count = %d, want 9", len(dd.Lines()))
		}

		// Rootless (all nil parents) still draws joint ticks cleanly.
		dd.Clear()
		dd.Skeleton(mats, nil, col)
		if len(dd.Lines()) != 9 {
			t.Fatalf("rootless Skeleton count = %d, want 9", len(dd.Lines()))
		}
		dd.Clear()
		dd.Skeleton(nil, nil, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("empty Skeleton emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("VertexNormalsAndTangents", func(t *testing.T) {
		// Slanted triangle in XY/Z space to test non-uniform scale inverse-transpose normal transform.
		p0 := math3d.Vec3{X: 0, Y: 0, Z: 0}
		p1 := math3d.Vec3{X: 1, Y: 0, Z: 0}
		p2 := math3d.Vec3{X: 0, Y: 1, Z: 1}
		e1 := p1.Sub(p0)
		e2 := p2.Sub(p0)
		nrm := e1.Cross(e2).Norm()
		tan := e1.Norm().Vec4(1)

		mesh := render3d.Mesh{
			Positions: []math3d.Vec3{p0, p1, p2},
			Normals:   []math3d.Vec3{nrm, nrm, nrm},
			Tangents:  []math3d.Vec4{tan, tan, tan},
		}
		// Non-uniform scale + rotation + translation.
		world := math3d.Translate(math3d.Vec3{X: 2, Y: -1, Z: 3}).
			Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 2, Z: 0.5}.Norm(), 0.7).ToMat4()).
			Mul(math3d.Scale(math3d.Vec3{X: 3.0, Y: 0.4, Z: 1.8}))

		var dd render3d.DebugDraw
		dd.VertexNormals(mesh, world, 0.5, col)
		if len(dd.Lines()) != 3 {
			t.Fatalf("VertexNormals count = %d, want 3", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())

		wp0 := world.TransformPoint(p0)
		wp1 := world.TransformPoint(p1)
		wp2 := world.TransformPoint(p2)
		we1 := wp1.Sub(wp0).Norm()
		we2 := wp2.Sub(wp0).Norm()
		for i, ln := range dd.Lines() {
			gotDir := ln.B.Sub(ln.A)
			if !math3d.ApproxEqual(gotDir.Len(), 0.5, 1e-4) {
				t.Fatalf("normal %d length = %v, want 0.5", i, gotDir.Len())
			}
			uDir := gotDir.Norm()
			if !(math.Abs(float64(uDir.Dot(we1))) <= 1e-4) || !(math.Abs(float64(uDir.Dot(we2))) <= 1e-4) {
				t.Fatalf("normal %d not perpendicular to non-uniformly scaled triangle (dots: %v, %v)", i, uDir.Dot(we1), uDir.Dot(we2))
			}
		}

		// VertexTangents transforms along we1.
		dd.Clear()
		dd.VertexTangents(mesh, world, 0.25, col)
		if len(dd.Lines()) != 3 {
			t.Fatalf("VertexTangents count = %d, want 3", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		for i, ln := range dd.Lines() {
			gotDir := ln.B.Sub(ln.A)
			if !math3d.ApproxEqual(gotDir.Len(), 0.25, 1e-4) {
				t.Fatalf("tangent %d length = %v, want 0.25", i, gotDir.Len())
			}
			if !gotDir.Norm().ApproxEqual(we1, 1e-4) {
				t.Fatalf("tangent %d dir = %v, want %v", i, gotDir.Norm(), we1)
			}
		}

		// Singular matrix (zero scale on Y) and empty mesh handled cleanly.
		dd.Clear()
		dd.VertexNormals(mesh, math3d.Scale(math3d.Vec3{X: 1, Y: 0, Z: 1}), 0.5, col)
		dd.VertexNormals(render3d.Mesh{}, world, 0.5, col)
		dd.VertexTangents(render3d.Mesh{}, world, 0.5, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("singular/empty mesh emitted %d lines, want 0", len(dd.Lines()))
		}
	})
}

func TestDebugDrawHelpersZeroAllocsSteadyState(t *testing.T) {
	col := core.RGB(0x38bdf8)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2, Z: 6}, math3d.DegToRad(60), 1.5, 0.1, 50)
	invVP, _ := cam.ViewProj().Inverse()
	mats := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{Y: 0}),
		math3d.Translate(math3d.Vec3{Y: 1}),
		math3d.Translate(math3d.Vec3{Y: 2}),
	}
	parents := []int{-1, 0, 1}
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Tangents:  []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
	}
	world := math3d.Scale(math3d.Vec3{X: 2, Y: 1, Z: 0.5})
	rot := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), 0.5)

	var dd render3d.DebugDraw
	emitAll := func() {
		dd.Clear()
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3UnitY(), 2, 0.4, 0.15, col)
		dd.OBB(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 2, Z: 1}, rot, col)
		dd.Plane(math3d.Vec3Zero(), math3d.Vec3UnitY(), 4, col)
		dd.PolarGrid(math3d.Vec3Zero(), 5, 8, 4, col)
		dd.DirectionalLight(math3d.Vec3{Y: 5}, math3d.Vec3{Y: -1}, 1.5, col)
		dd.SpotLight(math3d.Vec3{Y: 4}, math3d.Vec3{Y: -1}, 0.2, 0.5, 6, col)
		dd.PointLight(math3d.Vec3{X: 2}, 3, col)
		dd.RectAreaLight(math3d.Vec3{Y: 2}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), 2, 1, col)
		dd.ReflectionProbe(math3d.Vec3{Y: 1}, math3d.Vec3{X: -2, Y: 0, Z: -2}, math3d.Vec3{X: 2, Y: 2, Z: 2}, col)
		dd.CameraFrustum(invVP, col)
		dd.Skeleton(mats, parents, col)
		dd.VertexNormals(mesh, world, 0.5, col)
		dd.VertexTangents(mesh, world, 0.5, col)
	}
	// Warm up slice capacity once.
	emitAll()
	if len(dd.Lines()) == 0 {
		t.Fatal("warm-up emitted 0 lines")
	}
	if allocs := testing.AllocsPerRun(50, emitAll); allocs != 0 {
		t.Fatalf("steady-state DebugDraw helpers allocs = %.2f, want 0", allocs)
	}
}

func TestDebugLineRendererDepthModesAndReversedZ(t *testing.T) {
	const (
		width  = 160
		height = 120
	)

	// Opaque gray wall covering the left half of the viewport at z = -5.
	wallMesh := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -5, Y: -3, Z: -5},
			{X: 0, Y: -3, Z: -5},
			{X: 0, Y: 3, Z: -5},
			{X: -5, Y: 3, Z: -5},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	renderScene := func(t *testing.T, mode render3d.DebugDepthMode, reversedZ bool, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), float32(width)/float32(height), 0.5, 50)
		cam.Projection.ReversedZ = reversedZ

		var dd render3d.DebugDraw
		// Horizontal bright green line behind the wall (z = -7), spanning left (behind wall) to right (unoccluded).
		dd.LineWidth(math3d.Vec3{X: -4, Y: 0, Z: -7}, math3d.Vec3{X: 4, Y: 0, Z: -7}, core.RGB(0x00ff00), 6)
		// Also include a near-plane-crossing line (from behind camera z=+1 to z=-6) on the bottom right.
		dd.LineWidth(math3d.Vec3{X: 1.5, Y: -1.0, Z: 1.0}, math3d.Vec3{X: 1.5, Y: -1.0, Z: -6.0}, core.RGB(0xff3333), 4)

		var (
			camBuf   *render3d.CameraBuffer
			defaults *render3d.MaterialDefaults
			wallGPU  *render3d.GPUColoredMesh
			wallMat  *render3d.GPUUnlitMaterial
			wallPipe *gpu.Pipeline
			dbgGPU   *render3d.DebugLineRenderer
		)
		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
				return err
			}
			if wallGPU, err = render3d.UploadColoredMesh(cx, dev, wallMesh, render3d.MeshUpload{Label: "wall"}); err != nil {
				return err
			}
			wm := render3d.DefaultUnlitMaterial()
			wm.BaseColorFactor = [4]float32{0.2, 0.2, 0.25, 1.0}
			if wallMat, err = render3d.NewGPUUnlitMaterial(cx, dev, defaults, wm, render3d.MaterialUpload{Label: "wall"}); err != nil {
				return err
			}
			if wallPipe, err = render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
				ColorFormat:  dev.SurfaceFormat(),
				DepthFormat:  gpu.FormatDepth24Plus,
				DepthCompare: render3d.DepthCompare(reversedZ),
				AlphaMode:    render3d.AlphaOpaque,
			}); err != nil {
				return err
			}
			dbgGPU, err = render3d.NewDebugLineRenderer(cx, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
				ColorFormat:    dev.SurfaceFormat(),
				DepthFormat:    gpu.FormatDepth24Plus,
				DepthMode:      mode,
				XRayAlpha:      0.3,
				ReversedZ:      reversedZ,
				ViewportWidth:  width,
				ViewportHeight: height,
				Capacity:       1, // force dynamic grow
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x0a0d14))
			pass.ClearDepth(render3d.ClearDepth(reversedZ))
			camBuf.WriteCamera(cam)

			pass.SetPipeline(wallPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			wallMat.Bind(pass)
			wallGPU.Draw(pass)

			if err := dbgGPU.Upload(&dd); err != nil {
				return err
			}
			return dbgGPU.Draw(pass, camBuf.BindGroup())
		})
	}

	// Sample green channel at center row y = height/2 on occluded left (x = width/4) vs visible right (x = 3*width/4).
	for _, revZ := range []bool{false, true} {
		name := "forward-z"
		if revZ {
			name = "reversed-z"
		}
		t.Run(name, func(t *testing.T) {
			midY := height / 2
			leftX := width / 4
			rightX := 3 * width / 4

			imgTest := renderScene(t, render3d.DebugDepthTest, revZ)
			leftTest := imgTest.RGBAAt(leftX, midY)
			rightTest := imgTest.RGBAAt(rightX, midY)
			if rightTest.G < 200 {
				t.Fatalf("DebugDepthTest visible right pixel = %+v, want bright green", rightTest)
			}
			if leftTest.G > 145 {
				t.Fatalf("DebugDepthTest occluded left pixel = %+v, want wall color without green line", leftTest)
			}

			imgXRay := renderScene(t, render3d.DebugDepthXRay, revZ)
			leftXRay := imgXRay.RGBAAt(leftX, midY)
			rightXRay := imgXRay.RGBAAt(rightX, midY)
			if rightXRay.G < 200 {
				t.Fatalf("DebugDepthXRay visible right pixel = %+v, want bright green", rightXRay)
			}
			if leftXRay.G <= leftTest.G+20 {
				t.Fatalf("DebugDepthXRay occluded left pixel = %+v, want dimmed green strictly above wall %+v", leftXRay, leftTest)
			}
			if leftXRay.G >= rightXRay.G-30 {
				t.Fatalf("DebugDepthXRay occluded left pixel = %+v should be dimmer than visible right %+v", leftXRay, rightXRay)
			}

			imgAlways := renderScene(t, render3d.DebugDepthAlways, revZ)
			leftAlways := imgAlways.RGBAAt(leftX, midY)
			if leftAlways.G < 200 {
				t.Fatalf("DebugDepthAlways occluded left pixel = %+v, want full bright green", leftAlways)
			}
		})
	}
}

func TestDebugLineRendererLifecycleAndErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	if _, err := render3d.NewDebugLineRenderer(nil, nil, camBuf.Layout(), render3d.DebugLineRendererOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil dev = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewDebugLineRenderer(nil, dev, nil, render3d.DebugLineRendererOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("nil camLayout = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewDebugLineRenderer(nil, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{DepthMode: render3d.DebugDepthMode(9)}); !errors.Is(err, render3d.ErrInvalidDebugLineRenderer) {
		t.Fatalf("bad depth mode = %v, want ErrInvalidDebugLineRenderer", err)
	}

	r, err := render3d.NewDebugLineRenderer(nil, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		DepthMode:   render3d.DebugDepthXRay,
		Capacity:    2,
	})
	if err != nil {
		t.Fatalf("NewDebugLineRenderer: %v", err)
	}
	if !r.Valid() {
		t.Fatal("renderer should be valid")
	}

	// Empty upload.
	if err := r.UploadLines(nil, 1.5); err != nil || r.SegmentCount() != 0 || r.VertexCount() != 0 {
		t.Fatalf("empty UploadLines = (%v, segs=%d, verts=%d)", err, r.SegmentCount(), r.VertexCount())
	}

	// Dynamic grow beyond initial capacity (2 -> 10 segments).
	var dd render3d.DebugDraw
	for i := range 10 {
		dd.Line(math3d.Vec3{X: float32(i)}, math3d.Vec3{X: float32(i), Y: 1}, core.RGB(0xffffff))
	}
	if err := r.Upload(&dd); err != nil {
		t.Fatalf("growing Upload: %v", err)
	}
	if r.SegmentCount() != 10 || r.VertexCount() != 60 {
		t.Fatalf("after grow: segs=%d verts=%d, want 10/60", r.SegmentCount(), r.VertexCount())
	}

	// Idempotent Close & nil receiver safety.
	if err := r.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if r.Valid() {
		t.Fatal("closed renderer should not be Valid")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	var nilR *render3d.DebugLineRenderer
	if nilR.Valid() || nilR.SegmentCount() != 0 || nilR.VertexCount() != 0 {
		t.Fatal("nil DebugLineRenderer returned non-zero state")
	}
	if err := nilR.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

// TestDebugLineRendererViewportTracksSurfaceSize checks that a renderer created without a viewport sizes line widths against the surface's current size at each draw, so a line keeps its width after the surface is resized, and that SetViewport overrides and then releases that tracking.
func TestDebugLineRendererViewportTracksSurfaceSize(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	r, err := render3d.NewDebugLineRenderer(nil, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthMode:   render3d.DebugDepthAlways,
	})
	if err != nil {
		t.Fatalf("NewDebugLineRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	const lineWidth = 8
	var dd render3d.DebugDraw
	dd.LineWidth(math3d.Vec3{X: -10, Z: -5}, math3d.Vec3{X: 10, Z: -5}, core.RGB(0x00ff00), lineWidth)

	// thickness renders the horizontal line at the surface's current size and counts the green rows in the center column.
	thickness := func(t *testing.T) int {
		t.Helper()
		w, h := dev.SurfaceSize()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), float32(w)/float32(h), 0.5, 50)
		camBuf.WriteCamera(cam)
		r.BeginFrame()
		if err := r.Upload(&dd); err != nil {
			t.Fatalf("Upload: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		if err := r.Draw(pass, camBuf.BindGroup()); err != nil {
			t.Fatalf("Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		rows := 0
		for y := range h {
			if img.RGBAAt(w/2, y).G > 128 {
				rows++
			}
		}
		return rows
	}

	if got := thickness(t); got < lineWidth-1 || got > lineWidth+1 {
		t.Fatalf("line thickness at 64x48 = %d px, want %d", got, lineWidth)
	}
	sr.Resize(128, 96)
	if got := thickness(t); got < lineWidth-1 || got > lineWidth+1 {
		t.Fatalf("line thickness after resizing to 128x96 = %d px, want %d", got, lineWidth)
	}
	// A viewport half the surface size (a 2x content scale with widths in points) doubles the width in pixels.
	r.SetViewport(64, 48)
	if got := thickness(t); got < 2*lineWidth-1 || got > 2*lineWidth+1 {
		t.Fatalf("line thickness with a 64x48 viewport on a 128x96 surface = %d px, want %d", got, 2*lineWidth)
	}
	r.SetViewport(0, 0)
	if got := thickness(t); got < lineWidth-1 || got > lineWidth+1 {
		t.Fatalf("line thickness after SetViewport(0, 0) = %d px, want %d", got, lineWidth)
	}
}

func TestInfiniteGridRenderAxesFadeDepthAndLifecycle(t *testing.T) {
	const (
		width  = 200
		height = 150
	)

	// Opaque foreground pillar standing on y=0 near (0, 0, -2) to verify depth intersection/occlusion of the grid.
	pillarMesh := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -0.45, Y: -0.5, Z: -2.0},
			{X: 0.45, Y: -0.5, Z: -2.0},
			{X: 0.45, Y: 2.0, Z: -2.0},
			{X: -0.45, Y: 2.0, Z: -2.0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	for _, revZ := range []bool{false, true} {
		name := "forward-z"
		if revZ {
			name = "reversed-z"
		}
		t.Run(name, func(t *testing.T) {
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.6, Y: 2.2, Z: 5.5}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 150)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -4}, math3d.Vec3Up())
			cam.Projection.ReversedZ = revZ

			var (
				camBuf   *render3d.CameraBuffer
				defaults *render3d.MaterialDefaults
				pilGPU   *render3d.GPUColoredMesh
				pilMat   *render3d.GPUUnlitMaterial
				pilPipe  *gpu.Pipeline
				grid     *render3d.InfiniteGrid
			)

			img := renderGPUView(t, width, height, nil, func(cx *core.Scope, dev *gpu.Device) error {
				var err error
				if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
					return err
				}
				if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
					return err
				}
				if pilGPU, err = render3d.UploadColoredMesh(cx, dev, pillarMesh, render3d.MeshUpload{Label: "pillar"}); err != nil {
					return err
				}
				pm := render3d.DefaultUnlitMaterial()
				pm.BaseColorFactor = [4]float32{0.85, 0.85, 0.02, 1.0} // bright yellow pillar
				if pilMat, err = render3d.NewGPUUnlitMaterial(cx, dev, defaults, pm, render3d.MaterialUpload{Label: "pillar"}); err != nil {
					return err
				}
				if pilPipe, err = render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
					ColorFormat:  dev.SurfaceFormat(),
					DepthFormat:  gpu.FormatDepth24Plus,
					DepthCompare: render3d.DepthCompare(revZ),
					AlphaMode:    render3d.AlphaOpaque,
				}); err != nil {
					return err
				}
				grid, err = render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
					MinorStep:   1.0,
					MajorEvery:  5,
					MinorColor:  core.RGBA(0x94a3b8, 0.6),
					MajorColor:  core.RGBA(0xe2e8f0, 0.85),
					XAxisColor:  core.RGBA(0xff2020, 1.0),
					ZAxisColor:  core.RGBA(0x2060ff, 1.0),
					FadeStart:   8,
					FadeEnd:     25,
					YOffset:     0,
					ReversedZ:   revZ,
					ColorFormat: dev.SurfaceFormat(),
					DepthFormat: gpu.FormatDepth24Plus,
				})
				return err
			}, func(pass *gpu.RenderPass) error {
				pass.ClearColor(core.RGB(0x0b1020))
				pass.ClearDepth(render3d.ClearDepth(revZ))
				camBuf.WriteCamera(cam)

				pass.SetPipeline(pilPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				pilMat.Bind(pass)
				pilGPU.Draw(pass)

				grid.Draw(pass, camBuf.BindGroup())
				return nil
			})

			var xAxisPx, zAxisPx, gridLinePx, yellowPillarPx int
			for y := range height {
				for x := range width {
					c := img.RGBAAt(x, y)
					if c.R > 160 && c.G > 160 && c.B < 100 {
						yellowPillarPx++
						continue
					}
					if int(c.R)-int(c.B) > 55 && c.R > 80 {
						xAxisPx++
					} else if int(c.B)-int(c.R) > 55 && c.B > 80 {
						zAxisPx++
					} else if c.R > 30 || c.G > 35 || c.B > 55 {
						gridLinePx++
					}
				}
			}
			if xAxisPx == 0 {
				t.Fatalf("revZ=%v: expected highlighted red X-axis pixels, got 0", revZ)
			}
			if zAxisPx == 0 {
				t.Fatalf("revZ=%v: expected highlighted blue Z-axis pixels, got 0", revZ)
			}
			if gridLinePx < 50 {
				t.Fatalf("revZ=%v: expected non-empty grid pixels, got %d", revZ, gridLinePx)
			}
			if yellowPillarPx < 50 {
				t.Fatalf("revZ=%v: foreground pillar should remain visible over occluded grid, got %d px", revZ, yellowPillarPx)
			}
			// Top sky row (above horizon) must stay clear background color (0x0b, 0x10, 0x20).
			sky := img.RGBAAt(width/2, 2)
			if sky.R > 20 || sky.G > 25 || sky.B > 40 {
				t.Fatalf("revZ=%v: sky pixel (above horizon) = %+v, want clear background", revZ, sky)
			}
			// Horizon fade check: foreground ground band should have higher average brightness than the far faded band.
			var nearSum, farSum int64
			for y := height - 25; y < height-5; y++ {
				for x := 10; x < width-10; x++ {
					c := img.RGBAAt(x, y)
					nearSum += int64(c.R) + int64(c.G) + int64(c.B)
				}
			}
			for y := 2; y < 22; y++ {
				for x := 10; x < width-10; x++ {
					c := img.RGBAAt(x, y)
					farSum += int64(c.R) + int64(c.G) + int64(c.B)
				}
			}
			if nearSum <= farSum {
				t.Fatalf("revZ=%v: expected foreground grid band (%d) brighter than distant horizon/sky band (%d)", revZ, nearSum, farSum)
			}
		})
	}

	// WebGL2 / GLES 3.0 (NoGPUCompute) compatibility smoke check.
	t.Run("webgl2-gles3", func(t *testing.T) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.6, Y: 2.2, Z: 5.5}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 150)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -4}, math3d.Vec3Up())
		var (
			camBuf *render3d.CameraBuffer
			grid   *render3d.InfiniteGrid
		)
		img := renderGPUView(t, width, height, []nsgotest.Option{nsgotest.NoGPUCompute()}, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			grid, err = render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x0b1020))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)
			grid.Draw(pass, camBuf.BindGroup())
			return nil
		})
		lit := 0
		for y := range height {
			for x := range width {
				c := img.RGBAAt(x, y)
				if c.R > 30 || c.G > 35 || c.B > 55 {
					lit++
				}
			}
		}
		if lit < 30 {
			t.Fatalf("webgl2-gles3 InfiniteGrid rendered %d non-bg pixels, want >= 30", lit)
		}
	})

	// Lifecycle & validation errors.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	if _, err := render3d.NewInfiniteGrid(nil, nil, camBuf.Layout(), render3d.InfiniteGridOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil dev = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewInfiniteGrid(nil, dev, nil, render3d.InfiniteGridOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("nil camLayout = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewInfiniteGrid(nil, dev, camBuf.Layout(), render3d.InfiniteGridOptions{MinorStep: -1}); !errors.Is(err, render3d.ErrInvalidInfiniteGrid) {
		t.Fatalf("negative MinorStep = %v, want ErrInvalidInfiniteGrid", err)
	}
	if _, err := render3d.NewInfiniteGrid(nil, dev, camBuf.Layout(), render3d.InfiniteGridOptions{YOffset: float32(math.NaN())}); !errors.Is(err, render3d.ErrInvalidInfiniteGrid) {
		t.Fatalf("NaN YOffset = %v, want ErrInvalidInfiniteGrid", err)
	}

	g, err := render3d.NewInfiniteGrid(nil, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewInfiniteGrid: %v", err)
	}
	if err := g.Update(render3d.InfiniteGridOptions{MinorStep: 0.5, MajorEvery: 4, YOffset: 1.5}); err != nil {
		t.Fatalf("InfiniteGrid.Update: %v", err)
	}
	if got := g.Options(); got.MinorStep != 0.5 || got.MajorEvery != 4 || got.YOffset != 1.5 {
		t.Fatalf("updated options = %+v", got)
	}
	if err := g.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if g.Valid() {
		t.Fatal("closed InfiniteGrid should not be Valid")
	}
	if err := g.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	var nilG *render3d.InfiniteGrid
	if nilG.Valid() {
		t.Fatal("nil InfiniteGrid should not be Valid")
	}
	if err := nilG.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestViewHelperProjectionHitTestTargetOrientationsAndSnap(t *testing.T) {
	vp := core.Bounds{
		Origin: core.Point{X: 0, Y: 0},
		Size:   core.Size{Width: 800, Height: 600},
	}

	// Verify corner placement.
	for _, tc := range []struct {
		corner render3d.ViewHelperCorner
		wantX  float32
		wantY  float32
	}{
		{render3d.ViewHelperTopRight, 800 - 10 - 100, 10},
		{render3d.ViewHelperTopLeft, 10, 10},
		{render3d.ViewHelperBottomRight, 800 - 10 - 100, 600 - 10 - 100},
		{render3d.ViewHelperBottomLeft, 10, 600 - 10 - 100},
	} {
		vh := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 100, Margin: 10, Corner: tc.corner})
		b := vh.Bounds(vp)
		if !math3d.ApproxEqual(float32(b.Origin.X), tc.wantX, 1e-3) || !math3d.ApproxEqual(float32(b.Origin.Y), tc.wantY, 1e-3) {
			t.Fatalf("corner %d origin = (%v, %v), want (%v, %v)", tc.corner, b.Origin.X, b.Origin.Y, tc.wantX, tc.wantY)
		}
	}

	// Identity camera looks down -Z, so +Z is closest (+1 depth) and overlaps -Z (-1 depth) at the helper center.
	vh := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 100, Margin: 10, Corner: render3d.ViewHelperTopRight})
	vh.SetCameraRotation(math3d.QuatIdentity(), vp)
	handles := vh.Handles()
	for i := 1; i < len(handles); i++ {
		if !(handles[i].Depth >= handles[i-1].Depth) {
			t.Fatalf("handles not sorted back-to-front: %+v", handles)
		}
	}
	if handles[5].Axis != render3d.ViewAxisPosZ || handles[0].Axis != render3d.ViewAxisNegZ {
		t.Fatalf("identity depth order front=%s back=%s, want +Z / -Z", handles[5].Axis, handles[0].Axis)
	}
	// Clicking the center hits +Z (front) rather than -Z (back).
	if hit := vh.HitTest(handles[5].X, handles[5].Y); hit != render3d.ViewAxisPosZ {
		t.Fatalf("center HitTest under identity = %s, want +Z", hit)
	}
	// Clicking each non-overlapped handle hits its own axis.
	for _, want := range []render3d.ViewAxis{render3d.ViewAxisPosX, render3d.ViewAxisNegX, render3d.ViewAxisPosY, render3d.ViewAxisNegY} {
		var h render3d.ViewHelperHandle
		for _, cand := range handles {
			if cand.Axis == want {
				h = cand
				break
			}
		}
		if hit := vh.HitTest(h.X, h.Y); hit != want {
			t.Fatalf("HitTest(%s) = %s, want %s", want, hit, want)
		}
	}
	// Clicking outside hits nothing.
	if hit := vh.HitTest(0, 0); hit != render3d.ViewAxisNone {
		t.Fatalf("outside HitTest = %s, want none", hit)
	}

	// Rotate camera 180 deg around Y (looking toward +Z): now -Z is in front and wins overlap at center!
	camBack := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), math.Pi)
	vh.SetCameraRotation(camBack, vp)
	backHandles := vh.Handles()
	if backHandles[5].Axis != render3d.ViewAxisNegZ {
		t.Fatalf("180-deg yaw front handle = %s, want -Z", backHandles[5].Axis)
	}
	if hit := vh.HitTest(backHandles[5].X, backHandles[5].Y); hit != render3d.ViewAxisNegZ {
		t.Fatalf("180-deg yaw center HitTest = %s, want -Z", hit)
	}

	// Verify SetViewMatrix matches SetCameraRotation for an arbitrary camera pose.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3, Y: 4, Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	vhFromRot := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 100, Margin: 10})
	vhFromMat := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 100, Margin: 10})
	vhFromRot.SetCameraRotation(cam.Rot, vp)
	vhFromMat.SetViewMatrix(cam.ViewMatrix(), vp)
	hRot := vhFromRot.Handles()
	hMat := vhFromMat.Handles()
	for i := range 6 {
		if hRot[i].Axis != hMat[i].Axis ||
			!math3d.ApproxEqual(hRot[i].X, hMat[i].X, 1e-3) ||
			!math3d.ApproxEqual(hRot[i].Y, hMat[i].Y, 1e-3) ||
			!math3d.ApproxEqual(hRot[i].Depth, hMat[i].Depth, 1e-3) {
			t.Fatalf("SetViewMatrix handle[%d] = %+v != SetCameraRotation %+v", i, hMat[i], hRot[i])
		}
	}

	// Exact TargetForwardUp & TargetRotation verification for all 6 cardinal axes.
	allAxes := []struct {
		axis        render3d.ViewAxis
		wantForward math3d.Vec3
		wantUp      math3d.Vec3
	}{
		{render3d.ViewAxisPosX, math3d.Vec3{X: -1}, math3d.Vec3{Y: 1}},
		{render3d.ViewAxisNegX, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}},
		{render3d.ViewAxisPosY, math3d.Vec3{Y: -1}, math3d.Vec3{Z: -1}},
		{render3d.ViewAxisNegY, math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}},
		{render3d.ViewAxisPosZ, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}},
		{render3d.ViewAxisNegZ, math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1}},
	}
	for _, tc := range allAxes {
		fwd, up := render3d.TargetForwardUp(tc.axis)
		if !fwd.ApproxEqual(tc.wantForward, 1e-5) || !up.ApproxEqual(tc.wantUp, 1e-5) {
			t.Fatalf("TargetForwardUp(%s) = (%v, %v), want (%v, %v)", tc.axis, fwd, up, tc.wantForward, tc.wantUp)
		}
		if !math3d.ApproxEqual(fwd.Len(), 1, 1e-5) || !math3d.ApproxEqual(up.Len(), 1, 1e-5) || !(math.Abs(float64(fwd.Dot(up))) <= 1e-5) {
			t.Fatalf("TargetForwardUp(%s) not orthonormal: fwd=%v up=%v", tc.axis, fwd, up)
		}
		q := render3d.TargetRotation(tc.axis)
		gotFwd := q.RotateVec3(math3d.Vec3{Z: -1})
		gotUp := q.RotateVec3(math3d.Vec3{Y: 1})
		if !gotFwd.ApproxEqual(tc.wantForward, 1e-4) {
			t.Fatalf("TargetRotation(%s) forward = %v, want %v", tc.axis, gotFwd, tc.wantForward)
		}
		if !gotUp.ApproxEqual(tc.wantUp, 1e-4) {
			t.Fatalf("TargetRotation(%s) up = %v, want %v", tc.axis, gotUp, tc.wantUp)
		}
	}

	// Smooth slerp snap animation to completion.
	startQ := math3d.QuatIdentity()
	vh.StartSnap(startQ, render3d.ViewAxisPosX, 0.4)
	if !vh.Animating() {
		t.Fatal("StartSnap should set Animating() = true")
	}
	qMid, active := vh.Update(0.2)
	if !active {
		t.Fatal("Update at half duration should still be active")
	}
	targetQ := render3d.TargetRotation(render3d.ViewAxisPosX)
	if qMid.RotateVec3(math3d.Vec3Forward()).ApproxEqual(startQ.RotateVec3(math3d.Vec3Forward()), 1e-2) {
		t.Fatal("mid-snap rotation did not advance from start")
	}
	qEnd, active := vh.Update(0.25)
	if active || vh.Animating() {
		t.Fatal("Update past duration should finish animation")
	}
	if !qEnd.RotateVec3(math3d.Vec3Forward()).ApproxEqual(targetQ.RotateVec3(math3d.Vec3Forward()), 1e-4) {
		t.Fatalf("end-snap forward = %v, want %v", qEnd.RotateVec3(math3d.Vec3Forward()), targetQ.RotateVec3(math3d.Vec3Forward()))
	}

	// Drawing into *core.Drawing emits ops cleanly and handles hover.
	d := &core.Drawing{}
	vh.Hovered = render3d.ViewAxisPosY
	vh.Draw(d, cam.Rot, vp)
	if len(d.Ops) == 0 {
		t.Fatal("ViewHelper.Draw emitted no drawing ops")
	}
	// Nil drawing and empty viewport are safe no-ops.
	vh.Draw(nil, cam.Rot, vp)
	vh.Draw(d, cam.Rot, core.Bounds{})

	// Zero allocs for SetCameraRotation + HitTest.
	if allocs := testing.AllocsPerRun(50, func() {
		vh.SetCameraRotation(cam.Rot, vp)
		_ = vh.HitTest(handles[5].X, handles[5].Y)
	}); allocs != 0 {
		t.Fatalf("ViewHelper SetCameraRotation+HitTest allocs = %.2f, want 0", allocs)
	}
}

func TestDebugDrawHelpersAdversarialRegressions(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	col := core.RGB(0x38bdf8)

	t.Run("CameraFrustumOrthoForwardAndReversedZAndSingularAffine", func(t *testing.T) {
		for _, revZ := range []bool{false, true} {
			cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 10}, 4, 1.5, 1.0, 21.0)
			cam.Projection.ReversedZ = revZ
			invVP, ok := cam.ViewProj().Inverse()
			if !ok {
				t.Fatalf("revZ=%v: ortho ViewProj not invertible", revZ)
			}
			var dd render3d.DebugDraw
			dd.CameraFrustum(invVP, col)
			if len(dd.Lines()) != 15 {
				t.Fatalf("revZ=%v: ortho CameraFrustum line count = %d, want 15", revZ, len(dd.Lines()))
			}
			assertAllLinesFinite(t, dd.Lines())
			// Camera is at Z=10 looking down -Z with near=1, far=21 -> near plane is at Z=9, far plane is at Z=-11.
			nearZ := dd.Lines()[0].A.Z
			farZ := dd.Lines()[4].A.Z
			apexZ := dd.Lines()[14].A.Z
			if !math3d.ApproxEqual(nearZ, 9, 1e-3) {
				t.Fatalf("revZ=%v: ortho near plane Z = %v, want 9 (placed on far plane?)", revZ, nearZ)
			}
			if !math3d.ApproxEqual(farZ, -11, 1e-3) {
				t.Fatalf("revZ=%v: ortho far plane Z = %v, want -11", revZ, farZ)
			}
			if !math3d.ApproxEqual(apexZ, 9, 1e-3) {
				t.Fatalf("revZ=%v: ortho up-triangle apex Z = %v, want 9", revZ, apexZ)
			}
		}

		// Singular affine matrix (W=1, Det() == 0) must emit 0 lines.
		var dd render3d.DebugDraw
		singularAffine := math3d.Mat4{15: 1}
		dd.CameraFrustum(singularAffine, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("singular affine CameraFrustum emitted %d lines, want 0", len(dd.Lines()))
		}
	})

	t.Run("RectAreaLightScaleInvariantCollinearAndExtremeMagnitudes", func(t *testing.T) {
		var dd render3d.DebugDraw
		// Nearly collinear huge vector: angle ~ 1e-9 rad must be rejected regardless of magnitude.
		dd.RectAreaLight(math3d.Vec3Zero(), math3d.Vec3UnitX(), math3d.Vec3{X: 1e6, Y: 1e-3, Z: 0}, 2, 1, col)
		if len(dd.Lines()) != 0 {
			t.Fatalf("scale-invariant collinear RectAreaLight emitted %d lines, want 0", len(dd.Lines()))
		}

		// Extreme-magnitude direction vectors (~1e25 where float32 LenSq() overflows to +Inf) must normalize cleanly.
		dd.Clear()
		dd.Arrow(math3d.Vec3Zero(), math3d.Vec3{X: 1e25}, 2, 0.4, 0.15, col)
		dd.Plane(math3d.Vec3Zero(), math3d.Vec3{Y: 1e25}, 4, col)
		dd.RectAreaLight(math3d.Vec3Zero(), math3d.Vec3{X: 1e25}, math3d.Vec3{Y: 1e25}, 2, 1, col)
		if len(dd.Lines()) != 9+15+15 {
			t.Fatalf("extreme-magnitude helpers line count = %d, want %d", len(dd.Lines()), 9+15+15)
		}
		assertAllLinesFinite(t, dd.Lines())
	})

	t.Run("VertexNormalsNegativeDetScaleAndDegenerateTangents", func(t *testing.T) {
		p0 := math3d.Vec3{X: 0, Y: 0, Z: 0}
		p1 := math3d.Vec3{X: 1, Y: 0, Z: 0}
		p2 := math3d.Vec3{X: 0, Y: 1, Z: 1}
		e1 := p1.Sub(p0)
		e2 := p2.Sub(p0)
		nrm := e1.Cross(e2).Norm()

		mesh := render3d.Mesh{
			Positions: []math3d.Vec3{p0, p1, p2},
			Normals:   []math3d.Vec3{nrm, nrm, nrm},
			Tangents: []math3d.Vec4{
				{X: 1, Y: 0, Z: 0, W: 1},     // valid
				{X: 0, Y: 0, Z: 0, W: 1},     // zero tangent -> skip
				{X: nan, Y: inf, Z: 0, W: 1}, // non-finite -> skip
			},
		}
		negScale := math3d.Scale(math3d.Vec3{X: -2, Y: 0.5, Z: 3})
		var dd render3d.DebugDraw
		dd.VertexNormals(mesh, negScale, 0.5, col)
		if len(dd.Lines()) != 3 {
			t.Fatalf("negative-det VertexNormals count = %d, want 3", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
		wp0 := negScale.TransformPoint(p0)
		we1 := negScale.TransformPoint(p1).Sub(wp0).Norm()
		we2 := negScale.TransformPoint(p2).Sub(wp0).Norm()
		for i, ln := range dd.Lines() {
			uDir := ln.B.Sub(ln.A).Norm()
			if !(math.Abs(float64(uDir.Dot(we1))) <= 1e-4) || !(math.Abs(float64(uDir.Dot(we2))) <= 1e-4) {
				t.Fatalf("negative-det normal %d not perpendicular (dots: %v, %v)", i, uDir.Dot(we1), uDir.Dot(we2))
			}
		}

		dd.Clear()
		dd.VertexTangents(mesh, negScale, 0.5, col)
		if len(dd.Lines()) != 1 {
			t.Fatalf("VertexTangents with zero/non-finite entries emitted %d lines, want 1", len(dd.Lines()))
		}
		assertAllLinesFinite(t, dd.Lines())
	})
}

func TestDebugLineRendererMultiDrawSameEncoderAndResourceAccounting(t *testing.T) {
	const (
		width  = 160
		height = 120
	)

	// Full-screen opaque dark gray wall at z = -5 so lines at z = -7 are occluded everywhere.
	wallMesh := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -6, Y: -4, Z: -5},
			{X: 6, Y: -4, Z: -5},
			{X: 6, Y: 4, Z: -5},
			{X: -6, Y: 4, Z: -5},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), float32(width)/float32(height), 0.5, 50)

	// Two separate debug batches uploaded and drawn in the SAME unsubmitted encoder:
	// - Batch 1 (top half, y=+1): occluded green line drawn with XRayAlpha = 0.20 (dim)
	// - Batch 2 (bottom half, y=-1): larger batch forcing vertex buffer growth mid-encoder,
	//   occluded green line drawn with XRayAlpha = 0.85 (much brighter!)
	var ddDim, ddBright render3d.DebugDraw
	ddDim.LineWidth(math3d.Vec3{X: -3, Y: 1.0, Z: -7}, math3d.Vec3{X: 3, Y: 1.0, Z: -7}, core.RGB(0x00ff00), 8)
	ddBright.LineWidth(math3d.Vec3{X: -3, Y: -1.0, Z: -7}, math3d.Vec3{X: 3, Y: -1.0, Z: -7}, core.RGB(0x00ff00), 8)
	// Extra lines in ddBright to force vbuf growth mid-encoder after ddDim was drawn.
	for i := range 6 {
		ddBright.LineWidth(math3d.Vec3{X: -3, Y: -2.2 - float32(i)*0.05, Z: -7}, math3d.Vec3{X: 3, Y: -2.2 - float32(i)*0.05, Z: -7}, core.RGB(0x0000ff), 2)
	}

	var (
		camBuf   *render3d.CameraBuffer
		defaults *render3d.MaterialDefaults
		wallGPU  *render3d.GPUColoredMesh
		wallMat  *render3d.GPUUnlitMaterial
		wallPipe *gpu.Pipeline
		dbgGPU   *render3d.DebugLineRenderer
	)
	img := renderGPUView(t, width, height, nil, func(cx *core.Scope, dev *gpu.Device) error {
		var err error
		if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
			return err
		}
		if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
			return err
		}
		if wallGPU, err = render3d.UploadColoredMesh(cx, dev, wallMesh, render3d.MeshUpload{Label: "wall"}); err != nil {
			return err
		}
		wm := render3d.DefaultUnlitMaterial()
		wm.BaseColorFactor = [4]float32{0.1, 0.1, 0.12, 1.0}
		if wallMat, err = render3d.NewGPUUnlitMaterial(cx, dev, defaults, wm, render3d.MaterialUpload{Label: "wall"}); err != nil {
			return err
		}
		if wallPipe, err = render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
			ColorFormat: dev.SurfaceFormat(),
			DepthFormat: gpu.FormatDepth24Plus,
			AlphaMode:   render3d.AlphaOpaque,
		}); err != nil {
			return err
		}
		dbgGPU, err = render3d.NewDebugLineRenderer(cx, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
			ColorFormat:    dev.SurfaceFormat(),
			DepthFormat:    gpu.FormatDepth24Plus,
			DepthMode:      render3d.DebugDepthXRay,
			ViewportWidth:  width,
			ViewportHeight: height,
			Capacity:       2, // forces growth when ddBright is uploaded after ddDim draw
		})
		return err
	}, func(pass *gpu.RenderPass) error {
		pass.ClearColor(core.RGB(0x080a10))
		pass.ClearDepth(1.0)
		camBuf.WriteCamera(cam)

		pass.SetPipeline(wallPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		wallMat.Bind(pass)
		wallGPU.Draw(pass)

		dbgGPU.BeginFrame()
		if err := dbgGPU.Upload(&ddDim); err != nil {
			return err
		}
		if err := dbgGPU.DrawWithOptions(pass, camBuf.BindGroup(), render3d.DebugLineDrawOptions{
			HasDepthMode:   true,
			DepthMode:      render3d.DebugDepthXRay,
			XRayAlpha:      0.20,
			ViewportWidth:  width,
			ViewportHeight: height,
		}); err != nil {
			return err
		}
		if err := dbgGPU.Upload(&ddBright); err != nil {
			return err
		}
		return dbgGPU.DrawWithOptions(pass, camBuf.BindGroup(), render3d.DebugLineDrawOptions{
			HasDepthMode:   true,
			DepthMode:      render3d.DebugDepthXRay,
			XRayAlpha:      0.85,
			ViewportWidth:  width,
			ViewportHeight: height,
		})
	})

	// Find peak green in upper half (ddDim, XRayAlpha=0.20) vs lower half (ddBright, XRayAlpha=0.85) along center X.
	var topMaxG, botMaxG uint8
	cx := width / 2
	for y := 10; y < height/2; y++ {
		if g := img.RGBAAt(cx, y).G; g > topMaxG {
			topMaxG = g
		}
	}
	for y := height / 2; y < height-10; y++ {
		if g := img.RGBAAt(cx, y).G; g > botMaxG {
			botMaxG = g
		}
	}
	// Wall green alone is ~89 (sRGB of 0.1). Dim X-ray (0.20) must be visibly green (>110) yet far dimmer than bright X-ray (0.85, >210).
	if topMaxG < 110 || topMaxG > 175 {
		t.Fatalf("same-encoder dim X-ray draw topMaxG = %d, want in [110, 175] (uniform clobbered or old vbuf destroyed?)", topMaxG)
	}
	if botMaxG < 200 {
		t.Fatalf("same-encoder bright X-ray draw botMaxG = %d, want >= 200", botMaxG)
	}
	if botMaxG <= topMaxG+45 {
		t.Fatalf("same-encoder draws not distinct: topMaxG=%d botMaxG=%d", topMaxG, botMaxG)
	}

	// ResourceTotals leak check & post-Close safety for DebugLineRenderer.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cb, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cb.Close() })

	_, baseBuf := render3d.ResourceTotals()
	r, err := render3d.NewDebugLineRenderer(nil, dev, cb.Layout(), render3d.DebugLineRendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		Capacity:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, afterCreate := render3d.ResourceTotals()
	if afterCreate <= baseBuf {
		t.Fatalf("DebugLineRenderer create did not track GPU buffer bytes: base=%d after=%d", baseBuf, afterCreate)
	}
	r.BeginFrame()
	if err := r.Upload(&ddBright); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	_, afterClose := render3d.ResourceTotals()
	if afterClose != baseBuf {
		t.Fatalf("DebugLineRenderer leaked tracked buffer bytes: base=%d afterClose=%d", baseBuf, afterClose)
	}
	// Post-Close Upload returns ErrDeviceLost; post-Close Draw is a safe no-op.
	if err := r.Upload(&ddDim); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("post-Close Upload = %v, want ErrDeviceLost", err)
	}
	if err := r.Draw(nil, cb.BindGroup()); err != nil {
		t.Fatalf("post-Close Draw = %v, want nil", err)
	}
}

func TestInfiniteGridBelowPlaneLargeCoordsOptionsAndResources(t *testing.T) {
	const (
		width  = 160
		height = 120
	)

	// 1. Viewed from below y = YOffset (cam Y = -2.2 looking up toward y = 0).
	t.Run("viewed-from-below", func(t *testing.T) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.5, Y: -2.2, Z: 5.5}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 150)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -4}, math3d.Vec3Up())
		var (
			camBuf *render3d.CameraBuffer
			grid   *render3d.InfiniteGrid
		)
		img := renderGPUView(t, width, height, nil, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			grid, err = render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x0b1020))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)
			grid.Draw(pass, camBuf.BindGroup())
			return nil
		})
		lit := 0
		for y := range height {
			for x := range width {
				c := img.RGBAAt(x, y)
				if c.R > 30 || c.G > 35 || c.B > 55 {
					lit++
				}
			}
		}
		if lit < 30 {
			t.Fatalf("InfiniteGrid from below rendered %d non-bg pixels, want >= 30", lit)
		}
	})

	// 2. Large world coordinates (100000, 5, 100000): snapped local_xz preserves crisp grid lines.
	t.Run("large-world-coords", func(t *testing.T) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 100000, Y: 5, Z: 100000}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 200)
		cam.LookAt(math3d.Vec3{X: 100000, Y: 0, Z: 99990}, math3d.Vec3Up())
		var (
			camBuf *render3d.CameraBuffer
			grid   *render3d.InfiniteGrid
		)
		img := renderGPUView(t, width, height, nil, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			grid, err = render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
				MinorStep:   1,
				MajorEvery:  10,
				MinorColor:  core.RGBA(0x94a3b8, 0.7),
				MajorColor:  core.RGBA(0xe2e8f0, 0.9),
				FadeStart:   20,
				FadeEnd:     80,
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x0b1020))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)
			grid.Draw(pass, camBuf.BindGroup())
			return nil
		})
		lit := 0
		bg := 0
		for y := height / 2; y < height; y++ {
			for x := range width {
				c := img.RGBAAt(x, y)
				if c.R > 35 || c.G > 40 || c.B > 60 {
					lit++
				} else {
					bg++
				}
			}
		}
		if lit < 30 || bg < 30 {
			t.Fatalf("large-coord InfiniteGrid lower half lit=%d bg=%d, want distinct crisp lines and cell interiors", lit, bg)
		}
	})

	// 3. Normalization, overflow guard, Label preservation, and ResourceTotals leak check.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cb, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cb.Close() })

	if _, err := render3d.NewInfiniteGrid(nil, dev, cb.Layout(), render3d.InfiniteGridOptions{
		MinorStep:  math.MaxFloat32,
		MajorEvery: 10,
	}); !errors.Is(err, render3d.ErrInvalidInfiniteGrid) {
		t.Fatalf("overflow majorStep = %v, want ErrInvalidInfiniteGrid", err)
	}

	_, baseBuf := render3d.ResourceTotals()
	g, err := render3d.NewInfiniteGrid(nil, dev, cb.Layout(), render3d.InfiniteGridOptions{
		Label:       "editor.grid",
		FadeStart:   40,
		FadeEnd:     20, // FadeEnd <= FadeStart -> normalized to FadeStart + 50
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	if opts := g.Options(); opts.FadeEnd != 90 || opts.Label != "editor.grid" {
		t.Fatalf("normalized options = %+v, want FadeEnd=90 Label=editor.grid", opts)
	}
	_, afterCreate := render3d.ResourceTotals()
	if afterCreate <= baseBuf {
		t.Fatalf("InfiniteGrid did not track uniform buffer bytes: base=%d after=%d", baseBuf, afterCreate)
	}
	// Update with empty Label preserves original Label.
	if err := g.Update(render3d.InfiniteGridOptions{MinorStep: 2, MajorEvery: 5}); err != nil {
		t.Fatal(err)
	}
	if got := g.Options().Label; got != "editor.grid" {
		t.Fatalf("Update cleared Label: got %q, want editor.grid", got)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	_, afterClose := render3d.ResourceTotals()
	if afterClose != baseBuf {
		t.Fatalf("InfiniteGrid leaked tracked buffer bytes: base=%d afterClose=%d", baseBuf, afterClose)
	}
}

func TestViewHelperEdgeCasesAndAntipodalSlerp(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	vp := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 640, Height: 480}}

	// Nil receiver Bounds returns zero core.Bounds without panicking.
	var nilVH *render3d.ViewHelper
	if b := nilVH.Bounds(vp); b != (core.Bounds{}) {
		t.Fatalf("nil ViewHelper.Bounds = %+v, want zero", b)
	}

	vh := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 96, Margin: 12})

	// Non-finite viewport is rejected cleanly.
	for _, badVP := range []core.Bounds{
		{Origin: core.Point{X: core.Points(nan), Y: 0}, Size: core.Size{Width: 100, Height: 100}},
		{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: core.Points(inf), Height: 100}},
		{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: core.Points(nan)}},
	} {
		if b := vh.Bounds(badVP); b != (core.Bounds{}) {
			t.Fatalf("non-finite viewport Bounds = %+v, want zero", b)
		}
		vh.SetCameraRotation(math3d.QuatIdentity(), badVP)
		if hit := vh.HitTest(50, 50); hit != render3d.ViewAxisNone {
			t.Fatalf("HitTest after non-finite viewport = %s, want none", hit)
		}
	}

	// Zero and non-normalized camera quaternions produce valid finite handles.
	vh.SetCameraRotation(math3d.Quat{}, vp)
	if h := vh.Handles(); h[5].Axis != render3d.ViewAxisPosZ {
		t.Fatalf("zero quat front handle = %s, want +Z", h[5].Axis)
	}
	vh.SetCameraRotation(math3d.Quat{X: 0, Y: 0, Z: 0, W: 5}, vp)
	if h := vh.Handles(); h[5].Axis != render3d.ViewAxisPosZ {
		t.Fatalf("non-unit quat front handle = %s, want +Z", h[5].Axis)
	}

	// HitTest with NaN coordinates returns ViewAxisNone.
	if hit := vh.HitTest(nan, 100); hit != render3d.ViewAxisNone {
		t.Fatalf("HitTest(NaN) = %s, want none", hit)
	}

	// Invalid axis and ViewAxisNone do not start animation.
	vh.StartSnap(math3d.QuatIdentity(), render3d.ViewAxisNone, 0.3)
	vh.StartSnap(math3d.QuatIdentity(), render3d.ViewAxis(99), 0.3)
	if vh.Animating() {
		t.Fatal("invalid/none axis should not start animation")
	}

	// Zero/negative/NaN duration snaps immediately on next Update and returns (target, false).
	for _, dur := range []float32{0, -1, nan} {
		vh.StartSnap(math3d.QuatIdentity(), render3d.ViewAxisNegX, dur)
		if !vh.Animating() {
			t.Fatalf("dur=%v: expected Animating() before first Update", dur)
		}
		got, active := vh.Update(0.016)
		if active || vh.Animating() {
			t.Fatalf("dur=%v: expected immediate completion", dur)
		}
		wantFwd, _ := render3d.TargetForwardUp(render3d.ViewAxisNegX)
		if !got.RotateVec3(math3d.Vec3Forward()).ApproxEqual(wantFwd, 1e-4) {
			t.Fatalf("dur=%v: immediate snap forward = %v, want %v", dur, got.RotateVec3(math3d.Vec3Forward()), wantFwd)
		}
	}

	// Antipodal shortest-arc slerp (dot(qStart, qTarget) < 0) takes the short arc without flipping.
	target := render3d.TargetRotation(render3d.ViewAxisPosX)
	// Start slightly rotated from target, then negate quaternion so dot < 0.
	nearTarget := target.Mul(math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), 0.2))
	antipodalStart := math3d.Quat{X: -nearTarget.X, Y: -nearTarget.Y, Z: -nearTarget.Z, W: -nearTarget.W}
	if !(antipodalStart.Dot(target) < 0) {
		t.Fatal("expected negative dot product for antipodal test")
	}
	vh.StartSnap(antipodalStart, render3d.ViewAxisPosX, 1.0)
	// Non-positive and NaN dt do not advance or produce NaN.
	qZeroDt, active := vh.Update(0)
	if !active || !qZeroDt.RotateVec3(math3d.Vec3Forward()).ApproxEqual(nearTarget.RotateVec3(math3d.Vec3Forward()), 1e-4) {
		t.Fatalf("Update(0) = (%v, %v), expected unchanged start", qZeroDt, active)
	}
	qNaNDt, active := vh.Update(nan)
	if !active || math.IsNaN(float64(qNaNDt.W)) {
		t.Fatalf("Update(NaN) = (%v, %v), expected finite active quat", qNaNDt, active)
	}
	// Mid-way must stay within 0.2 rad of target (short arc), NOT swing ~2*pi around!
	qMid, active := vh.Update(0.5)
	if !active {
		t.Fatal("expected mid antipodal slerp to remain active")
	}
	midDot := qMid.RotateVec3(math3d.Vec3Forward()).Dot(target.RotateVec3(math3d.Vec3Forward()))
	if !(midDot >= 0.98) {
		t.Fatalf("antipodal slerp mid forward dot target = %v, want >= 0.98 (took long arc?)", midDot)
	}

	// CancelSnap stops animation immediately.
	vh.CancelSnap()
	if vh.Animating() {
		t.Fatal("CancelSnap should clear Animating()")
	}
}
