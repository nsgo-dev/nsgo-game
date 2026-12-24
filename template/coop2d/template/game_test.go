package main

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// testConfig is a small room with short timers: a grace period of three ticks, a two-tick revive within 15 units and a three-tick respawn. Players move two units a tick in a 100 by 100 arena, from spawn points 10 apart, and the objective, 40 units right of the first spawn point, clears after three ticks held.
var testConfig = CoopConfig{
	Version: 1, TickRate: 20, MaxPlayers: 2, RejoinGrace: 150 * time.Millisecond,
	ReviveTicks: 2, ReviveRadius: 15, RespawnTicks: 3, MoveSpeed: 40,
	Arena:     Size{Width: 100, Height: 100},
	Spawns:    []Point{{X: 10, Y: 50}, {X: 10, Y: 60}},
	Objective: Objective{At: Point{X: 50, Y: 50}, Radius: 5, HoldTicks: 3},
}

func newTestRoom(t *testing.T, ids ...string) *Server {
	t.Helper()
	s, err := NewServer(testConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRoom("ROOM1"); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := s.Join("ROOM1", id); err != nil {
			t.Fatalf("join %s: %v", id, err)
		}
	}
	return s
}

func tick(t *testing.T, s *Server, n int) []string {
	t.Helper()
	var expired []string
	for range n {
		ids, err := s.Tick("ROOM1")
		if err != nil {
			t.Fatal(err)
		}
		expired = append(expired, ids...)
	}
	return expired
}

func player(t *testing.T, s *Server, id string) Player {
	t.Helper()
	st, ok := s.Room("ROOM1")
	if !ok {
		t.Fatal("room closed")
	}
	p, ok := st.Player(id)
	if !ok {
		t.Fatalf("no player %s", id)
	}
	return p
}

func TestCoopYAMLRoundTripsAndRefusesUnknownFields(t *testing.T) {
	out, err := EncodeCoopConfig(Coop)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, coopYAML) {
		t.Fatalf("encoding coop.yaml changed it:\n%s", out)
	}
	for name, doc := range map[string]string{
		"unknown field":   string(coopYAML) + "lives: 3\n",
		"second doc":      string(coopYAML) + "---\nversion: 1\n",
		"version":         strings.Replace(string(coopYAML), "version: 1", "version: 2", 1),
		"five players":    strings.Replace(string(coopYAML), "maxPlayers: 4", "maxPlayers: 5", 1),
		"no grace":        strings.Replace(string(coopYAML), "rejoinGrace: 30s", "rejoinGrace: 1ms", 1),
		"no revive time":  strings.Replace(string(coopYAML), "reviveTicks: 40", "reviveTicks: 0", 1),
		"no revive reach": strings.Replace(string(coopYAML), "reviveRadius: 24", "reviveRadius: 0", 1),
		"standing still":  strings.Replace(string(coopYAML), "moveSpeed: 80", "moveSpeed: 0", 1),
		"endless speed":   strings.Replace(string(coopYAML), "moveSpeed: 80", "moveSpeed: .inf", 1),
		"endless arena":   strings.Replace(string(coopYAML), "width: 320", "width: 1e39", 1),
		"unknown nested":  strings.Replace(string(coopYAML), "  height: 180\n", "  height: 180\n  depth: 10\n", 1),
		"too few spawns":  strings.Replace(string(coopYAML), "  - [70, 110]\n", "", 1),
		"spawn outside":   strings.Replace(string(coopYAML), "[70, 110]", "[70, 181]", 1),
		"3D spawn":        strings.Replace(string(coopYAML), "[70, 110]", "[70, 110, 1]", 1),
		"goal outside":    strings.Replace(string(coopYAML), "at: [260, 90]", "at: [321, 90]", 1),
		"goal never held": strings.Replace(string(coopYAML), "holdTicks: 200", "holdTicks: 0", 1),
	} {
		if doc == string(coopYAML) {
			t.Errorf("%s: the replacement did not match coop.yaml", name)
			continue
		}
		if _, err := ParseCoopConfig([]byte(doc)); err == nil {
			t.Errorf("%s: parsed %q", name, doc)
		}
	}
}

func TestInviteLinkCarriesTheRoomCode(t *testing.T) {
	code := RoomCode("room-1")
	if len(code) != 6 || code != strings.ToUpper(code) || RoomCode("room-1") != code || RoomCode("room-2") == code {
		t.Fatalf("RoomCode = %q", code)
	}
	link, err := InviteLink("https://example.com/play?lang=en", code)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := RoomFromInvite(link); !ok || got != code || !strings.Contains(link, "lang=en") {
		t.Fatalf("InviteLink = %q, RoomFromInvite = %q, %v", link, got, ok)
	}
	if _, ok := RoomFromInvite("https://example.com/play"); ok {
		t.Fatal("a link with no room has a room")
	}
}

