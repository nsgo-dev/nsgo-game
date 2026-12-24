package gltf

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// physicsGLBJSON has every KHR_physics_rigid_bodies property next to data SetPhysicsRigidBodies must keep: an unrelated root and node extension, extras, an unknown member, a mesh in the BIN chunk, a shape with extras and a type this package does not know, and an empty collideWithSystems.
const physicsGLBJSON = `{
  "asset": {"version": "2.0", "generator": "physics test"},
  "x_unknown": {"keep": [1, 2.50, "x"]},
  "extensionsUsed": ["EXT_example_root", "KHR_physics_rigid_bodies", "KHR_implicit_shapes", "EXT_node_tag"],
  "extensionsRequired": ["KHR_physics_rigid_bodies"],
  "extensions": {
    "EXT_example_root": {"value": 1.250},
    "KHR_implicit_shapes": {"shapes": [
      {"type": "box", "box": {"size": [1, 2, 0.05]}},
      {"type": "sphere", "sphere": {"radius": 0.75}, "extras": {"id": 7}},
      {"type": "capsule", "capsule": {"height": 1, "radiusTop": 0.2, "radiusBottom": 0.3}},
      {"type": "cylinder", "cylinder": {"height": 2}},
      {"type": "plane", "plane": {"sizeX": 4, "doubleSided": true}},
      {"type": "torus", "torus": {"radius": 1}}
    ]},
    "KHR_physics_rigid_bodies": {
      "physicsMaterials": [{"name": "rubber", "staticFriction": 0.8, "dynamicFriction": 0.7, "restitution": 0.1, "frictionCombine": "minimum", "restitutionCombine": "maximum"}, {}],
      "collisionFilters": [{"name": "door", "collisionSystems": ["door"], "notCollideWithSystems": ["debris"]}, {"collisionSystems": ["ghost"], "collideWithSystems": []}],
      "physicsJoints": [{"name": "hinge",
        "limits": [{"linearAxes": [0, 1, 2], "max": 0}, {"angularAxes": [1], "min": 0, "max": 1.92}, {"angularAxes": [0, 2], "max": 0, "stiffness": 50, "damping": 2}],
        "drives": [{"type": "angular", "mode": "acceleration", "axis": 1, "velocityTarget": 1.5, "damping": 3, "maxForce": 40}, {"type": "linear", "mode": "force", "axis": 0, "positionTarget": 0.5, "stiffness": 10}]}]
    }
  },
  "extras": {"note": "root extras"},
  "buffers": [{"byteLength": 36}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "scene": 0,
  "scenes": [{"nodes": [0, 2, 5]}],
  "nodes": [
    {"name": "Frame", "children": [1], "extensions": {"KHR_physics_rigid_bodies": {"collider": {"geometry": {"shape": 0}, "physicsMaterial": 0, "collisionFilter": 0}}}},
    {"name": "Hinge", "extensions": {"KHR_physics_rigid_bodies": {"joint": {"connectedNode": 2, "joint": 0, "enableCollision": true}}}},
    {"name": "Door", "children": [3, 4], "extras": {"door": true}, "extensions": {"EXT_node_tag": {"tag": "door"}, "KHR_physics_rigid_bodies": {
      "motion": {"isKinematic": false, "mass": 20, "centerOfMass": [0.5, 0, 0], "inertiaDiagonal": [6.67, 1.67, 0], "inertiaOrientation": [0, 1, 0, 0], "linearVelocity": [1, 0, 0], "angularVelocity": [0, 2, 0], "gravityFactor": 0.5},
      "collider": {"geometry": {"node": 2, "convexHull": true}, "physicsMaterial": 1},
      "trigger": {"nodes": [3, 4]}}}},
    {"name": "Sensor", "extensions": {"KHR_physics_rigid_bodies": {"trigger": {"geometry": {"shape": 1}}}}},
    {"name": "Sensor2", "extensions": {"KHR_physics_rigid_bodies": {"trigger": {"geometry": {"shape": 2}, "collisionFilter": 1}}}},
    {"name": "Prop", "mesh": 0, "extensions": {"KHR_physics_rigid_bodies": {"motion": {"isKinematic": true}, "collider": {"geometry": {"mesh": 0}}}}},
    {"name": "Plain"}
  ]
}`

