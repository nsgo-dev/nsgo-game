package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const issue3263ReproSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 8
        y: 3
        rotX: -0.35
        camera:
          fov: 50
          current: true
      - id: sun
        rotX: -0.8
        rotY: 0.6
        light:
          kind: directional
          shadows: true
      - id: floor
        mesh: box
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        components:
          body3d:
            kind: static
          collider3d:
            shape: box
            width: 1
            height: 1
            depth: 1
      - id: crate
        mesh: box
        y: 4
        rotZ: 0.4
        components:
          body3d:
            kind: dynamic
            mass: 2
          collider3d:
            shape: box
            width: 1
            height: 1
            depth: 1
`

func makeFlatHeightmapPNG(t testing.TB, w, h int, gray uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: gray})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

type nodePoseBits struct {
	pos   [3]uint32
	rot   [4]uint32
	scale [3]uint32
	doc   [6]uint32
}

func capturePoseBits(n *scene3d.Node, doc *sceneformat.ObjectDoc) nodePoseBits {
	var out nodePoseBits
	out.pos = [3]uint32{math.Float32bits(n.Local.Pos.X), math.Float32bits(n.Local.Pos.Y), math.Float32bits(n.Local.Pos.Z)}
	out.rot = [4]uint32{math.Float32bits(n.Local.Rot.X), math.Float32bits(n.Local.Rot.Y), math.Float32bits(n.Local.Rot.Z), math.Float32bits(n.Local.Rot.W)}
	out.scale = [3]uint32{math.Float32bits(n.Local.Scale.X), math.Float32bits(n.Local.Scale.Y), math.Float32bits(n.Local.Scale.Z)}
	if doc != nil {
		out.doc = [6]uint32{
			math.Float32bits(doc.X), math.Float32bits(doc.Y), math.Float32bits(doc.PosZ),
			math.Float32bits(doc.RotX), math.Float32bits(doc.RotY), math.Float32bits(doc.RotZ),
		}
	}
	return out
}

func TestBuildPhysicsAllBodyKindsShapesLayersAndMaterials(t *testing.T) {
	gameYAML := []byte(`version: 1
id: dev.example.physics3dtest
name: Physics3DTest
appVersion: 0.1.0
window:
  width: 960
  height: 540
physics:
  gravity3D: {x: 0, y: -12, z: 0}
  solverIterations3D: 12
  layers:
    - name: world
      bit: 0
    - name: solid
      bit: 1
    - name: ghost
      bit: 2
    - name: sensor
      bit: 3
`)
	proj, err := project.Parse(gameYAML)
	if err != nil {
		t.Fatalf("project.Parse: %v", err)
	}
	settings := proj.PhysicsSettings()
	if settings == nil || settings.Layers == nil {
		t.Fatal("expected non-nil PhysicsSettings with Layers")
	}

	fsys := fstest.MapFS{
		"models/crate.glb": &fstest.MapFile{Data: crateGLB(t)},
		"materials/bouncy.physics.yaml": &fstest.MapFile{Data: []byte(`type: physicsMaterial
version: 1
friction: 0.2
restitution: 0.85
linearDamping: 0.02
angularDamping: 0.03
`)},
		"worlds/flat.png": &fstest.MapFile{Data: makeFlatHeightmapPNG(t, 5, 5, 128)},
		"worlds/flat.terrain.yaml": &fstest.MapFile{Data: []byte(`version: 1
name: Flat
heightmap: worlds/flat.png
cellSize: 4
heightScale: 2
origin: [-8, 0, -8]
layers:
  - name: ground
