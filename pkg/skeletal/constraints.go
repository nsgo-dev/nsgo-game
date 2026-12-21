package skeletal

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultChainIterations      = 10
	defaultChainTolerance       = float32(1e-4)
	defaultSpringStiffness      = float32(120)
	defaultSpringDamping        = float32(10)
	defaultSpringInertia        = float32(1)
	defaultSpringFallbackLength = float32(20)
	springFixedStepSeconds      = 1.0 / 60.0
	maxSpringSubsteps           = 8
	constraintEps               = 1e-6
)

// BendDirection chooses which way the hinge joint of a TwoBoneIK chain bends
// in NSGo's screen coordinates (+X right, +Y down, positive angles clockwise).
// When the chain's world transform is mirrored (such as Skeleton.FlipX or
// Skeleton.FlipY), the effective world bend direction flips automatically so
// the mirrored limb keeps its anatomical bend.
type BendDirection uint8

const (
	// Clockwise bends the lower bone clockwise relative to the upper bone's extension.
	Clockwise BendDirection = iota
	// CounterClockwise bends the lower bone counter-clockwise relative to the upper bone's extension.
	CounterClockwise
)

// String returns the YAML token for b.
func (b BendDirection) String() string {
	switch b {
	case Clockwise:
		return "clockwise"
	case CounterClockwise:
		return "counterclockwise"
	default:
		return fmt.Sprintf("BendDirection(%d)", b)
	}
}

// IKSolver selects the multi-bone iterative solver used by ChainIK.
type IKSolver uint8

const (
	// FABRIK solves the chain with Forward And Backward Reaching Inverse Kinematics.
	FABRIK IKSolver = iota
	// CCD solves the chain with Cyclic Coordinate Descent from tip to root.
	CCD
)

// String returns the YAML token for s.
func (s IKSolver) String() string {
	switch s {
	case FABRIK:
		return "fabrik"
	case CCD:
		return "ccd"
	default:
		return fmt.Sprintf("IKSolver(%d)", s)
	}
}

// ConstraintKind identifies the constraint type serialized in .skel.yaml.
type ConstraintKind string

const (
	ConstraintTwoBoneIK ConstraintKind = "two_bone_ik"
	ConstraintChainIK   ConstraintKind = "chain_ik"
	ConstraintAim       ConstraintKind = "aim"
	ConstraintTransform ConstraintKind = "transform"
	ConstraintPath      ConstraintKind = "path"
	ConstraintSpring    ConstraintKind = "spring"
)

// BoneAngleLimit restricts a single bone's local rotation relative to its bind
// pose rotation to [MinAngle, MaxAngle] radians.
type BoneAngleLimit struct {
	Bone     string
	MinAngle float32
	MaxAngle float32
}

// ConstraintData holds one post-animation constraint definition inside
// SkeletonData. Exactly one of TwoBoneIK, ChainIK, Aim, Transform, Path, or
// Spring must be non-nil.
type ConstraintData struct {
	TwoBoneIK *TwoBoneIK
	ChainIK   *ChainIK
	Aim       *AimConstraint
	Transform *TransformConstraint
	Path      *PathConstraint
	Spring    *SpringBone
}

// Kind returns the ConstraintKind of the populated constraint, or empty when none or more than one is set.
func (c ConstraintData) Kind() ConstraintKind {
	var kind ConstraintKind
	count := 0
	if c.TwoBoneIK != nil {
		kind = ConstraintTwoBoneIK
		count++
	}
	if c.ChainIK != nil {
		kind = ConstraintChainIK
		count++
	}
	if c.Aim != nil {
		kind = ConstraintAim
		count++
	}
	if c.Transform != nil {
		kind = ConstraintTransform
		count++
	}
	if c.Path != nil {
		kind = ConstraintPath
		count++
	}
	if c.Spring != nil {
		kind = ConstraintSpring
		count++
	}
	if count != 1 {
		return ""
	}
	return kind
}

// Name returns the constraint's name, or empty when not uniquely populated.
func (c ConstraintData) Name() string {
	switch c.Kind() {
	case ConstraintTwoBoneIK:
		return c.TwoBoneIK.Name
	case ConstraintChainIK:
		return c.ChainIK.Name
	case ConstraintAim:
		return c.Aim.Name
	case ConstraintTransform:
		return c.Transform.Name
	case ConstraintPath:
		return c.Path.Name
	case ConstraintSpring:
		return c.Spring.Name
	default:
		return ""
	}
}

// Mix returns the constraint's configured mix weight, or 0 when not uniquely populated.
func (c ConstraintData) Mix() float32 {
	switch c.Kind() {
	case ConstraintTwoBoneIK:
		return c.TwoBoneIK.Mix
	case ConstraintChainIK:
		return c.ChainIK.Mix
	case ConstraintAim:
		return c.Aim.Mix
	case ConstraintTransform:
		return c.Transform.Mix
	case ConstraintPath:
		return c.Path.Mix
	case ConstraintSpring:
		return c.Spring.Mix
	default:
		return 0
	}
}

func (c ConstraintData) cloneModifier() Modifier {
	switch c.Kind() {
	case ConstraintTwoBoneIK:
		cp := *c.TwoBoneIK
		return &cp
	case ConstraintChainIK:
		cp := *c.ChainIK
		if len(c.ChainIK.Limits) > 0 {
			cp.Limits = slices.Clone(c.ChainIK.Limits)
		}
		return &cp
	case ConstraintAim:
		cp := *c.Aim
		return &cp
	case ConstraintTransform:
		cp := *c.Transform
		return &cp
	case ConstraintPath:
		cp := *c.Path
		if len(c.Path.Bones) > 0 {
			cp.Bones = slices.Clone(c.Path.Bones)
		}
		if len(c.Path.Points) > 0 {
			cp.Points = slices.Clone(c.Path.Points)
		}
		return &cp
	case ConstraintSpring:
		cp := *c.Spring
		return &cp
	default:
		return nil
	}
}

// Modifier applies a deterministic post-animation pose adjustment after
// animation sampling and before skin matrix computation.
type Modifier interface {
	Apply(ctx *ModifierContext)
}

type bindableModifier interface {
	bind(data *SkeletonData)
	reset()
	modifierName() string
}

// ModifierFunc adapts a plain function into a Modifier.
type ModifierFunc func(ctx *ModifierContext)

// Apply invokes f when non-nil.
func (f ModifierFunc) Apply(ctx *ModifierContext) {
	if f != nil {
		f(ctx)
	}
}

type targetPoint struct {
	x, y float32
}

// ModifierContext provides read/write access to the skeleton's posed local bone
// transforms, lazily updated world transforms, runtime targets, and step delta
// time while a ModifierStack is evaluated.
type ModifierContext struct {
	data       *SkeletonData
	root       BoneTransform
	rootAff    affine2D
	rootSin    float32
	rootCos    float32
	dt         time.Duration
	posedBones []BoneTransform
	worldBones []BoneTransform
	worldAffs  []affine2D
	worldSin   []float32
	worldCos   []float32
	worldDirty bool

	targets map[string]targetPoint
	mixes   map[string]float32
	curves  map[string]tween.Curve
}

// Data returns the SkeletonData bound to the active skeleton.
func (c *ModifierContext) Data() *SkeletonData {
	if c == nil {
		return nil
	}
	return c.data
}

// DeltaTime returns the step duration of the current update (0 for UpdateWorldTransforms).
func (c *ModifierContext) DeltaTime() time.Duration {
	if c == nil {
		return 0
	}
	return c.dt
}

// LocalBone returns the current working local transform of the named bone.
func (c *ModifierContext) LocalBone(name string) (BoneTransform, bool) {
	if c == nil || c.data == nil {
		return BoneTransform{}, false
	}
	idx, ok := c.data.boneIndex[name]
	if !ok || idx >= len(c.posedBones) {
		return BoneTransform{}, false
	}
	return c.posedBones[idx], true
}

// SetLocalBone writes a bone's working local transform and marks world
// transforms dirty so subsequent modifiers see the updated pose.
func (c *ModifierContext) SetLocalBone(name string, tr BoneTransform) bool {
	if c == nil || c.data == nil || !finiteTransform(tr) {
		return false
	}
	idx, ok := c.data.boneIndex[name]
	if !ok || idx >= len(c.posedBones) {
		return false
	}
	c.posedBones[idx] = tr
	c.worldDirty = true
	return true
}

// WorldBone returns the world transform of the named bone, recomputing forward
// kinematics first if any previous modifier marked the pose dirty.
func (c *ModifierContext) WorldBone(name string) (BoneTransform, bool) {
	if c == nil || c.data == nil {
		return BoneTransform{}, false
	}
	idx, ok := c.data.boneIndex[name]
	if !ok || idx >= len(c.worldBones) {
		return BoneTransform{}, false
	}
	c.ensureWorld()
	return c.worldBones[idx], true
}

