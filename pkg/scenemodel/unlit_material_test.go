package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMaterialFromFileUnlit(t *testing.T) {
	cases := []struct {
		name string
		rm   resource.Material
		want bool
	}{
		{"omitted", resource.Material{}, false},
		{"unlit true", resource.Material{Unlit: true}, true},
		{"shading unlit", resource.Material{Shading: "unlit"}, true},
		{"both unlit", resource.Material{Unlit: true, Shading: "unlit"}, true},
		{"unlit true overrides pbr", resource.Material{Unlit: true, Shading: "pbr"}, true},
		{"shading pbr", resource.Material{Shading: "pbr"}, false},
		{"shading toon stays unmapped", resource.Material{Shading: "toon"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scenemodel.MaterialFromFile(&tc.rm)
			if got.Unlit != tc.want {
				t.Errorf("MaterialFromFile(%+v).Unlit = %v, want %v", tc.rm, got.Unlit, tc.want)
			}
		})
	}
}

func TestDrawPipelineUnlitMapping(t *testing.T) {
	cases := []struct {
		name string
		mat  scenemodel.Material
		want uint32
	}{
		{"lit single opaque", scenemodel.Material{AlphaMode: render3d.AlphaOpaque}, 0},
		{"lit single mask", scenemodel.Material{AlphaMode: render3d.AlphaMask}, 0},
		{"lit double opaque", scenemodel.Material{AlphaMode: render3d.AlphaOpaque, DoubleSided: true}, 1},
		{"lit double mask", scenemodel.Material{AlphaMode: render3d.AlphaMask, DoubleSided: true}, 1},
		{"lit single blend", scenemodel.Material{AlphaMode: render3d.AlphaBlend}, 2},
		{"lit double blend", scenemodel.Material{AlphaMode: render3d.AlphaBlend, DoubleSided: true}, 3},
		{"unlit single opaque", scenemodel.Material{AlphaMode: render3d.AlphaOpaque, Unlit: true}, 4},
		{"unlit single mask", scenemodel.Material{AlphaMode: render3d.AlphaMask, Unlit: true}, 4},
		{"unlit double opaque", scenemodel.Material{AlphaMode: render3d.AlphaOpaque, DoubleSided: true, Unlit: true}, 5},
		{"unlit double mask", scenemodel.Material{AlphaMode: render3d.AlphaMask, DoubleSided: true, Unlit: true}, 5},
		{"unlit single blend", scenemodel.Material{AlphaMode: render3d.AlphaBlend, Unlit: true}, 6},
		{"unlit double blend", scenemodel.Material{AlphaMode: render3d.AlphaBlend, DoubleSided: true, Unlit: true}, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scenemodel.DrawPipeline(tc.mat); got != tc.want {
				t.Errorf("DrawPipeline = %d, want %d", got, tc.want)
			}
		})
	}
}

