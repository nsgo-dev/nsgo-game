package sceneformat

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo/core"
)

// ControllerSnapshotVersion is the format version written by BuiltScene.Snapshot and accepted by BuiltScene.Restore.
const ControllerSnapshotVersion = 1

// ControllerSnapshot captures the deterministic runtime state of all built-in input-driven controller components
// on a BuiltScene as a plain-text YAML/JSON-serializable value (never encoding/gob).
type ControllerSnapshot struct {
	Version            int                        `yaml:"version" json:"version"`
	PrevPointerPressed bool                       `yaml:"prevPointerPressed,omitempty" json:"prevPointerPressed,omitempty"`
	Objects            []ObjectControllerSnapshot `yaml:"objects,omitempty" json:"objects,omitempty"`
	MapEvents          []MapEventObjectSnapshot   `yaml:"mapEvents,omitempty" json:"mapEvents,omitempty"`
}

// ObjectControllerSnapshot holds one object's transform and attached controller runtime snapshots. PosZ, RotX, RotY and RotZ complete the transform of an object whose path_agent runs in a 3D scene; they are 0 for every other object.
type ObjectControllerSnapshot struct {
	ID             string                            `yaml:"id" json:"id"`
	X              float32                           `yaml:"x,omitempty" json:"x,omitempty"`
	Y              float32                           `yaml:"y,omitempty" json:"y,omitempty"`
	Rotation       float32                           `yaml:"rotation,omitempty" json:"rotation,omitempty"`
	PosZ           float32                           `yaml:"posZ,omitempty" json:"posZ,omitempty"`
	RotX           float32                           `yaml:"rotX,omitempty" json:"rotX,omitempty"`
	RotY           float32                           `yaml:"rotY,omitempty" json:"rotY,omitempty"`
	RotZ           float32                           `yaml:"rotZ,omitempty" json:"rotZ,omitempty"`
	Platform       *PlatformControllerSnapshot       `yaml:"platform,omitempty" json:"platform,omitempty"`
	EightDirection *EightDirectionControllerSnapshot `yaml:"eightDirection,omitempty" json:"eightDirection,omitempty"`
	TileMovement   *TileMovementControllerSnapshot   `yaml:"tileMovement,omitempty" json:"tileMovement,omitempty"`
	Car            *CarControllerSnapshot            `yaml:"car,omitempty" json:"car,omitempty"`
	DragDrop       *DragDropControllerSnapshot       `yaml:"dragDrop,omitempty" json:"dragDrop,omitempty"`
	Turret         *TurretControllerSnapshot         `yaml:"turret,omitempty" json:"turret,omitempty"`
	LineOfSight    *LineOfSightControllerSnapshot    `yaml:"lineOfSight,omitempty" json:"lineOfSight,omitempty"`
	PathAgent      *PathAgentControllerSnapshot      `yaml:"pathAgent,omitempty" json:"pathAgent,omitempty"`
}

// PlatformControllerSnapshot is the serializable state of a "platform" controller.
type PlatformControllerSnapshot struct {
	Enabled      bool                          `yaml:"enabled" json:"enabled"`
	VX           float32                       `yaml:"vx,omitempty" json:"vx,omitempty"`
	VY           float32                       `yaml:"vy,omitempty" json:"vy,omitempty"`
	Grounded     bool                          `yaml:"grounded,omitempty" json:"grounded,omitempty"`
	BodyGrounded bool                          `yaml:"bodyGrounded,omitempty" json:"bodyGrounded,omitempty"`
	OnCeiling    bool                          `yaml:"onCeiling,omitempty" json:"onCeiling,omitempty"`
	OnLeftWall   bool                          `yaml:"onLeftWall,omitempty" json:"onLeftWall,omitempty"`
	OnRightWall  bool                          `yaml:"onRightWall,omitempty" json:"onRightWall,omitempty"`
	WasGrounded  bool                          `yaml:"wasGrounded,omitempty" json:"wasGrounded,omitempty"`
	SimPrevJump  bool                          `yaml:"simPrevJump,omitempty" json:"simPrevJump,omitempty"`
	Controller   platformer.ControllerSnapshot `yaml:"controller" json:"controller"`
}

