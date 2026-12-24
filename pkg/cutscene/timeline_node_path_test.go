package cutscene_test

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type multiModelResolver map[string]*gltf.Document

func (r multiModelResolver) Model(p string) (*gltf.Document, error) {
	return r[p], nil
}

// buildSkinnedLegGLTF constructs a minimal glTF document with a 3-joint leg chain
// (node 0: Thigh at (0,1,0) -> node 1: Shin at (0,-0.5,0) -> node 2: Foot at (0,-0.5,0))
// and a skinned mesh (node 3: LegMesh) whose triangles sit along the thigh and shin
// and are weighted to joints 0, 1, 2.
func buildSkinnedLegGLTF() *gltf.Document {
	// Bind positions of joints in model space:
	// Thigh: (0, 1.0, 0), Shin: (0, 0.5, 0), Foot: (0, 0.0, 0)
	invBindThigh := math3d.Translate(math3d.Vec3{Y: -1.0})
	invBindShin := math3d.Translate(math3d.Vec3{Y: -0.5})
	invBindFoot := math3d.Mat4Identity()

	// Two quads (4 triangles) forming a leg strip from y=1.0 down to y=0.0.
	positions := []math3d.Vec3{
		{X: -0.08, Y: 1.0, Z: 0}, // 0: top-left (Thigh)
		{X: 0.08, Y: 1.0, Z: 0},  // 1: top-right (Thigh)
		{X: -0.08, Y: 0.5, Z: 0}, // 2: mid-left (Shin)
		{X: 0.08, Y: 0.5, Z: 0},  // 3: mid-right (Shin)
		{X: -0.08, Y: 0.0, Z: 0}, // 4: bot-left (Foot)
		{X: 0.08, Y: 0.0, Z: 0},  // 5: bot-right (Foot)
	}
	normals := []math3d.Vec3{
		{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
	}
	joints := [][4]uint16{
		{0, 0, 0, 0},
		{0, 0, 0, 0},
		{1, 0, 0, 0},
		{1, 0, 0, 0},
		{2, 0, 0, 0},
		{2, 0, 0, 0},
	}
	weights := []math3d.Vec4{
		{X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1},
	}
	indices := []uint32{0, 2, 1, 1, 2, 3, 2, 4, 3, 3, 4, 5}

	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 3}}},
		Nodes: []gltf.Node{
			{
				Name:        "Thigh",
				Parent:      -1,
				Children:    []int{1},
				Translation: math3d.Vec3{Y: 1.0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
			},
			{
				Name:        "Shin",
				Parent:      0,
				Children:    []int{2},
				Translation: math3d.Vec3{Y: -0.5},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
			},
			{
				Name:        "Foot",
				Parent:      1,
				Translation: math3d.Vec3{Y: -0.5},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
			},
			{
				Name:     "LegMesh",
				Parent:   -1,
				Mesh:     0,
				Skin:     0,
				Camera:   -1,
				Light:    -1,
				Rotation: math3d.QuatIdentity(),
				Scale:    math3d.Vec3One(),
			},
		},
		Meshes: []gltf.Mesh{{
			Name: "Leg",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeTriangles,
				Positions: positions,
				Normals:   normals,
				Joints0:   joints,
				Weights0:  weights,
				Indices:   indices,
				Material:  -1,
			}},
		}},
		Skins: []gltf.Skin{{
			Name:                "LegSkin",
			Joints:              []int{0, 1, 2},
			InverseBindMatrices: []math3d.Mat4{invBindThigh, invBindShin, invBindFoot},
		}},
	}
}

