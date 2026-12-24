package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestOpticalTransmissiveShaderBudgetAndBridge(t *testing.T) {
	// Verify all transmissive WGSL shader variants (including lit decal variants) stay well within NSGo's 256 KiB WGSL source limit.
	const wgslBudget = 256 << 10
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			n := scenemodel.TransmissiveShaderByteSize(fallback, linear)
			if n <= 0 || n > wgslBudget {
				t.Errorf("transmissive shader (fallback=%v linear=%v) size = %d bytes, want in (0, %d]", fallback, linear, n, wgslBudget)
			}
			dn, err := scenemodel.TransmissiveDecalShaderByteSize(fallback, linear)
			if err != nil {
				t.Fatalf("TransmissiveDecalShaderByteSize(fallback=%v linear=%v): %v", fallback, linear, err)
			}
			if dn <= n || dn > wgslBudget {
				t.Errorf("transmissive decal shader (fallback=%v linear=%v) size = %d bytes, want in (%d, %d]", fallback, linear, dn, n, wgslBudget)
			}
		}
	}

	// Verify EncodeVolumeTransmissionParams sanitization.
	mInf := &scenemodel.Material{
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     1.5,
			AttenuationDistance: float32(math.Inf(1)),
			AttenuationColor:    math3d.Vec3{X: 0.2, Y: 0.8, Z: 0.3},
		},
	}
	thick, invDist, col := scenemodel.EncodeVolumeTransmissionParams(mInf)
	if thick != 1.5 || invDist != 0 || col != [3]float32{1, 1, 1} {
		t.Fatalf("infinite distance encode = (%v, %v, %v), want (1.5, 0, [1 1 1])", thick, invDist, col)
	}

	mFin := &scenemodel.Material{
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     2.0,
			AttenuationDistance: 0.5,
			AttenuationColor:    math3d.Vec3{X: 0.1, Y: 0.9, Z: 0.2},
		},
	}
	thick, invDist, col = scenemodel.EncodeVolumeTransmissionParams(mFin)
	if thick != 2.0 || !(math.Abs(float64(invDist-2.0)) <= 1e-6) || col != [3]float32{0.1, 0.9, 0.2} {
		t.Fatalf("finite distance encode = (%v, %v, %v), want (2, 2, [0.1 0.9 0.2])", thick, invDist, col)
	}

	// Verify MaterialVolumeToFeature sanitizes invalid AttenuationColor and IOR values.
	badVol := scenemodel.MaterialVolume{
		ThicknessFactor:     1.0,
		AttenuationDistance: 1.0,
		AttenuationColor:    math3d.Vec3{X: float32(math.NaN()), Y: -0.5, Z: 2.5},
	}
	sanVol := scenemodel.MaterialVolumeToFeature(badVol, 0.5)
	if sanVol == nil {
		t.Fatal("MaterialVolumeToFeature returned nil for non-zero volume")
	}
	if sanVol.AttenuationColor != [3]float32{0, 0, 1} || sanVol.IOR != render3d.DefaultMaterialIOR {
		t.Fatalf("sanitized VolumeFeature = %+v, want color=[0 0 1] IOR=%v", sanVol, render3d.DefaultMaterialIOR)
	}
	if sanVolNaN := scenemodel.MaterialVolumeToFeature(badVol, float32(math.NaN())); sanVolNaN.IOR != render3d.DefaultMaterialIOR {
		t.Fatalf("MaterialVolumeToFeature(NaN IOR) = %v, want %v", sanVolNaN.IOR, render3d.DefaultMaterialIOR)
	}

	// Verify OpticalMaterialFromScene bridging and field forwarding.
	spec := render3d.DefaultSpecularFeature()
	spec.SpecularFactor = 0.4
	irid := render3d.DefaultIridescenceFeature()
	irid.IridescenceFactor = 0.75
	disp := render3d.DispersionFeature{Dispersion: 2.0}
	r3dMat := scenemodel.OpticalMaterialFromScene(&scenemodel.Material{
		BaseColor:         math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:         0.1,
		NormalScale:       -0.75,
		OcclusionStrength: 0.65,
		AlphaHash:         true,
		Transmission:      0.9,
		IOR:               1.6,
		Volume:            mFin.Volume,
	}, &scenemodel.OpticalMaterialConfig{
		Specular:    &spec,
		Iridescence: &irid,
		Dispersion:  &disp,
	})
	if err := r3dMat.Validate(); err != nil {
		t.Fatalf("OpticalMaterialFromScene produced invalid render3d.Material: %v", err)
	}
	if r3dMat.NormalScale != -0.75 || r3dMat.OcclusionStrength != 0.65 || r3dMat.Features.AlphaHash == nil {
		t.Fatalf("OpticalMaterialFromScene did not forward NormalScale/OcclusionStrength/AlphaHash: %+v", r3dMat)
	}
	if r3dMat.Features.Volume == nil || r3dMat.Features.Specular == nil || r3dMat.Features.Iridescence == nil || r3dMat.Features.Dispersion == nil {
		t.Fatalf("OpticalMaterialFromScene missing expected optical features: %+v", r3dMat.Features)
	}
}