// buildMinimalQuadGLTF builds a self-contained .gltf JSON with embedded data URIs for testing glTF materials (lit vs KHR_materials_unlit, and alphaMode: MASK).
func buildMinimalQuadGLTF(t *testing.T, materialsJSON string, imagesJSON, texturesJSON string, extraRootJSON string) []byte {
	t.Helper()
	// Single unit quad in XY facing +Z with positions, normals, UVs and 6 indices.
	var bin bytes.Buffer
	positions := [][3]float32{
		{-1, -1, 0}, {1, -1, 0}, {1, 1, 0}, {-1, 1, 0},
	}
	for _, p := range positions {
		_ = binary.Write(&bin, binary.LittleEndian, p)
	}
	normals := [][3]float32{
		{0, 0, 1}, {0, 0, 1}, {0, 0, 1}, {0, 0, 1},
	}
	for _, n := range normals {
		_ = binary.Write(&bin, binary.LittleEndian, n)
	}
	uvs := [][2]float32{
		{0, 1}, {1, 1}, {1, 0}, {0, 0},
	}
	for _, uv := range uvs {
		_ = binary.Write(&bin, binary.LittleEndian, uv)
	}
	indices := []uint16{0, 1, 2, 0, 2, 3}
	for _, idx := range indices {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	// Pad to 4-byte boundary.
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	b64 := base64.StdEncoding.EncodeToString(bin.Bytes())

	var extra string
	if imagesJSON != "" {
		extra += fmt.Sprintf(`,"images":%s`, imagesJSON)
	}
	if texturesJSON != "" {
		extra += fmt.Sprintf(`,"textures":%s`, texturesJSON)
	}
	if extraRootJSON != "" {
		extra += "," + extraRootJSON
	}

	return fmt.Appendf(nil, `{
  "asset": {"version": "2.0"},
  "buffers": [{"byteLength": %d, "uri": "data:application/octet-stream;base64,%s"}],
  "bufferViews": [
    {"buffer": 0, "byteOffset": 0, "byteLength": 48},
    {"buffer": 0, "byteOffset": 48, "byteLength": 48},
    {"buffer": 0, "byteOffset": 96, "byteLength": 32},
    {"buffer": 0, "byteOffset": 128, "byteLength": 12}
  ],
  "accessors": [
    {"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": [-1,-1,0], "max": [1,1,0]},
    {"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
    {"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
    {"bufferView": 3, "componentType": 5123, "count": 6, "type": "SCALAR"}
  ],
  "materials": %s,
  "extensionsUsed": ["KHR_materials_unlit"]%s
}`, bin.Len(), b64, materialsJSON, extra)
}

func TestBuildUnlitMaterialsAndMaterialIDs(t *testing.T) {
	// glTF model with two materials identical in every field except KHR_materials_unlit.
	gltfBytes := buildMinimalQuadGLTF(t,
		`[
			{"name":"lit","pbrMetallicRoughness":{"baseColorFactor":[1,0.5,0,1],"metallicFactor":0,"roughnessFactor":1}},
			{"name":"unlit","pbrMetallicRoughness":{"baseColorFactor":[1,0.5,0,1],"metallicFactor":0,"roughnessFactor":1},"extensions":{"KHR_materials_unlit":{}}}
		]`,
		"", "",
		`"meshes":[
			{"name":"LitQuad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]},
			{"name":"UnlitQuad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":1}]}
		],
		"nodes":[{"name":"LitNode","mesh":0},{"name":"UnlitNode","mesh":1}],
		"scenes":[{"nodes":[0,1]}],"scene":0`,
	)

	fsys := fstest.MapFS{
		"materials/lit.material.yaml":         &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff8800'\n")},
		"materials/unlit_flag.material.yaml":  &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff8800'\nunlit: true\n")},
		"materials/unlit_shade.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff8800'\nshading: unlit\n")},
		"materials/pbr.material.yaml":         &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff8800'\nshading: pbr\n")},
		"models/pair.gltf":                    &fstest.MapFile{Data: gltfBytes},
	}

	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: lit_sphere
        x: -3
        mesh: sphere
        material: materials/lit.material.yaml
      - id: unlit_flag_sphere
        x: -1
        mesh: sphere
        material: materials/unlit_flag.material.yaml
      - id: unlit_shade_sphere
        x: 1
        mesh: sphere
        material: materials/unlit_shade.material.yaml
      - id: pbr_sphere
        x: 3
        mesh: sphere
        material: materials/pbr.material.yaml
      - id: gltf_pair
        posZ: -2
        model: models/pair.gltf
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	byObj := map[string]scenemodel.Part{}
	byNode := map[string]scenemodel.Part{}
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			byObj[d.Object] = p
			byNode[d.Node.Name] = p
		}
	}

	if byObj["lit_sphere"].Material.Unlit {
		t.Error("lit_sphere Material.Unlit = true, want false")
	}
	if byObj["pbr_sphere"].Material.Unlit {
		t.Error("pbr_sphere Material.Unlit = true, want false")
	}
	if !byObj["unlit_flag_sphere"].Material.Unlit {
		t.Error("unlit_flag_sphere Material.Unlit = false, want true")
	}
	if !byObj["unlit_shade_sphere"].Material.Unlit {
		t.Error("unlit_shade_sphere Material.Unlit = false, want true")
	}
	if byObj["lit_sphere"].MaterialID == byObj["unlit_flag_sphere"].MaterialID {
		t.Errorf("lit_sphere and unlit_flag_sphere share MaterialID %d", byObj["lit_sphere"].MaterialID)
	}
	if byObj["lit_sphere"].MaterialID == byObj["unlit_shade_sphere"].MaterialID {
		t.Errorf("lit_sphere and unlit_shade_sphere share MaterialID %d", byObj["lit_sphere"].MaterialID)
	}
	if byObj["lit_sphere"].MeshID != byObj["unlit_shade_sphere"].MeshID {
		t.Errorf("lit_sphere MeshID %d != unlit_shade_sphere MeshID %d, want sphere mesh shared", byObj["lit_sphere"].MeshID, byObj["unlit_shade_sphere"].MeshID)
	}

	litNode, unlitNode := byNode["LitNode"], byNode["UnlitNode"]
	if litNode.Material.Unlit {
		t.Error("glTF LitNode Material.Unlit = true, want false")
	}
	if !unlitNode.Material.Unlit {
		t.Error("glTF UnlitNode Material.Unlit = false, want true")
	}
	if litNode.MaterialID == unlitNode.MaterialID {
		t.Errorf("glTF LitNode and UnlitNode share MaterialID %d", litNode.MaterialID)
	}
	if scenemodel.DrawPipeline(litNode.Material) != 0 || scenemodel.DrawPipeline(unlitNode.Material) != 4 {
		t.Errorf("glTF pipelines lit=%d unlit=%d, want 0 and 4", scenemodel.DrawPipeline(litNode.Material), scenemodel.DrawPipeline(unlitNode.Material))
	}
}

