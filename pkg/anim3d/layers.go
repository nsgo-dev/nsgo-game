package anim3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// BoneMask stores per-joint blend weights in [0, 1] used to restrict an
// animation layer or additive pose to a subset of joints (e.g. upper body).
type BoneMask struct {
	Weights []float32
}

// NewBoneMask creates a BoneMask for jointCount joints initialized to
// defaultWeight (clamped to [0, 1]).
func NewBoneMask(jointCount int, defaultWeight float32) *BoneMask {
	if jointCount <= 0 {
		return &BoneMask{}
	}
	w := math3d.Clamp(defaultWeight, 0, 1)
	weights := make([]float32, jointCount)
	for i := range weights {
		weights[i] = w
	}
	return &BoneMask{Weights: weights}
}

// Clone returns a deep copy of m, or nil if m is nil.
func (m *BoneMask) Clone() *BoneMask {
	if m == nil {
		return nil
	}
	out := make([]float32, len(m.Weights))
	copy(out, m.Weights)
	return &BoneMask{Weights: out}
}

// Weight returns the clamped blend weight for joint idx.
// A nil BoneMask represents an unmasked weight of 1.0 for every joint.
// Out-of-range indices on a non-nil mask return 0.
func (m *BoneMask) Weight(idx int) float32 {
	if m == nil {
		return 1
	}
	if idx < 0 || idx >= len(m.Weights) {
		return 0
	}
	return math3d.Clamp(m.Weights[idx], 0, 1)
}

// SetJoint sets the blend weight for a single joint, clamped to [0, 1].
// Out-of-range indices are ignored.
func (m *BoneMask) SetJoint(idx int, weight float32) {
	if m == nil || idx < 0 || idx >= len(m.Weights) {
		return
	}
	m.Weights[idx] = math3d.Clamp(weight, 0, 1)
}

// SetBranch sets the blend weight (clamped to [0, 1]) for rootJoint and all of
// its descendants according to parents, where parents[j] is the parent joint
// index of joint j (or < 0 for root joints).
func (m *BoneMask) SetBranch(parents []int, rootJoint int, weight float32) {
	if m == nil || rootJoint < 0 || rootJoint >= len(m.Weights) {
		return
	}
	w := math3d.Clamp(weight, 0, 1)
	maxDepth := len(parents) + 1
	for j := range m.Weights {
		curr := j
		for range maxDepth {
			if curr == rootJoint {
				m.Weights[j] = w
				break
			}
			if curr < 0 || curr >= len(parents) {
				break
			}
			next := parents[curr]
			if next == curr {
				break
			}
			curr = next
		}
	}
}

// LayerBlendMode controls how an AnimLayer combines with lower layers in a LayerStack.
type LayerBlendMode int

const (
	// LayerOverride blends the layer pose over the accumulated pose using
	// linear interpolation for translation/scale and Slerp for rotation.
	LayerOverride LayerBlendMode = iota
	// LayerAdditive applies the layer pose as an additive delta over the
	// accumulated pose.
	LayerAdditive
)

// MakeAdditivePose computes the exact additive delta pose transforming reference
// into target:
//   - Pos:   target.Pos - reference.Pos
//   - Rot:   target.Rot * reference.Rot.Conj() (normalized)
//   - Scale: component-wise target.Scale / reference.Scale (1 when reference scale is 0)
//
// A joint that target does not have (past len(target.Joints)) gets the identity delta, so it leaves the base pose unchanged instead of applying the negated reference.
func MakeAdditivePose(target Pose, reference Pose) Pose {
	n := max(len(target.Joints), len(reference.Joints))
	if n == 0 && len(target.Morphs) == 0 && len(target.Pointers) == 0 {
		return Pose{}
	}
	var out []math3d.Transform
	if n > 0 {
		id := math3d.TransformIdentity()
		out = make([]math3d.Transform, n)
		for i := range n {
			if i >= len(target.Joints) {
				out[i] = id
				continue
			}
			tj := target.Joints[i]
			rj := id
			if i < len(reference.Joints) {
				rj = reference.Joints[i]
			}

			tRot := tj.Rot.Norm()
			rRot := rj.Rot.Norm()
			deltaRot := tRot.Mul(rRot.Conj()).Norm()
			if deltaRot.W < 0 {
				deltaRot = math3d.Quat{X: -deltaRot.X, Y: -deltaRot.Y, Z: -deltaRot.Z, W: -deltaRot.W}
			}

			out[i] = math3d.Transform{
				Pos: tj.Pos.Sub(rj.Pos),
				Rot: deltaRot,
				Scale: math3d.Vec3{
					X: safeDivOne(tj.Scale.X, rj.Scale.X),
					Y: safeDivOne(tj.Scale.Y, rj.Scale.Y),
					Z: safeDivOne(tj.Scale.Z, rj.Scale.Z),
				},
			}
		}
	}
	return Pose{
		Joints:   out,
		Morphs:   morphDelta(target, reference),
		Pointers: pointerDelta(target, reference),
	}
}