func renderSceneModelVolumeGlass(t *testing.T, mat scenemodel.Material, paneTiltRad float32, splitBackdrop bool) *image.RGBA {
	t.Helper()
	const size = 64

	root := scene3d.NewScene().Root()
	backNode := scene3d.NewNode("backdrop")
	paneNode := scene3d.NewNode("glass")
	root.AddChild(backNode)
	root.AddChild(paneNode)
	backNode.SetLocal(math3d.TransformIdentity())
	backNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -3, Y: -3, Z: -0.1}, Max: math3d.Vec3{X: 3, Y: 3, Z: 0.1}})
	paneNode.SetLocal(math3d.Transform{
		Pos:   math3d.Vec3{Z: 0.5},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3Up(), paneTiltRad),
		Scale: math3d.Vec3One(),
	})
	paneNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -2, Y: -2, Z: -0.5}, Max: math3d.Vec3{X: 2, Y: 2, Z: 0.5}})

	quadMesh := func(w, h float32) render3d.Mesh {
		hw, hh := w*0.5, h*0.5
		return render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -hw, Y: -hh, Z: 0},
				{X: hw, Y: -hh, Z: 0},
				{X: hw, Y: hh, Z: 0},
				{X: -hw, Y: hh, Z: 0},
			},
			Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
	}

	var backDrawables []*scenemodel.Drawable
	if splitBackdrop {
		splitImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				if x < 8 {
					splitImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
				} else {
					splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
				}
			}
		}
		backDrawables = append(backDrawables, &scenemodel.Drawable{
			Object: "backdrop",
			Node:   backNode,
			Parts: []scenemodel.Part{{
				Mesh:   quadMesh(6, 6),
				MeshID: 0,
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					BaseColorTexture: &scenemodel.Texture{
						Name:  "split-bg",
						Image: splitImg,
						Sampler: render3d.SamplerOptions{
							MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
							AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge,
						},
					},
					Unlit: true,
				},
				MaterialID: 0,
			}},
		})
	} else {
		backDrawables = append(backDrawables, &scenemodel.Drawable{
			Object: "backdrop",
			Node:   backNode,
			Parts: []scenemodel.Part{{
				Mesh:   quadMesh(6, 6),
				MeshID: 0,
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Unlit:     true,
				},
				MaterialID: 0,
			}},
		})
	}

	built := &scenemodel.Built{
		Environment: scenemodel.Environment{
			ToneMap: render3d.ToneMapOptions{
				Exposure: 1,
			},
		},
		Drawables: append(backDrawables, &scenemodel.Drawable{
			Object: "glass",
			Node:   paneNode,
			Parts: []scenemodel.Part{{
				Mesh:       quadMesh(3.2, 3.2),
				MeshID:     1,
				Material:   mat,
				MaterialID: 1,
			}},
		}),
	}

	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "volume-glass-test",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3.0}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetViewport(size, size)

	if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !r.HasTransmission() {
		t.Fatal("expected HasTransmission() == true for transmissive volume glass")
	}

	enc := dev.BeginEncoder()
	if err := r.RecordTransmissionBackground(enc, core.RGB(0x000000), nil); err != nil {
		t.Fatalf("RecordTransmissionBackground: %v", err)
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	r.DrawOpaque(pass)
	if err := r.DrawTransmissive(pass, nil); err != nil {
		t.Fatalf("DrawTransmissive: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return sr.Image()
}

func TestSceneModelVolumeBeerLambertAndRefractionGPU(t *testing.T) {
	// 1. Thin glass (no volume) vs Thick emerald glass vs Infinite attenuation distance.
	thin := scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:    0.05,
		Transmission: 1.0,
		IOR:          1.5,
	}
	thickEmerald := scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:    0.05,
		Transmission: 1.0,
		IOR:          1.5,
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     2.0,
			AttenuationDistance: 1.0,
			AttenuationColor:    math3d.Vec3{X: 0.15, Y: 0.9, Z: 0.25},
		},
	}
	infDist := scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:    0.05,
		Transmission: 1.0,
		IOR:          1.5,
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     2.0,
			AttenuationDistance: float32(math.Inf(1)),
			AttenuationColor:    math3d.Vec3{X: 0.15, Y: 0.9, Z: 0.25},
		},
	}

	thinImg := renderSceneModelVolumeGlass(t, thin, 0, false)
	thickImg := renderSceneModelVolumeGlass(t, thickEmerald, 0, false)
	infImg := renderSceneModelVolumeGlass(t, infDist, 0, false)

	thinPx := thinImg.RGBAAt(32, 32)
	thickPx := thickImg.RGBAAt(32, 32)
	infPx := infImg.RGBAAt(32, 32)

	if thinPx.R < 200 || thinPx.G < 200 || thinPx.B < 200 {
		t.Fatalf("thin glass should transmit white backdrop, got %v", thinPx)
	}
	if thickPx.G <= thickPx.R+90 || thickPx.G <= thickPx.B+60 {
		t.Errorf("thick emerald volume glass %v should strongly absorb red/blue while transmitting green", thickPx)
	}
	absDiff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	if absDiff(infPx.R, thinPx.R) > 2 || absDiff(infPx.G, thinPx.G) > 2 || absDiff(infPx.B, thinPx.B) > 2 {
		t.Errorf("infinite attenuationDistance pixel %v should match thin glass %v", infPx, thinPx)
	}

	// 2. ThicknessTexture green-channel modulation: left half G=0 (clear white), right half G=255 (deep emerald).
	thickImgTex := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			if x < 8 {
				thickImgTex.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 255, A: 255})
			} else {
				thickImgTex.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			}
		}
	}
	mappedVol := thickEmerald
	mappedVol.ThicknessTexture = &scenemodel.Texture{
		Name:  "thickness-split",
		Image: thickImgTex,
		Sampler: render3d.SamplerOptions{
			MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
			AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge,
		},
	}
	mappedImg := renderSceneModelVolumeGlass(t, mappedVol, 0, false)
	leftPx := mappedImg.RGBAAt(18, 32)
	rightPx := mappedImg.RGBAAt(46, 32)
	if leftPx.R < 180 || rightPx.R > 90 || rightPx.G < 160 {
		t.Errorf("ThicknessTexture green channel modulation failed: left(G=0)=%v want ~white, right(G=1)=%v want emerald", leftPx, rightPx)
	}

	// 3. Screen-space IOR refraction UV offset on tilted pane over split black/white backdrop.
	tiltedThin := renderSceneModelVolumeGlass(t, thin, math3d.DegToRad(35), true)
	tiltedThick := renderSceneModelVolumeGlass(t, scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:    0.05,
		Transmission: 1.0,
		IOR:          1.8,
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     0.8,
			AttenuationDistance: float32(math.Inf(1)),
			AttenuationColor:    math3d.Vec3{X: 1, Y: 1, Z: 1},
		},
	}, math3d.DegToRad(35), true)

	findEdge := func(img *image.RGBA) int {
		for x := 8; x < 56; x++ {
			if img.RGBAAt(x, 32).R > 128 {
				return x
			}
		}
		return -1
	}
	e0 := findEdge(tiltedThin)
	e1 := findEdge(tiltedThick)
	if e0 < 0 || e1 < 0 || e0 == e1 {
		t.Errorf("scenemodel volume IOR refraction did not shift split edge: thin=%d thick=%d", e0, e1)
	}
}

