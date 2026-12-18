package roomstate_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

// spyTransport wraps a netplay.Transport to record or drop packets sent by a peer.
type spyTransport struct {
	netplay.Transport
	sent     map[netplay.PeerID][][]byte
	dropNext map[netplay.PeerID]int
}

func newSpyTransport(inner netplay.Transport) *spyTransport {
	return &spyTransport{
		Transport: inner,
		sent:      make(map[netplay.PeerID][][]byte),
		dropNext:  make(map[netplay.PeerID]int),
	}
}

func (s *spyTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	cp := append([]byte(nil), payload...)
	s.sent[to] = append(s.sent[to], cp)
	if s.dropNext[to] > 0 {
		s.dropNext[to]--
		return nil
	}
	return s.Transport.Send(to, ch, payload)
}

func (s *spyTransport) lastSent(to netplay.PeerID) []byte {
	list := s.sent[to]
	if len(list) == 0 {
		return nil
	}
	return list[len(list)-1]
}

func (s *spyTransport) sentCount(to netplay.PeerID) int {
	return len(s.sent[to])
}

func (s *spyTransport) clearSent() {
	clear(s.sent)
}

func newLoopbackPair(a, b netplay.PeerID) (netplay.Transport, netplay.Transport) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	return hub.AddPeer(a), hub.AddPeer(b)
}

func TestSyncDeltaCarriesOnlyDirtyFields(t *testing.T) {
	srvTxRaw, cliTx := newLoopbackPair(1, 2)
	srvTx := newSpyTransport(srvTxRaw)

	st := NewTableState()
	st.SetPhase(MatchPhasePlaying)
	st.SetRound(1)
	st.SetTurnOwner("alice")
	st.TableCards().Set([]string{"7H-TABLE-CARD", "KS-TABLE-CARD"})
	st.SetMeta([]byte("UNCHANGED-META-BLOB-1234567890"))
	alice := st.Players().Ensure("alice")
	alice.SetName("ALICE-DISPLAY-NAME")
	alice.SetTeam("red")
	alice.SetScore(10)
	alice.Hand().Set([]string{"AS-ALICE-HAND", "QD-ALICE-HAND"})
	bob := st.Players().Ensure("bob")
	bob.SetName("BOB-DISPLAY-NAME")
	bob.SetTeam("blue")
	bob.SetScore(20)

	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "alice", Team: "red"})
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	// Tick 1: full snapshot.
	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	fullBytes := srvTx.lastSent(2)
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if cli.State().Round() != 1 || cli.State().Phase() != MatchPhasePlaying {
		t.Fatalf("unexpected initial state: round=%d phase=%v", cli.State().Round(), cli.State().Phase())
	}

	// Tick 2: no mutations -> 0 packets sent after draining ack.
	srvTx.clearSent()
	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if got := srvTx.sentCount(2); got != 0 {
		t.Fatalf("idle sync sent %d packets, want 0", got)
	}

	// Tick 3: mutate ONLY round.
	st.SetRound(2)
	if err := srv.Sync(3); err != nil {
		t.Fatal(err)
	}
	if got := srvTx.sentCount(2); got != 1 {
		t.Fatalf("dirty sync sent %d packets, want 1", got)
	}
	deltaBytes := srvTx.lastSent(2)
	if len(deltaBytes) >= len(fullBytes)/2 {
		t.Fatalf("delta too large: %d bytes vs full %d bytes", len(deltaBytes), len(fullBytes))
	}
	for _, unchanged := range []string{"ALICE-DISPLAY-NAME", "BOB-DISPLAY-NAME", "7H-TABLE-CARD", "AS-ALICE-HAND", "UNCHANGED-META-BLOB"} {
		if bytes.Contains(deltaBytes, []byte(unchanged)) {
			t.Fatalf("delta unexpectedly contains unchanged field value %q", unchanged)
		}
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if cli.State().Round() != 2 {
		t.Fatalf("client round = %d, want 2", cli.State().Round())
	}

	// Tick 4: mutate ONLY alice.score -> delta must NOT re-send bob, alice.name, or alice.hand.
	srvTx.clearSent()
	alice.SetScore(15)
	if err := srv.Sync(4); err != nil {
		t.Fatal(err)
	}
	scoreDelta := srvTx.lastSent(2)
	for _, unchanged := range []string{"ALICE-DISPLAY-NAME", "BOB-DISPLAY-NAME", "AS-ALICE-HAND", "7H-TABLE-CARD"} {
		if bytes.Contains(scoreDelta, []byte(unchanged)) {
			t.Fatalf("nested delta unexpectedly contains unchanged %q", unchanged)
		}
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	gotAlice, ok := cli.State().Players().Get("alice")
	if !ok || gotAlice.Score() != 15 || gotAlice.Name() != "ALICE-DISPLAY-NAME" {
		t.Fatalf("client alice mismatch: ok=%v score=%d name=%q", ok, gotAlice.Score(), gotAlice.Name())
	}
	stats := srv.Stats()
	if stats.FullSnapshotsSent != 1 || stats.DeltaSnapshotsSent != 2 {
		t.Fatalf("stats = %+v, want 1 full and 2 deltas", stats)
	}
}

func TestSyncCallbacksFireOnceInDeterministicOrder(t *testing.T) {
	srvTx, cliTx := newLoopbackPair(1, 2)
	st := NewTableState()
	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "amy", Team: "red"})
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	var events []string
	var unsubOnce func()
	unsubOnce = cli.State().OnRoundChange(func(prev, next uint32) {
		events = append(events, "round-once")
		unsubOnce()
	})
	cli.State().OnChange(TableStateFieldPhase, func() { events = append(events, "field:phase") })
	cli.State().OnPhaseChange(func(prev, next MatchPhase) { events = append(events, "phase:"+prev.String()+"->"+next.String()) })
	cli.State().OnChange(TableStateFieldRound, func() { events = append(events, "field:round") })
	cli.State().OnRoundChange(func(prev, next uint32) { events = append(events, "round") })
	cli.State().TableCards().OnAdd(func(idx int, card string) { events = append(events, "card+:"+card) })
	cli.State().TableCards().OnRemove(func(idx int, card string) { events = append(events, "card-:"+card) })
	cli.State().TableCards().OnChange(func(idx int, prev, next string) { events = append(events, "card~:"+prev+"->"+next) })
	cli.State().Players().OnAdd(func(key string, p *Player) {
		events = append(events, "player+:"+key)
		p.OnNameChange(func(prev, next string) { events = append(events, "pname:"+key+":"+next) })
		p.Hand().OnAdd(func(idx int, card string) { events = append(events, "hand+:"+key+":"+card) })
		p.Hand().OnRemove(func(idx int, card string) { events = append(events, "hand-:"+key+":"+card) })
	})
	cli.State().Players().OnRemove(func(key string, p *Player) { events = append(events, "player-:"+key) })
	cli.State().OnAnyChange(func() { events = append(events, "any") })

	// Mutate fields in REVERSE schema order and unsorted map key order!
	st.Players().Ensure("zoe").SetName("Zoe")
	amy := st.Players().Ensure("amy")
	amy.SetName("Amy")
	amy.Hand().Set([]string{"AH", "KS"})
	st.Players().Ensure("mid").SetName("Mid")
	st.TableCards().Set([]string{"2C", "3D"})
	st.SetRound(1)
	st.SetPhase(MatchPhasePlaying)

	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}

	wantInitial := []string{
		"field:phase",
		"phase:waiting->playing",
		"field:round",
		"round-once",
		"round",
		"card+:2C",
		"card+:3D",
		"player+:amy",
		"pname:amy:Amy",
		"hand+:amy:AH",
		"hand+:amy:KS",
		"player+:mid",
		"pname:mid:Mid",
		"player+:zoe",
		"pname:zoe:Zoe",
		"any",
	}
	if !slices.Equal(events, wantInitial) {
		t.Fatalf("initial callbacks:\ngot:  %v\nwant: %v", events, wantInitial)
	}

	// Polling again with no packets must fire ZERO callbacks.
	events = nil
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("empty poll fired %v", events)
	}

	// Delta: update round (unsubscribed listener must NOT run), replace card 0, remove card 1, remove "mid", update amy's hand.
	st.SetRound(2)
	st.TableCards().Set([]string{"9S"})
	st.Players().Delete("mid")
	amy.Hand().RemoveAt(1)

	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}

	wantDelta := []string{
		"field:round",
		"round",
		"card~:2C->9S",
		"card-:3D",
		"hand-:amy:KS",
		"player-:mid",
		"any",
	}
	if !slices.Equal(events, wantDelta) {
		t.Fatalf("delta callbacks:\ngot:  %v\nwant: %v", events, wantDelta)
	}
}

