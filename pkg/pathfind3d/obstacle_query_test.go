package pathfind3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"slices"
	"testing"
)

func TestObstacleTilesReturnsStableAffectedCopy(t *testing.T) {
	tm := BuildTiledNavMesh([][]math3d.Vec3{{{X: 0, Z: 0}, {X: 40, Z: 0}, {X: 40, Z: 40}, {X: 0, Z: 40}}}, math3d.DegToRad(45), 10)
	id, ok := tm.AddObstacle(NavBoxObstacle(math3d.Vec3{X: 15, Y: -1, Z: 5}, math3d.Vec3{X: 25, Y: 3, Z: 15}))
	if !ok {
		t.Fatal("add")
	}
	got := tm.ObstacleTiles(id)
	want := []world3d.ChunkCoord{{X: 1, Z: 0}, {X: 1, Z: 1}, {X: 2, Z: 0}, {X: 2, Z: 1}}
	if !slices.Equal(got, want) {
		t.Fatalf("tiles=%v want=%v", got, want)
	}
	got[0] = world3d.ChunkCoord{}
	if again := tm.ObstacleTiles(id); !slices.Equal(again, want) {
		t.Fatalf("mutated=%v", again)
	}
}
