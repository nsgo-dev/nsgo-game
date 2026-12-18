package cutscene

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	copyAxisX uint8 = 1 << iota
	copyAxisY
	copyAxisZ
	copyAxisAll = copyAxisX | copyAxisY | copyAxisZ
)

// parseCopyAxes parses an axis mask containing only distinct lowercase letters from "xyz" (empty returns 0, true).
func parseCopyAxes(s string) (uint8, bool) {
	var mask uint8
	for i := range len(s) {
		var bit uint8
		switch s[i] {
		case 'x':
			bit = copyAxisX
		case 'y':
			bit = copyAxisY
		case 'z':
			bit = copyAxisZ
		default:
			return 0, false
		}
		if mask&bit != 0 {
			return 0, false
		}
		mask |= bit
	}
	return mask, true
}

// constraintTrackRef orders "aim" and "copy" tracks in a single file-ordered pass during applyPose3D.
type constraintTrackRef struct {
	kind  TrackKind
	index int
}

// copyTrackRuntime is one "copy" track as the player evaluates it. resolved reports that the constrained object and every clip's source object have a scene3d node or a scene object to read and write; a player built without a scene leaves it false and the track does nothing.
type copyTrackRuntime struct {
	track       *Track
	resolved    bool
	writesLoc   bool
	writesRot   bool
	writesScale bool
}

// initCopyTrack checks copy track ti against the 3D scene when there is one (the constrained object and every clip's source object exist, and no clip's source is the constrained object or a descendant of it) and records the track in file order alongside aim tracks.
func (p *TimelinePlayer) initCopyTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	if !p.hasTransform3D(tr.Target) {
		if hasScene3D {
			return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (copy): 3D scene has no object %q", ti, tr.Target))
		}
		resolved = false
	}
	var writesLoc, writesRot, writesScale bool
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Location != "" {
			writesLoc = true
		}
		if cl.Rotation != "" {
			writesRot = true
		}
		if cl.Scale != "" {
			writesScale = true
		}
		if !p.hasTransform3D(cl.Target) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no copy source %q", ti, ci, clipLabelForErr(cl, ci), cl.Target))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Target, tr.Target) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): copy source %q is the constrained object %q or a descendant of it", ti, ci, clipLabelForErr(cl, ci), cl.Target, tr.Target))
		}
	}
	idx := len(p.copyTracks)
	p.copyTracks = append(p.copyTracks, copyTrackRuntime{
		track:       tr,
		resolved:    resolved,
		writesLoc:   writesLoc,
		writesRot:   writesRot,
		writesScale: writesScale,
	})
	p.constraintOrder = append(p.constraintOrder, constraintTrackRef{kind: TrackCopy, index: idx})
	return nil
}

// isAffectedByCopyTrack reports whether id or any of its authored ancestors is driven by a resolved copy track.
func (p *TimelinePlayer) isAffectedByCopyTrack(id string) bool {
	for i := range p.copyTracks {
		rt := &p.copyTracks[i]
		if rt.resolved && p.isSelfOrDescendant3D(id, rt.track.Target) {
			return true
		}
	}
	return false
}

// restoreCopyTracks resets only the transform channels that each copy track writes on its constrained object back to their values at NewTimelinePlayer, so each frame evaluates from the pose earlier tracks give and Seek(t) matches stepping to t.
func (p *TimelinePlayer) restoreCopyTracks() {
	for i := range p.copyTracks {
		rt := &p.copyTracks[i]
		if !rt.resolved {
			continue
		}
		id := rt.track.Target
		if n := p.nodes3D[id]; n != nil {
			if initTr, ok := p.initNodes3D[id]; ok {
				if rt.writesLoc {
					n.Local.Pos = initTr.Pos
				}
				if rt.writesRot {
					n.Local.Rot = initTr.Rot
				}
				if rt.writesScale {
					n.Local.Scale = initTr.Scale
				}
			}
		}
		if o := p.docObjects[id]; o != nil {
			if initD, ok := p.initDoc3D[id]; ok {
				if rt.writesLoc {
					o.X, o.Y, o.PosZ = initD.x, initD.y, initD.z
				}
				if rt.writesRot {
					o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
				}
				if rt.writesScale {
					o.ScaleX, o.ScaleY, o.ScaleZ = initD.scaleX, initD.scaleY, initD.scaleZ
				}
			}
		}
	}
}

