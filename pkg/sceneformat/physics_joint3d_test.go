package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func buildPhysicsFromYAML(t *testing.T, raw string, settings *sceneformat.PhysicsSettings) (*sceneformat.BuiltScene, *sceneformat.PhysicsScene) {
	t.Helper()
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{
		File:       "scenes/joint3d_test.scene.yaml",
		Components: sceneformat.PhysicsComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, settings, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	return built, ps
}

func assertVec3Near(t *testing.T, name string, got, want physics3d.Vec3, tol float32) {
	t.Helper()
	if !(got.Sub(want).Len() <= tol) {
		t.Fatalf("%s = %+v, want %+v (tol %v)", name, got, want, tol)
	}
}

func assertFloat32Near(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if !(float32(math.Abs(float64(got-want))) <= tol) {
		t.Fatalf("%s = %v, want %v (tol %v)", name, got, want, tol)
	}
}

func TestJoint3DComponentRegistered(t *testing.T) {
	if !sceneformat.IsPhysicsComponent(sceneformat.Joint3DComponentName) {
		t.Fatalf("IsPhysicsComponent(%q) = false, want true", sceneformat.Joint3DComponentName)
	}
	found := false
	for _, n := range sceneformat.PhysicsComponentNames() {
		if n == sceneformat.Joint3DComponentName {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("PhysicsComponentNames() missing %q", sceneformat.Joint3DComponentName)
	}
	reg := sceneformat.PhysicsComponentRegistry()
	ct, ok := reg.Lookup(sceneformat.Joint3DComponentName)
	if !ok {
		t.Fatalf("PhysicsComponentRegistry missing %q", sceneformat.Joint3DComponentName)
	}
	if _, ok := ct.Event("break"); !ok {
		t.Fatalf("Joint3DComponent missing declared event %q", "break")
	}
}

func TestJoint3DAllSevenKindsMatchGoConstruction(t *testing.T) {
	tests := []struct {
		name      string
		jointYAML string
		verify    func(t *testing.T, ps *sceneformat.PhysicsScene)
	}{
		{
			name: "hinge",
			jointYAML: `
                version: 1
                kind: hinge
                bodyA: a
                bodyB: b
                anchorX: 0.25
                anchorY: 0.5
                anchorZ: -0.25
                axisX: 0
                axisY: 2
                axisZ: 0
                limits: true
                min: -0.5
                max: 1.25
                motorTargetVel: 3.0
                motorMax: 12.0
                driveTarget: 0.4
                driveStiffness: 25.0
                driveDamping: 4.0
                driveMax: 15.0
                breakForce: 100.0
                breakTorque: 50.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.HingeJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.HingeJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewHingeJoint(a, b, physics3d.Vec3{X: 0.25, Y: 0.5, Z: -0.25}, physics3d.Vec3{X: -1.75, Y: 0.5, Z: -0.25}, physics3d.Vec3{Y: 1})
				want.EnableLimits = true
				want.MinAngle = -0.5
				want.MaxAngle = 1.25
				want.MotorTargetVel = 3.0
				want.MotorMaxTorque = 12.0
				want.DriveTargetAngle = 0.4
				want.DriveStiffness = 25.0
				want.DriveDamping = 4.0
				want.DriveMaxTorque = 15.0
				want.BreakForce = 100.0
				want.BreakTorque = 50.0
				want.CollideConnected = true

				if got.BodyA != want.BodyA || got.BodyB != want.BodyB {
					t.Fatalf("bodies mismatch")
				}
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				assertVec3Near(t, "LocalAxisA", got.LocalAxisA, want.LocalAxisA, 1e-5)
				assertVec3Near(t, "LocalAxisB", got.LocalAxisB, want.LocalAxisB, 1e-5)
				if got.EnableLimits != want.EnableLimits || got.MinAngle != want.MinAngle || got.MaxAngle != want.MaxAngle ||
					got.MotorTargetVel != want.MotorTargetVel || got.MotorMaxTorque != want.MotorMaxTorque ||
					got.DriveTargetAngle != want.DriveTargetAngle || got.DriveStiffness != want.DriveStiffness ||
					got.DriveDamping != want.DriveDamping || got.DriveMaxTorque != want.DriveMaxTorque ||
					got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque ||
					got.CollideConnected != want.CollideConnected {
					t.Fatalf("hinge fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "ball",
			jointYAML: `
                version: 1
                kind: ball
                bodyA: a
                bodyB: b
                anchorX: 1.0
                limits: true
                max: 0.75
                breakForce: 80.0
                breakTorque: 40.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.BallJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.BallJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewBallJoint(a, b, physics3d.Vec3{X: 1}, physics3d.Vec3{X: -1})
				want.ConeLimit = 0.75
				want.BreakForce = 80.0
				want.BreakTorque = 40.0
				want.CollideConnected = true
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				if got.ConeLimit != want.ConeLimit || got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque || got.CollideConnected != want.CollideConnected {
					t.Fatalf("ball fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "slider",
			jointYAML: `
                version: 1
                kind: slider
                bodyA: a
                bodyB: b
                limits: true
                min: -1.0
                max: 3.0
                motorTargetVel: 2.5
                motorMax: 30.0
                driveTarget: 1.5
                driveStiffness: 40.0
                driveDamping: 6.0
                driveMax: 50.0
                breakForce: 200.0
                breakTorque: 90.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.SliderJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.SliderJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewSliderJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{X: -2}, physics3d.Vec3{X: 1})
				want.EnableLimits = true
				want.MinTranslation = -1.0
				want.MaxTranslation = 3.0
				want.MotorTargetVel = 2.5
				want.MotorMaxForce = 30.0
				want.DriveTargetPos = 1.5
				want.DriveStiffness = 40.0
				want.DriveDamping = 6.0
				want.DriveMaxForce = 50.0
				want.BreakForce = 200.0
				want.BreakTorque = 90.0
				want.CollideConnected = true
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				assertVec3Near(t, "LocalAxisA", got.LocalAxisA, want.LocalAxisA, 1e-5)
				if got.EnableLimits != want.EnableLimits || got.MinTranslation != want.MinTranslation || got.MaxTranslation != want.MaxTranslation ||
					got.MotorTargetVel != want.MotorTargetVel || got.MotorMaxForce != want.MotorMaxForce ||
					got.DriveTargetPos != want.DriveTargetPos || got.DriveStiffness != want.DriveStiffness ||
					got.DriveDamping != want.DriveDamping || got.DriveMaxForce != want.DriveMaxForce ||
					got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque ||
					got.CollideConnected != want.CollideConnected {
					t.Fatalf("slider fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "fixed",
			jointYAML: `
                version: 1
                kind: fixed
                bodyA: a
                bodyB: b
                anchorX: 1.0
                breakForce: 500.0
                breakTorque: 250.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.FixedJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.FixedJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewFixedJoint(a, b, physics3d.Vec3{X: 1}, physics3d.Vec3{X: -1})
				want.BreakForce = 500.0
				want.BreakTorque = 250.0
				want.CollideConnected = true
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				if got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque || got.CollideConnected != want.CollideConnected {
					t.Fatalf("fixed fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "distance",
			jointYAML: `
                version: 1
                kind: distance
                bodyA: a
                bodyB: b
                minDistance: 0.5
                maxDistance: 2.5
                stiffness: 60.0
                damping: 3.5
                breakForce: 150.0
                breakTorque: 10.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.DistanceJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.DistanceJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewDistanceJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{X: -2}, 0.5, 2.5)
				want.Stiffness = 60.0
				want.Damping = 3.5
				want.BreakForce = 150.0
				want.BreakTorque = 10.0
				want.CollideConnected = true
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				if got.MinDistance != want.MinDistance || got.MaxDistance != want.MaxDistance ||
					got.Stiffness != want.Stiffness || got.Damping != want.Damping ||
					got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque ||
					got.CollideConnected != want.CollideConnected {
					t.Fatalf("distance fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "swingTwist",
			jointYAML: `
                version: 1
                kind: swingTwist
                bodyA: a
                bodyB: b
                axisZ: 1
                swingMin1: -0.6
                swingMax1: 0.8
                swingMin2: -0.4
                swingMax2: 0.5
                minTwist: -0.3
                maxTwist: 0.35
                breakForce: 120.0
                breakTorque: 70.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.SwingTwistJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewSwingTwistJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{X: -2}, physics3d.Vec3{Z: 1})
				want.EnableSwingLimits = true
				want.SwingMin1 = -0.6
				want.SwingMax1 = 0.8
				want.SwingMin2 = -0.4
				want.SwingMax2 = 0.5
				want.EnableTwistLimits = true
				want.MinTwist = -0.3
				want.MaxTwist = 0.35
				want.BreakForce = 120.0
				want.BreakTorque = 70.0
				want.CollideConnected = true
				assertVec3Near(t, "TwistAxisA", got.TwistAxisA, want.TwistAxisA, 1e-5)
				// Without planeX/Y/Z the swing frame is the one NewSwingTwistJoint derives from the twist axis.
				if got.PlaneAxisA != want.PlaneAxisA || got.TwistAxisB != want.TwistAxisB || got.PlaneAxisB != want.PlaneAxisB {
					t.Fatalf("swingTwist frame = (%+v, %+v, %+v), want (%+v, %+v, %+v)", got.PlaneAxisA, got.TwistAxisB, got.PlaneAxisB, want.PlaneAxisA, want.TwistAxisB, want.PlaneAxisB)
				}
				if got.EnableSwingLimits != want.EnableSwingLimits || got.EnableTwistLimits != want.EnableTwistLimits ||
					got.SwingMin1 != want.SwingMin1 || got.SwingMax1 != want.SwingMax1 ||
					got.SwingMin2 != want.SwingMin2 || got.SwingMax2 != want.SwingMax2 ||
					got.MinTwist != want.MinTwist || got.MaxTwist != want.MaxTwist ||
					got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque ||
					got.CollideConnected != want.CollideConnected {
					t.Fatalf("swingTwist fields mismatch:\ngot  %+v\nwant %+v", got, want)
				}
			},
		},
		{
			name: "sixDof",
			jointYAML: `
                version: 1
                kind: sixDof
                bodyA: a
                bodyB: b
                linear:
                  - { mode: locked }
                  - { mode: limited, min: -0.5, max: 0.5, stiffness: 20, damping: 2 }
                  - { mode: free, drive: velocity, targetVel: 1.5, maxForce: 10 }
                angular:
                  - { mode: locked }
                  - { mode: limited, min: -1.0, max: 1.0, drive: position, stiffness: 30, damping: 3, targetPos: 0.25, maxForce: 25 }
                  - { mode: locked }
                breakForce: 300.0
                breakTorque: 150.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.SixDOFJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.SixDOFJoint", ps.Joints3D["j"])
				}
				a, b := ps.Bodies3D["a"], ps.Bodies3D["b"]
				want := physics3d.NewSixDOFJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{X: -2})
				want.Linear = [3]physics3d.AxisConfig{
					{Mode: physics3d.AxisLocked},
					{Mode: physics3d.AxisLimited, Min: -0.5, Max: 0.5, Stiffness: 20, Damping: 2},
					{Mode: physics3d.AxisFree, Drive: physics3d.DriveVelocity, TargetVel: 1.5, MaxForce: 10},
				}
				want.Angular = [3]physics3d.AxisConfig{
					{Mode: physics3d.AxisLocked},
					{Mode: physics3d.AxisLimited, Min: -1.0, Max: 1.0, Drive: physics3d.DrivePosition, Stiffness: 30, Damping: 3, TargetPos: 0.25, MaxForce: 25},
					{Mode: physics3d.AxisLocked},
				}
				want.BreakForce = 300.0
				want.BreakTorque = 150.0
				want.CollideConnected = true
				assertVec3Near(t, "LocalAnchorA", got.LocalAnchorA, want.LocalAnchorA, 1e-5)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, want.LocalAnchorB, 1e-5)
				if got.Linear != want.Linear || got.Angular != want.Angular ||
					got.BreakForce != want.BreakForce || got.BreakTorque != want.BreakTorque ||
					got.CollideConnected != want.CollideConnected {
					t.Fatalf("sixDof fields mismatch:\ngot  Linear=%+v Angular=%+v\nwant Linear=%+v Angular=%+v", got.Linear, got.Angular, want.Linear, want.Angular)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := `version: 2
name: Joint Test
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: j
        components:
          joint3d:
` + tc.jointYAML
			_, ps := buildPhysicsFromYAML(t, raw, nil)
			if len(ps.Joints3D) != 1 || len(ps.World3D.Joints()) != 1 {
				t.Fatalf("Joints3D len=%d World3D.Joints len=%d, want 1", len(ps.Joints3D), len(ps.World3D.Joints()))
			}
			tc.verify(t, ps)
		})
	}
}

func TestJoint3DEmptyBodyAUsesThisObject(t *testing.T) {
	raw := `version: 2
name: Self BodyA
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        "y": 2
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.5, height: 0.5, depth: 0.5 }
          joint3d:
            version: 1
            kind: ball
            bodyB: bob
      - id: bob
        "y": 0
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: sphere, radius: 0.5 }
`
	_, ps := buildPhysicsFromYAML(t, raw, nil)
	j, ok := ps.Joints3D["anchor"].(*physics3d.BallJoint)
	if !ok {
		t.Fatalf("joint = %T, want *physics3d.BallJoint", ps.Joints3D["anchor"])
	}
	if j.BodyA != ps.Bodies3D["anchor"] || j.BodyB != ps.Bodies3D["bob"] {
		t.Fatalf("joint connected wrong bodies")
	}
	assertVec3Near(t, "LocalAnchorA", j.LocalAnchorA, physics3d.Vec3{}, 1e-5)
	assertVec3Near(t, "LocalAnchorB", j.LocalAnchorB, physics3d.Vec3{Y: 2}, 1e-5)
}

func TestJoint3DHingedDoorReproMatchesGoChecksum(t *testing.T) {
	const doorYAML = `version: 2
name: Hinged door
layers:
  - name: world
    space: world
    objects:
      - id: frame
        "y": 1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.1, height: 2, depth: 0.1 }
      - id: door
        x: 0.5
        "y": 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 10, vz: -2 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: door_hinge
        "y": 1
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
`
	const steps = 120
	const dt = time.Second / 60

	_, ps1 := buildPhysicsFromYAML(t, doorYAML, nil)
	_, ps2 := buildPhysicsFromYAML(t, doorYAML, nil)

	// Build exact Go equivalent.
	goWorld := physics3d.NewWorld()
	frame := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.05, Y: 1, Z: 0.05}}), physics3d.Vec3{Y: 1})
	frame.Tag = "frame"
	frame.Friction = 0.5
	frame.LinearDamping = 0.01
	frame.AngularDamping = 0.05
	storedFrame := goWorld.AddBody(frame)

	door := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 1, Z: 0.025}}), physics3d.Vec3{X: 0.5, Y: 1}, 10)
	door.Tag = "door"
	door.Vel = physics3d.Vec3{Z: -2}
	door.Friction = 0.5
	door.LinearDamping = 0.01
	door.AngularDamping = 0.05
	storedDoor := goWorld.AddBody(door)

	goHinge := physics3d.NewHingeJoint(storedFrame, storedDoor, physics3d.Vec3{}, physics3d.Vec3{X: -0.5}, physics3d.Vec3{Y: 1})
	goHinge.EnableLimits = true
	goHinge.MinAngle = 0
	goHinge.MaxAngle = 1.57
	goWorld.AddJoint(goHinge)

	hinge := ps1.Joints3D["door_hinge"].(*physics3d.HingeJoint)
	for i := range steps {
		ps1.Step(dt)
		ps2.Step(dt)
		goWorld.Step(dt)
		ang := hinge.Angle()
		if !(ang >= -0.05) || !(ang <= 1.62) {
			t.Fatalf("step %d: door hinge angle %v outside [0, 1.57] tolerance", i, ang)
		}
	}

	if ps1.World3D.Checksum() != ps2.World3D.Checksum() {
		t.Fatalf("non-deterministic scene checksum: %x != %x", ps1.World3D.Checksum(), ps2.World3D.Checksum())
	}
	if ps1.World3D.Checksum() != goWorld.Checksum() {
		t.Fatalf("scene checksum %x != Go-built checksum %x", ps1.World3D.Checksum(), goWorld.Checksum())
	}
	if finalAngle := hinge.Angle(); !(finalAngle >= 0.5) || !(finalAngle <= 1.62) {
		t.Fatalf("final door angle = %v, expected door to swing open and stop at 1.57 rad limit", finalAngle)
	}
	// Door must stay attached at hinge Y=1 (not fall freely under gravity).
	assertFloat32Near(t, "door.Pos.Y", ps1.Bodies3D["door"].Pos.Y, 1.0, 0.05)
}

func TestJoint3DSliderSimulationMatchesGo(t *testing.T) {
	const sliderYAML = `version: 2
name: Drawer slider
layers:
  - name: world
    space: world
    objects:
      - id: rail
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.2, height: 0.2, depth: 0.2 }
      - id: drawer
        components:
          body3d: { version: 1, kind: dynamic, mass: 2, gravityScale: 0 }
          collider3d: { version: 1, shape: box, width: 0.5, height: 0.5, depth: 0.5 }
      - id: slide_joint
        components:
          joint3d:
            version: 1
            kind: slider
            bodyA: rail
            bodyB: drawer
            axisX: 1
            limits: true
            min: 0
            max: 1.5
            motorTargetVel: 4
            motorMax: 50
`
	_, ps := buildPhysicsFromYAML(t, sliderYAML, nil)

	goWorld := physics3d.NewWorld()
	rail := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}}), physics3d.Vec3{})
	rail.Tag = "rail"
	rail.Friction, rail.LinearDamping, rail.AngularDamping = 0.5, 0.01, 0.05
	sr := goWorld.AddBody(rail)
	drawer := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{}, 2)
	drawer.Tag = "drawer"
	drawer.SetGravityScale(0)
	drawer.Friction, drawer.LinearDamping, drawer.AngularDamping = 0.5, 0.01, 0.05
	sd := goWorld.AddBody(drawer)
	sj := physics3d.NewSliderJoint(sr, sd, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
	sj.EnableLimits = true
	sj.MinTranslation = 0
	sj.MaxTranslation = 1.5
	sj.MotorTargetVel = 4
	sj.MotorMaxForce = 50
	goWorld.AddJoint(sj)

	const dt = time.Second / 60
	for range 90 {
		ps.Step(dt)
		goWorld.Step(dt)
	}
	if ps.World3D.Checksum() != goWorld.Checksum() {
		t.Fatalf("slider checksum %x != Go checksum %x", ps.World3D.Checksum(), goWorld.Checksum())
	}
	gotSlider := ps.Joints3D["slide_joint"].(*physics3d.SliderJoint)
	assertFloat32Near(t, "slider translation", gotSlider.Translation(), 1.5, 0.05)
	assertFloat32Near(t, "drawer Y", ps.Bodies3D["drawer"].Pos.Y, 0, 0.02)
}

func TestJoint3DDistanceRopePendulumMatchesGo(t *testing.T) {
	const ropeYAML = `version: 2
name: Rope pendulum
layers:
  - name: world
    space: world
    objects:
      - id: hook
        "y": 4
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: sphere, radius: 0.1 }
      - id: bob
        x: 2
        "y": 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: sphere, radius: 0.25 }
      - id: rope
        "y": 4
        components:
          joint3d:
            version: 1
            kind: distance
            bodyA: hook
            bodyB: bob
            minDistance: 0
            maxDistance: 2
`
	// Anchor at (0,4,0) -> LocalAnchorA = (0,0,0), LocalAnchorB = (-2,0,0)... wait:
	// On a pendulum rope we want LocalAnchorB at the bob's center, or at (-2,0,0)?
	// Note: with anchor at (0,4,0), LocalAnchorB is (-2,0,0), so world distance between anchorA and anchorB starts at 0 and swings as a rigid arm!
	// Let's also verify a classic pendulum where bob starts below/aside of anchor and rope stretches to maxDistance=2.
	const classicRopeYAML = `version: 2
name: Rope pendulum
layers:
  - name: world
    space: world
    objects:
      - id: hook
        "y": 4
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: sphere, radius: 0.1 }
      - id: bob
        x: 1.5
        "y": 3.5
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: sphere, radius: 0.25 }
      - id: rope
        "y": 4
        components:
          joint3d:
            version: 1
            kind: distance
            bodyA: hook
            bodyB: bob
            minDistance: 0
            maxDistance: 2
