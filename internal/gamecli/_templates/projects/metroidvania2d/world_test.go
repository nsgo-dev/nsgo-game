package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
	"github.com/nsgo-dev/nsgo/core"
)

// newTestWorld builds a new run of the embedded world with a 320 by 180 camera.
func newTestWorld(t *testing.T) *world {
	t.Helper()
	w, err := newWorld(mustLoadData(), 320, 180)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// fly steps w with p's decisions until p is done, the run is won or limit passes, and returns how many times the player was hurt. It presses dash for one step at a time, as a button does.
func fly(w *world, p *pilot, limit time.Duration) int {
	held := false
	hurts := 0
	for elapsed := time.Duration(0); elapsed < limit && !p.done() && w.state == running; elapsed += frame {
		p.decide(w)
		before := w.health
		w.step(moveInput{Input: platformer.Input{Move: float32(p.dir), JumpPressed: p.jump && !held, JumpHeld: p.jump}, DashPressed: p.dash}, frame)
		held = p.jump
		if w.health < before {
			hurts++
		}
	}
	return hurts
}

func TestRouteReachesTheHeartLantern(t *testing.T) {
	w := newTestWorld(t)
	p := newPilot(winRoute)
	hurts := fly(w, p, 3*time.Minute)
	if hurts > 0 {
		t.Errorf("the route hurt the player %d times", hurts)
	}
	if w.state != won {
		b := w.body.Bounds()
		t.Fatalf("the run is %v at waypoint %d of %d, the player at (%g, %g) in room %s with %v", w.state, p.next, len(p.route), b.X+b.W/2, b.Bottom(), w.room(), w.abilities)
	}
}

// place puts w's player standing on the floor with its feet's center at (x, y), as a waypoint names it.
func place(w *world, x, y float32) {
	w.placePlayer(core.Point{X: core.Points(x - playerW/2), Y: core.Points(y - playerH)})
}

// flyTo places the player at from and flies the route to to, returning whether it got there.
func flyTo(t *testing.T, w *world, from waypoint, route ...waypoint) bool {
	t.Helper()
	place(w, from.x, from.y)
	p := newPilot(route)
	fly(w, p, 20*time.Second)
	return p.done()
}

func TestGateOpensWithTheDoubleJump(t *testing.T) {
	w := newTestWorld(t)
	beyond := waypoint{x: 1032, y: 352}
	if flyTo(t, w, waypoint{x: 888, y: 352}, beyond) {
		t.Fatal("walked through the shrine's gate without the double jump")
	}
	if got := w.room(); got != "a_shrine" {
		t.Fatalf("the player got past the gate into room %q", got)
	}
	w.grant("double_jump")
	if !flyTo(t, w, waypoint{x: 888, y: 352}, beyond) {
		t.Fatal("the gate did not open with the double jump")
	}
	if got := w.room(); got != "b_gate" {
		t.Errorf("beyond the gate is room %q, want b_gate", got)
	}
}

func TestHighLedgeNeedsTheDoubleJump(t *testing.T) {
	w := newTestWorld(t)
	floor, ledge := waypoint{x: 1384, y: 352}, waypoint{x: 1384, y: 256}
	if flyTo(t, w, floor, ledge) {
		t.Fatal("reached the forge's high ledge without the double jump")
	}
	w.grant("double_jump")
	if !flyTo(t, w, floor, ledge) {
		t.Fatal("the double jump does not reach the forge's high ledge")
	}
}

func TestDashCrossesTheTunnelPit(t *testing.T) {
	w := newTestWorld(t)
	start, vault := waypoint{x: 1480, y: 352}, waypoint{x: 1700, y: 352, dashAt: 1514}
	flyTo(t, w, start, vault)
	if w.health == w.maxHealth {
		t.Fatal("crossed the tunnel's spikes without a dash and without being hurt")
	}
	w = newTestWorld(t)
	w.grant("dash")
	if !flyTo(t, w, start, vault) {
		b := w.body.Bounds()
		t.Fatalf("the dash did not cross the tunnel's pit; the player is at (%g, %g)", b.X+b.W/2, b.Bottom())
	}
	if w.health != w.maxHealth {
		t.Errorf("the dash across the pit cost %d health", w.maxHealth-w.health)
	}
	if got := w.room(); got != "b_vault" {
		t.Errorf("past the tunnel is room %q, want b_vault", got)
	}
}

func TestDashBreaksTheCrackedWall(t *testing.T) {
	w := newTestWorld(t)
	start, beyond := waypoint{x: 1500, y: 176}, waypoint{x: 1700, y: 176, dashAt: 1528}
	if flyTo(t, w, start, beyond) {
		t.Fatal("got through the cracked wall without the dash")
	}
	w.grant("dash")
	if !flyTo(t, w, start, beyond) {
		t.Fatal("the dash did not break through the cracked wall")
	}
	if p := w.progress(); len(p.Items.Broken) != 1 || p.Items.Broken[0] != "crown_crack" {
		t.Errorf("broken walls %q, want [crown_crack]", p.Items.Broken)
	}
}

func TestSpikesCostHealthAndSendBack(t *testing.T) {
	w := newTestWorld(t)
	place(w, 360, 352)
	for i := 0; i < 600 && w.health == w.maxHealth; i++ {
		w.step(moveInput{Input: platformer.Input{Move: 1}}, frame)
	}
	if w.health != w.maxHealth-1 {
		t.Fatalf("health %d after walking into the hall's spikes, want %d", w.health, w.maxHealth-1)
	}
	b := w.body.Bounds()
	if !(b.Right() <= 416) || b.Bottom() != 352 {
		t.Errorf("sent back to %+v, want standing on the floor before the spikes at x 416", b)
	}
	for i := 0; i < 600 && !w.died; i++ {
		w.step(moveInput{Input: platformer.Input{Move: 1}}, frame)
	}
	if !w.died || w.health != 0 {
		t.Errorf("died %v with %d health after walking into the spikes again and again", w.died, w.health)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	w := newTestWorld(t)
	p := newPilot(winRoute[:11])
	fly(w, p, 3*time.Minute)
	if w.savePoint != "ember_save" || !w.has("double_jump") {
		t.Fatalf("the route stopped at save point %q with %q", w.savePoint, w.abilities)
	}
	saved := w.progress()

	w2 := newTestWorld(t)
	if err := w2.restore(saved); err != nil {
		t.Fatal(err)
	}
	if got := w2.progress(); !reflect.DeepEqual(got, saved) {
		t.Fatalf("restored progress %+v, want %+v", got, saved)
	}
	if w2.room() != "b_gate" || w2.health != w2.maxHealth || w2.collected != w.collected {
		t.Errorf("restored into room %s with %d health and %d sparks", w2.room(), w2.health, w2.collected)
	}
	if visited, _ := w2.wmap.Explored("hollow"); visited == 0 || w2.wmap.Status("a_canopy") != worldmap.Visited {
		t.Errorf("the restored map has %d hollow rooms visited, a_canopy %v", visited, w2.wmap.Status("a_canopy"))
	}
	if w2.wmap.Status("a_spire") != worldmap.Revealed {
		t.Errorf("a_spire is %v after the hollow map was taken, want revealed", w2.wmap.Status("a_spire"))
	}
	for _, b := range w2.barriers {
		if b.obj.ID == "shrine_gate" && !b.open {
			t.Error("the shrine's gate is closed after restoring the double jump")
		}
	}
}

func TestRestoreRefusesARemovedRoom(t *testing.T) {
	w := newTestWorld(t)
	place(w, 120, 352)
	w.step(moveInput{}, frame)
	saved := w.progress()
	saved.Map.Visited = append(saved.Map.Visited, "a_cellar")
	before := w.progress()
	if err := w.restore(saved); err == nil || !errors.Is(err, worldmap.ErrInvalidState) {
		t.Fatalf("restore of a save naming a removed room = %v, want worldmap.ErrInvalidState", err)
	}
	if got := w.progress(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused restore changed the run from %+v to %+v", before, got)
	}
}

// renameRoom is the save migration docs/public/en/template-metroidvania2d.md shows for a room folded into another: it moves from to to in a player or map part, keeping the map's lists sorted, without repeats and with no room both visited and revealed. Keep the two the same.
func renameRoom(from, to string) save.Migration {
	return func(data json.RawMessage) (json.RawMessage, error) {
		var v map[string]any
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		if v["room"] == from {
			v["room"] = to
		}
		if v["current"] == from {
			v["current"] = to
		}
		visited := renamed(v["visited"], from, to)
		if visited != nil {
			v["visited"] = visited
		}
		if revealed := renamed(v["revealed"], from, to); revealed != nil {
			// A room both visited and revealed is visited.
			revealed = slices.DeleteFunc(revealed, func(id string) bool { return slices.Contains(visited, id) })
			if len(revealed) > 0 {
				v["revealed"] = revealed
			} else {
				delete(v, "revealed")
			}
		}
		return json.Marshal(v)
	}
}

// renamed returns the room IDs in list with from changed to to, sorted and without repeats, as the map's state keeps them, or nil when list is not a list.
func renamed(list any, from, to string) []string {
	items, ok := list.([]any)
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, id := range items {
		s, _ := id.(string)
		if s == from {
			s = to
		}
		ids = append(ids, s)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// TestRoomMigrationKeepsASave checks that the guide's migration lets a save naming a removed room load, whether the room was the player's, visited or only revealed by a map.
func TestRoomMigrationKeepsASave(t *testing.T) {
	w := newTestWorld(t)
	place(w, 120, 352)
	w.step(moveInput{}, frame)
	if err := w.wmap.RevealArea("hollow"); err != nil {
		t.Fatal(err)
	}
	want := w.progress()
	if len(want.Map.Revealed) == 0 || !slices.Contains(want.Map.Visited, "a_entry") {
		t.Fatalf("the run to migrate has visited %v and revealed %v", want.Map.Visited, want.Map.Revealed)
	}
	// Each save was written when a_cellar still existed, before it was folded into a_entry.
	saves := map[string]func(p *progress){
		"current": func(p *progress) {
			p.Player.Room = "a_cellar"
			p.Map.Current = "a_cellar"
			p.Map.Visited = slices.DeleteFunc(p.Map.Visited, func(id string) bool { return id == "a_entry" })
			p.Map.Visited = append(p.Map.Visited, "a_cellar")
		},
		"visited":  func(p *progress) { p.Map.Visited = append(p.Map.Visited, "a_cellar") },
		"revealed": func(p *progress) { p.Map.Revealed = append(p.Map.Revealed, "a_cellar") },
	}
	migrate := renameRoom("a_cellar", "a_entry")
	for name, edit := range saves {
		t.Run(name, func(t *testing.T) {
			old := w.progress()
			old.Map.Visited = slices.Clone(old.Map.Visited)
			old.Map.Revealed = slices.Clone(old.Map.Revealed)
			edit(&old)
			if err := newTestWorld(t).restore(old); err == nil {
				t.Fatal("the save naming a_cellar loaded before the migration")
			}
			var got progress
			for _, part := range []struct{ from, to any }{{old.Player, &got.Player}, {old.Map, &got.Map}} {
				data, err := json.Marshal(part.from)
				if err != nil {
					t.Fatal(err)
				}
				if data, err = migrate(data); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, part.to); err != nil {
					t.Fatal(err)
				}
			}
			got.Abilities, got.Items = old.Abilities, old.Items
			w2 := newTestWorld(t)
			if err := w2.restore(got); err != nil {
				t.Fatalf("the migrated save did not load: %v", err)
			}
			if p := w2.progress(); !reflect.DeepEqual(p.Map, want.Map) || p.Player != want.Player {
				t.Errorf("the migrated save loaded as %+v, want %+v", p, want)
			}
		})
	}
}

// TestRestoreDoesNotRestAgain checks that a run restored at a save point does not rest, and so save, on its first step, and rests again once the player leaves and comes back.
func TestRestoreDoesNotRestAgain(t *testing.T) {
	w := newTestWorld(t)
	place(w, 120, 352)
	w.step(moveInput{}, frame)
	if w.rested != "entry_save" {
		t.Fatalf("standing at the entry's save point rested at %q", w.rested)
	}
	w2 := newTestWorld(t)
	if err := w2.restore(w.progress()); err != nil {
		t.Fatal(err)
	}
	w2.step(moveInput{}, frame)
	if w2.rested != "" || w2.found != "" {
		t.Fatalf("the first step after the restore rested at %q with notice %q", w2.rested, w2.found)
	}
	for range 40 {
		w2.step(moveInput{Input: platformer.Input{Move: -1}}, frame)
	}
	if b := w2.body.Bounds(); !(b.X+b.W <= 112) {
		t.Fatalf("walking left for 40 steps left the player at %+v, still at the save point", b)
	}
	rested := false
	for i := 0; i < 120 && !rested; i++ {
		w2.step(moveInput{Input: platformer.Input{Move: 1}}, frame)
		rested = w2.rested == "entry_save"
	}
	if !rested {
		t.Error("walking away from the save point and back did not rest there")
	}
}

// TestDeterministicSteps checks that the same recorded input plays the same run, with air jumps and dashes, so a replay or a networked game can rely on it.
func TestDeterministicSteps(t *testing.T) {
	// Record the pilot's input over the first part of the route, then add jumps and dashes with both abilities held.
	rec := newTestWorld(t)
	p := newPilot(winRoute[:8])
	var inputs []moveInput
	held := false
	for i := 0; i < 4000 && !p.done(); i++ {
		p.decide(rec)
		in := moveInput{Input: platformer.Input{Move: float32(p.dir), JumpPressed: p.jump && !held, JumpHeld: p.jump}, DashPressed: p.dash}
		held = p.jump
		inputs = append(inputs, in)
		rec.step(in, frame)
	}
	if !rec.has("double_jump") {
		t.Fatal("the recorded part of the route did not find the double jump")
	}
	// The dash is granted where the added jumps and dashes start.
	dashAt := len(inputs)
	for i := range 240 {
		inputs = append(inputs, moveInput{Input: platformer.Input{Move: 1, JumpPressed: i%40 == 0 || i%40 == 14, JumpHeld: i%40 < 24}, DashPressed: i%40 == 30})
	}
	type snapshot struct {
		X, Y, VX, VY float32
		Mover        moverState
		Room         string
		Health       int
	}
	// made counts each run's air jumps and dashes, so the test fails if the runs it compares never made them.
	type made struct{ airJumps, dashes int }
	var runs []*made
	if at, runA, runB, ok := random.CheckSteps(len(inputs), func() func(int) snapshot {
		w := newTestWorld(t)
		count := &made{}
		runs = append(runs, count)
		return func(step int) snapshot {
			if step == dashAt {
				w.grant("dash")
			}
			w.step(inputs[step], frame)
			if w.last.AirJump {
				count.airJumps++
			}
			if w.last.DashStarted {
				count.dashes++
			}
			b := w.body.Bounds()
			return snapshot{X: b.X, Y: b.Y, VX: w.body.VX, VY: w.body.VY, Mover: w.mover.state(), Room: w.room(), Health: w.health}
		}
	}, nil); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}
	for i, c := range runs {
		if c.airJumps == 0 || c.dashes == 0 {
			t.Errorf("run %d made %d air jumps and %d dashes, want both", i, c.airJumps, c.dashes)
		}
	}
}
