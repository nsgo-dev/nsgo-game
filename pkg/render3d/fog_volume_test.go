package render3d_test

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestFogVolumeValidation(t *testing.T) {
	base := render3d.FogVolume{
		Shape:         render3d.FogEllipsoid,
		Transform:     math3d.Mat4Identity(),
		Density:       0.3,
		Color:         [3]float32{0.5, 0.6, 0.7},
		Emission:      [3]float32{0.1, 0.05, 0},
		HeightFalloff: 0.2,
		EdgeFade:      0.1,
		Anisotropy:    0.4,
	}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	if base.Shape.String() != "ellipsoid" || render3d.FogBox.String() != "box" || render3d.FogCylinder.String() != "cylinder" || render3d.FogVolumeShape(99).String() != "unknown" {
		t.Fatalf("unexpected FogVolumeShape.String() values")
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cases := []struct {
		name   string
		mutate func(*render3d.FogVolume)
	}{
		{"bad shape", func(v *render3d.FogVolume) { v.Shape = 99 }},
		{"nan density", func(v *render3d.FogVolume) { v.Density = nan }},
		{"inf density", func(v *render3d.FogVolume) { v.Density = inf }},
		{"neg density", func(v *render3d.FogVolume) { v.Density = -0.1 }},
		{"neg height falloff", func(v *render3d.FogVolume) { v.HeightFalloff = -0.1 }},
		{"nan height falloff", func(v *render3d.FogVolume) { v.HeightFalloff = nan }},
		{"neg edge fade", func(v *render3d.FogVolume) { v.EdgeFade = -0.1 }},
		{"inf edge fade", func(v *render3d.FogVolume) { v.EdgeFade = inf }},
		{"anisotropy > 1", func(v *render3d.FogVolume) { v.Anisotropy = 1.01 }},
		{"anisotropy < -1", func(v *render3d.FogVolume) { v.Anisotropy = -1.01 }},
		{"nan anisotropy", func(v *render3d.FogVolume) { v.Anisotropy = nan }},
		{"neg color", func(v *render3d.FogVolume) { v.Color[1] = -0.1 }},
		{"nan color", func(v *render3d.FogVolume) { v.Color[2] = nan }},
		{"neg emission", func(v *render3d.FogVolume) { v.Emission[0] = -0.1 }},
		{"inf emission", func(v *render3d.FogVolume) { v.Emission[0] = inf }},
		{"zero transform", func(v *render3d.FogVolume) { v.Transform = math3d.Mat4{} }},
		{"flattened transform", func(v *render3d.FogVolume) { v.Transform = math3d.Scale(math3d.Vec3{X: 2, Y: 0, Z: 2}) }},
		{"near-singular inverse overflow", func(v *render3d.FogVolume) { v.Transform = math3d.Scale(math3d.Vec3{X: 1e-39, Y: 1, Z: 1}) }},
		{"nan transform", func(v *render3d.FogVolume) { v.Transform[12] = nan }},
	}
	for _, tc := range cases {
		v := base
		tc.mutate(&v)
		if err := v.Validate(); !errors.Is(err, render3d.ErrInvalidFog) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidFog", tc.name, err)
		}
		san := v.Sanitized()
		if err := san.Validate(); err != nil {
			t.Errorf("%s: Sanitized().Validate() = %v", tc.name, err)
		}
	}

	// Negative scale (mirror) is invertible and valid.
	mirrored := base
	mirrored.Transform = math3d.Scale(math3d.Vec3{X: -3, Y: 2, Z: 4})
	if err := mirrored.Validate(); err != nil {
		t.Fatalf("mirrored transform should be valid: %v", err)
	}

	// Pass options validation.
	if err := (render3d.FogVolumePassOptions{MaxVolumes: render3d.MaxFogVolumes + 1}).Validate(); !errors.Is(err, render3d.ErrInvalidFog) {
		t.Fatalf("MaxVolumes over cap = %v, want ErrInvalidFog", err)
	}
	if err := (render3d.FogVolumePassOptions{ShadowSamples: -1}).Validate(); !errors.Is(err, render3d.ErrInvalidFog) {
		t.Fatalf("negative ShadowSamples = %v, want ErrInvalidFog", err)
	}
	if err := (render3d.FogVolumePassOptions{ShadowSamples: render3d.MaxFogVolumeShadowSamples + 1}).Validate(); !errors.Is(err, render3d.ErrInvalidFog) {
		t.Fatalf("excessive ShadowSamples = %v, want ErrInvalidFog", err)
	}
	if err := (render3d.FogVolumePassOptions{ColorFormat: gpu.FormatDepth32Float}).Validate(); !errors.Is(err, render3d.ErrInvalidFog) {
		t.Fatalf("depth ColorFormat = %v, want ErrInvalidFog", err)
	}
}

