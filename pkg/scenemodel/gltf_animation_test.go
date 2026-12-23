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
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); ang > 1e-4 {
		t.Fatalf("build-time pose at t=0: Joint1 rot angle diff = %v rad, want ~0 (rot=%v)", ang, joint1.Local.Rot)
	}

	// Step to t=0.5s: Joint1 should reach 1.2 rad.
	built.StepAnimations(500 * time.Millisecond)
	wantAtMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); ang > 1e-4 {
		t.Fatalf("pose at t=0.5s: Joint1 rot angle diff = %v rad, want ~0", ang)
	}

	// Step another 0.5s (total 1.0s): wraps cleanly back to t=0 pose (0.4 rad).
	built.StepAnimations(500 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); ang > 1e-4 {
		t.Fatalf("pose after loop wrap at t=1.0s: Joint1 rot angle diff = %v rad, want ~0", ang)
	}
	if !ga.Playing() {
		t.Fatal("looping animation stopped playing after wrap")
	}

	// Step another 0.5s (total 1.5s): reaches peak 1.2 rad again.
	built.StepAnimations(500 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); ang > 1e-4 {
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
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); ang > 1e-4 {
		t.Fatalf("build-time pose at startTime=0.5: angle diff = %v rad, want ~0", ang)
	}

	// Stepping while autoPlay=false must leave the pose unchanged.
	built.StepAnimations(250 * time.Millisecond)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); ang > 1e-4 {
		t.Fatalf("pose changed while paused: angle diff = %v rad", ang)
	}

	// Play and step past clip end: non-looping clip reaches t=1.0 pose and stops.
	ga.Play()
	built.StepAnimations(600 * time.Millisecond)
	wantAtEnd := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtEnd); ang > 1e-4 {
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
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); ang > 1e-4 {
		t.Fatalf("build-time Joint1 rot diff = %v rad, want ~0", ang)
	}
	w0 := d.MorphWeights()
	if len(w0) != 2 || math.Abs(float64(w0[0]-0.25)) > 1e-4 || math.Abs(float64(w0[1]-0.0)) > 1e-4 {
		t.Fatalf("build-time morph weights = %v, want [0.25 0]", w0)
	}

	// Step to t=0.5s: both skeleton joint and morph weights advance together.
	built.StepAnimations(500 * time.Millisecond)
	wantAtMid := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAtMid); ang > 1e-4 {
		t.Fatalf("t=0.5s Joint1 rot diff = %v rad, want ~0", ang)
	}
	wMid := d.MorphWeights()
	if len(wMid) != 2 || math.Abs(float64(wMid[0]-1.0)) > 1e-4 || math.Abs(float64(wMid[1]-0.5)) > 1e-4 {
		t.Fatalf("t=0.5s morph weights = %v, want [1 0.5]", wMid)
	}

	// Built.SeekTime also seeks both clips deterministically.
	built.SeekTime(0)
	if ang := quatAngleBetween(joint1.Local.Rot, wantAt0); ang > 1e-4 {
		t.Fatalf("SeekTime(0) Joint1 rot diff = %v rad, want ~0", ang)
	}
	wSeek := d.MorphWeights()
	if len(wSeek) != 2 || math.Abs(float64(wSeek[0]-0.25)) > 1e-4 || math.Abs(float64(wSeek[1]-0.0)) > 1e-4 {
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
}
