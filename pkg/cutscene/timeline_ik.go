package cutscene

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ikTrackRuntime is one "ik" track as the player solves it. resolved reports that upper, lower and end each have a scene3d node or a scene object to read and write; a player built without a scene leaves it false and the track does nothing.
type ikTrackRuntime struct {
	track    *Track
	resolved bool
	chain    []string
}

// initialLocalRot3D returns object id's local rotation at NewTimelinePlayer, the rest rotation an ik limit is measured from.
func (p *TimelinePlayer) initialLocalRot3D(id string) math3d.Quat {
	if tr, ok := p.initNodes3D[id]; ok {
		return tr.Rot
	}
	if d, ok := p.initDoc3D[id]; ok {
		var limits map[string]sceneformat.TransformLimit
		if o := p.docObjects[id]; o != nil {
			limits = o.Limits
		}
		return sceneformat.ObjectLocalTransform3D(&sceneformat.ObjectDoc{RotX: d.rotX, RotY: d.rotY, RotZ: d.rotZ, Limits: limits}).Rot
	}
	return math3d.QuatIdentity()
}

// ikLimitFor returns tr's limit on joint, or nil when it has none.
func ikLimitFor(tr *Track, joint string) *IKLimit {
	for i := range tr.Limits {
		if tr.Limits[i].Joint == joint {
			return &tr.Limits[i]
		}
	}
	return nil
}

// applyIKLimit clamps the local rotation local of a joint whose rest rotation is rest to lim, whose angles are degrees; a nil lim leaves local alone.
func applyIKLimit(local, rest math3d.Quat, lim *IKLimit) math3d.Quat {
	if lim == nil || lim.Max == nil {
		return local
	}
	min := float32(-180)
	if lim.Min != nil {
		min = *lim.Min
	}
	max := *lim.Max
	degToRad := float32(math.Pi / 180)
	axis := math3d.Vec3{}
	if lim.Axis != nil {
		axis = math3d.Vec3{X: lim.Axis[0], Y: lim.Axis[1], Z: lim.Axis[2]}
	}
	return anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{Axis: axis, MinAngle: min * degToRad, MaxAngle: max * degToRad})
}

// initIKTrack checks ik track ti against the scene when there is one (every object exists, upper, lower and end form a parent chain, upper scales every axis alike, and no clip's target or poleTarget is part of the chain or below it) and records it for evalIK in file order.
func (p *TimelinePlayer) initIKTrack(ti int, tr *Track, hasScene3D bool) error {
	if len(tr.Chain) > 0 {
		return p.initChainIKTrack(ti, tr, hasScene3D)
	}
	joints := []struct{ field, id string }{{"upper", tr.Upper}, {"lower", tr.Lower}, {"end", tr.End}}
	resolved := true
	for _, j := range joints {
		if !p.hasTransform3D(j.id) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, j.field), fmt.Sprintf("cutscene: track %d (ik): 3D scene has no %s object %q", ti, j.field, j.id))
			}
			resolved = false
		}
	}
	if resolved {
		if !p.isParent3D(tr.Lower, tr.Upper) {
			return timelineFieldError(loaderr.Path("tracks", ti, "lower"), fmt.Sprintf("cutscene: track %d (ik): lower %q is not a child of upper %q", ti, tr.Lower, tr.Upper))
		}
		if !p.isParent3D(tr.End, tr.Lower) {
			return timelineFieldError(loaderr.Path("tracks", ti, "end"), fmt.Sprintf("cutscene: track %d (ik): end %q is not a child of lower %q", ti, tr.End, tr.Lower))
		}
		if s := p.localTransform3D(tr.Upper).Scale; !uniformScale(s) {
			return timelineFieldError(loaderr.Path("tracks", ti, "upper"), fmt.Sprintf("cutscene: track %d (ik): upper %q has non-uniform scale [%g, %g, %g]; an ik chain's upper joint must scale every axis alike", ti, tr.Upper, s.X, s.Y, s.Z))
		}
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		if !p.hasTransform3D(cl.Target) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no ik target %q", ti, ci, clipLabelForErr(cl, ci), cl.Target))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Target, tr.Upper) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): ik target %q is part of the chain it poses (at or below upper %q)", ti, ci, clipLabelForErr(cl, ci), cl.Target, tr.Upper))
		}
	}
	if err := p.checkIKPoleTargets(ti, tr, tr.Upper, "upper", hasScene3D, &resolved); err != nil {
		return err
	}
	p.ikTracks = append(p.ikTracks, ikTrackRuntime{track: tr, resolved: resolved})
	return nil
}

