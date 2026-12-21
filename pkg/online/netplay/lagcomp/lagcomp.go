package lagcomp

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

// Re-export the netplay identity types used by the compensator.

// PeerID identifies a connected peer.
type PeerID = netplay.PeerID

// EntityID identifies a replicated entity.
type EntityID = netplay.EntityID

// DefaultLagCompensationTicks is the default number of server ticks retained in the history ring when neither MaxTicks nor MaxWindow with TickRate is configured.
const DefaultLagCompensationTicks = 32

// DefaultMaxWindow is the default maximum wall-clock rewind window (250 ms) when TickRate is configured without MaxTicks or MaxWindow.
const DefaultMaxWindow = 250 * time.Millisecond

// DefaultTickRate is the default authoritative server simulation rate in ticks per second used to convert durations to ticks when TickRate is not configured.
const DefaultTickRate = 60.0

const maxDerivedTicks = 4096

// LagCompensationConfig controls the bounded history ring and rewind limits used by a LagCompensator.
type LagCompensationConfig struct {
	// MaxTicks is the number of server ticks retained in the fixed-size ring. When <= 0 and TickRate is positive and finite, MaxTicks is derived from MaxWindow (or DefaultMaxWindow when MaxWindow <= 0) as ceil(window * TickRate) + 1. Otherwise DefaultLagCompensationTicks is used.
	MaxTicks int
	// MaxWindow caps how far back in wall-clock time a query may rewind when TickRate is positive and finite (for example 250 ms). A non-positive value leaves the cap to MaxTicks unless MaxTicks <= 0 with positive TickRate, in which case DefaultMaxWindow applies.
	MaxWindow time.Duration
	// TickRate is the authoritative server simulation rate in ticks per second (Hz), used to convert MaxWindow and per-peer LinkStats / interpolation durations into tick bounds. Non-positive or non-finite values disable duration-derived window capping and fall back to DefaultTickRate in SetPeerRewindFromLink.
	TickRate float64
}

// HitVolume2D associates a 2D physics collision shape with a replicated entity.
type HitVolume2D struct {
	Entity EntityID
	Shape  physics.Shape
}

// HitVolume3D associates a 3D physics collision shape with a replicated entity.
type HitVolume3D struct {
	Entity EntityID
	Shape  physics3d.Shape
}

type lagSnapshot struct {
	tick  uint32
	two   []HitVolume2D
	three []HitVolume3D
}

// LagRewind reports the effective point in server history used by a rewound query and whether the client's request was clamped.
type LagRewind struct {
	// RequestedTick is the integer tick claimed by the client.
	RequestedTick uint32
	// RequestedAlpha is the interpolation fraction claimed by the client.
	RequestedAlpha float32
	// Tick is the effective integer tick used after clamping.
	Tick uint32
	// Alpha is the effective interpolation fraction in [0, 1) used after clamping.
	Alpha float32
	// Clamped reports whether the requested tick or alpha fell outside the allowed history window, per-peer rewind limit, or valid [0, 1] alpha range.
	Clamped bool
}

// LagHit2D is a rewound 2D raycast hit paired with its entity ID.
type LagHit2D struct {
	Entity EntityID
	Hit    physics.RaycastHit
}

// LagShapeCast2D is a rewound 2D shape-cast hit paired with its entity ID.
type LagShapeCast2D struct {
	Entity EntityID
	Hit    physics.ShapeCastHit
}

// LagOverlap2D is a rewound 2D overlap hit paired with its entity ID.
type LagOverlap2D struct {
	Entity  EntityID
	Contact physics.Contact
}

// LagHit3D is a rewound 3D raycast hit paired with its entity ID.
type LagHit3D struct {
	Entity EntityID
	Hit    physics3d.RaycastHit
}

// LagShapeCast3D is a rewound 3D shape-cast or sphere-cast hit paired with its entity ID.
type LagShapeCast3D struct {
	Entity EntityID
	Hit    physics3d.RaycastHit
}

// LagOverlap3D is a rewound 3D overlap hit paired with its entity ID.
type LagOverlap3D struct {
	Entity  EntityID
	Contact physics3d.Contact
}

// LagCompensator stores recent server hit volumes in a fixed-size tick ring and answers bounded, deterministic rewound queries. Call Record after each authoritative simulation step. Queries never mutate the history and exclude the supplied shooter entity.
type LagCompensator struct {
	maxTicks       int
	maxWindow      time.Duration
	tickRate       float64
	maxWindowTicks int
	ring           []lagSnapshot
	head           int
	count          int
	peerMax        map[PeerID]int
}

// NewLagCompensator creates a bounded server-side hit-volume history ring configured by cfg.
func NewLagCompensator(cfg LagCompensationConfig) *LagCompensator {
	rate := cfg.TickRate
	hasRate := validTickRate(rate)
	if !hasRate {
		rate = 0
	}

	window := cfg.MaxWindow
	if window < 0 {
		window = 0
	}

	maxTicks := cfg.MaxTicks
	maxWindowTicks := 0
	if hasRate {
		effectiveWindow := window
		if maxTicks <= 0 && effectiveWindow <= 0 {
			effectiveWindow = DefaultMaxWindow
		}
		if effectiveWindow > 0 {
			window = effectiveWindow
			maxWindowTicks = durationToTicks(effectiveWindow, rate)
			if maxTicks <= 0 {
				maxTicks = min(maxWindowTicks+1, maxDerivedTicks)
			}
		}
	}
	if maxTicks <= 0 {
		maxTicks = DefaultLagCompensationTicks
	}

	return &LagCompensator{
		maxTicks:       maxTicks,
		maxWindow:      window,
		tickRate:       rate,
		maxWindowTicks: maxWindowTicks,
		ring:           make([]lagSnapshot, maxTicks),
		peerMax:        make(map[PeerID]int),
	}
}

func validTickRate(r float64) bool {
	return !math.IsNaN(r) && !math.IsInf(r, 0) && r > 0
}

