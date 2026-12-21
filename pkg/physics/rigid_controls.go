package physics

import (
	"cmp"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

// oneWayRigidNormalMinDot is the minimum dot product between a contact normal
// (pointing from a one-way body toward the approaching body) and the one-way
// body's effective blocking normal for the contact to be treated as landing on
// the front side. It rejects perpendicular sides (dot == 0) and back faces
// (dot < 0) while accepting front faces up to 60 degrees off the blocking normal
// (such as circles touching corners or ramps).
const oneWayRigidNormalMinDot = 0.5

// PreSolveContact exposes a detected contact manifold to RigidWorld.PreSolve
// before velocity and push-out solving, allowing the callback to disable the
// contact for the current step or override its Friction, Restitution, and
// TangentSpeed.
type PreSolveContact struct {
	// BodyA and BodyB are the contacting bodies in RigidWorld.Bodies order.
	// For a contact with Tiles or TileLayers, Tile is true and BodyB is nil.
	BodyA, BodyB *RigidBody
	// ChildA and ChildB are the compound child indices on BodyA and BodyB
	// (0 for non-compound bodies).
	ChildA, ChildB int
	// Tile is true when BodyA contacts a tile from RigidWorld.Tiles or TileLayers.
	Tile      bool
	Col, Row  int
	TileFlags TileFlags
	// Point is the deepest contact point of the manifold in world space.
	Point core.Point
	// NormalX and NormalY form the unit contact normal pointing from BodyA
	// toward BodyB (or toward the tile).
	NormalX, NormalY float32
	// Depth is the maximum penetration depth across the manifold's points.
	Depth float32
	// ApproachSpeed is the fastest normal closing speed across the manifold's
	// points before solving, in pixels per second.
	ApproachSpeed float32
	// Friction is the combined Coulomb friction coefficient for this manifold.
	// Modifying it overrides friction for the current step; negative or
	// non-finite values are clamped to 0.
	Friction float32
	// Restitution is the combined coefficient of restitution for this manifold.
	// Modifying it overrides restitution for the current step; negative or
	// non-finite values are clamped to 0.
	Restitution float32
	// TangentSpeed is an optional per-step target tangential surface speed (in
	// pixels per second) applied along the contact tangent (-NormalY, NormalX),
	// producing conveyor-belt motion. Non-finite values are ignored.
	TangentSpeed float32

	disabled bool
}

// Disable suppresses this contact manifold for the current Step (no impulses,
// no push-out, no restitution, no warm-start caching, and no contact begin event).
func (c *PreSolveContact) Disable() {
	if c != nil {
		c.disabled = true
	}
}

// Disabled reports whether Disable has been called on c.
func (c *PreSolveContact) Disabled() bool {
	return c != nil && c.disabled
}

// SetAllowSleep sets whether b may fall asleep when resting. Disabling sleep
// wakes b immediately and keeps its contact/joint island awake while other
// islands sleep. Use this on a zero-initialized RigidBody literal before
// AddBody when disabling sleep (NewRigidBox, NewRigidCircle, and NewRigidBody
// initialize AllowSleep to true).
func (b *RigidBody) SetAllowSleep(allow bool) {
	if b == nil {
		return
	}
	b.AllowSleep = allow
	b.allowSleepSet = true
	if !allow {
		b.Wake()
	}
}

// EffectiveAllowSleep reports whether b is allowed to fall asleep when resting.
// On a zero-initialized RigidBody literal whose AllowSleep has not been set,
// this defaults to true.
func (b *RigidBody) EffectiveAllowSleep() bool {
	return b.allowsSleep()
}

func (b *RigidBody) allowsSleep() bool {
	return b != nil && (b.AllowSleep || !b.allowSleepSet)
}

// SetCenterOfMass overrides b's local center of mass (relative to (b.X, b.Y) at
// Angle 0) so ensureLocal does not overwrite the body's pose with Shape.Centroid.
// For dynamic bodies whose Inertia was derived automatically (not set manually),
// SetCenterOfMass shifts Inertia about the new center of mass via the
// parallel-axis theorem (I_custom = I_centroid + mass * |com - centroid|^2) and
// wakes b. Non-finite coordinates are ignored.
func (b *RigidBody) SetCenterOfMass(local core.Point) {
	if b == nil || !isFinitePoint(local) {
		return
	}
	b.CenterOfMass = local
	b.customCenterOfMass = true
	if b.Inertia == b.derivedInertia {
		b.Inertia = 0
		b.InvInertia = 0
		b.derivedInertia = 0
		b.derivedCOM = core.Point{}
	}
	if !b.fixed() {
		if hasFreeShape(b.Shape.Kind) {
			b.ensureLocal()
		}
		b.prepareMass()
		b.Wake()
	}
}

// ClearCenterOfMass resets b's custom center of mass override back to local
// origin (0, 0), recenters free shapes (Polygon, Capsule, Compound) onto
// Shape.Centroid while preserving their world-space geometry, and recomputes
// derived inertia for dynamic bodies.
func (b *RigidBody) ClearCenterOfMass() {
	if b == nil {
		return
	}
	b.CenterOfMass = core.Point{}
	b.customCenterOfMass = false
	if b.Inertia == b.derivedInertia {
		b.Inertia = 0
		b.InvInertia = 0
		b.derivedInertia = 0
		b.derivedCOM = core.Point{}
	}
	if hasFreeShape(b.Shape.Kind) && b.hasLocal {
		b.syncShape()
		b.hasLocal = false
		b.synced = Shape{}
		b.ensureLocal()
	}
	if !b.fixed() {
		b.prepareMass()
		b.Wake()
	}
}

// WorldCenterOfMass returns b's center of mass in world coordinates. When
// CenterOfMass is zero, this equals (b.X, b.Y).
func (b *RigidBody) WorldCenterOfMass() core.Point {
	if b == nil {
		return core.Point{}
	}
	x, y := b.worldCOM()
	return core.Point{X: core.Points(x), Y: core.Points(y)}
}

func (b *RigidBody) worldCOM() (float64, float64) {
	if b.CenterOfMass == (core.Point{}) {
		return float64(b.X), float64(b.Y)
	}
	s, c := detmath.Sincos(float64(b.Angle))
	lx, ly := float64(b.CenterOfMass.X), float64(b.CenterOfMass.Y)
	return float64(float64(b.X)+float64(lx*c)) - float64(ly*s),
		float64(float64(b.Y)+float64(lx*s)) + float64(ly*c)
}

// solverPivot returns the world-space point about which the dynamics solver
// integrates linear velocity and applies angular lever arms: WorldCenterOfMass
// for dynamic bodies, and (b.X, b.Y) for static/kinematic bodies (which move
// directly about (b.X, b.Y) via driveKinematic).
func (b *RigidBody) solverPivot() (float64, float64) {
	if b.fixed() || b.CenterOfMass == (core.Point{}) {
		return float64(b.X), float64(b.Y)
	}
	return b.worldCOM()
}

func poseCOM(p rigidPose, com core.Point) (float64, float64) {
	if com == (core.Point{}) {
		return float64(p.x), float64(p.y)
	}
	s, c := detmath.Sincos(float64(p.angle))
	lx, ly := float64(com.X), float64(com.Y)
	return float64(float64(p.x)+float64(lx*c)) - float64(ly*s),
		float64(float64(p.y)+float64(lx*s)) + float64(ly*c)
}

func posFromCOM(comX, comY, angle float64, com core.Point) (float64, float64) {
	if com == (core.Point{}) {
		return comX, comY
	}
	s, c := detmath.Sincos(angle)
	lx, ly := float64(com.X), float64(com.Y)
	return comX - (float64(lx*c) - float64(ly*s)),
		comY - (float64(lx*s) + float64(ly*c))
}

func (b *RigidBody) integrateStepPose(vx, vy, av, subH float64) {
	if b.fixed() || b.CenterOfMass == (core.Point{}) {
		b.X = float32(float64(b.X) + float64(vx*subH))
		b.Y = float32(float64(b.Y) + float64(vy*subH))
		b.Angle = float32(float64(b.Angle) + float64(av*subH))
		return
	}
	comX, comY := b.worldCOM()
	comX += float64(vx * subH)
	comY += float64(vy * subH)
	newAngle := float32(float64(b.Angle) + float64(av*subH))
	nx, ny := posFromCOM(comX, comY, float64(newAngle), b.CenterOfMass)
	b.X = float32(nx)
	b.Y = float32(ny)
	b.Angle = newAngle
}

func (b *RigidBody) applyPositionDelta(dx, dy, dAngle float64) {
	if b.fixed() || b.CenterOfMass == (core.Point{}) {
		b.X = float32(float64(b.X) + dx)
		b.Y = float32(float64(b.Y) + dy)
		b.Angle = float32(float64(b.Angle) + dAngle)
		return
	}
	comX, comY := b.worldCOM()
	comX += dx
	comY += dy
	newAngle := float32(float64(b.Angle) + dAngle)
	nx, ny := posFromCOM(comX, comY, float64(newAngle), b.CenterOfMass)
	b.X = float32(nx)
	b.Y = float32(ny)
	b.Angle = newAngle
}

// computeDerivedInertia computes b's rotational inertia about b.CenterOfMass
// from b.Shape and b.Mass using the parallel-axis theorem when CenterOfMass
// differs from the shape's local centroid.
func (b *RigidBody) computeDerivedInertia() float64 {
	if !(b.Mass > 0) || !isFinite32(b.Mass) {
		return 0
	}
	comX, comY := float64(b.CenterOfMass.X), float64(b.CenterOfMass.Y)
	if !isFinite64(comX) || !isFinite64(comY) {
		comX, comY = 0, 0
	}
	var inertia, lcx, lcy float64
	switch b.Shape.Kind {
	case ShapeBox:
		w, h := float64(b.Shape.Box.W), float64(b.Shape.Box.H)
		inertia = float64(b.Mass) * (float64(w*w) + float64(h*h)) / 12.0
	case ShapeCircle:
		r := float64(b.Shape.Circle.R)
		inertia = 0.5 * float64(b.Mass) * r * r
	case ShapeCompound:
		var children []CompoundChild
		if b.hasLocal && b.local.Kind == ShapeCompound && b.local.Compound != nil {
			children = b.local.Compound.Children
		} else if b.Shape.Compound != nil {
			children = b.Shape.Compound.Children
		}
		if len(children) > 0 {
			props := compoundResolvedMassProps(children)
			if props.Mass > 0 && props.Inertia > 0 {
				inertia = float64(b.Mass) * float64(props.Inertia) / float64(props.Mass)
				lcx, lcy = float64(props.CenterOfMass.X), float64(props.CenterOfMass.Y)
			}
		}
	default:
		s := b.Shape
		if b.hasLocal {
			s = b.local
		}
		inertia = float64(s.MomentOfInertia(b.Mass))
		if b.customCenterOfMass || comX != 0 || comY != 0 {
			cx, cy := s.Centroid()
			lcx, lcy = float64(cx), float64(cy)
		}
	}
	if !(inertia > 0) {
		return 0
	}
	if b.customCenterOfMass || comX != 0 || comY != 0 {
		dx := comX - lcx
		dy := comY - lcy
		distSq := float64(dx*dx) + float64(dy*dy)
		if distSq > 0 {
			inertia += float64(float64(b.Mass) * distSq)
		}
	}
	return inertia
}

// rigidOneWayNormal returns the unit blocking normal of one-way body b in world
// space (pointing out of its supporting face). When OneWayNormalX/Y are both 0
// or non-finite, it defaults to local up (0, -1) rotated by b.Angle.
func rigidOneWayNormal(b *RigidBody) (ux, uy float64) {
	if isFinite32(b.OneWayNormalX) && isFinite32(b.OneWayNormalY) {
		nx, ny := float64(b.OneWayNormalX), float64(b.OneWayNormalY)
		if l := detmath.Hypot(nx, ny); l > 0 {
			return nx / l, ny / l
		}
	}
	if b.Angle != 0 && isFinite32(b.Angle) {
		sn, cs := detmath.Sincos(float64(b.Angle))
		return sn, -cs
	}
	return 0, -1
}

// rigidOneWayMargin returns the entry margin in pixels for one-way RigidBody b
// during RigidWorld contact detection, defaulting to oneWayTileMargin when <= 0.
func rigidOneWayMargin(b *RigidBody) float64 {
	if isFinite32(b.OneWayMargin) && b.OneWayMargin > 0 {
		return float64(b.OneWayMargin)
	}
	return oneWayTileMargin
}

// IgnoreCollision registers a pair exception preventing contacts, continuous
// collision, and sensor overlaps between a and b in w. Nil, identical, or
// bodies not currently in w.Bodies are ignored safely. Wakes affected sleeping
// bodies and their islands.
func (w *RigidWorld) IgnoreCollision(a, b *RigidBody) {
	if w == nil || a == nil || b == nil || a == b {
		return
	}
	if !w.containsBody(a) || !w.containsBody(b) {
		return
	}
	if w.userIgnored == nil {
		w.userIgnored = make(map[[2]*RigidBody]struct{}, 8)
	}
	if _, exists := w.userIgnored[[2]*RigidBody{a, b}]; exists {
		return
	}
	w.userIgnored[[2]*RigidBody{a, b}] = struct{}{}
	w.userIgnored[[2]*RigidBody{b, a}] = struct{}{}
	a.wakeIfSleeping()
	b.wakeIfSleeping()
	w.wakePartners(a)
	w.wakePartners(b)
	w.allSleepingStable = false
}

// AllowCollision removes a pair exception previously registered with
// IgnoreCollision between a and b, waking affected sleeping bodies and their
// islands. Nil or identical bodies are ignored safely.
func (w *RigidWorld) AllowCollision(a, b *RigidBody) {
	if w == nil || a == nil || b == nil || a == b || len(w.userIgnored) == 0 {
		return
	}
	if _, exists := w.userIgnored[[2]*RigidBody{a, b}]; !exists {
		return
	}
	delete(w.userIgnored, [2]*RigidBody{a, b})
	delete(w.userIgnored, [2]*RigidBody{b, a})
	a.wakeIfSleeping()
	b.wakeIfSleeping()
	w.wakePartners(a)
	w.wakePartners(b)
	w.allSleepingStable = false
}

// IsCollisionIgnored reports whether a pair exception suppresses collisions
// between a and b in w.
func (w *RigidWorld) IsCollisionIgnored(a, b *RigidBody) bool {
	if w == nil || a == nil || b == nil || a == b || len(w.userIgnored) == 0 {
		return false
	}
	_, ok := w.userIgnored[[2]*RigidBody{a, b}]
	return ok
}

func (w *RigidWorld) containsBody(b *RigidBody) bool {
	for _, existing := range w.Bodies {
		if existing == b {
			return true
		}
	}
	return false
}

func (w *RigidWorld) cleanupBodyPairs(b *RigidBody) {
	if b == nil {
		return
	}
	for k := range w.userIgnored {
		if k[0] == b || k[1] == b {
			delete(w.userIgnored, k)
		}
	}
	for k := range w.oneWayPassThrough {
		if k[0] == b || k[1] == b {
			delete(w.oneWayPassThrough, k)
		}
	}
}

func (w *RigidWorld) isPairIgnored(a, b *RigidBody, jointIgnored map[[2]*RigidBody]struct{}) bool {
	if jointIgnored != nil {
		if _, skip := jointIgnored[[2]*RigidBody{a, b}]; skip {
			return true
		}
	}
	if len(w.userIgnored) > 0 {
		if _, skip := w.userIgnored[[2]*RigidBody{a, b}]; skip {
			return true
		}
	}
	return false
}

func (w *RigidWorld) shouldCollidePair(a, b *RigidBody) bool {
	if w.ShouldCollide == nil {
		return true
	}
	if a.index > b.index {
		a, b = b, a
	}
	return w.ShouldCollide(a, b)
}

func (w *RigidWorld) isOneWayPassThrough(a, b *RigidBody) bool {
	if len(w.oneWayPassThrough) == 0 {
		return false
	}
	_, ok := w.oneWayPassThrough[[2]*RigidBody{a, b}]
	return ok
}

func (w *RigidWorld) isPreSolveDisabled(a, b *RigidBody) bool {
	if len(w.scratch.preSolveDisabled) == 0 {
		return false
	}
	if _, dis := w.scratch.preSolveDisabled[rigidTouchKey{a: a, b: b}]; dis {
		return true
	}
	_, dis := w.scratch.preSolveDisabled[rigidTouchKey{a: b, b: a}]
	return dis
}

// oneWayBodyOf returns the one-way fixed body and its dynamic partner when
// exactly one of (a, b) is a static or kinematic OneWay body and the other is
// dynamic.
func oneWayBodyOf(a, b *RigidBody) (plat, dyn *RigidBody, platIsA bool) {
	if a.OneWay && a.fixed() && !b.fixed() {
		return a, b, true
	}
	if b.OneWay && b.fixed() && !a.fixed() {
		return b, a, false
	}
	return nil, nil, false
}

// filterOneWayPair filters manifolds[first:] for a pair where plat is a OneWay
// static/kinematic body and dyn is dynamic. It returns the updated manifolds
// slice and whether the pair is currently passing through from behind (which
// must be recorded in nextPassThrough so it never snaps/pops mid-overlap).
func (w *RigidWorld) filterOneWayPair(
	manifolds []rigidManifold,
	first int,
	a, b, plat, dyn *RigidBody,
	platIsA bool,
	gx, gy, h float64,
	heldPair bool,
) ([]rigidManifold, bool) {
	if first >= len(manifolds) {
		return manifolds, false
	}
	// Check whether any manifold in this pair has actual penetration (depth > 0);
	// purely speculative manifolds (depth <= 0, within speculativeDistance) must
	// never enter or sustain oneWayPassThrough.
	anyOverlap := false
	for k := first; k < len(manifolds) && !anyOverlap; k++ {
		m := &manifolds[k]
		for p := range m.count {
			if m.points[p].depth > 0 {
				anyOverlap = true
				break
			}
		}
	}
	// If this pair was already passing through on the previous step, keep
	// suppressing it while actual penetration persists.
	if w.isOneWayPassThrough(a, b) {
		if anyOverlap {
			return manifolds[:first], true
		}
		return manifolds[:first], false
	}
	ux, uy := rigidOneWayNormal(plat)
	margin := rigidOneWayMargin(plat)
	gScale := float64(dyn.EffectiveGravityScale())
	gDynX := float64(gx * gScale)
	gDynY := float64(gy * gScale)
	pivDX, pivDY := dyn.solverPivot()
	pivPX, pivPY := plat.solverPivot()

	dst := first
	for k := first; k < len(manifolds); k++ {
		m := &manifolds[k]
		// Normal pointing from plat toward dyn.
		nFromPX, nFromPY := -m.nx, -m.ny
		if platIsA {
			nFromPX, nFromPY = m.nx, m.ny
		}
		if float64(nFromPX*ux)+float64(nFromPY*uy) < oneWayRigidNormalMinDot {
			continue
		}
		if heldPair {
			manifolds[dst] = *m
			dst++
			continue
		}
		// Evaluate deepest point's penetration depth and relative velocity
		// along the platform's blocking normal u.
		deep := 0
		for p := 1; p < m.count; p++ {
			if m.points[p].depth > m.points[deep].depth {
				deep = p
			}
		}
		cp := &m.points[deep]
		rDX, rDY := cp.px-pivDX, cp.py-pivDY
		rPX, rPY := cp.px-pivPX, cp.py-pivPY
		vDX := float64(dyn.VX) - float64(float64(dyn.AngularVel)*rDY)
		vDY := float64(dyn.VY) + float64(float64(dyn.AngularVel)*rDX)
		vPX := float64(plat.VX) - float64(float64(plat.AngularVel)*rPY)
		vPY := float64(plat.VY) + float64(float64(plat.AngularVel)*rPX)
		relVX, relVY := vDX-vPX, vDY-vPY
		relAlongU := float64(relVX*ux) + float64(relVY*uy)
		// Reject a body moving from behind to front along +u (e.g. jumping up).
		if relAlongU > 1e-6 {
			continue
		}
		// Estimate one-step approach distance along -u (accounting for gravity
		// on the dynamic body and relative velocity with a moving platform).
		gAlongU := float64(gDynX*ux) + float64(gDynY*uy)
		approachSpeed := max(0, -(relAlongU + float64(gAlongU*h)))
		maxDepth := float64(approachSpeed*h) + margin
		if cp.depth > maxDepth {
			continue
		}
		manifolds[dst] = *m
		dst++
	}
	if dst == first {
		// Only enter pass-through when actual penetration exists; speculative
		// non-overlapping manifolds clear without poisoning subsequent landing.
		return manifolds[:first], anyOverlap
	}
	return manifolds[:dst], false
}

// ccdOneWayAllows reports whether a CCD impact with normal n (pointing from
// dynamic body b toward target) is allowed by one-way collision rules.
func ccdOneWayAllows(target *RigidBody, n vec2) bool {
	if !target.OneWay || !target.fixed() {
		return true
	}
	ux, uy := rigidOneWayNormal(target)
	// Normal from target toward b is -n.
	return float64((-n.x)*ux)+float64((-n.y)*uy) >= oneWayRigidNormalMinDot
}

// applyPreSolve invokes RigidWorld.PreSolve deterministically for each
// non-sentinel manifold before solving, removing disabled manifolds and
// applying sanitized Friction, Restitution, and TangentSpeed overrides.
func (w *RigidWorld) applyPreSolve(manifolds []rigidManifold) []rigidManifold {
	disabled := w.scratch.preSolveDisabled
	if disabled != nil {
		clear(disabled)
	}
	if w.PreSolve == nil || len(manifolds) == 0 {
		return manifolds
	}
	dst := 0
	for i := range manifolds {
		m := &manifolds[i]
		if m.count == 0 {
			// Zero-point tile wake sentinel: carry forward unchanged.
			manifolds[dst] = *m
			dst++
			continue
		}
		deep := 0
		for p := 1; p < m.count; p++ {
			if m.points[p].depth > m.points[deep].depth {
				deep = p
			}
		}
		origFric := float32(m.friction)
		origRest := float32(m.restitution)
		ev := PreSolveContact{
			BodyA:         m.a,
			BodyB:         m.b,
			ChildA:        m.childA,
			ChildB:        m.childB,
			Point:         core.Point{X: core.Points(m.points[deep].px), Y: core.Points(m.points[deep].py)},
			NormalX:       float32(m.nx),
			NormalY:       float32(m.ny),
			Depth:         float32(m.points[deep].depth),
			ApproachSpeed: float32(max(0, m.approach)),
			Friction:      origFric,
			Restitution:   origRest,
		}
		if grid, g, ok := w.tileSlotFor(m.b); ok {
			ev.BodyB = nil
			ev.Tile = true
			ev.Col, ev.Row = g.cellAt(m.sub)
			ev.TileFlags = tileFlagsOn(grid, g, ev.Col, ev.Row)
		}
		w.PreSolve(&ev)
		if ev.disabled {
			if disabled == nil {
				disabled = make(map[rigidTouchKey]struct{}, 8)
				w.scratch.preSolveDisabled = disabled
			}
			disabled[rigidTouchKey{a: m.a, b: m.b}] = struct{}{}
			continue
		}
		if ev.Friction != origFric {
			if isFinite32(ev.Friction) && ev.Friction > 0 {
				m.friction = float64(ev.Friction)
			} else {
				m.friction = 0
			}
		}
		if ev.Restitution != origRest {
			if isFinite32(ev.Restitution) && ev.Restitution > 0 {
				m.restitution = float64(ev.Restitution)
			} else {
				m.restitution = 0
			}
		}
		if ev.TangentSpeed != 0 && isFinite32(ev.TangentSpeed) {
			ts := float64(ev.TangentSpeed)
			tx, ty := -m.ny, m.nx
			m.hasSurfaceVel = true
			for k := range m.count {
				m.points[k].surfVX -= float64(ts * tx)
				m.points[k].surfVY -= float64(ts * ty)
			}
		}
		manifolds[dst] = *m
		dst++
	}
	out := manifolds[:dst]
	if len(disabled) > 0 && len(out) > 0 {
		// Drop any zero-point merged tile wake sentinel whose parent surface was
		// disabled by PreSolve so it cannot emit bogus (0,0) ContactBegin events,
		// suppress ContactEnd, or leave ghost entries in the contact cache.
		kept := 0
		for i := range out {
			m := &out[i]
			if m.count == 0 {
				if _, wasDisabled := disabled[rigidTouchKey{a: m.a, b: m.b}]; wasDisabled {
					hasSurface := false
					for j := range out {
						o := &out[j]
						if o.count > 0 && o.a == m.a && o.b == m.b && o.childA == m.childA && o.nx == m.nx && o.ny == m.ny {
							hasSurface = true
							break
						}
					}
					if !hasSurface {
						continue
					}
				}
			}
			out[kept] = *m
			kept++
		}
		out = out[:kept]
	}
	return out
}

// IgnoreCollision registers a pair exception preventing collisions between a
// and b during World.MoveAndSlide / World.MoveAndSlideWith. Nil, identical, or
// bodies not currently in w.Bodies are ignored safely.
func (w *World) IgnoreCollision(a, b *Body) {
	if w == nil || a == nil || b == nil || a == b {
		return
	}
	if !w.containsBody(a) || !w.containsBody(b) {
		return
	}
	if w.userIgnored == nil {
		w.userIgnored = make(map[[2]*Body]struct{}, 8)
	}
	w.userIgnored[[2]*Body{a, b}] = struct{}{}
	w.userIgnored[[2]*Body{b, a}] = struct{}{}
}

// AllowCollision removes a pair exception previously registered with
// IgnoreCollision between a and b. Nil or identical bodies are ignored safely.
func (w *World) AllowCollision(a, b *Body) {
	if w == nil || a == nil || b == nil || a == b || len(w.userIgnored) == 0 {
		return
	}
	delete(w.userIgnored, [2]*Body{a, b})
	delete(w.userIgnored, [2]*Body{b, a})
}

// IsCollisionIgnored reports whether a pair exception suppresses collisions
// between a and b in w.
func (w *World) IsCollisionIgnored(a, b *Body) bool {
	if w == nil || a == nil || b == nil || a == b || len(w.userIgnored) == 0 {
		return false
	}
	_, ok := w.userIgnored[[2]*Body{a, b}]
	return ok
}

func (w *World) containsBody(b *Body) bool {
	for _, existing := range w.Bodies {
		if existing == b {
			return true
		}
	}
	return false
}

func (w *World) cleanupBodyPairs(b *Body) {
	if b == nil || len(w.userIgnored) == 0 {
		return
	}
	for k := range w.userIgnored {
		if k[0] == b || k[1] == b {
			delete(w.userIgnored, k)
		}
	}
}

func canonicalIgnoredRigidPairs(m map[[2]*RigidBody]struct{}, bodyIdx map[*RigidBody]int) []IgnoredPairSnapshot {
	if len(m) == 0 {
		return nil
	}
	pairs := make([]IgnoredPairSnapshot, 0, len(m)/2)
	for k := range m {
		ia, okA := bodyIdx[k[0]]
		ib, okB := bodyIdx[k[1]]
		if !okA || !okB || ia >= ib {
			continue
		}
		pairs = append(pairs, IgnoredPairSnapshot{BodyAIndex: ia, BodyBIndex: ib})
	}
	if len(pairs) == 0 {
		return nil
	}
	slices.SortFunc(pairs, func(a, b IgnoredPairSnapshot) int {
		if c := cmp.Compare(a.BodyAIndex, b.BodyAIndex); c != 0 {
			return c
		}
		return cmp.Compare(a.BodyBIndex, b.BodyBIndex)
	})
	return pairs
}

func canonicalIgnoredWorldPairs(m map[[2]*Body]struct{}, bodyIdx map[*Body]int) []IgnoredPairSnapshot {
	if len(m) == 0 {
		return nil
	}
	pairs := make([]IgnoredPairSnapshot, 0, len(m)/2)
	for k := range m {
		ia, okA := bodyIdx[k[0]]
		ib, okB := bodyIdx[k[1]]
		if !okA || !okB || ia >= ib {
			continue
		}
		pairs = append(pairs, IgnoredPairSnapshot{BodyAIndex: ia, BodyBIndex: ib})
	}
	if len(pairs) == 0 {
		return nil
	}
	slices.SortFunc(pairs, func(a, b IgnoredPairSnapshot) int {
		if c := cmp.Compare(a.BodyAIndex, b.BodyAIndex); c != 0 {
			return c
		}
		return cmp.Compare(a.BodyBIndex, b.BodyBIndex)
	})
	return pairs
}