`)},
	}

	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor_box
        mesh: box
        y: -0.5
        scaleX: 20
        scaleY: 1
        scaleZ: 20
        components:
          body3d:
            kind: static
            layer: world
            mask: [solid]
          collider3d:
            shape: box
            width: 1
            height: 1
            depth: 1
      - id: dyn_sphere
        mesh: sphere
        x: 0
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1.5
            layer: solid
            mask: [world, solid, sensor]
            physicsMaterial: materials/bouncy.physics.yaml
          collider3d:
            shape: sphere
            radius: 0.5
      - id: ghost_box
        mesh: box
        x: 3
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: ghost
            mask: [ghost]
          collider3d:
            shape: box
      - id: cap_body
        mesh: capsule
        x: -3
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: solid
          collider3d:
            shape: capsule
            radius: 0.4
            height: 1.8
      - id: cyl_body
        mesh: cylinder
        x: -6
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: solid
          collider3d:
            shape: cylinder
            radius: 0.5
            height: 1.2
      - id: convex_crate
        model: models/crate.glb
        x: 6
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 2
            layer: solid
          collider3d:
            shape: convex
      - id: trimesh_platform
        model: models/crate.glb
        x: 25
        y: 0
        scaleX: 4
        scaleY: 1
        scaleZ: 4
        components:
          body3d:
            kind: static
            layer: world
          collider3d:
            shape: trimesh
      - id: trimesh_ball
        mesh: sphere
        x: 25
        y: 2.5
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: solid
          collider3d:
            shape: sphere
            radius: 0.5
      - id: terrain_ground
        terrain: worlds/flat.terrain.yaml
        x: 60
        y: 0
        components:
          body3d:
            kind: static
            layer: world
          collider3d:
            shape: heightfield
      - id: terrain_ball
        mesh: sphere
        x: 60
        y: 4
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: solid
          collider3d:
            shape: sphere
            radius: 0.5
      - id: kin_mover
        mesh: box
        x: 0
        y: 10
        components:
          body3d:
            kind: kinematic
            vx: 3
          collider3d:
            shape: box
      - id: body_trigger
        x: 0
        y: 0.5
        components:
          body3d:
            kind: trigger
            layer: sensor
            mask: [solid]
          collider3d:
            shape: box
            width: 3
            height: 2
            depth: 3
      - id: area_trigger
        x: 0
        y: 1.5
        components:
          trigger3d:
            shape: sphere
            radius: 2
            layer: sensor
            mask: [solid]
            areaPriority: 5
            gravityMode: replace
            gravityY: -2
`

	// Test both with nil resolver (reusing scenemodel.Assets retained on Built) and with explicit *project.Resolver.
	for _, tc := range []struct {
		name         string
		passResolver bool
	}{
		{name: "retained_scenemodel_assets", passResolver: false},
		{name: "explicit_project_resolver", passResolver: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{PhysicsLayers: settings.Layers})
			if err != nil {
				t.Fatalf("ParseWith: %v", err)
			}
			assets := scenemodel.NewAssets(fsys)
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("scenemodel.Build: %v", err)
			}
			var res sceneformat.AssetResolver
			if tc.passResolver {
				res = project.NewResolver(fsys)
			}
			phys, err := scenemodel.BuildPhysics(built, settings, res)
			if err != nil {
				t.Fatalf("scenemodel.BuildPhysics: %v", err)
			}

			// Verify game.yaml gravity and solver iterations were applied.
			if phys.World.Gravity != (physics3d.Vec3{Y: -12}) {
				t.Fatalf("World.Gravity = %v, want {0 -12 0}", phys.World.Gravity)
			}
			if phys.World.SolverIterations != 12 {
				t.Fatalf("World.SolverIterations = %d, want 12", phys.World.SolverIterations)
			}

			// Verify shapes, bodies, triggers, materials, trimesh, and heightfield.
			if got := phys.Bodies["dyn_sphere"]; got == nil || got.Shape.Kind != physics3d.ShapeSphere || got.Restitution != 0.85 || got.Friction != 0.2 {
				t.Fatalf("dyn_sphere body = %+v, want sphere with bouncy material", got)
			}
			if got := phys.Bodies["cap_body"]; got == nil || got.Shape.Kind != physics3d.ShapeCapsule {
				t.Fatalf("cap_body = %+v, want capsule", got)
			}
			if got := phys.Bodies["cyl_body"]; got == nil || got.Shape.Kind != physics3d.ShapeCylinder {
				t.Fatalf("cyl_body = %+v, want cylinder", got)
			}
			if got := phys.Bodies["convex_crate"]; got == nil || got.Shape.Kind != physics3d.ShapeConvexHull {
				t.Fatalf("convex_crate = %+v, want convex hull", got)
			}
			if got := phys.Bodies["kin_mover"]; got == nil || !got.Kinematic {
				t.Fatalf("kin_mover = %+v, want kinematic", got)
			}
			if got := phys.Bodies["body_trigger"]; got == nil || !got.IsTrigger {
				t.Fatalf("body_trigger = %+v, want trigger", got)
			}
			if got := phys.Bodies["area_trigger"]; got == nil || !got.IsTrigger || got.Area.Priority != 5 || got.Area.GravityMode != physics3d.AreaOverrideReplace {
				t.Fatalf("area_trigger = %+v, want area trigger with priority 5 and replace gravity", got)
			}
			if phys.TriMeshes["trimesh_platform"] == nil {
				t.Fatal("missing trimesh_platform in Physics.TriMeshes")
			}
			if phys.Heightfields["terrain_ground"] == nil {
				t.Fatal("missing terrain_ground in Physics.Heightfields")
			}

			// Step 2 seconds and verify collisions, layer filtering, trimesh, heightfield, and trigger overlaps.
			var sawTriggerEnter bool
			for range 120 {
				phys.Step(scenemodel.DefaultPhysicsStep)
				for _, ev := range phys.World.ContactEvents() {
					if ev.IsTrigger && ev.Kind == physics3d.ContactEnter {
						sawTriggerEnter = true
					}
				}
			}

			if !sawTriggerEnter {
				t.Fatal("expected trigger contact enter event when dyn_sphere fell into triggers")
			}
			// dyn_sphere collides with floor_box (top at y=0), so it stays above y=0.
			if y := built.Objects["dyn_sphere"].Local.Pos.Y; !(y >= 0.3) || !(y <= 3.0) {
				t.Fatalf("dyn_sphere Y = %v, want resting/bouncing above floor y=0", y)
			}
			// ghost_box is on layer ghost (mask [ghost]), so it falls right through floor_box.
			if y := built.Objects["ghost_box"].Local.Pos.Y; !(y <= -5.0) {
				t.Fatalf("ghost_box Y = %v, want fallen through world floor", y)
			}
			// trimesh_ball lands on trimesh_platform (crate top at y=0.5).
			if y := built.Objects["trimesh_ball"].Local.Pos.Y; !(y >= 0.8) || !(y <= 1.3) {
				t.Fatalf("trimesh_ball Y = %v, want resting on trimesh_platform (~1.0)", y)
			}
			// terrain_ball lands on flat heightfield (height = 128/255 * 2 ~= 1.004, ball radius 0.5 -> y ~= 1.504).
			if y := built.Objects["terrain_ball"].Local.Pos.Y; !(y >= 1.3) || !(y <= 1.8) {
				t.Fatalf("terrain_ball Y = %v, want resting on terrain heightfield (~1.5)", y)
			}
			// kin_mover advanced by vx=3 over 2s -> x ~= 6.
			if x := built.Objects["kin_mover"].Local.Pos.X; !(math.Abs(float64(x-6.0)) <= 0.1) {
				t.Fatalf("kin_mover X = %v, want ~6.0", x)
			}
		})
	}
}

