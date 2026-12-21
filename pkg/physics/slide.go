package physics

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultMaxSlides is the default maximum number of slide iterations performed by World.MoveAndSlide.
	DefaultMaxSlides = 4
	// DefaultFloorMaxAngle is the default maximum angle in radians between a contact normal and the up direction
	// for a surface to be classified as a floor (45 degrees, matching DefaultMaxSlopeAngle).
	DefaultFloorMaxAngle float32 = DefaultMaxSlopeAngle

	maxMinkVertices        = 2 * MaxPolygonVertices
	slideParEps            = 1e-12
	slideTouchEps          = 1e-9
	slideOneWayEps         = 1e-3
	slideDepenIters        = 4
	slideDepenNudge        = 1e-7
	slideAngleEps          = 1e-5
	slideSupportTol        = 1e-4
	slidePlaneSameCos      = 1.0 - 1e-6
	floorStopHorizEps      = 1e-3
	constSpeedRestProbeEps = 1e-2
)

// PlatformLeaveMode controls how World.MoveAndSlideWith and CharacterBody transfer
// the last platform velocity to Body.VX and Body.VY when leaving a moving platform,
// conveyor, or kinematic rigid body.
type PlatformLeaveMode uint8

const (
	// PlatformLeaveDoNothing leaves Body.VX and Body.VY unchanged when departing a moving platform (default).
	PlatformLeaveDoNothing PlatformLeaveMode = iota
	// PlatformLeaveAddVelocity adds the full last platform velocity to Body.VX and Body.VY once on takeoff.
	PlatformLeaveAddVelocity
	// PlatformLeaveAddUpwardVelocity adds the last platform velocity once on takeoff, clamping any
	// downward component (against Up) to zero so leaving a descending platform does not pull the body downward.
	PlatformLeaveAddUpwardVelocity
)

// MotionMode controls how World.MoveAndSlideWith classifies contact normals into floor, wall and ceiling states.
type MotionMode uint8

const (
	// MotionGrounded classifies contacts against UpDirection and FloorMaxAngle into floor, wall and ceiling
	// states (the zero value, for side-view platformers).
	MotionGrounded MotionMode = iota
	// MotionFloating treats every contact as a wall without floor or ceiling classification (for top-down games).
	MotionFloating
)

// MoveOptions configures World.MoveAndSlideWith (and CharacterBody.MoveOptions, World.TestMotion, and World.MoveAndCollide). The zero value uses MotionGrounded with Up (0, -1), FloorMaxAngle DefaultFloorMaxAngle (45 degrees), MaxSlides DefaultMaxSlides (4), PlatformLeaveDoNothing, and collides against World.Bodies, World.Tiles (solid and one-way), and static non-sensor RigidBody colliders in World.RigidWorld.
type MoveOptions struct {
	// Mode selects MotionGrounded (default) or MotionFloating (top-down, every hit is a wall).
	Mode MotionMode
	// UpX and UpY define the upward direction for floor, wall and ceiling classification in MotionGrounded mode
	// (and the pass-through direction for one-way colliders). When both are 0, defaults to (0, -1) (screen up).
	UpX, UpY float32
	// FloorMaxAngle is the steepest angle in radians between a contact normal and Up that counts as a floor
	// (or between a contact normal and -Up that counts as a ceiling). Values <= 0 default to DefaultFloorMaxAngle (45 degrees).
	FloorMaxAngle float32
	// MaxSlides is the maximum number of slide iterations per call. Values <= 0 default to DefaultMaxSlides (4).
	MaxSlides int
	// Mask optionally restricts which collider kinds are tested. Zero defaults to QueryAll
	// (World.Bodies, matching RigidBody colliders, TileSolid and TileOneWay tiles).
	Mask QueryMask
	// RigidBodies supplies optional extra RigidBody colliders to test in addition to World.RigidWorld.
	// Static non-sensor rigid bodies are always tested; kinematic and dynamic rigid bodies are tested
	// only when CollideKinematicRigid or PushDynamicRigid is set.
	RigidBodies []*RigidBody
	// Exclude skips the listed Body pointers during movement in addition to the moving body itself.
	Exclude []*Body
	// ExcludeRigidBodies skips the listed RigidBody pointers during movement and motion tests.
	ExcludeRigidBodies []*RigidBody
	// FloorSnapLength keeps a grounded body on the floor when a step leaves it: when the body was Grounded before the call, is not moving along Up, and the step ends without a floor contact, the body is swept up to this far against Up from where the step ended and stays there if that sweep lands on a floor, such as walking down a slope or over a small step. Values <= 0, NaN or infinite disable snapping, as does MotionFloating.
	FloorSnapLength float32
	// FloorStopOnSlope prevents a grounded body with zero horizontal motion (perpendicular to Up) from sliding downhill under gravity on a walkable slope (angle <= FloorMaxAngle). Ignored in MotionFloating mode.
	FloorStopOnSlope bool
	// FloorConstantSpeed preserves constant speed along the floor tangent when moving horizontally up or down a walkable slope instead of slowing uphill or accelerating downhill. Ignored in MotionFloating mode.
	FloorConstantSpeed bool
	// FloorBlockOnWall prevents a grounded body walking into a steep wall from sliding upward along the wall face (matching Godot 4 CharacterBody2D floor_block_on_wall). Ignored in MotionFloating mode and while jumping along Up.
	FloorBlockOnWall bool
	// PlatformOnLeave selects how the last floor platform's velocity is transferred to Body.VX and Body.VY once when leaving a moving platform, conveyor, or kinematic rigid body by jumping or walking off.
	PlatformOnLeave PlatformLeaveMode
	// SafeMargin is an optional non-negative clearance (in pixels) kept between the moving body and a blocking collider in World.MoveAndSlideWith, World.TestMotion, and World.MoveAndCollide. Zero leaves no extra margin beyond depenetration recovery; negative or non-finite values are treated as 0 by MoveAndSlideWith and rejected by TestMotion and MoveAndCollide.
	SafeMargin float32
	// RecoveryAsCollision, when true in World.TestMotion and World.MoveAndCollide, reports an initial overlap resolved by depenetration recovery as a collision even when the subsequent sweep encounters no obstacle.
	RecoveryAsCollision bool
	// CollideKinematicRigid enables colliding with and riding kinematic RigidBody colliders (!Static && Kinematic, or non-static infinite-mass rigid bodies) in World.RigidWorld and RigidBodies, inheriting linear and angular tangential velocity (v + omega x r) for PlatformVelocity and PlatformOnLeave. Zero value (false) preserves legacy behavior where non-static rigid bodies are skipped.
	CollideKinematicRigid bool
	// PushDynamicRigid enables colliding with and pushing dynamic RigidBody colliders (!Static && !Kinematic with positive mass) in World.RigidWorld and RigidBodies, applying bounded contact impulses and waking sleeping bodies cleanly. Zero value (false) preserves legacy behavior where non-static rigid bodies are skipped.
	PushDynamicRigid bool
	// MaxPushImpulse caps the contact impulse magnitude applied to a dynamic RigidBody when PushDynamicRigid is true. Values <= 0 or non-finite leave the mass-ratio impulse uncapped.
	MaxPushImpulse float32
	// PushMassRatio sets the character-to-rigid-body mass ratio used to compute bounded push impulses (scale = r / (1 + r)) when PushDynamicRigid is true. Values <= 0 or non-finite default to 1.
	PushMassRatio float32
}

// SlideCollision describes one contact encountered during World.MoveAndSlide or World.MoveAndSlideWith.
type SlideCollision struct {
	// Body is non-nil when the collision was with a Body in World.Bodies.
	Body *Body
	// RigidBody is non-nil when the collision was with a RigidBody collider.
	RigidBody *RigidBody
	// Tile is true when the collision was with a tile in World.Tiles or World.TileLayers at (Col, Row).
	Tile      bool
	Col, Row  int
	TileFlags TileFlags
	// TileSurface holds the contacted tile's surface material and constant surface velocity (when the TileGrid implements TileGridSurface).
	TileSurface TileSurface
	// SurfaceVelocity is the world-space velocity of the contacted surface at Position (from a tile's constant linear/angular surface velocity, a static RigidBody's surface velocity, or a kinematic Body's velocity).
	SurfaceVelocity core.Point
	// NormalX and NormalY form the unit surface normal pointing from the hit collider toward the moving body.
	NormalX, NormalY float32
	// Position is the world-space contact point on the colliding surface.
	Position core.Point
	// Remainder is the remaining displacement vector at the moment of impact before sliding.
	Remainder core.Point
}

// SlideResult summarizes the contacts, displacement and surface state from one World.MoveAndSlide call.
type SlideResult struct {
	// Collisions lists each contact encountered during the slide iterations, in order of impact.
	Collisions []SlideCollision
	// Travel is the net displacement actually moved by the body during the step.
	Travel core.Point
	// OnFloor reports whether a floor surface was contacted (normal within FloorMaxAngle of Up).
	OnFloor bool
	// OnWall reports whether a wall surface was contacted.
	OnWall bool
	// OnCeiling reports whether a ceiling surface was contacted (normal within FloorMaxAngle of -Up).
	OnCeiling bool
	// OnLeftWall reports whether a wall contact had its normal pointing toward the right side of Up.
	OnLeftWall bool
	// OnRightWall reports whether a wall contact had its normal pointing toward the left side of Up.
	OnRightWall bool
	// FloorNormal is the unit normal of the last floor contact, or zero when OnFloor is false.
	FloorNormal core.Point
	// WallNormal is the unit normal of the last wall contact, or zero when OnWall is false.
	WallNormal core.Point
	// CeilingNormal is the unit normal of the last ceiling contact, or zero when OnCeiling is false.
	CeilingNormal core.Point
	// PlatformVelocity is the world-space surface velocity of the floor that carried the body during this step (for example a conveyor tile or moving surface).
	PlatformVelocity core.Point
	// RealVelocity is the body's velocity after the step projected it onto the surfaces it hit, the same value the step writes to Body.VX and Body.VY.
	RealVelocity core.Point
	// LastMotion is the displacement made during this step, floor snapping and platform carrying included; it equals Travel.
	LastMotion core.Point
}

// MoveAndSlide sweeps body's shape by (body.VX*dt, body.VY*dt) against static and kinematic bodies in w.Bodies,
// solid and one-way tiles in w.Tiles, and static RigidBody colliders in w.RigidWorld, filtered by Layer and Mask.
// It slides along each contact normal for up to DefaultMaxSlides iterations, updates body's position, velocity
// and contact flags (Grounded, OnCeiling, OnLeftWall, OnRightWall), and returns the collisions and surface state.
//
// When w is non-nil, the returned SlideResult.Collisions slice reuses scratch storage owned by w and is overwritten
// by the next MoveAndSlide or MoveAndSlideWith call on w; copy it or call MoveAndSlideInto to retain collisions across calls.
func (w *World) MoveAndSlide(body *Body, dt time.Duration) SlideResult {
	return w.MoveAndSlideWith(body, dt, MoveOptions{})
}

// MoveAndSlideInto is like MoveAndSlide but writes its result into res, reusing res.Collisions[:0] so steady-state steps allocate nothing and do not share scratch storage on w. When res is nil, body is moved and its flags updated without recording collisions.
func (w *World) MoveAndSlideInto(body *Body, dt time.Duration, res *SlideResult) {
	w.MoveAndSlideWithInto(body, dt, MoveOptions{}, res)
}

// MoveAndSlideWith is like MoveAndSlide with configurable motion mode, up direction, floor angle,
// slide iteration limit, query mask, extra static rigid bodies and exclusions.
//
// When w is non-nil, the returned SlideResult.Collisions slice reuses scratch storage owned by w and is overwritten
// by the next MoveAndSlide or MoveAndSlideWith call on w; copy it or call MoveAndSlideWithInto to retain collisions across calls.
func (w *World) MoveAndSlideWith(body *Body, dt time.Duration, opts MoveOptions) SlideResult {
	var res SlideResult
	if w != nil {
		clear(w.slideCollisions)
		res.Collisions = w.slideCollisions[:0]
	}
	var grid TileGrid
	if w != nil {
		grid = w.Tiles
	}
	w.moveAndSlideCore(body, dt, opts, grid, &res, true)
	if w != nil {
		w.slideCollisions = res.Collisions
	}
	return res
}

// MoveAndSlideWithInto is like MoveAndSlideWith but writes its result into res, reusing res.Collisions[:0] so steady-state steps allocate nothing and do not share scratch storage on w. When res is nil, body is moved and its flags updated without recording collisions.
func (w *World) MoveAndSlideWithInto(body *Body, dt time.Duration, opts MoveOptions, res *SlideResult) {
	var grid TileGrid
	if w != nil {
		grid = w.Tiles
	}
	w.moveAndSlideCore(body, dt, opts, grid, res, res != nil)
}

