package sceneformat

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape"
	"github.com/nsgo-dev/nsgo/core"
)

// ControllerComponentVersion is the schema version of the eight built-in input-driven controller components.
const ControllerComponentVersion = 1

// Built-in 2D input-driven controller component type names in scene YAML files.
const (
	// PlatformComponentName drives a physics.CharacterBody with platformer.Controller.
	PlatformComponentName = "platform"
	// EightDirectionComponentName drives deterministic 4- or 8-direction top-down movement.
	EightDirectionComponentName = "eight_direction"
	// TileMovementComponentName steps an object whole grid cells at a time, blocked by solid tiles.
	TileMovementComponentName = "tile_movement"
	// CarComponentName drives arcade 2D vehicle steering, acceleration and drift.
	CarComponentName = "car"
	// DragDropComponentName allows dragging an object with a pointer along x, y, or both axes.
	DragDropComponentName = "drag_drop"
	// TurretComponentName tracks and fires at objects in scene groups within range.
	TurretComponentName = "turret"
	// LineOfSightComponentName checks range, sight cone and physics line of sight to objects.
	LineOfSightComponentName = "line_of_sight"
	// PathAgentComponentName drives an object along BuiltScene.NavMesh2D via pathfind.NavAgent, or in a 3D scene along BuiltScene.NavMesh3D via pathfind3d.NavAgent.
	PathAgentComponentName = "path_agent"
)

var dragDropAxesEnum = []string{"x", "y", "both"}

// ActionInput supplies named input actions and axes read by built-in controller components during BuiltScene.Step.
// *input.Actions, *replay.Player, *replay.Recorder, and any replay.ActionSource satisfy ActionInput.
type ActionInput interface {
	Pressed(name string) bool
	JustPressed(name string) bool
	JustReleased(name string) bool
	Axis(name string) float64
}

// VectorInput may optionally be implemented by ActionInput (as *input.Actions does) to supply named 2D vectors.
type VectorInput interface {
	Vector(name string) math2d.Vec2
}

// PointerInput describes the world-space pointer state read by drag_drop components during BuiltScene.Step.
type PointerInput struct {
	X, Y         float32
	Pressed      bool
	JustPressed  bool
	JustReleased bool
}

// PlatformerConfigResolver may optionally be implemented by an AssetResolver to load .platformer.yaml files named by platform.config.
// When not implemented, Build reads the file through FileResolver (such as FSAssets) and decodes it with platformer.ParseConfig.
type PlatformerConfigResolver interface {
	PlatformerConfig(path string) (platformer.Config, error)
}

// IsInputBehaviorComponent reports whether name is one of the eight built-in input-driven controller components.
func IsInputBehaviorComponent(name string) bool {
	switch name {
	case PlatformComponentName, EightDirectionComponentName, TileMovementComponentName,
		CarComponentName, DragDropComponentName, TurretComponentName,
		LineOfSightComponentName, PathAgentComponentName:
		return true
	default:
		return false
	}
}

// Event payloads emitted by built-in controller components during BuiltScene.Step.

// PlatformJumpedEvent is emitted with "platform.jumped" when a platform object starts a ground or wall jump.
type PlatformJumpedEvent struct {
	ObjectID string
	Kind     platformer.JumpKind
	X, Y     float32
	VX, VY   float32
}

// PlatformLandedEvent is emitted with "platform.landed" when a platform object transitions from airborne to grounded.
type PlatformLandedEvent struct {
	ObjectID string
	X, Y     float32
}

// TileMovementArrivedEvent is emitted with "tile_movement.arrived" when a tile_movement object finishes stepping into a cell.
type TileMovementArrivedEvent struct {
	ObjectID string
	Col, Row int
	X, Y     float32
}

// DragDropEvent is emitted with "drag_drop.picked" and "drag_drop.dropped".
type DragDropEvent struct {
	ObjectID string
	X, Y     float32
}

// TurretShootEvent is emitted with "turret.shoot" when a turret fires at its acquired target.
type TurretShootEvent struct {
	ObjectID string
	TargetID string
	X, Y     float32
	TargetX  float32
	TargetY  float32
	Angle    float64
}

// LineOfSightEvent is emitted with "line_of_sight.seen" and "line_of_sight.lost".
type LineOfSightEvent struct {
	ObjectID string
	TargetID string
	X, Y     float32
	TargetX  float32
	TargetY  float32
	Distance float32
}

// PathAgentArrivedEvent is emitted with "path_agent.arrived" when a path_agent reaches its moveTo target. Z and TargetZ are 0 in a 2D scene.
type PathAgentArrivedEvent struct {
	ObjectID string
	X, Y     float32
	TargetX  float32
	TargetY  float32
	Z        float32
	TargetZ  float32
}

// PathAgentWaypointEvent is emitted with "path_agent.waypoint" when a 3D path_agent following a path3d reaches one of its points.
type PathAgentWaypointEvent struct {
	ObjectID string
	// Path is the ID of the object whose path3d the agent follows.
	Path string
	// Index is the reached point's index in the path3d's points.
	Index   int
	X, Y, Z float32
}

// PathAgentFinishedEvent is emitted with "path_agent.finished" when a 3D path_agent that follows a path3d without loop reaches the route's last point.
type PathAgentFinishedEvent struct {
	ObjectID string
	// Path is the ID of the object whose path3d the agent followed.
	Path    string
	X, Y, Z float32
}

// Typed runtime state views returned by BuiltScene accessors.

// PlatformRuntimeState is the readable runtime state of an object's "platform" controller.
type PlatformRuntimeState struct {
	Enabled     bool
	IsOnFloor   bool
	Grounded    bool
	IsMoving    bool
	VX, VY      float32
	WallSide    int
	WallSliding bool
	InputLocked bool
	LastJump    platformer.JumpKind
	JumpCut     bool
}

// EightDirectionRuntimeState is the readable runtime state of an object's "eight_direction" controller.
type EightDirectionRuntimeState struct {
	Enabled    bool
	IsMoving   bool
	VelocityX  float32
	VelocityY  float32
	DirectionX float32
	DirectionY float32
	Angle      float32
}

// TileMovementRuntimeState is the readable runtime state of an object's "tile_movement" controller.
type TileMovementRuntimeState struct {
	Enabled  bool
	IsMoving bool
	Col, Row int
	FacingX  int
	FacingY  int
	TargetX  float32
	TargetY  float32
	Progress float64
}

// CarRuntimeState is the readable runtime state of an object's "car" controller.
type CarRuntimeState struct {
	Enabled   bool
	IsMoving  bool
	VelocityX float32
	VelocityY float32
	Speed     float32
	Heading   float64
}

// DragDropRuntimeState is the readable runtime state of an object's "drag_drop" controller.
type DragDropRuntimeState struct {
	Enabled     bool
	Dragging    bool
	GrabOffsetX float32
	GrabOffsetY float32
}

// TurretRuntimeState is the readable runtime state of an object's "turret" controller.
type TurretRuntimeState struct {
	Enabled   bool
	HasTarget bool
	TargetID  string
	TargetX   float32
	TargetY   float32
	Aimed     bool
	Cooldown  float64
	Angle     float64
}

// LineOfSightRuntimeState is the readable runtime state of an object's "line_of_sight" controller.
type LineOfSightRuntimeState struct {
	Enabled     bool
	HasTarget   bool
	TargetID    string
	SeenTargets []string
}

// PathAgentRuntimeState is the readable runtime state of an object's "path_agent" controller. In a 3D scene State holds the pathfind3d.NavAgentState of the same value, and the Z fields are set; they are 0 in a 2D scene.
type PathAgentRuntimeState struct {
	Enabled          bool
	State            pathfind.NavAgentState
	IsMoving         bool
	HasTarget        bool
	TargetX          float32
	TargetY          float32
	VelocityX        float32
	VelocityY        float32
	AvoidanceEnabled bool
	Stationary       bool
	TargetZ          float32
	VelocityZ        float32
	// Follow is the ID of the object whose path3d the agent follows, or empty.
	Follow string
	// Waypoint is the index in the path3d's points of the point the agent walks toward while it follows one.
	Waypoint int
	// Loop reports whether the follow route repeats.
	Loop bool
}

func controllerVersionField() Field {
	return Field{
		Name:    "version",
		Kind:    FieldInt,
		Default: ControllerComponentVersion,
		Min:     Float64(ControllerComponentVersion),
		Max:     Float64(ControllerComponentVersion),
		Step:    1,
		Doc:     "Component schema version (1).",
	}
}

func controllerEnabledField() Field {
	return Field{
		Name:    "enabled",
		Kind:    FieldBool,
		Default: true,
		Doc:     "When false, BuiltScene.Step pauses this controller.",
	}
}

func controllerSetEnabledHandler(compName string) Handler {
	return Handler{
		Name: "setEnabled",
		Doc:  "Enables or disables this controller component.",
		Params: []Field{
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "True to enable, false to pause."},
		},
		Func: handleControllerSetEnabled(compName),
	}
}

func controllerSimulateControlHandler(compName, doc string) Handler {
	return Handler{
		Name: "simulateControl",
		Doc:  doc,
		Params: []Field{
			{Name: "action", Kind: FieldString, Default: "", Doc: "Control name to simulate for the next step."},
		},
		Func: handleControllerSimulateControl(compName),
	}
}

// PlatformComponent returns the ComponentType schema for the built-in "platform" controller component.
func PlatformComponent() ComponentType {
	return ComponentType{
		Name: PlatformComponentName,
		Doc:  "Side-view 2D platformer character controller wrapping platformer.Controller and physics.CharacterBody.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "config", Kind: FieldString, Default: "", Editor: "asset:.platformer.yaml", Doc: "Optional project-relative path to a .platformer.yaml config (empty uses platformer.DefaultConfig)."},
			{Name: "left", Kind: FieldString, Default: "move_left", Doc: "Input action name for moving left (empty disables player polling for left)."},
			{Name: "right", Kind: FieldString, Default: "move_right", Doc: "Input action name for moving right (empty disables player polling for right)."},
			{Name: "jump", Kind: FieldString, Default: "jump", Doc: "Input action name for jumping (empty disables player polling for jump)."},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "jumped", Doc: "Emitted when the character starts a ground or wall jump."},
			{Name: "landed", Doc: "Emitted when the character lands on the floor after being airborne."},
		},
		Handlers: []Handler{
			controllerSimulateControlHandler(PlatformComponentName, `Simulates one of "left", "right", or "jump" for the next step.`),
			controllerSetEnabledHandler(PlatformComponentName),
		},
	}
}

// EightDirectionComponent returns the ComponentType schema for the built-in "eight_direction" controller component.
func EightDirectionComponent() ComponentType {
	return ComponentType{
		Name: EightDirectionComponentName,
		Doc:  "Top-down 4- or 8-direction movement with acceleration, deceleration and optional facing rotation.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "maxSpeed", Kind: FieldFloat, Default: 120.0, Min: Float64(0), Step: 10, Doc: "Maximum movement speed in points per second (>= 0)."},
			{Name: "acceleration", Kind: FieldFloat, Default: 800.0, Min: Float64(0), Step: 20, Doc: "Acceleration along travel direction in points/s^2 (>= 0)."},
			{Name: "deceleration", Kind: FieldFloat, Default: 1000.0, Min: Float64(0), Step: 20, Doc: "Deceleration toward rest when input is released in points/s^2 (>= 0)."},
			{Name: "directions", Kind: FieldInt, Default: 8, Min: Float64(4), Max: Float64(8), Step: 4, Doc: "Quantized movement directions: 4 or 8."},
			{Name: "setAngle", Kind: FieldBool, Default: false, Doc: "When true, rotates the object to face its movement velocity."},
			{Name: "axis", Kind: FieldString, Default: "move", Doc: "Named 2D vector, axis prefix (<axis>_x/<axis>_y), or action prefix (<axis>_left/right/up/down)."},
			controllerEnabledField(),
		},
		Handlers: []Handler{
			controllerSimulateControlHandler(EightDirectionComponentName, `Simulates one of "left", "right", "up", or "down" for the next step.`),
			controllerSetEnabledHandler(EightDirectionComponentName),
		},
	}
}

