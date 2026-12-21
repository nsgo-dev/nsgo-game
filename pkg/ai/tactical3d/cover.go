package tactical3d

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/tagmatch"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// CoverPoint is a 3D tactical cover position beside an obstacle.
//
// Facing is a unit 3D vector pointing from Pos into the cover obstacle (the incoming threat
// direction blocked by the cover; the obstacle's outward surface normal is Facing.Neg()).
// Up is the optional local surface up vector (defaults to (0, 1, 0) when zero).
type CoverPoint struct {
	// ID uniquely identifies this cover point for reservations and deterministic tie-breaking.
	ID uint64
	// Pos is the 3D world-space standing position where an agent takes cover.
	Pos math3d.Vec3
	// Facing is the unit 3D vector pointing from Pos into the cover obstacle.
	Facing math3d.Vec3
	// Up is the optional local surface normal / up vector (defaults to (0, 1, 0) when zero).
	Up math3d.Vec3
	// Height indicates whether this cover is ai.CoverHalf or ai.CoverFull.
	Height ai.CoverHeight
	// Tags holds optional hierarchical labels such as "cover.balcony" or "cover.half.crate".
	Tags []string
}

// HasTag reports whether c carries tag or a child tag under it (for example,
// a cover point tagged "cover.balcony.north" matches "cover.balcony" and "cover").
func (c CoverPoint) HasTag(tag string) bool {
	return tagmatch.HasTag(c.Tags, tag)
}

// HasExactTag reports whether c carries tag literally without parent matching.
func (c CoverPoint) HasExactTag(tag string) bool {
	return slices.Contains(c.Tags, tag)
}

// CoverPointFrom2D promotes an XZ-projected ai.CoverPoint (such as one produced by
// cover3d.FromWorld, where Pos stores (X, Z) and Elevation stores Y) into a 3D CoverPoint.
func CoverPointFrom2D(cp ai.CoverPoint) CoverPoint {
	return CoverPoint{
		ID:     cp.ID,
		Pos:    math3d.Vec3{X: cp.Pos.X, Y: cp.Elevation, Z: cp.Pos.Y},
		Facing: math3d.Vec3{X: cp.Facing.X, Y: 0, Z: cp.Facing.Y},
		Up:     math3d.Vec3UnitY(),
		Height: cp.Height,
		Tags:   slices.Clone(cp.Tags),
	}
}

// CoverPointsFrom2D promotes a slice of XZ-projected ai.CoverPoint values into 3D CoverPoints.
func CoverPointsFrom2D(pts []ai.CoverPoint) []CoverPoint {
	if len(pts) == 0 {
		return nil
	}
	out := make([]CoverPoint, len(pts))
	for i := range pts {
		out[i] = CoverPointFrom2D(pts[i])
	}
	return out
}

// Reservation records one agent's active exclusive claim on a 3D tactical position or cover point.
type Reservation struct {
	// AgentID identifies the agent holding the reservation.
	AgentID uint64
	// CoverID is the reserved CoverPoint.ID (0 for non-cover positions).
	CoverID uint64
	// Pos is the reserved 3D world position.
	Pos math3d.Vec3
	// Remaining is the time left before automatic expiration when HasTimeout is true.
	Remaining time.Duration
	// HasTimeout reports whether this reservation automatically expires via Step(dt).
	HasTimeout bool
}

// PointReservations tracks exclusive 3D tactical point reservations across agents.
//
// Separation is measured in true 3D Euclidean distance so agents on vertically stacked floors
// separated by at least MinSeparation do not block each other's positions. Each agent holds at
// most one active reservation: reserving a new spot atomically replaces that agent's prior
// reservation, while two different agents can never hold the same CoverID or positions closer
// than MinSeparation. Step(dt) deterministically expires timed reservations with zero allocations.
//
// PointReservations is not safe for concurrent use; drive it on gameloop.Loop's fixed steps.
type PointReservations struct {
	cfg     ai.ReservationConfig
	entries []Reservation
}

// NewPointReservations returns a 3D PointReservations tracker configured with cfg.
func NewPointReservations(cfg ai.ReservationConfig) *PointReservations {
	if cfg.MinSeparation < 0 || math.IsNaN(float64(cfg.MinSeparation)) || math.IsInf(float64(cfg.MinSeparation), 0) {
		cfg.MinSeparation = 0
	}
	if cfg.DefaultTimeout < 0 {
		cfg.DefaultTimeout = 0
	}
	return &PointReservations{cfg: cfg}
}

// Config returns the tracker's effective ai.ReservationConfig.
func (r *PointReservations) Config() ai.ReservationConfig {
	if r == nil {
		return ai.ReservationConfig{}
	}
	return r.cfg
}

// Count returns the number of currently active reservations.
func (r *PointReservations) Count() int {
	if r == nil {
		return 0
	}
	return len(r.entries)
}

// Clear removes all active reservations while retaining slice capacity.
func (r *PointReservations) Clear() {
	if r == nil {
		return
	}
	r.entries = r.entries[:0]
}

// Get returns agentID's active reservation, if any.
func (r *PointReservations) Get(agentID uint64) (Reservation, bool) {
	if r == nil || agentID == 0 {
		return Reservation{}, false
	}
	if idx := r.indexOfAgent(agentID); idx >= 0 {
		return r.entries[idx], true
	}
	return Reservation{}, false
}

// HolderOfCover returns the AgentID currently holding coverID, if any.
func (r *PointReservations) HolderOfCover(coverID uint64) (uint64, bool) {
	if r == nil || coverID == 0 {
		return 0, false
	}
	for i := range r.entries {
		if r.entries[i].CoverID == coverID {
			return r.entries[i].AgentID, true
		}
	}
	return 0, false
}

