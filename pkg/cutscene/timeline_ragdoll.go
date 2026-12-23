package cutscene

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const (
	ragdollSimStep        = time.Second / 60
	maxRagdollSimSteps    = 3600 // cap deterministic Seek/Update replay at 60s of 60Hz ticks
	maxRagdollSimDuration = maxRagdollSimSteps * ragdollSimStep
)

// ragdollTrackRuntime holds one "ragdoll" track's resolved bone hierarchy and cached deterministic simulation state.
type ragdollTrackRuntime struct {
	trackIdx      int
	track         *Track
	rootDoc       *sceneformat.ObjectDoc
	boneIDs       []string
	resolved      bool
	activeClipIdx int
	simSteps      int
	world         *physics3d.World
	ragdoll       *physics3d.Ragdoll
	// failedClipIdx is the clip whose ragdoll failed to build with buildErr, so the track keeps the earlier tracks' pose without rebuilding every frame until it leaves that clip or Reset (-1 when none).
	failedClipIdx int
	buildErr      error
	// reported is set once the track's first build error has gone to OnRagdollError, until Reset.
	reported bool
}

func (p *TimelinePlayer) initRagdollTrack(ti int, tr *Track, hasScene3D bool) error {
	if !hasScene3D {
		p.ragdollTracks = append(p.ragdollTracks, ragdollTrackRuntime{
			trackIdx:      ti,
			track:         tr,
			activeClipIdx: -1,
			failedClipIdx: -1,
		})
		return nil
	}
	if !p.hasTransform3D(tr.Target) {
		return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (ragdoll): 3D scene has no target object %q", ti, tr.Target))
	}
	rootDoc := p.docObjects[tr.Target]
	if rootDoc == nil {
		if n := p.nodes3D[tr.Target]; n != nil {
			if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil {
				rootDoc = o
				p.docObjects[tr.Target] = o
				if _, exists := p.initDoc3D[tr.Target]; !exists {
					p.initDoc3D[tr.Target] = newDocPose3D(o)
				}
			}
		}
	}
	if rootDoc == nil || rootDoc.Components == nil {
		return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (ragdoll): target %q has no ragdoll3d component", ti, tr.Target))
	}
	if _, ok := rootDoc.Components[sceneformat.Ragdoll3DComponentName]; !ok {
		return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (ragdoll): target %q has no ragdoll3d component", ti, tr.Target))
	}

	// Register descendant ObjectDocs and docParents if the scene came only from Built or Node without Doc.
	p.indexRagdollSubtree(rootDoc, nil)

	var layers *sceneformat.PhysicsLayerTable
	if p.target.Scene3D != nil && p.target.Scene3D.PhysicsSettings != nil {
		layers = p.target.Scene3D.PhysicsSettings.Layers
	}
	skel, err := sceneformat.BuildRagdollSkeleton(rootDoc, p.liveWorldTransform3D, layers)
	if err != nil {
		return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (ragdoll): target %q: %v", ti, tr.Target, err), err)
	}

	boneIDs := make([]string, len(skel.Bones))
	for i, b := range skel.Bones {
		boneIDs[i] = b.ObjectID
		// Also check each bone's node local scale in case a live scene3d.Node overrides the ObjectDoc scale.
		if s := p.localTransform3D(b.ObjectID).Scale; !uniformScale(s) {
			return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (ragdoll): bone %q has non-uniform scale [%g, %g, %g]; every ragdoll bone must scale every axis alike", ti, b.ObjectID, s.X, s.Y, s.Z))
		}
	}

	p.ragdollTracks = append(p.ragdollTracks, ragdollTrackRuntime{
		trackIdx:      ti,
		track:         tr,
		rootDoc:       rootDoc,
		boneIDs:       boneIDs,
		resolved:      true,
		activeClipIdx: -1,
		failedClipIdx: -1,
	})
	return nil
}

