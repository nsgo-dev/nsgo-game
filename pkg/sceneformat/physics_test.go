package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func testPhysicsLayers(t *testing.T) *sceneformat.PhysicsLayerTable {
	t.Helper()
	return sceneformat.MustPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "player", Bit: 0},
		{Name: "walls", Bit: 1},
		{Name: "coins", Bit: 2},
	})
}

func TestTrigger3DAreaSettingsFromScene(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID: "area", X: 10, Y: 2, PosZ: -3,
				Components: map[string]any{"trigger3d": map[string]any{
					"version": 1, "shape": "box", "width": 4.0, "height": 4.0, "depth": 4.0,
					"areaPriority": 7,
					"gravityMode":  "replace", "gravityX": 1.0, "gravityY": 2.0, "gravityZ": 3.0,
					"pointGravity": true, "gravityPointX": 1.0, "gravityPointY": 2.0, "gravityPointZ": 0.0,
					"gravityStrength": 9.8, "gravityFalloff": "inverseSquare", "gravityUnitDistance": 2.0,
					"linearDampingMode": "add", "linearDamping": 0.4,
					"angularDampingMode": "combine", "angularDamping": 0.2,
					"fluidDensity": 1000.0, "fluidLinearDrag": 3.0, "fluidAngularDrag": 4.0,
					"fluidVelocityX": 5.0, "fluidVelocityY": 6.0, "fluidVelocityZ": 7.0,
				}},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	area := ps.Bodies3D["area"]
	if area == nil || !area.IsTrigger {
		t.Fatalf("area trigger missing: %+v", area)
	}
	if area.Area.Priority != 7 || area.Area.GravityMode != physics3d.AreaOverrideReplace || area.Area.Gravity != (physics3d.Vec3{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("gravity area not mapped: %+v", area.Area)
	}
	if !area.Area.PointGravity || area.Area.GravityFalloff != physics3d.GravityFalloffInverseSquare || area.Area.GravityStrength != 9.8 || area.Area.GravityUnitDistance != 2 {
		t.Fatalf("point gravity not mapped: %+v", area.Area)
	}
	if area.Area.GravityPoint.Dist(physics3d.Vec3{X: 11, Y: 4, Z: -3}) > 1e-5 {
		t.Fatalf("local point was not offset by the trigger position: %+v", area.Area.GravityPoint)
	}
	if area.Area.LinearDampingMode != physics3d.AreaOverrideAdd || area.Area.LinearDamping != 0.4 || area.Area.AngularDampingMode != physics3d.AreaOverrideCombine || area.Area.AngularDamping != 0.2 {
		t.Fatalf("damping area not mapped: %+v", area.Area)
	}
	if area.Area.FluidDensity != 1000 || area.Area.FluidLinearDrag != 3 || area.Area.FluidAngularDrag != 4 || area.Area.FluidVelocity != (physics3d.Vec3{X: 5, Y: 6, Z: 7}) {
		t.Fatalf("fluid area not mapped: %+v", area.Area)
	}
}

func buildAreaScene(t *testing.T, objects ...sceneformat.ObjectDoc) *sceneformat.PhysicsScene {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objects}}}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{HasGravity3D: true, Gravity3D: physics3d.Vec3{Y: -9.81}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func areaTrigger(id string, x, y, z, size float64, fields map[string]any) sceneformat.ObjectDoc {
	comp := map[string]any{"version": 1, "shape": "box", "width": size, "height": size, "depth": size}
	for k, v := range fields {
		comp[k] = v
	}
	return sceneformat.ObjectDoc{ID: id, X: float32(x), Y: float32(y), PosZ: float32(z), Components: map[string]any{"trigger3d": comp}}
}

func areaBall(id string, x, y, z float64, body map[string]any) sceneformat.ObjectDoc {
	comp := map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}
	for k, v := range body {
		comp[k] = v
	}
	return sceneformat.ObjectDoc{ID: id, X: float32(x), Y: float32(y), PosZ: float32(z), Components: map[string]any{
		"body3d":     comp,
		"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.5},
	}}
}

func TestTrigger3DPointGravityUnderRotatedScaledParent(t *testing.T) {
	two := float32(2)
	child := areaTrigger("area", 1, 0, 0, 10, map[string]any{
		"gravityMode": "replace", "pointGravity": true,
		"gravityPointX": 1.0, "gravityStrength": 5.0, "gravityFalloff": "linear", "gravityUnitDistance": 1.5,
	})
	parent := sceneformat.ObjectDoc{
		ID: "parent", X: 10, Y: 2, PosZ: -3, RotZ: float32(math.Pi / 2),
		ScaleX: &two, ScaleY: &two, ScaleZ: &two,
		Children: []sceneformat.ObjectDoc{child},
	}
	ps := buildAreaScene(t, parent)
	area := ps.Bodies3D["area"].Area
	// The child sits at local (1, 0, 0) of a parent scaled by 2 and turned 90 degrees about Z, so it lands at (10, 4, -3); its local centre (1, 0, 0) lands 2 units further along world +Y.
	if area.GravityPoint.Dist(physics3d.Vec3{X: 10, Y: 6, Z: -3}) > 1e-4 {
		t.Fatalf("GravityPoint = %+v, want (10, 6, -3)", area.GravityPoint)
	}
	if area.GravityUnitDistance != 3 {
		t.Fatalf("GravityUnitDistance = %v, want 3 (1.5 scaled by 2)", area.GravityUnitDistance)
	}
	// At the trigger's centre, 2 units from the gravity point with a cutoff of 3, linear falloff leaves a third of the strength pointing at +Y.
	g := ps.World3D.GravityAt(physics3d.Vec3{X: 10, Y: 4, Z: -3})
	if g.Dist(physics3d.Vec3{Y: 5.0 / 3}) > 1e-4 {
		t.Fatalf("GravityAt = %+v, want (0, 5/3, 0)", g)
	}
}

func TestTrigger3DPointGravityFollowsShapeUnderMirroredScale(t *testing.T) {
	mirror := float32(-2)
	trig := areaTrigger("area", 3, 0, 0, 1, map[string]any{
		"offsetX": 1.0, "gravityMode": "replace", "pointGravity": true, "gravityPointX": 1.0, "gravityStrength": 5.0,
	})
	trig.ScaleX = &mirror
	area := buildAreaScene(t, trig).Bodies3D["area"].Area
	// The shape offset uses the absolute axis scale, so local (1, 0, 0) is 2 units along +X for both the shape centre and the gravity point.
	if area.GravityPoint.Dist(physics3d.Vec3{X: 5}) > 1e-5 {
		t.Fatalf("GravityPoint = %+v, want (5, 0, 0) at the shape centre", area.GravityPoint)
	}
}

func TestTrigger3DInvertedGravityMovesBallUp(t *testing.T) {
	run := func(withArea bool) (float32, uint64) {
		objs := []sceneformat.ObjectDoc{areaBall("ball", 0, 0, 0, nil)}
		if withArea {
			objs = append(objs, areaTrigger("antigrav", 0, 0, 0, 100, map[string]any{"gravityMode": "replace", "gravityY": 9.81}))
		}
		ps := buildAreaScene(t, objs...)
		for range 60 {
			ps.Step(time.Second / 60)
		}
		return ps.Bodies3D["ball"].Pos.Y, ps.World3D.Checksum()
	}
	up, sum := run(true)
	if up <= 1 {
		t.Fatalf("ball Y with inverted gravity = %v, want it to rise", up)
	}
	if down, _ := run(false); down >= -1 {
		t.Fatalf("ball Y without the area = %v, want it to fall", down)
	}
	if again, sum2 := run(true); again != up || sum2 != sum {
		t.Fatalf("repeat run differs: Y %v vs %v, checksum %x vs %x", again, up, sum2, sum)
	}
}

