package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type pointerDocResolver map[string]*gltf.Document

func (r pointerDocResolver) Model(path string) (*gltf.Document, error) {
	return r[path], nil
}

func encodePointerTestPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeRichPointerModelDoc(t *testing.T) *gltf.Document {
	t.Helper()
	texBytes := encodePointerTestPNG(t, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	emissiveExt, _ := json.Marshal(map[string]float32{"emissiveStrength": 2.0})
	return &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0, 1, 2, 3}}},
		Buffers:     []gltf.Buffer{{Data: texBytes}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: len(texBytes)}},
		Images:      []gltf.Image{{Name: "white", BufferView: 0, MimeType: "image/png"}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:            "HeroMat",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			MetallicFactor:  0.1,
			RoughnessFactor: 0.9,
			EmissiveFactor:  math3d.Vec3{X: 0.25, Y: 0.5, Z: 0},
			AlphaMode:       "MASK",
			AlphaCutoff:     0.5,
			BaseColorTexture: &gltf.TextureRef{
				TextureIndex: 0,
				Transform:    &gltf.TextureTransform{Offset: [2]float32{0, 0}, Scale: [2]float32{1, 1}, Rotation: 0},
			},
			NormalTexture:    &gltf.TextureRef{TextureIndex: 0, Scale: 1.0},
			OcclusionTexture: &gltf.TextureRef{TextureIndex: 0, Strength: 1.0},
			Extensions:       map[string]json.RawMessage{"KHR_materials_emissive_strength": emissiveExt},
		}},
		Meshes: []gltf.Mesh{{
			Name:    "Tri",
			Extras:  json.RawMessage(`{"targetNames":["blink","smile"]}`),
			Weights: []float32{0, 0},
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   0,
				Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				TexCoords0: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
				Indices:    []uint32{0, 1, 2},
				Targets: []gltf.MorphTarget{
					{Positions: []math3d.Vec3{{Y: 0.2}, {Y: 0.2}, {Y: 0.2}}},
					{Positions: []math3d.Vec3{{X: 0.3}, {X: 0.3}, {X: 0.3}}},
				},
			}},
		}},
		Lights: []gltf.Light{{
			Name:      "Spot0",
			Type:      gltf.LightSpot,
			Color:     [3]float32{1, 1, 1},
			Intensity: 4,
			Range:     12,
			InnerCone: math3d.DegToRad(10),
			OuterCone: math3d.DegToRad(30),
		}},
		Cameras: []gltf.Camera{
			{Name: "PerspCam", Type: gltf.CameraPerspective, YFOV: math3d.DegToRad(60), ZNear: 0.1, ZFar: 100},
			{Name: "OrthoCam", Type: gltf.CameraOrthographic, XMag: 4, YMag: 2, ZNear: 0.5, ZFar: 50},
		},
		Nodes: []gltf.Node{
			{Name: "Body", Parent: -1, Mesh: 0, Light: -1, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "LampNode", Parent: -1, Mesh: -1, Light: 0, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "PerspNode", Parent: -1, Mesh: -1, Light: -1, Camera: 0, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "OrthoNode", Parent: -1, Mesh: -1, Light: -1, Camera: 1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		},
		Animations: []gltf.Animation{
			{
				Name:     "Pulse",
				Duration: 2,
				Pointers: []gltf.PointerChannel{
					{Pointer: "/materials/0/pbrMetallicRoughness/baseColorFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 1, 1, 1, 0.2, 0.4, 0.8, 0.5}, Stride: 4},
					{Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.1, 0.9}, Stride: 1},
					{Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor", Interpolation: gltf.InterpolationStep, Times: []float32{0, 1, 2}, Values: []float32{0.9, 0.2, 0.5}, Stride: 1},
					{Pointer: "/materials/0/emissiveFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 0, 1, 0.5, 0}, Stride: 3},
					{Pointer: "/materials/0/extensions/KHR_materials_emissive_strength/emissiveStrength", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{2, 6}, Stride: 1},
					{Pointer: "/materials/0/alphaCutoff", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.5, 0.9}, Stride: 1},
					{Pointer: "/materials/0/normalTexture/scale", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 2}, Stride: 1},
					{Pointer: "/materials/0/occlusionTexture/strength", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 0.2}, Stride: 1},
					{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/offset", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 0.5, -0.25}, Stride: 2},
					{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/scale", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 1, 3, 2}, Stride: 2},
					{Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/rotation", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 1.5}, Stride: 1},
					{Pointer: "/extensions/KHR_lights_punctual/lights/0/color", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{1, 1, 1, 1, 0, 0}, Stride: 3},
					{Pointer: "/extensions/KHR_lights_punctual/lights/0/intensity", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{4, 12}, Stride: 1},
					{Pointer: "/extensions/KHR_lights_punctual/lights/0/range", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{12, 30}, Stride: 1},
					{Pointer: "/extensions/KHR_lights_punctual/lights/0/spot/innerConeAngle", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{math3d.DegToRad(10), math3d.DegToRad(20)}, Stride: 1},
					{Pointer: "/extensions/KHR_lights_punctual/lights/0/spot/outerConeAngle", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{math3d.DegToRad(30), math3d.DegToRad(50)}, Stride: 1},
					{Pointer: "/cameras/0/perspective/yfov", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{math3d.DegToRad(60), math3d.DegToRad(30)}, Stride: 1},
					{Pointer: "/cameras/0/perspective/znear", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.1, 0.5}, Stride: 1},
					{Pointer: "/cameras/0/perspective/zfar", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{100, 300}, Stride: 1},
					{Pointer: "/cameras/1/orthographic/ymag", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{2, 5}, Stride: 1},
				},
			},
		},
	}
}