func TestFogVolumeCPUReference(t *testing.T) {
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
	}

	t.Run("box_constant_density", func(t *testing.T) {
		// Box centered at (0, 0, -5), size 4x2x6 -> z in [-8, -2].
		v := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 2, Z: 6})),
			Density:   0.25,
			Color:     [3]float32{0.6, 0.7, 0.8},
		}
		ro := math3d.Vec3{X: 0, Y: 0, Z: 0}
		rd := math3d.Vec3{X: 0, Y: 0, Z: -1}
		ev := v.EvaluateRay(ro, rd, float32(math.Inf(1)), lights)
		fogApprox(t, "tEnter", ev.TEnter, 2, 1e-4)
		fogApprox(t, "tExit", ev.TExit, 8, 1e-4)
		fogApprox(t, "tau", ev.OpticalDepth, 0.25*6, 1e-4)
		wantT := float32(math.Exp(-1.5))
		fogApprox(t, "transmittance", ev.Transmittance, wantT, 1e-4)
		fogApprox(t, "rad.X", ev.Radiance.X, 0.6*(1-wantT), 1e-4)

		// Clipped at opaque wall z = -4 (distance 4): segment [2, 4] of length 2.
		cut := v.EvaluateRay(ro, rd, 4, lights)
		fogApprox(t, "cut tau", cut.OpticalDepth, 0.25*2, 1e-4)

		// Opaque wall in front of volume (distance 1): zero fog.
		blocked := v.EvaluateRay(ro, rd, 1, lights)
		fogApprox(t, "blocked tau", blocked.OpticalDepth, 0, 1e-6)
		fogApprox(t, "blocked T", blocked.Transmittance, 1, 1e-6)

		// Camera inside volume at (0, 0, -4): segment [0, 4] of length 4.
		inside := v.EvaluateRay(math3d.Vec3{Z: -4}, rd, float32(math.Inf(1)), lights)
		fogApprox(t, "inside tEnter", inside.TEnter, 0, 1e-4)
		fogApprox(t, "inside tExit", inside.TExit, 4, 1e-4)
		fogApprox(t, "inside tau", inside.OpticalDepth, 0.25*4, 1e-4)

		// Miss ray above box.
		miss := v.EvaluateRay(math3d.Vec3{Y: 5}, rd, float32(math.Inf(1)), lights)
		fogApprox(t, "miss T", miss.Transmittance, 1, 1e-6)
	})

	t.Run("ellipsoid_and_cylinder_chords", func(t *testing.T) {
		// Ellipsoid centered at (0,0,-5) with diameters (4, 2, 6) -> radii (2, 1, 3).
		ell := render3d.FogVolume{
			Shape:     render3d.FogEllipsoid,
			Transform: math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 2, Z: 6})),
			Density:   0.5,
			Color:     [3]float32{1, 1, 1},
		}
		ev := ell.EvaluateRay(math3d.Vec3{}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "ellipsoid center chord", ev.TExit-ev.TEnter, 6, 1e-4)

		// Off-center ray at x = 1 (half of x-radius 2): z chord = 2 * 3 * sqrt(1 - 0.25) = 3*sqrt(3).
		off := ell.EvaluateRay(math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "ellipsoid off-center chord", off.TExit-off.TEnter, float32(3*math.Sqrt(3)), 1e-3)

		// Cylinder centered at (0,0,-5), radius 2 (scaleX=scaleZ=4), height 3 (scaleY=3).
		cyl := render3d.FogVolume{
			Shape:     render3d.FogCylinder,
			Transform: math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 3, Z: 4})),
			Density:   0.5,
			Color:     [3]float32{1, 1, 1},
		}
		// Horizontal ray at y=1.0 (inside [-1.5, 1.5]) passes through full diameter 4.
		hc := cyl.EvaluateRay(math3d.Vec3{Y: 1}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "cylinder horiz chord", hc.TExit-hc.TEnter, 4, 1e-4)
		// Vertical ray straight down through center passes through height 3.
		vc := cyl.EvaluateRay(math3d.Vec3{Y: 5, Z: -5}, math3d.Vec3{Y: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "cylinder vert chord", vc.TExit-vc.TEnter, 3, 1e-4)
		// Ray just outside cap (y = 1.6) misses.
		mc := cyl.EvaluateRay(math3d.Vec3{Y: 1.6}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "cylinder cap miss", mc.OpticalDepth, 0, 1e-6)
	})

	t.Run("height_falloff_edge_fade_emission_phase", func(t *testing.T) {
		v := render3d.FogVolume{
			Shape:         render3d.FogBox,
			Transform:     math3d.Translate(math3d.Vec3{Y: 2, Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 4, Z: 4})),
			Density:       0.6,
			Color:         [3]float32{0.5, 0.6, 0.7},
			Emission:      [3]float32{0.2, 0.8, 0.3},
			HeightFalloff: 0.75,
		}
		// Horizontal ray near bottom (y = 0.2, h = 0.2) vs near top (y = 3.8, h = 3.8).
		low := v.EvaluateRay(math3d.Vec3{Y: 0.2}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		high := v.EvaluateRay(math3d.Vec3{Y: 3.8}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		wantLow := float32(0.6 * 4 * math.Exp(-0.75*0.2))
		wantHigh := float32(0.6 * 4 * math.Exp(-0.75*3.8))
		fogApprox(t, "low height tau", low.OpticalDepth, wantLow, 1e-3)
		fogApprox(t, "high height tau", high.OpticalDepth, wantHigh, 1e-3)
		if !(low.OpticalDepth > high.OpticalDepth*5) {
			t.Fatalf("expected strong bottom density: low=%v high=%v", low.OpticalDepth, high.OpticalDepth)
		}

		// Vertical ray from top to bottom integrates closed-form integral (1 - exp(-k*H)) / k.
		vert := v.EvaluateRay(math3d.Vec3{Y: 10, Z: -5}, math3d.Vec3{Y: -1}, float32(math.Inf(1)), lights)
		wantVert := float32(0.6 * (1 - math.Exp(-0.75*4)) / 0.75)
		fogApprox(t, "vertical height integral", vert.OpticalDepth, wantVert, 1e-3)

		// Emission works even with zero lights.
		dark := v.EvaluateRay(math3d.Vec3{Y: 0.5}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), render3d.LightRig{})
		if !(dark.Radiance.Y > 0.1) {
			t.Fatalf("expected green emission in dark scene, got %v", dark.Radiance)
		}

		// EdgeFade reduces density near silhouette relative to center.
		vFade := v
		vFade.HeightFalloff = 0
		vFade.EdgeFade = 0.4
		center := vFade.EvaluateRay(math3d.Vec3{Y: 2}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		grazing := vFade.EvaluateRay(math3d.Vec3{X: 1.9, Y: 2}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		if !(grazing.OpticalDepth < center.OpticalDepth*0.25) {
			t.Fatalf("expected strong edge fade near boundary: center=%v grazing=%v", center.OpticalDepth, grazing.OpticalDepth)
		}

		// Henyey-Greenstein phase function.
		fogApprox(t, "isotropic phase", render3d.FogVolumePhaseHG(0.5, 0), 1.0, 1e-5)
		fwd := render3d.FogVolumePhaseHG(1.0, 0.6)
		back := render3d.FogVolumePhaseHG(-1.0, 0.6)
		if !(fwd > back*5) {
			t.Fatalf("expected forward scattering peak: fwd=%v back=%v", fwd, back)
		}
		if f := render3d.FogVolumePhaseHG(1.0, 1.0); math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) || !(f > 0) {
			t.Fatalf("extreme anisotropy must remain finite and positive: %v", f)
		}

		// Negative-scale mirrored transform matches positive transform identically.
		vMirror := v
		vMirror.Transform = math3d.Translate(math3d.Vec3{Y: 2, Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: -4, Y: 4, Z: 4}))
		evPos := v.EvaluateRay(math3d.Vec3{X: 0.5, Y: 1}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		evNeg := vMirror.EvaluateRay(math3d.Vec3{X: 0.5, Y: 1}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), lights)
		fogApprox(t, "mirrored tau", evNeg.OpticalDepth, evPos.OpticalDepth, 1e-4)

		// Non-finite shadowVis and extreme-scale transforms never produce NaN.
		dirLights := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{Z: -1},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 1,
			}},
		}
		evNaNShadow := v.EvaluateRayShadowed(math3d.Vec3{Y: 1}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), dirLights, float32(math.NaN()))
		if math.IsNaN(float64(evNaNShadow.Radiance.X)) || math.IsNaN(float64(evNaNShadow.Radiance.Y)) || math.IsNaN(float64(evNaNShadow.Radiance.Z)) {
			t.Fatalf("NaN shadowVis leaked into radiance: %+v", evNaNShadow)
		}
		for _, shape := range []render3d.FogVolumeShape{render3d.FogBox, render3d.FogEllipsoid, render3d.FogCylinder} {
			tiny := v
			tiny.Shape = shape
			tiny.Transform = math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 1e-20, Y: 1e-20, Z: 1e-20}))
			if t0, t1, hit := tiny.IntersectRay(math3d.Vec3{}, math3d.Vec3{Z: -1}); hit && (math.IsNaN(float64(t0)) || math.IsNaN(float64(t1))) {
				t.Fatalf("tiny %s IntersectRay produced NaN: t0=%v t1=%v", shape, t0, t1)
			}
			evTiny := tiny.EvaluateRay(math3d.Vec3{}, math3d.Vec3{Z: -1}, float32(math.Inf(1)), dirLights)
			if math.IsNaN(float64(evTiny.TEnter)) || math.IsNaN(float64(evTiny.TExit)) || math.IsNaN(float64(evTiny.Radiance.X)) {
				t.Fatalf("tiny %s EvaluateRay produced NaN: %+v", shape, evTiny)
			}
		}
	})
}