// initChainIKTrack is initIKTrack for the chain form: when there is a scene, every chain object exists and is the direct child of the one before, every joint but the last two scales its axes alike, and no clip's target or poleTarget is at or below the root.
func (p *TimelinePlayer) initChainIKTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	for i, id := range tr.Chain {
		if !p.hasTransform3D(id) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "chain", i), fmt.Sprintf("cutscene: track %d (ik): 3D scene has no chain object %q", ti, id))
			}
			resolved = false
		}
		if i > 0 && resolved && !p.isParent3D(id, tr.Chain[i-1]) {
			return timelineFieldError(loaderr.Path("tracks", ti, "chain", i), fmt.Sprintf("cutscene: track %d (ik): chain object %q is not a child of %q", ti, id, tr.Chain[i-1]))
		}
	}
	if resolved {
		// Every joint whose child is also turned (all but the last two) must scale alike, or turning the child would shear and stretch the segments below it.
		for i, id := range tr.Chain[:len(tr.Chain)-2] {
			if s := p.localTransform3D(id).Scale; !uniformScale(s) {
				return timelineFieldError(loaderr.Path("tracks", ti, "chain", i), fmt.Sprintf("cutscene: track %d (ik): chain joint %q has non-uniform scale [%g, %g, %g]; every ik chain joint but the last two must scale every axis alike", ti, id, s.X, s.Y, s.Z))
			}
		}
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		if !p.hasTransform3D(cl.Target) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no ik target %q", ti, ci, clipLabelForErr(cl, ci), cl.Target))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Target, tr.Chain[0]) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): ik target %q is part of the chain it poses (at or below root %q)", ti, ci, clipLabelForErr(cl, ci), cl.Target, tr.Chain[0]))
		}
	}
	if err := p.checkIKPoleTargets(ti, tr, tr.Chain[0], "root", hasScene3D, &resolved); err != nil {
		return err
	}
	p.ikTracks = append(p.ikTracks, ikTrackRuntime{track: tr, resolved: resolved, chain: append([]string(nil), tr.Chain...)})
	return nil
}

// checkIKPoleTargets checks every clip's poleTarget of ik track ti as initIKTrack checks its target: the object exists when there is a scene, and it is not at or below the chain's first joint root (named rootField in errors). A poleTarget missing without a scene clears resolved, as a missing target does.
func (p *TimelinePlayer) checkIKPoleTargets(ti int, tr *Track, root, rootField string, hasScene3D bool, resolved *bool) error {
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.PoleTarget == "" {
			continue
		}
		path := loaderr.Path("tracks", ti, "clips", ci, "poleTarget")
		if !p.hasTransform3D(cl.PoleTarget) {
			if hasScene3D {
				return timelineFieldError(path, fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no ik poleTarget %q", ti, ci, clipLabelForErr(cl, ci), cl.PoleTarget))
			}
			*resolved = false
			continue
		}
		if *resolved && p.isSelfOrDescendant3D(cl.PoleTarget, root) {
			return timelineFieldError(path, fmt.Sprintf("cutscene: track %d clip %d (%s): ik poleTarget %q is part of the chain it poses (at or below %s %q)", ti, ci, clipLabelForErr(cl, ci), cl.PoleTarget, rootField, root))
		}
	}
	return nil
}

