package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPass8_PrepareSceneDirtySkipAndInvalidation(t *testing.T) {
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	root := scene3d.NewNode("root")
	n := scene3d.NewNode("card")
	n.SetLocal(math3d.Transform{Pos: math3d.Vec3{Z: -3}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	root.AddChild(n)

	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"default": root},
			Objects: map[string]*scene3d.Node{"card": n},
		},
		Environment: Environment{
			IBLIntensity: 1.0,
			ToneMap:      render3d.DefaultToneMapOptions(),
		},
		Meshes:    1,
		Materials: 1,
		Drawables: []*Drawable{{
			Object: "card",
			Node:   n,
			Parts: []Part{{
				Mesh:       quad,
				MeshID:     0,
				MaterialID: 0,
				Material: Material{
					BaseColor: math3d.Vec4{X: 0.9, Y: 0.1, Z: 0.1, W: 1},
					Roughness: 0.5,
					Unlit:     true,
				},
			}},
		}},
	}

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	defer sr.Close()

	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(32, 32)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Z: -3}, math3d.Vec3Up())

	renderCenter := func() [4]byte {
		t.Helper()
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		img := sr.Image()
		i := img.PixOffset(16, 16)
		return [4]byte{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}
	}

	// Frame 1 & Frame 2 (steady state): must render identical red center pixel.
	px1 := renderCenter()
	px2 := renderCenter()
	if px1 != px2 {
		t.Fatalf("steady state pixel mismatch: frame1=%v frame2=%v", px1, px2)
	}
	if px1[0] <= px1[2] {
		t.Fatalf("expected red pixel on initial frame, got %v", px1)
	}

	// Mutate Material.BaseColor to blue -> dirty check must detect and upload.
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.9, W: 1}
	px3 := renderCenter()
	if px3[2] <= px3[0] {
		t.Fatalf("expected blue pixel after material BaseColor edit, got %v", px3)
	}

	// Mutate node transform to move card off-screen -> dirty check must detect and upload.
	n.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 10, Z: -3}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	px4 := renderCenter()
	if px4 == px3 {
		t.Fatalf("expected center pixel to change after moving card off-screen, still %v", px4)
	}

	// Move back and mutate environment rotation -> defaultProbeSeq must advance.
	n.SetLocal(math3d.Transform{Pos: math3d.Vec3{Z: -3}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	seqBefore := r.defaultProbeSeq
	r.SetEnvironmentRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.7))
	px5 := renderCenter()
	if px5[2] <= px5[0] {
		t.Fatalf("expected blue pixel after moving card back, got %v", px5)
	}
	if r.defaultProbeSeq == seqBefore {
		t.Fatalf("expected defaultProbeSeq to advance after EnvironmentRotation change (stayed %d)", seqBefore)
	}
}

func TestPass8_DownscaleRGBA8MultiStepParity(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 192))
	for y := range 192 {
		for x := range 256 {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*3 + y) & 0xff),
				G: uint8((y*5 + x) & 0xff),
				B: uint8(((x ^ y) * 7) & 0xff),
				A: uint8(128 + ((x + y) & 0x7f)),
			})
		}
	}
	var jpgBuf, pngBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	encJPG, err := render3d.NewEncodedImage(jpgBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	encPNG, err := render3d.NewEncodedImage(pngBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		img    image.Image
		maxDim int
		wantW  int
		wantH  int
		srgb   bool
	}{
		{"nrgba_2step_srgb", img, 64, 64, 48, true},
		{"nrgba_2step_linear", img, 64, 64, 48, false},
		{"nrgba_odd_srgb", img, 100, 100, 75, true},
		{"jpg_2step_srgb", encJPG, 64, 64, 48, true},
		{"png_odd_linear", encPNG, 96, 96, 72, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeRGBA8MaybeDownscale(tc.img, tc.maxDim, tc.srgb)
			if err != nil {
				t.Fatal(err)
			}
			if got.Width != tc.wantW || got.Height != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d", got.Width, got.Height, tc.wantW, tc.wantH)
			}
			if len(got.Pixels) != tc.wantW*tc.wantH*4 {
				t.Fatalf("pixel len = %d, want %d", len(got.Pixels), tc.wantW*tc.wantH*4)
			}
			refPB, err := render3d.PixelBufferFromImageRGBA8(tc.img)
			if err != nil {
				t.Fatal(err)
			}
			want := downscaleRGBA8(refPB, tc.maxDim, tc.srgb)
			if !bytes.Equal(got.Pixels, want.Pixels) {
				t.Fatalf("%s pixels diverged from reference downscaleRGBA8", tc.name)
			}
		})
	}
}

