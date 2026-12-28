package navbake3d_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestPass3NavBakeDeterminismAcrossWorkspaceReuse(t *testing.T) {
	var g navbake3d.Geometry
	g.AddMesh([]math3d.Vec3{
		{}, {Z: 24}, {X: 24, Z: 24},
		{}, {X: 24, Z: 24}, {X: 24},
	}, nil, math3d.Mat4Identity(), 1)
	for r := range 3 {
		for c := range 3 {
			world := math3d.TRS(math3d.Vec3{X: 4 + float32(c)*6, Y: 1, Z: 4 + float32(r)*6}, math3d.QuatIdentity(), math3d.Vec3{X: 1.8, Y: 2, Z: 1.8})
			if _, err := g.AddPrimitive(sceneformat.MeshBox, world, 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	settings := navbake3d.Settings{CellSize: 0.3, CellHeight: 0.2}
	agent := navbake3d.AgentType{Name: "humanoid", Radius: 0.6, Height: 2.0}

	m1, err := navbake3d.BakeMesh(&g, settings, agent)
	if err != nil {
		t.Fatalf("BakeMesh 1: %v", err)
	}
	m2, err := navbake3d.BakeMesh(&g, settings, agent)
	if err != nil {
		t.Fatalf("BakeMesh 2: %v", err)
	}
	if !slices.Equal(m1.Vertices, m2.Vertices) {
		t.Fatalf("BakeMesh vertices differed across pooled workspace reuse")
	}
	if len(m1.Polygons) != len(m2.Polygons) || len(m1.Polygons) == 0 {
		t.Fatalf("BakeMesh polygons len=%d vs %d", len(m1.Polygons), len(m2.Polygons))
	}
	for i := range m1.Polygons {
		if !slices.Equal(m1.Polygons[i].Vertices, m2.Polygons[i].Vertices) ||
			!slices.Equal(m1.Polygons[i].Triangles, m2.Polygons[i].Triangles) ||
			!slices.Equal(m1.Polygons[i].Detail, m2.Polygons[i].Detail) {
			t.Fatalf("BakeMesh polygon %d differed across pooled workspace reuse", i)
		}
	}
}
