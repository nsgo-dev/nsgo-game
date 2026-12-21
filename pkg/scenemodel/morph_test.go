package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type mapModels map[string]*gltf.Document

func (m mapModels) Model(path string) (*gltf.Document, error) {
	doc, ok := m[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return doc, nil
}

func loadAnimatedMorphCubeDoc(t *testing.T) *gltf.Document {
	t.Helper()
	dir := filepath.Join("..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	doc, err := gltf.LoadFS(os.DirFS(dir), "AnimatedMorphCube.gltf")
	if err != nil {
		t.Fatalf("LoadFS AnimatedMorphCube: %v", err)
	}
	return doc
}

func syntheticMultiMeshMorphDoc() *gltf.Document {
	triPos := []math3d.Vec3{{X: -1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	triNorm := []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}}
	deltaUp := []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}}
	deltaWide := []math3d.Vec3{{X: -0.5}, {X: 0.5}, {}}
	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Nodes: []gltf.Node{
			{Name: "Head", Mesh: 0, Parent: -1},
			{Name: "Teeth", Mesh: 1, Parent: -1},
			{Name: "Body", Mesh: 2, Parent: -1},
		},
		Meshes: []gltf.Mesh{
			{
				Name:    "HeadMesh",
				Weights: []float32{0.1, 0.2},
				Extras:  json.RawMessage(`{"targetNames":["smile","blink"]}`),
				Primitives: []gltf.Primitive{{
					Mode:      gltf.ModeTriangles,
					Material:  -1,
					Positions: triPos,
					Normals:   triNorm,
					Targets:   []gltf.MorphTarget{{Positions: deltaUp}, {Positions: deltaWide}},
				}},
			},
			{
				Name:   "TeethMesh",
				Extras: json.RawMessage(`{"targetNames":["smile"]}`),
				Primitives: []gltf.Primitive{{
					Mode:      gltf.ModeTriangles,
					Material:  -1,
					Positions: triPos,
					Normals:   triNorm,
					Targets:   []gltf.MorphTarget{{Positions: deltaUp}},
				}},
			},
			{
				Name: "BodyMesh",
				Primitives: []gltf.Primitive{{
					Mode:      gltf.ModeTriangles,
					Material:  -1,
					Positions: triPos,
					Normals:   triNorm,
				}},
			},
		},
	}
}

