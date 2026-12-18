package csg_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func vec2s(pts ...[2]float32) []math3d.Vec2 {
	out := make([]math3d.Vec2, len(pts))
	for i, p := range pts {
		out[i] = math3d.Vec2{X: p[0], Y: p[1]}
	}
	return out
}

// TestValidatePolygonMatchesBuild pins that ValidatePolygon refuses exactly the outlines Polygon.Build refuses for their outline, and names the point at fault where there is one.
func TestValidatePolygonMatchesBuild(t *testing.T) {
	for _, tc := range []struct {
		name      string
		points    []math3d.Vec2
		mode      csg.PolygonMode
		wantIndex int // -1: an error about the whole outline; -2: valid
	}{
		{"valid square", vec2s([2]float32{0, 0}, [2]float32{1, 0}, [2]float32{1, 1}, [2]float32{0, 1}), csg.PolygonDepth, -2},
		{"valid lathe profile on the axis", vec2s([2]float32{0, 0}, [2]float32{1, 0}, [2]float32{1, 1}, [2]float32{0, 1}), csg.PolygonSpin, -2},
		{"spin point left of the axis", vec2s([2]float32{1, 0}, [2]float32{-1, 0}, [2]float32{1, 1}), csg.PolygonSpin, 1},
		{"negative X is fine in depth mode", vec2s([2]float32{-1, 0}, [2]float32{1, 0}, [2]float32{1, 1}), csg.PolygonDepth, -2},
		{"zero area", vec2s([2]float32{0, 0}, [2]float32{1, 0}, [2]float32{2, 0}), csg.PolygonDepth, -1},
		{"self-intersecting", vec2s([2]float32{0, 0}, [2]float32{3, 2}, [2]float32{3, 0}, [2]float32{0, 1}), csg.PolygonDepth, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := csg.ValidatePolygon(tc.points, tc.mode)
			_, buildErr := csg.Polygon{Points: tc.points, Mode: tc.mode, Depth: 1}.Build()
			if tc.wantIndex == -2 {
				if err != nil || buildErr != nil {
					t.Fatalf("ValidatePolygon = %v, Build = %v, want both nil", err, buildErr)
				}
				return
			}
			if err == nil || buildErr == nil {
				t.Fatalf("ValidatePolygon = %v, Build = %v, want both to fail", err, buildErr)
			}
			if err.Error() != buildErr.Error() {
				t.Errorf("ValidatePolygon = %q, Build = %q, want the same error", err, buildErr)
			}
			if !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("ValidatePolygon = %v, want ErrInvalidInput", err)
			}
			var pe *csg.PolygonPointError
			gotPoint := errors.As(err, &pe)
			switch {
			case tc.wantIndex >= 0 && (!gotPoint || pe.Index != tc.wantIndex || pe.Hole != -1):
				t.Errorf("ValidatePolygon = %v, want a *PolygonPointError at hole -1 index %d", err, tc.wantIndex)
			case tc.wantIndex < 0 && gotPoint:
				t.Errorf("ValidatePolygon = %v at point %d, want an error about the whole outline", err, pe.Index)
			}
		})
	}
}