func TestBuildPhysicsCSGRampRollsSphereToExpectedSide(t *testing.T) {
	// A CSG ramp tilted down toward +X (rotZ = -0.35) with collision: true.
	// A dynamic sphere dropped above the high (-X) end must land on the ramp, roll down toward +X, and leave off the +X edge.
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: ramp
        rotZ: -0.35
        csg:
          shape: box
          size: [4, 0.3, 2]
          collision: true
      - id: ball
        mesh: sphere
        x: -1.0
        y: 1.5
        components:
          body3d:
            kind: dynamic
            mass: 1
            friction: 0.4
          collider3d:
            shape: sphere
            radius: 0.35
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.CSGColliders["ramp"] == nil {
		t.Fatal("expected CSGColliders[\"ramp\"] from Build")
	}
	origCSGID := built.CSGColliders["ramp"].ID

	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if built.CSGColliders["ramp"].ID != origCSGID {
		t.Fatalf("BuildPhysics mutated Built.CSGColliders[\"ramp\"].ID from %d to %d", origCSGID, built.CSGColliders["ramp"].ID)
	}
	if phys.TriMeshes["ramp"] == nil {
		t.Fatal("expected ramp CSG collider registered in Physics.TriMeshes")
	}

	if err := phys.SeekTo(2500 * time.Millisecond); err != nil {
		t.Fatalf("SeekTo: %v", err)
	}
	pos := built.Objects["ball"].Local.Pos
	if !(pos.X > 2.0) {
		t.Fatalf("sphere pos = %v after 2.5s on CSG ramp, want X > 2.0 (rolled off the +X side)", pos)
	}
	if !(math.Abs(float64(pos.Z)) <= 0.5) {
		t.Fatalf("sphere Z = %v, want close to 0 while rolling straight down ramp", pos.Z)
	}

	// Verify CSG collisionLayer / collisionMask are preserved when adding CSG colliders.
	layerSceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: ramp
        csg:
          shape: box
          size: [6, 0.4, 6]
          collision: true
          collisionLayer: 1
          collisionMask: 2
      - id: blocked_ball
        mesh: sphere
        x: -1
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: matching
            mask: [rampLayer]
          collider3d:
            shape: sphere
            radius: 0.4
      - id: ghost_ball
        mesh: sphere
        x: 1
        y: 2
        components:
          body3d:
            kind: dynamic
            mass: 1
            layer: other
            mask: [other]
          collider3d:
            shape: sphere
            radius: 0.4
`
	layers := sceneformat.MustPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "rampLayer", Bit: 0},
		{Name: "matching", Bit: 1},
		{Name: "other", Bit: 2},
	})
	doc2, err := sceneformat.ParseWith([]byte(layerSceneYAML), sceneformat.ParseOptions{PhysicsLayers: layers})
	if err != nil {
		t.Fatalf("ParseWith layer scene: %v", err)
	}
	built2, err := scenemodel.Build(doc2, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build layer scene: %v", err)
	}
	phys2, err := scenemodel.BuildPhysics(built2, &sceneformat.PhysicsSettings{Layers: layers}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics layer scene: %v", err)
	}
	if err := phys2.SeekTo(1500 * time.Millisecond); err != nil {
		t.Fatalf("SeekTo layer scene: %v", err)
	}
	if y := built2.Objects["blocked_ball"].Local.Pos.Y; !(y >= 0.3) || !(y <= 1.0) {
		t.Fatalf("blocked_ball Y = %v, want resting on CSG ramp (~0.6)", y)
	}
	if y := built2.Objects["ghost_ball"].Local.Pos.Y; !(y <= -2.0) {
		t.Fatalf("ghost_ball Y = %v, want passed through CSG ramp due to collisionMask", y)
	}
}

func TestBuildPhysicsStepSyncsDynamicKinematicAndParentedNodes(t *testing.T) {
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 40
        scaleY: 1
        scaleZ: 40
        components:
          body3d:
            kind: static
          collider3d:
            shape: box
      - id: rig
        x: 4
        y: 1
        posZ: -2
        rotY: 0.5
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        children:
          - id: child_box
            mesh: box
            x: 0.5
            y: 2.5
            rotZ: 0.3
            components:
              body3d:
                kind: dynamic
                mass: 2
              collider3d:
                shape: box
          - id: child_kin
            mesh: box
            x: -1
            y: 4
            components:
              body3d:
                kind: kinematic
                vx: 4
              collider3d:
                shape: box
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	floorInit := built.Objects["floor"].Local
	for range 60 {
		phys.Step(scenemodel.DefaultPhysicsStep)
	}

	// Static floor must remain untouched.
	if built.Objects["floor"].Local != floorInit {
		t.Fatalf("static floor moved: got %+v, want %+v", built.Objects["floor"].Local, floorInit)
	}

	// Dynamic and kinematic children must match their bodies in world space and match their ObjectDocs in local space.
	for _, id := range []string{"child_box", "child_kin"} {
		node := built.Objects[id]
		body := phys.Bodies[id]
		objDoc := node.UserData.(*sceneformat.ObjectDoc)

		wt := node.WorldTransform()
		bodyPos := math3d.Vec3{X: body.Pos.X, Y: body.Pos.Y, Z: body.Pos.Z}
		if !(wt.Pos.Sub(bodyPos).Len() <= 1e-4) {
			t.Fatalf("%s world pos = %v, body.Pos = %v", id, wt.Pos, bodyPos)
		}
		bodyRot := math3d.Quat{X: body.Rot.X, Y: body.Rot.Y, Z: body.Rot.Z, W: body.Rot.W}.Norm()
		dot := math.Abs(float64(wt.Rot.X*bodyRot.X + wt.Rot.Y*bodyRot.Y + wt.Rot.Z*bodyRot.Z + wt.Rot.W*bodyRot.W))
		if !(dot >= 0.9999) {
			t.Fatalf("%s world rot = %v, body.Rot = %v (|dot|=%v)", id, wt.Rot, bodyRot, dot)
		}
		if node.Local.Scale != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
			t.Fatalf("%s local scale changed to %v, want {1 1 1}", id, node.Local.Scale)
		}
		docLocal := sceneformat.ObjectLocalTransform3D(objDoc)
		if docLocal.Pos != node.Local.Pos {
			t.Fatalf("%s ObjectDoc pos = %v, node.Local.Pos = %v", id, docLocal.Pos, node.Local.Pos)
		}
		docDot := math.Abs(float64(docLocal.Rot.X*node.Local.Rot.X + docLocal.Rot.Y*node.Local.Rot.Y + docLocal.Rot.Z*node.Local.Rot.Z + docLocal.Rot.W*node.Local.Rot.W))
		if !(docDot >= 0.9999) {
			t.Fatalf("%s ObjectDoc rot = %v, node.Local.Rot = %v (|dot|=%v)", id, docLocal.Rot, node.Local.Rot, docDot)
		}
	}
	// Verify child_box actually fell and child_kin moved in world +X.
	if !(built.Objects["child_box"].WorldTransform().Pos.Y < 5.5) {
		t.Fatalf("child_box did not fall: world Y = %v", built.Objects["child_box"].WorldTransform().Pos.Y)
	}
	if !(built.Objects["child_kin"].WorldTransform().Pos.X >= 5.0) {
		t.Fatalf("child_kin did not move in +X: world X = %v", built.Objects["child_kin"].WorldTransform().Pos.X)
	}
}

func TestBuildPhysicsSeekToDeterministicOrdersAndMatchesStep(t *testing.T) {
	// Spans 150 frames so it crosses multiple checkpoints (60, 120) and includes a tilted crate landing on a CSG slab and colliding with a second box.
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        csg:
          shape: box
          size: [12, 0.4, 12]
          collision: true
      - id: crate_a
        mesh: box
        y: 3.5
        rotZ: 0.45
        components:
          body3d:
            kind: dynamic
            mass: 2
          collider3d:
            shape: box
      - id: crate_b
        mesh: box
        x: 0.35
        y: 5.0
        rotX: 0.25
        components:
          body3d:
            kind: dynamic
            mass: 1.5
          collider3d:
            shape: box
`
	const (
		dt     = scenemodel.DefaultPhysicsStep
		frames = 150
	)
	tracked := []string{"crate_a", "crate_b"}

	buildOne := func(t *testing.T) (*scenemodel.Built, *scenemodel.Physics) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		phys, err := scenemodel.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		return built, phys
	}

	captureAll := func(built *scenemodel.Built) map[string]nodePoseBits {
		m := make(map[string]nodePoseBits, len(tracked))
		for _, id := range tracked {
			n := built.Objects[id]
			m[id] = capturePoseBits(n, n.UserData.(*sceneformat.ObjectDoc))
		}
		return m
	}

	// 1. Reference: Step forward frame by frame.
	refBuilt, refPhys := buildOne(t)
	want := make([]map[string]nodePoseBits, frames+1)
	want[0] = captureAll(refBuilt)
	for i := 1; i <= frames; i++ {
		refPhys.Step(dt)
		want[i] = captureAll(refBuilt)
	}

	// Verify motion actually happened.
	if want[0]["crate_a"] == want[frames]["crate_a"] {
		t.Fatal("crate_a did not move during reference simulation")
	}

	checkOrder := func(name string, order []int) {
		t.Helper()
		built, phys := buildOne(t)
		for _, frame := range order {
			if err := phys.SeekTo(time.Duration(frame) * dt); err != nil {
				t.Fatalf("%s SeekTo(%d): %v", name, frame, err)
			}
			got := captureAll(built)
			for _, id := range tracked {
				if got[id] != want[frame][id] {
					t.Fatalf("%s frame %d object %q mismatch:\n got  %+v\n want %+v", name, frame, id, got[id], want[frame][id])
				}
			}
		}
	}

	// 2. Forward order 0..N.
	forward := make([]int, frames+1)
	for i := range forward {
		forward[i] = i
	}
	checkOrder("forward", forward)

	// 3. Reverse order N..0.
	reverse := make([]int, frames+1)
	for i := range reverse {
		reverse[i] = frames - i
	}
	checkOrder("reverse", reverse)

	// 4. Random order (with repeated frames and checkpoint boundaries).
	rng := rand.New(rand.NewSource(3263))
	randomOrder := rng.Perm(frames + 1)
	randomOrder = append(randomOrder, 0, 60, 120, 60, 0, frames, 61, 60)
	checkOrder("random", randomOrder)

	// 5. SeekTo recovers cleanly after an off-grid Step call.
	builtOff, physOff := buildOne(t)
	physOff.Step(10 * time.Millisecond)
	if err := physOff.SeekTo(time.Duration(75) * dt); err != nil {
		t.Fatalf("SeekTo after off-grid Step: %v", err)
	}
	got75 := captureAll(builtOff)
	for _, id := range tracked {
		if got75[id] != want[75][id] {
			t.Fatalf("after off-grid Step, frame 75 %q mismatch", id)
		}
	}

	// 6. Custom FixedStep from PhysicsSettings is honored.
	customStep := time.Second / 30
	docC1, _ := sceneformat.Parse([]byte(sceneYAML))
	bC1, _ := scenemodel.Build(docC1, scene3d.NewScene().Root(), nil)
	pC1, err := scenemodel.BuildPhysics(bC1, &sceneformat.PhysicsSettings{FixedStep: customStep}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics custom FixedStep: %v", err)
	}
	for range 30 {
		pC1.Step(customStep)
	}
	wantC := captureAll(bC1)

	docC2, _ := sceneformat.Parse([]byte(sceneYAML))
	bC2, _ := scenemodel.Build(docC2, scene3d.NewScene().Root(), nil)
	pC2, err := scenemodel.BuildPhysics(bC2, &sceneformat.PhysicsSettings{FixedStep: customStep}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics custom FixedStep 2: %v", err)
	}
	if err := pC2.SeekTo(time.Second); err != nil {
		t.Fatalf("SeekTo custom FixedStep: %v", err)
	}
	gotC := captureAll(bC2)
	for _, id := range tracked {
		if gotC[id] != wantC[id] {
			t.Fatalf("custom FixedStep frame 30 %q mismatch", id)
		}
	}
}