func (p *TimelinePlayer) indexRagdollSubtree(o, parent *sceneformat.ObjectDoc) {
	if o == nil {
		return
	}
	if _, exists := p.docObjects[o.ID]; !exists {
		p.docObjects[o.ID] = o
		p.initDoc3D[o.ID] = newDocPose3D(o)
	}
	if parent != nil && p.docParents[o.ID] == nil {
		p.docParents[o.ID] = parent
	}
	if p.target.Scene3D != nil && p.target.Scene3D.Node != nil && p.nodes3D[o.ID] == nil {
		if n := p.target.Scene3D.Node(o.ID); n != nil {
			p.registerNode3D(o.ID, n)
		}
	}
	for ci := range o.Children {
		p.indexRagdollSubtree(&o.Children[ci], o)
	}
}

func (p *TimelinePlayer) liveWorldTransform3D(id string) (math3d.Transform, bool) {
	if !p.hasTransform3D(id) {
		return math3d.Transform{}, false
	}
	m := p.worldMatrix3D(id)
	pos, rot, scale, ok := m.Decompose()
	if !ok {
		return math3d.Transform{}, false
	}
	return math3d.Transform{Pos: pos, Rot: rot.Norm(), Scale: scale}, true
}

// isAffectedByRagdollTrack reports whether id or any of its authored ancestors is driven by a resolved ragdoll track.
func (p *TimelinePlayer) isAffectedByRagdollTrack(id string) bool {
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		if rt.resolved && p.isSelfOrDescendant3D(id, rt.track.Target) {
			return true
		}
	}
	return false
}

type savedRagdollCacheEntry struct {
	activeClipIdx int
	failedClipIdx int
	buildErr      error
	simSteps      int
	world         *physics3d.World
	ragdoll       *physics3d.Ragdoll
}

func (p *TimelinePlayer) detachRagdollCache() []savedRagdollCacheEntry {
	if len(p.ragdollTracks) == 0 {
		return nil
	}
	saved := make([]savedRagdollCacheEntry, len(p.ragdollTracks))
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		saved[i] = savedRagdollCacheEntry{
			activeClipIdx: rt.activeClipIdx,
			failedClipIdx: rt.failedClipIdx,
			buildErr:      rt.buildErr,
			simSteps:      rt.simSteps,
			world:         rt.world,
			ragdoll:       rt.ragdoll,
		}
		rt.activeClipIdx = -1
		rt.failedClipIdx = -1
		rt.buildErr = nil
		rt.simSteps = 0
		rt.world = nil
		rt.ragdoll = nil
	}
	return saved
}

func (p *TimelinePlayer) restoreRagdollCache(saved []savedRagdollCacheEntry) {
	if len(saved) == 0 {
		return
	}
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		if rt.ragdoll != nil {
			rt.ragdoll.Destroy()
		}
		if i < len(saved) {
			rt.activeClipIdx = saved[i].activeClipIdx
			rt.failedClipIdx = saved[i].failedClipIdx
			rt.buildErr = saved[i].buildErr
			rt.simSteps = saved[i].simSteps
			rt.world = saved[i].world
			rt.ragdoll = saved[i].ragdoll
		}
	}
}

// restoreRagdollBones restores every ragdoll bone's local position and rotation to its value at construction
// so each applyPose starts cleanly before actor, animation, activation, and ragdoll tracks evaluate.
func (p *TimelinePlayer) restoreRagdollBones() {
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		if !rt.resolved {
			continue
		}
		for _, id := range rt.boneIDs {
			if n := p.nodes3D[id]; n != nil {
				if initTr, ok := p.initNodes3D[id]; ok {
					n.Local.Pos = initTr.Pos
					n.Local.Rot = initTr.Rot
				}
			}
			if o := p.docObjects[id]; o != nil {
				if initD, ok := p.initDoc3D[id]; ok {
					o.X, o.Y, o.PosZ = initD.x, initD.y, initD.z
					o.RotX, o.RotY, o.RotZ = initD.rotX, initD.rotY, initD.rotZ
				}
			}
		}
	}
}

func (p *TimelinePlayer) resetRagdolls() {
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		if rt.ragdoll != nil {
			rt.ragdoll.Destroy()
			rt.ragdoll = nil
		}
		rt.world = nil
		rt.activeClipIdx = -1
		rt.failedClipIdx = -1
		rt.buildErr = nil
		rt.simSteps = 0
		rt.reported = false
	}
}