func durationToTicks(d time.Duration, rate float64) int {
	if d <= 0 || !validTickRate(rate) {
		return 0
	}
	v := math.Ceil((float64(d) * rate) / float64(time.Second))
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	if v > float64(maxDerivedTicks) {
		return maxDerivedTicks
	}
	return int(v)
}

func addDurationCapped(a, b time.Duration) time.Duration {
	if a <= 0 {
		return max(time.Duration(0), b)
	}
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func tickDelta(a, b uint32) int32 { return int32(a - b) }
func tickBefore(a, b uint32) bool { return int32(a-b) < 0 }
func tickAfter(a, b uint32) bool  { return int32(a-b) > 0 }

func (l *LagCompensator) ensureRing() {
	if l.maxTicks <= 0 {
		l.maxTicks = DefaultLagCompensationTicks
	}
	if len(l.ring) != l.maxTicks {
		l.ring = make([]lagSnapshot, l.maxTicks)
		l.head = 0
		l.count = 0
	}
}

func (l *LagCompensator) snapAt(i int) *lagSnapshot {
	return &l.ring[(l.head+i)%len(l.ring)]
}

// SetMaxTicks changes the retained history capacity and drops older snapshots immediately.
func (l *LagCompensator) SetMaxTicks(maxTicks int) {
	if l == nil {
		return
	}
	if maxTicks <= 0 {
		maxTicks = DefaultLagCompensationTicks
	}
	if maxTicks == l.maxTicks && len(l.ring) == maxTicks {
		return
	}
	newRing := make([]lagSnapshot, maxTicks)
	keep := min(l.count, maxTicks)
	start := l.count - keep
	for i := 0; i < keep; i++ {
		newRing[i] = *l.snapAt(start + i)
	}
	l.maxTicks = maxTicks
	l.ring = newRing
	l.head = 0
	l.count = keep
}

// MaxTicks returns the configured ring capacity in ticks.
func (l *LagCompensator) MaxTicks() int {
	if l == nil || l.maxTicks <= 0 {
		return DefaultLagCompensationTicks
	}
	return l.maxTicks
}

// MaxWindow returns the configured wall-clock rewind cap, or 0 if no wall-clock window is active.
func (l *LagCompensator) MaxWindow() time.Duration {
	if l == nil {
		return 0
	}
	return l.maxWindow
}

// TickRate returns the configured simulation tick rate in Hz, or 0 if unset.
func (l *LagCompensator) TickRate() float64 {
	if l == nil {
		return 0
	}
	return l.tickRate
}

// Len returns the number of snapshots currently retained in the history ring.
func (l *LagCompensator) Len() int {
	if l == nil {
		return 0
	}
	return l.count
}

// TickRange returns the oldest and latest tick currently retained in the ring, or (0, 0, false) when empty.
func (l *LagCompensator) TickRange() (oldest, latest uint32, ok bool) {
	if l == nil || l.count == 0 {
		return 0, 0, false
	}
	return l.snapAt(0).tick, l.snapAt(l.count - 1).tick, true
}

// SetPeerMaxRewind limits how many ticks peer may claim behind the latest recorded tick. A non-positive value removes the per-peer limit, leaving the history ring and MaxWindow as the effective cap.
func (l *LagCompensator) SetPeerMaxRewind(peer PeerID, ticks int) {
	if l == nil {
		return
	}
	if l.peerMax == nil {
		l.peerMax = make(map[PeerID]int)
	}
	if ticks <= 0 {
		delete(l.peerMax, peer)
		return
	}
	l.peerMax[peer] = ticks
}

// PeerMaxRewind returns the active per-peer rewind cap in ticks, or (0, false) when no per-peer cap is set.
func (l *LagCompensator) PeerMaxRewind(peer PeerID) (int, bool) {
	if l == nil || l.peerMax == nil {
		return 0, false
	}
	v, ok := l.peerMax[peer]
	return v, ok
}

// RemovePeer deletes any per-peer rewind cap associated with peer.
func (l *LagCompensator) RemovePeer(peer PeerID) {
	if l == nil || l.peerMax == nil {
		return
	}
	delete(l.peerMax, peer)
}

// SetPeerRewindFromLink computes and stores a per-peer rewind cap in ticks from the peer's measured transport LinkStats and interpolation delay, allowing RTT + 4*RTTVar + interpDelay converted at TickRate (or DefaultTickRate when TickRate is unset). The limit is always at least 1 tick and is capped by MaxWindow (when active) and MaxTicks-1 (when MaxTicks > 1). It returns the stored tick cap.
func (l *LagCompensator) SetPeerRewindFromLink(peer PeerID, stats netplay.LinkStats, interpDelay time.Duration) int {
	if l == nil {
		return 0
	}
	rate := l.tickRate
	if !validTickRate(rate) {
		rate = DefaultTickRate
	}
	rtt := max(time.Duration(0), stats.RTT)
	rttVar := max(time.Duration(0), stats.RTTVar)
	interp := max(time.Duration(0), interpDelay)
	var jitterMargin time.Duration
	if rttVar > math.MaxInt64/4 {
		jitterMargin = math.MaxInt64
	} else {
		jitterMargin = 4 * rttVar
	}
	total := addDurationCapped(addDurationCapped(rtt, jitterMargin), interp)

	ticks := max(1, durationToTicks(total, rate))
	if l.maxWindowTicks > 0 && ticks > l.maxWindowTicks {
		ticks = l.maxWindowTicks
	}
	if capTicks := l.MaxTicks() - 1; capTicks > 0 && ticks > capTicks {
		ticks = capTicks
	}
	l.SetPeerMaxRewind(peer, ticks)
	return ticks
}

func fillSnapshot(dst *lagSnapshot, tick uint32, two []HitVolume2D, three []HitVolume3D) {
	dst.tick = tick
	dst.two = append(dst.two[:0], two...)
	dst.three = append(dst.three[:0], three...)
	if !isSorted2D(dst.two) {
		slices.SortStableFunc(dst.two, func(a, b HitVolume2D) int { return cmp.Compare(a.Entity, b.Entity) })
	}
	if !isSorted3D(dst.three) {
		slices.SortStableFunc(dst.three, func(a, b HitVolume3D) int { return cmp.Compare(a.Entity, b.Entity) })
	}
}

func isSorted2D(s []HitVolume2D) bool {
	for i := 1; i < len(s); i++ {
		if s[i].Entity < s[i-1].Entity {
			return false
		}
	}
	return true
}

func isSorted3D(s []HitVolume3D) bool {
	for i := 1; i < len(s); i++ {
		if s[i].Entity < s[i-1].Entity {
			return false
		}
	}
	return true
}

// Record copies the supplied hit volume descriptors for tick into the fixed-size ring. Re-recording an existing tick replaces that snapshot in place, ticks older than a full ring are ignored, and steady-state monotonic calls reuse ring slice storage without heap allocations. Volumes are stably sorted by entity ID for deterministic query order.
func (l *LagCompensator) Record(tick uint32, two []HitVolume2D, three []HitVolume3D) {
	if l == nil {
		return
	}
	l.ensureRing()
	n := len(l.ring)

	if l.count == 0 {
		l.head = 0
		l.count = 1
		fillSnapshot(&l.ring[0], tick, two, three)
		return
	}

	latest := l.snapAt(l.count - 1)
	if tick == latest.tick {
		fillSnapshot(latest, tick, two, three)
		return
	}
	if tickAfter(tick, latest.tick) {
		if l.count < n {
			slot := l.snapAt(l.count)
			l.count++
			fillSnapshot(slot, tick, two, three)
		} else {
			slot := &l.ring[l.head]
			l.head = (l.head + 1) % n
			fillSnapshot(slot, tick, two, three)
		}
		return
	}

	// Out-of-order or re-recorded tick: binary search in wraparound-safe chronological order.
	lo, hi := 0, l.count
	for lo < hi {
		mid := lo + (hi-lo)/2
		if tickBefore(l.snapAt(mid).tick, tick) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < l.count && l.snapAt(lo).tick == tick {
		fillSnapshot(l.snapAt(lo), tick, two, three)
		return
	}
	if l.count < n {
		// Reuse the free slot's backing slices at the insertion position.
		recycled := *l.snapAt(l.count)
		for i := l.count; i > lo; i-- {
			*l.snapAt(i) = *l.snapAt(i - 1)
		}
		slot := l.snapAt(lo)
		*slot = recycled
		fillSnapshot(slot, tick, two, three)
		l.count++
		return
	}
	// Ring is full: if tick is older than the oldest retained tick, drop it.
	if lo == 0 {
		return
	}
	// Evict logical index 0 and shift [1..lo-1] left by 1, reusing slot 0's slices at lo-1.
	recycled := *l.snapAt(0)
	for i := 0; i < lo-1; i++ {
		*l.snapAt(i) = *l.snapAt(i + 1)
	}
	slot := l.snapAt(lo - 1)
	*slot = recycled
	fillSnapshot(slot, tick, two, three)
}

// Clear drops all recorded server history while retaining the ring buffer's allocated capacity.
func (l *LagCompensator) Clear() {
	if l == nil {
		return
	}
	for i := 0; i < l.count; i++ {
		s := l.snapAt(i)
		s.two = s.two[:0]
		s.three = s.three[:0]
	}
	l.head = 0
	l.count = 0
}

// RewindView is a lightweight, read-only view of the compensator's history at a single clamped point in time. Passing a RewindView or running its *Into queries performs no heap allocations for primitive shapes. A RewindView remains valid until the next mutating call on the LagCompensator (Record, SetMaxTicks, or Clear).
type RewindView struct {
	info    LagRewind
	a, b    *lagSnapshot
	interpT float32
}

// Rewind returns the effective tick, interpolation fraction, and clamp status for v.
func (v RewindView) Rewind() LagRewind { return v.info }

// Valid reports whether v references a recorded history snapshot.
func (v RewindView) Valid() bool { return v.a != nil }

// Rewind resolves peer's claimed (tick, alpha) against the retained ring, MaxWindow, and any per-peer rewind cap, returning a zero-allocation RewindView ready for raycast, shape/sphere cast, overlap, or volume inspection queries.
func (l *LagCompensator) Rewind(peer PeerID, tick uint32, alpha float32) RewindView {
	info := LagRewind{
		RequestedTick:  tick,
		RequestedAlpha: alpha,
		Tick:           tick,
	}
	if l == nil || l.count == 0 {
		return RewindView{info: info}
	}

	clamped := false
	effAlpha := alpha
	if math.IsNaN(float64(effAlpha)) || math.IsInf(float64(effAlpha), 0) {
		effAlpha = 0
		clamped = true
	} else if effAlpha < 0 {
		effAlpha = 0
		clamped = true
	} else if effAlpha > 1 {
		effAlpha = 1
		clamped = true
	}

	oldest := l.snapAt(0).tick
	latest := l.snapAt(l.count - 1).tick
	span := int64(tickDelta(latest, oldest))
	reqOffset := float64(tickDelta(tick, oldest)) + float64(effAlpha)

	minOffset := 0.0
	if l.maxWindowTicks > 0 {
		if winMin := float64(span) - float64(l.maxWindowTicks); winMin > minOffset {
			minOffset = winMin
		}
	}
	if l.peerMax != nil {
		if limit := l.peerMax[peer]; limit > 0 {
			if peerMin := float64(span) - float64(limit); peerMin > minOffset {
				minOffset = peerMin
			}
		}
	}
	maxOffset := float64(span)

	if reqOffset < minOffset {
		reqOffset = minOffset
		clamped = true
	}
	if reqOffset > maxOffset {
		reqOffset = maxOffset
		clamped = true
	}

	whole := int64(math.Floor(reqOffset))
	frac := float32(reqOffset - float64(whole))
	if frac < 0 {
		frac = 0
	}
	if frac >= 1 {
		whole++
		frac = 0
	}
	info.Tick = oldest + uint32(whole)
	info.Alpha = frac
	info.Clamped = clamped

	// Binary search for the largest snapshot index with tick offset <= reqOffset.
	lo, hi := 0, l.count-1
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if float64(tickDelta(l.snapAt(mid).tick, oldest)) <= reqOffset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}

	a := l.snapAt(lo)
	b := a
	var interpT float32
	if lo+1 < l.count {
		next := l.snapAt(lo + 1)
		aOff := float64(tickDelta(a.tick, oldest))
		bOff := float64(tickDelta(next.tick, oldest))
		if reqOffset > aOff && bOff > aOff {
			b = next
			interpT = float32((reqOffset - aOff) / (bOff - aOff))
			if interpT < 0 {
				interpT = 0
			} else if interpT > 1 {
				interpT = 1
			}
		}
	}

	return RewindView{
		info:    info,
		a:       a,
		b:       b,
		interpT: interpT,
	}
}

func lerp32(a, b, t float32) float32 {
	return a + (b-a)*t
}

func lerpVec3(a, b physics3d.Vec3, t float32) physics3d.Vec3 {
	return physics3d.Vec3{
		X: lerp32(a.X, b.X, t),
		Y: lerp32(a.Y, b.Y, t),
		Z: lerp32(a.Z, b.Z, t),
	}
}

func lerpShape2D(a, b *physics.Shape, alpha float32) physics.Shape {
	if alpha <= 0 {
		return *a
	}
	if alpha >= 1 {
		return *b
	}
	if a.Kind != b.Kind {
		if alpha < 0.5 {
			return *a
		}
		return *b
	}
	switch a.Kind {
	case physics.ShapeBox:
		return physics.BoxShape(physics.Box{
			X: lerp32(a.Box.X, b.Box.X, alpha),
			Y: lerp32(a.Box.Y, b.Box.Y, alpha),
			W: lerp32(a.Box.W, b.Box.W, alpha),
			H: lerp32(a.Box.H, b.Box.H, alpha),
		})
	case physics.ShapeCircle:
		return physics.CircleShape(physics.Circle{
			X: lerp32(a.Circle.X, b.Circle.X, alpha),
			Y: lerp32(a.Circle.Y, b.Circle.Y, alpha),
			R: lerp32(a.Circle.R, b.Circle.R, alpha),
		})
	case physics.ShapeCapsule:
		return physics.CapsuleShape(physics.Capsule{
			X1: lerp32(a.Capsule.X1, b.Capsule.X1, alpha),
			Y1: lerp32(a.Capsule.Y1, b.Capsule.Y1, alpha),
			X2: lerp32(a.Capsule.X2, b.Capsule.X2, alpha),
			Y2: lerp32(a.Capsule.Y2, b.Capsule.Y2, alpha),
			R:  lerp32(a.Capsule.R, b.Capsule.R, alpha),
		})
	case physics.ShapeSegment:
		return physics.SegmentShape(physics.Segment{
			X1: lerp32(a.Segment.X1, b.Segment.X1, alpha),
			Y1: lerp32(a.Segment.Y1, b.Segment.Y1, alpha),
			X2: lerp32(a.Segment.X2, b.Segment.X2, alpha),
			Y2: lerp32(a.Segment.Y2, b.Segment.Y2, alpha),
		})
	case physics.ShapePolygon:
		if a.Polygon.Count == b.Polygon.Count && a.Polygon.Count > 0 {
			poly := physics.Polygon{
				Count:  a.Polygon.Count,
				Radius: lerp32(a.Polygon.Radius, b.Polygon.Radius, alpha),
			}
			for i := 0; i < poly.Count; i++ {
				poly.Vertices[i] = core.Point{
					X: core.Points(lerp32(float32(a.Polygon.Vertices[i].X), float32(b.Polygon.Vertices[i].X), alpha)),
					Y: core.Points(lerp32(float32(a.Polygon.Vertices[i].Y), float32(b.Polygon.Vertices[i].Y), alpha)),
				}
			}
			return physics.PolygonShape(poly)
		}
		ba, bb := a.Bounds(), b.Bounds()
		ax, ay := ba.Center()
		bx, by := bb.Center()
		return a.Translated((bx-ax)*alpha, (by-ay)*alpha)
	default:
		ba, bb := a.Bounds(), b.Bounds()
		ax, ay := ba.Center()
		bx, by := bb.Center()
		return a.Translated((bx-ax)*alpha, (by-ay)*alpha)
	}
}

func lerpShape3D(a, b *physics3d.Shape, alpha float32) physics3d.Shape {
	if alpha <= 0 {
		return *a
	}
	if alpha >= 1 {
		return *b
	}
	if a.Kind != b.Kind {
		if alpha < 0.5 {
			return *a
		}
		return *b
	}
	switch a.Kind {
	case physics3d.ShapeSphere:
		return physics3d.SphereShape(physics3d.Sphere{
			Center: lerpVec3(a.Sphere.Center, b.Sphere.Center, alpha),
			Radius: lerp32(a.Sphere.Radius, b.Sphere.Radius, alpha),
		})
	case physics3d.ShapeBox:
		rot := physics3d.Quat{}
		if !a.Rot.IsIdentity() || !b.Rot.IsIdentity() {
			rot = a.Rot.Slerp(b.Rot, alpha)
		}
		return physics3d.Shape{
			Kind: physics3d.ShapeBox,
			Box: physics3d.Box{
				Center:      lerpVec3(a.Box.Center, b.Box.Center, alpha),
				HalfExtents: lerpVec3(a.Box.HalfExtents, b.Box.HalfExtents, alpha),
			},
			Rot: rot,
		}
	case physics3d.ShapeCapsule:
		return physics3d.CapsuleShape(physics3d.Capsule{
			A:      lerpVec3(a.Capsule.A, b.Capsule.A, alpha),
			B:      lerpVec3(a.Capsule.B, b.Capsule.B, alpha),
			Radius: lerp32(a.Capsule.Radius, b.Capsule.Radius, alpha),
		})
	case physics3d.ShapeCylinder:
		return physics3d.CylinderShape(physics3d.Cylinder{
			A:      lerpVec3(a.Cylinder.A, b.Cylinder.A, alpha),
			B:      lerpVec3(a.Cylinder.B, b.Cylinder.B, alpha),
			Radius: lerp32(a.Cylinder.Radius, b.Cylinder.Radius, alpha),
		})
	case physics3d.ShapeTaperedCapsule:
		return physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{
			A:       lerpVec3(a.TaperedCapsule.A, b.TaperedCapsule.A, alpha),
			B:       lerpVec3(a.TaperedCapsule.B, b.TaperedCapsule.B, alpha),
			RadiusA: lerp32(a.TaperedCapsule.RadiusA, b.TaperedCapsule.RadiusA, alpha),
			RadiusB: lerp32(a.TaperedCapsule.RadiusB, b.TaperedCapsule.RadiusB, alpha),
		})
	case physics3d.ShapeTaperedCylinder:
		return physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{
			A:       lerpVec3(a.TaperedCylinder.A, b.TaperedCylinder.A, alpha),
			B:       lerpVec3(a.TaperedCylinder.B, b.TaperedCylinder.B, alpha),
			RadiusA: lerp32(a.TaperedCylinder.RadiusA, b.TaperedCylinder.RadiusA, alpha),
			RadiusB: lerp32(a.TaperedCylinder.RadiusB, b.TaperedCylinder.RadiusB, alpha),
		})
	case physics3d.ShapeConvexHull:
		h := a.Hull
		h.Center = lerpVec3(a.Hull.Center, b.Hull.Center, alpha)
		rot := physics3d.Quat{}
		if !a.Rot.IsIdentity() || !b.Rot.IsIdentity() {
			rot = a.Rot.Slerp(b.Rot, alpha)
		}
		return physics3d.Shape{Kind: physics3d.ShapeConvexHull, Hull: h, Rot: rot}
	default:
		ba, bb := a.Bounds(), b.Bounds()
		d := bb.Center.Sub(ba.Center).Scale(alpha)
		return a.Translated(d)
	}
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFinitePoint(p core.Point) bool {
	return isFinite32(float32(p.X)) && isFinite32(float32(p.Y))
}