`
	_ = ropeYAML
	_, ps := buildPhysicsFromYAML(t, classicRopeYAML, nil)

	goWorld := physics3d.NewWorld()
	hook := physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{Y: 4})
	hook.Tag = "hook"
	hook.Friction, hook.LinearDamping, hook.AngularDamping = 0.5, 0.01, 0.05
	sh := goWorld.AddBody(hook)
	bob := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 1.5, Y: 3.5}, 2)
	bob.Tag = "bob"
	bob.Friction, bob.LinearDamping, bob.AngularDamping = 0.5, 0.01, 0.05
	sb := goWorld.AddBody(bob)
	dj := physics3d.NewDistanceJoint(sh, sb, physics3d.Vec3{}, physics3d.Vec3{X: -1.5, Y: 0.5}, 0, 2)
	goWorld.AddJoint(dj)

	const dt = time.Second / 60
	for range 120 {
		ps.Step(dt)
		goWorld.Step(dt)
		// Anchors stay within maxDistance=2.
		pA := ps.Bodies3D["hook"].Pos
		pB := ps.Bodies3D["bob"].Pos.Add(ps.Bodies3D["bob"].Rot.RotateVec(physics3d.Vec3{X: -1.5, Y: 0.5}))
		if d := pB.Sub(pA).Len(); !(d <= 2.1) {
			t.Fatalf("rope stretched to %v > 2", d)
		}
	}
	if ps.World3D.Checksum() != goWorld.Checksum() {
		t.Fatalf("distance rope checksum %x != Go checksum %x", ps.World3D.Checksum(), goWorld.Checksum())
	}
}

func TestJoint3DFixedWeldMatchesGo(t *testing.T) {
	const weldYAML = `version: 2