func TestBuildPhysicsBeforeStepKinematicPushesDynamicDeterministically(t *testing.T) {
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 30
        scaleY: 1
        scaleZ: 30
        components:
          body3d:
            kind: static
          collider3d:
            shape: box
      - id: paddle
        mesh: box
        x: -2.0
        y: 0.5
        scaleX: 0.4
        scaleY: 1.0
        scaleZ: 2.0
        components:
          body3d:
            kind: kinematic
          collider3d:
            shape: box
      - id: crate
        mesh: box
        x: 0.0
        y: 0.5
        components:
          body3d:
            kind: dynamic
            mass: 1.0
            friction: 0.3
          collider3d:
            shape: box
      - id: spinner
        mesh: box
        x: 0.0
        y: 0.5
        posZ: 5.0
        scaleX: 2.5
        scaleY: 0.6
        scaleZ: 0.3
        components:
          body3d:
            kind: kinematic
          collider3d:
            shape: box
      - id: spun_crate
        mesh: box
        x: 0.9
        y: 0.5
        posZ: 4.3
        components:
          body3d:
            kind: dynamic
            mass: 1.0
          collider3d:
            shape: box
`
	const (
		dt     = scenemodel.DefaultPhysicsStep
		frames = 130
	)
	tracked := []string{"paddle", "crate", "spinner", "spun_crate"}

	attachBeforeStep := func(built *scenemodel.Built, phys *scenemodel.Physics) {
		paddle := built.Objects["paddle"]
		spinner := built.Objects["spinner"]
		phys.BeforeStep = func(at time.Duration) {
			sec := float32(at.Seconds())
			// Sweep paddle from x=-2 to x=+1 over 1s, then hold still at x=+1.
			x := float32(-2.0) + 3.0*min(sec, 1.0)
			paddle.Local.Pos.X = x
			// Rotate spinner around Y over 1s, then hold.
			angle := 1.2 * min(sec, 1.0)
			spinner.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, angle)
		}
	}

	buildOne := func(t *testing.T) (*scenemodel.Built, *scenemodel.Physics) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		phys, err := scenemodel.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		attachBeforeStep(built, phys)
		return built, phys
	}

	captureAll := func(built *scenemodel.Built) map[string]nodePoseBits {
		m := make(map[string]nodePoseBits, len(tracked))
		for _, id := range tracked {
			n := built.Objects[id]
			m[id] = capturePoseBits(n, n.UserData.(*sceneformat.ObjectDoc))
		}
		return m
	}

	// Reference: Step forward frame by frame.
	refBuilt, refPhys := buildOne(t)
	var stepTimes []time.Duration
	origBefore := refPhys.BeforeStep
	refPhys.BeforeStep = func(at time.Duration) {
		stepTimes = append(stepTimes, at)
		origBefore(at)
	}
	want := make([]map[string]nodePoseBits, frames+1)
	want[0] = captureAll(refBuilt)
	for i := 1; i <= frames; i++ {
		refPhys.Step(dt)
		want[i] = captureAll(refBuilt)
	}
	if len(stepTimes) != frames || stepTimes[0] != dt || stepTimes[frames-1] != time.Duration(frames)*dt {
		t.Fatalf("BeforeStep received %d timestamps (first=%v, last=%v), want %d with target times [%v..%v]", len(stepTimes), stepTimes[0], stepTimes[len(stepTimes)-1], frames, dt, time.Duration(frames)*dt)
	}

	// Verify the translating kinematic paddle pushed crate significantly in +X and stopped at x=1.
	if got := refBuilt.Objects["crate"].Local.Pos.X; !(got > 1.5) {
		t.Fatalf("crate X = %v after kinematic paddle sweep, want > 1.5", got)
	}
	if got := refBuilt.Objects["paddle"].Local.Pos.X; !(math.Abs(float64(got-1.0)) <= 1e-4) {
		t.Fatalf("paddle X = %v after hold, want 1.0", got)
	}
	// Verify the rotating kinematic spinner moved spun_crate.
	if spunPos := refBuilt.Objects["spun_crate"].Local.Pos; !(spunPos.Sub(math3d.Vec3{X: 0.9, Y: 0.5, Z: 4.3}).Len() >= 0.2) {
		t.Fatalf("spun_crate barely moved (%v), expected rotating kinematic spinner to push it", spunPos)
	}

	// Verify SeekTo in forward, reverse, and random orders produces bit-identical poses to Step.
	checkOrder := func(name string, order []int) {
		t.Helper()
		built, phys := buildOne(t)
		for _, frame := range order {
			if err := phys.SeekTo(time.Duration(frame) * dt); err != nil {
				t.Fatalf("%s SeekTo(%d): %v", name, frame, err)
			}
			got := captureAll(built)
			for _, id := range tracked {
				if got[id] != want[frame][id] {
					t.Fatalf("%s frame %d object %q mismatch:\n got  %+v\n want %+v", name, frame, id, got[id], want[frame][id])
				}
			}
		}
	}

	fwd := make([]int, frames+1)
	rev := make([]int, frames+1)
	for i := range fwd {
		fwd[i] = i
		rev[i] = frames - i
	}
	checkOrder("forward", fwd)
	checkOrder("reverse", rev)

	rng := rand.New(rand.NewSource(9001))
	rnd := rng.Perm(frames + 1)
	rnd = append(rnd, 120, 60, 0, 61, 121, 60, 0)
	checkOrder("random", rnd)
}

// TestBuildPhysicsReproGoldenRender renders the #3263 repro scene at t=0, 0.5 s, and 3 s using a single scenemodel.Renderer on the software GPU without rebuilding, verifying the crate falls and comes to rest on the floor. UPDATE_GOLDEN=1 rewrites the references.
func TestBuildPhysicsReproGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(issue3263ReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "physics-repro"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})

	renderFrame := func() *image.RGBA {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "physics-repro",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	// t = 0: crate starts in the air at y = 4.
	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0): %v", err)
	}
	y0 := built.Objects["crate"].Local.Pos.Y
	img0 := renderFrame()
	assertReference(t, gametest.GoldenPath("", "physics_repro_t0"), img0)

	// t = 0.5 s: crate is mid-fall.
	if err := phys.SeekTo(500 * time.Millisecond); err != nil {
		t.Fatalf("SeekTo(0.5s): %v", err)
	}
	y05 := built.Objects["crate"].Local.Pos.Y
	img05 := renderFrame()
	assertReference(t, gametest.GoldenPath("", "physics_repro_t05"), img05)

	// t = 3 s: crate has landed and come to rest on top of the floor (top at y = 0.1, crate half-height = 0.5 -> y ~= 0.6).
	if err := phys.SeekTo(3 * time.Second); err != nil {
		t.Fatalf("SeekTo(3s): %v", err)
	}
	y3 := built.Objects["crate"].Local.Pos.Y
	img3 := renderFrame()
	assertReference(t, gametest.GoldenPath("", "physics_repro_t3"), img3)

	if !(y0 > 3.9 && y05 < y0-0.8 && y05 > 1.5 && y3 > 0.5 && y3 < 0.75) {
		t.Fatalf("unexpected crate Y progression: t0=%v, t0.5=%v, t3=%v", y0, y05, y3)
	}
	if bytes.Equal(img0.Pix, img05.Pix) || bytes.Equal(img05.Pix, img3.Pix) || bytes.Equal(img0.Pix, img3.Pix) {
		t.Fatal("rendered frames at t=0, t=0.5s, and t=3s must all differ as the crate falls and lands")
	}

	// Seeking back to t = 0 must render bit-identical pixels to the initial t = 0 frame.
	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0) replay: %v", err)
	}
	img0Again := renderFrame()
	if !bytes.Equal(img0.Pix, img0Again.Pix) {
		t.Fatal("re-rendering after SeekTo(0) differed from initial t=0 render")
	}
}

func TestBuildPhysicsValidationAndEdgeCases(t *testing.T) {
	if _, err := scenemodel.BuildPhysics(nil, nil, nil); err == nil {
		t.Fatal("BuildPhysics(nil) succeeded, want error")
	}

	doc, err := sceneformat.Parse([]byte(issue3263ReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Reject negative FixedStep, negative SolverIterations3D, and non-finite Gravity3D.
	badSettings := []*sceneformat.PhysicsSettings{
		{FixedStep: -time.Millisecond},
		{SolverIterations3D: -1},
		{HasGravity3D: true, Gravity3D: physics3d.Vec3{Y: float32(math.NaN())}},
		{HasGravity3D: true, Gravity3D: physics3d.Vec3{Y: float32(math.Inf(1))}},
		{HasGravity3D: true, Gravity3D: physics3d.Vec3{X: float32(math.Inf(-1))}},
	}
	for i, s := range badSettings {
		if _, err := scenemodel.BuildPhysics(built, s, nil); err == nil {
			t.Fatalf("badSettings[%d] (%+v) succeeded, want error", i, s)
		}
	}

	// Nil and uninitialized receiver safety.
	var nilPhys *scenemodel.Physics
	nilPhys.Step(scenemodel.DefaultPhysicsStep)
	if err := nilPhys.SeekTo(0); err == nil {
		t.Fatal("(*Physics)(nil).SeekTo(0) succeeded, want error")
	}
	uninitPhys := &scenemodel.Physics{World: physics3d.NewWorld()}
	if err := uninitPhys.SeekTo(0); err == nil {
		t.Fatal("uninitialized Physics.SeekTo(0) succeeded, want error")
	}

	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if err := phys.SeekTo(-time.Millisecond); err == nil {
		t.Fatal("SeekTo(-1ms) succeeded, want error")
	}
	before := built.Objects["crate"].Local
	phys.Step(0)
	phys.Step(-time.Millisecond)
	if built.Objects["crate"].Local != before {
		t.Fatal("non-positive Step mutated crate pose")
	}

	// BuildObject (without layer wrapper) works with BuildPhysics too.
	singleObj := &sceneformat.ObjectDoc{
		ID:   "solo",
		Y:    3,
		Mesh: sceneformat.MeshBox,
		Components: map[string]any{
			"body3d":     map[string]any{"kind": "dynamic", "mass": 1.0},
			"collider3d": map[string]any{"shape": "box"},
		},
	}
	soloBuilt, err := scenemodel.BuildObject(singleObj, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	soloPhys, err := scenemodel.BuildPhysics(soloBuilt, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics on BuildObject: %v", err)
	}
	if err := soloPhys.SeekTo(500 * time.Millisecond); err != nil {
		t.Fatalf("SeekTo solo: %v", err)
	}
	if !(soloBuilt.Objects["solo"].Local.Pos.Y < 2.5) {
		t.Fatalf("solo object did not fall: Y = %v", soloBuilt.Objects["solo"].Local.Pos.Y)
	}
}

func TestBuildPhysicsJoint3DHingedDoorAndSeekTo(t *testing.T) {
	const raw = `version: 4
name: Hinged door
layers:
  - name: world
    space: world
    objects:
      - id: frame
        mesh: box
        y: 1
        scaleX: 0.1
        scaleY: 2
        scaleZ: 0.1
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: door
        mesh: box
        x: 0.5
        y: 1
        scaleX: 1
        scaleY: 2
        scaleZ: 0.05
        components:
          body3d: { version: 1, kind: dynamic, mass: 10, vz: -2 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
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
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	hj, ok := phys.Joints["door_hinge"].(*physics3d.HingeJoint)
	if !ok {
		t.Fatalf("Joints[door_hinge] = %T, want *physics3d.HingeJoint", phys.Joints["door_hinge"])
	}

	// Capture forward poses at 30, 90, and 150 steps.
	want := make(map[time.Duration]math3d.Transform)
	for _, steps := range []int64{0, 30, 90, 150} {
		ts := time.Duration(steps) * scenemodel.DefaultPhysicsStep
		if err := phys.SeekTo(ts); err != nil {
			t.Fatalf("SeekTo(%v): %v", ts, err)
		}
		want[ts] = built.Objects["door"].Local
	}
	// Door must have swung around the hinge within [min, max] without falling freely.
	ang := hj.Angle()
	if !(ang > 0.1) || !(ang <= 1.62) {
		t.Fatalf("hinge angle at 150 steps = %v, want in (0.1, 1.62]", ang)
	}
	if !(math.Abs(float64(built.Objects["door"].Local.Pos.Y-1.0)) <= 0.05) {
		t.Fatalf("door fell off hinge: Y = %v, want ~1.0", built.Objects["door"].Local.Pos.Y)
	}

	// Seeking backward and in random order must produce bit-identical node transforms.
	for _, steps := range []int64{90, 0, 150, 30, 90} {
		ts := time.Duration(steps) * scenemodel.DefaultPhysicsStep
		if err := phys.SeekTo(ts); err != nil {
			t.Fatalf("SeekTo(%v) replay: %v", ts, err)
		}
		got := built.Objects["door"].Local
		if got != want[ts] {
			t.Fatalf("SeekTo(%v) Local = %+v, want %+v", ts, got, want[ts])
		}
	}
}

// TestBuildPhysicsBrokenJointRestoresStaticCollision covers a joint whose bodyB names a static trimesh frame: while it holds, bodyA ignores the frame, and once it breaks the two collide again, while SeekTo back before the break restores the ignored pair with the joint.
func TestBuildPhysicsBrokenJointRestoresStaticCollision(t *testing.T) {
	const raw = `version: 4
name: Breakable frame weld
layers:
  - name: world
    space: world
    objects:
      - id: frame
        mesh: box
        y: 5
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: trimesh }
      - id: anvil
        mesh: box
        y: 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 50 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: weak_weld
        y: 4.5
        components:
          joint3d: { version: 1, kind: fixed, bodyA: anvil, bodyB: frame, breakForce: 10 }
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	anvil, frame := phys.Bodies["anvil"], phys.TriMeshes["frame"]
	if anvil == nil || frame == nil || phys.Joints["weak_weld"] == nil {
		t.Fatal("expected the anvil body, the frame trimesh and weak_weld")
	}
	if !phys.World.IsStaticCollisionIgnored(anvil, frame.ID) {
		t.Fatal("weak_weld did not disable anvil-frame collision")
	}

	afterBreak := 40 * scenemodel.DefaultPhysicsStep
	if err := phys.SeekTo(afterBreak); err != nil {
		t.Fatalf("SeekTo(afterBreak): %v", err)
	}
	if _, exists := phys.Joints["weak_weld"]; exists {
		t.Fatal("weak_weld did not break")
	}
	if phys.World.IsStaticCollisionIgnored(anvil, frame.ID) {
		t.Fatal("broken weak_weld kept anvil-frame collision disabled")
	}

	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0): %v", err)
	}
	if phys.Joints["weak_weld"] == nil || !phys.World.IsStaticCollisionIgnored(anvil, frame.ID) {
		t.Fatal("SeekTo(0) did not restore weak_weld and its ignored anvil-frame pair")
	}
}

func TestBuildPhysicsJoint3DBreakAndSeekToRestore(t *testing.T) {
	const raw = `version: 4
name: Breakable weld seek
layers:
  - name: world
    space: world
    objects:
      - id: ceiling
        mesh: box
        y: 5
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 1, height: 0.2, depth: 1 }
      - id: anvil
        mesh: box
        y: 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 50 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: weak_weld
        y: 4.5
        components:
          joint3d:
            version: 1
            kind: fixed
            bodyA: ceiling
            bodyB: anvil
            breakForce: 10
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if phys.Joints["weak_weld"] == nil || len(phys.World.Joints()) != 1 {
		t.Fatalf("expected weak_weld active before stepping")
	}

	afterBreak := 40 * scenemodel.DefaultPhysicsStep
	if err := phys.SeekTo(afterBreak); err != nil {
		t.Fatalf("SeekTo(afterBreak): %v", err)
	}
	if _, exists := phys.Joints["weak_weld"]; exists {
		t.Fatalf("broken joint weak_weld still in Physics.Joints")
	}
	if len(phys.World.Joints()) != 0 {
		t.Fatalf("World.Joints() len = %d after break, want 0", len(phys.World.Joints()))
	}
	poseAfterBreak := built.Objects["anvil"].Local

	// Seek back to t = 0: checkpoint restore must bring weak_weld back into World and Physics.Joints.
	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0): %v", err)
	}
	if phys.Joints["weak_weld"] == nil || len(phys.World.Joints()) != 1 {
		t.Fatalf("SeekTo(0) did not restore weak_weld: map=%v worldLen=%d", phys.Joints["weak_weld"] != nil, len(phys.World.Joints()))
	}
	if phys.Joints["weak_weld"] != phys.World.Joints()[0] {
		t.Fatalf("SeekTo(0) Physics.Joints[weak_weld] does not point to restored World joint")
	}

	// Seek forward again: must break identically and match the bit-exact anvil pose.
	if err := phys.SeekTo(afterBreak); err != nil {
		t.Fatalf("SeekTo(afterBreak) replay: %v", err)
	}
	if _, exists := phys.Joints["weak_weld"]; exists {
		t.Fatalf("broken joint weak_weld still in Physics.Joints after replay")
	}
	if built.Objects["anvil"].Local != poseAfterBreak {
		t.Fatalf("replayed anvil pose = %+v, want %+v", built.Objects["anvil"].Local, poseAfterBreak)
	}
}

