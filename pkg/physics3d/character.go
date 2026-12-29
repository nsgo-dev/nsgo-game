package physics3d

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

const (
	defaultMaxSlopeAngle   = float32(45 * math.Pi / 180)
	defaultStepHeight      = 0.35
	defaultFloorSnapLength = 0.35
	ceilingNormalDot       = -0.7
	contactSkin            = 1e-4
	resizeClearanceEps     = 1e-3
	crushDepthEps          = 1e-3
	crushOpposingDot       = -0.5
	maxDepenIters          = 8
	maxKinematicSubSteps   = 64
	// A sleeping GroundBody is woken again only when the contact point moves farther than weightPointSlack or the load changes by more than weightLoadSlack of itself.
	weightPointSlack = 0.01
	weightLoadSlack  = 0.01
)

// PlatformOnLeave controls how a CharacterController inherits the moving
// ground body's velocity when leaving it (by jumping or walking off).
type PlatformOnLeave int

const (
	// PlatformLeaveAddVelocity adds the full ground velocity at the contact
	// point to the character's velocity when leaving a moving ground body.
	// This is the default zero value.
	PlatformLeaveAddVelocity PlatformOnLeave = iota
	// PlatformLeaveAddUpwardVelocity adds the ground velocity when leaving a
	// moving ground body, clamping any downward (along -UpDirection) component to
	// zero so jumping or stepping off a descending platform is not pulled downward.
	PlatformLeaveAddUpwardVelocity
	// PlatformLeaveDoNothing drops the platform's velocity upon leaving.
	PlatformLeaveDoNothing
)

// SlideCollision describes a contact encountered during CharacterController.Move.
type SlideCollision struct {
	// Body is the hit Body, or nil when the contact came from a static
	// TriMeshCollider, HeightfieldCollider, or VoxelCollider.
	Body *Body
	// Point is the world-space contact point.
	Point Vec3
	// Normal is the outward unit surface normal pointing toward the character.
	Normal Vec3
	// Depth is the penetration depth at the moment of contact (0 for swept hits).
	Depth float32
	// Remainder is the remaining displacement vector at the moment of impact.
	Remainder Vec3
}

// CharacterController is a kinematic capsule collider that moves through a
// World with walkable slope sliding, automatic stair stepping, headroom checks,
// tangential wall sliding, moving-platform carry, kinematic push/crush
// resolution, mass-aware rigid-body interaction, fluid buoyancy, and
// configurable UpDirection.
//
// Pos is the world-space position of the bottom of the capsule (the character's
// feet along -UpDirection).
type CharacterController struct {
	// Pos is the world-space position of the bottom of the capsule (feet).
	Pos Vec3
	// Radius is the capsule radius.
	Radius float32
	// Height is the total height of the capsule (clamped to at least 2*Radius).
	Height float32
	// Mass is the character's mass in kilograms. It is 0 by default (including from NewCharacterController), which keeps the character massless: no Archimedes buoyancy in fluid areas, no downward weight on dynamic GroundBody floors, and no MaxPushForce-only pushing, while legacy PushForce > 0 still pushes as a kinematic infinite-mass pusher. Set it to a positive value to enable all three; buoyancy then floats the capsule when Mass is below FluidDensity times its volume (about 0.45 m^3 for radius 0.3 and height 1.8).
	Mass float32
	// UpDirection defines the upward unit direction for capsule orientation,
	// floor/wall/ceiling classification, jumping, and floor snapping.
	// NewCharacterController initializes it to (0, 1, 0); zero or non-finite
	// values default to (0, 1, 0).
	UpDirection Vec3
	// StepHeight is the maximum vertical step height climbed automatically.
	StepHeight float32
	// FloorSnapLength is the maximum distance along -UpDirection to snap back
	// onto walkable ground when moving across slopes or small drops while
	// grounded, independent of StepHeight. NewCharacterController initializes it
	// to 0.35; values <= 0 or non-finite disable floor snapping.
	FloorSnapLength float32
	// MaxSlopeAngle is the steepest walkable floor angle from horizontal, in
	// radians. Values <= 0 default to 45 degrees (pi/4).
	MaxSlopeAngle float32
	// FloorStopOnSlope prevents a standing character from sliding downhill on
	// walkable slopes when no tangential input is given. NewCharacterController
	// initializes it to true.
	FloorStopOnSlope bool
	// FloorConstantSpeed maintains constant surface speed when walking up or
	// down walkable slopes instead of slowing uphill and accelerating downhill.
	// NewCharacterController initializes it to true.
	FloorConstantSpeed bool
	// SlideOnCeiling allows rising motion to slide along sloped ceilings instead
	// of zeroing upward velocity immediately on contact. NewCharacterController
	// initializes it to true.
	SlideOnCeiling bool
	// Vel is the controller's velocity in units per second.
	Vel Vec3
	// Yaw is the character's facing angle in radians around UpDirection.
	// When ApplyPlatformYaw is true, Move adds GroundYawDelta to Yaw while
	// carried by a rotating ground body.
	Yaw float32
	// ApplyPlatformYaw controls whether Move adds a rotating ground body's
	// per-step yaw delta to Yaw. NewCharacterController initializes it to true.
	// Position carry around a rotating ground body always applies regardless of
	// this setting.
	ApplyPlatformYaw bool
	// PlatformOnLeave controls how the controller inherits GroundVelocity when
	// jumping or walking off a moving ground body.
	PlatformOnLeave PlatformOnLeave
	// Grounded reports whether the controller ended the last Move on walkable ground.
	Grounded bool
	// GroundNormal is the outward surface normal of the ground when Grounded is true.
	GroundNormal Vec3
	// GroundBody is the Body supporting the character when Grounded is true, or
	// nil when airborne or standing on a static collider without a Body
	// (TriMeshCollider, HeightfieldCollider, or VoxelCollider).
	GroundBody *Body
	// GroundVelocity is the world-space velocity of GroundBody at the contact
	// point during the last Move, or zero when airborne or on static geometry.
	GroundVelocity Vec3
	// GroundYawDelta is the yaw rotation in radians around UpDirection imparted
	// by the ground body during the last Move.
	GroundYawDelta float32
	// OnWall reports whether a non-walkable wall or steep slope was contacted.
	OnWall bool
	// OnCeiling reports whether a ceiling surface was contacted.
	OnCeiling bool
	// Crushed reports whether the capsule remained squeezed between opposing
	// surfaces with no valid depenetration during the last Move.
	Crushed bool
	// SubmergedFraction is the fraction of the capsule's bounds submerged in
	// overlapping fluid trigger areas after the last Move, in [0, 1].
	SubmergedFraction float32
	// InFluid reports whether the character overlapped any fluid trigger area
	// (SubmergedFraction > 0) after the last Move.
	InFluid bool
	// FluidVelocity is the resolved flow velocity of overlapping fluid trigger
	// areas from the last Move, or zero when not in fluid.
	FluidVelocity Vec3
	// IgnoreBodyID optionally ignores a body with this ID during movement queries.
	IgnoreBodyID int
	// Mask filters which body and static collider layers block the character
	// (0 defaults to LayerAll).
	Mask LayerMask
	// PushForce is the horizontal force cap in newtons the character applies to a dynamic body it walks into, so crates and barrels give way instead of acting as walls. When MaxPushForce is also positive, the smaller cap applies; when both are 0, dynamic bodies block the character like static ones.
	//
	// The controller is not a body in the World, so dynamic bodies do not collide with it on their own; to let them, add a kinematic body that follows Pos and set IgnoreBodyID to its ID (#546).
	PushForce float32
	// MaxPushForce caps the horizontal force in newtons applied to dynamic bodies walked into. When positive (with PushForce == 0 and Mass > 0), it enables mass- and velocity-aware contact-point pushing up to MaxPushForce newtons; when both PushForce and MaxPushForce are positive, min(PushForce, MaxPushForce) is used.
	MaxPushForce float32
	// GravityScale multiplies the effective gravity applied during Move.
	// NewCharacterController initializes it to 1; on a zero-initialized
	// CharacterController literal it defaults to 1 unless SetGravityScale(0) is called.
	GravityScale float32

	gravityScaleSet    bool
	pushes             []characterPush
	slideCols          []SlideCollision
	lastWorld          *World
	groundBodyPos      Vec3
	groundBodyRot      Quat
	hasGroundPose      bool
	lastGroundPointVel Vec3
	hasGroundPointVel  bool
	airCarryVel        Vec3
	kinematicPoses     map[int]kinematicPose

	// weightBody, weightPoint, and weightLoad record the ground weight last loaded onto a dynamic GroundBody, so a body that fell asleep under an unchanged load stays asleep.
	weightBody  *Body
	weightPoint Vec3
	weightLoad  float32

	// Reusable per-Move query scratch slices.
	sweepRawCands   []charOrderedCand
	sweepCandidates []bodyShapeCandidate
	sweepMeshTris   []Triangle
	sweepHFTris     []Triangle
	sweepVoxelCols  []*VoxelCollider
	overlapRawCands []charOrderedCand
	overlapOut      []overlapContact
}

type charOrderedCand struct {
	kind  bpKind
	order int32
	proxy *bpProxy
}

type kinematicPose struct {
	body *Body
	pos  Vec3
	rot  Quat
}

// characterPush is a dynamic body the character walked into during one Move,
// with the tangential wall normal facing the character and world-space contact point.
type characterPush struct {
	body   *Body
	normal Vec3
	point  Vec3
}

// notePush records that the character pressed against b, once per body per slide;
// from is where the current slide's pushes start in c.pushes.
func (c *CharacterController) notePush(b *Body, wallN, point Vec3, from int) {
	if b == nil || b.Static || b.Kinematic || b.InvMass == 0 || b.IsTrigger {
		return
	}
	for i := from; i < len(c.pushes); i++ {
		if c.pushes[i].body == b {
			return
		}
	}
	c.pushes = append(c.pushes, characterPush{body: b, normal: wallN, point: point})
}

func (c *CharacterController) recordSlideCollision(col SlideCollision, from int) {
	for i := from; i < len(c.slideCols); i++ {
		if c.slideCols[i].Body == col.Body && c.slideCols[i].Normal.Dot(col.Normal) > 0.999 {
			if col.Depth > c.slideCols[i].Depth {
				c.slideCols[i].Depth = col.Depth
				c.slideCols[i].Point = col.Point
			}
			return
		}
	}
	c.slideCols = append(c.slideCols, col)
}

func (c *CharacterController) effectiveMask() LayerMask {
	return effectiveLayer(c.Mask)
}

func (c *CharacterController) effectiveUp() Vec3 {
	if !isFiniteVec3(c.UpDirection) {
		return Vec3{Y: 1}
	}
	lenSq := c.UpDirection.LenSq()
	if !isFinite32(lenSq) || lenSq <= 1e-12 {
		return Vec3{Y: 1}
	}
	u := c.UpDirection.Norm()
	if !isFiniteVec3(u) || u.LenSq() <= 0.5 {
		return Vec3{Y: 1}
	}
	return u
}

func (c *CharacterController) effectiveMass() float32 {
	if !isFinite32(c.Mass) || c.Mass <= 0 {
		return 0
	}
	return c.Mass
}