name: Welded debris
layers:
  - name: world
    space: world
    objects:
      - id: wall
        "y": 3
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: bracket
        x: 1
        "y": 3
        components:
          body3d: { version: 1, kind: dynamic, mass: 5 }
          collider3d: { version: 1, shape: box, width: 1, height: 0.5, depth: 0.5 }
      - id: weld
        x: 0.5
        "y": 3
        components:
          joint3d:
            version: 1
            kind: fixed
            bodyA: wall
            bodyB: bracket
`
	_, ps := buildPhysicsFromYAML(t, weldYAML, nil)

	goWorld := physics3d.NewWorld()
	wall := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 3})
	wall.Tag = "wall"
	wall.Friction, wall.LinearDamping, wall.AngularDamping = 0.5, 0.01, 0.05
	sw := goWorld.AddBody(wall)
	bracket := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: 1, Y: 3}, 5)
	bracket.Tag = "bracket"
	bracket.Friction, bracket.LinearDamping, bracket.AngularDamping = 0.5, 0.01, 0.05
	sb := goWorld.AddBody(bracket)
	goWorld.AddJoint(physics3d.NewFixedJoint(sw, sb, physics3d.Vec3{X: 0.5}, physics3d.Vec3{X: -0.5}))

	const dt = time.Second / 60
	for range 90 {
		ps.Step(dt)
		goWorld.Step(dt)
	}
	if ps.World3D.Checksum() != goWorld.Checksum() {
		t.Fatalf("fixed weld checksum %x != Go checksum %x", ps.World3D.Checksum(), goWorld.Checksum())
	}
	assertVec3Near(t, "bracket.Pos", ps.Bodies3D["bracket"].Pos, physics3d.Vec3{X: 1, Y: 3}, 0.05)
}

func TestJoint3DInstancedIDsResolveLikeConnections(t *testing.T) {
	doorPrefabYAML := `version: 2
name: Door prefab
layers:
  - name: world
    space: world
    objects:
      - id: frame
        "y": 1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.1, height: 2, depth: 0.1 }
      - id: door
        x: 0.5
        "y": 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 10, vz: -2 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: hinge
        "y": 1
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
`
	rootYAML := `version: 2
name: Hallway
layers:
  - name: world
    space: world
    objects:
      - id: door_1
        scene: prefabs/door.scene.yaml
`
	prefabDoc, err := sceneformat.Parse([]byte(doorPrefabYAML))
	if err != nil {
		t.Fatalf("parse prefab: %v", err)
	}
	rootDoc, err := sceneformat.Parse([]byte(rootYAML))
	if err != nil {
		t.Fatalf("parse root: %v", err)
	}

	resolver := testSceneResolver{"prefabs/door.scene.yaml": prefabDoc}
	// Resolve without passing ResolveOptions.Components — built-in joint3d bodyA/bodyB must still prefix.
	resolved, err := sceneformat.Resolve(rootDoc, resolver)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	built, err := sceneformat.Build(resolved, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	hj, ok := ps.Joints3D["door_1/hinge"].(*physics3d.HingeJoint)
	if !ok {
		t.Fatalf("Joints3D[door_1/hinge] = %T, want *physics3d.HingeJoint", ps.Joints3D["door_1/hinge"])
	}
	if hj.BodyA != ps.Bodies3D["door_1/frame"] || hj.BodyB != ps.Bodies3D["door_1/door"] {
		t.Fatalf("instanced hinge connected wrong bodies")
	}
}

type testSceneResolver map[string]*sceneformat.SceneDoc

func (r testSceneResolver) Scene(path string) (*sceneformat.SceneDoc, error) {
	doc, ok := r[path]
	if !ok {
		return nil, errors.New("scene not found: " + path)
	}
	return doc, nil
}

func TestJoint3DValidationErrorsCarryObjectAndField(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		wantObject string
		wantField  string
		wantSubstr string
	}{
		{
			name: "missing bodyB on a path joint",
			yaml: `version: 2
