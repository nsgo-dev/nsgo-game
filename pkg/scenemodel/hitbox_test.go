package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// armModelGLTF encodes a skeleton of joints Hips and Arm, one metre above Hips, with an "Arm-capsulecolonly" capsule lying along the arm's +X under Arm, a "Pedestal-boxcolonly" box under no joint, and a one-second clip "raise" that turns Arm 90 degrees about +Z, so the capsule points up at its end.
func armModelGLTF(t *testing.T) []byte {
	t.Helper()
	data := cupModelGLTF(t, []any{
		map[string]any{"name": "Armature", "children": []int{1, 4}},
		map[string]any{"name": "Hips", "children": []int{2}},
		map[string]any{"name": "Arm", "translation": []float64{0, 1, 0}, "children": []int{3}},
		map[string]any{"name": "Arm-capsulecolonly", "mesh": 0, "translation": []float64{0.5, 0, 0}, "scale": []float64{1, 0.2, 0.2}},
		map[string]any{"name": "Pedestal-boxcolonly", "mesh": 0, "translation": []float64{0, -0.5, 0}},
	})
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["scenes"] = []any{map[string]any{"nodes": []int{0}}}
	doc["skins"] = []any{map[string]any{"joints": []int{1, 2}}}

	var bin bytes.Buffer
	s45 := float32(math.Sqrt2 / 2)
	for _, v := range []float32{0, 1, 0, 0, 0, 1, 0, 0, s45, s45} {
		if err := binary.Write(&bin, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	buffers := doc["buffers"].([]any)
	buf := len(buffers)
	doc["buffers"] = append(buffers, map[string]any{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())})
	views := doc["bufferViews"].([]any)
	doc["bufferViews"] = append(views,
		map[string]any{"buffer": buf, "byteOffset": 0, "byteLength": 8},
		map[string]any{"buffer": buf, "byteOffset": 8, "byteLength": 32},
	)
	accessors := doc["accessors"].([]any)
	doc["accessors"] = append(accessors,
		map[string]any{"bufferView": len(views), "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float64{0}, "max": []float64{1}},
		map[string]any{"bufferView": len(views) + 1, "componentType": 5126, "count": 2, "type": "VEC4"},
	)
	doc["animations"] = []any{map[string]any{
		"name":     "raise",
		"samplers": []any{map[string]any{"input": len(accessors), "output": len(accessors) + 1}},
		"channels": []any{map[string]any{"sampler": 0, "target": map[string]any{"node": 2, "path": "rotation"}}},
	}}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestBuildPhysicsHitboxesFollowAnimatedJoints checks #3882: a collider node under a skin joint becomes a hitbox that follows the joint as a clip plays, while a collider node under no joint stays on the object's body.
func TestBuildPhysicsHitboxesFollowAnimatedJoints(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: hero
        x: 5
        model: models/arm.gltf
        components:
          body3d: {version: 1, kind: kinematic}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/arm.gltf": &fstest.MapFile{Data: armModelGLTF(t)}}))
	if err != nil {
		t.Fatal(err)
	}
	ph, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	arm := ph.Hitboxes["hero/Arm"]
	if len(ph.Hitboxes) != 1 || arm == nil {
		t.Fatalf("hitboxes = %v, want only hero/Arm", ph.Hitboxes)
	}
	if arm.Tag != "hero/Arm" || !arm.Kinematic || !arm.IsTrigger || arm.Shape.Kind != physics3d.ShapeCapsule {
		t.Fatalf("hero/Arm = %+v, want a kinematic trigger capsule tagged hero/Arm", arm)
	}
	if body := ph.Bodies["hero"]; body == nil || body.Shape.Kind != physics3d.ShapeBox {
		t.Fatalf("hero body = %+v, want the pedestal box alone", body)
	}

	// hit casts a ray and returns where it first strikes a hitbox.
	hit := func(from, to physics3d.Vec3) (physics3d.Vec3, bool) {
		h, ok := ph.World.RaycastFirstLayerFilter(from, to, physics3d.LayerAll, func(h physics3d.RaycastHit) bool { return h.Body != nil && h.Body.Tag == "hero/Arm" })
		return h.Point, ok
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 0.02 }

	// At rest the arm lies along +X one metre up: a ray down through x = 5.6 meets its top at y = 1.1.
	if p, ok := hit(physics3d.Vec3{X: 5.6, Y: 5}, physics3d.Vec3{X: 5.6, Y: -5}); !ok || !near(p.Y, 1.1) {
		t.Fatalf("rest: downward ray hit %v (%v), want the arm's top at y = 1.1", p, ok)
	}

	player, err := anim3d.NewPlayer(built.Models["hero"].Doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := player.Play(0); err != nil {
		t.Fatal(err)
	}
	player.SetLoop(false)
	nodes := built.Models["hero"].Nodes
	for frame := 1; frame <= 60; frame++ {
		player.Seek(time.Duration(frame) * time.Second / 60)
		player.ApplyToNodes(nodes)
		ph.Step(time.Second / 60)
		// The arm turns by 1.5 degrees a frame about the joint at (5, 1, 0); a ray along its current direction, from beyond its tip, strikes the end of the capsule near the tip.
		a := float64(frame) * math.Pi / 120
		dir := physics3d.Vec3{X: float32(math.Cos(a)), Y: float32(math.Sin(a))}
		joint := physics3d.Vec3{X: 5, Y: 1}
		p, ok := hit(joint.Add(dir.Scale(3)), joint)
		if !ok {
			t.Fatalf("frame %d: no hit on the arm along its animated direction", frame)
		}
		if d := p.Sub(joint).Len(); !(d >= 0.9) || !(d <= 1.2) {
			t.Fatalf("frame %d: hit %v is %v from the joint, want the tip about 1 m out", frame, p, d)
		}
	}
	// Raised, the arm no longer lies under a ray down through x = 5.6, and stands up along +Y.
	if p, ok := hit(physics3d.Vec3{X: 5.6, Y: 5}, physics3d.Vec3{X: 5.6, Y: -5}); ok {
		t.Fatalf("raised: downward ray at x = 5.6 still hits the arm at %v", p)
	}
	if p, ok := hit(physics3d.Vec3{X: 7, Y: 1.6}, physics3d.Vec3{X: 3, Y: 1.6}); !ok || !near(p.X, 5.1) {
		t.Fatalf("raised: sideways ray hit %v (%v), want the arm's side at x = 5.1", p, ok)
	}

	// SyncHitboxes moves the hitbox to a pose applied without a step.
	player.Seek(0)
	player.ApplyToNodes(nodes)
	ph.SyncHitboxes()
	if p, ok := hit(physics3d.Vec3{X: 5.6, Y: 5}, physics3d.Vec3{X: 5.6, Y: -5}); !ok || !near(p.Y, 1.1) {
		t.Fatalf("after SyncHitboxes: downward ray hit %v (%v), want the arm's top at y = 1.1", p, ok)
	}
}

// skinnedModelGLTF encodes nodes under the single scene root node 0, with a skin whose joints are joints.
func skinnedModelGLTF(t *testing.T, nodes []any, joints []int) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(cupModelGLTF(t, nodes), &doc); err != nil {
		t.Fatal(err)
	}
	doc["scenes"] = []any{map[string]any{"nodes": []int{0}}}
	doc["skins"] = []any{map[string]any{"joints": joints}}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// buildHitboxScene builds a scene with the one object hero described by objectYAML (indented as an object's fields) drawing models/arm.gltf from model, and its physics.
func buildHitboxScene(t *testing.T, model []byte, objectYAML string) (*scenemodel.Built, *scenemodel.Physics) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: level\n    objects:\n      - id: hero\n        model: models/arm.gltf\n" + objectYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/arm.gltf": &fstest.MapFile{Data: model}}))
	if err != nil {
		t.Fatal(err)
	}
	ph, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return built, ph
}

