package roomstate_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestStateSnapshotRoundTripAndStrictValidation(t *testing.T) {
	s := roomstate.New()
	s.Set("round", float64(5), roomstate.ViewAll, "", "")
	s.Set("alice.hand", "AK", roomstate.ViewOwner, "alice", "")
	s.Set("red.plan", "flank", roomstate.ViewTeam, "", "red")
	s.Set("deck", "secret", roomstate.ViewServer, "", "")

	raw, err := s.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}

	restored := roomstate.New()
	if err := restored.UnmarshalSnapshot(raw); err != nil {
		t.Fatalf("UnmarshalSnapshot: %v", err)
	}
	if restored.Version() != s.Version() {
		t.Fatalf("restored Version = %d, want %d", restored.Version(), s.Version())
	}

	// Verify per-viewer visibility contracts survived round-trip identically.
	aliceDelta, _, err := restored.Delta(0, "alice", "red")
	if err != nil {
		t.Fatalf("Delta(alice): %v", err)
	}
	var parsed struct {
		Version uint64         `json:"version"`
		Fields  map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(aliceDelta, &parsed); err != nil {
		t.Fatalf("unmarshal delta: %v", err)
	}
	if parsed.Fields["round"] != float64(5) || parsed.Fields["alice.hand"] != "AK" || parsed.Fields["red.plan"] != "flank" {
		t.Fatalf("alice fields = %+v", parsed.Fields)
	}
	if _, leaked := parsed.Fields["deck"]; leaked {
		t.Fatalf("ViewServer field leaked to alice: %+v", parsed.Fields)
	}

	// Unknown JSON field, bare null, invalid view, and trailing tokens must be refused.
	if err := restored.UnmarshalSnapshot([]byte(`null`)); !errors.Is(err, roomstate.ErrMalformedPacket) {
		t.Fatalf("null snapshot err = %v, want ErrMalformedPacket", err)
	}
	if err := restored.UnmarshalSnapshot([]byte(`{"version":1,"fields":{},"extra":1}`)); err == nil {
		t.Fatalf("expected error on unknown field")
	}
	if err := restored.UnmarshalSnapshot([]byte(`{"version":1,"fields":{"x":{"value":1,"view":99}}}`)); !errors.Is(err, roomstate.ErrMalformedPacket) {
		t.Fatalf("invalid view err = %v, want ErrMalformedPacket", err)
	}
	if err := restored.UnmarshalSnapshot(append(slices.Clone(raw), []byte("{}")...)); !errors.Is(err, roomstate.ErrTrailingBytes) {
		t.Fatalf("trailing json err = %v, want ErrTrailingBytes", err)
	}
}