// ikPole returns the world point cl's chain bends towards, its pole or its poleTarget's current world position, and false when it has neither.
func (p *TimelinePlayer) ikPole(cl *Clip) (math3d.Vec3, bool) {
	switch {
	case cl.Pole != nil:
		return vec3FromArr(*cl.Pole), true
	case cl.PoleTarget != "":
		return p.worldMatrix3D(cl.PoleTarget).TransformPoint(math3d.Vec3{}), true
	}
	return math3d.Vec3{}, false
}

// hasTransform3D reports whether id has a scene3d node or a scene object whose transform an ik track can read and write.
func (p *TimelinePlayer) hasTransform3D(id string) bool {
	return p.nodes3D[id] != nil || p.docObjects[id] != nil
}

// isParent3D reports whether parent is child's direct parent, by their scene3d nodes when both have one and by the scene document otherwise.
func (p *TimelinePlayer) isParent3D(child, parent string) bool {
	if cn, pn := p.nodes3D[child], p.nodes3D[parent]; cn != nil && pn != nil {
		return cn.Parent() == pn
	}
	if po := p.docParents[child]; po != nil {
		return po.ID == parent
	}
	return false
}

// isSelfOrDescendant3D reports whether id is ancestor or lies below it.
func (p *TimelinePlayer) isSelfOrDescendant3D(id, ancestor string) bool {
	if id == ancestor {
		return true
	}
	if n, an := p.nodes3D[id], p.nodes3D[ancestor]; n != nil && an != nil {
		return n == an || n.IsDescendantOf(an)
	}
	for po := p.docParents[id]; po != nil; po = p.docParents[po.ID] {
		if po.ID == ancestor {
			return true
		}
	}
	return false
}

// localTransform3D returns id's current transform relative to its parent, from its scene3d node when it has one and from its scene object otherwise.
func (p *TimelinePlayer) localTransform3D(id string) math3d.Transform {
	if n := p.nodes3D[id]; n != nil {
		return n.Local
	}
	if o := p.docObjects[id]; o != nil {
		return sceneformat.ObjectLocalTransform3D(o)
	}
	return math3d.TransformIdentity()
}

// worldMatrix3D returns id's current world matrix, the one the scene is drawn with (scene3d.Node.WorldMatrix, or the product of the scene document's local matrices), which keeps the shear a non-uniformly scaled ancestor gives and math3d.Transform.Mul drops.
func (p *TimelinePlayer) worldMatrix3D(id string) math3d.Mat4 {
	if n := p.nodes3D[id]; n != nil {
		return n.WorldMatrix()
	}
	if p.docObjects[id] == nil {
		return math3d.Mat4Identity()
	}
	return p.docWorldMatrix3D(id)
}

// parentWorldMatrix3D returns the world matrix of id's parent, or identity at the root.
func (p *TimelinePlayer) parentWorldMatrix3D(id string) math3d.Mat4 {
	if n := p.nodes3D[id]; n != nil {
		return n.Parent().WorldMatrix()
	}
	if po := p.docParents[id]; po != nil {
		return p.docWorldMatrix3D(po.ID)
	}
	return math3d.Mat4Identity()
}

// docWorldMatrix3D multiplies the local matrices of id's scene object and its ancestors, as scenemodel builds the drawn scene from them.
func (p *TimelinePlayer) docWorldMatrix3D(id string) math3d.Mat4 {
	world := math3d.Mat4Identity()
	for cur := p.docObjects[id]; cur != nil; cur = p.docParents[cur.ID] {
		world = sceneformat.ObjectLocalTransform3D(cur).ToMat4().Mul(world)
	}
	return world
}

// uniformScale reports whether s scales every axis by the same amount, within float32 rounding.
func uniformScale(s math3d.Vec3) bool {
	const tol = 1e-4
	near := func(a, b float32) bool {
		d := math.Abs(float64(a - b))
		return d <= tol*math.Max(1, math.Max(math.Abs(float64(a)), math.Abs(float64(b))))
	}
	return near(s.X, s.Y) && near(s.Y, s.Z)
}

// writeLocalRot3D sets id's local rotation on its scene3d node and on its scene object, as writeActor3D writes both.
func (p *TimelinePlayer) writeLocalRot3D(id string, q math3d.Quat) {
	if n := p.nodes3D[id]; n != nil {
		n.Local.Rot = q
	}
	if o := p.docObjects[id]; o != nil {
		o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(q)
	}
}