// renderSceneWithOptions renders built with its active camera, shadows, sky and given shading on a software GPU.
func renderSceneWithOptions(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading, w, h int, opts scenemodel.RendererOptions) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("built scene has no active camera")
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, opts)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading(%v): %v", shading, err)
	}
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(clearHex))}},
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

func channelDiff(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

func rgbNear(c color.RGBA, r, g, b uint8, tol int) bool {
	return channelDiff(c.R, r) <= tol && channelDiff(c.G, g) <= tol && channelDiff(c.B, b) <= tol
}

const unlitReproSceneTemplate = `version: 4
name: Unlit repro
environment:
  tonemapping: none
  exposure: 1
%s
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3
          shadows: true
      - id: cam
        "y": 1.5
        posZ: 4
        rotX: -0.3
        camera:
          projection: perspective
          fov: 50
          near: 0.1
          far: 100
          current: true
      - id: lit_ball
        x: -0.8
        "y": 0.5
        mesh: sphere
        material: materials/flat_lit.material.yaml
      - id: unlit_ball
        x: 0.8
        "y": 0.5
        mesh: sphere
        material: materials/flat.material.yaml
`

func unlitReproAssets() fstest.MapFS {
	return fstest.MapFS{
		"materials/flat.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#ff8800'
shading: unlit
`)},
		"materials/flat_lit.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
baseColor: '#ff8800'
`)},
	}
}

