package cutscene

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// The cutscene's Path3D adapter is the curve a splineik track fits its chain to.
var _ anim3d.SplineIKCurve = (*path3DCurve)(nil)

// splineIKTrackRuntime is one "splineik" track as the player solves it. resolved reports that every chain object has a scene3d node or a scene object to read and write and that every clip's path is a Path3D; a player built without a scene leaves it false and the track does nothing.
type splineIKTrackRuntime struct {
	track    *Track
	resolved bool
}

// initSplineIKTrack checks splineik track ti against the scene when there is one (every chain object exists, each is the direct child of the one before, every joint but the tip scales every axis alike, and every clip's path is a Path3D) and records it for evalSplineIK in file order.
func (p *TimelinePlayer) initSplineIKTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	for k, id := range tr.Chain {
		if !p.hasTransform3D(id) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "chain", k), fmt.Sprintf("cutscene: track %d (splineik): 3D scene has no chain object %q", ti, id))
			}
			resolved = false
		}
	}
	if resolved {
		for k := 1; k < len(tr.Chain); k++ {
			if !p.isParent3D(tr.Chain[k], tr.Chain[k-1]) {
				return timelineFieldError(loaderr.Path("tracks", ti, "chain", k), fmt.Sprintf("cutscene: track %d (splineik): chain[%d] %q is not a child of chain[%d] %q", ti, k, tr.Chain[k], k-1, tr.Chain[k-1]))
			}
		}
		for k, id := range tr.Chain[:len(tr.Chain)-1] {
			if s := p.localTransform3D(id).Scale; !uniformScale(s) {
				return timelineFieldError(loaderr.Path("tracks", ti, "chain", k), fmt.Sprintf("cutscene: track %d (splineik): chain[%d] %q has non-uniform scale [%g, %g, %g]; every splineik joint but the tip must scale every axis alike", ti, k, id, s.X, s.Y, s.Z))
			}
		}
	}
	if hasScene3D {
		for ci := range tr.Clips {
			if err := p.ensurePath3D(ti, ci, tr.Clips[ci].Path); err != nil {
				return err
			}
		}
	} else {
		resolved = false
	}
	p.splineIKTracks = append(p.splineIKTracks, splineIKTrackRuntime{track: tr, resolved: resolved})
	return nil
}

// restoreSplineIKJoints puts the root's local position and the local rotation of every joint but the tip back to their values at construction, so each applyPose solves from what the other tracks give at that time and not from the previous frame's solution, which keeps Seek(t) equal to stepping to t.
func (p *TimelinePlayer) restoreSplineIKJoints() {
	for i := range p.splineIKTracks {
		rt := &p.splineIKTracks[i]
		if !rt.resolved {
			continue
		}
		chain := rt.track.Chain
		for k, id := range chain[:len(chain)-1] {
			if n := p.nodes3D[id]; n != nil {
				if initTr, ok := p.initNodes3D[id]; ok {
					n.Local.Rot = initTr.Rot
					if k == 0 {
						n.Local.Pos = initTr.Pos
					}
				}
			}
			if o := p.docObjects[id]; o != nil {
				if initD, ok := p.initDoc3D[id]; ok {
					o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
					if k == 0 {
						o.X, o.Y, o.PosZ = initD.x, initD.y, initD.z
					}
				}
			}
		}
	}
}

// evalSplineIK solves each splineik track's clip active at at, in file order, after the ik tracks.
func (p *TimelinePlayer) evalSplineIK(at time.Duration) {
	for i := range p.splineIKTracks {
		rt := &p.splineIKTracks[i]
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
				p.solveSplineIK(rt.track, cl, splineIKDistance(cl, at-start), weight)
			}
			break
		}
	}
}

// splineIKDistance returns the arc length the chain's root sits at local time local into cl: Distance (default 0), moving to ToDistance over the clip with cl's easing when it is set.
func splineIKDistance(cl *Clip, local time.Duration) float32 {
	var from float32
	if cl.Distance != nil {
		from = *cl.Distance
	}
	if cl.ToDistance == nil {
		return from
	}
	u := 1.0
	if dur := time.Duration(cl.Duration); dur > 0 {
		u = float64(local) / float64(dur)
	}
	return from + (*cl.ToDistance-from)*float32(cl.Easing.At(u))
}