func TestSyncViewsNeverLeakHiddenFieldsOnWire(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTxRaw := hub.AddPeer(1)
	aliceTx := hub.AddPeer(2)
	bobTx := hub.AddPeer(3)
	specTx := hub.AddPeer(4)
	srvTx := newSpyTransport(srvTxRaw)

	st := NewTableState()
	st.SetPhase(MatchPhasePlaying)
	st.TableCards().Set([]string{"SHARED-ACE"})
	st.Dealer().SetOwnerID("alice")
	st.Dealer().SetLabel("Main Dealer")
	st.Dealer().SetSecretToken("DEALER-SECRET-TOKEN")
	st.TeamPlans().Set("red", "RED-TEAM-PLAN-SECRET")
	st.TeamPlans().Set("blue", "BLUE-TEAM-PLAN-SECRET")
	st.Deck().Set([]string{"DECK-TOP-SECRET", "DECK-NEXT-SECRET"})

	alice := st.Players().Ensure("alice")
	alice.SetName("Alice")
	alice.SetTeam("red")
	alice.Hand().Set([]string{"ALICE-CARD-SECRET-1", "ALICE-CARD-SECRET-2"})
	alice.SetTeamHint("ALICE-RED-HINT-SECRET")
	const serverSeed uint64 = 0xCAFEBABEDEADBEEF
	alice.SetSecretSeed(serverSeed)
	var seedLE [8]byte
	binary.LittleEndian.PutUint64(seedLE[:], serverSeed)

	bob := st.Players().Ensure("bob")
	bob.SetName("Bob")
	bob.SetTeam("blue")
	bob.Hand().Set([]string{"BOB-CARD-SECRET-1"})
	bob.SetTeamHint("BOB-BLUE-HINT-SECRET")

	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "alice", Team: "red"})
	srv.SetViewer(3, roomstate.Viewer{Owner: "bob", Team: "blue"})
	// Peer 4 is a spectator (empty owner and empty team).

	aliceCli := roomstate.NewClient(aliceTx, 1, NewTableState())
	bobCli := roomstate.NewClient(bobTx, 1, NewTableState())
	specCli := roomstate.NewClient(specTx, 1, NewTableState())

	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}

	// Audit raw wire bytes for every peer!
	aliceWire := srvTx.lastSent(2)
	bobWire := srvTx.lastSent(3)
	specWire := srvTx.lastSent(4)

	for _, forbidden := range [][]byte{
		[]byte("BOB-CARD-SECRET-1"),
		[]byte("BOB-BLUE-HINT-SECRET"),
		[]byte("BLUE-TEAM-PLAN-SECRET"),
		[]byte("DECK-TOP-SECRET"),
		[]byte("DECK-NEXT-SECRET"),
		seedLE[:],
	} {
		if bytes.Contains(aliceWire, forbidden) {
			t.Fatalf("alice full wire bytes leaked %q", forbidden)
		}
	}
	for _, forbidden := range [][]byte{
		[]byte("ALICE-CARD-SECRET-1"),
		[]byte("ALICE-CARD-SECRET-2"),
		[]byte("ALICE-RED-HINT-SECRET"),
		[]byte("RED-TEAM-PLAN-SECRET"),
		[]byte("DEALER-SECRET-TOKEN"),
		[]byte("DECK-TOP-SECRET"),
		[]byte("DECK-NEXT-SECRET"),
		seedLE[:],
	} {
		if bytes.Contains(bobWire, forbidden) {
			t.Fatalf("bob full wire bytes leaked %q", forbidden)
		}
	}
	for _, forbidden := range [][]byte{
		[]byte("ALICE-CARD-SECRET-1"),
		[]byte("BOB-CARD-SECRET-1"),
		[]byte("ALICE-RED-HINT-SECRET"),
		[]byte("BOB-BLUE-HINT-SECRET"),
		[]byte("RED-TEAM-PLAN-SECRET"),
		[]byte("BLUE-TEAM-PLAN-SECRET"),
		[]byte("DEALER-SECRET-TOKEN"),
		[]byte("DECK-TOP-SECRET"),
		seedLE[:],
	} {
		if bytes.Contains(specWire, forbidden) {
			t.Fatalf("spectator full wire bytes leaked %q", forbidden)
		}
	}

	if err := aliceCli.Poll(); err != nil {
		t.Fatal(err)
	}
	if err := bobCli.Poll(); err != nil {
		t.Fatal(err)
	}
	if err := specCli.Poll(); err != nil {
		t.Fatal(err)
	}

	// Verify decoded views.
	ap, _ := aliceCli.State().Players().Get("alice")
	if !slices.Equal(ap.Hand().Slice(), []string{"ALICE-CARD-SECRET-1", "ALICE-CARD-SECRET-2"}) {
		t.Fatalf("alice hand = %v", ap.Hand().Slice())
	}
	if aliceCli.State().Dealer().SecretToken() != "DEALER-SECRET-TOKEN" {
		t.Fatalf("alice dealer token = %q", aliceCli.State().Dealer().SecretToken())
	}
	bpOnAlice, _ := aliceCli.State().Players().Get("bob")
	if bpOnAlice.Hand().Len() != 0 || bpOnAlice.TeamHint() != "" {
		t.Fatalf("alice sees bob private fields: hand=%v hint=%q", bpOnAlice.Hand().Slice(), bpOnAlice.TeamHint())
	}
	bpOnBob, _ := bobCli.State().Players().Get("bob")
	if !slices.Equal(bpOnBob.Hand().Slice(), []string{"BOB-CARD-SECRET-1"}) {
		t.Fatalf("bob hand = %v", bpOnBob.Hand().Slice())
	}
	if plan, ok := bobCli.State().TeamPlans().Get("blue"); !ok || plan != "BLUE-TEAM-PLAN-SECRET" {
		t.Fatalf("bob blue plan = (%q, %v)", plan, ok)
	}
	if _, ok := bobCli.State().TeamPlans().Get("red"); ok {
		t.Fatal("bob should not see red team plan")
	}
	if specCli.State().TeamPlans().Len() != 0 || specCli.State().Deck().Len() != 0 {
		t.Fatal("spectator should not see team plans or server deck")
	}

	// Tick 2: mutate ONLY Alice's hand and the server deck -> Bob & Spectator must receive 0 packets!
	srvTx.clearSent()
	alice.Hand().Append("ALICE-CARD-SECRET-3")
	st.Deck().RemoveAt(0)
	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if srvTx.sentCount(2) != 1 {
		t.Fatalf("alice delta count = %d, want 1", srvTx.sentCount(2))
	}
	if bytes.Contains(srvTx.lastSent(2), []byte("DECK-NEXT-SECRET")) {
		t.Fatal("alice delta leaked server deck")
	}
	if srvTx.sentCount(3) != 0 {
		t.Fatalf("bob should receive 0 packets for alice/deck mutation, got %d", srvTx.sentCount(3))
	}
	if srvTx.sentCount(4) != 0 {
		t.Fatalf("spectator should receive 0 packets for alice/deck mutation, got %d", srvTx.sentCount(4))
	}
}

