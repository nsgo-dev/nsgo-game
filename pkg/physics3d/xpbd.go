package physics3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

const (
	// DefaultSoftSubsteps is the default number of XPBD substeps per SoftWorld.Step.
	DefaultSoftSubsteps = 8
	// DefaultSoftIterations is the default number of constraint solver iterations per substep.
	DefaultSoftIterations = 6
)

// Particle is a 3D point mass simulated by SoftWorld using Extended Position-Based Dynamics (XPBD).
// Set Pinned to true or InvMass to 0 to fix a particle in place. Zero Layer or Mask values
// default to LayerAll.
type Particle struct {
	Pos         Vec3
	PrevPos     Vec3
	Wind        Vec3 // Extra acceleration for this particle in addition to SoftWorld.Wind.
	Vel         Vec3
	Damping     float32 // Extra linear damping per second for this particle in addition to SoftWorld.Damping.
	InvMass     float32
	Radius      float32
	Friction    float32
	Restitution float32
	Pinned      bool
	Layer       LayerMask
	Mask        LayerMask

	force vec3d
}

// IsPinned reports whether p has infinite mass (Pinned is true or InvMass <= 0).
func (p *Particle) IsPinned() bool {
	return p == nil || p.Pinned || p.InvMass <= 0
}

// SetMass sets p's inverse mass to 1/mass when mass > 0, or 0 when mass <= 0.
func (p *Particle) SetMass(mass float32) {
	if p == nil {
		return
	}
	if mass <= 0 || !isFinite32(mass) {
		p.InvMass = 0
		return
	}
	p.InvMass = 1 / mass
}

// ApplyForce accumulates a world-space force applied to p during the next SoftWorld.Step.
func (p *Particle) ApplyForce(f Vec3) {
	if p == nil || p.IsPinned() || !isFiniteVec(f) {
		return
	}
	p.force.x += float64(f.X)
	p.force.y += float64(f.Y)
	p.force.z += float64(f.Z)
}

func (p *Particle) effectiveInvMass() float64 {
	if p.Pinned || p.InvMass <= 0 {
		return 0
	}
	return float64(p.InvMass)
}

// DistanceConstraint constrains the Euclidean distance between particles A and B.
// When MaxOnly is true, the constraint acts as a unilateral tether that only pulls
// particles together when their separation exceeds RestLength.
// Set BreakStretch > 0 (relative length ratio dist/RestLength, or absolute distance when
// RestLength == 0) or MaxForce > 0 (XPBD tension -lambda/dt^2) to make the constraint
// tearable; once exceeded, Broken is set to true and subsequent iterations skip it.
type DistanceConstraint struct {
	A, B         int
	RestLength   float32
	Compliance   float32
	MaxOnly      bool
	BreakStretch float32
	MaxForce     float32
	Broken       bool

	lambda float64
}

// BendingConstraint constrains the signed dihedral angle between triangles (A, B, C)
// and (B, A, D) sharing edge (A, B) toward RestAngle (in radians; 0 is coplanar/flat).
type BendingConstraint struct {
	A, B, C, D int
	RestAngle  float32
	Compliance float32

	lambda float64
}

// VolumeConstraint preserves the signed volume of tetrahedron (A, B, C, D).
type VolumeConstraint struct {
	A, B, C, D int
	RestVolume float32
	Compliance float32

	lambda float64
}

// RigidAttachment couples particle Particle to rigid Body at LocalAnchor.
// Compliance == 0 acts as a rigid two-way attachment; positive Compliance acts as
// a compliant elastic attachment while still transferring reaction impulses to Body.
type RigidAttachment struct {
	Particle    int
	Body        *Body
	LocalAnchor Vec3
	Compliance  float32

	lambda float64
}

// AnchorConstraint ties particle Particle to an animated anchor point, such as the skinned position of a garment vertex. A pinned particle moves with the anchor; a free one is kept within MaxDistance of it and, with Backstop, in front of a plane behind it, MaxDistance winning where the two disagree. Before each Step, set Anchor and Normal to the anchor's pose at the end of that step: Step moves the anchor linearly from the pose the previous Step ended at across its substeps, so a moving anchor drags its particles without jumps. The first Step after AddAnchor or SnapAnchors starts from the current pose.
type AnchorConstraint struct {
	Particle int
	// Anchor is the anchor's world position at the end of the next Step.
	Anchor Vec3
	// Normal is the outward unit surface normal at Anchor at the end of the next Step, which the backstop plane faces along. A zero Normal disables the backstop.
	Normal Vec3
	// MaxDistance is the radius around Anchor a free particle stays within; a negative value leaves the distance unlimited.
	MaxDistance float32
	// Backstop keeps a free particle on the outer side of the plane perpendicular to Normal that lies BackstopDistance behind Anchor.
	Backstop bool
	// BackstopDistance is how far behind Anchor, against Normal, the backstop plane lies; a negative value places it in front of Anchor.
	BackstopDistance float32

	from, fromNormal Vec3
	started          bool
}

// vec3d is an internal float64 3-vector used inside the XPBD constraint solver for precision.
type vec3d struct {
	x, y, z float64
}

func toVec3d(v Vec3) vec3d { return vec3d{float64(v.X), float64(v.Y), float64(v.Z)} }
func (v vec3d) toVec3() Vec3 {
	return Vec3{X: float32(v.x), Y: float32(v.y), Z: float32(v.z)}
}
func (v vec3d) add(b vec3d) vec3d {
	return vec3d{float64(v.x) + float64(b.x), float64(v.y) + float64(b.y), float64(v.z) + float64(b.z)}
}
func (v vec3d) sub(b vec3d) vec3d {
	return vec3d{float64(v.x) - float64(b.x), float64(v.y) - float64(b.y), float64(v.z) - float64(b.z)}
}
func (v vec3d) scale(s float64) vec3d {
	return vec3d{float64(v.x * s), float64(v.y * s), float64(v.z * s)}
}
func (v vec3d) dot(b vec3d) float64 {
	return float64(float64(v.x*b.x)+float64(v.y*b.y)) + float64(v.z*b.z)
}
func (v vec3d) cross(b vec3d) vec3d {
	return vec3d{
		x: float64(v.y*b.z) - float64(v.z*b.y),
		y: float64(v.z*b.x) - float64(v.x*b.z),
		z: float64(v.x*b.y) - float64(v.y*b.x),
	}
}
func (v vec3d) lenSq() float64 {
	return float64(float64(v.x*v.x)+float64(v.y*v.y)) + float64(v.z*v.z)
}
func (v vec3d) len() float64 { return math.Sqrt(v.lenSq()) }

type quatd struct {
	x, y, z, w float64
}

func toQuatd(q Quat) quatd {
	u := normalizedQuat(q)
	return quatd{float64(u.X), float64(u.Y), float64(u.Z), float64(u.W)}
}

func (q quatd) toQuat() Quat {
	return Quat{X: float32(q.x), Y: float32(q.y), Z: float32(q.z), W: float32(q.w)}.Norm()
}

func (q quatd) norm() quatd {
	ls := float64(q.x*q.x) + float64(q.y*q.y) + float64(q.z*q.z) + float64(q.w*q.w)
	if ls <= 1e-18 {
		return quatd{w: 1}
	}
	inv := 1.0 / math.Sqrt(ls)
	return quatd{q.x * inv, q.y * inv, q.z * inv, q.w * inv}
}

func (q quatd) mul(b quatd) quatd {
	return quatd{
		x: float64(q.w*b.x) + float64(q.x*b.w) + float64(q.y*b.z) - float64(q.z*b.y),
		y: float64(q.w*b.y) - float64(q.x*b.z) + float64(q.y*b.w) + float64(q.z*b.x),
		z: float64(q.w*b.z) + float64(q.x*b.y) - float64(q.y*b.x) + float64(q.z*b.w),
		w: float64(q.w*b.w) - float64(q.x*b.x) - float64(q.y*b.y) - float64(q.z*b.z),
	}
}

func (q quatd) rotate(v vec3d) vec3d {
	u := vec3d{q.x, q.y, q.z}
	t := u.cross(v).scale(2)
	return v.add(t.scale(q.w)).add(u.cross(t))
}

func integrateQuatd(q quatd, rotVec vec3d) quatd {
	angle := rotVec.len()
	if angle <= 1e-12 {
		return q
	}
	half := angle * 0.5
	sin, c := detmath.Sincos(half)
	s := sin / angle
	dq := quatd{x: rotVec.x * s, y: rotVec.y * s, z: rotVec.z * s, w: c}
	return dq.mul(q).norm()
}

type rigidBodyPose3D struct {
	pos vec3d
	rot quatd
	// seen is the bodyHistoryGen of the last pruneBodyHistory that found the body still in World or attached.
	seen uint64
}

type trackedBody3D struct {
	body        *Body
	staticOrKin bool
	locks       AllowedDOFs
	targetPos   vec3d
	targetRot   quatd
	stepDPos    vec3d
	stepDRot    vec3d // axis * angle per substep
	curPos      vec3d
	curRot      quatd
	corrPos     vec3d
	corrAng     vec3d
	invMass     float64
	invInertia  float64
}

func maskVec3dLinear(v vec3d, locks AllowedDOFs) vec3d {
	lin := locks & LockLinearAll
	if lin == 0 {
		return v
	}
	if lin&LockLinearX != 0 {
		v.x = 0
	}
	if lin&LockLinearY != 0 {
		v.y = 0
	}
	if lin&LockLinearZ != 0 {
		v.z = 0
	}
	return v
}

func maskVec3dAngular(v vec3d, locks AllowedDOFs) vec3d {
	ang := locks & LockAngularAll
	if ang == 0 {
		return v
	}
	if ang&LockAngularX != 0 {
		v.x = 0
	}
	if ang&LockAngularY != 0 {
		v.y = 0
	}
	if ang&LockAngularZ != 0 {
		v.z = 0
	}
	return v
}

