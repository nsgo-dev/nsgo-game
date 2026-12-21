package netplay

import (
	"math"
	"slices"
)

const (
	// DefaultMaxPendingInputs is the default bounded ring-buffer capacity for
	// unacknowledged client-side prediction inputs per entity.
	DefaultMaxPendingInputs = 128

	defaultSnapEpsilon      float32 = 1e-4
	defaultConvergenceTicks float64 = 3.0
)

// ReconciliationConfig configures client-side prediction input buffering and
// visual error smoothing when reconciling against authoritative server snapshots.
//
// Exact simulation state (ClientWorld.PredictedState) always equals the
// authoritative snapshot plus replayed unacknowledged inputs. When
// SmoothingRate > 0, reconciliation deltas within MaxSmoothDistance are stored
// as visual correction offsets that decay exponentially during
// StepPredictionSmoothing(dt), so PredictedRenderState converges smoothly
// without altering simulation determinism.
type ReconciliationConfig struct {
	// SmoothingRate is the exponential decay rate in 1/seconds (k in
	// offset *= exp(-k * dt)). Zero disables smoothing (hard snap, default).
	SmoothingRate float32
	// MaxSmoothDistance is the maximum Euclidean position error smoothed visually.
	// Errors strictly greater than MaxSmoothDistance snap immediately (for
	// example, on teleports or respawns). Zero means no upper snap cap when
	// SmoothingRate > 0.
	MaxSmoothDistance float32
	// SnapEpsilon snaps remaining visual offsets to exact zero once their
	// magnitude drops at or below this threshold (default 1e-4 when <= 0).
	SnapEpsilon float32
	// MaxPendingInputs caps the number of buffered unacknowledged inputs per
	// entity (default DefaultMaxPendingInputs when <= 0). When full, the oldest
	// unacknowledged entry is evicted.
	MaxPendingInputs int
}

// SnapshotInterpolationMode selects the position interpolation curve used by
// ClientWorld.Interpolate.
type SnapshotInterpolationMode uint8

const (
	// SnapshotInterpolateLinear linearly blends position and velocity between
	// bracketing snapshots (the default).
	SnapshotInterpolateLinear SnapshotInterpolationMode = iota
	// SnapshotInterpolateHermite uses velocity-aware cubic Hermite splines over
	// position and velocity between bracketing snapshots.
	SnapshotInterpolateHermite
)

// InterpolationConfig configures snapshot interpolation, bounded dead-reckoning
// extrapolation during brief packet loss, and post-extrapolation convergence.
type InterpolationConfig struct {
	// Mode selects linear (default) or cubic Hermite interpolation for
	// ClientWorld.Interpolate. InterpolateHermite always uses cubic Hermite.
	Mode SnapshotInterpolationMode
	// MaxExtrapolationTicks caps how many ticks beyond the latest authoritative
	// snapshot Interpolate and InterpolateHermite dead-reckon moving entities.
	// Zero (the default) disables extrapolation and clamps at the latest
	// snapshot.
	MaxExtrapolationTicks float64
	// ExtrapolationVelocityDamping optionally damps extrapolated velocity over
	// time via exp(-damping * dtSec) to reduce overshoot during longer gaps.
	// Zero uses constant-velocity dead-reckoning.
	ExtrapolationVelocityDamping float64
	// ConvergenceTicks controls how many render ticks it takes to smoothly blend
	// an entity from its extrapolated pose back to the authoritative trajectory
	// once snapshots resume. Zero uses min(3, MaxExtrapolationTicks) when
	// MaxExtrapolationTicks > 0; negative values disable convergence blending.
	ConvergenceTicks float64
}

