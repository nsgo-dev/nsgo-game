package tactical3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/cover3d"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/tactical3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// buildTwoStoryNavMesh creates a two-story building:
//   - Floor 0 (Y=0): [0..10] x [0..10] split into two quads along X=5
//   - Floor 1 (Y=4): [0..10] x [0..10] directly above Floor 0, split into two quads along X=5
//   - Optional ramp connecting Floor 0 at X=10 (Y=0, Z=[0..4]) to Floor 1 at X=10 (Y=4, Z=[0..4])
//     via an exterior landing and two gentle sloped segments (slope < 45 deg).
func buildTwoStoryNavMesh(withRamp bool) *pathfind3d.NavMesh {
	polys := [][]math3d.Vec3{
		// 0: Floor 0 west [0..5, 0..10] at Y=0
		{{X: 0, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}},
		// 1: Floor 0 east [5..10, 0..10] at Y=0
		{{X: 5, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 10}, {X: 5, Y: 0, Z: 10}},
		// 2: Floor 1 west [0..5, 0..10] at Y=4
		{{X: 0, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}},
		// 3: Floor 1 east [5..10, 0..10] at Y=4
		{{X: 5, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 10}, {X: 5, Y: 4, Z: 10}},
	}
	if withRamp {
		// Gentle switchback ramp on the east side:
		// 4: lower ramp climbing from (10,0,0..4) to (16,2,0..4)
		polys = append(polys, []math3d.Vec3{
			{X: 10, Y: 0, Z: 0}, {X: 16, Y: 2, Z: 0}, {X: 16, Y: 2, Z: 4}, {X: 10, Y: 0, Z: 4},
		})
		// 5: mid landing at Y=2, X=[16..20], Z=[0..10]
		polys = append(polys, []math3d.Vec3{
			{X: 16, Y: 2, Z: 0}, {X: 20, Y: 2, Z: 0}, {X: 20, Y: 2, Z: 10}, {X: 16, Y: 2, Z: 10},
		})
		// 6: upper ramp climbing from (16,2,6..10) back to (10,4,6..10) connecting to Floor 1 east!
		polys = append(polys, []math3d.Vec3{
			{X: 16, Y: 2, Z: 6}, {X: 10, Y: 4, Z: 6}, {X: 10, Y: 4, Z: 10}, {X: 16, Y: 2, Z: 10},
		})
	}
	return pathfind3d.BuildNavMesh(polys, -1)
}

func buildTwoStoryTiledNavMesh(withRamp bool) *pathfind3d.TiledNavMesh {
	tm := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 10, MaxSlopeRad: -1})
	tile0 := []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}}},
		{Vertices: []math3d.Vec3{{X: 5, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 10}, {X: 5, Y: 0, Z: 10}}},
		{Vertices: []math3d.Vec3{{X: 0, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}}},
		{Vertices: []math3d.Vec3{{X: 5, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 10}, {X: 5, Y: 4, Z: 10}}},
	}
	tm.BakeTile(world3d.ChunkCoord{X: 0, Z: 0}, tile0)
	if withRamp {
		tile1 := []pathfind3d.NavPolygonInput{
			{Vertices: []math3d.Vec3{{X: 10, Y: 0, Z: 0}, {X: 16, Y: 2, Z: 0}, {X: 16, Y: 2, Z: 4}, {X: 10, Y: 0, Z: 4}}},
			{Vertices: []math3d.Vec3{{X: 16, Y: 2, Z: 0}, {X: 20, Y: 2, Z: 0}, {X: 20, Y: 2, Z: 10}, {X: 16, Y: 2, Z: 10}}},
			{Vertices: []math3d.Vec3{{X: 16, Y: 2, Z: 6}, {X: 10, Y: 4, Z: 6}, {X: 10, Y: 4, Z: 10}, {X: 16, Y: 2, Z: 10}}},
		}
		tm.BakeTile(world3d.ChunkCoord{X: 1, Z: 0}, tile1)
	}
	return tm
}

// Acceptance Criterion 1: Stacked-floor balcony cover selection using 3D LOS (perception3d.PhysicsLineOfSight)
// and 3D navmesh path distance under ai.QueryBudget.
func TestQueryStackedFloorBalconyCoverWithPhysicsLOSAndBudget(t *testing.T) {
	mesh := buildTwoStoryNavMesh(true)
	tiled := buildTwoStoryTiledNavMesh(true)

	// Build a physics3d world with a solid parapet wall on the upper balcony (Y in [4..6])
	// blocking LOS between the upper cover at (2, 4, 5) and threat at (2, 1.5, 20),
	// while leaving the lower floor cover at (2, 0, 5) exposed to the threat.
	const wallLayer physics3d.LayerMask = 1 << 1
	world := physics3d.NewWorld()
	upperParapet := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 1.5, Z: 0.4}}),
		physics3d.Vec3{X: 2, Y: 5.5, Z: 8},
	)
	upperParapet.Layer = wallLayer
	world.AddBody(upperParapet)

	// Verify perception3d.LineOfSight assigns directly to tactical3d.LOSFunc with no conversion.
	var physLOS perception3d.LineOfSight = perception3d.PhysicsLineOfSight(world, wallLayer)

	covers := []tactical3d.CoverPoint{
		// Lower floor cover directly beneath upper cover: same (X, Z) = (2, 5), Y = 0.
		{ID: 101, Pos: math3d.Vec3{X: 2, Y: 0, Z: 5}, Facing: math3d.Vec3{Z: 1}, Height: ai.CoverFull, Tags: []string{"cover.ground"}},
		// Upper balcony cover directly above: same (X, Z) = (2, 5), Y = 4.
		{ID: 202, Pos: math3d.Vec3{X: 2, Y: 4, Z: 5}, Facing: math3d.Vec3{Z: 1}, Height: ai.CoverFull, Tags: []string{"cover.balcony"}},
	}

	// Run on both static NavMesh and TiledNavMesh.
	for _, mode := range []string{"static", "tiled"} {
		t.Run(mode, func(t *testing.T) {
			pathTest := &tactical3d.PathDistanceTest{
				Weight: 2.0,
				Invert: true,
			}
			if mode == "static" {
				pathTest.NavMesh = mesh
			} else {
				pathTest.TiledMesh = tiled
			}

			q := tactical3d.NewQuery(
				[]tactical3d.Generator{&tactical3d.CoverPointGenerator{Points: covers}},
				&tactical3d.DotTest{Mode: tactical3d.DotCoverToTarget, HorizontalOnly: true, Filter: ai.AtLeast(0.5), Weight: 1.0},
				&tactical3d.LOSTest{
					LOS:             physLOS,
					CandidateOffset: math3d.Vec3{Y: 1.2},
					TargetOffset:    math3d.Vec3{Y: 1.5},
					WantClear:       false, // want hidden cover
					Weight:          3.0,
				},
				pathTest,
			)

			// Agent starts on ground floor at (8, 0, 2); ground cover (101) is much closer in 3D path
			// distance, but is EXPOSED to threat at (2, 0, 20), whereas upper balcony cover (202)
			// is shielded by the upper parapet and reachable via the switchback ramp.
			budget := ai.NewQueryBudget(8, 8)
			best, ok := q.Best(tactical3d.Context{
				QuerierID:  1,
				QuerierPos: math3d.Vec3{X: 8, Y: 0, Z: 2},
				TargetPos:  math3d.Vec3{X: 2, Y: 0, Z: 20},
				Budget:     budget,
			})
			if !ok {
				t.Fatalf("expected surviving balcony cover, got none (stats=%+v)", q.LastStats())
			}
			if best.CoverID != 202 || best.Pos.Y != 4 {
				t.Fatalf("best = CoverID %d at %v, want CoverID 202 on upper balcony (Y=4)", best.CoverID, best.Pos)
			}
			if budget.RaycastsUsed() != 2 {
				t.Fatalf("RaycastsUsed = %d, want 2", budget.RaycastsUsed())
			}
			if budget.PathQueriesUsed() != 1 {
				t.Fatalf("PathQueriesUsed = %d, want 1 (only LOS-surviving upper cover)", budget.PathQueriesUsed())
			}

			// Now add a lower wall blocking ground LOS too: agent on ground floor should pick
			// ground cover (101) because 3D navmesh path distance to (101) is ~6.7m vs ~32m up the ramp!
			world2 := physics3d.NewWorld()
			world2.AddBody(upperParapet)
			lowerWall := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 1.5, Z: 0.4}}),
				physics3d.Vec3{X: 2, Y: 1.5, Z: 8},
			)
			lowerWall.Layer = wallLayer
			world2.AddBody(lowerWall)

			q.Tests[1].(*tactical3d.LOSTest).LOS = perception3d.PhysicsLineOfSight(world2, wallLayer)
			budget.Reset()
			bestLower, ok := q.Best(tactical3d.Context{
				QuerierID:  1,
				QuerierPos: math3d.Vec3{X: 8, Y: 0, Z: 2},
				TargetPos:  math3d.Vec3{X: 2, Y: 0, Z: 20},
				Budget:     budget,
			})
			if !ok || bestLower.CoverID != 101 || bestLower.Pos.Y != 0 {
				t.Fatalf("ground querier best = (%d, %v, ok=%v), want CoverID 101 at Y=0", bestLower.CoverID, bestLower.Pos, ok)
			}

			// Same query from an agent ALREADY on the upper floor (8, 4, 8): upper cover (202) is
			// ~6.7m away while lower cover (101) requires going down the ramp (~32m) -> picks 202!
			budget.Reset()
			bestUpper, ok := q.Best(tactical3d.Context{
				QuerierID:  2,
				QuerierPos: math3d.Vec3{X: 8, Y: 4, Z: 8},
				TargetPos:  math3d.Vec3{X: 2, Y: 0, Z: 20},
				Budget:     budget,
			})
			if !ok || bestUpper.CoverID != 202 || bestUpper.Pos.Y != 4 {
				t.Fatalf("upper querier best = (%d, %v, ok=%v), want CoverID 202 at Y=4", bestUpper.CoverID, bestUpper.Pos, ok)
			}
		})
	}
}

