package gameserver_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestLobbyHostStartOnly(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if got := room.Host(); got != 1 {
		t.Fatalf("host = %d, want the earliest member 1", got)
	}
	if err := room.StartBy(2); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("a non-host start = %v, want ErrNotHost", err)
	}
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if err := room.StartBy(1); err != nil {
		t.Fatalf("the host could not start an all-ready lobby: %v", err)
	}
	if room.State() != gameserver.RoomRunning {
		t.Fatalf("state = %v, want running", room.State())
	}
}

func TestLobbyReadyRules(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.CreateWith(1, gameserver.RoomOptions{Capacity: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if room.AllReady() {
		t.Fatal("a room with one member is all ready")
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if room.AllReady() {
		t.Fatal("a lobby with a waiting member is all ready")
	}
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if !room.AllReady() {
		t.Fatal("the host's own ready flag should not block the lobby")
	}
	if err := room.SetReady(2, false); err != nil {
		t.Fatal(err)
	}
	if room.AllReady() {
		t.Fatal("an unready member still lets the lobby start")
	}
	if err := room.SetReady(9, true); !errors.Is(err, gameserver.ErrNotInRoom) {
		t.Fatalf("ready for a stranger = %v, want ErrNotInRoom", err)
	}
	if err := room.StartBy(1); !errors.Is(err, gameserver.ErrNotReady) {
		t.Fatalf("start before ready = %v, want ErrNotReady", err)
	}
}

func TestLobbySettingsChangeClearsReady(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.CreateWith(1, gameserver.RoomOptions{Capacity: 2, Settings: map[string]string{"mode": "ctf"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	rooms.LobbyEvents()
	if !room.AllReady() {
		t.Fatal("the lobby should be ready before the settings change")
	}
	if err := room.SetSetting(2, "mode", "dm"); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("a non-host setting change = %v, want ErrNotHost", err)
	}
	if err := room.SetSetting(1, "mode", "dm"); err != nil {
		t.Fatal(err)
	}
	if room.Ready(2) {
		t.Fatal("a settings change kept the ready flag")
	}
	events := rooms.LobbyEvents()
	if len(events) != 1 || events[0].Kind != gameserver.LobbyReadyChanged || events[0].Peer != 2 || events[0].Ready {
		t.Fatalf("settings ready reset events = %+v, want peer 2 ready=false", events)
	}
	if v, ok := room.Setting("mode"); !ok || v != "dm" {
		t.Fatalf("mode = %q, %v, want dm", v, ok)
	}
	settings := room.Settings()
	settings["mode"] = "mutated"
	if v, _ := room.Setting("mode"); v != "dm" {
		t.Fatal("Settings returned the live map")
	}
	if err := room.SetSetting(1, "mode", "dm"); err != nil {
		t.Fatalf("an unchanged setting failed: %v", err)
	}
}

func TestLobbyPasswordJoin(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 2, Private: true, Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if !room.HasPassword() {
		t.Fatal("the room reports no password")
	}
	if _, err := rooms.Join(room.ID(), 1); !errors.Is(err, gameserver.ErrPasswordRequired) {
		t.Fatalf("a join without the password = %v, want ErrPasswordRequired", err)
	}
	if _, err := rooms.JoinPassword(room.ID(), 1, "wrong"); !errors.Is(err, gameserver.ErrWrongPassword) {
		t.Fatalf("a wrong password = %v, want ErrWrongPassword", err)
	}
	if _, err := rooms.JoinPassword(room.ID(), 1, "secret"); err != nil {
		t.Fatalf("the right password was refused: %v", err)
	}
	if _, err := rooms.JoinCode(room.Code(), 2); !errors.Is(err, gameserver.ErrPasswordRequired) {
		t.Fatalf("a coded join without the password = %v, want ErrPasswordRequired", err)
	}
	if _, err := rooms.JoinCode(room.Code(), 2); err == nil {
		t.Fatal("a coded join skipped the password")
	}
}

func TestLobbyHostTransfersDeterministically(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.Create(3, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range []netplay.PeerID{1, 2, 3} {
		if _, err := rooms.Join(room.ID(), peer); err != nil {
			t.Fatal(err)
		}
	}
	if got := room.Host(); got != 1 {
		t.Fatalf("host = %d, want 1", got)
	}
	if !rooms.Leave(room.ID(), 1) {
		t.Fatal("the host did not leave")
	}
	if got := room.Host(); got != 2 {
		t.Fatalf("host after leaving = %d, want the next joined member 2", got)
	}
	if !rooms.Leave(room.ID(), 2) {
		t.Fatal("the second member did not leave")
	}
	if got := room.Host(); got != 3 {
		t.Fatalf("host after two leaves = %d, want 3", got)
	}
}

func TestLobbyNamesAndFindFilters(t *testing.T) {
	rooms := gameserver.NewRooms()
	rooms.EmptyTimeout = 1 << 30
	waiting, _ := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 2, Name: "Lobby A", Settings: map[string]string{"mode": "duel"}})
	full, _ := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 1, Name: "Full", Settings: map[string]string{"mode": "duel"}})
	other, _ := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 2, Name: "Other", Settings: map[string]string{"mode": "coop"}})
	private, _ := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 2, Private: true, Name: "Private", Settings: map[string]string{"mode": "duel"}})
	for _, pair := range []struct {
		room *gameserver.Room
		peer netplay.PeerID
	}{{waiting, 1}, {full, 2}, {other, 3}, {private, 4}} {
		if _, err := rooms.Join(pair.room.ID(), pair.peer); err != nil {
			t.Fatal(err)
		}
	}
	if waiting.Name() != "Lobby A" {
		t.Fatalf("name = %q", waiting.Name())
	}

	all := rooms.Find(gameserver.RoomFilter{})
	for _, info := range all {
		if info.Private {
			t.Fatal("Find returned a private room without IncludePrivate")
		}
	}
	if got := len(all); got != 3 {
		t.Fatalf("Find returned %d public rooms, want 3", got)
	}

	notFull := rooms.Find(gameserver.RoomFilter{NotFull: true, Mode: "duel"})
	if len(notFull) != 1 || notFull[0].ID != waiting.ID() {
		t.Fatalf("NotFull duel rooms = %+v, want only the waiting room", notFull)
	}
	if info := notFull[0]; info.Name != "Lobby A" || info.Host != 1 || info.Members != 1 || info.HasPassword {
		t.Fatalf("room info = %+v", info)
	}

	withPrivate := rooms.Find(gameserver.RoomFilter{Mode: "duel", IncludePrivate: true})
	if len(withPrivate) != 3 {
		t.Fatalf("IncludePrivate duel rooms = %d, want 3", len(withPrivate))
	}

	if err := waiting.StartBy(0); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("a start before a host joined = %v, want ErrNotHost", err)
	}
}

