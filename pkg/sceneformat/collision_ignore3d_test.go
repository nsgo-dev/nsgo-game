package sceneformat_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ignoredBodyPairs returns the unordered body ID pairs w ignores, each as [min, max] in ascending order.
func ignoredBodyPairs(w *physics3d.World) [][2]int {
	var out [][2]int
	for _, p := range w.Save().IgnoredPairs {
		a, b := p.A, p.B
		if a > b {
			a, b = b, a
		}
		out = append(out, [2]int{a, b})
	}
	slices.SortFunc(out, func(x, y [2]int) int {
		if x[0] != y[0] {
			return x[0] - y[0]
		}
		return x[1] - y[1]
	})
	return out
}

func bodyPair(a, b *physics3d.Body) [2]int {
	if a.ID > b.ID {
		return [2]int{b.ID, a.ID}
	}
	return [2]int{a.ID, b.ID}
}

func assertIgnoredPairs(t *testing.T, w *physics3d.World, want ...[2]int) {
	t.Helper()
	got := ignoredBodyPairs(w)
	slices.SortFunc(want, func(x, y [2]int) int {
		if x[0] != y[0] {
			return x[0] - y[0]
		}
		return x[1] - y[1]
	})
	if !slices.Equal(got, want) {
		t.Fatalf("ignored pairs = %v, want %v", got, want)
	}
}

const collisionIgnoreLegsYAML = `version: 2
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
        "y": 1.25
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
          collisionIgnore3d: { version: 1, bodyB: thigh_r }
      - id: thigh_r
        x: 0.2
        "y": 1.25
        components:
          body3d: { version: 1, kind: dynamic, mass: 1 }
          collider3d: { version: 1, shape: box, width: 1, height: 1, depth: 1 }
`

func TestCollisionIgnore3DComponentRegistered(t *testing.T) {
	if !sceneformat.IsPhysicsComponent(sceneformat.CollisionIgnore3DComponentName) {
		t.Fatalf("IsPhysicsComponent(%q) = false, want true", sceneformat.CollisionIgnore3DComponentName)
	}
	if !slices.Contains(sceneformat.PhysicsComponentNames(), sceneformat.CollisionIgnore3DComponentName) {
		t.Fatalf("PhysicsComponentNames() missing %q", sceneformat.CollisionIgnore3DComponentName)
	}
	if _, ok := sceneformat.PhysicsComponentRegistry().Lookup(sceneformat.CollisionIgnore3DComponentName); !ok {
		t.Fatalf("PhysicsComponentRegistry missing %q", sceneformat.CollisionIgnore3DComponentName)
	}
}

func TestCollisionIgnore3DPairPassesThroughWhileCollidingWithThirdBody(t *testing.T) {
	stepLegs := func(t *testing.T, raw string) *sceneformat.PhysicsScene {
		t.Helper()
		_, ps := buildPhysicsFromYAML(t, raw, nil)
		for range 120 {
			ps.Step(time.Second / 60)
		}
		return ps
	}

	t.Run("ignored", func(t *testing.T) {
		_, ps := buildPhysicsFromYAML(t, collisionIgnoreLegsYAML, nil)
		left, right := ps.Bodies3D["thigh_l"], ps.Bodies3D["thigh_r"]
		assertIgnoredPairs(t, ps.World3D, bodyPair(left, right))
		for range 120 {
			ps.Step(time.Second / 60)
		}
		// Both thighs land on the ground and stay overlapping each other where they started.
		assertFloat32Near(t, "thigh_l Y", left.Pos.Y, 1, 0.05)
		assertFloat32Near(t, "thigh_r Y", right.Pos.Y, 1, 0.05)
		assertFloat32Near(t, "thigh_l X", left.Pos.X, -0.2, 0.01)
		assertFloat32Near(t, "thigh_r X", right.Pos.X, 0.2, 0.01)
	})

	t.Run("without component", func(t *testing.T) {
		raw := strings.Replace(collisionIgnoreLegsYAML, "          collisionIgnore3d: { version: 1, bodyB: thigh_r }\n", "", 1)
		ps := stepLegs(t, raw)
		if len(ignoredBodyPairs(ps.World3D)) != 0 {
			t.Fatalf("ignored pairs = %v, want none", ignoredBodyPairs(ps.World3D))
		}
		if gap := ps.Bodies3D["thigh_r"].Pos.X - ps.Bodies3D["thigh_l"].Pos.X; !(gap >= 0.9) {
			t.Fatalf("thighs still overlap without collisionIgnore3d: X gap = %v, want >= 0.9", gap)
		}
	})
}

