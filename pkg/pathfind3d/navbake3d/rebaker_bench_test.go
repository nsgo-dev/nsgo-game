package navbake3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// The benchmark levels hold this many unrelated triangles or solid triangles, matching the
// million-triangle level the issue measures; solids take 12 triangles to a box.
const (
	unrelatedTriangleCount = 1_000_000
	unrelatedSolidCount    = unrelatedTriangleCount / 12
)

// benchmarkTileFloor adds the 32 m floor the benchmark tile bakes.
func benchmarkTileFloor(g *navbake3d.Geometry) {
	g.AddMesh([]math3d.Vec3{
		{}, {Z: 32}, {X: 32, Z: 32},
		{}, {X: 32, Z: 32}, {X: 32},
	}, nil, math3d.Mat4Identity(), 1)
}

// benchmarkUnrelatedTriangles adds n triangles at x and z of 100 and beyond, apart from the
// benchmark tile, so only the tile's own geometry is in its padded bounds.
func benchmarkUnrelatedTriangles(g *navbake3d.Geometry, n int) {
	positions := make([]math3d.Vec3, 0, 3*n)
	for i := range n {
		x := 100 + float32(i%1000)*0.9
		z := 100 + float32(i/1000)*0.9
		positions = append(positions,
			math3d.Vec3{X: x, Y: 50, Z: z},
			math3d.Vec3{X: x, Y: 50, Z: z + 0.5},
			math3d.Vec3{X: x + 0.5, Y: 50, Z: z},
		)
	}
	g.AddMesh(positions, nil, math3d.Mat4Identity(), 1)
}

// benchmarkUnrelatedSolids adds n solid boxes at x and z of 100 and beyond, apart from the
// benchmark tile, so only their selection cost is in play, not their rasterization.
func benchmarkUnrelatedSolids(g *navbake3d.Geometry, b *testing.B, n int) {
	b.Helper()
	for i := range n {
		x := 100 + float32(i%500)
		z := 100 + float32(i/500)
		world := math3d.TRS(math3d.Vec3{X: x, Y: 0.5, Z: z}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1})
		if _, err := g.AddPrimitive(sceneformat.MeshBox, world, 1); err != nil {
			b.Fatalf("AddPrimitive: %v", err)
		}
	}
}

// BenchmarkBakeTileIndexed bakes the same 32 m tile alone and in levels with a million unrelated triangles or solid colliders, added both before and after the tile, so the gate fails a BakeTile that sizes its candidate tables or walks the solids by the level's triangle count. A tile whose own triangles were appended after a large level is the rebake case: MarkDirty and Replace add the changed object's geometry last.
func BenchmarkBakeTileIndexed(b *testing.B) {
	cases := []struct {
		name  string
		build func(*navbake3d.Geometry, *testing.B)
	}{
		{"alone", func(g *navbake3d.Geometry, _ *testing.B) {
			benchmarkTileFloor(g)
		}},
		{"million-after-tile", func(g *navbake3d.Geometry, _ *testing.B) {
			benchmarkTileFloor(g)
			benchmarkUnrelatedTriangles(g, unrelatedTriangleCount)
		}},
		{"million-before-tile", func(g *navbake3d.Geometry, _ *testing.B) {
			benchmarkUnrelatedTriangles(g, unrelatedTriangleCount)
			benchmarkTileFloor(g)
		}},
		{"solids-after-tile", func(g *navbake3d.Geometry, b *testing.B) {
			benchmarkTileFloor(g)
			benchmarkUnrelatedSolids(g, b, unrelatedSolidCount)
		}},
		{"solids-before-tile", func(g *navbake3d.Geometry, b *testing.B) {
			benchmarkUnrelatedSolids(g, b, unrelatedSolidCount)
			benchmarkTileFloor(g)
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var g navbake3d.Geometry
			tc.build(&g, b)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := navbake3d.BakeTile(&g, rebakeSettings, rebakeAgent, world3d.ChunkCoord{}, 32, math3d.Vec3{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
