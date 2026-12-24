package sceneformat_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestBuildPhysics3DFromNodesWithoutBuiltScene(t *testing.T) {
	yamlData := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 10
        scaleY: 1
        scaleZ: 10
        components:
          body3d:
            kind: static
          collider3d:
            shape: box
      - id: rig
        x: 2
        y: 1
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        children:
          - id: crate
            mesh: box
            y: 1.5
            components:
              body3d:
                kind: dynamic
                mass: 2
              collider3d:
                shape: box
`)
	doc, err := sceneformat.Parse(yamlData)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("")
	nodes, err := sceneformat.BuildNodes3D(doc, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	built3D, err := sceneformat.BuildPhysics3D(nodes, nil, &sceneformat.PhysicsSettings{
		HasGravity3D:       true,
		Gravity3D:          physics3d.Vec3{Y: -10},
		SolverIterations3D: 10,
	}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics3D: %v", err)
	}
	if built3D.World.Gravity != (physics3d.Vec3{Y: -10}) || built3D.World.SolverIterations != 10 {
		t.Fatalf("world settings = (%v, %d), want ({0 -10 0}, 10)", built3D.World.Gravity, built3D.World.SolverIterations)
	}
	crateBody := built3D.Bodies["crate"]
	if crateBody == nil {
		t.Fatal("missing crate body")
	}
	// rig is at (2, 1, 0) scale 2; crate local is (0, 1.5, 0) -> world is (2, 4, 0).
	if crateBody.Pos != (physics3d.Vec3{X: 2, Y: 4, Z: 0}) {
		t.Fatalf("crate initial world pos = %v, want {2 4 0}", crateBody.Pos)
	}

	// Step and sync back into the scene3d node and ObjectDoc.
	built3D.World.Step(time.Second / 60)
	crateNode := nodes.Objects["crate"]
	crateDoc := crateNode.UserData.(*sceneformat.ObjectDoc)
	sceneformat.SyncNode3DFromWorldPose(crateNode, crateDoc, crateBody.Pos, crateBody.Rot)
	if wt := crateNode.WorldTransform().Pos; !(wt.Sub(math3d.Vec3{X: crateBody.Pos.X, Y: crateBody.Pos.Y, Z: crateBody.Pos.Z}).Len() <= 1e-4) {
		t.Fatalf("synced world pos = %v, body.Pos = %v", wt, crateBody.Pos)
	}
	if crateDoc.X != crateNode.Local.Pos.X || crateDoc.Y != crateNode.Local.Pos.Y || crateDoc.PosZ != crateNode.Local.Pos.Z {
		t.Fatalf("ObjectDoc pos (%v, %v, %v) != node.Local.Pos %v", crateDoc.X, crateDoc.Y, crateDoc.PosZ, crateNode.Local.Pos)
	}

	// Validation errors.
	if _, err := sceneformat.BuildPhysics3D(nil, nil, nil, nil); err == nil {
		t.Fatal("BuildPhysics3D(nil) succeeded, want error")
	}
	if _, err := sceneformat.BuildPhysics3D(nodes, nil, &sceneformat.PhysicsSettings{HasGravity3D: true, Gravity3D: physics3d.Vec3{Y: float32(math.NaN())}}, nil); err == nil {
		t.Fatal("BuildPhysics3D NaN gravity succeeded, want error")
	}
	if _, err := sceneformat.BuildPhysics3D(nodes, nil, &sceneformat.PhysicsSettings{SolverIterations3D: -2}, nil); err == nil {
		t.Fatal("BuildPhysics3D negative solverIterations3D succeeded, want error")
	}
	if _, err := sceneformat.BuildPhysics3D(nodes, nil, &sceneformat.PhysicsSettings{FixedStep: -time.Millisecond}, nil); err == nil {
		t.Fatal("BuildPhysics3D negative fixedStep succeeded, want error")
	}
}

func TestBuildPhysics3DBuildsJointsInDocumentOrder(t *testing.T) {
	yamlData := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: frame
        y: 1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.1, height: 2, depth: 0.1 }
      - id: door
        x: 0.5
        y: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 10, vz: -2 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: door_hinge
        y: 1
        components:
          joint3d:
            version: 1
            kind: hinge
            bodyA: frame
            bodyB: door
            axisY: 1
            limits: true
            min: 0
            max: 1.57
      - id: knob
        x: 0.9
        y: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 0.5 }
          collider3d: { version: 1, shape: sphere, radius: 0.1 }
      - id: knob_weld
        x: 0.9
        y: 1
        components:
          joint3d:
            version: 1
            kind: fixed
            bodyA: door
            bodyB: knob
`)
	doc, err := sceneformat.Parse(yamlData)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("")
	nodes, err := sceneformat.BuildNodes3D(doc, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	order := []string{"frame", "door", "door_hinge", "knob", "knob_weld"}
	built3D, err := sceneformat.BuildPhysics3D(nodes, order, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics3D: %v", err)
	}
	if len(built3D.JointOrder) != 2 || built3D.JointOrder[0] != "door_hinge" || built3D.JointOrder[1] != "knob_weld" {
		t.Fatalf("JointOrder = %v, want [door_hinge knob_weld]", built3D.JointOrder)
	}
	if _, ok := built3D.Joints["door_hinge"].(*physics3d.HingeJoint); !ok {
		t.Fatalf("Joints[door_hinge] = %T, want *physics3d.HingeJoint", built3D.Joints["door_hinge"])
	}
	if _, ok := built3D.Joints["knob_weld"].(*physics3d.FixedJoint); !ok {
		t.Fatalf("Joints[knob_weld] = %T, want *physics3d.FixedJoint", built3D.Joints["knob_weld"])
	}
	if len(built3D.World.Joints()) != 2 {
		t.Fatalf("World.Joints() len = %d, want 2", len(built3D.World.Joints()))
	}
}