func TestTwoPlayersJoinByCode(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if err := s.Join("ROOM1", "c"); !errors.Is(err, ErrRoomFull) {
		t.Errorf("third join: %v, want ErrRoomFull", err)
	}
	if err := s.Join("ROOM1", "a"); !errors.Is(err, ErrInRoom) {
		t.Errorf("second join of a: %v, want ErrInRoom", err)
	}
	if err := s.Join("NOPE", "c"); !errors.Is(err, ErrUnknownRoom) {
		t.Errorf("join of an unknown code: %v, want ErrUnknownRoom", err)
	}
	if st, _ := s.Room("ROOM1"); len(st.Players) != 2 || !st.Players[0].Connected || !st.Players[1].Connected {
		t.Errorf("room = %+v", st)
	}
}

func TestRejoinWithinGraceKeepsState(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if err := s.Down("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	if expired := tick(t, s, 3); len(expired) != 0 {
		t.Fatalf("expired %v within the grace period", expired)
	}
	if p := player(t, s, "b"); p.Connected || !p.Downed || p.ReviveProgress != 0 {
		t.Fatalf("a disconnected downed player is revived: %+v", p)
	}
	if err := s.Rejoin("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	if p := player(t, s, "b"); !p.Connected || !p.Downed {
		t.Fatalf("rejoined player = %+v, want connected and still downed", p)
	}
}

func TestGraceExpiryRemovesThePlayer(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if err := s.Leave("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 3)
	if expired := tick(t, s, 1); len(expired) != 1 || expired[0] != "b" {
		t.Fatalf("expired = %v, want [b]", expired)
	}
	if err := s.Rejoin("ROOM1", "b"); !errors.Is(err, ErrNotInRoom) {
		t.Fatalf("rejoin after the grace period: %v, want ErrNotInRoom", err)
	}
	if err := s.Join("ROOM1", "c"); err != nil {
		t.Fatalf("the expired player's place is not free: %v", err)
	}
}

func TestTeammateRevivesDownedPlayer(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if err := s.Down("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 1)
	if p := player(t, s, "a"); !p.Downed || p.ReviveProgress != 1 {
		t.Fatalf("after one tick: %+v", p)
	}
	tick(t, s, 1)
	if p := player(t, s, "a"); p.Downed {
		t.Fatalf("teammate did not revive the player: %+v", p)
	}
}

func TestDownedPlayerRespawnsAlone(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if err := s.Leave("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	if err := s.Down("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 2)
	if p := player(t, s, "a"); !p.Downed || p.RespawnProgress != 2 || p.ReviveProgress != 0 {
		t.Fatalf("after two ticks alone: %+v", p)
	}
	tick(t, s, 1)
	if p := player(t, s, "a"); p.Downed {
		t.Fatalf("the player did not respawn alone: %+v", p)
	}
}

func TestBothDownedRespawnTogether(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	for _, id := range []string{"a", "b"} {
		if err := s.Down("ROOM1", id); err != nil {
			t.Fatal(err)
		}
	}
	tick(t, s, 3)
	if a, b := player(t, s, "a"), player(t, s, "b"); a.Downed || b.Downed {
		t.Fatalf("players with no one standing did not respawn: %+v %+v", a, b)
	}
}

func TestRoomSnapshotsStaySortedWhileTheAuthoritativeTickRuns(t *testing.T) {
	s := newTestRoom(t, "b", "a")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 1000 {
			if _, err := s.Tick("ROOM1"); err != nil {
				t.Errorf("Tick: %v", err)
				return
			}
		}
		close(stop)
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			st, ok := s.Room("ROOM1")
			if !ok {
				t.Error("Room closed while players remained connected")
				return
			}
			for i := 1; i < len(st.Players); i++ {
				if st.Players[i-1].ID >= st.Players[i].ID {
					t.Errorf("room players are not strictly sorted: %+v", st.Players)
					return
				}
			}
		}
	}()
	wg.Wait()
}

// hold sets the input of player id in ROOM1.
func hold(t *testing.T, s *Server, id string, in Input) {
	t.Helper()
	if err := s.SetInput("ROOM1", id, in); err != nil {
		t.Fatalf("input of %s: %v", id, err)
	}
}