// MarkDirty marks cached world transforms out of date so forward kinematics
// recomputes before the next world query or skin matrix update.
func (c *ModifierContext) MarkDirty() {
	if c != nil {
		c.worldDirty = true
	}
}

func (c *ModifierContext) ensureWorld() {
	if c == nil || c.data == nil || !c.worldDirty {
		return
	}
	c.recomputeAllFK()
}

func (c *ModifierContext) recomputeAllFK() {
	for _, bi := range c.data.boneOrder {
		c.updateBoneFK(bi)
	}
	c.worldDirty = false
}

func (c *ModifierContext) updateBoneFK(bi int) {
	lb := c.posedBones[bi]
	var parent BoneTransform
	var pAff affine2D
	var pSin, pCos float32
	if pi := c.data.boneParent[bi]; pi >= 0 {
		parent = c.worldBones[pi]
		pAff = c.worldAffs[pi]
		pSin = c.worldSin[pi]
		pCos = c.worldCos[pi]
	} else {
		parent = c.root
		pAff = c.rootAff
		pSin = c.rootSin
		pCos = c.rootCos
	}
	wx := pAff.tx + pAff.a*lb.X + pAff.c*lb.Y
	wy := pAff.ty + pAff.b*lb.X + pAff.d*lb.Y
	rot := parent.Rotation + lb.Rotation
	if parent.ScaleX*parent.ScaleY < 0 {
		rot = parent.Rotation - lb.Rotation
	}
	wsx := parent.ScaleX * lb.ScaleX
	wsy := parent.ScaleY * lb.ScaleY
	c.worldBones[bi] = BoneTransform{
		X:        wx,
		Y:        wy,
		Rotation: rot,
		ScaleX:   wsx,
		ScaleY:   wsy,
	}
	var sin, cos float32
	if rot == parent.Rotation {
		sin, cos = pSin, pCos
	} else if rot == 0 {
		sin, cos = 0, 1
	} else {
		sn, cs := math.Sincos(float64(rot))
		sin, cos = float32(sn), float32(cs)
	}
	c.worldSin[bi] = sin
	c.worldCos[bi] = cos
	c.worldAffs[bi] = affine2D{
		a:  cos * wsx,
		b:  sin * wsx,
		c:  -sin * wsy,
		d:  cos * wsy,
		tx: wx,
		ty: wy,
	}
}

func (c *ModifierContext) parentWorld(bi int) BoneTransform {
	if pi := c.data.boneParent[bi]; pi >= 0 {
		return c.worldBones[pi]
	}
	return c.root
}

func (c *ModifierContext) resolveTarget(name string, targetBoneIdx int) (float32, float32, bool) {
	if name != "" && c.targets != nil {
		if pt, ok := c.targets[name]; ok {
			return pt.x, pt.y, true
		}
	}
	if targetBoneIdx >= 0 && targetBoneIdx < len(c.worldBones) {
		tb := c.worldBones[targetBoneIdx]
		return tb.X, tb.Y, true
	}
	return 0, 0, false
}

func (c *ModifierContext) resolveMix(name string, baseMix float32) float32 {
	m := baseMix
	if name != "" && c.mixes != nil {
		if ov, ok := c.mixes[name]; ok {
			m = ov
		}
	}
	if !finite(m) || m <= 0 {
		return 0
	}
	if m >= 1 {
		return 1
	}
	return m
}

func (c *ModifierContext) resolveCurve(name string, direct, compiled tween.Curve) tween.Curve {
	if name != "" && c.curves != nil {
		if ov, ok := c.curves[name]; ok && ov != nil {
			return ov
		}
	}
	if direct != nil {
		return direct
	}
	return compiled
}

// ModifierStack evaluates an ordered list of post-animation modifiers after
// animation sampling and before skin matrix computation.
type ModifierStack struct {
	data      *SkeletonData
	modifiers []Modifier
	byName    map[string]Modifier
	targets   map[string]targetPoint
	mixes     map[string]float32
	curves    map[string]tween.Curve
	rev       uint64
	ctx       ModifierContext
}

// NewModifierStack constructs a deterministic post-animation ModifierStack
// bound to data and containing modifiers in evaluation order.
func NewModifierStack(data *SkeletonData, modifiers ...Modifier) *ModifierStack {
	st := &ModifierStack{
		data: data,
	}
	if data != nil {
		_ = data.Compile()
	}
	for _, m := range modifiers {
		st.Add(m)
	}
	return st
}

// Add binds m to the stack's SkeletonData and appends it to the end of the stack.
func (st *ModifierStack) Add(m Modifier) {
	if st == nil || m == nil {
		return
	}
	if bm, ok := m.(bindableModifier); ok {
		if st.data != nil {
			bm.bind(st.data)
		}
		if name := bm.modifierName(); name != "" {
			if st.byName == nil {
				st.byName = make(map[string]Modifier)
			}
			st.byName[name] = m
		}
	}
	st.modifiers = append(st.modifiers, m)
	st.rev++
}

// Len returns the number of modifiers in the stack.
func (st *ModifierStack) Len() int {
	if st == nil {
		return 0
	}
	return len(st.modifiers)
}

// At returns the modifier at index i, or nil if out of range.
func (st *ModifierStack) At(i int) Modifier {
	if st == nil || i < 0 || i >= len(st.modifiers) {
		return nil
	}
	return st.modifiers[i]
}

// HasConstraint reports whether a named constraint exists in the stack.
func (st *ModifierStack) HasConstraint(name string) bool {
	if st == nil || name == "" {
		return false
	}
	_, ok := st.byName[name]
	return ok
}