// solveSplineIK lays tr's chain along cl's path with its root at arc length dist, blended over the current local transforms by weight.
//
// The chain's rest positions come from the joints' local transforms in the space of the root's parent and are mapped to the world with the parent's world matrix, where the path and its arc lengths live; anim3d.SolveSplineIK fits them there and the fitted positions are mapped back. The root's local position is set to its fitted point, and each joint but the tip gets the shortest-arc rotation, taken in its parent's space, that turns its bone onto the fitted direction. Every joint but the tip scales every axis alike (NewTimelinePlayer and game check require it), so a rotation keeps its bone's length and the bones land on the fitted points.
func (p *TimelinePlayer) solveSplineIK(tr *Track, cl *Clip, dist float32, weight float64) {
	curve := p.paths3D[cl.Path]
	parentW := p.parentWorldMatrix3D(tr.Chain[0])
	parentInv, ok := parentW.Inverse()
	if curve == nil || !ok {
		return
	}
	n := len(tr.Chain)
	locals := make([]math3d.Transform, n)
	rest := make([]math3d.Vec3, n)
	m := math3d.Mat4Identity()
	for k, id := range tr.Chain {
		locals[k] = p.localTransform3D(id)
		rest[k] = parentW.TransformPoint(m.TransformPoint(locals[k].Pos))
		m = m.Mul(locals[k].ToMat4())
	}
	fitted := anim3d.SolveSplineIK(rest, curve, dist)
	for k := range fitted {
		fitted[k] = parentInv.TransformPoint(fitted[k])
	}

	rootPos := fitted[0]
	rots := make([]math3d.Quat, n-1)
	parentM := math3d.Mat4Identity()
	for k := range rots {
		local := locals[k]
		if k == 0 {
			local.Pos = rootPos
		}
		toParent, ok := parentM.Inverse()
		if !ok {
			return
		}
		jointM := parentM.Mul(local.ToMat4())
		bone := toParent.TransformDir(jointM.TransformDir(locals[k+1].Pos))
		want := toParent.TransformDir(fitted[k+1].Sub(jointM.TransformPoint(math3d.Vec3{})))
		local.Rot = shortestArc(bone, want).Mul(local.Rot).Norm()
		rots[k] = local.Rot
		parentM = parentM.Mul(local.ToMat4())
	}

	if weight < 1 {
		w := float32(weight)
		rootPos = locals[0].Pos.Lerp(rootPos, w)
		for k := range rots {
			rots[k] = locals[k].Rot.Slerp(rots[k], w).Norm()
		}
	}
	p.writeLocalPos3D(tr.Chain[0], rootPos)
	for k, q := range rots {
		p.writeLocalRot3D(tr.Chain[k], q)
	}
}

// writeLocalPos3D sets id's local position on its scene3d node and on its scene object, as writeActor3D writes both.
func (p *TimelinePlayer) writeLocalPos3D(id string, pos math3d.Vec3) {
	if n := p.nodes3D[id]; n != nil {
		n.Local.Pos = pos
	}
	if o := p.docObjects[id]; o != nil {
		o.X, o.Y, o.PosZ = pos.X, pos.Y, pos.Z
	}
}

// shortestArc returns the smallest rotation that turns the direction of from onto the direction of to, or identity when either is zero. Opposite directions turn half a turn about an axis perpendicular to from.
func shortestArc(from, to math3d.Vec3) math3d.Quat {
	a, b := from.Norm(), to.Norm()
	if a.LenSq() < 1e-12 || b.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	dot := a.Dot(b)
	c := a.Cross(b)
	if c.LenSq() < 1e-14 {
		if dot >= 0 {
			return math3d.QuatIdentity()
		}
		axis := a.Cross(math3d.Vec3Up())
		if axis.LenSq() < 1e-6 {
			axis = a.Cross(math3d.Vec3Right())
		}
		return math3d.QuatFromAxisAngle(axis.Norm(), math.Pi)
	}
	return math3d.Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1 + dot}.Norm()
}
