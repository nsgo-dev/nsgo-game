package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidPBRHook is wrapped by every validation, shader compilation, or runtime parameter error returned by [PBRShaderHooks], [CompileHookedPBRShaders], [CompileCheckPBRHooks], and [HookedPBRMaterial]. Those errors also match [ErrInvalidMaterial].
var ErrInvalidPBRHook = errors.New("render3d: invalid PBR shader hook")

// PBRHookError reports a validation, WGSL compilation, or parameter update error for a hooked built-in PBR material. It matches both [ErrInvalidPBRHook] and [ErrInvalidMaterial] via errors.Is and unwraps to Err when present.
type PBRHookError struct {
	Label   string
	Stage   string // "prelude", "vertex", "surface", "shadow", or ""
	Param   string
	Line    int
	Column  int
	Message string
	Err     error
}

// Error formats the diagnostic with optional label, hook stage, parameter name, and 1-based line/column within the hook snippet.
func (e *PBRHookError) Error() string {
	var b strings.Builder
	b.WriteString("render3d: pbr hook")
	if e.Label != "" {
		fmt.Fprintf(&b, " %q", e.Label)
	}
	if e.Stage != "" {
		fmt.Fprintf(&b, " [%s]", e.Stage)
	}
	if e.Param != "" {
		fmt.Fprintf(&b, " param %q", e.Param)
	}
	if e.Line > 0 {
		if e.Column > 0 {
			fmt.Fprintf(&b, " (%d:%d)", e.Line, e.Column)
		} else {
			fmt.Fprintf(&b, " (%d)", e.Line)
		}
	}
	b.WriteString(": ")
	if e.Message != "" {
		b.WriteString(e.Message)
	} else if e.Err != nil {
		b.WriteString(e.Err.Error())
	} else {
		b.WriteString("invalid PBR shader hook")
	}
	return b.String()
}

// Unwrap returns the underlying error, if any.
func (e *PBRHookError) Unwrap() error { return e.Err }

// Is reports that every PBRHookError matches [ErrInvalidPBRHook] and [ErrInvalidMaterial].
func (e *PBRHookError) Is(target error) bool {
	return target == ErrInvalidPBRHook || target == ErrInvalidMaterial
}

const (
	hookedPBRFixedHeaderSize    = 256 // 8*vec4 (128) + model (64) + normal_matrix (64)
	hookedPBRShadowCasterSize   = 208 // light_view_proj (64) + model (64) + normal_matrix (64) + params (16)
	hookedPBRInitialRingSlots   = 8
	hookedPBRUnframedMaxSlots   = 64
	hookedPBRBindGroupCacheSize = 8
	hookedPBRUnframedRetiredCap = 32
	hookedPBRResourceOwner      = "pbr_hooks"
)

// PBRShaderHooks defines structured WGSL extension hooks injected into the built-in glTF 2.0 metallic-roughness PBR shader and its matching shadow caster pass.
//
// VertexHook runs in both the forward vertex stage and the hooked shadow caster vertex stage before projection, so deformed geometry automatically casts matching directional, CSM, spot, and point shadows. Pre-populated mutable variables:
//   - pos: vec3<f32> (local-space position)
//   - normal: vec3<f32> (local-space normal)
//   - tangent: vec4<f32> (local-space tangent + handedness)
//   - uv: vec2<f32> (texture coordinates)
//   - world_pos: vec3<f32> (world-space position)
//   - world_normal: vec3<f32> (world-space normal)
//
// Read-only vertex inputs: time (f32), model (mat4x4<f32>), normal_matrix (mat4x4<f32>), vertex_index (u32), plus any declared Params (params.<name>, <tex>, <tex>_sampler, <buf>). Modifying pos or normal without modifying world_pos or world_normal automatically re-transforms them into world space; modifying world_pos or world_normal directly preserves the world-space override.
//
// SurfaceHook runs in the forward fragment stage after built-in glTF 2.0 texture sampling and normal mapping, and before alpha-mask discard, direct/clustered lighting, CSM/spot/point shadows, IBL, clearcoat/sheen, fog, and tone mapping. Pre-populated mutable variables:
//   - base_color: vec3<f32> (linear RGB albedo)
//   - alpha: f32 (opacity in [0, 1])
//   - metallic: f32 (in [0, 1])
//   - roughness: f32 (in [0.045, 1])
//   - normal: vec3<f32> (world-space shading normal)
//   - emissive: vec3<f32> (linear RGB self-emission)
//   - ao: f32 (ambient occlusion in [0, 1], pre-multiplied by occlusion map and SSAO when enabled)
//   - clearcoat: f32 (in [0, 1])
//   - clearcoat_roughness: f32 (in [0.045, 1])
//   - sheen_color: vec3<f32> (linear RGB sheen color)
//   - sheen_roughness: f32 (in [0.07, 1])
//
// Read-only fragment inputs: world_pos (vec3<f32>), geom_normal (vec3<f32>), tangent (vec4<f32>), uv (vec2<f32>), view_dir (vec3<f32>), front_facing (bool), frag_coord (vec4<f32>), vertex_color (vec4<f32>), time (f32), ssao (f32), plus declared Params. SurfaceHook may execute discard for dissolve or cutout effects; set ShadowAlphaTest to true to also evaluate SurfaceHook in the hooked shadow caster pass so dissolved/cutout regions cast matching shadows.
type PBRShaderHooks struct {
	// Prelude holds optional WGSL helper functions or constants visible to both VertexHook and SurfaceHook (and to the shadow caster shader).
	Prelude string
	// VertexHook is an optional WGSL statement block modifying vertex position, normal, tangent, and UV before projection.
	VertexHook string
	// SurfaceHook is an optional WGSL statement block modifying PBR surface inputs (and optionally executing discard) before built-in lighting, shadows, IBL, fog, and tone mapping.
	SurfaceHook string
	// Params declares strongly-typed custom parameters (floats, vectors, colors, ints, bools, Mat3, Mat4, textures, and read-only storage buffers) bound alongside the built-in PBR material in @group(1).
	Params []ShaderParamDesc
	// ShadowAlphaTest enables a fragment stage in the hooked shadow caster pipeline that runs SurfaceHook and applies AlphaMask discard so dissolved or cutout hooked surfaces cast accurate shadows.
	ShadowAlphaTest bool
}

// Empty reports whether h declares no prelude, vertex hook, surface hook, or custom parameters.
func (h PBRShaderHooks) Empty() bool {
	return strings.TrimSpace(h.Prelude) == "" &&
		strings.TrimSpace(h.VertexHook) == "" &&
		strings.TrimSpace(h.SurfaceHook) == "" &&
		len(h.Params) == 0 &&
		!h.ShadowAlphaTest
}

// Clone returns a deep copy of h with cloned Params.
func (h PBRShaderHooks) Clone() PBRShaderHooks {
	out := h
	if len(h.Params) > 0 {
		out.Params = make([]ShaderParamDesc, len(h.Params))
		for i, p := range h.Params {
			out.Params[i] = p.Clone()
		}
	}
	return out
}

// Validate checks h's custom parameter declarations, layout alignment rules, storage-buffer limit, and defaults without compiling a GPU pipeline.
func (h PBRShaderHooks) Validate() error {
	return validatePBRShaderHooks("", h, 11)
}

func validatePBRHookParamNames(label string, params []ShaderParamDesc) error {
	for _, p := range params {
		if p.Name == "params" || p.Name == "HookParams" {
			return &PBRHookError{
				Label:   label,
				Param:   p.Name,
				Message: fmt.Sprintf("parameter name %q is reserved by PBRShaderHooks", p.Name),
			}
		}
	}
	return nil
}

func validatePBRShaderHooks(label string, h PBRShaderHooks, baseBinding uint32) error {
	if err := validatePBRHookParamNames(label, h.Params); err != nil {
		return err
	}
	for _, p := range h.Params {
		if p.Kind == ParamTexture3D || p.Kind == ParamTexture2DArray || p.Kind == ParamTextureCube || p.Kind == ParamDepthTexture {
			return &PBRHookError{
				Label:   label,
				Param:   p.Name,
				Message: fmt.Sprintf("PBRShaderHooks does not support %s (use CustomMaterial for non-2D or depth texture parameters)", p.Kind),
			}
		}
	}
	if _, err := computeCustomLayoutAt(label, h.Params, baseBinding); err != nil {
		return wrapHookParamErr(label, err)
	}
	if err := validateParamDefaults(label, h.Params); err != nil {
		return wrapHookParamErr(label, err)
	}
	return nil
}

func wrapHookParamErr(label string, err error) error {
	if err == nil {
		return nil
	}
	var ce *CustomMaterialError
	if errors.As(err, &ce) {
		return &PBRHookError{
			Label:   label,
			Param:   ce.Param,
			Message: ce.Message,
			Err:     ce.Err,
		}
	}
	return &PBRHookError{Label: label, Message: err.Error(), Err: err}
}

// HookedPBRCompileOptions configures scene integrations and pipeline flags when generating or compile-checking hooked PBR shaders via [CompileHookedPBRShaders] and [CompileCheckPBRHooks].
type HookedPBRCompileOptions struct {
	Label string

	// Lighting options (at most one lighting system; occupies 1 external bind group when enabled).
	UseLightRig       bool
	ClusteredLights   bool
	ClusteredFallback bool

	// Shadow receiver options (at most one shadow receiver; occupies 1 external bind group when enabled).
	UseShadowMap       bool
	UseCSM             bool
	UseSpotShadow      bool
	UseSpotShadowAtlas bool
	UsePointShadow     bool

	// Environment IBL options (external IBLLayout/ProbeIBLLayout takes 1 external bind group; InlineIBL embeds IBL in @group(1) using zero external bind groups).
	UseIBL      bool
	UseProbeIBL bool
	InlineIBL   bool

	// Fog options (UseFogBuffer takes 1 external bind group; InlineFog embeds Fog in @group(1) using zero external bind groups).
	UseFogBuffer bool
	InlineFog    bool

	// EnableSSAO adds a screen-space ambient occlusion texture/sampler binding inside @group(1) using zero external bind groups.
	EnableSSAO bool

	// UseDrawBuffer reads per-draw model/normal matrices from an external [PBRDrawBuffer] (1 external bind group) instead of the inline model/normal matrices in @group(1).
	UseDrawBuffer bool

	// VertexColors selects [ColoredVertexLayout] (@location(3) linear RGBA vertex color).
	VertexColors bool
	// AlphaMode selects blending/depth-write behavior for pipeline validation.
	AlphaMode AlphaMode
	// DoubleSided disables back-face culling for pipeline validation.
	DoubleSided bool
	// ToneMap selects the built-in tone mapping operator when LinearOutput is false (ToneMapNone, ToneMapReinhard, or ToneMapACES).
	ToneMap ToneMapOperator
	// LinearOutput skips tone mapping and sRGB encoding to emit linear HDR radiance for [HDRTarget] + [ToneMapPass].
	LinearOutput bool
	// SkipSRGBEncode skips the final linear-to-sRGB transfer curve when LinearOutput is false (set automatically when rendering to an sRGB ColorFormat so hardware sRGB encoding is not applied twice).
	SkipSRGBEncode bool
}

// HookedPBRCompiledShaders holds the deterministic forward PBR WGSL shader, hooked shadow caster WGSL shader, and computed bind-group layout metadata produced by [CompileHookedPBRShaders].
type HookedPBRCompiledShaders struct {
	WGSL       string
	ShadowWGSL string

	ParamsLayout   CustomUniformLayout
	PBRUniformSize int
	InlineFogOff   int // byte offset of inline_fog in _r3d_pbr, or -1
	InlineIBLOff   int // byte offset of inline_ibl in _r3d_pbr, or -1

	SSAOTexBinding  uint32 // valid when EnableSSAO
	SSAOSampBinding uint32 // valid when EnableSSAO
	IBLCubeBinding  uint32 // valid when InlineIBL
	IBLSampBinding  uint32 // valid when InlineIBL

	// Assigned external @group indices (2 or 3), or -1 when unused.
	LightGroup           int
	ShadowGroup          int
	CSMGroup             int
	SpotShadowGroup      int
	SpotShadowAtlasGroup int
	PointShadowGroup     int
	IBLGroup             int
	ProbeIBLGroup        int
	FogGroup             int
	DrawGroup            int

	// 1-based line ranges in WGSL and ShadowWGSL for error attribution.
	fwdRanges    hookLineRanges
	shadowRanges hookLineRanges
}

type hookLineRanges struct {
	preludeStart, preludeEnd int
	vertexStart, vertexEnd   int
	surfaceStart, surfaceEnd int
}

func (r hookLineRanges) attribute(line int) (stage string, relLine int) {
	if line <= 0 {
		return "", 0
	}
	if r.vertexStart > 0 && line >= r.vertexStart && line <= r.vertexEnd {
		return "vertex", line - r.vertexStart + 1
	}
	if r.surfaceStart > 0 && line >= r.surfaceStart && line <= r.surfaceEnd {
		return "surface", line - r.surfaceStart + 1
	}
	if r.preludeStart > 0 && line >= r.preludeStart && line <= r.preludeEnd {
		return "prelude", line - r.preludeStart + 1
	}
	return "", line
}

