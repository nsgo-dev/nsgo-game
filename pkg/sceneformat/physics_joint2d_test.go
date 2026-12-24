package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func buildPhysics2DFromYAML(t *testing.T, raw string, settings *sceneformat.PhysicsSettings) (*sceneformat.BuiltScene, *sceneformat.PhysicsScene) {
	t.Helper()
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{
		File:       "scenes/joint2d_test.scene.yaml",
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

func assertPoint2DNear(t *testing.T, name string, got, want core.Point, tol float32) {
	t.Helper()
	dx := float32(got.X - want.X)
	dy := float32(got.Y - want.Y)
	if !(float32(math.Hypot(float64(dx), float64(dy))) <= tol) {
		t.Fatalf("%s = (%v, %v), want (%v, %v) (tol %v)", name, got.X, got.Y, want.X, want.Y, tol)
	}
}

func TestJoint2DComponentRegisteredAndSchema(t *testing.T) {
	if !sceneformat.IsPhysicsComponent(sceneformat.Joint2DComponentName) {
		t.Fatalf("IsPhysicsComponent(%q) = false, want true", sceneformat.Joint2DComponentName)
	}
	if !slices.Contains(sceneformat.PhysicsComponentNames(), sceneformat.Joint2DComponentName) {
		t.Fatalf("PhysicsComponentNames() missing %q", sceneformat.Joint2DComponentName)
	}
	reg := sceneformat.PhysicsComponentRegistry()
	ct, ok := reg.Lookup(sceneformat.Joint2DComponentName)
	if !ok {
		t.Fatalf("PhysicsComponentRegistry missing %q", sceneformat.Joint2DComponentName)
	}
	if _, ok := ct.Event("break"); !ok {
		t.Fatalf("Joint2DComponent missing declared event %q", "break")
	}

	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	comps := schema.Definitions["Components"]
	if comps == nil {
		t.Fatal("SceneSchema missing Components definition")
	}
	j2 := comps.Property(sceneformat.Joint2DComponentName)
	if j2 == nil {
		t.Fatal("SceneSchema Components missing joint2d")
	}
	for _, f := range sceneformat.Joint2DComponent().Fields {
		if j2.Property(f.Name) == nil {
			t.Errorf("joint2d schema missing field %q", f.Name)
		}
	}
	b2 := comps.Property(sceneformat.Body2DComponentName)
	for _, name := range []string{"bullet", "surfaceVX", "surfaceVY", "surfaceAngularVel"} {
		if b2 == nil || b2.Property(name) == nil {
			t.Errorf("body2d schema missing field %q", name)
		}
	}
	c2 := comps.Property(sceneformat.Collider2DComponentName)
	if c2 == nil || c2.Property("oneWay") == nil {
		t.Error("collider2d schema missing field oneWay")
	}
	t2 := comps.Property(sceneformat.Trigger2DComponentName)
	for _, name := range []string{
		"areaPriority", "gravityMode", "gravityX", "gravityY",
		"pointGravity", "gravityPointX", "gravityPointY", "gravityStrength", "gravityFalloff", "gravityUnitDistance",
		"linearDampingMode", "linearDamping", "angularDampingMode", "angularDamping",
		"fluidDensity", "fluidLinearDrag", "fluidAngularDrag", "fluidVelocityX", "fluidVelocityY",
	} {
		if t2 == nil || t2.Property(name) == nil {
			t.Errorf("trigger2d schema missing field %q", name)
		}
	}
}

func TestJoint2DAllSevenKindsMatchGoConstruction(t *testing.T) {
	tests := []struct {
		name      string
		jointYAML string
		verify    func(t *testing.T, ps *sceneformat.PhysicsScene)
	}{
		{
			name: "revolute",
			jointYAML: `
                version: 1
                kind: revolute
                bodyA: a
                bodyB: b
                anchorAX: 4
                anchorAY: -2
                anchorBX: -46
                anchorBY: -2
                enableLimit: true
                lowerLimit: -0.5
                upperLimit: 1.25
                enableMotor: true
                motorSpeed: 3.0
                maxMotorTorque: 25.0
                frequencyHz: 4.0
                dampingRatio: 0.7
                breakForce: 150.0
                breakTorque: 80.0
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.RevoluteJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.RevoluteJoint", ps.Joints2D["j"])
				}
				if got.A != ps.RigidBodies2D["a"] || got.B != ps.RigidBodies2D["b"] {
					t.Fatal("bodies mismatch")
				}
				assertPoint2DNear(t, "AnchorA", got.AnchorA, core.Point{X: 4, Y: -2}, 1e-5)
				assertPoint2DNear(t, "AnchorB", got.AnchorB, core.Point{X: -46, Y: -2}, 1e-5)
				if !got.EnableLimit || got.LowerAngle != -0.5 || got.UpperAngle != 1.25 ||
					!got.EnableMotor || got.MotorSpeed != 3.0 || got.MaxMotorTorque != 25.0 ||
					got.Softness.Hertz != 4.0 || got.Softness.DampingRatio != 0.7 ||
					got.BreakForce != 150.0 || got.BreakTorque != 80.0 || !got.CollideConnected {
					t.Fatalf("revolute fields mismatch: %+v", got)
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
                anchorAX: 5
                anchorAY: 0
                anchorBX: -5
                anchorBY: 0
                length: 40
                minLength: 20
                maxLength: 60
                stiffness: 0.8
                damping: 0.5
                compliance: 0.02
                frequencyHz: 3.0
                dampingRatio: 0.5
                breakForce: 200
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.DistanceJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.DistanceJoint", ps.Joints2D["j"])
				}
				if got.MaxOnly {
					t.Fatal("distance joint should have MaxOnly == false")
				}
				assertPoint2DNear(t, "AnchorA", got.AnchorA, core.Point{X: 5, Y: 0}, 1e-5)
				assertPoint2DNear(t, "AnchorB", got.AnchorB, core.Point{X: -5, Y: 0}, 1e-5)
				if got.Length != 40 || got.MinLength != 20 || got.MaxLength != 60 ||
					got.Stiffness != 0.8 || got.Damping != 0.5 || got.Compliance != 0.02 ||
					got.Softness.Hertz != 3.0 || got.Softness.DampingRatio != 0.5 ||
					got.BreakForce != 200 || !got.CollideConnected {
					t.Fatalf("distance fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "rope",
			jointYAML: `
                version: 1
                kind: rope
                bodyA: a
                bodyB: b
                maxLength: 75
                stiffness: 0.9
                damping: 0.2
                compliance: 0.01
                frequencyHz: 5.0
                dampingRatio: 0.6
                breakForce: 120
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.DistanceJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.DistanceJoint", ps.Joints2D["j"])
				}
				if !got.MaxOnly || got.Length != 75 || got.MaxLength != 75 ||
					got.Stiffness != 0.9 || got.Damping != 0.2 || got.Compliance != 0.01 ||
					got.Softness.Hertz != 5.0 || got.Softness.DampingRatio != 0.6 ||
					got.BreakForce != 120 {
					t.Fatalf("rope fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "spring",
			jointYAML: `
                version: 1
                kind: spring
                bodyA: a
                bodyB: b
                anchorAX: 2
                anchorAY: 3
                anchorBX: -2
                anchorBY: -3
                length: 30
                stiffness: 180
                damping: 6.5
                breakForce: 300
                collideConnected: true
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.SpringJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.SpringJoint", ps.Joints2D["j"])
				}
				assertPoint2DNear(t, "AnchorA", got.AnchorA, core.Point{X: 2, Y: 3}, 1e-5)
				assertPoint2DNear(t, "AnchorB", got.AnchorB, core.Point{X: -2, Y: -3}, 1e-5)
				if got.RestLength != 30 || got.Stiffness != 180 || got.Damping != 6.5 ||
					got.BreakForce != 300 || !got.CollideConnected {
					t.Fatalf("spring fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "prismatic",
			jointYAML: `
                version: 1
                kind: prismatic
                bodyA: a
                bodyB: b
                axisX: 3
                axisY: 4
                enableLimit: true
                lowerLimit: -25
                upperLimit: 40
                enableMotor: true
                motorSpeed: 20
                maxMotorForce: 500
                breakForce: 400
                breakTorque: 200
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.PrismaticJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.PrismaticJoint", ps.Joints2D["j"])
				}
				assertPoint2DNear(t, "LocalAxisA", got.LocalAxisA, core.Point{X: 0.6, Y: 0.8}, 1e-5)
				if !got.EnableLimit || got.LowerTranslation != -25 || got.UpperTranslation != 40 ||
					!got.EnableMotor || got.MotorSpeed != 20 || got.MaxMotorForce != 500 ||
					got.BreakForce != 400 || got.BreakTorque != 200 {
					t.Fatalf("prismatic fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "weld",
			jointYAML: `
                version: 1
                kind: weld
                bodyA: a
                bodyB: b
                frequencyHz: 6.0
                dampingRatio: 0.8
                stiffness: 100.0
                damping: 5.0
                breakForce: 250.0
                breakTorque: 125.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.WeldJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.WeldJoint", ps.Joints2D["j"])
				}
				if got.FrequencyHz != 6.0 || got.DampingRatio != 0.8 ||
					got.Stiffness != 100.0 || got.Damping != 5.0 ||
					got.BreakForce != 250.0 || got.BreakTorque != 125.0 {
					t.Fatalf("weld fields mismatch: %+v", got)
				}
			},
		},
		{
			name: "wheel",
			jointYAML: `
                version: 1
                kind: wheel
                bodyA: a
                bodyB: b
                axisX: 0
                axisY: 2
                frequencyHz: 4.5
                dampingRatio: 0.7
                stiffness: 80.0
                damping: 4.0
                enableLimit: true
                lowerLimit: -10
                upperLimit: 10
                enableMotor: true
                motorSpeed: 8.0
                maxMotorTorque: 45.0
                breakForce: 350.0
`,
			verify: func(t *testing.T, ps *sceneformat.PhysicsScene) {
				got, ok := ps.Joints2D["j"].(*physics.WheelJoint)
				if !ok {
					t.Fatalf("joint type = %T, want *physics.WheelJoint", ps.Joints2D["j"])
				}
				assertPoint2DNear(t, "LocalAxisA", got.LocalAxisA, core.Point{X: 0, Y: 1}, 1e-5)
				if got.FrequencyHz != 4.5 || got.DampingRatio != 0.7 ||
					got.Stiffness != 80.0 || got.Damping != 4.0 ||
					!got.EnableLimit || got.LowerTranslation != -10 || got.UpperTranslation != 10 ||
					!got.EnableMotor || got.MotorSpeed != 8.0 || got.MaxMotorTorque != 45.0 ||
					got.BreakForce != 350.0 {
					t.Fatalf("wheel fields mismatch: %+v", got)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := `version: 2
name: Joint2D ` + tc.name + `
layers:
  - name: world
    space: world
    objects:
      - id: a
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 16, height: 16 }
      - id: b
        x: 50
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 2 }
          collider2d: { version: 1, shape: circle, radius: 8 }
      - id: j
        x: 25
        "y": 0
        components:
          joint2d:` + tc.jointYAML
			_, ps := buildPhysics2DFromYAML(t, raw, nil)
			if len(ps.Rigid2D.Joints) != 1 {
				t.Fatalf("Rigid2D.Joints len = %d, want 1", len(ps.Rigid2D.Joints))
			}
			if !ps.HasPhysics() {
				t.Fatal("HasPhysics() = false, want true")
			}
			tc.verify(t, ps)
		})
	}
}

func TestJoint2DPhysicalSimulationAllSevenKinds(t *testing.T) {
	dt := time.Second / 60

	t.Run("revolute pendulum and motor", func(t *testing.T) {
		raw := `version: 2
name: Pendulum
layers:
  - name: world
    space: world
    objects:
      - id: pivot
        x: 100
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: circle, radius: 4 }
          joint2d:
            version: 1
            kind: revolute
            bodyB: bob
      - id: bob
        x: 160
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: circle, radius: 6 }
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 400},
		})
		bob := ps.RigidBodies2D["bob"]
		for range 45 {
			ps.Step(dt)
		}
		dist := math.Hypot(float64(bob.X-100), float64(bob.Y))
		if !(math.Abs(dist-60) <= 1.5) {
			t.Fatalf("pendulum radius drifted: dist=%v, want ~60 (pos=%v,%v)", dist, bob.X, bob.Y)
		}
		if !(bob.Y > 20) {
			t.Fatalf("pendulum bob did not swing downward under gravity: pos=(%v,%v)", bob.X, bob.Y)
		}

		// Motor + limits check: drive a revolute rotor up to its upper angle limit.
		motorYAML := `version: 2
name: Rotor
layers:
  - name: world
    space: world
    objects:
      - id: base
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: circle, radius: 4 }
      - id: arm
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 20, height: 4 }
      - id: hinge
        x: 0
        "y": 0
        components:
          joint2d:
            version: 1
            kind: revolute
            bodyA: base
            bodyB: arm
            enableLimit: true
            lowerLimit: -0.5
            upperLimit: 0.8
            enableMotor: true
            motorSpeed: 6.0
            maxMotorTorque: 5000.0
`
		_, psM := buildPhysics2DFromYAML(t, motorYAML, nil)
		for range 60 {
			psM.Step(dt)
		}
		arm := psM.RigidBodies2D["arm"]
		if !(arm.Angle >= 0.65) || !(arm.Angle <= 0.90) {
			t.Fatalf("motorized limited arm angle = %v, want near upper limit 0.8", arm.Angle)
		}
	})

	t.Run("distance rigid rod", func(t *testing.T) {
		raw := `version: 2
name: Distance Rod
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: circle, radius: 4 }
      - id: weight
        x: 50
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: circle, radius: 6 }
      - id: rod
        components:
          joint2d: { version: 1, kind: distance, bodyA: anchor, bodyB: weight, length: 50 }
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 300},
		})
		for range 45 {
			ps.Step(dt)
		}
		w := ps.RigidBodies2D["weight"]
		dist := math.Hypot(float64(w.X), float64(w.Y))
		if !(math.Abs(dist-50) <= 1.5) {
			t.Fatalf("distance joint drifted: dist=%v, want ~50", dist)
		}
		if !(w.Y > 15) {
			t.Fatalf("weight did not swing downward: Y=%v", w.Y)
		}
	})

	t.Run("rope slack and taut", func(t *testing.T) {
		raw := `version: 2
name: Rope
layers:
  - name: world
    space: world
    objects:
      - id: ceiling
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: ball
        x: 0
        "y": 20
        components:
          body2d: { version: 1, kind: dynamic, mass: 1, vy: -80 }
          collider2d: { version: 1, shape: circle, radius: 5 }
      - id: tether
        components:
          joint2d: { version: 1, kind: rope, bodyA: ceiling, bodyB: ball, maxLength: 40 }
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 300},
		})
		ball := ps.RigidBodies2D["ball"]
		// First 5 steps: rising closer to ceiling while rope is slack.
		for range 5 {
			ps.Step(dt)
		}
		if !(ball.Y < 20) {
			t.Fatalf("ball should rise freely while rope is slack: Y=%v", ball.Y)
		}
		// Next 90 steps: falls under gravity and is caught at maxLength = 40.
		for range 90 {
			ps.Step(dt)
		}
		if !(ball.Y <= 42) {
			t.Fatalf("rope did not hold ball at maxLength=40: Y=%v", ball.Y)
		}
	})

	t.Run("spring oscillation and settling", func(t *testing.T) {
		raw := `version: 2
name: Spring
layers:
  - name: world
    space: world
    objects:
      - id: post
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: circle, radius: 4 }
      - id: mass
        x: 80
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: circle, radius: 6 }
      - id: spr
        components:
          joint2d: { version: 1, kind: spring, bodyA: post, bodyB: mass, length: 30, stiffness: 80, damping: 8 }
`
		_, ps := buildPhysics2DFromYAML(t, raw, nil)
		for range 120 {
			ps.Step(dt)
		}
		m := ps.RigidBodies2D["mass"]
		if !(math.Abs(float64(m.X-30)) <= 2.0) {
			t.Fatalf("spring mass did not settle near rest length 30: X=%v", m.X)
		}
	})

	t.Run("prismatic slider with limits and motor", func(t *testing.T) {
		raw := `version: 2
name: Slider
layers:
  - name: world
    space: world
    objects:
      - id: rail
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: carriage
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: slide
        x: 0
        "y": 0
        components:
          joint2d:
            version: 1
            kind: prismatic
            bodyA: rail
            bodyB: carriage
            axisX: 1
            axisY: 0
            enableLimit: true
            lowerLimit: -10
            upperLimit: 40
            enableMotor: true
            motorSpeed: 100
            maxMotorForce: 500
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 300},
		})
		for range 90 {
			ps.Step(dt)
		}
		c := ps.RigidBodies2D["carriage"]
		if !(math.Abs(float64(c.Y)) <= 1.5) {
			t.Fatalf("prismatic carriage drifted off horizontal axis: Y=%v", c.Y)
		}
		if !(c.X >= 37) || !(c.X <= 42) {
			t.Fatalf("prismatic carriage X = %v, want clamped at upper limit 40", c.X)
		}
	})

	t.Run("weld rigid lock", func(t *testing.T) {
		raw := `version: 2
name: Weld
layers:
  - name: world
    space: world
    objects:
      - id: wall
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: beam
        x: 30
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 40, height: 6 }
      - id: weld_joint
        x: 10
        "y": 0
        components:
          joint2d: { version: 1, kind: weld, bodyA: wall, bodyB: beam }
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 200},
		})
		for range 30 {
			ps.Step(dt)
		}
		beam := ps.RigidBodies2D["beam"]
		if !(math.Abs(float64(beam.Y)) <= 2.0) || !(math.Abs(float64(beam.Angle)) <= 0.1) {
			t.Fatalf("rigid weld allowed beam sag: pos=(%v,%v) angle=%v", beam.X, beam.Y, beam.Angle)
		}
	})

	t.Run("wheel suspension and motor", func(t *testing.T) {
		raw := `version: 2
name: Wheel
layers:
  - name: world
    space: world
    objects:
      - id: chassis
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 40, height: 12 }
      - id: wheel
        x: 0
        "y": 15
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: circle, radius: 8 }
      - id: susp
        x: 0
        "y": 15
        components:
          joint2d:
            version: 1
            kind: wheel
            bodyA: chassis
            bodyB: wheel
            axisX: 0
            axisY: 1
            frequencyHz: 4.0
            dampingRatio: 0.7
            enableLimit: true
            lowerLimit: -8
            upperLimit: 12
            enableMotor: true
            motorSpeed: 10.0
            maxMotorTorque: 2000.0
`
		_, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 300},
		})
		for range 45 {
			ps.Step(dt)
		}
		wheel := ps.RigidBodies2D["wheel"]
		if !(math.Abs(float64(wheel.X)) <= 1.0) {
			t.Fatalf("wheel drifted off vertical suspension axis: X=%v", wheel.X)
		}
		if !(wheel.Y <= 28) || !(wheel.Y >= 14) {
			t.Fatalf("wheel Y = %v outside suspension range [14, 28]", wheel.Y)
		}
		if !(wheel.AngularVel >= 5.0) {
			t.Fatalf("wheel motor did not spin wheel: AngularVel=%v", wheel.AngularVel)
		}
	})
}