name: Missing bodyB
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: path, bodyA: a, pathPoints: [[0, 0, 0], [1, 0, 0]] }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "bodyB is required for a path joint",
		},
		{
			name: "unknown bodyB object",
			yaml: `version: 2
name: Unknown bodyB
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: hinge, bodyA: a, bodyB: ghost }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "ghost",
		},
		{
			name: "bodyB object without 3D body",
			yaml: `version: 2
name: Non-body bodyB
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: prop
        x: 1
      - id: j
        components:
          joint3d: { version: 1, kind: hinge, bodyA: a, bodyB: prop }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "unknown 3D body",
		},
		{
			name: "bodyA equals bodyB explicitly",
			yaml: `version: 2
name: Same body
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: ball, bodyA: a, bodyB: a }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "different objects",
		},
		{
			name: "bodyA equals bodyB implicitly via empty bodyA",
			yaml: `version: 2
name: Implicit self joint
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
          joint3d: { version: 1, kind: ball, bodyB: a }
`,
			wantObject: "a",
			wantField:  "bodyB",
			wantSubstr: "different objects",
		},
		{
			name: "neither body dynamic (static + kinematic)",
			yaml: `version: 2
name: Neither dynamic
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: kinematic }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: fixed, bodyA: a, bodyB: b }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "must be dynamic",
		},
		{
			name: "min greater than max",
			yaml: `version: 2
name: Bad limits
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: hinge, bodyA: a, bodyB: b, limits: true, min: 2, max: 1 }
`,
			wantObject: "j",
			wantField:  "min",
			wantSubstr: "must not exceed max",
		},
		{
			name: "minDistance greater than maxDistance",
			yaml: `version: 2
name: Bad distance
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: distance, bodyA: a, bodyB: b, minDistance: 3, maxDistance: 1 }
`,
			wantObject: "j",
			wantField:  "minDistance",
			wantSubstr: "must not exceed maxDistance",
		},
		{
			name: "swingTwist min greater than max",
			yaml: `version: 2
name: Bad swing
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: swingTwist, bodyA: a, bodyB: b, swingMin1: 1, swingMax1: -1 }
`,
			wantObject: "j",
			wantField:  "swingMin1",
			wantSubstr: "must not exceed swingMax1",
		},
		{
			name: "sixDof axis min greater than max",
			yaml: `version: 2
name: Bad 6dof axis
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d:
            version: 1
            kind: sixDof
            bodyA: a
            bodyB: b
            linear:
              - { mode: locked }
              - { mode: limited, min: 2, max: 1 }
              - { mode: free }
`,
			wantObject: "j",
			wantField:  "linear",
			wantSubstr: "must not exceed max",
		},
		{
			name: "zero-length axis",
			yaml: `version: 2
name: Zero axis
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: hinge, bodyA: a, bodyB: b, axisX: 0, axisY: 0, axisZ: 0 }
`,
			wantObject: "j",
			wantField:  "axisX",
			wantSubstr: "non-zero length",
		},
		{
			name: "NaN value",
			yaml: `version: 2
name: NaN anchor
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: ball, bodyA: a, bodyB: b, anchorX: .nan }
`,
			wantObject: "j",
			wantField:  "anchorX",
			wantSubstr: "finite",
		},
		{
			name: "Inf value",
			yaml: `version: 2
name: Inf breakForce
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: fixed, bodyA: a, bodyB: b, breakForce: .inf }
`,
			wantObject: "j",
			wantField:  "breakForce",
			wantSubstr: "finite",
		},
		{
			name: "bodyA is trigger3d",
			yaml: `version: 2
name: Trigger bodyA
layers:
  - name: world
    space: world
    objects:
      - id: zone
        components:
          trigger3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: fixed, bodyA: zone, bodyB: b }
`,
			wantObject: "j",
			wantField:  "bodyA",
			wantSubstr: "trigger",
		},
		{
			name: "bodyB is body3d trigger",
			yaml: `version: 2
name: Trigger bodyB
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: zone
        x: 1
        components:
          body3d: { version: 1, kind: trigger }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: fixed, bodyA: a, bodyB: zone }
`,
			wantObject: "j",
			wantField:  "bodyB",
			wantSubstr: "trigger",
		},
		{
			name: "swingTwist too short plane axis",
			yaml: `version: 2
name: Short plane
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: swingTwist, bodyA: a, bodyB: b, planeX: 1e-9 }
`,
			wantObject: "j",
			wantField:  "planeX",
			wantSubstr: "longer than 1e-6",
		},
		{
			name: "swingTwist plane axis parallel to twist axis",
			yaml: `version: 2
name: Parallel plane
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: swingTwist, bodyA: a, bodyB: b, axisZ: 2, planeZ: -1 }
`,
			wantObject: "j",
			wantField:  "planeX",
			wantSubstr: "parallel to the twist axis",
		},
		{
			name: "plane axis on sixDof",
			yaml: `version: 2
name: Plane on sixDof
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, kind: sixDof, bodyA: a, bodyB: b, planeX: 1 }
`,
			wantObject: "j",
			wantField:  "planeX",
			wantSubstr: "only to swingTwist",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			if err == nil {
				t.Fatal("expected validation error, got nil")
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %T (%v), want *sceneformat.ComponentError", err, err)
			}
			if ce.Object != tc.wantObject || ce.Component != sceneformat.Joint3DComponentName || ce.Field != tc.wantField {
				t.Fatalf("ComponentError = {Object:%q Component:%q Field:%q Msg:%q}, want {Object:%q Component:%q Field:%q}",
					ce.Object, ce.Component, ce.Field, ce.Msg, tc.wantObject, sceneformat.Joint3DComponentName, tc.wantField)
			}
			if !strings.Contains(ce.Msg, tc.wantSubstr) {
				t.Fatalf("ComponentError.Msg = %q, want substring %q", ce.Msg, tc.wantSubstr)
			}
		})
	}
}

func TestJoint3DRoundTripAndRefusesUnknownFields(t *testing.T) {
	const canonicalJointYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Joint Round Trip
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        components:
          body3d:
            kind: static
            version: 1
          collider3d:
            shape: box
            version: 1
      - id: weight
        x: 1
        components:
          body3d:
            kind: dynamic
            mass: 2
            version: 1
          collider3d:
            shape: box
            version: 1
      - id: joint_6dof
        components:
          joint3d:
            angular:
              - mode: locked
              - mode: limited
                min: -1
                max: 1
                stiffness: 15
                damping: 2
              - mode: free
            bodyA: anchor
            bodyB: weight
            breakForce: 100
            kind: sixDof
            linear:
              - mode: locked
              - mode: locked
              - mode: locked
            version: 1
`
	reg := sceneformat.PhysicsComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(canonicalJointYAML), sceneformat.ParseOptions{
		File:       "scenes/joint.scene.yaml",
		Components: reg,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(canonicalJointYAML)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, canonicalJointYAML)
	}

	// Unknown top-level field on joint3d must be refused.
	badTop := strings.Replace(canonicalJointYAML, "breakForce: 100", "breakForce: 100\n            bogusField: 42", 1)
	if _, err := sceneformat.ParseWith([]byte(badTop), sceneformat.ParseOptions{File: "bad.scene.yaml", Components: reg}); err == nil {
		t.Fatal("expected unknown field on joint3d to be refused")
	}

	// Unknown field inside sixDof linear axis entry must be refused.
	badAxis := strings.Replace(canonicalJointYAML, "- mode: locked\n              - mode: locked", "- mode: locked\n                extraAxisKey: 1\n              - mode: locked", 1)
	if _, err := sceneformat.ParseWith([]byte(badAxis), sceneformat.ParseOptions{File: "bad_axis.scene.yaml", Components: reg}); err == nil {
		t.Fatal("expected unknown field inside sixDof axis entry to be refused")
	}
}

func TestJoint3DRuntimeRemoveAndReAddRebuildsJoint(t *testing.T) {
	const raw = `version: 2
name: Runtime joint lifecycle
dataLayers:
  - name: door_layer
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: frame
        "y": 1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.1, height: 2, depth: 0.1 }
      - id: door
        x: 0.5
        "y": 1
        dataLayers: [door_layer]
        components:
          body3d: { version: 1, kind: dynamic, mass: 10 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: door_hinge
        "y": 1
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
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	if ps.Joints3D["door_hinge"] == nil || len(ps.World3D.Joints()) != 1 {
		t.Fatalf("expected active joint initially")
	}

	// Deactivate door's data layer -> removes door body and removes door_hinge joint from World3D and Joints3D.
	if err := built.SetDataLayer("door_layer", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	if ps.Bodies3D["door"] != nil {
		t.Fatalf("door body still present after deactivation")
	}
	if ps.Joints3D["door_hinge"] != nil || len(ps.World3D.Joints()) != 0 {
		t.Fatalf("joint still present after body removal: Joints3D=%d World3D.Joints=%d", len(ps.Joints3D), len(ps.World3D.Joints()))
	}

	// Reactivate door's data layer -> rebuilds door body and automatically rebuilds door_hinge joint.
	if err := built.SetDataLayer("door_layer", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if ps.Bodies3D["door"] == nil {
		t.Fatalf("door body missing after reactivation")
	}
	if ps.Joints3D["door_hinge"] == nil || len(ps.World3D.Joints()) != 1 {
		t.Fatalf("joint not rebuilt after body reactivation: Joints3D=%d World3D.Joints=%d", len(ps.Joints3D), len(ps.World3D.Joints()))
	}

	// Step simulation: rebuilt hinge must hold the door up against gravity.
	for range 30 {
		ps.Step(time.Second / 60)
	}
	assertFloat32Near(t, "rebuilt door Y", ps.Bodies3D["door"].Pos.Y, 1.0, 0.05)
}

func TestJoint3DRuntimeFreeAndReInstantiateSubtree(t *testing.T) {
	prefabYAML := `version: 2
name: Door prefab
layers:
  - name: world
    space: world
    objects:
      - id: frame
        "y": 1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.1, height: 2, depth: 0.1 }
      - id: door
        x: 0.5
        "y": 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 10 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: hinge
        "y": 1
        components:
          joint3d: { version: 1, kind: hinge, bodyA: frame, bodyB: door, axisY: 1 }
`
	rootYAML := `version: 2
name: Empty room
layers:
  - name: world
    space: world
    objects: []
`
	prefabDoc, err := sceneformat.Parse([]byte(prefabYAML))
	if err != nil {
		t.Fatalf("parse prefab: %v", err)
	}
	built, ps := buildPhysicsFromYAML(t, rootYAML, nil)

	inst, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "door_1"})
	if err != nil {
		t.Fatalf("Instantiate 1: %v", err)
	}
	if ps.Joints3D["door_1/hinge"] == nil || len(ps.World3D.Joints()) != 1 {
		t.Fatalf("joint missing after Instantiate")
	}

	if !built.Free(inst.Root.ID) {
		t.Fatalf("Free returned false")
	}
	if len(ps.Joints3D) != 0 || len(ps.World3D.Joints()) != 0 {
		t.Fatalf("joint leaked after Free: Joints3D=%d World3D.Joints=%d", len(ps.Joints3D), len(ps.World3D.Joints()))
	}

	if _, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "door_1"}); err != nil {
		t.Fatalf("Instantiate 2: %v", err)
	}
	if ps.Joints3D["door_1/hinge"] == nil || len(ps.World3D.Joints()) != 1 {
		t.Fatalf("joint missing after re-Instantiate")
	}
}

