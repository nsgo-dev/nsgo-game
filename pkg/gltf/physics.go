package gltf

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// ExtPhysicsRigidBodies is the glTF extension that declares rigid body motions, colliders, triggers, physics materials, collision filters and joints (Khronos draft, KhronosGroup/glTF#2424).
	ExtPhysicsRigidBodies = "KHR_physics_rigid_bodies"
	// ExtImplicitShapes is the glTF extension that declares the sphere, box, capsule, cylinder and plane shapes KHR_physics_rigid_bodies colliders reference (Khronos draft, KhronosGroup/glTF#2370).
	ExtImplicitShapes = "KHR_implicit_shapes"
)

const fixPhysicsRigidBodies = "export the model again with valid KHR_physics_rigid_bodies and KHR_implicit_shapes data (indices in range, finite numbers, the shapes the draft specification allows)"

// ImplicitShapeType names a KHR_implicit_shapes shape type.
type ImplicitShapeType string

const (
	// ImplicitSphere is a sphere centered on the node origin.
	ImplicitSphere ImplicitShapeType = "sphere"
	// ImplicitBox is an axis-aligned box centered on the node origin.
	ImplicitBox ImplicitShapeType = "box"
	// ImplicitCapsule is the convex hull of two spheres on the node's Y axis.
	ImplicitCapsule ImplicitShapeType = "capsule"
	// ImplicitCylinder is the convex hull of two discs in the XZ plane on the node's Y axis.
	ImplicitCylinder ImplicitShapeType = "cylinder"
	// ImplicitPlane is a plane through the node origin with its normal along +Y.
	ImplicitPlane ImplicitShapeType = "plane"
)

// ImplicitShape is one KHR_implicit_shapes shape in the local space of the node whose collider or trigger references it. Only the fields of its Type are set; a type this package does not know keeps its JSON in Raw.
type ImplicitShape struct {
	Name string
	Type ImplicitShapeType
	// Radius is the sphere radius.
	Radius float32
	// Size is the box's full extent along each axis.
	Size math3d.Vec3
	// Height is the distance between a capsule's sphere centers, or a cylinder's height.
	Height float32
	// RadiusTop and RadiusBottom are the capsule's sphere radii, or the cylinder's disc radii, at +Y and -Y.
	RadiusTop    float32
	RadiusBottom float32
	// SizeX and SizeZ are the plane's extents; zero means infinite along that axis.
	SizeX float32
	SizeZ float32
	// DoubleSided reports whether the plane collides on both sides rather than only from +Y.
	DoubleSided bool
	// Raw is the shape's JSON.
	Raw json.RawMessage
}

// PhysicsGeometry is the geometry of a collider or trigger, in the space of the node that has the collider or trigger: exactly one of Shape (an index into PhysicsRigidBodies.Shapes), Mesh (an index into Document.Meshes) and Node (an index into Document.Nodes whose meshes, with its descendants', give the geometry) is >= 0. The draft names a mesh since January 2026 and a node before then; both are read.
type PhysicsGeometry struct {
	Shape int
	Mesh  int
	Node  int
	// ConvexHull asks for the convex hull of the geometry rather than its triangles.
	ConvexHull bool
}

// PhysicsMotion makes a node, with the descendants that have no motion of their own, one dynamic or kinematic rigid body. Values are in the node's space.
type PhysicsMotion struct {
	IsKinematic bool
	// Mass is in kilograms; HasMass is false when the engine should derive it from the colliders. Zero means infinite.
	Mass    float32
	HasMass bool
	// CenterOfMass is set when HasCenterOfMass is true.
	CenterOfMass    math3d.Vec3
	HasCenterOfMass bool
	// InertiaDiagonal holds the principal moments of inertia in kg*m^2, set when HasInertia is true; a zero component means infinite. InertiaOrientation rotates the principal axes into node space (identity when omitted).
	InertiaDiagonal    math3d.Vec3
	HasInertia         bool
	InertiaOrientation math3d.Quat
	// LinearVelocity (m/s) and AngularVelocity (rad/s) are the initial velocities.
	LinearVelocity  math3d.Vec3
	AngularVelocity math3d.Vec3
	// GravityFactor scales gravity on the body (1 when omitted).
	GravityFactor float32
}

// PhysicsCollider is a node's solid collision geometry. PhysicsMaterial and CollisionFilter index PhysicsRigidBodies.Materials and CollisionFilters, or are -1.
type PhysicsCollider struct {
	Geometry        PhysicsGeometry
	PhysicsMaterial int
	CollisionFilter int
}

// PhysicsTrigger is a node's sensor volume: either Geometry, or for a compound trigger HasGeometry false and Nodes, the descendant trigger nodes that make it up. CollisionFilter is an index into PhysicsRigidBodies.CollisionFilters, or -1.
type PhysicsTrigger struct {
	Geometry        PhysicsGeometry
	HasGeometry     bool
	Nodes           []int
	CollisionFilter int
}

// PhysicsNodeJoint constrains its node's attachment frame to ConnectedNode's. Joint indexes PhysicsRigidBodies.Joints; EnableCollision lets the two bodies collide.
type PhysicsNodeJoint struct {
	ConnectedNode   int
	Joint           int
	EnableCollision bool
}

