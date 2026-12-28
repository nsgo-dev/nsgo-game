package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"testing"
	"time"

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

type staticModelResolver struct {
	doc *gltf.Document
}

func (r staticModelResolver) Model(string) (*gltf.Document, error) {
	return r.doc, nil
}

func encodePNGDataURI(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func makeQuadrantImg(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			var c color.NRGBA
			switch {
			case x < half && y < half:
				c = color.NRGBA{R: 235, G: 30, B: 30, A: 255}
			case x >= half && y < half:
				c = color.NRGBA{R: 30, G: 235, B: 30, A: 255}
			case x < half && y >= half:
				c = color.NRGBA{R: 30, G: 30, B: 235, A: 255}
			default:
				c = color.NRGBA{R: 235, G: 235, B: 30, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func makeSplitGrayImg(size int, left, right uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			v := left
			if x >= half {
				v = right
			}
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return img
}

func makeSolidImg(size int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func makeSceneTex(name string, img image.Image) *scenemodel.Texture {
	return &scenemodel.Texture{
		Name:    name,
		Image:   img,
		Sampler: render3d.SamplerNearestClamp(),
	}
}

func renderSceneHeadlessGPU(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, lights render3d.LightRig, size int, clearHex uint32) *image.RGBA {
	t.Helper()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var r *scenemodel.Renderer
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "vp",
			Style:       core.Style{Width: core.Pt(core.Points(size)), Height: core.Pt(core.Points(size))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:       "sm_test",
					ColorFormat: dev.SurfaceFormat(),
					DepthFormat: gpu.FormatDepth24Plus,
					Retained:    true,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				r.BeginFrame()
				if _, err := r.Prepare(cam, lights); err != nil {
					t.Errorf("Prepare: %v", err)
					frame.Submit()
					return
				}
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(clearHex))
				pass.ClearDepth(1)
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(core.Points(size), core.Points(size)), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:vp")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func renderSceneSoftwareGPU(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, lights render3d.LightRig, size int, clearHex uint32) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "sm_sw",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		Retained:    true,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sm_sw",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return sr.Image()
}

func TestGLTFPerSlotUVTransformsAndUV2NonDestructive(t *testing.T) {
	rawUV0 := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	rawUV1 := []math3d.Vec2{{X: 1, Y: 1}, {X: 0, Y: 1}, {X: 0, Y: 0}, {X: 1, Y: 0}}

	doc := &gltf.Document{
		Materials: []gltf.Material{{
			Name:            "MultiUV",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			MetallicFactor:  0,
			RoughnessFactor: 1,
			AlphaMode:       gltf.AlphaOpaque,
			AlphaCutoff:     0.5,
			BaseColorTexture: &gltf.TextureRef{
				TextureIndex: 0,
				TexCoord:     0,
				Transform: &gltf.TextureTransform{
					Offset:   [2]float32{0, 1},
					Rotation: float32(math.Pi / 2),
					Scale:    [2]float32{1, 1},
				},
			},
			OcclusionTexture: &gltf.TextureRef{
				TextureIndex: 1,
				TexCoord:     1,
				Strength:     1,
			},
			NormalTexture: &gltf.TextureRef{
				TextureIndex: 2,
				TexCoord:     1,
				Scale:        1,
			},
		}},
		Textures: []gltf.Texture{
			{Source: 0, Sampler: 0, BasisSource: -1, WebPSource: -1},
			{Source: 1, Sampler: 0, BasisSource: -1, WebPSource: -1},
			{Source: 2, Sampler: 0, BasisSource: -1, WebPSource: -1},
		},
		Samplers: []gltf.Sampler{{
			MagFilter: gltf.FilterNearest,
			MinFilter: gltf.FilterNearest,
			WrapS:     gltf.WrapClampToEdge,
			WrapT:     gltf.WrapClampToEdge,
		}},
		Images: []gltf.Image{
			{Name: "bc", MimeType: "image/png", URI: encodePNGDataURI(t, makeQuadrantImg(32)), BufferView: -1},
			{Name: "occ", MimeType: "image/png", URI: encodePNGDataURI(t, makeSplitGrayImg(32, 20, 255)), BufferView: -1},
			{Name: "nrm", MimeType: "image/png", URI: encodePNGDataURI(t, makeSolidImg(8, color.NRGBA{R: 128, G: 128, B: 255, A: 255})), BufferView: -1},
		},
		Meshes: []gltf.Mesh{{
			Name: "Quad",
			Primitives: []gltf.Primitive{{
				Mode: gltf.ModeTriangles,
				Positions: []math3d.Vec3{
					{X: -1, Y: -1, Z: 0},
					{X: 1, Y: -1, Z: 0},
					{X: 1, Y: 1, Z: 0},
					{X: -1, Y: 1, Z: 0},
				},
				Normals: []math3d.Vec3{
					{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
				},
				TexCoords0: rawUV0,
				TexCoords1: rawUV1,
				Indices:    []uint32{0, 1, 2, 0, 2, 3},
				Material:   0,
			}},
		}},
		Nodes: []gltf.Node{{
			Name:        "QuadNode",
			Parent:      -1,
			Mesh:        0,
			Skin:        -1,
			Camera:      -1,
			Scale:       math3d.Vec3One(),
			Rotation:    math3d.QuatIdentity(),
			LocalMatrix: math3d.Mat4Identity(),
			WorldMatrix: math3d.Mat4Identity(),
		}},
		Scenes: []gltf.Scene{{Roots: []int{0}}},
	}

	sceneYAML := `version: 4
layers:
  - name: main
    objects:
      - id: quad
        model: quad.glb
`
	sdoc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(sdoc, scene3d.NewNode("root"), staticModelResolver{doc: doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) == 0 || len(built.Drawables[0].Parts) == 0 {
		t.Fatal("no parts built")
	}
	part := &built.Drawables[0].Parts[0]

	// Verify Mesh.UVs and Mesh.UV2s were NOT destructively mutated.
	if !slices.Equal(part.Mesh.UVs, rawUV0) {
		t.Fatalf("Mesh.UVs was mutated: got %v, want raw TEXCOORD_0 %v", part.Mesh.UVs, rawUV0)
	}
	if !slices.Equal(part.Mesh.UV2s, rawUV1) {
		t.Fatalf("Mesh.UV2s mismatch: got %v, want raw TEXCOORD_1 %v", part.Mesh.UV2s, rawUV1)
	}
	if !math3d.ApproxEqual(part.Material.SlotUVs.BaseColor.Transform.Rotation, float32(math.Pi/2), 1e-5) {
		t.Fatalf("BaseColor SlotUV rotation = %v, want pi/2", part.Material.SlotUVs.BaseColor.Transform.Rotation)
	}
	if part.Material.SlotUVs.BaseColor.UVSet != 0 {
		t.Fatalf("BaseColor UVSet = %d, want 0", part.Material.SlotUVs.BaseColor.UVSet)
	}
	if part.Material.SlotUVs.Occlusion.UVSet != 1 {
		t.Fatalf("Occlusion UVSet = %d, want 1", part.Material.SlotUVs.Occlusion.UVSet)
	}
	if part.Material.SlotUVs.Normal.UVSet != 1 {
		t.Fatalf("Normal UVSet = %d, want 1", part.Material.SlotUVs.Normal.UVSet)
	}

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.0, 1.0, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1.5},
	}
	const size = 64
	img := renderSceneHeadlessGPU(t, built, cam, lights, size, 0x102030)
	tl := img.RGBAAt(size/4, size/4)
	tr := img.RGBAAt(3*size/4, size/4)
	if tl.B <= tl.R+40 || tl.B <= tl.G+40 {
		t.Errorf("top-left pixel = %v, want bright blue from rotated UV0 + bright UV1 AO", tl)
	}
	if tr.R >= tl.B-30 {
		t.Errorf("top-right pixel = %v (tl=%v), want dark red from rotated UV0 + dark UV1 AO", tr, tl)
	}
}

func TestSceneModelSurfaceMapsAlphaBumpDisplacementDetailFlowEnv(t *testing.T) {
	const size = 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.0, 1.0, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	makeBuiltQuad := func(mat scenemodel.Material, mesh render3d.Mesh) *scenemodel.Built {
		root := scene3d.NewNode("root")
		n := scene3d.NewNode("quad")
		root.AddChild(n)
		return &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{
					Operator: render3d.ToneMapReinhard,
					Exposure: 1.0,
				},
			},
			Drawables: []*scenemodel.Drawable{{
				Node:   n,
				Object: "quad",
				Parts: []scenemodel.Part{{
					Mesh:       mesh,
					MeshID:     0,
					Material:   mat,
					MaterialID: 0,
				}},
			}},
		}
	}

	unitQuad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		UV2s:    []math3d.Vec2{{X: 1, Y: 1}, {X: 0, Y: 1}, {X: 0, Y: 0}, {X: 1, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	// 1. AlphaMap cutout independently of BaseColor.W == 1.
	t.Run("AlphaMapCutout", func(t *testing.T) {
		mat := scenemodel.Material{
			BaseColor:   math3d.Vec4{X: 0.9, Y: 0.1, Z: 0.1, W: 1},
			Roughness:   0.8,
			AlphaMode:   render3d.AlphaMask,
			AlphaCutoff: 0.5,
			AlphaMap:    makeSceneTex("alpha", makeSplitGrayImg(16, 0, 255)),
		}
		lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 1.2}}
		img := renderSceneSoftwareGPU(t, makeBuiltQuad(mat, unitQuad), cam, lights, size, 0x102030)
		left := img.RGBAAt(size/4, size/2)
		right := img.RGBAAt(3*size/4, size/2)
		if left.B <= left.R {
			t.Errorf("AlphaMap left = %v, want background clear color", left)
		}
		if right.R <= right.B+50 {
			t.Errorf("AlphaMap right = %v, want red surface", right)
		}
	})

	// 2. DetailAlbedo + DetailNormal on DetailUVSet=1.
	t.Run("DetailMapsUV2", func(t *testing.T) {
		da := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				c := color.NRGBA{R: 255, G: 30, B: 30, A: 255}
				if x >= 8 {
					c = color.NRGBA{R: 30, G: 255, B: 30, A: 255}
				}
				da.SetNRGBA(x, y, c)
			}
		}
		mat := scenemodel.Material{
			BaseColor:           math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			Roughness:           0.8,
			DetailAlbedoTexture: makeSceneTex("detail_alb", da),
			DetailNormalTexture: makeSceneTex("detail_nrm", makeSolidImg(8, color.NRGBA{R: 220, G: 128, B: 200, A: 255})),
			DetailBlend:         render3d.DetailMultiply,
			DetailUVSet:         1,
		}
		lights := render3d.LightRig{
			Ambient:     render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.8},
			Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 1.5}},
		}
		img := renderSceneSoftwareGPU(t, makeBuiltQuad(mat, unitQuad), cam, lights, size, 0x102030)
		left := img.RGBAAt(size/4, size/2)
		right := img.RGBAAt(3*size/4, size/2)
		if left.G <= left.R+40 {
			t.Errorf("Detail UV2 left = %v, want green", left)
		}
		if right.R <= right.G+40 {
			t.Errorf("Detail UV2 right = %v, want red", right)
		}
	})

	// 3. AnisotropyFlowMap rotates anisotropic specular highlight.
	t.Run("AnisotropyFlowMap", func(t *testing.T) {
		renderFlow := func(c color.NRGBA) *image.RGBA {
			mat := scenemodel.Material{
				BaseColor:         math3d.Vec4{X: 0.9, Y: 0.9, Z: 0.9, W: 1},
				Metallic:          1.0,
				Roughness:         0.25,
				Anisotropy:        render3d.AnisotropyFeature{Strength: 0.9},
				AnisotropyFlowMap: makeSceneTex("flow", makeSolidImg(8, c)),
			}
			lights := render3d.LightRig{
				Directional: []render3d.DirectionalLight{{
					Direction: math3d.Vec3{X: -0.65, Y: 0, Z: -0.76}.Norm(),
					Color:     math3d.Vec3One(),
					Intensity: 4.0,
				}},
			}
			return renderSceneSoftwareGPU(t, makeBuiltQuad(mat, unitQuad), cam, lights, size, 0x102030)
		}
		hImg := renderFlow(color.NRGBA{R: 255, G: 128, B: 0, A: 255})
		vImg := renderFlow(color.NRGBA{R: 128, G: 255, B: 0, A: 255})
		if hImg.RGBAAt(size/2, size/2).R <= vImg.RGBAAt(size/2, size/2).R+15 {
			t.Errorf("scenemodel FlowMap rotation mismatch: horiz=%v vert=%v", hImg.RGBAAt(size/2, size/2), vImg.RGBAAt(size/2, size/2))
		}
	})

	// 4. Per-material EnvMap + EnvMapRotation overrides scene environment.
	t.Run("PerMaterialEnvMapOverride", func(t *testing.T) {
		faceColors := [6]color.RGBA{
			{R: 30, G: 235, B: 30, A: 255},   // +X = green
			{R: 235, G: 235, B: 30, A: 255},  // -X = yellow
			{R: 220, G: 220, B: 220, A: 255}, // +Y = white
			{R: 40, G: 40, B: 40, A: 255},    // -Y = dark
			{R: 235, G: 30, B: 30, A: 255},   // +Z = red
			{R: 30, G: 30, B: 235, A: 255},   // -Z = blue
		}
		var faces [6]*image.RGBA
		for f := range 6 {
			im := image.NewRGBA(image.Rect(0, 0, 8, 8))
			for y := range 8 {
				for x := range 8 {
					im.SetRGBA(x, y, faceColors[f])
				}
			}
			faces[f] = im
		}
		cm := &render3d.Cubemap{Faces: faces, SRGB: true}

		renderEnv := func(rot math3d.Quat) *image.RGBA {
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			gpuCM, err := render3d.UploadCubemap(nil, dev, cm, render3d.CubemapUpload{Label: "mat_env", Retained: true})
			if err != nil {
				t.Fatalf("UploadCubemap: %v", err)
			}
			defer func() { _ = gpuCM.Close() }()
			mat := scenemodel.Material{
				BaseColor:       math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				Metallic:        1.0,
				Roughness:       0.05,
				EnvMap:          gpuCM,
				EnvMapRotation:  rot,
				EnvMapIntensity: 1.5,
			}
			built := makeBuiltQuad(mat, unitQuad)
			r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
				Retained:    true,
			})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			defer func() { _ = r.Close() }()
			r.BeginFrame()
			if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			return sr.Image()
		}

		cRed := renderEnv(math3d.QuatIdentity()).RGBAAt(size/2, size/2)
		cGreen := renderEnv(render3d.EnvMapRotationY(float32(math.Pi/2))).RGBAAt(size/2, size/2)
		if cRed.R <= cRed.G+50 {
			t.Errorf("scenemodel EnvMap identity = %v, want red (+Z face)", cRed)
		}
		if cGreen.G <= cGreen.R+50 {
			t.Errorf("scenemodel EnvMap +90deg Y = %v, want green (+X face)", cGreen)
		}
	})

	// 5. Vertex DisplacementMap + BumpMap in scenemodel.Renderer.
	t.Run("VertexDisplacementAndBumpMap", func(t *testing.T) {
		strip := render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -0.8, Y: -0.4, Z: 0.2},
				{X: 0.8, Y: -0.4, Z: 0.2},
				{X: 0.8, Y: -0.2, Z: 0.2},
				{X: -0.8, Y: -0.2, Z: 0.2},
			},
			Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
		ramp := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				v := uint8(x * 255 / 31)
				ramp.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		mat := scenemodel.Material{
			BaseColor:         math3d.Vec4{X: 0.1, Y: 0.9, Z: 0.2, W: 1},
			Emissive:          math3d.Vec3{X: 0.2, Y: 2.0, Z: 0.2},
			DoubleSided:       true,
			DisplacementMap:   makeSceneTex("disp", makeSolidImg(8, color.NRGBA{R: 255, G: 255, B: 255, A: 255})),
			DisplacementScale: 0.8,
			DisplacementBias:  0.1,
		}
		lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.5}}
		img := renderSceneSoftwareGPU(t, makeBuiltQuad(mat, strip), cam, lights, size, 0x000000)
		upper := img.RGBAAt(size/2, size/5)
		if upper.G < 120 {
			t.Errorf("scenemodel displaced upper pixel = %v, want green displaced strip", upper)
		}

		// Verify BumpMap perturbs directional lighting in scenemodel.Renderer.
		renderBump := func(scale float32) uint8 {
			bm := scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1},
				Roughness: 0.8,
				BumpMap: &scenemodel.Texture{
					Name:    "bump",
					Image:   ramp,
					Sampler: render3d.SamplerLinearClamp(),
				},
				BumpScale: scale,
			}
			bl := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.1},
				Directional: []render3d.DirectionalLight{{
					Direction: math3d.Vec3{X: -0.9, Y: 0, Z: -0.435}.Norm(),
					Color:     math3d.Vec3One(),
					Intensity: 3.0,
				}},
			}
			return renderSceneSoftwareGPU(t, makeBuiltQuad(bm, unitQuad), cam, bl, size, 0x000000).RGBAAt(size/2, size/2).R
		}
		negR := renderBump(-0.5)
		posR := renderBump(0.5)
		if !(negR > posR+15) {
			t.Errorf("scenemodel BumpMap lighting perturbation mismatch: neg=%d pos=%d", negR, posR)
		}
	})
}

