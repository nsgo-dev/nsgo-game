package netplay

import "testing"

func TestDormantEntitiesZeroSnapshotCloneAndDiff(t *testing.T) {
	hub := NewLoopbackHub(LoopbackConfig{})
	srv := NewServerWorld(hub.AddPeer(1))
	cli := NewClientWorld(hub.AddPeer(2), 1)

	const (
		activeN  = 5
		dormantN = 200
	)
	activeIDs := make([]EntityID, activeN)
	for i := range activeIDs {
		activeIDs[i] = srv.Spawn(EntityState{ComponentState: ComponentState{Kind: 1, X: float32(i), Props: make([]byte, 32)}})
	}
	dormantIDs := make([]EntityID, dormantN)
	for i := range dormantIDs {
		id := srv.Spawn(EntityState{ComponentState: ComponentState{Kind: 2, X: float32(i), Props: make([]byte, 64)}})
		dormantIDs[i] = id
	}

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	for _, id := range dormantIDs {
		if !srv.SetDormant(id, true) {
			t.Fatalf("SetDormant(%d) failed", id)
		}
	}

	// Step past dormancy freeze: snapshot entries must contain ONLY active entities.
	for tick := uint32(2); tick <= 5; tick++ {
		for _, id := range activeIDs {
			st, _ := srv.Entity(id)
			st.X += 1
			srv.Update(id, st)
		}
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
		snap := srv.history[tick]
		if len(snap.ents) != activeN {
			t.Fatalf("tick %d: snap.ents = %d, want %d (dormant entities must not be cloned)", tick, len(snap.ents), activeN)
		}
	}
	if srv.dormantCount != dormantN {
		t.Fatalf("dormantCount = %d, want %d", srv.dormantCount, dormantN)
	}
}
