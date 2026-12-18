package cutscene

import (
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// springStepsPerSecond is the rate at which spring tracks advance their simulation, matching anim3d's fixed spring step.
const springStepsPerSecond = 60

// springStepDt is one simulation step in seconds, as passed to anim3d.SpringBones.Apply.
const springStepDt float32 = 1.0 / springStepsPerSecond

// springColliderJoint names the extra root-level rig joint that carries collider ci's model-space position. The NUL prefix keeps it apart from every scene object ID.
func springColliderJoint(ci int) string {
	return fmt.Sprintf("\x00collider%d", ci)
}

// springTrackRuntime is one "spring" track as the player simulates it.
//
// joints lists the chain from root to tip; the rig built from it has one joint per chain object followed by one root-level joint per collider, whose local transform is the collider's center in the model space of root's parent. clip and steps describe the simulator's cached state: Reset at the start of clip clip followed by steps whole 1/60 s steps. weight is the blend weight advanceSprings computed for the current frame, zero when no clip is active.
type springTrackRuntime struct {
	track     *Track
	resolved  bool
	joints    []string
	colliders []springColliderRuntime
	sim       *anim3d.SpringBones
	pose      anim3d.Pose

	clip   int
	steps  int64
	weight float64
	// out is the simulator's output for the current frame, computed by evalSpring's first pass and written by its second; it aliases the simulator's buffer.
	out anim3d.Pose

	// step scratch used by advanceSprings to batch samplePose3D across tracks without allocating.
	stepStart   time.Duration
	stepTarget  int64
	stepNext    time.Duration
	stepPending bool
}

// springColliderRuntime is a sphere collider of a spring track: a point offset in object's local space.
type springColliderRuntime struct {
	object string
	offset math3d.Vec3
}

// initSpringTrack checks spring track ti against the scene when there is one (root, tip and every collider object exist, tip lies below root, every joint from root to tip scales every axis alike, and no collider is part of the chain), builds its simulator and records it for advanceSprings and evalSpring in file order.
func (p *TimelinePlayer) initSpringTrack(ti int, tr *Track, hasScene3D bool) error {
	resolved := true
	for _, f := range []struct{ field, id string }{{"root", tr.Root}, {"tip", tr.Tip}} {
		if !p.hasTransform3D(f.id) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, f.field), fmt.Sprintf("cutscene: track %d (spring): 3D scene has no %s object %q", ti, f.field, f.id))
			}
			resolved = false
		}
	}
	for ci := range tr.Spring.Colliders {
		c := &tr.Spring.Colliders[ci]
		if !p.hasTransform3D(c.Object) {
			if hasScene3D {
				return timelineFieldError(loaderr.Path("tracks", ti, "spring", "colliders", ci, "object"), fmt.Sprintf("cutscene: track %d (spring): 3D scene has no collider object %q", ti, c.Object))
			}
			resolved = false
		}
	}
	rt := springTrackRuntime{track: tr, clip: -1}
	if !resolved {
		p.springTracks = append(p.springTracks, rt)
		return nil
	}

	joints, ok := p.springChain3D(tr.Root, tr.Tip)
	if !ok {
		return timelineFieldError(loaderr.Path("tracks", ti, "tip"), fmt.Sprintf("cutscene: track %d (spring): tip %q is not below root %q", ti, tr.Tip, tr.Root))
	}
	for _, id := range joints[:len(joints)-1] {
		if s := p.localTransform3D(id).Scale; !uniformScale(s) {
			return timelineFieldError(loaderr.Path("tracks", ti, "root"), fmt.Sprintf("cutscene: track %d (spring): joint %q has non-uniform scale [%g, %g, %g]; every spring joint from root to the one before tip must scale every axis alike", ti, id, s.X, s.Y, s.Z))
		}
	}
	for ci := range tr.Spring.Colliders {
		c := &tr.Spring.Colliders[ci]
		if slices.Contains(joints, c.Object) {
			return timelineFieldError(loaderr.Path("tracks", ti, "spring", "colliders", ci, "object"), fmt.Sprintf("cutscene: track %d (spring): collider object %q is part of the chain from %q to %q", ti, c.Object, tr.Root, tr.Tip))
		}
		rt.colliders = append(rt.colliders, springColliderRuntime{object: c.Object, offset: vec3Opt(c.Offset)})
	}

	bones := make([]anim3d.BoneDesc, 0, len(joints)+len(rt.colliders))
	for i, id := range joints {
		bones = append(bones, anim3d.BoneDesc{Name: id, Parent: i - 1, Rest: p.localTransform3D(id)})
	}
	for ci := range rt.colliders {
		bones = append(bones, anim3d.BoneDesc{Name: springColliderJoint(ci), Parent: -1, Rest: math3d.TransformIdentity()})
	}
	rig, err := anim3d.NewRigFromBones(bones)
	if err != nil {
		return timelineFieldError(loaderr.Path("tracks", ti, "root"), fmt.Sprintf("cutscene: track %d (spring): %v", ti, err))
	}
	s := tr.Spring
	sim := anim3d.NewSpringBones(rig, anim3d.SpringChain{Root: tr.Root, Tip: tr.Tip, Stiffness: s.Stiffness, Drag: s.Drag, Gravity: vec3Opt(s.Gravity), Radius: s.Radius})
	sim.SetWind(vec3Opt(s.Wind))
	for ci := range s.Colliders {
		sim.AddCollider(anim3d.SphereCollider{Bone: springColliderJoint(ci), Radius: s.Colliders[ci].Radius})
	}
	rt.joints = joints
	rt.sim = sim
	rt.pose = anim3d.Pose{Joints: make([]math3d.Transform, len(bones))}
	rt.resolved = true
	p.springTracks = append(p.springTracks, rt)
	return nil
}

