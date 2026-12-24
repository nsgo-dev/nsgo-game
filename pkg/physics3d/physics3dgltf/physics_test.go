package physics3dgltf_test

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3dgltf"
)

// loadKHRPhysicsGLTF loads a glTF document with the unit box mesh, nodes and root extensions (KHR_physics_rigid_bodies, KHR_implicit_shapes).
func loadKHRPhysicsGLTF(t *testing.T, nodes []map[string]any, roots []int, extensions map[string]any) *gltf.Document {
	t.Helper()
	var docMap map[string]any
	if err := json.Unmarshal(buildGLTFJSONWithBoxMesh(t, nodes, roots), &docMap); err != nil {
		t.Fatal(err)
	}
	if extensions != nil {
		docMap["extensions"] = extensions
		docMap["extensionsUsed"] = []string{gltf.ExtPhysicsRigidBodies, gltf.ExtImplicitShapes}
	}
	data, err := json.Marshal(docMap)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc
}

func khr(props map[string]any) map[string]any {
	return map[string]any{gltf.ExtPhysicsRigidBodies: props}
}

func shapes(list ...map[string]any) map[string]any {
	return map[string]any{"shapes": list}
}

func isFiniteVec3(v physics3d.Vec3) bool {
	for _, c := range [3]float32{v.X, v.Y, v.Z} {
		if math.IsNaN(float64(c)) || math.IsInf(float64(c), 0) {
			return false
		}
	}
	return true
}

// yawAngle returns the rotation of q about +Y, for a q that rotates about Y only.
func yawAngle(q physics3d.Quat) float64 {
	return 2 * math.Atan2(float64(q.Y), float64(q.W))
}

