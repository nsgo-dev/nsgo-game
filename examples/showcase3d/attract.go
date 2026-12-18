package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// The attract mode is a scripted minute in the square for the website and release videos: the hero walks a fixed loop, the camera circles the square on a fixed path and the light goes from late afternoon through sunset to the lanterns at night. Every frame depends only on the number of fixed steps since it began, so two recordings of it match frame for frame.
const (
	// attractLength is how long one take lasts before it starts over.
	attractLength = 64 * time.Second
	// attractStartHour and attractEndHour are the clock at the start and the end of a take.
	attractStartHour = 16.9
	attractEndHour   = 19.7
	// attractLaps is how many times the hero walks the loop in one take.
	attractLaps = 2
	// idleAttract is how long the game waits without input before it starts the attract mode.
	idleAttract = 90 * time.Second
)

// heroLoop is the closed path the hero walks in attract mode, on the plaza and down the south road, clear of the props.
var heroLoop = math3d.NewCatmullRom3DAlpha([]math3d.Vec3{
	{X: 1.0, Z: 9.5},
	{X: 0.9, Z: 6.2},
	{X: 2.7, Z: 4.6},
	{X: 4.5, Z: 3.0},
	{X: 4.4, Z: -2.9},
	{X: 2.6, Z: -5.3},
	{X: -1.6, Z: -5.4},
	{X: -4.1, Z: -3.4},
	{X: -3.0, Z: 1.4},
	{X: -3.3, Z: 4.5},
	{X: -1.3, Z: 7.0},
	{X: -1.0, Z: 10.2},
}, 0.5, true)

// attractSteps is how many fixed steps one take lasts.
const attractSteps = int(attractLength/time.Second) * stepRate

// attract is the state of a take: how many fixed steps into it the game is. Counting steps rather than adding up durations keeps the end of a take on the same step every time.
type attract struct {
	steps int
}

// progress is how far through the take a is, from 0 to 1.
func (a *attract) progress() float64 {
	return float64(a.steps) / float64(attractSteps)
}

// hour is the clock at progress p, easing in and out of the ends.
func attractHour(p float64) float64 {
	e := p * p * (3 - 2*p)
	return attractStartHour + (attractEndHour-attractStartHour)*(0.35*p+0.65*e)
}

// heroAt is where the hero stands and which way they face at progress p.
func heroAt(p float64) (pos math3d.Vec3, yaw float32) {
	length := heroLoop.Length()
	d := float32(math.Mod(p*attractLaps, 1)) * length
	pos = heroLoop.PointAtDistance(d)
	tan := heroLoop.TangentAtDistance(d)
	return pos, float32(math.Atan2(float64(tan.X), float64(tan.Z)))
}

// attractHeroSpeed is how fast the hero walks in attract mode, in meters per second.
func attractHeroSpeed() float32 {
	return heroLoop.Length() * attractLaps / float32(attractLength.Seconds())
}

// attractCamera is the camera at progress p: it sweeps across the south of the square from the east to the west, low and close, then rising, always looking north-west toward the houses and the setting sun, between the fountain and the hero.
func attractCamera(p float64, aspect float32) scene3d.Camera {
	e := p * p * (3 - 2*p)
	angle := 1.2 - 1.65*(0.3*p+0.7*e)
	radius := 12.5 - 2.0*math.Sin(p*2*math.Pi)
	height := 2.4 + 2.6*(0.5-0.5*math.Cos(p*2*math.Pi))
	eye := math3d.Vec3{
		X: float32(math.Sin(angle) * radius),
		Y: float32(height),
		Z: float32(math.Cos(angle) * radius),
	}
	hero, _ := heroAt(p)
	center := math3d.Vec3{Y: 1.7, Z: -2.5}
	target := center.Lerp(hero.Add(math3d.Vec3{Y: 1.0}), 0.4)
	return lookCamera(eye, target, aspect)
}

// stepAttract advances t's take by one fixed step of dt and poses the square for it: the hero on the loop, the clock and everything the town animates on its own.
func (t *town) stepAttract(a *attract, dt time.Duration) {
	if a.steps+1 >= attractSteps {
		// A take ends where the next begins, from the same state, so every take is the same.
		t.startAttract(a)
		return
	}
	a.steps++
	p := a.progress()
	t.prevHeroPos, t.prevHeroYaw = t.heroPos, t.heroYaw
	t.heroPos, t.heroYaw = heroAt(p)
	t.heroSpeed = attractHeroSpeed()
	t.hero.play("walk", 180*time.Millisecond)
	t.hero.player.SetSpeed(max(0.6, t.heroSpeed/walkSpeed))
	t.step(controls{scripted: true}, dt)
	t.setHour(attractHour(p))
}

// startAttract begins a take from its first frame: the square is reset so the villagers and the windmill start where they always do.
func (t *town) startAttract(a *attract) {
	t.reset()
	*a = attract{}
	t.heroPos, t.heroYaw = heroAt(0)
	t.prevHeroPos, t.prevHeroYaw = t.heroPos, t.heroYaw
	t.placeHero()
	t.setHour(attractHour(0))
}
