package scenemodel

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Advanced shadow bindings and texture-budget drop modes in scenemodel's scene bind group (@group(1)).
const (
	// sceneTransShadowUniformBinding and sceneTransShadowMapBinding follow sceneDecalAtlasBinding (21).
	// TransmissiveShadowWGSLAt uses textureLoad with manual bilinear filtering so it adds 0 samplers.
	sceneTransShadowUniformBinding = 22
	sceneTransShadowMapBinding     = 23

	sceneDropNone uint8 = iota
	sceneDropSpotShadow
	sceneDropPointShadow
	sceneDropCookieAtlas
)

func sceneShadowFilter(f sceneformat.ShadowFilter) render3d.ShadowFilter {
	switch f {
	case sceneformat.ShadowFilterHard:
		return render3d.ShadowFilterHard
	case sceneformat.ShadowFilterPCFSoft:
		return render3d.ShadowFilterPCFSoft
	case sceneformat.ShadowFilterPCSS:
		return render3d.ShadowFilterPCSS
	case sceneformat.ShadowFilterVSM:
		return render3d.ShadowFilterVSM
	default:
		return render3d.ShadowFilterPCF3x3
	}
}

func sceneLocalShadowFilter(f sceneformat.ShadowFilter) render3d.LocalShadowFilter {
	switch f {
	case sceneformat.ShadowFilterHard:
		return render3d.LocalShadowFilterHard
	case sceneformat.ShadowFilterPCFSoft:
		return render3d.LocalShadowFilterPCFSoft
	case sceneformat.ShadowFilterPCSS:
		return render3d.LocalShadowFilterPCSS
	case sceneformat.ShadowFilterVSM:
		return render3d.LocalShadowFilterPCFSoft
	default:
		return render3d.LocalShadowFilterPCF3x3
	}
}

func isColoredShadowCaster(m *Material) bool {
	if m == nil {
		return false
	}
	if m.Transmission > 0.001 {
		return true
	}
	return m.AlphaMode == render3d.AlphaBlend && m.BaseColor.W < 0.999 && m.BaseColor.W > 0.001
}

func transmissiveCasterFromMaterial(m *Material) render3d.TransmissiveShadowCaster {
	if m == nil {
		return render3d.TransmissiveShadowCaster{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Alpha: 1}
	}
	v := m.Volume
	hasAtten := v.AttenuationDistance > 0 && !math.IsInf(float64(v.AttenuationDistance), 0) && (v.AttenuationColor.X < 0.999 || v.AttenuationColor.Y < 0.999 || v.AttenuationColor.Z < 0.999)
	return render3d.TransmissiveShadowCaster{
		Color:            math3d.Vec3{X: m.BaseColor.X, Y: m.BaseColor.Y, Z: m.BaseColor.Z},
		Alpha:            m.BaseColor.W,
		Transmission:     m.Transmission,
		AttenuationColor: v.AttenuationColor,
		HasAttenuation:   hasAtten,
	}
}

func (r *Renderer) itemPartRecord(itemIdx int) *partRecord {
	if r == nil || itemIdx < 0 || itemIdx >= len(r.items) {
		return nil
	}
	hSlot, pIdx := splitDrawItemID(r.items[itemIdx].ID)
	if hSlot < 0 || hSlot >= len(r.handles) {
		return nil
	}
	he := &r.handles[hSlot]
	if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx < 0 || pIdx >= len(he.parts) {
		return nil
	}
	return &he.parts[pIdx]
}

func (r *Renderer) isItemColoredShadowCaster(itemIdx int) bool {
	if r == nil || r.transShadow == nil {
		return false
	}
	pr := r.itemPartRecord(itemIdx)
	if pr == nil || pr.part == nil {
		return false
	}
	return isColoredShadowCaster(&pr.part.Material)
}

