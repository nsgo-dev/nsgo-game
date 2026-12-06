package cutscene

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/physics3d"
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
	if q == (physics3d.Quat{}) {
		return math3d.QuatIdentity()
	}
	return math3d.Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W}.Norm()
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
	for _, tr := range sim.tracks {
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
		// source of a desired clip-local step and replay the furthest state. This
		// lets independent tracks coexist while keeping a single deterministic
		// world snapshot and avoids a later track silently masking an earlier one.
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
			stepAt := clipStart + time.Duration(nextStep)*time.Second/simulationStepRate
			p.restoreBasePoseForKinematic3D()
			p.evalKinematicTracks3D(stepAt)
			p.syncKinematicBodiesFromScene()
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
	p.restoreBasePose3D()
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
	p.evalAim(at)
	p.evalIK(at)
	p.evalSplineIK(at)
}

func (p *TimelinePlayer) syncKinematicBodiesFromScene() {
	if p.sim == nil {
		return
	}
	for _, bd := range p.sim.bindings {
		if !bd.body.Kinematic {
			continue
		}
		wt := p.objectWorldTransform3D(bd.id)
		bd.body.Pos = physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z}
		rot := wt.Rot.Norm()
		bd.body.Rot = physics3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W}.Norm()
	}
}

func (p *TimelinePlayer) objectWorldTransform3D(id string) math3d.Transform {
	if n := p.nodes3D[id]; n != nil {
		return n.WorldTransform()
	}
	if _, ok := p.docObjects[id]; ok {
		return p.docWorldTransform3D(id)
	}
	return math3d.TransformIdentity()
}

func (p *TimelinePlayer) writeSimBodies3D() {
	if p.sim == nil {
		return
	}
	for _, bd := range p.sim.bindings {
		pos := math3d.Vec3{X: bd.body.Pos.X, Y: bd.body.Pos.Y, Z: bd.body.Pos.Z}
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