const (
	fvTestW = 128
	fvTestH = 96
)

// fvRenderScene renders optional opaque boxes + fog volumes into an offscreen RGBA16Float HDR target + Depth32Float,
// then tone-maps (ToneMapNone -> linear_to_srgb) into the swapchain and returns the captured *image.RGBA.
func fvRenderScene(t *testing.T, opts []nsgotest.Option, cam *scene3d.Camera, lights render3d.LightRig, clearCol core.Color, opaqueVerts []float32, volumes []render3d.FogVolume, passOpts render3d.FogVolumePassOptions, shadowCasterMesh *render3d.Mesh, shadowCasterModel math3d.Mat4, shadowCfg *render3d.DirectionalShadowConfig) *image.RGBA {
	t.Helper()
	var (
		hdr       *render3d.HDRTarget
		sp        *post3dScenePipeline
		vb        *gpu.Buffer
		vertCount uint32
		fvPass    *render3d.FogVolumePass
		tmPass    *render3d.ToneMapPass
		shadowMap *render3d.DirectionalShadowMap
		casterGPU *render3d.GPUMesh
	)

	if passOpts.ColorFormat == gpu.FormatUndefined {
		passOpts.ColorFormat = gpu.FormatRGBA16Float
	}

	allOpts := append([]nsgotest.Option{nsgotest.Size(fvTestW, fvTestH), nsgotest.ManualFrames()}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "viewport",
			Style:  core.Style{Width: core.Pt(fvTestW), Height: core.Pt(fvTestH)},
			OnReady: func(dev *gpu.Device) {
				var err error
				hdr, err = render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{
					Label:       "fv.hdr",
					Width:       fvTestW,
					Height:      fvTestH,
					DepthFormat: gpu.FormatDepth32Float,
				})
				if err != nil {
					t.Fatalf("NewHDRTarget: %v", err)
				}
				sp = newPost3dScenePipeline(t, cx, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float)
				if len(opaqueVerts) > 0 {
					vb, err = dev.CreateBuffer(cx, gpu.BufferDesc{
						Label: "fv.opaque.vb",
						Size:  uint64(len(opaqueVerts) * 4),
						Usage: gpu.UsageVertex,
						Data:  post3dPackFloats(opaqueVerts),
					})
					if err != nil {
						t.Fatalf("CreateBuffer: %v", err)
					}
					vertCount = uint32(len(opaqueVerts) / 10)
				}
				fvPass, err = render3d.NewFogVolumePass(cx, dev, passOpts)
				if err != nil {
					t.Fatalf("NewFogVolumePass: %v", err)
				}
				tmPass, err = render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{
					Label:        "fv.tonemap",
					TargetFormat: dev.SurfaceFormat(),
				})
				if err != nil {
					t.Fatalf("NewToneMapPass: %v", err)
				}
				if shadowCfg != nil && shadowCasterMesh != nil {
					shadowMap, err = render3d.NewDirectionalShadowMap(cx, dev, render3d.ShadowMapOptions{
						Label:      "fv.shadow",
						Resolution: 128,
						PCFKernel:  render3d.ShadowFilterHard,
						CullMode:   gpu.CullNone,
					})
					if err != nil {
						t.Fatalf("NewDirectionalShadowMap: %v", err)
					}
					casterGPU, err = render3d.UploadMesh(cx, dev, *shadowCasterMesh, render3d.MeshUpload{Label: "fv.caster"})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				dev := frame.Device()
				// Optional directional shadow pass.
				if shadowMap != nil && shadowCfg != nil {
					if _, err := shadowMap.Update(dev, *shadowCfg); err != nil {
						t.Fatalf("shadowMap.Update: %v", err)
					}
					if spass := shadowMap.BeginShadowPass(dev, frame); spass != nil {
						shadowMap.DrawCaster(spass, casterGPU, shadowCasterModel)
						spass.End()
					}
				}

				// Opaque pass into HDR color + Depth32Float.
				sp.cam.WriteCamera(cam)
				opPass := frame.BeginRenderPass(gpu.RenderPassDesc{
					Label: "fv.opaque",
					ColorAttachments: []gpu.ColorAttachment{{
						Texture:    hdr.ColorTexture(),
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: clearCol,
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						Texture:      hdr.DepthTexture(),
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreStore,
						ClearDepth:   1.0,
					},
				})
				if opPass != nil {
					if vb != nil && vertCount > 0 {
						opPass.SetPipeline(sp.pipe)
						opPass.SetBindGroup(render3d.CameraGroup, sp.cam.BindGroup())
						opPass.SetVertexBuffer(0, vb, 0)
						opPass.Draw(vertCount, 0)
					}
					opPass.End()
				}

				// Local fog volumes pass sampling hdr.DepthTexture().
				if _, err := fvPass.Prepare(dev, cam, fvTestW, fvTestH, lights, shadowMap, volumes); err != nil {
					t.Fatalf("FogVolumePass.Prepare: %v", err)
				}
				if err := fvPass.Apply(dev, frame, hdr.ColorTexture(), hdr.DepthTexture()); err != nil {
					t.Fatalf("FogVolumePass.Apply: %v", err)
				}

				// Tone map (ToneMapNone -> exact linear_to_srgb) to swapchain.
				p1 := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "fv.tonemap"})
				p1.ClearColor(core.RGB(0x000000))
				if err := tmPass.DrawTarget(p1, dev, hdr, render3d.ToneMapOptions{
					Operator: render3d.ToneMapNone,
					Exposure: 1.0,
				}); err != nil {
					t.Fatalf("ToneMapPass.DrawTarget: %v", err)
				}
				p1.End()
				frame.Submit()
			},
		})
	}, allOpts...)
	app.Advance(16 * time.Millisecond)
	captured, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return captured
}

