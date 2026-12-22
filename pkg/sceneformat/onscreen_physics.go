package sceneformat

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
)

type onScreenPausedPhysics struct {
	hasRigid     bool
	rigidVX      float32
	rigidVY      float32
	rigidAngVel  float32
	hasKinematic bool
	kinVX        float32
	kinVY        float32
	hasTrigger   bool
}

// syncOnScreenPhysics pauses 2D physics bindings whose object (or enclosing subtree)
// is currently off-screen under an on_screen component with "physics" in its pause list,
// and restores saved velocities/simulation membership cleanly when back on-screen or
// when the holding notifier is freed.
func (s *BuiltScene) syncOnScreenPhysics() {
	if s == nil {
		return
	}
	ps := s.Physics
	if ps == nil {
		clear(s.onScreenPhysics)
		return
	}
	for _, b2 := range ps.bindings2D {
		if b2 == nil || b2.bo == nil {
			continue
		}
		bo := b2.bo
		wantPaused := !bo.isDead() && s.onScreenPaused(bo, onScreenPausePhysics)
		st, isPaused := s.onScreenPhysics[bo]
		if wantPaused && !isPaused {
			s.pauseBindingPhysics2D(ps, b2)
		} else if !wantPaused && isPaused {
			s.resumeBindingPhysics2D(ps, b2, st)
			delete(s.onScreenPhysics, bo)
		}
	}
	// Prune any dead objects still present in the tracking map.
	for bo := range s.onScreenPhysics {
		if bo.isDead() {
			delete(s.onScreenPhysics, bo)
		}
	}
}

func (s *BuiltScene) pauseBindingPhysics2D(ps *PhysicsScene, b2 *physicsBinding2D) {
	if s.onScreenPhysics == nil {
		s.onScreenPhysics = make(map[*BuiltObject]*onScreenPausedPhysics)
	}
	st := &onScreenPausedPhysics{}
	if b2.rigid != nil && ps.Rigid2D != nil {
		st.hasRigid = true
		st.rigidVX = b2.rigid.VX
		st.rigidVY = b2.rigid.VY
		st.rigidAngVel = b2.rigid.AngularVel
		ps.Rigid2D.RemoveBody(b2.rigid)
		for _, er := range b2.extraRigids {
			ps.Rigid2D.RemoveBody(er)
		}
	}
	if b2.kind == "kinematic" && b2.body != nil {
		st.hasKinematic = true
		st.kinVX = b2.body.VX
		st.kinVY = b2.body.VY
		b2.body.VX = 0
		b2.body.VY = 0
	}
	if b2.isTrigger && b2.trigger != nil {
		st.hasTrigger = true
		if ps.World2D != nil {
			ps.World2D.Triggers = removePhysicsTrigger2D(ps.World2D.Triggers, b2.trigger)
			for _, et := range b2.extraTriggers {
				ps.World2D.Triggers = removePhysicsTrigger2D(ps.World2D.Triggers, et)
			}
		}
		if ps.Rigid2D != nil {
			ps.Rigid2D.Triggers = removePhysicsTrigger2D(ps.Rigid2D.Triggers, b2.trigger)
			for _, et := range b2.extraTriggers {
				ps.Rigid2D.Triggers = removePhysicsTrigger2D(ps.Rigid2D.Triggers, et)
			}
		}
	}
	s.onScreenPhysics[b2.bo] = st
}

func (s *BuiltScene) resumeBindingPhysics2D(ps *PhysicsScene, b2 *physicsBinding2D, st *onScreenPausedPhysics) {
	if st == nil || b2.bo.isDead() {
		return
	}
	if st.hasRigid && b2.rigid != nil && ps.Rigid2D != nil {
		b2.rigid.VX = st.rigidVX
		b2.rigid.VY = st.rigidVY
		b2.rigid.AngularVel = st.rigidAngVel
		if !slices.Contains(ps.Rigid2D.Bodies, b2.rigid) {
			ps.Rigid2D.AddBody(b2.rigid)
		}
		b2.rigid.Wake()
		for _, er := range b2.extraRigids {
			if !slices.Contains(ps.Rigid2D.Bodies, er) {
				ps.Rigid2D.AddBody(er)
			}
			er.Wake()
		}
	}
	if st.hasKinematic && b2.body != nil {
		if b2.body.VX == 0 {
			b2.body.VX = st.kinVX
		}
		if b2.body.VY == 0 {
			b2.body.VY = st.kinVY
		}
	}
	if st.hasTrigger && b2.trigger != nil {
		if ps.World2D != nil {
			if !slices.Contains(ps.World2D.Triggers, b2.trigger) {
				ps.World2D.AddTrigger(b2.trigger)
			}
			for _, et := range b2.extraTriggers {
				if !slices.Contains(ps.World2D.Triggers, et) {
					ps.World2D.AddTrigger(et)
				}
			}
		}
		if ps.Rigid2D != nil {
			if !slices.Contains(ps.Rigid2D.Triggers, b2.trigger) {
				ps.Rigid2D.Triggers = append(ps.Rigid2D.Triggers, b2.trigger)
			}
			for _, et := range b2.extraTriggers {
				if !slices.Contains(ps.Rigid2D.Triggers, et) {
					ps.Rigid2D.Triggers = append(ps.Rigid2D.Triggers, et)
				}
			}
		}
	}
}

func removePhysicsTrigger2D(list []*physics.Trigger, target *physics.Trigger) []*physics.Trigger {
	for i, t := range list {
		if t == target {
			copy(list[i:], list[i+1:])
			list[len(list)-1] = nil
			return list[:len(list)-1]
		}
	}
	return list
}
