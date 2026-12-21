// Package sense is the perception engine behind ai.PerceptionSystem and perception3d.System: sight cones/frustums, multi-point probes, a round-robin line-of-sight budget, hearing with acoustic occlusion, damage, touch, squad sharing, and per-stimulus memory, all on float64 3D vectors so the 2D and 3D front ends share one implementation.
//
// Its numeric codes match the public types in package ai: attitudes are 0 hostile, 1 neutral and 2 friendly; senses are 1 sight, 2 hearing, 3 damage and 4 touch; event kinds are 1 gained, 2 updated, 3 lost and 4 forgotten.
package sense

import (
	"math"
	"slices"
	"sort"
	"time"
)

// Attitude codes.
const (
	Hostile  uint8 = 0
	Neutral  uint8 = 1
	Friendly uint8 = 2
)

// Sense codes.
const (
	BySight   uint8 = 1
	ByHearing uint8 = 2
	ByDamage  uint8 = 3
	ByTouch   uint8 = 4
)

// Event kind codes.
const (
	Gained    uint8 = 1
	Updated   uint8 = 2
	Lost      uint8 = 3
	Forgotten uint8 = 4
)

// Detects reports whether mask detects attitude, treating a zero mask as hostile only.
func Detects(mask, attitude uint8) bool {
	if mask == 0 {
		mask = 1 << Hostile
	}
	return attitude < 8 && mask&(1<<attitude) != 0
}

// Vec is a 3D vector; 2D callers leave Z zero.
type Vec struct{ X, Y, Z float64 }

