package scenemodel_test

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// makeSkinnedMorphGLTF builds an in-memory glTF model with:
//   - Node 0 ("Root"): mesh node skinned to Joint0 & Joint1, with 2 morph targets ("Blink", "Smile")
//   - Node 1 ("Joint0"): root bone at origin
//   - Node 2 ("Joint1"): child bone at (0, 1, 0)
//   - Animation "Idle" (duration 1s): rotates Joint1 around Z from 0.4 rad (t=0) -> 1.2 rad (t=0.5) -> 0.4 rad (t=1.0),
//     so even at t=0 its pose differs clearly from the identity bind pose.
//   - Animation "FaceBlink" (duration 1s): drives Node 0 morph weights from [0.25, 0.0] (t=0) -> [1.0, 0.5] (t=0.5) -> [0.25, 0.0] (t=1.0).
func makeSkinnedMorphGLTF() *gltf.Document {
	q0 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)
	qMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Name: "Scene", Roots: []int{0, 1}}},
		Nodes: []gltf.Node{
			{
				Name:        "Root",
				Parent:      -1,
				Mesh:        0,
				Skin:        0,
				Camera:      -1,
				Light:       -1,
				Translation: math3d.Vec3{},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
			},
			{
				Name:        "Joint0",
				Parent:      -1,
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Children:    []int{2},
				Translation: math3d.Vec3{},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
			},
			{
				Name:        "Joint1",
				Parent:      1,
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Translation: math3d.Vec3{Y: 1},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
			},
		},
		Meshes: []gltf.Mesh{{
			Name:    "CharacterMesh",
			Weights: []float32{0, 0},
			Extras:  json.RawMessage(`{"targetNames":["Blink","Smile"]}`),
			Primitives: []gltf.Primitive{{
				Mode:     gltf.ModeTriangles,
				Material: -1,
				Positions: []math3d.Vec3{
					{X: -0.5, Y: 0, Z: 0},
					{X: 0.5, Y: 0, Z: 0},
					{X: 0, Y: 1, Z: 0},
				},
				Normals: []math3d.Vec3{
					{Z: 1},
					{Z: 1},
					{Z: 1},
				},
				Indices:  []uint32{0, 1, 2},
				Joints0:  [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {1, 0, 0, 0}},
				Weights0: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
				Targets: []gltf.MorphTarget{
					{Positions: []math3d.Vec3{{Y: 0.1}, {Y: 0.1}, {Y: 0.2}}},
					{Positions: []math3d.Vec3{{X: 0.1}, {X: -0.1}, {Y: 0.05}}},
				},
			}},
		}},
		Skins: []gltf.Skin{{
			Name:   "Armature",
			Joints: []int{1, 2},
			InverseBindMatrices: []math3d.Mat4{
				math3d.Mat4Identity(),
				math3d.Translate(math3d.Vec3{Y: -1}),
			},
		}},
		Animations: []gltf.Animation{
			{
				Name:     "Idle",
				Duration: 1.0,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    2,
					Path:          gltf.PathRotation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 0.5, 1.0},
					Values: []float32{
						q0.X, q0.Y, q0.Z, q0.W,
						qMid.X, qMid.Y, qMid.Z, qMid.W,
						q0.X, q0.Y, q0.Z, q0.W,
					},
					Stride: 4,
				}},
			},
			{
				Name:     "FaceBlink",
				Duration: 1.0,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    0,
					Path:          gltf.PathWeights,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 0.5, 1.0},
					Values: []float32{
						0.25, 0.0,
						1.0, 0.5,
						0.25, 0.0,
					},
					Stride: 2,
				}},
			},
		},
	}
}

type gltfAnimModelResolver map[string]*gltf.Document

func (m gltfAnimModelResolver) Model(path string) (*gltf.Document, error) {
	doc, ok := m[path]
	if !ok {
		return nil, errors.New("model not found: " + path)
	}
	return doc, nil
}

func quatAngleBetween(a, b math3d.Quat) float64 {
	dot := math.Abs(float64(a.Norm().Dot(b.Norm())))
	if dot > 1 {
		dot = 1
	}
	return 2 * math.Acos(dot)
}