func (c *CharacterController) effectiveInvMass() float64 {
	if m := c.effectiveMass(); m > 0 {
		return 1.0 / float64(m)
	}
	return 0
}

func (c *CharacterController) effectiveMaxPushForce() float32 {
	pf := c.PushForce
	if !isFinite32(pf) || pf <= 0 {
		pf = 0
	}
	mpf := c.MaxPushForce
	if !isFinite32(mpf) || mpf <= 0 {
		mpf = 0
	}
	if pf > 0 && mpf > 0 {
		return min(pf, mpf)
	}
	if mpf > 0 {
		if c.effectiveMass() <= 0 {
			return 0
		}
		return mpf
	}
	return pf
}

func (c *CharacterController) effectiveStepHeight() float32 {
	if !isFinite32(c.StepHeight) || c.StepHeight <= 0 {
		return 0
	}
	return c.StepHeight
}

func (c *CharacterController) effectiveFloorSnapLength() float32 {
	if !isFinite32(c.FloorSnapLength) || c.FloorSnapLength <= 0 {
		return 0
	}
	return c.FloorSnapLength
}

// NewCharacterController returns a CharacterController at pos with the given capsule radius and height, UpDirection (0, 1, 0), StepHeight of 0.35, FloorSnapLength of 0.35, 45-degree MaxSlopeAngle, and FloorStopOnSlope, FloorConstantSpeed, SlideOnCeiling, and ApplyPlatformYaw enabled. Mass stays 0, so the character gets no fluid buoyancy, puts no weight on dynamic floors, and pushes only through PushForce until the caller sets Mass.
func NewCharacterController(pos Vec3, radius, height float32) *CharacterController {
	if height < 2*radius {
		height = 2 * radius
	}
	return &CharacterController{
		Pos:                pos,
		Radius:             radius,
		Height:             height,
		UpDirection:        Vec3{Y: 1},
		StepHeight:         defaultStepHeight,
		FloorSnapLength:    defaultFloorSnapLength,
		MaxSlopeAngle:      defaultMaxSlopeAngle,
		FloorStopOnSlope:   true,
		FloorConstantSpeed: true,
		SlideOnCeiling:     true,
		ApplyPlatformYaw:   true,
		GravityScale:       1,
		gravityScaleSet:    true,
	}
}

// EffectiveGravity returns the scaled gravity acceleration acting on c in world,
// combining world.Gravity with any overlapping active trigger areas.
func (c *CharacterController) EffectiveGravity(world *World) Vec3 {
	if c == nil || world == nil || !isFinite32(c.Radius) || c.Radius <= 0 || !isFiniteVec3(c.Pos) {
		return Vec3{}
	}
	eff := world.evaluateShapeAreasForCharacter(c.Shape(), c.IgnoreBodyID, c.effectiveMask(), c.effectiveInvMass())
	return sanitizeVec3(eff.Gravity).Scale(c.EffectiveGravityScale())
}

// CanResize reports whether resizing the capsule at its current Pos (oriented
// along UpDirection) to (radius, height) clears all solid colliders in world
// matching Mask and excluding IgnoreBodyID. Non-positive or non-finite
// dimensions return false.
func (c *CharacterController) CanResize(world *World, radius, height float32) bool {
	if c == nil || !isFinite32(radius) || !isFinite32(height) || radius <= 0 || height <= 0 || !isFiniteVec3(c.Pos) {
		return false
	}
	minHeight := radius * 2
	if !isFinite32(minHeight) {
		return false
	}
	if height < minHeight {
		height = minHeight
	}
	if !isFinite32(height) {
		return false
	}
	cand := c.capsuleAtWithSize(c.Pos, radius, height, c.effectiveUp())
	if !isFiniteVec3(cand.A) || !isFiniteVec3(cand.B) {
		return false
	}
	if world == nil {
		return true
	}
	world.bp.syncDynamicBodies(world, nil)
	ct, _, hit := c.deepestOverlapCapsuleIgnoring(world, cand, nil)
	return !hit || ct.Depth <= resizeClearanceEps
}

// TryResize updates Radius and Height (clamping Height to at least 2*Radius)
// when CanResize confirms overhead and surrounding clearance in world. It
// returns true if resized, or false leaving Radius and Height unchanged.
func (c *CharacterController) TryResize(world *World, radius, height float32) bool {
	if !c.CanResize(world, radius, height) {
		return false
	}
	minHeight := radius * 2
	if height < minHeight {
		height = minHeight
	}
	c.Radius = radius
	c.Height = height
	return true
}

// Capsule returns the controller's world-space capsule at Pos.
func (c *CharacterController) Capsule() Capsule {
	return c.capsuleAt(c.Pos)
}

// Shape returns the controller's world-space Shape at Pos.
func (c *CharacterController) Shape() Shape {
	return CapsuleShape(c.Capsule())
}

func (c *CharacterController) capsuleAt(feet Vec3) Capsule {
	return c.capsuleAtWithSize(feet, c.Radius, c.Height, c.effectiveUp())
}

func (c *CharacterController) capsuleAtWithSize(feet Vec3, radius, height float32, up Vec3) Capsule {
	r := radius
	top := height - r
	if top < r {
		top = r
	}
	return Capsule{
		A:      feet.Add(up.Scale(r)),
		B:      feet.Add(up.Scale(top)),
		Radius: r,
	}
}

func (c *CharacterController) maxSlopeAngle() float32 {
	if !isFinite32(c.MaxSlopeAngle) || c.MaxSlopeAngle <= 0 {
		return defaultMaxSlopeAngle
	}
	const maxAllowed = float32(math.Pi/2 - 1e-4)
	if c.MaxSlopeAngle > maxAllowed {
		return maxAllowed
	}
	return c.MaxSlopeAngle
}

// MoveResult summarizes the outcome of a CharacterController.Move call.
type MoveResult struct {
	Pos               Vec3
	Grounded          bool
	GroundNormal      Vec3
	GroundBody        *Body
	GroundVelocity    Vec3
	GroundYawDelta    float32
	OnWall            bool
	OnCeiling         bool
	SteppedUp         bool
	Crushed           bool
	SubmergedFraction float32
	InFluid           bool
	FluidVelocity     Vec3
	SlideCollisions   []SlideCollision
}