func TestJoint3DBreakRemovesFromJoints3DAndEmitsBreakSignal(t *testing.T) {
	const raw = `version: 2
name: Breakable weld
layers:
  - name: world
    space: world
    objects:
      - id: ceiling
        "y": 5
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 0.2, depth: 1 }
      - id: anvil
        "y": 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 50 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: weak_weld
        "y": 4.5
        components:
          joint3d:
            version: 1
            kind: fixed
            bodyA: ceiling
            bodyB: anvil
            breakForce: 10
      - id: alarm
        components:
          watcher: {}
connections:
  - from: weak_weld
    event: break
    to: alarm
    handler: on_break
`
	var breakCalls int
	var gotEvent physics3d.JointBreakEvent
	reg := sceneformat.PhysicsComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "watcher",
		Handlers: []sceneformat.Handler{{
			Name: "on_break",
			Func: func(c sceneformat.Call) {
				breakCalls++
				gotEvent, _ = c.Payload.(physics3d.JointBreakEvent)
			},
		}},
	})
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{
		File:       "scenes/breakable.scene.yaml",
		Components: reg,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	ps.Signals = sigs

	if ps.Joints3D["weak_weld"] == nil {
		t.Fatalf("expected weak_weld in Joints3D before stepping")
	}

	for range 30 {
		ps.Step(time.Second / 60)
		if breakCalls > 0 {
			break
		}
	}
	if breakCalls != 1 {
		t.Fatalf("break signal count = %d, want 1", breakCalls)
	}
	if gotEvent.Joint == nil || !(gotEvent.Force.Len() > 10) {
		t.Fatalf("unexpected break event payload: %+v", gotEvent)
	}
	if _, exists := ps.Joints3D["weak_weld"]; exists {
		t.Fatalf("broken joint weak_weld still present in Joints3D")
	}
	if len(ps.World3D.Joints()) != 0 {
		t.Fatalf("broken joint still present in World3D.Joints()")
	}
}

func TestJoint3DBreakWithMissingObjectSkipsSignal(t *testing.T) {
	const raw = `version: 2
name: Breakable weld
layers:
  - name: world
    space: world
    objects:
      - id: ceiling
        "y": 5
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 0.2, depth: 1 }
      - id: anvil
        "y": 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 50 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: weak_weld
        "y": 4.5
        components:
          joint3d:
            version: 1
            kind: fixed
            bodyA: ceiling
            bodyB: anvil
            breakForce: 10
      - id: watcher
        components:
          watcher: {}
connections:
  - from: weak_weld
    event: break
    to: watcher
    handler: on_break
`
	reg := sceneformat.PhysicsComponentRegistry()
	var breakCalls int
	reg.MustRegister(sceneformat.ComponentType{
		Name: "watcher",
		Handlers: []sceneformat.Handler{{
			Name: "on_break",
			Func: func(sceneformat.Call) { breakCalls++ },
		}},
	})
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{
		File:       "scenes/breakable-missing-object.scene.yaml",
		Components: reg,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	ps.Signals = sigs
	if ps.Joints3D["weak_weld"] == nil {
		t.Fatalf("expected weak_weld in Joints3D before stepping")
	}

	// A pending break event can be delivered after the scene index no longer has
	// the joint object, so the event path must treat the missing object as gone.
	delete(built.Objects, "weak_weld")
	for range 30 {
		ps.Step(time.Second / 60)
		if len(ps.World3D.JointBreakEvents()) > 0 {
			break
		}
	}
	if _, exists := ps.Joints3D["weak_weld"]; exists {
		t.Fatalf("broken joint weak_weld still present in Joints3D")
	}
	if len(ps.World3D.Joints()) != 0 {
		t.Fatalf("broken joint still present in World3D.Joints(): %d", len(ps.World3D.Joints()))
	}
	if breakCalls != 0 {
		t.Fatalf("break signal count = %d, want 0 for missing joint object", breakCalls)
	}
}

func TestJoint3DRotatedBallConeDefaultAxis(t *testing.T) {
	// Joint object rotated +90 deg around Z: its default +Y axis maps to world -X.
	// With bodyA/bodyB unrotated, LocalAxisA and LocalAxisB must both be (-1, 0, 0)
	// rather than staying at (0, 1, 0).
	const raw = `version: 2
name: Rotated ball cone
layers:
  - name: world
    space: world
    objects:
      - id: a
        "y": 2
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        "y": 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box }
      - id: j
        "y": 1.5
        rotZ: 1.57079632679
        components:
          joint3d:
            version: 1
            kind: ball
            bodyA: a
            bodyB: b
            limits: true
            max: 0.5
`
	_, ps := buildPhysicsFromYAML(t, raw, nil)
	bj := ps.Joints3D["j"].(*physics3d.BallJoint)
	if !(math.Abs(float64(bj.ConeLimit-0.5)) <= 1e-5) {
		t.Fatalf("ConeLimit = %v, want 0.5", bj.ConeLimit)
	}
	assertVec3Near(t, "LocalAxisA", bj.LocalAxisA, physics3d.Vec3{X: -1, Y: 0, Z: 0}, 1e-4)
	assertVec3Near(t, "LocalAxisB", bj.LocalAxisB, physics3d.Vec3{X: -1, Y: 0, Z: 0}, 1e-4)
}

func TestJoint3DRotatedAnchorAndAxisTransform(t *testing.T) {
	// Joint object at (1, 2, 0) rotated +90 deg around Y (local +X -> world -Z, local +Z -> world +X).
	// anchorX: 1 in joint local space -> world (1, 2, -1).
	// axisX: 1 in joint local space -> world (0, 0, -1).
	// bodyA at (0, 2, 0) identity rot -> LocalAnchorA = (1, 0, -1), LocalAxisA = (0, 0, -1).
	// bodyB at (1, 2, -2) identity rot -> LocalAnchorB = (0, 0, 1), LocalAxisB = (0, 0, -1).
	const raw = `version: 2
name: Rotated joint
layers:
  - name: world
    space: world
    objects:
      - id: a
        "y": 2
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        "y": 2
        posZ: -2
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box }
      - id: j
        x: 1
        "y": 2
        rotY: 1.57079632679
        components:
          joint3d:
            version: 1
            kind: hinge
            bodyA: a
            bodyB: b
            anchorX: 1
            axisX: 1
`
	_, ps := buildPhysicsFromYAML(t, raw, nil)
	hj := ps.Joints3D["j"].(*physics3d.HingeJoint)
	assertVec3Near(t, "LocalAnchorA", hj.LocalAnchorA, physics3d.Vec3{X: 1, Y: 0, Z: -1}, 1e-4)
	assertVec3Near(t, "LocalAnchorB", hj.LocalAnchorB, physics3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-4)
	assertVec3Near(t, "LocalAxisA", hj.LocalAxisA, physics3d.Vec3{X: 0, Y: 0, Z: -1}, 1e-4)
	assertVec3Near(t, "LocalAxisB", hj.LocalAxisB, physics3d.Vec3{X: 0, Y: 0, Z: -1}, 1e-4)
}

func TestJoint3DSwingTwistAndSixDOFSimulationMatchGo(t *testing.T) {
	const raw = `version: 2
name: SwingTwist and SixDOF
layers:
  - name: world
    space: world
    objects:
      - id: st_base
        "y": 3
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.2, height: 0.2, depth: 0.2 }
      - id: st_arm
        x: 1
        "y": 3
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box, width: 1, height: 0.2, depth: 0.2 }
      - id: st_joint
        x: 0.5
        "y": 3
        components:
          joint3d:
            version: 1
            kind: swingTwist
            bodyA: st_base
            bodyB: st_arm
            axisX: 1
            swingMin1: -0.3
            swingMax1: 0.3
            swingMin2: -0.3
            swingMax2: 0.3
            minTwist: -0.2
            maxTwist: 0.2
      - id: dof_base
        x: 5
        "y": 3
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.2, height: 0.2, depth: 0.2 }
      - id: dof_mass
        x: 5
        "y": 3
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box, width: 0.4, height: 0.4, depth: 0.4 }
      - id: dof_joint
        x: 5
        "y": 3
        components:
          joint3d:
            version: 1
            kind: sixDof
            bodyA: dof_base
            bodyB: dof_mass
            linear:
              - { mode: locked }
              - { mode: limited, min: -1, max: 0, stiffness: 80, damping: 8 }
              - { mode: locked }
            angular:
              - { mode: locked }
              - { mode: locked }
              - { mode: locked }
`
	_, ps := buildPhysicsFromYAML(t, raw, nil)

	goWorld := physics3d.NewWorld()
	mkBox := func(hx, hy, hz float32) physics3d.Shape {
		return physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: hx, Y: hy, Z: hz}})
	}
	stBase := physics3d.NewStaticBody(mkBox(0.1, 0.1, 0.1), physics3d.Vec3{Y: 3})
	stBase.Tag = "st_base"
	stBase.Friction, stBase.LinearDamping, stBase.AngularDamping = 0.5, 0.01, 0.05
	b1 := goWorld.AddBody(stBase)
	stArm := physics3d.NewDynamicBody(mkBox(0.5, 0.1, 0.1), physics3d.Vec3{X: 1, Y: 3}, 2)
	stArm.Tag = "st_arm"
	stArm.Friction, stArm.LinearDamping, stArm.AngularDamping = 0.5, 0.01, 0.05
	b2 := goWorld.AddBody(stArm)
	dofBase := physics3d.NewStaticBody(mkBox(0.1, 0.1, 0.1), physics3d.Vec3{X: 5, Y: 3})
	dofBase.Tag = "dof_base"
	dofBase.Friction, dofBase.LinearDamping, dofBase.AngularDamping = 0.5, 0.01, 0.05
	b3 := goWorld.AddBody(dofBase)
	dofMass := physics3d.NewDynamicBody(mkBox(0.2, 0.2, 0.2), physics3d.Vec3{X: 5, Y: 3}, 2)
	dofMass.Tag = "dof_mass"
	dofMass.Friction, dofMass.LinearDamping, dofMass.AngularDamping = 0.5, 0.01, 0.05
	b4 := goWorld.AddBody(dofMass)

	st := physics3d.NewSwingTwistJoint(b1, b2, physics3d.Vec3{X: 0.5}, physics3d.Vec3{X: -0.5}, physics3d.Vec3{X: 1})
	st.EnableSwingLimits = true
	st.SwingMin1, st.SwingMax1 = -0.3, 0.3
	st.SwingMin2, st.SwingMax2 = -0.3, 0.3
	st.EnableTwistLimits = true
	st.MinTwist, st.MaxTwist = -0.2, 0.2
	goWorld.AddJoint(st)

	dof := physics3d.NewSixDOFJoint(b3, b4, physics3d.Vec3{}, physics3d.Vec3{})
	dof.Linear = [3]physics3d.AxisConfig{
		{Mode: physics3d.AxisLocked},
		{Mode: physics3d.AxisLimited, Min: -1, Max: 0, Stiffness: 80, Damping: 8},
		{Mode: physics3d.AxisLocked},
	}
	dof.Angular = [3]physics3d.AxisConfig{
		{Mode: physics3d.AxisLocked},
		{Mode: physics3d.AxisLocked},
		{Mode: physics3d.AxisLocked},
	}
	goWorld.AddJoint(dof)

	const dt = time.Second / 60
	for range 90 {
		ps.Step(dt)
		goWorld.Step(dt)
	}
	if ps.World3D.Checksum() != goWorld.Checksum() {
		t.Fatalf("swingTwist+sixDof checksum %x != Go checksum %x", ps.World3D.Checksum(), goWorld.Checksum())
	}
}

