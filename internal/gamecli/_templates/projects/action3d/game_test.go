package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// step is one fixed step of the game's loop.
const step = time.Second / stepRate

// waypoint is a place on the bot's route; jump asks for a jump on the way to it, to climb onto a ledge.
type waypoint struct {
	at   math3d.Vec3
	jump bool
}

// winRoute runs from the spawn to the ledge, jumps onto it for the key, drops off, goes through the gate the key opens and on to the shrine.
var winRoute = []waypoint{
	{at: math3d.Vec3{X: 8, Z: 8}},
	{at: math3d.Vec3{X: 8, Z: 3}, jump: true},
	{at: math3d.Vec3{X: 2, Z: -2}},
	{at: math3d.Vec3{X: 0, Z: -3.5}},
	{at: math3d.Vec3{X: 0, Z: -7}},
	{at: math3d.Vec3{X: 0, Z: -13}},
}

// bot plays the game as a player would: it follows a route and fights any enemy that comes close, or, when passive, walks to the first waypoint and stands there.
type bot struct {
	route   []waypoint
	leg     int
	passive bool
}

// next returns the controls for g's next step.
func (b *bot) next(g *game) controls {
	h := g.hero
	if !b.passive {
		if e, to := nearestEnemy(g, 3.5); e != nil {
			c := stick(g, to)
			if to.Len() < h.tune.Reach {
				// In reach: turn to face it without crowding it, and swing once facing it.
				c.moveX, c.moveY = c.moveX*0.2, c.moveY*0.2
				facing := math3d.Vec3{X: -sin(h.yaw), Z: -cos(h.yaw)}
				c.attack = h.anim.state() != stateAttack && facing.Dot(to.Scale(1/to.Len())) > 0.8
			}
			return c
		}
	}
	for b.leg < len(b.route) {
		wp := b.route[b.leg]
		to := flat(wp.at.Sub(h.pos))
		if to.Len() > 0.5 {
			c := stick(g, to)
			c.jump = wp.jump && h.body.Grounded && h.pos.Y < 0.3 && to.Len() < 3.6
			return c
		}
		if b.passive {
			return controls{}
		}
		b.leg++
	}
	return controls{}
}

// nearestEnemy returns the closest standing enemy within radius of the hero and the way to it on the ground.
func nearestEnemy(g *game, radius float32) (*actor, math3d.Vec3) {
	var best *actor
	var bestTo math3d.Vec3
	for _, e := range g.enemies {
		to := flat(e.pos.Sub(g.hero.pos))
		if e.down || to.Len() > radius || (best != nil && to.Len() >= bestTo.Len()) {
			continue
		}
		best, bestTo = e, to
	}
	return best, bestTo
}

// stick is the movement stick that runs the hero along the ground direction to, from where g's camera looks.
func stick(g *game, to math3d.Vec3) controls {
	if to.LenSq() < 1e-6 {
		return controls{}
	}
	d := to.Scale(1 / to.Len())
	forward := math3d.Vec3{X: -sin(g.camYaw), Z: -cos(g.camYaw)}
	right := math3d.Vec3{X: cos(g.camYaw), Z: -sin(g.camYaw)}
	return controls{moveX: d.Dot(right), moveY: d.Dot(forward)}
}