// evalRagdolls evaluates every ragdoll track in file order after animations/activations and before aim/ik/splineik/camera tracks. With reportErrors, a clip whose ragdoll fails to build goes to OnRagdollError once per track until Reset; it returns false when OnRagdollError re-entered the player (Reset, Stop, Seek or Skip), so the caller abandons the stale pose.
func (p *TimelinePlayer) evalRagdolls(at time.Duration, reportErrors bool) bool {
	poseGen := p.poseGen
	for i := range p.ragdollTracks {
		rt := &p.ragdollTracks[i]
		if !rt.resolved {
			continue
		}
		if err := p.evalRagdollTrack(rt, at); err != nil && reportErrors && !rt.reported {
			rt.reported = true
			if p.target.OnRagdollError != nil {
				p.target.OnRagdollError(rt.trackIdx, fmt.Errorf("cutscene: track %d (ragdoll): %w", rt.trackIdx, err))
				if p.poseGen != poseGen {
					return false
				}
			}
		}
	}
	return true
}

// evalRagdollTrack poses one ragdoll track at at and returns the error that kept the active clip's ragdoll from building, if any; the bones then keep the pose earlier tracks give.
func (p *TimelinePlayer) evalRagdollTrack(rt *ragdollTrackRuntime, at time.Duration) error {
	clipIdx := -1
	var local time.Duration
	var weight float64

	for ci := range rt.track.Clips {
		cl := &rt.track.Clips[ci]
		start := time.Duration(cl.Start)
		dur := time.Duration(cl.Duration)
		end := start + dur
		if at < start {
			break
		}
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if active {
			clipIdx = ci
			local = at - start
			weight = clipBlendWeight(local, dur, time.Duration(cl.EaseIn), time.Duration(cl.EaseOut), cl.Easing)
			break
		}
		if at >= end {
			if cl.effectiveHold(false) && cl.EaseOut == 0 {
				clipIdx = ci
				local = dur
				weight = 1
			} else {
				clipIdx = -1
				local = 0
				weight = 0
			}
		}
	}

	if clipIdx < 0 {
		// Outside any active or held ragdoll clip: drop cached state and keep earlier tracks' pose.
		if rt.ragdoll != nil {
			rt.ragdoll.Destroy()
			rt.ragdoll = nil
		}
		rt.world = nil
		rt.activeClipIdx = -1
		rt.failedClipIdx = -1
		rt.buildErr = nil
		rt.simSteps = 0
		return nil
	}

	cl := &rt.track.Clips[clipIdx]
	start := time.Duration(cl.Start)
	simLocal := min(local, maxRagdollSimDuration)
	targetSteps := min(int(simLocal/ragdollSimStep), maxRagdollSimSteps)

	if rt.world == nil || rt.ragdoll == nil || rt.activeClipIdx != clipIdx || targetSteps < rt.simSteps {
		if rt.failedClipIdx == clipIdx {
			return rt.buildErr
		}
		if err := p.rebuildRagdollClip(rt, clipIdx, start, at, cl); err != nil {
			rt.failedClipIdx, rt.buildErr = clipIdx, err
			return err
		}
	}

	for rt.simSteps < targetSteps {
		rt.world.Step(ragdollSimStep)
		rt.simSteps++
	}

	if weight <= 0 {
		return nil
	}

	simPos, simRot := rt.ragdoll.WritePose()
	if len(simPos) != len(rt.boneIDs) || len(simRot) != len(rt.boneIDs) {
		return nil
	}

	if weight < 1 {
		animPos, animRot := p.readBoneWorldPose3D(rt.boneIDs)
		w := float32(weight)
		for i := range simPos {
			simPos[i] = physics3d.Vec3{
				X: animPos[i].X + (simPos[i].X-animPos[i].X)*w,
				Y: animPos[i].Y + (simPos[i].Y-animPos[i].Y)*w,
				Z: animPos[i].Z + (simPos[i].Z-animPos[i].Z)*w,
			}
			simRot[i] = animRot[i].Slerp(simRot[i], w).Norm()
		}
	}

	p.writeRagdollWorldPose3D(rt.boneIDs, simPos, simRot)
	return nil
}

