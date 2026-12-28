package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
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

func TestMaterialFromFileTransmissionAndIOR(t *testing.T) {
	rough := float32(0.05)
	m := scenemodel.MaterialFromFile(&resource.Material{
		BaseColor:    "#e8f4ff",
		Roughness:    &rough,
		Transmission: 0.9,
		IOR:          1.33,
	})
	if m.Transmission != 0.9 {
		t.Fatalf("Transmission = %v, want 0.9", m.Transmission)
	}
	if m.IOR != 1.33 || m.EffectiveIOR() != 1.33 {
		t.Fatalf("IOR = %v, EffectiveIOR = %v, want 1.33", m.IOR, m.EffectiveIOR())
	}
	if m.AlphaMode != render3d.AlphaOpaque {
		t.Fatalf("AlphaMode = %v, want AlphaOpaque", m.AlphaMode)
	}

	def := scenemodel.MaterialFromFile(&resource.Material{Transmission: 0.5})
	if def.IOR != 0 || def.EffectiveIOR() != render3d.DefaultMaterialIOR {
		t.Fatalf("default IOR = %v, EffectiveIOR = %v, want 0 / %v", def.IOR, def.EffectiveIOR(), render3d.DefaultMaterialIOR)
	}
}

// buildTransmissionQuadGLTF creates a self-contained glTF 2.0 JSON with a single
// 2x2 quad in the XY plane (z=0, facing +Z, UV [0,1]x[0,1]) and the given material
// extensions JSON map plus an optional linear PNG image referenced as texture 0.
func buildTransmissionQuadGLTF(t *testing.T, matExtensions map[string]any, texImg image.Image) []byte {
	t.Helper()
	// 4 vertices: positions (4*12=48), normals (4*12=48), uvs (4*8=32), indices (6*2=12) => 140 bytes.
	var bin bytes.Buffer
	writeF32 := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, v)
		}
	}
	// Positions (CCW facing +Z)
	writeF32(
		-1, -1, 0,
		1, -1, 0,
		1, 1, 0,
		-1, 1, 0,
	)
	// Normals (+Z)
	writeF32(
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	)
	// UVs (u=0 on left, u=1 on right)
	writeF32(
		0, 1,
		1, 1,
		1, 0,
		0, 0,
	)
	for _, idx := range []uint16{0, 1, 2, 0, 2, 3} {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	binURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())

	mat := map[string]any{
		"name": "Glass",
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{1, 1, 1, 1},
			"metallicFactor":  0,
			"roughnessFactor": 0.05,
		},
	}
	if len(matExtensions) > 0 {
		mat["extensions"] = matExtensions
	}

	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []any{
			map[string]any{"nodes": []int{0}},
		},
		"nodes": []any{
			map[string]any{"name": "Pane", "mesh": 0},
		},
		"meshes": []any{
			map[string]any{
				"name": "Quad",
				"primitives": []any{
					map[string]any{
						"attributes": map[string]any{
							"POSITION":   0,
							"NORMAL":     1,
							"TEXCOORD_0": 2,
						},
						"indices":  3,
						"material": 0,
					},
				},
			},
		},
		"materials": []any{mat},
		"buffers": []any{
			map[string]any{"uri": binURI, "byteLength": bin.Len()},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 48},
			map[string]any{"buffer": 0, "byteOffset": 48, "byteLength": 48},
			map[string]any{"buffer": 0, "byteOffset": 96, "byteLength": 32},
			map[string]any{"buffer": 0, "byteOffset": 128, "byteLength": 12},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-1, -1, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
	}

	if texImg != nil {
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, texImg); err != nil {
			t.Fatalf("encode png: %v", err)
		}
		imgURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())
		doc["images"] = []any{map[string]any{"uri": imgURI, "mimeType": "image/png"}}
		doc["samplers"] = []any{map[string]any{"magFilter": 9728, "minFilter": 9728, "wrapS": 33071, "wrapT": 33071}}
		doc["textures"] = []any{map[string]any{"source": 0, "sampler": 0}}
	}

	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal glTF: %v", err)
	}
	return data
}