func TestRoomStateServerClientHostMigration(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 10 * time.Millisecond})
	ids := []netplay.PeerID{1, 2, 3}
	viewers := map[netplay.PeerID]roomstate.Viewer{
		1: {Owner: "p1", Team: "red"},
		2: {Owner: "p2", Team: "red"},
		3: {Owner: "p3", Team: "blue"},
	}

	type peerNode struct {
		id       netplay.PeerID
		router   *netplay.Router
		rsSub    *netplay.SubTransport
		migSub   *netplay.SubTransport
		lh       *netplay.ListenHost
		rsSrv    *roomstate.Server[*TableState]
		rsCli    *roomstate.Client[*TableState]
		migrator *netplay.HostMigrator
	}

	nodes := make([]*peerNode, len(ids))
	for i, id := range ids {
		tx := hub.AddPeer(id)
		r := netplay.NewRouter(tx)
		rsSub := r.Sub(netplay.KindRoomState)
		migSub := r.Sub(netplay.KindHostMigration)
		n := &peerNode{id: id, router: r, rsSub: rsSub, migSub: migSub}

		if id == 1 {
			n.lh = netplay.NewListenHostWithLocalID(rsSub, id)
			doc := NewTableState()
			doc.SetPhase(MatchPhasePlaying)
			doc.SetRound(3)
			doc.SetTimer(42.5)
			doc.SetTurnOwner("p2")
			doc.SetMeta([]byte("ranked-table"))
			doc.TableCards().Append("AS")
			doc.TableCards().Append("KH")
			// ViewServer deck
			doc.Deck().Append("2C")
			doc.Deck().Append("9D")
			// ViewTeam map
			doc.TeamPlans().Set("red", "flank-left")
			doc.TeamPlans().Set("blue", "hold-mid")
			// ViewOwner dealer secret
			doc.Dealer().SetOwnerID("p2")
			doc.Dealer().SetLabel("main-dealer")
			doc.Dealer().SetSecretToken("dealer-tok-77")
			// Players with ViewAll, ViewOwner (hand), ViewTeam (team_hint), ViewServer (secret_seed)
			p2 := doc.Players().Ensure("p2")
			p2.SetName("Bob")
			p2.SetTeam("red")
			p2.SetReady(true)
			p2.SetScore(15)
			p2.Hand().Append("QH")
			p2.Hand().Append("JS")
			p2.SetTeamHint("red-signal")
			p2.SetSecretSeed(9002)

			p3 := doc.Players().Ensure("p3")
			p3.SetName("Cara")
			p3.SetTeam("blue")
			p3.SetReady(true)
			p3.SetScore(22)
			p3.Hand().Append("10D")
			p3.SetTeamHint("blue-signal")
			p3.SetSecretSeed(9003)

			n.rsSrv = roomstate.NewServer(n.lh.Server(), doc)
			n.rsSrv.SetEpoch(1)
			for peer, v := range viewers {
				n.rsSrv.SetViewer(peer, v)
			}
			n.rsCli = roomstate.NewClient(n.lh.Local(), n.lh.ServerID(), NewTableState())
		} else {
			n.rsCli = roomstate.NewClient(rsSub, 1, NewTableState())
		}

		n.migrator = netplay.NewHostMigrator(netplay.HostMigrationConfig{
			Transport:          migSub,
			LocalID:            id,
			InitialHost:        1,
			InitialEpoch:       1,
			InitialRoster:      ids,
			CheckpointInterval: 40 * time.Millisecond,
			HeartbeatInterval:  20 * time.Millisecond,
			HostTimeout:        200 * time.Millisecond,
			ElectionTimeout:    150 * time.Millisecond,
			CaptureRoomState: func() []byte {
				if n.rsSrv == nil {
					return nil
				}
				raw, err := n.rsSrv.AuthoritativeSnapshot()
				if err != nil {
					t.Errorf("peer %d AuthoritativeSnapshot: %v", n.id, err)
					return nil
				}
				return raw
			},
			OnPromote: func(p netplay.MigrationPromotion) {
				n.lh = netplay.NewListenHostWithLocalID(n.rsSub, n.id)
				n.rsSrv = roomstate.NewServer(n.lh.Server(), NewTableState())
				for peer, v := range viewers {
					n.rsSrv.SetViewer(peer, v)
				}
				if err := n.rsSrv.RestoreSnapshot(p.Checkpoint.RoomState, p.NewEpoch); err != nil {
					t.Errorf("peer %d RestoreSnapshot: %v", n.id, err)
				}
				if p.OldEpoch != p.NewEpoch {
					n.rsCli.RetireEpoch(p.OldEpoch)
				}
				n.rsCli.Rebind(n.lh.Local(), n.lh.ServerID())
			},
			OnHostChanged: func(h netplay.MigrationHandover) {
				if h.OldEpoch != h.NewEpoch {
					n.rsCli.RetireEpoch(h.OldEpoch)
				}
				n.rsCli.Rebind(nil, h.NewHost)
			},
		})
		nodes[i] = n
	}

	alive := map[netplay.PeerID]bool{1: true, 2: true, 3: true}
	step := func(tick uint32) {
		hub.Advance(20 * time.Millisecond)
		for _, n := range nodes {
			if !alive[n.id] {
				continue
			}
			n.router.Poll()
			if err := n.migrator.Step(tick); err != nil {
				t.Fatalf("peer %d migrator.Step: %v", n.id, err)
			}
		}
		for _, n := range nodes {
			if !alive[n.id] || n.rsSrv == nil || !n.migrator.IsHost() {
				continue
			}
			if err := n.rsSrv.Sync(tick); err != nil {
				t.Fatalf("peer %d rsSrv.Sync: %v", n.id, err)
			}
		}
		hub.Advance(20 * time.Millisecond)
		for _, n := range nodes {
			if !alive[n.id] {
				continue
			}
			n.router.Poll()
			if err := n.rsCli.Poll(); err != nil {
				t.Fatalf("peer %d rsCli.Poll: %v", n.id, err)
			}
		}
	}

	for tick := uint32(1); tick <= 4; tick++ {
		step(tick)
	}
	// Mutate private & server-only fields on the SAME tick after Sync to confirm
	// AuthoritativeSnapshot never returns stale history-cached snapshots.
	nodes[0].rsSrv.State().Deck().Append("7S")
	nodes[0].rsSrv.State().Players().Ensure("p3").Hand().Append("AC")
	nodes[0].rsSrv.State().TeamPlans().Set("blue", "counter-push")
	nodes[0].rsSrv.State().Players().Ensure("p2").SetSecretSeed(9999)
	if _, err := nodes[0].migrator.CheckpointNow(4); err != nil {
		t.Fatalf("CheckpointNow(4): %v", err)
	}
	for tick := uint32(5); tick <= 6; tick++ {
		step(tick)
	}

	// Host 1 abruptly drops -> Peer 2 promotes at epoch 2 with FULL room state restored.
	hub.RemovePeer(1)
	alive[1] = false
	for tick := uint32(7); tick <= 16; tick++ {
		step(tick)
	}

	if !nodes[1].migrator.IsHost() || nodes[1].migrator.Epoch() != 2 {
		t.Fatalf("peer 2 host=%v epoch=%d", nodes[1].migrator.IsHost(), nodes[1].migrator.Epoch())
	}

	// Verify ALL views (ViewAll, ViewOwner, ViewTeam, ViewServer) survived on promoted Host 2's Server!
	restored := nodes[1].rsSrv.State()
	if restored.Phase() != MatchPhasePlaying || restored.Round() != 3 || restored.Timer() != 42.5 || restored.TurnOwner() != "p2" || string(restored.Meta()) != "ranked-table" {
		t.Fatalf("restored ViewAll scalars mismatch: phase=%v round=%d timer=%v turn=%q meta=%q",
			restored.Phase(), restored.Round(), restored.Timer(), restored.TurnOwner(), restored.Meta())
	}
	if !slices.Equal(restored.Deck().Slice(), []string{"2C", "9D", "7S"}) {
		t.Fatalf("restored ViewServer Deck = %v, want [2C 9D 7S]", restored.Deck().Slice())
	}
	if restored.Dealer().SecretToken() != "dealer-tok-77" || restored.Dealer().OwnerID() != "p2" {
		t.Fatalf("restored ViewOwner Dealer = (%q, %q)", restored.Dealer().OwnerID(), restored.Dealer().SecretToken())
	}
	if redPlan, _ := restored.TeamPlans().Get("red"); redPlan != "flank-left" {
		t.Fatalf("restored ViewTeam red plan = %q, want flank-left", redPlan)
	}
	if bluePlan, _ := restored.TeamPlans().Get("blue"); bluePlan != "counter-push" {
		t.Fatalf("restored ViewTeam blue plan = %q, want counter-push", bluePlan)
	}
	p2Restored, ok2 := restored.Players().Get("p2")
	p3Restored, ok3 := restored.Players().Get("p3")
	if !ok2 || !ok3 {
		t.Fatalf("restored Players missing p2=%v p3=%v", ok2, ok3)
	}
	if !slices.Equal(p2Restored.Hand().Slice(), []string{"QH", "JS"}) || p2Restored.TeamHint() != "red-signal" || p2Restored.SecretSeed() != 9999 {
		t.Fatalf("restored p2 mismatch: hand=%v hint=%q seed=%d", p2Restored.Hand().Slice(), p2Restored.TeamHint(), p2Restored.SecretSeed())
	}
	if !slices.Equal(p3Restored.Hand().Slice(), []string{"10D", "AC"}) || p3Restored.TeamHint() != "blue-signal" || p3Restored.SecretSeed() != 9003 {
		t.Fatalf("restored p3 mismatch: hand=%v hint=%q seed=%d", p3Restored.Hand().Slice(), p3Restored.TeamHint(), p3Restored.SecretSeed())
	}

	// Mutate room state on promoted Host 2 and verify Peer 3 receives authorized views (and NOT ViewServer or p2's ViewOwner/red ViewTeam).
	nodes[1].rsSrv.State().SetRound(4)
	nodes[1].rsSrv.State().TableCards().Append("QD")
	for tick := uint32(17); tick <= 20; tick++ {
		step(tick)
	}

	for _, idx := range []int{1, 2} {
		n := nodes[idx]
		if ep, ok := n.rsCli.Epoch(); !ok || ep != 2 {
			t.Fatalf("peer %d rsCli epoch = (%d, %v), want (2, true)", n.id, ep, ok)
		}
		if n.rsCli.ServerID() != 2 {
			t.Fatalf("peer %d rsCli ServerID = %d, want 2", n.id, n.rsCli.ServerID())
		}
		if n.rsCli.State().Round() != 4 || !slices.Equal(n.rsCli.State().TableCards().Slice(), []string{"AS", "KH", "QD"}) {
			t.Fatalf("peer %d post-migration roomstate mismatch: round=%d cards=%v", n.id, n.rsCli.State().Round(), n.rsCli.State().TableCards().Slice())
		}
	}
	// Peer 3 (blue / p3) sees its own hand & blue plan, never sees ViewServer deck, p2's hand, or red plan.
	p3Cli := nodes[2].rsCli.State()
	if len(p3Cli.Deck().Slice()) != 0 {
		t.Fatalf("peer 3 saw ViewServer Deck: %v", p3Cli.Deck().Slice())
	}
	if p3Self, ok := p3Cli.Players().Get("p3"); !ok || !slices.Equal(p3Self.Hand().Slice(), []string{"10D", "AC"}) || p3Self.TeamHint() != "blue-signal" || p3Self.SecretSeed() != 0 {
		t.Fatalf("peer 3 view of self mismatch: ok=%v hand=%v hint=%q seed=%d", ok, p3Self.Hand().Slice(), p3Self.TeamHint(), p3Self.SecretSeed())
	}
	if p2OnP3, ok := p3Cli.Players().Get("p2"); !ok || len(p2OnP3.Hand().Slice()) != 0 || p2OnP3.TeamHint() != "" {
		t.Fatalf("peer 3 saw p2 private fields: hand=%v hint=%q", p2OnP3.Hand().Slice(), p2OnP3.TeamHint())
	}
	if blueOnP3, _ := p3Cli.TeamPlans().Get("blue"); blueOnP3 != "counter-push" {
		t.Fatalf("peer 3 blue plan = %q, want counter-push", blueOnP3)
	}
	if _, leakedRed := p3Cli.TeamPlans().Get("red"); leakedRed {
		t.Fatalf("peer 3 saw red team plan")
	}

	// Stale epoch-1 packet from ghost Peer 1 must be ignored by Peer 3.
	ghost := hub.AddPeer(1)
	staleDoc := NewTableState()
	staleDoc.SetRound(99)
	staleSrv := roomstate.NewServer(ghost, staleDoc)
	staleSrv.SetEpoch(1)
	_ = staleSrv.Sync(999)
	hub.Advance(20 * time.Millisecond)
	nodes[2].router.Poll()
	_ = nodes[2].rsCli.Poll()
	if nodes[2].rsCli.State().Round() != 4 {
		t.Fatalf("peer 3 accepted stale epoch-1 roomstate: round=%d", nodes[2].rsCli.State().Round())
	}
}

