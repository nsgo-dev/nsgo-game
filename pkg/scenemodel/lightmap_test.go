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

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderSceneCamera(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "lm-test"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "lm-test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x080a10)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// TestSidecarLightmapSkipsStaticLightsAndLightsDynamicWithProbes verifies:
//   - a static floor bound via .lightmaps.yaml draws through render3d's PBR lightmap path with baked irradiance,
//   - a bright green light marked bake: static is skipped at runtime for the baked static floor,
//   - a dynamic sphere still receives baked LightProbeGrid irradiance plus dynamic lights.
func TestSidecarLightmapSkipsStaticLightsAndLightsDynamicWithProbes(t *testing.T) {
	// 1. Build a 4x4 RGBM lightmap atlas filled with warm orange irradiance (0.7, 0.3, 0.05).
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.7, Y: 0.3, Z: 0.05}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	// Build UV2 .bin matching PrimitiveMesh("plane") vertex count.
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}

	// Build a baked LightProbeGrid filled with cool blue irradiance so the dynamic sphere reads it.
	grid, err := render3d.NewLightProbeGrid(math3d.AABB{
		Min: math3d.Vec3{X: -3, Y: -1, Z: -3},
		Max: math3d.Vec3{X: 3, Y: 3, Z: 3},
	}, 2, 2, 2)
	if err != nil {
		t.Fatalf("NewLightProbeGrid: %v", err)
	}
	if err := grid.Bake(4, func(_, _ math3d.Vec3) [3]float32 {
		return [3]float32{0.1, 0.3, 0.9}
	}); err != nil {
		t.Fatalf("grid.Bake: %v", err)
	}
	gridDoc, err := render3d.LightProbeGridToDoc(grid)
	if err != nil {
		t.Fatalf("LightProbeGridToDoc: %v", err)
	}
	gridYAML, err := render3d.EncodeLightProbeGrid(gridDoc)
	if err != nil {
		t.Fatalf("EncodeLightProbeGrid: %v", err)
	}

	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: dyn_ball
        x: 0.8
        y: 0.5
        mesh: sphere
        scaleX: 0.6
        scaleY: 0.6
        scaleZ: 0.6
      - id: static_green_sun
        y: 3
        rotX: -1.5707963
        light:
          kind: directional
          color: "#00ff00"
          intensity: 10
          bake: static
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		ProbeGrid: "scenes/test.probes.yaml",
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/test.lightmap_0.png",
			Width:        lmSize,
			Height:       lmSize,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2: render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      "scenes/test.uv2.bin",
				ByteOffset:  0,
				VertexCount: len(planeMesh.UVs),
			},
		}},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}

	fsys := fstest.MapFS{
		"scenes/test.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/test.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/test.lightmap_0.png": {Data: pngBuf.Bytes()},
		"scenes/test.uv2.bin":        {Data: uv2Bin},
		"scenes/test.probes.yaml":    {Data: gridYAML},
	}

	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/test.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("expected HasLightmaps() == true")
	}

	const w, h = 96, 72
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.5, Z: 3.5}, math3d.DegToRad(50), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.2, Z: 0}, math3d.Vec3Up())

	img := renderSceneCamera(t, built, cam, w, h)

	proj := func(p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) / 2 * w)
		y := int((1 - clip.Y/clip.W) / 2 * h)
		return x, y
	}

	// Floor sample on the left (clear of the ball): must be warm orange from the baked lightmap, NOT bright green from static_green_sun!
	fx, fy := proj(math3d.Vec3{X: -0.9, Y: 0, Z: 0})
	fc := img.RGBAAt(fx, fy)
	if fc.R < 150 || fc.R <= fc.G+30 || fc.G <= fc.B+40 {
		t.Errorf("lightmapped floor pixel at (%d,%d) = %v; expected warm orange baked irradiance with static green light skipped", fx, fy, fc)
	}

	// Dynamic ball sample: must be cool blue from the baked LightProbeGrid!
	bx, by := proj(math3d.Vec3{X: 0.8, Y: 0.55, Z: 0.25})
	bc := img.RGBAAt(bx, by)
	if bc.B < 100 || bc.B <= bc.R+30 {
		t.Errorf("dynamic sphere pixel at (%d,%d) = %v; expected cool blue irradiance from baked LightProbeGrid", bx, by, bc)
	}
}