func TestJoint2DBreakForceAndTorqueEmitSignal(t *testing.T) {
	dt := time.Second / 60

	t.Run("breakForce", func(t *testing.T) {
		raw := `version: 2
name: Breakable Rope
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: heavy
        x: 0
        "y": 40
        components:
          body2d: { version: 1, kind: dynamic, mass: 50 }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: link
        x: 0
        "y": 0
        components:
          joint2d:
            version: 1
            kind: revolute
            bodyA: anchor
            bodyB: heavy
            breakForce: 100
`
		built, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 600},
		})
		sigs, err := sceneformat.Connect(built.Doc, sceneformat.PhysicsComponentRegistry(), built)
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		ps.Signals = sigs
		var broken []physics.JointBreakEvent
		if _, err := sigs.Listen("link", "joint2d.break", func(c sceneformat.Call) {
			broken = append(broken, c.Payload.(physics.JointBreakEvent))
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatalf("Listen: %v", err)
		}

		for range 20 {
			ps.Step(dt)
		}
		if len(broken) != 1 {
			t.Fatalf("break signal count = %d, want 1", len(broken))
		}
		if ps.Joints2D["link"] != nil {
			t.Fatal("broken joint still present in PhysicsScene.Joints2D")
		}
		if len(ps.Rigid2D.Joints) != 0 {
			t.Fatalf("Rigid2D.Joints len = %d, want 0 after break", len(ps.Rigid2D.Joints))
		}
		yAfterBreak := ps.RigidBodies2D["heavy"].Y
		for range 20 {
			ps.Step(dt)
		}
		if !(ps.RigidBodies2D["heavy"].Y > yAfterBreak+20) {
			t.Fatalf("body did not fall freely after joint broke: before=%v after=%v", yAfterBreak, ps.RigidBodies2D["heavy"].Y)
		}
	})

	t.Run("breakTorque", func(t *testing.T) {
		raw := `version: 2
name: Breakable Weld
layers:
  - name: world
    space: world
    objects:
      - id: base
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: bar
        x: 20
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 5 }
          collider2d: { version: 1, shape: box, width: 40, height: 8 }
      - id: weld
        x: 0
        "y": 0
        components:
          joint2d:
            version: 1
            kind: weld
            bodyA: base
            bodyB: bar
            breakTorque: 50
`
		built, ps := buildPhysics2DFromYAML(t, raw, nil)
		sigs, err := sceneformat.Connect(built.Doc, sceneformat.PhysicsComponentRegistry(), built)
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		ps.Signals = sigs
		var count int
		if _, err := sigs.Listen("weld", "joint2d.break", func(sceneformat.Call) {
			count++
		}, sceneformat.ListenOptions{}); err != nil {
			t.Fatalf("Listen: %v", err)
		}
		ps.RigidBodies2D["bar"].ApplyTorque(50000)
		for range 10 {
			ps.Step(dt)
		}
		if count != 1 {
			t.Fatalf("weld breakTorque signal count = %d, want 1", count)
		}
		if ps.Joints2D["weld"] != nil {
			t.Fatal("broken weld still present in PhysicsScene.Joints2D")
		}
	})
}

