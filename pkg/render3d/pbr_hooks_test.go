package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func hookPlaneMesh(halfW, halfD, y float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: y, Z: -halfD},
			{X: halfW, Y: y, Z: -halfD},
			{X: halfW, Y: y, Z: halfD},
			{X: -halfW, Y: y, Z: halfD},
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 1, Y: 1},
			{X: 0, Y: 1},
		},
		Indices: []uint32{0, 2, 1, 0, 3, 2},
	}
}

func hookBoxMesh(halfX, halfY, halfZ float32) render3d.Mesh {
	var pos []math3d.Vec3
	var nrm []math3d.Vec3
	var uvs []math3d.Vec2
	var idx []uint32
	addQuad := func(a, b, c, d, n math3d.Vec3) {
		base := uint32(len(pos))
		pos = append(pos, a, b, c, d)
		nrm = append(nrm, n, n, n, n)
		uvs = append(uvs, math3d.Vec2{X: 0, Y: 0}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 1, Y: 1}, math3d.Vec2{X: 0, Y: 1})
		idx = append(idx, base, base+1, base+2, base, base+2, base+3)
	}
	// +Y
	addQuad(
		math3d.Vec3{X: -halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{X: -halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{Y: 1},
	)
	// -Y
	addQuad(
		math3d.Vec3{X: -halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{X: -halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{Y: -1},
	)
	// +Z
	addQuad(
		math3d.Vec3{X: -halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{X: halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{X: -halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{Z: 1},
	)
	// -Z
	addQuad(
		math3d.Vec3{X: halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: -halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: -halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{Z: -1},
	)
	// +X
	addQuad(
		math3d.Vec3{X: halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{X: halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{X: halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{X: 1},
	)
	// -X
	addQuad(
		math3d.Vec3{X: -halfX, Y: -halfY, Z: -halfZ},
		math3d.Vec3{X: -halfX, Y: -halfY, Z: halfZ},
		math3d.Vec3{X: -halfX, Y: halfY, Z: halfZ},
		math3d.Vec3{X: -halfX, Y: halfY, Z: -halfZ},
		math3d.Vec3{X: -1},
	)
	return render3d.Mesh{Positions: pos, Normals: nrm, UVs: uvs, Indices: idx}
}

func hookSolidRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func hookLum(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func hookCamUniform(view, proj math3d.Mat4, eye math3d.Vec3) render3d.CameraUniform {
	return render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{X: eye.X, Y: eye.Y, Z: eye.Z, W: 1},
	}
}

func TestPBRHooksCompileCheckAllCombinationsAndDiagnostics(t *testing.T) {
	richHooks := render3d.PBRShaderHooks{
		Prelude: "fn hook_gain(v: f32) -> f32 {\n\treturn clamp(v, 0.0, 2.0);\n}\n",
		VertexHook: `
pos.y = pos.y + sin(pos.x + time) * params.amp;
uv = uv + params.uv_shift;
`,
		SurfaceHook: `
let c = textureSample(detail_tex, detail_tex_sampler, uv);
let tint3 = params.color_mat * c.rgb;
let sb = extra_data[0];
base_color = clamp(base_color * tint3 * hook_gain(params.gain) + sb.rgb * 0.01, vec3<f32>(0.0), vec3<f32>(1.0));
roughness = clamp(roughness * params.rough_scale, 0.04, 1.0);
emissive = emissive + params.glow.rgb;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "amp", Kind: render3d.ParamFloat, Default: float32(0.1)},
			{Name: "uv_shift", Kind: render3d.ParamVec2, Default: math3d.Vec2{}},
			{Name: "gain", Kind: render3d.ParamFloat, Default: float32(1.0)},
			{Name: "rough_scale", Kind: render3d.ParamFloat, Default: float32(1.0)},
			{Name: "glow", Kind: render3d.ParamColor, Default: math3d.Vec4{W: 1}},
			{Name: "color_mat", Kind: render3d.ParamMat3},
			{Name: "proj_mat", Kind: render3d.ParamMat4},
			{Name: "detail_tex", Kind: render3d.ParamTexture},
			{Name: "extra_data", Kind: render3d.ParamStorageBuffer},
		},
	}

	// Verify Clone deep-copies Params.
	cloned := richHooks.Clone()
	cloned.Params[0].Name = "changed"
	if richHooks.Params[0].Name != "amp" {
		t.Fatalf("PBRShaderHooks.Clone aliased Params slice")
	}

	cases := []struct {
		name  string
		hooks render3d.PBRShaderHooks
		opts  render3d.HookedPBRCompileOptions
	}{
		{
			name:  "standalone",
			hooks: richHooks,
			opts:  render3d.HookedPBRCompileOptions{Label: "standalone"},
		},
		{
			name:  "light_rig_and_dir_shadow",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:        "rig-dir",
				UseLightRig:  true,
				UseShadowMap: true,
				ToneMap:      render3d.ToneMapACES,
			},
		},
		{
			name:  "clustered_csm_inline_fog_ssao_ibl",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:           "full-stack",
				UseLightRig:     true,
				ClusteredLights: true,
				UseCSM:          true,
				InlineFog:       true,
				EnableSSAO:      true,
				InlineIBL:       true,
				ToneMap:         render3d.ToneMapACES,
			},
		},
		{
			name:  "clustered_fallback_spot_shadow_reinhard",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:             "fallback-spot",
				UseLightRig:       true,
				ClusteredFallback: true,
				UseSpotShadow:     true,
				ToneMap:           render3d.ToneMapReinhard,
			},
		},
		{
			name:  "spot_shadow_atlas_linear",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:              "spot-atlas",
				UseLightRig:        true,
				UseSpotShadowAtlas: true,
				LinearOutput:       true,
			},
		},
		{
			name: "point_shadow_alpha_test_vertex_colors",
			hooks: render3d.PBRShaderHooks{
				VertexHook:      "pos.x = pos.x + params.shift;",
				SurfaceHook:     "if (uv.x < params.cut) { discard; }",
				ShadowAlphaTest: true,
				Params: []render3d.ShaderParamDesc{
					{Name: "shift", Kind: render3d.ParamFloat},
					{Name: "cut", Kind: render3d.ParamFloat, Default: float32(0.5)},
				},
			},
			opts: render3d.HookedPBRCompileOptions{
				Label:          "point-cutout",
				UseLightRig:    true,
				UsePointShadow: true,
				VertexColors:   true,
				AlphaMode:      render3d.AlphaMask,
			},
		},
		{
			name:  "external_ibl",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:       "ext-ibl",
				UseLightRig: true,
				UseIBL:      true,
			},
		},
		{
			name:  "external_probe_ibl",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:       "ext-probe-ibl",
				UseLightRig: true,
				UseProbeIBL: true,
			},
		},
		{
			name:  "external_fog",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:        "ext-fog",
				UseLightRig:  true,
				UseFogBuffer: true,
			},
		},
		{
			name:  "draw_buffer_and_light_rig",
			hooks: richHooks,
			opts: render3d.HookedPBRCompileOptions{
				Label:         "draw-buf",
				UseLightRig:   true,
				UseDrawBuffer: true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := render3d.CompileCheckPBRHooks(tc.hooks, tc.opts); err != nil {
				t.Fatalf("CompileCheckPBRHooks(%s): %v", tc.name, err)
			}
		})
	}

	// Verify invalid WGSL diagnostics report accurate stage and 1-based line, wrapping ErrInvalidPBRHook and ErrInvalidMaterial.
	t.Run("invalid_vertex_hook", func(t *testing.T) {
		bad := render3d.PBRShaderHooks{
			VertexHook: "let ok = 1.0;\npos.x = pos.x + missing_symbol;",
		}
		err := render3d.CompileCheckPBRHooks(bad, render3d.HookedPBRCompileOptions{Label: "bad-vs"})
		var herr *render3d.PBRHookError
		if !errors.Is(err, render3d.ErrInvalidPBRHook) || !errors.Is(err, render3d.ErrInvalidMaterial) || !errors.As(err, &herr) {
			t.Fatalf("invalid vertex hook err = %v, want *PBRHookError wrapping ErrInvalidPBRHook & ErrInvalidMaterial", err)
		}
		if herr.Stage != "vertex" || herr.Line != 2 {
			t.Fatalf("invalid vertex hook diagnostic = stage %q line %d, want stage \"vertex\" line 2 (err: %v)", herr.Stage, herr.Line, err)
		}
	})

	t.Run("invalid_surface_hook", func(t *testing.T) {
		bad := render3d.PBRShaderHooks{
			SurfaceHook: "let a = 1.0;\nlet b = 2.0;\nbase_color = nope_var;",
		}
		err := render3d.CompileCheckPBRHooks(bad, render3d.HookedPBRCompileOptions{Label: "bad-fs"})
		var herr *render3d.PBRHookError
		if !errors.Is(err, render3d.ErrInvalidPBRHook) || !errors.As(err, &herr) {
			t.Fatalf("invalid surface hook err = %v, want *PBRHookError", err)
		}
		if herr.Stage != "surface" || herr.Line != 3 {
			t.Fatalf("invalid surface hook diagnostic = stage %q line %d, want stage \"surface\" line 3 (err: %v)", herr.Stage, herr.Line, err)
		}
	})

	t.Run("invalid_prelude", func(t *testing.T) {
		bad := render3d.PBRShaderHooks{
			Prelude: "fn broken() -> f32 {\n\treturn bad_ident;\n}\n",
		}
		err := render3d.CompileCheckPBRHooks(bad, render3d.HookedPBRCompileOptions{Label: "bad-prelude"})
		var herr *render3d.PBRHookError
		if !errors.Is(err, render3d.ErrInvalidPBRHook) || !errors.As(err, &herr) {
			t.Fatalf("invalid prelude err = %v, want *PBRHookError", err)
		}
		if herr.Stage != "prelude" || herr.Line != 2 {
			t.Fatalf("invalid prelude diagnostic = stage %q line %d, want stage \"prelude\" line 2 (err: %v)", herr.Stage, herr.Line, err)
		}
	})

	// Validation rejections.
	t.Run("validation_rejections", func(t *testing.T) {
		if err := render3d.CompileCheckPBRHooks(render3d.PBRShaderHooks{}, render3d.HookedPBRCompileOptions{
			UseLightRig:  true,
			UseCSM:       true,
			UseFogBuffer: true,
		}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("3 external bind groups err = %v, want ErrInvalidPBRHook", err)
		}
		if err := render3d.CompileCheckPBRHooks(render3d.PBRShaderHooks{}, render3d.HookedPBRCompileOptions{
			UseShadowMap: true,
			UseCSM:       true,
		}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("conflicting shadows err = %v, want ErrInvalidPBRHook", err)
		}
		if err := render3d.CompileCheckPBRHooks(render3d.PBRShaderHooks{}, render3d.HookedPBRCompileOptions{
			UseIBL:    true,
			InlineIBL: true,
		}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("conflicting IBL err = %v, want ErrInvalidPBRHook", err)
		}
		if err := render3d.CompileCheckPBRHooks(render3d.PBRShaderHooks{}, render3d.HookedPBRCompileOptions{
			UseFogBuffer: true,
			InlineFog:    true,
		}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("conflicting fog err = %v, want ErrInvalidPBRHook", err)
		}
		sb6 := render3d.PBRShaderHooks{}
		for i := range 6 {
			sb6.Params = append(sb6.Params, render3d.ShaderParamDesc{
				Name: "sb_" + string(rune('a'+i)),
				Kind: render3d.ParamStorageBuffer,
			})
		}
		if err := render3d.CompileCheckPBRHooks(sb6, render3d.HookedPBRCompileOptions{
			UseLightRig:     true,
			ClusteredLights: true,
		}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf(">8 combined storage buffers err = %v, want ErrInvalidPBRHook", err)
		}
	})

	// Device / scope guards & StorageBuffers feature gate.
	t.Run("device_scope_and_feature_gate", func(t *testing.T) {
		baseMat := render3d.DefaultMaterial()
		if _, err := baseMat.WithHooks(nil, nil, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
			t.Fatalf("nil device err = %v, want gpu.ErrDeviceLost", err)
		}
		sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: &gpu.Features{}})
		t.Cleanup(sr.Close)
		dev := sr.Device()

		disposed := core.NewRoot(core.RootOptions{})
		disposed.Dispose()
		if _, err := baseMat.WithHooks(disposed, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("disposed scope err = %v, want ErrInvalidPBRHook", err)
		}

		sbHooks := render3d.PBRShaderHooks{
			SurfaceHook: "base_color = base_color + buf[0].rgb * 0.01;",
			Params:      []render3d.ShaderParamDesc{{Name: "buf", Kind: render3d.ParamStorageBuffer}},
		}
		_, err := baseMat.WithHooks(nil, dev, nil, sbHooks, render3d.HookedPBRMaterialOptions{})
		if !errors.Is(err, render3d.ErrInvalidPBRHook) || !errors.Is(err, gpu.ErrUnsupported) {
			t.Fatalf("missing StorageBuffers feature err = %v, want ErrInvalidPBRHook + gpu.ErrUnsupported", err)
		}
	})
}

func TestHookedPBRVertexDisplacementCastsDeformedShadows(t *testing.T) {
	// A 3-line VertexHook shifts the caster mesh along +X by params.shift_x.
	// When shift_x == 0, the caster blocks the light over the left receiver spot (x = -1.5, z = 0).
	// When shift_x > 0, the deformed caster moves right and shadows the right receiver spot instead,
	// proving deformed vertex geometry casts deformed shadows across Directional, CSM, Spot, and Point shadow maps.
	hooks := render3d.PBRShaderHooks{
		VertexHook: `
pos.x = pos.x + params.shift_x;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "shift_x", Kind: render3d.ParamFloat, Default: float32(0)},
		},
	}

	const w, h = 64, 64
	eye := math3d.Vec3{X: 0, Y: 7.5, Z: 0.01}
	target := math3d.Vec3{X: 0, Y: 0, Z: 0}
	view := math3d.LookAt(eye, target, math3d.Vec3{Y: 1})
	proj := math3d.Ortho(-4, 4, -4, 4, 0.5, 20)
	// Map world (x, z) on y=0 to pixel coords on the 64x64 top-down ortho view:
	// x in [-4, 4] -> px in [0, 64]: x = -1.5 -> px = 20, x = +1.5 -> px = 44, z = 0 -> py = 32.
	const leftX, rightX, midY = 20, 44, 32

	floorMat := render3d.DefaultMaterial()
	floorMat.BaseColorFactor = [4]float32{0.85, 0.85, 0.85, 1}
	floorMat.RoughnessFactor = 0.9

	casterMat := render3d.DefaultMaterial()
	casterMat.BaseColorFactor = [4]float32{0.7, 0.2, 0.2, 1}
	casterMat.RoughnessFactor = 0.6

	// 1. DirectionalShadowMap
	t.Run("directional_shadow", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		camBuf.Write(hookCamUniform(view, proj, eye))

		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 3.0,
			}},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		t.Cleanup(func() { _ = lightBuf.Close() })

		smOpts := render3d.DefaultShadowMapOptions()
		smOpts.Resolution = 128
		smOpts.CullMode = gpu.CullNone
		sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
		if err != nil {
			t.Fatalf("NewDirectionalShadowMap: %v", err)
		}
		t.Cleanup(func() { _ = sm.Close() })
		smCfg := render3d.DefaultDirectionalShadowConfig()
		smCfg.Direction = math3d.Vec3{Y: -1}
		smCfg.Target = math3d.Vec3{}
		smCfg.OrthoSize = 10
		smCfg.DepthRange = 20
		smCfg.Resolution = 128
		smCfg.PCFKernel = render3d.ShadowFilterHard
		smCfg.DepthBias = 0.002
		smCfg.NormalBias = 0.02
		smCfg.Strength = 1.0
		if _, err := sm.Update(dev, smCfg); err != nil {
			t.Fatalf("sm.Update: %v", err)
		}

		floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(4, 4, 0), render3d.MeshUpload{Label: "floor"})
		if err != nil {
			t.Fatalf("UploadMesh(floor): %v", err)
		}
		t.Cleanup(func() { _ = floorMesh.Close() })
		casterMesh, err := render3d.UploadMesh(nil, dev, hookBoxMesh(0.75, 0.25, 0.75), render3d.MeshUpload{Label: "caster"})
		if err != nil {
			t.Fatalf("UploadMesh(caster): %v", err)
		}
		t.Cleanup(func() { _ = casterMesh.Close() })

		receiver, err := floorMat.WithHooks(nil, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			Label:        "dir-receiver",
			CameraLayout: camBuf.Layout(),
			LightLayout:  lightBuf.Layout(),
			ShadowLayout: sm.Layout(),
			DepthFormat:  gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("WithHooks(receiver): %v", err)
		}
		t.Cleanup(func() { _ = receiver.Close() })

		caster, err := casterMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
			Label:          "dir-caster",
			CameraLayout:   camBuf.Layout(),
			LightLayout:    lightBuf.Layout(),
			ShadowLayout:   sm.Layout(),
			DepthFormat:    gpu.FormatDepth32Float,
			ShadowCullMode: gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("WithHooks(caster): %v", err)
		}
		t.Cleanup(func() { _ = caster.Close() })

		casterModel := math3d.Translate(math3d.Vec3{X: -1.5, Y: 2.0, Z: 0})
		renderWithShift := func(shift float32) (leftLum, rightLum float64) {
			t.Helper()
			receiver.BeginFrame()
			caster.BeginFrame()
			if err := caster.SetFloat("shift_x", shift); err != nil {
				t.Fatalf("SetFloat: %v", err)
			}
			receiver.SetModelMatrix(math3d.Mat4Identity())
			caster.SetModelMatrix(casterModel)
			if err := receiver.Sync(dev); err != nil {
				t.Fatalf("receiver.Sync: %v", err)
			}
			if err := caster.Sync(dev); err != nil {
				t.Fatalf("caster.Sync: %v", err)
			}

			enc := dev.BeginEncoder()
			sp := sm.BeginShadowPass(dev, enc)
			if err := caster.DrawDirectionalShadowCaster(dev, sp, sm, casterMesh, casterModel); err != nil {
				t.Fatalf("DrawDirectionalShadowCaster: %v", err)
			}
			sp.End()

			fp := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
			})
			fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			fp.SetBindGroup(2, lightBuf.BindGroup())
			fp.SetBindGroup(3, sm.BindGroup())
			receiver.Draw(fp, floorMesh)
			fp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			return hookLum(img.RGBAAt(leftX, midY)), hookLum(img.RGBAAt(rightX, midY))
		}

		l0, r0 := renderWithShift(0)
		l3, r3 := renderWithShift(3.0)
		if !(l0 < r0-40) {
			t.Fatalf("shift=0: leftLum=%.1f rightLum=%.1f, want left significantly darker than right (cast shadow at x=-1.5)", l0, r0)
		}
		if !(r3 < l3-40) {
			t.Fatalf("shift=3: leftLum=%.1f rightLum=%.1f, want right significantly darker than left (deformed shadow shifted to x=+1.5)", l3, r3)
		}
	})

	// 2. CascadedShadowMap (CSM)
	t.Run("csm_shadow", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		camBuf.Write(hookCamUniform(view, proj, eye))

		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 3.0,
			}},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		t.Cleanup(func() { _ = lightBuf.Close() })

		csmCfg := render3d.DefaultCSMConfig()
		csmCfg.CascadeCount = 2
		csmCfg.Resolution = 128
		csmCfg.MaxShadowDistance = 20
		csmCfg.TexelSnap = false
		csmCfg.DepthBias = 0.002
		csmCfg.NormalBias = 0.02
		csm, err := render3d.NewCascadedShadowMap(nil, dev, csmCfg)
		if err != nil {
			t.Fatalf("NewCascadedShadowMap: %v", err)
		}
		t.Cleanup(func() { _ = csm.Close() })
		frame := render3d.FitCascades(view, proj, 0.5, 20, math3d.Vec3{Y: -1}, csmCfg)
		if err := csm.Update(dev, frame); err != nil {
			t.Fatalf("csm.Update: %v", err)
		}

		floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(4, 4, 0), render3d.MeshUpload{Label: "csm-floor"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = floorMesh.Close() })
		casterMesh, err := render3d.UploadMesh(nil, dev, hookBoxMesh(0.75, 0.25, 0.75), render3d.MeshUpload{Label: "csm-caster"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = casterMesh.Close() })

		receiver, err := floorMat.WithHooks(nil, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			Label:        "csm-receiver",
			CameraLayout: camBuf.Layout(),
			LightLayout:  lightBuf.Layout(),
			CSMLayout:    csm.Layout(),
			DepthFormat:  gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("receiver: %v", err)
		}
		t.Cleanup(func() { _ = receiver.Close() })

		caster, err := casterMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
			Label:          "csm-caster",
			CameraLayout:   camBuf.Layout(),
			LightLayout:    lightBuf.Layout(),
			CSMLayout:      csm.Layout(),
			DepthFormat:    gpu.FormatDepth32Float,
			ShadowCullMode: gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("caster: %v", err)
		}
		t.Cleanup(func() { _ = caster.Close() })

		casterModel := math3d.Translate(math3d.Vec3{X: -1.5, Y: 2.0, Z: 0})
		renderCSM := func(shift float32) (leftLum, rightLum float64) {
			t.Helper()
			if err := csm.Update(dev, frame); err != nil {
				t.Fatalf("csm.Update: %v", err)
			}
			receiver.BeginFrame()
			caster.BeginFrame()
			if err := caster.SetFloat("shift_x", shift); err != nil {
				t.Fatalf("SetFloat: %v", err)
			}
			receiver.SetModelMatrix(math3d.Mat4Identity())
			caster.SetModelMatrix(casterModel)
			if err := receiver.Sync(dev); err != nil {
				t.Fatalf("receiver.Sync: %v", err)
			}
			if err := caster.Sync(dev); err != nil {
				t.Fatalf("caster.Sync: %v", err)
			}
			enc := dev.BeginEncoder()
			for ci := range csmCfg.CascadeCount {
				cp := csm.BeginCascadePass(enc, ci)
				if err := caster.DrawCSMCaster(dev, cp, csm, ci, casterMesh, casterModel); err != nil {
					t.Fatalf("DrawCSMCaster(%d): %v", ci, err)
				}
				cp.End()
			}
			fp := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
			})
			fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			fp.SetBindGroup(2, lightBuf.BindGroup())
			fp.SetBindGroup(3, csm.BindGroup())
			receiver.Draw(fp, floorMesh)
			fp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			return hookLum(img.RGBAAt(leftX, midY)), hookLum(img.RGBAAt(rightX, midY))
		}

		l0, r0 := renderCSM(0)
		l3, r3 := renderCSM(3.0)
		if !(l0 < r0-40) {
			t.Fatalf("CSM shift=0: leftLum=%.1f rightLum=%.1f, want left darker", l0, r0)
		}
		if !(r3 < l3-40) {
			t.Fatalf("CSM shift=3: leftLum=%.1f rightLum=%.1f, want right darker", l3, r3)
		}
	})

	// 3. SpotShadowMap
	t.Run("spot_shadow", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		camBuf.Write(hookCamUniform(view, proj, eye))

		spot := render3d.SpotLight{
			Position:       math3d.Vec3{X: 0, Y: 6, Z: 0},
			Direction:      math3d.Vec3{Y: -1},
			Color:          math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity:      60.0,
			Range:          20.0,
			InnerConeAngle: 0.7,
			OuterConeAngle: 1.1,
		}
		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.04},
			Spot:    []render3d.SpotLight{spot},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		t.Cleanup(func() { _ = lightBuf.Close() })

		spotCfg := render3d.DefaultSpotShadowConfig()
		spotCfg.Resolution = 128
		spotCfg.Filter = render3d.LocalShadowFilterHard
		spotSM, err := render3d.NewSpotShadowMap(nil, dev, spotCfg)
		if err != nil {
			t.Fatalf("NewSpotShadowMap: %v", err)
		}
		t.Cleanup(func() { _ = spotSM.Close() })
		if err := spotSM.Update(dev, spot); err != nil {
			t.Fatalf("spotSM.Update: %v", err)
		}

		floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(4, 4, 0), render3d.MeshUpload{Label: "spot-floor"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = floorMesh.Close() })
		casterMesh, err := render3d.UploadMesh(nil, dev, hookBoxMesh(0.75, 0.25, 0.75), render3d.MeshUpload{Label: "spot-caster"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = casterMesh.Close() })

		receiver, err := floorMat.WithHooks(nil, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			Label:            "spot-receiver",
			CameraLayout:     camBuf.Layout(),
			LightLayout:      lightBuf.Layout(),
			SpotShadowLayout: spotSM.Layout(),
			DepthFormat:      gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("receiver: %v", err)
		}
		t.Cleanup(func() { _ = receiver.Close() })

		caster, err := casterMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
			Label:            "spot-caster",
			CameraLayout:     camBuf.Layout(),
			LightLayout:      lightBuf.Layout(),
			SpotShadowLayout: spotSM.Layout(),
			DepthFormat:      gpu.FormatDepth32Float,
			ShadowCullMode:   gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("caster: %v", err)
		}
		t.Cleanup(func() { _ = caster.Close() })

		casterModel := math3d.Translate(math3d.Vec3{X: -0.75, Y: 3.0, Z: 0})
		renderSpot := func(shift float32) (leftLum, rightLum float64) {
			t.Helper()
			receiver.BeginFrame()
			caster.BeginFrame()
			if err := caster.SetFloat("shift_x", shift); err != nil {
				t.Fatalf("SetFloat: %v", err)
			}
			receiver.SetModelMatrix(math3d.Mat4Identity())
			caster.SetModelMatrix(casterModel)
			if err := receiver.Sync(dev); err != nil {
				t.Fatalf("receiver.Sync: %v", err)
			}
			if err := caster.Sync(dev); err != nil {
				t.Fatalf("caster.Sync: %v", err)
			}
			enc := dev.BeginEncoder()
			sp := spotSM.BeginShadowPass(dev, enc)
			if err := caster.DrawSpotShadowCaster(dev, sp, spotSM, casterMesh, casterModel); err != nil {
				t.Fatalf("DrawSpotShadowCaster: %v", err)
			}
			sp.End()
			fp := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
			})
			fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			fp.SetBindGroup(2, lightBuf.BindGroup())
			fp.SetBindGroup(3, spotSM.BindGroup())
			receiver.Draw(fp, floorMesh)
			fp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			return hookLum(img.RGBAAt(leftX, midY)), hookLum(img.RGBAAt(rightX, midY))
		}

		l0, r0 := renderSpot(0)
		l15, r15 := renderSpot(1.5)
		if !(l0 < r0-35) {
			t.Fatalf("Spot shift=0: leftLum=%.1f rightLum=%.1f, want left darker", l0, r0)
		}
		if !(r15 < l15-35) {
			t.Fatalf("Spot shift=1.5: leftLum=%.1f rightLum=%.1f, want right darker", l15, r15)
		}
	})

	// 4. PointShadowMap
	t.Run("point_shadow", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		camBuf.Write(hookCamUniform(view, proj, eye))

		pt := render3d.PointLight{
			Position:  math3d.Vec3{X: 0, Y: 6, Z: 0},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 60.0,
			Range:     20.0,
		}
		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.04},
			Point:   []render3d.PointLight{pt},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		t.Cleanup(func() { _ = lightBuf.Close() })

		ptCfg := render3d.DefaultPointShadowConfig()
		ptCfg.FaceResolution = 64
		ptCfg.Filter = render3d.LocalShadowFilterHard
		ptSM, err := render3d.NewPointShadowMap(nil, dev, ptCfg)
		if err != nil {
			t.Fatalf("NewPointShadowMap: %v", err)
		}
		t.Cleanup(func() { _ = ptSM.Close() })
		if err := ptSM.Update(dev, pt); err != nil {
			t.Fatalf("ptSM.Update: %v", err)
		}

		floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(4, 4, 0), render3d.MeshUpload{Label: "pt-floor"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = floorMesh.Close() })
		casterMesh, err := render3d.UploadMesh(nil, dev, hookBoxMesh(0.75, 0.25, 0.75), render3d.MeshUpload{Label: "pt-caster"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = casterMesh.Close() })

		receiver, err := floorMat.WithHooks(nil, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			Label:             "pt-receiver",
			CameraLayout:      camBuf.Layout(),
			LightLayout:       lightBuf.Layout(),
			PointShadowLayout: ptSM.Layout(),
			DepthFormat:       gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("receiver: %v", err)
		}
		t.Cleanup(func() { _ = receiver.Close() })

		caster, err := casterMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
			Label:             "pt-caster",
			CameraLayout:      camBuf.Layout(),
			LightLayout:       lightBuf.Layout(),
			PointShadowLayout: ptSM.Layout(),
			DepthFormat:       gpu.FormatDepth32Float,
			ShadowCullMode:    gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("caster: %v", err)
		}
		t.Cleanup(func() { _ = caster.Close() })

		casterModel := math3d.Translate(math3d.Vec3{X: -0.75, Y: 3.0, Z: 0})
		renderPoint := func(shift float32) (leftLum, rightLum float64) {
			t.Helper()
			receiver.BeginFrame()
			caster.BeginFrame()
			if err := caster.SetFloat("shift_x", shift); err != nil {
				t.Fatalf("SetFloat: %v", err)
			}
			receiver.SetModelMatrix(math3d.Mat4Identity())
			caster.SetModelMatrix(casterModel)
			if err := receiver.Sync(dev); err != nil {
				t.Fatalf("receiver.Sync: %v", err)
			}
			if err := caster.Sync(dev); err != nil {
				t.Fatalf("caster.Sync: %v", err)
			}
			enc := dev.BeginEncoder()
			for face := range gpu.CubeFace(6) {
				pp := ptSM.BeginFacePass(dev, enc, face)
				if err := caster.DrawPointShadowCaster(dev, pp, ptSM, face, casterMesh, casterModel); err != nil {
					t.Fatalf("DrawPointShadowCaster(%d): %v", face, err)
				}
				pp.End()
			}
			fp := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
			})
			fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			fp.SetBindGroup(2, lightBuf.BindGroup())
			fp.SetBindGroup(3, ptSM.BindGroup())
			receiver.Draw(fp, floorMesh)
			fp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			return hookLum(img.RGBAAt(leftX, midY)), hookLum(img.RGBAAt(rightX, midY))
		}

		l0, r0 := renderPoint(0)
		l15, r15 := renderPoint(1.5)
		if !(l0 < r0-35) {
			t.Fatalf("Point shift=0: leftLum=%.1f rightLum=%.1f, want left darker", l0, r0)
		}
		if !(r15 < l15-35) {
			t.Fatalf("Point shift=1.5: leftLum=%.1f rightLum=%.1f, want right darker", l15, r15)
		}
	})
}

