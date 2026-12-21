package gameserver

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	defaultHitHistoryCapacity  = 64
	defaultLagCompMaxRewind    = 250 * time.Millisecond
	defaultLagCompJitterMargin = 50 * time.Millisecond
	occlusionDistanceEpsilon   = 1e-6
)

// Hitbox represents one entity's volume at a snapshot timestamp. When Radius > 0,
// the hitbox is a sphere centered at Center with radius Radius; otherwise it is
// an axis-aligned bounding box centered at Center with half-extents HalfExtents.
// For 2D games, leave Z at 0 and set HalfExtents.Z to a positive value (such as 1)
// or use a sphere hitbox with Radius > 0.
type Hitbox struct {
	Entity      netplay.EntityID
	Center      Vec3
	HalfExtents Vec3
	Radius      float64
}

// Occluder is an axis-aligned world geometry box (defined by Min and Max corners)
// that blocks line-of-sight during hit verification.
type Occluder struct {
	Min Vec3
	Max Vec3
}

// HitSnapshot stores the sorted entity hitboxes captured at one server tick.
type HitSnapshot struct {
	Time  time.Time
	Tick  uint32
	Boxes []Hitbox
}

// HitHistory is a fixed-capacity circular ring buffer of timestamped entity
// hitbox snapshots that supports deterministic linear interpolation across
// bracketing snapshots. Safe for concurrent use.
type HitHistory struct {
	mu    sync.RWMutex
	ring  []HitSnapshot
	head  int
	count int
}

// NewHitHistory returns a HitHistory retaining up to capacity snapshots
// (defaults to 64 when capacity <= 0).
func NewHitHistory(capacity int) *HitHistory {
	if capacity <= 0 {
		capacity = defaultHitHistoryCapacity
	}
	return &HitHistory{
		ring: make([]HitSnapshot, capacity),
	}
}

// Record appends a snapshot of boxes at server timestamp at and tick. Steady-state
// calls reuse per-slot slice storage and sort boxes by EntityID for deterministic
// O(N) interpolation.
func (h *HitHistory) Record(at time.Time, tick uint32, boxes []Hitbox) {
	if h == nil || len(h.ring) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	var idx int
	if h.count < len(h.ring) {
		idx = (h.head + h.count) % len(h.ring)
		h.count++
	} else {
		idx = h.head
		h.head = (h.head + 1) % len(h.ring)
	}
	slot := &h.ring[idx]
	slot.Time = at
	slot.Tick = tick
	slot.Boxes = append(slot.Boxes[:0], boxes...)
	slices.SortStableFunc(slot.Boxes, func(a, b Hitbox) int {
		return cmp.Compare(a.Entity, b.Entity)
	})
}

// Len returns the number of snapshots currently stored in the ring.
func (h *HitHistory) Len() int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	n := h.count
	h.mu.RUnlock()
	return n
}