// TestUnlitReproGoldenAndFog renders #3216's repro scene (lit sphere left, unlit #ff8800 sphere right) through scenemodel.Renderer, verifies every pixel of the unlit sphere matches #ff8800 within ±1 per channel while the lit sphere shows shading, verifies linear fog affects the unlit sphere, verifies ShadingUnlit draws both spheres flat, and verifies LinearOutput/HDR and the NoGPUCompute fallback match. UPDATE_GOLDEN=1 rewrites the references.
func TestUnlitReproGoldenAndFog(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(fmt.Sprintf(unlitReproSceneTemplate, "")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(unlitReproAssets()))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_repro"})
	assertReference(t, gametest.GoldenPath("", "unlit_material_repro"), img)

	clearR, clearG, clearB := uint8(clearHex>>16), uint8((clearHex>>8)&0xff), uint8(clearHex&0xff)
	midX := renderWidth / 2

	// Right half: every non-clear pixel belongs to unlit_ball and must equal #ff8800 within ±1 per channel.
	var unlitCount, unlitBad int
	for y := range renderHeight {
		for x := midX; x < renderWidth; x++ {
			c := img.RGBAAt(x, y)
			if rgbNear(c, clearR, clearG, clearB, 1) {
				continue
			}
			unlitCount++
			if !rgbNear(c, 0xff, 0x88, 0x00, 1) {
				unlitBad++
				if unlitBad <= 5 {
					t.Errorf("unlit sphere pixel (%d,%d) = #%02x%02x%02x, want #ff8800 ±1", x, y, c.R, c.G, c.B)
				}
			}
		}
	}
	if unlitCount < 400 {
		t.Fatalf("unlit sphere covered only %d pixels, want >= 400", unlitCount)
	}
	if unlitBad > 0 {
		t.Fatalf("%d of %d unlit sphere pixels deviated from #ff8800 by >1", unlitBad, unlitCount)
	}

	// Left half: lit_ball must show real lighting variation (bright lit side and darker shadow side).
	var litCount int
	minLum, maxLum := 255.0, 0.0
	for y := range renderHeight {
		for x := range midX {
			c := img.RGBAAt(x, y)
			if rgbNear(c, clearR, clearG, clearB, 1) {
				continue
			}
			litCount++
			lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			minLum = math.Min(minLum, lum)
			maxLum = math.Max(maxLum, lum)
		}
	}
	if litCount < 400 {
		t.Fatalf("lit sphere covered only %d pixels, want >= 400", litCount)
	}
	if !(maxLum-minLum >= 60) {
		t.Errorf("lit sphere luminance range [%.1f, %.1f] too flat; expected shading", minLum, maxLum)
	}

	// Same scene with linear fog: the unlit sphere must be fogged toward the fog color.
	fogDoc, err := sceneformat.Parse([]byte(fmt.Sprintf(unlitReproSceneTemplate, `  fog:
    mode: linear
    color: '#6080b0'
    start: 1
    end: 7`)))
	if err != nil {
		t.Fatalf("Parse fog: %v", err)
	}
	fogBuilt, err := scenemodel.Build(fogDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(unlitReproAssets()))
	if err != nil {
		t.Fatalf("Build fog: %v", err)
	}
	fogImg := renderSceneWithOptions(t, fogBuilt, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_repro_fog"})
	assertReference(t, gametest.GoldenPath("", "unlit_material_repro_fog"), fogImg)

	var foggedCount int
	var sumB, sumR float64
	for y := range renderHeight {
		for x := midX; x < renderWidth; x++ {
			c := fogImg.RGBAAt(x, y)
			if rgbNear(c, clearR, clearG, clearB, 1) {
				continue
			}
			foggedCount++
			sumR += float64(c.R)
			sumB += float64(c.B)
		}
	}
	if foggedCount < 400 {
		t.Fatalf("fogged unlit sphere covered only %d pixels", foggedCount)
	}
	meanR, meanB := sumR/float64(foggedCount), sumB/float64(foggedCount)
	if !(meanB >= 40) || !(meanR <= 235) {
		t.Errorf("fogged unlit sphere mean R=%.1f B=%.1f; expected fog shift toward #6080b0 (B>=40, R<=235)", meanR, meanB)
	}

	// ShadingUnlit whole-frame view mode draws BOTH spheres flat #ff8800 and ignores fog.
	wholeUnlit := renderSceneWithOptions(t, fogBuilt, scenemodel.ShadingUnlit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_whole"})
	var wholeCount int
	for y := range renderHeight {
		for x := range renderWidth {
			c := wholeUnlit.RGBAAt(x, y)
			if rgbNear(c, clearR, clearG, clearB, 1) {
				continue
			}
			wholeCount++
			if !rgbNear(c, 0xff, 0x88, 0x00, 1) {
				t.Fatalf("ShadingUnlit pixel (%d,%d) = #%02x%02x%02x, want #ff8800 ±1", x, y, c.R, c.G, c.B)
			}
		}
	}
	if wholeCount < 800 {
		t.Fatalf("ShadingUnlit covered only %d pixels across both spheres", wholeCount)
	}

	// HDR / LinearOutput path through RenderImage also draws the unlit sphere at #ff8800 within ±2.
	hdrImg, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(unlitReproAssets()), scenemodel.RenderImageOptions{
		Width: renderWidth, Height: renderHeight, Shading: scenemodel.ShadingLit, HDR: true,
	})
	if err != nil {
		t.Fatalf("RenderImage HDR: %v", err)
	}
	for y := range renderHeight {
		for x := midX; x < renderWidth; x++ {
			c := hdrImg.RGBAAt(x, y)
			if rgbNear(c, 0, 0, 0, 1) {
				continue
			}
			if !rgbNear(c, 0xff, 0x88, 0x00, 2) {
				t.Fatalf("HDR unlit sphere pixel (%d,%d) = #%02x%02x%02x, want #ff8800 ±2", x, y, c.R, c.G, c.B)
			}
		}
	}

	// NoGPUCompute fallback profile must compile and match the full render.
	t.Run("no-gpu-compute", func(t *testing.T) {
		cam, ok := built.ActiveCamera(float32(renderWidth) / float32(renderHeight))
		if !ok {
			t.Fatal("no active camera")
		}
		var r *scenemodel.Renderer
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "unlit-fallback-view",
				Style:       core.Style{Width: core.Pt(renderWidth), Height: core.Pt(renderHeight)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					var err error
					r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
						Label:       "unlit_repro_fallback",
						DepthFormat: gpu.FormatDepth24Plus,
					})
					if err != nil {
						t.Fatalf("NewRenderer fallback: %v", err)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if r == nil {
						return
					}
					fw, fh := frame.Size()
					r.SetViewport(float32(fw), float32(fh))
					if _, err := r.PrepareScene(cam); err != nil {
						t.Fatalf("PrepareScene fallback: %v", err)
					}
					r.RecordShadows(frame)
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "fallback",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.DrawSky(pass)
					r.Draw(pass)
					pass.End()
					frame.Submit()
				},
			})
		}, nsgotest.Size(renderWidth, renderHeight), nsgotest.ManualFrames(), nsgotest.NoGPUCompute())

		app.Advance(16 * time.Millisecond)
		if r == nil || !r.ClusteredLights().IsFallback() {
			t.Fatal("expected fallback mode under NoGPUCompute")
		}
		fallbackImg, err := app.GPUReadPixels("id:unlit-fallback-view")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "unlit_material_repro"), fallbackImg, gametest.GoldenTolerance{Channel: 2, MaxRatio: 0.002})
	})
}