// TestBuildPhysicsHitboxesFollowDynamicBody checks that after Step a dynamic body's hitbox sits where its joint is after the step moved the body, not where it was before.
func TestBuildPhysicsHitboxesFollowDynamicBody(t *testing.T) {
	built, ph := buildHitboxScene(t, armModelGLTF(t), "        components:\n          body3d: {version: 1, kind: dynamic}\n")
	arm := ph.Hitboxes["hero/Arm"]
	if arm == nil {
		t.Fatalf("hitboxes = %v, want hero/Arm", ph.Hitboxes)
	}
	joint := built.Models["hero"].Nodes[2]
	for frame := 1; frame <= 30; frame++ {
		ph.Step(time.Second / 60)
		want := joint.WorldTransform().Pos
		if d := (physics3d.Vec3{X: arm.Pos.X - want.X, Y: arm.Pos.Y - want.Y, Z: arm.Pos.Z - want.Z}).Len(); !(d <= 1e-4) {
			t.Fatalf("frame %d: hitbox at %v, joint at %v after Step", frame, arm.Pos, want)
		}
	}
	if y := ph.Bodies["hero"].Pos.Y; !(y <= -0.1) {
		t.Fatalf("hero body at y = %v after half a second, want it falling", y)
	}
}

// TestBuildPhysicsHitboxesPosedInBeforeStep checks that a skeleton posed only in BeforeStep, as SeekTo replays it, moves the hitbox.
func TestBuildPhysicsHitboxesPosedInBeforeStep(t *testing.T) {
	built, ph := buildHitboxScene(t, armModelGLTF(t), "        x: 5\n        components:\n          body3d: {version: 1, kind: kinematic}\n")
	player, err := anim3d.NewPlayer(built.Models["hero"].Doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := player.Play(0); err != nil {
		t.Fatal(err)
	}
	player.SetLoop(false)
	nodes := built.Models["hero"].Nodes
	ph.BeforeStep = func(at time.Duration) {
		player.Seek(at)
		player.ApplyToNodes(nodes)
	}
	if err := ph.SeekTo(time.Second); err != nil {
		t.Fatal(err)
	}
	h, ok := ph.World.RaycastFirstLayerFilter(physics3d.Vec3{X: 7, Y: 1.6}, physics3d.Vec3{X: 3, Y: 1.6}, physics3d.LayerAll, func(h physics3d.RaycastHit) bool { return h.Body != nil && h.Body.Tag == "hero/Arm" })
	if !ok || !(math.Abs(float64(h.Point.X-5.1)) <= 0.02) {
		t.Fatalf("after SeekTo: sideways ray hit %v (%v), want the raised arm's side at x = 5.1", h.Point, ok)
	}
}

// TestBuildPhysicsHitboxBoneRefs checks that each hitbox's Tag is the canonical node path of its joint, which Built.Node resolves: "#<index>" for a joint whose trimmed name is empty, starts with '#', or names another drawn node, such as a mesh named like its bone.
func TestBuildPhysicsHitboxBoneRefs(t *testing.T) {
	capsule := func(name string) map[string]any {
		return map[string]any{"name": name, "mesh": 0, "translation": []float64{0.5, 0, 0}, "scale": []float64{1, 0.2, 0.2}}
	}
	model := skinnedModelGLTF(t, []any{
		map[string]any{"name": "Armature", "children": []int{1, 2, 3, 4, 8}},
		map[string]any{"name": "Head", "translation": []float64{0, 2, 0}, "children": []int{5}},
		map[string]any{"translation": []float64{0, -1, 0}, "children": []int{6}},
		map[string]any{"name": " Arm ", "translation": []float64{0, 1, 0}, "children": []int{7}},
		map[string]any{"name": "Head", "mesh": 0},
		capsule("Head-capsulecolonly"),
		capsule("Leg-capsulecolonly"),
		capsule("Arm-capsulecolonly"),
		map[string]any{"name": "#1", "translation": []float64{0, 3, 0}, "children": []int{9}},
		capsule("Tail-capsulecolonly"),
	}, []int{1, 2, 3, 8})
	built, ph := buildHitboxScene(t, model, "        components:\n          body3d: {version: 1, kind: kinematic}\n")
	want := map[string]int{"hero/#1": 1, "hero/#2": 2, "hero/Arm": 3, "hero/#8": 8}
	if len(ph.Hitboxes) != len(want) {
		t.Fatalf("hitboxes = %v, want %v", ph.Hitboxes, want)
	}
	for tag, joint := range want {
		b := ph.Hitboxes[tag]
		if b == nil || b.Tag != tag {
			t.Fatalf("hitbox %s = %+v, want a body tagged %s", tag, b, tag)
		}
		if n := built.Node(tag); n == nil || n != built.Models["hero"].Nodes[joint] {
			t.Fatalf("Built.Node(%q) = %v, want joint node %d", tag, n, joint)
		}
	}

	// sceneformat.BuildPhysics3D names the bones by the same rules.
	w, err := sceneformat.BuildPhysics3D(&built.Nodes3D, nil, nil, scenemodel.NewAssets(fstest.MapFS{"models/arm.gltf": &fstest.MapFile{Data: model}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Hitboxes) != len(want) {
		t.Fatalf("BuildPhysics3D hitboxes = %+v, want %d", w.Hitboxes, len(want))
	}
	for _, h := range w.Hitboxes {
		tag := h.ObjectID + "/" + h.Bone
		if want[tag] != h.Joint || h.Body.Tag != tag {
			t.Fatalf("BuildPhysics3D hitbox %+v tagged %q, want joint %d's canonical path", h, h.Body.Tag, h.Joint)
		}
	}
}

// TestBuildPhysicsHitboxesOptions checks when an object gets hitboxes: not with modelColliders off, still with a collider3d beside its body3d, not for a modelNode selection rooted at a joint (whose nodes stay on the object's body, which that root is drawn on), and not for a joint whose rest transform shears (whose nodes stay on the body too).
func TestBuildPhysicsHitboxesOptions(t *testing.T) {
	t.Run("modelColliders off", func(t *testing.T) {
		_, ph := buildHitboxScene(t, armModelGLTF(t), "        components:\n          body3d: {version: 1, kind: kinematic, modelColliders: false}\n")
		if len(ph.Hitboxes) != 0 {
			t.Fatalf("hitboxes = %v, want none", ph.Hitboxes)
		}
	})
	t.Run("collider3d", func(t *testing.T) {
		_, ph := buildHitboxScene(t, armModelGLTF(t), "        components:\n          body3d: {version: 1, kind: kinematic}\n          collider3d: {version: 1, shape: sphere}\n")
		if ph.Hitboxes["hero/Arm"] == nil || len(ph.Hitboxes) != 1 {
			t.Fatalf("hitboxes = %v, want hero/Arm", ph.Hitboxes)
		}
		if body := ph.Bodies["hero"]; body == nil || body.Shape.Kind != physics3d.ShapeSphere {
			t.Fatalf("hero body = %+v, want collider3d's sphere", body)
		}
	})
	t.Run("modelNode joint", func(t *testing.T) {
		_, ph := buildHitboxScene(t, armModelGLTF(t), "        modelNode: Arm\n        components:\n          body3d: {version: 1, kind: kinematic}\n")
		if len(ph.Hitboxes) != 0 {
			t.Fatalf("hitboxes = %v, want none", ph.Hitboxes)
		}
		if body := ph.Bodies["hero"]; body == nil || body.Shape.Kind != physics3d.ShapeCapsule {
			t.Fatalf("hero body = %+v, want the arm capsule", body)
		}
	})
	t.Run("shear", func(t *testing.T) {
		model := skinnedModelGLTF(t, []any{
			map[string]any{"name": "Armature", "children": []int{1, 4}},
			map[string]any{"name": "Hips", "scale": []float64{2, 1, 1}, "children": []int{2}},
			map[string]any{"name": "Arm", "translation": []float64{0, 1, 0}, "rotation": []float64{0, 0, math.Sin(math.Pi / 8), math.Cos(math.Pi / 8)}, "children": []int{3}},
			map[string]any{"name": "Arm-capsulecolonly", "mesh": 0, "translation": []float64{0.5, 0, 0}, "scale": []float64{1, 0.2, 0.2}},
			map[string]any{"name": "Pedestal-boxcolonly", "mesh": 0, "translation": []float64{0, -0.5, 0}},
		}, []int{1, 2})
		_, ph := buildHitboxScene(t, model, "        components:\n          body3d: {version: 1, kind: kinematic}\n")
		if len(ph.Hitboxes) != 0 {
			t.Fatalf("hitboxes = %v, want none for a shearing joint", ph.Hitboxes)
		}
		if body := ph.Bodies["hero"]; body == nil || body.Shape.Kind != physics3d.ShapeCompound || len(body.Shape.Children) != 2 {
			t.Fatalf("hero body = %+v, want the pedestal and the arm's nodes compounded", body)
		}
	})
}