// TestBuildLoadsGLTFMOZLightmap verifies scenemodel.Build reads glTF MOZ_lightmap materials and TEXCOORD_1
// and Renderer draws them through the PBR lightmap path.
func TestBuildLoadsGLTFMOZLightmap(t *testing.T) {
	// Build a minimal glTF with one quad having TEXCOORD_0, TEXCOORD_1, and a MOZ_lightmap RGBM texture.
	var lmPix bytes.Buffer
	lmImg, err := render3d.EncodeRGBMImage([]math3d.Vec3{
		{X: 0.9, Y: 0.2, Z: 0.8}, {X: 0.9, Y: 0.2, Z: 0.8},
		{X: 0.9, Y: 0.2, Z: 0.8}, {X: 0.9, Y: 0.2, Z: 0.8},
	}, 2, 2, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&lmPix, lmImg); err != nil {
		t.Fatal(err)
	}

	var bin bytes.Buffer
	writeFloats := func(vals ...float32) (int, int) {
		off := bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
		return off, bin.Len() - off
	}
	posOff, posLen := writeFloats(
		-1, 0, 1, 1, 0, 1, 1, 0, -1, -1, 0, -1,
	)
	normOff, normLen := writeFloats(
		0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0,
	)
	uv0Off, uv0Len := writeFloats(0, 0, 1, 0, 1, 1, 0, 1)
	uv1Off, uv1Len := writeFloats(0, 0, 1, 0, 1, 1, 0, 1)
	idxOff := bin.Len()
	for _, idx := range []uint16{0, 1, 2, 0, 2, 3} {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	idxLen := bin.Len() - idxOff

	gltfDoc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"buffers": []map[string]any{{
			"byteLength": bin.Len(),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes()),
		}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": posOff, "byteLength": posLen},
			{"buffer": 0, "byteOffset": normOff, "byteLength": normLen},
			{"buffer": 0, "byteOffset": uv0Off, "byteLength": uv0Len},
			{"buffer": 0, "byteOffset": uv1Off, "byteLength": uv1Len},
			{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-1, 0, -1}, "max": []float32{1, 0, 1}},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 3, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 4, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
		"images": []map[string]any{{
			"mimeType": "image/png",
			"uri":      "data:image/png;base64," + base64.StdEncoding.EncodeToString(lmPix.Bytes()),
		}},
		"textures": []map[string]any{{"source": 0}},
		"materials": []map[string]any{{
			"name": "baked",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{1, 1, 1, 1},
				"metallicFactor":  0,
				"roughnessFactor": 1,
			},
			"extensions": map[string]any{
				"MOZ_lightmap": map[string]any{
					"index":        0,
					"texCoord":     1,
					"intensity":    1,
					"encoding":     "rgbm",
					"rgbmMaxRange": 8,
				},
			},
		}},
		"meshes": []map[string]any{{
			"primitives": []map[string]any{{
				"attributes": map[string]any{
					"POSITION":   0,
					"NORMAL":     1,
					"TEXCOORD_0": 2,
					"TEXCOORD_1": 3,
				},
				"indices":  4,
				"material": 0,
			}},
		}},
		"nodes":  []map[string]any{{"mesh": 0}},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	rawGLTF, err := json.Marshal(gltfDoc)
	if err != nil {
		t.Fatal(err)
	}

	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: panel
        model: models/panel.gltf
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"models/panel.gltf": {Data: rawGLTF},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("expected glTF MOZ_lightmap to be loaded onto Part.Lightmap")
	}

	const w, h = 64, 64
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	img := renderSceneCamera(t, built, cam, w, h)
	c := img.RGBAAt(w/2, h/2)
	// Magenta baked lightmap (0.9, 0.2, 0.8) with zero scene lights: R and B should both be bright, G much lower.
	if c.R < 180 || c.B < 170 || c.G >= c.R-40 {
		t.Errorf("glTF MOZ_lightmap center pixel = %v, want bright magenta", c)
	}
}