func TestSyncViewTransitionSendsExplicitRemoval(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTxRaw := hub.AddPeer(1)
	aliceTx := hub.AddPeer(2)
	bobTx := hub.AddPeer(3)
	carolTx := hub.AddPeer(4)
	srvTx := newSpyTransport(srvTxRaw)

	st := NewTableState()
	st.Dealer().SetOwnerID("alice")
	st.Dealer().SetSecretToken("TOP-SECRET-TOKEN")
	st.TeamPlans().Set("red", "RED-RUSH")
	st.TeamPlans().Set("blue", "BLUE-HOLD")
	alice := st.Players().Ensure("alice")
	alice.SetTeam("red")
	alice.SetTeamHint("ALICE-TEAM-SECRET")

	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "alice", Team: "red"})
	srv.SetViewer(3, roomstate.Viewer{Owner: "bob", Team: "blue"})
	srv.SetViewer(4, roomstate.Viewer{Owner: "carol", Team: "green"})

	aliceCli := roomstate.NewClient(aliceTx, 1, NewTableState())
	bobCli := roomstate.NewClient(bobTx, 1, NewTableState())
	carolCli := roomstate.NewClient(carolTx, 1, NewTableState())

	// Initial sync + ack.
	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*roomstate.Client[*TableState]{aliceCli, bobCli, carolCli} {
		if err := c.Poll(); err != nil {
			t.Fatal(err)
		}
	}

	var aliceRedacted, bobReceived string
	aliceCli.State().Dealer().OnSecretTokenChange(func(prev, next string) {
		aliceRedacted = prev + "->" + next
	})
	bobCli.State().Dealer().OnSecretTokenChange(func(prev, next string) {
		bobReceived = prev + "->" + next
	})

	// Transfer dealer ownership from alice to bob.
	srvTx.clearSent()
	st.Dealer().SetOwnerID("bob")
	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(srvTx.lastSent(4), []byte("TOP-SECRET-TOKEN")) {
		t.Fatal("carol wire bytes leaked dealer secret token during handoff")
	}
	for _, c := range []*roomstate.Client[*TableState]{aliceCli, bobCli, carolCli} {
		if err := c.Poll(); err != nil {
			t.Fatal(err)
		}
	}
	if aliceRedacted != "TOP-SECRET-TOKEN->" || aliceCli.State().Dealer().SecretToken() != "" {
		t.Fatalf("alice did not receive redaction: transition=%q token=%q", aliceRedacted, aliceCli.State().Dealer().SecretToken())
	}
	if bobReceived != "->TOP-SECRET-TOKEN" || bobCli.State().Dealer().SecretToken() != "TOP-SECRET-TOKEN" {
		t.Fatalf("bob did not receive token: transition=%q token=%q", bobReceived, bobCli.State().Dealer().SecretToken())
	}

	// Switch Bob's viewer team from blue to red via SetViewer -> blue plan removed, red plan + alice team_hint added!
	var bobPlanEvents []string
	bobCli.State().TeamPlans().OnRemove(func(k, v string) { bobPlanEvents = append(bobPlanEvents, "-"+k+":"+v) })
	bobCli.State().TeamPlans().OnAdd(func(k, v string) { bobPlanEvents = append(bobPlanEvents, "+"+k+":"+v) })

	srv.SetViewer(3, roomstate.Viewer{Owner: "bob", Team: "red"})
	if err := srv.Sync(3); err != nil {
		t.Fatal(err)
	}
	if err := bobCli.Poll(); err != nil {
		t.Fatal(err)
	}
	wantPlanEvents := []string{"-blue:BLUE-HOLD", "+red:RED-RUSH"}
	if !slices.Equal(bobPlanEvents, wantPlanEvents) {
		t.Fatalf("bob plan transition = %v, want %v", bobPlanEvents, wantPlanEvents)
	}
	aliceOnBob, _ := bobCli.State().Players().Get("alice")
	if aliceOnBob.TeamHint() != "ALICE-TEAM-SECRET" {
		t.Fatalf("bob after joining red team: alice.TeamHint = %q", aliceOnBob.TeamHint())
	}
}