func isFiniteVec3(v physics3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

func isFiniteQuat(q physics3d.Quat) bool {
	return isFinite32(q.X) && isFinite32(q.Y) && isFinite32(q.Z) && isFinite32(q.W)
}

func isValidRay3D(r physics3d.Ray) bool {
	return isFiniteVec3(r.Origin) && isFiniteVec3(r.Dir) && isFinite32(r.MaxDist) && r.MaxDist > 0
}

func isValidQuery2D(s physics.Shape) bool {
	if s.Empty() {
		return false
	}
	switch s.Kind {
	case physics.ShapeBox:
		return isFinite32(s.Box.X) && isFinite32(s.Box.Y) && isFinite32(s.Box.W) && isFinite32(s.Box.H)
	case physics.ShapeCircle:
		return isFinite32(s.Circle.X) && isFinite32(s.Circle.Y) && isFinite32(s.Circle.R)
	case physics.ShapeCapsule:
		return isFinite32(s.Capsule.X1) && isFinite32(s.Capsule.Y1) && isFinite32(s.Capsule.X2) && isFinite32(s.Capsule.Y2) && isFinite32(s.Capsule.R)
	case physics.ShapeSegment:
		return isFinite32(s.Segment.X1) && isFinite32(s.Segment.Y1) && isFinite32(s.Segment.X2) && isFinite32(s.Segment.Y2)
	case physics.ShapePolygon:
		if !isFinite32(s.Polygon.Radius) || s.Polygon.Radius < 0 {
			return false
		}
		for i := 0; i < s.Polygon.Count; i++ {
			if !isFinitePoint(s.Polygon.Vertices[i]) {
				return false
			}
		}
		return true
	case physics.ShapeChain:
		if s.Chain == nil {
			return false
		}
		for _, p := range s.Chain.Points {
			if !isFinitePoint(p) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isValidQuery3D(s physics3d.Shape) bool {
	switch s.Kind {
	case physics3d.ShapeSphere:
		return isFiniteVec3(s.Sphere.Center) && isFinite32(s.Sphere.Radius) && s.Sphere.Radius > 0
	case physics3d.ShapeBox:
		return isFiniteVec3(s.Box.Center) && isFiniteVec3(s.Box.HalfExtents) && s.Box.HalfExtents.X > 0 && s.Box.HalfExtents.Y > 0 && s.Box.HalfExtents.Z > 0 && isFiniteQuat(s.Rot)
	case physics3d.ShapeCapsule:
		return isFiniteVec3(s.Capsule.A) && isFiniteVec3(s.Capsule.B) && isFinite32(s.Capsule.Radius) && s.Capsule.Radius > 0
	case physics3d.ShapeCylinder:
		return isFiniteVec3(s.Cylinder.A) && isFiniteVec3(s.Cylinder.B) && isFinite32(s.Cylinder.Radius) && s.Cylinder.Radius > 0
	case physics3d.ShapeTaperedCapsule:
		return isFiniteVec3(s.TaperedCapsule.A) && isFiniteVec3(s.TaperedCapsule.B) &&
			isFinite32(s.TaperedCapsule.RadiusA) && isFinite32(s.TaperedCapsule.RadiusB) &&
			s.TaperedCapsule.RadiusA >= 0 && s.TaperedCapsule.RadiusB >= 0 &&
			max(s.TaperedCapsule.RadiusA, s.TaperedCapsule.RadiusB) > 0
	case physics3d.ShapeTaperedCylinder:
		return isFiniteVec3(s.TaperedCylinder.A) && isFiniteVec3(s.TaperedCylinder.B) &&
			isFinite32(s.TaperedCylinder.RadiusA) && isFinite32(s.TaperedCylinder.RadiusB) &&
			s.TaperedCylinder.RadiusA >= 0 && s.TaperedCylinder.RadiusB >= 0 &&
			max(s.TaperedCylinder.RadiusA, s.TaperedCylinder.RadiusB) > 0 &&
			s.TaperedCylinder.B.Sub(s.TaperedCylinder.A).LenSq() > 1e-12
	case physics3d.ShapeConvexHull:
		return isFiniteVec3(s.Hull.Center) && isFiniteQuat(s.Rot)
	case physics3d.ShapeCompound:
		if len(s.Children) == 0 {
			return false
		}
		for _, c := range s.Children {
			if !isFiniteVec3(c.Offset) || !isFiniteQuat(c.Rot) || !isValidQuery3D(c.Shape) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// Volumes2DInto appends the interpolated 2D hit volumes at v's rewound time to dst, excluding exclude when non-zero (or matching any volume whose Entity == exclude). Useful for custom queries or debug drawing of rewound hurtboxes. Reusing dst keeps primitive shapes allocation-free.
func (v RewindView) Volumes2DInto(dst []HitVolume2D, exclude EntityID) []HitVolume2D {
	if v.a == nil {
		return dst
	}
	aSlice := v.a.two
	bSlice := v.b.two
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == exclude {
			continue
		}
		shape := vol.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape2D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			}
		}
		dst = append(dst, HitVolume2D{Entity: vol.Entity, Shape: shape})
	}
	return dst
}

// Volumes3DInto appends the interpolated 3D hit volumes at v's rewound time to dst, excluding exclude. Useful for custom queries or debug drawing of rewound hurtboxes. Reusing dst keeps primitive shapes allocation-free.
func (v RewindView) Volumes3DInto(dst []HitVolume3D, exclude EntityID) []HitVolume3D {
	if v.a == nil {
		return dst
	}
	aSlice := v.a.three
	bSlice := v.b.three
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == exclude {
			continue
		}
		shape := vol.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape3D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			}
		}
		dst = append(dst, HitVolume3D{Entity: vol.Entity, Shape: shape})
	}
	return dst
}

// Raycast2D queries 2D hit volumes at v's rewound time and returns a newly allocated slice sorted by ascending Hit.T then EntityID.
func (v RewindView) Raycast2D(shooter EntityID, from, to core.Point) []LagHit2D {
	return v.Raycast2DInto(nil, shooter, from, to)
}

// Raycast2DInto appends rewound 2D raycast hits to dst, sorted by ascending Hit.T then EntityID. Reusing dst keeps the query allocation-free for primitive physics shapes.
func (v RewindView) Raycast2DInto(dst []LagHit2D, shooter EntityID, from, to core.Point) []LagHit2D {
	if v.a == nil || !isFinitePoint(from) || !isFinitePoint(to) {
		return dst
	}
	base := len(dst)
	hits := dst
	aSlice := v.a.two
	bSlice := v.b.two
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape2D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if h, ok := physics.RaycastShape(from, to, shape); ok {
			hits = append(hits, LagHit2D{Entity: vol.Entity, Hit: h})
		}
	}
	if len(hits)-base > 1 {
		slices.SortFunc(hits[base:], func(a, b LagHit2D) int {
			if c := cmp.Compare(a.Hit.T, b.Hit.T); c != 0 {
				return c
			}
			return cmp.Compare(a.Entity, b.Entity)
		})
	}
	return hits
}

