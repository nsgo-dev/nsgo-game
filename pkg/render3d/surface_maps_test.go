package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func smSolidImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// smQuadrantImage paints 4 distinct colored quadrants:
// top-left (u<0.5, v<0.5): red
// top-right (u>=0.5, v<0.5): green
// bottom-left (u<0.5, v>=0.5): blue
// bottom-right (u>=0.5, v>=0.5): yellow
func smQuadrantImage(size int) *image.NRGBA {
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

// smSplitGrayImage paints left half = leftVal, right half = rightVal (alpha 255).
func smSplitGrayImage(size int, leftVal, rightVal uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			v := leftVal
			if x >= half {
				v = rightVal
			}
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return img
}

// smSubdividedQuadMesh creates an N x N subdivided quad in XY plane facing +Z with
// UVs (0..1) and optional distinct UV2s (flipped horizontally so UV0 and UV1 differ).
func smSubdividedQuadMesh(hx, hy float32, divs int, withUV2 bool) render3d.Mesh {
	var m render3d.Mesh
	n := math3d.Vec3{Z: 1}
	for iy := 0; iy <= divs; iy++ {
		ty := float32(iy) / float32(divs)
		y := -hy + 2*hy*ty
		v := 1 - ty
		for ix := 0; ix <= divs; ix++ {
			tx := float32(ix) / float32(divs)
			x := -hx + 2*hx*tx
			u := tx
			m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: y, Z: 0})
			m.Normals = append(m.Normals, n)
			m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: v})
			if withUV2 {
				// Distinct TEXCOORD_1: horizontally mirrored (1-u, v).
				m.UV2s = append(m.UV2s, math3d.Vec2{X: 1 - u, Y: v})
			}
		}
	}
	stride := uint32(divs + 1)
	for iy := 0; iy < divs; iy++ {
		for ix := 0; ix < divs; ix++ {
			a := uint32(iy)*stride + uint32(ix)
			b := a + 1
			c := a + stride
			d := c + 1
			m.Indices = append(m.Indices, a, b, d, a, d, c)
		}
	}
	return m
}

func smMakeDistinctFaceCubemap(size int) *render3d.Cubemap {
	// Face order: +X, -X, +Y, -Y, +Z, -Z
	faceColors := [6]color.RGBA{
		{R: 30, G: 235, B: 30, A: 255},   // +X = green
		{R: 235, G: 235, B: 30, A: 255},  // -X = yellow
		{R: 220, G: 220, B: 220, A: 255}, // +Y = white
		{R: 40, G: 40, B: 40, A: 255},    // -Y = dark gray
		{R: 235, G: 30, B: 30, A: 255},   // +Z = red
		{R: 30, G: 30, B: 235, A: 255},   // -Z = blue
	}
	var faces [6]*image.RGBA
	for f := range 6 {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				img.SetRGBA(x, y, faceColors[f])
			}
		}
		faces[f] = img
	}
	return &render3d.Cubemap{Faces: faces, SRGB: true}
}

func TestUVTransformRotationCenterAndAffine2x3(t *testing.T) {
	// 1. Exact parity with glTF KHR_texture_transform when Center == (0, 0).
	gt := gltf.TextureTransform{
		Offset:   [2]float32{0.25, -0.15},
		Rotation: float32(math.Pi / 3),
		Scale:    [2]float32{2.0, 0.5},
	}
	uvt := render3d.UVTransformFromGLTF(&gt)
	m := uvt.Affine2x3()
	mat3 := uvt.Matrix3()
	wantMat3 := gt.Matrix()
	for i := range 9 {
		if !(math.Abs(float64(mat3[i]-wantMat3[i])) <= 1e-5) {
			t.Fatalf("Matrix3[%d] = %v, want %v", i, mat3[i], wantMat3[i])
		}
	}
	for _, uv := range []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}, {X: 0.37, Y: 0.81}} {
		want := gt.Apply(uv)
		gotApply := uvt.Apply(uv)
		gotHelper := uvt.TransformUV(uv)
		gotAff := math3d.Vec2{
			X: m[0]*uv.X + m[1]*uv.Y + m[2],
			Y: m[3]*uv.X + m[4]*uv.Y + m[5],
		}
		if !math3d.ApproxEqual(gotApply.X, want.X, 1e-5) || !math3d.ApproxEqual(gotApply.Y, want.Y, 1e-5) {
			t.Fatalf("Apply(%v) = %v, want %v", uv, gotApply, want)
		}
		if gotHelper != gotApply {
			t.Fatalf("TransformUV(%v) = %v, Apply = %v", uv, gotHelper, gotApply)
		}
		if !math3d.ApproxEqual(gotAff.X, want.X, 1e-5) || !math3d.ApproxEqual(gotAff.Y, want.Y, 1e-5) {
			t.Fatalf("Affine2x3(%v) = %v, want %v", uv, gotAff, want)
		}
	}

	// 2. Center pivot invariance under Scale + Rotation (with zero Offset).
	piv := render3d.UVTransform{
		Scale:    [2]float32{2, 3},
		Rotation: float32(math.Pi / 2),
		Center:   math3d.Vec2{X: 0.5, Y: 0.5},
	}
	atCenter := piv.TransformUV(piv.Center)
	if !math3d.ApproxEqual(atCenter.X, 0.5, 1e-5) || !math3d.ApproxEqual(atCenter.Y, 0.5, 1e-5) {
		t.Fatalf("pivot at Center = %v, want (0.5, 0.5)", atCenter)
	}
	// Point (1.0, 0.5) is +0.5 in U from center -> scaled to +1.0 -> rotated +pi/2 CCW (toward -V) -> (0.5, -0.5).
	p := piv.TransformUV(math3d.Vec2{X: 1.0, Y: 0.5})
	if !math3d.ApproxEqual(p.X, 0.5, 1e-5) || !math3d.ApproxEqual(p.Y, -0.5, 1e-5) {
		t.Fatalf("piv.TransformUV(1, 0.5) = %v, want (0.5, -0.5)", p)
	}
	pm := piv.Affine2x3()
	pAff := math3d.Vec2{X: pm[0]*1.0 + pm[1]*0.5 + pm[2], Y: pm[3]*1.0 + pm[4]*0.5 + pm[5]}
	if !math3d.ApproxEqual(pAff.X, p.X, 1e-5) || !math3d.ApproxEqual(pAff.Y, p.Y, 1e-5) {
		t.Fatalf("piv Affine2x3 mismatch: %v vs %v", pAff, p)
	}

	// 3. Validate rejects non-finite Rotation and Center; Sanitized scrubs them.
	badRot := render3d.UVTransform{Scale: [2]float32{1, 1}, Rotation: float32(math.NaN())}
	if err := badRot.Validate(); err == nil {
		t.Error("Validate accepted NaN Rotation")
	}
	if !badRot.Sanitized().IsIdentity() {
		t.Errorf("Sanitized NaN Rotation = %+v, want identity", badRot.Sanitized())
	}
	badCenter := render3d.UVTransform{Scale: [2]float32{1, 1}, Center: math3d.Vec2{X: float32(math.Inf(1))}}
	if err := badCenter.Validate(); err == nil {
		t.Error("Validate accepted Inf Center")
	}
}

