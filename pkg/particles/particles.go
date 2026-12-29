// Package particles is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package particles provides a deterministic 2D particle emitter stepped by gameloop.Loop and drawn in a single batched DrawVertices call per emitter, alongside a 3D GPU-friendly emitter.
package particles

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/flashcolor"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultMaxParticles = 256
	pcgStream           = 0x9e3779b97f4a7c15

	// DefaultPrewarmStep is the fixed simulation step used by prewarm and by Seek/Simulate when no step is provided.
	DefaultPrewarmStep = time.Second / 60
)

// Particle is the live state of one emitted particle.
type Particle struct {
	// Frame is the atlas frame this particle draws.
	Frame sprite.Frame
	// X and Y are the particle's position in the drawing (or emitter-local coordinates when Emitter.Space is SpaceLocal).
	X, Y float32
	// VX and VY are the particle's velocity in points per second.
	VX, VY float32
	// Age is how long the particle has lived so far.
	Age time.Duration
	// Lifetime is how long the particle lives before expiring.
	Lifetime time.Duration
	// Size is the particle's uniform scale evaluated from Emitter.SizeCurve.
	Size float32
	// Stretch is the particle's horizontal velocity-stretch multiplier (>= 0; 1 when unstretched), applied along local X so drawn width scales by Size*Stretch.
	Stretch float32
	// Alpha is the particle's opacity in [0, 1], evaluated from Emitter.AlphaCurve and Emitter.ColorCurve.
	Alpha float32
	// Rotation is the particle's angle in radians, clockwise on the screen.
	Rotation float32
	// Color is the particle's color evaluated from Emitter.ColorCurve.
	Color core.Color

	baseFrame       sprite.Frame
	flipbookStart   int
	velAngle        float32
	initialRotation float32
	rotationSpeed   float32
	damping         float32
	radialAccel     float32
	tangentialAccel float32
	orbitVelocity   float32
	scale           float32
	curveFactor     float32
	startColor      core.Color
	hasStartColor   bool
	overrideColor   bool
	anchorX         float32
	anchorY         float32
	hasAnchor       bool
	inContact       bool
	stuck           bool
}

// Burst schedules an automatic burst of particles during Emitter.Update.
type Burst struct {
	// Time is the elapsed emitter time when the first burst fires (>= 0).
	Time time.Duration
	// Count is how many particles to emit on each firing (> 0).
	Count int
	// CountMax, when greater than Count, picks a uniform random integer count in [Count, CountMax] inclusive on each firing.
	CountMax int
	// Cycles is how many times the burst fires: 0 or 1 means once, and a negative value repeats indefinitely every Interval.
	Cycles int
	// Interval is the delay between repeated firings when Cycles != 1 (must be > 0 to repeat).
	Interval time.Duration
	// Probability is the chance in (0, 1] that each scheduled firing emits particles; 0 (the zero value) and 1 always fire. A skipped firing still counts toward Cycles.
	Probability float32
}

// EmitParams overrides individual spawn properties for one [Emitter.Emit] call.
// Position and velocity require HasPosition / HasVelocity because zero is a valid value; other unset fields fall back to the emitter's configuration.
type EmitParams struct {
	// HasPosition enables the X, Y position override (subject to Shape offset) without moving the emitter.
	HasPosition bool
	X, Y        float32
	// HasVelocity enables the VX, VY velocity override, replacing SpeedMin/SpeedMax and AngleMin/AngleMax.
	HasVelocity bool
	VX, VY      float32
	// Color, when non-zero, overrides the particle's color (its alpha multiplies AlphaCurve).
	Color core.Color
	// Size, when positive, overrides ScaleMin/ScaleMax (multiplied by SizeCurve; equals Particle.Size when SizeCurve is empty).
	Size float32
	// Lifetime, when positive, overrides LifetimeMin/LifetimeMax.
	Lifetime time.Duration
}

// DrawOrder selects the order in which a 2D [Emitter] draws its live particles.
type DrawOrder uint8

const (
	// DrawOrderOldestFirst draws particles from oldest to youngest (newest on top). This is the zero value and default.
	DrawOrderOldestFirst DrawOrder = iota
	// DrawOrderYoungestFirst draws particles from youngest to oldest (oldest on top).
	DrawOrderYoungestFirst
)

// String returns the canonical string name of the 2D particle draw order.
func (o DrawOrder) String() string {
	switch o {
	case DrawOrderYoungestFirst:
		return "youngestFirst"
	default:
		return "oldestFirst"
	}
}