func (p *TimelinePlayer) rebuildRagdollClip(rt *ragdollTrackRuntime, clipIdx int, clipStart, curAt time.Duration, cl *Clip) error {
	if rt.ragdoll != nil {
		rt.ragdoll.Destroy()
		rt.ragdoll = nil
	}
	rt.world = nil
	rt.activeClipIdx = -1
	rt.simSteps = 0

	var restore func()
	if clipStart != curAt && (p.sim != nil || len(p.actorOrder) > 0 || len(p.animClips) > 0 || len(p.driverTracks) > 0 || len(p.parentTracks) > 0) {
		restore = p.temporarilyPosePreRagdoll(clipStart)
	}
	if restore != nil {
		defer restore()
	}

	world := physics3d.NewWorld()
	var layers *sceneformat.PhysicsLayerTable
	var resolver sceneformat.AssetResolver
	if s3 := p.target.Scene3D; s3 != nil {
		if ps := s3.PhysicsSettings; ps != nil {
			if ps.HasGravity3D {
				world.Gravity = ps.Gravity3D
			}
			if ps.SolverIterations3D > 0 {
				world.SolverIterations = ps.SolverIterations3D
			}
			layers = ps.Layers
		}
		resolver = s3.PhysicsAssets
	}
	if resolver == nil && p.target.FS != nil {
		resolver = sceneformat.FSAssets{FS: p.target.FS}
	}

	// Populate static 3D colliders from the scene in deterministic order.
	staticOpts := sceneformat.StaticColliders3DOptions{
		Layers:         layers,
		Resolver:       resolver,
		WorldTransform: p.liveWorldTransform3D,
	}
	doc3D := p.target.Doc
	if p.target.Scene3D != nil && p.target.Scene3D.Doc != nil {
		doc3D = p.target.Scene3D.Doc
	}
	if doc3D != nil && doc3D.Physics3D != nil {
		doc3D.Physics3D.ApplyWorld(world)
	} else if p.target.Scene3D != nil && p.target.Scene3D.Built != nil && p.target.Scene3D.Built.Physics3D != nil {
		p.target.Scene3D.Built.Physics3D.ApplyWorld(world)
	}
	if doc3D != nil {
		if err := sceneformat.AddStaticColliders3D(world, doc3D, staticOpts); err != nil {
			return err
		}
	} else {
		for _, id := range slices.Sorted(maps.Keys(p.docObjects)) {
			o := p.docObjects[id]
			if o == nil {
				continue
			}
			wt, ok := p.liveWorldTransform3D(id)
			if !ok {
				wt = p.docWorldTransform3D(id)
			}
			if err := sceneformat.AddStaticObjectCollider3D(world, o, wt, staticOpts); err != nil {
				return err
			}
		}
	}

	// Add static CSG colliders at their nodes' live pose, like the collider3d statics above, in sorted key order. RefreshCSGColliders replaces moved Built.CSGColliders entries and never mutates a collider another world holds.
	if p.target.Scene3D != nil && p.target.Scene3D.Built != nil {
		p.target.Scene3D.Built.RefreshCSGColliders()
		csgMap := p.target.Scene3D.Built.CSGColliders
		for _, id := range slices.Sorted(maps.Keys(csgMap)) {
			tm := csgMap[id]
			if tm == nil {
				continue
			}
			cp := *tm
			cp.ID = 0
			world.AddTriMesh(&cp)
		}
	}

	skel, err := sceneformat.BuildRagdollSkeleton(rt.rootDoc, p.liveWorldTransform3D, layers)
	if err != nil {
		return err
	}
	startPos, startRot := p.readBoneWorldPose3D(rt.boneIDs)

	rd := physics3d.BuildRagdoll(world, skel.Joints, skel.RootPos, skel.RootRot)
	for _, b := range rd.Bodies {
		if b == nil {
			continue
		}
		b.Layer = skel.Layer
		b.Mask = skel.Mask
	}
	rd.SetMode(physics3d.RagdollBlended)
	rd.BlendWeight = 1
	rd.SyncFromPose(startPos, startRot)
	if cl.Velocity != nil {
		vel := physics3d.Vec3{X: cl.Velocity[0], Y: cl.Velocity[1], Z: cl.Velocity[2]}
		for _, b := range rd.Bodies {
			if b != nil {
				b.Vel = b.Vel.Add(vel)
				b.Wake()
			}
		}
	}

	rt.world = world
	rt.ragdoll = rd
	rt.activeClipIdx = clipIdx
	rt.simSteps = 0
	return nil
}