// NodePhysics holds the KHR_physics_rigid_bodies properties of Document.Nodes[Node]; a nil pointer is an absent property.
type NodePhysics struct {
	Node     int
	Motion   *PhysicsMotion
	Collider *PhysicsCollider
	Trigger  *PhysicsTrigger
	Joint    *PhysicsNodeJoint
}

// PhysicsCombine names how two physics materials combine a friction or restitution value; empty when the material leaves it to the engine.
type PhysicsCombine string

const (
	PhysicsCombineAverage  PhysicsCombine = "average"
	PhysicsCombineMinimum  PhysicsCombine = "minimum"
	PhysicsCombineMaximum  PhysicsCombine = "maximum"
	PhysicsCombineMultiply PhysicsCombine = "multiply"
)

// PhysicsMaterial describes a collider's contact response.
type PhysicsMaterial struct {
	Name               string
	StaticFriction     float32
	DynamicFriction    float32
	Restitution        float32
	FrictionCombine    PhysicsCombine
	RestitutionCombine PhysicsCombine
}

// PhysicsCollisionFilter names the collision systems a collider belongs to and the ones it collides with (CollideWithSystems) or does not (NotCollideWithSystems); at most one of the two is set.
type PhysicsCollisionFilter struct {
	Name                  string
	CollisionSystems      []string
	CollideWithSystems    []string
	NotCollideWithSystems []string
}

// PhysicsJointLimit restricts the relative motion of a joint's attachment frames along LinearAxes (meters) or about AngularAxes (radians); exactly one of the two is set, each axis 0 (X), 1 (Y) or 2 (Z). A bound with Has* false is unbounded. Without HasStiffness the limit is hard.
type PhysicsJointLimit struct {
	LinearAxes   []int
	AngularAxes  []int
	Min          float32
	HasMin       bool
	Max          float32
	HasMax       bool
	Stiffness    float32
	HasStiffness bool
	Damping      float32
}

// PhysicsDriveType says whether a joint drive pushes along (linear) or about (angular) its axis.
type PhysicsDriveType string

const (
	PhysicsDriveLinear  PhysicsDriveType = "linear"
	PhysicsDriveAngular PhysicsDriveType = "angular"
)

// PhysicsDriveMode says whether a drive's spring equation gives a force or an acceleration (a force scaled by the driven axis's effective mass).
type PhysicsDriveMode string

const (
	PhysicsDriveForce        PhysicsDriveMode = "force"
	PhysicsDriveAcceleration PhysicsDriveMode = "acceleration"
)

// PhysicsJointDrive is a damped spring on one axis of a joint: force = Stiffness*(PositionTarget-position) + Damping*(VelocityTarget-velocity), limited to MaxForce when HasMaxForce is set. Type and Mode keep values a later draft may add.
type PhysicsJointDrive struct {
	Type           PhysicsDriveType
	Mode           PhysicsDriveMode
	Axis           int
	MaxForce       float32
	HasMaxForce    bool
	PositionTarget float32
	VelocityTarget float32
	Stiffness      float32
	Damping        float32
}

// PhysicsJoint is a shareable set of limits and drives that node joints reference.
type PhysicsJoint struct {
	Name   string
	Limits []PhysicsJointLimit
	Drives []PhysicsJointDrive
}

// PhysicsRigidBodies is a document's KHR_physics_rigid_bodies data with the KHR_implicit_shapes shapes its geometries reference. Nodes lists, in node order, every node that has the extension.
type PhysicsRigidBodies struct {
	Materials        []PhysicsMaterial
	CollisionFilters []PhysicsCollisionFilter
	Joints           []PhysicsJoint
	Shapes           []ImplicitShape
	Nodes            []NodePhysics
}