// IsReservedByOther reports whether coverID (when non-zero) or pos (within 3D MinSeparation)
// is currently reserved by an agent other than agentID.
func (r *PointReservations) IsReservedByOther(agentID, coverID uint64, pos math3d.Vec3) bool {
	if r == nil {
		return false
	}
	minSepSq := float64(r.cfg.MinSeparation) * float64(r.cfg.MinSeparation)
	for i := range r.entries {
		e := &r.entries[i]
		if e.AgentID == agentID && agentID != 0 {
			continue
		}
		if coverID != 0 && e.CoverID == coverID {
			return true
		}
		if minSepSq > 0 {
			dx := float64(e.Pos.X) - float64(pos.X)
			dy := float64(e.Pos.Y) - float64(pos.Y)
			dz := float64(e.Pos.Z) - float64(pos.Z)
			if dx*dx+dy*dy+dz*dz < minSepSq {
				return true
			}
		}
	}
	return false
}

// Reserve reserves candidate c for agentID for timeout (or Config().DefaultTimeout when timeout <= 0).
//
// It returns false without altering agentID's existing reservation if agentID is 0 or if the
// candidate conflicts with another agent's reservation. On success, any prior reservation held by
// agentID is replaced atomically.
func (r *PointReservations) Reserve(agentID uint64, c Candidate, timeout time.Duration) bool {
	return r.reserve(agentID, c.CoverID, c.Pos, timeout)
}

// ReserveCover reserves CoverPoint cp for agentID for timeout (or Config().DefaultTimeout when timeout <= 0).
func (r *PointReservations) ReserveCover(agentID uint64, cp CoverPoint, timeout time.Duration) bool {
	return r.reserve(agentID, cp.ID, cp.Pos, timeout)
}

// ReservePos reserves an arbitrary 3D world position pos for agentID for timeout (or Config().DefaultTimeout when timeout <= 0).
func (r *PointReservations) ReservePos(agentID uint64, pos math3d.Vec3, timeout time.Duration) bool {
	return r.reserve(agentID, 0, pos, timeout)
}

func (r *PointReservations) reserve(agentID, coverID uint64, pos math3d.Vec3, timeout time.Duration) bool {
	if r == nil || agentID == 0 || !isFiniteVec3(pos) {
		return false
	}
	if r.IsReservedByOther(agentID, coverID, pos) {
		return false
	}
	dur := timeout
	if dur <= 0 {
		dur = r.cfg.DefaultTimeout
	}
	entry := Reservation{
		AgentID:    agentID,
		CoverID:    coverID,
		Pos:        pos,
		Remaining:  dur,
		HasTimeout: dur > 0,
	}
	if idx := r.indexOfAgent(agentID); idx >= 0 {
		r.entries[idx] = entry
		return true
	}
	r.entries = append(r.entries, entry)
	return true
}

// Refresh resets the timeout of agentID's active reservation to timeout (or DefaultTimeout when <= 0).
func (r *PointReservations) Refresh(agentID uint64, timeout time.Duration) bool {
	if r == nil || agentID == 0 {
		return false
	}
	idx := r.indexOfAgent(agentID)
	if idx < 0 {
		return false
	}
	dur := timeout
	if dur <= 0 {
		dur = r.cfg.DefaultTimeout
	}
	r.entries[idx].Remaining = dur
	r.entries[idx].HasTimeout = dur > 0
	return true
}

// Release frees agentID's active reservation (for example on death or disengage).
// It returns true if agentID held a reservation.
func (r *PointReservations) Release(agentID uint64) bool {
	if r == nil || agentID == 0 {
		return false
	}
	idx := r.indexOfAgent(agentID)
	if idx < 0 {
		return false
	}
	r.removeAt(idx)
	return true
}

// ReleaseCover frees whichever agent currently holds coverID (for example when destructible cover breaks).
func (r *PointReservations) ReleaseCover(coverID uint64) bool {
	if r == nil || coverID == 0 {
		return false
	}
	for i := range r.entries {
		if r.entries[i].CoverID == coverID {
			r.removeAt(i)
			return true
		}
	}
	return false
}

// Step advances all timed reservations by dt and removes any whose remaining time reaches <= 0.
// Preserves deterministic order and performs zero heap allocations.
func (r *PointReservations) Step(dt time.Duration) {
	if r == nil || dt <= 0 || len(r.entries) == 0 {
		return
	}
	dst := 0
	for i := range r.entries {
		e := r.entries[i]
		if e.HasTimeout {
			e.Remaining -= dt
			if e.Remaining <= 0 {
				continue
			}
		}
		r.entries[dst] = e
		dst++
	}
	r.entries = r.entries[:dst]
}

// Entries appends all active reservations to dst[:0] in deterministic ascending AgentID order.
func (r *PointReservations) Entries(dst []Reservation) []Reservation {
	if r == nil {
		return dst[:0]
	}
	dst = append(dst[:0], r.entries...)
	for i := 1; i < len(dst); i++ {
		v := dst[i]
		j := i - 1
		for j >= 0 && dst[j].AgentID > v.AgentID {
			dst[j+1] = dst[j]
			j--
		}
		dst[j+1] = v
	}
	return dst
}

func (r *PointReservations) indexOfAgent(agentID uint64) int {
	for i := range r.entries {
		if r.entries[i].AgentID == agentID {
			return i
		}
	}
	return -1
}

func (r *PointReservations) removeAt(idx int) {
	copy(r.entries[idx:], r.entries[idx+1:])
	r.entries = r.entries[:len(r.entries)-1]
}