func TestCollisionIgnore3DRoundTripAndRefusesUnknownFields(t *testing.T) {
	const canonical = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Ignore Round Trip
layers:
  - name: world
    space: world
    objects:
      - id: chest
        components:
          body3d:
            kind: dynamic
            version: 1
          collider3d:
            shape: box
            version: 1
          collisionIgnore3d:
            bodyB: upper_arm
            version: 1
      - id: upper_arm
        x: 0.5
        components:
          body3d:
            kind: dynamic
            version: 1
          collider3d:
            shape: box
            version: 1
      - id: arm_chest_ignore
        components:
          collisionIgnore3d:
            bodyA: upper_arm
            bodyB: chest
            version: 1
`
	reg := sceneformat.PhysicsComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(canonical), sceneformat.ParseOptions{File: "scenes/ignore.scene.yaml", Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(canonical)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, canonical)
	}

	bad := strings.Replace(canonical, "            bodyB: upper_arm\n", "            bodyB: upper_arm\n            bodies: [upper_arm]\n", 1)
	if _, err := sceneformat.ParseWith([]byte(bad), sceneformat.ParseOptions{File: "bad.scene.yaml", Components: reg}); err == nil {
		t.Fatal("expected unknown field on collisionIgnore3d to be refused")
	}
}

func TestCollisionIgnore3DUnknownBodiesAreLoadErrors(t *testing.T) {
	const header = `version: 2
name: Ignore errors
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: b
        x: 2
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: marker
        x: 4
`
	tests := []struct {
		name      string
		object    string
		component string
		wantField string
		wantMsg   string
	}{
		{name: "missing bodyB", object: "a", component: "{ version: 1 }", wantField: "bodyB", wantMsg: "bodyB is required"},
		{name: "same body twice", object: "a", component: "{ version: 1, bodyB: a }", wantField: "bodyB", wantMsg: `both name "a"`},
		{name: "bodyB without a body", object: "a", component: "{ version: 1, bodyB: marker }", wantField: "bodyB", wantMsg: `unknown 3D body "marker"`},
		{name: "bodyA without a body", object: "marker", component: "{ version: 1, bodyB: b }", wantField: "bodyA", wantMsg: `unknown 3D body "marker"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var raw string
			if tc.object == "marker" {
				raw = strings.Replace(header, "      - id: marker\n        x: 4\n", "      - id: marker\n        x: 4\n        components:\n          collisionIgnore3d: "+tc.component+"\n", 1)
			} else {
				raw = strings.Replace(header, "          collider3d: { version: 1, shape: box }\n      - id: b\n", "          collider3d: { version: 1, shape: box }\n          collisionIgnore3d: "+tc.component+"\n      - id: b\n", 1)
			}
			doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{File: "scenes/ignore.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()})
			if err != nil {
				t.Fatalf("ParseWith: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("BuildPhysics error = %v, want *ComponentError", err)
			}
			if ce.Object != tc.object || ce.Component != sceneformat.CollisionIgnore3DComponentName || ce.Field != tc.wantField || !strings.Contains(ce.Msg, tc.wantMsg) {
				t.Fatalf("error = %+v, want object %q field %q containing %q", ce, tc.object, tc.wantField, tc.wantMsg)
			}

			// The 3D render path refuses the same component.
			nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewNode(""))
			if err != nil {
				t.Fatalf("BuildNodes3D: %v", err)
			}
			if _, err := sceneformat.BuildPhysics3D(nodes, nil, nil, nil); !errors.As(err, &ce) || ce.Field != tc.wantField {
				t.Fatalf("BuildPhysics3D error = %v, want *ComponentError on field %q", err, tc.wantField)
			}
		})
	}

	t.Run("object not in scene", func(t *testing.T) {
		raw := strings.Replace(header, "          collider3d: { version: 1, shape: box }\n      - id: b\n", "          collider3d: { version: 1, shape: box }\n          collisionIgnore3d: { version: 1, bodyB: nobody }\n      - id: b\n", 1)
		_, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{File: "scenes/ignore.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()})
		if err == nil || !strings.Contains(err.Error(), `unknown object "nobody"`) {
			t.Fatalf("ParseWith error = %v, want unknown object %q", err, "nobody")
		}
	})
}

