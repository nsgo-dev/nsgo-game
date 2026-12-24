package pathfind3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

func assertPathCollisionFree(t *testing.T, vol *pathfind3d.NavVolume, path []math3d.Vec3, obstacles []math3d.AABB, minClearance float32) {
	t.Helper()
	if len(path) == 0 {
		t.Fatalf("expected non-empty path")
	}
	for i, p := range path {
		if !vol.IsFree(p) {
			t.Fatalf("waypoint %d (%v) is not free", i, p)
		}
		for oi, ob := range obstacles {
			clamped := ob.ClampPoint(p)
			d := clamped.Dist(p)
			if !(d+1e-3 >= minClearance) {
				t.Fatalf("waypoint %d (%v) too close to obstacle %d (%v): dist=%.4f < clearance=%.4f", i, p, oi, ob, d, minClearance)
			}
		}
	}
	for i := 0; i+1 < len(path); i++ {
		if hit, blocked := vol.Raycast(path[i], path[i+1]); blocked {
			t.Fatalf("segment %d (%v -> %v) blocked at %v", i, path[i], path[i+1], hit)
		}
		// Dense sample along segment to verify obstacle clearance everywhere along the line.
		const samples = 16
		for s := 1; s < samples; s++ {
			f := float32(s) / float32(samples)
			pt := path[i].Lerp(path[i+1], f)
			if !vol.IsFree(pt) {
				t.Fatalf("segment %d sample %.2f (%v) is not free", i, f, pt)
			}
		}
	}
}

func TestNavVolumeSparseCompression(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 64, Y: 64, Z: 64}}
	emptyVol, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	})
	if err != nil {
		t.Fatalf("NewNavVolume failed: %v", err)
	}
	if emptyVol.NodeCount() != 1 {
		t.Fatalf("empty power-of-two NavVolume should collapse to 1 node, got %d", emptyVol.NodeCount())
	}
	freeLeaves, blockedLeaves := emptyVol.LeafCount()
	if freeLeaves != 1 || blockedLeaves != 0 {
		t.Fatalf("expected (1, 0) leaves, got (%d, %d)", freeLeaves, blockedLeaves)
	}

	// Single 2x2x2 obstacle inside 64^3 = 262,144 voxels should use only a tiny fraction of nodes.
	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, []math3d.AABB{
		{Min: math3d.Vec3{X: 30, Y: 30, Z: 30}, Max: math3d.Vec3{X: 32, Y: 32, Z: 32}},
	})
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}
	if vol.NodeCount() > 500 {
		t.Fatalf("expected sparse SVO node count << 262144 (under 500), got %d", vol.NodeCount())
	}
	if vol.IsFree(math3d.Vec3{X: 31, Y: 31, Z: 31}) {
		t.Fatalf("obstacle interior must be blocked")
	}
	if !vol.IsFree(math3d.Vec3{X: 5, Y: 5, Z: 5}) {
		t.Fatalf("open space must be free")
	}
}

func TestNavVolumeMultiFloorShaftsAndOverhangs(t *testing.T) {
	// 3-story 3D building [0..16] x [0..16] x [0..16]:
	// - Floor 1/2 divider at Y in [5, 6] covering full XZ EXCEPT vertical shaft at X in [12, 16], Z in [12, 16]
	// - Floor 2/3 divider at Y in [10, 11] covering full XZ EXCEPT vertical shaft at X in [0, 4], Z in [0, 4]
	// - Overhang baffle hanging down on Floor 2 at X in [7, 9], Y in [7, 10], Z in [0, 16] forcing flying under it (Y in [6, 7])
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	obstacles := []math3d.AABB{
		// Floor 1->2 slab leaving shaft at X in [12, 16], Z in [12, 16]
		{Min: math3d.Vec3{X: 0, Y: 5, Z: 0}, Max: math3d.Vec3{X: 12, Y: 6, Z: 16}},
		{Min: math3d.Vec3{X: 12, Y: 5, Z: 0}, Max: math3d.Vec3{X: 16, Y: 6, Z: 12}},
		// Floor 2->3 slab leaving shaft at X in [0, 4], Z in [0, 4]
		{Min: math3d.Vec3{X: 4, Y: 10, Z: 0}, Max: math3d.Vec3{X: 16, Y: 11, Z: 16}},
		{Min: math3d.Vec3{X: 0, Y: 10, Z: 4}, Max: math3d.Vec3{X: 4, Y: 11, Z: 16}},
		// Overhang baffle on floor 2: blocks Y in [7.5, 10] across X in [7, 9], leaving gap Y in [6, 7.5]
		{Min: math3d.Vec3{X: 7, Y: 7.5, Z: 0}, Max: math3d.Vec3{X: 9, Y: 10, Z: 16}},
	}

	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:      bounds,
		VoxelSize:   0.5,
		AgentRadius: 0.25,
	}, obstacles)
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}

	start := math3d.Vec3{X: 2, Y: 2, Z: 2}
	goal := math3d.Vec3{X: 14, Y: 14, Z: 14}
	path := vol.FindPath(start, goal)
	if len(path) < 4 {
		t.Fatalf("expected multi-segment 3D shaft path, got %v", path)
	}
	if !path[0].ApproxEqual(start, 1e-4) || !path[len(path)-1].ApproxEqual(goal, 1e-4) {
		t.Fatalf("path endpoints = (%v, %v), want (%v, %v)", path[0], path[len(path)-1], start, goal)
	}
	assertPathCollisionFree(t, vol, path, obstacles, 0.2)

	// Verify string-pulling kept waypoint count compact (far fewer than raw voxel steps).
	if len(path) > 16 {
		t.Fatalf("expected smooth string-pulled path (<= 16 waypoints), got %d waypoints: %v", len(path), path)
	}
}

