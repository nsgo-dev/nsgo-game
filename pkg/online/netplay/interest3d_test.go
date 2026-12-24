package netplay_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestGridInterest3DDistanceConeAndCloseRadius(t *testing.T) {
	posByID := map[netplay.EntityID][3]float32{}
	grid := &netplay.GridInterest3D{
		CellSize:      50,
		Radius:        0, // auto-derived from MaxDistance / CellSize
		MaxDistance:   120,
		ConeHalfAngle: float32(math.Pi / 4), // 45-degree half-angle (90-degree FOV)
		CloseRadius:   15,                   // 360-degree close awareness within 15 units
		Position: func(e netplay.EntityState) (float32, float32, float32, bool) {
			p, ok := posByID[e.ID]
			return p[0], p[1], p[2], ok
		},
		Focus: func(peer netplay.PeerID) (netplay.PeerView3D, bool) {
			if peer == 2 {
				return netplay.PeerView3D{X: 0, Y: 0, Z: 0, DirX: 0, DirY: 0, DirZ: 1}, true
			}
			return netplay.PeerView3D{}, false
		},
		Always: func(e netplay.EntityState) bool { return e.Kind == 99 },
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srv.SetInterestProvider(grid)

	spawnAt := func(kind uint16, x, y, z float32) netplay.EntityID {
		id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: kind}})
		posByID[id] = [3]float32{x, y, z}
		return id
	}

	inConeNear := spawnAt(1, 0, 10, 80)     // dist ~80.6 <= 120, angle ~7 deg <= 45 deg -> VISIBLE
	inConeTooFar := spawnAt(1, 0, 0, 140)   // dist 140 > 120 -> HIDDEN
	outsideCone := spawnAt(1, 60, 0, 10)    // dist ~60.8 <= 120, angle ~80 deg > 45 deg -> HIDDEN
	behindClose := spawnAt(1, 0, 0, -10)    // behind player, dist 10 <= CloseRadius(15) -> VISIBLE
	behindFar := spawnAt(1, 0, 0, -40)      // behind player, dist 40 > CloseRadius(15) -> HIDDEN
	verticalOut := spawnAt(1, 0, 130, 0)    // dist 130 > 120 along Y -> HIDDEN
	alwaysFar := spawnAt(99, 900, 900, 900) // Always -> VISIBLE

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	wantVisible := map[netplay.EntityID]bool{
		inConeNear:   true,
		inConeTooFar: false,
		outsideCone:  false,
		behindClose:  true,
		behindFar:    false,
		verticalOut:  false,
		alwaysFar:    true,
	}
	for id, want := range wantVisible {
		_, got := cli.Entity(id)
		if got != want {
			t.Errorf("entity %d at %v: visible=%v, want %v", id, posByID[id], got, want)
		}
		st, _ := srv.Entity(id)
		if vis := grid.Visible(2, st); vis != want {
			t.Errorf("grid.Visible(entity %d) = %v, want %v", id, vis, want)
		}
	}

	// Verify Priority weights nearby in-cone entity higher than distant/behind entities.
	stNear, _ := srv.Entity(inConeNear)
	stBehind, _ := srv.Entity(behindFar)
	stFar, _ := srv.Entity(inConeTooFar)
	if !(grid.Priority(2, stNear, 1) > grid.Priority(2, stFar, 1)) {
		t.Fatalf("expected closer entity priority > distant entity priority")
	}
	// At equal distance (80), in-cone must beat behind-cone.
	posByID[behindFar] = [3]float32{0, 10, -80}
	if !(grid.Priority(2, stNear, 1) > grid.Priority(2, stBehind, 1)) {
		t.Fatalf("expected in-cone entity priority > behind-cone entity priority at equal distance")
	}
}