func fvPixelRay(cam *scene3d.Camera, w, h, px, py int) (ro, rd math3d.Vec3) {
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		panic("non-invertible camera")
	}
	u := (float32(px) + 0.5) / float32(w)
	v := (float32(py) + 0.5) / float32(h)
	ndcX := u*2 - 1
	ndcY := 1 - v*2
	pNearH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
	pFarH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
	ro = math3d.Vec3{X: pNearH.X / pNearH.W, Y: pNearH.Y / pNearH.W, Z: pNearH.Z / pNearH.W}
	pFar := math3d.Vec3{X: pFarH.X / pFarH.W, Y: pFarH.Y / pFarH.W, Z: pFarH.Z / pFarH.W}
	rd = pFar.Sub(ro).Norm()
	return ro, rd
}

func TestFogVolumeGPUMatchesCPUAndGoldens(t *testing.T) {
	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}

	aspect := float32(fvTestW) / float32(fvTestH)
	clearCol := core.RGB(0x0a0f1a)
	clearLinear := math3d.Vec3{X: float32(0x0a) / 255.0, Y: float32(0x0f) / 255.0, Z: float32(0x1a) / 255.0}

	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.35, Y: 0.4, Z: 0.5}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.3, Y: -0.7, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1.0, Y: 0.92, Z: 0.8},
			Intensity: 1.2,
		}},
	}

	// Backdrop floor + wall for depth-cut and camera-inside tests.
	var cutGeom []float32
	// Floor below y = -1.5.
	cutGeom = post3dAppendBox(cutGeom, math3d.Vec3{Y: -1.6, Z: -5}, math3d.Vec3{X: 6, Y: 0.1, Z: 6}, [3]float32{0.18, 0.2, 0.22}, 1.0)
	// Vertical red pillar on the right half cutting right through the center of the fog volume at z = -4.5.
	cutGeom = post3dAppendBox(cutGeom, math3d.Vec3{X: 0.8, Y: 0, Z: -4.5}, math3d.Vec3{X: 0.7, Y: 1.5, Z: 0.5}, [3]float32{0.65, 0.14, 0.12}, 1.0)

	var insideGeom []float32
	// Distant warm-lit pillar visible from inside the fog volume.
	insideGeom = post3dAppendBox(insideGeom, math3d.Vec3{X: 0, Y: 0, Z: -3.5}, math3d.Vec3{X: 0.8, Y: 1.2, Z: 0.4}, [3]float32{0.85, 0.45, 0.15}, 1.0)

	cases := []struct {
		name      string
		golden    string
		camPos    math3d.Vec3
		camTarget math3d.Vec3
		opaque    []float32
		vol       render3d.FogVolume
		checkCPU  bool
	}{
		{
			name:      "box",
			golden:    "fog_volume_box",
			camPos:    math3d.Vec3{X: 0, Y: 0.8, Z: 2.5},
			camTarget: math3d.Vec3{X: 0, Y: 0, Z: -5},
			vol: render3d.FogVolume{
				Shape:         render3d.FogBox,
				Transform:     math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.RotateY(0.35)).Mul(math3d.Scale(math3d.Vec3{X: 4.5, Y: 3.0, Z: 4.0})),
				Density:       0.45,
				Color:         [3]float32{0.55, 0.72, 0.85},
				HeightFalloff: 0.45,
				EdgeFade:      0.18,
				Anisotropy:    0.35,
			},
			checkCPU: true,
		},
		{
			name:      "ellipsoid",
			golden:    "fog_volume_ellipsoid",
			camPos:    math3d.Vec3{X: 0, Y: 0.4, Z: 2.5},
			camTarget: math3d.Vec3{X: 0, Y: 0, Z: -5},
			vol: render3d.FogVolume{
				Shape:      render3d.FogEllipsoid,
				Transform:  math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 5.0, Y: 3.2, Z: 4.0})),
				Density:    0.55,
				Color:      [3]float32{0.4, 0.5, 0.85},
				Emission:   [3]float32{0.18, 0.06, 0.35},
				EdgeFade:   0.25,
				Anisotropy: 0.5,
			},
			checkCPU: true,
		},
		{
			name:      "cylinder",
			golden:    "fog_volume_cylinder",
			camPos:    math3d.Vec3{X: 0, Y: 0.6, Z: 2.5},
			camTarget: math3d.Vec3{X: 0, Y: 0, Z: -5},
			vol: render3d.FogVolume{
				Shape:         render3d.FogCylinder,
				Transform:     math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 3.6, Y: 4.0, Z: 3.6})),
				Density:       0.5,
				Color:         [3]float32{0.45, 0.78, 0.62},
				Emission:      [3]float32{0.04, 0.14, 0.08},
				HeightFalloff: 0.35,
				EdgeFade:      0.2,
				Anisotropy:    0.2,
			},
			checkCPU: true,
		},
		{
			name:      "cut_by_geometry",
			golden:    "fog_volume_cut_by_geometry",
			camPos:    math3d.Vec3{X: 0, Y: 0.5, Z: 1.5},
			camTarget: math3d.Vec3{X: 0, Y: 0, Z: -5},
			opaque:    cutGeom,
			vol: render3d.FogVolume{
				Shape:         render3d.FogBox,
				Transform:     math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 5.0, Y: 3.0, Z: 4.0})),
				Density:       0.55,
				Color:         [3]float32{0.6, 0.82, 0.92},
				HeightFalloff: 0.2,
				EdgeFade:      0.15,
			},
		},
		{
			name:      "camera_inside",
			golden:    "fog_volume_camera_inside",
			camPos:    math3d.Vec3{X: 0, Y: 0, Z: 0},
			camTarget: math3d.Vec3{X: 0, Y: 0, Z: -5},
			opaque:    insideGeom,
			vol: render3d.FogVolume{
				Shape:      render3d.FogBox,
				Transform:  math3d.Scale(math3d.Vec3{X: 10, Y: 6, Z: 12}),
				Density:    0.32,
				Color:      [3]float32{0.55, 0.75, 0.82},
				Emission:   [3]float32{0.05, 0.12, 0.16},
				EdgeFade:   0.1,
				Anisotropy: 0.25,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cam := scene3d.NewPerspectiveCamera(tc.camPos, math3d.DegToRad(55), aspect, 0.1, 80)
			cam.LookAt(tc.camTarget, math3d.Vec3Up())

			var fullImg *image.RGBA
			for _, prof := range profiles {
				img := fvRenderScene(t, prof.opts, cam, lights, clearCol, tc.opaque, []render3d.FogVolume{tc.vol}, render3d.FogVolumePassOptions{}, nil, math3d.Mat4Identity(), nil)
				if prof.name == "full" {
					fullImg = img
					fogAssertGolden(t, tc.golden, img)
				} else {
					// Full and NoGPUCompute profiles must produce identical pixels.
					diffCount := 0
					for y := range fvTestH {
						for x := range fvTestW {
							if fullImg.RGBAAt(x, y) != img.RGBAAt(x, y) {
								diffCount++
							}
						}
					}
					if diffCount > 0 {
						t.Errorf("%s: full vs webgl2-gles3 differed at %d pixels", tc.name, diffCount)
					}
				}
			}

			// Verify unoccluded shapes match the pure-Go CPU reference across interior & edge pixels.
			if tc.checkCPU {
				samplePts := [][2]int{
					{fvTestW / 2, fvTestH / 2},
					{fvTestW / 2, fvTestH * 2 / 3},
					{fvTestW/2 + 12, fvTestH / 2},
					{fvTestW/2 - 12, fvTestH/2 - 8},
				}
				for _, pt := range samplePts {
					ro, rd := fvPixelRay(cam, fvTestW, fvTestH, pt[0], pt[1])
					ev := tc.vol.EvaluateRay(ro, rd, float32(math.Inf(1)), lights)
					want := fogSRGB(ev.Composite(clearLinear))
					fogAssertPixelNear(t, fullImg, pt[0], pt[1], want, 3)
				}
			}

			// Verify depth cutting: right side (pillar at z=-4.5) must show significantly less fog than left side (full volume depth).
			if tc.name == "cut_by_geometry" {
				leftPx := fullImg.RGBAAt(fvTestW/2-22, fvTestH/2)
				pillarPx := fullImg.RGBAAt(fvTestW/2+16, fvTestH/2)
				if pillarPx.R <= pillarPx.B {
					t.Errorf("expected red pillar visible through clipped fog on right, got %v", pillarPx)
				}
				if leftPx.B <= leftPx.R {
					t.Errorf("expected blue-tinted fog on unoccluded left half, got %v", leftPx)
				}
			}

			// Verify camera-inside covers corners of the screen (not clipped by near plane).
			if tc.name == "camera_inside" {
				corner := fullImg.RGBAAt(4, 4)
				clearPx := fogSRGB(clearLinear)
				if corner.G <= clearPx.G+20 {
					t.Errorf("camera inside volume failed to fog screen corner: got %v vs clear %v", corner, clearPx)
				}
			}
		})
	}
}