// Node returns the physics properties of Document.Nodes[node], or nil when it has none.
func (p *PhysicsRigidBodies) Node(node int) *NodePhysics {
	if p == nil {
		return nil
	}
	lo, hi := 0, len(p.Nodes)
	for lo < hi {
		mid := (lo + hi) / 2
		switch {
		case p.Nodes[mid].Node == node:
			return &p.Nodes[mid]
		case p.Nodes[mid].Node < node:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return nil
}

type rawPhysicsRoot struct {
	PhysicsMaterials []json.RawMessage `json:"physicsMaterials"`
	CollisionFilters []json.RawMessage `json:"collisionFilters"`
	PhysicsJoints    []json.RawMessage `json:"physicsJoints"`
}

type rawPhysicsMaterial struct {
	Name               string   `json:"name"`
	StaticFriction     *float32 `json:"staticFriction"`
	DynamicFriction    *float32 `json:"dynamicFriction"`
	Restitution        *float32 `json:"restitution"`
	FrictionCombine    string   `json:"frictionCombine"`
	RestitutionCombine string   `json:"restitutionCombine"`
}

type rawPhysicsFilter struct {
	Name                  string   `json:"name"`
	CollisionSystems      []string `json:"collisionSystems"`
	CollideWithSystems    []string `json:"collideWithSystems"`
	NotCollideWithSystems []string `json:"notCollideWithSystems"`
}

type rawPhysicsJoint struct {
	Name   string            `json:"name"`
	Limits []json.RawMessage `json:"limits"`
	Drives []json.RawMessage `json:"drives"`
}

type rawPhysicsLimit struct {
	LinearAxes  []int    `json:"linearAxes"`
	AngularAxes []int    `json:"angularAxes"`
	Min         *float32 `json:"min"`
	Max         *float32 `json:"max"`
	Stiffness   *float32 `json:"stiffness"`
	Damping     *float32 `json:"damping"`
}

type rawPhysicsDrive struct {
	Type           *string  `json:"type"`
	Mode           *string  `json:"mode"`
	Axis           *int     `json:"axis"`
	MaxForce       *float32 `json:"maxForce"`
	PositionTarget *float32 `json:"positionTarget"`
	VelocityTarget *float32 `json:"velocityTarget"`
	Stiffness      *float32 `json:"stiffness"`
	Damping        *float32 `json:"damping"`
}

type rawNodePhysics struct {
	Motion   json.RawMessage `json:"motion"`
	Collider json.RawMessage `json:"collider"`
	Trigger  json.RawMessage `json:"trigger"`
	Joint    json.RawMessage `json:"joint"`
}

type rawPhysicsMotion struct {
	IsKinematic        bool      `json:"isKinematic"`
	Mass               *float32  `json:"mass"`
	CenterOfMass       []float32 `json:"centerOfMass"`
	InertiaDiagonal    []float32 `json:"inertiaDiagonal"`
	InertiaOrientation []float32 `json:"inertiaOrientation"`
	LinearVelocity     []float32 `json:"linearVelocity"`
	AngularVelocity    []float32 `json:"angularVelocity"`
	GravityFactor      *float32  `json:"gravityFactor"`
}

type rawPhysicsGeometry struct {
	Shape      *int `json:"shape"`
	Mesh       *int `json:"mesh"`
	Node       *int `json:"node"`
	ConvexHull bool `json:"convexHull"`
}

type rawPhysicsCollider struct {
	Geometry        json.RawMessage `json:"geometry"`
	PhysicsMaterial *int            `json:"physicsMaterial"`
	CollisionFilter *int            `json:"collisionFilter"`
}

type rawPhysicsTrigger struct {
	Geometry        json.RawMessage `json:"geometry"`
	Nodes           []int           `json:"nodes"`
	CollisionFilter *int            `json:"collisionFilter"`
}

type rawPhysicsNodeJoint struct {
	ConnectedNode   *int `json:"connectedNode"`
	Joint           *int `json:"joint"`
	EnableCollision bool `json:"enableCollision"`
}

type rawImplicitShapes struct {
	Shapes []json.RawMessage `json:"shapes"`
}

type rawImplicitShape struct {
	Name     string          `json:"name"`
	Type     *string         `json:"type"`
	Sphere   json.RawMessage `json:"sphere"`
	Box      json.RawMessage `json:"box"`
	Capsule  json.RawMessage `json:"capsule"`
	Cylinder json.RawMessage `json:"cylinder"`
	Plane    json.RawMessage `json:"plane"`
}

type rawImplicitRound struct {
	Radius       *float32 `json:"radius"`
	Height       *float32 `json:"height"`
	RadiusTop    *float32 `json:"radiusTop"`
	RadiusBottom *float32 `json:"radiusBottom"`
}

type rawImplicitBox struct {
	Size []float32 `json:"size"`
}

type rawImplicitPlane struct {
	SizeX       *float32 `json:"sizeX"`
	SizeZ       *float32 `json:"sizeZ"`
	DoubleSided bool     `json:"doubleSided"`
}

// PhysicsRigidBodies parses the document's KHR_physics_rigid_bodies extension, root and node parts, with the KHR_implicit_shapes shapes it references. It returns nil and no error when neither extension is present, and an error naming the field when an index is out of range, a number is not finite or out of the draft schema's range, or a required property is missing. Load runs it when either extension is in extensionsRequired. The raw JSON stays in Document.Extensions and Node.Extensions.
func (d *Document) PhysicsRigidBodies() (*PhysicsRigidBodies, error) {
	if d == nil {
		return nil, fmt.Errorf("gltf: nil document")
	}
	rawRoot, hasRoot := d.Extensions[ExtPhysicsRigidBodies]
	rawShapes, hasShapes := d.Extensions[ExtImplicitShapes]
	hasNodes := false
	for i := range d.Nodes {
		if _, ok := d.Nodes[i].Extensions[ExtPhysicsRigidBodies]; ok {
			hasNodes = true
			break
		}
	}
	if !hasRoot && !hasShapes && !hasNodes {
		return nil, nil
	}
	out := &PhysicsRigidBodies{}
	if hasShapes {
		shapes, err := parseImplicitShapes(rawShapes)
		if err != nil {
			return nil, err
		}
		out.Shapes = shapes
	}
	if hasRoot {
		if err := out.parseRoot(rawRoot); err != nil {
			return nil, err
		}
	}
	for i := range d.Nodes {
		raw, ok := d.Nodes[i].Extensions[ExtPhysicsRigidBodies]
		if !ok {
			continue
		}
		np, err := out.parseNode(d, i, raw)
		if err != nil {
			return nil, err
		}
		out.Nodes = append(out.Nodes, np)
	}
	for _, np := range out.Nodes {
		if np.Trigger == nil || np.Trigger.HasGeometry {
			continue
		}
		for k, child := range np.Trigger.Nodes {
			p := loaderr.Path("nodes", np.Node, "extensions", ExtPhysicsRigidBodies, "trigger", "nodes", k)
			if !d.isDescendant(child, np.Node) {
				return nil, loaderr.Errorf(p, fixPhysicsRigidBodies, "gltf: compound trigger node %d is not a descendant of node %d", child, np.Node)
			}
			if c := out.Node(child); c == nil || c.Trigger == nil || !c.Trigger.HasGeometry {
				return nil, loaderr.Errorf(p, fixPhysicsRigidBodies, "gltf: compound trigger node %d has no trigger geometry", child)
			}
		}
	}
	return out, nil
}

// isDescendant reports whether node lies below ancestor in the node hierarchy.
func (d *Document) isDescendant(node, ancestor int) bool {
	for steps, p := 0, d.Nodes[node].Parent; p >= 0 && p < len(d.Nodes) && steps < len(d.Nodes); steps, p = steps+1, d.Nodes[p].Parent {
		if p == ancestor {
			return true
		}
	}
	return false
}

func physicsErrorf(path, format string, args ...any) error {
	return loaderr.Errorf(path, fixPhysicsRigidBodies, "gltf: "+format, args...)
}

func parseImplicitShapes(raw json.RawMessage) ([]ImplicitShape, error) {
	base := loaderr.Path("extensions", ExtImplicitShapes)
	if !isJSONObject(raw) {
		return nil, physicsErrorf(base, "%s must be a JSON object", ExtImplicitShapes)
	}
	var root rawImplicitShapes
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, physicsErrorf(base, "parse %s: %w", ExtImplicitShapes, err)
	}
	if root.Shapes == nil {
		return nil, physicsErrorf(loaderr.Join(base, "shapes"), "%s shapes must be an array", ExtImplicitShapes)
	}
	shapes := make([]ImplicitShape, len(root.Shapes))
	for i, rs := range root.Shapes {
		p := loaderr.Join(base, "shapes", i)
		if !isJSONObject(rs) {
			return nil, physicsErrorf(p, "shape must be a JSON object")
		}
		var s rawImplicitShape
		if err := json.Unmarshal(rs, &s); err != nil {
			return nil, physicsErrorf(p, "parse shape: %w", err)
		}
		if s.Type == nil || *s.Type == "" {
			return nil, physicsErrorf(loaderr.Join(p, "type"), "shape is missing its type")
		}
		shape := ImplicitShape{Name: s.Name, Type: ImplicitShapeType(*s.Type), Raw: cloneRawMessage(rs)}
		var err error
		switch shape.Type {
		case ImplicitSphere:
			shape.Radius = 0.5
			err = parseImplicitRound(s.Sphere, loaderr.Join(p, "sphere"), &shape)
		case ImplicitBox:
			shape.Size = math3d.Vec3One()
			if len(s.Box) > 0 && !isJSONNull(s.Box) {
				var b rawImplicitBox
				if err := json.Unmarshal(s.Box, &b); err != nil {
					return nil, physicsErrorf(loaderr.Join(p, "box"), "parse box: %w", err)
				}
				if b.Size != nil {
					v, ok := vec3From(b.Size)
					if !ok || v.X <= 0 || v.Y <= 0 || v.Z <= 0 {
						return nil, physicsErrorf(loaderr.Join(p, "box", "size"), "box size must be 3 finite numbers > 0")
					}
					shape.Size = v
				}
			}
		case ImplicitCapsule, ImplicitCylinder:
			shape.Height, shape.RadiusTop, shape.RadiusBottom = 0.5, 0.25, 0.25
			field := "capsule"
			sub := s.Capsule
			if shape.Type == ImplicitCylinder {
				field, sub = "cylinder", s.Cylinder
			}
			err = parseImplicitRound(sub, loaderr.Join(p, field), &shape)
		case ImplicitPlane:
			if len(s.Plane) > 0 && !isJSONNull(s.Plane) {
				var pl rawImplicitPlane
				if err := json.Unmarshal(s.Plane, &pl); err != nil {
					return nil, physicsErrorf(loaderr.Join(p, "plane"), "parse plane: %w", err)
				}
				for _, f := range []struct {
					name string
					v    *float32
					dst  *float32
				}{{"sizeX", pl.SizeX, &shape.SizeX}, {"sizeZ", pl.SizeZ, &shape.SizeZ}} {
					if f.v == nil {
						continue
					}
					if !finite32(*f.v) || *f.v <= 0 {
						return nil, physicsErrorf(loaderr.Join(p, "plane", f.name), "plane %s must be finite and > 0", f.name)
					}
					*f.dst = *f.v
				}
				shape.DoubleSided = pl.DoubleSided
			}
		}
		if err != nil {
			return nil, err
		}
		shapes[i] = shape
	}
	return shapes, nil
}

// parseImplicitRound reads a sphere, capsule or cylinder object into shape, keeping the defaults already in shape for absent fields.
func parseImplicitRound(raw json.RawMessage, p string, shape *ImplicitShape) error {
	if len(raw) == 0 || isJSONNull(raw) {
		return nil
	}
	var r rawImplicitRound
	if err := json.Unmarshal(raw, &r); err != nil {
		return physicsErrorf(p, "parse %s: %w", shape.Type, err)
	}
	positive := func(name string, v *float32, dst *float32, allowZero bool) error {
		if v == nil {
			return nil
		}
		if !finite32(*v) || *v < 0 || (*v == 0 && !allowZero) {
			if allowZero {
				return physicsErrorf(loaderr.Join(p, name), "%s %s must be finite and >= 0", shape.Type, name)
			}
			return physicsErrorf(loaderr.Join(p, name), "%s %s must be finite and > 0", shape.Type, name)
		}
		*dst = *v
		return nil
	}
	if shape.Type == ImplicitSphere {
		return positive("radius", r.Radius, &shape.Radius, false)
	}
	if err := positive("height", r.Height, &shape.Height, false); err != nil {
		return err
	}
	if err := positive("radiusTop", r.RadiusTop, &shape.RadiusTop, true); err != nil {
		return err
	}
	if err := positive("radiusBottom", r.RadiusBottom, &shape.RadiusBottom, true); err != nil {
		return err
	}
	if shape.RadiusTop == 0 && shape.RadiusBottom == 0 {
		return physicsErrorf(p, "%s needs a radius > 0 at one end at least", shape.Type)
	}
	return nil
}

func vec3From(v []float32) (math3d.Vec3, bool) {
	if len(v) != 3 || !finite32(v[0]) || !finite32(v[1]) || !finite32(v[2]) {
		return math3d.Vec3{}, false
	}
	return math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}, true
}