func TestJoint2DValidationAndEditorDefaults(t *testing.T) {
	baseScene := func(jointBlock string) string {
		return `version: 2
name: Joint2D Validation
layers:
  - name: world
    space: world
    objects:
      - id: a
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: b
        x: 40
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: s2
        x: 80
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: j
        components:
          joint2d: ` + jointBlock + "\n"
	}

	// ParseWith catches unknown fields, bad kind, negative bounds, NaN/Inf, and cross-field errors with line/column.
	parseCases := []struct {
		name       string
		jointBlock string
		wantField  string
	}{
		{"unknown field", `{ version: 1, kind: revolute, bodyA: a, bodyB: b, bogus: 1 }`, "bogus"},
		{"bad kind", `{ version: 1, kind: hinge, bodyA: a, bodyB: b }`, "kind"},
		{"negative breakForce", `{ version: 1, kind: revolute, bodyA: a, bodyB: b, breakForce: -1 }`, "breakForce"},
		{"negative frequencyHz", `{ version: 1, kind: weld, bodyA: a, bodyB: b, frequencyHz: -2 }`, "frequencyHz"},
		{"nan length", `{ version: 1, kind: distance, bodyA: a, bodyB: b, length: .nan }`, "length"},
		{"inf stiffness", `{ version: 1, kind: spring, bodyA: a, bodyB: b, stiffness: .inf }`, "stiffness"},
		{"lowerLimit > upperLimit", `{ version: 1, kind: revolute, bodyA: a, bodyB: b, enableLimit: true, lowerLimit: 2, upperLimit: 1 }`, "lowerLimit"},
		{"minLength > maxLength", `{ version: 1, kind: distance, bodyA: a, bodyB: b, minLength: 30, maxLength: 10 }`, "minLength"},
		{"distance stiffness > 1", `{ version: 1, kind: distance, bodyA: a, bodyB: b, stiffness: 5 }`, "stiffness"},
		{"distance minLength > length", `{ version: 1, kind: distance, bodyA: a, bodyB: b, length: 20, minLength: 30 }`, "minLength"},
		{"rope conflicting length and maxLength", `{ version: 1, kind: rope, bodyA: a, bodyB: b, length: 20, maxLength: 40 }`, "maxLength"},
		{"prismatic tiny axisX", `{ version: 1, kind: prismatic, bodyA: a, bodyB: b, axisX: 1e-9 }`, "axisX"},
		{"wheel tiny axisY without axisX", `{ version: 1, kind: wheel, bodyA: a, bodyB: b, axisY: 1e-9 }`, "axisY"},
		{"maxMotorTorque on prismatic", `{ version: 1, kind: prismatic, bodyA: a, bodyB: b, maxMotorTorque: 10 }`, "maxMotorTorque"},
		{"maxMotorForce on revolute", `{ version: 1, kind: revolute, bodyA: a, bodyB: b, maxMotorForce: 10 }`, "maxMotorForce"},
		{"axisX on weld", `{ version: 1, kind: weld, bodyA: a, bodyB: b, axisX: 1 }`, "axisX"},
		{"enableLimit on spring", `{ version: 1, kind: spring, bodyA: a, bodyB: b, enableLimit: true }`, "enableLimit"},
		{"same bodyA and bodyB", `{ version: 1, kind: revolute, bodyA: b, bodyB: b }`, "bodyB"},
		{"unknown bodyB in scene", `{ version: 1, kind: revolute, bodyA: a, bodyB: missing }`, "bodyB"},
	}

	for _, tc := range parseCases {
		t.Run("parse/"+tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(baseScene(tc.jointBlock)), sceneformat.ParseOptions{
				File:       "scenes/bad.scene.yaml",
				Components: sceneformat.PhysicsComponentRegistry(),
			})
			if err == nil {
				t.Fatalf("ParseWith succeeded for %s, want error", tc.name)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %T (%v), want *ComponentError", err, err)
			}
			if ce.Component != sceneformat.Joint2DComponentName || ce.Field != tc.wantField || ce.Line <= 0 {
				t.Fatalf("ComponentError = {Comp:%q Field:%q Line:%d Msg:%q}, want Comp=joint2d Field=%q Line>0",
					ce.Component, ce.Field, ce.Line, ce.Msg, tc.wantField)
			}
		})
	}

	// BuildPhysics catches missing bodyB, non-body object, and static-static pairs.
	buildCases := []struct {
		name       string
		jointBlock string
		wantField  string
		wantSubstr string
	}{
		{"missing bodyB", `{ version: 1, kind: revolute, bodyA: a }`, "bodyB", "required"},
		{"bodyA has no body2d", `{ version: 1, kind: revolute, bodyA: j, bodyB: b }`, "bodyA", "unknown 2D body"},
		{"both static", `{ version: 1, kind: revolute, bodyA: a, bodyB: s2 }`, "bodyB", "dynamic"},
	}
	for _, tc := range buildCases {
		t.Run("build/"+tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(baseScene(tc.jointBlock)))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			if err == nil {
				t.Fatalf("BuildPhysics succeeded for %s, want error", tc.name)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %T (%v), want *ComponentError", err, err)
			}
			if ce.Component != sceneformat.Joint2DComponentName || ce.Field != tc.wantField || !strings.Contains(ce.Msg, tc.wantSubstr) {
				t.Fatalf("ComponentError = %+v, want Field=%q containing %q", ce, tc.wantField, tc.wantSubstr)
			}
		})
	}

	// Editor AddComponent fills every field with its default; all 7 kinds must build cleanly.
	for _, kind := range []string{"revolute", "distance", "rope", "spring", "prismatic", "weld", "wheel"} {
		t.Run("editor-defaults/"+kind, func(t *testing.T) {
			joint := map[string]any{}
			for _, f := range sceneformat.Joint2DComponent().Fields {
				joint[f.Name] = f.Default
			}
			joint["kind"] = kind
			joint["bodyA"] = "a"
			joint["bodyB"] = "b"
			doc := &sceneformat.SceneDoc{
				Version: 2,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{
						{ID: "a", X: 0, Y: 0, Components: map[string]any{"body2d": map[string]any{"version": 1, "kind": "static"}, "collider2d": map[string]any{"version": 1, "shape": "box"}}},
						{ID: "b", X: 40, Y: 0, Components: map[string]any{"body2d": map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}, "collider2d": map[string]any{"version": 1, "shape": "box"}}},
						{ID: "j", X: 20, Y: 0, Components: map[string]any{"joint2d": joint}},
					},
				}},
			}
			if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err != nil {
				t.Fatalf("ValidateComponents: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			ps, err := sceneformat.BuildPhysics(built, nil, nil)
			if err != nil {
				t.Fatalf("BuildPhysics: %v", err)
			}
			if ps.Joints2D["j"] == nil {
				t.Fatal("joint not created")
			}
			if kind == "prismatic" {
				pj := ps.Joints2D["j"].(*physics.PrismaticJoint)
				assertPoint2DNear(t, "prismatic default LocalAxisA", pj.LocalAxisA, core.Point{X: 1, Y: 0}, 1e-5)
			} else if kind == "wheel" {
				wj := ps.Joints2D["j"].(*physics.WheelJoint)
				assertPoint2DNear(t, "wheel default LocalAxisA", wj.LocalAxisA, core.Point{X: 0, Y: 1}, 1e-5)
			}
		})
	}
}