func TestGLTFAnimationBuildPoseAndLoopPlayMode(t *testing.T) {
	models := gltfAnimModelResolver{"hero.glb": makeSkinnedMorphGLTF()}
	const yamlSrc = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            loop: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ga := built.GLTFAnimation("hero")
	if ga == nil {
		t.Fatal("GLTFAnimation(\"hero\") = nil")
	}
	if !ga.Playing() {
		t.Fatal("expected autoPlay=true animation to be Playing")
	}

	joint1 := built.Models["hero"].Nodes[2]
	if joint1 == nil {
		t.Fatal("Joint1 node missing")
	}
	wantAt0 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); !(ang <= 1e-4) {
		t.Fatalf("build-time pose at t=0: Joint1 rot angle diff = %v rad, want ~0 (rot=%v)", ang, joint1.Local.Rot)
	}

	// Step to t=0.5s: Joint1 should reach 1.2 rad.
	built.StepAnimations(500 * time.Millisecond)
	wantAtMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); !(ang <= 1e-4) {
		t.Fatalf("pose at t=0.5s: Joint1 rot angle diff = %v rad, want ~0", ang)
	}

	// Step another 0.5s (total 1.0s): wraps cleanly back to t=0 pose (0.4 rad).
	built.StepAnimations(500 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); !(ang <= 1e-4) {
		t.Fatalf("pose after loop wrap at t=1.0s: Joint1 rot angle diff = %v rad, want ~0", ang)
	}
	if !ga.Playing() {
		t.Fatal("looping animation stopped playing after wrap")
	}

	// Step another 0.5s (total 1.5s): reaches peak 1.2 rad again.
	built.StepAnimations(500 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); !(ang <= 1e-4) {
		t.Fatalf("pose after second half-cycle at t=1.5s: Joint1 rot angle diff = %v rad, want ~0", ang)
	}
}

func TestGLTFAnimationStartTimeAutoPlayAndNonLooping(t *testing.T) {
	models := gltfAnimModelResolver{"hero.glb": makeSkinnedMorphGLTF()}
	const yamlSrc = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            loop: false
            autoPlay: false
            startTime: 0.5
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ga := built.GLTFAnimation("hero")
	if ga == nil {
		t.Fatal("GLTFAnimation(\"hero\") = nil")
	}
	if ga.Playing() {
		t.Fatal("autoPlay=false animation should not be playing initially")
	}

	joint1 := built.Models["hero"].Nodes[2]
	wantAtMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); !(ang <= 1e-4) {
		t.Fatalf("build-time pose at startTime=0.5: angle diff = %v rad, want ~0", ang)
	}

	// Stepping while autoPlay=false must leave the pose unchanged.
	built.StepAnimations(250 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); !(ang <= 1e-4) {
		t.Fatalf("pose changed while paused: angle diff = %v rad", ang)
	}

	// Play and step past clip end: non-looping clip reaches t=1.0 pose and stops.
	ga.Play()
	built.StepAnimations(600 * time.Millisecond)
	wantAtEnd := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtEnd); !(ang <= 1e-4) {
		t.Fatalf("pose at clip end: angle diff = %v rad, want ~0", ang)
	}
	if ga.Playing() {
		t.Fatal("non-looping animation should stop playing after reaching end")
	}
}

func TestGLTFAnimationMultipleClipsComposeWithoutClobbering(t *testing.T) {
	models := gltfAnimModelResolver{"hero.glb": makeSkinnedMorphGLTF()}
	const yamlSrc = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: [Idle, FaceBlink]
            loop: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	joint1 := built.Models["hero"].Nodes[2]
	meshNode := built.Models["hero"].Nodes[0]
	d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](meshNode, scenemodel.AttachmentKey)
	if !ok {
		t.Fatal("Root mesh drawable missing")
	}

	// At t=0 (build time): both skeleton clip and morph clip are applied.
	wantAt0 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); !(ang <= 1e-4) {
		t.Fatalf("build-time Joint1 rot diff = %v rad, want ~0", ang)
	}
	w0 := d.MorphWeights()
	if len(w0) != 2 || !(math.Abs(float64(w0[0]-0.25)) <= 1e-4) || !(math.Abs(float64(w0[1]-0.0)) <= 1e-4) {
		t.Fatalf("build-time morph weights = %v, want [0.25 0]", w0)
	}

	// Step to t=0.5s: both skeleton joint and morph weights advance together.
	built.StepAnimations(500 * time.Millisecond)
	wantAtMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); !(ang <= 1e-4) {
		t.Fatalf("t=0.5s Joint1 rot diff = %v rad, want ~0", ang)
	}
	wMid := d.MorphWeights()
	if len(wMid) != 2 || !(math.Abs(float64(wMid[0]-1.0)) <= 1e-4) || !(math.Abs(float64(wMid[1]-0.5)) <= 1e-4) {
		t.Fatalf("t=0.5s morph weights = %v, want [1 0.5]", wMid)
	}

	// Built.SeekTime also seeks both clips deterministically.
	built.SeekTime(0)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); !(ang <= 1e-4) {
		t.Fatalf("SeekTime(0) Joint1 rot diff = %v rad, want ~0", ang)
	}
	wSeek := d.MorphWeights()
	if len(wSeek) != 2 || !(math.Abs(float64(wSeek[0]-0.25)) <= 1e-4) || !(math.Abs(float64(wSeek[1]-0.0)) <= 1e-4) {
		t.Fatalf("SeekTime(0) morph weights = %v, want [0.25 0]", wSeek)
	}
}

