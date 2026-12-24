package navbake3d_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func addStaticBox(w *physics3d.World, minPt, maxPt physics3d.Vec3) {
	w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.BoxFromMinMax(minPt, maxPt)), physics3d.Vec3{}))
}

func TestMeshTiledNavMeshPreservesBakedLinks(t *testing.T) {
	w := physics3d.NewWorld()
	// Upper platform [0, 8]x[0, 8] at top y=3, lower floor [12, 20]x[0, 8] at top y=0.
	addStaticBox(w, physics3d.Vec3{X: 0, Y: 2, Z: 0}, physics3d.Vec3{X: 8, Y: 3, Z: 8})
	addStaticBox(w, physics3d.Vec3{X: 12, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 8})

	var g navbake3d.Geometry
	g.AddPhysicsWorld(w, navbake3d.LayerAll)
	g.AddOffMeshLink(navbake3d.OffMeshLink{
		ID:            11,
		Start:         navbake3d.Point{6.8, 3, 4},
		End:           navbake3d.Point{13.2, 0, 4},
		Radius:        0.8,
		Bidirectional: false,
		Area:          pathfind3d.NavAreaJump,
		Flags:         uint32(pathfind3d.NavFlagJump),
		UserData:      "baked_drop",
	})

	f, err := navbake3d.Bake(&g, navbake3d.Settings{CellSize: 0.25, CellHeight: 0.2}, []navbake3d.AgentType{
		{Name: "humanoid", Radius: 0.4, Height: 1.8, MaxClimb: 0.5},
	})
	if err != nil {
		t.Fatalf("Bake: %v", err)
	}
	encoded, err := navbake3d.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := navbake3d.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	mesh, ok := parsed.Mesh("humanoid")
	if !ok {
		t.Fatal("missing humanoid mesh")
	}

	nm := mesh.NavMesh()
	tm := mesh.TiledNavMesh(10)
	if len(tm.OffMeshLinks()) != 1 {
		t.Fatalf("TiledNavMesh dropped baked links: got %d, want 1", len(tm.OffMeshLinks()))
	}

	start := math3d.Vec3{X: 2, Y: 3, Z: 4}
	goal := math3d.Vec3{X: 18, Y: 0, Z: 4}

	nmRes := nm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	tmRes := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !nmRes.Found || !tmRes.Found || len(tmRes.Links) != 1 || tmRes.Links[0].LinkID != 11 || tmRes.Links[0].UserData != "baked_drop" {
		t.Fatalf("NavMesh/TiledNavMesh link parity mismatch: nm=%+v tm=%+v", nmRes, tmRes)
	}
	if rev := tm.FindPathWithOptions(goal, start, pathfind.PathOptions{}); rev.Found {
		t.Fatalf("one-way baked drop link reversed on TiledNavMesh: %+v", rev)
	}

	// Dynamic obstacle carving elsewhere keeps baked link working.
	oid, ok := tm.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 15, Y: -1, Z: 1}, math3d.Vec3{X: 16.5, Y: 2, Z: 2.5}))
	if !ok {
		t.Fatal("AddObstacle failed")
	}
	if r := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{}); !r.Found || len(r.Links) != 1 {
		t.Fatalf("baked link broken after dynamic carve: %+v", r)
	}
	tm.RemoveObstacle(oid)
}