func TestSyncPacketLossOutOfOrderAndResyncRecovery(t *testing.T) {
	srvTxRaw, cliTxRaw := newLoopbackPair(1, 2)
	srvTx := newSpyTransport(srvTxRaw)
	cliTx := newSpyTransport(cliTxRaw)

	st := NewTableState()
	st.SetRound(1)
	srv := roomstate.NewServer(srvTx, st)
	srv.SetHistoryCap(2)
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	// 1. Drop initial full snapshot -> next Sync resends and client converges.
	srvTx.dropNext[2] = 1
	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, ok := cli.LatestTick(); ok {
		t.Fatal("client should have no tick after dropped full snapshot")
	}
	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if tick, ok := cli.LatestTick(); !ok || tick != 2 || cli.State().Round() != 1 {
		t.Fatalf("after recovery: tick=(%d,%v) round=%d", tick, ok, cli.State().Round())
	}

	// 2. Drop delta on tick 3 -> tick 4 resends cumulative delta from baseline 2!
	srvTx.dropNext[2] = 1
	st.SetRound(3)
	if err := srv.Sync(3); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	st.TableCards().Append("AS")
	if err := srv.Sync(4); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if cli.State().Round() != 3 || !slices.Equal(cli.State().TableCards().Slice(), []string{"AS"}) {
		t.Fatalf("after dropped delta recovery: round=%d cards=%v", cli.State().Round(), cli.State().TableCards().Slice())
	}

	// 3. Drop client ack(4) -> server still diffs from tick 2 -> client rebases cleanly without duplicate callbacks!
	var cardAdds []string
	cli.State().TableCards().OnAdd(func(i int, c string) { cardAdds = append(cardAdds, c) })
	cliTx.dropNext[1] = 1
	st.SetRound(4)
	if err := srv.Sync(5); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	// Tick 5's ack was dropped on cliTx; tick 6 diffs from tick 4 (or earlier) and adds KH.
	st.TableCards().Append("KH")
	if err := srv.Sync(6); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cardAdds, []string{"KH"}) {
		t.Fatalf("rebased card adds = %v, want [KH] (no duplicate AS)", cardAdds)
	}

	// 4. Evict baseline from server history (historyCap=2) while dropping deltas -> server falls back to full snapshot!
	cliTx.dropNext[1] = 10
	for tick := uint32(7); tick <= 10; tick++ {
		st.SetRound(tick)
		srvTx.dropNext[2] = 1
		if err := srv.Sync(tick); err != nil {
			t.Fatal(err)
		}
	}
	cliTx.dropNext[1] = 0
	st.SetRound(11)
	if err := srv.Sync(11); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if cli.State().Round() != 11 {
		t.Fatalf("after history eviction resync: round=%d, want 11", cli.State().Round())
	}

	// 5. Epoch switch (match restart): client resets old state and applies new epoch.
	var removedCards []string
	cli.State().TableCards().OnRemove(func(i int, c string) { removedCards = append(removedCards, c) })
	oldEpoch := srv.Epoch()
	srv.SetEpoch(oldEpoch + 1)
	st.SetRound(1)
	st.TableCards().Clear()
	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if ep, ok := cli.Epoch(); !ok || ep != oldEpoch+1 {
		t.Fatalf("epoch = (%d,%v), want %d", ep, ok, oldEpoch+1)
	}
	if !slices.Equal(removedCards, []string{"AS", "KH"}) {
		t.Fatalf("epoch reset removals = %v, want [AS KH]", removedCards)
	}
}