func TestGLTFAnimationUnknownClipListsAvailable(t *testing.T) {
	models := gltfAnimModelResolver{"hero.glb": makeSkinnedMorphGLTF()}
	const yamlSrc = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: MissingClip
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = scenemodel.Build(doc, scene3d.NewScene().Root(), models)
	if err == nil {
		t.Fatal("Build succeeded for unknown clip name, want error")
	}
	if !errors.Is(err, anim3d.ErrAnimationNotFound) {
		t.Fatalf("error does not wrap anim3d.ErrAnimationNotFound: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"MissingClip", "Idle", "FaceBlink"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestGLTFAnimationErrorsWithoutModelOrAnimations(t *testing.T) {
	// Object without model.
	const noModel = `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
        components:
          gltfAnimation:
            clip: Idle
`
	doc, err := sceneformat.Parse([]byte(noModel))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil); err == nil || !strings.Contains(err.Error(), "requires a glTF model") {
		t.Fatalf("Build without model err = %v, want requires a glTF model", err)
	}

	// Model with no named animations.
	noAnimModel := makeSkinnedMorphGLTF()
	noAnimModel.Animations = nil
	models := gltfAnimModelResolver{"static.glb": noAnimModel}
	const noAnims = `version: 4
layers:
  - name: world
    objects:
      - id: prop
        model: static.glb
        components:
          gltfAnimation:
            clip: Idle
`
	doc2, err := sceneformat.Parse([]byte(noAnims))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := scenemodel.Build(doc2, scene3d.NewScene().Root(), models); err == nil || !strings.Contains(err.Error(), "no named animations") {
		t.Fatalf("Build without named animations err = %v, want no named animations", err)
	}

	// Programmatically constructed ObjectDoc omitting clip fails cleanly in Build.
	omittedClipDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "hero",
				Model: "hero.glb",
				Components: map[string]any{
					sceneformat.GLTFAnimationComponentName: map[string]any{"loop": true},
				},
			}},
		}},
	}
	if _, err := scenemodel.Build(omittedClipDoc, scene3d.NewScene().Root(), gltfAnimModelResolver{"hero.glb": makeSkinnedMorphGLTF()}); err == nil || !strings.Contains(err.Error(), "requires") {
		t.Fatalf("Build with omitted clip err = %v, want error", err)
	}
}