func TestModelAndBuiltApplyPointersLiveWithoutMutatingGLTFDoc(t *testing.T) {
	doc := makeRichPointerModelDoc(t)
	origMat := doc.Materials[0]
	origLight := doc.Lights[0]
	origCam0 := doc.Cameras[0]
	origCam1 := doc.Cameras[1]

	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:          "hero",
				Model:       "hero.glb",
				ModelLights: true,
			}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	model := built.Models["hero"]
	if model == nil {
		t.Fatal("built.Models[hero] is nil")
	}
	player, err := anim3d.NewPlayer(model.Doc)
	if err != nil {
		t.Fatalf("anim3d.NewPlayer: %v", err)
	}
	if err := player.PlayByName("Pulse"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	player.Seek(time.Second) // midpoint t=1.0s

	applied := built.ApplyPointers("hero", player.PointerPose())
	if applied != 20 {
		t.Fatalf("ApplyPointers applied = %d, want 20", applied)
	}

	part := &built.Drawables[0].Parts[0]
	wantBase := math3d.Vec4{X: 0.6, Y: 0.7, Z: 0.9, W: 0.75}
	if !part.Material.BaseColor.ApproxEqual(wantBase, 1e-5) {
		t.Fatalf("BaseColor = %v, want %v", part.Material.BaseColor, wantBase)
	}
	if !(math.Abs(float64(part.Material.Metallic-0.5)) <= 1e-5) {
		t.Fatalf("Metallic = %v, want 0.5", part.Material.Metallic)
	}
	if !(math.Abs(float64(part.Material.Roughness-0.2)) <= 1e-5) {
		t.Fatalf("Roughness (STEP @1s) = %v, want 0.2", part.Material.Roughness)
	}
	// emissiveFactor @1s = (0.5, 0.25, 0), emissiveStrength @1s = 4 => Emissive = (2, 1, 0)
	wantEm := math3d.Vec3{X: 2, Y: 1, Z: 0}
	if !part.Material.Emissive.ApproxEqual(wantEm, 1e-5) {
		t.Fatalf("Emissive = %v, want %v", part.Material.Emissive, wantEm)
	}
	if !(math.Abs(float64(part.Material.AlphaCutoff-0.7)) <= 1e-5) {
		t.Fatalf("AlphaCutoff = %v, want 0.7", part.Material.AlphaCutoff)
	}
	if !(math.Abs(float64(part.Material.NormalScale-1.5)) <= 1e-5) {
		t.Fatalf("NormalScale = %v, want 1.5", part.Material.NormalScale)
	}
	if !(math.Abs(float64(part.Material.OcclusionStrength-0.6)) <= 1e-5) {
		t.Fatalf("OcclusionStrength = %v, want 0.6", part.Material.OcclusionStrength)
	}
	if part.Material.UVTransform.Offset != [2]float32{0.25, -0.125} || part.Material.UVTransform.Scale != [2]float32{2, 1.5} {
		t.Fatalf("UVTransform = %+v, want Offset=[0.25 -0.125] Scale=[2 1.5]", part.Material.UVTransform)
	}
	if !(math.Abs(float64(part.Material.UVRotation-0.75)) <= 1e-5) {
		t.Fatalf("UVRotation = %v, want 0.75", part.Material.UVRotation)
	}

	// Verify live light updates & LightRig reflection.
	if len(built.Lights) != 1 {
		t.Fatalf("len(built.Lights) = %d, want 1", len(built.Lights))
	}
	l := built.Lights[0]
	if !(math.Abs(float64(l.Doc.EffectiveIntensity()-8)) <= 1e-4) {
		t.Fatalf("light intensity = %v, want 8", l.Doc.EffectiveIntensity())
	}
	if !(math.Abs(float64(l.Doc.Range-21)) <= 1e-4) {
		t.Fatalf("light range = %v, want 21", l.Doc.Range)
	}
	if !(math.Abs(float64(l.Doc.InnerCone-15)) <= 1e-4) || !(math.Abs(float64(l.Doc.EffectiveOuterCone()-40)) <= 1e-4) {
		t.Fatalf("light cones = (%v, %v), want (15, 40)", l.Doc.InnerCone, l.Doc.EffectiveOuterCone())
	}
	rig := built.LightRig()
	if len(rig.Spot) != 1 || !(math.Abs(float64(rig.Spot[0].Intensity-8)) <= 1e-4) {
		t.Fatalf("LightRig spot = %+v, want intensity 8", rig.Spot)
	}

	// Verify live camera updates (perspective & orthographic).
	var perspCam, orthoCam *scenemodel.Camera
	for _, c := range built.Cameras {
		switch c.ModelNode {
		case "PerspNode":
			perspCam = c
		case "OrthoNode":
			orthoCam = c
		}
	}
	if perspCam == nil || orthoCam == nil {
		t.Fatalf("expected both model cameras, got %+v", built.Cameras)
	}
	if !(math.Abs(float64(perspCam.Doc.EffectiveFOV()-45)) <= 1e-4) {
		t.Fatalf("persp FOV = %v, want 45", perspCam.Doc.EffectiveFOV())
	}
	if !(math.Abs(float64(perspCam.Doc.EffectiveNear()-0.3)) <= 1e-4) || !(math.Abs(float64(perspCam.Doc.EffectiveFar()-200)) <= 1e-4) {
		t.Fatalf("persp planes = (%v, %v), want (0.3, 200)", perspCam.Doc.EffectiveNear(), perspCam.Doc.EffectiveFar())
	}
	// ymag @1s = 3.5 => OrthoHeight = 7.0
	if !(math.Abs(float64(orthoCam.Doc.EffectiveOrthoHeight()-7)) <= 1e-4) {
		t.Fatalf("ortho height = %v, want 7", orthoCam.Doc.EffectiveOrthoHeight())
	}

	// Verify *gltf.Document was never mutated.
	if doc.Materials[0].BaseColorFactor != origMat.BaseColorFactor ||
		doc.Materials[0].MetallicFactor != origMat.MetallicFactor ||
		doc.Materials[0].EmissiveFactor != origMat.EmissiveFactor ||
		!reflect.DeepEqual(doc.Lights[0], origLight) ||
		doc.Cameras[0].YFOV != origCam0.YFOV ||
		doc.Cameras[0].ZNear != origCam0.ZNear ||
		doc.Cameras[0].ZFar != origCam0.ZFar ||
		doc.Cameras[1].YMag != origCam1.YMag ||
		doc.Cameras[1].XMag != origCam1.XMag {
		t.Fatal("ApplyPointers mutated *gltf.Document")
	}

	// Stop + ApplyPointers restores rest values.
	player.Stop()
	built.ApplyPointers("hero", player.PointerPose())
	if !built.Drawables[0].Parts[0].Material.BaseColor.ApproxEqual(math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, 1e-5) {
		t.Fatalf("post-Stop BaseColor = %v, want white", built.Drawables[0].Parts[0].Material.BaseColor)
	}
	if !(math.Abs(float64(perspCam.Doc.EffectiveFOV()-60)) <= 1e-4) {
		t.Fatalf("post-Stop persp FOV = %v, want 60", perspCam.Doc.EffectiveFOV())
	}
}