// Move advances the character through world for dt.
//
// wishMove is the desired velocity in units per second: components orthogonal
// to UpDirection drive tangential movement, while a non-zero component along
// UpDirection sets velocity along UpDirection directly (such as for a jump) and
// zero lets effective gravity and buoyancy govern motion along UpDirection.
func (c *CharacterController) Move(world *World, wishMove Vec3, dt time.Duration) MoveResult {
	// A finite Height below 2*Radius (including 0) is clamped by capsuleAt, so only a non-finite Height is rejected.
	if world == nil || dt <= 0 || !isFinite32(c.Radius) || c.Radius <= 0 || !isFinite32(c.Height) || !isFiniteVec3(c.Pos) {
		return MoveResult{
			Pos:               c.Pos,
			Grounded:          c.Grounded,
			GroundNormal:      c.GroundNormal,
			GroundBody:        c.GroundBody,
			GroundVelocity:    c.GroundVelocity,
			GroundYawDelta:    c.GroundYawDelta,
			OnWall:            c.OnWall,
			OnCeiling:         c.OnCeiling,
			Crushed:           c.Crushed,
			SubmergedFraction: c.SubmergedFraction,
			InFluid:           c.InFluid,
			FluidVelocity:     c.FluidVelocity,
		}
	}

	dtSec := float32(dt.Seconds())
	if !isFinite32(dtSec) || dtSec <= 0 {
		return MoveResult{
			Pos:               c.Pos,
			Grounded:          c.Grounded,
			GroundNormal:      c.GroundNormal,
			GroundBody:        c.GroundBody,
			GroundVelocity:    c.GroundVelocity,
			GroundYawDelta:    c.GroundYawDelta,
			OnWall:            c.OnWall,
			OnCeiling:         c.OnCeiling,
			Crushed:           c.Crushed,
			SubmergedFraction: c.SubmergedFraction,
			InFluid:           c.InFluid,
			FluidVelocity:     c.FluidVelocity,
		}
	}

	if c.lastWorld != world {
		c.lastWorld = world
		c.hasGroundPose = false
		c.hasGroundPointVel = false
		c.lastGroundPointVel = Vec3{}
		c.releaseWeight()
		c.kinematicPoses = nil
	}

	wishMove = sanitizeVec3(wishMove)
	c.Vel = sanitizeVec3(c.Vel)
	c.airCarryVel = sanitizeVec3(c.airCarryVel)

	world.bp.syncDynamicBodies(world, nil)
	c.pushes = c.pushes[:0]
	c.slideCols = c.slideCols[:0]
	up := c.effectiveUp()
	maxSlope := c.maxSlopeAngle()
	minGroundDot := float32(detmath.Cos(float64(maxSlope)))

	wasGrounded := c.Grounded
	prevGroundNormal := c.GroundNormal
	prevGroundBody := c.GroundBody
	prevGroundVel := c.GroundVelocity
	hadPrevGroundPose := c.hasGroundPose
	prevGroundPos := c.groundBodyPos
	prevGroundRot := c.groundBodyRot
	hadPrevGroundPointVel := wasGrounded && c.hasGroundPointVel
	prevGroundPointVel := c.lastGroundPointVel
	if prevGroundBody != nil && !c.bodyInWorld(world, prevGroundBody) {
		prevGroundBody = nil
		hadPrevGroundPose = false
		hadPrevGroundPointVel = false
		c.hasGroundPose = false
		c.hasGroundPointVel = false
		c.lastGroundPointVel = Vec3{}
	}

	c.OnWall = false
	c.OnCeiling = false
	c.Crushed = false
	c.GroundYawDelta = 0
	steppedUp := false
	crushed := false

	wishUp := wishMove.Dot(up)
	wishTan := tangential(wishMove, up)
	velUp := c.Vel.Dot(up)
	jumping := wishUp > 0 || (wishUp == 0 && velUp > 0)

	// Step 1: Carry the character by its previous kinematic or dynamic ground
	// body before resolving collisions and applying wishMove.
	var stepGroundVel Vec3
	if wasGrounded && prevGroundBody != nil && isMovableBody(prevGroundBody) {
		carryDisp, yawDelta, gVel := c.groundBodyMotion(prevGroundBody, c.Pos, dtSec, up, hadPrevGroundPose, prevGroundPos, prevGroundRot)
		stepGroundVel = gVel
		if !jumping {
			if carryDisp.LenSq() > 1e-12 {
				c.applyCarryDisplacement(world, prevGroundBody, carryDisp, up, minGroundDot)
			}
			if yawDelta != 0 {
				c.GroundYawDelta = yawDelta
				if c.ApplyPlatformYaw {
					c.Yaw += yawDelta
				}
			}
		}
	}

	// Step 2: Push the character out of any kinematic bodies that moved into
	// the capsule since the last Move (sliding doors, walls, crushers, lifts).
	var skipIntrusionBody *Body
	if wasGrounded && prevGroundBody != nil {
		skipIntrusionBody = prevGroundBody
	}
	c.resolveKinematicIntrusions(world, skipIntrusionBody, up, minGroundDot)

	// Step 3: Clear any remaining overlap and detect crushing between opposing
	// surfaces. When jumping off a rising platform, skip walkable floor
	// depenetration against prevGroundBody here so the upward jump is not
	// double-boosted; post-move depenetration ensures the capsule still clears it.
	var skipWalkableDepen *Body
	if wasGrounded && jumping && prevGroundBody != nil {
		skipWalkableDepen = prevGroundBody
	}
	var preCrushed bool
	c.Pos, preCrushed = c.depenetrateAndCheckCrush(world, c.Pos, up, minGroundDot, skipWalkableDepen)
	crushed = crushed || preCrushed

	// Resolve area gravity, buoyancy, damping, and fluid drag at the character's current pose.
	areaEntries := world.collectActiveAreaTriggers()
	preEvalPos := c.Pos
	invMass := c.effectiveInvMass()
	eff := world.evaluateShapeAreasForCharacterWithEntries(areaEntries, c.Shape(), c.IgnoreBodyID, c.effectiveMask(), invMass)
	gScale := c.EffectiveGravityScale()
	effGravity := sanitizeVec3(eff.Gravity).Scale(gScale)
	effBuoyancy := sanitizeVec3(eff.BuoyancyAccel).Scale(gScale)
	netAccel := sanitizeVec3(effGravity.Add(effBuoyancy))

	// Prepare velocity for this tick, applying PlatformOnLeave when jumping off
	// a moving ground body.
	appliedLeaveVel := false
	var leaveVel Vec3
	if wasGrounded && jumping && prevGroundBody != nil {
		gVel := stepGroundVel
		if gVel.LenSq() == 0 {
			gVel = prevGroundVel
		}
		leaveVel = platformLeaveVelocity(gVel, c.PlatformOnLeave, up)
		c.airCarryVel = tangential(leaveVel, up)
		appliedLeaveVel = true
	} else if wasGrounded {
		c.airCarryVel = Vec3{}
	}

	prevNormUp := prevGroundNormal.Dot(up)
	onWalkableSlope := wasGrounded && !jumping && prevNormUp >= minGroundDot && prevNormUp < 0.9999
	passiveSlopeSlide := !c.FloorStopOnSlope && onWalkableSlope && wishTan.LenSq() == 0 && netAccel.Dot(prevGroundNormal) < 0

	var newVelTan Vec3
	if wishTan.LenSq() > 0 {
		newVelTan = wishTan.Add(c.airCarryVel)
	} else if passiveSlopeSlide || tangential(netAccel, up).LenSq() > 1e-12 || (eff.FluidLinearDrag > 0 && tangential(sanitizeVec3(eff.FluidVelocity), up).LenSq() > 1e-12) {
		newVelTan = tangential(c.Vel, up)
		if appliedLeaveVel {
			newVelTan = newVelTan.Add(c.airCarryVel)
		}
	} else {
		newVelTan = c.airCarryVel
	}

	var newVelUp float32
	if appliedLeaveVel {
		leaveUp := leaveVel.Dot(up)
		if wishUp > 0 {
			newVelUp = wishUp + leaveUp
		} else {
			newVelUp = c.Vel.Dot(up) + leaveUp
		}
	} else if wishUp != 0 {
		newVelUp = wishUp
	} else {
		newVelUp = c.Vel.Dot(up)
	}
	c.Vel = newVelTan.Add(up.Scale(newVelUp))

	c.Vel = c.Vel.Add(netAccel.Scale(dtSec))
	if passiveSlopeSlide {
		// Unrestrained walkable slope: add the slope normal reaction's tangential
		// component so gravity accelerates the character smoothly downhill.
		slopePush := tangential(prevGroundNormal.Scale(-netAccel.Dot(prevGroundNormal)), up)
		c.Vel = c.Vel.Add(slopePush.Scale(dtSec))
	}
	if isFinite32(eff.FluidLinearDrag) && eff.FluidLinearDrag > 0 {
		factor := 1 / (1 + float32(eff.FluidLinearDrag*dtSec))
		fVel := sanitizeVec3(eff.FluidVelocity)
		c.Vel = fVel.Add(c.Vel.Sub(fVel).Scale(factor))
		c.airCarryVel = c.airCarryVel.Scale(factor)
	}
	if eff.HasLinearDamping && isFinite32(eff.LinearDamping) && eff.LinearDamping > 0 {
		factor := 1 / (1 + float32(eff.LinearDamping*dtSec))
		c.Vel = c.Vel.Scale(factor)
		c.airCarryVel = c.airCarryVel.Scale(factor)
	}
	velUp = c.Vel.Dot(up)
	netAccelUp := netAccel.Dot(up)
	if wasGrounded && !jumping && velUp < 0 && netAccelUp < 0 {
		// Prevent unbounded downward velocity accumulation while walking on ground.
		c.Vel = c.Vel.Add(up.Scale(float32(netAccelUp*dtSec) - velUp))
	}

	preSlideVel := c.Vel

	// Phase 1: Tangential move with walkable-slope gliding and stair step-up.
	horizDisp := tangential(c.Vel, up).Scale(dtSec)
	horizDist := horizDisp.Len()
	startPos := c.Pos
	horizGrounded := false
	var groundPoint Vec3
	hasGroundPoint := false

	if horizDist > 1e-6 {
		moveDisp := horizDisp
		// When grounded on a walkable slope, align the move with the slope plane
		// according to FloorConstantSpeed.
		if onWalkableSlope && !passiveSlopeSlide {
			slopeDot := horizDisp.Dot(prevGroundNormal)
			if c.FloorConstantSpeed {
				s := -slopeDot / prevNormUp
				moveDisp = horizDisp.Add(up.Scale(s)).Norm().Scale(horizDist)
			} else if slopeDot < 0 {
				moveDisp = projectOnPlane(horizDisp, prevGroundNormal)
			}
		}

		normalPushesStart := len(c.pushes)
		normalColsStart := len(c.slideCols)
		normalRes := c.slideHorizontal(world, startPos, moveDisp, up, minGroundDot, nil)
		// Pushes and slide collisions recorded so far belong to the plain slide;
		// the step-up probe appends its own after them, and only the path Move
		// commits keeps its entries, so a body the probe merely touched, or one
		// the character steps onto, is not shoved (#546).
		normalPushes := len(c.pushes)
		normalCols := len(c.slideCols)

		// Attempt automatic stair step-up when blocked by a wall while grounded.
		didStep := false
		stepHeight := c.effectiveStepHeight()
		if normalRes.hitWall && stepHeight > 0 && (wasGrounded || normalRes.hitGround) && !jumping {
			normalHoriz := tangential(normalRes.pos.Sub(startPos), up)
			if stepPos, landNormal, landBody, landPoint, ok := c.tryStepUp(world, startPos, horizDisp, normalHoriz.LenSq(), stepHeight, up, minGroundDot); ok {
				c.pushes = append(c.pushes[:normalPushesStart], c.pushes[normalPushes:]...)
				c.slideCols = append(c.slideCols[:normalColsStart], c.slideCols[normalCols:]...)
				c.recordSlideCollision(SlideCollision{
					Body:   landBody,
					Point:  landPoint,
					Normal: landNormal,
				}, normalColsStart)
				c.Pos = stepPos
				steppedUp = true
				didStep = true
				c.Grounded = true
				c.GroundNormal = landNormal
				c.GroundBody = landBody
				groundPoint = landPoint
				hasGroundPoint = true
				if curUp := c.Vel.Dot(up); curUp < 0 {
					c.Vel = c.Vel.Sub(up.Scale(curUp))
				}
			}
		}

		if !didStep {
			c.pushes = c.pushes[:normalPushes]
			c.slideCols = c.slideCols[:normalCols]
			c.Pos = normalRes.pos
			c.OnWall = c.OnWall || normalRes.hitWall
			c.OnCeiling = c.OnCeiling || normalRes.hitCeiling
			if normalRes.hitWall && !wasGrounded && c.airCarryVel.LenSq() > 0 && normalRes.wallNormal.LenSq() > 0 {
				if c.airCarryVel.Dot(normalRes.wallNormal) < 0 {
					c.airCarryVel = tangential(projectOnPlane(c.airCarryVel, normalRes.wallNormal), up)
				}
			}
			if normalRes.hitGround {
				horizGrounded = true
			}
		}
	}

	// Phase 2: Vertical motion along UpDirection (jump/buoyancy/gravity/steep-slope slide)
	// and independent FloorSnapLength snapping.
	velUp = c.Vel.Dot(up)
	if steppedUp {
		// Step-up already landed cleanly on a verified walkable tread.
	} else if velUp > 0 {
		// Rising (e.g., jumping or buoyant lift).
		rem := up.Scale(velUp * dtSec)
		c.Grounded = false
		c.GroundNormal = Vec3{}
		c.GroundBody = nil
		maxIters := 1
		if c.SlideOnCeiling {
			maxIters = 3
		}
		for iter := 0; iter < maxIters; iter++ {
			if rem.LenSq() <= 1e-12 {
				break
			}
			hit := c.sweepCapsuleHit(world, c.Pos, rem, nil)
			moved := hit.pos.Sub(c.Pos)
			c.Pos = hit.pos
			if !hit.hit {
				break
			}
			c.recordSlideCollision(SlideCollision{
				Body:      hit.body,
				Point:     hit.point,
				Normal:    hit.normal,
				Remainder: rem.Sub(moved),
			}, 0)
			hitUp := hit.normal.Dot(up)
			if hitUp <= ceilingNormalDot {
				c.OnCeiling = true
			} else {
				c.OnWall = true
			}
			if !c.SlideOnCeiling || hitUp <= -0.9999 {
				if curUp := c.Vel.Dot(up); curUp > 0 {
					c.Vel = c.Vel.Sub(up.Scale(curUp))
				}
				break
			}
			curUp := c.Vel.Dot(up)
			if c.Vel.Dot(hit.normal) < 0 {
				c.Vel = projectOnPlane(c.Vel, hit.normal)
			}
			if curUp > 0 || c.airCarryVel.LenSq() > 1e-12 {
				carryVel := c.airCarryVel.Add(up.Scale(curUp))
				if carryVel.Dot(hit.normal) < 0 {
					c.airCarryVel = tangential(projectOnPlane(carryVel, hit.normal), up)
				}
			}
			leftover := rem.Sub(moved)
			rem = projectOnPlane(leftover, hit.normal)
			if rem.Dot(up) <= 1e-7 && tangential(rem, up).LenSq() <= 1e-12 {
				break
			}
		}
	} else {
		// Falling or maintaining contact with walkable ground/slopes.
		snapped := false
		if snapDist := c.effectiveFloorSnapLength(); wasGrounded && !jumping && snapDist > 0 {
			snapPos := c.Pos
			snapRem := up.Scale(-snapDist)
			for snapIter := 0; snapIter < 2; snapIter++ {
				if snapRem.LenSq() <= 1e-12 {
					break
				}
				snapHit := c.sweepCapsuleHit(world, snapPos, snapRem, nil)
				moved := snapHit.pos.Sub(snapPos)
				snapPos = snapHit.pos
				if !snapHit.hit {
					break
				}
				if snapHit.normal.Dot(up) >= minGroundDot {
					c.Pos = snapPos
					c.Grounded = true
					c.GroundNormal = snapHit.normal
					c.GroundBody = snapHit.body
					groundPoint = snapHit.point
					hasGroundPoint = true
					if curUp := c.Vel.Dot(up); curUp < 0 {
						c.Vel = c.Vel.Sub(up.Scale(curUp))
					}
					c.recordSlideCollision(SlideCollision{
						Body:   snapHit.body,
						Point:  snapHit.point,
						Normal: snapHit.normal,
					}, 0)
					snapped = true
					break
				}
				// Stepping down off a sharp corner can hit a steep corner normal on
				// the rounded bottom hemisphere; slide off the corner within the
				// remaining snap budget to reach the lower walkable tread.
				leftover := snapRem.Sub(moved)
				snapRem = projectOnPlane(leftover, snapHit.normal)
				if snapRem.Dot(up) >= -1e-6 {
					break
				}
			}
		}

		if !snapped {
			gravDisp := up.Scale(velUp * dtSec)
			vertPoint, vertHasPoint := c.slideVertical(world, gravDisp, dtSec, up, minGroundDot, netAccelUp)
			if c.Grounded && vertHasPoint {
				groundPoint = vertPoint
				hasGroundPoint = true
			}
			if !c.Grounded && horizGrounded {
				// Keep ground contact if we just moved onto a walkable surface
				// and the downward sweep did not hit anything lower.
				if probeHit := c.sweepCapsuleHit(world, c.Pos, up.Scale(-0.02), nil); probeHit.hit && probeHit.normal.Dot(up) >= minGroundDot {
					c.Pos = probeHit.pos
					c.Grounded = true
					c.GroundNormal = probeHit.normal
					c.GroundBody = probeHit.body
					groundPoint = probeHit.point
					hasGroundPoint = true
					if curUp := c.Vel.Dot(up); curUp < 0 {
						c.Vel = c.Vel.Sub(up.Scale(curUp))
					}
					c.recordSlideCollision(SlideCollision{
						Body:   probeHit.body,
						Point:  probeHit.point,
						Normal: probeHit.normal,
					}, 0)
				}
			}
		}
	}

	// Post-move depenetration when jumping off a moving ground body (ensures a
	// fast rising platform still clears the capsule under PlatformLeaveDoNothing).
	if skipWalkableDepen != nil {
		var postCrushed bool
		c.Pos, postCrushed = c.depenetrateAndCheckCrush(world, c.Pos, up, minGroundDot, nil)
		crushed = crushed || postCrushed
	}

	// Apply PlatformOnLeave when walking off a moving ground body.
	if wasGrounded && !c.Grounded && !appliedLeaveVel && prevGroundBody != nil {
		gVel := stepGroundVel
		if gVel.LenSq() == 0 {
			gVel = prevGroundVel
		}
		leaveVel := platformLeaveVelocity(gVel, c.PlatformOnLeave, up)
		c.airCarryVel = tangential(leaveVel, up)
		c.Vel = c.Vel.Add(leaveVel)
	}
	if c.Grounded {
		c.airCarryVel = Vec3{}
	}

	// Compute GroundVelocity at the final contact point and record poses for the
	// next Move call.
	if c.Grounded && c.GroundBody != nil {
		pt := c.Pos
		if hasGroundPoint {
			pt = groundPoint
		}
		usePrev := c.GroundBody == prevGroundBody && hadPrevGroundPose
		c.GroundVelocity = c.groundBodyVelocityAt(c.GroundBody, pt, dtSec, usePrev, prevGroundPos, prevGroundRot)
		c.groundBodyPos = c.GroundBody.Pos
		c.groundBodyRot = normalizedQuat(c.GroundBody.Rot)
		c.hasGroundPose = true
	} else {
		c.GroundBody = nil
		c.GroundVelocity = Vec3{}
		c.hasGroundPose = false
	}

	c.Crushed = crushed
	c.recordKinematicPoses(world)

	// Re-evaluate final fluid immersion state at the committed pose.
	finalEff := eff
	if len(areaEntries) > 0 && c.Pos != preEvalPos {
		finalEff = world.evaluateShapeAreasForCharacterWithEntries(areaEntries, c.Shape(), c.IgnoreBodyID, c.effectiveMask(), invMass)
	}
	subFrac := finalEff.SubmergedFraction
	if !isFinite32(subFrac) || subFrac < 0 {
		subFrac = 0
	} else if subFrac > 1 {
		subFrac = 1
	}
	c.SubmergedFraction = subFrac
	c.InFluid = subFrac > 0
	if c.InFluid {
		c.FluidVelocity = sanitizeVec3(finalEff.FluidVelocity)
	} else {
		c.FluidVelocity = Vec3{}
	}

	// Apply mass- and velocity-aware contact-point push impulses onto dynamic
	// bodies walked into, and coupled downward weight onto any dynamic supporting floor.
	c.applyWallPushes(preSlideVel, dtSec)
	c.applyGroundWeight(netAccel, groundPoint, hasGroundPoint, prevGroundBody, hadPrevGroundPointVel, prevGroundPointVel, dtSec)
	clear(c.pushes)
	c.pushes = c.pushes[:0]

	var slideCollisions []SlideCollision
	if len(c.slideCols) > 0 {
		slideCollisions = slices.Clone(c.slideCols)
		clear(c.slideCols)
		c.slideCols = c.slideCols[:0]
	}

	return MoveResult{
		Pos:               c.Pos,
		Grounded:          c.Grounded,
		GroundNormal:      c.GroundNormal,
		GroundBody:        c.GroundBody,
		GroundVelocity:    c.GroundVelocity,
		GroundYawDelta:    c.GroundYawDelta,
		OnWall:            c.OnWall,
		OnCeiling:         c.OnCeiling,
		SteppedUp:         steppedUp,
		Crushed:           c.Crushed,
		SubmergedFraction: c.SubmergedFraction,
		InFluid:           c.InFluid,
		FluidVelocity:     c.FluidVelocity,
		SlideCollisions:   slideCollisions,
	}
}