func parseCombine(s, p string) (PhysicsCombine, error) {
	switch c := PhysicsCombine(s); c {
	case "", PhysicsCombineAverage, PhysicsCombineMinimum, PhysicsCombineMaximum, PhysicsCombineMultiply:
		return c, nil
	default:
		return "", physicsErrorf(p, "combine mode %q must be average, minimum, maximum or multiply", s)
	}
}

func (out *PhysicsRigidBodies) parseRoot(raw json.RawMessage) error {
	base := loaderr.Path("extensions", ExtPhysicsRigidBodies)
	if !isJSONObject(raw) {
		return physicsErrorf(base, "%s must be a JSON object", ExtPhysicsRigidBodies)
	}
	var root rawPhysicsRoot
	if err := json.Unmarshal(raw, &root); err != nil {
		return physicsErrorf(base, "parse %s: %w", ExtPhysicsRigidBodies, err)
	}
	out.Materials = make([]PhysicsMaterial, len(root.PhysicsMaterials))
	for i, rm := range root.PhysicsMaterials {
		p := loaderr.Join(base, "physicsMaterials", i)
		var m rawPhysicsMaterial
		if !isJSONObject(rm) {
			return physicsErrorf(p, "physics material must be a JSON object")
		}
		if err := json.Unmarshal(rm, &m); err != nil {
			return physicsErrorf(p, "parse physics material: %w", err)
		}
		mat := PhysicsMaterial{Name: m.Name, StaticFriction: 0.6, DynamicFriction: 0.6}
		for _, f := range []struct {
			name string
			v    *float32
			dst  *float32
		}{{"staticFriction", m.StaticFriction, &mat.StaticFriction}, {"dynamicFriction", m.DynamicFriction, &mat.DynamicFriction}, {"restitution", m.Restitution, &mat.Restitution}} {
			if f.v == nil {
				continue
			}
			if !finite32(*f.v) || *f.v < 0 {
				return physicsErrorf(loaderr.Join(p, f.name), "%s must be finite and >= 0", f.name)
			}
			*f.dst = *f.v
		}
		var err error
		if mat.FrictionCombine, err = parseCombine(m.FrictionCombine, loaderr.Join(p, "frictionCombine")); err != nil {
			return err
		}
		if mat.RestitutionCombine, err = parseCombine(m.RestitutionCombine, loaderr.Join(p, "restitutionCombine")); err != nil {
			return err
		}
		out.Materials[i] = mat
	}
	out.CollisionFilters = make([]PhysicsCollisionFilter, len(root.CollisionFilters))
	for i, rf := range root.CollisionFilters {
		p := loaderr.Join(base, "collisionFilters", i)
		var f rawPhysicsFilter
		if !isJSONObject(rf) {
			return physicsErrorf(p, "collision filter must be a JSON object")
		}
		if err := json.Unmarshal(rf, &f); err != nil {
			return physicsErrorf(p, "parse collision filter: %w", err)
		}
		if f.CollideWithSystems != nil && f.NotCollideWithSystems != nil {
			return physicsErrorf(p, "collision filter sets both collideWithSystems and notCollideWithSystems; keep one")
		}
		out.CollisionFilters[i] = PhysicsCollisionFilter(f)
	}
	out.Joints = make([]PhysicsJoint, len(root.PhysicsJoints))
	for i, rj := range root.PhysicsJoints {
		p := loaderr.Join(base, "physicsJoints", i)
		var j rawPhysicsJoint
		if !isJSONObject(rj) {
			return physicsErrorf(p, "physics joint must be a JSON object")
		}
		if err := json.Unmarshal(rj, &j); err != nil {
			return physicsErrorf(p, "parse physics joint: %w", err)
		}
		joint := PhysicsJoint{Name: j.Name}
		for k, rl := range j.Limits {
			limit, err := parsePhysicsLimit(rl, loaderr.Join(p, "limits", k))
			if err != nil {
				return err
			}
			joint.Limits = append(joint.Limits, limit)
		}
		for k, rd := range j.Drives {
			drive, err := parsePhysicsDrive(rd, loaderr.Join(p, "drives", k))
			if err != nil {
				return err
			}
			joint.Drives = append(joint.Drives, drive)
		}
		out.Joints[i] = joint
	}
	return nil
}