func TestBindAnimClipDrives3DTransformsMaterialsUVsMorphsLightsAndCameras(t *testing.T) {
	doc := makeRichPointerModelDoc(t)
	fov := float32(60)
	orthoH := float32(10)
	outer := float32(30)
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "hero.glb"},
				{ID: "box", Mesh: "box"},
				{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, InnerCone: 5, OuterCone: &outer, Range: 10}},
				{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: &fov, Current: true}},
				{ID: "ocam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, OrthoHeight: &orthoH}},
			},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "stats",
		Fields: []sceneformat.Field{{Name: "charge", Kind: sceneformat.FieldFloat}},
	}); err != nil {
		t.Fatalf("Register component: %v", err)
	}

	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 2,
		Tracks: []resource.Track{
			// 3D transforms & visibility on self ("box")
			{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 4}}},
			{Property: "y", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 6}}},
			{Property: "posZ", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: -8}}},
			{Property: "rotX", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1}}},
			{Property: "rotY", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 2}}},
			{Property: "rotZ", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 0.5}}},
			{Property: "scaleX", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 3}}},
			{Property: "scaleY", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 2}}},
			{Property: "scaleZ", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 5}}},
			{Property: animclip.PropertyVisible, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 0}}},
			{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#ff0000"}}},
			// Material + UV transforms on "box"
			{Property: animclip.PropertyMaterialBaseColor, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#ff000080"}}},
			{Property: animclip.PropertyMaterialOpacity, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 0.5}}},
			{Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1}}},
			{Property: animclip.PropertyMaterialRoughness, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 0.2}}},
			{Property: animclip.PropertyMaterialEmissive, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 2, Color: "#ffffff"}}},
			{Property: animclip.PropertyMaterialEmissiveStrength, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 4}}},
			{Property: animclip.PropertyMaterialUVOffsetX, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 0.5}}},
			{Property: animclip.PropertyMaterialUVOffsetY, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: -0.25}}},
			{Property: animclip.PropertyMaterialUVScaleX, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 3}}},
			{Property: animclip.PropertyMaterialUVScaleY, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 2}}},
			{Property: animclip.PropertyMaterialUVRotation, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1.2}}},
			// Component field on "box"
			{Property: "stats.charge", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 100}}},
			// Morph target on "hero"
			{Target: "hero", Property: "morph.blink", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 0.8}}},
			{Target: "hero", Property: "morph.1", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 0.4}}},
			// Light properties on "lamp"
			{Target: "lamp", Property: animclip.PropertyLightColor, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#00ff00"}}},
			{Target: "lamp", Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 9}}},
			{Target: "lamp", Property: animclip.PropertyLightRange, Keys: []resource.Key{{Time: 0, Value: 10}, {Time: 2, Value: 30}}},
			{Target: "lamp", Property: animclip.PropertyLightInnerCone, Keys: []resource.Key{{Time: 0, Value: 5}, {Time: 2, Value: 25}}},
			{Target: "lamp", Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 30}, {Time: 2, Value: 60}}},
			// Perspective camera on "cam"
			{Target: "cam", Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 2, Value: 30}}},
			{Target: "cam", Property: animclip.PropertyCameraNear, Keys: []resource.Key{{Time: 0, Value: 0.1}, {Time: 2, Value: 0.5}}},
			{Target: "cam", Property: animclip.PropertyCameraFar, Keys: []resource.Key{{Time: 0, Value: 100}, {Time: 2, Value: 500}}},
			// Orthographic camera on "ocam"
			{Target: "ocam", Property: animclip.PropertyCameraOrthoHeight, Keys: []resource.Key{{Time: 0, Value: 10}, {Time: 2, Value: 4}}},
		},
	}

	player, err := animclip.NewPlayer(clip, reg, scenemodel.BindAnimClip(built, "box"))
	if err != nil {
		t.Fatalf("animclip.NewPlayer(BindAnimClip): %v", err)
	}
	player.Play()
	player.Update(time.Second) // t=1.0s (midpoint)

	boxNode := built.Objects["box"]
	if !boxNode.Local.Pos.ApproxEqual(math3d.Vec3{X: 2, Y: 3, Z: -4}, 1e-4) {
		t.Fatalf("box Pos @1s = %v, want (2, 3, -4)", boxNode.Local.Pos)
	}
	if !boxNode.Local.Scale.ApproxEqual(math3d.Vec3{X: 2, Y: 1.5, Z: 3}, 1e-4) {
		t.Fatalf("box Scale @1s = %v, want (2, 1.5, 3)", boxNode.Local.Scale)
	}
	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.25).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 1.0)).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.5)).Norm()
	if !boxNode.Local.Rot.ApproxEqual(wantRot, 1e-4) {
		t.Fatalf("box Rot @1s = %v, want %v", boxNode.Local.Rot, wantRot)
	}
	if boxNode.Visible {
		t.Fatal("box Visible @1s = true, want false")
	}

	var boxPart *scenemodel.Part
	var heroDrawable *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "box" {
			boxPart = &d.Parts[0]
		}
		if d.Object == "hero" {
			heroDrawable = d
		}
	}
	if boxPart == nil || heroDrawable == nil {
		t.Fatal("missing box part or hero drawable")
	}
	if !(math.Abs(float64(boxPart.Material.Metallic-0.5)) <= 1e-4) || !(math.Abs(float64(boxPart.Material.Roughness-0.6)) <= 1e-4) {
		t.Fatalf("box mat metallic/roughness @1s = (%v, %v), want (0.5, 0.6)", boxPart.Material.Metallic, boxPart.Material.Roughness)
	}
	if boxPart.Material.AlphaMode != render3d.AlphaBlend || !(boxPart.Material.BaseColor.W < 1) {
		t.Fatalf("box alpha @1s = (%v, %v), want AlphaBlend < 1", boxPart.Material.AlphaMode, boxPart.Material.BaseColor.W)
	}
	if boxPart.Material.UVTransform.Offset != [2]float32{0.25, -0.125} || boxPart.Material.UVTransform.Scale != [2]float32{2, 1.5} {
		t.Fatalf("box UVTransform @1s = %+v, want Offset=[0.25 -0.125] Scale=[2 1.5]", boxPart.Material.UVTransform)
	}
	if !(math.Abs(float64(boxPart.Material.UVRotation-0.6)) <= 1e-4) {
		t.Fatalf("box UVRotation @1s = %v, want 0.6", boxPart.Material.UVRotation)
	}

	// Check end state (t=2s) for emissive, morphs, light, cameras, component.
	player.Update(time.Second)
	if !boxPart.Material.Emissive.ApproxEqual(math3d.Vec3{X: 4, Y: 4, Z: 4}, 1e-4) {
		t.Fatalf("box Emissive @2s = %v, want (4,4,4)", boxPart.Material.Emissive)
	}
	mw := heroDrawable.MorphWeights()
	if len(mw) != 2 || !(math.Abs(float64(mw[0]-0.8)) <= 1e-4) || !(math.Abs(float64(mw[1]-0.4)) <= 1e-4) {
		t.Fatalf("hero morph weights @2s = %v, want [0.8 0.4]", mw)
	}
	var lampLight *scenemodel.Light
	for _, l := range built.Lights {
		if l.Object == "lamp" {
			lampLight = l
		}
	}
	if lampLight == nil || lampLight.Doc.Color != "#00ff00" ||
		!(math.Abs(float64(lampLight.Doc.EffectiveIntensity()-9)) <= 1e-4) ||
		!(math.Abs(float64(lampLight.Doc.Range-30)) <= 1e-4) ||
		!(math.Abs(float64(lampLight.Doc.InnerCone-25)) <= 1e-4) ||
		!(math.Abs(float64(lampLight.Doc.EffectiveOuterCone()-60)) <= 1e-4) {
		t.Fatalf("lamp @2s = %+v", lampLight.Doc)
	}
	var persp, ortho *scenemodel.Camera
	for _, c := range built.Cameras {
		if c.Object == "cam" {
			persp = c
		}
		if c.Object == "ocam" {
			ortho = c
		}
	}
	if !(math.Abs(float64(persp.Doc.EffectiveFOV()-30)) <= 1e-4) ||
		!(math.Abs(float64(persp.Doc.EffectiveNear()-0.5)) <= 1e-4) ||
		!(math.Abs(float64(persp.Doc.EffectiveFar()-500)) <= 1e-4) {
		t.Fatalf("persp cam @2s = %+v", persp.Doc)
	}
	if !(math.Abs(float64(ortho.Doc.EffectiveOrthoHeight()-4)) <= 1e-4) {
		t.Fatalf("ortho cam @2s = %v, want 4", ortho.Doc.EffectiveOrthoHeight())
	}
	boxDoc := boxNode.UserData.(*sceneformat.ObjectDoc)
	if boxDoc.Tint != "#ff0000" {
		t.Fatalf("box tint @2s = %q, want #ff0000", boxDoc.Tint)
	}
	if got := boxDoc.Components["stats"].(map[string]any)["charge"]; got != 100.0 {
		t.Fatalf("box stats.charge @2s = %v, want 100", got)
	}

	// Verify validation errors on incompatible targets.
	errCases := []struct {
		name  string
		track resource.Track
		want  string
	}{
		{"missing target", resource.Track{Target: "nope", Property: "x", Keys: []resource.Key{{Time: 0, Value: 1}}}, "no object"},
		{"material on light", resource.Track{Target: "lamp", Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: 0.5}}}, "no mesh parts"},
		{"light on box", resource.Track{Target: "box", Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: 1}}}, "no 3D light"},
		{"range on directional", resource.Track{Target: "sun", Property: animclip.PropertyLightRange, Keys: []resource.Key{{Time: 0, Value: 5}}}, "no range"},
		{"cone on directional", resource.Track{Target: "sun", Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 20}}}, "cone"},
		{"fov on ortho", resource.Track{Target: "ocam", Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 45}}}, "orthographic"},
		{"orthoHeight on persp", resource.Track{Target: "cam", Property: animclip.PropertyCameraOrthoHeight, Keys: []resource.Key{{Time: 0, Value: 5}}}, "perspective"},
		{"missing morph target", resource.Track{Target: "hero", Property: "morph.unknown", Keys: []resource.Key{{Time: 0, Value: 1}}}, "no morph target"},
		{"sprite.frame unsupported", resource.Track{Target: "box", Property: animclip.PropertySpriteFrame, Frames: []resource.FrameKey{{Time: 0, Frame: "a"}}}, "not supported"},
	}
	for _, tc := range errCases {
		bad := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{tc.track}}
		_, err := animclip.NewPlayer(bad, reg, scenemodel.BindAnimClip(built, "box"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: NewPlayer err = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestBindAnimClipCaptureAndBaselineRestore(t *testing.T) {
	doc := makeRichPointerModelDoc(t)
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "stats",
		Fields: []sceneformat.Field{{Name: "charge", Kind: sceneformat.FieldFloat}},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	initIntensity := float32(2)
	initOuter := float32(30)
	initFOV := float32(50)
	initNear := float32(0.5)
	initFar := float32(80)
	initScale := float32(2)
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "box", Mesh: "box",
					X: 2, Y: 4, PosZ: -6,
					RotY: 0.4, ScaleX: &initScale,
					Tint:       "#00ff00",
					Components: map[string]any{"stats": map[string]any{"charge": 10.0}},
				},
				{ID: "hero", Model: "hero.glb"},
				{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, Color: "#ffffff", Intensity: &initIntensity, Range: 10, InnerCone: 5, OuterCone: &initOuter}},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: &initFOV, Near: &initNear, Far: &initFar}},
			},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	// Seed live metallic=0.2, uvRotation=0.4, and blink morph=0.2 so Capture interpolates from them.
	boxPart := &built.Drawables[0].Parts[0]
	boxPart.Material.Metallic = 0.2
	boxPart.Material.UVRotation = 0.4
	var heroDraw *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "hero" {
			heroDraw = d
			break
		}
	}
	_ = heroDraw.SetMorphWeights([]float32{0.2, 0})

	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "box", Property: "x", Capture: true, Keys: []resource.Key{{Time: 1, Value: 10}}},
			{Target: "box", Property: "rotY", Capture: true, Keys: []resource.Key{{Time: 1, Value: 1.4}}},
			{Target: "box", Property: "scaleX", Capture: true, Keys: []resource.Key{{Time: 1, Value: 6}}},
			{Target: "box", Property: animclip.PropertyVisible, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 0}}},
			{Target: "box", Property: animclip.PropertyTint, Capture: true, Colors: []resource.ColorKey{{Time: 1, Color: "#ff0000"}}},
			{Target: "box", Property: animclip.PropertyMaterialMetallic, Capture: true, Keys: []resource.Key{{Time: 1, Value: 1.0}}},
			{Target: "box", Property: animclip.PropertyMaterialUVRotation, Capture: true, Keys: []resource.Key{{Time: 1, Value: 1.4}}},
			{Target: "box", Property: "stats.charge", Capture: true, Keys: []resource.Key{{Time: 1, Value: 50}}},
			{Target: "hero", Property: "morph.blink", Capture: true, Keys: []resource.Key{{Time: 1, Value: 1.0}}},
			{Target: "lamp", Property: animclip.PropertyLightIntensity, Capture: true, Keys: []resource.Key{{Time: 1, Value: 10}}},
			{Target: "cam", Property: animclip.PropertyCameraFOV, Capture: true, Keys: []resource.Key{{Time: 1, Value: 90}}},
		},
	}

	player, err := animclip.NewPlayer(clip, reg, scenemodel.BindAnimClip(built, "box"))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.CaptureBaseline()
	if !player.HasBaseline() {
		t.Fatal("HasBaseline = false after CaptureBaseline on BindAnimClip")
	}

	// Halfway (t=0.5s): capture tracks must interpolate halfway from live initial value to key[0].
	player.Seek(500 * time.Millisecond)
	boxNode := built.Objects["box"]
	if !(math.Abs(float64(boxNode.Local.Pos.X-6)) <= 1e-3) {
		t.Fatalf("capture x @0.5s = %v, want 6 (halfway 2->10)", boxNode.Local.Pos.X)
	}
	if !(math.Abs(float64(boxNode.Local.Scale.X-4)) <= 1e-3) {
		t.Fatalf("capture scaleX @0.5s = %v, want 4 (halfway 2->6)", boxNode.Local.Scale.X)
	}
	if !(math.Abs(float64(boxPart.Material.Metallic-0.6)) <= 1e-3) {
		t.Fatalf("capture metallic @0.5s = %v, want 0.6 (halfway 0.2->1.0)", boxPart.Material.Metallic)
	}
	if !(math.Abs(float64(boxPart.Material.UVRotation-0.9)) <= 1e-3) {
		t.Fatalf("capture uvRotation @0.5s = %v, want 0.9 (halfway 0.4->1.4)", boxPart.Material.UVRotation)
	}
	if !(math.Abs(float64(heroDraw.MorphWeights()[0]-0.6)) <= 1e-3) {
		t.Fatalf("capture morph.blink @0.5s = %v, want 0.6 (halfway 0.2->1.0)", heroDraw.MorphWeights()[0])
	}
	if !(math.Abs(float64(built.Lights[0].Doc.EffectiveIntensity()-6)) <= 1e-3) {
		t.Fatalf("capture light.intensity @0.5s = %v, want 6 (halfway 2->10)", built.Lights[0].Doc.EffectiveIntensity())
	}
	var sceneCam *scenemodel.Camera
	for _, c := range built.Cameras {
		if c.Object == "cam" {
			sceneCam = c
			break
		}
	}
	if sceneCam == nil {
		t.Fatal("missing scene camera cam")
	}
	if !(math.Abs(float64(sceneCam.Doc.EffectiveFOV()-70)) <= 1e-3) {
		t.Fatalf("capture camera.fov @0.5s = %v, want 70 (halfway 50->90)", sceneCam.Doc.EffectiveFOV())
	}
	boxDoc := boxNode.UserData.(*sceneformat.ObjectDoc)
	if got := boxDoc.Components["stats"].(map[string]any)["charge"].(float64); !(math.Abs(got-30) <= 1e-3) {
		t.Fatalf("capture stats.charge @0.5s = %v, want 30 (halfway 10->50)", got)
	}

	// Seek to end (t=1s), then RestoreBaseline must restore every live 3D property.
	player.Seek(time.Second)
	if boxNode.Visible {
		t.Fatal("box visible @1s = true, want false")
	}
	player.RestoreBaseline()

	if !(math.Abs(float64(boxNode.Local.Pos.X-2)) <= 1e-4) {
		t.Fatalf("restored x = %v, want 2", boxNode.Local.Pos.X)
	}
	if !(math.Abs(float64(boxNode.Local.Scale.X-2)) <= 1e-4) {
		t.Fatalf("restored scaleX = %v, want 2", boxNode.Local.Scale.X)
	}
	if !boxNode.Visible {
		t.Fatal("restored visible = false, want true")
	}
	if boxDoc.Tint != "#00ff00" {
		t.Fatalf("restored tint = %q, want #00ff00", boxDoc.Tint)
	}
	if !(math.Abs(float64(boxPart.Material.Metallic-0.2)) <= 1e-4) {
		t.Fatalf("restored metallic = %v, want 0.2", boxPart.Material.Metallic)
	}
	if !(math.Abs(float64(boxPart.Material.UVRotation-0.4)) <= 1e-4) {
		t.Fatalf("restored uvRotation = %v, want 0.4", boxPart.Material.UVRotation)
	}
	if !(math.Abs(float64(heroDraw.MorphWeights()[0]-0.2)) <= 1e-4) {
		t.Fatalf("restored morph.blink = %v, want 0.2", heroDraw.MorphWeights()[0])
	}
	if !(math.Abs(float64(built.Lights[0].Doc.EffectiveIntensity()-2)) <= 1e-4) {
		t.Fatalf("restored light.intensity = %v, want 2", built.Lights[0].Doc.EffectiveIntensity())
	}
	if !(math.Abs(float64(sceneCam.Doc.EffectiveFOV()-50)) <= 1e-4) {
		t.Fatalf("restored camera.fov = %v, want 50", sceneCam.Doc.EffectiveFOV())
	}
	if got := boxDoc.Components["stats"].(map[string]any)["charge"].(float64); !(math.Abs(got-10) <= 1e-4) {
		t.Fatalf("restored stats.charge = %v, want 10", got)
	}
}

