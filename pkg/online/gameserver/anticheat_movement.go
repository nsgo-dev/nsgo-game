package gameserver

import (
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const defaultMovementBurstDuration = 100 * time.Millisecond

// Vec3 is a lightweight 3D vector used by server-side anti-cheat validators so
// pkg/online/gameserver remains pure headless Go with no physics or UI deps.
type Vec3 struct {
	X, Y, Z float64
}

// Add returns v + other.
func (v Vec3) Add(other Vec3) Vec3 {
	return Vec3{X: v.X + other.X, Y: v.Y + other.Y, Z: v.Z + other.Z}
}

// Sub returns v - other.
func (v Vec3) Sub(other Vec3) Vec3 {
	return Vec3{X: v.X - other.X, Y: v.Y - other.Y, Z: v.Z - other.Z}
}

// Scale returns v multiplied by s.
func (v Vec3) Scale(s float64) Vec3 {
	return Vec3{X: v.X * s, Y: v.Y * s, Z: v.Z * s}
}

// Dot returns the dot product of v and other.
func (v Vec3) Dot(other Vec3) float64 {
	return v.X*other.X + v.Y*other.Y + v.Z*other.Z
}

// LenSq returns the squared Euclidean length of v.
func (v Vec3) LenSq() float64 {
	return v.Dot(v)
}

// Len returns the Euclidean length of v.
func (v Vec3) Len() float64 {
	return math.Sqrt(v.LenSq())
}

// Distance returns the Euclidean distance between v and other.
func (v Vec3) Distance(other Vec3) float64 {
	return v.Sub(other).Len()
}

// Lerp linearly interpolates between v and other by t.
func (v Vec3) Lerp(other Vec3, t float64) Vec3 {
	return Vec3{
		X: v.X + (other.X-v.X)*t,
		Y: v.Y + (other.Y-v.Y)*t,
		Z: v.Z + (other.Z-v.Z)*t,
	}
}

// IsFinite reports whether all three components of v are finite (not NaN or Inf).
func (v Vec3) IsFinite() bool {
	return isFinite64(v.X) && isFinite64(v.Y) && isFinite64(v.Z)
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite32(v float32) bool {
	return isFinite64(float64(v))
}

// MovementViolation classifies why MovementValidator rejected a movement update.
type MovementViolation string

const (
	MovementOK          MovementViolation = ""
	MovementNonFinite   MovementViolation = "non_finite"
	MovementOutOfBounds MovementViolation = "out_of_bounds"
	MovementTeleport    MovementViolation = "teleport"
	MovementSpeed       MovementViolation = "speed"
	MovementVelocity    MovementViolation = "velocity"
)

// MovementConfig configures server-side movement sanity checks for
// MovementValidator.
type MovementConfig struct {
	// MaxSpeed is the maximum sustained speed in world units per second;
	// non-positive disables speed validation.
	MaxSpeed float64
	// MaxVelocity, when positive, caps the magnitude of the client-reported
	// velocity vector independently of position deltas.
	MaxVelocity float64
	// MaxTeleportDistance caps the single-update displacement regardless of
	// elapsed time; non-positive disables the hard teleport cap.
	MaxTeleportDistance float64
	// SpeedTolerance adds a small fixed distance margin (in world units) to
	// absorb quantization and minor jitter on top of MaxSpeed*dt.
	SpeedTolerance float64
	// BurstDuration bounds how much movement distance may be carried across
	// clumped packets (for example two updates arriving in the same tick);
	// defaults to 100ms when non-positive and MaxSpeed > 0.
	BurstDuration time.Duration
	// MinY and MaxY bound the vertical coordinate when HasVerticalBounds is true
	// or MinY < MaxY.
	MinY              float64
	MaxY              float64
	HasVerticalBounds bool
	// Now is the clock used by Check and OwnerUpdateHandler; nil uses time.Now.
	Now func() time.Time
	// OnRubberband, when set, is called without holding the validator's lock
	// whenever an update is rejected and snapped back to the last valid position.
	OnRubberband func(MovementCorrection)
}

// MovementCorrection describes a rejected movement update and the authoritative
// position to rubberband the client back to.
type MovementCorrection struct {
	Peer       netplay.PeerID
	Entity     netplay.EntityID
	Violation  MovementViolation
	Claimed    Vec3
	Corrected  Vec3
	Distance   float64
	MaxAllowed float64
	Time       time.Time
}

// MovementResult is the outcome of validating one movement update.
type MovementResult struct {
	Allowed    bool
	Violation  MovementViolation
	Corrected  Vec3
	Distance   float64
	MaxAllowed float64
}

type entityMoveState struct {
	pos      Vec3
	lastTime time.Time
	budget   float64
}

// MovementValidator validates client-reported entity positions and velocities
// against NaN/Inf, vertical bounds, single-step teleport caps, and sustained
// speed budgets, emitting rubberband corrections on violations. It plugs
// directly into netplay.ServerWorld.OnOwnerUpdate via OwnerUpdateHandler.
// Safe for concurrent use.
type MovementValidator struct {
	cfg           MovementConfig
	burstDuration time.Duration
	checkVertical bool

	mu       sync.Mutex
	entities map[netplay.EntityID]*entityMoveState
}

// NewMovementValidator returns a MovementValidator configured by cfg.
// Non-finite or negative rate/distance thresholds are sanitized to 0 so NaN
// configuration values can never silently disable speed or teleport checks.
func NewMovementValidator(cfg MovementConfig) *MovementValidator {
	cfg.MaxSpeed = nonNegFinite(cfg.MaxSpeed)
	cfg.MaxVelocity = nonNegFinite(cfg.MaxVelocity)
	cfg.MaxTeleportDistance = nonNegFinite(cfg.MaxTeleportDistance)
	cfg.SpeedTolerance = nonNegFinite(cfg.SpeedTolerance)
	burst := cfg.BurstDuration
	if burst <= 0 {
		burst = defaultMovementBurstDuration
	}
	checkVertical := cfg.HasVerticalBounds || (isFinite64(cfg.MinY) && isFinite64(cfg.MaxY) && cfg.MinY < cfg.MaxY)
	return &MovementValidator{
		cfg:           cfg,
		burstDuration: burst,
		checkVertical: checkVertical,
		entities:      make(map[netplay.EntityID]*entityMoveState),
	}
}

func (v *MovementValidator) now() time.Time {
	if v != nil && v.cfg.Now != nil {
		return v.cfg.Now()
	}
	return time.Now()
}

// SetPosition resets an entity's authoritative baseline position (for example
// after spawning or a server-initiated teleport) so the next client update is
// validated relative to pos.
func (v *MovementValidator) SetPosition(entity netplay.EntityID, pos Vec3, at time.Time) {
	if v == nil || !pos.IsFinite() {
		return
	}
	v.mu.Lock()
	v.entities[entity] = &entityMoveState{
		pos:      pos,
		lastTime: at,
		budget:   v.initialBudget(),
	}
	v.mu.Unlock()
}

// Forget removes an entity's tracked movement state (for example on despawn).
func (v *MovementValidator) Forget(entity netplay.EntityID) {
	if v == nil {
		return
	}
	v.mu.Lock()
	delete(v.entities, entity)
	v.mu.Unlock()
}

func (v *MovementValidator) initialBudget() float64 {
	if v.cfg.MaxSpeed <= 0 {
		return 0
	}
	return v.cfg.MaxSpeed*v.burstDuration.Seconds() + max(0, v.cfg.SpeedTolerance)
}

// Check validates a movement update for entity from peer at the validator's
// current clock time.
func (v *MovementValidator) Check(peer netplay.PeerID, entity netplay.EntityID, pos, vel Vec3) MovementResult {
	return v.Validate(peer, entity, pos, vel, v.now())
}

// Validate validates a movement update for entity from peer at timestamp now.
// On rejection, the entity's last authoritative position is preserved, returned
// in MovementResult.Corrected, and reported to MovementConfig.OnRubberband.
func (v *MovementValidator) Validate(peer netplay.PeerID, entity netplay.EntityID, pos, vel Vec3, now time.Time) MovementResult {
	if v == nil {
		return MovementResult{Allowed: true, Corrected: pos}
	}

	var (
		res        MovementResult
		correction MovementCorrection
		notify     bool
		hook       = v.cfg.OnRubberband
	)

	v.mu.Lock()
	st := v.entities[entity]
	var prevPos Vec3
	if st != nil {
		prevPos = st.pos
	}

	reject := func(kind MovementViolation, dist, maxAllowed float64) MovementResult {
		res = MovementResult{
			Allowed:    false,
			Violation:  kind,
			Corrected:  prevPos,
			Distance:   dist,
			MaxAllowed: maxAllowed,
		}
		if hook != nil {
			notify = true
			correction = MovementCorrection{
				Peer:       peer,
				Entity:     entity,
				Violation:  kind,
				Claimed:    pos,
				Corrected:  prevPos,
				Distance:   dist,
				MaxAllowed: maxAllowed,
				Time:       now,
			}
		}
		return res
	}

	if !pos.IsFinite() || !vel.IsFinite() {
		res = reject(MovementNonFinite, 0, 0)
		v.mu.Unlock()
		if notify {
			hook(correction)
		}
		return res
	}
	if v.checkVertical && !(pos.Y >= v.cfg.MinY && pos.Y <= v.cfg.MaxY) {
		res = reject(MovementOutOfBounds, 0, 0)
		v.mu.Unlock()
		if notify {
			hook(correction)
		}
		return res
	}
	if v.cfg.MaxVelocity > 0 {
		vLen := vel.Len()
		if !isFinite64(vLen) || vLen > v.cfg.MaxVelocity {
			res = reject(MovementVelocity, vLen, v.cfg.MaxVelocity)
			v.mu.Unlock()
			if notify {
				hook(correction)
			}
			return res
		}
	}

	if st == nil {
		v.entities[entity] = &entityMoveState{
			pos:      pos,
			lastTime: now,
			budget:   v.initialBudget(),
		}
		v.mu.Unlock()
		return MovementResult{Allowed: true, Corrected: pos}
	}

	dist := pos.Distance(st.pos)
	if !isFinite64(dist) {
		res = reject(MovementNonFinite, dist, 0)
		v.mu.Unlock()
		if notify {
			hook(correction)
		}
		return res
	}
	if v.cfg.MaxTeleportDistance > 0 && dist > v.cfg.MaxTeleportDistance {
		res = reject(MovementTeleport, dist, v.cfg.MaxTeleportDistance)
		v.mu.Unlock()
		if notify {
			hook(correction)
		}
		return res
	}

	elapsed := now.Sub(st.lastTime).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if v.cfg.MaxSpeed > 0 {
		stepAllowance := v.cfg.MaxSpeed * elapsed
		burstDist := v.cfg.MaxSpeed * v.burstDuration.Seconds()
		maxCap := max(stepAllowance, burstDist) + v.cfg.SpeedTolerance
		budget := min(maxCap, st.budget+stepAllowance)
		if !isFinite64(budget) {
			budget = maxCap
		}
		if dist > budget {
			res = reject(MovementSpeed, dist, budget)
			v.mu.Unlock()
			if notify {
				hook(correction)
			}
			return res
		}
		st.budget = budget - dist
	}

	st.pos = pos
	st.lastTime = now
	v.mu.Unlock()
	return MovementResult{Allowed: true, Corrected: pos, Distance: dist}
}

// OwnerUpdateHandler returns a callback compatible with
// netplay.ServerWorld.OnOwnerUpdate. It rejects NaN/Inf fields (including
// Rotation), enforces vertical bounds, velocity limits, teleport caps, and
// speed budgets, and snaps rejected states back to the last valid coordinates
// while returning false so ServerWorld schedules a correction snapshot.
func (v *MovementValidator) OwnerUpdateHandler() func(peer netplay.PeerID, id netplay.EntityID, state *netplay.EntityState) bool {
	return func(peer netplay.PeerID, id netplay.EntityID, state *netplay.EntityState) bool {
		if v == nil || state == nil {
			return true
		}
		now := v.now()
		if !isFinite32(state.X) || !isFinite32(state.Y) || !isFinite32(state.VX) || !isFinite32(state.VY) || !isFinite32(state.Rotation) {
			res := v.Validate(peer, id, Vec3{X: math.NaN(), Y: math.NaN()}, Vec3{}, now)
			state.X = float32(res.Corrected.X)
			state.Y = float32(res.Corrected.Y)
			return false
		}
		pos := Vec3{X: float64(state.X), Y: float64(state.Y)}
		vel := Vec3{X: float64(state.VX), Y: float64(state.VY)}
		res := v.Validate(peer, id, pos, vel, now)
		if !res.Allowed {
			state.X = float32(res.Corrected.X)
			state.Y = float32(res.Corrected.Y)
			return false
		}
		return true
	}
}
