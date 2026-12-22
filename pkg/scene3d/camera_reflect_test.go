package scene3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestCameraReflectAcrossPlane(t *testing.T) {
	for _, revZ := range []bool{false, true} {
		mode := "stdZ"
		if revZ {
			mode = "revZ"
		}
		t.Run(mode+"/horizontal", func(t *testing.T) {
			cam := NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 3, Z: 6}, math3d.DegToRad(55), 16.0/9.0, 0.1, 200)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			cam.Projection.ReversedZ = revZ
			orig := *cam

			plane := math3d.PlaneFromPointNormal(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())
			rc, ok := cam.ReflectAcrossPlane(plane)
			if !ok {
				t.Fatal("ReflectAcrossPlane returned ok=false for camera above plane")
			}

			// Source camera must remain unmutated.
			if *cam != orig {
				t.Fatal("ReflectAcrossPlane mutated source camera")
			}

			// Reflected camera position across y = 1: y = 3 -> y = -1.
			wantPos := math3d.Vec3{X: 1, Y: -1, Z: 6}
			if !rc.Camera.Pos.ApproxEqual(wantPos, 1e-4) {
				t.Fatalf("reflected Pos = %v, want %v", rc.Camera.Pos, wantPos)
			}
			if !rc.Eye.ApproxEqual(wantPos.Vec4(1), 1e-4) {
				t.Fatalf("reflected Eye = %v, want %v", rc.Eye, wantPos.Vec4(1))
			}

			// Projection metadata preserved.
			if rc.Camera.Projection.ReversedZ != revZ ||
				rc.Camera.Projection.Aspect != orig.Projection.Aspect ||
				rc.Camera.Projection.Near != orig.Projection.Near ||
				rc.Camera.Projection.Far != orig.Projection.Far ||
				rc.Camera.Projection.FOVY != orig.Projection.FOVY {
				t.Fatalf("reflected projection metadata mismatch: got %+v", rc.Camera.Projection)
			}
			if !rc.Camera.ProjMatrix().ApproxEqual(rc.ObliqueProj, 1e-5) {
				t.Fatalf("reflected Camera.ProjMatrix() does not match ObliqueProj")
			}

			// Determinant of reflected view matrix is -1 (inverted winding).
			if det := rc.View.Det(); !math3d.ApproxEqual(det, -1, 1e-4) {
				t.Fatalf("det(rc.View) = %v, want -1", det)
			}

			// Point on the mirror plane must project to the EXACT same screen XY as the main camera,
			// and lie on the oblique near clip plane (NDC z == 0 for stdZ, 1 for revZ).
			onMirror := math3d.Vec3{X: 0, Y: 1, Z: 0}
			mainClip := cam.ViewProj().MulVec4(onMirror.Vec4(1))
			reflClip := rc.ViewProj.MulVec4(onMirror.Vec4(1))
			if !math3d.ApproxEqual(mainClip.X/mainClip.W, reflClip.X/reflClip.W, 1e-4) ||
				!math3d.ApproxEqual(mainClip.Y/mainClip.W, reflClip.Y/reflClip.W, 1e-4) {
				t.Fatalf("mirror point screen XY mismatch: main=(%v,%v) refl=(%v,%v)",
					mainClip.X/mainClip.W, mainClip.Y/mainClip.W,
					reflClip.X/reflClip.W, reflClip.Y/reflClip.W)
			}
			zOn := reflClip.Z / reflClip.W
			wantOn := float32(0)
			if revZ {
				wantOn = 1
			}
			if !math3d.ApproxEqual(zOn, wantOn, 1e-4) {
				t.Fatalf("on-mirror NDC z = %v, want %v", zOn, wantOn)
			}

			// Point ABOVE mirror (y = +3) is visible in reflection; point BELOW mirror (y = -1) is clipped!
			above := math3d.Vec3{X: 0, Y: 3, Z: 0}
			below := math3d.Vec3{X: 0, Y: -1, Z: 0}
			cAbove := rc.ViewProj.MulVec4(above.Vec4(1))
			cBelow := rc.ViewProj.MulVec4(below.Vec4(1))
			zAbove := cAbove.Z / cAbove.W
			zBelow := cBelow.Z / cBelow.W
			if !revZ {
				if !(zAbove > 0 && zAbove <= 1) {
					t.Fatalf("stdZ above-mirror NDC z = %v, want in (0, 1]", zAbove)
				}
				if !(zBelow < 0) {
					t.Fatalf("stdZ below-mirror NDC z = %v, want < 0 (clipped)", zBelow)
				}
			} else {
				if !(zAbove >= 0 && zAbove < 1) {
					t.Fatalf("revZ above-mirror NDC z = %v, want in [0, 1)", zAbove)
				}
				if !(zBelow > 1) {
					t.Fatalf("revZ below-mirror NDC z = %v, want > 1 (clipped)", zBelow)
				}
			}
		})

		t.Run(mode+"/tilted_plane", func(t *testing.T) {
			cam := NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 6}, math3d.DegToRad(60), 1.5, 0.1, 100)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			cam.Projection.ReversedZ = revZ

			normal := math3d.Vec3{X: 0.3, Y: 0.85, Z: 0.42}.Norm()
			plane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), normal)
			rc, ok := cam.ReflectAcrossPlane(plane)
			if !ok {
				t.Fatal("ReflectAcrossPlane failed on tilted plane")
			}
			inFront := normal.Scale(2.0)
			behind := normal.Scale(-2.0)
			cFront := rc.ViewProj.MulVec4(inFront.Vec4(1))
			cBehind := rc.ViewProj.MulVec4(behind.Vec4(1))
			zFront := cFront.Z / cFront.W
			zBehind := cBehind.Z / cBehind.W
			if !revZ {
				if !(zFront > 0 && zFront <= 1) || !(zBehind < 0) {
					t.Fatalf("stdZ tilted clipping failed: zFront=%v zBehind=%v", zFront, zBehind)
				}
			} else {
				if !(zFront >= 0 && zFront < 1) || !(zBehind > 1) {
					t.Fatalf("revZ tilted clipping failed: zFront=%v zBehind=%v", zFront, zBehind)
				}
			}
		})
	}
}

