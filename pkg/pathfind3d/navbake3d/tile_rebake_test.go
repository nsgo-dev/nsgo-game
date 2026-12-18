package navbake3d_test

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// rebakeSettings and rebakeAgent bake the rebake tests' 32 m tiles at a coarse resolution.
var (
	rebakeSettings = navbake3d.Settings{CellSize: 0.5, CellHeight: 0.2}
	rebakeAgent    = navbake3d.AgentType{Name: "hero", Radius: 0.5, Height: 2, MaxClimb: 0.5, MaxSlope: 45}
)

// rebakeFloor adds a 64 by 64 m floor whose top is at y 0 and returns its source.
func rebakeFloor(g *navbake3d.Geometry) navbake3d.SourceID {
	return g.AddMesh([]math3d.Vec3{
		{}, {Z: 64}, {X: 64, Z: 64},
		{}, {X: 64, Z: 64}, {X: 64},
	}, nil, math3d.Mat4Identity(), 1)
}

// rebakePillar adds a 2 m box standing on the floor at (x, z) and returns its source.
func rebakePillar(t *testing.T, g *navbake3d.Geometry, x, z float32) navbake3d.SourceID {
	t.Helper()
	id, err := g.AddPrimitive(sceneformat.MeshBox, math3d.TRS(v3(x, 1, z), math3d.QuatIdentity(), v3(2, 2, 2)), 1)
	if err != nil {
		t.Fatalf("AddPrimitive: %v", err)
	}
	return id
}

func TestRemoveSourceRebakesLikeGeometryBuiltWithoutIt(t *testing.T) {
	var with, without navbake3d.Geometry
	rebakeFloor(&with)
	pillar := rebakePillar(t, &with, 8, 8)
	rebakeFloor(&without)

	coords, err := with.TilesAffected(pillar, rebakeSettings, rebakeAgent, 32, math3d.Vec3{})
	if err != nil {
		t.Fatalf("TilesAffected: %v", err)
	}
	if len(coords) == 0 {
		t.Fatal("the pillar affects no tile")
	}
	want := make([]*pathfind3d.NavTile, len(coords))
	for i, coord := range coords {
		want[i], err = navbake3d.BakeTile(&without, rebakeSettings, rebakeAgent, coord, 32, math3d.Vec3{})
		if err != nil {
			t.Fatalf("BakeTile %v without the pillar: %v", coord, err)
		}
	}
	if !with.Remove(pillar) {
		t.Fatal("Remove did not find the pillar's source")
	}
	if with.TriangleCount() != without.TriangleCount() {
		t.Fatalf("removing the pillar left %d triangles, want %d", with.TriangleCount(), without.TriangleCount())
	}
	for i, coord := range coords {
		got, err := navbake3d.BakeTile(&with, rebakeSettings, rebakeAgent, coord, 32, math3d.Vec3{})
		if err != nil {
			t.Fatalf("BakeTile %v after Remove: %v", coord, err)
		}
		if !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("tile %v after removing the pillar differs from the same geometry built without it", coord)
		}
	}
	if after, err := with.TilesAffected(pillar, rebakeSettings, rebakeAgent, 32, math3d.Vec3{}); err != nil || len(after) != 0 {
		t.Fatalf("a removed source still affects %v (err %v)", after, err)
	}
}

func TestReplaceSourceRebakesLikeGeometryBuiltWithTheReplacement(t *testing.T) {
	var with, want navbake3d.Geometry
	rebakeFloor(&with)
	old := rebakePillar(t, &with, 8, 8)
	rebakeFloor(&want)
	rebakePillar(t, &want, 40, 8)

	oldCoords, err := with.TilesAffected(old, rebakeSettings, rebakeAgent, 32, math3d.Vec3{})
	if err != nil {
		t.Fatalf("TilesAffected(old): %v", err)
	}
	newID := with.Replace(old, func(g *navbake3d.Geometry) {
		rebakePillar(t, g, 40, 8)
	})
	if newID == 0 {
		t.Fatal("Replace returned no source")
	}
	newCoords, err := with.TilesAffected(newID, rebakeSettings, rebakeAgent, 32, math3d.Vec3{})
	if err != nil {
		t.Fatalf("TilesAffected(new): %v", err)
	}
	if !slices.Equal(oldCoords, []world3d.ChunkCoord{{X: 0, Z: 0}}) {
		t.Fatalf("the old pillar affects %v", oldCoords)
	}
	if !slices.Equal(newCoords, []world3d.ChunkCoord{{X: 1, Z: 0}}) {
		t.Fatalf("the new pillar affects %v", newCoords)
	}
	all := append(slices.Clone(oldCoords), newCoords...)
	for _, coord := range all {
		got, err := navbake3d.BakeTile(&with, rebakeSettings, rebakeAgent, coord, 32, math3d.Vec3{})
		if err != nil {
			t.Fatalf("BakeTile %v after Replace: %v", coord, err)
		}
		wantTile, err := navbake3d.BakeTile(&want, rebakeSettings, rebakeAgent, coord, 32, math3d.Vec3{})
		if err != nil {
			t.Fatalf("BakeTile %v of the expected geometry: %v", coord, err)
		}
		if !reflect.DeepEqual(got, wantTile) {
			t.Fatalf("tile %v after Replace differs from the same geometry built with the replacement", coord)
		}
	}
}

