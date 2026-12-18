package main

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/rooms"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
	"github.com/nsgo-dev/nsgo/core"
)

// The player's collision box, in world points. The sprite is drawn 16 points square with its bottom center on the box's.
const (
	playerW float32 = 10
	playerH float32 = 14
)

// outcome is where a run stands.
type outcome uint8

const (
	// running means the run is still being played.
	running outcome = iota
	// won means the player reached the goal.
	won
)

// String returns "running" or "won".
func (o outcome) String() string {
	if o == won {
		return "won"
	}
	return "running"
}

// pickup is an object the player collects by touching it: a spark, an ability or a map.
type pickup struct {
	obj   object
	taken bool
}

// barrier is a gate or a cracked wall: solid tiles until a gate's ability is held or a dash breaks the wall.
type barrier struct {
	obj  object
	open bool
}

// progress is what a save keeps: where the player rested, the abilities they hold, the pickups they took, the walls they broke and what the map has discovered. Each field is one part of the save.Game slot.
type progress struct {
	Player    playerPart
	Abilities []string
	Items     itemsPart
	Map       worldmap.State
}

// playerPart is the player part of a save: the save point the player rested at, in its room.
type playerPart struct {
	Room      string `json:"room"`
	SavePoint string `json:"savePoint"`
}

// itemsPart is the items part of a save: the ids of the pickups taken and the cracked walls broken, sorted.
type itemsPart struct {
	Taken  []string `json:"taken"`
	Broken []string `json:"broken"`
}

// world is one run through the world: the tile grid the player collides with, the player's body and the mover that adds abilities to its controller, the sensors for spikes, pickups, save points and the goal, the gates and cracked walls, the camera and the rooms it moves between, the map of discovered rooms, and the player's health and abilities. Step advances it by one fixed step; it knows nothing about devices, drawing or saving.
type world struct {
	data  gameData
	level *Level
	tile  float32
	cols  int
	rows  int
	// glyphs are the level's rows of tiles, top first.
	glyphs []string

	// grid holds the solid and one-way tiles, and the closed gates and walls, the body moves against.
	grid *physics.Grid
	// sensors holds the player's body and a trigger per spike, pickup, save point and the goal; it has no gravity of its own, since the controller applies it.
	sensors physics.World
	body    *physics.Body
	mover   *mover

	camera   tilemap.Camera
	director *rooms.Director
	wmap     *worldmap.Map

	pickups  []pickup
	saves    []object
	barriers []barrier
	goal     object
	start    core.Point
	// safe is where the player last stood on firm ground, where spikes send them back.
	safe core.Point

	health, maxHealth int
	// abilities are the abilities the player holds, in data/abilities.yaml's order.
	abilities []string
	collected int
	state     outcome
	// savePoint is the save point the player last rested at, or "" before the first.
	savePoint string
	// steps counts the fixed steps played, frozen ones included.
	steps int
	// last is what the mover did on the last step, for the sprite and the tests.
	last moveResult

	// Events of the last step, for the game to act on: rested names the save point the player rested at, found is a string key for the notice to show, and died reports that the player ran out of health.
	rested, found string
	died          bool

	// Set by the sensors during a step and applied after them, so nothing moves the body while the triggers are being tested.
	hurt, reached bool
	// settling silences the sensors while restore lets them see where it placed the player, so resting at a save point does not save again on the first step.
	settling bool
}