func (w *World) moveAndSlideCore(body *Body, dt time.Duration, opts MoveOptions, grid TileGrid, res *SlideResult, recordCollisions bool) {
	var collisions []SlideCollision
	if res != nil {
		clear(res.Collisions)
		collisions = res.Collisions[:0]
		*res = SlideResult{Collisions: collisions}
	}
	if body == nil {
		return
	}
	wasGrounded := body.Grounded
	prevPlatformVX := float64(body.lastPlatformVX)
	prevPlatformVY := float64(body.lastPlatformVY)
	body.Grounded = false
	body.OnCeiling = false
	body.OnLeftWall = false
	body.OnRightWall = false

	if body.Shape.Empty() || dt <= 0 {
		return
	}
	secs := dt.Seconds()
	if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return
	}
	vx := float64(body.VX)
	vy := float64(body.VY)
	if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
		return
	}
	totalDX := float64(vx * secs)
	totalDY := float64(vy * secs)
	if math.IsNaN(totalDX) || math.IsInf(totalDX, 0) || math.IsNaN(totalDY) || math.IsInf(totalDY, 0) {
		return
	}

	if w == nil && len(opts.RigidBodies) == 0 && grid == nil {
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
		translateBodyExact(body, totalDX, totalDY)
		if res != nil {
			res.Travel = core.Point{X: core.Points(totalDX), Y: core.Points(totalDY)}
			res.LastMotion = res.Travel
			res.RealVelocity = core.Point{X: core.Points(vx), Y: core.Points(vy)}
		}
		return
	}

	if body.Shape.Kind == ShapeCompound {
		w.moveAndSlideCompound(body, secs, totalDX, totalDY, vx, vy, wasGrounded, prevPlatformVX, prevPlatformVY, opts, grid, res, recordCollisions)
		return
	}

	baseHull, ok := shapeHull(body.Shape)
	if !ok || !baseHull.hasArea() {
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
		translateBodyExact(body, totalDX, totalDY)
		if res != nil {
			res.Travel = core.Point{X: core.Points(totalDX), Y: core.Points(totalDY)}
			res.LastMotion = res.Travel
			res.RealVelocity = core.Point{X: core.Points(vx), Y: core.Points(vy)}
		}
		return
	}

	cfg := resolveSlideConfig(opts)
	rightX, rightY := -cfg.upY, cfg.upX
	vUp := float64(vx*cfg.upX) + float64(vy*cfg.upY)
	vHoriz := float64(vx*rightX) + float64(vy*rightY)
	jumped := cfg.mode != MotionFloating && vUp > 0

	appliedLeave := false
	if wasGrounded && jumped && opts.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
		lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, opts.PlatformOnLeave, cfg.upX, cfg.upY)
		if lvx != 0 || lvy != 0 {
			vx += lvx
			vy += lvy
			totalDX = float64(vx * secs)
			totalDY = float64(vy * secs)
			vUp = float64(vx*cfg.upX) + float64(vy*cfg.upY)
			vHoriz = float64(vx*rightX) + float64(vy*rightY)
		}
		appliedLeave = true
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
	}

	usedConstSlope := false
	if cfg.floorConstantSpeed && cfg.mode != MotionFloating && wasGrounded && !jumped && vUp <= 0 && math.Abs(vHoriz) > slideTouchEps {
		probeCfg := cfg
		probeCfg.noPush = true
		if fnx, fny, ok := w.checkFloorRest(body, &baseHull, constSpeedRestProbeEps, probeCfg, grid, opts.RigidBodies, opts.Exclude); ok {
			tRightX, tRightY := -fny, fnx
			stepDist := float64(vHoriz * secs)
			totalDX = float64(stepDist * tRightX)
			totalDY = float64(stepDist * tRightY)
			usedConstSlope = true
		}
	}

	var scratch SlideResult
	dst := res
	if dst == nil {
		dst = &scratch
	}
	var carry slideFloorCarry
	offX, offY, outVX, outVY, _, constSpeedActive := w.sweepAndSlideWithCarry(body, &baseHull, totalDX, totalDY, vx, vy, secs, wasGrounded, cfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &carry)
	if snap := float64(opts.FloorSnapLength); snap > 0 && !math.IsInf(snap, 0) && wasGrounded && !dst.OnFloor && cfg.mode != MotionFloating && !jumped && vUp <= 0 {
		// Probe from where the step ended, straight against Up, without sliding along what it hits, and keep the probe's contact only when it is a floor.
		moved := translateHull(&baseHull, offX, offY)
		probeCfg := cfg
		probeCfg.maxSlides = 1
		probeCfg.floorStopOnSlope = false
		probeCfg.floorConstantSpeed = false
		probeCfg.floorBlockOnWall = false
		probeCfg.noPush = true
		before := *dst
		n := len(dst.Collisions)
		var snapCarry slideFloorCarry
		snapX, snapY, _, _, _, _ := w.sweepAndSlideWithCarry(body, &moved, -cfg.upX*snap, -cfg.upY*snap, 0, 0, secs, false, probeCfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &snapCarry)
		if dst.OnFloor {
			offX += snapX
			offY += snapY
			if snapCarry.has {
				depenX, depenY := carry.depenX, carry.depenY
				carry = snapCarry
				carry.remFrac = 1.0
				carry.depenX, carry.depenY = depenX, depenY
			}
		} else {
			clear(dst.Collisions[n:])
			before.Collisions = dst.Collisions[:n]
			*dst = before
		}
	}
	if !dst.OnFloor && (wasGrounded || (cfg.collideKinematicRigid && (carry.depenX != 0 || carry.depenY != 0))) && cfg.mode != MotionFloating && !jumped && vUp <= 0 {
		// Minimal support probe for a standing body with zero downward velocity on a conveyor/moving surface,
		// or to maintain floor contact during constant-speed slope movement and wall blocking (including when a
		// 1-slide FloorSnapLength probe was stopped at t=0 by a steep wall).
		moved := translateHull(&baseHull, offX, offY)
		probeCfg := cfg
		probeCfg.maxSlides = 1
		probeCfg.floorStopOnSlope = false
		probeCfg.floorConstantSpeed = false
		probeCfg.floorBlockOnWall = false
		probeCfg.noPush = true
		probeDist := slideSupportTol
		if usedConstSlope {
			probeDist = constSpeedRestProbeEps
		} else if cfg.floorBlockOnWall {
			probeDist = 1e-3
		}
		if cfg.floorBlockOnWall {
			probeCfg.maxSlides = 2
		}
		before := *dst
		n := len(dst.Collisions)
		var probeCarry slideFloorCarry
		probeX, probeY, _, _, _, _ := w.sweepAndSlideWithCarry(body, &moved, -cfg.upX*probeDist, -cfg.upY*probeDist, 0, 0, secs, false, probeCfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &probeCarry)
		keepProbe := dst.OnFloor && ((probeCarry.has && (probeCarry.vx != 0 || probeCarry.vy != 0)) ||
			usedConstSlope || cfg.floorStopOnSlope || cfg.floorBlockOnWall ||
			(cfg.collideKinematicRigid && (carry.depenX != 0 || carry.depenY != 0)))
		if keepProbe {
			if usedConstSlope && !before.OnWall {
				offX += probeX
				offY += probeY
			}
			if probeCarry.has {
				depenX, depenY := carry.depenX, carry.depenY
				carry = probeCarry
				carry.remFrac = 1.0
				carry.depenX, carry.depenY = depenX, depenY
			}
		} else {
			clear(dst.Collisions[n:])
			before.Collisions = dst.Collisions[:n]
			*dst = before
		}
	}

	if dst.OnFloor && constSpeedActive && cfg.floorConstantSpeed && cfg.mode != MotionFloating && !jumped && vUp <= 0 && math.Abs(vHoriz) > slideTouchEps {
		outVX = float64(vHoriz * rightX)
		outVY = float64(vHoriz * rightY)
	}

	if dst.OnFloor && carry.has && (carry.vx != 0 || carry.vy != 0) && !math.IsNaN(carry.vx) && !math.IsInf(carry.vx, 0) && !math.IsNaN(carry.vy) && !math.IsInf(carry.vy, 0) {
		dst.PlatformVelocity = core.Point{X: core.Points(carry.vx), Y: core.Points(carry.vy)}
		carryDX, carryDY := resolvePlatformCarryDelta(carry, secs, dst.FloorNormal)
		if (carryDX != 0 || carryDY != 0) && !math.IsNaN(carryDX) && !math.IsInf(carryDX, 0) && !math.IsNaN(carryDY) && !math.IsInf(carryDY, 0) {
			moved := translateHull(&baseHull, offX, offY)
			carryCfg := cfg
			carryCfg.floorStopOnSlope = false
			carryCfg.floorConstantSpeed = false
			carryCfg.floorBlockOnWall = false
			carryCfg.noPush = true
			var carryRes SlideResult
			cOffX, cOffY, _, _, _, _ := w.sweepAndSlideWithCarry(body, &moved, carryDX, carryDY, 0, 0, secs, false, carryCfg, grid, opts.RigidBodies, opts.Exclude, &carryRes, false, nil)
			offX += cOffX
			offY += cOffY
			if carryRes.OnWall {
				dst.OnWall = true
				dst.WallNormal = carryRes.WallNormal
			}
			if carryRes.OnLeftWall {
				dst.OnLeftWall = true
			}
			if carryRes.OnRightWall {
				dst.OnRightWall = true
			}
			if carryRes.OnCeiling {
				dst.OnCeiling = true
				dst.CeilingNormal = carryRes.CeilingNormal
			}
		}
	}

	if dst.OnFloor {
		body.lastPlatformVX = float32(dst.PlatformVelocity.X)
		body.lastPlatformVY = float32(dst.PlatformVelocity.Y)
	} else {
		if !appliedLeave && wasGrounded && cfg.mode != MotionFloating && opts.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
			lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, opts.PlatformOnLeave, cfg.upX, cfg.upY)
			outVX += lvx
			outVY += lvy
		}
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
	}

	translateBodyExact(body, offX, offY)
	body.VX = float32(outVX)
	body.VY = float32(outVY)
	body.Grounded = dst.OnFloor
	body.OnCeiling = dst.OnCeiling
	body.OnLeftWall = dst.OnLeftWall
	body.OnRightWall = dst.OnRightWall
	if res != nil {
		res.Travel = core.Point{X: core.Points(offX), Y: core.Points(offY)}
		res.LastMotion = res.Travel
		res.RealVelocity = core.Point{X: core.Points(outVX), Y: core.Points(outVY)}
		res.PlatformVelocity = dst.PlatformVelocity
	}
}

func platformLeaveVel(pvx, pvy float64, mode PlatformLeaveMode, upX, upY float64) (float64, float64) {
	if math.IsNaN(pvx) || math.IsInf(pvx, 0) || math.IsNaN(pvy) || math.IsInf(pvy, 0) {
		return 0, 0
	}
	switch mode {
	case PlatformLeaveAddVelocity:
		return pvx, pvy
	case PlatformLeaveAddUpwardVelocity:
		if d := float64(pvx*upX) + float64(pvy*upY); d < 0 {
			pvx -= float64(d * upX)
			pvy -= float64(d * upY)
		}
		return pvx, pvy
	default:
		return 0, 0
	}
}

func resolvePlatformCarryDelta(carry slideFloorCarry, secs float64, floorNormal core.Point) (float64, float64) {
	carryDX := float64(float64(carry.vx*secs) * carry.remFrac)
	carryDY := float64(float64(carry.vy*secs) * carry.remFrac)
	if carry.rigid != nil && !carry.rigid.Static {
		fnX, fnY := float64(floorNormal.X), float64(floorNormal.Y)
		moveN := float64(carryDX*fnX) + float64(carryDY*fnY)
		depenN := float64(carry.depenX*fnX) + float64(carry.depenY*fnY)
		if moveN > 0 && depenN > 0 {
			alreadyN := min(moveN, depenN)
			carryDX -= float64(alreadyN * fnX)
			carryDY -= float64(alreadyN * fnY)
		}
	}
	return carryDX, carryDY
}

type slideConfig struct {
	mode                  MotionMode
	upX, upY              float64
	cosFloor              float64
	maxSlides             int
	mask                  QueryMask
	oneWayPad             float64
	safeMargin            float64
	floorStopOnSlope      bool
	floorConstantSpeed    bool
	floorBlockOnWall      bool
	collideKinematicRigid bool
	pushDynamicRigid      bool
	maxPushImpulse        float64
	pushMassRatio         float64
	excludeRigid          []*RigidBody
	noPush                bool
}

func resolveSlideConfig(opts MoveOptions) slideConfig {
	upX, upY := float64(opts.UpX), float64(opts.UpY)
	if math.IsNaN(upX) || math.IsInf(upX, 0) || math.IsNaN(upY) || math.IsInf(upY, 0) {
		upX, upY = 0, -1
	} else if l := detmath.Hypot(upX, upY); l > 0 {
		upX /= l
		upY /= l
	} else {
		upX, upY = 0, -1
	}

	floorAngle := float64(opts.FloorMaxAngle)
	if math.IsNaN(floorAngle) || math.IsInf(floorAngle, 0) || floorAngle <= 0 {
		floorAngle = float64(DefaultFloorMaxAngle)
	}
	if floorAngle > math.Pi*0.5 {
		floorAngle = math.Pi * 0.5
	}
	cosFloor := detmath.Cos(min(math.Pi*0.5, floorAngle+slideAngleEps))

	maxSlides := opts.MaxSlides
	if maxSlides <= 0 {
		maxSlides = DefaultMaxSlides
	}
	mask := opts.Mask
	if mask == 0 {
		mask = QueryAll
	}
	safeMargin := float64(opts.SafeMargin)
	if math.IsNaN(safeMargin) || math.IsInf(safeMargin, 0) || safeMargin < 0 {
		safeMargin = 0
	}
	maxPushImpulse := float64(opts.MaxPushImpulse)
	if math.IsNaN(maxPushImpulse) || math.IsInf(maxPushImpulse, 0) || maxPushImpulse < 0 {
		maxPushImpulse = 0
	}
	pushMassRatio := float64(opts.PushMassRatio)
	if math.IsNaN(pushMassRatio) || math.IsInf(pushMassRatio, 0) || pushMassRatio <= 0 {
		pushMassRatio = 1.0
	}
	return slideConfig{
		mode:                  opts.Mode,
		upX:                   upX,
		upY:                   upY,
		cosFloor:              cosFloor,
		maxSlides:             maxSlides,
		mask:                  mask,
		oneWayPad:             safeMargin,
		safeMargin:            safeMargin,
		floorStopOnSlope:      opts.FloorStopOnSlope,
		floorConstantSpeed:    opts.FloorConstantSpeed,
		floorBlockOnWall:      opts.FloorBlockOnWall,
		collideKinematicRigid: opts.CollideKinematicRigid,
		pushDynamicRigid:      opts.PushDynamicRigid,
		maxPushImpulse:        maxPushImpulse,
		pushMassRatio:         pushMassRatio,
		excludeRigid:          opts.ExcludeRigidBodies,
	}
}