// Acceptance Criterion 2: NavInfluenceMap propagates threat across ramps/stairs without leaking
// vertically through floors/ceilings between stacked polygons (tested on both NavMesh and TiledNavMesh).
func TestNavInfluenceMapMultiFloorIsolationAndRampDiffusion(t *testing.T) {
	for _, tiledMode := range []bool{false, true} {
		name := "static"
		if tiledMode {
			name = "tiled"
		}
		t.Run(name, func(t *testing.T) {
			// Part A: Disconnected stacked floors (Y=0 and Y=4, vertical gap = 4m).
			var isoMap *tactical3d.NavInfluenceMap
			if tiledMode {
				isoMap = tactical3d.NewTiledNavInfluenceMap(buildTwoStoryTiledNavMesh(false))
			} else {
				isoMap = tactical3d.NewNavInfluenceMap(buildTwoStoryNavMesh(false))
			}

			// Emitter on Floor 0 with Radius=12 (3x larger than the 4m ceiling height!).
			isoMap.AddSource(tactical3d.InfluenceSource{
				Pos:      math3d.Vec3{X: 2.5, Y: 0, Z: 5},
				Strength: 100,
				Radius:   12,
				Falloff:  ai.FalloffLinear,
			})
			isoMap.Update()

			f0West, ok := isoMap.Sample(math3d.Vec3{X: 2.5, Y: 0, Z: 5})
			if !ok || !(math.Abs(float64(f0West-100)) <= 1e-4) {
				t.Fatalf("floor 0 west = (%v, %v), want 100", f0West, ok)
			}
			f0East, ok := isoMap.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5})
			if !ok || !(f0East > 0) {
				t.Fatalf("floor 0 east should receive geodesic stamp along shared edge, got (%v, %v)", f0East, ok)
			}
			// Floor 1 directly above MUST be strictly 0!
			f1West, ok := isoMap.Sample(math3d.Vec3{X: 2.5, Y: 4, Z: 5})
			if !ok || f1West != 0 {
				t.Fatalf("floor 1 west leaked vertically: got %v, want 0", f1West)
			}
			f1East, ok := isoMap.Sample(math3d.Vec3{X: 7.5, Y: 4, Z: 5})
			if !ok || f1East != 0 {
				t.Fatalf("floor 1 east leaked vertically: got %v, want 0", f1East)
			}

			// Run 10 iterations of portal-graph Spread: Floor 1 must STILL remain strictly 0!
			isoMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 10})
			if v, _ := isoMap.Sample(math3d.Vec3{X: 2.5, Y: 4, Z: 5}); v != 0 {
				t.Fatalf("floor 1 west leaked after Spread: got %v, want 0", v)
			}
			if v, _ := isoMap.Sample(math3d.Vec3{X: 7.5, Y: 4, Z: 5}); v != 0 {
				t.Fatalf("floor 1 east leaked after Spread: got %v, want 0", v)
			}

			// Reachable LowestInRadius from Floor 0 must NEVER jump vertically to Floor 1!
			low, ok := isoMap.LowestInRadius(math3d.Vec3{X: 2.5, Y: 0, Z: 5}, 20, tactical3d.InfluenceQuery{
				Reachable: true,
			})
			if !ok || !(low.Pos.Y <= 0.5) {
				t.Fatalf("LowestInRadius(Reachable) jumped to Y=%v (sample=%+v), want Y=0", low.Pos.Y, low)
			}

			// Part B: Connected stacked floors via switchback ramp.
			var rampMap *tactical3d.NavInfluenceMap
			if tiledMode {
				rampMap = tactical3d.NewTiledNavInfluenceMap(buildTwoStoryTiledNavMesh(true))
			} else {
				rampMap = tactical3d.NewNavInfluenceMap(buildTwoStoryNavMesh(true))
			}
			rampMap.AddSource(tactical3d.InfluenceSource{
				Pos:      math3d.Vec3{X: 7.5, Y: 0, Z: 5}, // Floor 0 east (next to ramp entrance)
				Strength: 100,
			})
			rampMap.Update()
			// After 1 iteration, threat reaches Floor 0 west and lower ramp, NOT Floor 1 directly above!
			rampMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 1})
			if v, _ := rampMap.Sample(math3d.Vec3{X: 7.5, Y: 4, Z: 5}); v != 0 {
				t.Fatalf("floor 1 east received threat after 1 hop (vertical leak!): got %v, want 0", v)
			}
			if v, _ := rampMap.Sample(math3d.Vec3{X: 13, Y: 1, Z: 2}); !(v > 0) {
				t.Fatalf("lower ramp should receive threat after 1 hop, got %v", v)
			}

			// After 5 more iterations, threat climbs lower ramp -> landing -> upper ramp -> Floor 1 east -> Floor 1 west!
			rampMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 5})
			vRampLow, _ := rampMap.Sample(math3d.Vec3{X: 13, Y: 1, Z: 2})
			vLanding, _ := rampMap.Sample(math3d.Vec3{X: 18, Y: 2, Z: 5})
			vRampHigh, _ := rampMap.Sample(math3d.Vec3{X: 13, Y: 3, Z: 8})
			vF1East, _ := rampMap.Sample(math3d.Vec3{X: 7.5, Y: 4, Z: 5})
			vF1West, _ := rampMap.Sample(math3d.Vec3{X: 2.5, Y: 4, Z: 5})

			if !(vRampLow > vLanding && vLanding > vRampHigh && vRampHigh > vF1East && vF1East > vF1West && vF1West > 0) {
				t.Fatalf("expected monotone decay up the ramp: low=%v landing=%v high=%v f1E=%v f1W=%v",
					vRampLow, vLanding, vRampHigh, vF1East, vF1West)
			}
		})
	}
}