func (tb *trackedBody3D) worldAnchor(local Vec3) (anchor, r vec3d) {
	r = tb.curRot.rotate(toVec3d(local))
	return tb.curPos.add(r), r
}

func (tb *trackedBody3D) generalizedInvMass(r, n vec3d) float64 {
	if tb.staticOrKin {
		return 0
	}
	if tb.locks == 0 {
		rxn := r.cross(n)
		return tb.invMass + float64(tb.invInertia*rxn.lenSq())
	}
	mn := maskVec3dLinear(n, tb.locks)
	rxn := maskVec3dAngular(r.cross(n), tb.locks)
	return float64(tb.invMass*mn.lenSq()) + float64(tb.invInertia*rxn.lenSq())
}

func (tb *trackedBody3D) applyPosImpulse(p, r vec3d) {
	if tb.staticOrKin {
		return
	}
	dp := maskVec3dLinear(p, tb.locks).scale(tb.invMass)
	da := maskVec3dAngular(r.cross(p), tb.locks).scale(tb.invInertia)
	tb.curPos = tb.curPos.add(dp)
	tb.corrPos = tb.corrPos.add(dp)
	if da.lenSq() > 0 {
		tb.curRot = integrateQuatd(tb.curRot, da)
		tb.corrAng = tb.corrAng.add(da)
	}
}

// SoftWorld simulates 3D XPBD particles, constraints (distance, dihedral bending,
// tetrahedral volume, closed-mesh pressure, polar shape-matching), two-way rigid-body
// attachments and collisions against World bodies, triangle meshes, and heightfields
// in deterministic order.
type SoftWorld struct {
	Particles      []Particle
	Distances      []DistanceConstraint
	Bendings       []BendingConstraint
	Volumes        []VolumeConstraint
	Pressures      []PressureConstraint
	ShapeMatchings []ShapeMatchingConstraint
	Attachments    []RigidAttachment
	// Anchors tie particles to animated anchor points (see AnchorConstraint).
	Anchors []AnchorConstraint

	// World provides optional 3D bodies, triangle meshes, and heightfields to collide against.
	World *World
	// Gravity is the constant acceleration applied to unpinned particles. NewSoftWorld sets (0, -9.81, 0).
	Gravity Vec3
	// Wind is an optional constant external acceleration applied to unpinned particles.
	Wind Vec3
	// Damping is linear velocity damping per second (e.g. 0.02).
	Damping    float32
	Substeps   int
	Iterations int

	// AeroSurfaces exposes triangle surfaces to wind with drag, lift and seeded turbulence.
	AeroSurfaces []AeroSurface
	// Elapsed is the simulated time Step has advanced. AeroSurface turbulence samples it, so restore it together with the particles to replay a run.
	Elapsed time.Duration

	// SelfContact separates positive-radius particles unless they share a bilateral distance constraint. Disabled by default.
	SelfContact bool
	// SweptSelfContact enables particle self-contact along each substep trajectory, even when SelfContact is false.
	SweptSelfContact bool

	// ContactTriangles enables continuous vertex-face and edge-edge constraints for these particle index triples. AddCloth registers them when MeshSelfContact is enabled.
	ContactTriangles [][3]int

	// Workers controls deterministic graph-colored parallel XPBD stepping and vertex normal
	// recomputation. Values <= 0 use the legacy sequential constraint sweep order on the
	// calling goroutine. Values >= 1 solve independent graph-colored constraint batches
	// (single-threaded for 1, worker-pool parallel for > 1) and produce bit-identical
	// particle state, normals, and Checksum values for any positive worker count.
	// Workers is excluded from Checksum.
	Workers int

	// bodyHistory holds each rigid body's pose at the end of the previous Step, keyed by body so lookups stay constant-time however many bodies World holds.
	bodyHistory    map[*Body]rigidBodyPose3D
	bodyHistoryGen uint64
	colorCache     softColorCache
	stepScratch    softStepScratch
}

type softStepScratch struct {
	pos                    []vec3d
	prev                   []vec3d
	vel                    []vec3d
	hits                   []collisionHit3D
	preHitVel              []vec3d
	attachToTracked        []int
	rigidAttachForParticle []int
	attachedBodyOfParticle []*Body
	tracked                []trackedBody3D
	particleDamp           []float64
	anchorOf               []int
	anchorPos              []vec3d
	anchorNrm              []vec3d
	bodyShapes             []Shape
	bodyBounds             []Box
	dynRestHits            []dynRestitutionHit
	pressGrad              []vec3d
	pressUsed              []int
	pressMark              []int
	shapeDeltaBuf          []vec3d
	contacts               softContacts
	surface                surfaceContacts
	runner                 softTaskRunner
}