func TestRoomStateSameEpochSplitBrainRebind(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx2 := hub.AddPeer(2) // winning host at epoch 2, lower tick
	tx3 := hub.AddPeer(3) // losing host at epoch 2, higher tick
	tx4 := hub.AddPeer(4) // client initially attached to host 3

	doc3 := NewTableState()
	doc3.SetRound(33)
	srv3 := roomstate.NewServer(tx3, doc3)
	srv3.SetEpoch(2)

	doc2 := NewTableState()
	doc2.SetRound(22)
	srv2 := roomstate.NewServer(tx2, doc2)
	srv2.SetEpoch(2)

	cli := roomstate.NewClient(tx4, 3, NewTableState())
	if err := srv3.Sync(100); err != nil {
		t.Fatalf("srv3.Sync(100): %v", err)
	}
	hub.Advance(0)
	if err := cli.Poll(); err != nil {
		t.Fatalf("cli.Poll (host 3): %v", err)
	}
	if cli.State().Round() != 33 {
		t.Fatalf("round from host 3 = %d, want 33", cli.State().Round())
	}

	// Same-epoch split-brain handover from Host 3 to Host 2: do NOT call RetireEpoch(2),
	// only Rebind(nil, 2). Host 2's lower tick (10 < 100) at the same epoch 2 must commit immediately!
	cli.Rebind(nil, 2)
	if err := srv2.Sync(10); err != nil {
		t.Fatalf("srv2.Sync(10): %v", err)
	}
	hub.Advance(0)
	if err := cli.Poll(); err != nil {
		t.Fatalf("cli.Poll (host 2): %v", err)
	}
	if cli.State().Round() != 22 {
		t.Fatalf("round after same-epoch Rebind = %d, want 22", cli.State().Round())
	}
	if ep, ok := cli.Epoch(); !ok || ep != 2 {
		t.Fatalf("cli.Epoch = (%d, %v), want (2, true)", ep, ok)
	}
}