func TestGridInterest3DVisibleMatchesQueryRandomized(t *testing.T) {
	rng := rand.New(rand.NewPCG(4410, 99))
	pos := make([]struct{ x, y, z float32 }, 250)
	ents := make([]netplay.EntityState, len(pos))
	for i := range ents {
		pos[i].x = (rng.Float32() - 0.5) * 600
		pos[i].y = (rng.Float32() - 0.5) * 600
		pos[i].z = (rng.Float32() - 0.5) * 600
		kind := uint16(1)
		if i%50 == 0 {
			kind = 99
		}
		ents[i] = netplay.EntityState{
			ID:             netplay.EntityID(i + 1),
			ComponentState: netplay.ComponentState{Kind: kind},
		}
	}

	views := map[netplay.PeerID]netplay.PeerView3D{
		1: {X: 0, Y: 0, Z: 0, DirX: 1, DirY: 0, DirZ: 0},
		2: {X: -120, Y: 80, Z: -90, DirX: 0, DirY: -1, DirZ: 1},
		3: {X: 150, Y: -150, Z: 150}, // zero dir => cone disabled
	}

	for _, radius := range []int{0, 1, 2, 4} {
		grid := &netplay.GridInterest3D{
			CellSize:      60,
			Radius:        radius,
			MaxDistance:   150,
			ConeHalfAngle: float32(math.Pi / 3),
			CloseRadius:   25,
			Position: func(e netplay.EntityState) (float32, float32, float32, bool) {
				p := pos[e.ID-1]
				return p.x, p.y, p.z, true
			},
			Focus: func(peer netplay.PeerID) (netplay.PeerView3D, bool) {
				v, ok := views[peer]
				return v, ok
			},
			Always: func(e netplay.EntityState) bool { return e.Kind == 99 },
		}
		grid.Prepare(ents)

		for _, peer := range []netplay.PeerID{1, 2, 3, 4} {
			got := grid.Query(peer, nil)
			slices.Sort(got)

			var want []netplay.EntityID
			for _, e := range ents {
				if grid.Visible(peer, e) {
					want = append(want, e.ID)
				}
			}
			slices.Sort(want)

			if !slices.Equal(got, want) {
				t.Fatalf("radius=%d peer=%d: Query (%d) != Visible (%d)", radius, peer, len(got), len(want))
			}
		}
	}
}

func TestGridInterest3DSafetyAndZeroAllocs(t *testing.T) {
	// Invalid CellSize, negative Radius, and NaN coordinates must restrict safely to Always.
	badGrid := &netplay.GridInterest3D{
		CellSize: float32(math.NaN()),
		Radius:   -1,
		Focus: func(netplay.PeerID) (netplay.PeerView3D, bool) {
			return netplay.PeerView3D{X: float32(math.NaN())}, true
		},
		Always: func(e netplay.EntityState) bool { return e.Kind == 7 },
	}
	eAlways := netplay.EntityState{ID: 1, ComponentState: netplay.ComponentState{Kind: 7}}
	eNormal := netplay.EntityState{ID: 2, ComponentState: netplay.ComponentState{Kind: 1, X: float32(math.Inf(1))}}
	badGrid.Prepare([]netplay.EntityState{eAlways, eNormal})
	if ids := badGrid.Query(1, nil); !slices.Equal(ids, []netplay.EntityID{1}) {
		t.Fatalf("badGrid.Query = %v, want [1]", ids)
	}
	if !badGrid.Visible(1, eAlways) || badGrid.Visible(1, eNormal) {
		t.Fatal("badGrid.Visible did not fail closed to Always")
	}

	// Steady-state Prepare + Query must allocate 0 times.
	ents := make([]netplay.EntityState, 400)
	coords := make([][3]float32, len(ents))
	for i := range ents {
		ents[i] = netplay.EntityState{ID: netplay.EntityID(i + 1), ComponentState: netplay.ComponentState{Kind: 1}}
		coords[i] = [3]float32{float32((i % 10) * 30), float32(((i / 10) % 10) * 30), float32((i / 100) * 30)}
	}
	grid := &netplay.GridInterest3D{
		CellSize:      60,
		Radius:        1,
		MaxDistance:   100,
		ConeHalfAngle: float32(math.Pi / 3),
		CloseRadius:   20,
		Position: func(e netplay.EntityState) (float32, float32, float32, bool) {
			c := coords[e.ID-1]
			return c[0], c[1], c[2], true
		},
		Focus: func(peer netplay.PeerID) (netplay.PeerView3D, bool) {
			return netplay.PeerView3D{X: float32(peer) * 40, Y: 60, Z: 30, DirX: 1, DirY: 0, DirZ: 0}, true
		},
	}
	buf := make([]netplay.EntityID, 0, 128)
	grid.Prepare(ents)
	buf = grid.Query(2, buf[:0])

	allocs := testing.AllocsPerRun(50, func() {
		grid.Prepare(ents)
		for p := netplay.PeerID(2); p < 8; p++ {
			buf = grid.Query(p, buf[:0])
		}
	})
	if allocs != 0 {
		t.Fatalf("GridInterest3D steady-state Prepare+Query allocated %.1f times/run, want 0", allocs)
	}
}