// plainGLBJSON has no physics: four nodes, an unrelated root extension and node extras.
const plainGLBJSON = `{
  "asset": {"version": "2.0"},
  "extensionsUsed": ["EXT_example_root"],
  "extensions": {"EXT_example_root": {"value": 1.250}},
  "buffers": [{"byteLength": 36}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [
    {"name": "Root", "children": [1, 2, 3]},
    {"name": "A", "mesh": 0},
    {"name": "Crate", "translation": [0, 1.50, 0], "extras": {"crate": 1}},
    {"name": "B", "extras": {"b": [1, 2]}}
  ]
}`

func testGLB(t *testing.T, jsonText string) []byte {
	t.Helper()
	bin := make([]byte, 0, 36)
	for _, v := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
	}
	data, err := glb.Encode([]byte(jsonText), bin)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadPhysics(t *testing.T, data []byte) (*Document, *PhysicsRigidBodies) {
	t.Helper()
	doc, err := Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatalf("PhysicsRigidBodies: %v", err)
	}
	return doc, p
}

// comparablePhysics returns a deep copy of p with each shape's Raw compacted, since SetPhysicsRigidBodies writes Raw without its whitespace.
func comparablePhysics(t *testing.T, p *PhysicsRigidBodies) *PhysicsRigidBodies {
	t.Helper()
	if p == nil {
		return nil
	}
	out := *p
	out.Shapes = slices.Clone(p.Shapes)
	for i := range out.Shapes {
		var b bytes.Buffer
		if err := json.Compact(&b, out.Shapes[i].Raw); err != nil {
			t.Fatal(err)
		}
		out.Shapes[i].Raw = b.Bytes()
	}
	return &out
}

func glbChunks(t *testing.T, data []byte) (jsonChunk, bin []byte) {
	t.Helper()
	jsonChunk, bin, err := parseGLB(data)
	if err != nil {
		t.Fatal(err)
	}
	return jsonChunk, bin
}

// withoutPhysicsJSON decodes a glTF JSON document with the two physics extensions and their extensionsUsed and extensionsRequired entries removed, keeping numbers as written.
func withoutPhysicsJSON(t *testing.T, jsonChunk []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(jsonChunk))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	isPhysics := func(v any) bool { return v == ExtPhysicsRigidBodies || v == ExtImplicitShapes }
	dropExt := func(obj map[string]any) {
		exts, _ := obj["extensions"].(map[string]any)
		delete(exts, ExtPhysicsRigidBodies)
		delete(exts, ExtImplicitShapes)
		if exts != nil && len(exts) == 0 {
			delete(obj, "extensions")
		}
	}
	dropExt(doc)
	for _, key := range []string{"extensionsUsed", "extensionsRequired"} {
		names, _ := doc[key].([]any)
		if names = slices.DeleteFunc(names, isPhysics); len(names) == 0 {
			delete(doc, key)
		} else {
			doc[key] = names
		}
	}
	nodes, _ := doc["nodes"].([]any)
	for _, n := range nodes {
		dropExt(n.(map[string]any))
	}
	return doc
}

func TestSetPhysicsRigidBodiesRoundTrip(t *testing.T) {
	in := testGLB(t, physicsGLBJSON)
	_, p := loadPhysics(t, in)
	out, err := SetPhysicsRigidBodies(in, p)
	if err != nil {
		t.Fatal(err)
	}
	inJSON, inBIN := glbChunks(t, in)
	outJSON, outBIN := glbChunks(t, out)
	if !bytes.Equal(inBIN, outBIN) {
		t.Fatal("BIN chunk changed")
	}
	if got, want := withoutPhysicsJSON(t, outJSON), withoutPhysicsJSON(t, inJSON); !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON outside the physics extensions changed:\n got %v\nwant %v", got, want)
	}
	doc, got := loadPhysics(t, out)
	if !reflect.DeepEqual(comparablePhysics(t, got), comparablePhysics(t, p)) {
		t.Fatalf("PhysicsRigidBodies after the round trip =\n%+v\nwant\n%+v", got, p)
	}
	if !slices.Equal(doc.ExtensionsUsed, []string{"EXT_example_root", ExtPhysicsRigidBodies, ExtImplicitShapes, "EXT_node_tag"}) || !slices.Equal(doc.ExtensionsRequired, []string{ExtPhysicsRigidBodies}) {
		t.Fatalf("extensionsUsed = %v, extensionsRequired = %v", doc.ExtensionsUsed, doc.ExtensionsRequired)
	}
	if again, err := SetPhysicsRigidBodies(out, got); err != nil || !bytes.Equal(again, out) {
		t.Fatalf("a second round trip changed the file (err %v)", err)
	}
}

