package main

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/mempool"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
	"github.com/nsgo-dev/nsgo/core"
)

// controls is what the player asks of the hero in one fixed step, gathered from every device by the game's input code, so the world never reads a device.
type controls struct {
	// MoveX and MoveY steer the hero, each in [-1, 1], MoveY positive up as game.yaml's moveY axis is: keys, the D-pad, the left stick and the touch stick.
	MoveX, MoveY float32
}

// outcome is how a run stands.
type outcome uint8

const (
	// running is a run still being played.
	running outcome = iota
	// won is a run whose hero defeated the final boss.
	won
	// lost is a run whose hero fell.
	lost
)

// event is something that happened in a step that the game plays a sound for.
type event uint8

const (
	eventShot event = iota
	eventHit
	eventKill
	eventGem
	eventLevelUp
	eventChest
	eventHurt
	eventBoss
)

// events is a set of event kinds: a step reports each kind once, however many enemies set it off, so a horde's hits and kills neither allocate nor drown out the other sounds.
type events uint16

func (s *events) add(e event)     { *s |= 1 << e }
func (s events) has(e event) bool { return s&(1<<e) != 0 }

// Tuning that is part of how the template plays rather than of a stage.
const (
	// arenaHalf is half the side of the square around the hero that the spawn director treats as the view: enemies appear on the ring through its corners, spawnMargin beyond them, about 491 points from the hero. That ring lies beyond screenReach, so no window up to 360 by 800 sees an enemy appear.
	arenaHalf = 330
	// screenReach is how far from the hero the camera can show a point: the half-diagonal of a 360 by 800 view, which covers a portrait phone up to 20:9 (an iPhone's 390 by 844 window shows 360 by 779) and a landscape window from 16:9 (640 by 360, whose corners are about 367 points away) to 20:9. Every enemy within it moves every step and is kept apart from the others.
	screenReach = 440
	// lodHysteresis is the fraction of a band's distance an enemy must cross past it before its level of detail changes, so one walking along a band's edge does not flip between levels every step.
	lodHysteresis = 0.05
	// spawnMargin is how far beyond arenaHalf's square's corners enemies appear.
	spawnMargin = 24
	// relocateDistance is how far a minion may fall behind the hero before it is moved back onto the spawn ring ahead of it.
	relocateDistance = 820
	// bladeCooldown is how long an enemy is safe from orbit blades after one hits it.
	bladeCooldown = 400 * time.Millisecond
	// flashTime is how long an enemy shows it was hit.
	flashTime = 90 * time.Millisecond
	// endDelay is how long the world plays on after the boss falls or the hero does, before the summary.
	endDelay = 1500 * time.Millisecond
	// offerSize is how many upgrades a level-up offers.
	offerSize = 3
	// healOnSkip is the fraction of health a level-up heals when every upgrade is at its last rank.
	healOnSkip = 0.25
	// separation is how hard nearby enemies push each other apart, as a fraction of their overlap each time they do.
	separation = 0.8
)

// lodBands are the simulation levels of detail by distance from the hero: enemies on screen move every step, those just off it every second step and the far ones every fourth, each catching up on the time it skipped. The first band reaches far enough past screenReach that an enemy walking in from the spawn ring is back at full rate, lodHysteresis inside the band, before it comes into view.
var lodBands = []entities.LODBand{
	{MaxDistance: screenReach / (1 - lodHysteresis), Level: 0},
	{MaxDistance: 600, Level: 1},
	{MaxDistance: relocateDistance, Level: 2},
}

// hero is the player's character.
type hero struct {
	x, y, prevX, prevY float32
	hp, maxHP          float32
	// invulnerable counts down the time it cannot be hurt.
	invulnerable time.Duration
	// facing is -1 when it last walked left and 1 when right.
	facing float32
	moving bool
}