func TestCameraReflectAcrossPlaneOrthographicAndInvalid(t *testing.T) {
	ortho := NewOrthographicCamera(math3d.Vec3{X: 0, Y: 4, Z: 6}, 10, 1.5, 0.1, 100)
	ortho.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	plane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

	rc, ok := ortho.ReflectAcrossPlane(plane)
	if !ok {
		t.Fatal("orthographic ReflectAcrossPlane failed")
	}
	if rc.Eye.W != 0 {
		t.Fatalf("orthographic reflected Eye.W = %v, want 0", rc.Eye.W)
	}
	if rc.Camera.Projection.OrthoHeight != 10 {
		t.Fatalf("orthographic OrthoHeight = %v, want 10", rc.Camera.Projection.OrthoHeight)
	}

	// Nil camera
	var nilCam *Camera
	if _, ok := nilCam.ReflectAcrossPlane(plane); ok {
		t.Fatal("nil camera should return ok=false")
	}

	// Camera behind or on the plane
	behindCam := NewPerspectiveCamera(math3d.Vec3{X: 0, Y: -1, Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	if _, ok := behindCam.ReflectAcrossPlane(plane); ok {
		t.Fatal("camera behind plane should return ok=false")
	}
	onCam := NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	if _, ok := onCam.ReflectAcrossPlane(plane); ok {
		t.Fatal("camera on plane should return ok=false")
	}

	// Degenerate / NaN plane
	nan := float32(math.NaN())
	if _, ok := ortho.ReflectAcrossPlane(math3d.Plane{}); ok {
		t.Fatal("zero plane should return ok=false")
	}
	if _, ok := ortho.ReflectAcrossPlane(math3d.Plane{Normal: math3d.Vec3{X: nan, Y: 1}}); ok {
		t.Fatal("NaN plane should return ok=false")
	}

	// Looking completely away from the mirror (reflected frustum lies entirely behind the mirror plane)
	// must return ok=false so callers skip an unclipped reflection pass.
	for _, revZ := range []bool{false, true} {
		awayPersp := NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 5}, math3d.DegToRad(45), 1.5, 0.1, 50)
		awayPersp.LookAt(math3d.Vec3{X: 0, Y: 20, Z: 5}, math3d.Vec3Forward())
		awayPersp.Projection.ReversedZ = revZ
		if _, ok := awayPersp.ReflectAcrossPlane(plane); ok {
			t.Fatalf("revZ=%v: perspective camera looking away from mirror should return ok=false", revZ)
		}

		awayOrtho := NewOrthographicCamera(math3d.Vec3{X: 0, Y: 3, Z: 5}, 4, 1.0, 0.1, 50)
		awayOrtho.LookAt(math3d.Vec3{X: 0, Y: 20, Z: 5}, math3d.Vec3Forward())
		awayOrtho.Projection.ReversedZ = revZ
		if _, ok := awayOrtho.ReflectAcrossPlane(plane); ok {
			t.Fatalf("revZ=%v: orthographic camera looking away from mirror should return ok=false", revZ)
		}
	}
}

func TestReflectedCameraFrustum(t *testing.T) {
	for _, revZ := range []bool{false, true} {
		cam := NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 6}, math3d.DegToRad(55), 1.5, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		cam.Projection.ReversedZ = revZ
		plane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

		rc, ok := cam.ReflectAcrossPlane(plane)
		if !ok {
			t.Fatalf("revZ=%v: ReflectAcrossPlane failed", revZ)
		}
		f := rc.Frustum()
		// Point above the mirror inside the reflected view must be inside the frustum.
		if !f.ContainsPoint(math3d.Vec3{X: 0, Y: 2, Z: 0}) {
			t.Fatalf("revZ=%v: expected (0, 2, 0) above mirror inside ReflectedCamera.Frustum()", revZ)
		}
		// Point below the mirror (behind the oblique near plane) must be culled outside.
		if f.ContainsPoint(math3d.Vec3{X: 0, Y: -2, Z: 0}) {
			t.Fatalf("revZ=%v: expected (0, -2, 0) below mirror outside ReflectedCamera.Frustum()", revZ)
		}
	}
}