func TestHookedPBRSurfaceHookFullLightingStack(t *testing.T) {
	// ~10-line SurfaceHook combining:
	// - dissolve cutout (discard when uv.x < params.dissolve)
	// - bright emissive dissolve edge just above the cutoff
	// - world-height snow tinting base_color & roughness above params.snow_height
	// Tested live on GPU with ClusteredLightSystem, CSM shadows, SSAO, InlineIBL,
	// clearcoat + sheen, InlineFog, ACES tone mapping, and ShadowAlphaTest.
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
if (uv.x < params.dissolve) {
	discard;
}
if (uv.x < params.dissolve + 0.12) {
	emissive = vec3<f32>(2.5, 0.4, 0.05);
}
if (world_pos.y > params.snow_height) {
	base_color = vec3<f32>(0.92, 0.95, 1.0);
	roughness = 0.85;
}
`,
		ShadowAlphaTest: true,
		Params: []render3d.ShaderParamDesc{
			{Name: "dissolve", Kind: render3d.ParamFloat, Default: float32(0.0)},
			{Name: "snow_height", Kind: render3d.ParamFloat, Default: float32(0.25)},
		},
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	eye := math3d.Vec3{X: 0, Y: 0, Z: 5}
	view := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1})
	proj := math3d.Ortho(-2, 2, -2, 2, 0.5, 20)

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.Write(hookCamUniform(view, proj, eye))

	clusterCfg := render3d.DefaultClusterConfig()
	clustered, err := render3d.NewClusteredLightSystem(nil, dev, clusterCfg)
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = clustered.Close() })

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.8, Y: 0.8, Z: 1.0}, Intensity: 0.1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: -0.3, Z: -1}.Norm(),
			Color:     math3d.Vec3{X: 0.9, Y: 0.95, Z: 1.0},
			Intensity: 1.6,
		}},
	}
	clusterLights := []render3d.ClusterLight{{
		Kind:      render3d.ClusterLightPoint,
		Position:  math3d.Vec3{X: 0.8, Y: 0.0, Z: 2.0},
		Color:     math3d.Vec3{X: 1.0, Y: 0.85, Z: 0.65},
		Intensity: 6.0,
		Range:     12.0,
	}}
	if _, err := clustered.Update(dev, view, proj, 0.5, 20, w, h, rig, clusterLights); err != nil {
		t.Fatalf("clustered.Update: %v", err)
	}

	csmCfg := render3d.DefaultCSMConfig()
	csmCfg.CascadeCount = 2
	csmCfg.Resolution = 64
	csmCfg.MaxShadowDistance = 20
	csmCfg.TexelSnap = false
	csm, err := render3d.NewCascadedShadowMap(nil, dev, csmCfg)
	if err != nil {
		t.Fatalf("NewCascadedShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = csm.Close() })
	csmFrame := render3d.FitCascades(view, proj, 0.5, 20, rig.Directional[0].Direction, csmCfg)
	if err := csm.Update(dev, csmFrame); err != nil {
		t.Fatalf("csm.Update: %v", err)
	}

	darkAO, err := render3d.UploadTexture(nil, dev, hookSolidRGBA(2, 2, color.RGBA{R: 25, G: 25, B: 25, A: 255}), render3d.TextureUpload{Label: "ao-dark"})
	if err != nil {
		t.Fatalf("UploadTexture(ao-dark): %v", err)
	}
	t.Cleanup(func() { _ = darkAO.Close() })
	brightAO, err := render3d.UploadTexture(nil, dev, hookSolidRGBA(2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255}), render3d.TextureUpload{Label: "ao-bright"})
	if err != nil {
		t.Fatalf("UploadTexture(ao-bright): %v", err)
	}
	t.Cleanup(func() { _ = brightAO.Close() })

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1.5, Y: -1.5, Z: 0},
			{X: 1.5, Y: -1.5, Z: 0},
			{X: 1.5, Y: 1.5, Z: 0},
			{X: -1.5, Y: 1.5, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "surface-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	baseMat := render3d.DefaultMaterial()
	baseMat.BaseColorFactor = [4]float32{0.2, 0.45, 0.15, 1}
	baseMat.MetallicFactor = 0.0
	baseMat.RoughnessFactor = 0.45
	baseMat.ClearcoatFactor = 0.5
	baseMat.ClearcoatRoughnessFactor = 0.2
	baseMat.DoubleSided = true

	mat, err := baseMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:           "full-stack-surface",
		CameraLayout:    camBuf.Layout(),
		LightLayout:     clustered.Layout(),
		ClusteredLights: true,
		CSMLayout:       csm.Layout(),
		InlineFog:       true,
		EnableSSAO:      true,
		InlineIBL:       true,
		Sheen:           render3d.SheenFeature{Color: [3]float32{0.35, 0.3, 0.4}, Roughness: 0.5},
		ToneMap:         render3d.ToneMapACES,
		DepthFormat:     gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	var iblSH render3d.IrradianceSH
	iblSH.Coeff[0] = [3]float32{2.5, 2.5, 3.0}

	renderScene := func(dissolve float32, aoTex *render3d.GPUTexture, iblIntensity float32, fog render3d.Fog) *image.RGBA {
		t.Helper()
		if err := csm.Update(dev, csmFrame); err != nil {
			t.Fatalf("csm.Update: %v", err)
		}
		mat.BeginFrame()
		if err := mat.SetFloat("dissolve", dissolve); err != nil {
			t.Fatalf("SetFloat(dissolve): %v", err)
		}
		if err := mat.SetSSAOTexture(aoTex, 1.0); err != nil {
			t.Fatalf("SetSSAOTexture: %v", err)
		}
		if err := mat.SetIBL(iblSH, nil, iblIntensity); err != nil {
			t.Fatalf("SetIBL: %v", err)
		}
		if err := mat.SetFog(fog); err != nil {
			t.Fatalf("SetFog: %v", err)
		}
		mat.SetModelMatrix(math3d.Mat4Identity())
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		enc := dev.BeginEncoder()
		for ci := range csmCfg.CascadeCount {
			cp := csm.BeginCascadePass(enc, ci)
			if err := mat.DrawCSMCaster(dev, cp, csm, ci, quad, math3d.Mat4Identity()); err != nil {
				t.Fatalf("DrawCSMCaster(%d): %v", ci, err)
			}
			cp.End()
		}
		fp := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x102030)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		fp.SetBindGroup(2, clustered.BindGroup())
		fp.SetBindGroup(3, csm.BindGroup())
		mat.Draw(fp, quad)
		fp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device: %v", err)
		}
		src := sr.Image()
		dst := image.NewRGBA(src.Bounds())
		copy(dst.Pix, src.Pix)
		return dst
	}

	// Render 1: dissolve=0.35, bright AO, no IBL, no fog.
	imgBase := renderScene(0.35, brightAO, 0, render3d.Fog{})

	cDiscard := imgBase.RGBAAt(14, 32)
	if cDiscard.R != 0x10 || cDiscard.G != 0x20 || cDiscard.B != 0x30 {
		t.Fatalf("discarded pixel = %v, want clear color (16,32,48)", cDiscard)
	}

	cEdge := imgBase.RGBAAt(27, 48)
	if !(cEdge.R > 220 && cEdge.R > cEdge.G+15 && cEdge.R > cEdge.B+80) {
		t.Fatalf("dissolve emissive edge pixel = %v, want bright warm orange/gold after ACES tone mapping", cEdge)
	}

	cSnow := imgBase.RGBAAt(44, 16)
	cGrass := imgBase.RGBAAt(44, 48)
	if !(hookLum(cSnow) > hookLum(cGrass)+35 && cSnow.B > cGrass.B+40) {
		t.Fatalf("snow pixel = %v vs grass pixel = %v, want snow significantly brighter and bluer", cSnow, cGrass)
	}

	// Render 2: dark SSAO visibly darkens ambient/IBL contribution when IBL is active.
	imgBrightAO := renderScene(0.0, brightAO, 0.8, render3d.Fog{})
	imgDarkAO := renderScene(0.0, darkAO, 0.8, render3d.Fog{})
	lumBright := hookLum(imgBrightAO.RGBAAt(44, 16))
	lumDark := hookLum(imgDarkAO.RGBAAt(44, 16))
	if !(lumBright > lumDark+5) {
		t.Fatalf("SSAO darkening: brightAO lum=%.1f vs darkAO lum=%.1f, want brightAO noticeably brighter", lumBright, lumDark)
	}

	// Render 3: InlineIBL visibly brightens the surface compared to IBL=0.
	imgNoIBL := renderScene(0.0, brightAO, 0.0, render3d.Fog{})
	lumNoIBL := hookLum(imgNoIBL.RGBAAt(44, 16))
	if !(lumBright > lumNoIBL+5) {
		t.Fatalf("InlineIBL contribution: withIBL lum=%.1f vs noIBL lum=%.1f, want IBL brighter", lumBright, lumNoIBL)
	}

	// Render 4: InlineFog visibly blends pixel color toward fog color.
	heavyFog := render3d.Fog{
		Mode:  render3d.FogLinear,
		Color: math3d.Vec3{X: 0.9, Y: 0.1, Z: 0.9},
		Start: 1.0,
		End:   5.0,
	}
	imgFog := renderScene(0.0, brightAO, 0.0, heavyFog)
	cFog := imgFog.RGBAAt(44, 48)
	if !(cFog.R > cGrass.R+40 && cFog.B > cGrass.B+40) {
		t.Fatalf("InlineFog pixel = %v vs unfogged = %v, want strong magenta fog blend", cFog, cGrass)
	}
}

func TestHookedPBRShadowAlphaTestCutoutShadow(t *testing.T) {
	// Verifies that ShadowAlphaTest runs SurfaceHook's discard during the shadow pass so
	// dissolved geometry lets light shine through its cutout onto the receiver floor.
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
if (uv.x < params.cut) {
	discard;
}
`,
		ShadowAlphaTest: true,
		Params: []render3d.ShaderParamDesc{
			{Name: "cut", Kind: render3d.ParamFloat, Default: float32(0.5)},
		},
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	eye := math3d.Vec3{X: 0, Y: 7.5, Z: 0.01}
	view := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1})
	proj := math3d.Ortho(-4, 4, -4, 4, 0.5, 20)

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.Write(hookCamUniform(view, proj, eye))

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Y: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	smOpts := render3d.DefaultShadowMapOptions()
	smOpts.Resolution = 128
	smOpts.CullMode = gpu.CullNone
	sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = sm.Close() })
	smCfg := render3d.DefaultDirectionalShadowConfig()
	smCfg.Direction = math3d.Vec3{Y: -1}
	smCfg.Target = math3d.Vec3{}
	smCfg.OrthoSize = 10
	smCfg.DepthRange = 20
	smCfg.Resolution = 128
	smCfg.PCFKernel = render3d.ShadowFilterHard
	smCfg.DepthBias = 0.002
	smCfg.NormalBias = 0.02
	smCfg.Strength = 1.0
	if _, err := sm.Update(dev, smCfg); err != nil {
		t.Fatalf("sm.Update: %v", err)
	}

	floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(4, 4, 0), render3d.MeshUpload{Label: "cutout-floor"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = floorMesh.Close() })
	// Overhead blocker spans x in [-2, +2], uv.x in [0, 1] at y = 2.0.
	// With cut = 0.5, the left half (uv.x < 0.5, x < 0) is discarded in the shadow pass while the right half (x > 0) casts a shadow!
	blockerMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(2, 2, 2.0), render3d.MeshUpload{Label: "cutout-blocker"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = blockerMesh.Close() })

	floorMat := render3d.DefaultMaterial()
	floorMat.BaseColorFactor = [4]float32{0.85, 0.85, 0.85, 1}
	floorMat.RoughnessFactor = 0.9

	receiver, err := floorMat.WithHooks(nil, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
		Label:        "cutout-receiver",
		CameraLayout: camBuf.Layout(),
		LightLayout:  lightBuf.Layout(),
		ShadowLayout: sm.Layout(),
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("receiver: %v", err)
	}
	t.Cleanup(func() { _ = receiver.Close() })

	blocker, err := floorMat.WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:          "cutout-blocker",
		CameraLayout:   camBuf.Layout(),
		LightLayout:    lightBuf.Layout(),
		ShadowLayout:   sm.Layout(),
		DepthFormat:    gpu.FormatDepth32Float,
		ShadowCullMode: gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("blocker: %v", err)
	}
	t.Cleanup(func() { _ = blocker.Close() })

	receiver.BeginFrame()
	blocker.BeginFrame()
	if err := receiver.Sync(dev); err != nil {
		t.Fatalf("receiver.Sync: %v", err)
	}
	if err := blocker.Sync(dev); err != nil {
		t.Fatalf("blocker.Sync: %v", err)
	}

	enc := dev.BeginEncoder()
	sp := sm.BeginShadowPass(dev, enc)
	if err := blocker.DrawDirectionalShadowCaster(dev, sp, sm, blockerMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawDirectionalShadowCaster: %v", err)
	}
	sp.End()

	fp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	fp.SetBindGroup(2, lightBuf.BindGroup())
	fp.SetBindGroup(3, sm.BindGroup())
	receiver.Draw(fp, floorMesh)
	fp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}

	img := sr.Image()
	// x = -1.0 -> px = 24 (lit because blocker's left half was discarded by SurfaceHook!)
	// x = +1.0 -> px = 40 (shadowed because blocker's right half was NOT discarded!)
	litLum := hookLum(img.RGBAAt(24, 32))
	shadowLum := hookLum(img.RGBAAt(40, 32))
	if !(litLum > shadowLum+40) {
		t.Fatalf("ShadowAlphaTest cutout: discarded-side lum=%.1f vs opaque-side lum=%.1f, want discarded side brightly lit", litLum, shadowLum)
	}
}

