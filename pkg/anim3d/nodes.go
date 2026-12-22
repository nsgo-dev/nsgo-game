package anim3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// OneShot plays a Clip once on demand with smooth FadeIn and FadeOut ramps and
// returns to inactive (Weight == 0) automatically when the clip finishes.
//
// OneShot implements PoseSampler and works in two ways:
//   - Standalone with Base set: Update advances both Base and the one-shot clip,
//     and Pose blends the one-shot over Base using Mask, Mode, ReferencePose and
//     Weight, returning Base unchanged once finished.
//   - Inside a LayerStack (Base == nil): LayerStack multiplies the layer's
//     Weight by OneShot.Weight() and leaves joints untouched when the clip has
//     no track for them or when the one-shot is inactive.
type OneShot struct {
	Base          PoseSampler
	Clip          *Clip
	FadeIn        time.Duration
	FadeOut       time.Duration
	Speed         float32 // playback speed multiplier; 0 defaults to 1.0
	Mask          *BoneMask
	Mode          LayerBlendMode
	ReferencePose *Pose

	active  bool
	elapsed time.Duration
}

// NewOneShot creates a OneShot node that plays clip once with the given fade-in
// and fade-out durations.
func NewOneShot(clip *Clip, fadeIn, fadeOut time.Duration) *OneShot {
	if fadeIn < 0 {
		fadeIn = 0
	}
	if fadeOut < 0 {
		fadeOut = 0
	}
	return &OneShot{
		Clip:    clip,
		FadeIn:  fadeIn,
		FadeOut: fadeOut,
	}
}

// Fire starts playing the one-shot from time 0. Calling Fire while already
// active restarts it from 0. A nil or zero-duration clip remains inactive.
func (o *OneShot) Fire() {
	if o == nil || o.Clip == nil || o.Clip.Duration <= 0 {
		return
	}
	o.active = true
	o.elapsed = 0
}

// Abort immediately stops an active one-shot and resets its elapsed time to 0.
func (o *OneShot) Abort() {
	if o == nil {
		return
	}
	o.active = false
	o.elapsed = 0
}

// Active reports whether the one-shot is currently playing.
func (o *OneShot) Active() bool {
	return o != nil && o.active
}

// Time returns the elapsed playback time of the current one-shot, or 0 when
// inactive.
func (o *OneShot) Time() time.Duration {
	if o == nil || !o.active {
		return 0
	}
	return o.elapsed
}

// Weight returns the current fade weight in [0, 1]. It returns 0 when inactive,
// ramps linearly from 0 to 1 over FadeIn, holds 1 in the middle, and ramps
// linearly from 1 to 0 over the final FadeOut before returning to 0 at Duration.
func (o *OneShot) Weight() float32 {
	if o == nil || !o.active || o.Clip == nil || o.Clip.Duration <= 0 {
		return 0
	}
	dur := o.Clip.Duration
	if o.elapsed >= dur {
		return 0
	}
	wIn := float32(1)
	if o.FadeIn > 0 && o.elapsed < o.FadeIn {
		wIn = float32(o.elapsed) / float32(o.FadeIn)
	}
	rem := dur - o.elapsed
	wOut := float32(1)
	if o.FadeOut > 0 && rem < o.FadeOut {
		wOut = float32(rem) / float32(o.FadeOut)
	}
	return math3d.Clamp(min(wIn, wOut), 0, 1)
}

// Update advances Base (if set) and the active one-shot by dt, auto-returning
// to inactive once elapsed reaches Clip.Duration, and returns the resulting Pose.
func (o *OneShot) Update(dt time.Duration) Pose {
	if o == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	if o.Base != nil {
		o.Base.Update(dt)
	}
	if o.active && dt > 0 {
		if o.Clip == nil || o.Clip.Duration <= 0 {
			o.active = false
			o.elapsed = 0
		} else {
			scaled := scaleNonNegDuration(dt, o.Speed, true)
			o.elapsed += scaled
			if o.elapsed >= o.Clip.Duration {
				o.active = false
				o.elapsed = 0
			}
		}
	}
	return o.Pose()
}

