package cutscene

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

const (
	simulationStepRate        = 60
	simulationStep            = time.Second / simulationStepRate
	maxSimulationSteps        = 3600
	maxSimulationClipDuration = 60 * time.Second
	simSnapshotInterval       = 30
)

type simBodyBinding struct {
	id   string
	body *physics3d.Body
}

type simCachedSnap struct {
	valid bool
	snap  physics3d.WorldSnapshot
}

type simClipCache struct {
	id       int
	trackIdx int
	clipIdx  int
	clip     Clip
	snaps    []simCachedSnap
}

type simTrackRuntime struct {
	track *Track
	clips []simClipCache
}

type simRuntime struct {
	world     *physics3d.World
	initSnap  physics3d.WorldSnapshot
	bindings  []simBodyBinding
	boundIDs  map[string]bool
	tracks    []simTrackRuntime
	clipByID  []*simClipCache
	curClip   int
	curStep   int
	atInit    bool
	evaluated bool
	stepCount uint64
}

func simulationStepCount(local time.Duration) int {
	if local <= 0 {
		return 0
	}
	if local >= maxSimulationClipDuration {
		return maxSimulationSteps
	}
	steps := int((local * simulationStepRate) / time.Second)
	if steps > maxSimulationSteps {
		return maxSimulationSteps
	}
	return steps
}

func quatFromPhysics3D(q physics3d.Quat) math3d.Quat {
	mq := math3d.Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W}
	if mq == (math3d.Quat{}) || !isFiniteQuat(mq) {
		return math3d.QuatIdentity()
	}
	return mq.Norm()
}

func (p *TimelinePlayer) simBindingDepth(id string) int {
	depth := 0
	if n := p.nodes3D[id]; n != nil {
		for cur := n.Parent(); cur != nil && depth < 1024; cur = cur.Parent() {
			depth++
		}
		return depth
	}
	seen := make(map[string]bool)
	for cur := p.docParents[id]; cur != nil && !seen[cur.ID]; cur = p.docParents[cur.ID] {
		seen[cur.ID] = true
		depth++
	}
	return depth
}

func simTrackLabelForErr(ti int, tr *Track) string {
	if tr.ID != "" {
		return fmt.Sprintf("track %d (%s)", ti, tr.ID)
	}
	if tr.Name != "" {
		return fmt.Sprintf("track %d (%s)", ti, tr.Name)
	}
	return fmt.Sprintf("track %d", ti)
}

func (p *TimelinePlayer) initSimulationTrack(ti int, tr *Track) error {
	s3 := p.target.Scene3D
	if s3 == nil || s3.Physics == nil {
		return timelineFieldError(
			loaderr.Path("tracks", ti, "kind"),
			fmt.Sprintf("cutscene: %s (simulation): Scene3DTarget.Physics is required", simTrackLabelForErr(ti, tr)),
		)
	}
	if p.sim == nil {
		sim := &simRuntime{
			world:    s3.Physics,
			initSnap: s3.Physics.Save(),
			boundIDs: make(map[string]bool, len(s3.PhysicsBodies)),
			curClip:  -1,
			atInit:   true,
		}
		for _, id := range slices.Sorted(maps.Keys(s3.PhysicsBodies)) {
			b := s3.PhysicsBodies[id]
			if b == nil {
				continue
			}
			sim.bindings = append(sim.bindings, simBodyBinding{id: id, body: b})
			sim.boundIDs[id] = true
		}
		// Sort bindings top-down (ancestors before descendants, ID tie-break) so parented bound bodies see their parent's updated transform during pose write-back.
		slices.SortFunc(sim.bindings, func(a, b simBodyBinding) int {
			if d := cmp.Compare(p.simBindingDepth(a.id), p.simBindingDepth(b.id)); d != 0 {
				return d
			}
			return cmp.Compare(a.id, b.id)
		})
		p.sim = sim
	}

	sim := p.sim
	rt := simTrackRuntime{
		track: tr,
		clips: make([]simClipCache, len(tr.Clips)),
	}
	for ci := range tr.Clips {
		cl := tr.Clips[ci]
		maxSteps := simulationStepCount(time.Duration(cl.Duration))
		snaps := make([]simCachedSnap, maxSteps/simSnapshotInterval+1)
		snaps[0] = simCachedSnap{valid: true, snap: sim.initSnap}
		rt.clips[ci] = simClipCache{
			id:       len(sim.clipByID),
			trackIdx: ti,
			clipIdx:  ci,
			clip:     cl,
			snaps:    snaps,
		}
		sim.clipByID = append(sim.clipByID, nil)
	}
	sim.tracks = append(sim.tracks, rt)
	// Point clipByID entries into the stored tracks slice after appending; rebuild if tracks reallocated.
	p.rebuildSimClipIndex()
	return nil
}

func (p *TimelinePlayer) rebuildSimClipIndex() {
	sim := p.sim
	if sim == nil {
		return
	}
	for ti := range sim.tracks {
		for ci := range sim.tracks[ti].clips {
			cc := &sim.tracks[ti].clips[ci]
			sim.clipByID[cc.id] = cc
		}
	}
}