func TestGLTFAnimationReverseAndZeroSpeed(t *testing.T) {
	// Non-symmetric clip so forward vs reverse is unambiguous:
	// t=0 -> 0.2 rad, t=0.5 -> 0.8 rad, t=1.0 -> 1.6 rad.
	makeAsymmetric := func() *gltf.Document {
		doc := makeSkinnedMorphGLTF()
		q0 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.2)
		qMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.8)
		qEnd := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.6)
		doc.Animations[0].Channels[0].Values = []float32{
			q0.X, q0.Y, q0.Z, q0.W,
			qMid.X, qMid.Y, qMid.Z, qMid.W,
			qEnd.X, qEnd.Y, qEnd.Z, qEnd.W,
		}
		return doc
	}
	q0 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.2)
	qMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.8)
	qEnd := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.6)

	t.Run("non-looping reverse with omitted startTime starts at Duration", func(t *testing.T) {
		models := gltfAnimModelResolver{"hero.glb": makeAsymmetric()}
		const src = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            loop: false
            speed: -1
`
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ga := built.GLTFAnimation("hero")
		j1 := built.Models["hero"].Nodes[2]

		// At build time, omitted startTime with loop=false & speed<0 starts at Duration (1.6 rad).
		if ang := quatAngleBetween(j1.Local.Rot, qEnd); !(ang <= 1e-4) {
			t.Fatalf("build pose = %v, want qEnd (angle diff %v)", j1.Local.Rot, ang)
		}
		if !ga.Playing() {
			t.Fatal("expected Playing() == true at build time")
		}

		// Step 0.5s backward -> reaches t=0.5 (0.8 rad).
		built.StepAnimations(500 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("step 0.5s backward angle diff = %v, want ~0", ang)
		}
		if !ga.Playing() {
			t.Fatal("expected still playing at midpoint")
		}

		// Step another 0.5s backward -> reaches t=0 (0.2 rad) and stops.
		built.StepAnimations(500 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, q0); !(ang <= 1e-4) {
			t.Fatalf("step 1.0s backward angle diff = %v, want ~0", ang)
		}
		if ga.Playing() {
			t.Fatal("expected non-looping reverse animation to stop at t=0")
		}

		// SeekTime also starts from Duration and plays backward.
		built.SeekTime(0)
		if ang := quatAngleBetween(j1.Local.Rot, qEnd); !(ang <= 1e-4) {
			t.Fatalf("SeekTime(0) angle diff = %v, want ~0", ang)
		}
		built.SeekTime(500 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("SeekTime(0.5s) angle diff = %v, want ~0", ang)
		}
		built.SeekTime(time.Second)
		if ang := quatAngleBetween(j1.Local.Rot, q0); !(ang <= 1e-4) {
			t.Fatalf("SeekTime(1s) angle diff = %v, want ~0", ang)
		}
	})

	t.Run("looping reverse wraps cleanly", func(t *testing.T) {
		models := gltfAnimModelResolver{"hero.glb": makeAsymmetric()}
		const src = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            loop: true
            speed: -1
`
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		j1 := built.Models["hero"].Nodes[2]
		if ang := quatAngleBetween(j1.Local.Rot, q0); !(ang <= 1e-4) {
			t.Fatalf("build pose at t=0 angle diff = %v", ang)
		}
		// Step 0.5s backward from 0 wraps to 0.5s (qMid).
		built.StepAnimations(500 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("step 0.5s reverse wrap angle diff = %v", ang)
		}
		built.SeekTime(500 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("SeekTime(0.5s) reverse wrap angle diff = %v", ang)
		}
	})

	t.Run("zero speed freezes at startTime", func(t *testing.T) {
		models := gltfAnimModelResolver{"hero.glb": makeAsymmetric()}
		const src = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            speed: 0
            startTime: 0.5
`
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		j1 := built.Models["hero"].Nodes[2]
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("build pose at startTime=0.5 angle diff = %v", ang)
		}
		built.StepAnimations(400 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("StepAnimations with speed=0 moved pose: angle diff = %v", ang)
		}
		built.SeekTime(400 * time.Millisecond)
		if ang := quatAngleBetween(j1.Local.Rot, qMid); !(ang <= 1e-4) {
			t.Fatalf("SeekTime with speed=0 moved pose: angle diff = %v", ang)
		}
	})
}

func TestGLTFAnimationPointersAndChannelPrecedence(t *testing.T) {
	docModel := makeSkinnedMorphGLTF()
	docModel.Materials = []gltf.Material{{
		Name:            "Mat",
		BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		RoughnessFactor: 1,
	}}
	docModel.Meshes[0].Primitives[0].Material = 0

	// Clip "PointerClip" uses KHR_animation_pointer for both /nodes/0/translation and /materials/0/pbrMetallicRoughness/baseColorFactor.
	// Clip "RotClip" rotates Node 0 (disjoint TRS channel on the same node) and overrides Joint1 rotation (same channel as Idle).
	qNode := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.7)
	qOverride := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.9)
	docModel.Animations = append(docModel.Animations,
		gltf.Animation{
			Name:     "PointerClip",
			Duration: 1.0,
			Pointers: []gltf.PointerChannel{
				{
					Pointer:       "/nodes/0/translation",
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 1.0},
					Values:        []float32{1, 2, 3, 5, 6, 7},
					Stride:        3,
				},
				{
					Pointer:       "/materials/0/pbrMetallicRoughness/baseColorFactor",
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 1.0},
					Values:        []float32{0.2, 0.4, 0.6, 1.0, 0.8, 0.2, 0.1, 1.0},
					Stride:        4,
				},
			},
		},
		gltf.Animation{
			Name:     "RotClip",
			Duration: 1.0,
			Channels: []gltf.AnimationChannel{
				{
					TargetNode:    0,
					Path:          gltf.PathRotation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 1.0},
					Values:        []float32{qNode.X, qNode.Y, qNode.Z, qNode.W, qNode.X, qNode.Y, qNode.Z, qNode.W},
					Stride:        4,
				},
				{
					TargetNode:    2,
					Path:          gltf.PathRotation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0.0, 1.0},
					Values:        []float32{qOverride.X, qOverride.Y, qOverride.Z, qOverride.W, qOverride.X, qOverride.Y, qOverride.Z, qOverride.W},
					Stride:        4,
				},
			},
		},
	)

	models := gltfAnimModelResolver{"hero.glb": docModel}
	const src = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: [Idle, PointerClip, RotClip]
            loop: true
`
	sceneDoc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rootNode := built.Models["hero"].Nodes[0]
	joint1 := built.Models["hero"].Nodes[2]
	d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](rootNode, scenemodel.AttachmentKey)
	if !ok || len(d.Parts) == 0 {
		t.Fatal("Root drawable/parts missing")
	}

	// Build-time t=0: PointerClip sets Node 0 Pos=(1,2,3) & Material BaseColor=(0.2,0.4,0.6,1),
	// RotClip sets Node 0 Rot=qNode without clobbering Pos, and overrides Idle on Joint1 Rot=qOverride.
	if !(math.Abs(float64(rootNode.Local.Pos.X-1)) <= 1e-4) || !(math.Abs(float64(rootNode.Local.Pos.Y-2)) <= 1e-4) || !(math.Abs(float64(rootNode.Local.Pos.Z-3)) <= 1e-4) {
		t.Fatalf("build Node0 Pos = %v, want (1,2,3)", rootNode.Local.Pos)
	}
	if ang := quatAngleBetween(rootNode.Local.Rot, qNode); !(ang <= 1e-4) {
		t.Fatalf("build Node0 Rot diff = %v, want ~0", ang)
	}
	if ang := quatAngleBetween(joint1.Local.Rot, qOverride); !(ang <= 1e-4) {
		t.Fatalf("build Joint1 Rot diff = %v (later clip should win), want ~0", ang)
	}
	bc := d.Parts[0].Material.BaseColor
	if !(math.Abs(float64(bc.X-0.2)) <= 1e-4) || !(math.Abs(float64(bc.Y-0.4)) <= 1e-4) || !(math.Abs(float64(bc.Z-0.6)) <= 1e-4) {
		t.Fatalf("build BaseColor = %v, want (0.2,0.4,0.6,1)", bc)
	}

	// Step 0.5s: Pos -> (3,4,5), BaseColor -> (0.5, 0.3, 0.35, 1), Node 0 Rot still qNode.
	built.StepAnimations(500 * time.Millisecond)
	if !(math.Abs(float64(rootNode.Local.Pos.X-3)) <= 1e-4) || !(math.Abs(float64(rootNode.Local.Pos.Y-4)) <= 1e-4) || !(math.Abs(float64(rootNode.Local.Pos.Z-5)) <= 1e-4) {
		t.Fatalf("step 0.5s Node0 Pos = %v, want (3,4,5)", rootNode.Local.Pos)
	}
	if ang := quatAngleBetween(rootNode.Local.Rot, qNode); !(ang <= 1e-4) {
		t.Fatalf("step 0.5s Node0 Rot diff = %v, want ~0", ang)
	}
	bc = d.Parts[0].Material.BaseColor
	if !(math.Abs(float64(bc.X-0.5)) <= 1e-4) || !(math.Abs(float64(bc.Y-0.3)) <= 1e-4) || !(math.Abs(float64(bc.Z-0.35)) <= 1e-4) {
		t.Fatalf("step 0.5s BaseColor = %v, want (0.5,0.3,0.35,1)", bc)
	}

	// SeekTime(0) restores build-time t=0 pointer values.
	built.SeekTime(0)
	if !(math.Abs(float64(rootNode.Local.Pos.X-1)) <= 1e-4) || !(math.Abs(float64(d.Parts[0].Material.BaseColor.X-0.2)) <= 1e-4) {
		t.Fatalf("SeekTime(0) did not restore pointer state: pos=%v baseColor=%v", rootNode.Local.Pos, d.Parts[0].Material.BaseColor)
	}
}

