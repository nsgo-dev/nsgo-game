package pathfind3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestTiledNavMeshInspectAccessors(t *testing.T) {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 10, MaxSlopeRad: -1})

	// Tile (0,0): two stacked floors at Y=0 and Y=4.
	c0 := world3d.ChunkCoord{X: 0, Z: 0}
	tm.BakeTile(c0, []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}}},
		{Vertices: []math3d.Vec3{{X: 0, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}}},
	})
	// Tile (1,0): ground floor adjacent to tile (0,0) at X=10.
	c1 := world3d.ChunkCoord{X: 1, Z: 0}
	tm.BakeTile(c1, []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 10, Y: 0, Z: 0}, {X: 20, Y: 0, Z: 0}, {X: 20, Y: 0, Z: 10}, {X: 10, Y: 0, Z: 10}}},
	})

	coords := tm.AppendTileCoords(nil)
	if len(coords) != 2 || coords[0] != c0 || coords[1] != c1 {
		t.Fatalf("AppendTileCoords = %v, want [%v %v]", coords, c0, c1)
	}

	refs0 := tm.TilePolygonRefs(c0)
	if len(refs0) != 2 {
		t.Fatalf("len(TilePolygonRefs(c0)) = %d, want 2", len(refs0))
	}

	var groundRef, upperRef pathfind3d.NavPolyRef
	for _, r := range refs0 {
		center, ok := tm.PolygonCenter(r)
		if !ok {
			t.Fatalf("PolygonCenter(%v) failed", r)
		}
		if center.Y < 1 {
			groundRef = r
		} else {
			upperRef = r
		}
		n, ok := tm.PolygonNormal(r)
		if !ok || !(n.Y >= 0.99) {
			t.Fatalf("PolygonNormal(%v) = (%v, %v), want +Y", r, n, ok)
		}
		b, ok := tm.PolygonBounds(r)
		if !ok || !(b.Max.X >= 9.9) {
			t.Fatalf("PolygonBounds(%v) = (%v, %v)", r, b, ok)
		}
		if !tm.PolygonContainsXZ(r, 5, 5) || tm.PolygonContainsXZ(r, 15, 5) {
			t.Fatalf("PolygonContainsXZ unexpected result for %v", r)
		}
		h, ok := tm.PolygonHeightAt(r, 5, 5)
		if !ok || (!(center.Y >= 1) && h != 0) || (!(center.Y <= 1) && h != 4) {
			t.Fatalf("PolygonHeightAt(%v) = (%v, %v)", r, h, ok)
		}
	}

	// Ground polygon links across tile border to (1,0); upper polygon has no links.
	linksGround := tm.AppendLinks(nil, groundRef)
	if len(linksGround) != 1 || linksGround[0].OffMesh || linksGround[0].Neighbor.Tile != c1 {
		t.Fatalf("AppendLinks(ground) = %+v, want 1 shared-edge link to tile %v", linksGround, c1)
	}
	if linksUpper := tm.AppendLinks(nil, upperRef); len(linksUpper) != 0 {
		t.Fatalf("AppendLinks(upper) = %+v, want empty", linksUpper)
	}

	// Stale reference after tile rebuild returns false/empty cleanly.
	tm.RebuildTile(c0)
	if _, ok := tm.PolygonCenter(groundRef); ok {
		t.Fatalf("stale ref should fail PolygonCenter")
	}
	if tm.PolygonContainsXZ(groundRef, 5, 5) {
		t.Fatalf("stale ref should fail PolygonContainsXZ")
	}
	if len(tm.AppendLinks(nil, groundRef)) != 0 {
		t.Fatalf("stale ref should yield no links")
	}

	// Zero-allocation reuse check.
	freshRefs := tm.TilePolygonRefs(c0)
	var coordBuf []world3d.ChunkCoord
	var refBuf []pathfind3d.NavPolyRef
	var linkBuf []pathfind3d.TiledNavLink
	coordBuf = tm.AppendTileCoords(coordBuf[:0])
	refBuf = tm.AppendTilePolygonRefs(refBuf[:0], c0)
	linkBuf = tm.AppendLinks(linkBuf[:0], freshRefs[0])
	allocs := testing.AllocsPerRun(20, func() {
		coordBuf = tm.AppendTileCoords(coordBuf[:0])
		refBuf = tm.AppendTilePolygonRefs(refBuf[:0], c0)
		linkBuf = tm.AppendLinks(linkBuf[:0], freshRefs[0])
	})
	if allocs != 0 {
		t.Fatalf("AppendTileCoords/Refs/Links allocs/op = %v, want 0", allocs)
	}

	// Off-mesh link Area and FilterFlags metadata on both NavMesh and TiledNavMesh.
	const areaJump pathfind3d.NavArea = 7
	tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:  math3d.Vec3{X: 5, Y: 4, Z: 5},
		End:    math3d.Vec3{X: 5, Y: 0, Z: 5},
		Radius: 1,
		Area:   areaJump,
		Flags:  uint32(pathfind3d.NavFlagJump),
	})
	upperRefNow, ok := tm.FindPolygon(math3d.Vec3{X: 5, Y: 4, Z: 5})
	if !ok {
		t.Fatalf("FindPolygon(upper) failed")
	}
	foundOff := false
	for _, lnk := range tm.AppendLinks(nil, upperRefNow) {
		if lnk.OffMesh {
			foundOff = true
			if lnk.Area != areaJump || lnk.FilterFlags != pathfind3d.NavFlagJump {
				t.Fatalf("tiled off-mesh meta = (area=%v, flags=%v), want (%v, %v)", lnk.Area, lnk.FilterFlags, areaJump, pathfind3d.NavFlagJump)
			}
		}
	}
	if !foundOff {
		t.Fatalf("expected off-mesh link in AppendLinks")
	}

	nm := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}},
		{{X: 0, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}},
	}, -1)
	nm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:  math3d.Vec3{X: 5, Y: 4, Z: 5},
		End:    math3d.Vec3{X: 5, Y: 0, Z: 5},
		Radius: 1,
		Area:   areaJump,
		Flags:  uint32(pathfind3d.NavFlagJump),
	})
	if _, _, ok := nm.OffMeshLinkMeta(pathfind3d.NavLink{}); ok {
		t.Fatalf("non-offmesh link should return ok=false")
	}
	foundStaticOff := false
	for _, lnk := range nm.Polys[1].Links {
		if lnk.OffMesh {
			foundStaticOff = true
			area, flags, ok := nm.OffMeshLinkMeta(lnk)
			if !ok || area != areaJump || flags != pathfind3d.NavFlagJump {
				t.Fatalf("static OffMeshLinkMeta = (%v, %v, %v), want (%v, %v, true)", area, flags, ok, areaJump, pathfind3d.NavFlagJump)
			}
		}
	}
	if !foundStaticOff {
		t.Fatalf("expected off-mesh link on static NavMesh")
	}
}