// SetTarget assigns a runtime world-space target position to the named
// constraint, overriding any TargetBone configured on it. For a PathConstraint,
// x overrides the starting arc-length Position along the curve and y is ignored.
func (st *ModifierStack) SetTarget(name string, x, y float32) error {
	if st == nil || !st.HasConstraint(name) {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if !finite(x) || !finite(y) {
		return fmt.Errorf("skeletal: constraint %q target (%v, %v) is not finite", name, x, y)
	}
	if st.targets == nil {
		st.targets = make(map[string]targetPoint)
	}
	st.targets[name] = targetPoint{x: x, y: y}
	st.rev++
	return nil
}

// ClearTarget removes any runtime world-space target override for the named constraint.
func (st *ModifierStack) ClearTarget(name string) {
	if st == nil || st.targets == nil {
		return
	}
	if _, ok := st.targets[name]; ok {
		delete(st.targets, name)
		st.rev++
	}
}

// SetMix sets the runtime blend weight in [0, 1] for the named constraint.
func (st *ModifierStack) SetMix(name string, weight float32) error {
	if st == nil || !st.HasConstraint(name) {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if !finite(weight) || weight < 0 || weight > 1 {
		return fmt.Errorf("skeletal: constraint %q mix %v out of range [0, 1]", name, weight)
	}
	if st.mixes == nil {
		st.mixes = make(map[string]float32)
	}
	st.mixes[name] = weight
	st.rev++
	return nil
}

// SetCurve sets a runtime tween.Curve override for a named PathConstraint.
// Passing nil clears the override and reverts to the constraint's configured curve or points.
func (st *ModifierStack) SetCurve(name string, curve tween.Curve) error {
	if st == nil || !st.HasConstraint(name) {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if _, ok := st.byName[name].(*PathConstraint); !ok {
		return fmt.Errorf("skeletal: constraint %q is not a path constraint", name)
	}
	if curve == nil {
		delete(st.curves, name)
		st.rev++
		return nil
	}
	if st.curves == nil {
		st.curves = make(map[string]tween.Curve)
	}
	st.curves[name] = curve
	st.rev++
	return nil
}

// Reset clears temporal simulation state (such as SpringBone angular velocity
// and previous pivot tracking) on every modifier in the stack.
func (st *ModifierStack) Reset() {
	if st == nil {
		return
	}
	for _, m := range st.modifiers {
		if bm, ok := m.(bindableModifier); ok && m != nil {
			bm.reset()
		}
	}
	st.rev++
}

func (st *ModifierStack) bind(data *SkeletonData) {
	if st == nil {
		return
	}
	st.data = data
	st.byName = nil
	for _, m := range st.modifiers {
		if bm, ok := m.(bindableModifier); ok && m != nil {
			if data != nil {
				bm.bind(data)
			}
			if name := bm.modifierName(); name != "" {
				if st.byName == nil {
					st.byName = make(map[string]Modifier)
				}
				st.byName[name] = m
			}
		}
	}
	st.rev++
}

func (st *ModifierStack) apply(s *Skeleton, root BoneTransform, rootAff affine2D, rootSin, rootCos float32, dt time.Duration) {
	st.ctx = ModifierContext{
		data:       s.data,
		root:       root,
		rootAff:    rootAff,
		rootSin:    rootSin,
		rootCos:    rootCos,
		dt:         dt,
		posedBones: s.posedBones,
		worldBones: s.worldBones,
		worldAffs:  s.worldAffines,
		worldSin:   s.worldSin,
		worldCos:   s.worldCos,
		worldDirty: false,
		targets:    st.targets,
		mixes:      st.mixes,
		curves:     st.curves,
	}
	for _, m := range st.modifiers {
		if m == nil {
			continue
		}
		m.Apply(&st.ctx)
	}
	st.ctx.ensureWorld()
}

// TwoBoneIK analytically solves a two-bone 2D inverse kinematics chain
// (Root -> Mid -> Tip) using the law of cosines.
//
// If Tip is empty and Mid has a positive BoneData.Length, the virtual tip at
// local (Mid.Length, 0) is used as the end effector.
type TwoBoneIK struct {
	Name       string
	Root       string
	Mid        string
	Tip        string
	TargetBone string
	Bend       BendDirection
	Mix        float32
	Stretch    bool
	MaxStretch float32
	Softness   float32

	rootIdx    int
	midIdx     int
	tipIdx     int
	targetIdx  int
	stretchSeq []int // bones along (Root..Tip] whose local X,Y scale during stretch
	midLength  float32
	valid      bool
}

func (ik *TwoBoneIK) modifierName() string { return ik.Name }
func (ik *TwoBoneIK) reset()               {}

func (ik *TwoBoneIK) bind(data *SkeletonData) {
	ik.rootIdx, ik.midIdx, ik.tipIdx, ik.targetIdx = -1, -1, -1, -1
	ik.stretchSeq = nil
	ik.midLength = 0
	ik.valid = false
	if data == nil {
		return
	}
	r, okR := data.boneIndex[ik.Root]
	m, okM := data.boneIndex[ik.Mid]
	if !okR || !okM {
		return
	}
	upperPath, ok := boneChain(data, r, m)
	if !ok || len(upperPath) < 2 {
		return
	}
	t := -1
	var lowerPath []int
	if ik.Tip != "" {
		var okT bool
		t, okT = data.boneIndex[ik.Tip]
		if !okT {
			return
		}
		lowerPath, ok = boneChain(data, m, t)
		if !ok || len(lowerPath) < 2 {
			return
		}
		ik.stretchSeq = make([]int, 0, len(upperPath)-1+len(lowerPath)-1)
		ik.stretchSeq = append(ik.stretchSeq, upperPath[1:]...)
		ik.stretchSeq = append(ik.stretchSeq, lowerPath[1:]...)
	} else {
		if data.Bones[m].Length <= 0 {
			return
		}
		ik.midLength = data.Bones[m].Length
		ik.stretchSeq = append([]int(nil), upperPath[1:]...)
	}
	if ik.TargetBone != "" {
		if ti, ok := data.boneIndex[ik.TargetBone]; ok {
			ik.targetIdx = ti
		}
	}
	ik.rootIdx, ik.midIdx, ik.tipIdx = r, m, t
	ik.valid = true
}

// Apply solves two-bone IK for Root -> Mid -> Tip toward the active target.
func (ik *TwoBoneIK) Apply(ctx *ModifierContext) {
	if ik == nil || !ik.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(ik.Name, ik.Mix)
	if mix <= 0 {
		return
	}
	ctx.ensureWorld()
	tx, ty, ok := ctx.resolveTarget(ik.Name, ik.targetIdx)
	if !ok || !finite(tx) || !finite(ty) {
		return
	}

	rootPos := ctx.worldBones[ik.rootIdx]
	midPos := ctx.worldBones[ik.midIdx]
	var tipX, tipY float32
	if ik.tipIdx >= 0 {
		tipX = ctx.worldBones[ik.tipIdx].X
		tipY = ctx.worldBones[ik.tipIdx].Y
	} else {
		mAff := ctx.worldAffs[ik.midIdx]
		tipX = mAff.tx + mAff.a*ik.midLength
		tipY = mAff.ty + mAff.b*ik.midLength
	}

	ux := float64(midPos.X - rootPos.X)
	uy := float64(midPos.Y - rootPos.Y)
	lx := float64(tipX - midPos.X)
	ly := float64(tipY - midPos.Y)
	l1 := math.Hypot(ux, uy)
	l2 := math.Hypot(lx, ly)
	if l1 < constraintEps && l2 < constraintEps {
		return
	}

	dx := float64(tx - rootPos.X)
	dy := float64(ty - rootPos.Y)
	dist := math.Hypot(dx, dy)

	rootHand := float64(parentHandedness(ctx.parentWorld(ik.rootIdx)))
	midHand := float64(parentHandedness(ctx.parentWorld(ik.midIdx)))

	// Degenerate single-bone fallbacks.
	if l1 < constraintEps {
		dx2 := float64(tx - midPos.X)
		dy2 := float64(ty - midPos.Y)
		if math.Hypot(dx2, dy2) < constraintEps {
			return
		}
		curA := math.Atan2(ly, lx)
		wantA := math.Atan2(dy2, dx2)
		delta := float64(shortestAngleDelta(float32(curA), float32(wantA)))
		ctx.posedBones[ik.midIdx].Rotation += float32(midHand * delta * float64(mix))
		ctx.MarkDirty()
		return
	}
	if l2 < constraintEps {
		if dist < constraintEps {
			return
		}
		curA := math.Atan2(uy, ux)
		wantA := math.Atan2(dy, dx)
		delta := float64(shortestAngleDelta(float32(curA), float32(wantA)))
		ctx.posedBones[ik.rootIdx].Rotation += float32(rootHand * delta * float64(mix))
		ctx.MarkDirty()
		return
	}

	currUpperAngle := math.Atan2(uy, ux)
	currLowerAngle := math.Atan2(ly, lx)

	var dirAngle float64
	if dist < constraintEps {
		dirAngle = currUpperAngle
	} else {
		dirAngle = math.Atan2(dy, dx)
	}

	bendSign := 1.0
	if ik.Bend == CounterClockwise {
		bendSign = -1.0
	}
	// Flip bend direction when the chain's world space is reflected (FlipX or FlipY).
	effBend := bendSign * float64(boneHandedness(ctx.worldBones[ik.rootIdx]))

	minDist := math.Abs(l1 - l2)
	maxDist := l1 + l2
	d := dist
	if d < minDist {
		d = minDist
	}

	softness := float64(ik.Softness)
	if !finite(ik.Softness) || softness < 0 {
		softness = 0
	}
	softStart := maxDist
	if softness > 0 && maxDist > minDist+constraintEps {
		s := math.Min(softness, maxDist-minDist)
		softStart = maxDist - s
		if d > softStart {
			excess := d - softStart
			d = softStart + s*(1.0-math.Exp(-excess/s))
		}
	}
	if d > maxDist {
		d = maxDist
	}

	stretchFactor := 1.0
	if ik.Stretch && dist > softStart && d > constraintEps {
		stretchFactor = dist / d
		if finite(ik.MaxStretch) && ik.MaxStretch >= 1 && stretchFactor > float64(ik.MaxStretch) {
			stretchFactor = float64(ik.MaxStretch)
		}
	}

	var newUpperAngle, newLowerAngle float64
	switch {
	case d < constraintEps:
		// Equal bone lengths with target coincident with root: fold deterministically.
		newUpperAngle = dirAngle
		newLowerAngle = dirAngle + effBend*math.Pi
	case d <= minDist+1e-9:
		if l1 >= l2 {
			newUpperAngle = dirAngle
			newLowerAngle = dirAngle + effBend*math.Pi
		} else {
			newUpperAngle = dirAngle + effBend*math.Pi
			newLowerAngle = dirAngle
		}
	case d >= maxDist-1e-9:
		newUpperAngle = dirAngle
		newLowerAngle = dirAngle
	default:
		cosA := clampFloat64((l1*l1+d*d-l2*l2)/(2*l1*d), -1, 1)
		cosC := clampFloat64((l1*l1+l2*l2-d*d)/(2*l1*l2), -1, 1)
		angleA := math.Acos(cosA)
		exteriorBend := math.Pi - math.Acos(cosC)
		newUpperAngle = dirAngle - effBend*angleA
		newLowerAngle = newUpperAngle + effBend*exteriorBend
	}

	deltaRootWorld := float64(shortestAngleDelta(float32(currUpperAngle), float32(newUpperAngle)))
	deltaMidWorld := float64(shortestAngleDelta(float32(currLowerAngle+deltaRootWorld), float32(newLowerAngle)))

	m64 := float64(mix)
	ctx.posedBones[ik.rootIdx].Rotation += float32(rootHand * deltaRootWorld * m64)
	ctx.posedBones[ik.midIdx].Rotation += float32(midHand * deltaMidWorld * m64)

	if stretchFactor > 1.0+1e-7 {
		sf := float32(1.0 + (stretchFactor-1.0)*m64)
		for _, bi := range ik.stretchSeq {
			ctx.posedBones[bi].X *= sf
			ctx.posedBones[bi].Y *= sf
		}
		if ik.tipIdx < 0 {
			// Virtual tip from Mid.Length: scale Mid along its local X axis.
			ctx.posedBones[ik.midIdx].ScaleX *= sf
		}
	}
	ctx.MarkDirty()
}

type resolvedBoneLimit struct {
	has      bool
	minAngle float32
	maxAngle float32
}

// ChainIK solves an ancestor-to-descendant bone chain (Root .. Tip) using
// either FABRIK or CCD with optional per-bone local rotation limits relative
// to the bind pose.
type ChainIK struct {
	Name       string
	Root       string
	Tip        string
	TargetBone string
	Solver     IKSolver
	Iterations int
	Tolerance  float32
	Mix        float32
	Limits     []BoneAngleLimit

	chain      []int
	limits     []resolvedBoneLimit
	targetIdx  int
	pts        []vec2f
	lengths    []float32
	offsets    []float32
	beforeRots []float32
	valid      bool
}

type vec2f struct {
	x, y float32
}

func (c *ChainIK) modifierName() string { return c.Name }
func (c *ChainIK) reset()               {}

func (c *ChainIK) bind(data *SkeletonData) {
	c.chain = nil
	c.limits = nil
	c.targetIdx = -1
	c.pts = nil
	c.lengths = nil
	c.offsets = nil
	c.beforeRots = nil
	c.valid = false
	if data == nil {
		return
	}
	r, okR := data.boneIndex[c.Root]
	t, okT := data.boneIndex[c.Tip]
	if !okR || !okT {
		return
	}
	chain, ok := boneChain(data, r, t)
	if !ok || len(chain) < 2 {
		return
	}
	m := len(chain)
	c.chain = chain
	c.limits = make([]resolvedBoneLimit, m)
	for _, lim := range c.Limits {
		if !finite(lim.MinAngle) || !finite(lim.MaxAngle) || lim.MinAngle > lim.MaxAngle {
			continue
		}
		bi, ok := data.boneIndex[lim.Bone]
		if !ok {
			continue
		}
		for pos, ci := range chain[:m-1] {
			if ci == bi {
				c.limits[pos] = resolvedBoneLimit{
					has:      true,
					minAngle: lim.MinAngle,
					maxAngle: lim.MaxAngle,
				}
				break
			}
		}
	}
	if c.TargetBone != "" {
		if ti, ok := data.boneIndex[c.TargetBone]; ok {
			c.targetIdx = ti
		}
	}
	c.pts = make([]vec2f, m)
	c.lengths = make([]float32, m-1)
	c.offsets = make([]float32, m-1)
	c.beforeRots = make([]float32, m-1)
	c.valid = true
}

// Apply solves the chain toward its active world-space target.
func (c *ChainIK) Apply(ctx *ModifierContext) {
	if c == nil || !c.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(c.Name, c.Mix)
	if mix <= 0 {
		return
	}
	ctx.ensureWorld()
	tx, ty, ok := ctx.resolveTarget(c.Name, c.targetIdx)
	if !ok || !finite(tx) || !finite(ty) {
		return
	}

	iters := c.Iterations
	if iters <= 0 {
		iters = defaultChainIterations
	}
	tol := c.Tolerance
	if !finite(tol) || tol <= 0 {
		tol = defaultChainTolerance
	}

	m := len(c.chain)
	for k := range m - 1 {
		c.beforeRots[k] = ctx.posedBones[c.chain[k]].Rotation
	}

	// Enforce configured angle limits upfront so even a 0-move step stays in bounds.
	for k := range m - 1 {
		if c.limits[k].has {
			bi := c.chain[k]
			ctx.posedBones[bi].Rotation = clampRelativeAngle(
				ctx.posedBones[bi].Rotation,
				ctx.data.Bones[bi].Rotation,
				c.limits[k].minAngle,
				c.limits[k].maxAngle,
			)
		}
	}
	c.updateChainFK(ctx, 0)

	switch c.Solver {
	case CCD:
		c.applyCCD(ctx, tx, ty, iters, tol)
	default:
		c.applyFABRIK(ctx, tx, ty, iters, tol)
	}

	if mix < 1 {
		for k := range m - 1 {
			bi := c.chain[k]
			ctx.posedBones[bi].Rotation = lerpAngle(c.beforeRots[k], ctx.posedBones[bi].Rotation, mix)
		}
	}
	ctx.MarkDirty()
}

func (c *ChainIK) updateChainFK(ctx *ModifierContext, from int) {
	for k := from; k < len(c.chain); k++ {
		ctx.updateBoneFK(c.chain[k])
	}
}

func (c *ChainIK) nudgeCollinear(ctx *ModifierContext) bool {
	m := len(c.chain)
	bendIdx := -1
	var bendStep float32
	for k := 1; k < m-1; k++ {
		bi := c.chain[k]
		orig := ctx.posedBones[bi].Rotation
		for _, step := range [2]float32{0.05, -0.05} {
			cand := orig + step
			if c.limits[k].has {
				cand = clampRelativeAngle(cand, ctx.data.Bones[bi].Rotation, c.limits[k].minAngle, c.limits[k].maxAngle)
			}
			if math.Abs(float64(shortestAngleDelta(orig, cand))) >= 1e-4 {
				bendIdx = k
				bendStep = step
				break
			}
		}
		if bendIdx >= 0 {
			break
		}
	}
	if bendIdx < 0 {
		return false
	}
	// Nudge an ancestor joint opposite the hinge's allowed bend direction so the
	// hinge joint itself moves off the origin-to-target line (essential for FABRIK,
	// whose backward pass immediately replaces tip with target).
	moved := false
	for k := 0; k < bendIdx; k++ {
		bi := c.chain[k]
		orig := ctx.posedBones[bi].Rotation
		for _, step := range [2]float32{-bendStep, bendStep} {
			cand := orig + step
			if c.limits[k].has {
				cand = clampRelativeAngle(cand, ctx.data.Bones[bi].Rotation, c.limits[k].minAngle, c.limits[k].maxAngle)
			}
			if math.Abs(float64(shortestAngleDelta(orig, cand))) >= 1e-4 {
				ctx.posedBones[bi].Rotation = cand
				c.updateChainFK(ctx, k)
				moved = true
				break
			}
		}
		if moved {
			break
		}
	}
	bi := c.chain[bendIdx]
	orig := ctx.posedBones[bi].Rotation
	cand := orig + bendStep
	if c.limits[bendIdx].has {
		cand = clampRelativeAngle(cand, ctx.data.Bones[bi].Rotation, c.limits[bendIdx].minAngle, c.limits[bendIdx].maxAngle)
	}
	if math.Abs(float64(shortestAngleDelta(orig, cand))) >= 1e-4 {
		ctx.posedBones[bi].Rotation = cand
		c.updateChainFK(ctx, bendIdx)
		moved = true
	}
	return moved
}

func (c *ChainIK) applyCCD(ctx *ModifierContext, tx, ty float32, iters int, tol float32) {
	m := len(c.chain)
	tipIdx := c.chain[m-1]

	var totalLen float64
	for k := range m - 1 {
		p0 := ctx.worldBones[c.chain[k]]
		p1 := ctx.worldBones[c.chain[k+1]]
		totalLen += math.Hypot(float64(p1.X-p0.X), float64(p1.Y-p0.Y))
	}
	if totalLen < constraintEps {
		return
	}

	// Break collinearity singularity if target lies strictly inside reach on the chain line.
	if m >= 3 {
		rootPos := ctx.worldBones[c.chain[0]]
		tipPos := ctx.worldBones[tipIdx]
		distRoot := math.Hypot(float64(tx-rootPos.X), float64(ty-rootPos.Y))
		distTip := math.Hypot(float64(tx-tipPos.X), float64(ty-tipPos.Y))
		if distRoot < totalLen-1e-5 && distTip > float64(tol) && c.isCollinearWorld(ctx, tx, ty) {
			c.nudgeCollinear(ctx)
		}
	}

	tol64 := float64(tol)
	for range iters {
		tipPos := ctx.worldBones[tipIdx]
		if math.Hypot(float64(tx-tipPos.X), float64(ty-tipPos.Y)) <= tol64 {
			break
		}
		for k := m - 2; k >= 0; k-- {
			bi := c.chain[k]
			pivot := ctx.worldBones[bi]
			tipPos = ctx.worldBones[tipIdx]
			ex := float64(tipPos.X - pivot.X)
			ey := float64(tipPos.Y - pivot.Y)
			rx := float64(tx - pivot.X)
			ry := float64(ty - pivot.Y)
			if ex*ex+ey*ey < 1e-12 || rx*rx+ry*ry < 1e-12 {
				continue
			}
			deltaWorld := shortestAngleDelta(float32(math.Atan2(ey, ex)), float32(math.Atan2(ry, rx)))
			hand := parentHandedness(ctx.parentWorld(bi))
			newLocal := ctx.posedBones[bi].Rotation + hand*deltaWorld
			if c.limits[k].has {
				newLocal = clampRelativeAngle(newLocal, ctx.data.Bones[bi].Rotation, c.limits[k].minAngle, c.limits[k].maxAngle)
			}
			ctx.posedBones[bi].Rotation = newLocal
			c.updateChainFK(ctx, k)
			tipPos = ctx.worldBones[tipIdx]
			if math.Hypot(float64(tx-tipPos.X), float64(ty-tipPos.Y)) <= tol64 {
				return
			}
		}
	}
}

func (c *ChainIK) applyFABRIK(ctx *ModifierContext, tx, ty float32, iters int, tol float32) {
	m := len(c.chain)
	hasAnyLimit := false
	var totalLen float64
	for k := range m {
		wb := ctx.worldBones[c.chain[k]]
		c.pts[k] = vec2f{x: wb.X, y: wb.Y}
	}
	for k := range m - 1 {
		if c.limits[k].has {
			hasAnyLimit = true
		}
		dx := float64(c.pts[k+1].x - c.pts[k].x)
		dy := float64(c.pts[k+1].y - c.pts[k].y)
		l := math.Hypot(dx, dy)
		c.lengths[k] = float32(l)
		totalLen += l
		if l > constraintEps {
			segAngle := float32(math.Atan2(dy, dx))
			c.offsets[k] = shortestAngleDelta(ctx.worldBones[c.chain[k]].Rotation, segAngle)
		} else {
			c.offsets[k] = 0
		}
	}
	if totalLen < constraintEps {
		return
	}

	origin := c.pts[0]
	dxTarget := float64(tx - origin.x)
	dyTarget := float64(ty - origin.y)
	distTarget := math.Hypot(dxTarget, dyTarget)
	tol64 := float64(tol)

	// Fast straight stretch when unreachable and no angular limits constrain the chain.
	if !hasAnyLimit && distTarget >= totalLen {
		var dirAngle float64
		if distTarget > constraintEps {
			dirAngle = math.Atan2(dyTarget, dxTarget)
		} else {
			dirAngle = float64(ctx.worldBones[c.chain[0]].Rotation + c.offsets[0])
		}
		ux, uy := float32(math.Cos(dirAngle)), float32(math.Sin(dirAngle))
		c.pts[0] = origin
		for k := range m - 1 {
			c.pts[k+1] = vec2f{
				x: c.pts[k].x + ux*c.lengths[k],
				y: c.pts[k].y + uy*c.lengths[k],
			}
		}
		c.applyForwardPointsToBones(ctx)
		return
	}

	// Break collinearity singularity if target lies strictly inside reach on the chain line.
	if m >= 3 && distTarget < totalLen-1e-5 {
		tipDist := math.Hypot(float64(tx-c.pts[m-1].x), float64(ty-c.pts[m-1].y))
		if tipDist > tol64 && c.isCollinearWorld(ctx, tx, ty) {
			if c.nudgeCollinear(ctx) {
				for k := range m {
					wb := ctx.worldBones[c.chain[k]]
					c.pts[k] = vec2f{x: wb.X, y: wb.Y}
				}
			}
		}
	}

	for range iters {
		tipDist := math.Hypot(float64(tx-c.pts[m-1].x), float64(ty-c.pts[m-1].y))
		if tipDist <= tol64 {
			break
		}

		// Backward pass: pull tip to target and preserve exact segment lengths.
		c.pts[m-1] = vec2f{x: tx, y: ty}
		for k := m - 2; k >= 0; k-- {
			vx := float64(c.pts[k].x - c.pts[k+1].x)
			vy := float64(c.pts[k].y - c.pts[k+1].y)
			d := math.Hypot(vx, vy)
			if d < constraintEps {
				ang := float64(ctx.worldBones[c.chain[k]].Rotation + c.offsets[k])
				c.pts[k] = vec2f{
					x: c.pts[k+1].x - float32(math.Cos(ang))*c.lengths[k],
					y: c.pts[k+1].y - float32(math.Sin(ang))*c.lengths[k],
				}
			} else {
				scale := float64(c.lengths[k]) / d
				c.pts[k] = vec2f{
					x: c.pts[k+1].x + float32(vx*scale),
					y: c.pts[k+1].y + float32(vy*scale),
				}
			}
		}

		// Forward pass: re-anchor root and project each bone's angle limit directly.
		c.pts[0] = origin
		c.applyForwardPointsToBones(ctx)
	}
}

// applyForwardPointsToBones converts c.pts[k] -> c.pts[k+1] directions into
// clamped local rotations from root to tip and refreshes c.pts from FK so the
// next FABRIK iteration sees the exact clamped positions.
func (c *ChainIK) applyForwardPointsToBones(ctx *ModifierContext) {
	m := len(c.chain)
	for k := range m - 1 {
		bi := c.chain[k]
		if c.lengths[k] < constraintEps {
			ctx.updateBoneFK(bi)
			ctx.updateBoneFK(c.chain[k+1])
			c.pts[k+1] = vec2f{x: ctx.worldBones[c.chain[k+1]].X, y: ctx.worldBones[c.chain[k+1]].Y}
			continue
		}
		pCur := ctx.worldBones[bi]
		dx := float64(c.pts[k+1].x - pCur.X)
		dy := float64(c.pts[k+1].y - pCur.Y)
		if math.Hypot(dx, dy) < constraintEps {
			ctx.updateBoneFK(bi)
			ctx.updateBoneFK(c.chain[k+1])
			c.pts[k+1] = vec2f{x: ctx.worldBones[c.chain[k+1]].X, y: ctx.worldBones[c.chain[k+1]].Y}
			continue
		}
		wantSegAngle := float32(math.Atan2(dy, dx))
		wantWorldRot := wantSegAngle - c.offsets[k]
		parentW := ctx.parentWorld(bi)
		hand := parentHandedness(parentW)
		deltaWorld := shortestAngleDelta(pCur.Rotation, wantWorldRot)
		newLocal := ctx.posedBones[bi].Rotation + hand*deltaWorld
		if c.limits[k].has {
			newLocal = clampRelativeAngle(newLocal, ctx.data.Bones[bi].Rotation, c.limits[k].minAngle, c.limits[k].maxAngle)
		}
		ctx.posedBones[bi].Rotation = newLocal
		ctx.updateBoneFK(bi)
		ctx.updateBoneFK(c.chain[k+1])
		nextW := ctx.worldBones[c.chain[k+1]]
		c.pts[k+1] = vec2f{x: nextW.X, y: nextW.Y}
	}
}

func (c *ChainIK) isCollinearWorld(ctx *ModifierContext, tx, ty float32) bool {
	m := len(c.chain)
	origin := ctx.worldBones[c.chain[0]]
	var ax, ay float64
	for k := 1; k < m; k++ {
		p := ctx.worldBones[c.chain[k]]
		dx, dy := float64(p.X-origin.X), float64(p.Y-origin.Y)
		if l := math.Hypot(dx, dy); l > 1e-5 {
			ax, ay = dx/l, dy/l
			break
		}
	}
	if ax == 0 && ay == 0 {
		return false
	}
	onLine := func(px, py float32) bool {
		vx, vy := float64(px-origin.X), float64(py-origin.Y)
		cross := math.Abs(vx*ay - vy*ax)
		return cross <= 1e-3
	}
	if !onLine(tx, ty) {
		return false
	}
	for k := 1; k < m; k++ {
		p := ctx.worldBones[c.chain[k]]
		if !onLine(p.X, p.Y) {
			return false
		}
	}
	return true
}

// AimConstraint (LookAt) rotates a bone so its local aim axis (AxisX, AxisY)
// points toward a world-space target, optionally clamped within [MinAngle, MaxAngle]
// radians relative to bind pose and blended by Mix.
//
// When both AxisX and AxisY are 0, the aim axis defaults to +X (1, 0).
// When both MinAngle and MaxAngle are 0, rotation is unconstrained.
type AimConstraint struct {
	Name       string
	Bone       string
	TargetBone string
	AxisX      float32
	AxisY      float32
	MinAngle   float32
	MaxAngle   float32
	Mix        float32

	boneIdx   int
	targetIdx int
	ax, ay    float32
	valid     bool
}

func (a *AimConstraint) modifierName() string { return a.Name }
func (a *AimConstraint) reset()               {}

func (a *AimConstraint) bind(data *SkeletonData) {
	a.boneIdx = -1
	a.targetIdx = -1
	a.valid = false
	if data == nil {
		return
	}
	bi, ok := data.boneIndex[a.Bone]
	if !ok {
		return
	}
	ax, ay := a.AxisX, a.AxisY
	if !finite(ax) || !finite(ay) || (ax == 0 && ay == 0) {
		ax, ay = 1, 0
	}
	if l := float32(math.Hypot(float64(ax), float64(ay))); l > constraintEps {
		ax /= l
		ay /= l
	} else {
		ax, ay = 1, 0
	}
	if a.TargetBone != "" {
		if ti, ok := data.boneIndex[a.TargetBone]; ok {
			a.targetIdx = ti
		}
	}
	a.boneIdx = bi
	a.ax, a.ay = ax, ay
	a.valid = true
}

// Apply rotates Bone so its local aim axis tracks the active target.
func (a *AimConstraint) Apply(ctx *ModifierContext) {
	if a == nil || !a.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(a.Name, a.Mix)
	if mix <= 0 {
		return
	}
	ctx.ensureWorld()
	tx, ty, ok := ctx.resolveTarget(a.Name, a.targetIdx)
	if !ok || !finite(tx) || !finite(ty) {
		return
	}

	bw := ctx.worldBones[a.boneIdx]
	bAff := ctx.worldAffs[a.boneIdx]
	curX := float64(bAff.a*a.ax + bAff.c*a.ay)
	curY := float64(bAff.b*a.ax + bAff.d*a.ay)
	toX := float64(tx - bw.X)
	toY := float64(ty - bw.Y)
	if math.Hypot(curX, curY) < constraintEps || math.Hypot(toX, toY) < constraintEps {
		return
	}

	deltaWorld := shortestAngleDelta(float32(math.Atan2(curY, curX)), float32(math.Atan2(toY, toX)))
	hand := parentHandedness(ctx.parentWorld(a.boneIdx))
	curLocal := ctx.posedBones[a.boneIdx].Rotation
	targetLocal := curLocal + hand*deltaWorld
	if hasAngleLimits(a.MinAngle, a.MaxAngle) {
		targetLocal = clampRelativeAngle(targetLocal, ctx.data.Bones[a.boneIdx].Rotation, a.MinAngle, a.MaxAngle)
	}
	ctx.posedBones[a.boneIdx].Rotation = lerpAngle(curLocal, targetLocal, mix)
	ctx.MarkDirty()
}

// TransformConstraint blends Bone's world translation, rotation, and scale
// toward TargetBone (and/or a runtime target set by SetConstraintTarget),
// applying optional offsets and per-channel mix weights scaled by Mix.
type TransformConstraint struct {
	Name           string
	Bone           string
	TargetBone     string
	OffsetX        float32
	OffsetY        float32
	OffsetRotation float32
	OffsetScaleX   float32
	OffsetScaleY   float32
	TranslateMix   float32
	RotateMix      float32
	ScaleMix       float32
	Mix            float32

	boneIdx   int
	targetIdx int
	valid     bool
}

func (tc *TransformConstraint) modifierName() string { return tc.Name }
func (tc *TransformConstraint) reset()               {}

func (tc *TransformConstraint) bind(data *SkeletonData) {
	tc.boneIdx = -1
	tc.targetIdx = -1
	tc.valid = false
	if data == nil {
		return
	}
	bi, ok := data.boneIndex[tc.Bone]
	if !ok {
		return
	}
	if tc.TargetBone != "" {
		if ti, ok := data.boneIndex[tc.TargetBone]; ok {
			tc.targetIdx = ti
		}
	}
	tc.boneIdx = bi
	tc.valid = true
}

// Apply mixes Bone toward TargetBone and/or the runtime target.
func (tc *TransformConstraint) Apply(ctx *ModifierContext) {
	if tc == nil || !tc.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(tc.Name, tc.Mix)
	if mix <= 0 {
		return
	}
	ctx.ensureWorld()

	hasRuntimeTarget := false
	var rtx, rty float32
	if tc.Name != "" && ctx.targets != nil {
		if pt, ok := ctx.targets[tc.Name]; ok {
			rtx, rty, hasRuntimeTarget = pt.x, pt.y, true
		}
	}
	if tc.targetIdx < 0 && !hasRuntimeTarget {
		return
	}

	curWorld := ctx.worldBones[tc.boneIdx]
	tw := curWorld
	var tAff affine2D
	if tc.targetIdx >= 0 {
		tw = ctx.worldBones[tc.targetIdx]
		tAff = ctx.worldAffs[tc.targetIdx]
	} else {
		tAff = affine2D{a: 1, d: 1, tx: rtx, ty: rty}
	}
	if hasRuntimeTarget {
		tw.X, tw.Y = rtx, rty
		tAff.tx, tAff.ty = rtx, rty
	}

	wantX := tAff.tx + tAff.a*tc.OffsetX + tAff.c*tc.OffsetY
	wantY := tAff.ty + tAff.b*tc.OffsetX + tAff.d*tc.OffsetY
	wantRot := tw.Rotation + boneHandedness(tw)*tc.OffsetRotation
	wantSX := tw.ScaleX + tc.OffsetScaleX
	if tw.ScaleX < 0 {
		wantSX = tw.ScaleX - tc.OffsetScaleX
	}
	wantSY := tw.ScaleY + tc.OffsetScaleY
	if tw.ScaleY < 0 {
		wantSY = tw.ScaleY - tc.OffsetScaleY
	}

	tm := clamp01(tc.TranslateMix) * mix
	rm := clamp01(tc.RotateMix) * mix
	sm := clamp01(tc.ScaleMix) * mix

	pWorld := ctx.parentWorld(tc.boneIdx)
	changed := false

	if tm > 0 {
		wx := lerp(curWorld.X, wantX, tm)
		wy := lerp(curWorld.Y, wantY, tm)
		if pWorld.ScaleX != 0 && pWorld.ScaleY != 0 {
			invP := invertBoneAffine(pWorld)
			ctx.posedBones[tc.boneIdx].X = invP.a*wx + invP.c*wy + invP.tx
			ctx.posedBones[tc.boneIdx].Y = invP.b*wx + invP.d*wy + invP.ty
			changed = true
		}
	}
	if rm > 0 {
		deltaWorld := shortestAngleDelta(curWorld.Rotation, wantRot) * rm
		ctx.posedBones[tc.boneIdx].Rotation += parentHandedness(pWorld) * deltaWorld
		changed = true
	}
	if sm > 0 {
		wsx := lerp(curWorld.ScaleX, wantSX, sm)
		wsy := lerp(curWorld.ScaleY, wantSY, sm)
		if pWorld.ScaleX != 0 {
			ctx.posedBones[tc.boneIdx].ScaleX = wsx / pWorld.ScaleX
			changed = true
		}
		if pWorld.ScaleY != 0 {
			ctx.posedBones[tc.boneIdx].ScaleY = wsy / pWorld.ScaleY
			changed = true
		}
	}
	if changed {
		ctx.MarkDirty()
	}
}

// PathConstraint places and orients an ordered slice of bones along a
// tween.Curve (either supplied directly via Curve / SetConstraintCurve, or
// constructed from YAML-authored Points with Closed and Smooth).
//
// When WorldSpace is false (the default), curve coordinates are interpreted in
// the skeleton's local space and transformed by the skeleton's root transform.
// When WorldSpace is true, curve coordinates are interpreted in drawing world
// space directly.
type PathConstraint struct {
	Name           string
	Bones          []string
	Curve          tween.Curve
	Points         []float32
	Closed         bool
	Smooth         bool
	WorldSpace     bool
	Position       float32
	Spacing        float32
	OffsetRotation float32
	TranslateMix   float32
	RotateMix      float32
	Mix            float32

	boneIndices   []int
	compiledCurve tween.Curve
	origWorld     []BoneTransform
	samplePos     []vec2f
	sampleTan     []vec2f
	segLens       []float32
	valid         bool
}

func (pc *PathConstraint) modifierName() string { return pc.Name }
func (pc *PathConstraint) reset()               {}

func (pc *PathConstraint) bind(data *SkeletonData) {
	pc.boneIndices = nil
	pc.compiledCurve = nil
	pc.origWorld = nil
	pc.samplePos = nil
	pc.sampleTan = nil
	pc.segLens = nil
	pc.valid = false
	if data == nil || len(pc.Bones) == 0 {
		return
	}
	indices := make([]int, 0, len(pc.Bones))
	for _, bName := range pc.Bones {
		bi, ok := data.boneIndex[bName]
		if !ok {
			return
		}
		indices = append(indices, bi)
	}
	if len(pc.Points) >= 4 && len(pc.Points)%2 == 0 {
		pts := make([]core.Point, len(pc.Points)/2)
		for i := range pts {
			pts[i] = core.Point{
				X: core.Points(pc.Points[2*i]),
				Y: core.Points(pc.Points[2*i+1]),
			}
		}
		if pc.Smooth {
			pc.compiledCurve = tween.NewCatmullRom(pts, pc.Closed)
		} else {
			pc.compiledCurve = tween.Polyline(pts, pc.Closed)
		}
	}
	pc.boneIndices = indices
	pc.origWorld = make([]BoneTransform, len(indices))
	pc.samplePos = make([]vec2f, len(indices))
	pc.sampleTan = make([]vec2f, len(indices))
	pc.segLens = make([]float32, len(indices))
	pc.valid = true
}

// Apply places and orients Bones along the active tween.Curve.
func (pc *PathConstraint) Apply(ctx *ModifierContext) {
	if pc == nil || !pc.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(pc.Name, pc.Mix)
	if mix <= 0 {
		return
	}
	curve := ctx.resolveCurve(pc.Name, pc.Curve, pc.compiledCurve)
	if curve == nil {
		return
	}
	curveLen := curve.Length()
	if !finite(curveLen) || curveLen <= constraintEps {
		return
	}

	ctx.ensureWorld()
	n := len(pc.boneIndices)

	// Precompute natural bone spacings in the curve's coordinate space before moving any bones.
	hasInvRoot := !pc.WorldSpace && ctx.root.ScaleX != 0 && ctx.root.ScaleY != 0
	var invRoot affine2D
	if hasInvRoot {
		invRoot = invertBoneAffine(ctx.root)
	}
	for i := range n - 1 {
		if finite(pc.Spacing) && pc.Spacing > 0 {
			pc.segLens[i] = pc.Spacing
			continue
		}
		bi := pc.boneIndices[i]
		nextBi := pc.boneIndices[i+1]
		var seg float32
		if ctx.data.boneParent[nextBi] == bi {
			p0 := ctx.worldBones[bi]
			p1 := ctx.worldBones[nextBi]
			dx, dy := p1.X-p0.X, p1.Y-p0.Y
			if hasInvRoot {
				lx := invRoot.a*dx + invRoot.c*dy
				ly := invRoot.b*dx + invRoot.d*dy
				seg = float32(math.Hypot(float64(lx), float64(ly)))
			} else {
				seg = float32(math.Hypot(float64(dx), float64(dy)))
			}
		}
		if seg <= constraintEps && ctx.data.Bones[bi].Length > 0 {
			bAff := ctx.worldAffs[bi]
			if hasInvRoot {
				lx := invRoot.a*bAff.a + invRoot.c*bAff.b
				ly := invRoot.b*bAff.a + invRoot.d*bAff.b
				seg = ctx.data.Bones[bi].Length * float32(math.Hypot(float64(lx), float64(ly)))
			} else {
				seg = ctx.data.Bones[bi].Length * float32(math.Hypot(float64(bAff.a), float64(bAff.b)))
			}
		}
		if seg <= constraintEps {
			seg = curveLen / float32(max(1, n-1))
		}
		pc.segLens[i] = seg
	}

	// Allow runtime SetConstraintTarget(name, pos, _) to override starting Position when set.
	startPos := pc.Position
	if pc.Name != "" && ctx.targets != nil {
		if pt, ok := ctx.targets[pc.Name]; ok && finite(pt.x) {
			startPos = pt.x
		}
	}
	if !finite(startPos) {
		startPos = 0
	}

	closed := curve.Closed()
	sampleAt := func(dist float32) (vec2f, vec2f) {
		var p, t core.Point
		switch {
		case closed:
			d := float32(math.Mod(float64(dist), float64(curveLen)))
			if d < 0 {
				d += curveLen
			}
			p = curve.PointAtDistance(d)
			t = curve.TangentAtDistance(d)
		case dist < 0:
			p0 := curve.PointAtDistance(0)
			t = curve.TangentAtDistance(0)
			p = core.Point{
				X: p0.X + core.Points(float32(t.X)*dist),
				Y: p0.Y + core.Points(float32(t.Y)*dist),
			}
		case dist > curveLen:
			p1 := curve.PointAtDistance(curveLen)
			t = curve.TangentAtDistance(curveLen)
			ext := dist - curveLen
			p = core.Point{
				X: p1.X + core.Points(float32(t.X)*ext),
				Y: p1.Y + core.Points(float32(t.Y)*ext),
			}
		default:
			p = curve.PointAtDistance(dist)
			t = curve.TangentAtDistance(dist)
		}
		px, py := float32(p.X), float32(p.Y)
		tx, ty := float32(t.X), float32(t.Y)
		if !pc.WorldSpace {
			ra := ctx.rootAff
			wpx := ra.tx + ra.a*px + ra.c*py
			wpy := ra.ty + ra.b*px + ra.d*py
			wtx := ra.a*tx + ra.c*ty
			wty := ra.b*tx + ra.d*ty
			px, py = wpx, wpy
			tx, ty = wtx, wty
		}
		return vec2f{x: px, y: py}, vec2f{x: tx, y: ty}
	}

	dist := startPos
	for i := range n {
		pc.samplePos[i], pc.sampleTan[i] = sampleAt(dist)
		if i < n-1 {
			dist += pc.segLens[i]
		}
	}

	tm := clamp01(pc.TranslateMix) * mix
	rm := clamp01(pc.RotateMix) * mix
	if tm <= 0 && rm <= 0 {
		return
	}

	for i, bi := range pc.boneIndices {
		pc.origWorld[i] = ctx.worldBones[bi]
	}

	for i, bi := range pc.boneIndices {
		if i > 0 && ctx.data.boneParent[bi] != pc.boneIndices[i-1] {
			ctx.recomputeAllFK()
		} else {
			ctx.updateBoneFK(bi)
		}
		origW := pc.origWorld[i]
		curW := ctx.worldBones[bi]
		pW := ctx.parentWorld(bi)

		if tm > 0 && pW.ScaleX != 0 && pW.ScaleY != 0 {
			wx := lerp(origW.X, pc.samplePos[i].x, tm)
			wy := lerp(origW.Y, pc.samplePos[i].y, tm)
			invP := invertBoneAffine(pW)
			ctx.posedBones[bi].X = invP.a*wx + invP.c*wy + invP.tx
			ctx.posedBones[bi].Y = invP.b*wx + invP.d*wy + invP.ty
		}
		if rm > 0 {
			var dirX, dirY float64
			if i+1 < n {
				dirX = float64(pc.samplePos[i+1].x - pc.samplePos[i].x)
				dirY = float64(pc.samplePos[i+1].y - pc.samplePos[i].y)
			}
			if math.Hypot(dirX, dirY) < constraintEps {
				dirX = float64(pc.sampleTan[i].x)
				dirY = float64(pc.sampleTan[i].y)
			}
			if math.Hypot(dirX, dirY) >= constraintEps {
				wantAngle := float32(math.Atan2(dirY, dirX)) + boneHandedness(curW)*pc.OffsetRotation
				if curW.ScaleX < 0 {
					wantAngle -= float32(math.Pi)
				}
				blendedWorldRot := lerpAngle(origW.Rotation, wantAngle, rm)
				deltaWorld := shortestAngleDelta(curW.Rotation, blendedWorldRot)
				ctx.posedBones[bi].Rotation += parentHandedness(pW) * deltaWorld
			}
		}
		ctx.updateBoneFK(bi)
	}
	ctx.MarkDirty()
}

// SpringBone simulates a fixed-step damped 2D angular spring on Bone reacting
// to parent linear acceleration, parent rotation, and world gravity, with
// optional angular clamps relative to the animated pose.
//
// Simulation advances deterministically during Skeleton.Update(dt) using
// unconditionally stable implicit Euler substeps and resets cleanly on
// Skeleton.ResetToBindPose(). Calling Skeleton.UpdateWorldTransforms() applies
// the current spring displacement without advancing the clock.
type SpringBone struct {
	Name      string
	Bone      string
	AxisX     float32
	AxisY     float32
	Length    float32
	Stiffness float32
	Damping   float32
	GravityX  float32
	GravityY  float32
	Inertia   float32
	MinAngle  float32
	MaxAngle  float32
	Mix       float32

	boneIdx       int
	ax, ay        float32
	effLength     float32
	valid         bool
	initialized   bool
	angle         float64
	angVel        float64
	prevX, prevY  float64
	prevVX        float64
	prevVY        float64
	prevBaseAngle float64
}

func (sb *SpringBone) modifierName() string { return sb.Name }

func (sb *SpringBone) reset() {
	sb.initialized = false
	sb.angle = 0
	sb.angVel = 0
	sb.prevX, sb.prevY = 0, 0
	sb.prevVX, sb.prevVY = 0, 0
	sb.prevBaseAngle = 0
}

func (sb *SpringBone) bind(data *SkeletonData) {
	sb.boneIdx = -1
	sb.valid = false
	sb.reset()
	if data == nil {
		return
	}
	bi, ok := data.boneIndex[sb.Bone]
	if !ok {
		return
	}
	ax, ay := sb.AxisX, sb.AxisY
	if !finite(ax) || !finite(ay) || (ax == 0 && ay == 0) {
		ax, ay = 1, 0
	}
	if l := float32(math.Hypot(float64(ax), float64(ay))); l > constraintEps {
		ax /= l
		ay /= l
	} else {
		ax, ay = 1, 0
	}

	effLen := sb.Length
	if !finite(effLen) || effLen <= 0 {
		if data.Bones[bi].Length > 0 {
			effLen = data.Bones[bi].Length
		} else {
			for ci, pi := range data.boneParent {
				if pi == bi {
					d := float32(math.Hypot(float64(data.Bones[ci].X), float64(data.Bones[ci].Y)))
					if d > constraintEps {
						effLen = d
						break
					}
				}
			}
		}
	}
	if effLen <= constraintEps {
		effLen = defaultSpringFallbackLength
	}

	sb.boneIdx = bi
	sb.ax, sb.ay = ax, ay
	sb.effLength = effLen
	sb.valid = true
}

// Apply advances the angular spring when ctx.DeltaTime() > 0 and applies the
// spring's angular displacement to Bone.
func (sb *SpringBone) Apply(ctx *ModifierContext) {
	if sb == nil || !sb.valid || ctx == nil {
		return
	}
	mix := ctx.resolveMix(sb.Name, sb.Mix)
	ctx.ensureWorld()

	bw := ctx.worldBones[sb.boneIdx]
	bAff := ctx.worldAffs[sb.boneIdx]
	dirX := float64(bAff.a*sb.ax + bAff.c*sb.ay)
	dirY := float64(bAff.b*sb.ax + bAff.d*sb.ay)
	dirLen := math.Hypot(dirX, dirY)
	if dirLen < constraintEps {
		dirX, dirY, dirLen = 1, 0, 1
	}
	baseAngle := math.Atan2(dirY, dirX)
	posX, posY := float64(bw.X), float64(bw.Y)

	if mix <= 0 {
		// Clear stale kinematics so fading Mix back up after movement never injects a velocity spike.
		sb.initialized = false
		sb.angle = 0
		sb.angVel = 0
		sb.prevX, sb.prevY = posX, posY
		sb.prevVX, sb.prevVY = 0, 0
		sb.prevBaseAngle = baseAngle
		return
	}

	hand := parentHandedness(ctx.parentWorld(sb.boneIdx))
	rawDtSec := ctx.dt.Seconds()
	if !math.IsNaN(rawDtSec) && !math.IsInf(rawDtSec, 0) && rawDtSec > 0 {
		firstStep := !sb.initialized
		if firstStep {
			sb.prevX, sb.prevY = posX, posY
			sb.prevVX, sb.prevVY = 0, 0
			sb.prevBaseAngle = baseAngle
			sb.angle = 0
			sb.angVel = 0
			sb.initialized = true
		}

		dtSec := rawDtSec
		maxDt := float64(maxSpringSubsteps) * springFixedStepSeconds
		if dtSec > maxDt {
			dtSec = maxDt
		}
		steps := int(math.Ceil(dtSec / springFixedStepSeconds))
		if steps < 1 {
			steps = 1
		}
		if steps > maxSpringSubsteps {
			steps = maxSpringSubsteps
		}
		h := dtSec / float64(steps)

		var vx, vy, accX, accY float64
		if !firstStep {
			// Compute pivot linear velocity and acceleration using unclamped rawDtSec so
			// frame hitches do not artificially amplify acceleration.
			vx = (posX - sb.prevX) / rawDtSec
			vy = (posY - sb.prevY) / rawDtSec
			accX = (vx - sb.prevVX) / rawDtSec
			accY = (vy - sb.prevVY) / rawDtSec

			// Carry parent angular motion as an inertial lag on the spring angle.
			deltaBase := float64(shortestAngleDelta(float32(sb.prevBaseAngle), float32(baseAngle)))
			sb.angle -= deltaBase
		}

		k := float64(sb.Stiffness)
		if !finite(sb.Stiffness) || k < 0 {
			k = 0
		}
		c := float64(sb.Damping)
		if !finite(sb.Damping) || c < 0 {
			c = 0
		}
		inertia := float64(sb.Inertia)
		if !finite(sb.Inertia) || inertia < 0 {
			inertia = 0
		}
		gx, gy := float64(sb.GravityX), float64(sb.GravityY)
		if !finite(sb.GravityX) {
			gx = 0
		}
		if !finite(sb.GravityY) {
			gy = 0
		}

		extX := gx - inertia*accX
		extY := gy - inertia*accY
		lever := float64(sb.effLength) * dirLen
		if lever < constraintEps {
			lever = float64(sb.effLength)
		}

		hasLimits := hasAngleLimits(sb.MinAngle, sb.MaxAngle)
		minA, maxA := float64(sb.MinAngle), float64(sb.MaxAngle)
		if hand < 0 {
			minA, maxA = -maxA, -minA
		}
		denom := 1.0 + h*c + h*h*k

		for range steps {
			phi := baseAngle + sb.angle
			// Tangential unit vector in clockwise screen rotation direction: (-sin(phi), cos(phi)).
			sinP, cosP := math.Sincos(phi)
			aTang := extX*(-sinP) + extY*cosP
			alphaExt := aTang / lever

			// Unconditionally stable implicit Euler update for theta'' + c*theta' + k*theta = alphaExt.
			sb.angVel = (sb.angVel + h*(alphaExt-k*sb.angle)) / denom
			sb.angle += h * sb.angVel

			if hasLimits {
				if sb.angle < minA {
					sb.angle = minA
					if sb.angVel < 0 {
						sb.angVel = 0
					}
				} else if sb.angle > maxA {
					sb.angle = maxA
					if sb.angVel > 0 {
						sb.angVel = 0
					}
				}
			} else if sb.angle > math.Pi || sb.angle < -math.Pi {
				sb.angle = math.Remainder(sb.angle, 2*math.Pi)
			}
		}

		sb.prevX, sb.prevY = posX, posY
		sb.prevVX, sb.prevVY = vx, vy
		sb.prevBaseAngle = baseAngle
	}

	if sb.angle != 0 {
		ctx.posedBones[sb.boneIdx].Rotation += hand * float32(sb.angle) * mix
		ctx.MarkDirty()
	}
}

func parentHandedness(parent BoneTransform) float32 {
	if parent.ScaleX*parent.ScaleY < 0 {
		return -1
	}
	return 1
}

func boneHandedness(b BoneTransform) float32 {
	if b.ScaleX*b.ScaleY < 0 {
		return -1
	}
	return 1
}

func clamp01(v float32) float32 {
	if !finite(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func finiteTransform(tr BoneTransform) bool {
	return finite(tr.X) && finite(tr.Y) && finite(tr.Rotation) && finite(tr.ScaleX) && finite(tr.ScaleY)
}

func hasAngleLimits(minA, maxA float32) bool {
	return finite(minA) && finite(maxA) && (minA != 0 || maxA != 0) && minA <= maxA
}

// clampRelativeAngle clamps rot into [bindRot+minA, bindRot+maxA] choosing the
// angularly nearest boundary across the circle so there is no discontinuity
// inside the allowed arc.
func clampRelativeAngle(rot, bindRot, minA, maxA float32) float32 {
	if maxA-minA >= float32(2*math.Pi) {
		return rot
	}
	mid := 0.5 * (minA + maxA)
	half := 0.5 * (maxA - minA)
	d := shortestAngleDelta(bindRot+mid, rot)
	if d < -half {
		d = -half
	} else if d > half {
		d = half
	}
	return bindRot + mid + d
}

// boneChain returns the inclusive bone index path [rootIdx, ..., tipIdx], or
// (nil, false) when tipIdx is not a strict descendant of rootIdx.
func boneChain(data *SkeletonData, rootIdx, tipIdx int) ([]int, bool) {
	if data == nil || rootIdx < 0 || tipIdx < 0 || rootIdx == tipIdx ||
		rootIdx >= len(data.boneParent) || tipIdx >= len(data.boneParent) {
		return nil, false
	}
	var rev []int
	cur := tipIdx
	for steps := 0; cur >= 0 && steps <= len(data.boneParent); steps++ {
		rev = append(rev, cur)
		if cur == rootIdx {
			slices.Reverse(rev)
			return rev, true
		}
		cur = data.boneParent[cur]
	}
	return nil, false
}