// springChain3D returns the objects from root down to tip, each the parent of the next, or false when tip is not below root. It follows scene3d node parents where both nodes are registered and the scene document's hierarchy otherwise.
func (p *TimelinePlayer) springChain3D(root, tip string) ([]string, bool) {
	nodeIDs := make(map[*scene3d.Node]string, len(p.nodes3D))
	for id, n := range p.nodes3D {
		if n != nil {
			nodeIDs[n] = id
		}
	}
	rootNode := p.nodes3D[root]
	chain := []string{tip}
	for cur := tip; cur != root; {
		parent := ""
		if n := p.nodes3D[cur]; n != nil {
			if par := n.Parent(); par != nil {
				if rootNode != nil && par == rootNode {
					parent = root
				} else {
					parent = nodeIDs[par]
				}
			}
		}
		if parent == "" {
			if po := p.docParents[cur]; po != nil {
				parent = po.ID
			}
		}
		if parent == "" || slices.Contains(chain, parent) {
			return nil, false
		}
		chain = append(chain, parent)
		cur = parent
	}
	slices.Reverse(chain)
	return chain, true
}

// restoreSpringJoints puts the local rotation of every spring track's simulated joints (root to the one before tip) back to its value at construction, as restoreIKJoints does for ik chains, so each frame starts from the rotation the other tracks give at that time and never from the previous frame's simulated rotation.
func (p *TimelinePlayer) restoreSpringJoints() {
	for i := range p.springTracks {
		rt := &p.springTracks[i]
		if !rt.resolved {
			continue
		}
		for _, id := range rt.joints[:len(rt.joints)-1] {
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

// springActiveClip returns the index of tr's clip active at at, with the same window rule as ik and aim tracks (a clip ending at the cutscene's length stays active at that instant).
func (p *TimelinePlayer) springActiveClip(tr *Track, at time.Duration) (int, bool) {
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		start := time.Duration(cl.Start)
		end := start + time.Duration(cl.Duration)
		if at < start {
			break
		}
		if at >= end && (at != p.length || end != p.length) {
			continue
		}
		return ci, true
	}
	return 0, false
}

// springStepTime returns the time of whole step k after a clip's start.
func springStepTime(k int64) time.Duration {
	return time.Duration(k) * time.Second / springStepsPerSecond
}

// springWholeSteps returns how many whole steps fit in elapsed.
func springWholeSteps(elapsed time.Duration) int64 {
	return int64(elapsed) * springStepsPerSecond / int64(time.Second)
}

// advanceSprings brings every spring track whose clip is active at at to the simulated state at at, before the frame's pose is evaluated.
//
// The state at at is defined as Reset at the clip's start followed by one 1/60 s step for every whole step time up to at, each step fed the chain's inputs at that step's time: the world matrix of root's parent, the joints' local transforms and the collider objects' world matrices, as actor, animation, parent, aim, copy, ik and splineik tracks leave them (samplePose3D, which raises no callbacks). The state after the last whole step is cached, so stepping forward only runs the new steps, and a seek that is earlier or in another clip starts again from the clip's start; either way the result depends only on at. evalSpring then applies the cached state to the frame's own inputs without integrating.
func (p *TimelinePlayer) advanceSprings(at time.Duration) {
	if len(p.springTracks) == 0 {
		return
	}
	anyPending := false
	for i := range p.springTracks {
		rt := &p.springTracks[i]
		rt.weight = 0
		rt.stepPending = false
		if !rt.resolved {
			continue
		}
		ci, ok := p.springActiveClip(rt.track, at)
		if !ok {
			continue
		}
		cl := &rt.track.Clips[ci]
		start := time.Duration(cl.Start)
		target := springWholeSteps(at - start)
		rt.stepStart = start
		rt.stepTarget = target
		rt.weight = clipBlendWeight(at-start, time.Duration(cl.Duration), time.Duration(cl.EaseIn), time.Duration(cl.EaseOut), cl.Easing)

		if rt.clip != ci || rt.steps > target {
			rt.sim.Reset()
			rt.clip = ci
			rt.steps = -1 // needs dt=0 initialization at start
			rt.stepNext = start
			rt.stepPending = true
			anyPending = true
		} else if rt.steps < target {
			rt.stepNext = start + springStepTime(rt.steps+1)
			rt.stepPending = true
			anyPending = true
		}
	}

	for anyPending {
		var minT time.Duration
		first := true
		for i := range p.springTracks {
			rt := &p.springTracks[i]
			if !rt.stepPending {
				continue
			}
			if first || rt.stepNext < minT {
				minT = rt.stepNext
				first = false
			}
		}
		if first {
			break
		}
		p.samplePose3D(minT)
		anyPending = false
		for i := range p.springTracks {
			rt := &p.springTracks[i]
			if !rt.stepPending {
				continue
			}
			if rt.stepNext == minT {
				if rt.steps < 0 {
					p.stepSpring(rt, 0)
					rt.steps = 0
				} else {
					rt.steps++
					p.stepSpring(rt, springStepDt)
				}
				if rt.steps < rt.stepTarget {
					rt.stepNext = rt.stepStart + springStepTime(rt.steps+1)
					anyPending = true
				} else {
					rt.stepPending = false
				}
			} else {
				anyPending = true
			}
		}
	}
}

// samplePose3D poses the scene's transforms at at without raising any callback or changing playback state: it restores the pose snapshots and evaluates simulation, actor, animation, driver, parent, aim, copy, ik and splineik tracks, the tracks that place a spring chain and its colliders. Activation tracks only change visibility, and spring tracks read the other tracks' pose and not each other's, so neither runs here.
func (p *TimelinePlayer) samplePose3D(at time.Duration) {
	p.restorePose3D()
	p.evalSimulations(at)
	for _, id := range p.actorOrder {
		pose, _, _ := p.evalActor3D(id, at)
		p.writeActor3D(id, pose)
	}
	p.evalAnimations(at)
	p.evalDriverTracksAt(at, false, false)
	p.evalParent(at)
	p.evalRagdolls(at, false)
	p.evalConstraints(at)
	p.evalStretch(at)
	p.evalIK(at)
	p.evalSplineIK(at)
}

// fillSpringInputs loads rt's pose buffer with the chain's current local transforms and each collider's center in the model space of root's parent, and returns that parent's world matrix. ok is false when the parent's matrix cannot be inverted (a zero scale), in which case the chain is not simulated.
func (p *TimelinePlayer) fillSpringInputs(rt *springTrackRuntime) (model math3d.Mat4, ok bool) {
	model = p.parentWorldMatrix3D(rt.joints[0])
	inv, ok := model.Inverse()
	if !ok {
		return model, false
	}
	for j, id := range rt.joints {
		rt.pose.Joints[j] = p.localTransform3D(id)
	}
	modelScale := maxAxisScale(model)
	for ci, c := range rt.colliders {
		w := p.worldMatrix3D(c.object)
		center := inv.TransformPoint(w.TransformPoint(c.offset))
		// Scale the collider joint so anim3d's radius (collider radius times the joint's world scale) is the radius scaled by the collider object's world scale.
		s := float32(1)
		if modelScale > 0 {
			s = maxAxisScale(w) / modelScale
		}
		rt.pose.Joints[len(rt.joints)+ci] = math3d.Transform{Pos: center, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3{X: s, Y: s, Z: s}}
	}
	return model, true
}

// stepSpring advances rt's simulator by dt seconds (0 initializes it at rest in the current pose) from the scene's current transforms.
func (p *TimelinePlayer) stepSpring(rt *springTrackRuntime, dt float32) {
	model, ok := p.fillSpringInputs(rt)
	if !ok {
		return
	}
	rt.sim.Apply(rt.pose, model, dt)
}

// evalSpring writes each spring track's simulated rotations over the frame's pose, in file order after ik and splineik tracks and before camera tracks. advanceSprings has already brought the simulator to at; the simulated tails are applied to the joints' current transforms without integrating, and blended over the current local rotations by the clip's ease weight. Every active track reads its inputs before any spring track writes, so a chain below another spring chain sees the same unsimulated pose its simulation steps saw (samplePose3D runs no spring track). Outside clips nothing is written, so the joints keep the rotations the other tracks give.
func (p *TimelinePlayer) evalSpring() {
	for i := range p.springTracks {
		rt := &p.springTracks[i]
		rt.out = anim3d.Pose{}
		if !rt.resolved || rt.weight <= 0 {
			continue
		}
		model, ok := p.fillSpringInputs(rt)
		if !ok {
			continue
		}
		rt.out = rt.sim.Apply(rt.pose, model, 0)
	}
	for i := range p.springTracks {
		rt := &p.springTracks[i]
		if len(rt.out.Joints) == 0 {
			continue
		}
		for j, id := range rt.joints[:len(rt.joints)-1] {
			q := rt.out.Joints[j].Rot
			if rt.weight < 1 {
				q = rt.pose.Joints[j].Rot.Slerp(q, float32(rt.weight))
			}
			p.writeLocalRot3D(id, q.Norm())
		}
	}
}

// springParentID3D returns the ID of id's parent for resolving a spring chain through Scene3DTarget.Node or Built, or "" when it has none. It takes the parent node's ID from its *sceneformat.ObjectDoc user data or its name when lookup maps it back to the same node, then from Built.NodePath (covering glTF model nodes), and falls back to the scene document's hierarchy.
func (p *TimelinePlayer) springParentID3D(lookup func(string) *scene3d.Node, built *scenemodel.Built, id string) string {
	var n *scene3d.Node
	if lookup != nil {
		n = lookup(id)
	}
	if n == nil && built != nil {
		n = built.Node(id)
	}
	if n != nil {
		if parent := n.Parent(); parent != nil {
			if lookup != nil {
				candidate := parent.Name
				if o, ok := parent.UserData.(*sceneformat.ObjectDoc); ok && o != nil {
					candidate = o.ID
				}
				if candidate != "" && lookup(candidate) == parent {
					return candidate
				}
			}
			if built != nil {
				if candidate := built.NodePath(parent); candidate != "" {
					return candidate
				}
			}
		}
	}
	if po := p.docParents[id]; po != nil {
		return po.ID
	}
	return ""
}