func TestPhysicsHingedDoorSwingsBetweenItsLimits(t *testing.T) {
	const maxAngle = 110 * math.Pi / 180
	nodes := []map[string]any{
		{"name": "Frame", "translation": []float32{0, 1, 0}, "children": []int{1},
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"shape": 1}}})},
		{"name": "FrameHinge",
			"extensions": khr(map[string]any{"joint": map[string]any{"connectedNode": 3, "joint": 0}})},
		{"name": "Door", "translation": []float32{0.6, 1, 0}, "children": []int{3},
			"extensions": khr(map[string]any{
				"motion": map[string]any{"mass": 20, "inertiaDiagonal": []float32{6.67, 1.67, 8.33},
					// Swinging at 2 rad/s about the hinge 0.6 m away, so the joint does not have to spread the spin over the door's mass first.
					"angularVelocity": []float32{0, 2, 0}, "linearVelocity": []float32{0, 0, -1.2}},
				"collider": map[string]any{"geometry": map[string]any{"shape": 0}},
			})},
		{"name": "DoorHinge", "translation": []float32{-0.6, 0, 0}},
	}
	ext := map[string]any{
		gltf.ExtImplicitShapes: shapes(
			map[string]any{"type": "box", "box": map[string]any{"size": []float32{1, 2, 0.05}}},
			map[string]any{"type": "box", "box": map[string]any{"size": []float32{0.1, 2, 0.1}}},
		),
		gltf.ExtPhysicsRigidBodies: map[string]any{"physicsJoints": []map[string]any{{
			"limits": []map[string]any{
				{"linearAxes": []int{0, 1, 2}, "max": 0},
				{"angularAxes": []int{1}, "min": 0, "max": maxAngle},
				{"angularAxes": []int{0, 2}, "max": 0},
			},
		}}},
	}
	doc := loadKHRPhysicsGLTF(t, nodes, []int{0, 2}, ext)
	w := physics3d.NewWorld()
	p, err := physics3dgltf.AddPhysics(w, doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	door, frame := p.Body(2), p.Body(0)
	if door == nil || frame == nil || len(p.Joints) != 1 {
		t.Fatalf("bodies %v %v, joints %d", door, frame, len(p.Joints))
	}
	if door.Mass != 20 || door.Static || door.Kinematic {
		t.Fatalf("door mass %v static %v kinematic %v, want the authored 20 kg dynamic body", door.Mass, door.Static, door.Kinematic)
	}
	wantInv := physics3d.SymMat3{XX: 1 / 6.67, YY: 1 / 1.67, ZZ: 1 / 8.33}
	if !approx(door.InvInertiaTensor.XX, wantInv.XX, 1e-6) || !approx(door.InvInertiaTensor.YY, wantInv.YY, 1e-6) || !approx(door.InvInertiaTensor.ZZ, wantInv.ZZ, 1e-6) {
		t.Fatalf("door inverse inertia %+v, want %+v from the authored diagonal", door.InvInertiaTensor, wantInv)
	}
	if j := p.Joints[0].Joint; j.BodyA != frame || j.BodyB != door {
		t.Fatalf("joint bodies %v %v, want the frame and the door", j.BodyA, j.BodyB)
	}

	dt := time.Second / 60
	hinge := physics3d.Vec3{Y: 1}
	checkHinge := func(phase string) {
		t.Helper()
		edge := door.Pos.Add(door.Rot.RotateVec(physics3d.Vec3{X: -0.6}))
		if !(edge.Dist(hinge) <= 0.02) {
			t.Fatalf("%s: hinge point %v drifted from %v", phase, edge, hinge)
		}
		if !(math.Abs(float64(door.Rot.X)) <= 0.01) || !(math.Abs(float64(door.Rot.Z)) <= 0.01) {
			t.Fatalf("%s: door rotation %v leaves the vertical hinge axis", phase, door.Rot)
		}
	}
	peak := 0.0
	for range 180 {
		w.Step(dt)
		peak = max(peak, yawAngle(door.Rot))
		checkHinge("opening")
	}
	if !(peak <= maxAngle+0.05) || !(yawAngle(door.Rot) >= maxAngle-0.1) {
		t.Fatalf("door opened to peak %.3f rad and rests at %.3f, want it stopped at the %.3f rad limit", peak, yawAngle(door.Rot), maxAngle)
	}

	door.AngVel = physics3d.Vec3{Y: -3}
	door.Vel = door.AngVel.Cross(door.Pos.Sub(hinge))
	door.Wake()
	low := maxAngle
	for range 180 {
		w.Step(dt)
		low = min(low, yawAngle(door.Rot))
		checkHinge("closing")
	}
	if !(low >= -0.05) || !(yawAngle(door.Rot) <= 0.1) {
		t.Fatalf("door closed to %.3f rad and rests at %.3f, want it stopped at the 0 rad limit", low, yawAngle(door.Rot))
	}

	p.RemoveFromWorld(w)
	if len(w.Bodies()) != 0 || len(w.Joints()) != 0 {
		t.Fatalf("after RemoveFromWorld: %d bodies, %d joints", len(w.Bodies()), len(w.Joints()))
	}
}