func TestSetPhysicsRigidBodiesNilRemoves(t *testing.T) {
	in := testGLB(t, physicsGLBJSON)
	out, err := SetPhysicsRigidBodies(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc, p := loadPhysics(t, out)
	if p != nil {
		t.Fatalf("PhysicsRigidBodies after removal = %+v, want nil", p)
	}
	if !slices.Equal(doc.ExtensionsUsed, []string{"EXT_example_root", "EXT_node_tag"}) || len(doc.ExtensionsRequired) != 0 {
		t.Fatalf("extensionsUsed = %v, extensionsRequired = %v", doc.ExtensionsUsed, doc.ExtensionsRequired)
	}
	if string(doc.Extensions["EXT_example_root"]) != `{"value": 1.250}` || string(doc.Nodes[2].Extensions["EXT_node_tag"]) != `{"tag": "door"}` {
		t.Fatalf("unrelated extensions = %s, %s", doc.Extensions["EXT_example_root"], doc.Nodes[2].Extensions["EXT_node_tag"])
	}
	inJSON, inBIN := glbChunks(t, in)
	outJSON, outBIN := glbChunks(t, out)
	if !bytes.Equal(inBIN, outBIN) {
		t.Fatal("BIN chunk changed")
	}
	if got, want := withoutPhysicsJSON(t, outJSON), withoutPhysicsJSON(t, inJSON); !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON outside the physics extensions changed:\n got %v\nwant %v", got, want)
	}
	if strings.Contains(string(outJSON), "KHR_") {
		t.Fatalf("physics names left in %s", outJSON)
	}
	empty, err := SetPhysicsRigidBodies(in, &PhysicsRigidBodies{Materials: []PhysicsMaterial{}})
	if err != nil || !bytes.Equal(empty, out) {
		t.Fatalf("an empty PhysicsRigidBodies should remove the data as nil does (err %v)", err)
	}
	if again, err := SetPhysicsRigidBodies(out, nil); err != nil || &again[0] != &out[0] {
		t.Fatalf("removing absent physics should return the data unchanged (err %v)", err)
	}
}