func TestSurfaceMapWGSLSizeAndLazyVariants(t *testing.T) {
	allFlags := render3d.SurfaceMapFlagUV2 |
		render3d.SurfaceMapFlagAlphaMap |
		render3d.SurfaceMapFlagBumpMap |
		render3d.SurfaceMapFlagDisplacement |
		render3d.SurfaceMapFlagDetail |
		render3d.SurfaceMapFlagFlowMap |
		render3d.SurfaceMapFlagEnvMap |
		render3d.SurfaceMapFlagVertexColors |
		render3d.SurfaceMapFlagTangents |
		render3d.SurfaceMapFlagAnisotropy

	cases := []struct {
		name  string
		flags render3d.SurfaceMapFeatureFlags
	}{
		{"minimal", 0},
		{"uv2_only", render3d.SurfaceMapFlagUV2},
		{"alpha_bump", render3d.SurfaceMapFlagAlphaMap | render3d.SurfaceMapFlagBumpMap},
		{"displacement", render3d.SurfaceMapFlagDisplacement | render3d.SurfaceMapFlagUV2},
		{"detail_flow", render3d.SurfaceMapFlagDetail | render3d.SurfaceMapFlagFlowMap | render3d.SurfaceMapFlagUV2},
		{"env_map", render3d.SurfaceMapFlagEnvMap},
		{"all_enabled", allFlags},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := render3d.SurfaceMapWGSL(tc.flags)
			if len(src) >= 65536 {
				t.Fatalf("WGSL size = %d bytes, must be < 65536", len(src))
			}
			if _, err := gpu.CompileWGSL(src); err != nil {
				t.Fatalf("gpu.CompileWGSL(%s): %v", tc.name, err)
			}
		})
	}
}

func TestSurfaceMapCPUReferenceMath(t *testing.T) {
	// Displacement along normalized normal + zero-normal guard.
	pos := render3d.DisplaceVertex(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{Z: 2}, 0.75, 0.4, -0.1)
	if !math3d.ApproxEqual(pos.Z, 3+0.75*0.4-0.1, 1e-5) {
		t.Fatalf("DisplaceVertex Z = %v, want %v", pos.Z, 3+0.75*0.4-0.1)
	}
	zeroN := render3d.DisplaceVertex(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{}, 1, 1, 0)
	if zeroN != (math3d.Vec3{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("DisplaceVertex zero normal = %v, want unchanged", zeroN)
	}

	// BumpMap normal perturbation: height rising along +X tilts normal toward -X.
	geomN := math3d.Vec3{Z: 1}
	dp1 := math3d.Vec3{X: 0.1}
	dp2 := math3d.Vec3{Y: -0.1}
	bumped := render3d.PerturbBumpNormal(geomN, dp1, dp2, 0.1, 0, 1.0)
	if !(bumped.X < -0.5) || !(bumped.Z > 0.5) {
		t.Fatalf("PerturbBumpNormal(+X ramp) = %v, want tilt toward -X", bumped)
	}
	// Degenerate zero derivatives guard -> exact geomN, no NaN.
	flat := render3d.PerturbBumpNormal(geomN, math3d.Vec3{}, math3d.Vec3{}, 0, 0, 2.0)
	if flat != geomN {
		t.Fatalf("PerturbBumpNormal degenerate = %v, want %v", flat, geomN)
	}

	// Detail albedo blending modes.
	base := math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.2}
	det := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	mul := render3d.BlendDetailAlbedo(base, det, 1.0, render3d.DetailMultiply)
	if !math3d.ApproxEqual(mul.X, 0.4, 1e-5) {
		t.Fatalf("DetailMultiply = %v, want X=0.4", mul)
	}
	add := render3d.BlendDetailAlbedo(base, det, 0.5, render3d.DetailAdd)
	if !math3d.ApproxEqual(add.X, 1.05, 1e-5) {
		t.Fatalf("DetailAdd(mask=0.5) = %v, want X=1.05", add)
	}
	ov := render3d.BlendDetailAlbedo(math3d.Vec3{X: 0.25, Y: 0.75, Z: 0.5}, math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, 1.0, render3d.DetailOverlay)
	if !math3d.ApproxEqual(ov.X, 0.25, 1e-5) || !math3d.ApproxEqual(ov.Y, 0.75, 1e-5) {
		t.Fatalf("DetailOverlay(neutral 0.5) = %v, want (0.25, 0.75, 0.5)", ov)
	}

	// RNM detail normal blending.
	upTS := math3d.Vec3{Z: 1}
	tilted := math3d.Vec3{X: 0.5, Y: 0, Z: float32(math.Sqrt(0.75))}
	if got := render3d.BlendDetailNormalRNM(upTS, tilted); !math3d.ApproxEqual(got.X, tilted.X, 1e-5) || !math3d.ApproxEqual(got.Z, tilted.Z, 1e-5) {
		t.Fatalf("BlendDetailNormalRNM(up, tilted) = %v, want %v", got, tilted)
	}

	// FlowMap tangent rotation: (1, 0.5) -> +T, (0.5, 1) -> +B (90 deg rotation).
	n := math3d.Vec3{Z: 1}
	t0 := math3d.Vec3{X: 1}
	tHoriz := render3d.ApplyFlowMapTangent(n, t0, 0, [2]float32{1, 0.5}, true)
	tVert := render3d.ApplyFlowMapTangent(n, t0, 0, [2]float32{0.5, 1}, true)
	tNeutral := render3d.ApplyFlowMapTangent(n, t0, 0, [2]float32{0.5, 0.5}, true)
	if !math3d.ApproxEqual(tHoriz.X, 1, 1e-5) {
		t.Fatalf("FlowMap (1,0.5) tangent = %v, want (1,0,0)", tHoriz)
	}
	if !math3d.ApproxEqual(tVert.Y, 1, 1e-5) {
		t.Fatalf("FlowMap (0.5,1) tangent = %v, want (0,1,0)", tVert)
	}
	if !math3d.ApproxEqual(tNeutral.X, 1, 1e-5) {
		t.Fatalf("FlowMap neutral (0.5,0.5) tangent = %v, want guarded fallback (1,0,0)", tNeutral)
	}
}