// CompileHookedPBRShaders validates hooks and opts and generates deterministic, portable WGSL for both the forward hooked PBR pass and the matching hooked shadow caster pass.
func CompileHookedPBRShaders(hooks PBRShaderHooks, opts HookedPBRCompileOptions) (HookedPBRCompiledShaders, error) {
	if opts.ClusteredLights && opts.ClusteredFallback {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: "cannot enable both ClusteredLights and ClusteredFallback"}
	}
	if opts.ClusteredLights || opts.ClusteredFallback {
		opts.UseLightRig = true
	}
	shadowCount := 0
	for _, on := range []bool{opts.UseShadowMap, opts.UseCSM, opts.UseSpotShadow, opts.UseSpotShadowAtlas, opts.UsePointShadow} {
		if on {
			shadowCount++
		}
	}
	if shadowCount > 1 {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: "enable at most one shadow receiver (UseShadowMap, UseCSM, UseSpotShadow, UseSpotShadowAtlas, or UsePointShadow)"}
	}
	iblCount := 0
	for _, on := range []bool{opts.UseIBL, opts.UseProbeIBL, opts.InlineIBL} {
		if on {
			iblCount++
		}
	}
	if iblCount > 1 {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: "enable at most one IBL mode (UseIBL, UseProbeIBL, or InlineIBL)"}
	}
	if opts.UseFogBuffer && opts.InlineFog {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: "cannot enable both UseFogBuffer and InlineFog"}
	}
	if !validAlphaMode(opts.AlphaMode) {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: fmt.Sprintf("invalid AlphaMode %d", opts.AlphaMode)}
	}
	if opts.ToneMap != ToneMapNone && opts.ToneMap != ToneMapReinhard && opts.ToneMap != ToneMapACES {
		return HookedPBRCompiledShaders{}, &PBRHookError{Label: opts.Label, Message: fmt.Sprintf("unsupported ToneMap operator %s (expected ToneMapNone, ToneMapReinhard, or ToneMapACES)", opts.ToneMap)}
	}

	out := HookedPBRCompiledShaders{
		InlineFogOff:         -1,
		InlineIBLOff:         -1,
		LightGroup:           -1,
		ShadowGroup:          -1,
		CSMGroup:             -1,
		SpotShadowGroup:      -1,
		SpotShadowAtlasGroup: -1,
		PointShadowGroup:     -1,
		IBLGroup:             -1,
		ProbeIBLGroup:        -1,
		FogGroup:             -1,
		DrawGroup:            -1,
	}

	// Assign external bind groups (@group(2) and @group(3)).
	nextGroup := 2
	assignGroup := func(name string, dst *int) error {
		if nextGroup > 3 {
			return &PBRHookError{
				Label:   opts.Label,
				Message: fmt.Sprintf("cannot bind %s: NSGo guarantees 4 bind groups (0=camera, 1=material+hooks, 2..3=up to 2 external scene/draw layouts); use InlineFog, EnableSSAO, InlineIBL, or built-in SetModelMatrix to save bind group slots", name),
			}
		}
		*dst = nextGroup
		nextGroup++
		return nil
	}
	if opts.UseLightRig {
		if err := assignGroup("LightLayout", &out.LightGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseShadowMap {
		if err := assignGroup("ShadowLayout", &out.ShadowGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseCSM {
		if err := assignGroup("CSMLayout", &out.CSMGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseSpotShadow {
		if err := assignGroup("SpotShadowLayout", &out.SpotShadowGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseSpotShadowAtlas {
		if err := assignGroup("SpotShadowAtlasLayout", &out.SpotShadowAtlasGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UsePointShadow {
		if err := assignGroup("PointShadowLayout", &out.PointShadowGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseIBL {
		if err := assignGroup("IBLLayout", &out.IBLGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseProbeIBL {
		if err := assignGroup("ProbeIBLLayout", &out.ProbeIBLGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseFogBuffer {
		if err := assignGroup("FogLayout", &out.FogGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}
	if opts.UseDrawBuffer {
		if err := assignGroup("DrawLayout", &out.DrawGroup); err != nil {
			return HookedPBRCompiledShaders{}, err
		}
	}

	// Compute @group(1) uniform size and binding indices.
	off := hookedPBRFixedHeaderSize
	if opts.InlineFog {
		out.InlineFogOff = off
		off += FogUniformSize
	}
	if opts.InlineIBL {
		out.InlineIBLOff = off
		off += IBLUniformSize
	}
	out.PBRUniformSize = alignUp(off, 16)

	nextBinding := uint32(11) // 0=_r3d_pbr, 1..10=glTF PBR texture/sampler pairs
	if opts.EnableSSAO {
		out.SSAOTexBinding = nextBinding
		out.SSAOSampBinding = nextBinding + 1
		nextBinding += 2
	}
	if opts.InlineIBL {
		out.IBLCubeBinding = nextBinding
		out.IBLSampBinding = nextBinding + 1
		nextBinding += 2
	}

	if err := validatePBRHookParamNames(opts.Label, hooks.Params); err != nil {
		return HookedPBRCompiledShaders{}, err
	}
	paramsLayout, err := computeCustomLayoutAt(opts.Label, hooks.Params, nextBinding)
	if err != nil {
		return HookedPBRCompiledShaders{}, wrapHookParamErr(opts.Label, err)
	}
	if err := validateParamDefaults(opts.Label, hooks.Params); err != nil {
		return HookedPBRCompiledShaders{}, wrapHookParamErr(opts.Label, err)
	}
	// Check portable per-stage storage buffer limit when combined with ClusteredLights (3 storage buffers).
	stageStorage := paramsLayout.StorageBufferNum
	if opts.ClusteredLights {
		stageStorage += 3
	}
	if stageStorage > MaxCustomStorageBuffers {
		return HookedPBRCompiledShaders{}, &PBRHookError{
			Label:   opts.Label,
			Message: fmt.Sprintf("total fragment storage buffers (%d = %d hook + %d clustered) exceed portable per-stage limit %d", stageStorage, paramsLayout.StorageBufferNum, stageStorage-paramsLayout.StorageBufferNum, MaxCustomStorageBuffers),
		}
	}
	out.ParamsLayout = paramsLayout

	out.WGSL, out.fwdRanges = emitHookedPBRForwardWGSL(hooks, opts, out)
	out.ShadowWGSL, out.shadowRanges = emitHookedPBRShadowWGSL(hooks, opts, out)
	return out, nil
}

// CompileCheckPBRHooks validates hooks and opts, compiles both the forward PBR WGSL shader and the hooked shadow caster WGSL shader via [gpu.CompileShader], and verifies full cross-backend pipeline lowering (MSL, HLSL, GLSL 3.30, GLSL ES 3.00 / WebGL 2, and WGSL) on a headless software GPU device.
func CompileCheckPBRHooks(hooks PBRShaderHooks, opts HookedPBRCompileOptions) error {
	compiled, err := CompileHookedPBRShaders(hooks, opts)
	if err != nil {
		return err
	}
	fwdMod, err := compileHookedWGSL(opts.Label, "", compiled.WGSL, compiled.fwdRanges)
	if err != nil {
		return err
	}
	shadowMod, err := compileHookedWGSL(opts.Label, "shadow", compiled.ShadowWGSL, compiled.shadowRanges)
	if err != nil {
		return err
	}

	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	dev.SetPipelineCache(gpu.NewMemoryPipelineCache())

	camLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "render3d.hook.check.camera",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		return &PBRHookError{Label: opts.Label, Message: "create check camera layout failed", Err: err}
	}
	matLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   "render3d.hook.check.material",
		Entries: hookedPBRGroup1LayoutEntries(compiled, opts),
	})
	if err != nil {
		return &PBRHookError{Label: opts.Label, Message: "create check material layout failed", Err: err}
	}

	layouts, err := buildHookedCheckExternalLayouts(dev, camLayout, matLayout, compiled, opts)
	if err != nil {
		return &PBRHookError{Label: opts.Label, Message: "create check external layouts failed", Err: err}
	}

	vLayout := MeshVertexLayout()
	if opts.VertexColors {
		vLayout = ColoredVertexLayout()
	}
	target := gpu.ColorTargetState{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}
	if opts.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	fwdDesc := gpu.PipelineDesc{
		Label:         hookedPBRLabel(opts.Label, "check.forward"),
		Vertex:        gpu.ShaderStage{Module: fwdMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: fwdMod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		DepthStencil:  DepthStencilState(gpu.FormatDepth32Float, opts.AlphaMode != AlphaBlend, false),
		SampleCount:   1,
	}
	if _, err := dev.CreatePipeline(nil, fwdDesc); err != nil {
		return &PBRHookError{Label: opts.Label, Message: "forward pipeline validation failed", Err: err}
	}

	shadowCasterLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "render3d.hook.check.shadow_caster",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		return &PBRHookError{Label: opts.Label, Stage: "shadow", Message: "create check shadow caster layout failed", Err: err}
	}
	shadowDesc := gpu.PipelineDesc{
		Label:         hookedPBRLabel(opts.Label, "check.shadow"),
		Vertex:        gpu.ShaderStage{Module: shadowMod, EntryPoint: "vs_shadow"},
		Layouts:       []*gpu.BindGroupLayout{shadowCasterLayout, matLayout},
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		DepthStencil: &gpu.DepthStencilState{
			Format:              gpu.FormatDepth32Float,
			DepthWrite:          true,
			DepthCompare:        gpu.CompareLess,
			DepthBias:           2,
			DepthBiasSlopeScale: 2.0,
		},
		SampleCount: 1,
	}
	if hooks.ShadowAlphaTest {
		shadowDesc.Fragment = gpu.ShaderStage{Module: shadowMod, EntryPoint: "fs_shadow"}
	}
	if _, err := dev.CreatePipeline(nil, shadowDesc); err != nil {
		return &PBRHookError{Label: opts.Label, Stage: "shadow", Message: "shadow caster pipeline validation failed", Err: err}
	}
	return nil
}

// CompileCheckHookedPBRMaterial derives [HookedPBRCompileOptions] from opts and runs [CompileCheckPBRHooks] without requiring an active GPU view.
func CompileCheckHookedPBRMaterial(opts HookedPBRMaterialOptions) error {
	if err := opts.Material.Validate(); err != nil {
		return err
	}
	return CompileCheckPBRHooks(opts.Hooks, opts.compileOptions())
}

func compileHookedWGSL(label, defaultStage, src string, ranges hookLineRanges) (*gpu.ShaderModule, error) {
	mod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label:  hookedPBRLabel(label, "shader"),
		Source: src,
	})
	if err != nil {
		line, col, msg := parseWGSLDiag(err)
		stage, relLine := ranges.attribute(line)
		if stage == "" {
			stage = defaultStage
		}
		return nil, &PBRHookError{
			Label:   label,
			Stage:   stage,
			Line:    relLine,
			Column:  col,
			Message: msg,
			Err:     err,
		}
	}
	return mod, nil
}

func buildHookedCheckExternalLayouts(dev *gpu.Device, camLayout, matLayout *gpu.BindGroupLayout, c HookedPBRCompiledShaders, opts HookedPBRCompileOptions) ([]*gpu.BindGroupLayout, error) {
	layouts := []*gpu.BindGroupLayout{camLayout, matLayout}
	maxGroup := 1
	for _, g := range []int{c.LightGroup, c.ShadowGroup, c.CSMGroup, c.SpotShadowGroup, c.SpotShadowAtlasGroup, c.PointShadowGroup, c.IBLGroup, c.ProbeIBLGroup, c.FogGroup, c.DrawGroup} {
		if g > maxGroup {
			maxGroup = g
		}
	}
	for slot := 2; slot <= maxGroup; slot++ {
		var (
			l   *gpu.BindGroupLayout
			err error
		)
		switch slot {
		case c.LightGroup:
			entries := []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			}
			if opts.ClusteredLights {
				entries = append(entries,
					gpu.BindGroupLayoutEntry{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					gpu.BindGroupLayoutEntry{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
					gpu.BindGroupLayoutEntry{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
					gpu.BindGroupLayoutEntry{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
				)
			} else if opts.ClusteredFallback {
				entries = append(entries,
					gpu.BindGroupLayoutEntry{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				)
			}
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{Label: "render3d.hook.check.light", Entries: entries})
		case c.ShadowGroup, c.CSMGroup, c.SpotShadowGroup, c.SpotShadowAtlasGroup, c.PointShadowGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.hook.check.shadow",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				},
			})
		case c.IBLGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.hook.check.ibl",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				},
			})
		case c.ProbeIBLGroup:
			l, err = ProbeIBLBindGroupLayout(nil, dev)
		case c.FogGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.hook.check.fog",
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:    0,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingUniform,
				}},
			})
		case c.DrawGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.hook.check.draw",
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:    0,
					Visibility: gpu.StageVertex | gpu.StageFragment,
					Type:       gpu.BindingUniform,
				}},
			})
		}
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, l)
	}
	return layouts, nil
}

func hookedPBRGroup1LayoutEntries(c HookedPBRCompiledShaders, opts HookedPBRCompileOptions) []gpu.BindGroupLayoutEntry {
	entries := []gpu.BindGroupLayoutEntry{
		{Binding: MaterialUniformBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
		{Binding: MaterialBaseColorTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: MaterialBaseColorSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: MaterialMetallicRoughnessTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: MaterialMetallicRoughnessSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: MaterialNormalTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: MaterialNormalSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: MaterialOcclusionTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: MaterialOcclusionSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: MaterialEmissiveTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: MaterialEmissiveSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	}
	if opts.EnableSSAO {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: c.SSAOTexBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: c.SSAOSampBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		)
	}
	if opts.InlineIBL {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: c.IBLCubeBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: c.IBLSampBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		)
	}
	entries = append(entries, paramLayoutEntriesAt(c.ParamsLayout, true, gpu.StageVertex|gpu.StageFragment)...)
	return entries
}

// --- WGSL code generation ---

func writeHookedGroup1WGSL(b *strings.Builder, opts HookedPBRCompileOptions, c HookedPBRCompiledShaders) {
	b.WriteString("struct _R3DPBRUniform {\n")
	b.WriteString("\tbase_color_factor: vec4<f32>,\n")
	b.WriteString("\temissive_factor: vec4<f32>,\n")
	b.WriteString("\tpbr_params: vec4<f32>,\n")
	b.WriteString("\tflags: vec4<f32>,\n")
	b.WriteString("\tvisibility: vec4<u32>,\n")
	b.WriteString("\text_params: vec4<f32>,\n")
	b.WriteString("\tsheen_params: vec4<f32>,\n")
	b.WriteString("\thook_builtin: vec4<f32>,\n")
	b.WriteString("\tmodel: mat4x4<f32>,\n")
	b.WriteString("\tnormal_matrix: mat4x4<f32>,\n")
	if opts.InlineFog {
		b.WriteString("\tinline_fog: Fog,\n")
	}
	if opts.InlineIBL {
		b.WriteString("\tinline_ibl: IBLUniform,\n")
	}
	b.WriteString("}\n\n")

	b.WriteString("@group(1) @binding(0) var<uniform> _r3d_pbr: _R3DPBRUniform;\n")
	b.WriteString("@group(1) @binding(1) var _r3d_base_color_tex: texture_2d<f32>;\n")
	b.WriteString("@group(1) @binding(2) var _r3d_base_color_samp: sampler;\n")
	b.WriteString("@group(1) @binding(3) var _r3d_mr_tex: texture_2d<f32>;\n")
	b.WriteString("@group(1) @binding(4) var _r3d_mr_samp: sampler;\n")
	b.WriteString("@group(1) @binding(5) var _r3d_normal_tex: texture_2d<f32>;\n")
	b.WriteString("@group(1) @binding(6) var _r3d_normal_samp: sampler;\n")
	b.WriteString("@group(1) @binding(7) var _r3d_occlusion_tex: texture_2d<f32>;\n")
	b.WriteString("@group(1) @binding(8) var _r3d_occlusion_samp: sampler;\n")
	b.WriteString("@group(1) @binding(9) var _r3d_emissive_tex: texture_2d<f32>;\n")
	b.WriteString("@group(1) @binding(10) var _r3d_emissive_samp: sampler;\n")
	if opts.EnableSSAO {
		fmt.Fprintf(b, "@group(1) @binding(%d) var _r3d_ssao_tex: texture_2d<f32>;\n", c.SSAOTexBinding)
		fmt.Fprintf(b, "@group(1) @binding(%d) var _r3d_ssao_samp: sampler;\n", c.SSAOSampBinding)
	}
	if opts.InlineIBL {
		fmt.Fprintf(b, "@group(1) @binding(%d) var _r3d_ibl_prefilter: texture_cube<f32>;\n", c.IBLCubeBinding)
		fmt.Fprintf(b, "@group(1) @binding(%d) var _r3d_ibl_sampler: sampler;\n", c.IBLSampBinding)
	}
	b.WriteByte('\n')
	writeParamWGSLBindingsAt(b, MaterialGroup, "HookParams", "params", c.ParamsLayout)
}

const hookedPBRCommonHelpersWGSL = `
fn _r3d_hook_safe_norm3(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 <= 1e-12) {
		return vec3<f32>(0.0, 1.0, 0.0);
	}
	return v / sqrt(l2);
}

fn _r3d_hook_fallback_tangent(n: vec3<f32>) -> vec3<f32> {
	var ref_axis = vec3<f32>(1.0, 0.0, 0.0);
	if (abs(n.x) > 0.99) {
		ref_axis = vec3<f32>(0.0, 0.0, 1.0);
	}
	return _r3d_hook_safe_norm3(ref_axis - n * dot(n, ref_axis));
}

fn _r3d_hook_apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32> {
	if (layer == 0.0 || clip.w <= 0.0 || clip.z < 0.0 || clip.z > clip.w) {
		return clip;
	}
	let clamped = clamp(layer, -16.0, 16.0);
	var dir = -1.0;
	var dz_dd = abs(proj[2][2]);
	if (abs(proj[2][3]) > 0.5) {
		dz_dd = abs(proj[3][2]) / max(clip.w * clip.w, 1e-6);
		if (proj[3][2] > 0.0) {
			dir = 1.0;
		}
	} else if (proj[2][2] > 0.0) {
		dir = 1.0;
	}
	let min_step = select(5.0e-7, max(2.0e-6 * (clip.z / clip.w), 1.0e-9), dir > 0.0);
	let step = min(4.0e-6, max(0.01 * dz_dd, min_step));
	var out = clip;
	out.z = clamp(clip.z + dir * clamped * step * clip.w, 0.0, clip.w);
	return out;
}

fn _r3d_hook_perturb_normal(
	geom_n: vec3<f32>,
	dp1: vec3<f32>,
	dp2: vec3<f32>,
	duv1: vec2<f32>,
	duv2: vec2<f32>,
	normal_sample: vec3<f32>,
	normal_scale: f32,
) -> vec3<f32> {
	var up_ref = vec3<f32>(0.0, 1.0, 0.0);
	if (geom_n.y > 0.99) {
		up_ref = vec3<f32>(0.0, 0.0, -1.0);
	} else if (geom_n.y < -0.99) {
		up_ref = vec3<f32>(0.0, 0.0, 1.0);
	}
	var t_vec = _r3d_hook_safe_norm3(cross(up_ref, geom_n));
	var b_vec = cross(geom_n, t_vec);

	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let inv_det = 1.0 / det;
		let t_raw = (dp1 * duv2.y - dp2 * duv1.y) * inv_det;
		let b_dv = (dp2 * duv1.x - dp1 * duv2.x) * inv_det;
		let t_ortho = t_raw - geom_n * dot(geom_n, t_raw);
		let b_raw = -b_dv;
		let b_ortho = b_raw - geom_n * dot(geom_n, b_raw);
		if (dot(t_ortho, t_ortho) > 1e-10 && dot(b_ortho, b_ortho) > 1e-10) {
			t_vec = normalize(t_ortho);
			b_vec = normalize(b_ortho);
		}
	}

	let n_unpacked = normal_sample * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
	let n_ts = _r3d_hook_safe_norm3(vec3<f32>(n_unpacked.x * normal_scale, n_unpacked.y * normal_scale, n_unpacked.z));
	return _r3d_hook_safe_norm3(t_vec * n_ts.x + b_vec * n_ts.y + geom_n * n_ts.z);
}

fn _r3d_hook_sheen_albedo(ndotv: f32, roughness: f32) -> f32 {
	let r = clamp(roughness, 0.07, 1.0);
	let nv = clamp(ndotv, 0.0, 1.0);
	let r2 = r * r;
	var a = -8.48 * r2 + 14.3 * r - 9.95;
	var b = 1.97 * r2 - 3.27 * r + 0.72;
	var c = 0.1 * (r - 0.25);
	if (r < 0.25) {
		a = -339.2 * r2 + 161.4 * r - 25.9;
		b = 44.0 * r2 - 23.7 * r + 3.26;
		c = 0.0;
	}
	return clamp((exp(clamp(a * nv + b, -80.0, 40.0)) + c) / 3.14159265, 0.0, 1.0);
}

fn _r3d_hook_sheen_charlie(ndoth: f32, ndotv: f32, ndotl: f32, roughness: f32) -> f32 {
	let r = clamp(roughness, 0.07, 1.0);
	let inv_a = 1.0 / (r * r);
	let sin2h = max(1.0 - ndoth * ndoth, 1e-5);
	let d = (2.0 + inv_a) * pow(sin2h, 0.5 * inv_a) / (2.0 * 3.14159265);
	let vis = 1.0 / max(4.0 * (ndotl + ndotv - ndotl * ndotv), 1e-4);
	return d * vis;
}
`

const hookedPBRVisibilityHelpersWGSL = `
fn _r3d_hook_visibility_dither(frag_xy: vec2<f32>) -> f32 {
	let p = vec2<u32>(u32(max(floor(frag_xy.x), 0.0)), u32(max(floor(frag_xy.y), 0.0)));
	let x = p.x & 3u;
	let y = p.y & 3u;
	var row = vec4<f32>(0.0, 8.0, 2.0, 10.0);
	if (y == 1u) {
		row = vec4<f32>(12.0, 4.0, 14.0, 6.0);
	} else if (y == 2u) {
		row = vec4<f32>(3.0, 11.0, 1.0, 9.0);
	} else if (y == 3u) {
		row = vec4<f32>(15.0, 7.0, 13.0, 5.0);
	}
	var b: f32 = row.x;
	if (x == 1u) {
		b = row.y;
	} else if (x == 2u) {
		b = row.z;
	} else if (x == 3u) {
		b = row.w;
	}
	return (b + 0.5) / 16.0;
}

fn _r3d_hook_visibility_dither_discard(vis_dissolve: u32, vis_y: u32, frag_xy: vec2<f32>) -> bool {
	if (vis_dissolve == 0u) {
		return false;
	}
	let threshold = _r3d_hook_visibility_dither(frag_xy);
	if ((vis_y & 0x80000000u) != 0u) {
		return threshold < 1.0 - f32(65535u - vis_dissolve) / 65535.0;
	}
	return 1.0 - f32(vis_dissolve) / 65535.0 <= threshold;
}

fn _r3d_hook_alpha_hash(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}
`

const hookedPBRToneMapReinhardWGSL = `
fn _r3d_hook_tonemap_reinhard(linear_rgb: vec3<f32>) -> vec3<f32> {
	let c = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));
	return clamp(c / (c + vec3<f32>(1.0, 1.0, 1.0)), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}
`

const hookedPBRToneMapACESWGSL = `
fn _r3d_hook_tonemap_aces(linear_rgb: vec3<f32>) -> vec3<f32> {
	let c = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));
	return clamp((c * (2.51 * c + vec3<f32>(0.03, 0.03, 0.03))) / (c * (2.43 * c + vec3<f32>(0.59, 0.59, 0.59)) + vec3<f32>(0.14, 0.14, 0.14)), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}
`

const hookedPBRInlineIBLHelpersWGSL = `
fn _r3d_hook_inline_irradiance_sh(n: vec3<f32>) -> vec3<f32> {
	let d = _r3d_hook_safe_norm3(n);
	var e = _r3d_pbr.inline_ibl.sh[0].xyz * 0.28209479;
	e = e + _r3d_pbr.inline_ibl.sh[1].xyz * (0.48860251 * d.y);
	e = e + _r3d_pbr.inline_ibl.sh[2].xyz * (0.48860251 * d.z);
	e = e + _r3d_pbr.inline_ibl.sh[3].xyz * (0.48860251 * d.x);
	e = e + _r3d_pbr.inline_ibl.sh[4].xyz * (1.09254843 * d.x * d.y);
	e = e + _r3d_pbr.inline_ibl.sh[5].xyz * (1.09254843 * d.y * d.z);
	e = e + _r3d_pbr.inline_ibl.sh[6].xyz * (0.31539157 * (3.0 * d.z * d.z - 1.0));
	e = e + _r3d_pbr.inline_ibl.sh[7].xyz * (1.09254843 * d.x * d.z);
	e = e + _r3d_pbr.inline_ibl.sh[8].xyz * (0.54627422 * (d.x * d.x - d.y * d.y));
	return max(e, vec3<f32>(0.0, 0.0, 0.0));
}

fn _r3d_hook_inline_env_brdf(f0: vec3<f32>, roughness: f32, n_dot_v: f32) -> vec3<f32> {
	let c0 = vec4<f32>(-1.0, -0.0275, -0.572, 0.022);
	let c1 = vec4<f32>(1.0, 0.0425, 1.04, -0.04);
	let r = roughness * c0 + c1;
	let a004 = min(r.x * r.x, exp2(-9.28 * n_dot_v)) * r.x + r.y;
	let ab = vec2<f32>(-1.04, 1.04) * a004 + r.zw;
	return f0 * ab.x + vec3<f32>(ab.y, ab.y, ab.y);
}

fn _r3d_hook_inline_ibl_clearcoat(normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32, clearcoat: f32, cc_roughness: f32) -> vec3<f32> {
	if (_r3d_pbr.inline_ibl.intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let n = _r3d_hook_safe_norm3(normal);
	let v = _r3d_hook_safe_norm3(view_dir);
	let m = clamp(metallic, 0.0, 1.0);
	let rough = clamp(roughness, 0.045, 1.0);
	let n_dot_v = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, m);
	let fm = max(vec3<f32>(1.0 - rough, 1.0 - rough, 1.0 - rough), f0);
	let tv = clamp(1.0 - n_dot_v, 0.0, 1.0);
	let tv5 = tv * tv * tv * tv * tv;
	let f = f0 + (fm - f0) * tv5;
	let k_d = (vec3<f32>(1.0, 1.0, 1.0) - f) * (1.0 - m);
	let irradiance = _r3d_hook_inline_irradiance_sh(n);
	let diffuse = k_d * base_color * (irradiance * 0.31830989);
	let r0 = reflect(-v, n);
	var r = vec3<f32>(
		dot(_r3d_pbr.inline_ibl.inv_rot0.xyz, r0),
		dot(_r3d_pbr.inline_ibl.inv_rot1.xyz, r0),
		dot(_r3d_pbr.inline_ibl.inv_rot2.xyz, r0),
	);
	if (dot(r, r) < 1e-12) {
		r = r0;
	}
	let prefiltered = textureSampleLevel(_r3d_ibl_prefilter, _r3d_ibl_sampler, r, rough * _r3d_pbr.inline_ibl.max_lod).rgb;
	let brdf = _r3d_hook_inline_env_brdf(f0, rough, n_dot_v);
	var base_ibl = (diffuse + prefiltered * brdf) * (ao * _r3d_pbr.inline_ibl.intensity);
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc > 0.0) {
		let f_cc_view = 0.04 + (1.0 - 0.04) * tv5;
		let cc_r = clamp(cc_roughness, 0.045, 1.0);
		let cc_pref = textureSampleLevel(_r3d_ibl_prefilter, _r3d_ibl_sampler, r, cc_r * _r3d_pbr.inline_ibl.max_lod).rgb;
		let cc_brdf = _r3d_hook_inline_env_brdf(vec3<f32>(0.04, 0.04, 0.04), cc_r, n_dot_v);
		let cc_spec = cc_pref * cc_brdf * (cc * ao * _r3d_pbr.inline_ibl.intensity);
		base_ibl = base_ibl * (1.0 - cc * f_cc_view) + cc_spec;
	}
	return base_ibl;
}
`

const hookedPBRStandaloneAmbientWGSL = `
fn _r3d_hook_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn _r3d_hook_hemisphere_ambient(n: vec3<f32>, v: vec3<f32>, sky_color: vec3<f32>, ground_color: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32, clearcoat: f32, cc_roughness: f32) -> vec3<f32> {
	let ndv = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
	let f_amb = f0 + (f_max - f0) * _r3d_hook_pow5(1.0 - ndv);
	let sky_t = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
	let amb_env = mix(ground_color, sky_color, sky_t);
	let amb_diff = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic) * base_color * amb_env;
	let refl = reflect(-v, n);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(ground_color, sky_color, mix(refl_t, 0.5, roughness * roughness));
	let amb_spec = refl_env * f_amb * (1.0 - 0.5 * roughness);
	var amb = (amb_diff + amb_spec) * ao;
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc > 0.0) {
		let f_cc = 0.04 + (1.0 - 0.04) * _r3d_hook_pow5(1.0 - ndv);
		let cc_env = mix(ground_color, sky_color, mix(refl_t, 0.5, cc_roughness * cc_roughness));
		amb = amb * (1.0 - cc * f_cc) + cc_env * (cc * f_cc * (1.0 - 0.5 * cc_roughness) * ao);
	}
	return amb;
}
`

func stripWGSLCommentsLine(line string, inBlock *bool) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if *inBlock {
			if i+1 < len(line) && line[i] == '*' && line[i+1] == '/' {
				*inBlock = false
				i += 2
				continue
			}
			i++
			continue
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
			break
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
			*inBlock = true
			i += 2
			continue
		}
		b.WriteByte(line[i])
		i++
	}
	return strings.TrimSpace(b.String())
}

func addWGSLIdents(dst map[string]struct{}, s string) {
	for i := 0; i < len(s); {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			j := i + 1
			for j < len(s) {
				d := s[j]
				if (d >= 'a' && d <= 'z') || (d >= 'A' && d <= 'Z') || (d >= '0' && d <= '9') || d == '_' {
					j++
				} else {
					break
				}
			}
			dst[s[i:j]] = struct{}{}
			i = j
			continue
		}
		i++
	}
}