func TestSyncSplitLargeFullSnapshot(t *testing.T) {
	srvTx, cliTx := newLoopbackPair(1, 2)
	st := NewTableState()
	st.SetRound(42)
	cards := make([]string, 64)
	for i := range cards {
		cards[i] = "CARD-LONG-IDENTIFIER-0000000000"
	}
	st.TableCards().Set(cards)

	srv := roomstate.NewServer(srvTx, st)
	srv.SetMaxSnapshotSize(256)
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if srv.Stats().PacketsSent < 4 {
		t.Fatalf("expected split full snapshot (>4 parts), sent %d packets", srv.Stats().PacketsSent)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if cli.State().Round() != 42 || cli.State().TableCards().Len() != 64 {
		t.Fatalf("reassembled state mismatch: round=%d cards=%d", cli.State().Round(), cli.State().TableCards().Len())
	}
}

func TestSyncLateJoinWithGameserverRoomsSnapshot(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	aliceTx := hub.AddPeer(2)
	charlieTx := hub.AddPeer(3)

	st := NewTableState()
	st.SetPhase(MatchPhasePlaying)
	st.SetRound(3)
	st.TableCards().Set([]string{"10H", "JD"})
	st.TeamPlans().Set("red", "RED-LATE-PLAN")
	st.Deck().Set([]string{"SECRET-DECK-CARD"})
	alice := st.Players().Ensure("alice")
	alice.SetName("Alice")
	alice.SetTeam("red")
	alice.Hand().Set([]string{"ALICE-PRIVATE-ACE"})

	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "alice", Team: "red"})

	rooms := gameserver.NewRooms()
	rooms.Snapshot = func(r *gameserver.Room) []byte {
		return srv.Snapshot(uint32(r.Tick()), roomstate.Viewer{})
	}
	room, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	room.Advance()
	room.Advance()

	aliceCli := roomstate.NewClient(aliceTx, 1, NewTableState())
	if err := srv.Sync(uint32(room.Tick())); err != nil {
		t.Fatal(err)
	}
	if err := aliceCli.Poll(); err != nil {
		t.Fatal(err)
	}

	// Charlie late-joins the running match and receives Rooms.Snapshot!
	join, err := rooms.Join(room.ID(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(join.Snapshot) == 0 {
		t.Fatal("expected non-empty late-join snapshot from Rooms.Snapshot")
	}
	// Public join snapshot MUST NOT leak Alice's hand, team plan, or server deck!
	for _, secret := range []string{"ALICE-PRIVATE-ACE", "RED-LATE-PLAN", "SECRET-DECK-CARD"} {
		if bytes.Contains(join.Snapshot, []byte(secret)) {
			t.Fatalf("Rooms.Snapshot leaked %q", secret)
		}
	}

	charlieCli := roomstate.NewClient(charlieTx, 1, NewTableState())
	var tableCardAdds []string
	charlieCli.State().TableCards().OnAdd(func(i int, c string) {
		tableCardAdds = append(tableCardAdds, c)
	})
	if err := charlieCli.ApplySnapshot(join.Snapshot); err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}
	if charlieCli.State().Round() != 3 || !slices.Equal(tableCardAdds, []string{"10H", "JD"}) {
		t.Fatalf("charlie after ApplySnapshot: round=%d adds=%v", charlieCli.State().Round(), tableCardAdds)
	}

	// Server registers Charlie's viewer & deals Charlie's private hand, then syncs next tick.
	srv.RecordSnapshot(3, uint32(room.Tick()), roomstate.Viewer{})
	srv.SetViewer(3, roomstate.Viewer{Owner: "charlie", Team: "red"})
	charlie := st.Players().Ensure("charlie")
	charlie.SetName("Charlie")
	charlie.SetTeam("red")
	charlie.Hand().Set([]string{"CHARLIE-7D", "CHARLIE-8C"})
	room.Advance()
	if err := srv.Sync(uint32(room.Tick())); err != nil {
		t.Fatal(err)
	}
	if err := charlieCli.Poll(); err != nil {
		t.Fatal(err)
	}

	// Table cards MUST NOT fire duplicate OnAdd callbacks!
	if !slices.Equal(tableCardAdds, []string{"10H", "JD"}) {
		t.Fatalf("duplicate tableCardAdds after personalized sync: %v", tableCardAdds)
	}
	cp, ok := charlieCli.State().Players().Get("charlie")
	if !ok || !slices.Equal(cp.Hand().Slice(), []string{"CHARLIE-7D", "CHARLIE-8C"}) {
		t.Fatalf("charlie hand = %v (ok=%v)", cp.Hand().Slice(), ok)
	}
	if plan, ok := charlieCli.State().TeamPlans().Get("red"); !ok || plan != "RED-LATE-PLAN" {
		t.Fatalf("charlie red plan = (%q, %v)", plan, ok)
	}
	// Charlie still cannot see Alice's private hand.
	apOnCharlie, _ := charlieCli.State().Players().Get("alice")
	if apOnCharlie.Hand().Len() != 0 {
		t.Fatalf("charlie sees alice hand: %v", apOnCharlie.Hand().Slice())
	}
}