// ApplyAdditivePose applies an additive delta pose onto base, scaled by strength
// (clamped to [0, 1]) and multiplied per joint by mask (if non-nil).
//   - Pos:   base.Pos + additive.Pos * w
//   - Rot:   Slerp(Identity, additive.Rot, w) * base.Rot
//   - Scale: base.Scale * Lerp(Vec3One, additive.Scale, w)
func ApplyAdditivePose(base Pose, additive Pose, strength float32, mask *BoneMask) Pose {
	n := max(len(base.Joints), len(additive.Joints))
	if n == 0 && len(base.Morphs) == 0 && len(additive.Morphs) == 0 && len(base.Pointers) == 0 && len(additive.Pointers) == 0 {
		return Pose{}
	}
	s := math3d.Clamp(strength, 0, 1)
	var out []math3d.Transform
	if n > 0 {
		id := math3d.TransformIdentity()
		qId := math3d.QuatIdentity()
		one := math3d.Vec3One()
		out = make([]math3d.Transform, n)

		for i := range n {
			bj := id
			if i < len(base.Joints) {
				bj = base.Joints[i]
			}
			w := s
			if mask != nil {
				w *= mask.Weight(i)
			}
			if w <= 0 || i >= len(additive.Joints) {
				out[i] = bj
				continue
			}
			aj := additive.Joints[i]
			scaledRot := fastSlerp(qId, aj.Rot, w)
			scaledScale := one.Lerp(aj.Scale, w)
			out[i] = math3d.Transform{
				Pos:   bj.Pos.Add(aj.Pos.Scale(w)),
				Rot:   fastNormQuat(scaledRot.Mul(fastNormQuat(bj.Rot))),
				Scale: bj.Scale.Mul(scaledScale),
			}
		}
	}
	return Pose{
		Joints:   out,
		Morphs:   layerMorphs(base, additive, s, mask, true),
		Pointers: layerPointers(base, additive, s, mask, true),
	}
}

// BlendPosesMasked blends overlay over base by weight (clamped to [0, 1])
// multiplied per joint by mask (if non-nil). A joint that overlay does not have (past len(overlay.Joints)) keeps the base transform rather than blending toward identity.
func BlendPosesMasked(base, overlay Pose, weight float32, mask *BoneMask) Pose {
	n := max(len(base.Joints), len(overlay.Joints))
	hasMorphs := len(base.Morphs) > 0 || len(overlay.Morphs) > 0
	hasPointers := len(base.Pointers) > 0 || len(overlay.Pointers) > 0
	if n == 0 && !hasMorphs && !hasPointers {
		return Pose{}
	}
	baseW := math3d.Clamp(weight, 0, 1)
	var out []math3d.Transform
	if n > 0 {
		id := math3d.TransformIdentity()
		out = make([]math3d.Transform, n)
		for i := range n {
			bj := id
			if i < len(base.Joints) {
				bj = base.Joints[i]
			}
			if i >= len(overlay.Joints) {
				out[i] = bj
				continue
			}
			oj := overlay.Joints[i]
			w := baseW
			if mask != nil {
				w *= mask.Weight(i)
			}
			switch {
			case w <= 0:
				out[i] = bj
			case w >= 1:
				out[i] = oj
			default:
				out[i] = math3d.Transform{
					Pos:   bj.Pos.Lerp(oj.Pos, w),
					Rot:   fastSlerp(bj.Rot, oj.Rot, w),
					Scale: bj.Scale.Lerp(oj.Scale, w),
				}
			}
		}
	}
	if !hasMorphs && !hasPointers {
		return Pose{Joints: out}
	}
	var morphs map[int]MorphPose
	if hasMorphs {
		morphs = layerMorphs(base, overlay, baseW, mask, false)
	}
	var pointers map[string]PointerPose
	if hasPointers {
		pointers = layerPointers(base, overlay, baseW, mask, false)
	}
	return Pose{
		Joints:   out,
		Morphs:   morphs,
		Pointers: pointers,
	}
}