// compactHookedLibraryWGSL strips comments, blank lines, leading indentation, and unreachable library helper functions from the generated library preamble (leaving user hook snippets completely untouched so line attribution stays exact).
func compactHookedLibraryWGSL(lib, roots string) string {
	type wgslItem struct {
		isFn bool
		name string
		text string
	}
	var items []wgslItem
	var cur strings.Builder
	inFn := false
	fnName := ""
	fnSeenBrace := false
	braceDepth := 0
	inBlockComment := false
	prevAttr := ""

	flushCur := func(isFn bool, name string) {
		if cur.Len() > 0 {
			items = append(items, wgslItem{isFn: isFn, name: name, text: cur.String()})
			cur.Reset()
		}
	}

	for raw := range strings.SplitSeq(lib, "\n") {
		line := stripWGSLCommentsLine(raw, &inBlockComment)
		if line == "" {
			continue
		}
		if !inFn && braceDepth == 0 {
			if strings.HasPrefix(line, "@") && !strings.HasPrefix(line, "@group(") {
				if prevAttr != "" {
					prevAttr += "\n" + line
				} else {
					prevAttr = line
				}
				continue
			}
			if strings.HasPrefix(line, "fn ") {
				entryAttr := strings.Contains(prevAttr, "@vertex") || strings.Contains(prevAttr, "@fragment") || strings.Contains(prevAttr, "@compute")
				rest := strings.TrimSpace(line[3:])
				if paren := strings.IndexByte(rest, '('); paren > 0 && !entryAttr {
					flushCur(false, "")
					inFn = true
					fnName = strings.TrimSpace(rest[:paren])
					fnSeenBrace = false
					if prevAttr != "" {
						cur.WriteString(prevAttr)
						cur.WriteByte('\n')
						prevAttr = ""
					}
				} else if prevAttr != "" {
					cur.WriteString(prevAttr)
					cur.WriteByte('\n')
					prevAttr = ""
				}
			} else if prevAttr != "" {
				cur.WriteString(prevAttr)
				cur.WriteByte('\n')
				prevAttr = ""
			}
		}

		cur.WriteString(line)
		cur.WriteByte('\n')

		for i := 0; i < len(line); i++ {
			switch line[i] {
			case '{':
				braceDepth++
				if inFn {
					fnSeenBrace = true
				}
			case '}':
				if braceDepth > 0 {
					braceDepth--
				}
			}
		}

		if inFn && fnSeenBrace && braceDepth == 0 {
			flushCur(true, fnName)
			inFn = false
			fnName = ""
			fnSeenBrace = false
		}
	}
	if prevAttr != "" {
		cur.WriteString(prevAttr)
		cur.WriteByte('\n')
	}
	flushCur(false, "")

	used := make(map[string]struct{}, 128)
	addWGSLIdents(used, roots)
	for _, it := range items {
		if !it.isFn {
			addWGSLIdents(used, it.text)
		}
	}

	keep := make([]bool, len(items))
	for i, it := range items {
		if !it.isFn {
			keep[i] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for i, it := range items {
			if keep[i] || !it.isFn {
				continue
			}
			if _, ok := used[it.name]; ok {
				keep[i] = true
				addWGSLIdents(used, it.text)
				changed = true
			}
		}
	}

	var out strings.Builder
	out.Grow(len(lib) / 2)
	for i, it := range items {
		if keep[i] {
			out.WriteString(it.text)
		}
	}
	return out.String()
}

func emitHookedPBRForwardWGSL(hooks PBRShaderHooks, opts HookedPBRCompileOptions, c HookedPBRCompiledShaders) (string, hookLineRanges) {
	var lib strings.Builder

	lib.WriteString(CameraWGSL)
	lib.WriteByte('\n')

	if opts.InlineFog || opts.UseFogBuffer {
		lib.WriteString(FogWGSL)
		lib.WriteByte('\n')
		lib.WriteString(FogCameraWGSL)
		lib.WriteByte('\n')
	}
	if opts.InlineIBL {
		lib.WriteString(iblWGSLStruct)
	}

	writeHookedGroup1WGSL(&lib, opts, c)

	if c.LightGroup >= 0 {
		lib.WriteString(LightWGSLForGroup(uint32(c.LightGroup)))
		lib.WriteByte('\n')
		if opts.ClusteredLights {
			lib.WriteString(ClusteredLocalBindingsWGSL(uint32(c.LightGroup), 3))
			lib.WriteByte('\n')
		} else if opts.ClusteredFallback {
			lib.WriteString(ClusteredFallbackLocalBindingsWGSL(uint32(c.LightGroup), 3))
			lib.WriteByte('\n')
		}
	} else {
		lib.WriteString(PBRReflectWGSL)
		lib.WriteByte('\n')
		lib.WriteString(linearToSRGBWGSL)
		lib.WriteByte('\n')
		lib.WriteString(hookedPBRStandaloneAmbientWGSL)
		lib.WriteByte('\n')
		lib.WriteString(hookedPBRVisibilityHelpersWGSL)
		lib.WriteByte('\n')
	}

	if c.ShadowGroup >= 0 {
		lib.WriteString(ShadowWGSLForGroup(uint32(c.ShadowGroup)))
		lib.WriteByte('\n')
	}
	if c.CSMGroup >= 0 {
		lib.WriteString(CSMWGSLForGroup(uint32(c.CSMGroup)))
		lib.WriteByte('\n')
	}
	if c.SpotShadowGroup >= 0 {
		lib.WriteString(SpotShadowWGSLForGroup(uint32(c.SpotShadowGroup)))
		lib.WriteByte('\n')
	}
	if c.SpotShadowAtlasGroup >= 0 {
		lib.WriteString(SpotShadowAtlasWGSLForGroup(uint32(c.SpotShadowAtlasGroup)))
		lib.WriteByte('\n')
	}
	if c.PointShadowGroup >= 0 {
		lib.WriteString(PointShadowWGSLForGroup(uint32(c.PointShadowGroup)))
		lib.WriteByte('\n')
	}
	if c.IBLGroup >= 0 {
		lib.WriteString(IBLWGSLForGroup(uint32(c.IBLGroup)))
		lib.WriteByte('\n')
	}
	if c.ProbeIBLGroup >= 0 {
		lib.WriteString(ProbeIBLWGSLForGroup(uint32(c.ProbeIBLGroup)))
		lib.WriteByte('\n')
	}
	if c.FogGroup >= 0 {
		fmt.Fprintf(&lib, "@group(%d) @binding(0) var<uniform> fog: Fog;\n\n", c.FogGroup)
	}
	if c.DrawGroup >= 0 {
		fmt.Fprintf(&lib, `struct _R3DHookDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(%d) @binding(0) var<uniform> _r3d_draw: _R3DHookDrawUniform;

`, c.DrawGroup)
	}

	lib.WriteString(hookedPBRCommonHelpersWGSL)
	lib.WriteString(renderStateHelpersWGSL)
	if !opts.LinearOutput {
		switch opts.ToneMap {
		case ToneMapACES:
			lib.WriteString(hookedPBRToneMapACESWGSL)
		case ToneMapReinhard:
			lib.WriteString(hookedPBRToneMapReinhardWGSL)
		}
	}
	if opts.InlineIBL {
		lib.WriteString(hookedPBRInlineIBLHelpersWGSL)
	}

	// Build user prelude + entry stages separately so dead library wrappers can be pruned safely while preserving exact user hook line numbers.
	var tail strings.Builder
	var relRanges hookLineRanges

	if strings.TrimSpace(hooks.Prelude) != "" {
		relRanges.preludeStart = strings.Count(tail.String(), "\n") + 1
		tail.WriteString(hooks.Prelude)
		if !strings.HasSuffix(hooks.Prelude, "\n") {
			tail.WriteByte('\n')
		}
		relRanges.preludeEnd = strings.Count(tail.String(), "\n")
	}

	// Vertex input/output structs and vs_main.
	tail.WriteString("struct _R3DHookVertexIn {\n")
	tail.WriteString("@location(0) pos: vec3<f32>,\n")
	tail.WriteString("@location(1) normal: vec3<f32>,\n")
	tail.WriteString("@location(2) uv: vec2<f32>,\n")
	if opts.VertexColors {
		tail.WriteString("@location(3) color: vec4<f32>,\n")
	}
	tail.WriteString("}\n")

	tail.WriteString("struct _R3DHookVertexOut {\n")
	tail.WriteString("@builtin(position) clip_pos: vec4<f32>,\n")
	tail.WriteString("@location(0) world_pos: vec3<f32>,\n")
	tail.WriteString("@location(1) world_normal: vec3<f32>,\n")
	tail.WriteString("@location(2) uv: vec2<f32>,\n")
	tail.WriteString("@location(3) world_tangent: vec4<f32>,\n")
	if opts.VertexColors {
		tail.WriteString("@location(4) color: vec4<f32>,\n")
	}
	tail.WriteString("}\n")

	modelExpr := "_r3d_pbr.model"
	normMatExpr := "_r3d_pbr.normal_matrix"
	depthLayerExpr := "bitcast<f32>(_r3d_pbr.visibility.w)"
	if c.DrawGroup >= 0 {
		modelExpr = "_r3d_draw.model"
		normMatExpr = "_r3d_draw.normal_matrix"
		depthLayerExpr = "bitcast<f32>(_r3d_draw.visibility.w)"
	}

	tail.WriteString("@vertex\nfn vs_main(in: _R3DHookVertexIn, @builtin(vertex_index) vertex_index: u32) -> _R3DHookVertexOut {\n")
	fmt.Fprintf(&tail, "let model = %s;\n", modelExpr)
	fmt.Fprintf(&tail, "let normal_matrix = %s;\n", normMatExpr)
	tail.WriteString("let time = _r3d_pbr.hook_builtin.x;\n")
	tail.WriteString("var pos = in.pos;\n")
	tail.WriteString("var normal = in.normal;\n")
	tail.WriteString("var tangent = vec4<f32>(_r3d_hook_fallback_tangent(_r3d_hook_safe_norm3(in.normal)), 1.0);\n")
	tail.WriteString("var uv = in.uv;\n")
	tail.WriteString("let _r3d_orig_pos = pos;\n")
	tail.WriteString("let _r3d_orig_normal = normal;\n")
	tail.WriteString("var world_pos = (model * vec4<f32>(pos, 1.0)).xyz;\n")
	tail.WriteString("var world_normal = (normal_matrix * vec4<f32>(normal, 0.0)).xyz;\n")
	tail.WriteString("let _r3d_orig_world_pos = world_pos;\n")
	tail.WriteString("let _r3d_orig_world_normal = world_normal;\n")
	tail.WriteString("let _r3d_unused_vi = vertex_index;\n")

	if strings.TrimSpace(hooks.VertexHook) != "" {
		relRanges.vertexStart = strings.Count(tail.String(), "\n") + 1
		tail.WriteString(hooks.VertexHook)
		if !strings.HasSuffix(hooks.VertexHook, "\n") {
			tail.WriteByte('\n')
		}
		relRanges.vertexEnd = strings.Count(tail.String(), "\n")
	}

	tail.WriteString("let _r3d_pos_d = pos - _r3d_orig_pos;\n")
	tail.WriteString("let _r3d_wpos_d = world_pos - _r3d_orig_world_pos;\n")
	tail.WriteString("if (dot(_r3d_pos_d, _r3d_pos_d) > 0.0 && dot(_r3d_wpos_d, _r3d_wpos_d) == 0.0) {\n")
	tail.WriteString("world_pos = (model * vec4<f32>(pos, 1.0)).xyz;\n")
	tail.WriteString("}\n")
	tail.WriteString("let _r3d_norm_d = normal - _r3d_orig_normal;\n")
	tail.WriteString("let _r3d_wnorm_d = world_normal - _r3d_orig_world_normal;\n")
	tail.WriteString("if (dot(_r3d_norm_d, _r3d_norm_d) > 0.0 && dot(_r3d_wnorm_d, _r3d_wnorm_d) == 0.0) {\n")
	tail.WriteString("world_normal = (normal_matrix * vec4<f32>(normal, 0.0)).xyz;\n")
	tail.WriteString("}\n")
	tail.WriteString("var out: _R3DHookVertexOut;\n")
	fmt.Fprintf(&tail, "out.clip_pos = _r3d_hook_apply_depth_layer(camera.view_proj * vec4<f32>(world_pos, 1.0), camera.proj, %s);\n", depthLayerExpr)
	tail.WriteString("out.world_pos = world_pos;\n")
	tail.WriteString("out.world_normal = world_normal;\n")
	tail.WriteString("out.uv = uv;\n")
	tail.WriteString("out.world_tangent = vec4<f32>((model * vec4<f32>(tangent.xyz, 0.0)).xyz, tangent.w);\n")
	if opts.VertexColors {
		tail.WriteString("out.color = in.color;\n")
	}
	tail.WriteString("return out;\n}\n")

	// Fragment stage (fs_main).
	tail.WriteString("@fragment\nfn fs_main(in: _R3DHookVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {\n")
	tail.WriteString("let _r3d_base_sample = textureSample(_r3d_base_color_tex, _r3d_base_color_samp, in.uv);\n")
	tail.WriteString("let _r3d_mr_sample = textureSample(_r3d_mr_tex, _r3d_mr_samp, in.uv);\n")
	tail.WriteString("let _r3d_norm_sample = textureSample(_r3d_normal_tex, _r3d_normal_samp, in.uv);\n")
	tail.WriteString("let _r3d_occ_sample = textureSample(_r3d_occlusion_tex, _r3d_occlusion_samp, in.uv);\n")
	tail.WriteString("let _r3d_emis_sample = textureSample(_r3d_emissive_tex, _r3d_emissive_samp, in.uv);\n")
	tail.WriteString("let _r3d_dp1 = dpdx(in.world_pos);\n")
	tail.WriteString("let _r3d_dp2 = dpdy(in.world_pos);\n")
	tail.WriteString("let _r3d_duv1 = dpdx(in.uv);\n")
	tail.WriteString("let _r3d_duv2 = dpdy(in.uv);\n")
	tail.WriteString("let world_pos = in.world_pos;\n")

	if opts.EnableSSAO {
		tail.WriteString("var _r3d_ssao: f32 = 1.0;\n")
		tail.WriteString("if (_r3d_pbr.hook_builtin.y > 0.5) {\n")
		tail.WriteString("let _r3d_ssao_clip = camera.view_proj * vec4<f32>(world_pos, 1.0);\n")
		tail.WriteString("let _r3d_ssao_w = select(_r3d_ssao_clip.w, 1.0, abs(_r3d_ssao_clip.w) <= 1e-6);\n")
		tail.WriteString("let _r3d_ssao_ndc = _r3d_ssao_clip.xy / _r3d_ssao_w;\n")
		tail.WriteString("let _r3d_ssao_uv = clamp(vec2<f32>(_r3d_ssao_ndc.x * 0.5 + 0.5, 0.5 - _r3d_ssao_ndc.y * 0.5), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));\n")
		tail.WriteString("let _r3d_ssao_raw = textureSampleLevel(_r3d_ssao_tex, _r3d_ssao_samp, _r3d_ssao_uv, 0.0).r;\n")
		tail.WriteString("_r3d_ssao = clamp(mix(1.0, _r3d_ssao_raw, clamp(_r3d_pbr.hook_builtin.z, 0.0, 1.0)), 0.0, 1.0);\n")
		tail.WriteString("}\n")
		tail.WriteString("let ssao = _r3d_ssao;\n")
	} else {
		tail.WriteString("let ssao: f32 = 1.0;\n")
	}

	tail.WriteString("let uv = in.uv;\n")
	tail.WriteString("let tangent = in.world_tangent;\n")
	tail.WriteString("let frag_coord = in.clip_pos;\n")
	tail.WriteString("let time = _r3d_pbr.hook_builtin.x;\n")
	tail.WriteString("let view_dir = _r3d_hook_safe_norm3(camera.eye.xyz - world_pos * camera.eye.w);\n")
	if opts.VertexColors {
		tail.WriteString("let vertex_color = max(in.color, vec4<f32>(0.0));\n")
	} else {
		tail.WriteString("let vertex_color = vec4<f32>(1.0, 1.0, 1.0, 1.0);\n")
	}

	tail.WriteString("var _r3d_geom_n = _r3d_hook_safe_norm3(in.world_normal);\n")
	tail.WriteString("if (_r3d_pbr.flags.y > 0.5 && !front_facing) {\n")
	tail.WriteString("_r3d_geom_n = -_r3d_geom_n;\n")
	tail.WriteString("}\n")
	// Material.FlatShading is MaterialFlagFlatShading in _r3d_pbr.visibility.z: shade with the face normal, as MaterialWGSL does, before any normal map perturbs it.
	tail.WriteString("if ((_r3d_pbr.visibility.z & 8u) != 0u) {\n")
	tail.WriteString("_r3d_geom_n = r3d_flat_normal(_r3d_geom_n, _r3d_dp1, _r3d_dp2);\n")
	tail.WriteString("}\n")
	tail.WriteString("let geom_normal = _r3d_geom_n;\n")
	tail.WriteString("var normal = geom_normal;\n")
	tail.WriteString("if (_r3d_pbr.flags.z > 0.5) {\n")
	tail.WriteString("normal = _r3d_hook_perturb_normal(geom_normal, _r3d_dp1, _r3d_dp2, _r3d_duv1, _r3d_duv2, _r3d_norm_sample.xyz, _r3d_pbr.emissive_factor.w);\n")
	tail.WriteString("}\n")

	tail.WriteString("let _r3d_base4 = _r3d_pbr.base_color_factor * _r3d_base_sample * vertex_color;\n")
	tail.WriteString("var base_color = _r3d_base4.rgb;\n")
	tail.WriteString("var alpha = _r3d_base4.a;\n")
	tail.WriteString("var metallic = clamp(_r3d_pbr.pbr_params.x * _r3d_mr_sample.b, 0.0, 1.0);\n")
	tail.WriteString("var roughness = clamp(_r3d_pbr.pbr_params.y * _r3d_mr_sample.g, 0.045, 1.0);\n")
	tail.WriteString("var ao = clamp(mix(1.0, _r3d_occ_sample.r, _r3d_pbr.pbr_params.z) * ssao, 0.0, 1.0);\n")
	tail.WriteString("var emissive = _r3d_pbr.emissive_factor.rgb;\n")
	tail.WriteString("if (_r3d_pbr.flags.w > 0.5) {\n")
	tail.WriteString("emissive = emissive * _r3d_emis_sample.rgb;\n")
	tail.WriteString("}\n")
	tail.WriteString("var clearcoat = clamp(_r3d_pbr.ext_params.x, 0.0, 1.0);\n")
	tail.WriteString("var clearcoat_roughness = clamp(_r3d_pbr.ext_params.y, 0.045, 1.0);\n")
	tail.WriteString("var sheen_color = max(_r3d_pbr.sheen_params.xyz, vec3<f32>(0.0, 0.0, 0.0));\n")
	tail.WriteString("var sheen_roughness = clamp(_r3d_pbr.sheen_params.w, 0.07, 1.0);\n")

	if strings.TrimSpace(hooks.SurfaceHook) != "" {
		relRanges.surfaceStart = strings.Count(tail.String(), "\n") + 1
		tail.WriteString(hooks.SurfaceHook)
		if !strings.HasSuffix(hooks.SurfaceHook, "\n") {
			tail.WriteByte('\n')
		}
		relRanges.surfaceEnd = strings.Count(tail.String(), "\n")
	}

	tail.WriteString("let _r3d_albedo = max(base_color, vec3<f32>(0.0, 0.0, 0.0));\n")
	tail.WriteString("let _r3d_alpha = clamp(alpha, 0.0, 1.0);\n")
	tail.WriteString("let _r3d_metallic = clamp(metallic, 0.0, 1.0);\n")
	tail.WriteString("let _r3d_roughness = clamp(roughness, 0.045, 1.0);\n")
	tail.WriteString("let _r3d_n = _r3d_hook_safe_norm3(normal);\n")
	tail.WriteString("let _r3d_emissive = max(emissive, vec3<f32>(0.0, 0.0, 0.0));\n")
	tail.WriteString("let _r3d_ao = clamp(ao, 0.0, 1.0);\n")
	tail.WriteString("let _r3d_cc = clamp(clearcoat, 0.0, 1.0);\n")
	tail.WriteString("let _r3d_cc_r = clamp(clearcoat_roughness, 0.045, 1.0);\n")
	tail.WriteString("let _r3d_sheen_c = max(sheen_color, vec3<f32>(0.0, 0.0, 0.0));\n")
	tail.WriteString("let _r3d_sheen_r = clamp(sheen_roughness, 0.07, 1.0);\n")

	tail.WriteString("if (_r3d_pbr.flags.x > 0.5 && _r3d_pbr.flags.x < 1.5 && _r3d_alpha < _r3d_pbr.pbr_params.w) {\ndiscard;\n}\n")
	alphaHashFn := "_r3d_hook_alpha_hash"
	ditherDiscardFn := "_r3d_hook_visibility_dither_discard"
	if c.LightGroup >= 0 {
		alphaHashFn = "alpha_hash_threshold"
		ditherDiscardFn = "visibility_dither_discard"
	}
	if c.DrawGroup >= 0 {
		fmt.Fprintf(&tail, "if (((_r3d_draw.visibility.y & 65536u) != 0u || (_r3d_pbr.visibility.z & 1u) != 0u) && _r3d_alpha <= %s(frag_coord.xy)) {\ndiscard;\n}\n", alphaHashFn)
		tail.WriteString("let _r3d_vis_y = select(_r3d_pbr.visibility.y, _r3d_draw.visibility.y, (_r3d_draw.visibility.y & 65535u) > 0u);\n")
	} else {
		fmt.Fprintf(&tail, "if ((_r3d_pbr.visibility.z & 1u) != 0u && _r3d_alpha <= %s(frag_coord.xy)) {\ndiscard;\n}\n", alphaHashFn)
		tail.WriteString("let _r3d_vis_y = _r3d_pbr.visibility.y;\n")
	}
	tail.WriteString("let _r3d_vis_dissolve = _r3d_vis_y & 65535u;\n")
	fmt.Fprintf(&tail, "if (_r3d_vis_dissolve > 0u && %s(_r3d_vis_dissolve, _r3d_vis_y, frag_coord.xy)) {\ndiscard;\n}\n", ditherDiscardFn)

	switch {
	case c.ShadowGroup >= 0:
		tail.WriteString("let _r3d_dir_vis = sample_directional_shadow(world_pos, geom_normal);\n")
	case c.CSMGroup >= 0:
		tail.WriteString("let _r3d_dir_vis = sample_csm_shadow(world_pos, geom_normal);\n")
	default:
		tail.WriteString("let _r3d_dir_vis: f32 = 1.0;\n")
	}
	if c.PointShadowGroup >= 0 {
		tail.WriteString("let _r3d_pt_vis = sample_point_shadow(world_pos, geom_normal);\n")
	} else {
		tail.WriteString("let _r3d_pt_vis: f32 = 1.0;\n")
	}
	switch {
	case c.SpotShadowGroup >= 0:
		tail.WriteString("let _r3d_spot_vis = vec4<f32>(sample_spot_shadow(world_pos, geom_normal), 1.0, 1.0, 1.0);\n")
	case c.SpotShadowAtlasGroup >= 0:
		tail.WriteString("let _r3d_spot_vis = sample_spot_shadow_atlas(world_pos, geom_normal);\n")
	default:
		tail.WriteString("let _r3d_spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);\n")
	}

	drawLayerExpr := "_r3d_pbr.visibility.x"
	if c.DrawGroup >= 0 {
		drawLayerExpr = "_r3d_draw.visibility.x"
	}

	if c.LightGroup >= 0 {
		if opts.ClusteredLights || opts.ClusteredFallback {
			fmt.Fprintf(&tail, "var _r3d_lit = shade_pbr_clustered_clearcoat_layered_spots(world_pos, _r3d_n, geom_normal, view_dir, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_cc, _r3d_cc_r, _r3d_dir_vis, _r3d_pt_vis, _r3d_spot_vis, frag_coord, %s, _r3d_ao);\n", drawLayerExpr)
		} else {
			fmt.Fprintf(&tail, "var _r3d_lit = shade_pbr_clearcoat_layered_spots(world_pos, _r3d_n, geom_normal, view_dir, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_cc, _r3d_cc_r, _r3d_dir_vis, _r3d_pt_vis, _r3d_spot_vis, %s, _r3d_ao);\n", drawLayerExpr)
		}
	} else {
		if c.ShadowGroup >= 0 {
			tail.WriteString("var _r3d_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
			tail.WriteString("if (dot(shadow.to_light.xyz, shadow.to_light.xyz) > 1e-12) {\n_r3d_key_l = normalize(shadow.to_light.xyz);\n}\n")
		} else if c.CSMGroup >= 0 {
			tail.WriteString("var _r3d_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
			tail.WriteString("if (dot(csm.light_dir.xyz, csm.light_dir.xyz) > 1e-12) {\n_r3d_key_l = normalize(-csm.light_dir.xyz);\n}\n")
		} else {
			tail.WriteString("let _r3d_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
		}
		tail.WriteString("let _r3d_key_color = vec3<f32>(2.6, 2.5, 2.35);\n")
		tail.WriteString("let _r3d_ndl = max(dot(_r3d_n, _r3d_key_l), 0.0);\n")
		tail.WriteString("let _r3d_direct = pbr_brdf_clearcoat(_r3d_n, geom_normal, view_dir, _r3d_key_l, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_cc, _r3d_cc_r) * _r3d_key_color * (_r3d_ndl * _r3d_dir_vis);\n")
		if opts.UseIBL || opts.UseProbeIBL || opts.InlineIBL {
			tail.WriteString("var _r3d_lit = _r3d_direct;\n")
		} else {
			tail.WriteString("let _r3d_amb = _r3d_hook_hemisphere_ambient(_r3d_n, view_dir, vec3<f32>(0.34, 0.42, 0.54), vec3<f32>(0.14, 0.12, 0.10), _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_ao, _r3d_cc, _r3d_cc_r);\n")
			tail.WriteString("var _r3d_lit = _r3d_direct + _r3d_amb;\n")
		}
	}

	switch {
	case c.IBLGroup >= 0:
		tail.WriteString("_r3d_lit = _r3d_lit + evaluate_ibl_clearcoat(_r3d_n, view_dir, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_ao, _r3d_cc, _r3d_cc_r);\n")
	case c.ProbeIBLGroup >= 0:
		tail.WriteString("_r3d_lit = _r3d_lit + evaluate_probe_ibl_clearcoat(world_pos, _r3d_n, geom_normal, view_dir, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_ao, _r3d_cc, _r3d_cc_r);\n")
	case opts.InlineIBL:
		tail.WriteString("_r3d_lit = _r3d_lit + _r3d_hook_inline_ibl_clearcoat(_r3d_n, view_dir, _r3d_albedo, _r3d_metallic, _r3d_roughness, _r3d_ao, _r3d_cc, _r3d_cc_r);\n")
	}

	tail.WriteString("if (_r3d_sheen_c.x > 0.0 || _r3d_sheen_c.y > 0.0 || _r3d_sheen_c.z > 0.0) {\n")
	tail.WriteString("let _r3d_ndv = max(dot(_r3d_n, view_dir), 1e-4);\n")
	tail.WriteString("let _r3d_sheen_e = _r3d_hook_sheen_albedo(_r3d_ndv, _r3d_sheen_r);\n")
	tail.WriteString("let _r3d_sheen_max = max(_r3d_sheen_c.x, max(_r3d_sheen_c.y, _r3d_sheen_c.z));\n")
	tail.WriteString("_r3d_lit = _r3d_lit * (1.0 - _r3d_sheen_max * _r3d_sheen_e) + _r3d_sheen_c * (_r3d_sheen_e * _r3d_ao);\n")
	if c.LightGroup >= 0 {
		tail.WriteString("if (lights.counts.x > 0u) {\n")
		tail.WriteString("let _r3d_sl = lights.directional[0].to_light.xyz;\n")
		tail.WriteString("let _r3d_sndl = dot(_r3d_n, _r3d_sl);\n")
		tail.WriteString("if (_r3d_sndl > 0.0) {\n")
		tail.WriteString("let _r3d_sh = _r3d_hook_safe_norm3(view_dir + _r3d_sl);\n")
		tail.WriteString("let _r3d_sndh = max(dot(_r3d_n, _r3d_sh), 0.0);\n")
		tail.WriteString("_r3d_lit = _r3d_lit + _r3d_sheen_c * lights.directional[0].color.xyz * (_r3d_hook_sheen_charlie(_r3d_sndh, _r3d_ndv, _r3d_sndl, _r3d_sheen_r) * _r3d_sndl * _r3d_dir_vis);\n")
		tail.WriteString("}\n}\n")
	} else {
		tail.WriteString("if (_r3d_ndl > 0.0) {\n")
		tail.WriteString("let _r3d_sh = _r3d_hook_safe_norm3(view_dir + _r3d_key_l);\n")
		tail.WriteString("let _r3d_sndh = max(dot(_r3d_n, _r3d_sh), 0.0);\n")
		tail.WriteString("_r3d_lit = _r3d_lit + _r3d_sheen_c * _r3d_key_color * (_r3d_hook_sheen_charlie(_r3d_sndh, _r3d_ndv, _r3d_ndl, _r3d_sheen_r) * _r3d_ndl * _r3d_dir_vis);\n")
		tail.WriteString("}\n")
	}
	tail.WriteString("}\n")

	if c.CSMGroup >= 0 {
		tail.WriteString("_r3d_lit = _r3d_lit * csm_debug_tint(world_pos);\n")
	}

	tail.WriteString("_r3d_lit = _r3d_lit + _r3d_emissive;\n")
	if c.FogGroup >= 0 || opts.InlineFog {
		// Material.NoFog is MaterialFlagNoFog in _r3d_pbr.visibility.z, as in MaterialFogWGSL.
		tail.WriteString("if ((_r3d_pbr.visibility.z & 2u) == 0u) {\n")
		if c.FogGroup >= 0 {
			tail.WriteString("_r3d_lit = apply_fog(_r3d_lit, fog_camera_pos(world_pos), world_pos, fog);\n")
		} else {
			tail.WriteString("_r3d_lit = apply_fog(_r3d_lit, fog_camera_pos(world_pos), world_pos, _r3d_pbr.inline_fog);\n")
		}
		tail.WriteString("}\n")
	}

	if opts.LinearOutput {
		tail.WriteString("let _r3d_final_rgb = _r3d_lit;\n")
	} else {
		// Material.NoToneMap is MaterialFlagNoToneMap in _r3d_pbr.visibility.z: it skips the ToneMap operator and keeps the output encoding, so the result matches ToneMapNone.
		tail.WriteString("var _r3d_mapped = clamp(_r3d_lit, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));\n")
		switch opts.ToneMap {
		case ToneMapACES:
			tail.WriteString("if ((_r3d_pbr.visibility.z & 4u) == 0u) {\n_r3d_mapped = _r3d_hook_tonemap_aces(_r3d_lit);\n}\n")
		case ToneMapReinhard:
			tail.WriteString("if ((_r3d_pbr.visibility.z & 4u) == 0u) {\n_r3d_mapped = _r3d_hook_tonemap_reinhard(_r3d_lit);\n}\n")
		}
		if opts.SkipSRGBEncode {
			tail.WriteString("let _r3d_final_rgb = _r3d_mapped;\n")
		} else {
			// Material.Dithering is MaterialFlagDithering: 8-bit debanding of the shader-encoded sRGB color, as material_encode_output applies it. Linear and hardware-encoded outputs skip it, like the other linear-output modules.
			tail.WriteString("var _r3d_final_rgb = linear_to_srgb(_r3d_mapped);\n")
			tail.WriteString("if ((_r3d_pbr.visibility.z & 16u) != 0u) {\n_r3d_final_rgb = r3d_dither_8bit(_r3d_final_rgb, frag_coord.xy);\n}\n")
		}
	}

	tail.WriteString("var _r3d_out_a: f32 = 1.0;\n")
	tail.WriteString("if (_r3d_pbr.flags.x > 1.5) {\n_r3d_out_a = _r3d_alpha;\n}\n")
	tail.WriteString("return vec4<f32>(_r3d_final_rgb, _r3d_out_a);\n}\n")

	tailStr := tail.String()
	compactedLib := compactHookedLibraryWGSL(lib.String(), tailStr)
	prefixLines := strings.Count(compactedLib, "\n")

	ranges := relRanges
	if ranges.preludeStart > 0 {
		ranges.preludeStart += prefixLines
		ranges.preludeEnd += prefixLines
	}
	if ranges.vertexStart > 0 {
		ranges.vertexStart += prefixLines
		ranges.vertexEnd += prefixLines
	}
	if ranges.surfaceStart > 0 {
		ranges.surfaceStart += prefixLines
		ranges.surfaceEnd += prefixLines
	}

	var out strings.Builder
	out.Grow(len(compactedLib) + len(tailStr))
	out.WriteString(compactedLib)
	out.WriteString(tailStr)
	return out.String(), ranges
}

func emitHookedPBRShadowWGSL(hooks PBRShaderHooks, opts HookedPBRCompileOptions, c HookedPBRCompiledShaders) (string, hookLineRanges) {
	var b strings.Builder
	var ranges hookLineRanges

	b.WriteString("// Generated by render3d.HookedPBRMaterial (shadow caster pass)\n")
	b.WriteString(`struct _R3DShadowHookCaster {
	light_view_proj: mat4x4<f32>,
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	params: vec4<f32>,
}

@group(0) @binding(0) var<uniform> _r3d_shadow_caster: _R3DShadowHookCaster;

`)
	if opts.InlineFog {
		b.WriteString(`struct Fog {
	color_opacity: vec4<f32>,
	distance_params: vec4<f32>,
	height_params: vec4<f32>,
}

`)
	}
	if opts.InlineIBL {
		b.WriteString(iblWGSLStruct)
	}

	writeHookedGroup1WGSL(&b, opts, c)

	b.WriteString(`fn _r3d_hook_safe_norm3(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 <= 1e-12) {
		return vec3<f32>(0.0, 1.0, 0.0);
	}
	return v / sqrt(l2);
}

fn _r3d_hook_fallback_tangent(n: vec3<f32>) -> vec3<f32> {
	var ref_axis = vec3<f32>(1.0, 0.0, 0.0);
	if (abs(n.x) > 0.99) {
		ref_axis = vec3<f32>(0.0, 0.0, 1.0);
	}
	return _r3d_hook_safe_norm3(ref_axis - n * dot(n, ref_axis));
}
`)

	if hooks.ShadowAlphaTest {
		b.WriteString(hookedPBRVisibilityHelpersWGSL)
	}

	if strings.TrimSpace(hooks.Prelude) != "" {
		b.WriteByte('\n')
		ranges.preludeStart = strings.Count(b.String(), "\n") + 1
		b.WriteString(hooks.Prelude)
		if !strings.HasSuffix(hooks.Prelude, "\n") {
			b.WriteByte('\n')
		}
		ranges.preludeEnd = strings.Count(b.String(), "\n")
	}

	b.WriteString("\nstruct _R3DShadowVertexIn {\n")
	b.WriteString("\t@location(0) pos: vec3<f32>,\n")
	b.WriteString("\t@location(1) normal: vec3<f32>,\n")
	b.WriteString("\t@location(2) uv: vec2<f32>,\n")
	if opts.VertexColors {
		b.WriteString("\t@location(3) color: vec4<f32>,\n")
	}
	b.WriteString("}\n\n")

	if hooks.ShadowAlphaTest {
		b.WriteString("struct _R3DShadowVertexOut {\n")
		b.WriteString("\t@builtin(position) clip_pos: vec4<f32>,\n")
		b.WriteString("\t@location(0) world_pos: vec3<f32>,\n")
		b.WriteString("\t@location(1) world_normal: vec3<f32>,\n")
		b.WriteString("\t@location(2) uv: vec2<f32>,\n")
		b.WriteString("\t@location(3) world_tangent: vec4<f32>,\n")
		if opts.VertexColors {
			b.WriteString("\t@location(4) color: vec4<f32>,\n")
		}
		b.WriteString("}\n\n")
		b.WriteString("@vertex\nfn vs_shadow(in: _R3DShadowVertexIn, @builtin(vertex_index) vertex_index: u32) -> _R3DShadowVertexOut {\n")
	} else {
		b.WriteString("@vertex\nfn vs_shadow(in: _R3DShadowVertexIn, @builtin(vertex_index) vertex_index: u32) -> @builtin(position) vec4<f32> {\n")
	}

	b.WriteString("\tlet model = _r3d_shadow_caster.model;\n")
	b.WriteString("\tlet normal_matrix = _r3d_shadow_caster.normal_matrix;\n")
	b.WriteString("\tlet time = _r3d_shadow_caster.params.x;\n")
	b.WriteString("\tvar pos = in.pos;\n")
	b.WriteString("\tvar normal = in.normal;\n")
	b.WriteString("\tvar tangent = vec4<f32>(_r3d_hook_fallback_tangent(_r3d_hook_safe_norm3(in.normal)), 1.0);\n")
	b.WriteString("\tvar uv = in.uv;\n")
	b.WriteString("\tlet _r3d_orig_pos = pos;\n")
	b.WriteString("\tlet _r3d_orig_normal = normal;\n")
	b.WriteString("\tvar world_pos = (model * vec4<f32>(pos, 1.0)).xyz;\n")
	b.WriteString("\tvar world_normal = (normal_matrix * vec4<f32>(normal, 0.0)).xyz;\n")
	b.WriteString("\tlet _r3d_orig_world_pos = world_pos;\n")
	b.WriteString("\tlet _r3d_orig_world_normal = world_normal;\n")
	b.WriteString("\tlet _r3d_unused_vi = vertex_index;\n")

	if strings.TrimSpace(hooks.VertexHook) != "" {
		ranges.vertexStart = strings.Count(b.String(), "\n") + 1
		b.WriteString(hooks.VertexHook)
		if !strings.HasSuffix(hooks.VertexHook, "\n") {
			b.WriteByte('\n')
		}
		ranges.vertexEnd = strings.Count(b.String(), "\n")
	}

	b.WriteString("\tlet _r3d_pos_d = pos - _r3d_orig_pos;\n")
	b.WriteString("\tlet _r3d_wpos_d = world_pos - _r3d_orig_world_pos;\n")
	b.WriteString("\tif (dot(_r3d_pos_d, _r3d_pos_d) > 0.0 && dot(_r3d_wpos_d, _r3d_wpos_d) == 0.0) {\n")
	b.WriteString("\t\tworld_pos = (model * vec4<f32>(pos, 1.0)).xyz;\n")
	b.WriteString("\t}\n")
	b.WriteString("\tlet _r3d_norm_d = normal - _r3d_orig_normal;\n")
	b.WriteString("\tlet _r3d_wnorm_d = world_normal - _r3d_orig_world_normal;\n")
	b.WriteString("\tif (dot(_r3d_norm_d, _r3d_norm_d) > 0.0 && dot(_r3d_wnorm_d, _r3d_wnorm_d) == 0.0) {\n")
	b.WriteString("\t\tworld_normal = (normal_matrix * vec4<f32>(normal, 0.0)).xyz;\n")
	b.WriteString("\t}\n")

	if hooks.ShadowAlphaTest {
		b.WriteString("\tvar out: _R3DShadowVertexOut;\n")
		b.WriteString("\tout.clip_pos = _r3d_shadow_caster.light_view_proj * vec4<f32>(world_pos, 1.0);\n")
		b.WriteString("\tout.world_pos = world_pos;\n")
		b.WriteString("\tout.world_normal = world_normal;\n")
		b.WriteString("\tout.uv = uv;\n")
		b.WriteString("\tout.world_tangent = vec4<f32>((model * vec4<f32>(tangent.xyz, 0.0)).xyz, tangent.w);\n")
		if opts.VertexColors {
			b.WriteString("\tout.color = in.color;\n")
		}
		b.WriteString("\treturn out;\n}\n\n")

		b.WriteString("@fragment\nfn fs_shadow(in: _R3DShadowVertexOut, @builtin(front_facing) front_facing: bool) {\n")
		b.WriteString("\tlet _r3d_base_sample = textureSample(_r3d_base_color_tex, _r3d_base_color_samp, in.uv);\n")
		b.WriteString("\tlet _r3d_mr_sample = textureSample(_r3d_mr_tex, _r3d_mr_samp, in.uv);\n")
		b.WriteString("\tlet _r3d_occ_sample = textureSample(_r3d_occlusion_tex, _r3d_occlusion_samp, in.uv);\n")
		b.WriteString("\tlet _r3d_emis_sample = textureSample(_r3d_emissive_tex, _r3d_emissive_samp, in.uv);\n")
		b.WriteString("\tlet world_pos = in.world_pos;\n")
		b.WriteString("\tlet uv = in.uv;\n")
		b.WriteString("\tlet tangent = in.world_tangent;\n")
		b.WriteString("\tlet frag_coord = in.clip_pos;\n")
		b.WriteString("\tlet time = _r3d_shadow_caster.params.x;\n")
		b.WriteString("\tlet ssao: f32 = 1.0;\n")
		b.WriteString("\tlet view_dir = vec3<f32>(0.0, 0.0, 1.0);\n")
		if opts.VertexColors {
			b.WriteString("\tlet vertex_color = max(in.color, vec4<f32>(0.0));\n")
		} else {
			b.WriteString("\tlet vertex_color = vec4<f32>(1.0, 1.0, 1.0, 1.0);\n")
		}
		b.WriteString("\tvar geom_normal = _r3d_hook_safe_norm3(in.world_normal);\n")
		b.WriteString("\tif (_r3d_pbr.flags.y > 0.5 && !front_facing) {\n")
		b.WriteString("\t\tgeom_normal = -geom_normal;\n")
		b.WriteString("\t}\n")
		b.WriteString("\tvar normal = geom_normal;\n")
		b.WriteString("\tlet _r3d_base4 = _r3d_pbr.base_color_factor * _r3d_base_sample * vertex_color;\n")
		b.WriteString("\tvar base_color = _r3d_base4.rgb;\n")
		b.WriteString("\tvar alpha = _r3d_base4.a;\n")
		b.WriteString("\tvar metallic = clamp(_r3d_pbr.pbr_params.x * _r3d_mr_sample.b, 0.0, 1.0);\n")
		b.WriteString("\tvar roughness = clamp(_r3d_pbr.pbr_params.y * _r3d_mr_sample.g, 0.045, 1.0);\n")
		b.WriteString("\tvar ao = clamp(mix(1.0, _r3d_occ_sample.r, _r3d_pbr.pbr_params.z), 0.0, 1.0);\n")
		b.WriteString("\tvar emissive = _r3d_pbr.emissive_factor.rgb * select(vec3<f32>(1.0), _r3d_emis_sample.rgb, _r3d_pbr.flags.w > 0.5);\n")
		b.WriteString("\tvar clearcoat = clamp(_r3d_pbr.ext_params.x, 0.0, 1.0);\n")
		b.WriteString("\tvar clearcoat_roughness = clamp(_r3d_pbr.ext_params.y, 0.045, 1.0);\n")
		b.WriteString("\tvar sheen_color = max(_r3d_pbr.sheen_params.xyz, vec3<f32>(0.0, 0.0, 0.0));\n")
		b.WriteString("\tvar sheen_roughness = clamp(_r3d_pbr.sheen_params.w, 0.07, 1.0);\n")
		if strings.TrimSpace(hooks.SurfaceHook) != "" {
			ranges.surfaceStart = strings.Count(b.String(), "\n") + 1
			b.WriteString(hooks.SurfaceHook)
			if !strings.HasSuffix(hooks.SurfaceHook, "\n") {
				b.WriteByte('\n')
			}
			ranges.surfaceEnd = strings.Count(b.String(), "\n")
		}
		b.WriteString("\tlet _r3d_alpha = clamp(alpha, 0.0, 1.0);\n")
		b.WriteString("\tif (_r3d_pbr.flags.x > 0.5 && _r3d_pbr.flags.x < 1.5 && _r3d_alpha < _r3d_pbr.pbr_params.w) {\n")
		b.WriteString("\t\tdiscard;\n")
		b.WriteString("\t}\n")
		b.WriteString("\tif ((_r3d_pbr.visibility.z & 1u) != 0u && _r3d_alpha <= _r3d_hook_alpha_hash(frag_coord.xy)) {\n")
		b.WriteString("\t\tdiscard;\n")
		b.WriteString("\t}\n")
		b.WriteString("\tlet _r3d_vis_dissolve = _r3d_pbr.visibility.y & 65535u;\n")
		b.WriteString("\tif (_r3d_vis_dissolve > 0u && _r3d_hook_visibility_dither_discard(_r3d_vis_dissolve, _r3d_pbr.visibility.y, frag_coord.xy)) {\n")
		b.WriteString("\t\tdiscard;\n")
		b.WriteString("\t}\n")
		b.WriteString("}\n")
	} else {
		b.WriteString("\treturn _r3d_shadow_caster.light_view_proj * vec4<f32>(world_pos, 1.0);\n}\n")
	}

	return b.String(), ranges
}

// --- Runtime HookedPBRMaterial ---

// HookedPBRMaterialOptions configures [NewHookedPBRMaterial].
type HookedPBRMaterialOptions struct {
	Label    string
	Material Material
	Hooks    PBRShaderHooks

	// CameraLayout optionally supplies @group(0) ([CameraBuffer.Layout]). When nil, [NewHookedPBRMaterial] creates a compatible camera layout.
	CameraLayout *gpu.BindGroupLayout

	// Optional external scene/draw layouts assigned to @group(2) and @group(3). At most two external layouts may be set simultaneously.
	LightLayout           *gpu.BindGroupLayout // [GPULightBuffer.Layout] or [ClusteredLightSystem.Layout]
	ClusteredLights       bool                 // true when LightLayout comes from [ClusteredLightSystem] (storage mode)
	ClusteredFallback     bool                 // true when LightLayout comes from [ClusteredLightSystem] (uniform fallback mode)
	ShadowLayout          *gpu.BindGroupLayout // [DirectionalShadowMap.Layout]
	CSMLayout             *gpu.BindGroupLayout // [CascadedShadowMap.Layout]
	SpotShadowLayout      *gpu.BindGroupLayout // [SpotShadowMap.Layout]
	SpotShadowAtlasLayout *gpu.BindGroupLayout // [SpotShadowAtlas.Layout]
	PointShadowLayout     *gpu.BindGroupLayout // [PointShadowMap.Layout]
	IBLLayout             *gpu.BindGroupLayout // [GPUIBLBuffer.Layout]
	ProbeIBLLayout        *gpu.BindGroupLayout // [GPUProbeIBLBuffer.Layout]
	FogLayout             *gpu.BindGroupLayout // [GPUFogBuffer.Layout]
	DrawLayout            *gpu.BindGroupLayout // [PBRDrawBuffer.Layout]

	// Inline @group(1) scene integrations (consume zero external bind groups):
	InlineFog  bool         // distance & height fog controlled via SetFog
	EnableSSAO bool         // screen-space AO texture controlled via SetSSAOTexture
	InlineIBL  bool         // split-sum SH + cubemap IBL controlled via SetIBL
	Sheen      SheenFeature // initial KHR_materials_sheen lobe (also editable via SetSheen and SurfaceHook)

	// ToneMap selects the built-in display tone mapping operator when LinearOutput is false (ToneMapNone, ToneMapReinhard, or ToneMapACES).
	ToneMap      ToneMapOperator
	LinearOutput bool

	// Pipeline render state.
	VertexColors bool
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	SampleCount  int
	ReversedZ    bool

	// Shadow caster pipeline state.
	ShadowDepthFormat         gpu.TextureFormat // zero defaults to gpu.FormatDepth32Float
	ShadowCullMode            gpu.CullMode      // zero uses Material.DoubleSided -> CullNone, else CullBack
	ShadowDepthBias           int32             // zero (with ShadowDepthBiasSlopeScale == 0) defaults to 2
	ShadowDepthBiasSlopeScale float32           // zero (with ShadowDepthBias == 0) defaults to 2.0

	// Retained opts all GPU buffers, textures, samplers, layouts, and pipelines into automatic restoration across device loss.
	Retained bool
}

func (o HookedPBRMaterialOptions) compileOptions() HookedPBRCompileOptions {
	return HookedPBRCompileOptions{
		Label:              o.Label,
		UseLightRig:        o.LightLayout != nil,
		ClusteredLights:    o.ClusteredLights,
		ClusteredFallback:  o.ClusteredFallback,
		UseShadowMap:       o.ShadowLayout != nil,
		UseCSM:             o.CSMLayout != nil,
		UseSpotShadow:      o.SpotShadowLayout != nil,
		UseSpotShadowAtlas: o.SpotShadowAtlasLayout != nil,
		UsePointShadow:     o.PointShadowLayout != nil,
		UseIBL:             o.IBLLayout != nil,
		UseProbeIBL:        o.ProbeIBLLayout != nil,
		InlineIBL:          o.InlineIBL,
		UseFogBuffer:       o.FogLayout != nil,
		InlineFog:          o.InlineFog,
		EnableSSAO:         o.EnableSSAO,
		UseDrawBuffer:      o.DrawLayout != nil,
		VertexColors:       o.VertexColors,
		AlphaMode:          o.Material.AlphaMode,
		DoubleSided:        o.Material.DoubleSided,
		ToneMap:            o.ToneMap,
		LinearOutput:       o.LinearOutput,
		SkipSRGBEncode:     o.ColorFormat != gpu.FormatUndefined && o.ColorFormat.IsSRGB(),
	}
}

type hookedPBRBindGroup struct {
	texLive []*GPUTexture
	smpLive []*GPUSampler
	bufLive []*gpu.Buffer
	rawTex  []*gpu.Texture
	bg      *gpu.BindGroup
	scope   *core.Scope
}

type hookedPBRRetiredBuf struct {
	buf     *gpu.Buffer
	scope   *core.Scope
	trackID uint64
}

type hookedPBRUniformRing struct {
	label      string
	stride     uint32
	cap        uint32
	slot       uint32
	pinnedSlot int
	written    bool
	resetNext  bool
	buf        *gpu.Buffer
	scope      *core.Scope
	trackID    uint64
}

// HookedPBRMaterial is a compiled, scope-owned built-in glTF 2.0 metallic-roughness PBR material extended with structured WGSL [PBRShaderHooks] (vertex hook, surface hook, and typed uniform/matrix/texture/storage-buffer parameters) plus a matching hooked shadow caster pipeline.
//
// Call [HookedPBRMaterial.BeginFrame] once per frame to reset its dynamic-offset uniform rings and flush retired GPU buffers and bind groups from previous frames. Modify built-in PBR properties via [HookedPBRMaterial.SetMaterial], transforms via [HookedPBRMaterial.SetModelMatrix], animation time via [HookedPBRMaterial.SetTime], inline fog/SSAO/IBL via [HookedPBRMaterial.SetFog] / [HookedPBRMaterial.SetSSAOTexture] / [HookedPBRMaterial.SetIBL], and custom hook parameters via the typed Set* methods or [HookedPBRMaterial.ApplyMap]. Call [HookedPBRMaterial.Sync] before drawing, bind/draw in the forward pass with [HookedPBRMaterial.Bind] / [HookedPBRMaterial.Draw], and cast deformed (or alpha-tested) shadows with [HookedPBRMaterial.DrawShadowCaster] or the typed shadow-map helpers.
type HookedPBRMaterial struct {
	label     string
	scope     *core.Scope
	baseScope *core.Scope
	retained  bool
	closed    bool

	material     Material
	sheen        SheenFeature
	hooks        PBRShaderHooks
	compileOpts  HookedPBRCompileOptions
	compiled     HookedPBRCompiledShaders
	params       []ShaderParamDesc
	byName       map[string]int
	vertexColors bool

	// Fallback ownership (if caller passed nil MaterialDefaults).
	defaults     *MaterialDefaults
	ownDefaults  *MaterialDefaults
	defaultSamp  *GPUSampler
	ssaoFallback *GPUTexture
	ssaoSampler  *GPUSampler
	iblFallback  *gpu.Texture
	iblSampler   *gpu.Sampler
	iblTrackID   uint64

	// Pipelines and layouts.
	pipeline           *gpu.Pipeline
	shadowPipeline     *gpu.Pipeline
	pipelineTrackID    uint64
	shadowPipeTrackID  uint64
	ownGroup0Layout    *gpu.BindGroupLayout
	matLayout          *gpu.BindGroupLayout
	shadowCasterLayout *gpu.BindGroupLayout
	shadowCasterBG     *gpu.BindGroup

	// Dynamic-offset uniform rings.
	pbrRing        hookedPBRUniformRing
	customRing     hookedPBRUniformRing
	shadowRing     hookedPBRUniformRing
	frameStarted   bool
	pbrData        []byte
	customData     []byte
	shadowScratch  [hookedPBRShadowCasterSize]byte
	modelMatrix    math3d.Mat4
	normalMatrix   math3d.Mat4
	timeVal        float32
	ssaoEnabled    bool
	ssaoStrength   float32
	ssaoTex        *GPUTexture
	inlineFog      Fog
	inlineIBL      IBLUniform
	inlineIBLCube  *gpu.Texture
	inlineIBLValid bool

	// Custom parameter resource bindings.
	texSlots        map[string]int
	fallbackTex     []*GPUTexture
	boundTex        []*GPUTexture
	boundSamp       []*GPUSampler
	storageSlots    map[string]int
	fallbackStorage *gpu.Buffer
	storageTrackID  uint64
	boundStorage    []*gpu.Buffer

	// Cached @group(1) bind groups and deferred retirements.
	bindGroup      *gpu.BindGroup
	bindGroups     []hookedPBRBindGroup
	retiredBGs     []hookedPBRBindGroup
	retiredBufs    []hookedPBRRetiredBuf
	dynOffsets     [2]uint32
	pbrDirty       bool
	customDirty    bool
	bindGroupDirty bool
	shadowBGDirty  bool
}

// NewHookedPBRMaterial validates opts, compiles both the forward hooked PBR shader and the hooked shadow caster shader, allocates dynamic-offset uniform rings, fallback resources, bind groups, and pipelines on dev owned by cx.
//
// Pass a shared [*MaterialDefaults] when available, or nil to allocate self-contained 1x1 fallback textures owned by the returned material.
func NewHookedPBRMaterial(cx *core.Scope, dev *gpu.Device, defaults *MaterialDefaults, opts HookedPBRMaterialOptions) (*HookedPBRMaterial, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, &PBRHookError{Label: opts.Label, Message: "owning scope is disposed"}
	}
	if err := opts.Material.Validate(); err != nil {
		return nil, err
	}
	if defaults != nil && !defaults.Valid() {
		return nil, &PBRHookError{Label: opts.Label, Message: "material defaults are not valid"}
	}
	if (opts.ClusteredLights || opts.ClusteredFallback) && opts.LightLayout == nil {
		return nil, &PBRHookError{Label: opts.Label, Message: "ClusteredLights / ClusteredFallback requires LightLayout"}
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	cOpts := opts.compileOptions()
	cOpts.SkipSRGBEncode = colorFmt.IsSRGB()
	compiled, err := CompileHookedPBRShaders(opts.Hooks, cOpts)
	if err != nil {
		return nil, err
	}
	if (compiled.ParamsLayout.StorageBufferNum > 0 || opts.ClusteredLights) && !dev.Features().StorageBuffers {
		return nil, &PBRHookError{
			Label:   opts.Label,
			Message: "ParamStorageBuffer / ClusteredLights requires gpu.Features.StorageBuffers, which this device does not support",
			Err:     gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: StorageBuffers feature unsupported"},
		}
	}

	fwdMod, err := compileHookedWGSL(opts.Label, "", compiled.WGSL, compiled.fwdRanges)
	if err != nil {
		return nil, err
	}
	shadowMod, err := compileHookedWGSL(opts.Label, "shadow", compiled.ShadowWGSL, compiled.shadowRanges)
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.pbr_hook"
	}

	minAlign := max(uint32(256), dev.Limits().MinUniformBufferAlignment)
	m := &HookedPBRMaterial{
		label:        label,
		scope:        cx,
		baseScope:    ownedChildScope(cx),
		retained:     opts.Retained,
		material:     opts.Material,
		sheen:        opts.Sheen,
		hooks:        opts.Hooks.Clone(),
		compileOpts:  cOpts,
		compiled:     compiled,
		params:       opts.Hooks.Clone().Params,
		byName:       make(map[string]int, len(opts.Hooks.Params)),
		vertexColors: opts.VertexColors,
		defaults:     defaults,
		pbrData:      make([]byte, compiled.PBRUniformSize),
		modelMatrix:  math3d.Mat4Identity(),
		normalMatrix: math3d.Mat4Identity(),
		texSlots:     make(map[string]int, compiled.ParamsLayout.TextureNum),
		storageSlots: make(map[string]int, compiled.ParamsLayout.StorageBufferNum),
		pbrRing: hookedPBRUniformRing{
			label:      hookedPBRLabel(label, "pbr-uniforms"),
			stride:     uint32(alignUp(compiled.PBRUniformSize, int(minAlign))),
			cap:        hookedPBRInitialRingSlots,
			pinnedSlot: -1,
		},
		shadowRing: hookedPBRUniformRing{
			label:      hookedPBRLabel(label, "shadow-casters"),
			stride:     uint32(alignUp(hookedPBRShadowCasterSize, int(minAlign))),
			cap:        hookedPBRInitialRingSlots,
			pinnedSlot: -1,
		},
	}
	for i, p := range m.params {
		m.byName[p.Name] = i
	}
	if compiled.ParamsLayout.HasUniforms {
		m.customData = make([]byte, compiled.ParamsLayout.UniformSize)
		m.customRing = hookedPBRUniformRing{
			label:      hookedPBRLabel(label, "params"),
			stride:     uint32(alignUp(compiled.ParamsLayout.UniformSize, int(minAlign))),
			cap:        hookedPBRInitialRingSlots,
			pinnedSlot: -1,
		}
	}

	fail := func(err error) (*HookedPBRMaterial, error) {
		_ = m.Close()
		return nil, err
	}

	m.encodePBRUniformBytes()

	var initErr error
	resScope := m.baseScope
	runInScope(resScope, func() {
		if m.defaults == nil {
			m.ownDefaults, initErr = NewMaterialDefaults(resScope, dev, MaterialDefaultsOptions{
				Label:    hookedPBRLabel(label, "defaults"),
				Retained: opts.Retained,
			})
			if initErr != nil {
				return
			}
			m.defaults = m.ownDefaults
		}

		if opts.EnableSSAO {
			m.ssaoFallback, initErr = UploadTexturePixels(resScope, dev, PixelBuffer{
				Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm,
				Pixels: []byte{255, 255, 255, 255},
			}, TextureUpload{Label: hookedPBRLabel(label, "ssao-fallback"), Retained: opts.Retained})
			if initErr != nil {
				return
			}
			setGPUResourceOwner(m.ssaoFallback.trackID, hookedPBRResourceOwner)
			ssaoSampOpts := SamplerLinearClamp()
			ssaoSampOpts.Label = hookedPBRLabel(label, "ssao-sampler")
			ssaoSampOpts.Retained = opts.Retained
			m.ssaoSampler, initErr = NewGPUSampler(resScope, dev, ssaoSampOpts)
			if initErr != nil {
				return
			}
			m.ssaoTex = m.ssaoFallback
		}

		if opts.InlineIBL {
			m.iblFallback, initErr = dev.CreateTexture(resScope, gpu.TextureDesc{
				Label:     hookedPBRLabel(label, "ibl-fallback"),
				Dimension: gpu.DimCube,
				Width:     1,
				Height:    1,
				Layers:    6,
				MipLevels: 1,
				Format:    gpu.FormatRGBA8Unorm,
				Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
				Retained:  opts.Retained,
			})
			if initErr != nil {
				return
			}
			zeros := [4]byte{0, 0, 0, 255}
			for face := range uint32(6) {
				dev.WriteTextureMip(m.iblFallback, 0, face, zeros[:], 4)
			}
			m.iblTrackID = trackGPUResource(resScope, GPUResource{
				Label:  hookedPBRLabel(label, "ibl-fallback"),
				Kind:   GPUResourceTexture,
				Bytes:  24,
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  hookedPBRResourceOwner,
			})
			m.iblSampler, initErr = dev.CreateSampler(resScope, gpu.SamplerDesc{
				Label:        hookedPBRLabel(label, "ibl-sampler"),
				MinFilter:    gpu.FilterLinear,
				MagFilter:    gpu.FilterLinear,
				MipmapFilter: gpu.FilterLinear,
				AddressU:     gpu.AddressClampToEdge,
				AddressV:     gpu.AddressClampToEdge,
				AddressW:     gpu.AddressClampToEdge,
				Retained:     opts.Retained,
			})
			if initErr != nil {
				return
			}
			m.inlineIBLCube = m.iblFallback
		}

		if compiled.ParamsLayout.TextureNum > 0 {
			m.fallbackTex = make([]*GPUTexture, compiled.ParamsLayout.TextureNum)
			m.boundTex = make([]*GPUTexture, compiled.ParamsLayout.TextureNum)
			m.boundSamp = make([]*GPUSampler, compiled.ParamsLayout.TextureNum)
			sampOpts := SamplerLinearRepeat()
			sampOpts.Label = hookedPBRLabel(label, "default-sampler")
			sampOpts.Retained = opts.Retained
			m.defaultSamp, initErr = NewGPUSampler(resScope, dev, sampOpts)
			if initErr != nil {
				return
			}
		}

		if compiled.ParamsLayout.StorageBufferNum > 0 {
			m.boundStorage = make([]*gpu.Buffer, compiled.ParamsLayout.StorageBufferNum)
			m.fallbackStorage, initErr = dev.CreateBuffer(resScope, gpu.BufferDesc{
				Label:    hookedPBRLabel(label, "fallback-storage"),
				Size:     customFallbackStorageSize,
				Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
				Data:     make([]byte, customFallbackStorageSize),
				Retained: opts.Retained,
			})
			if initErr != nil {
				return
			}
			m.storageTrackID = trackGPUResource(resScope, GPUResource{
				Label: hookedPBRLabel(label, "fallback-storage"),
				Kind:  GPUResourceBuffer,
				Bytes: m.fallbackStorage.Size(),
				Owner: hookedPBRResourceOwner,
			})
		}

		texSlot := 0
		storageSlot := 0
		for i, p := range m.params {
			if p.Kind.IsUniform() {
				if initErr = m.applyDefaultCustomUniform(i, p); initErr != nil {
					return
				}
				continue
			}
			switch p.Kind {
			case ParamTexture:
				var fbColor [4]byte
				fbColor, initErr = parseFallbackTexel(label, p)
				if initErr != nil {
					initErr = wrapHookParamErr(label, initErr)
					return
				}
				var fb *GPUTexture
				fb, initErr = UploadTexturePixels(resScope, dev, PixelBuffer{
					Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: fbColor[:],
				}, TextureUpload{
					Label:    hookedPBRLabel(label, "fallback-"+p.Name),
					Retained: opts.Retained,
				})
				if initErr != nil {
					return
				}
				setGPUResourceOwner(fb.trackID, hookedPBRResourceOwner)
				m.texSlots[p.Name] = texSlot
				m.fallbackTex[texSlot] = fb
				m.boundTex[texSlot] = fb
				m.boundSamp[texSlot] = m.defaultSamp
				texSlot++
			case ParamStorageBuffer:
				m.storageSlots[p.Name] = storageSlot
				m.boundStorage[storageSlot] = m.fallbackStorage
				storageSlot++
			}
		}

		// Allocate dynamic-offset uniform rings.
		if initErr = m.allocRing(dev, &m.pbrRing, m.pbrData); initErr != nil {
			return
		}
		if compiled.ParamsLayout.HasUniforms {
			if initErr = m.allocRing(dev, &m.customRing, m.customData); initErr != nil {
				return
			}
		}
		if initErr = m.allocRing(dev, &m.shadowRing, nil); initErr != nil {
			return
		}

		// Bind group layouts.
		var group0Layout *gpu.BindGroupLayout
		if opts.CameraLayout != nil {
			if !opts.CameraLayout.Valid() {
				initErr = &PBRHookError{Label: label, Message: "CameraLayout is not valid"}
				return
			}
			group0Layout = opts.CameraLayout
		} else {
			m.ownGroup0Layout, initErr = dev.CreateBindGroupLayoutDesc(resScope, gpu.BindGroupLayoutDesc{
				Label: hookedPBRLabel(label, "camera-layout"),
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:    0,
					Visibility: gpu.StageVertex | gpu.StageFragment,
					Type:       gpu.BindingUniform,
				}},
				Retained: opts.Retained,
			})
			if initErr != nil {
				return
			}
			group0Layout = m.ownGroup0Layout
		}

		m.matLayout, initErr = dev.CreateBindGroupLayoutDesc(resScope, gpu.BindGroupLayoutDesc{
			Label:    hookedPBRLabel(label, "material-layout"),
			Entries:  hookedPBRGroup1LayoutEntries(compiled, cOpts),
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}

		m.shadowCasterLayout, initErr = dev.CreateBindGroupLayoutDesc(resScope, gpu.BindGroupLayoutDesc{
			Label: hookedPBRLabel(label, "shadow-caster-layout"),
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex | gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}
		runInScope(m.shadowRing.scope, func() {
			m.shadowCasterBG, initErr = dev.CreateBindGroupDesc(m.shadowRing.scope, gpu.BindGroupDesc{
				Label:  hookedPBRLabel(label, "shadow-caster-bg"),
				Layout: m.shadowCasterLayout,
				Entries: []gpu.BindGroupEntry{{
					Binding: 0,
					Buffer:  m.shadowRing.buf,
					Size:    hookedPBRShadowCasterSize,
				}},
			})
		})
		if initErr != nil {
			return
		}

		if initErr = m.selectBindGroup(dev); initErr != nil {
			return
		}

		// Assemble forward pipeline layouts.
		layouts := []*gpu.BindGroupLayout{group0Layout, m.matLayout}
		maxGroup := 1
		for _, g := range []int{
			compiled.LightGroup, compiled.ShadowGroup, compiled.CSMGroup,
			compiled.SpotShadowGroup, compiled.SpotShadowAtlasGroup, compiled.PointShadowGroup,
			compiled.IBLGroup, compiled.ProbeIBLGroup, compiled.FogGroup, compiled.DrawGroup,
		} {
			if g > maxGroup {
				maxGroup = g
			}
		}
		for slot := 2; slot <= maxGroup; slot++ {
			var ext *gpu.BindGroupLayout
			switch slot {
			case compiled.LightGroup:
				ext = opts.LightLayout
			case compiled.ShadowGroup:
				ext = opts.ShadowLayout
			case compiled.CSMGroup:
				ext = opts.CSMLayout
			case compiled.SpotShadowGroup:
				ext = opts.SpotShadowLayout
			case compiled.SpotShadowAtlasGroup:
				ext = opts.SpotShadowAtlasLayout
			case compiled.PointShadowGroup:
				ext = opts.PointShadowLayout
			case compiled.IBLGroup:
				ext = opts.IBLLayout
			case compiled.ProbeIBLGroup:
				ext = opts.ProbeIBLLayout
			case compiled.FogGroup:
				ext = opts.FogLayout
			case compiled.DrawGroup:
				ext = opts.DrawLayout
			}
			if ext == nil || !ext.Valid() {
				initErr = &PBRHookError{Label: label, Message: fmt.Sprintf("bind group %d layout is not valid", slot)}
				return
			}
			layouts = append(layouts, ext)
		}

		vLayout := MeshVertexLayout()
		if opts.VertexColors {
			vLayout = ColoredVertexLayout()
		}
		target := gpu.ColorTargetState{Format: colorFmt, WriteMask: gpu.ColorWriteAll}
		if opts.Material.AlphaMode == AlphaBlend {
			target.Blend = gpu.BlendAlpha()
		}
		cull := gpu.CullBack
		if opts.Material.DoubleSided {
			cull = gpu.CullNone
		}
		fwdDesc := gpu.PipelineDesc{
			Label:         hookedPBRLabel(label, "forward"),
			Vertex:        gpu.ShaderStage{Module: fwdMod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: fwdMod, EntryPoint: "fs_main"},
			Layouts:       layouts,
			VertexBuffers: []gpu.VertexBufferLayout{vLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   ClampSampleCount(dev, opts.SampleCount),
			Retained:      opts.Retained,
		}
		if opts.DepthFormat != gpu.FormatUndefined {
			fwdDesc.DepthStencil = DepthStencilState(opts.DepthFormat, opts.Material.AlphaMode != AlphaBlend, opts.ReversedZ)
		}
		m.pipeline, initErr = dev.CreatePipeline(resScope, fwdDesc)
		if initErr != nil {
			initErr = &PBRHookError{Label: label, Message: "create forward pipeline failed", Err: initErr}
			return
		}
		m.pipelineTrackID = trackGPUPipeline(resScope, fwdDesc.Label, hookedPBRResourceOwner)

		// Shadow caster pipeline.
		shadowDepthFmt := opts.ShadowDepthFormat
		if shadowDepthFmt == gpu.FormatUndefined {
			shadowDepthFmt = gpu.FormatDepth32Float
		}
		shadowCull := opts.ShadowCullMode
		if shadowCull == gpu.CullNone && !opts.Material.DoubleSided {
			shadowCull = gpu.CullBack
		}
		biasConst := opts.ShadowDepthBias
		biasSlope := opts.ShadowDepthBiasSlopeScale
		if biasConst == 0 && biasSlope == 0 {
			biasConst = 2
			biasSlope = 2.0
		}
		shadowDesc := gpu.PipelineDesc{
			Label:         hookedPBRLabel(label, "shadow"),
			Vertex:        gpu.ShaderStage{Module: shadowMod, EntryPoint: "vs_shadow"},
			Layouts:       []*gpu.BindGroupLayout{m.shadowCasterLayout, m.matLayout},
			VertexBuffers: []gpu.VertexBufferLayout{vLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: shadowCull},
			DepthStencil: &gpu.DepthStencilState{
				Format:              shadowDepthFmt,
				DepthWrite:          true,
				DepthCompare:        gpu.CompareLess,
				DepthBias:           biasConst,
				DepthBiasSlopeScale: biasSlope,
			},
			SampleCount: 1,
			Retained:    opts.Retained,
		}
		if opts.Hooks.ShadowAlphaTest {
			shadowDesc.Fragment = gpu.ShaderStage{Module: shadowMod, EntryPoint: "fs_shadow"}
		}
		m.shadowPipeline, initErr = dev.CreatePipeline(resScope, shadowDesc)
		if initErr != nil {
			initErr = &PBRHookError{Label: label, Stage: "shadow", Message: "create shadow caster pipeline failed", Err: initErr}
			return
		}
		m.shadowPipeTrackID = trackGPUPipeline(resScope, shadowDesc.Label, hookedPBRResourceOwner)
	})
	if initErr != nil {
		return fail(initErr)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = m.Close()
			})
		})
	}

	m.pbrDirty = false
	m.customDirty = false
	m.bindGroupDirty = false
	return m, nil
}