// EightDirectionControllerSnapshot is the serializable state of an "eight_direction" controller.
type EightDirectionControllerSnapshot struct {
	Enabled    bool    `yaml:"enabled" json:"enabled"`
	VelocityX  float32 `yaml:"velocityX,omitempty" json:"velocityX,omitempty"`
	VelocityY  float32 `yaml:"velocityY,omitempty" json:"velocityY,omitempty"`
	DirectionX float32 `yaml:"directionX,omitempty" json:"directionX,omitempty"`
	DirectionY float32 `yaml:"directionY,omitempty" json:"directionY,omitempty"`
	Moving     bool    `yaml:"moving,omitempty" json:"moving,omitempty"`
	Angle      float32 `yaml:"angle,omitempty" json:"angle,omitempty"`
}

// TileMovementControllerSnapshot is the serializable state of a "tile_movement" controller.
type TileMovementControllerSnapshot struct {
	Enabled  bool    `yaml:"enabled" json:"enabled"`
	Moving   bool    `yaml:"moving,omitempty" json:"moving,omitempty"`
	StartX   float64 `yaml:"startX,omitempty" json:"startX,omitempty"`
	StartY   float64 `yaml:"startY,omitempty" json:"startY,omitempty"`
	TargetX  float64 `yaml:"targetX,omitempty" json:"targetX,omitempty"`
	TargetY  float64 `yaml:"targetY,omitempty" json:"targetY,omitempty"`
	Progress float64 `yaml:"progress,omitempty" json:"progress,omitempty"`
	Col      int     `yaml:"col,omitempty" json:"col,omitempty"`
	Row      int     `yaml:"row,omitempty" json:"row,omitempty"`
	FacingX  int     `yaml:"facingX,omitempty" json:"facingX,omitempty"`
	FacingY  int     `yaml:"facingY,omitempty" json:"facingY,omitempty"`
	StepDirX int     `yaml:"stepDirX,omitempty" json:"stepDirX,omitempty"`
	StepDirY int     `yaml:"stepDirY,omitempty" json:"stepDirY,omitempty"`
}

// CarControllerSnapshot is the serializable state of a "car" controller.
type CarControllerSnapshot struct {
	Enabled   bool    `yaml:"enabled" json:"enabled"`
	VelocityX float64 `yaml:"velocityX,omitempty" json:"velocityX,omitempty"`
	VelocityY float64 `yaml:"velocityY,omitempty" json:"velocityY,omitempty"`
	Heading   float64 `yaml:"heading,omitempty" json:"heading,omitempty"`
}

// DragDropControllerSnapshot is the serializable state of a "drag_drop" controller.
type DragDropControllerSnapshot struct {
	Enabled     bool    `yaml:"enabled" json:"enabled"`
	Dragging    bool    `yaml:"dragging,omitempty" json:"dragging,omitempty"`
	GrabOffsetX float32 `yaml:"grabOffsetX,omitempty" json:"grabOffsetX,omitempty"`
	GrabOffsetY float32 `yaml:"grabOffsetY,omitempty" json:"grabOffsetY,omitempty"`
}

// TurretControllerSnapshot is the serializable state of a "turret" controller.
type TurretControllerSnapshot struct {
	Enabled  bool    `yaml:"enabled" json:"enabled"`
	TargetID string  `yaml:"targetID,omitempty" json:"targetID,omitempty"`
	TargetX  float32 `yaml:"targetX,omitempty" json:"targetX,omitempty"`
	TargetY  float32 `yaml:"targetY,omitempty" json:"targetY,omitempty"`
	Aimed    bool    `yaml:"aimed,omitempty" json:"aimed,omitempty"`
	Cooldown float64 `yaml:"cooldown,omitempty" json:"cooldown,omitempty"`
}

// LineOfSightControllerSnapshot is the serializable state of a "line_of_sight" controller.
type LineOfSightControllerSnapshot struct {
	Enabled     bool     `yaml:"enabled" json:"enabled"`
	TargetID    string   `yaml:"targetID,omitempty" json:"targetID,omitempty"`
	SeenTargets []string `yaml:"seenTargets,omitempty" json:"seenTargets,omitempty"`
}

