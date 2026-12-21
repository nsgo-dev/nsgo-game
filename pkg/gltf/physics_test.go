package gltf

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const physicsDocJSON = `{
  "asset": {"version": "2.0"},
  "extensionsUsed": ["KHR_physics_rigid_bodies", "KHR_implicit_shapes"],
  "extensionsRequired": ["KHR_physics_rigid_bodies"],
  "extensions": {
    "KHR_implicit_shapes": {"shapes": [
      {"type": "box", "box": {"size": [1, 2, 0.05]}},
      {"type": "sphere"},
      {"type": "capsule", "capsule": {"height": 1, "radiusTop": 0.2, "radiusBottom": 0.3}},
      {"type": "cylinder", "cylinder": {"height": 2}},
      {"type": "plane", "plane": {"sizeX": 4, "doubleSided": true}},
      {"type": "torus", "torus": {"radius": 1}}
    ]},
    "KHR_physics_rigid_bodies": {
      "physicsMaterials": [{"staticFriction": 0.8, "dynamicFriction": 0.7, "restitution": 0.1, "frictionCombine": "minimum"}, {}],
      "collisionFilters": [{"collisionSystems": ["door"], "notCollideWithSystems": ["debris"]}],
      "physicsJoints": [{"name": "hinge",
        "limits": [{"linearAxes": [0, 1, 2], "max": 0}, {"angularAxes": [1], "min": 0, "max": 1.92}, {"angularAxes": [0, 2], "max": 0, "stiffness": 50, "damping": 2}],
        "drives": [{"type": "angular", "mode": "acceleration", "axis": 1, "velocityTarget": 1.5, "damping": 3, "maxForce": 40}]}]
    }
  },
  "scene": 0,
  "scenes": [{"nodes": [0, 2]}],
  "nodes": [
    {"name": "Frame", "children": [1], "extensions": {"KHR_physics_rigid_bodies": {"collider": {"geometry": {"shape": 0}, "physicsMaterial": 0, "collisionFilter": 0}}}},
    {"name": "Hinge", "extensions": {"KHR_physics_rigid_bodies": {"joint": {"connectedNode": 2, "joint": 0, "enableCollision": true}}}},
    {"name": "Door", "children": [3, 4], "extensions": {"KHR_physics_rigid_bodies": {
      "motion": {"mass": 20, "centerOfMass": [0.5, 0, 0], "inertiaDiagonal": [6.67, 1.67, 0], "inertiaOrientation": [0, 0, 0, 2], "linearVelocity": [1, 0, 0], "angularVelocity": [0, 2, 0], "gravityFactor": 0.5},
      "collider": {"geometry": {"node": 2, "convexHull": true}},
      "trigger": {"nodes": [3, 4]}}}},
    {"name": "Sensor", "extensions": {"KHR_physics_rigid_bodies": {"trigger": {"geometry": {"shape": 1}}}}},
    {"name": "Sensor2", "extensions": {"KHR_physics_rigid_bodies": {"trigger": {"geometry": {"shape": 2}, "collisionFilter": 0}}}}
  ]
}`

