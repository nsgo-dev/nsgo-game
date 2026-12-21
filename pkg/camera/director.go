package camera

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

type vcamEntry struct {
	vcam     *VirtualCamera
	priority int
}

// Director arbitrates between registered VirtualCameras by priority and Solo state, blends smoothly between camera changes (including mid-blend interruptions), applies Confiner3D or 2D Bounds, and adds noise-based Impulse shake scaled by reduced-motion accessibility settings.
type Director struct {
	// Camera3D is the real 3D camera written by Step when driving 3D virtual cameras.
	Camera3D *scene3d.Camera
	// Camera2D is the real 2D camera written by Step when driving 2D virtual cameras.
	Camera2D *tilemap.Camera

	// DefaultBlend is used whenever no per-pair BlendOverride matches.
	DefaultBlend BlendDef
	// Confiner3D optionally confines the blended 3D pose before impulse shake is applied.
	Confiner3D *Confiner3D
	// Bounds2D optionally clamps the blended 2D pose when the active pose sets no Bounds.
	Bounds2D *core.Bounds

	// Assist, Scope, and ReduceMotion control accessibility impulse scaling.
	// When reduced motion is active (via ReduceMotion, Assist.ReduceMotion(), or Scope.Env().ReduceMotion()),
	// impulse amplitudes are multiplied by ReducedMotionImpulseScale (0 by default).
	Assist                    *a11y.Assist
	Scope                     *core.Scope
	ReduceMotion              bool
	ReducedMotionImpulseScale float32

	// ImpulseGain scales all impulse shake amplitudes (defaults to 1 when 0; negative disables impulses).
	ImpulseGain float32

	// OnActiveChanged is called whenever the active winning VirtualCamera changes.
	OnActiveChanged func(prev, next *VirtualCamera)

	entries   []vcamEntry
	overrides []BlendOverride
	solo      *VirtualCamera
	active    *VirtualCamera

	blending      bool
	blendDef      BlendDef
	blendElapsed  time.Duration
	blendFrom3D   scene3d.Camera
	blendFrom2D   Pose2D
	hasUnshaken3D bool
	hasUnshaken2D bool
	unshaken3D    scene3d.Camera
	unshaken2D    Pose2D

	impulses   []activeImpulse
	impPosOff  math3d.Vec3
	impRotOff  math3d.Vec3
	final3D    scene3d.Camera
	final2D    Pose2D
	hasFinal3D bool
	hasFinal2D bool
}

// NewDirector3D creates a Director driving cam with DefaultBlend (300ms ease-in-out).
func NewDirector3D(cam *scene3d.Camera) *Director {
	d := &Director{
		Camera3D:     cam,
		DefaultBlend: DefaultBlend(),
		ImpulseGain:  1,
	}
	if cam != nil {
		d.unshaken3D = *cam
		d.final3D = *cam
		d.hasUnshaken3D = true
		d.hasFinal3D = true
	}
	return d
}

// NewDirector2D creates a Director driving cam with DefaultBlend (300ms ease-in-out).
func NewDirector2D(cam *tilemap.Camera) *Director {
	d := &Director{
		Camera2D:     cam,
		DefaultBlend: DefaultBlend(),
		ImpulseGain:  1,
	}
	if cam != nil {
		p := pose2DFromCamera(cam)
		d.unshaken2D = p
		d.final2D = p
		d.hasUnshaken2D = true
		d.hasFinal2D = true
	}
	return d
}

// Add registers vcam with priority (or updates its priority if already registered).
func (d *Director) Add(vcam *VirtualCamera, priority int) {
	if d == nil || vcam == nil {
		return
	}
	for i := range d.entries {
		if d.entries[i].vcam == vcam {
			d.entries[i].priority = priority
			d.arbitrate()
			return
		}
	}
	d.entries = append(d.entries, vcamEntry{vcam: vcam, priority: priority})
	d.arbitrate()
}

// Remove unregisters vcam from d. If vcam was soloed, solo is cleared.
func (d *Director) Remove(vcam *VirtualCamera) {
	if d == nil || vcam == nil {
		return
	}
	if d.solo == vcam {
		d.solo = nil
	}
	for i := range d.entries {
		if d.entries[i].vcam == vcam {
			d.entries = append(d.entries[:i], d.entries[i+1:]...)
			break
		}
	}
	d.arbitrate()
}