// Emitter spawns, updates and draws 2D particles deterministically from a seeded PRNG.
//
// Call Update from a gameloop.Loop's fixed step and Draw from a Canvas's Draw callback. Continuous emission runs whenever Rate > 0; call Burst to emit particles on demand regardless of Rate.
//
// Two emitters configured with the same fields and Seed and stepped identically produce bit-for-bit identical particles and draw operations.
type Emitter struct {
	// Atlas holds the image that Frames reference. Draw skips particle sprites when Atlas is nil.
	Atlas *sprite.Atlas
	// Frames are the atlas frames particles choose from at spawn time.
	Frames []sprite.Frame
	// X and Y are the emitter's position in the drawing.
	X, Y float32
	// Rotation is the emitter's rotation in radians, clockwise on the screen.
	Rotation float32
	// Space controls whether particles simulate in world space (SpaceWorld, default) or emitter-local space (SpaceLocal).
	Space SimulationSpace
	// Shape controls where particles spawn relative to X, Y; its zero value is Point.
	Shape Shape
	// Rate is how many particles emit per second during Update; 0 or less disables continuous emission.
	Rate float32
	// RateCurve optionally scales Rate over RateCurveDuration; empty leaves Rate constant.
	RateCurve FloatCurve
	// RateCurveDuration is the elapsed duration over which RateCurve is evaluated; values after the end hold the last stop.
	RateCurveDuration time.Duration
	// Bursts schedules automatic bursts of particles at specific elapsed times during Update.
	Bursts []Burst
	// Prewarm is how long the emitter simulates in fixed steps before the first draw when constructed or started; zero disables prewarm.
	Prewarm time.Duration
	// MaxParticles caps how many particles may be live at once, 256 when 0 or less.
	MaxParticles int
	// Overflow controls what happens when emission reaches MaxParticles (OverflowDrop by default, or OverflowKillOldest).
	Overflow OverflowPolicy
	// LifetimeMin and LifetimeMax give how long each particle lives; both 0 defaults to one second, and a LifetimeMax below LifetimeMin matches LifetimeMin.
	LifetimeMin, LifetimeMax time.Duration
	// SpeedMin and SpeedMax give each particle's initial speed in points per second.
	SpeedMin, SpeedMax float32
	// AngleMin and AngleMax give each particle's initial direction of travel in radians, clockwise from +X (or an offset from the outward radial direction when AngleMode is AngleModeRadial).
	AngleMin, AngleMax float32
	// AngleMode selects whether initial velocity angles use [AngleMin, AngleMax] directly (AngleModeFixed, default) or add them to the outward radial direction at the spawn position (AngleModeRadial).
	AngleMode AngleMode
	// GravityX and GravityY are constant world-space acceleration applied to live particles, in points per second squared; a SpaceLocal emitter's Rotation does not turn it.
	GravityX, GravityY float32
	// GravityScale multiplies WorldGravityX and WorldGravityY and adds the result to GravityX and GravityY; 0 leaves world gravity unused.
	GravityScale float32
	// WorldGravityX and WorldGravityY hold the external world gravity acceleration (for example from game.yaml physics.gravity2D), scaled by GravityScale.
	WorldGravityX, WorldGravityY float32
	// DampingMin and DampingMax give each particle's damping, picked once at spawn: how much its speed drops per second, in points per second squared, never below zero. A negative value does not damp.
	DampingMin, DampingMax float32
	// DampingCurve optionally multiplies each particle's damping over normalized lifetime [0, 1]; empty leaves damping constant.
	DampingCurve FloatCurve
	// RadialAccelMin and RadialAccelMax give each particle's radial acceleration, picked once at spawn, in points per second squared: positive pushes it away from the emitter's position and negative pulls it in. The emitter's position is X, Y in SpaceWorld and the local origin in SpaceLocal.
	RadialAccelMin, RadialAccelMax float32
	// RadialAccelCurve optionally multiplies each particle's radial acceleration over normalized lifetime [0, 1]; empty leaves it constant.
	RadialAccelCurve FloatCurve
	// TangentialAccelMin and TangentialAccelMax give each particle's acceleration perpendicular to its radial direction, picked once at spawn, in points per second squared: positive turns it clockwise on the screen around the emitter's position.
	TangentialAccelMin, TangentialAccelMax float32
	// TangentialAccelCurve optionally multiplies each particle's tangential acceleration over normalized lifetime [0, 1]; empty leaves it constant.
	TangentialAccelCurve FloatCurve
	// OrbitVelocityMin and OrbitVelocityMax give each particle's orbital angular speed around the emitter origin, picked once at spawn, in turns per second (positive is clockwise on screen).
	OrbitVelocityMin, OrbitVelocityMax float32
	// OrbitVelocityCurve optionally multiplies each particle's orbital speed over normalized lifetime [0, 1] (or sets it directly in turns per second when OrbitVelocityMin and OrbitVelocityMax are both 0).
	OrbitVelocityCurve FloatCurve
	// VelocityOverLifetime adds a per-axis velocity offset evaluated over normalized particle lifetime [0, 1].
	VelocityOverLifetime VelocityOverLifetime2D
	// SpeedCurve optionally multiplies each particle's effective movement speed over normalized lifetime [0, 1].
	SpeedCurve FloatCurve
	// LimitVelocity caps particle speed over normalized lifetime [0, 1] with configurable dampen in [0, 1].
	LimitVelocity LimitVelocity
	// DragQuadratic applies quadratic velocity drag dv/dt = -DragQuadratic * v^2 (>= 0); zero disables quadratic drag.
	DragQuadratic float32
	// DragMultipliedBySize scales linear damping and quadratic drag by each particle's current Size when true.
	DragMultipliedBySize bool
	// ScaleMin and ScaleMax give each particle's per-particle scale multiplier applied on top of SizeCurve; both <= 0 defaults to 1.
	ScaleMin, ScaleMax float32
	// Scale is an optional uniform runtime scale multiplier applied to emission shape offsets and spawned particle sizes (0 or non-finite defaults to 1).
	Scale float32
	// InitialRotationMin and InitialRotationMax give each particle's starting rotation in radians.
	InitialRotationMin, InitialRotationMax float32
	// RotationSpeedMin and RotationSpeedMax give each particle's angular velocity in radians per second.
	RotationSpeedMin, RotationSpeedMax float32
	// SizeCurve scales each particle over its normalized life in [0, 1]; empty scales by 1.
	SizeCurve FloatCurve
	// SizeCurveMax, when non-empty, interpolates with SizeCurve using a per-particle random factor drawn at spawn.
	SizeCurveMax FloatCurve
	// AlphaCurve fades each particle over its normalized life in [0, 1]; empty keeps opacity at 1.
	AlphaCurve FloatCurve
	// AlphaCurveMax, when non-empty, interpolates with AlphaCurve using a per-particle random factor drawn at spawn.
	AlphaCurveMax FloatCurve
	// RotationCurve adds rotation in radians over a particle's normalized life in [0, 1]; empty adds 0.
	RotationCurve FloatCurve
	// RotationCurveMax, when non-empty, interpolates with RotationCurve using a per-particle random factor drawn at spawn.
	RotationCurveMax FloatCurve
	// ColorCurve evaluates a color over each particle's normalized life in [0, 1] and stores it on Particle.Color. Draw tints each particle's sprite by the color's RGB, and its alpha channel multiplies AlphaCurve into Particle.Alpha.
	ColorCurve ColorCurve
	// StartColor, when non-empty, samples a random gradient color once per particle at spawn and multiplies it component-wise with ColorCurve.
	StartColor ColorCurve
	// Seed seeds the emitter's PCG PRNG for deterministic emission and motion.
	Seed uint64
	// Z sets the sprite Z order used when drawing this emitter's particles.
	Z int
	// DrawOrder selects whether live particles draw oldest first (default) or youngest first.
	DrawOrder DrawOrder
	// Blend selects how this emitter's particles composite onto the drawing (zero is core.CompositeSourceOver).
	Blend core.CompositeOp
	// AlignToVelocity rotates each particle along its velocity vector atan2(VY, VX) (plus any initial rotation and RotationCurve offset).
	AlignToVelocity bool
	// VelocityStretch elongates each particle along its local X axis by 1 + speed*VelocityStretch; <= 0 disables velocity stretch.
	VelocityStretch float32
	// StretchMin clamps the velocity-stretch multiplier from below when > 0.
	StretchMin float32
	// StretchMax clamps the velocity-stretch multiplier from above when > 0.
	StretchMax float32
	// Flipbook configures animated sequential or grid-atlas frame playback over particle age.
	Flipbook Flipbook2D
	// Attractors lists world-space 2D force fields (point attractors/repulsors, vortices, box winds, and vector fields) applied during Update.
	Attractors []Attractor2D
	// Turbulence configures deterministic seeded divergence-free 2D curl-noise turbulence applied during Update.
	Turbulence Turbulence2D
	// Tint multiplies every drawn particle's sRGB and alpha channels (on top of ColorCurve and AlphaCurve), as sprite.Sprite.Tint does, and every trail color, gradient stop included; a textured trail, which takes only the alpha of its own colors, takes only the tint's alpha.
	// The zero value and opaque white leave particles untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Collision configures optional particle collision detection and response against a Collider.
	Collision CollisionConfig
	// Trail, when non-nil, automatically attaches a 2D ribbon trail to each emitted particle.
	Trail *TrailConfig
	// SubEmitters configures child bursts triggered on particle birth, death, or collision.
	SubEmitters []SubEmitterRule
	// OnParticleEvent, when non-nil, is called for every particle death and collision during Update, with the event's world position and velocity. It is not called for the emitter's child sub-emitters' own particles. Compiling event reporting into the game is opt-in: leave it nil to pay nothing.
	OnParticleEvent func(ParticleEvent)
	// Stats, when not nil, counts draw submissions for this emitter's particle batch (and any child sub-emitters without their own Stats). Draw adds to it and never resets it. Compiled to nothing under -tags release.
	Stats *sprite.DrawCounter
	// ReduceFlashes, when set, is asked during Update and Burst; while it reports true, strobe-like bursts (both scheduled Bursts and manual Burst calls) are rate-limited to at most MaxReducedBurstsPerSecond (3) per simulated second, particle and trail opacity is capped at ReducedFlashAlpha (0.25), and saturated-red particle and trail colors are desaturated. Child sub-emitters that set no ReduceFlashes of their own take this one. Pass an a11y.Assist's ReduceFlashes.
	ReduceFlashes func() bool

	particles  []Particle
	vertices   []core.CanvasVertex
	rng        *rand.Rand
	seeded     bool
	emitAcc    float64
	elapsed    time.Duration
	burstFired []int64
	burstTimes []time.Duration

	attachFn          func() (float32, float32)
	attachTransformFn func() (float32, float32, float32)
	prevX, prevY      float32
	hasPrevPos        bool

	particleTrails []*Trail
	fadingTrails   []*Trail
	trailPool      []*Trail

	children []*Emitter
	subDepth int

	paused         bool
	speedScale     float64
	speedScaleSet  bool
	suppressEvents bool
	loadedCollider Collider
}

// Update advances live particles by dt, removes expired ones, resolves collisions, updates trails and sub-emitters, and emits new particles at Rate.
// Non-positive dt does nothing.
func (e *Emitter) Update(dt time.Duration) {
	e.update(dt, true)
}

// Advance advances live particles by dt as Update does but emits none: continuous emission and scheduled bursts stay off, while live particles age, collide, and expire, and death-triggered sub-emitter bursts still fire. A stopped effect ages its trailing particles with it.
func (e *Emitter) Advance(dt time.Duration) {
	e.update(dt, false)
}