func growSlice[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// NewSoftWorld returns a SoftWorld with standard Y-up gravity (0, -9.81, 0),
// 8 substeps, 6 solver iterations, and mild linear damping.
func NewSoftWorld() *SoftWorld {
	return &SoftWorld{
		Gravity:    Vec3{Y: -9.81},
		Damping:    0.02,
		Substeps:   DefaultSoftSubsteps,
		Iterations: DefaultSoftIterations,
	}
}

// AddParticle appends p to sw.Particles, initializes PrevPos to p.Pos, and returns its index.
func (sw *SoftWorld) AddParticle(p Particle) int {
	p.PrevPos = p.Pos
	if p.Friction < 0 {
		p.Friction = 0
	}
	if p.Restitution < 0 {
		p.Restitution = 0
	} else if p.Restitution > 1 {
		p.Restitution = 1
	}
	idx := len(sw.Particles)
	sw.Particles = append(sw.Particles, p)
	return idx
}

// PinParticle marks particle idx as pinned (immovable).
func (sw *SoftWorld) PinParticle(idx int) {
	if sw.validParticle(idx) {
		sw.Particles[idx].Pinned = true
		sw.Particles[idx].Vel = Vec3{}
	}
}

// UnpinParticle clears particle idx's Pinned flag.
func (sw *SoftWorld) UnpinParticle(idx int) {
	if sw.validParticle(idx) {
		sw.Particles[idx].Pinned = false
	}
}

// AddDistance adds a bilateral distance constraint between particles a and b.
// If restLength < 0, the current Euclidean distance between a and b is used.
func (sw *SoftWorld) AddDistance(a, b int, restLength, compliance float32) int {
	if restLength < 0 && sw.validParticle(a) && sw.validParticle(b) {
		restLength = sw.Particles[a].Pos.Dist(sw.Particles[b].Pos)
	}
	if restLength < 0 {
		restLength = 0
	}
	if compliance < 0 {
		compliance = 0
	}
	idx := len(sw.Distances)
	sw.Distances = append(sw.Distances, DistanceConstraint{
		A:          a,
		B:          b,
		RestLength: restLength,
		Compliance: compliance,
	})
	return idx
}

// AddTether adds a unilateral maximum-distance constraint between particles a and b
// that activates only when their separation exceeds maxLength.
func (sw *SoftWorld) AddTether(a, b int, maxLength, compliance float32) int {
	if maxLength < 0 && sw.validParticle(a) && sw.validParticle(b) {
		maxLength = sw.Particles[a].Pos.Dist(sw.Particles[b].Pos)
	}
	if maxLength < 0 {
		maxLength = 0
	}
	if compliance < 0 {
		compliance = 0
	}
	idx := len(sw.Distances)
	sw.Distances = append(sw.Distances, DistanceConstraint{
		A:          a,
		B:          b,
		RestLength: maxLength,
		Compliance: compliance,
		MaxOnly:    true,
	})
	return idx
}

// AddBending adds a dihedral bending constraint across shared edge (a, b) between
// triangles (a, b, c) and (b, a, d), capturing the current dihedral angle as RestAngle.
func (sw *SoftWorld) AddBending(a, b, c, d int, compliance float32) int {
	var restAngle float32
	if sw.validParticle(a) && sw.validParticle(b) && sw.validParticle(c) && sw.validParticle(d) {
		if ang, ok := dihedralAngle3D(
			toVec3d(sw.Particles[a].Pos),
			toVec3d(sw.Particles[b].Pos),
			toVec3d(sw.Particles[c].Pos),
			toVec3d(sw.Particles[d].Pos),
		); ok {
			restAngle = float32(ang)
		}
	}
	if compliance < 0 {
		compliance = 0
	}
	idx := len(sw.Bendings)
	sw.Bendings = append(sw.Bendings, BendingConstraint{
		A:          a,
		B:          b,
		C:          c,
		D:          d,
		RestAngle:  restAngle,
		Compliance: compliance,
	})
	return idx
}

// AddVolume adds a tetrahedral volume preservation constraint for particles (a, b, c, d),
// capturing their current signed volume as RestVolume.
func (sw *SoftWorld) AddVolume(a, b, c, d int, compliance float32) int {
	var restVol float32
	if sw.validParticle(a) && sw.validParticle(b) && sw.validParticle(c) && sw.validParticle(d) {
		restVol = float32(tetVolume3D(
			toVec3d(sw.Particles[a].Pos),
			toVec3d(sw.Particles[b].Pos),
			toVec3d(sw.Particles[c].Pos),
			toVec3d(sw.Particles[d].Pos),
		))
	}
	if compliance < 0 {
		compliance = 0
	}
	idx := len(sw.Volumes)
	sw.Volumes = append(sw.Volumes, VolumeConstraint{
		A:          a,
		B:          b,
		C:          c,
		D:          d,
		RestVolume: restVol,
		Compliance: compliance,
	})
	return idx
}

// AttachBody couples particleIdx to body at localAnchor with two-way reaction impulses.
// Set compliance to 0 for a rigid pin attachment or > 0 for an elastic attachment.
func (sw *SoftWorld) AttachBody(particleIdx int, body *Body, localAnchor Vec3, compliance float32) int {
	if compliance < 0 {
		compliance = 0
	}
	idx := len(sw.Attachments)
	sw.Attachments = append(sw.Attachments, RigidAttachment{
		Particle:    particleIdx,
		Body:        body,
		LocalAnchor: localAnchor,
		Compliance:  compliance,
	})
	return idx
}

// AddAnchor ties particleIdx to an anchor at anchor with outward surface normal normal, keeping it within maxDistance of the anchor when the particle is free (a negative maxDistance leaves it unlimited) and moving it with the anchor when it is pinned, and returns the constraint's index in sw.Anchors. Set the returned constraint's Backstop fields to add a backstop.
func (sw *SoftWorld) AddAnchor(particleIdx int, anchor, normal Vec3, maxDistance float32) int {
	idx := len(sw.Anchors)
	sw.Anchors = append(sw.Anchors, AnchorConstraint{
		Particle:    particleIdx,
		Anchor:      anchor,
		Normal:      normal,
		MaxDistance: maxDistance,
	})
	return idx
}

// SnapAnchors makes the next Step start every anchor at its current Anchor and Normal instead of moving it from where the previous Step left it, for a teleport or a reset.
func (sw *SoftWorld) SnapAnchors() {
	for i := range sw.Anchors {
		a := &sw.Anchors[i]
		a.from, a.fromNormal, a.started = a.Anchor, a.Normal, true
	}
}

// RopeLength returns the total Euclidean polyline length along the ordered particle indices.
func (sw *SoftWorld) RopeLength(particles []int) float32 {
	if len(particles) < 2 {
		return 0
	}
	var total float64
	for i := 0; i < len(particles)-1; i++ {
		a, b := particles[i], particles[i+1]
		if !sw.validParticle(a) || !sw.validParticle(b) {
			continue
		}
		total += toVec3d(sw.Particles[b].Pos).sub(toVec3d(sw.Particles[a].Pos)).len()
	}
	return float32(total)
}

// Edges returns wireframe segments for all structural (non-MaxOnly) distance constraints in sw.
func (sw *SoftWorld) Edges() [][2]Vec3 {
	if sw == nil {
		return nil
	}
	edges := make([][2]Vec3, 0, len(sw.Distances))
	for _, c := range sw.Distances {
		if c.MaxOnly || c.Broken || !sw.validParticle(c.A) || !sw.validParticle(c.B) {
			continue
		}
		edges = append(edges, [2]Vec3{sw.Particles[c.A].Pos, sw.Particles[c.B].Pos})
	}
	return edges
}

// RopeConfig configures a 3D rope constructed by SoftWorld.AddRope.
type RopeConfig struct {
	Start, End     Vec3
	Segments       int
	TotalMass      float32
	ParticleRadius float32
	Compliance     float32
	BreakStretch   float32 // relative stretch ratio threshold; <= 0 unbreakable
	MaxForce       float32 // optional XPBD tension force threshold; <= 0 disabled
	PinStart       bool
	PinEnd         bool
	Layer          LayerMask
	Mask           LayerMask
	Friction       float32
}

// AddRope constructs a 3D chain of Segments+1 particles from Start to End with distance
// constraints (plus unilateral tethers when Compliance == 0 so heavy attached bodies
// cannot over-stretch the rope).
func (sw *SoftWorld) AddRope(cfg RopeConfig) []int {
	segs := cfg.Segments
	if segs < 1 {
		segs = 1
	}
	totalMass := cfg.TotalMass
	if totalMass <= 0 {
		totalMass = 1
	}
	radius := cfg.ParticleRadius
	if radius <= 0 {
		radius = 0.03
	}
	friction := cfg.Friction
	if friction <= 0 {
		friction = 0.4
	}
	count := segs + 1
	invMass := float32(count) / totalMass

	indices := make([]int, count)
	for i := 0; i < count; i++ {
		t := float32(i) / float32(segs)
		pos := lerpVec3(cfg.Start, cfg.End, t)
		pinned := (i == 0 && cfg.PinStart) || (i == segs && cfg.PinEnd)
		indices[i] = sw.AddParticle(Particle{
			Pos:      pos,
			InvMass:  invMass,
			Radius:   radius,
			Friction: friction,
			Pinned:   pinned,
			Layer:    cfg.Layer,
			Mask:     cfg.Mask,
		})
	}

	segLen := cfg.Start.Dist(cfg.End) / float32(segs)
	tearable := cfg.BreakStretch > 0 || cfg.MaxForce > 0
	for i := 0; i < segs; i++ {
		ci := sw.AddDistance(indices[i], indices[i+1], segLen, cfg.Compliance)
		if tearable {
			sw.Distances[ci].BreakStretch = cfg.BreakStretch
			sw.Distances[ci].MaxForce = cfg.MaxForce
		}
	}
	if !tearable && cfg.Compliance <= 0 && segs >= 2 {
		for i := 2; i <= segs; i++ {
			sw.AddTether(indices[0], indices[i], segLen*float32(i), 0)
		}
		if cfg.PinEnd {
			for i := 1; i <= segs-2; i++ {
				sw.AddTether(indices[segs], indices[i], segLen*float32(segs-i), 0)
			}
		}
	}
	return indices
}

// ClothConfig configures a rectangular 3D cloth grid constructed by SoftWorld.AddCloth.
type ClothConfig struct {
	Origin            Vec3
	AxisU             Vec3    // direction along columns; zero defaults to +X
	AxisV             Vec3    // direction along rows; zero defaults to +Z
	Width, Height     float32 // physical extent along AxisU and AxisV
	Cols, Rows        int     // number of quads (>= 1); creates (Cols+1)*(Rows+1) particles
	TotalMass         float32 // <= 0 defaults to 1.0
	ParticleRadius    float32 // <= 0 defaults to 0.04
	StretchCompliance float32 // structural and shear compliance
	BendCompliance    float32 // dihedral bending compliance (0 defaults to 0.01 unless DisableBending)
	BreakStretch      float32 // optional relative stretch ratio threshold; <= 0 unbreakable
	MaxForce          float32 // optional XPBD tension force threshold; <= 0 disabled
	DisableBending    bool
	MeshSelfContact   bool // register the render grid for continuous surface contact
	PinTopLeft        bool // pin (col=0, row=0)
	PinTopRight       bool // pin (col=Cols, row=0)
	PinBottomLeft     bool // pin (col=0, row=Rows)
	PinBottomRight    bool // pin (col=Cols, row=Rows)
	Layer             LayerMask
	Mask              LayerMask
	Friction          float32
}

// ClothGrid holds the particle layout created by SoftWorld.AddCloth.
type ClothGrid struct {
	Particles []int
	Cols      int
	Rows      int
}

// Index returns the particle index in SoftWorld.Particles at grid vertex (col, row),
// or -1 when out of range.
func (g ClothGrid) Index(col, row int) int {
	if col < 0 || col > g.Cols || row < 0 || row > g.Rows {
		return -1
	}
	idx := row*(g.Cols+1) + col
	if idx < 0 || idx >= len(g.Particles) {
		return -1
	}
	return g.Particles[idx]
}

// AddCloth builds a triangulated (Cols+1) x (Rows+1) cloth mesh with structural, shear,
// and dihedral bending constraints.
func (sw *SoftWorld) AddCloth(cfg ClothConfig) ClothGrid {
	cols := cfg.Cols
	if cols < 1 {
		cols = 1
	}
	rows := cfg.Rows
	if rows < 1 {
		rows = 1
	}
	width := cfg.Width
	if width <= 0 {
		width = 1
	}
	height := cfg.Height
	if height <= 0 {
		height = 1
	}
	uAxis := cfg.AxisU.Norm()
	if uAxis.LenSq() == 0 {
		uAxis = Vec3{X: 1}
	}
	vAxis := cfg.AxisV.Norm()
	if vAxis.LenSq() == 0 {
		vAxis = Vec3{Z: 1}
	}
	totalMass := cfg.TotalMass
	if totalMass <= 0 {
		totalMass = 1
	}
	radius := cfg.ParticleRadius
	if radius <= 0 {
		radius = 0.04
	}
	friction := cfg.Friction
	if friction <= 0 {
		friction = 0.4
	}
	bendComp := cfg.BendCompliance
	if bendComp <= 0 {
		bendComp = 1.0
	}

	nCols := cols + 1
	nRows := rows + 1
	count := nCols * nRows
	invMass := float32(count) / totalMass

	grid := ClothGrid{
		Particles: make([]int, count),
		Cols:      cols,
		Rows:      rows,
	}

	du := width / float32(cols)
	dv := height / float32(rows)
	for r := 0; r < nRows; r++ {
		for c := 0; c < nCols; c++ {
			pos := cfg.Origin.Add(uAxis.Scale(float32(c) * du)).Add(vAxis.Scale(float32(r) * dv))
			pinned := (r == 0 && c == 0 && cfg.PinTopLeft) ||
				(r == 0 && c == cols && cfg.PinTopRight) ||
				(r == rows && c == 0 && cfg.PinBottomLeft) ||
				(r == rows && c == cols && cfg.PinBottomRight)
			grid.Particles[r*nCols+c] = sw.AddParticle(Particle{
				Pos:      pos,
				InvMass:  invMass,
				Radius:   radius,
				Friction: friction,
				Pinned:   pinned,
				Layer:    cfg.Layer,
				Mask:     cfg.Mask,
			})
		}
	}

	at := func(c, r int) int { return grid.Particles[r*nCols+c] }
	if cfg.MeshSelfContact {
		for r := range rows {
			for c := range cols {
				a, b, d, e := at(c, r), at(c+1, r), at(c, r+1), at(c+1, r+1)
				sw.ContactTriangles = append(sw.ContactTriangles, [3]int{a, d, e}, [3]int{a, e, b})
			}
		}
	}

	// Structural constraints (horizontal & vertical).
	tearable := cfg.BreakStretch > 0 || cfg.MaxForce > 0
	addEdge := func(a, b int) {
		ci := sw.AddDistance(a, b, -1, cfg.StretchCompliance)
		if tearable {
			sw.Distances[ci].BreakStretch = cfg.BreakStretch
			sw.Distances[ci].MaxForce = cfg.MaxForce
		}
	}
	for r := 0; r < nRows; r++ {
		for c := 0; c < cols; c++ {
			addEdge(at(c, r), at(c+1, r))
		}
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < nCols; c++ {
			addEdge(at(c, r), at(c, r+1))
		}
	}

	// Shear constraints (both diagonals per quad).
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			addEdge(at(c, r), at(c+1, r+1))
			addEdge(at(c+1, r), at(c, r+1))
		}
	}

	// Dihedral bending constraints across interior edges of the triangulated grid.
	// Each quad (c, r) is split along diagonal (p00, p11) into triangles (p00, p11, p10) and (p11, p00, p01).
	if !cfg.DisableBending {
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				p00 := at(c, r)
				p10 := at(c+1, r)
				p01 := at(c, r+1)
				p11 := at(c+1, r+1)
				// Across internal quad diagonal (p00, p11).
				sw.AddBending(p00, p11, p10, p01, bendComp)
				// Across vertical edge (p10, p11) shared with right neighbor quad.
				if c+1 < cols {
					p21 := at(c+2, r+1)
					sw.AddBending(p10, p11, p00, p21, bendComp)
				}
				// Across horizontal edge (p01, p11) shared with bottom neighbor quad.
				if r+1 < rows {
					p12 := at(c+1, r+2)
					sw.AddBending(p01, p11, p12, p00, bendComp)
				}
			}
		}
	}

	return grid
}