func TestNavInfluenceMapSourcesMomentumAlgebraAndFilter(t *testing.T) {
	mesh := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 4}, {X: 0, Y: 0, Z: 4}}, Flags: pathfind3d.NavFlagWalk},
		{Vertices: []math3d.Vec3{{X: 4, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 4}, {X: 4, Y: 0, Z: 4}}, Flags: pathfind3d.NavFlagWalk | pathfind3d.NavFlagDisabled},
		{Vertices: []math3d.Vec3{{X: 8, Y: 0, Z: 0}, {X: 12, Y: 0, Z: 0}, {X: 12, Y: 0, Z: 4}, {X: 8, Y: 0, Z: 4}}, Flags: pathfind3d.NavFlagWalk},
	}, -1)

	threat := tactical3d.NewNavInfluenceMap(mesh)
	id := threat.AddSource(tactical3d.InfluenceSource{
		Pos:         math3d.Vec3{X: 2, Y: 0, Z: 2},
		Strength:    10,
		Radius:      12,
		Falloff:     ai.FalloffExponential,
		FalloffRate: 0.25,
	})
	if threat.SourceCount() != 1 {
		t.Fatalf("SourceCount = %d, want 1", threat.SourceCount())
	}
	if _, ok := threat.Source(id); !ok {
		t.Fatalf("Source(%v) not found", id)
	}
	threat.Update()

	// Middle polygon (index 1) has NavFlagDisabled so DefaultNavFilter blocks stamping and spreading across it!
	if threat.PolygonValue(0) != 10 {
		t.Fatalf("poly 0 = %v, want 10", threat.PolygonValue(0))
	}
	if threat.PolygonValue(1) != 0 || threat.PolygonValue(2) != 0 {
		t.Fatalf("disabled bridge should block threat: poly1=%v poly2=%v", threat.PolygonValue(1), threat.PolygonValue(2))
	}

	// Open the door by clearing NavFlagDisabled -> Revision increments, map auto-resyncs!
	mesh.ClearPolygonFlags(1, pathfind3d.NavFlagDisabled)
	threat.Update()
	if !(threat.PolygonValue(1) > 0) || !(threat.PolygonValue(2) > 0) {
		t.Fatalf("after opening door, poly1=%v poly2=%v should be > 0", threat.PolygonValue(1), threat.PolygonValue(2))
	}

	// MoveSource + momentum decay check: remove source and spread with Momentum=0.5.
	before0 := threat.PolygonValue(0)
	if !threat.RemoveSource(id) {
		t.Fatalf("RemoveSource failed")
	}
	threat.Spread(tactical3d.SpreadOptions{Decay: 1.0, Momentum: 0.5, Iterations: 1})
	if !(math.Abs(float64(threat.PolygonValue(0)-before0*0.5)) <= 1e-4) {
		t.Fatalf("momentum decay poly0 = %v, want %v", threat.PolygonValue(0), before0*0.5)
	}

	// Weighted combinations & algebra with self-aliasing.
	friendly := tactical3d.NewNavInfluenceMap(mesh)
	enemy := tactical3d.NewNavInfluenceMap(mesh)
	friendly.SetPolygonValue(0, 8)
	friendly.SetPolygonValue(1, 4)
	friendly.SetPolygonValue(2, 2)
	enemy.SetPolygonValue(0, 2)
	enemy.SetPolygonValue(1, 6)
	enemy.SetPolygonValue(2, 10)

	control := tactical3d.NewNavInfluenceMap(mesh)
	control.Subtract(friendly, enemy) // [6, -2, -8]
	if control.PolygonValue(0) != 6 || control.PolygonValue(1) != -2 || control.PolygonValue(2) != -8 {
		t.Fatalf("Subtract = %v, want [6 -2 -8]", control.Values())
	}

	// Self-aliased Combine.
	control.Combine(
		tactical3d.WeightedMap{Map: control, Weight: 0.5},
		tactical3d.WeightedMap{Map: friendly, Weight: 1.0},
	) // [3+8=11, -1+4=3, -4+2=-2]
	if control.PolygonValue(0) != 11 || control.PolygonValue(1) != 3 || control.PolygonValue(2) != -2 {
		t.Fatalf("Combine aliased = %v, want [11 3 -2]", control.Values())
	}

	control.Normalize()
	if !(math.Abs(float64(control.PolygonValue(0)-1)) <= 1e-5) {
		t.Fatalf("Normalize max = %v, want 1", control.PolygonValue(0))
	}
	control.Abs()
	control.Clamp(0, 0.5)
	if control.PolygonValue(0) != 0.5 {
		t.Fatalf("Clamp = %v, want 0.5", control.PolygonValue(0))
	}

	hi, ok := enemy.Highest(pathfind3d.DefaultNavFilter())
	if !ok || hi.PolyIndex != 2 || hi.Value != 10 {
		t.Fatalf("Highest = (%+v, %v), want poly 2 val 10", hi, ok)
	}
	lo, ok := enemy.Lowest(pathfind3d.DefaultNavFilter())
	if !ok || lo.PolyIndex != 0 || lo.Value != 2 {
		t.Fatalf("Lowest = (%+v, %v), want poly 0 val 2", lo, ok)
	}
}

