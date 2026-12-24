package pathfind3d

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestTiledNavAgentReplansWhenWatchedTileChanges(t *testing.T) {
	tm := NewTiledNavMesh(TiledNavMeshConfig{TileSize: 16})
	tile := tm.BakeTile(world3d.ChunkCoord{X: 0, Z: 0}, []NavPolygonInput{{Vertices: []math3d.Vec3{{X: 0, Z: 0}, {X: 16, Z: 0}, {X: 16, Z: 8}, {X: 0, Z: 8}}}})
	if !tm.SetTile(world3d.ChunkCoord{}, tile) {
		t.Fatal("SetTile failed")
	}
	a := NewTiledNavAgent(tm, math3d.Vec3{X: 2, Z: 4}, TiledNavAgentConfig{MaxSpeed: 4})
	a.SetTarget(math3d.Vec3{X: 14, Z: 4})
	if a.State() != TiledNavAgentMoving || len(a.Corridor()) == 0 {
		t.Fatalf("agent did not find corridor: state %v", a.State())
	}
	before := a.ReplanCount()
	if !tm.RemoveTile(world3d.ChunkCoord{}) {
		t.Fatal("RemoveTile failed")
	}
	if !a.NeedsReplan() {
		t.Fatal("tile change did not invalidate agent")
	}
	a.Step(time.Second / 60)
	if a.ReplanCount() <= before || a.State() != TiledNavAgentUnreachable {
		t.Fatalf("after unload: replans=%d state=%v", a.ReplanCount(), a.State())
	}
}

func TestTiledNavAgentRecoversWhenTileStreamsBack(t *testing.T) {
	tm := NewTiledNavMesh(TiledNavMeshConfig{TileSize: 16})
	quad := []NavPolygonInput{{Vertices: []math3d.Vec3{{X: 0, Z: 0}, {X: 16, Z: 0}, {X: 16, Z: 8}, {X: 0, Z: 8}}}}
	if !tm.SetTile(world3d.ChunkCoord{}, tm.BakeTile(world3d.ChunkCoord{}, quad)) {
		t.Fatal("SetTile failed")
	}
	a := NewTiledNavAgent(tm, math3d.Vec3{X: 2, Z: 4}, TiledNavAgentConfig{MaxSpeed: 4})
	defer a.Close()
	a.SetTarget(math3d.Vec3{X: 14, Z: 4})
	if !tm.RemoveTile(world3d.ChunkCoord{}) {
		t.Fatal("RemoveTile failed")
	}
	a.Step(time.Second / 60)
	if a.State() != TiledNavAgentUnreachable {
		t.Fatalf("after unload state = %v, want unreachable", a.State())
	}
	stuck := a.ReplanCount()
	a.Step(time.Second / 60)
	if a.ReplanCount() != stuck {
		t.Fatalf("unchanged mesh replanned again: %d, want %d", a.ReplanCount(), stuck)
	}
	if !tm.SetTile(world3d.ChunkCoord{}, tm.BakeTile(world3d.ChunkCoord{}, quad)) {
		t.Fatal("SetTile after unload failed")
	}
	a.Step(time.Second / 60)
	if a.State() != TiledNavAgentMoving || len(a.Corridor()) == 0 {
		t.Fatalf("reloaded tile did not restore a corridor: state=%v", a.State())
	}
}