// evalConstraints evaluates all aim and copy tracks in a single file-ordered pass.
func (p *TimelinePlayer) evalConstraints(at time.Duration) {
	for _, ref := range p.constraintOrder {
		switch ref.kind {
		case TrackAim:
			p.evalAimTrack(&p.aimTracks[ref.index], at)
		case TrackCopy:
			p.evalCopyTrack(&p.copyTracks[ref.index], at)
		}
	}
}

func (p *TimelinePlayer) evalCopyTrack(rt *copyTrackRuntime, at time.Duration) {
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
		if cl.Influence != nil {
			weight *= float64(*cl.Influence)
		}
		if weight > 0 {
			p.solveCopy(rt.track, cl, weight)
		}
		break
	}
}

// solveCopy copies the listed channels of cl's source's world transform onto tr.Target, written into tr.Target's parent space and blended from its current local transform by weight.
//
// Location maps through the inverse parent world matrix directly, so it is exact under any invertible parent chain. Rotation and scale require the source, object and parent-relative matrices to decompose into translation, rotation and scale; a sheared or singular frame skips those channels rather than writing a corrupted pose.
func (p *TimelinePlayer) solveCopy(tr *Track, cl *Clip, weight float64) {
	locMask, _ := parseCopyAxes(cl.Location)
	rotMask, _ := parseCopyAxes(cl.Rotation)
	scaleMask, _ := parseCopyAxes(cl.Scale)
	if locMask == 0 && rotMask == 0 && scaleMask == 0 {
		return
	}
	if weight > 1 {
		weight = 1
	}
	w := float32(weight)
	addMode := cl.Mix == "add"

	parentInv, ok := p.parentWorldMatrix3D(tr.Target).Inverse()
	if !ok {
		return
	}
	srcWorld := p.worldMatrix3D(cl.Target)
	ownWorld := p.worldMatrix3D(tr.Target)
	local := p.localTransform3D(tr.Target)

	if locMask != 0 {
		srcPosW := srcWorld.TransformPoint(math3d.Vec3Zero())
		curPosW := ownWorld.TransformPoint(math3d.Vec3Zero())
		off := vec3Opt(cl.Offset)
		wantPosW := curPosW
		if locMask&copyAxisX != 0 {
			if addMode {
				wantPosW.X = curPosW.X + srcPosW.X + off.X
			} else {
				wantPosW.X = srcPosW.X + off.X
			}
		}
		if locMask&copyAxisY != 0 {
			if addMode {
				wantPosW.Y = curPosW.Y + srcPosW.Y + off.Y
			} else {
				wantPosW.Y = srcPosW.Y + off.Y
			}
		}
		if locMask&copyAxisZ != 0 {
			if addMode {
				wantPosW.Z = curPosW.Z + srcPosW.Z + off.Z
			} else {
				wantPosW.Z = srcPosW.Z + off.Z
			}
		}
		lp := parentInv.TransformPoint(wantPosW)
		if weight < 1 {
			lp = local.Pos.Lerp(lp, w)
		}
		p.writeLocalPos3D(tr.Target, lp)
	}

	if rotMask == 0 && scaleMask == 0 {
		return
	}

	_, srcRotW, srcScaleW, okSrc := srcWorld.Decompose()
	_, curRotW, curScaleW, okOwn := ownWorld.Decompose()
	if !okSrc || !okOwn {
		return
	}
	srcRotW = srcRotW.Norm()
	curRotW = curRotW.Norm()

	wantRotW := curRotW
	if rotMask != 0 {
		if rotMask == copyAxisAll {
			if addMode {
				wantRotW = srcRotW.Mul(curRotW).Norm()
			} else {
				wantRotW = srcRotW
			}
		} else {
			cx, cy, cz := sceneEulerXYZ(curRotW)
			sx, sy, sz := sceneEulerXYZ(srcRotW)
			wx, wy, wz := cx, cy, cz
			if rotMask&copyAxisX != 0 {
				if addMode {
					wx = cx + sx
				} else {
					wx = sx
				}
			}
			if rotMask&copyAxisY != 0 {
				if addMode {
					wy = cy + sy
				} else {
					wy = sy
				}
			}
			if rotMask&copyAxisZ != 0 {
				if addMode {
					wz = cz + sz
				} else {
					wz = sz
				}
			}
			wantRotW = sceneRotRadToQuat(wx, wy, wz)
		}
	}

	wantScaleW := curScaleW
	if scaleMask != 0 {
		if scaleMask&copyAxisX != 0 {
			if addMode {
				wantScaleW.X = curScaleW.X * srcScaleW.X
			} else {
				wantScaleW.X = srcScaleW.X
			}
		}
		if scaleMask&copyAxisY != 0 {
			if addMode {
				wantScaleW.Y = curScaleW.Y * srcScaleW.Y
			} else {
				wantScaleW.Y = srcScaleW.Y
			}
		}
		if scaleMask&copyAxisZ != 0 {
			if addMode {
				wantScaleW.Z = curScaleW.Z * srcScaleW.Z
			} else {
				wantScaleW.Z = srcScaleW.Z
			}
		}
	}

	wantMat := math3d.Transform{Rot: wantRotW, Scale: wantScaleW}.ToMat4()
	_, lr, ls, ok := parentInv.Mul(wantMat).Decompose()
	if !ok {
		return
	}
	lr = lr.Norm()
	if rotMask != 0 {
		if weight < 1 {
			lr = local.Rot.Slerp(lr, w).Norm()
		}
		p.writeCopyLocalRot3D(tr.Target, lr)
	}
	if scaleMask != 0 {
		if weight < 1 {
			ls = local.Scale.Lerp(ls, w)
		}
		p.writeLocalScale3D(tr.Target, ls)
	}
}

