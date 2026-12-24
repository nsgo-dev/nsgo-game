package navbake3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// buildHillyTerrainGeometry generates a continuous undulating 3D terrain mesh where each coarse
// polygon spans many sampled height detail triangles (exercising A* graph reduction >3x).
func buildHillyTerrainGeometry(size int) *navbake3d.Geometry {
	var g navbake3d.Geometry
	heightAt := func(x, z float64) float32 {
		return float32(1.4*math.Sin(x*0.35)*math.Cos(z*0.35) + 0.08*x)
	}
	for iz := range size {
		for ix := range size {
			x0, z0 := float64(ix), float64(iz)
			x1, z1 := x0+1, z0+1
			v00 := math3d.Vec3{X: float32(x0), Y: heightAt(x0, z0), Z: float32(z0)}
			v01 := math3d.Vec3{X: float32(x0), Y: heightAt(x0, z1), Z: float32(z1)}
			v11 := math3d.Vec3{X: float32(x1), Y: heightAt(x1, z1), Z: float32(z1)}
			v10 := math3d.Vec3{X: float32(x1), Y: heightAt(x1, z0), Z: float32(z0)}
			g.AddTriangle(v00, v01, v11, navbake3d.LayerAll)
			g.AddTriangle(v00, v11, v10, navbake3d.LayerAll)
		}
	}
	return &g
}

// bakedDetailHeightAt evaluates the exact height of m's baked detail triangles at (x, z)
// (the reference height that exploding p.Triangles would have produced).
func bakedDetailHeightAt(m *navbake3d.Mesh, x, z float32) (float32, bool) {
	p := math3d.Vec3{X: x, Z: z}
	for pi := range m.Polygons {
		poly := &m.Polygons[pi]
		for _, tri := range poly.Triangles {
			v := m.TriangleVertices(poly, tri)
			a2 := orient(v[0], v[1], v[2])
			if math.Abs(a2) <= 1e-12 {
				continue
			}
			w0 := orient(p, v[1], v[2]) / a2
			w1 := orient(v[0], p, v[2]) / a2
			w2 := 1 - w0 - w1
			if w0 >= -1e-4 && w1 >= -1e-4 && w2 >= -1e-4 {
				return float32(w0*float64(v[0].Y) + w1*float64(v[1].Y) + w2*float64(v[2].Y)), true
			}
		}
	}
	return 0, false
}