// SoftBoxConfig configures an 8-vertex, 5-tetrahedron 3D soft box constructed by SoftWorld.AddSoftBox.
type SoftBoxConfig struct {
	Center           Vec3
	HalfExtents      Vec3
	TotalMass        float32
	ParticleRadius   float32
	EdgeCompliance   float32
	VolumeCompliance float32
	Layer            LayerMask
	Mask             LayerMask
	Friction         float32
	Restitution      float32
}

// AddSoftBox constructs a deformable 3D box made of 8 corner particles, 18 distance
// constraints (12 outer edges + 6 face diagonals), and 5 tetrahedral volume constraints.
func (sw *SoftWorld) AddSoftBox(cfg SoftBoxConfig) []int {
	he := cfg.HalfExtents
	if he.X <= 0 {
		he.X = 0.5
	}
	if he.Y <= 0 {
		he.Y = 0.5
	}
	if he.Z <= 0 {
		he.Z = 0.5
	}
	totalMass := cfg.TotalMass
	if totalMass <= 0 {
		totalMass = 1
	}
	radius := cfg.ParticleRadius
	if radius <= 0 {
		radius = 0.04
	}
	friction := cfg.Friction
	if friction <= 0 {
		friction = 0.4
	}
	invMass := 8.0 / totalMass

	corners := [8]Vec3{
		{X: -he.X, Y: -he.Y, Z: -he.Z}, // 0
		{X: +he.X, Y: -he.Y, Z: -he.Z}, // 1
		{X: +he.X, Y: +he.Y, Z: -he.Z}, // 2
		{X: -he.X, Y: +he.Y, Z: -he.Z}, // 3
		{X: -he.X, Y: -he.Y, Z: +he.Z}, // 4
		{X: +he.X, Y: -he.Y, Z: +he.Z}, // 5
		{X: +he.X, Y: +he.Y, Z: +he.Z}, // 6
		{X: -he.X, Y: +he.Y, Z: +he.Z}, // 7
	}
	idx := make([]int, 8)
	for i, c := range corners {
		idx[i] = sw.AddParticle(Particle{
			Pos:         cfg.Center.Add(c),
			InvMass:     invMass,
			Radius:      radius,
			Friction:    friction,
			Restitution: cfg.Restitution,
			Layer:       cfg.Layer,
			Mask:        cfg.Mask,
		})
	}

	edges := [][2]int{
		// 12 outer edges
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
		// 6 face diagonals matching the 5-tet decomposition
		{0, 2}, {5, 7}, {0, 5}, {2, 7}, {0, 7}, {2, 5},
	}
	for _, e := range edges {
		sw.AddDistance(idx[e[0]], idx[e[1]], -1, cfg.EdgeCompliance)
	}

	// 5 non-overlapping tetrahedra tiling the cube.
	tets := [5][4]int{
		{0, 1, 2, 5},
		{0, 2, 3, 7},
		{0, 4, 5, 7},
		{2, 5, 6, 7},
		{0, 2, 5, 7},
	}
	for _, t := range tets {
		sw.AddVolume(idx[t[0]], idx[t[1]], idx[t[2]], idx[t[3]], cfg.VolumeCompliance)
	}
	return idx
}

func (sw *SoftWorld) validParticle(idx int) bool {
	return idx >= 0 && idx < len(sw.Particles)
}

func (sw *SoftWorld) findBodyHistory(b *Body) (rigidBodyPose3D, bool) {
	h, ok := sw.bodyHistory[b]
	return h, ok
}

func (sw *SoftWorld) saveBodyHistory(b *Body, pos vec3d, rot quatd) {
	if sw.bodyHistory == nil {
		sw.bodyHistory = make(map[*Body]rigidBodyPose3D)
	}
	h := sw.bodyHistory[b]
	h.pos, h.rot = pos, rot
	sw.bodyHistory[b] = h
}

// ClearBodyHistory clears cached rigid-body poses used for substep interpolation
// (for example when resetting a scene to its rest state).
func (sw *SoftWorld) ClearBodyHistory() {
	if sw == nil {
		return
	}
	clear(sw.bodyHistory)
}

// pruneBodyHistory drops the poses of bodies that are neither in worldBodies nor attached, in time linear in the body count, so removed bodies are released.
func (sw *SoftWorld) pruneBodyHistory(worldBodies []*Body, tracked []trackedBody3D) {
	if len(sw.bodyHistory) == 0 {
		return
	}
	sw.bodyHistoryGen++
	gen := sw.bodyHistoryGen
	mark := func(b *Body) {
		if h, ok := sw.bodyHistory[b]; ok {
			h.seen = gen
			sw.bodyHistory[b] = h
		}
	}
	for _, b := range worldBodies {
		mark(b)
	}
	for ti := range tracked {
		mark(tracked[ti].body)
	}
	for b, h := range sw.bodyHistory {
		if h.seen != gen {
			delete(sw.bodyHistory, b)
		}
	}
}

type collisionHit3D struct {
	hit    bool
	normal vec3d
	rest   float64
}

// softDampFactor returns the per-substep velocity scale for linear damping d per second, or 1 when d is not positive.
func softDampFactor(d, h float64) float64 {
	if d > 0 {
		return 1.0 / (1.0 + float64(d*h))
	}
	return 1.0
}