func TestGLTFAnimationSkinBoundsAndDataLayerLifecycle(t *testing.T) {
	// Make a model whose Idle clip bends Joint1 strongly at t=0 so posed bounds differ from bind bounds.
	// Place vertex 2 at (0, 2, 0) — 1m above Joint1's pivot at (0, 1, 0) — so rotating Joint1 by pi/2 moves it to (-1, 1, 0).
	makeBentModel := func() *gltf.Document {
		doc := makeSkinnedMorphGLTF()
		doc.Meshes[0].Primitives[0].Positions[2] = math3d.Vec3{X: 0, Y: 2, Z: 0}
		qBent := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
		doc.Animations[0].Channels[0].Values = []float32{
			qBent.X, qBent.Y, qBent.Z, qBent.W,
			qBent.X, qBent.Y, qBent.Z, qBent.W,
			qBent.X, qBent.Y, qBent.Z, qBent.W,
		}
		return doc
	}

	// Build bind-pose reference without gltfAnimation.
	models := gltfAnimModelResolver{"hero.glb": makeBentModel()}
	bindDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
`))
	if err != nil {
		t.Fatalf("Parse bindDoc: %v", err)
	}
	bindBuilt, err := scenemodel.Build(bindDoc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build bindDoc: %v", err)
	}
	bindBuilt.UpdateSkinBounds()
	bindBounds := bindBuilt.Models["hero"].Nodes[0].LocalBounds

	// Build with gltfAnimation + autoPlay: false; LocalBounds at build time must reflect the posed skeleton.
	posedDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        components:
          gltfAnimation:
            clip: Idle
            autoPlay: false
`))
	if err != nil {
		t.Fatalf("Parse posedDoc: %v", err)
	}
	posedBuilt, err := scenemodel.Build(posedDoc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build posedDoc: %v", err)
	}
	posedBounds := posedBuilt.Models["hero"].Nodes[0].LocalBounds
	if posedBounds == bindBounds {
		t.Fatalf("build-time LocalBounds %+v equal bind bounds %+v; expected posed skin bounds", posedBounds, bindBounds)
	}

	// DataLayer load/unload: initially unloaded -> load populates GLTFAnimations and updates skin bounds -> unload cleans up.
	dlDoc, err := sceneformat.Parse([]byte(`version: 4
dataLayers:
  - name: chars
    state: unloaded
layers:
  - name: world
    objects:
      - id: hero
        model: hero.glb
        dataLayers: [chars]
        components:
          gltfAnimation:
            clip: Idle
            autoPlay: false
`))
	if err != nil {
		t.Fatalf("Parse dlDoc: %v", err)
	}
	dlBuilt, err := scenemodel.Build(dlDoc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build dlDoc: %v", err)
	}
	if len(dlBuilt.GLTFAnimations) != 0 {
		t.Fatalf("unloaded data layer has %d GLTFAnimations, want 0", len(dlBuilt.GLTFAnimations))
	}

	if err := dlBuilt.SetDataLayer("chars", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if len(dlBuilt.GLTFAnimations) != 1 || dlBuilt.GLTFAnimation("hero") == nil {
		t.Fatalf("activated data layer GLTFAnimations = %d, want 1", len(dlBuilt.GLTFAnimations))
	}
	loadedBounds := dlBuilt.Models["hero"].Nodes[0].LocalBounds
	if loadedBounds != posedBounds {
		t.Fatalf("data-layer loaded LocalBounds = %+v, want posed bounds %+v", loadedBounds, posedBounds)
	}

	if err := dlBuilt.SetDataLayer("chars", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatalf("SetDataLayer(unloaded): %v", err)
	}
	if len(dlBuilt.GLTFAnimations) != 0 || dlBuilt.GLTFAnimation("hero") != nil {
		t.Fatalf("unloaded data layer still retains %d GLTFAnimations", len(dlBuilt.GLTFAnimations))
	}
}