// --- Built-in PBR and Scene Setters ---

// SetMaterial updates the built-in glTF 2.0 metallic-roughness PBR parameters and textures. Texture changes retire old bind groups safely until [HookedPBRMaterial.BeginFrame] or [HookedPBRMaterial.Close]. Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetMaterial(mat Material) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if err := mat.Validate(); err != nil {
		return err
	}
	if !sameMaterialBindings(m.material, mat) {
		m.bindGroupDirty = true
	}
	m.material = mat
	m.encodePBRUniformBytes()
	m.pbrDirty = true
	return nil
}

// SetModelMatrix sets the inline object-to-world model matrix and derives the normal matrix automatically via [math3d.NormalMatrix]. Non-finite matrices are ignored. Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetModelMatrix(model math3d.Mat4) {
	if m == nil || m.closed {
		return
	}
	for _, v := range model {
		if !finite(v) {
			return
		}
	}
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	if m.modelMatrix != model || m.normalMatrix != nm4 {
		m.modelMatrix = model
		m.normalMatrix = nm4
		m.encodePBRUniformBytes()
		m.pbrDirty = true
	}
}

// SetTime sets the animation time exposed as the read-only `time` variable in both VertexHook and SurfaceHook (and in shadow caster draws). Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetTime(t float32) {
	if m == nil || m.closed || !finite(t) {
		return
	}
	if m.timeVal != t {
		m.timeVal = t
		m.encodePBRUniformBytes()
		m.pbrDirty = true
	}
}