// enemy is one enemy on the field, of a kind from data/enemies.yaml.
type enemy struct {
	kind               *enemyKind
	x, y, prevX, prevY float32
	hp                 float32
	// flashUntil and bladeSafeUntil are run times: until when it shows it was hit, and until when orbit blades pass through it.
	flashUntil, bladeSafeUntil time.Duration
	lod                        entities.LOD
	// serial numbers the enemies in the order they spawned, which staggers the steps far enemies move on.
	serial uint32
	dead   bool
}

// gem is an XP gem on the ground.
type gem struct {
	x, y  float32
	value int
	// pulled is whether it is flying to the hero.
	pulled bool
}

// chest is an elite's chest, which grants an upgrade when the hero picks it up.
type chest struct {
	x, y float32
}

// slot is a weapon the hero holds at a rank.
type slot struct {
	def  *weaponDef
	rank int
	// field and emitter fire a bolt weapon's pattern.
	field   *bullets.Field
	emitter *bullets.Emitter
	// timer counts down to an aura's next pulse.
	timer time.Duration
	// angle is where an orbit's first blade is, in radians.
	angle float32
	// pulse is the run time of an aura's last pulse, which draws it brighter for a moment.
	pulse time.Duration
}

// stats returns the slot's weapon's stats at its rank.
func (s *slot) stats() weaponRank { return s.def.Ranks[s.rank-1] }

// world is one run of the stage. It reads no device and draws nothing; it takes one step's controls and reports events, so tests drive it directly.
type world struct {
	data     *gameData
	stream   *random.Stream
	director *spawn.Director
	drafter  *loot.Drafter

	hero    hero
	enemies []*enemy
	pool    *mempool.Pool[enemy]
	grid    *spatial.Hash[*enemy]
	gems    []gem
	chests  []chest
	slots   []*slot
	// might, swiftness and reach are the passives' bonuses to damage, speed and pickup radius, as fractions.
	might, swiftness, reach float32

	level, xp int
	// pending counts level-ups not yet chosen; offer is the one on screen while offering is set, which stops the world until choose is called.
	pending  int
	offer    loot.Offer
	offering bool
	// offers counts the offers put on screen, so the level-up screen rebuilds for each.
	offers uint64

	elapsed time.Duration
	steps   uint64
	kills   int
	serial  uint32
	// boss is the final boss once it has spawned.
	boss *enemy
	// reduceFlashes dims enemy hit flashes, as the player's Reduce Flashes setting asks; it changes only how the run is drawn.
	reduceFlashes bool
	outcome       outcome
	endAt         time.Duration
	// events are the kinds of event that happened in the last step.
	events events

	// Buffers reused every step, so a step allocates nothing once warm.
	spawns []spawn.Spawn
	hits   []*enemy
	// boltDamage is the damage of the bolt weapon whose bullets boltHit is testing.
	boltDamage float32
	boltHit    func(*bullets.Bullet) bool
	alive      func(*enemy) bool
	pushPair   func(a, b *enemy)
}

// newWorld starts a run of d's stage with the hero holding its first weapon.
func newWorld(d *gameData) (*world, error) {
	seed := random.New(d.stage.Seed)
	drafter, err := loot.NewDrafter(d.upgrades, seed.Fork("upgrades"))
	if err != nil {
		return nil, fmt.Errorf("data/upgrades.yaml: %w", err)
	}
	h := d.stage.Hero
	w := &world{
		data:     d,
		stream:   seed.Fork("world"),
		director: spawn.NewDirector(&d.stage.Spawns, seed.Fork("spawns")),
		drafter:  drafter,
		hero:     hero{hp: h.HP, maxHP: h.HP, facing: 1},
		pool:     mempool.NewPool[enemy](256, func(e *enemy) { *e = enemy{} }),
		grid:     spatial.NewHash[*enemy](cellSize),
		gems:     make([]gem, 0, d.stage.Gems.Max),
		level:    1,
		spawns:   make([]spawn.Spawn, 0, 64),
		hits:     make([]*enemy, 0, maxEnemies),
	}
	w.director.SetMaxPerStep(8)
	w.boltHit = w.hitWithBolt
	w.alive = func(e *enemy) bool { return !e.dead }
	w.pushPair = w.pushApart
	w.primeIndex()
	if err := w.take(h.Weapon); err != nil {
		return nil, err
	}
	return w, nil
}