// restoreIKJoints puts the local rotation of every ik track's upper and lower back to its value at construction, so each applyPose solves from the rotation the other tracks give at that time and not from the previous frame's solution, which keeps Seek(t) equal to stepping to t. Only the rotation is restored, since the solve writes nothing else; position and scale stay whatever the other tracks or the game set.
func (p *TimelinePlayer) restoreIKJoints() {
	for i := range p.ikTracks {
		rt := &p.ikTracks[i]
		if !rt.resolved {
			continue
		}
		ids := []string{rt.track.Upper, rt.track.Lower}
		if len(rt.chain) > 0 {
			ids = rt.chain[:len(rt.chain)-1]
		}
		for _, id := range ids {
			if n := p.nodes3D[id]; n != nil {
				if initTr, ok := p.initNodes3D[id]; ok {
					n.Local.Rot = initTr.Rot
				}
			}
			if o := p.docObjects[id]; o != nil {
				if initD, ok := p.initDoc3D[id]; ok {
					o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
				}
			}
		}
	}
}

// evalIK solves each ik track's clip active at at, in file order, so a later track sees the chains earlier ones posed.
func (p *TimelinePlayer) evalIK(at time.Duration) {
	for i := range p.ikTracks {
		rt := &p.ikTracks[i]
		if !rt.resolved {
			continue
		}
		for ci := range rt.track.Clips {
			cl := &rt.track.Clips[ci]
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			end := start + dur
			if at < start {
				break
			}
			if at >= end && (at != p.length || end != p.length) {
				continue
			}
			weight := clipBlendWeight(at-start, dur, time.Duration(cl.EaseIn), time.Duration(cl.EaseOut), cl.Easing)
			if weight > 0 {
				if len(rt.chain) > 0 {
					p.solveChainIK(rt.chain, rt.track, cl, weight)
				} else {
					p.solveIK(rt.track, cl, weight)
				}
			}
			break
		}
	}
}

// solveChainIK turns every joint of a chain track but the tip so the tip reaches cl's goal, optionally bending towards cl's pole, blended over the current local rotations by weight.
//
// Like solveIK it solves in the space of the root's parent, with the joints' drawn positions mapped there, so a non-uniformly scaled ancestor does not move the drawn tip off the goal. Inside that space the chain is rigid because NewTimelinePlayer and game check require every joint but the last two to scale its axes alike. The world tolerance is divided by the parent's largest axis scale so the solver stops at the world distance the track names.
func (p *TimelinePlayer) solveChainIK(ids []string, tr *Track, cl *Clip, weight float64) {
	parent := p.parentWorldMatrix3D(ids[0])
	parentInv, ok := parent.Inverse()
	if !ok {
		return
	}
	var goalW math3d.Vec3
	if cl.TargetPos != nil {
		goalW = vec3FromArr(*cl.TargetPos)
	} else {
		goalW = p.worldMatrix3D(cl.Target).TransformPoint(math3d.Vec3{})
	}
	goal := parentInv.TransformPoint(goalW)
	points := make([]math3d.Vec3, len(ids))
	local := make([]math3d.Transform, len(ids))
	for i, id := range ids {
		local[i] = p.localTransform3D(id)
		points[i] = parentInv.TransformPoint(p.worldMatrix3D(id).TransformPoint(math3d.Vec3{}))
	}
	tolerance := tr.Tolerance
	if tolerance <= 0 {
		tolerance = defaultChainIKTolerance
	}
	if s := maxAxisScale(parent); s > 0 {
		tolerance /= s
	}
	var solved []math3d.Vec3
	if tr.Solver == "ccd" {
		solved = anim3d.SolveCCD(points, goal, tr.Iterations, tolerance)
	} else {
		solved = anim3d.SolveFABRIK(points, goal, tr.Iterations, tolerance)
	}
	if poleW, ok := p.ikPole(cl); ok {
		applyChainPole(solved, parentInv.TransformPoint(poleW))
	}
	rotations := anim3d.SolveChainRotations(local, solved)
	for i := 0; i < len(ids)-1 && i < len(rotations); i++ {
		q := local[i].Rot
		if weight < 1 {
			q = q.Slerp(rotations[i], float32(weight)).Norm()
		} else {
			q = rotations[i]
		}
		p.writeLocalRot3D(ids[i], q)
	}
}