func newTestGame(t testing.TB) *game {
	t.Helper()
	c, err := loadContent()
	if err != nil {
		t.Fatal(err)
	}
	g, err := newGame(c.actors, c.level, c.reg)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// playUntil steps g under b until the run ends or limit passes, and returns how long it took.
func playUntil(t *testing.T, g *game, b *bot, limit time.Duration) time.Duration {
	t.Helper()
	for g.elapsed < limit && g.phase == phasePlaying {
		g.step(b.next(g), step)
	}
	return g.elapsed
}

func TestBotWinsTheRun(t *testing.T) {
	g := newTestGame(t)
	took := playUntil(t, g, &bot{route: winRoute}, 2*time.Minute)
	if g.phase != phaseWon {
		t.Fatalf("after %v the run is %v at %v with %d health, key %v, %d enemies left", took, g.phase, g.hero.pos, g.hero.health, g.hasKey, g.enemiesLeft())
	}
	if !g.hasKey || !g.doorOpen {
		t.Fatalf("won without the key (%v) or the door open (%v)", g.hasKey, g.doorOpen)
	}
	if g.hero.hitsLanded == 0 {
		t.Fatal("the bot won without landing a blow; the route no longer meets the enemies")
	}
	t.Logf("won in %v with %d health, %d enemies left", took, g.hero.health, g.enemiesLeft())
}

func TestStandingStillAmongEnemiesLoses(t *testing.T) {
	g := newTestGame(t)
	took := playUntil(t, g, &bot{route: []waypoint{{at: math3d.Vec3{X: 4, Z: 2}}}, passive: true}, time.Minute)
	if g.phase != phaseLost {
		t.Fatalf("after %v the run is %v with %d health", took, g.phase, g.hero.health)
	}
	// The hero falls over once the step that felled it is past.
	for range 10 {
		g.step(controls{}, step)
	}
	if g.hero.health != 0 || g.hero.anim.state() != stateFall {
		t.Fatalf("lost with %d health in state %q", g.hero.health, g.hero.anim.state())
	}
}

func TestTheDoorBlocksTheGateUntilTheKeyOpensIt(t *testing.T) {
	g := newTestGame(t)
	// Teleport the hero in front of the gate and walk north into the door.
	g.hero.body.Pos = p3(math3d.Vec3{Z: -3})
	g.hero.pos = m3(g.hero.body.Pos)
	for range 90 {
		g.step(controls{moveY: 1}, step)
	}
	if !(g.hero.pos.Z >= -4.5) {
		t.Fatalf("walked through the locked door to %v", g.hero.pos)
	}
	// Picking up the key fires the scene's collected event, whose connection unlocks the door.
	g.hero.body.Pos = p3(g.level.key.Sub(math3d.Vec3{Y: 0.6}))
	g.step(controls{}, step)
	if !g.hasKey || !g.doorOpen {
		t.Fatalf("key %v, door open %v after reaching the key", g.hasKey, g.doorOpen)
	}
	g.hero.body.Pos = p3(math3d.Vec3{Z: -3})
	g.hero.body.Vel = p3(math3d.Vec3{})
	for range 90 {
		g.step(controls{moveY: 1}, step)
	}
	if !(g.hero.pos.Z <= -6) {
		t.Fatalf("the open gate still stops the hero at %v", g.hero.pos)
	}
}

func TestAttackLandsOnItsHitEventAndStaggers(t *testing.T) {
	g := newTestGame(t)
	e := g.enemies[0]
	// Stand the hero just south of the enemy, facing it.
	g.hero.body.Pos = p3(e.pos.Add(math3d.Vec3{Z: 1.2}))
	g.hero.pos, g.hero.yaw = m3(g.hero.body.Pos), 0
	g.step(controls{attack: true}, step)
	if g.hero.anim.state() != stateAttack {
		t.Fatalf("state %q after attacking, want %q", g.hero.anim.state(), stateAttack)
	}
	health := e.health
	for range 30 {
		g.step(controls{}, step)
	}
	if g.hero.hits != 1 || e.health != health-g.actors.Hero.Damage {
		t.Fatalf("hits %d, enemy health %d (was %d)", g.hero.hits, e.health, health)
	}
}

func TestAFlinchCancelsTheSwingItInterrupts(t *testing.T) {
	g := newTestGame(t)
	e := g.enemies[0]
	// Stand the hero just south of the enemy, inside its reach, and let the enemy wind up.
	g.hero.body.Pos = p3(e.pos.Add(math3d.Vec3{Z: 1.2}))
	g.hero.pos = m3(g.hero.body.Pos)
	hit := seconds(g.rig.clips[clipAttack].Events[0].Time)
	for e.anim.state() != stateAttack || e.anim.machine.CurrentTime() < hit-hit/4 {
		if g.elapsed > 5*time.Second {
			t.Fatalf("the enemy never reached the end of its windup (state %q)", e.anim.state())
		}
		g.step(controls{}, step)
	}
	if e.anim.machine.CurrentTime() >= hit || !e.strikes(g.hero) {
		t.Fatalf("windup at %v (hit at %v), strikes %v: the setup no longer interrupts the swing before its hit", e.anim.machine.CurrentTime(), hit, e.strikes(g.hero))
	}
	// The hero's blow lands now, late in the windup.
	health := g.hero.health
	e.hurt(g.hero)
	for range 20 {
		g.step(controls{}, step)
	}
	if e.hits != 0 || g.hero.health != health {
		t.Fatalf("the interrupted swing still hit: %d hits, hero health %d (was %d)", e.hits, g.hero.health, health)
	}
}

func TestActorsPushApartOnlyWhenTheirCapsulesMeet(t *testing.T) {
	g := newTestGame(t)
	e := g.enemies[0]
	place := func(a *actor, at math3d.Vec3) {
		a.body.Pos = p3(at)
		a.pos = at
	}
	// The hero hangs above the guard, clear of its head: neither moves.
	above := e.pos.Add(math3d.Vec3{X: 0.2, Y: e.tune.Height + 0.05})
	place(g.hero, above)
	g.separate()
	if g.hero.pos != above || e.pos != e.home {
		t.Fatalf("capsules apart in height were pushed: hero %v (was %v), enemy %v (was %v)", g.hero.pos, above, e.pos, e.home)
	}
	// Level with the guard, the same gap pushes them apart.
	beside := e.pos.Add(math3d.Vec3{X: 0.2})
	place(g.hero, beside)
	g.separate()
	if gap := flat(g.hero.pos.Sub(e.pos)).Len(); !(gap >= g.hero.tune.Radius+e.tune.Radius-1e-3) {
		t.Fatalf("overlapping capsules left %v apart", gap)
	}
}

func TestRigPosesEveryJointInEveryState(t *testing.T) {
	g := newTestGame(t)
	a := g.hero.anim
	for _, state := range []string{stateMove, stateJump, stateAttack, stateHurt, stateFall} {
		a.machine.SetState(state, 0)
		a.step(step, 0)
		if len(a.pose.Joints) != len(g.rig.joints) {
			t.Fatalf("state %q poses %d joints, want %d", state, len(a.pose.Joints), len(g.rig.joints))
		}
		parts := g.rig.parts(nil, math3d.Mat4Identity(), a.pose)
		for i, m := range parts {
			p := m.TransformPoint(math3d.Vec3{})
			if !finite(p.X) || !finite(p.Y) || !finite(p.Z) {
				t.Fatalf("state %q joint %q is at %v", state, g.rig.joints[i].Name, p)
			}
		}
	}
}

func BenchmarkStep(b *testing.B) {
	g := newTestGame(b)
	bt := &bot{route: winRoute}
	for b.Loop() {
		if g.phase != phasePlaying {
			_ = g.reset()
			bt.leg = 0
		}
		g.step(bt.next(g), step)
	}
}

// TestTheCameraSpringArmClearsACorner places a pillar corner just beside the camera's arm, close enough that the lens would clip it and far enough off the line that a center ray misses, and checks that the sphere cast pulls the camera in and keeps the lens clear of the corner.
func TestTheCameraSpringArmClearsACorner(t *testing.T) {
	g := newTestGame(t)
	g.hero.pos, g.hero.prevPos = math3d.Vec3{}, math3d.Vec3{}
	g.camYaw, g.prevCamYaw = math.Pi/4, math.Pi/4
	target := math3d.Vec3{Y: cameraLift}

	// The camera the arm would give without collision, then the pillar corner just off its line beside the camera. The offset is perpendicular to the arm, so the camera is the segment's closest point to the corner and the ray still misses.
	orbit := scene3d.NewOrbitController(target, cameraDistance)
	orbit.SetAngles(g.camYaw, cameraPitch)
	want := scene3d.NewPerspectiveCamera(math3d.Vec3{}, cameraFOV, 1, cameraNear, cameraFar)
	orbit.Apply(want)
	const cornerGap = 0.05 // the corner's distance from the arm's line, inside cameraProbeRadius
	off := float32(cornerGap / math.Sqrt2)
	corner := math3d.Vec3{X: want.Pos.X + off, Y: want.Pos.Y, Z: want.Pos.Z - off}
	const pillarHalf = 0.6
	center := math3d.Vec3{X: corner.X + pillarHalf, Y: 3, Z: corner.Z - pillarHalf}
	half := math3d.Vec3{X: pillarHalf, Y: 3, Z: pillarHalf}
	g.world = physics3d.NewWorld()
	g.world.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: p3(half)}), p3(center)))

	if _, ok := g.world.RaycastFirst(p3(target), p3(want.Pos)); ok {
		t.Fatal("a ray along the arm hits the pillar, so the corner no longer tests what a ray misses")
	}
	if gap := boxGap(want.Pos, center, half); !(gap <= cameraProbeRadius) {
		t.Fatalf("the unpulled camera sits %v from the pillar, beyond the probe's %v", gap, cameraProbeRadius)
	}

	cam := g.camera(1, 1)
	if pulled := target.Sub(cam.Pos).Len(); !(pulled < cameraDistance) {
		t.Fatalf("the camera stayed %v from the hero, want it pulled in from %v", pulled, cameraDistance)
	}
	if gap := boxGap(cam.Pos, center, half); !(gap >= cameraProbeRadius-0.01) {
		t.Fatalf("the camera sits %v from the pillar, inside the probe's %v", gap, cameraProbeRadius)
	}
}

// boxGap is the distance from p to the box at c with half extents half, and zero when p is inside it.
func boxGap(p, c, half math3d.Vec3) float32 {
	dx := max(0, abs32(p.X-c.X)-half.X)
	dy := max(0, abs32(p.Y-c.Y)-half.Y)
	dz := max(0, abs32(p.Z-c.Z)-half.Z)
	return float32(math.Sqrt(float64(dx*dx + dy*dy + dz*dz)))
}