// applySceneShadowWGSL adapts any scene shader WGSL source (lit or non-lit) to match r's Group 1 shadow layout:
// swapping bindings 5/6/7 to VSMShadowWGSL when r.vsmShadow != nil, injecting TransmissiveShadowWGSLAt when r.transShadow != nil,
// and dropping an unused Group 1 texture/sampler pair when both lit decals and colored shadows are active so total fragment
// sampled textures never exceed the 16-texture WebGPU limit.
func (r *Renderer) applySceneShadowWGSL(src string, lit bool) (string, error) {
	if r == nil {
		return src, nil
	}
	var err error
	if r.vsmShadow != nil {
		if src, err = withVSMShadowWGSL(src); err != nil {
			return "", err
		}
	}
	if r.transShadow != nil {
		if src, err = withColoredShadowWGSL(src, lit); err != nil {
			return "", err
		}
	}
	if r.sceneDropTex != sceneDropNone {
		if src, err = withDroppedSceneTextureWGSL(src, r.sceneDropTex); err != nil {
			return "", err
		}
	}
	return src, nil
}

// nonLitShaderModule compiles a non-lit shader (unlit, depth, normal, object ID) after aligning its Group 1 shadow declarations with r.sceneLayout.
func (r *Renderer) nonLitShaderModule(src string) (*gpu.ShaderModule, error) {
	var err error
	if src, err = r.applySceneShadowWGSL(src, false); err != nil {
		return nil, err
	}
	return compileCachedWGSL(src)
}

// withVSMShadowWGSL replaces the directional+CSM depth shadow declarations and scene_dir_shadow helper with VSMShadowWGSL at bindings 5, 6, 7.
func withVSMShadowWGSL(src string) (string, error) {
	start := strings.Index(src, "struct ShadowUniforms {")
	if start < 0 {
		return "", fmt.Errorf("scenemodel: VSM shader: missing ShadowUniforms")
	}
	anchor := "\nfn scene_dir_shadow(world_pos: vec3<f32>, n: vec3<f32>) -> f32 {"
	fnIdx := strings.Index(src[start:], anchor)
	if fnIdx < 0 {
		return "", fmt.Errorf("scenemodel: VSM shader: missing scene_dir_shadow")
	}
	fnAbs := start + fnIdx
	endRel := strings.Index(src[fnAbs+1:], "\n}\n")
	if endRel < 0 {
		return "", fmt.Errorf("scenemodel: VSM shader: unterminated scene_dir_shadow")
	}
	endAbs := fnAbs + 1 + endRel + len("\n}\n")
	vsm := rebindGroup1(render3d.VSMShadowWGSLForGroup(render3d.LightGroup), 5, 6, 7)
	vsmFn := "\nfn scene_dir_shadow(world_pos: vec3<f32>, n: vec3<f32>) -> f32 {\n\treturn sample_vsm_shadow(world_pos, n);\n}\n"
	return src[:start] + vsm + vsmFn + src[endAbs:], nil
}

// withColoredShadowWGSL injects TransmissiveShadowWGSLAt at bindings 22/23 and multiplies directional shadow visibility by sample_transmissive_shadow when lit is true.
func withColoredShadowWGSL(src string, lit bool) (string, error) {
	frag := strings.Index(src, "\n@fragment\n")
	if frag < 0 {
		return "", fmt.Errorf("scenemodel: colored shadow shader: missing @fragment")
	}
	transWGSL := render3d.TransmissiveShadowWGSLAt(render3d.LightGroup, sceneTransShadowUniformBinding, sceneTransShadowMapBinding)
	src = src[:frag] + "\n" + transWGSL + src[frag:]
	if !lit {
		return src, nil
	}
	const stdCall3 = "let dv = scene_dir_shadow(in.world_pos, n);\n\t\t\tdir_vis = vec3<f32>(dv, dv, dv);"
	const stdRepl3 = "let dv = scene_dir_shadow(in.world_pos, n);\n\t\t\tdir_vis = vec3<f32>(dv, dv, dv) * sample_transmissive_shadow(in.world_pos, n);"
	const stdCall = "let dv = scene_dir_shadow(in.world_pos, n);\n\t\tdir_vis = vec3<f32>(dv, dv, dv);"
	const stdRepl = "let dv = scene_dir_shadow(in.world_pos, n);\n\t\tdir_vis = vec3<f32>(dv, dv, dv) * sample_transmissive_shadow(in.world_pos, n);"
	const terrCall = "let dv = scene_dir_shadow(in.world_pos, geom_n);\n\t\tdir_vis = vec3<f32>(dv, dv, dv);"
	const terrRepl = "let dv = scene_dir_shadow(in.world_pos, geom_n);\n\t\tdir_vis = vec3<f32>(dv, dv, dv) * sample_transmissive_shadow(in.world_pos, geom_n);"
	if strings.Contains(src, stdCall3) {
		src = strings.Replace(src, stdCall3, stdRepl3, 1)
	} else if strings.Contains(src, stdCall) {
		src = strings.Replace(src, stdCall, stdRepl, 1)
	} else if strings.Contains(src, terrCall) {
		src = strings.Replace(src, terrCall, terrRepl, 1)
	}
	return src, nil
}