func TestTrigger3DAreaDampingMatchesBodyDamping(t *testing.T) {
	area := buildAreaScene(t,
		areaBall("ball", 0, 0, 0, map[string]any{"gravityScale": 0.0, "vx": 4.0, "linearDamping": 0.0, "angularDamping": 0.0}),
		areaTrigger("mud", 0, 0, 0, 1000, map[string]any{"linearDampingMode": "replace", "linearDamping": 2.0}),
	)
	body := buildAreaScene(t,
		areaBall("ball", 0, 0, 0, map[string]any{"gravityScale": 0.0, "vx": 4.0, "linearDamping": 2.0, "angularDamping": 0.0}),
	)
	for range 30 {
		area.Step(time.Second / 60)
		body.Step(time.Second / 60)
	}
	a, b := area.Bodies3D["ball"], body.Bodies3D["ball"]
	if a.Vel != b.Vel || a.Pos != b.Pos {
		t.Fatalf("area damping gave vel %+v pos %+v, body damping gave vel %+v pos %+v", a.Vel, a.Pos, b.Vel, b.Pos)
	}
	if a.Vel.X >= 4 {
		t.Fatalf("ball was not damped: vel %+v", a.Vel)
	}
}

func TestTrigger3DBuoyancySettlesAtDensityRatio(t *testing.T) {
	// A unit box of mass 0.5 has density 0.5, so in a fluid of density 1 it floats half submerged: its centre settles at the water surface, y = 0.
	boxObj := sceneformat.ObjectDoc{ID: "box", Y: 1, Components: map[string]any{
		"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 0.5, "lockRotation": true},
		"collider3d": map[string]any{"version": 1, "shape": "box", "width": 1.0, "height": 1.0, "depth": 1.0},
	}}
	ps := buildAreaScene(t, boxObj, areaTrigger("water", 0, -50, 0, 100, map[string]any{"fluidDensity": 1.0, "fluidLinearDrag": 4.0}))
	for range 600 {
		ps.Step(time.Second / 60)
	}
	if y := ps.Bodies3D["box"].Pos.Y; math.Abs(float64(y)) > 0.05 {
		t.Fatalf("box centre Y = %v, want about 0 (half submerged)", y)
	}
}

func TestTrigger3DAreaPriorityOrdersOverlaps(t *testing.T) {
	for _, swap := range []bool{false, true} {
		low := areaTrigger("low", 0, 0, 0, 10, map[string]any{"areaPriority": 1, "gravityMode": "replace", "gravityY": 5.0})
		high := areaTrigger("high", 0, 0, 0, 10, map[string]any{"areaPriority": 2, "gravityMode": "replace", "gravityY": -20.0})
		objs := []sceneformat.ObjectDoc{low, high}
		if swap {
			objs = []sceneformat.ObjectDoc{high, low}
		}
		ps := buildAreaScene(t, objs...)
		if g := ps.World3D.GravityAt(physics3d.Vec3{}); g != (physics3d.Vec3{Y: -20}) {
			t.Fatalf("swap=%v: GravityAt = %+v, want the priority 2 area's (0, -20, 0)", swap, g)
		}
	}
}

func TestTrigger3DWithoutAreaFieldsHasZeroArea(t *testing.T) {
	plain := buildAreaScene(t, areaBall("ball", 0, 0, 0, nil), areaTrigger("coin", 3, 4, 5, 1, nil))
	if area := plain.Bodies3D["coin"].Area; area != (physics3d.AreaSettings{}) {
		t.Fatalf("trigger without area fields has Area %+v, want zero", area)
	}
	explicit := buildAreaScene(t, areaBall("ball", 0, 0, 0, nil), areaTrigger("coin", 3, 4, 5, 1, map[string]any{"gravityMode": "none", "gravityPointX": 2.0, "gravityFalloff": "linear"}))
	for range 30 {
		plain.Step(time.Second / 60)
		explicit.Step(time.Second / 60)
	}
	if plain.World3D.Checksum() != explicit.World3D.Checksum() {
		t.Fatal("inactive area fields changed the world checksum")
	}
}

func TestTrigger3DAreaFieldsValidate(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	for _, field := range []string{"linearDamping", "angularDamping", "fluidDensity", "fluidLinearDrag", "fluidAngularDrag", "gravityUnitDistance"} {
		if err := reg.CheckComponent("trigger3d", map[string]any{field: -1.0}); err == nil {
			t.Errorf("trigger3d.%s accepted a negative value", field)
		}
	}
	if err := reg.CheckComponent("trigger3d", map[string]any{"gravityMode": "invalid"}); err == nil {
		t.Error("trigger3d.gravityMode accepted an unknown enum value")
	}
}

const canonicalPhysicsSceneYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Physics Arena
virtualWidth: 320
virtualHeight: 180
layers:
  - name: main
    space: world
    objects:
      - id: player
        x: 40
        "y": 90
        components:
          body2d:
            gravityScale: 0
            kind: dynamic
            mass: 1
            version: 1
            vx: 120
          collider2d:
            height: 16
            layer: player
            mask:
              - walls
              - coins
            shape: box
            version: 1
            width: 16
      - id: coin
        x: 90
        "y": 90
        components:
          trigger2d:
            layer: coins
            mask:
              - player
            radius: 10
            shape: circle
            version: 1
      - id: wall
        x: 150
        "y": 90
        components:
          collider2d:
            height: 80
            layer: walls
            mask:
              - player
            shape: box
            version: 1
            width: 16
`

func TestPhysicsSceneRoundTripByteForByte(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)

	doc, err := sceneformat.ParseWith([]byte(canonicalPhysicsSceneYAML), sceneformat.ParseOptions{
		File:          "scenes/arena.scene.yaml",
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(canonicalPhysicsSceneYAML)) {
		t.Fatalf("scene round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, canonicalPhysicsSceneYAML)
	}
}

func TestMisspelledPhysicsLayerReportsExactFileAndLine(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)

	// Case 1: misspelled layer name on line 14.
	badLayer := `version: 2
layers:
  - name: main
    objects:
      - id: wall
        x: 100
        "y": 50
        components:
          collider2d:
            version: 1
            shape: box
            width: 16
            height: 16
            layer: wallz
`
	_, err := sceneformat.ParseWith([]byte(badLayer), sceneformat.ParseOptions{
		File:          "scenes/level1.scene.yaml",
		Components:    reg,
		PhysicsLayers: layers,
	})
	var le *loaderr.Error
	if !errors.As(err, &le) {
		t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
	}
	if le.File != "scenes/level1.scene.yaml" || le.Line != 14 {
		t.Fatalf("got %s:%d (col %d), want scenes/level1.scene.yaml:14 (%v)", le.File, le.Line, le.Column, err)
	}
	if !strings.Contains(le.Problem, `unknown physics layer "wallz"`) {
		t.Fatalf("unexpected problem: %s", le.Problem)
	}

	// Case 2: misspelled layer inside mask list on line 15.
	badMask := `version: 2