// TileMovementComponent returns the ComponentType schema for the built-in "tile_movement" controller component.
func TileMovementComponent() ComponentType {
	return ComponentType{
		Name: TileMovementComponentName,
		Doc:  "Grid-stepped cardinal movement across whole cells, blocked by solid tilemap tiles.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "tileSize", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Cell size in points (> 0)."},
			{Name: "speed", Kind: FieldFloat, Default: 8.0, Min: Float64(0), Step: 0.5, Doc: "Step speed in tiles per second (>= 0)."},
			{Name: "axis", Kind: FieldString, Default: "move", Doc: "Named 2D vector, axis prefix (<axis>_x/<axis>_y), or action prefix (<axis>_left/right/up/down)."},
			{Name: "tilemapLayer", Kind: FieldString, Default: "", Doc: "Optional scene layer or tile layer name checked for solid tiles (empty checks all tilemap layers)."},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "arrived", Doc: "Emitted when the object completes a step into a cell."},
		},
		Handlers: []Handler{
			controllerSimulateControlHandler(TileMovementComponentName, `Simulates one of "left", "right", "up", or "down" for the next step.`),
			controllerSetEnabledHandler(TileMovementComponentName),
		},
	}
}

// CarComponent returns the ComponentType schema for the built-in "car" controller component.
func CarComponent() ComponentType {
	return ComponentType{
		Name: CarComponentName,
		Doc:  "Top-down arcade vehicle controller with acceleration, steering and lateral drift.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "maxSpeed", Kind: FieldFloat, Default: 200.0, Min: Float64(0), Step: 10, Doc: "Maximum forward speed in points per second (>= 0)."},
			{Name: "acceleration", Kind: FieldFloat, Default: 300.0, Min: Float64(0), Step: 10, Doc: "Throttle and braking acceleration in points/s^2 (>= 0)."},
			{Name: "steerSpeed", Kind: FieldFloat, Default: 180.0, Min: Float64(0), Step: 5, Doc: "Maximum turn rate in degrees per second (>= 0)."},
			{Name: "drift", Kind: FieldFloat, Default: 0.2, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Lateral slip retention in [0, 1] (0 = instant grip, 1 = full drift)."},
			{Name: "axis", Kind: FieldString, Default: "move", Doc: "Named 2D vector or prefix (X steers left/right, -Y accelerates, +Y brakes/reverses)."},
			controllerEnabledField(),
		},
		Handlers: []Handler{
			controllerSimulateControlHandler(CarComponentName, `Simulates one of "accelerate"/"up", "brake"/"reverse"/"down", "steer_left"/"left", or "steer_right"/"right".`),
			controllerSetEnabledHandler(CarComponentName),
		},
	}
}

// DragDropComponent returns the ComponentType schema for the built-in "drag_drop" controller component.
func DragDropComponent() ComponentType {
	return ComponentType{
		Name: DragDropComponentName,
		Doc:  "Pointer-driven drag and drop constrained to x, y, or both axes.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "axes", Kind: FieldString, Default: "both", Enum: dragDropAxesEnum, Doc: `Allowed drag axes: "both", "x", or "y".`},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "picked", Doc: "Emitted when a pointer grab starts dragging this object."},
			{Name: "dropped", Doc: "Emitted when the pointer releases this object or drop is called."},
		},
		Handlers: []Handler{
			{Name: "drop", Doc: "Ends an active drag immediately and emits drag_drop.dropped.", Func: handleDragDropDrop},
			controllerSetEnabledHandler(DragDropComponentName),
		},
	}
}

// TurretComponent returns the ComponentType schema for the built-in "turret" controller component.
func TurretComponent() ComponentType {
	return ComponentType{
		Name: TurretComponentName,
		Doc:  "Acquires objects in scene groups within range, rotates to aim, and emits turret.shoot at fireRate.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "range", Kind: FieldFloat, Default: 160.0, Min: Float64(0), Step: 10, Doc: "Target acquisition and firing range in points (>= 0)."},
			{Name: "rotateSpeed", Kind: FieldFloat, Default: 180.0, Min: Float64(0), Step: 5, Doc: "Rotation speed toward target in degrees per second (>= 0)."},
			{Name: "fireRate", Kind: FieldFloat, Default: 2.0, Min: Float64(0), Step: 0.5, Doc: "Maximum shots per second while aimed at a target (>= 0)."},
			{Name: "targets", Kind: FieldStringList, Doc: "Scene group names whose live member objects this turret targets."},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "shoot", Doc: "Emitted whenever the turret fires at its aimed target."},
		},
		Handlers: []Handler{
			{Name: "clearTarget", Doc: "Clears the currently acquired target.", Func: handleTurretClearTarget},
			controllerSetEnabledHandler(TurretComponentName),
		},
	}
}

// LineOfSightComponent returns the ComponentType schema for the built-in "line_of_sight" controller component.
func LineOfSightComponent() ComponentType {
	return ComponentType{
		Name: LineOfSightComponentName,
		Doc:  "Checks range, sight cone and ai.PhysicsLineOfSight occlusion to scene objects.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "range", Kind: FieldFloat, Default: 200.0, Min: Float64(0), Step: 10, Doc: "Maximum sight distance in points (>= 0)."},
			{Name: "coneOfView", Kind: FieldFloat, Default: 90.0, Min: Float64(0), Max: Float64(360), Step: 5, Doc: "Full field-of-view cone in degrees (0..360) centered on object rotation."},
			{Name: "obstacles", Kind: FieldString, Default: "solids", Doc: `What blocks sight: "solids" (bodies + tiles), "bodies", "tiles", "none", or a named physics layer.`},
			{Name: "targets", Kind: FieldStringList, Doc: "Optional scene group names to watch (empty watches all other live scene objects)."},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "seen", Doc: "Emitted when a target enters line of sight."},
			{Name: "lost", Doc: "Emitted when a previously seen target leaves line of sight."},
		},
		Handlers: []Handler{
			controllerSetEnabledHandler(LineOfSightComponentName),
		},
	}
}