func TestSetPhysicsRigidBodiesAddsToOneNode(t *testing.T) {
	in := testGLB(t, plainGLBJSON)
	p := &PhysicsRigidBodies{
		Shapes: []ImplicitShape{{Type: ImplicitBox, Size: math3d.Vec3{X: 1, Y: 2, Z: 3}}},
		Nodes: []NodePhysics{{
			Node:     2,
			Motion:   &PhysicsMotion{Mass: 5, HasMass: true, InertiaOrientation: math3d.QuatIdentity(), GravityFactor: 1},
			Collider: &PhysicsCollider{Geometry: PhysicsGeometry{Shape: 0, Mesh: -1, Node: -1}, PhysicsMaterial: -1, CollisionFilter: -1},
		}},
	}
	out, err := SetPhysicsRigidBodies(in, p)
	if err != nil {
		t.Fatal(err)
	}
	inJSON, inBIN := glbChunks(t, in)
	outJSON, outBIN := glbChunks(t, out)
	if !bytes.Equal(inBIN, outBIN) {
		t.Fatal("BIN chunk changed")
	}
	inRoot, err := parseJSONObject(inJSON)
	if err != nil {
		t.Fatal(err)
	}
	outRoot, err := parseJSONObject(outJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(outRoot) != len(inRoot) {
		t.Fatalf("root members: %d, want %d", len(outRoot), len(inRoot))
	}
	for i, m := range inRoot {
		if outRoot[i].key != m.key {
			t.Fatalf("root member %d is %q, want %q", i, outRoot[i].key, m.key)
		}
		switch m.key {
		case "extensionsUsed":
			if got := string(outRoot[i].value); got != `["EXT_example_root","KHR_physics_rigid_bodies","KHR_implicit_shapes"]` {
				t.Fatalf("extensionsUsed = %s", got)
			}
		case "extensions":
			want := `{"EXT_example_root":{"value": 1.250},"KHR_implicit_shapes":{"shapes":[{"type":"box","box":{"size":[1,2,3]}}]}}`
			if got := string(outRoot[i].value); got != want {
				t.Fatalf("root extensions =\n%s\nwant\n%s", got, want)
			}
		case "nodes":
			var inNodes, outNodes []json.RawMessage
			if err := json.Unmarshal(m.value, &inNodes); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(outRoot[i].value, &outNodes); err != nil {
				t.Fatal(err)
			}
			for n := range inNodes {
				if n != 2 {
					if !bytes.Equal(outNodes[n], inNodes[n]) {
						t.Fatalf("node %d = %s, want %s", n, outNodes[n], inNodes[n])
					}
					continue
				}
				inNode, err := parseJSONObject(inNodes[n])
				if err != nil {
					t.Fatal(err)
				}
				outNode, err := parseJSONObject(outNodes[n])
				if err != nil {
					t.Fatal(err)
				}
				want := append(slices.Clone(inNode), jsonMember{"extensions", json.RawMessage(`{"KHR_physics_rigid_bodies":{"motion":{"mass":5},"collider":{"geometry":{"shape":0}}}}`)})
				if !reflect.DeepEqual(outNode, want) {
					t.Fatalf("node 2 = %s, want %s", outNode.bytes(), want.bytes())
				}
			}
		default:
			if !bytes.Equal(outRoot[i].value, m.value) {
				t.Fatalf("root member %q changed: %s, want %s", m.key, outRoot[i].value, m.value)
			}
		}
	}
	_, got := loadPhysics(t, out)
	got.Shapes[0].Raw = nil
	if !reflect.DeepEqual(got, p) {
		t.Fatalf("loaded physics = %+v, want %+v", got, p)
	}
}

func TestSetPhysicsRigidBodiesShapeRaw(t *testing.T) {
	in := testGLB(t, physicsGLBJSON)
	_, p := loadPhysics(t, in)
	p.Shapes[0].Size.Z = 0.5
	out, err := SetPhysicsRigidBodies(in, p)
	if err != nil {
		t.Fatal(err)
	}
	doc, got := loadPhysics(t, out)
	var shapes struct{ Shapes []json.RawMessage }
	if err := json.Unmarshal(doc.Extensions[ExtImplicitShapes], &shapes); err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]string{
		0: `{"type":"box","box":{"size":[1,2,0.5]}}`,
		1: `{"type":"sphere","sphere":{"radius":0.75},"extras":{"id":7}}`,
		5: `{"type":"torus","torus":{"radius":1}}`,
	} {
		if string(shapes.Shapes[i]) != want {
			t.Errorf("shape %d = %s, want %s", i, shapes.Shapes[i], want)
		}
	}
	if got.Shapes[0].Size != (math3d.Vec3{X: 1, Y: 2, Z: 0.5}) {
		t.Fatalf("edited box size = %v", got.Shapes[0].Size)
	}
	p.Shapes[5].Raw = nil
	if _, err := SetPhysicsRigidBodies(in, p); err == nil || !strings.Contains(err.Error(), `"torus"`) {
		t.Fatalf("a shape of unknown type without Raw: err = %v", err)
	}
}