func TestNavVolumeNarrowGapAndAgentRadiusClearance(t *testing.T) {
	// Dividing wall at X in [7, 9] with a 3x3 window opening at Y in [6, 9], Z in [6, 9].
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	wall := []math3d.AABB{
		{Min: math3d.Vec3{X: 7, Y: 0, Z: 0}, Max: math3d.Vec3{X: 9, Y: 6, Z: 16}},  // below window
		{Min: math3d.Vec3{X: 7, Y: 9, Z: 0}, Max: math3d.Vec3{X: 9, Y: 16, Z: 16}}, // above window
		{Min: math3d.Vec3{X: 7, Y: 6, Z: 0}, Max: math3d.Vec3{X: 9, Y: 9, Z: 6}},   // left of window
		{Min: math3d.Vec3{X: 7, Y: 6, Z: 9}, Max: math3d.Vec3{X: 9, Y: 9, Z: 16}},  // right of window
	}
	start := math3d.Vec3{X: 2, Y: 2, Z: 2}
	goal := math3d.Vec3{X: 14, Y: 14, Z: 14}

	// Small drone (radius 0.5, diameter 1.0) fits cleanly through the 3x3 window.
	smallVol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:      bounds,
		VoxelSize:   0.5,
		AgentRadius: 0.5,
	}, wall)
	if err != nil {
		t.Fatalf("smallVol failed: %v", err)
	}
	pSmall := smallVol.FindPath(start, goal)
	if len(pSmall) == 0 {
		t.Fatalf("expected small agent (radius 0.5) to pass through 3x3 window")
	}
	assertPathCollisionFree(t, smallVol, pSmall, wall, 0.45)

	// Large dragon (radius 1.6, diameter 3.2) cannot fit through the 3x3 window -> no path!
	largeVol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:      bounds,
		VoxelSize:   0.5,
		AgentRadius: 1.6,
	}, wall)
	if err != nil {
		t.Fatalf("largeVol failed: %v", err)
	}
	if pLarge := largeVol.FindPath(start, goal); pLarge != nil {
		t.Fatalf("expected large agent (radius 1.6) to be blocked by 3x3 window, got path %v", pLarge)
	}
}

func TestNavVolumeFromTrianglesAndPredicate(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}

	// Indexed triangle wall at X = 8 spanning Y in [0, 12], Z in [0, 16] (must fly over top Y > 12).
	verts := []math3d.Vec3{
		{X: 8, Y: 0, Z: 0},
		{X: 8, Y: 12, Z: 0},
		{X: 8, Y: 12, Z: 16},
		{X: 8, Y: 0, Z: 16},
	}
	indices := []uint32{0, 1, 2, 0, 2, 3}
	triVol, err := pathfind3d.BuildNavVolumeFromTriangles(pathfind3d.NavVolumeConfig{
		Bounds:      bounds,
		VoxelSize:   1.0,
		AgentRadius: 0.5,
	}, verts, indices)
	if err != nil {
		t.Fatalf("BuildNavVolumeFromTriangles failed: %v", err)
	}
	if triVol.IsFree(math3d.Vec3{X: 8, Y: 6, Z: 8}) {
		t.Fatalf("triangle wall must block X=8, Y=6")
	}
	path := triVol.FindPath(math3d.Vec3{X: 2, Y: 2, Z: 8}, math3d.Vec3{X: 14, Y: 2, Z: 8})
	if len(path) < 3 {
		t.Fatalf("expected path flying over triangle wall, got %v", path)
	}
	maxY := float32(0)
	for _, p := range path {
		maxY = max(maxY, p.Y)
	}
	if !(maxY >= 12.0) {
		t.Fatalf("expected path to clear Y=12 triangle wall, maxY=%.2f", maxY)
	}
	assertPathCollisionFree(t, triVol, path, nil, 0)

	// Predicate builder: solid sphere obstacle centered at (8, 8, 8) with radius 3.
	center := math3d.Vec3{X: 8, Y: 8, Z: 8}
	const sphereR = float32(3.0)
	predVol, err := pathfind3d.BuildNavVolume(pathfind3d.NavVolumeConfig{
		Bounds:      bounds,
		VoxelSize:   0.5,
		AgentRadius: 0.5,
	}, func(box math3d.AABB) bool {
		return box.ClampPoint(center).DistSq(center) <= sphereR*sphereR
	})
	if err != nil {
		t.Fatalf("BuildNavVolume failed: %v", err)
	}
	if predVol.IsFree(center) {
		t.Fatalf("sphere center must be blocked")
	}
	pSphere := predVol.FindPath(math3d.Vec3{X: 1, Y: 8, Z: 8}, math3d.Vec3{X: 15, Y: 8, Z: 8})
	if len(pSphere) < 3 {
		t.Fatalf("expected curved path around sphere, got %v", pSphere)
	}
	assertPathCollisionFree(t, predVol, pSphere, nil, 0)
}