func TestAutoLinkConfigDetectsLedgeDropsAndRejectsObstructedOrOverHeight(t *testing.T) {
	baseSettings := navbake3d.Settings{
		CellSize:   0.25,
		CellHeight: 0.2,
		AutoLinks: navbake3d.AutoLinkConfig{
			MaxDropHeight: 4.0,
			SampleSpacing: 2.0,
		},
	}
	agent := navbake3d.AgentType{Name: "humanoid", Radius: 0.4, Height: 1.8, MaxClimb: 0.5}

	t.Run("clean_ledge_drop", func(t *testing.T) {
		w := physics3d.NewWorld()
		addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 10, Y: 3, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 10, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		f, err := navbake3d.Bake(&g, baseSettings, []navbake3d.AgentType{agent})
		if err != nil {
			t.Fatalf("Bake: %v", err)
		}
		m := &f.Meshes[0]
		if len(m.Links) == 0 {
			t.Fatal("expected auto-generated ledge drop links, got 0")
		}
		for _, l := range m.Links {
			if l.Bidirectional || l.UserData != "drop" {
				t.Fatalf("unexpected drop link metadata: %+v", l)
			}
			if drop := l.Start[1] - l.End[1]; !(drop > agent.MaxClimb) || !(drop <= baseSettings.AutoLinks.MaxDropHeight+0.3) {
				t.Fatalf("drop height out of bounds: %v (link=%+v)", drop, l)
			}
		}

		// Both NavMesh and TiledNavMesh traverse the auto-generated drop one-way only.
		start := math3d.Vec3{X: 3, Y: 3, Z: 4}
		goal := math3d.Vec3{X: 17, Y: 0, Z: 4}
		nm := m.NavMesh()
		tm := m.TiledNavMesh(10)
		if r := nm.FindPathWithOptions(start, goal, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("NavMesh failed auto drop path: %+v", r)
		}
		if r := tm.FindPathWithOptions(start, goal, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("TiledNavMesh failed auto drop path: %+v", r)
		}
		if r := tm.FindPathWithOptions(goal, start, pathfind.PathOptions{}); r.Found {
			t.Fatalf("auto drop link should never allow reverse climb: %+v", r)
		}

		// YAML round-trip preserves Settings.AutoLinks and generated links deterministically.
		b1, err := navbake3d.Encode(f)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		back, err := navbake3d.Parse(b1)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		b2, err := navbake3d.Encode(back)
		if err != nil {
			t.Fatalf("re-Encode: %v", err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatal("YAML round-trip with AutoLinks is not deterministic")
		}
	})

	t.Run("over_height_drop_rejected", func(t *testing.T) {
		w := physics3d.NewWorld()
		addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 10, Y: 6, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 10, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, baseSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		if len(m.Links) != 0 {
			t.Fatalf("expected 0 links for 6m drop with MaxDropHeight=4, got %+v", m.Links)
		}
	})

	t.Run("obstructed_railing_drop_rejected", func(t *testing.T) {
		w := physics3d.NewWorld()
		addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 10, Y: 3, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 10, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 8})
		// Solid railing wall blocking the entire ledge edge X in [9.6, 10.2], Y in [3, 4.6].
		addStaticBox(w, physics3d.Vec3{X: 9.6, Y: 3, Z: 0}, physics3d.Vec3{X: 10.2, Y: 4.6, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, baseSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		if len(m.Links) != 0 {
			t.Fatalf("expected 0 links across railing-obstructed ledge, got %+v", m.Links)
		}
	})

	t.Run("low_ceiling_drop_rejected", func(t *testing.T) {
		w := physics3d.NewWorld()
		addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 10, Y: 3, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 10, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 8})
		// Low beam over the ledge edge at Y in [4.0, 5.0] (only 1.0m headroom < 1.8m agent height).
		addStaticBox(w, physics3d.Vec3{X: 9.2, Y: 4.0, Z: 0}, physics3d.Vec3{X: 11.5, Y: 5.0, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, baseSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		for _, l := range m.Links {
			if !(l.Start[1] >= 3.6) && !(l.End[1] >= 0.6) {
				t.Fatalf("unexpected drop link under low ceiling from y=3 to y=0: %+v", l)
			}
		}
		tm := m.TiledNavMesh(10)
		if r := tm.FindPathWithOptions(math3d.Vec3{X: 3, Y: 3, Z: 4}, math3d.Vec3{X: 17, Y: 0, Z: 4}, pathfind.PathOptions{}); r.Found {
			t.Fatalf("path unexpectedly passed under low ceiling drop: %+v", r)
		}
	})
}

func TestAutoLinkConfigDetectsGapJumpsAndRejectsWideOrBlocked(t *testing.T) {
	agent := navbake3d.AgentType{Name: "humanoid", Radius: 0.4, Height: 1.8, MaxClimb: 0.5}
	jumpSettings := navbake3d.Settings{
		CellSize:   0.25,
		CellHeight: 0.2,
		AutoLinks: navbake3d.AutoLinkConfig{
			MaxJumpDistance:    3.5,
			MaxJumpHeight:      1.0,
			SampleSpacing:      2.0,
			BidirectionalJumps: true,
		},
	}

	t.Run("narrow_gap_bidirectional_jump", func(t *testing.T) {
		w := physics3d.NewWorld()
		// Two platforms at y=2 separated by a 1.5m physical gap ([0,8] and [9.5,18]).
		addStaticBox(w, physics3d.Vec3{X: 0, Y: 1, Z: 0}, physics3d.Vec3{X: 8, Y: 2, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 9.5, Y: 1, Z: 0}, physics3d.Vec3{X: 18, Y: 2, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, jumpSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		if len(m.Links) == 0 {
			t.Fatal("expected auto-generated gap jump links, got 0")
		}
		hasBidir := false
		for _, l := range m.Links {
			if l.UserData != "jump" {
				t.Fatalf("unexpected jump link userData: %+v", l)
			}
			dXZ := math.Hypot(float64(l.End[0]-l.Start[0]), float64(l.End[2]-l.Start[2]))
			if !(dXZ <= float64(jumpSettings.AutoLinks.MaxJumpDistance)+0.05) {
				t.Fatalf("jump distance %v exceeded MaxJumpDistance %v", dXZ, jumpSettings.AutoLinks.MaxJumpDistance)
			}
			if l.Bidirectional {
				hasBidir = true
			}
		}
		if !hasBidir {
			t.Fatalf("expected bidirectional jump link, got %+v", m.Links)
		}

		tm := m.TiledNavMesh(10)
		a := math3d.Vec3{X: 2, Y: 2, Z: 4}
		b := math3d.Vec3{X: 16, Y: 2, Z: 4}
		if r := tm.FindPathWithOptions(a, b, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("forward gap jump path failed: %+v", r)
		}
		if r := tm.FindPathWithOptions(b, a, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("reverse gap jump path failed: %+v", r)
		}
	})

	t.Run("wide_gap_rejected", func(t *testing.T) {
		w := physics3d.NewWorld()
		// 5m gap exceeds MaxJumpDistance 3.5.
		addStaticBox(w, physics3d.Vec3{X: 0, Y: 1, Z: 0}, physics3d.Vec3{X: 8, Y: 2, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 13, Y: 1, Z: 0}, physics3d.Vec3{X: 21, Y: 2, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, jumpSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		if len(m.Links) != 0 {
			t.Fatalf("expected 0 links across 5m gap, got %+v", m.Links)
		}
	})

	t.Run("mid_gap_wall_rejected", func(t *testing.T) {
		w := physics3d.NewWorld()
		addStaticBox(w, physics3d.Vec3{X: 0, Y: 1, Z: 0}, physics3d.Vec3{X: 8, Y: 2, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 9.5, Y: 1, Z: 0}, physics3d.Vec3{X: 18, Y: 2, Z: 8})
		// Tall wall inside the gap blocking jump trajectory.
		addStaticBox(w, physics3d.Vec3{X: 8.4, Y: 0, Z: 0}, physics3d.Vec3{X: 9.1, Y: 5, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		m, err := navbake3d.BakeMesh(&g, jumpSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		if len(m.Links) != 0 {
			t.Fatalf("expected 0 links across walled gap, got %+v", m.Links)
		}
	})

	t.Run("drop_and_bidirectional_jump_preserves_bidirectional", func(t *testing.T) {
		w := physics3d.NewWorld()
		// Upper platform at y=3, lower platform at y=2 separated by a small gap so both
		// drop-down and bidirectional gap-jump probes discover the same A->B span.
		addStaticBox(w, physics3d.Vec3{X: 0, Y: 0, Z: 0}, physics3d.Vec3{X: 8, Y: 3, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 8.6, Y: 0, Z: 0}, physics3d.Vec3{X: 16.6, Y: 2, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		combined := navbake3d.Settings{
			CellSize:   0.25,
			CellHeight: 0.2,
			AutoLinks: navbake3d.AutoLinkConfig{
				MaxDropHeight:      3.0,
				MaxJumpDistance:    3.5,
				MaxJumpHeight:      1.5,
				SampleSpacing:      2.0,
				BidirectionalJumps: true,
			},
		}
		m, err := navbake3d.BakeMesh(&g, combined, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		hasBidir := false
		for _, l := range m.Links {
			if l.Bidirectional {
				hasBidir = true
				break
			}
		}
		if !hasBidir {
			t.Fatalf("expected same-direction dedup to upgrade link to Bidirectional=true, got %+v", m.Links)
		}
		tm := m.TiledNavMesh(10)
		upper := math3d.Vec3{X: 2, Y: 3, Z: 4}
		lower := math3d.Vec3{X: 14, Y: 2, Z: 4}
		if r := tm.FindPathWithOptions(upper, lower, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("downward path failed: %+v", r)
		}
		if r := tm.FindPathWithOptions(lower, upper, pathfind.PathOptions{}); !r.Found || len(r.Links) == 0 {
			t.Fatalf("upward jump-back path failed: %+v", r)
		}
	})

	t.Run("jump_down_voxel_quantization_tolerance", func(t *testing.T) {
		w := physics3d.NewWorld()
		// 1.5m gap (beyond dropReach) with 2.1m geometric drop; with CellHeight=0.2 and
		// minY=-1.0 the upper top quantizes to 2.2m (2.2m span drop vs MaxDropHeight=2.1m).
		addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 8, Y: 2.1, Z: 8})
		addStaticBox(w, physics3d.Vec3{X: 9.5, Y: -1, Z: 0}, physics3d.Vec3{X: 18, Y: 0, Z: 8})
		var g navbake3d.Geometry
		g.AddPhysicsWorld(w, navbake3d.LayerAll)

		tolSettings := navbake3d.Settings{
			CellSize:   0.25,
			CellHeight: 0.2,
			AutoLinks: navbake3d.AutoLinkConfig{
				MaxDropHeight:   2.1,
				MaxJumpDistance: 3.5,
				MaxJumpHeight:   0.5,
				SampleSpacing:   2.0,
			},
		}
		m, err := navbake3d.BakeMesh(&g, tolSettings, agent)
		if err != nil {
			t.Fatalf("BakeMesh: %v", err)
		}
		foundJumpDown := false
		for _, l := range m.Links {
			if l.UserData == "jump" && l.Start[1] > 1.8 && l.End[1] < 0.3 {
				foundJumpDown = true
				break
			}
		}
		if !foundJumpDown {
			t.Fatalf("expected jump-down link within ch*0.5 quantization tolerance, got %+v", m.Links)
		}
	})

	t.Run("validation_rejects_negative", func(t *testing.T) {
		var g navbake3d.Geometry
		g.AddTriangle(math3d.Vec3{X: 0, Z: 0}, math3d.Vec3{X: 0, Z: 5}, math3d.Vec3{X: 5, Z: 0}, navbake3d.LayerAll)
		bad := navbake3d.Settings{AutoLinks: navbake3d.AutoLinkConfig{MaxDropHeight: -1}}
		if _, err := navbake3d.BakeMesh(&g, bad, agent); err == nil {
			t.Fatal("expected negative MaxDropHeight to fail validation")
		}
	})
}

func TestNavBake3DFileNavMeshSetTiledSetAndRebake(t *testing.T) {
	w := physics3d.NewWorld()
	// Floor [0, 20]x[0, 14] with a central divider wall at X in [9, 11] leaving:
	// - a narrow doorway Z in [1.0, 2.8] (width 1.8m: passable for Radius=0.3, blocked for Radius=1.2)
	// - a wide doorway Z in [8.0, 13.0] (width 5.0m: passable for both).
	addStaticBox(w, physics3d.Vec3{X: 0, Y: -1, Z: 0}, physics3d.Vec3{X: 20, Y: 0, Z: 14})
	addStaticBox(w, physics3d.Vec3{X: 9, Y: 0, Z: 0}, physics3d.Vec3{X: 11, Y: 4, Z: 1.0})
	addStaticBox(w, physics3d.Vec3{X: 9, Y: 0, Z: 2.8}, physics3d.Vec3{X: 11, Y: 4, Z: 8.0})
	addStaticBox(w, physics3d.Vec3{X: 9, Y: 0, Z: 13.0}, physics3d.Vec3{X: 11, Y: 4, Z: 14.0})

	var g navbake3d.Geometry
	g.AddPhysicsWorld(w, navbake3d.LayerAll)

	settings := navbake3d.Settings{CellSize: 0.25, CellHeight: 0.2}
	smallAgent := navbake3d.AgentType{Name: "small", Radius: 0.3, Height: 1.5, MaxSlope: 45, MaxClimb: 0.4}
	largeAgent := navbake3d.AgentType{Name: "large", Radius: 1.2, Height: 3.0, MaxSlope: 45, MaxClimb: 0.6}

	f, err := navbake3d.Bake(&g, settings, []navbake3d.AgentType{smallAgent, largeAgent})
	if err != nil {
		t.Fatalf("Bake: %v", err)
	}

	staticSet := f.NavMeshSet()
	tiledSet := f.TiledNavMeshSet(10)
	if staticSet.Len() != 2 || tiledSet.Len() != 2 {
		t.Fatalf("NavMeshSet lens = %d, %d, want 2, 2", staticSet.Len(), tiledSet.Len())
	}

	start := math3d.Vec3{X: 4, Y: 0, Z: 2}
	goal := math3d.Vec3{X: 16, Y: 0, Z: 2}

	// Small agent takes the direct narrow doorway (stays below Z=5).
	smallReq := pathfind3d.AgentType{Radius: 0.25, Height: 1.4, MaxSlope: 45, MaxClimb: 0.5}
	largeReq := pathfind3d.AgentType{Radius: 1.1, Height: 2.8, MaxSlope: 45, MaxClimb: 0.6}

	for name, set := range map[string]*pathfind3d.NavMeshSet{"static": staticSet, "tiled": tiledSet} {
		sp, ok := set.FindPath(smallReq, start, goal)
		if !ok {
			t.Fatalf("%s: small agent path failed", name)
		}
		for _, pt := range sp {
			if !(pt.Z <= 4.5) {
				t.Fatalf("%s: small agent detoured to wide doorway instead of narrow one: %v", name, sp)
			}
		}

		lp, ok := set.FindPath(largeReq, start, goal)
		if !ok {
			t.Fatalf("%s: large agent path failed", name)
		}
		usedWide := false
		for _, pt := range lp {
			if pt.Z > 8.0 {
				usedWide = true
				break
			}
		}
		if !usedWide {
			t.Fatalf("%s: large agent unexpectedly passed through narrow doorway: %v", name, lp)
		}
	}

	// Dynamic obstacle sealing the wide doorway blocks the large agent while keeping the small agent's narrow doorway open.
	oid, ok := tiledSet.AddObstacle(pathfind3d.NavBoxObstacle(math3d.Vec3{X: 9, Y: -1, Z: 8}, math3d.Vec3{X: 11, Y: 4, Z: 13}))
	if !ok {
		t.Fatal("tiledSet.AddObstacle failed")
	}
	if _, ok := tiledSet.FindPath(largeReq, start, goal); ok {
		t.Fatal("large agent should be blocked after wide doorway obstacle")
	}
	if _, ok := tiledSet.FindPath(smallReq, start, goal); !ok {
		t.Fatal("small agent should still pass narrow doorway")
	}
	tiledSet.RemoveObstacle(oid)
	if _, ok := tiledSet.FindPath(largeReq, start, goal); !ok {
		t.Fatal("large agent should pass again after obstacle removal")
	}

	// RebakeNavMeshSet rebakes dirty tiles across both agent profiles in sync.
	if err := navbake3d.RebakeNavMeshSet(tiledSet, &g, settings, world3d.ChunkCoord{X: 0, Z: 0}, world3d.ChunkCoord{X: 1, Z: 0}); err != nil {
		t.Fatalf("RebakeNavMeshSet: %v", err)
	}
	if _, ok := tiledSet.FindPath(largeReq, start, goal); !ok {
		t.Fatal("large agent path failed after RebakeNavMeshSet")
	}
}
