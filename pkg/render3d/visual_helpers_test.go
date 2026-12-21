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
			if az := float32(math.Abs(float64(ln.A.Z))); az > maxAbsZ {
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
			if apexY <= nearTopY {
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
			if math.Abs(float64(uDir.Dot(we1))) > 1e-4 || math.Abs(float64(uDir.Dot(we2))) > 1e-4 {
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
		if handles[i].Depth < handles[i-1].Depth {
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
		if !math3d.ApproxEqual(fwd.Len(), 1, 1e-5) || !math3d.ApproxEqual(up.Len(), 1, 1e-5) || math.Abs(float64(fwd.Dot(up))) > 1e-5 {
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