// Pose evaluates the one-shot at its current time without advancing playback.
func (o *OneShot) Pose() Pose {
	if o == nil {
		return Pose{}
	}
	if o.Base != nil {
		basePose := o.Base.Pose()
		w := o.Weight()
		if !o.active || o.Clip == nil || w <= 0 {
			return basePose
		}
		clipPose := o.Clip.sampleClamped(o.elapsed)
		return applyClipLayerPose(basePose, clipPose, o.Clip, w, o.Mask, o.Mode, o.ReferencePose)
	}
	if !o.active || o.Clip == nil {
		return Pose{}
	}
	return o.Clip.sampleClamped(o.elapsed)
}

// Reset stops the one-shot and resets Base if it implements Reset.
func (o *OneShot) Reset() {
	if o == nil {
		return
	}
	o.Abort()
	if r, ok := o.Base.(interface{ Reset() }); ok {
		r.Reset()
	}
}

// TimeScale wraps a PoseSampler and scales its Update step duration by Scale.
// A Scale of 0 pauses the wrapped sampler without losing its pose.
type TimeScale struct {
	Source PoseSampler
	Scale  float32
}

// NewTimeScale creates a TimeScale wrapping source at the given non-negative
// playback scale.
func NewTimeScale(source PoseSampler, scale float32) *TimeScale {
	if math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || scale < 0 {
		scale = 0
	}
	return &TimeScale{Source: source, Scale: scale}
}

// SetScale updates the playback scale multiplier (negative or non-finite values
// clamp to 0).
func (t *TimeScale) SetScale(scale float32) {
	if t == nil {
		return
	}
	if math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || scale < 0 {
		scale = 0
	}
	t.Scale = scale
}

// Update advances Source by dt * Scale (or leaves it paused when Scale <= 0)
// and returns the evaluated Pose.
func (t *TimeScale) Update(dt time.Duration) Pose {
	if t == nil || t.Source == nil {
		return Pose{}
	}
	if dt <= 0 || t.Scale <= 0 || math.IsNaN(float64(t.Scale)) || math.IsInf(float64(t.Scale), 0) {
		return t.Source.Pose()
	}
	scaled := scaleNonNegDuration(dt, t.Scale, false)
	if scaled <= 0 {
		return t.Source.Pose()
	}
	return t.Source.Update(scaled)
}

// Pose evaluates Source without advancing time.
func (t *TimeScale) Pose() Pose {
	if t == nil || t.Source == nil {
		return Pose{}
	}
	return t.Source.Pose()
}

// Reset resets Source if it implements Reset.
func (t *TimeScale) Reset() {
	if t == nil || t.Source == nil {
		return
	}
	if r, ok := t.Source.(interface{ Reset() }); ok {
		r.Reset()
	}
}

// TimeSeek wraps a Clip or PoseSampler with explicit playback-time seeking.
type TimeSeek struct {
	Clip   *Clip
	Source PoseSampler
	Loop   bool

	time time.Duration
}

// NewTimeSeek creates a TimeSeek node driving clip with explicit Seek support.
func NewTimeSeek(clip *Clip) *TimeSeek {
	loop := false
	if clip != nil {
		loop = clip.EffectiveLoopMode() != LoopOnce
	}
	return &TimeSeek{Clip: clip, Loop: loop}
}

// NewTimeSeekSampler creates a TimeSeek node wrapping source.
func NewTimeSeekSampler(source PoseSampler) *TimeSeek {
	return &TimeSeek{Source: source}
}

// Seek moves playback to pos (clamped to >= 0). When wrapping a Clip, pos is
// normalized on evaluation; when wrapping a PoseSampler, Seek delegates to a
// Seek(time.Duration) method if present, or calls Reset followed by Update(pos).
func (t *TimeSeek) Seek(pos time.Duration) {
	if t == nil {
		return
	}
	if pos < 0 {
		pos = 0
	}
	t.time = pos
	if t.Clip != nil {
		return
	}
	if t.Source == nil {
		return
	}
	if seeker, ok := t.Source.(interface{ Seek(time.Duration) }); ok {
		seeker.Seek(pos)
		return
	}
	if r, ok := t.Source.(interface{ Reset() }); ok {
		r.Reset()
		if pos > 0 {
			t.Source.Update(pos)
		}
	}
}

// Time returns the current playback time tracked by TimeSeek.
func (t *TimeSeek) Time() time.Duration {
	if t == nil {
		return 0
	}
	return t.time
}