// done reports whether the run is over and its end delay has passed.
func (w *world) done() bool { return w.outcome != running && w.elapsed >= w.endAt }

// step moves the run on by dt with the player's controls. It does nothing while a level-up waits for a choice.
func (w *world) step(dt time.Duration, c controls) {
	w.events = 0
	if w.offering {
		return
	}
	w.elapsed += dt
	w.steps++
	if w.outcome != running {
		w.hero.prevX, w.hero.prevY = w.hero.x, w.hero.y
		for _, e := range w.enemies {
			e.prevX, e.prevY = e.x, e.y
		}
		return
	}
	w.moveHero(dt, c)
	w.spawn(dt)
	w.moveEnemies(dt)
	w.index()
	w.separate()
	w.fire(dt)
	w.touchHero()
	w.collect(dt)
	w.removeDead()
	w.levelUp()
	switch {
	case w.boss != nil && w.boss.dead:
		w.end(won)
	case w.hero.hp <= 0:
		w.hero.hp = 0
		w.end(lost)
	}
}

func (w *world) end(o outcome) {
	w.outcome = o
	w.endAt = w.elapsed + endDelay
	w.offering = false
}

// moveHero walks the hero by the controls, at most at its speed whatever the stick's magnitude.
func (w *world) moveHero(dt time.Duration, c controls) {
	h := &w.hero
	h.prevX, h.prevY = h.x, h.y
	if h.invulnerable > 0 {
		h.invulnerable -= dt
	}
	dx, dy := clamp1(c.MoveX), -clamp1(c.MoveY)
	if l := float32(math.Hypot(float64(dx), float64(dy))); l > 1 {
		dx, dy = dx/l, dy/l
	}
	h.moving = dx != 0 || dy != 0
	if dx != 0 {
		h.facing = sign(dx)
	}
	speed := w.data.stage.Hero.Speed * (1 + w.swiftness) * float32(dt.Seconds())
	h.x += dx * speed
	h.y += dy * speed
}

// view is the square the simulation treats as on screen, centered on the hero.
func (w *world) view() spawn.Rect {
	x, y := float64(w.hero.x), float64(w.hero.y)
	return spawn.Rect{Min: spawn.Vec2{X: x - arenaHalf, Y: y - arenaHalf}, Max: spawn.Vec2{X: x + arenaHalf, Y: y + arenaHalf}}
}

// spawn adds the enemies the director says are due, on a ring around the hero outside the view.
func (w *world) spawn(dt time.Duration) {
	w.director.SetLive(len(w.enemies))
	w.spawns = w.director.AppendStep(w.spawns[:0], dt.Seconds(), w.view(), spawn.Vec2{X: float64(w.hero.x), Y: float64(w.hero.y)})
	for _, s := range w.spawns {
		kind, ok := w.data.enemies.kind(s.Enemy)
		if !ok || len(w.enemies) >= maxEnemies {
			continue
		}
		e := w.pool.Acquire()
		w.serial++
		x, y := float32(s.Position.X), float32(s.Position.Y)
		*e = enemy{kind: kind, x: x, y: y, prevX: x, prevY: y, hp: kind.HP, serial: w.serial}
		w.enemies = append(w.enemies, e)
		if kind.Role == roleBoss && w.boss == nil {
			w.boss = e
			w.events.add(eventBoss)
		}
	}
}

