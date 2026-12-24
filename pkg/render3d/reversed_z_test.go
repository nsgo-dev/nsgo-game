package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestReversedZProjectionAndPostClipPlanes(t *testing.T) {
	near, far := float32(1.2), float32(16000.0)
	proj := math3d.PerspectiveReversedZO(math3d.DegToRad(52), 16.0/9.0, near, far)

	// Near plane maps to NDC z = 1.0; far plane maps to NDC z = 0.0.
	cNear := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -near, W: 1})
	cFar := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -far, W: 1})
	if got := cNear.Z / cNear.W; !(math.Abs(float64(got-1.0)) <= 1e-5) {
		t.Fatalf("near NDC z = %v, want 1.0", got)
	}
	if got := cFar.Z / cFar.W; !(math.Abs(float64(got)) <= 1e-5) {
		t.Fatalf("far NDC z = %v, want 0.0", got)
	}

	gotNear, gotFar, ortho, revZ := postClipPlanes(proj)
	if ortho || !revZ {
		t.Fatalf("postClipPlanes(persp rev) = (%v, %v, ortho=%v, revZ=%v), want ortho=false revZ=true", gotNear, gotFar, ortho, revZ)
	}
	if !(math.Abs(float64(gotNear-near)) <= 1e-4) || !(math.Abs(float64(gotFar-far)) <= 1.0) {
		t.Fatalf("postClipPlanes(persp rev) planes = (%v, %v), want (%v, %v)", gotNear, gotFar, near, far)
	}

	// Infinite far reversed-Z perspective.
	projInf := math3d.PerspectiveReversedZO(math3d.DegToRad(52), 1.5, near, float32(math.Inf(1)))
	cNearInf := projInf.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -near, W: 1})
	if got := cNearInf.Z / cNearInf.W; !(math.Abs(float64(got-1.0)) <= 1e-5) {
		t.Fatalf("inf near NDC z = %v, want 1.0", got)
	}
	infNear, _, infOrtho, infRevZ := postClipPlanes(projInf)
	if infOrtho || !infRevZ || !(math.Abs(float64(infNear-near)) <= 1e-4) {
		t.Fatalf("postClipPlanes(persp inf rev) = (%v, ortho=%v, revZ=%v)", infNear, infOrtho, infRevZ)
	}

	// Orthographic reversed-Z.
	oNear, oFar := float32(0.5), float32(250.0)
	oProj := math3d.OrthoReversedZO(-10, 10, -10, 10, oNear, oFar)
	gotONear, gotOFar, oOrtho, oRevZ := postClipPlanes(oProj)
	if !oOrtho || !oRevZ || !(math.Abs(float64(gotONear-oNear)) <= 1e-4) || !(math.Abs(float64(gotOFar-oFar)) <= 1e-3) {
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
	if !(pulled.Z > clip.Z) {
		t.Fatalf("expected positive DepthLayer to increase clip.Z in reversed-Z (clip=%v, pulled=%v)", clip.Z, pulled.Z)
	}
	if !(pushed.Z < clip.Z) {
		t.Fatalf("expected negative DepthLayer to decrease clip.Z in reversed-Z (clip=%v, pushed=%v)", clip.Z, pushed.Z)
	}
	farClip := proj.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -4000, W: 1})
	farPulled := ApplyDepthLayer(farClip, proj, 1)
	if !(farPulled.Z > farClip.Z) {
		t.Fatalf("expected positive DepthLayer at 4km to increase clip.Z in reversed-Z")
	}
	// Under reversed-Z, ULP-proportional step keeps distant overlays well below 1cm-equivalent pull rather than jumping meters forward.
	farNDCShift := (farPulled.Z - farClip.Z) / farClip.W
	if !(farNDCShift <= 1e-7) {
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

func TestReversedZCameraScreenRayAndFrustum(t *testing.T) {
	cases := []struct {
		name string
		proj scene3d.Projection
		inf  bool
	}{
		{"perspective_finite", scene3d.PerspectiveReversedProjection(math3d.DegToRad(60), 16.0/9.0, 0.5, 1000.0), false},
		{"perspective_infinite", scene3d.PerspectiveReversedProjection(math3d.DegToRad(60), 16.0/9.0, 0.5, float32(math.Inf(1))), true},
		{"orthographic", scene3d.OrthographicReversedProjection(10.0, 16.0/9.0, 0.5, 100.0), false},
	}
	const viewW, viewH = float32(1280), float32(720)
	target := math3d.Vec3{X: 1.5, Y: -0.8, Z: -12}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cam := &scene3d.Camera{
				Pos:        math3d.Vec3{X: 0, Y: 0, Z: 0},
				Rot:        math3d.QuatIdentity(),
				Projection: tc.proj,
			}
			scr, depth, vis := cam.WorldToScreen(target, viewW, viewH)
			if !vis || !(depth > 0) || !(depth < 1) {
				t.Fatalf("WorldToScreen(%v) = (%v, depth=%v, vis=%v), want visible in (0, 1)", target, scr, depth, vis)
			}
			ray := cam.ScreenRay(scr.X, scr.Y, viewW, viewH)
			if !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
				t.Fatalf("ScreenRay returned non-finite ray: %+v", ray)
			}
			if !(ray.Dir.Dot(cam.Forward()) > 0.5) {
				t.Fatalf("ScreenRay points away from camera forward: dir=%v fwd=%v", ray.Dir, cam.Forward())
			}
			// Origin must sit on the near plane (distance ~0.5 from camera), not the far plane.
			if !(math.Abs(float64(-ray.Origin.Z-0.5)) <= 0.1) {
				t.Fatalf("ScreenRay origin Z = %v, want near plane -0.5", ray.Origin.Z)
			}
			tHit := target.Sub(ray.Origin).Dot(ray.Dir)
			if !(tHit > 0) {
				t.Fatalf("expected target in front of ScreenRay origin, got t=%v", tHit)
			}
			closest := ray.At(tHit)
			if d := closest.Dist(target); !(d <= 1e-3) {
				t.Fatalf("ScreenRay round-trip error = %v (closest=%v target=%v)", d, closest, target)
			}

			// Camera.Frustum() must keep FrustumNear at near plane and FrustumFar at far plane.
			fr := cam.Frustum()
			if !fr.ContainsPoint(target) {
				t.Fatalf("Frustum does not contain visible target %v", target)
			}
			if !(fr.Planes[math3d.FrustumNear].SignedDist(math3d.Vec3{Z: -0.1}) < 0) {
				t.Fatalf("FrustumNear failed to reject point in front of near plane: %+v", fr.Planes[math3d.FrustumNear])
			}
			if !tc.inf && !(fr.Planes[math3d.FrustumFar].SignedDist(math3d.Vec3{Z: -2000}) < 0) {
				t.Fatalf("FrustumFar failed to reject point beyond far plane: %+v", fr.Planes[math3d.FrustumFar])
			}
		})
	}
}