// Update advances the wrapped Clip or Source by dt and returns the evaluated Pose.
func (t *TimeSeek) Update(dt time.Duration) Pose {
	if t == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	if t.Clip != nil {
		if dt > 0 && t.Clip.Duration > 0 {
			next := t.time + dt
			switch {
			case t.Clip.EffectiveLoopMode() == LoopPingPong:
				next = wrapPingPongPhase(next, t.Clip.Duration)
			case t.Loop || t.Clip.EffectiveLoopMode() == LoopRepeat:
				next = modDuration(next, t.Clip.Duration)
			case next > t.Clip.Duration:
				next = t.Clip.Duration
			}
			t.time = next
		}
		return t.Pose()
	}
	if t.Source != nil {
		t.time += dt
		return t.Source.Update(dt)
	}
	return Pose{}
}

// Pose evaluates the wrapped Clip or Source without advancing time.
func (t *TimeSeek) Pose() Pose {
	if t == nil {
		return Pose{}
	}
	if t.Clip != nil {
		if t.Clip.Duration <= 0 {
			return t.Clip.sampleClamped(0)
		}
		pos := t.time
		switch {
		case t.Clip.EffectiveLoopMode() == LoopPingPong:
			pos = pingPongDuration(pos, t.Clip.Duration)
		case t.Loop || t.Clip.EffectiveLoopMode() == LoopRepeat:
			pos = modDuration(pos, t.Clip.Duration)
		case pos > t.Clip.Duration:
			pos = t.Clip.Duration
		}
		return t.Clip.sampleClamped(pos)
	}
	if t.Source != nil {
		return t.Source.Pose()
	}
	return Pose{}
}

// Reset rewinds playback to time 0.
func (t *TimeSeek) Reset() {
	if t == nil {
		return
	}
	t.Seek(0)
}

// AddNode applies an additive pose (from Add or Clip, optionally made relative
// to ReferencePose via MakeAdditivePose) on top of Base at Amount in [0, 1],
// optionally restricted by Mask. When Base is nil, AddNode evaluates to the
// additive delta pose itself so it can be placed inside an additive LayerStack
// layer.
type AddNode struct {
	Base          PoseSampler
	Add           PoseSampler
	Clip          *Clip
	ReferencePose *Pose
	Amount        float32
	Mask          *BoneMask
	Loop          bool
	Speed         float32 // playback speed multiplier when using Clip; 0 defaults to 1.0

	time time.Duration
}

// NewAddNode creates an AddNode that applies add (relative to ref when non-nil)
// onto base at amount in [0, 1].
func NewAddNode(base, add PoseSampler, ref *Pose, amount float32) *AddNode {
	return &AddNode{
		Base:          base,
		Add:           add,
		ReferencePose: ref,
		Amount:        clampUnit(amount),
	}
}

// SetAmount updates the additive blend strength, clamped to [0, 1].
func (a *AddNode) SetAmount(amount float32) {
	if a == nil {
		return
	}
	a.Amount = clampUnit(amount)
}

// Update advances Base and Add (or Clip) by dt and returns the composed Pose.
func (a *AddNode) Update(dt time.Duration) Pose {
	if a == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	if a.Base != nil {
		a.Base.Update(dt)
	}
	if a.Add != nil {
		a.Add.Update(dt)
	} else if a.Clip != nil && dt > 0 && a.Clip.Duration > 0 {
		if !math.IsNaN(float64(a.Speed)) && !math.IsInf(float64(a.Speed), 0) {
			scaled := scaleSignedDuration(dt, a.Speed)
			next := a.time + scaled
			switch {
			case a.Clip.EffectiveLoopMode() == LoopPingPong:
				next = wrapPingPongPhase(next, a.Clip.Duration)
			case a.Loop || a.Clip.EffectiveLoopMode() == LoopRepeat:
				next = modDuration(next, a.Clip.Duration)
			default:
				if next < 0 {
					next = 0
				}
				if next > a.Clip.Duration {
					next = a.Clip.Duration
				}
			}
			a.time = next
		}
	}
	return a.Pose()
}