func TestJoint2DYAMLRoundTripDeterministic(t *testing.T) {
	const raw = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Joint2D Round Trip
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        components:
          body2d:
            kind: static
            version: 1
          collider2d:
            height: 16
            shape: box
            version: 1
            width: 16
      - id: bob
        x: 40
        components:
          body2d:
            kind: dynamic
            mass: 2
            version: 1
          collider2d:
            radius: 8
            shape: circle
            version: 1
      - id: hinge
        x: 20
        components:
          joint2d:
            bodyA: anchor
            bodyB: bob
            breakForce: 200
            enableLimit: true
            kind: revolute
            lowerLimit: -0.5
            upperLimit: 0.5
            version: 1
`
	doc1, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{
		File:       "scenes/rt.scene.yaml",
		Components: sceneformat.PhysicsComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith 1: %v", err)
	}
	enc1, err := sceneformat.Encode(doc1)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{
		File:       "scenes/rt.scene.yaml",
		Components: sceneformat.PhysicsComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip YAML is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}
}

func TestJoint2DPrefabInstancePrefixRewriting(t *testing.T) {
	prefabYAML := `version: 2
name: Pendulum Prefab
layers:
  - name: world
    space: world
    objects:
      - id: anchor
        x: 0
        "y": 0
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: circle, radius: 4 }
      - id: bob
        x: 40
        "y": 0
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: circle, radius: 6 }
      - id: pin
        x: 0
        "y": 0
        components:
          joint2d: { version: 1, kind: revolute, bodyA: anchor, bodyB: bob }