func TestCollisionIgnore3DInstancedIDsArePrefixed(t *testing.T) {
	const prefabYAML = `version: 2
name: Legs prefab
layers:
  - name: world
    space: world
    objects:
      - id: thigh_l
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: thigh_r
        x: 0.5
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: legs_ignore
        components:
          collisionIgnore3d: { version: 1, bodyA: thigh_l, bodyB: thigh_r }
`
	prefabDoc, err := sceneformat.Parse([]byte(prefabYAML))
	if err != nil {
		t.Fatalf("parse prefab: %v", err)
	}
	rootDoc, err := sceneformat.Parse([]byte(`version: 2
name: Arena
layers:
  - name: world
    space: world
    objects:
      - id: enemy_1
        scene: prefabs/legs.scene.yaml
`))
	if err != nil {
		t.Fatalf("parse root: %v", err)
	}
	resolved, err := sceneformat.Resolve(rootDoc, testSceneResolver{"prefabs/legs.scene.yaml": prefabDoc})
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
	assertIgnoredPairs(t, ps.World3D, bodyPair(ps.Bodies3D["enemy_1/thigh_l"], ps.Bodies3D["enemy_1/thigh_r"]))

	// Runtime instances prefix the pair too, and freeing the instance forgets it.
	inst, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "enemy_2"})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D,
		bodyPair(ps.Bodies3D["enemy_1/thigh_l"], ps.Bodies3D["enemy_1/thigh_r"]),
		bodyPair(ps.Bodies3D["enemy_2/thigh_l"], ps.Bodies3D["enemy_2/thigh_r"]),
	)
	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false")
	}
	assertIgnoredPairs(t, ps.World3D, bodyPair(ps.Bodies3D["enemy_1/thigh_l"], ps.Bodies3D["enemy_1/thigh_r"]))
}