func parseAxes(axes []int, p string) error {
	if len(axes) == 0 || len(axes) > 3 {
		return physicsErrorf(p, "axes must list 1 to 3 axes")
	}
	seen := [3]bool{}
	for _, a := range axes {
		if a < 0 || a > 2 {
			return physicsErrorf(p, "axis %d must be 0 (X), 1 (Y) or 2 (Z)", a)
		}
		if seen[a] {
			return physicsErrorf(p, "axis %d is listed twice", a)
		}
		seen[a] = true
	}
	return nil
}

func parsePhysicsLimit(raw json.RawMessage, p string) (PhysicsJointLimit, error) {
	var l rawPhysicsLimit
	if !isJSONObject(raw) {
		return PhysicsJointLimit{}, physicsErrorf(p, "joint limit must be a JSON object")
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return PhysicsJointLimit{}, physicsErrorf(p, "parse joint limit: %w", err)
	}
	if (l.LinearAxes == nil) == (l.AngularAxes == nil) {
		return PhysicsJointLimit{}, physicsErrorf(p, "joint limit must set exactly one of linearAxes and angularAxes")
	}
	out := PhysicsJointLimit{LinearAxes: l.LinearAxes, AngularAxes: l.AngularAxes}
	if l.LinearAxes != nil {
		if err := parseAxes(l.LinearAxes, loaderr.Join(p, "linearAxes")); err != nil {
			return out, err
		}
	} else if err := parseAxes(l.AngularAxes, loaderr.Join(p, "angularAxes")); err != nil {
		return out, err
	}
	if l.Min != nil {
		if !finite32(*l.Min) {
			return out, physicsErrorf(loaderr.Join(p, "min"), "joint limit min must be finite")
		}
		out.Min, out.HasMin = *l.Min, true
	}
	if l.Max != nil {
		if !finite32(*l.Max) {
			return out, physicsErrorf(loaderr.Join(p, "max"), "joint limit max must be finite")
		}
		out.Max, out.HasMax = *l.Max, true
	}
	if out.HasMin && out.HasMax && out.Min > out.Max {
		return out, physicsErrorf(p, "joint limit min %g is greater than max %g", out.Min, out.Max)
	}
	if l.Stiffness != nil {
		if !finite32(*l.Stiffness) || *l.Stiffness < 0 {
			return out, physicsErrorf(loaderr.Join(p, "stiffness"), "joint limit stiffness must be finite and >= 0")
		}
		out.Stiffness, out.HasStiffness = *l.Stiffness, true
	}
	if l.Damping != nil {
		if !finite32(*l.Damping) || *l.Damping < 0 {
			return out, physicsErrorf(loaderr.Join(p, "damping"), "joint limit damping must be finite and >= 0")
		}
		out.Damping = *l.Damping
	}
	return out, nil
}

