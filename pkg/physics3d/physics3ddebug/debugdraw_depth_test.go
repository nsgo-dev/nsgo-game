//go:build !release

package physics3ddebug_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3ddebug"
	"github.com/nsgo-dev/nsgo/core"
)

// depthMode pairs a depth convention's math3d projections with the physics3ddebug entry points and style that clip for it.
type depthMode struct {
	name        string
	perspective func(fovY, aspect, near, far float32) math3d.Mat4
	ortho       func(left, right, bottom, top, near, far float32) math3d.Mat4
	project     func(math3d.Mat4, core.Bounds, physics3d.Vec3) (core.Point, float32, bool)
	line        func(*core.Drawing, math3d.Mat4, core.Bounds, physics3d.Vec3, physics3d.Vec3, core.Color, float32)
	depthNO     bool
	minZ        float32
}

var depthModes = []depthMode{
	{name: "ZO", perspective: math3d.Perspective, ortho: math3d.Ortho, project: physics3ddebug.Project, line: physics3ddebug.DrawLine3D, minZ: 0},
	{name: "NO", perspective: math3d.PerspectiveNO, ortho: math3d.OrthoNO, project: physics3ddebug.ProjectNO, line: physics3ddebug.DrawLine3DNO, depthNO: true, minZ: -1},
}

func (m depthMode) style() physics3ddebug.DebugStyle {
	st := physics3ddebug.DefaultDebugStyle()
	st.DepthNO = m.depthNO
	return st
}

// orthoViewProj is an orthographic camera at the origin looking down -Z.
func orthoViewProj(ortho func(left, right, bottom, top, near, far float32) math3d.Mat4) math3d.Mat4 {
	proj := ortho(-10, 10, -10, 10, 0.1, 100)
	view := math3d.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1}, math3d.Vec3Up())
	return proj.Mul(view)
}

func TestDebugDrawClipsBehindOrthoCamera(t *testing.T) {
	vp := core.Bounds{Size: core.Size{Width: 200, Height: 200}}
	behind := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{Z: 50}, HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}})
	front := physics3d.BoxShape(physics3d.Box{Center: physics3d.Vec3{Z: -50}, HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}})
	count := func(t *testing.T, viewProj math3d.Mat4, shape physics3d.Shape, style physics3ddebug.DebugStyle) int {
		return len(extractSegments(t, renderCanvasOps(t, 200, 200, func(d *core.Drawing) {
			physics3ddebug.DrawShape(d, viewProj, vp, shape, style)
		})))
	}

	for _, m := range depthModes {
		t.Run(m.name, func(t *testing.T) {
			viewProj := orthoViewProj(m.ortho)
			if n := count(t, viewProj, behind, m.style()); n != 0 {
				t.Fatalf("drew %d edges of a box 50 units behind the orthographic camera", n)
			}
			if n := count(t, viewProj, front, m.style()); n != 12 {
				t.Fatalf("drew %d edges of a box in front of the camera, want 12", n)
			}
			contactOps := renderCanvasOps(t, 200, 200, func(d *core.Drawing) {
				physics3ddebug.DrawContact(d, viewProj, vp, physics3d.Contact{Hit: true, Point: physics3d.Vec3{Z: 50}, Normal: physics3d.Vec3{Y: 1}}, m.style())
			})
			if len(contactOps) != 0 {
				t.Fatalf("contact behind the camera emitted %d ops", len(contactOps))
			}
			if _, _, ok := m.project(viewProj, vp, physics3d.Vec3{Z: 50}); ok {
				t.Fatal("point behind the camera projected as visible")
			}
		})
	}

	// DepthNO with a [0, 1] orthographic camera keeps the box behind it (#546); without this the checks above prove nothing.
	if n := count(t, orthoViewProj(math3d.Ortho), behind, depthModes[1].style()); n == 0 {
		t.Fatal("DepthNO clipped the box behind a [0, 1] orthographic camera")
	}
	if _, _, ok := physics3ddebug.ProjectNO(orthoViewProj(math3d.Ortho), vp, physics3d.Vec3{Z: 50}); !ok {
		t.Fatal("ProjectNO rejected a point behind a [0, 1] orthographic camera")
	}
}

func TestDrawLine3DClipsAtNearPlane(t *testing.T) {
	vp := core.Bounds{Size: core.Size{Width: 200, Height: 200}}
	draw := func(t *testing.T, line func(*core.Drawing, math3d.Mat4, core.Bounds, physics3d.Vec3, physics3d.Vec3, core.Color, float32), viewProj math3d.Mat4, a, b physics3d.Vec3) []seg2D {
		return extractSegments(t, renderCanvasOps(t, 200, 200, func(d *core.Drawing) {
			line(d, viewProj, vp, a, b, core.RGB(0xFF0000), 1)
		}))
	}

	for _, m := range depthModes {
		t.Run(m.name, func(t *testing.T) {
			viewProj := orthoViewProj(m.ortho)
			if segs := draw(t, m.line, viewProj, physics3d.Vec3{X: -1, Z: 50}, physics3d.Vec3{X: 1, Z: 50}); len(segs) != 0 {
				t.Fatalf("drew %d segments behind the camera", len(segs))
			}
			segs := draw(t, m.line, viewProj, physics3d.Vec3{X: -10, Z: 10}, physics3d.Vec3{X: 10, Z: -10})
			if len(segs) != 1 {
				t.Fatalf("crossing segment produced %d segments, want 1", len(segs))
			}
			if !approx(segs[0].x0, 101, 1e-2) || !approx(segs[0].x1, 200, 1e-2) {
				t.Fatalf("clipped segment x = %v..%v, want 101..200", segs[0].x0, segs[0].x1)
			}
		})
	}

	if segs := draw(t, physics3ddebug.DrawLine3DNO, orthoViewProj(math3d.Ortho), physics3d.Vec3{X: -1, Z: 50}, physics3d.Vec3{X: 1, Z: 50}); len(segs) != 1 {
		t.Fatalf("DrawLine3DNO with a [0, 1] orthographic camera drew %d segments, want the 1 its [-1, 1] near plane keeps", len(segs))
	}
}