// withDroppedSceneTextureWGSL removes one unused Group 1 texture+sampler pair and stubs its sampling helper so Group 1 stays <= 6 sampled textures even when both lit decals and colored shadows are enabled.
func withDroppedSceneTextureWGSL(src string, drop uint8) (string, error) {
	switch drop {
	case sceneDropSpotShadow:
		src = strings.Replace(src, "@group(1) @binding(9) var spot_shadow_atlas_map: texture_depth_2d;\n", "", 1)
		src = strings.Replace(src, "@group(1) @binding(10) var spot_shadow_atlas_sampler: sampler_comparison;\n", "", 1)
		src = replaceWGSLFuncBody(src, "spot_shadow_atlas_tile_tap", "\treturn 1.0;\n")
	case sceneDropPointShadow:
		src = strings.Replace(src, "@group(1) @binding(12) var point_shadow_atlas_map: texture_depth_2d;\n", "", 1)
		src = strings.Replace(src, "@group(1) @binding(13) var point_shadow_atlas_sampler: sampler_comparison;\n", "", 1)
		src = replaceWGSLFuncBody(src, "point_shadow_atlas_tile_tap", "\treturn 1.0;\n")
	case sceneDropCookieAtlas:
		src = strings.Replace(src, "@group(1) @binding(1) var spot_cookie_atlas: texture_2d<f32>;\n", "", 1)
		src = strings.Replace(src, "@group(1) @binding(2) var spot_cookie_sampler: sampler;\n", "", 1)
		src = replaceWGSLFuncBody(src, "sample_spot_cookie", "\treturn vec3<f32>(1.0, 1.0, 1.0);\n")
		src = replaceWGSLFuncBody(src, "sample_point_cookie", "\treturn vec3<f32>(1.0, 1.0, 1.0);\n")
		src = replaceWGSLFuncBody(src, "sample_area_cookie", "\treturn vec3<f32>(1.0, 1.0, 1.0);\n")
	}
	return src, nil
}

func replaceWGSLFuncBody(src, name, body string) string {
	head := "\nfn " + name + "("
	idx := strings.Index(src, head)
	if idx < 0 {
		return src
	}
	openBrace := strings.Index(src[idx:], "{\n")
	if openBrace < 0 {
		return src
	}
	bodyStart := idx + openBrace + 2
	closeRel := strings.Index(src[bodyStart:], "\n}\n")
	if closeRel < 0 {
		return src
	}
	bodyEnd := bodyStart + closeRel + 1
	return src[:bodyStart] + body + src[bodyEnd:]
}