func (cfg *slideConfig) classify(res *SlideResult, nx, ny float64) {
	if cfg.mode == MotionFloating {
		res.OnWall = true
		res.WallNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
		if nx > 1e-4 {
			res.OnLeftWall = true
		} else if nx < -1e-4 {
			res.OnRightWall = true
		}
		return
	}
	upDot := float64(nx*cfg.upX) + float64(ny*cfg.upY)
	if upDot >= cfg.cosFloor {
		res.OnFloor = true
		res.FloorNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
		return
	}
	if -upDot >= cfg.cosFloor {
		res.OnCeiling = true
		res.CeilingNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
		return
	}
	res.OnWall = true
	res.WallNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
	// Right vector perpendicular to up: for standard up=(0,-1), right=(1,0).
	rightX := -cfg.upY
	rightY := cfg.upX
	sideDot := float64(nx*rightX) + float64(ny*rightY)
	if sideDot > 1e-4 {
		res.OnLeftWall = true
	} else if sideDot < -1e-4 {
		res.OnRightWall = true
	}
}

func translateBodyExact(b *Body, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	switch b.Shape.Kind {
	case ShapeBox:
		b.Shape.Box.X = float32(float64(b.Shape.Box.X) + dx)
		b.Shape.Box.Y = float32(float64(b.Shape.Box.Y) + dy)
	case ShapeCircle:
		b.Shape.Circle.X = float32(float64(b.Shape.Circle.X) + dx)
		b.Shape.Circle.Y = float32(float64(b.Shape.Circle.Y) + dy)
	case ShapeCompound:
		if b.Shape.Compound == nil {
			return
		}
		out := &Compound{Children: make([]CompoundChild, len(b.Shape.Compound.Children))}
		for i, ch := range b.Shape.Compound.Children {
			ch.Shape = cloneShape(ch.Shape)
			ch.OffsetX = float32(float64(ch.OffsetX) + dx)
			ch.OffsetY = float32(float64(ch.OffsetY) + dy)
			out.Children[i] = ch
		}
		b.Shape.Compound = out
	default:
		b.Shape = b.Shape.Translated(float32(dx), float32(dy))
	}
}

type compoundSlideChild struct {
	h     hull
	layer LayerMask
	mask  LayerMask
}

func (w *World) moveAndSlideCompound(
	body *Body,
	secs, totalDX, totalDY, vx, vy float64,
	wasGrounded bool,
	prevPlatformVX, prevPlatformVY float64,
	opts MoveOptions,
	grid TileGrid,
	res *SlideResult,
	recordCollisions bool,
) {
	if body.Shape.Compound == nil || len(body.Shape.Compound.Children) == 0 {
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
		translateBodyExact(body, totalDX, totalDY)
		if res != nil {
			res.Travel = core.Point{X: core.Points(totalDX), Y: core.Points(totalDY)}
			res.LastMotion = res.Travel
			res.RealVelocity = core.Point{X: core.Points(vx), Y: core.Points(vy)}
		}
		return
	}
	children := make([]compoundSlideChild, 0, len(body.Shape.Compound.Children))
	for i := range body.Shape.Compound.Children {
		ch := body.Shape.Compound.Children[i]
		if ch.Sensor || ch.Shape.Empty() || ch.Shape.Kind == ShapeChain {
			continue
		}
		if h, ok := childHullAt(ch, 0, 0, 0); ok && h.hasArea() {
			children = append(children, compoundSlideChild{
				h:     h,
				layer: childEffectiveLayer(ch.Layer, body.Layer),
				mask:  childEffectiveMask(ch.Mask, body.Mask),
			})
		}
	}
	if len(children) == 0 {
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
		translateBodyExact(body, totalDX, totalDY)
		if res != nil {
			res.Travel = core.Point{X: core.Points(totalDX), Y: core.Points(totalDY)}
			res.LastMotion = res.Travel
			res.RealVelocity = core.Point{X: core.Points(vx), Y: core.Points(vy)}
		}
		return
	}

	cfg := resolveSlideConfig(opts)
	rightX, rightY := -cfg.upY, cfg.upX
	vUp := float64(vx*cfg.upX) + float64(vy*cfg.upY)
	vHoriz := float64(vx*rightX) + float64(vy*rightY)
	jumped := cfg.mode != MotionFloating && vUp > 0

	appliedLeave := false
	if wasGrounded && jumped && opts.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
		lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, opts.PlatformOnLeave, cfg.upX, cfg.upY)
		if lvx != 0 || lvy != 0 {
			vx += lvx
			vy += lvy
			totalDX = float64(vx * secs)
			totalDY = float64(vy * secs)
			vUp = float64(vx*cfg.upX) + float64(vy*cfg.upY)
			vHoriz = float64(vx*rightX) + float64(vy*rightY)
		}
		appliedLeave = true
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
	}

	usedConstSlope := false
	if cfg.floorConstantSpeed && cfg.mode != MotionFloating && wasGrounded && !jumped && vUp <= 0 && math.Abs(vHoriz) > slideTouchEps {
		probeCfg := cfg
		probeCfg.noPush = true
		if fnx, fny, ok := w.checkFloorRestCompound(body, children, constSpeedRestProbeEps, probeCfg, grid, opts.RigidBodies, opts.Exclude); ok {
			tRightX, tRightY := -fny, fnx
			stepDist := float64(vHoriz * secs)
			totalDX = float64(stepDist * tRightX)
			totalDY = float64(stepDist * tRightY)
			usedConstSlope = true
		}
	}

	var scratch SlideResult
	dst := res
	if dst == nil {
		dst = &scratch
	}
	var carry slideFloorCarry
	offX, offY, outVX, outVY, _, constSpeedActive := w.sweepAndSlideCompoundWithCarry(body, children, totalDX, totalDY, vx, vy, secs, wasGrounded, cfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &carry)
	if snap := float64(opts.FloorSnapLength); snap > 0 && !math.IsInf(snap, 0) && wasGrounded && !dst.OnFloor && cfg.mode != MotionFloating && !jumped && vUp <= 0 {
		moved := make([]compoundSlideChild, len(children))
		for i := range children {
			moved[i] = children[i]
			moved[i].h = translateHull(&children[i].h, offX, offY)
		}
		probeCfg := cfg
		probeCfg.maxSlides = 1
		probeCfg.floorStopOnSlope = false
		probeCfg.floorConstantSpeed = false
		probeCfg.floorBlockOnWall = false
		probeCfg.noPush = true
		before := *dst
		n := len(dst.Collisions)
		var snapCarry slideFloorCarry
		snapX, snapY, _, _, _, _ := w.sweepAndSlideCompoundWithCarry(body, moved, -cfg.upX*snap, -cfg.upY*snap, 0, 0, secs, false, probeCfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &snapCarry)
		if dst.OnFloor {
			offX += snapX
			offY += snapY
			if snapCarry.has {
				depenX, depenY := carry.depenX, carry.depenY
				carry = snapCarry
				carry.remFrac = 1.0
				carry.depenX, carry.depenY = depenX, depenY
			}
		} else {
			clear(dst.Collisions[n:])
			before.Collisions = dst.Collisions[:n]
			*dst = before
		}
	}
	if !dst.OnFloor && (wasGrounded || (cfg.collideKinematicRigid && (carry.depenX != 0 || carry.depenY != 0))) && cfg.mode != MotionFloating && !jumped && vUp <= 0 {
		moved := make([]compoundSlideChild, len(children))
		for i := range children {
			moved[i] = children[i]
			moved[i].h = translateHull(&children[i].h, offX, offY)
		}
		probeCfg := cfg
		probeCfg.maxSlides = 1
		probeCfg.floorStopOnSlope = false
		probeCfg.floorConstantSpeed = false
		probeCfg.floorBlockOnWall = false
		probeCfg.noPush = true
		probeDist := slideSupportTol
		if usedConstSlope {
			probeDist = constSpeedRestProbeEps
		} else if cfg.floorBlockOnWall {
			probeDist = 1e-3
		}
		if cfg.floorBlockOnWall {
			probeCfg.maxSlides = 2
		}
		before := *dst
		n := len(dst.Collisions)
		var probeCarry slideFloorCarry
		probeX, probeY, _, _, _, _ := w.sweepAndSlideCompoundWithCarry(body, moved, -cfg.upX*probeDist, -cfg.upY*probeDist, 0, 0, secs, false, probeCfg, grid, opts.RigidBodies, opts.Exclude, dst, recordCollisions, &probeCarry)
		keepProbe := dst.OnFloor && ((probeCarry.has && (probeCarry.vx != 0 || probeCarry.vy != 0)) ||
			usedConstSlope || cfg.floorStopOnSlope || cfg.floorBlockOnWall ||
			(cfg.collideKinematicRigid && (carry.depenX != 0 || carry.depenY != 0)))
		if keepProbe {
			if usedConstSlope && !before.OnWall {
				offX += probeX
				offY += probeY
			}
			if probeCarry.has {
				depenX, depenY := carry.depenX, carry.depenY
				carry = probeCarry
				carry.remFrac = 1.0
				carry.depenX, carry.depenY = depenX, depenY
			}
		} else {
			clear(dst.Collisions[n:])
			before.Collisions = dst.Collisions[:n]
			*dst = before
		}
	}

	if dst.OnFloor && constSpeedActive && cfg.floorConstantSpeed && cfg.mode != MotionFloating && !jumped && vUp <= 0 && math.Abs(vHoriz) > slideTouchEps {
		outVX = float64(vHoriz * rightX)
		outVY = float64(vHoriz * rightY)
	}

	if dst.OnFloor && carry.has && (carry.vx != 0 || carry.vy != 0) && !math.IsNaN(carry.vx) && !math.IsInf(carry.vx, 0) && !math.IsNaN(carry.vy) && !math.IsInf(carry.vy, 0) {
		dst.PlatformVelocity = core.Point{X: core.Points(carry.vx), Y: core.Points(carry.vy)}
		carryDX, carryDY := resolvePlatformCarryDelta(carry, secs, dst.FloorNormal)
		if (carryDX != 0 || carryDY != 0) && !math.IsNaN(carryDX) && !math.IsInf(carryDX, 0) && !math.IsNaN(carryDY) && !math.IsInf(carryDY, 0) {
			moved := make([]compoundSlideChild, len(children))
			for i := range children {
				moved[i] = children[i]
				moved[i].h = translateHull(&children[i].h, offX, offY)
			}
			carryCfg := cfg
			carryCfg.floorStopOnSlope = false
			carryCfg.floorConstantSpeed = false
			carryCfg.floorBlockOnWall = false
			carryCfg.noPush = true
			var carryRes SlideResult
			cOffX, cOffY, _, _, _, _ := w.sweepAndSlideCompoundWithCarry(body, moved, carryDX, carryDY, 0, 0, secs, false, carryCfg, grid, opts.RigidBodies, opts.Exclude, &carryRes, false, nil)
			offX += cOffX
			offY += cOffY
			if carryRes.OnWall {
				dst.OnWall = true
				dst.WallNormal = carryRes.WallNormal
			}
			if carryRes.OnLeftWall {
				dst.OnLeftWall = true
			}
			if carryRes.OnRightWall {
				dst.OnRightWall = true
			}
			if carryRes.OnCeiling {
				dst.OnCeiling = true
				dst.CeilingNormal = carryRes.CeilingNormal
			}
		}
	}

	if dst.OnFloor {
		body.lastPlatformVX = float32(dst.PlatformVelocity.X)
		body.lastPlatformVY = float32(dst.PlatformVelocity.Y)
	} else {
		if !appliedLeave && wasGrounded && cfg.mode != MotionFloating && opts.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
			lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, opts.PlatformOnLeave, cfg.upX, cfg.upY)
			outVX += lvx
			outVY += lvy
		}
		body.lastPlatformVX = 0
		body.lastPlatformVY = 0
	}

	translateBodyExact(body, offX, offY)
	body.VX = float32(outVX)
	body.VY = float32(outVY)
	body.Grounded = dst.OnFloor
	body.OnCeiling = dst.OnCeiling
	body.OnLeftWall = dst.OnLeftWall
	body.OnRightWall = dst.OnRightWall
	if res != nil {
		res.Travel = core.Point{X: core.Points(offX), Y: core.Points(offY)}
		res.LastMotion = res.Travel
		res.RealVelocity = core.Point{X: core.Points(outVX), Y: core.Points(outVY)}
		res.PlatformVelocity = dst.PlatformVelocity
	}
}