func TestNavVolumeRaycastAndDiagonalPinchRejection(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}}
	// Two diagonally touching blocked blocks meeting along edge (4, 4, z):
	// [0, 4] x [0, 4] x [0, 8] and [4, 8] x [4, 8] x [0, 8].
	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, []math3d.AABB{
		{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 4, Y: 4, Z: 8}},
		{Min: math3d.Vec3{X: 4, Y: 4, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}},
	})
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}

	// Ray piercing the diagonal pinch at (4, 4, 4) MUST be detected as blocked!
	if _, blocked := vol.Raycast(math3d.Vec3{X: 2, Y: 6, Z: 4}, math3d.Vec3{X: 6, Y: 2, Z: 4}); !blocked {
		t.Fatalf("ray piercing diagonal pinch between two blocked boxes must be blocked")
	}
	// Ray staying strictly in free quadrant [0, 4] x [4, 8] x [0, 8] must be clear.
	if hit, blocked := vol.Raycast(math3d.Vec3{X: 1, Y: 5, Z: 1}, math3d.Vec3{X: 3, Y: 7, Z: 7}); blocked {
		t.Fatalf("expected unobstructed ray in free quadrant, blocked at %v", hit)
	}
	// Ray hitting [0, 4]^2 from (2, 6, 4) -> (2, 2, 4) should hit at Y = 4.
	hit, blocked := vol.Raycast(math3d.Vec3{X: 2, Y: 6, Z: 4}, math3d.Vec3{X: 2, Y: 2, Z: 4})
	if !blocked || !hit.ApproxEqual(math3d.Vec3{X: 2, Y: 4, Z: 4}, 1e-3) {
		t.Fatalf("expected ray hit at (2, 4, 4), got hit=%v blocked=%v", hit, blocked)
	}
	// Ray leaving Bounds must be blocked at boundary.
	hit, blocked = vol.Raycast(math3d.Vec3{X: 2, Y: 6, Z: 4}, math3d.Vec3{X: 2, Y: 12, Z: 4})
	if !blocked || !hit.ApproxEqual(math3d.Vec3{X: 2, Y: 8, Z: 4}, 1e-3) {
		t.Fatalf("expected bounds exit hit at (2, 8, 4), got hit=%v blocked=%v", hit, blocked)
	}
}

func TestNavVolumeNearestFreePoint(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, []math3d.AABB{
		{Min: math3d.Vec3{X: 4, Y: 4, Z: 4}, Max: math3d.Vec3{X: 12, Y: 12, Z: 12}},
	})
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}

	// Already free point returns itself.
	freePos := math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}
	got, ok := vol.NearestFreePoint(freePos, 5)
	if !ok || got != freePos {
		t.Fatalf("already-free point should return unchanged: got=%v ok=%v", got, ok)
	}

	// Point inside obstacle near X=12 face -> nearest free point must lie just outside X=12.
	inside := math3d.Vec3{X: 11.2, Y: 8, Z: 8}
	got, ok = vol.NearestFreePoint(inside, 2.0)
	if !ok || !vol.IsFree(got) {
		t.Fatalf("expected valid free point near %v, got=%v ok=%v", inside, got, ok)
	}
	if !(math.Abs(float64(got.X-12.0)) <= 0.05) || !(math.Abs(float64(got.Y-8.0)) <= 0.05) || !(math.Abs(float64(got.Z-8.0)) <= 0.05) {
		t.Fatalf("expected nearest point near (12, 8, 8), got %v", got)
	}

	// Tight maxDist that cannot reach outside obstacle returns false.
	if _, ok := vol.NearestFreePoint(math3d.Vec3{X: 8, Y: 8, Z: 8}, 2.0); ok {
		t.Fatalf("expected false when no free point is within maxDist=2")
	}

	// Out-of-bounds point with maxDist=0 (unlimited) snaps to nearest free point in Bounds.
	outPt, ok := vol.NearestFreePoint(math3d.Vec3{X: -5, Y: 8, Z: 8}, 0)
	if !ok || !vol.IsFree(outPt) || !(outPt.X <= 0.1) {
		t.Fatalf("expected out-of-bounds point to snap near X=0, got=%v ok=%v", outPt, ok)
	}
}

