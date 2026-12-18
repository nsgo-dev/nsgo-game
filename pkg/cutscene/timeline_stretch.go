package cutscene

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// stretchTrackRuntime is one "stretch" track as the player solves it. resolved reports that object and every clip's target have a scene3d node or a scene object to read and write; a player built without a scene leaves it false and the track does nothing.
type stretchTrackRuntime struct {
	track      *Track
	resolved   bool
	restLength float32
}

// initStretchTrack checks stretch track ti against the scene when there is one (object and every clip's target exist, and no clip's target is object or one of its descendants), captures restLength in object's parent space when omitted, and records it for evalStretch in file order.
func (p *TimelinePlayer) initStretchTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	if !p.hasTransform3D(tr.Object) {
		if hasScene3D {
			return timelineFieldError(loaderr.Path("tracks", ti, "object"), fmt.Sprintf("cutscene: track %d (stretch): 3D scene has no object %q", ti, tr.Object))
		}
		resolved = false
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		if !p.hasTransform3D(cl.Target) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no stretch target %q", ti, ci, clipLabelForErr(cl, ci), cl.Target))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Target, tr.Object) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): stretch target %q is the object or a descendant of object %q", ti, ci, clipLabelForErr(cl, ci), cl.Target, tr.Object))
		}
	}
	var restLength float32
	if tr.RestLength != nil {
		restLength = *tr.RestLength
	} else if resolved && len(tr.Clips) > 0 {
		if parentInv, ok := p.parentWorldMatrix3D(tr.Object).Inverse(); ok {
			goalP := parentInv.TransformPoint(p.stretchGoalWorld(&tr.Clips[0]))
			if d := goalP.Sub(p.localTransform3D(tr.Object).Pos).Len(); !math.IsNaN(float64(d)) && !math.IsInf(float64(d), 0) {
				restLength = d
			}
		}
	}
	p.stretchTracks = append(p.stretchTracks, stretchTrackRuntime{track: tr, resolved: resolved, restLength: restLength})
	return nil
}

// initialLocalScale3D returns object id's local scale at NewTimelinePlayer, the rest scale a stretch track scales from.
func (p *TimelinePlayer) initialLocalScale3D(id string) math3d.Vec3 {
	if tr, ok := p.initNodes3D[id]; ok {
		return tr.Scale
	}
	if d, ok := p.initDoc3D[id]; ok {
		sx, sy, sz := float32(1), float32(1), float32(1)
		if d.scaleX != nil {
			sx = *d.scaleX
		}
		if d.scaleY != nil {
			sy = *d.scaleY
		}
		if d.scaleZ != nil {
			sz = *d.scaleZ
		}
		return math3d.Vec3{X: sx, Y: sy, Z: sz}
	}
	return math3d.Vec3{X: 1, Y: 1, Z: 1}
}

// restoreStretchTracks puts the local rotation and scale of every stretch track's object back to their values at construction, so each applyPose solves from what earlier tracks give at that time and not from the previous frame's solution, keeping Seek(t) equal to stepping to t.
func (p *TimelinePlayer) restoreStretchTracks() {
	for i := range p.stretchTracks {
		rt := &p.stretchTracks[i]
		if !rt.resolved {
			continue
		}
		id := rt.track.Object
		if n := p.nodes3D[id]; n != nil {
			if initTr, ok := p.initNodes3D[id]; ok {
				n.Local.Rot = initTr.Rot
				n.Local.Scale = initTr.Scale
			}
		}
		if o := p.docObjects[id]; o != nil {
			if initD, ok := p.initDoc3D[id]; ok {
				o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
				o.ScaleX, o.ScaleY, o.ScaleZ = initD.scaleX, initD.scaleY, initD.scaleZ
			}
		}
	}
}

// evalStretch solves each stretch track's clip active at at, in file order, after aim tracks and before ik and camera tracks.
func (p *TimelinePlayer) evalStretch(at time.Duration) {
	for i := range p.stretchTracks {
		rt := &p.stretchTracks[i]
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
				p.solveStretch(rt, cl, weight)
			}
			break
		}
	}
}