// ShapeCast2D sweeps moving by (dx, dy) against 2D hit volumes at v's rewound time and returns a newly allocated slice sorted by ascending Hit.Fraction then EntityID.
func (v RewindView) ShapeCast2D(shooter EntityID, moving physics.Shape, dx, dy float32) []LagShapeCast2D {
	return v.ShapeCast2DInto(nil, shooter, moving, dx, dy)
}

// ShapeCast2DInto sweeps moving by (dx, dy) against 2D hit volumes at v's rewound time and appends hits to dst, sorted by ascending Hit.Fraction then EntityID. Reusing dst keeps the query allocation-free for primitive shapes supported by physics.ShapeCastShape.
func (v RewindView) ShapeCast2DInto(dst []LagShapeCast2D, shooter EntityID, moving physics.Shape, dx, dy float32) []LagShapeCast2D {
	if v.a == nil || !isFinite32(dx) || !isFinite32(dy) {
		return dst
	}
	base := len(dst)
	hits := dst
	aSlice := v.a.two
	bSlice := v.b.two
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape2D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if h, ok := physics.ShapeCastShape(moving, dx, dy, shape); ok {
			hits = append(hits, LagShapeCast2D{Entity: vol.Entity, Hit: h})
		}
	}
	if len(hits)-base > 1 {
		slices.SortFunc(hits[base:], func(a, b LagShapeCast2D) int {
			if c := cmp.Compare(a.Hit.Fraction, b.Hit.Fraction); c != 0 {
				return c
			}
			return cmp.Compare(a.Entity, b.Entity)
		})
	}
	return hits
}