// Step advances the 3D XPBD particle and constraint simulation by dt deterministically.
// Call this on the fixed game loop after World.Step(dt) so two-way rigid attachments stay
// synchronized without over-stretching.
func (sw *SoftWorld) Step(dt time.Duration) {
	if sw == nil || dt <= 0 || len(sw.Particles) == 0 {
		return
	}
	dtSec := dt.Seconds()
	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return
	}

	substeps := sw.Substeps
	if substeps <= 0 {
		substeps = DefaultSoftSubsteps
	}
	iters := sw.Iterations
	if iters <= 0 {
		iters = DefaultSoftIterations
	}
	h := dtSec / float64(substeps)
	invH := 1.0 / h
	invHSq := invH * invH

	// 1. Collect unique attached rigid bodies in deterministic attachment order.
	sc := &sw.stepScratch
	nParticles := len(sw.Particles)
	tracked := sc.tracked[:0]
	attachToTracked := growSlice(sc.attachToTracked, len(sw.Attachments))
	sc.attachToTracked = attachToTracked
	rigidAttachForParticle := growSlice(sc.rigidAttachForParticle, nParticles)
	sc.rigidAttachForParticle = rigidAttachForParticle
	for i := range rigidAttachForParticle {
		rigidAttachForParticle[i] = -1
	}
	for ai := range sw.Attachments {
		att := &sw.Attachments[ai]
		attachToTracked[ai] = -1
		if att.Body == nil || !sw.validParticle(att.Particle) {
			continue
		}
		ti := -1
		for k := range tracked {
			if tracked[k].body == att.Body {
				ti = k
				break
			}
		}
		if ti < 0 {
			b := att.Body
			tPos := toVec3d(b.Pos)
			tRot := toQuatd(b.Rot)
			sPos := tPos
			sRot := tRot
			if hist, ok := sw.findBodyHistory(b); ok {
				sPos = hist.pos
				sRot = hist.rot
			} else if !b.Static && !b.Kinematic {
				sPos = tPos.sub(toVec3d(b.Vel).scale(dtSec))
				sRot = integrateQuatd(tRot, toVec3d(b.AngVel).scale(-dtSec))
			}

			// Shortest-arc rotation vector from sRot to tRot, divided by substeps.
			dQ := tRot.mul(quatd{-sRot.x, -sRot.y, -sRot.z, sRot.w}).norm()
			if dQ.w < 0 {
				dQ = quatd{-dQ.x, -dQ.y, -dQ.z, -dQ.w}
			}
			var stepDRot vec3d
			sinHalf := math.Sqrt(float64(dQ.x*dQ.x) + float64(dQ.y*dQ.y) + float64(dQ.z*dQ.z))
			if sinHalf > 1e-12 {
				ang := 2.0 * detmath.Atan2(sinHalf, dQ.w)
				scale := (ang / float64(substeps)) / sinHalf
				stepDRot = vec3d{dQ.x * scale, dQ.y * scale, dQ.z * scale}
			}

			invM := float64(b.InvMass)
			invI := float64(b.InvInertia)
			locks := b.effectiveDOFLocks()
			staticOrKin := b.Static || b.Kinematic || (invM <= 0 && invI <= 0)
			if staticOrKin {
				invM = 0
				invI = 0
			} else if b.allAngularLocked() {
				invI = 0
			}

			ti = len(tracked)
			tracked = append(tracked, trackedBody3D{
				body:        b,
				staticOrKin: staticOrKin,
				locks:       locks,
				targetPos:   tPos,
				targetRot:   tRot,
				stepDPos:    tPos.sub(sPos).scale(1.0 / float64(substeps)),
				stepDRot:    stepDRot,
				curPos:      sPos,
				curRot:      sRot,
				invMass:     invM,
				invInertia:  invI,
			})
		}
		attachToTracked[ai] = ti
		if att.Compliance <= 0 && rigidAttachForParticle[att.Particle] < 0 {
			rigidAttachForParticle[att.Particle] = ai
		}
	}

	sc.tracked = tracked
	attachedBodyOfParticle := growSlice(sc.attachedBodyOfParticle, nParticles)
	clear(attachedBodyOfParticle)
	sc.attachedBodyOfParticle = attachedBodyOfParticle
	for ai := range sw.Attachments {
		att := &sw.Attachments[ai]
		if att.Body != nil && sw.validParticle(att.Particle) && attachedBodyOfParticle[att.Particle] == nil {
			attachedBodyOfParticle[att.Particle] = att.Body
		}
	}

	extAccel := toVec3d(sw.Gravity).add(toVec3d(sw.Wind))
	dampFactor := softDampFactor(float64(sw.Damping), h)
	// Particles with their own Damping get a factor of their own; the rest share dampFactor.
	var particleDamp []float64
	for i := range sw.Particles {
		if sw.Particles[i].Damping == 0 {
			continue
		}
		if particleDamp == nil {
			particleDamp = growSlice(sc.particleDamp, nParticles)
			sc.particleDamp = particleDamp
			for k := range particleDamp {
				particleDamp[k] = dampFactor
			}
		}
		particleDamp[i] = softDampFactor(float64(sw.Damping)+float64(sw.Particles[i].Damping), h)
	}
	aero := newAeroStep(sw)

	surface := &sc.surface
	surface.prepare(sw)
	contacts := &sc.contacts
	if sw.SelfContact || sw.SweptSelfContact {
		contacts.prepare(sw)
	} else {
		contacts.diameter = 0
	}
	pos := growSlice(sc.pos, nParticles)
	prev := growSlice(sc.prev, nParticles)
	vel := growSlice(sc.vel, nParticles)
	sc.pos, sc.prev, sc.vel = pos, prev, vel
	for i := range sw.Particles {
		pos[i] = toVec3d(sw.Particles[i].Pos)
		vel[i] = toVec3d(sw.Particles[i].Vel)
	}

	hits := growSlice(sc.hits, nParticles)
	preHitVel := growSlice(sc.preHitVel, nParticles)
	sc.hits, sc.preHitVel = hits, preHitVel

	// Anchors move from the pose the previous Step ended at to their current pose over the substeps; anchorOf gives each particle its first anchor so a pinned particle can follow it.
	var anchorOf []int
	var anchorPos, anchorNrm []vec3d
	if len(sw.Anchors) > 0 {
		anchorOf = growSlice(sc.anchorOf, nParticles)
		sc.anchorOf = anchorOf
		for i := range anchorOf {
			anchorOf[i] = -1
		}
		for k := range sw.Anchors {
			a := &sw.Anchors[k]
			if !a.started {
				a.from, a.fromNormal, a.started = a.Anchor, a.Normal, true
			}
			if sw.validParticle(a.Particle) && anchorOf[a.Particle] < 0 {
				anchorOf[a.Particle] = k
			}
		}
		anchorPos = growSlice(sc.anchorPos, len(sw.Anchors))
		anchorNrm = growSlice(sc.anchorNrm, len(sw.Anchors))
		sc.anchorPos, sc.anchorNrm = anchorPos, anchorNrm
	}

	// Precompute world body shapes and bounds once for the step if World is set.
	var worldBodies []*Body
	var bodyShapes []Shape
	var bodyBounds []Box
	var dynBodies []dynCollisionBody
	var hasDynamicBodies bool
	var dynRestHits []dynRestitutionHit
	if sw.World != nil {
		worldBodies = sw.World.bodies
		bodyShapes = growSlice(sc.bodyShapes, len(worldBodies))
		bodyBounds = growSlice(sc.bodyBounds, len(worldBodies))
		sc.bodyShapes, sc.bodyBounds = bodyShapes, bodyBounds
		for i, b := range worldBodies {
			bodyShapes[i] = b.WorldShape()
			bodyBounds[i] = bodyShapes[i].Bounds()
		}
		dynBodies, hasDynamicBodies = initDynCollisionBodies(sw, worldBodies, tracked, dtSec, substeps)
		if hasDynamicBodies {
			dynRestHits = growSlice(sc.dynRestHits, nParticles)
			sc.dynRestHits = dynRestHits
		}
	}

	var pressGrad []vec3d
	var pressUsed []int
	var pressMark []int
	pressGen := 0
	if len(sw.Pressures) > 0 {
		pressGrad = growSlice(sc.pressGrad, nParticles)
		clear(pressGrad)
		pressMark = growSlice(sc.pressMark, nParticles)
		clear(pressMark)
		pressUsed = sc.pressUsed[:0]
		sc.pressGrad, sc.pressMark = pressGrad, pressMark
	}
	shapeDeltaBuf := sc.shapeDeltaBuf[:0]

	syncRigidAttached := func() {
		for ai := range sw.Attachments {
			att := &sw.Attachments[ai]
			ti := attachToTracked[ai]
			if ti < 0 || att.Compliance > 0 || sw.Particles[att.Particle].IsPinned() {
				continue
			}
			anchor, _ := tracked[ti].worldAnchor(att.LocalAnchor)
			pos[att.Particle] = anchor
		}
	}

	useColored := sw.Workers >= 1
	workers := sw.Workers
	if useColored {
		sw.ensureColoring(rigidAttachForParticle, attachToTracked, len(tracked))
	}

	runner := &sc.runner
	runner.sw = sw
	runner.pos = pos
	runner.prev = prev
	runner.vel = vel
	runner.hits = hits
	runner.preHitVel = preHitVel
	runner.anchorOf = anchorOf
	runner.anchorPos = anchorPos
	runner.rigidAttachForParticle = rigidAttachForParticle
	runner.attachToTracked = attachToTracked
	runner.attachedBodyOfParticle = attachedBodyOfParticle
	runner.tracked = tracked
	runner.extAccel = extAccel
	runner.aero = aero
	runner.dampFactor = dampFactor
	runner.particleDamp = particleDamp
	runner.h = h
	runner.invH = invH
	runner.invHSq = invHSq
	runner.worldBodies = worldBodies
	runner.bodyShapes = bodyShapes
	runner.bodyBounds = bodyBounds
	runner.dynBodies = dynBodies
	runner.dynRestHits = dynRestHits
	runner.hasDynamicBodies = hasDynamicBodies

	for s := range substeps {
		// Advance attached rigid bodies smoothly through their per-substep motion.
		for ti := range tracked {
			tracked[ti].curPos = tracked[ti].curPos.add(tracked[ti].stepDPos)
			if tracked[ti].stepDRot.lenSq() > 0 {
				tracked[ti].curRot = integrateQuatd(tracked[ti].curRot, tracked[ti].stepDRot)
			}
		}
		if hasDynamicBodies {
			clear(dynRestHits)
			for bi := range dynBodies {
				db := &dynBodies[bi]
				if !db.active {
					continue
				}
				db.substepCorrPos = vec3d{}
				db.substepCorrAng = vec3d{}
				db.substepTouched = false
				if db.trackedIdx >= 0 {
					tb := &tracked[db.trackedIdx]
					db.substepStartCOM = db.worldCOM()
					db.substepStartRot = db.curRot
					db.curPos = tb.curPos
					db.curRot = tb.curRot
					db.invIWorld = bodyWorldInvInertiaAt(db.body, db.curRot, db.locks)
					db.substepPreVel = db.curVel
					db.substepPreAng = db.curAngVel
				} else {
					db.substepStartCOM = db.worldCOM()
					db.substepStartRot = db.curRot
					db.substepPreVel = db.curVel
					db.substepPreAng = db.curAngVel
					db.curPos = db.curPos.add(db.stepDPos)
					if db.stepDRot.lenSq() > 0 {
						db.curRot = integrateQuatd(db.curRot, db.stepDRot)
						db.invIWorld = bodyWorldInvInertiaAt(db.body, db.curRot, db.locks)
					}
				}
				db.refreshBodyShape(&bodyShapes[bi], &bodyBounds[bi])
			}
		}
		if anchorOf != nil {
			sw.interpolateAnchors3D(float64(s+1)/float64(substeps), anchorPos, anchorNrm)
		}

		// Contact bias can modify prev during a solve. Preserve the true substep origin for mesh sweeps.
		if len(surface.start) > 0 {
			copy(surface.start, pos)
		}
		if aero != nil {
			aero.accumulate(sw, pos, vel, h)
		}
		// Predict particle positions.
		runner.kind = softTaskPredict
		if useColored && workers > 1 {
			runner.run(workers, nParticles)
		} else {
			runner.execRange(0, nParticles)
		}

		// Reset XPBD Lagrange multipliers for this substep.
		for i := range sw.Distances {
			sw.Distances[i].lambda = 0
		}
		for i := range sw.Bendings {
			sw.Bendings[i].lambda = 0
		}
		for i := range sw.Volumes {
			sw.Volumes[i].lambda = 0
		}
		for i := range sw.Pressures {
			sw.Pressures[i].lambda = 0
		}
		for i := range sw.ShapeMatchings {
			clear(sw.ShapeMatchings[i].lambdas)
		}
		for i := range sw.Attachments {
			sw.Attachments[i].lambda = 0
		}

		for iter := 0; iter < iters; iter++ {
			if useColored {
				// Distance constraints: solve independent graph-colored batches (alternating batch order).
				distBatches := sw.colorCache.dist.Batches
				distOrder := sw.colorCache.dist.Order
				runner.kind = softTaskDist
				runner.order = distOrder
				for bIdx := range distBatches {
					bi := bIdx
					if iter&1 == 1 {
						bi = len(distBatches) - 1 - bIdx
					}
					batch := distBatches[bi]
					runner.batchStart = batch.Start
					runner.run(workers, batch.End-batch.Start)
				}

				// Dihedral bending constraints in independent color batches.
				bendOrder := sw.colorCache.bend.Order
				runner.kind = softTaskBend
				runner.order = bendOrder
				for _, batch := range sw.colorCache.bend.Batches {
					runner.batchStart = batch.Start
					runner.run(workers, batch.End-batch.Start)
				}

				// Tetrahedral volume constraints in independent color batches.
				volOrder := sw.colorCache.vol.Order
				runner.kind = softTaskVol
				runner.order = volOrder
				for _, batch := range sw.colorCache.vol.Batches {
					runner.batchStart = batch.Start
					runner.run(workers, batch.End-batch.Start)
				}
			} else {
				// Distance constraints (alternating sweep order for fast chain convergence).
				nDist := len(sw.Distances)
				for k := 0; k < nDist; k++ {
					di := k
					if iter&1 == 1 {
						di = nDist - 1 - k
					}
					sw.solveDistance3D(&sw.Distances[di], pos, invHSq, rigidAttachForParticle, attachToTracked, tracked)
				}

				// Dihedral bending constraints.
				for bi := range sw.Bendings {
					sw.solveBending3D(&sw.Bendings[bi], pos, invHSq)
				}

				// Tetrahedral volume constraints.
				for vi := range sw.Volumes {
					sw.solveVolume3D(&sw.Volumes[vi], pos, invHSq)
				}
			}

			// Global closed-mesh volume/pressure constraints.
			for pi := range sw.Pressures {
				pressGen++
				pressUsed = sw.solvePressure3D(&sw.Pressures[pi], pos, invHSq, rigidAttachForParticle, pressGrad, pressUsed, pressMark, pressGen)
			}

			// Polar shape-matching constraints.
			for si := range sw.ShapeMatchings {
				shapeDeltaBuf = sw.solveShapeMatching3D(&sw.ShapeMatchings[si], pos, invHSq, substeps, iters, rigidAttachForParticle, shapeDeltaBuf)
			}

			// Compliant rigid attachments.
			for ai := range sw.Attachments {
				att := &sw.Attachments[ai]
				ti := attachToTracked[ai]
				if ti < 0 || att.Compliance <= 0 {
					continue
				}
				sw.solveCompliantAttachment3D(att, &tracked[ti], pos, invHSq)
			}

			syncRigidAttached()

			if anchorOf != nil {
				sw.solveAnchors3D(pos, anchorPos, anchorNrm, rigidAttachForParticle)
			}

			if contacts.diameter > 0 {
				contacts.solve(sw, pos, prev, rigidAttachForParticle)
			}
			if len(surface.features) != 0 {
				surface.solve(sw, pos, rigidAttachForParticle)
			}

			// Resolve collisions against 3D world bodies, triangle meshes, and heightfields.
			if sw.World != nil {
				if hasDynamicBodies {
					syncTrackedDynBodies(dynBodies, tracked, bodyShapes, bodyBounds)
				}
				runner.kind = softTaskCollide
				if useColored && workers > 1 && !hasDynamicBodies {
					runner.run(workers, nParticles)
				} else {
					runner.execRange(0, nParticles)
				}
			}
		}

		// A projection can push a neighboring feature into a new crossing. Rebuild bounds and settle residual contacts before computing velocities.
		if len(surface.features) > 0 {
			for range 8 {
				if !surface.solve(sw, pos, rigidAttachForParticle) {
					break
				}
			}
		}
		// Anchor limits are hard: collisions and contacts solved after them in the last iteration must not leave a particle past its max distance or behind its backstop.
		if anchorOf != nil {
			sw.solveAnchors3D(pos, anchorPos, anchorNrm, rigidAttachForParticle)
		}
		// Derive XPBD velocities from constrained displacements.
		runner.kind = softTaskVel
		if useColored && workers > 1 {
			runner.run(workers, nParticles)
		} else {
			runner.execRange(0, nParticles)
		}
		if hasDynamicBodies {
			finishDynSubstep(sw, dynBodies, dynRestHits, vel, extAccel, h, invH)
		}
	}

	for k := range sw.Anchors {
		a := &sw.Anchors[k]
		a.from, a.fromNormal = a.Anchor, a.Normal
	}

	// Write back particle state and clear accumulated forces.
	runner.kind = softTaskWrite
	if useColored && workers > 1 {
		runner.run(workers, nParticles)
	} else {
		runner.execRange(0, nParticles)
	}
	sw.Elapsed += dt
	sc.pressUsed = pressUsed[:0]
	sc.shapeDeltaBuf = shapeDeltaBuf[:0]
	runner.clearPointers()
	clear(attachedBodyOfParticle)
	clear(bodyShapes)
	clear(dynRestHits)

	// Write back two-way coupled rigid bodies and save pose history.
	invDt := 1.0 / dtSec
	for ti := range tracked {
		tb := &tracked[ti]
		b := tb.body
		if tb.staticOrKin {
			b.Pos = tb.targetPos.toVec3()
			b.Rot = tb.targetRot.toQuat()
		} else {
			b.Pos = tb.curPos.toVec3()
			b.Rot = tb.curRot.toQuat()
			b.refreshInvICache()
			if tb.corrPos.lenSq() > 0 || tb.corrAng.lenSq() > 0 {
				b.Wake()
				b.Vel = toVec3d(b.Vel).add(maskVec3dLinear(tb.corrPos.scale(invDt), tb.locks)).toVec3()
				if !b.allAngularLocked() {
					b.AngVel = toVec3d(b.AngVel).add(maskVec3dAngular(tb.corrAng.scale(invDt), tb.locks)).toVec3()
				}
			}
		}
		sw.saveBodyHistory(b, toVec3d(b.Pos), toQuatd(b.Rot))
	}
	if hasDynamicBodies {
		applyDynBodyWriteback(sw, dynBodies)
	}
	sw.pruneBodyHistory(worldBodies, tracked)
	clear(tracked)
	sc.tracked = tracked[:0]
}

