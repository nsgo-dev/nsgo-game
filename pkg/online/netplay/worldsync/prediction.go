package worldsync

import (
	"fmt"
	"math"
	"reflect"
	"unsafe"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// ReconciliationConfig configures visual reconciliation smoothing and prediction
// buffer limits on WorldMirror.
type ReconciliationConfig = netplay.ReconciliationConfig

// InterpolationConfig configures snapshot interpolation, bounded dead-reckoning
// extrapolation, and post-extrapolation convergence on WorldMirror.
type InterpolationConfig = netplay.InterpolationConfig

const (
	defaultSnapEpsilon      float32 = 1e-4
	defaultConvergenceTicks float64 = 3.0
)

// SmoothOps defines component-space error, decay, and visual application rules
// for separating exact ECS simulation state from smoothed render state during
// client-side prediction reconciliation.
type SmoothOps[T any] struct {
	// Error computes the visual offset (prevRender - reconciledSim) and its
	// scalar Euclidean distance used against MaxSmoothDistance and SnapEpsilon.
	Error func(prevRender, reconciledSim T) (offset T, distance float32)
	// Decay scales offset by factor in [0, 1] (computed from exp(-rate * dt))
	// and returns the decayed offset and its remaining scalar magnitude.
	Decay func(offset T, factor float32) (decayed T, distance float32)
	// Apply combines exact simulation state sim with offset to produce the
	// smoothed render state.
	Apply func(sim, offset T) T
}

func (o SmoothOps[T]) valid() bool {
	return o.Error != nil && o.Decay != nil && o.Apply != nil
}

type smoothOptions[T any] struct {
	ops    SmoothOps[T]
	hasOps bool
}

// SmoothOption configures visual prediction smoothing registered via SmoothPredicted[T].
type SmoothOption[T any] func(*smoothOptions[T])

// WithSmoothOps supplies custom visual smoothing operations for component T
// (for example, 3D transforms with quaternion rotation or mixed fields).
func WithSmoothOps[T any](ops SmoothOps[T]) SmoothOption[T] {
	return func(o *smoothOptions[T]) {
		o.ops = ops
		o.hasOps = true
	}
}

type smoothComponentSpec struct {
	goType   reflect.Type
	idx      int
	newTrack func() smoothTrack
}

type smoothTrack interface {
	capturePre(w *entities.World, e entities.Entity)
	reconcile(w *entities.World, e entities.Entity, rate, maxSmooth, eps float32) (simErr float32)
	stepDecay(factor, eps float32)
	clearOffset()
}

type typedSmoothTrack[T any] struct {
	ops        SmoothOps[T]
	hasPre     bool
	prevSim    T
	prevRender T
	hasOffset  bool
	offset     T
}

func (tr *typedSmoothTrack[T]) capturePre(w *entities.World, e entities.Entity) {
	v, ok := entities.Get[T](w, e)
	if !ok {
		tr.hasPre = false
		return
	}
	tr.hasPre = true
	tr.prevSim = *v
	if tr.hasOffset {
		tr.prevRender = tr.ops.Apply(*v, tr.offset)
	} else {
		tr.prevRender = *v
	}
}

func (tr *typedSmoothTrack[T]) reconcile(w *entities.World, e entities.Entity, rate, maxSmooth, eps float32) float32 {
	v, ok := entities.Get[T](w, e)
	if !ok || !tr.hasPre {
		tr.clearOffset()
		tr.hasPre = false
		return 0
	}
	reconciled := *v
	_, simDist := tr.ops.Error(tr.prevSim, reconciled)
	if !isFiniteFloat32(simDist) || simDist < 0 {
		simDist = 0
	}
	if rate > 0 {
		off, renderDist := tr.ops.Error(tr.prevRender, reconciled)
		if !isFiniteFloat32(renderDist) || renderDist < 0 || (maxSmooth > 0 && renderDist > maxSmooth) || renderDist <= eps {
			tr.clearOffset()
		} else {
			tr.offset = off
			tr.hasOffset = true
		}
	} else {
		tr.clearOffset()
	}
	tr.hasPre = false
	return simDist
}

func (tr *typedSmoothTrack[T]) stepDecay(factor, eps float32) {
	if !tr.hasOffset {
		return
	}
	decayed, dist := tr.ops.Decay(tr.offset, factor)
	if !isFiniteFloat32(dist) || dist <= eps {
		tr.hasOffset = false
		var zero T
		tr.offset = zero
		return
	}
	tr.offset = decayed
}

func (tr *typedSmoothTrack[T]) clearOffset() {
	tr.hasOffset = false
	var zero T
	tr.offset = zero
}

func (tr *typedSmoothTrack[T]) renderValue(sim T) T {
	if !tr.hasOffset {
		return sim
	}
	return tr.ops.Apply(sim, tr.offset)
}

type pendingECSInput struct {
	seq   uint32
	apply func(w *entities.World, e entities.Entity)
}

type entityPrediction struct {
	pending []pendingECSInput
	tracks  []smoothTrack
}

func (p *entityPrediction) syncTracks(specs []*smoothComponentSpec) {
	for len(p.tracks) < len(specs) {
		p.tracks = append(p.tracks, specs[len(p.tracks)].newTrack())
	}
}

func (p *entityPrediction) capturePreReconcile(w *entities.World, e entities.Entity) {
	for _, tr := range p.tracks {
		tr.capturePre(w, e)
	}
}

func (p *entityPrediction) clearOffsets() {
	for _, tr := range p.tracks {
		tr.clearOffset()
	}
}

// SmoothPredicted registers ECS component T on mirror for visual reconciliation
// smoothing during server-authoritative client-side prediction.
//
// Exact simulation state in mirror's entities.World is never modified by
// smoothing; callers read the visually smoothed component via
// PredictedRenderState[T](mirror, netID) after calling
// mirror.StepPredictionSmoothing(dt).
//
// Without WithSmoothOps, SmoothPredicted automatically builds reflection-free
// Euclidean smoothing over float32/float64 scalars and structs with exported
// float32/float64 fields (supporting both 2D and 3D position/transform types).
func SmoothPredicted[T any](mirror *WorldMirror, opts ...SmoothOption[T]) error {
	if mirror == nil {
		return fmt.Errorf("%w: nil WorldMirror", ErrInvalidConfig)
	}
	var cfg smoothOptions[T]
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	var ops SmoothOps[T]
	if cfg.hasOps {
		if !cfg.ops.valid() {
			return fmt.Errorf("%w: SmoothOps requires non-nil Error, Decay, and Apply", ErrInvalidConfig)
		}
		ops = cfg.ops
	} else {
		var ok bool
		ops, ok = buildDefaultSmoothOps[T]()
		if !ok {
			return fmt.Errorf("%w: component %s has no exported float fields; supply WithSmoothOps", ErrInvalidConfig, reflect.TypeFor[T]())
		}
	}

	t := reflect.TypeFor[T]()
	if mirror.smoothByType == nil {
		mirror.smoothByType = make(map[reflect.Type]*smoothComponentSpec)
	}
	if _, dup := mirror.smoothByType[t]; dup {
		return fmt.Errorf("%w: smooth predicted component %s", ErrDuplicateComponent, t)
	}
	spec := &smoothComponentSpec{
		goType: t,
		idx:    len(mirror.smoothSpecs),
		newTrack: func() smoothTrack {
			return &typedSmoothTrack[T]{ops: ops}
		},
	}
	mirror.smoothSpecs = append(mirror.smoothSpecs, spec)
	mirror.smoothByType[t] = spec
	for _, rec := range mirror.byNet {
		if rec.prediction != nil {
			rec.prediction.syncTracks(mirror.smoothSpecs)
		}
	}
	return nil
}

// PredictInput applies a sequenced local input command to the mirrored ECS
// entity mapped to netID and buffers it in a bounded prediction ring buffer for
// reconciliation against the server's echoed LastProcessedInputSeq.
//
// If seq is 0, WorldMirror assigns the next monotonic non-zero sequence number
// (wrapping past 0xFFFFFFFF to 1) and returns it. Supplying an explicit
// non-zero seq lets the caller reuse the exact sequence sent to the server;
// duplicate, out-of-order, or already-acknowledged explicit sequences are
// rejected and return 0 without mutating state.
// Returns 0 without mutating the world if mirror is nil, apply is nil, or netID
// is not currently mirrored and alive.
func PredictInput[I any](mirror *WorldMirror, netID netplay.EntityID, seq uint32, input I, apply func(w *entities.World, e entities.Entity, input I)) uint32 {
	if mirror == nil || apply == nil {
		return 0
	}
	rec, ok := mirror.byNet[netID]
	if !ok || !mirror.world.Alive(rec.entity) {
		return 0
	}
	lastAcked, hasAcked := mirror.client.LastProcessedInputSeq()
	if seq == 0 {
		if hasAcked && (mirror.nextInputSeq == 0 || !serialAfter(mirror.nextInputSeq, lastAcked)) {
			mirror.nextInputSeq = lastAcked
		}
		mirror.nextInputSeq++
		if mirror.nextInputSeq == 0 {
			mirror.nextInputSeq = 1
		}
		seq = mirror.nextInputSeq
	} else {
		if hasAcked && !serialAfter(seq, lastAcked) {
			return 0
		}
		if rec.prediction != nil && len(rec.prediction.pending) > 0 {
			lastPending := rec.prediction.pending[len(rec.prediction.pending)-1].seq
			if !serialAfter(seq, lastPending) {
				return 0
			}
		}
		if mirror.nextInputSeq == 0 || serialAfter(seq, mirror.nextInputSeq) {
			mirror.nextInputSeq = seq
		}
	}

	pred := rec.prediction
	if pred == nil {
		pred = &entityPrediction{}
		pred.syncTracks(mirror.smoothSpecs)
		rec.prediction = pred
	}
	limit := mirror.reconcileCfg.MaxPendingInputs
	if limit <= 0 {
		limit = netplay.DefaultMaxPendingInputs
	}
	if len(pred.pending) >= limit {
		drop := len(pred.pending) - limit + 1
		copy(pred.pending, pred.pending[drop:])
		clear(pred.pending[len(pred.pending)-drop:])
		pred.pending = pred.pending[:len(pred.pending)-drop]
	}
	cmd := input
	pred.pending = append(pred.pending, pendingECSInput{
		seq: seq,
		apply: func(w *entities.World, e entities.Entity) {
			apply(w, e, cmd)
		},
	})
	apply(mirror.world, rec.entity, cmd)
	return seq
}

// PredictedRenderState returns the visually smoothed render value of component T
// for netID (exact simulation component plus any decaying visual reconciliation
// offset registered with SmoothPredicted[T]). If netID is not predicted or T is
// not registered with SmoothPredicted, it returns the current component value
// from mirror's entities.World.
func PredictedRenderState[T any](mirror *WorldMirror, netID netplay.EntityID) (T, bool) {
	var zero T
	if mirror == nil {
		return zero, false
	}
	rec, ok := mirror.byNet[netID]
	if !ok || !mirror.world.Alive(rec.entity) {
		return zero, false
	}
	sim, ok := entities.Get[T](mirror.world, rec.entity)
	if !ok {
		return zero, false
	}
	if rec.prediction != nil && mirror.smoothByType != nil {
		if spec, ok := mirror.smoothByType[reflect.TypeFor[T]()]; ok && spec.idx < len(rec.prediction.tracks) {
			if tr, ok := rec.prediction.tracks[spec.idx].(*typedSmoothTrack[T]); ok {
				return tr.renderValue(*sim), true
			}
		}
	}
	return *sim, true
}

// SetReconciliationConfig configures visual reconciliation smoothing and
// prediction buffer bounds on WorldMirror.
func (m *WorldMirror) SetReconciliationConfig(cfg ReconciliationConfig) {
	if m == nil {
		return
	}
	if !isFiniteFloat32(cfg.SmoothingRate) || cfg.SmoothingRate < 0 {
		cfg.SmoothingRate = 0
	}
	if !isFiniteFloat32(cfg.MaxSmoothDistance) || cfg.MaxSmoothDistance < 0 {
		cfg.MaxSmoothDistance = 0
	}
	if !isFiniteFloat32(cfg.SnapEpsilon) || cfg.SnapEpsilon < 0 {
		cfg.SnapEpsilon = 0
	}
	if cfg.MaxPendingInputs < 0 {
		cfg.MaxPendingInputs = 0
	}
	m.reconcileCfg = cfg
	if m.reconcileCfg.SmoothingRate <= 0 {
		for _, rec := range m.byNet {
			if rec.prediction != nil {
				rec.prediction.clearOffsets()
			}
		}
	}
}

// ReconciliationConfig returns the current reconciliation configuration on WorldMirror.
func (m *WorldMirror) ReconciliationConfig() ReconciliationConfig {
	if m == nil {
		return ReconciliationConfig{}
	}
	return m.reconcileCfg
}

// SetInterpolationConfig configures snapshot interpolation mode, bounded
// extrapolation, and post-extrapolation convergence on WorldMirror.
func (m *WorldMirror) SetInterpolationConfig(cfg InterpolationConfig) {
	if m == nil {
		return
	}
	if cfg.Mode != netplay.SnapshotInterpolateHermite {
		cfg.Mode = netplay.SnapshotInterpolateLinear
	}
	if !isFiniteFloat64(cfg.MaxExtrapolationTicks) || cfg.MaxExtrapolationTicks <= 0 {
		cfg.MaxExtrapolationTicks = 0
	}
	if !isFiniteFloat64(cfg.ExtrapolationVelocityDamping) || cfg.ExtrapolationVelocityDamping <= 0 {
		cfg.ExtrapolationVelocityDamping = 0
	}
	if !isFiniteFloat64(cfg.ConvergenceTicks) {
		cfg.ConvergenceTicks = 0
	}
	m.interpCfg = cfg
	if m.interpCfg.MaxExtrapolationTicks <= 0 {
		for _, rec := range m.byNet {
			rec.extrapActive = false
			rec.convActive = false
			for _, tr := range rec.interpTracks {
				tr.resetConvergence()
			}
		}
	}
}

// InterpolationConfig returns the current snapshot interpolation and
// extrapolation configuration on WorldMirror.
func (m *WorldMirror) InterpolationConfig() InterpolationConfig {
	if m == nil {
		return InterpolationConfig{}
	}
	return m.interpCfg
}

// LastProcessedInputSeq returns the highest input sequence echoed by the server
// on the underlying ClientWorld.
func (m *WorldMirror) LastProcessedInputSeq() (uint32, bool) {
	if m == nil || m.client == nil {
		return 0, false
	}
	return m.client.LastProcessedInputSeq()
}

// PendingPredictions returns the number of buffered unacknowledged ECS input
// commands for netID.
func (m *WorldMirror) PendingPredictions(netID netplay.EntityID) int {
	if m == nil {
		return 0
	}
	if rec, ok := m.byNet[netID]; ok && rec.prediction != nil {
		return len(rec.prediction.pending)
	}
	return 0
}

// Reconciliations returns the total number of ECS prediction reconciliations
// performed by WorldMirror.
func (m *WorldMirror) Reconciliations() int {
	if m == nil {
		return 0
	}
	return m.reconciliations
}

// LastReconcileError returns the maximum scalar error across registered
// SmoothPredicted components from the most recent ECS reconciliation.
func (m *WorldMirror) LastReconcileError() float32 {
	if m == nil {
		return 0
	}
	return m.lastReconcileError
}

// ClearPrediction stops local client-side prediction for netID and discards its buffered inputs and visual smoothing offsets. The next Poll rewrites the server-owned synced components from the authoritative snapshot, replacing locally replayed values; OwnerClient components of an entity this client owns keep their local values, as they do without prediction.
func (m *WorldMirror) ClearPrediction(netID netplay.EntityID) {
	if m == nil {
		return
	}
	if rec, ok := m.byNet[netID]; ok {
		rec.dropPrediction()
	}
}

// dropPrediction ends rec's prediction. While predicted, the world holds server state plus replayed inputs, so the cached bytes no longer describe it; they are dropped so the next applyComponents decodes unchanged server bytes instead of skipping them as sameBytes.
func (rec *mirrorRecord) dropPrediction() {
	if rec.prediction == nil {
		return
	}
	rec.prediction = nil
	for i := range rec.compState {
		rec.compState[i].valid = false
	}
}

// StepPredictionSmoothing exponentially decays visual reconciliation offsets on
// all predicted entities over dt seconds using ReconciliationConfig.SmoothingRate.
// Non-positive or non-finite dt values are ignored safely.
func (m *WorldMirror) StepPredictionSmoothing(dt float32) {
	if m == nil || !isFiniteFloat32(dt) || dt <= 0 {
		return
	}
	rate := m.reconcileCfg.SmoothingRate
	if rate <= 0 {
		for _, rec := range m.byNet {
			if rec.prediction != nil {
				rec.prediction.clearOffsets()
			}
		}
		return
	}
	factor64 := math.Exp(-float64(rate) * float64(dt))
	if !isFiniteFloat64(factor64) || factor64 < 0 {
		factor64 = 0
	}
	factor := float32(factor64)
	eps := m.reconcileCfg.SnapEpsilon
	if !isFiniteFloat32(eps) || eps <= 0 {
		eps = defaultSnapEpsilon
	}
	for _, rec := range m.byNet {
		if rec.prediction == nil {
			continue
		}
		for _, tr := range rec.prediction.tracks {
			tr.stepDecay(factor, eps)
		}
	}
}

func (m *WorldMirror) lostPredictionOwnership(netID netplay.EntityID, prevOwner, curOwner netplay.PeerID, ownerChanged bool) bool {
	ownsNow := m.client.Owns(netID)
	if curOwner != 0 && !ownsNow {
		return true
	}
	if ownerChanged && prevOwner != 0 && !ownsNow {
		return true
	}
	return false
}

func (m *WorldMirror) reconcilePredicted(rec *mirrorRecord) {
	pred := rec.prediction
	if pred == nil {
		return
	}
	lastSeq, hasSeq := m.client.LastProcessedInputSeq()
	kept := pred.pending[:0]
	for _, p := range pred.pending {
		if !hasSeq || serialAfter(p.seq, lastSeq) {
			kept = append(kept, p)
		}
	}
	clear(pred.pending[len(kept):])
	pred.pending = kept

	for _, p := range pred.pending {
		p.apply(m.world, rec.entity)
	}

	rate := m.reconcileCfg.SmoothingRate
	maxSmooth := m.reconcileCfg.MaxSmoothDistance
	eps := m.reconcileCfg.SnapEpsilon
	if !isFiniteFloat32(eps) || eps <= 0 {
		eps = defaultSnapEpsilon
	}
	var maxErr float32
	for _, tr := range pred.tracks {
		if d := tr.reconcile(m.world, rec.entity, rate, maxSmooth, eps); d > maxErr {
			maxErr = d
		}
	}
	m.lastReconcileError = maxErr
	m.reconciliations++
}

func (m *WorldMirror) effectiveConvergenceTicks() float64 {
	if m.interpCfg.MaxExtrapolationTicks <= 0 || m.interpCfg.ConvergenceTicks < 0 {
		return 0
	}
	if m.interpCfg.ConvergenceTicks > 0 {
		return m.interpCfg.ConvergenceTicks
	}
	return min(defaultConvergenceTicks, m.interpCfg.MaxExtrapolationTicks)
}

func (m *WorldMirror) interpolate(renderTick float64, forceHermite bool) {
	if !m.hasTick || len(m.interpSpecs) == 0 || !isFiniteFloat64(renderTick) {
		return
	}
	delta := math.Remainder(renderTick-float64(m.lastTick), 1<<32)
	if !isFiniteFloat64(delta) {
		return
	}
	at := float64(m.lastExt) + delta

	rate := m.client.TickRate()
	if !isFiniteFloat64(rate) || rate <= 0 {
		rate = 60.0
	}
	maxExtrap := m.interpCfg.MaxExtrapolationTicks
	damping := m.interpCfg.ExtrapolationVelocityDamping
	convTicks := m.effectiveConvergenceTicks()

	recs := m.ensureSortedRecs()
	checkOwner := m.hasClientOwnedInterp
	for _, rec := range recs {
		if !m.world.Alive(rec.entity) || len(rec.samples) == 0 || rec.prediction != nil {
			continue
		}
		locallyOwned := checkOwner && m.client.Owns(rec.netID)
		samples := rec.samples
		n := len(samples)

		if at > float64(samples[n-1].ext) && maxExtrap > 0 {
			extrapTicks := min(at-float64(samples[n-1].ext), maxExtrap)
			dtSec := extrapTicks / rate
			rec.extrapActive = true
			rec.convActive = false
			for _, spec := range m.interpSpecs {
				if spec.owner == OwnerClient && locallyOwned {
					continue
				}
				rec.interpTracks[spec.interpIdx].extrapolateApply(m.world, rec.entity, samples, extrapTicks, dtSec, damping)
			}
			continue
		}

		// Standard interpolation (or clamped endpoint).
		switch {
		case n == 1 || at <= float64(samples[0].ext):
			slot := samples[0].slot
			for _, spec := range m.interpSpecs {
				if spec.owner == OwnerClient && locallyOwned {
					continue
				}
				rec.interpTracks[spec.interpIdx].apply(m.world, rec.entity, slot)
			}
		case at >= float64(samples[n-1].ext):
			slot := samples[n-1].slot
			for _, spec := range m.interpSpecs {
				if spec.owner == OwnerClient && locallyOwned {
					continue
				}
				rec.interpTracks[spec.interpIdx].apply(m.world, rec.entity, slot)
			}
		default:
			idx := 0
			for idx+1 < n && float64(samples[idx+1].ext) < at {
				idx++
			}
			s0 := samples[idx]
			s1 := samples[idx+1]
			var alpha float32
			var dtSec float64
			if s1.ext <= s0.ext {
				alpha = 1
			} else {
				alpha = float32(clampAlpha((at - float64(s0.ext)) / float64(s1.ext-s0.ext)))
				dtSec = float64(s1.ext-s0.ext) / rate
			}
			for _, spec := range m.interpSpecs {
				if spec.owner == OwnerClient && locallyOwned {
					continue
				}
				tr := rec.interpTracks[spec.interpIdx]
				if (forceHermite || spec.interpolateMode == InterpolateHermite) && s1.ext > s0.ext && dtSec > 0 {
					tr.hermiteApply(m.world, rec.entity, samples, idx, dtSec, alpha)
				} else {
					tr.blendApply(m.world, rec.entity, s0.slot, s1.slot, alpha)
				}
			}
		}

		// Smoothly converge back from any previous extrapolation gap.
		if rec.extrapActive {
			rec.extrapActive = false
			if convTicks > 0 {
				rec.convActive = true
				rec.convStartAt = at
				for _, spec := range m.interpSpecs {
					if spec.owner == OwnerClient && locallyOwned {
						continue
					}
					rec.interpTracks[spec.interpIdx].beginConvergence()
				}
			} else {
				rec.convActive = false
				for _, tr := range rec.interpTracks {
					tr.resetConvergence()
				}
			}
		}
		if rec.convActive {
			elapsed := at - rec.convStartAt
			if elapsed < 0 {
				elapsed = 0
			}
			if convTicks <= 0 || elapsed >= convTicks {
				rec.convActive = false
				for _, tr := range rec.interpTracks {
					tr.resetConvergence()
				}
			} else {
				u := elapsed / convTicks
				w := float32(1 - (3*u*u - 2*u*u*u))
				for _, spec := range m.interpSpecs {
					if spec.owner == OwnerClient && locallyOwned {
						continue
					}
					rec.interpTracks[spec.interpIdx].applyConvergence(m.world, rec.entity, w)
				}
			}
		}
	}
}

func serialAfter(a, b uint32) bool {
	return int32(a-b) > 0
}

// buildDefaultSmoothOps builds reflection-free Euclidean smoothing ops for
// float32/float64 scalars and structs with exported float32/float64 fields
// (covering 2D and 3D positions/transforms automatically).
func buildDefaultSmoothOps[T any]() (SmoothOps[T], bool) {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Float32 {
		return SmoothOps[T]{
			Error: func(prevRender, reconciledSim T) (T, float32) {
				a := float64(*(*float32)(unsafe.Pointer(&prevRender)))
				b := float64(*(*float32)(unsafe.Pointer(&reconciledSim)))
				d := a - b
				if !isFiniteFloat64(d) {
					var zero T
					return zero, float32(math.NaN())
				}
				var out T
				*(*float32)(unsafe.Pointer(&out)) = float32(d)
				return out, float32(math.Abs(d))
			},
			Decay: func(offset T, factor float32) (T, float32) {
				v := float64(*(*float32)(unsafe.Pointer(&offset))) * float64(factor)
				if !isFiniteFloat64(v) {
					var zero T
					return zero, 0
				}
				var out T
				*(*float32)(unsafe.Pointer(&out)) = float32(v)
				return out, float32(math.Abs(v))
			},
			Apply: func(sim, offset T) T {
				v := float64(*(*float32)(unsafe.Pointer(&sim))) + float64(*(*float32)(unsafe.Pointer(&offset)))
				var out T
				if isFiniteFloat64(v) {
					*(*float32)(unsafe.Pointer(&out)) = float32(v)
				} else {
					out = sim
				}
				return out
			},
		}, true
	}
	if t.Kind() == reflect.Float64 {
		return SmoothOps[T]{
			Error: func(prevRender, reconciledSim T) (T, float32) {
				d := *(*float64)(unsafe.Pointer(&prevRender)) - *(*float64)(unsafe.Pointer(&reconciledSim))
				if !isFiniteFloat64(d) {
					var zero T
					return zero, float32(math.NaN())
				}
				var out T
				*(*float64)(unsafe.Pointer(&out)) = d
				return out, float32(math.Abs(d))
			},
			Decay: func(offset T, factor float32) (T, float32) {
				v := *(*float64)(unsafe.Pointer(&offset)) * float64(factor)
				if !isFiniteFloat64(v) {
					var zero T
					return zero, 0
				}
				var out T
				*(*float64)(unsafe.Pointer(&out)) = v
				return out, float32(math.Abs(v))
			},
			Apply: func(sim, offset T) T {
				v := *(*float64)(unsafe.Pointer(&sim)) + *(*float64)(unsafe.Pointer(&offset))
				var out T
				if isFiniteFloat64(v) {
					*(*float64)(unsafe.Pointer(&out)) = v
				} else {
					out = sim
				}
				return out
			},
		}, true
	}
	if t.Kind() != reflect.Struct {
		return SmoothOps[T]{}, false
	}
	var fields []floatFieldInfo
	allF32 := true
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Float32:
			fields = append(fields, floatFieldInfo{offset: f.Offset, float64: false})
		case reflect.Float64:
			fields = append(fields, floatFieldInfo{offset: f.Offset, float64: true})
			allF32 = false
		}
	}
	if len(fields) == 0 {
		return SmoothOps[T]{}, false
	}
	if allF32 {
		offsets := make([]uintptr, len(fields))
		for i, fi := range fields {
			offsets[i] = fi.offset
		}
		return SmoothOps[T]{
			Error: func(prevRender, reconciledSim T) (T, float32) {
				var out T
				pa := unsafe.Pointer(&prevRender)
				pb := unsafe.Pointer(&reconciledSim)
				po := unsafe.Pointer(&out)
				var sumSq float64
				for _, off := range offsets {
					d := float64(*(*float32)(unsafe.Add(pa, off))) - float64(*(*float32)(unsafe.Add(pb, off)))
					if !isFiniteFloat64(d) {
						var zero T
						return zero, float32(math.NaN())
					}
					*(*float32)(unsafe.Add(po, off)) = float32(d)
					sumSq += d * d
				}
				return out, float32(math.Sqrt(sumSq))
			},
			Decay: func(offset T, factor float32) (T, float32) {
				var out T
				pi := unsafe.Pointer(&offset)
				po := unsafe.Pointer(&out)
				var sumSq float64
				for _, off := range offsets {
					v := float64(*(*float32)(unsafe.Add(pi, off))) * float64(factor)
					if !isFiniteFloat64(v) {
						var zero T
						return zero, 0
					}
					*(*float32)(unsafe.Add(po, off)) = float32(v)
					sumSq += v * v
				}
				return out, float32(math.Sqrt(sumSq))
			},
			Apply: func(sim, offset T) T {
				out := sim
				ps := unsafe.Pointer(&sim)
				po := unsafe.Pointer(&offset)
				pd := unsafe.Pointer(&out)
				for _, off := range offsets {
					v := float64(*(*float32)(unsafe.Add(ps, off))) + float64(*(*float32)(unsafe.Add(po, off)))
					if isFiniteFloat64(v) {
						*(*float32)(unsafe.Add(pd, off)) = float32(v)
					}
				}
				return out
			},
		}, true
	}
	return SmoothOps[T]{
		Error: func(prevRender, reconciledSim T) (T, float32) {
			var out T
			pa := unsafe.Pointer(&prevRender)
			pb := unsafe.Pointer(&reconciledSim)
			po := unsafe.Pointer(&out)
			var sumSq float64
			for _, fi := range fields {
				var d float64
				if fi.float64 {
					d = *(*float64)(unsafe.Add(pa, fi.offset)) - *(*float64)(unsafe.Add(pb, fi.offset))
				} else {
					d = float64(*(*float32)(unsafe.Add(pa, fi.offset))) - float64(*(*float32)(unsafe.Add(pb, fi.offset)))
				}
				if !isFiniteFloat64(d) {
					var zero T
					return zero, float32(math.NaN())
				}
				if fi.float64 {
					*(*float64)(unsafe.Add(po, fi.offset)) = d
				} else {
					*(*float32)(unsafe.Add(po, fi.offset)) = float32(d)
				}
				sumSq += d * d
			}
			return out, float32(math.Sqrt(sumSq))
		},
		Decay: func(offset T, factor float32) (T, float32) {
			var out T
			pi := unsafe.Pointer(&offset)
			po := unsafe.Pointer(&out)
			var sumSq float64
			for _, fi := range fields {
				var v float64
				if fi.float64 {
					v = *(*float64)(unsafe.Add(pi, fi.offset)) * float64(factor)
				} else {
					v = float64(*(*float32)(unsafe.Add(pi, fi.offset))) * float64(factor)
				}
				if !isFiniteFloat64(v) {
					var zero T
					return zero, 0
				}
				if fi.float64 {
					*(*float64)(unsafe.Add(po, fi.offset)) = v
				} else {
					*(*float32)(unsafe.Add(po, fi.offset)) = float32(v)
				}
				sumSq += v * v
			}
			return out, float32(math.Sqrt(sumSq))
		},
		Apply: func(sim, offset T) T {
			out := sim
			ps := unsafe.Pointer(&sim)
			po := unsafe.Pointer(&offset)
			pd := unsafe.Pointer(&out)
			for _, fi := range fields {
				if fi.float64 {
					v := *(*float64)(unsafe.Add(ps, fi.offset)) + *(*float64)(unsafe.Add(po, fi.offset))
					if isFiniteFloat64(v) {
						*(*float64)(unsafe.Add(pd, fi.offset)) = v
					}
				} else {
					v := float64(*(*float32)(unsafe.Add(ps, fi.offset))) + float64(*(*float32)(unsafe.Add(po, fi.offset)))
					if isFiniteFloat64(v) {
						*(*float32)(unsafe.Add(pd, fi.offset)) = float32(v)
					}
				}
			}
			return out
		},
	}, true
}
