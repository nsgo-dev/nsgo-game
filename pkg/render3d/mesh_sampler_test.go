package render3d_test

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestRender3DMeshSurfaceSamplerAndColoredMesh(t *testing.T) {
	// 1:9 area ratio mesh with linear vertex colors via ColoredMesh.
	cm := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0}, // area 0.5
			{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 3}, {X: 13, Y: 0, Z: 0}, // area 4.5
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1},
			{Y: 1}, {Y: 1}, {Y: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0},
			{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0},
		},
		Colors: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1}, {X: 1, Y: 0, Z: 0, W: 1}, {X: 1, Y: 0, Z: 0, W: 1},
			{X: 0, Y: 0, Z: 1, W: 1}, {X: 0, Y: 0, Z: 1, W: 1}, {X: 0, Y: 0, Z: 1, W: 1},
		},
	}

	s, err := render3d.NewColoredMeshSurfaceSampler(cm, render3d.MeshSurfaceSamplerOptions{})
	if err != nil {
		t.Fatalf("NewColoredMeshSurfaceSampler: %v", err)
	}

	const n = 10000
	rng := rand.New(rand.NewPCG(1234, 5678))
	blueCount := 0
	for i := range n {
		smp, ok := s.Sample(rng)
		if !ok {
			t.Fatalf("sample %d returned ok=false", i)
		}
		if smp.TriangleIndex == 1 {
			blueCount++
			if !(math.Abs(float64(smp.Color.Z-1)) <= 1e-5) || !(math.Abs(float64(smp.Color.X)) <= 1e-5) {
				t.Fatalf("tri 1 color = %v, want blue (0,0,1,1)", smp.Color)
			}
		} else {
			if !(math.Abs(float64(smp.Color.X-1)) <= 1e-5) || !(math.Abs(float64(smp.Color.Z)) <= 1e-5) {
				t.Fatalf("tri 0 color = %v, want red (1,0,0,1)", smp.Color)
			}
		}
	}
	frac := float64(blueCount) / n
	if !(frac >= 0.87) || !(frac <= 0.93) {
		t.Fatalf("9x triangle fraction = %.3f, want ~0.90", frac)
	}

	// ColoredMesh without Colors defaults to opaque white.
	cmNoColor := cm
	cmNoColor.Colors = nil
	sWhite, err := render3d.NewColoredMeshSurfaceSampler(cmNoColor, render3d.MeshSurfaceSamplerOptions{})
	if err != nil {
		t.Fatalf("NewColoredMeshSurfaceSampler without colors: %v", err)
	}
	smp, ok := sWhite.SampleWith(0.5, 0.25, 0.5)
	if !ok || smp.Color != (math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}) {
		t.Fatalf("default color = %v (ok=%v), want white (1,1,1,1)", smp.Color, ok)
	}

	// Invalid ColoredMesh color length rejected cleanly.
	cmBad := cm
	cmBad.Colors = cm.Colors[:2]
	if _, err := render3d.NewColoredMeshSurfaceSampler(cmBad, render3d.MeshSurfaceSamplerOptions{}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("bad ColoredMesh err = %v, want wrapping ErrInvalidMesh", err)
	}

	// render3d.NewMeshSurfaceSampler and NewMeshSurfaceSamplerWithOptions alias parity.
	m := render3d.Mesh{
		Positions: cm.Positions,
		Normals:   cm.Normals,
		UVs:       cm.UVs,
	}
	ms, err := render3d.NewMeshSurfaceSampler(m)
	if err != nil {
		t.Fatalf("render3d.NewMeshSurfaceSampler: %v", err)
	}
	if ms.TriangleCount() != 2 {
		t.Fatalf("TriangleCount = %d, want 2", ms.TriangleCount())
	}
	ws, err := render3d.NewMeshSurfaceSamplerWithOptions(m, render3d.MeshSurfaceSamplerOptions{
		Weights: []float32{1, 1, 1, 0, 0, 0},
	})
	if err != nil {
		t.Fatalf("render3d.NewMeshSurfaceSamplerWithOptions: %v", err)
	}
	for _, sample := range ws.SampleN(7, 100) {
		if sample.TriangleIndex != 0 {
			t.Fatalf("0-weighted tri 1 was sampled: %+v", sample)
		}
	}
}
