package editor

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// Issue #4566: the viewport overlay drew no outline for a line emitter and no inner circle for an annulus.
func TestParticleViewportOverlayDrawsLineAndAnnulusShapes(t *testing.T) {
	fsys := fstest.MapFS{}
	for name, shape := range map[string]particles.Shape{
		"fx/line.particles.yaml":    particles.Line(40),
		"fx/annulus.particles.yaml": particles.Annulus(10, 30),
	} {
		data, err := particles.MarshalConfigYAML(particles.Config{Shape: shape, MaxParticles: 1})
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Shapes",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{{
			Name:  "fx",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "line", X: 100, Y: 60, Rotation: math.Pi / 2, Particles: &sceneformat.ParticlesRef{File: "fx/line.particles.yaml"}},
				{ID: "annulus", X: 200, Y: 60, Particles: &sceneformat.ParticlesRef{File: "fx/annulus.particles.yaml"}},
			},
		}},
	}
	ed, err := New(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	ed.SetCanvasSize(320, 180)
	ed.SetView2D(View2D{X: 160, Y: 90, Zoom: 2})

	var d core.Drawing
	ed.drawParticleEmitterOverlays(&d, ed.Built)
	m := ed.layerAffineFor(sceneformat.SpaceWorld, 1, 1)
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 0.01 }

	// Rotated a quarter turn, the 40-point segment runs vertically through the emitter.
	a := m.TransformPoint(math2d.Vec2{X: 100, Y: 40})
	b := m.TransformPoint(math2d.Vec2{X: 100, Y: 80})
	foundLine := false
	for i := 0; i+1 < len(d.Ops); i++ {
		mv, ln := d.Ops[i], d.Ops[i+1]
		if mv.Kind != core.DrawMoveTo || ln.Kind != core.DrawLineTo {
			continue
		}
		if (near(mv.X, a.X) && near(mv.Y, a.Y) && near(ln.X, b.X) && near(ln.Y, b.Y)) ||
			(near(mv.X, b.X) && near(mv.Y, b.Y) && near(ln.X, a.X) && near(ln.Y, a.Y)) {
			foundLine = true
		}
	}
	if !foundLine {
		t.Fatalf("overlay drew no segment from (%.2f, %.2f) to (%.2f, %.2f)", a.X, a.Y, b.X, b.Y)
	}

	zoom := strokeScale(m)
	var radii []float32
	for _, op := range d.Ops {
		if op.Kind == core.DrawArc && op.R() > 6 {
			radii = append(radii, op.R())
		}
	}
	if len(radii) != 2 || !near(radii[0], 30*zoom) || !near(radii[1], 10*zoom) {
		t.Fatalf("annulus overlay arcs = %v, want outer %v and inner %v", radii, 30*zoom, 10*zoom)
	}
}

// Issue #4566: switching the shape kind dropped an annulus's inner radius and had no line kind.
func TestParticleShapeOfKindKeepsSharedSizes(t *testing.T) {
	circleAnnulus := particles.Circle(30).WithInnerRadius(12)
	for _, tc := range []struct {
		kind string
		cur  particles.Shape
		want particles.Shape
	}{
		{"ring", circleAnnulus, particles.Annulus(12, 30)},
		{"circle", particles.Annulus(12, 30), circleAnnulus},
		{"circle", particles.Ring(20), particles.Circle(20)},
		{"ring", particles.Point(), particles.Ring(16)},
		{"circle", particles.Line(50), particles.Circle(12)},
		{"line", particles.Annulus(12, 30), particles.Line(32)},
		{"line", particles.Line(50), particles.Line(50)},
		{"rect", particles.Line(50), particles.Rect(24, 16)},
		{"point", particles.Annulus(12, 30), particles.Point()},
	} {
		if got := particleShapeOfKind(tc.kind, tc.cur); got != tc.want {
			t.Errorf("particleShapeOfKind(%q, %+v) = %+v, want %+v", tc.kind, tc.cur, got, tc.want)
		}
	}
	if got := particleRoundShape("ring", 10, 25); got != particles.Annulus(10, 10) {
		t.Errorf("particleRoundShape(ring, 10, 25) = %+v, want the inner radius held to 10", got)
	}
	if got := particleRoundShape("circle", 10, -4); got != particles.Circle(10) {
		t.Errorf("particleRoundShape(circle, 10, -4) = %+v, want Circle(10)", got)
	}
}

// Issue #4566: kind changes kept no arc, emitFrom, or local transform, and a points shape had no kind to keep.
func TestParticleShapeOfKindKeepsShapeSettings(t *testing.T) {
	tf := func(sh particles.Shape) particles.Shape {
		return sh.WithOffset(math2d.Vec2{X: 3, Y: 1}).WithRotation(0.25).WithScale(math2d.Vec2{X: 1, Y: 2})
	}
	for _, tc := range []struct {
		kind string
		cur  particles.Shape
		want particles.Shape
	}{
		{"circle", tf(particles.Annulus(5, 20).Arc(2)), tf(particles.Circle(20).WithInnerRadius(5).Arc(2))},
		{"rect", tf(particles.Annulus(5, 20).Arc(2)), tf(particles.Rect(24, 16))},
		{"rect", tf(particles.Rect(8, 6).Outline()), tf(particles.Rect(8, 6).Outline())},
		{"line", tf(particles.Rect(8, 6).Outline()), tf(particles.Line(32))},
		{"point", tf(particles.Line(10)), tf(particles.Point())},
	} {
		if got := particleShapeOfKind(tc.kind, tc.cur); got != tc.want {
			t.Errorf("particleShapeOfKind(%q, %+v) = %+v, want %+v", tc.kind, tc.cur, got, tc.want)
		}
	}
	pts := particles.Points([]math2d.Vec2{{X: 1}, {Y: 2}})
	if got := particleShapeOfKind("points", pts); got.Kind() != "points" || len(got.Points()) != 2 {
		t.Errorf("particleShapeOfKind(points, points) = %+v, want the points shape unchanged", got)
	}
	if got := particleShapeOfKind("points", particles.Circle(4)); got != particles.Point() {
		t.Errorf("particleShapeOfKind(points, circle) = %+v, want Point()", got)
	}
}

// Issue #4566: the line overlay must follow the shape's own transform, not only the emitter's rotation.
func TestParticleShapeWorldPointAppliesShapeThenEmitterTransform(t *testing.T) {
	em := &particles.Emitter{
		X: 100, Y: 60, Rotation: math.Pi / 2,
		Shape: particles.Line(40).WithScale(math2d.Vec2{X: 2, Y: 1}).WithRotation(math.Pi / 2).WithOffset(math2d.Vec2{X: 5}),
	}
	// (10, 0) scales to (20, 0), turns to (0, 20), shifts to (5, 20), and the emitter turns it to (-20, 5).
	got := particleShapeWorldPoint(em, 10, 0)
	if !(math.Abs(float64(got.X-80)) <= 1e-4) || !(math.Abs(float64(got.Y-65)) <= 1e-4) {
		t.Fatalf("particleShapeWorldPoint = %+v, want (80, 65)", got)
	}
}