func parsePhysicsDrive(raw json.RawMessage, p string) (PhysicsJointDrive, error) {
	var d rawPhysicsDrive
	if !isJSONObject(raw) {
		return PhysicsJointDrive{}, physicsErrorf(p, "joint drive must be a JSON object")
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return PhysicsJointDrive{}, physicsErrorf(p, "parse joint drive: %w", err)
	}
	if d.Type == nil || *d.Type == "" {
		return PhysicsJointDrive{}, physicsErrorf(loaderr.Join(p, "type"), "joint drive is missing its type")
	}
	if d.Mode == nil || *d.Mode == "" {
		return PhysicsJointDrive{}, physicsErrorf(loaderr.Join(p, "mode"), "joint drive is missing its mode")
	}
	if d.Axis == nil || *d.Axis < 0 || *d.Axis > 2 {
		return PhysicsJointDrive{}, physicsErrorf(loaderr.Join(p, "axis"), "joint drive axis must be 0 (X), 1 (Y) or 2 (Z)")
	}
	out := PhysicsJointDrive{Type: PhysicsDriveType(*d.Type), Mode: PhysicsDriveMode(*d.Mode), Axis: *d.Axis}
	for _, f := range []struct {
		name     string
		v        *float32
		dst      *float32
		nonNeg   bool
		presence *bool
	}{
		{"maxForce", d.MaxForce, &out.MaxForce, true, &out.HasMaxForce},
		{"positionTarget", d.PositionTarget, &out.PositionTarget, false, nil},
		{"velocityTarget", d.VelocityTarget, &out.VelocityTarget, false, nil},
		{"stiffness", d.Stiffness, &out.Stiffness, true, nil},
		{"damping", d.Damping, &out.Damping, true, nil},
	} {
		if f.v == nil {
			continue
		}
		if !finite32(*f.v) || (f.nonNeg && *f.v < 0) {
			if f.nonNeg {
				return out, physicsErrorf(loaderr.Join(p, f.name), "joint drive %s must be finite and >= 0", f.name)
			}
			return out, physicsErrorf(loaderr.Join(p, f.name), "joint drive %s must be finite", f.name)
		}
		*f.dst = *f.v
		if f.presence != nil {
			*f.presence = true
		}
	}
	return out, nil
}