func (e *Emitter) update(dt time.Duration, emit bool) {
	if dt <= 0 || e.paused {
		return
	}
	if scale := e.SpeedScale(); scale == 0 {
		return
	} else if scale != 1 {
		dt = scaleDuration(dt, scale)
		if dt <= 0 {
			return
		}
	}

	// Sync position/rotation from any attached target.
	if e.attachTransformFn != nil {
		if !e.hasPrevPos {
			e.prevX, e.prevY = e.X, e.Y
			e.hasPrevPos = true
		}
		e.X, e.Y, e.Rotation = e.attachTransformFn()
	} else if e.attachFn != nil {
		if !e.hasPrevPos {
			e.prevX, e.prevY = e.X, e.Y
			e.hasPrevPos = true
		}
		e.X, e.Y = e.attachFn()
	}

	// Advance existing child sub-emitters before triggering new bursts from this step's events. Children emit only the bursts their parent triggers, so their own Rate and Bursts stay off.
	for _, ch := range e.children {
		if ch != nil {
			ch.update(dt, false)
		}
	}

	dtSec := float32(dt.Seconds())

	// Update fading trails from previously expired particles.
	if len(e.fadingTrails) > 0 {
		fw := 0
		for _, tr := range e.fadingTrails {
			tr.Update(dtSec)
			if tr.PointCount() > 0 {
				e.fadingTrails[fw] = tr
				fw++
			} else {
				e.releaseTrail(tr)
			}
		}
		clear(e.fadingTrails[fw:])
		e.fadingTrails = e.fadingTrails[:fw]
	}

	collideActive := e.Collision.Enabled && e.Collision.Mode != CollideNone && e.Collision.Collider != nil
	hasSubs := len(e.SubEmitters) > 0 && e.subDepth < maxSubEmitterDepth
	hasEvents := e.OnParticleEvent != nil && !e.suppressEvents
	hasTrails := e.Trail != nil || len(e.particleTrails) > 0
	hasAttractors := len(e.Attractors) > 0
	hasTurbulence := e.Turbulence.active()
	simTimeSec := float32(e.elapsed.Seconds()) + dtSec
	isLocal := e.Space == SpaceLocal
	// Gravity is a world-space acceleration; SpaceLocal velocities live in the emitter's rotated frame, so turn it into that frame like attractor and turbulence acceleration.
	effGX, effGY := e.GravityX, e.GravityY
	if e.GravityScale != 0 && !isBadFloat(e.GravityScale) {
		var wgx, wgy float32
		if !isBadFloat(e.WorldGravityX) {
			wgx = e.WorldGravityX
		}
		if !isBadFloat(e.WorldGravityY) {
			wgy = e.WorldGravityY
		}
		effGX += wgx * e.GravityScale
		effGY += wgy * e.GravityScale
	}
	effGX, effGY = e.worldDirToLocal(effGX, effGY)
	hasDampingCurve := len(e.DampingCurve) > 0
	hasRadialCurve := len(e.RadialAccelCurve) > 0
	hasTangentialCurve := len(e.TangentialAccelCurve) > 0
	hasOrbitCurve := len(e.OrbitVelocityCurve) > 0
	hasOrbitBase := e.OrbitVelocityMin != 0 || e.OrbitVelocityMax != 0
	hasOrbit := hasOrbitBase || hasOrbitCurve
	hasVOL := e.VelocityOverLifetime.active()
	hasSpeedCurve := len(e.SpeedCurve) > 0
	hasLimitVel := e.LimitVelocity.active()
	hasDragQuad := e.DragQuadratic > 0 && !isBadFloat(e.DragQuadratic)
	dragBySize := e.DragMultipliedBySize
	needLifeT := hasDampingCurve || hasRadialCurve || hasTangentialCurve || hasOrbitCurve || hasVOL || hasSpeedCurve || hasLimitVel

	var volSin, volCos float32
	volRotateLocalToWorld := hasVOL && e.Rotation != 0 && !isLocal && e.VelocityOverLifetime.Space == SpaceLocal
	volRotateWorldToLocal := hasVOL && e.Rotation != 0 && isLocal && e.VelocityOverLifetime.Space == SpaceWorld
	if volRotateLocalToWorld || volRotateWorldToLocal {
		s, c := math.Sincos(float64(e.Rotation))
		volSin, volCos = float32(s), float32(c)
	}

	hasSizeCurve := len(e.SizeCurve) > 0
	hasSizeCurveMax := len(e.SizeCurveMax) > 0
	hasAlphaCurve := len(e.AlphaCurve) > 0
	hasAlphaCurveMax := len(e.AlphaCurveMax) > 0
	hasColorCurve := len(e.ColorCurve) > 0
	hasRotCurve := len(e.RotationCurve) > 0
	hasRotCurveMax := len(e.RotationCurveMax) > 0
	sizeC := prepFloatCurve(e.SizeCurve)
	sizeCMax := prepFloatCurve(e.SizeCurveMax)
	alphaC := prepFloatCurve(e.AlphaCurve)
	alphaCMax := prepFloatCurve(e.AlphaCurveMax)
	colorC := prepColorCurve(e.ColorCurve)
	rotC := prepFloatCurve(e.RotationCurve)
	rotCMax := prepFloatCurve(e.RotationCurveMax)
	reduceFlashes := e.ReduceFlashes != nil && e.ReduceFlashes()
	hasStretch := e.VelocityStretch > 0 && !isBadFloat(e.VelocityStretch)
	stretchLo, stretchHi := e.StretchMin, e.StretchMax
	hasStretchLo := stretchLo > 0 && !isBadFloat(stretchLo)
	hasStretchHi := stretchHi > 0 && !isBadFloat(stretchHi)
	if hasStretchHi && hasStretchLo && stretchHi < stretchLo {
		stretchHi = stretchLo
	}
	hasFlipbook := e.Flipbook.Active()
	var flipGrid bool
	var flipTotal int
	var flipSeq []sprite.Frame
	if hasFlipbook {
		flipGrid = e.Flipbook.IsGrid()
		if flipGrid {
			flipTotal = e.Flipbook.GridFrames()
		} else {
			flipSeq = e.flipbookFrames()
		}
	}

	var eventBuf [16]ParticleEvent
	var events []ParticleEvent
	if hasEvents {
		events = eventBuf[:0]
	}

	write := 0
	for i := range e.particles {
		p := &e.particles[i]
		var tr *Trail
		if hasTrails && i < len(e.particleTrails) {
			tr = e.particleTrails[i]
		}

		p.Age += dt
		if p.Age >= p.Lifetime {
			if tr != nil {
				tr.Update(dtSec)
				if tr.PointCount() > 0 {
					e.fadingTrails = append(e.fadingTrails, tr)
				} else {
					e.releaseTrail(tr)
				}
			}
			if hasEvents || hasSubs {
				wx, wy := e.particleLocalToWorld(*p, p.X, p.Y)
				wvx, wvy := e.localVelToWorld(p.VX, p.VY)
				if hasEvents {
					events = append(events, ParticleEvent{Kind: ParticleEventDeath, X: wx, Y: wy, VX: wvx, VY: wvy})
				}
				if hasSubs {
					e.triggerSubEmitters(TriggerOnDeath, wx, wy, wvx, wvy)
				}
			}
			continue
		}

		prevPX, prevPY := p.X, p.Y
		if !p.stuck {
			var lifeT float32
			if needLifeT && p.Lifetime > 0 {
				lifeT = clamp01(float32(p.Age) / float32(p.Lifetime))
			}
			p.VX += effGX * dtSec
			p.VY += effGY * dtSec
			if p.damping > 0 {
				damp := p.damping
				if hasDampingCurve {
					c := e.DampingCurve.At(lifeT)
					if isBadFloat(c) || c <= 0 {
						damp = 0
					} else {
						damp *= c
					}
				}
				if dragBySize {
					if p.Size > 0 && !isBadFloat(p.Size) {
						damp *= p.Size
					} else {
						damp = 0
					}
				}
				if damp > 0 {
					vx64, vy64 := float64(p.VX), float64(p.VY)
					speed := float32(math.Sqrt(vx64*vx64 + vy64*vy64))
					if speed > 0 {
						factor := float32(math.Max(0, float64(speed-damp*dtSec)) / float64(speed))
						p.VX *= factor
						p.VY *= factor
					}
				}
			}
			if hasDragQuad {
				k := e.DragQuadratic
				if dragBySize {
					if p.Size > 0 && !isBadFloat(p.Size) {
						k *= p.Size
					} else {
						k = 0
					}
				}
				if k > 0 {
					vx64, vy64 := float64(p.VX), float64(p.VY)
					speed := float32(math.Sqrt(vx64*vx64 + vy64*vy64))
					if speed > 0 {
						factor := 1 / (1 + k*speed*dtSec)
						p.VX *= factor
						p.VY *= factor
					}
				}
			}
			if p.radialAccel != 0 || p.tangentialAccel != 0 {
				ra := p.radialAccel
				if hasRadialCurve && ra != 0 {
					c := e.RadialAccelCurve.At(lifeT)
					if isBadFloat(c) {
						ra = 0
					} else {
						ra *= c
					}
				}
				ta := p.tangentialAccel
				if hasTangentialCurve && ta != 0 {
					c := e.TangentialAccelCurve.At(lifeT)
					if isBadFloat(c) {
						ta = 0
					} else {
						ta *= c
					}
				}
				if ra != 0 || ta != 0 {
					// The emitter's position is the origin of local space, and X, Y in world space.
					dx, dy := p.X, p.Y
					if !isLocal {
						dx, dy = p.X-e.X, p.Y-e.Y
					}
					dx64, dy64 := float64(dx), float64(dy)
					if dist := float32(math.Sqrt(dx64*dx64 + dy64*dy64)); dist > 0 {
						nx, ny := dx/dist, dy/dist
						p.VX += (nx*ra - ny*ta) * dtSec
						p.VY += (ny*ra + nx*ta) * dtSec
					}
				}
			}
			if hasAttractors || hasTurbulence {
				wx, wy := p.X, p.Y
				if isLocal {
					wx, wy = e.particleLocalToWorld(*p, p.X, p.Y)
				}
				var extAX, extAY float32
				if hasAttractors {
					for ai := range e.Attractors {
						ax, ay := e.Attractors[ai].accel(wx, wy)
						extAX += ax
						extAY += ay
					}
				}
				if hasTurbulence {
					tx, ty := e.Turbulence.accel(wx, wy, simTimeSec, e.Seed)
					extAX += tx
					extAY += ty
				}
				if isLocal && e.Rotation != 0 {
					extAX, extAY = e.worldDirToLocal(extAX, extAY)
				}
				if !isBadFloat(extAX) && !isBadFloat(extAY) {
					p.VX += extAX * dtSec
					p.VY += extAY * dtSec
				}
			}
			if hasLimitVel {
				limit := e.LimitVelocity.Speed.At(lifeT)
				if limit >= 0 && !isBadFloat(limit) {
					vx64, vy64 := float64(p.VX), float64(p.VY)
					speed := float32(math.Sqrt(vx64*vx64 + vy64*vy64))
					if speed > limit {
						d := clamp01(e.LimitVelocity.Dampen)
						newSpeed := speed - (speed-limit)*d
						if newSpeed <= 0 {
							p.VX, p.VY = 0, 0
						} else {
							scale := newSpeed / speed
							p.VX *= scale
							p.VY *= scale
						}
					}
				}
			}
			moveVX, moveVY := p.VX, p.VY
			if hasVOL {
				var volX, volY float32
				if len(e.VelocityOverLifetime.X) > 0 {
					if v := e.VelocityOverLifetime.X.At(lifeT); !isBadFloat(v) {
						volX = v
					}
				}
				if len(e.VelocityOverLifetime.Y) > 0 {
					if v := e.VelocityOverLifetime.Y.At(lifeT); !isBadFloat(v) {
						volY = v
					}
				}
				if volX != 0 || volY != 0 {
					if volRotateLocalToWorld {
						volX, volY = volCos*volX-volSin*volY, volSin*volX+volCos*volY
					} else if volRotateWorldToLocal {
						volX, volY = volCos*volX+volSin*volY, -volSin*volX+volCos*volY
					}
					moveVX += volX
					moveVY += volY
				}
			}
			if hasSpeedCurve {
				if sm := e.SpeedCurve.At(lifeT); !isBadFloat(sm) {
					moveVX *= sm
					moveVY *= sm
				}
			}
			p.X += moveVX * dtSec
			p.Y += moveVY * dtSec
			if hasOrbit {
				turns := p.orbitVelocity
				if hasOrbitCurve {
					c := e.OrbitVelocityCurve.At(lifeT)
					if isBadFloat(c) {
						turns = 0
					} else if hasOrbitBase {
						turns *= c
					} else {
						turns = c
					}
				}
				if turns != 0 && !isBadFloat(turns) {
					angle := float64(turns) * (2 * math.Pi) * float64(dtSec)
					dx, dy := p.X, p.Y
					if !isLocal {
						dx, dy = p.X-e.X, p.Y-e.Y
					}
					if dx != 0 || dy != 0 {
						sn, cs := math.Sincos(angle)
						rx := float32(float64(dx)*cs - float64(dy)*sn)
						ry := float32(float64(dx)*sn + float64(dy)*cs)
						if isLocal {
							p.X, p.Y = rx, ry
						} else {
							p.X, p.Y = e.X+rx, e.Y+ry
						}
					}
				}
			}

			if collideActive {
				wPrevX, wPrevY := prevPX, prevPY
				wx, wy := p.X, p.Y
				if isLocal {
					wPrevX, wPrevY = e.particleLocalToWorld(*p, prevPX, prevPY)
					wx, wy = e.particleLocalToWorld(*p, p.X, p.Y)
				}
				hit, hitX, hitY, nx, ny := e.Collision.Collider.ResolveParticle(wPrevX, wPrevY, wx, wy, e.Collision.Radius)
				if hit {
					wasInContact := p.inContact
					p.inContact = true
					var wvx, wvy float32
					if (hasEvents || hasSubs) && (!wasInContact || e.Collision.Mode == CollideKill) {
						wvx, wvy = e.localVelToWorld(p.VX, p.VY)
						if hasEvents {
							events = append(events, ParticleEvent{Kind: ParticleEventCollision, X: hitX, Y: hitY, VX: wvx, VY: wvy})
						}
						if hasSubs {
							e.triggerSubEmitters(TriggerOnCollision, hitX, hitY, wvx, wvy)
						}
					}
					killed := false
					switch e.Collision.Mode {
					case CollideKill:
						killed = true
					case CollideStop:
						if isLocal {
							p.X, p.Y = e.particleWorldToLocal(*p, hitX, hitY)
						} else {
							p.X, p.Y = hitX, hitY
						}
						p.VX, p.VY = 0, 0
					case CollideStick:
						if isLocal {
							p.X, p.Y = e.particleWorldToLocal(*p, hitX, hitY)
						} else {
							p.X, p.Y = hitX, hitY
						}
						p.VX, p.VY = 0, 0
						p.stuck = true
					case CollideBounce:
						lnx, lny := nx, ny
						if isLocal {
							p.X, p.Y = e.particleWorldToLocal(*p, hitX, hitY)
							lnx, lny = e.worldDirToLocal(nx, ny)
						} else {
							p.X, p.Y = hitX, hitY
						}
						vn := p.VX*lnx + p.VY*lny
						if vn < 0 {
							restitution := e.Collision.Bounce
							if restitution < 0 {
								restitution = 0
							}
							friction := clamp01(e.Collision.Friction)
							tx := p.VX - vn*lnx
							ty := p.VY - vn*lny
							damp := 1 - friction
							tx *= damp
							ty *= damp
							vnNew := -vn * restitution
							p.VX = tx + vnNew*lnx
							p.VY = ty + vnNew*lny
						}
					}
					if !killed && !wasInContact && e.Collision.LifetimeLoss > 0 && !isBadFloat(e.Collision.LifetimeLoss) {
						loss := clamp01(e.Collision.LifetimeLoss)
						p.Age += time.Duration(float64(p.Lifetime) * float64(loss))
						if p.Age >= p.Lifetime {
							killed = true
						}
					}
					if !killed && e.Collision.MinKillSpeed > 0 && !isBadFloat(e.Collision.MinKillSpeed) {
						minSpd := e.Collision.MinKillSpeed
						if p.VX*p.VX+p.VY*p.VY < minSpd*minSpd {
							killed = true
						}
					}
					if killed {
						if tr != nil {
							tr.Update(dtSec)
							if tr.PointCount() > 0 {
								e.fadingTrails = append(e.fadingTrails, tr)
							} else {
								e.releaseTrail(tr)
							}
						}
						if hasEvents || hasSubs {
							if wasInContact && e.Collision.Mode != CollideKill {
								wvx, wvy = e.localVelToWorld(p.VX, p.VY)
							}
							if hasEvents {
								events = append(events, ParticleEvent{Kind: ParticleEventDeath, X: hitX, Y: hitY, VX: wvx, VY: wvy})
							}
							if hasSubs {
								e.triggerSubEmitters(TriggerOnDeath, hitX, hitY, wvx, wvy)
							}
						}
						continue
					}
				} else {
					p.inContact = false
				}
			} else {
				p.inContact = false
			}
		}

		var t float32
		if p.Lifetime > 0 {
			t = clamp01(float32(p.Age) / float32(p.Lifetime))
		}
		sz := float32(1)
		if hasSizeCurve {
			sz = sizeC.eval(t)
		}
		if hasSizeCurveMax {
			szMax := sizeCMax.eval(t)
			sz += (szMax - sz) * p.curveFactor
		}
		if p.scale != 1 {
			sz *= p.scale
		}
		p.Size = sz

		al := float32(1)
		if hasAlphaCurve {
			al = alphaC.eval(t)
		}
		if hasAlphaCurveMax {
			alMax := alphaCMax.eval(t)
			al += (alMax - al) * p.curveFactor
		}
		color := core.RGB(0xffffff)
		if p.overrideColor {
			color = p.startColor
			al *= float32(color&0xff) / 255
		} else if hasColorCurve {
			color = colorC.eval(t)
			if p.hasStartColor {
				color = multiplyColorRGBA(color, p.startColor)
			}
			al *= float32(color&0xff) / 255
		} else if p.hasStartColor {
			color = p.startColor
			al *= float32(color&0xff) / 255
		}
		if reduceFlashes {
			color = flashcolor.DesaturateRed(color)
			al = min(al, ReducedFlashAlpha)
		}
		p.Color = color
		p.Alpha = clamp01(al)

		var rot float32
		if e.AlignToVelocity {
			if p.VX != 0 || p.VY != 0 {
				p.velAngle = float32(math.Atan2(float64(p.VY), float64(p.VX)))
			}
			rot = p.velAngle + p.initialRotation
		} else {
			rot = p.initialRotation + p.rotationSpeed*float32(p.Age.Seconds())
		}
		if hasRotCurve || hasRotCurveMax {
			var rLo float32
			if hasRotCurve {
				rLo = rotC.eval(t)
			}
			if hasRotCurveMax {
				rHi := rotCMax.eval(t)
				rot += rLo + (rHi-rLo)*p.curveFactor
			} else {
				rot += rLo
			}
		}
		p.Rotation = rot

		stretch := float32(1)
		if hasStretch {
			vx64, vy64 := float64(p.VX), float64(p.VY)
			speed := float32(math.Sqrt(vx64*vx64 + vy64*vy64))
			stretch = 1 + speed*e.VelocityStretch
			if hasStretchLo && stretch < stretchLo {
				stretch = stretchLo
			}
			if hasStretchHi && stretch > stretchHi {
				stretch = stretchHi
			}
		}
		p.Stretch = stretch

		if hasFlipbook {
			ageSec := float32(p.Age.Seconds())
			if flipGrid {
				idx := e.Flipbook.FrameIndex(ageSec, t, p.flipbookStart, flipTotal)
				p.Frame = e.Flipbook.gridCell(p.baseFrame, idx)
			} else if len(flipSeq) > 0 {
				idx := e.Flipbook.FrameIndex(ageSec, t, p.flipbookStart, len(flipSeq))
				p.Frame = flipSeq[idx]
			}
		}

		if write != i {
			e.particles[write] = *p
		}
		if hasTrails {
			if tr == nil && e.Trail != nil {
				tr = e.acquireTrail(*e.Trail)
				tr.setAnchor(p.anchorX, p.anchorY, p.hasAnchor)
				tr.AddPoint(prevPX, prevPY)
			}
			if tr != nil {
				tr.Update(dtSec)
				tr.AddPoint(p.X, p.Y)
			}
			if write < len(e.particleTrails) {
				e.particleTrails[write] = tr
			} else {
				e.particleTrails = append(e.particleTrails, tr)
			}
		}
		write++
	}
	clear(e.particles[write:])
	e.particles = e.particles[:write]
	if hasTrails {
		if write < len(e.particleTrails) {
			clear(e.particleTrails[write:])
			e.particleTrails = e.particleTrails[:write]
		}
	}

	if emit {
		if rate := effectiveRate(e.Rate, e.RateCurve, e.RateCurveDuration, e.elapsed, dt); rate > 0 {
			e.emitAcc += rate * dt.Seconds()
			if e.emitAcc >= 1 {
				n := int(e.emitAcc)
				e.emitAcc -= float64(n)
				maxP := e.maxParticles()
				if e.Overflow == OverflowKillOldest {
					if n > maxP {
						n = maxP
					}
					if needEvict := len(e.particles) + n - maxP; needEvict > 0 {
						e.evictOldest(needEvict)
					}
				} else {
					room := maxP - len(e.particles)
					if n > room {
						n = room
					}
				}
				if n > 0 {
					e.initRNG()
					e.ensureCap(len(e.particles) + n)
					interpolate := !isLocal && e.hasPrevPos && n > 1 && (e.prevX != e.X || e.prevY != e.Y)
					if interpolate {
						dx := e.X - e.prevX
						dy := e.Y - e.prevY
						invN := float32(1) / float32(n)
						for k := range n {
							frac := float32(k+1) * invN
							e.spawnAtWithParams(e.prevX+dx*frac, e.prevY+dy*frac, 0, 0, EmitParams{})
						}
					} else {
						for range n {
							e.spawnAtWithParams(e.X, e.Y, 0, 0, EmitParams{})
						}
					}
				}
			}
		}
	}

	if math.MaxInt64-e.elapsed < dt {
		e.elapsed = math.MaxInt64
	} else {
		e.elapsed += dt
	}
	if emit && len(e.Bursts) > 0 {
		e.fireScheduledBursts()
	}

	e.prevX, e.prevY = e.X, e.Y
	e.hasPrevPos = true

	for _, ev := range events {
		fn := e.OnParticleEvent
		if fn == nil {
			break
		}
		fn(ev)
	}
}