func (c *CharacterController) applyWallPushes(charVel Vec3, dtSec float32) {
	maxForce := c.effectiveMaxPushForce()
	if maxForce <= 0 || len(c.pushes) == 0 {
		return
	}
	maxImpulse := maxForce * dtSec
	if !isFinite32(maxImpulse) || maxImpulse <= 0 {
		return
	}
	charInvMass := float32(c.effectiveInvMass())

	for _, push := range c.pushes {
		b := push.body
		if b == nil || b.Static || b.Kinematic || !isFinite32(b.InvMass) || b.InvMass <= 0 || b.IsTrigger {
			continue
		}
		pushDir := push.normal.Neg()
		if !isFiniteVec3(pushDir) || pushDir.LenSq() <= 1e-12 {
			continue
		}
		pushDir = pushDir.Norm()

		pt := push.point
		if !isFiniteVec3(pt) {
			pt = b.WorldCenterOfMass()
		}
		r := pt.Sub(b.WorldCenterOfMass())
		vChar := charVel.Dot(pushDir)
		vBody := pointVel(b, r).Dot(pushDir)
		relSpeed := vChar - vBody
		if !isFinite32(relSpeed) || relSpeed <= 0 {
			continue
		}

		// Effective inverse mass along pushDir at the world contact point.
		kBody := activeLinearInvMassAlong(b, pushDir)
		if !b.allAngularLocked() {
			rCrossN := r.Cross(pushDir)
			invI := b.WorldInvInertiaTensor()
			angTerm := invI.MulVec(rCrossN).Cross(r).Dot(pushDir)
			if isFinite32(angTerm) && angTerm > 0 {
				kBody += angTerm
			}
		}
		kTotal := kBody + charInvMass
		if !isFinite32(kTotal) || kTotal <= 1e-12 {
			continue
		}

		j := min(relSpeed/kTotal, maxImpulse)
		if !isFinite32(j) || j <= 0 {
			continue
		}
		impulse := pushDir.Scale(j)
		if isFiniteVec3(impulse) {
			b.ApplyImpulseAtPoint(impulse, pt)
		}
	}
}

// releaseWeight forgets the ground weight last loaded onto weightBody and wakes that body if it fell asleep under the load, so it can respond to the load going away.
func (c *CharacterController) releaseWeight() {
	if c.weightBody != nil && c.weightBody.Sleeping {
		c.weightBody.Wake()
	}
	c.weightBody = nil
}

func (c *CharacterController) applyGroundWeight(netAccel, groundPoint Vec3, hasGroundPoint bool, prevGroundBody *Body, hadPrevGroundPointVel bool, prevGroundPointVel Vec3, dtSec float32) {
	b := c.GroundBody
	if !c.Grounded || b == nil || b.Static || b.Kinematic || !isFinite32(b.InvMass) || b.InvMass <= 0 || b.IsTrigger {
		c.hasGroundPointVel = false
		c.lastGroundPointVel = Vec3{}
		c.releaseWeight()
		return
	}
	pt := c.Pos
	if hasGroundPoint && isFiniteVec3(groundPoint) {
		pt = groundPoint
	}
	r := pt.Sub(b.WorldCenterOfMass())
	m := c.effectiveMass()
	if m <= 0 || !isFiniteVec3(c.GroundNormal) || c.GroundNormal.LenSq() <= 1e-12 {
		c.lastGroundPointVel = pointVel(b, r)
		c.hasGroundPointVel = true
		c.releaseWeight()
		return
	}
	downMag := -netAccel.Dot(c.GroundNormal)
	if !isFinite32(downMag) || downMag <= 0 {
		c.lastGroundPointVel = pointVel(b, r)
		c.hasGroundPointVel = true
		c.releaseWeight()
		return
	}
	load := float32(m * downMag)
	if b.Sleeping && c.weightBody == b && pt.Sub(c.weightPoint).LenSq() <= weightPointSlack*weightPointSlack && abs32(load-c.weightLoad) <= weightLoadSlack*c.weightLoad {
		// The body fell asleep already carrying this load; loading it again would wake it on every Move.
		c.lastGroundPointVel = pointVel(b, r)
		c.hasGroundPointVel = true
		return
	}
	if c.weightBody != b {
		c.releaseWeight()
	}
	c.weightBody = b
	c.weightPoint = pt
	c.weightLoad = load
	downDir := c.GroundNormal.Neg()
	curDownVel := pointVel(b, r).Dot(downDir)
	prevDownVel := float32(0)
	if hadPrevGroundPointVel && prevGroundBody == b {
		prevDownVel = prevGroundPointVel.Dot(downDir)
	}
	relDownVel := prevDownVel + float32(downMag*dtSec) - curDownVel
	if isFinite32(relDownVel) && relDownVel > 0 {
		kBody := activeLinearInvMassAlong(b, downDir)
		if !b.allAngularLocked() {
			rCrossN := r.Cross(downDir)
			invI := b.WorldInvInertiaTensor()
			angTerm := invI.MulVec(rCrossN).Cross(r).Dot(downDir)
			if isFinite32(angTerm) && angTerm > 0 {
				kBody += angTerm
			}
		}
		kTotal := kBody + float32(c.effectiveInvMass())
		if isFinite32(kTotal) && kTotal > 1e-12 {
			maxWeightImpulse := float32(m*downMag) * dtSec
			j := min(maxWeightImpulse, relDownVel/kTotal)
			if isFinite32(j) && j > 0 {
				impulse := downDir.Scale(j)
				if isFiniteVec3(impulse) {
					if b.Sleeping {
						b.ApplyImpulseAtPoint(impulse, pt)
					} else {
						// A sustained load is not a disturbance: ApplyImpulseAtPoint would reset the sleep timer and keep the body awake under a standing character forever.
						b.Vel = b.Vel.Add(maskLinearVec(impulse, b.AllowedDOFs).Scale(b.InvMass))
						b.applyAngularImpulseWorld(r.Cross(impulse))
					}
				}
			}
		}
	}
	c.lastGroundPointVel = pointVel(b, r)
	c.hasGroundPointVel = true
}