func TestSurfaceMapRendererGPUAllFeaturesAndCPUParity(t *testing.T) {
	const size = 64

	renderView := func(t *testing.T, clearHex uint32, buildMat func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight)) *image.RGBA {
		t.Helper()
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			var (
				camBuf   *render3d.CameraBuffer
				defaults *render3d.MaterialDefaults
				smr      *render3d.SurfaceMapRenderer
				gpuMesh  *render3d.GPUMesh
				uv2Buf   *gpu.Buffer
				mat      render3d.Material
				light    render3d.MaterialLight
			)
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "vp",
				Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					var err error
					camBuf, err = render3d.NewCameraBuffer(cx, dev)
					if err != nil {
						t.Fatalf("NewCameraBuffer: %v", err)
					}
					defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Label: "sm", Retained: true})
					if err != nil {
						t.Fatalf("NewMaterialDefaults: %v", err)
					}
					smr, err = render3d.NewSurfaceMapRenderer(cx, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
						Label:       "sm",
						ColorFormat: dev.SurfaceFormat(),
						DepthFormat: gpu.FormatDepth24Plus,
						Retained:    true,
					})
					if err != nil {
						t.Fatalf("NewSurfaceMapRenderer: %v", err)
					}
					var mesh render3d.Mesh
					mat, mesh, light = buildMat(cx, dev)
					gpuMesh, err = render3d.UploadMesh(cx, dev, mesh, render3d.MeshUpload{Label: "quad", Retained: true})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
					if len(mesh.UV2s) == len(mesh.Positions) && len(mesh.UV2s) > 0 {
						uv2Buf, err = render3d.UploadUV2Buffer(cx, dev, mesh.UV2s, render3d.MeshUpload{Label: "quad.uv2", Retained: true})
						if err != nil {
							t.Fatalf("UploadUV2Buffer: %v", err)
						}
					}
					cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.0, 1.0, 0.1, 20)
					cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
					camBuf.WriteCamera(cam)
				},
				OnFrame: func(frame *gpu.Frame) {
					smr.BeginFrame()
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
					pass.ClearColor(core.RGB(clearHex))
					pass.ClearDepth(1)
					pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
					if err := smr.Draw(pass, render3d.SurfaceMapDraw{
						Mesh:      gpuMesh,
						UV2Buffer: uv2Buf,
						Model:     math3d.Mat4Identity(),
						Material:  mat,
						Light:     light,
					}); err != nil {
						t.Errorf("SurfaceMapRenderer.Draw: %v", err)
					}
					pass.End()
					frame.Submit()
				},
			})
		}, nsgotest.Size(size, size), nsgotest.ManualFrames())

		app.Advance(16 * time.Millisecond)
		img, err := app.GPUReadPixels("id:vp")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		return img
	}

	// 1. Per-slot rotated UV0 BaseColor + UV1 Occlusion (without mutating Mesh.UVs).
	t.Run("PerSlotUVRotationAndUV2", func(t *testing.T) {
		img := renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
			bcTex, err := render3d.UploadTexture(cx, dev, smQuadrantImage(32), render3d.TextureUpload{SRGB: true, Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			// Occlusion: u1 < 0.5 dark (20), u1 >= 0.5 bright (255).
			// UV2s is horizontally mirrored (u1 = 1 - u0), so screen LEFT has u1 > 0.5 (bright AO) and RIGHT has u1 < 0.5 (dark AO).
			occTex, err := render3d.UploadTexture(cx, dev, smSplitGrayImage(32, 20, 255), render3d.TextureUpload{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			samp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerNearestClamp())
			if err != nil {
				t.Fatal(err)
			}
			m := render3d.DefaultMaterial()
			m.MetallicFactor = 0
			m.RoughnessFactor = 1
			m.BaseColorTexture = bcTex
			m.BaseColorSampler = samp
			m.OcclusionTexture = occTex
			m.OcclusionSampler = samp
			m.OcclusionStrength = 1
			// Rotate BaseColor 90 deg CCW around (0.5, 0.5): top-left (0.25, 0.25) -> (0.25, 0.75) (blue!).
			m.SlotUVs.BaseColor = render3d.TextureUV{
				Transform: render3d.UVTransform{
					Scale:    [2]float32{1, 1},
					Rotation: float32(math.Pi / 2),
					Center:   math3d.Vec2{X: 0.5, Y: 0.5},
				},
				UVSet: 0,
			}
			m.SlotUVs.Occlusion = render3d.TextureUV{UVSet: 1}
			l := render3d.MaterialLight{
				Direction:   math3d.Vec3{Z: 1},
				Color:       math3d.Vec3{},
				SkyColor:    math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5},
				GroundColor: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5},
			}
			return m, smSubdividedQuadMesh(1, 1, 2, true), l
		})
		tl := img.RGBAAt(size/4, size/4)
		tr := img.RGBAAt(3*size/4, size/4)
		if tl.B <= tl.R+40 || tl.B <= tl.G+40 {
			t.Errorf("top-left pixel = %v, want bright blue from rotated UV0 + bright UV1 AO", tl)
		}
		if tr.R <= tr.G || tr.R >= tl.B-30 {
			t.Errorf("top-right pixel = %v (tl=%v), want darkened red from rotated UV0 + dark UV1 AO", tr, tl)
		}
	})

	// 2. AlphaMap cutout (AlphaMask) and blend (AlphaBlend) independently of BaseColorTexture.A.
	t.Run("AlphaMapCutoutAndBlend", func(t *testing.T) {
		cutImg := renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
			bcTex, err := render3d.UploadTexture(cx, dev, smSolidImage(8, 8, color.NRGBA{R: 255, G: 255, B: 255, A: 255}), render3d.TextureUpload{SRGB: true, Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			alphaTex, err := render3d.UploadTexture(cx, dev, smSplitGrayImage(16, 0, 255), render3d.TextureUpload{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			m := render3d.DefaultMaterial()
			m.BaseColorFactor = [4]float32{0.9, 0.1, 0.1, 1.0}
			m.BaseColorTexture = bcTex
			m.AlphaMap = alphaTex
			m.AlphaMode = render3d.AlphaMask
			m.AlphaCutoff = 0.5
			m.MetallicFactor = 0
			m.RoughnessFactor = 1
			return m, smSubdividedQuadMesh(1, 1, 1, false), render3d.DefaultMaterialLight()
		})
		left := cutImg.RGBAAt(size/4, size/2)
		right := cutImg.RGBAAt(3*size/4, size/2)
		if left.B <= left.R {
			t.Errorf("AlphaMap cutout left pixel = %v, want background clear color ~{16,32,48}", left)
		}
		if right.R <= right.B+60 {
			t.Errorf("AlphaMap cutout right pixel = %v, want opaque red surface", right)
		}

		blendImg := renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
			alphaTex, err := render3d.UploadTexture(cx, dev, smSolidImage(8, 8, color.NRGBA{R: 128, G: 128, B: 128, A: 255}), render3d.TextureUpload{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			m := render3d.DefaultMaterial()
			m.BaseColorFactor = [4]float32{1, 0, 0, 1}
			m.EmissiveFactor = [3]float32{10, 0, 0}
			m.AlphaMap = alphaTex
			m.AlphaMode = render3d.AlphaBlend
			m.MetallicFactor = 0
			m.RoughnessFactor = 1
			return m, smSubdividedQuadMesh(1, 1, 1, false), render3d.DefaultMaterialLight()
		})
		mid := blendImg.RGBAAt(size/2, size/2)
		if mid.R < 80 || mid.R > 210 {
			t.Errorf("AlphaMap blend center pixel = %v, want semi-transparent red over clear color", mid)
		}
	})

	// 3. Vertex DisplacementMap visibly displaces geometry silhouette on GPU.
	t.Run("VertexDisplacementMap", func(t *testing.T) {
		renderSideView := func(scale, bias float32) *image.RGBA {
			return renderView(t, 0x000000, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
				dispTex, err := render3d.UploadTexture(cx, dev, smSolidImage(8, 8, color.NRGBA{R: 255, G: 255, B: 255, A: 255}), render3d.TextureUpload{Retained: true})
				if err != nil {
					t.Fatal(err)
				}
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
				m := render3d.DefaultMaterial()
				m.BaseColorFactor = [4]float32{0.1, 0.9, 0.2, 1}
				m.EmissiveFactor = [3]float32{0.2, 2.0, 0.2}
				m.DoubleSided = true
				m.DisplacementMap = dispTex
				m.DisplacementScale = scale
				m.DisplacementBias = bias
				return m, strip, render3d.DefaultMaterialLight()
			})
		}

		baseImg := renderSideView(0, 0)
		dispImg := renderSideView(0.8, 0.1)
		upperY := size / 5
		baseUpper := baseImg.RGBAAt(size/2, upperY)
		dispUpper := dispImg.RGBAAt(size/2, upperY)
		if baseUpper.G > 20 {
			t.Errorf("undisplaced upper pixel = %v, want black background", baseUpper)
		}
		if dispUpper.G < 120 {
			t.Errorf("displaced upper pixel = %v, want green displaced geometry shifted upward", dispUpper)
		}
	})

	// 4. BumpMap + BumpScale live GPU pipeline test.
	t.Run("BumpMapPipelineAndPerturbation", func(t *testing.T) {
		ramp := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				v := uint8(x * 255 / 31)
				ramp.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		renderBump := func(scale float32) *image.RGBA {
			return renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
				bTex, err := render3d.UploadTexture(cx, dev, ramp, render3d.TextureUpload{Retained: true})
				if err != nil {
					t.Fatal(err)
				}
				m := render3d.DefaultMaterial()
				m.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
				m.MetallicFactor = 0
				m.RoughnessFactor = 0.8
				m.BumpMap = bTex
				m.BumpScale = scale
				l := render3d.MaterialLight{
					Direction:   math3d.Vec3{X: 0.9, Y: 0, Z: 0.435}.Norm(),
					Color:       math3d.Vec3{X: 3, Y: 3, Z: 3},
					SkyColor:    math3d.Vec3{X: 0.08, Y: 0.08, Z: 0.08},
					GroundColor: math3d.Vec3{X: 0.08, Y: 0.08, Z: 0.08},
				}
				return m, smSubdividedQuadMesh(1, 1, 2, false), l
			})
		}
		flatImg := renderBump(0)
		posImg := renderBump(0.5)
		negImg := renderBump(-0.5)
		cFlat := flatImg.RGBAAt(size/2, size/2)
		cPos := posImg.RGBAAt(size/2, size/2)
		cNeg := negImg.RGBAAt(size/2, size/2)
		if !(cNeg.R > cFlat.R+10 && cFlat.R > cPos.R+10 && cPos.R > 5) {
			t.Errorf("BumpMap lighting perturbation mismatch: want neg > flat > pos > 5, got neg=%v flat=%v pos=%v", cNeg, cFlat, cPos)
		}
	})

	// 5. DetailFeature (DetailAlbedo + DetailNormal on UVSet 1) & AnisotropyFeature.FlowMap.
	t.Run("DetailUV2AndAnisotropyFlowMap", func(t *testing.T) {
		detImg := renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
			daImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			for y := range 16 {
				for x := range 16 {
					c := color.NRGBA{R: 255, G: 40, B: 40, A: 255}
					if x >= 8 {
						c = color.NRGBA{R: 40, G: 255, B: 40, A: 255}
					}
					daImg.SetNRGBA(x, y, c)
				}
			}
			daTex, err := render3d.UploadTexture(cx, dev, daImg, render3d.TextureUpload{SRGB: true, Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			dnTex, err := render3d.UploadTexture(cx, dev, smSolidImage(8, 8, color.NRGBA{R: 220, G: 128, B: 200, A: 255}), render3d.TextureUpload{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			samp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerNearestClamp())
			if err != nil {
				t.Fatal(err)
			}
			m := render3d.DefaultMaterial()
			m.MetallicFactor = 0
			m.RoughnessFactor = 0.8
			m.Features.Detail = &render3d.DetailFeature{
				Albedo:        daTex,
				AlbedoSampler: samp,
				Normal:        dnTex,
				NormalSampler: samp,
				Blend:         render3d.DetailMultiply,
				UVSet:         1,
			}
			return m, smSubdividedQuadMesh(1, 1, 2, true), render3d.DefaultMaterialLight()
		})
		left := detImg.RGBAAt(size/4, size/2)
		right := detImg.RGBAAt(3*size/4, size/2)
		if left.G <= left.R+40 {
			t.Errorf("Detail UVSet=1 left pixel = %v, want green (mirrored UV2)", left)
		}
		if right.R <= right.G+40 {
			t.Errorf("Detail UVSet=1 right pixel = %v, want red (mirrored UV2)", right)
		}

		renderFlow := func(rg color.NRGBA) *image.RGBA {
			return renderView(t, 0x102030, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
				fTex, err := render3d.UploadTexture(cx, dev, smSolidImage(8, 8, rg), render3d.TextureUpload{Retained: true})
				if err != nil {
					t.Fatal(err)
				}
				m := render3d.DefaultMaterial()
				m.BaseColorFactor = [4]float32{0.9, 0.9, 0.9, 1}
				m.MetallicFactor = 1.0
				m.RoughnessFactor = 0.25
				m.Features.Anisotropy = &render3d.AnisotropyFeature{
					Strength: 0.9,
					FlowMap:  fTex,
				}
				l := render3d.MaterialLight{
					Direction: math3d.Vec3{X: 0.65, Y: 0, Z: 0.76}.Norm(),
					Color:     math3d.Vec3{X: 4, Y: 4, Z: 4},
				}
				return m, smSubdividedQuadMesh(1, 1, 2, false), l
			})
		}
		horizImg := renderFlow(color.NRGBA{R: 255, G: 128, B: 0, A: 255})
		vertImg := renderFlow(color.NRGBA{R: 128, G: 255, B: 0, A: 255})
		cH := horizImg.RGBAAt(size/2, size/2)
		cV := vertImg.RGBAAt(size/2, size/2)
		if cH.R <= cV.R+15 {
			t.Errorf("FlowMap anisotropy rotation failed: horiz=%v vert=%v, want horiz significantly brighter for +X half-vector", cH, cV)
		}
	})

	// 6. Per-material EnvMap + EnvMapRotation override.
	t.Run("PerMaterialEnvMapAndRotation", func(t *testing.T) {
		cm := smMakeDistinctFaceCubemap(16)
		renderEnv := func(rot math3d.Quat) *image.RGBA {
			return renderView(t, 0x000000, func(cx *core.Scope, dev *gpu.Device) (render3d.Material, render3d.Mesh, render3d.MaterialLight) {
				gpuCM, err := render3d.UploadCubemap(cx, dev, cm, render3d.CubemapUpload{Label: "env", Retained: true})
				if err != nil {
					t.Fatal(err)
				}
				m := render3d.DefaultMaterial()
				m.BaseColorFactor = [4]float32{1, 1, 1, 1}
				m.MetallicFactor = 1.0
				m.RoughnessFactor = 0.05
				m.EnvMap = gpuCM
				m.EnvMapRotation = rot
				m.EnvMapIntensity = 1.5
				l := render3d.MaterialLight{Direction: math3d.Vec3{Z: 1}}
				return m, smSubdividedQuadMesh(1, 1, 1, false), l
			})
		}
		redImg := renderEnv(math3d.QuatIdentity())
		greenImg := renderEnv(render3d.EnvMapRotationY(float32(math.Pi / 2)))
		blueImg := renderEnv(render3d.EnvMapRotationY(float32(math.Pi)))

		cR := redImg.RGBAAt(size/2, size/2)
		cG := greenImg.RGBAAt(size/2, size/2)
		cB := blueImg.RGBAAt(size/2, size/2)
		if cR.R <= cR.G+50 || cR.R <= cR.B+50 {
			t.Errorf("EnvMap identity pixel = %v, want red (+Z face)", cR)
		}
		if cG.G <= cG.R+50 || cG.G <= cG.B+50 {
			t.Errorf("EnvMap +90deg Y pixel = %v, want green (+X face)", cG)
		}
		if cB.B <= cB.R+50 || cB.B <= cB.G+50 {
			t.Errorf("EnvMap 180deg Y pixel = %v, want blue (-Z face)", cB)
		}
	})

	// 7. Single-gamma on FormatRGBA8UnormSRGB vs FormatRGBA8Unorm + Reversed-Z + CPU parity.
	t.Run("SingleGammaSRGBReversedZAndCPUParity", func(t *testing.T) {
		renderTarget := func(fmt gpu.TextureFormat, reversedZ bool) color.RGBA {
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = camBuf.Close() }()
			defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = defaults.Close() }()
			smr, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
				ColorFormat: fmt,
				DepthFormat: gpu.FormatDepth24Plus,
				ReversedZ:   reversedZ,
				Retained:    true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = smr.Close() }()
			mesh, err := render3d.UploadMesh(nil, dev, smSubdividedQuadMesh(1, 1, 1, false), render3d.MeshUpload{Retained: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = mesh.Close() }()

			view := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3{}, math3d.Vec3Up())
			var proj math3d.Mat4
			if reversedZ {
				proj = math3d.OrthoZO(-1, 1, -1, 1, 20, 0.1)
			} else {
				proj = math3d.OrthoZO(-1, 1, -1, 1, 0.1, 20)
			}
			camBuf.Write(render3d.CameraUniform{
				View:     view,
				Proj:     proj,
				ViewProj: proj.Mul(view),
				Eye:      math3d.Vec4{Z: 5, W: 1},
			})

			rtColor, err := dev.CreateTexture(nil, gpu.TextureDesc{
				Width: size, Height: size, Format: fmt,
				Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc, Retained: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rtColor.Close() }()
			rtDepth, err := dev.CreateTexture(nil, gpu.TextureDesc{
				Width: size, Height: size, Format: gpu.FormatDepth24Plus,
				Usage: gpu.TextureRenderAttachment, Retained: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rtDepth.Close() }()

			m := render3d.DefaultMaterial()
			m.BaseColorFactor = [4]float32{0.5, 0.25, 0.1, 1}
			m.MetallicFactor = 0
			m.RoughnessFactor = 0.6

			clearDepth := float32(1)
			if reversedZ {
				clearDepth = 0
			}
			smr.BeginFrame()
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					Texture: rtColor, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture: rtDepth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: clearDepth,
				},
			})
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := smr.Draw(pass, render3d.SurfaceMapDraw{Mesh: mesh, Model: math3d.Mat4Identity(), Material: m}); err != nil {
				t.Fatalf("Draw: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			var raw []byte
			dev.ReadTexture(rtColor, gpu.TextureRegion{Width: size, Height: size}, func(px []byte, err error) {
				if err != nil {
					t.Fatalf("ReadTexture: %v", err)
				}
				raw = append([]byte(nil), px...)
			})
			sr.WaitIdle()
			off := ((size/2)*size + (size / 2)) * 4
			return color.RGBA{R: raw[off], G: raw[off+1], B: raw[off+2], A: raw[off+3]}
		}

		uPx := renderTarget(gpu.FormatRGBA8Unorm, false)
		sPx := renderTarget(gpu.FormatRGBA8UnormSRGB, true)

		// Compare against CPU EvaluateSurfaceMaterial reference.
		cpuMat := render3d.DefaultMaterial()
		cpuMat.BaseColorFactor = [4]float32{0.5, 0.25, 0.1, 1}
		cpuMat.MetallicFactor = 0
		cpuMat.RoughnessFactor = 0.6
		ref := render3d.EvaluateSurfaceMaterial(render3d.SurfaceMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Material:    cpuMat,
				Normal:      math3d.Vec3{Z: 1},
				ViewDir:     math3d.Vec3{Z: 1},
				FrontFacing: true,
			},
		})
		wantR := uint8(math.Round(float64(ref.OutputColor.X) * 255))
		wantG := uint8(math.Round(float64(ref.OutputColor.Y) * 255))
		wantB := uint8(math.Round(float64(ref.OutputColor.Z) * 255))

		absDiff := func(a, b uint8) int {
			d := int(a) - int(b)
			if d < 0 {
				return -d
			}
			return d
		}
		if absDiff(uPx.R, wantR) > 5 || absDiff(uPx.G, wantG) > 5 || absDiff(uPx.B, wantB) > 5 {
			t.Errorf("CPU-vs-GPU parity mismatch: GPU UNORM=%v, CPU=%d,%d,%d", uPx, wantR, wantG, wantB)
		}
		if absDiff(uPx.R, sPx.R) > 12 || absDiff(uPx.G, sPx.G) > 12 || absDiff(uPx.B, sPx.B) > 12 {
			t.Errorf("single-gamma mismatch: UNORM=%v vs sRGB(ReversedZ)=%v", uPx, sPx)
		}
	})
}