func makeQuadrantTexturePNG(t *testing.T) []byte {
	t.Helper()
	// 4x4 RGBA image with four distinct quadrants in glTF UV space (origin top-left, +U right, +V down):
	// top-left (u<0.5, v<0.5): red; top-right (u>=0.5, v<0.5): green;
	// bottom-left (u<0.5, v>=0.5): blue; bottom-right (u>=0.5, v>=0.5): yellow.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			var c color.NRGBA
			switch {
			case x < 2 && y < 2:
				c = color.NRGBA{R: 255, G: 0, B: 0, A: 255}
			case x >= 2 && y < 2:
				c = color.NRGBA{R: 0, G: 255, B: 0, A: 255}
			case x < 2 && y >= 2:
				c = color.NRGBA{R: 0, G: 0, B: 255, A: 255}
			default:
				c = color.NRGBA{R: 255, G: 255, B: 0, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestUVRotationAndTintRenderVisibly(t *testing.T) {
	texBytes := makeQuadrantTexturePNG(t)
	// Full-viewport quad in XY plane facing +Z with UVs in [0, 1]^2 (v=0 at top, v=1 at bottom).
	gltfDoc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0}}},
		Buffers:     []gltf.Buffer{{Data: texBytes}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: len(texBytes)}},
		Images:      []gltf.Image{{Name: "quad", BufferView: 0, MimeType: "image/png"}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:             "QuadMat",
			BaseColorFactor:  math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			Unlit:            true,
			BaseColorTexture: &gltf.TextureRef{TextureIndex: 0},
		}},
		Meshes: []gltf.Mesh{{
			Name: "Quad",
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   0,
				Positions:  []math3d.Vec3{{X: -1, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: -1, Y: -1, Z: 0}},
				Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
				TexCoords0: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
				Indices:    []uint32{0, 3, 2, 0, 2, 1},
			}},
		}},
		Nodes: []gltf.Node{{Name: "QuadNode", Parent: -1, Mesh: 0, Light: -1, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "quad", Model: "quad.glb"}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointerDocResolver{"quad.glb": gltfDoc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
		Width:   32,
		Height:  32,
		Shading: scenemodel.ShadingUnlit,
	})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)

	// Unrotated: top-left pixel (8, 8) samples (u=0.25, v=0.25) -> red.
	img0, err := ir.Render(cam)
	if err != nil {
		t.Fatalf("Render(0): %v", err)
	}
	tl0 := img0.RGBAAt(8, 8)
	if tl0.R < 200 || tl0.G > 40 || tl0.B > 40 {
		t.Fatalf("unrotated top-left = %v, want red", tl0)
	}

	// Rotate UV by +pi/2 CCW via ApplyPointers (with repeat wrap):
	// (u=0.25, v=0.25) -> u' = 0.25, v' = -0.25 (wraps to 0.75) -> bottom-left quadrant (blue)!
	if n := built.ApplyPointers("quad", []gltf.PointerSample{{
		Pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/rotation",
		Values:  []float32{float32(math.Pi / 2)},
	}}); n != 1 {
		t.Fatalf("ApplyPointers(rotation) = %d, want 1", n)
	}
	imgPtr, err := ir.Render(cam)
	if err != nil {
		t.Fatalf("Render(ptr pi/2): %v", err)
	}
	tlPtr := imgPtr.RGBAAt(8, 8)
	if tlPtr.B < 200 || tlPtr.R > 40 || tlPtr.G > 40 {
		t.Fatalf("ApplyPointers UVRotation=pi/2 top-left = %v, want blue", tlPtr)
	}

	// Drive UVRotation=pi via BindAnimClip:
	// (u=0.25, v=0.25) -> u'=-0.25 (0.75), v'=-0.25 (0.75) -> bottom-right quadrant (yellow)!
	// Also verify tint on glTF sub-node "quad/QuadNode" composes into Material.BaseColor.XYZ (halving green to ~0.5 -> orange-ish / red-dominant).
	rotClip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "quad", Property: animclip.PropertyMaterialUVRotation, Keys: []resource.Key{{Time: 0, Value: float32(math.Pi)}}},
		},
	}
	pRot, err := animclip.NewPlayer(rotClip, nil, scenemodel.BindAnimClip(built, "quad"))
	if err != nil {
		t.Fatalf("NewPlayer(rot): %v", err)
	}
	pRot.Seek(0)
	imgBind, err := ir.Render(cam)
	if err != nil {
		t.Fatalf("Render(bind pi): %v", err)
	}
	tlBind := imgBind.RGBAAt(8, 8)
	if tlBind.R < 200 || tlBind.G < 200 || tlBind.B > 40 {
		t.Fatalf("BindAnimClip UVRotation=pi top-left = %v, want yellow", tlBind)
	}

	// Sub-node tint ("quad/QuadNode", docObj==nil) updates Part.Material.BaseColor.XYZ directly alongside material.baseColor.
	subTintClip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "quad/QuadNode", Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#ff0000"}}},
		},
	}
	pSubTint, err := animclip.NewPlayer(subTintClip, nil, scenemodel.BindAnimClip(built, "quad"))
	if err != nil {
		t.Fatalf("NewPlayer(subTint): %v", err)
	}
	pSubTint.Seek(0)
	if got := built.Drawables[0].Parts[0].Material.BaseColor; !(got.X >= 0.99) || !(got.Y <= 0.01) || !(got.Z <= 0.01) {
		t.Fatalf("sub-node tint BaseColor = %v, want red (1, 0, 0)", got)
	}

	// Reset sub-node tint and verify object-level tint (#808080) tints rendered pixels ONCE (not squared).
	pSubTint.CaptureBaseline() // ensure no panic; reset base color to white & rotation to 0
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	built.Drawables[0].Parts[0].Material.UVRotation = 0
	objTintClip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "quad", Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#808080"}}},
		},
	}
	pObjTint, err := animclip.NewPlayer(objTintClip, nil, scenemodel.BindAnimClip(built, "quad"))
	if err != nil {
		t.Fatalf("NewPlayer(objTint): %v", err)
	}
	pObjTint.Seek(0)
	imgTint, err := ir.Render(cam)
	if err != nil {
		t.Fatalf("Render(objTint): %v", err)
	}
	tlTint := imgTint.RGBAAt(8, 8)
	// Red pixel (255,0,0) tinted by #808080 (sRGB 128) must render near R=128 (NOT squared ~64!).
	if tlTint.R < 110 || tlTint.R > 145 || tlTint.G > 20 || tlTint.B > 20 {
		t.Fatalf("object tint #808080 on red pixel = %v, want R~128 (single tint, not squared)", tlTint)
	}
}