// interpolateAnchors3D writes each anchor's pose at fraction t of the way from where the previous Step left it to its current Anchor and Normal into pos and nrm, exactly Anchor at t = 1, the normal renormalized (falling back to Normal where the blend vanishes, or zero when both do).
func (sw *SoftWorld) interpolateAnchors3D(t float64, pos, nrm []vec3d) {
	for k := range sw.Anchors {
		a := &sw.Anchors[k]
		from, to := toVec3d(a.from), toVec3d(a.Anchor)
		nFrom, nTo := toVec3d(a.fromNormal), toVec3d(a.Normal)
		if t >= 1 {
			from, nFrom = to, nTo
		}
		pos[k] = from.add(to.sub(from).scale(t))
		n := nFrom.add(nTo.sub(nFrom).scale(t))
		if l := n.len(); l > 1e-9 {
			nrm[k] = n.scale(1 / l)
		} else if l := nTo.len(); l > 1e-9 {
			nrm[k] = nTo.scale(1 / l)
		} else {
			nrm[k] = vec3d{}
		}
	}
}

// solveAnchors3D projects every free particle with an anchor in front of its backstop plane and then inside its max-distance sphere, at the anchor poses pos and nrm. Pinned particles follow their anchors in prediction, and rigidly attached ones follow their bodies.
func (sw *SoftWorld) solveAnchors3D(pos, anchorPos, anchorNrm []vec3d, rigidAttachForParticle []int) {
	for k := range sw.Anchors {
		a := &sw.Anchors[k]
		i := a.Particle
		if !sw.validParticle(i) || sw.Particles[i].IsPinned() || rigidAttachForParticle[i] >= 0 {
			continue
		}
		ap := anchorPos[k]
		if n := anchorNrm[k]; a.Backstop && n.lenSq() > 0 {
			plane := ap.sub(n.scale(float64(a.BackstopDistance)))
			if d := pos[i].sub(plane).dot(n); d < 0 {
				pos[i] = pos[i].sub(n.scale(d))
			}
		}
		if a.MaxDistance >= 0 {
			d := pos[i].sub(ap)
			r := float64(a.MaxDistance)
			if l := d.len(); l > r {
				if l > 1e-12 {
					pos[i] = ap.add(d.scale(r / l))
				} else {
					pos[i] = ap
				}
			}
		}
	}
}