// Overlap2D tests query against 2D hit volumes at v's rewound time and returns a newly allocated slice in ascending EntityID order.
func (v RewindView) Overlap2D(shooter EntityID, query physics.Shape) []LagOverlap2D {
	return v.Overlap2DInto(nil, shooter, query)
}

// Overlap2DInto tests query against 2D hit volumes at v's rewound time and appends overlaps to dst in ascending EntityID order. Reusing dst keeps the query allocation-free for primitive physics shapes.
func (v RewindView) Overlap2DInto(dst []LagOverlap2D, shooter EntityID, query physics.Shape) []LagOverlap2D {
	if v.a == nil || !isValidQuery2D(query) {
		return dst
	}
	hits := dst
	aSlice := v.a.two
	bSlice := v.b.two
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape2D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if c := physics.TestShapes(query, shape); c.Hit {
			hits = append(hits, LagOverlap2D{Entity: vol.Entity, Contact: c})
		}
	}
	return hits
}

// Raycast3D queries 3D hit volumes at v's rewound time and returns a newly allocated slice sorted by ascending Hit.T then EntityID.
func (v RewindView) Raycast3D(shooter EntityID, ray physics3d.Ray) []LagHit3D {
	return v.Raycast3DInto(nil, shooter, ray)
}

// Raycast3DInto appends rewound 3D raycast hits to dst, sorted by ascending Hit.T then EntityID. Reusing dst keeps the query allocation-free for primitive physics3d shapes.
func (v RewindView) Raycast3DInto(dst []LagHit3D, shooter EntityID, ray physics3d.Ray) []LagHit3D {
	if v.a == nil || !isValidRay3D(ray) {
		return dst
	}
	base := len(dst)
	hits := dst
	aSlice := v.a.three
	bSlice := v.b.three
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics3d.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape3D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if h, ok := physics3d.RaycastShape(ray, shape); ok {
			hits = append(hits, LagHit3D{Entity: vol.Entity, Hit: h})
		}
	}
	if len(hits)-base > 1 {
		slices.SortFunc(hits[base:], func(a, b LagHit3D) int {
			if c := cmp.Compare(a.Hit.T, b.Hit.T); c != 0 {
				return c
			}
			return cmp.Compare(a.Entity, b.Entity)
		})
	}
	return hits
}