// TestTimeline3DNodePathIKReproSkinnedModel verifies issue #3598's repro: a skinned glTF
// placed on scene object "hero" with joints Thigh -> Shin -> Foot is posed by an ik track
// using hero/Thigh, hero/Shin, hero/Foot targeting scene object "pedal", without any
// caller-supplied Scene3DTarget.Node callback, and the skinned mesh deforms and renders to follow.
func TestTimeline3DNodePathIKReproSkinnedModel(t *testing.T) {
	const (
		width  = 96
		height = 96
	)
	rig := buildSkinnedLegGLTF()
	sceneYAML := `version: 4
name: SkinnedIKRepro
layers:
  - name: main
    objects:
      - id: cam
        x: 0
        "y": 0.6
        posZ: 2.2
        camera:
          fov: 45
          current: true
      - id: sun
        "y": 3
        rotX: -0.6
        light:
          kind: directional
      - id: hero
        model: rig.glb
      - id: pedal
        x: 0.35
        "y": 0.35
        posZ: 0
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), multiModelResolver{"rig.glb": rig})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var skinnedDrawable *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "hero" && d.Skin != nil {
			skinnedDrawable = d
			break
		}
	}
	if skinnedDrawable == nil {
		t.Fatal("expected skinned drawable on hero")
	}

	cutYAML := `version: 2
kind: timeline
scene: repro.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hero/Thigh
    lower: hero/Shin
    end: hero/Foot
    clips:
      - {start: 0s, duration: 2s, target: pedal, pole: [0, 0.5, 1]}
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse cutscene: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	// No Scene3DTarget.Node callback: Built resolves hero/Thigh, hero/Shin, hero/Foot by default.
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	renderFrame := func() *image.RGBA {
		cam, ok := built.ActiveCamera(float32(width) / float32(height))
		if !ok {
			t.Fatal("ActiveCamera returned false")
		}
		r.SetViewport(float32(width), float32(height))
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "nodepath.ik.repro",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x111827))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	// Render rest pose before Seek.
	restImg := renderFrame()
	restFootVert := skinnedDrawable.Parts[0].Mesh.Positions[4]
	restJointMats := skinnedDrawable.Skin.JointMatrices(nil, skinnedDrawable.Node)
	restSkinnedPos, _ := render3d.SkinVertex(restFootVert, math3d.Vec3{Z: 1}, skinnedDrawable.Parts[0].Skin.Joints[4], skinnedDrawable.Parts[0].Skin.Weights[4], restJointMats)
	assertVec3Near(t, "rest foot vertex", restSkinnedPos, math3d.Vec3{X: -0.08, Y: 0, Z: 0}, 1e-4)

	// Seek to t=1s: Foot joint must reach pedal at (0.35, 0.35, 0), and skinned mesh must follow.
	tl.Seek(time.Second)
	footNode := built.Node("hero/Foot")
	footWorld := footNode.WorldMatrix().TransformPoint(math3d.Vec3Zero())
	assertVec3Near(t, "posed Foot world pos", footWorld, math3d.Vec3{X: 0.35, Y: 0.35, Z: 0}, 1e-3)

	posedJointMats := skinnedDrawable.Skin.JointMatrices(nil, skinnedDrawable.Node)
	posedSkinnedPos, _ := render3d.SkinVertex(restFootVert, math3d.Vec3{Z: 1}, skinnedDrawable.Parts[0].Skin.Joints[4], skinnedDrawable.Parts[0].Skin.Weights[4], posedJointMats)
	// Vertex 4 was at (-0.08, 0, 0) relative to Foot; after posing it must move close to pedal (distance <= 0.1).
	if dist := posedSkinnedPos.Dist(math3d.Vec3{X: 0.35, Y: 0.35, Z: 0}); !(dist <= 0.1) {
		t.Fatalf("skinned foot vertex = %v (dist %v from pedal), expected to follow Foot joint", posedSkinnedPos, dist)
	}

	posedImg := renderFrame()
	if bytes.Equal(restImg.Pix, posedImg.Pix) {
		t.Fatal("rendered skinned mesh pixels did not change after IK posed model joints")
	}

	// Reset restores joints and skin to rest pose, and re-seeking reproduces identical pixels.
	tl.Reset()
	resetFootWorld := footNode.WorldMatrix().TransformPoint(math3d.Vec3Zero())
	assertVec3Near(t, "reset Foot world pos", resetFootWorld, math3d.Vec3{X: 0, Y: 0, Z: 0}, 1e-4)
	tl.Seek(time.Second)
	posedAgain := renderFrame()
	if !bytes.Equal(posedImg.Pix, posedAgain.Pix) {
		t.Fatal("re-seeking after Reset produced different rendered pixels")
	}
}

