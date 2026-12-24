package sceneformat

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// A 3D path_agent's follow route visits a path3d's points in order and, when the path is closed, its first point again: route index i is point i % len(points), and a closed path's route is one point longer than its point list.

// startFollow makes the agent patrol the path3d of object path from the route's first point on its next step.
func (pa *pathAgentRuntime) startFollow(path string, loop bool) {
	pa.follow = path
	pa.loop = loop
	pa.waypoint = 0
	pa.followPending = true
	pa.hasPending = false
}

// stop clears the agent's target, any target waiting for a navigation mesh, and its follow route.
func (pa *pathAgentRuntime) stop() {
	pa.hasPending = false
	pa.arrivedEmitted = false
	pa.unreachableEmitted = false
	pa.inLink = false
	pa.pendingLinks = pa.pendingLinks[:0]
	pa.follow = ""
	pa.followPending = false
	pa.awaitArrival = false
	if pa.agent != nil {
		pa.agent.ClearTarget()
	}
	if pa.agent3D != nil {
		pa.agent3D.ClearTarget()
	}
}

// ensureAgent3D returns the agent of a 3D path_agent on s.NavMesh3D, creating it at bo's 3D world position the first time a mesh is available and moving it onto a replaced mesh or scene filter, or nil while s.NavMesh3D is nil.
func (pa *pathAgentRuntime) ensureAgent3D(s *BuiltScene, bo *BuiltObject) *pathfind3d.NavAgent {
	if s == nil || bo == nil || bo.Doc == nil || s.NavMesh3D == nil || !pa.is3D {
		return nil
	}
	if pa.agent3D == nil {
		cfg := pathfind3d.NavAgentConfig{
			MaxSpeed:         pa.maxSpeed,
			MaxAcceleration:  pa.maxAcceleration,
			Radius:           pa.radius,
			StoppingDistance: pa.stoppingDistance,
			ArrivalRadius:    pa.arrivalRadius,
			Filter:           layerNavFilter(s.NavFilter3D, pa.filter),
		}
		pa.agent3D = pathfind3d.NewNavAgent(s.NavMesh3D, builtObjectWorldTransform3D(bo).Pos, cfg)
		pa.mesh3D = s.NavMesh3D
		pa.sceneFilter3D = s.NavFilter3D
		if pa.hasPending {
			pa.agent3D.SetTarget(math3d.Vec3{X: pa.pendingX, Y: pa.pendingY, Z: pa.pendingZ})
			pa.hasPending = false
			pa.awaitArrival = true
		}
		return pa.agent3D
	}
	if pa.mesh3D != s.NavMesh3D {
		pa.agent3D.SetMesh(s.NavMesh3D)
		pa.mesh3D = s.NavMesh3D
	}
	if pa.sceneFilter3D != s.NavFilter3D {
		pa.agent3D.SetFilter(layerNavFilter(s.NavFilter3D, pa.filter))
		pa.sceneFilter3D = s.NavFilter3D
	}
	return pa.agent3D
}

// layerNavFilter returns a new filter with a path_agent's own filter layered over the scene's: the agent's area costs and include flags replace the scene's, while what either one excludes stays excluded. It returns nil when both are nil.
func layerNavFilter(scene, own *pathfind3d.NavFilter) *pathfind3d.NavFilter {
	if scene == nil {
		return cloneNavFilterPtr(own)
	}
	f := cloneNavFilterPtr(scene)
	if own == nil {
		return f
	}
	if own.IncludeFlags != pathfind3d.NavFlagAll {
		f.IncludeFlags = own.IncludeFlags
	}
	f.ExcludeFlags |= own.ExcludeFlags
	for area, cost := range own.AreaCosts {
		f.SetAreaCost(area, cost)
	}
	for area, cost := range own.AreaEnterCosts {
		f.SetAreaEnterCost(area, cost)
	}
	for area, excluded := range own.ExcludedAreas {
		if excluded {
			f.ExcludeArea(area)
		}
	}
	return f
}

// pathPoints3D returns the world-space points of the path3d on object id and whether the path is closed, or false when id names no live object with a path3d.
func (s *BuiltScene) pathPoints3D(id string) ([]math3d.Vec3, bool, bool) {
	po := s.Object(id)
	if po.isDead() || po.Doc == nil || po.Doc.Path3D == nil || len(po.Doc.Path3D.Points) == 0 {
		return nil, false, false
	}
	world := builtObjectWorldTransform3D(po)
	pts := make([]math3d.Vec3, len(po.Doc.Path3D.Points))
	for i, p := range po.Doc.Path3D.Points {
		pts[i] = world.TransformPoint(math3d.Vec3{X: p.P[0], Y: p.P[1], Z: p.P[2]})
	}
	return pts, po.Doc.Path3D.Closed, true
}