func TestApplyPointersPartialEmissiveAndCameraCleanup(t *testing.T) {
	doc := makeRichPointerModelDoc(t)
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "hero.glb"}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	// Partial emissiveStrength-only update composes with initial emissiveFactor (0.25, 0.5, 0).
	if n := built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/materials/0/extensions/KHR_materials_emissive_strength/emissiveStrength",
		Values:  []float32{4},
	}}); n != 1 {
		t.Fatalf("emissiveStrength-only applied = %d, want 1", n)
	}
	part := &built.Drawables[0].Parts[0]
	if !part.Material.Emissive.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 0}, 1e-5) {
		t.Fatalf("emissiveStrength-only Emissive = %v, want (1, 2, 0)", part.Material.Emissive)
	}

	// Subsequent emissiveFactor-only update keeps the live emissiveStrength=4.
	if n := built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/materials/0/emissiveFactor",
		Values:  []float32{0.5, 0, 0.25},
	}}); n != 1 {
		t.Fatalf("emissiveFactor-only applied = %d, want 1", n)
	}
	if !part.Material.Emissive.ApproxEqual(math3d.Vec3{X: 2, Y: 0, Z: 1}, 1e-5) {
		t.Fatalf("emissiveFactor-only Emissive = %v, want (2, 0, 1)", part.Material.Emissive)
	}

	// perspective/aspectRatio is unused and must NOT be counted as applied.
	if n := built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/cameras/0/perspective/aspectRatio",
		Values:  []float32{1.5},
	}}); n != 0 {
		t.Fatalf("perspective/aspectRatio applied = %d, want 0", n)
	}

	// perspective/yfov alone must NOT overwrite untouched camera Near/Far.
	var perspCam, orthoCam *scenemodel.Camera
	for _, c := range built.Cameras {
		if c.Doc.EffectiveProjection() == sceneformat.ProjectionPerspective {
			perspCam = c
		} else {
			orthoCam = c
		}
	}
	customNear := float32(1.25)
	perspCam.Doc.Near = &customNear
	if n := built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/cameras/0/perspective/yfov",
		Values:  []float32{math3d.DegToRad(45)},
	}}); n != 1 {
		t.Fatalf("yfov-only applied = %d, want 1", n)
	}
	if perspCam.Doc.EffectiveNear() != 1.25 {
		t.Fatalf("yfov-only overwrote camera Near to %v, want 1.25", perspCam.Doc.EffectiveNear())
	}

	// orthographic/ymag followed by a separate orthographic/xmag-only call must NOT ignore xmag.
	built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/cameras/1/orthographic/ymag",
		Values:  []float32{6},
	}})
	if !(math.Abs(float64(orthoCam.Doc.EffectiveOrthoHeight()-12)) <= 1e-4) {
		t.Fatalf("after ymag=6 OrthoHeight = %v, want 12", orthoCam.Doc.EffectiveOrthoHeight())
	}
	// origXMag=4, origYMag=2 => xmag=8 maps to ymag=4 => OrthoHeight=8.
	built.ApplyPointers("hero", []gltf.PointerSample{{
		Pointer: "/cameras/1/orthographic/xmag",
		Values:  []float32{8},
	}})
	if !(math.Abs(float64(orthoCam.Doc.EffectiveOrthoHeight()-8)) <= 1e-4) {
		t.Fatalf("subsequent xmag-only OrthoHeight = %v, want 8", orthoCam.Doc.EffectiveOrthoHeight())
	}
}