func (p *TimelinePlayer) writeCopyLocalRot3D(id string, q math3d.Quat) {
	if n := p.nodes3D[id]; n != nil {
		n.Local.Rot = q
	}
	if o := p.docObjects[id]; o != nil {
		o.RotX, o.RotY, o.RotZ = sceneEulerXYZ(q)
	}
}

func (p *TimelinePlayer) writeLocalScale3D(id string, scale math3d.Vec3) {
	if n := p.nodes3D[id]; n != nil {
		n.Local.Scale = scale
	}
	if o := p.docObjects[id]; o != nil {
		sx, sy, sz := scale.X, scale.Y, scale.Z
		o.ScaleX, o.ScaleY, o.ScaleZ = &sx, &sy, &sz
	}
}

// sceneRotRadToQuat composes fixed-axis X, Y, Z Euler angles (in radians) into a unit quaternion Rz * Ry * Rx, matching sceneformat.ObjectLocalTransform3D.
func sceneRotRadToQuat(x, y, z float32) math3d.Quat {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, x)
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, y)
	rz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, z)
	return rz.Mul(ry).Mul(rx).Norm()
}

// sceneEulerXYZ decomposes q into fixed-axis X, Y, Z Euler angles (rotX, rotY, rotZ) in radians such that Rz(z)*Ry(y)*Rx(x) reproduces q. Of the two equivalent decompositions (x, y, z) and (x+pi, pi-y, z+pi) mod 2pi, it picks the one with smaller squared angle norm so rotations past +-90 degrees about Y keep small X and Z angles instead of flipping both by 180 degrees.
func sceneEulerXYZ(q math3d.Quat) (x, y, z float32) {
	x1, y1, z1 := sceneRotFromQuat(q)
	ax1 := math.Remainder(float64(x1), 2*math.Pi)
	ay1 := math.Remainder(float64(y1), 2*math.Pi)
	az1 := math.Remainder(float64(z1), 2*math.Pi)
	ax2 := math.Remainder(ax1+math.Pi, 2*math.Pi)
	ay2 := math.Remainder(math.Pi-ay1, 2*math.Pi)
	az2 := math.Remainder(az1+math.Pi, 2*math.Pi)
	n1 := ax1*ax1 + ay1*ay1 + az1*az1
	n2 := ax2*ax2 + ay2*ay2 + az2*az2
	if n2 < n1-1e-6 {
		return float32(ax2), float32(ay2), float32(az2)
	}
	return float32(ax1), float32(ay1), float32(az1)
}