func TestBuildLoadsGLTFTransmissionAndIOR(t *testing.T) {
	texImg := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	texImg.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
	texImg.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	gltfBytes := buildTransmissionQuadGLTF(t, map[string]any{
		"KHR_materials_transmission": map[string]any{
			"transmissionFactor":  0.85,
			"transmissionTexture": map[string]any{"index": 0},
		},
		"KHR_materials_ior": map[string]any{
			"ior": 1.33,
		},
	}, texImg)

	fsys := fstest.MapFS{
		"models/glass.gltf": &fstest.MapFile{Data: gltfBytes},
	}
	assets := scenemodel.NewAssets(fsys)
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "pane", Model: "models/glass.gltf"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("unexpected drawables: %+v", built.Drawables)
	}
	mat := built.Drawables[0].Parts[0].Material
	if mat.Transmission != 0.85 {
		t.Errorf("Transmission = %v, want 0.85", mat.Transmission)
	}
	if mat.IOR != 1.33 {
		t.Errorf("IOR = %v, want 1.33", mat.IOR)
	}
	if mat.TransmissionTexture == nil || mat.TransmissionTexture.Image == nil {
		t.Fatalf("TransmissionTexture = %+v, want decoded texture", mat.TransmissionTexture)
	}
	if mat.AlphaMode != render3d.AlphaOpaque {
		t.Errorf("AlphaMode = %v, want AlphaOpaque", mat.AlphaMode)
	}

	// Default IOR when KHR_materials_ior is omitted.
	defaultBytes := buildTransmissionQuadGLTF(t, map[string]any{
		"KHR_materials_transmission": map[string]any{"transmissionFactor": 0.5},
	}, nil)
	builtDef, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/glass.gltf": &fstest.MapFile{Data: defaultBytes},
	}))
	if err != nil {
		t.Fatalf("Build default IOR: %v", err)
	}
	if got := builtDef.Drawables[0].Parts[0].Material.IOR; got != render3d.DefaultMaterialIOR {
		t.Errorf("default glTF IOR = %v, want %v", got, render3d.DefaultMaterialIOR)
	}

	// KHR_materials_ior's ior of 0 is accepted and, as in render3d, drawn at the default IOR.
	zeroBytes := buildTransmissionQuadGLTF(t, map[string]any{
		"KHR_materials_transmission": map[string]any{"transmissionFactor": 0.5},
		"KHR_materials_ior":          map[string]any{"ior": 0},
	}, nil)
	builtZero, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/glass.gltf": &fstest.MapFile{Data: zeroBytes},
	}))
	if err != nil {
		t.Fatalf("Build zero IOR: %v", err)
	}
	if got := builtZero.Drawables[0].Parts[0].Material; got.IOR != 0 || got.EffectiveIOR() != render3d.DefaultMaterialIOR {
		t.Errorf("zero glTF IOR = %v (effective %v), want 0 drawn as %v", got.IOR, got.EffectiveIOR(), render3d.DefaultMaterialIOR)
	}

	// Invalid KHR_materials_ior must fail Build.
	for _, tc := range []struct {
		name string
		ext  any
	}{
		{"below_one", map[string]any{"ior": 0.5}},
		{"negative", map[string]any{"ior": -1.2}},
		{"non_object", "invalid"},
	} {
		t.Run("invalid_ior_"+tc.name, func(t *testing.T) {
			badBytes := buildTransmissionQuadGLTF(t, map[string]any{
				"KHR_materials_transmission": map[string]any{"transmissionFactor": 1.0},
				"KHR_materials_ior":          tc.ext,
			}, nil)
			if _, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
				"models/glass.gltf": &fstest.MapFile{Data: badBytes},
			})); err == nil {
				t.Fatalf("Build accepted invalid KHR_materials_ior (%s), want error", tc.name)
			}
		})
	}

	// Out-of-range transmission texture index fails Build.
	doc, err := gltf.Load(defaultBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	doc.Materials[0].Transmission.Texture = &gltf.TextureRef{TextureIndex: 99}
	if _, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{
		models: map[string]*gltf.Document{"models/glass.gltf": doc},
	}); err == nil {
		t.Fatal("Build accepted out-of-range transmissionTexture index")
	}
}

func glassReproFS(ior float32) fstest.MapFS {
	glassYAML := fmt.Sprintf(`type: material
version: 1
name: Glass
baseColor: '#e8f4ff'
roughness: 0.05
transmission: 1
ior: %g
`, ior)
	redYAML := `type: material
version: 1
name: Red
baseColor: '#d03020'
`
	whiteYAML := `type: material
version: 1
name: White
baseColor: '#f0f0f0'
`
	return fstest.MapFS{
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(glassYAML)},
		"materials/red.material.yaml":   &fstest.MapFile{Data: []byte(redYAML)},
		"materials/white.material.yaml": &fstest.MapFile{Data: []byte(whiteYAML)},
	}
}