`
	rootYAML := `version: 2
name: Level
layers:
  - name: world
    space: world
    objects:
      - id: p1
        x: 100
        "y": 20
        scene: prefabs/pendulum.scene.yaml
`
	rootDoc, err := sceneformat.Parse([]byte(rootYAML))
	if err != nil {
		t.Fatalf("Parse root: %v", err)
	}
	scenes := sceneformat.FSScenes{FS: fstest.MapFS{
		"prefabs/pendulum.scene.yaml": {Data: []byte(prefabYAML)},
	}}
	resolved, err := sceneformat.Resolve(rootDoc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	built, err := sceneformat.Build(resolved, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
		HasGravity2D: true,
		Gravity2D:    math2d.Vec2{Y: 400},
	}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	j, ok := ps.Joints2D["p1/pin"].(*physics.RevoluteJoint)
	if !ok {
		t.Fatalf("instanced joint p1/pin missing or wrong type: %T", ps.Joints2D["p1/pin"])
	}
	if j.A != ps.RigidBodies2D["p1/anchor"] || j.B != ps.RigidBodies2D["p1/bob"] {
		t.Fatal("instanced joint did not bind prefixed bodies p1/anchor and p1/bob")
	}
	for range 30 {
		ps.Step(time.Second / 60)
	}
	bob := ps.RigidBodies2D["p1/bob"]
	if dist := math.Hypot(float64(bob.X-100), float64(bob.Y-20)); !(math.Abs(dist-40) <= 1.5) {
		t.Fatalf("instanced pendulum drifted: dist=%v, want ~40", dist)
	}
}

func TestJoint2DLifecycleFreeAndDataLayerInactive(t *testing.T) {
	raw := `version: 2