func (e *Emitter) fireScheduledBursts() {
	e.burstFired = resizeBurstFired(e.burstFired, len(e.Bursts))
	maxP := e.maxParticles()
	killOldest := e.Overflow == OverflowKillOldest
	reduce := e.ReduceFlashes != nil && e.ReduceFlashes()
	for i, b := range e.Bursts {
		due := takeDueBurstFirings(b, e.elapsed, &e.burstFired[i])
		if due == 0 {
			continue
		}

		prob := burstProbability(b)
		hasProb := prob > 0 && prob < 1
		hasRange := b.CountMax > b.Count

		if !killOldest && len(e.particles) >= maxP {
			continue
		}

		// Legacy O(1) fast path when count is fixed, probability always fires, and ReduceFlashes is off.
		if !reduce && !hasProb && !hasRange {
			if killOldest {
				e.burstWithParams(burstSpawnCount(due, b.Count, maxP), 0, 0, false, EmitParams{})
				continue
			}
			e.burstWithParams(burstSpawnCount(due, b.Count, maxP-len(e.particles)), 0, 0, false, EmitParams{})
			continue
		}

		// Bound astronomical due counts from tiny intervals + huge dt so Update never hangs.
		due = min(due, maxBurstDueIters)
		for range due {
			if !killOldest && len(e.particles) >= maxP {
				break
			}
			if hasProb {
				e.initRNG()
				if e.rng.Float32() >= prob {
					continue
				}
			}
			n := b.Count
			if hasRange {
				e.initRNG()
				n = burstRangeCount(b, e.rng)
			}
			if n <= 0 {
				continue
			}
			if reduce && !allowReducedBurst(&e.burstTimes, e.elapsed) {
				break
			}
			e.burstWithParams(n, 0, 0, false, EmitParams{})
		}
	}
}