func TestFogVolumeGPULightShaftsSortingAndEdgeCases(t *testing.T) {
	aspect := float32(fvTestW) / float32(fvTestH)
	clearCol := core.RGB(0x050508)
	clearLinear := math3d.Vec3{X: float32(0x05) / 255.0, Y: float32(0x05) / 255.0, Z: float32(0x08) / 255.0}

	t.Run("directional_shadow_light_shafts", func(t *testing.T) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(55), aspect, 0.1, 60)
		cam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())

		sunDir := math3d.Vec3{Y: -1}.Norm()
		lights := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: sunDir,
				Color:     math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.8},
				Intensity: 2.0,
			}},
		}
		// Roof slab blocking light over the LEFT half (x in [-4, 0], y = 4, z in [-8, -2]).
		casterMesh := render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -4, Y: 0, Z: -3}, {X: 0, Y: 0, Z: -3}, {X: 0, Y: 0, Z: 3}, {X: -4, Y: 0, Z: 3},
			},
			Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
			UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
			Indices: []uint32{0, 2, 1, 0, 3, 2},
		}
		casterModel := math3d.Translate(math3d.Vec3{Y: 4, Z: -5})
		shadowCfg := render3d.DirectionalShadowConfig{
			Direction:  sunDir,
			Target:     math3d.Vec3{Z: -5},
			OrthoSize:  12,
			DepthRange: 20,
			Resolution: 128,
			DepthBias:  0.002,
			PCFKernel:  render3d.ShadowFilterHard,
			Strength:   1.0,
		}
		vol := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: math3d.Translate(math3d.Vec3{Z: -5}).Mul(math3d.Scale(math3d.Vec3{X: 6, Y: 3, Z: 4})),
			Density:   0.5,
			Color:     [3]float32{0.8, 0.8, 0.8},
		}

		img := fvRenderScene(t, nil, cam, lights, clearCol, nil, []render3d.FogVolume{vol}, render3d.FogVolumePassOptions{ShadowSamples: 6}, &casterMesh, casterModel, &shadowCfg)
		shadowedSide := img.RGBAAt(fvTestW/4, fvTestH/2)
		litSide := img.RGBAAt(fvTestW*3/4, fvTestH/2)
		if int(litSide.R) < int(shadowedSide.R)+60 {
			t.Fatalf("expected directional light shaft contrast: shadowed=%v lit=%v", shadowedSide, litSide)
		}
	})

	t.Run("back_to_front_sorting_and_cap_and_zero_fast_path", func(t *testing.T) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(55), aspect, 0.1, 60)
		cam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
		lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1}}

		// Zero volumes leaves clear color untouched.
		emptyImg := fvRenderScene(t, nil, cam, lights, clearCol, nil, nil, render3d.FogVolumePassOptions{}, nil, math3d.Mat4Identity(), nil)
		wantClear := fogSRGB(clearLinear)
		fogAssertPixelNear(t, emptyImg, fvTestW/2, fvTestH/2, wantClear, 2)

		// Near red volume (z=-3) and far blue volume (z=-7): submitted near-first, must sort back-to-front so red dominates front.
		nearRed := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: math3d.Translate(math3d.Vec3{Z: -3}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 4, Z: 2})),
			Density:   1.5,
			Color:     [3]float32{0.9, 0.05, 0.05},
		}
		farBlue := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: math3d.Translate(math3d.Vec3{Z: -7}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 4, Z: 2})),
			Density:   1.5,
			Color:     [3]float32{0.05, 0.1, 0.9},
		}
		imgAB := fvRenderScene(t, nil, cam, lights, clearCol, nil, []render3d.FogVolume{nearRed, farBlue}, render3d.FogVolumePassOptions{}, nil, math3d.Mat4Identity(), nil)
		imgBA := fvRenderScene(t, nil, cam, lights, clearCol, nil, []render3d.FogVolume{farBlue, nearRed}, render3d.FogVolumePassOptions{}, nil, math3d.Mat4Identity(), nil)
		cAB := imgAB.RGBAAt(fvTestW/2, fvTestH/2)
		cBA := imgBA.RGBAAt(fvTestW/2, fvTestH/2)
		if cAB != cBA {
			t.Fatalf("submission order changed composited result: AB=%v BA=%v", cAB, cBA)
		}
		if cAB.R <= cAB.B {
			t.Fatalf("expected nearer red volume to dominate over farther blue volume, got %v", cAB)
		}

		// MaxVolumes cap keeps the closest visible volumes deterministically in back-to-front order.
		farGreen := render3d.FogVolume{
			Shape:     render3d.FogBox,
			Transform: math3d.Translate(math3d.Vec3{Z: -11}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 4, Z: 2})),
			Density:   1.5,
			Color:     [3]float32{0.05, 0.9, 0.05},
		}
		cappedImg := fvRenderScene(t, nil, cam, lights, clearCol, nil, []render3d.FogVolume{farGreen, farBlue, nearRed}, render3d.FogVolumePassOptions{MaxVolumes: 1}, nil, math3d.Mat4Identity(), nil)
		cCap := cappedImg.RGBAAt(fvTestW/2, fvTestH/2)
		if cCap.R <= cCap.G || cCap.R <= cCap.B {
			t.Fatalf("MaxVolumes=1 should retain closest nearRed volume, got %v", cCap)
		}
	})
}