func TestSetPhysicsRigidBodiesValidates(t *testing.T) {
	in := testGLB(t, plainGLBJSON)
	geom := func(shape, mesh, node int) PhysicsGeometry {
		return PhysicsGeometry{Shape: shape, Mesh: mesh, Node: node}
	}
	box := []ImplicitShape{{Type: ImplicitBox, Size: math3d.Vec3One()}}
	collider := func(g PhysicsGeometry) *PhysicsCollider {
		return &PhysicsCollider{Geometry: g, PhysicsMaterial: -1, CollisionFilter: -1}
	}
	joint := []PhysicsJoint{{Limits: []PhysicsJointLimit{{AngularAxes: []int{1}, Min: 1, HasMin: true, Max: 0, HasMax: true}}}}
	for _, tc := range []struct {
		name string
		p    PhysicsRigidBodies
		want string
	}{
		{"node out of range", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 4}}}, "out of range [0, 4)"},
		{"nodes out of order", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 2}, {Node: 1}}}, "ascending order"},
		{"repeated node", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 2}, {Node: 2}}}, "ascending order"},
		{"shape out of range", PhysicsRigidBodies{Shapes: box, Nodes: []NodePhysics{{Node: 2, Collider: collider(geom(1, -1, -1))}}}, "shape index 1 out of range"},
		{"mesh out of range", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 2, Collider: collider(geom(-1, 1, -1))}}}, "mesh index 1 out of range"},
		{"two geometries", PhysicsRigidBodies{Shapes: box, Nodes: []NodePhysics{{Node: 2, Collider: collider(geom(0, 0, -1))}}}, "exactly one of shape, mesh and node"},
		{"material out of range", PhysicsRigidBodies{Shapes: box, Nodes: []NodePhysics{{Node: 2, Collider: &PhysicsCollider{Geometry: geom(0, -1, -1), PhysicsMaterial: 0, CollisionFilter: -1}}}}, "physics material index 0 out of range"},
		{"filter out of range", PhysicsRigidBodies{Shapes: box, Nodes: []NodePhysics{{Node: 2, Trigger: &PhysicsTrigger{Geometry: geom(0, -1, -1), HasGeometry: true, CollisionFilter: 3}}}}, "collision filter index 3 out of range"},
		{"joint out of range", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 2, Joint: &PhysicsNodeJoint{ConnectedNode: 1, Joint: 0}}}}, "physics joint index 0 out of range"},
		{"connected node out of range", PhysicsRigidBodies{Joints: []PhysicsJoint{{}}, Nodes: []NodePhysics{{Node: 2, Joint: &PhysicsNodeJoint{ConnectedNode: 7, Joint: 0}}}}, "node index 7 out of range"},
		{"limit min above max", PhysicsRigidBodies{Joints: joint}, "greater than max"},
		{"limit without axes", PhysicsRigidBodies{Joints: []PhysicsJoint{{Limits: []PhysicsJointLimit{{}}}}}, "exactly one of linearAxes and angularAxes"},
		{"drive without type", PhysicsRigidBodies{Joints: []PhysicsJoint{{Drives: []PhysicsJointDrive{{Mode: PhysicsDriveForce}}}}}, "missing its type"},
		{"bad combine", PhysicsRigidBodies{Materials: []PhysicsMaterial{{FrictionCombine: "sum"}}}, "combine mode"},
		{"both filter lists", PhysicsRigidBodies{CollisionFilters: []PhysicsCollisionFilter{{CollideWithSystems: []string{"a"}, NotCollideWithSystems: []string{"b"}}}}, "keep one"},
		{"empty box", PhysicsRigidBodies{Shapes: []ImplicitShape{{Type: ImplicitBox}}}, "box size"},
		{"compound trigger outside the subtree", PhysicsRigidBodies{Shapes: box, Nodes: []NodePhysics{
			{Node: 1, Trigger: &PhysicsTrigger{Geometry: geom(0, -1, -1), HasGeometry: true, CollisionFilter: -1}},
			{Node: 2, Trigger: &PhysicsTrigger{Nodes: []int{1}, CollisionFilter: -1}},
		}}, "not a descendant"},
		{"non-finite mass", PhysicsRigidBodies{Nodes: []NodePhysics{{Node: 2, Motion: &PhysicsMotion{Mass: float32(math.NaN()), HasMass: true, GravityFactor: 1}}}}, "NaN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SetPhysicsRigidBodies(in, &tc.p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
	_, err := SetPhysicsRigidBodies(in, &PhysicsRigidBodies{Joints: joint})
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Fix != fixSetPhysicsRigidBodies || le.Field == "" {
		t.Fatalf("validation error = %#v, want a loaderr.Error naming the field with the SetPhysicsRigidBodies fix", err)
	}
}