func TestCoarsePolyDetailReducesGraphOver3xAndPreservesTerrainElevation(t *testing.T) {
	g := buildHillyTerrainGeometry(16)
	settings := navbake3d.Settings{
		CellSize:               0.4,
		CellHeight:             0.1,
		MaxEdgeLength:          8,
		MaxSimplificationError: 0.4,
		MaxVertsPerPoly:        6,
		DetailSampleDistance:   1.2,
		DetailSampleMaxError:   0.08,
	}
	agent := navbake3d.AgentType{
		Name:     "humanoid",
		Radius:   0.4,
		Height:   2.0,
		MaxSlope: 45,
		MaxClimb: 0.6,
	}

	m, err := navbake3d.BakeMesh(g, settings, agent)
	if err != nil {
		t.Fatalf("BakeMesh: %v", err)
	}
	totalDetailTris := 0
	for i := range m.Polygons {
		totalDetailTris += len(m.Polygons[i].Triangles)
	}

	nm := m.NavMesh()
	if nm.PolygonCount() != len(m.Polygons) {
		t.Fatalf("NavMesh.PolygonCount() = %d, want coarse len(m.Polygons) = %d", nm.PolygonCount(), len(m.Polygons))
	}
	ratio := float64(totalDetailTris) / float64(max(nm.PolygonCount(), 1))
	if !(ratio >= 3.0) {
		t.Fatalf("expected coarse NavPolys to reduce A* node count by >3x on undulating terrain, got %.2fx (%d polys vs %d detail tris)", ratio, nm.PolygonCount(), totalDetailTris)
	}

	// Verify TiledNavMesh also keeps coarse polygon count far below exploded detail triangle count.
	tm := m.TiledNavMesh(8)
	tiledRatio := float64(totalDetailTris) / float64(max(tm.PolygonCount(), 1))
	if !(tiledRatio >= 2.5) {
		t.Fatalf("expected TiledNavMesh coarse polygons to stay well below detail tris, got %.2fx (%d tiled polys vs %d detail tris)", tiledRatio, tm.PolygonCount(), totalDetailTris)
	}

	// Verify exact surface height via HeightAt, GetPolyHeight, and MoveAlongSurface across terrain!
	exactY := func(x, z float32) float32 {
		return float32(1.4*math.Sin(float64(x)*0.35)*math.Cos(float64(z)*0.35) + 0.08*float64(x))
	}
	tol := settings.CellHeight + settings.DetailSampleMaxError + settings.CellSize*0.55
	for _, pt := range [][2]float32{{3, 3}, {8, 8}, {12, 4}, {4, 12}, {11, 11}} {
		want := exactY(pt[0], pt[1])
		bakedY, okBaked := bakedDetailHeightAt(m, pt[0], pt[1])
		if !okBaked {
			t.Fatalf("bakedDetailHeightAt(%v) failed", pt)
		}
		q := math3d.Vec3{X: pt[0], Y: want, Z: pt[1]}

		pi, ok := nm.FindPolygon(q)
		if !ok {
			t.Fatalf("NavMesh.FindPolygon(%v) failed", q)
		}
		hNM, okH := nm.GetPolyHeight(pi, pt[0], pt[1])
		if !okH || !(math.Abs(float64(hNM-bakedY)) <= 1e-2) || !(math.Abs(float64(hNM-want)) <= float64(tol)) {
			t.Fatalf("NavMesh.GetPolyHeight(%v) = (%v, %v), want baked=%v terrain=%v +- %v", pt, hNM, okH, bakedY, want, tol)
		}

		ref, ok := tm.FindPolygon(q)
		if !ok {
			t.Fatalf("TiledNavMesh.FindPolygon(%v) failed", q)
		}
		hTM, okH := tm.GetPolyHeight(ref, pt[0], pt[1])
		if !okH || !(math.Abs(float64(hTM-bakedY)) <= 1e-2) || !(math.Abs(float64(hTM-want)) <= float64(tol)) {
			t.Fatalf("TiledNavMesh.GetPolyHeight(%v) = (%v, %v), want baked=%v terrain=%v +- %v", pt, hTM, okH, bakedY, want, tol)
		}
	}

	// Verify MoveAlongSurface and FindPathWithPostProcess track the exact terrain surface.
	start := math3d.Vec3{X: 2.5, Y: exactY(2.5, 2.5), Z: 2.5}
	goal := math3d.Vec3{X: 13.5, Y: exactY(13.5, 13.5), Z: 13.5}
	moveRes, ok := nm.MoveAlongSurface(start, math3d.Vec3{X: 8, Y: exactY(8, 8), Z: 8})
	if !ok || !(math.Abs(float64(moveRes.Point.Y-exactY(moveRes.Point.X, moveRes.Point.Z))) <= float64(tol)) {
		t.Fatalf("MoveAlongSurface on baked terrain = (%+v, %v), want Y near %v", moveRes, ok, exactY(moveRes.Point.X, moveRes.Point.Z))
	}

	for _, mode := range []pathfind3d.PathPostProcessOptions{
		{},
		{Mode: pathfind3d.PathPostProcessEdgeCentered},
		{Clearance: 0.4, CornerRadius: 0.8, SimplifyEpsilon: 0.05},
	} {
		resNM := nm.FindPathWithPostProcess(start, goal, pathfind3d.DefaultNavFilter(), pathfind.PathOptions{}, mode)
		if !resNM.Found || len(resNM.Path) < 2 {
			t.Fatalf("NavMesh terrain FindPathWithPostProcess(%+v) failed", mode)
		}
		for _, wp := range resNM.Path {
			if by, okB := bakedDetailHeightAt(m, wp.X, wp.Z); okB && !(math.Abs(float64(wp.Y-by)) <= 0.02) {
				t.Fatalf("NavMesh terrain waypoint %v deviates from baked detail Y=%v (mode=%+v)", wp, by, mode)
			}
			if !(math.Abs(float64(wp.Y-exactY(wp.X, wp.Z))) <= float64(tol)) {
				t.Fatalf("NavMesh terrain waypoint %v deviates from terrain Y=%v (mode=%+v)", wp, exactY(wp.X, wp.Z), mode)
			}
		}
		resTM := tm.FindPathWithPostProcess(start, goal, pathfind3d.DefaultNavFilter(), pathfind.PathOptions{}, mode)
		if !resTM.Found || len(resTM.Path) < 2 {
			t.Fatalf("TiledNavMesh terrain FindPathWithPostProcess(%+v) failed", mode)
		}
		for _, wp := range resTM.Path {
			if by, okB := bakedDetailHeightAt(m, wp.X, wp.Z); okB && !(math.Abs(float64(wp.Y-by)) <= 0.02) {
				t.Fatalf("TiledNavMesh terrain waypoint %v deviates from baked detail Y=%v (mode=%+v)", wp, by, mode)
			}
			if !(math.Abs(float64(wp.Y-exactY(wp.X, wp.Z))) <= float64(tol)) {
				t.Fatalf("TiledNavMesh terrain waypoint %v deviates from terrain Y=%v (mode=%+v)", wp, exactY(wp.X, wp.Z), mode)
			}
		}
	}

	// Verify BakeTile also emits coarse polygons with detail meshes (and dynamic obstacle carving works on them).
	tile00, err := navbake3d.BakeTile(g, settings, agent, world3d.ChunkCoord{X: 0, Z: 0}, 8, math3d.Vec3{})
	if err != nil {
		t.Fatalf("BakeTile(0,0): %v", err)
	}
	tile10, err := navbake3d.BakeTile(g, settings, agent, world3d.ChunkCoord{X: 1, Z: 0}, 8, math3d.Vec3{})
	if err != nil {
		t.Fatalf("BakeTile(1,0): %v", err)
	}
	bt := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 8, VerticalTolerance: 2})
	bt.SetTile(world3d.ChunkCoord{X: 0, Z: 0}, tile00)
	bt.SetTile(world3d.ChunkCoord{X: 1, Z: 0}, tile10)
	if _, ok := bt.FindPath(math3d.Vec3{X: 2.5, Y: exactY(2.5, 4), Z: 4}, math3d.Vec3{X: 13.5, Y: exactY(13.5, 4), Z: 4}); !ok {
		t.Fatal("expected cross-tile path across independently BakeTile'd hilly terrain")
	}

	// Carve an obstacle on baked terrain TiledNavMesh and ensure path detours cleanly at terrain elevation.
	obsID, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(
		math3d.Vec3{X: 6.5, Y: -2, Z: 6.5},
		math3d.Vec3{X: 9.5, Y: 5, Z: 9.5},
	))
	if !ok {
		t.Fatal("AddObstacle on baked terrain failed")
	}
	detour, ok := tm.FindPath(start, goal)
	if !ok {
		t.Fatal("expected detour path around obstacle on baked terrain")
	}
	for _, wp := range detour {
		if !(wp.X <= 6.6) && !(wp.X >= 9.4) && !(wp.Z <= 6.6) && !(wp.Z >= 9.4) {
			t.Fatalf("detour entered carved terrain obstacle at %v", wp)
		}
		by, okB := bakedDetailHeightAt(m, wp.X, wp.Z)
		if !okB || !(math.Abs(float64(wp.Y-by)) <= 0.02) {
			t.Fatalf("carved terrain waypoint %v deviates from baked detail Y=%v (ok=%v)", wp, by, okB)
		}
	}
	tm.RemoveObstacle(obsID)
}