// PathAgentComponent returns the ComponentType schema for the built-in "path_agent" controller component.
func PathAgentComponent() ComponentType {
	return ComponentType{
		Name: PathAgentComponentName,
		Doc:  "Navigates BuiltScene.NavMesh2D or BuiltScene.TiledNavMesh2D via BuiltScene's ai.NavCrowd with ORCA local avoidance, navigation filters/costs, and arrival/link/unreachable events; in a 3D scene it walks BuiltScene.NavMesh3D via pathfind3d.NavAgent and can patrol a path3d.",
		Fields: []Field{
			controllerVersionField(),
			{Name: "maxSpeed", Kind: FieldFloat, Default: 80.0, Min: Float64(0), Step: 10, Doc: "Maximum navigation speed in world units per second (>= 0; 0 defaults to 100 in 2D and 5 in 3D)."},
			{Name: "maxAcceleration", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 20, Doc: "Maximum velocity acceleration in world units/s^2 (>= 0; 0 defaults to 4 * maxSpeed)."},
			{Name: "radius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Agent body radius in world units (>= 0; 0 defaults to 0.5 in 2D and 0.4 in 3D)."},
			{Name: "stoppingDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Distance from target at which the agent counts as arrived (>= 0; 0 defaults to max(radius, 0.25))."},
			{Name: "arrivalRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Distance from target inside which the agent decelerates smoothly (>= 0; 0 derives from stoppingDistance and braking distance)."},
			{Name: "rotateObject", Kind: FieldBool, Default: true, Doc: "When true, rotates the object to face its movement velocity (in 3D, turns it about +Y so its -Z forward faces the horizontal velocity)."},
			{Name: "avoidanceEnabled", Kind: FieldBool, Default: false, Doc: "When true, participates in BuiltScene's ai.NavCrowd ORCA local avoidance and surface overlap separation (2D only)."},
			{Name: "avoidanceLayer", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "Avoidance layer bitmask occupied by this agent (uint32; 0 defaults to ai.ORCALayerDefault; 2D only)."},
			{Name: "avoidanceMask", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "Avoidance layer bitmask avoided by this agent (uint32; 0 defaults to ai.ORCAMaskAll; 2D only)."},
			{Name: "avoidancePriority", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Reciprocal ORCA avoidance priority (>= 0; higher yields less, equal priorities split 50/50; 2D only)."},
			{Name: "stationary", Kind: FieldBool, Default: false, Doc: "When true, holds position with zero velocity so avoiding neighbors steer around this agent (2D only)."},
			{Name: "includeFlags", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "Optional required traversal flag bitmask (pathfind.NavFlags; 0 defaults to NavFlagAll)."},
			{Name: "excludeFlags", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "Optional forbidden traversal flag bitmask (pathfind.NavFlags; NavFlagDisabled is always excluded)."},
			{Name: "areaCosts", Kind: FieldMap, Doc: "Optional mapping of navigation area ID (0..255) or name (default, road, grass, mud, water, door, hazard, jump, climb, teleport) to non-negative traversal cost multiplier (0 forbids that area)."},
			{Name: "areaEnterCosts", Kind: FieldMap, Doc: "Optional mapping of navigation area ID (0..255) or name to non-negative flat additive entry penalty added on transitions into that area."},
			{Name: "follow", Kind: FieldObject, Default: "", Doc: "Optional object whose path3d the agent patrols in a 3D scene, walking to each path point in order on BuiltScene.NavMesh3D and back to the first point when the path is closed."},
			{Name: "loop", Kind: FieldBool, Default: false, Doc: "When true, repeats the follow route forever instead of stopping after its last point."},
			controllerEnabledField(),
		},
		Events: []Event{
			{Name: "arrived", Doc: "Emitted when the agent reaches its moveTo target."},
			{Name: "unreachable", Doc: "Emitted when no valid navigation path exists to the requested moveTo target."},
			{Name: "link_entered", Doc: "Emitted when the agent enters a nav_link or flagged navigation portal (payload carries linkID, area, flags, userData, start, end)."},
			{Name: "waypoint", Doc: "Emitted when a following agent reaches a point of its path3d."},
			{Name: "finished", Doc: "Emitted when a following agent without loop reaches the last point of its route."},
		},
		Handlers: []Handler{
			{
				Name: "moveTo",
				Doc:  "Commands the navigation agent to walk to (x, y) on BuiltScene.NavMesh2D or BuiltScene.TiledNavMesh2D, or in a 3D scene to (x, y, z) on BuiltScene.NavMesh3D, and stops following a path.",
				Params: []Field{
					{Name: "x", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Destination X coordinate."},
					{Name: "y", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Destination Y coordinate."},
					{Name: "z", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Destination Z coordinate in a 3D scene."},
				},
				Func: handlePathAgentMoveTo,
			},
			{
				Name: "follow",
				Doc:  "Starts patrolling the path3d of an object in a 3D scene from its first point.",
				Params: []Field{
					{Name: "path", Kind: FieldString, Default: "", Doc: "ID of the object whose path3d to follow."},
					{Name: "loop", Kind: FieldBool, Default: false, Doc: "When true, repeats the route forever."},
				},
				Func: handlePathAgentFollow,
			},
			{Name: "stop", Doc: "Stops navigation, clears the active target and stops following a path.", Func: handlePathAgentStop},
			{
				Name: "setAvoidance",
				Doc:  "Enables or disables ORCA local avoidance for this navigation agent.",
				Params: []Field{
					{Name: "enabled", Kind: FieldBool, Default: true, Doc: "True to enable local avoidance, false to disable."},
				},
				Func: handlePathAgentSetAvoidance,
			},
			{
				Name: "setStationary",
				Doc:  "Marks this navigation agent as stationary (holding position) or mobile.",
				Params: []Field{
					{Name: "stationary", Kind: FieldBool, Default: true, Doc: "True to hold position as a stationary obstacle, false to move normally."},
				},
				Func: handlePathAgentSetStationary,
			},
			controllerSetEnabledHandler(PathAgentComponentName),
		},
	}
}

// InputBehaviorComponents returns all eight built-in input-driven controller ComponentTypes in canonical order.
func InputBehaviorComponents() []ComponentType {
	return []ComponentType{
		PlatformComponent(),
		EightDirectionComponent(),
		TileMovementComponent(),
		CarComponent(),
		DragDropComponent(),
		TurretComponent(),
		LineOfSightComponent(),
		PathAgentComponent(),
	}
}

// InputBehaviorComponentRegistry returns a new ComponentRegistry pre-populated with all eight built-in controller components.
func InputBehaviorComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterInputBehaviorComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinControllerOnce sync.Once
	builtinControllerReg  *ComponentRegistry
)

func getBuiltinControllerReg() *ComponentRegistry {
	builtinControllerOnce.Do(func() {
		builtinControllerReg = InputBehaviorComponentRegistry()
	})
	return builtinControllerReg
}

// Simulated control bitmasks (zero allocation per step).
const (
	simLeft uint8 = 1 << iota
	simRight
	simUp
	simDown
	simJump
)

type platformRuntime struct {
	enabled     bool
	configPath  string
	cfg         platformer.Config
	leftAction  string
	rightAction string
	jumpAction  string

	cb          *physics.CharacterBody
	ctl         *platformer.Controller
	wasGrounded bool
	lastResult  platformer.StepResult
	simMask     uint8
	simPrevJump bool
}

type eightDirRuntime struct {
	enabled  bool
	cfg      EightDirectionConfig
	setAngle bool
	axis     string
	state    EightDirectionState
	last     EightDirectionResult
	simMask  uint8
}

type tileMoveRuntime struct {
	enabled      bool
	tileSize     float64
	speed        float64
	axis         string
	tilemapLayer string

	moving   bool
	startX   float64
	startY   float64
	targetX  float64
	targetY  float64
	progress float64
	col, row int
	facingX  int
	facingY  int
	stepDirX int
	stepDirY int
	simMask  uint8
	blocked  bool
}

type carRuntime struct {
	enabled      bool
	maxSpeed     float64
	acceleration float64
	steerSpeed   float64
	drift        float64
	axis         string

	vx, vy  float64
	heading float64
	simMask uint8
}

type dragDropRuntime struct {
	enabled     bool
	axes        string
	dragging    bool
	grabOffsetX float32
	grabOffsetY float32
}

type turretRuntime struct {
	enabled     bool
	rangeDist   float64
	rotateSpeed float64
	fireRate    float64
	targets     []string

	targetID string
	targetX  float32
	targetY  float32
	aimed    bool
	cooldown float64
}

type lineOfSightRuntime struct {
	enabled    bool
	rangeDist  float64
	coneOfView float64
	obstacles  string
	targets    []string

	targetID string
	seenIDs  []string
}

type pathAgentRuntime struct {
	enabled           bool
	maxSpeed          float32
	maxAcceleration   float32
	radius            float32
	stoppingDistance  float32
	arrivalRadius     float32
	rotateObject      bool
	avoidanceEnabled  bool
	avoidanceLayer    uint32
	avoidanceMask     uint32
	avoidancePriority float32
	stationary        bool
	filter            *pathfind.NavFilter

	mesh       *pathfind.NavMesh
	tiledMesh  *pathfind.TiledNavMesh
	agent      *pathfind.NavAgent
	inCrowd    bool
	hasPending bool
	pendingX   float32
	pendingY   float32

	hasSyncedPos          bool
	lastSyncedX           float32
	lastSyncedY           float32
	inLink                bool
	pendingLinks          []pathfind.NavLinkEvent
	arrivedEmitted        bool
	unreachableEmitted    bool
	lastUnreachableTarget core.Point
	lastUnreachableRev    uint64
	pendingZ              float32

	// is3D selects BuiltScene.NavMesh3D and pathfind3d.NavAgent; it is fixed when the controller is built.
	is3D   bool
	mesh3D *pathfind3d.NavMesh
	// sceneFilter3D is the BuiltScene.NavFilter3D that agent3D's filter was layered over.
	sceneFilter3D *pathfind3d.NavFilter
	agent3D       *pathfind3d.NavAgent

	// awaitArrival is set while agent3D walks toward a target whose arrival has not been handled yet, so a target the agent already stands on still counts as reached.
	awaitArrival bool

	// lastSynced3D is the object's 3D world position after the last step that moved it (valid when hasSynced3D), so a step can tell that game code moved the object since and move agent3D there.
	lastSynced3D math3d.Vec3
	hasSynced3D  bool

	// follow is the ID of the path3d object the agent patrols, or empty; waypoint indexes its route (see pathRouteLen), and followPending asks the next step to send the agent toward it.
	follow        string
	loop          bool
	waypoint      int
	followPending bool
}

// objectControllers holds all built-in input-driven controller states attached to one BuiltObject.
type objectControllers struct {
	bo *BuiltObject

	hasPlatform bool
	platform    platformRuntime

	hasEightDir bool
	eightDir    eightDirRuntime

	hasTileMove bool
	tileMove    tileMoveRuntime

	hasCar bool
	car    carRuntime

	hasDragDrop bool
	dragDrop    dragDropRuntime

	hasTurret bool
	turret    turretRuntime

	hasLineOfSight bool
	lineOfSight    lineOfSightRuntime

	hasPathAgent bool
	pathAgent    pathAgentRuntime
}

func decodeControllerComponent(objectID, compName string, raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &ComponentError{
			Object:    objectID,
			Component: compName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinControllerReg().Resolve(compName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objectID
		}
		return nil, err
	}
	return resolved, nil
}

func loadPlatformerConfig(objectID, cfgPath string, resolver AssetResolver) (platformer.Config, error) {
	if cfgPath == "" {
		return platformer.DefaultConfig(), nil
	}
	if !validFilePath(cfgPath) {
		return platformer.Config{}, &ComponentError{
			Object:    objectID,
			Component: PlatformComponentName,
			Field:     "config",
			Msg:       fmt.Sprintf("config %q must be a slash-separated path relative to the project root", cfgPath),
		}
	}
	if pr, ok := resolver.(PlatformerConfigResolver); ok {
		cfg, err := pr.PlatformerConfig(cfgPath)
		if err != nil {
			return platformer.Config{}, fmt.Errorf("sceneformat: object %q component %q config %q: %w", objectID, PlatformComponentName, cfgPath, err)
		}
		if err := cfg.Validate(); err != nil {
			return platformer.Config{}, fmt.Errorf("sceneformat: object %q component %q config %q: %w", objectID, PlatformComponentName, cfgPath, loaderr.WithFile(err, cfgPath))
		}
		return cfg, nil
	}
	fr, ok := resolver.(FileResolver)
	if !ok {
		return platformer.Config{}, fmt.Errorf("sceneformat: object %q component %q config %q requires a PlatformerConfigResolver or FileResolver (such as FSAssets)", objectID, PlatformComponentName, cfgPath)
	}
	data, err := fr.ReadFile(cfgPath)
	if err != nil {
		return platformer.Config{}, fmt.Errorf("sceneformat: object %q component %q: read %q: %w", objectID, PlatformComponentName, cfgPath, err)
	}
	cfg, err := platformer.ParseConfig(data)
	if err != nil {
		return platformer.Config{}, fmt.Errorf("sceneformat: object %q component %q: %w", objectID, PlatformComponentName, loaderr.WithFile(err, cfgPath))
	}
	return cfg, nil
}

func extractControllers(built *BuiltScene, resolver AssetResolver) ([]*objectControllers, map[string]*objectControllers, error) {
	var list []*objectControllers
	var byID map[string]*objectControllers

	for li := range built.Doc.Layers {
		var walkErr error
		WalkObjects(built.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			if len(o.Components) == 0 {
				return true
			}
			bo := built.Objects[o.ID]
			if bo == nil {
				return true
			}
			oc, err := extractObjectControllers(built, bo, resolver)
			if err != nil {
				walkErr = err
				return false
			}
			if oc != nil && oc.hasPathAgent && oc.pathAgent.follow != "" {
				if _, _, ok := built.pathPoints3D(oc.pathAgent.follow); !ok {
					walkErr = &ComponentError{
						Object:    o.ID,
						Component: PathAgentComponentName,
						Field:     "follow",
						Msg:       fmt.Sprintf("object %q has no path3d", oc.pathAgent.follow),
					}
					return false
				}
			}
			if oc != nil {
				list = append(list, oc)
				if byID == nil {
					byID = make(map[string]*objectControllers)
				}
				byID[o.ID] = oc
			}
			return true
		})
		if walkErr != nil {
			return nil, nil, walkErr
		}
	}
	return list, byID, nil
}

func extractObjectControllers(built *BuiltScene, bo *BuiltObject, resolver AssetResolver) (*objectControllers, error) {
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return nil, nil
	}
	o := bo.Doc
	var oc *objectControllers
	ensure := func() *objectControllers {
		if oc == nil {
			oc = &objectControllers{bo: bo}
		}
		return oc
	}

	if raw, has := o.Components[PlatformComponentName]; has {
		res, err := decodeControllerComponent(o.ID, PlatformComponentName, raw)
		if err != nil {
			return nil, err
		}
		cfgPath := res["config"].(string)
		cfg, err := loadPlatformerConfig(o.ID, cfgPath, resolver)
		if err != nil {
			return nil, err
		}
		c := ensure()
		c.hasPlatform = true
		c.platform = platformRuntime{
			enabled:     res["enabled"].(bool),
			configPath:  cfgPath,
			cfg:         cfg,
			leftAction:  res["left"].(string),
			rightAction: res["right"].(string),
			jumpAction:  res["jump"].(string),
		}
	}

	if raw, has := o.Components[EightDirectionComponentName]; has {
		res, err := decodeControllerComponent(o.ID, EightDirectionComponentName, raw)
		if err != nil {
			return nil, err
		}
		dirs := res["directions"].(int)
		if dirs != 4 && dirs != 8 {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: EightDirectionComponentName,
				Field:     "directions",
				Msg:       fmt.Sprintf("must be 4 or 8, got %d", dirs),
			}
		}
		cfg := EightDirectionConfig{
			MaxSpeed:     float32(res["maxSpeed"].(float64)),
			Acceleration: float32(res["acceleration"].(float64)),
			Deceleration: float32(res["deceleration"].(float64)),
			Directions:   dirs,
		}
		if err := cfg.Validate(); err != nil {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: EightDirectionComponentName,
				Msg:       err.Error(),
			}
		}
		c := ensure()
		c.hasEightDir = true
		c.eightDir = eightDirRuntime{
			enabled:  res["enabled"].(bool),
			cfg:      cfg,
			setAngle: res["setAngle"].(bool),
			axis:     res["axis"].(string),
		}
	}

	if raw, has := o.Components[TileMovementComponentName]; has {
		res, err := decodeControllerComponent(o.ID, TileMovementComponentName, raw)
		if err != nil {
			return nil, err
		}
		tileSize := res["tileSize"].(float64)
		if tileSize <= 0 {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: TileMovementComponentName,
				Field:     "tileSize",
				Msg:       "must be positive (> 0)",
			}
		}
		wx, wy := objectWorldPos(bo)
		c := ensure()
		c.hasTileMove = true
		c.tileMove = tileMoveRuntime{
			enabled:      res["enabled"].(bool),
			tileSize:     tileSize,
			speed:        res["speed"].(float64),
			axis:         res["axis"].(string),
			tilemapLayer: res["tilemapLayer"].(string),
			col:          int(math.Floor((float64(wx) + 1e-4) / tileSize)),
			row:          int(math.Floor((float64(wy) + 1e-4) / tileSize)),
		}
	}

	if raw, has := o.Components[CarComponentName]; has {
		res, err := decodeControllerComponent(o.ID, CarComponentName, raw)
		if err != nil {
			return nil, err
		}
		_, _, wrot := objectWorldPose(bo)
		c := ensure()
		c.hasCar = true
		c.car = carRuntime{
			enabled:      res["enabled"].(bool),
			maxSpeed:     res["maxSpeed"].(float64),
			acceleration: res["acceleration"].(float64),
			steerSpeed:   res["steerSpeed"].(float64),
			drift:        res["drift"].(float64),
			axis:         res["axis"].(string),
			heading:      float64(wrot),
		}
	}

	if raw, has := o.Components[DragDropComponentName]; has {
		res, err := decodeControllerComponent(o.ID, DragDropComponentName, raw)
		if err != nil {
			return nil, err
		}
		c := ensure()
		c.hasDragDrop = true
		c.dragDrop = dragDropRuntime{
			enabled: res["enabled"].(bool),
			axes:    res["axes"].(string),
		}
	}

	if raw, has := o.Components[TurretComponentName]; has {
		res, err := decodeControllerComponent(o.ID, TurretComponentName, raw)
		if err != nil {
			return nil, err
		}
		targets, _ := res["targets"].([]string)
		for _, g := range targets {
			if !ValidGroupName(g) {
				return nil, &ComponentError{
					Object:    o.ID,
					Component: TurretComponentName,
					Field:     "targets",
					Msg:       fmt.Sprintf("invalid scene group name %q", g),
				}
			}
		}
		c := ensure()
		c.hasTurret = true
		c.turret = turretRuntime{
			enabled:     res["enabled"].(bool),
			rangeDist:   res["range"].(float64),
			rotateSpeed: res["rotateSpeed"].(float64),
			fireRate:    res["fireRate"].(float64),
			targets:     slices.Clone(targets),
		}
	}

	if raw, has := o.Components[LineOfSightComponentName]; has {
		res, err := decodeControllerComponent(o.ID, LineOfSightComponentName, raw)
		if err != nil {
			return nil, err
		}
		targets, _ := res["targets"].([]string)
		for _, g := range targets {
			if !ValidGroupName(g) {
				return nil, &ComponentError{
					Object:    o.ID,
					Component: LineOfSightComponentName,
					Field:     "targets",
					Msg:       fmt.Sprintf("invalid scene group name %q", g),
				}
			}
		}
		c := ensure()
		c.hasLineOfSight = true
		c.lineOfSight = lineOfSightRuntime{
			enabled:    res["enabled"].(bool),
			rangeDist:  res["range"].(float64),
			coneOfView: res["coneOfView"].(float64),
			obstacles:  res["obstacles"].(string),
			targets:    slices.Clone(targets),
		}
	}

	if raw, has := o.Components[PathAgentComponentName]; has {
		spec, err := decodePathAgentComponent(o.ID, raw)
		if err != nil {
			return nil, err
		}
		is3D := built != nil && built.Doc.Has3D()
		if spec.follow != "" && !is3D {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: PathAgentComponentName,
				Field:     "follow",
				Msg:       fmt.Sprintf("following path %q requires a 3D scene", spec.follow),
			}
		}
		c := ensure()
		c.hasPathAgent = true
		c.pathAgent = newPathAgentRuntimeFromSpec(spec)
		c.pathAgent.is3D = is3D
		if spec.follow != "" {
			c.pathAgent.startFollow(spec.follow, spec.loop)
		}
		switch {
		case is3D && built.NavMesh3D != nil:
			c.pathAgent.ensureAgent3D(built, bo)
		case !is3D && built != nil && (built.TiledNavMesh2D != nil || built.NavMesh2D != nil):
			c.pathAgent.ensureAgent(built, bo)
		}
	}

	return oc, nil
}