type slideResult struct {
	pos        Vec3
	hitGround  bool
	hitWall    bool
	wallNormal Vec3
	hitCeiling bool
}

// slideHorizontal moves from startPos by disp, gliding up walkable slopes and
// sliding tangentially along walls and steep slopes without gaining height on
// non-walkable surfaces.
func (c *CharacterController) slideHorizontal(world *World, startPos, disp, up Vec3, minGroundDot float32, ignoreBody *Body) slideResult {
	res := slideResult{pos: startPos}
	pushFrom := len(c.pushes)
	colFrom := len(c.slideCols)
	totalLen := disp.Len()
	if totalLen <= 1e-7 {
		return res
	}

	maxStep := max(c.Radius*0.25, 0.02)
	steps := int(math.Ceil(float64(totalLen / maxStep)))
	if steps < 1 {
		steps = 1
	}
	stepDisp := disp.Scale(1 / float32(steps))

	for s := 0; s < steps; s++ {
		rem := stepDisp
		for iter := 0; iter < 4; iter++ {
			if rem.LenSq() <= 1e-12 {
				break
			}
			candPos := res.pos.Add(rem)
			contact, body, ok := c.deepestOverlapBodyIgnoring(world, candPos, ignoreBody)
			if !ok {
				res.pos = candPos
				break
			}

			n := contact.Normal
			c.recordSlideCollision(SlideCollision{
				Body:      body,
				Point:     contact.Point,
				Normal:    n,
				Depth:     contact.Depth,
				Remainder: rem,
			}, colFrom)
			nUp := n.Dot(up)
			if nUp >= minGroundDot {
				// Walkable floor or ramp: separate along the surface normal and
				// continue sliding along the plane.
				res.pos = candPos.Add(n.Scale(contact.Depth + contactSkin))
				res.hitGround = true
				rem = projectOnPlane(rem, n)
			} else if nUp <= ceilingNormalDot {
				res.pos = candPos.Add(n.Scale(contact.Depth + contactSkin))
				res.hitCeiling = true
				if c.SlideOnCeiling {
					rem = projectOnPlane(rem, n)
				} else {
					rem = Vec3{}
				}
			} else {
				// Vertical wall or steep slope (> MaxSlopeAngle): push back
				// purely tangentially so horizontal movement never climbs a
				// steep slope, and slide tangentially along the wall.
				res.hitWall = true
				wallN := tangential(n, up).Norm()
				if wallN.LenSq() == 0 {
					res.pos = candPos.Add(n.Scale(contact.Depth + contactSkin))
					break
				}
				res.wallNormal = wallN
				c.notePush(body, wallN, contact.Point, pushFrom)
				denom := wallN.Dot(n)
				push := contact.Depth + contactSkin
				if denom > 0.1 {
					push = (contact.Depth + contactSkin) / denom
				}
				res.pos = candPos.Add(wallN.Scale(push))
				// Slide remaining tangential displacement along wallN.
				horizRem := tangential(rem, up)
				rem = projectOnPlane(horizRem, wallN)
			}
		}
		res.pos = c.depenetrateHorizontalIgnoring(world, res.pos, up, minGroundDot, ignoreBody)
	}

	return res
}

// tryStepUp attempts to climb a stair up to stepHeight from startPos along
// horizDisp, verifying headroom, greater tangential progress than the blocked
// move, and a walkable landing surface.
func (c *CharacterController) tryStepUp(world *World, startPos, horizDisp Vec3, normalDistSq, stepHeight float32, up Vec3, minGroundDot float32) (Vec3, Vec3, *Body, Vec3, bool) {
	// 1. Check headroom by sweeping straight along up by stepHeight.
	upHit := c.sweepCapsuleHit(world, startPos, up.Scale(stepHeight), nil)
	actualUp := upHit.pos.Sub(startPos).Dot(up)
	if actualUp <= 1e-3 {
		return Vec3{}, Vec3{}, nil, Vec3{}, false
	}

	// 2. Advance tangentially at the raised height.
	fwdRes := c.slideHorizontal(world, upHit.pos, horizDisp, up, minGroundDot, nil)
	stepHoriz := tangential(fwdRes.pos.Sub(startPos), up)
	if stepHoriz.LenSq() <= normalDistSq+1e-6 {
		return Vec3{}, Vec3{}, nil, Vec3{}, false
	}

	// 3. Sweep back down along -up to land on the step tread.
	landHit := c.sweepCapsuleHit(world, fwdRes.pos, up.Scale(-(actualUp + 0.02)), nil)
	if !landHit.hit {
		return Vec3{}, Vec3{}, nil, Vec3{}, false
	}
	landPos := landHit.pos
	landUp := landPos.Sub(startPos).Dot(up)
	if landUp > stepHeight+1e-3 || landUp < -0.02 {
		return Vec3{}, Vec3{}, nil, Vec3{}, false
	}

	// Verify the landing surface is truly walkable (not a steep slope).
	// A rounded capsule touching a flat stair corner can report an angled corner
	// normal even though the step tread itself is flat, so when landNormal is
	// angled we probe the tread directly ahead with a downward ray.
	groundNormal := landHit.normal
	groundBody := landHit.body
	groundPoint := landHit.point
	if groundNormal.Dot(up) < minGroundDot {
		horizDir := tangential(horizDisp, up).Norm()
		rayStart := fwdRes.pos.Add(horizDir.Scale(c.Radius)).Add(up.Scale(0.01))
		rayEnd := rayStart.Sub(up.Scale(actualUp + 0.06))
		rayHit, ok := c.raycastFirst(world, rayStart, rayEnd)
		if !ok || rayHit.T <= 0 || rayHit.Normal.Dot(up) < minGroundDot || rayHit.Point.Sub(startPos).Dot(up) > stepHeight+1e-3 {
			return Vec3{}, Vec3{}, nil, Vec3{}, false
		}
		groundNormal = rayHit.Normal
		groundBody = rayHit.Body
		groundPoint = rayHit.Point
	}

	if _, overlap := c.deepestOverlap(world, landPos); overlap {
		landPos = c.depenetrate(world, landPos)
		if _, still := c.deepestOverlap(world, landPos); still {
			return Vec3{}, Vec3{}, nil, Vec3{}, false
		}
	}

	return landPos, groundNormal, groundBody, groundPoint, true
}