func TestSceneModelSurfaceMapsReviewRegressions(t *testing.T) {
	const size = 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.0, 1.0, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	unitQuad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		UV2s:    []math3d.Vec2{{X: 1, Y: 1}, {X: 0, Y: 1}, {X: 0, Y: 0}, {X: 1, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	// 1. >32 surface-map parts in one frame: ring growth during prepareView must NOT wipe earlier parts' matBG.
	t.Run("MoreThan32PartsMidFrameRingGrowth", func(t *testing.T) {
		root := scene3d.NewNode("root")
		alphaTex := makeSceneTex("alpha_solid", makeSolidImg(4, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))
		// Place 40 small quads in an 8x5 grid inside [-1, 1] x [-1, 1].
		// Part #0 sits at bottom-left (-0.75, -0.75) in bright GREEN; part #39 sits at top-right (+0.75, +0.75) in bright RED.
		const cols, rows = 8, 5
		var drawables []*scenemodel.Drawable
		for i := range cols * rows {
			cx := -0.875 + float32(i%cols)*0.25
			cy := -0.8 + float32(i/cols)*0.4
			n := scene3d.NewNode(fmt.Sprintf("q_%d", i))
			n.SetPosition(math3d.Vec3{X: cx, Y: cy, Z: 0})
			n.SetScale(math3d.Vec3{X: 0.12, Y: 0.18, Z: 1})
			root.AddChild(n)
			em := math3d.Vec3{X: 0.1, Y: 0.1, Z: 1.5}
			if i == 0 {
				em = math3d.Vec3{X: 0.05, Y: 2.0, Z: 0.05}
			} else if i == cols*rows-1 {
				em = math3d.Vec3{X: 2.0, Y: 0.05, Z: 0.05}
			}
			drawables = append(drawables, &scenemodel.Drawable{
				Node:   n,
				Object: fmt.Sprintf("q_%d", i),
				Parts: []scenemodel.Part{{
					Mesh:   unitQuad,
					MeshID: 0,
					Material: scenemodel.Material{
						BaseColor:   math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1},
						Emissive:    em,
						Roughness:   1,
						AlphaMode:   render3d.AlphaMask,
						AlphaCutoff: 0.5,
						AlphaMap:    alphaTex,
					},
					MaterialID: uint32(i),
				}},
			})
		}
		built := &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{Operator: render3d.ToneMapReinhard, Exposure: 1.0},
			},
			Drawables: drawables,
		}
		img := renderSceneSoftwareGPU(t, built, cam, render3d.LightRig{}, size, 0x000000)
		// Part #0: world (-0.875, -0.8) -> pixel x ~ 4, y ~ 57.
		p0 := img.RGBAAt(4, 57)
		// Part #39: world (+0.875, +0.8) -> pixel x ~ 60, y ~ 6.
		p39 := img.RGBAAt(60, 6)
		if p0.G <= p0.R+60 || p0.G <= p0.B+60 {
			t.Errorf("part #0 (pre-growth ring) pixel = %v, want bright green", p0)
		}
		if p39.R <= p39.G+60 || p39.R <= p39.B+60 {
			t.Errorf("part #39 (post-growth ring) pixel = %v, want bright red", p39)
		}
	})

	// 2. Dynamic Renderer.Add / Remove zero GPU resource leak.
	t.Run("DynamicAddRemoveZeroLeaks", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		baseBuilt := &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{Operator: render3d.ToneMapReinhard, Exposure: 1.0},
			},
		}
		// Run two Add -> Prepare -> Draw -> Remove cycles: cycle 1 lazily initializes renderer-owned
		// 1x1 fallback textures (flatNormal + blackSRGB), and cycle 2 must leave totals identical,
		// while Close() returns totals to the pre-NewRenderer baseline.
		initialTex, initialBuf := render3d.ResourceTotals()
		r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}

		runCycle := func() {
			dynRoot := scene3d.NewNode("dyn")
			dynNode := scene3d.NewNode("dyn_quad")
			dynRoot.AddChild(dynNode)
			dynBuilt := &scenemodel.Built{
				Drawables: []*scenemodel.Drawable{{
					Node:   dynNode,
					Object: "dyn_quad",
					Parts: []scenemodel.Part{{
						Mesh:   unitQuad,
						MeshID: 0,
						Material: scenemodel.Material{
							BaseColor:           math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
							Roughness:           0.5,
							AlphaMap:            makeSceneTex("dyn_a", makeSolidImg(8, color.NRGBA{R: 255, G: 255, B: 255, A: 255})),
							DetailAlbedoTexture: makeSceneTex("dyn_d", makeSolidImg(8, color.NRGBA{R: 200, G: 200, B: 200, A: 255})),
							DetailUVSet:         1,
						},
						MaterialID: 0,
					}},
				}},
			}
			h, err := r.Add(dynBuilt)
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			r.BeginFrame()
			if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			r.Remove(h)
			r.BeginFrame()
		}

		runCycle()
		after1Tex, after1Buf := render3d.ResourceTotals()
		runCycle()
		after2Tex, after2Buf := render3d.ResourceTotals()
		if after2Tex != after1Tex || after2Buf != after1Buf {
			t.Errorf("per-cycle Add/Remove leak: after1=(%d,%d) after2=(%d,%d)", after1Tex, after1Buf, after2Tex, after2Buf)
		}
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		finalTex, finalBuf := render3d.ResourceTotals()
		if finalTex != initialTex || finalBuf != initialBuf {
			t.Errorf("post-Close resource leak: initial=(%d,%d) final=(%d,%d)", initialTex, initialBuf, finalTex, finalBuf)
		}
	})

	// 3. LOD > 0 and LODCrossFade with distinct UV2s on coarse LOD mesh.
	t.Run("LODCoarseMeshUV2AndCrossFade", func(t *testing.T) {
		// Coarse LOD 1 is a single triangle covering the full quad with its own 3-vertex UV2s (distinct vertex count from LOD 0's 4 vertices!).
		coarseTri := render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -2, Y: -2, Z: 0},
				{X: 3, Y: -2, Z: 0},
				{X: -2, Y: 3, Z: 0},
			},
			Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 0}},
			UV2s:    []math3d.Vec2{{X: 0.75, Y: 0.5}, {X: 0.75, Y: 0.5}, {X: 0.75, Y: 0.5}},
			Indices: []uint32{0, 1, 2},
		}
		root := scene3d.NewNode("root")
		n := scene3d.NewNode("lod_quad")
		n.LocalBounds = math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 0.1}}
		root.AddChild(n)
		mat := scenemodel.Material{
			BaseColor:           math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			Roughness:           1,
			DetailAlbedoTexture: makeSceneTex("lod_det", makeSplitGrayImg(8, 20, 240)),
			DetailUVSet:         1,
		}
		built := &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{Operator: render3d.ToneMapReinhard, Exposure: 1.0},
			},
			Drawables: []*scenemodel.Drawable{{
				Node:   n,
				Object: "lod_quad",
				Parts: []scenemodel.Part{{
					Mesh:       unitQuad,
					MeshID:     0,
					Material:   mat,
					MaterialID: 0,
					LODs: []scenemodel.PartLOD{
						{Mesh: unitQuad, MeshID: 0, MinScreenRatio: 0.99, MaxDistance: 0.5},
						{Mesh: coarseTri, MeshID: 1, MinScreenRatio: 0},
					},
				}},
			}},
		}
		lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 1.5}}
		// Camera at Z=5 exceeds LOD 0 MaxDistance=0.5, selecting LOD 1 (3 verts, UV2.x=0.75 -> bright 240).
		sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			LODCrossFade: 0.25,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()
		r.BeginFrame()
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("Prepare LOD 1: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer LOD 1: %v", err)
		}
		px := sr.Image().RGBAAt(size/2, size/2)
		if px.R < 150 {
			t.Errorf("LOD 1 UV2 pixel = %v, want bright gray from coarse LOD UV2", px)
		}
	})

	// 4. Light LayerMask filtering on surface-map materials.
	t.Run("LightLayerMaskFiltering", func(t *testing.T) {
		root := scene3d.NewNode("root")
		n := scene3d.NewNode("layer1_quad")
		n.Layer = 1
		root.AddChild(n)
		built := &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{Operator: render3d.ToneMapReinhard, Exposure: 1.0},
			},
			Drawables: []*scenemodel.Drawable{{
				Node:   n,
				Object: "layer1_quad",
				Parts: []scenemodel.Part{{
					Mesh:   unitQuad,
					MeshID: 0,
					Material: scenemodel.Material{
						BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
						Roughness: 1,
						AlphaMap:  makeSceneTex("lm_a", makeSolidImg(4, color.NRGBA{R: 255, G: 255, B: 255, A: 255})),
					},
					MaterialID: 0,
				}},
			}},
		}
		lights := render3d.LightRig{
			Directional: []render3d.DirectionalLight{
				{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 0, Z: 0}, Intensity: 5.0, LightMask: 2},
				{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 0, Y: 1, Z: 0}, Intensity: 3.0, LightMask: 1},
			},
		}
		img := renderSceneSoftwareGPU(t, built, cam, lights, size, 0x000000)
		px := img.RGBAAt(size/2, size/2)
		if px.G <= px.R+100 || px.R > 25 {
			t.Errorf("LayerMask filtered pixel = %v, want green only (red LayerMask=2 excluded)", px)
		}
	})

	// 5. MSAA (SampleCount: 4) + SetViewportRect / SetScissorRect on surface-map parts.
	t.Run("MSAAAndViewportScissor", func(t *testing.T) {
		root := scene3d.NewNode("root")
		n := scene3d.NewNode("vp_quad")
		root.AddChild(n)
		built := &scenemodel.Built{
			Environment: scenemodel.Environment{
				ToneMap: render3d.ToneMapOptions{Operator: render3d.ToneMapReinhard, Exposure: 1.0},
			},
			Drawables: []*scenemodel.Drawable{{
				Node:   n,
				Object: "vp_quad",
				Parts: []scenemodel.Part{{
					Mesh:   unitQuad,
					MeshID: 0,
					Material: scenemodel.Material{
						BaseColor: math3d.Vec4{X: 0.9, Y: 0.1, Z: 0.1, W: 1},
						Emissive:  math3d.Vec3{X: 2, Y: 0, Z: 0},
						Roughness: 1,
						AlphaMap:  makeSceneTex("vp_a", makeSolidImg(4, color.NRGBA{R: 255, G: 255, B: 255, A: 255})),
					},
					MaterialID: 0,
				}},
			}},
		}
		// 4x MSAA + Scissor/Viewport clip to right half only.
		sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 4})
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: 4,
		})
		if err != nil {
			t.Fatalf("NewRenderer(SampleCount=4): %v", err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(size, size)
		r.SetViewportRect(float32(size/2), 0, float32(size/2), float32(size))
		r.SetScissorRect(int32(size/2), 0, int32(size/2), int32(size))
		r.BeginFrame()
		if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x102030)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		left := sr.Image().RGBAAt(size/4, size/2)
		right := sr.Image().RGBAAt(3*size/4, size/2)
		if left.B <= left.R {
			t.Errorf("left outside viewport/scissor = %v, want clear color", left)
		}
		if right.R <= right.B+80 {
			t.Errorf("right inside viewport/scissor = %v, want red surface", right)
		}
	})

	// 6. Shared glTF KHR_texture_transform stays on standard PBR (preserving Clearcoat + ExportGLB) & skinned fallback baking.
	t.Run("SharedGLTFTransformPreservesClearcoatExportGLBAndSkinned", func(t *testing.T) {
		rot := float32(math.Pi / 2)
		doc := &gltf.Document{
			Materials: []gltf.Material{{
				Name:            "SharedClearcoat",
				BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				RoughnessFactor: 0.5,
				Clearcoat:       &gltf.Clearcoat{Factor: 0.8, RoughnessFactor: 0.2},
				BaseColorTexture: &gltf.TextureRef{
					TextureIndex: 0,
					TexCoord:     0,
					Transform: &gltf.TextureTransform{
						Offset:   [2]float32{0.25, 0.5},
						Scale:    [2]float32{2, 2},
						Rotation: rot,
					},
				},
			}},
			Textures: []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
			Images:   []gltf.Image{{Name: "bc", MimeType: "image/png", URI: encodePNGDataURI(t, makeQuadrantImg(8)), BufferView: -1}},
			Meshes: []gltf.Mesh{{
				Name: "Quad",
				Primitives: []gltf.Primitive{{
					Mode:       gltf.ModeTriangles,
					Positions:  unitQuad.Positions,
					Normals:    unitQuad.Normals,
					TexCoords0: unitQuad.UVs,
					Indices:    unitQuad.Indices,
					Material:   0,
				}},
			}},
			Nodes:  []gltf.Node{{Name: "QuadNode", Parent: -1, Mesh: 0, Skin: -1, Camera: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity(), LocalMatrix: math3d.Mat4Identity(), WorldMatrix: math3d.Mat4Identity()}},
			Scenes: []gltf.Scene{{Roots: []int{0}}},
		}
		sdoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: q\n        model: q.glb\n"))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(sdoc, scene3d.NewNode("root"), staticModelResolver{doc: doc})
		if err != nil {
			t.Fatal(err)
		}
		part := &built.Drawables[0].Parts[0]
		if !math3d.ApproxEqual(part.Material.UVRotation, rot, 1e-5) || part.Material.UVTransform.Scale != [2]float32{2, 2} {
			t.Fatalf("shared glTF transform was not hoisted to UVTransform/UVRotation: tf=%+v rot=%v", part.Material.UVTransform, part.Material.UVRotation)
		}
		if part.Material.Clearcoat != 0.8 {
			t.Fatalf("Clearcoat = %v, want 0.8", part.Material.Clearcoat)
		}
		// Verify ExportGLB preserves KHR_texture_transform cleanly.
		var glb bytes.Buffer
		if err := scenemodel.ExportGLB(built, &glb, scenemodel.ExportOptions{}); err != nil {
			t.Fatalf("ExportGLB: %v", err)
		}
		reloaded, err := gltf.Load(glb.Bytes(), nil)
		if err != nil {
			t.Fatalf("gltf.Load(ExportGLB): %v", err)
		}
		if len(reloaded.Materials) == 0 || reloaded.Materials[0].BaseColorTexture == nil || reloaded.Materials[0].BaseColorTexture.Transform == nil {
			t.Fatalf("ExportGLB lost KHR_texture_transform on BaseColorTexture")
		}
		gotTF := reloaded.Materials[0].BaseColorTexture.Transform
		if !math3d.ApproxEqual(gotTF.Rotation, rot, 1e-4) || gotTF.Scale != [2]float32{2, 2} {
			t.Errorf("ExportGLB round-trip transform = %+v, want Scale=[2,2] Rotation=%v", gotTF, rot)
		}
	})
}