func TestSurfaceMapRendererRingGrowthAndZeroLeaks(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	beforeTex, beforeBuf := render3d.ResourceTotals()
	beforeSummary := render3d.ResourceSummary()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Retained: true})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	smr, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
		ColorFormat:         gpu.FormatRGBA8Unorm,
		DepthFormat:         gpu.FormatDepth24Plus,
		Retained:            true,
		InitialRingCapacity: 4,
	})
	if err != nil {
		t.Fatalf("NewSurfaceMapRenderer: %v", err)
	}
	mesh, err := render3d.UploadMesh(nil, dev, smSubdividedQuadMesh(0.5, 0.5, 1, false), render3d.MeshUpload{Retained: true})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	// Record 20 draws into ONE command encoder (forcing 4 -> 8 -> 16 -> 32 ring growth without closing mid-encoder).
	smr.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	m := render3d.DefaultMaterial()
	for i := range 20 {
		m.BaseColorFactor[0] = float32(i+1) / 20
		if err := smr.Draw(pass, render3d.SurfaceMapDraw{
			Mesh:     mesh,
			Model:    math3d.Mat4Identity(),
			Material: m,
		}); err != nil {
			t.Fatalf("Draw %d: %v", i, err)
		}
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if smr.CompiledPipelineCount() != 1 {
		t.Errorf("CompiledPipelineCount = %d, want 1 lazy variant", smr.CompiledPipelineCount())
	}

	smr.BeginFrame()
	if err := smr.Close(); err != nil {
		t.Errorf("smr.Close: %v", err)
	}
	if err := mesh.Close(); err != nil {
		t.Errorf("mesh.Close: %v", err)
	}
	if err := defaults.Close(); err != nil {
		t.Errorf("defaults.Close: %v", err)
	}
	if err := camBuf.Close(); err != nil {
		t.Errorf("camBuf.Close: %v", err)
	}

	afterTex, afterBuf := render3d.ResourceTotals()
	afterSummary := render3d.ResourceSummary()
	if afterTex != beforeTex || afterBuf != beforeBuf {
		t.Errorf("resource leak detected: before=(%d,%d) after=(%d,%d)", beforeTex, beforeBuf, afterTex, afterBuf)
	}
	if afterSummary.PipelineCount != beforeSummary.PipelineCount || afterSummary.BufferCount != beforeSummary.BufferCount || afterSummary.TextureCount != beforeSummary.TextureCount {
		t.Errorf("resource summary leak: before=%+v after=%+v", beforeSummary, afterSummary)
	}

	if _, err := render3d.NewSurfaceMapRenderer(nil, nil, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{}); err == nil {
		t.Error("expected error for nil device")
	}
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		deadScope := cx.Child()
		deadScope.Dispose()
		if _, err := render3d.NewSurfaceMapRenderer(deadScope, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{}); err == nil {
			t.Error("expected error for disposed scope")
		}
		return nil
	})
}