func pathRouteLen(points int, closed bool) int {
	if closed {
		return points + 1
	}
	return points
}

// sendPathAgentToWaypoint points agent at the current route waypoint of oc's follow route, or ends the route when its path is gone.
func (s *BuiltScene) sendPathAgentToWaypoint(oc *objectControllers, agent *pathfind3d.NavAgent) {
	pa := &oc.pathAgent
	pa.followPending = false
	pts, closed, ok := s.pathPoints3D(pa.follow)
	if !ok {
		pa.follow = ""
		pa.awaitArrival = false
		agent.ClearTarget()
		return
	}
	if pa.waypoint < 0 || pa.waypoint >= pathRouteLen(len(pts), closed) {
		pa.waypoint = 0
	}
	// Sync position in case the object was repositioned externally since the agent last moved it.
	agent.SetPosition(builtObjectWorldTransform3D(oc.bo).Pos)
	agent.SetTarget(pts[pa.waypoint%len(pts)])
	pa.awaitArrival = true
}

func (s *BuiltScene) stepPathAgent3D(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	pa := &oc.pathAgent
	agent := pa.ensureAgent3D(s, bo)
	if agent == nil {
		return false
	}
	if cur := builtObjectWorldTransform3D(bo).Pos; pa.hasSynced3D && cur != pa.lastSynced3D {
		// Game code moved the object since the last step, so walk on from where it now stands instead of pulling it back.
		agent.SetPosition(cur)
	}
	if pa.follow != "" && pa.followPending {
		s.sendPathAgentToWaypoint(oc, agent)
	}

	agent.Step(dt)

	pos := agent.Pos()
	vel := agent.Vel()
	state := agent.State()

	world := builtObjectWorldTransform3D(bo)
	turn := false
	rot := world.Rot
	if pa.rotateObject && (vel.X != 0 || vel.Z != 0) {
		// Objects face -Z, so the yaw that turns -Z onto the horizontal velocity is atan2(-vx, -vz).
		want := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), float32(math.Atan2(-float64(vel.X), -float64(vel.Z))))
		if math.Abs(float64(want.Dot(world.Rot))) < 1-1e-7 {
			rot = want
			turn = true
		}
	}
	changed := false
	if turn {
		syncBuiltObject3D(bo, physics3d.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z}, physics3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W})
		changed = true
	} else if pos != world.Pos {
		setObjectWorldPos3D(bo, pos)
		changed = true
	}
	if changed && s.Physics != nil {
		s.Physics.syncMovedObject3D(bo)
	}
	pa.lastSynced3D = builtObjectWorldTransform3D(bo).Pos
	pa.hasSynced3D = true

	if state == pathfind3d.NavAgentArrived && pa.awaitArrival {
		pa.awaitArrival = false
		if pa.follow != "" {
			s.advancePathAgentFollow(oc, agent, pos)
		} else {
			tgt := agent.Target()
			s.emitBehaviorEvent(bo.ID, PathAgentComponentName+".arrived", PathAgentArrivedEvent{
				ObjectID: bo.ID,
				X:        pos.X,
				Y:        pos.Y,
				Z:        pos.Z,
				TargetX:  tgt.X,
				TargetY:  tgt.Y,
				TargetZ:  tgt.Z,
			})
		}
	}
	return changed
}

// advancePathAgentFollow moves oc's follow route past the waypoint the agent just reached at pos, sends the agent on, and emits path_agent.waypoint and, at the end of a route without loop, path_agent.finished.
func (s *BuiltScene) advancePathAgentFollow(oc *objectControllers, agent *pathfind3d.NavAgent, pos math3d.Vec3) {
	pa := &oc.pathAgent
	path := pa.follow
	pts, closed, ok := s.pathPoints3D(path)
	if !ok {
		pa.follow = ""
		pa.followPending = false
		return
	}
	reached := pa.waypoint % len(pts)
	finished := false
	next := pa.waypoint + 1
	if next >= pathRouteLen(len(pts), closed) {
		switch {
		case !pa.loop:
			finished = true
		case closed:
			// The route ended on the first point again, so the next lap starts at the second.
			next = 1
		default:
			next = 0
		}
	}
	if finished {
		pa.follow = ""
		pa.followPending = false
	} else {
		pa.waypoint = next
		s.sendPathAgentToWaypoint(oc, agent)
	}
	id := oc.bo.ID
	s.emitBehaviorEvent(id, PathAgentComponentName+".waypoint", PathAgentWaypointEvent{
		ObjectID: id,
		Path:     path,
		Index:    reached,
		X:        pos.X,
		Y:        pos.Y,
		Z:        pos.Z,
	})
	if finished {
		s.emitBehaviorEvent(id, PathAgentComponentName+".finished", PathAgentFinishedEvent{
			ObjectID: id,
			Path:     path,
			X:        pos.X,
			Y:        pos.Y,
			Z:        pos.Z,
		})
	}
}