func TestNavVolumeIncrementalUpdatesAndNodeRecycling(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	// Static wall with a doorway at X in [7, 9], Y in [6, 10], Z in [6, 10].
	staticWall := []math3d.AABB{
		{Min: math3d.Vec3{X: 7, Y: 0, Z: 0}, Max: math3d.Vec3{X: 9, Y: 6, Z: 16}},
		{Min: math3d.Vec3{X: 7, Y: 10, Z: 0}, Max: math3d.Vec3{X: 9, Y: 16, Z: 16}},
		{Min: math3d.Vec3{X: 7, Y: 6, Z: 0}, Max: math3d.Vec3{X: 9, Y: 10, Z: 6}},
		{Min: math3d.Vec3{X: 7, Y: 6, Z: 10}, Max: math3d.Vec3{X: 9, Y: 10, Z: 16}},
	}
	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, staticWall)
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}
	baseNodes := vol.NodeCount()
	baseRev := vol.Revision()

	start := math3d.Vec3{X: 2, Y: 8, Z: 8}
	goal := math3d.Vec3{X: 14, Y: 8, Z: 8}
	doorBox := math3d.AABB{Min: math3d.Vec3{X: 7, Y: 6, Z: 6}, Max: math3d.Vec3{X: 9, Y: 10, Z: 10}}

	// Initially doorway is open -> straight path.
	if p := vol.FindPath(start, goal); len(p) != 2 {
		t.Fatalf("expected direct 2-point path through open doorway, got %v", p)
	}

	// Close doorway via SetBlockedBox -> completely sealed, no path!
	if err := vol.SetBlockedBox(doorBox, true); err != nil {
		t.Fatalf("SetBlockedBox(true) failed: %v", err)
	}
	if vol.Revision() <= baseRev {
		t.Fatalf("expected Revision to increment after SetBlockedBox")
	}
	if p := vol.FindPath(start, goal); p != nil {
		t.Fatalf("expected no path when doorway is sealed, got %v", p)
	}

	// Reopen doorway -> direct path restored AND static walls outside doorBox remain blocked!
	if err := vol.SetBlockedBox(doorBox, false); err != nil {
		t.Fatalf("SetBlockedBox(false) failed: %v", err)
	}
	if p := vol.FindPath(start, goal); len(p) != 2 {
		t.Fatalf("expected direct path after reopening doorway, got %v", p)
	}
	if vol.IsFree(math3d.Vec3{X: 8, Y: 2, Z: 8}) {
		t.Fatalf("static wall below doorway must remain blocked")
	}

	// Repeated toggle cycles must recycle octree node blocks with zero node growth.
	for range 20 {
		if err := vol.SetBlockedBox(doorBox, true); err != nil {
			t.Fatalf("toggle close failed: %v", err)
		}
		if err := vol.SetBlockedBox(doorBox, false); err != nil {
			t.Fatalf("toggle open failed: %v", err)
		}
	}
	if vol.NodeCount() != baseNodes {
		t.Fatalf("expected node count to return to %d after symmetric toggles, got %d", baseNodes, vol.NodeCount())
	}

	// UpdateRegionBoxes on a localized dirty region must leave distant obstacles intact.
	extraBox := math3d.AABB{Min: math3d.Vec3{X: 2, Y: 2, Z: 2}, Max: math3d.Vec3{X: 4, Y: 4, Z: 4}}
	if err := vol.UpdateRegionBoxes(extraBox, []math3d.AABB{extraBox}); err != nil {
		t.Fatalf("UpdateRegionBoxes failed: %v", err)
	}
	if vol.IsFree(math3d.Vec3{X: 3, Y: 3, Z: 3}) {
		t.Fatalf("new box added via UpdateRegionBoxes must be blocked")
	}
	if vol.IsFree(math3d.Vec3{X: 8, Y: 2, Z: 8}) {
		t.Fatalf("distant static wall outside dirty region must remain blocked")
	}

	// UpdateRegion predicate clears only extraBox back to free.
	if err := vol.UpdateRegion(extraBox, nil); err != nil {
		t.Fatalf("UpdateRegion(nil) failed: %v", err)
	}
	if !vol.IsFree(math3d.Vec3{X: 3, Y: 3, Z: 3}) {
		t.Fatalf("cleared region must be free")
	}
	if vol.IsFree(math3d.Vec3{X: 8, Y: 2, Z: 8}) {
		t.Fatalf("distant static wall outside dirty region must still be blocked")
	}
}