func TestMalformedPacketsRejectedAtomically(t *testing.T) {
	st := NewTableState()
	st.SetPhase(MatchPhasePlaying)
	st.SetRound(7)
	st.TableCards().Set([]string{"AS", "KH"})
	p := st.Players().Ensure("alice")
	p.SetName("Alice")
	p.SetScore(99)
	p.Hand().Set([]string{"QD"})

	full := st.AppendFull(nil, roomstate.Viewer{Owner: "alice"})

	// 1. Every truncated prefix of a full snapshot must be rejected without mutating target.
	for cut := 0; cut < len(full); cut++ {
		target := NewTableState()
		target.SetRound(555)
		if _, err := target.ApplyFull(full[:cut]); err == nil {
			t.Fatalf("ApplyFull accepted truncated prefix %d/%d", cut, len(full))
		}
		if target.Round() != 555 || target.Players().Len() != 0 {
			t.Fatalf("ApplyFull partially mutated target on cut %d", cut)
		}
	}

	// 2. Trailing bytes rejected.
	target := NewTableState()
	target.SetRound(555)
	if _, err := target.ApplyFull(append(append([]byte(nil), full...), 0x00)); !errors.Is(err, roomstate.ErrTrailingBytes) {
		t.Fatalf("trailing bytes err = %v, want ErrTrailingBytes", err)
	}
	if target.Round() != 555 {
		t.Fatal("trailing bytes mutated target")
	}

	// 3. Delta truncation & forged packets.
	base := st.CloneDocument()
	st.SetRound(8)
	st.TableCards().Append("JC")
	p.SetScore(100)
	delta, changed := st.AppendDelta(nil, base, roomstate.Viewer{Owner: "alice"}, roomstate.Viewer{Owner: "alice"})
	if !changed {
		t.Fatal("expected non-empty delta")
	}
	for cut := 0; cut < len(delta); cut++ {
		c := base.CloneDocument().(*TableState)
		if _, err := c.ApplyDelta(delta[:cut]); err == nil {
			t.Fatalf("ApplyDelta accepted truncated prefix %d/%d", cut, len(delta))
		}
		if c.Round() != 7 || c.TableCards().Len() != 2 {
			t.Fatalf("ApplyDelta partially mutated target on cut %d", cut)
		}
	}

	// 4. Forged packets: invalid enum, server mask bit, overlapping update/redact mask, OOM collection count, invalid bool, bad schema hash, bad protocol version.
	forgedFull := []struct {
		name string
		data []byte
		want error
	}{
		{
			name: "server view bit set",
			data: []byte{0x00, 0x02}, // bit 8 = deck (view: server) -> bit 0 of byte 1! Wait: deck is field index 8 (byte 1 bit 0)
			want: roomstate.ErrInvalidMask,
		},
		{
			name: "reserved high mask bit set",
			data: []byte{0x00, 0x80}, // TableState has 10 fields -> bits 10..15 reserved
			want: roomstate.ErrInvalidMask,
		},
		{
			name: "invalid enum value",
			data: []byte{0x01, 0x00, 99}, // field 0 = phase (MatchPhase), 99 is invalid
			want: roomstate.ErrInvalidEnum,
		},
		{
			name: "oom list count",
			data: append([]byte{0x10, 0x00}, binary.AppendUvarint(nil, 1_000_000)...), // field 4 = table_cards
			want: roomstate.ErrCollectionTooLarge,
		},
		{
			name: "oom meta bytes beyond maxLength 256",
			data: append([]byte{0x00, 0x02}, binary.AppendUvarint(nil, 500)...), // field 9 = meta (byte 1 bit 1 = 0x02)
			want: roomstate.ErrBytesTooLarge,
		},
	}
	// Fix bit index for deck (field index 8 = byte 1 bit 0 = 0x01).
	forgedFull[0].data = []byte{0x00, 0x01}

	for _, tc := range forgedFull {
		t.Run("full/"+tc.name, func(t *testing.T) {
			c := NewTableState()
			c.SetRound(123)
			_, err := c.ApplyFull(tc.data)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ApplyFull(%s) = %v, want %v", tc.name, err, tc.want)
			}
			if c.Round() != 123 {
				t.Fatalf("forged full packet mutated state")
			}
		})
	}

	// Overlapping updateMask and redactMask on delta.
	c := NewTableState()
	c.SetRound(123)
	if _, err := c.ApplyDelta([]byte{0x02, 0x00, 0x02, 0x00}); !errors.Is(err, roomstate.ErrInvalidMask) {
		t.Fatalf("overlapping mask err = %v, want ErrInvalidMask", err)
	}
	if c.Round() != 123 {
		t.Fatal("overlapping mask mutated state")
	}

	// Wrong protocol version and wrong schema hash via Client.ApplySnapshot.
	srv := roomstate.NewServer[*TableState](nil, st)
	snap := srv.Snapshot(1, roomstate.Viewer{Owner: "alice"})

	badVer := append([]byte(nil), snap...)
	badVer[0] = (9 << 4) | 1
	cli := roomstate.NewClient[*TableState](nil, 1, NewTableState())
	if err := cli.ApplySnapshot(badVer); !errors.Is(err, roomstate.ErrProtocolVersion) {
		t.Fatalf("bad version err = %v, want ErrProtocolVersion", err)
	}

	badHash := append([]byte(nil), snap...)
	badHash[5] ^= 0xff
	if err := cli.ApplySnapshot(badHash); !errors.Is(err, roomstate.ErrSchemaMismatch) {
		t.Fatalf("bad hash err = %v, want ErrSchemaMismatch", err)
	}
}

func TestSyncMapDeleteReinsertAndStructReplaceNeverDropDeltas(t *testing.T) {
	srvTx, cliTx := newLoopbackPair(1, 2)
	st := NewTableState()
	alice := st.Players().Ensure("alice")
	alice.SetName("Alice-V1")
	alice.SetScore(10)
	st.Dealer().SetOwnerID("alice")
	st.Dealer().SetLabel("Dealer-V1")

	srv := roomstate.NewServer(srvTx, st)
	srv.SetViewer(2, roomstate.Viewer{Owner: "alice"})
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}

	// Delete "alice" and reinsert a brand new Player struct with the exact same local mutation count.
	// With per-struct versions, appendDelta falsely short-circuited and dropped the update!
	st.Players().Delete("alice")
	alice2 := NewPlayer()
	alice2.SetName("Alice-V2")
	alice2.SetScore(20)
	st.Players().Set("alice", alice2)

	// Replace Dealer with a freshly created DealerInfo having the exact same local mutation count.
	dealer2 := NewDealerInfo()
	dealer2.SetOwnerID("alice")
	dealer2.SetLabel("Dealer-V2")
	st.SetDealer(dealer2)

	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}

	gotAlice, ok := cli.State().Players().Get("alice")
	if !ok || gotAlice.Name() != "Alice-V2" || gotAlice.Score() != 20 {
		t.Fatalf("after delete+reinsert: ok=%v name=%q score=%d, want Alice-V2 / 20", ok, gotAlice.Name(), gotAlice.Score())
	}
	if cli.State().Dealer().Label() != "Dealer-V2" {
		t.Fatalf("after SetDealer: label=%q, want Dealer-V2", cli.State().Dealer().Label())
	}
}