// recordVSMShadows records opaque mesh, terrain, and fur casters into r.vsmShadow and runs its separable Gaussian blur passes (GPU-skinned, cutout, and foliage VSM moment casters are not yet wired).
func (r *Renderer) recordVSMShadows(target render3d.ShadowPassTarget, passTarget render3d.ShadowPassTarget, fc *render3d.FrameCapture, caster func(int) (*render3d.GPUMesh, *render3d.GPUColoredMesh, render3d.ShadowCutoutMesh, render3d.ShadowCutout)) {
	if !r.dirShadowActive || r.vsmShadow == nil {
		return
	}
	pushDebugGroup(target, "render3d.shadow.vsm")
	if pass := r.vsmShadow.BeginShadowPass(r.dev, passTarget); pass != nil {
		if fc != nil {
			fc.BeginPass("shadows.vsm", "shadow", render3d.CapturedTarget{
				Label:       "shadows.vsm",
				Width:       int(r.vsmShadow.Resolution()),
				Height:      int(r.vsmShadow.Resolution()),
				ColorFormat: gpu.FormatRGBA16Float.String(),
				DepthFormat: gpu.FormatDepth32Float.String(),
				SampleCount: 1,
				LoadColor:   "clear",
				LoadDepth:   "clear",
			}, r.vsmShadow.DepthTexture(), true)
		}
		for i := range r.items {
			if r.isItemColoredShadowCaster(i) {
				continue
			}
			gm, gcm, _, _ := caster(i)
			if (gm == nil && gcm == nil) || !render3d.ShouldCastShadow(r.items[i], r.dirShadowMask) {
				continue
			}
			if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(r.items[i], "shadow.vsm", false)) {
				continue
			}
			it := &r.items[i]
			mirrored := it.PipelineID&mirroredPipeline != 0
			if gm != nil {
				if cc, ok := r.shadowCustomCaster(pass, it, gm); ok {
					r.vsmShadow.DrawCustomCaster(pass, cc, it.Shadow, mirrored)
					continue
				}
			}
			if gcm != nil {
				r.vsmShadow.DrawColoredCasterWithWinding(pass, gcm, it.Transform, it.Shadow, mirrored)
				continue
			}
			r.vsmShadow.DrawCasterWithWinding(pass, gm, it.Transform, it.Shadow, mirrored)
		}
		for ti := range r.terrains {
			gt := &r.terrains[ti]
			for _, chMesh := range gt.visibleChunks {
				r.vsmShadow.DrawCaster(pass, chMesh, gt.worldMat)
			}
		}
		r.recordFurShadows(pass, r.dirShadowMask, r.vsmShadow.DrawCasterWithMode)
		pass.End()
		if fc != nil {
			fc.EndPass()
		}
	}
	r.vsmShadow.RecordBlur(r.dev, passTarget)
	popDebugGroup(target)
}

// recordTransmissiveShadows records transmissive and colored transparent casters into r.transShadow.
func (r *Renderer) recordTransmissiveShadows(target render3d.ShadowPassTarget, passTarget render3d.ShadowPassTarget, fc *render3d.FrameCapture) {
	if !r.dirShadowActive || r.transShadow == nil {
		return
	}
	var opaqueDepth *gpu.Texture
	if r.dirShadow != nil {
		opaqueDepth = r.dirShadow.DepthTexture()
	} else if r.vsmShadow != nil {
		opaqueDepth = r.vsmShadow.DepthTexture()
	}
	pushDebugGroup(target, "render3d.shadow.transmissive")
	if pass := r.transShadow.BeginPass(r.dev, passTarget, opaqueDepth); pass != nil {
		if fc != nil {
			fc.BeginPass("shadows.transmissive", "shadow", render3d.CapturedTarget{
				Label:       "shadows.transmissive",
				Width:       int(r.transShadow.Resolution()),
				Height:      int(r.transShadow.Resolution()),
				ColorFormat: gpu.FormatRGBA16Float.String(),
				SampleCount: 1,
				LoadColor:   "clear",
			}, r.transShadow.Texture(), false)
		}
		for i := range r.items {
			if !r.isItemColoredShadowCaster(i) || !render3d.ShouldCastShadow(r.items[i], r.dirShadowMask) {
				continue
			}
			pr := r.itemPartRecord(i)
			it := &r.items[i]
			if pr == nil || pr.part == nil || int(it.MeshID) >= len(r.meshes) {
				continue
			}
			sm := r.meshes[it.MeshID]
			if sm == nil || (sm.gpu == nil && sm.colored == nil) {
				continue
			}
			if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(r.items[i], "shadow.transmissive", false)) {
				continue
			}
			if sm.gpu != nil {
				r.transShadow.DrawCaster(pass, sm.gpu, it.Transform, transmissiveCasterFromMaterial(&pr.part.Material), it.Shadow)
			} else {
				r.transShadow.DrawColoredCaster(pass, sm.colored, it.Transform, transmissiveCasterFromMaterial(&pr.part.Material), it.Shadow)
			}
		}
		pass.End()
		if fc != nil {
			fc.EndPass()
		}
	}
	popDebugGroup(target)
}