func TestPhysicsStaticMeshAndHullCollideLikeExtrasCollider(t *testing.T) {
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(30))
	rotation := []float32{rot.X, rot.Y, rot.Z, rot.W}
	khrDoc := loadKHRPhysicsGLTF(t, []map[string]any{
		{"name": "Ground", "mesh": 0, "translation": []float32{0, -0.5, 0}, "scale": []float32{10, 1, 10},
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"node": 0}}})},
		{"name": "Rock", "mesh": 0, "translation": []float32{3, 0.5, 0}, "rotation": rotation,
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"node": 1, "convexHull": true}}})},
	}, []int{0, 1}, map[string]any{gltf.ExtPhysicsRigidBodies: map[string]any{}})
	// The draft has named the mesh itself since January 2026; earlier exports name the node that holds it.
	khrMeshDoc := loadKHRPhysicsGLTF(t, []map[string]any{
		{"name": "Ground", "mesh": 0, "translation": []float32{0, -0.5, 0}, "scale": []float32{10, 1, 10},
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"mesh": 0}}})},
		{"name": "Rock", "translation": []float32{3, 0.5, 0}, "rotation": rotation,
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"mesh": 0, "convexHull": true}}})},
	}, []int{0, 1}, map[string]any{gltf.ExtPhysicsRigidBodies: map[string]any{}})
	extrasDoc := loadKHRPhysicsGLTF(t, []map[string]any{
		{"name": "Ground-col", "mesh": 0, "translation": []float32{0, -0.5, 0}, "scale": []float32{10, 1, 10}},
		{"name": "Rock-convcol", "mesh": 0, "translation": []float32{3, 0.5, 0}, "rotation": rotation},
	}, []int{0, 1}, nil)

	simulate := func(build func(w *physics3d.World) error) [2]physics3d.Vec3 {
		t.Helper()
		w := physics3d.NewWorld()
		if err := build(w); err != nil {
			t.Fatal(err)
		}
		onRock := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 3, Y: 2}, 1))
		onGround := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -2, Y: 2}, 1))
		for range 180 {
			w.Step(time.Second / 60)
		}
		return [2]physics3d.Vec3{onRock.Pos, onGround.Pos}
	}
	want := simulate(func(w *physics3d.World) error {
		_, err := physics3dgltf.AddColliders(w, extrasDoc, physics3dgltf.ColliderOptions{})
		return err
	})
	for _, form := range []struct {
		name string
		doc  *gltf.Document
	}{{"node geometry", khrDoc}, {"mesh geometry", khrMeshDoc}} {
		got := simulate(func(w *physics3d.World) error {
			p, err := physics3dgltf.AddPhysics(w, form.doc, physics3dgltf.PhysicsOptions{})
			if err == nil && (len(p.TriMeshes) != 1 || len(p.Bodies) != 1 || p.Bodies[0].Body.Shape.Kind != physics3d.ShapeConvexHull) {
				t.Fatalf("%s: %d trimeshes, %d bodies, want the ground mesh and the rock hull", form.name, len(p.TriMeshes), len(p.Bodies))
			}
			return err
		})
		for i, name := range []string{"sphere on the rock", "sphere on the ground"} {
			if !(got[i].Dist(want[i]) <= 1e-3) {
				t.Fatalf("%s: %s rests at %v with KHR colliders, %v with the extras.collider setup", form.name, name, got[i], want[i])
			}
		}
		if !approx(got[0].Y, 1.3, 0.02) || !approx(got[1].Y, 0.3, 0.02) {
			t.Fatalf("%s: spheres rest at %v, want on the rock top (1.3) and the ground (0.3)", form.name, got)
		}
	}
}

func TestPhysicsWithoutExtensionMatchesColliders(t *testing.T) {
	doc := loadKHRPhysicsGLTF(t, []map[string]any{
		{"name": "LevelRoot", "translation": []float32{0, 1, 0}, "children": []int{1, 2, 3, 4, 5}},
		{"name": "FloorVisual", "mesh": 0, "translation": []float32{0, -0.25, 0}, "scale": []float32{20, 0.5, 20}},
		{"name": "Floor-colonly", "mesh": 0, "translation": []float32{0, -0.25, 0}, "scale": []float32{20, 0.5, 20}},
		{"name": "Wall-boxcolonly", "mesh": 0, "translation": []float32{5, 2, 0}, "scale": []float32{1, 4, 10}},
		{"name": "Rock-convcol", "mesh": 0, "translation": []float32{-4, 0.5, 0}},
		{"name": "Ball", "mesh": 0, "translation": []float32{-6, 0.5, 0}, "extras": map[string]any{"collider": map[string]any{"shape": "sphere", "friction": 0.9, "layer": 2}}},
	}, []int{0}, nil)
	for _, opts := range []physics3dgltf.ColliderOptions{{}, {IncludeUnmarked: true, TagPrefix: "lvl/", Friction: 0.3}} {
		want, err := physics3dgltf.BuildColliders(doc, opts)
		if err != nil {
			t.Fatal(err)
		}
		got, err := physics3dgltf.BuildPhysics(doc, physics3dgltf.PhysicsOptions{ColliderOptions: opts})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Bodies) != len(want.Bodies) || len(got.TriMeshes) != len(want.TriMeshes) || len(got.Joints) != 0 {
			t.Fatalf("%+v: %d bodies, %d trimeshes, want %d and %d", opts, len(got.Bodies), len(got.TriMeshes), len(want.Bodies), len(want.TriMeshes))
		}
		for i, nb := range got.Bodies {
			if !reflect.DeepEqual(*nb.Body, *want.Bodies[i]) {
				t.Fatalf("%+v: body %d = %+v, want %+v", opts, i, *nb.Body, *want.Bodies[i])
			}
		}
		for i, nt := range got.TriMeshes {
			if !reflect.DeepEqual(*nt.TriMesh, *want.TriMeshes[i]) {
				t.Fatalf("%+v: trimesh %d differs from BuildColliders", opts, i)
			}
		}
	}
}