func TestMalformedWireOOMAndPhantomListDeltaRejected(t *testing.T) {
	// TableState field indices:
	// 4 = table_cards (bit 0x10 in byte 0), 5 = players (bit 0x20 in byte 0).
	t.Run("full list count exceeds remaining bytes", func(t *testing.T) {
		c := NewTableState()
		c.SetRound(77)
		pkt := append([]byte{0x10, 0x00}, binary.AppendUvarint(nil, 50000)...)
		if _, err := c.ApplyFull(pkt); !errors.Is(err, roomstate.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
		}
		if c.Round() != 77 || c.TableCards().Len() != 0 {
			t.Fatal("malformed full list mutated state")
		}
	})

	t.Run("full map count exceeds remaining bytes", func(t *testing.T) {
		c := NewTableState()
		c.SetRound(77)
		pkt := append([]byte{0x20, 0x00}, binary.AppendUvarint(nil, 50000)...)
		if _, err := c.ApplyFull(pkt); !errors.Is(err, roomstate.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
		}
		if c.Round() != 77 || c.Players().Len() != 0 {
			t.Fatal("malformed full map mutated state")
		}
	})

	t.Run("delta list phantom growth OOM bomb", func(t *testing.T) {
		c := NewTableState()
		// updateMask={0x10,0x00}, redactMask={0x00,0x00}, newLen=50000, changedCount=0
		pkt := []byte{0x10, 0x00, 0x00, 0x00}
		pkt = binary.AppendUvarint(pkt, 50000)
		pkt = binary.AppendUvarint(pkt, 0)
		if _, err := c.ApplyDelta(pkt); !errors.Is(err, roomstate.ErrMalformedPacket) {
			t.Fatalf("err = %v, want ErrMalformedPacket", err)
		}
		if c.TableCards().Len() != 0 {
			t.Fatalf("phantom list growth mutated len to %d", c.TableCards().Len())
		}
	})

	t.Run("delta list missing newly added index", func(t *testing.T) {
		c := NewTableState()
		c.TableCards().Set([]string{"AS"})
		// oldLen=1, newLen=2, changedCount=1, but changed idx=0 (not idx=1) -> phantom element at idx=1.
		pkt := []byte{0x10, 0x00, 0x00, 0x00}
		pkt = binary.AppendUvarint(pkt, 2) // newLen
		pkt = binary.AppendUvarint(pkt, 1) // changedCount
		pkt = binary.AppendUvarint(pkt, 0) // idx=0 (existing), idx=1 missing!
		pkt = roomstate.AppendString(pkt, "KH")
		if _, err := c.ApplyDelta(pkt); !errors.Is(err, roomstate.ErrMalformedPacket) {
			t.Fatalf("err = %v, want ErrMalformedPacket", err)
		}
		if !slices.Equal(c.TableCards().Slice(), []string{"AS"}) {
			t.Fatalf("phantom list delta mutated state to %v", c.TableCards().Slice())
		}
	})

	t.Run("delta map remCount exceeds remaining bytes", func(t *testing.T) {
		c := NewTableState()
		pkt := []byte{0x20, 0x00, 0x00, 0x00}
		pkt = binary.AppendUvarint(pkt, 50000) // remCount
		if _, err := c.ApplyDelta(pkt); !errors.Is(err, roomstate.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
		}
	})

	t.Run("delta map updCount exceeds remaining bytes", func(t *testing.T) {
		c := NewTableState()
		pkt := []byte{0x20, 0x00, 0x00, 0x00}
		pkt = binary.AppendUvarint(pkt, 0)     // remCount
		pkt = binary.AppendUvarint(pkt, 50000) // updCount
		if _, err := c.ApplyDelta(pkt); !errors.Is(err, roomstate.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
		}
	})
}