func TestPhysicsRigidBodiesParsesEveryProperty(t *testing.T) {
	doc, err := Load([]byte(physicsDocJSON), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Shapes) != 6 {
		t.Fatalf("shapes = %d, want 6", len(p.Shapes))
	}
	if s := p.Shapes[0]; s.Type != ImplicitBox || s.Size != (math3d.Vec3{X: 1, Y: 2, Z: 0.05}) {
		t.Fatalf("box = %+v", s)
	}
	if s := p.Shapes[1]; s.Type != ImplicitSphere || s.Radius != 0.5 {
		t.Fatalf("sphere defaults = %+v", s)
	}
	if s := p.Shapes[2]; s.Height != 1 || s.RadiusTop != 0.2 || s.RadiusBottom != 0.3 {
		t.Fatalf("capsule = %+v", s)
	}
	if s := p.Shapes[3]; s.Height != 2 || s.RadiusTop != 0.25 || s.RadiusBottom != 0.25 {
		t.Fatalf("cylinder defaults = %+v", s)
	}
	if s := p.Shapes[4]; s.SizeX != 4 || s.SizeZ != 0 || !s.DoubleSided {
		t.Fatalf("plane = %+v", s)
	}
	if s := p.Shapes[5]; s.Type != "torus" || !strings.Contains(string(s.Raw), `"torus": {"radius": 1}`) {
		t.Fatalf("unknown shape keeps its JSON: %+v", s)
	}
	if m := p.Materials[0]; m.StaticFriction != 0.8 || m.DynamicFriction != 0.7 || m.Restitution != 0.1 || m.FrictionCombine != PhysicsCombineMinimum {
		t.Fatalf("material = %+v", m)
	}
	if m := p.Materials[1]; m.StaticFriction != 0.6 || m.DynamicFriction != 0.6 || m.Restitution != 0 {
		t.Fatalf("material defaults = %+v", m)
	}
	if f := p.CollisionFilters[0]; len(f.CollisionSystems) != 1 || f.NotCollideWithSystems[0] != "debris" || f.CollideWithSystems != nil {
		t.Fatalf("filter = %+v", f)
	}
	j := p.Joints[0]
	if j.Name != "hinge" || len(j.Limits) != 3 || len(j.Drives) != 1 {
		t.Fatalf("joint = %+v", j)
	}
	if l := j.Limits[1]; !l.HasMin || !l.HasMax || l.Min != 0 || l.Max != 1.92 || l.AngularAxes[0] != 1 || l.HasStiffness {
		t.Fatalf("hinge limit = %+v", l)
	}
	if l := j.Limits[0]; l.HasMin || !l.HasMax || len(l.LinearAxes) != 3 {
		t.Fatalf("point limit = %+v", l)
	}
	if l := j.Limits[2]; !l.HasStiffness || l.Stiffness != 50 || l.Damping != 2 {
		t.Fatalf("soft limit = %+v", l)
	}
	if d := j.Drives[0]; d.Type != PhysicsDriveAngular || d.Mode != PhysicsDriveAcceleration || d.Axis != 1 || d.VelocityTarget != 1.5 || d.Damping != 3 || !d.HasMaxForce || d.MaxForce != 40 {
		t.Fatalf("drive = %+v", d)
	}

	if len(p.Nodes) != 5 || p.Node(1) == nil || p.Node(5) != nil {
		t.Fatalf("nodes = %+v", p.Nodes)
	}
	frame := p.Node(0)
	if frame.Collider == nil || frame.Collider.Geometry != (PhysicsGeometry{Shape: 0, Mesh: -1, Node: -1}) || frame.Collider.PhysicsMaterial != 0 || frame.Collider.CollisionFilter != 0 || frame.Motion != nil {
		t.Fatalf("frame = %+v", frame)
	}
	if hinge := p.Node(1).Joint; hinge == nil || *hinge != (PhysicsNodeJoint{ConnectedNode: 2, Joint: 0, EnableCollision: true}) {
		t.Fatalf("hinge joint = %+v", hinge)
	}
	door := p.Node(2)
	m := door.Motion
	if m == nil || !m.HasMass || m.Mass != 20 || !m.HasCenterOfMass || m.CenterOfMass.X != 0.5 || !m.HasInertia || m.InertiaDiagonal.Z != 0 {
		t.Fatalf("motion = %+v", m)
	}
	if m.InertiaOrientation != math3d.QuatIdentity() {
		t.Fatalf("inertiaOrientation = %+v, want the normalized identity", m.InertiaOrientation)
	}
	if m.LinearVelocity.X != 1 || m.AngularVelocity.Y != 2 || m.GravityFactor != 0.5 || m.IsKinematic {
		t.Fatalf("motion velocities = %+v", m)
	}
	if c := door.Collider; c.Geometry != (PhysicsGeometry{Shape: -1, Mesh: -1, Node: 2, ConvexHull: true}) || c.PhysicsMaterial != -1 || c.CollisionFilter != -1 {
		t.Fatalf("door collider = %+v", c)
	}
	if tr := door.Trigger; tr.HasGeometry || len(tr.Nodes) != 2 || tr.CollisionFilter != -1 {
		t.Fatalf("compound trigger = %+v", tr)
	}
	if tr := p.Node(4).Trigger; !tr.HasGeometry || tr.Geometry.Shape != 2 || tr.CollisionFilter != 0 {
		t.Fatalf("sensor trigger = %+v", tr)
	}
	if _, ok := doc.Nodes[2].Extensions[ExtPhysicsRigidBodies]; !ok {
		t.Fatal("node keeps its raw extension JSON")
	}
}