// ShapeCast3D sweeps moving along delta against 3D hit volumes at v's rewound time and returns a newly allocated slice sorted by ascending Hit.T then EntityID.
func (v RewindView) ShapeCast3D(shooter EntityID, moving physics3d.Shape, delta physics3d.Vec3) []LagShapeCast3D {
	return v.ShapeCast3DInto(nil, shooter, moving, delta)
}

// ShapeCast3DInto sweeps moving along delta against 3D hit volumes at v's rewound time and appends hits to dst, sorted by ascending Hit.T then EntityID. Reusing dst keeps the query allocation-free for primitive shapes supported by physics3d.ShapeCastShape.
func (v RewindView) ShapeCast3DInto(dst []LagShapeCast3D, shooter EntityID, moving physics3d.Shape, delta physics3d.Vec3) []LagShapeCast3D {
	if v.a == nil || !isFiniteVec3(delta) {
		return dst
	}
	base := len(dst)
	hits := dst
	aSlice := v.a.three
	bSlice := v.b.three
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics3d.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape3D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if h, ok := physics3d.ShapeCastShape(moving, delta, shape); ok {
			hits = append(hits, LagShapeCast3D{Entity: vol.Entity, Hit: h})
		}
	}
	if len(hits)-base > 1 {
		slices.SortFunc(hits[base:], func(a, b LagShapeCast3D) int {
			if c := cmp.Compare(a.Hit.T, b.Hit.T); c != 0 {
				return c
			}
			return cmp.Compare(a.Entity, b.Entity)
		})
	}
	return hits
}