// SetFog updates the inline [Fog] parameters when the material was created with [HookedPBRMaterialOptions].InlineFog. Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetFog(f Fog) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if m.compiled.InlineFogOff < 0 {
		return &PBRHookError{Label: m.label, Message: "SetFog requires HookedPBRMaterialOptions.InlineFog"}
	}
	if err := f.Validate(); err != nil {
		return err
	}
	m.inlineFog = f
	m.encodePBRUniformBytes()
	m.pbrDirty = true
	return nil
}

// SetSSAOTexture binds a screen-space ambient occlusion texture (sampled in R) and strength in [0, 1] when created with [HookedPBRMaterialOptions].EnableSSAO. Passing nil disables SSAO sampling and resets to the 1x1 white fallback. Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetSSAOTexture(tex *GPUTexture, strength float32) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if !m.compileOpts.EnableSSAO {
		return &PBRHookError{Label: m.label, Message: "SetSSAOTexture requires HookedPBRMaterialOptions.EnableSSAO"}
	}
	if !finite(strength) || strength < 0 || strength > 1 {
		return &PBRHookError{Label: m.label, Message: fmt.Sprintf("SSAO strength %v must be finite in [0, 1]", strength)}
	}
	if tex != nil && !tex.Valid() {
		return &PBRHookError{Label: m.label, Message: "SSAO texture is not valid", Err: ErrInvalidTexture}
	}
	target := tex
	enabled := true
	if target == nil {
		target = m.ssaoFallback
		enabled = false
	}
	if m.ssaoTex != target {
		m.ssaoTex = target
		m.bindGroupDirty = true
	}
	if m.ssaoEnabled != enabled || m.ssaoStrength != strength {
		m.ssaoEnabled = enabled
		m.ssaoStrength = strength
		m.encodePBRUniformBytes()
		m.pbrDirty = true
	}
	return nil
}