// Oldest returns the timestamp of the oldest retained snapshot, or false when empty.
func (h *HitHistory) Oldest() (time.Time, bool) {
	if h == nil {
		return time.Time{}, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.count == 0 {
		return time.Time{}, false
	}
	return h.ring[h.head].Time, true
}

// Newest returns the timestamp of the most recent retained snapshot, or false when empty.
func (h *HitHistory) Newest() (time.Time, bool) {
	if h == nil {
		return time.Time{}, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.count == 0 {
		return time.Time{}, false
	}
	idx := (h.head + h.count - 1) % len(h.ring)
	return h.ring[idx].Time, true
}

// Sample interpolates entity hitboxes at timestamp at, appending results to dst.
// When at falls outside [Oldest, Newest], Sample clamps to the nearest boundary
// snapshot and returns clamped == true.
func (h *HitHistory) Sample(at time.Time, dst []Hitbox) (out []Hitbox, clamped bool) {
	out = dst[:0]
	if h == nil {
		return out, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.count == 0 {
		return out, false
	}

	oldest := &h.ring[h.head]
	if h.count == 1 || !at.After(oldest.Time) {
		clamped = at.Before(oldest.Time)
		out = append(out, oldest.Boxes...)
		return out, clamped
	}

	newestIdx := (h.head + h.count - 1) % len(h.ring)
	newest := &h.ring[newestIdx]
	if !at.Before(newest.Time) {
		clamped = at.After(newest.Time)
		out = append(out, newest.Boxes...)
		return out, clamped
	}

	// Find bracketing snapshots [prev, next] with prev.Time <= at <= next.Time.
	prev := oldest
	next := newest
	for i := 1; i < h.count; i++ {
		cur := &h.ring[(h.head+i)%len(h.ring)]
		if !cur.Time.Before(at) {
			next = cur
			break
		}
		prev = cur
	}

	span := next.Time.Sub(prev.Time)
	if span <= 0 {
		out = append(out, next.Boxes...)
		return out, false
	}
	alpha := float64(at.Sub(prev.Time)) / float64(span)
	if alpha <= 0 {
		out = append(out, prev.Boxes...)
		return out, false
	}
	if alpha >= 1 {
		out = append(out, next.Boxes...)
		return out, false
	}

	out = interpolateHitboxes(out, prev.Boxes, next.Boxes, alpha)
	return out, false
}

// interpolateHitboxes performs an O(N) two-pointer merge over EntityID-sorted
// slices a and b, linearly interpolating matching entity hitboxes.
func interpolateHitboxes(dst, a, b []Hitbox, alpha float64) []Hitbox {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i].Entity < b[j].Entity:
			i++
		case a[i].Entity > b[j].Entity:
			j++
		default:
			dst = append(dst, Hitbox{
				Entity:      a[i].Entity,
				Center:      a[i].Center.Lerp(b[j].Center, alpha),
				HalfExtents: a[i].HalfExtents.Lerp(b[j].HalfExtents, alpha),
				Radius:      a[i].Radius + (b[j].Radius-a[i].Radius)*alpha,
			})
			i++
			j++
		}
	}
	return dst
}

// LagCompensatorConfig configures a server-side LagCompensator.
type LagCompensatorConfig struct {
	// Capacity is the number of snapshots retained in HitHistory; defaults to 64.
	Capacity int
	// MaxRewind caps how far back in time any hit query may rewind; defaults to
	// 250ms when non-positive.
	MaxRewind time.Duration
	// JitterMargin is added on top of a peer's recorded RTT bound when computing
	// that peer's maximum allowed rewind (still capped by MaxRewind); defaults
	// to 50ms when zero, and negative disables the margin.
	JitterMargin time.Duration
	// Now is the server clock used by VerifyHit; nil uses time.Now.
	Now func() time.Time
}

// HitQuery describes one client-claimed hitscan or line-of-sight shot to verify
// against rewound server history.
type HitQuery struct {
	// Peer is the shooting peer whose RTT bound clamps rewind.
	Peer netplay.PeerID
	// Shooter is the shooting entity ID, excluded from hit candidates.
	Shooter netplay.EntityID
	// Origin is the ray origin in world space.
	Origin Vec3
	// Direction is the ray direction (normalized automatically; zero or
	// non-finite values never hit).
	Direction Vec3
	// MaxDistance is the maximum range of the ray; non-positive or non-finite
	// values never hit.
	MaxDistance float64
	// ShotTime is the timestamp when the client claims the shot was fired.
	// When zero, VerifyHitAt evaluates at now.
	ShotTime time.Time
	// ExtraOccluders are optional per-query occluders checked in addition to
	// static occluders registered on LagCompensator.
	ExtraOccluders []Occluder
}

// HitResult reports the outcome of LagCompensator.VerifyHit.
type HitResult struct {
	// Hit is true when the ray struck an unoccluded entity hitbox within range.
	Hit bool
	// Occluded is true when world geometry blocked the ray closer than the
	// nearest target hitbox.
	Occluded bool
	// Entity is the struck (or occluded) entity ID.
	Entity netplay.EntityID
	// Point is the world-space intersection point (of the hit or occluder).
	Point Vec3
	// Distance is the ray distance to Point.
	Distance float64
	// RewindTime is the effective historical timestamp evaluated after clamping.
	RewindTime time.Time
	// RewindAmount is now.Sub(RewindTime).
	RewindAmount time.Duration
	// Clamped is true when ShotTime was clamped by MaxRewind, the peer's RTT
	// bound, future-time clamping, or HitHistory bounds.
	Clamped bool
}