func TestSceneModelGLTFVolumeBeerLambertEndToEnd(t *testing.T) {
	// Load a glTF with KHR_materials_transmission + KHR_materials_volume + KHR_materials_ior and verify Renderer shades Beer-Lambert absorption end-to-end.
	gltfBytes := buildTransmissionQuadGLTF(t, map[string]any{
		"KHR_materials_transmission": map[string]any{
			"transmissionFactor": 1.0,
		},
		"KHR_materials_volume": map[string]any{
			"thicknessFactor":     1.8,
			"attenuationDistance": 0.9,
			"attenuationColor":    []float32{0.2, 0.25, 0.95},
		},
		"KHR_materials_ior": map[string]any{
			"ior": 1.5,
		},
	}, nil)

	fsys := fstest.MapFS{"models/cobalt_glass.gltf": &fstest.MapFile{Data: gltfBytes}}
	assets := scenemodel.NewAssets(fsys)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "pane", Model: "models/cobalt_glass.gltf"}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("unexpected built drawables: %+v", built.Drawables)
	}
	mat := built.Drawables[0].Parts[0].Material
	img := renderSceneModelVolumeGlass(t, mat, 0, false)
	px := img.RGBAAt(32, 32)
	if px.B <= px.R+80 || px.B <= px.G+70 {
		t.Errorf("glTF cobalt volume glass pixel %v should strongly transmit blue while absorbing red/green", px)
	}
}