// SetPriority updates vcam's priority. No-op if vcam is not registered.
func (d *Director) SetPriority(vcam *VirtualCamera, priority int) {
	if d == nil || vcam == nil {
		return
	}
	for i := range d.entries {
		if d.entries[i].vcam == vcam {
			d.entries[i].priority = priority
			d.arbitrate()
			return
		}
	}
}

// Priority returns vcam's registered priority and whether it is registered.
func (d *Director) Priority(vcam *VirtualCamera) (int, bool) {
	if d == nil || vcam == nil {
		return 0, false
	}
	for i := range d.entries {
		if d.entries[i].vcam == vcam {
			return d.entries[i].priority, true
		}
	}
	return 0, false
}

// Solo forces vcam to be the active virtual camera regardless of priority or enabled state.
// Pass nil to clear solo and resume priority arbitration. If vcam is non-nil and not yet registered, it is added with priority 0.
func (d *Director) Solo(vcam *VirtualCamera) {
	if d == nil {
		return
	}
	if vcam != nil && !d.contains(vcam) {
		d.entries = append(d.entries, vcamEntry{vcam: vcam, priority: 0})
	}
	d.solo = vcam
	d.arbitrate()
}

// Soloed returns the currently soloed virtual camera, or nil.
func (d *Director) Soloed() *VirtualCamera {
	if d == nil {
		return nil
	}
	return d.solo
}

func (d *Director) contains(vcam *VirtualCamera) bool {
	for i := range d.entries {
		if d.entries[i].vcam == vcam {
			return true
		}
	}
	return false
}

// Active returns the currently winning virtual camera (respecting Solo, Enabled, and priority).
func (d *Director) Active() *VirtualCamera {
	if d == nil {
		return nil
	}
	winner := d.pickWinner()
	if winner != d.active {
		d.arbitrate()
	}
	return d.active
}

// NextActive returns the highest-priority enabled virtual camera other than exclude (ignoring Solo if exclude is soloed), or nil when none qualifies.
func (d *Director) NextActive(exclude *VirtualCamera) *VirtualCamera {
	if d == nil {
		return nil
	}
	if d.solo != nil && d.solo != exclude {
		return d.solo
	}
	var best *VirtualCamera
	bestPri := 0
	for i := range d.entries {
		e := d.entries[i]
		if e.vcam == nil || e.vcam == exclude || !e.vcam.Enabled() {
			continue
		}
		if best == nil || e.priority > bestPri {
			best = e.vcam
			bestPri = e.priority
		}
	}
	return best
}

// Blending reports whether a transition blend is currently in progress.
func (d *Director) Blending() bool {
	return d != nil && d.blending
}

// BlendProgress returns normalized linear progress in [0, 1] of the active blend, or 1 when idle.
func (d *Director) BlendProgress() float64 {
	if d == nil || !d.blending || d.blendDef.Duration <= 0 {
		return 1
	}
	return min(1, max(0, float64(d.blendElapsed)/float64(d.blendDef.Duration)))
}

// SetBlendOverride configures a custom blend for transitions from from to to (either pointer may be nil to act as a wildcard).
func (d *Director) SetBlendOverride(from, to *VirtualCamera, blend BlendDef) {
	if d == nil {
		return
	}
	for i := range d.overrides {
		ov := &d.overrides[i]
		if ov.From == from && ov.To == to && ov.FromName == "" && ov.ToName == "" {
			ov.Blend = blend
			return
		}
	}
	d.overrides = append(d.overrides, BlendOverride{
		From:  from,
		To:    to,
		Blend: blend,
	})
}

// SetBlendOverrideByName configures a custom blend matched by VirtualCamera.Name (empty string acts as a wildcard).
func (d *Director) SetBlendOverrideByName(fromName, toName string, blend BlendDef) {
	if d == nil {
		return
	}
	for i := range d.overrides {
		ov := &d.overrides[i]
		if ov.From == nil && ov.To == nil && ov.FromName == fromName && ov.ToName == toName {
			ov.Blend = blend
			return
		}
	}
	d.overrides = append(d.overrides, BlendOverride{
		FromName: fromName,
		ToName:   toName,
		Blend:    blend,
	})
}

// ClearBlendOverrides removes all per-pair blend overrides.
func (d *Director) ClearBlendOverrides() {
	if d != nil {
		d.overrides = d.overrides[:0]
	}
}