func (out *PhysicsRigidBodies) parseGeometry(d *Document, raw json.RawMessage, p string) (PhysicsGeometry, error) {
	var g rawPhysicsGeometry
	if !isJSONObject(raw) {
		return PhysicsGeometry{}, physicsErrorf(p, "geometry must be a JSON object")
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return PhysicsGeometry{}, physicsErrorf(p, "parse geometry: %w", err)
	}
	set := 0
	for _, v := range []*int{g.Shape, g.Mesh, g.Node} {
		if v != nil {
			set++
		}
	}
	if set != 1 {
		return PhysicsGeometry{}, physicsErrorf(p, "geometry must set exactly one of shape, mesh and node")
	}
	geom := PhysicsGeometry{Shape: -1, Mesh: -1, Node: -1, ConvexHull: g.ConvexHull}
	switch {
	case g.Shape != nil:
		if *g.Shape < 0 || *g.Shape >= len(out.Shapes) {
			return geom, physicsErrorf(loaderr.Join(p, "shape"), "shape index %d out of range [0, %d) of %s shapes", *g.Shape, len(out.Shapes), ExtImplicitShapes)
		}
		geom.Shape = *g.Shape
	case g.Mesh != nil:
		if *g.Mesh < 0 || *g.Mesh >= len(d.Meshes) {
			return geom, physicsErrorf(loaderr.Join(p, "mesh"), "mesh index %d out of range [0, %d)", *g.Mesh, len(d.Meshes))
		}
		geom.Mesh = *g.Mesh
	default:
		if *g.Node < 0 || *g.Node >= len(d.Nodes) {
			return geom, physicsErrorf(loaderr.Join(p, "node"), "node index %d out of range [0, %d)", *g.Node, len(d.Nodes))
		}
		geom.Node = *g.Node
	}
	return geom, nil
}

func optionalIndex(v *int, n int, p, what string) (int, error) {
	if v == nil {
		return -1, nil
	}
	if *v < 0 || *v >= n {
		return -1, physicsErrorf(p, "%s index %d out of range [0, %d)", what, *v, n)
	}
	return *v, nil
}

func (out *PhysicsRigidBodies) parseNode(d *Document, node int, raw json.RawMessage) (NodePhysics, error) {
	base := loaderr.Path("nodes", node, "extensions", ExtPhysicsRigidBodies)
	np := NodePhysics{Node: node}
	if !isJSONObject(raw) {
		return np, physicsErrorf(base, "%s must be a JSON object", ExtPhysicsRigidBodies)
	}
	var rn rawNodePhysics
	if err := json.Unmarshal(raw, &rn); err != nil {
		return np, physicsErrorf(base, "parse %s: %w", ExtPhysicsRigidBodies, err)
	}
	present := func(r json.RawMessage) bool { return len(r) > 0 && !isJSONNull(r) }
	if present(rn.Motion) {
		m, err := parsePhysicsMotion(rn.Motion, loaderr.Join(base, "motion"))
		if err != nil {
			return np, err
		}
		np.Motion = &m
	}
	if present(rn.Collider) {
		p := loaderr.Join(base, "collider")
		var c rawPhysicsCollider
		if !isJSONObject(rn.Collider) {
			return np, physicsErrorf(p, "collider must be a JSON object")
		}
		if err := json.Unmarshal(rn.Collider, &c); err != nil {
			return np, physicsErrorf(p, "parse collider: %w", err)
		}
		if !present(c.Geometry) {
			return np, physicsErrorf(loaderr.Join(p, "geometry"), "collider is missing its geometry")
		}
		geom, err := out.parseGeometry(d, c.Geometry, loaderr.Join(p, "geometry"))
		if err != nil {
			return np, err
		}
		col := PhysicsCollider{Geometry: geom}
		if col.PhysicsMaterial, err = optionalIndex(c.PhysicsMaterial, len(out.Materials), loaderr.Join(p, "physicsMaterial"), "physics material"); err != nil {
			return np, err
		}
		if col.CollisionFilter, err = optionalIndex(c.CollisionFilter, len(out.CollisionFilters), loaderr.Join(p, "collisionFilter"), "collision filter"); err != nil {
			return np, err
		}
		np.Collider = &col
	}
	if present(rn.Trigger) {
		p := loaderr.Join(base, "trigger")
		var t rawPhysicsTrigger
		if !isJSONObject(rn.Trigger) {
			return np, physicsErrorf(p, "trigger must be a JSON object")
		}
		if err := json.Unmarshal(rn.Trigger, &t); err != nil {
			return np, physicsErrorf(p, "parse trigger: %w", err)
		}
		hasGeom := present(t.Geometry)
		if hasGeom == (t.Nodes != nil) {
			return np, physicsErrorf(p, "trigger must set exactly one of geometry and nodes")
		}
		trig := PhysicsTrigger{Geometry: PhysicsGeometry{Shape: -1, Mesh: -1, Node: -1}, HasGeometry: hasGeom, CollisionFilter: -1}
		var err error
		if hasGeom {
			if trig.Geometry, err = out.parseGeometry(d, t.Geometry, loaderr.Join(p, "geometry")); err != nil {
				return np, err
			}
			if trig.CollisionFilter, err = optionalIndex(t.CollisionFilter, len(out.CollisionFilters), loaderr.Join(p, "collisionFilter"), "collision filter"); err != nil {
				return np, err
			}
		} else {
			if len(t.Nodes) == 0 {
				return np, physicsErrorf(loaderr.Join(p, "nodes"), "compound trigger must list at least one node")
			}
			if t.CollisionFilter != nil {
				return np, physicsErrorf(loaderr.Join(p, "collisionFilter"), "a compound trigger takes its collision filters from its nodes")
			}
			seen := make(map[int]bool, len(t.Nodes))
			for k, n := range t.Nodes {
				if n < 0 || n >= len(d.Nodes) {
					return np, physicsErrorf(loaderr.Join(p, "nodes", k), "node index %d out of range [0, %d)", n, len(d.Nodes))
				}
				if seen[n] {
					return np, physicsErrorf(loaderr.Join(p, "nodes", k), "node %d is listed twice", n)
				}
				seen[n] = true
			}
			trig.Nodes = t.Nodes
		}
		np.Trigger = &trig
	}
	if present(rn.Joint) {
		p := loaderr.Join(base, "joint")
		var j rawPhysicsNodeJoint
		if !isJSONObject(rn.Joint) {
			return np, physicsErrorf(p, "joint must be a JSON object")
		}
		if err := json.Unmarshal(rn.Joint, &j); err != nil {
			return np, physicsErrorf(p, "parse joint: %w", err)
		}
		if j.ConnectedNode == nil {
			return np, physicsErrorf(loaderr.Join(p, "connectedNode"), "joint is missing its connectedNode")
		}
		if j.Joint == nil {
			return np, physicsErrorf(loaderr.Join(p, "joint"), "joint is missing its physics joint index")
		}
		connected, err := optionalIndex(j.ConnectedNode, len(d.Nodes), loaderr.Join(p, "connectedNode"), "node")
		if err != nil {
			return np, err
		}
		jointIdx, err := optionalIndex(j.Joint, len(out.Joints), loaderr.Join(p, "joint"), "physics joint")
		if err != nil {
			return np, err
		}
		np.Joint = &PhysicsNodeJoint{ConnectedNode: connected, Joint: jointIdx, EnableCollision: j.EnableCollision}
	}
	return np, nil
}