func (w *World) sweepAndSlideCompoundWithCarry(
	body *Body,
	baseChildren []compoundSlideChild,
	totalDX, totalDY float64,
	vx, vy float64,
	secs float64,
	wasGrounded bool,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
	res *SlideResult,
	recordCollisions bool,
	carry *slideFloorCarry,
) (offX, offY, outVX, outVY float64, hitAny bool, constSpeedActive bool) {
	outVX, outVY = vx, vy
	rightX, rightY := -cfg.upY, cfg.upX
	initVUp := float64(vx*cfg.upX) + float64(vy*cfg.upY)
	initVHoriz := float64(vx*rightX) + float64(vy*rightY)
	constSpeedActive = cfg.floorConstantSpeed && cfg.mode != MotionFloating && initVUp <= 0 && math.Abs(initVHoriz) > slideTouchEps

	var depenX, depenY float64
	for range slideDepenIters {
		var best overlapRes
		found := false
		for i := range baseChildren {
			cur := translateHull(&baseChildren[i].h, offX, offY)
			if c, ok := w.deepestSolidOverlap(body, baseChildren[i].layer, baseChildren[i].mask, &cur, cfg, grid, extraRigid, exclude); ok && c.depth > best.depth {
				best, found = c, true
			}
		}
		if !found || best.depth <= 0 {
			break
		}
		push := best.depth
		if best.nx != 0 && best.ny != 0 {
			push += slideDepenNudge
		}
		dx := float64(best.nx * push)
		dy := float64(best.ny * push)
		offX += dx
		offY += dy
		depenX += dx
		depenY += dy
	}
	if carry != nil {
		carry.depenX = depenX
		carry.depenY = depenY
	}

	remX, remY := totalDX, totalDY
	remTimeFrac := 1.0
	var pushed pushedRigidTracker
	var planesBuf [8]vec2
	planes := planesBuf[:0]
	if cfg.maxSlides > len(planesBuf) {
		planes = make([]vec2, 0, cfg.maxSlides)
	}

	for range cfg.maxSlides {
		remLen := detmath.Hypot(remX, remY)
		if remLen <= slideTouchEps {
			break
		}
		var hit sweepHit
		for i := range baseChildren {
			cur := translateHull(&baseChildren[i].h, offX, offY)
			if cfg.safeMargin > 0 {
				cur.r += cfg.safeMargin
			}
			cand := w.sweepAll(body, baseChildren[i].layer, baseChildren[i].mask, &cur, remX, remY, cfg, grid, extraRigid, exclude)
			if cand.hit && (!hit.hit || cand.t < hit.t) {
				hit = cand
			}
		}
		if !hit.hit {
			offX += remX
			offY += remY
			break
		}
		hitAny = true

		if hit.t > 0 {
			offX += float64(remX * hit.t)
			offY += float64(remY * hit.t)
		}
		if hit.pushDepth > 0 {
			offX += float64(hit.nx * hit.pushDepth)
			offY += float64(hit.ny * hit.pushDepth)
		}

		leftFrac := 1.0 - hit.t
		remX = float64(remX * leftFrac)
		remY = float64(remY * leftFrac)
		remTimeFrac = float64(remTimeFrac * leftFrac)

		if recordCollisions {
			res.Collisions = append(res.Collisions, SlideCollision{
				Body:            hit.body,
				RigidBody:       hit.rigid,
				Tile:            hit.tile,
				Col:             hit.col,
				Row:             hit.row,
				TileFlags:       hit.tileFlags,
				TileSurface:     hit.tileSurface,
				SurfaceVelocity: core.Point{X: core.Points(hit.surfVX), Y: core.Points(hit.surfVY)},
				NormalX:         float32(hit.nx),
				NormalY:         float32(hit.ny),
				Position:        core.Point{X: core.Points(hit.posX), Y: core.Points(hit.posY)},
				Remainder:       core.Point{X: core.Points(remX), Y: core.Points(remY)},
			})
		}
		cfg.classify(res, hit.nx, hit.ny)
		upDot := float64(hit.nx*cfg.upX) + float64(hit.ny*cfg.upY)
		isFloor := cfg.mode != MotionFloating && upDot >= cfg.cosFloor
		isCeiling := cfg.mode != MotionFloating && -upDot >= cfg.cosFloor
		isWall := !isFloor && !isCeiling

		if carry != nil && isFloor {
			carry.has = true
			carry.vx = hit.surfVX
			carry.vy = hit.surfVY
			carry.remFrac = remTimeFrac
			carry.rigid = hit.rigid
		}

		if cfg.pushDynamicRigid && !cfg.noPush && hit.rigid != nil && !hit.rigid.Static && !hit.rigid.Kinematic {
			applyDynamicRigidPush(hit.rigid, outVX, outVY, hit.nx, hit.ny, hit.posX, hit.posY, cfg, &pushed)
		}

		if !isFloor {
			if constSpeedActive && initVUp <= 0 && secs > 0 {
				remT := float64(secs * remTimeFrac)
				remX = float64(outVX * remT)
				remY = float64(outVY * remT)
			}
			constSpeedActive = false
		}

		if cfg.floorStopOnSlope && isFloor {
			remHoriz := float64(remX*rightX) + float64(remY*rightY)
			remUp := float64(remX*cfg.upX) + float64(remY*cfg.upY)
			curVHoriz := float64(outVX*rightX) + float64(outVY*rightY)
			if remUp <= 0 && math.Abs(curVHoriz) <= floorStopHorizEps && math.Abs(remHoriz) <= float64(floorStopHorizEps*secs)+1e-6 {
				remX, remY = 0, 0
				outVX, outVY = 0, 0
				break
			}
		}

		if constSpeedActive && isFloor {
			tRightX, tRightY := -hit.ny, hit.nx
			remDist := float64(float64(initVHoriz*secs) * remTimeFrac)
			remX = float64(remDist * tRightX)
			remY = float64(remDist * tRightY)
		} else {
			dot := float64(remX*hit.nx) + float64(remY*hit.ny)
			if dot < 0 {
				remX -= float64(dot * hit.nx)
				remY -= float64(dot * hit.ny)
			}
		}
		vdot := float64(outVX*hit.nx) + float64(outVY*hit.ny)
		if vdot < 0 {
			outVX -= float64(vdot * hit.nx)
			outVY -= float64(vdot * hit.ny)
		}

		if cfg.floorBlockOnWall && cfg.mode != MotionFloating && isWall && (wasGrounded || res.OnFloor) && initVUp <= 0 {
			if float64(remX*cfg.upX)+float64(remY*cfg.upY) > 0 {
				remX, remY = 0, 0
			}
			if float64(outVX*cfg.upX)+float64(outVY*cfg.upY) > 0 {
				outVX, outVY = 0, 0
			}
		}

		remAfterLen := detmath.Hypot(remX, remY)
		vAfterLen := detmath.Hypot(outVX, outVY)
		for _, prev := range planes {
			if float64(prev.x*hit.nx)+float64(prev.y*hit.ny) >= slidePlaneSameCos {
				continue
			}
			if remAfterLen > 0 && float64(remX*prev.x)+float64(remY*prev.y) < -1e-9*remAfterLen {
				remX, remY = 0, 0
				remAfterLen = 0
			}
			if vAfterLen > 0 && float64(outVX*prev.x)+float64(outVY*prev.y) < -1e-9*vAfterLen {
				outVX, outVY = 0, 0
				vAfterLen = 0
			}
		}
		planes = append(planes, vec2{hit.nx, hit.ny})
		if remAfterLen <= slideTouchEps {
			break
		}
	}

	return offX, offY, outVX, outVY, hitAny, constSpeedActive
}

func translateHull(h *hull, dx, dy float64) hull {
	out := *h
	if dx == 0 && dy == 0 {
		return out
	}
	for i := range out.count {
		out.v[i] = vec2{out.v[i].x + dx, out.v[i].y + dy}
	}
	return out
}

func bodyExcluded(target *Body, exclude []*Body) bool {
	for _, e := range exclude {
		if e == target {
			return true
		}
	}
	return false
}

// worldHasBodyColliders reports whether w has any static/kinematic bodies or matching rigid bodies
// other than self and exclude.
func (w *World) worldHasBodyColliders(self *Body, exclude []*Body) bool {
	return w.worldHasBodyCollidersWith(self, exclude, MoveOptions{})
}

func (w *World) worldHasBodyCollidersWith(self *Body, exclude []*Body, opts MoveOptions) bool {
	cfg := resolveSlideConfig(opts)
	for _, rb := range opts.RigidBodies {
		if slideAllowsRigidBody(rb, cfg) {
			return true
		}
	}
	if w == nil {
		return false
	}
	for _, other := range w.Bodies {
		if other != nil && other != self && !other.Shape.Empty() && !bodyExcluded(other, exclude) {
			return true
		}
	}
	if w.RigidWorld != nil {
		for _, rb := range w.RigidWorld.Bodies {
			if slideAllowsRigidBody(rb, cfg) {
				return true
			}
		}
	}
	return false
}

func rigidBodyExcluded(rb *RigidBody, exclude []*RigidBody) bool {
	for _, ex := range exclude {
		if ex == rb {
			return true
		}
	}
	return false
}

func isKinematicRigidBody(rb *RigidBody) bool {
	if rb == nil || rb.Static {
		return false
	}
	if rb.Kinematic {
		return true
	}
	if rb.InvMass == 0 && rb.Mass <= 0 {
		if rb.Shape.Kind == ShapeCompound && rb.Shape.Compound != nil && compoundHasExplicitWeight(rb.Shape.Compound.Children) {
			return false
		}
		return true
	}
	return false
}

func isDynamicRigidBody(rb *RigidBody) bool {
	if rb == nil || rb.Static || rb.Kinematic {
		return false
	}
	if rb.InvMass > 0 || rb.Mass > 0 {
		return true
	}
	return rb.Shape.Kind == ShapeCompound && rb.Shape.Compound != nil && compoundHasExplicitWeight(rb.Shape.Compound.Children)
}

func slideAllowsRigidBody(rb *RigidBody, cfg slideConfig) bool {
	if rb == nil || rb.Sensor || rb.Shape.Empty() || rigidBodyExcluded(rb, cfg.excludeRigid) {
		return false
	}
	if !isFinite32(rb.X) || !isFinite32(rb.Y) || !isFinite32(rb.Angle) {
		return false
	}
	if rb.Static {
		return true
	}
	if cfg.collideKinematicRigid && isKinematicRigidBody(rb) {
		return true
	}
	if cfg.pushDynamicRigid && isDynamicRigidBody(rb) {
		return true
	}
	return false
}

type slideFloorCarry struct {
	has            bool
	vx, vy         float64
	remFrac        float64
	rigid          *RigidBody
	depenX, depenY float64
}

type sweepHit struct {
	hit            bool
	t              float64
	nx, ny         float64
	posX, posY     float64
	pushDepth      float64
	body           *Body
	rigid          *RigidBody
	tile           bool
	col, row       int
	tileFlags      TileFlags
	tileSurface    TileSurface
	surfVX, surfVY float64
}

func (w *World) sweepAndSlide(
	body *Body,
	baseHull *hull,
	totalDX, totalDY float64,
	vx, vy float64,
	secs float64,
	wasGrounded bool,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
	res *SlideResult,
	recordCollisions bool,
) (offX, offY, outVX, outVY float64, hitAny bool) {
	offX, offY, outVX, outVY, hitAny, _ = w.sweepAndSlideWithCarry(body, baseHull, totalDX, totalDY, vx, vy, secs, wasGrounded, cfg, grid, extraRigid, exclude, res, recordCollisions, nil)
	return offX, offY, outVX, outVY, hitAny
}