func TestSceneModelTransmissiveDistinctThicknessTexturesAndDynamicLifecycle(t *testing.T) {
	const size = 64
	quadMesh := func(w, h float32) render3d.Mesh {
		hw, hh := w*0.5, h*0.5
		return render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -hw, Y: -hh, Z: 0},
				{X: hw, Y: -hh, Z: 0},
				{X: hw, Y: hh, Z: 0},
				{X: -hw, Y: hh, Z: 0},
			},
			Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
	}
	solidTex := func(name string, g uint8) *scenemodel.Texture {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: g, B: 0, A: 255})
			}
		}
		return &scenemodel.Texture{
			Name:  name,
			Image: img,
			Sampler: render3d.SamplerOptions{
				MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
				AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge,
			},
		}
	}

	// Two transmissive parts sharing identical material fields except ThicknessTexture (G=0 vs G=255),
	// verifying makeMaterialResKey keeps them distinct and renders each with its own thickness map.
	root := scene3d.NewScene().Root()
	bgNode := scene3d.NewNode("bg")
	leftNode := scene3d.NewNode("left-glass")
	rightNode := scene3d.NewNode("right-glass")
	root.AddChild(bgNode)
	root.AddChild(leftNode)
	root.AddChild(rightNode)
	bgNode.SetLocal(math3d.TransformIdentity())
	bgNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -4, Y: -4, Z: -0.1}, Max: math3d.Vec3{X: 4, Y: 4, Z: 0.1}})
	leftNode.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: -0.65, Z: 0.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	leftNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.6, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 0.6, Y: 1, Z: 0.1}})
	rightNode.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 0.65, Z: 0.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	rightNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.6, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 0.6, Y: 1, Z: 0.1}})

	baseGlass := scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:    0.05,
		Transmission: 1.0,
		IOR:          1.5,
		Volume: scenemodel.MaterialVolume{
			ThicknessFactor:     2.0,
			AttenuationDistance: 1.0,
			AttenuationColor:    math3d.Vec3{X: 0.1, Y: 0.9, Z: 0.2},
		},
	}
	leftMat := baseGlass
	leftMat.ThicknessTexture = solidTex("thick-zero", 0)
	rightMat := baseGlass
	rightMat.ThicknessTexture = solidTex("thick-full", 255)

	built := &scenemodel.Built{
		Environment: scenemodel.Environment{
			ToneMap: render3d.ToneMapOptions{Exposure: 1},
		},
		Drawables: []*scenemodel.Drawable{
			{
				Object: "bg",
				Node:   bgNode,
				Parts: []scenemodel.Part{{
					Mesh:       quadMesh(8, 8),
					MeshID:     0,
					Material:   scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Unlit: true},
					MaterialID: 0,
				}},
			},
			{
				Object: "left-glass",
				Node:   leftNode,
				Parts: []scenemodel.Part{{
					Mesh:       quadMesh(1.1, 2.0),
					MeshID:     1,
					Material:   leftMat,
					MaterialID: 1,
				}},
			},
			{
				Object: "right-glass",
				Node:   rightNode,
				Parts: []scenemodel.Part{{
					Mesh:       quadMesh(1.1, 2.0),
					MeshID:     1,
					Material:   rightMat,
					MaterialID: 1, // Deliberately reuse MaterialID to verify makeMaterialResKey distinguishes ThicknessTexture.
				}},
			},
		},
	}

	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "distinct-thickness-test",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3.0}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetViewport(size, size)

	if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	drawFrame := func() *image.RGBA {
		enc := dev.BeginEncoder()
		if err := r.RecordTransmissionBackground(enc, core.RGB(0x000000), nil); err != nil {
			t.Fatalf("RecordTransmissionBackground: %v", err)
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		r.DrawOpaque(pass)
		if err := r.DrawTransmissive(pass, nil); err != nil {
			t.Fatalf("DrawTransmissive: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	img := drawFrame()
	lPx := img.RGBAAt(16, 32)
	rPx := img.RGBAAt(48, 32)
	if lPx.R < 180 || rPx.R > 90 || rPx.G < 160 {
		t.Errorf("distinct ThicknessTexture cache collision: left(G=0)=%v want ~white, right(G=255)=%v want emerald", lPx, rPx)
	}
	baseStats, err := r.Prepare(cam, render3d.LightRig{})
	if err != nil {
		t.Fatalf("Prepare baseline: %v", err)
	}

	// Dynamic Add -> render -> Remove lifecycle with a dedicated ThicknessTexture must release texture bytes cleanly.
	dynNode := scene3d.NewNode("dyn-glass")
	root.AddChild(dynNode)
	dynNode.SetLocal(math3d.Transform{Pos: math3d.Vec3{Z: 0.7}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	dynNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.1}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.1}})
	dynMat := baseGlass
	dynMat.ThicknessTexture = solidTex("dyn-thick-unique", 200)
	dynBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Object: "dyn-glass",
			Node:   dynNode,
			Parts: []scenemodel.Part{{
				Mesh:       quadMesh(0.8, 0.8),
				MeshID:     0,
				Material:   dynMat,
				MaterialID: 0,
			}},
		}},
	}
	hDyn, err := r.Add(dynBuilt)
	if err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	addedStats, err := r.Prepare(cam, render3d.LightRig{})
	if err != nil {
		t.Fatalf("Prepare after Add: %v", err)
	}
	if addedStats.TextureBytes <= baseStats.TextureBytes {
		t.Errorf("expected TextureBytes to grow after Add with unique ThicknessTexture: before=%d after=%d", baseStats.TextureBytes, addedStats.TextureBytes)
	}
	_ = drawFrame()

	r.Remove(hDyn)
	afterRemoveStats, err := r.Prepare(cam, render3d.LightRig{})
	if err != nil {
		t.Fatalf("Prepare after Remove: %v", err)
	}
	if afterRemoveStats.TextureBytes != baseStats.TextureBytes {
		t.Errorf("ThicknessTexture leaked after Remove: TextureBytes=%d, want baseline %d", afterRemoveStats.TextureBytes, baseStats.TextureBytes)
	}
}
