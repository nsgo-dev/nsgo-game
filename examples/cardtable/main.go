//go:generate go run ../../cmd/game roomstate -in table.roomstate.yaml -out table_roomstate.go

// Command cardtable demonstrates schema-driven replicated room state with
// per-player hidden hands, team signals, server-only draw pile, automatic
// binary deltas, deterministic client callbacks, and late-join snapshots via
// gameserver.Rooms.Snapshot.
package main

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

const (
	peerServer netplay.PeerID = 1
	peerAlice  netplay.PeerID = 2
	peerBob    netplay.PeerID = 3
	peerCarol  netplay.PeerID = 4
)

// Match holds a headless card table server and its connected clients.
type Match struct {
	Hub      *netplay.LoopbackHub
	Rooms    *gameserver.Rooms
	Room     *gameserver.Room
	Server   *roomstate.Server[*CardTable]
	Clients  map[netplay.PeerID]*roomstate.Client[*CardTable]
	ServerTx netplay.Transport
}

// NewMatch builds a headless two-player card table backed by a LoopbackHub.
func NewMatch(wrapServerTx func(netplay.Transport) netplay.Transport) (*Match, error) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	var srvTx netplay.Transport = hub.AddPeer(peerServer)
	if wrapServerTx != nil {
		srvTx = wrapServerTx(srvTx)
	}
	aliceTx := hub.AddPeer(peerAlice)
	bobTx := hub.AddPeer(peerBob)

	table := NewCardTable()
	table.SetPhase(TablePhaseDealing)
	table.SetRound(1)
	table.DrawPile().Set([]string{"DECK-ACE-SPADES", "DECK-TWO-CLUBS", "DECK-NINE-HEARTS"})

	srv := roomstate.NewServer(srvTx, table)
	srv.SetViewer(peerAlice, roomstate.Viewer{Owner: "alice", Team: "north"})
	srv.SetViewer(peerBob, roomstate.Viewer{Owner: "bob", Team: "south"})

	rooms := gameserver.NewRooms()
	rooms.Snapshot = func(r *gameserver.Room) []byte {
		return srv.Snapshot(uint32(r.Tick()), roomstate.Viewer{})
	}
	room, err := rooms.Create(4, false)
	if err != nil {
		return nil, err
	}
	if _, err := rooms.Join(room.ID(), peerAlice); err != nil {
		return nil, err
	}
	if _, err := rooms.Join(room.ID(), peerBob); err != nil {
		return nil, err
	}
	if err := room.Start(); err != nil {
		return nil, err
	}

	m := &Match{
		Hub:      hub,
		Rooms:    rooms,
		Room:     room,
		Server:   srv,
		ServerTx: srvTx,
		Clients: map[netplay.PeerID]*roomstate.Client[*CardTable]{
			peerAlice: roomstate.NewClient(aliceTx, peerServer, NewCardTable()),
			peerBob:   roomstate.NewClient(bobTx, peerServer, NewCardTable()),
		},
	}
	return m, nil
}

// DealHands deals hidden hands to Alice and Bob and opens play with a shared table card.
func (m *Match) DealHands() error {
	st := m.Server.State()
	st.SetPhase(TablePhasePlaying)
	st.SetActiveSeat("alice")
	st.TableCards().Set([]string{"7H"})

	alice := st.Seats().Ensure("alice")
	alice.SetName("Alice")
	alice.SetTeam("north")
	alice.SetSignal("NORTH-TRUMP-HEARTS")
	alice.Hand().Set([]string{"AS-ALICE-ONLY", "KD-ALICE-ONLY"})

	bob := st.Seats().Ensure("bob")
	bob.SetName("Bob")
	bob.SetTeam("south")
	bob.SetSignal("SOUTH-PASS")
	bob.Hand().Set([]string{"QC-BOB-ONLY", "10S-BOB-ONLY"})

	return m.Step()
}

// PlayCard moves the first card from owner's hidden hand onto the shared table and passes the turn.
func (m *Match) PlayCard(owner, nextOwner string) (string, error) {
	st := m.Server.State()
	seat, ok := st.Seats().Get(owner)
	if !ok || seat.Hand().Len() == 0 {
		return "", fmt.Errorf("seat %q has no card to play", owner)
	}
	card := seat.Hand().RemoveAt(0)
	st.TableCards().Append(card)
	seat.SetScore(seat.Score() + 1)
	st.SetActiveSeat(nextOwner)
	return card, m.Step()
}

// LateJoin adds Carol mid-match using gameserver.Rooms.Snapshot, then deals her private hand on the next Sync.
func (m *Match) LateJoin(peer netplay.PeerID, owner, team string, initialHand []string) (*roomstate.Client[*CardTable], []byte, error) {
	tx := m.Hub.AddPeer(peer)
	join, err := m.Rooms.Join(m.Room.ID(), peer)
	if err != nil {
		return nil, nil, err
	}
	cli := roomstate.NewClient(tx, peerServer, NewCardTable())
	if err := cli.ApplySnapshot(join.Snapshot); err != nil {
		return nil, join.Snapshot, err
	}
	m.Server.RecordSnapshot(peer, uint32(m.Room.Tick()), roomstate.Viewer{})
	m.Server.SetViewer(peer, roomstate.Viewer{Owner: owner, Team: team})

	seat := m.Server.State().Seats().Ensure(owner)
	seat.SetName(owner)
	seat.SetTeam(team)
	seat.Hand().Set(initialHand)

	m.Clients[peer] = cli
	if err := m.Step(); err != nil {
		return cli, join.Snapshot, err
	}
	return cli, join.Snapshot, nil
}

// Step advances the room tick, runs Server.Sync, and polls every connected client.
func (m *Match) Step() error {
	m.Room.Advance()
	if err := m.Server.Sync(uint32(m.Room.Tick())); err != nil {
		return err
	}
	for _, cli := range m.Clients {
		if err := cli.Poll(); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	m, err := NewMatch(nil)
	if err != nil {
		panic(err)
	}
	if err := m.DealHands(); err != nil {
		panic(err)
	}
	if _, err := m.PlayCard("alice", "bob"); err != nil {
		panic(err)
	}
	carolCli, _, err := m.LateJoin(peerCarol, "carol", "north", []string{"JH-CAROL-ONLY"})
	if err != nil {
		panic(err)
	}
	aliceSeat, _ := m.Clients[peerAlice].State().Seats().Get("alice")
	bobSeat, _ := m.Clients[peerBob].State().Seats().Get("bob")
	carolSeat, _ := carolCli.State().Seats().Get("carol")
	fmt.Printf("table=%v aliceHand=%v bobHand=%v carolHand=%v stats=%+v\n",
		carolCli.State().TableCards().Slice(),
		aliceSeat.Hand().Slice(),
		bobSeat.Hand().Slice(),
		carolSeat.Hand().Slice(),
		m.Server.Stats(),
	)
}