func (w *World) sweepAndSlideWithCarry(
	body *Body,
	baseHull *hull,
	totalDX, totalDY float64,
	vx, vy float64,
	secs float64,
	wasGrounded bool,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
	res *SlideResult,
	recordCollisions bool,
	carry *slideFloorCarry,
) (offX, offY, outVX, outVY float64, hitAny bool, constSpeedActive bool) {
	outVX, outVY = vx, vy
	rightX, rightY := -cfg.upY, cfg.upX
	initVUp := float64(vx*cfg.upX) + float64(vy*cfg.upY)
	initVHoriz := float64(vx*rightX) + float64(vy*rightY)
	constSpeedActive = cfg.floorConstantSpeed && cfg.mode != MotionFloating && initVUp <= 0 && math.Abs(initVHoriz) > slideTouchEps

	// 1. Pre-sweep depenetration against solid (non-one-way) colliders so float32 rounding
	// from a previous step or an encroaching collider does not leave the mover stuck inside.
	var depenX, depenY float64
	for range slideDepenIters {
		cur := translateHull(baseHull, offX, offY)
		c, found := w.deepestSolidOverlap(body, body.Layer, body.Mask, &cur, cfg, grid, extraRigid, exclude)
		if !found || c.depth <= 0 {
			break
		}
		push := c.depth
		// Add a tiny float64 margin for non-axis-aligned normals so the sweep starts cleanly on the outside.
		if c.nx != 0 && c.ny != 0 {
			push += slideDepenNudge
		}
		dx := float64(c.nx * push)
		dy := float64(c.ny * push)
		offX += dx
		offY += dy
		depenX += dx
		depenY += dy
	}
	if carry != nil {
		carry.depenX = depenX
		carry.depenY = depenY
	}

	remX, remY := totalDX, totalDY
	remTimeFrac := 1.0
	var pushed pushedRigidTracker
	var planesBuf [8]vec2
	planes := planesBuf[:0]
	if cfg.maxSlides > len(planesBuf) {
		planes = make([]vec2, 0, cfg.maxSlides)
	}

	for range cfg.maxSlides {
		remLen := detmath.Hypot(remX, remY)
		if remLen <= slideTouchEps {
			break
		}
		cur := translateHull(baseHull, offX, offY)
		if cfg.safeMargin > 0 {
			cur.r += cfg.safeMargin
		}
		hit := w.sweepAll(body, body.Layer, body.Mask, &cur, remX, remY, cfg, grid, extraRigid, exclude)
		if !hit.hit {
			offX += remX
			offY += remY
			break
		}
		hitAny = true

		// Advance to the exact time of impact (plus any tiny one-way top recovery if grazing).
		if hit.t > 0 {
			offX += float64(remX * hit.t)
			offY += float64(remY * hit.t)
		}
		if hit.pushDepth > 0 {
			offX += float64(hit.nx * hit.pushDepth)
			offY += float64(hit.ny * hit.pushDepth)
		}

		leftFrac := 1.0 - hit.t
		remX = float64(remX * leftFrac)
		remY = float64(remY * leftFrac)
		remTimeFrac = float64(remTimeFrac * leftFrac)

		if recordCollisions {
			res.Collisions = append(res.Collisions, SlideCollision{
				Body:            hit.body,
				RigidBody:       hit.rigid,
				Tile:            hit.tile,
				Col:             hit.col,
				Row:             hit.row,
				TileFlags:       hit.tileFlags,
				TileSurface:     hit.tileSurface,
				SurfaceVelocity: core.Point{X: core.Points(hit.surfVX), Y: core.Points(hit.surfVY)},
				NormalX:         float32(hit.nx),
				NormalY:         float32(hit.ny),
				Position:        core.Point{X: core.Points(hit.posX), Y: core.Points(hit.posY)},
				Remainder:       core.Point{X: core.Points(remX), Y: core.Points(remY)},
			})
		}
		cfg.classify(res, hit.nx, hit.ny)
		upDot := float64(hit.nx*cfg.upX) + float64(hit.ny*cfg.upY)
		isFloor := cfg.mode != MotionFloating && upDot >= cfg.cosFloor
		isCeiling := cfg.mode != MotionFloating && -upDot >= cfg.cosFloor
		isWall := !isFloor && !isCeiling

		if carry != nil && isFloor {
			carry.has = true
			carry.vx = hit.surfVX
			carry.vy = hit.surfVY
			carry.remFrac = remTimeFrac
			carry.rigid = hit.rigid
		}

		if cfg.pushDynamicRigid && !cfg.noPush && hit.rigid != nil && !hit.rigid.Static && !hit.rigid.Kinematic {
			applyDynamicRigidPush(hit.rigid, outVX, outVY, hit.nx, hit.ny, hit.posX, hit.posY, cfg, &pushed)
		}

		if !isFloor {
			if constSpeedActive && initVUp <= 0 && secs > 0 {
				remT := float64(secs * remTimeFrac)
				remX = float64(outVX * remT)
				remY = float64(outVY * remT)
			}
			constSpeedActive = false
		}

		if cfg.floorStopOnSlope && isFloor {
			remHoriz := float64(remX*rightX) + float64(remY*rightY)
			remUp := float64(remX*cfg.upX) + float64(remY*cfg.upY)
			curVHoriz := float64(outVX*rightX) + float64(outVY*rightY)
			if remUp <= 0 && math.Abs(curVHoriz) <= floorStopHorizEps && math.Abs(remHoriz) <= float64(floorStopHorizEps*secs)+1e-6 {
				remX, remY = 0, 0
				outVX, outVY = 0, 0
				break
			}
		}

		// Slide remaining displacement along the hit tangent.
		if constSpeedActive && isFloor {
			tRightX, tRightY := -hit.ny, hit.nx
			remDist := float64(float64(initVHoriz*secs) * remTimeFrac)
			remX = float64(remDist * tRightX)
			remY = float64(remDist * tRightY)
		} else {
			dot := float64(remX*hit.nx) + float64(remY*hit.ny)
			if dot < 0 {
				remX -= float64(dot * hit.nx)
				remY -= float64(dot * hit.ny)
			}
		}
		// Slide velocity along the hit tangent.
		vdot := float64(outVX*hit.nx) + float64(outVY*hit.ny)
		if vdot < 0 {
			outVX -= float64(vdot * hit.nx)
			outVY -= float64(vdot * hit.ny)
		}

		if cfg.floorBlockOnWall && cfg.mode != MotionFloating && isWall && (wasGrounded || res.OnFloor) && initVUp <= 0 {
			if float64(remX*cfg.upX)+float64(remY*cfg.upY) > 0 {
				remX, remY = 0, 0
			}
			if float64(outVX*cfg.upX)+float64(outVY*cfg.upY) > 0 {
				outVX, outVY = 0, 0
			}
		}

		// 2D crease check: if sliding along the new normal pushes back into any distinct earlier
		// contact plane from this step, the body is wedged in a corner and must stop without oscillation.
		remAfterLen := detmath.Hypot(remX, remY)
		vAfterLen := detmath.Hypot(outVX, outVY)
		for _, prev := range planes {
			if float64(prev.x*hit.nx)+float64(prev.y*hit.ny) >= slidePlaneSameCos {
				continue
			}
			if remAfterLen > 0 && float64(remX*prev.x)+float64(remY*prev.y) < -1e-9*remAfterLen {
				remX, remY = 0, 0
				remAfterLen = 0
			}
			if vAfterLen > 0 && float64(outVX*prev.x)+float64(outVY*prev.y) < -1e-9*vAfterLen {
				outVX, outVY = 0, 0
				vAfterLen = 0
			}
		}
		planes = append(planes, vec2{hit.nx, hit.ny})
		if remAfterLen <= slideTouchEps {
			break
		}
	}

	return offX, offY, outVX, outVY, hitAny, constSpeedActive
}

const maxTrackedPushBodies = 8

type pushedRigidEntry struct {
	rb  *RigidBody
	imp float64
}

type pushedRigidTracker struct {
	entries [maxTrackedPushBodies]pushedRigidEntry
	count   int
}

func (t *pushedRigidTracker) remainingBudget(rb *RigidBody, maxImpulse float64) float64 {
	if maxImpulse <= 0 {
		return 0
	}
	for i := range t.count {
		if t.entries[i].rb == rb {
			rem := maxImpulse - t.entries[i].imp
			if rem < 0 {
				return 0
			}
			return rem
		}
	}
	return maxImpulse
}

func (t *pushedRigidTracker) record(rb *RigidBody, applied float64) {
	if applied <= 0 {
		return
	}
	for i := range t.count {
		if t.entries[i].rb == rb {
			t.entries[i].imp += applied
			return
		}
	}
	if t.count < maxTrackedPushBodies {
		t.entries[t.count] = pushedRigidEntry{rb: rb, imp: applied}
		t.count++
	}
}

func applyDynamicRigidPush(rb *RigidBody, charVX, charVY, nx, ny, posX, posY float64, cfg slideConfig, pushed *pushedRigidTracker) {
	if !cfg.pushDynamicRigid || !isDynamicRigidBody(rb) {
		return
	}
	rb.ensureLocal()
	rb.prepareMass()
	if rb.fixed() || !(rb.InvMass > 0) || !isFinite32(rb.InvMass) {
		return
	}
	var budget float64
	if cfg.maxPushImpulse > 0 {
		if pushed != nil {
			budget = pushed.remainingBudget(rb, cfg.maxPushImpulse)
			if budget <= 0 {
				return
			}
		} else {
			budget = cfg.maxPushImpulse
		}
	}
	pivX, pivY := rb.solverPivot()
	rx := posX - pivX
	ry := posY - pivY
	rbVX, rbVY := rigidColliderVelocityAt(rb, posX, posY)
	pushNX, pushNY := -nx, -ny
	relVX := charVX - rbVX
	relVY := charVY - rbVY
	closing := float64(relVX*pushNX) + float64(relVY*pushNY)
	if math.IsNaN(closing) || math.IsInf(closing, 0) || closing <= 0 {
		return
	}
	invM := float64(rb.InvMass)
	invI := float64(rb.InvInertia)
	if !isFinite32(rb.InvInertia) || invI < 0 {
		invI = 0
	}
	rnCross := float64(rx*pushNY) - float64(ry*pushNX)
	effInvMass := invM + float64(float64(rnCross*rnCross)*invI)
	if math.IsNaN(effInvMass) || math.IsInf(effInvMass, 0) || effInvMass <= 0 {
		return
	}
	ratio := cfg.pushMassRatio
	scale := ratio / (1.0 + ratio)
	j := float64(closing/effInvMass) * scale
	if budget > 0 && j > budget {
		j = budget
	}
	if math.IsNaN(j) || math.IsInf(j, 0) || j <= 0 {
		return
	}
	ix := float64(j * pushNX)
	iy := float64(j * pushNY)
	rb.Wake()
	rb.applyImpulseRaw(ix, iy, rx, ry)
	if pushed != nil {
		pushed.record(rb, j)
	}
}

type overlapRes struct {
	nx, ny float64
	depth  float64
}

func (w *World) deepestSolidOverlap(
	body *Body,
	moverLayer, moverMask LayerMask,
	cur *hull,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (overlapRes, bool) {
	mask := cfg.mask
	aMinX, aMinY, aMaxX, aMaxY := cur.bounds()
	var best overlapRes
	found := false

	consider := func(nx, ny, depth float64) {
		if depth > best.depth {
			best = overlapRes{nx: nx, ny: ny, depth: depth}
			found = true
		}
	}

	if w != nil && mask&QueryBodies != 0 {
		for _, other := range w.Bodies {
			if other == nil || other == body || other.OneWay || other.Shape.Empty() || bodyExcluded(other, exclude) || w.IsCollisionIgnored(body, other) {
				continue
			}
			if other.Shape.Kind == ShapeCompound {
				if other.Shape.Compound == nil || !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, other.Shape.Bounds()) {
					continue
				}
				for i := range other.Shape.Compound.Children {
					c := other.Shape.Compound.Children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, other.Layer)
					cm := childEffectiveMask(c.Mask, other.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ls := c.LocalShape()
					if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ls.Bounds()) {
						continue
					}
					if nx, ny, depth, ok := overlapHullShape(cur, ls); ok {
						consider(nx, ny, depth)
					}
				}
				continue
			}
			if !layersInteract(moverLayer, moverMask, other.Layer, other.Mask) {
				continue
			}
			if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, other.Shape.Bounds()) {
				continue
			}
			if nx, ny, depth, ok := overlapHullShape(cur, other.Shape); ok {
				consider(nx, ny, depth)
			}
		}
	}

	if mask&QueryBodies != 0 {
		checkRigid := func(rb *RigidBody) {
			if !slideAllowsRigidBody(rb, cfg) || rb.OneWay {
				return
			}
			if rb.Shape.Kind == ShapeCompound {
				ul, um := bodyAggregateLayers(rb)
				if !layersInteract(moverLayer, moverMask, ul, um) {
					return
				}
				children, px, py, ang, ok := rb.rigidCompoundChildren()
				if !ok {
					return
				}
				for i := range children {
					c := children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, rb.Layer)
					cm := childEffectiveMask(c.Mask, rb.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ws := c.WorldShape(float32(px), float32(py), float32(ang))
					if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ws.Bounds()) {
						continue
					}
					if nx, ny, depth, hit := overlapHullShape(cur, ws); hit {
						consider(nx, ny, depth)
					}
				}
				return
			}
			if !layersInteract(moverLayer, moverMask, rb.Layer, rb.Mask) {
				return
			}
			if rb.Shape.Kind == ShapeChain {
				ch := staticRigidChain(rb)
				if ch == nil || !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ch.Bounds()) {
					return
				}
				if nx, ny, depth, ok := overlapHullChain(cur, ch); ok {
					consider(nx, ny, depth)
				}
				return
			}
			hb, ok := staticRigidHull(rb)
			if !ok {
				return
			}
			bMinX, bMinY, bMaxX, bMaxY := hb.bounds()
			if bMaxX < aMinX || aMaxX < bMinX || bMaxY < aMinY || aMaxY < bMinY {
				return
			}
			m := collideHulls(cur, &hb)
			if m.count > 0 {
				if d := m.maxDepth(); d > 0 {
					consider(-m.nx, -m.ny, d)
				}
			}
		}
		if w != nil && w.RigidWorld != nil {
			for _, rb := range w.RigidWorld.Bodies {
				checkRigid(rb)
			}
		}
		for _, rb := range extraRigid {
			checkRigid(rb)
		}
	}

	if mask&QueryTiles != 0 {
		checkTileGrid := func(g TileGrid, fbLayer, fbMask LayerMask) {
			if g == nil {
				return
			}
			gl, gm := tileGridLayers(g, fbLayer, fbMask)
			if !layersInteract(moverLayer, moverMask, gl, gm) {
				return
			}
			tileW, tileH := g.TileSize()
			cols, rows := g.GridSize()
			if tileW <= 0 || tileH <= 0 || cols <= 0 || rows <= 0 {
				return
			}
			cellLayers, hasCellLayers := g.(TileGridCellLayers)
			tw, th := float64(tileW), float64(tileH)
			ox, oy := tileGridOrigin(g)
			minCol := max(0, int(math.Floor((aMinX-ox)/tw)))
			maxCol := min(cols-1, int(math.Ceil((aMaxX-ox)/tw))-1)
			minRow := max(0, int(math.Floor((aMinY-oy)/th)))
			maxRow := min(rows-1, int(math.Ceil((aMaxY-oy)/th))-1)
			for row := minRow; row <= maxRow; row++ {
				for col := minCol; col <= maxCol; col++ {
					if hasCellLayers {
						cl, cm := cellLayers.TileLayersAt(col, row)
						if !layersInteract(moverLayer, moverMask, cl, cm) {
							continue
						}
					}
					if g.TileFlagsAt(col, row)&TileSolid == 0 {
						continue
					}
					tb := Box{
						X: float32(ox + float64(float64(col)*tw)),
						Y: float32(oy + float64(float64(row)*th)),
						W: tileW,
						H: tileH,
					}
					hb := boxHull(tb)
					m := collideHulls(cur, &hb)
					if m.count == 0 {
						continue
					}
					d := m.maxDepth()
					if d <= 0 {
						continue
					}
					nx, ny, ok := clampTileNormal(g, cellLayers, moverLayer, moverMask, col, row, cols, rows, -m.nx, -m.ny)
					if !ok {
						continue
					}
					consider(nx, ny, d)
				}
			}
		}
		if grid != nil {
			var fbLayer, fbMask LayerMask
			if w != nil {
				fbLayer, fbMask = w.TileLayer, w.TileMask
			}
			checkTileGrid(grid, fbLayer, fbMask)
		}
		if w != nil {
			for _, g := range w.TileLayers {
				checkTileGrid(g, 0, 0)
			}
		}
	}

	return best, found
}