func sanitizeReconciliationConfig(cfg ReconciliationConfig) ReconciliationConfig {
	if !isFinite32(cfg.SmoothingRate) || cfg.SmoothingRate < 0 {
		cfg.SmoothingRate = 0
	}
	if !isFinite32(cfg.MaxSmoothDistance) || cfg.MaxSmoothDistance < 0 {
		cfg.MaxSmoothDistance = 0
	}
	if !isFinite32(cfg.SnapEpsilon) || cfg.SnapEpsilon < 0 {
		cfg.SnapEpsilon = 0
	}
	if cfg.MaxPendingInputs < 0 {
		cfg.MaxPendingInputs = 0
	}
	return cfg
}

func sanitizeInterpolationConfig(cfg InterpolationConfig) InterpolationConfig {
	if cfg.Mode != SnapshotInterpolateHermite {
		cfg.Mode = SnapshotInterpolateLinear
	}
	if !isFinite64(cfg.MaxExtrapolationTicks) || cfg.MaxExtrapolationTicks <= 0 {
		cfg.MaxExtrapolationTicks = 0
	}
	if !isFinite64(cfg.ExtrapolationVelocityDamping) || cfg.ExtrapolationVelocityDamping <= 0 {
		cfg.ExtrapolationVelocityDamping = 0
	}
	if !isFinite64(cfg.ConvergenceTicks) {
		cfg.ConvergenceTicks = 0
	}
	return cfg
}

func effectiveMaxPending(n int) int {
	if n <= 0 {
		return DefaultMaxPendingInputs
	}
	return n
}

func effectiveSnapEpsilon(eps float32) float32 {
	if !isFinite32(eps) || eps <= 0 {
		return defaultSnapEpsilon
	}
	return eps
}

func effectiveConvergenceTicks(cfg InterpolationConfig) float64 {
	if cfg.MaxExtrapolationTicks <= 0 || cfg.ConvergenceTicks < 0 {
		return 0
	}
	if cfg.ConvergenceTicks > 0 {
		return cfg.ConvergenceTicks
	}
	return min(defaultConvergenceTicks, cfg.MaxExtrapolationTicks)
}