func TestLobbyReportsChanges(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.CreateWith(1, gameserver.RoomOptions{Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	rooms.LobbyEvents()
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	events := rooms.LobbyEvents()
	if len(events) != 1 || events[0].Kind != gameserver.LobbyReadyChanged || events[0].Peer != 2 || !events[0].Ready {
		t.Fatalf("ready events = %+v", events)
	}
	if err := room.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if events := rooms.LobbyEvents(); len(events) != 0 {
		t.Fatalf("a repeated ready emitted %+v", events)
	}
	rooms.Leave(room.ID(), 1)
	events = rooms.LobbyEvents()
	if len(events) != 1 || events[0].Kind != gameserver.LobbyHostChanged || events[0].Host != 2 {
		t.Fatalf("host events = %+v, want the host moved to 2", events)
	}
}

func TestLobbyHostServerPolicy(t *testing.T) {
	rooms := gameserver.NewRooms()
	rooms.HostPolicy = gameserver.HostServer
	room, err := rooms.CreateWith(0, gameserver.RoomOptions{Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), 2); err != nil {
		t.Fatal(err)
	}
	if got := room.Host(); got != 0 {
		t.Fatalf("a HostServer room's host = %d, want 0", got)
	}
	if err := room.StartBy(1); !errors.Is(err, gameserver.ErrNotHost) {
		t.Fatalf("a player start = %v, want ErrNotHost", err)
	}
	for _, peer := range []netplay.PeerID{1, 2} {
		if err := room.SetReady(peer, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := room.StartBy(0); err != nil {
		t.Fatalf("the server could not start an all-ready room: %v", err)
	}
}

func TestCreateAndStartKeepTheirBehavior(t *testing.T) {
	rooms := gameserver.NewRooms()
	room, err := rooms.Create(0, false)
	if err != nil {
		t.Fatal(err)
	}
	if room.Capacity() != 4 {
		t.Fatalf("capacity = %d, want the default 4", room.Capacity())
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.Start(); err != nil {
		t.Fatalf("a one-member room could not start as before: %v", err)
	}
}