// PathAgentControllerSnapshot is the serializable state of a "path_agent" controller. The Z and follow fields are set only in a 3D scene.
type PathAgentControllerSnapshot struct {
	Enabled          bool    `yaml:"enabled" json:"enabled"`
	HasTarget        bool    `yaml:"hasTarget,omitempty" json:"hasTarget,omitempty"`
	TargetX          float32 `yaml:"targetX,omitempty" json:"targetX,omitempty"`
	TargetY          float32 `yaml:"targetY,omitempty" json:"targetY,omitempty"`
	VelocityX        float32 `yaml:"velocityX,omitempty" json:"velocityX,omitempty"`
	VelocityY        float32 `yaml:"velocityY,omitempty" json:"velocityY,omitempty"`
	State            string  `yaml:"state,omitempty" json:"state,omitempty"`
	AvoidanceEnabled *bool   `yaml:"avoidanceEnabled,omitempty" json:"avoidanceEnabled,omitempty"`
	Stationary       *bool   `yaml:"stationary,omitempty" json:"stationary,omitempty"`
	TargetZ          float32 `yaml:"targetZ,omitempty" json:"targetZ,omitempty"`
	VelocityZ        float32 `yaml:"velocityZ,omitempty" json:"velocityZ,omitempty"`
	// Follow is the ID of the object whose path3d the agent follows, or empty.
	Follow string `yaml:"follow,omitempty" json:"follow,omitempty"`
	// Waypoint is the agent's position along its follow route: the index of the path3d point it walks toward, or the point count while it returns to the first point of a closed path.
	Waypoint int `yaml:"waypoint,omitempty" json:"waypoint,omitempty"`
	// Loop reports whether the follow route repeats.
	Loop bool `yaml:"loop,omitempty" json:"loop,omitempty"`
	// FollowPending reports that the agent has not yet been sent toward Waypoint.
	FollowPending bool `yaml:"followPending,omitempty" json:"followPending,omitempty"`
}