// SetPointer updates s.Pointer in world coordinates and computes JustPressed / JustReleased edges
// relative to the previous pressed state.
func (s *BuiltScene) SetPointer(x, y float32, pressed bool) {
	if s == nil {
		return
	}
	s.Pointer = PointerInput{
		X:            x,
		Y:            y,
		Pressed:      pressed,
		JustPressed:  pressed && !s.prevPointerPressed,
		JustReleased: !pressed && s.prevPointerPressed,
	}
}

func (pr *platformRuntime) ensureController(s *BuiltScene, bo *BuiltObject) *platformer.Controller {
	if bo == nil || bo.Doc == nil {
		return nil
	}
	var desired *physics.CharacterBody
	if s != nil && s.Physics != nil {
		desired = s.Physics.CharacterBodies2D[bo.ID]
	}
	if desired != nil {
		if pr.cb != desired || pr.ctl == nil {
			pr.cb = desired
			ctl, err := platformer.NewController(desired, pr.cfg)
			if err != nil {
				return nil
			}
			pr.ctl = ctl
			pr.wasGrounded = desired.Grounded
		}
		return pr.ctl
	}
	if pr.ctl != nil && pr.cb != nil {
		return pr.ctl
	}
	// Fallback local CharacterBody when BuildPhysics was not called.
	w, h := float32(16), float32(16)
	if s != nil {
		left, top, right, bottom := s.objectExtents(bo)
		if left+right > 0 && top+bottom > 0 {
			w = float32(left + right)
			h = float32(top + bottom)
		}
	}
	wx, wy := objectWorldPos(bo)
	b := &physics.Body{
		Tag:      bo.ID,
		Shape:    physics.BoxShape(physics.Box{X: wx - w*0.5, Y: wy - h*0.5, W: w, H: h}),
		UserData: bo,
	}
	cb := physics.NewCharacterBody(b)
	ctl, err := platformer.NewController(cb, pr.cfg)
	if err != nil {
		return nil
	}
	pr.cb = cb
	pr.ctl = ctl
	pr.wasGrounded = cb.Grounded
	return pr.ctl
}

// stepControllers advances all built-in input-driven controller components on s by dt.
func (s *BuiltScene) stepControllers(dt time.Duration) {
	if s == nil || dt <= 0 || len(s.controllers) == 0 {
		return
	}

	// Handle drag_drop pointer press/drag/release first so topmost object claims a new grab cleanly.
	s.stepDragDrops()

	// Phase 1: input-driven locomotion controllers (platform, eight_direction, tile_movement, car).
	for _, oc := range s.controllers {
		bo := oc.bo
		if bo.isDead() || bo.Doc == nil || s.onScreenPaused(bo, onScreenPauseControllers) {
			continue
		}
		changed := false
		characterMoved := false

		// 1. Platform
		if oc.hasPlatform {
			if oc.platform.enabled {
				if s.stepPlatform(oc, dt) {
					characterMoved = true
				}
				if bo.isDead() {
					continue
				}
			} else {
				oc.platform.simMask = 0
				oc.platform.simPrevJump = false
			}
		}

		// 2. EightDirection
		if oc.hasEightDir {
			if oc.eightDir.enabled {
				if s.stepEightDirection(oc, dt) {
					changed = true
				}
			} else {
				oc.eightDir.simMask = 0
			}
		}

		// 3. TileMovement
		if oc.hasTileMove {
			if oc.tileMove.enabled {
				if s.stepTileMovement(oc, dt) {
					changed = true
				}
				if bo.isDead() {
					continue
				}
			} else {
				oc.tileMove.simMask = 0
			}
		}

		// 4. Car
		if oc.hasCar {
			if oc.car.enabled {
				if s.stepCar(oc, dt) {
					changed = true
				}
			} else {
				oc.car.simMask = 0
			}
		}

		if characterMoved && !bo.isDead() {
			bo.Sync()
			if s.Physics != nil && oc.platform.cb != nil && oc.platform.cb.Body != nil {
				s.Physics.syncCharacterMoved2D(bo, oc.platform.cb.Body)
			}
		} else if changed && !bo.isDead() {
			bo.Sync()
			if s.Physics != nil {
				s.Physics.syncMovedObject2D(bo)
			}
		}
	}

	// Phase 2: step all active path_agent controllers together via BuiltScene's ai.NavCrowd.
	s.stepPathAgents(dt)

	// Phase 3: sensing and targeting controllers (turret, line_of_sight).
	for _, oc := range s.controllers {
		bo := oc.bo
		if bo.isDead() || bo.Doc == nil || s.onScreenPaused(bo, onScreenPauseControllers) {
			continue
		}
		changed := false

		// 6. Turret
		if oc.hasTurret && oc.turret.enabled {
			if s.stepTurret(oc, dt) {
				changed = true
			}
			if bo.isDead() {
				continue
			}
		}

		// 7. LineOfSight
		if oc.hasLineOfSight && oc.lineOfSight.enabled {
			s.stepLineOfSight(oc)
			if bo.isDead() {
				continue
			}
		}

		if changed && !bo.isDead() {
			bo.Sync()
			if s.Physics != nil {
				s.Physics.syncMovedObject2D(bo)
			}
		}
	}
}

func (s *BuiltScene) readAxis2D(axisName string, simMask uint8) (float32, float32) {
	var ax, ay float32
	if s != nil && s.Input != nil && axisName != "" && !s.IsMapEventBlocking() {
		if vi, ok := s.Input.(VectorInput); ok {
			v := vi.Vector(axisName)
			ax, ay = v.X, v.Y
		}
		if ax == 0 && ay == 0 {
			if v := s.Input.Axis(axisName + "_x"); v != 0 {
				ax = float32(v)
			}
			if v := s.Input.Axis(axisName + "_y"); v != 0 {
				ay = float32(v)
			}
		}
		if ax == 0 {
			if s.Input.Pressed(axisName + "_left") {
				ax -= 1
			}
			if s.Input.Pressed(axisName + "_right") {
				ax += 1
			}
		}
		if ay == 0 {
			if s.Input.Pressed(axisName + "_up") {
				ay -= 1
			}
			if s.Input.Pressed(axisName + "_down") {
				ay += 1
			}
		}
	}
	if simMask&simLeft != 0 {
		ax -= 1
	}
	if simMask&simRight != 0 {
		ax += 1
	}
	if simMask&simUp != 0 {
		ay -= 1
	}
	if simMask&simDown != 0 {
		ay += 1
	}
	ax = clampUnit32(ax)
	ay = clampUnit32(ay)
	return ax, ay
}

func clampUnit32(v float32) float32 {
	if !finiteFloat32(v) {
		return 0
	}
	if v < -1 {
		return -1
	}
	if v > 1 {
		return 1
	}
	return v
}