// moveEnemies walks every enemy towards the hero, at a rate its distance sets: those on screen every step, those off it every second or fourth step. A minion left far behind is moved back onto the spawn ring.
func (w *world) moveEnemies(dt time.Duration) {
	hx, hy := w.hero.x, w.hero.y
	for _, e := range w.enemies {
		e.prevX, e.prevY = e.x, e.y
		dx, dy := hx-e.x, hy-e.y
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		if dist > relocateDistance && e.kind.Role == roleMinion {
			p := spawn.RingPosition(w.stream, spawn.Vec2{X: float64(hx), Y: float64(hy)}, w.view(), spawnMargin)
			e.x, e.y = float32(p.X), float32(p.Y)
			e.prevX, e.prevY = e.x, e.y
			e.lod = entities.LOD{}
			continue
		}
		e.lod.Previous = e.lod.Level
		e.lod.Level = entities.ResolveLOD(e.lod.Level, dist, lodBands, lodHysteresis)
		e.lod.Pending += dt
		every := uint64(1) << e.lod.Level
		if (w.steps+uint64(e.serial))%every != 0 {
			continue
		}
		step := e.kind.Speed * float32(e.lod.Pending.Seconds())
		e.lod.Pending = 0
		if dist > 0 {
			move := min(step, dist)
			e.x += dx / dist * move
			e.y += dy / dist * move
		}
	}
}

// separate pushes every pair of overlapping enemies apart, each by half of separation's share of their overlap, in one pass over the index the step just built. Enemies off screen are left to overlap, as nobody sees them.
func (w *world) separate() { w.grid.QueryPairs(w.pushPair) }

// pushApart moves a and b out of each other when they overlap and at least one of them is on screen.
func (w *world) pushApart(a, b *enemy) {
	if a.lod.Level != 0 && b.lod.Level != 0 {
		return
	}
	dx, dy := a.x-b.x, a.y-b.y
	gap := a.kind.Radius + b.kind.Radius
	d2 := dx*dx + dy*dy
	if d2 >= gap*gap {
		return
	}
	d := float32(math.Sqrt(float64(d2)))
	if d == 0 {
		// Two enemies on the same point split along a direction their serials pick.
		dx, dy, d = float32(int32(a.serial%3)-1)+0.5, float32(int32(b.serial%3)-1)+0.5, 1
	}
	push := (gap - d) * separation / (2 * d)
	a.x += dx * push
	a.y += dy * push
	b.x -= dx * push
	b.y -= dy * push
}

// Sizes primeIndex grows the broad phase to: maxEnemies entries in as many cells, each cell able to hold primeDepth of them.
const (
	cellSize   = 32
	primeDepth = 48
	primeRow   = 64
)

// primeIndex grows the broad phase's tables, and the enemy pool, to the most a run holds before it starts: every enemy in a cell of its own, then primeDepth entries in each of those cells. The index reuses what it has grown on every rebuild, so a run's steps allocate nothing however the horde crowds.
func (w *world) primeIndex() {
	w.pool.Prewarm(maxEnemies)
	ids := make([]*enemy, maxEnemies)
	for i := range ids {
		ids[i] = w.pool.Acquire()
		x, y := core.Points(i%primeRow*cellSize), core.Points(i/primeRow*cellSize)
		w.grid.Insert(ids[i], core.Bounds{Origin: core.Point{X: x + 1, Y: y + 1}, Size: core.Size{Width: 1, Height: 1}})
	}
	w.grid.Clear()
	rows := (maxEnemies + primeRow - 1) / primeRow
	for _, e := range ids[:primeDepth] {
		w.grid.Insert(e, core.Bounds{Origin: core.Point{X: 1, Y: 1}, Size: core.Size{Width: primeRow*cellSize - 2, Height: core.Points(rows*cellSize - 2)}})
	}
	w.grid.Clear()
	for _, e := range ids {
		w.pool.Release(e)
	}
}

// index rebuilds the broad phase over the enemies where they now stand.
func (w *world) index() {
	w.grid.Clear()
	for _, e := range w.enemies {
		r := core.Points(e.kind.Radius)
		w.grid.Insert(e, core.Bounds{Origin: core.Point{X: core.Points(e.x) - r, Y: core.Points(e.y) - r}, Size: core.Size{Width: 2 * r, Height: 2 * r}})
	}
}