// temporarilyPosePreRagdoll saves all current 3D node, ObjectDoc, driver, and simulation state,
// evaluates pre-ragdoll tracks (simulation, actor, animation, driver, parent) purely at sampleAt
// without firing callbacks, and returns a restore closure that puts the saved state back.
func (p *TimelinePlayer) temporarilyPosePreRagdoll(sampleAt time.Duration) func() {
	savedNodes := make(map[string]math3d.Transform, len(p.nodes3D))
	for id, n := range p.nodes3D {
		if n != nil {
			savedNodes[id] = n.Local
		}
	}
	savedDocs := make(map[string]docPose3D, len(p.docObjects))
	for id, o := range p.docObjects {
		if o != nil {
			savedDocs[id] = newDocPose3D(o)
		}
	}
	savedDriver := p.saveDriverNonTransform3D()
	savedSim := p.saveSimState()

	p.poseTransforms3DAt(sampleAt, len(p.parentTracks), false)

	return func() {
		p.restoreSimState(savedSim)
		for id, tr := range savedNodes {
			if n := p.nodes3D[id]; n != nil {
				n.Local = tr
			}
		}
		for id, d := range savedDocs {
			if o := p.docObjects[id]; o != nil {
				d.restore(o)
			}
		}
		p.restoreDriverNonTransform3D(savedDriver)
	}
}

func (p *TimelinePlayer) readBoneWorldPose3D(boneIDs []string) ([]physics3d.Vec3, []physics3d.Quat) {
	pos := make([]physics3d.Vec3, len(boneIDs))
	rot := make([]physics3d.Quat, len(boneIDs))
	for i, id := range boneIDs {
		m := p.worldMatrix3D(id)
		wp, wr, _, ok := m.Decompose()
		if !ok {
			rot[i] = physics3d.QuatIdentity()
			continue
		}
		wr = wr.Norm()
		pos[i] = physics3d.Vec3{X: wp.X, Y: wp.Y, Z: wp.Z}
		rot[i] = physics3d.Quat{X: wr.X, Y: wr.Y, Z: wr.Z, W: wr.W}.Norm()
	}
	return pos, rot
}

func (p *TimelinePlayer) writeRagdollWorldPose3D(boneIDs []string, worldPos []physics3d.Vec3, worldRot []physics3d.Quat) {
	for i, id := range boneIDs {
		wPos := math3d.Vec3{X: worldPos[i].X, Y: worldPos[i].Y, Z: worldPos[i].Z}
		wRotRaw := math3d.Quat{X: worldRot[i].X, Y: worldRot[i].Y, Z: worldRot[i].Z, W: worldRot[i].W}
		if !isFiniteVec3(wPos) || !isFiniteQuat(wRotRaw) {
			continue
		}
		parentMat := p.parentWorldMatrix3D(id)
		parentInv, ok := parentMat.Inverse()
		if !ok {
			continue
		}
		_, parentRot, _, ok := parentMat.Decompose()
		if !ok {
			continue
		}
		wRot := wRotRaw.Norm()
		localPos := parentInv.TransformPoint(wPos)
		localRot := parentRot.Norm().Conj().Mul(wRot).Norm()
		if !isFiniteVec3(localPos) || !isFiniteQuat(localRot) {
			continue
		}

		if n := p.nodes3D[id]; n != nil {
			n.Local.Pos = localPos
			n.Local.Rot = localRot
		}
		if o := p.docObjects[id]; o != nil {
			o.X, o.Y, o.PosZ = localPos.X, localPos.Y, localPos.Z
			o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(localRot)
		}
	}
}