func (d *Director) pickWinner() *VirtualCamera {
	if d.solo != nil {
		return d.solo
	}
	var best *VirtualCamera
	bestPri := 0
	for i := range d.entries {
		e := d.entries[i]
		if e.vcam == nil || !e.vcam.Enabled() {
			continue
		}
		if best == nil || e.priority > bestPri {
			best = e.vcam
			bestPri = e.priority
		}
	}
	return best
}

func (d *Director) resolveBlend(from, to *VirtualCamera) BlendDef {
	// Match most-specific override first: exact pointer pair > exact name pair > wildcard source/dest > DefaultBlend.
	bestScore := 0
	best := d.DefaultBlend
	fromName, toName := "", ""
	if from != nil {
		fromName = from.Name
	}
	if to != nil {
		toName = to.Name
	}
	for i := range d.overrides {
		ov := d.overrides[i]
		score := 0
		if ov.From != nil || ov.To != nil {
			if ov.From != nil && ov.From != from {
				continue
			}
			if ov.To != nil && ov.To != to {
				continue
			}
			if ov.From != nil {
				score += 3
			}
			if ov.To != nil {
				score += 3
			}
		} else {
			if ov.FromName != "" && ov.FromName != fromName {
				continue
			}
			if ov.ToName != "" && ov.ToName != toName {
				continue
			}
			if ov.FromName != "" {
				score += 2
			}
			if ov.ToName != "" {
				score += 2
			}
			if score == 0 {
				score = 1
			}
		}
		if score > bestScore {
			bestScore = score
			best = ov.Blend
		}
	}
	return best
}

func (d *Director) arbitrate() {
	winner := d.pickWinner()
	if winner == d.active {
		return
	}
	prev := d.active
	d.active = winner
	if winner != nil {
		winner.onActivate()
	}
	if prev != nil && winner != nil {
		blend := d.resolveBlend(prev, winner)
		if blend.IsCut() {
			d.blending = false
			d.blendElapsed = 0
		} else {
			// Snapshot the current unshaken pose so mid-blend interruptions start from the exact intermediate pose.
			if winner.Dimension == Dim2D {
				if !d.hasUnshaken2D {
					prev.step(0, false, 0, d.viewW(), d.viewH())
					d.unshaken2D = prev.Pose2D()
					d.hasUnshaken2D = true
				}
				d.blendFrom2D = d.unshaken2D
			} else {
				if !d.hasUnshaken3D {
					prev.step(0, false, d.defaultAspect(), 0, 0)
					d.unshaken3D = prev.Pose3D()
					d.hasUnshaken3D = true
				}
				d.blendFrom3D = d.unshaken3D
			}
			d.blending = true
			d.blendDef = blend
			d.blendElapsed = 0
		}
	} else {
		d.blending = false
		d.blendElapsed = 0
	}
	if d.OnActiveChanged != nil {
		d.OnActiveChanged(prev, winner)
	}
}

func (d *Director) defaultAspect() float32 {
	if d.Camera3D != nil && d.Camera3D.Projection.Aspect > 0 {
		return d.Camera3D.Projection.Aspect
	}
	if d.hasFinal3D && d.final3D.Projection.Aspect > 0 {
		return d.final3D.Projection.Aspect
	}
	return 16.0 / 9.0
}

func (d *Director) viewW() float32 {
	if d.Camera2D != nil {
		return d.Camera2D.Width
	}
	return 0
}

func (d *Director) viewH() float32 {
	if d.Camera2D != nil {
		return d.Camera2D.Height
	}
	return 0
}

func (d *Director) effectiveDimension() Dimension {
	if d.active != nil {
		return d.active.Dimension
	}
	for i := range d.entries {
		if d.entries[i].vcam != nil {
			return d.entries[i].vcam.Dimension
		}
	}
	if d.Camera2D != nil && d.Camera3D == nil {
		return Dim2D
	}
	return Dim3D
}

// ImpulseScale returns the factor Director impulses are multiplied by: ImpulseGain (1 when 0, 0 when negative) times ReducedMotionImpulseScale while reduced motion is active. Other impulse sources, such as cutscene shake clips, use it to honor the same accessibility settings.
func (d *Director) ImpulseScale() float64 {
	return d.impulseMotionScale()
}