// TestLightmappedStaticPartWithKTX2MaterialUploadsAndDraws verifies that a lightmapped static part
// whose material references a KTX2 base-color texture uploads via LoadKTX2 without error and renders cleanly.
func TestLightmappedStaticPartWithKTX2MaterialUploadsAndDraws(t *testing.T) {
	texImg := ktx2CheckerImage(16, color.NRGBA{R: 240, G: 200, B: 180, A: 255}, color.NRGBA{R: 220, G: 180, B: 160, A: 255})
	ktx2Bytes := encodeTestKTX2(t, texImg, ktx2.FormatUASTC, false, false, "linear")

	rgbmImg, err := render3d.EncodeRGBMImage([]math3d.Vec3{
		{X: 0.8, Y: 0.8, Z: 0.8}, {X: 0.8, Y: 0.8, Z: 0.8},
		{X: 0.8, Y: 0.8, Z: 0.8}, {X: 0.8, Y: 0.8, Z: 0.8},
	}, 2, 2, 8)
	if err != nil {
		t.Fatal(err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbmImg); err != nil {
		t.Fatal(err)
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatal(err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatal(err)
	}

	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        material: materials/floor.material.yaml
        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/ktx.lightmap_0.png",
			Width:        2,
			Height:       2,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2: render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      "scenes/ktx.uv2.bin",
				ByteOffset:  0,
				VertexCount: len(planeMesh.UVs),
			},
		}},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"scenes/ktx.scene.yaml":         {Data: []byte(sceneYAML)},
		"scenes/ktx.lightmaps.yaml":     {Data: sidecarYAML},
		"scenes/ktx.lightmap_0.png":     {Data: lmPNG.Bytes()},
		"scenes/ktx.uv2.bin":            {Data: uv2Bin},
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/floor.ktx2\n")},
		"textures/floor.ktx2":           {Data: ktx2Bytes},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/ktx.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	img := renderSceneCamera(t, built, cam, 32, 32)
	c := img.RGBAAt(16, 16)
	if c.R < 150 || c.G < 120 {
		t.Errorf("lightmapped KTX2 floor center pixel = %v, want bright warm lit pixel", c)
	}
}