// TestTimeline3DNodePathAnimationTrack verifies animation tracks targeting glTF model nodes
// by name ("hero/Thigh"), by index ("hero/#1"), and from inner resource track targets ("hero/#2").
func TestTimeline3DNodePathAnimationTrack(t *testing.T) {
	rig := buildSkinnedLegGLTF()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "rig.glb"}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), multiModelResolver{"rig.glb": rig})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	anims := map[string]*resource.Animation{
		"anims/thigh.anim.yaml": {
			Header: resource.Header{Type: "animation", Version: 1},
			Length: 1,
			Tracks: []resource.Track{
				{Property: "rotX", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: float32(math.Pi / 2)}}},
				{Property: "y", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 1.5}}},
				{Target: "hero/#2", Property: "scaleY", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 2}}},
			},
		},
		"anims/shin.anim.yaml": {
			Header: resource.Header{Type: "animation", Version: 1},
			Length: 1,
			Tracks: []resource.Track{
				{Property: "rotZ", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 0.5}}},
			},
		},
	}

	cutYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 1s, animation: anims/thigh.anim.yaml}
  - kind: animation
    target: hero/#1
    clips:
      - {start: 0s, duration: 1s, animation: anims/shin.anim.yaml}
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built},
		LoadAnimation: func(p string) (*resource.Animation, error) { return anims[p], nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	thigh := built.Node("hero/Thigh")
	shin := built.Node("hero/#1")
	foot := built.Node("hero/#2")

	// Halfway through clip (t=500ms).
	tl.Seek(500 * time.Millisecond)
	assertVec3Near(t, "thigh pos at 0.5s", thigh.Local.Pos, math3d.Vec3{X: 0, Y: 1.25, Z: 0}, 1e-4)
	wantThighRot := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, float32(math.Pi/4))
	if dot := math.Abs(float64(thigh.Local.Rot.Dot(wantThighRot))); !(dot >= 0.9999) {
		t.Fatalf("thigh rot = %v, want %v (dot=%v)", thigh.Local.Rot, wantThighRot, dot)
	}
	wantShinRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.25)
	if dot := math.Abs(float64(shin.Local.Rot.Dot(wantShinRot))); !(dot >= 0.9999) {
		t.Fatalf("shin rot = %v, want %v (dot=%v)", shin.Local.Rot, wantShinRot, dot)
	}
	assertVec3Near(t, "foot scale at 0.5s", foot.Local.Scale, math3d.Vec3{X: 1, Y: 1.5, Z: 1}, 1e-4)

	// After clip ends (t=1.5s, hold: false), all three nodes restore to rest transforms.
	tl.Seek(1500 * time.Millisecond)
	assertVec3Near(t, "thigh pos restored", thigh.Local.Pos, math3d.Vec3{X: 0, Y: 1, Z: 0}, 1e-4)
	assertVec3Near(t, "foot scale restored", foot.Local.Scale, math3d.Vec3One(), 1e-4)
	if dot := math.Abs(float64(shin.Local.Rot.Dot(math3d.QuatIdentity()))); !(dot >= 0.9999) {
		t.Fatalf("shin rot not restored: %v", shin.Local.Rot)
	}
}