func (d *Director) impulseMotionScale() float64 {
	gain := float64(1)
	if d.ImpulseGain < 0 || !isFinite32(d.ImpulseGain) {
		return 0
	}
	if d.ImpulseGain > 0 {
		gain = float64(d.ImpulseGain)
	}
	var reduced bool
	switch {
	case d.ReduceMotion:
		reduced = true
	case d.Assist != nil:
		reduced = d.Assist.ReduceMotion()
	case d.Scope != nil:
		reduced = d.Scope.Env().ReduceMotion()
	}
	if reduced {
		s := float64(d.ReducedMotionImpulseScale)
		if !isFinite64(s) || s < 0 {
			s = 0
		} else if s > 1 {
			s = 1
		}
		gain *= s
	}
	return gain
}

// Impulse triggers an additive noise-based camera impulse from source with initial strength (typically in (0, 1+]).
// Pass nil for source to use the default impulse profile. Impulses stack additively, decay linearly to zero, and scale with reduced-motion accessibility settings.
func (d *Director) Impulse(source *ImpulseSource, strength float32) {
	if d == nil || !isFinite32(strength) || strength <= 0 {
		return
	}
	var src ImpulseSource
	if source != nil {
		src = *source
	}
	dim := d.effectiveDimension()
	power := float64(strength)
	if src.HasPosition && isFinite32(src.MaxDistance) && src.MaxDistance > 0 && isFiniteVec3(src.Position) {
		var camPos math3d.Vec3
		if dim == Dim2D {
			p := d.UnshakenPose2D()
			camPos = math3d.Vec3{X: p.X, Y: p.Y}
		} else {
			camPos = d.UnshakenPose3D().Pos
		}
		dist := camPos.Sub(src.Position).Len()
		atten := 1 - float64(dist)/float64(src.MaxDistance)
		if atten <= 0 {
			return
		}
		power *= atten
	}
	posAmp, rotAmp, freq, decay := src.Profile.resolved(dim)
	seed := src.Seed
	if seed == 0 {
		seed = uint64(len(d.impulses)+1) * 0x9e3779b97f4a7c15
	}
	d.impulses = append(d.impulses, activeImpulse{
		posAmp: posAmp,
		rotAmp: rotAmp,
		freq:   freq,
		decay:  decay,
		seed:   seed,
		power:  power,
	})
}

// ClearImpulses immediately removes all active impulses.
func (d *Director) ClearImpulses() {
	if d == nil {
		return
	}
	d.impulses = d.impulses[:0]
	d.impPosOff = math3d.Vec3{}
	d.impRotOff = math3d.Vec3{}
}

// ActiveImpulses returns the number of currently active decaying impulses.
func (d *Director) ActiveImpulses() int {
	if d == nil {
		return 0
	}
	return len(d.impulses)
}

// ImpulseOffset3D returns the current 3D translation shake offset from active impulses.
func (d *Director) ImpulseOffset3D() math3d.Vec3 {
	if d == nil {
		return math3d.Vec3{}
	}
	return d.impPosOff
}

// ImpulseRotation3D returns the current Euler rotation shake offset (pitch, yaw, roll in radians) from active impulses.
func (d *Director) ImpulseRotation3D() math3d.Vec3 {
	if d == nil {
		return math3d.Vec3{}
	}
	return d.impRotOff
}

// ImpulseOffset2D returns the current 2D translation shake offset in world points from active impulses.
func (d *Director) ImpulseOffset2D() core.Point {
	if d == nil {
		return core.Point{}
	}
	return core.Point{X: core.Points(d.impPosOff.X), Y: core.Points(d.impPosOff.Y)}
}

// ImpulseRoll2D returns the current 2D roll shake offset in radians from active impulses.
func (d *Director) ImpulseRoll2D() float32 {
	if d == nil {
		return 0
	}
	return d.impRotOff.Z
}

// Snap immediately finishes any active blend to the winning VirtualCamera, confines its pose, and writes it to Camera3D / Camera2D.
func (d *Director) Snap() {
	if d == nil {
		return
	}
	d.arbitrate()
	d.blending = false
	d.blendElapsed = 0
	if d.active == nil {
		return
	}
	d.active.noteView2D(d.viewW(), d.viewH())
	d.active.Snap()
	if d.active.Dimension == Dim2D {
		pose := d.active.Pose2D()
		pose = d.applyBounds2D(pose)
		d.unshaken2D = pose
		d.hasUnshaken2D = true
		d.final2D = pose
		d.hasFinal2D = true
		pose.Apply(d.Camera2D)
	} else {
		pose := d.active.Pose3D()
		if d.Confiner3D != nil {
			pose.Pos = d.Confiner3D.Snap(pose.Pos)
		}
		d.unshaken3D = pose
		d.hasUnshaken3D = true
		d.final3D = pose
		d.hasFinal3D = true
		if d.Camera3D != nil {
			*d.Camera3D = pose
		}
	}
}

