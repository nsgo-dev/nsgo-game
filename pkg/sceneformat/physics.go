package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"go.yaml.in/yaml/v3"
)

// PhysicsComponentVersion is the schema version of the built-in 2D and 3D physics components.
const PhysicsComponentVersion = 1

// Built-in physics component type names in scene YAML files.
const (
	// Body2DComponentName is the built-in 2D physics body component (static, kinematic or dynamic).
	Body2DComponentName = "body2d"
	// Collider2DComponentName is the built-in 2D collision shape component (box, circle, sprite, capsule, segment, polygon, or chain).
	Collider2DComponentName = "collider2d"
	// Trigger2DComponentName is the built-in 2D non-solid trigger sensor component (box, circle, sprite, capsule, segment, or polygon).
	Trigger2DComponentName = "trigger2d"
	// Joint2DComponentName is the built-in 2D physics joint component (revolute, distance, rope, spring, prismatic, weld, or wheel).
	Joint2DComponentName = "joint2d"
	// Body3DComponentName is the built-in 3D physics body component (static, kinematic, dynamic, or trigger).
	Body3DComponentName = "body3d"
	// Collider3DComponentName is the built-in 3D collision shape component (box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, convex, trimesh, or heightfield).
	Collider3DComponentName = "collider3d"
	// Trigger3DComponentName is the built-in 3D non-solid trigger sensor component (box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, or convex).
	Trigger3DComponentName = "trigger3d"
	// Joint3DComponentName is the built-in 3D physics joint component (hinge, ball, slider, fixed, distance, swingTwist, sixDof, gear, rackAndPinion, pulley, or path).
	Joint3DComponentName = "joint3d"
	// CollisionIgnore3DComponentName is the built-in component that turns off collision between two 3D bodies.
	CollisionIgnore3DComponentName = "collisionIgnore3d"
	// Ragdoll3DComponentName is the built-in 3D ragdoll root component placed on the root bone of a 3D object hierarchy.
	Ragdoll3DComponentName = "ragdoll3d"
	// RagdollBone3DComponentName is the built-in 3D ragdoll per-bone override and subtree exclusion component.
	RagdollBone3DComponentName = "ragdollBone3d"
)

// PhysicsMaterialResolver may optionally be implemented by an AssetResolver (such as *resource.Library)
// to load shared .physics.yaml materials named by body2d.material and body3d.material / body3d.physicsMaterial.
type PhysicsMaterialResolver interface {
	PhysicsMaterial(path string) (*resource.PhysicsMaterial, error)
}

var physicsBodyKinds = []string{"static", "kinematic", "dynamic"}
var physicsBody3DKinds = []string{"static", "kinematic", "dynamic", "trigger"}
var physicsShapes2D = []string{"box", "circle", "sprite", "capsule", "segment", "polygon", "chain"}
var physicsTriggerShapes2D = []string{"box", "circle", "sprite", "capsule", "segment", "polygon"}
var physicsShapes3D = []string{"box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", "convex", "trimesh", "heightfield"}
var physicsTriggerShapes3D = []string{"box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", "convex"}
var physicsCompoundShapes3D = []string{"box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", "convex"}
var physicsAreaModes = []string{"none", "combine", "replace", "add"}
var physicsGravityFalloffs = []string{"none", "linear", "inverse", "inverseSquare"}
var physicsRagdollModes = []string{"kinematic", "dynamic", "blended", "active"}
var physicsRagdollBoneModes = []string{"inherit", "kinematic", "dynamic", "blended", "active"}

// PhysicsComponentNames returns the names of all built-in physics component types in canonical order.
func PhysicsComponentNames() []string {
	return []string{
		Body2DComponentName,
		Collider2DComponentName,
		Trigger2DComponentName,
		Joint2DComponentName,
		Body3DComponentName,
		Collider3DComponentName,
		Trigger3DComponentName,
		Joint3DComponentName,
		CollisionIgnore3DComponentName,
		Cloth3DComponentName,
		Ragdoll3DComponentName,
		RagdollBone3DComponentName,
	}
}

// IsPhysicsComponent reports whether name is one of the built-in 2D or 3D physics component types.
func IsPhysicsComponent(name string) bool {
	switch name {
	case Body2DComponentName, Collider2DComponentName, Trigger2DComponentName, Joint2DComponentName,
		Body3DComponentName, Collider3DComponentName, Trigger3DComponentName,
		Joint3DComponentName, CollisionIgnore3DComponentName, Cloth3DComponentName,
		Ragdoll3DComponentName, RagdollBone3DComponentName:
		return true
	default:
		return false
	}
}

func isLayeredPhysicsComponent(name string) bool {
	switch name {
	case Collider2DComponentName, Trigger2DComponentName,
		Body3DComponentName, Collider3DComponentName, Trigger3DComponentName,
		Cloth3DComponentName, Ragdoll3DComponentName:
		return true
	default:
		return false
	}
}