func (p *TimelinePlayer) stretchGoalWorld(cl *Clip) math3d.Vec3 {
	if cl.TargetPos != nil {
		return vec3FromArr(*cl.TargetPos)
	}
	return p.worldMatrix3D(cl.Target).TransformPoint(math3d.Vec3{})
}

// stretchAxisBasis returns the local unit direction of axis, its component index (0=X, 1=Y, 2=Z) and the indices of the two perpendicular axes ("x" then "z" in volume terms).
func stretchAxisBasis(axis string) (localAxis math3d.Vec3, stretchIdx, other1Idx, other2Idx int) {
	switch axis {
	case "x":
		return math3d.Vec3{X: 1}, 0, 1, 2
	case "-x":
		return math3d.Vec3{X: -1}, 0, 1, 2
	case "z":
		return math3d.Vec3{Z: 1}, 2, 0, 1
	case "-z":
		return math3d.Vec3{Z: -1}, 2, 0, 1
	case "-y":
		return math3d.Vec3{Y: -1}, 1, 0, 2
	default:
		return math3d.Vec3{Y: 1}, 1, 0, 2
	}
}

// solveStretch turns rt.track.Object by the shortest swing in its parent's space so its local axis points at cl's goal (keeping twist about the axis), and scales it along the axis to span the distance while applying volume preservation on the perpendicular axes, blended over the current local rotation and scale by weight.
func (p *TimelinePlayer) solveStretch(rt *stretchTrackRuntime, cl *Clip, weight float64) {
	const minStretchDist = 1e-6
	if !(rt.restLength > minStretchDist) || math.IsInf(float64(rt.restLength), 0) {
		return
	}
	parentInv, ok := p.parentWorldMatrix3D(rt.track.Object).Inverse()
	if !ok {
		return
	}
	curLocal := p.localTransform3D(rt.track.Object)
	goalP := parentInv.TransformPoint(p.stretchGoalWorld(cl))
	dir := goalP.Sub(curLocal.Pos)
	d := dir.Len()
	if !(d > minStretchDist) || math.IsInf(float64(d), 0) {
		return
	}

	localAxis, stretchIdx, other1Idx, other2Idx := stretchAxisBasis(rt.track.Axis)
	curRot := curLocal.Rot.Norm()
	curAxisDir := curRot.RotateVec3(localAxis)
	newRot := shortestArc(curAxisDir, dir).Mul(curRot).Norm()

	restVec := p.initialLocalScale3D(rt.track.Object)
	restArr := [3]float32{restVec.X, restVec.Y, restVec.Z}
	scaleArr := [3]float32{curLocal.Scale.X, curLocal.Scale.Y, curLocal.Scale.Z}

	ratio := float64(d) / float64(rt.restLength)
	scaleArr[stretchIdx] = float32(float64(restArr[stretchIdx]) * ratio)

	bulge := 1.0
	if cl.Bulge != nil {
		bulge = float64(*cl.Bulge)
	}
	switch rt.track.Volume {
	case "", "xz":
		f := math.Pow(1.0/ratio, bulge/2.0)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return
		}
		scaleArr[other1Idx] = float32(float64(restArr[other1Idx]) * f)
		scaleArr[other2Idx] = float32(float64(restArr[other2Idx]) * f)
	case "x":
		f := math.Pow(1.0/ratio, bulge)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return
		}
		scaleArr[other1Idx] = float32(float64(restArr[other1Idx]) * f)
	case "z":
		f := math.Pow(1.0/ratio, bulge)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return
		}
		scaleArr[other2Idx] = float32(float64(restArr[other2Idx]) * f)
	case "none":
	}
	for _, s := range scaleArr {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			return
		}
	}
	newScale := math3d.Vec3{X: scaleArr[0], Y: scaleArr[1], Z: scaleArr[2]}

	if weight < 1 {
		w := float32(weight)
		newRot = curRot.Slerp(newRot, w).Norm()
		newScale = curLocal.Scale.Lerp(newScale, w)
	}
	p.writeLocalRot3D(rt.track.Object, newRot)
	p.writeLocalScale3D(rt.track.Object, newScale)
}