func TestGridInterest3DEnteringDormantEntityAndEdgeCoords(t *testing.T) {
	// 1. Existing peer moving into GridInterest3D radius of an already-DormancyDormant entity.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	peerPos := netplay.PeerView3D{X: 0, Y: 0, Z: 0}
	posByID := map[netplay.EntityID][3]float32{}
	grid := &netplay.GridInterest3D{
		CellSize:    50,
		MaxDistance: 100,
		Position: func(e netplay.EntityState) (float32, float32, float32, bool) {
			p, ok := posByID[e.ID]
			return p[0], p[1], p[2], ok
		},
		Focus: func(peer netplay.PeerID) (netplay.PeerView3D, bool) {
			if peer == 2 {
				return peerPos, true
			}
			return netplay.PeerView3D{}, false
		},
	}
	srv.SetInterestProvider(grid)

	farDormant := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 300, Props: []byte("dormant-crate")},
	})
	posByID[farDormant] = [3]float32{300, 0, 0}
	srv.SetDormant(farDormant, true)

	// Tick 1 & 2: entity is far away and becomes frozen dormant; peer does not see it.
	for tick := uint32(1); tick <= 2; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}
	if _, ok := cli.Entity(farDormant); ok {
		t.Fatal("far dormant entity leaked outside GridInterest3D MaxDistance")
	}

	// Peer walks next to the already-dormant entity; it must spawn on the client with frozen state.
	peerPos = netplay.PeerView3D{X: 280, Y: 0, Z: 0}
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	got, ok := cli.Entity(farDormant)
	if !ok {
		t.Fatal("already-dormant entity did not spawn when peer entered GridInterest3D radius")
	}
	if string(got.Props) != "dormant-crate" {
		t.Fatalf("dormant entity Props = %q, want dormant-crate", got.Props)
	}

	// 2. Negative/huge coordinates and CloseRadius > MaxDistance.
	edgeCoords := map[netplay.EntityID][3]float32{
		1: {-50000, -50000, -50000}, // negative cell coords within MaxDistance of focus
		2: {1e30, 1e30, 1e30},       // huge finite coords overflowing int64 cell coords
		3: {-50000, -50000, -50070}, // behind focus at dist 70: > MaxDistance(50) even though < CloseRadius(100)
		4: {-50000, -50000, -50040}, // behind focus at dist 40: <= MaxDistance(50) and <= CloseRadius(100)
	}
	edgeEnts := []netplay.EntityState{
		{ID: 1, ComponentState: netplay.ComponentState{Kind: 1}},
		{ID: 2, ComponentState: netplay.ComponentState{Kind: 1}},
		{ID: 3, ComponentState: netplay.ComponentState{Kind: 1}},
		{ID: 4, ComponentState: netplay.ComponentState{Kind: 1}},
	}
	edgeGrid := &netplay.GridInterest3D{
		CellSize:      50,
		MaxDistance:   50,
		ConeHalfAngle: float32(math.Pi / 6),
		CloseRadius:   100, // intentionally larger than MaxDistance
		Position: func(e netplay.EntityState) (float32, float32, float32, bool) {
			p, ok := edgeCoords[e.ID]
			return p[0], p[1], p[2], ok
		},
		Focus: func(netplay.PeerID) (netplay.PeerView3D, bool) {
			return netplay.PeerView3D{X: -50000, Y: -50000, Z: -50000, DirX: 0, DirY: 0, DirZ: 1}, true
		},
	}
	edgeGrid.Prepare(edgeEnts)
	gotIDs := edgeGrid.Query(2, nil)
	slices.Sort(gotIDs)
	wantIDs := []netplay.EntityID{1, 4}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("edgeGrid.Query = %v, want %v (CloseRadius must not bypass MaxDistance, huge coords must fail closed)", gotIDs, wantIDs)
	}
	for _, e := range edgeEnts {
		wantVis := slices.Contains(wantIDs, e.ID)
		if vis := edgeGrid.Visible(2, e); vis != wantVis {
			t.Errorf("edgeGrid.Visible(%d) = %v, want %v", e.ID, vis, wantVis)
		}
	}
}