// Pose evaluates the additive node without advancing time.
func (a *AddNode) Pose() Pose {
	if a == nil {
		return Pose{}
	}
	var addPose Pose
	var clip *Clip
	switch {
	case a.Add != nil:
		addPose = a.Add.Pose()
	case a.Clip != nil:
		clip = a.Clip
		pos := a.time
		if a.Clip.Duration > 0 {
			switch {
			case a.Clip.EffectiveLoopMode() == LoopPingPong:
				pos = pingPongDuration(pos, a.Clip.Duration)
			case a.Loop || a.Clip.EffectiveLoopMode() == LoopRepeat:
				pos = modDuration(pos, a.Clip.Duration)
			}
		}
		addPose = a.Clip.sampleClamped(pos)
	default:
		if a.Base != nil {
			return a.Base.Pose()
		}
		return Pose{}
	}
	if a.Base == nil {
		out := addPose
		if a.ReferencePose != nil {
			out = MakeAdditivePose(addPose, *a.ReferencePose)
		}
		if clip != nil {
			id := math3d.TransformIdentity()
			for j := range out.Joints {
				if !clip.hasTrack(j) {
					out.Joints[j] = id
				}
			}
		}
		return out
	}
	basePose := a.Base.Pose()
	w := clampUnit(a.Amount)
	if w <= 0 {
		return basePose
	}
	return applyClipLayerPose(basePose, addPose, clip, w, a.Mask, LayerAdditive, a.ReferencePose)
}

// Reset rewinds Clip playback and resets Base and Add if they implement Reset.
func (a *AddNode) Reset() {
	if a == nil {
		return
	}
	a.time = 0
	if r, ok := a.Base.(interface{ Reset() }); ok {
		r.Reset()
	}
	if r, ok := a.Add.(interface{ Reset() }); ok {
		r.Reset()
	}
}

// Seek moves Clip playback to pos (clamped to >= 0).
func (a *AddNode) Seek(pos time.Duration) {
	if a == nil {
		return
	}
	if pos < 0 {
		pos = 0
	}
	a.time = pos
	if seeker, ok := a.Add.(interface{ Seek(time.Duration) }); ok {
		seeker.Seek(pos)
	}
}

// BlendNode blends two PoseSamplers A and B by Weight in [0, 1], optionally
// restricted per joint by Mask.
type BlendNode struct {
	A      PoseSampler
	B      PoseSampler
	Weight float32
	Mask   *BoneMask
}

// NewBlendNode creates a BlendNode interpolating from a (weight 0) to b (weight 1).
func NewBlendNode(a, b PoseSampler, weight float32) *BlendNode {
	return &BlendNode{
		A:      a,
		B:      b,
		Weight: clampUnit(weight),
	}
}

// SetWeight updates the blend weight, clamped to [0, 1].
func (b *BlendNode) SetWeight(weight float32) {
	if b == nil {
		return
	}
	b.Weight = clampUnit(weight)
}

// Update advances both A and B by dt and returns their blended Pose.
func (b *BlendNode) Update(dt time.Duration) Pose {
	if b == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	if b.A != nil {
		b.A.Update(dt)
	}
	if b.B != nil {
		b.B.Update(dt)
	}
	return b.Pose()
}

// Pose evaluates A and B without advancing time and blends them by Weight.
func (b *BlendNode) Pose() Pose {
	if b == nil {
		return Pose{}
	}
	var pa, pb Pose
	if b.A != nil {
		pa = b.A.Pose()
	}
	if b.B != nil {
		pb = b.B.Pose()
	}
	w := clampUnit(b.Weight)
	if b.Mask != nil {
		return BlendPosesMasked(pa, pb, w, b.Mask)
	}
	return BlendPoses(pa, pb, w)
}

// Reset resets A and B if they implement Reset.
func (b *BlendNode) Reset() {
	if b == nil {
		return
	}
	if r, ok := b.A.(interface{ Reset() }); ok {
		r.Reset()
	}
	if r, ok := b.B.(interface{ Reset() }); ok {
		r.Reset()
	}
}

// clipSampler adapts a *Clip into a stateful PoseSampler for use inside
// TimeScale, BlendNode, AddNode and Graph layers.
type clipSampler struct {
	clip *Clip
	loop bool
	time time.Duration
}

func newClipSampler(clip *Clip, loop bool) *clipSampler {
	return &clipSampler{clip: clip, loop: loop}
}

func (c *clipSampler) Update(dt time.Duration) Pose {
	if c == nil || c.clip == nil {
		return Pose{}
	}
	if dt > 0 && c.clip.Duration > 0 {
		next := c.time + dt
		switch {
		case c.clip.EffectiveLoopMode() == LoopPingPong:
			next = wrapPingPongPhase(next, c.clip.Duration)
		case c.loop || c.clip.EffectiveLoopMode() == LoopRepeat:
			next = modDuration(next, c.clip.Duration)
		case next > c.clip.Duration:
			next = c.clip.Duration
		}
		c.time = next
	}
	return c.Pose()
}