// maxBurstDueIters bounds how many due firings of one scheduled burst are rolled one by one in a single step, so a tiny Interval with a huge step never hangs Update or Step.
const maxBurstDueIters = 1_000_000

// resizeBurstFired returns fired resized to n entries, keeping the counts of bursts that remain and starting added ones at zero.
func resizeBurstFired(fired []int64, n int) []int64 {
	if len(fired) < n {
		next := make([]int64, n)
		copy(next, fired)
		return next
	}
	if len(fired) > n {
		clear(fired[n:])
		return fired[:n]
	}
	return fired
}

// takeDueBurstFirings returns how many firings of b have come due by elapsed emitter time since *fired, and records them in *fired. A burst first fires at Time and then once every Interval, Cycles times in all (0 or 1 means once, negative repeats indefinitely); a burst with a negative Count or Time, or with neither a positive Count nor a positive CountMax, never fires.
func takeDueBurstFirings(b Burst, elapsed time.Duration, fired *int64) int64 {
	if b.Count < 0 || (b.Count == 0 && b.CountMax <= 0) || b.Time < 0 || elapsed < b.Time {
		return 0
	}
	cycles := int64(b.Cycles)
	if cycles == 0 {
		cycles = 1
	}
	if cycles > 0 && *fired >= cycles {
		return 0
	}
	var totalDue int64
	if b.Interval <= 0 {
		totalDue = 1
	} else {
		steps := int64((elapsed - b.Time) / b.Interval)
		if steps == math.MaxInt64 {
			totalDue = math.MaxInt64
		} else {
			totalDue = steps + 1
		}
		if cycles > 0 && totalDue > cycles {
			totalDue = cycles
		}
	}
	if totalDue <= *fired {
		return 0
	}
	due := totalDue - *fired
	*fired = totalDue
	return due
}

// burstSpawnCount returns how many particles due firings of count particles each emit when at most limit fit, without overflowing.
func burstSpawnCount(due int64, count, limit int) int {
	if due >= int64(limit) || int64(count) >= int64(limit) || due*int64(count) >= int64(limit) {
		return limit
	}
	return int(due) * count
}

// burstProbability returns b's per-firing chance with an invalid or negative Probability treated as 0, which always fires.
func burstProbability(b Burst) float32 {
	if isBadFloat(b.Probability) || b.Probability < 0 {
		return 0
	}
	return b.Probability
}

// burstRangeCount draws one firing's particle count uniformly from [b.Count, b.CountMax]; the caller ensures CountMax > Count.
func burstRangeCount(b Burst, rng *rand.Rand) int {
	span := b.CountMax - b.Count
	if span == math.MaxInt {
		return b.Count + int(rng.Uint64()&uint64(math.MaxInt))
	}
	return b.Count + rng.IntN(span+1)
}

// Burst immediately emits up to count particles without waiting for Update or requiring Rate > 0, respecting MaxParticles and Overflow. When ReduceFlashes reports true, bursts are rate-limited to at most MaxReducedBurstsPerSecond per simulated second.
func (e *Emitter) Burst(count int) {
	e.burst(count, 0, 0, true)
}

// Emit immediately emits up to count particles with per-call overrides in p while leaving the emitter's own position and configuration unchanged.
// It respects MaxParticles, Overflow, and ReduceFlashes identically to Burst.
func (e *Emitter) Emit(count int, p EmitParams) {
	e.burstWithParams(count, 0, 0, true, p)
}

func (e *Emitter) burst(count int, ivx, ivy float32, checkLimit bool) {
	e.burstWithParams(count, ivx, ivy, checkLimit, EmitParams{})
}

func (e *Emitter) burstWithParams(count int, ivx, ivy float32, checkLimit bool, p EmitParams) {
	if count <= 0 {
		return
	}
	maxP := e.maxParticles()
	if e.Overflow == OverflowKillOldest {
		if count > maxP {
			count = maxP
		}
	} else {
		room := maxP - len(e.particles)
		if count > room {
			count = room
		}
	}
	if count <= 0 {
		return
	}
	if checkLimit && e.ReduceFlashes != nil && e.ReduceFlashes() && !allowReducedBurst(&e.burstTimes, e.elapsed) {
		return
	}
	if e.Overflow == OverflowKillOldest {
		if needEvict := len(e.particles) + count - maxP; needEvict > 0 {
			e.evictOldest(needEvict)
		}
	}
	e.initRNG()
	e.ensureCap(len(e.particles) + count)
	ox, oy := e.X, e.Y
	if p.HasPosition && !isBadFloat(p.X) && !isBadFloat(p.Y) {
		ox, oy = p.X, p.Y
	}
	for range count {
		e.spawnAtWithParams(ox, oy, ivx, ivy, p)
	}
}

func (e *Emitter) evictOldest(needEvict int) {
	if needEvict <= 0 || len(e.particles) == 0 {
		return
	}
	if needEvict >= len(e.particles) {
		clear(e.particles)
		e.particles = e.particles[:0]
		for _, tr := range e.particleTrails {
			e.releaseTrail(tr)
		}
		clear(e.particleTrails)
		e.particleTrails = e.particleTrails[:0]
		return
	}
	// e.particles is maintained in spawn order (oldest first). Evict silently without firing death events or sub-emitters.
	copy(e.particles, e.particles[needEvict:])
	rem := len(e.particles) - needEvict
	clear(e.particles[rem:])
	e.particles = e.particles[:rem]
	if len(e.particleTrails) > 0 {
		evictTrails := min(needEvict, len(e.particleTrails))
		for i := range evictTrails {
			e.releaseTrail(e.particleTrails[i])
		}
		copy(e.particleTrails, e.particleTrails[evictTrails:])
		remT := len(e.particleTrails) - evictTrails
		clear(e.particleTrails[remT:])
		e.particleTrails = e.particleTrails[:remT]
	}
}

func effectiveRate(baseRate float32, curve FloatCurve, duration, elapsed, dt time.Duration) float64 {
	if !(baseRate > 0) || isBadFloat(baseRate) {
		return 0
	}
	rate := float64(baseRate)
	if len(curve) > 0 && duration > 0 {
		clampMult := func(t float32) float64 {
			m := curve.At(t)
			if !(m > 0) || isBadFloat(m) {
				return 0
			}
			return float64(m)
		}
		e0 := max(elapsed, time.Duration(0))
		var mult float64
		switch {
		case e0 >= duration:
			mult = clampMult(1)
		case dt > 0 && duration-e0 < dt:
			// Step crosses RateCurveDuration: integrate [e0, duration] with its midpoint and [duration, e0+dt] at t=1.
			d1 := float64(duration - e0)
			d2 := float64(dt) - d1
			t1 := float32((float64(e0) + float64(duration)) * 0.5 / float64(duration))
			mult = (clampMult(t1)*d1 + clampMult(1)*d2) / float64(dt)
		default:
			t := float32((float64(e0) + float64(dt)*0.5) / float64(duration))
			mult = clampMult(t)
		}
		if !(mult > 0) {
			return 0
		}
		rate *= mult
	}
	if !(rate > 0) || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return 0
	}
	return rate
}