func TestCollisionIgnore3DRuntimeRemoveAndReAdd(t *testing.T) {
	const raw = `version: 2
name: Runtime ignore lifecycle
dataLayers:
  - name: right_leg
    state: active
  - name: rules
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: legs_ignore
        dataLayers: [rules]
        components:
          collisionIgnore3d: { version: 1, bodyA: thigh_l, bodyB: thigh_r }
      - id: thigh_l
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: thigh_r
        x: 0.5
        dataLayers: [right_leg]
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	pair := func() [2]int { return bodyPair(ps.Bodies3D["thigh_l"], ps.Bodies3D["thigh_r"]) }
	assertIgnoredPairs(t, ps.World3D, pair())

	// Removing a body forgets its pairs in the world; re-adding it ignores the pair again.
	if err := built.SetDataLayer("right_leg", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("deactivate right_leg: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D)
	if err := built.SetDataLayer("right_leg", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("reactivate right_leg: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D, pair())

	// Removing the object holding the component lets the pair collide again; re-adding it restores the rule.
	if err := built.SetDataLayer("rules", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("deactivate rules: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D)
	if err := built.SetDataLayer("rules", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("reactivate rules: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D, pair())

	// With both layers off, activating them together restores the pair whichever object comes back first.
	for _, layer := range []string{"rules", "right_leg"} {
		if err := built.SetDataLayer(layer, sceneformat.DataLayerLoaded); err != nil {
			t.Fatalf("deactivate %s: %v", layer, err)
		}
	}
	for _, layer := range []string{"rules", "right_leg"} {
		if err := built.SetDataLayer(layer, sceneformat.DataLayerActive); err != nil {
			t.Fatalf("reactivate %s: %v", layer, err)
		}
	}
	assertIgnoredPairs(t, ps.World3D, pair())
}

func TestCollisionIgnore3DDuplicatePairSurvivesRemovingOneComponent(t *testing.T) {
	const raw = `version: 2
name: Duplicate ignore
dataLayers:
  - name: extra
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: a
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
          collisionIgnore3d: { version: 1, bodyB: b }
      - id: b
        x: 0.5
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: extra_ignore
        dataLayers: [extra]
        components:
          collisionIgnore3d: { version: 1, bodyA: b, bodyB: a }
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	want := bodyPair(ps.Bodies3D["a"], ps.Bodies3D["b"])
	assertIgnoredPairs(t, ps.World3D, want)
	if err := built.SetDataLayer("extra", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("deactivate extra: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D, want)
}

func TestBuildPhysics3DIgnoresCollisionPairs(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(collisionIgnoreLegsYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewNode(""))
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	built3D, err := sceneformat.BuildPhysics3D(nodes, nil, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics3D: %v", err)
	}
	assertIgnoredPairs(t, built3D.World, bodyPair(built3D.Bodies["thigh_l"], built3D.Bodies["thigh_r"]))
}

func TestCollisionIgnore3DUnloadedLayerAppliesPairsNamingLaterSiblings(t *testing.T) {
	const raw = `version: 2
name: Unloaded rig
dataLayers:
  - name: rig
    state: unloaded
layers:
  - name: world
    space: world
    objects:
      - id: thigh_l
        dataLayers: [rig]
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
          collisionIgnore3d: { version: 1, bodyB: thigh_r }
      - id: thigh_r
        x: 0.5
        dataLayers: [rig]
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
`
	for _, path := range [][]sceneformat.DataLayerState{
		{sceneformat.DataLayerActive},
		{sceneformat.DataLayerLoaded, sceneformat.DataLayerActive},
	} {
		built, ps := buildPhysicsFromYAML(t, raw, nil)
		for _, state := range path {
			if err := built.SetDataLayer("rig", state); err != nil {
				t.Fatalf("SetDataLayer(rig, %v): %v", state, err)
			}
		}
		assertIgnoredPairs(t, ps.World3D, bodyPair(ps.Bodies3D["thigh_l"], ps.Bodies3D["thigh_r"]))
	}
}

func TestCollisionIgnore3DPairWaitsForBodiesInAnotherUnloadedLayer(t *testing.T) {
	const raw = `version: 2
name: Rules before legs
dataLayers:
  - name: rules
    state: unloaded
  - name: legs
    state: unloaded
layers:
  - name: world
    space: world
    objects:
      - id: legs_ignore
        dataLayers: [rules]
        components:
          collisionIgnore3d: { version: 1, bodyA: thigh_l, bodyB: thigh_r }
      - id: thigh_l
        dataLayers: [legs]
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: thigh_r
        x: 0.5
        dataLayers: [legs]
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	if err := built.SetDataLayer("rules", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("activate rules: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D)
	if err := built.SetDataLayer("legs", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("activate legs: %v", err)
	}
	assertIgnoredPairs(t, ps.World3D, bodyPair(ps.Bodies3D["thigh_l"], ps.Bodies3D["thigh_r"]))
}

func TestCollisionIgnore3DRuntimeNamingActiveNonBodyFails(t *testing.T) {
	const raw = `version: 2
name: Ignore names a marker
dataLayers:
  - name: rules
    state: unloaded
layers:
  - name: world
    space: world
    objects:
      - id: marker
      - id: thigh_l
        components:
          body3d: { version: 1, kind: dynamic }
          collider3d: { version: 1, shape: box }
      - id: bad_ignore
        dataLayers: [rules]
        components:
          collisionIgnore3d: { version: 1, bodyA: thigh_l, bodyB: marker }
`
	built, ps := buildPhysicsFromYAML(t, raw, nil)
	err := built.SetDataLayer("rules", sceneformat.DataLayerActive)
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Field != "bodyB" || !strings.Contains(ce.Msg, `unknown 3D body "marker"`) {
		t.Fatalf("SetDataLayer(rules) error = %v, want unknown 3D body \"marker\" on bodyB", err)
	}
	assertIgnoredPairs(t, ps.World3D)
}