func TestNavInfluenceMapOffMeshDirectedAndTiledDynamicSync(t *testing.T) {
	tm := buildTwoStoryTiledNavMesh(false)
	// Add a one-way ledge drop from Floor 1 (Y=4) down to Floor 0 (Y=0).
	tm.AddOffMeshLink(pathfind3d.NavOffMeshLink{
		Start:         math3d.Vec3{X: 8, Y: 4, Z: 5},
		End:           math3d.Vec3{X: 8, Y: 0, Z: 5},
		Radius:        1.0,
		Bidirectional: false,
		Cost:          2.0,
	})

	imap := tactical3d.NewTiledNavInfluenceMap(tm)
	// Source on Floor 1: with IncludeOffMesh=false, does NOT reach Floor 0;
	// with IncludeOffMesh=true, flows DOWN the one-way drop to Floor 0.
	imap.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 7.5, Y: 4, Z: 5}, Strength: 50})
	imap.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2, IncludeOffMesh: false})
	if v, _ := imap.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); v != 0 {
		t.Fatalf("IncludeOffMesh=false leaked over drop link: got %v, want 0", v)
	}
	imap.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2, IncludeOffMesh: true})
	if v, _ := imap.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); !(v > 0) {
		t.Fatalf("IncludeOffMesh=true should propagate down drop link, got %v", v)
	}

	// Reverse direction: source on Floor 0 MUST NOT climb a one-way drop link back up to Floor 1!
	imap.ClearSources()
	imap.Clear()
	imap.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 7.5, Y: 0, Z: 5}, Strength: 50})
	imap.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 3, IncludeOffMesh: true})
	if v, _ := imap.Sample(math3d.Vec3{X: 7.5, Y: 4, Z: 5}); v != 0 {
		t.Fatalf("one-way drop link propagated backwards upward: got %v, want 0", v)
	}

	// Add a new tile dynamically: NavInfluenceMap auto-syncs on Revision change!
	prevCount := imap.PolygonCount()
	tm.BakeTile(world3d.ChunkCoord{X: 1, Z: 0}, []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 10, Y: 0, Z: 0}, {X: 20, Y: 0, Z: 0}, {X: 20, Y: 0, Z: 10}, {X: 10, Y: 0, Z: 10}}},
	})
	if imap.PolygonCount() != prevCount+1 {
		t.Fatalf("PolygonCount after adding tile = %d, want %d", imap.PolygonCount(), prevCount+1)
	}
	imap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 2})
	if v, ok := imap.Sample(math3d.Vec3{X: 15, Y: 0, Z: 5}); !ok || !(v > 0) {
		t.Fatalf("newly added tile should receive diffused threat, got (%v, %v)", v, ok)
	}
}

func TestGeneratorsStackedFloorsAndDeduplication(t *testing.T) {
	mesh := buildTwoStoryNavMesh(false)
	tiled := buildTwoStoryTiledNavMesh(false)
	ctx := tactical3d.Context{QuerierPos: math3d.Vec3{X: 5, Y: 0, Z: 5}}

	// 1. NavMesh3DGenerator with Spacing=5 on stacked floors (Y=0 and Y=4), where X=5 is a shared edge!
	for _, tiledMode := range []bool{false, true} {
		gen := &tactical3d.NavMesh3DGenerator{Spacing: 5}
		if tiledMode {
			gen.TiledMesh = tiled
		} else {
			gen.NavMesh = mesh
		}
		cands := gen.Generate(ctx, nil)
		// Each floor covers [0..10]x[0..10] at spacing 5 => 3x3 = 9 unique XZ points per floor => 18 total.
		if len(cands) != 18 {
			t.Fatalf("tiled=%v NavMesh3DGenerator(Spacing=5) produced %d candidates, want 18", tiledMode, len(cands))
		}
		lowCount, highCount := 0, 0
		for _, c := range cands {
			if c.Pos.Y < 1 {
				lowCount++
			} else if c.Pos.Y > 3 {
				highCount++
			}
		}
		if lowCount != 9 || highCount != 9 {
			t.Fatalf("tiled=%v stacked floor counts = (%d, %d), want (9, 9)", tiledMode, lowCount, highCount)
		}
	}

	// 2. GridGenerator with ProjectAllFloors=true on both static and tiled meshes.
	for _, tiledMode := range []bool{false, true} {
		gg := &tactical3d.GridGenerator{
			HalfExtentX:      2,
			HalfExtentZ:      2,
			Spacing:          2,
			ProjectAllFloors: true,
			ProjectionExtent: math3d.Vec3{X: 1, Y: 10, Z: 1},
		}
		if tiledMode {
			gg.TiledMesh = tiled
		} else {
			gg.NavMesh = mesh
		}
		cands := gg.Generate(ctx, nil)
		// 3x3 XZ grid x 2 floors = 18 candidates.
		if len(cands) != 18 {
			t.Fatalf("tiled=%v GridGenerator(ProjectAllFloors) = %d, want 18", tiledMode, len(cands))
		}
	}

	// 3. RingGenerator projecting onto static NavMesh & TiledNavMesh.
	for _, tiledMode := range []bool{false, true} {
		rg := &tactical3d.RingGenerator{
			Center:        ai.OriginCustom,
			CustomCenter:  math3d.Vec3{X: 5, Y: 4, Z: 5},
			OuterRadius:   3,
			PointsPerRing: 8,
			FaceCenter:    true,
		}
		if tiledMode {
			rg.TiledMesh = tiled
		} else {
			rg.NavMesh = mesh
		}
		cands := rg.Generate(ctx, nil)
		if len(cands) != 8 {
			t.Fatalf("tiled=%v RingGenerator = %d, want 8", tiledMode, len(cands))
		}
		for _, c := range cands {
			if !(math.Abs(float64(c.Pos.Y-4)) <= 1e-3) {
				t.Fatalf("RingGenerator snapped to wrong floor Y=%v, want 4", c.Pos.Y)
			}
		}
	}

	// 4. CoverPointsFrom2D integration with cover3d.FromWorld.
	w := physics3d.NewWorld()
	crate := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 0.6, Z: 0.5}}),
		physics3d.Vec3{X: 4, Y: 4.6, Z: 4},
	)
	crate.Tag = "cover.crate"
	w.AddBody(crate)
	pts2D := cover3d.FromWorld(w, cover3d.Options{Spacing: 1, Standoff: 0.5})
	pts3D := tactical3d.CoverPointsFrom2D(pts2D)
	if len(pts3D) == 0 || !(math.Abs(float64(pts3D[0].Pos.Y-4)) <= 1e-3) || !pts3D[0].HasTag("cover") {
		t.Fatalf("CoverPointsFrom2D unexpected result: %+v", pts3D)
	}
}

func TestPointReservations3DStackedFloorsAndLifecycle(t *testing.T) {
	res := tactical3d.NewPointReservations(ai.ReservationConfig{
		MinSeparation:  2.0,
		DefaultTimeout: 1 * time.Second,
	})

	// Agent 1 claims (5, 0, 5) on ground floor.
	if !res.ReservePos(1, math3d.Vec3{X: 5, Y: 0, Z: 5}, 0) {
		t.Fatalf("agent 1 reserve failed")
	}
	// Agent 2 at (5.5, 0, 5) on same floor is within MinSeparation=2.0 -> rejected.
	if res.ReservePos(2, math3d.Vec3{X: 5.5, Y: 0, Z: 5}, 0) {
		t.Fatalf("agent 2 within 2m on same floor should conflict")
	}
	// Agent 2 at (5, 4, 5) directly above on floor 2 is 4m away >= 2.0 -> allowed!
	if !res.ReservePos(2, math3d.Vec3{X: 5, Y: 4, Z: 5}, 2*time.Second) {
		t.Fatalf("agent 2 on upper floor directly above should NOT conflict")
	}
	if res.Count() != 2 {
		t.Fatalf("Count = %d, want 2", res.Count())
	}

	// Step 1s: agent 1 expires, agent 2 remains with 1s left.
	res.Step(1 * time.Second)
	if res.Count() != 1 {
		t.Fatalf("Count after 1s = %d, want 1", res.Count())
	}
	if _, ok := res.Get(1); ok {
		t.Fatalf("agent 1 should have expired")
	}
	if r2, ok := res.Get(2); !ok || r2.Remaining != 1*time.Second {
		t.Fatalf("agent 2 = (%+v, %v), want 1s remaining", r2, ok)
	}

	res.Refresh(2, 3*time.Second)
	res.Step(2 * time.Second)
	if res.Count() != 1 {
		t.Fatalf("refreshed agent 2 should still be active")
	}
	if !res.Release(2) || res.Count() != 0 {
		t.Fatalf("Release failed")
	}
}