func (w *World) sweepAll(
	body *Body,
	moverLayer, moverMask LayerMask,
	cur *hull,
	dx, dy float64,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) sweepHit {
	dLen := detmath.Hypot(dx, dy)
	if dLen == 0 {
		return sweepHit{}
	}
	aMinX, aMinY, aMaxX, aMaxY := cur.bounds()
	sMinX := min(aMinX, aMinX+dx) - slideOneWayEps
	sMaxX := max(aMaxX, aMaxX+dx) + slideOneWayEps
	sMinY := min(aMinY, aMinY+dy) - slideOneWayEps
	sMaxY := max(aMaxY, aMaxY+dy) + slideOneWayEps

	var best sweepHit
	keep := func(cand sweepHit) {
		if !cand.hit {
			return
		}
		if !best.hit || cand.t < best.t {
			best = cand
		}
	}

	// 1. World.Bodies in slice order.
	if w != nil && cfg.mask&QueryBodies != 0 {
		for _, other := range w.Bodies {
			if other == nil || other == body || other.Shape.Empty() || bodyExcluded(other, exclude) || w.IsCollisionIgnored(body, other) {
				continue
			}
			if other.OneWay && body.OneWayDrop {
				continue
			}
			ow := bodySlideOneWaySpec(other, cfg)
			if ow.enabled {
				ow.margin += cfg.oneWayPad
			}
			pad := max(0.0, ow.margin-slideOneWayEps)
			oMinX, oMinY, oMaxX, oMaxY := sMinX-pad, sMinY-pad, sMaxX+pad, sMaxY+pad
			if other.Shape.Kind == ShapeCompound {
				if other.Shape.Compound == nil || !boundsOverlap(oMinX, oMinY, oMaxX, oMaxY, other.Shape.Bounds()) {
					continue
				}
				for i := range other.Shape.Compound.Children {
					c := other.Shape.Compound.Children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, other.Layer)
					cm := childEffectiveMask(c.Mask, other.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ls := c.LocalShape()
					if !boundsOverlap(oMinX, oMinY, oMaxX, oMaxY, ls.Bounds()) {
						continue
					}
					cand := sweepHullVsShape(cur, ls, dx, dy, dLen, ow)
					if cand.hit {
						cand.body = other
						if isFinite32(other.VX) {
							cand.surfVX = float64(other.VX)
						}
						if isFinite32(other.VY) {
							cand.surfVY = float64(other.VY)
						}
						keep(cand)
					}
				}
				continue
			}
			if !layersInteract(moverLayer, moverMask, other.Layer, other.Mask) {
				continue
			}
			if !boundsOverlap(oMinX, oMinY, oMaxX, oMaxY, other.Shape.Bounds()) {
				continue
			}
			cand := sweepHullVsShape(cur, other.Shape, dx, dy, dLen, ow)
			if cand.hit {
				cand.body = other
				if isFinite32(other.VX) {
					cand.surfVX = float64(other.VX)
				}
				if isFinite32(other.VY) {
					cand.surfVY = float64(other.VY)
				}
				keep(cand)
			}
		}
	}

	// 2. RigidBody colliders (World.RigidWorld then opts.RigidBodies).
	if cfg.mask&QueryBodies != 0 {
		checkRigid := func(rb *RigidBody) {
			if !slideAllowsRigidBody(rb, cfg) {
				return
			}
			if rb.OneWay && body.OneWayDrop {
				return
			}
			ow := rigidSlideOneWaySpec(rb, cfg)
			if ow.enabled {
				ow.margin += cfg.oneWayPad
			}
			pad := max(0.0, ow.margin-slideOneWayEps)
			rMinX, rMinY, rMaxX, rMaxY := sMinX-pad, sMinY-pad, sMaxX+pad, sMaxY+pad
			if rb.Shape.Kind == ShapeCompound {
				ul, um := bodyAggregateLayers(rb)
				if !layersInteract(moverLayer, moverMask, ul, um) {
					return
				}
				children, px, py, ang, ok := rb.rigidCompoundChildren()
				if !ok {
					return
				}
				for i := range children {
					c := children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, rb.Layer)
					cm := childEffectiveMask(c.Mask, rb.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ws := c.WorldShape(float32(px), float32(py), float32(ang))
					if !boundsOverlap(rMinX, rMinY, rMaxX, rMaxY, ws.Bounds()) {
						continue
					}
					cand := sweepHullVsShape(cur, ws, dx, dy, dLen, ow)
					if cand.hit {
						cand.rigid = rb
						cand.surfVX, cand.surfVY = rigidColliderVelocityAt(rb, cand.posX, cand.posY)
						keep(cand)
					}
				}
				return
			}
			if !layersInteract(moverLayer, moverMask, rb.Layer, rb.Mask) {
				return
			}
			if rb.Shape.Kind == ShapeChain {
				ch := staticRigidChain(rb)
				if ch == nil || !boundsOverlap(rMinX, rMinY, rMaxX, rMaxY, ch.Bounds()) {
					return
				}
				cand := sweepHullVsChain(cur, ch, dx, dy, dLen, ow)
				if cand.hit {
					cand.rigid = rb
					cand.surfVX, cand.surfVY = rigidColliderVelocityAt(rb, cand.posX, cand.posY)
					keep(cand)
				}
				return
			}
			hb, ok := staticRigidHull(rb)
			if !ok {
				return
			}
			bMinX, bMinY, bMaxX, bMaxY := hb.bounds()
			if bMaxX < rMinX || rMaxX < bMinX || bMaxY < rMinY || rMaxY < bMinY {
				return
			}
			cand := sweepHullVsHull(cur, &hb, dx, dy, dLen, ow)
			if cand.hit {
				cand.rigid = rb
				cand.surfVX, cand.surfVY = rigidColliderVelocityAt(rb, cand.posX, cand.posY)
				keep(cand)
			}
		}
		if w != nil && w.RigidWorld != nil {
			for _, rb := range w.RigidWorld.Bodies {
				checkRigid(rb)
			}
		}
		for _, rb := range extraRigid {
			checkRigid(rb)
		}
	}

	// 3. TileGrid tiles (World.Tiles then World.TileLayers) in row-major order.
	if cfg.mask&(QueryTiles|QueryOneWay) != 0 {
		checkTileGrid := func(g TileGrid, fbLayer, fbMask LayerMask) {
			if g == nil {
				return
			}
			gl, gm := tileGridLayers(g, fbLayer, fbMask)
			if !layersInteract(moverLayer, moverMask, gl, gm) {
				return
			}
			tileW, tileH := g.TileSize()
			cols, rows := g.GridSize()
			if tileW <= 0 || tileH <= 0 || cols <= 0 || rows <= 0 {
				return
			}
			cellLayers, hasCellLayers := g.(TileGridCellLayers)
			surfaceGrid, hasSurface := g.(TileGridSurface)
			tw, th := float64(tileW), float64(tileH)
			ox, oy := tileGridOrigin(g)
			minCol := max(0, int(math.Floor((sMinX-ox)/tw)))
			maxCol := min(cols-1, int(math.Ceil((sMaxX-ox)/tw))-1)
			minRow := max(0, int(math.Floor((sMinY-oy)/th)))
			maxRow := min(rows-1, int(math.Ceil((sMaxY-oy)/th))-1)
			for row := minRow; row <= maxRow; row++ {
				for col := minCol; col <= maxCol; col++ {
					if hasCellLayers {
						cl, cm := cellLayers.TileLayersAt(col, row)
						if !layersInteract(moverLayer, moverMask, cl, cm) {
							continue
						}
					}
					flags := g.TileFlagsAt(col, row)
					isSolid := flags&TileSolid != 0 && cfg.mask&QueryTiles != 0
					isOneWay := !isSolid && flags&TileOneWay != 0 && cfg.mask&QueryOneWay != 0 && !body.OneWayDrop
					if !isSolid && !isOneWay {
						continue
					}
					tb := Box{
						X: float32(ox + float64(float64(col)*tw)),
						Y: float32(oy + float64(float64(row)*th)),
						W: tileW,
						H: tileH,
					}
					hb := boxHull(tb)
					var tileOW slideOneWaySpec
					if isOneWay {
						tileOW = slideOneWaySpec{enabled: true, nx: cfg.upX, ny: cfg.upY, cosMin: cfg.cosFloor, margin: slideOneWayEps + cfg.oneWayPad}
					}
					cand := sweepHullVsHull(cur, &hb, dx, dy, dLen, tileOW)
					if !cand.hit {
						continue
					}
					if isSolid {
						nx, ny, ok := clampTileNormal(g, cellLayers, moverLayer, moverMask, col, row, cols, rows, cand.nx, cand.ny)
						if !ok {
							continue
						}
						if float64(nx*dx)+float64(ny*dy) >= -slideParEps*dLen {
							continue
						}
						cand.nx, cand.ny = nx, ny
					}
					cand.tile = true
					cand.col = col
					cand.row = row
					cand.tileFlags = flags
					if hasSurface {
						surf := surfaceGrid.TileSurfaceAt(col, row)
						cand.tileSurface = surf
						if tileSurfaceHasVelocity(surf) {
							cx := ox + float64((float64(col)+0.5)*tw)
							cy := oy + float64((float64(row)+0.5)*th)
							cand.surfVX, cand.surfVY = tileSurfaceVelocityAt(surf, cand.posX, cand.posY, cx, cy)
						}
					}
					keep(cand)
				}
			}
		}
		if grid != nil {
			var fbLayer, fbMask LayerMask
			if w != nil {
				fbLayer, fbMask = w.TileLayer, w.TileMask
			}
			checkTileGrid(grid, fbLayer, fbMask)
		}
		if w != nil {
			for _, g := range w.TileLayers {
				checkTileGrid(g, 0, 0)
			}
		}
	}

	return best
}

func rigidHasSurfaceVel(rb *RigidBody) bool {
	if rb == nil || !rb.Static {
		return false
	}
	return (rb.SurfaceVX != 0 && isFinite32(rb.SurfaceVX)) ||
		(rb.SurfaceVY != 0 && isFinite32(rb.SurfaceVY)) ||
		(rb.SurfaceAngularVel != 0 && isFinite32(rb.SurfaceAngularVel))
}

func rigidSurfaceVelocityAt(rb *RigidBody, px, py float64) (float64, float64) {
	if !rigidHasSurfaceVel(rb) {
		return 0, 0
	}
	var vx, vy float64
	if isFinite32(rb.SurfaceVX) {
		vx = float64(rb.SurfaceVX)
	}
	if isFinite32(rb.SurfaceVY) {
		vy = float64(rb.SurfaceVY)
	}
	if rb.SurfaceAngularVel != 0 && isFinite32(rb.SurfaceAngularVel) {
		w := float64(rb.SurfaceAngularVel)
		rx := px - float64(rb.X)
		ry := py - float64(rb.Y)
		vx -= float64(w * ry)
		vy += float64(w * rx)
	}
	if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
		return 0, 0
	}
	return vx, vy
}

func rigidColliderVelocityAt(rb *RigidBody, px, py float64) (float64, float64) {
	if rb == nil {
		return 0, 0
	}
	if rb.Static {
		return rigidSurfaceVelocityAt(rb, px, py)
	}
	var vx, vy float64
	if isFinite32(rb.VX) {
		vx = float64(rb.VX)
	}
	if isFinite32(rb.VY) {
		vy = float64(rb.VY)
	}
	if rb.AngularVel != 0 && isFinite32(rb.AngularVel) {
		w := float64(rb.AngularVel)
		pivX, pivY := rb.solverPivot()
		rx := px - pivX
		ry := py - pivY
		vx -= float64(w * ry)
		vy += float64(w * rx)
	}
	if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
		return 0, 0
	}
	return vx, vy
}