// LagCompensator verifies server-side hitscan shots against RTT-clamped
// historical entity hitboxes while rejecting shots occluded by world geometry.
// Safe for concurrent use.
type LagCompensator struct {
	history      *HitHistory
	maxRewind    time.Duration
	jitterMargin time.Duration
	nowFn        func() time.Time

	mu        sync.RWMutex
	occluders []Occluder
	peerBound map[netplay.PeerID]time.Duration
}

// NewLagCompensator returns a LagCompensator configured by cfg.
func NewLagCompensator(cfg LagCompensatorConfig) *LagCompensator {
	maxRewind := cfg.MaxRewind
	if maxRewind <= 0 {
		maxRewind = defaultLagCompMaxRewind
	}
	margin := cfg.JitterMargin
	if margin == 0 {
		margin = defaultLagCompJitterMargin
	} else if margin < 0 {
		margin = 0
	}
	return &LagCompensator{
		history:      NewHitHistory(cfg.Capacity),
		maxRewind:    maxRewind,
		jitterMargin: margin,
		nowFn:        cfg.Now,
		peerBound:    make(map[netplay.PeerID]time.Duration),
	}
}

func (c *LagCompensator) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

// History returns the underlying HitHistory ring buffer.
func (c *LagCompensator) History() *HitHistory {
	if c == nil {
		return nil
	}
	return c.history
}

// Record stores one authoritative snapshot of entity hitboxes at timestamp at
// and tick.
func (c *LagCompensator) Record(at time.Time, tick uint32, boxes []Hitbox) {
	if c == nil {
		return
	}
	c.history.Record(at, tick, boxes)
}

// SetOccluders replaces the static world occluders checked for line-of-sight.
func (c *LagCompensator) SetOccluders(occluders []Occluder) {
	if c == nil {
		return
	}
	cp := make([]Occluder, len(occluders))
	copy(cp, occluders)
	c.mu.Lock()
	c.occluders = cp
	c.mu.Unlock()
}

// AddOccluder appends one static world occluder.
func (c *LagCompensator) AddOccluder(o Occluder) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.occluders = append(c.occluders, o)
	c.mu.Unlock()
}

// SetPeerRTT records peer's measured round-trip time (clamped to [0, MaxRewind])
// so subsequent hit queries from peer cannot rewind past rtt + JitterMargin
// (capped by MaxRewind).
func (c *LagCompensator) SetPeerRTT(peer netplay.PeerID, rtt time.Duration) {
	if c == nil {
		return
	}
	rtt = clampDuration(rtt, c.maxRewind)
	c.mu.Lock()
	c.peerBound[peer] = rtt
	c.mu.Unlock()
}

// SetPeerLinkStats updates peer's rewind bound from transport LinkStats and
// client interpolation delay using RFC 6298 variance margin
// (RTT + 4*RTTVar + interpDelay, clamped to [0, MaxRewind] without int64 overflow).
func (c *LagCompensator) SetPeerLinkStats(peer netplay.PeerID, stats netplay.LinkStats, interpDelay time.Duration) {
	if c == nil {
		return
	}
	rtt := clampDuration(stats.RTT, c.maxRewind)
	rttVar := clampDuration(stats.RTTVar, c.maxRewind)
	interp := clampDuration(interpDelay, c.maxRewind)
	twoVar := addClampedDuration(rttVar, rttVar, c.maxRewind)
	fourVar := addClampedDuration(twoVar, twoVar, c.maxRewind)
	bound := addClampedDuration(addClampedDuration(rtt, fourVar, c.maxRewind), interp, c.maxRewind)
	c.mu.Lock()
	c.peerBound[peer] = bound
	c.mu.Unlock()
}

// ForgetPeer removes any recorded RTT bound for peer.
func (c *LagCompensator) ForgetPeer(peer netplay.PeerID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.peerBound, peer)
	c.mu.Unlock()
}