func TestTimeSlicedBudgetedEvaluationMatchesUnlimitedRun(t *testing.T) {
	mesh := buildTwoStoryNavMesh(true)
	threat := tactical3d.NewNavInfluenceMap(mesh)
	threat.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 2.5, Y: 0, Z: 5}, Strength: 10})
	threat.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 3})

	gen := &tactical3d.NavMesh3DGenerator{NavMesh: mesh, Spacing: 3}
	losFn := func(from, to math3d.Vec3) bool { return from.Y >= 2.0 || from.X > 6.0 }

	makeQuery := func() *tactical3d.Query {
		return tactical3d.NewQuery(
			[]tactical3d.Generator{gen},
			&tactical3d.DistanceTest{To: ai.OriginQuerier, Mode: tactical3d.Distance3D, Weight: 1.0, Invert: true},
			&tactical3d.ElevationTest{RelativeTo: ai.OriginTarget, Weight: 1.5},
			&tactical3d.InfluenceTest{Map: threat, Weight: 1.0, Invert: true},
			&tactical3d.LOSTest{LOS: losFn, WantClear: true, Weight: 2.0},
			&tactical3d.PathDistanceTest{NavMesh: mesh, Weight: 2.0, Invert: true},
		)
	}

	ctx := tactical3d.Context{
		QuerierID:  7,
		QuerierPos: math3d.Vec3{X: 8, Y: 0, Z: 2},
		TargetPos:  math3d.Vec3{X: 2, Y: 0, Z: 5},
	}

	// Reference unlimited synchronous run.
	refQ := makeQuery()
	refResults := refQ.Run(ctx)
	if len(refResults) == 0 {
		t.Fatalf("expected non-empty reference results")
	}

	// Time-sliced run capped to 3 raycasts and 2 path queries per frame!
	slicedQ := makeQuery()
	budget := ai.NewQueryBudget(3, 2)
	slicedQ.Start(ctx)
	frames := 0
	for !slicedQ.Done() {
		budget.Reset()
		slicedQ.Step(budget)
		if budget.RaycastsUsed() > 3 || budget.PathQueriesUsed() > 2 {
			t.Fatalf("frame %d exceeded budget: raycasts=%d paths=%d", frames, budget.RaycastsUsed(), budget.PathQueriesUsed())
		}
		frames++
		if frames > 200 {
			t.Fatalf("time-sliced query did not converge")
		}
	}
	if frames < 3 {
		t.Fatalf("expected multi-frame time slicing, finished in %d frames", frames)
	}

	got := slicedQ.ResultsInto(nil)
	if len(got) != len(refResults) {
		t.Fatalf("sliced len=%d != ref len=%d", len(got), len(refResults))
	}
	for i := range got {
		if got[i].Pos != refResults[i].Pos || !(math.Abs(got[i].Score-refResults[i].Score) <= 1e-9) {
			t.Fatalf("candidate[%d] mismatch: sliced=(%v, %v) ref=(%v, %v)",
				i, got[i].Pos, got[i].Score, refResults[i].Pos, refResults[i].Score)
		}
	}

	// Verify ReserveBest falls through when #1 was claimed while time-slicing.
	res := tactical3d.NewPointReservations(ai.ReservationConfig{MinSeparation: 0.5})
	res.ReservePos(99, got[0].Pos, 5*time.Second)
	ctx.Reservations = res
	picked, ok := slicedQ.ReserveBest(ctx, 5*time.Second)
	if !ok || picked.Pos == got[0].Pos || picked.Pos != got[1].Pos {
		t.Fatalf("ReserveBest = (%v, %v), want fallback to #2 (%v)", picked.Pos, ok, got[1].Pos)
	}
}

func TestZeroAllocHotPaths(t *testing.T) {
	mesh := buildTwoStoryNavMesh(true)
	tiled := buildTwoStoryTiledNavMesh(true)

	imap := tactical3d.NewNavInfluenceMap(mesh)
	srcID := imap.AddSource(tactical3d.InfluenceSource{
		Pos:      math3d.Vec3{X: 2.5, Y: 0, Z: 5},
		Strength: 10,
		Radius:   8,
	})
	imap.Update()
	imap.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2})

	imap2 := tactical3d.NewNavInfluenceMap(mesh)
	imap2.Fill(2)
	combined := tactical3d.NewNavInfluenceMap(mesh)
	combined.Combine(
		tactical3d.WeightedMap{Map: imap, Weight: 1},
		tactical3d.WeightedMap{Map: imap2, Weight: -0.5},
	)

	// Warm-up influence map operations.
	_, _ = imap.HighestInRadius(math3d.Vec3{X: 2.5, Y: 0, Z: 5}, 15, tactical3d.InfluenceQuery{Reachable: true})
	_, _ = imap.LowestInRadius(math3d.Vec3{X: 2.5, Y: 0, Z: 5}, 15, tactical3d.InfluenceQuery{Reachable: true})

	allocsInf := testing.AllocsPerRun(50, func() {
		imap.MoveSource(srcID, math3d.Vec3{X: 7.5, Y: 0, Z: 5})
		imap.Update()
		imap.MoveSource(srcID, math3d.Vec3{X: 2.5, Y: 0, Z: 5})
		imap.Spread(tactical3d.SpreadOptions{Decay: 0.1, Momentum: 0.2, Iterations: 2})
		combined.Add(imap, imap2)
		_, _ = imap.Sample(math3d.Vec3{X: 2.5, Y: 0, Z: 5})
		_, _ = imap.HighestInRadius(math3d.Vec3{X: 2.5, Y: 0, Z: 5}, 15, tactical3d.InfluenceQuery{Reachable: true})
		_, _ = imap.LowestInRadius(math3d.Vec3{X: 2.5, Y: 0, Z: 5}, 15, tactical3d.InfluenceQuery{Reachable: true})
	})
	if allocsInf != 0 {
		t.Fatalf("NavInfluenceMap hot path allocs/op = %v, want 0", allocsInf)
	}

	// Static NavMesh EQS query zero-alloc check (including spaced NavMesh3DGenerator).
	res := tactical3d.NewPointReservations(ai.ReservationConfig{MinSeparation: 1.0, DefaultTimeout: 2 * time.Second})
	budget := ai.NewQueryBudget(32, 32)
	qStatic := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.NavMesh3DGenerator{NavMesh: mesh, Spacing: 4}},
		&tactical3d.DistanceTest{Weight: 1.0, Invert: true},
		&tactical3d.ElevationTest{Weight: 1.0},
		&tactical3d.InfluenceTest{Map: imap, Weight: 1.0, Invert: true},
		&tactical3d.LOSTest{LOS: func(a, b math3d.Vec3) bool { return true }, WantClear: true, Weight: 1.0},
		&tactical3d.PathDistanceTest{NavMesh: mesh, Weight: 1.0, Invert: true},
	)
	ctx := tactical3d.Context{
		QuerierID:    1,
		QuerierPos:   math3d.Vec3{X: 2.5, Y: 0, Z: 5},
		TargetPos:    math3d.Vec3{X: 7.5, Y: 4, Z: 5},
		Reservations: res,
		Budget:       budget,
	}
	var dst []tactical3d.Candidate
	dst = qStatic.RunInto(dst, ctx)
	_, _ = qStatic.RunAndReserve(ctx, time.Second)
	allocsStatic := testing.AllocsPerRun(50, func() {
		budget.Reset()
		res.Step(16 * time.Millisecond)
		dst = qStatic.RunInto(dst, ctx)
		_, _ = qStatic.Best(ctx)
	})
	if allocsStatic != 0 {
		t.Fatalf("static Query hot path allocs/op = %v, want 0", allocsStatic)
	}

	// TiledNavMesh EQS query zero-alloc check (including spaced NavMesh3DGenerator).
	qTiled := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.NavMesh3DGenerator{TiledMesh: tiled, Spacing: 4}},
		&tactical3d.DistanceTest{Weight: 1.0, Invert: true},
		&tactical3d.PathDistanceTest{TiledMesh: tiled, Weight: 1.0, Invert: true},
	)
	dst = qTiled.RunInto(dst, ctx)
	allocsTiled := testing.AllocsPerRun(50, func() {
		budget.Reset()
		dst = qTiled.RunInto(dst, ctx)
		_, _ = qTiled.Best(ctx)
	})
	if allocsTiled != 0 {
		t.Fatalf("tiled Query hot path allocs/op = %v, want 0", allocsTiled)
	}
}