func (p *TimelinePlayer) evalSimulations(at time.Duration) {
	sim := p.sim
	if sim == nil {
		return
	}
	targetClip := -1
	targetStep := 0
	for ti := range sim.tracks {
		tr := &sim.tracks[ti]
		trackClip := -1
		trackStep := 0
		for ci := range tr.clips {
			cc := &tr.clips[ci]
			start := time.Duration(cc.clip.Start)
			dur := time.Duration(cc.clip.Duration)
			end := start + dur
			if at < start {
				break
			}
			if at < end || (at == p.length && end == p.length) {
				trackClip = cc.id
				trackStep = simulationStepCount(at - start)
				break
			}
			if cc.clip.effectiveHold(true) {
				trackClip = cc.id
				trackStep = simulationStepCount(dur)
			} else {
				trackClip = -1
				trackStep = 0
			}
		}
		// All simulation tracks share one physics world. Treat each track as a
		// source of a desired clip-local step and replay the furthest state,
		// breaking ties by document order so later tracks cannot silently rewind
		// or mask an earlier active simulation.
		if trackClip >= 0 && (trackStep > targetStep || (trackStep == targetStep && trackClip > targetClip)) {
			targetClip = trackClip
			targetStep = trackStep
		}
	}

	if targetClip < 0 || targetStep == 0 {
		if !sim.evaluated || !sim.atInit || sim.curClip != -1 || sim.curStep != 0 {
			if err := sim.world.Restore(sim.initSnap); err != nil {
				return
			}
			sim.curClip = -1
			sim.curStep = 0
			sim.atInit = true
			sim.evaluated = true
		}
		p.writeSimBodies3D()
		return
	}

	cc := sim.clipByID[targetClip]
	bestSlot := min(targetStep/simSnapshotInterval, len(cc.snaps)-1)
	for bestSlot > 0 && !cc.snaps[bestSlot].valid {
		bestSlot--
	}
	bestStep := bestSlot * simSnapshotInterval

	needRestore := !sim.evaluated || sim.curClip != targetClip || targetStep < sim.curStep || bestStep > sim.curStep
	if needRestore {
		if err := sim.world.Restore(cc.snaps[bestSlot].snap); err != nil {
			return
		}
		sim.curClip = targetClip
		sim.curStep = bestStep
		sim.atInit = bestStep == 0
		sim.evaluated = true
	}

	clipStart := time.Duration(cc.clip.Start)
	usedKinematic := false
	for sim.curStep < targetStep {
		nextStep := sim.curStep + 1
		if p.hasKinematicSimBody() {
			usedKinematic = true
			if sim.curStep == 0 {
				// The world holds the scene's initial pose at step 0, not the animated pose at the clip start, so place kinematic bodies there at rest first; otherwise the first step would read the jump from the initial pose as a velocity.
				p.restoreBasePoseForKinematic3D()
				p.evalKinematicTracks3D(clipStart)
				p.syncKinematicBodiesFromScene(false)
			}
			stepAt := clipStart + time.Duration(nextStep)*time.Second/simulationStepRate
			p.restoreBasePoseForKinematic3D()
			p.evalKinematicTracks3D(stepAt)
			p.syncKinematicBodiesFromScene(true)
		}
		sim.world.Step(simulationStep)
		sim.curStep = nextStep
		sim.atInit = false
		sim.stepCount++
		if sim.curStep%simSnapshotInterval == 0 {
			slot := sim.curStep / simSnapshotInterval
			if slot < len(cc.snaps) && !cc.snaps[slot].valid {
				cc.snaps[slot] = simCachedSnap{
					valid: true,
					snap:  sim.world.Save(),
				}
			}
		}
	}
	if usedKinematic {
		p.restoreBasePoseForKinematic3D()
	}
	p.writeSimBodies3D()
}

func (p *TimelinePlayer) resetSimulation() {
	if p.sim == nil {
		return
	}
	if err := p.sim.world.Restore(p.sim.initSnap); err == nil {
		p.sim.curClip = -1
		p.sim.curStep = 0
		p.sim.atInit = true
		p.sim.evaluated = true
	}
	p.writeSimBodies3D()
}

func (p *TimelinePlayer) resetSimulationAfterPrecompute() {
	if p.sim == nil {
		return
	}
	if p.hasKinematicSimBody() {
		// Invalidate snapshots recorded while later parent-track offsets were not yet computed.
		for _, cc := range p.sim.clipByID {
			for i := 1; i < len(cc.snaps); i++ {
				cc.snaps[i] = simCachedSnap{}
			}
		}
	}
	p.resetSimulation()
	p.sim.stepCount = 0
}

type savedSimState struct {
	valid     bool
	snap      physics3d.WorldSnapshot
	curClip   int
	curStep   int
	atInit    bool
	evaluated bool
}