func (sw *SoftWorld) solveDistance3D(
	c *DistanceConstraint,
	pos []vec3d,
	invHSq float64,
	rigidAttachForParticle []int,
	attachToTracked []int,
	tracked []trackedBody3D,
) {
	if c.Broken || !sw.validParticle(c.A) || !sw.validParticle(c.B) || c.A == c.B {
		return
	}
	pa := &sw.Particles[c.A]
	pb := &sw.Particles[c.B]

	attA := rigidAttachForParticle[c.A]
	attB := rigidAttachForParticle[c.B]
	if pa.IsPinned() {
		attA = -1
	}
	if pb.IsPinned() {
		attB = -1
	}

	var aPos, rA vec3d
	if attA >= 0 {
		aPos, rA = tracked[attachToTracked[attA]].worldAnchor(sw.Attachments[attA].LocalAnchor)
		pos[c.A] = aPos
	} else {
		aPos = pos[c.A]
	}

	var bPos, rB vec3d
	if attB >= 0 {
		bPos, rB = tracked[attachToTracked[attB]].worldAnchor(sw.Attachments[attB].LocalAnchor)
		pos[c.B] = bPos
	} else {
		bPos = pos[c.B]
	}

	d := bPos.sub(aPos)
	dist := d.len()
	if c.BreakStretch > 0 {
		limit := float64(c.BreakStretch)
		if c.RestLength > 0 {
			limit = float64(float64(c.RestLength) * float64(c.BreakStretch))
		}
		if dist > limit {
			c.Broken = true
			c.lambda = 0
			return
		}
	}
	if dist <= 1e-9 {
		return
	}
	err := dist - float64(c.RestLength)
	if c.MaxOnly && err <= 0 {
		return
	}

	n := d.scale(1.0 / dist)

	var wA, wB float64
	if attA >= 0 {
		wA = tracked[attachToTracked[attA]].generalizedInvMass(rA, n)
	} else {
		wA = pa.effectiveInvMass()
	}
	if attB >= 0 {
		wB = tracked[attachToTracked[attB]].generalizedInvMass(rB, n)
	} else {
		wB = pb.effectiveInvMass()
	}

	alphaTilde := float64(float64(c.Compliance) * invHSq)
	denom := wA + wB + alphaTilde
	if denom <= 1e-12 {
		return
	}
	dLambda := (-err - float64(alphaTilde*c.lambda)) / denom
	var newLambda float64
	if c.MaxOnly {
		newLambda = c.lambda + dLambda
		if newLambda > 0 {
			dLambda = -c.lambda
			newLambda = 0
		}
	} else {
		newLambda = c.lambda + dLambda
	}
	if c.MaxForce > 0 && float64((-newLambda)*invHSq) > float64(c.MaxForce) {
		c.Broken = true
		c.lambda = 0
		return
	}
	c.lambda = newLambda

	if attA >= 0 {
		tb := &tracked[attachToTracked[attA]]
		tb.applyPosImpulse(n.scale(-dLambda), rA)
		pos[c.A], _ = tb.worldAnchor(sw.Attachments[attA].LocalAnchor)
	} else if wA > 0 {
		pos[c.A] = pos[c.A].sub(n.scale(dLambda * wA))
	}

	if attB >= 0 {
		tb := &tracked[attachToTracked[attB]]
		tb.applyPosImpulse(n.scale(dLambda), rB)
		pos[c.B], _ = tb.worldAnchor(sw.Attachments[attB].LocalAnchor)
	} else if wB > 0 {
		pos[c.B] = pos[c.B].add(n.scale(dLambda * wB))
	}
}

// dihedralAngle3D returns the signed dihedral angle between triangles (a, b, c) and (b, a, d)
// around shared edge e = b - a. Coplanar triangles on opposite sides of (a, b) give 0.
func dihedralAngle3D(a, b, c, d vec3d) (float64, bool) {
	e := b.sub(a)
	eLen := e.len()
	if eLen <= 1e-9 {
		return 0, false
	}
	n1 := e.cross(c.sub(a))
	n2 := d.sub(a).cross(e)
	l1 := n1.len()
	l2 := n2.len()
	if l1 <= 1e-9 || l2 <= 1e-9 {
		return 0, false
	}
	u1 := n1.scale(1.0 / l1)
	u2 := n2.scale(1.0 / l2)
	eHat := e.scale(1.0 / eLen)
	sinA := u1.cross(u2).dot(eHat)
	cosA := u1.dot(u2)
	return detmath.Atan2(sinA, cosA), true
}