func TestHookedPBRCustomParamsMat3Mat4TextureStorageBuffer(t *testing.T) {
	hooks := render3d.PBRShaderHooks{
		VertexHook: `
let shifted = params.local_xform * vec4<f32>(pos, 1.0);
pos = shifted.xyz;
`,
		SurfaceHook: `
let tex = textureSample(tint_map, tint_map_sampler, uv);
let mcol = params.color_basis * vec3<f32>(0.0, 1.0, 0.0);
let sbuf = palette_buf[0].rgb;
base_color = vec3<f32>(0.0);
emissive = tex.rgb * mcol + sbuf;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "color_basis", Kind: render3d.ParamMat3},
			{Name: "local_xform", Kind: render3d.ParamMat4},
			{Name: "tint_map", Kind: render3d.ParamTexture},
			{Name: "palette_buf", Kind: render3d.ParamStorageBuffer},
		},
	}

	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{Z: 4}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-2, 2, -2, 2, 0.5, 10), eye))

	mat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:        "custom-params-hook",
		CameraLayout: camBuf.Layout(),
		LinearOutput: true,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	basis := math3d.Mat3{
		0.0, 0.0, 0.0,
		0.5, 0.25, 0.0,
		0.0, 0.0, 0.0,
	}
	if err := mat.SetMat3("color_basis", basis); err != nil {
		t.Fatalf("SetMat3: %v", err)
	}
	if err := mat.SetMat4("local_xform", math3d.Translate(math3d.Vec3{X: 1.0})); err != nil {
		t.Fatalf("SetMat4: %v", err)
	}

	tex, err := render3d.UploadTexture(nil, dev, hookSolidRGBA(2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255}), render3d.TextureUpload{Label: "white-tint"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	if err := mat.SetTexture("tint_map", tex, nil); err != nil {
		t.Fatalf("SetTexture: %v", err)
	}

	rawSB := make([]byte, 16)
	binary.LittleEndian.PutUint32(rawSB[8:12], math.Float32bits(0.5))
	binary.LittleEndian.PutUint32(rawSB[12:16], math.Float32bits(1.0))
	sb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "hook-sb", Size: 16, Usage: gpu.UsageStorage | gpu.UsageCopyDst})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	dev.WriteBuffer(sb, 0, rawSB)
	t.Cleanup(func() { _ = sb.Close() })
	if err := mat.SetStorageBuffer("palette_buf", sb); err != nil {
		t.Fatalf("SetStorageBuffer: %v", err)
	}

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1.6, Y: -0.6, Z: 0},
			{X: -0.4, Y: -0.6, Z: 0},
			{X: -0.4, Y: 0.6, Z: 0},
			{X: -1.6, Y: 0.6, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "xform-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	mat.BeginFrame()
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}

	c := sr.Image().RGBAAt(size/2, size/2)
	gotR, gotG, gotB := float32(c.R)/255, float32(c.G)/255, float32(c.B)/255
	if !(math.Abs(float64(gotR-0.5)) <= 0.04) || !(math.Abs(float64(gotG-0.25)) <= 0.04) || !(math.Abs(float64(gotB-0.5)) <= 0.04) {
		t.Fatalf("center pixel = %v [%.3f,%.3f,%.3f], want ~[0.50, 0.25, 0.50]", c, gotR, gotG, gotB)
	}
}

func TestHookedPBRMultiDrawRingIsolationRetainedAndTracking(t *testing.T) {
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
base_color = vec3<f32>(0.0);
emissive = params.tint.rgb;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: math3d.Vec4{W: 1}},
		},
	}

	const w, h = 64, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{Z: 4}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-2, 2, -1, 1, 0.5, 10), eye))

	scope := core.NewRoot(core.RootOptions{})
	beforeTracked := countHookedResources()

	mat, err := render3d.DefaultMaterial().WithHooks(scope, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:        "ring-isolation",
		CameraLayout: camBuf.Layout(),
		LinearOutput: true,
		DepthFormat:  gpu.FormatDepth32Float,
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}

	if afterCreate := countHookedResources(); afterCreate <= beforeTracked {
		t.Fatalf("expected tracked GPU resources to increase after NewHookedPBRMaterial: before=%d after=%d", beforeTracked, afterCreate)
	}

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.4, Y: -0.4, Z: 0},
			{X: 0.4, Y: -0.4, Z: 0},
			{X: 0.4, Y: 0.4, Z: 0},
			{X: -0.4, Y: 0.4, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "small-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	// Record 20 draws in one encoder (exceeding initial ring cap of 8 to trigger ring growth and retirement).
	mat.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	for i := range 20 {
		switch i {
		case 0:
			mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: -1.0}))
			_ = mat.SetColor("tint", core.RGB(0xFF0000))
		case 19:
			mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: 1.0}))
			_ = mat.SetColor("tint", core.RGB(0x0000FF))
		default:
			mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: 10.0}))
			_ = mat.SetColor("tint", core.RGB(0x00FF00))
		}
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync(%d): %v", i, err)
		}
		mat.Draw(pass, quad)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}

	mat.BeginFrame()

	img := sr.Image()
	cLeft := img.RGBAAt(16, 16)
	cRight := img.RGBAAt(48, 16)
	if !(cLeft.R > 240 && cLeft.G < 10 && cLeft.B < 10) {
		t.Fatalf("left quad (draw 0) = %v, want pure red (dynamic offset isolation failed)", cLeft)
	}
	if !(cRight.B > 240 && cRight.R < 10 && cRight.G < 10) {
		t.Fatalf("right quad (draw 19) = %v, want pure blue", cRight)
	}

	scope.Dispose()
	if mat.Valid() {
		t.Fatalf("mat.Valid() = true after owning scope disposal")
	}
	if afterDispose := countHookedResources(); afterDispose != beforeTracked {
		t.Fatalf("tracked GPU resources after scope disposal = %d, want %d", afterDispose, beforeTracked)
	}
}

func countHookedResources() int {
	n := 0
	for _, r := range render3d.Resources() {
		if strings.Contains(r.Owner, "pbr_hooks") || strings.Contains(r.Label, "ring-isolation") {
			n++
		}
	}
	return n
}

func TestHookedPBRBeginFramePinnedCleanRingIsolation(t *testing.T) {
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
base_color = vec3<f32>(0.0, 0.0, 0.0);
emissive = params.tint.rgb;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: math3d.Vec4{X: 1, W: 1}},
		},
	}

	const w, h = 96, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{Z: 4}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-3, 3, -1, 1, 0.5, 10), eye))

	mat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:        "pinned-ring",
		CameraLayout: camBuf.Layout(),
		LinearOutput: true,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.6, Y: -0.6, Z: 0},
			{X: 0.6, Y: -0.6, Z: 0},
			{X: 0.6, Y: 0.6, Z: 0},
			{X: -0.6, Y: 0.6, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "pinned-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	// Test both pinnedSlot == 0 (Frame 1 ends on slot 0) and pinnedSlot == 1 (Frame 1 ends on slot 1).
	for _, endSlot := range []int{0, 1} {
		// Frame 1: leave customRing resting at endSlot with RED.
		mat.BeginFrame()
		enc1 := dev.BeginEncoder()
		p1 := enc1.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		p1.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if endSlot == 1 {
			_ = mat.SetColor("tint", core.RGB(0x808080))
			if err := mat.Sync(dev); err != nil {
				t.Fatalf("frame1 pre-Sync: %v", err)
			}
			mat.Draw(p1, quad)
		}
		_ = mat.SetColor("tint", core.RGB(0xFF0000))
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("frame1 Sync: %v", err)
		}
		mat.Draw(p1, quad)
		p1.End()
		dev.Submit(enc1.Finish())
		sr.WaitIdle()

		// Frame 2: ONE encoder where Draw 1 leaves customRing CLEAN (RED), Draw 2 dirties customRing (GREEN), Draw 3 dirties customRing (BLUE).
		mat.BeginFrame()
		enc2 := dev.BeginEncoder()
		p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		p2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

		// Draw 1: left quad, customRing intentionally NOT dirtied.
		mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: -2.0}))
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("frame2 Sync(1): %v", err)
		}
		mat.Draw(p2, quad)

		// Draw 2: center quad, customRing dirtied to GREEN.
		mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: 0.0}))
		_ = mat.SetColor("tint", core.RGB(0x00FF00))
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("frame2 Sync(2): %v", err)
		}
		mat.Draw(p2, quad)

		// Draw 3: right quad, customRing dirtied to BLUE.
		mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: 2.0}))
		_ = mat.SetColor("tint", core.RGB(0x0000FF))
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("frame2 Sync(3): %v", err)
		}
		mat.Draw(p2, quad)

		p2.End()
		dev.Submit(enc2.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device (endSlot=%d): %v", endSlot, err)
		}

		img := sr.Image()
		c1 := img.RGBAAt(16, 16)
		c2 := img.RGBAAt(48, 16)
		c3 := img.RGBAAt(80, 16)
		if !(c1.R > 240 && c1.G < 10 && c1.B < 10) {
			t.Fatalf("endSlot=%d Draw 1 (pinned clean ring) = %v, want pure red", endSlot, c1)
		}
		if !(c2.G > 240 && c2.R < 10 && c2.B < 10) {
			t.Fatalf("endSlot=%d Draw 2 = %v, want pure green", endSlot, c2)
		}
		if !(c3.B > 240 && c3.R < 10 && c3.G < 10) {
			t.Fatalf("endSlot=%d Draw 3 = %v, want pure blue", endSlot, c3)
		}
	}
}

func TestHookedPBRSRGBTargetAvoidsDoubleGammaAndStandaloneToneMapNone(t *testing.T) {
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
base_color = vec3<f32>(0.0, 0.0, 0.0);
emissive = params.radiance.rgb;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "radiance", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 0.25, Y: 0.5, Z: 0.0, W: 1}},
		},
	}

	const w, h = 16, 16
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{Z: 3}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-1, 1, -1, 1, 0.5, 10), eye))

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "srgb-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	renderFmt := func(t *testing.T, fmtTex gpu.TextureFormat, tm render3d.ToneMapOperator, rad math3d.Vec4) color.RGBA {
		t.Helper()
		dst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "rt",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    fmtTex,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture(%v): %v", fmtTex, err)
		}
		defer func() { _ = dst.Close() }()

		mat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
			Label:        "srgb-check",
			CameraLayout: camBuf.Layout(),
			ColorFormat:  fmtTex,
			ToneMap:      tm,
		})
		if err != nil {
			t.Fatalf("WithHooks(%v, %v): %v", fmtTex, tm, err)
		}
		defer func() { _ = mat.Close() }()
		if err := mat.SetVec4("radiance", rad); err != nil {
			t.Fatalf("SetVec4: %v", err)
		}
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync: %v", err)
		}

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: dst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		mat.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device: %v", err)
		}

		var raw []byte
		dev.ReadTexture(dst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
			if err != nil {
				t.Fatalf("ReadTexture(%v): %v", fmtTex, err)
			}
			raw = append([]byte(nil), px...)
		})
		sr.WaitIdle()
		off := ((h/2)*w + w/2) * 4
		return color.RGBA{R: raw[off], G: raw[off+1], B: raw[off+2], A: raw[off+3]}
	}

	rad := math3d.Vec4{X: 0.25, Y: 0.5, Z: 0.0, W: 1}
	for _, tm := range []render3d.ToneMapOperator{render3d.ToneMapNone, render3d.ToneMapReinhard, render3d.ToneMapACES} {
		unorm := renderFmt(t, gpu.FormatRGBA8Unorm, tm, rad)
		srgb := renderFmt(t, gpu.FormatRGBA8UnormSRGB, tm, rad)
		diff := func(a, b uint8) int {
			d := int(a) - int(b)
			if d < 0 {
				return -d
			}
			return d
		}
		if diff(unorm.R, srgb.R) > 3 || diff(unorm.G, srgb.G) > 3 || diff(unorm.B, srgb.B) > 3 {
			t.Fatalf("ToneMap=%v: RGBA8Unorm %v vs RGBA8UnormSRGB %v differ (double gamma!)", tm, unorm, srgb)
		}
		// Pure black channel (Z=0.0) must stay exactly 0 (no 1e-5 lift).
		if unorm.B != 0 || srgb.B != 0 {
			t.Fatalf("ToneMap=%v: pure black channel lifted: unorm=%v srgb=%v", tm, unorm, srgb)
		}
	}

	// Standalone ToneMapNone must apply direct linear-to-sRGB (0.5 -> ~188), NOT Reinhard (0.5/1.5 -> ~155).
	nonePx := renderFmt(t, gpu.FormatRGBA8Unorm, render3d.ToneMapNone, rad)
	if nonePx.G < 182 || nonePx.G > 194 {
		t.Fatalf("standalone ToneMapNone linear 0.5 encoded G=%d, want ~188 (direct linear_to_srgb, not Reinhard)", nonePx.G)
	}
}

func TestPBRHooksFullFeatureStackFitsWGSLLimit(t *testing.T) {
	richHooks := render3d.PBRShaderHooks{
		Prelude: `
fn hook_wave(p: vec3<f32>, t: f32, amp: f32) -> f32 {
	return sin(p.x * 2.5 + t) * cos(p.z * 1.7 - t * 0.5) * amp;
}
fn hook_noise(uv: vec2<f32>) -> f32 {
	return fract(sin(dot(uv, vec2<f32>(12.9898, 78.233))) * 43758.5453);
}
`,
		VertexHook: `
let w = hook_wave(pos, time, params.wave_amp);
pos.y = pos.y + w;
let transformed = (params.warp * vec4<f32>(pos, 1.0)).xyz;
pos = mix(pos, transformed, 0.1);
`,
		SurfaceHook: `
let n = hook_noise(uv * 4.0) * textureSample(mask_tex, mask_tex_sampler, uv).r;
if (n < params.dissolve) {
	discard;
}
let edge = smoothstep(params.dissolve, params.dissolve + 0.08, n);
let pal = palette[0].rgb;
base_color = mix(base_color, pal, clamp(world_pos.y * 0.2, 0.0, 1.0));
emissive = emissive + params.edge_tint.rgb * (1.0 - edge) * 2.0;
clearcoat = 0.6;
sheen_color = vec3<f32>(0.2, 0.25, 0.3);
`,
		ShadowAlphaTest: true,
		Params: []render3d.ShaderParamDesc{
			{Name: "wave_amp", Kind: render3d.ParamFloat, Default: float32(0.15)},
			{Name: "dissolve", Kind: render3d.ParamFloat, Default: float32(0.2)},
			{Name: "edge_tint", Kind: render3d.ParamColor, Default: math3d.Vec4{X: 1, Y: 0.4, Z: 0.1, W: 1}},
			{Name: "warp", Kind: render3d.ParamMat4},
			{Name: "mask_tex", Kind: render3d.ParamTexture},
			{Name: "palette", Kind: render3d.ParamStorageBuffer},
		},
	}
	opts := render3d.HookedPBRCompileOptions{
		Label:              "full-stack-budget",
		UseLightRig:        true,
		ClusteredLights:    true,
		UseSpotShadowAtlas: true,
		InlineFog:          true,
		EnableSSAO:         true,
		InlineIBL:          true,
		ToneMap:            render3d.ToneMapACES,
	}
	compiled, err := render3d.CompileHookedPBRShaders(richHooks, opts)
	if err != nil {
		t.Fatalf("CompileHookedPBRShaders: %v", err)
	}
	// gpu.CompileWGSL accepts up to 256 KiB of pipeline source; the full library stack must leave at least half of it to the user's hooks.
	const fullStackWGSLBudget = 128 << 10
	if len(compiled.WGSL) >= fullStackWGSLBudget {
		t.Fatalf("full feature stack forward WGSL length = %d bytes, want < %d", len(compiled.WGSL), fullStackWGSLBudget)
	}
	if err := render3d.CompileCheckPBRHooks(richHooks, opts); err != nil {
		t.Fatalf("CompileCheckPBRHooks(full stack): %v", err)
	}
}

func TestHookedPBRHalfResSSAOScreenUV(t *testing.T) {
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
base_color = vec3<f32>(0.0, 0.0, 0.0);
emissive = vec3<f32>(ssao, ssao, ssao);
`,
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{Z: 3}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-1, 1, -1, 1, 0.5, 10), eye))

	// Half-res (32x32) SSAO texture: left half = 0 (occluded), right half = 255 (unoccluded).
	const aoW, aoH = 32, 32
	aoPx := make([]byte, aoW*aoH*4)
	for y := range aoH {
		for x := range aoW {
			off := (y*aoW + x) * 4
			var v byte
			if x >= aoW/2 {
				v = 255
			}
			aoPx[off+0] = v
			aoPx[off+1] = v
			aoPx[off+2] = v
			aoPx[off+3] = 255
		}
	}
	ssaoTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: aoW, Height: aoH, Format: gpu.FormatRGBA8Unorm, Pixels: aoPx,
	}, render3d.TextureUpload{Label: "half-res-ssao"})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	t.Cleanup(func() { _ = ssaoTex.Close() })

	mat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:        "half-res-ssao",
		CameraLayout: camBuf.Layout(),
		EnableSSAO:   true,
		LinearOutput: true,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if err := mat.SetSSAOTexture(ssaoTex, 1.0); err != nil {
		t.Fatalf("SetSSAOTexture: %v", err)
	}
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "fs-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x008000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}

	img := sr.Image()
	cLeft := img.RGBAAt(16, 32)
	cRight := img.RGBAAt(48, 32)
	if cLeft.R > 10 {
		t.Fatalf("half-res SSAO left quarter = %v, want dark (<10)", cLeft)
	}
	if cRight.R < 245 {
		t.Fatalf("half-res SSAO right quarter = %v, want bright (>245)", cRight)
	}
}

