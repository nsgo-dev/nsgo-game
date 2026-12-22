package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func vrmEncodePNGDataURI(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func vrmSolidImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func vrmWrapGLB(t *testing.T, jsonChunk []byte) []byte {
	t.Helper()
	jp := append([]byte(nil), jsonChunk...)
	for len(jp)%4 != 0 {
		jp = append(jp, ' ')
	}
	totalLen := 12 + 8 + len(jp)
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x46546C67))
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jp)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A))
	out.Write(jp)
	return out.Bytes()
}

func makeSceneVRMModel(t *testing.T, lookAtType string) []byte {
	t.Helper()
	var buf bytes.Buffer
	// 4 vertices for a quad facing +Z: positions (48B), normals (48B), UVs (32B),
	// morph delta 0 (48B), morph delta 1 (48B), morph delta 2 (48B), indices (12B) = 284B.
	pos := [][3]float32{{-1, -1, 0}, {1, -1, 0}, {1, 1, 0}, {-1, 1, 0}}
	nrm := [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
	uv := [][2]float32{{0, 1}, {1, 1}, {1, 0}, {0, 0}}
	d0 := [][3]float32{{0, 0.2, 0}, {0, 0.2, 0}, {0, 0.2, 0}, {0, 0.2, 0}}
	d1 := [][3]float32{{0, -0.1, 0}, {0, -0.1, 0}, {0, -0.1, 0}, {0, -0.1, 0}}
	d2 := [][3]float32{{0.1, 0, 0}, {0.1, 0, 0}, {0.1, 0, 0}, {0.1, 0, 0}}
	idx := []uint16{0, 1, 2, 0, 2, 3}
	for _, a := range [][][3]float32{pos, nrm} {
		for _, v := range a {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
	}
	for _, v := range uv {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	for _, a := range [][][3]float32{d0, d1, d2} {
		for _, v := range a {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
	}
	for _, i := range idx {
		_ = binary.Write(&buf, binary.LittleEndian, i)
	}
	bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	doc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtVRMCVRM, gltf.ExtVRMCMaterialsMToon},
		"extensionsRequired": []string{gltf.ExtVRMCVRM, gltf.ExtVRMCMaterialsMToon},
		"buffers":            []map[string]any{{"uri": bufURI, "byteLength": buf.Len()}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": 0, "byteLength": 48},
			{"buffer": 0, "byteOffset": 48, "byteLength": 48},
			{"buffer": 0, "byteOffset": 96, "byteLength": 32},
			{"buffer": 0, "byteOffset": 128, "byteLength": 48},
			{"buffer": 0, "byteOffset": 176, "byteLength": 48},
			{"buffer": 0, "byteOffset": 224, "byteLength": 48},
			{"buffer": 0, "byteOffset": 272, "byteLength": 12},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-1, -1, 0}, "max": []float32{1, 1, 0}},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 3, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{0, 0.2, 0}, "max": []float32{0, 0.2, 0}},
			{"bufferView": 4, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{0, -0.1, 0}, "max": []float32{0, -0.1, 0}},
			{"bufferView": 5, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{0.1, 0, 0}, "max": []float32{0.1, 0, 0}},
			{"bufferView": 6, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
		"materials": []map[string]any{
			{
				"name": "FaceMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1, 1, 1, 1},
				},
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                   "1.0",
						"shadeColorFactor":              []float32{0.5, 0.5, 0.5},
						"uvAnimationScrollXSpeedFactor": 0.5,
					},
				},
			},
		},
		"meshes": []map[string]any{
			{
				"name":    "FaceMesh",
				"weights": []float32{0, 0, 0},
				"primitives": []map[string]any{
					{
						"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
						"indices":    6,
						"targets": []map[string]any{
							{"POSITION": 3},
							{"POSITION": 4},
							{"POSITION": 5},
						},
						"material": 0,
					},
				},
			},
			{
				"name": "SimpleMesh",
				"primitives": []map[string]any{
					{
						"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
						"indices":    6,
						"material":   0,
					},
				},
			},
		},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 1, 0}, "children": []int{1}},
			{"name": "Spine", "translation": []float32{0, 0.3, 0}, "children": []int{2}},
			{"name": "Head", "translation": []float32{0, 0.3, 0}, "children": []int{3, 4, 5, 8}},
			{"name": "LeftEye"},
			{"name": "RightEye"},
			{"name": "HeadMeshNode", "mesh": 0},
			{"name": "BodyMeshNode", "mesh": 1},
			{"name": "FirstPersonHands", "mesh": 1},
			{"name": "AutoHeadHair", "mesh": 1},
		},
		"scenes": []map[string]any{{"nodes": []int{0, 6, 7}}},
		"scene":  0,
		"extensions": map[string]any{
			gltf.ExtVRMCVRM: map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":    "SceneAvatar",
					"version": "1.0",
					"authors": []string{"Creator"},
				},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":     map[string]any{"node": 0},
						"spine":    map[string]any{"node": 1},
						"head":     map[string]any{"node": 2},
						"leftEye":  map[string]any{"node": 3},
						"rightEye": map[string]any{"node": 4},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]any{
							"overrideBlink":  "block",
							"overrideLookAt": "blend",
							"overrideMouth":  "blend",
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 0, "weight": 0.9},
							},
							"materialColorBinds": []map[string]any{
								{"material": 0, "type": "color", "targetValue": []float32{0.2, 0.8, 0.4, 1}},
								{"material": 0, "type": "shadeColor", "targetValue": []float32{0.1, 0.3, 0.2, 1}},
							},
							"textureTransformBinds": []map[string]any{
								{"material": 0, "scale": []float32{2, 2}, "offset": []float32{0.5, 0.25}},
							},
						},
						"blink": map[string]any{
							"isBinary": true,
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 1, "weight": 1.0},
							},
						},
						"aa": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 2, "weight": 1.0},
							},
						},
						"lookLeft": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 2, "weight": 0.5},
							},
						},
					},
				},
				"lookAt": map[string]any{
					"offsetFromHeadBone":      []float32{0, 0.05, 0},
					"type":                    lookAtType,
					"rangeMapHorizontalInner": map[string]any{"inputMaxValue": 90, "outputScale": 8},
					"rangeMapHorizontalOuter": map[string]any{"inputMaxValue": 90, "outputScale": 16},
					"rangeMapVerticalDown":    map[string]any{"inputMaxValue": 90, "outputScale": 10},
					"rangeMapVerticalUp":      map[string]any{"inputMaxValue": 90, "outputScale": 12},
				},
				"firstPerson": map[string]any{
					"meshAnnotations": []map[string]any{
						{"node": 5, "type": "thirdPersonOnly"},
						{"node": 6, "type": "both"},
						{"node": 7, "type": "firstPersonOnly"},
						{"node": 8, "type": "auto"},
					},
				},
			},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return vrmWrapGLB(t, raw)
}