// Step advances all enabled virtual cameras, active transition blends, confiners, and impulses by fixed step dt, and writes the resulting pose to Camera3D / Camera2D.
func (d *Director) Step(dt time.Duration) {
	if d == nil {
		return
	}
	d.arbitrate()
	defaultAspect := d.defaultAspect()
	viewW, viewH := d.viewW(), d.viewH()

	// Step all enabled virtual cameras so non-active followers stay aligned for smooth incoming blends.
	for i := range d.entries {
		v := d.entries[i].vcam
		if v == nil {
			continue
		}
		if v == d.active || v.Enabled() {
			v.step(dt, v == d.active, defaultAspect, viewW, viewH)
		}
	}

	dim := d.effectiveDimension()
	d.advanceImpulses(dt)

	if d.active == nil {
		d.applyCurrentImpulseOnly(dim)
		return
	}

	if dim == Dim2D {
		target := d.active.Pose2D()
		unshaken := target
		if d.blending {
			unshaken = d.stepBlend2D(target, dt)
		}
		unshaken = d.applyBounds2D(unshaken)
		d.unshaken2D = unshaken
		d.hasUnshaken2D = true

		final := unshaken
		final.X += d.impPosOff.X
		final.Y += d.impPosOff.Y
		final.Rotation = float32(math.Remainder(float64(final.Rotation)+float64(d.impRotOff.Z), 2*math.Pi))
		d.final2D = final
		d.hasFinal2D = true
		final.Apply(d.Camera2D)
	} else {
		target := d.active.Pose3D()
		unshaken := target
		if d.blending {
			unshaken = d.stepBlend3D(target, dt)
		}
		if d.Confiner3D != nil {
			unshaken.Pos = d.Confiner3D.Step(unshaken.Pos, dt)
		}
		d.unshaken3D = unshaken
		d.hasUnshaken3D = true

		final := applyImpulse3D(unshaken, d.impPosOff, d.impRotOff)
		d.final3D = final
		d.hasFinal3D = true
		if d.Camera3D != nil {
			*d.Camera3D = final
		}
	}
}

// Update is an alias for Step.
func (d *Director) Update(dt time.Duration) {
	d.Step(dt)
}

func (d *Director) stepBlend3D(target scene3d.Camera, dt time.Duration) scene3d.Camera {
	if dt > 0 {
		d.blendElapsed += dt
	}
	if d.blendDef.Duration <= 0 || d.blendElapsed >= d.blendDef.Duration {
		d.blending = false
		d.blendElapsed = 0
		return target
	}
	u := float64(d.blendElapsed) / float64(d.blendDef.Duration)
	w := float32(d.blendDef.Eval(u))
	from := d.blendFrom3D
	from.Pos = finiteVec3OrZero(from.Pos)
	from.Rot = finiteQuatOrIdentity(from.Rot)
	target.Pos = finiteVec3OrZero(target.Pos)
	target.Rot = finiteQuatOrIdentity(target.Rot)
	return from.Lerp(&target, w)
}

func (d *Director) stepBlend2D(target Pose2D, dt time.Duration) Pose2D {
	if dt > 0 {
		d.blendElapsed += dt
	}
	if d.blendDef.Duration <= 0 || d.blendElapsed >= d.blendDef.Duration {
		d.blending = false
		d.blendElapsed = 0
		return target
	}
	u := float64(d.blendElapsed) / float64(d.blendDef.Duration)
	w := float32(d.blendDef.Eval(u))
	return d.blendFrom2D.Lerp(target, w)
}

func (d *Director) applyBounds2D(pose Pose2D) Pose2D {
	bounds := pose.Bounds
	if bounds == nil {
		bounds = d.Bounds2D
	}
	if bounds == nil {
		return pose
	}
	pose.Bounds = bounds
	tmp := tilemap.Camera{
		X:        pose.X,
		Y:        pose.Y,
		Zoom:     pose.effectiveZoom(),
		Rotation: pose.Rotation,
		Width:    d.viewW(),
		Height:   d.viewH(),
		Bounds:   bounds,
	}
	tmp.Clamp()
	pose.X = tmp.X
	pose.Y = tmp.Y
	return pose
}