// Snapshot returns a versioned, deterministic, YAML/JSON-serializable snapshot of all live
// input-driven controller components on s and their objects' transforms.
func (s *BuiltScene) Snapshot() ControllerSnapshot {
	snap := ControllerSnapshot{
		Version: ControllerSnapshotVersion,
	}
	if s == nil {
		return snap
	}
	snap.PrevPointerPressed = s.prevPointerPressed
	snap.MapEvents = s.snapshotMapEvents()
	if len(s.controllers) == 0 {
		return snap
	}

	objs := make([]ObjectControllerSnapshot, 0, len(s.controllers))
	for _, oc := range s.controllers {
		if oc == nil || oc.bo.isDead() || oc.bo.Doc == nil {
			continue
		}
		bo := oc.bo
		od := bo.Doc
		osnap := ObjectControllerSnapshot{
			ID:       bo.ID,
			X:        od.X,
			Y:        od.Y,
			Rotation: od.Rotation,
		}
		if oc.hasPathAgent && oc.pathAgent.is3D {
			osnap.PosZ, osnap.RotX, osnap.RotY, osnap.RotZ = od.PosZ, od.RotX, od.RotY, od.RotZ
		}
		if oc.hasPlatform {
			pr := &oc.platform
			ctl := pr.ensureController(s, bo)
			ps := &PlatformControllerSnapshot{
				Enabled:     pr.enabled,
				WasGrounded: pr.wasGrounded,
				SimPrevJump: pr.simPrevJump,
				Controller:  ctl.Snapshot(),
			}
			if pr.cb != nil {
				ps.Grounded = pr.cb.Grounded
				if pr.cb.Body != nil {
					ps.VX = pr.cb.Body.VX
					ps.VY = pr.cb.Body.VY
					ps.BodyGrounded = pr.cb.Body.Grounded
					ps.OnCeiling = pr.cb.Body.OnCeiling
					ps.OnLeftWall = pr.cb.Body.OnLeftWall
					ps.OnRightWall = pr.cb.Body.OnRightWall
				}
			}
			osnap.Platform = ps
		}
		if oc.hasEightDir {
			ed := &oc.eightDir
			osnap.EightDirection = &EightDirectionControllerSnapshot{
				Enabled:    ed.enabled,
				VelocityX:  ed.state.VelocityX,
				VelocityY:  ed.state.VelocityY,
				DirectionX: ed.last.DirectionX,
				DirectionY: ed.last.DirectionY,
				Moving:     ed.last.Moving,
				Angle:      ed.last.Angle,
			}
		}
		if oc.hasTileMove {
			tm := &oc.tileMove
			osnap.TileMovement = &TileMovementControllerSnapshot{
				Enabled:  tm.enabled,
				Moving:   tm.moving,
				StartX:   tm.startX,
				StartY:   tm.startY,
				TargetX:  tm.targetX,
				TargetY:  tm.targetY,
				Progress: tm.progress,
				Col:      tm.col,
				Row:      tm.row,
				FacingX:  tm.facingX,
				FacingY:  tm.facingY,
				StepDirX: tm.stepDirX,
				StepDirY: tm.stepDirY,
			}
		}
		if oc.hasCar {
			c := &oc.car
			osnap.Car = &CarControllerSnapshot{
				Enabled:   c.enabled,
				VelocityX: c.vx,
				VelocityY: c.vy,
				Heading:   c.heading,
			}
		}
		if oc.hasDragDrop {
			dd := &oc.dragDrop
			osnap.DragDrop = &DragDropControllerSnapshot{
				Enabled:     dd.enabled,
				Dragging:    dd.dragging,
				GrabOffsetX: dd.grabOffsetX,
				GrabOffsetY: dd.grabOffsetY,
			}
		}
		if oc.hasTurret {
			tu := &oc.turret
			osnap.Turret = &TurretControllerSnapshot{
				Enabled:  tu.enabled,
				TargetID: tu.targetID,
				TargetX:  tu.targetX,
				TargetY:  tu.targetY,
				Aimed:    tu.aimed,
				Cooldown: tu.cooldown,
			}
		}
		if oc.hasLineOfSight {
			los := &oc.lineOfSight
			osnap.LineOfSight = &LineOfSightControllerSnapshot{
				Enabled:     los.enabled,
				TargetID:    los.targetID,
				SeenTargets: slices.Clone(los.seenIDs),
			}
		}
		if oc.hasPathAgent && oc.pathAgent.is3D {
			osnap.PathAgent = s.snapshotPathAgent3D(oc)
		} else if oc.hasPathAgent {
			pa := &oc.pathAgent
			agent := pa.ensureAgent(s, bo)
			avoid := pa.avoidanceEnabled
			stat := pa.stationary
			ps := &PathAgentControllerSnapshot{
				Enabled:          pa.enabled,
				State:            pathfind.NavAgentIdle.String(),
				AvoidanceEnabled: &avoid,
				Stationary:       &stat,
			}
			if agent != nil {
				ps.HasTarget = agent.HasTarget()
				ps.TargetX = float32(agent.Target().X)
				ps.TargetY = float32(agent.Target().Y)
				ps.VelocityX = float32(agent.Vel().X)
				ps.VelocityY = float32(agent.Vel().Y)
				ps.State = agent.State().String()
			} else if pa.hasPending {
				ps.HasTarget = true
				ps.TargetX = pa.pendingX
				ps.TargetY = pa.pendingY
			}
			osnap.PathAgent = ps
		}
		objs = append(objs, osnap)
	}
	snap.Objects = objs
	return snap
}