// TestLightmapPartMaterialLiveUpdateAndIsolation verifies that mutating Part.Material on one lightmapped part updates its GPU material on the next Prepare without leaking into a sibling sharing the same MaterialID, and that restoring Part.Material returns the exact original pixels.
func TestLightmapPartMaterialLiveUpdateAndIsolation(t *testing.T) {
	const lmSize = 2
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatal(err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbmImg); err != nil {
		t.Fatal(err)
	}
	boxMesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(boxMesh.UVs)
	if err != nil {
		t.Fatal(err)
	}
	sceneYAML := `version: 4
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 45, current: true}
      - id: left_box
        x: -1.1
        mesh: box
        material: materials/grey.material.yaml
        lightmap: {static: true}
      - id: right_box
        x: 1.1
        mesh: box
        material: materials/grey.material.yaml
        lightmap: {static: true}
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	uv2 := render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/live.uv2.bin", VertexCount: len(boxMesh.UVs)}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "a0", Path: "scenes/live.lm.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{
			{Object: "left_box", Atlas: "a0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1, UV2: uv2},
			{Object: "right_box", Atlas: "a0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1, UV2: uv2},
		},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"scenes/live.lightmaps.yaml":   {Data: sidecarYAML},
		"scenes/live.lm.png":           {Data: lmPNG.Bytes()},
		"scenes/live.uv2.bin":          {Data: uv2Bin},
		"materials/grey.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#808080'\nroughness: 0.6\n")},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/live.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	var leftPart *scenemodel.Part
	for _, d := range built.Drawables {
		if d.Object == "left_box" {
			leftPart = &d.Parts[0]
		}
	}
	if leftPart == nil || leftPart.Lightmap == nil {
		t.Fatal("left_box part missing lightmap")
	}
	origMat := leftPart.Material

	const w, h = 96, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam, _ := built.ActiveCamera(float32(w) / float32(h))

	render := func() *image.RGBA {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x081020)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	img0 := render()

	// Mutate left_box: bright red emissive + blended alpha.
	leftPart.Material.Emissive = math3d.Vec3{X: 1, Y: 0.1, Z: 0}
	leftPart.Material.BaseColor.W = 0.4
	leftPart.Material.AlphaMode = render3d.AlphaBlend
	img1 := render()

	// Restore left_box to its original material.
	leftPart.Material = origMat
	img2 := render()

	leftDiff, rightDiff := 0, 0
	for y := range h {
		for x := range w {
			if img0.RGBAAt(x, y) != img1.RGBAAt(x, y) {
				if x < w/2 {
					leftDiff++
				} else {
					rightDiff++
				}
			}
		}
	}
	if leftDiff < 40 {
		t.Fatalf("left_box changed only %d pixels after material update", leftDiff)
	}
	if rightDiff != 0 {
		t.Fatalf("right_box (shared MaterialID) changed %d pixels, want 0", rightDiff)
	}
	if !bytes.Equal(img0.Pix, img2.Pix) {
		t.Fatal("restoring left_box Part.Material did not match initial render")
	}
}

// TestSidecarUV2OnDeformedPartKeepsItsMeshID checks that a lightmap sidecar's UV2 on a deformed plane replaces the geometry under the MeshID the deform already gave it alone, rather than taking another, while an undeformed plane keeps the shared plane ID.
func TestSidecarUV2OnDeformedPartKeepsItsMeshID(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: ground
        mesh: plane
        deform: [{kind: bend, angle: 30}]
        lightmap: {static: true}
      - id: other
        mesh: plane
        x: 3
`))
	if err != nil {
		t.Fatal(err)
	}
	drawable := func(b *scenemodel.Built, id string) *scenemodel.Drawable {
		t.Helper()
		for _, d := range b.Drawables {
			if d.Object == id {
				return d
			}
		}
		t.Fatalf("no drawable for %q", id)
		return nil
	}
	plain, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fstest.MapFS{}), scenemodel.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ground := drawable(plain, "ground").Parts[0]
	uv2, err := render3d.EncodeUV2Buffer(ground.Mesh.UVs)
	if err != nil {
		t.Fatal(err)
	}
	var lm bytes.Buffer
	if err := png.Encode(&lm, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "a0", Path: "scenes/bent.lm.png", Width: 4, Height: 4, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "ground",
			Atlas:     "a0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/bent.uv2.bin", VertexCount: len(ground.Mesh.UVs)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const scenePath = "scenes/bent.scene.yaml"
	assets := fstest.MapFS{
		render3d.LightmapSidecarPath(scenePath): {Data: sidecar},
		"scenes/bent.lm.png":                    {Data: lm.Bytes()},
		"scenes/bent.uv2.bin":                   {Data: uv2},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(assets), scenemodel.BuildOptions{ScenePath: scenePath})
	if err != nil {
		t.Fatal(err)
	}
	lit, other := drawable(built, "ground").Parts[0], drawable(built, "other").Parts[0]
	if lit.Lightmap == nil || len(lit.Mesh.UV2s) != len(lit.Mesh.Positions) {
		t.Fatal("the deformed plane did not take the sidecar's lightmap and UV2")
	}
	if lit.MeshID != ground.MeshID || lit.MeshID == other.MeshID {
		t.Fatalf("lightmapped ground MeshID %d, want the deformed plane's own %d, apart from the shared plane's %d", lit.MeshID, ground.MeshID, other.MeshID)
	}
	if built.Meshes != plain.Meshes {
		t.Fatalf("Meshes = %d with the sidecar, want %d as without it", built.Meshes, plain.Meshes)
	}
}