// defaultChainIKTolerance is the world distance a chain track stops at when it sets no tolerance, the default of anim3d.SolveFABRIK and anim3d.SolveCCD.
const defaultChainIKTolerance = 1e-4

// maxAxisScale returns the largest length m gives a unit axis, the factor a world distance is divided by to bound it in m's local space.
func maxAxisScale(m math3d.Mat4) float32 {
	return max(m.TransformDir(math3d.Vec3{X: 1}).Len(), m.TransformDir(math3d.Vec3{Y: 1}).Len(), m.TransformDir(math3d.Vec3{Z: 1}).Len())
}

// applyChainPole runs the FABRIK pole step on solved: from the root outward, each interior joint is turned about the line through its two neighbours towards the pole's projection on the plane that line is normal to. The turn keeps the joint's distance to both neighbours, so segment lengths, the root and the tip are unchanged.
func applyChainPole(solved []math3d.Vec3, pole math3d.Vec3) {
	for i := 1; i < len(solved)-1; i++ {
		base := solved[i-1]
		axis := solved[i+1].Sub(base)
		if axis.LenSq() < 1e-12 {
			continue
		}
		axis = axis.Norm()
		project := func(v math3d.Vec3) math3d.Vec3 {
			d := v.Sub(base)
			return d.Sub(axis.Scale(d.Dot(axis)))
		}
		cur, want := project(solved[i]), project(pole)
		if cur.LenSq() < 1e-12 || want.LenSq() < 1e-12 {
			continue
		}
		angle := float32(math.Atan2(float64(axis.Dot(cur.Cross(want))), float64(cur.Dot(want))))
		solved[i] = base.Add(math3d.QuatFromAxisAngle(axis, angle).RotateVec3(solved[i].Sub(base)))
	}
}

// solveIK turns tr's upper and lower so its end reaches cl's goal, bending towards cl's pole, blended over the current local rotations by weight. When tr has limits, it clamps upper and lower and runs deterministic constrained CCD refinement before the blend so reachable goals within the limits are reached and unreachable ones get as close as the limits allow.
//
// It solves in the space of upper's parent: the goal and pole are mapped there with the inverse of the parent's world matrix, and the chain's positions come from the joints' local transforms. The scene is drawn with world matrices, and an ancestor with non-uniform scale adds a shear that math3d.Transform.Mul (and so WorldTransform) drops, so a solve on world transforms would put the drawn end off the goal. The parent's matrix is affine and invertible, so the end that reaches the goal in its space reaches it in the world. Inside that space the chain is rigid apart from upper's own scale, which NewTimelinePlayer and game check require to be uniform, so anim3d.SolveTwoBoneIK's delta rotations apply directly: upper's delta to its local rotation, lower's delta conjugated by upper's new rotation in that space.
func (p *TimelinePlayer) solveIK(tr *Track, cl *Clip, weight float64) {
	parent := p.parentWorldMatrix3D(tr.Upper)
	parentInv, ok := parent.Inverse()
	if !ok {
		return
	}
	var goalW math3d.Vec3
	if cl.TargetPos != nil {
		goalW = vec3FromArr(*cl.TargetPos)
	} else {
		goalW = p.worldMatrix3D(cl.Target).TransformPoint(math3d.Vec3{})
	}
	goal := parentInv.TransformPoint(goalW)
	poleW, _ := p.ikPole(cl)
	pole := parentInv.TransformPoint(poleW)

	upperL := p.localTransform3D(tr.Upper)
	lowerL := p.localTransform3D(tr.Lower)
	endL := p.localTransform3D(tr.End)
	upperM := upperL.ToMat4()
	lowerPos := upperM.TransformPoint(lowerL.Pos)
	endPos := upperM.Mul(lowerL.ToMat4()).TransformPoint(endL.Pos)
	_, _, upperDelta, lowerDelta := anim3d.SolveTwoBoneIK(upperL.Pos, lowerPos, endPos, goal, pole)

	newUpper := upperDelta.Mul(upperL.Rot).Norm()
	// Lower's parent frame in this space is upper's new rotation.
	newLower := newUpper.Inverse().Mul(lowerDelta).Mul(newUpper).Mul(lowerL.Rot).Norm()
	if len(tr.Limits) > 0 {
		newUpper, newLower = p.refineIKWithLimits(tr, parent, upperL, lowerL, endL, lowerPos, endPos, goal, pole, newUpper, newLower)
	}

	if weight < 1 {
		newUpper = upperL.Rot.Slerp(newUpper, float32(weight)).Norm()
		newLower = lowerL.Rot.Slerp(newLower, float32(weight)).Norm()
	}
	p.writeLocalRot3D(tr.Upper, newUpper)
	p.writeLocalRot3D(tr.Lower, newLower)
}