func TestRoomStateRestoreSnapshotErrorsAndAtomicity(t *testing.T) {
	// Nil receiver must return ErrMalformedPacket instead of panicking.
	var nilSrv *roomstate.Server[*TableState]
	if err := nilSrv.RestoreSnapshot([]byte{1}, 2); !errors.Is(err, roomstate.ErrMalformedPacket) {
		t.Fatalf("nil Server.RestoreSnapshot = %v, want ErrMalformedPacket", err)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	tx1 := hub.AddPeer(1)
	doc := NewTableState()
	doc.SetRound(7)
	doc.SetPhase(MatchPhasePlaying)
	doc.Deck().Append("AS")
	srv := roomstate.NewServer(tx1, doc)
	srv.SetEpoch(3)

	valid, err := srv.AuthoritativeSnapshot()
	if err != nil {
		t.Fatalf("AuthoritativeSnapshot: %v", err)
	}

	// Empty, truncated, wrong-version, wrong-schema-hash, trailing-bytes, and invalid-enum payloads
	// must all fail atomically without mutating doc or epoch.
	badCases := []struct {
		name    string
		payload []byte
	}{
		{"empty", nil},
		{"truncated", valid[:len(valid)/2]},
		{"wrong_version", func() []byte { b := slices.Clone(valid); b[0] = (9 << 4) | (b[0] & 0x0f); return b }()},
		{"wrong_type", func() []byte { b := slices.Clone(valid); b[0] = (b[0] & 0xf0) | 0x0f; return b }()},
		{"wrong_schema", func() []byte { b := slices.Clone(valid); b[5] ^= 0xFF; return b }()},
		{"trailing_bytes", append(slices.Clone(valid), 0xAB)},
		{"invalid_enum", func() []byte {
			// Locate the "Phase" field name in the authoritative snapshot and corrupt its uvarint enum value.
			b := slices.Clone(valid)
			idx := bytes.Index(b, []byte("Phase"))
			if idx < 0 || idx+len("Phase")+1 >= len(b) {
				t.Fatalf("could not locate Phase field in authoritative snapshot")
			}
			// Byte after "Phase" is authTagUint (3), followed by the uvarint enum value.
			b[idx+len("Phase")+1] = 99
			return b
		}()},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := srv.RestoreSnapshot(tc.payload, 9); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if srv.Epoch() != 3 || srv.State().Round() != 7 || srv.State().Phase() != MatchPhasePlaying || !slices.Equal(srv.State().Deck().Slice(), []string{"AS"}) {
				t.Fatalf("state/epoch mutated on failed RestoreSnapshot(%s): epoch=%d round=%d phase=%v deck=%v",
					tc.name, srv.Epoch(), srv.State().Round(), srv.State().Phase(), srv.State().Deck().Slice())
			}
		})
	}
}