// Draw draws particle trails, all live particles in a single DrawVertices call (oldest first), and any managed child sub-emitters into d.
func (e *Emitter) Draw(d *core.Drawing) {
	if d == nil {
		return
	}
	const opaqueWhite = core.Color(0xffffffff)
	tinted := e.Tint != 0 && e.Tint != opaqueWhite
	if tinted && e.Tint&0xff == 0 {
		return
	}
	tintAlpha := float32(1)
	var trailTint core.Color
	if tinted {
		tintAlpha = float32(e.Tint&0xff) / 255
		trailTint = e.Tint
	}

	if len(e.fadingTrails) > 0 || len(e.particleTrails) > 0 {
		reduceFlashes := e.ReduceFlashes != nil && e.ReduceFlashes()
		localTrail := e.Space == SpaceLocal
		if localTrail && e.hasAnchoredTrails() {
			drawLocalTrail := func(tr *Trail) {
				if tr == nil {
					return
				}
				ax, ay := e.X, e.Y
				if tr.anchored {
					ax, ay = tr.anchorX, tr.anchorY
				}
				d.Save()
				d.Translate(ax, ay)
				if e.Rotation != 0 {
					d.Rotate(e.Rotation)
				}
				tr.draw(d, trailTint, reduceFlashes)
				d.Restore()
			}
			for _, tr := range e.fadingTrails {
				drawLocalTrail(tr)
			}
			for _, tr := range e.particleTrails {
				drawLocalTrail(tr)
			}
		} else {
			if localTrail {
				d.Save()
				d.Translate(e.X, e.Y)
				if e.Rotation != 0 {
					d.Rotate(e.Rotation)
				}
			}
			for _, tr := range e.fadingTrails {
				if tr != nil {
					tr.draw(d, trailTint, reduceFlashes)
				}
			}
			for _, tr := range e.particleTrails {
				if tr != nil {
					tr.draw(d, trailTint, reduceFlashes)
				}
			}
			if localTrail {
				d.Restore()
			}
		}
	}

	if e.Atlas != nil && !e.Atlas.Image.Empty() && len(e.particles) > 0 {
		n := len(e.particles)
		needVerts := n * 6
		if cap(e.vertices) < needVerts {
			capWant := grownParticleCap(cap(e.vertices)/6, n, e.maxParticles()) * 6
			e.vertices = make([]core.CanvasVertex, 0, capWant)
		} else {
			e.vertices = e.vertices[:0]
		}

		isLocal := e.Space == SpaceLocal
		var sinR, cosR float32
		hasLocalRot := isLocal && e.Rotation != 0
		if hasLocalRot {
			sn, cs := math.Sincos(float64(e.Rotation))
			sinR, cosR = float32(sn), float32(cs)
		}

		visibleCount := 0
		for step := range n {
			i := step
			if e.DrawOrder == DrawOrderYoungestFirst {
				i = n - 1 - step
			}
			p := &e.particles[i]
			f := &p.Frame
			if !(f.W > 0) || !(f.H > 0) || !(p.Alpha > 0) || p.Size == 0 {
				continue
			}
			stretch := p.Stretch
			if stretch == 0 {
				stretch = 1
			}
			scaleX := p.Size * stretch
			scaleY := p.Size
			if scaleX == 0 || isBadFloat(scaleX) || isBadFloat(scaleY) || isBadFloat(p.Alpha) {
				continue
			}

			sx, sy, srot := p.X, p.Y, p.Rotation
			if isLocal {
				ax, ay := e.particleOrigin(*p)
				if hasLocalRot {
					sx = ax + cosR*p.X - sinR*p.Y
					sy = ay + sinR*p.X + cosR*p.Y
					srot = p.Rotation + e.Rotation
				} else {
					sx = ax + p.X
					sy = ay + p.Y
				}
			}
			if isBadFloat(sx) || isBadFloat(sy) || isBadFloat(srot) {
				continue
			}

			alpha := p.Alpha
			rgb := p.Color | 0xff
			if p.Color == 0 {
				rgb = opaqueWhite
			}
			if tinted {
				alpha *= tintAlpha
				rgb = multiplyColorRGB(rgb, e.Tint)
			}
			a8 := clampByte(clamp01(alpha) * 255)
			if a8 == 0 {
				continue
			}
			vColor := (rgb & 0xffffff00) | core.Color(a8)

			fw, fh := f.Width, f.Height
			if fw == 0 {
				fw = f.W
			}
			if fh == 0 {
				fh = f.H
			}
			ox, oy := fw*0.5, fh*0.5
			if f.Mesh != nil {
				// A polygon-packed frame draws only its mesh's triangles, never the neighbouring frames' slivers its rectangle holds.
				if e.appendMeshParticle(f, ox, oy, scaleX, scaleY, sx, sy, srot, vColor) {
					visibleCount++
				}
				continue
			}
			x0 := f.OffsetX - ox
			x1 := x0 + f.W
			y0 := f.OffsetY - oy
			y1 := y0 + f.H
			// Texture coordinates of the top left, top right, bottom right and bottom left corners.
			tlU, tlV, trU, trV := f.X, f.Y, f.X+f.W, f.Y
			brU, brV, blU, blV := f.X+f.W, f.Y+f.H, f.X, f.Y+f.H
			if f.Rotated {
				// The image holds the picture turned a quarter turn clockwise, H wide and W high, its top left at that part's top right.
				tlU, tlV, trU, trV = f.X+f.H, f.Y, f.X+f.H, f.Y+f.W
				brU, brV, blU, blV = f.X, f.Y+f.W, f.X, f.Y
			}
			if f.FlipX {
				x0, x1 = -x1, -x0
				tlU, tlV, trU, trV = trU, trV, tlU, tlV
				blU, blV, brU, brV = brU, brV, blU, blV
			}
			if f.FlipY {
				y0, y1 = -y1, -y0
				tlU, tlV, blU, blV = blU, blV, tlU, tlV
				trU, trV, brU, brV = brU, brV, trU, trV
			}

			lx0, lx1 := x0*scaleX, x1*scaleX
			ly0, ly1 := y0*scaleY, y1*scaleY

			var tlX, tlY, trX, trY, brX, brY, blX, blY float32
			if srot == 0 {
				tlX, tlY = sx+lx0, sy+ly0
				trX, trY = sx+lx1, sy+ly0
				brX, brY = sx+lx1, sy+ly1
				blX, blY = sx+lx0, sy+ly1
			} else {
				sn, cs := math.Sincos(float64(srot))
				s, c := float32(sn), float32(cs)
				c0, s0 := c*lx0, s*lx0
				c1, s1 := c*lx1, s*lx1
				sy0, cy0 := s*ly0, c*ly0
				sy1, cy1 := s*ly1, c*ly1
				tlX, tlY = sx+c0-sy0, sy+s0+cy0
				trX, trY = sx+c1-sy0, sy+s1+cy0
				brX, brY = sx+c1-sy1, sy+s1+cy1
				blX, blY = sx+c0-sy1, sy+s0+cy1
			}

			tl := core.CanvasVertex{Position: core.Point{X: core.Points(tlX), Y: core.Points(tlY)}, TexCoord: core.Point{X: core.Points(tlU), Y: core.Points(tlV)}, Color: vColor}
			tr := core.CanvasVertex{Position: core.Point{X: core.Points(trX), Y: core.Points(trY)}, TexCoord: core.Point{X: core.Points(trU), Y: core.Points(trV)}, Color: vColor}
			br := core.CanvasVertex{Position: core.Point{X: core.Points(brX), Y: core.Points(brY)}, TexCoord: core.Point{X: core.Points(brU), Y: core.Points(brV)}, Color: vColor}
			bl := core.CanvasVertex{Position: core.Point{X: core.Points(blX), Y: core.Points(blY)}, TexCoord: core.Point{X: core.Points(blU), Y: core.Points(blV)}, Color: vColor}
			vStart := len(e.vertices)
			if vStart+6 <= cap(e.vertices) {
				vSlice := e.vertices[:vStart+6]
				vSlice[vStart+0] = tl
				vSlice[vStart+1] = tr
				vSlice[vStart+2] = br
				vSlice[vStart+3] = tl
				vSlice[vStart+4] = br
				vSlice[vStart+5] = bl
				e.vertices = vSlice
			} else {
				e.vertices = append(e.vertices, tl, tr, br, tl, br, bl)
			}
			visibleCount++
		}

		if len(e.vertices) > 0 {
			if e.Blend != core.CompositeSourceOver {
				d.Save().SetComposite(e.Blend).DrawVertices(e.Atlas.Image, e.vertices).Restore()
			} else {
				d.DrawVertices(e.Atlas.Image, e.vertices)
			}
			e.recordDrawStats(visibleCount)
		}
	}

	for _, ch := range e.children {
		if ch != nil {
			if tinted {
				prev := ch.Tint
				combined := e.Tint
				if prev != 0 {
					combined = multiplyColorRGBA(prev, e.Tint)
				}
				if combined&0xff != 0 {
					ch.Tint = combined
					e.drawChild(d, ch)
					ch.Tint = prev
				}
			} else {
				e.drawChild(d, ch)
			}
		}
	}
}

// appendMeshParticle appends the triangles of f's mesh to e.vertices for a particle at sx, sy turned by rot, each vertex taken from the frame's centre ox, oy, mirrored by the frame's flips and scaled by scaleX, scaleY, and reports whether it appended any. It skips triangles whose indices fall outside the mesh.
func (e *Emitter) appendMeshParticle(f *sprite.Frame, ox, oy, scaleX, scaleY, sx, sy, rot float32, c core.Color) bool {
	sn, cs := float32(0), float32(1)
	if rot != 0 {
		s64, c64 := math.Sincos(float64(rot))
		sn, cs = float32(s64), float32(c64)
	}
	mesh := f.Mesh
	n := min(len(mesh.Vertices), len(mesh.UV))
	start := len(e.vertices)
	for _, t := range mesh.Triangles {
		if uint(t[0]) >= uint(n) || uint(t[1]) >= uint(n) || uint(t[2]) >= uint(n) {
			continue
		}
		for _, i := range t {
			lx, ly := mesh.Vertices[i].X-ox, mesh.Vertices[i].Y-oy
			if f.FlipX {
				lx = -lx
			}
			if f.FlipY {
				ly = -ly
			}
			lx, ly = lx*scaleX, ly*scaleY
			uv := mesh.UV[i]
			e.vertices = append(e.vertices, core.CanvasVertex{
				Position: core.Point{X: core.Points(sx + cs*lx - sn*ly), Y: core.Points(sy + sn*lx + cs*ly)},
				TexCoord: core.Point{X: core.Points(uv.X), Y: core.Points(uv.Y)},
				Color:    c,
			})
		}
	}
	return len(e.vertices) > start
}