func TestBuildMorphWeightsAndDrawableAPI(t *testing.T) {
	cube := loadAnimatedMorphCubeDoc(t)
	multi := syntheticMultiMeshMorphDoc()
	models := mapModels{
		"models/AnimatedMorphCube.glb": cube,
		"models/face.glb":              multi,
	}

	// 1. Named morphWeights on AnimatedMorphCube + second instance sharing static model verification.
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:           "cubeA",
					Model:        "models/AnimatedMorphCube.glb",
					MorphWeights: map[string]float32{"thin": 0.25, "angle": 0.75},
				},
				{
					ID:           "cubeB",
					Model:        "models/AnimatedMorphCube.glb",
					MorphWeights: map[string]float32{"0": 0.5},
				},
				{
					ID:           "face1",
					Model:        "models/face.glb",
					MorphWeights: map[string]float32{"smile": 0.9},
				},
				{
					ID:    "face2",
					Model: "models/face.glb",
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	byObj := make(map[string][]*scenemodel.Drawable)
	for _, d := range built.Drawables {
		byObj[d.Object] = append(byObj[d.Object], d)
	}

	cubeA := byObj["cubeA"][0]
	cubeB := byObj["cubeB"][0]
	if got := cubeA.MorphTargetNames(); !slices.Equal(got, []string{"thin", "angle"}) {
		t.Fatalf("cubeA.MorphTargetNames() = %q, want [thin angle]", got)
	}
	if got := cubeA.MorphWeights(); !slices.Equal(got, []float32{0.25, 0.75}) {
		t.Fatalf("cubeA.MorphWeights() = %v, want [0.25 0.75]", got)
	}
	if got := cubeB.MorphWeights(); !slices.Equal(got, []float32{0.5, 0}) {
		t.Fatalf("cubeB.MorphWeights() = %v, want [0.5 0]", got)
	}
	if cubeA.MorphTargetIndex("thin") != 0 || cubeA.MorphTargetIndex("angle") != 1 || cubeA.MorphTargetIndex("0") != 0 || cubeA.MorphTargetIndex("1") != 1 || cubeA.MorphTargetIndex("nope") != -1 {
		t.Fatalf("unexpected MorphTargetIndex results on cubeA")
	}
	// Two morphed instances must have distinct MeshIDs so updating one never alters the other.
	if cubeA.Parts[0].MeshID == cubeB.Parts[0].MeshID {
		t.Fatalf("morphed instances shared MeshID %d", cubeA.Parts[0].MeshID)
	}

	// Face multi-mesh: "smile" applies to both Head and Teeth; Head keeps its glTF default 0.2 for "blink"; Body stays static and shares MeshID across face1 and face2.
	face1, face2 := byObj["face1"], byObj["face2"]
	if len(face1) != 3 || len(face2) != 3 {
		t.Fatalf("face drawable counts = %d/%d, want 3/3", len(face1), len(face2))
	}
	if got := face1[0].MorphWeights(); !slices.Equal(got, []float32{0.9, 0.2}) {
		t.Fatalf("face1 Head weights = %v, want [0.9 0.2]", got)
	}
	if got := face1[1].MorphWeights(); !slices.Equal(got, []float32{0.9}) {
		t.Fatalf("face1 Teeth weights = %v, want [0.9]", got)
	}
	if got := face1[2].MorphTargetNames(); got != nil {
		t.Fatalf("static Body MorphTargetNames() = %q, want nil", got)
	}
	if face1[2].Parts[0].MeshID != face2[2].Parts[0].MeshID {
		t.Fatalf("static Body meshes did not share MeshID (%d vs %d)", face1[2].Parts[0].MeshID, face2[2].Parts[0].MeshID)
	}

	// Drawable.SetMorphWeights validation and semantics.
	if err := cubeA.SetMorphWeights([]float32{1.0}); err != nil {
		t.Fatalf("SetMorphWeights partial: %v", err)
	}
	if got := cubeA.MorphWeights(); !slices.Equal(got, []float32{1.0, 0}) {
		t.Fatalf("after partial SetMorphWeights: %v, want [1 0]", got)
	}
	if err := cubeA.SetMorphWeights(nil); err != nil {
		t.Fatalf("SetMorphWeights nil: %v", err)
	}
	if got := cubeA.MorphWeights(); !slices.Equal(got, []float32{0, 0}) {
		t.Fatalf("after nil SetMorphWeights: %v, want [0 0]", got)
	}
	if err := cubeA.SetMorphWeights([]float32{0.1, 0.2, 0.3}); err == nil {
		t.Fatal("SetMorphWeights with too many weights succeeded, want error")
	}
	if err := cubeA.SetMorphWeights([]float32{float32(math.NaN()), 0}); err == nil {
		t.Fatal("SetMorphWeights with NaN succeeded, want error")
	}
	if err := cubeA.SetMorphWeights([]float32{float32(math.Inf(1)), 0}); err == nil {
		t.Fatal("SetMorphWeights with +Inf succeeded, want error")
	}
	if err := face1[2].SetMorphWeights([]float32{0.5}); err == nil {
		t.Fatal("SetMorphWeights on static drawable succeeded, want error")
	}
	if err := face1[2].SetMorphWeights(nil); err != nil {
		t.Fatalf("SetMorphWeights(nil) on static drawable: %v", err)
	}
	var nilDrawable *scenemodel.Drawable
	if err := nilDrawable.SetMorphWeights(nil); err == nil {
		t.Fatal("SetMorphWeights on nil drawable succeeded, want error")
	}
}