// SphereCast3D sweeps a sphere of radius centered at center along delta against 3D hit volumes at v's rewound time and returns a newly allocated slice sorted by ascending Hit.T then EntityID.
func (v RewindView) SphereCast3D(shooter EntityID, center physics3d.Vec3, radius float32, delta physics3d.Vec3) []LagShapeCast3D {
	return v.SphereCast3DInto(nil, shooter, center, radius, delta)
}

// SphereCast3DInto sweeps a sphere of radius centered at center along delta against 3D hit volumes at v's rewound time and appends hits to dst, sorted by ascending Hit.T then EntityID. Reusing dst keeps the query allocation-free for primitive target shapes.
func (v RewindView) SphereCast3DInto(dst []LagShapeCast3D, shooter EntityID, center physics3d.Vec3, radius float32, delta physics3d.Vec3) []LagShapeCast3D {
	return v.ShapeCast3DInto(dst, shooter, physics3d.SphereShape(physics3d.Sphere{Center: center, Radius: radius}), delta)
}

// Overlap3D tests query against 3D hit volumes at v's rewound time and returns a newly allocated slice in ascending EntityID order.
func (v RewindView) Overlap3D(shooter EntityID, query physics3d.Shape) []LagOverlap3D {
	return v.Overlap3DInto(nil, shooter, query)
}

// Overlap3DInto tests query against 3D hit volumes at v's rewound time and appends overlaps to dst in ascending EntityID order. Reusing dst keeps the query allocation-free for primitive physics3d shapes.
func (v RewindView) Overlap3DInto(dst []LagOverlap3D, shooter EntityID, query physics3d.Shape) []LagOverlap3D {
	if v.a == nil || !isValidQuery3D(query) {
		return dst
	}
	hits := dst
	aSlice := v.a.three
	bSlice := v.b.three
	interp := v.b != v.a && v.interpT > 0
	j := 0
	for i := range aSlice {
		vol := &aSlice[i]
		if vol.Entity == shooter {
			continue
		}
		var shape physics3d.Shape
		if interp {
			for j < len(bSlice) && bSlice[j].Entity < vol.Entity {
				j++
			}
			if j < len(bSlice) && bSlice[j].Entity == vol.Entity {
				shape = lerpShape3D(&vol.Shape, &bSlice[j].Shape, v.interpT)
				j++
			} else {
				shape = vol.Shape
			}
		} else {
			shape = vol.Shape
		}
		if c := physics3d.TestShapes(query, shape); c.Hit {
			hits = append(hits, LagOverlap3D{Entity: vol.Entity, Contact: c})
		}
	}
	return hits
}

// Raycast2D queries 2D hit volumes at a client's rendered tick. The returned slice is newly allocated. Use Raycast2DInto in a hot path to provide reusable storage.
func (l *LagCompensator) Raycast2D(peer PeerID, tick uint32, alpha float32, shooter EntityID, from, to core.Point) (LagRewind, []LagHit2D) {
	return l.Raycast2DInto(nil, peer, tick, alpha, shooter, from, to)
}