func finite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Restore validates snap and atomically restores all snapshotted controller states and object transforms on s.
// If validation fails for any object or field, s is left completely unchanged.
func (s *BuiltScene) Restore(snap ControllerSnapshot) error {
	if s == nil {
		return errors.New("sceneformat: cannot restore nil BuiltScene")
	}
	if snap.Version != ControllerSnapshotVersion {
		return fmt.Errorf("sceneformat: unsupported controller snapshot version %d (want %d)", snap.Version, ControllerSnapshotVersion)
	}

	// Phase 1: validate every entry before mutating anything.
	seen := make(map[string]struct{}, len(snap.Objects))
	resolved := make([]*objectControllers, len(snap.Objects))
	for i := range snap.Objects {
		osnap := &snap.Objects[i]
		if osnap.ID == "" {
			return fmt.Errorf("sceneformat: snapshot object[%d] has empty id", i)
		}
		if _, dup := seen[osnap.ID]; dup {
			return fmt.Errorf("sceneformat: snapshot contains duplicate object id %q", osnap.ID)
		}
		seen[osnap.ID] = struct{}{}

		if !finiteFloat32(osnap.X) || !finiteFloat32(osnap.Y) || !finiteFloat32(osnap.Rotation) ||
			!finiteFloat32(osnap.PosZ) || !finiteFloat32(osnap.RotX) || !finiteFloat32(osnap.RotY) || !finiteFloat32(osnap.RotZ) {
			return fmt.Errorf("sceneformat: snapshot object %q has non-finite transform", osnap.ID)
		}
		oc := s.controllerByID[osnap.ID]
		if oc == nil || oc.bo.isDead() || oc.bo.Doc == nil {
			return fmt.Errorf("sceneformat: snapshot references unknown or dead controller object %q", osnap.ID)
		}
		resolved[i] = oc

		if ps := osnap.Platform; ps != nil {
			if !oc.hasPlatform {
				return fmt.Errorf("sceneformat: snapshot object %q has platform state but object has no platform component", osnap.ID)
			}
			if !finiteFloat32(ps.VX) || !finiteFloat32(ps.VY) {
				return fmt.Errorf("sceneformat: snapshot object %q platform has non-finite velocity", osnap.ID)
			}
			// Dry-run validate platformer.ControllerSnapshot on a throwaway controller.
			dry, err := platformer.NewController(nil, oc.platform.cfg)
			if err != nil {
				return err
			}
			if err := dry.Restore(ps.Controller); err != nil {
				return fmt.Errorf("sceneformat: snapshot object %q platform: %w", osnap.ID, err)
			}
		}
		if ed := osnap.EightDirection; ed != nil {
			if !oc.hasEightDir {
				return fmt.Errorf("sceneformat: snapshot object %q has eight_direction state but object has no eight_direction component", osnap.ID)
			}
			for _, v := range []float32{ed.VelocityX, ed.VelocityY, ed.DirectionX, ed.DirectionY, ed.Angle} {
				if !finiteFloat32(v) {
					return fmt.Errorf("sceneformat: snapshot object %q eight_direction has non-finite value", osnap.ID)
				}
			}
		}
		if tm := osnap.TileMovement; tm != nil {
			if !oc.hasTileMove {
				return fmt.Errorf("sceneformat: snapshot object %q has tile_movement state but object has no tile_movement component", osnap.ID)
			}
			for _, v := range []float64{tm.StartX, tm.StartY, tm.TargetX, tm.TargetY, tm.Progress} {
				if !finite64(v) {
					return fmt.Errorf("sceneformat: snapshot object %q tile_movement has non-finite value", osnap.ID)
				}
			}
			if tm.Progress < 0 || tm.Progress > 1 {
				return fmt.Errorf("sceneformat: snapshot object %q tile_movement progress %v out of [0, 1]", osnap.ID, tm.Progress)
			}
		}
		if c := osnap.Car; c != nil {
			if !oc.hasCar {
				return fmt.Errorf("sceneformat: snapshot object %q has car state but object has no car component", osnap.ID)
			}
			if !finite64(c.VelocityX) || !finite64(c.VelocityY) || !finite64(c.Heading) {
				return fmt.Errorf("sceneformat: snapshot object %q car has non-finite value", osnap.ID)
			}
		}
		if dd := osnap.DragDrop; dd != nil {
			if !oc.hasDragDrop {
				return fmt.Errorf("sceneformat: snapshot object %q has drag_drop state but object has no drag_drop component", osnap.ID)
			}
			if !finiteFloat32(dd.GrabOffsetX) || !finiteFloat32(dd.GrabOffsetY) {
				return fmt.Errorf("sceneformat: snapshot object %q drag_drop has non-finite grab offset", osnap.ID)
			}
		}
		if tu := osnap.Turret; tu != nil {
			if !oc.hasTurret {
				return fmt.Errorf("sceneformat: snapshot object %q has turret state but object has no turret component", osnap.ID)
			}
			if !finiteFloat32(tu.TargetX) || !finiteFloat32(tu.TargetY) || !finite64(tu.Cooldown) || tu.Cooldown < 0 {
				return fmt.Errorf("sceneformat: snapshot object %q turret has invalid numeric state", osnap.ID)
			}
		}
		if los := osnap.LineOfSight; los != nil {
			if !oc.hasLineOfSight {
				return fmt.Errorf("sceneformat: snapshot object %q has line_of_sight state but object has no line_of_sight component", osnap.ID)
			}
		}
		if pa := osnap.PathAgent; pa != nil {
			if !oc.hasPathAgent {
				return fmt.Errorf("sceneformat: snapshot object %q has path_agent state but object has no path_agent component", osnap.ID)
			}
			if (pa.Follow != "" || pa.TargetZ != 0 || pa.VelocityZ != 0) && !oc.pathAgent.is3D {
				return fmt.Errorf("sceneformat: snapshot object %q has 3D path_agent state but the scene is 2D", osnap.ID)
			}
			if pa.Waypoint < 0 {
				return fmt.Errorf("sceneformat: snapshot object %q path_agent has negative waypoint %d", osnap.ID, pa.Waypoint)
			}
			for _, v := range []float32{pa.TargetX, pa.TargetY, pa.VelocityX, pa.VelocityY, pa.TargetZ, pa.VelocityZ} {
				if !finiteFloat32(v) {
					return fmt.Errorf("sceneformat: snapshot object %q path_agent has non-finite value", osnap.ID)
				}
			}
			switch pa.State {
			case "", pathfind.NavAgentIdle.String(), pathfind.NavAgentMoving.String(),
				pathfind.NavAgentArrived.String(), pathfind.NavAgentUnreachable.String():
			default:
				return fmt.Errorf("sceneformat: snapshot object %q path_agent has unknown state %q", osnap.ID, pa.State)
			}
		}
	}

	resolvedMapEvents, err := s.validateMapEventSnapshots(snap.MapEvents)
	if err != nil {
		return err
	}

	// Phase 2: commit atomically.
	s.prevPointerPressed = snap.PrevPointerPressed
	s.commitMapEventSnapshots(snap.MapEvents, resolvedMapEvents)
	for i := range snap.Objects {
		osnap := &snap.Objects[i]
		oc := resolved[i]
		bo := oc.bo
		od := bo.Doc

		od.X = osnap.X
		od.Y = osnap.Y
		od.Rotation = osnap.Rotation
		is3DAgent := oc.hasPathAgent && oc.pathAgent.is3D
		if is3DAgent {
			od.PosZ, od.RotX, od.RotY, od.RotZ = osnap.PosZ, osnap.RotX, osnap.RotY, osnap.RotZ
		}
		bo.Sync()
		if s.Physics != nil {
			s.Physics.syncMovedObject2D(bo)
			if is3DAgent {
				s.Physics.syncMovedObject3D(bo)
			}
		}

		if ps := osnap.Platform; ps != nil {
			pr := &oc.platform
			ctl := pr.ensureController(s, bo)
			pr.enabled = ps.Enabled
			pr.wasGrounded = ps.WasGrounded
			pr.simPrevJump = ps.SimPrevJump
			pr.simMask = 0
			pr.lastResult = platformer.StepResult{}
			if pr.cb != nil {
				pr.cb.Grounded = ps.Grounded
				if pr.cb.Body != nil {
					offX, offY := float32(0), float32(0)
					if s.Physics != nil {
						offX, offY = s.Physics.bindingOffset2D(bo.ID)
					}
					wx, wy := objectWorldPos(bo)
					syncShape2DToCenter(pr.cb.Body, wx+offX, wy+offY)
					pr.cb.Body.VX = ps.VX
					pr.cb.Body.VY = ps.VY
					pr.cb.Body.Grounded = ps.BodyGrounded
					pr.cb.Body.OnCeiling = ps.OnCeiling
					pr.cb.Body.OnLeftWall = ps.OnLeftWall
					pr.cb.Body.OnRightWall = ps.OnRightWall
					if s.Physics != nil {
						s.Physics.syncCharacterMoved2D(bo, pr.cb.Body)
					}
				}
			}
			_ = ctl.Restore(ps.Controller)
		}
		if ed := osnap.EightDirection; ed != nil {
			oc.eightDir.enabled = ed.Enabled
			oc.eightDir.state = EightDirectionState{
				VelocityX: ed.VelocityX,
				VelocityY: ed.VelocityY,
			}
			oc.eightDir.last = EightDirectionResult{
				VelocityX:  ed.VelocityX,
				VelocityY:  ed.VelocityY,
				DirectionX: ed.DirectionX,
				DirectionY: ed.DirectionY,
				Moving:     ed.Moving,
				Angle:      ed.Angle,
			}
			oc.eightDir.simMask = 0
		}
		if tm := osnap.TileMovement; tm != nil {
			oc.tileMove.enabled = tm.Enabled
			oc.tileMove.moving = tm.Moving
			oc.tileMove.startX = tm.StartX
			oc.tileMove.startY = tm.StartY
			oc.tileMove.targetX = tm.TargetX
			oc.tileMove.targetY = tm.TargetY
			oc.tileMove.progress = tm.Progress
			oc.tileMove.col = tm.Col
			oc.tileMove.row = tm.Row
			oc.tileMove.facingX = tm.FacingX
			oc.tileMove.facingY = tm.FacingY
			oc.tileMove.stepDirX = tm.StepDirX
			oc.tileMove.stepDirY = tm.StepDirY
			oc.tileMove.simMask = 0
		}
		if c := osnap.Car; c != nil {
			oc.car.enabled = c.Enabled
			oc.car.vx = c.VelocityX
			oc.car.vy = c.VelocityY
			oc.car.heading = c.Heading
			oc.car.simMask = 0
		}
		if dd := osnap.DragDrop; dd != nil {
			oc.dragDrop.enabled = dd.Enabled
			oc.dragDrop.dragging = dd.Dragging
			oc.dragDrop.grabOffsetX = dd.GrabOffsetX
			oc.dragDrop.grabOffsetY = dd.GrabOffsetY
		}
		if tu := osnap.Turret; tu != nil {
			oc.turret.enabled = tu.Enabled
			oc.turret.targetID = tu.TargetID
			oc.turret.targetX = tu.TargetX
			oc.turret.targetY = tu.TargetY
			oc.turret.aimed = tu.Aimed
			oc.turret.cooldown = tu.Cooldown
		}
		if los := osnap.LineOfSight; los != nil {
			oc.lineOfSight.enabled = los.Enabled
			oc.lineOfSight.targetID = los.TargetID
			seen := slices.Clone(los.SeenTargets)
			slices.Sort(seen)
			oc.lineOfSight.seenIDs = slices.Compact(seen)
		}
		if pa := osnap.PathAgent; pa != nil && oc.pathAgent.is3D {
			s.restorePathAgent3D(oc, pa)
		} else if pa != nil {
			pr := &oc.pathAgent
			pr.enabled = pa.Enabled
			if pa.AvoidanceEnabled != nil {
				pr.avoidanceEnabled = *pa.AvoidanceEnabled
			}
			if pa.Stationary != nil {
				pr.stationary = *pa.Stationary
			}
			pr.unreachableEmitted = false
			pr.lastUnreachableTarget = core.Point{}
			pr.lastUnreachableRev = 0
			pr.inLink = false
			pr.pendingLinks = pr.pendingLinks[:0]
			pr.arrivedEmitted = false
			pr.hasSyncedPos = false
			pr.lastSyncedX = 0
			pr.lastSyncedY = 0
			agent := pr.ensureAgent(s, bo)
			if agent != nil {
				pr.hasPending = false
				wx, wy := objectWorldPos(bo)
				agent.SetPosition(core.Point{X: core.Points(wx), Y: core.Points(wy)})
				pr.hasSyncedPos = true
				pr.lastSyncedX = wx
				pr.lastSyncedY = wy
				if pa.HasTarget {
					agent.SetTarget(core.Point{X: core.Points(pa.TargetX), Y: core.Points(pa.TargetY)})
					agent.SetVelocity(core.Point{X: core.Points(pa.VelocityX), Y: core.Points(pa.VelocityY)})
				} else {
					agent.ClearTarget()
				}
			} else if pa.HasTarget {
				pr.hasPending = true
				pr.pendingX = pa.TargetX
				pr.pendingY = pa.TargetY
			} else {
				pr.hasPending = false
			}
			s.syncPathAgentCrowdMembership(bo, pr)
		}
	}
	return nil
}