// TestValidatePolygonHolesMatchesBuild pins that ValidatePolygonHoles refuses the same holed outlines Polygon.Build refuses and carries the hole and point indices on per-point errors.
func TestValidatePolygonHolesMatchesBuild(t *testing.T) {
	square := vec2s([2]float32{-1, -1}, [2]float32{1, -1}, [2]float32{1, 1}, [2]float32{-1, 1})
	spinRect := vec2s([2]float32{1, -1}, [2]float32{3, -1}, [2]float32{3, 1}, [2]float32{1, 1})
	circle := func(cx, cy, r float32, n int) []math3d.Vec2 {
		out := make([]math3d.Vec2, n)
		for i := range n {
			a := 2 * math.Pi * float64(i) / float64(n)
			out[i] = math3d.Vec2{X: cx + r*float32(math.Cos(a)), Y: cy + r*float32(math.Sin(a))}
		}
		return out
	}

	for _, tc := range []struct {
		name      string
		points    []math3d.Vec2
		holes     [][]math3d.Vec2
		mode      csg.PolygonMode
		wantErr   error // nil: valid
		wantHole  int
		wantIndex int // -1 when not a per-point error
	}{
		{
			name:    "valid washer depth",
			points:  square,
			holes:   [][]math3d.Vec2{vec2s([2]float32{-0.4, -0.4}, [2]float32{-0.4, 0.4}, [2]float32{0.4, 0.4}, [2]float32{0.4, -0.4})},
			mode:    csg.PolygonDepth,
			wantErr: nil,
		},
		{
			name:    "valid hollow spin profile",
			points:  spinRect,
			holes:   [][]math3d.Vec2{vec2s([2]float32{1.5, -0.5}, [2]float32{2.5, -0.5}, [2]float32{2.5, 0.5}, [2]float32{1.5, 0.5})},
			mode:    csg.PolygonSpin,
			wantErr: nil,
		},
		{
			name:      "hole point non-finite",
			points:    square,
			holes:     [][]math3d.Vec2{vec2s([2]float32{-0.4, -0.4}, [2]float32{float32(math.NaN()), 0}, [2]float32{0.4, 0.4})},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrInvalidInput,
			wantHole:  0,
			wantIndex: 1,
		},
		{
			name:      "second hole point non-finite",
			points:    square,
			holes:     [][]math3d.Vec2{vec2s([2]float32{-0.8, -0.8}, [2]float32{-0.2, -0.8}, [2]float32{-0.2, -0.2}), vec2s([2]float32{0.2, 0.2}, [2]float32{0.8, 0.2}, [2]float32{0.8, float32(math.Inf(1))})},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrInvalidInput,
			wantHole:  1,
			wantIndex: 2,
		},
		{
			name:      "hole outside outline",
			points:    square,
			holes:     [][]math3d.Vec2{vec2s([2]float32{2, 2}, [2]float32{3, 2}, [2]float32{3, 3})},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrInvalidInput,
			wantHole:  -1,
			wantIndex: -1,
		},
		{
			name:      "hole touches outline",
			points:    square,
			holes:     [][]math3d.Vec2{vec2s([2]float32{0, -0.5}, [2]float32{1, -0.5}, [2]float32{1, 0.5}, [2]float32{0, 0.5})},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrInvalidInput,
			wantHole:  -1,
			wantIndex: -1,
		},
		{
			name:   "nested holes",
			points: square,
			holes: [][]math3d.Vec2{
				vec2s([2]float32{-0.8, -0.8}, [2]float32{0.8, -0.8}, [2]float32{0.8, 0.8}, [2]float32{-0.8, 0.8}),
				vec2s([2]float32{-0.3, -0.3}, [2]float32{0.3, -0.3}, [2]float32{0.3, 0.3}, [2]float32{-0.3, 0.3}),
			},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrInvalidInput,
			wantHole:  -1,
			wantIndex: -1,
		},
		{
			name:      "total points exceed limit",
			points:    circle(0, 0, 10, 1500),
			holes:     [][]math3d.Vec2{circle(0, 0, 3, 600)},
			mode:      csg.PolygonDepth,
			wantErr:   csg.ErrComplexityLimit,
			wantHole:  -1,
			wantIndex: -1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := csg.ValidatePolygonHoles(tc.points, tc.holes, tc.mode)
			_, buildErr := csg.Polygon{Points: tc.points, Holes: tc.holes, Mode: tc.mode, Depth: 1}.Build()
			if tc.wantErr == nil {
				if err != nil || buildErr != nil {
					t.Fatalf("ValidatePolygonHoles = %v, Build = %v, want both nil", err, buildErr)
				}
				return
			}
			if err == nil || buildErr == nil {
				t.Fatalf("ValidatePolygonHoles = %v, Build = %v, want both to fail", err, buildErr)
			}
			if err.Error() != buildErr.Error() {
				t.Errorf("ValidatePolygonHoles = %q, Build = %q, want same error", err, buildErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("ValidatePolygonHoles = %v, want %v", err, tc.wantErr)
			}
			var pe *csg.PolygonPointError
			gotPoint := errors.As(err, &pe)
			switch {
			case tc.wantIndex >= 0 && (!gotPoint || pe.Hole != tc.wantHole || pe.Index != tc.wantIndex):
				t.Errorf("ValidatePolygonHoles = %v, want *PolygonPointError{Hole:%d, Index:%d}", err, tc.wantHole, tc.wantIndex)
			case tc.wantIndex < 0 && gotPoint:
				t.Errorf("ValidatePolygonHoles = %v (Hole:%d Index:%d), want non-point error", err, pe.Hole, pe.Index)
			}
		})
	}
}