name: Lifecycle
dataLayers:
  - name: bridge
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: a
        x: 0
        "y": 0
        dataLayers: [bridge]
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: j
        x: 20
        "y": 0
        dataLayers: [bridge]
        components:
          joint2d: { version: 1, kind: distance, bodyA: a, bodyB: b, length: 40 }
      - id: b
        x: 40
        "y": 0
        dataLayers: [bridge]
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
`
	built, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
		HasGravity2D: true,
		Gravity2D:    math2d.Vec2{Y: 300},
	})
	if ps.Joints2D["j"] == nil || len(ps.Rigid2D.Joints) != 1 {
		t.Fatal("expected initial joint2d to be active")
	}

	// Deactivate data layer -> bodies and joint removed cleanly.
	if err := built.SetDataLayer("bridge", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	if ps.Joints2D["j"] != nil || len(ps.Rigid2D.Joints) != 0 {
		t.Fatalf("deactivated data layer left joint active: map=%v slice=%d", ps.Joints2D["j"], len(ps.Rigid2D.Joints))
	}
	ps.Step(time.Second / 60)

	// Reactivate data layer -> bodies and joint rebuilt cleanly (even though j precedes b in YAML).
	if err := built.SetDataLayer("bridge", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if ps.Joints2D["j"] == nil || len(ps.Rigid2D.Joints) != 1 {
		t.Fatalf("reactivated data layer did not rebuild joint: map=%v slice=%d", ps.Joints2D["j"], len(ps.Rigid2D.Joints))
	}

	// Freeing a connected body removes the joint without dangling references.
	if !built.Free("b") {
		t.Fatal("built.Free(\"b\") returned false")
	}
	if ps.Joints2D["j"] != nil || len(ps.Rigid2D.Joints) != 0 {
		t.Fatalf("freeing connected body left joint behind: map=%v slice=%d", ps.Joints2D["j"], len(ps.Rigid2D.Joints))
	}
	ps.Step(time.Second / 60)
}

func TestJoint2DLoadUnloadedDataLayerOrderedBeforeBodies(t *testing.T) {
	raw := `version: 2