func (s *BuiltScene) stepPlatform(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	pr := &oc.platform
	ctl := pr.ensureController(s, bo)
	if ctl == nil || pr.cb == nil || pr.cb.Body == nil {
		pr.simMask = 0
		pr.simPrevJump = false
		return false
	}

	var move float32
	var jumpPressed, jumpHeld bool
	if s.Input != nil {
		if pr.leftAction != "" && s.Input.Pressed(pr.leftAction) {
			move -= 1
		}
		if pr.rightAction != "" && s.Input.Pressed(pr.rightAction) {
			move += 1
		}
		if pr.jumpAction != "" {
			jumpPressed = s.Input.JustPressed(pr.jumpAction)
			jumpHeld = s.Input.Pressed(pr.jumpAction)
		}
	}
	simMask := pr.simMask
	pr.simMask = 0
	if simMask&simLeft != 0 {
		move -= 1
	}
	if simMask&simRight != 0 {
		move += 1
	}
	simJump := simMask&simJump != 0
	if simJump {
		jumpHeld = true
		if !pr.simPrevJump {
			jumpPressed = true
		}
	}
	pr.simPrevJump = simJump

	in := platformer.Input{
		Move:        clampUnit32(move),
		JumpPressed: jumpPressed,
		JumpHeld:    jumpHeld,
	}

	wasGrounded := pr.wasGrounded

	var res platformer.StepResult
	if s.Physics != nil && s.Physics.World2D != nil {
		w2 := s.Physics.World2D
		savedWorld := pr.cb.World
		pr.cb.World = nil
		defer func() { pr.cb.World = savedWorld }()

		// Evaluate active 2D trigger areas using the platformer's cfg.Gravity as base
		// gravity so World2D.GravityY is never double-applied alongside ctl.StepWorld.
		var areaWorld physics.World
		overrideCfg := false
		if len(w2.Triggers) > 0 && pr.cb.Body != nil && !pr.cb.Body.Shape.Empty() {
			areaWorld = *w2
			areaWorld.GravityX = 0
			areaWorld.GravityY = pr.cfg.Gravity
			eff := areaWorld.AreaEffectAtShape(pr.cb.Body.Shape, pr.cb.Body.Layer, pr.cb.Body.Mask)
			if eff.GravityX != 0 || eff.GravityY != pr.cfg.Gravity || eff.HasLinearDamping || eff.FluidLinearDrag > 0 {
				cfgNoGrav := pr.cfg
				cfgNoGrav.Gravity = 0
				if ctl.SetConfig(cfgNoGrav) == nil {
					overrideCfg = true
					pr.cb.World = &areaWorld
				}
			}
		}
		if overrideCfg {
			defer func() { _ = ctl.SetConfig(pr.cfg) }()
		}

		if w2.Tiles == nil {
			if views := s.ensureTileSolidViews(); len(views) > 0 {
				wCopy := *w2
				wCopy.Tiles = views[0]
				res = ctl.StepWorld(in, &wCopy, nil, nil, dt)
			} else {
				res = ctl.StepWorld(in, w2, nil, nil, dt)
			}
		} else {
			res = ctl.StepWorld(in, w2, nil, nil, dt)
		}
	} else {
		var grid physics.TileGrid
		if views := s.ensureTileSolidViews(); len(views) > 0 {
			grid = views[0]
		}
		res = ctl.Step(in, grid, nil, nil, dt)
	}

	pr.lastResult = res
	pr.wasGrounded = pr.cb.Grounded

	offX, offY := float32(0), float32(0)
	if s.Physics != nil {
		offX, offY = s.Physics.bindingOffset2D(bo.ID)
	}
	cx, cy := shapeCenter2D(pr.cb.Body.Shape)
	wx, wy := cx-offX, cy-offY
	setObjectWorldPos2D(bo, wx, wy)

	if res.Jump != platformer.JumpNone {
		s.emitBehaviorEvent(bo.ID, PlatformComponentName+".jumped", PlatformJumpedEvent{
			ObjectID: bo.ID,
			Kind:     res.Jump,
			X:        wx,
			Y:        wy,
			VX:       pr.cb.Body.VX,
			VY:       pr.cb.Body.VY,
		})
		if bo.isDead() {
			return false
		}
	}
	if !wasGrounded && pr.cb.Grounded {
		s.emitBehaviorEvent(bo.ID, PlatformComponentName+".landed", PlatformLandedEvent{
			ObjectID: bo.ID,
			X:        wx,
			Y:        wy,
		})
		if bo.isDead() {
			return false
		}
	}
	return true
}

func (s *BuiltScene) stepEightDirection(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	ed := &oc.eightDir
	simMask := ed.simMask
	ed.simMask = 0

	ax, ay := s.readAxis2D(ed.axis, simMask)
	res, err := StepEightDirection(&ed.state, ax, ay, dt, ed.cfg)
	if err != nil {
		return false
	}
	ed.last = res

	secs := dt.Seconds()
	dx := float64(res.VelocityX) * secs
	dy := float64(res.VelocityY) * secs
	moved := false
	wx, wy, wrot := objectWorldPose(bo)
	if dx != 0 || dy != 0 {
		nx, ny := s.slideMove2D(bo, float64(wx), float64(wy), dx, dy)
		if float32(nx) != wx || float32(ny) != wy {
			setObjectWorldPos2D(bo, float32(nx), float32(ny))
			moved = true
		}
	}
	if ed.setAngle && res.Moving {
		newRot := float32(float64(res.Angle) * math.Pi / 180.0)
		if newRot != wrot {
			setObjectWorldRot2D(bo, newRot)
			moved = true
		}
	}
	return moved
}

func (s *BuiltScene) slideMove2D(bo *BuiltObject, wx, wy, dx, dy float64) (float64, float64) {
	if s == nil || s.Physics == nil || s.Physics.World2D == nil {
		return wx + dx, wy + dy
	}
	w2 := s.Physics.World2D
	selfBody, extraBodies := s.Physics.bodyParts2D(bo.ID)
	if selfBody == nil || selfBody.Shape.Empty() {
		return wx + dx, wy + dy
	}
	var tileViews []*tileshape.View
	if w2.Tiles == nil {
		tileViews = s.ensureTileSolidViews()
	}
	b := selfBody.Shape.Bounds()
	shapeOffX := float64(b.X+b.W*0.5) - wx
	shapeOffY := float64(b.Y+b.H*0.5) - wy
	opts := physics.ShapeCastOptions{
		QueryMask:     physics.QueryBodies | physics.QueryTiles,
		IgnoreBody:    selfBody,
		ExcludeBodies: extraBodies,
	}
	castAt := func(px, py, cdx, cdy float64) (float64, bool) {
		cb := selfBody.Shape.Bounds()
		cx := float64(cb.X + cb.W*0.5)
		cy := float64(cb.Y + cb.H*0.5)
		tx, ty := float32((px+shapeOffX)-cx), float32((py+shapeOffY)-cy)
		best := 1.0
		hit := false
		sweep := func(shape physics.Shape) {
			cur := shape.Translated(tx, ty)
			if h, ok := w2.ShapeCastWith(cur, float32(cdx), float32(cdy), opts); ok {
				if f := float64(h.Fraction); !hit || f < best {
					best = f
					hit = true
				}
			}
			for _, tv := range tileViews {
				tw := physics.World{Tiles: tv}
				if h, ok := tw.ShapeCast(cur, float32(cdx), float32(cdy), physics.QueryTiles); ok {
					if f := float64(h.Fraction); !hit || f < best {
						best = f
						hit = true
					}
				}
			}
		}
		// The other pieces of a split collider move with the first, so the object stops where its first piece to touch a wall does.
		sweep(selfBody.Shape)
		for _, eb := range extraBodies {
			if !eb.Shape.Empty() {
				sweep(eb.Shape)
			}
		}
		return best, hit
	}

	nx, ny := wx, wy
	if dx != 0 {
		if frac, ok := castAt(nx, ny, dx, 0); ok {
			if frac > 0 {
				nx += dx * frac
			}
		} else {
			nx += dx
		}
	}
	if dy != 0 {
		if frac, ok := castAt(nx, ny, 0, dy); ok {
			if frac > 0 {
				ny += dy * frac
			}
		} else {
			ny += dy
		}
	}
	return nx, ny
}

func (s *BuiltScene) stepTileMovement(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	tm := &oc.tileMove
	simMask := tm.simMask
	tm.simMask = 0

	ax, ay := s.readAxis2D(tm.axis, simMask)
	reqX, reqY := cardinalDirection(ax, ay)

	remaining := dt.Seconds()
	changed := false
	for remaining > 1e-12 {
		if !tm.moving {
			if reqX == 0 && reqY == 0 {
				break
			}
			wx, wy := objectWorldPos(bo)
			tm.facingX, tm.facingY = reqX, reqY
			nextX := float64(wx) + float64(reqX)*tm.tileSize
			nextY := float64(wy) + float64(reqY)*tm.tileSize
			if s.isTileBlocked(bo, tm.tilemapLayer, tm.tileSize, nextX, nextY) {
				tm.blocked = true
				break
			}
			tm.blocked = false
			tm.moving = true
			tm.startX = float64(wx)
			tm.startY = float64(wy)
			tm.targetX = nextX
			tm.targetY = nextY
			tm.progress = 0
			tm.stepDirX = reqX
			tm.stepDirY = reqY
		}

		if tm.speed <= 0 {
			break
		}
		deltaProg := tm.speed * remaining
		if tm.progress+deltaProg < 1.0-1e-12 {
			tm.progress += deltaProg
			nx := float32(tm.startX + (tm.targetX-tm.startX)*tm.progress)
			ny := float32(tm.startY + (tm.targetY-tm.startY)*tm.progress)
			setObjectWorldPos2D(bo, nx, ny)
			changed = true
			remaining = 0
		} else {
			prevProg := tm.progress
			used := (1.0 - tm.progress) / tm.speed
			nextRem := remaining - used
			if nextRem < 0 {
				nextRem = 0
			}
			nx, ny := float32(tm.targetX), float32(tm.targetY)
			setObjectWorldPos2D(bo, nx, ny)
			tm.moving = false
			tm.progress = 0
			tm.col += tm.stepDirX
			tm.row += tm.stepDirY
			changed = true

			bo.Sync()
			if s.Physics != nil {
				s.Physics.syncMovedObject2D(bo)
			}
			s.emitBehaviorEvent(bo.ID, TileMovementComponentName+".arrived", TileMovementArrivedEvent{
				ObjectID: bo.ID,
				Col:      tm.col,
				Row:      tm.row,
				X:        nx,
				Y:        ny,
			})
			if bo.isDead() || !tm.enabled {
				break
			}
			if prevProg == 0 && (used <= 0 || nextRem >= remaining) {
				break
			}
			remaining = nextRem
		}
	}
	return changed
}

func cardinalDirection(ax, ay float32) (int, int) {
	if ax == 0 && ay == 0 {
		return 0, 0
	}
	if math.Abs(float64(ax)) >= math.Abs(float64(ay)) {
		if ax < 0 {
			return -1, 0
		}
		return 1, 0
	}
	if ay < 0 {
		return 0, -1
	}
	return 0, 1
}

func (s *BuiltScene) isTileBlocked(bo *BuiltObject, layerFilter string, tileSize, worldX, worldY float64) bool {
	if s == nil {
		return false
	}
	sampleX := worldX + 1e-4
	sampleY := worldY + 1e-4

	matchedLayer := false
	for _, bl := range s.Layers {
		if bl == nil || bl.Map == nil {
			continue
		}
		m := bl.Map
		tw, th := float64(m.TileWidth), float64(m.TileHeight)
		if tw <= 0 {
			tw = tileSize
		}
		if th <= 0 {
			th = tileSize
		}
		col := int(math.Floor((sampleX - float64(m.Origin.X)) / tw))
		row := int(math.Floor((sampleY - float64(m.Origin.Y)) / th))

		if layerFilter == "" || bl.Name == layerFilter {
			matchedLayer = true
			if m.FlagsAt(col, row)&tilemap.TileSolid != 0 {
				return true
			}
			continue
		}
		// Also support naming an inner tile layer inside bl.Map.
		for i := range m.Layers {
			if m.Layers[i].Name != layerFilter {
				continue
			}
			matchedLayer = true
			v := tileshape.New(m, tileshape.Options{LayerNames: []string{layerFilter}, ShapedSolid: true})
			if v.TileFlagsAt(col, row)&physics.TileSolid != 0 {
				return true
			}
			break
		}
	}

	if s.Physics != nil && s.Physics.World2D != nil {
		w2 := s.Physics.World2D
		if w2.Tiles != nil && (layerFilter == "" || !matchedLayer) {
			tw32, th32 := w2.Tiles.TileSize()
			tw, th := float64(tw32), float64(th32)
			if tw <= 0 {
				tw = tileSize
			}
			if th <= 0 {
				th = tileSize
			}
			ox, oy := 0.0, 0.0
			if orig, ok := w2.Tiles.(physics.TileGridOrigin); ok {
				ox32, oy32 := orig.GridOrigin()
				ox, oy = float64(ox32), float64(oy32)
			}
			col := int(math.Floor((sampleX - ox) / tw))
			row := int(math.Floor((sampleY - oy) / th))
			if w2.Tiles.TileFlagsAt(col, row)&physics.TileSolid != 0 {
				return true
			}
		}
		selfBody, selfExtra := s.Physics.bodyParts2D(bo.ID)
		// Check static/solid bodies overlapping the center of the target cell.
		probe := physics.BoxShape(physics.Box{X: float32(worldX - tileSize*0.25), Y: float32(worldY - tileSize*0.25), W: float32(tileSize * 0.5), H: float32(tileSize * 0.5)})
		for _, other := range w2.Bodies {
			if other == nil || other == selfBody || other.Shape.Empty() || slices.Contains(selfExtra, other) {
				continue
			}
			if c := physics.TestShapes(probe, other.Shape); c.Hit {
				return true
			}
		}
	}
	return false
}

