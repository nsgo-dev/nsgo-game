package cutscene

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

type parentClipRuntime struct {
	offset    math3d.Mat4
	hasOffset bool
	heldWorld math3d.Mat4
	hasHeld   bool
}

// parentTrackRuntime is one "parent" track as the player evaluates it. resolved reports that target and every clip's parent have a scene3d node or a scene object to read and write; a player built without a scene leaves it false and the track does nothing.
type parentTrackRuntime struct {
	trackIndex int
	track      *Track
	resolved   bool
	clips      []parentClipRuntime
}

// initParentTrack checks parent track ti against the scene when there is one (target and every clip's parent exist, and no clip's parent is target or below it in the scene hierarchy) and records it for evalParent in file order.
func (p *TimelinePlayer) initParentTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	if !p.hasTransform3D(tr.Target) {
		if hasScene3D {
			return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (parent): 3D scene has no object %q", ti, tr.Target))
		}
		resolved = false
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if !p.hasTransform3D(cl.Parent) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "parent"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D scene has no parent object %q", ti, ci, clipLabelForErr(cl, ci), cl.Parent))
			}
			resolved = false
			continue
		}
		if resolved && p.isSelfOrDescendant3D(cl.Parent, tr.Target) {
			return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "parent"), fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q is target %q or a descendant of it (cycle)", ti, ci, clipLabelForErr(cl, ci), cl.Parent, tr.Target))
		}
	}
	p.parentTracks = append(p.parentTracks, parentTrackRuntime{
		trackIndex: ti,
		track:      tr,
		resolved:   resolved,
		clips:      make([]parentClipRuntime, len(tr.Clips)),
	})
	return nil
}

type parentEvent struct {
	at        time.Duration
	isStart   bool
	parentIdx int
	clipIdx   int
}