// TestUnlitTexturedPlaneGolden renders a textured unlit plane (texture: + shading: unlit) under a directional light grazing from the side and verifies the texture's four sRGB quadrant colors render without lighting falloff. UPDATE_GOLDEN=1 rewrites the reference.
func TestUnlitTexturedPlaneGolden(t *testing.T) {
	tex := image.NewRGBA(image.Rect(0, 0, 2, 2))
	q00 := color.RGBA{R: 0xe0, G: 0x40, B: 0x40, A: 0xff}
	q10 := color.RGBA{R: 0x40, G: 0xc0, B: 0x60, A: 0xff}
	q01 := color.RGBA{R: 0x40, G: 0x70, B: 0xe0, A: 0xff}
	q11 := color.RGBA{R: 0xf0, G: 0xd0, B: 0x40, A: 0xff}
	tex.SetRGBA(0, 0, q00)
	tex.SetRGBA(1, 0, q10)
	tex.SetRGBA(0, 1, q01)
	tex.SetRGBA(1, 1, q11)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, tex); err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"textures/quad.png": &fstest.MapFile{Data: pngBuf.Bytes()},
		"materials/sign.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
texture: textures/quad.png
filter: nearest
repeat: false
shading: unlit
`)},
	}
	sceneYAML := `version: 4
name: Textured unlit plane
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: side_light
        rotX: -0.15
        rotY: 1.4
        light:
          kind: directional
          color: '#ff2222'
          intensity: 4
      - id: cam
        "y": 3
        posZ: 2.2
        rotX: -0.95
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 50
          current: true
      - id: board
        scaleX: 2.2
        scaleZ: 2.2
        mesh: plane
        material: materials/sign.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_textured_plane"})
	assertReference(t, gametest.GoldenPath("", "unlit_textured_plane"), img)

	// Sample the center of each quadrant on the plane (plane lies in XZ from -1.1 to +1.1).
	cam, _ := built.ActiveCamera(float32(renderWidth) / float32(renderHeight))
	quadrants := []struct {
		name string
		pos  math3d.Vec3
		want color.RGBA
	}{
		{"top-left", math3d.Vec3{X: -0.55, Z: -0.55}, q00},
		{"top-right", math3d.Vec3{X: 0.55, Z: -0.55}, q10},
		{"bottom-left", math3d.Vec3{X: -0.55, Z: 0.55}, q01},
		{"bottom-right", math3d.Vec3{X: 0.55, Z: 0.55}, q11},
	}
	for _, q := range quadrants {
		x, y := projectPoint(cam, q.pos)
		got := img.RGBAAt(x, y)
		if !rgbNear(got, q.want.R, q.want.G, q.want.B, 1) {
			t.Errorf("quadrant %s at (%d,%d) = #%02x%02x%02x, want #%02x%02x%02x ±1", q.name, x, y, got.R, got.G, got.B, q.want.R, q.want.G, q.want.B)
		}
	}
}