func TestNavVolumeIncrementalSearchAndPathQueue(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
	obstacles := []math3d.AABB{
		{Min: math3d.Vec3{X: 6, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 12, Z: 14}},
		{Min: math3d.Vec3{X: 10, Y: 4, Z: 2}, Max: math3d.Vec3{X: 12, Y: 16, Z: 16}},
	}
	vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    bounds,
		VoxelSize: 1.0,
	}, obstacles)
	if err != nil {
		t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
	}

	start := math3d.Vec3{X: 1, Y: 1, Z: 1}
	goal := math3d.Vec3{X: 15, Y: 15, Z: 15}
	ref := vol.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !ref.Found || ref.Partial || ref.Exhausted {
		t.Fatalf("expected complete reference path, got %+v", ref)
	}
	assertPathCollisionFree(t, vol, ref.Path, obstacles, 0)

	// Stepping by any chunk size (1, 3, 7) must yield bit-identical results to one-shot FindPathWithOptions.
	for _, stepSize := range []int{1, 3, 7} {
		search := pathfind3d.NewNavVolumeSearch(vol, start, goal, pathfind.PathOptions{})
		totalExp := 0
		for !search.Status().Done() {
			_, exp := search.Step(stepSize)
			totalExp += exp
		}
		got := search.Result()
		if got.Found != ref.Found || got.Partial != ref.Partial || got.Exhausted != ref.Exhausted || got.Expansions != ref.Expansions || totalExp != ref.Expansions {
			t.Fatalf("stepSize=%d metadata mismatch: got=%+v totalExp=%d want=%+v", stepSize, got, totalExp, ref)
		}
		if !slices.Equal(got.Path, ref.Path) {
			t.Fatalf("stepSize=%d path mismatch:\ngot  = %v\nwant = %v", stepSize, got.Path, ref.Path)
		}
	}

	// Schedule multiple NavVolumeSearch jobs on pathfind.PathQueue.
	q := pathfind.NewPathQueue(pathfind.PathQueueConfig{
		DefaultBudget: 4,
		Policy:        pathfind.PathQueueRoundRobin,
		SliceSize:     2,
	})
	s1 := pathfind3d.NewNavVolumeSearch(vol, start, goal, pathfind.PathOptions{})
	s2 := pathfind3d.NewNavVolumeSearch(vol, goal, start, pathfind.PathOptions{})
	doneCount := 0
	q.Submit(s1, 1, func(_ pathfind.PathRequestID, st pathfind.SearchStatus) {
		if st == pathfind.SearchComplete {
			doneCount++
		}
	})
	q.Submit(s2, 1, func(_ pathfind.PathRequestID, st pathfind.SearchStatus) {
		if st == pathfind.SearchComplete {
			doneCount++
		}
	})
	for q.Pending() > 0 {
		q.StepDefault()
	}
	if doneCount != 2 {
		t.Fatalf("expected both PathQueue searches to complete, got %d", doneCount)
	}
	if !slices.Equal(s1.Result().Path, ref.Path) {
		t.Fatalf("PathQueue s1 path mismatch")
	}

	// Budget exhaustion + AllowPartial returns valid partial path.
	partBudget := vol.FindPathWithOptions(start, goal, pathfind.PathOptions{MaxExpansions: 3, AllowPartial: true})
	if !partBudget.Found || !partBudget.Partial || !partBudget.Exhausted || partBudget.Expansions != 3 {
		t.Fatalf("expected partial exhausted result at 3 expansions, got %+v", partBudget)
	}
	assertPathCollisionFree(t, vol, partBudget.Path, obstacles, 0)

	// Blocked goal with AllowPartial=true returns partial path to nearest reachable free point.
	blockedGoal := math3d.Vec3{X: 7, Y: 5, Z: 5}
	partBlocked := vol.FindPathWithOptions(start, blockedGoal, pathfind.PathOptions{AllowPartial: true})
	if !partBlocked.Found || !partBlocked.Partial {
		t.Fatalf("expected partial path toward blocked goal, got %+v", partBlocked)
	}
	assertPathCollisionFree(t, vol, partBlocked.Path, obstacles, 0)

	// Mutating volume mid-search fails the stale search cleanly.
	stale := pathfind3d.NewNavVolumeSearch(vol, start, goal, pathfind.PathOptions{})
	stale.Step(1)
	_ = vol.SetBlockedBox(math3d.AABB{Min: math3d.Vec3{X: 14, Y: 0, Z: 0}, Max: math3d.Vec3{X: 15, Y: 1, Z: 1}}, true)
	st, exp := stale.Step(10)
	if st != pathfind.SearchFailed || exp != 0 {
		t.Fatalf("expected stale search after mutation to fail cleanly, got status=%v exp=%d", st, exp)
	}
}