func TestJoint3DDataLayerActivationWhenJointPrecedesBody(t *testing.T) {
	const raw = `version: 2
name: Joint before body in data layer
dataLayers:
  - name: mech
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: base
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: joint_first
        dataLayers: [mech]
        components:
          joint3d: { version: 1, kind: fixed, bodyA: base, bodyB: arm }
      - id: arm
        x: 1
        dataLayers: [mech]
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box }
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	if ps.Joints3D["joint_first"] == nil {
		t.Fatal("expected joint_first initially active")
	}
	if err := built.SetDataLayer("mech", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("deactivate mech: %v", err)
	}
	if len(ps.Joints3D) != 0 || len(ps.World3D.Joints()) != 0 {
		t.Fatalf("joint remained after deactivating mech layer")
	}
	if err := built.SetDataLayer("mech", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("reactivate mech: %v", err)
	}
	if ps.Joints3D["joint_first"] == nil || len(ps.World3D.Joints()) != 1 {
		t.Fatalf("joint_first not rebuilt when reactivated ahead of body in YAML")
	}
}

func TestJoint3DMechanicalPathDrivesAndSoftLimits(t *testing.T) {
	tests := []struct {
		name      string
		jointYAML string
		verify    func(t *testing.T, ps *sceneformat.PhysicsScene)
	}{
		{
			name: "gear",
			jointYAML: `
                version: 1
                kind: gear
                bodyA: a
                bodyB: b
                axisX: 0
                axisY: 0
                axisZ: 1
                axisB: [0, 1, 0]
                ratio: -1.5
                breakTorque: 45.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.GearJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.GearJoint", ps.Joints3D["j"])
				}
				assertVec3Near(t, "LocalAxisA", got.LocalAxisA, physics3d.Vec3{Z: 1}, 1e-5)
				assertVec3Near(t, "LocalAxisB", got.LocalAxisB, physics3d.Vec3{Y: 1}, 1e-5)
				if got.Ratio != -1.5 || got.BreakTorque != 45.0 || !got.CollideConnected {
					t.Fatalf("gear fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "rackAndPinion",
			jointYAML: `
                version: 1
                kind: rackAndPinion
                bodyA: a
                bodyB: b
                axisX: 0
                axisY: 0
                axisZ: 1
                axisB: [1, 0, 0]
                ratio: 0.5
                breakForce: 120.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.RackAndPinionJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.RackAndPinionJoint", ps.Joints3D["j"])
				}
				assertVec3Near(t, "LocalAxisA", got.LocalAxisA, physics3d.Vec3{Z: 1}, 1e-5)
				assertVec3Near(t, "LocalAxisB", got.LocalAxisB, physics3d.Vec3{X: 1}, 1e-5)
				if got.Ratio != 0.5 || got.BreakForce != 120.0 {
					t.Fatalf("rackAndPinion fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "pulley",
			jointYAML: `
                version: 1
                kind: pulley
                bodyA: a
                bodyB: b
                pulleyAnchorA: [0, 5, 0]
                pulleyAnchorB: [2, 5, 0]
                ratio: 2.0
                minLength: 3.0
                maxLength: 15.0
                limitRestitution: 0.6
                limitStiffness: 40.0
                limitDamping: 5.0
                breakForce: 300.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.PulleyJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.PulleyJoint", ps.Joints3D["j"])
				}
				assertVec3Near(t, "WorldAnchorA", got.WorldAnchorA, physics3d.Vec3{X: 0, Y: 5, Z: 0}, 1e-5)
				assertVec3Near(t, "WorldAnchorB", got.WorldAnchorB, physics3d.Vec3{X: 2, Y: 5, Z: 0}, 1e-5)
				if got.Ratio != 2.0 || got.MinLength != 3.0 || got.MaxLength != 15.0 ||
					got.LimitRestitution != 0.6 || got.LimitStiffness != 40.0 || got.LimitDamping != 5.0 || got.BreakForce != 300.0 {
					t.Fatalf("pulley fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "path",
			jointYAML: `
                version: 1
                kind: path
                bodyA: a
                bodyB: b
                pathPoints: [[0, 0, 0], [3, 0, 0], [3, 0, 3]]
                pathClosed: true
                pathRotation: full
                localForward: [1, 0, 0]
                localUp: [0, 1, 0]
                limits: true
                min: 0.5
                max: 5.5
                limitRestitution: 0.4
                limitStiffness: 25.0
                limitDamping: 3.0
                motorTargetVel: 2.0
                motorMax: 15.0
                driveTarget: 3.0
                driveStiffness: 30.0
                driveDamping: 4.0
                driveMax: 20.0
                breakForce: 150.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.PathJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.PathJoint", ps.Joints3D["j"])
				}
				if len(got.Points) != 3 || !got.Closed || got.RotationMode != physics3d.PathRotationFull {
					t.Fatalf("path geometry/mode mismatch: %+v", got)
				}
				assertVec3Near(t, "LocalForwardB", got.LocalForwardB, physics3d.Vec3{X: 1}, 1e-5)
				assertVec3Near(t, "LocalUpB", got.LocalUpB, physics3d.Vec3{Y: 1}, 1e-5)
				if !got.EnableLimits || got.MinDistance != 0.5 || got.MaxDistance != 5.5 ||
					got.LimitRestitution != 0.4 || got.LimitStiffness != 25.0 || got.LimitDamping != 3.0 ||
					got.MotorTargetVel != 2.0 || got.MotorMaxForce != 15.0 ||
					got.DriveTargetPos != 3.0 || got.DriveStiffness != 30.0 || got.DriveDamping != 4.0 || got.DriveMaxForce != 20.0 {
					t.Fatalf("path drive/limit fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "swingTwist_drives_and_soft_limits",
			jointYAML: `
                version: 1
                kind: swingTwist
                bodyA: a
                bodyB: b
                limits: true
                swingMin1: -0.4
                swingMax1: 0.7
                swingMin2: -0.3
                swingMax2: 0.6
                minTwist: -0.5
                maxTwist: 0.5
                limitRestitution: 0.5
                limitStiffness: 35.0
                limitDamping: 4.0
                motorTargetVelVec: [1.0, 2.0, -0.5]
                motorMax: 10.0
                driveTargetRot: [0.3, 0.2, 0.1]
                driveStiffness: 40.0
                driveDamping: 6.0
                driveMax: 18.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.SwingTwistJoint", ps.Joints3D["j"])
				}
				assertVec3Near(t, "MotorTargetVel", got.MotorTargetVel, physics3d.Vec3{X: 1.0, Y: 2.0, Z: -0.5}, 1e-5)
				if got.MotorMaxTorque != 10.0 || got.DriveStiffness != 40.0 || got.DriveDamping != 6.0 || got.DriveMaxTorque != 18.0 ||
					got.LimitRestitution != 0.5 || got.LimitStiffness != 35.0 || got.LimitDamping != 4.0 || got.DriveTargetRot.IsIdentity() {
					t.Fatalf("swingTwist drive/limit fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "sixDof_soft_and_bouncy_axis_limits",
			jointYAML: `
                version: 1
                kind: sixDof
                bodyA: a
                bodyB: b
                linear:
                  - { mode: limited, min: -1, max: 1, limitStiffness: 30, limitDamping: 4 }
                  - { mode: locked }
                  - { mode: free }
                angular:
                  - { mode: locked }
                  - { mode: limited, min: -0.5, max: 0.5, limitRestitution: 0.75 }
                  - { mode: locked }
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints3D["j"].(*physics3d.SixDOFJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics3d.SixDOFJoint", ps.Joints3D["j"])
				}
				if got.Linear[0].LimitStiffness != 30 || got.Linear[0].LimitDamping != 4 || got.Angular[1].LimitRestitution != 0.75 {
					t.Fatalf("sixDof soft/bouncy limit fields mismatch: lin0=%+v ang1=%+v", got.Linear[0], got.Angular[1])
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := `version: 2
name: Joint3D Test
layers:
  - name: world
    space: world
    objects:
      - id: a
        x: 0
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d:` + tc.jointYAML
			_, ps := buildPhysicsFromYAML(t, raw, nil)
			tc.verify(t, ps)
		})
	}
}

func TestJoint3DNewKindsYAMLRoundTrip(t *testing.T) {
	const raw = `version: 2
name: Mechanical Joints RoundTrip
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j_path
        components:
          joint3d:
            version: 1
            kind: path
            bodyA: a
            bodyB: b
            pathPoints: [[0, 0, 0], [2, 0, 0], [2, 1, 0]]
            pathClosed: false
            pathRotation: tangent
            limits: true
            min: 0.25
            max: 2.5
            limitRestitution: 0.5
            limitStiffness: 20
            limitDamping: 3
      - id: j_six
        components:
          joint3d:
            version: 1
            kind: sixDof
            bodyA: a
            bodyB: b
            linear:
              - { mode: limited, min: -1, max: 1, limitRestitution: 0.4, limitStiffness: 15, limitDamping: 2 }
              - { mode: locked }
              - { mode: free }
`
	opts := sceneformat.ParseOptions{File: "scenes/mech.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()}
	doc1, err := sceneformat.ParseWith([]byte(raw), opts)
	if err != nil {
		t.Fatalf("ParseWith 1: %v", err)
	}
	enc1, err := sceneformat.Encode(doc1)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, opts)
	if err != nil {
		t.Fatalf("ParseWith 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("YAML round-trip not idempotent:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}
}

func TestJoint3DNewKindsAndIncompatibleFieldsValidation(t *testing.T) {
	base := func(jointLine string) string {
		return `version: 2
name: Validation
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: ` + jointLine + "\n"
	}

	cases := []struct {
		name       string
		jointLine  string
		wantField  string
		wantSubstr string
	}{
		{"gear zero ratio", `{ version: 1, kind: gear, bodyA: a, bodyB: b, ratio: 0 }`, "ratio", "non-zero"},
		{"gear tiny axisB", `{ version: 1, kind: gear, bodyA: a, bodyB: b, axisB: [0.0000001, 0, 0] }`, "axisB", "non-zero"},
		{"rack zero ratio", `{ version: 1, kind: rackAndPinion, bodyA: a, bodyB: b, ratio: 0 }`, "ratio", "non-zero"},
		{"pulley negative ratio", `{ version: 1, kind: pulley, bodyA: a, bodyB: b, ratio: -1, pulleyAnchorA: [0, 4, 0], pulleyAnchorB: [2, 4, 0] }`, "ratio", "positive"},
		{"pulley min > max", `{ version: 1, kind: pulley, bodyA: a, bodyB: b, minLength: 8, maxLength: 5 }`, "minLength", "must not exceed maxLength"},
		{"path missing points", `{ version: 1, kind: path, bodyA: a, bodyB: b }`, "pathPoints", "at least 2"},
		{"path zero length", `{ version: 1, kind: path, bodyA: a, bodyB: b, pathPoints: [[1, 1, 1], [1, 1, 1]] }`, "pathPoints", "positive total length"},
		{"path parallel forward up", `{ version: 1, kind: path, bodyA: a, bodyB: b, pathPoints: [[0, 0, 0], [2, 0, 0]], pathRotation: full, localForward: [0, 1, 0], localUp: [0, 1, 0] }`, "localUp", "parallel"},
		{"incompatible ratio on hinge", `{ version: 1, kind: hinge, bodyA: a, bodyB: b, ratio: 2 }`, "ratio", "not valid"},
		{"incompatible pathPoints on slider", `{ version: 1, kind: slider, bodyA: a, bodyB: b, pathPoints: [[0, 0, 0], [1, 0, 0]] }`, "pathPoints", "not valid"},
		{"incompatible pulleyAnchorA on gear", `{ version: 1, kind: gear, bodyA: a, bodyB: b, pulleyAnchorA: [0, 5, 0] }`, "pulleyAnchorA", "not valid"},
		{"incompatible driveTargetRot on ball", `{ version: 1, kind: ball, bodyA: a, bodyB: b, driveTargetRot: [0.1, 0, 0] }`, "driveTargetRot", "not valid"},
		{"incompatible limitStiffness on fixed", `{ version: 1, kind: fixed, bodyA: a, bodyB: b, limitStiffness: 10 }`, "limitStiffness", "not valid"},
		{"incompatible limitRestitution on sixDof", `{ version: 1, kind: sixDof, bodyA: a, bodyB: b, limitRestitution: 0.5 }`, "limitRestitution", "not valid"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.ParseWith([]byte(base(tc.jointLine)), sceneformat.ParseOptions{
				File:       "scenes/bad_joint.scene.yaml",
				Components: sceneformat.PhysicsComponentRegistry(),
			})
			if err == nil {
				built, buildErr := sceneformat.Build(doc, nil)
				if buildErr != nil {
					t.Fatalf("Build: %v", buildErr)
				}
				_, err = sceneformat.BuildPhysics(built, nil, nil)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v (%T), want *ComponentError", err, err)
			}
			if ce.Field != tc.wantField || !strings.Contains(ce.Msg, tc.wantSubstr) {
				t.Fatalf("ComponentError = %+v, want field=%q msg containing %q", ce, tc.wantField, tc.wantSubstr)
			}
		})
	}
}

// TestJoint3DDefaultAndLegacyFieldsBuild covers joints whose maps hold fields their kind does not read: the editor's Add Component writes every field's default, and scenes written before the gear, rackAndPinion, pulley, and path kinds may carry older fields on kinds that ignore them.
func TestJoint3DDefaultAndLegacyFieldsBuild(t *testing.T) {
	const scene = `version: 2
name: Defaults
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: { version: 1, bodyA: a, bodyB: b, axisY: 1 }
`
	build := func(t *testing.T, joint map[string]any) (*sceneformat.PhysicsScene, error) {
		t.Helper()
		doc, err := sceneformat.ParseWith([]byte(scene), sceneformat.ParseOptions{
			File:       "scenes/default_joint.scene.yaml",
			Components: sceneformat.PhysicsComponentRegistry(),
		})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		if joint != nil {
			doc.Layers[0].Objects[2].Components[sceneformat.Joint3DComponentName] = joint
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err == nil && ps.Joints3D["j"] == nil {
			t.Fatalf("BuildPhysics built no joint for j")
		}
		return ps, err
	}

	// Every kind added from the editor: all fields at their defaults, plus what the user must set for the kind.
	for _, kind := range []string{"hinge", "ball", "slider", "fixed", "distance", "swingTwist", "sixDof", "gear", "rackAndPinion", "pulley", "path"} {
		t.Run("editor/"+kind, func(t *testing.T) {
			joint := map[string]any{}
			for _, f := range sceneformat.Joint3DComponent().Fields {
				joint[f.Name] = f.Default
			}
			joint["kind"] = kind
			joint["bodyA"] = "a"
			joint["bodyB"] = "b"
			joint["axisY"] = 1.0
			switch kind {
			case "pulley":
				joint["pulleyAnchorA"] = [3]float64{0, 4, 0}
				joint["pulleyAnchorB"] = [3]float64{2, 4, 0}
			case "path":
				joint["pathPoints"] = [][3]float64{{2, 0, 0}, {2, 0, 3}}
			}
			ps, err := build(t, joint)
			if err != nil {
				t.Fatalf("BuildPhysics: %v", err)
			}
			if kind == "pulley" {
				// The default anchorB [0, 0, 0] hangs rope B from bodyB's origin, as an omitted anchorB does, not from this object's origin.
				got := ps.Joints3D["j"].(*physics3d.PulleyJoint)
				assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, physics3d.Vec3{}, 1e-5)
				if want := 4 + got.Ratio*4; !(math.Abs(float64(got.MaxLength-want)) <= 1e-4) {
					t.Fatalf("MaxLength = %v, want initial weighted length %v", got.MaxLength, want)
				}
			}
		})
	}

	// A non-zero anchorB still attaches rope B at that point in this object's local space.
	t.Run("pulley explicit anchorB", func(t *testing.T) {
		ps, err := build(t, map[string]any{"version": 1, "kind": "pulley", "bodyA": "a", "bodyB": "b", "pulleyAnchorA": [3]float64{0, 4, 0}, "pulleyAnchorB": [3]float64{2, 4, 0}, "anchorB": [3]float64{2, 1, 0}})
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		got := ps.Joints3D["j"].(*physics3d.PulleyJoint)
		assertVec3Near(t, "LocalAnchorB", got.LocalAnchorB, physics3d.Vec3{Y: 1}, 1e-5)
	})

	// Fields that predate the new kinds are still ignored on kinds that do not read them.
	for name, extra := range map[string]map[string]any{
		"hinge with distance and swing fields": {"kind": "hinge", "stiffness": 0.0, "minDistance": 1.5, "maxDistance": 2.0, "swingMin1": -0.3},
		"swingTwist with scalar motor target":  {"kind": "swingTwist", "motorTargetVel": 2.0},
		"ball with drive target":               {"kind": "ball", "driveTarget": 0.5},
	} {
		t.Run("legacy/"+name, func(t *testing.T) {
			joint := map[string]any{"version": 1, "bodyA": "a", "bodyB": "b", "axisY": 1.0}
			for k, v := range extra {
				joint[k] = v
			}
			if _, err := build(t, joint); err != nil {
				t.Fatalf("BuildPhysics: %v", err)
			}
		})
	}
}

// swingTwistPlaneSceneYAML joins a static body a and a dynamic body b at their shared centre with a swingTwist joint whose twist axis is the default +Y, swing1 limited to +-0.2 and swing2 to +-1, followed by planeFields.
func swingTwistPlaneSceneYAML(planeFields string) string {
	return `version: 2
name: Swing plane
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 0.2, height: 0.2, depth: 0.2 }
      - id: b
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box, width: 0.4, height: 0.4, depth: 0.4 }
      - id: j
        components:
          joint3d:
            version: 1
            kind: swingTwist
            bodyA: a
            bodyB: b
            swingMin1: -0.2
            swingMax1: 0.2
            swingMin2: -1
            swingMax2: 1
` + planeFields
}

func TestJoint3DSwingTwistAuthoredPlaneAxisOrientsSwingAngles(t *testing.T) {
	// planeX/Y/Z (1, 0.5, 1) is orthogonalised against the +Y twist axis to (1, 0, 1)/sqrt2, which is not the (0, 0, -1) NewSwingTwistJoint derives for +Y.
	_, ps := buildPhysicsFromYAML(t, swingTwistPlaneSceneYAML("            planeX: 1\n            planeY: 0.5\n            planeZ: 1\n"), nil)
	j := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
	inv := float32(1 / math.Sqrt2)
	plane := physics3d.Vec3{X: inv, Z: inv}
	swing2Axis := physics3d.Vec3{Y: 1}.Cross(plane)
	assertVec3Near(t, "TwistAxisA", j.TwistAxisA, physics3d.Vec3{Y: 1}, 1e-6)
	assertVec3Near(t, "PlaneAxisA", j.PlaneAxisA, plane, 1e-6)
	assertVec3Near(t, "PlaneAxisB", j.PlaneAxisB, plane, 1e-6)
	if s1, s2 := j.SwingAngles(); s1 != 0 || s2 != 0 {
		t.Fatalf("initial SwingAngles = (%v, %v), want (0, 0)", s1, s2)
	}

	b := ps.Bodies3D["b"]
	b.Rot = physics3d.QuatFromAxisAngle(plane, 0.3)
	s1, s2 := j.SwingAngles()
	assertFloat32Near(t, "swing1 after rotating around the plane axis", s1, 0.3, 1e-4)
	assertFloat32Near(t, "swing2 after rotating around the plane axis", s2, 0, 1e-4)

	b.Rot = physics3d.QuatFromAxisAngle(swing2Axis, 0.3)
	s1, s2 = j.SwingAngles()
	assertFloat32Near(t, "swing1 after rotating around twist x plane", s1, 0, 1e-4)
	assertFloat32Near(t, "swing2 after rotating around twist x plane", s2, 0.3, 1e-4)
}

func TestJoint3DSwingTwistAuthoredPlaneAxisSelectsEngagedLimit(t *testing.T) {
	// With the +Y twist axis, planeX: 1 makes +X the swing1 axis and +Y x +X = -Z the swing2 axis; the derived frame NewSwingTwistJoint picks instead has swing1 around -Z and swing2 around -X.
	tests := []struct {
		name        string
		planeFields string
		axis        physics3d.Vec3
		wantSwing1  float32
		wantSwing2  float32
	}{
		// 0.6 rad around the authored plane axis is swing1, so the +-0.2 swing1 limit engages and pulls it back.
		{name: "around plane axis", planeFields: "            planeX: 1\n", axis: physics3d.Vec3{X: 1}, wantSwing1: 0.2, wantSwing2: 0},
		// 0.6 rad around twist x plane is swing2, which the +-1 swing2 limit leaves alone.
		{name: "around twist x plane", planeFields: "            planeX: 1\n", axis: physics3d.Vec3{Z: -1}, wantSwing1: 0, wantSwing2: 0.6},
		// Without planeX/Y/Z the same rotation around +X is swing2 of the derived frame, so no limit engages.
		{name: "derived plane axis", planeFields: "", axis: physics3d.Vec3{X: 1}, wantSwing1: 0, wantSwing2: -0.6},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ps := buildPhysicsFromYAML(t, swingTwistPlaneSceneYAML(tc.planeFields), nil)
			j := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
			b := ps.Bodies3D["b"]
			b.Rot = physics3d.QuatFromAxisAngle(tc.axis, 0.6)
			b.Wake()
			for range 120 {
				ps.Step(time.Second / 60)
			}
			s1, s2 := j.SwingAngles()
			assertFloat32Near(t, "swing1", s1, tc.wantSwing1, 0.03)
			assertFloat32Near(t, "swing2", s2, tc.wantSwing2, 0.03)
		})
	}
}

func TestJoint3DZeroPlaneAxisKeepsDerivedFrame(t *testing.T) {
	// Editor.AddComponent writes every joint3d field at its default, so planeX/Y/Z: 0 must build like omitted fields on every kind instead of failing.
	_, ps := buildPhysicsFromYAML(t, swingTwistPlaneSceneYAML("            planeX: 0\n            planeY: 0\n            planeZ: 0\n"), nil)
	got := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
	want := physics3d.NewSwingTwistJoint(ps.Bodies3D["a"], ps.Bodies3D["b"], got.LocalAnchorA, got.LocalAnchorB, physics3d.Vec3{Y: 1})
	if got.TwistAxisA != want.TwistAxisA || got.PlaneAxisA != want.PlaneAxisA || got.TwistAxisB != want.TwistAxisB || got.PlaneAxisB != want.PlaneAxisB {
		t.Fatalf("swingTwist frame = (%+v, %+v, %+v, %+v), want (%+v, %+v, %+v, %+v)", got.TwistAxisA, got.PlaneAxisA, got.TwistAxisB, got.PlaneAxisB, want.TwistAxisA, want.PlaneAxisA, want.TwistAxisB, want.PlaneAxisB)
	}

	hinge := strings.Replace(swingTwistPlaneSceneYAML("            planeX: 0\n            planeY: 0\n            planeZ: 0\n"), "kind: swingTwist", "kind: hinge", 1)
	_, ps = buildPhysicsFromYAML(t, hinge, nil)
	if _, ok := ps.Joints3D["j"].(*physics3d.HingeJoint); !ok {
		t.Fatalf("hinge with zero plane fields built %T, want *physics3d.HingeJoint", ps.Joints3D["j"])
	}
}

func TestJoint3DSwingTwistPlaneAxisFollowsJointRotation(t *testing.T) {
	// The joint object is rotated +90 deg around Y (local +X -> world -Z, local +Z -> world +X) and body a +90 deg around Z (a-local -Y -> world +X, a-local -Z -> world -Z).
	// axisZ: 1 is world +X, a-local (0, -1, 0); planeX: 1 is world -Z, a-local (0, 0, -1); body b is unrotated, so its frame is the world one.
	const raw = `version: 2
name: Rotated swing plane
layers:
  - name: world
    space: world
    objects:
      - id: a
        rotZ: 1.57079632679
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: j
        rotY: 1.57079632679
        components:
          joint3d:
            version: 1
            kind: swingTwist
            bodyA: a
            bodyB: b
            axisZ: 1
            planeX: 1
`
	_, ps := buildPhysicsFromYAML(t, raw, nil)
	j := ps.Joints3D["j"].(*physics3d.SwingTwistJoint)
	assertVec3Near(t, "TwistAxisA", j.TwistAxisA, physics3d.Vec3{Y: -1}, 1e-4)
	assertVec3Near(t, "PlaneAxisA", j.PlaneAxisA, physics3d.Vec3{Z: -1}, 1e-4)
	assertVec3Near(t, "TwistAxisB", j.TwistAxisB, physics3d.Vec3{X: 1}, 1e-4)
	assertVec3Near(t, "PlaneAxisB", j.PlaneAxisB, physics3d.Vec3{Z: -1}, 1e-4)
}