// Sub returns a - b.
func (a Vec) Sub(b Vec) Vec { return Vec{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }

// Add returns a + b.
func (a Vec) Add(b Vec) Vec { return Vec{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }

func (a Vec) dot(b Vec) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }

// Cross returns the 3D cross product a × b.
func (a Vec) Cross(b Vec) Vec {
	return Vec{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

// IsFinite reports whether every component of a is finite (neither NaN nor infinite).
func (a Vec) IsFinite() bool {
	s := a.X + a.Y + a.Z
	return s-s == 0
}

// BuildBasis returns deterministic unit (right, orthoUp) vectors forming an orthonormal frame with unit fwd and hint up.
func BuildBasis(fwd, up Vec) (right, orthoUp Vec) {
	u := up.Norm(Vec{Y: 1})
	r := fwd.Cross(u)
	if r.dot(r) < 1e-12 {
		alt := Vec{Y: 1}
		if math.Abs(fwd.Y) > 0.9 {
			alt = Vec{Z: -1}
		}
		r = fwd.Cross(alt)
	}
	right = r.Norm(Vec{X: 1})
	orthoUp = right.Cross(fwd).Norm(Vec{Y: 1})
	return right, orthoUp
}

// finite returns a, or the zero vector when any component is NaN or infinite, so a bad velocity never makes a still target look changed on every step.
func (a Vec) finite() Vec {
	s := a.X + a.Y + a.Z
	if s-s != 0 {
		return Vec{}
	}
	return a
}

// Norm returns a scaled to unit length, or fallback when a has no finite non-zero length.
func (a Vec) Norm(fallback Vec) Vec {
	l := math.Sqrt(a.dot(a))
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return fallback
	}
	return Vec{a.X / l, a.Y / l, a.Z / l}
}

// Memory is one remembered stimulus.
type Memory struct {
	ID       uint64
	Team     uint8
	Attitude uint8
	Sense    uint8
	Pos, Vel Vec
	Age      time.Duration
	Visible  bool

	base   float64
	sensed bool
}

// Strength is the memory's strength given the agent's forget time: its sensed strength falling linearly to 0 over forget.
func (m *Memory) Strength(forget time.Duration) float32 {
	s := m.base
	if m.Age > 0 {
		if forget <= 0 {
			return 0
		}
		s -= m.Age.Seconds() / forget.Seconds()
	}
	return float32(min(max(s, 0), 1))
}

// Event is a change to one memory during a step, with the memory as the change left it.
type Event struct {
	Kind   uint8
	Memory Memory
}

// State is one agent's memories, sorted by ID, and the events of its last step.
type State struct {
	Mems   []Memory
	Events []Event

	owner any
	seq   uint64
	// self points at the State that was registered, so Register can tell a struct copy of a registered State from the original.
	self *State
}

// Find returns the index of the memory of id, or where it would be inserted.
func (st *State) Find(id uint64) (int, bool) {
	mems := st.Mems
	lo, hi := 0, len(mems)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if mems[mid].ID < id {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo, lo < len(mems) && mems[lo].ID == id
}

// Forget drops the memory of id and reports whether there was one.
func (st *State) Forget(id uint64) bool {
	i, ok := st.Find(id)
	if ok {
		st.Mems = slices.Delete(st.Mems, i, i+1)
	}
	return ok
}

// Clear drops every memory and event.
func (st *State) Clear() {
	st.Mems = st.Mems[:0]
	st.Events = st.Events[:0]
}

// Release detaches st from the system that owned it. It keeps the memories but marks none of them visible and drops the last step's events, so a removed agent reports no stale sightings.
func (st *State) Release() {
	st.owner = nil
	st.Events = st.Events[:0]
	for i := range st.Mems {
		st.Mems[i].Visible = false
	}
}

// Sight is an agent's resolved vision.
type Sight struct {
	rangeSq, periphSq      float64
	maxRange, maxRangeSq   float64
	coneOn, coneFull       bool
	cosHalf, cosHalfSq     float64
	useVert, vertFull      bool
	sinVertSq              float64
	periphOn               bool
	periphFull             bool
	cosPeriph, cosPeriphSq float64
	detect                 uint8
}

// NewSight resolves a symmetric sight configuration: a cone of halfAngle radians out to rng, and a peripheral cone of periphHalf radians (zero meaning all around) out to periphRange.
func NewSight(rng, halfAngle, periphRange, periphHalf float32, detect uint8) Sight {
	return NewSight3D(rng, halfAngle, 0, periphRange, periphHalf, detect)
}

// NewSight3D resolves a 3D sight configuration with an optional vertical half-angle.
// When vertHalfAngle is zero, the primary cone is symmetric around forward with halfAngle.
// When vertHalfAngle is positive, horizontal yaw is bounded by halfAngle and elevation from the
// horizontal plane is bounded by vertHalfAngle (π/2 or more imposes no vertical limit).
// A negative or NaN vertHalfAngle disables the primary cone.
func NewSight3D(rng, halfAngle, vertHalfAngle, periphRange, periphHalf float32, detect uint8) Sight {
	p := Sight{detect: detect}
	vertValid := vertHalfAngle >= 0 && !math.IsNaN(float64(vertHalfAngle))
	if r := float64(rng); r > 0 && halfAngle > 0 && vertValid {
		p.rangeSq = r * r
		p.maxRange = r
		p.maxRangeSq = p.rangeSq
		p.coneOn = true
		p.coneFull = float64(halfAngle) >= math.Pi
		p.cosHalf = math.Cos(float64(halfAngle))
		p.cosHalfSq = p.cosHalf * p.cosHalf
		if vertHalfAngle > 0 {
			p.useVert = true
			v := float64(vertHalfAngle)
			p.vertFull = v >= math.Pi/2
			if !p.vertFull {
				sv := math.Sin(v)
				p.sinVertSq = sv * sv
			}
		}
	}
	if r := float64(periphRange); r > 0 && periphHalf >= 0 {
		p.periphSq = r * r
		if r > p.maxRange {
			p.maxRange = r
			p.maxRangeSq = p.periphSq
		}
		p.periphOn = true
		h := float64(periphHalf)
		p.periphFull = h == 0 || h >= math.Pi
		p.cosPeriph = math.Cos(h)
		p.cosPeriphSq = p.cosPeriph * p.cosPeriph
	}
	return p
}

func (p *Sight) enabled() bool { return p.coneOn || p.periphOn }

// inView reports whether a point at offset d from the eye lies in the cone/frustum or the peripheral range around the orthonormal basis (fwd, right, up).
func (p *Sight) inView(fwd, right, up, d Vec) bool {
	dsq := d.dot(d)
	if dsq-dsq != 0 || dsq > p.maxRangeSq {
		return false
	}
	if dsq == 0 {
		return true
	}
	if p.coneOn && dsq <= p.rangeSq {
		if !p.useVert {
			if p.coneFull {
				return true
			}
			dot := fwd.dot(d)
			if p.cosHalf >= 0 {
				if dot >= 0 && dot*dot >= dsq*p.cosHalfSq {
					return true
				}
			} else if dot >= 0 || dot*dot <= dsq*p.cosHalfSq {
				return true
			}
			if !p.periphOn || dsq > p.periphSq {
				return false
			}
			if p.periphFull {
				return true
			}
			if p.cosPeriph >= 0 {
				return dot >= 0 && dot*dot >= dsq*p.cosPeriphSq
			}
			return dot >= 0 || dot*dot <= dsq*p.cosPeriphSq
		}

		// Separate horizontal (yaw) and vertical (elevation) bounds.
		y := up.dot(d)
		if p.vertFull || y*y <= dsq*p.sinVertSq {
			if p.coneFull {
				return true
			}
			z := fwd.dot(d)
			x := right.dot(d)
			hSq := z*z + x*x
			if hSq <= dsq*1e-24 {
				// Point lies directly on ±up (within floating-point tolerance); yaw is 0 and vertical bound already passed.
				return true
			}
			if p.cosHalf >= 0 {
				if z >= 0 && z*z >= hSq*p.cosHalfSq {
					return true
				}
			} else if z >= 0 || z*z <= hSq*p.cosHalfSq {
				return true
			}
		}
		if !p.periphOn || dsq > p.periphSq {
			return false
		}
		if p.periphFull {
			return true
		}
		dot := fwd.dot(d)
		if p.cosPeriph >= 0 {
			return dot >= 0 && dot*dot >= dsq*p.cosPeriphSq
		}
		return dot >= 0 || dot*dot <= dsq*p.cosPeriphSq
	}
	if p.periphOn && dsq <= p.periphSq {
		if p.periphFull {
			return true
		}
		dot := fwd.dot(d)
		if p.cosPeriph >= 0 {
			return dot >= 0 && dot*dot >= dsq*p.cosPeriphSq
		}
		return dot >= 0 || dot*dot <= dsq*p.cosPeriphSq
	}
	return false
}

// Agent is one agent's input to a step.
type Agent struct {
	State           *State
	Self            uint64
	HasSelf         bool
	BodyID          int
	Team            uint8
	Pos, Eye        Vec
	Fwd, Right, Up  Vec
	Sight           Sight
	HearRange       float64
	HearDetect      uint8
	DamageDisabled  bool
	DamageMinAmount float64
	DamageRefAmount float64
	DamageDetect    uint8
	TouchDisabled   bool
	TouchRange      float64
	TouchDetect     uint8
	Forget          time.Duration
}

// Target is a stimulus that can be seen during a step.
type Target struct {
	ID       uint64
	BodyID   int
	Team     uint8
	Pos, Vel Vec

	offStart int
	offLen   int
}

// Noise is a stimulus heard on the next step.
type Noise struct {
	ID       uint64
	Team     uint8
	Pos      Vec
	Loudness float64
}

// Damage is an incoming damage stimulus sensed by Victim on the next step.
type Damage struct {
	Victim   uint64
	Attacker uint64
	Team     uint8
	Pos      Vec
	Dir      Vec
	Amount   float64
}

// Touch is a physical contact or proximity stimulus sensed on the next step.
type Touch struct {
	Observer uint64
	Source   uint64
	Team     uint8
	Pos      Vec
}

// ShareAgent describes one registered agent's state during stimulus sharing.
type ShareAgent struct {
	State   *State
	Self    uint64
	HasSelf bool
	Team    uint8
	Pos     Vec
	Forget  time.Duration
}

// ShareOptions configures squad stimulus propagation.
type ShareOptions struct {
	Radius        float64
	Delay         time.Duration
	StrengthScale float64
	MinStrength   float64
	OnlyVisible   bool
	Attitudes     uint8
	Allow         func(senderIdx, receiverIdx int) bool
}

type pendingShare struct {
	receiver  *State
	id        uint64
	team      uint8
	sense     uint8
	pos, vel  Vec
	srcAge    time.Duration
	strength  float64
	srcBase   float64
	remaining time.Duration
}

// Stats is the line-of-sight work of a step.
type Stats struct {
	Candidates, Checks, Deferred int
}

type pairKey struct {
	seq uint64
	id  uint64
}

func (k pairKey) less(o pairKey) bool {
	return k.seq < o.seq || (k.seq == o.seq && k.id < o.id)
}

type candidate struct {
	agent, target int
	attitude      uint8
	visible       bool
}

const (
	senseSpatialThreshold = 16
	senseMaxGridCoord     = 5e8
)

// Engine steps agents against targets, noises, damage, touch, and delayed shared stimuli and owns the round-robin line-of-sight cursor. Fill Agents and call SetTargets before each Step.
type Engine struct {
	Agents []Agent
	Stats  Stats

	targets       []Target
	targetOffsets []Vec
	maxOffsetLen  float64
	noises        []Noise
	damages       []Damage
	touches       []Touch
	pendingShares []pendingShare
	cands         []candidate
	ranges        []int
	cursor        pairKey
	hasCursor     bool
	nextSeq       uint64

	// Reusable flat spatial hash over targets for sight queries.
	gridCellSize    float64
	gridInvCellSize float64
	gridMask        uint32
	gridBuckets     []int32
	gridNext        []int32
	gridTouched     []int32
	gridBucketStamp []uint32
	gridQueryStamp  uint32
	gridMinCX       int
	gridMaxCX       int
	gridMinCY       int
	gridMaxCY       int
	gridMinCZ       int
	gridMaxCZ       int
	gridActive      bool
}

func isFinite64(v float64) bool {
	return v-v == 0
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

func hashCell3D(cx, cy, cz int, mask uint32) int {
	h := uint64(int64(cx))*0x9e3779b185ebca87 ^
		uint64(int64(cy))*0xc2b2ae3d27d4eb4f ^
		uint64(int64(cz))*0x165667b19e3779f9
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	return int(uint32(h) & mask)
}

func (e *Engine) initTargetBuckets(minBuckets int) {
	size := nextPow2(max(minBuckets, 64))
	e.gridBuckets = make([]int32, size)
	for i := range e.gridBuckets {
		e.gridBuckets[i] = -1
	}
	e.gridBucketStamp = make([]uint32, size)
	e.gridMask = uint32(size - 1)
	e.gridTouched = e.gridTouched[:0]
	e.gridQueryStamp = 0
}

func (e *Engine) buildTargetGrid() {
	e.gridActive = false
	nt := len(e.targets)
	if nt <= senseSpatialThreshold || len(e.Agents) == 0 {
		return
	}
	var sumR float64
	countR := 0
	for i := range e.Agents {
		a := &e.Agents[i]
		if a.Sight.enabled() && a.Sight.maxRange > 0 && isFinite64(a.Sight.maxRange) {
			sumR += a.Sight.maxRange
			countR++
		}
	}
	if countR == 0 {
		return
	}
	cellSize := (sumR / float64(countR)) * 0.5
	if !(cellSize > 0) || !isFinite64(cellSize) {
		return
	}
	inv := 1.0 / cellSize
	if !isFinite64(inv) {
		return
	}

	e.gridCellSize = cellSize
	e.gridInvCellSize = inv
	needBuckets := nt * 2
	if len(e.gridBuckets) == 0 || needBuckets > len(e.gridBuckets) {
		e.initTargetBuckets(needBuckets)
	} else {
		for _, b := range e.gridTouched {
			e.gridBuckets[b] = -1
		}
		e.gridTouched = e.gridTouched[:0]
	}
	if cap(e.gridNext) < nt {
		e.gridNext = make([]int32, nt)
	} else {
		e.gridNext = e.gridNext[:nt]
	}
	if cap(e.gridTouched) < nt {
		e.gridTouched = make([]int32, 0, nt)
	}

	minCX, maxCX := math.MaxInt, math.MinInt
	minCY, maxCY := math.MaxInt, math.MinInt
	minCZ, maxCZ := math.MaxInt, math.MinInt

	for ti := nt - 1; ti >= 0; ti-- {
		p := e.targets[ti].Pos
		fx := p.X * inv
		fy := p.Y * inv
		fz := p.Z * inv
		if !isFinite64(fx) || !isFinite64(fy) || !isFinite64(fz) ||
			math.Abs(fx) > senseMaxGridCoord || math.Abs(fy) > senseMaxGridCoord || math.Abs(fz) > senseMaxGridCoord {
			return
		}
		cx := int(math.Floor(fx))
		cy := int(math.Floor(fy))
		cz := int(math.Floor(fz))
		if cx < minCX {
			minCX = cx
		}
		if cx > maxCX {
			maxCX = cx
		}
		if cy < minCY {
			minCY = cy
		}
		if cy > maxCY {
			maxCY = cy
		}
		if cz < minCZ {
			minCZ = cz
		}
		if cz > maxCZ {
			maxCZ = cz
		}
		b := hashCell3D(cx, cy, cz, e.gridMask)
		head := e.gridBuckets[b]
		if head == -1 {
			e.gridTouched = append(e.gridTouched, int32(b))
		}
		e.gridNext[ti] = head
		e.gridBuckets[b] = int32(ti)
	}

	e.gridMinCX, e.gridMaxCX = minCX, maxCX
	e.gridMinCY, e.gridMaxCY = minCY, maxCY
	e.gridMinCZ, e.gridMaxCZ = minCZ, maxCZ
	e.gridActive = true
}

func sortAgentCandidates(cands []candidate) {
	n := len(cands)
	if n <= 1 {
		return
	}
	if n <= 32 {
		for i := 1; i < n; i++ {
			cur := cands[i]
			j := i - 1
			for j >= 0 && cur.target < cands[j].target {
				cands[j+1] = cands[j]
				j--
			}
			cands[j+1] = cur
		}
		return
	}
	slices.SortFunc(cands, func(a, b candidate) int {
		switch {
		case a.target < b.target:
			return -1
		case a.target > b.target:
			return 1
		}
		return 0
	})
}

// Register claims st for the system owner and gives it the next place in the agent order. It reports false when owner already has st and panics when another system does. A struct copy of a registered State is a separate agent: Register gives it its own copy of the memories, no events and no owner before claiming it, so the copy and the original never share backing arrays.
func (e *Engine) Register(st *State, owner any) bool {
	if st.self != st {
		if st.self != nil {
			st.Mems = slices.Clone(st.Mems)
			st.Events = nil
			st.owner = nil
		}
		st.self = st
	}
	switch st.owner {
	case owner:
		return false
	case nil:
	default:
		panic("ai: a perception already belongs to another perception system")
	}
	st.owner = owner
	e.nextSeq++
	st.seq = e.nextSeq
	return true
}

// PostNoise queues n for the next Step.
func (e *Engine) PostNoise(n Noise) {
	e.noises = append(e.noises, n)
}

// PostDamage queues d for the next Step.
func (e *Engine) PostDamage(d Damage) {
	e.damages = append(e.damages, d)
}

// PostTouch queues tc for the next Step.
func (e *Engine) PostTouch(tc Touch) {
	e.touches = append(e.touches, tc)
}

// DropPending removes any queued delayed shares targeting st.
func (e *Engine) DropPending(st *State) {
	if len(e.pendingShares) == 0 {
		return
	}
	w := 0
	for i := range e.pendingShares {
		if e.pendingShares[i].receiver == st {
			continue
		}
		if w != i {
			e.pendingShares[w] = e.pendingShares[i]
		}
		w++
	}
	if w != len(e.pendingShares) {
		clear(e.pendingShares[w:])
		e.pendingShares = e.pendingShares[:w]
	}
}

// SetTargets sets the step's targets from n calls to at, sorted by ID with the first of each ID kept.
func (e *Engine) SetTargets(n int, at func(i int) Target) {
	e.SetTargetsWithOffsets(n, func(i int) (Target, []Vec) {
		return at(i), nil
	})
}

// SetTargetsWithOffsets sets the step's targets and optional per-target probe offsets, sorted by ID with the first of each ID kept.
func (e *Engine) SetTargetsWithOffsets(n int, at func(i int) (Target, []Vec)) {
	e.targets = e.targets[:0]
	e.targetOffsets = e.targetOffsets[:0]
	e.maxOffsetLen = 0
	if cap(e.targets) < n {
		e.targets = make([]Target, 0, n)
	}
	sortedUnique := true
	var prevID uint64
	for i := range n {
		t, offs := at(i)
		if len(offs) > 0 {
			t.offStart = len(e.targetOffsets)
			t.offLen = len(offs)
			e.targetOffsets = append(e.targetOffsets, offs...)
			for _, off := range offs {
				if off.IsFinite() {
					l := math.Sqrt(off.dot(off))
					if isFinite64(l) && l > e.maxOffsetLen {
						e.maxOffsetLen = l
					}
				}
			}
		} else {
			t.offStart = 0
			t.offLen = 0
		}
		if i > 0 && t.ID <= prevID {
			sortedUnique = false
		}
		prevID = t.ID
		e.targets = append(e.targets, t)
	}
	if sortedUnique {
		return
	}
	slices.SortStableFunc(e.targets, func(a, b Target) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	e.targets = slices.CompactFunc(e.targets, func(a, b Target) bool { return a.ID == b.ID })
	// Recompute maxOffsetLen over surviving deduplicated targets.
	e.maxOffsetLen = 0
	for i := range e.targets {
		t := &e.targets[i]
		for _, off := range e.targetOffsets[t.offStart : t.offStart+t.offLen] {
			if off.IsFinite() {
				l := math.Sqrt(off.dot(off))
				if isFinite64(l) && l > e.maxOffsetLen {
					e.maxOffsetLen = l
				}
			}
		}
	}
}

func (e *Engine) targetInView(a *Agent, t *Target) bool {
	if t.offLen == 0 {
		return a.Sight.inView(a.Fwd, a.Right, a.Up, t.Pos.Sub(a.Eye))
	}
	for _, off := range e.targetOffsets[t.offStart : t.offStart+t.offLen] {
		if a.Sight.inView(a.Fwd, a.Right, a.Up, t.Pos.Add(off).Sub(a.Eye)) {
			return true
		}
	}
	return false
}

// Step advances every agent by dt. attitude rates a team as seen from an observer's team;
// los reports a clear line of sight and may be nil; soundOcc returns sound transmission in [0, 1] and may be nil.
func (e *Engine) Step(
	dt time.Duration,
	budget int,
	attitude func(observer, other uint8) uint8,
	los func(a *Agent, t *Target, from, to Vec) bool,
	soundOcc func(from, to Vec) float64,
) {
	if dt < 0 {
		dt = 0
	}
	for i := range e.Agents {
		st := e.Agents[i].State
		st.Events = st.Events[:0]
		for j := range st.Mems {
			st.Mems[j].Age += dt
			st.Mems[j].sensed = false
		}
	}

	// Sight: gather the pairs in view, in agent order and then target ID order.
	e.cands = e.cands[:0]
	e.ranges = e.ranges[:0]
	e.buildTargetGrid()
	nt := len(e.targets)
	maxOff := e.maxOffsetLen
	for ai := range e.Agents {
		a := &e.Agents[ai]
		candStart := len(e.cands)
		e.ranges = append(e.ranges, candStart)
		if !a.Sight.enabled() || nt == 0 {
			continue
		}
		useGrid := e.gridActive && isFinite64(maxOff)
		var minCX, maxCX, minCY, maxCY, minCZ, maxCZ int
		r := a.Sight.maxRange + maxOff
		if useGrid {
			inv := e.gridInvCellSize
			if !isFinite64(r) || !isFinite64(a.Eye.X) || !isFinite64(a.Eye.Y) || !isFinite64(a.Eye.Z) ||
				math.Abs(a.Eye.X)*inv > senseMaxGridCoord ||
				math.Abs(a.Eye.Y)*inv > senseMaxGridCoord ||
				math.Abs(a.Eye.Z)*inv > senseMaxGridCoord ||
				r*inv > senseMaxGridCoord {
				useGrid = false
			} else {
				minCX = max(int(math.Floor((a.Eye.X-r)*inv)), e.gridMinCX)
				maxCX = min(int(math.Floor((a.Eye.X+r)*inv)), e.gridMaxCX)
				if minCX > maxCX {
					continue
				}
				minCY = max(int(math.Floor((a.Eye.Y-r)*inv)), e.gridMinCY)
				maxCY = min(int(math.Floor((a.Eye.Y+r)*inv)), e.gridMaxCY)
				if minCY > maxCY {
					continue
				}
				minCZ = max(int(math.Floor((a.Eye.Z-r)*inv)), e.gridMinCZ)
				maxCZ = min(int(math.Floor((a.Eye.Z+r)*inv)), e.gridMaxCZ)
				if minCZ > maxCZ {
					continue
				}
				spanX := maxCX - minCX + 1
				spanY := maxCY - minCY + 1
				spanZ := maxCZ - minCZ + 1
				if spanX > nt || spanY > nt || spanZ > nt || int64(spanX)*int64(spanY)*int64(spanZ) > int64(nt) {
					useGrid = false
				}
			}
		}

		if !useGrid {
			for ti := range e.targets {
				t := &e.targets[ti]
				if a.HasSelf && t.ID == a.Self {
					continue
				}
				if !e.targetInView(a, t) {
					continue
				}
				att := attitude(a.Team, t.Team)
				if !Detects(a.Sight.detect, att) {
					continue
				}
				e.cands = append(e.cands, candidate{agent: ai, target: ti, attitude: att})
			}
			continue
		}

		e.gridQueryStamp++
		if e.gridQueryStamp == 0 {
			clear(e.gridBucketStamp)
			e.gridQueryStamp = 1
		}
		stamp := e.gridQueryStamp
		cellSize := e.gridCellSize
		rSq := r * r
		rSqTol := rSq*(1+1e-9) + 1e-18
		eye := a.Eye

		for cz := minCZ; cz <= maxCZ; cz++ {
			cellMinZ := float64(cz) * cellSize
			cellMaxZ := cellMinZ + cellSize
			var dzCell float64
			if eye.Z < cellMinZ {
				dzCell = cellMinZ - eye.Z
			} else if eye.Z > cellMaxZ {
				dzCell = eye.Z - cellMaxZ
			}
			dzSq := dzCell * dzCell
			if dzSq > rSqTol {
				continue
			}
			for cy := minCY; cy <= maxCY; cy++ {
				cellMinY := float64(cy) * cellSize
				cellMaxY := cellMinY + cellSize
				var dyCell float64
				if eye.Y < cellMinY {
					dyCell = cellMinY - eye.Y
				} else if eye.Y > cellMaxY {
					dyCell = eye.Y - cellMaxY
				}
				dyzSq := dyCell*dyCell + dzSq
				if dyzSq > rSqTol {
					continue
				}
				for cx := minCX; cx <= maxCX; cx++ {
					cellMinX := float64(cx) * cellSize
					cellMaxX := cellMinX + cellSize
					var dxCell float64
					if eye.X < cellMinX {
						dxCell = cellMinX - eye.X
					} else if eye.X > cellMaxX {
						dxCell = eye.X - cellMaxX
					}
					if dxCell*dxCell+dyzSq > rSqTol {
						continue
					}
					b := hashCell3D(cx, cy, cz, e.gridMask)
					if e.gridBucketStamp[b] == stamp {
						continue
					}
					e.gridBucketStamp[b] = stamp
					for idx := e.gridBuckets[b]; idx != -1; idx = e.gridNext[idx] {
						ti := int(idx)
						t := &e.targets[ti]
						if a.HasSelf && t.ID == a.Self {
							continue
						}
						if !e.targetInView(a, t) {
							continue
						}
						att := attitude(a.Team, t.Team)
						if !Detects(a.Sight.detect, att) {
							continue
						}
						e.cands = append(e.cands, candidate{agent: ai, target: ti, attitude: att})
					}
				}
			}
		}
		sortAgentCandidates(e.cands[candStart:])
	}
	e.ranges = append(e.ranges, len(e.cands))
	e.checkLineOfSight(budget, los)

	for ai := range e.Agents {
		a := &e.Agents[ai]
		for _, c := range e.cands[e.ranges[ai]:e.ranges[ai+1]] {
			if c.visible {
				see(a, &e.targets[c.target], c.attitude)
			}
		}
		for j := range a.State.Mems {
			m := &a.State.Mems[j]
			if m.Visible && !m.sensed {
				m.Visible = false
				a.State.Events = append(a.State.Events, Event{Lost, *m})
			}
		}
	}

	// Hearing, in the order noises were posted.
	for ai := range e.Agents {
		a := &e.Agents[ai]
		if a.HearRange <= 0 {
			continue
		}
		for ni := range e.noises {
			hear(a, &e.noises[ni], attitude, soundOcc)
		}
	}
	e.noises = e.noises[:0]

	// Damage, in the order damage stimuli were posted.
	if len(e.damages) > 0 {
		for ai := range e.Agents {
			a := &e.Agents[ai]
			if a.DamageDisabled || !a.HasSelf {
				continue
			}
			for di := range e.damages {
				feelDamage(a, &e.damages[di], attitude)
			}
		}
		e.damages = e.damages[:0]
	}

	// Touch, in the order touch stimuli were posted.
	if len(e.touches) > 0 {
		for ai := range e.Agents {
			a := &e.Agents[ai]
			if a.TouchDisabled {
				continue
			}
			for ti := range e.touches {
				feelTouch(a, &e.touches[ti], attitude)
			}
		}
		e.touches = e.touches[:0]
	}

	// Delayed squad stimulus deliveries.
	if len(e.pendingShares) > 0 {
		w := 0
		for i := range e.pendingShares {
			ps := e.pendingShares[i]
			ps.remaining -= dt
			ps.srcAge += dt
			if ps.remaining > 0 {
				e.pendingShares[w] = ps
				w++
				continue
			}
			// Deliver to matching live agent if still registered in this system.
			for ai := range e.Agents {
				a := &e.Agents[ai]
				if a.State == ps.receiver {
					applyShared(a.State, a.Self, a.HasSelf, a.Team, a.Forget, ps, attitude)
					break
				}
			}
		}
		if w != len(e.pendingShares) {
			clear(e.pendingShares[w:])
			e.pendingShares = e.pendingShares[:w]
		}
	}

	// Forgetting.
	for ai := range e.Agents {
		a := &e.Agents[ai]
		st := a.State
		mems := st.Mems
		forget := a.Forget
		w := 0
		for r := range mems {
			m := &mems[r]
			if !m.sensed && !m.Visible && m.Age >= forget {
				st.Events = append(st.Events, Event{Forgotten, *m})
				continue
			}
			if w != r {
				mems[w] = *m
			}
			w++
		}
		if w != len(mems) {
			clear(mems[w:])
			st.Mems = mems[:w]
		}
	}
}

// checkLineOfSight resolves each candidate's visibility. A nil los sees every candidate without a check, so the budget does not apply. When a positive budget cannot cover every candidate, it checks budget of them round-robin, starting from the first pair after the cursor in (agent, target ID) order, and the rest keep the visibility they had; otherwise it checks all of them in order.
func (e *Engine) checkLineOfSight(budget int, los func(a *Agent, t *Target, from, to Vec) bool) {
	n := len(e.cands)
	e.Stats = Stats{Candidates: n}
	if los == nil {
		for i := range e.cands {
			e.cands[i].visible = true
		}
		return
	}
	limited := budget > 0 && n > budget
	start := 0
	if limited && e.hasCursor {
		// Candidates are sorted by key, so the resume point is a binary search away.
		start = sort.Search(n, func(i int) bool { return e.cursor.less(e.key(i)) }) % n
	}
	for k := range n {
		i := (start + k) % n
		c := &e.cands[i]
		a := &e.Agents[c.agent]
		t := &e.targets[c.target]
		if limited && e.Stats.Checks == budget {
			if j, ok := a.State.Find(t.ID); ok {
				c.visible = a.State.Mems[j].Visible
			}
			e.Stats.Deferred++
			continue
		}
		if t.offLen == 0 {
			c.visible = los(a, t, a.Eye, t.Pos)
		} else {
			vis := false
			for _, off := range e.targetOffsets[t.offStart : t.offStart+t.offLen] {
				pt := t.Pos.Add(off)
				if !a.Sight.inView(a.Fwd, a.Right, a.Up, pt.Sub(a.Eye)) {
					continue
				}
				if los(a, t, a.Eye, pt) {
					vis = true
					break
				}
			}
			c.visible = vis
		}
		e.Stats.Checks++
		if limited {
			e.cursor, e.hasCursor = e.key(i), true
		}
	}
}

func (e *Engine) key(i int) pairKey {
	c := e.cands[i]
	return pairKey{e.Agents[c.agent].State.seq, e.targets[c.target].ID}
}

func see(a *Agent, t *Target, att uint8) {
	st := a.State
	vel := t.Vel.finite()
	i, ok := st.Find(t.ID)
	if !ok {
		m := Memory{ID: t.ID, Team: t.Team, Attitude: att, Sense: BySight, Pos: t.Pos, Vel: vel, Visible: true, base: 1, sensed: true}
		st.Mems = slices.Insert(st.Mems, i, m)
		st.Events = append(st.Events, Event{Gained, m})
		return
	}
	m := &st.Mems[i]
	changed := !m.Visible || m.Sense != BySight || m.Pos != t.Pos || m.Vel != vel || m.Team != t.Team || m.Attitude != att
	m.Team, m.Attitude, m.Sense = t.Team, att, BySight
	m.Pos, m.Vel = t.Pos, vel
	m.Age, m.base = 0, 1
	m.Visible, m.sensed = true, true
	if changed {
		st.Events = append(st.Events, Event{Updated, *m})
	}
}

func hear(a *Agent, n *Noise, attitude func(observer, other uint8) uint8, soundOcc func(from, to Vec) float64) {
	if a.HasSelf && n.ID == a.Self {
		return
	}
	// An infinite reach hears every noise at a finite distance at full strength, as an infinite sight range sees everything.
	reach := a.HearRange * n.Loudness
	if !(reach > 0) {
		return
	}
	att := attitude(a.Team, n.Team)
	if !Detects(a.HearDetect, att) {
		return
	}
	d := n.Pos.Sub(a.Eye)
	dist := math.Sqrt(d.dot(d))
	if math.IsNaN(dist) || math.IsInf(dist, 0) || dist > reach {
		return
	}
	if soundOcc != nil {
		trans := soundOcc(n.Pos, a.Eye)
		if math.IsNaN(trans) || trans <= 0 {
			return
		}
		if trans > 1 {
			trans = 1
		}
		reach *= trans
		if !(reach > 0) || dist > reach {
			return
		}
	}
	s := 1.0
	if !math.IsInf(reach, 1) {
		s = 1 - dist/reach
	}
	st := a.State
	i, ok := st.Find(n.ID)
	if !ok {
		m := Memory{ID: n.ID, Team: n.Team, Attitude: att, Sense: ByHearing, Pos: n.Pos, base: s, sensed: true}
		st.Mems = slices.Insert(st.Mems, i, m)
		st.Events = append(st.Events, Event{Gained, m})
		return
	}
	m := &st.Mems[i]
	if m.Visible {
		// Sight already places the stimulus exactly.
		return
	}
	m.base = max(float64(m.Strength(a.Forget)), s)
	m.Team, m.Attitude, m.Sense = n.Team, att, ByHearing
	m.Pos, m.Vel = n.Pos, Vec{}
	m.Age, m.sensed = 0, true
	st.Events = append(st.Events, Event{Updated, *m})
}

func feelDamage(a *Agent, d *Damage, attitude func(observer, other uint8) uint8) {
	if d.Victim == 0 || d.Victim != a.Self {
		return
	}
	if d.Attacker == a.Self {
		return
	}
	if !(d.Amount > 0) {
		return
	}
	if math.IsNaN(a.DamageMinAmount) || (a.DamageMinAmount > 0 && d.Amount < a.DamageMinAmount) {
		return
	}
	att := attitude(a.Team, d.Team)
	if !Detects(a.DamageDetect, att) {
		return
	}
	if !d.Pos.IsFinite() {
		return
	}
	pos := d.Pos
	if pos == (Vec{}) && d.Dir != (Vec{}) {
		if !d.Dir.IsFinite() {
			return
		}
		dir := d.Dir.Norm(Vec{})
		if dir != (Vec{}) {
			p := a.Eye.Add(dir)
			if !p.IsFinite() {
				return
			}
			pos = p
		}
	}
	s := 1.0
	if a.DamageRefAmount > 0 && isFinite64(a.DamageRefAmount) {
		s = min(max(d.Amount/a.DamageRefAmount, 0), 1)
	}
	st := a.State
	i, ok := st.Find(d.Attacker)
	if !ok {
		m := Memory{ID: d.Attacker, Team: d.Team, Attitude: att, Sense: ByDamage, Pos: pos, base: s, sensed: true}
		st.Mems = slices.Insert(st.Mems, i, m)
		st.Events = append(st.Events, Event{Gained, m})
		return
	}
	m := &st.Mems[i]
	if m.Visible {
		return
	}
	m.base = max(float64(m.Strength(a.Forget)), s)
	m.Team, m.Attitude, m.Sense = d.Team, att, ByDamage
	m.Pos, m.Vel = pos, Vec{}
	m.Age, m.sensed = 0, true
	st.Events = append(st.Events, Event{Updated, *m})
}

func feelTouch(a *Agent, tc *Touch, attitude func(observer, other uint8) uint8) {
	if a.HasSelf && tc.Source == a.Self {
		return
	}
	if !tc.Pos.IsFinite() {
		return
	}
	if tc.Observer != 0 {
		if !a.HasSelf || a.Self != tc.Observer {
			return
		}
	} else {
		if !(a.TouchRange > 0) {
			return
		}
		d := tc.Pos.Sub(a.Pos)
		dist := math.Sqrt(d.dot(d))
		if math.IsNaN(dist) || math.IsInf(dist, 0) || dist > a.TouchRange {
			return
		}
	}
	att := attitude(a.Team, tc.Team)
	if !Detects(a.TouchDetect, att) {
		return
	}
	st := a.State
	i, ok := st.Find(tc.Source)
	if !ok {
		m := Memory{ID: tc.Source, Team: tc.Team, Attitude: att, Sense: ByTouch, Pos: tc.Pos, base: 1, sensed: true}
		st.Mems = slices.Insert(st.Mems, i, m)
		st.Events = append(st.Events, Event{Gained, m})
		return
	}
	m := &st.Mems[i]
	if m.Visible {
		return
	}
	m.base = 1
	m.Team, m.Attitude, m.Sense = tc.Team, att, ByTouch
	m.Pos, m.Vel = tc.Pos, Vec{}
	m.Age, m.sensed = 0, true
	st.Events = append(st.Events, Event{Updated, *m})
}

// Share propagates eligible memories from agents[senderIdx] (or all agents when senderIdx < 0)
// to nearby eligible receivers in deterministic order. Immediate shares (Delay <= 0) are applied
// after snapshotting all outbound items so one call never cascades across multiple hops; delayed
// shares (Delay > 0) are queued and delivered on subsequent Steps.
// Returns the number of deliveries applied (Delay <= 0) or queued (Delay > 0).
func (e *Engine) Share(agents []ShareAgent, senderIdx int, cfg ShareOptions, attitude func(observer, other uint8) uint8) int {
	if len(agents) < 2 {
		return 0
	}
	if !(cfg.Radius > 0) {
		return 0
	}
	if math.IsNaN(cfg.MinStrength) {
		return 0
	}
	scale := cfg.StrengthScale
	if scale == 0 {
		scale = 1
	}
	if math.IsNaN(scale) || scale < 0 {
		return 0
	}
	if scale > 1 {
		scale = 1
	}

	startS, endS := 0, len(agents)
	if senderIdx >= 0 {
		if senderIdx >= len(agents) {
			return 0
		}
		startS, endS = senderIdx, senderIdx+1
	}

	delayed := cfg.Delay > 0
	var batch []pendingShare
	for si := startS; si < endS; si++ {
		sender := &agents[si]
		if len(sender.State.Mems) == 0 || !sender.Pos.IsFinite() {
			continue
		}
		for ri := range agents {
			if ri == si {
				continue
			}
			recv := &agents[ri]
			if !recv.Pos.IsFinite() {
				continue
			}
			if cfg.Allow != nil {
				if !cfg.Allow(si, ri) {
					continue
				}
			} else if attitude(sender.Team, recv.Team) != Friendly {
				continue
			}
			d := recv.Pos.Sub(sender.Pos)
			dist := math.Sqrt(d.dot(d))
			if math.IsNaN(dist) || math.IsInf(dist, 0) || dist > cfg.Radius {
				continue
			}
			for mi := range sender.State.Mems {
				m := &sender.State.Mems[mi]
				if cfg.OnlyVisible && !m.Visible {
					continue
				}
				if recv.HasSelf && m.ID == recv.Self {
					continue
				}
				if !Detects(cfg.Attitudes, m.Attitude) {
					continue
				}
				str := float64(m.Strength(sender.Forget))
				if str < cfg.MinStrength {
					continue
				}
				scaled := min(max(str*scale, 0), 1)
				batch = append(batch, pendingShare{
					receiver:  recv.State,
					id:        m.ID,
					team:      m.Team,
					sense:     m.Sense,
					pos:       m.Pos,
					vel:       m.Vel,
					srcAge:    m.Age,
					strength:  scaled,
					srcBase:   m.base * scale,
					remaining: cfg.Delay,
				})
			}
		}
	}

	if delayed {
		e.pendingShares = append(e.pendingShares, batch...)
		return len(batch)
	}

	delivered := 0
	for _, ps := range batch {
		for ri := range agents {
			recv := &agents[ri]
			if recv.State == ps.receiver {
				if applyShared(recv.State, recv.Self, recv.HasSelf, recv.Team, recv.Forget, ps, attitude) {
					delivered++
				}
				break
			}
		}
	}
	return delivered
}

func applyShared(st *State, self uint64, hasSelf bool, team uint8, forget time.Duration, ps pendingShare, attitude func(observer, other uint8) uint8) bool {
	if hasSelf && ps.id == self {
		return false
	}
	att := attitude(team, ps.team)
	vel := ps.vel.finite()

	// Preserve source age (including transit delay) when ForgetAfter > 0 so shared intel
	// reflects true staleness for PredictedPos, rejects expired in-flight intel, and prevents
	// A<->B echo loops.
	age := ps.srcAge
	if age < 0 || forget <= 0 {
		age = 0
	} else if age >= forget {
		return false
	}
	base := ps.strength
	if age > 0 && forget > 0 {
		base = ps.strength + age.Seconds()/forget.Seconds()
	}

	i, ok := st.Find(ps.id)
	if !ok {
		m := Memory{
			ID:       ps.id,
			Team:     ps.team,
			Attitude: att,
			Sense:    ps.sense,
			Pos:      ps.pos,
			Vel:      vel,
			Age:      age,
			base:     base,
			sensed:   true,
		}
		st.Mems = slices.Insert(st.Mems, i, m)
		st.Events = append(st.Events, Event{Gained, m})
		return true
	}
	m := &st.Mems[i]
	if m.Visible {
		// Direct live sight always wins over shared intel.
		return false
	}
	curStrength := float64(m.Strength(forget))
	// Never let stale or identical shared intel overwrite a fresher or already-identical memory.
	if age > m.Age {
		return false
	}
	if age == m.Age && m.Pos == ps.pos && m.Vel == vel && m.Team == ps.team && m.Attitude == att && m.Sense == ps.sense {
		// Require both current strength and scaled base strength to strictly exceed the receiver's
		// existing memory so repeated shares with 0 < StrengthScale < 1 never inflate m.base or
		// emit spurious EventUpdated notifications as memories decay.
		if ps.strength <= curStrength+1e-6 || ps.srcBase <= m.base+1e-6 {
			return false
		}
	}
	effStrength := max(curStrength, ps.strength)
	if age > 0 && forget > 0 {
		base = effStrength + age.Seconds()/forget.Seconds()
	} else {
		base = effStrength
	}
	m.Team, m.Attitude, m.Sense = ps.team, att, ps.sense
	m.Pos, m.Vel = ps.pos, vel
	m.Age, m.base, m.sensed = age, base, true
	st.Events = append(st.Events, Event{Updated, *m})
	return true
}