// hurt takes damage, raised by might, off e, and counts the kill when it falls.
func (w *world) hurt(e *enemy, damage float32) {
	if e.dead {
		return
	}
	e.hp -= damage * (1 + w.might)
	e.flashUntil = w.elapsed + flashTime
	if e.hp <= 0 {
		e.dead = true
		w.kills++
		w.events.add(eventKill)
	}
}

// overlaps reports whether e's hit circle touches the circle of radius r at (x, y).
func overlaps(e *enemy, x, y, r float32) bool {
	dx, dy := e.x-x, e.y-y
	gap := e.kind.Radius + r
	return dx*dx+dy*dy <= gap*gap
}

// fire runs every weapon the hero holds.
func (w *world) fire(dt time.Duration) {
	h := &w.hero
	for _, s := range w.slots {
		st := s.stats()
		switch s.def.Kind {
		case kindBolt:
			s.field.Bounds = math2d.Rect{X: h.x - 2*arenaHalf, Y: h.y - 2*arenaHalf, W: 4 * arenaHalf, H: 4 * arenaHalf}
			s.field.Update(dt)
			target, _, ok := w.grid.Nearest(core.Point{X: core.Points(h.x), Y: core.Points(h.y)}, s.def.Range, w.alive)
			s.emitter.Stopped = !ok
			s.emitter.X, s.emitter.Y = h.x, h.y
			if ok {
				s.emitter.TargetX, s.emitter.TargetY = target.x, target.y
			}
			if s.emitter.Update(dt) > 0 {
				w.events.add(eventShot)
			}
			w.boltDamage = st.Damage
			s.field.RemoveFunc(w.boltHit)
		case kindAura:
			s.timer -= dt
			if s.timer > 0 {
				continue
			}
			s.timer += st.Every
			s.pulse = w.elapsed
			w.hits = w.grid.QueryCircle(core.Point{X: core.Points(h.x), Y: core.Points(h.y)}, st.Radius, w.hits[:0])
			for _, e := range w.hits {
				if overlaps(e, h.x, h.y, st.Radius) {
					w.hurt(e, st.Damage)
				}
			}
		case kindOrbit:
			s.angle += st.Spin * math.Pi / 180 * float32(dt.Seconds())
			s.angle = float32(math.Mod(float64(s.angle), 2*math.Pi))
			for i := range st.Count {
				bx, by := s.blade(h, i)
				w.hits = w.grid.QueryCircle(core.Point{X: core.Points(bx), Y: core.Points(by)}, st.Size, w.hits[:0])
				for _, e := range w.hits {
					if e.bladeSafeUntil <= w.elapsed && overlaps(e, bx, by, st.Size) {
						e.bladeSafeUntil = w.elapsed + bladeCooldown
						w.hurt(e, st.Damage)
						w.events.add(eventHit)
					}
				}
			}
		}
	}
}

// blade returns where an orbit slot's i-th blade is around h.
func (s *slot) blade(h *hero, i int) (x, y float32) {
	st := s.stats()
	a := float64(s.angle) + 2*math.Pi*float64(i)/float64(st.Count)
	return h.x + st.Radius*float32(math.Cos(a)), h.y + st.Radius*float32(math.Sin(a))
}

// hitWithBolt hurts the first live enemy bullet b touches and reports whether b hit one, which removes it.
func (w *world) hitWithBolt(b *bullets.Bullet) bool {
	w.hits = w.grid.QueryCircle(core.Point{X: core.Points(b.X), Y: core.Points(b.Y)}, b.Radius, w.hits[:0])
	for _, e := range w.hits {
		if !e.dead && overlaps(e, b.X, b.Y, b.Radius) {
			w.hurt(e, w.boltDamage)
			w.events.add(eventHit)
			return true
		}
	}
	return false
}

// touchHero hurts the hero by the strongest enemy touching it, unless it was hurt a moment ago.
func (w *world) touchHero() {
	h := &w.hero
	if h.invulnerable > 0 {
		return
	}
	r := w.data.stage.Hero.Radius
	w.hits = w.grid.QueryCircle(core.Point{X: core.Points(h.x), Y: core.Points(h.y)}, r, w.hits[:0])
	var damage float32
	for _, e := range w.hits {
		if !e.dead && overlaps(e, h.x, h.y, r) {
			damage = max(damage, e.kind.Damage)
		}
	}
	if damage > 0 {
		h.hp -= damage
		h.invulnerable = w.data.stage.Hero.Invulnerable
		w.events.add(eventHurt)
	}
}