func TestBuildPhysicsCollisionIgnore3DPairPassesThroughAndSeeks(t *testing.T) {
	const raw = `version: 4
name: Overlapping legs
layers:
  - name: world
    space: world
    objects:
      - id: ground
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box, width: 10, height: 1, depth: 10 }
      - id: thigh_l
        x: -0.2
        y: 1.25
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: thigh_r
        x: 0.2
        y: 1.25
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
      - id: legs_ignore
        components:
          collisionIgnore3d: { version: 1, bodyA: thigh_l, bodyB: thigh_r }
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	end := 120 * scenemodel.DefaultPhysicsStep
	if err := phys.SeekTo(end); err != nil {
		t.Fatalf("SeekTo(%v): %v", end, err)
	}
	left, right := built.Objects["thigh_l"].Local.Pos, built.Objects["thigh_r"].Local.Pos
	// Both thighs rest on the ground while still overlapping each other where they started.
	for _, c := range []struct {
		name      string
		got, want float32
	}{{"thigh_l Y", left.Y, 1}, {"thigh_r Y", right.Y, 1}, {"thigh_l X", left.X, -0.2}, {"thigh_r X", right.X, 0.2}} {
		if !(math.Abs(float64(c.got-c.want)) <= 0.05) {
			t.Fatalf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	// Seeking back to the start and forward again restores the ignored pair from the world checkpoint.
	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0): %v", err)
	}
	if err := phys.SeekTo(end); err != nil {
		t.Fatalf("SeekTo(%v) replay: %v", end, err)
	}
	if built.Objects["thigh_l"].Local.Pos != left || built.Objects["thigh_r"].Local.Pos != right {
		t.Fatalf("replayed poses = %+v / %+v, want %+v / %+v", built.Objects["thigh_l"].Local.Pos, built.Objects["thigh_r"].Local.Pos, left, right)
	}
}

func TestBuildPhysicsKinematicAndDynamicTriMesh(t *testing.T) {
	const raw = `version: 4
name: Kinematic and dynamic trimesh bodies
layers:
  - name: world
    space: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 20
        scaleY: 1
        scaleZ: 20
        components:
          body3d: { version: 1, kind: static }
          collider3d: { version: 1, shape: box }
      - id: pusher
        mesh: box
        x: -2
        y: 0.5
        scaleX: 0.5
        scaleY: 1
        scaleZ: 2
        components:
          body3d: { version: 1, kind: kinematic }
          collider3d: { version: 1, shape: trimesh }
      - id: crate
        mesh: box
        x: 0
        y: 0.5
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box }
      - id: falling_mesh
        mesh: box
        x: 0
        y: 3
        posZ: 4
        components:
          body3d: { version: 1, kind: dynamic, mass: 2 }
          collider3d: { version: 1, shape: trimesh }
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if b := phys.Bodies["pusher"]; b == nil || !b.Kinematic || b.Shape.Kind != physics3d.ShapeTriMesh {
		t.Fatalf("pusher body = %+v, want kinematic ShapeTriMesh", b)
	}
	if b := phys.Bodies["falling_mesh"]; b == nil || b.Static || b.Kinematic || b.Shape.Kind != physics3d.ShapeTriMesh {
		t.Fatalf("falling_mesh body = %+v, want dynamic ShapeTriMesh", b)
	}

	// Drive the kinematic trimesh node along +X via BeforeStep (as an animation
	// timeline does).
	phys.BeforeStep = func(simTime time.Duration) {
		built.Objects["pusher"].Local.Pos.X = -2 + float32(simTime.Seconds())*3.0
	}

	end := 90 * scenemodel.DefaultPhysicsStep
	if err := phys.SeekTo(end); err != nil {
		t.Fatalf("SeekTo(%v): %v", end, err)
	}
	cratePos := built.Objects["crate"].Local.Pos
	meshPos := built.Objects["falling_mesh"].Local.Pos
	if !(cratePos.X >= 2.0) {
		t.Fatalf("kinematic trimesh pusher did not push crate: cratePos=%+v", cratePos)
	}
	if !(meshPos.Y >= 0.35) || !(meshPos.Y <= 0.65) {
		t.Fatalf("dynamic trimesh did not land on floor: meshPos=%+v", meshPos)
	}

	// Seeking back to 0 and replaying to end must be bit-identical.
	if err := phys.SeekTo(0); err != nil {
		t.Fatalf("SeekTo(0): %v", err)
	}
	if err := phys.SeekTo(end); err != nil {
		t.Fatalf("SeekTo(%v) replay: %v", end, err)
	}
	if built.Objects["crate"].Local.Pos != cratePos || built.Objects["falling_mesh"].Local.Pos != meshPos {
		t.Fatalf("replayed trimesh poses differed: got %+v / %+v, want %+v / %+v",
			built.Objects["crate"].Local.Pos, built.Objects["falling_mesh"].Local.Pos, cratePos, meshPos)
	}
}