// SetIBL updates the inline L2 spherical-harmonic irradiance, prefiltered cubemap, and intensity when created with [HookedPBRMaterialOptions].InlineIBL. Passing a nil prefilter binds the 1x1 black fallback cubemap (zero specular IBL) while keeping diffuse SH irradiance active at the given intensity. Call [HookedPBRMaterial.Sync] before drawing.
func (m *HookedPBRMaterial) SetIBL(sh IrradianceSH, prefilter *GPUCubemap, intensity float32) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if !m.compileOpts.InlineIBL {
		return &PBRHookError{Label: m.label, Message: "SetIBL requires HookedPBRMaterialOptions.InlineIBL"}
	}
	if !finite(intensity) || intensity < 0 {
		return &PBRHookError{Label: m.label, Message: fmt.Sprintf("IBL intensity %v must be finite and >= 0", intensity)}
	}
	var cubeTex *gpu.Texture
	var maxLOD float32
	if prefilter != nil {
		if !prefilter.Valid() {
			return &PBRHookError{Label: m.label, Message: "IBL prefilter cubemap is not valid"}
		}
		cubeTex = prefilter.Texture()
		if mips := prefilter.MipLevels(); mips > 1 {
			maxLOD = float32(mips - 1)
		}
	} else {
		cubeTex = m.iblFallback
	}
	u := IBLUniform{
		SH:        sh,
		Intensity: intensity,
		MaxLOD:    maxLOD,
	}
	if err := u.Validate(); err != nil {
		return &PBRHookError{Label: m.label, Message: "invalid IBL uniform", Err: err}
	}
	if m.inlineIBLCube != cubeTex {
		m.inlineIBLCube = cubeTex
		m.bindGroupDirty = true
	}
	m.inlineIBL = u
	m.inlineIBLValid = true
	m.encodePBRUniformBytes()
	m.pbrDirty = true
	return nil
}

// SetSheen updates the material's KHR_materials_sheen lobe (color and roughness) and marks the PBR uniform block dirty.
func (m *HookedPBRMaterial) SetSheen(s SheenFeature) {
	if m == nil || m.closed {
		return
	}
	m.sheen = s
	m.encodePBRUniformBytes()
	m.pbrDirty = true
}

// --- Typed Custom Parameter Setters ---

func (m *HookedPBRMaterial) lookupParam(name string, want ShaderParamKind) (ShaderParamDesc, CustomParamLayout, error) {
	if m == nil || m.closed {
		return ShaderParamDesc{}, CustomParamLayout{}, &PBRHookError{Message: "material is nil or closed"}
	}
	idx, ok := m.byName[name]
	if !ok {
		return ShaderParamDesc{}, CustomParamLayout{}, &PBRHookError{Label: m.label, Param: name, Message: "unknown parameter"}
	}
	p := m.params[idx]
	if p.Kind != want {
		return ShaderParamDesc{}, CustomParamLayout{}, &PBRHookError{
			Label:   m.label,
			Param:   name,
			Message: fmt.Sprintf("parameter has kind %s, cannot set as %s", p.Kind, want),
		}
	}
	return p, m.compiled.ParamsLayout.Params[idx], nil
}

func (m *HookedPBRMaterial) putCustomFloat32At(offset int, v float32) {
	bits := math.Float32bits(v)
	if binary.LittleEndian.Uint32(m.customData[offset:]) != bits {
		binary.LittleEndian.PutUint32(m.customData[offset:], bits)
		m.customDirty = true
	}
}

// SetFloat sets a declared [ParamFloat] custom hook parameter.
func (m *HookedPBRMaterial) SetFloat(name string, v float32) error {
	p, pl, err := m.lookupParam(name, ParamFloat)
	if err != nil {
		return err
	}
	if err := checkFiniteRange(m.label, p, float64(v)); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	m.putCustomFloat32At(pl.Offset, v)
	return nil
}

// SetVec2 sets a declared [ParamVec2] custom hook parameter.
func (m *HookedPBRMaterial) SetVec2(name string, v math3d.Vec2) error {
	p, pl, err := m.lookupParam(name, ParamVec2)
	if err != nil {
		return err
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y)); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	m.putCustomFloat32At(pl.Offset, v.X)
	m.putCustomFloat32At(pl.Offset+4, v.Y)
	return nil
}

// SetVec3 sets a declared [ParamVec3] custom hook parameter.
func (m *HookedPBRMaterial) SetVec3(name string, v math3d.Vec3) error {
	p, pl, err := m.lookupParam(name, ParamVec3)
	if err != nil {
		return err
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y), float64(v.Z)); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	m.putCustomFloat32At(pl.Offset, v.X)
	m.putCustomFloat32At(pl.Offset+4, v.Y)
	m.putCustomFloat32At(pl.Offset+8, v.Z)
	return nil
}

// SetVec4 sets a declared [ParamVec4] or [ParamColor] custom hook parameter.
func (m *HookedPBRMaterial) SetVec4(name string, v math3d.Vec4) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	idx, ok := m.byName[name]
	if !ok {
		return &PBRHookError{Label: m.label, Param: name, Message: "unknown parameter"}
	}
	p := m.params[idx]
	if p.Kind != ParamVec4 && p.Kind != ParamColor {
		return &PBRHookError{Label: m.label, Param: name, Message: fmt.Sprintf("parameter has kind %s, cannot set as vec4", p.Kind)}
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y), float64(v.Z), float64(v.W)); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	pl := m.compiled.ParamsLayout.Params[idx]
	m.putCustomFloat32At(pl.Offset, v.X)
	m.putCustomFloat32At(pl.Offset+4, v.Y)
	m.putCustomFloat32At(pl.Offset+8, v.Z)
	m.putCustomFloat32At(pl.Offset+12, v.W)
	return nil
}

// SetColor sets a declared [ParamColor] custom hook parameter from an sRGB [core.Color].
func (m *HookedPBRMaterial) SetColor(name string, c core.Color) error {
	_, pl, err := m.lookupParam(name, ParamColor)
	if err != nil {
		return err
	}
	rgba := colorToVec4(c)
	m.putCustomFloat32At(pl.Offset, rgba.X)
	m.putCustomFloat32At(pl.Offset+4, rgba.Y)
	m.putCustomFloat32At(pl.Offset+8, rgba.Z)
	m.putCustomFloat32At(pl.Offset+12, rgba.W)
	return nil
}

// SetInt sets a declared [ParamInt] custom hook parameter.
func (m *HookedPBRMaterial) SetInt(name string, v int32) error {
	p, pl, err := m.lookupParam(name, ParamInt)
	if err != nil {
		return err
	}
	if err := checkFiniteRange(m.label, p, float64(v)); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	u := uint32(v)
	if binary.LittleEndian.Uint32(m.customData[pl.Offset:]) != u {
		binary.LittleEndian.PutUint32(m.customData[pl.Offset:], u)
		m.customDirty = true
	}
	return nil
}

// SetBool sets a declared [ParamBool] custom hook parameter.
func (m *HookedPBRMaterial) SetBool(name string, v bool) error {
	_, pl, err := m.lookupParam(name, ParamBool)
	if err != nil {
		return err
	}
	var u uint32
	if v {
		u = 1
	}
	if binary.LittleEndian.Uint32(m.customData[pl.Offset:]) != u {
		binary.LittleEndian.PutUint32(m.customData[pl.Offset:], u)
		m.customDirty = true
	}
	return nil
}

// SetMat3 sets a declared [ParamMat3] custom hook parameter using WGSL/std140 16-byte column padding (48 bytes).
func (m *HookedPBRMaterial) SetMat3(name string, v math3d.Mat3) error {
	p, pl, err := m.lookupParam(name, ParamMat3)
	if err != nil {
		return err
	}
	if err := checkMatFinite(m.label, p, v[:]); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	if encodeMat3Std140(m.customData[pl.Offset:pl.Offset+48], v) {
		m.customDirty = true
	}
	return nil
}

// SetMat4 sets a declared [ParamMat4] custom hook parameter using WGSL/std140 column-major layout (64 bytes).
func (m *HookedPBRMaterial) SetMat4(name string, v math3d.Mat4) error {
	p, pl, err := m.lookupParam(name, ParamMat4)
	if err != nil {
		return err
	}
	if err := checkMatFinite(m.label, p, v[:]); err != nil {
		return wrapHookParamErr(m.label, err)
	}
	if encodeMat4Std140(m.customData[pl.Offset:pl.Offset+64], v) {
		m.customDirty = true
	}
	return nil
}