func TestBuildMorphWeightsFieldErrors(t *testing.T) {
	cube := loadAnimatedMorphCubeDoc(t)
	staticOnly := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "Box", Mesh: 0, Parent: -1}},
		Meshes: []gltf.Mesh{{
			Name: "BoxMesh",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			}},
		}},
	}
	models := mapModels{
		"models/AnimatedMorphCube.glb": cube,
		"models/static.glb":            staticOnly,
	}

	cases := []struct {
		name     string
		obj      sceneformat.ObjectDoc
		wantPath []string
	}{
		{
			name: "unknown target name",
			obj: sceneformat.ObjectDoc{
				ID:           "bad",
				Model:        "models/AnimatedMorphCube.glb",
				MorphWeights: map[string]float32{"smile": 1},
			},
			wantPath: []string{"layers", "0", "objects", "0", "morphWeights", "smile"},
		},
		{
			name: "out of range index",
			obj: sceneformat.ObjectDoc{
				ID:           "bad",
				Model:        "models/AnimatedMorphCube.glb",
				MorphWeights: map[string]float32{"2": 1},
			},
			wantPath: []string{"layers", "0", "objects", "0", "morphWeights", "2"},
		},
		{
			name: "model without morph targets",
			obj: sceneformat.ObjectDoc{
				ID:           "bad",
				Model:        "models/static.glb",
				MorphWeights: map[string]float32{"0": 0.5},
			},
			wantPath: []string{"layers", "0", "objects", "0", "morphWeights", "0"},
		},
		{
			name: "missing model",
			obj: sceneformat.ObjectDoc{
				ID:           "bad",
				MorphWeights: map[string]float32{"thin": 0.5},
			},
			wantPath: []string{"layers", "0", "objects", "0", "morphWeights"},
		},
		{
			name: "non-finite weight",
			obj: sceneformat.ObjectDoc{
				ID:           "bad",
				Model:        "models/AnimatedMorphCube.glb",
				MorphWeights: map[string]float32{"thin": float32(math.NaN())},
			},
			wantPath: []string{"layers", "0", "objects", "0", "morphWeights", "thin"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 4,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{tc.obj}}},
			}
			_, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
			if err == nil {
				t.Fatal("Build succeeded, want error")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("error %v is not a *sceneformat.FieldError", err)
			}
			if !slices.Equal(fe.Path, tc.wantPath) {
				t.Fatalf("FieldError.Path = %q, want %q (err=%v)", fe.Path, tc.wantPath, err)
			}
		})
	}
}

func morphCubeTestScene(weights map[string]float32) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: 4,
		Name:    "MorphCube",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:           "cube",
					Model:        "models/AnimatedMorphCube.glb",
					MorphWeights: weights,
				},
			},
		}},
	}
}

func renderMorphCubeSoftware(t *testing.T, built *scenemodel.Built) *image.RGBA {
	t.Helper()
	const (
		w = 160
		h = 120
	)
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.6, Y: 2.0, Z: 3.2}, math3d.DegToRad(45), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.28}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.6, Y: -0.8, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.98, Z: 0.95},
			Intensity: 2.2,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "scenemodel.morph.golden",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1b2028)}},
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
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// TestAnimatedMorphCubeGolden renders AnimatedMorphCube at two distinct morphWeights sets through scenemodel.Renderer on the software GPU and compares both frames against testdata/golden/morph_cube_angle.png and morph_cube_thin.png. UPDATE_GOLDEN=1 rewrites the references.
func TestAnimatedMorphCubeGolden(t *testing.T) {
	models := mapModels{"models/AnimatedMorphCube.glb": loadAnimatedMorphCubeDoc(t)}

	builtAngle, err := scenemodel.Build(morphCubeTestScene(map[string]float32{"thin": 0, "angle": 1}), scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build angle: %v", err)
	}
	imgAngle := renderMorphCubeSoftware(t, builtAngle)

	builtThin, err := scenemodel.Build(morphCubeTestScene(map[string]float32{"thin": 1, "angle": 0}), scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build thin: %v", err)
	}
	imgThin := renderMorphCubeSoftware(t, builtThin)

	diffPixels := 0
	for i := 0; i < len(imgAngle.Pix); i += 4 {
		if imgAngle.Pix[i] != imgThin.Pix[i] || imgAngle.Pix[i+1] != imgThin.Pix[i+1] || imgAngle.Pix[i+2] != imgThin.Pix[i+2] {
			diffPixels++
		}
	}
	if diffPixels < 200 {
		t.Fatalf("expected two morph poses to differ visibly, only %d pixels differed", diffPixels)
	}

	assertReference(t, gametest.GoldenPath("", "morph_cube_angle"), imgAngle)
	assertReference(t, gametest.GoldenPath("", "morph_cube_thin"), imgThin)
}