func TestPhysicsBodiesMaterialsFiltersAndTriggers(t *testing.T) {
	yaw := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))
	geom := func(shape int) map[string]any { return map[string]any{"geometry": map[string]any{"shape": shape}} }
	nodes := []map[string]any{
		{"name": "Crate", "translation": []float32{0, 3, 0}, "rotation": []float32{yaw.X, yaw.Y, yaw.Z, yaw.W}, "children": []int{1, 2},
			"extensions": khr(map[string]any{
				"motion":   map[string]any{"linearVelocity": []float32{1, 0, 0}, "gravityFactor": 0},
				"collider": map[string]any{"geometry": map[string]any{"shape": 0}, "physicsMaterial": 0, "collisionFilter": 0},
			})},
		{"name": "Handle", "translation": []float32{0, 0.75, 0},
			"extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"shape": 1}, "collisionFilter": 1}})},
		{"name": "Sensor", "extensions": khr(map[string]any{"trigger": geom(1)})},
		{"name": "Floor", "extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"shape": 2}, "physicsMaterial": 0}})},
		{"name": "Zone", "children": []int{5, 6}, "extensions": khr(map[string]any{"trigger": map[string]any{"nodes": []int{5, 6}}})},
		{"name": "ZoneA", "translation": []float32{5, 0, 0}, "extensions": khr(map[string]any{"trigger": geom(0)})},
		{"name": "ZoneB", "translation": []float32{6, 0, 0}, "extensions": khr(map[string]any{"trigger": geom(1)})},
		{"name": "Legacy", "mesh": 0, "translation": []float32{-5, 0.5, 0}, "extras": map[string]any{"collider": "box"},
			"extensions": khr(map[string]any{"collider": geom(1)})},
		{"name": "Lift", "translation": []float32{-8, 1, 0}, "extensions": khr(map[string]any{"motion": map[string]any{"mass": 0}, "collider": geom(1)})},
		{"name": "Pivot", "translation": []float32{8, 5, 0}, "extensions": khr(map[string]any{"motion": map[string]any{"mass": 2}})},
	}
	ext := map[string]any{
		gltf.ExtImplicitShapes: shapes(
			map[string]any{"type": "box", "box": map[string]any{"size": []float32{1, 1, 1}}},
			map[string]any{"type": "sphere", "sphere": map[string]any{"radius": 0.25}},
			map[string]any{"type": "plane"},
		),
		gltf.ExtPhysicsRigidBodies: map[string]any{
			"physicsMaterials": []map[string]any{{"staticFriction": 0.9, "dynamicFriction": 0.7, "restitution": 0.2}},
			"collisionFilters": []map[string]any{
				{"collisionSystems": []string{"crate"}, "notCollideWithSystems": []string{"zone"}},
				{"collisionSystems": []string{"handle"}, "collideWithSystems": []string{"crate"}},
			},
		},
	}
	doc := loadKHRPhysicsGLTF(t, nodes, []int{0, 3, 4, 7, 8, 9}, ext)
	p, err := physics3dgltf.BuildPhysics(doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.CollisionSystems, []string{"crate", "handle", "zone"}) {
		t.Fatalf("collision systems = %v", p.CollisionSystems)
	}
	var nodesWithBodies []int
	for _, nb := range p.Bodies {
		nodesWithBodies = append(nodesWithBodies, nb.Node)
	}
	if want := []int{7, 3, 4, 0, 8, 9}; !slices.Equal(nodesWithBodies, want) {
		t.Fatalf("bodies for nodes %v, want %v (legacy statics, KHR statics and triggers, then motions)", nodesWithBodies, want)
	}

	crate := p.Body(0)
	if crate.Shape.Kind != physics3d.ShapeCompound || len(crate.Shape.Children) != 3 {
		t.Fatalf("crate shape %+v, want a compound of the box, the handle sphere and the sensor", crate.Shape)
	}
	box, handle, sensor := crate.Shape.Children[0], crate.Shape.Children[1], crate.Shape.Children[2]
	if box.Shape.Kind != physics3d.ShapeBox || box.Layer != physics3d.LayerBit(0) || box.Mask != physics3d.LayerAll&^physics3d.LayerBit(2) || box.Trigger {
		t.Fatalf("box child %+v", box)
	}
	if handle.Shape.Kind != physics3d.ShapeSphere || !(handle.Offset.Dist(physics3d.Vec3{Y: 0.75}) <= 1e-5) || handle.Layer != physics3d.LayerBit(1) || handle.Mask != physics3d.LayerBit(0) {
		t.Fatalf("handle child %+v", handle)
	}
	if !sensor.Trigger || sensor.Shape.Kind != physics3d.ShapeSphere {
		t.Fatalf("sensor child %+v", sensor)
	}
	wantMass := float32(1000 * (1 + 4.0/3.0*math.Pi*0.25*0.25*0.25))
	if !approx(crate.Mass, wantMass, 0.5) {
		t.Fatalf("crate mass %v, want %v from the default density", crate.Mass, wantMass)
	}
	if !(crate.Vel.Dist(physics3d.Vec3{Z: -1}) <= 1e-5) || crate.GravityScale != 0 || crate.Friction != 0.7 || crate.Restitution != 0.2 {
		t.Fatalf("crate vel %v gravity %v friction %v restitution %v", crate.Vel, crate.GravityScale, crate.Friction, crate.Restitution)
	}
	if !(crate.CenterOfMass.Y > 0) {
		t.Fatalf("crate center of mass %v, want it raised toward the handle", crate.CenterOfMass)
	}

	floor := p.Body(3)
	if !floor.Static || floor.Shape.Kind != physics3d.ShapeBox || !approx(floor.Shape.Box.Center.Y, -0.5, 1e-6) || !approx(floor.Shape.Box.HalfExtents.Y, 0.5, 1e-6) || floor.Friction != 0.7 {
		t.Fatalf("floor %+v, want a static slab under y = 0", floor)
	}
	zone := p.Body(4)
	if !zone.IsTrigger || !zone.Static || len(zone.Shape.Children) != 2 || p.Body(5) != nil || p.Body(6) != nil {
		t.Fatalf("zone %+v, want one static compound trigger for ZoneA and ZoneB", zone)
	}
	if legacy := p.Body(7); legacy.Shape.Kind != physics3d.ShapeBox {
		t.Fatalf("legacy node shape %v, want extras.collider's box to win over the KHR sphere", legacy.Shape.Kind)
	}
	if lift := p.Body(8); !lift.Kinematic {
		t.Fatal("a motion with mass 0 (infinite) is kinematic")
	}

	w := physics3d.NewWorld()
	p.AddToWorld(w)
	pivot := p.Body(9)
	for range 30 {
		w.Step(time.Second / 60)
	}
	if !isFiniteVec3(pivot.Pos) || !(pivot.Pos.Y < 5) || p.Body(0).Pos.Y != 3 {
		t.Fatalf("pivot %v (falls under gravity), crate y %v (gravity factor 0)", pivot.Pos, p.Body(0).Pos.Y)
	}
}

func TestPhysicsAccelerationDriveSpinsToTargetVelocity(t *testing.T) {
	nodes := []map[string]any{
		{"name": "Mount", "translation": []float32{0, 2, 0}, "extensions": khr(map[string]any{"joint": map[string]any{"connectedNode": 1, "joint": 0}})},
		{"name": "Wheel", "translation": []float32{0, 2, 0}, "extensions": khr(map[string]any{
			"motion":   map[string]any{"mass": 2},
			"collider": map[string]any{"geometry": map[string]any{"shape": 0}},
		})},
	}
	ext := map[string]any{
		gltf.ExtImplicitShapes: shapes(map[string]any{"type": "cylinder", "cylinder": map[string]any{"height": 0.2, "radiusTop": 0.5, "radiusBottom": 0.5}}),
		gltf.ExtPhysicsRigidBodies: map[string]any{"physicsJoints": []map[string]any{{
			"limits": []map[string]any{{"linearAxes": []int{0, 1, 2}, "max": 0}, {"angularAxes": []int{0, 2}, "max": 0}},
			"drives": []map[string]any{{"type": "angular", "mode": "acceleration", "axis": 1, "velocityTarget": 4, "damping": 30}},
		}}},
	}
	doc := loadKHRPhysicsGLTF(t, nodes, []int{0, 1}, ext)
	w := physics3d.NewWorld()
	p, err := physics3dgltf.AddPhysics(w, doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wheel := p.Body(1)
	if wheel.Shape.Kind != physics3d.ShapeCylinder {
		t.Fatalf("wheel shape %v, want the implicit cylinder", wheel.Shape.Kind)
	}
	cfg := p.Joints[0].Joint.Angular[1]
	if cfg.Drive != physics3d.DriveVelocity || cfg.TargetVel != 4 || !(cfg.Damping > 0) || !(cfg.Damping < 30) {
		t.Fatalf("drive %+v, want a velocity drive whose damping is scaled by the wheel's moment of inertia", cfg)
	}
	for range 120 {
		w.Step(time.Second / 60)
	}
	if !approx(wheel.AngVel.Y, 4, 0.2) || !(wheel.Pos.Dist(physics3d.Vec3{Y: 2}) <= 0.02) {
		t.Fatalf("wheel spins at %v and sits at %v, want 4 rad/s about Y on the mount", wheel.AngVel, wheel.Pos)
	}
}

func TestPhysicsAuthoredInertiaOrientationAndCenterOfMass(t *testing.T) {
	// The principal axes are turned 90 degrees about Z, so the 1 kg*m^2 moment lies along node Y and the 2 kg*m^2 one along node X; the zero (infinite) moment stays on Z.
	turn := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math3d.DegToRad(90))
	nodes := []map[string]any{
		{"name": "Body", "translation": []float32{0, 2, 0}, "extensions": khr(map[string]any{
			"motion": map[string]any{"mass": 3, "centerOfMass": []float32{0.1, 0.2, 0},
				"inertiaDiagonal": []float32{1, 2, 0}, "inertiaOrientation": []float32{turn.X, turn.Y, turn.Z, turn.W}},
			"collider": map[string]any{"geometry": map[string]any{"shape": 0}},
		})},
		{"name": "Measured", "translation": []float32{4, 2, 0}, "extensions": khr(map[string]any{
			"motion":   map[string]any{"mass": 2, "centerOfMass": []float32{0, 0.5, 0}},
			"collider": map[string]any{"geometry": map[string]any{"shape": 0}},
		})},
	}
	ext := map[string]any{gltf.ExtImplicitShapes: shapes(map[string]any{"type": "box", "box": map[string]any{"size": []float32{1, 1, 1}}})}
	doc := loadKHRPhysicsGLTF(t, nodes, []int{0, 1}, ext)
	w := physics3d.NewWorld()
	p, err := physics3dgltf.AddPhysics(w, doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	body := p.Body(0)
	inv := body.InvInertiaTensor
	if !approx(inv.XX, 0.5, 1e-5) || !approx(inv.YY, 1, 1e-5) || !approx(inv.ZZ, 0, 1e-6) || !approx(inv.XY, 0, 1e-5) {
		t.Fatalf("inverse inertia %+v after AddBody, want the authored diagonal turned onto the node axes", inv)
	}
	if body.CenterOfMass != (physics3d.Vec3{X: 0.1, Y: 0.2}) || body.Mass != 3 {
		t.Fatalf("center of mass %v, mass %v, want the authored ones", body.CenterOfMass, body.Mass)
	}
	// A 2 kg unit cube has Ixx = Izz = 2/6 about its center; 0.5 m away along Y the parallel-axis theorem adds 2*0.5^2 to both.
	measured := p.Body(1)
	wantI := float32(2.0/6.0 + 2*0.25)
	if mi := measured.InvInertiaTensor; !approx(mi.XX, 1/wantI, 1e-4) || !approx(mi.ZZ, 1/wantI, 1e-4) || !approx(mi.YY, 3, 1e-4) {
		t.Fatalf("inverse inertia %+v, want the cube's inertia moved to the authored center of mass", mi)
	}
}

func TestPhysicsSoftLimitsKeepTheirRangeAlongsideDrives(t *testing.T) {
	nodes := []map[string]any{
		{"name": "Base", "extensions": khr(map[string]any{"joint": map[string]any{"connectedNode": 1, "joint": 0}})},
		{"name": "Arm", "extensions": khr(map[string]any{"motion": map[string]any{"mass": 1}, "collider": map[string]any{"geometry": map[string]any{"shape": 0}}})},
	}
	ext := map[string]any{
		gltf.ExtImplicitShapes: shapes(map[string]any{"type": "sphere"}),
		gltf.ExtPhysicsRigidBodies: map[string]any{"physicsJoints": []map[string]any{{
			"limits": []map[string]any{
				{"linearAxes": []int{0, 1, 2}, "max": 0, "stiffness": 500, "damping": 5},
				{"angularAxes": []int{1}, "min": -0.5, "max": 0.5, "stiffness": 80, "damping": 3},
				{"angularAxes": []int{0, 2}, "max": 0},
			},
			"drives": []map[string]any{{"type": "angular", "mode": "force", "axis": 1, "positionTarget": 0.25, "stiffness": 20, "damping": 1}},
		}}},
	}
	doc := loadKHRPhysicsGLTF(t, nodes, []int{0, 1}, ext)
	p, err := physics3dgltf.BuildPhysics(doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	j := p.Joints[0].Joint
	for ax, cfg := range j.Linear {
		if cfg.Mode != physics3d.AxisLimited || cfg.Min != 0 || cfg.Max != 0 || cfg.LimitStiffness != 500 || cfg.LimitDamping != 5 {
			t.Fatalf("linear axis %d = %+v, want a soft limit holding it at 0", ax, cfg)
		}
	}
	yaw := j.Angular[1]
	if yaw.Mode != physics3d.AxisLimited || yaw.Min != -0.5 || yaw.Max != 0.5 || yaw.LimitStiffness != 80 || yaw.LimitDamping != 3 {
		t.Fatalf("angular Y = %+v, want the soft [-0.5, 0.5] limit", yaw)
	}
	if yaw.Drive != physics3d.DrivePosition || yaw.TargetPos != 0.25 || yaw.Stiffness != 20 || yaw.Damping != 1 {
		t.Fatalf("angular Y = %+v, want the drive kept beside the soft limit", yaw)
	}
	if j.Angular[0].Mode != physics3d.AxisLocked || j.Angular[2].Mode != physics3d.AxisLocked {
		t.Fatalf("angular X and Z = %+v %+v, want the hard zero range locked", j.Angular[0], j.Angular[2])
	}
}

func TestBuildPhysicsRejectsInvalidExtension(t *testing.T) {
	doc := loadKHRPhysicsGLTF(t, []map[string]any{
		{"name": "Bad", "extensions": khr(map[string]any{"collider": map[string]any{"geometry": map[string]any{"shape": 4}}})},
	}, []int{0}, map[string]any{gltf.ExtImplicitShapes: shapes(map[string]any{"type": "sphere"})})
	if _, err := physics3dgltf.BuildPhysics(doc, physics3dgltf.PhysicsOptions{}); err == nil {
		t.Fatal("BuildPhysics accepted a collider whose shape index is out of range")
	}
}