func TestFogVolumePassLifecycleAndSlotStability(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	fvPass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		Label:       "fv.lifecycle",
		ColorFormat: gpu.FormatRGBA16Float,
		MaxVolumes:  4,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(55), 1, 0.1, 60)
	cam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
	lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1}}

	activeVol := render3d.FogVolume{
		Shape:     render3d.FogBox,
		Transform: math3d.Translate(math3d.Vec3{Z: -4}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2})),
		Density:   0.5,
		Color:     [3]float32{0.6, 0.7, 0.8},
	}
	zeroVol := activeVol
	zeroVol.Density = 0

	// Stage succeeds, then a failing Stage must reset Count() to 0 (no stale volumes).
	if n, err := fvPass.Stage(cam, 32, 32, lights, nil, []render3d.FogVolume{activeVol}); err != nil || n != 1 || fvPass.Count() != 1 {
		t.Fatalf("Stage valid = (%d, %v), count=%d", n, err, fvPass.Count())
	}
	if _, err := fvPass.Stage(cam, 0, 32, lights, nil, []render3d.FogVolume{activeVol}); !errors.Is(err, render3d.ErrInvalidFog) {
		t.Fatalf("Stage bad viewport err = %v, want ErrInvalidFog", err)
	}
	if fvPass.Count() != 0 {
		t.Fatalf("Count() after failed Stage = %d, want 0", fvPass.Count())
	}

	// PrepareSlots with mixed zero-density + active volume preserves 1:1 slot count, while all-zero takes fast path.
	if n, err := fvPass.PrepareSlots(dev, cam, 32, 32, lights, nil, []render3d.FogVolume{zeroVol, zeroVol}); err != nil || n != 0 {
		t.Fatalf("PrepareSlots all-zero = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := fvPass.PrepareSlots(dev, cam, 32, 32, lights, nil, []render3d.FogVolume{zeroVol, activeVol}); err != nil || n != 2 {
		t.Fatalf("PrepareSlots mixed = (%d, %v), want (2, nil)", n, err)
	}

	// Close is idempotent and leaves pass invalid.
	if err := fvPass.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := fvPass.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}
	if fvPass.Valid() || fvPass.Count() != 0 {
		t.Fatalf("closed pass should be invalid with count 0: valid=%v count=%d", fvPass.Valid(), fvPass.Count())
	}
}

