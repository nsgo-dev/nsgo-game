package cutscene_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type cutsceneModelMap map[string]*gltf.Document

func (m cutsceneModelMap) Model(path string) (*gltf.Document, error) { return m[path], nil }

func makeCutscenePointerModelDoc(t *testing.T) *gltf.Document {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	texBytes := buf.Bytes()
	emExt, _ := json.Marshal(map[string]float32{"emissiveStrength": 1.0})
	return &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Buffers:     []gltf.Buffer{{Data: texBytes}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: len(texBytes)}},
		Images:      []gltf.Image{{Name: "white", BufferView: 0, MimeType: "image/png"}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:             "Mat0",
			BaseColorFactor:  math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			MetallicFactor:   0.2,
			RoughnessFactor:  0.8,
			EmissiveFactor:   math3d.Vec3{X: 0, Y: 0, Z: 0},
			BaseColorTexture: &gltf.TextureRef{TextureIndex: 0},
			Extensions:       map[string]json.RawMessage{"KHR_materials_emissive_strength": emExt},
		}},
		Meshes: []gltf.Mesh{{
			Name: "Quad",
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   0,
				Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				TexCoords0: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
				Indices:    []uint32{0, 1, 2},
			}},
		}},
		Lights: []gltf.Light{{
			Name:      "Spot0",
			Type:      gltf.LightSpot,
			Color:     [3]float32{1, 1, 1},
			Intensity: 2,
			Range:     10,
			InnerCone: math3d.DegToRad(10),
			OuterCone: math3d.DegToRad(30),
		}},
		Cameras: []gltf.Camera{{
			Name:  "Cam0",
			Type:  gltf.CameraPerspective,
			YFOV:  math3d.DegToRad(60),
			ZNear: 0.1,
			ZFar:  100,
		}},
		Nodes: []gltf.Node{
			{Name: "MeshNode", Parent: -1, Mesh: 0, Light: -1, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "LightNode", Parent: -1, Mesh: -1, Light: 0, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "CamNode", Parent: -1, Mesh: -1, Light: -1, Camera: 0, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		},
		Animations: []gltf.Animation{{
			Name:     "GlowAndZoom",
			Duration: 2,
			Pointers: []gltf.PointerChannel{
				{Pointer: "/materials/0/pbrMetallicRoughness/baseColorFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 1, 1, 1, 0, 0.5, 1, 1}, Stride: 4},
				{Pointer: "/materials/0/emissiveFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 0, 1, 0, 0}, Stride: 3},
				{Pointer: "/materials/0/extensions/KHR_materials_emissive_strength/emissiveStrength", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 5}, Stride: 1},
				{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/offset", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 1, 0.5}, Stride: 2},
				{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/scale", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 1, 3, 3}, Stride: 2},
				{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/rotation", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 1}, Stride: 1},
				{Pointer: "/extensions/KHR_lights_punctual/lights/0/intensity", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{2, 10}, Stride: 1},
				{Pointer: "/cameras/0/perspective/yfov", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{math3d.DegToRad(60), math3d.DegToRad(30)}, Stride: 1},
			},
		}},
	}
}

func TestTimelineGLTFClipAppliesAnimationPointersWithoutMutatingDoc(t *testing.T) {
	gltfDoc := makeCutscenePointerModelDoc(t)
	origMat := gltfDoc.Materials[0]
	origLight := gltfDoc.Lights[0]
	origCam := gltfDoc.Cameras[0]

	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:          "prop",
				Model:       "prop.glb",
				ModelLights: true,
			}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, cutsceneModelMap{"prop.glb": gltfDoc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	holdFalse := false
	cs := cutscene.Cutscene{
		Version: 1,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(4 * time.Second),
		Tracks: []cutscene.Track{{
			Kind:   cutscene.TrackAnimation,
			Target: "prop",
			Clips: []cutscene.Clip{{
				Start:    cutscene.Duration(time.Second),
				Duration: cutscene.Duration(2 * time.Second),
				GLTFClip: "GlowAndZoom",
				Hold:     &holdFalse,
			}},
		}},
	}
	tp, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Doc: sceneDoc,
		Scene3D: &cutscene.Scene3DTarget{
			Built: built,
			Doc:   sceneDoc,
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Seek to t=2.0s (1.0s into the 2s glTF clip -> exact midpoint).
	tp.Seek(2 * time.Second)

	part := built.Drawables[0].Parts[0]
	if !part.Material.BaseColor.ApproxEqual(math3d.Vec4{X: 0.5, Y: 0.75, Z: 1, W: 1}, 1e-4) {
		t.Fatalf("BaseColor @2s = %v, want (0.5, 0.75, 1, 1)", part.Material.BaseColor)
	}
	// emissiveFactor @1s = (0.5, 0, 0), emissiveStrength @1s = 3 => Emissive = (1.5, 0, 0)
	if !part.Material.Emissive.ApproxEqual(math3d.Vec3{X: 1.5, Y: 0, Z: 0}, 1e-4) {
		t.Fatalf("Emissive @2s = %v, want (1.5, 0, 0)", part.Material.Emissive)
	}
	if part.Material.UVTransform.Offset != [2]float32{0.5, 0.25} || part.Material.UVTransform.Scale != [2]float32{2, 2} {
		t.Fatalf("UVTransform @2s = %+v, want Offset=[0.5 0.25] Scale=[2 2]", part.Material.UVTransform)
	}
	if !(math.Abs(float64(part.Material.UVRotation-0.5)) <= 1e-4) {
		t.Fatalf("UVRotation @2s = %v, want 0.5", part.Material.UVRotation)
	}
	if !(math.Abs(float64(built.Lights[0].Doc.EffectiveIntensity()-6)) <= 1e-4) {
		t.Fatalf("Light intensity @2s = %v, want 6", built.Lights[0].Doc.EffectiveIntensity())
	}
	if !(math.Abs(float64(built.Cameras[0].Doc.EffectiveFOV()-45)) <= 1e-4) {
		t.Fatalf("Camera FOV @2s = %v, want 45", built.Cameras[0].Doc.EffectiveFOV())
	}
	// Active timeline camera also picks up the animated FOV because prop/CamNode is the active scene camera.
	if cam, ok := tp.Camera3D(); !ok || !(math.Abs(float64(math3d.RadToDeg(cam.Projection.FOVY)-45)) <= 1e-3) {
		t.Fatalf("TimelinePlayer.Camera3D() FOV = %v (%v), want 45", math3d.RadToDeg(cam.Projection.FOVY), ok)
	}

	// Seek back before the clip (t=0.5s) -> restores rest pointer state!
	tp.Seek(500 * time.Millisecond)
	part = built.Drawables[0].Parts[0]
	if !part.Material.BaseColor.ApproxEqual(math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, 1e-4) {
		t.Fatalf("restored BaseColor @0.5s = %v, want white", part.Material.BaseColor)
	}
	if !(math.Abs(float64(built.Lights[0].Doc.EffectiveIntensity()-2)) <= 1e-4) {
		t.Fatalf("restored Light intensity @0.5s = %v, want 2", built.Lights[0].Doc.EffectiveIntensity())
	}
	if !(math.Abs(float64(built.Cameras[0].Doc.EffectiveFOV()-60)) <= 1e-4) {
		t.Fatalf("restored Camera FOV @0.5s = %v, want 60", built.Cameras[0].Doc.EffectiveFOV())
	}

	// Verify *gltf.Document was never mutated.
	if gltfDoc.Materials[0].BaseColorFactor != origMat.BaseColorFactor ||
		gltfDoc.Materials[0].EmissiveFactor != origMat.EmissiveFactor ||
		!reflect.DeepEqual(gltfDoc.Lights[0], origLight) ||
		gltfDoc.Cameras[0].YFOV != origCam.YFOV ||
		gltfDoc.Cameras[0].ZNear != origCam.ZNear ||
		gltfDoc.Cameras[0].ZFar != origCam.ZFar {
		t.Fatal("TimelinePlayer mutated *gltf.Document")
	}
}

func TestTimelineAnimationTrackMaterialUVProperties(t *testing.T) {
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "quad", Mesh: "box"}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	uvAnim := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 2,
		Tracks: []resource.Track{
			{Property: animclip.PropertyMaterialUVOffsetX, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1}}},
			{Property: animclip.PropertyMaterialUVOffsetY, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: -0.5}}},
			{Property: animclip.PropertyMaterialUVScaleX, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 5}}},
			{Property: animclip.PropertyMaterialUVScaleY, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 3}}},
			{Property: animclip.PropertyMaterialUVRotation, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 2}}},
		},
	}

	cs := cutscene.Cutscene{
		Version: 1,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{{
			Kind:   cutscene.TrackAnimation,
			Target: "quad",
			Clips: []cutscene.Clip{{
				Start:     0,
				Duration:  cutscene.Duration(2 * time.Second),
				Animation: "uv.animation.yaml",
			}},
		}},
	}
	tp, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Doc: sceneDoc,
		Scene3D: &cutscene.Scene3DTarget{
			Built: built,
			Doc:   sceneDoc,
		},
		LoadAnimation: func(path string) (*resource.Animation, error) {
			return uvAnim, nil
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tp.Seek(time.Second)
	p := built.Drawables[0].Parts[0]
	if p.Material.UVTransform.Offset != [2]float32{0.5, -0.25} || p.Material.UVTransform.Scale != [2]float32{3, 2} {
		t.Fatalf("UVTransform @1s = %+v, want Offset=[0.5 -0.25] Scale=[3 2]", p.Material.UVTransform)
	}
	if !(math.Abs(float64(p.Material.UVRotation-1)) <= 1e-4) {
		t.Fatalf("UVRotation @1s = %v, want 1", p.Material.UVRotation)
	}
}