// clampTileNormal removes normal components pointing into adjacent solid tiles so flat tile seams never snag.
func clampTileNormal(grid TileGrid, cellLayers TileGridCellLayers, bodyLayer, bodyMask LayerMask, col, row, cols, rows int, nx, ny float64) (float64, float64, bool) {
	isSolidNeighbor := func(c, r int) bool {
		if cellLayers != nil {
			cl, cm := cellLayers.TileLayersAt(c, r)
			if !layersInteract(bodyLayer, bodyMask, cl, cm) {
				return false
			}
		}
		return grid.TileFlagsAt(c, r)&TileSolid != 0
	}
	if nx < 0 && col > 0 && isSolidNeighbor(col-1, row) {
		nx = 0
	}
	if nx > 0 && col+1 < cols && isSolidNeighbor(col+1, row) {
		nx = 0
	}
	if ny < 0 && row > 0 && isSolidNeighbor(col, row-1) {
		ny = 0
	}
	if ny > 0 && row+1 < rows && isSolidNeighbor(col, row+1) {
		ny = 0
	}
	l := detmath.Hypot(nx, ny)
	if l <= 1e-9 {
		return 0, 0, false
	}
	return nx / l, ny / l, true
}

func boundsOverlap(minX, minY, maxX, maxY float64, b Box) bool {
	if b.W < 0 || b.H < 0 {
		return false
	}
	bMinX, bMinY := float64(b.X), float64(b.Y)
	bMaxX, bMaxY := bMinX+float64(b.W), bMinY+float64(b.H)
	return !(bMaxX < minX || maxX < bMinX || bMaxY < minY || maxY < bMinY)
}

func staticRigidHull(rb *RigidBody) (hull, bool) {
	switch rb.Shape.Kind {
	case ShapeBox:
		if rb.Shape.Box.Empty() {
			return hull{}, false
		}
		h := orientedBoxHull(float64(rb.X), float64(rb.Y), float64(rb.Shape.Box.W)*0.5, float64(rb.Shape.Box.H)*0.5, float64(rb.Angle))
		return h, h.finite()
	case ShapeCircle:
		if rb.Shape.Circle.Empty() {
			return hull{}, false
		}
		h := pointHull(float64(rb.X), float64(rb.Y), float64(rb.Shape.Circle.R))
		return h, h.finite()
	case ShapePolygon, ShapeCapsule, ShapeSegment:
		if rb.hasLocal {
			s, _ := rb.poseShape()
			return shapeHull(s)
		}
		return shapeHull(rb.Shape)
	}
	return hull{}, false
}

func staticRigidChain(rb *RigidBody) *Chain {
	if rb.Shape.Kind != ShapeChain || rb.Shape.Chain.Empty() {
		return nil
	}
	if rb.hasLocal {
		s, _ := rb.poseShape()
		if s.Chain.Empty() {
			return nil
		}
		return s.Chain
	}
	return rb.Shape.Chain
}

func overlapHullShape(cur *hull, s Shape) (nx, ny, depth float64, ok bool) {
	if s.Kind == ShapeCompound {
		if s.Compound == nil {
			return 0, 0, 0, false
		}
		for i := range s.Compound.Children {
			ch := s.Compound.Children[i]
			if ch.Sensor || ch.Shape.Empty() {
				continue
			}
			if cnx, cny, cd, hit := overlapHullShape(cur, ch.LocalShape()); hit && cd > depth {
				nx, ny, depth, ok = cnx, cny, cd, true
			}
		}
		return nx, ny, depth, ok
	}
	if s.Kind == ShapeChain {
		return overlapHullChain(cur, s.Chain)
	}
	hb, valid := shapeHull(s)
	if !valid {
		return 0, 0, 0, false
	}
	m := collideHulls(cur, &hb)
	if m.count == 0 {
		return 0, 0, 0, false
	}
	d := m.maxDepth()
	if d <= 0 {
		return 0, 0, 0, false
	}
	return -m.nx, -m.ny, d, true
}

func overlapHullChain(cur *hull, c *Chain) (nx, ny, depth float64, ok bool) {
	if c.Empty() {
		return 0, 0, 0, false
	}
	for i := range c.SegmentCount() {
		m, hit := chainSegmentManifold(c, i, cur, 0)
		if !hit {
			continue
		}
		if d := m.maxDepth(); d > depth {
			// chainSegmentManifold normal points from chain toward cur.
			nx, ny, depth, ok = m.nx, m.ny, d, true
		}
	}
	return nx, ny, depth, ok
}

type slideOneWaySpec struct {
	enabled bool
	nx, ny  float64
	cosMin  float64
	margin  float64
}

func bodySlideOneWaySpec(b *Body, cfg slideConfig) slideOneWaySpec {
	if !b.OneWay {
		return slideOneWaySpec{}
	}
	nx, ny := cfg.upX, cfg.upY
	if isFinite32(b.OneWayNormalX) && isFinite32(b.OneWayNormalY) {
		ox, oy := float64(b.OneWayNormalX), float64(b.OneWayNormalY)
		if l := detmath.Hypot(ox, oy); l > 0 {
			nx, ny = ox/l, oy/l
		}
	}
	margin := slideOneWayEps
	if isFinite32(b.OneWayMargin) && b.OneWayMargin > 0 {
		margin = float64(b.OneWayMargin)
	}
	return slideOneWaySpec{enabled: true, nx: nx, ny: ny, cosMin: cfg.cosFloor, margin: margin}
}

func rigidSlideOneWaySpec(rb *RigidBody, cfg slideConfig) slideOneWaySpec {
	if !rb.OneWay {
		return slideOneWaySpec{}
	}
	nx, ny := rigidOneWayNormal(rb)
	margin := slideOneWayEps
	if isFinite32(rb.OneWayMargin) && rb.OneWayMargin > 0 {
		margin = float64(rb.OneWayMargin)
	}
	return slideOneWaySpec{enabled: true, nx: nx, ny: ny, cosMin: cfg.cosFloor, margin: margin}
}

func sweepHullVsShape(cur *hull, s Shape, dx, dy, dLen float64, ow slideOneWaySpec) sweepHit {
	if s.Kind == ShapeCompound {
		if s.Compound == nil {
			return sweepHit{}
		}
		var best sweepHit
		for i := range s.Compound.Children {
			ch := s.Compound.Children[i]
			if ch.Sensor || ch.Shape.Empty() {
				continue
			}
			if cand := sweepHullVsShape(cur, ch.LocalShape(), dx, dy, dLen, ow); cand.hit && (!best.hit || cand.t < best.t) {
				best = cand
			}
		}
		return best
	}
	if s.Kind == ShapeChain {
		return sweepHullVsChain(cur, s.Chain, dx, dy, dLen, ow)
	}
	hb, ok := shapeHull(s)
	if !ok {
		return sweepHit{}
	}
	return sweepHullVsHull(cur, &hb, dx, dy, dLen, ow)
}

func sweepHullVsChain(cur *hull, c *Chain, dx, dy, dLen float64, ow slideOneWaySpec) sweepHit {
	if c.Empty() {
		return sweepHit{}
	}
	nPts := len(c.Points)
	var best sweepHit
	for i := range c.SegmentCount() {
		p0 := vec2{float64(c.Points[i].X), float64(c.Points[i].Y)}
		p1 := vec2{float64(c.Points[(i+1)%nPts].X), float64(c.Points[(i+1)%nPts].Y)}
		seg := segmentHull(p0, p1, 0)
		if seg.count != 2 || !seg.finite() {
			continue
		}
		cand := sweepHullVsHull(cur, &seg, dx, dy, dLen, ow)
		if !cand.hit {
			continue
		}
		// Filter ghost collisions at interior chain vertices using the same normal cone rule as chainSegmentManifold.
		nx, ny, ok := filterChainSweepNormal(c, i, p0, p1, seg.n[0], cand.nx, cand.ny, dx, dy, dLen)
		if !ok {
			continue
		}
		cand.nx, cand.ny = nx, ny
		if ow.enabled && float64(nx*ow.nx)+float64(ny*ow.ny) < ow.cosMin {
			continue
		}
		if !best.hit || cand.t < best.t {
			best = cand
		}
	}
	return best
}

func filterChainSweepNormal(c *Chain, i int, p0, p1, nSeg vec2, nx, ny, dx, dy, dLen float64) (float64, float64, bool) {
	nPts := len(c.Points)
	dir := vec2{p1.x - p0.x, p1.y - p0.y}
	length := detmath.Hypot(dir.x, dir.y)
	if length == 0 {
		return 0, 0, false
	}
	dir = vec2{dir.x / length, dir.y / length}
	mn := vec2{nx, ny}
	side := 1.0
	if dot2(mn, nSeg) < 0 {
		side = -1
	}
	nF := vec2{nSeg.x * side, nSeg.y * side}
	if dot2(mn, nF) >= 1-chainNormalTolerance {
		return nx, ny, true
	}
	var vertex, ghost vec2
	hasGhost := false
	atEnd := dot2(dir, mn) > 0
	if atEnd {
		vertex = p1
		if c.Loop || i+2 < nPts {
			ghost = vec2{float64(c.Points[(i+2)%nPts].X), float64(c.Points[(i+2)%nPts].Y)}
			hasGhost = true
		}
	} else {
		vertex = p0
		if c.Loop || i > 0 {
			ghost = vec2{float64(c.Points[(i+nPts-1)%nPts].X), float64(c.Points[(i+nPts-1)%nPts].Y)}
			hasGhost = true
		}
	}
	if !hasGhost {
		return nx, ny, true
	}
	toGhost := vec2{ghost.x - vertex.x, ghost.y - vertex.y}
	gl := detmath.Hypot(toGhost.x, toGhost.y)
	if gl > 0 && dot2(nF, toGhost) < -1e-9*gl {
		t := vec2{toGhost.x / gl, toGhost.y / gl}
		if atEnd {
			if dot2(mn, t) <= chainNormalTolerance {
				return nx, ny, true
			}
		} else if dot2(mn, vec2{-t.x, -t.y}) >= -chainNormalTolerance {
			return nx, ny, true
		}
		return 0, 0, false
	}
	// Flat or concave interior vertex: snap normal to face normal and keep only if moving into that face.
	if float64(nF.x*dx)+float64(nF.y*dy) >= -slideParEps*dLen {
		return 0, 0, false
	}
	return nF.x, nF.y, true
}

func sweepHullVsHull(ha, hb *hull, dx, dy, dLen float64, ow slideOneWaySpec) sweepHit {
	mink := minkowskiDiff(ha, hb)
	t, nx, ny, hit, startedInside := sweepMinkowski(&mink, dx, dy, dLen)
	if startedInside {
		m := collideHulls(ha, hb)
		if m.count == 0 {
			return sweepHit{}
		}
		depth := m.maxDepth()
		// collideHulls normal points from A toward B; invert to point from B toward A.
		nx, ny = -m.nx, -m.ny
		if ow.enabled {
			// A one-way collider only blocks if the mover was at or barely within its front edge and moves against it.
			if depth > ow.margin {
				return sweepHit{}
			}
			if float64(nx*ow.nx)+float64(ny*ow.ny) < ow.cosMin {
				return sweepHit{}
			}
			if float64(nx*dx)+float64(ny*dy) >= -slideParEps*dLen {
				return sweepHit{}
			}
			posX, posY := contactPointAtSweep(ha, hb, nx, ny)
			return sweepHit{
				hit:       true,
				t:         0,
				nx:        nx,
				ny:        ny,
				posX:      posX,
				posY:      posY,
				pushDepth: depth,
			}
		}
		// Solid collider with remaining overlap: block if moving further into it.
		if float64(nx*dx)+float64(ny*dy) >= -slideParEps*dLen {
			return sweepHit{}
		}
		posX, posY := contactPointAtSweep(ha, hb, nx, ny)
		return sweepHit{
			hit:  true,
			t:    0,
			nx:   nx,
			ny:   ny,
			posX: posX,
			posY: posY,
		}
	}
	if !hit {
		return sweepHit{}
	}
	if ow.enabled && float64(nx*ow.nx)+float64(ny*ow.ny) < ow.cosMin {
		return sweepHit{}
	}
	haT := translateHull(ha, float64(dx*t), float64(dy*t))
	posX, posY := contactPointAtSweep(&haT, hb, nx, ny)
	return sweepHit{
		hit:  true,
		t:    t,
		nx:   nx,
		ny:   ny,
		posX: posX,
		posY: posY,
	}
}

// minkHull is the Minkowski difference B - A = (coreB + (-coreA)) + disk(rA + rB), holding up to 16 core vertices.
type minkHull struct {
	v     [maxMinkVertices]vec2
	n     [maxMinkVertices]vec2
	count int
	r     float64
}

func (m *minkHull) edgeCount() int {
	if m.count >= 3 {
		return m.count
	}
	if m.count == 2 {
		return 2
	}
	return 0
}

func (m *minkHull) edge(i int) (vec2, vec2) {
	return m.v[i], m.v[(i+1)%m.count]
}

