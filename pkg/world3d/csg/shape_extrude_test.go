package csg_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func TestShape2DExtrudeDepthAndCurvePath(t *testing.T) {
	// Build a rounded plate with two curved holes using math2d.Shape2D.
	const w, h, r = float32(6), float32(4), float32(0.5)
	shape := math2d.NewShape2D().
		MoveTo(-w/2+r, -h/2).
		LineTo(w/2-r, -h/2).
		Arc(w/2-r, -h/2+r, r, -math.Pi/2, 0, false).
		LineTo(w/2, h/2-r).
		Arc(w/2-r, h/2-r, r, 0, math.Pi/2, false).
		LineTo(-w/2+r, h/2).
		Arc(-w/2+r, h/2-r, r, math.Pi/2, math.Pi, false).
		LineTo(-w/2, -h/2+r).
		Arc(-w/2+r, -h/2+r, r, math.Pi, 1.5*math.Pi, false).
		ClosePath().
		AddHole(
			math2d.NewPath2D().Arc(-1.3, 0, 0.7, 0, float32(2*math.Pi), true),
			math2d.NewPath2D().Ellipse(1.3, 0, 0.8, 0.5, 0, float32(2*math.Pi), true, 0),
		)

	// Depth extrusion: watertight manifold with genus 2 (Euler characteristic 2 - 2*2 = -2).
	const depth = float32(0.5)
	poly := csg.PolygonFromShape(shape, 12)
	poly.Mode = csg.PolygonDepth
	poly.Depth = depth
	solid, err := poly.Build()
	if err != nil {
		t.Fatalf("PolygonFromShape depth Build: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	euler := assertClosedConsistentlyWound(t, "shape depth", res.Mesh)
	if euler != -2 {
		t.Errorf("shape depth Euler = %d, want -2 (genus 2)", euler)
	}

	// Verify extruded volume matches triangulated 2D area * depth.
	verts, tris, err := shape.Triangulate(12)
	if err != nil {
		t.Fatalf("shape.Triangulate: %v", err)
	}
	var area2D float64
	for _, tr := range tris {
		a, b, c := verts[tr[0]], verts[tr[1]], verts[tr[2]]
		area2D += 0.5 * ((float64(b.X)-float64(a.X))*(float64(c.Y)-float64(a.Y)) -
			(float64(b.Y)-float64(a.Y))*(float64(c.X)-float64(a.X)))
	}
	assertApprox(t, "shape depth volume", res.Volume(), area2D*float64(depth), 1e-2)

	// Sweep a washer Shape2D along a mixed vertical CurvePath3D (line + arc + vertical line).
	washer := math2d.NewShape2D().
		Arc(0, 0, 0.35, 0, float32(2*math.Pi), false).
		AddHole(math2d.NewPath2D().Arc(0, 0, 0.18, 0, float32(2*math.Pi), true))

	rail := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 0, Z: 0}),
		math3d.NewArcCurve3D(math3d.Vec3{X: 2, Y: 1.5, Z: 0}, math3d.Vec3UnitX(), math3d.Vec3UnitY(), 1.5, -math.Pi/2, 0, false),
		math3d.NewLineCurve3D(math3d.Vec3{X: 3.5, Y: 1.5, Z: 0}, math3d.Vec3{X: 3.5, Y: 3.5, Z: 0}),
	}, false)

	pipePoly := csg.PolygonFromShape(washer, 16)
	pipePoly.Mode = csg.PolygonPath
	pipePoly.Path = rail
	pipePoly.Interval = 0.25
	pipeSolid, err := pipePoly.Build()
	if err != nil {
		t.Fatalf("PolygonFromShape path Build: %v", err)
	}
	pipeRes := pipeSolid.ToMesh()
	assertValidMesh(t, pipeRes)
	if pipeEuler := assertClosedConsistentlyWound(t, "hollow curvepath pipe", pipeRes.Mesh); pipeEuler != 0 {
		t.Errorf("hollow pipe Euler = %d, want 0 (genus 1)", pipeEuler)
	}
}