// AnimLayer configures a single layer inside a LayerStack.
//
// If Sampler is non-nil, it drives the layer's pose and time advancement;
// otherwise Clip is sampled at Time (in seconds) with Loop and Speed.
// For LayerAdditive layers, if ReferencePose is non-nil, MakeAdditivePose is
// computed relative to ReferencePose; if nil, the sampled pose is treated as an
// already-delta additive pose (equivalently, relative to identity).
//
// When a layer plays a Clip, only the joints the clip has a track for take part: an override layer leaves the other joints at the pose below it, and an additive layer adds nothing to them.
type AnimLayer struct {
	Name          string
	Mode          LayerBlendMode
	Weight        float32
	Mask          *BoneMask
	Clip          *Clip
	ReferencePose *Pose
	Sampler       PoseSampler
	Time          float32 // playback time in seconds when using Clip
	Loop          bool
	LoopMode      LoopMode
	Speed         float32 // playback speed multiplier; 0 defaults to 1.0
}

func (l *AnimLayer) effectiveLoopMode() LoopMode {
	if l.LoopMode != LoopOnce {
		return l.LoopMode
	}
	if l.Loop {
		return LoopRepeat
	}
	if l.Clip != nil && l.Clip.LoopMode == LoopPingPong {
		return LoopPingPong
	}
	return LoopOnce
}

// LayerStack composes multiple ordered AnimLayers (base locomotion, masked
// upper-body overrides, and parameterized additive layers) into a single Pose.
type LayerStack struct {
	jointCount int
	rest       []math3d.Transform
	layers     []AnimLayer
}

// NewLayerStack creates an empty LayerStack targeting skeletons with jointCount joints.
func NewLayerStack(jointCount int) *LayerStack {
	if jointCount < 0 {
		jointCount = 0
	}
	return &LayerStack{
		jointCount: jointCount,
	}
}

// AddLayer appends a layer to the top of the stack.
func (ls *LayerStack) AddLayer(layer AnimLayer) {
	if ls == nil {
		return
	}
	ls.layers = append(ls.layers, layer)
}

// Layer returns a pointer to the first layer matching name, or nil if not found.
func (ls *LayerStack) Layer(name string) *AnimLayer {
	if ls == nil {
		return nil
	}
	for i := range ls.layers {
		if ls.layers[i].Name == name {
			return &ls.layers[i]
		}
	}
	return nil
}

// RemoveLayer removes the first layer matching name. It returns true if removed.
func (ls *LayerStack) RemoveLayer(name string) bool {
	if ls == nil {
		return false
	}
	for i := range ls.layers {
		if ls.layers[i].Name == name {
			ls.layers = append(ls.layers[:i], ls.layers[i+1:]...)
			return true
		}
	}
	return false
}

// SetLayerWeight updates the Weight of the named layer (clamped to [0, 1]).
// It returns false if no layer with name exists.
func (ls *LayerStack) SetLayerWeight(name string, weight float32) bool {
	layer := ls.Layer(name)
	if layer == nil {
		return false
	}
	layer.Weight = math3d.Clamp(weight, 0, 1)
	return true
}

// LayerWeight returns the current Weight of the named layer, or 0 if not found.
func (ls *LayerStack) LayerWeight(name string) float32 {
	layer := ls.Layer(name)
	if layer == nil {
		return 0
	}
	return layer.Weight
}

// Update advances all layers by dt and returns the composed Pose.
func (ls *LayerStack) Update(dt time.Duration) Pose {
	if ls == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	for i := range ls.layers {
		layer := &ls.layers[i]
		scaled := scaleDuration(dt, layer.Speed)
		if layer.Sampler != nil {
			layer.Sampler.Update(scaled)
			continue
		}
		if layer.Clip != nil && layer.Clip.Duration > 0 {
			dur := layer.Clip.Duration.Seconds()
			next := float64(layer.Time) + scaled.Seconds()
			switch layer.effectiveLoopMode() {
			case LoopRepeat:
				next = math.Mod(next, dur)
				if next < 0 {
					next += dur
				}
			case LoopPingPong:
				next = modFloat64(next, 2*dur)
			default:
				if next < 0 {
					next = 0
				}
				if next > dur {
					next = dur
				}
			}
			layer.Time = float32(next)
		}
	}
	return ls.Evaluate()
}