// VerifyHit evaluates q against rewound history at the compensator's current
// clock time.
func (c *LagCompensator) VerifyHit(q HitQuery) HitResult {
	return c.VerifyHitAt(q, c.now())
}

// VerifyHitAt evaluates q at server timestamp now. ShotTime is clamped to
// [now - allowedRewind, now] where allowedRewind = min(MaxRewind, peerBound + JitterMargin)
// when a peer RTT bound is recorded (or MaxRewind otherwise). If an occluder
// intersects the ray strictly closer than the nearest target hitbox, HitResult
// returns Hit == false and Occluded == true.
func (c *LagCompensator) VerifyHitAt(q HitQuery, now time.Time) HitResult {
	if c == nil {
		return HitResult{}
	}
	if !q.Origin.IsFinite() || !q.Direction.IsFinite() || !isFinite64(q.MaxDistance) || q.MaxDistance <= 0 {
		return HitResult{}
	}
	dirLen := q.Direction.Len()
	if dirLen == 0 || !isFinite64(dirLen) {
		return HitResult{}
	}
	dir := q.Direction.Scale(1.0 / dirLen)
	if !dir.IsFinite() {
		return HitResult{}
	}

	c.mu.RLock()
	allowedRewind := c.maxRewind
	if bound, ok := c.peerBound[q.Peer]; ok {
		peerCap := addClampedDuration(bound, c.jitterMargin, c.maxRewind)
		if peerCap < allowedRewind {
			allowedRewind = peerCap
		}
	}
	staticOccluders := c.occluders
	c.mu.RUnlock()

	targetTime := q.ShotTime
	clamped := false
	if targetTime.IsZero() {
		targetTime = now
	}
	earliestAllowed := now.Add(-allowedRewind)
	if targetTime.After(now) {
		targetTime = now
		clamped = true
	} else if targetTime.Before(earliestAllowed) {
		targetTime = earliestAllowed
		clamped = true
	}

	boxes, histClamped := c.history.Sample(targetTime, nil)
	if histClamped {
		clamped = true
	}

	bestTargetDist := math.Inf(1)
	var bestEntity netplay.EntityID
	hitTarget := false
	for _, box := range boxes {
		if q.Shooter != 0 && box.Entity == q.Shooter {
			continue
		}
		if d, ok := rayIntersectHitbox(q.Origin, dir, q.MaxDistance, box); ok && d < bestTargetDist {
			bestTargetDist = d
			bestEntity = box.Entity
			hitTarget = true
		}
	}

	res := HitResult{
		RewindTime:   targetTime,
		RewindAmount: now.Sub(targetTime),
		Clamped:      clamped,
	}
	if !hitTarget {
		return res
	}

	occDist, occluded := nearestOccluderHit(q.Origin, dir, bestTargetDist, staticOccluders, q.ExtraOccluders)
	if occluded && occDist < bestTargetDist-occlusionDistanceEpsilon {
		res.Hit = false
		res.Occluded = true
		res.Entity = bestEntity
		res.Distance = occDist
		res.Point = q.Origin.Add(dir.Scale(occDist))
		return res
	}

	res.Hit = true
	res.Occluded = false
	res.Entity = bestEntity
	res.Distance = bestTargetDist
	res.Point = q.Origin.Add(dir.Scale(bestTargetDist))
	return res
}

// HasLineOfSight reports whether the segment from -> to is unobstructed by any
// registered static occluder or extraOccluders.
func (c *LagCompensator) HasLineOfSight(from, to Vec3, extraOccluders ...Occluder) bool {
	if c == nil {
		return true
	}
	if !from.IsFinite() || !to.IsFinite() {
		return false
	}
	delta := to.Sub(from)
	if !delta.IsFinite() {
		return false
	}
	dist := delta.Len()
	if !isFinite64(dist) {
		return false
	}
	if dist == 0 {
		return true
	}
	dir := delta.Scale(1.0 / dist)
	if !dir.IsFinite() {
		return false
	}
	c.mu.RLock()
	staticOccluders := c.occluders
	c.mu.RUnlock()
	_, blocked := nearestOccluderHit(from, dir, dist, staticOccluders, extraOccluders)
	return !blocked
}