// TestSidecarUV2KeepsLODZeroInStepWithItsPart checks that a lightmap sidecar's per-corner UV2 on a part with generated LODs updates level 0 with the part: Renderer draws level 0 from PartLOD's Mesh, MeshID and mesh key, so a stale level 0 would draw the geometry before the expansion under the old ID, with its vertex count and without UV2.
func TestSidecarUV2KeepsLODZeroInStepWithItsPart(t *testing.T) {
	glb := texturedSphereGLB(t, makeSubdividedUVSphere(16, 12), lodCheckerTexturePNG(t))
	importSettings := []byte("version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n")
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "statue", Model: "models/statue.glb", Lightmap: &sceneformat.LightmapDoc{Static: true}}},
		}},
	}
	assets := fstest.MapFS{
		"models/statue.glb":             {Data: glb},
		"models/statue.glb.import.yaml": {Data: importSettings},
	}
	plain, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(assets), scenemodel.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before := plain.Drawables[0].Parts[0]
	if len(before.LODs) != 2 || len(before.Mesh.Indices) == 0 {
		t.Fatalf("statue part has %d LODs and %d indices, want 2 levels of an indexed mesh", len(before.LODs), len(before.Mesh.Indices))
	}
	corners := make([]math3d.Vec2, len(before.Mesh.Indices))
	for i := range corners {
		corners[i] = math3d.Vec2{X: float32(i%7) / 7, Y: float32(i%5) / 5}
	}
	uv2, err := render3d.EncodeUV2Buffer(corners)
	if err != nil {
		t.Fatal(err)
	}
	var lm bytes.Buffer
	if err := png.Encode(&lm, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "a0", Path: "scenes/statue.lm.png", Width: 4, Height: 4, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "statue",
			Atlas:     "a0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/statue.uv2.bin", VertexCount: len(corners), PerCorner: true},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const scenePath = "scenes/statue.scene.yaml"
	assets[render3d.LightmapSidecarPath(scenePath)] = &fstest.MapFile{Data: sidecar}
	assets["scenes/statue.lm.png"] = &fstest.MapFile{Data: lm.Bytes()}
	assets["scenes/statue.uv2.bin"] = &fstest.MapFile{Data: uv2}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(assets), scenemodel.BuildOptions{ScenePath: scenePath})
	if err != nil {
		t.Fatal(err)
	}
	p := built.Drawables[0].Parts[0]
	if p.Lightmap == nil || len(p.Mesh.Positions) != len(corners) || len(p.Mesh.UV2s) != len(corners) {
		t.Fatalf("part has lightmap %v and %d vertices with %d UV2s, want the sidecar's %d corners", p.Lightmap != nil, len(p.Mesh.Positions), len(p.Mesh.UV2s), len(corners))
	}
	lv := p.LODs[0]
	if lv.MeshID != p.MeshID || len(lv.Mesh.Positions) != len(p.Mesh.Positions) || len(lv.Mesh.UV2s) != len(p.Mesh.UV2s) || lv.Vertices != uint32(len(p.Mesh.Positions)) {
		t.Fatalf("LOD 0 has MeshID %d, %d vertices (%d counted) and %d UV2s, want the part's %d, %d and %d", lv.MeshID, len(lv.Mesh.Positions), lv.Vertices, len(lv.Mesh.UV2s), p.MeshID, len(p.Mesh.Positions), len(p.Mesh.UV2s))
	}
	items := built.AppendDrawItems(nil)
	if len(items) != 1 || len(items[0].LODs) != 2 {
		t.Fatalf("%d draw items, want 1 with 2 LOD levels", len(items))
	}
	if got := items[0].LODs[0]; got.MeshID != p.MeshID || got.Vertices != uint32(len(p.Mesh.Positions)) {
		t.Fatalf("draw item LOD 0 has MeshID %d and %d vertices, want the part's %d and %d", got.MeshID, got.Vertices, p.MeshID, len(p.Mesh.Positions))
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lm-lod0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(32, 32)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Vertices != uint64(len(p.Mesh.Positions)) {
		t.Fatalf("Renderer drew %d vertices up close, want LOD 0's %d", stats.Vertices, len(p.Mesh.Positions))
	}
}