func TestHookedPBRSpotShadowAtlasAndColoredShadowCasters(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	eye := math3d.Vec3{X: 0, Y: 6, Z: 0.01}
	camBuf.Write(hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Z: -1}), math3d.Ortho(-3, 3, -3, 3, 0.5, 20), eye))

	spot := render3d.SpotLight{
		Position:       math3d.Vec3{X: 0, Y: 5, Z: 0.001},
		Direction:      math3d.Vec3{Y: -1},
		Color:          math3d.Vec3{X: 1, Y: 1, Z: 1},
		Intensity:      30,
		Range:          15,
		InnerConeAngle: 0.6,
		OuterConeAngle: 1.0,
	}
	rig := render3d.LightRig{
		Spot:    []render3d.SpotLight{spot},
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.02},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	atlasCfg := render3d.DefaultSpotShadowConfig()
	atlasCfg.Resolution = 128
	atlasCfg.MaxCasters = 8
	atlasCfg.Filter = render3d.LocalShadowFilterHard
	atlas, err := render3d.NewSpotShadowAtlas(nil, dev, atlasCfg)
	if err != nil {
		t.Fatalf("NewSpotShadowAtlas: %v", err)
	}
	t.Cleanup(func() { _ = atlas.Close() })
	if err := atlas.Update(dev, []render3d.SpotLight{spot}); err != nil {
		t.Fatalf("atlas.Update: %v", err)
	}

	hooks := render3d.PBRShaderHooks{
		VertexHook: `pos.x = pos.x + params.shift_x;`,
		Params: []render3d.ShaderParamDesc{
			{Name: "shift_x", Kind: render3d.ParamFloat, Default: float32(1.2)},
		},
	}
	casterMat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:                 "atlas-caster",
		CameraLayout:          camBuf.Layout(),
		LightLayout:           lightBuf.Layout(),
		SpotShadowAtlasLayout: atlas.Layout(),
		DepthFormat:           gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks(atlas): %v", err)
	}
	t.Cleanup(func() { _ = casterMat.Close() })

	floorMesh, err := render3d.UploadMesh(nil, dev, hookPlaneMesh(3, 3, 0), render3d.MeshUpload{Label: "floor"})
	if err != nil {
		t.Fatalf("UploadMesh(floor): %v", err)
	}
	t.Cleanup(func() { _ = floorMesh.Close() })
	boxMesh, err := render3d.UploadMesh(nil, dev, hookBoxMesh(0.6, 0.3, 0.6), render3d.MeshUpload{Label: "box"})
	if err != nil {
		t.Fatalf("UploadMesh(box): %v", err)
	}
	t.Cleanup(func() { _ = boxMesh.Close() })

	// Render atlas tile mixing hooked DrawSpotShadowAtlasCaster and unhooked atlas.DrawCaster.
	enc := dev.BeginEncoder()
	sp := atlas.BeginTilePass(dev, enc, 0)
	if err := casterMat.DrawSpotShadowAtlasCaster(dev, sp, atlas, 0, boxMesh, math3d.Translate(math3d.Vec3{Y: 1.5})); err != nil {
		t.Fatalf("DrawSpotShadowAtlasCaster: %v", err)
	}
	// Invalid tile must fail cleanly.
	if err := casterMat.DrawSpotShadowAtlasCaster(dev, sp, atlas, 3, boxMesh, math3d.Mat4Identity()); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Fatalf("DrawSpotShadowAtlasCaster(invalid tile) err = %v, want ErrInvalidLocalShadow", err)
	}
	// Unhooked caster after hooked caster confirms curPipe was invalidated.
	atlas.DrawCaster(sp, boxMesh, math3d.Translate(math3d.Vec3{X: 10, Y: 1.5}))
	sp.End()

	fp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	fp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	fp.SetBindGroup(uint32(casterMat.LightGroup()), lightBuf.BindGroup())
	fp.SetBindGroup(uint32(casterMat.SpotShadowAtlasGroup()), atlas.BindGroup())
	_ = casterMat.SetFloat("shift_x", 0)
	_ = casterMat.Sync(dev)
	casterMat.Draw(fp, floorMesh)
	fp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}

	img := sr.Image()
	// Deformed shadow sits at +X (right side), while -X (left side) stays lit.
	litPx := img.RGBAAt(18, 32)
	shadowPx := img.RGBAAt(46, 32)
	if int(litPx.R) <= int(shadowPx.R)+20 {
		t.Fatalf("spot shadow atlas deformed shadow not visible: lit=%v shadow=%v", litPx, shadowPx)
	}

	// Verify VertexColors: true colored shadow caster helpers work across all shadow map types.
	coloredMeshData := render3d.ColoredMesh{
		Positions: []math3d.Vec3{{X: -0.5, Y: 1, Z: -0.5}, {X: 0.5, Y: 1, Z: -0.5}, {X: 0, Y: 1, Z: 0.5}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 0.5, Y: 1}},
		Colors:    []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}},
		Indices:   []uint32{0, 2, 1},
	}
	coloredMesh, err := render3d.UploadColoredMesh(nil, dev, coloredMeshData, render3d.MeshUpload{Label: "colored-tri"})
	if err != nil {
		t.Fatalf("UploadColoredMesh: %v", err)
	}
	t.Cleanup(func() { _ = coloredMesh.Close() })

	coloredMat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
		Label:        "colored-caster",
		CameraLayout: camBuf.Layout(),
		VertexColors: true,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("WithHooks(colored): %v", err)
	}
	t.Cleanup(func() { _ = coloredMat.Close() })

	dirOpts := render3d.DefaultShadowMapOptions()
	dirOpts.Resolution = 64
	dirSM, err := render3d.NewDirectionalShadowMap(nil, dev, dirOpts)
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = dirSM.Close() })
	dirCfg := render3d.DefaultDirectionalShadowConfig()
	dirCfg.Direction = math3d.Vec3{Y: -1}
	dirCfg.Resolution = 64
	if _, err := dirSM.Update(dev, dirCfg); err != nil {
		t.Fatalf("dirSM.Update: %v", err)
	}

	csmCfg := render3d.DefaultCSMConfig()
	csmCfg.Resolution = 64
	csmCfg.CascadeCount = 2
	csm, err := render3d.NewCascadedShadowMap(nil, dev, csmCfg)
	if err != nil {
		t.Fatalf("NewCascadedShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = csm.Close() })
	viewMat := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Z: -1})
	projMat := math3d.Perspective(0.9, 1, 0.5, 20)
	csmFrame := render3d.FitCascades(viewMat, projMat, 0.5, 20, math3d.Vec3{Y: -1}, csmCfg)
	if err := csm.Update(dev, csmFrame); err != nil {
		t.Fatalf("csm.Update: %v", err)
	}

	spotCfg := render3d.DefaultSpotShadowConfig()
	spotCfg.Resolution = 64
	spotSM, err := render3d.NewSpotShadowMap(nil, dev, spotCfg)
	if err != nil {
		t.Fatalf("NewSpotShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = spotSM.Close() })
	if err := spotSM.Update(dev, spot); err != nil {
		t.Fatalf("spotSM.Update: %v", err)
	}

	ptCfg := render3d.DefaultPointShadowConfig()
	ptCfg.FaceResolution = 32
	ptSM, err := render3d.NewPointShadowMap(nil, dev, ptCfg)
	if err != nil {
		t.Fatalf("NewPointShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = ptSM.Close() })
	if err := ptSM.Update(dev, render3d.PointLight{Position: math3d.Vec3{Y: 3}, Range: 10, Intensity: 10}); err != nil {
		t.Fatalf("ptSM.Update: %v", err)
	}

	enc2 := dev.BeginEncoder()
	pDir := dirSM.BeginShadowPass(dev, enc2)
	if err := coloredMat.DrawColoredDirectionalShadowCaster(dev, pDir, dirSM, coloredMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawColoredDirectionalShadowCaster: %v", err)
	}
	pDir.End()

	pCSM := csm.BeginCascadePass(enc2, 0)
	if err := coloredMat.DrawColoredCSMCaster(dev, pCSM, csm, 0, coloredMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawColoredCSMCaster: %v", err)
	}
	pCSM.End()

	pSpot := spotSM.BeginShadowPass(dev, enc2)
	if err := coloredMat.DrawColoredSpotShadowCaster(dev, pSpot, spotSM, coloredMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawColoredSpotShadowCaster: %v", err)
	}
	pSpot.End()

	pAtlas := atlas.BeginTilePass(dev, enc2, 0)
	if err := coloredMat.DrawColoredSpotShadowAtlasCaster(dev, pAtlas, atlas, 0, coloredMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawColoredSpotShadowAtlasCaster: %v", err)
	}
	pAtlas.End()

	pPt := ptSM.BeginFacePass(dev, enc2, gpu.CubeFaceNegY)
	if err := coloredMat.DrawColoredPointShadowCaster(dev, pPt, ptSM, gpu.CubeFaceNegY, coloredMesh, math3d.Mat4Identity()); err != nil {
		t.Fatalf("DrawColoredPointShadowCaster: %v", err)
	}
	pPt.End()

	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("colored shadow casters software device: %v", err)
	}
}

func TestHookedPBRRetainedSurvivesDeviceLoss(t *testing.T) {
	const size = 64
	var (
		camBuf    *gpu.Buffer
		camLayout *gpu.BindGroupLayout
		camBG     *gpu.BindGroup
		quad      *render3d.GPUMesh
		palBuf    *gpu.Buffer
		mat       *render3d.HookedPBRMaterial
		curDev    *gpu.Device
	)
	hooks := render3d.PBRShaderHooks{
		SurfaceHook: `
base_color = vec3<f32>(0.0, 0.0, 0.0);
emissive = palette[0].rgb * params.tint.rgb * ssao;
`,
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}},
			{Name: "palette", Kind: render3d.ParamStorageBuffer},
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "hooked-viewport",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				curDev = dev
				if camBuf == nil {
					eye := math3d.Vec3{Z: 3}
					u := hookCamUniform(math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3{Y: 1}), math3d.Ortho(-1, 1, -1, 1, 0.5, 10), eye)
					var camBytes [render3d.CameraUniformSize]byte
					u.Encode(camBytes[:])
					var err error
					camBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
						Label:    "retained-cam",
						Size:     render3d.CameraUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     camBytes[:],
						Retained: true,
					})
					if err != nil {
						t.Fatalf("CreateBuffer(cam): %v", err)
					}
					camLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
						Label: "retained-cam-layout",
						Entries: []gpu.BindGroupLayoutEntry{{
							Binding:    0,
							Visibility: gpu.StageVertex | gpu.StageFragment,
							Type:       gpu.BindingUniform,
						}},
						Retained: true,
					})
					if err != nil {
						t.Fatalf("CreateBindGroupLayoutDesc(cam): %v", err)
					}
					camBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
						Label:   "retained-cam-bg",
						Layout:  camLayout,
						Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: camBuf, Size: render3d.CameraUniformSize}},
					})
					if err != nil {
						t.Fatalf("CreateBindGroupDesc(cam): %v", err)
					}
				}
				if quad == nil {
					var err error
					quad, err = render3d.UploadMesh(cx, dev, render3d.Mesh{
						Positions: []math3d.Vec3{
							{X: -1, Y: -1, Z: 0},
							{X: 1, Y: -1, Z: 0},
							{X: 1, Y: 1, Z: 0},
							{X: -1, Y: 1, Z: 0},
						},
						Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
						UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
						Indices: []uint32{0, 1, 2, 0, 2, 3},
					}, render3d.MeshUpload{Label: "retained-quad", Retained: true})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
				}
				if palBuf == nil {
					raw := make([]byte, 16)
					binary.LittleEndian.PutUint32(raw[0:], math.Float32bits(1.0))
					binary.LittleEndian.PutUint32(raw[4:], math.Float32bits(1.0))
					binary.LittleEndian.PutUint32(raw[8:], math.Float32bits(1.0))
					binary.LittleEndian.PutUint32(raw[12:], math.Float32bits(1.0))
					var err error
					palBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
						Label:    "retained-palette",
						Size:     16,
						Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
						Data:     raw,
						Retained: true,
					})
					if err != nil {
						t.Fatalf("CreateBuffer: %v", err)
					}
				}
				if mat == nil {
					var err error
					mat, err = render3d.DefaultMaterial().WithHooks(cx, dev, nil, hooks, render3d.HookedPBRMaterialOptions{
						Label:        "retained-hooked",
						CameraLayout: camLayout,
						EnableSSAO:   true,
						InlineIBL:    true,
						LinearOutput: true,
						DepthFormat:  gpu.FormatDepth24Plus,
						Retained:     true,
					})
					if err != nil {
						t.Fatalf("WithHooks: %v", err)
					}
					if err := mat.SetStorageBuffer("palette", palBuf); err != nil {
						t.Fatalf("SetStorageBuffer: %v", err)
					}
					if err := mat.SetColor("tint", core.RGB(0x20A0FF)); err != nil {
						t.Fatalf("SetColor: %v", err)
					}
					if err := mat.Sync(dev); err != nil {
						t.Fatalf("Sync: %v", err)
					}
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				mat.BeginFrame()
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				pass.ClearDepth(1)
				pass.SetBindGroup(render3d.CameraGroup, camBG)
				mat.Draw(pass, quad)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:hooked-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels before loss: %v", err)
	}
	c0 := img.RGBAAt(size/2, size/2)
	if c0.B < 240 || c0.G < 145 || c0.G > 175 || c0.R > 45 {
		t.Fatalf("before device loss pixel = %v, want ~(32,160,255)", c0)
	}

	app.TriggerGPUDeviceLost("id:hooked-viewport", nsgotest.GPULostContextLost, "context lost")
	if mat.Valid() {
		t.Fatal("HookedPBRMaterial still valid while device is lost")
	}

	app.RestoreGPUDevice("id:hooked-viewport")
	if !mat.Valid() {
		t.Fatal("retained HookedPBRMaterial not valid after device restore")
	}
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:hooked-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	c1 := img.RGBAAt(size/2, size/2)
	if c1.B < 240 || c1.G < 145 || c1.G > 175 || c1.R > 45 {
		t.Fatalf("after device restore pixel = %v, want ~(32,160,255)", c1)
	}

	// Updating custom params on the restored device must also take effect cleanly.
	app.Post(func() {
		if err := mat.SetColor("tint", core.RGB(0xFF4080)); err != nil {
			t.Fatalf("SetColor after restore: %v", err)
		}
		if err := mat.Sync(curDev); err != nil {
			t.Fatalf("Sync after restore: %v", err)
		}
	})
	app.Settle()
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:hooked-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels after post-restore update: %v", err)
	}
	c2 := img.RGBAAt(size/2, size/2)
	if c2.R < 240 || c2.G < 50 || c2.G > 80 || c2.B < 115 || c2.B > 145 {
		t.Fatalf("after post-restore update pixel = %v, want ~(255,64,128)", c2)
	}
}