// pickup is how near the hero pulls gems and chests in.
func (w *world) pickup() float32 { return w.data.stage.Hero.Pickup * (1 + w.reach) }

// collect pulls in and picks up the gems and chests near the hero.
func (w *world) collect(dt time.Duration) {
	h := &w.hero
	reach := w.pickup()
	grab := w.data.stage.Hero.Radius + 4
	pull := w.data.stage.Gems.Speed * float32(dt.Seconds())
	for i := 0; i < len(w.gems); {
		g := &w.gems[i]
		dx, dy := h.x-g.x, h.y-g.y
		d := float32(math.Hypot(float64(dx), float64(dy)))
		if !g.pulled && d <= reach {
			g.pulled = true
		}
		if g.pulled && d > 0 {
			move := min(pull, d)
			g.x += dx / d * move
			g.y += dy / d * move
			d -= move
		}
		if d <= grab {
			w.xp += g.value
			w.events.add(eventGem)
			last := len(w.gems) - 1
			w.gems[i] = w.gems[last]
			w.gems = w.gems[:last]
			continue
		}
		i++
	}
	for i := 0; i < len(w.chests); {
		c := w.chests[i]
		if dx, dy := h.x-c.x, h.y-c.y; dx*dx+dy*dy > reach*reach {
			i++
			continue
		}
		last := len(w.chests) - 1
		w.chests[i] = w.chests[last]
		w.chests = w.chests[:last]
		w.openChest()
	}
}

// removeDead takes the fallen enemies off the field, each leaving a gem, and an elite a chest too.
func (w *world) removeDead() {
	for i := 0; i < len(w.enemies); {
		e := w.enemies[i]
		if !e.dead {
			i++
			continue
		}
		w.dropGem(e.x, e.y, e.kind.XP)
		if e.kind.Role == roleElite {
			w.chests = append(w.chests, chest{x: e.x, y: e.y})
		}
		// The broad phase forgets it, as its memory may hold a new enemy before the next rebuild.
		w.grid.Remove(e)
		if e != w.boss {
			w.pool.Release(e)
		}
		last := len(w.enemies) - 1
		w.enemies[i] = w.enemies[last]
		w.enemies[last] = nil
		w.enemies = w.enemies[:last]
	}
}

// dropGem drops a gem worth value at (x, y). When the ground already holds the stage's most, the gem farthest from the hero merges into the new one, which carries both values, so experience left behind follows the fight rather than piling up out of reach.
func (w *world) dropGem(x, y float32, value int) {
	if len(w.gems) < w.data.stage.Gems.Max {
		w.gems = append(w.gems, gem{x: x, y: y, value: value})
		return
	}
	h := &w.hero
	far, farthest := 0, float32(-1)
	for i := range w.gems {
		g := &w.gems[i]
		if d := (g.x-h.x)*(g.x-h.x) + (g.y-h.y)*(g.y-h.y); d > farthest {
			far, farthest = i, d
		}
	}
	w.gems[far] = gem{x: x, y: y, value: value + w.gems[far].value}
}

// levelUp turns the experience collected into levels, and offers an upgrade for the first one not yet chosen.
func (w *world) levelUp() {
	for need := w.data.stage.xpFor(w.level); w.xp >= need; need = w.data.stage.xpFor(w.level) {
		w.xp -= need
		w.level++
		w.pending++
		w.events.add(eventLevelUp)
	}
	w.nextOffer()
}