func TestVRMControllerEndToEnd(t *testing.T) {
	vrmBytes := makeSceneVRMModel(t, "bone")
	files := fstest.MapFS{
		"models/avatar.glb": &fstest.MapFile{Data: vrmBytes},
	}
	sceneYAML := `version: 4
name: VRMScene
layers:
  - name: main
    objects:
      - id: hero
        model: models/avatar.glb
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	model := built.Models["hero"]
	if model == nil || model.Doc == nil || model.Doc.VRM == nil {
		t.Fatal("built hero model missing VRM document")
	}

	origBaseColor := model.Doc.Materials[0].BaseColorFactor
	ctrl, err := scenemodel.NewVRMController(model)
	if err != nil {
		t.Fatalf("NewVRMController: %v", err)
	}
	if ctrl.Meta() == nil || ctrl.Meta().Name != "SceneAvatar" {
		t.Fatalf("Meta() = %+v", ctrl.Meta())
	}
	bm, err := ctrl.BoneMap()
	if err != nil {
		t.Fatalf("BoneMap(): %v", err)
	}
	if bm.Bones["Head"] != "Head" || bm.Bones["Hips"] != "Hips" {
		t.Errorf("unexpected BoneMap: %+v", bm.Bones)
	}

	// Default third-person visibility: thirdPersonOnly (5), both (6), auto (8) visible; firstPersonOnly (7) hidden.
	if !model.Nodes[5].Visible || !model.Nodes[6].Visible || model.Nodes[7].Visible || !model.Nodes[8].Visible {
		t.Errorf("initial third-person visibility = (%v, %v, %v, %v), want (true, true, false, true)",
			model.Nodes[5].Visible, model.Nodes[6].Visible, model.Nodes[7].Visible, model.Nodes[8].Visible)
	}

	// First-person mode: thirdPersonOnly (5) and auto head-child (8) hidden; both (6) and firstPersonOnly (7) visible.
	ctrl.SetFirstPersonMode(true)
	if !ctrl.FirstPersonMode() {
		t.Error("FirstPersonMode() = false, want true")
	}
	if model.Nodes[5].Visible || !model.Nodes[6].Visible || !model.Nodes[7].Visible || model.Nodes[8].Visible {
		t.Errorf("first-person visibility = (%v, %v, %v, %v), want (false, true, true, false)",
			model.Nodes[5].Visible, model.Nodes[6].Visible, model.Nodes[7].Visible, model.Nodes[8].Visible)
	}
	ctrl.SetFirstPersonMode(false)
	if !model.Nodes[5].Visible || !model.Nodes[6].Visible || model.Nodes[7].Visible || !model.Nodes[8].Visible {
		t.Errorf("restored third-person visibility = (%v, %v, %v, %v), want (true, true, false, true)",
			model.Nodes[5].Visible, model.Nodes[6].Visible, model.Nodes[7].Visible, model.Nodes[8].Visible)
	}

	// Expressions + override rules + UV animation time + LookAt bone mode:
	ctrl.SetExpression("happy", 0.5)
	ctrl.SetExpression("blink", 1.0) // blocked by happy!
	ctrl.SetExpression("aa", 1.0)    // blended by happy (1 - 0.5 = 0.5)!
	ctrl.SetLookAtTarget(math3d.Vec3{X: 2, Y: 1.65, Z: 2})
	ctrl.Update(500 * time.Millisecond)

	if ctrl.EffectiveExpression("blink") != 0 {
		t.Errorf("effective blink = %v, want 0 (blocked by happy)", ctrl.EffectiveExpression("blink"))
	}
	if !math3d.ApproxEqual(ctrl.EffectiveExpression("aa"), 0.5, 1e-5) {
		t.Errorf("effective aa = %v, want 0.5 (blended by happy)", ctrl.EffectiveExpression("aa"))
	}
	headDrawable, ok := scene3d.AttachmentAs[*scenemodel.Drawable](model.Nodes[5], scenemodel.AttachmentKey)
	if !ok || headDrawable == nil {
		t.Fatal("missing head drawable")
	}
	mw := headDrawable.MorphWeights()
	if len(mw) != 3 || !math3d.ApproxEqual(mw[0], 0.45, 1e-5) || mw[1] != 0 || !math3d.ApproxEqual(mw[2], 0.5, 1e-5) {
		t.Errorf("head morph weights = %v, want [0.45, 0, 0.5]", mw)
	}

	// Verify live material color & UV transform changed while *gltf.Document was NOT mutated.
	faceMat := headDrawable.Parts[0].Material
	if !math3d.ApproxEqual(faceMat.BaseColor.X, 0.6, 1e-4) || !math3d.ApproxEqual(faceMat.BaseColor.Y, 0.9, 1e-4) {
		t.Errorf("live BaseColor = %v, want ~(0.6, 0.9, 0.7, 1)", faceMat.BaseColor)
	}
	if !math3d.ApproxEqual(faceMat.UVTransform.Offset[0], 0.25, 1e-4) || !math3d.ApproxEqual(faceMat.UVTransform.Scale[0], 1.5, 1e-4) {
		t.Errorf("live UVTransform = %+v, want scale ~(1.5,1.5) offset ~(0.25,0.125)", faceMat.UVTransform)
	}
	if !math3d.ApproxEqual(faceMat.Toon.UVAnimationTime, 0.5, 1e-5) {
		t.Errorf("live UVAnimationTime = %v, want 0.5", faceMat.Toon.UVAnimationTime)
	}
	if model.Doc.Materials[0].BaseColorFactor != origBaseColor {
		t.Errorf("gltf.Document was mutated! BaseColorFactor = %v, want %v", model.Doc.Materials[0].BaseColorFactor, origBaseColor)
	}

	// Verify LookAt rotated LeftEye and RightEye toward +X (left), scaled by overrideLookAt (0.5).
	leftFwd := model.Nodes[3].Local.Rot.RotateVec3(math3d.Vec3{Z: 1})
	rightFwd := model.Nodes[4].Local.Rot.RotateVec3(math3d.Vec3{Z: 1})
	if !(leftFwd.X > rightFwd.X && rightFwd.X > 0.02) {
		t.Errorf("eye forward vectors = (L %v, R %v), want L.X > R.X > 0.02 (asymmetric outer/inner)", leftFwd, rightFwd)
	}

	// Clear LookAt and reset expressions: everything restores cleanly.
	ctrl.ClearLookAtTarget()
	ctrl.ResetExpressions()
	ctrl.Apply()
	if math.Abs(float64(model.Nodes[3].Local.Rot.Dot(math3d.QuatIdentity()))) < 0.9999 {
		t.Errorf("LeftEye rot after ClearLookAtTarget = %v, want identity", model.Nodes[3].Local.Rot)
	}
	if !math3d.ApproxEqual(headDrawable.Parts[0].Material.BaseColor.X, 1, 1e-5) {
		t.Errorf("BaseColor after ResetExpressions = %v, want white", headDrawable.Parts[0].Material.BaseColor)
	}
}

func renderSceneCenterPixel(t *testing.T, built *scenemodel.Built, light render3d.LightRig) color.NRGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: sr.Device().SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if _, err := r.Prepare(cam, light); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	b := img.Bounds()
	px := img.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	return color.NRGBA(px)
}

func buildQuadMToonScene(t *testing.T, quadNormal math3d.Vec3, mtoonExt map[string]any, baseColor [4]float32, images []string, baseTexIdx *int) *scenemodel.Built {
	t.Helper()
	var buf bytes.Buffer
	n := quadNormal.Norm()
	pos := [][3]float32{{-2, -2, 0}, {2, -2, 0}, {2, 2, 0}, {-2, 2, 0}}
	nrm := [][3]float32{{n.X, n.Y, n.Z}, {n.X, n.Y, n.Z}, {n.X, n.Y, n.Z}, {n.X, n.Y, n.Z}}
	uv := [][2]float32{{0, 1}, {1, 1}, {1, 0}, {0, 0}}
	idx := []uint16{0, 1, 2, 0, 2, 3}
	for _, v := range pos {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	for _, v := range nrm {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	for _, v := range uv {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	for _, i := range idx {
		_ = binary.Write(&buf, binary.LittleEndian, i)
	}
	bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	pbr := map[string]any{
		"baseColorFactor": baseColor[:],
	}
	if baseTexIdx != nil {
		pbr["baseColorTexture"] = map[string]any{"index": *baseTexIdx}
	}

	rawImages := make([]map[string]any, len(images))
	rawTextures := make([]map[string]any, len(images))
	for i, uri := range images {
		rawImages[i] = map[string]any{"uri": uri}
		rawTextures[i] = map[string]any{"source": i, "sampler": 0}
	}

	doc := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{gltf.ExtVRMCMaterialsMToon},
		"buffers":        []map[string]any{{"uri": bufURI, "byteLength": buf.Len()}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": 0, "byteLength": 48},
			{"buffer": 0, "byteOffset": 48, "byteLength": 48},
			{"buffer": 0, "byteOffset": 96, "byteLength": 32},
			{"buffer": 0, "byteOffset": 128, "byteLength": 12},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-2, -2, 0}, "max": []float32{2, 2, 0}},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 3, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
		"samplers": []map[string]any{
			{"magFilter": 9728, "minFilter": 9728, "wrapS": 10497, "wrapT": 10497},
		},
		"images":   rawImages,
		"textures": rawTextures,
		"materials": []map[string]any{
			{
				"name":                 "MToonQuad",
				"doubleSided":          true,
				"pbrMetallicRoughness": pbr,
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: mtoonExt,
				},
			},
		},
		"meshes": []map[string]any{
			{
				"name": "Quad",
				"primitives": []map[string]any{
					{"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}, "indices": 3, "material": 0},
				},
			},
		},
		"nodes":  []map[string]any{{"name": "Quad", "mesh": 0}},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return buildMToonScene(t, raw, nil, "")
}

func TestSceneModelMToonExtendedGPURendering(t *testing.T) {
	backLight := render3d.LightRig{
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		},
	}
	frontLight := render3d.LightRig{
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		},
	}

	blueURI := vrmEncodePNGDataURI(t, vrmSolidImage(2, 2, color.NRGBA{R: 0, G: 0, B: 255, A: 255}))
	greenURI := vrmEncodePNGDataURI(t, vrmSolidImage(2, 2, color.NRGBA{R: 0, G: 255, B: 0, A: 255}))
	redURI := vrmEncodePNGDataURI(t, vrmSolidImage(2, 2, color.NRGBA{R: 255, G: 0, B: 0, A: 255}))
	whiteURI := vrmEncodePNGDataURI(t, vrmSolidImage(2, 2, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))

	// 1. ShadeMultiplyTexture: lit baseColor is pure red, shadeColorFactor white * blue shadeMultiplyTexture -> shaded quad renders blue!
	bShade := buildQuadMToonScene(t, math3d.Vec3{Z: 1}, map[string]any{
		"specVersion":          "1.0",
		"shadeColorFactor":     []float32{1, 1, 1},
		"shadeMultiplyTexture": map[string]any{"index": 0},
		"shadingToonyFactor":   1.0,
	}, [4]float32{1, 0, 0, 1}, []string{blueURI}, nil)
	pxShade := renderSceneCenterPixel(t, bShade, backLight)
	if pxShade.B < 200 || pxShade.R > 30 || pxShade.G > 30 {
		t.Errorf("scenemodel ShadeMultiplyTexture pixel = %+v, want blue", pxShade)
	}

	// 2. MatcapTexture + MatcapFactor: black base with green matcap renders green.
	bMatcap := buildQuadMToonScene(t, math3d.Vec3{Z: 1}, map[string]any{
		"specVersion":   "1.0",
		"matcapFactor":  []float32{1, 1, 1},
		"matcapTexture": map[string]any{"index": 0},
	}, [4]float32{0, 0, 0, 1}, []string{greenURI}, nil)
	pxMatcap := renderSceneCenterPixel(t, bMatcap, frontLight)
	if pxMatcap.G < 200 || pxMatcap.R > 30 || pxMatcap.B > 30 {
		t.Errorf("scenemodel MatcapTexture pixel = %+v, want green", pxMatcap)
	}

	// 3. RimMultiplyTexture: grazing normal with white parametricRimColorFactor * red rimMultiplyTexture renders red.
	bRim := buildQuadMToonScene(t, math3d.Vec3{X: 0.96, Z: 0.28}, map[string]any{
		"specVersion":                     "1.0",
		"parametricRimColorFactor":        []float32{1, 1, 1},
		"parametricRimFresnelPowerFactor": 1.0,
		"rimMultiplyTexture":              map[string]any{"index": 0},
	}, [4]float32{0, 0, 0, 1}, []string{redURI}, nil)
	pxRim := renderSceneCenterPixel(t, bRim, backLight)
	if pxRim.R < 150 || pxRim.G > 30 || pxRim.B > 30 {
		t.Errorf("scenemodel RimMultiplyTexture pixel = %+v, want red", pxRim)
	}

	// 4. ShadingShiftTexture: grazing light (N·L = -0.25, shadowed at threshold 0) lifted into lit band by white shift map (scale 0.6).
	grazingLight := render3d.LightRig{
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 0.968, Z: 0.25}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		},
	}
	bNoShift := buildQuadMToonScene(t, math3d.Vec3{Z: 1}, map[string]any{
		"specVersion":        "1.0",
		"shadeColorFactor":   []float32{0.05, 0.05, 0.05},
		"shadingToonyFactor": 1.0,
	}, [4]float32{1, 1, 1, 1}, nil, nil)
	pxNoShift := renderSceneCenterPixel(t, bNoShift, grazingLight)
	bShift := buildQuadMToonScene(t, math3d.Vec3{Z: 1}, map[string]any{
		"specVersion":         "1.0",
		"shadeColorFactor":    []float32{0.05, 0.05, 0.05},
		"shadingShiftTexture": map[string]any{"index": 0, "scale": 0.6},
		"shadingToonyFactor":  1.0,
	}, [4]float32{1, 1, 1, 1}, []string{whiteURI}, nil)
	pxShift := renderSceneCenterPixel(t, bShift, grazingLight)
	if pxShift.R <= pxNoShift.R+100 {
		t.Errorf("scenemodel ShadingShiftTexture did not lift pixel: noShift=%+v shift=%+v", pxNoShift, pxShift)
	}

	// 5. UVAnimation scroll visibly shifts base texture sampling when UVAnimationTime advances.
	splitImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			if x < 2 {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
			}
		}
	}
	splitURI := vrmEncodePNGDataURI(t, splitImg)
	zeroIdx := 0
	bUV := buildQuadMToonScene(t, math3d.Vec3{Z: 1}, map[string]any{
		"specVersion":                   "1.0",
		"uvAnimationScrollXSpeedFactor": 0.5,
		"shadingToonyFactor":            1.0,
	}, [4]float32{1, 1, 1, 1}, []string{splitURI}, &zeroIdx)
	pxUV0 := renderSceneCenterPixel(t, bUV, frontLight)
	bUV.Drawables[0].Parts[0].Material.Toon.UVAnimationTime = 1.2
	pxUV1 := renderSceneCenterPixel(t, bUV, frontLight)
	if pxUV0 == pxUV1 {
		t.Errorf("scenemodel UVAnimation did not change pixel between t=0 (%+v) and t=1.2 (%+v)", pxUV0, pxUV1)
	}
}

func TestVRMControllerExpressionLookAtMode(t *testing.T) {
	vrmBytes := makeSceneVRMModel(t, "expression")
	files := fstest.MapFS{
		"models/avatar_expr.glb": &fstest.MapFile{Data: vrmBytes},
	}
	sceneYAML := `version: 4
name: VRMExprLookAt
layers:
  - name: main
    objects:
      - id: hero
        model: models/avatar_expr.glb
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	model := built.Models["hero"]
	ctrl, err := scenemodel.NewVRMController(model)
	if err != nil {
		t.Fatalf("NewVRMController: %v", err)
	}

	// Target 45 degrees left -> lookLeft expression gets 0.5*16 clamped to 1.0 -> morph 2 = 0.5.
	ctrl.SetLookAtTarget(math3d.Vec3{X: 2, Y: 1.65, Z: 2})
	ctrl.Apply()
	if ctrl.EffectiveExpression("lookLeft") < 0.99 {
		t.Errorf("expression lookAt lookLeft = %v, want 1.0", ctrl.EffectiveExpression("lookLeft"))
	}
	headDrawable, _ := scene3d.AttachmentAs[*scenemodel.Drawable](model.Nodes[5], scenemodel.AttachmentKey)
	if mw := headDrawable.MorphWeights(); len(mw) < 3 || !math3d.ApproxEqual(mw[2], 0.5, 1e-4) {
		t.Errorf("expression lookAt morph[2] = %v, want 0.5", mw)
	}

	// Activating happy (overrideLookAt: blend) at 0.5 scales lookLeft to 0.5.
	ctrl.SetExpression("happy", 0.5)
	ctrl.Apply()
	if !math3d.ApproxEqual(ctrl.EffectiveExpression("lookLeft"), 0.5, 1e-4) {
		t.Errorf("expression lookAt under happy blend = %v, want 0.5", ctrl.EffectiveExpression("lookLeft"))
	}
}