func (s *BuiltScene) pathAgentMoveTo3DOn(oc *objectControllers, target math3d.Vec3) bool {
	pa := &oc.pathAgent
	pa.follow = ""
	pa.followPending = false
	pa.awaitArrival = false
	agent := pa.ensureAgent3D(s, oc.bo)
	if agent == nil {
		pa.hasPending = true
		pa.pendingX, pa.pendingY, pa.pendingZ = target.X, target.Y, target.Z
		return true
	}
	// Sync position in case the object was repositioned externally before issuing moveTo.
	agent.SetPosition(builtObjectWorldTransform3D(oc.bo).Pos)
	agent.SetTarget(target)
	pa.awaitArrival = true
	return true
}

func (s *BuiltScene) pathAgentFollowOn(oc *objectControllers, path string, loop bool) bool {
	pa := &oc.pathAgent
	if !oc.hasPathAgent || oc.bo.isDead() || oc.bo.Doc == nil || !pa.is3D {
		return false
	}
	if _, _, ok := s.pathPoints3D(path); !ok {
		return false
	}
	pa.startFollow(path, loop)
	if agent := pa.ensureAgent3D(s, oc.bo); agent != nil {
		s.sendPathAgentToWaypoint(oc, agent)
	}
	return true
}

// PathAgentMoveTo3D commands objectID's "path_agent" component in a 3D scene to walk to target on BuiltScene.NavMesh3D, ending any path it follows. Before NavMesh3D is set the target waits for it. It returns false for a 2D scene's path_agent or a non-finite target.
func (s *BuiltScene) PathAgentMoveTo3D(objectID string, target math3d.Vec3) bool {
	if s == nil || s.controllerByID == nil || !target.IsFinite() {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || oc.bo.Doc == nil || !oc.hasPathAgent || !oc.pathAgent.is3D {
		return false
	}
	return s.pathAgentMoveTo3DOn(oc, target)
}

// PathAgentFollow commands objectID's "path_agent" component in a 3D scene to patrol the path3d of object path from its first point, as the follow field does, repeating the route when loop is true. It returns false for a 2D scene's path_agent or when path names no object with a path3d.
func (s *BuiltScene) PathAgentFollow(objectID, path string, loop bool) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil {
		return false
	}
	return s.pathAgentFollowOn(oc, path, loop)
}

func (s *BuiltScene) pathAgentState3D(oc *objectControllers) PathAgentRuntimeState {
	pa := &oc.pathAgent
	st := PathAgentRuntimeState{
		Enabled:          pa.enabled,
		State:            pathfind.NavAgentIdle,
		AvoidanceEnabled: pa.avoidanceEnabled,
		Stationary:       pa.stationary,
		Follow:           pa.follow,
		Loop:             pa.loop,
	}
	if pa.follow != "" {
		st.Waypoint = pa.waypoint
		if pts, _, ok := s.pathPoints3D(pa.follow); ok {
			st.Waypoint = pa.waypoint % len(pts)
		}
	}
	agent := pa.ensureAgent3D(s, oc.bo)
	if agent == nil {
		st.HasTarget = pa.hasPending
		st.TargetX, st.TargetY, st.TargetZ = pa.pendingX, pa.pendingY, pa.pendingZ
		return st
	}
	vel := agent.Vel()
	tgt := agent.Target()
	// pathfind3d.NavAgentState has the same values as pathfind.NavAgentState.
	st.State = pathfind.NavAgentState(agent.State())
	st.IsMoving = agent.State() == pathfind3d.NavAgentMoving
	st.HasTarget = agent.HasTarget()
	st.TargetX, st.TargetY, st.TargetZ = tgt.X, tgt.Y, tgt.Z
	st.VelocityX, st.VelocityY, st.VelocityZ = vel.X, vel.Y, vel.Z
	return st
}

// setObjectWorldPos3D moves bo so its 3D world position is pos, keeping its local rotation and scale.
func setObjectWorldPos3D(bo *BuiltObject, pos math3d.Vec3) {
	if bo == nil || bo.Doc == nil {
		return
	}
	local := pos
	if bo.Parent != nil {
		pw := builtObjectWorldTransform3D(bo.Parent)
		local = pw.Rot.Inverse().RotateVec3(pos.Sub(pw.Pos))
		if pw.Scale.X != 0 {
			local.X /= pw.Scale.X
		}
		if pw.Scale.Y != 0 {
			local.Y /= pw.Scale.Y
		}
		if pw.Scale.Z != 0 {
			local.Z /= pw.Scale.Z
		}
	}
	bo.Doc.X = local.X
	bo.Doc.Y = local.Y
	bo.Doc.PosZ = local.Z
	bo.Sync()
}