// TestUnlitKhronosUnlitTestGolden places the Khronos UnlitTest glTF sample in a scene as a model, renders it under a directional light with tonemapping none and exposure 1, compares against testdata/golden/unlit_khronos_unlit_test.png, and checks every non-clear pixel equals #FF7F00 or #007FFF within ±1 per channel. UPDATE_GOLDEN=1 rewrites the reference.
func TestUnlitKhronosUnlitTestGolden(t *testing.T) {
	sampleDir := filepath.Join("..", "gltf", "testdata", "khronos", "UnlitTest", "glTF")
	gltfData, err := os.ReadFile(filepath.Join(sampleDir, "UnlitTest.gltf"))
	if err != nil {
		t.Fatalf("read UnlitTest.gltf: %v", err)
	}
	binData, err := os.ReadFile(filepath.Join(sampleDir, "UnlitTest.bin"))
	if err != nil {
		t.Fatalf("read UnlitTest.bin: %v", err)
	}
	fsys := fstest.MapFS{
		"models/UnlitTest/UnlitTest.gltf": &fstest.MapFile{Data: gltfData},
		"models/UnlitTest/UnlitTest.bin":  &fstest.MapFile{Data: binData},
	}

	sceneYAML := `version: 4
name: Khronos UnlitTest
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.8
        rotY: 0.6
        light:
          kind: directional
          color: '#ffffff'
          intensity: 4
      - id: cam
        x: 0.4
        "y": 1.6
        posZ: 5.5
        rotX: -0.28
        rotY: 0.07
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 100
          current: true
      - id: sample
        model: models/UnlitTest/UnlitTest.gltf
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("UnlitTest built %d drawables, want 2", len(built.Drawables))
	}
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			if !p.Material.Unlit {
				t.Errorf("drawable %q part has Material.Unlit = false, want true", d.Node.Name)
			}
		}
	}

	img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "khronos_unlit_test"})
	assertReference(t, gametest.GoldenPath("", "unlit_khronos_unlit_test"), img)

	clearR, clearG, clearB := uint8(clearHex>>16), uint8((clearHex>>8)&0xff), uint8(clearHex&0xff)
	var orangeCount, blueCount, badCount int
	for y := range renderHeight {
		for x := range renderWidth {
			c := img.RGBAAt(x, y)
			if rgbNear(c, clearR, clearG, clearB, 1) {
				continue
			}
			// linear [1, 0.21763764, 0] -> sRGB (255, 128, 0), within ±1 of #FF7F00 / #FF8000.
			if rgbNear(c, 0xff, 0x80, 0x00, 1) {
				orangeCount++
			} else if rgbNear(c, 0x00, 0x80, 0xff, 1) {
				blueCount++
			} else {
				badCount++
				if badCount <= 5 {
					t.Errorf("UnlitTest pixel (%d,%d) = #%02x%02x%02x, want #FF7F00/#007FFF ±1", x, y, c.R, c.G, c.B)
				}
			}
		}
	}
	if orangeCount < 400 || blueCount < 400 {
		t.Fatalf("UnlitTest pixel counts orange=%d blue=%d, want >= 400 each", orangeCount, blueCount)
	}
	if badCount > 0 {
		t.Fatalf("%d pixels did not match either UnlitTest flat color", badCount)
	}
}

func TestUnlitBlendCutoutAndShadowCasting(t *testing.T) {
	t.Run("blended_unlit_depth_and_blend", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/back.material.yaml":  &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#0000ff'\nshading: unlit\n")},
			"materials/mid.material.yaml":   &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#00ff00'\nopacity: 0.5\nshading: unlit\ndoubleSided: true\n")},
			"materials/front.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\nopacity: 0.5\nshading: unlit\ndoubleSided: true\n")},
		}
		sceneYAML := `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 50
          current: true
      - id: back_box
        posZ: -1
        scaleX: 3
        scaleY: 3
        mesh: box
        material: materials/back.material.yaml
      - id: mid_plane
        posZ: 0.2
        rotX: 1.5707963
        scaleX: 2
        scaleZ: 2
        mesh: plane
        material: materials/mid.material.yaml
      - id: front_plane
        posZ: 0.8
        rotX: 1.5707963
        scaleX: 2
        scaleZ: 2
        mesh: plane
        material: materials/front.material.yaml
`
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		// Confirm blended double-sided unlit gets pipeline 7.
		for _, d := range built.Drawables {
			if d.Object == "front_plane" || d.Object == "mid_plane" {
				if got := scenemodel.DrawPipeline(d.Parts[0].Material); got != 7 {
					t.Errorf("%s DrawPipeline = %d, want 7", d.Object, got)
				}
			}
		}

		img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, 96, 96, scenemodel.RendererOptions{Label: "unlit_blend"})
		center := img.RGBAAt(48, 48)
		// Blue (0,0,255) -> over green 0.5 -> (0,128,128) -> over red 0.5 -> (~128, ~64, ~64).
		if center.R < 110 || center.R > 145 || center.G < 50 || center.G > 80 || center.B < 50 || center.B > 80 {
			t.Fatalf("center blended pixel = #%02x%02x%02x, want approx #804040 (red 0.5 over green 0.5 over blue)", center.R, center.G, center.B)
		}
	})

	t.Run("cutout_unlit_gltf_mask", func(t *testing.T) {
		// 2x1 PNG: left texel opaque #20d040, right texel alpha 0 (discarded by MASK cutoff 0.5).
		tex := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		tex.SetNRGBA(0, 0, color.NRGBA{R: 0x20, G: 0xd0, B: 0x40, A: 0xff})
		tex.SetNRGBA(1, 0, color.NRGBA{R: 0xff, G: 0x00, B: 0x00, A: 0x00})
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, tex); err != nil {
			t.Fatal(err)
		}
		pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

		gltfBytes := buildMinimalQuadGLTF(t,
			`[{
				"name": "unlit_cutout",
				"alphaMode": "MASK",
				"alphaCutoff": 0.5,
				"pbrMetallicRoughness": {
					"baseColorFactor": [1, 1, 1, 1],
					"baseColorTexture": {"index": 0}
				},
				"extensions": {"KHR_materials_unlit": {}}
			}]`,
			fmt.Sprintf(`[{"uri":"%s","mimeType":"image/png"}]`, pngURI),
			`[{"source":0,"sampler":0}]`,
			`"samplers":[{"magFilter":9728,"minFilter":9728,"wrapS":33071,"wrapT":33071}],
			"meshes":[{"name":"CutoutQuad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]}],
			"nodes":[{"name":"CutoutNode","mesh":0}],
			"scenes":[{"nodes":[0]}],"scene":0`,
		)

		fsys := fstest.MapFS{
			"models/cutout.gltf":           &fstest.MapFile{Data: gltfBytes},
			"materials/back.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#0000ff'\nshading: unlit\n")},
		}
		sceneYAML := `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.3
        rotY: 1.2
        light:
          kind: directional
          color: '#ffffff'
          intensity: 4
      - id: cam
        posZ: 3.5
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 50
          current: true
      - id: back_box
        posZ: -1
        scaleX: 4
        scaleY: 4
        mesh: box
        material: materials/back.material.yaml
      - id: cutout
        posZ: 0.5
        model: models/cutout.gltf
`
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		for _, d := range built.Drawables {
			if d.Object == "cutout" {
				m := d.Parts[0].Material
				if !m.Unlit || m.AlphaMode != render3d.AlphaMask || scenemodel.DrawPipeline(m) != 4 {
					t.Fatalf("cutout material = %+v (pipeline %d), want Unlit=true AlphaMask pipeline=4", m, scenemodel.DrawPipeline(m))
				}
			}
		}

		img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, 96, 96, scenemodel.RendererOptions{Label: "unlit_cutout"})
		kept := img.RGBAAt(36, 48)
		discarded := img.RGBAAt(60, 48)
		if !rgbNear(kept, 0x20, 0xd0, 0x40, 1) {
			t.Errorf("kept cutout pixel = #%02x%02x%02x, want #20d040 ±1", kept.R, kept.G, kept.B)
		}
		if !rgbNear(discarded, 0x00, 0x00, 0xff, 1) {
			t.Errorf("discarded cutout pixel = #%02x%02x%02x, want background #0000ff ±1", discarded.R, discarded.G, discarded.B)
		}
	})

	t.Run("unlit_casts_shadow_on_lit_floor", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/floor.material.yaml":  &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\nroughness: 1\n")},
			"materials/caster.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ff8800'\nshading: unlit\n")},
		}
		makeScene := func(castShadow string) *scenemodel.Built {
			sceneYAML := fmt.Sprintf(`version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3
          shadows: true
      - id: cam
        "y": 3.5
        posZ: 5
        rotX: -0.6
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 50
          current: true
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/floor.material.yaml
      - id: caster
        "y": 1.6
        scaleX: 1.4
        scaleY: 0.4
        scaleZ: 1.4
        mesh: box
        material: materials/caster.material.yaml
        castShadow: %s
`, castShadow)
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatalf("Parse(%s): %v", castShadow, err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build(%s): %v", castShadow, err)
			}
			return built
		}

		builtOn := makeScene("on")
		imgOn := renderSceneWithOptions(t, builtOn, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_shadow_on"})
		cam, _ := builtOn.ActiveCamera(float32(renderWidth) / float32(renderHeight))

		// Point on the floor directly beneath the unlit caster vs a sunlit point to the side.
		sx, sy := projectPoint(cam, math3d.Vec3{X: 0, Y: 0, Z: 0})
		lx, ly := projectPoint(cam, math3d.Vec3{X: 2.5, Y: 0, Z: 0})
		shadowPx := imgOn.RGBAAt(sx, sy)
		litPx := imgOn.RGBAAt(lx, ly)
		if int(litPx.R)-int(shadowPx.R) < 80 {
			t.Errorf("castShadow: on — floor under unlit caster (#%02x%02x%02x) should be much darker than sunlit floor (#%02x%02x%02x)", shadowPx.R, shadowPx.G, shadowPx.B, litPx.R, litPx.G, litPx.B)
		}

		// The unlit caster itself must still be uniformly #ff8800 (top and front faces alike).
		cx, cy := projectPoint(cam, math3d.Vec3{X: 0, Y: 1.8, Z: 0})
		casterPx := imgOn.RGBAAt(cx, cy)
		if !rgbNear(casterPx, 0xff, 0x88, 0x00, 1) {
			t.Errorf("unlit caster top pixel = #%02x%02x%02x, want #ff8800 ±1", casterPx.R, casterPx.G, casterPx.B)
		}

		// With castShadow: off, the floor beneath the unlit caster is fully lit.
		builtOff := makeScene("off")
		imgOff := renderSceneWithOptions(t, builtOff, scenemodel.ShadingLit, renderWidth, renderHeight, scenemodel.RendererOptions{Label: "unlit_shadow_off"})
		noShadowPx := imgOff.RGBAAt(sx, sy)
		if int(noShadowPx.R)-int(shadowPx.R) < 80 {
			t.Errorf("castShadow: off floor (#%02x%02x%02x) should be much brighter than castShadow: on (#%02x%02x%02x)", noShadowPx.R, noShadowPx.G, noShadowPx.B, shadowPx.R, shadowPx.G, shadowPx.B)
		}
	})

	t.Run("mirrored_unlit_object", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/flat.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#22ccaa'\nshading: unlit\n")},
		}
		sceneYAML := `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 50
          current: true
      - id: mirrored_box
        scaleX: -1
        mesh: box
        material: materials/flat.material.yaml
`
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		img := renderSceneWithOptions(t, built, scenemodel.ShadingLit, 64, 64, scenemodel.RendererOptions{Label: "mirrored_unlit"})
		center := img.RGBAAt(32, 32)
		if !rgbNear(center, 0x22, 0xcc, 0xaa, 1) {
			t.Fatalf("mirrored unlit box center = #%02x%02x%02x, want #22ccaa ±1", center.R, center.G, center.B)
		}
	})
}