// Raycast2DInto appends rewound 2D raycast hits to dst. Reusing dst keeps the query allocation-free for primitive physics shapes.
func (l *LagCompensator) Raycast2DInto(dst []LagHit2D, peer PeerID, tick uint32, alpha float32, shooter EntityID, from, to core.Point) (LagRewind, []LagHit2D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.Raycast2DInto(dst, shooter, from, to)
}

// ShapeCast2D sweeps moving by (dx, dy) against 2D hit volumes at a client's rendered tick. Use ShapeCast2DInto in a hot path to provide reusable storage.
func (l *LagCompensator) ShapeCast2D(peer PeerID, tick uint32, alpha float32, shooter EntityID, moving physics.Shape, dx, dy float32) (LagRewind, []LagShapeCast2D) {
	return l.ShapeCast2DInto(nil, peer, tick, alpha, shooter, moving, dx, dy)
}

// ShapeCast2DInto sweeps moving by (dx, dy) against 2D hit volumes at a client's rendered tick and appends hits to dst. Reusing dst keeps the query allocation-free for primitive shapes.
func (l *LagCompensator) ShapeCast2DInto(dst []LagShapeCast2D, peer PeerID, tick uint32, alpha float32, shooter EntityID, moving physics.Shape, dx, dy float32) (LagRewind, []LagShapeCast2D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.ShapeCast2DInto(dst, shooter, moving, dx, dy)
}

// Overlap2D queries 2D hit volumes overlapping query at a client's rendered tick. Use Overlap2DInto in a hot path to provide reusable storage.
func (l *LagCompensator) Overlap2D(peer PeerID, tick uint32, alpha float32, shooter EntityID, query physics.Shape) (LagRewind, []LagOverlap2D) {
	return l.Overlap2DInto(nil, peer, tick, alpha, shooter, query)
}

// Overlap2DInto appends rewound 2D overlap hits to dst. Reusing dst keeps the query allocation-free for primitive physics shapes.
func (l *LagCompensator) Overlap2DInto(dst []LagOverlap2D, peer PeerID, tick uint32, alpha float32, shooter EntityID, query physics.Shape) (LagRewind, []LagOverlap2D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.Overlap2DInto(dst, shooter, query)
}

// Raycast3D queries 3D hit volumes at a client's rendered tick. The returned slice is newly allocated. Use Raycast3DInto in a hot path to provide reusable storage.
func (l *LagCompensator) Raycast3D(peer PeerID, tick uint32, alpha float32, shooter EntityID, ray physics3d.Ray) (LagRewind, []LagHit3D) {
	return l.Raycast3DInto(nil, peer, tick, alpha, shooter, ray)
}

// Raycast3DInto appends rewound 3D raycast hits to dst. Reusing dst keeps the query allocation-free for primitive physics3d shapes.
func (l *LagCompensator) Raycast3DInto(dst []LagHit3D, peer PeerID, tick uint32, alpha float32, shooter EntityID, ray physics3d.Ray) (LagRewind, []LagHit3D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.Raycast3DInto(dst, shooter, ray)
}

// ShapeCast3D sweeps moving along delta against 3D hit volumes at a client's rendered tick. Use ShapeCast3DInto in a hot path to provide reusable storage.
func (l *LagCompensator) ShapeCast3D(peer PeerID, tick uint32, alpha float32, shooter EntityID, moving physics3d.Shape, delta physics3d.Vec3) (LagRewind, []LagShapeCast3D) {
	return l.ShapeCast3DInto(nil, peer, tick, alpha, shooter, moving, delta)
}

// ShapeCast3DInto sweeps moving along delta against 3D hit volumes at a client's rendered tick and appends hits to dst. Reusing dst keeps the query allocation-free for primitive shapes.
func (l *LagCompensator) ShapeCast3DInto(dst []LagShapeCast3D, peer PeerID, tick uint32, alpha float32, shooter EntityID, moving physics3d.Shape, delta physics3d.Vec3) (LagRewind, []LagShapeCast3D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.ShapeCast3DInto(dst, shooter, moving, delta)
}

// SphereCast3D sweeps a sphere centered at center with radius along delta against 3D hit volumes at a client's rendered tick. Use SphereCast3DInto in a hot path to provide reusable storage.
func (l *LagCompensator) SphereCast3D(peer PeerID, tick uint32, alpha float32, shooter EntityID, center physics3d.Vec3, radius float32, delta physics3d.Vec3) (LagRewind, []LagShapeCast3D) {
	return l.SphereCast3DInto(nil, peer, tick, alpha, shooter, center, radius, delta)
}

// SphereCast3DInto sweeps a sphere centered at center with radius along delta against 3D hit volumes at a client's rendered tick and appends hits to dst. Reusing dst keeps the query allocation-free for primitive shapes.
func (l *LagCompensator) SphereCast3DInto(dst []LagShapeCast3D, peer PeerID, tick uint32, alpha float32, shooter EntityID, center physics3d.Vec3, radius float32, delta physics3d.Vec3) (LagRewind, []LagShapeCast3D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.SphereCast3DInto(dst, shooter, center, radius, delta)
}

// Overlap3D queries 3D hit volumes overlapping query at a client's rendered tick. Use Overlap3DInto in a hot path to provide reusable storage.
func (l *LagCompensator) Overlap3D(peer PeerID, tick uint32, alpha float32, shooter EntityID, query physics3d.Shape) (LagRewind, []LagOverlap3D) {
	return l.Overlap3DInto(nil, peer, tick, alpha, shooter, query)
}

// Overlap3DInto appends rewound 3D overlap hits to dst. Reusing dst keeps the query allocation-free for primitive physics3d shapes.
func (l *LagCompensator) Overlap3DInto(dst []LagOverlap3D, peer PeerID, tick uint32, alpha float32, shooter EntityID, query physics3d.Shape) (LagRewind, []LagOverlap3D) {
	v := l.Rewind(peer, tick, alpha)
	return v.info, v.Overlap3DInto(dst, shooter, query)
}
