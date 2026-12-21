package netplay_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// #1716: with a per-peer budget, the bytes sent to a peer stay within the budget over time even when every entity changes on every tick, and the client still follows the world.
func TestPeerBudgetBoundsBytesPerSecond(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cliT := hub.AddPeer(2)
	srv := netplay.NewServerWorld(srvT)
	const budget, hz, seconds = 64 * 1024, 60, 10
	srv.SetPeerBudget(budget, hz)
	cli := netplay.NewClientWorld(cliT, 1)

	const n = 100 // about 11 KB in one full snapshot
	for i := range n {
		srv.Spawn(bigEntity(i, 'a'))
	}
	largest := uint64(0)
	for tick := uint32(1); tick <= hz*seconds; tick++ {
		for _, e := range srv.Entities() {
			srv.Update(e.ID, bigEntity(int(e.ID)+int(tick), byte('a'+tick%26)))
		}
		before := srv.Stats().BytesSent
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		largest = max(largest, srv.Stats().BytesSent-before)
		cli.Poll()
	}

	st := srv.Stats()
	// The peer starts with a full bucket and may end one snapshot in debt.
	if limit := uint64(budget*(seconds+1)) + largest; st.BytesSent > limit {
		t.Fatalf("sent %d bytes in %d s, above the %d B/s budget (limit %d)", st.BytesSent, seconds, budget, limit)
	}
	if st.BytesDeferred == 0 || (st.PartialSnapshotsSent == 0 && st.SnapshotsDeferred == 0) {
		t.Fatalf("stats = %+v, want partial deltas or deferred snapshots under tight budget", st)
	}
	if st.SnapshotsSent == 0 || st.SnapshotsSent+st.SnapshotsDeferred != hz*seconds {
		t.Fatalf("stats = %+v, want every tick either sent or deferred", st)
	}

	// Once the world stops changing, the next snapshot the budget admits brings the client up to date.
	for tick := uint32(hz*seconds + 1); tick <= hz*(seconds+2); tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}
	checkClientMatches(t, srv, cli)
}

// #1716: a snapshot larger than a whole second of budget is still sent, once the bucket is full, instead of being held back forever.
func TestPeerBudgetSendsASnapshotLargerThanTheBucket(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cliT := hub.AddPeer(2)
	srv := netplay.NewServerWorld(srvT)
	const budget, hz = 600, 60
	srv.SetPeerBudget(budget, hz)
	cli := netplay.NewClientWorld(cliT, 1)
	for i := range 100 {
		srv.Spawn(bigEntity(i, 'a'))
	}

	// A new peer starts with a full bucket, so its first snapshot goes out at once even though it is far above the budget.
	if err := srv.Step(1); err != nil {
		t.Fatalf("Step(1): %v", err)
	}
	if got := cli.Poll(); got != 1 {
		t.Fatalf("Poll applied %d snapshots, want the first full snapshot", got)
	}
	checkClientMatches(t, srv, cli)
	first := srv.Stats().BytesSent
	if first <= budget {
		t.Fatalf("first snapshot was %d bytes, want one larger than the %d-byte bucket", first, budget)
	}

	// Every entity changes, so the next delta is as large as the world: it waits for the debt to be repaid and the bucket to fill.
	for _, e := range srv.Entities() {
		srv.Update(e.ID, bigEntity(int(e.ID), 'b'))
	}
	wait := uint32((float64(first) + budget) / (float64(budget) / hz))
	tick := uint32(2)
	for ; tick < 2+wait+hz; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		if cli.Poll() > 0 {
			break
		}
	}
	if tick >= 2+wait+hz {
		t.Fatalf("no snapshot after %d ticks, the peer is starved", tick-2)
	}
	if tick < wait/2 {
		t.Fatalf("second snapshot after %d ticks, want the budget to delay it about %d ticks", tick-2, wait)
	}
	checkClientMatches(t, srv, cli)
}

func TestPeerBudgetZeroRemovesTheLimit(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srv.SetPeerBudget(100, 60)
	srv.SetPeerBudget(0, 60)
	for i := range 100 {
		srv.Spawn(bigEntity(i, 'a'))
	}
	for tick := uint32(1); tick <= 10; tick++ {
		for _, e := range srv.Entities() {
			srv.Update(e.ID, bigEntity(int(e.ID), byte('a'+tick)))
		}
		if err := srv.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		cli.Poll()
	}
	if st := srv.Stats(); st.SnapshotsSent != 10 || st.SnapshotsDeferred != 0 {
		t.Fatalf("stats = %+v, want every snapshot sent without a budget", st)
	}
}