func multiplyColorRGB(a, b core.Color) core.Color {
	ar, ag, ab := uint32(a>>24&0xff), uint32(a>>16&0xff), uint32(a>>8&0xff)
	br, bg, bb := uint32(b>>24&0xff), uint32(b>>16&0xff), uint32(b>>8&0xff)
	return core.Color(((ar*br+127)/255)<<24 | ((ag*bg+127)/255)<<16 | ((ab*bb+127)/255)<<8 | 0xff)
}

func multiplyColorRGBA(a, b core.Color) core.Color {
	ar, ag, ab, aa := uint32(a>>24&0xff), uint32(a>>16&0xff), uint32(a>>8&0xff), uint32(a&0xff)
	br, bg, bb, ba := uint32(b>>24&0xff), uint32(b>>16&0xff), uint32(b>>8&0xff), uint32(b&0xff)
	return core.Color(((ar*br+127)/255)<<24 | ((ag*bg+127)/255)<<16 | ((ab*bb+127)/255)<<8 | (aa*ba+127)/255)
}

// Count returns the number of currently live particles in this emitter (excluding child sub-emitters).
func (e *Emitter) Count() int { return len(e.particles) }

// Active reports whether the emitter or any of its child sub-emitters currently has at least one live particle or fading trail.
func (e *Emitter) Active() bool {
	if e == nil {
		return false
	}
	if len(e.particles) > 0 || len(e.fadingTrails) > 0 {
		return true
	}
	for _, ch := range e.children {
		if ch != nil && ch.Active() {
			return true
		}
	}
	return false
}

// IsEmitting reports whether the emitter is unpaused with a positive speed scale and still has continuous emission or pending scheduled bursts.
func (e *Emitter) IsEmitting() bool {
	if e == nil || e.paused || e.SpeedScale() == 0 {
		return false
	}
	if e.Rate > 0 && !isBadFloat(e.Rate) {
		return true
	}
	for i, b := range e.Bursts {
		if b.Count < 0 || (b.Count == 0 && b.CountMax <= 0) || b.Time < 0 {
			continue
		}
		if b.Cycles < 0 {
			return true
		}
		cycles := int64(b.Cycles)
		if cycles == 0 {
			cycles = 1
		}
		var fired int64
		if i < len(e.burstFired) {
			fired = e.burstFired[i]
		}
		if fired < cycles {
			return true
		}
	}
	return false
}

// SetPaused pauses or resumes simulation for e. While paused, Update and Advance do not move particles or advance elapsed time.
func (e *Emitter) SetPaused(paused bool) {
	if e == nil {
		return
	}
	e.paused = paused
}

// Paused reports whether simulation for e is currently paused.
func (e *Emitter) Paused() bool {
	return e != nil && e.paused
}

// SetSpeedScale scales the dt passed to Update and Advance. Values <= 0 or non-finite clamp to 0, freezing simulation time.
func (e *Emitter) SetSpeedScale(scale float64) {
	if e == nil {
		return
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 {
		scale = 0
	}
	e.speedScale = scale
	e.speedScaleSet = true
}

// SpeedScale returns e's current simulation speed scale (1 by default).
func (e *Emitter) SpeedScale() float64 {
	if e == nil || !e.speedScaleSet {
		return 1
	}
	return e.speedScale
}

// Seek resets e and replays fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0) up to t, with OnParticleEvent suppressed.
func (e *Emitter) Seek(t, step time.Duration) {
	if e == nil || t < 0 {
		return
	}
	e.Reset()
	if t > 0 {
		e.simulateSilent(t, step)
	}
}

// Simulate advances e from its current state by d in fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0), with OnParticleEvent suppressed.
func (e *Emitter) Simulate(d, step time.Duration) {
	if e == nil || d <= 0 {
		return
	}
	e.simulateSilent(d, step)
}

func (e *Emitter) simulateSilent(d, step time.Duration) {
	if d <= 0 {
		return
	}
	if step <= 0 {
		step = DefaultPrewarmStep
	}
	prevPaused := e.paused
	prevSuppress := e.suppressEvents
	prevScale := e.speedScale
	prevScaleSet := e.speedScaleSet
	e.paused = false
	e.suppressEvents = true
	e.speedScale = 1
	e.speedScaleSet = true
	defer func() {
		e.paused = prevPaused
		e.suppressEvents = prevSuppress
		e.speedScale = prevScale
		e.speedScaleSet = prevScaleSet
	}()
	for rem := d; rem > 0; {
		dt := step
		if rem < dt {
			dt = rem
		}
		e.Update(dt)
		rem -= dt
	}
}

// restartCycle resets emission timing, scheduled bursts, and the PRNG for a new loop cycle while keeping existing live particles and trails alive.
func (e *Emitter) restartCycle() {
	e.rng = nil
	e.seeded = false
	e.emitAcc = 0
	e.elapsed = 0
	clear(e.burstFired)
	e.burstFired = e.burstFired[:0]
	e.burstTimes = e.burstTimes[:0]
}

func scaleDuration(dt time.Duration, scale float64) time.Duration {
	if dt <= 0 || !(scale > 0) || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return 0
	}
	if scale == 1 {
		return dt
	}
	scaled := float64(dt) * scale
	if scaled >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return time.Duration(math.Round(scaled))
}

// Particles returns the live particles in spawn order.
// The returned slice is backed by the emitter's storage and reused on subsequent updates; copy it to retain a snapshot.
func (e *Emitter) Particles() []Particle { return e.particles }

// Clear removes all live particles, trails, and child sub-emitter particles, and resets the fractional emission accumulator without resetting the PRNG.
func (e *Emitter) Clear() {
	clear(e.particles)
	e.particles = e.particles[:0]
	e.vertices = e.vertices[:0]
	e.emitAcc = 0
	e.elapsed = 0
	clear(e.burstFired)
	e.burstFired = e.burstFired[:0]
	e.burstTimes = e.burstTimes[:0]
	e.hasPrevPos = false

	for _, tr := range e.particleTrails {
		e.releaseTrail(tr)
	}
	clear(e.particleTrails)
	e.particleTrails = e.particleTrails[:0]
	for _, tr := range e.fadingTrails {
		e.releaseTrail(tr)
	}
	clear(e.fadingTrails)
	e.fadingTrails = e.fadingTrails[:0]

	for _, ch := range e.children {
		if ch != nil {
			ch.Clear()
		}
	}
}

// Reset clears all live particles, trails, and child sub-emitters and re-seeds the PRNG from Seed so subsequent updates replay identically.
func (e *Emitter) Reset() {
	e.Clear()
	e.rng = nil
	e.seeded = false
	for _, ch := range e.children {
		if ch != nil {
			ch.Reset()
		}
	}
}

func (e *Emitter) maxParticles() int {
	if e.MaxParticles > 0 {
		return e.MaxParticles
	}
	return defaultMaxParticles
}

func (e *Emitter) initRNG() {
	if !e.seeded {
		e.rng = rand.New(rand.NewPCG(e.Seed, pcgStream))
		e.seeded = true
	}
}

const initialParticleCap = 64

// grownParticleCap returns the next geometrically grown capacity for a particle slice that needs want elements up to limit.
func grownParticleCap(curCap, want, limit int) int {
	if want <= curCap {
		return curCap
	}
	next := max(curCap, initialParticleCap)
	for next < want {
		if limit > 0 && next >= limit {
			break
		}
		if limit > 0 && next > limit/2 {
			next = limit
			break
		}
		if next > math.MaxInt/2 {
			next = want
			break
		}
		next *= 2
	}
	if limit > 0 && next > limit {
		next = limit
	}
	if next < want {
		next = want
	}
	return next
}

func (e *Emitter) ensureCap(want int) {
	if cap(e.particles) >= want {
		return
	}
	capWant := grownParticleCap(cap(e.particles), want, e.maxParticles())
	next := make([]Particle, len(e.particles), capWant)
	copy(next, e.particles)
	e.particles = next
}

func (e *Emitter) flipbookFrames() []sprite.Frame {
	if len(e.Flipbook.Frames) > 0 {
		return e.Flipbook.Frames
	}
	return e.Frames
}