func TestTiledNavAgentArrivesDeterministically(t *testing.T) {
	run := func() []math3d.Vec3 {
		tm := NewTiledNavMesh(TiledNavMeshConfig{TileSize: 16})
		quad := []NavPolygonInput{{Vertices: []math3d.Vec3{{X: 0, Z: 0}, {X: 16, Z: 0}, {X: 16, Z: 8}, {X: 0, Z: 8}}}}
		if !tm.SetTile(world3d.ChunkCoord{}, tm.BakeTile(world3d.ChunkCoord{}, quad)) {
			t.Fatal("SetTile failed")
		}
		a := NewTiledNavAgent(tm, math3d.Vec3{X: 2, Z: 4}, TiledNavAgentConfig{MaxSpeed: 4})
		defer a.Close()
		a.SetTarget(math3d.Vec3{X: 14, Z: 4})
		var trace []math3d.Vec3
		for range 600 {
			a.Step(time.Second / 60)
			trace = append(trace, a.Pos())
			if a.State() == TiledNavAgentArrived {
				break
			}
		}
		if a.State() != TiledNavAgentArrived {
			t.Fatalf("agent did not arrive: state=%v pos=%v", a.State(), a.Pos())
		}
		return trace
	}
	first, second := run(), run()
	if len(first) != len(second) {
		t.Fatalf("replay length %d, want %d", len(second), len(first))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("step %d: replay %v, want %v", i, second[i], first[i])
		}
	}
	if got := first[len(first)-1]; !(got.Dist(math3d.Vec3{X: 14, Z: 4}) <= 0.1) {
		t.Fatalf("final position %v, want target", got)
	}
}

func TestTiledNavAgentCloseAndSetMeshLifecycle(t *testing.T) {
	tm := NewTiledNavMesh(TiledNavMeshConfig{TileSize: 16})
	tile := tm.BakeTile(world3d.ChunkCoord{}, []NavPolygonInput{{Vertices: []math3d.Vec3{{X: 0, Z: 0}, {X: 16, Z: 0}, {X: 16, Z: 8}, {X: 0, Z: 8}}}})
	if !tm.SetTile(world3d.ChunkCoord{}, tile) {
		t.Fatal("SetTile failed")
	}
	a := NewTiledNavAgent(tm, math3d.Vec3{X: 2, Z: 4}, TiledNavAgentConfig{MaxSpeed: -1, StoppingDistance: -1})
	a.SetTarget(math3d.Vec3{X: 14, Z: 4})
	if a.State() != TiledNavAgentMoving || len(a.Path()) == 0 {
		t.Fatalf("agent did not start: state=%v path=%v", a.State(), a.Path())
	}
	a.Close()
	before := a.ReplanCount()
	if !tm.RemoveTile(world3d.ChunkCoord{}) {
		t.Fatal("RemoveTile failed")
	}
	a.Step(time.Second / 60)
	if a.NeedsReplan() || a.ReplanCount() != before {
		t.Fatalf("closed agent reacted to tile change: needs=%v replans=%d want %d", a.NeedsReplan(), a.ReplanCount(), before)
	}
	a.SetMesh(nil)
	if a.State() != TiledNavAgentMoving || !a.NeedsReplan() {
		t.Fatalf("SetMesh(nil) did not invalidate target: state=%v needs=%v", a.State(), a.NeedsReplan())
	}
	a.Step(time.Second / 60)
	if a.State() != TiledNavAgentUnreachable {
		t.Fatalf("nil mesh state = %v, want unreachable", a.State())
	}
}

func BenchmarkTiledNavAgentStep(b *testing.B) {
	tm := NewTiledNavMesh(TiledNavMeshConfig{TileSize: 16})
	tile := tm.BakeTile(world3d.ChunkCoord{}, []NavPolygonInput{{Vertices: []math3d.Vec3{{X: 0, Z: 0}, {X: 16, Z: 0}, {X: 16, Z: 8}, {X: 0, Z: 8}}}})
	if !tm.SetTile(world3d.ChunkCoord{}, tile) {
		b.Fatal("SetTile failed")
	}
	agents := make([]*TiledNavAgent, 1000)
	for i := range agents {
		agents[i] = NewTiledNavAgent(tm, math3d.Vec3{X: 2, Z: 4}, TiledNavAgentConfig{MaxSpeed: 4})
		agents[i].SetTarget(math3d.Vec3{X: 14, Z: 4})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, agent := range agents {
			agent.Step(time.Millisecond * 16)
		}
	}
}