func TestSyncSplitSnapshotStalePartAndMismatchedCount(t *testing.T) {
	srvTxRaw, cliTx := newLoopbackPair(1, 2)
	srvTx := newSpyTransport(srvTxRaw)

	st := NewTableState()
	st.SetRound(10)
	cards := make([]string, 32)
	for i := range cards {
		cards[i] = "SPLIT-CARD-PAYLOAD-000000000000"
	}
	st.TableCards().Set(cards)

	srv := roomstate.NewServer(srvTx, st)
	srv.SetMaxSnapshotSize(256)

	// Capture parts for tick 5 and tick 10 without delivering them automatically.
	srvTx.dropNext[2] = 100
	if err := srv.Sync(5); err != nil {
		t.Fatal(err)
	}
	tick5Parts := slices.Clone(srvTx.sent[2])
	srvTx.clearSent()

	st.SetRound(100)
	srvTx.dropNext[2] = 100
	if err := srv.Sync(10); err != nil {
		t.Fatal(err)
	}
	tick10Parts := slices.Clone(srvTx.sent[2])
	if len(tick10Parts) < 2 || len(tick5Parts) < 2 {
		t.Fatalf("expected multi-part snapshots, got tick5=%d tick10=%d", len(tick5Parts), len(tick10Parts))
	}

	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	// Deliver part 0 of tick 10, then a delayed part 0 of tick 5 (must NOT clobber tick 10 assembly!).
	if err := srvTxRaw.Send(2, netplay.ChannelUnreliable, tick10Parts[0]); err != nil {
		t.Fatal(err)
	}
	if err := srvTxRaw.Send(2, netplay.ChannelUnreliable, tick5Parts[0]); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, ok := cli.LatestTick(); ok {
		t.Fatal("client should not have applied incomplete snapshot")
	}

	// Deliver remaining parts of tick 10 -> must reassemble and apply round=100!
	for _, p := range tick10Parts[1:] {
		if err := srvTxRaw.Send(2, netplay.ChannelUnreliable, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := cli.Poll(); err != nil {
		t.Fatalf("Poll after remaining tick 10 parts: %v", err)
	}
	if tick, ok := cli.LatestTick(); !ok || tick != 10 || cli.State().Round() != 100 {
		t.Fatalf("after reassembly: tick=(%d,%v) round=%d, want tick=10 round=100", tick, ok, cli.State().Round())
	}
}

func TestSyncCallbackSeesNewTickAndAllowsReset(t *testing.T) {
	srvTx, cliTx := newLoopbackPair(1, 2)
	st := NewTableState()
	st.SetRound(1)
	srv := roomstate.NewServer(srvTx, st)
	cli := roomstate.NewClient(cliTx, 1, NewTableState())

	var seenTick uint32
	var seenOK bool
	cli.State().OnRoundChange(func(prev, next uint32) {
		seenTick, seenOK = cli.LatestTick()
	})

	if err := srv.Sync(1); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if !seenOK || seenTick != 1 {
		t.Fatalf("callback saw LatestTick=(%d,%v), want (1,true)", seenTick, seenOK)
	}

	// On delta tick 2, callback calls cli.Reset(); Poll must NOT overwrite the reset!
	resetOnTwo := true
	cli.State().OnRoundChange(func(prev, next uint32) {
		if resetOnTwo && next == 2 {
			resetOnTwo = false
			cli.Reset()
		}
	})
	st.SetRound(2)
	if err := srv.Sync(2); err != nil {
		t.Fatal(err)
	}
	if err := cli.Poll(); err != nil {
		t.Fatal(err)
	}
	if tick, ok := cli.LatestTick(); ok {
		t.Fatalf("LatestTick after Reset inside callback = (%d,%v), want (_,false)", tick, ok)
	}
	if cli.State().Round() != 0 {
		t.Fatalf("Round after Reset inside callback = %d, want 0", cli.State().Round())
	}
}

// A tick's baseline is fixed the first time Snapshot or Sync records it. Re-recording the same tick after the state changed must not replace the baseline a peer already received, or the peer's acknowledgement of that tick would establish a state it never saw and the changes would never be sent.
func TestSyncKeepsRecordedTickBaseline(t *testing.T) {
	t.Run("snapshot after sync at the same tick", func(t *testing.T) {
		srvTx, aliceTx := newLoopbackPair(1, 2)
		st := NewTableState()
		st.SetRound(1)
		srv := roomstate.NewServer(srvTx, st)
		alice := roomstate.NewClient(aliceTx, 1, NewTableState())

		if err := srv.Sync(1); err != nil {
			t.Fatal(err)
		}
		if err := alice.Poll(); err != nil {
			t.Fatal(err)
		}
		st.SetRound(2)
		if err := srv.Sync(2); err != nil {
			t.Fatal(err)
		}
		if err := alice.Poll(); err != nil {
			t.Fatal(err)
		}
		if got := alice.State().Round(); got != 2 {
			t.Fatalf("alice round after tick 2 = %d, want 2", got)
		}

		// The game mutates state while still at tick 2, and a late joiner asks for a snapshot of tick 2.
		st.SetRound(3)
		joiner := roomstate.NewClient(nil, 1, NewTableState())
		if err := joiner.ApplySnapshot(srv.Snapshot(2, roomstate.Viewer{})); err != nil {
			t.Fatal(err)
		}
		if got := joiner.State().Round(); got != 2 {
			t.Fatalf("snapshot of tick 2 carries round %d, want the recorded 2", got)
		}

		if err := srv.Sync(3); err != nil {
			t.Fatal(err)
		}
		if err := alice.Poll(); err != nil {
			t.Fatal(err)
		}
		if got := alice.State().Round(); got != 3 {
			t.Fatalf("alice round after tick 3 = %d, want 3", got)
		}
	})

	t.Run("sync after snapshot at the same tick", func(t *testing.T) {
		srvTx, joinTx := newLoopbackPair(1, 3)
		st := NewTableState()
		st.SetRound(5)
		srv := roomstate.NewServer(srvTx, st)
		joiner := roomstate.NewClient(joinTx, 1, NewTableState())

		snap := srv.Snapshot(5, roomstate.Viewer{})
		srv.RecordSnapshot(3, 5, roomstate.Viewer{})
		st.SetRound(6)
		// The joiner has not acknowledged yet, so Sync sends it a full snapshot of tick 5, which must match the one it gets out of band.
		if err := srv.Sync(5); err != nil {
			t.Fatal(err)
		}
		if err := joiner.ApplySnapshot(snap); err != nil {
			t.Fatal(err)
		}
		if err := joiner.Poll(); err != nil {
			t.Fatal(err)
		}
		if got := joiner.State().Round(); got != 5 {
			t.Fatalf("joiner round at tick 5 = %d, want 5", got)
		}

		if err := srv.Sync(6); err != nil {
			t.Fatal(err)
		}
		if err := joiner.Poll(); err != nil {
			t.Fatal(err)
		}
		if got := joiner.State().Round(); got != 6 {
			t.Fatalf("joiner round after tick 6 = %d, want 6", got)
		}
	})
}