// Evaluate composes all active layers at their current times without advancing playback.
func (ls *LayerStack) Evaluate() Pose {
	if ls == nil {
		return Pose{}
	}
	pose := NewPose(ls.jointCount)
	copy(pose.Joints, ls.rest)
	for i := range ls.layers {
		layer := &ls.layers[i]
		w := math3d.Clamp(layer.Weight, 0, 1)
		if w <= 0 {
			continue
		}
		var layerPose Pose
		var clip *Clip
		switch {
		case layer.Sampler != nil:
			if mult, c, active := samplerLayerOverlay(layer.Sampler); active {
				w *= mult
				if w <= 0 {
					continue
				}
				clip = c
			}
			layerPose = layer.Sampler.Pose()
		case layer.Clip != nil:
			clip = layer.Clip
			layerPose = sampleLayerClip(layer.Clip, layer.Time, layer.effectiveLoopMode())
		default:
			continue
		}
		if len(pose.Joints) == 0 && len(layerPose.Joints) > 0 {
			pose = NewPose(len(layerPose.Joints))
		}
		switch layer.Mode {
		case LayerAdditive:
			addPose := layerPose
			if layer.ReferencePose != nil {
				addPose = MakeAdditivePose(layerPose, *layer.ReferencePose)
			}
			if clip != nil && len(addPose.Joints) > 0 {
				// A joint without a track samples as identity, which against a reference pose is the negated reference; it must add nothing (#546).
				var stackMask [128]bool
				tracked := clip.trackedJoints(len(addPose.Joints), stackMask[:])
				id := math3d.TransformIdentity()
				for j := range addPose.Joints {
					if !tracked[j] {
						addPose.Joints[j] = id
					}
				}
			}
			pose = ApplyAdditivePose(pose, addPose, w, layer.Mask)
		default: // LayerOverride
			if len(pose.Joints) >= len(layerPose.Joints) && len(pose.Morphs) == 0 && len(layerPose.Morphs) == 0 && len(pose.Pointers) == 0 && len(layerPose.Pointers) == 0 {
				var stackMask [128]bool
				var tracked []bool
				if clip != nil {
					tracked = clip.trackedJoints(len(layerPose.Joints), stackMask[:])
				}
				for j := range layerPose.Joints {
					if tracked != nil && !tracked[j] {
						continue
					}
					jw := w
					if layer.Mask != nil {
						jw *= layer.Mask.Weight(j)
					}
					if jw <= 0 {
						continue
					}
					oj := &layerPose.Joints[j]
					if jw >= 1 {
						pose.Joints[j] = *oj
						continue
					}
					bj := &pose.Joints[j]
					pose.Joints[j] = math3d.Transform{
						Pos:   bj.Pos.Lerp(oj.Pos, jw),
						Rot:   fastSlerp(bj.Rot, oj.Rot, jw),
						Scale: bj.Scale.Lerp(oj.Scale, jw),
					}
				}
			} else {
				below := pose
				pose = BlendPosesMasked(pose, layerPose, w, layer.Mask)
				if clip != nil {
					limit := min(len(pose.Joints), len(below.Joints))
					if limit > 0 {
						// A joint without a track would otherwise snap to identity (#546).
						var stackMask [128]bool
						tracked := clip.trackedJoints(limit, stackMask[:])
						for j := range limit {
							if !tracked[j] {
								pose.Joints[j] = below.Joints[j]
							}
						}
					}
				}
			}
		}
	}
	return pose
}

// Pose evaluates the composed layer stack without advancing time (implements PoseSampler).
func (ls *LayerStack) Pose() Pose {
	return ls.Evaluate()
}

func sampleLayerClip(clip *Clip, tSec float32, mode LoopMode) Pose {
	if clip == nil {
		return Pose{}
	}
	if clip.Duration <= 0 {
		return clip.sampleClamped(0)
	}
	dur := clip.Duration.Seconds()
	t := float64(tSec)
	switch mode {
	case LoopRepeat:
		t = math.Mod(t, dur)
		if t < 0 {
			t += dur
		}
	case LoopPingPong:
		period := 2 * dur
		t = modFloat64(t, period)
		if t > dur {
			t = period - t
		}
	default:
		if t < 0 {
			t = 0
		}
		if t > dur {
			t = dur
		}
	}
	return clip.sampleClamped(time.Duration(t * float64(time.Second)))
}

// trackedJoints returns a bool slice of length n where entry j is true iff c
// animates joint j with at least one channel, using stackBuf when n <= len(stackBuf).
func (c *Clip) trackedJoints(n int, stackBuf []bool) []bool {
	var tracked []bool
	if n <= len(stackBuf) {
		tracked = stackBuf[:n]
		clear(tracked)
	} else {
		tracked = make([]bool, n)
	}
	for i := range c.Tracks {
		tr := &c.Tracks[i]
		if tr.JointIndex >= 0 && tr.JointIndex < n && (len(tr.Translations) > 0 || len(tr.Rotations) > 0 || len(tr.Scales) > 0) {
			tracked[tr.JointIndex] = true
		}
	}
	return tracked
}

// hasTrack reports whether the clip animates joint j with at least one channel.
func (c *Clip) hasTrack(j int) bool {
	for i := range c.Tracks {
		tr := &c.Tracks[i]
		if tr.JointIndex == j && (len(tr.Translations) > 0 || len(tr.Rotations) > 0 || len(tr.Scales) > 0) {
			return true
		}
	}
	return false
}

func safeDivOne(num, den float32) float32 {
	if den == 0 {
		return 1
	}
	return num / den
}