func (s *BuiltScene) stepCar(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	car := &oc.car
	simMask := car.simMask
	car.simMask = 0

	ax, ay := s.readAxis2D(car.axis, simMask)
	steer := float64(ax)
	throttle := float64(-ay) // up (-Y) accelerates forward, down (+Y) brakes/reverses

	secs := dt.Seconds()
	wx, wy, wrot := objectWorldPose(bo)
	car.heading = float64(wrot)
	oldFx, oldFy := math.Cos(car.heading), math.Sin(car.heading)
	oldRx, oldRy := -oldFy, oldFx

	fwd := car.vx*oldFx + car.vy*oldFy
	lat := car.vx*oldRx + car.vy*oldRy

	maxReverse := car.maxSpeed * 0.5
	switch {
	case throttle > 0:
		fwd = min(car.maxSpeed, fwd+car.acceleration*throttle*secs)
	case throttle < 0:
		fwd = max(-maxReverse, fwd+car.acceleration*throttle*secs)
	default:
		fwd = approach64(fwd, 0, car.acceleration*0.5*secs)
	}

	car.vx = oldFx*fwd + oldRx*lat
	car.vy = oldFy*fwd + oldRy*lat

	if steer != 0 && math.Abs(fwd) > 1e-4 && car.steerSpeed > 0 {
		turnSign := 1.0
		if fwd < 0 {
			turnSign = -1.0
		}
		speedFactor := 1.0
		if denom := max(1.0, car.maxSpeed*0.2); math.Abs(fwd) < denom {
			speedFactor = math.Abs(fwd) / denom
		}
		car.heading += steer * turnSign * (car.steerSpeed * math.Pi / 180.0) * speedFactor * secs
	}

	fx, fy := math.Cos(car.heading), math.Sin(car.heading)
	rx, ry := -fy, fx
	newFwd := car.vx*fx + car.vy*fy
	newLat := car.vx*rx + car.vy*ry

	if car.drift <= 0 {
		newLat = 0
	} else if car.drift < 1 {
		gripRate := (1.0 - car.drift) / car.drift * 2.0
		newLat *= math.Exp(-gripRate * secs)
	}

	car.vx = fx*newFwd + rx*newLat
	car.vy = fy*newFwd + ry*newLat

	speed := math.Hypot(car.vx, car.vy)
	if car.maxSpeed >= 0 && speed > car.maxSpeed && speed > 0 {
		scale := car.maxSpeed / speed
		car.vx *= scale
		car.vy *= scale
		speed = car.maxSpeed
	}
	if throttle == 0 && speed < 1e-3 {
		car.vx, car.vy = 0, 0
	}

	changed := false
	dx, dy := car.vx*secs, car.vy*secs
	if dx != 0 || dy != 0 {
		nx, ny := s.slideMove2D(bo, float64(wx), float64(wy), dx, dy)
		if float32(nx) != wx || float32(ny) != wy {
			setObjectWorldPos2D(bo, float32(nx), float32(ny))
			changed = true
		}
	}
	newRot := float32(car.heading)
	if newRot != wrot {
		setObjectWorldRot2D(bo, newRot)
		changed = true
	}
	return changed
}

func (s *BuiltScene) stepDragDrops() {
	ptr := s.Pointer
	justDown := ptr.JustPressed || (ptr.Pressed && !s.prevPointerPressed)
	justUp := ptr.JustReleased || (!ptr.Pressed && s.prevPointerPressed)
	ptrFinite := finiteFloat32(ptr.X) && finiteFloat32(ptr.Y)

	// Check if any object is currently being dragged.
	var active *objectControllers
	for _, oc := range s.controllers {
		if oc == nil || !oc.hasDragDrop || oc.bo.isDead() {
			continue
		}
		if oc.dragDrop.dragging {
			if !oc.dragDrop.enabled || s.onScreenPaused(oc.bo, onScreenPauseControllers) {
				s.finishDragDrop(oc)
				continue
			}
			active = oc
			break
		}
	}

	// Pick topmost object under pointer on pointer down.
	if active == nil && justDown && ptrFinite {
		for i := len(s.controllers) - 1; i >= 0; i-- {
			oc := s.controllers[i]
			if oc == nil || !oc.hasDragDrop || !oc.dragDrop.enabled || oc.bo.isDead() || oc.bo.Doc == nil || s.onScreenPaused(oc.bo, onScreenPauseControllers) {
				continue
			}
			if s.pointerHitsObject(oc.bo, ptr.X, ptr.Y) {
				ox, oy := objectWorldPos(oc.bo)
				oc.dragDrop.dragging = true
				oc.dragDrop.grabOffsetX = ox - ptr.X
				oc.dragDrop.grabOffsetY = oy - ptr.Y
				active = oc
				s.emitBehaviorEvent(oc.bo.ID, DragDropComponentName+".picked", DragDropEvent{
					ObjectID: oc.bo.ID,
					X:        ox,
					Y:        oy,
				})
				if oc.bo.isDead() {
					active = nil
				}
				break
			}
		}
	}

	// Move active dragged object while pointer is held.
	if active != nil && !active.bo.isDead() && active.bo.Doc != nil && active.dragDrop.dragging {
		if ptrFinite {
			wx, wy := objectWorldPos(active.bo)
			nx, ny := wx, wy
			switch active.dragDrop.axes {
			case "x":
				nx = ptr.X + active.dragDrop.grabOffsetX
			case "y":
				ny = ptr.Y + active.dragDrop.grabOffsetY
			default:
				nx = ptr.X + active.dragDrop.grabOffsetX
				ny = ptr.Y + active.dragDrop.grabOffsetY
			}
			if nx != wx || ny != wy {
				setObjectWorldPos2D(active.bo, nx, ny)
				active.bo.Sync()
				if s.Physics != nil {
					s.Physics.syncMovedObject2D(active.bo)
				}
			}
		}
		if justUp || !ptr.Pressed {
			s.finishDragDrop(active)
		}
	}

	s.prevPointerPressed = ptr.Pressed
	s.Pointer.JustPressed = false
	s.Pointer.JustReleased = false
}

func (s *BuiltScene) finishDragDrop(oc *objectControllers) {
	if oc == nil || !oc.hasDragDrop || !oc.dragDrop.dragging {
		return
	}
	oc.dragDrop.dragging = false
	if oc.bo.isDead() || oc.bo.Doc == nil {
		return
	}
	ox, oy := objectWorldPos(oc.bo)
	s.emitBehaviorEvent(oc.bo.ID, DragDropComponentName+".dropped", DragDropEvent{
		ObjectID: oc.bo.ID,
		X:        ox,
		Y:        oy,
	})
}

func (s *BuiltScene) pointerHitsObject(bo *BuiltObject, px, py float32) bool {
	if bo == nil || bo.Doc == nil || !finiteFloat32(px) || !finiteFloat32(py) {
		return false
	}
	left, top, right, bottom := s.objectExtents(bo)
	if left == 0 && top == 0 && right == 0 && bottom == 0 {
		// Default 16x16 hit box centered on origin when the object has neither sprite nor collider.
		left, top, right, bottom = 8, 8, 8, 8
	}
	ox32, oy32 := objectWorldPos(bo)
	ox, oy := float64(ox32), float64(oy32)
	x, y := float64(px), float64(py)
	return x >= ox-left && x <= ox+right && y >= oy-top && y <= oy+bottom
}

func objectWorldPos(bo *BuiltObject) (float32, float32) {
	if bo == nil || bo.Doc == nil {
		return 0, 0
	}
	if bo.Parent != nil && !bo.Doc.TopLevel {
		return bo.World.Tx, bo.World.Ty
	}
	return bo.Doc.X, bo.Doc.Y
}

func objectWorldPose(bo *BuiltObject) (float32, float32, float32) {
	if bo == nil || bo.Doc == nil {
		return 0, 0, 0
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		return bo.Doc.X, bo.Doc.Y, bo.Doc.Rotation
	}
	if pos, wrot, _, _, ok := bo.World.Decompose(); ok {
		return pos.X, pos.Y, wrot
	}
	return bo.World.Tx, bo.World.Ty, bo.Doc.Rotation
}

func setObjectWorldPos2D(bo *BuiltObject, wx, wy float32) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		bo.Doc.X = wx
		bo.Doc.Y = wy
		return
	}
	if inv, ok := bo.Parent.World.Invert(); ok {
		lp := inv.TransformPoint(math2d.Vec2{X: wx, Y: wy})
		bo.Doc.X = lp.X
		bo.Doc.Y = lp.Y
	} else {
		bo.Doc.X = wx
		bo.Doc.Y = wy
	}
	bo.Sync()
}

func setObjectWorldRot2D(bo *BuiltObject, wrot float32) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		bo.Doc.Rotation = wrot
		return
	}
	if _, prot, ps, _, ok := bo.Parent.World.Decompose(); ok {
		if ps.X*ps.Y < 0 {
			bo.Doc.Rotation = prot - wrot
		} else {
			bo.Doc.Rotation = wrot - prot
		}
	} else {
		bo.Doc.Rotation = wrot
	}
	bo.Sync()
}

func (s *BuiltScene) stepTurret(oc *objectControllers, dt time.Duration) bool {
	bo := oc.bo
	tu := &oc.turret
	secs := dt.Seconds()

	if tu.cooldown > 0 {
		tu.cooldown -= secs
		if tu.cooldown < 0 {
			tu.cooldown = 0
		}
	}

	ox, oy, wrot := objectWorldPose(bo)

	// Keep existing target if still live, in one of targets groups, and in range.
	var target *BuiltObject
	if tu.targetID != "" {
		if cand := s.Objects[tu.targetID]; !cand.isDead() && cand.Doc != nil && s.objectInAnyGroup(cand, tu.targets) {
			tx, ty := objectWorldPos(cand)
			if math.Hypot(float64(tx-ox), float64(ty-oy)) <= tu.rangeDist {
				target = cand
			}
		}
	}
	if target == nil {
		target = s.findNearestGroupTarget(bo, tu.targets, tu.rangeDist)
	}
	if target == nil {
		tu.targetID = ""
		tu.aimed = false
		return false
	}

	tx, ty := objectWorldPos(target)
	tu.targetID = target.ID
	tu.targetX = tx
	tu.targetY = ty

	desired := math.Atan2(float64(ty-oy), float64(tx-ox))
	diff := wrapAngleRad(desired - float64(wrot))
	changed := false
	curRot := wrot
	maxStep := (tu.rotateSpeed * math.Pi / 180.0) * secs
	if tu.rotateSpeed > 0 {
		if math.Abs(diff) <= maxStep+1e-9 {
			if float32(desired) != wrot {
				curRot = float32(desired)
				setObjectWorldRot2D(bo, curRot)
				changed = true
			}
			tu.aimed = true
		} else {
			curRot = wrot + float32(math.Copysign(maxStep, diff))
			setObjectWorldRot2D(bo, curRot)
			changed = true
			tu.aimed = false
		}
	} else {
		tu.aimed = math.Abs(diff) <= 1e-3
	}

	if tu.aimed && tu.fireRate > 0 && tu.cooldown <= 0 {
		tu.cooldown = 1.0 / tu.fireRate
		s.emitBehaviorEvent(bo.ID, TurretComponentName+".shoot", TurretShootEvent{
			ObjectID: bo.ID,
			TargetID: target.ID,
			X:        ox,
			Y:        oy,
			TargetX:  tx,
			TargetY:  ty,
			Angle:    float64(curRot) * 180.0 / math.Pi,
		})
	}
	return changed
}

func (s *BuiltScene) objectInAnyGroup(bo *BuiltObject, groups []string) bool {
	if bo == nil || bo.Doc == nil || len(groups) == 0 {
		return false
	}
	for _, g := range groups {
		if slices.Contains(bo.Doc.Groups, g) {
			return true
		}
	}
	return false
}