// prepareParentTracks checks cross-track parent cycles and decomposability, and precomputes each clip's keepWorld offset (at clip start) and hold release pose (at clip end) from the timeline's deterministic poses so Seek(t) equals stepping to t.
func (p *TimelinePlayer) prepareParentTracks() error {
	if !p.mode3D || len(p.parentTracks) == 0 {
		return nil
	}
	anyResolved := false
	for i := range p.parentTracks {
		if p.parentTracks[i].resolved {
			anyResolved = true
			break
		}
	}
	if !anyResolved {
		return nil
	}

	if err := p.checkParentTrackCycles(); err != nil {
		return err
	}

	// Refuse a parent whose initial world matrix is singular or cannot be decomposed under the child's authored parent.
	for i := range p.parentTracks {
		rt := &p.parentTracks[i]
		if !rt.resolved {
			continue
		}
		childID := rt.track.Target
		for ci := range rt.track.Clips {
			cl := &rt.track.Clips[ci]
			if err := p.checkParentDecomposable(rt.trackIndex, ci, cl, childID); err != nil {
				return err
			}
		}
	}

	var events []parentEvent
	for pi := range p.parentTracks {
		rt := &p.parentTracks[pi]
		if !rt.resolved {
			continue
		}
		for ci := range rt.track.Clips {
			cl := &rt.track.Clips[ci]
			start := time.Duration(cl.Start)
			end := start + time.Duration(cl.Duration)
			events = append(events, parentEvent{
				at:        start,
				isStart:   true,
				parentIdx: pi,
				clipIdx:   ci,
			})
			if cl.effectiveHold(false) {
				events = append(events, parentEvent{
					at:        end,
					isStart:   false,
					parentIdx: pi,
					clipIdx:   ci,
				})
			}
		}
	}

	slices.SortFunc(events, func(a, b parentEvent) int {
		if c := cmp.Compare(a.at, b.at); c != 0 {
			return c
		}
		// At the same timestamp, process clip end (hold release) before clip start (next handoff).
		if a.isStart != b.isStart {
			if !a.isStart {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.parentIdx, b.parentIdx); c != 0 {
			return c
		}
		return cmp.Compare(a.clipIdx, b.clipIdx)
	})

	defer func() {
		p.restorePrecompute3D()
		p.resetSimulationAfterPrecompute()
	}()

	for _, ev := range events {
		rt := &p.parentTracks[ev.parentIdx]
		cl := &rt.track.Clips[ev.clipIdx]
		childID := rt.track.Target
		parentID := cl.Parent
		field := loaderr.Path("tracks", rt.trackIndex, "clips", ev.clipIdx, "parent")

		if ev.isStart {
			p.poseTransforms3DAt(ev.at, ev.parentIdx, false)
			// If the immediately preceding clip on this same track holds its release pose, a keepWorld: true clip starts from that held pose.
			if cl.EffectiveKeepWorld() && ev.clipIdx > 0 && rt.track.Clips[ev.clipIdx-1].effectiveHold(false) && rt.clips[ev.clipIdx-1].hasHeld {
				p.writeWorldMatrix3D(childID, rt.clips[ev.clipIdx-1].heldWorld)
			}
			if err := p.checkParentDecomposable(rt.trackIndex, ev.clipIdx, cl, childID); err != nil {
				return err
			}
			parentWorld := p.worldMatrix3D(parentID)
			parentInv, ok := parentWorld.Inverse()
			if !ok {
				return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q has a singular world matrix", rt.trackIndex, ev.clipIdx, clipLabelForErr(cl, ev.clipIdx), parentID))
			}
			apInv, ok := p.parentWorldMatrix3D(childID).Inverse()
			if !ok {
				return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): target %q has a singular authored parent", rt.trackIndex, ev.clipIdx, clipLabelForErr(cl, ev.clipIdx), childID))
			}
			var desired math3d.Mat4
			if cl.EffectiveKeepWorld() {
				childWorld := p.worldMatrix3D(childID)
				offset := parentInv.Mul(childWorld)
				rt.clips[ev.clipIdx].offset = offset
				rt.clips[ev.clipIdx].hasOffset = true
				desired = parentWorld.Mul(offset)
			} else {
				offset := parentLocalOffset(cl, p.localTransform3D(childID).Scale)
				desired = parentWorld.Mul(offset)
			}
			if _, _, _, ok := apInv.Mul(desired).Decompose(); !ok {
				return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q cannot be decomposed under %q's authored parent", rt.trackIndex, ev.clipIdx, clipLabelForErr(cl, ev.clipIdx), parentID, childID))
			}
		} else {
			p.poseTransforms3DAt(ev.at, ev.parentIdx, true)
			parentWorld := p.worldMatrix3D(parentID)
			var desired math3d.Mat4
			if cl.EffectiveKeepWorld() {
				desired = parentWorld.Mul(rt.clips[ev.clipIdx].offset)
			} else {
				offset := parentLocalOffset(cl, p.localTransform3D(childID).Scale)
				desired = parentWorld.Mul(offset)
			}
			apInv, ok := p.parentWorldMatrix3D(childID).Inverse()
			if !ok {
				return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): target %q has a singular authored parent", rt.trackIndex, ev.clipIdx, clipLabelForErr(cl, ev.clipIdx), childID))
			}
			if _, _, _, ok := apInv.Mul(desired).Decompose(); !ok {
				return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q cannot be decomposed under %q's authored parent at clip end", rt.trackIndex, ev.clipIdx, clipLabelForErr(cl, ev.clipIdx), parentID, childID))
			}
			rt.clips[ev.clipIdx].heldWorld = desired
			rt.clips[ev.clipIdx].hasHeld = true
		}
	}
	return nil
}

// checkParentDecomposable verifies that cl.Parent's current world matrix is invertible and can be decomposed in childID's authored parent space.
func (p *TimelinePlayer) checkParentDecomposable(ti, ci int, cl *Clip, childID string) error {
	field := loaderr.Path("tracks", ti, "clips", ci, "parent")
	parentWorld := p.worldMatrix3D(cl.Parent)
	if _, ok := parentWorld.Inverse(); !ok {
		return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q has a singular world matrix", ti, ci, clipLabelForErr(cl, ci), cl.Parent))
	}
	apInv, ok := p.parentWorldMatrix3D(childID).Inverse()
	if !ok {
		return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): target %q has a singular authored parent", ti, ci, clipLabelForErr(cl, ci), childID))
	}
	if _, _, _, ok := apInv.Mul(parentWorld).Decompose(); !ok {
		return timelineFieldError(field, fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q cannot be decomposed under %q's authored parent", ti, ci, clipLabelForErr(cl, ci), cl.Parent, childID))
	}
	return nil
}

