package cutscene

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

type aimTrackRuntime struct {
	track    *Track
	resolved bool
}

func (p *TimelinePlayer) initAimTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	if !p.hasTransform3D(tr.Target) {
		if hasScene3D {
			return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (aim): 3D scene has no object %q", ti, tr.Target))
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
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (aim): 3D scene has no target %q", ti, ci, cl.Target))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Target, tr.Target) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (aim): target %q is the object or a descendant of the object it aims", ti, ci, cl.Target))
		}
	}
	idx := len(p.aimTracks)
	p.aimTracks = append(p.aimTracks, aimTrackRuntime{track: tr, resolved: resolved})
	p.constraintOrder = append(p.constraintOrder, constraintTrackRef{kind: TrackAim, index: idx})
	return nil
}

func (p *TimelinePlayer) restoreAimTracks() {
	for i := range p.aimTracks {
		rt := &p.aimTracks[i]
		if !rt.resolved {
			continue
		}
		if n := p.nodes3D[rt.track.Target]; n != nil {
			if initTr, ok := p.initNodes3D[rt.track.Target]; ok {
				n.Local.Rot = initTr.Rot
			}
		}
		if o := p.docObjects[rt.track.Target]; o != nil {
			if initD, ok := p.initDoc3D[rt.track.Target]; ok {
				o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
			}
		}
	}
}

func (p *TimelinePlayer) evalAimTrack(rt *aimTrackRuntime, at time.Duration) {
	if !rt.resolved {
		return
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
			p.solveAim(rt.track, cl, weight, at)
		}
		break
	}
}

func (p *TimelinePlayer) solveAim(tr *Track, cl *Clip, weight float64, at time.Duration) {
	world := p.worldMatrix3D(tr.Target)
	pos, current, _, ok := world.Decompose()
	if !ok {
		return
	}
	var target math3d.Vec3
	if cl.TargetPos != nil {
		target = vec3FromArr(*cl.TargetPos)
	} else {
		target = p.worldMatrix3D(cl.Target).TransformPoint(math3d.Vec3Zero())
	}
	target = target.Add(vec3Opt(cl.Offset))
	dir := target.Sub(pos)
	if dir.LenSq() < 1e-10 {
		return
	}
	desired := math3d.LookRotation(dir, math3d.Vec3Up())
	if cl.Axis == "yaw" {
		currentForward := current.Norm().RotateVec3(math3d.Vec3Forward())
		fromYaw, fromOK := yawFromDirXZ(currentForward)
		toYaw, toOK := yawFromDirXZ(dir)
		if !fromOK || !toOK {
			return
		}
		delta := float32(math.Remainder(float64(toYaw-fromYaw), 2*math.Pi))
		desired = math3d.QuatFromAxisAngle(math3d.Vec3Up(), delta).Mul(current).Norm()
	}
	parent := p.parentWorldMatrix3D(tr.Target)
	_, parentRot, _, ok := parent.Decompose()
	if !ok {
		parentRot = math3d.QuatIdentity()
	}
	local := parentRot.Inverse().Mul(desired).Norm()
	currentLocal := p.localTransform3D(tr.Target).Rot
	if weight < 1 {
		local = currentLocal.Slerp(local, float32(weight)).Norm()
	}
	p.writeLocalRot3D(tr.Target, local)
	_ = at
}