// nextOffer puts the next pending level-up's offer on screen. A level-up with nothing left to offer heals the hero instead.
func (w *world) nextOffer() {
	for w.pending > 0 && !w.offering {
		w.drafter.SetLevel(w.level)
		w.offer = w.drafter.Offer(offerSize)
		if len(w.offer.Choices) > 0 {
			w.offering = true
			w.offers++
			return
		}
		w.pending--
		w.heal(healOnSkip)
	}
}

func (w *world) heal(fraction float32) {
	w.hero.hp = min(w.hero.maxHP, w.hero.hp+w.hero.maxHP*fraction)
}

// choose takes the offer's i-th choice and moves on to the next pending level-up, if any.
func (w *world) choose(i int) error {
	if !w.offering || i < 0 || i >= len(w.offer.Choices) {
		return fmt.Errorf("no choice %d on offer", i)
	}
	if err := w.take(w.offer.Choices[i].ID); err != nil {
		return err
	}
	w.offering = false
	w.pending--
	w.nextOffer()
	return nil
}

// openChest grants an evolution the hero has earned, or else one more rank of an upgrade the pool draws, or else heals.
func (w *world) openChest() {
	w.events.add(eventChest)
	for _, def := range w.data.weapons.Weapons {
		if def.Evolves != "" && w.drafter.Eligible(def.ID) {
			_ = w.take(def.ID)
			return
		}
	}
	// The chest's draw replaces no offer: chests are picked up only while the world runs, which it does not while an offer is on screen.
	if offer := w.drafter.Offer(1); len(offer.Choices) > 0 {
		_ = w.take(offer.Choices[0].ID)
		return
	}
	w.heal(healOnSkip)
}

// take takes one rank of the weapon or passive called id: a new weapon, the next rank of one held, an evolution in place of its weapon, or a passive's next rank.
func (w *world) take(id string) error {
	if err := w.drafter.Take(id); err != nil {
		return err
	}
	rank := w.drafter.Rank(id)
	if p, ok := w.data.weapons.passive(id); ok {
		v := p.Ranks[rank-1]
		switch p.Stat {
		case statDamage:
			w.might = v
		case statSpeed:
			w.swiftness = v
		case statPickup:
			w.reach = v
		}
		return nil
	}
	def, ok := w.data.weapons.weapon(id)
	if !ok {
		return fmt.Errorf("upgrade %q is not a weapon or passive", id)
	}
	s := &slot{def: def, rank: rank}
	at := -1
	for i, held := range w.slots {
		if held.def.ID == id || held.def.ID == def.Evolves {
			at = i
		}
	}
	if def.Kind == kindBolt {
		// A new rank or an evolution of a bolt weapon keeps its field, so the bolts already in flight keep flying.
		if at >= 0 {
			s.field = w.slots[at].field
		}
		if err := w.arm(s); err != nil {
			return err
		}
	}
	if at < 0 {
		w.slots = append(w.slots, s)
	} else {
		w.slots[at] = s
	}
	return nil
}

// arm gives a bolt slot its field, unless it has one, and an emitter of its rank's pattern.
func (w *world) arm(s *slot) error {
	p, ok := w.data.patterns.Pattern(s.stats().Pattern)
	if !ok {
		return fmt.Errorf("weapon %q: no pattern %q", s.def.ID, s.stats().Pattern)
	}
	if s.field == nil {
		s.field = bullets.NewField(w.data.art.effects, 256)
	}
	e, err := bullets.NewEmitter(s.field, p, w.stream.Uint64())
	if err != nil {
		return err
	}
	s.emitter = e
	return nil
}

// replaced reports whether the weapon called id was taken and then replaced by its evolution, so the hero no longer holds it though the draft still counts its ranks.
func (w *world) replaced(id string) bool {
	for _, def := range w.data.weapons.Weapons {
		if def.Evolves == id && w.drafter.Rank(def.ID) > 0 {
			return true
		}
	}
	return false
}

// xpNeeded is the experience the hero's next level takes.
func (w *world) xpNeeded() int { return w.data.stage.xpFor(w.level) }

func clamp1(v float32) float32 {
	if !finite(v) {
		return 0
	}
	return max(-1, min(1, v))
}

func sign(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
}