const (
	ikLimitCCDIters   = 32
	ikLimitCCDTol     = 1e-4
	ikLimitImproveEps = 1e-5
)

// refineIKWithLimits clamps the analytic two-bone result to tr.Limits and runs deterministic CCD sweeps over lower and upper, clamping after every step, so reachable goals within the limits are reached and unreachable ones get closer than clamping alone. If the pole-side solve cannot reach goal within tolerance (for example a pole on the forbidden side of a knee hinge or perpendicular to it), it also tries the reflected pole and interior hinge seeds and keeps the closest valid pose.
func (p *TimelinePlayer) refineIKWithLimits(
	tr *Track,
	parent math3d.Mat4,
	upperL, lowerL, endL math3d.Transform,
	lowerPos, endPos, goal, pole math3d.Vec3,
	analyticUpper, analyticLower math3d.Quat,
) (math3d.Quat, math3d.Quat) {
	upperLim := ikLimitFor(tr, tr.Upper)
	lowerLim := ikLimitFor(tr, tr.Lower)
	restUpper := p.initialLocalRot3D(tr.Upper)
	restLower := p.initialLocalRot3D(tr.Lower)

	tol := float32(ikLimitCCDTol)
	if s := maxAxisScale(parent); s > 0 {
		tol /= s
	}

	lowerBone := math3d.Vec3{
		X: lowerL.Scale.X * endL.Pos.X,
		Y: lowerL.Scale.Y * endL.Pos.Y,
		Z: lowerL.Scale.Z * endL.Pos.Z,
	}

	endPosFor := func(uRot, lRot math3d.Quat) math3d.Vec3 {
		uT := upperL
		uT.Rot = uRot
		lT := lowerL
		lT.Rot = lRot
		return uT.ToMat4().Mul(lT.ToMat4()).TransformPoint(endL.Pos)
	}

	stepLower := func(uRot, lRot math3d.Quat) math3d.Quat {
		uT := upperL
		uT.Rot = uRot
		uM := uT.ToMat4()
		if lowerLim != nil && lowerLim.Axis != nil {
			uInv, ok := uM.Inverse()
			if !ok {
				return applyIKLimit(lRot, restLower, lowerLim)
			}
			goalInUpper := uInv.TransformPoint(goal).Sub(lowerL.Pos)
			targetInRest := restLower.Inverse().RotateVec3(goalInUpper)
			axis := ikNormAxis(*lowerLim.Axis)
			r0Perp := lowerBone.Sub(axis.Scale(lowerBone.Dot(axis)))
			tPerp := targetInRest.Sub(axis.Scale(targetInRest.Dot(axis)))
			if r0Perp.LenSq() < 1e-12 || tPerp.LenSq() < 1e-12 {
				return applyIKLimit(lRot, restLower, lowerLim)
			}
			angle := float32(math.Atan2(float64(axis.Dot(r0Perp.Cross(tPerp))), float64(r0Perp.Dot(tPerp))))
			candidate := restLower.Mul(math3d.QuatFromAxisAngle(axis, angle)).Norm()
			return applyIKLimit(candidate, restLower, lowerLim)
		}
		pivot := uM.TransformPoint(lowerL.Pos)
		lT := lowerL
		lT.Rot = lRot
		curEnd := uM.Mul(lT.ToMat4()).TransformPoint(endL.Pos)
		toEnd := curEnd.Sub(pivot)
		toTarget := goal.Sub(pivot)
		if toEnd.LenSq() < 1e-12 || toTarget.LenSq() < 1e-12 {
			return applyIKLimit(lRot, restLower, lowerLim)
		}
		delta := ikQuatFromTo(toEnd, toTarget, ikArbitraryPerp(toEnd.Norm()))
		candidate := uRot.Inverse().Mul(delta).Mul(uRot).Mul(lRot).Norm()
		return applyIKLimit(candidate, restLower, lowerLim)
	}

	stepUpper := func(uRot, lRot math3d.Quat) math3d.Quat {
		pivot := upperL.Pos
		curEnd := endPosFor(uRot, lRot)
		if upperLim != nil && upperLim.Axis != nil {
			pInUpper := uRot.Inverse().RotateVec3(curEnd.Sub(pivot))
			targetInRest := restUpper.Inverse().RotateVec3(goal.Sub(pivot))
			axis := ikNormAxis(*upperLim.Axis)
			r0Perp := pInUpper.Sub(axis.Scale(pInUpper.Dot(axis)))
			tPerp := targetInRest.Sub(axis.Scale(targetInRest.Dot(axis)))
			if r0Perp.LenSq() < 1e-12 || tPerp.LenSq() < 1e-12 {
				return applyIKLimit(uRot, restUpper, upperLim)
			}
			angle := float32(math.Atan2(float64(axis.Dot(r0Perp.Cross(tPerp))), float64(r0Perp.Dot(tPerp))))
			candidate := restUpper.Mul(math3d.QuatFromAxisAngle(axis, angle)).Norm()
			return applyIKLimit(candidate, restUpper, upperLim)
		}
		toEnd := curEnd.Sub(pivot)
		toTarget := goal.Sub(pivot)
		if toEnd.LenSq() < 1e-12 || toTarget.LenSq() < 1e-12 {
			return applyIKLimit(uRot, restUpper, upperLim)
		}
		delta := ikQuatFromTo(toEnd, toTarget, ikArbitraryPerp(toEnd.Norm()))
		candidate := delta.Mul(uRot).Norm()
		return applyIKLimit(candidate, restUpper, upperLim)
	}

	runCCD := func(startU, startL math3d.Quat, upperFirst bool) (math3d.Quat, math3d.Quat, float32) {
		u := applyIKLimit(startU, restUpper, upperLim)
		l := applyIKLimit(startL, restLower, lowerLim)
		bestU, bestL := u, l
		bestDist := endPosFor(u, l).Dist(goal)
		if bestDist <= tol {
			return bestU, bestL, bestDist
		}
		if upperFirst {
			u = stepUpper(u, l)
			if d := endPosFor(u, l).Dist(goal); d < bestDist {
				bestU, bestL, bestDist = u, l, d
			}
		}
		for range ikLimitCCDIters {
			if bestDist <= tol {
				break
			}
			l = stepLower(u, l)
			if d := endPosFor(u, l).Dist(goal); d < bestDist {
				bestU, bestL, bestDist = u, l, d
				if bestDist <= tol {
					break
				}
			}
			u = stepUpper(u, l)
			if d := endPosFor(u, l).Dist(goal); d < bestDist {
				bestU, bestL, bestDist = u, l, d
			}
		}
		return bestU, bestL, bestDist
	}

	bestU, bestL, bestDist := runCCD(analyticUpper, analyticLower, false)
	if bestDist <= tol {
		return bestU, bestL
	}

	// Try reflecting the pole across the root-to-goal line so a pole on the forbidden side of a hinge or cone can flip to the allowed side.
	if toGoal := goal.Sub(upperL.Pos); toGoal.LenSq() > 1e-12 {
		dir := toGoal.Norm()
		v := pole.Sub(upperL.Pos)
		flippedPole := upperL.Pos.Add(dir.Scale(2 * v.Dot(dir))).Sub(v)
		_, _, uDelta2, lDelta2 := anim3d.SolveTwoBoneIK(upperL.Pos, lowerPos, endPos, goal, flippedPole)
		u2 := uDelta2.Mul(upperL.Rot).Norm()
		l2 := u2.Inverse().Mul(lDelta2).Mul(u2).Mul(lowerL.Rot).Norm()
		if candU, candL, candDist := runCCD(u2, l2, false); candDist < bestDist-ikLimitImproveEps {
			bestU, bestL, bestDist = candU, candL, candDist
			if bestDist <= tol {
				return bestU, bestL
			}
		}
	}

	// If lower has a hinge limit and neither pole-aligned solve reached goal (for example a pole perpendicular to the hinge plane), seed lower inside its allowed range and aim upper first.
	if lowerLim != nil && lowerLim.Axis != nil && lowerLim.Max != nil {
		minDeg := float32(-180)
		if lowerLim.Min != nil {
			minDeg = *lowerLim.Min
		}
		maxDeg := *lowerLim.Max
		var seeds [2]float32
		nSeeds := 0
		switch {
		case minDeg >= 0:
			if mid := 0.5 * (minDeg + maxDeg); mid > 0 {
				seeds[0] = mid
				nSeeds = 1
			}
		case maxDeg <= 0:
			if mid := 0.5 * (minDeg + maxDeg); mid < 0 {
				seeds[0] = mid
				nSeeds = 1
			}
		default:
			seeds[0] = min(maxDeg, 45)
			seeds[1] = max(minDeg, -45)
			nSeeds = 2
		}
		axis := ikNormAxis(*lowerLim.Axis)
		const degToRad = float32(math.Pi / 180)
		for _, seedDeg := range seeds[:nSeeds] {
			seedLower := restLower.Mul(math3d.QuatFromAxisAngle(axis, seedDeg*degToRad)).Norm()
			if candU, candL, candDist := runCCD(restUpper, seedLower, true); candDist < bestDist-ikLimitImproveEps {
				bestU, bestL, bestDist = candU, candL, candDist
				if bestDist <= tol {
					return bestU, bestL
				}
			}
		}
	}

	return bestU, bestL
}

