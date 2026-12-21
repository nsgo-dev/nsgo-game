package pathfind3d

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func assertNavVolumeInvariants(t *testing.T, v *NavVolume) {
	t.Helper()
	if len(v.nodes) == 0 {
		t.Fatalf("empty nodes slice")
	}
	reachable := 0
	var walk func(idx int32)
	walk = func(idx int32) {
		reachable++
		n := v.nodes[idx]
		if n.state == navVolMixed {
			if n.firstChild < 0 || int(n.firstChild)+8 > len(v.nodes) {
				t.Fatalf("mixed node %d has invalid firstChild %d (len=%d)", idx, n.firstChild, len(v.nodes))
			}
			firstSt := v.nodes[n.firstChild].state
			allSame := firstSt != navVolMixed
			for c := int32(0); c < 8; c++ {
				if v.nodes[n.firstChild+c].state != firstSt {
					allSame = false
				}
				walk(n.firstChild + c)
			}
			if allSame {
				t.Fatalf("mixed node %d was not collapsed despite all 8 children having state %d", idx, firstSt)
			}
		} else {
			if n.firstChild != -1 {
				t.Fatalf("leaf node %d (state=%d) has dangling firstChild %d", idx, n.state, n.firstChild)
			}
		}
	}
	walk(0)
	if reachable != v.activeNodes {
		t.Fatalf("activeNodes=%d does not match reachable node count %d", v.activeNodes, reachable)
	}
}

func TestNavVolumeUpdateRegionNoLeakAndNodeLimitInvariants(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	boxA := math3d.AABB{Min: math3d.Vec3{X: 2, Y: 2, Z: 2}, Max: math3d.Vec3{X: 5, Y: 5, Z: 5}}
	boxB := math3d.AABB{Min: math3d.Vec3{X: 3, Y: 3, Z: 3}, Max: math3d.Vec3{X: 6, Y: 6, Z: 6}}
	fullDirty := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}}

	vol, err := BuildNavVolumeFromBoxes(NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, []math3d.AABB{boxA})
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}
	assertNavVolumeInvariants(t, vol)
	baseNodes := vol.NodeCount()

	// Repeated UpdateRegionBoxes fully covering a mixed octant must recycle children with zero leak.
	for range 15 {
		if err := vol.UpdateRegionBoxes(fullDirty, []math3d.AABB{boxB}); err != nil {
			t.Fatalf("UpdateRegionBoxes(boxB) failed: %v", err)
		}
		assertNavVolumeInvariants(t, vol)
		if err := vol.UpdateRegionBoxes(fullDirty, []math3d.AABB{boxA}); err != nil {
			t.Fatalf("UpdateRegionBoxes(boxA) failed: %v", err)
		}
		assertNavVolumeInvariants(t, vol)
	}
	if vol.NodeCount() != baseNodes {
		t.Fatalf("node leak across repeated UpdateRegionBoxes: got %d, want %d", vol.NodeCount(), baseNodes)
	}

	// Same check for UpdateRegion (predicate) and UpdateRegionTriangles fully covering mixed subtrees.
	for range 10 {
		if err := vol.UpdateRegion(fullDirty, func(b math3d.AABB) bool {
			return boxOverlapsBoxStrict(b, boxB)
		}); err != nil {
			t.Fatalf("UpdateRegion(boxB) failed: %v", err)
		}
		assertNavVolumeInvariants(t, vol)
		if err := vol.UpdateRegion(fullDirty, func(b math3d.AABB) bool {
			return boxOverlapsBoxStrict(b, boxA)
		}); err != nil {
			t.Fatalf("UpdateRegion(boxA) failed: %v", err)
		}
		assertNavVolumeInvariants(t, vol)
	}
	if vol.NodeCount() != baseNodes {
		t.Fatalf("node leak across repeated UpdateRegion: got %d, want %d", vol.NodeCount(), baseNodes)
	}

	triVerts := []math3d.Vec3{
		{X: 4, Y: 1, Z: 1}, {X: 4, Y: 7, Z: 1}, {X: 4, Y: 7, Z: 7},
		{X: 4, Y: 1, Z: 1}, {X: 4, Y: 7, Z: 7}, {X: 4, Y: 1, Z: 7},
	}
	for range 10 {
		if err := vol.UpdateRegionTriangles(fullDirty, triVerts, nil); err != nil {
			t.Fatalf("UpdateRegionTriangles failed: %v", err)
		}
		assertNavVolumeInvariants(t, vol)
	}

	// Trigger ErrNavVolumeNodeLimit during UpdateRegionBoxes on a tightly budgeted volume:
	// octree structural invariants (activeNodes, no dangling firstChild, no uncollapsed mixed) must hold!
	tightVol, err := NewNavVolume(NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 0.5,
		MaxNodes:  32,
	})
	if err != nil {
		t.Fatalf("NewNavVolume failed: %v", err)
	}
	err = tightVol.UpdateRegionBoxes(bounds, []math3d.AABB{
		{Min: math3d.Vec3{X: 3, Y: 3, Z: 3}, Max: math3d.Vec3{X: 4, Y: 4, Z: 4}},
		{Min: math3d.Vec3{X: 11, Y: 11, Z: 11}, Max: math3d.Vec3{X: 12, Y: 12, Z: 12}},
	})
	if !errors.Is(err, ErrNavVolumeNodeLimit) {
		t.Fatalf("expected ErrNavVolumeNodeLimit on tight budget, got %v", err)
	}
	assertNavVolumeInvariants(t, tightVol)
}