// SetTexture binds tex and samp to a declared [ParamTexture] custom hook parameter. Passing nil tex resets to its 1x1 fallback; nil samp uses the default linear-repeat sampler.
func (m *HookedPBRMaterial) SetTexture(name string, tex *GPUTexture, samp *GPUSampler) error {
	_, _, err := m.lookupParam(name, ParamTexture)
	if err != nil {
		return err
	}
	if tex != nil && !tex.Valid() {
		return &PBRHookError{Label: m.label, Param: name, Message: "texture is not valid", Err: ErrInvalidTexture}
	}
	if samp != nil && !samp.Valid() {
		return &PBRHookError{Label: m.label, Param: name, Message: "sampler is not valid", Err: ErrInvalidSampler}
	}
	slot := m.texSlots[name]
	targetTex := tex
	if targetTex == nil {
		targetTex = m.fallbackTex[slot]
	}
	targetSamp := samp
	if targetSamp == nil {
		targetSamp = m.defaultSamp
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

// SetStorageBuffer binds a read-only storage [*gpu.Buffer] to a declared [ParamStorageBuffer] custom hook parameter. Passing nil resets to the minimal zero-filled fallback buffer.
func (m *HookedPBRMaterial) SetStorageBuffer(name string, buf *gpu.Buffer) error {
	_, _, err := m.lookupParam(name, ParamStorageBuffer)
	if err != nil {
		return err
	}
	if buf != nil {
		if !buf.Valid() {
			return &PBRHookError{Label: m.label, Param: name, Message: "storage buffer is not valid"}
		}
		if buf.Usage()&gpu.UsageStorage == 0 {
			return &PBRHookError{Label: m.label, Param: name, Message: "storage buffer must be created with gpu.UsageStorage"}
		}
		if buf.Size() == 0 {
			return &PBRHookError{Label: m.label, Param: name, Message: "storage buffer size must be positive"}
		}
	}
	slot := m.storageSlots[name]
	target := buf
	if target == nil {
		target = m.fallbackStorage
	}
	if m.boundStorage[slot] != target {
		m.boundStorage[slot] = target
		m.bindGroupDirty = true
	}
	return nil
}

// ApplyMap validates and applies a batch of named custom hook parameters atomically in sorted key order.
func (m *HookedPBRMaterial) ApplyMap(values map[string]any) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	type pendingOp struct {
		idx  int
		kind ShaderParamKind
		f4   [4]float32
		m3   math3d.Mat3
		m4   math3d.Mat4
		i32  int32
		b    bool
		tex  *GPUTexture
		buf  *gpu.Buffer
	}
	ops := make([]pendingOp, 0, len(keys))
	for _, k := range keys {
		idx, ok := m.byName[k]
		if !ok {
			return &PBRHookError{Label: m.label, Param: k, Message: "unknown parameter"}
		}
		p := m.params[idx]
		val := values[k]
		op := pendingOp{idx: idx, kind: p.Kind}
		switch p.Kind {
		case ParamFloat:
			f, err := coerceFloat32(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.f4[0] = f
		case ParamVec2:
			v, err := coerceVec2(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.f4[0], op.f4[1] = v.X, v.Y
		case ParamVec3:
			v, err := coerceVec3(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.f4[0], op.f4[1], op.f4[2] = v.X, v.Y, v.Z
		case ParamVec4:
			v, err := coerceVec4(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.f4[0], op.f4[1], op.f4[2], op.f4[3] = v.X, v.Y, v.Z, v.W
		case ParamColor:
			v, err := coerceColor(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.f4[0], op.f4[1], op.f4[2], op.f4[3] = v.X, v.Y, v.Z, v.W
		case ParamInt:
			iv, err := coerceInt32(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.i32 = iv
		case ParamBool:
			bv, ok := val.(bool)
			if !ok {
				return &PBRHookError{Label: m.label, Param: p.Name, Message: fmt.Sprintf("expected bool, got %T", val)}
			}
			op.b = bv
		case ParamMat3:
			mv, err := coerceMat3(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.m3 = mv
		case ParamMat4:
			mv, err := coerceMat4(m.label, p, val)
			if err != nil {
				return wrapHookParamErr(m.label, err)
			}
			op.m4 = mv
		case ParamTexture:
			if val != nil {
				tex, ok := val.(*GPUTexture)
				if !ok {
					return &PBRHookError{Label: m.label, Param: p.Name, Message: fmt.Sprintf("expected *GPUTexture or nil, got %T", val)}
				}
				if tex != nil && !tex.Valid() {
					return &PBRHookError{Label: m.label, Param: p.Name, Message: "texture is not valid", Err: ErrInvalidTexture}
				}
				op.tex = tex
			}
		case ParamStorageBuffer:
			if val != nil {
				buf, ok := val.(*gpu.Buffer)
				if !ok {
					return &PBRHookError{Label: m.label, Param: p.Name, Message: fmt.Sprintf("expected *gpu.Buffer or nil, got %T", val)}
				}
				if buf != nil {
					if !buf.Valid() {
						return &PBRHookError{Label: m.label, Param: p.Name, Message: "storage buffer is not valid"}
					}
					if buf.Usage()&gpu.UsageStorage == 0 {
						return &PBRHookError{Label: m.label, Param: p.Name, Message: "storage buffer must be created with gpu.UsageStorage"}
					}
					if buf.Size() == 0 {
						return &PBRHookError{Label: m.label, Param: p.Name, Message: "storage buffer size must be positive"}
					}
				}
				op.buf = buf
			}
		}
		ops = append(ops, op)
	}

	for _, op := range ops {
		pl := m.compiled.ParamsLayout.Params[op.idx]
		switch op.kind {
		case ParamFloat:
			m.putCustomFloat32At(pl.Offset, op.f4[0])
		case ParamVec2:
			m.putCustomFloat32At(pl.Offset, op.f4[0])
			m.putCustomFloat32At(pl.Offset+4, op.f4[1])
		case ParamVec3:
			m.putCustomFloat32At(pl.Offset, op.f4[0])
			m.putCustomFloat32At(pl.Offset+4, op.f4[1])
			m.putCustomFloat32At(pl.Offset+8, op.f4[2])
		case ParamVec4, ParamColor:
			m.putCustomFloat32At(pl.Offset, op.f4[0])
			m.putCustomFloat32At(pl.Offset+4, op.f4[1])
			m.putCustomFloat32At(pl.Offset+8, op.f4[2])
			m.putCustomFloat32At(pl.Offset+12, op.f4[3])
		case ParamInt:
			u := uint32(op.i32)
			if binary.LittleEndian.Uint32(m.customData[pl.Offset:]) != u {
				binary.LittleEndian.PutUint32(m.customData[pl.Offset:], u)
				m.customDirty = true
			}
		case ParamBool:
			var u uint32
			if op.b {
				u = 1
			}
			if binary.LittleEndian.Uint32(m.customData[pl.Offset:]) != u {
				binary.LittleEndian.PutUint32(m.customData[pl.Offset:], u)
				m.customDirty = true
			}
		case ParamMat3:
			if encodeMat3Std140(m.customData[pl.Offset:pl.Offset+48], op.m3) {
				m.customDirty = true
			}
		case ParamMat4:
			if encodeMat4Std140(m.customData[pl.Offset:pl.Offset+64], op.m4) {
				m.customDirty = true
			}
		case ParamTexture:
			slot := m.texSlots[pl.Name]
			targetTex := op.tex
			if targetTex == nil {
				targetTex = m.fallbackTex[slot]
			}
			if m.boundTex[slot] != targetTex || m.boundSamp[slot] != m.defaultSamp {
				m.boundTex[slot] = targetTex
				m.boundSamp[slot] = m.defaultSamp
				m.bindGroupDirty = true
			}
		case ParamStorageBuffer:
			slot := m.storageSlots[pl.Name]
			target := op.buf
			if target == nil {
				target = m.fallbackStorage
			}
			if m.boundStorage[slot] != target {
				m.boundStorage[slot] = target
				m.bindGroupDirty = true
			}
		}
	}
	return nil
}

// --- Frame Lifecycle, Sync, Draw, and Shadow Casting ---

// BeginFrame resets the dynamic-offset uniform ring cursors and releases GPU buffers and bind groups retired in previous frames so commands recorded in an earlier encoder never reference closed objects.
func (m *HookedPBRMaterial) BeginFrame() {
	if m == nil || m.closed {
		return
	}
	m.flushRetired()
	m.frameStarted = true
	m.pbrRing.resetNext = true
	m.pbrRing.pinnedSlot = -1
	m.customRing.resetNext = true
	m.customRing.pinnedSlot = -1
	m.shadowRing.resetNext = true
	m.shadowRing.pinnedSlot = -1
}

func pinRingSlot(r *hookedPBRUniformRing) {
	if r.resetNext && r.pinnedSlot < 0 {
		r.pinnedSlot = int(r.slot)
	}
}

// Sync uploads any dirty built-in PBR or custom parameter uniform bytes into the next dynamic-offset ring slot and switches the @group(1) bind group if texture or storage-buffer bindings changed.
func (m *HookedPBRMaterial) Sync(dev *gpu.Device) error {
	if m == nil || m.closed {
		return &PBRHookError{Message: "material is nil or closed"}
	}
	if !m.pbrDirty && !m.customDirty && !m.bindGroupDirty {
		return nil
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !m.Valid() {
		return &PBRHookError{Label: m.label, Message: "material resources are not valid"}
	}

	if m.pbrDirty {
		grew, err := m.writeRingSlot(dev, &m.pbrRing, m.pbrData)
		if err != nil {
			return err
		}
		if grew {
			m.retireAllCachedBindGroups()
			m.bindGroupDirty = true
		}
		m.pbrDirty = false
	}
	if m.customDirty && m.compiled.ParamsLayout.HasUniforms {
		grew, err := m.writeRingSlot(dev, &m.customRing, m.customData)
		if err != nil {
			return err
		}
		if grew {
			m.retireAllCachedBindGroups()
			m.bindGroupDirty = true
		}
		m.customDirty = false
	}
	if m.bindGroupDirty {
		if err := m.selectBindGroup(dev); err != nil {
			return err
		}
		m.bindGroupDirty = false
	}
	return nil
}

// Update is an alias for [HookedPBRMaterial.Sync].
func (m *HookedPBRMaterial) Update(dev *gpu.Device) error {
	return m.Sync(dev)
}

func (m *HookedPBRMaterial) group1DynamicOffsets() []uint32 {
	m.dynOffsets[0] = m.pbrRing.slot * m.pbrRing.stride
	if m.compiled.ParamsLayout.HasUniforms {
		m.dynOffsets[1] = m.customRing.slot * m.customRing.stride
		return m.dynOffsets[:2]
	}
	return m.dynOffsets[:1]
}

// Bind sets the forward hooked PBR pipeline and binds @group(1) with its active dynamic uniform offset(s) on pass. The caller binds @group(0) (camera) and any configured external groups at [HookedPBRMaterial.LightGroup], [HookedPBRMaterial.ShadowGroup], etc.
func (m *HookedPBRMaterial) Bind(pass *gpu.RenderPass) {
	if pass == nil || !m.Valid() {
		return
	}
	pinRingSlot(&m.pbrRing)
	if m.compiled.ParamsLayout.HasUniforms {
		pinRingSlot(&m.customRing)
	}
	pass.SetPipeline(m.pipeline)
	pass.SetBindGroup(MaterialGroup, m.bindGroup, m.group1DynamicOffsets()...)
}

// Draw binds m on pass and draws mesh. It records nothing when m or mesh is invalid or when m was compiled with [HookedPBRMaterialOptions].VertexColors (use [HookedPBRMaterial.DrawColored] instead).
func (m *HookedPBRMaterial) Draw(pass *gpu.RenderPass, mesh *GPUMesh) {
	if pass == nil || !m.Valid() || !mesh.Valid() || m.vertexColors {
		return
	}
	m.Bind(pass)
	mesh.Draw(pass)
}

// DrawColored binds m on pass and draws a vertex-colored [GPUColoredMesh]. It records nothing unless m was compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColored(pass *gpu.RenderPass, mesh *GPUColoredMesh) {
	if pass == nil || !m.Valid() || !mesh.Valid() || !m.vertexColors {
		return
	}
	m.Bind(pass)
	mesh.Draw(pass)
}

// DrawShadowCaster records mesh into an active depth-only shadow pass (such as one opened by [DirectionalShadowMap.BeginShadowPass], [CascadedShadowMap.BeginCascadePass], [SpotShadowMap.BeginShadowPass], [SpotShadowAtlas.BeginTilePass], or [PointShadowMap.BeginFacePass]) using m's hooked shadow caster pipeline so vertex displacement and optional [PBRShaderHooks.ShadowAlphaTest] dissolve/cutout cast matching shadows. Never calls dev.Submit.
func (m *HookedPBRMaterial) DrawShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, mesh *GPUMesh, lightViewProj, model math3d.Mat4) error {
	if m == nil || m.closed || !m.Valid() {
		return &PBRHookError{Label: hookedLabelOrEmpty(m), Message: "material is nil or invalid"}
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPU mesh"}
	}
	if m.vertexColors {
		return &PBRHookError{Label: m.label, Stage: "shadow", Message: "material was compiled with VertexColors; use DrawColoredShadowCaster"}
	}
	if err := m.prepareShadowCasterDraw(dev, pass, lightViewProj, model); err != nil {
		return err
	}
	mesh.Draw(pass)
	return nil
}

// DrawColoredShadowCaster is [HookedPBRMaterial.DrawShadowCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, mesh *GPUColoredMesh, lightViewProj, model math3d.Mat4) error {
	if m == nil || m.closed || !m.Valid() {
		return &PBRHookError{Label: hookedLabelOrEmpty(m), Message: "material is nil or invalid"}
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPU colored mesh"}
	}
	if !m.vertexColors {
		return &PBRHookError{Label: m.label, Stage: "shadow", Message: "material was not compiled with VertexColors; use DrawShadowCaster"}
	}
	if err := m.prepareShadowCasterDraw(dev, pass, lightViewProj, model); err != nil {
		return err
	}
	mesh.Draw(pass)
	return nil
}

// DrawDirectionalShadowCaster records mesh into an active [DirectionalShadowMap.BeginShadowPass] render pass using sm's LightViewProj and invalidates sm's cached pipeline pointer so subsequent unhooked [DirectionalShadowMap.DrawCaster] calls in the same pass rebind cleanly.
func (m *HookedPBRMaterial) DrawDirectionalShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, sm *DirectionalShadowMap, mesh *GPUMesh, model math3d.Mat4) error {
	if sm == nil || !sm.Valid() {
		return fmt.Errorf("%w: directional shadow map is not valid", ErrInvalidShadow)
	}
	if err := m.DrawShadowCaster(dev, pass, mesh, sm.Uniforms().LightViewProj, model); err != nil {
		return err
	}
	sm.curPipe = nil
	return nil
}

// DrawColoredDirectionalShadowCaster is [HookedPBRMaterial.DrawDirectionalShadowCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredDirectionalShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, sm *DirectionalShadowMap, mesh *GPUColoredMesh, model math3d.Mat4) error {
	if sm == nil || !sm.Valid() {
		return fmt.Errorf("%w: directional shadow map is not valid", ErrInvalidShadow)
	}
	if err := m.DrawColoredShadowCaster(dev, pass, mesh, sm.Uniforms().LightViewProj, model); err != nil {
		return err
	}
	sm.curPipe = nil
	return nil
}

// DrawCSMCaster records mesh into an active [CascadedShadowMap.BeginCascadePass] render pass for cascade index cascade and invalidates csm's cached pipeline pointer so mixed hooked and unhooked casters work in any order.
func (m *HookedPBRMaterial) DrawCSMCaster(dev *gpu.Device, pass *gpu.RenderPass, csm *CascadedShadowMap, cascade int, mesh *GPUMesh, model math3d.Mat4) error {
	if csm == nil || !csm.Valid() {
		return fmt.Errorf("%w: cascaded shadow map is not valid", ErrInvalidCSM)
	}
	if cascade < 0 || cascade >= csm.CascadeCount() {
		return fmt.Errorf("%w: cascade index %d out of range [0, %d)", ErrInvalidCSM, cascade, csm.CascadeCount())
	}
	if err := m.DrawShadowCaster(dev, pass, mesh, csm.Frame().Cascades[cascade].LightViewProj, model); err != nil {
		return err
	}
	csm.curPipe = nil
	return nil
}

// DrawColoredCSMCaster is [HookedPBRMaterial.DrawCSMCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredCSMCaster(dev *gpu.Device, pass *gpu.RenderPass, csm *CascadedShadowMap, cascade int, mesh *GPUColoredMesh, model math3d.Mat4) error {
	if csm == nil || !csm.Valid() {
		return fmt.Errorf("%w: cascaded shadow map is not valid", ErrInvalidCSM)
	}
	if cascade < 0 || cascade >= csm.CascadeCount() {
		return fmt.Errorf("%w: cascade index %d out of range [0, %d)", ErrInvalidCSM, cascade, csm.CascadeCount())
	}
	if err := m.DrawColoredShadowCaster(dev, pass, mesh, csm.Frame().Cascades[cascade].LightViewProj, model); err != nil {
		return err
	}
	csm.curPipe = nil
	return nil
}

// DrawSpotShadowCaster records mesh into an active [SpotShadowMap.BeginShadowPass] render pass and invalidates spot's cached pipeline pointer.
func (m *HookedPBRMaterial) DrawSpotShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, spot *SpotShadowMap, mesh *GPUMesh, model math3d.Mat4) error {
	if spot == nil || !spot.Valid() {
		return fmt.Errorf("%w: spot shadow map is not valid", ErrInvalidLocalShadow)
	}
	if err := m.DrawShadowCaster(dev, pass, mesh, spot.Uniforms().ViewProj, model); err != nil {
		return err
	}
	spot.res.curPipe = nil
	return nil
}

// DrawColoredSpotShadowCaster is [HookedPBRMaterial.DrawSpotShadowCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredSpotShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, spot *SpotShadowMap, mesh *GPUColoredMesh, model math3d.Mat4) error {
	if spot == nil || !spot.Valid() {
		return fmt.Errorf("%w: spot shadow map is not valid", ErrInvalidLocalShadow)
	}
	if err := m.DrawColoredShadowCaster(dev, pass, mesh, spot.Uniforms().ViewProj, model); err != nil {
		return err
	}
	spot.res.curPipe = nil
	return nil
}

// DrawSpotShadowAtlasCaster records mesh into an active [SpotShadowAtlas.BeginTilePass] render pass for tile index tile and invalidates atlas's cached pipeline pointer so mixed hooked and unhooked casters work in any order.
func (m *HookedPBRMaterial) DrawSpotShadowAtlasCaster(dev *gpu.Device, pass *gpu.RenderPass, atlas *SpotShadowAtlas, tile uint32, mesh *GPUMesh, model math3d.Mat4) error {
	if atlas == nil || !atlas.Valid() {
		return fmt.Errorf("%w: spot shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if tile >= atlas.TileCount() || tile >= MaxShadowedSpotLights {
		return fmt.Errorf("%w: spot shadow atlas tile %d out of range [0, %d)", ErrInvalidLocalShadow, tile, atlas.TileCount())
	}
	if err := m.DrawShadowCaster(dev, pass, mesh, atlas.TileViewProj(tile), model); err != nil {
		return err
	}
	atlas.res.curPipe = nil
	return nil
}

// DrawColoredSpotShadowAtlasCaster is [HookedPBRMaterial.DrawSpotShadowAtlasCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredSpotShadowAtlasCaster(dev *gpu.Device, pass *gpu.RenderPass, atlas *SpotShadowAtlas, tile uint32, mesh *GPUColoredMesh, model math3d.Mat4) error {
	if atlas == nil || !atlas.Valid() {
		return fmt.Errorf("%w: spot shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if tile >= atlas.TileCount() || tile >= MaxShadowedSpotLights {
		return fmt.Errorf("%w: spot shadow atlas tile %d out of range [0, %d)", ErrInvalidLocalShadow, tile, atlas.TileCount())
	}
	if err := m.DrawColoredShadowCaster(dev, pass, mesh, atlas.TileViewProj(tile), model); err != nil {
		return err
	}
	atlas.res.curPipe = nil
	return nil
}

// DrawPointShadowCaster records mesh into an active [PointShadowMap.BeginFacePass] render pass for cube face face and invalidates pt's cached pipeline pointer.
func (m *HookedPBRMaterial) DrawPointShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, pt *PointShadowMap, face gpu.CubeFace, mesh *GPUMesh, model math3d.Mat4) error {
	if pt == nil || !pt.Valid() {
		return fmt.Errorf("%w: point shadow map is not valid", ErrInvalidLocalShadow)
	}
	if face >= PointShadowFaceCount {
		return fmt.Errorf("%w: invalid cube face %d", ErrInvalidLocalShadow, face)
	}
	if err := m.DrawShadowCaster(dev, pass, mesh, pt.Uniforms().FaceViewProj(face), model); err != nil {
		return err
	}
	pt.res.curPipe = nil
	return nil
}

// DrawColoredPointShadowCaster is [HookedPBRMaterial.DrawPointShadowCaster] for a vertex-colored [GPUColoredMesh] when compiled with [HookedPBRMaterialOptions].VertexColors.
func (m *HookedPBRMaterial) DrawColoredPointShadowCaster(dev *gpu.Device, pass *gpu.RenderPass, pt *PointShadowMap, face gpu.CubeFace, mesh *GPUColoredMesh, model math3d.Mat4) error {
	if pt == nil || !pt.Valid() {
		return fmt.Errorf("%w: point shadow map is not valid", ErrInvalidLocalShadow)
	}
	if face >= PointShadowFaceCount {
		return fmt.Errorf("%w: invalid cube face %d", ErrInvalidLocalShadow, face)
	}
	if err := m.DrawColoredShadowCaster(dev, pass, mesh, pt.Uniforms().FaceViewProj(face), model); err != nil {
		return err
	}
	pt.res.curPipe = nil
	return nil
}

func (m *HookedPBRMaterial) prepareShadowCasterDraw(dev *gpu.Device, pass *gpu.RenderPass, lightViewProj, model math3d.Mat4) error {
	if err := m.Sync(dev); err != nil {
		return err
	}
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	putMat4(m.shadowScratch[0:64], &lightViewProj)
	putMat4(m.shadowScratch[64:128], &model)
	putMat4(m.shadowScratch[128:192], &nm4)
	var alphaFlag float32
	if m.hooks.ShadowAlphaTest {
		alphaFlag = 1
	}
	putVec4(m.shadowScratch[192:208], math3d.Vec4{X: m.timeVal, Y: alphaFlag})

	grew, err := m.writeRingSlot(dev, &m.shadowRing, m.shadowScratch[:])
	if err != nil {
		return err
	}
	if grew {
		m.shadowBGDirty = true
	}
	if m.shadowBGDirty {
		oldBG := m.shadowCasterBG
		var newBG *gpu.BindGroup
		runInScope(m.shadowRing.scope, func() {
			newBG, err = dev.CreateBindGroupDesc(m.shadowRing.scope, gpu.BindGroupDesc{
				Label:  hookedPBRLabel(m.label, "shadow-caster-bg"),
				Layout: m.shadowCasterLayout,
				Entries: []gpu.BindGroupEntry{{
					Binding: 0,
					Buffer:  m.shadowRing.buf,
					Size:    hookedPBRShadowCasterSize,
				}},
			})
		})
		if err != nil {
			return err
		}
		if oldBG != nil {
			m.retireBindGroup(hookedPBRBindGroup{bg: oldBG})
		}
		m.shadowCasterBG = newBG
		m.shadowBGDirty = false
	}

	pinRingSlot(&m.pbrRing)
	if m.compiled.ParamsLayout.HasUniforms {
		pinRingSlot(&m.customRing)
	}
	pass.SetPipeline(m.shadowPipeline)
	pass.SetBindGroup(0, m.shadowCasterBG, m.shadowRing.slot*m.shadowRing.stride)
	pass.SetBindGroup(MaterialGroup, m.bindGroup, m.group1DynamicOffsets()...)
	return nil
}

// --- Introspection & Cleanup ---

// LightGroup returns the @group index assigned to LightLayout, or -1 if unused.
func (m *HookedPBRMaterial) LightGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.LightGroup
}

// ShadowGroup returns the @group index assigned to ShadowLayout, or -1 if unused.
func (m *HookedPBRMaterial) ShadowGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.ShadowGroup
}

// CSMGroup returns the @group index assigned to CSMLayout, or -1 if unused.
func (m *HookedPBRMaterial) CSMGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.CSMGroup
}

// SpotShadowGroup returns the @group index assigned to SpotShadowLayout, or -1 if unused.
func (m *HookedPBRMaterial) SpotShadowGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.SpotShadowGroup
}

// SpotShadowAtlasGroup returns the @group index assigned to SpotShadowAtlasLayout, or -1 if unused.
func (m *HookedPBRMaterial) SpotShadowAtlasGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.SpotShadowAtlasGroup
}

// PointShadowGroup returns the @group index assigned to PointShadowLayout, or -1 if unused.
func (m *HookedPBRMaterial) PointShadowGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.PointShadowGroup
}

// IBLGroup returns the @group index assigned to external IBLLayout, or -1 if unused.
func (m *HookedPBRMaterial) IBLGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.IBLGroup
}

// ProbeIBLGroup returns the @group index assigned to ProbeIBLLayout, or -1 if unused.
func (m *HookedPBRMaterial) ProbeIBLGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.ProbeIBLGroup
}

// FogGroup returns the @group index assigned to external FogLayout, or -1 if unused.
func (m *HookedPBRMaterial) FogGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.FogGroup
}

// DrawGroup returns the @group index assigned to external DrawLayout, or -1 if unused.
func (m *HookedPBRMaterial) DrawGroup() int {
	if m == nil {
		return -1
	}
	return m.compiled.DrawGroup
}

// Pipeline returns the compiled forward hooked PBR [*gpu.Pipeline].
func (m *HookedPBRMaterial) Pipeline() *gpu.Pipeline {
	if m == nil {
		return nil
	}
	return m.pipeline
}

// ShadowPipeline returns the compiled hooked shadow caster [*gpu.Pipeline].
func (m *HookedPBRMaterial) ShadowPipeline() *gpu.Pipeline {
	if m == nil {
		return nil
	}
	return m.shadowPipeline
}

// Layout returns the @group(1) [*gpu.BindGroupLayout].
func (m *HookedPBRMaterial) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.matLayout
}

// BindGroup returns the active @group(1) [*gpu.BindGroup].
func (m *HookedPBRMaterial) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.bindGroup
}

// WGSL returns the generated portable forward PBR WGSL source.
func (m *HookedPBRMaterial) WGSL() string {
	if m == nil {
		return ""
	}
	return m.compiled.WGSL
}

// ShadowWGSL returns the generated portable hooked shadow caster WGSL source.
func (m *HookedPBRMaterial) ShadowWGSL() string {
	if m == nil {
		return ""
	}
	return m.compiled.ShadowWGSL
}

// Material returns the latest built-in [Material] parameters.
func (m *HookedPBRMaterial) Material() Material {
	if m == nil {
		return Material{}
	}
	return m.material
}

// Params returns a cloned copy of the declared custom hook parameters.
func (m *HookedPBRMaterial) Params() []ShaderParamDesc {
	if m == nil || len(m.params) == 0 {
		return nil
	}
	out := make([]ShaderParamDesc, len(m.params))
	for i, p := range m.params {
		out[i] = p.Clone()
	}
	return out
}

// Valid reports whether the material's pipelines, uniform rings, and active bind groups are open on a live device.
func (m *HookedPBRMaterial) Valid() bool {
	if m == nil || m.closed || m.pipeline == nil || !m.pipeline.Valid() || m.shadowPipeline == nil || !m.shadowPipeline.Valid() {
		return false
	}
	if m.pbrRing.buf == nil || !m.pbrRing.buf.Valid() || m.shadowRing.buf == nil || !m.shadowRing.buf.Valid() {
		return false
	}
	if m.compiled.ParamsLayout.HasUniforms && (m.customRing.buf == nil || !m.customRing.buf.Valid()) {
		return false
	}
	if m.fallbackStorage != nil && !m.fallbackStorage.Valid() {
		return false
	}
	if m.bindGroup == nil || !m.bindGroup.Valid() || m.shadowCasterBG == nil || !m.shadowCasterBG.Valid() {
		return false
	}
	return true
}