func TestAllTestsModesAndEdgeCases(t *testing.T) {
	covers := []tactical3d.CoverPoint{
		{ID: 1, Pos: math3d.Vec3{X: 0, Y: 0, Z: 0}, Facing: math3d.Vec3{Z: 1}, Height: ai.CoverHalf, Tags: []string{"cover.low"}},
		{ID: 2, Pos: math3d.Vec3{X: 5, Y: 3, Z: 0}, Facing: math3d.Vec3{X: -1}, Height: ai.CoverFull, Tags: []string{"cover.flank"}},
		{ID: 3, Pos: math3d.Vec3{X: 0, Y: 6, Z: 10}, Facing: math3d.Vec3{Z: -1}, Height: ai.CoverFull, Tags: []string{"cover.high"}},
	}

	ctx := tactical3d.Context{
		QuerierID:  1,
		QuerierPos: math3d.Vec3{X: 0, Y: 0, Z: 0},
		QuerierDir: math3d.Vec3{X: 1, Y: 0, Z: 0},
		TargetPos:  math3d.Vec3{X: 0, Y: 0, Z: 5},
		TargetDir:  math3d.Vec3{Z: -1},
	}

	// DotFlank + Absolute + Invert picks perpendicular side flank (ID 2 at (5,3,0) vs target (0,0,5) looking -Z).
	qFlank := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.CoverPointGenerator{Points: covers}},
		&tactical3d.DotTest{
			Mode:           tactical3d.DotFlank,
			HorizontalOnly: true,
			Absolute:       true,
			Weight:         2.0,
			Invert:         true,
		},
		&tactical3d.CoverHeightTest{MinHeight: ai.CoverFull, Prefer: ai.CoverFull, Weight: 1.0},
	)
	bestFlank, ok := qFlank.Best(ctx)
	if !ok || bestFlank.CoverID != 2 {
		t.Fatalf("DotFlank best = (%d, %v), want CoverID 2", bestFlank.CoverID, ok)
	}

	// DistanceXZ vs DistanceVertical vs ElevationAbsDiff vs CustomTest.
	qElev := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.CoverPointGenerator{Points: covers}},
		&tactical3d.DistanceTest{Mode: tactical3d.DistanceXZ, To: ai.OriginQuerier, Filter: ai.AtMost(12), Weight: 0.5, Invert: true},
		&tactical3d.ElevationTest{Mode: tactical3d.ElevationAbsolute, Filter: ai.AtLeast(5.0), Weight: 2.0},
		&tactical3d.CustomTest{
			Eval: func(_ tactical3d.Context, c tactical3d.Candidate) (float64, bool) {
				return float64(c.Pos.Y), true
			},
			Weight: 1.0,
		},
	)
	bestHigh, ok := qElev.Best(ctx)
	if !ok || bestHigh.CoverID != 3 {
		t.Fatalf("ElevationAbsolute best = (%d, %v), want CoverID 3", bestHigh.CoverID, ok)
	}

	// PathDistanceTest with NavFilter excluding a tagged hazard area.
	const areaHazard pathfind3d.NavArea = 2
	mesh := pathfind3d.BuildNavMeshWithAreas([]pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 4}, {X: 0, Y: 0, Z: 4}}, Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
		{Vertices: []math3d.Vec3{{X: 4, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 4}, {X: 4, Y: 0, Z: 4}}, Area: areaHazard, Flags: pathfind3d.NavFlagWalk},
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 4}, {X: 4, Y: 0, Z: 4}, {X: 4, Y: 0, Z: 8}, {X: 0, Y: 0, Z: 8}}, Area: pathfind3d.NavAreaDefault, Flags: pathfind3d.NavFlagWalk},
	}, -1)
	safeFilter := pathfind3d.DefaultNavFilter()
	safeFilter.ExcludedAreas = map[pathfind3d.NavArea]bool{areaHazard: true}

	qFilter := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.CoverPointGenerator{
			Points: []tactical3d.CoverPoint{
				{ID: 10, Pos: math3d.Vec3{X: 6, Y: 0, Z: 2}}, // inside hazard area
				{ID: 11, Pos: math3d.Vec3{X: 2, Y: 0, Z: 6}}, // safe area
			},
		}},
		&tactical3d.PathDistanceTest{
			NavMesh:   mesh,
			NavFilter: safeFilter,
			Weight:    1.0,
			Invert:    true,
		},
	)
	bestSafe, ok := qFilter.Best(tactical3d.Context{QuerierPos: math3d.Vec3{X: 2, Y: 0, Z: 2}})
	if !ok || bestSafe.CoverID != 11 {
		t.Fatalf("NavFilter PathDistanceTest best = (%d, %v), want safe CoverID 11", bestSafe.CoverID, ok)
	}

	// Nil safety and NaN/Inf resilience.
	var nilQuery *tactical3d.Query
	if _, ok := nilQuery.Best(ctx); ok || !nilQuery.Done() {
		t.Fatalf("nil Query should return false/done")
	}
	var nilRes *tactical3d.PointReservations
	if nilRes.ReservePos(1, math3d.Vec3{}, 0) || nilRes.Count() != 0 {
		t.Fatalf("nil PointReservations should be no-op")
	}
	var nilMap *tactical3d.NavInfluenceMap
	if nilMap.PolygonCount() != 0 {
		t.Fatalf("nil NavInfluenceMap should have 0 polygons")
	}
	nan := float32(math.NaN())
	if nilRes.IsReservedByOther(1, 0, math3d.Vec3{X: nan}) {
		t.Fatalf("nil IsReservedByOther should be false")
	}
}

type staticCandGen struct {
	cands []tactical3d.Candidate
}

func (g staticCandGen) Generate(_ tactical3d.Context, dst []tactical3d.Candidate) []tactical3d.Candidate {
	return append(dst, g.cands...)
}