func TestReversedZFitCascades(t *testing.T) {
	lightDir := math3d.Vec3{X: 0.3, Y: -1, Z: -0.4}.Norm()
	cfg := DefaultCSMConfig()
	cfg.CascadeCount = 3
	cfg.MaxShadowDistance = 120

	fwdCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2, Y: 5, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.5, 500)
	fwdCam.LookAt(math3d.Vec3{X: 2, Y: 1, Z: -10}, math3d.Vec3Up())

	revCam := *fwdCam
	revCam.Projection.ReversedZ = true

	infCam := *fwdCam
	infCam.Projection.ReversedZ = true
	infCam.Projection.Far = float32(math.Inf(1))

	fwdFrame := FitCascadesFromCamera(fwdCam, lightDir, cfg)
	revFrame := FitCascadesFromCamera(&revCam, lightDir, cfg)
	infFrame := FitCascadesFromCamera(&infCam, lightDir, cfg)

	for _, pair := range []struct {
		name  string
		frame CSMFrame
	}{
		{"reversed_finite", revFrame},
		{"reversed_infinite", infFrame},
	} {
		for i := range cfg.CascadeCount {
			fc := fwdFrame.Cascades[i]
			rc := pair.frame.Cascades[i]
			if !(math.Abs(float64(fc.TexelSize-rc.TexelSize)) <= 1e-2) {
				t.Fatalf("%s cascade %d TexelSize = %v, want ~%v", pair.name, i, rc.TexelSize, fc.TexelSize)
			}
			if !(fc.Center.Dist(rc.Center) <= 1e-2) || !(math.Abs(float64(fc.Radius-rc.Radius)) <= 1e-2) {
				t.Fatalf("%s cascade %d sphere = (%v, r=%v), want ~(%v, r=%v)", pair.name, i, rc.Center, rc.Radius, fc.Center, fc.Radius)
			}
			for m := range 16 {
				if !finite(rc.LightViewProj[m]) {
					t.Fatalf("%s cascade %d LightViewProj[%d] is non-finite", pair.name, i, m)
				}
				if !(math.Abs(float64(fc.LightViewProj[m]-rc.LightViewProj[m])) <= 1e-2) {
					t.Fatalf("%s cascade %d LightViewProj[%d] = %v, want ~%v", pair.name, i, m, rc.LightViewProj[m], fc.LightViewProj[m])
				}
			}
		}
	}
}

func TestReversedZDepthHelpersAndFogVolumeWGSLCompile(t *testing.T) {
	if _, err := compileCachedWGSL(DepthHelpersWGSL + `
@vertex fn vs_main() -> @builtin(position) vec4<f32> { return vec4<f32>(0.0, 0.0, 0.0, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> {
	let p = mat4x4<f32>(vec4<f32>(1.0, 0.0, 0.0, 0.0), vec4<f32>(0.0, 1.0, 0.0, 0.0), vec4<f32>(0.0, 0.0, 0.0, -1.0), vec4<f32>(0.0, 0.0, 0.25, 0.0));
	let z = linear_view_depth(0.00005, p);
	let s = select(0.0, 1.0, is_sky_depth(0.0, p) && !is_sky_depth(0.00005, p) && depth_occludes(0.00004, 0.00005, p));
	return vec4<f32>(z, far_plane_ndc_z(p), s, 1.0);
}
`); err != nil {
		t.Fatalf("DepthHelpersWGSL failed to compile: %v", err)
	}
	if _, err := compileCachedWGSL(FogVolumeWGSL); err != nil {
		t.Fatalf("FogVolumeWGSL failed to compile: %v", err)
	}
	if _, err := compileCachedWGSL(FogVolumeDensityWGSL); err != nil {
		t.Fatalf("FogVolumeDensityWGSL failed to compile: %v", err)
	}
}