func TestTimelineGLTFOverlappingClipsBlendPointersAndReconcileNodeMorphs(t *testing.T) {
	gltfDoc := makeCutscenePointerModelDoc(t)
	// Add a morph target on Mesh 0 so we can verify /nodes/0/weights pointer isn't clobbered.
	gltfDoc.Meshes[0].Extras = json.RawMessage(`{"targetNames":["open"]}`)
	gltfDoc.Meshes[0].Weights = []float32{0}
	gltfDoc.Meshes[0].Primitives[0].Targets = []gltf.MorphTarget{
		{Positions: []math3d.Vec3{{Y: 0.5}, {Y: 0.5}, {Y: 0.5}}},
	}
	// ClipA drives material metallic (0->1) via Pointer and node 0 translation (0->10) via Channels.
	// ClipB drives material metallic (0->0.2) via Pointer, node 0 translation (0->20) via Pointer, AND /nodes/0/weights (0->0.8) via Pointer.
	gltfDoc.Animations = []gltf.Animation{
		{
			Name:     "ClipA",
			Duration: 2,
			Channels: []gltf.AnimationChannel{{
				TargetNode: 0, Path: gltf.PathTranslation, Interpolation: gltf.InterpolationLinear,
				Times: []float32{0, 2}, Values: []float32{0, 0, 0, 10, 0, 0}, Stride: 3,
			}},
			Pointers: []gltf.PointerChannel{{
				Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor", Interpolation: gltf.InterpolationLinear,
				Times: []float32{0, 2}, Values: []float32{1, 1}, Stride: 1,
			}},
		},
		{
			Name:     "ClipB",
			Duration: 2,
			Pointers: []gltf.PointerChannel{
				{Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.2, 0.2}, Stride: 1},
				{Pointer: "/nodes/0/translation", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 0, 20, 0, 0}, Stride: 3},
				{Pointer: "/nodes/0/weights", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0.8}, Stride: 1},
			},
		},
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "prop.glb"}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, cutsceneModelMap{"prop.glb": gltfDoc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	cs := cutscene.Cutscene{
		Version: 1,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{
			{
				Kind:   cutscene.TrackAnimation,
				Target: "prop",
				Clips: []cutscene.Clip{{
					Start: 0, Duration: cutscene.Duration(2 * time.Second), GLTFClip: "ClipA", EaseOut: cutscene.Duration(2 * time.Second),
				}},
			},
			{
				Kind:   cutscene.TrackAnimation,
				Target: "prop",
				Clips: []cutscene.Clip{{
					Start: 0, Duration: cutscene.Duration(2 * time.Second), GLTFClip: "ClipB", EaseIn: cutscene.Duration(2 * time.Second),
				}},
			},
		},
	}
	tp, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Doc:     sceneDoc,
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: sceneDoc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// At t=1.0s:
	// - metallicFactor: 0.5*1.0 + 0.5*0.2 = 0.6
	// - node 0 X: ClipA Channels (5) weight 0.5 + ClipB Pointer (10) weight 0.5 => 7.5
	// - node 0 morph[0]: ClipB Pointer /nodes/0/weights (0.4) at weight 0.5 blended with init 0 => 0.2 (must NOT be clobbered to 0!)
	tp.Seek(time.Second)
	part := built.Drawables[0].Parts[0]
	if !(math.Abs(float64(part.Material.Metallic-0.6)) <= 1e-4) {
		t.Fatalf("blended metallic @1s = %v, want 0.6", part.Material.Metallic)
	}
	node0 := built.Models["prop"].Nodes[0]
	if !(math.Abs(float64(node0.Local.Pos.X-7.5)) <= 1e-3) {
		t.Fatalf("blended Channels+Pointer node0 X @1s = %v, want 7.5", node0.Local.Pos.X)
	}
	if got := built.Drawables[0].MorphWeights()[0]; !(math.Abs(float64(got-0.2)) <= 1e-4) {
		t.Fatalf("pointer /nodes/0/weights morph @1s = %v, want 0.2", got)
	}
}