func TestNavVolumeValidationOOMAndEdgeCases(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	badConfigs := []pathfind3d.NavVolumeConfig{
		{Bounds: math3d.AABB{}}, // zero-size bounds
		{Bounds: math3d.AABB{Min: math3d.Vec3{X: 5, Y: 0, Z: 0}, Max: math3d.Vec3{X: 2, Y: 5, Z: 5}}}, // inverted
		{Bounds: math3d.AABB{Min: math3d.Vec3{X: nan}, Max: math3d.Vec3{X: 10, Y: 10, Z: 10}}},        // NaN
		{Bounds: math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: inf, Y: 10, Z: 10}}},             // Inf
		{Bounds: math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 10, Y: 10, Z: 10}}, VoxelSize: -1},
		{Bounds: math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 10, Y: 10, Z: 10}}, AgentRadius: -0.5},
		{Bounds: math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 10, Y: 10, Z: 10}}, MaxDepth: pathfind3d.MaxNavVolumeDepth + 1},
		{Bounds: math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 100, Y: 100, Z: 100}}, VoxelSize: 1.0, MaxDepth: 4}, // 16 < 100
	}
	for i, cfg := range badConfigs {
		if _, err := pathfind3d.NewNavVolume(cfg); err == nil {
			t.Fatalf("bad config %d (%+v) should have returned an error", i, cfg)
		}
	}

	// Strict MaxNodes guard returns ErrNavVolumeNodeLimit without OOM.
	_, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
		Bounds:    math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 32, Y: 32, Z: 32}},
		VoxelSize: 0.5,
		MaxNodes:  16,
	}, []math3d.AABB{
		{Min: math3d.Vec3{X: 10, Y: 10, Z: 10}, Max: math3d.Vec3{X: 11, Y: 11, Z: 11}},
	})
	if !errors.Is(err, pathfind3d.ErrNavVolumeNodeLimit) {
		t.Fatalf("expected ErrNavVolumeNodeLimit, got %v", err)
	}

	// Non-cubic, non-power-of-two bounds + NaN/Inf/out-of-bounds queries.
	vol, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
		Bounds:    math3d.AABB{Min: math3d.Vec3{X: -3.5, Y: 1.0, Z: 2.0}, Max: math3d.Vec3{X: 7.2, Y: 5.3, Z: 11.8}},
		VoxelSize: 1.0,
	})
	if err != nil {
		t.Fatalf("non-cubic NewNavVolume failed: %v", err)
	}
	if vol.IsFree(math3d.Vec3{X: nan, Y: 2, Z: 3}) || vol.IsFree(math3d.Vec3{X: 100, Y: 2, Z: 3}) {
		t.Fatalf("NaN and out-of-bounds must not be free")
	}
	if p := vol.FindPath(math3d.Vec3{X: nan, Y: 2, Z: 3}, math3d.Vec3{X: 0, Y: 2, Z: 3}); p != nil {
		t.Fatalf("NaN start must return nil path, got %v", p)
	}
	if p := vol.FindPath(math3d.Vec3{X: 0, Y: 2, Z: 3}, math3d.Vec3{X: 0, Y: 2, Z: 3}); len(p) != 1 {
		t.Fatalf("start == goal should return 1-point path, got %v", p)
	}
	p := vol.FindPath(math3d.Vec3{X: -3.0, Y: 1.5, Z: 2.5}, math3d.Vec3{X: 7.0, Y: 5.0, Z: 11.5})
	if len(p) != 2 {
		t.Fatalf("expected direct 2-point path inside non-cubic bounds, got %v", p)
	}

	// Nil receiver safety.
	var nilVol *pathfind3d.NavVolume
	if nilVol.IsFree(math3d.Vec3{}) || nilVol.FindPath(math3d.Vec3{}, math3d.Vec3{X: 1}) != nil {
		t.Fatalf("nil NavVolume must fail queries cleanly")
	}
	if _, ok := nilVol.NearestFreePoint(math3d.Vec3{}, 5); ok {
		t.Fatalf("nil NavVolume NearestFreePoint must return false")
	}
	if _, blocked := nilVol.Raycast(math3d.Vec3{}, math3d.Vec3{X: 1}); !blocked {
		t.Fatalf("nil NavVolume Raycast must report blocked")
	}

	// UpdateRegionTriangles and zero-allocation Raycast check.
	triRegion := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 1, Z: 2}, Max: math3d.Vec3{X: 4, Y: 5, Z: 6}}
	unindexed := []math3d.Vec3{
		{X: 2, Y: 1, Z: 2}, {X: 2, Y: 5, Z: 2}, {X: 2, Y: 5, Z: 6},
		{X: 2, Y: 1, Z: 2}, {X: 2, Y: 5, Z: 6}, {X: 2, Y: 1, Z: 6},
	}
	if err := vol.UpdateRegionTriangles(triRegion, unindexed, nil); err != nil {
		t.Fatalf("UpdateRegionTriangles failed: %v", err)
	}
	if vol.IsFree(math3d.Vec3{X: 2, Y: 3, Z: 4}) {
		t.Fatalf("expected updated triangle region at (2, 3, 4) to be blocked")
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_, _ = vol.Raycast(math3d.Vec3{X: -2, Y: 3, Z: 4}, math3d.Vec3{X: 6, Y: 3, Z: 4})
	}); allocs != 0 {
		t.Fatalf("NavVolume.Raycast allocated %.1f times/run, want 0", allocs)
	}
}