name: LoadDataLayer Joint2D Ordering
dataLayers:
  - name: bridge
    state: unloaded
layers:
  - name: world
    space: world
    objects:
      - id: hinge
        x: 20
        "y": 0
        dataLayers: [bridge]
        components:
          joint2d: { version: 1, kind: revolute, bodyA: bodyA, bodyB: bodyB }
      - id: bodyA
        x: 0
        "y": 0
        dataLayers: [bridge]
        components:
          body2d: { version: 1, kind: static }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
      - id: bodyB
        x: 40
        "y": 0
        dataLayers: [bridge]
        components:
          body2d: { version: 1, kind: dynamic, mass: 1 }
          collider2d: { version: 1, shape: box, width: 10, height: 10 }
`
	built, ps := buildPhysics2DFromYAML(t, raw, &sceneformat.PhysicsSettings{
		HasGravity2D: true,
		Gravity2D:    math2d.Vec2{Y: 400},
	})
	if len(ps.Joints2D) != 0 || len(ps.Rigid2D.Joints) != 0 {
		t.Fatalf("unloaded data layer should not register joints initially: map=%d slice=%d", len(ps.Joints2D), len(ps.Rigid2D.Joints))
	}
	if err := built.SetDataLayer("bridge", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active) for unloaded layer [hinge, bodyA, bodyB]: %v", err)
	}
	if ps.Joints2D["hinge"] == nil || len(ps.Rigid2D.Joints) != 1 {
		t.Fatalf("expected hinge joint after loading unloaded data layer: map=%v slice=%d", ps.Joints2D["hinge"], len(ps.Rigid2D.Joints))
	}
	for range 20 {
		ps.Step(time.Second / 60)
	}
	b := ps.RigidBodies2D["bodyB"]
	if dist := math.Hypot(float64(b.X-20), float64(b.Y)); !(math.Abs(dist-20) <= 1.5) {
		t.Fatalf("loaded revolute joint drifted: dist=%v, want ~20", dist)
	}
}

func TestInstancePool2DPhysicsFieldsAreaAndJoint2D(t *testing.T) {
	baseDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers:  []sceneformat.LayerDoc{{Name: "actors", Space: sceneformat.SpaceWorld}},
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	t.Run("bullet surfaceVel oneWay and trigger2d area", func(t *testing.T) {
		prefab := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "belt",
						Components: map[string]any{
							"body2d": map[string]any{
								"version": 1, "kind": "static", "bullet": true,
								"surfaceVX": 140.0, "surfaceVY": -15.0, "surfaceAngularVel": 0.5,
							},
							"collider2d": map[string]any{
								"version": 1, "shape": "box", "width": 80.0, "height": 12.0, "oneWay": true,
							},
						},
					},
					{
						ID: "well", Rotation: math.Pi / 2,
						Components: map[string]any{
							"trigger2d": map[string]any{
								"version": 1, "shape": "circle", "radius": 60.0,
								"areaPriority":        4,
								"gravityMode":         "replace",
								"pointGravity":        true,
								"gravityPointX":       10.0,
								"gravityPointY":       5.0,
								"gravityStrength":     300.0,
								"gravityFalloff":      "linear",
								"gravityUnitDistance": 50.0,
								"linearDampingMode":   "replace",
								"linearDamping":       3.0,
								"fluidDensity":        2.0,
								"fluidLinearDrag":     1.5,
								"fluidVelocityX":      25.0,
							},
						},
					},
				},
			}},
		}
		pool, err := built.NewInstancePool(prefab, nil, sceneformat.InstanceOptions{Layer: "actors"})
		if err != nil {
			t.Fatalf("NewInstancePool: %v", err)
		}
		if err := pool.Prewarm(1); err != nil {
			t.Fatalf("Prewarm: %v", err)
		}

		// Spawn 1 at (100, 200); well has rotation +pi/2.
		inst1, err := pool.Spawn(100, 200)
		if err != nil {
			t.Fatalf("Spawn 1: %v", err)
		}
		beltID := inst1.Prefix + "/belt"
		rb := ps.RigidBodies2D[beltID]
		b := ps.Bodies2D[beltID]
		if rb == nil || b == nil {
			t.Fatalf("pooled belt bodies missing: rb=%v b=%v", rb, b)
		}
		if !rb.Bullet || rb.SurfaceVX != 140 || rb.SurfaceVY != -15 || rb.SurfaceAngularVel != 0.5 || !rb.OneWay || !b.OneWay {
			t.Fatalf("pooled body2d/collider2d fields dropped: rb={Bullet:%v SVX:%v SVY:%v SAng:%v OneWay:%v} b.OneWay=%v",
				rb.Bullet, rb.SurfaceVX, rb.SurfaceVY, rb.SurfaceAngularVel, rb.OneWay, b.OneWay)
		}
		wellID := inst1.Prefix + "/well"
		tr := ps.Triggers2D[wellID]
		if tr == nil {
			t.Fatalf("pooled trigger %q missing", wellID)
		}
		if tr.Area.Priority != 4 || tr.Area.GravityMode != physics.AreaOverrideReplace || !tr.Area.PointGravity ||
			tr.Area.GravityStrength != 300 || tr.Area.GravityFalloff != physics.GravityFalloffLinear ||
			tr.Area.LinearDampingMode != physics.AreaOverrideReplace || tr.Area.LinearDamping != 3 ||
			tr.Area.FluidDensity != 2 || tr.Area.FluidLinearDrag != 1.5 || tr.Area.FluidVelX != 25 {
			t.Fatalf("pooled trigger2d AreaSettings mismatch: %+v", tr.Area)
		}
		// Local (10, 5) rotated +pi/2 around (100, 200) -> (100 - 5, 200 + 10) = (95, 210).
		if !(math.Abs(float64(tr.Area.GravityPointX-95)) <= 1e-3) || !(math.Abs(float64(tr.Area.GravityPointY-210)) <= 1e-3) {
			t.Fatalf("Spawn 1 rotated GravityPoint = (%v, %v), want (95, 210)", tr.Area.GravityPointX, tr.Area.GravityPointY)
		}

		// Recycle slot and re-spawn at (300, 400); verify GravityPointX/Y recomputes cleanly.
		if !pool.Free(inst1) {
			t.Fatal("pool.Free(inst1) returned false")
		}
		inst2, err := pool.Spawn(300, 400)
		if err != nil {
			t.Fatalf("Spawn 2: %v", err)
		}
		tr2 := ps.Triggers2D[inst2.Prefix+"/well"]
		// Local (10, 5) rotated +pi/2 around (300, 400) -> (295, 410), UnitDistance = 50.
		if !(math.Abs(float64(tr2.Area.GravityPointX-295)) <= 1e-3) || !(math.Abs(float64(tr2.Area.GravityPointY-410)) <= 1e-3) {
			t.Fatalf("Spawn 2 GravityPoint = (%v, %v), want (295, 410)", tr2.Area.GravityPointX, tr2.Area.GravityPointY)
		}
		if !(math.Abs(float64(tr2.Area.GravityUnitDistance-50)) <= 1e-3) {
			t.Fatalf("Spawn 2 GravityUnitDistance = %v, want 50", tr2.Area.GravityUnitDistance)
		}
		if !pool.Free(inst2) {
			t.Fatal("pool.Free(inst2) returned false")
		}
	})

	t.Run("joint2d in InstancePool returns explicit error", func(t *testing.T) {
		prefabWithJoint := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{ID: "a", Components: map[string]any{"body2d": map[string]any{"version": 1, "kind": "static"}, "collider2d": map[string]any{"version": 1, "shape": "box"}}},
					{ID: "b", X: 20, Components: map[string]any{"body2d": map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}, "collider2d": map[string]any{"version": 1, "shape": "box"}}},
					{ID: "pin", Components: map[string]any{"joint2d": map[string]any{"version": 1, "kind": "revolute", "bodyA": "a", "bodyB": "b"}}},
				},
			}},
		}
		_, err := built.NewInstancePool(prefabWithJoint, nil, sceneformat.InstanceOptions{Layer: "actors"})
		if err == nil {
			t.Fatal("NewInstancePool succeeded for prefab containing joint2d, want explicit error")
		}
		var ce *sceneformat.ComponentError
		if !errors.As(err, &ce) || ce.Component != sceneformat.Joint2DComponentName {
			t.Fatalf("error = %T (%v), want *ComponentError for joint2d", err, err)
		}
	})
}