func smUploadTangents(t *testing.T, dev *gpu.Device, tangents []math3d.Vec4) *gpu.Buffer {
	t.Helper()
	data := make([]byte, 0, len(tangents)*16)
	for _, tg := range tangents {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(tg.X))
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(tg.Y))
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(tg.Z))
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(tg.W))
	}
	buf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "sm_test.tangents",
		Size:  uint64(len(data)),
		Usage: gpu.UsageVertex | gpu.UsageCopyDst,
		Data:  data,
	})
	if err != nil {
		t.Fatalf("CreateBuffer tangents: %v", err)
	}
	t.Cleanup(func() { _ = buf.Close() })
	return buf
}

func TestSurfaceMapReviewRegressions(t *testing.T) {
	// 1. Nil-receiver guards and NaN sanitization in CPU helpers.
	t.Run("NilGuardsAndNaNSanitization", func(t *testing.T) {
		var nilR *render3d.SurfaceMapRenderer
		if nilR.Valid() {
			t.Error("nil renderer should not be Valid")
		}
		if nilR.CompiledPipelineCount() != 0 {
			t.Errorf("nil CompiledPipelineCount = %d, want 0", nilR.CompiledPipelineCount())
		}
		nilR.BeginFrame()
		nilR.SetDevice(nil)
		if err := nilR.Close(); err != nil {
			t.Errorf("nil Close = %v, want nil", err)
		}
		if err := nilR.Draw(nil, render3d.SurfaceMapDraw{}); !errors.Is(err, render3d.ErrInvalidSurfaceMaps) {
			t.Errorf("nil Draw = %v, want ErrInvalidSurfaceMaps", err)
		}

		nan := float32(math.NaN())
		b := render3d.BlendDetailAlbedo(math3d.Vec3{X: 0.5, Y: 0.4, Z: 0.3}, math3d.Vec3{X: 1, Y: 1, Z: 1}, nan, render3d.DetailMultiply)
		if math.IsNaN(float64(b.X)) || math.IsNaN(float64(b.Y)) || math.IsNaN(float64(b.Z)) {
			t.Fatalf("BlendDetailAlbedo NaN mask leaked NaN: %v", b)
		}
		res := render3d.EvaluateSurfaceMaterial(render3d.SurfaceMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Material: render3d.DefaultMaterial(),
				Normal:   math3d.Vec3{X: nan, Y: 0, Z: 0},
				ViewDir:  math3d.Vec3{X: nan, Y: 0, Z: 0},
				Light: render3d.MaterialLight{
					Direction: math3d.Vec3{},
					Color:     math3d.Vec3One(),
				},
			},
			AlphaSample:         nan,
			HasAlphaSample:      true,
			DetailMaskSample:    nan,
			HasDetailMaskSample: true,
		})
		for _, v := range []float32{res.OutputColor.X, res.OutputColor.Y, res.OutputColor.Z, res.OutputColor.W, res.Normal.X, res.Normal.Y, res.Normal.Z} {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("EvaluateSurfaceMaterial leaked non-finite output: %+v", res)
			}
		}
	})

	// 2. Multi-draw uniform isolation across mid-encoder ring growth + invalid buffer guards + SetDevice + unframed cap.
	t.Run("MultiDrawIsolationUnframedCapAndInvalidBuffers", func(t *testing.T) {
		const size = 64
		beforeSummary := render3d.ResourceSummary()
		sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatal(err)
		}
		defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Retained: true})
		if err != nil {
			t.Fatal(err)
		}
		smr, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
			ColorFormat:         gpu.FormatRGBA8Unorm,
			DepthFormat:         gpu.FormatDepth24Plus,
			Retained:            true,
			InitialRingCapacity: 1, // Force immediate growth between draw 0 and draw 1 in ONE pass!
		})
		if err != nil {
			t.Fatal(err)
		}
		mesh, err := render3d.UploadMesh(nil, dev, smSubdividedQuadMesh(0.45, 0.45, 1, false), render3d.MeshUpload{Retained: true})
		if err != nil {
			t.Fatal(err)
		}
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		// Invalid closed UV2Buffer / TangentBuffer must return ErrInvalidSurfaceMaps.
		closedUV2, err := render3d.UploadUV2Buffer(nil, dev, []math3d.Vec2{{}, {}, {}, {}}, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		_ = closedUV2.Close()

		smr.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if err := smr.Draw(pass, render3d.SurfaceMapDraw{Mesh: mesh, UV2Buffer: closedUV2, Material: render3d.DefaultMaterial()}); !errors.Is(err, render3d.ErrInvalidSurfaceMaps) {
			t.Errorf("closed UV2Buffer Draw = %v, want ErrInvalidSurfaceMaps", err)
		}
		if err := smr.Draw(pass, render3d.SurfaceMapDraw{Mesh: mesh, TangentBuffer: closedUV2, Material: render3d.DefaultMaterial()}); !errors.Is(err, render3d.ErrInvalidSurfaceMaps) {
			t.Errorf("closed TangentBuffer Draw = %v, want ErrInvalidSurfaceMaps", err)
		}

		// Draw red quad on left (slot 0, ring v1) and green quad on right (slot 0, grown ring v2) in ONE pass.
		redMat := render3d.DefaultMaterial()
		redMat.BaseColorFactor = [4]float32{0.9, 0.05, 0.05, 1}
		redMat.EmissiveFactor = [3]float32{1.5, 0, 0}
		greenMat := render3d.DefaultMaterial()
		greenMat.BaseColorFactor = [4]float32{0.05, 0.9, 0.05, 1}
		greenMat.EmissiveFactor = [3]float32{0, 1.5, 0}

		if err := smr.Draw(pass, render3d.SurfaceMapDraw{
			Mesh:     mesh,
			Model:    math3d.Translate(math3d.Vec3{X: -0.5}),
			Material: redMat,
		}); err != nil {
			t.Fatalf("left draw: %v", err)
		}
		if err := smr.Draw(pass, render3d.SurfaceMapDraw{
			Mesh:     mesh,
			Model:    math3d.Translate(math3d.Vec3{X: 0.5}),
			Material: greenMat,
		}); err != nil {
			t.Fatalf("right draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		left := img.RGBAAt(size/4, size/2)
		right := img.RGBAAt(3*size/4, size/2)
		if left.R <= left.G+80 {
			t.Errorf("left draw pixel = %v, want bright red (draw 0 uniform preserved across ring growth)", left)
		}
		if right.G <= right.R+80 {
			t.Errorf("right draw pixel = %v, want bright green (draw 1 uniform in grown ring)", right)
		}

		smr.SetDevice(dev)
		_ = smr.Close()

		// Unframed loop (no BeginFrame) must cap ring growth cleanly without leaking on Close.
		unframed, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
			ColorFormat:         gpu.FormatRGBA8Unorm,
			DepthFormat:         gpu.FormatDepth24Plus,
			InitialRingCapacity: 64,
		})
		if err != nil {
			t.Fatal(err)
		}
		for frame := range 20 {
			fEnc := dev.BeginEncoder()
			fPass := fEnc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			fPass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			for j := range 60 {
				m := redMat
				m.BaseColorFactor[0] = float32((frame+j)%10+1) / 10
				if err := unframed.Draw(fPass, render3d.SurfaceMapDraw{Mesh: mesh, Model: math3d.Mat4Identity(), Material: m}); err != nil {
					t.Fatalf("unframed draw (%d,%d): %v", frame, j, err)
				}
			}
			fPass.End()
			dev.Submit(fEnc.Finish())
			sr.WaitIdle()
		}
		_ = unframed.Close()
		_ = mesh.Close()
		_ = defaults.Close()
		_ = camBuf.Close()

		afterSummary := render3d.ResourceSummary()
		if afterSummary.PipelineCount != beforeSummary.PipelineCount || afterSummary.BufferCount != beforeSummary.BufferCount {
			t.Errorf("unframed resource leak: before=%+v after=%+v", beforeSummary, afterSummary)
		}
	})

	// 3. Mirrored mesh + vertex tangents, DoubleSided back-face normal map, ColoredMesh+UV2+Tangents, DetailAdd/Overlay/Mask.
	t.Run("MirroredTangentsDoubleSidedBackFaceColoredAndDetailModes", func(t *testing.T) {
		const size = 48
		sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = camBuf.Close() }()
		defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Retained: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = defaults.Close() }()
		smr, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = smr.Close() }()

		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		baseQuad := smSubdividedQuadMesh(1, 1, 1, true)
		gpuQuad, err := render3d.UploadMesh(nil, dev, baseQuad, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = gpuQuad.Close() }()
		uv2Buf, err := render3d.UploadUV2Buffer(nil, dev, baseQuad.UV2s, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = uv2Buf.Close() }()
		// Tangents along +X with W = -1 so cross(+Z, +X)*(-1) = -Y (OpenGL/glTF bitangent along -V = +Y? Wait: +Z x +X = +Y, so W=+1 gives B=+Y matching top-left V-down!).
		tangents := make([]math3d.Vec4, len(baseQuad.Positions))
		for i := range tangents {
			tangents[i] = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
		}
		tanBuf := smUploadTangents(t, dev, tangents)

		// Normal map tilted strongly toward +Y (green=255, red=128, blue=180).
		tiltedYNorm, err := render3d.UploadTexture(nil, dev, smSolidImage(8, 8, color.NRGBA{R: 128, G: 255, B: 180, A: 255}), render3d.TextureUpload{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tiltedYNorm.Close() }()

		renderOne := func(d render3d.SurfaceMapDraw) color.RGBA {
			smr.BeginFrame()
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := smr.Draw(pass, d); err != nil {
				t.Fatalf("Draw: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			return sr.Image().RGBAAt(size/2, size/2)
		}

		// 3a. DoubleSided back-face normal map: flip quad 180 deg around Y (so camera views back face, geom_n flipped to +Z, and +Y tilt flips to -Y on back face!).
		// Light from below (-Y, +Z) should illuminate back-face +Y-tilted normal MORE than light from above (+Y, +Z).
		dsMat := render3d.DefaultMaterial()
		dsMat.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
		dsMat.MetallicFactor = 0
		dsMat.RoughnessFactor = 0.8
		dsMat.DoubleSided = true
		dsMat.NormalTexture = tiltedYNorm
		dsMat.NormalScale = 1.0
		backModel := math3d.RotateY(float32(math.Pi))

		lightFromBelow := render3d.MaterialLight{Direction: math3d.Vec3{Y: -0.8, Z: 0.6}.Norm(), Color: math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}}
		lightFromAbove := render3d.MaterialLight{Direction: math3d.Vec3{Y: 0.8, Z: 0.6}.Norm(), Color: math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}}
		backBelow := renderOne(render3d.SurfaceMapDraw{Mesh: gpuQuad, TangentBuffer: tanBuf, Model: backModel, Material: dsMat, Light: lightFromBelow})
		backAbove := renderOne(render3d.SurfaceMapDraw{Mesh: gpuQuad, TangentBuffer: tanBuf, Model: backModel, Material: dsMat, Light: lightFromAbove})
		if backBelow.R <= backAbove.R+25 {
			t.Errorf("DoubleSided back-face normal map bitangent flip mismatch: below=%v above=%v", backBelow, backAbove)
		}

		// Verify CPU EvaluateSurfaceMaterial agrees with back-face direction!
		cpuBelow := render3d.EvaluateSurfaceMaterial(render3d.SurfaceMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Material:        dsMat,
				Normal:          math3d.Vec3{Z: -1},
				Tangent:         math3d.Vec3{X: -1},
				Bitangent:       math3d.Vec3{Y: 1},
				FrontFacing:     false,
				ViewDir:         math3d.Vec3{Z: 1},
				Light:           lightFromBelow,
				NormalSample:    [3]float32{0.5, 1.0, 180.0 / 255.0},
				HasNormalSample: true,
			},
		})
		cpuAbove := render3d.EvaluateSurfaceMaterial(render3d.SurfaceMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Material:        dsMat,
				Normal:          math3d.Vec3{Z: -1},
				Tangent:         math3d.Vec3{X: -1},
				Bitangent:       math3d.Vec3{Y: 1},
				FrontFacing:     false,
				ViewDir:         math3d.Vec3{Z: 1},
				Light:           lightFromAbove,
				NormalSample:    [3]float32{0.5, 1.0, 180.0 / 255.0},
				HasNormalSample: true,
			},
		})
		if !(cpuBelow.SRGB.X > cpuAbove.SRGB.X+0.1) {
			t.Errorf("CPU DoubleSided back-face mismatch: below=%v above=%v", cpuBelow.SRGB, cpuAbove.SRGB)
		}

		// 3b. Mirrored mesh (Scale(-1, 1, 1), Mirrored: true) + vertex tangents: det_sign flips handedness so +Y bitangent stays +Y!
		mirMat := dsMat
		mirMat.DoubleSided = false
		mirModel := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
		mirAbove := renderOne(render3d.SurfaceMapDraw{Mesh: gpuQuad, TangentBuffer: tanBuf, Model: mirModel, Mirrored: true, Material: mirMat, Light: lightFromAbove})
		mirBelow := renderOne(render3d.SurfaceMapDraw{Mesh: gpuQuad, TangentBuffer: tanBuf, Model: mirModel, Mirrored: true, Material: mirMat, Light: lightFromBelow})
		if mirAbove.R <= mirBelow.R+25 {
			t.Errorf("Mirrored tangent det_sign mismatch: above=%v below=%v", mirAbove, mirBelow)
		}

		// 3c. ColoredMesh + UV2Buffer + TangentBuffer combined.
		colored := render3d.ColoredMesh{
			Positions: baseQuad.Positions,
			Normals:   baseQuad.Normals,
			UVs:       baseQuad.UVs,
			Indices:   baseQuad.Indices,
			Colors:    make([]math3d.Vec4, len(baseQuad.Positions)),
		}
		for i := range colored.Colors {
			colored.Colors[i] = math3d.Vec4{X: 1, Y: 0.1, Z: 0.1, W: 1}
		}
		gpuColored, err := render3d.UploadColoredMesh(nil, dev, colored, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = gpuColored.Close() }()
		colMat := render3d.DefaultMaterial()
		colMat.BaseColorFactor = [4]float32{1, 1, 1, 1}
		colMat.NormalTexture = tiltedYNorm
		colMat.SlotUVs.Occlusion = render3d.TextureUV{UVSet: 1}
		colPx := renderOne(render3d.SurfaceMapDraw{
			ColoredMesh:   gpuColored,
			UV2Buffer:     uv2Buf,
			TangentBuffer: tanBuf,
			Model:         math3d.Mat4Identity(),
			Material:      colMat,
			Light:         render3d.MaterialLight{Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), SkyColor: math3d.Vec3One(), GroundColor: math3d.Vec3One()},
		})
		if colPx.R <= colPx.G+60 || colPx.R <= colPx.B+60 {
			t.Errorf("ColoredMesh+UV2+Tangent pixel = %v, want red-tinted vertex color", colPx)
		}

		// 3d. DetailAdd, DetailOverlay, and DetailMask GPU tests.
		detTex, err := render3d.UploadTexture(nil, dev, smSolidImage(8, 8, color.NRGBA{R: 20, G: 220, B: 20, A: 255}), render3d.TextureUpload{SRGB: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = detTex.Close() }()
		maskTex, err := render3d.UploadTexture(nil, dev, smSplitGrayImage(16, 0, 255), render3d.TextureUpload{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = maskTex.Close() }()
		samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = samp.Close() }()

		renderDetail := func(mode render3d.DetailBlendMode) *image.RGBA {
			dm := render3d.DefaultMaterial()
			dm.BaseColorFactor = [4]float32{0.6, 0.1, 0.1, 1}
			dm.MetallicFactor = 0
			dm.RoughnessFactor = 1
			dm.Features.Detail = &render3d.DetailFeature{
				Albedo:        detTex,
				AlbedoSampler: samp,
				Mask:          maskTex,
				MaskSampler:   samp,
				Blend:         mode,
			}
			smr.BeginFrame()
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := smr.Draw(pass, render3d.SurfaceMapDraw{
				Mesh:     gpuQuad,
				Model:    math3d.Mat4Identity(),
				Material: dm,
				Light:    render3d.MaterialLight{Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3{}, SkyColor: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}, GroundColor: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}},
			}); err != nil {
				t.Fatalf("Detail Draw (%v): %v", mode, err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return sr.Image()
		}

		addImg := renderDetail(render3d.DetailAdd)
		addLeft := addImg.RGBAAt(size/4, size/2)
		addRight := addImg.RGBAAt(3*size/4, size/2)
		if addRight.G <= addLeft.G+80 {
			t.Errorf("DetailAdd + DetailMask mismatch: left(mask=0)=%v right(mask=1)=%v", addLeft, addRight)
		}

		ovImg := renderDetail(render3d.DetailOverlay)
		ovLeft := ovImg.RGBAAt(size/4, size/2)
		ovRight := ovImg.RGBAAt(3*size/4, size/2)
		if ovRight.G <= ovLeft.G+10 || ovLeft.R <= ovRight.R+10 {
			t.Errorf("DetailOverlay + DetailMask mismatch: left(mask=0)=%v right(mask=1)=%v", ovLeft, ovRight)
		}
	})

	// 4. Device loss rejection and Retained SetDevice recovery in headless nsgotest.
	t.Run("LostDeviceAndRetainedSetDevice", func(t *testing.T) {
		var (
			smr       *render3d.SurfaceMapRenderer
			camBuf    *gpu.Buffer
			camLayout *gpu.BindGroupLayout
			camBG     *gpu.BindGroup
			defaults  *render3d.MaterialDefaults
			mesh      *render3d.GPUMesh
			firstDev  *gpu.Device
			readyCnt  int
			frameErr  error
		)
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		var camBytes [render3d.CameraUniformSize]byte
		camU := render3d.NewCameraUniform(cam)
		camU.Encode(camBytes[:])

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "sm-lost",
				Style:       core.Style{Width: core.Pt(32), Height: core.Pt(32)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					readyCnt++
					if smr == nil {
						firstDev = dev
						var err error
						camBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
							Label:    "sm-lost.cam",
							Size:     render3d.CameraUniformSize,
							Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
							Data:     camBytes[:],
							Retained: true,
						})
						if err != nil {
							t.Fatalf("CreateBuffer cam: %v", err)
						}
						camLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
							Label:    "sm-lost.cam.layout",
							Retained: true,
							Entries: []gpu.BindGroupLayoutEntry{{
								Binding:    0,
								Visibility: gpu.StageVertex | gpu.StageFragment,
								Type:       gpu.BindingUniform,
							}},
						})
						if err != nil {
							t.Fatalf("CreateBindGroupLayoutDesc cam: %v", err)
						}
						camBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
							Label:  "sm-lost.cam.bg",
							Layout: camLayout,
							Entries: []gpu.BindGroupEntry{{
								Binding: 0,
								Buffer:  camBuf,
								Size:    render3d.CameraUniformSize,
							}},
						})
						if err != nil {
							t.Fatalf("CreateBindGroupDesc cam: %v", err)
						}
						defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
						if err != nil {
							t.Fatalf("NewMaterialDefaults: %v", err)
						}
						smr, err = render3d.NewSurfaceMapRenderer(cx, dev, camLayout, defaults, render3d.SurfaceMapRendererOptions{
							ColorFormat: dev.SurfaceFormat(),
							DepthFormat: gpu.FormatDepth24Plus,
							Retained:    true,
						})
						if err != nil {
							t.Fatalf("NewSurfaceMapRenderer: %v", err)
						}
						mesh, err = render3d.UploadMesh(cx, dev, smSubdividedQuadMesh(1, 1, 1, false), render3d.MeshUpload{Retained: true})
						if err != nil {
							t.Fatalf("UploadMesh: %v", err)
						}
					} else {
						smr.SetDevice(dev)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					frame.Device().WriteBuffer(camBuf, 0, camBytes[:])
					smr.BeginFrame()
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
					pass.ClearColor(core.RGB(0x000000))
					pass.ClearDepth(1)
					pass.SetBindGroup(render3d.CameraGroup, camBG)
					m := render3d.DefaultMaterial()
					m.EmissiveFactor = [3]float32{0, 2, 0}
					frameErr = smr.Draw(pass, render3d.SurfaceMapDraw{Mesh: mesh, Model: math3d.Mat4Identity(), Material: m})
					pass.End()
					frame.Submit()
				},
			})
		}, nsgotest.Size(32, 32), nsgotest.ManualFrames())

		app.Advance(16 * time.Millisecond)
		if frameErr != nil {
			t.Fatalf("initial frame error: %v", frameErr)
		}
		app.TriggerGPUDeviceLost("id:sm-lost", nsgotest.GPULostContextLost, "simulated loss")
		if smr.Valid() {
			t.Error("SurfaceMapRenderer still Valid while device is lost")
		}
		if _, err := render3d.NewSurfaceMapRenderer(nil, firstDev, camLayout, defaults, render3d.SurfaceMapRendererOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
			t.Errorf("NewSurfaceMapRenderer on lost device = %v, want ErrDeviceLost", err)
		}
		app.RestoreGPUDevice("id:sm-lost")
		app.Advance(16 * time.Millisecond)
		if readyCnt < 2 {
			t.Fatalf("OnReady count after device loss = %d, want >= 2", readyCnt)
		}
		if frameErr != nil {
			t.Fatalf("post-recovery frame error: %v", frameErr)
		}
		img, err := app.GPUReadPixels("id:sm-lost")
		if err != nil {
			t.Fatalf("GPUReadPixels after recovery: %v", err)
		}
		px := img.RGBAAt(16, 16)
		if px.G < 120 {
			t.Errorf("post-recovery pixel = %v, want green surface", px)
		}
	})
}