func (s *BuiltScene) snapshotPathAgent3D(oc *objectControllers) *PathAgentControllerSnapshot {
	pa := &oc.pathAgent
	avoid := pa.avoidanceEnabled
	stat := pa.stationary
	ps := &PathAgentControllerSnapshot{
		Enabled:          pa.enabled,
		State:            pathfind3d.NavAgentIdle.String(),
		AvoidanceEnabled: &avoid,
		Stationary:       &stat,
		Follow:           pa.follow,
		Loop:             pa.loop,
		FollowPending:    pa.follow != "" && pa.followPending,
	}
	if pa.follow != "" {
		ps.Waypoint = pa.waypoint
	}
	if agent := pa.ensureAgent3D(s, oc.bo); agent != nil {
		tgt := agent.Target()
		vel := agent.Vel()
		ps.HasTarget = agent.HasTarget()
		ps.TargetX, ps.TargetY, ps.TargetZ = tgt.X, tgt.Y, tgt.Z
		ps.VelocityX, ps.VelocityY, ps.VelocityZ = vel.X, vel.Y, vel.Z
		ps.State = agent.State().String()
	} else if pa.hasPending {
		ps.HasTarget = true
		ps.TargetX, ps.TargetY, ps.TargetZ = pa.pendingX, pa.pendingY, pa.pendingZ
	}
	return ps
}