func TestRegressionReviewFixes(t *testing.T) {
	// 1. Zero-value Candidate.PolyIndex (0) and cross-mesh Candidate in InfluenceTest.
	meshA := buildTwoStoryNavMesh(false)
	meshB := buildTwoStoryNavMesh(false)
	mapA := tactical3d.NewNavInfluenceMap(meshA)
	// Poly 0 is Floor 0 west (2.5,0,5); Poly 2 is Floor 1 west (2.5,4,5).
	mapA.SetPolygonValue(0, 100)
	mapA.SetPolygonValue(2, 1)

	// Custom generator emits zero-value Candidates (PolyIndex == 0!) sitting on Floor 1 (poly 2) and Floor 0 (poly 0).
	qZero := tactical3d.NewQuery(
		[]tactical3d.Generator{staticCandGen{cands: []tactical3d.Candidate{
			{Pos: math3d.Vec3{X: 2.5, Y: 0, Z: 5}}, // zero PolyIndex=0, truly on poly 0 (val 100)
			{Pos: math3d.Vec3{X: 2.5, Y: 4, Z: 5}}, // zero PolyIndex=0, truly on poly 2 (val 1)
		}}},
		&tactical3d.InfluenceTest{Map: mapA, Weight: 1.0, Invert: true},
	)
	bestZero, ok := qZero.Best(tactical3d.Context{})
	if !ok || bestZero.Pos.Y != 4 {
		t.Fatalf("zero-value Candidate.PolyIndex mis-indexed poly 0: best=%+v ok=%v, want Y=4", bestZero, ok)
	}

	// Cross-mesh Candidate: generated from meshB (different polygon ordering), evaluated on mapA.
	meshRev := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 0}, {X: 5, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}}, // poly 0 in meshRev is Y=4!
		{{X: 0, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}}, // poly 1 in meshRev is Y=0!
	}, -1)
	_ = meshB
	qCross := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.NavMesh3DGenerator{NavMesh: meshRev}},
		&tactical3d.InfluenceTest{Map: mapA, Weight: 1.0, Invert: true},
	)
	bestCross, ok := qCross.Best(tactical3d.Context{})
	if !ok || bestCross.Pos.Y != 4 {
		t.Fatalf("cross-mesh Candidate mis-indexed mapA: best=%+v ok=%v, want Y=4", bestCross, ok)
	}

	// 2. Off-mesh link NavFilter bug: walk-only filter must NOT traverse jump-only or excluded-area off-mesh links.
	const areaJump pathfind3d.NavArea = 5
	walkOnly := pathfind3d.NavFilter{
		IncludeFlags: pathfind3d.NavFlagWalk,
		ExcludeFlags: pathfind3d.NavFlagDisabled,
	}
	allowJump := pathfind3d.NavFilter{
		IncludeFlags: pathfind3d.NavFlagWalk | pathfind3d.NavFlagJump,
		ExcludeFlags: pathfind3d.NavFlagDisabled,
	}
	excludeJumpArea := pathfind3d.NavFilter{
		IncludeFlags:  pathfind3d.NavFlagAll,
		ExcludeFlags:  pathfind3d.NavFlagDisabled,
		ExcludedAreas: map[pathfind3d.NavArea]bool{areaJump: true},
	}

	for _, tiledMode := range []bool{false, true} {
		var om *tactical3d.NavInfluenceMap
		link := pathfind3d.NavOffMeshLink{
			Start:         math3d.Vec3{X: 7.5, Y: 4, Z: 5},
			End:           math3d.Vec3{X: 7.5, Y: 0, Z: 5},
			Radius:        1.0,
			Bidirectional: false,
			Area:          areaJump,
			Flags:         uint32(pathfind3d.NavFlagJump),
			Cost:          2.0,
		}
		if tiledMode {
			tm := buildTwoStoryTiledNavMesh(false)
			tm.AddOffMeshLink(link)
			om = tactical3d.NewTiledNavInfluenceMap(tm)
		} else {
			nm := buildTwoStoryNavMesh(false)
			nm.AddOffMeshLink(link)
			om = tactical3d.NewNavInfluenceMap(nm)
		}

		// Stamp + Spread under walkOnly must NOT cross jump-only off-mesh link!
		om.AddSource(tactical3d.InfluenceSource{
			Pos:            math3d.Vec3{X: 7.5, Y: 4, Z: 5},
			Strength:       50,
			Radius:         10,
			Filter:         walkOnly,
			IncludeOffMesh: true,
		})
		om.Update()
		if v, _ := om.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); v != 0 {
			t.Fatalf("tiled=%v walkOnly stamp crossed jump-only off-mesh link: got %v, want 0", tiledMode, v)
		}
		om.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2, Filter: walkOnly, IncludeOffMesh: true})
		if v, _ := om.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); v != 0 {
			t.Fatalf("tiled=%v walkOnly spread crossed jump-only off-mesh link: got %v, want 0", tiledMode, v)
		}
		// Excluded area must also block off-mesh traversal even when flags match!
		om.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2, Filter: excludeJumpArea, IncludeOffMesh: true})
		if v, _ := om.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); v != 0 {
			t.Fatalf("tiled=%v excluded-area spread crossed off-mesh link: got %v, want 0", tiledMode, v)
		}
		// Reachable query under walkOnly must stay on Y=4!
		lowWalk, ok := om.LowestInRadius(math3d.Vec3{X: 7.5, Y: 4, Z: 5}, 20, tactical3d.InfluenceQuery{
			Filter:         walkOnly,
			Reachable:      true,
			IncludeOffMesh: true,
		})
		if !ok || !(lowWalk.Pos.Y >= 3) {
			t.Fatalf("tiled=%v walkOnly LowestInRadius jumped off-mesh to %+v", tiledMode, lowWalk)
		}
		// With allowJump, Spread DOES cross the jump link!
		om.Spread(tactical3d.SpreadOptions{Decay: 0.1, Iterations: 2, Filter: allowJump, IncludeOffMesh: true})
		if v, _ := om.Sample(math3d.Vec3{X: 7.5, Y: 0, Z: 5}); !(v > 0) {
			t.Fatalf("tiled=%v allowJump spread should cross jump link, got %v", tiledMode, v)
		}
	}

	// 3. Cross-mesh NavPolyRef collision in NavInfluenceMap.valueForNode (Combine / Add).
	tm1 := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 10, MaxSlopeRad: -1})
	tm1.BakeTile(world3d.ChunkCoord{X: 0, Z: 0}, []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 10}, {X: 0, Y: 0, Z: 10}}},
	})
	tm2 := pathfind3d.NewTiledNavMesh(pathfind3d.TiledNavMeshConfig{TileSize: 10, MaxSlopeRad: -1})
	// Same Tile(0,0), Poly:0, Salt:1, but at Y=4 instead of Y=0!
	tm2.BakeTile(world3d.ChunkCoord{X: 0, Z: 0}, []pathfind3d.NavPolygonInput{
		{Vertices: []math3d.Vec3{{X: 0, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 10}, {X: 0, Y: 4, Z: 10}}},
	})
	im1 := tactical3d.NewTiledNavInfluenceMap(tm1)
	im2 := tactical3d.NewTiledNavInfluenceMap(tm2)
	im1.Fill(10)
	im2.Fill(99)
	im1.Add(im1, im2)
	// Because tm2 has NO polygon at Y=0, cross-mesh Add must sample 0 (not collide on PolyRef (0,0,0,salt=1) and add 99!).
	if got := im1.PolygonValue(0); got != 10 {
		t.Fatalf("cross-mesh NavPolyRef collision in Add: got %v, want 10", got)
	}

	// 4. Non-finite (NaN / Inf) center guard across all 4 generators.
	nanVec := math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0}
	infVec := math3d.Vec3{X: float32(math.Inf(1)), Y: 0, Z: 0}
	for _, badCenter := range []math3d.Vec3{nanVec, infVec} {
		badCtx := tactical3d.Context{QuerierPos: badCenter, TargetPos: badCenter}
		if got := (&tactical3d.CoverPointGenerator{
			Points:    []tactical3d.CoverPoint{{ID: 1, Pos: math3d.Vec3{X: 1, Y: 0, Z: 1}}},
			MaxRadius: 5,
		}).Generate(badCtx, nil); len(got) != 0 {
			t.Fatalf("CoverPointGenerator accepted non-finite center %v: got %d", badCenter, len(got))
		}
		if got := (&tactical3d.RingGenerator{OuterRadius: 3, PointsPerRing: 4}).Generate(badCtx, nil); len(got) != 0 {
			t.Fatalf("RingGenerator accepted non-finite center %v: got %d", badCenter, len(got))
		}
		if got := (&tactical3d.GridGenerator{HalfExtentX: 2, HalfExtentZ: 2, Spacing: 1}).Generate(badCtx, nil); len(got) != 0 {
			t.Fatalf("GridGenerator accepted non-finite center %v: got %d", badCenter, len(got))
		}
		if got := (&tactical3d.NavMesh3DGenerator{NavMesh: meshA, MaxRadius: 5, Spacing: 2}).Generate(badCtx, nil); len(got) != 0 {
			t.Fatalf("NavMesh3DGenerator accepted non-finite center %v: got %d", badCenter, len(got))
		}
	}

	// 5. Stale InfluenceSourceID after ClearSources + AddSource must not alias.
	staleID := mapA.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 2.5, Y: 0, Z: 5}, Strength: 10})
	mapA.ClearSources()
	freshID := mapA.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 7.5, Y: 0, Z: 5}, Strength: 20})
	if staleID == freshID {
		t.Fatalf("ClearSources reissued identical InfluenceSourceID %v", freshID)
	}
	if _, ok := mapA.Source(staleID); ok {
		t.Fatalf("staleID matched newly added source after ClearSources")
	}
	if mapA.MoveSource(staleID, math3d.Vec3{}) || mapA.RemoveSource(staleID) {
		t.Fatalf("staleID mutated newly added source after ClearSources")
	}
	if mapA.SourceCount() != 1 {
		t.Fatalf("SourceCount = %d, want 1", mapA.SourceCount())
	}

	// 6. Clamp with NaN bounds must be a safe no-op.
	mapA.Fill(5)
	mapA.Clamp(float32(math.NaN()), 10)
	mapA.Clamp(0, float32(math.NaN()))
	if mapA.PolygonValue(0) != 5 {
		t.Fatalf("Clamp with NaN altered value to %v, want 5", mapA.PolygonValue(0))
	}

	// 7. TiledNavMesh RemoveTile, RebuildTile, and AddObstacle (carve & mark) resync on NavInfluenceMap.
	tmDyn := buildTwoStoryTiledNavMesh(true)
	dynMap := tactical3d.NewTiledNavInfluenceMap(tmDyn)
	dynMap.AddSource(tactical3d.InfluenceSource{Pos: math3d.Vec3{X: 7.5, Y: 0, Z: 5}, Strength: 50})
	dynMap.Update()
	dynMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 2})
	if v, ok := dynMap.Sample(math3d.Vec3{X: 13, Y: 1, Z: 2}); !ok || !(v > 0) {
		t.Fatalf("ramp tile should have influence before RemoveTile, got (%v, %v)", v, ok)
	}
	// RemoveTile (1,0) drops ramp polygons cleanly.
	tmDyn.RemoveTile(world3d.ChunkCoord{X: 1, Z: 0})
	if _, ok := dynMap.Sample(math3d.Vec3{X: 13, Y: 1, Z: 2}); ok {
		t.Fatalf("removed tile should no longer sample")
	}
	// AddObstacle (carve) splits/carves floor 0 and triggers revision resync.
	obsID, ok := tmDyn.AddObstacle(pathfind3d.NavBoxObstacle(
		math3d.Vec3{X: 4, Y: -1, Z: 0},
		math3d.Vec3{X: 6, Y: 1, Z: 10},
	))
	if !ok {
		t.Fatalf("AddObstacle failed")
	}
	dynMap.Update()
	dynMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 4})
	// Floor 0 west (2.5,0,5) is now carved off from Floor 0 east (7.5,0,5) -> 0 threat!
	if v, ok := dynMap.Sample(math3d.Vec3{X: 2.5, Y: 0, Z: 5}); !ok || v != 0 {
		t.Fatalf("carved wall should block spread to west half: got (%v, %v), want (0, true)", v, ok)
	}
	// Remove obstacle + RebuildTile restores connectivity.
	tmDyn.RemoveObstacle(obsID)
	tmDyn.RebuildTile(world3d.ChunkCoord{X: 0, Z: 0})
	dynMap.Update()
	dynMap.Spread(tactical3d.SpreadOptions{Decay: 0.05, Iterations: 2})
	if v, ok := dynMap.Sample(math3d.Vec3{X: 2.5, Y: 0, Z: 5}); !ok || !(v > 0) {
		t.Fatalf("after obstacle removal + RebuildTile, west half should receive threat: got (%v, %v)", v, ok)
	}

	// 8. NaN/Inf/zero/negative weights and deterministic tie-breaking in Query.
	qWeights := tactical3d.NewQuery(
		[]tactical3d.Generator{staticCandGen{cands: []tactical3d.Candidate{
			{Pos: math3d.Vec3{X: 2, Y: 0, Z: 0}, CoverID: 5},
			{Pos: math3d.Vec3{X: 1, Y: 0, Z: 0}, CoverID: 2},
			{Pos: math3d.Vec3{X: 0, Y: 0, Z: 0}, CoverID: 5},
		}}},
		&tactical3d.DistanceTest{Weight: math.NaN()},
		&tactical3d.DistanceTest{Weight: math.Inf(1)},
		&tactical3d.DistanceTest{Weight: 0},
		&tactical3d.DistanceTest{Weight: -1.0, Purpose: ai.TestScoreOnly},
	)
	resW := qWeights.Run(tactical3d.Context{QuerierPos: math3d.Vec3{X: 0, Y: 0, Z: 0}})
	if len(resW) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(resW))
	}
	// With Weight: -1.0 and dists [0, 1, 2], normalized [0, 0.5, 1] => scores [0, -0.5, -1.0],
	// so X=0 (score 0) wins, then X=1 (-0.5), then X=2 (-1.0), and no NaN scores.
	if resW[0].Pos.X != 0 || resW[1].Pos.X != 1 || resW[2].Pos.X != 2 || math.IsNaN(resW[0].Score) {
		t.Fatalf("unexpected negative/NaN/Inf weight ordering: %+v", resW)
	}
	// Exact tie-breaking: equal scores break by CoverID, then Pos.Y, Pos.Z, Pos.X.
	qTie := tactical3d.NewQuery(
		[]tactical3d.Generator{staticCandGen{cands: []tactical3d.Candidate{
			{Pos: math3d.Vec3{X: 5, Y: 2, Z: 0}, CoverID: 3},
			{Pos: math3d.Vec3{X: 1, Y: 0, Z: 0}, CoverID: 3},
			{Pos: math3d.Vec3{X: 9, Y: 9, Z: 9}, CoverID: 1},
		}}},
	)
	ties := qTie.Run(tactical3d.Context{})
	if ties[0].CoverID != 1 || ties[1].Pos.Y != 0 || ties[2].Pos.Y != 2 {
		t.Fatalf("tie-breaking order wrong: %+v", ties)
	}
}