// TestTimeline3DNodePathAimCopyParentAndMore verifies aim, copy, parent, spring, driver,
// camera, and activation tracks with model node paths (including instanced object IDs).
func TestTimeline3DNodePathAimCopyParentAndMore(t *testing.T) {
	rig := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1, 2, 5, 6}}},
		Nodes: []gltf.Node{
			{Name: "Head", Parent: -1, Translation: math3d.Vec3{Y: 1.5}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Hand", Parent: -1, Translation: math3d.Vec3{X: 0.5, Y: 1.0}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Tail0", Parent: -1, Children: []int{3}, Translation: math3d.Vec3{Y: 0.8}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Tail1", Parent: 2, Children: []int{4}, Translation: math3d.Vec3{Z: 0.4}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Tail2", Parent: 3, Translation: math3d.Vec3{Z: 0.4}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Bone.001", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "Accessory", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "squad_1/hero", Model: "rig.glb"},
				{ID: "lamp", X: 0, Y: 1.5, PosZ: 4},
				{ID: "handle", X: 2, Y: 3, PosZ: 1},
				{ID: "sword", X: 5, Y: 0, PosZ: 0},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), multiModelResolver{"rig.glb": rig})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	cutYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: aim
    target: squad_1/hero/Head
    clips:
      - {start: 0s, duration: 2s, target: lamp}
  - kind: copy
    target: squad_1/hero/Hand
    clips:
      - {start: 0s, duration: 2s, target: handle, location: xyz}
  - kind: parent
    target: sword
    clips:
      - {start: 0s, duration: 2s, parent: squad_1/hero/Hand, keepWorld: false, pos: [0, 1, 0]}
  - kind: spring
    root: squad_1/hero/Tail0
    tip: squad_1/hero/Tail2
    spring:
      stiffness: 10
      drag: 0.1
      gravity: [0, -9.8, 0]
    clips:
      - {start: 0s, duration: 2s}
  - kind: driver
    target: squad_1/hero/Bone.001
    property: x
    vars:
      hand_x: squad_1/hero/Hand.x
    expr: "hand_x + 1"
    clips:
      - {start: 0s, duration: 2s}
  - kind: activation
    target: squad_1/hero/Accessory
    clips:
      - {start: 1s, duration: 1s}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0, 2, 5], target: squad_1/hero/Head}
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	tl.Seek(500 * time.Millisecond)

	// Aim: Head at (0, 1.5, 0) aims its forward (-Z) at lamp at (0, 1.5, 4) -> +Z.
	head := built.Node("squad_1/hero/Head")
	headFwd := head.WorldTransform().Rot.RotateVec3(math3d.Vec3Forward())
	assertVec3Near(t, "Head forward aiming at lamp", headFwd, math3d.Vec3{Z: 1}, 1e-3)

	// Copy: Hand copies world position of handle (2, 3, 1).
	hand := built.Node("squad_1/hero/Hand")
	assertVec3Near(t, "Hand copied handle pos", hand.WorldMatrix().TransformPoint(math3d.Vec3Zero()), math3d.Vec3{X: 2, Y: 3, Z: 1}, 1e-3)

	// Parent: sword follows Hand's posed world pos (2, 3, 1) + [0, 1, 0] = (2, 4, 1) — note parent runs before copy in applyPose3D,
	// so sword follows Hand's pre-copy pos (0.5, 1, 0) + (0, 1, 0) = (0.5, 2, 0).
	sword := built.Node("sword")
	assertVec3Near(t, "sword parented to Hand", sword.WorldMatrix().TransformPoint(math3d.Vec3Zero()), math3d.Vec3{X: 0.5, Y: 2, Z: 0}, 1e-3)

	// Spring: gravity (-Y) pulls Tail2 below its initial Y=0.8 (verifies Tail1 intermediate node was auto-resolved!).
	tail2 := built.Node("squad_1/hero/Tail2")
	if y := tail2.WorldMatrix().TransformPoint(math3d.Vec3Zero()).Y; !(y < 0.79) {
		t.Fatalf("spring Tail2 Y = %v, expected gravity droop below 0.79", y)
	}

	// Driver: Bone.001.x = Hand's initial x (0.5) + 1 = 1.5 (driver runs before copy).
	bone001 := built.Node("squad_1/hero/Bone.001")
	if !(math.Abs(float64(bone001.Local.Pos.X-1.5)) <= 1e-4) {
		t.Fatalf("driver Bone.001.x = %v, want 1.5", bone001.Local.Pos.X)
	}

	// Activation: Accessory hidden at 0.5s, visible at 1.5s.
	acc := built.Node("squad_1/hero/Accessory")
	if acc.Visible {
		t.Fatal("Accessory should be hidden at 0.5s")
	}
	tl.Seek(1500 * time.Millisecond)
	if !acc.Visible {
		t.Fatal("Accessory should be visible at 1.5s")
	}

	// Camera shot looked at Head.
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("expected active 3D camera")
	}
	assertVec3Near(t, "camera pos", cam.Pos, math3d.Vec3{X: 0, Y: 2, Z: 5}, 1e-4)
}

func TestTimeline3DNodePathAliasedSelfCycleRefused(t *testing.T) {
	rig := buildSkinnedLegGLTF()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "rig.glb"}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), multiModelResolver{"rig.glb": rig})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cutYAML := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: parent
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 1s, parent: hero/#0}
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("NewTimelinePlayer err = %v, want cycle error for hero/Thigh parented to hero/#0", err)
	}
}

func TestParseRejectsMalformedNodePaths(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "trailing slash in ik upper",
			yaml: "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    upper: hero/\n    lower: hero/Shin\n    end: hero/Foot\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 0, 1]}\n",
		},
		{
			name: "leading slash in animation target",
			yaml: "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: /Thigh\n    clips:\n      - {start: 0s, duration: 1s, animation: a.anim.yaml}\n",
		},
		{
			name: "blank segment in aim clip target",
			yaml: "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: aim\n    target: hero/Head\n    clips:\n      - {start: 0s, duration: 1s, target: \"hero/ \"}\n",
		},
		{
			name: "trailing slash in parent clip",
			yaml: "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: parent\n    target: sword\n    clips:\n      - {start: 0s, duration: 1s, parent: hero/}\n",
		},
		{
			name: "leading slash in driver vars",
			yaml: "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: driver\n    target: hero/Thigh\n    property: rotX\n    vars:\n      v: /Thigh.rotX\n    expr: \"v\"\n    clips:\n      - {start: 0s, duration: 1s}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cutscene.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("Parse succeeded for %s, expected error", tc.name)
			}
		})
	}
}
