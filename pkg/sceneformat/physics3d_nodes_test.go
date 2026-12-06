package sceneformat_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/physics3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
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
	if wt := crateNode.WorldTransform().Pos; wt.Sub(math3d.Vec3{X: crateBody.Pos.X, Y: crateBody.Pos.Y, Z: crateBody.Pos.Z}).Len() > 1e-4 {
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