func (c *clipSampler) Pose() Pose {
	if c == nil || c.clip == nil {
		return Pose{}
	}
	if c.clip.Duration <= 0 {
		return c.clip.sampleClamped(0)
	}
	t := c.time
	switch {
	case c.clip.EffectiveLoopMode() == LoopPingPong:
		t = pingPongDuration(t, c.clip.Duration)
	case c.loop || c.clip.EffectiveLoopMode() == LoopRepeat:
		t = modDuration(t, c.clip.Duration)
	case t > c.clip.Duration:
		t = c.clip.Duration
	}
	return c.clip.sampleClamped(t)
}

func (c *clipSampler) Reset() {
	if c != nil {
		c.time = 0
	}
}

func (c *clipSampler) Seek(pos time.Duration) {
	if c == nil {
		return
	}
	if pos < 0 {
		pos = 0
	}
	c.time = pos
}

// samplerLayerOverlay unwraps TimeScale/TimeSeek wrappers to inspect whether a
// LayerStack layer's Sampler is a OneShot or clip-backed sampler whose dynamic
// weight and tracked-joint mask should be respected by LayerStack.Evaluate.
func samplerLayerOverlay(s PoseSampler) (weight float32, clip *Clip, active bool) {
	for s != nil {
		switch n := s.(type) {
		case *OneShot:
			if n.Base != nil {
				return 1, nil, false
			}
			return n.Weight(), n.Clip, true
		case *AddNode:
			if n.Base != nil {
				return 1, nil, false
			}
			return clampUnit(n.Amount), n.Clip, true
		case *clipSampler:
			return 1, n.clip, true
		case *TimeScale:
			s = n.Source
		case *TimeSeek:
			if n.Clip != nil {
				return 1, n.Clip, true
			}
			s = n.Source
		default:
			return 1, nil, false
		}
	}
	return 1, nil, false
}

// applyClipLayerPose combines layerPose over basePose using LayerStack's exact
// override/additive semantics, leaving joints that clip has no track for
// unchanged when clip is non-nil.
func applyClipLayerPose(basePose, layerPose Pose, clip *Clip, weight float32, mask *BoneMask, mode LayerBlendMode, ref *Pose) Pose {
	if len(basePose.Joints) == 0 && len(layerPose.Joints) > 0 {
		basePose = NewPose(len(layerPose.Joints))
	}
	switch mode {
	case LayerAdditive:
		addPose := layerPose
		if ref != nil {
			addPose = MakeAdditivePose(layerPose, *ref)
		}
		if clip != nil {
			id := math3d.TransformIdentity()
			for j := range addPose.Joints {
				if !clip.hasTrack(j) {
					addPose.Joints[j] = id
				}
			}
		}
		return ApplyAdditivePose(basePose, addPose, weight, mask)
	default:
		out := BlendPosesMasked(basePose, layerPose, weight, mask)
		if clip != nil {
			for j := range min(len(out.Joints), len(basePose.Joints)) {
				if !clip.hasTrack(j) {
					out.Joints[j] = basePose.Joints[j]
				}
			}
		}
		return out
	}
}

func clampUnit(v float32) float32 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	if math.IsInf(float64(v), 1) {
		return 1
	}
	if math.IsInf(float64(v), -1) {
		return 0
	}
	return math3d.Clamp(v, 0, 1)
}

func scaleNonNegDuration(dt time.Duration, speed float32, zeroIsOne bool) time.Duration {
	if dt <= 0 || math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		return 0
	}
	if speed == 0 {
		if zeroIsOne {
			return dt
		}
		return 0
	}
	if speed < 0 {
		return 0
	}
	scaled := float64(dt) * float64(speed)
	const maxDur = float64(math.MaxInt64 / 2)
	if scaled >= maxDur {
		return time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(scaled)
}

func scaleSignedDuration(dt time.Duration, speed float32) time.Duration {
	if dt == 0 || math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		return 0
	}
	if speed == 0 {
		return dt
	}
	scaled := float64(dt) * float64(speed)
	const maxDur = float64(math.MaxInt64 / 2)
	if scaled >= maxDur {
		return time.Duration(math.MaxInt64 / 2)
	}
	if scaled <= -maxDur {
		return -time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(scaled)
}