func clampDuration(d, limit time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	if d > limit {
		return limit
	}
	return d
}

func addClampedDuration(a, b, limit time.Duration) time.Duration {
	a = clampDuration(a, limit)
	b = clampDuration(b, limit)
	if b >= limit-a {
		return limit
	}
	return a + b
}

func nearestOccluderHit(origin, dir Vec3, maxDist float64, staticOcc, extraOcc []Occluder) (float64, bool) {
	best := math.Inf(1)
	hit := false
	for _, occ := range staticOcc {
		if d, ok := rayIntersectAABB(origin, dir, maxDist, occ.Min, occ.Max); ok && d < best {
			best = d
			hit = true
		}
	}
	for _, occ := range extraOcc {
		if d, ok := rayIntersectAABB(origin, dir, maxDist, occ.Min, occ.Max); ok && d < best {
			best = d
			hit = true
		}
	}
	return best, hit
}

func rayIntersectHitbox(origin, dir Vec3, maxDist float64, b Hitbox) (float64, bool) {
	if !b.Center.IsFinite() {
		return 0, false
	}
	if b.Radius > 0 {
		if !isFinite64(b.Radius) {
			return 0, false
		}
		return rayIntersectSphere(origin, dir, maxDist, b.Center, b.Radius)
	}
	if !b.HalfExtents.IsFinite() || b.HalfExtents.X < 0 || b.HalfExtents.Y < 0 || b.HalfExtents.Z < 0 {
		return 0, false
	}
	return rayIntersectAABB(origin, dir, maxDist, b.Center.Sub(b.HalfExtents), b.Center.Add(b.HalfExtents))
}

func rayIntersectSphere(origin, dir Vec3, maxDist float64, center Vec3, radius float64) (float64, bool) {
	oc := origin.Sub(center)
	if !oc.IsFinite() {
		return 0, false
	}
	b := oc.Dot(dir)
	c := oc.Dot(oc) - radius*radius
	disc := b*b - c
	if !isFinite64(b) || !isFinite64(c) || !isFinite64(disc) || disc < 0 {
		return 0, false
	}
	sqrtDisc := math.Sqrt(disc)
	t := -b - sqrtDisc
	if !isFinite64(t) {
		return 0, false
	}
	if t < 0 {
		t = -b + sqrtDisc
		if !isFinite64(t) || t < 0 {
			return 0, false
		}
		// Origin lies inside the sphere.
		return 0, true
	}
	if t > maxDist {
		return 0, false
	}
	return t, true
}

func rayIntersectAABB(origin, dir Vec3, maxDist float64, boxMin, boxMax Vec3) (float64, bool) {
	if !boxMin.IsFinite() || !boxMax.IsFinite() {
		return 0, false
	}
	loX, hiX := min(boxMin.X, boxMax.X), max(boxMin.X, boxMax.X)
	loY, hiY := min(boxMin.Y, boxMax.Y), max(boxMin.Y, boxMax.Y)
	loZ, hiZ := min(boxMin.Z, boxMax.Z), max(boxMin.Z, boxMax.Z)

	tmin := 0.0
	tmax := maxDist

	axes := [3]struct {
		o, d, lo, hi float64
	}{
		{origin.X, dir.X, loX, hiX},
		{origin.Y, dir.Y, loY, hiY},
		{origin.Z, dir.Z, loZ, hiZ},
	}
	for _, ax := range axes {
		if math.Abs(ax.d) < 1e-12 {
			if ax.o < ax.lo || ax.o > ax.hi {
				return 0, false
			}
			continue
		}
		invD := 1.0 / ax.d
		t1 := (ax.lo - ax.o) * invD
		t2 := (ax.hi - ax.o) * invD
		if !isFinite64(t1) || !isFinite64(t2) {
			return 0, false
		}
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tmin {
			tmin = t1
		}
		if t2 < tmax {
			tmax = t2
		}
		if tmin > tmax {
			return 0, false
		}
	}
	return tmin, true
}