func (s *BuiltScene) findNearestGroupTarget(self *BuiltObject, groups []string, maxRange float64) *BuiltObject {
	if s == nil || self == nil || self.Doc == nil || len(groups) == 0 || maxRange <= 0 {
		return nil
	}
	ox32, oy32 := objectWorldPos(self)
	ox, oy := float64(ox32), float64(oy32)
	maxR2 := maxRange * maxRange
	var best *BuiltObject
	bestD2 := math.Inf(1)

	for _, g := range groups {
		for _, cand := range s.InGroup(g) {
			if cand == nil || cand == self || cand.isDead() || cand.Doc == nil {
				continue
			}
			tx32, ty32 := objectWorldPos(cand)
			dx := float64(tx32) - ox
			dy := float64(ty32) - oy
			d2 := dx*dx + dy*dy
			if d2 <= maxR2 && d2 < bestD2 {
				bestD2 = d2
				best = cand
			}
		}
	}
	return best
}

func (s *BuiltScene) stepLineOfSight(oc *objectControllers) {
	bo := oc.bo
	los := &oc.lineOfSight

	prevSeen := los.seenIDs
	var nowSeen []string
	var nearestID string
	nearestDist := math.Inf(1)
	ox32, oy32, wrot := objectWorldPose(bo)

	if los.rangeDist > 0 && los.coneOfView > 0 {
		ox, oy := float64(ox32), float64(oy32)
		fx, fy := math.Cos(float64(wrot)), math.Sin(float64(wrot))
		halfRad := (los.coneOfView * 0.5) * math.Pi / 180.0
		cosHalf := math.Cos(halfRad)
		fullCircle := los.coneOfView >= 360.0

		seenCandidate := make(map[string]struct{})
		checkCandidate := func(cand *BuiltObject) {
			if cand == nil || cand == bo || cand.isDead() || cand.Doc == nil {
				return
			}
			if _, dup := seenCandidate[cand.ID]; dup {
				return
			}
			seenCandidate[cand.ID] = struct{}{}

			tx32, ty32 := objectWorldPos(cand)
			dx := float64(tx32) - ox
			dy := float64(ty32) - oy
			dist := math.Hypot(dx, dy)
			if dist > los.rangeDist {
				return
			}
			if !fullCircle && dist > 1e-6 {
				dot := (dx*fx + dy*fy) / dist
				if dot < cosHalf-1e-9 {
					return
				}
			}
			if !s.hasClearLineOfSight(bo, cand, los.obstacles) {
				return
			}
			nowSeen = append(nowSeen, cand.ID)
			if dist < nearestDist {
				nearestDist = dist
				nearestID = cand.ID
			}
		}

		if len(los.targets) > 0 {
			for _, g := range los.targets {
				for _, cand := range s.InGroup(g) {
					checkCandidate(cand)
				}
			}
		} else {
			for _, bl := range s.Layers {
				walkBuiltObjects(bl.Objects, checkCandidate)
			}
		}
	}

	slices.Sort(nowSeen)
	los.seenIDs = nowSeen
	los.targetID = nearestID

	for _, id := range nowSeen {
		if !slices.Contains(prevSeen, id) {
			var tx, ty, dist float32
			if tgt := s.Objects[id]; !tgt.isDead() && tgt.Doc != nil {
				tx, ty = objectWorldPos(tgt)
				dist = float32(math.Hypot(float64(tx-ox32), float64(ty-oy32)))
			}
			s.emitBehaviorEvent(bo.ID, LineOfSightComponentName+".seen", LineOfSightEvent{
				ObjectID: bo.ID,
				TargetID: id,
				X:        ox32,
				Y:        oy32,
				TargetX:  tx,
				TargetY:  ty,
				Distance: dist,
			})
			if bo.isDead() {
				return
			}
		}
	}
	for _, id := range prevSeen {
		if !slices.Contains(nowSeen, id) {
			var tx, ty, dist float32
			if tgt := s.Objects[id]; tgt != nil && tgt.Doc != nil {
				tx, ty = objectWorldPos(tgt)
				dist = float32(math.Hypot(float64(tx-ox32), float64(ty-oy32)))
			}
			s.emitBehaviorEvent(bo.ID, LineOfSightComponentName+".lost", LineOfSightEvent{
				ObjectID: bo.ID,
				TargetID: id,
				X:        ox32,
				Y:        oy32,
				TargetX:  tx,
				TargetY:  ty,
				Distance: dist,
			})
			if bo.isDead() {
				return
			}
		}
	}
}

func walkBuiltObjects(objs []*BuiltObject, fn func(*BuiltObject)) {
	for _, bo := range objs {
		if bo == nil || bo.isDead() {
			continue
		}
		fn(bo)
		if len(bo.Children) > 0 {
			walkBuiltObjects(bo.Children, fn)
		}
	}
}

func (s *BuiltScene) hasClearLineOfSight(observer, target *BuiltObject, obstacles string) bool {
	if obstacles == "" || obstacles == "none" {
		return true
	}
	ox, oy := objectWorldPos(observer)
	tx, ty := objectWorldPos(target)
	from := core.Point{X: core.Points(ox), Y: core.Points(oy)}
	to := core.Point{X: core.Points(tx), Y: core.Points(ty)}

	var query physics.QueryMask
	var layerMask physics.LayerMask
	checkSceneTileViews := false

	switch obstacles {
	case "solids":
		query = physics.QueryBodies | physics.QueryTiles
		checkSceneTileViews = true
	case "bodies":
		query = physics.QueryBodies
	case "tiles":
		query = physics.QueryTiles
		checkSceneTileViews = true
	default:
		// Treat as a named physics collision layer when PhysicsScene defines it.
		query = physics.QueryBodies | physics.QueryTiles
		if s.Physics == nil || s.Physics.layers == nil {
			return true
		}
		bit, ok := s.Physics.layers.Bit(obstacles)
		if !ok {
			return true
		}
		layerMask = physics.LayerBit(bit)
	}

	if s.Physics != nil && s.Physics.World2D != nil {
		w2 := s.Physics.World2D
		selfBody, selfExtra := s.Physics.bodyParts2D(observer.ID)
		targetBody, targetExtra := s.Physics.bodyParts2D(target.ID)
		if (query&physics.QueryBodies) != 0 && (selfBody != nil || targetBody != nil) {
			s.losBodyScratch = s.losBodyScratch[:0]
			for _, b := range w2.Bodies {
				if b == nil || b == selfBody || b == targetBody || slices.Contains(selfExtra, b) || slices.Contains(targetExtra, b) {
					continue
				}
				s.losBodyScratch = append(s.losBodyScratch, b)
			}
			filtered := *w2
			filtered.Bodies = s.losBodyScratch
			losFn := ai.PhysicsLineOfSight(&filtered, query, layerMask)
			if !losFn(from, to) {
				return false
			}
		} else {
			losFn := ai.PhysicsLineOfSight(w2, query, layerMask)
			if !losFn(from, to) {
				return false
			}
		}
		if w2.Tiles != nil {
			checkSceneTileViews = false
		}
	}

	if checkSceneTileViews {
		for _, tv := range s.ensureTileSolidViews() {
			losFn := ai.PhysicsLineOfSight(&physics.World{Tiles: tv}, physics.QueryTiles, 0)
			if !losFn(from, to) {
				return false
			}
		}
	}
	return true
}

func approach64(v, target, delta float64) float64 {
	if delta <= 0 {
		return v
	}
	d := target - v
	if math.Abs(d) <= delta {
		return target
	}
	if d > 0 {
		return v + delta
	}
	return v - delta
}

func wrapAngleRad(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a <= -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

// Connection handlers for built-in controller components.

func resolveControllerScene(c Call) (*BuiltScene, *objectControllers) {
	if c.Target == nil {
		return nil, nil
	}
	var bs *BuiltScene
	if p, ok := c.Context.(BehaviorSceneProvider); ok && p != nil {
		bs = p.BehaviorScene()
	}
	if bs == nil || bs.controllerByID == nil {
		return nil, nil
	}
	oc := bs.controllerByID[c.Target.ID]
	if oc == nil || oc.bo.isDead() {
		return bs, nil
	}
	return bs, oc
}

func handleControllerSetEnabled(compName string) HandlerFunc {
	return func(c Call) {
		bs, oc := resolveControllerScene(c)
		if bs == nil || oc == nil {
			return
		}
		enabled, _ := c.Args["enabled"].(bool)
		bs.setControllerEnabledOn(oc, compName, enabled)
	}
}

func handleControllerSimulateControl(compName string) HandlerFunc {
	return func(c Call) {
		_, oc := resolveControllerScene(c)
		if oc == nil {
			return
		}
		action, _ := c.Args["action"].(string)
		oc.simulateControl(compName, action)
	}
}

func handleDragDropDrop(c Call) {
	bs, oc := resolveControllerScene(c)
	if bs == nil || oc == nil || !oc.hasDragDrop {
		return
	}
	bs.finishDragDrop(oc)
}

func handleTurretClearTarget(c Call) {
	_, oc := resolveControllerScene(c)
	if oc == nil || !oc.hasTurret {
		return
	}
	oc.turret.targetID = ""
	oc.turret.aimed = false
}

func handlePathAgentMoveTo(c Call) {
	bs, oc := resolveControllerScene(c)
	if bs == nil || oc == nil || !oc.hasPathAgent {
		return
	}
	x, _ := c.Args["x"].(float64)
	y, _ := c.Args["y"].(float64)
	z, _ := c.Args["z"].(float64)
	bs.pathAgentMoveToOn(oc, x, y, z)
}

func handlePathAgentFollow(c Call) {
	bs, oc := resolveControllerScene(c)
	if bs == nil || oc == nil || !oc.hasPathAgent {
		return
	}
	path, _ := c.Args["path"].(string)
	loop, _ := c.Args["loop"].(bool)
	bs.pathAgentFollowOn(oc, path, loop)
}

func handlePathAgentStop(c Call) {
	_, oc := resolveControllerScene(c)
	if oc == nil || !oc.hasPathAgent {
		return
	}
	oc.pathAgent.stop()
}

func (s *BuiltScene) setControllerEnabledOn(oc *objectControllers, compName string, enabled bool) bool {
	switch compName {
	case PlatformComponentName:
		if !oc.hasPlatform {
			return false
		}
		oc.platform.enabled = enabled
		return true
	case EightDirectionComponentName:
		if !oc.hasEightDir {
			return false
		}
		oc.eightDir.enabled = enabled
		return true
	case TileMovementComponentName:
		if !oc.hasTileMove {
			return false
		}
		oc.tileMove.enabled = enabled
		return true
	case CarComponentName:
		if !oc.hasCar {
			return false
		}
		oc.car.enabled = enabled
		return true
	case DragDropComponentName:
		if !oc.hasDragDrop {
			return false
		}
		oc.dragDrop.enabled = enabled
		if !enabled && oc.dragDrop.dragging {
			s.finishDragDrop(oc)
		}
		return true
	case TurretComponentName:
		if !oc.hasTurret {
			return false
		}
		oc.turret.enabled = enabled
		return true
	case LineOfSightComponentName:
		if !oc.hasLineOfSight {
			return false
		}
		oc.lineOfSight.enabled = enabled
		return true
	case PathAgentComponentName:
		if !oc.hasPathAgent {
			return false
		}
		oc.pathAgent.enabled = enabled
		s.syncPathAgentCrowdMembership(oc.bo, &oc.pathAgent)
		return true
	default:
		return false
	}
}

func (oc *objectControllers) simulateControl(compName, action string) bool {
	act := strings.ToLower(strings.TrimSpace(action))
	switch compName {
	case PlatformComponentName:
		if !oc.hasPlatform {
			return false
		}
		switch act {
		case "left":
			oc.platform.simMask |= simLeft
		case "right":
			oc.platform.simMask |= simRight
		case "jump":
			oc.platform.simMask |= simJump
		default:
			return false
		}
		return true
	case EightDirectionComponentName:
		if !oc.hasEightDir {
			return false
		}
		switch act {
		case "left":
			oc.eightDir.simMask |= simLeft
		case "right":
			oc.eightDir.simMask |= simRight
		case "up":
			oc.eightDir.simMask |= simUp
		case "down":
			oc.eightDir.simMask |= simDown
		default:
			return false
		}
		return true
	case TileMovementComponentName:
		if !oc.hasTileMove {
			return false
		}
		switch act {
		case "left":
			oc.tileMove.simMask |= simLeft
		case "right":
			oc.tileMove.simMask |= simRight
		case "up":
			oc.tileMove.simMask |= simUp
		case "down":
			oc.tileMove.simMask |= simDown
		default:
			return false
		}
		return true
	case CarComponentName:
		if !oc.hasCar {
			return false
		}
		switch act {
		case "accelerate", "up":
			oc.car.simMask |= simUp
		case "brake", "reverse", "down":
			oc.car.simMask |= simDown
		case "steer_left", "left":
			oc.car.simMask |= simLeft
		case "steer_right", "right":
			oc.car.simMask |= simRight
		default:
			return false
		}
		return true
	default:
		return false
	}
}

func (s *BuiltScene) pathAgentMoveToOn(oc *objectControllers, x, y, z float64) bool {
	if !oc.hasPathAgent || oc.bo.isDead() || oc.bo.Doc == nil {
		return false
	}
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		return false
	}
	if oc.pathAgent.is3D {
		return s.pathAgentMoveTo3DOn(oc, math3d.Vec3{X: float32(x), Y: float32(y), Z: float32(z)})
	}
	pa := &oc.pathAgent
	pa.arrivedEmitted = false
	target := core.Point{X: core.Points(x), Y: core.Points(y)}
	agent := pa.ensureAgent(s, oc.bo)
	if agent == nil {
		pa.hasPending = true
		pa.pendingX = float32(x)
		pa.pendingY = float32(y)
		pa.unreachableEmitted = false
		return true
	}
	if !pa.unreachableEmitted || target != pa.lastUnreachableTarget || agent.MeshRevision() != pa.lastUnreachableRev {
		pa.unreachableEmitted = false
	}
	// Sync position in case the object was repositioned externally before issuing moveTo.
	wx, wy := objectWorldPos(oc.bo)
	agent.SetPosition(core.Point{X: core.Points(wx), Y: core.Points(wy)})
	pa.hasSyncedPos = true
	pa.lastSyncedX = wx
	pa.lastSyncedY = wy
	agent.SetTarget(target)
	return true
}