func TestPlayersSpawnApartAndMoveWithinTheArena(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	if a, b := player(t, s, "a"), player(t, s, "b"); a.Pos != testConfig.Spawns[0] || b.Pos != testConfig.Spawns[1] || a.Spawn == b.Spawn {
		t.Fatalf("spawned at %+v and %+v", a, b)
	}

	// A player who leaves for good frees their spawn point for the next one.
	if err := s.Remove("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.Join("ROOM1", "c"); err != nil {
		t.Fatal(err)
	}
	if c := player(t, s, "c"); c.Spawn != 0 || c.Pos != testConfig.Spawns[0] {
		t.Fatalf("c spawned at %+v, want the free spawn point 0", c)
	}

	hold(t, s, "c", MoveRight|MoveDown)
	tick(t, s, 1)
	c := player(t, s, "c")
	if dx, dy := c.Pos.X-10, c.Pos.Y-50; !(math.Abs(math.Hypot(dx, dy)-2) <= 1e-9) || !(math.Abs(dx-dy) <= 1e-9) {
		t.Fatalf("one diagonal tick moved c by %g, %g; want two units at 45 degrees", dx, dy)
	}
	hold(t, s, "c", MoveLeft|MoveRight)
	tick(t, s, 1)
	if got := player(t, s, "c").Pos; got != c.Pos {
		t.Fatalf("opposite directions moved c from %+v to %+v", c.Pos, got)
	}
	hold(t, s, "c", MoveLeft)
	tick(t, s, 20)
	if got := player(t, s, "c").Pos; got.X != 0 {
		t.Fatalf("c walked out of the arena to %+v", got)
	}

	// A downed player stays put, and one who dropped lets go of their input.
	if err := s.Down("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	hold(t, s, "b", MoveUp)
	tick(t, s, 1)
	if got := player(t, s, "b").Pos; got != testConfig.Spawns[1] {
		t.Fatalf("downed b moved to %+v", got)
	}
	if err := s.Leave("ROOM1", "b"); err != nil {
		t.Fatal(err)
	}
	if p := player(t, s, "b"); p.Input != 0 {
		t.Fatalf("dropped b still holds %v", p.Input)
	}
	if err := s.SetInput("ROOM1", "b", MoveUp); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("input of a dropped player: %v, want ErrNotConnected", err)
	}
}

func TestReviveNeedsATeammateNearby(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	// b walks 16 units right, 19 from a, out of reach.
	hold(t, s, "b", MoveRight)
	tick(t, s, 8)
	hold(t, s, "b", 0)
	if err := s.Down("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 5)
	if p := player(t, s, "a"); !p.Downed || p.ReviveProgress != 0 || p.RespawnProgress != 0 {
		t.Fatalf("a downed with a teammate standing out of reach: %+v, want waiting", p)
	}

	// b comes back within reach on the third tick; walking away again starts the revive over.
	hold(t, s, "b", MoveLeft)
	tick(t, s, 3)
	if p := player(t, s, "a"); p.ReviveProgress != 1 {
		t.Fatalf("b three ticks back: %+v, want one tick of reviving", p)
	}
	hold(t, s, "b", MoveRight)
	tick(t, s, 1)
	if p := player(t, s, "a"); !p.Downed || p.ReviveProgress != 0 {
		t.Fatalf("b walked out of reach: %+v, want the revive started over", p)
	}
	hold(t, s, "b", MoveLeft)
	tick(t, s, 2)
	if p := player(t, s, "a"); p.Downed {
		t.Fatalf("b stood by a for two ticks and a is still downed: %+v", p)
	}
}

func TestSoloRespawnReturnsToTheSpawnPoint(t *testing.T) {
	s := newTestRoom(t, "a")
	hold(t, s, "a", MoveRight)
	tick(t, s, 5)
	if err := s.Down("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 3)
	if p := player(t, s, "a"); p.Downed || p.Pos != testConfig.Spawns[0] {
		t.Fatalf("a alone: %+v, want standing again at its spawn point", p)
	}
}

func TestStandingPlayersChargeTheSharedObjective(t *testing.T) {
	s := newTestRoom(t, "a", "b")
	hold(t, s, "a", MoveRight)
	tick(t, s, 17)
	if st, _ := s.Room("ROOM1"); st.Charge != 0 || player(t, s, "a").Pos.X != 44 {
		t.Fatalf("a short of the objective: %+v", st)
	}

	// a steps into the objective and stays two ticks, then goes down in it: a downed player charges nothing, and the charge stays.
	tick(t, s, 1)
	hold(t, s, "a", 0)
	tick(t, s, 1)
	if st, _ := s.Room("ROOM1"); st.Charge != 2 || st.Cleared {
		t.Fatalf("after two ticks held: charge %d, cleared %v", st.Charge, st.Cleared)
	}
	if err := s.Down("ROOM1", "a"); err != nil {
		t.Fatal(err)
	}
	tick(t, s, 1)
	if st, _ := s.Room("ROOM1"); st.Charge != 2 {
		t.Fatalf("a downed player charged the objective to %d", st.Charge)
	}

	// b walks over and revives a, who then holds the objective for the last tick, and the room clears it for good.
	hold(t, s, "b", MoveRight)
	for range 40 {
		tick(t, s, 1)
		if st, _ := s.Room("ROOM1"); st.Cleared {
			break
		}
	}
	st, _ := s.Room("ROOM1")
	if a := player(t, s, "a"); !st.Cleared || st.Charge != testConfig.Objective.HoldTicks || a.Downed {
		t.Fatalf("b came to revive a: charge %d, cleared %v, a %+v", st.Charge, st.Cleared, a)
	}
	hold(t, s, "a", MoveLeft)
	tick(t, s, 10)
	if st, _ := s.Room("ROOM1"); !st.Cleared || st.Charge != testConfig.Objective.HoldTicks {
		t.Fatalf("leaving a cleared objective: charge %d, cleared %v", st.Charge, st.Cleared)
	}
}