func (m *minkHull) finish() {
	if m.count == 2 && m.v[0] == m.v[1] {
		m.count = 1
	}
	for i := range m.edgeCount() {
		a, b := m.edge(i)
		ex, ey := b.x-a.x, b.y-a.y
		if l := detmath.Hypot(ex, ey); l > 0 {
			m.n[i] = vec2{ey / l, -ex / l}
		} else {
			m.n[i] = vec2{}
		}
	}
}

func (m *minkHull) coreContainsOrigin() bool {
	if m.count < 3 {
		return false
	}
	for i := range m.count {
		// Origin is inside half-space i iff dot(n[i], 0 - v[i]) <= 0 <=> dot(n[i], v[i]) >= 0.
		if dot2(m.n[i], m.v[i]) < 0 {
			return false
		}
	}
	return true
}

func (m *minkHull) closestCoreToOrigin() (q vec2, dist float64) {
	if m.coreContainsOrigin() {
		return vec2{}, 0
	}
	if m.count == 1 {
		return m.v[0], detmath.Hypot(m.v[0].x, m.v[0].y)
	}
	best := math.Inf(1)
	edges := m.count
	if m.count == 2 {
		edges = 1
	}
	for i := range edges {
		a, b := m.edge(i)
		cand := closestOnSegment(a, b, vec2{})
		d := detmath.Hypot(cand.x, cand.y)
		if d < best {
			best, q = d, cand
		}
	}
	return q, best
}

func edgeHalf(e vec2) int {
	if e.y > 0 || (e.y == 0 && e.x > 0) {
		return 0
	}
	return 1
}

func compareEdgeAngle(a, b vec2) int {
	ha, hb := edgeHalf(a), edgeHalf(b)
	if ha != hb {
		if ha < hb {
			return -1
		}
		return 1
	}
	c := float64(a.x*b.y) - float64(a.y*b.x)
	la := float64(a.x*a.x) + float64(a.y*a.y)
	lb := float64(b.x*b.x) + float64(b.y*b.y)
	if float64(c*c) <= float64(float64(1e-18*la)*lb) {
		return 0
	}
	if c > 0 {
		return -1
	}
	return 1
}

// minkowskiDiff computes the Minkowski difference B - A = (coreB + (-coreA)) + disk(a.r + b.r).
func minkowskiDiff(a, b *hull) minkHull {
	m := minkHull{r: a.r + b.r}
	if a.count == 1 {
		ax, ay := a.v[0].x, a.v[0].y
		m.count = b.count
		for i := range b.count {
			m.v[i] = vec2{b.v[i].x - ax, b.v[i].y - ay}
		}
		for i := range b.edgeCount() {
			m.n[i] = b.n[i]
		}
		return m
	}
	if b.count == 1 {
		bx, by := b.v[0].x, b.v[0].y
		m.count = a.count
		for i := range a.count {
			m.v[i] = vec2{bx - a.v[i].x, by - a.v[i].y}
		}
		for i := range a.edgeCount() {
			m.n[i] = vec2{-a.n[i].x, -a.n[i].y}
		}
		return m
	}

	var na [MaxPolygonVertices]vec2
	startA := 0
	for i := range a.count {
		na[i] = vec2{-a.v[i].x, -a.v[i].y}
		if na[i].y < na[startA].y || (na[i].y == na[startA].y && na[i].x < na[startA].x) {
			startA = i
		}
	}
	startB := 0
	for i := 1; i < b.count; i++ {
		if b.v[i].y < b.v[startB].y || (b.v[i].y == b.v[startB].y && b.v[i].x < b.v[startB].x) {
			startB = i
		}
	}

	nB, nA := b.count, a.count
	i, j := 0, 0
	for i < nB || j < nA {
		vb := b.v[(startB+i)%nB]
		va := na[(startA+j)%nA]
		m.v[m.count] = vec2{vb.x + va.x, vb.y + va.y}
		m.count++
		if i == nB {
			j++
			continue
		}
		if j == nA {
			i++
			continue
		}
		vbNext := b.v[(startB+i+1)%nB]
		vaNext := na[(startA+j+1)%nA]
		eb := vec2{vbNext.x - vb.x, vbNext.y - vb.y}
		ea := vec2{vaNext.x - va.x, vaNext.y - va.y}
		cmp := compareEdgeAngle(eb, ea)
		if cmp < 0 {
			i++
		} else if cmp > 0 {
			j++
		} else {
			i++
			j++
		}
	}
	m.finish()
	return m
}

// sweepMinkowski casts the origin along (dx, dy) for t in [0, 1] against the rounded Minkowski difference m.
// A hit requires entering the interior of m; grazing touches moving parallel or outward return miss.
func sweepMinkowski(m *minkHull, dx, dy, dLen float64) (t, nx, ny float64, hit, startedInside bool) {
	if m.r == 0 {
		if m.count < 3 {
			return 0, 0, 0, false, false
		}
		tNear := math.Inf(-1)
		tFar := math.Inf(1)
		var hitNX, hitNY float64
		allInside := true
		for i := range m.count {
			n := m.n[i]
			num := dot2(n, m.v[i])
			if num <= slideTouchEps {
				allInside = false
			}
			den := float64(n.x*dx) + float64(n.y*dy)
			if math.Abs(den) <= slideParEps*dLen {
				if num <= slideTouchEps {
					return 0, 0, 0, false, false
				}
				continue
			}
			ti := num / den
			if den < 0 {
				if ti > tNear {
					tNear = ti
					hitNX, hitNY = n.x, n.y
				}
			} else if ti < tFar {
				tFar = ti
			}
		}
		if allInside {
			return 0, 0, 0, false, true
		}
		if tNear >= tFar || tFar <= slideTouchEps || tNear > 1 {
			return 0, 0, 0, false, false
		}
		if tNear < 0 {
			if tNear >= -1e-7 {
				return 0, hitNX, hitNY, true, false
			}
			return 0, 0, 0, false, true
		}
		return tNear, hitNX, hitNY, true, false
	}

	// Rounded hull (m.r > 0).
	q, coreDist := m.closestCoreToOrigin()
	if coreDist < m.r-1e-7 {
		return 0, 0, 0, false, true
	}
	if coreDist <= m.r+1e-7 && coreDist > 0 {
		onx, ony := -q.x/coreDist, -q.y/coreDist
		if float64(onx*dx)+float64(ony*dy) < -slideParEps*dLen {
			return 0, onx, ony, true, false
		}
		return 0, 0, 0, false, false
	}

	var best rayPiece
	for i := range m.count {
		if p, ok := raycastDiskStrict(dx, dy, m.v[i], m.r); ok {
			best.keep(p.t, p.nx, p.ny)
		}
	}
	for i := range m.edgeCount() {
		n := m.n[i]
		if float64(n.x*dx)+float64(n.y*dy) >= -slideParEps*dLen {
			continue
		}
		a, b := m.edge(i)
		oa := vec2{a.x + float64(n.x*m.r), a.y + float64(n.y*m.r)}
		ob := vec2{b.x + float64(n.x*m.r), b.y + float64(n.y*m.r)}
		if p, ok := raycastLine(0, 0, dx, dy, oa, ob); ok {
			best.keep(p.t, n.x, n.y)
		}
	}
	if !best.ok {
		return 0, 0, 0, false, false
	}
	return best.t, best.nx, best.ny, true, false
}

// raycastDiskStrict intersects ray (0,0) -> (dx,dy) with the interior of disk (c, r), ignoring grazing tangents.
func raycastDiskStrict(dx, dy float64, c vec2, r float64) (rayPiece, bool) {
	ox, oy := -c.x, -c.y
	a := float64(dx*dx) + float64(dy*dy)
	if a == 0 {
		return rayPiece{}, false
	}
	b := float64(ox*dx) + float64(oy*dy)
	if b >= 0 {
		return rayPiece{}, false
	}
	disc := float64(b*b) - float64(a*(float64(ox*ox)+float64(oy*oy)-float64(r*r)))
	if disc <= 0 {
		return rayPiece{}, false
	}
	t := (-b - math.Sqrt(disc)) / a
	if t < 0 || t > 1 {
		return rayPiece{}, false
	}
	nx, ny := (ox+float64(dx*t))/r, (oy+float64(dy*t))/r
	return rayPiece{t: t, nx: nx, ny: ny, ok: true}, true
}

// contactPointAtSweep computes the world-space contact point between touching hulls ha and hb
// along unit normal (nx, ny) pointing from hb toward ha.
func contactPointAtSweep(ha, hb *hull, nx, ny float64) (float64, float64) {
	tx, ty := -ny, nx
	// Support of hb along +n.
	maxB := math.Inf(-1)
	for i := range hb.count {
		d := float64(hb.v[i].x*nx) + float64(hb.v[i].y*ny)
		if d > maxB {
			maxB = d
		}
	}
	bMinT, bMaxT := math.Inf(1), math.Inf(-1)
	bCount := 0
	var bRef vec2
	for i := range hb.count {
		d := float64(hb.v[i].x*nx) + float64(hb.v[i].y*ny)
		if d >= maxB-slideSupportTol {
			p := vec2{hb.v[i].x + float64(nx*hb.r), hb.v[i].y + float64(ny*hb.r)}
			pt := float64(p.x*tx) + float64(p.y*ty)
			if pt < bMinT {
				bMinT = pt
			}
			if pt > bMaxT {
				bMaxT = pt
			}
			bRef = p
			bCount++
		}
	}

	// Support of ha along -n.
	minA := math.Inf(1)
	for i := range ha.count {
		d := float64(ha.v[i].x*nx) + float64(ha.v[i].y*ny)
		if d < minA {
			minA = d
		}
	}
	aMinT, aMaxT := math.Inf(1), math.Inf(-1)
	aCount := 0
	var aRef vec2
	for i := range ha.count {
		d := float64(ha.v[i].x*nx) + float64(ha.v[i].y*ny)
		if d <= minA+slideSupportTol {
			p := vec2{ha.v[i].x - float64(nx*ha.r), ha.v[i].y - float64(ny*ha.r)}
			pt := float64(p.x*tx) + float64(p.y*ty)
			if pt < aMinT {
				aMinT = pt
			}
			if pt > aMaxT {
				aMaxT = pt
			}
			aRef = p
			aCount++
		}
	}

	if bCount == 1 && aCount == 1 {
		return float64(bRef.x+aRef.x) * 0.5, float64(bRef.y+aRef.y) * 0.5
	}
	if bCount == 1 {
		return bRef.x, bRef.y
	}
	if aCount == 1 {
		return aRef.x, aRef.y
	}
	lo := max(aMinT, bMinT)
	hi := min(aMaxT, bMaxT)
	midT := float64(lo+hi) * 0.5
	if lo > hi {
		midT = float64(aMinT+aMaxT) * 0.5
	}
	bSurfN := maxB + hb.r
	return float64(nx*bSurfN) + float64(tx*midT), float64(ny*bSurfN) + float64(ty*midT)
}

// checkFloorRest tests whether cur is resting flush (within restEps) on a floor-facing body,
// rigid body, or tile along -up, returning the floor normal and whether support was found.
func (w *World) checkFloorRest(
	body *Body,
	cur *hull,
	restEps float64,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (nx, ny float64, ok bool) {
	nx, ny, _, _, _, ok = w.checkFloorRestCarry(body, cur, restEps, cfg, grid, extraRigid, exclude)
	return nx, ny, ok
}

func (w *World) checkFloorRestCarry(
	body *Body,
	cur *hull,
	restEps float64,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (nx, ny, surfVX, surfVY float64, hitRigid *RigidBody, ok bool) {
	if cfg.mode == MotionFloating {
		return 0, 0, 0, 0, nil, false
	}
	dx := -float64(cfg.upX * restEps)
	dy := -float64(cfg.upY * restEps)
	dLen := detmath.Hypot(dx, dy)
	if dLen == 0 {
		return 0, 0, 0, 0, nil, false
	}
	probe := *cur
	if cfg.safeMargin > 0 {
		probe.r += cfg.safeMargin
	}
	hit := w.sweepAll(body, body.Layer, body.Mask, &probe, dx, dy, cfg, grid, extraRigid, exclude)
	if !hit.hit {
		return 0, 0, 0, 0, nil, false
	}
	if float64(hit.nx*cfg.upX)+float64(hit.ny*cfg.upY) >= cfg.cosFloor {
		return hit.nx, hit.ny, hit.surfVX, hit.surfVY, hit.rigid, true
	}
	return 0, 0, 0, 0, nil, false
}

func (w *World) checkFloorRestCompound(
	body *Body,
	children []compoundSlideChild,
	restEps float64,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (nx, ny float64, ok bool) {
	if cfg.mode == MotionFloating {
		return 0, 0, false
	}
	dx := -float64(cfg.upX * restEps)
	dy := -float64(cfg.upY * restEps)
	if detmath.Hypot(dx, dy) == 0 {
		return 0, 0, false
	}
	var best sweepHit
	for i := range children {
		probe := children[i].h
		if cfg.safeMargin > 0 {
			probe.r += cfg.safeMargin
		}
		cand := w.sweepAll(body, children[i].layer, children[i].mask, &probe, dx, dy, cfg, grid, extraRigid, exclude)
		if cand.hit && (!best.hit || cand.t < best.t) {
			best = cand
		}
	}
	if !best.hit {
		return 0, 0, false
	}
	if float64(best.nx*cfg.upX)+float64(best.ny*cfg.upY) >= cfg.cosFloor {
		return best.nx, best.ny, true
	}
	return 0, 0, false
}