func TestHookedPBRValidationDrawVisibilityAndFramedRetirement(t *testing.T) {
	// NIT #13: reserved "params" and "HookParams" names rejected in both Validate and CompileHookedPBRShaders.
	for _, reserved := range []string{"params", "HookParams"} {
		h := render3d.PBRShaderHooks{
			Params: []render3d.ShaderParamDesc{{Name: reserved, Kind: render3d.ParamFloat}},
		}
		if err := h.Validate(); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("Validate(%q) err = %v, want ErrInvalidPBRHook", reserved, err)
		}
		if _, err := render3d.CompileHookedPBRShaders(h, render3d.HookedPBRCompileOptions{}); !errors.Is(err, render3d.ErrInvalidPBRHook) {
			t.Fatalf("CompileHookedPBRShaders(%q) err = %v, want ErrInvalidPBRHook", reserved, err)
		}
	}

	// SHOULD FIX #10: UseDrawBuffer reads _r3d_draw.visibility.w (depth layer) and _r3d_draw.visibility.y (alpha hash + dissolve).
	compiledDraw, err := render3d.CompileHookedPBRShaders(render3d.PBRShaderHooks{ShadowAlphaTest: true}, render3d.HookedPBRCompileOptions{
		UseDrawBuffer: true,
	})
	if err != nil {
		t.Fatalf("CompileHookedPBRShaders(UseDrawBuffer): %v", err)
	}
	if !strings.Contains(compiledDraw.WGSL, "bitcast<f32>(_r3d_draw.visibility.w)") {
		t.Fatalf("UseDrawBuffer forward WGSL missing _r3d_draw.visibility.w depth layer read")
	}
	if !strings.Contains(compiledDraw.WGSL, "_r3d_draw.visibility.y & 65536u") {
		t.Fatalf("UseDrawBuffer forward WGSL missing _r3d_draw.visibility.y alpha-hash check")
	}
	// NIT #14: ShadowAlphaTest shadow fragment shader must also include visibility dither discard.
	if !strings.Contains(compiledDraw.ShadowWGSL, "_r3d_hook_visibility_dither_discard") {
		t.Fatalf("ShadowAlphaTest ShadowWGSL missing visibility dither discard")
	}

	// MUST FIX #3 + NIT #16: framed retirement does not prematurely close in-flight bind groups past 32 swaps; SetModelMatrix ignores NaN/Inf.
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mat, err := render3d.DefaultMaterial().WithHooks(nil, dev, nil, render3d.PBRShaderHooks{
		Params: []render3d.ShaderParamDesc{
			{Name: "tex", Kind: render3d.ParamTexture},
		},
	}, render3d.HookedPBRMaterialOptions{Label: "framed-retire"})
	if err != nil {
		t.Fatalf("WithHooks: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	// SetModelMatrix ignores NaN without error or corrupting state.
	nanMat := math3d.Mat4Identity()
	nanMat[0] = float32(math.NaN())
	mat.SetModelMatrix(nanMat)

	// Framed caller: swap 50 distinct textures within one frame (exceeding 8 cache + 32 unframed cap).
	mat.BeginFrame()
	var seenBGs []*gpu.BindGroup
	for i := range 50 {
		tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{byte(i), 128, 255, 255},
		}, render3d.TextureUpload{Label: "swap-tex"})
		if err != nil {
			t.Fatalf("UploadTexturePixels(%d): %v", i, err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		if err := mat.SetTexture("tex", tex, nil); err != nil {
			t.Fatalf("SetTexture(%d): %v", i, err)
		}
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync(%d): %v", i, err)
		}
		seenBGs = append(seenBGs, mat.BindGroup())
	}
	// Every bind group created in this frame must still be valid until next BeginFrame!
	for i, bg := range seenBGs {
		if !bg.Valid() {
			t.Fatalf("framed retired BindGroup[%d] closed prematurely mid-frame before BeginFrame", i)
		}
	}
	mat.BeginFrame()
	// After BeginFrame, evicted bind groups (earliest ones) are released.
	if seenBGs[0].Valid() {
		t.Fatalf("evicted BindGroup[0] still valid after BeginFrame flush")
	}
}