func TestSceneModelMToonRenderQueueOffset(t *testing.T) {
	// Two coplanar transparent MToon quads at Z=0: green with renderQueueOffsetNumber +3 declared FIRST,
	// red with renderQueueOffsetNumber 0 declared SECOND. Green must draw after red (on top).
	makeBlendQuad := func(baseColor [4]float32, queueOffset int) []byte {
		var buf bytes.Buffer
		pos := [][3]float32{{-2, -2, 0}, {2, -2, 0}, {2, 2, 0}, {-2, 2, 0}}
		nrm := [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
		uv := [][2]float32{{0, 1}, {1, 1}, {1, 0}, {0, 0}}
		idx := []uint16{0, 1, 2, 0, 2, 3}
		for _, v := range pos {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
		for _, v := range nrm {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
		for _, v := range uv {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
		for _, i := range idx {
			_ = binary.Write(&buf, binary.LittleEndian, i)
		}
		bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
		raw := map[string]any{
			"asset":          map[string]any{"version": "2.0"},
			"extensionsUsed": []string{gltf.ExtVRMCMaterialsMToon},
			"buffers":        []map[string]any{{"uri": bufURI, "byteLength": buf.Len()}},
			"bufferViews": []map[string]any{
				{"buffer": 0, "byteOffset": 0, "byteLength": 48},
				{"buffer": 0, "byteOffset": 48, "byteLength": 48},
				{"buffer": 0, "byteOffset": 96, "byteLength": 32},
				{"buffer": 0, "byteOffset": 128, "byteLength": 12},
			},
			"accessors": []map[string]any{
				{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-2, -2, 0}, "max": []float32{2, 2, 0}},
				{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
				{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
				{"bufferView": 3, "componentType": 5123, "count": 6, "type": "SCALAR"},
			},
			"materials": []map[string]any{{
				"name":                 "BlendQuad",
				"alphaMode":            "BLEND",
				"doubleSided":          true,
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": baseColor[:]},
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":             "1.0",
						"renderQueueOffsetNumber": queueOffset,
						"shadingToonyFactor":      1.0,
					},
				},
			}},
			"meshes": []map[string]any{{
				"name": "Quad",
				"primitives": []map[string]any{{
					"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
					"indices":    3,
					"material":   0,
				}},
			}},
			"nodes":  []map[string]any{{"name": "QuadNode", "mesh": 0}},
			"scenes": []map[string]any{{"nodes": []int{0}}},
			"scene":  0,
		}
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal quad: %v", err)
		}
		return b
	}

	files := fstest.MapFS{
		"models/green_top.gltf": &fstest.MapFile{Data: makeBlendQuad([4]float32{0, 1, 0, 0.99}, 3)},
		"models/red_bot.gltf":   &fstest.MapFile{Data: makeBlendQuad([4]float32{1, 0, 0, 0.99}, 0)},
	}
	sceneYAML := `version: 4
name: QueueSort
layers:
  - name: main
    objects:
      - id: top
        model: models/green_top.gltf
      - id: bot
        model: models/red_bot.gltf
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	light := render3d.LightRig{
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		},
	}
	px := renderSceneCenterPixel(t, built, light)
	if px.G < 200 || px.R > 30 {
		t.Errorf("RenderQueueOffset(+3 over 0) pixel = %+v, want green on top", px)
	}
}