func (e *Emitter) spawnAtWithParams(originX, originY, ivx, ivy float32, params EmitParams) {
	var frame, baseFrame sprite.Frame
	var flipbookStart int
	if e.Flipbook.Active() {
		srcFrames := e.flipbookFrames()
		if e.Flipbook.IsGrid() {
			switch len(srcFrames) {
			case 0:
			case 1:
				baseFrame = srcFrames[0]
			default:
				baseFrame = srcFrames[e.rng.IntN(len(srcFrames))]
			}
			if e.Flipbook.RandomStart {
				if total := e.Flipbook.GridFrames(); total > 1 {
					flipbookStart = e.rng.IntN(total)
				}
			}
			frame = baseFrame
		} else {
			if len(srcFrames) > 0 {
				if e.Flipbook.RandomStart && len(srcFrames) > 1 {
					flipbookStart = e.rng.IntN(len(srcFrames))
				}
				frame = srcFrames[0]
			}
		}
	} else {
		switch len(e.Frames) {
		case 0:
		case 1:
			frame = e.Frames[0]
		default:
			frame = e.Frames[e.rng.IntN(len(e.Frames))]
		}
	}
	baseFrame = frame

	dx, dy, outX, outY, hasOutDir := e.Shape.sampleWithDir(e.rng)
	emScale := e.Scale
	if !(emScale > 0) || isBadFloat(emScale) {
		emScale = 1
	}
	if emScale != 1 {
		dx *= emScale
		dy *= emScale
	}
	hasVelOverride := params.HasVelocity && !isBadFloat(params.VX) && !isBadFloat(params.VY)
	var speed, angle float32
	if !hasVelOverride {
		speed = e.randFloat(e.SpeedMin, e.SpeedMax)
		angle = e.randFloat(e.AngleMin, e.AngleMax)
		if e.AngleMode == AngleModeRadial && hasOutDir {
			angle += float32(math.Atan2(float64(outY), float64(outX)))
		}
	}

	var px, py float32
	var anchorX, anchorY float32
	var hasAnchor bool
	if e.Space == SpaceLocal {
		if params.HasPosition && !isBadFloat(params.X) && !isBadFloat(params.Y) {
			px, py = params.X+dx, params.Y+dy
		} else {
			px, py = dx, dy
		}
		if e.subDepth > 0 {
			anchorX, anchorY = originX, originY
			hasAnchor = true
		}
	} else {
		if e.Rotation != 0 {
			rsin, rcos := math.Sincos(float64(e.Rotation))
			dx, dy = float32(float64(dx)*rcos-float64(dy)*rsin), float32(float64(dx)*rsin+float64(dy)*rcos)
			angle += e.Rotation
		}
		px, py = originX+dx, originY+dy
	}

	var vx, vy float32
	if hasVelOverride {
		vx, vy = params.VX, params.VY
	} else {
		sin, cos := math.Sincos(float64(angle))
		vx = speed * float32(cos)
		vy = speed * float32(sin)
		if ivx != 0 || ivy != 0 {
			if e.Space == SpaceLocal {
				ivx, ivy = e.worldDirToLocal(ivx, ivy)
			}
			vx += ivx
			vy += ivy
		}
	}

	var velAngle float32
	if vx != 0 || vy != 0 {
		velAngle = float32(math.Atan2(float64(vy), float64(vx)))
	}

	var life time.Duration
	if params.Lifetime > 0 {
		life = params.Lifetime
	} else {
		life = e.nextLifetime()
	}

	initRot := e.randFloat(e.InitialRotationMin, e.InitialRotationMax)
	rotSpeed := e.randFloat(e.RotationSpeedMin, e.RotationSpeedMax)
	damping := e.randFloat(e.DampingMin, e.DampingMax)
	radialAccel := e.randFloat(e.RadialAccelMin, e.RadialAccelMax)
	tangentialAccel := e.randFloat(e.TangentialAccelMin, e.TangentialAccelMax)
	orbitVelocity := e.randFloat(e.OrbitVelocityMin, e.OrbitVelocityMax)

	scale := float32(1)
	if params.Size > 0 && !isBadFloat(params.Size) {
		scale = params.Size
	} else if e.ScaleMin > 0 || e.ScaleMax > 0 {
		scale = nextAxisScale3D(e.rng, e.ScaleMin, e.ScaleMax)
	}
	if emScale != 1 {
		scale *= emScale
	}

	var startColor core.Color
	var hasStartColor, overrideColor bool
	if params.Color != 0 {
		startColor = params.Color
		overrideColor = true
	} else if len(e.StartColor) > 0 {
		startColor = e.StartColor.At(e.rng.Float32())
		hasStartColor = true
	}

	var curveFactor float32
	if len(e.SizeCurveMax) > 0 || len(e.AlphaCurveMax) > 0 || len(e.RotationCurveMax) > 0 {
		curveFactor = e.rng.Float32()
	}

	p := Particle{
		Frame:           frame,
		X:               px,
		Y:               py,
		VX:              vx,
		VY:              vy,
		Lifetime:        life,
		baseFrame:       baseFrame,
		flipbookStart:   flipbookStart,
		velAngle:        velAngle,
		initialRotation: initRot,
		rotationSpeed:   rotSpeed,
		damping:         damping,
		radialAccel:     radialAccel,
		tangentialAccel: tangentialAccel,
		orbitVelocity:   orbitVelocity,
		scale:           scale,
		curveFactor:     curveFactor,
		startColor:      startColor,
		hasStartColor:   hasStartColor,
		overrideColor:   overrideColor,
		anchorX:         anchorX,
		anchorY:         anchorY,
		hasAnchor:       hasAnchor,
	}
	e.evalCurves(&p)
	e.particles = append(e.particles, p)

	if e.Trail != nil {
		tr := e.acquireTrail(*e.Trail)
		tr.setAnchor(p.anchorX, p.anchorY, p.hasAnchor)
		tr.AddPoint(p.X, p.Y)
		for len(e.particleTrails) < len(e.particles)-1 {
			e.particleTrails = append(e.particleTrails, nil)
		}
		e.particleTrails = append(e.particleTrails, tr)
	} else if len(e.particleTrails) > 0 {
		e.particleTrails = append(e.particleTrails, nil)
	}

	if len(e.SubEmitters) > 0 && e.subDepth < maxSubEmitterDepth {
		wx, wy := e.particleLocalToWorld(p, p.X, p.Y)
		wvx, wvy := e.localVelToWorld(p.VX, p.VY)
		e.triggerSubEmitters(TriggerOnBirth, wx, wy, wvx, wvy)
	}
}

func (e *Emitter) nextLifetime() time.Duration {
	lo, hi := e.LifetimeMin, e.LifetimeMax
	if lo <= 0 && hi <= 0 {
		return time.Second
	}
	if hi <= lo {
		if lo <= 0 {
			return time.Second
		}
		return lo
	}
	if lo < 1 {
		lo = 1
	}
	return lo + time.Duration(e.rng.Int64N(int64(hi-lo)+1))
}

func (e *Emitter) randFloat(lo, hi float32) float32 {
	if hi <= lo {
		return lo
	}
	return lo + e.rng.Float32()*(hi-lo)
}

func (e *Emitter) evalCurves(p *Particle) {
	var t float32
	if p.Lifetime > 0 {
		t = float32(p.Age) / float32(p.Lifetime)
	}
	t = clamp01(t)

	sz := e.SizeCurve.At(t)
	if len(e.SizeCurveMax) > 0 {
		szMax := e.SizeCurveMax.At(t)
		sz += (szMax - sz) * p.curveFactor
	}
	if p.scale != 1 {
		sz *= p.scale
	}
	p.Size = sz

	alpha := e.AlphaCurve.At(t)
	if len(e.AlphaCurveMax) > 0 {
		alMax := e.AlphaCurveMax.At(t)
		alpha += (alMax - alpha) * p.curveFactor
	}
	color := core.RGB(0xffffff)
	if p.overrideColor {
		color = p.startColor
		alpha *= float32(color&0xff) / 255
	} else {
		if len(e.ColorCurve) > 0 {
			color = e.ColorCurve.At(t)
			if p.hasStartColor {
				color = multiplyColorRGBA(color, p.startColor)
			}
			alpha *= float32(color&0xff) / 255
		} else if p.hasStartColor {
			color = p.startColor
			alpha *= float32(color&0xff) / 255
		}
	}
	if e.ReduceFlashes != nil && e.ReduceFlashes() {
		color = flashcolor.DesaturateRed(color)
		alpha = min(alpha, ReducedFlashAlpha)
	}
	p.Color = color
	p.Alpha = clamp01(alpha)

	var rot float32
	if e.AlignToVelocity {
		if p.VX != 0 || p.VY != 0 {
			p.velAngle = float32(math.Atan2(float64(p.VY), float64(p.VX)))
		}
		rot = p.velAngle + p.initialRotation
	} else {
		rot = p.initialRotation + p.rotationSpeed*float32(p.Age.Seconds())
	}
	if len(e.RotationCurve) > 0 || len(e.RotationCurveMax) > 0 {
		var rLo float32
		if len(e.RotationCurve) > 0 {
			rLo = e.RotationCurve.At(t)
		}
		if len(e.RotationCurveMax) > 0 {
			rHi := e.RotationCurveMax.At(t)
			rot += rLo + (rHi-rLo)*p.curveFactor
		} else {
			rot += rLo
		}
	}
	p.Rotation = rot

	stretch := float32(1)
	if e.VelocityStretch > 0 && !isBadFloat(e.VelocityStretch) {
		vx64, vy64 := float64(p.VX), float64(p.VY)
		speed := float32(math.Sqrt(vx64*vx64 + vy64*vy64))
		stretch = 1 + speed*e.VelocityStretch
		lo, hi := e.StretchMin, e.StretchMax
		if lo > 0 && !isBadFloat(lo) && stretch < lo {
			stretch = lo
		}
		if hi > 0 && !isBadFloat(hi) {
			if lo > 0 && !isBadFloat(lo) && hi < lo {
				hi = lo
			}
			if stretch > hi {
				stretch = hi
			}
		}
	}
	p.Stretch = stretch

	if e.Flipbook.Active() {
		ageSec := float32(p.Age.Seconds())
		if e.Flipbook.IsGrid() {
			total := e.Flipbook.GridFrames()
			idx := e.Flipbook.FrameIndex(ageSec, t, p.flipbookStart, total)
			p.Frame = e.Flipbook.gridCell(p.baseFrame, idx)
		} else if seq := e.flipbookFrames(); len(seq) > 0 {
			idx := e.Flipbook.FrameIndex(ageSec, t, p.flipbookStart, len(seq))
			p.Frame = seq[idx]
		}
	}
}