func isFinite32(v float32) bool {
	return (math.Float32bits(v) & 0x7f800000) != 0x7f800000
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func shortestAngleDiff32(from, to float32) float32 {
	if !isFinite32(from) || !isFinite32(to) {
		return 0
	}
	diff := math.Remainder(float64(to-from), 2*math.Pi)
	if !isFinite64(diff) {
		return 0
	}
	return float32(diff)
}

// SetReconciliationConfig configures visual reconciliation smoothing and
// prediction buffer bounds on ClientWorld. Invalid negative or non-finite
// parameters are sanitized to 0.
func (c *ClientWorld) SetReconciliationConfig(cfg ReconciliationConfig) {
	if c == nil {
		return
	}
	c.reconcileCfg = sanitizeReconciliationConfig(cfg)
	if c.reconcileCfg.SmoothingRate <= 0 {
		for _, tr := range c.predicted {
			tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
		}
	}
}

// ReconciliationConfig returns the current reconciliation smoothing and buffer
// configuration.
func (c *ClientWorld) ReconciliationConfig() ReconciliationConfig {
	if c == nil {
		return ReconciliationConfig{}
	}
	return c.reconcileCfg
}

// SetInterpolationConfig configures snapshot interpolation mode, bounded
// extrapolation, and post-extrapolation convergence on ClientWorld.
func (c *ClientWorld) SetInterpolationConfig(cfg InterpolationConfig) {
	if c == nil {
		return
	}
	c.interpCfg = sanitizeInterpolationConfig(cfg)
	if c.interpCfg.MaxExtrapolationTicks <= 0 {
		c.extrapState = nil
	}
}

// InterpolationConfig returns the current snapshot interpolation and
// extrapolation configuration.
func (c *ClientWorld) InterpolationConfig() InterpolationConfig {
	if c == nil {
		return InterpolationConfig{}
	}
	return c.interpCfg
}

// LastProcessedInputSeq returns the highest input command sequence number echoed
// by the server in the current epoch, or (0, false) before the server echoes a
// non-zero input sequence.
func (c *ClientWorld) LastProcessedInputSeq() (uint32, bool) {
	if c == nil || !c.hasProcessedInputSeq {
		return 0, false
	}
	return c.lastProcessedInputSeq, true
}

// TickRate returns the effective server simulation tick rate in Hz used by
// ServerTick, RenderTick, InterpolateHermite, and bounded extrapolation (the
// rate set via SetTickRate, the arrival-estimated rate, or 60 Hz before enough
// snapshots arrive).
func (c *ClientWorld) TickRate() float64 {
	if c == nil {
		return defaultClientTickRate
	}
	return c.effectiveTickRate(0)
}

func (c *ClientWorld) ensurePredictedTracker(localEntity EntityID) *predictedTracker {
	if c.predicted == nil {
		c.predicted = make(map[EntityID]*predictedTracker)
	}
	tr := c.predicted[localEntity]
	if tr != nil {
		return tr
	}
	var base EntityState
	if auth, ok := c.Entity(localEntity); ok {
		base = auth
	} else {
		base = EntityState{ID: localEntity}
	}
	tr = &predictedTracker{
		state:          base,
		lastTargetTick: c.latestTick,
	}
	c.predicted[localEntity] = tr
	return tr
}

func (c *ClientWorld) appendPendingPrediction(tr *predictedTracker, p pendingPrediction) {
	limit := effectiveMaxPending(c.reconcileCfg.MaxPendingInputs)
	if len(tr.pending) >= limit {
		drop := len(tr.pending) - limit + 1
		copy(tr.pending, tr.pending[drop:])
		clear(tr.pending[len(tr.pending)-drop:])
		tr.pending = tr.pending[:len(tr.pending)-drop]
	}
	tr.pending = append(tr.pending, p)
}

// PredictInput applies a sequenced local input command to localEntity and
// stores it in the bounded prediction ring buffer for reconciliation against
// the server's echoed LastProcessedInputSeq.
//
// If seq is 0, ClientWorld assigns the next monotonic non-zero sequence number
// (wrapping past 0xFFFFFFFF to 1) and returns it. Supplying an explicit
// non-zero seq lets callers attach the same sequence number sent on the wire;
// duplicate, out-of-order, or already-acknowledged explicit sequences are
// rejected and return 0 without mutating state.
// Buffered inputs with seq <= LastProcessedInputSeq (in RFC 1982 serial-number
// order) are pruned on reconciliation; remaining unacknowledged inputs are
// replayed on top of the authoritative snapshot. Returns 0 when apply is nil.
func (c *ClientWorld) PredictInput(localEntity EntityID, seq uint32, input any, apply func(*EntityState, any)) uint32 {
	if c == nil || apply == nil {
		return 0
	}
	if seq == 0 {
		if c.hasProcessedInputSeq && (c.nextInputSeq == 0 || !tickAfter(c.nextInputSeq, c.lastProcessedInputSeq)) {
			c.nextInputSeq = c.lastProcessedInputSeq
		}
		c.nextInputSeq++
		if c.nextInputSeq == 0 {
			c.nextInputSeq = 1
		}
		seq = c.nextInputSeq
	} else {
		if c.hasProcessedInputSeq && !tickAfter(seq, c.lastProcessedInputSeq) {
			return 0
		}
		if tr := c.predicted[localEntity]; tr != nil {
			for i := len(tr.pending) - 1; i >= 0; i-- {
				if tr.pending[i].bySeq {
					if !tickAfter(seq, tr.pending[i].seq) {
						return 0
					}
					break
				}
			}
		}
		if c.nextInputSeq == 0 || tickAfter(seq, c.nextInputSeq) {
			c.nextInputSeq = seq
		}
	}

	tr := c.ensurePredictedTracker(localEntity)
	c.appendPendingPrediction(tr, pendingPrediction{
		bySeq: true,
		seq:   seq,
		input: input,
		apply: apply,
	})
	apply(&tr.state, input)
	return seq
}

// ClearPrediction stops local client-side prediction for id and discards its
// buffered inputs and visual correction offsets.
func (c *ClientWorld) ClearPrediction(id EntityID) {
	if c == nil {
		return
	}
	delete(c.predicted, id)
}

// PredictedRenderState returns the visually smoothed render state for a
// predicted entity (exact simulation state plus any decaying reconciliation
// visual offset), falling back to the latest authoritative state when id is not
// predicted.
func (c *ClientWorld) PredictedRenderState(id EntityID) (EntityState, bool) {
	if c == nil {
		return EntityState{}, false
	}
	if tr, ok := c.predicted[id]; ok {
		st := tr.state.Clone()
		st.X += tr.visualErrX
		st.Y += tr.visualErrY
		st.Rotation += tr.visualErrRot
		return st, true
	}
	return c.Entity(id)
}

// PredictionErrorOffset returns the current decaying visual reconciliation
// offset (dx, dy, dRot) applied on top of PredictedState(id) to form
// PredictedRenderState(id).
func (c *ClientWorld) PredictionErrorOffset(id EntityID) (dx, dy, dRot float32) {
	if c == nil {
		return 0, 0, 0
	}
	if tr, ok := c.predicted[id]; ok {
		return tr.visualErrX, tr.visualErrY, tr.visualErrRot
	}
	return 0, 0, 0
}

// StepPredictionSmoothing exponentially decays visual reconciliation offsets
// over dt seconds using ReconciliationConfig.SmoothingRate. Non-positive or
// non-finite dt values are ignored safely.
func (c *ClientWorld) StepPredictionSmoothing(dt float32) {
	if c == nil || !isFinite32(dt) || dt <= 0 || len(c.predicted) == 0 {
		return
	}
	rate := c.reconcileCfg.SmoothingRate
	if rate <= 0 {
		for _, tr := range c.predicted {
			tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
		}
		return
	}
	factor64 := math.Exp(-float64(rate) * float64(dt))
	if !isFinite64(factor64) || factor64 < 0 {
		factor64 = 0
	}
	factor := float32(factor64)
	eps := effectiveSnapEpsilon(c.reconcileCfg.SnapEpsilon)
	for _, tr := range c.predicted {
		tr.visualErrX *= factor
		tr.visualErrY *= factor
		tr.visualErrRot *= factor
		if !isFinite32(tr.visualErrX) || !isFinite32(tr.visualErrY) || float32(math.Hypot(float64(tr.visualErrX), float64(tr.visualErrY))) <= eps {
			tr.visualErrX, tr.visualErrY = 0, 0
		}
		if !isFinite32(tr.visualErrRot) || float32(math.Abs(float64(tr.visualErrRot))) <= eps {
			tr.visualErrRot = 0
		}
	}
}

func (c *ClientWorld) reconcile(authTick, lastInputSeq uint32, hasInputSeq bool, prev, entities map[EntityID]EntityState) {
	if len(c.predicted) == 0 {
		return
	}
	ids := make([]EntityID, 0, len(c.predicted))
	for id := range c.predicted {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var localID PeerID
	if c.transport != nil {
		localID = c.transport.LocalID()
	}

	rate := c.reconcileCfg.SmoothingRate
	maxSmooth := c.reconcileCfg.MaxSmoothDistance
	eps := effectiveSnapEpsilon(c.reconcileCfg.SnapEpsilon)

	for _, id := range ids {
		tr := c.predicted[id]
		auth, exists := entities[id]
		if !exists {
			delete(c.predicted, id)
			continue
		}
		lostOwnership := auth.Owner != 0 && auth.Owner != localID
		if !lostOwnership && prev != nil {
			if old, existed := prev[id]; existed && old.Owner != auth.Owner && localID != 0 && old.Owner == localID {
				lostOwnership = true
			}
		}
		if lostOwnership {
			delete(c.predicted, id)
			continue
		}
		prevPosX, prevPosY, prevRot := tr.state.X, tr.state.Y, tr.state.Rotation
		prevRenderX := prevPosX + tr.visualErrX
		prevRenderY := prevPosY + tr.visualErrY
		prevRenderRot := prevRot + tr.visualErrRot

		// Discard inputs covered by the server snapshot: sequence-based inputs
		// prune strictly against echoed LastProcessedInputSeq; legacy tick-based
		// inputs prune against authTick.
		kept := tr.pending[:0]
		for _, p := range tr.pending {
			if p.bySeq {
				if !hasInputSeq || tickAfter(p.seq, lastInputSeq) {
					kept = append(kept, p)
				}
			} else if tickAfter(p.targetTick, authTick) {
				kept = append(kept, p)
			}
		}
		clear(tr.pending[len(kept):])
		tr.pending = kept

		// Re-simulate remaining unacknowledged inputs from the authoritative baseline.
		reconciled := auth.Clone()
		for _, p := range tr.pending {
			p.apply(&reconciled, p.input)
		}
		dx := reconciled.X - prevPosX
		dy := reconciled.Y - prevPosY
		simErr := float32(math.Hypot(float64(dx), float64(dy)))
		if !isFinite32(simErr) {
			simErr = 0
		}
		c.lastReconcileError = simErr

		if rate > 0 {
			errX := prevRenderX - reconciled.X
			errY := prevRenderY - reconciled.Y
			errRot := shortestAngleDiff32(reconciled.Rotation, prevRenderRot)
			if !isFinite32(errX) || !isFinite32(errY) || !isFinite32(errRot) {
				tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
			} else {
				dist := float32(math.Hypot(float64(errX), float64(errY)))
				if !isFinite32(dist) || (maxSmooth > 0 && dist > maxSmooth) {
					tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
				} else if dist <= eps && float32(math.Abs(float64(errRot))) <= eps {
					tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
				} else {
					tr.visualErrX = errX
					tr.visualErrY = errY
					tr.visualErrRot = errRot
				}
			}
		} else {
			tr.visualErrX, tr.visualErrY, tr.visualErrRot = 0, 0, 0
		}

		tr.state = reconciled
		c.reconciliations++
	}
}

func (c *ClientWorld) interpolate(renderTick float64, hermite bool) []EntityState {
	n := len(c.snapshots)
	if n == 0 {
		return nil
	}
	last := c.snapshots[n-1]
	// Place renderTick on the extended timeline: its distance from the latest tick, folded into [-2^31, 2^31].
	delta := math.Remainder(renderTick-float64(last.tick), 1<<32)
	if !isFinite64(delta) {
		return snapshotToSortedSlice(last.entities)
	}
	at := float64(last.ext) + delta
	if at <= float64(c.snapshots[0].ext) {
		return snapshotToSortedSlice(c.snapshots[0].entities)
	}
	if at > float64(last.ext) {
		if c.interpCfg.MaxExtrapolationTicks > 0 {
			return c.extrapolateFrom(last, at)
		}
		return snapshotToSortedSlice(last.entities)
	}
	if at == float64(last.ext) {
		out := snapshotToSortedSlice(last.entities)
		c.applyExtrapolationConvergence(out, at)
		return out
	}

	// Find bracketing snapshots s0 <= at <= s1.
	idx := 0
	for idx+1 < n && float64(c.snapshots[idx+1].ext) < at {
		idx++
	}
	s0 := c.snapshots[idx]
	s1 := c.snapshots[idx+1]
	if s0.ext == s1.ext {
		out := snapshotToSortedSlice(s1.entities)
		c.applyExtrapolationConvergence(out, at)
		return out
	}

	alpha := float32((at - float64(s0.ext)) / float64(s1.ext-s0.ext))
	dtSec := float64(s1.ext-s0.ext) / c.effectiveTickRate(0)

	ids := make([]EntityID, 0, len(s1.entities))
	for id := range s1.entities {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	out := make([]EntityState, 0, len(ids))
	for _, id := range ids {
		e1 := s1.entities[id]
		e0, existed := s0.entities[id]
		if !existed {
			out = append(out, e1.Clone())
			continue
		}
		interp := e1.Clone()
		if alpha < 0.5 {
			interp.Owner = e0.Owner
			interp.Kind = e0.Kind
			interp.Flags = e0.Flags
			if len(e0.Props) > 0 {
				cp := make([]byte, len(e0.Props))
				copy(cp, e0.Props)
				interp.Props = cp
			} else {
				interp.Props = nil
			}
		}
		if hermite {
			interp.X = hermite32(e0.X, e0.VX, e1.X, e1.VX, dtSec, alpha)
			interp.Y = hermite32(e0.Y, e0.VY, e1.Y, e1.VY, dtSec, alpha)
			interp.VX = hermiteDeriv32(e0.X, e0.VX, e1.X, e1.VX, dtSec, alpha)
			interp.VY = hermiteDeriv32(e0.Y, e0.VY, e1.Y, e1.VY, dtSec, alpha)
		} else {
			interp.X = lerp32(e0.X, e1.X, alpha)
			interp.Y = lerp32(e0.Y, e1.Y, alpha)
			interp.VX = lerp32(e0.VX, e1.VX, alpha)
			interp.VY = lerp32(e0.VY, e1.VY, alpha)
		}
		interp.Rotation = lerpAngle32(e0.Rotation, e1.Rotation, alpha)
		out = append(out, interp)
	}
	c.applyExtrapolationConvergence(out, at)
	return out
}

func (c *ClientWorld) extrapolateFrom(last worldSnapshot, at float64) []EntityState {
	extrapTicks := min(at-float64(last.ext), c.interpCfg.MaxExtrapolationTicks)
	if !isFinite64(extrapTicks) || extrapTicks < 0 {
		extrapTicks = 0
	}
	rate := c.effectiveTickRate(0)
	dtSec := extrapTicks / rate
	effDT := dtSec
	velScale := float32(1)
	if d := c.interpCfg.ExtrapolationVelocityDamping; d > 0 && dtSec > 0 {
		expm1 := math.Expm1(-d * dtSec)
		if isFinite64(expm1) {
			effDT = -expm1 / d
			velScale = float32(1 + expm1)
		}
	}

	out := snapshotToSortedSlice(last.entities)
	if c.extrapState == nil && len(out) > 0 {
		c.extrapState = make(map[EntityID]*entityExtrapState, len(out))
	}
	for i := range out {
		e := &out[i]
		if isFinite32(e.X) && isFinite32(e.VX) && isFinite64(effDT) {
			nextX := e.X + e.VX*float32(effDT)
			if isFinite32(nextX) {
				e.X = nextX
			}
		}
		if isFinite32(e.Y) && isFinite32(e.VY) && isFinite64(effDT) {
			nextY := e.Y + e.VY*float32(effDT)
			if isFinite32(nextY) {
				e.Y = nextY
			}
		}
		if isFinite32(e.VX) {
			e.VX *= velScale
		}
		if isFinite32(e.VY) {
			e.VY *= velScale
		}
		es := c.extrapState[e.ID]
		if es == nil {
			es = &entityExtrapState{}
			c.extrapState[e.ID] = es
		}
		es.active = true
		es.converging = false
		es.poseX = e.X
		es.poseY = e.Y
		es.poseRot = e.Rotation
	}
	return out
}

func (c *ClientWorld) applyExtrapolationConvergence(out []EntityState, at float64) {
	if len(c.extrapState) == 0 {
		return
	}
	convTicks := effectiveConvergenceTicks(c.interpCfg)
	if convTicks <= 0 {
		clear(c.extrapState)
		return
	}
	for i := range out {
		e := &out[i]
		es, ok := c.extrapState[e.ID]
		if !ok {
			continue
		}
		if es.active {
			es.active = false
			es.converging = true
			es.startAt = at
			es.errX = es.poseX - e.X
			es.errY = es.poseY - e.Y
			es.errRot = shortestAngleDiff32(e.Rotation, es.poseRot)
			if !isFinite32(es.errX) || !isFinite32(es.errY) || !isFinite32(es.errRot) {
				delete(c.extrapState, e.ID)
				continue
			}
		}
		if !es.converging {
			delete(c.extrapState, e.ID)
			continue
		}
		elapsed := at - es.startAt
		if elapsed < 0 {
			elapsed = 0
		}
		if elapsed >= convTicks {
			delete(c.extrapState, e.ID)
			continue
		}
		u := elapsed / convTicks
		// C1 smoothstep weight decreasing from 1 at u=0 to 0 at u=1.
		w := float32(1 - (3*u*u - 2*u*u*u))
		e.X += es.errX * w
		e.Y += es.errY * w
		e.Rotation += es.errRot * w
		es.poseX = e.X
		es.poseY = e.Y
		es.poseRot = e.Rotation
	}
}

// hermite32 evaluates the cubic Hermite spline from (p0, v0) to (p1, v1) over
// interval dtSec at normalized parameter t in [0, 1]. Non-finite inputs or
// non-positive dtSec fall back cleanly to linear interpolation.
func hermite32(p0, v0, p1, v1 float32, dtSec float64, t float32) float32 {
	if !isFinite32(p0) || !isFinite32(p1) {
		if isFinite32(p1) {
			return p1
		}
		if isFinite32(p0) {
			return p0
		}
		return 0
	}
	if !isFinite32(v0) || !isFinite32(v1) || !isFinite64(dtSec) || dtSec <= 0 || !isFinite32(t) {
		return lerp32(p0, p1, clampAlpha32(t))
	}
	u := clampAlpha64(float64(t))
	u2 := u * u
	u3 := u2 * u
	h00 := 2*u3 - 3*u2 + 1
	h10 := u3 - 2*u2 + u
	h01 := -2*u3 + 3*u2
	h11 := u3 - u2
	res := h00*float64(p0) + h10*dtSec*float64(v0) + h01*float64(p1) + h11*dtSec*float64(v1)
	if !isFinite64(res) {
		return lerp32(p0, p1, float32(u))
	}
	return float32(res)
}

// hermiteDeriv32 evaluates the time derivative dp/dt of the cubic Hermite
// spline from (p0, v0) to (p1, v1) over dtSec at t in [0, 1].
func hermiteDeriv32(p0, v0, p1, v1 float32, dtSec float64, t float32) float32 {
	if !isFinite32(v0) || !isFinite32(v1) {
		if isFinite32(v1) {
			return v1
		}
		if isFinite32(v0) {
			return v0
		}
		return 0
	}
	if !isFinite32(p0) || !isFinite32(p1) || !isFinite64(dtSec) || dtSec <= 0 || !isFinite32(t) {
		return lerp32(v0, v1, clampAlpha32(t))
	}
	u := clampAlpha64(float64(t))
	u2 := u * u
	dh00 := (6*u2 - 6*u) / dtSec
	dh10 := 3*u2 - 4*u + 1
	dh01 := (-6*u2 + 6*u) / dtSec
	dh11 := 3*u2 - 2*u
	res := dh00*float64(p0) + dh10*float64(v0) + dh01*float64(p1) + dh11*float64(v1)
	if !isFinite64(res) {
		return lerp32(v0, v1, float32(u))
	}
	return float32(res)
}

func clampAlpha32(t float32) float32 {
	if !isFinite32(t) || t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t
}

func clampAlpha64(t float64) float64 {
	if !isFinite64(t) || t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t
}
