package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const propStep = time.Second / 60

func TestJoint3DHingeWithoutBodyBAnchorsToWorld(t *testing.T) {
	_, ps := buildPhysicsFromYAML(t, `version: 2
name: World hinge
layers:
  - name: world
    space: world
    objects:
      - id: door
        x: 1.5
        "y": 1
        components:
          body3d: { version: 1, kind: dynamic, mass: 10, vz: -2 }
          collider3d: { version: 1, shape: box, width: 1, height: 2, depth: 0.05 }
      - id: hinge
        x: 1
        "y": 1
        components:
          joint3d: { version: 1, kind: hinge, bodyA: door, axisY: 1 }
`, nil)
	j, ok := ps.Joints3D["hinge"].(*physics3d.HingeJoint)
	if !ok {
		t.Fatalf("Joints3D[hinge] = %T, want *physics3d.HingeJoint", ps.Joints3D["hinge"])
	}
	if j.BodyA != ps.Bodies3D["door"] || j.BodyB != nil {
		t.Fatalf("hinge bodies = %p, %p; want the door and the world (nil)", j.BodyA, j.BodyB)
	}
	door := ps.Bodies3D["door"]
	for range 120 {
		ps.Step(propStep)
	}
	// The door hangs from the world-fixed axis x=1, z=0 instead of falling, and swings about it.
	assertFloat32Near(t, "door.Pos.Y", door.Pos.Y, 1, 0.05)
	radius := float32(math.Hypot(float64(door.Pos.X-1), float64(door.Pos.Z)))
	assertFloat32Near(t, "door distance from the hinge axis", radius, 0.5, 0.05)
	if a := j.Angle(); !(math.Abs(float64(a)) >= 0.5) {
		t.Fatalf("hinge angle = %v, want the door to swing about its world axis", a)
	}
}