// Programmatic control helpers on BuiltScene.

// SetControllerEnabled enables or disables the named input-driven controller component on objectID.
func (s *BuiltScene) SetControllerEnabled(objectID, component string, enabled bool) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() {
		return false
	}
	return s.setControllerEnabledOn(oc, component, enabled)
}

// SimulateControl queues one simulated control action on objectID's named controller component for the next Step.
func (s *BuiltScene) SimulateControl(objectID, component, action string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() {
		return false
	}
	return oc.simulateControl(component, action)
}

// PathAgentMoveTo commands objectID's "path_agent" component to walk to (x, y) on BuiltScene.NavMesh2D; in a 3D scene it walks to (x, y, 0) on BuiltScene.NavMesh3D, as PathAgentMoveTo3D does.
func (s *BuiltScene) PathAgentMoveTo(objectID string, x, y float64) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPathAgent {
		return false
	}
	return s.pathAgentMoveToOn(oc, x, y, 0)
}

// PathAgentStop clears objectID's "path_agent" target.
func (s *BuiltScene) PathAgentStop(objectID string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPathAgent {
		return false
	}
	oc.pathAgent.stop()
	return true
}

// DropDrag ends an active "drag_drop" drag on objectID and emits drag_drop.dropped.
func (s *BuiltScene) DropDrag(objectID string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasDragDrop || !oc.dragDrop.dragging {
		return false
	}
	s.finishDragDrop(oc)
	return true
}

// ClearTurretTarget clears objectID's currently acquired "turret" target.
func (s *BuiltScene) ClearTurretTarget(objectID string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasTurret {
		return false
	}
	oc.turret.targetID = ""
	oc.turret.aimed = false
	return true
}

// Typed runtime state accessors on BuiltScene.

// PlatformState returns the current runtime state of objectID's "platform" controller.
func (s *BuiltScene) PlatformState(objectID string) (PlatformRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return PlatformRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPlatform {
		return PlatformRuntimeState{}, false
	}
	pr := &oc.platform
	pr.ensureController(s, oc.bo)
	var vx, vy float32
	var grounded bool
	if pr.cb != nil {
		grounded = pr.cb.Grounded
		if pr.cb.Body != nil {
			vx, vy = pr.cb.Body.VX, pr.cb.Body.VY
		}
	}
	return PlatformRuntimeState{
		Enabled:     pr.enabled,
		IsOnFloor:   grounded,
		Grounded:    grounded,
		IsMoving:    vx != 0 || vy != 0,
		VX:          vx,
		VY:          vy,
		WallSide:    pr.lastResult.WallSide,
		WallSliding: pr.lastResult.WallSliding,
		InputLocked: pr.lastResult.InputLocked,
		LastJump:    pr.lastResult.Jump,
		JumpCut:     pr.lastResult.JumpCut,
	}, true
}

// EightDirectionState returns the current runtime state of objectID's "eight_direction" controller.
func (s *BuiltScene) EightDirectionState(objectID string) (EightDirectionRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return EightDirectionRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasEightDir {
		return EightDirectionRuntimeState{}, false
	}
	ed := &oc.eightDir
	moving := ed.state.VelocityX != 0 || ed.state.VelocityY != 0
	return EightDirectionRuntimeState{
		Enabled:    ed.enabled,
		IsMoving:   moving,
		VelocityX:  ed.state.VelocityX,
		VelocityY:  ed.state.VelocityY,
		DirectionX: ed.last.DirectionX,
		DirectionY: ed.last.DirectionY,
		Angle:      ed.last.Angle,
	}, true
}

// TileMovementState returns the current runtime state of objectID's "tile_movement" controller.
func (s *BuiltScene) TileMovementState(objectID string) (TileMovementRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return TileMovementRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasTileMove {
		return TileMovementRuntimeState{}, false
	}
	tm := &oc.tileMove
	return TileMovementRuntimeState{
		Enabled:  tm.enabled,
		IsMoving: tm.moving,
		Col:      tm.col,
		Row:      tm.row,
		FacingX:  tm.facingX,
		FacingY:  tm.facingY,
		TargetX:  float32(tm.targetX),
		TargetY:  float32(tm.targetY),
		Progress: tm.progress,
	}, true
}

// CarState returns the current runtime state of objectID's "car" controller.
func (s *BuiltScene) CarState(objectID string) (CarRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return CarRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasCar {
		return CarRuntimeState{}, false
	}
	car := &oc.car
	spd := float32(math.Hypot(car.vx, car.vy))
	return CarRuntimeState{
		Enabled:   car.enabled,
		IsMoving:  spd > 0,
		VelocityX: float32(car.vx),
		VelocityY: float32(car.vy),
		Speed:     spd,
		Heading:   car.heading * 180.0 / math.Pi,
	}, true
}

// DragDropState returns the current runtime state of objectID's "drag_drop" controller.
func (s *BuiltScene) DragDropState(objectID string) (DragDropRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return DragDropRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasDragDrop {
		return DragDropRuntimeState{}, false
	}
	dd := &oc.dragDrop
	return DragDropRuntimeState{
		Enabled:     dd.enabled,
		Dragging:    dd.dragging,
		GrabOffsetX: dd.grabOffsetX,
		GrabOffsetY: dd.grabOffsetY,
	}, true
}

// TurretState returns the current runtime state of objectID's "turret" controller.
func (s *BuiltScene) TurretState(objectID string) (TurretRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return TurretRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasTurret {
		return TurretRuntimeState{}, false
	}
	tu := &oc.turret
	angle := 0.0
	if oc.bo.Doc != nil {
		_, _, wrot := objectWorldPose(oc.bo)
		angle = float64(wrot) * 180.0 / math.Pi
	}
	return TurretRuntimeState{
		Enabled:   tu.enabled,
		HasTarget: tu.targetID != "",
		TargetID:  tu.targetID,
		TargetX:   tu.targetX,
		TargetY:   tu.targetY,
		Aimed:     tu.aimed,
		Cooldown:  tu.cooldown,
		Angle:     angle,
	}, true
}

// LineOfSightState returns the current runtime state of objectID's "line_of_sight" controller.
func (s *BuiltScene) LineOfSightState(objectID string) (LineOfSightRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return LineOfSightRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasLineOfSight {
		return LineOfSightRuntimeState{}, false
	}
	los := &oc.lineOfSight
	return LineOfSightRuntimeState{
		Enabled:     los.enabled,
		HasTarget:   los.targetID != "",
		TargetID:    los.targetID,
		SeenTargets: slices.Clone(los.seenIDs),
	}, true
}

// PathAgentState returns the current runtime state of objectID's "path_agent" controller.
func (s *BuiltScene) PathAgentState(objectID string) (PathAgentRuntimeState, bool) {
	if s == nil || s.controllerByID == nil {
		return PathAgentRuntimeState{}, false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPathAgent {
		return PathAgentRuntimeState{}, false
	}
	pa := &oc.pathAgent
	if pa.is3D {
		return s.pathAgentState3D(oc), true
	}
	agent := pa.ensureAgent(s, oc.bo)
	if agent == nil {
		return PathAgentRuntimeState{
			Enabled:          pa.enabled,
			State:            pathfind.NavAgentIdle,
			HasTarget:        pa.hasPending,
			TargetX:          pa.pendingX,
			TargetY:          pa.pendingY,
			AvoidanceEnabled: pa.avoidanceEnabled,
			Stationary:       pa.stationary,
		}, true
	}
	vel := agent.Vel()
	tgt := agent.Target()
	st := agent.State()
	return PathAgentRuntimeState{
		Enabled:          pa.enabled,
		State:            st,
		IsMoving:         st == pathfind.NavAgentMoving,
		HasTarget:        agent.HasTarget(),
		TargetX:          float32(tgt.X),
		TargetY:          float32(tgt.Y),
		VelocityX:        float32(vel.X),
		VelocityY:        float32(vel.Y),
		AvoidanceEnabled: pa.avoidanceEnabled,
		Stationary:       pa.stationary,
	}, true
}

// IsOnFloor reports whether objectID's "platform" controller is currently grounded.
func (s *BuiltScene) IsOnFloor(objectID string) bool {
	st, ok := s.PlatformState(objectID)
	return ok && st.IsOnFloor
}

// IsMoving reports whether any built-in controller component on objectID is currently moving.
func (s *BuiltScene) IsMoving(objectID string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() {
		return false
	}
	if oc.hasPlatform {
		if st, ok := s.PlatformState(objectID); ok && st.IsMoving {
			return true
		}
	}
	if oc.hasEightDir && (oc.eightDir.state.VelocityX != 0 || oc.eightDir.state.VelocityY != 0) {
		return true
	}
	if oc.hasTileMove && oc.tileMove.moving {
		return true
	}
	if oc.hasCar && (oc.car.vx != 0 || oc.car.vy != 0) {
		return true
	}
	if oc.hasDragDrop && oc.dragDrop.dragging {
		return true
	}
	if oc.hasPathAgent {
		if st, ok := s.PathAgentState(objectID); ok && st.IsMoving {
			return true
		}
	}
	return false
}

// HasTarget reports whether objectID's "turret", "line_of_sight", or "path_agent" controller currently has a target.
func (s *BuiltScene) HasTarget(objectID string) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() {
		return false
	}
	if oc.hasTurret && oc.turret.targetID != "" {
		return true
	}
	if oc.hasLineOfSight && oc.lineOfSight.targetID != "" {
		return true
	}
	if oc.hasPathAgent {
		if st, ok := s.PathAgentState(objectID); ok && st.HasTarget {
			return true
		}
	}
	return false
}