func parsePhysicsMotion(raw json.RawMessage, p string) (PhysicsMotion, error) {
	var m rawPhysicsMotion
	if !isJSONObject(raw) {
		return PhysicsMotion{}, physicsErrorf(p, "motion must be a JSON object")
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return PhysicsMotion{}, physicsErrorf(p, "parse motion: %w", err)
	}
	out := PhysicsMotion{IsKinematic: m.IsKinematic, InertiaOrientation: math3d.QuatIdentity(), GravityFactor: 1}
	if m.Mass != nil {
		// The draft reads a zero mass as infinite, since JSON cannot write infinity.
		if !finite32(*m.Mass) || *m.Mass < 0 {
			return out, physicsErrorf(loaderr.Join(p, "mass"), "motion mass must be finite and >= 0")
		}
		out.Mass, out.HasMass = *m.Mass, true
	}
	vec := func(name string, v []float32, dst *math3d.Vec3) error {
		if v == nil {
			return nil
		}
		got, ok := vec3From(v)
		if !ok {
			return physicsErrorf(loaderr.Join(p, name), "motion %s must be 3 finite numbers", name)
		}
		*dst = got
		return nil
	}
	if err := vec("centerOfMass", m.CenterOfMass, &out.CenterOfMass); err != nil {
		return out, err
	}
	out.HasCenterOfMass = m.CenterOfMass != nil
	if err := vec("inertiaDiagonal", m.InertiaDiagonal, &out.InertiaDiagonal); err != nil {
		return out, err
	}
	if m.InertiaDiagonal != nil {
		if out.InertiaDiagonal.X < 0 || out.InertiaDiagonal.Y < 0 || out.InertiaDiagonal.Z < 0 {
			return out, physicsErrorf(loaderr.Join(p, "inertiaDiagonal"), "motion inertiaDiagonal must be >= 0 (0 is infinite)")
		}
		out.HasInertia = true
	}
	if m.InertiaOrientation != nil {
		q := m.InertiaOrientation
		if len(q) != 4 || !finite32(q[0]) || !finite32(q[1]) || !finite32(q[2]) || !finite32(q[3]) {
			return out, physicsErrorf(loaderr.Join(p, "inertiaOrientation"), "motion inertiaOrientation must be 4 finite numbers")
		}
		quat := math3d.Quat{X: q[0], Y: q[1], Z: q[2], W: q[3]}
		if l := quat.LenSq(); l < 1e-12 || math.IsInf(float64(l), 0) {
			return out, physicsErrorf(loaderr.Join(p, "inertiaOrientation"), "motion inertiaOrientation must be a unit quaternion")
		}
		out.InertiaOrientation = quat.Norm()
	}
	if err := vec("linearVelocity", m.LinearVelocity, &out.LinearVelocity); err != nil {
		return out, err
	}
	if err := vec("angularVelocity", m.AngularVelocity, &out.AngularVelocity); err != nil {
		return out, err
	}
	if m.GravityFactor != nil {
		if !finite32(*m.GravityFactor) {
			return out, physicsErrorf(loaderr.Join(p, "gravityFactor"), "motion gravityFactor must be finite")
		}
		out.GravityFactor = *m.GravityFactor
	}
	return out, nil
}