// newWorld builds a new run of d's world, its camera viewWidth by viewHeight world points, with the player at the start.
func newWorld(d gameData, viewWidth, viewHeight float32) (*world, error) {
	l := d.level
	rows := l.rows()
	w := &world{
		data:   d,
		level:  l,
		glyphs: rows,
		tile:   float32(l.TileSize),
		cols:   len(rows[0]),
		rows:   len(rows),
		camera: tilemap.Camera{Width: viewWidth, Height: viewHeight},
	}
	w.grid = physics.NewGrid(w.cols, w.rows, w.tile, w.tile)
	for r, row := range rows {
		for c := 0; c < len(row); c++ {
			switch row[c] {
			case glyphGround:
				w.grid.Set(c, r, physics.TileSolid)
			case glyphLedge:
				w.grid.Set(c, r, physics.TileOneWay)
			case glyphSpikes:
				w.addSensor(spikeBox(w.tile, c, r), func() { w.hurt = true })
			}
		}
	}
	for _, o := range l.Objects {
		switch o.Kind {
		case kindPlayer:
			w.start = w.standingAt(o.Col, o.Row)
			// The player object's x is the left edge of the player's box, as the editor places it; its tile's floor keeps the y, so the body starts standing on it.
			w.start.X = core.Points(o.X)
			w.health, w.maxHealth = o.Health, o.Health
		case kindSpark, kindAbility, kindMap:
			i := len(w.pickups)
			w.pickups = append(w.pickups, pickup{obj: o})
			w.addSensor(w.pickupBox(o), func() { w.take(i) })
		case kindSave:
			w.saves = append(w.saves, o)
			w.addSensor(w.tallBox(o), func() { w.rest(o.ID) })
		case kindGate, kindCrack:
			w.barriers = append(w.barriers, barrier{obj: o})
			w.setBarrier(o, physics.TileSolid)
		case kindGoal:
			w.goal = o
			w.addSensor(w.tallBox(o), func() { w.reached = true })
		}
	}
	if err := checkRooms(d.rooms, float32(w.cols)*w.tile, float32(w.rows)*w.tile, w.start); err != nil {
		return nil, err
	}
	wm, err := worldmap.New(d.worldmap)
	if err != nil {
		return nil, fmt.Errorf("data/worldmap.yaml: %w", err)
	}
	w.wmap = wm
	w.safe = w.start
	w.body = physics.NewBoxBody(float32(w.start.X), float32(w.start.Y), playerW, playerH)
	w.body.Tag = "player"
	w.sensors.Add(w.body)
	ctrl, err := platformer.NewController(physics.NewCharacterBody(w.body), d.player)
	if err != nil {
		return nil, err
	}
	w.mover = newMover(ctrl)
	w.director = rooms.NewDirector(d.rooms, &w.camera)
	w.director.Start(w.center())
	w.wmap.Visit(w.centerVec())
	return w, nil
}

// checkRooms reports a room that leaves the world, or a start that no room holds.
func checkRooms(m *rooms.Map, width, height float32, start core.Point) error {
	for _, r := range m.Rooms {
		if r.X < 0 || r.Y < 0 || r.X+r.Width > width || r.Y+r.Height > height {
			return fmt.Errorf("data/rooms.yaml: room %q leaves the %vx%v world", r.ID, width, height)
		}
	}
	if m.RoomAt(start) == nil {
		return errors.New("data/rooms.yaml: no room holds the start")
	}
	return nil
}

// addSensor adds a trigger over box that calls enter when the player's body starts touching it, unless the world is settling.
func (w *world) addSensor(box physics.Box, enter func()) {
	w.sensors.AddTrigger(&physics.Trigger{Shape: physics.BoxShape(box), OnEnter: func(*physics.Body) {
		if !w.settling {
			enter()
		}
	}})
}

// spikeBox is the part of a spike tile that hurts: its lower half, inset from the sides, so grazing a spike's tip is safe.
func spikeBox(tile float32, c, r int) physics.Box {
	return physics.Box{X: float32(c)*tile + tile/8, Y: float32(r)*tile + tile/2, W: tile * 3 / 4, H: tile / 2}
}

// pickupBox is the part of a pickup's tile that collects it.
func (w *world) pickupBox(o object) physics.Box {
	t := w.tile
	return physics.Box{X: float32(o.Col)*t + t/4, Y: float32(o.Row)*t + t/4, W: t / 2, H: t / 2}
}

// tallBox is the two tiles a save point or the goal stands in, its own and the one above.
func (w *world) tallBox(o object) physics.Box {
	return physics.Box{X: float32(o.Col) * w.tile, Y: float32(o.Row-1) * w.tile, W: w.tile, H: 2 * w.tile}
}

// barrierBox is the column of tiles a gate or a cracked wall fills.
func (w *world) barrierBox(o object) physics.Box {
	return physics.Box{X: float32(o.Col) * w.tile, Y: float32(o.Row-o.Height+1) * w.tile, W: w.tile, H: float32(o.Height) * w.tile}
}

// setBarrier sets the tiles of a gate or cracked wall to flags: solid when closed, 0 when open.
func (w *world) setBarrier(o object, flags physics.TileFlags) {
	for r := o.Row - o.Height + 1; r <= o.Row; r++ {
		w.grid.Set(o.Col, r, flags)
	}
}

// standingAt returns the top left of the player's box standing on the bottom of tile (c, r), centered in it.
func (w *world) standingAt(c, r int) core.Point {
	return core.Point{X: core.Points(float32(c)*w.tile + (w.tile-playerW)/2), Y: core.Points(float32(r+1)*w.tile - playerH)}
}

// objectCenter returns the center of o's tile.
func objectCenter(o object, tile float32) math2d.Vec2 {
	return math2d.Vec2{X: (float32(o.Col) + 0.5) * tile, Y: (float32(o.Row) + 0.5) * tile}
}