func (d *Director) advanceImpulses(dt time.Duration) {
	dtSec := dt.Seconds()
	if !isFinite64(dtSec) || dtSec < 0 {
		dtSec = 0
	}
	scale := d.impulseMotionScale()
	var sumPos, sumRot math3d.Vec3
	kept := d.impulses[:0]
	for i := range d.impulses {
		imp := &d.impulses[i]
		if !imp.advance(dtSec) {
			continue
		}
		p, r := imp.sample(scale)
		sumPos = sumPos.Add(p)
		sumRot = sumRot.Add(r)
		kept = append(kept, *imp)
	}
	clear(d.impulses[len(kept):])
	d.impulses = kept
	d.impPosOff = sumPos
	d.impRotOff = sumRot
}

func (d *Director) applyCurrentImpulseOnly(dim Dimension) {
	if dim == Dim2D {
		if !d.hasUnshaken2D {
			if d.Camera2D == nil {
				return
			}
			d.unshaken2D = pose2DFromCamera(d.Camera2D)
			d.hasUnshaken2D = true
		}
		final := d.unshaken2D
		final.X += d.impPosOff.X
		final.Y += d.impPosOff.Y
		final.Rotation = float32(math.Remainder(float64(final.Rotation)+float64(d.impRotOff.Z), 2*math.Pi))
		d.final2D = final
		d.hasFinal2D = true
		final.Apply(d.Camera2D)
		return
	}
	if !d.hasUnshaken3D {
		if d.Camera3D == nil {
			return
		}
		d.unshaken3D = *d.Camera3D
		d.hasUnshaken3D = true
	}
	final := applyImpulse3D(d.unshaken3D, d.impPosOff, d.impRotOff)
	d.final3D = final
	d.hasFinal3D = true
	if d.Camera3D != nil {
		*d.Camera3D = final
	}
}

func applyImpulse3D(base scene3d.Camera, posOff, rotOff math3d.Vec3) scene3d.Camera {
	if posOff == (math3d.Vec3{}) && rotOff == (math3d.Vec3{}) {
		return base
	}
	q := finiteQuatOrIdentity(base.Rot)
	// Apply position shake in camera local axes (right, up, back) so horizontal/vertical shakes feel view-aligned.
	worldOff := q.RotateVec3(finiteVec3OrZero(posOff))
	base.Pos = finiteVec3OrZero(base.Pos).Add(worldOff)
	if rotOff != (math3d.Vec3{}) && isFiniteVec3(rotOff) {
		shakeQ := math3d.QuatFromEuler(rotOff.X, rotOff.Y, rotOff.Z)
		base.Rot = q.Mul(shakeQ).Norm()
	}
	return base
}

// Pose3D returns the last evaluated final 3D camera pose (after blending, confining, and impulses).
func (d *Director) Pose3D() scene3d.Camera {
	if d == nil {
		return scene3d.Camera{}
	}
	if d.hasFinal3D {
		return d.final3D
	}
	if d.Camera3D != nil {
		return *d.Camera3D
	}
	if d.active != nil && d.active.Dimension == Dim3D {
		return d.active.Pose3D()
	}
	return scene3d.Camera{}
}

// UnshakenPose3D returns the last evaluated 3D pose before impulse shake.
func (d *Director) UnshakenPose3D() scene3d.Camera {
	if d == nil {
		return scene3d.Camera{}
	}
	if d.hasUnshaken3D {
		return d.unshaken3D
	}
	return d.Pose3D()
}

// Pose2D returns the last evaluated final 2D camera pose (after blending, clamping, and impulses).
func (d *Director) Pose2D() Pose2D {
	if d == nil {
		return Pose2D{Zoom: 1}
	}
	if d.hasFinal2D {
		return d.final2D
	}
	if d.Camera2D != nil {
		return pose2DFromCamera(d.Camera2D)
	}
	if d.active != nil && d.active.Dimension == Dim2D {
		return d.active.Pose2D()
	}
	return Pose2D{Zoom: 1}
}

// UnshakenPose2D returns the last evaluated 2D pose before impulse shake.
func (d *Director) UnshakenPose2D() Pose2D {
	if d == nil {
		return Pose2D{Zoom: 1}
	}
	if d.hasUnshaken2D {
		return d.unshaken2D
	}
	return d.Pose2D()
}