// swingThroughFrame swings a door on a hinge anchored to a static trimesh frame and returns the largest hinge angle it reaches. The frame is a 2 m box whose side face x=1 lies 0.05 m from the hinge, so past a quarter turn the door would enter it.
func swingThroughFrame(t *testing.T, collideConnected bool) (float32, *sceneformat.BuiltScene, *sceneformat.PhysicsScene) {
	t.Helper()
	crate := makeTestGLTFBox(math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
	resolver := sceneformat.FSAssets{FS: fstest.MapFS{"models/frame.gltf": &fstest.MapFile{Data: crate}}}
	doc := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "frame",
					Model: "models/frame.gltf",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
					},
				},
				{
					ID: "door", X: 1.6, Y: 0.5,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "angularDamping": 0.0, "linearDamping": 0.0, "vz": 2.0},
						"collider3d": map[string]any{"version": 1, "shape": "box", "width": 1.0, "height": 0.5, "depth": 0.05},
					},
				},
				{
					ID: "hinge", X: 1.05, Y: 0.5,
					Components: map[string]any{
						"joint3d": map[string]any{"version": 1, "kind": "hinge", "bodyA": "door", "bodyB": "frame", "axisY": 1.0, "collideConnected": collideConnected},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if ps.TriMeshes3D["frame"] == nil || ps.Bodies3D["frame"] != nil {
		t.Fatal("frame should be a static trimesh with no body")
	}
	j := ps.Joints3D["hinge"].(*physics3d.HingeJoint)
	if j.BodyB != nil {
		t.Fatal("a hinge to a static trimesh frame should anchor to the world")
	}
	peak := float32(0)
	for range 90 {
		ps.Step(propStep)
		peak = max(peak, float32(math.Abs(float64(j.Angle()))))
	}
	return peak, built, ps
}

func TestJoint3DStaticFrameCollideConnected(t *testing.T) {
	free, _, ps := swingThroughFrame(t, false)
	if !ps.World3D.IsStaticCollisionIgnored(ps.Bodies3D["door"], ps.TriMeshes3D["frame"].ID) {
		t.Fatal("collideConnected false did not disable door-frame collision")
	}
	if !(free >= 2.5) {
		t.Fatalf("door jointed to its frame swung %v rad, want it to pass through the frame (> 2.5)", free)
	}
	blocked, _, ps := swingThroughFrame(t, true)
	if ps.World3D.IsStaticCollisionIgnored(ps.Bodies3D["door"], ps.TriMeshes3D["frame"].ID) {
		t.Fatal("collideConnected true disabled door-frame collision")
	}
	if !(blocked <= 2) {
		t.Fatalf("door colliding with its frame swung %v rad, want the frame to stop it near a quarter turn", blocked)
	}

	// Removing the joint object restores the collision.
	_, built, ps := swingThroughFrame(t, false)
	door, frame := ps.Bodies3D["door"], ps.TriMeshes3D["frame"]
	if !built.Free("hinge") {
		t.Fatal("Free(hinge) = false")
	}
	if ps.World3D.IsStaticCollisionIgnored(door, frame.ID) {
		t.Fatal("removing the joint kept the door-frame collision disabled")
	}
}

func TestJoint3DWorldAnchorValidation(t *testing.T) {
	tests := []struct {
		name, joint, wantField, wantSubstr string
	}{
		{"gear needs bodyB", "{ version: 1, kind: gear, bodyA: a }", "bodyB", "bodyB is required for a gear joint"},
		{"pulley needs bodyB", "{ version: 1, kind: pulley, bodyA: a }", "bodyB", "bodyB is required for a pulley joint"},
		{"static bodyA to world", "{ version: 1, kind: hinge, bodyA: wall }", "bodyA", "must be dynamic when the joint anchors to the world"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(`version: 2
name: World anchor
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: wall
        x: 3
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: j
        components:
          joint3d: ` + tc.joint + `
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Field != tc.wantField || !strings.Contains(ce.Msg, tc.wantSubstr) {
				t.Fatalf("BuildPhysics error = %v, want field %q containing %q", err, tc.wantField, tc.wantSubstr)
			}
		})
	}
}

// tipBox tips a 0.6 x 2 x 0.6 box 45 degrees onto one bottom edge and returns the world up component of its local +Y axis after 3 s.
func tipBox(t *testing.T, body string) float32 {
	t.Helper()
	_, ps := buildPhysicsFromYAML(t, `version: 2
name: Tipped box
layers:
  - name: world
    space: world
    objects:
      - id: ground
        "y": -0.5
        components:
          body3d: { version: 1, kind: static, friction: 0.8 }
          collider3d: { version: 1, shape: box, width: 20, height: 1, depth: 20 }
      - id: box
        "y": 0.93
        rotZ: -0.7853982
        components:
          body3d: `+body+`
          collider3d: { version: 1, shape: box, width: 0.6, height: 2, depth: 0.6 }
`, nil)
	b := ps.Bodies3D["box"]
	for range 180 {
		ps.Step(propStep)
	}
	return b.Rot.RotateVec(physics3d.Vec3{Y: 1}).Y
}

func TestBody3DCenterOfMassRightsTippedBox(t *testing.T) {
	if up := tipBox(t, "{ version: 1, kind: dynamic, mass: 5, friction: 0.8, centerOfMass: [0, -0.9, 0] }"); !(up >= 0.95) {
		t.Fatalf("box with a low centre of mass ends with up.y = %v, want it to right itself", up)
	}
	if up := tipBox(t, "{ version: 1, kind: dynamic, mass: 5, friction: 0.8 }"); !(up <= 0.3) {
		t.Fatalf("box with the default centre of mass ends with up.y = %v, want it to fall over", up)
	}
}

func TestBody3DMassPropertyFields(t *testing.T) {
	_, ps := buildPhysicsFromYAML(t, `version: 2
name: Mass properties
layers:
  - name: world
    space: world
    objects:
      - id: hammer
        scaleY: 2
        components:
          body3d: { version: 1, kind: dynamic, mass: 2, gravityScale: 0, centerOfMass: [0.1, 0.25, 0], inertia: [1, 2, 4] }
          collider3d: { version: 1, shape: box }
      - id: turned
        x: 5
        components:
          body3d: { version: 1, kind: dynamic, mass: 2, gravityScale: 0, inertia: [1, 2, 4], inertiaRotation: [0, 0, 1.5707964] }
          collider3d: { version: 1, shape: box }
`, nil)
	h := ps.Bodies3D["hammer"]
	assertVec3Near(t, "hammer.CenterOfMass", h.CenterOfMass, physics3d.Vec3{X: 0.1, Y: 0.5}, 1e-5)
	inv := h.InvInertiaTensor
	assertFloat32Near(t, "hammer inverse inertia XX", inv.XX, 1, 1e-5)
	assertFloat32Near(t, "hammer inverse inertia YY", inv.YY, 0.5, 1e-5)
	assertFloat32Near(t, "hammer inverse inertia ZZ", inv.ZZ, 0.25, 1e-5)
	// A quarter turn about Z swaps the X and Y principal axes.
	tr := ps.Bodies3D["turned"].InvInertiaTensor
	assertFloat32Near(t, "turned inverse inertia XX", tr.XX, 0.5, 1e-4)
	assertFloat32Near(t, "turned inverse inertia YY", tr.YY, 1, 1e-4)
	assertFloat32Near(t, "turned inverse inertia ZZ", tr.ZZ, 0.25, 1e-4)
	assertFloat32Near(t, "turned inverse inertia XY", tr.XY, 0, 1e-4)
}

// TestBody3DMassPropertyEditorDefaults builds a body3d whose mass fields hold the [0, 0, 0] defaults the editor's Add Component writes: it must build and keep the centre of mass and inertia derived from its colliders.
func TestBody3DMassPropertyEditorDefaults(t *testing.T) {
	_, ps := buildPhysicsFromYAML(t, `version: 2
name: Editor defaults
layers:
  - name: world
    space: world
    objects:
      - id: derived
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: box, offsetY: 0.5 }
      - id: defaults
        x: 5
        components:
          body3d: { version: 1, kind: dynamic, mass: 2, centerOfMass: [0, 0, 0], inertia: [0, 0, 0], inertiaRotation: [0, 0, 0] }
          collider3d: { version: 1, shape: box, offsetY: 0.5 }
`, nil)
	want, got := ps.Bodies3D["derived"], ps.Bodies3D["defaults"]
	if got.CenterOfMass != want.CenterOfMass || got.InvInertiaTensor != want.InvInertiaTensor || got.InvInertia != want.InvInertia {
		t.Fatalf("body with zero mass fields: centre %v inverse inertia %v/%v, want the derived %v %v/%v", got.CenterOfMass, got.InvInertiaTensor, got.InvInertia, want.CenterOfMass, want.InvInertiaTensor, want.InvInertia)
	}
}

func TestBody3DMassPropertyValidation(t *testing.T) {
	for _, tc := range []struct{ body, field, substr string }{
		{"{ version: 1, kind: dynamic, inertia: [1, 0, 1] }", "inertia", "must be > 0"},
		{"{ version: 1, kind: dynamic, inertiaRotation: [0, 1, 0] }", "inertiaRotation", "needs inertia"},
		{"{ version: 1, kind: dynamic, centerOfMass: [0, 1e39, 0] }", "centerOfMass", "must be finite"},
	} {
		doc, err := sceneformat.Parse([]byte(`version: 2
name: Bad mass
layers:
  - name: world
    space: world
    objects:
      - id: b
        components:
          body3d: ` + tc.body + `
          collider3d: { version: 1, shape: box }
`))
		if err != nil {
			t.Fatal(err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = sceneformat.BuildPhysics(built, nil, nil)
		var ce *sceneformat.ComponentError
		if !errors.As(err, &ce) || ce.Component != sceneformat.Body3DComponentName || ce.Field != tc.field || !strings.Contains(ce.Msg, tc.substr) {
			t.Fatalf("body3d %s: error = %v, want field %q containing %q", tc.body, err, tc.field, tc.substr)
		}
	}
}

func TestPhysicsMaterialFrictionCombineMinInScene(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/rubber.physics.yaml": &fstest.MapFile{Data: []byte("type: physicsMaterial\nversion: 1\nfriction: 1\nstaticFriction: 1.2\n")},
		"materials/ice.physics.yaml":    &fstest.MapFile{Data: []byte("type: physicsMaterial\nversion: 1\nfriction: 0.1\nfrictionCombine: min\nrestitutionCombine: min\n")},
		"models/frame.gltf":             &fstest.MapFile{Data: makeTestGLTFBox(math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})},
	}
	resolver := physics3DTestResolver{FSAssets: sceneformat.FSAssets{FS: fsys}, lib: resource.NewLibrary(fsys)}
	doc, err := sceneformat.Parse([]byte(`version: 2
name: Ice on rubber
layers:
  - name: world
    space: world
    objects:
      - id: ground
        "y": -0.5
        components:
          body3d: { version: 1, kind: static, material: materials/rubber.physics.yaml }
          collider3d: { version: 1, shape: box, width: 40, height: 1, depth: 4 }
      - id: puck
        x: -15
        "y": 0.5
        components:
          body3d: { version: 1, kind: dynamic, mass: 1, vx: 4, lockRotation: true, linearDamping: 0, material: materials/ice.physics.yaml }
          collider3d: { version: 1, shape: box }
      - id: ramp
        x: 30
        model: models/frame.gltf
        components:
          body3d: { version: 1, kind: static, material: materials/ice.physics.yaml }
          collider3d: { version: 1, shape: trimesh }
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if g := ps.Bodies3D["ground"]; g.StaticFriction != 1.2 {
		t.Fatalf("ground static friction = %v, want 1.2 from its material", g.StaticFriction)
	}
	if tm := ps.TriMeshes3D["ramp"]; tm.FrictionCombine != physics3d.CombineMin || tm.RestitutionCombine != physics3d.CombineMin || tm.Friction != 0.1 {
		t.Fatalf("trimesh surface = friction %v combine %v/%v, want the ice material", tm.Friction, tm.FrictionCombine, tm.RestitutionCombine)
	}
	puck := ps.Bodies3D["puck"]
	for range 600 {
		ps.Step(propStep)
	}
	// Ice on rubber with frictionCombine min slides with mu 0.1: 4^2 / (2 * 0.1 * 9.81) ~ 8.2 m, where the default geometric mean (~0.32) would stop it within about 2.6 m.
	slid := puck.Pos.X + 15
	if want := float32(16 / (2 * 0.1 * 9.81)); !(math.Abs(float64(slid-want)) <= 0.15*float64(want)) {
		t.Fatalf("ice puck slid %v m on rubber, want about %v m", slid, want)
	}
}

// TestModelColliderNodesKeepMaterialCombineModes covers model collider nodes that only name a surface: collider extras cannot set static friction or combine modes, so each node's material takes them from the body's physics material.
func TestModelColliderNodesKeepMaterialCombineModes(t *testing.T) {
	for _, suffix := range []string{"boxcolonly", "colonly"} {
		t.Run(suffix, func(t *testing.T) {
			fsys := fstest.MapFS{
				"models/road.gltf":           &fstest.MapFile{Data: roadGLTF(suffix, `{"collider": {"surface": %[2]q}}`)},
				"materials/ice.physics.yaml": &fstest.MapFile{Data: []byte("type: physicsMaterial\nversion: 1\nfriction: 0.1\nstaticFriction: 0.4\nfrictionCombine: min\nrestitutionCombine: max\n")},
			}
			resolver := physics3DTestResolver{FSAssets: sceneformat.FSAssets{FS: fsys}, lib: resource.NewLibrary(fsys)}
			ps := buildModelCollidersScene(t, resolver, sceneformat.ObjectDoc{
				ID: "road", Model: "models/road.gltf",
				Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "static", "material": "materials/ice.physics.yaml"}},
			})
			var mats []*physics3d.PhysicsMaterial
			if tm := ps.TriMeshes3D["road"]; tm != nil {
				mats = append(mats, tm.Materials...)
			}
			if b := ps.Bodies3D["road"]; b != nil {
				for i := range b.Shape.Children {
					mats = append(mats, b.ChildMaterial(i))
				}
			}
			named := 0
			for _, m := range mats {
				if m == nil {
					continue
				}
				named++
				if m.Friction != 0.1 || m.StaticFriction != 0.4 || m.FrictionCombine != physics3d.CombineMin || m.RestitutionCombine != physics3d.CombineMax {
					t.Fatalf("node material %q = %+v, want the body material's friction 0.1, static friction 0.4 and min/max combine modes", m.Name, *m)
				}
			}
			if named != 2 {
				t.Fatalf("found %d node materials, want the ice and gravel nodes'", named)
			}
		})
	}
}
