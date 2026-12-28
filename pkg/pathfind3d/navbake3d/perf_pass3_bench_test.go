package navbake3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func buildBenchNavLevel(b *testing.B) *navbake3d.Geometry {
	b.Helper()
	var g navbake3d.Geometry
	// 32x32m floor with obstacles and ramps to exercise heightfield, compact, erode, contours, polyMesh, and detailBuilder.
	g.AddMesh([]math3d.Vec3{
		{}, {Z: 32}, {X: 32, Z: 32},
		{}, {X: 32, Z: 32}, {X: 32},
	}, nil, math3d.Mat4Identity(), 1)
	for r := range 4 {
		for c := range 4 {
			x := 4 + float32(c)*7
			z := 4 + float32(r)*7
			world := math3d.TRS(math3d.Vec3{X: x, Y: 1, Z: z}, math3d.QuatIdentity(), math3d.Vec3{X: 2.2, Y: 2.0, Z: 2.2})
			if _, err := g.AddPrimitive(sceneformat.MeshBox, world, 1); err != nil {
				b.Fatal(err)
			}
		}
	}
	return &g
}

func BenchmarkBakeFullLevel(b *testing.B) {
	g := buildBenchNavLevel(b)
	settings := navbake3d.Settings{
		CellSize:   0.3,
		CellHeight: 0.2,
	}
	agent := navbake3d.AgentType{
		Name:   "humanoid",
		Radius: 0.6,
		Height: 2.0,
	}
	b.ReportAllocs()
	for b.Loop() {
		m, err := navbake3d.BakeMesh(g, settings, agent)
		if err != nil {
			b.Fatal(err)
		}
		if len(m.Polygons) == 0 {
			b.Fatal("expected polygons")
		}
	}
}