func wrapAngle3D(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a <= -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

func (sw *SoftWorld) solveBending3D(c *BendingConstraint, pos []vec3d, invHSq float64) {
	if !sw.validParticle(c.A) || !sw.validParticle(c.B) || !sw.validParticle(c.C) || !sw.validParticle(c.D) {
		return
	}
	wA := sw.Particles[c.A].effectiveInvMass()
	wB := sw.Particles[c.B].effectiveInvMass()
	wC := sw.Particles[c.C].effectiveInvMass()
	wD := sw.Particles[c.D].effectiveInvMass()
	if wA+wB+wC+wD <= 0 {
		return
	}

	pA, pB, pC, pD := pos[c.A], pos[c.B], pos[c.C], pos[c.D]
	e := pB.sub(pA)
	eLenSq := e.lenSq()
	if eLenSq <= 1e-12 {
		return
	}
	eLen := math.Sqrt(eLenSq)

	e1 := pC.sub(pA)
	e2 := pD.sub(pA)
	n1 := e.cross(e1)
	n2 := e2.cross(e)
	n1LenSq := n1.lenSq()
	n2LenSq := n2.lenSq()
	if n1LenSq <= 1e-12 || n2LenSq <= 1e-12 {
		return
	}

	u1 := n1.scale(1.0 / math.Sqrt(n1LenSq))
	u2 := n2.scale(1.0 / math.Sqrt(n2LenSq))
	eHat := e.scale(1.0 / eLen)
	phi := detmath.Atan2(u1.cross(u2).dot(eHat), u1.dot(u2))
	err := wrapAngle3D(phi - float64(c.RestAngle))

	// Exact singularity-free gradients of the signed dihedral angle (Bridson 2003 / XPBD).
	gC := n1.scale(-eLen / n1LenSq)
	gD := n2.scale(-eLen / n2LenSq)
	t1 := e1.dot(e) / eLenSq
	t2 := e2.dot(e) / eLenSq
	gB := gC.scale(-t1).add(gD.scale(-t2))
	gA := gC.scale(t1 - 1.0).add(gD.scale(t2 - 1.0))

	alphaTilde := float64(float64(c.Compliance) * invHSq)
	denom := float64(wA*gA.lenSq()) + float64(wB*gB.lenSq()) + float64(wC*gC.lenSq()) + float64(wD*gD.lenSq()) + alphaTilde
	if denom <= 1e-12 {
		return
	}
	dLambda := (-err - float64(alphaTilde*c.lambda)) / denom
	c.lambda += dLambda

	if wA > 0 {
		pos[c.A] = pos[c.A].add(gA.scale(dLambda * wA))
	}
	if wB > 0 {
		pos[c.B] = pos[c.B].add(gB.scale(dLambda * wB))
	}
	if wC > 0 {
		pos[c.C] = pos[c.C].add(gC.scale(dLambda * wC))
	}
	if wD > 0 {
		pos[c.D] = pos[c.D].add(gD.scale(dLambda * wD))
	}
}

func tetVolume3D(a, b, c, d vec3d) float64 {
	return b.sub(a).cross(c.sub(a)).dot(d.sub(a)) / 6.0
}

func (sw *SoftWorld) solveVolume3D(c *VolumeConstraint, pos []vec3d, invHSq float64) {
	if !sw.validParticle(c.A) || !sw.validParticle(c.B) || !sw.validParticle(c.C) || !sw.validParticle(c.D) {
		return
	}
	wA := sw.Particles[c.A].effectiveInvMass()
	wB := sw.Particles[c.B].effectiveInvMass()
	wC := sw.Particles[c.C].effectiveInvMass()
	wD := sw.Particles[c.D].effectiveInvMass()
	if wA+wB+wC+wD <= 0 {
		return
	}

	pA, pB, pC, pD := pos[c.A], pos[c.B], pos[c.C], pos[c.D]
	ab := pB.sub(pA)
	ac := pC.sub(pA)
	ad := pD.sub(pA)

	const inv6 = 1.0 / 6.0
	gD := ab.cross(ac).scale(inv6)
	gC := ad.cross(ab).scale(inv6)
	gB := ac.cross(ad).scale(inv6)
	gA := gB.add(gC).add(gD).scale(-1)

	vol := gD.dot(ad)
	err := vol - float64(c.RestVolume)

	alphaTilde := float64(float64(c.Compliance) * invHSq)
	denom := float64(wA*gA.lenSq()) + float64(wB*gB.lenSq()) + float64(wC*gC.lenSq()) + float64(wD*gD.lenSq()) + alphaTilde
	if denom <= 1e-12 {
		return
	}
	dLambda := (-err - float64(alphaTilde*c.lambda)) / denom
	c.lambda += dLambda

	if wA > 0 {
		pos[c.A] = pos[c.A].add(gA.scale(dLambda * wA))
	}
	if wB > 0 {
		pos[c.B] = pos[c.B].add(gB.scale(dLambda * wB))
	}
	if wC > 0 {
		pos[c.C] = pos[c.C].add(gC.scale(dLambda * wC))
	}
	if wD > 0 {
		pos[c.D] = pos[c.D].add(gD.scale(dLambda * wD))
	}
}

func (sw *SoftWorld) solveCompliantAttachment3D(att *RigidAttachment, tb *trackedBody3D, pos []vec3d, invHSq float64) {
	if !sw.validParticle(att.Particle) {
		return
	}
	p := &sw.Particles[att.Particle]
	anchor, r := tb.worldAnchor(att.LocalAnchor)
	d := pos[att.Particle].sub(anchor)
	dist := d.len()
	if dist <= 1e-9 {
		return
	}
	n := d.scale(1.0 / dist)

	wP := p.effectiveInvMass()
	wB := tb.generalizedInvMass(r, n)
	alphaTilde := float64(float64(att.Compliance) * invHSq)
	denom := wP + wB + alphaTilde
	if denom <= 1e-12 {
		return
	}
	dLambda := (-dist - float64(alphaTilde*att.lambda)) / denom
	att.lambda += dLambda

	if wP > 0 {
		pos[att.Particle] = pos[att.Particle].add(n.scale(dLambda * wP))
	}
	if !tb.staticOrKin {
		tb.applyPosImpulse(n.scale(-dLambda), r)
	}
}

func (sw *SoftWorld) resolveParticleCollisions3D(
	i int,
	pos, prev []vec3d,
	preVel vec3d,
	h float64,
	worldBodies []*Body,
	bodyShapes []Shape,
	bodyBounds []Box,
	dynBodies []dynCollisionBody,
	tracked []trackedBody3D,
	skipBody *Body,
	hitOut *collisionHit3D,
	dynRestHits []dynRestitutionHit,
) {
	p := &sw.Particles[i]
	pPinned := p.IsPinned()
	wP := p.effectiveInvMass()
	r := p.Radius
	if r < 1e-4 {
		r = 1e-4
	}

	applySurface := func(n vec3d, depth, surfaceFriction, surfaceRest float64, surfVel Vec3) {
		if depth <= 0 || pPinned {
			return
		}
		pos[i] = pos[i].add(n.scale(depth))

		mu := math.Sqrt(max(0, float64(p.Friction)) * max(0, surfaceFriction))
		if mu > 0 {
			disp := pos[i].sub(prev[i])
			if surfVel != (Vec3{}) {
				disp = disp.sub(toVec3d(surfVel).scale(h))
			}
			vn := disp.dot(n)
			tang := disp.sub(n.scale(vn))
			tLen := tang.len()
			if tLen > 1e-12 {
				maxSlide := mu * depth
				if tLen <= maxSlide {
					pos[i] = pos[i].sub(tang)
				} else {
					pos[i] = pos[i].sub(tang.scale(maxSlide / tLen))
				}
			}
		}

		rest := max(float64(p.Restitution), surfaceRest)
		if !hitOut.hit || rest > hitOut.rest {
			hitOut.hit = true
			hitOut.normal = n
			hitOut.rest = rest
		}
	}

	applyDynamicBody := func(bi int, c Contact, surfaceFriction, surfaceRest float64, surfVel Vec3) {
		depth := float64(c.Depth)
		if depth <= 0 || math.IsNaN(depth) || math.IsInf(depth, 0) {
			return
		}
		n := toVec3d(c.Normal)
		if !isFiniteVec3d(n) || n.lenSq() <= 1e-12 {
			return
		}
		db := &dynBodies[bi]
		contactPt := toVec3d(c.Point)
		lever := contactPt.sub(db.worldCOM())
		wB := db.generalizedInvMass(lever, n)
		wSum := wP + wB
		if wSum <= 1e-12 {
			return
		}

		// Split penetration depth into velocity-bearing approach vs pre-existing static overlap
		// (split-impulse depenetration) so overlapping initial poses separate cleanly without
		// injecting phantom kinetic energy (depth / h).
		dispP := pos[i].sub(prev[i])
		dispB := db.substepPointDisp(lever)
		if surfVel != (Vec3{}) {
			dispB = dispB.add(toVec3d(surfVel).scale(h))
		}
		approachDepth := -dispP.sub(dispB).dot(n)
		if approachDepth < 0 {
			approachDepth = 0
		}
		velDepth := min(depth, approachDepth)
		depenDepth := depth - velDepth

		dpN := velDepth / wSum
		movedBody := false
		if velDepth > 0 {
			if wP > 0 {
				pos[i] = pos[i].add(n.scale(dpN * wP))
			}
			if wB > 0 {
				movedBody = db.applyPosImpulse(n.scale(-dpN), lever, tracked, false)
			}
		}
		if depenDepth > 0 {
			dpDepen := depenDepth / wSum
			if wP > 0 {
				shift := n.scale(dpDepen * wP)
				pos[i] = pos[i].add(shift)
				prev[i] = prev[i].add(shift)
			}
			if wB > 0 {
				if db.applyPosImpulse(n.scale(-dpDepen), lever, tracked, true) {
					movedBody = true
				}
			}
		}

		mu := math.Sqrt(max(0, float64(p.Friction)) * max(0, surfaceFriction))
		if mu > 0 && dpN > 0 {
			dispP = pos[i].sub(prev[i])
			dispB = db.substepPointDisp(lever)
			if surfVel != (Vec3{}) {
				dispB = dispB.add(toVec3d(surfVel).scale(h))
			}
			relDisp := dispP.sub(dispB)
			vn := relDisp.dot(n)
			tang := relDisp.sub(n.scale(vn))
			tLen := tang.len()
			if tLen > 1e-12 {
				tDir := tang.scale(1.0 / tLen)
				wTB := db.generalizedInvMass(lever, tDir)
				wTSum := wP + wTB
				if wTSum > 1e-12 {
					dpT := min(tLen/wTSum, float64(mu*dpN))
					if wP > 0 {
						pos[i] = pos[i].sub(tDir.scale(dpT * wP))
					}
					if wTB > 0 {
						if db.applyPosImpulse(tDir.scale(dpT), lever, tracked, false) {
							movedBody = true
						}
					}
				}
			}
		}
		if movedBody {
			db.refreshBodyShape(&bodyShapes[bi], &bodyBounds[bi])
		}

		rest := max(float64(p.Restitution), surfaceRest)
		if rest > 0 && i < len(dynRestHits) {
			bVelPt := db.substepPreVel.add(db.substepPreAng.cross(lever))
			preRelVN := preVel.sub(bVelPt).dot(n)
			if preRelVN < 0 {
				rh := &dynRestHits[i]
				score := float64(rest * (-preRelVN))
				curScore := float64(rh.rest * (-rh.preRelVN))
				if !rh.hit || score > curScore {
					*rh = dynRestitutionHit{
						hit:       true,
						bodyIdx:   bi,
						normal:    n,
						contactPt: contactPt,
						preRelVN:  preRelVN,
						rest:      rest,
					}
				}
			}
		}
	}

	makeParticleShape := func() (Shape, Box) {
		sp := Sphere{Center: pos[i].toVec3(), Radius: r}
		s := SphereShape(sp)
		return s, s.Bounds()
	}

	// 1. World rigid/static/kinematic bodies (skipping triggers and attached body).
	pShape, pBounds := makeParticleShape()
	for bi, b := range worldBodies {
		if b == nil || b == skipBody || b.IsTrigger {
			continue
		}
		isDyn := bi < len(dynBodies) && dynBodies[bi].active
		if pPinned && !isDyn {
			continue
		}
		if !aabbOverlap(pBounds, bodyBounds[bi]) {
			continue
		}
		if b.Shape.Kind == ShapeCompound {
			ws := bodyShapes[bi]
			for ci, child := range ws.Children {
				if child.Trigger {
					continue
				}
				layerB, maskB, _ := b.childEffective(ci)
				if !canCollideMasks(p.Layer, p.Mask, layerB, maskB) {
					continue
				}
				cs := child.LocalShape()
				if !aabbOverlap(pBounds, cs.Bounds()) {
					continue
				}
				if c := testShapesSolid(pShape, cs); c.Hit {
					var sv Vec3
					if b.SurfaceVel != (Vec3{}) || b.SurfaceAngularVel != (Vec3{}) {
						sv = bodySurfacePointVel(b, c.Point.Sub(b.WorldCenterOfMass()))
					}
					childFriction, childRestitution := b.childSurface(ci)
					if isDyn {
						applyDynamicBody(bi, c, float64(childFriction), float64(childRestitution), sv)
					} else {
						applySurface(toVec3d(c.Normal), float64(c.Depth), float64(childFriction), float64(childRestitution), sv)
					}
					pShape, pBounds = makeParticleShape()
				}
			}
			continue
		}
		if !canCollideMasks(p.Layer, p.Mask, b.Layer, b.Mask) {
			continue
		}
		if c := TestShapes(pShape, bodyShapes[bi]); c.Hit {
			var sv Vec3
			if b.SurfaceVel != (Vec3{}) || b.SurfaceAngularVel != (Vec3{}) {
				sv = bodySurfacePointVel(b, c.Point.Sub(b.WorldCenterOfMass()))
			}
			if isDyn {
				applyDynamicBody(bi, c, float64(b.effectiveFriction()), float64(b.effectiveRestitution()), sv)
			} else {
				applySurface(toVec3d(c.Normal), float64(c.Depth), float64(b.effectiveFriction()), float64(b.effectiveRestitution()), sv)
			}
			pShape, pBounds = makeParticleShape()
		}
	}

	if pPinned {
		return
	}

	// 2. Static triangle meshes in World.
	for _, tm := range sw.World.triMeshes {
		if !canCollideMasks(p.Layer, p.Mask, tm.Layer, tm.Mask) {
			continue
		}
		if !aabbOverlap(pBounds, tm.Bounds) {
			continue
		}
		tm.queryTrianglesIndexed(pBounds, func(triIdx int, tri Triangle) {
			if !aabbOverlap(pBounds, tri.Bounds()) {
				return
			}
			if c := TestSphereTriangle(pShape.Sphere, tri); c.Hit {
				triFriction, triRestitution := tm.triangleSurface(triIdx)
				var sv Vec3
				if tm.SurfaceVel != (Vec3{}) || tm.SurfaceAngularVel != (Vec3{}) {
					sv = triMeshSurfacePointVel(tm, c.Point)
				}
				applySurface(toVec3d(c.Normal), float64(c.Depth), float64(triFriction), float64(triRestitution), sv)
				pShape, pBounds = makeParticleShape()
			}
		})
	}

	// 3. Static heightfields in World.
	for _, hf := range sw.World.heightfields {
		if !canCollideMasks(p.Layer, p.Mask, hf.Layer, hf.Mask) {
			continue
		}
		if !aabbOverlap(pBounds, hf.Bounds) {
			continue
		}
		hf.queryCellTriangles(pBounds, func(cx, cz, _ int, tri Triangle) {
			if !aabbOverlap(pBounds, tri.Bounds()) {
				return
			}
			if c := testShapeHeightfieldTriangle(pShape, tri); c.Hit {
				cellFriction, cellRestitution := hf.cellSurface(cx, cz)
				applySurface(toVec3d(c.Normal), float64(c.Depth), float64(cellFriction), float64(cellRestitution), Vec3{})
				pShape, pBounds = makeParticleShape()
			}
		})
	}
}