func (s *BuiltScene) restorePathAgent3D(oc *objectControllers, ps *PathAgentControllerSnapshot) {
	pa := &oc.pathAgent
	pa.enabled = ps.Enabled
	if ps.AvoidanceEnabled != nil {
		pa.avoidanceEnabled = *ps.AvoidanceEnabled
	}
	if ps.Stationary != nil {
		pa.stationary = *ps.Stationary
	}
	pa.follow = ps.Follow
	pa.loop = ps.Loop
	pa.waypoint = 0
	pa.followPending = false
	if ps.Follow != "" {
		pa.waypoint = ps.Waypoint
		pa.followPending = ps.FollowPending
	}
	pa.hasPending = false
	pa.awaitArrival = false
	agent := pa.ensureAgent3D(s, oc.bo)
	if agent == nil {
		if ps.HasTarget && ps.Follow == "" {
			pa.hasPending = true
			pa.pendingX, pa.pendingY, pa.pendingZ = ps.TargetX, ps.TargetY, ps.TargetZ
		}
		if ps.HasTarget && ps.Follow != "" {
			// Without a mesh the agent cannot hold the target yet; resend it toward the waypoint once one is set.
			pa.followPending = true
		}
		return
	}
	agent.SetPosition(builtObjectWorldTransform3D(oc.bo).Pos)
	if ps.HasTarget {
		agent.SetTarget(math3d.Vec3{X: ps.TargetX, Y: ps.TargetY, Z: ps.TargetZ})
		agent.SetVelocity(math3d.Vec3{X: ps.VelocityX, Y: ps.VelocityY, Z: ps.VelocityZ})
		// A snapshot is taken between steps, so a target the agent had arrived at was already reported.
		pa.awaitArrival = ps.State != pathfind3d.NavAgentArrived.String()
	} else {
		agent.ClearTarget()
	}
}