func TestAnimatedMorphCubeSetMorphWeightsFullAndNoGPUCompute(t *testing.T) {
	const (
		viewW = 160
		viewH = 120
	)
	models := mapModels{"models/AnimatedMorphCube.glb": loadAnimatedMorphCubeDoc(t)}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.6, Y: 2.0, Z: 3.2}, math3d.DegToRad(45), float32(viewW)/viewH, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.28}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.6, Y: -0.8, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.98, Z: 0.95},
			Intensity: 2.2,
		}},
	}

	renderProfile := func(t *testing.T, name string, extra ...nsgotest.Option) (*image.RGBA, *image.RGBA) {
		t.Helper()
		built, err := scenemodel.Build(morphCubeTestScene(map[string]float32{"thin": 0, "angle": 1}), scene3d.NewNode("root"), models)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var r *scenemodel.Renderer
		opts := append([]nsgotest.Option{nsgotest.Size(viewW, viewH), nsgotest.ManualFrames()}, extra...)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "morph-view",
				Style:       core.Style{Width: core.Pt(viewW), Height: core.Pt(viewH)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					var err error
					r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
						Label:       "morph-" + name,
						DepthFormat: gpu.FormatDepth24Plus,
					})
					if err != nil {
						t.Errorf("NewRenderer: %v", err)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if r == nil {
						return
					}
					fw, fh := frame.Size()
					r.SetViewport(float32(fw), float32(fh))
					if _, err := r.Prepare(cam, lights); err != nil {
						t.Errorf("Prepare: %v", err)
						return
					}
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "morph-pass",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1b2028)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					frame.Submit()
				},
			})
		}, opts...)

		app.Advance(16 * time.Millisecond)
		poseA, err := app.GPUReadPixels("id:morph-view")
		if err != nil {
			t.Fatalf("GPUReadPixels pose A: %v", err)
		}

		if err := built.Drawables[0].SetMorphWeights([]float32{1, 0}); err != nil {
			t.Fatalf("SetMorphWeights: %v", err)
		}
		app.Advance(16 * time.Millisecond)
		poseB, err := app.GPUReadPixels("id:morph-view")
		if err != nil {
			t.Fatalf("GPUReadPixels pose B: %v", err)
		}

		if bytes.Equal(poseA.Pix, poseB.Pix) {
			t.Fatalf("profile %s: SetMorphWeights did not change rendered frame", name)
		}
		return poseA, poseB
	}

	fullA, fullB := renderProfile(t, "full")
	noCompA, noCompB := renderProfile(t, "no-gpu-compute", nsgotest.NoGPUCompute())

	if !bytes.Equal(fullA.Pix, noCompA.Pix) {
		t.Fatal("pose A differed between full and NoGPUCompute profiles")
	}
	if !bytes.Equal(fullB.Pix, noCompB.Pix) {
		t.Fatal("pose B differed between full and NoGPUCompute profiles")
	}
}