// ByteSize returns the GPU buffer and owned fallback texture bytes held by m for [RenderStats] and [Budget] accounting.
func (m *HookedPBRMaterial) ByteSize() uint64 {
	if m == nil || m.closed {
		return 0
	}
	var total uint64
	if m.pbrRing.buf != nil {
		total += m.pbrRing.buf.Size()
	}
	if m.customRing.buf != nil {
		total += m.customRing.buf.Size()
	}
	if m.shadowRing.buf != nil {
		total += m.shadowRing.buf.Size()
	}
	if m.fallbackStorage != nil {
		total += m.fallbackStorage.Size()
	}
	if m.ownDefaults != nil {
		total += m.ownDefaults.ByteSize()
	}
	if m.ssaoFallback != nil {
		total += m.ssaoFallback.ByteSize()
	}
	if m.iblFallback != nil {
		total += 24
	}
	for _, fb := range m.fallbackTex {
		total += fb.ByteSize()
	}
	return total
}

// Close releases all GPU resources owned by m now rather than waiting for scope disposal. Safe to call on nil or more than once.
func (m *HookedPBRMaterial) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	untrackGPUResource(m.pipelineTrackID)
	untrackGPUResource(m.shadowPipeTrackID)
	untrackGPUResource(m.pbrRing.trackID)
	untrackGPUResource(m.customRing.trackID)
	untrackGPUResource(m.shadowRing.trackID)
	untrackGPUResource(m.storageTrackID)
	untrackGPUResource(m.iblTrackID)
	m.pipelineTrackID = 0
	m.shadowPipeTrackID = 0
	m.pbrRing.trackID = 0
	m.customRing.trackID = 0
	m.shadowRing.trackID = 0
	m.storageTrackID = 0
	m.iblTrackID = 0

	var err error
	m.flushRetired()
	for _, e := range m.bindGroups {
		if e.bg != nil {
			err = errors.Join(err, e.bg.Close())
		}
		disposeScope(e.scope)
	}
	m.bindGroups = nil
	m.bindGroup = nil
	if m.shadowCasterBG != nil {
		err = errors.Join(err, m.shadowCasterBG.Close())
		m.shadowCasterBG = nil
	}
	if m.pipeline != nil {
		err = errors.Join(err, m.pipeline.Close())
		m.pipeline = nil
	}
	if m.shadowPipeline != nil {
		err = errors.Join(err, m.shadowPipeline.Close())
		m.shadowPipeline = nil
	}
	if m.pbrRing.buf != nil {
		err = errors.Join(err, m.pbrRing.buf.Close())
		m.pbrRing.buf = nil
	}
	disposeScope(m.pbrRing.scope)
	m.pbrRing.scope = nil
	if m.customRing.buf != nil {
		err = errors.Join(err, m.customRing.buf.Close())
		m.customRing.buf = nil
	}
	disposeScope(m.customRing.scope)
	m.customRing.scope = nil
	if m.shadowRing.buf != nil {
		err = errors.Join(err, m.shadowRing.buf.Close())
		m.shadowRing.buf = nil
	}
	disposeScope(m.shadowRing.scope)
	m.shadowRing.scope = nil
	if m.fallbackStorage != nil {
		err = errors.Join(err, m.fallbackStorage.Close())
		m.fallbackStorage = nil
	}
	for _, fb := range m.fallbackTex {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackTex = nil
	if m.defaultSamp != nil {
		err = errors.Join(err, m.defaultSamp.Close())
		m.defaultSamp = nil
	}
	if m.ssaoFallback != nil {
		err = errors.Join(err, m.ssaoFallback.Close())
		m.ssaoFallback = nil
	}
	if m.ssaoSampler != nil {
		err = errors.Join(err, m.ssaoSampler.Close())
		m.ssaoSampler = nil
	}
	if m.iblFallback != nil {
		err = errors.Join(err, m.iblFallback.Close())
		m.iblFallback = nil
	}
	if m.iblSampler != nil {
		err = errors.Join(err, m.iblSampler.Close())
		m.iblSampler = nil
	}
	if m.shadowCasterLayout != nil {
		err = errors.Join(err, m.shadowCasterLayout.Close())
		m.shadowCasterLayout = nil
	}
	if m.matLayout != nil {
		err = errors.Join(err, m.matLayout.Close())
		m.matLayout = nil
	}
	if m.ownGroup0Layout != nil {
		err = errors.Join(err, m.ownGroup0Layout.Close())
		m.ownGroup0Layout = nil
	}
	if m.ownDefaults != nil {
		err = errors.Join(err, m.ownDefaults.Close())
		m.ownDefaults = nil
	}
	disposeScope(m.baseScope)
	m.baseScope = nil
	return err
}

// --- Internal encoding, ring buffer, and bind group management ---

func (m *HookedPBRMaterial) encodePBRUniformBytes() {
	dst := m.pbrData
	u := m.material.Uniforms()
	u.Encode(dst[0:MaterialUniformSize]) // 0..79

	// ext_params (80..95): clearcoat, clearcoat_roughness, transmission, ior
	putVec4(dst[80:96], math3d.Vec4{
		X: clamp01(m.material.ClearcoatFactor),
		Y: clamp01(m.material.ClearcoatRoughnessFactor),
		Z: clamp01(m.material.TransmissionFactor),
		W: m.material.EffectiveIOR(),
	})

	// sheen_params (96..111): sheen color RGB + roughness
	var sheen math3d.Vec4
	if sheenActive(m.sheen) {
		sheen = math3d.Vec4{
			X: sanitizeNonNegativeFinite(m.sheen.Color[0]),
			Y: sanitizeNonNegativeFinite(m.sheen.Color[1]),
			Z: sanitizeNonNegativeFinite(m.sheen.Color[2]),
			W: sanitizeUnit(m.sheen.Roughness),
		}
	}
	putVec4(dst[96:112], sheen)

	// hook_builtin (112..127): time, ssao_enabled, ssao_strength, 0
	var ssaoOn float32
	if m.ssaoEnabled {
		ssaoOn = 1
	}
	putVec4(dst[112:128], math3d.Vec4{
		X: m.timeVal,
		Y: ssaoOn,
		Z: clamp01(m.ssaoStrength),
	})

	// model (128..191) and normal_matrix (192..255)
	putMat4(dst[128:192], &m.modelMatrix)
	putMat4(dst[192:256], &m.normalMatrix)

	if m.compiled.InlineFogOff >= 0 {
		var fogBytes [FogUniformSize]byte
		AppendFogUniforms(fogBytes[:0], m.inlineFog.Uniforms())
		copy(dst[m.compiled.InlineFogOff:m.compiled.InlineFogOff+FogUniformSize], fogBytes[:])
	}
	if m.compiled.InlineIBLOff >= 0 {
		if m.inlineIBLValid {
			m.inlineIBL.Encode(dst[m.compiled.InlineIBLOff : m.compiled.InlineIBLOff+IBLUniformSize])
		} else {
			clear(dst[m.compiled.InlineIBLOff : m.compiled.InlineIBLOff+IBLUniformSize])
		}
	}
}

func (m *HookedPBRMaterial) applyDefaultCustomUniform(idx int, p ShaderParamDesc) error {
	pl := m.compiled.ParamsLayout.Params[idx]
	if p.Default == nil {
		switch p.Kind {
		case ParamColor:
			m.putCustomFloat32At(pl.Offset, 1)
			m.putCustomFloat32At(pl.Offset+4, 1)
			m.putCustomFloat32At(pl.Offset+8, 1)
			m.putCustomFloat32At(pl.Offset+12, 1)
		case ParamMat3:
			encodeMat3Std140(m.customData[pl.Offset:pl.Offset+48], math3d.Mat3Identity())
		case ParamMat4:
			encodeMat4Std140(m.customData[pl.Offset:pl.Offset+64], math3d.Mat4Identity())
		}
		return nil
	}
	switch p.Kind {
	case ParamFloat:
		v, err := coerceFloat32(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		m.putCustomFloat32At(pl.Offset, v)
	case ParamVec2:
		v, err := coerceVec2(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		m.putCustomFloat32At(pl.Offset, v.X)
		m.putCustomFloat32At(pl.Offset+4, v.Y)
	case ParamVec3:
		v, err := coerceVec3(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		m.putCustomFloat32At(pl.Offset, v.X)
		m.putCustomFloat32At(pl.Offset+4, v.Y)
		m.putCustomFloat32At(pl.Offset+8, v.Z)
	case ParamVec4:
		v, err := coerceVec4(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		m.putCustomFloat32At(pl.Offset, v.X)
		m.putCustomFloat32At(pl.Offset+4, v.Y)
		m.putCustomFloat32At(pl.Offset+8, v.Z)
		m.putCustomFloat32At(pl.Offset+12, v.W)
	case ParamColor:
		v, err := coerceColor(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		m.putCustomFloat32At(pl.Offset, v.X)
		m.putCustomFloat32At(pl.Offset+4, v.Y)
		m.putCustomFloat32At(pl.Offset+8, v.Z)
		m.putCustomFloat32At(pl.Offset+12, v.W)
	case ParamInt:
		iv, err := coerceInt32(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		binary.LittleEndian.PutUint32(m.customData[pl.Offset:], uint32(iv))
	case ParamBool:
		bv, ok := p.Default.(bool)
		if !ok {
			return &PBRHookError{Label: m.label, Param: p.Name, Message: fmt.Sprintf("default must be bool, got %T", p.Default)}
		}
		if bv {
			binary.LittleEndian.PutUint32(m.customData[pl.Offset:], 1)
		}
	case ParamMat3:
		mv, err := coerceMat3(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		encodeMat3Std140(m.customData[pl.Offset:pl.Offset+48], mv)
	case ParamMat4:
		mv, err := coerceMat4(m.label, p, p.Default)
		if err != nil {
			return wrapHookParamErr(m.label, err)
		}
		encodeMat4Std140(m.customData[pl.Offset:pl.Offset+64], mv)
	}
	return nil
}

func (m *HookedPBRMaterial) allocRing(dev *gpu.Device, ring *hookedPBRUniformRing, initial []byte) error {
	ringScope := ownedChildScope(m.baseScope)
	bufSize := uint64(ring.stride) * uint64(ring.cap)
	var data []byte
	if len(initial) > 0 {
		data = make([]byte, bufSize)
		copy(data, initial)
	}
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    ring.label,
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: m.retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(ringScope, GPUResource{
			Label: ring.label,
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: hookedPBRResourceOwner,
		})
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}
	ring.buf = buf
	ring.scope = ringScope
	ring.trackID = trackID
	ring.slot = 0
	ring.pinnedSlot = -1
	ring.written = len(initial) > 0
	ring.resetNext = false
	return nil
}

func (m *HookedPBRMaterial) growRing(dev *gpu.Device, ring *hookedPBRUniformRing, data []byte) (bool, error) {
	if !m.frameStarted && ring.cap >= hookedPBRUnframedMaxSlots {
		// Caller is not invoking BeginFrame: wrap around safely rather than growing unbounded.
		ring.slot = 0
		ring.written = true
		dev.WriteBuffer(ring.buf, 0, data)
		return false, nil
	}
	newCap := ring.cap * 2
	if !m.frameStarted && newCap > hookedPBRUnframedMaxSlots {
		newCap = hookedPBRUnframedMaxSlots
	}
	oldBuf, oldScope, oldTrack, oldCap := ring.buf, ring.scope, ring.trackID, ring.cap
	ring.cap = newCap
	if err := m.allocRing(dev, ring, data); err != nil {
		ring.buf, ring.scope, ring.trackID, ring.cap = oldBuf, oldScope, oldTrack, oldCap
		return false, err
	}
	m.retireBuf(hookedPBRRetiredBuf{buf: oldBuf, scope: oldScope, trackID: oldTrack})
	return true, nil
}

func (m *HookedPBRMaterial) writeRingSlot(dev *gpu.Device, ring *hookedPBRUniformRing, data []byte) (grew bool, err error) {
	if ring.resetNext {
		targetSlot := uint32(0)
		if ring.pinnedSlot == 0 {
			targetSlot = 1
		}
		if targetSlot >= ring.cap {
			return m.growRing(dev, ring, data)
		}
		ring.resetNext = false
		ring.slot = targetSlot
		ring.written = true
		dev.WriteBuffer(ring.buf, uint64(ring.slot)*uint64(ring.stride), data)
		return false, nil
	}
	if !ring.written {
		ring.slot = 0
		ring.written = true
		dev.WriteBuffer(ring.buf, 0, data)
		return false, nil
	}
	nextSlot := ring.slot + 1
	if int(nextSlot) == ring.pinnedSlot {
		nextSlot++
	}
	if nextSlot >= ring.cap {
		return m.growRing(dev, ring, data)
	}
	ring.slot = nextSlot
	dev.WriteBuffer(ring.buf, uint64(ring.slot)*uint64(ring.stride), data)
	return false, nil
}

func (m *HookedPBRMaterial) retireAllCachedBindGroups() {
	for _, e := range m.bindGroups {
		m.retireBindGroup(e)
	}
	m.bindGroups = m.bindGroups[:0]
}

func (m *HookedPBRMaterial) retireBuf(b hookedPBRRetiredBuf) {
	if b.buf == nil {
		return
	}
	m.retiredBufs = append(m.retiredBufs, b)
	if !m.frameStarted && len(m.retiredBufs) > hookedPBRUnframedRetiredCap {
		old := m.retiredBufs[0]
		m.retiredBufs = slices.Delete(m.retiredBufs, 0, 1)
		untrackGPUResource(old.trackID)
		_ = old.buf.Close()
		disposeScope(old.scope)
	}
}

func (m *HookedPBRMaterial) retireBindGroup(bg hookedPBRBindGroup) {
	if bg.bg == nil {
		return
	}
	m.retiredBGs = append(m.retiredBGs, bg)
	if !m.frameStarted && len(m.retiredBGs) > hookedPBRUnframedRetiredCap {
		old := m.retiredBGs[0]
		m.retiredBGs = slices.Delete(m.retiredBGs, 0, 1)
		_ = old.bg.Close()
		disposeScope(old.scope)
	}
}

func (m *HookedPBRMaterial) flushRetired() {
	for _, bg := range m.retiredBGs {
		if bg.bg != nil {
			_ = bg.bg.Close()
		}
		disposeScope(bg.scope)
	}
	m.retiredBGs = m.retiredBGs[:0]
	for _, b := range m.retiredBufs {
		untrackGPUResource(b.trackID)
		if b.buf != nil {
			_ = b.buf.Close()
		}
		disposeScope(b.scope)
	}
	m.retiredBufs = m.retiredBufs[:0]
}

func (m *HookedPBRMaterial) currentBindGroupState() (entries []gpu.BindGroupEntry, texLive []*GPUTexture, smpLive []*GPUSampler, bufLive []*gpu.Buffer, rawTex []*gpu.Texture, err error) {
	pickTex := func(t, fb *GPUTexture) *GPUTexture {
		if t != nil {
			return t
		}
		return fb
	}
	pickSamp := func(s *GPUSampler) *GPUSampler {
		if s != nil {
			return s
		}
		return m.defaults.Sampler()
	}

	entries = append(entries, gpu.BindGroupEntry{
		Binding: MaterialUniformBinding,
		Buffer:  m.pbrRing.buf,
		Size:    uint64(m.compiled.PBRUniformSize),
	})
	bufLive = append(bufLive, m.pbrRing.buf)

	pbrSlots := [5]struct {
		tb, sb uint32
		tex    *GPUTexture
		samp   *GPUSampler
	}{
		{MaterialBaseColorTextureBinding, MaterialBaseColorSamplerBinding, pickTex(m.material.BaseColorTexture, m.defaults.WhiteSRGB()), pickSamp(m.material.BaseColorSampler)},
		{MaterialMetallicRoughnessTextureBinding, MaterialMetallicRoughnessSamplerBinding, pickTex(m.material.MetallicRoughnessTexture, m.defaults.WhiteLinear()), pickSamp(m.material.MetallicRoughnessSampler)},
		{MaterialNormalTextureBinding, MaterialNormalSamplerBinding, pickTex(m.material.NormalTexture, m.defaults.FlatNormal()), pickSamp(m.material.NormalSampler)},
		{MaterialOcclusionTextureBinding, MaterialOcclusionSamplerBinding, pickTex(m.material.OcclusionTexture, m.defaults.WhiteLinear()), pickSamp(m.material.OcclusionSampler)},
		{MaterialEmissiveTextureBinding, MaterialEmissiveSamplerBinding, pickTex(m.material.EmissiveTexture, m.defaults.Black()), pickSamp(m.material.EmissiveSampler)},
	}
	for _, s := range pbrSlots {
		entries = append(entries,
			gpu.BindGroupEntry{Binding: s.tb, Texture: s.tex.Texture()},
			gpu.BindGroupEntry{Binding: s.sb, Sampler: s.samp.Sampler()},
		)
		texLive = append(texLive, s.tex)
		smpLive = append(smpLive, s.samp)
	}

	if m.compileOpts.EnableSSAO {
		st := m.ssaoTex
		if st == nil {
			st = m.ssaoFallback
		}
		entries = append(entries,
			gpu.BindGroupEntry{Binding: m.compiled.SSAOTexBinding, Texture: st.Texture()},
			gpu.BindGroupEntry{Binding: m.compiled.SSAOSampBinding, Sampler: m.ssaoSampler.Sampler()},
		)
		texLive = append(texLive, st)
		smpLive = append(smpLive, m.ssaoSampler)
	}

	if m.compileOpts.InlineIBL {
		cube := m.inlineIBLCube
		if cube == nil {
			cube = m.iblFallback
		}
		entries = append(entries,
			gpu.BindGroupEntry{Binding: m.compiled.IBLCubeBinding, Texture: cube},
			gpu.BindGroupEntry{Binding: m.compiled.IBLSampBinding, Sampler: m.iblSampler},
		)
		rawTex = append(rawTex, cube)
	}

	if m.compiled.ParamsLayout.HasUniforms {
		entries = append(entries, gpu.BindGroupEntry{
			Binding: m.compiled.ParamsLayout.UniformBinding,
			Buffer:  m.customRing.buf,
			Size:    uint64(m.compiled.ParamsLayout.UniformSize),
		})
		bufLive = append(bufLive, m.customRing.buf)
	}
	for _, pl := range m.compiled.ParamsLayout.Params {
		switch pl.Kind {
		case ParamTexture:
			slot := m.texSlots[pl.Name]
			tex := m.boundTex[slot]
			if tex == nil {
				tex = m.fallbackTex[slot]
			}
			samp := m.boundSamp[slot]
			if samp == nil {
				samp = m.defaultSamp
			}
			entries = append(entries,
				gpu.BindGroupEntry{Binding: pl.TextureBinding, Texture: tex.Texture()},
				gpu.BindGroupEntry{Binding: pl.SamplerBinding, Sampler: samp.Sampler()},
			)
			texLive = append(texLive, tex)
			smpLive = append(smpLive, samp)
		case ParamStorageBuffer:
			slot := m.storageSlots[pl.Name]
			buf := m.boundStorage[slot]
			if buf == nil {
				buf = m.fallbackStorage
			}
			entries = append(entries, gpu.BindGroupEntry{
				Binding: pl.StorageBinding,
				Buffer:  buf,
				Size:    buf.Size(),
			})
			bufLive = append(bufLive, buf)
		}
	}
	return entries, texLive, smpLive, bufLive, rawTex, nil
}

func (e hookedPBRBindGroup) live() bool {
	if !e.bg.Valid() {
		return false
	}
	for _, t := range e.texLive {
		if !t.Valid() {
			return false
		}
	}
	for _, s := range e.smpLive {
		if !s.Valid() {
			return false
		}
	}
	for _, b := range e.bufLive {
		if !b.Valid() {
			return false
		}
	}
	for _, rt := range e.rawTex {
		if !rt.Valid() {
			return false
		}
	}
	return true
}

func (e hookedPBRBindGroup) matches(texLive []*GPUTexture, smpLive []*GPUSampler, bufLive []*gpu.Buffer, rawTex []*gpu.Texture) bool {
	return slices.Equal(e.texLive, texLive) &&
		slices.Equal(e.smpLive, smpLive) &&
		slices.Equal(e.bufLive, bufLive) &&
		slices.Equal(e.rawTex, rawTex)
}

func (m *HookedPBRMaterial) selectBindGroup(dev *gpu.Device) error {
	entries, texLive, smpLive, bufLive, rawTex, err := m.currentBindGroupState()
	if err != nil {
		return err
	}
	for _, b := range bufLive {
		if b.Usage()&gpu.UsageStorage != 0 {
			if maxBind := dev.Limits().MaxStorageBufferBindingSize; maxBind > 0 && b.Size() > maxBind {
				return &PBRHookError{
					Label:   m.label,
					Message: fmt.Sprintf("storage buffer size %d exceeds device MaxStorageBufferBindingSize %d", b.Size(), maxBind),
				}
			}
		}
	}

	found := -1
	for i := 0; i < len(m.bindGroups); i++ {
		e := m.bindGroups[i]
		if !e.live() {
			m.retireBindGroup(e)
			m.bindGroups = slices.Delete(m.bindGroups, i, i+1)
			i--
			continue
		}
		if e.matches(texLive, smpLive, bufLive, rawTex) {
			found = i
		}
	}
	if found >= 0 {
		e := m.bindGroups[found]
		copy(m.bindGroups[found:], m.bindGroups[found+1:])
		m.bindGroups[len(m.bindGroups)-1] = e
		m.bindGroup = e.bg
		return nil
	}

	bgScope := ownedChildScope(m.baseScope)
	var bg *gpu.BindGroup
	runInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:   hookedPBRLabel(m.label, "material-bg"),
			Layout:  m.matLayout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return err
	}

	if len(m.bindGroups) >= hookedPBRBindGroupCacheSize {
		m.retireBindGroup(m.bindGroups[0])
		m.bindGroups = slices.Delete(m.bindGroups, 0, 1)
	}
	m.bindGroups = append(m.bindGroups, hookedPBRBindGroup{
		texLive: texLive,
		smpLive: smpLive,
		bufLive: bufLive,
		rawTex:  rawTex,
		bg:      bg,
		scope:   bgScope,
	})
	m.bindGroup = bg
	return nil
}

func hookedPBRLabel(base, suffix string) string {
	if base == "" {
		return "render3d.pbr_hook." + suffix
	}
	return base + "." + suffix
}

func hookedLabelOrEmpty(m *HookedPBRMaterial) string {
	if m == nil {
		return ""
	}
	return m.label
}