func TestTilesAffectedCoversTheBakeBorder(t *testing.T) {
	var g navbake3d.Geometry
	id := g.AddMesh([]math3d.Vec3{
		{X: 32, Z: 3}, {X: 33, Z: 3}, {X: 32, Z: 4},
	}, nil, math3d.Mat4Identity(), 1)
	coords, err := g.TilesAffected(id, rebakeSettings, rebakeAgent, 32, math3d.Vec3{})
	if err != nil {
		t.Fatalf("TilesAffected: %v", err)
	}
	// The triangle starts just past tile 0's right edge, but the agent's erosion border
	// reaches both tiles, as BakeTile itself does.
	want := []world3d.ChunkCoord{{X: 0, Z: 0}, {X: 1, Z: 0}}
	if !slices.Equal(coords, want) {
		t.Fatalf("affected tiles = %v, want %v", coords, want)
	}
	for i := range 5 {
		again, err := g.TilesAffected(id, rebakeSettings, rebakeAgent, 32, math3d.Vec3{})
		if err != nil || !slices.Equal(again, want) {
			t.Fatalf("run %d affected tiles = %v (err %v), want %v", i, again, err, want)
		}
	}
	if got, err := g.TilesAffected(0, rebakeSettings, rebakeAgent, 32, math3d.Vec3{}); err != nil || len(got) != 0 {
		t.Fatalf("the zero source affects %v (err %v)", got, err)
	}
}

func TestRemoveSourceDropsItsOffMeshLinks(t *testing.T) {
	var g navbake3d.Geometry
	rebakeFloor(&g)
	var link navbake3d.OffMeshLink
	link.Start = navbake3d.Point{1, 0, 0}
	link.End = navbake3d.Point{5, 0, 0}
	withLink := g.AddOffMeshLink(link)
	if n := len(g.OffMeshLinks()); n != 1 {
		t.Fatalf("geometry holds %d links, want the added one", n)
	}
	if !g.Remove(withLink) {
		t.Fatal("Remove did not find the link's source")
	}
	if n := len(g.OffMeshLinks()); n != 0 {
		t.Fatalf("removing the source left %d links", n)
	}
}

func TestNavTileRebakerInstallsTilesInMarkOrder(t *testing.T) {
	for _, workers := range []int{0, 4} {
		t.Run(map[int]string{0: "sync", 4: "workers"}[workers], func(t *testing.T) {
			tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 32})
			coords := []world3d.ChunkCoord{{X: 1, Z: 0}, {X: 0, Z: 1}, {X: 1, Z: 1}}
			for _, coord := range coords {
				tm.SetTile(coord, pathfind3d.BakeNavTile(coord, 32, math3d.Vec3{}, nil, math.Pi/4))
			}
			var g navbake3d.Geometry
			g.AddMesh([]math3d.Vec3{
				{}, {Z: 64}, {X: 64, Z: 64},
				{}, {X: 64, Z: 64}, {X: 64},
			}, nil, math3d.Mat4Identity(), 1)
			var changes []world3d.ChunkCoord
			tm.AddTileListener(func(c pathfind3d.NavTileChange) {
				changes = append(changes, c.Coord)
			})
			r, err := navbake3d.NewNavTileRebaker(navbake3d.NavTileRebakerConfig{
				Mesh:     tm,
				Geometry: &g,
				Settings: rebakeSettings,
				Agent:    rebakeAgent,
				TileSize: 32,
				Workers:  workers,
				OnError: func(coord world3d.ChunkCoord, err error) {
					t.Errorf("rebaking %v: %v", coord, err)
				},
			})
			if err != nil {
				t.Fatalf("NewNavTileRebaker: %v", err)
			}
			defer r.Close()
			r.MarkDirty(coords...)
			deadline := time.Now().Add(5 * time.Second)
			for r.Pending() > 0 {
				if time.Now().After(deadline) {
					t.Fatalf("rebaker left %d tiles pending", r.Pending())
				}
				r.Update()
				time.Sleep(time.Millisecond)
			}
			if !slices.Equal(changes, coords) {
				t.Fatalf("installed tiles = %v, want the marked order %v", changes, coords)
			}
			for _, coord := range coords {
				if tm.TilePolygonCount(coord) == 0 {
					t.Fatalf("tile %v holds the pre-installed empty tile, not the rebaked floor", coord)
				}
			}
		})
	}
}

func TestNavTileRebakerReportsTileErrors(t *testing.T) {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 32})
	var g navbake3d.Geometry
	g.AddTriangle(math3d.Vec3{}, math3d.Vec3{X: 4}, math3d.Vec3{Z: 4}, 1)
	var gotErr error
	r, err := navbake3d.NewNavTileRebaker(navbake3d.NavTileRebakerConfig{
		Mesh:     tm,
		Geometry: &g,
		Settings: rebakeSettings,
		Agent:    rebakeAgent,
		TileSize: 1e38,
		OnError: func(coord world3d.ChunkCoord, err error) {
			gotErr = err
		},
	})
	if err != nil {
		t.Fatalf("NewNavTileRebaker: %v", err)
	}
	defer r.Close()
	// A tile coordinate beyond the float32 range cannot be planned.
	r.MarkDirty(world3d.ChunkCoord{X: math.MaxInt32, Z: 0})
	r.Update()
	if r.Pending() != 0 {
		t.Fatalf("a failed tile stayed pending")
	}
	if gotErr == nil {
		t.Fatal("an unplannable tile reported no error")
	}
}