// center returns the middle of the player's box, which the camera follows.
func (w *world) center() core.Point {
	v := w.centerVec()
	return core.Point{X: core.Points(v.X), Y: core.Points(v.Y)}
}

// centerVec is center as the map takes it.
func (w *world) centerVec() math2d.Vec2 {
	cx, cy := w.body.Bounds().Center()
	return math2d.Vec2{X: cx, Y: cy}
}

// sparksTotal returns how many sparks the world has.
func (w *world) sparksTotal() int {
	n := 0
	for _, p := range w.pickups {
		if p.obj.Kind == kindSpark {
			n++
		}
	}
	return n
}

// has reports whether the player holds ability id.
func (w *world) has(id string) bool { return slices.Contains(w.abilities, id) }

// areas returns the map's areas in the order data/worldmap.yaml first lists their rooms, the order the player meets them, for the pause screen; worldmap.Map.Areas sorts them by name.
func (w *world) areas() []string {
	var out []string
	for _, r := range w.wmap.Rooms() {
		if !slices.Contains(out, r.Area) {
			out = append(out, r.Area)
		}
	}
	return out
}

// room returns the id of the camera's room.
func (w *world) room() string {
	if r := w.director.Room(); r != nil {
		return r.ID
	}
	return ""
}

// step advances the run by one fixed step of dt with in. The player is frozen while the camera slides into a new room and once the run has ended.
func (w *world) step(in moveInput, dt time.Duration) {
	w.steps++
	w.last = moveResult{}
	w.rested, w.found, w.died = "", "", false
	if w.state != running {
		return
	}
	if w.director.Transitioning() {
		w.director.Update(w.center(), dt)
		return
	}
	w.last = w.mover.step(in, w.grid, dt, w.breakWalls)

	w.sensors.StepTriggers()
	switch {
	case w.reached:
		w.reached = false
		w.state = won
	case w.hurt:
		w.hurt = false
		w.health--
		if w.health <= 0 {
			w.died = true
		} else {
			w.placePlayer(w.safe)
		}
	case w.body.Grounded && !w.mover.dashing() && w.firmGround():
		w.safe = core.Point{X: core.Points(w.body.Bounds().X), Y: core.Points(w.body.Bounds().Y)}
	}
	w.director.Update(w.center(), dt)
	w.wmap.Visit(w.centerVec())
}

// firmGround reports whether tiles hold up both sides of the player's box and no spikes share its tiles, so being sent back there after spikes is safe.
func (w *world) firmGround() bool {
	b := w.body.Bounds()
	r := int(b.Bottom()/w.tile + 0.5)
	for _, x := range []float32{b.X, b.Right() - 0.01} {
		c := int(x / w.tile)
		if w.grid.TileFlagsAt(c, r) == 0 {
			return false
		}
		for rr := int(b.Y / w.tile); rr < r; rr++ {
			if rr >= 0 && c >= 0 && c < w.cols && w.glyphs[rr][c] == glyphSpikes {
				return false
			}
		}
	}
	return true
}

// breakWalls breaks every closed cracked wall a dash about to cross box hits.
func (w *world) breakWalls(box physics.Box) {
	for i := range w.barriers {
		b := &w.barriers[i]
		if b.open || b.obj.Kind != kindCrack || !overlaps(box, w.barrierBox(b.obj)) {
			continue
		}
		b.open = true
		w.setBarrier(b.obj, 0)
		w.found = "notice.wall"
	}
}

// overlaps reports whether a and b share any area.
func overlaps(a, b physics.Box) bool {
	return a.X < b.Right() && b.X < a.Right() && a.Y < b.Bottom() && b.Y < a.Bottom()
}

// take collects pickup i, once: a spark adds to the count, an ability is granted and a map reveals its area.
func (w *world) take(i int) {
	p := &w.pickups[i]
	if p.taken {
		return
	}
	p.taken = true
	switch p.obj.Kind {
	case kindSpark:
		w.collected++
	case kindAbility:
		if a := w.data.abilities.byPickup(p.obj.ID); a != nil {
			w.grant(a.ID)
			w.found = "found." + a.ID
		}
	case kindMap:
		// check makes sure the map's area exists.
		_ = w.wmap.RevealArea(p.obj.Area)
		w.found = "notice.map"
	}
}

// grant gives the player ability id, turning on its moves and opening the gates that require it.
func (w *world) grant(id string) {
	if w.has(id) {
		return
	}
	var held []string
	var mv moves
	for _, a := range w.data.abilities.Abilities {
		if a.ID == id || w.has(a.ID) {
			held = append(held, a.ID)
			mv = mv.add(a.Enables)
		}
	}
	w.abilities = held
	w.mover.setMoves(mv)
	for i := range w.barriers {
		b := &w.barriers[i]
		if b.obj.Kind == kindGate && b.obj.Requires == id && !b.open {
			b.open = true
			w.setBarrier(b.obj, 0)
		}
	}
}