func TestPhysicsRigidBodiesAbsent(t *testing.T) {
	doc, err := Load([]byte(`{"asset":{"version":"2.0"},"nodes":[{"name":"a"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := doc.PhysicsRigidBodies()
	if p != nil || err != nil {
		t.Fatalf("PhysicsRigidBodies = %v, %v; want nil, nil", p, err)
	}
}

func TestPhysicsRigidBodiesNodeOnlyExtension(t *testing.T) {
	doc, err := Load([]byte(`{"asset":{"version":"2.0"},"nodes":[{"extensions":{"KHR_physics_rigid_bodies":{"motion":{"isKinematic":true}}}}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	if m := p.Node(0).Motion; m == nil || !m.IsKinematic || m.HasMass || m.GravityFactor != 1 {
		t.Fatalf("motion = %+v", m)
	}
}

func TestPhysicsRigidBodiesValidation(t *testing.T) {
	shapes := `"KHR_implicit_shapes":{"shapes":[{"type":"sphere"}]}`
	tests := []struct {
		name, root, node, want string
	}{
		{"shape out of range", shapes, `{"collider":{"geometry":{"shape":1}}}`, "geometry.shape"},
		{"shape and node", shapes, `{"collider":{"geometry":{"shape":0,"node":0}}}`, "exactly one of shape, mesh and node"},
		{"mesh and node", shapes, `{"collider":{"geometry":{"mesh":0,"node":0}}}`, "exactly one of shape, mesh and node"},
		{"geometry mesh out of range", shapes, `{"collider":{"geometry":{"mesh":0}}}`, "geometry.mesh"},
		{"collider without geometry", shapes, `{"collider":{}}`, "collider.geometry"},
		{"geometry node out of range", shapes, `{"collider":{"geometry":{"node":3}}}`, "geometry.node"},
		{"material out of range", shapes, `{"collider":{"geometry":{"shape":0},"physicsMaterial":0}}`, "physicsMaterial"},
		{"negative mass", shapes, `{"motion":{"mass":-1}}`, "motion.mass"},
		{"short inertia", shapes, `{"motion":{"inertiaDiagonal":[1,1]}}`, "inertiaDiagonal"},
		{"negative inertia", shapes, `{"motion":{"inertiaDiagonal":[1,-1,1]}}`, "inertiaDiagonal"},
		{"zero inertia orientation", shapes, `{"motion":{"inertiaOrientation":[0,0,0,0]}}`, "inertiaOrientation"},
		{"joint without connected node", shapes, `{"joint":{"joint":0}}`, "connectedNode"},
		{"joint index out of range", shapes, `{"joint":{"connectedNode":0,"joint":0}}`, "joint.joint"},
		{"trigger with geometry and nodes", shapes, `{"trigger":{"geometry":{"shape":0},"nodes":[0]}}`, "exactly one of geometry and nodes"},
		{"compound trigger of non-descendant", shapes, `{"trigger":{"nodes":[0]}}`, "not a descendant"},
		{"box size zero", `"KHR_implicit_shapes":{"shapes":[{"type":"box","box":{"size":[1,0,1]}}]}`, `{}`, "box.size"},
		{"capsule without radius", `"KHR_implicit_shapes":{"shapes":[{"type":"capsule","capsule":{"radiusTop":0,"radiusBottom":0}}]}`, `{}`, "shapes[0].capsule"},
		{"shape without type", `"KHR_implicit_shapes":{"shapes":[{}]}`, `{}`, "shapes[0].type"},
		{"limit with both axes", shapes + `,"KHR_physics_rigid_bodies":{"physicsJoints":[{"limits":[{"linearAxes":[0],"angularAxes":[1]}]}]}`, `{}`, "limits[0]"},
		{"limit axis out of range", shapes + `,"KHR_physics_rigid_bodies":{"physicsJoints":[{"limits":[{"angularAxes":[3]}]}]}`, `{}`, "angularAxes"},
		{"limit min above max", shapes + `,"KHR_physics_rigid_bodies":{"physicsJoints":[{"limits":[{"angularAxes":[0],"min":1,"max":0}]}]}`, `{}`, "greater than max"},
		{"drive without mode", shapes + `,"KHR_physics_rigid_bodies":{"physicsJoints":[{"drives":[{"type":"linear","axis":0}]}]}`, `{}`, "drives[0].mode"},
		{"drive axis out of range", shapes + `,"KHR_physics_rigid_bodies":{"physicsJoints":[{"drives":[{"type":"linear","mode":"force","axis":5}]}]}`, `{}`, "drives[0].axis"},
		{"bad combine", shapes + `,"KHR_physics_rigid_bodies":{"physicsMaterials":[{"frictionCombine":"sum"}]}`, `{}`, "frictionCombine"},
		{"negative friction", shapes + `,"KHR_physics_rigid_bodies":{"physicsMaterials":[{"dynamicFriction":-0.1}]}`, `{}`, "dynamicFriction"},
		{"filter with both lists", shapes + `,"KHR_physics_rigid_bodies":{"collisionFilters":[{"collideWithSystems":["a"],"notCollideWithSystems":["b"]}]}`, `{}`, "collisionFilters[0]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := `"extensions":{` + tc.root + `},"nodes":[{"name":"n","extensions":{"KHR_physics_rigid_bodies":` + tc.node + `}}]}`
			// Without extensionsRequired the model loads and only PhysicsRigidBodies reports the problem.
			doc, err := Load([]byte(`{"asset":{"version":"2.0"},`+body), nil)
			if err != nil {
				t.Fatalf("Load = %v, want the optional extension ignored", err)
			}
			if _, err := doc.PhysicsRigidBodies(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("PhysicsRigidBodies error = %v, want %q", err, tc.want)
			}
			_, err = Load([]byte(`{"asset":{"version":"2.0"},"extensionsRequired":["KHR_physics_rigid_bodies"],`+body), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load with the extension required = %v, want %q", err, tc.want)
			}
		})
	}
}

// The draft has named a geometry's mesh directly since January 2026; earlier exports name a node instead.
func TestPhysicsRigidBodiesMeshGeometry(t *testing.T) {
	doc := &Document{
		Meshes: []Mesh{{Name: "hull"}},
		Nodes: []Node{{Name: "rock", Mesh: -1, Extensions: map[string]json.RawMessage{
			ExtPhysicsRigidBodies: json.RawMessage(`{"collider":{"geometry":{"mesh":0,"convexHull":true}},"trigger":{"geometry":{"mesh":0}}}`),
		}}},
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	np := p.Node(0)
	if got := np.Collider.Geometry; got != (PhysicsGeometry{Shape: -1, Mesh: 0, Node: -1, ConvexHull: true}) {
		t.Fatalf("collider geometry = %+v", got)
	}
	if got := np.Trigger.Geometry; got != (PhysicsGeometry{Shape: -1, Mesh: 0, Node: -1}) {
		t.Fatalf("trigger geometry = %+v", got)
	}
}

func TestLoadAcceptsRequiredImplicitShapes(t *testing.T) {
	doc, err := Load([]byte(`{"asset":{"version":"2.0"},"extensionsRequired":["KHR_implicit_shapes"],"extensions":{"KHR_implicit_shapes":{"shapes":[{"type":"box"}]}}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil || len(p.Shapes) != 1 || p.Shapes[0].Size != math3d.Vec3One() {
		t.Fatalf("PhysicsRigidBodies = %+v, %v", p, err)
	}
}