// checkParentTrackCycles refuses any simultaneous cycle formed by active parent tracks together with the scene's authored hierarchy.
func (p *TimelinePlayer) checkParentTrackCycles() error {
	nodeToID := make(map[*scene3d.Node]string, len(p.nodes3D))
	for _, id := range slices.Sorted(maps.Keys(p.nodes3D)) {
		if n := p.nodes3D[id]; n != nil {
			if _, exists := nodeToID[n]; !exists {
				nodeToID[n] = id
			}
		}
	}
	canon := func(id string) string {
		if n := p.nodes3D[id]; n != nil {
			if cid, ok := nodeToID[n]; ok {
				return cid
			}
		}
		return id
	}
	authoredParentID := func(id string) string {
		if n := p.nodes3D[id]; n != nil {
			for par := n.Parent(); par != nil; par = par.Parent() {
				if pid, ok := nodeToID[par]; ok {
					return pid
				}
			}
			return ""
		}
		if po := p.docParents[id]; po != nil {
			return canon(po.ID)
		}
		return ""
	}

	var times []time.Duration
	for i := range p.parentTracks {
		rt := &p.parentTracks[i]
		if !rt.resolved {
			continue
		}
		for ci := range rt.track.Clips {
			times = append(times, time.Duration(rt.track.Clips[ci].Start))
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)

	for _, at := range times {
		dynamicParent := make(map[string]string)
		for i := range p.parentTracks {
			rt := &p.parentTracks[i]
			if !rt.resolved {
				continue
			}
			for ci := range rt.track.Clips {
				cl := &rt.track.Clips[ci]
				start := time.Duration(cl.Start)
				end := start + time.Duration(cl.Duration)
				if at < start {
					break
				}
				if at < end || (at == p.length && end == p.length) {
					child := canon(rt.track.Target)
					parentCanon := canon(cl.Parent)
					seen := make(map[string]bool)
					for cur := parentCanon; cur != "" && !seen[cur]; {
						if cur == child {
							return timelineFieldError(
								loaderr.Path("tracks", rt.trackIndex, "clips", ci, "parent"),
								fmt.Sprintf("cutscene: track %d clip %d (%s): parent %q forms a cycle with target %q", rt.trackIndex, ci, clipLabelForErr(cl, ci), cl.Parent, rt.track.Target),
							)
						}
						seen[cur] = true
						if dp, ok := dynamicParent[cur]; ok {
							cur = dp
						} else {
							cur = authoredParentID(cur)
						}
					}
					dynamicParent[child] = parentCanon
					break
				}
			}
		}
	}
	return nil
}

func parentLocalOffset(cl *Clip, localScale math3d.Vec3) math3d.Mat4 {
	pos := vec3Opt(cl.Pos)
	rot := math3d.QuatIdentity()
	if cl.Euler != nil {
		rot = eulerDegToQuat(*cl.Euler)
	}
	return math3d.Transform{Pos: pos, Rot: rot, Scale: localScale}.ToMat4()
}

// restoreParentTracks puts the local transform of every parent track's target back to its value at construction, so each applyPose starts from the authored pose and Seek(t) equals stepping to t.
func (p *TimelinePlayer) restoreParentTracks() {
	for i := range p.parentTracks {
		rt := &p.parentTracks[i]
		if !rt.resolved {
			continue
		}
		id := rt.track.Target
		if n := p.nodes3D[id]; n != nil {
			if initTr, ok := p.initNodes3D[id]; ok {
				n.Local = initTr
			}
		}
		if o := p.docObjects[id]; o != nil {
			if initD, ok := p.initDoc3D[id]; ok {
				initD.restore(o)
			}
		}
	}
}

// evalParent evaluates every parent track at at, in file order, after actors, animations and activations and before aim, ik, splineik and camera tracks.
func (p *TimelinePlayer) evalParent(at time.Duration) {
	p.evalParentRange(at, len(p.parentTracks), false)
}

func (p *TimelinePlayer) evalParentRange(at time.Duration, limit int, inclusiveEnd bool) {
	for i := 0; i < limit && i < len(p.parentTracks); i++ {
		rt := &p.parentTracks[i]
		if !rt.resolved {
			continue
		}
		p.evalParentTrack(rt, at, inclusiveEnd)
	}
}

func (p *TimelinePlayer) evalParentTrack(rt *parentTrackRuntime, at time.Duration, inclusiveEnd bool) {
	lastEnded := -1
	for ci := range rt.track.Clips {
		cl := &rt.track.Clips[ci]
		start := time.Duration(cl.Start)
		dur := time.Duration(cl.Duration)
		end := start + dur
		if at < start {
			break
		}
		active := at < end || (at == p.length && end == p.length) || (inclusiveEnd && at == end)
		if active {
			parentWorld := p.worldMatrix3D(cl.Parent)
			var desired math3d.Mat4
			if cl.EffectiveKeepWorld() {
				if !rt.clips[ci].hasOffset {
					return
				}
				desired = parentWorld.Mul(rt.clips[ci].offset)
			} else {
				offset := parentLocalOffset(cl, p.localTransform3D(rt.track.Target).Scale)
				desired = parentWorld.Mul(offset)
			}
			p.writeWorldMatrix3D(rt.track.Target, desired)
			return
		}
		lastEnded = ci
	}
	if lastEnded >= 0 && rt.track.Clips[lastEnded].effectiveHold(false) && rt.clips[lastEnded].hasHeld {
		p.writeWorldMatrix3D(rt.track.Target, rt.clips[lastEnded].heldWorld)
	}
}

// writeWorldMatrix3D solves local = authoredParent⁻¹ · desired and writes it to both id's scene3d node and scene object.
func (p *TimelinePlayer) writeWorldMatrix3D(id string, desired math3d.Mat4) bool {
	parentInv, ok := p.parentWorldMatrix3D(id).Inverse()
	if !ok {
		return false
	}
	pos, rot, scale, ok := parentInv.Mul(desired).Decompose()
	if !ok {
		return false
	}
	p.writeLocalTransform3D(id, math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
	return true
}

func (p *TimelinePlayer) writeLocalTransform3D(id string, tr math3d.Transform) {
	if n := p.nodes3D[id]; n != nil {
		n.Local = tr
	}
	if o := p.docObjects[id]; o != nil {
		o.X = tr.Pos.X
		o.Y = tr.Pos.Y
		o.PosZ = tr.Pos.Z
		o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(tr.Rot)
		// Keep the authored pointer (and thus an omitted scale) when the scale did not change.
		if !nearScale(o.EffectiveScaleX(), tr.Scale.X) {
			sx := tr.Scale.X
			o.ScaleX = &sx
		}
		if !nearScale(o.EffectiveScaleY(), tr.Scale.Y) {
			sy := tr.Scale.Y
			o.ScaleY = &sy
		}
		if !nearScale(o.EffectiveScaleZ(), tr.Scale.Z) {
			sz := tr.Scale.Z
			o.ScaleZ = &sz
		}
	}
}

// nearScale reports whether a and b match within float32 decomposition rounding.
func nearScale(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1e-5*math.Max(1, math.Abs(float64(a)))
}

// restorePrecompute3D restores all 3D transforms and driver-written non-transform fields modified during parent precomputation without firing callbacks, touching other animated fields (alpha, lights, camera lenses, components), or mutating playback state.
func (p *TimelinePlayer) restorePrecompute3D() {
	for id, initTr := range p.initNodes3D {
		if n := p.nodes3D[id]; n != nil {
			n.Local = initTr
		}
	}
	for id, initD := range p.initDoc3D {
		if o := p.docObjects[id]; o != nil {
			initD.restore(o)
		}
	}
	p.restoreDriverNonTransformSnapshot3D()
}

// poseTransforms3DAt evaluates simulation tracks, 3D actor tracks, transform-channel animation clips, driver tracks and parent tracks [0, upToParentTrack) at at without firing callbacks or mutating playback state.
func (p *TimelinePlayer) poseTransforms3DAt(at time.Duration, upToParentTrack int, inclusiveEnd bool) {
	p.restorePrecompute3D()
	p.evalSimulations(at)
	for _, id := range p.actorOrder {
		pose, _, _ := p.evalActor3D(id, at)
		p.writeActor3D(id, pose)
	}
	if len(p.animClips) > 0 {
		nodeChannels := make(map[string]uint8)
		for i := range p.animClips {
			ac := &p.animClips[i]
			start := time.Duration(ac.clip.Start)
			dur := time.Duration(ac.clip.Duration)
			end := start + dur
			if at < start {
				continue
			}
			var (
				local  time.Duration
				weight float64
			)
			active := at >= start && (at < end || (at == p.length && end == p.length) || (inclusiveEnd && at == end))
			if active {
				local = at - start
				weight = clipBlendWeight(local, dur, time.Duration(ac.clip.EaseIn), time.Duration(ac.clip.EaseOut), ac.clip.Easing)
			} else if ac.clip.effectiveHold(false) && ac.clip.EaseOut == 0 {
				local = dur
				weight = 1
			} else {
				continue
			}
			if weight <= 0 {
				continue
			}
			tSec := animationClipTime(ac.anim, ac.clip, local)
			ac.anim.Sample(tSec, func(target, property string, value float32) {
				ch := animNodeChannel(property)
				if ch == 0 {
					return
				}
				id := target
				if id == "" {
					id = ac.target
				}
				if p.applyAnimNumeric(id, property, float64(value), weight, ac.clip.Blend == BlendAdd) {
					nodeChannels[id] |= ch
				}
			})
		}
		for id, channels := range nodeChannels {
			p.writeAnimNode3D(id, channels)
		}
	}
	p.evalDriverTracksAt(at, inclusiveEnd, false)
	p.evalParentRange(at, upToParentTrack, inclusiveEnd)
}

// isAffectedByParentTrack reports whether id or any of its authored ancestors is driven by a resolved parent track.
func (p *TimelinePlayer) isAffectedByParentTrack(id string) bool {
	for i := range p.parentTracks {
		rt := &p.parentTracks[i]
		if rt.resolved && p.isSelfOrDescendant3D(id, rt.track.Target) {
			return true
		}
	}
	return false
}

// worldPos3DAtTime evaluates id's world position at timestamp at (used by camera move/shot clips querying a timestamp other than the current posed frame) without disturbing the current scene poses.
func (p *TimelinePlayer) worldPos3DAtTime(id string, at time.Duration) math3d.Vec3 {
	savedNodes := make(map[string]math3d.Transform, len(p.nodes3D))
	for k, n := range p.nodes3D {
		savedNodes[k] = n.Local
	}
	savedDocs := make(map[string]docPose3D, len(p.docObjects))
	for k, o := range p.docObjects {
		savedDocs[k] = newDocPose3D(o)
	}
	savedDriver := p.saveDriverNonTransform3D()
	savedSim := p.saveSimState()
	savedRagdolls := p.detachRagdollCache()
	p.poseTransforms3DAt(at, len(p.parentTracks), false)
	p.evalRagdolls(at, false)
	p.evalConstraints(at)
	p.applyLimits3DTransforms()
	pos := p.worldMatrix3D(id).TransformPoint(math3d.Vec3Zero())
	p.restoreRagdollCache(savedRagdolls)
	p.restoreSimState(savedSim)
	for k, tr := range savedNodes {
		if n := p.nodes3D[k]; n != nil {
			n.Local = tr
		}
	}
	for k, d := range savedDocs {
		if o := p.docObjects[k]; o != nil {
			d.restore(o)
		}
	}
	p.restoreDriverNonTransform3D(savedDriver)
	return pos
}