func TestFogVolumePassZeroSteadyStateAllocs(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
		Label:       "fv.alloc.hdr",
		Width:       32,
		Height:      32,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	defer hdr.Close()

	fvPass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		Label:       "fv.alloc",
		ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	defer fvPass.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(55), 1, 0.1, 60)
	cam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.3, Y: -0.8, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1,
		}},
	}
	volumes := []render3d.FogVolume{
		{
			Shape:         render3d.FogBox,
			Transform:     math3d.Translate(math3d.Vec3{Z: -4}).Mul(math3d.Scale(math3d.Vec3{X: 3, Y: 2, Z: 3})),
			Density:       0.4,
			Color:         [3]float32{0.6, 0.7, 0.8},
			HeightFalloff: 0.2,
			EdgeFade:      0.15,
		},
		{
			Shape:     render3d.FogEllipsoid,
			Transform: math3d.Translate(math3d.Vec3{X: 1, Z: -6}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2})),
			Density:   0.5,
			Color:     [3]float32{0.8, 0.5, 0.6},
			Emission:  [3]float32{0.1, 0.05, 0.05},
		},
	}

	// Warm up Queue, bind group cache, and software renderer.
	if _, err := fvPass.Prepare(dev, cam, 32, 32, lights, nil, volumes); err != nil {
		t.Fatalf("warmup Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := fvPass.Apply(dev, enc, hdr.ColorTexture(), hdr.DepthTexture()); err != nil {
		t.Fatalf("warmup Apply: %v", err)
	}
	dev.Submit(enc.Finish())

	// Steady-state Stage (cull, sort, encode) must allocate zero times on the heap.
	stageAllocs := testing.AllocsPerRun(50, func() {
		if _, err := fvPass.Stage(cam, 32, 32, lights, nil, volumes); err != nil {
			t.Fatalf("Stage: %v", err)
		}
	})
	if stageAllocs != 0 {
		t.Errorf("FogVolumePass.Stage allocated %v allocs/op in steady state, want 0", stageAllocs)
	}

	// Steady-state Prepare only incurs the 2 defensive slice copies inside gpu.Device.WriteBuffer (1 contiguous volumes upload + 1 scene uniform upload), independent of volume count.
	prepAllocs := testing.AllocsPerRun(50, func() {
		if _, err := fvPass.Prepare(dev, cam, 32, 32, lights, nil, volumes); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
	})
	if !(prepAllocs <= 2) {
		t.Errorf("FogVolumePass.Prepare allocated %v allocs/op in steady state, want <= 2 (WriteBuffer copies)", prepAllocs)
	}

	// Zero-volume fast path allocates 0.
	emptyAllocs := testing.AllocsPerRun(50, func() {
		if _, err := fvPass.Prepare(dev, cam, 32, 32, lights, nil, nil); err != nil {
			t.Fatalf("Prepare(nil): %v", err)
		}
	})
	if emptyAllocs != 0 {
		t.Errorf("FogVolumePass.Prepare(nil) allocated %v allocs/op, want 0", emptyAllocs)
	}
}