// rest makes save point id where the player comes back, restores their health and tells the game to save.
func (w *world) rest(id string) {
	w.savePoint = id
	w.health = w.maxHealth
	w.rested = id
	w.found = "notice.saved"
}

// progress returns what a save keeps of the run now.
func (w *world) progress() progress {
	p := progress{
		Player:    playerPart{Room: w.room(), SavePoint: w.savePoint},
		Abilities: slices.Clone(w.abilities),
		Items:     itemsPart{Taken: []string{}, Broken: []string{}},
		Map:       w.wmap.State(),
	}
	if p.Abilities == nil {
		p.Abilities = []string{}
	}
	for _, pk := range w.pickups {
		if pk.taken {
			p.Items.Taken = append(p.Items.Taken, pk.obj.ID)
		}
	}
	for _, b := range w.barriers {
		if b.open && b.obj.Kind == kindCrack {
			p.Items.Broken = append(p.Items.Broken, b.obj.ID)
		}
	}
	slices.Sort(p.Items.Taken)
	slices.Sort(p.Items.Broken)
	return p
}

// restore puts a new run where p left one: the player resting at p's save point with full health, holding p's abilities, with p's pickups taken, p's walls broken and p's map discovery. It checks p first and changes nothing when p names a save point, ability, pickup or wall the world does not have, or a map state worldmap.Map.Restore refuses, such as one naming a room data/worldmap.yaml no longer has.
func (w *world) restore(p progress) error {
	var at *object
	for i := range w.saves {
		if w.saves[i].ID == p.Player.SavePoint {
			at = &w.saves[i]
		}
	}
	if at == nil {
		return fmt.Errorf("save point %q is not in the world", p.Player.SavePoint)
	}
	if room := w.data.rooms.RoomAt(w.standingCenter(*at)); room == nil || room.ID != p.Player.Room {
		return fmt.Errorf("save point %q is not in room %q", p.Player.SavePoint, p.Player.Room)
	}
	for _, id := range p.Abilities {
		if w.data.abilities.ability(id) == nil {
			return fmt.Errorf("ability %q is not in data/abilities.yaml", id)
		}
	}
	taken := map[string]bool{}
	for _, id := range p.Items.Taken {
		if !slices.ContainsFunc(w.pickups, func(pk pickup) bool { return pk.obj.ID == id }) {
			return fmt.Errorf("pickup %q is not in the world", id)
		}
		taken[id] = true
	}
	broken := map[string]bool{}
	for _, id := range p.Items.Broken {
		if !slices.ContainsFunc(w.barriers, func(b barrier) bool { return b.obj.ID == id && b.obj.Kind == kindCrack }) {
			return fmt.Errorf("cracked wall %q is not in the world", id)
		}
		broken[id] = true
	}
	if err := w.wmap.Restore(p.Map); err != nil {
		return err
	}
	for _, id := range p.Abilities {
		w.grant(id)
	}
	w.collected = 0
	for i := range w.pickups {
		pk := &w.pickups[i]
		pk.taken = taken[pk.obj.ID]
		if pk.taken && pk.obj.Kind == kindSpark {
			w.collected++
		}
	}
	for i := range w.barriers {
		b := &w.barriers[i]
		if broken[b.obj.ID] {
			b.open = true
			w.setBarrier(b.obj, 0)
		}
	}
	w.savePoint = at.ID
	w.health = w.maxHealth
	w.placePlayer(w.standingAt(at.Col, at.Row))
	w.safe = w.standingAt(at.Col, at.Row)
	// The player stands in the save point's trigger: let the sensors note that now, so it fires again only once the player leaves and comes back.
	w.settling = true
	w.sensors.StepTriggers()
	w.settling = false
	return nil
}

// standingCenter returns the center of the player's box standing on o's tile.
func (w *world) standingCenter(o object) core.Point {
	p := w.standingAt(o.Col, o.Row)
	return core.Point{X: p.X + core.Points(playerW/2), Y: p.Y + core.Points(playerH/2)}
}

// placePlayer moves the player to p at rest, forgets the mover's dash and the controller's timers and cuts the camera there.
func (w *world) placePlayer(p core.Point) {
	w.body.Shape = physics.BoxShape(physics.Box{X: float32(p.X), Y: float32(p.Y), W: playerW, H: playerH})
	w.body.VX, w.body.VY = 0, 0
	w.mover.reset()
	w.director.Start(w.center())
}