func glassReproSceneDoc(t *testing.T) *sceneformat.SceneDoc {
	t.Helper()
	sceneYAML := `version: 4
name: Glass
layers:
  - name: main
    objects:
      - id: sun
        light:
          kind: directional
          intensity: 3
      - id: cam
        posZ: 4
        "y": 0.5
        camera:
          fov: 40
          current: true
      - id: red
        x: -0.5
        "y": 0.5
        posZ: -1
        scaleX: 1
        scaleY: 2
        scaleZ: 0.1
        mesh: box
        material: materials/red.material.yaml
      - id: white
        x: 0.5
        "y": 0.5
        posZ: -1
        scaleX: 1
        scaleY: 2
        scaleZ: 0.1
        mesh: box
        material: materials/white.material.yaml
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/glass.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	return doc
}

// TestGlassSphereGoldenAndIOR renders #3221's glass sphere in front of a red/white split
// background with scenemodel.RenderImage on the software GPU, compares it with
// testdata/golden/glass_sphere.png (UPDATE_GOLDEN=1 rewrites the reference), and verifies
// that ior: 1.0 and ior: 1.5 produce measurably different pixels.
func TestGlassSphereGoldenAndIOR(t *testing.T) {
	const w, h = 240, 180
	doc := glassReproSceneDoc(t)

	img15, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(glassReproFS(1.5)), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage (ior 1.5): %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "glass_sphere"), img15)

	// Left half of the sphere shows the red backdrop visible through the glass.
	leftSphere := img15.RGBAAt(w/2-14, h/2)
	if int(leftSphere.R) <= int(leftSphere.G)+40 || int(leftSphere.R) <= int(leftSphere.B)+40 {
		t.Errorf("left side of glass sphere = %v, want red background visible through sphere", leftSphere)
	}
	// Right half of the sphere shows the white backdrop tinted by the cool baseColor (#e8f4ff).
	rightSphere := img15.RGBAAt(w/2+14, h/2)
	if rightSphere.G < 120 || rightSphere.B < 130 || rightSphere.B < rightSphere.R {
		t.Errorf("right side of glass sphere = %v, want bright cool-tinted white background visible through sphere", rightSphere)
	}

	// Compare ior: 1.0 vs ior: 1.5: Fresnel reflection & transmitted energy must differ clearly.
	img10, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(glassReproFS(1.0)), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage (ior 1.0): %v", err)
	}
	if bytes.Equal(img15.Pix, img10.Pix) {
		t.Fatal("ior: 1.0 and ior: 1.5 rendered identical images")
	}
	maxDiff := 0
	for y := h/2 - 35; y <= h/2+35; y++ {
		for x := w/2 - 35; x <= w/2+35; x++ {
			a, b := img15.RGBAAt(x, y), img10.RGBAAt(x, y)
			for _, d := range []int{absInt(int(a.R) - int(b.R)), absInt(int(a.G) - int(b.G)), absInt(int(a.B) - int(b.B))} {
				if d > maxDiff {
					maxDiff = d
				}
			}
		}
	}
	if maxDiff < 8 {
		t.Fatalf("max pixel difference on sphere between ior 1.0 and ior 1.5 = %d, want >= 8", maxDiff)
	}
}

func TestRendererTransmissionDrawOrderAndHasTransmission(t *testing.T) {
	const w, h = 64, 64
	fsys := fstest.MapFS{
		"materials/bg.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#e02020'
`)},
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#ffffff'
roughness: 0.1
transmission: 0.9
ior: 1.5
`)},
		"materials/blend.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#2040f0'
opacity: 0.5
`)},
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Order",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.8),
			IBLIntensity:     sceneformat.Float32(0),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
				{ID: "backdrop", PosZ: -1, ScaleX: sceneformat.Float32(4), ScaleY: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/bg.material.yaml"},
				{ID: "glass", PosZ: 0, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/glass.material.yaml"},
				{ID: "overlay", PosZ: 0.8, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/blend.material.yaml"},
			},
		}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(w, h)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if !r.HasTransmission() {
		t.Fatal("HasTransmission() = false, want true")
	}
	// Only the opaque backdrop belongs in Plan().Opaque; glass is routed out of opaque.
	if got := len(r.Plan().Opaque); got != 1 {
		t.Fatalf("len(Plan().Opaque) = %d, want 1 (only backdrop)", got)
	}

	// Render with explicit two-pass split: opaque -> copy -> transmissive -> transparent.
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()
	bgTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Dimension: gpu.Dim2D, Width: w, Height: h, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture bg: %v", err)
	}
	defer bgTex.Close()

	enc1 := dev.BeginEncoder()
	p1 := enc1.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	r.DrawOpaque(p1)
	p1.End()
	dev.Submit(enc1.Finish())

	enc2 := dev.BeginEncoder()
	enc2.CopyTextureToTexture(gpu.TextureCopy{Texture: rt.Color}, gpu.TextureCopy{Texture: bgTex}, w, h, 1)
	p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadLoad, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreDiscard},
	})
	if err := r.DrawTransmissive(p2, bgTex); err != nil {
		t.Fatalf("DrawTransmissive: %v", err)
	}
	r.DrawTransparent(p2)
	p2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	var px []byte
	dev.ReadTexture(rt.Color, gpu.TextureRegion{Width: w, Height: h}, func(rgba []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		px = append([]byte(nil), rgba...)
	})
	sr.WaitIdle()
	off := ((h/2)*w + (w / 2)) * 4
	center := color.RGBA{R: px[off], G: px[off+1], B: px[off+2], A: px[off+3]}
	// Center sees the red backdrop through glass AND the blue alpha-blended overlay in front.
	if center.R < 90 || center.B < 90 {
		t.Fatalf("center pixel = %v, want both red (through glass) and blue (from foreground blend)", center)
	}

	// Hiding the glass node clears HasTransmission on the next PrepareScene.
	built.Objects["glass"].SetVisible(false)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene hidden: %v", err)
	}
	if r.HasTransmission() {
		t.Fatal("HasTransmission() = true after hiding transmissive object, want false")
	}
}

