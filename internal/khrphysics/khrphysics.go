// Package khrphysics is the JSON form of the KHR_physics_rigid_bodies and KHR_implicit_shapes glTF extensions that gltf.SetPhysicsRigidBodies and scenemodel.ExportGLB both write, so the two writers emit the same property names, order and omissions.
//
// Optional numbers are pointers so a writer can set a zero explicitly; enumerations are plain strings because package gltf, which names them, imports this package.
package khrphysics

// ImplicitShapes is the root KHR_implicit_shapes extension.
type ImplicitShapes struct {
	Shapes []ImplicitShape `json:"shapes"`
}

// ImplicitShape is one KHR_implicit_shapes shape; only the member named by Type is set.
type ImplicitShape struct {
	Name     string    `json:"name,omitempty"`
	Type     string    `json:"type"`
	Sphere   *Sphere   `json:"sphere,omitempty"`
	Box      *Box      `json:"box,omitempty"`
	Capsule  *Capsule  `json:"capsule,omitempty"`
	Cylinder *Cylinder `json:"cylinder,omitempty"`
	Plane    *Plane    `json:"plane,omitempty"`
}

// Sphere is a sphere shape's properties.
type Sphere struct {
	Radius float32 `json:"radius"`
}

// Box is a box shape's properties.
type Box struct {
	Size [3]float32 `json:"size"`
}

// Capsule is a capsule shape's properties.
type Capsule struct {
	Height       float32 `json:"height"`
	RadiusTop    float32 `json:"radiusTop"`
	RadiusBottom float32 `json:"radiusBottom"`
}

// Cylinder is a cylinder shape's properties.
type Cylinder struct {
	Height       float32 `json:"height"`
	RadiusTop    float32 `json:"radiusTop"`
	RadiusBottom float32 `json:"radiusBottom"`
}

// Plane is a plane shape's properties; a zero size is infinite and omitted.
type Plane struct {
	SizeX       float32 `json:"sizeX,omitempty"`
	SizeZ       float32 `json:"sizeZ,omitempty"`
	DoubleSided bool    `json:"doubleSided,omitempty"`
}

// Root is the root KHR_physics_rigid_bodies extension.
type Root struct {
	PhysicsMaterials []Material `json:"physicsMaterials,omitempty"`
	CollisionFilters []Filter   `json:"collisionFilters,omitempty"`
	PhysicsJoints    []Joint    `json:"physicsJoints,omitempty"`
}

// Material is a physics material.
type Material struct {
	Name               string   `json:"name,omitempty"`
	StaticFriction     *float32 `json:"staticFriction,omitempty"`
	DynamicFriction    *float32 `json:"dynamicFriction,omitempty"`
	Restitution        *float32 `json:"restitution,omitempty"`
	FrictionCombine    string   `json:"frictionCombine,omitempty"`
	RestitutionCombine string   `json:"restitutionCombine,omitempty"`
}

// Filter is a collision filter. A nil list is omitted and an empty one is written, since an empty collideWithSystems collides with nothing.
type Filter struct {
	Name                  string   `json:"name,omitempty"`
	CollisionSystems      []string `json:"collisionSystems,omitzero"`
	CollideWithSystems    []string `json:"collideWithSystems,omitzero"`
	NotCollideWithSystems []string `json:"notCollideWithSystems,omitzero"`
}

// Joint is a shareable set of joint limits and drives.
type Joint struct {
	Name   string  `json:"name,omitempty"`
	Limits []Limit `json:"limits,omitempty"`
	Drives []Drive `json:"drives,omitempty"`
}

// Limit is one joint limit.
type Limit struct {
	LinearAxes  []int    `json:"linearAxes,omitempty"`
	AngularAxes []int    `json:"angularAxes,omitempty"`
	Min         *float32 `json:"min,omitempty"`
	Max         *float32 `json:"max,omitempty"`
	Stiffness   *float32 `json:"stiffness,omitempty"`
	Damping     *float32 `json:"damping,omitempty"`
}

// Drive is one joint drive.
type Drive struct {
	Type           string   `json:"type"`
	Mode           string   `json:"mode"`
	Axis           int      `json:"axis"`
	MaxForce       *float32 `json:"maxForce,omitempty"`
	PositionTarget *float32 `json:"positionTarget,omitempty"`
	VelocityTarget *float32 `json:"velocityTarget,omitempty"`
	Stiffness      *float32 `json:"stiffness,omitempty"`
	Damping        *float32 `json:"damping,omitempty"`
}

// Node is a node's KHR_physics_rigid_bodies extension.
type Node struct {
	Motion   *Motion    `json:"motion,omitempty"`
	Collider *Collider  `json:"collider,omitempty"`
	Trigger  *Trigger   `json:"trigger,omitempty"`
	Joint    *NodeJoint `json:"joint,omitempty"`
}

// Motion is a node's rigid body motion.
type Motion struct {
	IsKinematic        bool        `json:"isKinematic,omitempty"`
	Mass               *float32    `json:"mass,omitempty"`
	CenterOfMass       *[3]float32 `json:"centerOfMass,omitempty"`
	InertiaDiagonal    *[3]float32 `json:"inertiaDiagonal,omitempty"`
	InertiaOrientation *[4]float32 `json:"inertiaOrientation,omitempty"`
	LinearVelocity     *[3]float32 `json:"linearVelocity,omitempty"`
	AngularVelocity    *[3]float32 `json:"angularVelocity,omitempty"`
	GravityFactor      *float32    `json:"gravityFactor,omitempty"`
}

// Geometry is a collider's or trigger's geometry; exactly one of Shape, Mesh and Node is set.
type Geometry struct {
	Shape      *int `json:"shape,omitempty"`
	Mesh       *int `json:"mesh,omitempty"`
	Node       *int `json:"node,omitempty"`
	ConvexHull bool `json:"convexHull,omitempty"`
}

// Collider is a node's collider.
type Collider struct {
	Geometry        Geometry `json:"geometry"`
	PhysicsMaterial *int     `json:"physicsMaterial,omitempty"`
	CollisionFilter *int     `json:"collisionFilter,omitempty"`
}

// Trigger is a node's trigger: Geometry, or for a compound trigger Nodes.
type Trigger struct {
	Geometry        *Geometry `json:"geometry,omitempty"`
	Nodes           []int     `json:"nodes,omitempty"`
	CollisionFilter *int      `json:"collisionFilter,omitempty"`
}

// NodeJoint is a node's joint.
type NodeJoint struct {
	ConnectedNode   int  `json:"connectedNode"`
	Joint           int  `json:"joint"`
	EnableCollision bool `json:"enableCollision,omitempty"`
}
