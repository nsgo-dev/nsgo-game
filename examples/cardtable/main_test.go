package main

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

type captureTransport struct {
	netplay.Transport
	wireByPeer map[netplay.PeerID][][]byte
}

func (c *captureTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	c.wireByPeer[to] = append(c.wireByPeer[to], append([]byte(nil), payload...))
	return c.Transport.Send(to, ch, payload)
}

func TestGeneratedTableUpToDate(t *testing.T) {
	s, err := roomstate.LoadFile("table.roomstate.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{
		Package:    "main",
		SourceName: "table.roomstate.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("table_roomstate.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("table_roomstate.go is out of date; run go generate ./...")
	}
}

func TestCardTableHiddenHandsSharedTableAndLateJoin(t *testing.T) {
	var capTx *captureTransport
	m, err := NewMatch(func(inner netplay.Transport) netplay.Transport {
		capTx = &captureTransport{
			Transport:  inner,
			wireByPeer: make(map[netplay.PeerID][][]byte),
		}
		return capTx
	})
	if err != nil {
		t.Fatal(err)
	}

	var aliceEvents []string
	m.Clients[peerAlice].State().TableCards().OnAdd(func(i int, card string) {
		aliceEvents = append(aliceEvents, "table+:"+card)
	})
	m.Clients[peerAlice].State().OnActiveSeatChange(func(prev, next string) {
		aliceEvents = append(aliceEvents, "turn:"+next)
	})

	if err := m.DealHands(); err != nil {
		t.Fatal(err)
	}

	// Verify wire bytes sent to Alice NEVER contain Bob's hand, Bob's team signal, or the server draw pile.
	for _, pkt := range capTx.wireByPeer[peerAlice] {
		for _, secret := range []string{"QC-BOB-ONLY", "10S-BOB-ONLY", "SOUTH-PASS", "DECK-ACE-SPADES", "DECK-TWO-CLUBS"} {
			if bytes.Contains(pkt, []byte(secret)) {
				t.Fatalf("wire packet to Alice leaked %q", secret)
			}
		}
	}
	// Verify wire bytes sent to Bob NEVER contain Alice's hand, Alice's team signal, or the server draw pile.
	for _, pkt := range capTx.wireByPeer[peerBob] {
		for _, secret := range []string{"AS-ALICE-ONLY", "KD-ALICE-ONLY", "NORTH-TRUMP-HEARTS", "DECK-ACE-SPADES", "DECK-TWO-CLUBS"} {
			if bytes.Contains(pkt, []byte(secret)) {
				t.Fatalf("wire packet to Bob leaked %q", secret)
			}
		}
	}

	// Both players see the shared table card and only their own hidden hand.
	aliceOwn, _ := m.Clients[peerAlice].State().Seats().Get("alice")
	bobOnAlice, _ := m.Clients[peerAlice].State().Seats().Get("bob")
	if !slices.Equal(aliceOwn.Hand().Slice(), []string{"AS-ALICE-ONLY", "KD-ALICE-ONLY"}) {
		t.Fatalf("alice hand = %v", aliceOwn.Hand().Slice())
	}
	if bobOnAlice.Hand().Len() != 0 {
		t.Fatalf("alice should not see bob hand, got %v", bobOnAlice.Hand().Slice())
	}
	if !slices.Equal(m.Clients[peerBob].State().TableCards().Slice(), []string{"7H"}) {
		t.Fatalf("bob table cards = %v", m.Clients[peerBob].State().TableCards().Slice())
	}

	// Alice plays her first card onto the shared table -> now visible to Bob via delta.
	played, err := m.PlayCard("alice", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if played != "AS-ALICE-ONLY" {
		t.Fatalf("played = %q, want AS-ALICE-ONLY", played)
	}
	if !slices.Equal(m.Clients[peerBob].State().TableCards().Slice(), []string{"7H", "AS-ALICE-ONLY"}) {
		t.Fatalf("bob table cards after play = %v", m.Clients[peerBob].State().TableCards().Slice())
	}
	// Alice's remaining hidden card must STILL never appear in Bob's wire bytes.
	for _, pkt := range capTx.wireByPeer[peerBob] {
		if bytes.Contains(pkt, []byte("KD-ALICE-ONLY")) {
			t.Fatal("bob wire bytes leaked Alice's remaining hidden card")
		}
	}

	// Deterministic callback order on Alice: active_seat comes before table_cards in schema order.
	wantAliceEvents := []string{"turn:alice", "table+:7H", "turn:bob", "table+:AS-ALICE-ONLY"}
	if !slices.Equal(aliceEvents, wantAliceEvents) {
		t.Fatalf("alice events = %v, want %v", aliceEvents, wantAliceEvents)
	}

	// Carol late-joins on team "north" via gameserver.Rooms.Snapshot.
	carolCli, joinSnap, err := m.LateJoin(peerCarol, "carol", "north", []string{"JH-CAROL-ONLY"})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"KD-ALICE-ONLY", "QC-BOB-ONLY", "NORTH-TRUMP-HEARTS", "DECK-ACE-SPADES"} {
		if bytes.Contains(joinSnap, []byte(secret)) {
			t.Fatalf("public join snapshot leaked %q", secret)
		}
	}
	if !slices.Equal(carolCli.State().TableCards().Slice(), []string{"7H", "AS-ALICE-ONLY"}) {
		t.Fatalf("carol table cards = %v", carolCli.State().TableCards().Slice())
	}
	carolOwn, ok := carolCli.State().Seats().Get("carol")
	if !ok || !slices.Equal(carolOwn.Hand().Slice(), []string{"JH-CAROL-ONLY"}) {
		t.Fatalf("carol hand = %v (ok=%v)", carolOwn.Hand().Slice(), ok)
	}
	// Carol shares team "north" with Alice, so Carol sees Alice's team signal, NOT Alice's hand!
	aliceOnCarol, _ := carolCli.State().Seats().Get("alice")
	if aliceOnCarol.Signal() != "NORTH-TRUMP-HEARTS" || aliceOnCarol.Hand().Len() != 0 {
		t.Fatalf("carol view of alice: signal=%q hand=%v", aliceOnCarol.Signal(), aliceOnCarol.Hand().Slice())
	}
	// Carol never receives Bob's hand or south team signal in wire bytes.
	for _, pkt := range capTx.wireByPeer[peerCarol] {
		for _, secret := range []string{"KD-ALICE-ONLY", "QC-BOB-ONLY", "10S-BOB-ONLY", "SOUTH-PASS", "DECK-ACE-SPADES"} {
			if bytes.Contains(pkt, []byte(secret)) {
				t.Fatalf("wire packet to Carol leaked %q", secret)
			}
		}
	}
}