func TestMorphWithVertexColorsNormalMapOutlineAndSkin(t *testing.T) {
	v3 := func(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z} }
	v2 := func(x, y float32) math3d.Vec2 { return math3d.Vec2{X: x, Y: y} }
	v4 := func(x, y, z, w float32) math3d.Vec4 { return math3d.Vec4{X: x, Y: y, Z: z, W: w} }

	// Normal-mapped, vertex-colored, morphed quad + skinned morphed quad.
	basePos := []math3d.Vec3{v3(-0.6, -0.6, 0), v3(0.6, -0.6, 0), v3(0.6, 0.6, 0), v3(-0.6, 0.6, 0)}
	baseNorm := []math3d.Vec3{v3(0, 0, 1), v3(0, 0, 1), v3(0, 0, 1), v3(0, 0, 1)}
	baseUV := []math3d.Vec2{v2(0, 0), v2(1, 0), v2(1, 1), v2(0, 1)}
	baseCol := []math3d.Vec4{v4(1, 0.2, 0.2, 1), v4(0.2, 1, 0.2, 1), v4(0.2, 0.2, 1, 1), v4(1, 1, 0.2, 1)}
	deltaPos := []math3d.Vec3{v3(-0.4, 0, 0), v3(0.4, 0, 0), v3(0.4, 0.4, 0), v3(-0.4, 0.4, 0)}

	normalImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(normalImg.Pix); i += 4 {
		normalImg.Pix[i], normalImg.Pix[i+1], normalImg.Pix[i+2], normalImg.Pix[i+3] = 128, 128, 255, 255
	}
	var normalPNG bytes.Buffer
	if err := png.Encode(&normalPNG, normalImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	doc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Buffers:     []gltf.Buffer{{ByteLength: normalPNG.Len(), Data: normalPNG.Bytes()}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: normalPNG.Len()}},
		Images:      []gltf.Image{{MimeType: "image/png", BufferView: 0}},
		Textures: []gltf.Texture{
			{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1},
		},
		Materials: []gltf.Material{{
			Name:            "NormalMat",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor: 0.6,
			DoubleSided:     true,
			NormalTexture:   &gltf.TextureRef{TextureIndex: 0, Scale: 1},
		}},
		Nodes: []gltf.Node{
			{Name: "ColoredNormalQuad", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "Joint0", Parent: -1, Translation: v3(0, 0, 0), Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "SkinnedQuad", Mesh: 1, Skin: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Skins: []gltf.Skin{{
			Joints:              []int{1},
			Skeleton:            -1,
			InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()},
		}},
		Meshes: []gltf.Mesh{
			{
				Name:   "ColoredNormalMesh",
				Extras: json.RawMessage(`{"targetNames":["stretch"]}`),
				Primitives: []gltf.Primitive{{
					Mode:       gltf.ModeTriangles,
					Material:   0,
					Positions:  basePos,
					Normals:    baseNorm,
					TexCoords0: baseUV,
					Colors0:    baseCol,
					Indices:    []uint32{0, 1, 2, 0, 2, 3},
					Targets:    []gltf.MorphTarget{{Positions: deltaPos}},
				}},
			},
			{
				Name:   "SkinnedMorphMesh",
				Extras: json.RawMessage(`{"targetNames":["stretch"]}`),
				Primitives: []gltf.Primitive{{
					Mode:       gltf.ModeTriangles,
					Material:   0,
					Positions:  basePos,
					Normals:    baseNorm,
					TexCoords0: baseUV,
					Joints0:    [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}},
					Weights0:   []math3d.Vec4{v4(1, 0, 0, 0), v4(1, 0, 0, 0), v4(1, 0, 0, 0), v4(1, 0, 0, 0)},
					Indices:    []uint32{0, 1, 2, 0, 2, 3},
					Targets:    []gltf.MorphTarget{{Positions: deltaPos}},
				}},
			},
		},
	}

	models := mapModels{"models/combo.glb": doc}
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:           "combo",
				Model:        "models/combo.glb",
				MorphWeights: map[string]float32{"stretch": 0},
			}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build combo: %v", err)
	}
	// Enable outline on the first drawable's part to exercise outline + colored + normal map + morph together.
	built.Drawables[0].Parts[0].Material.OutlineColor = math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1}
	built.Drawables[0].Parts[0].Material.OutlineWidth = 0.05

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:       "morph-combo",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1.5,
		}},
	}
	renderOnce := func() []byte {
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "morph-combo-pass",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return slices.Clone(sr.Image().Pix)
	}

	before := renderOnce()
	for _, d := range built.Drawables {
		if err := d.SetMorphWeights([]float32{1}); err != nil {
			t.Fatalf("SetMorphWeights(%s): %v", d.Node.Name, err)
		}
	}
	after := renderOnce()
	if bytes.Equal(before, after) {
		t.Fatal("SetMorphWeights did not change rendered frame for colored+normalMap+outline+skinned morph drawables")
	}
}