func TestNavVolumeAdversarialRegressions(t *testing.T) {
	// 1. Partial-voxel dirty UpdateRegionBoxes / UpdateRegionTriangles must NOT erase adjacent
	// obstacles sharing the same boundary voxel outside dirty.
	t.Run("partial_voxel_dirty_preserves_adjacent_obstacles", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}}
		staticBox := math3d.AABB{Min: math3d.Vec3{X: 2.0, Y: 2.0, Z: 2.0}, Max: math3d.Vec3{X: 2.2, Y: 2.2, Z: 2.2}}
		vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, []math3d.AABB{staticBox})
		if err != nil {
			t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
		}
		if vol.IsFree(math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}) {
			t.Fatalf("voxel [2,3]^3 should initially be blocked by staticBox")
		}
		// Dirty sub-box inside the SAME voxel [2,3]^3 but disjoint from staticBox: passing staticBox
		// in the full obstacle list must NOT prune staticBox and turn voxel [2,3]^3 free!
		dirtySub := math3d.AABB{Min: math3d.Vec3{X: 2.6, Y: 2.6, Z: 2.6}, Max: math3d.Vec3{X: 2.9, Y: 2.9, Z: 2.9}}
		if err := vol.UpdateRegionBoxes(dirtySub, []math3d.AABB{staticBox}); err != nil {
			t.Fatalf("UpdateRegionBoxes failed: %v", err)
		}
		if vol.IsFree(math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}) {
			t.Fatalf("UpdateRegionBoxes erased adjacent staticBox sharing boundary voxel [2,3]^3")
		}

		// Same regression check for UpdateRegionTriangles.
		triVerts := []math3d.Vec3{
			{X: 2.05, Y: 2.05, Z: 2.05},
			{X: 2.2, Y: 2.05, Z: 2.05},
			{X: 2.05, Y: 2.2, Z: 2.05},
		}
		triVol, err := pathfind3d.BuildNavVolumeFromTriangles(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, triVerts, nil)
		if err != nil {
			t.Fatalf("BuildNavVolumeFromTriangles failed: %v", err)
		}
		if err := triVol.UpdateRegionTriangles(dirtySub, triVerts, nil); err != nil {
			t.Fatalf("UpdateRegionTriangles failed: %v", err)
		}
		if triVol.IsFree(math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}) {
			t.Fatalf("UpdateRegionTriangles erased adjacent triangle sharing boundary voxel [2,3]^3")
		}
	})

	// 2. Long raycast with target far outside Bounds (1e8) must NOT tunnel through interior walls.
	t.Run("long_raycast_no_wall_tunneling", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
		vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, []math3d.AABB{
			{Min: math3d.Vec3{X: 7, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 16, Z: 16}},
		})
		if err != nil {
			t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
		}
		hit, blocked := vol.Raycast(math3d.Vec3{X: 2, Y: 8, Z: 8}, math3d.Vec3{X: 1e8, Y: 8, Z: 8})
		if !blocked || !hit.ApproxEqual(math3d.Vec3{X: 7, Y: 8, Z: 8}, 1e-2) {
			t.Fatalf("long raycast tunneled through interior wall: got hit=%v blocked=%v, want hit=(7,8,8)", hit, blocked)
		}
	})

	// 3. NearestFreePoint at large coordinates (X >= 2048 * VoxelSize) must satisfy IsFree(pt).
	t.Run("nearest_free_point_large_coords", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 2040, Y: 2040, Z: 2040}, Max: math3d.Vec3{X: 2056, Y: 2056, Z: 2056}}
		vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, []math3d.AABB{
			{Min: math3d.Vec3{X: 2048, Y: 2040, Z: 2040}, Max: math3d.Vec3{X: 2056, Y: 2056, Z: 2056}},
		})
		if err != nil {
			t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
		}
		pt, ok := vol.NearestFreePoint(math3d.Vec3{X: 2049, Y: 2048, Z: 2048}, 5.0)
		if !ok || !vol.IsFree(pt) {
			t.Fatalf("NearestFreePoint at X>=2048 violated IsFree postcondition: pt=%v ok=%v", pt, ok)
		}
	})

	// 4. Raycast on Bounds.Max faces of non-power-of-two padded octrees must agree with IsFree.
	t.Run("raycast_agrees_with_is_free_on_padded_bounds_max", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 10, Y: 10, Z: 10}}
		vol, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		})
		if err != nil {
			t.Fatalf("NewNavVolume failed: %v", err)
		}
		a := math3d.Vec3{X: 10, Y: 2, Z: 2}
		b := math3d.Vec3{X: 10, Y: 8, Z: 2}
		if !vol.IsFree(a) || !vol.IsFree(b) {
			t.Fatalf("expected Bounds.Max face points to be free")
		}
		if hit, blocked := vol.Raycast(a, b); blocked {
			t.Fatalf("raycast along free Bounds.Max face falsely hit padding at %v", hit)
		}
		// Now block a voxel touching the Bounds.Max face at Y in [4, 6]: raycast must detect it!
		if err := vol.SetBlockedBox(math3d.AABB{Min: math3d.Vec3{X: 9, Y: 4, Z: 0}, Max: math3d.Vec3{X: 10, Y: 6, Z: 10}}, true); err != nil {
			t.Fatalf("SetBlockedBox failed: %v", err)
		}
		if hit, blocked := vol.Raycast(a, b); !blocked || !hit.ApproxEqual(math3d.Vec3{X: 10, Y: 4, Z: 2}, 1e-2) {
			t.Fatalf("expected blocked raycast on Bounds.Max face at (10,4,2), got hit=%v blocked=%v", hit, blocked)
		}
	})

	// 5. Bounds extent near 1024.0005 with VoxelSize=1.0 must reject cleanly rather than leave an unqueryable strip.
	t.Run("bounds_tolerance_no_unqueryable_strip", func(t *testing.T) {
		_, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
			Bounds:    math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 1024.0005, Y: 10, Z: 10}},
			VoxelSize: 1.0,
		})
		if err == nil {
			t.Fatalf("expected extent 1024.0005 with VoxelSize=1.0 to fail MaxNavVolumeDepth instead of leaving unqueryable strip")
		}
		// Within tight 1e-6 float rounding tolerance, Bounds.Max must remain queryable and free.
		vol, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
			Bounds:    math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}},
			VoxelSize: 1.0,
			MaxDepth:  4,
		})
		if err != nil {
			t.Fatalf("NewNavVolume failed: %v", err)
		}
		if !vol.IsFree(math3d.Vec3{X: 16, Y: 16, Z: 16}) {
			t.Fatalf("Bounds.Max corner must be free in empty volume")
		}
	})

	// 6. Degenerate triangles (p, p, p) and collinear triples must be skipped per GoDoc.
	t.Run("degenerate_triangles_skipped", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}}
		p := math3d.Vec3{X: 4, Y: 4, Z: 4}
		vol, err := pathfind3d.BuildNavVolumeFromTriangles(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, []math3d.Vec3{
			p, p, p,
			{X: 1, Y: 1, Z: 1}, {X: 3, Y: 1, Z: 1}, {X: 6, Y: 1, Z: 1}, // collinear zero-area
		}, nil)
		if err != nil {
			t.Fatalf("BuildNavVolumeFromTriangles failed: %v", err)
		}
		if vol.NodeCount() != 1 || !vol.IsFree(p) {
			t.Fatalf("degenerate triangles should be skipped cleanly, got nodes=%d free(p)=%v", vol.NodeCount(), vol.IsFree(p))
		}
	})

	// 7. Completed NavVolumeSearch.Result() remains safe and valid after mutating the NavVolume.
	t.Run("search_result_safe_after_volume_mutation", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}}
		vol, err := pathfind3d.BuildNavVolumeFromBoxes(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		}, []math3d.AABB{
			{Min: math3d.Vec3{X: 6, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 12, Z: 14}},
		})
		if err != nil {
			t.Fatalf("BuildNavVolumeFromBoxes failed: %v", err)
		}
		s := pathfind3d.NewNavVolumeSearch(vol, math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{X: 15, Y: 1, Z: 1}, pathfind.PathOptions{})
		for !s.Status().Done() {
			s.Step(4)
		}
		before := s.Result()
		// Collapse the entire volume to blocked so all previous octree node IDs are freed/gone.
		if err := vol.SetBlockedBox(bounds, true); err != nil {
			t.Fatalf("SetBlockedBox failed: %v", err)
		}
		after := s.Result()
		if !after.Found || !slices.Equal(after.Path, before.Path) {
			t.Fatalf("Result() after volume mutation changed or failed: before=%v after=%v", before.Path, after.Path)
		}
	})

	// 8. Zero-overlap face-touching dirty box must NOT bump Revision().
	t.Run("zero_volume_face_touch_does_not_bump_revision", func(t *testing.T) {
		bounds := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8}}
		vol, err := pathfind3d.NewNavVolume(pathfind3d.NavVolumeConfig{
			Bounds:    bounds,
			VoxelSize: 1.0,
		})
		if err != nil {
			t.Fatalf("NewNavVolume failed: %v", err)
		}
		rev0 := vol.Revision()
		touching := math3d.AABB{Min: math3d.Vec3{X: 8, Y: 0, Z: 0}, Max: math3d.Vec3{X: 10, Y: 8, Z: 8}}
		_ = vol.SetBlockedBox(touching, true)
		_ = vol.UpdateRegion(touching, nil)
		_ = vol.UpdateRegionBoxes(touching, nil)
		_ = vol.UpdateRegionTriangles(touching, nil, nil)
		if vol.Revision() != rev0 {
			t.Fatalf("face-touching zero-volume update bumped Revision from %d to %d", rev0, vol.Revision())
		}
	})
}
