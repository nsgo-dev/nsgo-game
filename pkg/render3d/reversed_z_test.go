package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

func TestReversedZProjectionAndPostClipPlanes(t *testing.T) {
	near, far := float32(1.2), float32(16000.0)
	proj := math3d.PerspectiveReversedZO(math3d.DegToRad(52), 16.0/9.0, near, far)

	// Near plane maps to NDC z = 1.0; far plane maps to NDC z = 0.0.
	cNear := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -near, W: 1})
	cFar := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -far, W: 1})
	if got := cNear.Z / cNear.W; math.Abs(float64(got-1.0)) > 1e-5 {
		t.Fatalf("near NDC z = %v, want 1.0", got)
	}
	if got := cFar.Z / cFar.W; math.Abs(float64(got)) > 1e-5 {
		t.Fatalf("far NDC z = %v, want 0.0", got)
	}

	gotNear, gotFar, ortho, revZ := postClipPlanes(proj)
	if ortho || !revZ {
		t.Fatalf("postClipPlanes(persp rev) = (%v, %v, ortho=%v, revZ=%v), want ortho=false revZ=true", gotNear, gotFar, ortho, revZ)
	}
	if math.Abs(float64(gotNear-near)) > 1e-4 || math.Abs(float64(gotFar-far)) > 1.0 {
		t.Fatalf("postClipPlanes(persp rev) planes = (%v, %v), want (%v, %v)", gotNear, gotFar, near, far)
	}

	// Infinite far reversed-Z perspective.
	projInf := math3d.PerspectiveReversedZO(math3d.DegToRad(52), 1.5, near, float32(math.Inf(1)))
	cNearInf := projInf.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -near, W: 1})
	if got := cNearInf.Z / cNearInf.W; math.Abs(float64(got-1.0)) > 1e-5 {
		t.Fatalf("inf near NDC z = %v, want 1.0", got)
	}
	infNear, _, infOrtho, infRevZ := postClipPlanes(projInf)
	if infOrtho || !infRevZ || math.Abs(float64(infNear-near)) > 1e-4 {
		t.Fatalf("postClipPlanes(persp inf rev) = (%v, ortho=%v, revZ=%v)", infNear, infOrtho, infRevZ)
	}

	// Orthographic reversed-Z.
	oNear, oFar := float32(0.5), float32(250.0)
	oProj := math3d.OrthoReversedZO(-10, 10, -10, 10, oNear, oFar)
	gotONear, gotOFar, oOrtho, oRevZ := postClipPlanes(oProj)
	if !oOrtho || !oRevZ || math.Abs(float64(gotONear-oNear)) > 1e-4 || math.Abs(float64(gotOFar-oFar)) > 1e-3 {
		t.Fatalf("postClipPlanes(ortho rev) = (%v, %v, ortho=%v, revZ=%v)", gotONear, gotOFar, oOrtho, oRevZ)
	}

	// scene3d.Projection.ReversedZ and constructors wire into Matrix() and Lerp().
	sp := scene3d.PerspectiveReversedProjection(math3d.DegToRad(52), 16.0/9.0, near, far)
	if !sp.ReversedZ || sp.Matrix() != proj {
		t.Fatalf("scene3d.PerspectiveReversedProjection Matrix() mismatch")
	}
	so := scene3d.OrthographicReversedProjection(20, 1.0, oNear, oFar)
	if !so.ReversedZ || so.Matrix() != oProj {
		t.Fatalf("scene3d.OrthographicReversedProjection Matrix() mismatch")
	}
	if !scene3d.PerspectiveProjection(math3d.DegToRad(52), 16.0/9.0, near, far).WithReversedZ(true).ReversedZ {
		t.Fatalf("Projection.WithReversedZ(true) did not set ReversedZ")
	}
	lerped := sp.Lerp(sp, 0.5)
	if !lerped.ReversedZ {
		t.Fatalf("Projection.Lerp did not preserve ReversedZ")
	}
}

func TestDepthStencilHelpers(t *testing.T) {
	if DepthStencilState(0, true, true) != nil || DepthStencilEqualState(0, false, true) != nil {
		t.Fatal("expected nil DepthStencilState for FormatUndefined")
	}
	ds := DepthStencilState(1, true, true)
	if !ds.DepthWrite || ds.DepthCompare != DepthCompare(true) {
		t.Fatalf("unexpected reversed DepthStencilState: %+v", ds)
	}
	dse := DepthStencilEqualState(1, false, true)
	if dse.DepthWrite || dse.DepthCompare != DepthCompareEqual(true) {
		t.Fatalf("unexpected reversed DepthStencilEqualState: %+v", dse)
	}
	if ClearDepth(true) != 0 || ClearDepth(false) != 1 {
		t.Fatalf("unexpected ClearDepth values")
	}
}

func TestApplyDepthLayerReversedZ(t *testing.T) {
	proj := math3d.PerspectiveReversedZO(math3d.DegToRad(52), 16.0/9.0, 1.2, 16000.0)
	clip := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -50, W: 1})

	pulled := ApplyDepthLayer(clip, proj, 1)
	pushed := ApplyDepthLayer(clip, proj, -1)
	if pulled.Z <= clip.Z {
		t.Fatalf("expected positive DepthLayer to increase clip.Z in reversed-Z (clip=%v, pulled=%v)", clip.Z, pulled.Z)
	}
	if pushed.Z >= clip.Z {
		t.Fatalf("expected negative DepthLayer to decrease clip.Z in reversed-Z (clip=%v, pushed=%v)", clip.Z, pushed.Z)
	}
	farClip := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -4000, W: 1})
	farPulled := ApplyDepthLayer(farClip, proj, 1)
	if farPulled.Z <= farClip.Z {
		t.Fatalf("expected positive DepthLayer at 4km to increase clip.Z in reversed-Z")
	}
	// Under reversed-Z, ULP-proportional step keeps distant overlays well below 1cm-equivalent pull rather than jumping meters forward.
	farNDCShift := (farPulled.Z - farClip.Z) / farClip.W
	if farNDCShift > 1e-7 {
		t.Fatalf("reversed-Z 4km DepthLayer shift %g too large (would pull meters forward)", farNDCShift)
	}

	if pulled.X != clip.X || pulled.Y != clip.Y || pulled.W != clip.W {
		t.Fatalf("ApplyDepthLayer altered X/Y/W")
	}
}

func TestOcclusionBufferReversedZ(t *testing.T) {
	cam := scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0, Z: 10},
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(60), 16.0/9.0, 1.0, 1000.0),
	}
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	cam.Projection.ReversedZ = true
	vp := cam.ViewProj()

	occ := NewOcclusionBuffer(64, 36)
	occ.ReversedZ = true
	occ.Clear()
	wall := NewQuadOccluder(
		math3d.Vec3{X: -5, Y: -5, Z: 0},
		math3d.Vec3{X: 5, Y: -5, Z: 0},
		math3d.Vec3{X: 5, Y: 5, Z: 0},
		math3d.Vec3{X: -5, Y: 5, Z: 0},
		true,
	)
	occ.Rasterize(vp, wall)
	occ.BuildPyramid()

	behind := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -10}, Max: math3d.Vec3{X: 1, Y: 1, Z: -5}}
	inFront := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: 2}, Max: math3d.Vec3{X: 1, Y: 1, Z: 5}}
	if occ.TestAABB(behind, vp) {
		t.Fatal("expected AABB behind wall to be occluded in reversed-Z")
	}
	if !occ.TestAABB(inFront, vp) {
		t.Fatal("expected AABB in front of wall to be visible in reversed-Z")
	}
}