func ikNormAxis(a [3]float32) math3d.Vec3 {
	ax, ay, az := float64(a[0]), float64(a[1]), float64(a[2])
	lenSq := ax*ax + ay*ay + az*az
	if lenSq <= 1e-12 {
		return math3d.Vec3{}
	}
	inv := 1 / math.Sqrt(lenSq)
	return math3d.Vec3{X: float32(ax * inv), Y: float32(ay * inv), Z: float32(az * inv)}
}

func ikArbitraryPerp(unitAxis math3d.Vec3) math3d.Vec3 {
	ref := math3d.Vec3Up()
	if math.Abs(float64(unitAxis.Dot(ref))) > 0.9 {
		ref = math3d.Vec3Right()
	}
	return unitAxis.Cross(ref).Norm()
}

func ikQuatFromTo(from, to, fallbackAxis math3d.Vec3) math3d.Quat {
	a := from.Norm()
	b := to.Norm()
	if a.LenSq() < 1e-12 || b.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	dot := a.Dot(b)
	c := a.Cross(b)
	if c.LenSq() < 1e-14 {
		if dot >= 0 {
			return math3d.QuatIdentity()
		}
		axis := fallbackAxis
		if axis.LenSq() < 1e-12 || math.Abs(float64(axis.Norm().Dot(a))) > 0.99 {
			axis = ikArbitraryPerp(a)
		}
		return math3d.QuatFromAxisAngle(axis, math.Pi)
	}
	return math3d.Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1 + dot}.Norm()
}
