package csg_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
)

func FuzzCSGBooleans(f *testing.F) {
	f.Add(float32(2), float32(2), float32(2), float32(1), float32(1), float32(1), float32(0.5), float32(0), float32(0), uint8(0), uint8(0))
	f.Add(float32(4), float32(3), float32(2), float32(4), float32(3), float32(2), float32(0), float32(0), float32(0), uint8(2), uint8(1))
	f.Add(float32(1), float32(1), float32(1), float32(0.5), float32(2), float32(0.5), float32(0.25), float32(0.25), float32(0), uint8(1), uint8(2))

	f.Fuzz(func(t *testing.T, sx1, sy1, sz1, sx2, sy2, sz2, ox, oy, oz float32, opByte, shapeByte uint8) {
		clampDim := func(v float32) float32 {
			if v != v || v <= 0.05 || v > 20 {
				return 1.0
			}
			return v
		}
		clampOff := func(v float32) float32 {
			if v != v || v < -10 || v > 10 {
				return 0
			}
			return v
		}
		a, err := csg.Box(math3d.Vec3{X: clampDim(sx1), Y: clampDim(sy1), Z: clampDim(sz1)})
		if err != nil {
			return
		}
		var b *csg.Solid
		switch shapeByte % 4 {
		case 0:
			b, err = csg.Box(math3d.Vec3{X: clampDim(sx2), Y: clampDim(sy2), Z: clampDim(sz2)})
		case 1:
			b, err = csg.Cylinder(clampDim(sx2)*0.5, clampDim(sy2), 10)
		case 2:
			b, err = csg.Sphere(clampDim(sx2)*0.5, 10, 6)
		default:
			b, err = csg.Cone(clampDim(sx2)*0.5, clampDim(sy2), 10)
		}
		if err != nil {
			return
		}
		b = b.Transform(math3d.Translate(math3d.Vec3{X: clampOff(ox), Y: clampOff(oy), Z: clampOff(oz)})).WithMaterial(1)

		op := csg.Op(opByte % 3)
		out1, err := csg.Apply(op, a, b)
		if err != nil {
			return
		}
		res1 := out1.ToMesh()
		if len(res1.Mesh.Positions) > 0 {
			if err := res1.Mesh.Validate(); err != nil {
				t.Fatalf("invalid mesh from op %v: %v", op, err)
			}
		}
		// Must be deterministic for the same input.
		out2, err := csg.Apply(op, a, b)
		if err != nil {
			t.Fatalf("second Apply failed: %v", err)
		}
		res2 := out2.ToMesh()
		if len(res1.Mesh.Positions) != len(res2.Mesh.Positions) || len(res1.Mesh.Indices) != len(res2.Mesh.Indices) {
			t.Fatalf("non-deterministic result for op %v", op)
		}
	})
}

func FuzzPolygonExtrude(f *testing.F) {
	f.Add(float32(0), float32(0), float32(2), float32(0), float32(1), float32(2), float32(1.5), uint8(0))
	f.Add(float32(1), float32(-1), float32(2), float32(-1), float32(2), float32(1), float32(180), uint8(1))
	f.Fuzz(func(t *testing.T, x0, y0, x1, y1, x2, y2, param float32, mode uint8) {
		pts := []math3d.Vec2{{X: x0, Y: y0}, {X: x1, Y: y1}, {X: x2, Y: y2}}
		p := csg.Polygon{Points: pts}
		switch mode % 2 {
		case 0:
			p.Mode = csg.PolygonDepth
			p.Depth = param
		default:
			p.Mode = csg.PolygonSpin
			p.SpinDegrees = param
			p.SpinSides = 8
		}
		s, err := p.Build()
		if err != nil {
			return
		}
		res := s.ToMesh()
		if len(res.Mesh.Positions) > 0 {
			if err := res.Mesh.Validate(); err != nil {
				t.Fatalf("invalid extruded mesh: %v", err)
			}
		}
	})
}

func FuzzText(f *testing.F) {
	f.Add("NSGO", float32(1), float32(0.25), float32(0), uint8(0), uint8(0))
	f.Add("42\nB8", float32(0.7), float32(0.2), float32(2), uint8(1), uint8(8))
	f.Add("中", float32(1), float32(1), float32(0), uint8(2), uint8(3))
	f.Fuzz(func(t *testing.T, text string, size, depth, lineSpacing float32, align, segments uint8) {
		if len(text) > 64 {
			text = text[:64]
		}
		s, err := csg.Text{Text: text, Font: csg.DefaultFont(), Size: size, Depth: depth, LineSpacing: lineSpacing, Align: csg.TextAlign(align % 4), Segments: int(segments % 32)}.Build()
		if err != nil {
			if !errors.Is(err, csg.ErrInvalidInput) && !errors.Is(err, csg.ErrComplexityLimit) {
				t.Fatalf("Build error %v wraps neither ErrInvalidInput nor ErrComplexityLimit", err)
			}
			return
		}
		res := s.ToMesh()
		if len(res.Mesh.Positions) > 0 {
			if err := res.Mesh.Validate(); err != nil {
				t.Fatalf("invalid text mesh: %v", err)
			}
		}
	})
}