func (p *TimelinePlayer) saveSimState() savedSimState {
	if p.sim == nil {
		return savedSimState{}
	}
	return savedSimState{
		valid:     true,
		snap:      p.sim.world.Save(),
		curClip:   p.sim.curClip,
		curStep:   p.sim.curStep,
		atInit:    p.sim.atInit,
		evaluated: p.sim.evaluated,
	}
}

func (p *TimelinePlayer) restoreSimState(s savedSimState) {
	if !s.valid || p.sim == nil {
		return
	}
	if err := p.sim.world.Restore(s.snap); err == nil {
		p.sim.curClip = s.curClip
		p.sim.curStep = s.curStep
		p.sim.atInit = s.atInit
		p.sim.evaluated = s.evaluated
	}
}

func (p *TimelinePlayer) isAffectedBySimulationTrack(id string) bool {
	if p.sim == nil {
		return false
	}
	for _, bd := range p.sim.bindings {
		if p.isSelfOrDescendant3D(id, bd.id) {
			return true
		}
	}
	return false
}

func (p *TimelinePlayer) hasKinematicSimBody() bool {
	if p.sim == nil {
		return false
	}
	for _, bd := range p.sim.bindings {
		if bd.body.Kinematic {
			return true
		}
	}
	return false
}

func (p *TimelinePlayer) restoreBasePoseForKinematic3D() {
	p.restorePose3D()
	for _, id := range p.actorOrder {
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

func (p *TimelinePlayer) evalKinematicTracks3D(at time.Duration) {
	for _, id := range p.actorOrder {
		pose, _, _ := p.evalActor3D(id, at)
		p.writeActor3D(id, pose)
	}
	p.evalAnimations(at)
	p.evalDriverTracksAt(at, false, false)
	p.evalParent(at)
	p.evalConstraints(at)
	p.evalStretch(at)
	p.evalIK(at)
	p.evalSplineIK(at)
}

// syncKinematicBodiesFromScene moves each bound kinematic body to its object's evaluated world pose. With deriveVel, the body's Vel and AngVel become the motion from its current pose to the new one over one fixed step, because the contact solver takes a kinematic body's motion from its velocity and a body teleported at rest only pushes dynamic bodies out of overlap without transferring momentum; without deriveVel the body is placed at rest.
func (p *TimelinePlayer) syncKinematicBodiesFromScene(deriveVel bool) {
	if p.sim == nil {
		return
	}
	dtSec := float32(simulationStep.Seconds())
	for _, bd := range p.sim.bindings {
		if !bd.body.Kinematic {
			continue
		}
		wt := p.objectWorldTransform3D(bd.id)
		if !isFiniteVec3(wt.Pos) || !isFiniteQuat(wt.Rot) {
			continue
		}
		pos := physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z}
		r := wt.Rot.Norm()
		rot := physics3d.Quat{X: r.X, Y: r.Y, Z: r.Z, W: r.W}.Norm()
		if deriveVel {
			bd.body.Vel = pos.Sub(bd.body.Pos).Scale(1 / dtSec)
			bd.body.AngVel = physics3d.AngularVelocityBetween(bd.body.Rot, rot, dtSec)
		} else {
			bd.body.Vel = physics3d.Vec3{}
			bd.body.AngVel = physics3d.Vec3{}
		}
		bd.body.Pos = pos
		bd.body.Rot = rot
	}
}

func (p *TimelinePlayer) writeSimBodies3D() {
	if p.sim == nil {
		return
	}
	for _, bd := range p.sim.bindings {
		pos := math3d.Vec3{X: bd.body.Pos.X, Y: bd.body.Pos.Y, Z: bd.body.Pos.Z}
		if !isFiniteVec3(pos) {
			continue
		}
		rot := quatFromPhysics3D(bd.body.Rot)
		if n := p.nodes3D[bd.id]; n != nil {
			localPos, localRot := pos, rot
			if parent := n.Parent(); parent != nil {
				pw := parent.WorldTransform()
				if pw != math3d.TransformIdentity() {
					if inv, ok := pw.ToMat4().Inverse(); ok {
						localPos = inv.TransformPoint(pos)
						localRot = pw.Rot.Norm().Conj().Mul(rot).Norm()
					}
				}
			}
			n.Local.Pos = localPos
			n.Local.Rot = localRot
			if o := p.docObjects[bd.id]; o != nil {
				o.X, o.Y, o.PosZ = localPos.X, localPos.Y, localPos.Z
				o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(localRot)
			}
			continue
		}
		if o := p.docObjects[bd.id]; o != nil {
			localPos, localRot := pos, rot
			if parent := p.docParents[bd.id]; parent != nil {
				pw := p.docWorldTransform3D(parent.ID)
				if pw != math3d.TransformIdentity() {
					if inv, ok := pw.ToMat4().Inverse(); ok {
						localPos = inv.TransformPoint(pos)
						localRot = pw.Rot.Norm().Conj().Mul(rot).Norm()
					}
				}
			}
			o.X, o.Y, o.PosZ = localPos.X, localPos.Y, localPos.Z
			o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(localRot)
		}
	}
}
