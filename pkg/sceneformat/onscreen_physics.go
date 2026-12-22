package sceneformat

import "slices"

type onScreenPausedPhysics struct {
	hasBody      bool
	hasRigid     bool
	rigidVX      float32
	rigidVY      float32
	rigidAngVel  float32
	hasKinematic bool
	kinVX        float32
	kinVY        float32
	hasTrigger   bool
}

func (s *BuiltScene) clearOnScreenPhysicsBinding(b2 *physicsBinding2D) {
	if s == nil || b2 == nil || len(s.onScreenPhysics) == 0 {
		return
	}
	delete(s.onScreenPhysics, b2)
}

func (s *BuiltScene) clearOnScreenPhysicsForObject(bo *BuiltObject) {
	if s == nil || bo == nil || len(s.onScreenPhysics) == 0 {
		return
	}
	for b2 := range s.onScreenPhysics {
		if b2 == nil || b2.bo == bo {
			delete(s.onScreenPhysics, b2)
		}
	}
}

func (ps *PhysicsScene) isOnScreenPaused2D(b2 *physicsBinding2D) bool {
	return ps != nil && ps.Scene != nil && b2 != nil && ps.Scene.onScreenPhysics[b2] != nil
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
	var live map[*physicsBinding2D]struct{}
	if len(s.onScreenPhysics) > 0 {
		live = make(map[*physicsBinding2D]struct{}, len(ps.bindings2D))
	}
	for _, b2 := range ps.bindings2D {
		if b2 == nil || b2.bo == nil {
			continue
		}
		if live != nil {
			live[b2] = struct{}{}
		}
		bo := b2.bo
		wantPaused := bo.Active() && s.onScreenPaused(bo, onScreenPausePhysics)
		st, isPaused := s.onScreenPhysics[b2]
		if wantPaused && !isPaused {
			s.pauseBindingPhysics2D(ps, b2)
		} else if !wantPaused && isPaused {
			if bo.Active() {
				s.resumeBindingPhysics2D(ps, b2, st)
			}
			delete(s.onScreenPhysics, b2)
		}
	}
	// Prune any bindings that were removed from ps.bindings2D (e.g. Free or DataLayer unload/reload).
	if live != nil {
		for b2 := range s.onScreenPhysics {
			if _, ok := live[b2]; !ok || b2 == nil || b2.bo == nil || !b2.bo.Active() {
				delete(s.onScreenPhysics, b2)
			}
		}
	}
}

func (s *BuiltScene) pauseBindingPhysics2D(ps *PhysicsScene, b2 *physicsBinding2D) {
	if s.onScreenPhysics == nil {
		s.onScreenPhysics = make(map[*physicsBinding2D]*onScreenPausedPhysics)
	}
	st := &onScreenPausedPhysics{}
	if b2.body != nil && ps.World2D != nil {
		st.hasBody = true
		ps.World2D.Remove(b2.body)
		for _, eb := range b2.extraBodies {
			ps.World2D.Remove(eb)
		}
	}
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
			ps.World2D.RemoveTrigger(b2.trigger)
			for _, et := range b2.extraTriggers {
				ps.World2D.RemoveTrigger(et)
			}
		}
		if ps.Rigid2D != nil {
			ps.Rigid2D.RemoveTrigger(b2.trigger)
			for _, et := range b2.extraTriggers {
				ps.Rigid2D.RemoveTrigger(et)
			}
		}
	}
	s.onScreenPhysics[b2] = st
}

func (s *BuiltScene) resumeBindingPhysics2D(ps *PhysicsScene, b2 *physicsBinding2D, st *onScreenPausedPhysics) {
	if st == nil || b2 == nil || b2.bo == nil || !b2.bo.Active() {
		return
	}
	if st.hasBody && b2.body != nil && ps.World2D != nil {
		if !slices.Contains(ps.World2D.Bodies, b2.body) {
			ps.World2D.Add(b2.body)
		}
		for _, eb := range b2.extraBodies {
			if !slices.Contains(ps.World2D.Bodies, eb) {
				ps.World2D.Add(eb)
			}
		}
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
				ps.Rigid2D.AddTrigger(b2.trigger)
			}
			for _, et := range b2.extraTriggers {
				if !slices.Contains(ps.Rigid2D.Triggers, et) {
					ps.Rigid2D.AddTrigger(et)
				}
			}
		}
	}
}