func (c *CharacterController) raycastFirst(world *World, from, to Vec3) (RaycastHit, bool) {
	delta := to.Sub(from)
	maxDist := delta.Len()
	if maxDist <= 0 {
		return RaycastHit{}, false
	}
	ray := Ray{Origin: from, Dir: delta, MaxDist: maxDist}
	slab, ok := newRaySlab(from, delta)
	if !ok {
		return RaycastHit{}, false
	}
	world.bp.ensureInit(world)
	mask := c.effectiveMask()
	var best RaycastHit
	var bestKind bpKind
	var bestOrder int32
	bestChild := -1
	found := false
	consider := func(h RaycastHit, kind bpKind, order int32, child int) {
		if !found || h.T < best.T || (h.T == best.T && (kind < bestKind || (kind == bestKind && (order < bestOrder || (order == bestOrder && child < bestChild))))) {
			best = h
			bestKind = kind
			bestOrder = order
			bestChild = child
			found = true
		}
	}

	limit := maxDist + max(float32(1e-4), float32(maxDist*1e-5))
	world.bp.raycastOrdered(&slab, limit, func(p *bpProxy, curMax float32) (float32, bool) {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if b.ID == c.IgnoreBodyID || b.IsTrigger {
				return curMax, true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := p.worldShape
				for ci, child := range ws.Children {
					if child.Trigger || (child.EffectiveLayer(b.Layer)&mask) == 0 {
						continue
					}
					if h, hit := RaycastShape(ray, child.LocalShape()); hit {
						h.Body = b
						h.ChildIndex = ci
						consider(h, bpKindBody, p.order, ci)
						next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
						if next < curMax {
							curMax = next
						}
					}
				}
				return curMax, true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return curMax, true
			}
			if h, hit := RaycastShape(ray, p.worldShape); hit {
				h.Body = b
				h.ChildIndex = -1
				consider(h, bpKindBody, p.order, -1)
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if (effectiveLayer(tm.Layer) & mask) == 0 {
				return curMax, true
			}
			if h, hit := tm.Raycast(ray); hit {
				h.TriMesh = tm
				h.ChildIndex = -1
				consider(h, bpKindTriMesh, p.order, -1)
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if (effectiveLayer(hf.Layer) & mask) == 0 {
				return curMax, true
			}
			if h, hit := hf.Raycast(ray); hit {
				h.Heightfield = hf
				h.ChildIndex = -1
				consider(h, bpKindHeightfield, p.order, -1)
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		}
		return curMax, true
	})

	const voxelKind bpKind = 4
	for i, vc := range world.voxels {
		if (effectiveLayer(vc.Layer) & mask) == 0 {
			continue
		}
		if h, hit := vc.Raycast(ray); hit {
			h.Voxel = vc
			h.ChildIndex = -1
			consider(h, voxelKind, int32(i), -1)
		}
	}
	return best, found
}

// slideVertical moves along a downward gravity displacement along -up, landing
// cleanly on walkable ground or sliding downhill on slopes steeper than MaxSlopeAngle.
func (c *CharacterController) slideVertical(world *World, disp Vec3, dtSec float32, up Vec3, minGroundDot, netAccelUp float32) (Vec3, bool) {
	rem := disp
	c.Grounded = false
	c.GroundNormal = Vec3{}
	c.GroundBody = nil

	for iter := 0; iter < 3; iter++ {
		if rem.LenSq() <= 1e-12 {
			break
		}
		hit := c.sweepCapsuleHit(world, c.Pos, rem, nil)
		moved := hit.pos.Sub(c.Pos)
		c.Pos = hit.pos
		if !hit.hit {
			break
		}

		hitNormal := hit.normal
		c.recordSlideCollision(SlideCollision{
			Body:      hit.body,
			Point:     hit.point,
			Normal:    hitNormal,
			Remainder: rem.Sub(moved),
		}, 0)
		normUp := hitNormal.Dot(up)
		if normUp >= minGroundDot {
			c.Grounded = true
			c.GroundNormal = hitNormal
			c.GroundBody = hit.body
			if curUp := c.Vel.Dot(up); curUp < 0 {
				c.Vel = c.Vel.Sub(up.Scale(curUp))
			}
			return hit.point, true
		}
		if normUp <= ceilingNormalDot {
			c.OnCeiling = true
		} else {
			c.OnWall = true
		}

		// Steep slope (0 < normUp < minGroundDot): slide downhill along the
		// plane's steepest-descent direction with exact inclined-plane gravity
		// acceleration (g_slope_up = g_up * sin^2(theta)).
		velUp := c.Vel.Dot(up)
		if normUp > 1e-4 && velUp < 0 {
			down := up.Neg()
			downhill := down.Sub(hitNormal.Scale(down.Dot(hitNormal))).Norm()
			downhillUp := downhill.Dot(up)
			if downhillUp < -1e-4 {
				sinSq := 1 - float32(normUp*normUp)
				var newVelUp float32
				if moved.LenSq() > 1e-6 {
					// Initial impact from free-fall: project vertical velocity onto slope once.
					newVelUp = velUp * sinSq
				} else {
					// Already sliding on the slope: cancel only the normal component of
					// this tick's gravity so velocity accelerates smoothly downhill.
					newVelUp = velUp - float32(float32(float32(netAccelUp*normUp)*normUp)*dtSec)
				}
				c.Vel = c.Vel.Add(up.Scale(newVelUp - velUp))
				remFrac := float32(1)
				if totalLen := rem.Len(); totalLen > 1e-6 {
					remFrac = clamp32(1-moved.Len()/totalLen, 0, 1)
				}
				speedAlongSlope := newVelUp / downhillUp // positive downhill speed
				rem = downhill.Scale(speedAlongSlope * dtSec * remFrac)
				continue
			}
		}

		leftover := rem.Sub(moved)
		rem = projectOnPlane(leftover, hitNormal)
		if remUp := rem.Dot(up); remUp > 0 {
			rem = rem.Sub(up.Scale(remUp))
		}
	}
	return Vec3{}, false
}

type sweepHit struct {
	pos    Vec3
	normal Vec3
	point  Vec3
	body   *Body
	hit    bool
}

type bodyShapeCandidate struct {
	body  *Body
	shape Shape
}

// sweepCapsuleHit sweeps the controller capsule from startPos to startPos + delta,
// stopping at the first contact whose normal opposes delta.
func (c *CharacterController) sweepCapsuleHit(world *World, startPos, delta Vec3, ignoreBody *Body) sweepHit {
	dist := delta.Len()
	if dist <= 1e-7 {
		return sweepHit{pos: startPos}
	}
	dir := delta.Scale(1 / dist)

	// Build a swept broadphase AABB to filter candidate bodies once.
	b0 := CapsuleShape(c.capsuleAt(startPos)).Bounds()
	b1 := CapsuleShape(c.capsuleAt(startPos.Add(delta))).Bounds()
	pad := Vec3{X: 1e-3, Y: 1e-3, Z: 1e-3}
	sweptBounds := BoxFromMinMax(
		Vec3{X: min(b0.Min().X, b1.Min().X), Y: min(b0.Min().Y, b1.Min().Y), Z: min(b0.Min().Z, b1.Min().Z)}.Sub(pad),
		Vec3{X: max(b0.Max().X, b1.Max().X), Y: max(b0.Max().Y, b1.Max().Y), Z: max(b0.Max().Z, b1.Max().Z)}.Add(pad),
	)

	mask := c.effectiveMask()
	world.bp.ensureInit(world)
	rawCands := c.sweepRawCands[:0]
	world.bp.queryAABB(sweptBounds, func(p *bpProxy) bool {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if b == ignoreBody || b.ID == c.IgnoreBodyID || b.IsTrigger {
				return true
			}
			if b.Shape.Kind != ShapeCompound && (effectiveLayer(b.Layer)&mask) == 0 {
				return true
			}
			if aabbOverlap(sweptBounds, p.worldBounds) {
				rawCands = append(rawCands, charOrderedCand{kind: bpKindBody, order: p.order, proxy: p})
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if (effectiveLayer(tm.Layer)&mask) == 0 || !aabbOverlap(sweptBounds, tm.Bounds) {
				return true
			}
			rawCands = append(rawCands, charOrderedCand{kind: bpKindTriMesh, order: p.order, proxy: p})
		case bpKindHeightfield:
			hf := p.heightfield
			if (effectiveLayer(hf.Layer)&mask) == 0 || !aabbOverlap(sweptBounds, hf.Bounds) {
				return true
			}
			rawCands = append(rawCands, charOrderedCand{kind: bpKindHeightfield, order: p.order, proxy: p})
		}
		return true
	})
	if len(rawCands) > 1 {
		slices.SortFunc(rawCands, func(a, b charOrderedCand) int {
			if a.kind != b.kind {
				return cmp.Compare(a.kind, b.kind)
			}
			return cmp.Compare(a.order, b.order)
		})
	}
	candidates := c.sweepCandidates[:0]
	meshTris := c.sweepMeshTris[:0]
	hfTris := c.sweepHFTris[:0]
	for _, rc := range rawCands {
		switch rc.kind {
		case bpKindBody:
			b := rc.proxy.body
			if b.Shape.Kind == ShapeCompound {
				ws := rc.proxy.worldShape
				for _, child := range ws.Children {
					if child.Trigger || (child.EffectiveLayer(b.Layer)&mask) == 0 {
						continue
					}
					cs := child.LocalShape()
					if aabbOverlap(sweptBounds, cs.Bounds()) {
						candidates = append(candidates, bodyShapeCandidate{body: b, shape: cs})
					}
				}
				continue
			}
			candidates = append(candidates, bodyShapeCandidate{body: b, shape: rc.proxy.worldShape})
		case bpKindTriMesh:
			rc.proxy.triMesh.QueryTriangles(sweptBounds, func(tri Triangle) {
				if aabbOverlap(sweptBounds, tri.Bounds()) {
					meshTris = append(meshTris, tri)
				}
			})
		case bpKindHeightfield:
			rc.proxy.heightfield.QueryTriangles(sweptBounds, func(tri Triangle) {
				if aabbOverlap(sweptBounds, tri.Bounds()) {
					hfTris = append(hfTris, tri)
				}
			})
		}
	}
	clear(rawCands)
	c.sweepRawCands = rawCands[:0]

	voxelCols := c.sweepVoxelCols[:0]
	for _, vc := range world.voxels {
		if (effectiveLayer(vc.Layer) & mask) == 0 {
			continue
		}
		voxelCols = append(voxelCols, vc)
	}
	defer func() {
		clear(candidates)
		c.sweepCandidates = candidates[:0]
		c.sweepMeshTris = meshTris[:0]
		c.sweepHFTris = hfTris[:0]
		clear(voxelCols)
		c.sweepVoxelCols = voxelCols[:0]
	}()
	if len(candidates) == 0 && len(meshTris) == 0 && len(hfTris) == 0 && len(voxelCols) == 0 {
		return sweepHit{pos: startPos.Add(delta)}
	}

	testOpposing := func(pos Vec3) (Contact, *Body, bool) {
		cap := c.capsuleAt(pos)
		capShape := CapsuleShape(cap)
		var best Contact
		var bestBody *Body
		found := false
		consider := func(ct Contact, b *Body) {
			if !ct.Hit {
				return
			}
			// Only block the sweep with surfaces facing against the motion.
			if ct.Normal.Dot(dir) >= -1e-4 {
				return
			}
			if !found || ct.Depth > best.Depth {
				best = ct
				bestBody = b
				found = true
			}
		}
		for _, cand := range candidates {
			consider(testShapesSolid(capShape, cand.shape), cand.body)
		}
		for _, tri := range meshTris {
			consider(TestCapsuleTriangle(cap, tri), nil)
		}
		for _, tri := range hfTris {
			consider(testShapeHeightfieldTriangle(capShape, tri), nil)
		}
		for _, vc := range voxelCols {
			vc.forEachContact(capShape, func(_, _, _ int, ct Contact) {
				consider(ct, nil)
			})
		}
		return best, bestBody, found
	}

	maxStep := max(c.Radius*0.25, 0.02)
	steps := int(math.Ceil(float64(dist / maxStep)))
	if steps < 1 {
		steps = 1
	}

	tPrev := float32(0)
	for i := 1; i <= steps; i++ {
		tCur := float32(i) / float32(steps)
		pos := startPos.Add(delta.Scale(tCur))
		if ct, body, hit := testOpposing(pos); hit {
			lo, hi := tPrev, tCur
			bestContact := ct
			bestBody := body
			for b := 0; b < 8; b++ {
				mid := (lo + hi) * 0.5
				if mct, mbody, mhit := testOpposing(startPos.Add(delta.Scale(mid))); mhit {
					hi = mid
					bestContact = mct
					bestBody = mbody
				} else {
					lo = mid
				}
			}
			return sweepHit{
				pos:    startPos.Add(delta.Scale(lo)),
				normal: bestContact.Normal,
				point:  bestContact.Point,
				body:   bestBody,
				hit:    true,
			}
		}
		tPrev = tCur
	}

	return sweepHit{pos: startPos.Add(delta)}
}

func (c *CharacterController) deepestOverlap(world *World, pos Vec3) (Contact, bool) {
	ct, _, ok := c.deepestOverlapBodyIgnoring(world, pos, nil)
	return ct, ok
}

// deepestOverlapBodyIgnoring returns the deepest contact at pos and the body it
// came from (or nil for a triangle mesh, heightfield, or voxel collider),
// optionally skipping ignoreBody.
func (c *CharacterController) deepestOverlapBodyIgnoring(world *World, pos Vec3, ignoreBody *Body) (Contact, *Body, bool) {
	return c.deepestOverlapCapsuleIgnoring(world, c.capsuleAt(pos), ignoreBody)
}

func (c *CharacterController) deepestOverlapCapsuleIgnoring(world *World, cap Capsule, ignoreBody *Body) (Contact, *Body, bool) {
	capShape := CapsuleShape(cap)
	capBounds := capShape.Bounds()
	mask := c.effectiveMask()
	world.bp.ensureInit(world)
	var best Contact
	var bestBody *Body
	var bestKind bpKind
	var bestOrder int32
	bestChild := -1
	found := false
	consider := func(ct Contact, body *Body, kind bpKind, order int32, child int) {
		if !found || ct.Depth > best.Depth || (ct.Depth == best.Depth && (kind < bestKind || (kind == bestKind && (order < bestOrder || (order == bestOrder && child < bestChild))))) {
			best = ct
			bestBody = body
			bestKind = kind
			bestOrder = order
			bestChild = child
			found = true
		}
	}

	world.bp.queryAABB(capBounds, func(p *bpProxy) bool {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if b == ignoreBody || b.ID == c.IgnoreBodyID || b.IsTrigger {
				return true
			}
			if !aabbOverlap(capBounds, p.worldBounds) {
				return true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := p.worldShape
				for ci, child := range ws.Children {
					if child.Trigger || (child.EffectiveLayer(b.Layer)&mask) == 0 {
						continue
					}
					cs := child.LocalShape()
					if !aabbOverlap(capBounds, cs.Bounds()) {
						continue
					}
					if ct := testShapesSolid(capShape, cs); ct.Hit {
						consider(ct, b, bpKindBody, p.order, ci)
					}
				}
				return true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return true
			}
			if ct := TestShapes(capShape, p.worldShape); ct.Hit {
				consider(ct, b, bpKindBody, p.order, -1)
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if (effectiveLayer(tm.Layer) & mask) == 0 {
				return true
			}
			if !aabbOverlap(capBounds, tm.Bounds) {
				return true
			}
			if ct := tm.TestShape(capShape); ct.Hit {
				consider(ct, nil, bpKindTriMesh, p.order, -1)
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if (effectiveLayer(hf.Layer) & mask) == 0 {
				return true
			}
			if !aabbOverlap(capBounds, hf.Bounds) {
				return true
			}
			if ct := hf.TestShape(capShape); ct.Hit {
				consider(ct, nil, bpKindHeightfield, p.order, -1)
			}
		}
		return true
	})

	const voxelKind bpKind = 4
	for i, vc := range world.voxels {
		if (effectiveLayer(vc.Layer) & mask) == 0 {
			continue
		}
		if ct := vc.TestShape(capShape); ct.Hit {
			consider(ct, nil, voxelKind, int32(i), -1)
		}
	}
	return best, bestBody, found
}

type overlapContact struct {
	contact Contact
	body    *Body
}

func (c *CharacterController) collectOverlaps(world *World, pos, up Vec3, skipWalkableBody *Body, minGroundDot float32) []overlapContact {
	capShape := CapsuleShape(c.capsuleAt(pos))
	capBounds := capShape.Bounds()
	mask := c.effectiveMask()
	world.bp.ensureInit(world)

	rawCands := c.overlapRawCands[:0]
	world.bp.queryAABB(capBounds, func(p *bpProxy) bool {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if b.ID == c.IgnoreBodyID || b.IsTrigger {
				return true
			}
			if !aabbOverlap(capBounds, p.worldBounds) {
				return true
			}
			if b.Shape.Kind != ShapeCompound && (effectiveLayer(b.Layer)&mask) == 0 {
				return true
			}
			rawCands = append(rawCands, charOrderedCand{kind: bpKindBody, order: p.order, proxy: p})
		case bpKindTriMesh:
			tm := p.triMesh
			if (effectiveLayer(tm.Layer)&mask) == 0 || !aabbOverlap(capBounds, tm.Bounds) {
				return true
			}
			rawCands = append(rawCands, charOrderedCand{kind: bpKindTriMesh, order: p.order, proxy: p})
		case bpKindHeightfield:
			hf := p.heightfield
			if (effectiveLayer(hf.Layer)&mask) == 0 || !aabbOverlap(capBounds, hf.Bounds) {
				return true
			}
			rawCands = append(rawCands, charOrderedCand{kind: bpKindHeightfield, order: p.order, proxy: p})
		}
		return true
	})
	if len(rawCands) > 1 {
		slices.SortFunc(rawCands, func(a, b charOrderedCand) int {
			if a.kind != b.kind {
				return cmp.Compare(a.kind, b.kind)
			}
			return cmp.Compare(a.order, b.order)
		})
	}

	out := c.overlapOut[:0]
	for _, rc := range rawCands {
		switch rc.kind {
		case bpKindBody:
			b := rc.proxy.body
			if b.Shape.Kind == ShapeCompound {
				ws := rc.proxy.worldShape
				for _, child := range ws.Children {
					if child.Trigger || (child.EffectiveLayer(b.Layer)&mask) == 0 {
						continue
					}
					cs := child.LocalShape()
					if !aabbOverlap(capBounds, cs.Bounds()) {
						continue
					}
					if ct := testShapesSolid(capShape, cs); ct.Hit {
						if b == skipWalkableBody && ct.Normal.Dot(up) >= minGroundDot {
							continue
						}
						out = append(out, overlapContact{contact: ct, body: b})
					}
				}
				continue
			}
			if ct := TestShapes(capShape, rc.proxy.worldShape); ct.Hit {
				if b == skipWalkableBody && ct.Normal.Dot(up) >= minGroundDot {
					continue
				}
				out = append(out, overlapContact{contact: ct, body: b})
			}
		case bpKindTriMesh:
			if ct := rc.proxy.triMesh.TestShape(capShape); ct.Hit {
				out = append(out, overlapContact{contact: ct})
			}
		case bpKindHeightfield:
			if ct := rc.proxy.heightfield.TestShape(capShape); ct.Hit {
				out = append(out, overlapContact{contact: ct})
			}
		}
	}
	clear(rawCands)
	c.overlapRawCands = rawCands[:0]
	for _, vc := range world.voxels {
		if (effectiveLayer(vc.Layer) & mask) == 0 {
			continue
		}
		if ct := vc.TestShape(capShape); ct.Hit {
			out = append(out, overlapContact{contact: ct})
		}
	}
	c.overlapOut = out
	return out
}

func (c *CharacterController) depenetrate(world *World, pos Vec3) Vec3 {
	for iter := 0; iter < 4; iter++ {
		ct, ok := c.deepestOverlap(world, pos)
		if !ok || ct.Depth <= 1e-6 {
			break
		}
		pos = pos.Add(ct.Normal.Scale(ct.Depth + contactSkin))
	}
	return pos
}

func (c *CharacterController) depenetrateAndCheckCrush(world *World, pos, up Vec3, minGroundDot float32, skipWalkableBody *Body) (Vec3, bool) {
	type seenNormal struct {
		normal  Vec3
		movable bool
	}
	var seen []seenNormal
	addSeen := func(n Vec3, movable bool) {
		for i := range seen {
			if seen[i].normal.Dot(n) > 0.999 {
				if movable {
					seen[i].movable = true
				}
				return
			}
		}
		seen = append(seen, seenNormal{normal: n, movable: movable})
	}

	prevPos := pos
	var prevNormal Vec3
	hasPrevNormal := false
	for iter := 0; iter < maxDepenIters; iter++ {
		overlaps := c.collectOverlaps(world, pos, up, skipWalkableBody, minGroundDot)
		if len(overlaps) == 0 {
			return pos, false
		}
		bestIdx := 0
		for i := range overlaps {
			if overlaps[i].contact.Depth > crushDepthEps {
				addSeen(overlaps[i].contact.Normal, isMovableBody(overlaps[i].body))
			}
			if overlaps[i].contact.Depth > overlaps[bestIdx].contact.Depth {
				bestIdx = i
			}
		}
		best := overlaps[bestIdx].contact
		if best.Depth <= 1e-6 {
			return pos, false
		}
		prevPos = pos
		push := best.Normal.Scale(best.Depth + contactSkin)
		if hasPrevNormal {
			dot := best.Normal.Dot(prevNormal)
			if dot < -0.1 && dot > -0.9 {
				// Exact 2-plane wedge escape: move perpendicular to prevNormal
				// while clearing best.Normal in a single step instead of oscillating.
				t := projectOnPlane(best.Normal, prevNormal)
				if tLenSq := t.LenSq(); tLenSq > 0.15 {
					push = t.Scale((best.Depth + contactSkin) / tLenSq)
				}
			}
		}
		pos = pos.Add(push)
		prevNormal = best.Normal
		hasPrevNormal = true
	}

	// Re-check residual overlaps after exhausting depenetration iterations.
	rem := c.collectOverlaps(world, pos, up, skipWalkableBody, minGroundDot)
	maxDepth := float32(0)
	for _, ov := range rem {
		if ov.contact.Depth > maxDepth {
			maxDepth = ov.contact.Depth
		}
		if ov.contact.Depth > crushDepthEps {
			addSeen(ov.contact.Normal, isMovableBody(ov.body))
		}
	}
	if maxDepth <= crushDepthEps {
		return pos, false
	}

	crushed := false
	for i := 0; i < len(seen) && !crushed; i++ {
		for j := i + 1; j < len(seen); j++ {
			if (seen[i].movable || seen[j].movable) && seen[i].normal.Dot(seen[j].normal) < crushOpposingDot {
				crushed = true
				break
			}
		}
	}
	if crushed {
		// Leave the capsule centered between the opposing surfaces rather than
		// oscillating onto one side.
		mid := pos.Add(prevPos).Scale(0.5)
		midOverlaps := c.collectOverlaps(world, mid, up, skipWalkableBody, minGroundDot)
		midMax := float32(0)
		for _, ov := range midOverlaps {
			if ov.contact.Depth > midMax {
				midMax = ov.contact.Depth
			}
		}
		if midMax <= maxDepth {
			pos = mid
		}
	}
	return pos, crushed
}

func (c *CharacterController) depenetrateHorizontalIgnoring(world *World, pos, up Vec3, minGroundDot float32, ignoreBody *Body) Vec3 {
	for iter := 0; iter < 4; iter++ {
		ct, _, ok := c.deepestOverlapBodyIgnoring(world, pos, ignoreBody)
		if !ok || ct.Depth <= 1e-6 {
			break
		}
		n := ct.Normal
		nUp := n.Dot(up)
		if nUp >= minGroundDot || nUp <= ceilingNormalDot {
			pos = pos.Add(n.Scale(ct.Depth + contactSkin))
		} else {
			wallN := tangential(n, up).Norm()
			if wallN.LenSq() == 0 {
				pos = pos.Add(n.Scale(ct.Depth + contactSkin))
			} else {
				denom := wallN.Dot(n)
				push := ct.Depth + contactSkin
				if denom > 0.1 {
					push = (ct.Depth + contactSkin) / denom
				}
				pos = pos.Add(wallN.Scale(push))
			}
		}
	}
	return pos
}

func (c *CharacterController) bodyInWorld(world *World, target *Body) bool {
	if target == nil || target.ID == c.IgnoreBodyID || target.IsTrigger {
		return false
	}
	if (effectiveLayer(target.Layer) & c.effectiveMask()) == 0 {
		return false
	}
	for _, b := range world.bodies {
		if b == target {
			return true
		}
	}
	return false
}

func (c *CharacterController) groundBodyMotion(b *Body, contactPoint Vec3, dtSec float32, up Vec3, hadPrev bool, prevPos Vec3, prevRot Quat) (disp Vec3, yawDelta float32, vel Vec3) {
	if b == nil || !isMovableBody(b) {
		return Vec3{}, 0, Vec3{}
	}
	curPos := b.Pos
	curRot := normalizedQuat(b.Rot)

	if !hadPrev {
		if kp, ok := c.kinematicPoses[b.ID]; ok && kp.body == b {
			prevPos = kp.pos
			prevRot = kp.rot
			hadPrev = true
		}
	}

	if hadPrev && (curPos != prevPos || curRot != prevRot) {
		deltaRot := curRot.Mul(prevRot.Conjugate()).Norm()
		rPrev := contactPoint.Sub(prevPos)
		targetPos := curPos.Add(deltaRot.RotateVec(rPrev))
		disp = targetPos.Sub(contactPoint)
		yawDelta = quatTwistAroundAxis(deltaRot, up)
		if !b.Kinematic {
			vel = pointVel(b, targetPos.Sub(curPos))
		} else {
			linVel := curPos.Sub(prevPos).Scale(1 / dtSec)
			axis, angle := deltaRot.ToAxisAngle()
			angVel := axis.Scale(angle / dtSec)
			vel = linVel.Add(angVel.Cross(targetPos.Sub(curPos)))
		}
		return disp, yawDelta, vel
	}

	// Fallback for stationary conveyor-style kinematic bodies driven solely by
	// Vel/AngVel, or dynamic bodies whose velocity is non-zero before World.Step.
	if b.Vel.LenSq() > 0 || b.AngVel.LenSq() > 0 {
		r := contactPoint.Sub(curPos)
		vel = pointVel(b, r)
		if b.Kinematic {
			if b.AngVel.LenSq() > 1e-12 {
				dq := IntegrateQuat(QuatIdentity(), b.AngVel, dtSec)
				yawDelta = quatTwistAroundAxis(dq, up)
				disp = b.Vel.Scale(dtSec).Add(dq.RotateVec(r).Sub(r))
			} else {
				disp = b.Vel.Scale(dtSec)
			}
		}
		return disp, yawDelta, vel
	}
	return Vec3{}, 0, Vec3{}
}

func (c *CharacterController) groundBodyVelocityAt(b *Body, contactPoint Vec3, dtSec float32, usePrev bool, prevPos Vec3, prevRot Quat) Vec3 {
	if b == nil || !isMovableBody(b) {
		return Vec3{}
	}
	if !b.Kinematic {
		return pointVel(b, contactPoint.Sub(b.Pos))
	}
	curPos := b.Pos
	curRot := normalizedQuat(b.Rot)
	if !usePrev {
		if kp, ok := c.kinematicPoses[b.ID]; ok && kp.body == b {
			prevPos = kp.pos
			prevRot = kp.rot
			usePrev = true
		}
	}
	if usePrev && (curPos != prevPos || curRot != prevRot) {
		deltaRot := curRot.Mul(prevRot.Conjugate()).Norm()
		linVel := curPos.Sub(prevPos).Scale(1 / dtSec)
		axis, angle := deltaRot.ToAxisAngle()
		angVel := axis.Scale(angle / dtSec)
		return linVel.Add(angVel.Cross(contactPoint.Sub(curPos)))
	}
	if b.Vel.LenSq() > 0 || b.AngVel.LenSq() > 0 {
		return pointVel(b, contactPoint.Sub(curPos))
	}
	return Vec3{}
}

func (c *CharacterController) applyCarryDisplacement(world *World, groundBody *Body, disp, up Vec3, minGroundDot float32) {
	// Fast path: unobstructed straight carry with zero splitting error.
	direct := c.sweepCapsuleHit(world, c.Pos, disp, groundBody)
	if !direct.hit {
		c.Pos = direct.pos
		return
	}

	// Obstructed carry: resolve tangential and vertical components cleanly
	// against non-ground obstacles so walls scrape and ceilings stop the lift.
	dispUp := disp.Dot(up)
	horiz := tangential(disp, up)
	vert := up.Scale(dispUp)
	doVert := func() {
		if abs32(dispUp) <= 1e-7 {
			return
		}
		vh := c.sweepCapsuleHit(world, c.Pos, vert, groundBody)
		c.Pos = vh.pos
		if vh.hit {
			c.recordSlideCollision(SlideCollision{
				Body:   vh.body,
				Point:  vh.point,
				Normal: vh.normal,
			}, 0)
			vUp := vh.normal.Dot(up)
			if vUp <= ceilingNormalDot {
				c.OnCeiling = true
			} else if vUp < minGroundDot {
				c.OnWall = true
			}
		}
	}
	doHoriz := func() {
		if horiz.LenSq() <= 1e-12 {
			return
		}
		hRes := c.slideHorizontal(world, c.Pos, horiz, up, minGroundDot, groundBody)
		c.Pos = hRes.pos
		c.OnWall = c.OnWall || hRes.hitWall
		c.OnCeiling = c.OnCeiling || hRes.hitCeiling
	}
	if dispUp > 0 {
		doVert()
		doHoriz()
	} else {
		doHoriz()
		doVert()
	}
}

func (c *CharacterController) resolveKinematicIntrusions(world *World, skipBody *Body, up Vec3, minGroundDot float32) {
	if len(c.kinematicPoses) == 0 {
		return
	}
	mask := c.effectiveMask()
	stepSize := max(c.Radius*0.35, 0.02)
	pad := Vec3{X: 1e-3, Y: 1e-3, Z: 1e-3}

	for _, b := range world.bodies {
		if !b.Kinematic || b == skipBody || b.ID == c.IgnoreBodyID || b.IsTrigger {
			continue
		}
		if b.Shape.Kind != ShapeCompound && (effectiveLayer(b.Layer)&mask) == 0 {
			continue
		}
		prev, ok := c.kinematicPoses[b.ID]
		if !ok || prev.body != b {
			continue
		}
		curPos := b.Pos
		curRot := normalizedQuat(b.Rot)
		if curPos == prev.pos && curRot == prev.rot {
			continue
		}

		// Swept AABB broadphase reject.
		b0 := b.Shape.Transformed(prev.pos, prev.rot).Bounds()
		b1 := b.WorldShape().Bounds()
		swept := BoxFromMinMax(
			Vec3{X: min(b0.Min().X, b1.Min().X), Y: min(b0.Min().Y, b1.Min().Y), Z: min(b0.Min().Z, b1.Min().Z)}.Sub(pad),
			Vec3{X: max(b0.Max().X, b1.Max().X), Y: max(b0.Max().Y, b1.Max().Y), Z: max(b0.Max().Z, b1.Max().Z)}.Add(pad),
		)
		if !aabbOverlap(swept, CapsuleShape(c.capsuleAt(c.Pos)).Bounds()) {
			continue
		}

		linDist := curPos.Sub(prev.pos).Len()
		angDist := float32(prev.rot.AngleTo(curRot) * maxShapeExtent(b.Shape))
		travel := linDist + angDist
		steps := int(math.Ceil(float64(travel / stepSize)))
		if steps < 1 {
			steps = 1
		}
		if steps > maxKinematicSubSteps {
			steps = maxKinematicSubSteps
		}

		for s := 1; s <= steps; s++ {
			t := float32(s) / float32(steps)
			posT := lerpVec3(prev.pos, curPos, t)
			rotT := prev.rot.Slerp(curRot, t)
			shapeT := b.Shape.Transformed(posT, rotT)

			capShape := CapsuleShape(c.capsuleAt(c.Pos))
			var ct Contact
			if b.Shape.Kind == ShapeCompound {
				for _, child := range shapeT.Children {
					if child.Trigger || (child.EffectiveLayer(b.Layer)&mask) == 0 {
						continue
					}
					if cHit := testShapesSolid(capShape, child.LocalShape()); cHit.Hit && (!ct.Hit || cHit.Depth > ct.Depth) {
						ct = cHit
					}
				}
			} else {
				ct = TestShapes(capShape, shapeT)
			}
			if !ct.Hit || ct.Depth <= 1e-6 {
				continue
			}
			c.recordSlideCollision(SlideCollision{
				Body:   b,
				Point:  ct.Point,
				Normal: ct.Normal,
				Depth:  ct.Depth,
			}, 0)
			ctUp := ct.Normal.Dot(up)
			if ctUp <= ceilingNormalDot {
				c.OnCeiling = true
			} else if ctUp < minGroundDot {
				c.OnWall = true
			}

			push := ct.Normal.Scale(ct.Depth + contactSkin)
			target := c.Pos.Add(push)
			hit := c.sweepCapsuleHit(world, c.Pos, push, b)
			c.Pos = hit.pos
			if hit.hit {
				c.recordSlideCollision(SlideCollision{
					Body:   hit.body,
					Point:  hit.point,
					Normal: hit.normal,
				}, 0)
				hitUp := hit.normal.Dot(up)
				if hitUp <= ceilingNormalDot {
					c.OnCeiling = true
				} else if hitUp < minGroundDot {
					c.OnWall = true
				}
				// If the obstructing surface is angled (not head-on opposing),
				// slide along its plane by the exact distance needed to clear ct.Normal.
				if dot := hit.normal.Dot(ct.Normal); dot > -0.9 {
					rem := target.Sub(hit.pos)
					remDepth := rem.Dot(ct.Normal)
					t := projectOnPlane(ct.Normal, hit.normal)
					if remDepth > 1e-6 && t.LenSq() > 0.15 {
						escape := t.Scale(remDepth / t.LenSq())
						sHit := c.sweepCapsuleHit(world, c.Pos, escape, b)
						c.Pos = sHit.pos
					}
				}
			}
		}
	}
}

func (c *CharacterController) recordKinematicPoses(world *World) {
	if c.kinematicPoses == nil {
		hasAny := false
		for _, b := range world.bodies {
			if b.Kinematic {
				hasAny = true
				break
			}
		}
		if !hasAny {
			return
		}
		c.kinematicPoses = make(map[int]kinematicPose)
	}
	// Rebuild deterministically (no map iteration) if stale entries accumulate.
	if len(c.kinematicPoses) > len(world.bodies)*2+8 {
		c.kinematicPoses = make(map[int]kinematicPose, len(world.bodies))
	}
	for _, b := range world.bodies {
		if !b.Kinematic {
			continue
		}
		c.kinematicPoses[b.ID] = kinematicPose{
			body: b,
			pos:  b.Pos,
			rot:  normalizedQuat(b.Rot),
		}
	}
}

func isMovableBody(b *Body) bool {
	return b != nil && (b.Kinematic || !b.Static)
}

func platformLeaveVelocity(groundVel Vec3, mode PlatformOnLeave, up Vec3) Vec3 {
	switch mode {
	case PlatformLeaveDoNothing:
		return Vec3{}
	case PlatformLeaveAddUpwardVelocity:
		if d := groundVel.Dot(up); d < 0 {
			groundVel = groundVel.Sub(up.Scale(d))
		}
		return groundVel
	default:
		return groundVel
	}
}

func quatTwistAroundAxis(dq Quat, axis Vec3) float32 {
	u := normalizedQuat(dq)
	if u.W < 0 {
		u = Quat{X: -u.X, Y: -u.Y, Z: -u.Z, W: -u.W}
	}
	proj := Vec3{X: u.X, Y: u.Y, Z: u.Z}.Dot(axis)
	if abs32(proj) <= 1e-8 && abs32(u.W) <= 1e-8 {
		return 0
	}
	return float32(2 * detmath.Atan2(float64(proj), float64(u.W)))
}

func maxShapeExtent(s Shape) float32 {
	switch s.Kind {
	case ShapeBox:
		return s.Box.Center.Len() + s.Box.HalfExtents.Len()
	case ShapeSphere:
		return s.Sphere.Center.Len() + s.Sphere.Radius
	case ShapeCapsule:
		return max(s.Capsule.A.Len(), s.Capsule.B.Len()) + s.Capsule.Radius
	case ShapeConvexHull, ShapeCylinder, ShapeTaperedCapsule, ShapeTaperedCylinder, ShapeTriMesh, ShapeCompound:
		b := s.Bounds()
		return b.Center.Len() + b.HalfExtents.Len()
	default:
		return 0
	}
}

func projectOnPlane(v, n Vec3) Vec3 {
	return v.Sub(n.Scale(v.Dot(n)))
}

func tangential(v, up Vec3) Vec3 {
	return v.Sub(up.Scale(v.Dot(up)))
}

func isFiniteVec3(v Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

func sanitizeVec3(v Vec3) Vec3 {
	if !isFinite32(v.X) {
		v.X = 0
	}
	if !isFinite32(v.Y) {
		v.Y = 0
	}
	if !isFinite32(v.Z) {
		v.Z = 0
	}
	return v
}