func TestBuildKeepsTextureTransformTexCoordOverrideWhenOffsetAnimates(t *testing.T) {
	texBytes := encodePointerTestPNG(t, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	one := 1
	tr := gltf.TextureTransform{Offset: [2]float32{0.3, 0}, Scale: [2]float32{1, 1}, TexCoord: &one}
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Material:   0,
		Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		TexCoords0: []math3d.Vec2{{X: 0.1, Y: 0.2}, {X: 0.9, Y: 0.3}, {X: 0.4, Y: 0.8}},
		TexCoords1: []math3d.Vec2{{X: 0.5, Y: 0.5}, {X: 0.25, Y: 0.75}, {X: 0.6, Y: 0.1}},
		Indices:    []uint32{0, 1, 2},
	}
	doc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0}}},
		Buffers:     []gltf.Buffer{{Data: texBytes}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteLength: len(texBytes)}},
		Images:      []gltf.Image{{Name: "white", BufferView: 0, MimeType: "image/png"}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:             "Scroll",
			BaseColorFactor:  math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor:  1,
			BaseColorTexture: &gltf.TextureRef{TextureIndex: 0, TexCoord: 0, Transform: &tr},
		}},
		Meshes: []gltf.Mesh{{Name: "Tri", Primitives: []gltf.Primitive{prim}}},
		Nodes:  []gltf.Node{{Name: "Body", Parent: -1, Mesh: 0, Light: -1, Camera: -1, Skin: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{{Name: "Scroll", Duration: 1, Pointers: []gltf.PointerChannel{{
			Pointer:       "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/offset",
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 1},
			Values:        []float32{0.3, 0, 1.3, 0},
			Stride:        2,
		}}}},
	}
	sceneDoc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "hero.glb"}}}}}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	part := built.Drawables[0].Parts[0]
	// The transform's texCoord override selects TEXCOORD_1, which the mesh carries untransformed while Material.UVTransform holds the animated offset.
	matched := 0
	for i, pos := range part.Mesh.Positions {
		for j, p := range prim.Positions {
			if p.ApproxEqual(pos, 1e-6) {
				matched++
				if !part.Mesh.UVs[i].ApproxEqual(prim.TexCoords1[j], 1e-6) {
					t.Fatalf("mesh UV %d = %v, want TEXCOORD_1 %v", i, part.Mesh.UVs[i], prim.TexCoords1[j])
				}
			}
		}
	}
	if matched == 0 {
		t.Fatal("no mesh vertex matched a primitive position")
	}
	if want := (render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: tr.Offset}); part.Material.UVTransform != want {
		t.Fatalf("UVTransform = %+v, want %+v", part.Material.UVTransform, want)
	}
}