// TestTransmissionParityWithShadePointWithBackground compares the center transmissive pixel
// rendered by scenemodel.RenderImage (no shadows, fog, or IBL) against render3d.ShadePointWithBackground
// within a tolerance of 3/255 per channel (accounting for 8-bit SDR background quantization).
func TestTransmissionParityWithShadePointWithBackground(t *testing.T) {
	const (
		w, h      = 64, 64
		tolerance = 3
	)
	for _, tc := range []struct {
		name         string
		transmission float32
		ior          float32
		roughness    float32
		baseHex      string
	}{
		{"glass_ior15", 0.8, 1.5, 0.2, "#c0e0ff"},
		{"glass_ior10", 1.0, 1.0, 0.2, "#c0e0ff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"materials/bg.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#c86432'
roughness: 1
`)},
				"materials/pane.material.yaml": &fstest.MapFile{Data: []byte(fmt.Sprintf(`type: material
version: 1
baseColor: '%s'
roughness: %g
transmission: %g
ior: %g
`, tc.baseHex, tc.roughness, tc.transmission, tc.ior))},
			}
			makeDoc := func(includePane bool) *sceneformat.SceneDoc {
				objs := []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -0.4, RotY: 0.3, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2.0), Shadows: false}},
					{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
					{ID: "bg", PosZ: -2, ScaleX: sceneformat.Float32(6), ScaleY: sceneformat.Float32(6), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/bg.material.yaml"},
				}
				if includePane {
					// Front face of the unit box scaled Z=0.2 sits at z=+0.1 facing +Z.
					objs = append(objs, sceneformat.ObjectDoc{
						ID: "pane", PosZ: 0, ScaleX: sceneformat.Float32(3), ScaleY: sceneformat.Float32(3), ScaleZ: sceneformat.Float32(0.2), Mesh: sceneformat.MeshBox, Material: "materials/pane.material.yaml",
					})
				}
				return &sceneformat.SceneDoc{
					Version: sceneformat.CurrentVersion,
					Name:    "Parity",
					Environment: &sceneformat.EnvironmentDoc{
						Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
						AmbientColor:     "#ffffff",
						AmbientIntensity: sceneformat.Float32(0.15),
						IBLIntensity:     sceneformat.Float32(0),
					},
					Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objs}},
				}
			}

			// 1. Capture opaque background pixel and convert to linear light (matching SDR snapshot decode).
			bgImg, err := scenemodel.RenderImage(makeDoc(false), scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: w, Height: h})
			if err != nil {
				t.Fatalf("RenderImage bg: %v", err)
			}
			bgPx := bgImg.RGBAAt(w/2, h/2)
			bgLinear := math3d.Vec3{
				X: render3d.SRGBToLinearChannel(float32(bgPx.R) / 255),
				Y: render3d.SRGBToLinearChannel(float32(bgPx.G) / 255),
				Z: render3d.SRGBToLinearChannel(float32(bgPx.B) / 255),
			}

			// 2. Render with the transmissive pane in front of the background.
			doc := makeDoc(true)
			assets := scenemodel.NewAssets(fsys)
			gotImg, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
			if err != nil {
				t.Fatalf("RenderImage pane: %v", err)
			}
			gotPx := gotImg.RGBAAt(w/2, h/2)

			// 3. Evaluate render3d.ShadePointWithBackground using the exact built LightRig and material.
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			rig, _ := built.SceneLights()
			paneColor, err := core.ParseColor(tc.baseHex)
			if err != nil {
				t.Fatal(err)
			}
			cr, cg, cb, _ := paneColor.Components()
			pbrMat := render3d.PBRMaterial{
				BaseColor: math3d.Vec3{
					X: render3d.SRGBToLinearChannel(float32(cr)),
					Y: render3d.SRGBToLinearChannel(float32(cg)),
					Z: render3d.SRGBToLinearChannel(float32(cb)),
				},
				Metallic:     0,
				Roughness:    tc.roughness,
				Transmission: tc.transmission,
				IOR:          tc.ior,
			}
			worldPos := math3d.Vec3{Z: 0.1}
			normal := math3d.Vec3{Z: 1}
			viewDir := math3d.Vec3{Z: 1}
			wantLin := render3d.ShadePointWithBackground(worldPos, normal, viewDir, pbrMat, rig, bgLinear)
			wantSRGB := render3d.LinearToSRGB(wantLin)
			wantPx := color.RGBA{
				R: uint8(math.Round(float64(wantSRGB.X) * 255)),
				G: uint8(math.Round(float64(wantSRGB.Y) * 255)),
				B: uint8(math.Round(float64(wantSRGB.Z) * 255)),
				A: 255,
			}
			if absInt(int(gotPx.R)-int(wantPx.R)) > tolerance ||
				absInt(int(gotPx.G)-int(wantPx.G)) > tolerance ||
				absInt(int(gotPx.B)-int(wantPx.B)) > tolerance {
				t.Errorf("center pixel GPU=%v vs CPU ShadePointWithBackground=%v (tolerance=%d/255, bg=%v)", gotPx, wantPx, tolerance, bgPx)
			}
		})
	}
}

func TestTransmissionGLTFTextureModulation(t *testing.T) {
	const w, h = 64, 64
	// 2x1 transmission map: left texel R=0 (opaque), right texel R=255 (fully transmissive).
	texImg := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	texImg.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
	texImg.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	gltfBytes := buildTransmissionQuadGLTF(t, map[string]any{
		"KHR_materials_transmission": map[string]any{
			"transmissionFactor":  1.0,
			"transmissionTexture": map[string]any{"index": 0},
		},
		"KHR_materials_ior": map[string]any{"ior": 1.5},
	}, texImg)

	fsys := fstest.MapFS{
		"models/mask.gltf": &fstest.MapFile{Data: gltfBytes},
		"materials/red.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#e02020'
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "TransTex",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.8),
			IBLIntensity:     sceneformat.Float32(0),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
				{ID: "wall", PosZ: -1, ScaleX: sceneformat.Float32(6), ScaleY: sceneformat.Float32(6), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/red.material.yaml"},
				{ID: "pane", PosZ: 0, Model: "models/mask.gltf"},
			},
		}},
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	left := img.RGBAAt(w/2-10, h/2)  // u < 0.5 -> transmissionTexture.r == 0 -> opaque white
	right := img.RGBAAt(w/2+10, h/2) // u > 0.5 -> transmissionTexture.r == 1 -> shows red wall
	if absInt(int(left.R)-int(left.G)) > 15 || absInt(int(left.R)-int(left.B)) > 15 {
		t.Errorf("opaque half (tr=0) = %v, want neutral opaque white", left)
	}
	if int(right.R) <= int(right.G)+60 || int(right.R) <= int(right.B)+60 {
		t.Errorf("transmissive half (tr=1) = %v, want red background visible through quad", right)
	}
}

func TestTransmissionHDRMSAAAndDynamicAddRemove(t *testing.T) {
	const w, h = 96, 72
	doc := glassReproSceneDoc(t)

	hdr, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(glassReproFS(1.5)), scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage HDR: %v", err)
	}
	if c := hdr.RGBAAt(w/2-6, h/2); int(c.R) <= int(c.G)+30 {
		t.Errorf("HDR glass left pixel = %v, want red background visible through sphere", c)
	}

	msaa, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(glassReproFS(1.5)), scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: 4})
	if err != nil {
		t.Fatalf("RenderImage MSAA 4: %v", err)
	}
	if c := msaa.RGBAAt(w/2-6, h/2); int(c.R) <= int(c.G)+30 {
		t.Errorf("MSAA 4 glass left pixel = %v, want red background visible through sphere", c)
	}

	// Dynamic Add / Remove of a transmissive object updates HasTransmission and releases cleanly.
	baseDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Base",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
				{ID: "wall", PosZ: -1, Mesh: sceneformat.MeshBox},
			},
		}},
	}
	assets := scenemodel.NewAssets(glassReproFS(1.5))
	root := scene3d.NewScene().Root()
	baseBuilt, err := scenemodel.Build(baseDoc, root, assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	cam, _ := baseBuilt.ActiveCamera(float32(w) / h)

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), baseBuilt, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene base: %v", err)
	}
	if r.HasTransmission() {
		t.Fatal("HasTransmission() = true for opaque base scene, want false")
	}

	glassBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
		ID:       "dyn_glass",
		Mesh:     sceneformat.MeshSphere,
		Material: "materials/glass.material.yaml",
	}, root, assets)
	if err != nil {
		t.Fatalf("BuildObject glass: %v", err)
	}
	hGlass, err := r.Add(glassBuilt)
	if err != nil {
		t.Fatalf("Add glass: %v", err)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after Add: %v", err)
	}
	if !r.HasTransmission() {
		t.Fatal("HasTransmission() = false after Add glass, want true")
	}
	r.Remove(hGlass)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after Remove: %v", err)
	}
	if r.HasTransmission() {
		t.Fatal("HasTransmission() = true after Remove glass, want false")
	}
}

func TestTransmissionFallbackShaderAndMirrored(t *testing.T) {
	const w, h = 96, 72
	doc := glassReproSceneDoc(t)
	// Mirror the glass sphere on X to exercise the clockwise-front-face transmissive pipeline variant.
	for i := range doc.Layers[0].Objects {
		if doc.Layers[0].Objects[i].ID == "ball" {
			doc.Layers[0].Objects[i].ScaleX = sceneformat.Float32(-1)
		}
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(glassReproFS(1.5)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	// Device without Compute/storage buffers exercises fallbackTransmissiveShaderWGSL.
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: &gpu.Features{}})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer fallback: %v", err)
	}
	defer r.Close()
	if !r.ClusteredLights().IsFallback() {
		t.Fatal("expected fallback clustered lights on Compute=false device")
	}
	r.SetViewport(w, h)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene fallback: %v", err)
	}
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()

	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer fallback: %v", err)
	}

	var px []byte
	dev.ReadTexture(rt.Color, gpu.TextureRegion{Width: w, Height: h}, func(rgba []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		px = append([]byte(nil), rgba...)
	})
	sr.WaitIdle()
	off := ((h/2)*w + (w/2 - 6)) * 4
	left := color.RGBA{R: px[off], G: px[off+1], B: px[off+2], A: px[off+3]}
	if int(left.R) <= int(left.G)+30 || int(left.R) <= int(left.B)+30 {
		t.Errorf("fallback mirrored glass left pixel = %v, want red background visible through sphere", left)
	}
}

// buildGlassOverBackdrop builds a white glass pane in front of a red backdrop, lit by white ambient light, with glass.material.yaml given by glassYAML.
func buildGlassOverBackdrop(t *testing.T, glassYAML string) (*scenemodel.Built, *scene3d.Camera) {
	t.Helper()
	fsys := fstest.MapFS{
		"materials/bg.material.yaml":    &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#e02020'\n")},
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(glassYAML)},
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "GlassOverBackdrop",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.8),
			IBLIntensity:     sceneformat.Float32(0),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
				{ID: "backdrop", PosZ: -1, ScaleX: sceneformat.Float32(4), ScaleY: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/bg.material.yaml"},
				{ID: "glass", PosZ: 0, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/glass.material.yaml"},
			},
		}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	return built, cam
}

const clearGlassYAML = "type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.1\ntransmission: 1\n"

// TestTransmissionSwapchainBackground draws glass straight into the swapchain, which cannot be copied, as the editor viewport and the mcp3d screenshot do: RecordScene and Draw after RecordTransmissionBackground show the red backdrop through the glass, and Draw alone falls back to black.
func TestTransmissionSwapchainBackground(t *testing.T) {
	const w, h = 48, 48
	built, cam := buildGlassOverBackdrop(t, clearGlassYAML)
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(w, h)
	swapchainDesc := gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	}
	center := func(name string, record func(enc *gpu.Encoder)) color.RGBA {
		t.Helper()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("%s: PrepareScene: %v", name, err)
		}
		if !r.HasTransmission() {
			t.Fatalf("%s: HasTransmission() = false, want true", name)
		}
		enc := dev.BeginEncoder()
		record(enc)
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("%s: software renderer: %v", name, err)
		}
		return sr.Image().RGBAAt(w/2, h/2)
	}
	throughGlass := func(name string, c color.RGBA) {
		t.Helper()
		if c.R < 90 || int(c.R) < 2*int(c.G)+10 || int(c.R) < 2*int(c.B)+10 {
			t.Fatalf("%s: center pixel = %v, want the red backdrop seen through the glass", name, c)
		}
	}

	throughGlass("RecordScene", center("RecordScene", func(enc *gpu.Encoder) { r.RecordScene(enc, swapchainDesc) }))
	throughGlass("RecordTransmissionBackground+Draw", center("RecordTransmissionBackground+Draw", func(enc *gpu.Encoder) {
		r.RecordShadows(enc)
		if err := r.RecordTransmissionBackground(enc, core.RGB(0x000000), nil); err != nil {
			t.Fatalf("RecordTransmissionBackground: %v", err)
		}
		pass := enc.BeginRenderPass(swapchainDesc)
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
	}))
	// Prepare forgets the background, so Draw alone shows the glass over black.
	if c := center("Draw", func(enc *gpu.Encoder) {
		pass := enc.BeginRenderPass(swapchainDesc)
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
	}); c.R >= 90 {
		t.Fatalf("Draw without RecordTransmissionBackground: center pixel = %v, want the black fallback", c)
	}
}

// TestUnlitMaterialIgnoresTransmission keeps an unlit surface out of the transmissive path: it draws as an ordinary opaque part.
func TestUnlitMaterialIgnoresTransmission(t *testing.T) {
	built, cam := buildGlassOverBackdrop(t, clearGlassYAML+"unlit: true\n")
	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(32, 32)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if r.HasTransmission() {
		t.Fatal("HasTransmission() = true for an unlit transmissive material, want false")
	}
	if got := len(r.Plan().Opaque); got != 2 {
		t.Fatalf("len(Plan().Opaque) = %d, want 2 (backdrop and unlit glass)", got)
	}
}

// TestTransmissionDisplayOutputAddsBackgroundOnce draws a clear pane (IOR 1, so no reflection at normal incidence) straight into a display target with non-default exposure, ACES tone mapping and distance fog: the backdrop seen through it matches the backdrop seen with no pane, because the background already holds fogged, exposed and tone-mapped display values that the pane must not process again.
func TestTransmissionDisplayOutputAddsBackgroundOnce(t *testing.T) {
	const w, h = 48, 48
	fsys := fstest.MapFS{
		"materials/bg.material.yaml":    &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#e02020'\n")},
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.05\ntransmission: 1\nior: 1\n")},
	}
	center := func(withGlass bool) color.RGBA {
		t.Helper()
		objs := []sceneformat.ObjectDoc{
			{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(45), Current: true}},
			{ID: "backdrop", PosZ: -1, ScaleX: sceneformat.Float32(4), ScaleY: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/bg.material.yaml"},
		}
		if withGlass {
			objs = append(objs, sceneformat.ObjectDoc{ID: "glass", PosZ: 0, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/glass.material.yaml"})
		}
		scene := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "GlassDisplay",
			Environment: &sceneformat.EnvironmentDoc{
				Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
				AmbientColor:     "#ffffff",
				AmbientIntensity: sceneformat.Float32(0.8),
				IBLIntensity:     sceneformat.Float32(0),
				Tonemapping:      sceneformat.TonemapACES,
				Exposure:         sceneformat.Float32(0.6),
				Fog:              &sceneformat.FogDoc{Mode: sceneformat.FogLinear, Color: "#2040c0", Start: 0, End: 12},
			},
			Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objs}},
		}
		built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(1)
		if !ok {
			t.Fatal("ActiveCamera returned none")
		}
		sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		r.SetViewport(w, h)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if r.HasTransmission() != withGlass {
			t.Fatalf("HasTransmission() = %v, want %v", r.HasTransmission(), withGlass)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image().RGBAAt(w/2, h/2)
	}
	direct, through := center(false), center(true)
	if direct.R < 40 {
		t.Fatalf("backdrop without the pane = %v, want a visible red", direct)
	}
	const tolerance = 3
	if absInt(int(direct.R)-int(through.R)) > tolerance || absInt(int(direct.G)-int(through.G)) > tolerance || absInt(int(direct.B)-int(through.B)) > tolerance {
		t.Fatalf("backdrop through a clear pane = %v, want the backdrop seen directly %v (tolerance %d)", through, direct, tolerance)
	}
}

// TestTransmissiveShadowCasting keeps a transmissive part's shadow decided by its own material, as before it was transmissive: an opaque transmissive pane casts a shadow, also with castShadow: only (which draws it in no main pass), while a blended one casts none.
func TestTransmissiveShadowCasting(t *testing.T) {
	const sceneYAML = `version: 4
environment:
  ambientColor: '#222222'
  ambientIntensity: 1
layers:
  - name: level
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3.0
          shadows: true
      - id: ground
        scaleX: 16
        scaleZ: 8
        mesh: plane
        material: materials/ground.material.yaml
      - id: glass
        x: -3
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/glass.material.yaml
      - id: glass_only
        x: 0
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        castShadow: only
        mesh: plane
        material: materials/glass.material.yaml
      - id: glass_blend
        x: 3
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/glass_blend.material.yaml
`
	fsys := fstest.MapFS{
		"materials/ground.material.yaml":      {Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\nroughness: 0.9\n")},
		"materials/glass.material.yaml":       {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\ndoubleSided: true\ntransmission: 1\n")},
		"materials/glass_blend.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\ndoubleSided: true\ntransmission: 1\nalpha: {mode: blend}\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3.5, Z: 10}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{Y: 0.2}, math3d.Vec3Up())

	img := renderSceneCamera(t, built, cam, renderWidth, renderHeight)
	lum := func(x, z float32) int {
		px, py := projectPoint(cam, math3d.Vec3{X: x, Y: 0, Z: z})
		if !image.Pt(px, py).In(img.Bounds()) {
			t.Fatalf("projected (%v,0,%v) -> (%d,%d) outside %v", x, z, px, py, img.Bounds())
		}
		c := img.RGBAAt(px, py)
		return int(c.R) + int(c.G) + int(c.B)
	}
	litGround := lum(-1.5, 0)
	underGlass, underOnly, underBlend := lum(-3, 0), lum(0, 0), lum(3, 0)
	if litGround < 200 {
		t.Fatalf("unshadowed ground too dark: lit=%d", litGround)
	}
	if litGround-underGlass < 40 {
		t.Errorf("transmissive pane did not darken ground: lit=%d under=%d", litGround, underGlass)
	}
	if litGround-underOnly < 40 {
		t.Errorf("transmissive castShadow: only pane did not darken ground: lit=%d under=%d", litGround, underOnly)
	}
	if litGround-underBlend > 20 {
		t.Errorf("blended transmissive pane should not cast a shadow: lit=%d under=%d", litGround, underBlend)
	}
}

// TestTransmissiveVertexColoredModel draws a glTF quad with COLOR_0 vertex colors as glass: the transmissive shader reads the plain vertex layout, so the part draws without its vertex colors (instead of indexing a colored pipeline it has none of) and shows the red backdrop through it.
func TestTransmissiveVertexColoredModel(t *testing.T) {
	cyan := math3d.Vec4{X: 0.2, Y: 1, Z: 1, W: 1}
	quad := vcQuadSpec(0.85, 0.85, []math3d.Vec4{cyan, cyan, cyan, cyan})
	fsys := fstest.MapFS{
		"models/quad.gltf":              {Data: buildVCGLTF(t, quad)},
		"materials/bg.material.yaml":    {Data: []byte("type: material\nversion: 1\nbaseColor: '#e02020'\n")},
		"materials/glass.material.yaml": {Data: []byte(clearGlassYAML + "doubleSided: true\n")},
	}
	doc, err := sceneformat.Parse([]byte(fmt.Sprintf(`version: %d
name: ColoredGlass
environment:
  sky: {kind: color, color: '#000000'}
  ambientColor: '#ffffff'
  ambientIntensity: 0.8
  iblIntensity: 0
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: backdrop
        posZ: -1
        scaleX: 4
        scaleY: 4
        scaleZ: 0.1
        mesh: box
        material: materials/bg.material.yaml
      - id: quad
        model: models/quad.gltf
        material: materials/glass.material.yaml
`, sceneformat.CurrentVersion)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: 64, Height: 64})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if c := img.RGBAAt(32, 32); c.R < 90 || int(c.R) < 2*int(c.G)+10 || int(c.R) < 2*int(c.B)+10 {
		t.Fatalf("center pixel = %v, want the red backdrop seen through the vertex-colored glass", c)
	}
}

// TestTransmissiveLocalLightsAndSpotShadow lights a half-transmissive floor with a shadowed spot light and, in a second scene, a rectangular area light: the floor reads the spot shadow atlas the lit shader samples, so an opaque caster darkens it, and the area light lights it.
func TestTransmissiveLocalLightsAndSpotShadow(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/floor.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.9\ntransmission: 0.5\ndoubleSided: true\n")},
		"materials/caster.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\ndoubleSided: true\n")},
	}
	render := func(lightYAML string, withCaster bool) (*image.RGBA, *scene3d.Camera) {
		t.Helper()
		caster := ""
		if withCaster {
			caster = `      - id: caster
        x: -2
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/caster.material.yaml
`
		}
		doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientColor: '#000000'
  ambientIntensity: 0
  iblIntensity: 0
layers:
  - name: level
    objects:
` + lightYAML + `      - id: floor
        scaleX: 16
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
` + caster))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3.5, Z: 10}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
		cam.LookAt(math3d.Vec3{Y: 0.2}, math3d.Vec3Up())
		return renderSceneCamera(t, built, cam, renderWidth, renderHeight), cam
	}
	lum := func(img *image.RGBA, cam *scene3d.Camera, x, z float32) int {
		px, py := projectPoint(cam, math3d.Vec3{X: x, Y: 0, Z: z})
		if !image.Pt(px, py).In(img.Bounds()) {
			t.Fatalf("projected (%v,0,%v) -> (%d,%d) outside %v", x, z, px, py, img.Bounds())
		}
		c := img.RGBAAt(px, py)
		return int(c.R) + int(c.G) + int(c.B)
	}

	spot, cam := render(`      - id: spot
        "y": 6
        rotX: -1.5707963
        light:
          kind: spot
          intensity: 30
          range: 20
          outerCone: 50
          shadows: true
`, true)
	lit, shadowed := lum(spot, cam, 2.4, 0), lum(spot, cam, -2.4, 0)
	if lit < 120 {
		t.Fatalf("floor lit by the spot light too dark: %d", lit)
	}
	if lit-shadowed < 40 {
		t.Errorf("spot shadow did not darken the transmissive floor: lit=%d shadowed=%d", lit, shadowed)
	}

	area, cam := render(`      - id: area
        "y": 2
        rotX: -1.5707963
        light:
          kind: area
          size: [2, 1]
          intensity: 20
`, false)
	if got := lum(area, cam, 0, 0); got < 60 {
		t.Errorf("transmissive floor under the area light = %d, want it lit", got)
	}
}