layers:
  - name: main
    objects:
      - id: player
        components:
          collider2d:
            version: 1
            shape: box
            width: 16
            height: 16
            layer: player
            mask:
              - walls
              - cions
`
	_, err = sceneformat.ParseWith([]byte(badMask), sceneformat.ParseOptions{
		File:          "scenes/level2.scene.yaml",
		Components:    reg,
		PhysicsLayers: layers,
	})
	if !errors.As(err, &le) {
		t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
	}
	if le.File != "scenes/level2.scene.yaml" || le.Line != 15 {
		t.Fatalf("got %s:%d, want scenes/level2.scene.yaml:15 (%v)", le.File, le.Line, err)
	}
	if !strings.Contains(le.Problem, `unknown physics layer "cions" in mask`) {
		t.Fatalf("unexpected problem: %s", le.Problem)
	}
}

func TestPhysicsComponentValidationRejectsUnknownFieldsAndBadEnums(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown field",
			yaml: "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: p\n        components:\n          body2d:\n            bogus: 1\n",
			want: `field "bogus": unknown field`,
		},
		{
			name: "unsupported component version",
			yaml: "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: p\n        components:\n          body2d:\n            version: 2\n",
			want: "above the maximum 1",
		},
		{
			name: "invalid body kind enum",
			yaml: "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: p\n        components:\n          body2d:\n            kind: flying\n",
			want: "must be one of static, kinematic, dynamic",
		},
		{
			name: "invalid 3d shape enum",
			yaml: "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: p\n        components:\n          collider3d:\n            shape: pyramid\n",
			want: "must be one of box, sphere, capsule",
		},
		{
			name: "non-string mask entry",
			yaml: "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: p\n        components:\n          collider2d:\n            mask: [123]\n",
			want: "element 0: want string",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestBuildPhysics2DPlayerWallAndCoinTrigger(t *testing.T) {
	layers := testPhysicsLayers(t)
	doc, err := sceneformat.ParseWith([]byte(canonicalPhysicsSceneYAML), sceneformat.ParseOptions{
		Components:    sceneformat.PhysicsComponentRegistry(),
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
		Layers: layers,
	}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if !ps.HasPhysics() {
		t.Fatal("expected HasPhysics() to be true")
	}

	var enters, exits int
	ps.OnTrigger = func(ev sceneformat.PhysicsTriggerEvent) {
		if ev.TriggerID == "coin" && ev.BodyID == "player" {
			switch ev.Kind {
			case sceneformat.TriggerEnter:
				enters++
			case sceneformat.TriggerExit:
				exits++
			}
		}
	}

	const dt = time.Second / 60
	for range 120 {
		ps.Step(dt)
	}

	if enters != 1 || exits != 1 {
		t.Fatalf("coin trigger enter=%d exit=%d, want 1 and 1", enters, exits)
	}
	// Player (width 16, half-width 8) must be stopped by wall at x=150 (width 16, left edge 142 => player max center 134).
	playerX := built.Object("player").Doc.X
	if playerX <= 115 || playerX > 136 {
		t.Fatalf("player X = %v, expected stopped near wall left face (~134)", playerX)
	}
}

func TestBuildPhysics2DKinematicPlayerStopsAtWall(t *testing.T) {
	layers := testPhysicsLayers(t)
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "player", X: 20, Y: 50,
					Components: map[string]any{
						"body2d":     map[string]any{"version": 1, "kind": "kinematic", "vx": 150.0},
						"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0, "layer": "player", "mask": []string{"walls", "coins"}},
					},
				},
				{
					ID: "coin", X: 60, Y: 50,
					Components: map[string]any{
						"trigger2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0, "layer": "coins", "mask": []string{"player"}},
					},
				},
				{
					ID: "wall", X: 110, Y: 50,
					Components: map[string]any{
						"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 64.0, "layer": "walls", "mask": []string{"player"}},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{Layers: layers}, nil)
	if err != nil {
		t.Fatal(err)
	}
	entered := false
	ps.OnTrigger = func(ev sceneformat.PhysicsTriggerEvent) {
		if ev.Kind == sceneformat.TriggerEnter && ev.TriggerID == "coin" && ev.BodyID == "player" {
			entered = true
		}
	}
	for range 90 {
		ps.Step(time.Second / 60)
	}
	if !entered {
		t.Fatal("kinematic player did not trigger coin")
	}
	if px := built.Object("player").Doc.X; px < 90 || px > 95 {
		t.Fatalf("kinematic player X = %v, want stopped at wall (~94)", px)
	}
}

func TestBuildPhysics3DPlayerWallAndTriggerAndMaterial(t *testing.T) {
	layers := testPhysicsLayers(t)
	fsys := fstest.MapFS{
		"materials/bouncy.physics.yaml": &fstest.MapFile{Data: []byte("type: physicsMaterial\nversion: 1\nfriction: 0.2\nrestitution: 0.85\nlinearDamping: 0\n")},
	}
	lib := resource.NewLibrary(fsys)
	resolver := struct {
		sceneformat.AtlasMap
		*resource.Library
	}{Library: lib}

	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "player", X: 0, Y: 1, PosZ: 0,
					Components: map[string]any{
						"body3d": map[string]any{
							"version":      1,
							"kind":         "dynamic",
							"mass":         1.0,
							"gravityScale": 0.0,
							"vx":           6.0,
							"material":     "materials/bouncy.physics.yaml",
						},
						"collider3d": map[string]any{
							"version": 1,
							"shape":   "sphere",
							"radius":  0.5,
							"layer":   "player",
							"mask":    []string{"walls", "coins"},
						},
					},
				},
				{
					ID: "coin", X: 2.5, Y: 1, PosZ: 0,
					Components: map[string]any{
						"trigger3d": map[string]any{
							"version": 1,
							"shape":   "capsule",
							"radius":  0.5,
							"height":  1.5,
							"layer":   "coins",
							"mask":    []string{"player"},
						},
					},
				},
				{
					ID: "wall", X: 5.0, Y: 1, PosZ: 0,
					Components: map[string]any{
						"collider3d": map[string]any{
							"version": 1,
							"shape":   "box",
							"width":   1.0,
							"height":  4.0,
							"depth":   4.0,
							"layer":   "walls",
							"mask":    []string{"player"},
						},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
		HasGravity2D: true,
		Gravity2D:    math2d.Vec2{Y: 0},
		HasGravity3D: true,
		Gravity3D:    physics3d.Vec3{Y: -9.81},
		Layers:       layers,
	}, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics 3D: %v", err)
	}

	if b := ps.Bodies3D["player"]; b == nil || b.Restitution != 0.85 || b.Friction != 0.2 {
		t.Fatalf("3D player material not applied: %+v", b)
	}

	var triggered3D bool
	ps.OnTrigger = func(ev sceneformat.PhysicsTriggerEvent) {
		if ev.Is3D && ev.Kind == sceneformat.TriggerEnter && ev.TriggerID == "coin" && ev.BodyID == "player" {
			triggered3D = true
		}
	}

	for range 90 {
		ps.Step(time.Second / 60)
	}
	if !triggered3D {
		t.Fatal("expected 3D coin trigger enter event")
	}
	// With restitution 0.85 against the wall at X=5 (left face 4.5), player should have bounced back below X=4.1!
	if px := built.Object("player").Doc.X; px >= 4.1 {
		t.Fatalf("3D player X = %v, expected collision and rebound off wall at x=5", px)
	}
}

func TestBuildPhysicsParentChildSync2DAnd3D(t *testing.T) {
	// 2D child under a translated + 90-degree rotated parent.
	doc2D := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "parent2d",
				X:        100,
				Y:        50,
				Rotation: float32(math.Pi / 2),
				Children: []sceneformat.ObjectDoc{{
					ID:       "child2d",
					X:        10,
					Y:        0,
					Rotation: 0.25,
					Components: map[string]any{
						"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 60.0},
						"collider2d": map[string]any{"version": 1, "shape": "box", "width": 8.0, "height": 8.0},
					},
				}},
			}},
		}},
	}
	built2D, err := sceneformat.Build(doc2D, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps2D, err := sceneformat.BuildPhysics(built2D, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rb := ps2D.RigidBodies2D["child2d"]
	rb.AngularVel = 1.2
	for range 30 {
		ps2D.Step(time.Second / 60)
	}
	child2D := built2D.Object("child2d")
	// Re-composing parent.World with child local transform must match simulated world position and angle.
	gotWorld2D := child2D.World.TransformPoint(math2d.Vec2{})
	if math.Abs(float64(gotWorld2D.X-rb.X)) > 1e-3 || math.Abs(float64(gotWorld2D.Y-rb.Y)) > 1e-3 {
		t.Fatalf("2D child world pos = (%v,%v), want (%v,%v)", gotWorld2D.X, gotWorld2D.Y, rb.X, rb.Y)
	}
	wantLocalRot := rb.Angle - float32(math.Pi/2)
	if math.Abs(float64(child2D.Doc.Rotation-wantLocalRot)) > 1e-3 {
		t.Fatalf("2D child local rotation = %v, want %v (world=%v)", child2D.Doc.Rotation, wantLocalRot, rb.Angle)
	}

	// 3D child under a translated + 90-degree Y-rotated parent.
	doc3D := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "parent3d",
				X:    10,
				Y:    2,
				PosZ: -4,
				RotY: float32(math.Pi / 2),
				Children: []sceneformat.ObjectDoc{{
					ID:   "child3d",
					X:    2,
					Y:    0,
					PosZ: 0,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 4.0, "linearDamping": 0.0, "angularDamping": 0.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.5},
					},
				}},
			}},
		}},
	}
	built3D, err := sceneformat.Build(doc3D, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps3D, err := sceneformat.BuildPhysics(built3D, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b3 := ps3D.Bodies3D["child3d"]
	b3.AngVel = physics3d.Vec3{Y: 0.6}
	for range 30 {
		ps3D.Step(time.Second / 60)
	}
	parentTr := sceneformat.ObjectLocalTransform3D(built3D.Object("parent3d").Doc)
	childLocalTr := sceneformat.ObjectLocalTransform3D(built3D.Object("child3d").Doc)
	composed := parentTr.Mul(childLocalTr)
	if math.Abs(float64(composed.Pos.X-b3.Pos.X)) > 1e-3 ||
		math.Abs(float64(composed.Pos.Y-b3.Pos.Y)) > 1e-3 ||
		math.Abs(float64(composed.Pos.Z-b3.Pos.Z)) > 1e-3 {
		t.Fatalf("3D child composed world pos = %+v, want %+v (local=%+v)", composed.Pos, b3.Pos, childLocalTr.Pos)
	}
	dot := math.Abs(float64(composed.Rot.X*b3.Rot.X + composed.Rot.Y*b3.Rot.Y + composed.Rot.Z*b3.Rot.Z + composed.Rot.W*b3.Rot.W))
	if dot < 0.999 {
		t.Fatalf("3D child composed world rot = %+v, want %+v (|dot|=%v)", composed.Rot, b3.Rot, dot)
	}
}

func TestBuildPhysics2DCapsuleAndSegmentShapes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "player", X: 40, Y: 20,
					Components: map[string]any{
						"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vy": 120.0, "gravityScale": 0.0},
						"collider2d": map[string]any{"version": 1, "shape": "capsule", "offsetX": 2.0, "x1": 0.0, "y1": -6.0, "x2": 0.0, "y2": 6.0, "radius": 4.0},
					},
				},
				{
					ID: "floor", X: 0, Y: 100,
					Components: map[string]any{
						"collider2d": map[string]any{"version": 1, "shape": "segment", "x1": 0.0, "y1": 0.0, "x2": 200.0, "y2": 0.0},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rb := ps.RigidBodies2D["player"]
	if rb == nil || rb.Static || rb.Shape.Kind != physics.ShapeCapsule {
		t.Fatalf("player rigid body = %+v, want a dynamic capsule", rb)
	}
	if rb.X != 42 || rb.Y != 20 {
		t.Fatalf("player capsule centered at (%v, %v), want (42, 20) with offsetX 2", rb.X, rb.Y)
	}
	if floor := ps.RigidBodies2D["floor"]; floor == nil || !floor.Static || floor.Shape.Kind != physics.ShapeSegment {
		t.Fatalf("floor rigid body = %+v, want a static segment", floor)
	}
	for range 180 {
		ps.Step(time.Second / 60)
	}
	p := built.Object("player").Doc
	if p.X < 39 || p.X > 41 {
		t.Fatalf("player X = %v, want it to stay near 40 while moving down", p.X)
	}
	// The capsule's bottom (center + 6 + 4) rests on the floor at y = 100.
	if p.Y < 85 || p.Y > 92 {
		t.Fatalf("player Y = %v, want it resting on the segment floor near 90", p.Y)
	}
}

func TestBuildPhysics2DRefusesDegenerateSegmentAndDynamicSegment(t *testing.T) {
	for name, col := range map[string]map[string]any{
		"zero-length segment": {"version": 1, "shape": "segment", "x1": 3.0, "y1": 3.0, "x2": 3.0, "y2": 3.0},
		"dynamic segment":     {"version": 1, "shape": "segment", "x2": 10.0},
	} {
		comps := map[string]any{"collider2d": col}
		if name == "dynamic segment" {
			comps["body2d"] = map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}
		}
		doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "s", Components: comps}}}}}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sceneformat.BuildPhysics(built, nil, nil); err == nil {
			t.Errorf("%s: BuildPhysics succeeded, want an error", name)
		}
	}
	if _, err := sceneformat.PhysicsComponentRegistry().Resolve("collider2d", map[string]any{"version": 1, "shape": "chain"}); err == nil {
		t.Error(`collider2d shape "chain" accepted, but no builder handles it`)
	}
}

func TestPhysics3DComponentContractCoversRuntimeFields(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	body := map[string]any{"version": 1, "kind": "dynamic", "mass": 2.5, "gravityScale": 0.5, "vx": 1.0, "vy": 2.0, "vz": 3.0, "friction": 0.4, "restitution": 0.2, "linearDamping": 0.1, "angularDamping": 0.2, "lockRotation": true, "layer": "player", "mask": []any{"walls"}, "physicsMaterial": "materials/ice.physics.yaml"}
	if err := reg.CheckComponent("body3d", body); err != nil {
		t.Fatalf("body3d runtime fields rejected: %v", err)
	}
	if err := reg.CheckComponent("body3d", map[string]any{"version": 1, "kind": "static", "material": "materials/ice.physics.yaml"}); err != nil {
		t.Fatalf("body3d material field rejected: %v", err)
	}
	collider := map[string]any{"version": 1, "shape": "box", "width": 2.0, "height": 3.0, "depth": 4.0, "radius": 0.5, "offsetX": 0.1, "offsetY": 0.2, "offsetZ": 0.3, "rotX": 0.1, "rotY": 0.2, "rotZ": 0.3, "terrain": "terrain/ground.terrain.yaml", "maxVertices": 32, "layer": "walls", "mask": []any{"player"}, "isTrigger": false}
	if err := reg.CheckComponent("collider3d", collider); err != nil {
		t.Fatalf("collider3d runtime fields rejected: %v", err)
	}
	if err := reg.CheckComponent("collider3d", map[string]any{"shape": "unknown"}); err == nil {
		t.Fatal("collider3d accepted unknown shape")
	}
	if err := reg.CheckComponent("collider3d", map[string]any{"version": 1, "bogus": true}); err == nil {
		t.Fatal("collider3d accepted unknown field")
	}
}

func TestTrigger2DAreaSettingsFromSceneAndValidation(t *testing.T) {
	two := float32(2)
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID: "parent", X: 100, Y: 50, Rotation: float32(math.Pi / 2),
				ScaleX: &two, ScaleY: &two,
				Children: []sceneformat.ObjectDoc{{
					ID: "area", X: 10, Y: 0,
					Components: map[string]any{"trigger2d": map[string]any{
						"version": 1, "shape": "box", "width": 40.0, "height": 40.0,
						"areaPriority": 7,
						"gravityMode":  "replace", "gravityX": 12.0, "gravityY": -34.0,
						"pointGravity": true, "gravityPointX": 5.0, "gravityPointY": 0.0,
						"gravityStrength": 200.0, "gravityFalloff": "inverseSquare", "gravityUnitDistance": 15.0,
						"linearDampingMode": "add", "linearDamping": 0.4,
						"angularDampingMode": "combine", "angularDamping": 0.2,
						"fluidDensity": 1.5, "fluidLinearDrag": 3.0, "fluidAngularDrag": 4.0,
						"fluidVelocityX": 50.0, "fluidVelocityY": -10.0,
					}},
				}},
			}, {
				ID: "plain", X: 30, Y: 40,
				Components: map[string]any{"trigger2d": map[string]any{
					"version": 1, "shape": "circle", "radius": 10.0,
					"gravityPointX": 5.0, "gravityFalloff": "linear",
				}},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tr := ps.Triggers2D["area"]
	if tr == nil {
		t.Fatal("trigger2d area missing")
	}
	if tr.Area.Priority != 7 || tr.Area.GravityMode != physics.AreaOverrideReplace || tr.Area.GravityX != 12 || tr.Area.GravityY != -34 {
		t.Fatalf("gravity area not mapped: %+v", tr.Area)
	}
	if !tr.Area.PointGravity || tr.Area.GravityFalloff != physics.GravityFalloffInverseSquare || tr.Area.GravityStrength != 200 || tr.Area.GravityUnitDistance != 30 {
		t.Fatalf("point gravity not mapped: %+v", tr.Area)
	}
	// Parent at (100, 50) rotated +90 deg scaled by 2 places child at (100, 70), and local gravityPoint (5, 0) lands at (100, 80).
	if math.Abs(float64(tr.Area.GravityPointX-100)) > 1e-3 || math.Abs(float64(tr.Area.GravityPointY-80)) > 1e-3 {
		t.Fatalf("GravityPoint = (%v, %v), want (100, 80)", tr.Area.GravityPointX, tr.Area.GravityPointY)
	}
	if tr.Area.LinearDampingMode != physics.AreaOverrideAdd || tr.Area.LinearDamping != 0.4 || tr.Area.AngularDampingMode != physics.AreaOverrideCombine || tr.Area.AngularDamping != 0.2 {
		t.Fatalf("damping area not mapped: %+v", tr.Area)
	}
	if tr.Area.FluidDensity != 1.5 || tr.Area.FluidLinearDrag != 3 || tr.Area.FluidAngularDrag != 4 || tr.Area.FluidVelX != 50 || tr.Area.FluidVelY != -10 {
		t.Fatalf("fluid area not mapped: %+v", tr.Area)
	}
	if plain := ps.Triggers2D["plain"]; plain == nil || plain.Area != (physics.AreaSettings{}) {
		t.Fatalf("trigger2d without active area fields has Area %+v, want zero", plain.Area)
	}

	reg := sceneformat.PhysicsComponentRegistry()
	for _, field := range []string{"linearDamping", "angularDamping", "fluidDensity", "fluidLinearDrag", "fluidAngularDrag", "gravityUnitDistance"} {
		if err := reg.CheckComponent("trigger2d", map[string]any{field: -1.0}); err == nil {
			t.Errorf("trigger2d.%s accepted negative value", field)
		}
	}
	for _, field := range []string{"gravityMode", "linearDampingMode", "angularDampingMode"} {
		if err := reg.CheckComponent("trigger2d", map[string]any{field: "bogus"}); err == nil {
			t.Errorf("trigger2d.%s accepted invalid enum", field)
		}
	}
	if err := reg.CheckComponent("trigger2d", map[string]any{"gravityFalloff": "cubic"}); err == nil {
		t.Error("trigger2d.gravityFalloff accepted invalid enum")
	}
	if err := reg.CheckComponent("trigger2d", map[string]any{"unknownAreaField": 1}); err == nil {
		t.Error("trigger2d accepted unknown field")
	}
}

func TestTrigger2DAreaOverridesRigidAndCharacterBodies(t *testing.T) {
	dt := time.Second / 60

	t.Run("directional gravity and priority for rigid and character", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "low_zone", X: 0, Y: 0,
						Components: map[string]any{"trigger2d": map[string]any{
							"version": 1, "shape": "box", "width": 400.0, "height": 400.0,
							"areaPriority": 1, "gravityMode": "replace", "gravityY": 300.0,
						}},
					},
					{
						ID: "high_antigrav", X: 0, Y: 0,
						Components: map[string]any{"trigger2d": map[string]any{
							"version": 1, "shape": "box", "width": 400.0, "height": 400.0,
							"areaPriority": 5, "gravityMode": "replace", "gravityY": -400.0,
						}},
					},
					{
						ID: "crate", X: -40, Y: 0,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
						},
					},
					{
						ID: "hero", X: 40, Y: 0,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "kinematic"},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 12.0, "height": 16.0},
							"platform":   map[string]any{"version": 1, "left": "", "right": "", "jump": ""},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 500},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		hero := ps.CharacterBodies2D["hero"]
		if hero == nil || hero.World != ps.World2D {
			t.Fatalf("hero CharacterBody missing or World not wired: %+v", hero)
		}
		if _, gy := hero.EffectiveGravity(); math.Abs(float64(gy-(-400))) > 1e-3 {
			t.Fatalf("hero EffectiveGravity Y = %v, want -400 from priority 5 area", gy)
		}
		for range 30 {
			ps.Step(dt)
			hero.Move(nil, nil, nil, dt)
		}
		if ps.RigidBodies2D["crate"].Y >= -20 {
			t.Fatalf("crate Y = %v, want upward rise under high-priority antigrav", ps.RigidBodies2D["crate"].Y)
		}
		if hero.Body.Shape.Box.Y >= -20 {
			t.Fatalf("character Y = %v, want upward rise under high-priority antigrav", hero.Body.Shape.Box.Y)
		}
	})

	t.Run("radial point gravity", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "planet", X: 0, Y: 0,
						Components: map[string]any{"trigger2d": map[string]any{
							"version": 1, "shape": "circle", "radius": 300.0,
							"gravityMode": "replace", "pointGravity": true,
							"gravityPointX": 0.0, "gravityPointY": 0.0,
							"gravityStrength": 400.0, "gravityFalloff": "inverse", "gravityUnitDistance": 100.0,
						}},
					},
					{
						ID: "probe", X: 120, Y: 90,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
							"collider2d": map[string]any{"version": 1, "shape": "circle", "radius": 6.0},
						},
					},
					{
						ID: "astronaut", X: -120, Y: 0,
						Components: map[string]any{
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 10.0, "height": 10.0},
							"platform":   map[string]any{"version": 1, "left": "", "right": "", "jump": ""},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		astro := ps.CharacterBodies2D["astronaut"]
		for range 45 {
			ps.Step(dt)
			astro.Move(nil, nil, nil, dt)
		}
		probe := ps.RigidBodies2D["probe"]
		if dist := math.Hypot(float64(probe.X), float64(probe.Y)); dist >= 120 {
			t.Fatalf("probe did not fall toward point gravity center: dist=%v (start 150)", dist)
		}
		if astro.Body.Shape.Box.X <= -100 {
			t.Fatalf("character did not accelerate toward point gravity center: X=%v (start -125)", astro.Body.Shape.Box.X)
		}
	})

	t.Run("linear and angular damping", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "mud", X: 0, Y: 0,
						Components: map[string]any{"trigger2d": map[string]any{
							"version": 1, "shape": "box", "width": 400.0, "height": 400.0,
							"linearDampingMode": "replace", "linearDamping": 8.0,
							"angularDampingMode": "replace", "angularDamping": 10.0,
						}},
					},
					{
						ID: "spinner", X: 0, Y: 0,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vx": 120.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 12.0, "height": 12.0},
						},
					},
					{
						ID: "runner", X: 0, Y: 40,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "kinematic", "vx": 120.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 12.0, "height": 16.0},
							"platform":   map[string]any{"version": 1, "left": "", "right": "", "jump": ""},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		spinner := ps.RigidBodies2D["spinner"]
		spinner.AngularVel = 8
		runner := ps.CharacterBodies2D["runner"]
		for range 30 {
			ps.Step(dt)
			runner.Move(nil, nil, nil, dt)
		}
		if spinner.VX >= 20 || spinner.AngularVel >= 1.0 {
			t.Fatalf("rigid body not damped by mud area: VX=%v AngularVel=%v", spinner.VX, spinner.AngularVel)
		}
		if runner.Body.VX >= 20 {
			t.Fatalf("character body not damped by mud area: VX=%v", runner.Body.VX)
		}
	})

	t.Run("fluid buoyancy and flow velocity", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "water", X: 100, Y: 140,
						Components: map[string]any{"trigger2d": map[string]any{
							"version": 1, "shape": "box", "width": 600.0, "height": 80.0,
							"fluidDensity": 1.0, "fluidLinearDrag": 6.0, "fluidAngularDrag": 4.0,
							"fluidVelocityX": 80.0, "fluidVelocityY": 0.0,
						}},
					},
					{
						ID: "floater", X: 0, Y: 95,
						Components: map[string]any{
							// 20x20 area = 400; mass 200 -> density 0.5 -> floats half-submerged at water top Y=100.
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 200.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 20.0, "height": 20.0},
						},
					},
					{
						ID: "swimmer", X: 0, Y: 140,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "kinematic", "gravityScale": 0.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 12.0, "height": 12.0},
							"platform":   map[string]any{"version": 1, "left": "", "right": "", "jump": ""},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 400},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		swimmer := ps.CharacterBodies2D["swimmer"]
		for range 180 {
			ps.Step(dt)
			swimmer.Move(nil, nil, nil, dt)
		}
		floater := ps.RigidBodies2D["floater"]
		if math.Abs(float64(floater.Y-100)) > 1.5 {
			t.Fatalf("floating crate Y = %v, want ~100 (half submerged)", floater.Y)
		}
		if floater.X <= 80 {
			t.Fatalf("fluid current did not carry floating crate right: X=%v", floater.X)
		}
		if swimmer.Body.Shape.Box.X <= 80 {
			t.Fatalf("fluid current did not carry character right: X=%v", swimmer.Body.Shape.Box.X)
		}
	})
}

func TestBody2DBulletConveyorAndCollider2DOneWay(t *testing.T) {
	dt := time.Second / 60

	t.Run("bullet prevents tunneling through thin wall", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "wall", X: 100, Y: 0,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "static"},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 4.0, "height": 100.0},
						},
					},
					{
						ID: "shot", X: 0, Y: 0,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vx": 6000.0, "bullet": true},
							"collider2d": map[string]any{"version": 1, "shape": "circle", "radius": 4.0},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !ps.RigidBodies2D["shot"].Bullet {
			t.Fatal("body2d.bullet was not wired onto RigidBody.Bullet")
		}
		for range 5 {
			ps.Step(dt)
		}
		if ps.RigidBodies2D["shot"].X >= 100 {
			t.Fatalf("bullet tunneled past thin wall at X=100: shot.X=%v", ps.RigidBodies2D["shot"].X)
		}
	})

	t.Run("static conveyor surface velocity pushes resting body", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "belt", X: 100, Y: 60,
						Components: map[string]any{
							"body2d": map[string]any{
								"version": 1, "kind": "static", "friction": 0.9,
								"surfaceVX": 120.0, "surfaceVY": 0.0, "surfaceAngularVel": 0.25,
							},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 300.0, "height": 20.0},
						},
					},
					{
						ID: "crate", X: 40, Y: 42,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "friction": 0.9},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 400},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		belt := ps.RigidBodies2D["belt"]
		if belt.SurfaceVX != 120 || belt.SurfaceVY != 0 || belt.SurfaceAngularVel != 0.25 {
			t.Fatalf("conveyor surface velocity not wired: (%v, %v, %v)", belt.SurfaceVX, belt.SurfaceVY, belt.SurfaceAngularVel)
		}
		for range 60 {
			ps.Step(dt)
		}
		if ps.RigidBodies2D["crate"].X <= 90 {
			t.Fatalf("conveyor did not push crate right: X=%v (started at 40)", ps.RigidBodies2D["crate"].X)
		}
	})

	t.Run("oneWay platform blocks from above and passes from below", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "ledge", X: 100, Y: 100,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "static"},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 300.0, "height": 10.0, "oneWay": true},
						},
					},
					{
						ID: "falling", X: 40, Y: 70,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
						},
					},
					{
						ID: "rising", X: 140, Y: 130,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vy": -250.0, "gravityScale": 0.0},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 500},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !ps.RigidBodies2D["ledge"].OneWay || !ps.Bodies2D["ledge"].OneWay {
			t.Fatal("collider2d.oneWay was not wired onto RigidBody.OneWay and Body.OneWay")
		}
		for range 45 {
			ps.Step(dt)
		}
		// Falling box (height 16) lands on ledge top (Y = 95) -> center Y ~ 87.
		if falling := ps.RigidBodies2D["falling"]; falling.Y < 84 || falling.Y > 91 {
			t.Fatalf("falling body did not land on oneWay ledge: Y=%v (want ~87)", falling.Y)
		}
		// Rising box starts below at Y=130 with vy=-250 and passes cleanly above Y=95.
		if rising := ps.RigidBodies2D["rising"]; rising.Y >= 80 {
			t.Fatalf("rising body was blocked by oneWay ledge from below: Y=%v", rising.Y)
		}
	})
}

func TestPlatformBuiltSceneStepParityAndTriggerAreaOverrides(t *testing.T) {
	dt := time.Second / 60
	cfg := platformer.DefaultConfig()

	t.Run("exact parity with standalone Controller under World2D gravity", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "floor", X: 200, Y: 400,
						Components: map[string]any{
							"body2d":     map[string]any{"version": 1, "kind": "static"},
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 500.0, "height": 20.0},
						},
					},
					{
						ID: "player", X: 100, Y: 60,
						Components: map[string]any{
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
							"platform":   map[string]any{"version": 1, "left": "move_left", "right": "move_right", "jump": "jump"},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 980},
		}, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}

		// Mirror scene with a standalone platformer.Controller whose CharacterBody has World == nil.
		refWorld := &physics.World{GravityY: 980}
		refWorld.Add(&physics.Body{Tag: "floor", Shape: physics.BoxShape(physics.Box{X: -50, Y: 390, W: 500, H: 20})})
		refBody := &physics.Body{Tag: "player", Shape: physics.BoxShape(physics.Box{X: 92, Y: 52, W: 16, H: 16})}
		refWorld.Add(refBody)
		refCB := physics.NewCharacterBody(refBody)
		refCtl, err := platformer.NewController(refCB, cfg)
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}

		rec := &replay.Recording{
			Version:    replay.FormatVersion,
			Rate:       60,
			TotalSteps: 110,
			Actions:    []string{"move_left", "move_right", "jump"},
			Events: []replay.StepEvent{
				// Let player fall long enough to hit MaxFallSpeed (320) and land on floor, then jump and move right.
				{Step: 75, Press: []int{1, 2}},
				{Step: 83, Release: []int{2}},
				{Step: 100, Release: []int{1}},
			},
		}
		scenePlayer := replay.NewPlayer(rec)
		refPlayer := replay.NewPlayer(rec)
		built.Input = scenePlayer

		hitMaxFall := false
		for step := range rec.TotalSteps {
			scenePlayer.Step()
			refPlayer.Step()

			ps.Step(dt)
			built.Step(dt)

			var move float32
			if refPlayer.Pressed("move_left") {
				move -= 1
			}
			if refPlayer.Pressed("move_right") {
				move += 1
			}
			refRes := refCtl.StepWorld(platformer.Input{
				Move:        move,
				JumpPressed: refPlayer.JustPressed("jump"),
				JumpHeld:    refPlayer.Pressed("jump"),
			}, refWorld, nil, nil, dt)

			gotBody := ps.Bodies2D["player"]
			if gotBody.VY > cfg.MaxFallSpeed+1e-4 {
				t.Fatalf("step %d: VY=%v exceeded MaxFallSpeed=%v (double gravity leak)", step, gotBody.VY, cfg.MaxFallSpeed)
			}
			if gotBody.VY == cfg.MaxFallSpeed {
				hitMaxFall = true
			}
			refCX, refCY := refBody.Shape.Bounds().Center()
			gotObj := built.Object("player").Doc
			if gotObj.X != refCX || gotObj.Y != refCY || gotBody.VX != refBody.VX || gotBody.VY != refBody.VY {
				t.Fatalf("step %d: got pos=(%v,%v) vel=(%v,%v), want pos=(%v,%v) vel=(%v,%v)",
					step, gotObj.X, gotObj.Y, gotBody.VX, gotBody.VY, refCX, refCY, refBody.VX, refBody.VY)
			}
			gotSt, _ := built.PlatformState("player")
			if gotSt.LastJump != refRes.Jump || gotSt.JumpCut != refRes.JumpCut || gotSt.Grounded != refCB.Grounded {
				t.Fatalf("step %d: state mismatch got=%+v want jump=%v cut=%v grounded=%v",
					step, gotSt, refRes.Jump, refRes.JumpCut, refCB.Grounded)
			}
			// World reference must be restored after BuiltScene.Step so direct cb.EffectiveGravity()/MoveWorld still see World2D.
			if ps.CharacterBodies2D["player"].World != ps.World2D {
				t.Fatalf("step %d: CharacterBodies2D[player].World was not restored after BuiltScene.Step", step)
			}
		}
		if !hitMaxFall {
			t.Fatal("player never reached MaxFallSpeed during fall phase")
		}
	})

	t.Run("trigger2d gravity override uses platformer cfg.Gravity not World2D.GravityY", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "updraft", X: 100, Y: 100,
						Components: map[string]any{
							"trigger2d": map[string]any{
								"version": 1, "shape": "box", "width": 200.0, "height": 200.0,
								"gravityMode": "replace", "gravityY": -300.0,
							},
						},
					},
					{
						ID: "hero", X: 100, Y: 100,
						Components: map[string]any{
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
							"platform":   map[string]any{"version": 1},
						},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{
			HasGravity2D: true,
			Gravity2D:    math2d.Vec2{Y: 980},
		}, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}

		for range 15 {
			ps.Step(dt)
			built.Step(dt)
		}
		heroBody := ps.Bodies2D["hero"]
		// Under replace gravityY=-300 for 0.25s, VY ~ -75 and hero rises above Y=100.
		if heroBody.VY >= -50 || built.Object("hero").Doc.Y >= 95 {
			t.Fatalf("platform character did not rise in updraft trigger: Y=%v VY=%v", built.Object("hero").Doc.Y, heroBody.VY)
		}
	})
}

func TestTrigger2DPointGravityReflectionRotationAndSpriteMultiHull(t *testing.T) {
	t.Run("negative ScaleX reflection", func(t *testing.T) {
		sx, sy := float32(-2), float32(1)
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{{
					ID: "mirrorWell", X: 100, Y: 50, ScaleX: &sx, ScaleY: &sy,
					Components: map[string]any{
						"trigger2d": map[string]any{
							"version": 1, "shape": "circle", "radius": 40.0,
							"gravityMode": "replace", "pointGravity": true,
							"gravityPointX": 10.0, "gravityPointY": 5.0,
							"gravityStrength": 200.0, "gravityFalloff": "linear", "gravityUnitDistance": 20.0,
						},
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		tr := ps.Triggers2D["mirrorWell"]
		// (100 + (-2)*10, 50 + 1*5) = (80, 55), UnitDistance = 20 * 2 = 40.
		if math.Abs(float64(tr.Area.GravityPointX-80)) > 1e-3 || math.Abs(float64(tr.Area.GravityPointY-55)) > 1e-3 {
			t.Fatalf("reflected GravityPoint = (%v, %v), want (80, 55)", tr.Area.GravityPointX, tr.Area.GravityPointY)
		}
		if math.Abs(float64(tr.Area.GravityUnitDistance-40)) > 1e-3 {
			t.Fatalf("reflected GravityUnitDistance = %v, want 40", tr.Area.GravityUnitDistance)
		}
	})

	t.Run("rotating trigger updates world GravityPoint", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{{
					ID: "rotor", X: 100, Y: 100,
					Components: map[string]any{
						"trigger2d": map[string]any{
							"version": 1, "shape": "circle", "radius": 50.0,
							"gravityMode": "replace", "pointGravity": true,
							"gravityPointX": 20.0, "gravityPointY": 0.0, "gravityStrength": 250.0,
						},
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		tr := ps.Triggers2D["rotor"]
		if math.Abs(float64(tr.Area.GravityPointX-120)) > 1e-3 || math.Abs(float64(tr.Area.GravityPointY-100)) > 1e-3 {
			t.Fatalf("initial GravityPoint = (%v, %v), want (120, 100)", tr.Area.GravityPointX, tr.Area.GravityPointY)
		}
		bo := built.Object("rotor")
		bo.Doc.Rotation = math.Pi / 2
		bo.Sync()
		ps.Step(time.Second / 60)
		// Local (20, 0) rotated +pi/2 -> (0, 20) => world (100, 120).
		if math.Abs(float64(tr.Area.GravityPointX-100)) > 1e-3 || math.Abs(float64(tr.Area.GravityPointY-120)) > 1e-3 {
			t.Fatalf("rotated GravityPoint = (%v, %v), want (100, 120)", tr.Area.GravityPointX, tr.Area.GravityPointY)
		}
	})

	t.Run("sprite trigger movement and multi-hull frame swap preserve Area", func(t *testing.T) {
		atlas := makeTestSpriteAtlas()
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{{
					ID: "aura", X: 100, Y: 100, OriginX: 8, OriginY: 16,
					Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "idle"},
					Components: map[string]any{
						"trigger2d": map[string]any{
							"version": 1, "shape": "sprite",
							"gravityMode": "replace", "pointGravity": true,
							"gravityPointX": 12.0, "gravityPointY": 0.0, "gravityStrength": 300.0,
							"fluidDensity": 2.5,
						},
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, nil, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		bo := built.Object("aura")
		// Move, rotate, and swap from 1-hull "idle" to 2-hull "attack".
		bo.Doc.X = 200
		bo.Doc.Y = 150
		bo.Doc.Rotation = math.Pi / 2
		bo.Sync()
		bo.Sprite.Frame = atlas.Frames["attack"]
		ps.SyncSpriteColliders()

		if len(ps.World2D.Triggers) != 2 || len(ps.Rigid2D.Triggers) != 2 {
			t.Fatalf("expected 2 sprite trigger parts after swap, got World2D=%d Rigid2D=%d", len(ps.World2D.Triggers), len(ps.Rigid2D.Triggers))
		}
		for i, tr := range ps.World2D.Triggers {
			// Local (12, 0) rotated +pi/2 around (200, 150) -> (200, 162).
			if !tr.Area.PointGravity || tr.Area.FluidDensity != 2.5 ||
				math.Abs(float64(tr.Area.GravityPointX-200)) > 1e-3 ||
				math.Abs(float64(tr.Area.GravityPointY-162)) > 1e-3 {
				t.Fatalf("trigger part %d lost or failed to sync Area: %+v", i, tr.Area)
			}
		}
	})
}

func TestSpriteMultiHullColliderPreservesOneWayBulletAndSurfaceVel(t *testing.T) {
	atlas := makeTestSpriteAtlas()
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID: "ledge", X: 100, Y: 100, OriginX: 8, OriginY: 16,
				Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "idle"},
				Components: map[string]any{
					"body2d": map[string]any{
						"version": 1, "kind": "static", "bullet": true,
						"surfaceVX": 95.0, "surfaceVY": -10.0, "surfaceAngularVel": 0.4,
					},
					"collider2d": map[string]any{"version": 1, "shape": "sprite", "oneWay": true},
				},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	built.Object("ledge").Sprite.Frame = atlas.Frames["attack"]
	ps.SyncSpriteColliders()

	if len(ps.World2D.Bodies) != 2 || len(ps.Rigid2D.Bodies) != 2 {
		t.Fatalf("expected 2 collider parts after swap, got World2D=%d Rigid2D=%d", len(ps.World2D.Bodies), len(ps.Rigid2D.Bodies))
	}
	for i, b := range ps.World2D.Bodies {
		if !b.OneWay {
			t.Fatalf("World2D body part %d lost OneWay", i)
		}
	}
	for i, rb := range ps.Rigid2D.Bodies {
		if !rb.OneWay || !rb.Bullet || rb.SurfaceVX != 95 || rb.SurfaceVY != -10 || rb.SurfaceAngularVel != 0.4 {
			t.Fatalf("Rigid2D body part %d lost fields: OneWay=%v Bullet=%v SV=(%v,%v) SAng=%v",
				i, rb.OneWay, rb.Bullet, rb.SurfaceVX, rb.SurfaceVY, rb.SurfaceAngularVel)
		}
	}
}

func TestKinematic2DSpriteMultiHullOneWayPerPartPrevBottom(t *testing.T) {
	atlas := makeTestSpriteAtlas()
	// Attack frame with origin (8, 16) placed at (100, 100):
	//   hull 0: X in [96..102], Y in [84..100]  (prevBottom = 100)
	//   hull 1: X in [102..116], Y in [88..92]  (prevBottom = 92)
	// Place a oneWay ledge at X in [102..142], Y in [94..102] (top = 94).
	// Hull 0 starts already below top (100 > 94) and does not overlap X,
	// while hull 1 starts above top (92 < 94) and crosses Y=94 during the step.
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "mover", X: 100, Y: 100, OriginX: 8, OriginY: 16,
					Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "attack"},
					Components: map[string]any{
						"body2d":     map[string]any{"version": 1, "kind": "kinematic", "vy": 240.0},
						"collider2d": map[string]any{"version": 1, "shape": "sprite"},
					},
				},
				{
					ID: "ledge", X: 122, Y: 98,
					Components: map[string]any{
						"body2d":     map[string]any{"version": 1, "kind": "static"},
						"collider2d": map[string]any{"version": 1, "shape": "box", "width": 40.0, "height": 8.0, "oneWay": true},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	ps.Step(time.Second / 60)
	// 240 * (1/60) = 4; without landing, mover Y would become 104 and hull 1 bottom would be 96 (below ledge top 94).
	// With per-part prevBottom, hull 1 lands on ledge top Y=94 -> mover Y == 102 and VY == 0.
	gotY := built.Object("mover").Doc.Y
	if math.Abs(float64(gotY-102)) > 0.25 || ps.Bodies2D["mover"].VY != 0 {
		t.Fatalf("multi-hull kinematic mover fell through oneWay ledge: Y=%v VY=%v (want Y~102 VY=0)", gotY, ps.Bodies2D["mover"].VY)
	}
}