func TestPass8_RecordShadowsFrustumCullingParity(t *testing.T) {
	box := pass8BoxMesh(1, 1, 1)
	floor := pass8BoxMesh(20, 0.2, 20)
	root := scene3d.NewNode("root")
	sunNode := scene3d.NewNode("sun")
	sunNode.SetLocal(math3d.Transform{
		Pos:   math3d.Vec3{Y: 10},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -math.Pi/3),
		Scale: math3d.Vec3One(),
	})
	root.AddChild(sunNode)

	floorNode := scene3d.NewNode("floor")
	floorNode.SetLocal(math3d.Transform{Pos: math3d.Vec3{Y: -0.1}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	root.AddChild(floorNode)

	nearCaster := scene3d.NewNode("near")
	nearCaster.SetLocal(math3d.Transform{Pos: math3d.Vec3{Y: 1.0}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	root.AddChild(nearCaster)

	farCaster := scene3d.NewNode("far")
	farCaster.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 500, Y: 1.0, Z: -500}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	root.AddChild(farCaster)

	sunInt := float32(2.0)
	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"default": root},
			Objects: map[string]*scene3d.Node{"floor": floorNode, "near": nearCaster, "far": farCaster},
		},
		Environment: Environment{
			ToneMap: render3d.DefaultToneMapOptions(),
		},
		Meshes:    2,
		Materials: 1,
		Lights: []*Light{{
			Node: sunNode,
			Doc: sceneformat.LightDoc{
				Kind:      sceneformat.LightDirectional,
				Intensity: &sunInt,
				Shadows:   true,
				Shadow:    sceneformat.ShadowSettings{Cascades: 3},
			},
		}},
		Drawables: []*Drawable{
			{
				Object: "floor",
				Node:   floorNode,
				Parts:  []Part{{Mesh: floor, MeshID: 0, MaterialID: 0, Material: Material{BaseColor: math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1}, Roughness: 0.8}}},
			},
			{
				Object: "near",
				Node:   nearCaster,
				Parts:  []Part{{Mesh: box, MeshID: 1, MaterialID: 0, Material: Material{BaseColor: math3d.Vec4{X: 0.8, Y: 0.2, Z: 0.2, W: 1}, Roughness: 0.5}}},
			},
			{
				Object: "far",
				Node:   farCaster,
				Parts:  []Part{{Mesh: box, MeshID: 1, MaterialID: 0, Material: Material{BaseColor: math3d.Vec4{X: 0.2, Y: 0.8, Z: 0.2, W: 1}, Roughness: 0.5}}},
			},
		},
	}

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	defer sr.Close()

	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat:      gpu.FormatRGBA8Unorm,
		DepthFormat:      gpu.FormatDepth24Plus,
		ShadowResolution: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(32, 32)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6, Z: 8}, math3d.DegToRad(50), 1, 0.1, 80)
	cam.LookAt(math3d.Vec3{Y: 0.5}, math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}

	if !r.dirShadowActive || r.csm == nil {
		t.Fatal("expected active CSM shadows")
	}
	fc0 := newShadowFrustumCuller(r.csm.Frame().Cascades[0].LightViewProj)
	var nearIn, farIn bool
	for i := range r.items {
		pr := r.partRecordFor(r.items[i].ID)
		if pr == nil {
			continue
		}
		switch pr.drawable.Object {
		case "near":
			nearIn = fc0.intersectsItem(&r.items[i])
		case "far":
			farIn = fc0.intersectsItem(&r.items[i])
		}
	}
	if !nearIn {
		t.Fatal("expected near caster to intersect cascade 0 frustum")
	}
	if farIn {
		t.Fatal("expected far caster at (500,1,-500) to be culled from cascade 0 frustum")
	}

	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatal(err)
	}
}