// Body2DComponent returns the ComponentType schema for the built-in "body2d" component.
func Body2DComponent() ComponentType {
	return ComponentType{
		Name: Body2DComponentName,
		Doc:  "2D physics body: static, kinematic, or dynamic rigid body settings.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "dynamic", Enum: physicsBodyKinds, Doc: `Body motion type: "static", "kinematic", or "dynamic".`},
			{Name: "mass", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.5, Doc: "Body mass in kilograms for dynamic bodies (0 behaves as static)."},
			{Name: "gravityScale", Kind: FieldFloat, Default: 1.0, Step: 0.1, Doc: "Multiplier applied to 2D world gravity."},
			{Name: "vx", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Initial horizontal velocity in points per second."},
			{Name: "vy", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Initial vertical velocity in points per second."},
			{Name: "friction", Kind: FieldFloat, Default: 0.4, Min: Float64(0), Step: 0.05, Doc: "Coulomb friction coefficient (>= 0)."},
			{Name: "restitution", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Bounciness in [0, 1]."},
			{Name: "linearDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.05, Doc: "Linear velocity damping per second (>= 0)."},
			{Name: "angularDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.05, Doc: "Angular velocity damping per second (>= 0)."},
			{Name: "bullet", Kind: FieldBool, Default: false, Doc: "Enables continuous collision detection against dynamic, kinematic, and static bodies and tiles."},
			{Name: "surfaceVX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Constant horizontal conveyor surface velocity in points per second for static bodies."},
			{Name: "surfaceVY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Constant vertical conveyor surface velocity in points per second for static bodies."},
			{Name: "surfaceAngularVel", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Constant angular conveyor surface velocity in radians per second for static bodies."},
			{Name: "material", Kind: FieldString, Default: "", Doc: "Optional project-relative path to a shared .physics.yaml PhysicsMaterial resource."},
		},
	}
}

// Collider2DComponent returns the ComponentType schema for the built-in "collider2d" component.
func Collider2DComponent() ComponentType {
	return ComponentType{
		Name: Collider2DComponentName,
		Doc:  "2D collision shape (box, circle, sprite, capsule, segment, polygon, or chain) with named collision layer and mask.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "shape", Kind: FieldString, Default: "box", Enum: physicsShapes2D, Doc: `Collider shape: "box", "circle", "sprite" (follows the current sprite frame's baked collision polygons), "capsule", "segment", "polygon" (a closed outline through points, split into convex pieces of at most 8 vertices when it is concave or longer), or "chain" (a static polyline through points that bodies slide along without catching on its vertices).`},
			{Name: "x1", Kind: FieldFloat, Default: 0.0, Doc: "First endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "y1", Kind: FieldFloat, Default: 0.0, Doc: "First endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "x2", Kind: FieldFloat, Default: 0.0, Doc: "Second endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "y2", Kind: FieldFloat, Default: 0.0, Doc: "Second endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "points", Kind: FieldPointList, Doc: "[x, y] vertices of a polygon (at least 3, in either winding, without crossing edges) or chain (at least 2, or 3 for a loop, consecutive points distinct), relative to the object's origin plus offsetX and offsetY."},
			{Name: "loop", Kind: FieldBool, Default: false, Doc: "Closes a chain back to its first point."},
			{Name: "width", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Box width in points."},
			{Name: "height", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Box height in points."},
			{Name: "radius", Kind: FieldFloat, Default: 8.0, Min: Float64(0), Step: 1, Doc: "Circle radius in points."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal center offset from the object position."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical center offset from the object position."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this collider interacts with (empty matches all)."},
			{Name: "isTrigger", Kind: FieldBool, Default: false, Doc: "When true, acts as a non-solid trigger sensor instead of blocking movement."},
			{Name: "oneWay", Kind: FieldBool, Default: false, Doc: "Marks a static or kinematic collider as a one-way platform that blocks movement from above while allowing passage from below."},
		},
		Events: []Event{
			{Name: "enter", Doc: "Emitted when a matching body starts overlapping this trigger."},
			{Name: "stay", Doc: "Emitted each step while a matching body stays overlapping this trigger."},
			{Name: "exit", Doc: "Emitted when a matching body stops overlapping this trigger."},
		},
	}
}

// Trigger2DComponent returns the ComponentType schema for the built-in "trigger2d" component.
func Trigger2DComponent() ComponentType {
	return ComponentType{
		Name: Trigger2DComponentName,
		Doc:  "2D non-solid trigger sensor (box, circle, sprite, capsule, segment, or polygon) that fires enter, stay, and exit events.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "shape", Kind: FieldString, Default: "box", Enum: physicsTriggerShapes2D, Doc: `Trigger shape: "box", "circle", "sprite" (follows the current sprite frame's baked collision polygons), "capsule", "segment", or "polygon" (a closed outline through points, split into convex pieces of at most 8 vertices when it is concave or longer).`},
			{Name: "x1", Kind: FieldFloat, Default: 0.0, Doc: "First endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "y1", Kind: FieldFloat, Default: 0.0, Doc: "First endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "x2", Kind: FieldFloat, Default: 0.0, Doc: "Second endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "y2", Kind: FieldFloat, Default: 0.0, Doc: "Second endpoint of a capsule or segment, relative to the object's origin plus offsetX and offsetY."},
			{Name: "points", Kind: FieldPointList, Doc: "[x, y] vertices of a polygon (at least 3, in either winding, without crossing edges), relative to the object's origin plus offsetX and offsetY."},
			{Name: "width", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Box width in points."},
			{Name: "height", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Box height in points."},
			{Name: "radius", Kind: FieldFloat, Default: 8.0, Min: Float64(0), Step: 1, Doc: "Circle radius in points."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal center offset from the object position."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical center offset from the object position."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this trigger detects (empty matches all)."},
			{Name: "areaPriority", Kind: FieldInt, Default: 0, Doc: "Priority of this area volume over overlapping trigger areas."},
			{Name: "gravityMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Gravity override mode: "none", "combine", "replace", or "add".`},
			{Name: "gravityX", Kind: FieldFloat, Default: 0.0, Doc: "Directional gravity acceleration along X."},
			{Name: "gravityY", Kind: FieldFloat, Default: 0.0, Doc: "Directional gravity acceleration along Y."},
			{Name: "pointGravity", Kind: FieldBool, Default: false, Doc: "Use radial gravity toward gravityPoint instead of directional gravity."},
			{Name: "gravityPointX", Kind: FieldFloat, Default: 0.0, Doc: "Local X coordinate of the point-gravity centre."},
			{Name: "gravityPointY", Kind: FieldFloat, Default: 0.0, Doc: "Local Y coordinate of the point-gravity centre."},
			{Name: "gravityStrength", Kind: FieldFloat, Default: 0.0, Doc: "Point-gravity acceleration magnitude. Negative values repel."},
			{Name: "gravityFalloff", Kind: FieldString, Default: "none", Enum: physicsGravityFalloffs, Doc: `Point-gravity falloff: "none", "linear", "inverse", or "inverseSquare".`},
			{Name: "gravityUnitDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Reference distance for inverse falloff, or linear cutoff radius (0 uses the shape radius), in the trigger's local units: it is multiplied by the largest absolute axis scale."},
			{Name: "linearDampingMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Linear damping override mode: "none", "combine", "replace", or "add".`},
			{Name: "linearDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Linear damping coefficient in this area."},
			{Name: "angularDampingMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Angular damping override mode: "none", "combine", "replace", or "add".`},
			{Name: "angularDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Angular damping coefficient in this area."},
			{Name: "fluidDensity", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Fluid density for buoyancy in this area."},
			{Name: "fluidLinearDrag", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Linear fluid drag coefficient in this area."},
			{Name: "fluidAngularDrag", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Angular fluid drag coefficient in this area."},
			{Name: "fluidVelocityX", Kind: FieldFloat, Default: 0.0, Doc: "Fluid flow velocity along X."},
			{Name: "fluidVelocityY", Kind: FieldFloat, Default: 0.0, Doc: "Fluid flow velocity along Y."},
		},
		Events: []Event{
			{Name: "enter", Doc: "Emitted when a matching body enters this trigger."},
			{Name: "stay", Doc: "Emitted each step while a matching body stays inside this trigger."},
			{Name: "exit", Doc: "Emitted when a matching body exits this trigger."},
		},
	}
}

// Body3DComponent returns the ComponentType schema for the built-in "body3d" component.
func Body3DComponent() ComponentType {
	return ComponentType{
		Name: Body3DComponentName,
		Doc:  "3D physics body: static, kinematic, dynamic, or trigger body settings with optional layer, mask, and physics material.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "dynamic", Enum: physicsBody3DKinds, Doc: `Body motion type: "static", "kinematic", "dynamic", or "trigger".`},
			{Name: "mass", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.5, Doc: "Body mass in kilograms for dynamic bodies (0 behaves as static)."},
			{Name: "gravityScale", Kind: FieldFloat, Default: 1.0, Step: 0.1, Doc: "Multiplier applied to 3D world gravity."},
			{Name: "vx", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Initial linear velocity along X in units per second."},
			{Name: "vy", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Initial linear velocity along Y in units per second."},
			{Name: "vz", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Initial linear velocity along Z in units per second."},
			{Name: "angVx", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Initial angular velocity about X in radians per second."},
			{Name: "angVy", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Initial angular velocity about Y in radians per second."},
			{Name: "angVz", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Initial angular velocity about Z in radians per second."},
			{Name: "friction", Kind: FieldFloat, Default: 0.5, Min: Float64(0), Step: 0.05, Doc: "Coulomb friction coefficient (>= 0)."},
			{Name: "restitution", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Bounciness in [0, 1]."},
			{Name: "linearDamping", Kind: FieldFloat, Default: 0.01, Min: Float64(0), Step: 0.01, Doc: "Linear velocity damping per second (>= 0)."},
			{Name: "angularDamping", Kind: FieldFloat, Default: 0.05, Min: Float64(0), Step: 0.01, Doc: "Angular velocity damping per second (>= 0)."},
			{Name: "lockRotation", Kind: FieldBool, Default: false, Doc: "Prevents rotation impulses on dynamic bodies."},
			{Name: "lockLinearX", Kind: FieldBool, Default: false, Doc: "Locks world-space translation along the X axis on dynamic bodies."},
			{Name: "lockLinearY", Kind: FieldBool, Default: false, Doc: "Locks world-space translation along the Y axis on dynamic bodies."},
			{Name: "lockLinearZ", Kind: FieldBool, Default: false, Doc: "Locks world-space translation along the Z axis on dynamic bodies."},
			{Name: "lockAngularX", Kind: FieldBool, Default: false, Doc: "Locks world-space rotation about the X axis on dynamic bodies."},
			{Name: "lockAngularY", Kind: FieldBool, Default: false, Doc: "Locks world-space rotation about the Y axis on dynamic bodies."},
			{Name: "lockAngularZ", Kind: FieldBool, Default: false, Doc: "Locks world-space rotation about the Z axis on dynamic bodies."},
			{Name: "bullet", Kind: FieldBool, Default: false, Doc: "Enables continuous collision detection against dynamic as well as static bodies."},
			{Name: "allowSleep", Kind: FieldBool, Default: true, Doc: "Allows a resting dynamic body and its island to fall asleep (set false to keep it awake)."},
			{Name: "surfaceVelX", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Virtual world-space conveyor surface velocity along X in units per second."},
			{Name: "surfaceVelY", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Virtual world-space conveyor surface velocity along Y in units per second."},
			{Name: "surfaceVelZ", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Virtual world-space conveyor surface velocity along Z in units per second."},
			{Name: "surfaceAngVx", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Virtual world-space conveyor angular surface velocity about X in radians per second."},
			{Name: "surfaceAngVy", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Virtual world-space conveyor angular surface velocity about Y in radians per second."},
			{Name: "surfaceAngVz", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Virtual world-space conveyor angular surface velocity about Z in radians per second."},
			{Name: "centerOfMass", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Dynamic body centre of mass [x, y, z] in this object's local space, scaled with the object; omitted or [0, 0, 0] derives it from the colliders."},
			{Name: "inertia", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Dynamic body principal moments of inertia [x, y, z] in kg*m^2 about the centre of mass, each > 0; omitted or [0, 0, 0] derives them from the colliders at uniform density."},
			{Name: "inertiaRotation", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Rotation [rx, ry, rz] in radians (Rz * Ry * Rx) of the inertia principal axes in this object's local space; a non-zero rotation needs inertia."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty falls back to collider3d.layer or all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this body interacts with (empty falls back to collider3d.mask or all)."},
			{Name: "material", Kind: FieldString, Default: "", Doc: "Optional project-relative path to a shared .physics.yaml PhysicsMaterial resource."},
			{Name: "physicsMaterial", Kind: FieldString, Default: "", Doc: "Optional project-relative path to a shared .physics.yaml PhysicsMaterial resource."},
			{Name: "modelColliders", Kind: FieldBool, Default: true, Doc: "When the object has no collider3d and its model has glTF collider nodes (such as -convcolonly), build the body's shape from those nodes. Collider nodes under a skin joint instead become hitboxes that follow the joint (scenemodel.BuildPhysics), whether or not the object has a collider3d. false keeps the default box and makes no hitboxes."},
		},
		Events: []Event{
			{Name: "enter", Doc: "Emitted when kind is trigger and a matching body starts overlapping this body."},
			{Name: "stay", Doc: "Emitted each step while kind is trigger and a matching body stays overlapping this body."},
			{Name: "exit", Doc: "Emitted when kind is trigger and a matching body stops overlapping this body."},
		},
	}
}

// Collider3DComponent returns the ComponentType schema for the built-in "collider3d" component.
func Collider3DComponent() ComponentType {
	return ComponentType{
		Name: Collider3DComponentName,
		Doc:  "3D collision shape (box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, convex, trimesh, or heightfield) with local offset, rotation, layer, and mask.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "shape", Kind: FieldString, Default: "box", Enum: physicsShapes3D, Doc: `Collider shape: "box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", "convex", "trimesh", or "heightfield".`},
			{Name: "width", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along X."},
			{Name: "height", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Y, or total capsule, cylinder, taperedCapsule, taperedCylinder, or cone height."},
			{Name: "depth", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Z."},
			{Name: "radius", Kind: FieldFloat, Default: 0.5, Min: Float64(0), Step: 0.1, Doc: "Sphere, capsule, cylinder, or cone base radius, or bottom (-Y) radius for taperedCapsule and taperedCylinder."},
			{Name: "topRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Top (+Y) radius for taperedCapsule and taperedCylinder (0 produces a pointed apex)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local X center offset."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Y center offset."},
			{Name: "offsetZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Z center offset."},
			{Name: "rotX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local X rotation in radians."},
			{Name: "rotY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Y rotation in radians."},
			{Name: "rotZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Z rotation in radians."},
			{Name: "terrain", Kind: FieldString, Default: "", Doc: "Project-relative path to a *.terrain.yaml file for heightfield colliders."},
			{Name: "maxVertices", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxHullVertices), Step: 8, Doc: "Maximum vertex count for convex hull colliders (0 uses physics3d.DefaultHullVertices)."},
			{Name: "decompose", Kind: FieldBool, Default: false, Doc: "When true on a convex collider, automatically decomposes concave mesh geometry into a compound of convex hulls."},
			{Name: "maxHulls", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeHulls), Step: 4, Doc: "Maximum convex hull count when decompose is true (0 uses physics3d.DefaultDecomposeMaxHulls)."},
			{Name: "concavity", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.005, Doc: "Normalized concavity threshold when decompose is true (0 uses physics3d.DefaultDecomposeConcavity)."},
			{Name: "resolution", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeResolution), Step: 4, Doc: "Voxel grid resolution along the mesh's longest axis when decompose is true (0 uses physics3d.DefaultDecomposeResolution)."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this collider interacts with (empty matches all)."},
			{Name: "isTrigger", Kind: FieldBool, Default: false, Doc: "When true, acts as a non-solid trigger sensor instead of blocking movement."},
			{Name: "shapes", Kind: FieldColliderShapes3D, Doc: "Several box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, or convex shapes making one compound collider; when set, shape and its size fields are ignored, and offset and rotation place the whole compound."},
		},
		Events: []Event{
			{Name: "enter", Doc: "Emitted when a matching body starts overlapping this trigger."},
			{Name: "stay", Doc: "Emitted each step while a matching body stays overlapping this trigger."},
			{Name: "exit", Doc: "Emitted when a matching body stops overlapping this trigger."},
		},
	}
}

// colliderShape3DType is the schema of one entry of collider3d.shapes.
func colliderShape3DType() ComponentType {
	return ComponentType{
		Name: "collider3d shape",
		Doc:  "One shape of a compound 3D collider: box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, or convex, with a local offset and rotation.",
		Fields: []Field{
			{Name: "shape", Kind: FieldString, Default: "box", Enum: physicsCompoundShapes3D, Doc: `Shape: "box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", or "convex".`},
			{Name: "width", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along X."},
			{Name: "height", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Y, or total capsule, cylinder, taperedCapsule, taperedCylinder, or cone height."},
			{Name: "depth", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Z."},
			{Name: "radius", Kind: FieldFloat, Default: 0.5, Min: Float64(0), Step: 0.1, Doc: "Sphere, capsule, cylinder, or cone base radius, or bottom (-Y) radius for taperedCapsule and taperedCylinder."},
			{Name: "topRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Top (+Y) radius for taperedCapsule and taperedCylinder (0 produces a pointed apex)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local X center offset."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Y center offset."},
			{Name: "offsetZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Z center offset."},
			{Name: "rotX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local X rotation in radians."},
			{Name: "rotY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Y rotation in radians."},
			{Name: "rotZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Z rotation in radians."},
			{Name: "node", Kind: FieldString, Default: "", Doc: "For a convex shape, the glTF node of the object's model whose mesh is hulled, where the model places it; empty hulls the whole model or mesh."},
			{Name: "maxVertices", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxHullVertices), Step: 8, Doc: "Maximum vertex count for a convex hull (0 uses physics3d.DefaultHullVertices)."},
			{Name: "decompose", Kind: FieldBool, Default: false, Doc: "When true on a convex shape, automatically decomposes concave mesh geometry into a compound of convex hulls."},
			{Name: "maxHulls", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeHulls), Step: 4, Doc: "Maximum convex hull count when decompose is true (0 uses physics3d.DefaultDecomposeMaxHulls)."},
			{Name: "concavity", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.005, Doc: "Normalized concavity threshold when decompose is true (0 uses physics3d.DefaultDecomposeConcavity)."},
			{Name: "resolution", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeResolution), Step: 4, Doc: "Voxel grid resolution along the mesh's longest axis when decompose is true (0 uses physics3d.DefaultDecomposeResolution)."},
			{Name: "isTrigger", Kind: FieldBool, Default: false, Doc: "When true, this shape is a non-solid sensor that adds no mass."},
		},
	}
}

var (
	colliderShape3DOnce sync.Once
	colliderShape3DReg  *ComponentRegistry
)

// ParseColliderShapes3D checks a raw collider3d.shapes value and returns each shape with every field, defaults filled in.
func ParseColliderShapes3D(v any) ([]map[string]any, error) {
	shapes, msg := checkColliderShapes3D(v)
	if msg != "" {
		return nil, errors.New("sceneformat: collider3d shapes: " + msg)
	}
	return shapes, nil
}

// checkColliderShapes3D checks a collider3d.shapes value and returns each entry resolved with its defaults.
func checkColliderShapes3D(v any) ([]map[string]any, string) {
	if v == nil {
		return nil, ""
	}
	colliderShape3DOnce.Do(func() {
		colliderShape3DReg = NewComponentRegistry()
		if err := colliderShape3DReg.Register(colliderShape3DType()); err != nil {
			panic(err)
		}
	})
	var elems []any
	switch xs := v.(type) {
	case []any:
		elems = xs
	case []map[string]any:
		elems = make([]any, len(xs))
		for i, x := range xs {
			elems[i] = x
		}
	default:
		return nil, "want a list of shape mappings, got " + describeValue(v)
	}
	out := make([]map[string]any, len(elems))
	for i, elem := range elems {
		m, ok := elem.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("shape %d must be a mapping, got %s", i, describeValue(elem))
		}
		resolved, err := colliderShape3DReg.Resolve("collider3d shape", m)
		if err != nil {
			var ce *ComponentError
			if errors.As(err, &ce) {
				if ce.Field != "" {
					return nil, fmt.Sprintf("shape %d field %q: %s", i, ce.Field, ce.Msg)
				}
				return nil, fmt.Sprintf("shape %d: %s", i, ce.Msg)
			}
			return nil, fmt.Sprintf("shape %d: %v", i, err)
		}
		if resolved["node"].(string) != "" && resolved["shape"].(string) != "convex" {
			return nil, fmt.Sprintf("shape %d field \"node\": only a convex shape hulls a model node", i)
		}
		if field, msg := validateShape3DFields(resolved); field != "" {
			return nil, fmt.Sprintf("shape %d field %q: %s", i, field, msg)
		}
		out[i] = resolved
	}
	return out, ""
}

// validateShape3DFields rejects shape-specific collider3d / trigger3d field
// combinations (such as topRadius on non-tapered shapes or decomposition
// parameters on non-convex shapes).
func validateShape3DFields(resolved map[string]any) (field, msg string) {
	if entries, _ := resolved["shapes"].([]map[string]any); len(entries) > 0 {
		return "", ""
	}
	shape, _ := resolved["shape"].(string)
	if topRadius, _ := resolved["topRadius"].(float64); topRadius != 0 {
		if shape == "cone" {
			return "topRadius", "topRadius is not valid on cone shape; use taperedCylinder for a frustum with a non-zero top radius"
		}
		if shape != "taperedCapsule" && shape != "taperedCylinder" {
			return "topRadius", fmt.Sprintf("topRadius is only valid on taperedCapsule and taperedCylinder shapes, not %q", shape)
		}
	}
	if shape != "convex" {
		if decompose, _ := resolved["decompose"].(bool); decompose {
			return "decompose", fmt.Sprintf("decompose is only valid on convex shape, not %q", shape)
		}
		if maxHulls, _ := resolved["maxHulls"].(int); maxHulls > 0 {
			return "maxHulls", fmt.Sprintf("maxHulls is only valid on convex shape, not %q", shape)
		}
		if concavity, _ := resolved["concavity"].(float64); concavity > 0 {
			return "concavity", fmt.Sprintf("concavity is only valid on convex shape, not %q", shape)
		}
		if resolution, _ := resolved["resolution"].(int); resolution > 0 {
			return "resolution", fmt.Sprintf("resolution is only valid on convex shape, not %q", shape)
		}
	}
	return "", ""
}

// Trigger3DComponent returns the ComponentType schema for the built-in "trigger3d" component.
func Trigger3DComponent() ComponentType {
	return ComponentType{
		Name: Trigger3DComponentName,
		Doc:  "3D non-solid trigger sensor (box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, or convex) that fires enter, stay, and exit events.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "shape", Kind: FieldString, Default: "box", Enum: physicsTriggerShapes3D, Doc: `Trigger shape: "box", "sphere", "capsule", "cylinder", "taperedCapsule", "taperedCylinder", "cone", or "convex".`},
			{Name: "width", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along X."},
			{Name: "height", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Y, or total capsule, cylinder, taperedCapsule, taperedCylinder, or cone height."},
			{Name: "depth", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.25, Doc: "Box extent along Z."},
			{Name: "radius", Kind: FieldFloat, Default: 0.5, Min: Float64(0), Step: 0.1, Doc: "Sphere, capsule, cylinder, or cone base radius, or bottom (-Y) radius for taperedCapsule and taperedCylinder."},
			{Name: "topRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Top (+Y) radius for taperedCapsule and taperedCylinder (0 produces a pointed apex)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local X center offset."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Y center offset."},
			{Name: "offsetZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Local Z center offset."},
			{Name: "rotX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local X rotation in radians."},
			{Name: "rotY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Y rotation in radians."},
			{Name: "rotZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local Z rotation in radians."},
			{Name: "maxVertices", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxHullVertices), Step: 8, Doc: "Maximum vertex count for convex hull triggers (0 uses physics3d.DefaultHullVertices)."},
			{Name: "decompose", Kind: FieldBool, Default: false, Doc: "When true on a convex trigger, automatically decomposes concave mesh geometry into a compound of convex hulls."},
			{Name: "maxHulls", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeHulls), Step: 4, Doc: "Maximum convex hull count when decompose is true (0 uses physics3d.DefaultDecomposeMaxHulls)."},
			{Name: "concavity", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.005, Doc: "Normalized concavity threshold when decompose is true (0 uses physics3d.DefaultDecomposeConcavity)."},
			{Name: "resolution", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(physics3d.MaxDecomposeResolution), Step: 4, Doc: "Voxel grid resolution along the mesh's longest axis when decompose is true (0 uses physics3d.DefaultDecomposeResolution)."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this trigger detects (empty matches all)."},
			{Name: "areaPriority", Kind: FieldInt, Default: 0, Doc: "Priority of this area volume over overlapping trigger areas."},
			{Name: "gravityMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Gravity override mode: "none", "combine", "replace", or "add".`},
			{Name: "gravityX", Kind: FieldFloat, Default: 0.0, Doc: "Directional gravity acceleration along X."},
			{Name: "gravityY", Kind: FieldFloat, Default: 0.0, Doc: "Directional gravity acceleration along Y."},
			{Name: "gravityZ", Kind: FieldFloat, Default: 0.0, Doc: "Directional gravity acceleration along Z."},
			{Name: "pointGravity", Kind: FieldBool, Default: false, Doc: "Use radial gravity toward gravityPoint instead of directional gravity."},
			{Name: "gravityPointX", Kind: FieldFloat, Default: 0.0, Doc: "Local X coordinate of the point-gravity centre."},
			{Name: "gravityPointY", Kind: FieldFloat, Default: 0.0, Doc: "Local Y coordinate of the point-gravity centre."},
			{Name: "gravityPointZ", Kind: FieldFloat, Default: 0.0, Doc: "Local Z coordinate of the point-gravity centre."},
			{Name: "gravityStrength", Kind: FieldFloat, Default: 0.0, Doc: "Point-gravity acceleration magnitude. Negative values repel."},
			{Name: "gravityFalloff", Kind: FieldString, Default: "none", Enum: physicsGravityFalloffs, Doc: `Point-gravity falloff: "none", "linear", "inverse", or "inverseSquare".`},
			{Name: "gravityUnitDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Reference distance for inverse falloff, or linear cutoff radius (0 uses the shape radius), in the trigger's local units: it is multiplied by the largest absolute axis scale."},
			{Name: "linearDampingMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Linear damping override mode: "none", "combine", "replace", or "add".`},
			{Name: "linearDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Linear damping coefficient in this area."},
			{Name: "angularDampingMode", Kind: FieldString, Default: "none", Enum: physicsAreaModes, Doc: `Angular damping override mode: "none", "combine", "replace", or "add".`},
			{Name: "angularDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Angular damping coefficient in this area."},
			{Name: "fluidDensity", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Fluid density for buoyancy in this area."},
			{Name: "fluidLinearDrag", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Linear fluid drag coefficient in this area."},
			{Name: "fluidAngularDrag", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Doc: "Angular fluid drag coefficient in this area."},
			{Name: "fluidVelocityX", Kind: FieldFloat, Default: 0.0, Doc: "Fluid flow velocity along X."},
			{Name: "fluidVelocityY", Kind: FieldFloat, Default: 0.0, Doc: "Fluid flow velocity along Y."},
			{Name: "fluidVelocityZ", Kind: FieldFloat, Default: 0.0, Doc: "Fluid flow velocity along Z."},
		},
		Events: []Event{
			{Name: "enter", Doc: "Emitted when a matching body enters this trigger."},
			{Name: "stay", Doc: "Emitted each step while a matching body stays inside this trigger."},
			{Name: "exit", Doc: "Emitted when a matching body exits this trigger."},
		},
	}
}

// Ragdoll3DComponent returns the ComponentType schema for the built-in "ragdoll3d" component.
func Ragdoll3DComponent() ComponentType {
	return ComponentType{
		Name: Ragdoll3DComponentName,
		Doc:  "3D ragdoll root placed on the root bone of a 3D object hierarchy whose descendants become simulated bones.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "mode", Kind: FieldString, Default: "dynamic", Enum: physicsRagdollModes, Doc: `Initial ragdoll simulation mode: "kinematic", "dynamic" (default), "blended", or "active".`},
			{Name: "mass", Kind: FieldFloat, Default: DefaultRagdoll3DMass, Min: Float64(0), Step: 1.0, Doc: "Total ragdoll mass in kilograms, split across bones by bone length (default 60)."},
			{Name: "radius", Kind: FieldFloat, Default: DefaultRagdoll3DRadius, Min: Float64(0), Step: 0.01, Doc: "Default capsule radius in meters for bones without a per-bone override (default 0.08)."},
			{Name: "swingLimit", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(math.Pi), Step: 0.05, Doc: "Default symmetric joint swing limit in radians (0 or unset means unlimited)."},
			{Name: "twistLimit", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(math.Pi), Step: 0.05, Doc: "Default symmetric joint twist half-angle limit in radians (0 or unset means unlimited)."},
			{Name: "driveStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 5.0, Doc: "Default active-ragdoll angular PD spring stiffness in N*m/rad (0 uses physics3d.DefaultRagdollDriveStiffness)."},
			{Name: "driveDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Default active-ragdoll angular PD damping in N*m*s/rad (0 uses physics3d.DefaultRagdollDriveDamping)."},
			{Name: "driveMaxTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 5.0, Doc: "Default active-ragdoll maximum drive torque in N*m (0 means unlimited)."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this ragdoll interacts with (empty matches all)."},
		},
	}
}

// RagdollBone3DComponent returns the ComponentType schema for the built-in "ragdollBone3d" component.
func RagdollBone3DComponent() ComponentType {
	return ComponentType{
		Name: RagdollBone3DComponentName,
		Doc:  "Optional per-bone override, partial-simulation group/mode, angular drive profile, or subtree exclusion inside a ragdoll3d hierarchy.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "mode", Kind: FieldString, Default: "inherit", Enum: physicsRagdollBoneModes, Doc: `Optional per-bone mode override: "inherit" (default, uses ragdoll3d.mode), "kinematic", "dynamic", "blended", or "active".`},
			{Name: "group", Kind: FieldString, Default: "", Doc: "Optional partial-body simulation group name (for example upper_body, left_arm, legs) controlled via physics3d.Ragdoll.SetGroupMode."},
			{Name: "radius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.01, Doc: "Optional capsule radius override in meters (0 inherits ragdoll3d.radius)."},
			{Name: "length", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.05, Doc: "Optional bone length override in meters (0 defaults to distance to first child bone, or 0.25 for a leaf)."},
			{Name: "mass", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Optional explicit bone mass override in kilograms (0 splits the remaining ragdoll mass by length)."},
			{Name: "swingLimit", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(math.Pi), Step: 0.05, Doc: "Optional symmetric joint swing limit override in radians (0 or unset inherits ragdoll3d unless explicitly set to 0)."},
			{Name: "twistLimit", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(math.Pi), Step: 0.05, Doc: "Optional symmetric joint twist half-angle limit override in radians (0 or unset inherits ragdoll3d unless explicitly set to 0)."},
			{Name: "hingeAxis", Kind: FieldVec3, Doc: "Optional local hinge axis [x, y, z]; when non-zero, connects this bone with a HingeJoint instead of a SwingTwistJoint."},
			{Name: "driveStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 5.0, Doc: "Optional active-ragdoll angular PD spring stiffness override in N*m/rad (0 inherits ragdoll3d.driveStiffness)."},
			{Name: "driveDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Optional active-ragdoll angular PD damping override in N*m*s/rad (0 inherits ragdoll3d.driveDamping)."},
			{Name: "driveMaxTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 5.0, Doc: "Optional active-ragdoll maximum drive torque override in N*m (0 inherits ragdoll3d.driveMaxTorque)."},
			{Name: "exclude", Kind: FieldBool, Default: false, Doc: "When true, excludes this object and its entire subtree from the ragdoll skeleton."},
		},
	}
}

// RegisterPhysicsComponents registers all built-in 2D and 3D physics component types (including joint2d, joint3d, collisionIgnore3d, cloth3d, ragdoll3d and ragdollBone3d) on reg.
func RegisterPhysicsComponents(reg *ComponentRegistry) error {
	for _, ct := range []ComponentType{
		Body2DComponent(),
		Collider2DComponent(),
		Trigger2DComponent(),
		Joint2DComponent(),
		Body3DComponent(),
		Collider3DComponent(),
		Trigger3DComponent(),
		Joint3DComponent(),
		CollisionIgnore3DComponent(),
		Cloth3DComponent(),
		Ragdoll3DComponent(),
		RagdollBone3DComponent(),
	} {
		if err := reg.Register(ct); err != nil {
			return err
		}
	}
	return nil
}

// PhysicsComponentRegistry returns a new ComponentRegistry pre-populated with all built-in 2D and 3D physics components.
func PhysicsComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterPhysicsComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinPhysicsOnce sync.Once
	builtinPhysicsReg  *ComponentRegistry
)

func getBuiltinPhysicsReg() *ComponentRegistry {
	builtinPhysicsOnce.Do(func() {
		builtinPhysicsReg = PhysicsComponentRegistry()
	})
	return builtinPhysicsReg
}

// PhysicsLayerDef maps one human-readable collision layer name to a bit index in [0, 31].
type PhysicsLayerDef struct {
	Name string
	Bit  int
}

// PhysicsLayerTable resolves human-readable collision layer names (such as "player", "walls", "coins")
// to 32-bit layer bitmasks used by physics and physics3d.
type PhysicsLayerTable struct {
	bits  map[string]uint
	names []string
}

// NewPhysicsLayerTable builds a validated collision layer table from defs.
// It refuses empty names, duplicate names, bits outside [0, 31], and duplicate bit indices.
func NewPhysicsLayerTable(defs []PhysicsLayerDef) (*PhysicsLayerTable, error) {
	bits := make(map[string]uint, len(defs))
	usedBits := make(map[int]string, len(defs))
	names := make([]string, 0, len(defs))
	for i, d := range defs {
		if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Name) != d.Name {
			return nil, fmt.Errorf("sceneformat: physics layer %d has invalid name %q", i, d.Name)
		}
		if _, dup := bits[d.Name]; dup {
			return nil, fmt.Errorf("sceneformat: duplicate physics layer %q", d.Name)
		}
		if d.Bit < 0 || d.Bit > 31 {
			return nil, fmt.Errorf("sceneformat: physics layer %q bit %d must be in [0, 31]", d.Name, d.Bit)
		}
		if prev, dup := usedBits[d.Bit]; dup {
			return nil, fmt.Errorf("sceneformat: physics layer %q reuses bit %d (already assigned to %q)", d.Name, d.Bit, prev)
		}
		bits[d.Name] = uint(d.Bit)
		usedBits[d.Bit] = d.Name
		names = append(names, d.Name)
	}
	slices.Sort(names)
	return &PhysicsLayerTable{bits: bits, names: names}, nil
}

// MustPhysicsLayerTable is NewPhysicsLayerTable for tests and setup code; it panics on error.
func MustPhysicsLayerTable(defs []PhysicsLayerDef) *PhysicsLayerTable {
	t, err := NewPhysicsLayerTable(defs)
	if err != nil {
		panic(err)
	}
	return t
}

// Bit returns the bit index in [0, 31] assigned to name and whether name is declared.
func (t *PhysicsLayerTable) Bit(name string) (uint, bool) {
	if t == nil {
		return 0, false
	}
	b, ok := t.bits[name]
	return b, ok
}

// Names returns all declared layer names in ascending order.
func (t *PhysicsLayerTable) Names() []string {
	if t == nil {
		return nil
	}
	return slices.Clone(t.names)
}

func (t *PhysicsLayerTable) expectedList() string {
	if t == nil || len(t.names) == 0 {
		return "a layer declared under physics.layers in game.yaml"
	}
	return "one of " + strings.Join(t.names, ", ")
}

// Mask2D resolves names into a 2D physics.LayerMask. Empty names returns 0 (which defaults to LayerAll).
func (t *PhysicsLayerTable) Mask2D(names ...string) (physics.LayerMask, error) {
	var mask physics.LayerMask
	for _, n := range names {
		if n == "" {
			continue
		}
		bit, ok := t.Bit(n)
		if !ok {
			return 0, fmt.Errorf("unknown physics layer %q (expected %s)", n, t.expectedList())
		}
		mask |= physics.LayerBit(bit)
	}
	return mask, nil
}

// Mask3D resolves names into a 3D physics3d.LayerMask. Empty names returns 0 (which defaults to LayerAll).
func (t *PhysicsLayerTable) Mask3D(names ...string) (physics3d.LayerMask, error) {
	var mask physics3d.LayerMask
	for _, n := range names {
		if n == "" {
			continue
		}
		bit, ok := t.Bit(n)
		if !ok {
			return 0, fmt.Errorf("unknown physics layer %q (expected %s)", n, t.expectedList())
		}
		mask |= physics3d.LayerBit(bit)
	}
	return mask, nil
}

const fixPhysicsLayer = "check the layer name spelling or declare it under physics.layers in game.yaml"

func unknownLayerErr(line, col int, field, objID, compName, layerName string, inMask bool, layers *PhysicsLayerTable) *loaderr.Error {
	problem := fmt.Sprintf("sceneformat: object %q component %q: unknown physics layer %q", objID, compName, layerName)
	if inMask {
		problem = fmt.Sprintf("sceneformat: object %q component %q: unknown physics layer %q in mask", objID, compName, layerName)
	}
	return &loaderr.Error{
		Line:     line,
		Column:   col,
		Field:    field,
		Problem:  problem,
		Expected: layers.expectedList(),
		Fix:      fixPhysicsLayer,
	}
}

// ValidatePhysicsLayers checks every named collision layer and mask in built-in physics components of doc
// against layers. Unknown or misspelled layer names return a *loaderr.Error naming the field path.
// Prefer ParseWith with ParseOptions.PhysicsLayers when loading files so errors also carry exact 1-based line and column numbers.
func ValidatePhysicsLayers(doc *SceneDoc, layers *PhysicsLayerTable) error {
	if doc == nil || layers == nil {
		return nil
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			if len(doc.Overrides[id].Components) == 0 {
				continue
			}
			if err := validateComponentsPhysicsLayers(doc.Overrides[id].Components, id, loaderr.Path("overrides", id, "components"), layers); err != nil {
				return err
			}
		}
	}
	for li := range doc.Layers {
		if len(doc.Layers[li].Objects) == 0 {
			continue
		}
		if err := validateObjectsPhysicsLayersFast(doc.Layers[li].Objects, li, nil, layers); err != nil {
			return err
		}
	}
	return nil
}

func validateObjectsPhysicsLayersFast(objs []ObjectDoc, layerIdx int, objPath []int, layers *PhysicsLayerTable) error {
	for oi := range objs {
		o := &objs[oi]
		if len(o.Components) > 0 && !componentsPhysicsLayersValid(o.Components, layers) {
			op := buildObjectLoaderrPath(layerIdx, objPath, oi)
			return validateComponentsPhysicsLayers(o.Components, o.ID, loaderr.Join(op, "components"), layers)
		}
		if len(o.Overrides) > 0 {
			for _, ov := range o.Overrides {
				if len(ov.Components) > 0 && !componentsPhysicsLayersValid(ov.Components, layers) {
					op := buildObjectLoaderrPath(layerIdx, objPath, oi)
					for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
						if err := validateComponentsPhysicsLayers(o.Overrides[id].Components, o.ID+"/"+id, loaderr.Join(op, "overrides", id, "components"), layers); err != nil {
							return err
						}
					}
					break
				}
			}
		}
		if len(o.Children) > 0 {
			if err := validateObjectsPhysicsLayersFast(o.Children, layerIdx, append(objPath, oi), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func buildObjectLoaderrPath(layerIdx int, parentPath []int, objIdx int) string {
	p := loaderr.Path("layers", layerIdx, "objects")
	for _, idx := range parentPath {
		p = loaderr.Join(p, idx, "children")
	}
	return loaderr.Join(p, objIdx)
}

func validateObjectsPhysicsLayers(objs []ObjectDoc, base string, layers *PhysicsLayerTable) error {
	for oi := range objs {
		o := &objs[oi]
		if len(o.Components) > 0 && !componentsPhysicsLayersValid(o.Components, layers) {
			op := loaderr.Join(base, oi)
			return validateComponentsPhysicsLayers(o.Components, o.ID, loaderr.Join(op, "components"), layers)
		}
		if len(o.Overrides) > 0 {
			for _, ov := range o.Overrides {
				if len(ov.Components) > 0 && !componentsPhysicsLayersValid(ov.Components, layers) {
					op := loaderr.Join(base, oi)
					for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
						if err := validateComponentsPhysicsLayers(o.Overrides[id].Components, o.ID+"/"+id, loaderr.Join(op, "overrides", id, "components"), layers); err != nil {
							return err
						}
					}
					break
				}
			}
		}
		if len(o.Children) > 0 {
			op := loaderr.Join(base, oi)
			if err := validateObjectsPhysicsLayers(o.Children, loaderr.Join(op, "children"), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func componentsPhysicsLayersValid(comps map[string]any, layers *PhysicsLayerTable) bool {
	for name, raw := range comps {
		if !isLayeredPhysicsComponent(name) {
			continue
		}
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if rawLayer, has := m["layer"]; has {
			if s, ok := rawLayer.(string); ok && s != "" {
				if _, ok := layers.Bit(s); !ok {
					return false
				}
			}
		}
		if rawMask, has := m["mask"]; has {
			switch xs := rawMask.(type) {
			case []string:
				for _, s := range xs {
					if s == "" {
						continue
					}
					if _, ok := layers.Bit(s); !ok {
						return false
					}
				}
			case []any:
				for _, elem := range xs {
					if s, ok := elem.(string); ok && s != "" {
						if _, ok := layers.Bit(s); !ok {
							return false
						}
					}
				}
			}
		}
	}
	return true
}

func validateComponentsPhysicsLayers(comps map[string]any, objID, base string, layers *PhysicsLayerTable) error {
	if len(comps) == 0 {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(comps)) {
		if !isLayeredPhysicsComponent(name) {
			continue
		}
		m, ok := comps[name].(map[string]any)
		if !ok {
			continue
		}
		if rawLayer, has := m["layer"]; has {
			if s, ok := rawLayer.(string); ok && s != "" {
				if _, ok := layers.Bit(s); !ok {
					return unknownLayerErr(0, 0, loaderr.Join(base, name, "layer"), objID, name, s, false, layers)
				}
			}
		}
		if rawMask, has := m["mask"]; has {
			switch xs := rawMask.(type) {
			case []string:
				for i, s := range xs {
					if s == "" {
						continue
					}
					if _, ok := layers.Bit(s); !ok {
						return unknownLayerErr(0, 0, loaderr.Join(base, name, "mask", i), objID, name, s, true, layers)
					}
				}
			case []any:
				for i, elem := range xs {
					if s, ok := elem.(string); ok && s != "" {
						if _, ok := layers.Bit(s); !ok {
							return unknownLayerErr(0, 0, loaderr.Join(base, name, "mask", i), objID, name, s, true, layers)
						}
					}
				}
			}
		}
	}
	return nil
}

// checkPhysicsLayerNodes walks the YAML AST alongside doc so an unknown physics layer name
// reports the exact 1-based line and column of the offending YAML value node.
func checkPhysicsLayerNodes(root *yaml.Node, doc *SceneDoc, layers *PhysicsLayerTable) error {
	n := resolveAlias(root)
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = resolveAlias(n.Content[0])
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	if ovs := mappingValue(n, "overrides"); ovs != nil && ovs.Kind == yaml.MappingNode {
		if err := checkOverridesPhysicsLayerNodes(ovs, doc.Overrides, "", "overrides", layers); err != nil {
			return err
		}
	}
	layersNode := mappingValue(n, "layers")
	if layersNode == nil || layersNode.Kind != yaml.SequenceNode {
		return nil
	}
	for li, ln := range layersNode.Content {
		if li >= len(doc.Layers) {
			break
		}
		if err := checkObjectsPhysicsLayerNodes(mappingValue(resolveAlias(ln), "objects"), doc.Layers[li].Objects, loaderr.Path("layers", li, "objects"), layers); err != nil {
			return err
		}
	}
	return nil
}

func checkOverridesPhysicsLayerNodes(ovsNode *yaml.Node, ovs map[string]ObjectOverride, prefix, base string, layers *PhysicsLayerTable) error {
	for i := 0; i+1 < len(ovsNode.Content); i += 2 {
		k, v := ovsNode.Content[i], resolveAlias(ovsNode.Content[i+1])
		if k.Tag == "!!merge" {
			continue
		}
		id := k.Value
		ov, ok := ovs[id]
		if !ok {
			continue
		}
		fullID := id
		if prefix != "" {
			fullID = prefix + "/" + id
		}
		if comps := mappingValue(v, "components"); comps != nil && comps.Kind == yaml.MappingNode {
			if err := checkComponentMapPhysicsLayerNodes(comps, ov.Components, fullID, loaderr.Join(base, id, "components"), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkObjectsPhysicsLayerNodes(seq *yaml.Node, objs []ObjectDoc, base string, layers *PhysicsLayerTable) error {
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	for oi, on := range seq.Content {
		if oi >= len(objs) {
			break
		}
		obj := &objs[oi]
		on = resolveAlias(on)
		op := loaderr.Join(base, oi)
		if comps := mappingValue(on, "components"); comps != nil && comps.Kind == yaml.MappingNode {
			if err := checkComponentMapPhysicsLayerNodes(comps, obj.Components, obj.ID, loaderr.Join(op, "components"), layers); err != nil {
				return err
			}
		}
		if ovs := mappingValue(on, "overrides"); ovs != nil && ovs.Kind == yaml.MappingNode {
			if err := checkOverridesPhysicsLayerNodes(ovs, obj.Overrides, obj.ID, loaderr.Join(op, "overrides"), layers); err != nil {
				return err
			}
		}
		if err := checkObjectsPhysicsLayerNodes(mappingValue(on, "children"), obj.Children, loaderr.Join(op, "children"), layers); err != nil {
			return err
		}
	}
	return nil
}

func checkComponentMapPhysicsLayerNodes(compsNode *yaml.Node, comps map[string]any, objID, base string, layers *PhysicsLayerTable) error {
	for i := 0; i+1 < len(compsNode.Content); i += 2 {
		k, v := compsNode.Content[i], resolveAlias(compsNode.Content[i+1])
		if k.Tag == "!!merge" {
			continue
		}
		name := k.Value
		if !isLayeredPhysicsComponent(name) || v == nil || v.Kind != yaml.MappingNode {
			continue
		}
		m, ok := comps[name].(map[string]any)
		if !ok {
			continue
		}
		for j := 0; j+1 < len(v.Content); j += 2 {
			fk, fv := v.Content[j], resolveAlias(v.Content[j+1])
			if fk.Tag == "!!merge" {
				continue
			}
			switch fk.Value {
			case "layer":
				if s, ok := m["layer"].(string); ok && s != "" {
					if _, exists := layers.Bit(s); !exists {
						return unknownLayerErr(fv.Line, fv.Column, loaderr.Join(base, name, "layer"), objID, name, s, false, layers)
					}
				}
			case "mask":
				if fv.Kind == yaml.SequenceNode {
					for idx, item := range fv.Content {
						item = resolveAlias(item)
						if item.Kind == yaml.ScalarNode && item.Value != "" {
							if _, exists := layers.Bit(item.Value); !exists {
								return unknownLayerErr(item.Line, item.Column, loaderr.Join(base, name, "mask", idx), objID, name, item.Value, true, layers)
							}
						}
					}
				}
			}
		}
	}
	return nil
}

// PhysicsSettings configures the 2D and 3D physics worlds constructed by BuildPhysics.
type PhysicsSettings struct {
	// HasGravity2D reports whether Gravity2D overrides the default (0, 0) 2D gravity.
	HasGravity2D bool
	// Gravity2D is the 2D gravity vector in points per second squared.
	Gravity2D math2d.Vec2
	// HasGravity3D reports whether Gravity3D overrides physics3d's default (0, -9.81, 0) gravity.
	HasGravity3D bool
	// Gravity3D is the 3D gravity vector in units per second squared.
	Gravity3D physics3d.Vec3
	// SolverIterations2D overrides RigidWorld.SolverIterations when positive.
	SolverIterations2D int
	// SolverIterations3D overrides physics3d.World.SolverIterations when positive.
	SolverIterations3D int
	// Layers maps named collision layers (from game.yaml physics.layers) to bit indices 0..31.
	Layers *PhysicsLayerTable
	// FixedStep overrides the fixed simulation step duration used by fixed-step drivers such as scenemodel.Physics.SeekTo (0 defaults to 1/60 s).
	FixedStep time.Duration
}

// PhysicsTriggerEventKind identifies enter, stay, or exit transitions on built scene triggers.
type PhysicsTriggerEventKind int

const (
	// TriggerEnter fires on the first step a matching body overlaps a trigger.
	TriggerEnter PhysicsTriggerEventKind = iota
	// TriggerStay fires on each subsequent step the body remains overlapping.
	TriggerStay
	// TriggerExit fires on the first step the body stops overlapping.
	TriggerExit
)

// String returns "enter", "stay", or "exit".
func (k PhysicsTriggerEventKind) String() string {
	switch k {
	case TriggerEnter:
		return "enter"
	case TriggerStay:
		return "stay"
	case TriggerExit:
		return "exit"
	default:
		return "PhysicsTriggerEventKind(" + strconv.Itoa(int(k)) + ")"
	}
}

// PhysicsTriggerEvent records one trigger overlap transition emitted during PhysicsScene.Step.
type PhysicsTriggerEvent struct {
	Kind      PhysicsTriggerEventKind
	TriggerID string
	BodyID    string
	Is3D      bool
}

type physicsBinding2D struct {
	bo                *BuiltObject
	kind              string // "static", "kinematic", "dynamic"
	body              *physics.Body
	rigid             *physics.RigidBody
	offsetX           float32
	offsetY           float32
	isTrigger         bool
	characterDriven   bool
	trigger           *physics.Trigger
	triggerComp       string
	hasPointGravity   bool
	localGravPointX   float32
	localGravPointY   float32
	localGravUnitDist float32

	spriteShape    bool
	baseOffsetX    float32
	baseOffsetY    float32
	lastFrameName  string
	lastShapePtr   *math2d.Vec2
	lastShapeCount int
	lastTransform  math2d.Affine
	lastOffX       float32
	lastOffY       float32
	extraBodies    []*physics.Body
	extraRigids    []*physics.RigidBody
	extraTriggers  []*physics.Trigger
	triggerGroup   *spriteTriggerGroup
	centroidLocalX float32
	centroidLocalY float32
	// polygonParts holds the convex pieces of a polygon collider or trigger that splits into several, relative to the outline's centroid and unrotated; the first piece is body, rigid or trigger and the rest are the extra bodies, rigid bodies or triggers in order. It is nil for every other binding.
	polygonParts []physics.Polygon
}

type physicsBinding3D struct {
	bo          *BuiltObject
	kind        string // "static", "kinematic", "dynamic"
	body        *physics3d.Body
	isTrigger   bool
	triggerComp string
}

// PhysicsScene holds the 2D and 3D physics worlds constructed from a BuiltScene's built-in physics components.
// Calling Step advances 2D rigid bodies, 2D kinematic bodies, 2D triggers, and 3D bodies/triggers deterministically,
// synchronizing simulated transforms back into the BuiltScene's objects so sprites and 3D wireframes move live.
type PhysicsScene struct {
	// Scene is the BuiltScene this PhysicsScene drives.
	Scene *BuiltScene
	// World2D holds all 2D bodies (dynamic mirrors, kinematic, static) and 2D triggers for queries and trigger callbacks.
	World2D *physics.World
	// Rigid2D simulates 2D dynamic and static rigid bodies with impulses, friction, and restitution.
	Rigid2D *physics.RigidWorld
	// World3D simulates 3D static, kinematic, dynamic bodies, and 3D triggers.
	World3D *physics3d.World

	// Bodies2D maps object IDs to their 2D query/kinematic Body.
	Bodies2D map[string]*physics.Body
	// CharacterBodies2D maps object IDs carrying the built-in "platform" component to their 2D CharacterBody.
	CharacterBodies2D map[string]*physics.CharacterBody
	// RigidBodies2D maps object IDs to their 2D RigidBody.
	RigidBodies2D map[string]*physics.RigidBody
	// Triggers2D maps object IDs to their 2D Trigger.
	Triggers2D map[string]*physics.Trigger
	// Joints2D maps joint object IDs to their active 2D physics.Joint constraints.
	Joints2D map[string]physics.Joint
	// Bodies3D maps object IDs to their 3D Body (including 3D triggers with IsTrigger == true).
	Bodies3D map[string]*physics3d.Body
	// TriMeshes3D maps object IDs to their static 3D triangle-mesh colliders.
	TriMeshes3D map[string]*physics3d.TriMeshCollider
	// Heightfields3D maps object IDs to their static 3D terrain heightfield colliders.
	Heightfields3D map[string]*physics3d.HeightfieldCollider
	// GridMapBodies3D maps the IDs of grid map objects with ObjectDoc.GridMapColliders "boxes" to their static box bodies, in world3d.GridMap.BuildStaticBodies order; a "mesh" grid map's collider is in TriMeshes3D.
	GridMapBodies3D map[string][]*physics3d.Body
	// Joints3D maps joint object IDs to their active 3D Joint3D constraints.
	Joints3D map[string]physics3d.Joint3D

	// OnTrigger is called deterministically for every 2D and 3D trigger enter/stay/exit transition during Step.
	OnTrigger func(PhysicsTriggerEvent)
	// Signals, when non-nil, receives enter/stay/exit events emitted from trigger objects and break events emitted from joint2d and joint3d objects during Step.
	Signals *Signals

	bindings2D    []*physicsBinding2D
	bindings3D    []*physicsBinding3D
	joints2D      []*physicsJointBinding2D
	joints3D      []*physicsJointBinding3D
	ignores3D     []collisionIgnoreBinding3D
	bodyID3D      map[int]string
	jointID2D     map[physics.Joint]string
	jointID3D     map[physics3d.Joint3D]string
	triggerComp3D map[int]string
	triggerEvents []PhysicsTriggerEvent
	layers        *PhysicsLayerTable
	resolver      AssetResolver
	assetCache    *physics3DAssetCache
	pmCache       map[string]*resource.PhysicsMaterial
}

// HasPhysics reports whether ps contains at least one 2D or 3D body, collider, trigger, or joint.
func (ps *PhysicsScene) HasPhysics() bool {
	if ps == nil {
		return false
	}
	return len(ps.bindings2D) > 0 || len(ps.bindings3D) > 0 || len(ps.TriMeshes3D) > 0 || len(ps.Heightfields3D) > 0 || len(ps.Joints2D) > 0 || len(ps.Joints3D) > 0
}

// TriggerEvents returns the trigger events produced by the most recent Step call.
func (ps *PhysicsScene) TriggerEvents() []PhysicsTriggerEvent {
	if ps == nil {
		return nil
	}
	return ps.triggerEvents
}

// BuildPhysics constructs 2D and 3D physics worlds from scene's built-in physics components
// (body2d, collider2d, trigger2d, joint2d, body3d, collider3d, trigger3d, joint3d, collisionIgnore3d).
// settings may be nil (using default gravity, default solver iterations, and no named layers); any fields set on scene.Doc.Physics3D override the corresponding 3D project defaults in settings.
// resolver may be nil unless a body component specifies a shared .physics.yaml material path.
func BuildPhysics(scene *BuiltScene, settings *PhysicsSettings, resolver AssetResolver) (*PhysicsScene, error) {
	if scene == nil || scene.Doc == nil {
		return nil, errors.New("sceneformat: BuildPhysics requires a non-nil BuiltScene")
	}

	var layers *PhysicsLayerTable
	w2 := &physics.World{}
	rw2 := &physics.RigidWorld{}
	w3 := physics3d.NewWorld()

	if settings != nil {
		layers = settings.Layers
		if settings.HasGravity2D {
			w2.GravityX = settings.Gravity2D.X
			w2.GravityY = settings.Gravity2D.Y
			rw2.GravityX = settings.Gravity2D.X
			rw2.GravityY = settings.Gravity2D.Y
		}
		if settings.HasGravity3D {
			w3.Gravity = settings.Gravity3D
		}
		if settings.SolverIterations2D > 0 {
			rw2.SolverIterations = settings.SolverIterations2D
		}
		if settings.SolverIterations3D > 0 {
			w3.SolverIterations = settings.SolverIterations3D
		}
	}
	if scene.Doc.Physics3D != nil {
		if err := validatePhysics3D(scene.Doc.Physics3D); err != nil {
			return nil, err
		}
		scene.Doc.Physics3D.ApplyWorld(w3)
	}

	ps := &PhysicsScene{
		Scene:             scene,
		World2D:           w2,
		Rigid2D:           rw2,
		World3D:           w3,
		Bodies2D:          make(map[string]*physics.Body),
		CharacterBodies2D: make(map[string]*physics.CharacterBody),
		RigidBodies2D:     make(map[string]*physics.RigidBody),
		Triggers2D:        make(map[string]*physics.Trigger),
		Joints2D:          make(map[string]physics.Joint),
		Bodies3D:          make(map[string]*physics3d.Body),
		TriMeshes3D:       make(map[string]*physics3d.TriMeshCollider),
		Heightfields3D:    make(map[string]*physics3d.HeightfieldCollider),
		GridMapBodies3D:   make(map[string][]*physics3d.Body),
		Joints3D:          make(map[string]physics3d.Joint3D),
		bodyID3D:          make(map[int]string),
		jointID2D:         make(map[physics.Joint]string),
		jointID3D:         make(map[physics3d.Joint3D]string),
		triggerComp3D:     make(map[int]string),
		layers:            layers,
		resolver:          resolver,
	}

	assetCache := newPhysics3DAssetCache(resolver)
	pmCache := make(map[string]*resource.PhysicsMaterial)
	ps.assetCache = assetCache
	ps.pmCache = pmCache
	getPhysicsMat := ps.physicsMaterialGetter(resolver)

	var pendingJoints2D []*BuiltObject
	var pendingJoints []pendingJoint3D
	var pendingIgnores []*BuiltObject
	var walk func(objs []*BuiltObject, parentWorld3D math3d.Transform) error
	walk = func(objs []*BuiltObject, parentWorld3D math3d.Transform) error {
		for _, bo := range objs {
			if bo == nil || bo.Doc == nil {
				continue
			}
			world3D := composeTransform3D(parentWorld3D, ObjectLocalTransform3D(bo.Doc))
			if err := ps.buildObject2D(bo, layers, getPhysicsMat); err != nil {
				return err
			}
			if err := ps.buildObject3D(bo, world3D, layers, getPhysicsMat, assetCache); err != nil {
				return err
			}
			if _, hasJoint2D := bo.Doc.Components[Joint2DComponentName]; hasJoint2D {
				pendingJoints2D = append(pendingJoints2D, bo)
			}
			if _, hasJoint := bo.Doc.Components[Joint3DComponentName]; hasJoint {
				pendingJoints = append(pendingJoints, pendingJoint3D{bo: bo, world3D: world3D})
			}
			if _, hasIgnore := bo.Doc.Components[CollisionIgnore3DComponentName]; hasIgnore {
				pendingIgnores = append(pendingIgnores, bo)
			}
			if len(bo.Children) > 0 {
				if err := walk(bo.Children, world3D); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, bl := range scene.Layers {
		if err := walk(bl.Objects, math3d.TransformIdentity()); err != nil {
			return nil, err
		}
	}

	for _, bo := range pendingJoints2D {
		if err := ps.registerJoint2D(bo); err != nil {
			return nil, err
		}
	}
	for _, pj := range pendingJoints {
		if err := ps.registerJoint3D(pj.bo, pj.world3D); err != nil {
			return nil, err
		}
	}
	for _, bo := range pendingIgnores {
		if err := ps.registerCollisionIgnore3D(bo); err != nil {
			return nil, err
		}
	}

	scene.Physics = ps
	return ps, nil
}

func (ps *PhysicsScene) buildObject2D(
	bo *BuiltObject,
	layers *PhysicsLayerTable,
	getPhysicsMat func(string) (*resource.PhysicsMaterial, error),
) error {
	o := bo.Doc
	rawBody, hasBody := o.Components[Body2DComponentName]
	rawCol, hasCol := o.Components[Collider2DComponentName]
	rawTrig, hasTrig := o.Components[Trigger2DComponentName]
	_, hasPlatform := o.Components[PlatformComponentName]
	if !hasBody && !hasCol && !hasTrig && !hasPlatform {
		return nil
	}

	wx, wy, wrot, sx, sy := bo.World.Tx, bo.World.Ty, o.Rotation, o.EffectiveScaleX(), o.EffectiveScaleY()
	if pos, rot, sc, _, ok := bo.World.Decompose(); ok {
		wx, wy, wrot, sx, sy = pos.X, pos.Y, rot, sc.X, sc.Y
	}
	asx := float32(math.Abs(float64(sx)))
	asy := float32(math.Abs(float64(sy)))
	if asx == 0 {
		asx = 1
	}
	if asy == 0 {
		asy = 1
	}

	// Handle trigger2d first (an object may carry trigger2d independently, or collider2d with isTrigger).
	if hasTrig {
		resolved, err := resolvePhysicsComponent(o.ID, Trigger2DComponentName, rawTrig)
		if err != nil {
			return err
		}
		layerMask, maskBits, err := resolveLayerMask2D(o.ID, Trigger2DComponentName, resolved, layers)
		if err != nil {
			return err
		}
		area := areaSettings2D(resolved, bo.World, asx, asy)
		hasPointGrav := resolved["pointGravity"].(bool)
		localGX := float32(resolved["gravityPointX"].(float64))
		localGY := float32(resolved["gravityPointY"].(float64))
		localUnitDist := float32(resolved["gravityUnitDistance"].(float64))
		if resolved["shape"].(string) == "sprite" {
			if bo.Sprite == nil {
				return &ComponentError{Object: o.ID, Component: Trigger2DComponentName, Field: "shape", Msg: `shape "sprite" requires a sprite on the object`}
			}
			if err := checkSpriteShapes(o.ID, Trigger2DComponentName, bo); err != nil {
				return err
			}
			baseOffX := float32(resolved["offsetX"].(float64))
			baseOffY := float32(resolved["offsetY"].(float64))
			grp := newSpriteTriggerGroup(ps, o.ID, Trigger2DComponentName, layerMask, maskBits)
			tr := grp.makePart(physics.Shape{})
			tr.Area = area
			ps.World2D.AddTrigger(tr)
			ps.Rigid2D.AddTrigger(tr)
			ps.Triggers2D[o.ID] = tr
			b2 := &physicsBinding2D{
				bo:                bo,
				isTrigger:         true,
				trigger:           tr,
				triggerComp:       Trigger2DComponentName,
				hasPointGravity:   hasPointGrav,
				localGravPointX:   localGX,
				localGravPointY:   localGY,
				localGravUnitDist: localUnitDist,
				spriteShape:       true,
				baseOffsetX:       baseOffX,
				baseOffsetY:       baseOffY,
				triggerGroup:      grp,
			}
			ps.applySpriteShapes2D(b2)
			ps.bindings2D = append(ps.bindings2D, b2)
		} else {
			shapes, offX, offY, err := buildShapes2D(o.ID, Trigger2DComponentName, resolved, wx, wy, asx, asy)
			if err != nil {
				return err
			}
			b2 := ps.addTrigger2D(bo, Trigger2DComponentName, shapes, wx, wy, offX, offY, layerMask, maskBits, &area)
			b2.hasPointGravity = hasPointGrav
			b2.localGravPointX = localGX
			b2.localGravPointY = localGY
			b2.localGravUnitDist = localUnitDist
		}
	}

	if !hasBody && !hasCol {
		if !hasPlatform {
			return nil
		}
		// Synthesize a default character box for platform objects with no explicit collider2d/body2d.
		w, h := float32(16), float32(16)
		offX, offY := float32(0), float32(0)
		if bo.Sprite != nil && bo.Sprite.Frame.Width > 0 && bo.Sprite.Frame.Height > 0 && asx > 0 && asy > 0 {
			w = float32(bo.Sprite.Frame.Width) * asx
			h = float32(bo.Sprite.Frame.Height) * asy
			offX = w*0.5 - bo.Sprite.OriginX*asx
			offY = h*0.5 - bo.Sprite.OriginY*asy
		}
		shape := physics.BoxShape(physics.Box{X: wx + offX - w*0.5, Y: wy + offY - h*0.5, W: w, H: h})
		b := &physics.Body{
			Tag:      o.ID,
			Shape:    shape,
			UserData: bo,
		}
		ps.World2D.Add(b)
		ps.Bodies2D[o.ID] = b
		if ps.CharacterBodies2D == nil {
			ps.CharacterBodies2D = make(map[string]*physics.CharacterBody)
		}
		cb := physics.NewCharacterBody(b)
		cb.World = ps.World2D
		ps.CharacterBodies2D[o.ID] = cb
		ps.bindings2D = append(ps.bindings2D, &physicsBinding2D{
			bo:              bo,
			kind:            "kinematic",
			body:            b,
			offsetX:         offX,
			offsetY:         offY,
			characterDriven: true,
		})
		return nil
	}

	// Resolve collider2d (or default box if only body2d is provided).
	var colResolved map[string]any
	if hasCol {
		var err error
		colResolved, err = resolvePhysicsComponent(o.ID, Collider2DComponentName, rawCol)
		if err != nil {
			return err
		}
	} else {
		colResolved, _ = getBuiltinPhysicsReg().Resolve(Collider2DComponentName, nil)
	}

	layerMask, maskBits, err := resolveLayerMask2D(o.ID, Collider2DComponentName, colResolved, layers)
	if err != nil {
		return err
	}

	isSpriteShape := colResolved["shape"].(string) == "sprite"
	var shape physics.Shape
	var spriteShapes []physics.Shape
	// polygonShapes holds the convex pieces of a polygon that splits into several; it is nil for every other shape.
	var polygonShapes []physics.Shape
	var offX, offY float32
	baseOffX := float32(colResolved["offsetX"].(float64))
	baseOffY := float32(colResolved["offsetY"].(float64))
	if isSpriteShape {
		if bo.Sprite == nil {
			return &ComponentError{Object: o.ID, Component: Collider2DComponentName, Field: "shape", Msg: `shape "sprite" requires a sprite on the object`}
		}
		if err := checkSpriteShapes(o.ID, Collider2DComponentName, bo); err != nil {
			return err
		}
		spriteShapes, offX, offY, _ = buildSpriteWorldShapes(bo, baseOffX, baseOffY)
		if len(spriteShapes) > 0 {
			shape = spriteShapes[0]
		}
	} else {
		var shapes []physics.Shape
		shapes, offX, offY, err = buildShapes2D(o.ID, Collider2DComponentName, colResolved, wx, wy, asx, asy)
		if err != nil {
			return err
		}
		shape = shapes[0]
		if len(shapes) > 1 {
			polygonShapes = shapes
		}
	}
	isTrigger := hasCol && colResolved["isTrigger"].(bool)
	if isTrigger && shape.Kind == physics.ShapeChain {
		return &ComponentError{Object: o.ID, Component: Collider2DComponentName, Field: "isTrigger", Msg: `shape "chain" is a solid level edge and cannot be a trigger; use "polygon" or "segment"`}
	}

	if isTrigger && !hasBody {
		if isSpriteShape {
			grp := newSpriteTriggerGroup(ps, o.ID, Collider2DComponentName, layerMask, maskBits)
			tr := grp.makePart(physics.Shape{})
			ps.World2D.AddTrigger(tr)
			ps.Rigid2D.AddTrigger(tr)
			ps.Triggers2D[o.ID] = tr
			b2 := &physicsBinding2D{
				bo:           bo,
				isTrigger:    true,
				trigger:      tr,
				triggerComp:  Collider2DComponentName,
				spriteShape:  true,
				baseOffsetX:  baseOffX,
				baseOffsetY:  baseOffY,
				triggerGroup: grp,
			}
			ps.applySpriteShapes2D(b2)
			ps.bindings2D = append(ps.bindings2D, b2)
			return nil
		}
		shapes := polygonShapes
		if shapes == nil {
			shapes = []physics.Shape{shape}
		}
		ps.addTrigger2D(bo, Collider2DComponentName, shapes, wx, wy, offX, offY, layerMask, maskBits, nil)
		return nil
	}

	// Resolve body2d (default static if only collider2d is present; platform controllers drive their body as kinematic).
	kind := "static"
	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	if hasBody {
		var err error
		bodyResolved, err = resolvePhysicsComponent(o.ID, Body2DComponentName, rawBody)
		if err != nil {
			return err
		}
		rawBodyMap, _ = rawBody.(map[string]any)
		kind = bodyResolved["kind"].(string)
	} else if hasPlatform {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body2DComponentName, map[string]any{"kind": "kinematic"})
		kind = "kinematic"
	} else {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body2DComponentName, map[string]any{"kind": "static"})
	}
	if hasPlatform {
		kind = "kinematic"
	}

	cx, cy := wx+offX, wy+offY
	mass := float32(bodyResolved["mass"].(float64))
	if kind != "dynamic" {
		mass = 0
	}

	var rb *physics.RigidBody
	var centroidLocalX, centroidLocalY float32
	if isSpriteShape {
		rigidShape := shape
		if kind == "dynamic" {
			rigidShape = dynamicSpriteShape(spriteShapes)
		}
		rb = physics.NewRigidBody(rigidShape, mass)
		if kind == "dynamic" && !rigidShape.Empty() {
			centroidLocalX, centroidLocalY = computeLocalCentroid(bo.Sprite.X, bo.Sprite.Y, bo.Sprite.Rotation, rb.X, rb.Y)
		}
	} else {
		switch shape.Kind {
		case physics.ShapeCircle:
			rb = physics.NewRigidCircle(cx, cy, shape.Circle.R, mass)
		case physics.ShapeBox:
			rb = physics.NewRigidBox(cx, cy, shape.Box.W, shape.Box.H, mass)
		default:
			if err := checkShape2DOnBody(o.ID, shape, polygonShapes, kind, hasPlatform); err != nil {
				return err
			}
			rb = physics.NewRigidBody(shape, mass)
		}
	}
	rb.Tag = o.ID
	rb.Angle = wrot
	if polygonShapes != nil {
		// placePolygonParts2D below turns the pieces about the outline's centroid instead.
		rb.Angle = 0
	}
	rb.Layer = layerMask
	rb.Mask = maskBits
	rb.Bullet = bodyResolved["bullet"].(bool)
	rb.SurfaceVX = float32(bodyResolved["surfaceVX"].(float64))
	rb.SurfaceVY = float32(bodyResolved["surfaceVY"].(float64))
	rb.SurfaceAngularVel = float32(bodyResolved["surfaceAngularVel"].(float64))
	oneWay := colResolved["oneWay"].(bool)
	rb.OneWay = oneWay
	rb.UserData = bo

	if matPath, _ := bodyResolved["material"].(string); matPath != "" {
		pm, err := getPhysicsMat(matPath)
		if err != nil {
			return fmt.Errorf("sceneformat: object %q component %q: %w", o.ID, Body2DComponentName, err)
		}
		pm.ApplyTo(rb)
	}
	applyBody2DMaterialFields(rb, bodyResolved, rawBodyMap)

	if kind == "dynamic" {
		rb.VX = float32(bodyResolved["vx"].(float64))
		rb.VY = float32(bodyResolved["vy"].(float64))
		rb.SetGravityScale(float32(bodyResolved["gravityScale"].(float64)))
	}

	b := &physics.Body{
		Tag:      o.ID,
		Shape:    shape,
		Layer:    layerMask,
		Mask:     maskBits,
		OneWay:   oneWay,
		UserData: bo,
	}
	if kind == "kinematic" || kind == "dynamic" {
		b.VX = float32(bodyResolved["vx"].(float64))
		b.VY = float32(bodyResolved["vy"].(float64))
	}

	ps.World2D.Add(b)
	ps.Rigid2D.AddBody(rb)
	ps.Bodies2D[o.ID] = b
	ps.RigidBodies2D[o.ID] = rb
	b2 := &physicsBinding2D{
		bo:              bo,
		kind:            kind,
		body:            b,
		rigid:           rb,
		offsetX:         offX,
		offsetY:         offY,
		characterDriven: hasPlatform,
		spriteShape:     isSpriteShape,
		baseOffsetX:     baseOffX,
		baseOffsetY:     baseOffY,
		centroidLocalX:  centroidLocalX,
		centroidLocalY:  centroidLocalY,
	}
	if hasPlatform {
		if ps.CharacterBodies2D == nil {
			ps.CharacterBodies2D = make(map[string]*physics.CharacterBody)
		}
		cb := physics.NewCharacterBody(b)
		cb.World = ps.World2D
		if hasBody {
			cb.SetGravityScale(float32(bodyResolved["gravityScale"].(float64)))
		}
		ps.CharacterBodies2D[o.ID] = cb
	}
	if isSpriteShape {
		if len(spriteShapes) > 1 {
			ps.syncExtraBodies(b2, spriteShapes[1:])
			if kind != "dynamic" {
				ps.syncExtraRigids(b2, spriteShapes[1:])
			}
		}
		b2.recordSpriteSnapshot(offX, offY)
	}
	if polygonShapes != nil {
		b2.polygonParts = localPolygonParts(polygonShapes, wx+offX, wy+offY)
		ps.syncExtraBodies(b2, polygonShapes[1:])
		ps.syncExtraRigids(b2, polygonShapes[1:])
		ps.placePolygonParts2D(b2, wx+offX, wy+offY, wrot)
	}
	ps.bindings2D = append(ps.bindings2D, b2)
	return nil
}

// checkShape2DOnBody refuses a collider2d shape a body of kind cannot hold: a segment or chain, which has no area, on a dynamic body; a polygon that splits into several convex pieces on a dynamic body, since a rigid body holds one convex shape; and such a polygon on a platform controller, which moves one shape.
func checkShape2DOnBody(objID string, shape physics.Shape, polygonShapes []physics.Shape, kind string, hasPlatform bool) error {
	switch {
	case shape.Kind == physics.ShapeSegment && kind == "dynamic":
		return &ComponentError{Object: objID, Component: Collider2DComponentName, Field: "shape", Msg: `shape "segment" has no area and cannot collide on a dynamic body`}
	case shape.Kind == physics.ShapeChain && kind == "dynamic":
		return &ComponentError{Object: objID, Component: Collider2DComponentName, Field: "shape", Msg: `shape "chain" has no area and cannot collide on a dynamic body`}
	case polygonShapes != nil && kind == "dynamic":
		return &ComponentError{Object: objID, Component: Collider2DComponentName, Field: "points", Msg: fmt.Sprintf("polygon splits into %d convex pieces, but a dynamic body holds one; give it a convex outline of at most %d points", len(polygonShapes), physics.MaxPolygonVertices)}
	case polygonShapes != nil && hasPlatform:
		return &ComponentError{Object: objID, Component: Collider2DComponentName, Field: "points", Msg: fmt.Sprintf("polygon splits into %d convex pieces, but a platform controller moves one shape; give it a convex outline of at most %d points", len(polygonShapes), physics.MaxPolygonVertices)}
	}
	return nil
}

// addTrigger2D registers the trigger shapes of a trigger2d, or of a collider2d with isTrigger and no body2d, for object bo at world position (wx, wy), and returns their binding. A polygon that splits into several pieces gets one trigger per piece, grouped so enter, stay and exit fire once per body. A non-nil area applies to every piece.
func (ps *PhysicsScene) addTrigger2D(bo *BuiltObject, compName string, shapes []physics.Shape, wx, wy, offX, offY float32, layer, mask physics.LayerMask, area *physics.AreaSettings) *physicsBinding2D {
	b2 := &physicsBinding2D{
		bo:          bo,
		offsetX:     offX,
		offsetY:     offY,
		isTrigger:   true,
		triggerComp: compName,
	}
	if len(shapes) == 1 {
		b2.trigger = ps.makeTrigger2D(bo.ID, compName, shapes[0], layer, mask)
	} else {
		b2.triggerGroup = newSpriteTriggerGroup(ps, bo.ID, compName, layer, mask)
		b2.trigger = b2.triggerGroup.makePart(shapes[0])
	}
	if area != nil {
		b2.trigger.Area = *area
	}
	ps.World2D.AddTrigger(b2.trigger)
	ps.Rigid2D.AddTrigger(b2.trigger)
	if len(shapes) > 1 {
		b2.polygonParts = localPolygonParts(shapes, wx+offX, wy+offY)
		// syncExtraTriggers copies the first piece's area to the others.
		ps.syncExtraTriggers(b2, shapes[1:])
	}
	ps.Triggers2D[bo.ID] = b2.trigger
	ps.bindings2D = append(ps.bindings2D, b2)
	return b2
}

func applyBody2DMaterialFields(rb *physics.RigidBody, resolved, raw map[string]any) {
	hasMat := resolved["material"].(string) != ""
	if !hasMat || hasKey(raw, "friction") {
		rb.Friction = float32(resolved["friction"].(float64))
	}
	if !hasMat || hasKey(raw, "restitution") {
		rb.Restitution = float32(resolved["restitution"].(float64))
	}
	if !hasMat || hasKey(raw, "linearDamping") {
		rb.LinearDamping = float32(resolved["linearDamping"].(float64))
	}
	if !hasMat || hasKey(raw, "angularDamping") {
		rb.AngularDamping = float32(resolved["angularDamping"].(float64))
	}
}

func (ps *PhysicsScene) makeTrigger2D(objID, compName string, shape physics.Shape, layer, mask physics.LayerMask) *physics.Trigger {
	emit := func(kind PhysicsTriggerEventKind, b *physics.Body) {
		if ps.Scene != nil && ps.Scene.Objects[objID].isDead() {
			return
		}
		bodyID := ""
		if b != nil {
			bodyID = b.Tag
		}
		if ps.Scene != nil && kind != TriggerExit && bodyID != "" {
			if other := ps.Scene.Objects[bodyID]; other != nil && other.isDead() {
				return
			}
		}
		ev := PhysicsTriggerEvent{
			Kind:      kind,
			TriggerID: objID,
			BodyID:    bodyID,
			Is3D:      false,
		}
		ps.triggerEvents = append(ps.triggerEvents, ev)
		if ps.OnTrigger != nil {
			ps.OnTrigger(ev)
		}
		if ps.Signals != nil {
			_ = ps.Signals.Emit(objID, compName+"."+kind.String(), ev)
		}
	}
	return &physics.Trigger{
		Tag:     objID,
		Shape:   shape,
		Layer:   layer,
		Mask:    mask,
		OnEnter: func(b *physics.Body) { emit(TriggerEnter, b) },
		OnStay:  func(b *physics.Body) { emit(TriggerStay, b) },
		OnExit:  func(b *physics.Body) { emit(TriggerExit, b) },
	}
}

type physics3DCollector struct {
	world         *physics3d.World
	bodies        map[string]*physics3d.Body
	triMeshes     map[string]*physics3d.TriMeshCollider
	heightfields  map[string]*physics3d.HeightfieldCollider
	gridMapBodies map[string][]*physics3d.Body
	layers        *PhysicsLayerTable
	getPhysicsMat func(string) (*resource.PhysicsMaterial, error)
	assetCache    *physics3DAssetCache
	onBody        func(kind string, body *physics3d.Body, isTrigger bool, triggerComp string)
	// onHitbox, when set, receives a hitbox for each skin joint of an object's model with collider nodes under it, and those nodes leave the object's body; when nil they stay on it.
	onHitbox func(Physics3DHitbox)
}

func (ps *PhysicsScene) buildObject3D(
	bo *BuiltObject,
	world math3d.Transform,
	layers *PhysicsLayerTable,
	getPhysicsMat func(string) (*resource.PhysicsMaterial, error),
	assetCache *physics3DAssetCache,
) error {
	o := bo.Doc
	col := physics3DCollector{
		world:         ps.World3D,
		bodies:        ps.Bodies3D,
		triMeshes:     ps.TriMeshes3D,
		heightfields:  ps.Heightfields3D,
		gridMapBodies: ps.GridMapBodies3D,
		layers:        layers,
		getPhysicsMat: getPhysicsMat,
		assetCache:    assetCache,
		onBody: func(kind string, stored *physics3d.Body, isTrigger bool, triggerComp string) {
			ps.bodyID3D[stored.ID] = o.ID
			if isTrigger {
				ps.triggerComp3D[stored.ID] = triggerComp
			}
			ps.bindings3D = append(ps.bindings3D, &physicsBinding3D{
				bo:          bo,
				kind:        kind,
				body:        stored,
				isTrigger:   isTrigger,
				triggerComp: triggerComp,
			})
		},
	}
	return buildObject3DInto(&col, o, world)
}

func buildObject3DInto(col *physics3DCollector, o *ObjectDoc, world math3d.Transform) error {
	if o == nil {
		return nil
	}
	if err := buildObject3DBody(col, o, world); err != nil {
		return err
	}
	if err := buildGridMapColliders3D(col, o, world); err != nil {
		return err
	}
	if col.onHitbox == nil {
		return nil
	}
	return modelHitboxes3D(col, o, world)
}

func buildObject3DBody(col *physics3DCollector, o *ObjectDoc, world math3d.Transform) error {
	rawBody, hasBody := o.Components[Body3DComponentName]
	rawCol, hasCol := o.Components[Collider3DComponentName]
	rawTrig, hasTrig := o.Components[Trigger3DComponentName]
	if !hasBody && !hasCol && !hasTrig {
		return nil
	}

	pos := physics3d.Vec3{X: world.Pos.X, Y: world.Pos.Y, Z: world.Pos.Z}
	rot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	sx := float32(math.Abs(float64(world.Scale.X)))
	sy := float32(math.Abs(float64(world.Scale.Y)))
	sz := float32(math.Abs(float64(world.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}

	if hasTrig {
		resolved, err := resolvePhysicsComponent(o.ID, Trigger3DComponentName, rawTrig)
		if err != nil {
			return err
		}
		shape, err := buildShape3D(o, Trigger3DComponentName, resolved, sx, sy, sz, col.assetCache)
		if err != nil {
			return err
		}
		layerMask, maskBits, err := resolveLayerMask3D(o.ID, Trigger3DComponentName, resolved, col.layers)
		if err != nil {
			return err
		}
		tb := physics3d.NewStaticBody(shape, pos)
		tb.Tag = o.ID
		tb.Rot = rot
		tb.Layer = layerMask
		tb.Mask = maskBits
		tb.IsTrigger = true
		tb.Area = areaSettings3D(resolved, math3d.Transform{Pos: world.Pos, Rot: world.Rot, Scale: math3d.Vec3{X: sx, Y: sy, Z: sz}})
		stored := col.world.AddBody(tb)
		col.bodies[o.ID] = stored
		if col.onBody != nil {
			col.onBody("static", stored, true, Trigger3DComponentName)
		}
	}

	if !hasBody && !hasCol {
		return nil
	}

	var colResolved map[string]any
	if hasCol {
		var err error
		colResolved, err = resolvePhysicsComponent(o.ID, Collider3DComponentName, rawCol)
		if err != nil {
			return err
		}
	} else {
		colResolved, _ = getBuiltinPhysicsReg().Resolve(Collider3DComponentName, nil)
	}

	kind := "static"
	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	if hasBody {
		var err error
		bodyResolved, err = resolvePhysicsComponent(o.ID, Body3DComponentName, rawBody)
		if err != nil {
			return err
		}
		rawBodyMap, _ = rawBody.(map[string]any)
		kind = bodyResolved["kind"].(string)
	} else {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body3DComponentName, map[string]any{"kind": "static"})
	}

	matPath, err := body3DMaterialPath(o.ID, bodyResolved)
	if err != nil {
		return err
	}
	var physMat *resource.PhysicsMaterial
	if matPath != "" {
		physMat, err = col.getPhysicsMat(matPath)
		if err != nil {
			return fmt.Errorf("sceneformat: object %q component %q: %w", o.ID, Body3DComponentName, err)
		}
	}

	layerMask, maskBits, err := resolveBodyAndColliderLayerMask3D(o.ID, colResolved, bodyResolved, col.layers)
	if err != nil {
		return err
	}
	isTrigger := (hasCol && colResolved["isTrigger"].(bool)) || kind == "trigger"

	// staticSurface returns the surface of a static trimesh or heightfield collider, and the base of a model collider node's own, from body3d and its physics material, as applyBody3DMaterialFields does for a body.
	staticSurface := func() (s physics3d.PhysicsMaterial) {
		s.Friction = float32(bodyResolved["friction"].(float64))
		s.Restitution = float32(bodyResolved["restitution"].(float64))
		if physMat == nil {
			return s
		}
		if !hasKey(rawBodyMap, "friction") && physMat.Friction != nil {
			s.Friction = *physMat.Friction
		}
		if !hasKey(rawBodyMap, "restitution") && physMat.Restitution != nil {
			s.Restitution = *physMat.Restitution
		}
		var b physics3d.Body
		physMat.ApplyTo3D(&b)
		s.StaticFriction, s.FrictionCombine, s.RestitutionCombine = b.StaticFriction, b.FrictionCombine, b.RestitutionCombine
		return s
	}

	var shape physics3d.Shape
	fromModel := false
	if !hasCol && hasBody && bodyResolved["modelColliders"].(bool) {
		surface := staticSurface()
		ms, ok, err := modelBodyShape3D(o, kind, sx, sy, sz, surface, col.assetCache, col.onHitbox != nil)
		if err != nil {
			return err
		}
		if ok {
			fromModel = true
			if len(ms.ConcaveIndices) > 0 {
				// Only a static body keeps triangle-mesh nodes concave; they join the world as one TriMeshCollider placed with the object.
				verts := make([]physics3d.Vec3, len(ms.ConcaveVertices))
				for i, v := range ms.ConcaveVertices {
					if !rot.IsIdentity() {
						v = rot.RotateVec(v)
					}
					verts[i] = v.Add(pos)
				}
				tm := physics3d.NewTriMeshColliderWithMaterials(verts, ms.ConcaveIndices, ms.ConcaveMaterials, ms.ConcaveTriangleMaterials)
				if len(tm.Triangles) > 0 {
					tm.Tag = o.ID
					tm.Layer = layerMask
					tm.Mask = maskBits
					setTriMeshSurface(tm, surface)
					tm.SurfaceVel, tm.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
					col.triMeshes[o.ID] = col.world.AddTriMesh(tm)
				}
			}
			var hasShape bool
			if shape, hasShape = ms.Shape(); !hasShape {
				return nil
			}
		}
	}

	shapeKind := colResolved["shape"].(string)
	if entries, _ := colResolved["shapes"].([]map[string]any); len(entries) > 0 {
		shapeKind = "compound"
	}
	if !fromModel && shapeKind == "heightfield" {
		if kind != "static" || isTrigger {
			return fmt.Errorf("sceneformat: object %q component %q: %s collider must be static and non-trigger", o.ID, Collider3DComponentName, shapeKind)
		}
		surface := staticSurface()
		hf, err := buildHeightfield3D(o, Collider3DComponentName, colResolved, world, col.assetCache)
		if err != nil {
			return err
		}
		hf.Layer = layerMask
		hf.Mask = maskBits
		hf.Friction, hf.Restitution = surface.Friction, surface.Restitution
		hf.StaticFriction, hf.FrictionCombine, hf.RestitutionCombine = surface.StaticFriction, surface.FrictionCombine, surface.RestitutionCombine
		stored := col.world.AddHeightfield(hf)
		col.heightfields[o.ID] = stored
		return nil
	}
	if !fromModel && shapeKind == "trimesh" {
		if isTrigger {
			return fmt.Errorf("sceneformat: object %q component %q: trimesh collider must be non-trigger", o.ID, Collider3DComponentName)
		}
		if kind == "static" {
			surface := staticSurface()
			tm, err := buildTriMesh3D(o, Collider3DComponentName, colResolved, world, col.assetCache)
			if err != nil {
				return err
			}
			tm.Layer = layerMask
			tm.Mask = maskBits
			setTriMeshSurface(tm, surface)
			tm.SurfaceVel, tm.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
			stored := col.world.AddTriMesh(tm)
			col.triMeshes[o.ID] = stored
			return nil
		}
		shape, err = buildTriMeshShape3D(o, Collider3DComponentName, colResolved, world.Scale, col.assetCache)
		if err != nil {
			return err
		}
	} else if !fromModel {
		shape, err = buildShape3D(o, Collider3DComponentName, colResolved, sx, sy, sz, col.assetCache)
		if err != nil {
			return err
		}
	}

	var b physics3d.Body
	switch kind {
	case "dynamic":
		b = physics3d.NewDynamicBody(shape, pos, float32(bodyResolved["mass"].(float64)))
		b.SetGravityScale(float32(bodyResolved["gravityScale"].(float64)))
		b.LockRotation = bodyResolved["lockRotation"].(bool)
		b.AllowedDOFs = body3DAllowedDOFs(bodyResolved)
		b.Bullet = bodyResolved["bullet"].(bool)
		b.SetAllowSleep(bodyResolved["allowSleep"].(bool))
		applyBody3DMassProperties(&b, bodyResolved, sx, sy, sz)
	case "kinematic":
		b = physics3d.Body{
			Shape:     shape,
			Pos:       pos,
			Rot:       rot,
			Kinematic: true,
			Friction:  0.5,
		}
	default: // "static" or "trigger"
		b = physics3d.NewStaticBody(shape, pos)
	}
	b.Tag = o.ID
	b.Rot = rot
	b.Layer = layerMask
	b.Mask = maskBits
	b.IsTrigger = isTrigger
	if kind == "dynamic" || kind == "kinematic" {
		b.Vel = physics3d.Vec3{
			X: float32(bodyResolved["vx"].(float64)),
			Y: float32(bodyResolved["vy"].(float64)),
			Z: float32(bodyResolved["vz"].(float64)),
		}
		b.AngVel = physics3d.Vec3{
			X: float32(bodyResolved["angVx"].(float64)),
			Y: float32(bodyResolved["angVy"].(float64)),
			Z: float32(bodyResolved["angVz"].(float64)),
		}
	}
	b.SurfaceVel, b.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)

	if physMat != nil {
		physMat.ApplyTo3D(&b)
	}
	applyBody3DMaterialFields(&b, bodyResolved, rawBodyMap, physMat != nil)

	stored := col.world.AddBody(b)
	col.bodies[o.ID] = stored
	trigComp := Collider3DComponentName
	if kind == "trigger" && !(hasCol && colResolved["isTrigger"].(bool)) {
		trigComp = Body3DComponentName
	}
	if col.onBody != nil {
		col.onBody(kind, stored, isTrigger, trigComp)
	}
	return nil
}

// areaSettings2D resolves a trigger2d component's area fields. The point-gravity
// centre and unit distance are local to the trigger: the centre is transformed by
// world (preserving signed reflection, rotation, and translation), and the unit
// distance is multiplied by max(asx, asy). A trigger without point gravity keeps a
// zero GravityPointX/Y so its AreaSettings match a trigger without area fields.
func areaSettings2D(resolved map[string]any, world math2d.Affine, asx, asy float32) physics.AreaSettings {
	area := physics.AreaSettings{
		Priority:           resolved["areaPriority"].(int),
		GravityMode:        areaOverrideMode2D(resolved["gravityMode"].(string)),
		GravityX:           float32(resolved["gravityX"].(float64)),
		GravityY:           float32(resolved["gravityY"].(float64)),
		LinearDampingMode:  areaOverrideMode2D(resolved["linearDampingMode"].(string)),
		LinearDamping:      float32(resolved["linearDamping"].(float64)),
		AngularDampingMode: areaOverrideMode2D(resolved["angularDampingMode"].(string)),
		AngularDamping:     float32(resolved["angularDamping"].(float64)),
		FluidDensity:       float32(resolved["fluidDensity"].(float64)),
		FluidLinearDrag:    float32(resolved["fluidLinearDrag"].(float64)),
		FluidAngularDrag:   float32(resolved["fluidAngularDrag"].(float64)),
		FluidVelX:          float32(resolved["fluidVelocityX"].(float64)),
		FluidVelY:          float32(resolved["fluidVelocityY"].(float64)),
	}
	if !resolved["pointGravity"].(bool) {
		return area
	}
	area.PointGravity = true
	area.GravityStrength = float32(resolved["gravityStrength"].(float64))
	area.GravityFalloff = gravityFalloff2D(resolved["gravityFalloff"].(string))
	area.GravityUnitDistance = float32(resolved["gravityUnitDistance"].(float64)) * max(asx, asy)
	pt := world.TransformPoint(math2d.Vec2{
		X: float32(resolved["gravityPointX"].(float64)),
		Y: float32(resolved["gravityPointY"].(float64)),
	})
	area.GravityPointX = pt.X
	area.GravityPointY = pt.Y
	return area
}

// syncTriggerAreaPoint recomputes world-space GravityPointX/Y (and scaled
// GravityUnitDistance) from bo's world transform for a point-gravity trigger
// and mirrors the updated Area onto any extra sprite trigger hulls.
func (b2 *physicsBinding2D) syncTriggerAreaPoint() {
	if b2 == nil || b2.trigger == nil {
		return
	}
	if b2.hasPointGravity && b2.bo != nil {
		world := b2.bo.World
		if b2.spriteShape && b2.bo.Sprite != nil {
			sp := b2.bo.Sprite
			if pos, rot, scale, skew, ok := world.Decompose(); !ok ||
				pos.X != sp.X || pos.Y != sp.Y || rot != sp.Rotation ||
				scale.X != sp.ScaleX || scale.Y != sp.ScaleY ||
				skew.X != sp.SkewX || skew.Y != sp.SkewY {
				world = math2d.TRSSkew(
					math2d.Vec2{X: sp.X, Y: sp.Y},
					sp.Rotation,
					math2d.Vec2{X: sp.ScaleX, Y: sp.ScaleY},
					math2d.Vec2{X: sp.SkewX, Y: sp.SkewY},
				)
			}
		}
		pt := world.TransformPoint(math2d.Vec2{X: b2.localGravPointX, Y: b2.localGravPointY})
		b2.trigger.Area.GravityPointX = pt.X
		b2.trigger.Area.GravityPointY = pt.Y
		asx, asy := float32(1), float32(1)
		if _, _, sc, _, ok := world.Decompose(); ok {
			asx = float32(math.Abs(float64(sc.X)))
			asy = float32(math.Abs(float64(sc.Y)))
			if asx == 0 {
				asx = 1
			}
			if asy == 0 {
				asy = 1
			}
		}
		b2.trigger.Area.GravityUnitDistance = b2.localGravUnitDist * max(asx, asy)
	}
	for _, etr := range b2.extraTriggers {
		etr.Area = b2.trigger.Area
	}
}

func areaOverrideMode2D(value string) physics.AreaOverrideMode {
	switch value {
	case "combine":
		return physics.AreaOverrideCombine
	case "replace":
		return physics.AreaOverrideReplace
	case "add":
		return physics.AreaOverrideAdd
	default:
		return physics.AreaOverrideNone
	}
}

func gravityFalloff2D(value string) physics.GravityFalloff {
	switch value {
	case "linear":
		return physics.GravityFalloffLinear
	case "inverse":
		return physics.GravityFalloffInverse
	case "inverseSquare":
		return physics.GravityFalloffInverseSquare
	default:
		return physics.GravityFalloffNone
	}
}

// areaSettings3D resolves a trigger3d component's area fields. shape is the transform the trigger's shape is built with: the world position and rotation, and the absolute axis scales with a zero axis counted as 1. The point-gravity centre and unit distance are local to the trigger: the centre goes through shape exactly as the shape's offset does, and the unit distance is multiplied by the largest axis scale. A trigger without point gravity keeps a zero GravityPoint so its AreaSettings, and the world checksum, match a trigger without area fields.
func areaSettings3D(resolved map[string]any, shape math3d.Transform) physics3d.AreaSettings {
	area := physics3d.AreaSettings{
		Priority:           resolved["areaPriority"].(int),
		GravityMode:        areaOverrideMode(resolved["gravityMode"].(string)),
		Gravity:            physics3d.Vec3{X: float32(resolved["gravityX"].(float64)), Y: float32(resolved["gravityY"].(float64)), Z: float32(resolved["gravityZ"].(float64))},
		LinearDampingMode:  areaOverrideMode(resolved["linearDampingMode"].(string)),
		LinearDamping:      float32(resolved["linearDamping"].(float64)),
		AngularDampingMode: areaOverrideMode(resolved["angularDampingMode"].(string)),
		AngularDamping:     float32(resolved["angularDamping"].(float64)),
		FluidDensity:       float32(resolved["fluidDensity"].(float64)),
		FluidLinearDrag:    float32(resolved["fluidLinearDrag"].(float64)),
		FluidAngularDrag:   float32(resolved["fluidAngularDrag"].(float64)),
		FluidVelocity:      physics3d.Vec3{X: float32(resolved["fluidVelocityX"].(float64)), Y: float32(resolved["fluidVelocityY"].(float64)), Z: float32(resolved["fluidVelocityZ"].(float64))},
	}
	if !resolved["pointGravity"].(bool) {
		return area
	}
	area.PointGravity = true
	area.GravityStrength = float32(resolved["gravityStrength"].(float64))
	area.GravityFalloff = gravityFalloff(resolved["gravityFalloff"].(string))
	area.GravityUnitDistance = float32(resolved["gravityUnitDistance"].(float64)) * max(shape.Scale.X, shape.Scale.Y, shape.Scale.Z)
	point := shape.TransformPoint(math3d.Vec3{X: float32(resolved["gravityPointX"].(float64)), Y: float32(resolved["gravityPointY"].(float64)), Z: float32(resolved["gravityPointZ"].(float64))})
	area.GravityPoint = physics3d.Vec3{X: point.X, Y: point.Y, Z: point.Z}
	return area
}

func areaOverrideMode(value string) physics3d.AreaOverrideMode {
	switch value {
	case "combine":
		return physics3d.AreaOverrideCombine
	case "replace":
		return physics3d.AreaOverrideReplace
	case "add":
		return physics3d.AreaOverrideAdd
	default:
		return physics3d.AreaOverrideNone
	}
}

func gravityFalloff(value string) physics3d.GravityFalloff {
	switch value {
	case "linear":
		return physics3d.GravityFalloffLinear
	case "inverse":
		return physics3d.GravityFalloffInverse
	case "inverseSquare":
		return physics3d.GravityFalloffInverseSquare
	default:
		return physics3d.GravityFalloffNone
	}
}

func body3DMaterialPath(objID string, resolved map[string]any) (string, error) {
	matPath, _ := resolved["material"].(string)
	pmPath, _ := resolved["physicsMaterial"].(string)
	if matPath != "" && pmPath != "" && matPath != pmPath {
		return "", &ComponentError{
			Object:    objID,
			Component: Body3DComponentName,
			Field:     "physicsMaterial",
			Msg:       fmt.Sprintf("cannot set both material (%q) and physicsMaterial (%q) to different paths", matPath, pmPath),
		}
	}
	if pmPath != "" {
		return pmPath, nil
	}
	return matPath, nil
}

func resolveBodyAndColliderLayerMask3D(objID string, colResolved, bodyResolved map[string]any, layers *PhysicsLayerTable) (physics3d.LayerMask, physics3d.LayerMask, error) {
	colLayer, _ := colResolved["layer"].(string)
	colMask, _ := colResolved["mask"].([]string)
	bodyLayer, _ := bodyResolved["layer"].(string)
	bodyMask, _ := bodyResolved["mask"].([]string)

	layerComp := Collider3DComponentName
	layerName := colLayer
	if layerName == "" && bodyLayer != "" {
		layerComp = Body3DComponentName
		layerName = bodyLayer
	}
	maskComp := Collider3DComponentName
	maskNames := colMask
	if len(maskNames) == 0 && len(bodyMask) > 0 {
		maskComp = Body3DComponentName
		maskNames = bodyMask
	}

	var layer physics3d.LayerMask
	if layerName != "" {
		bit, ok := layers.Bit(layerName)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", layerComp, "layer"), objID, layerComp, layerName, false, layers)
		}
		layer = physics3d.LayerBit(bit)
	}
	var mask physics3d.LayerMask
	for i, n := range maskNames {
		if n == "" {
			continue
		}
		bit, ok := layers.Bit(n)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", maskComp, "mask", i), objID, maskComp, n, true, layers)
		}
		mask |= physics3d.LayerBit(bit)
	}
	return layer, mask, nil
}

// setTriMeshSurface sets tm's friction, restitution, static friction and combine modes to s's.
func setTriMeshSurface(tm *physics3d.TriMeshCollider, s physics3d.PhysicsMaterial) {
	tm.Friction, tm.Restitution = s.Friction, s.Restitution
	tm.StaticFriction, tm.FrictionCombine, tm.RestitutionCombine = s.StaticFriction, s.FrictionCombine, s.RestitutionCombine
}

// applyBody3DMassProperties overrides a dynamic body's centre of mass and inertia with the body3d fields the author set; sx, sy and sz scale the centre of mass as they scale the colliders. A field at its [0, 0, 0] default, which the editor's Add Component writes, keeps the value derived from the colliders.
func applyBody3DMassProperties(b *physics3d.Body, resolved map[string]any, sx, sy, sz float32) {
	if c := resolved["centerOfMass"].([3]float64); c != ([3]float64{}) {
		b.SetCenterOfMass(physics3d.Vec3{X: float32(c[0]) * sx, Y: float32(c[1]) * sy, Z: float32(c[2]) * sz})
	}
	in := resolved["inertia"].([3]float64)
	if in == ([3]float64{}) {
		return
	}
	diag := physics3d.Vec3{X: float32(in[0]), Y: float32(in[1]), Z: float32(in[2])}
	r := resolved["inertiaRotation"].([3]float64)
	if q := eulerXYZToQuat3D(float32(r[0]), float32(r[1]), float32(r[2])); q != (physics3d.Quat{}) {
		b.SetInertiaTensor(physics3d.DiagSymMat3(diag).Rotated(q))
		return
	}
	b.SetInertia(diag)
}

// validateBody3DMassFields checks the body3d centre of mass and inertia fields; it returns the offending field and a message, or "" when they are valid. An all-zero field is the unset default.
func validateBody3DMassFields(resolved map[string]any) (string, string) {
	for _, name := range []string{"centerOfMass", "inertia", "inertiaRotation"} {
		v := resolved[name].([3]float64)
		if v == ([3]float64{}) {
			continue
		}
		for i, c := range v {
			if !isFinite64(c) || !isFinite64(float64(float32(c))) {
				return name, fmt.Sprintf("element %d value %v must be finite", i, c)
			}
			if name == "inertia" && c <= 0 {
				return name, fmt.Sprintf("element %d value %v must be > 0, or set all three to 0 to derive inertia from the colliders", i, c)
			}
		}
	}
	if resolved["inertiaRotation"].([3]float64) != ([3]float64{}) && resolved["inertia"].([3]float64) == ([3]float64{}) {
		return "inertiaRotation", "inertiaRotation needs inertia"
	}
	return "", ""
}

func applyBody3DMaterialFields(b *physics3d.Body, resolved, raw map[string]any, hasMat bool) {
	if !hasMat || hasKey(raw, "friction") {
		b.Friction = float32(resolved["friction"].(float64))
	}
	if !hasMat || hasKey(raw, "restitution") {
		b.Restitution = float32(resolved["restitution"].(float64))
	}
	if !hasMat || hasKey(raw, "linearDamping") {
		b.LinearDamping = float32(resolved["linearDamping"].(float64))
	}
	if !hasMat || hasKey(raw, "angularDamping") {
		b.AngularDamping = float32(resolved["angularDamping"].(float64))
	}
}

func body3DAllowedDOFs(resolved map[string]any) physics3d.AllowedDOFs {
	var locks physics3d.AllowedDOFs
	if resolved["lockLinearX"].(bool) {
		locks |= physics3d.LockLinearX
	}
	if resolved["lockLinearY"].(bool) {
		locks |= physics3d.LockLinearY
	}
	if resolved["lockLinearZ"].(bool) {
		locks |= physics3d.LockLinearZ
	}
	if resolved["lockAngularX"].(bool) {
		locks |= physics3d.LockAngularX
	}
	if resolved["lockAngularY"].(bool) {
		locks |= physics3d.LockAngularY
	}
	if resolved["lockAngularZ"].(bool) {
		locks |= physics3d.LockAngularZ
	}
	return locks
}

func body3DSurfaceVel(resolved map[string]any) (lin, ang physics3d.Vec3) {
	lin = physics3d.Vec3{
		X: float32(resolved["surfaceVelX"].(float64)),
		Y: float32(resolved["surfaceVelY"].(float64)),
		Z: float32(resolved["surfaceVelZ"].(float64)),
	}
	ang = physics3d.Vec3{
		X: float32(resolved["surfaceAngVx"].(float64)),
		Y: float32(resolved["surfaceAngVy"].(float64)),
		Z: float32(resolved["surfaceAngVz"].(float64)),
	}
	return lin, ang
}

func hasKey(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func resolvePhysicsComponent(objID, compName string, raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &ComponentError{
			Object:    objID,
			Component: compName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinPhysicsReg().Resolve(compName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return nil, err
	}
	if compName == Collider3DComponentName || compName == Trigger3DComponentName {
		if field, msg := validateShape3DFields(resolved); field != "" {
			return nil, &ComponentError{Object: objID, Component: compName, Field: field, Msg: msg}
		}
	}
	if compName == RagdollBone3DComponentName {
		if g, _ := resolved["group"].(string); g != "" && !ValidGroupName(g) {
			return nil, &ComponentError{
				Object:    objID,
				Component: compName,
				Field:     "group",
				Msg:       fmt.Sprintf("invalid ragdoll group name %q (must start with an ASCII letter or '_' and contain only letters, digits, '_' or '-')", g),
			}
		}
	}
	if compName == Body3DComponentName {
		if field, msg := validateBody3DMassFields(resolved); field != "" {
			return nil, &ComponentError{Object: objID, Component: compName, Field: field, Msg: msg}
		}
	}
	return resolved, nil
}

// buildShape2D builds every collider2d and trigger2d shape but "sprite" and "polygon", which buildSpriteWorldShapes and buildShapes2D build.
func buildShape2D(objID, compName string, resolved map[string]any, wx, wy, asx, asy float32) (physics.Shape, float32, float32, error) {
	shapeKind := resolved["shape"].(string)
	offX := float32(resolved["offsetX"].(float64)) * asx
	offY := float32(resolved["offsetY"].(float64)) * asy
	cx, cy := wx+offX, wy+offY

	switch shapeKind {
	case "chain":
		return buildChainShape2D(objID, compName, resolved, wx, wy, asx, asy)
	case "capsule", "segment":
		x1, y1 := cx+float32(resolved["x1"].(float64))*asx, cy+float32(resolved["y1"].(float64))*asy
		x2, y2 := cx+float32(resolved["x2"].(float64))*asx, cy+float32(resolved["y2"].(float64))*asy
		var shape physics.Shape
		if shapeKind == "capsule" {
			r := float32(resolved["radius"].(float64)) * max(asx, asy)
			if r <= 0 {
				return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for capsule shape"}
			}
			shape = physics.CapsuleShape(physics.Capsule{X1: x1, Y1: y1, X2: x2, Y2: y2, R: r})
		} else {
			shape = physics.SegmentShape(physics.Segment{X1: x1, Y1: y1, X2: x2, Y2: y2})
			if shape.Empty() {
				return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "x2", Msg: "segment endpoints must differ"}
			}
		}
		// The bindings place a shape by its center, so the offset they keep is from the object's origin to the shape's centroid.
		mx, my := shape.Centroid()
		return shape, mx - wx, my - wy, nil
	case "circle":
		r := float32(resolved["radius"].(float64)) * max(asx, asy)
		if r <= 0 {
			return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for circle shape"}
		}
		return physics.CircleShape(physics.Circle{X: cx, Y: cy, R: r}), offX, offY, nil
	default: // "box"
		w := float32(resolved["width"].(float64)) * asx
		h := float32(resolved["height"].(float64)) * asy
		if w <= 0 || h <= 0 {
			return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "width", Msg: "width and height must be positive for box shape"}
		}
		return physics.BoxShape(physics.Box{X: cx - w*0.5, Y: cy - h*0.5, W: w, H: h}), offX, offY, nil
	}
}

func buildShape3D(o *ObjectDoc, compName string, resolved map[string]any, sx, sy, sz float32, cache *physics3DAssetCache) (physics3d.Shape, error) {
	objID := ""
	if o != nil {
		objID = o.ID
	}
	shapeKind := resolved["shape"].(string)
	center := physics3d.Vec3{
		X: float32(resolved["offsetX"].(float64)) * sx,
		Y: float32(resolved["offsetY"].(float64)) * sy,
		Z: float32(resolved["offsetZ"].(float64)) * sz,
	}
	qLocal := colliderLocalRot3D(resolved)
	if entries, _ := resolved["shapes"].([]map[string]any); len(entries) > 0 {
		return buildCompoundShape3D(o, compName, entries, sx, sy, sz, center, qLocal, cache)
	}
	if field, msg := validateShape3DFields(resolved); field != "" {
		return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: field, Msg: msg}
	}
	switch shapeKind {
	case "sphere":
		r := float32(resolved["radius"].(float64)) * max(sx, max(sy, sz))
		if r <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for sphere shape"}
		}
		return physics3d.SphereShape(physics3d.Sphere{Center: center, Radius: r}), nil
	case "capsule":
		r := float32(resolved["radius"].(float64)) * max(sx, sz)
		h := float32(resolved["height"].(float64)) * sy
		if r <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for capsule shape"}
		}
		capShape := physics3d.VerticalCapsule(physics3d.Vec3{}, r, h)
		capShape.A = rotateLocalVec3D(qLocal, capShape.A).Add(center)
		capShape.B = rotateLocalVec3D(qLocal, capShape.B).Add(center)
		return physics3d.CapsuleShape(capShape), nil
	case "cylinder":
		r := float32(resolved["radius"].(float64)) * max(sx, sz)
		h := float32(resolved["height"].(float64)) * sy
		if r <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for cylinder shape"}
		}
		if h <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "height", Msg: "height must be positive for cylinder shape"}
		}
		cyl := physics3d.VerticalCylinder(physics3d.Vec3{}, r, h)
		cyl.A = rotateLocalVec3D(qLocal, cyl.A).Add(center)
		cyl.B = rotateLocalVec3D(qLocal, cyl.B).Add(center)
		return physics3d.CylinderShape(cyl), nil
	case "taperedCapsule":
		rScale := max(sx, sz)
		rA := float32(resolved["radius"].(float64)) * rScale
		rB := float32(resolved["topRadius"].(float64)) * rScale
		h := float32(resolved["height"].(float64)) * sy
		if rA < 0 || rB < 0 || max(rA, rB) <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius or topRadius must be positive for taperedCapsule shape"}
		}
		tc := physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, rA, rB, h)
		tc.A = rotateLocalVec3D(qLocal, tc.A).Add(center)
		tc.B = rotateLocalVec3D(qLocal, tc.B).Add(center)
		return physics3d.TaperedCapsuleShape(tc), nil
	case "taperedCylinder":
		rScale := max(sx, sz)
		rA := float32(resolved["radius"].(float64)) * rScale
		rB := float32(resolved["topRadius"].(float64)) * rScale
		h := float32(resolved["height"].(float64)) * sy
		if rA < 0 || rB < 0 || max(rA, rB) <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius or topRadius must be positive for taperedCylinder shape"}
		}
		if h <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "height", Msg: "height must be positive for taperedCylinder shape"}
		}
		tc := physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, rA, rB, h)
		tc.A = rotateLocalVec3D(qLocal, tc.A).Add(center)
		tc.B = rotateLocalVec3D(qLocal, tc.B).Add(center)
		return physics3d.TaperedCylinderShape(tc), nil
	case "cone":
		r := float32(resolved["radius"].(float64)) * max(sx, sz)
		h := float32(resolved["height"].(float64)) * sy
		if r <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "radius", Msg: "radius must be positive for cone shape"}
		}
		if h <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "height", Msg: "height must be positive for cone shape"}
		}
		tc := physics3d.VerticalCone(physics3d.Vec3{}, r, h)
		tc.A = rotateLocalVec3D(qLocal, tc.A).Add(center)
		tc.B = rotateLocalVec3D(qLocal, tc.B).Add(center)
		return physics3d.TaperedCylinderShape(tc), nil
	case "convex":
		return buildConvexHull3D(o, compName, resolved, sx, sy, sz, center, qLocal, cache)
	default: // "box"
		w := float32(resolved["width"].(float64)) * sx
		h := float32(resolved["height"].(float64)) * sy
		d := float32(resolved["depth"].(float64)) * sz
		if w <= 0 || h <= 0 || d <= 0 {
			return physics3d.Shape{}, &ComponentError{Object: objID, Component: compName, Field: "width", Msg: "width, height, and depth must be positive for box shape"}
		}
		return physics3d.Shape{
			Kind: physics3d.ShapeBox,
			Box: physics3d.Box{
				Center:      center,
				HalfExtents: physics3d.Vec3{X: w * 0.5, Y: h * 0.5, Z: d * 0.5},
			},
			Rot: qLocal,
		}, nil
	}
}

func resolveLayerMask2D(objID, compName string, resolved map[string]any, layers *PhysicsLayerTable) (physics.LayerMask, physics.LayerMask, error) {
	layerName := resolved["layer"].(string)
	maskNames, _ := resolved["mask"].([]string)

	var layer physics.LayerMask
	if layerName != "" {
		bit, ok := layers.Bit(layerName)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", compName, "layer"), objID, compName, layerName, false, layers)
		}
		layer = physics.LayerBit(bit)
	}
	var mask physics.LayerMask
	for i, n := range maskNames {
		if n == "" {
			continue
		}
		bit, ok := layers.Bit(n)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", compName, "mask", i), objID, compName, n, true, layers)
		}
		mask |= physics.LayerBit(bit)
	}
	return layer, mask, nil
}

func resolveLayerMask3D(objID, compName string, resolved map[string]any, layers *PhysicsLayerTable) (physics3d.LayerMask, physics3d.LayerMask, error) {
	layerName := resolved["layer"].(string)
	maskNames, _ := resolved["mask"].([]string)

	var layer physics3d.LayerMask
	if layerName != "" {
		bit, ok := layers.Bit(layerName)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", compName, "layer"), objID, compName, layerName, false, layers)
		}
		layer = physics3d.LayerBit(bit)
	}
	var mask physics3d.LayerMask
	for i, n := range maskNames {
		if n == "" {
			continue
		}
		bit, ok := layers.Bit(n)
		if !ok {
			return 0, 0, unknownLayerErr(0, 0, loaderr.Path("components", compName, "mask", i), objID, compName, n, true, layers)
		}
		mask |= physics3d.LayerBit(bit)
	}
	return layer, mask, nil
}

// Step advances the 2D and 3D physics simulations by dt, resolves collisions and triggers,
// and writes updated positions and rotations back onto the BuiltScene's objects.
func (ps *PhysicsScene) Step(dt time.Duration) {
	if ps == nil || dt <= 0 {
		return
	}
	if ps.Scene != nil {
		ps.Scene.beginStep()
		defer ps.Scene.endStep()
	}
	ps.triggerEvents = ps.triggerEvents[:0]
	for _, b2 := range ps.bindings2D {
		if b2.bo.isDead() {
			continue
		}
		if b2.triggerGroup != nil {
			b2.triggerGroup.beginStep()
		}
		if b2.hasPointGravity && !b2.spriteShape {
			b2.syncTriggerAreaPoint()
		}
	}
	ps.SyncSpriteColliders()

	// 1. Step 2D kinematic bodies against solid 2D bodies (skipping bodies driven by platform controllers or paused by on_screen).
	dtSec := float32(dt.Seconds())
	for _, b2 := range ps.bindings2D {
		if b2.bo.isDead() || b2.isTrigger || b2.characterDriven || b2.kind != "kinematic" || b2.body == nil || ps.isOnScreenPaused2D(b2) {
			continue
		}
		ps.stepKinematic2D(b2, dtSec)
	}

	// 2. Step 2D rigid bodies and sync poses back to query bodies and BuiltObjects.
	if len(ps.Rigid2D.Bodies) > 0 {
		ps.Rigid2D.Step(dt)
		for _, b2 := range ps.bindings2D {
			if b2.bo.isDead() || b2.isTrigger || b2.kind != "dynamic" || b2.rigid == nil || ps.isOnScreenPaused2D(b2) {
				continue
			}
			b2.body.VX = b2.rigid.VX
			b2.body.VY = b2.rigid.VY
			if b2.spriteShape {
				wx, wy := originFromCentroid(b2.rigid.X, b2.rigid.Y, b2.rigid.Angle, b2.centroidLocalX, b2.centroidLocalY)
				syncBuiltObject2D(b2.bo, wx, wy, b2.rigid.Angle)
				shapes, offX, offY, _ := buildSpriteWorldShapes(b2.bo, b2.baseOffsetX, b2.baseOffsetY)
				if len(shapes) > 0 {
					b2.body.Shape = shapes[0]
					ps.syncExtraBodies(b2, shapes[1:])
				} else {
					b2.body.Shape = physics.Shape{}
					ps.syncExtraBodies(b2, nil)
				}
				b2.recordSpriteSnapshot(offX, offY)
			} else {
				syncShape2DToCenter(b2.body, b2.rigid.X, b2.rigid.Y)
				syncBuiltObject2D(b2.bo, b2.rigid.X-b2.offsetX, b2.rigid.Y-b2.offsetY, b2.rigid.Angle)
			}
		}
		ps.handleJointBreakEvents2D()
	}

	// 3. Evaluate 2D triggers against updated 2D body shapes.
	if len(ps.World2D.Triggers) > 0 {
		ps.World2D.StepTriggers()
	}

	// 4. Step 3D kinematic bodies and 3D rigid world.
	if len(ps.bindings3D) > 0 {
		for _, b3 := range ps.bindings3D {
			if b3.bo.isDead() || b3.isTrigger || b3.kind != "kinematic" || b3.body == nil {
				continue
			}
			ps.stepKinematic3D(b3, dtSec)
		}
		ps.World3D.Step(dt)
		for _, b3 := range ps.bindings3D {
			if b3.bo.isDead() || b3.isTrigger || b3.body == nil {
				continue
			}
			if b3.kind == "dynamic" || b3.kind == "kinematic" {
				syncBuiltObject3D(b3.bo, b3.body.Pos, b3.body.Rot)
			}
		}
		ps.handleJointBreakEvents3D()
		for _, ev := range ps.World3D.ContactEvents() {
			if !ev.IsTrigger || ev.BodyA == nil || ev.BodyB == nil {
				continue
			}
			kind := TriggerEnter
			switch ev.Kind {
			case physics3d.ContactStay:
				kind = TriggerStay
			case physics3d.ContactExit:
				kind = TriggerExit
			}
			ps.emit3DTriggerPair(kind, ev.BodyA, ev.BodyB)
		}
	}
}

func (ps *PhysicsScene) emit3DTriggerPair(kind PhysicsTriggerEventKind, a, b *physics3d.Body) {
	dispatch := func(trig, other *physics3d.Body) {
		trigID := ps.bodyID3D[trig.ID]
		otherID := ps.bodyID3D[other.ID]
		if ps.Scene != nil {
			if trigID != "" && ps.Scene.Objects[trigID].isDead() {
				return
			}
			if kind != TriggerExit && otherID != "" {
				if bo := ps.Scene.Objects[otherID]; bo != nil && bo.isDead() {
					return
				}
			}
		}
		ev := PhysicsTriggerEvent{
			Kind:      kind,
			TriggerID: trigID,
			BodyID:    otherID,
			Is3D:      true,
		}
		ps.triggerEvents = append(ps.triggerEvents, ev)
		if ps.OnTrigger != nil {
			ps.OnTrigger(ev)
		}
		if ps.Signals != nil {
			if comp := ps.triggerComp3D[trig.ID]; comp != "" {
				_ = ps.Signals.Emit(trigID, comp+"."+kind.String(), ev)
			}
		}
	}
	if a.IsTrigger {
		dispatch(a, b)
	}
	if b.IsTrigger {
		dispatch(b, a)
	}
}

func (ps *PhysicsScene) stepKinematic2D(b2 *physicsBinding2D, dtSec float32) {
	b := b2.body
	dx := b.VX * dtSec
	dy := b.VY * dtSec
	if dx == 0 && dy == 0 {
		return
	}
	parts := make([]*physics.Body, 0, 1+len(b2.extraBodies))
	parts = append(parts, b)
	parts = append(parts, b2.extraBodies...)
	isSelf := func(other *physics.Body) bool {
		return slices.Contains(parts, other)
	}
	translateAll := func(tx, ty float32) {
		for _, p := range parts {
			p.Translate(tx, ty)
		}
	}

	bounds := b.Shape.Bounds()
	minExtent := min(bounds.W, bounds.H)
	steps := 1
	if minExtent > 0 {
		if sx := int(math.Ceil(math.Abs(float64(dx)) / float64(minExtent*0.5))); sx > steps {
			steps = sx
		}
		if sy := int(math.Ceil(math.Abs(float64(dy)) / float64(minExtent*0.5))); sy > steps {
			steps = sy
		}
	}
	stepDX := dx / float32(steps)
	stepDY := dy / float32(steps)
	var movedX, movedY float32

	for range steps {
		if stepDX != 0 {
			translateAll(stepDX, 0)
			movedX += stepDX
			for _, p := range parts {
				if p.Shape.Empty() {
					continue
				}
				for _, other := range ps.World2D.Bodies {
					if other == nil || isSelf(other) || other.OneWay || !physics.CanCollide(p, other) {
						continue
					}
					if c := physics.TestShapes(p.Shape, other.Shape); c.Hit {
						push := c.NormalX * c.Depth
						translateAll(push, 0)
						movedX += push
						if (stepDX > 0 && c.NormalX < 0) || (stepDX < 0 && c.NormalX > 0) {
							b.VX = 0
							stepDX = 0
						}
					}
				}
			}
		}
		if stepDY != 0 {
			var prevBottomBuf [4]float32
			var prevBottoms []float32
			if len(parts) <= len(prevBottomBuf) {
				prevBottoms = prevBottomBuf[:len(parts)]
			} else {
				prevBottoms = make([]float32, len(parts))
			}
			for i, p := range parts {
				if !p.Shape.Empty() {
					bnd := p.Shape.Bounds()
					prevBottoms[i] = bnd.Y + bnd.H
				}
			}
			translateAll(0, stepDY)
			movedY += stepDY
			for i, p := range parts {
				if p.Shape.Empty() {
					continue
				}
				for _, other := range ps.World2D.Bodies {
					if other == nil || isSelf(other) || !physics.CanCollide(p, other) {
						continue
					}
					if other.OneWay && (stepDY <= 0 || prevBottoms[i] > other.Shape.Bounds().Y+1e-3) {
						continue
					}
					if c := physics.TestShapes(p.Shape, other.Shape); c.Hit {
						push := c.NormalY * c.Depth
						translateAll(0, push)
						movedY += push
						if (stepDY > 0 && c.NormalY < 0) || (stepDY < 0 && c.NormalY > 0) {
							b.VY = 0
							stepDY = 0
						}
					}
				}
			}
		}
	}

	if b2.spriteShape {
		wx, wy, wrot := b2.bo.World.Tx, b2.bo.World.Ty, b2.bo.Doc.Rotation
		if pos, rot, _, _, ok := b2.bo.World.Decompose(); ok {
			wx, wy, wrot = pos.X, pos.Y, rot
		}
		syncBuiltObject2D(b2.bo, wx+movedX, wy+movedY, wrot)
		if b2.rigid != nil {
			b2.rigid.Shape = b.Shape
			if !b.Shape.Empty() {
				b2.rigid.X, b2.rigid.Y = b.Shape.Centroid()
			}
		}
		for i, eb := range b2.extraBodies {
			if i < len(b2.extraRigids) {
				b2.extraRigids[i].Shape = eb.Shape
				if !eb.Shape.Empty() {
					b2.extraRigids[i].X, b2.extraRigids[i].Y = eb.Shape.Centroid()
				}
			}
		}
		b2.recordSpriteSnapshot(b2.offsetX, b2.offsetY)
		return
	}

	if b2.polygonParts != nil {
		wx, wy, wrot, _, _, ok := decomposeTRS(b2.bo.World)
		if !ok {
			wx, wy, wrot = b2.bo.Doc.X, b2.bo.Doc.Y, b2.bo.Doc.Rotation
		}
		cx, cy := wx+b2.offsetX+movedX, wy+b2.offsetY+movedY
		ps.placePolygonParts2D(b2, cx, cy, wrot)
		syncBuiltObject2D(b2.bo, cx-b2.offsetX, cy-b2.offsetY, wrot)
		return
	}

	cx, cy := shapeCenter2D(b.Shape)
	if b2.rigid != nil {
		b2.rigid.X = cx
		b2.rigid.Y = cy
		syncRigidShape2D(b2.rigid)
	}
	wrot := b2.bo.Doc.Rotation
	if _, dr, _, _, ok := b2.bo.World.Decompose(); ok {
		wrot = dr
	}
	syncBuiltObject2D(b2.bo, cx-b2.offsetX, cy-b2.offsetY, wrot)
}

// syncMovedObject2D keeps a 2D physics body, rigid mirror or trigger aligned with bo's
// updated position after a motion behavior moves bo.
func (ps *PhysicsScene) syncMovedObject2D(bo *BuiltObject) {
	if ps == nil || bo == nil || bo.Doc == nil {
		return
	}
	wx, wy, wrot := bo.World.Tx, bo.World.Ty, bo.Doc.Rotation
	if pos, rot, _, _, ok := bo.World.Decompose(); ok {
		wx, wy, wrot = pos.X, pos.Y, rot
	}
	for _, b2 := range ps.bindings2D {
		if b2.bo != bo {
			continue
		}
		if b2.spriteShape {
			continue
		}
		cx, cy := wx+b2.offsetX, wy+b2.offsetY
		if b2.polygonParts != nil {
			ps.placePolygonParts2D(b2, cx, cy, wrot)
			continue
		}
		if b2.body != nil {
			syncShape2DToCenter(b2.body, cx, cy)
		}
		if b2.rigid != nil {
			b2.rigid.X = cx
			b2.rigid.Y = cy
			b2.rigid.Angle = wrot
			syncRigidShape2D(b2.rigid)
		}
		if b2.trigger != nil {
			syncTriggerShape2DToCenter(b2.trigger, cx, cy)
			b2.syncTriggerAreaPoint()
		}
	}
}

func syncTriggerShape2DToCenter(tr *physics.Trigger, cx, cy float32) {
	if tr == nil || tr.Shape.Empty() {
		return
	}
	curX, curY := shapeCenter2D(tr.Shape)
	tr.Shape = tr.Shape.Translated(cx-curX, cy-curY)
}

// removeObject2D removes all 2D physics bodies, rigid bodies, triggers, and joints belonging to or referencing objectID.
func (ps *PhysicsScene) removeObject2D(objectID string) {
	if ps == nil || objectID == "" {
		return
	}
	ps.removeJointsForObject2D(objectID)
	kept := ps.bindings2D[:0]
	for _, b2 := range ps.bindings2D {
		if b2.bo == nil || b2.bo.ID != objectID {
			kept = append(kept, b2)
			continue
		}
		if ps.Scene != nil {
			ps.Scene.clearOnScreenPhysicsBinding(b2)
		}
		if b2.body != nil && ps.World2D != nil {
			ps.World2D.Remove(b2.body)
		}
		for _, eb := range b2.extraBodies {
			if ps.World2D != nil {
				ps.World2D.Remove(eb)
			}
		}
		if b2.rigid != nil && ps.Rigid2D != nil {
			ps.Rigid2D.RemoveBody(b2.rigid)
		}
		for _, er := range b2.extraRigids {
			if ps.Rigid2D != nil {
				ps.Rigid2D.RemoveBody(er)
			}
		}
		if b2.trigger != nil {
			if ps.World2D != nil {
				ps.World2D.RemoveTrigger(b2.trigger)
			}
			if ps.Rigid2D != nil {
				ps.Rigid2D.RemoveTrigger(b2.trigger)
			}
		}
		for _, et := range b2.extraTriggers {
			if ps.World2D != nil {
				ps.World2D.RemoveTrigger(et)
			}
			if ps.Rigid2D != nil {
				ps.Rigid2D.RemoveTrigger(et)
			}
		}
	}
	clear(ps.bindings2D[len(kept):])
	ps.bindings2D = kept
	delete(ps.Bodies2D, objectID)
	delete(ps.CharacterBodies2D, objectID)
	delete(ps.RigidBodies2D, objectID)
	delete(ps.Triggers2D, objectID)
}

// bindingOffset2D returns the local collider center offset for objectID's primary 2D body binding.
func (ps *PhysicsScene) bindingOffset2D(objectID string) (float32, float32) {
	if ps == nil {
		return 0, 0
	}
	for _, b2 := range ps.bindings2D {
		if b2.bo != nil && b2.bo.ID == objectID && !b2.isTrigger {
			return b2.offsetX, b2.offsetY
		}
	}
	return 0, 0
}

// syncCharacterMoved2D updates bo's rigid mirror (and triggers) to match b's post-move shape
// without re-translating b.Shape, preserving bit-for-bit parity with physics.CharacterBody.
func (ps *PhysicsScene) syncCharacterMoved2D(bo *BuiltObject, b *physics.Body) {
	if ps == nil || bo == nil || b == nil || b.Shape.Empty() {
		return
	}
	cx, cy := shapeCenter2D(b.Shape)
	wx, wy, wrot := bo.World.Tx, bo.World.Ty, float32(0)
	if bo.Doc != nil {
		wrot = bo.Doc.Rotation
	}
	if pos, rot, _, _, ok := bo.World.Decompose(); ok {
		wx, wy, wrot = pos.X, pos.Y, rot
	}
	for _, b2 := range ps.bindings2D {
		if b2.bo != bo {
			continue
		}
		if b2.polygonParts != nil {
			// Only a trigger reaches here: checkShape2DOnBody keeps a polygon of several pieces off a platform controller's body.
			ps.placePolygonParts2D(b2, wx+b2.offsetX, wy+b2.offsetY, wrot)
			continue
		}
		if b2.rigid != nil {
			b2.rigid.X = cx
			b2.rigid.Y = cy
			b2.rigid.VX = b.VX
			b2.rigid.VY = b.VY
			syncRigidShape2D(b2.rigid)
		}
		if b2.trigger != nil {
			syncTriggerShape2DToCenter(b2.trigger, wx+b2.offsetX, wy+b2.offsetY)
			b2.syncTriggerAreaPoint()
		}
	}
}

// removeObject3D removes all 3D physics bodies, triggers, triangle meshes, heightfields, and joints belonging to or referencing objectID.
func (ps *PhysicsScene) removeObject3D(objectID string) {
	if ps == nil || objectID == "" {
		return
	}
	ps.removeJointsForObject3D(objectID)
	ps.removeCollisionIgnoresForObject3D(objectID)
	kept := ps.bindings3D[:0]
	for _, b3 := range ps.bindings3D {
		if b3.bo == nil || b3.bo.ID != objectID {
			kept = append(kept, b3)
			continue
		}
		if b3.body != nil {
			if ps.World3D != nil {
				ps.World3D.RemoveBody(b3.body.ID)
			}
			delete(ps.bodyID3D, b3.body.ID)
			delete(ps.triggerComp3D, b3.body.ID)
		}
	}
	clear(ps.bindings3D[len(kept):])
	ps.bindings3D = kept
	delete(ps.Bodies3D, objectID)
	delete(ps.GridMapBodies3D, objectID)
	if tm, ok := ps.TriMeshes3D[objectID]; ok {
		if tm != nil && ps.World3D != nil {
			ps.World3D.RemoveTriMesh(tm.ID)
		}
		delete(ps.TriMeshes3D, objectID)
	}
	if hf, ok := ps.Heightfields3D[objectID]; ok {
		if hf != nil && ps.World3D != nil {
			ps.World3D.RemoveHeightfield(hf.ID)
		}
		delete(ps.Heightfields3D, objectID)
	}
}

func (ps *PhysicsScene) physicsMaterialGetter(resolver AssetResolver) func(string) (*resource.PhysicsMaterial, error) {
	if resolver == nil {
		resolver = ps.resolver
	}
	if ps.pmCache == nil {
		ps.pmCache = make(map[string]*resource.PhysicsMaterial)
	}
	return newPhysicsMaterialGetter(resolver, ps.pmCache)
}

func newPhysicsMaterialGetter(resolver any, cache map[string]*resource.PhysicsMaterial) func(string) (*resource.PhysicsMaterial, error) {
	if cache == nil {
		cache = make(map[string]*resource.PhysicsMaterial)
	}
	return func(matPath string) (*resource.PhysicsMaterial, error) {
		if m, ok := cache[matPath]; ok {
			return m, nil
		}
		pmr, ok := resolver.(PhysicsMaterialResolver)
		if !ok {
			return nil, fmt.Errorf("sceneformat: physics material %q requires a PhysicsMaterialResolver", matPath)
		}
		m, err := pmr.PhysicsMaterial(matPath)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve physics material %q: %w", matPath, err)
		}
		if m == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil physics material for %q", matPath)
		}
		cache[matPath] = m
		return m, nil
	}
}

// addSubtree registers root and its descendants in ps (2D and 3D), rolling back any registered bodies/colliders/triggers if an object fails.
func (ps *PhysicsScene) addSubtree(root *BuiltObject, parentWorld3D math3d.Transform, resolver AssetResolver) error {
	if ps == nil || root == nil {
		return nil
	}
	effResolver := resolver
	assetCache := ps.assetCache
	if effResolver == nil {
		effResolver = ps.resolver
	} else {
		assetCache = newPhysics3DAssetCache(effResolver)
	}
	if assetCache == nil {
		assetCache = newPhysics3DAssetCache(effResolver)
	}
	getPhysicsMat := ps.physicsMaterialGetter(effResolver)

	var added []string
	var pendingJoints2D []*BuiltObject
	var pendingJoints []pendingJoint3D
	var pendingIgnores []*BuiltObject
	var walk func(bo *BuiltObject, pw3D math3d.Transform) error
	walk = func(bo *BuiltObject, pw3D math3d.Transform) error {
		if bo == nil || bo.Doc == nil {
			return nil
		}
		world3D := composeTransform3D(pw3D, ObjectLocalTransform3D(bo.Doc))
		added = append(added, bo.ID)
		if err := ps.buildObject2D(bo, ps.layers, getPhysicsMat); err != nil {
			return err
		}
		if err := ps.buildObject3D(bo, world3D, ps.layers, getPhysicsMat, assetCache); err != nil {
			return err
		}
		if _, hasJoint2D := bo.Doc.Components[Joint2DComponentName]; hasJoint2D {
			pendingJoints2D = append(pendingJoints2D, bo)
		}
		if _, hasJoint := bo.Doc.Components[Joint3DComponentName]; hasJoint {
			pendingJoints = append(pendingJoints, pendingJoint3D{bo: bo, world3D: world3D})
		}
		if _, hasIgnore := bo.Doc.Components[CollisionIgnore3DComponentName]; hasIgnore {
			pendingIgnores = append(pendingIgnores, bo)
		}
		for _, child := range bo.Children {
			if err := walk(child, world3D); err != nil {
				return err
			}
		}
		return nil
	}
	rollback := func() {
		for i := len(added) - 1; i >= 0; i-- {
			ps.removeObject2D(added[i])
			ps.removeObject3D(added[i])
		}
	}
	if err := walk(root, parentWorld3D); err != nil {
		rollback()
		return err
	}
	for _, bo := range pendingJoints2D {
		if err := ps.registerJoint2D(bo); err != nil {
			rollback()
			return err
		}
	}
	for _, pj := range pendingJoints {
		if err := ps.registerJoint3D(pj.bo, pj.world3D); err != nil {
			rollback()
			return err
		}
	}
	for _, bo := range pendingIgnores {
		if err := ps.registerCollisionIgnore3D(bo); err != nil {
			rollback()
			return err
		}
	}
	for _, id := range added {
		if ps.RigidBodies2D[id] != nil {
			if err := ps.rebuildDetachedJoints2D(id); err != nil {
				rollback()
				return err
			}
		}
		if ps.jointTargets().has(id) {
			if err := ps.rebuildDetachedJoints3D(id); err != nil {
				rollback()
				return err
			}
			ps.reapplyCollisionIgnores3D(id)
		}
	}
	return nil
}

// addSingleObjectBodies registers bo's own 2D and 3D bodies, colliders, and triggers
// (without registering joints or recursing into children), returning bo's composed 3D world transform.
func (ps *PhysicsScene) addSingleObjectBodies(bo *BuiltObject, parentWorld3D math3d.Transform, resolver AssetResolver) (math3d.Transform, error) {
	if ps == nil || bo == nil || bo.Doc == nil {
		return parentWorld3D, nil
	}
	effResolver := resolver
	assetCache := ps.assetCache
	if effResolver == nil {
		effResolver = ps.resolver
	} else {
		assetCache = newPhysics3DAssetCache(effResolver)
	}
	if assetCache == nil {
		assetCache = newPhysics3DAssetCache(effResolver)
	}
	getPhysicsMat := ps.physicsMaterialGetter(effResolver)
	world3D := composeTransform3D(parentWorld3D, ObjectLocalTransform3D(bo.Doc))
	if err := ps.buildObject2D(bo, ps.layers, getPhysicsMat); err != nil {
		return math3d.TransformIdentity(), err
	}
	if err := ps.buildObject3D(bo, world3D, ps.layers, getPhysicsMat, assetCache); err != nil {
		ps.removeObject2D(bo.ID)
		return math3d.TransformIdentity(), err
	}
	return world3D, nil
}

// addSingleObject registers only bo's own 2D and 3D physics components (without recursing into children).
func (ps *PhysicsScene) addSingleObject(bo *BuiltObject, parentWorld3D math3d.Transform, resolver AssetResolver) error {
	if ps == nil || bo == nil || bo.Doc == nil {
		return nil
	}
	world3D, err := ps.addSingleObjectBodies(bo, parentWorld3D, resolver)
	if err != nil {
		return err
	}
	if _, hasJoint2D := bo.Doc.Components[Joint2DComponentName]; hasJoint2D {
		if err := ps.registerSingleJoint2D(bo); err != nil {
			ps.removeObject2D(bo.ID)
			ps.removeObject3D(bo.ID)
			return err
		}
	}
	if _, hasJoint := bo.Doc.Components[Joint3DComponentName]; hasJoint {
		if err := ps.registerSingleJoint3D(bo, world3D); err != nil {
			ps.removeObject2D(bo.ID)
			ps.removeObject3D(bo.ID)
			return err
		}
	}
	if ps.RigidBodies2D[bo.ID] != nil {
		if err := ps.rebuildDetachedJoints2D(bo.ID); err != nil {
			ps.removeObject2D(bo.ID)
			ps.removeObject3D(bo.ID)
			return err
		}
	}
	if _, hasIgnore := bo.Doc.Components[CollisionIgnore3DComponentName]; hasIgnore {
		if err := ps.registerSingleCollisionIgnore3D(bo); err != nil {
			ps.removeObject2D(bo.ID)
			ps.removeObject3D(bo.ID)
			return err
		}
	}
	if ps.jointTargets().has(bo.ID) {
		if err := ps.rebuildDetachedJoints3D(bo.ID); err != nil {
			ps.removeObject2D(bo.ID)
			ps.removeObject3D(bo.ID)
			return err
		}
		ps.reapplyCollisionIgnores3D(bo.ID)
	}
	return nil
}

// addPooled2D re-registers a pre-built 2D physicsBinding2D in ps with zero heap allocations.
func (ps *PhysicsScene) addPooled2D(b2 *physicsBinding2D) {
	if ps == nil || b2 == nil || b2.bo == nil {
		return
	}
	id := b2.bo.ID
	if b2.trigger != nil {
		if ps.World2D != nil {
			ps.World2D.AddTrigger(b2.trigger)
		}
		if ps.Rigid2D != nil {
			ps.Rigid2D.AddTrigger(b2.trigger)
		}
		ps.Triggers2D[id] = b2.trigger
	}
	if b2.body != nil {
		if ps.World2D != nil {
			ps.World2D.Add(b2.body)
		}
		ps.Bodies2D[id] = b2.body
	}
	if b2.rigid != nil {
		if ps.Rigid2D != nil {
			ps.Rigid2D.AddBody(b2.rigid)
		}
		ps.RigidBodies2D[id] = b2.rigid
	}
	ps.bindings2D = append(ps.bindings2D, b2)
}

func (ps *PhysicsScene) stepKinematic3D(b3 *physicsBinding3D, dtSec float32) {
	b := b3.body
	delta := b.Vel.Scale(dtSec)
	if delta.LenSq() == 0 {
		return
	}
	b.Pos = b.Pos.Add(delta)
	pushOut := func(c physics3d.Contact) {
		if !c.Hit {
			return
		}
		b.Pos = b.Pos.Add(c.Normal.Scale(c.Depth))
		if vn := b.Vel.Dot(c.Normal); vn < 0 {
			b.Vel = b.Vel.Sub(c.Normal.Scale(vn))
		}
	}
	for _, other := range ps.World3D.Bodies() {
		if other == nil || other == b || other.IsTrigger || !physics3d.CanCollide(b, other) {
			continue
		}
		pushOut(physics3d.TestShapes(b.WorldShape(), other.WorldShape()))
	}
	for _, tm := range ps.World3D.TriMeshes() {
		if tm == nil || !layersMatch3D(b.Layer, b.Mask, tm.Layer, tm.Mask) {
			continue
		}
		pushOut(tm.TestShape(b.WorldShape()))
	}
	for _, hf := range ps.World3D.Heightfields() {
		if hf == nil || !layersMatch3D(b.Layer, b.Mask, hf.Layer, hf.Mask) {
			continue
		}
		pushOut(hf.TestShape(b.WorldShape()))
	}
}

func layersMatch3D(aLayer, aMask, bLayer, bMask physics3d.LayerMask) bool {
	if aLayer == 0 {
		aLayer = physics3d.LayerAll
	}
	if aMask == 0 {
		aMask = physics3d.LayerAll
	}
	if bLayer == 0 {
		bLayer = physics3d.LayerAll
	}
	if bMask == 0 {
		bMask = physics3d.LayerAll
	}
	return (aLayer&bMask) != 0 && (bLayer&aMask) != 0
}

func shapeCenter2D(s physics.Shape) (float32, float32) {
	switch s.Kind {
	case physics.ShapeCircle:
		return s.Circle.X, s.Circle.Y
	case physics.ShapeBox:
		return s.Box.Center()
	case physics.ShapePolygon, physics.ShapeCapsule, physics.ShapeSegment, physics.ShapeChain:
		return s.Centroid()
	default:
		return 0, 0
	}
}

func syncShape2DToCenter(b *physics.Body, cx, cy float32) {
	if b == nil {
		return
	}
	switch b.Shape.Kind {
	case physics.ShapeBox:
		b.Shape.Box.X = cx - b.Shape.Box.W*0.5
		b.Shape.Box.Y = cy - b.Shape.Box.H*0.5
	case physics.ShapeCircle:
		b.Shape.Circle.X = cx
		b.Shape.Circle.Y = cy
	case physics.ShapePolygon, physics.ShapeCapsule, physics.ShapeSegment, physics.ShapeChain:
		ox, oy := b.Shape.Centroid()
		b.Shape = b.Shape.Translated(cx-ox, cy-oy)
	}
}

func syncRigidShape2D(rb *physics.RigidBody) {
	switch rb.Shape.Kind {
	case physics.ShapeBox:
		rb.Shape.Box.X = rb.X - rb.Shape.Box.W*0.5
		rb.Shape.Box.Y = rb.Y - rb.Shape.Box.H*0.5
	case physics.ShapeCircle:
		rb.Shape.Circle.X = rb.X
		rb.Shape.Circle.Y = rb.Y
	case physics.ShapePolygon, physics.ShapeCapsule, physics.ShapeSegment, physics.ShapeChain:
		ox, oy := rb.Shape.Centroid()
		rb.Shape = rb.Shape.Translated(rb.X-ox, rb.Y-oy)
	}
}

func syncBuiltObject2D(bo *BuiltObject, wx, wy, wrot float32) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		bo.Doc.X = wx
		bo.Doc.Y = wy
		bo.Doc.Rotation = wrot
	} else {
		// Convert world position and rotation back into parent's local space.
		if inv, ok := bo.Parent.World.Invert(); ok {
			lp := inv.TransformPoint(math2d.Vec2{X: wx, Y: wy})
			bo.Doc.X = lp.X
			bo.Doc.Y = lp.Y
		} else {
			bo.Doc.X = wx
			bo.Doc.Y = wy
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
	}
	bo.Sync()
}

func builtObjectWorldTransform3D(bo *BuiltObject) math3d.Transform {
	if bo == nil || bo.Doc == nil {
		return math3d.TransformIdentity()
	}
	local := ObjectLocalTransform3D(bo.Doc)
	if bo.Parent == nil || bo.Doc.TopLevel {
		return local
	}
	return composeTransform3D(builtObjectWorldTransform3D(bo.Parent), local)
}

// syncMovedObject3D keeps bo's 3D kinematic bodies and triggers at bo's 3D world transform after a controller moves bo, so the next Step does not pull bo back to where they were. Dynamic and static bodies are left alone.
func (ps *PhysicsScene) syncMovedObject3D(bo *BuiltObject) {
	if ps == nil || bo == nil || bo.Doc == nil {
		return
	}
	var world math3d.Transform
	resolved := false
	for _, b3 := range ps.bindings3D {
		if b3.bo != bo || b3.body == nil || (b3.kind != "kinematic" && !b3.isTrigger) {
			continue
		}
		if !resolved {
			world = builtObjectWorldTransform3D(bo)
			resolved = true
		}
		b3.body.Pos = physics3d.Vec3{X: world.Pos.X, Y: world.Pos.Y, Z: world.Pos.Z}
		b3.body.Rot = physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	}
}

func syncBuiltObject3D(bo *BuiltObject, pos physics3d.Vec3, rot physics3d.Quat) {
	if bo == nil || bo.Doc == nil {
		return
	}
	localPos := pos
	localRot := rot
	if bo.Parent != nil {
		parentWorld := builtObjectWorldTransform3D(bo.Parent)
		parentPos := physics3d.Vec3{X: parentWorld.Pos.X, Y: parentWorld.Pos.Y, Z: parentWorld.Pos.Z}
		parentRot := physics3d.Quat{X: parentWorld.Rot.X, Y: parentWorld.Rot.Y, Z: parentWorld.Rot.Z, W: parentWorld.Rot.W}
		invParentRot := parentRot.Conjugate().Norm()
		rel := invParentRot.RotateVec(pos.Sub(parentPos))
		if parentWorld.Scale.X != 0 {
			rel.X /= parentWorld.Scale.X
		}
		if parentWorld.Scale.Y != 0 {
			rel.Y /= parentWorld.Scale.Y
		}
		if parentWorld.Scale.Z != 0 {
			rel.Z /= parentWorld.Scale.Z
		}
		localPos = rel
		localRot = invParentRot.Mul(rot).Norm()
	}
	bo.Doc.X = localPos.X
	bo.Doc.Y = localPos.Y
	bo.Doc.PosZ = localPos.Z
	rx, ry, rz := quatToEulerXYZ(localRot)
	bo.Doc.RotX = rx
	bo.Doc.RotY = ry
	bo.Doc.RotZ = rz
	bo.Sync()
}

func composeTransform3D(parent, local math3d.Transform) math3d.Transform {
	scaled := physics3d.Vec3{
		X: local.Pos.X * parent.Scale.X,
		Y: local.Pos.Y * parent.Scale.Y,
		Z: local.Pos.Z * parent.Scale.Z,
	}
	pq := physics3d.Quat{X: parent.Rot.X, Y: parent.Rot.Y, Z: parent.Rot.Z, W: parent.Rot.W}
	rotated := pq.RotateVec(scaled)
	return math3d.Transform{
		Pos: math3d.Vec3{
			X: parent.Pos.X + rotated.X,
			Y: parent.Pos.Y + rotated.Y,
			Z: parent.Pos.Z + rotated.Z,
		},
		Rot: parent.Rot.Mul(local.Rot).Norm(),
		Scale: math3d.Vec3{
			X: parent.Scale.X * local.Scale.X,
			Y: parent.Scale.Y * local.Scale.Y,
			Z: parent.Scale.Z * local.Scale.Z,
		},
	}
}

// quatToEulerXYZ converts a unit quaternion representing Rz * Ry * Rx into Euler angles (rx, ry, rz).
func quatToEulerXYZ(q physics3d.Quat) (rx, ry, rz float32) {
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	// Rz * Ry * Rx rotation matrix entries:
	sinp := 2 * (w*y - z*x)
	if sinp >= 1 {
		ry = float32(math.Pi / 2)
	} else if sinp <= -1 {
		ry = float32(-math.Pi / 2)
	} else {
		ry = float32(math.Asin(sinp))
	}
	rx = float32(math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y)))
	rz = float32(math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z)))
	return rx, ry, rz
}

// PhysicsDebugShape2D describes a 2D collider or trigger outline extracted from an ObjectDoc for editor debug drawing.
type PhysicsDebugShape2D struct {
	Shape     physics.Shape
	Angle     float32
	IsTrigger bool
	BodyKind  string // "static", "kinematic", "dynamic", or "" for trigger-only
}

// PhysicsDebugShape3D describes a 3D collider or trigger wireframe extracted from an ObjectDoc for editor debug drawing.
type PhysicsDebugShape3D struct {
	Shape       physics3d.Shape
	TriMesh     *physics3d.TriMeshCollider
	Heightfield *physics3d.HeightfieldCollider
	IsTrigger   bool
	BodyKind    string
}

// ExtractPhysicsDebug2D extracts any 2D collider and trigger shapes from o at its current transform for debug drawing.
func ExtractPhysicsDebug2D(o *ObjectDoc, world *math2d.Affine) []PhysicsDebugShape2D {
	if o == nil || len(o.Components) == 0 {
		return nil
	}
	wx, wy, wrot, sx, sy := o.X, o.Y, o.Rotation, o.EffectiveScaleX(), o.EffectiveScaleY()
	if world != nil {
		if pos, dr, sc, _, ok := world.Decompose(); ok {
			wx, wy, wrot, sx, sy = pos.X, pos.Y, dr, sc.X, sc.Y
		} else {
			wx, wy = world.Tx, world.Ty
		}
	}
	asx := float32(math.Abs(float64(sx)))
	asy := float32(math.Abs(float64(sy)))
	if asx == 0 {
		asx = 1
	}
	if asy == 0 {
		asy = 1
	}

	bodyKind := "static"
	if rawBody, ok := o.Components[Body2DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Body2DComponentName, rawBody); err == nil {
			bodyKind = res["kind"].(string)
		}
	}

	var out []PhysicsDebugShape2D
	if rawCol, ok := o.Components[Collider2DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Collider2DComponentName, rawCol); err == nil {
			if shapes, _, _, err := buildShapes2D(o.ID, Collider2DComponentName, res, wx, wy, asx, asy); err == nil {
				for _, sh := range shapes {
					out = append(out, PhysicsDebugShape2D{
						Shape:     sh,
						Angle:     wrot,
						IsTrigger: res["isTrigger"].(bool),
						BodyKind:  bodyKind,
					})
				}
			}
		}
	}
	if rawTrig, ok := o.Components[Trigger2DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Trigger2DComponentName, rawTrig); err == nil {
			if shapes, _, _, err := buildShapes2D(o.ID, Trigger2DComponentName, res, wx, wy, asx, asy); err == nil {
				for _, sh := range shapes {
					out = append(out, PhysicsDebugShape2D{
						Shape:     sh,
						Angle:     wrot,
						IsTrigger: true,
					})
				}
			}
		}
	}
	return out
}

// ExtractPhysicsDebug3D extracts any 3D collider and trigger shapes from o using its local transform.
func ExtractPhysicsDebug3D(o *ObjectDoc) []PhysicsDebugShape3D {
	if o == nil {
		return nil
	}
	return ExtractPhysicsDebug3DAt(o, ObjectLocalTransform3D(o))
}

// ExtractPhysicsDebug3DAt extracts any 3D collider and trigger shapes from o at the given composed world transform.
func ExtractPhysicsDebug3DAt(o *ObjectDoc, world math3d.Transform) []PhysicsDebugShape3D {
	return ExtractPhysicsDebug3DAtWithResolver(o, world, nil)
}

// ExtractPhysicsDebug3DAtWithResolver extracts any 3D collider and trigger shapes from o at the given composed world transform,
// using resolver (when non-nil) to load glTF models for convex/trimesh colliders and terrains for heightfield colliders.
func ExtractPhysicsDebug3DAtWithResolver(o *ObjectDoc, world math3d.Transform, resolver AssetResolver) []PhysicsDebugShape3D {
	if o == nil || len(o.Components) == 0 {
		return nil
	}
	pos := physics3d.Vec3{X: world.Pos.X, Y: world.Pos.Y, Z: world.Pos.Z}
	rot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	sx := float32(math.Abs(float64(world.Scale.X)))
	sy := float32(math.Abs(float64(world.Scale.Y)))
	sz := float32(math.Abs(float64(world.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}

	bodyKind := "static"
	modelColliders := false
	if rawBody, ok := o.Components[Body3DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Body3DComponentName, rawBody); err == nil {
			bodyKind = res["kind"].(string)
			modelColliders = res["modelColliders"].(bool)
		}
	}

	cache := newPhysics3DAssetCache(resolver)
	var out []PhysicsDebugShape3D
	if _, hasCol := o.Components[Collider3DComponentName]; !hasCol && modelColliders {
		if ms, ok, err := modelBodyShape3D(o, bodyKind, sx, sy, sz, physics3d.PhysicsMaterial{}, cache, false); err == nil && ok {
			if len(ms.ConcaveIndices) > 0 {
				verts := make([]physics3d.Vec3, len(ms.ConcaveVertices))
				for i, v := range ms.ConcaveVertices {
					verts[i] = rot.RotateVec(v).Add(pos)
				}
				if tm := physics3d.NewTriMeshCollider(verts, ms.ConcaveIndices); len(tm.Triangles) > 0 {
					out = append(out, PhysicsDebugShape3D{TriMesh: tm, BodyKind: bodyKind})
				}
			}
			if sh, ok := ms.Shape(); ok {
				out = append(out, PhysicsDebugShape3D{Shape: sh.Transformed(pos, rot), IsTrigger: bodyKind == "trigger", BodyKind: bodyKind})
			}
		}
	}
	if rawCol, ok := o.Components[Collider3DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Collider3DComponentName, rawCol); err == nil {
			isTrig := res["isTrigger"].(bool) || bodyKind == "trigger"
			shapeKind := res["shape"].(string)
			if entries, _ := res["shapes"].([]map[string]any); len(entries) > 0 {
				shapeKind = "compound"
			}
			switch shapeKind {
			case "trimesh":
				if tm, err := buildTriMesh3D(o, Collider3DComponentName, res, world, cache); err == nil {
					out = append(out, PhysicsDebugShape3D{
						TriMesh:   tm,
						IsTrigger: isTrig,
						BodyKind:  bodyKind,
					})
				}
			case "heightfield":
				if hf, err := buildHeightfield3D(o, Collider3DComponentName, res, world, cache); err == nil {
					out = append(out, PhysicsDebugShape3D{
						Heightfield: hf,
						IsTrigger:   isTrig,
						BodyKind:    bodyKind,
					})
				}
			default:
				if sh, err := buildShape3D(o, Collider3DComponentName, res, sx, sy, sz, cache); err == nil {
					out = append(out, PhysicsDebugShape3D{
						Shape:     sh.Transformed(pos, rot),
						IsTrigger: isTrig,
						BodyKind:  bodyKind,
					})
				}
			}
		}
	}
	if rawTrig, ok := o.Components[Trigger3DComponentName]; ok {
		if res, err := resolvePhysicsComponent(o.ID, Trigger3DComponentName, rawTrig); err == nil {
			if sh, err := buildShape3D(o, Trigger3DComponentName, res, sx, sy, sz, cache); err == nil {
				out = append(out, PhysicsDebugShape3D{
					Shape:     sh.Transformed(pos, rot),
					IsTrigger: true,
				})
			}
		}
	}
	return out
}
