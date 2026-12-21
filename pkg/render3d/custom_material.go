package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"image/color"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// CustomMaterialGroup is the bind group slot (@group(1)) that holds a custom material's uniform buffer and texture/sampler bindings alongside [CameraGroup] (@group(0)). It is [MaterialGroup], the slot every material in this package binds at.
const CustomMaterialGroup = MaterialGroup

// CustomMaterialUniformBinding is the @binding index inside [CustomMaterialGroup] used for the generated MaterialParams uniform struct when a custom material declares at least one non-texture parameter.
const CustomMaterialUniformBinding = 0

// ErrInvalidCustomMaterial is wrapped by every error returned when validating, compiling, or updating a [CustomMaterial]. Those errors also match [ErrInvalidMaterial].
var ErrInvalidCustomMaterial = errors.New("render3d: invalid custom material")

// CustomMaterialError reports a validation, shader-compilation, or parameter update error for a [CustomMaterial]. It always matches [ErrInvalidCustomMaterial] and [ErrInvalidMaterial] via errors.Is and unwraps to Err when an underlying error is present.
type CustomMaterialError struct {
	Material string
	Param    string
	Line     int
	Column   int
	Message  string
	Err      error
}

// Error formats the custom material diagnostic with optional material name, parameter name, and 1-based shader source line/column.
func (e *CustomMaterialError) Error() string {
	var b strings.Builder
	b.WriteString("render3d: custom material")
	if e.Material != "" {
		fmt.Fprintf(&b, " %q", e.Material)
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
		b.WriteString("invalid custom material")
	}
	return b.String()
}

// Unwrap returns the underlying error, if any.
func (e *CustomMaterialError) Unwrap() error { return e.Err }

// Is reports that every CustomMaterialError matches [ErrInvalidCustomMaterial] and [ErrInvalidMaterial].
func (e *CustomMaterialError) Is(target error) bool {
	return target == ErrInvalidCustomMaterial || target == ErrInvalidMaterial
}

// ShaderLanguage identifies the source language of a [CustomShaderDesc].
type ShaderLanguage uint8

const (
	// ShaderWGSL compiles WGSL vertex and fragment stages directly, with optional auto-generated @group(1) MaterialParams and texture bindings.
	ShaderWGSL ShaderLanguage = iota
	// ShaderKage translates a Kage surface shader (declared package-level var uniforms plus func Surface(...) vec4 or func Fragment(...) vec4) into portable WGSL targeting every NSGo GPU backend.
	ShaderKage
)

// String returns the canonical lowercase name of l.
func (l ShaderLanguage) String() string {
	switch l {
	case ShaderWGSL:
		return "wgsl"
	case ShaderKage:
		return "kage"
	default:
		return fmt.Sprintf("ShaderLanguage(%d)", l)
	}
}

// Valid reports whether l is a recognized shader language.
func (l ShaderLanguage) Valid() bool {
	return l == ShaderWGSL || l == ShaderKage
}

// MaxCustomStorageBuffers is the portable per-stage limit on read-only storage buffers declared via [ParamStorageBuffer] across WebGPU, Metal, Vulkan, D3D11/12, and OpenGL ES.
const MaxCustomStorageBuffers = 8

// customFallbackStorageSize is the byte size of the zero-filled read-only fallback storage buffer bound when a [ParamStorageBuffer] slot is unset or reset to nil (64 bytes satisfies mat4x4<f32> and vec4<f32> bindings).
const customFallbackStorageSize uint64 = 64

// customRetiredBindGroupCap bounds retired bind groups when a caller never invokes [CustomMaterial.BeginFrame].
const customRetiredBindGroupCap = 64

// ShaderParamKind identifies the type of a declared custom material parameter.
type ShaderParamKind uint8

const (
	paramKindInvalid ShaderParamKind = iota
	ParamFloat
	ParamVec2
	ParamVec3
	ParamVec4
	ParamColor
	ParamInt
	ParamBool
	ParamTexture
	ParamMat3
	ParamMat4
	ParamStorageBuffer
	ParamTexture3D
	ParamTexture2DArray
	ParamTextureCube
	ParamDepthTexture
)

// String returns the canonical name of k.
func (k ShaderParamKind) String() string {
	switch k {
	case ParamFloat:
		return "float"
	case ParamVec2:
		return "vec2"
	case ParamVec3:
		return "vec3"
	case ParamVec4:
		return "vec4"
	case ParamColor:
		return "color"
	case ParamInt:
		return "int"
	case ParamBool:
		return "bool"
	case ParamTexture:
		return "texture"
	case ParamMat3:
		return "mat3"
	case ParamMat4:
		return "mat4"
	case ParamStorageBuffer:
		return "storage_buffer"
	case ParamTexture3D:
		return "texture_3d"
	case ParamTexture2DArray:
		return "texture_2d_array"
	case ParamTextureCube:
		return "texture_cube"
	case ParamDepthTexture:
		return "depth_texture"
	default:
		return fmt.Sprintf("ShaderParamKind(%d)", k)
	}
}

// Valid reports whether k is a supported parameter kind.
func (k ShaderParamKind) Valid() bool {
	return k >= ParamFloat && k <= ParamDepthTexture
}

// IsUniform reports whether k is stored in the std140 uniform buffer rather than bound as a separate texture/sampler pair or storage buffer.
func (k ShaderParamKind) IsUniform() bool {
	return (k >= ParamFloat && k <= ParamBool) || k == ParamMat3 || k == ParamMat4
}

// IsTexture reports whether k is a texture/sampler parameter kind ([ParamTexture], [ParamTexture3D], [ParamTexture2DArray], [ParamTextureCube], or [ParamDepthTexture]).
func (k ShaderParamKind) IsTexture() bool {
	return k == ParamTexture ||
		k == ParamTexture3D ||
		k == ParamTexture2DArray ||
		k == ParamTextureCube ||
		k == ParamDepthTexture
}

// WGSLType returns the portable WGSL type emitted for k in MaterialParams, texture bindings, or storage buffer declarations. ParamBool uses u32 (0 or 1) because WGSL uniform buffers forbid host-unshareable bool fields; ParamStorageBuffer defaults to array<vec4<f32>> unless overridden by [ShaderParamDesc.StorageType].
func (k ShaderParamKind) WGSLType() string {
	switch k {
	case ParamFloat:
		return "f32"
	case ParamVec2:
		return "vec2<f32>"
	case ParamVec3:
		return "vec3<f32>"
	case ParamVec4, ParamColor:
		return "vec4<f32>"
	case ParamInt:
		return "i32"
	case ParamBool:
		return "u32"
	case ParamTexture:
		return "texture_2d<f32>"
	case ParamMat3:
		return "mat3x3<f32>"
	case ParamMat4:
		return "mat4x4<f32>"
	case ParamStorageBuffer:
		return "array<vec4<f32>>"
	case ParamTexture3D:
		return "texture_3d<f32>"
	case ParamTexture2DArray:
		return "texture_2d_array<f32>"
	case ParamTextureCube:
		return "texture_cube<f32>"
	case ParamDepthTexture:
		return "texture_depth_2d"
	default:
		return ""
	}
}

// UniformLayout returns the WGSL/std140 alignment and byte size of k inside a uniform struct, or (0, 0) for non-uniform kinds such as [ParamTexture] and [ParamStorageBuffer]. A [ParamVec3] is 12 bytes, but [ComputeUniformLayout] refuses a 4-byte parameter right after one, so the 4 bytes that follow it stay padding on every backend. A [ParamMat3] is 48 bytes (three 16-byte-padded columns), and a [ParamMat4] is 64 bytes.
func (k ShaderParamKind) UniformLayout() (align, size int) {
	switch k {
	case ParamFloat, ParamInt, ParamBool:
		return 4, 4
	case ParamVec2:
		return 8, 8
	case ParamVec3:
		return 16, 12
	case ParamVec4, ParamColor:
		return 16, 16
	case ParamMat3:
		return 16, 48
	case ParamMat4:
		return 16, 64
	default:
		return 0, 0
	}
}

// ShaderParamDesc declares one typed parameter of a [CustomMaterial] or [PBRShaderHooks].
//
// Uniform parameters (including [ParamMat3] and [ParamMat4]) are packed in declared order into a std140 uniform struct at @binding(0). Each texture parameter ([ParamTexture], [ParamTexture3D], [ParamTexture2DArray], [ParamTextureCube], [ParamDepthTexture]) allocates a consecutive (texture, sampler) pair named <Name> and <Name>_sampler. For [ParamDepthTexture], setting Compare to any comparison function other than [gpu.CompareUndefined] (such as [gpu.CompareLessEqual] or [gpu.CompareNever]) generates a sampler_comparison binding; leaving Compare unset ([gpu.CompareUndefined]) uses a non-filtering nearest sampler. Each [ParamStorageBuffer] parameter allocates one read-only storage buffer binding (@binding(N) var<storage, read> <Name>: <StorageType>), gated on [gpu.Features].StorageBuffers.
type ShaderParamDesc struct {
	Name        string
	Kind        ShaderParamKind
	Default     any             // optional; nil uses zero (opaque white for ParamColor, identity for ParamMat3/ParamMat4, 1x1(x1/x6) white fallback for color textures, 1x1 depth fallback for ParamDepthTexture, 64B zero fallback for ParamStorageBuffer)
	Min         *float64        // optional lower bound for numeric parameters (ParamFloat, ParamVec2..4, ParamInt)
	Max         *float64        // optional upper bound for numeric parameters (ParamFloat, ParamVec2..4, ParamInt)
	StorageType string          // optional WGSL type for ParamStorageBuffer (defaults to "array<vec4<f32>>")
	Compare     gpu.CompareFunc // optional comparison mode for ParamDepthTexture; non-zero (!= gpu.CompareUndefined) emits sampler_comparison
}

func usesComparisonSampler(c gpu.CompareFunc) bool {
	return c != gpu.CompareUndefined
}

// Clone returns a deep copy of p with independent Min/Max pointers.
func (p ShaderParamDesc) Clone() ShaderParamDesc {
	out := p
	if p.Min != nil {
		v := *p.Min
		out.Min = &v
	}
	if p.Max != nil {
		v := *p.Max
		out.Max = &v
	}
	return out
}

func (p ShaderParamDesc) effectiveStorageType() string {
	if s := strings.TrimSpace(p.StorageType); s != "" {
		return s
	}
	return ParamStorageBuffer.WGSLType()
}

// CustomParamLayout records the computed GPU location of one declared parameter.
type CustomParamLayout struct {
	Name           string
	Kind           ShaderParamKind
	Offset         int             // byte offset in uniform buffer (0 for texture / ParamStorageBuffer)
	Align          int             // std140 alignment in bytes (0 for texture / ParamStorageBuffer)
	Size           int             // byte size in uniform buffer (0 for texture / ParamStorageBuffer)
	TextureBinding uint32          // @binding index in group (texture kinds only)
	SamplerBinding uint32          // @binding index in group (texture kinds only)
	Compare        gpu.CompareFunc // comparison function for ParamDepthTexture when using sampler_comparison
	StorageBinding uint32          // @binding index in group (ParamStorageBuffer only)
	StorageType    string          // resolved WGSL storage type (ParamStorageBuffer only)
}

// CustomUniformLayout holds the deterministic std140 uniform layout and texture/sampler/storage-buffer binding indices computed for a list of [ShaderParamDesc].
type CustomUniformLayout struct {
	Params           []CustomParamLayout
	Offsets          map[string]int
	UniformBinding   uint32 // @binding index of the uniform struct (0 for CustomMaterial)
	UniformSize      int    // total uniform buffer size in bytes (multiple of 16, or 0 if no uniform params)
	HasUniforms      bool
	TextureNum       int
	StorageBufferNum int
	NextBinding      uint32 // next unused @binding index after all parameter bindings
}

// ComputeUniformLayout validates params and computes their deterministic WGSL/std140 uniform offsets and @group(1) texture/sampler/storage-buffer bindings in declared order.
func ComputeUniformLayout(params []ShaderParamDesc) (CustomUniformLayout, error) {
	return computeCustomLayoutAt("", params, CustomMaterialUniformBinding)
}

func computeCustomLayout(label string, params []ShaderParamDesc) (CustomUniformLayout, error) {
	return computeCustomLayoutAt(label, params, CustomMaterialUniformBinding)
}

func computeCustomLayoutAt(label string, params []ShaderParamDesc, baseBinding uint32) (CustomUniformLayout, error) {
	seen := make(map[string]struct{}, len(params))
	texNames := make(map[string]struct{})
	hasUniforms := false
	for _, p := range params {
		if err := validateParamDesc(label, p); err != nil {
			return CustomUniformLayout{}, err
		}
		if _, dup := seen[p.Name]; dup {
			return CustomUniformLayout{}, &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  "duplicate parameter name",
			}
		}
		seen[p.Name] = struct{}{}
		if p.Kind.IsUniform() {
			hasUniforms = true
		} else if p.Kind.IsTexture() {
			texNames[p.Name] = struct{}{}
		}
	}
	for name := range texNames {
		if _, clash := seen[name+"_sampler"]; clash {
			return CustomUniformLayout{}, &CustomMaterialError{
				Material: label,
				Param:    name,
				Message:  fmt.Sprintf("auto-generated sampler name %q collides with another parameter", name+"_sampler"),
			}
		}
	}

	out := CustomUniformLayout{
		Params:         make([]CustomParamLayout, len(params)),
		Offsets:        make(map[string]int),
		UniformBinding: baseBinding,
		HasUniforms:    hasUniforms,
	}
	nextBinding := baseBinding
	if hasUniforms {
		nextBinding = baseBinding + 1
	}

	offset := 0
	prevVec3 := ""
	for i, p := range params {
		if p.Kind.IsUniform() {
			align, size := p.Kind.UniformLayout()
			// WGSL packs a 4-byte member into the last 4 bytes of a preceding vec3, but NSGo's Metal backend declares the struct with float3 members, which take 16 bytes, so every member after that would be read from the wrong offset on macOS and iOS (nsgo-dev/nsgo#2340).
			if prevVec3 != "" && align == 4 {
				return CustomUniformLayout{}, &CustomMaterialError{
					Material: label,
					Param:    p.Name,
					Message:  fmt.Sprintf("a %s parameter cannot directly follow vec3 parameter %q, because Metal pads vec3 to 16 bytes; declare it before the vec3 or after a vec2/vec4 parameter, or make %q a ParamVec4", p.Kind, prevVec3, prevVec3),
				}
			}
			prevVec3 = ""
			if p.Kind == ParamVec3 {
				prevVec3 = p.Name
			}
			offset = alignUp(offset, align)
			out.Params[i] = CustomParamLayout{
				Name:   p.Name,
				Kind:   p.Kind,
				Offset: offset,
				Align:  align,
				Size:   size,
			}
			out.Offsets[p.Name] = offset
			offset += size
		} else if p.Kind.IsTexture() {
			var cmp gpu.CompareFunc
			if p.Kind == ParamDepthTexture && usesComparisonSampler(p.Compare) {
				cmp = p.Compare
			}
			out.Params[i] = CustomParamLayout{
				Name:           p.Name,
				Kind:           p.Kind,
				TextureBinding: nextBinding,
				SamplerBinding: nextBinding + 1,
				Compare:        cmp,
			}
			nextBinding += 2
			out.TextureNum++
		} else if p.Kind == ParamStorageBuffer {
			out.StorageBufferNum++
			if out.StorageBufferNum > MaxCustomStorageBuffers {
				return CustomUniformLayout{}, &CustomMaterialError{
					Material: label,
					Param:    p.Name,
					Message:  fmt.Sprintf("storage buffer count exceeds portable per-stage limit %d", MaxCustomStorageBuffers),
				}
			}
			out.Params[i] = CustomParamLayout{
				Name:           p.Name,
				Kind:           p.Kind,
				StorageBinding: nextBinding,
				StorageType:    p.effectiveStorageType(),
			}
			nextBinding++
		}
	}
	if hasUniforms {
		out.UniformSize = alignUp(offset, 16)
	}
	out.NextBinding = nextBinding
	return out, nil
}

// CustomShaderDesc configures a [CustomMaterial] compiled on a [gpu.Device].
type CustomShaderDesc struct {
	Label         string
	Language      ShaderLanguage
	Source        string
	VertexEntry   string // defaults to "vs_main"
	FragmentEntry string // defaults to "fs_main" (or "Surface" / "Fragment" for ShaderKage)
	Params        []ShaderParamDesc

	// CameraLayout optionally supplies the @group(0) bind group layout (such as CameraBuffer.Layout()). When it is set and Source declares nothing in @group(0), [CameraWGSL] is prepended, with or without ManualBindings. When it is nil, a source that declares @group(0) gets a layout with one uniform buffer at binding 0, the layout [CameraBuffer] uses; any other group 0 binding is refused.
	CameraLayout *gpu.BindGroupLayout

	// Frame reports that group 0 also holds the [FrameUniform] block at [FrameBinding], as [FrameBuffer.Layout] does, so the shader can animate by frame.time, frame.delta and frame.frame. With CameraLayout set (it must then be a layout like FrameBuffer.Layout), [FrameWGSL] is prepended after [CameraWGSL] whenever CameraWGSL is and the source reads a field of frame; a Kage shader reads them by those names too. Without CameraLayout, the group 0 layout the material makes holds both blocks, and a WGSL source declares the frame block at binding 1 itself.
	Frame bool

	// DrawLayout, when set, is placed at [PBRDrawGroup] (group 2) so the shader can read a per-draw transform: pass [PBRDrawBuffer.Layout], and bind [PBRDrawBuffer.BindGroup] at [PBRDrawGroup] before each draw. A ShaderKage shader then declares the [PBRDrawUniform] block as pbr_draw and transforms positions by its model matrix and normals by its normal matrix, so Surface's normal and worldPos are in world space. A ShaderWGSL source declares the block itself, as [LitPBRWGSL] does, and applies the draw's visibility-range fade by calling visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy), which is prepended ([VisibilityDitherWGSL]) unless the source or Prelude declares it or visibility_dither_threshold; a ShaderKage fragment stage applies it itself. Without DrawLayout, the Kage vertex stage passes positions and normals through unchanged, so worldPos and normal are in object space and the mesh draws where its vertices are.
	DrawLayout *gpu.BindGroupLayout

	// ExtraLayout, when set, is placed at group 3 for bindings the shader declares itself and the caller binds before drawing, such as a [GPULightBuffer] declared with [LightWGSLForGroup](3) (group 1, where [LightWGSL] puts lights, holds the material) or a [DirectionalShadowMap] declared with [ShadowWGSL]. It requires DrawLayout, since group 2 then needs a layout too.
	ExtraLayout *gpu.BindGroupLayout

	// Prelude is WGSL placed after the generated declarations and before the shader's own code, for declarations the caller supplies, such as the bindings ExtraLayout describes and functions that read them. A compile error inside it reports no source line.
	//
	// The Kage builtin sceneDecals(worldPos, normal, rgb vec3) translates to scene_decals_draw(worldPos, normal, rgb, pbr_draw.visibility), whose result has rgb and n fields, so a Kage shader calling it needs DrawLayout and a Prelude that declares scene_decals_draw, as scenemodel supplies for its scene decals. A helper function the shader names sceneDecals takes precedence over the builtin.
	Prelude string

	// ManualBindings disables automatic generation of the @group(1) MaterialParams uniform struct and texture/sampler declarations for ShaderWGSL when the shader source declares them explicitly. It does not affect the [CameraWGSL] preamble.
	ManualBindings bool

	// VertexLayout optionally overrides the slot 0 per-vertex layout (nil defaults to [MeshVertexLayout]). Pass [ColoredVertexLayout] or a custom StepVertex layout when drawing colored or custom-vertex meshes.
	VertexLayout *gpu.VertexBufferLayout

	// InstanceLayouts optionally declares one or more [gpu.StepInstance] vertex buffer streams bound at slots 1..N alongside slot 0. Leave empty for standard non-instanced drawing.
	InstanceLayouts []InstanceStreamLayout

	// VertexInputs lists the per-vertex attributes a ShaderWGSL vertex stage reads after the position, normal and UV of [MeshVertexLayout]: input i at @location([VertexInputFirstLocation] + i), from a second vertex buffer [VertexInputLayout] describes (see [VertexInput] for each input's WGSL type and the value a mesh without it reads). A material that declares inputs draws with [CustomMaterial.DrawWithInputs] or [CustomMaterialInstance.DrawWithInputs] and a [GPUVertexInputs] uploaded for the same inputs; Draw records nothing for it. Its texture parameters are visible to the vertex stage too, which reads them with textureSampleLevel or textureLoad. ShaderKage refuses inputs, as do InstanceLayouts and a VertexLayout other than MeshVertexLayout, whose streams take the slots inputs bind at.
	VertexInputs []VertexInput

	// ShadowEntry names the @vertex entry point shadow maps draw the material's meshes with (each map's DrawCustomCaster, such as [DirectionalShadowMap.DrawCustomCaster]) instead of their own depth shader, so a vertex stage that displaces vertices casts the shadow of the displaced shape. Empty uses "vs_shadow" when a ShaderWGSL source defines a @vertex entry of that name, and no shadow entry otherwise; a name the source does not define is refused, as is a shadow entry for ShaderKage or with InstanceLayouts or a VertexLayout other than [MeshVertexLayout] (which also leave the default unused).
	//
	// The shadow entry reads the material's vertex inputs and bind groups as VertexEntry does, except that @group(0) holds the light as a [CameraWGSL] Camera: view_proj is the light's view-projection, proj equals it and view is the identity, and eye is the direction toward a directional light (w = 0) or the position of a spot or point light (w = 1). With Frame, group 0 also holds the frame block the caller passes as [CustomCaster].Frame. It returns the clip position, transformed by camera.view_proj as VertexEntry transforms by the viewer's, and is drawn without a fragment stage of its own. It therefore needs the camera declared at @group(0) (CameraLayout set, or the source declaring it), with nothing else in group 0 but the frame block. While a material has a shadow entry, its texture parameters are visible to the vertex stage too.
	ShadowEntry string

	// Pipeline render state.
	Blend        *gpu.BlendState        // nil defaults to gpu.BlendOpaque(); ignored when ColorTargets is non-empty (cannot be combined with ColorTargets)
	Cull         gpu.CullMode           // zero value is gpu.CullNone
	FrontFace    gpu.FrontFace          // zero value is gpu.FrontCCW
	DepthWrite   *bool                  // nil defaults to true when DepthFormat != gpu.FormatUndefined
	DepthCompare gpu.CompareFunc        // zero value defaults to gpu.CompareLess
	ColorFormat  gpu.TextureFormat      // zero value defaults to dev.SurfaceFormat(); cannot be combined with ColorTargets
	ColorTargets []gpu.ColorTargetState // optional multiple render targets (MRT) for ShaderWGSL fragment shaders outputting @location(0..N-1); falls back to ColorFormat/Blend when empty
	DepthFormat  gpu.TextureFormat      // FormatUndefined disables depth testing
	SampleCount  int                    // 0 defaults to 1
	Retained     bool                   // opt in to automatic restoration across device loss
	// RenderState optionally overrides color write mask, blending, blend constant, depth compare/write, hardware depth bias, and stencil state.
	// When ColorTargets is non-empty (MRT), non-zero RenderState write-mask or blend overrides apply to every target in ColorTargets.
	RenderState PipelineRenderState
}

// Clone returns a deep copy of d, cloning Params, VertexLayout, InstanceLayouts, VertexInputs, Blend, ColorTargets, and DepthWrite pointers.
func (d CustomShaderDesc) Clone() CustomShaderDesc {
	out := d
	if len(d.Params) > 0 {
		out.Params = make([]ShaderParamDesc, len(d.Params))
		for i, p := range d.Params {
			out.Params[i] = p.Clone()
		}
	}
	out.VertexInputs = slices.Clone(d.VertexInputs)
	if d.VertexLayout != nil {
		vl := cloneVertexBufferLayout(*d.VertexLayout)
		out.VertexLayout = &vl
	}
	if len(d.InstanceLayouts) > 0 {
		out.InstanceLayouts = make([]InstanceStreamLayout, len(d.InstanceLayouts))
		for i, l := range d.InstanceLayouts {
			out.InstanceLayouts[i] = l.Clone()
		}
	}
	if d.Blend != nil {
		bl := *d.Blend
		out.Blend = &bl
	}
	if len(d.ColorTargets) > 0 {
		out.ColorTargets = cloneColorTargetStates(d.ColorTargets)
	}
	if d.DepthWrite != nil {
		dw := *d.DepthWrite
		out.DepthWrite = &dw
	}
	out.RenderState = d.RenderState.Clone()
	return out
}

func cloneColorTargetStates(src []gpu.ColorTargetState) []gpu.ColorTargetState {
	if len(src) == 0 {
		return nil
	}
	out := make([]gpu.ColorTargetState, len(src))
	for i, ct := range src {
		if ct.Blend != nil {
			b := *ct.Blend
			ct.Blend = &b
		}
		out[i] = ct
	}
	return out
}

// Validate checks desc's language, source, parameter declarations, vertex layout, and optional instance stream layouts without compiling a GPU pipeline.
func (d CustomShaderDesc) Validate() error {
	_, err := prepareCustomShader(d)
	return err
}

// CustomShaderWGSL validates desc and returns the portable WGSL source that [NewCustomMaterial] compiles (translating Kage surface shaders or prepending auto-generated @group(1) declarations for WGSL).
func CustomShaderWGSL(desc CustomShaderDesc) (string, error) {
	compiled, err := prepareCustomShader(desc)
	if err != nil {
		return "", err
	}
	return compiled.wgsl, nil
}

// CompileCheck validates source, lang, and params, generates portable WGSL, compiles it via [gpu.CompileWGSL], and verifies cross-backend pipeline lowering (MSL, HLSL, GLSL 3.30, GLSL ES 3.00 / WebGL 2, and WGSL) using an in-memory pipeline cache on a headless software device.
func CompileCheck(source string, lang ShaderLanguage, params []ShaderParamDesc) error {
	return CompileCheckDesc(CustomShaderDesc{
		Label:    "compile-check",
		Language: lang,
		Source:   source,
		Params:   params,
	})
}

// CompileCheckDesc validates desc and verifies full shader and cross-backend pipeline compilation without requiring an active [gpu.View]. It checks DrawLayout as [PBRDrawBuffer]'s layout (one uniform buffer at binding 0); with ExtraLayout set it compiles the shader but skips the pipeline check, because that layout's bindings belong to the caller's device.
func CompileCheckDesc(desc CustomShaderDesc) error {
	prep, err := prepareCustomShader(desc)
	if err != nil {
		return err
	}
	mod, err := compilePreparedModule(desc.Label, &prep)
	if err != nil {
		return err
	}

	depthFmt := desc.DepthFormat
	sr := gpu.NewSoftwareRenderer(1, 1, depthFmt)
	defer sr.Close()
	dev := sr.Device()
	dev.SetPipelineCache(gpu.NewMemoryPipelineCache())
	if err := validateCustomShaderTargetsForDevice(dev, desc); err != nil {
		return err
	}

	var g0 *gpu.BindGroupLayout
	if prep.usesCameraGroup {
		g0, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label:   "render3d.custom.camera",
			Entries: cameraGroupLayoutEntries(desc.Frame),
		})
	} else {
		g0, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: "render3d.custom.empty",
		})
	}
	if err != nil {
		return &CustomMaterialError{Material: desc.Label, Message: "create group 0 layout failed", Err: err}
	}

	if desc.ExtraLayout != nil {
		return nil
	}
	layouts := []*gpu.BindGroupLayout{g0}
	if matEntries := materialLayoutEntries(prep); len(matEntries) > 0 || desc.DrawLayout != nil {
		g1, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label:   "render3d.custom.params",
			Entries: matEntries,
		})
		if err != nil {
			return &CustomMaterialError{Material: desc.Label, Message: "create material layout failed", Err: err}
		}
		layouts = append(layouts, g1)
	}
	if desc.DrawLayout != nil {
		g2, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: "render3d.custom.draw",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageVertex | gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			return &CustomMaterialError{Material: desc.Label, Message: "create draw layout failed", Err: err}
		}
		layouts = append(layouts, g2)
	}

	pdesc := buildCustomPipelineDesc(dev, desc, prep, mod, layouts)
	if _, err := dev.CreatePipeline(nil, pdesc); err != nil {
		return &CustomMaterialError{Material: desc.Label, Message: "pipeline validation failed", Err: err}
	}
	if prep.shadowEntry != "" {
		caster, err := dev.CreateBindGroupLayoutDesc(nil, customCasterLayoutDesc("render3d.custom.shadow-caster", desc.Frame))
		if err != nil {
			return &CustomMaterialError{Material: desc.Label, Message: "create shadow caster layout failed", Err: err}
		}
		sdesc, err := customShadowPipelineDesc(desc.Label, mod, prep.shadowEntry, prep.vertexInputs, append([]*gpu.BindGroupLayout{caster}, layouts[1:]...), customShadowCheckBase())
		if err == nil {
			_, err = dev.CreatePipeline(nil, sdesc)
		}
		if err != nil {
			return &CustomMaterialError{Material: desc.Label, Message: fmt.Sprintf("shadow entry %q pipeline validation failed", prep.shadowEntry), Err: err}
		}
	}
	return nil
}

// CustomMaterial is a compiled WGSL or Kage 3D material with declared, strongly-typed uniform and texture parameters on an NSGo [gpu.Device].
//
// Its uniform buffer, fallback 1x1 textures, default sampler, bind group, and pipeline belong to the [core.Scope] passed to [NewCustomMaterial] and are released automatically on scope disposal or earlier via [CustomMaterial.Close]. Call [CustomMaterial.Sync] (or [CustomMaterial.Update]) before drawing whenever parameters have been modified, then bind with [CustomMaterial.Bind] or draw directly with [CustomMaterial.Draw].
type CustomMaterial struct {
	label string
	scope *core.Scope

	params  []ShaderParamDesc
	layout  CustomUniformLayout
	byName  map[string]int // param name -> index in params / layout.Params
	wgslSrc string

	pipeline              *gpu.Pipeline
	renderState           PipelineRenderState
	colorTargets          []gpu.ColorTargetState
	vertexLayout          gpu.VertexBufferLayout
	meshLayoutKind        instancedMeshKind
	instanceLayouts       []InstanceStreamLayout
	ownGroup0Layout       *gpu.BindGroupLayout // non-nil only when CustomMaterial created group 0 itself
	matLayout             *gpu.BindGroupLayout
	bindGroup             *gpu.BindGroup
	uniformBuf            *gpu.Buffer
	defaultSamp           *GPUSampler
	defaultClampSamp      *GPUSampler
	defaultDepthSamp      *GPUSampler
	compareSamps          map[gpu.CompareFunc]*GPUSampler
	fallbackTex2D         []*GPUTexture
	fallbackTex3D         []*GPUTexture3D
	fallbackTex2DArray    []*GPUTexture2DArray
	fallbackTexCube       []*gpu.Texture
	fallbackCubeTrackIDs  []uint64
	fallbackDepthTex      []*gpu.Texture
	fallbackDepthTrackIDs []uint64
	defaultTex            []*gpu.Texture // parallel to texture slot index
	defaultSlotSamp       []*gpu.Sampler // parallel to texture slot index
	fallbackStorage       *gpu.Buffer    // minimal read-only fallback storage buffer for unset ParamStorageBuffer slots
	uniformTrackID        uint64
	storageTrackID        uint64
	pipelineTrackID       uint64

	uniformData    []byte
	texSlots       map[string]int // texture param name -> slot index
	boundTex       []*gpu.Texture
	boundSamp      []*gpu.Sampler
	storageSlots   map[string]int // storage buffer param name -> slot index
	boundStorage   []*gpu.Buffer
	bindGroups     []customBindGroup // recently used texture/sampler/storage combinations, most recent last; holds bindGroup
	retiredBGs     []*gpu.BindGroup  // evicted bind groups closed in BeginFrame or Close (never mid-encoder)
	uniformDirty   bool
	bindGroupDirty bool
	frameStarted   bool
	retained       bool
	closed         bool

	// module is the compiled shader, which shadow pipelines are built from; layouts are the pipeline's bind group layouts, whose group 0 a shadow pipeline replaces with the shadow map's caster layout.
	module       *gpu.ShaderModule
	layouts      []*gpu.BindGroupLayout
	vertexInputs []VertexInput
	shadowEntry  string
	// frame reports that group 0 holds the frame block ([CustomShaderDesc].Frame), which shadow pipelines then bind next to the light camera.
	frame bool
	// shadowPipes are the shadow pipelines built for the shadow maps that drew the material's meshes, created on first use.
	shadowPipes []customShadowPipe
}

// customBindGroupCacheSize is how many texture/sampler/storage combinations a [CustomMaterial] keeps a bind group for, so alternating between a few resources reuses bind groups instead of creating one per change.
const customBindGroupCacheSize = 8

// customBindGroup is the bind group a [CustomMaterial] built for one combination of bound textures, samplers, and storage buffers.
type customBindGroup struct {
	tex     []*gpu.Texture
	samp    []*gpu.Sampler
	storage []*gpu.Buffer
	bg      *gpu.BindGroup
}

// NewCustomMaterial validates desc, compiles the WGSL or Kage shader, computes the std140 uniform layout, allocates GPU resources scoped to cx, and builds the render pipeline on dev.
func NewCustomMaterial(cx *core.Scope, dev *gpu.Device, desc CustomShaderDesc) (*CustomMaterial, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, &CustomMaterialError{Material: desc.Label, Message: "owning scope is disposed"}
	}
	if err := desc.RenderState.Validate(); err != nil {
		return nil, &CustomMaterialError{Material: desc.Label, Message: err.Error(), Err: err}
	}
	prep, err := prepareCustomShader(desc)
	if err != nil {
		return nil, err
	}
	if prep.layout.StorageBufferNum > 0 && !dev.Features().StorageBuffers {
		return nil, &CustomMaterialError{
			Material: desc.Label,
			Message:  "ParamStorageBuffer requires gpu.Features.StorageBuffers, which this device does not support",
			Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: StorageBuffers feature unsupported"},
		}
	}
	for _, p := range prep.params {
		if p.Kind == ParamTexture3D && !dev.SupportsTexture3D() {
			return nil, &CustomMaterialError{
				Material: desc.Label,
				Param:    p.Name,
				Message:  "ParamTexture3D requires 3D texture support (Device.SupportsTexture3D is false)",
				Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 3D textures unsupported"},
			}
		}
	}
	if err := validateCustomShaderTargetsForDevice(dev, desc); err != nil {
		return nil, err
	}
	if _, err := CombineVertexLayoutsWithLimits(dev.Limits(), prep.vertexBuffers[0], desc.InstanceLayouts...); err != nil {
		return nil, &CustomMaterialError{
			Material: desc.Label,
			Message:  err.Error(),
			Err:      err,
		}
	}
	mod, err := compilePreparedModule(desc.Label, &prep)
	if err != nil {
		return nil, err
	}

	var instLayouts []InstanceStreamLayout
	if len(desc.InstanceLayouts) > 0 {
		instLayouts = make([]InstanceStreamLayout, len(desc.InstanceLayouts))
		for i, l := range desc.InstanceLayouts {
			instLayouts[i] = l.Clone()
		}
	}
	vLayout := cloneVertexBufferLayout(prep.vertexBuffers[0])
	meshKind := classifyCustomMeshLayout(vLayout)

	m := &CustomMaterial{
		label:           desc.Label,
		scope:           cx,
		params:          slices.Clone(prep.params),
		layout:          prep.layout,
		byName:          make(map[string]int, len(prep.params)),
		wgslSrc:         prep.wgsl,
		vertexLayout:    vLayout,
		meshLayoutKind:  meshKind,
		instanceLayouts: instLayouts,
		texSlots:        make(map[string]int, prep.layout.TextureNum),
		storageSlots:    make(map[string]int, prep.layout.StorageBufferNum),
		retained:        desc.Retained,
		renderState:     desc.RenderState.Clone(),
		module:          mod,
		vertexInputs:    slices.Clone(prep.vertexInputs),
		shadowEntry:     prep.shadowEntry,
		frame:           desc.Frame,
	}
	for i, p := range m.params {
		m.byName[p.Name] = i
	}
	if m.layout.UniformSize > 0 {
		m.uniformData = make([]byte, m.layout.UniformSize)
	}

	cleanupOnErr := func() {
		_ = m.Close()
	}

	// Populate initial uniform defaults and prepare fallback 1x1 textures / storage buffer.
	// Execute GPU resource creation inside runInScope(cx, ...) so calling
	// NewCustomMaterial from a transient reactive core.Effect binds ownership
	// and cleanups to cx rather than the enclosing Effect scope.
	var initErr error
	runInScope(cx, func() {
		texSlot := 0
		if m.layout.TextureNum > 0 {
			m.defaultTex = make([]*gpu.Texture, m.layout.TextureNum)
			m.defaultSlotSamp = make([]*gpu.Sampler, m.layout.TextureNum)
			m.boundTex = make([]*gpu.Texture, m.layout.TextureNum)
			m.boundSamp = make([]*gpu.Sampler, m.layout.TextureNum)
		}
		ensureDefaultRepeatSamp := func() (*GPUSampler, error) {
			if m.defaultSamp != nil {
				return m.defaultSamp, nil
			}
			sampOpts := SamplerLinearRepeat()
			sampOpts.Label = customMatLabel(desc.Label, "default-sampler")
			sampOpts.Retained = desc.Retained
			s, err := NewGPUSampler(cx, dev, sampOpts)
			if err != nil {
				return nil, err
			}
			m.defaultSamp = s
			return s, nil
		}
		ensureDefaultClampSamp := func() (*GPUSampler, error) {
			if m.defaultClampSamp != nil {
				return m.defaultClampSamp, nil
			}
			sampOpts := SamplerLinearClamp()
			sampOpts.Label = customMatLabel(desc.Label, "default-cube-sampler")
			sampOpts.Retained = desc.Retained
			s, err := NewGPUSampler(cx, dev, sampOpts)
			if err != nil {
				return nil, err
			}
			m.defaultClampSamp = s
			return s, nil
		}
		ensureDefaultDepthSamp := func() (*GPUSampler, error) {
			if m.defaultDepthSamp != nil {
				return m.defaultDepthSamp, nil
			}
			sampOpts := SamplerNearestClamp()
			sampOpts.Label = customMatLabel(desc.Label, "default-depth-sampler")
			sampOpts.Retained = desc.Retained
			s, err := NewGPUSampler(cx, dev, sampOpts)
			if err != nil {
				return nil, err
			}
			m.defaultDepthSamp = s
			return s, nil
		}
		ensureCompareSamp := func(cmp gpu.CompareFunc) (*GPUSampler, error) {
			if m.compareSamps == nil {
				m.compareSamps = make(map[gpu.CompareFunc]*GPUSampler)
			}
			if s, ok := m.compareSamps[cmp]; ok {
				return s, nil
			}
			sampOpts := SamplerDepthCompare(cmp)
			sampOpts.Label = customMatLabel(desc.Label, "default-depth-compare-sampler")
			sampOpts.Retained = desc.Retained
			s, err := NewGPUSampler(cx, dev, sampOpts)
			if err != nil {
				return nil, err
			}
			m.compareSamps[cmp] = s
			return s, nil
		}

		storageSlot := 0
		if m.layout.StorageBufferNum > 0 {
			m.boundStorage = make([]*gpu.Buffer, m.layout.StorageBufferNum)
			m.fallbackStorage, initErr = dev.CreateBuffer(cx, gpu.BufferDesc{
				Label:    customMatLabel(desc.Label, "fallback-storage"),
				Size:     customFallbackStorageSize,
				Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
				Data:     make([]byte, customFallbackStorageSize),
				Retained: desc.Retained,
			})
			if initErr != nil {
				return
			}
			m.storageTrackID = trackGPUResource(cx, GPUResource{
				Label: customMatLabel(desc.Label, "fallback-storage"),
				Kind:  GPUResourceBuffer,
				Bytes: m.fallbackStorage.Size(),
				Owner: "custom_material",
			})
		}

		for i, p := range m.params {
			if p.Kind.IsUniform() {
				if initErr = m.applyDefaultUniform(i, p); initErr != nil {
					return
				}
				continue
			}
			switch p.Kind {
			case ParamTexture:
				var fbColor [4]byte
				fbColor, initErr = parseFallbackTexel(desc.Label, p)
				if initErr != nil {
					return
				}
				var samp *GPUSampler
				samp, initErr = ensureDefaultRepeatSamp()
				if initErr != nil {
					return
				}
				var fb *GPUTexture
				fb, initErr = UploadTexturePixels(cx, dev, PixelBuffer{
					Width:  1,
					Height: 1,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: fbColor[:],
				}, TextureUpload{
					Label:    customMatLabel(desc.Label, "fallback-"+p.Name),
					Retained: desc.Retained,
				})
				if initErr != nil {
					return
				}
				m.texSlots[p.Name] = texSlot
				m.fallbackTex2D = append(m.fallbackTex2D, fb)
				m.defaultTex[texSlot] = fb.Texture()
				m.defaultSlotSamp[texSlot] = samp.Sampler()
				m.boundTex[texSlot] = fb.Texture()
				m.boundSamp[texSlot] = samp.Sampler()
				texSlot++

			case ParamTexture3D:
				var fbColor [4]byte
				fbColor, initErr = parseFallbackTexel(desc.Label, p)
				if initErr != nil {
					return
				}
				var samp *GPUSampler
				samp, initErr = ensureDefaultRepeatSamp()
				if initErr != nil {
					return
				}
				var fb *GPUTexture3D
				fb, initErr = UploadTexture3D(cx, dev, Texture3DDesc{
					Label:    customMatLabel(desc.Label, "fallback-3d-"+p.Name),
					Width:    1,
					Height:   1,
					Depth:    1,
					Format:   gpu.FormatRGBA8Unorm,
					Data:     fbColor[:],
					Retained: desc.Retained,
				})
				if initErr != nil {
					return
				}
				m.texSlots[p.Name] = texSlot
				m.fallbackTex3D = append(m.fallbackTex3D, fb)
				m.defaultTex[texSlot] = fb.Texture()
				m.defaultSlotSamp[texSlot] = samp.Sampler()
				m.boundTex[texSlot] = fb.Texture()
				m.boundSamp[texSlot] = samp.Sampler()
				texSlot++

			case ParamTexture2DArray:
				var fbColor [4]byte
				fbColor, initErr = parseFallbackTexel(desc.Label, p)
				if initErr != nil {
					return
				}
				var samp *GPUSampler
				samp, initErr = ensureDefaultRepeatSamp()
				if initErr != nil {
					return
				}
				var fb *GPUTexture2DArray
				fb, initErr = UploadTexture2DArray(cx, dev, Texture2DArrayDesc{
					Label:    customMatLabel(desc.Label, "fallback-array-"+p.Name),
					Width:    1,
					Height:   1,
					Layers:   1,
					Format:   gpu.FormatRGBA8Unorm,
					Data:     fbColor[:],
					Retained: desc.Retained,
				})
				if initErr != nil {
					return
				}
				m.texSlots[p.Name] = texSlot
				m.fallbackTex2DArray = append(m.fallbackTex2DArray, fb)
				m.defaultTex[texSlot] = fb.Texture()
				m.defaultSlotSamp[texSlot] = samp.Sampler()
				m.boundTex[texSlot] = fb.Texture()
				m.boundSamp[texSlot] = samp.Sampler()
				texSlot++

			case ParamTextureCube:
				var fbColor [4]byte
				fbColor, initErr = parseFallbackTexel(desc.Label, p)
				if initErr != nil {
					return
				}
				var samp *GPUSampler
				samp, initErr = ensureDefaultClampSamp()
				if initErr != nil {
					return
				}
				cubeLabel := customMatLabel(desc.Label, "fallback-cube-"+p.Name)
				var cubeTex *gpu.Texture
				cubeTex, initErr = dev.CreateTexture(cx, gpu.TextureDesc{
					Label:     cubeLabel,
					Dimension: gpu.DimCube,
					Width:     1,
					Height:    1,
					Layers:    6,
					MipLevels: 1,
					Format:    gpu.FormatRGBA8Unorm,
					Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
					Retained:  desc.Retained,
				})
				if initErr != nil {
					return
				}
				for face := range uint32(6) {
					dev.WriteTextureRegion(gpu.TextureWrite{
						Texture:    cubeTex,
						MipLevel:   0,
						ArrayLayer: face,
						Width:      1,
						Height:     1,
					}, fbColor[:], gpu.DataLayout{
						BytesPerRow:  4,
						RowsPerImage: 1,
					})
				}
				trackID := trackGPUResource(cx, GPUResource{
					Label:  cubeLabel,
					Kind:   GPUResourceTexture,
					Bytes:  6 * 4,
					Format: gpu.FormatRGBA8Unorm.String(),
					Owner:  "custom_material",
				})
				m.texSlots[p.Name] = texSlot
				m.fallbackTexCube = append(m.fallbackTexCube, cubeTex)
				m.fallbackCubeTrackIDs = append(m.fallbackCubeTrackIDs, trackID)
				m.defaultTex[texSlot] = cubeTex
				m.defaultSlotSamp[texSlot] = samp.Sampler()
				m.boundTex[texSlot] = cubeTex
				m.boundSamp[texSlot] = samp.Sampler()
				texSlot++

			case ParamDepthTexture:
				var samp *GPUSampler
				if usesComparisonSampler(p.Compare) {
					samp, initErr = ensureCompareSamp(p.Compare)
				} else {
					samp, initErr = ensureDefaultDepthSamp()
				}
				if initErr != nil {
					return
				}
				depthLabel := customMatLabel(desc.Label, "fallback-depth-"+p.Name)
				var depthTex *gpu.Texture
				depthTex, initErr = dev.CreateTexture(cx, gpu.TextureDesc{
					Label:     depthLabel,
					Dimension: gpu.Dim2D,
					Width:     1,
					Height:    1,
					Layers:    1,
					MipLevels: 1,
					Format:    gpu.FormatDepth32Float,
					Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
					Retained:  desc.Retained,
				})
				if initErr != nil {
					return
				}
				trackID := trackGPUResource(cx, GPUResource{
					Label:  depthLabel,
					Kind:   GPUResourceTexture,
					Bytes:  gpu.FormatDepth32Float.ByteSize(1, 1),
					Format: gpu.FormatDepth32Float.String(),
					Owner:  "custom_material",
				})
				m.texSlots[p.Name] = texSlot
				m.fallbackDepthTex = append(m.fallbackDepthTex, depthTex)
				m.fallbackDepthTrackIDs = append(m.fallbackDepthTrackIDs, trackID)
				m.defaultTex[texSlot] = depthTex
				m.defaultSlotSamp[texSlot] = samp.Sampler()
				m.boundTex[texSlot] = depthTex
				m.boundSamp[texSlot] = samp.Sampler()
				texSlot++

			case ParamStorageBuffer:
				m.storageSlots[p.Name] = storageSlot
				m.boundStorage[storageSlot] = m.fallbackStorage
				storageSlot++
			}
		}

		if m.layout.UniformSize > 0 {
			m.uniformBuf, initErr = dev.CreateBuffer(cx, gpu.BufferDesc{
				Label:    customMatLabel(desc.Label, "uniforms"),
				Size:     uint64(m.layout.UniformSize),
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     slices.Clone(m.uniformData),
				Retained: desc.Retained,
			})
			if initErr != nil {
				return
			}
			m.uniformTrackID = trackGPUResource(cx, GPUResource{
				Label: customMatLabel(desc.Label, "uniforms"),
				Kind:  GPUResourceBuffer,
				Bytes: m.uniformBuf.Size(),
				Owner: "custom_material",
			})
		}

		var group0Layout *gpu.BindGroupLayout
		if desc.CameraLayout != nil {
			if !desc.CameraLayout.Valid() {
				initErr = &CustomMaterialError{
					Material: desc.Label,
					Message:  "CameraLayout is not valid",
				}
				return
			}
			group0Layout = desc.CameraLayout
		} else if prep.usesCameraGroup {
			m.ownGroup0Layout, initErr = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
				Label:    customMatLabel(desc.Label, "camera-layout"),
				Entries:  cameraGroupLayoutEntries(desc.Frame),
				Retained: desc.Retained,
			})
			if initErr != nil {
				return
			}
			group0Layout = m.ownGroup0Layout
		}

		for _, l := range []*gpu.BindGroupLayout{desc.DrawLayout, desc.ExtraLayout} {
			if l != nil && !l.Valid() {
				initErr = &CustomMaterialError{Material: desc.Label, Message: "DrawLayout or ExtraLayout is not valid"}
				return
			}
		}

		matEntries := materialLayoutEntries(prep)
		var layouts []*gpu.BindGroupLayout
		// Group 1 needs a layout (empty when the material declares no parameters) whenever a later group is used.
		if len(matEntries) > 0 || desc.DrawLayout != nil {
			if group0Layout == nil {
				m.ownGroup0Layout, initErr = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
					Label:    customMatLabel(desc.Label, "empty-group0"),
					Retained: desc.Retained,
				})
				if initErr != nil {
					return
				}
				group0Layout = m.ownGroup0Layout
			}
			m.matLayout, initErr = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
				Label:    customMatLabel(desc.Label, "params-layout"),
				Entries:  matEntries,
				Retained: desc.Retained,
			})
			if initErr != nil {
				return
			}
			if initErr = m.selectBindGroup(dev); initErr != nil {
				return
			}
			layouts = []*gpu.BindGroupLayout{group0Layout, m.matLayout}
			if desc.DrawLayout != nil {
				layouts = append(layouts, desc.DrawLayout)
			}
			if desc.ExtraLayout != nil {
				layouts = append(layouts, desc.ExtraLayout)
			}
		} else if group0Layout != nil {
			layouts = []*gpu.BindGroupLayout{group0Layout}
		}

		pdesc := buildCustomPipelineDesc(dev, desc, prep, mod, layouts)
		m.colorTargets = cloneColorTargetStates(pdesc.Targets)
		for _, ct := range m.colorTargets {
			if blendStateUsesConstant(ct.Blend) {
				m.renderState.HasBlendConstant = true
				break
			}
		}
		m.pipeline, initErr = dev.CreatePipeline(cx, pdesc)
		if initErr != nil {
			initErr = &CustomMaterialError{
				Material: desc.Label,
				Message:  "create pipeline failed",
				Err:      initErr,
			}
			return
		}
		m.pipelineTrackID = trackGPUPipeline(cx, pdesc.Label, "custom_material")
		m.layouts = layouts
		if cx != nil {
			cx.Cleanup(func() {
				_ = m.Close()
			})
		}
	})
	if initErr != nil {
		cleanupOnErr()
		return nil, initErr
	}

	m.uniformDirty = false
	m.bindGroupDirty = false
	return m, nil
}

// SetFloat sets a declared [ParamFloat] parameter.
func (m *CustomMaterial) SetFloat(name string, v float32) error {
	return m.markUniform(m.writeFloat(m.uniformBytes(), name, v))
}

// SetVec2 sets a declared [ParamVec2] parameter.
func (m *CustomMaterial) SetVec2(name string, v math3d.Vec2) error {
	return m.markUniform(m.writeVec2(m.uniformBytes(), name, v))
}

// SetVec3 sets a declared [ParamVec3] parameter.
func (m *CustomMaterial) SetVec3(name string, v math3d.Vec3) error {
	return m.markUniform(m.writeVec3(m.uniformBytes(), name, v))
}

// SetVec4 sets a declared [ParamVec4] or [ParamColor] parameter.
func (m *CustomMaterial) SetVec4(name string, v math3d.Vec4) error {
	return m.markUniform(m.writeVec4(m.uniformBytes(), name, v))
}

// SetColor sets a declared [ParamColor] parameter from an sRGB [core.Color], normalized into [0, 1] RGBA float32 components.
func (m *CustomMaterial) SetColor(name string, c core.Color) error {
	return m.markUniform(m.writeColor(m.uniformBytes(), name, c))
}

// SetInt sets a declared [ParamInt] parameter.
func (m *CustomMaterial) SetInt(name string, v int32) error {
	return m.markUniform(m.writeInt(m.uniformBytes(), name, v))
}

// SetBool sets a declared [ParamBool] parameter (encoded as u32 1 or 0).
func (m *CustomMaterial) SetBool(name string, v bool) error {
	return m.markUniform(m.writeBool(m.uniformBytes(), name, v))
}

// uniformBytes returns m's CPU-side uniform block, or nil for a nil material, whose writes then fail in lookupParam.
func (m *CustomMaterial) uniformBytes() []byte {
	if m == nil {
		return nil
	}
	return m.uniformData
}

// markUniform records that a write changed m's uniform block, so the next Sync uploads it, and returns the write's error.
func (m *CustomMaterial) markUniform(changed bool, err error) error {
	if changed {
		m.uniformDirty = true
	}
	return err
}

// writeFloat validates v for the [ParamFloat] parameter named name and writes it into data, a uniform block laid out as m's. It reports whether the bytes changed.
func (m *CustomMaterial) writeFloat(data []byte, name string, v float32) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamFloat)
	if err != nil {
		return false, err
	}
	if err := checkFiniteRange(m.label, p, float64(v)); err != nil {
		return false, err
	}
	return putParamF32(data, pl.Offset, v), nil
}

// writeVec2 is writeFloat for a [ParamVec2] parameter.
func (m *CustomMaterial) writeVec2(data []byte, name string, v math3d.Vec2) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamVec2)
	if err != nil {
		return false, err
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y)); err != nil {
		return false, err
	}
	return putParamF32s(data, pl.Offset, v.X, v.Y), nil
}

// writeVec3 is writeFloat for a [ParamVec3] parameter.
func (m *CustomMaterial) writeVec3(data []byte, name string, v math3d.Vec3) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamVec3)
	if err != nil {
		return false, err
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y), float64(v.Z)); err != nil {
		return false, err
	}
	return putParamF32s(data, pl.Offset, v.X, v.Y, v.Z), nil
}

// writeVec4 is writeFloat for a [ParamVec4] or [ParamColor] parameter.
func (m *CustomMaterial) writeVec4(data []byte, name string, v math3d.Vec4) (bool, error) {
	if m == nil || m.closed {
		return false, &CustomMaterialError{Message: "material is nil or closed"}
	}
	idx, ok := m.byName[name]
	if !ok {
		return false, &CustomMaterialError{Material: m.label, Param: name, Message: "unknown parameter"}
	}
	p := m.params[idx]
	if p.Kind != ParamVec4 && p.Kind != ParamColor {
		return false, &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  fmt.Sprintf("parameter has kind %s, cannot set as vec4", p.Kind),
		}
	}
	if err := checkFiniteRange(m.label, p, float64(v.X), float64(v.Y), float64(v.Z), float64(v.W)); err != nil {
		return false, err
	}
	return putParamF32s(data, m.layout.Params[idx].Offset, v.X, v.Y, v.Z, v.W), nil
}

// writeColor is writeFloat for a [ParamColor] parameter set from an sRGB [core.Color].
func (m *CustomMaterial) writeColor(data []byte, name string, c core.Color) (bool, error) {
	_, pl, err := m.lookupParam(name, ParamColor)
	if err != nil {
		return false, err
	}
	rgba := colorToVec4(c)
	return putParamF32s(data, pl.Offset, rgba.X, rgba.Y, rgba.Z, rgba.W), nil
}

// writeInt is writeFloat for a [ParamInt] parameter.
func (m *CustomMaterial) writeInt(data []byte, name string, v int32) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamInt)
	if err != nil {
		return false, err
	}
	if err := checkFiniteRange(m.label, p, float64(v)); err != nil {
		return false, err
	}
	return putParamU32(data, pl.Offset, uint32(v)), nil
}

// writeBool is writeFloat for a [ParamBool] parameter, encoded as u32 1 or 0.
func (m *CustomMaterial) writeBool(data []byte, name string, v bool) (bool, error) {
	_, pl, err := m.lookupParam(name, ParamBool)
	if err != nil {
		return false, err
	}
	var u uint32
	if v {
		u = 1
	}
	return putParamU32(data, pl.Offset, u), nil
}

// SetMat3 sets a declared [ParamMat3] parameter using WGSL/std140 column-major layout (3 columns padded to 16-byte stride = 48 bytes).
func (m *CustomMaterial) SetMat3(name string, v math3d.Mat3) error {
	return m.markUniform(m.writeMat3(m.uniformBytes(), name, v))
}

// SetMat4 sets a declared [ParamMat4] parameter using WGSL/std140 column-major layout (64 bytes).
func (m *CustomMaterial) SetMat4(name string, v math3d.Mat4) error {
	return m.markUniform(m.writeMat4(m.uniformBytes(), name, v))
}

// writeMat3 is writeFloat for a [ParamMat3] parameter.
func (m *CustomMaterial) writeMat3(data []byte, name string, v math3d.Mat3) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamMat3)
	if err != nil {
		return false, err
	}
	if err := checkMatFinite(m.label, p, v[:]); err != nil {
		return false, err
	}
	return encodeMat3Std140(data[pl.Offset:pl.Offset+48], v), nil
}

// writeMat4 is writeFloat for a [ParamMat4] parameter.
func (m *CustomMaterial) writeMat4(data []byte, name string, v math3d.Mat4) (bool, error) {
	p, pl, err := m.lookupParam(name, ParamMat4)
	if err != nil {
		return false, err
	}
	if err := checkMatFinite(m.label, p, v[:]); err != nil {
		return false, err
	}
	return encodeMat4Std140(data[pl.Offset:pl.Offset+64], v), nil
}

// SetStorageBuffer binds a read-only storage [*gpu.Buffer] to a declared [ParamStorageBuffer] parameter. Passing nil resets the slot to the material's minimal zero-filled fallback storage buffer so bind groups remain valid. Call [CustomMaterial.Sync] before drawing to apply the updated bind group.
func (m *CustomMaterial) SetStorageBuffer(name string, buf *gpu.Buffer) error {
	_, _, err := m.lookupParam(name, ParamStorageBuffer)
	if err != nil {
		return err
	}
	slot := m.storageSlots[name]
	if buf != nil {
		if !buf.Valid() {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "storage buffer is not valid",
			}
		}
		if buf.Usage()&gpu.UsageStorage == 0 {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "storage buffer must be created with gpu.UsageStorage",
			}
		}
		if buf.Size() == 0 {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "storage buffer size must be positive",
			}
		}
	}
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

// SetTexture binds tex and samp to a declared [ParamTexture] parameter. Passing a nil tex resets the slot to its 1x1 fallback texture; passing a nil samp uses the material's default linear-repeat sampler. Call [CustomMaterial.Sync] before drawing to upload the updated bind group.
func (m *CustomMaterial) SetTexture(name string, tex *GPUTexture, samp *GPUSampler) error {
	_, _, err := m.lookupParam(name, ParamTexture)
	if err != nil {
		return err
	}
	slot := m.texSlots[name]
	if tex != nil && !tex.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "texture is not valid",
			Err:      ErrInvalidTexture,
		}
	}
	if tex.IsArray() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "a texture array cannot be bound to a texture_2d parameter",
			Err:      ErrInvalidTexture,
		}
	}
	if tex != nil && tex.Format().IsDepthStencil() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  fmt.Sprintf("depth/stencil texture format %s cannot be bound to ParamTexture; use ParamDepthTexture", tex.Format()),
			Err:      ErrInvalidTexture,
		}
	}
	if err := m.validateRegularSampler(name, samp); err != nil {
		return err
	}
	targetTex := m.defaultTex[slot]
	if tex != nil {
		targetTex = tex.Texture()
	}
	targetSamp := m.defaultSlotSamp[slot]
	if samp != nil {
		targetSamp = samp.Sampler()
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

// SetTexture3D binds a 3D volume texture to a declared [ParamTexture3D] parameter using the material's default linear-repeat sampler. Passing nil resets the slot to its 1x1x1 fallback volume texture. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTexture3D(name string, tex *GPUTexture3D) error {
	return m.SetTexture3DWithSampler(name, tex, nil)
}

// SetTexture3DWithSampler binds a 3D volume texture and optional sampler to a declared [ParamTexture3D] parameter. Passing a nil tex resets the slot to its 1x1x1 fallback volume texture; passing a nil samp uses the material's default linear-repeat sampler. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTexture3DWithSampler(name string, tex *GPUTexture3D, samp *GPUSampler) error {
	_, _, err := m.lookupParam(name, ParamTexture3D)
	if err != nil {
		return err
	}
	slot := m.texSlots[name]
	if tex != nil && !tex.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "3D texture is not valid",
			Err:      ErrInvalidTexture,
		}
	}
	if err := m.validateRegularSampler(name, samp); err != nil {
		return err
	}
	targetTex := m.defaultTex[slot]
	if tex != nil {
		targetTex = tex.Texture()
	}
	targetSamp := m.defaultSlotSamp[slot]
	if samp != nil {
		targetSamp = samp.Sampler()
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

// SetTexture2DArray binds a 2D texture array to a declared [ParamTexture2DArray] parameter using the material's default linear-repeat sampler. Passing nil resets the slot to its 1x1x1 fallback 2D array texture. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTexture2DArray(name string, tex *GPUTexture2DArray) error {
	return m.SetTexture2DArrayWithSampler(name, tex, nil)
}

// SetTexture2DArrayWithSampler binds a 2D texture array and optional sampler to a declared [ParamTexture2DArray] parameter. Passing a nil tex resets the slot to its 1x1x1 fallback 2D array texture; passing a nil samp uses the material's default linear-repeat sampler. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTexture2DArrayWithSampler(name string, tex *GPUTexture2DArray, samp *GPUSampler) error {
	_, _, err := m.lookupParam(name, ParamTexture2DArray)
	if err != nil {
		return err
	}
	slot := m.texSlots[name]
	if tex != nil && !tex.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "2D array texture is not valid",
			Err:      ErrInvalidTexture,
		}
	}
	if tex != nil && tex.Format().IsDepthStencil() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  fmt.Sprintf("depth/stencil texture format %s cannot be bound to ParamTexture2DArray", tex.Format()),
			Err:      ErrInvalidTexture,
		}
	}
	if err := m.validateRegularSampler(name, samp); err != nil {
		return err
	}
	targetTex := m.defaultTex[slot]
	if tex != nil {
		targetTex = tex.Texture()
	}
	targetSamp := m.defaultSlotSamp[slot]
	if samp != nil {
		targetSamp = samp.Sampler()
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

// SetTextureCube binds a cubemap to a declared [ParamTextureCube] parameter using tex's own clamp-to-edge sampler (or the material's default clamp-to-edge sampler when tex is nil). Passing nil resets the slot to its 1x1x6 fallback cubemap. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTextureCube(name string, tex *GPUCubemap) error {
	return m.SetTextureCubeWithSampler(name, tex, nil)
}

// SetTextureCubeWithSampler binds a cubemap and optional sampler to a declared [ParamTextureCube] parameter. Passing a nil tex resets the slot to its 1x1x6 fallback cubemap; passing a nil samp uses tex's sampler when tex is non-nil, or the material's default clamp-to-edge sampler otherwise. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetTextureCubeWithSampler(name string, tex *GPUCubemap, samp *GPUSampler) error {
	_, _, err := m.lookupParam(name, ParamTextureCube)
	if err != nil {
		return err
	}
	slot := m.texSlots[name]
	if tex != nil && !tex.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "cubemap texture is not valid",
			Err:      ErrInvalidCubemap,
		}
	}
	if err := m.validateRegularSampler(name, samp); err != nil {
		return err
	}
	targetTex := m.defaultTex[slot]
	targetSamp := m.defaultSlotSamp[slot]
	if tex != nil {
		targetTex = tex.Texture()
		if texSamp := tex.Sampler(); texSamp != nil && texSamp.Valid() {
			targetSamp = texSamp
		}
	}
	if samp != nil {
		targetSamp = samp.Sampler()
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

// SetDepthTexture binds a single-sampled depth [*GPUTexture] (such as [RenderTexture.DepthGPUTexture]) to a declared [ParamDepthTexture] parameter using the parameter's default nearest-clamp or comparison sampler. Passing nil resets the slot to its 1x1 fallback depth texture. Rejects non-depth formats cleanly. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetDepthTexture(name string, tex *GPUTexture) error {
	return m.SetDepthTextureWithSampler(name, tex, nil)
}

// SetDepthTextureWithSampler binds a single-sampled depth [*GPUTexture] and optional sampler to a declared [ParamDepthTexture] parameter. Passing a nil tex resets the slot to its 1x1 fallback depth texture; passing a nil samp uses the parameter's default nearest-clamp or comparison sampler. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetDepthTextureWithSampler(name string, tex *GPUTexture, samp *GPUSampler) error {
	if _, _, err := m.lookupParam(name, ParamDepthTexture); err != nil {
		return err
	}
	if tex == nil {
		return m.SetRawDepthTextureWithSampler(name, nil, samp)
	}
	if !tex.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "depth texture is not valid",
			Err:      ErrInvalidTexture,
		}
	}
	return m.SetRawDepthTextureWithSampler(name, tex.Texture(), samp)
}

// SetRawDepthTexture binds a raw single-sampled depth [*gpu.Texture] (such as [RenderTexture.DepthTexture]) to a declared [ParamDepthTexture] parameter using the parameter's default nearest-clamp or comparison sampler. Passing nil resets the slot to its 1x1 fallback depth texture. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetRawDepthTexture(name string, tex *gpu.Texture) error {
	return m.SetRawDepthTextureWithSampler(name, tex, nil)
}

// SetRawDepthTextureWithSampler binds a raw single-sampled depth [*gpu.Texture] and optional sampler to a declared [ParamDepthTexture] parameter. Rejects color textures, non-2D textures, multisampled depth textures, and samplers whose comparison mode does not match the parameter's [ShaderParamDesc.Compare] configuration. Call [CustomMaterial.Sync] before drawing.
func (m *CustomMaterial) SetRawDepthTextureWithSampler(name string, tex *gpu.Texture, samp *GPUSampler) error {
	p, _, err := m.lookupParam(name, ParamDepthTexture)
	if err != nil {
		return err
	}
	slot := m.texSlots[name]
	if tex != nil {
		if err := validateSampleableDepthTexture(tex); err != nil {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  err.Error(),
				Err:      err,
			}
		}
	}
	if samp != nil {
		if !samp.Valid() {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "sampler is not valid",
				Err:      ErrInvalidSampler,
			}
		}
		wantCmp := usesComparisonSampler(p.Compare)
		gotCmp := samp.Options().Compare != gpu.CompareUndefined
		if wantCmp && !gotCmp {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "comparison depth parameter requires a comparison sampler (SamplerOptions.Compare != CompareUndefined)",
				Err:      ErrInvalidSampler,
			}
		}
		if !wantCmp && gotCmp {
			return &CustomMaterialError{
				Material: m.label,
				Param:    name,
				Message:  "non-comparison depth parameter requires a regular sampler (SamplerOptions.Compare == CompareUndefined)",
				Err:      ErrInvalidSampler,
			}
		}
	}
	targetTex := m.defaultTex[slot]
	if tex != nil {
		targetTex = tex
	}
	targetSamp := m.defaultSlotSamp[slot]
	if samp != nil {
		targetSamp = samp.Sampler()
	}
	if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
		m.boundTex[slot] = targetTex
		m.boundSamp[slot] = targetSamp
		m.bindGroupDirty = true
	}
	return nil
}

func (m *CustomMaterial) validateRegularSampler(name string, samp *GPUSampler) error {
	if samp == nil {
		return nil
	}
	if !samp.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "sampler is not valid",
			Err:      ErrInvalidSampler,
		}
	}
	if samp.Options().Compare != gpu.CompareUndefined {
		return &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "comparison sampler cannot be bound to a non-comparison texture parameter",
			Err:      ErrInvalidSampler,
		}
	}
	return nil
}

// ApplyMap validates and applies a batch of named parameters atomically (in deterministic sorted key order). If any key is unknown or has an incompatible type or out-of-range value, no parameter is mutated and an error wrapping [ErrInvalidCustomMaterial] is returned.
func (m *CustomMaterial) ApplyMap(values map[string]any) error {
	if m == nil || m.closed {
		return &CustomMaterialError{Message: "material is nil or closed"}
	}
	ops, err := m.parseParamOps(values)
	if err != nil {
		return err
	}
	for _, op := range ops {
		switch op.kind {
		case ParamTexture, ParamTexture3D, ParamTexture2DArray, ParamTextureCube, ParamDepthTexture:
			slot := m.texSlots[m.params[op.idx].Name]
			targetTex := op.rawTex
			if targetTex == nil {
				targetTex = m.defaultTex[slot]
			}
			targetSamp := op.rawSamp
			if targetSamp == nil {
				targetSamp = m.defaultSlotSamp[slot]
			}
			if m.boundTex[slot] != targetTex || m.boundSamp[slot] != targetSamp {
				m.boundTex[slot] = targetTex
				m.boundSamp[slot] = targetSamp
				m.bindGroupDirty = true
			}
		case ParamStorageBuffer:
			slot := m.storageSlots[m.params[op.idx].Name]
			target := op.buf
			if target == nil {
				target = m.fallbackStorage
			}
			if m.boundStorage[slot] != target {
				m.boundStorage[slot] = target
				m.bindGroupDirty = true
			}
		default:
			if m.writeUniformOp(m.uniformData, op) {
				m.uniformDirty = true
			}
		}
	}
	return nil
}

// customParamOp is one validated parameter write of an ApplyMap batch. rawTex and rawSamp are a texture parameter's texture and, for a cubemap, its own sampler; nil selects the slot's defaults.
type customParamOp struct {
	idx     int
	kind    ShaderParamKind
	f4      [4]float32
	m3      math3d.Mat3
	m4      math3d.Mat4
	i32     int32
	b       bool
	rawTex  *gpu.Texture
	rawSamp *gpu.Sampler
	buf     *gpu.Buffer
}

// parseParamOps validates values against m's declared parameters and returns their writes in sorted key order, or the first key's error.
func (m *CustomMaterial) parseParamOps(values map[string]any) ([]customParamOp, error) {
	if len(values) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	ops := make([]customParamOp, 0, len(keys))
	for _, k := range keys {
		idx, ok := m.byName[k]
		if !ok {
			return nil, &CustomMaterialError{Material: m.label, Param: k, Message: "unknown parameter"}
		}
		p := m.params[idx]
		val := values[k]
		op := customParamOp{idx: idx, kind: p.Kind}
		switch p.Kind {
		case ParamFloat:
			f, err := coerceFloat32(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.f4[0] = f
		case ParamVec2:
			v, err := coerceVec2(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.f4[0], op.f4[1] = v.X, v.Y
		case ParamVec3:
			v, err := coerceVec3(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.f4[0], op.f4[1], op.f4[2] = v.X, v.Y, v.Z
		case ParamVec4:
			v, err := coerceVec4(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.f4[0], op.f4[1], op.f4[2], op.f4[3] = v.X, v.Y, v.Z, v.W
		case ParamColor:
			v, err := coerceColor(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.f4[0], op.f4[1], op.f4[2], op.f4[3] = v.X, v.Y, v.Z, v.W
		case ParamInt:
			iv, err := coerceInt32(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.i32 = iv
		case ParamBool:
			bv, ok := val.(bool)
			if !ok {
				return nil, &CustomMaterialError{
					Material: m.label,
					Param:    p.Name,
					Message:  fmt.Sprintf("expected bool, got %T", val),
				}
			}
			op.b = bv
		case ParamMat3:
			mv, err := coerceMat3(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.m3 = mv
		case ParamMat4:
			mv, err := coerceMat4(m.label, p, val)
			if err != nil {
				return nil, err
			}
			op.m4 = mv
		case ParamTexture:
			if val != nil {
				tex, ok := val.(*GPUTexture)
				if !ok {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("expected *GPUTexture or nil, got %T", val),
					}
				}
				if tex != nil && !tex.Valid() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  "texture is not valid",
						Err:      ErrInvalidTexture,
					}
				}
				if tex.IsArray() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  "a texture array cannot be bound to a texture_2d parameter",
						Err:      ErrInvalidTexture,
					}
				}
				if tex != nil && tex.Format().IsDepthStencil() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("depth/stencil texture format %s cannot be bound to ParamTexture; use ParamDepthTexture", tex.Format()),
						Err:      ErrInvalidTexture,
					}
				}
				if tex != nil {
					op.rawTex = tex.Texture()
				}
			}
		case ParamTexture3D:
			if val != nil {
				tex, ok := val.(*GPUTexture3D)
				if !ok {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("expected *GPUTexture3D or nil, got %T", val),
					}
				}
				if tex != nil && !tex.Valid() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  "3D texture is not valid",
						Err:      ErrInvalidTexture,
					}
				}
				if tex != nil {
					op.rawTex = tex.Texture()
				}
			}
		case ParamTexture2DArray:
			if val != nil {
				tex, ok := val.(*GPUTexture2DArray)
				if !ok {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("expected *GPUTexture2DArray or nil, got %T", val),
					}
				}
				if tex != nil && !tex.Valid() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  "2D array texture is not valid",
						Err:      ErrInvalidTexture,
					}
				}
				if tex != nil && tex.Format().IsDepthStencil() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("depth/stencil texture format %s cannot be bound to ParamTexture2DArray", tex.Format()),
						Err:      ErrInvalidTexture,
					}
				}
				if tex != nil {
					op.rawTex = tex.Texture()
				}
			}
		case ParamTextureCube:
			if val != nil {
				tex, ok := val.(*GPUCubemap)
				if !ok {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("expected *GPUCubemap or nil, got %T", val),
					}
				}
				if tex != nil && !tex.Valid() {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  "cubemap texture is not valid",
						Err:      ErrInvalidCubemap,
					}
				}
				if tex != nil {
					op.rawTex = tex.Texture()
					if s := tex.Sampler(); s != nil && s.Valid() {
						op.rawSamp = s
					}
				}
			}
		case ParamDepthTexture:
			switch tex := val.(type) {
			case nil:
			case *GPUTexture:
				if tex != nil {
					if !tex.Valid() {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: "depth texture is not valid", Err: ErrInvalidTexture}
					}
					if err := validateSampleableDepthTexture(tex.Texture()); err != nil {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: err.Error(), Err: err}
					}
					op.rawTex = tex.Texture()
				}
			case *gpu.Texture:
				if tex != nil {
					if err := validateSampleableDepthTexture(tex); err != nil {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: err.Error(), Err: err}
					}
					op.rawTex = tex
				}
			default:
				return nil, &CustomMaterialError{
					Material: m.label,
					Param:    p.Name,
					Message:  fmt.Sprintf("expected *GPUTexture, *gpu.Texture, or nil, got %T", val),
				}
			}
		case ParamStorageBuffer:
			if val != nil {
				buf, ok := val.(*gpu.Buffer)
				if !ok {
					return nil, &CustomMaterialError{
						Material: m.label,
						Param:    p.Name,
						Message:  fmt.Sprintf("expected *gpu.Buffer or nil, got %T", val),
					}
				}
				if buf != nil {
					if !buf.Valid() {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: "storage buffer is not valid"}
					}
					if buf.Usage()&gpu.UsageStorage == 0 {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: "storage buffer must be created with gpu.UsageStorage"}
					}
					if buf.Size() == 0 {
						return nil, &CustomMaterialError{Material: m.label, Param: p.Name, Message: "storage buffer size must be positive"}
					}
				}
				op.buf = buf
			}
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// writeUniformOp writes an op other than a texture or storage buffer into data, a uniform block laid out as m's, and reports whether the bytes changed.
func (m *CustomMaterial) writeUniformOp(data []byte, op customParamOp) bool {
	off := m.layout.Params[op.idx].Offset
	switch op.kind {
	case ParamFloat:
		return putParamF32(data, off, op.f4[0])
	case ParamVec2:
		return putParamF32s(data, off, op.f4[0], op.f4[1])
	case ParamVec3:
		return putParamF32s(data, off, op.f4[0], op.f4[1], op.f4[2])
	case ParamVec4, ParamColor:
		return putParamF32s(data, off, op.f4[0], op.f4[1], op.f4[2], op.f4[3])
	case ParamInt:
		return putParamU32(data, off, uint32(op.i32))
	case ParamBool:
		var u uint32
		if op.b {
			u = 1
		}
		return putParamU32(data, off, u)
	case ParamMat3:
		return encodeMat3Std140(data[off:off+48], op.m3)
	case ParamMat4:
		return encodeMat4Std140(data[off:off+64], op.m4)
	}
	return false
}

// putParamU32 writes v little-endian at data[off:] and reports whether the bytes changed.
func putParamU32(data []byte, off int, v uint32) bool {
	if binary.LittleEndian.Uint32(data[off:]) == v {
		return false
	}
	binary.LittleEndian.PutUint32(data[off:], v)
	return true
}

// putParamF32 writes v little-endian at data[off:] and reports whether the bytes changed.
func putParamF32(data []byte, off int, v float32) bool {
	return putParamU32(data, off, math.Float32bits(v))
}

// putParamF32s writes vs as consecutive float32 values from data[off:] and reports whether any bytes changed.
func putParamF32s(data []byte, off int, vs ...float32) bool {
	changed := false
	for i, v := range vs {
		if putParamF32(data, off+4*i, v) {
			changed = true
		}
	}
	return changed
}

// BeginFrame releases any bind groups retired when textures or storage buffers were swapped in previous frames so commands recorded in an earlier encoder never reference destroyed GPU objects.
func (m *CustomMaterial) BeginFrame() {
	if m == nil || m.closed {
		return
	}
	m.flushRetiredBGs()
	m.frameStarted = true
}

func (m *CustomMaterial) flushRetiredBGs() {
	for _, bg := range m.retiredBGs {
		if bg != nil {
			_ = bg.Close()
		}
	}
	m.retiredBGs = m.retiredBGs[:0]
}

func (m *CustomMaterial) retireBindGroup(bg *gpu.BindGroup) {
	if bg == nil {
		return
	}
	m.retiredBGs = append(m.retiredBGs, bg)
	if !m.frameStarted && len(m.retiredBGs) > customRetiredBindGroupCap {
		if old := m.retiredBGs[0]; old != nil {
			_ = old.Close()
		}
		m.retiredBGs = slices.Delete(m.retiredBGs, 0, 1)
	}
}

// Sync uploads dirty uniform bytes to the GPU uniform buffer and, when texture bindings changed, switches to the @group(1) bind group for the new textures and samplers. The material keeps bind groups for its 8 most recently bound combinations, so alternating between a few textures (a flipbook, a ping-pong render target) creates no new GPU objects once each combination has been bound. When nothing is dirty it returns nil with zero allocations.
func (m *CustomMaterial) Sync(dev *gpu.Device) error {
	if m == nil || m.closed {
		return &CustomMaterialError{Message: "material is nil or closed"}
	}
	if !m.uniformDirty && !m.bindGroupDirty {
		return nil
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !m.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material resources are not valid"}
	}
	if m.uniformDirty && m.uniformBuf != nil {
		dev.WriteBuffer(m.uniformBuf, 0, m.uniformData)
		m.uniformDirty = false
	}
	if m.bindGroupDirty && m.matLayout != nil {
		if err := m.selectBindGroup(dev); err != nil {
			return err
		}
		m.bindGroupDirty = false
	}
	return nil
}

// selectBindGroup makes m.bindGroup the bind group for the currently bound textures, samplers, and storage buffers, reusing a cached one when that combination was bound recently and creating it otherwise. Cached bind groups whose resources were closed or evicted are retired until [CustomMaterial.BeginFrame] or [CustomMaterial.Close] rather than closed mid-encoder.
func (m *CustomMaterial) selectBindGroup(dev *gpu.Device) error {
	found := -1
	for i := 0; i < len(m.bindGroups); i++ {
		e := m.bindGroups[i]
		if !e.live() {
			m.retireBindGroup(e.bg)
			m.bindGroups = slices.Delete(m.bindGroups, i, i+1)
			i--
			continue
		}
		if slices.Equal(e.tex, m.boundTex) && slices.Equal(e.samp, m.boundSamp) && slices.Equal(e.storage, m.boundStorage) {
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
	bg, err := m.createBindGroup(dev)
	if err != nil {
		return err
	}
	if len(m.bindGroups) >= customBindGroupCacheSize {
		m.retireBindGroup(m.bindGroups[0].bg)
		m.bindGroups = slices.Delete(m.bindGroups, 0, 1)
	}
	m.bindGroups = append(m.bindGroups, customBindGroup{
		tex:     slices.Clone(m.boundTex),
		samp:    slices.Clone(m.boundSamp),
		storage: slices.Clone(m.boundStorage),
		bg:      bg,
	})
	m.bindGroup = bg
	return nil
}

// live reports whether e's bind group and every texture, sampler, and storage buffer it references are still open.
func (e customBindGroup) live() bool {
	if !e.bg.Valid() {
		return false
	}
	for _, t := range e.tex {
		if !t.Valid() {
			return false
		}
	}
	for _, s := range e.samp {
		if !s.Valid() {
			return false
		}
	}
	for _, b := range e.storage {
		if !b.Valid() {
			return false
		}
	}
	return true
}

// Update is an alias for [CustomMaterial.Sync].
func (m *CustomMaterial) Update(dev *gpu.Device) error {
	return m.Sync(dev)
}

// Bind sets the material's pipeline and, when it has one, binds its @group(1) bind group on pass. The caller binds group 0 (the camera) and, when the material was created with DrawLayout or ExtraLayout, groups 2 and 3. It records nothing when the material is invalid.
func (m *CustomMaterial) Bind(pass *gpu.RenderPass) {
	if pass == nil || !m.Valid() {
		return
	}
	pass.SetPipeline(m.pipeline)
	m.renderState.ApplyPassState(pass)
	if m.bindGroup != nil {
		pass.SetBindGroup(CustomMaterialGroup, m.bindGroup)
	}
}

// Draw binds the material on pass and draws mesh. It records nothing if the material or mesh is invalid, or if the material was compiled with [CustomShaderDesc].InstanceLayouts or a non-[MeshVertexLayout] [CustomShaderDesc].VertexLayout (use [CustomMaterial.DrawInstanced], [CustomMaterial.DrawColoredInstanced], [CustomMaterial.DrawInstancedGeometry], or [CustomMaterial.BindInstanced] instead), or if it declares [CustomShaderDesc].VertexInputs, which [CustomMaterial.DrawWithInputs] draws.
func (m *CustomMaterial) Draw(pass *gpu.RenderPass, mesh *GPUMesh) {
	if pass == nil || !m.Valid() || !mesh.Valid() || len(m.instanceLayouts) > 0 || m.meshLayoutKind != instancedMeshStandard || len(m.vertexInputs) > 0 {
		return
	}
	m.Bind(pass)
	mesh.Draw(pass)
}

// VertexLayout returns a copy of the slot 0 per-vertex layout compiled into m's pipeline.
func (m *CustomMaterial) VertexLayout() gpu.VertexBufferLayout {
	if m == nil {
		return gpu.VertexBufferLayout{}
	}
	return cloneVertexBufferLayout(m.vertexLayout)
}

// InstanceLayouts returns cloned copies of the [InstanceStreamLayout] slots (1..N) compiled into m's pipeline, or nil when m is non-instanced.
func (m *CustomMaterial) InstanceLayouts() []InstanceStreamLayout {
	if m == nil || len(m.instanceLayouts) == 0 {
		return nil
	}
	out := make([]InstanceStreamLayout, len(m.instanceLayouts))
	for i, l := range m.instanceLayouts {
		out[i] = l.Clone()
	}
	return out
}

func (m *CustomMaterial) validateInstanceBuffers(instanceBuffers []*InstancedAttributeBuffer) (uint32, error) {
	if len(m.instanceLayouts) == 0 {
		return 0, &CustomMaterialError{
			Material: m.label,
			Message:  "material declares no InstanceLayouts; set CustomShaderDesc.InstanceLayouts for instanced drawing",
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	if len(instanceBuffers) != len(m.instanceLayouts) {
		return 0, &CustomMaterialError{
			Material: m.label,
			Message:  fmt.Sprintf("got %d instance buffers, want %d", len(instanceBuffers), len(m.instanceLayouts)),
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	for i, buf := range instanceBuffers {
		if buf == nil || !buf.Valid() {
			return 0, &CustomMaterialError{
				Material: m.label,
				Message:  fmt.Sprintf("instance buffer %d is nil or invalid", i),
				Err:      ErrInvalidInstanceAttribute,
			}
		}
		if !buf.layout.Equal(m.instanceLayouts[i]) {
			return 0, &CustomMaterialError{
				Material: m.label,
				Message:  fmt.Sprintf("instance buffer %d layout does not match material InstanceLayouts[%d]", i, i),
				Err:      ErrInvalidInstanceAttribute,
			}
		}
	}
	count, err := resolveStreamsInstanceCount(instanceBuffers, false)
	if err != nil {
		return 0, &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
	}
	if err := validateStreamsRangeAndCapacity(instanceBuffers, 0, count); err != nil {
		return 0, &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
	}
	return count, nil
}

// BindInstanced validates instanceBuffers against m's declared [CustomShaderDesc].InstanceLayouts, binds m and slots 1..N on pass, and returns the common instance count. Callers with a custom [CustomShaderDesc].VertexLayout can then bind slot 0 and record their own instanced draw.
func (m *CustomMaterial) BindInstanced(pass *gpu.RenderPass, instanceBuffers ...*InstancedAttributeBuffer) (uint32, error) {
	if pass == nil {
		return 0, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !m.Valid() {
		return 0, &CustomMaterialError{Material: m.label, Message: "material is not valid"}
	}
	count, err := m.validateInstanceBuffers(instanceBuffers)
	if err != nil {
		return 0, err
	}
	m.Bind(pass)
	for i, buf := range instanceBuffers {
		pass.SetVertexBuffer(uint32(i+1), buf.buf, 0)
		buf.boundInFrame = true
	}
	return count, nil
}

// DrawInstanced validates mesh and instanceBuffers against m's compiled vertex and instance stream layouts, binds m, slot 0 (mesh), and slots 1..N (instanceBuffers), and records one instanced draw call on pass. If the common instance count is 0 it returns nil without recording a draw.
func (m *CustomMaterial) DrawInstanced(pass *gpu.RenderPass, mesh *GPUMesh, instanceBuffers ...*InstancedAttributeBuffer) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !m.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material is not valid"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if m.meshLayoutKind != instancedMeshStandard {
		return &CustomMaterialError{
			Material: m.label,
			Message:  "material VertexLayout does not match GPUMesh (MeshVertexLayout)",
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	count, err := m.validateInstanceBuffers(instanceBuffers)
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	m.Bind(pass)
	mesh.Bind(pass)
	for i, buf := range instanceBuffers {
		pass.SetVertexBuffer(uint32(i+1), buf.buf, 0)
		buf.boundInFrame = true
	}
	if mesh.indices != nil {
		pass.DrawIndexedInstanced(mesh.indexCount, count, 0, 0, 0)
		return nil
	}
	pass.DrawInstanced(mesh.vertexCount, count, 0, 0)
	return nil
}

// DrawColoredInstanced validates a [GPUColoredMesh] and instanceBuffers against a material compiled with [ColoredVertexLayout], binds slot 0 and slots 1..N, and records one instanced draw call on pass.
func (m *CustomMaterial) DrawColoredInstanced(pass *gpu.RenderPass, mesh *GPUColoredMesh, instanceBuffers ...*InstancedAttributeBuffer) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !m.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material is not valid"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU colored mesh"}
	}
	if m.meshLayoutKind != instancedMeshColored {
		return &CustomMaterialError{
			Material: m.label,
			Message:  "material VertexLayout does not match GPUColoredMesh (ColoredVertexLayout)",
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	count, err := m.validateInstanceBuffers(instanceBuffers)
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	m.Bind(pass)
	mesh.Bind(pass)
	for i, buf := range instanceBuffers {
		pass.SetVertexBuffer(uint32(i+1), buf.buf, 0)
		buf.boundInFrame = true
	}
	if mesh.indices != nil {
		pass.DrawIndexedInstanced(mesh.indexCount, count, 0, 0, 0)
		return nil
	}
	pass.DrawInstanced(mesh.vertexCount, count, 0, 0)
	return nil
}

// DrawInstancedGeometry validates geom against m's vertex and instance stream layouts, binds m, and draws geom on pass.
func (m *CustomMaterial) DrawInstancedGeometry(pass *gpu.RenderPass, geom *InstancedBufferGeometry) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !m.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material is not valid"}
	}
	if err := m.validateInstancedGeometry(geom); err != nil {
		return err
	}
	count, err := geom.InstanceCount()
	if err != nil {
		return &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
	}
	if count == 0 {
		return nil
	}
	if err := validateStreamsRangeAndCapacity(geom.streams, 0, count); err != nil {
		return &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
	}
	m.Bind(pass)
	geom.bindUnchecked(pass)
	geom.drawUnchecked(pass, 0, count)
	return nil
}

// DrawInstancedGeometryRange validates geom and [firstInstance, firstInstance+instanceCount) against m's vertex and instance stream layouts, binds m, and records one instanced draw call on pass.
func (m *CustomMaterial) DrawInstancedGeometryRange(pass *gpu.RenderPass, geom *InstancedBufferGeometry, firstInstance, instanceCount uint32) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !m.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material is not valid"}
	}
	if err := m.validateInstancedGeometry(geom); err != nil {
		return err
	}
	if geom.strictCount {
		if _, err := resolveStreamsInstanceCount(geom.streams, true); err != nil {
			return &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
		}
	}
	if err := validateStreamsRangeAndCapacity(geom.streams, firstInstance, instanceCount); err != nil {
		return &CustomMaterialError{Material: m.label, Message: err.Error(), Err: err}
	}
	if instanceCount == 0 {
		return nil
	}
	m.Bind(pass)
	geom.bindUnchecked(pass)
	geom.drawUnchecked(pass, firstInstance, instanceCount)
	return nil
}

func (m *CustomMaterial) validateInstancedGeometry(geom *InstancedBufferGeometry) error {
	if geom == nil || !geom.Valid() {
		return &CustomMaterialError{
			Material: m.label,
			Message:  "instanced geometry is nil or invalid",
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	if m.meshLayoutKind != geom.meshKind || !vertexBufferLayoutEqual(m.vertexLayout, geom.meshLayout) {
		return &CustomMaterialError{
			Material: m.label,
			Message:  "instanced geometry mesh vertex layout does not match material VertexLayout",
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	if len(m.instanceLayouts) != len(geom.streams) {
		return &CustomMaterialError{
			Material: m.label,
			Message:  fmt.Sprintf("instanced geometry has %d streams, material expects %d", len(geom.streams), len(m.instanceLayouts)),
			Err:      ErrInvalidInstanceAttribute,
		}
	}
	for i, s := range geom.streams {
		if !s.layout.Equal(m.instanceLayouts[i]) {
			return &CustomMaterialError{
				Material: m.label,
				Message:  fmt.Sprintf("instanced geometry stream %d layout does not match material InstanceLayouts[%d]", i, i),
				Err:      ErrInvalidInstanceAttribute,
			}
		}
	}
	return nil
}

func classifyCustomMeshLayout(vb gpu.VertexBufferLayout) instancedMeshKind {
	if vertexBufferLayoutEqual(vb, MeshVertexLayout()) {
		return instancedMeshStandard
	}
	if vertexBufferLayoutEqual(vb, ColoredVertexLayout()) {
		return instancedMeshColored
	}
	return instancedMeshCustom
}

// DrawWithInputs is [CustomMaterial.Draw] for a material that declares [CustomShaderDesc].VertexInputs: it binds inputs at [VertexInputSlot] and draws mesh. inputs must hold the material's inputs, in the same order, for mesh's vertex count; it records nothing when they do not, or when the material, mesh or inputs is invalid. A material without inputs takes nil inputs and draws as Draw does, so it records nothing for a material Draw does not draw either.
func (m *CustomMaterial) DrawWithInputs(pass *gpu.RenderPass, mesh *GPUMesh, inputs *GPUVertexInputs) {
	if pass == nil || !m.Valid() || !mesh.Valid() || len(m.instanceLayouts) > 0 || m.meshLayoutKind != instancedMeshStandard || !m.inputsMatch(mesh, inputs) {
		return
	}
	m.Bind(pass)
	drawMeshWithInputs(pass, mesh, inputs)
}

// inputsMatch reports whether inputs can feed m's declared vertex inputs for mesh: nil when m declares none, otherwise a valid buffer of the same inputs for mesh's vertex count.
func (m *CustomMaterial) inputsMatch(mesh *GPUMesh, inputs *GPUVertexInputs) bool {
	if len(m.vertexInputs) == 0 {
		return inputs == nil
	}
	return inputs.matches(m.vertexInputs, mesh.VertexCount())
}

// drawMeshWithInputs binds inputs, when not nil, at [VertexInputSlot] and draws mesh.
func drawMeshWithInputs(pass *gpu.RenderPass, mesh *GPUMesh, inputs *GPUVertexInputs) {
	if inputs != nil {
		pass.SetVertexBuffer(VertexInputSlot, inputs.buf, 0)
	}
	mesh.Draw(pass)
}

// VertexInputs returns a copy of the material's declared [CustomShaderDesc].VertexInputs.
func (m *CustomMaterial) VertexInputs() []VertexInput {
	if m == nil {
		return nil
	}
	return slices.Clone(m.vertexInputs)
}

// ShadowEntry returns the @vertex entry point shadow maps draw the material's meshes with (see [CustomShaderDesc].ShadowEntry), or "" when the material has none and its meshes cast the shadow of their own vertices through the maps' depth shaders.
func (m *CustomMaterial) ShadowEntry() string {
	if m == nil {
		return ""
	}
	return m.shadowEntry
}

// ParamOffset returns the std140 byte offset of the uniform parameter named name, or (0, false) if absent or not a uniform parameter.
func (m *CustomMaterial) ParamOffset(name string) (int, bool) {
	if m == nil {
		return 0, false
	}
	off, ok := m.layout.Offsets[name]
	return off, ok
}

// ParamStorageBinding returns the @group(1) storage buffer binding number for the [ParamStorageBuffer] parameter named name.
func (m *CustomMaterial) ParamStorageBinding(name string) (uint32, bool) {
	if m == nil {
		return 0, false
	}
	idx, found := m.byName[name]
	if !found || m.params[idx].Kind != ParamStorageBuffer {
		return 0, false
	}
	return m.layout.Params[idx].StorageBinding, true
}

// ParamBinding returns the @group(1) texture and sampler binding numbers for the texture parameter named name ([ParamTexture], [ParamTexture3D], [ParamTexture2DArray], [ParamTextureCube], or [ParamDepthTexture]).
func (m *CustomMaterial) ParamBinding(name string) (texBinding, samplerBinding uint32, ok bool) {
	if m == nil {
		return 0, 0, false
	}
	idx, found := m.byName[name]
	if !found || !m.params[idx].Kind.IsTexture() {
		return 0, 0, false
	}
	pl := m.layout.Params[idx]
	return pl.TextureBinding, pl.SamplerBinding, true
}

// Params returns a copy of the material's declared parameters.
func (m *CustomMaterial) Params() []ShaderParamDesc {
	if m == nil {
		return nil
	}
	return slices.Clone(m.params)
}

// UniformSize returns the byte size of the material's std140 uniform buffer (a multiple of 16, or 0 when the material declares no uniform parameters).
func (m *CustomMaterial) UniformSize() int {
	if m == nil {
		return 0
	}
	return m.layout.UniformSize
}

// UniformBytes returns a copy of the current CPU-side std140 uniform buffer.
func (m *CustomMaterial) UniformBytes() []byte {
	if m == nil || len(m.uniformData) == 0 {
		return nil
	}
	return slices.Clone(m.uniformData)
}

// WGSL returns the final portable WGSL source compiled for this material.
func (m *CustomMaterial) WGSL() string {
	if m == nil {
		return ""
	}
	return m.wgslSrc
}

// Pipeline returns the material's compiled [gpu.Pipeline], or nil.
func (m *CustomMaterial) Pipeline() *gpu.Pipeline {
	if m == nil {
		return nil
	}
	return m.pipeline
}

// ColorTargetCount returns the number of color targets compiled into m's
// pipeline (1 for standard single-target materials, N for MRT materials, or 0
// for a nil receiver).
func (m *CustomMaterial) ColorTargetCount() int {
	if m == nil {
		return 0
	}
	return len(m.colorTargets)
}

// ColorTargets returns a deep copy of the resolved [gpu.ColorTargetState] slice
// compiled into m's pipeline, or nil for a nil receiver.
func (m *CustomMaterial) ColorTargets() []gpu.ColorTargetState {
	if m == nil || len(m.colorTargets) == 0 {
		return nil
	}
	return cloneColorTargetStates(m.colorTargets)
}

// Layout returns the material's @group(1) [gpu.BindGroupLayout], or nil when the material declares no parameters and has no DrawLayout.
func (m *CustomMaterial) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.matLayout
}

// BindGroup returns the material's @group(1) [gpu.BindGroup], or nil when the material declares no parameters and has no DrawLayout.
func (m *CustomMaterial) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.bindGroup
}

// Dirty reports whether parameter updates are waiting for [CustomMaterial.Sync].
func (m *CustomMaterial) Dirty() bool {
	if m == nil {
		return false
	}
	return m.uniformDirty || m.bindGroupDirty
}

// Valid reports whether the material's GPU pipeline, uniform buffer, and bind group are open and belong to a live device.
func (m *CustomMaterial) Valid() bool {
	if m == nil || m.closed || m.pipeline == nil || !m.pipeline.Valid() {
		return false
	}
	if m.uniformBuf != nil && !m.uniformBuf.Valid() {
		return false
	}
	if m.fallbackStorage != nil && !m.fallbackStorage.Valid() {
		return false
	}
	if m.bindGroup != nil && !m.bindGroup.Valid() {
		return false
	}
	return true
}

// ByteSize returns the GPU memory the material owns, in bytes: its uniform buffer, its fallback storage buffer (when any [ParamStorageBuffer] is declared), plus its 1x1(x1/x6) fallback textures, for [RenderStats] and [Budget] accounting. Textures and storage buffers bound by the caller are not counted.
func (m *CustomMaterial) ByteSize() uint64 {
	if m == nil || m.closed {
		return 0
	}
	n := uint64(m.layout.UniformSize)
	if m.fallbackStorage != nil {
		n += m.fallbackStorage.Size()
	}
	for _, fb := range m.fallbackTex2D {
		n += fb.ByteSize()
	}
	for _, fb := range m.fallbackTex3D {
		n += fb.ByteSize()
	}
	for _, fb := range m.fallbackTex2DArray {
		n += fb.ByteSize()
	}
	for range m.fallbackTexCube {
		n += 6 * 4
	}
	for range m.fallbackDepthTex {
		n += gpu.FormatDepth32Float.ByteSize(1, 1)
	}
	return n
}

// Close releases every GPU resource owned by the material now rather than waiting for its owning scope to dispose. It is safe to call on a nil receiver or more than once.
func (m *CustomMaterial) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	untrackGPUResource(m.pipelineTrackID)
	untrackGPUResource(m.uniformTrackID)
	untrackGPUResource(m.storageTrackID)
	m.pipelineTrackID = 0
	m.uniformTrackID = 0
	m.storageTrackID = 0
	for _, id := range m.fallbackCubeTrackIDs {
		untrackGPUResource(id)
	}
	m.fallbackCubeTrackIDs = nil
	for _, id := range m.fallbackDepthTrackIDs {
		untrackGPUResource(id)
	}
	m.fallbackDepthTrackIDs = nil
	var err error
	if m.pipeline != nil {
		err = errors.Join(err, m.pipeline.Close())
	}
	for _, bg := range m.retiredBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	m.retiredBGs = nil
	for _, sp := range m.shadowPipes {
		err = errors.Join(err, sp.pipe.Close())
	}
	m.shadowPipes = nil
	for _, e := range m.bindGroups {
		err = errors.Join(err, e.bg.Close())
	}
	m.bindGroups = nil
	if m.matLayout != nil {
		err = errors.Join(err, m.matLayout.Close())
	}
	if m.ownGroup0Layout != nil {
		err = errors.Join(err, m.ownGroup0Layout.Close())
	}
	if m.uniformBuf != nil {
		err = errors.Join(err, m.uniformBuf.Close())
	}
	if m.fallbackStorage != nil {
		err = errors.Join(err, m.fallbackStorage.Close())
	}
	for _, fb := range m.fallbackTex2D {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackTex2D = nil
	for _, fb := range m.fallbackTex3D {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackTex3D = nil
	for _, fb := range m.fallbackTex2DArray {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackTex2DArray = nil
	for _, fb := range m.fallbackTexCube {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackTexCube = nil
	for _, fb := range m.fallbackDepthTex {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	m.fallbackDepthTex = nil
	if m.defaultSamp != nil {
		err = errors.Join(err, m.defaultSamp.Close())
		m.defaultSamp = nil
	}
	if m.defaultClampSamp != nil {
		err = errors.Join(err, m.defaultClampSamp.Close())
		m.defaultClampSamp = nil
	}
	if m.defaultDepthSamp != nil {
		err = errors.Join(err, m.defaultDepthSamp.Close())
		m.defaultDepthSamp = nil
	}
	for k, s := range m.compareSamps {
		if s != nil {
			err = errors.Join(err, s.Close())
		}
		delete(m.compareSamps, k)
	}
	m.compareSamps = nil
	return err
}

func (m *CustomMaterial) putFloat32At(offset int, v float32) {
	bits := math.Float32bits(v)
	if binary.LittleEndian.Uint32(m.uniformData[offset:]) != bits {
		binary.LittleEndian.PutUint32(m.uniformData[offset:], bits)
		m.uniformDirty = true
	}
}

func (m *CustomMaterial) lookupParam(name string, want ShaderParamKind) (ShaderParamDesc, CustomParamLayout, error) {
	if m == nil || m.closed {
		return ShaderParamDesc{}, CustomParamLayout{}, &CustomMaterialError{Message: "material is nil or closed"}
	}
	idx, ok := m.byName[name]
	if !ok {
		return ShaderParamDesc{}, CustomParamLayout{}, &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  "unknown parameter",
		}
	}
	p := m.params[idx]
	if p.Kind != want {
		return ShaderParamDesc{}, CustomParamLayout{}, &CustomMaterialError{
			Material: m.label,
			Param:    name,
			Message:  fmt.Sprintf("parameter has kind %s, cannot set as %s", p.Kind, want),
		}
	}
	return p, m.layout.Params[idx], nil
}

func (m *CustomMaterial) applyDefaultUniform(idx int, p ShaderParamDesc) error {
	pl := m.layout.Params[idx]
	if p.Default == nil {
		switch p.Kind {
		case ParamColor:
			// Default color is opaque white (1, 1, 1, 1) so untinted shaders stay visible.
			m.putFloat32At(pl.Offset, 1)
			m.putFloat32At(pl.Offset+4, 1)
			m.putFloat32At(pl.Offset+8, 1)
			m.putFloat32At(pl.Offset+12, 1)
		case ParamMat3:
			encodeMat3Std140(m.uniformData[pl.Offset:pl.Offset+48], math3d.Mat3Identity())
		case ParamMat4:
			encodeMat4Std140(m.uniformData[pl.Offset:pl.Offset+64], math3d.Mat4Identity())
		}
		return nil
	}
	switch p.Kind {
	case ParamFloat:
		v, err := coerceFloat32(m.label, p, p.Default)
		if err != nil {
			return err
		}
		m.putFloat32At(pl.Offset, v)
	case ParamVec2:
		v, err := coerceVec2(m.label, p, p.Default)
		if err != nil {
			return err
		}
		m.putFloat32At(pl.Offset, v.X)
		m.putFloat32At(pl.Offset+4, v.Y)
	case ParamVec3:
		v, err := coerceVec3(m.label, p, p.Default)
		if err != nil {
			return err
		}
		m.putFloat32At(pl.Offset, v.X)
		m.putFloat32At(pl.Offset+4, v.Y)
		m.putFloat32At(pl.Offset+8, v.Z)
	case ParamVec4:
		v, err := coerceVec4(m.label, p, p.Default)
		if err != nil {
			return err
		}
		m.putFloat32At(pl.Offset, v.X)
		m.putFloat32At(pl.Offset+4, v.Y)
		m.putFloat32At(pl.Offset+8, v.Z)
		m.putFloat32At(pl.Offset+12, v.W)
	case ParamColor:
		v, err := coerceColor(m.label, p, p.Default)
		if err != nil {
			return err
		}
		m.putFloat32At(pl.Offset, v.X)
		m.putFloat32At(pl.Offset+4, v.Y)
		m.putFloat32At(pl.Offset+8, v.Z)
		m.putFloat32At(pl.Offset+12, v.W)
	case ParamInt:
		iv, err := coerceInt32(m.label, p, p.Default)
		if err != nil {
			return err
		}
		binary.LittleEndian.PutUint32(m.uniformData[pl.Offset:], uint32(iv))
	case ParamBool:
		bv, ok := p.Default.(bool)
		if !ok {
			return &CustomMaterialError{
				Material: m.label,
				Param:    p.Name,
				Message:  fmt.Sprintf("default must be bool, got %T", p.Default),
			}
		}
		if bv {
			binary.LittleEndian.PutUint32(m.uniformData[pl.Offset:], 1)
		}
	case ParamMat3:
		mv, err := coerceMat3(m.label, p, p.Default)
		if err != nil {
			return err
		}
		encodeMat3Std140(m.uniformData[pl.Offset:pl.Offset+48], mv)
	case ParamMat4:
		mv, err := coerceMat4(m.label, p, p.Default)
		if err != nil {
			return err
		}
		encodeMat4Std140(m.uniformData[pl.Offset:pl.Offset+64], mv)
	}
	return nil
}

func (m *CustomMaterial) createBindGroup(dev *gpu.Device) (*gpu.BindGroup, error) {
	return m.createBindGroupFor(dev, m.scope, m.uniformBuf, "params")
}

// createBindGroupFor creates a bind group for m's layout, owned by scope, that binds uniformBuf as the uniform block and m's currently bound textures, samplers and storage buffers; a [CustomMaterialInstance] passes its own uniform buffer.
func (m *CustomMaterial) createBindGroupFor(dev *gpu.Device, scope *core.Scope, uniformBuf *gpu.Buffer, suffix string) (*gpu.BindGroup, error) {
	var entries []gpu.BindGroupEntry
	if uniformBuf != nil {
		entries = append(entries, gpu.BindGroupEntry{
			Binding: CustomMaterialUniformBinding,
			Buffer:  uniformBuf,
			Size:    uint64(m.layout.UniformSize),
		})
	}
	for _, pl := range m.layout.Params {
		switch {
		case pl.Kind.IsTexture():
			slot := m.texSlots[pl.Name]
			tex := m.boundTex[slot]
			if tex == nil {
				tex = m.defaultTex[slot]
			}
			samp := m.boundSamp[slot]
			if samp == nil {
				samp = m.defaultSlotSamp[slot]
			}
			entries = append(entries,
				gpu.BindGroupEntry{Binding: pl.TextureBinding, Texture: tex},
				gpu.BindGroupEntry{Binding: pl.SamplerBinding, Sampler: samp},
			)
		case pl.Kind == ParamStorageBuffer:
			slot := m.storageSlots[pl.Name]
			buf := m.boundStorage[slot]
			if buf == nil {
				buf = m.fallbackStorage
			}
			if maxBind := dev.Limits().MaxStorageBufferBindingSize; maxBind > 0 && buf.Size() > maxBind {
				return nil, &CustomMaterialError{
					Material: m.label,
					Param:    pl.Name,
					Message:  fmt.Sprintf("storage buffer size %d exceeds device MaxStorageBufferBindingSize %d", buf.Size(), maxBind),
				}
			}
			entries = append(entries, gpu.BindGroupEntry{
				Binding: pl.StorageBinding,
				Buffer:  buf,
				Size:    buf.Size(),
			})
		}
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(scope, func() {
		bg, err = dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:   customMatLabel(m.label, suffix),
			Layout:  m.matLayout,
			Entries: entries,
		})
	})
	return bg, err
}

type preparedCustomShader struct {
	params          []ShaderParamDesc
	layout          CustomUniformLayout
	vertexBuffers   []gpu.VertexBufferLayout
	wgsl            string
	vertexEntry     string
	fragmentEntry   string
	preambleLines   int
	usesCameraGroup bool
	vertexInputs    []VertexInput
	// shadowEntry is the requested shadow entry point until compilePreparedModule resolves it to the name the source defines, or "" for none; shadowOptional marks the default name, which the source need not define.
	shadowEntry    string
	shadowOptional bool

	// sourceLines maps a line of wgsl (1-based) to the Kage source line it was translated from, for ShaderKage; sourceEnd is the last wgsl line translated from Kage source; later lines are generated entry points.
	sourceLines map[int]int
	sourceEnd   int
}

func prepareCustomShader(desc CustomShaderDesc) (preparedCustomShader, error) {
	if !desc.Language.Valid() {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("unsupported shader language %s", desc.Language),
		}
	}
	if strings.TrimSpace(desc.Source) == "" {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  "empty shader source",
		}
	}
	if desc.SampleCount != 0 && desc.SampleCount != 1 && desc.SampleCount != 4 {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("unsupported sample count %d (expected 0, 1, or 4)", desc.SampleCount),
		}
	}
	if err := validateCustomShaderTargets(desc); err != nil {
		return preparedCustomShader{}, err
	}

	if desc.ExtraLayout != nil && desc.DrawLayout == nil {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  "ExtraLayout (group 3) requires DrawLayout (group 2)",
		}
	}
	if desc.Language != ShaderWGSL && (len(desc.VertexInputs) > 0 || desc.ShadowEntry != "") {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("VertexInputs and ShadowEntry require ShaderWGSL, not %s", desc.Language),
		}
	}
	if err := ValidateVertexInputs(desc.VertexInputs); err != nil {
		return preparedCustomShader{}, &CustomMaterialError{Material: desc.Label, Message: "invalid VertexInputs", Err: err}
	}
	// Vertex inputs bind at VertexInputSlot next to a GPUMesh, and shadow maps draw a shadow entry from a GPUMesh, so neither combines with instance streams (also at slot 1 onward) or another slot 0 layout.
	meshOnly := len(desc.InstanceLayouts) == 0 && (desc.VertexLayout == nil || vertexBufferLayoutEqual(*desc.VertexLayout, MeshVertexLayout()))
	if !meshOnly && (len(desc.VertexInputs) > 0 || desc.ShadowEntry != "") {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  "VertexInputs and ShadowEntry require MeshVertexLayout without InstanceLayouts",
		}
	}

	if desc.Language == ShaderKage {
		if len(desc.InstanceLayouts) > 0 {
			return preparedCustomShader{}, &CustomMaterialError{
				Material: desc.Label,
				Message:  "ShaderKage does not support InstanceLayouts (use ShaderWGSL for instanced custom materials)",
				Err:      ErrInvalidInstanceAttribute,
			}
		}
		if desc.VertexLayout != nil && !vertexBufferLayoutEqual(*desc.VertexLayout, MeshVertexLayout()) {
			return preparedCustomShader{}, &CustomMaterialError{
				Material: desc.Label,
				Message:  "ShaderKage only supports MeshVertexLayout (use ShaderWGSL for custom VertexLayout)",
				Err:      ErrInvalidInstanceAttribute,
			}
		}
	}

	baseLayout := MeshVertexLayout()
	if desc.VertexLayout != nil {
		baseLayout = *desc.VertexLayout
	}
	vertexBuffers, err := CombineVertexLayouts(baseLayout, desc.InstanceLayouts...)
	if err != nil {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  err.Error(),
			Err:      err,
		}
	}

	var prep preparedCustomShader
	switch desc.Language {
	case ShaderWGSL:
		prep, err = prepareWGSLShader(desc)
	case ShaderKage:
		prep, err = prepareKageShader(desc)
	default:
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("unsupported shader language %s", desc.Language),
		}
	}
	if err != nil {
		return preparedCustomShader{}, err
	}
	if desc.Language == ShaderWGSL {
		prep.vertexInputs = slices.Clone(desc.VertexInputs)
		if len(prep.vertexInputs) > 0 {
			vertexBuffers = append(vertexBuffers, VertexInputLayout(prep.vertexInputs))
		}
		prep.shadowEntry = desc.ShadowEntry
		if prep.shadowEntry == "" && meshOnly {
			prep.shadowEntry, prep.shadowOptional = DefaultShadowEntry, true
		}
	}
	prep.vertexBuffers = vertexBuffers
	return prep, nil
}

func prepareWGSLShader(desc CustomShaderDesc) (preparedCustomShader, error) {
	layout, err := computeCustomLayout(desc.Label, desc.Params)
	if err != nil {
		return preparedCustomShader{}, err
	}
	if err := validateParamDefaults(desc.Label, desc.Params); err != nil {
		return preparedCustomShader{}, err
	}

	vertEntry := desc.VertexEntry
	if vertEntry == "" {
		vertEntry = "vs_main"
	}
	fragEntry := desc.FragmentEntry
	if fragEntry == "" {
		fragEntry = "fs_main"
	}

	group0 := wgslGroupBindings(desc.Source, CameraGroup)
	if desc.CameraLayout == nil {
		// Without a CameraLayout the material makes group 0 itself, as a single uniform buffer at binding 0 (the layout [CameraBuffer] uses) and, with Frame, the frame block at binding 1, so any other group 0 binding needs the caller's layout.
		for _, gb := range group0 {
			if (gb.binding != 0 && (!desc.Frame || gb.binding != FrameBinding)) || !gb.uniform {
				return preparedCustomShader{}, &CustomMaterialError{
					Material: desc.Label,
					Message:  fmt.Sprintf("shader declares @group(0) @binding(%d) as something other than the camera uniform at binding 0 or, with Frame, the frame uniform at binding 1; set CameraLayout to the layout of its group 0 bindings", gb.binding),
				}
			}
		}
	}
	hasGroup0 := len(group0) > 0
	usesCamera := desc.CameraLayout != nil || hasGroup0

	var preamble strings.Builder
	if desc.CameraLayout != nil && !hasGroup0 {
		preamble.WriteString(CameraWGSL)
		preamble.WriteByte('\n')
		if desc.Frame && sourceReadsFrame(desc.Source) {
			preamble.WriteString(FrameWGSL)
			preamble.WriteByte('\n')
		}
	}
	if !desc.ManualBindings {
		writeMaterialWGSLBindings(&preamble, layout)
	}
	preamble.WriteString(desc.Prelude)
	if wgslNeedsVisibilityDither(desc.Prelude, desc.Source) {
		preamble.WriteString(VisibilityDitherWGSL)
		preamble.WriteByte('\n')
	}
	preStr := preamble.String()
	preambleLines := strings.Count(preStr, "\n")

	return preparedCustomShader{
		params:          slices.Clone(desc.Params),
		layout:          layout,
		wgsl:            preStr + desc.Source,
		vertexEntry:     vertEntry,
		fragmentEntry:   fragEntry,
		preambleLines:   preambleLines,
		usesCameraGroup: usesCamera,
	}, nil
}

// wgslCallsVisibilityDither matches a call of a function [VisibilityDitherWGSL] declares, and wgslDeclaresVisibilityDither a declaration of one, in comment-stripped WGSL source.
var (
	wgslCallsVisibilityDither    = regexp.MustCompile(`\bvisibility_dither_(?:threshold|discard)\s*\(`)
	wgslDeclaresVisibilityDither = regexp.MustCompile(`\bfn\s+visibility_dither_(?:threshold|discard)\b`)
)

// wgslNeedsVisibilityDither reports whether a WGSL shader source calls visibility_dither_threshold or visibility_dither_discard while neither it nor prelude declares either, so [VisibilityDitherWGSL] has to be prepended (#4086). A source that declares one of them itself, such as a copy of the threshold function, is left as it is.
func wgslNeedsVisibilityDither(prelude, source string) bool {
	src := stripWGSLComments(source)
	if !wgslCallsVisibilityDither.MatchString(src) || wgslDeclaresVisibilityDither.MatchString(src) {
		return false
	}
	return !wgslDeclaresVisibilityDither.MatchString(stripWGSLComments(prelude))
}

// kageVisibilityDitherWGSL is [VisibilityDitherWGSL] renamed apart from any helper a Kage shader's Prelude declares, for the fragment stage a Kage shader with a DrawLayout is generated with.
var kageVisibilityDitherWGSL = strings.ReplaceAll(VisibilityDitherWGSL, "visibility_dither_", "_r3d_visibility_dither_")

// wgslGroupBinding is one resource declaration a WGSL source makes in a bind group.
type wgslGroupBinding struct {
	binding int
	uniform bool
}

// wgslResourceDecl matches the attributes and address space of a module-scope resource declaration, such as "@group(0) @binding(1) var<uniform>" or "@binding( 2 )\n@group(0) var".
var wgslResourceDecl = regexp.MustCompile(`((?:@\s*(?:group|binding)\s*\(\s*\d+\s*\)\s*){2})var\s*(<\s*\w+)?`)

// wgslAttr matches one @group(n) or @binding(n) attribute.
var wgslAttr = regexp.MustCompile(`@\s*(group|binding)\s*\(\s*(\d+)\s*\)`)

// wgslGroupBindings returns the bindings src declares in bind group group, ignoring comments and whitespace inside the attributes.
func wgslGroupBindings(src string, group int) []wgslGroupBinding {
	var out []wgslGroupBinding
	for _, m := range wgslResourceDecl.FindAllStringSubmatch(stripWGSLComments(src), -1) {
		g, b := -1, -1
		for _, a := range wgslAttr.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.Atoi(a[2])
			if a[1] == "group" {
				g = n
			} else {
				b = n
			}
		}
		if g == group && b >= 0 {
			space := strings.TrimSpace(strings.TrimPrefix(m[2], "<"))
			out = append(out, wgslGroupBinding{binding: b, uniform: space == "uniform"})
		}
	}
	return out
}

// stripWGSLComments replaces WGSL line and (nested) block comments with spaces, keeping line breaks so positions stay on the same line.
func stripWGSLComments(src string) string {
	b := []byte(src)
	depth := 0
	for i := 0; i < len(b); i++ {
		switch {
		case depth == 0 && b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			depth++
			b[i], b[i+1] = ' ', ' '
			i++
		case depth > 0 && b[i] == '*' && i+1 < len(b) && b[i+1] == '/':
			depth--
			b[i], b[i+1] = ' ', ' '
			i++
		case depth > 0 && b[i] != '\n':
			b[i] = ' '
		}
	}
	return string(b)
}

func writeMaterialWGSLBindings(b *strings.Builder, layout CustomUniformLayout) {
	writeParamWGSLBindingsAt(b, CustomMaterialGroup, "MaterialParams", "material", layout)
}

func writeParamWGSLBindingsAt(b *strings.Builder, group uint32, structName, varName string, layout CustomUniformLayout) {
	if layout.HasUniforms {
		fmt.Fprintf(b, "struct %s {\n", structName)
		for _, pl := range layout.Params {
			if pl.Kind.IsUniform() {
				fmt.Fprintf(b, "\t%s: %s,\n", pl.Name, pl.Kind.WGSLType())
			}
		}
		b.WriteString("}\n\n")
		fmt.Fprintf(b, "@group(%d) @binding(%d) var<uniform> %s: %s;\n\n",
			group, layout.UniformBinding, varName, structName)
	}
	hasResources := false
	for _, pl := range layout.Params {
		switch {
		case pl.Kind.IsTexture():
			fmt.Fprintf(b, "@group(%d) @binding(%d) var %s: %s;\n",
				group, pl.TextureBinding, pl.Name, pl.Kind.WGSLType())
			sampType := "sampler"
			if pl.Kind == ParamDepthTexture && usesComparisonSampler(pl.Compare) {
				sampType = "sampler_comparison"
			}
			fmt.Fprintf(b, "@group(%d) @binding(%d) var %s_sampler: %s;\n",
				group, pl.SamplerBinding, pl.Name, sampType)
			hasResources = true
		case pl.Kind == ParamStorageBuffer:
			fmt.Fprintf(b, "@group(%d) @binding(%d) var<storage, read> %s: %s;\n",
				group, pl.StorageBinding, pl.Name, pl.StorageType)
			hasResources = true
		}
	}
	if hasResources {
		b.WriteByte('\n')
	}
}

// compilePreparedModule compiles prep's WGSL, checks that it defines prep's entry points, and resolves prep.shadowEntry to the shadow entry the module defines, or "" when it has none.
func compilePreparedModule(label string, prep *preparedCustomShader) (*gpu.ShaderModule, error) {
	mod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label:  customMatLabel(label, "shader"),
		Source: prep.wgsl,
	})
	if err != nil {
		line, col, msg := parseWGSLDiag(err)
		if prep.sourceLines != nil {
			line, col = prep.kageLine(line), 0
		} else if line > prep.preambleLines {
			line -= prep.preambleLines
		} else if prep.preambleLines > 0 {
			line = 0
			col = 0
		}
		return nil, &CustomMaterialError{
			Material: label,
			Line:     line,
			Column:   col,
			Message:  msg,
			Err:      err,
		}
	}
	if !mod.HasVertexEntry(prep.vertexEntry) {
		return nil, &CustomMaterialError{
			Material: label,
			Message:  fmt.Sprintf("shader does not define @vertex entry point %q", prep.vertexEntry),
		}
	}
	if !mod.HasFragmentEntry(prep.fragmentEntry) {
		return nil, &CustomMaterialError{
			Material: label,
			Message:  fmt.Sprintf("shader does not define @fragment entry point %q", prep.fragmentEntry),
		}
	}
	if prep.shadowEntry != "" && !mod.HasVertexEntry(prep.shadowEntry) {
		if !prep.shadowOptional {
			return nil, &CustomMaterialError{
				Material: label,
				Message:  fmt.Sprintf("shader does not define the @vertex shadow entry point %q", prep.shadowEntry),
			}
		}
		prep.shadowEntry = ""
	}
	if prep.shadowEntry != "" && !prep.usesCameraGroup {
		return nil, &CustomMaterialError{
			Material: label,
			Message:  fmt.Sprintf("shadow entry point %q needs the camera at @group(0): set CameraLayout or declare it", prep.shadowEntry),
		}
	}
	return mod, nil
}

// kageLine returns the Kage source line that generated WGSL line wgslLine came from, or 0 when that line was generated by the translator rather than translated from the source.
func (p preparedCustomShader) kageLine(wgslLine int) int {
	if wgslLine <= 0 || wgslLine > p.sourceEnd {
		return 0
	}
	for l := wgslLine; l > 0; l-- {
		if src, ok := p.sourceLines[l]; ok {
			return src
		}
	}
	return 0
}

// materialLayoutEntries returns the @group(1) entries of prep's parameters. Textures are visible to the fragment stage, and to the vertex stage too when prep declares vertex inputs or a shadow entry, whose vertex stages may sample them.
func materialLayoutEntries(prep preparedCustomShader) []gpu.BindGroupLayoutEntry {
	texStages := gpu.StageFragment
	if len(prep.vertexInputs) > 0 || prep.shadowEntry != "" {
		texStages |= gpu.StageVertex
	}
	return paramLayoutEntriesAt(prep.layout, false, texStages)
}

func paramLayoutEntriesAt(layout CustomUniformLayout, dynamicUniform bool, texVis gpu.ShaderStageFlags) []gpu.BindGroupLayoutEntry {
	var entries []gpu.BindGroupLayoutEntry
	if layout.HasUniforms {
		entries = append(entries, gpu.BindGroupLayoutEntry{
			Binding:          layout.UniformBinding,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: dynamicUniform,
		})
	}
	for _, pl := range layout.Params {
		switch {
		case pl.Kind.IsTexture():
			sampType := gpu.BindingSampler
			if pl.Kind == ParamDepthTexture && usesComparisonSampler(pl.Compare) {
				sampType = gpu.BindingComparisonSampler
			}
			entries = append(entries,
				gpu.BindGroupLayoutEntry{
					Binding:    pl.TextureBinding,
					Visibility: texVis,
					Type:       gpu.BindingTexture,
				},
				gpu.BindGroupLayoutEntry{
					Binding:    pl.SamplerBinding,
					Visibility: texVis,
					Type:       sampType,
				},
			)
		case pl.Kind == ParamStorageBuffer:
			entries = append(entries, gpu.BindGroupLayoutEntry{
				Binding:    pl.StorageBinding,
				Visibility: gpu.StageVertex | gpu.StageFragment,
				Type:       gpu.BindingStorageRead,
			})
		}
	}
	return entries
}

func validateCustomShaderTargets(desc CustomShaderDesc) error {
	if desc.DepthFormat != gpu.FormatUndefined && !desc.DepthFormat.IsDepthStencil() {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("depth format %s must be a depth/stencil format", desc.DepthFormat),
		}
	}
	if len(desc.ColorTargets) == 0 {
		if desc.ColorFormat != gpu.FormatUndefined {
			if err := validateRenderableColorFormat(desc.ColorFormat); err != nil {
				return &CustomMaterialError{
					Material: desc.Label,
					Message:  err.Error(),
				}
			}
			if isFloat32ColorFormat(desc.ColorFormat) {
				if desc.Blend != nil {
					return &CustomMaterialError{
						Material: desc.Label,
						Message:  fmt.Sprintf("32-bit float color format %s does not support blending; leave Blend nil", desc.ColorFormat),
					}
				}
				if desc.SampleCount > 1 {
					return &CustomMaterialError{
						Material: desc.Label,
						Message:  fmt.Sprintf("32-bit float color format %s does not support %dx MSAA", desc.ColorFormat, desc.SampleCount),
					}
				}
			}
		}
		return nil
	}
	if desc.ColorFormat != gpu.FormatUndefined || desc.Blend != nil {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  "cannot specify ColorFormat or Blend together with ColorTargets; set per-target Format and Blend in ColorTargets",
		}
	}
	if desc.Language == ShaderKage && len(desc.ColorTargets) > 1 {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  "ShaderKage supports at most one color target (use ShaderWGSL for multiple render targets)",
		}
	}
	for i, ct := range desc.ColorTargets {
		if ct.Format != gpu.FormatUndefined {
			if err := validateRenderableColorFormat(ct.Format); err != nil {
				return &CustomMaterialError{
					Material: desc.Label,
					Message:  fmt.Sprintf("ColorTargets[%d]: %v", i, err),
				}
			}
			if isFloat32ColorFormat(ct.Format) {
				if ct.Blend != nil {
					return &CustomMaterialError{
						Material: desc.Label,
						Message:  fmt.Sprintf("ColorTargets[%d]: 32-bit float format %s does not support blending; leave Blend nil", i, ct.Format),
					}
				}
				if desc.SampleCount > 1 {
					return &CustomMaterialError{
						Material: desc.Label,
						Message:  fmt.Sprintf("ColorTargets[%d]: 32-bit float format %s does not support %dx MSAA", i, ct.Format, desc.SampleCount),
					}
				}
			}
		}
		if ct.WriteMask != 0 && ct.WriteMask != gpu.ColorWriteNone && ct.WriteMask&^gpu.ColorWriteAll != 0 {
			return &CustomMaterialError{
				Material: desc.Label,
				Message:  fmt.Sprintf("ColorTargets[%d]: invalid WriteMask %d", i, ct.WriteMask),
			}
		}
	}
	return nil
}

func validateCustomShaderTargetsForDevice(dev *gpu.Device, desc CustomShaderDesc) error {
	maxTargets := max(dev.Limits().MaxColorAttachments, 1)
	if len(desc.ColorTargets) > int(maxTargets) {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("%d color targets exceed device MaxColorAttachments %d", len(desc.ColorTargets), maxTargets),
			Err:      gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: too many color targets"},
		}
	}
	if desc.SampleCount == 4 && !dev.Features().MSAA4x {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  "4x MSAA custom materials are not supported on this device",
			Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 4x MSAA unsupported"},
		}
	}
	if desc.DepthFormat != gpu.FormatUndefined && !dev.SupportsFormat(desc.DepthFormat) {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("depth format %s is not supported on this device", desc.DepthFormat),
			Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: unsupported depth format"},
		}
	}
	if len(desc.ColorTargets) > 0 {
		for i, ct := range desc.ColorTargets {
			fmtVal := ct.Format
			if fmtVal == gpu.FormatUndefined {
				fmtVal = dev.SurfaceFormat()
			}
			if !dev.SupportsFormat(fmtVal) {
				return &CustomMaterialError{
					Material: desc.Label,
					Message:  fmt.Sprintf("ColorTargets[%d] format %s is not supported on this device", i, fmtVal),
					Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: unsupported color target format"},
				}
			}
		}
		return nil
	}
	colorFmt := desc.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	if !dev.SupportsFormat(colorFmt) {
		return &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("color format %s is not supported on this device", colorFmt),
			Err:      gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: unsupported color format"},
		}
	}
	return nil
}

func buildCustomPipelineDesc(dev *gpu.Device, desc CustomShaderDesc, prep preparedCustomShader, mod *gpu.ShaderModule, layouts []*gpu.BindGroupLayout) gpu.PipelineDesc {
	var targets []gpu.ColorTargetState
	if len(desc.ColorTargets) > 0 {
		targets = make([]gpu.ColorTargetState, len(desc.ColorTargets))
		for i, ct := range desc.ColorTargets {
			fmtVal := ct.Format
			if fmtVal == gpu.FormatUndefined {
				fmtVal = dev.SurfaceFormat()
			}
			mask := ct.WriteMask
			if mask == 0 {
				mask = gpu.ColorWriteAll
			}
			var blend *gpu.BlendState
			if ct.Blend != nil {
				b := *ct.Blend
				blend = &b
			}
			target := gpu.ColorTargetState{
				Format:    fmtVal,
				Blend:     blend,
				WriteMask: mask,
			}
			desc.RenderState.ApplyToTarget(&target)
			targets[i] = target
		}
	} else {
		colorFmt := desc.ColorFormat
		if colorFmt == gpu.FormatUndefined {
			colorFmt = dev.SurfaceFormat()
		}
		blend := desc.Blend
		if blend == nil && !isFloat32ColorFormat(colorFmt) {
			blend = gpu.BlendOpaque()
		}
		target := gpu.ColorTargetState{
			Format:    colorFmt,
			Blend:     blend,
			WriteMask: gpu.ColorWriteAll,
		}
		desc.RenderState.ApplyToTarget(&target)
		targets = []gpu.ColorTargetState{target}
	}
	pdesc := gpu.PipelineDesc{
		Label:         customMatLabel(desc.Label, "pipeline"),
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: prep.vertexEntry},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: prep.fragmentEntry},
		Layouts:       layouts,
		VertexBuffers: prep.vertexBuffers,
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: desc.FrontFace,
			CullMode:  desc.Cull,
		},
		Targets:     targets,
		SampleCount: max(desc.SampleCount, 1),
		Retained:    desc.Retained,
	}
	if desc.DepthFormat != gpu.FormatUndefined {
		depthWrite := true
		if desc.DepthWrite != nil {
			depthWrite = *desc.DepthWrite
		}
		depthCmp := desc.DepthCompare
		if depthCmp == gpu.CompareUndefined {
			depthCmp = gpu.CompareLess
		}
		pdesc.DepthStencil = &gpu.DepthStencilState{
			Format:       desc.DepthFormat,
			DepthWrite:   depthWrite,
			DepthCompare: depthCmp,
		}
		desc.RenderState.ApplyToDepthStencil(pdesc.DepthStencil)
	}
	return pdesc
}

// --- Kage surface shader translator (Go AST -> portable WGSL) ---

// customPBRDrawWGSL declares the per-draw block a [PBRDrawBuffer] binds at [PBRDrawGroup], exactly as [LitPBRWGSL] declares it, for Kage shaders with a DrawLayout.
const customPBRDrawWGSL = `struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
`

func prepareKageShader(desc CustomShaderDesc) (preparedCustomShader, error) {
	src := desc.Source
	lineOffset := 0
	if !kageHasPackageClause(src) {
		src = "package main\n" + src
		lineOffset = 1
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "material.kage", src, 0)
	if err != nil {
		line, col, msg := parseGoParseError(err, lineOffset)
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Line:     line,
			Column:   col,
			Message:  msg,
			Err:      err,
		}
	}
	if len(file.Imports) > 0 {
		pos := fset.Position(file.Imports[0].Pos())
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Line:     max(pos.Line-lineOffset, 1),
			Column:   pos.Column,
			Message:  "Kage surface shaders cannot use import declarations",
		}
	}

	// Collect package-level var uniforms, consts, and functions.
	type kageVar struct {
		name string
		kind ShaderParamKind
		pos  token.Pos
	}
	var (
		kageVars   []kageVar
		kageConsts []*ast.ValueSpec
		kageFuncs  []*ast.FuncDecl
		funcNames  = make(map[string]bool)
	)

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			switch d.Tok {
			case token.VAR:
				for _, spec := range d.Specs {
					vs := spec.(*ast.ValueSpec)
					if len(vs.Values) > 0 {
						pos := fset.Position(vs.Pos())
						return preparedCustomShader{}, &CustomMaterialError{
							Material: desc.Label,
							Line:     max(pos.Line-lineOffset, 1),
							Column:   pos.Column,
							Message:  "Kage uniform var declarations cannot have initializers; supply defaults via ShaderParamDesc.Default",
						}
					}
					kind, ok := kageTypeToParamKind(vs.Type)
					if !ok {
						pos := fset.Position(vs.Type.Pos())
						return preparedCustomShader{}, &CustomMaterialError{
							Material: desc.Label,
							Line:     max(pos.Line-lineOffset, 1),
							Column:   pos.Column,
							Message:  "unsupported Kage uniform type (expected float, vec2, vec3, vec4, mat3, mat4, int, or bool)",
						}
					}
					for _, id := range vs.Names {
						kageVars = append(kageVars, kageVar{name: id.Name, kind: kind, pos: id.Pos()})
					}
				}
			case token.CONST:
				for _, spec := range d.Specs {
					kageConsts = append(kageConsts, spec.(*ast.ValueSpec))
				}
			default:
				pos := fset.Position(d.Pos())
				return preparedCustomShader{}, &CustomMaterialError{
					Material: desc.Label,
					Line:     max(pos.Line-lineOffset, 1),
					Column:   pos.Column,
					Message:  fmt.Sprintf("unsupported top-level %s declaration in Kage surface shader", d.Tok),
				}
			}
		case *ast.FuncDecl:
			if d.Recv != nil {
				pos := fset.Position(d.Pos())
				return preparedCustomShader{}, &CustomMaterialError{
					Material: desc.Label,
					Line:     max(pos.Line-lineOffset, 1),
					Column:   pos.Column,
					Message:  "methods are not supported in Kage surface shaders",
				}
			}
			kageFuncs = append(kageFuncs, d)
			funcNames[d.Name.Name] = true
		default:
			pos := fset.Position(decl.Pos())
			return preparedCustomShader{}, &CustomMaterialError{
				Material: desc.Label,
				Line:     max(pos.Line-lineOffset, 1),
				Column:   pos.Column,
				Message:  "unsupported top-level declaration in Kage surface shader",
			}
		}
	}

	// Reconcile Kage var declarations against desc.Params.
	params := slices.Clone(desc.Params)
	if len(params) == 0 && len(kageVars) > 0 {
		for _, kv := range kageVars {
			params = append(params, ShaderParamDesc{Name: kv.name, Kind: kv.kind})
		}
	} else {
		declared := make(map[string]ShaderParamDesc, len(params))
		for _, p := range params {
			declared[p.Name] = p
		}
		for _, kv := range kageVars {
			dp, ok := declared[kv.name]
			if !ok {
				pos := fset.Position(kv.pos)
				return preparedCustomShader{}, &CustomMaterialError{
					Material: desc.Label,
					Param:    kv.name,
					Line:     max(pos.Line-lineOffset, 1),
					Column:   pos.Column,
					Message:  "Kage var is not declared in CustomShaderDesc.Params",
				}
			}
			if !kageKindCompatible(kv.kind, dp.Kind) {
				pos := fset.Position(kv.pos)
				return preparedCustomShader{}, &CustomMaterialError{
					Material: desc.Label,
					Param:    kv.name,
					Line:     max(pos.Line-lineOffset, 1),
					Column:   pos.Column,
					Message:  fmt.Sprintf("Kage var type %s does not match declared param kind %s", kv.kind, dp.Kind),
				}
			}
		}
	}

	layout, err := computeCustomLayout(desc.Label, params)
	if err != nil {
		return preparedCustomShader{}, err
	}
	if layout.StorageBufferNum > 0 {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  "ShaderKage does not support ParamStorageBuffer (use ShaderWGSL for storage buffer parameters)",
		}
	}
	for _, p := range params {
		if p.Kind == ParamTexture3D || p.Kind == ParamTexture2DArray || p.Kind == ParamTextureCube || p.Kind == ParamDepthTexture {
			return preparedCustomShader{}, &CustomMaterialError{
				Material: desc.Label,
				Param:    p.Name,
				Message:  fmt.Sprintf("ShaderKage does not support %s (use ShaderWGSL for non-2D texture parameters)", p.Kind),
			}
		}
	}
	if err := validateParamDefaults(desc.Label, params); err != nil {
		return preparedCustomShader{}, err
	}

	// Find the entry function ("Surface" by default, or "Fragment").
	entryName := desc.FragmentEntry
	if entryName == "" {
		if funcNames["Surface"] {
			entryName = "Surface"
		} else if funcNames["Fragment"] {
			entryName = "Fragment"
		} else {
			entryName = "Surface"
		}
	}
	var entryFn *ast.FuncDecl
	for _, fn := range kageFuncs {
		if fn.Name.Name == entryName {
			entryFn = fn
			break
		}
	}
	if entryFn == nil {
		return preparedCustomShader{}, &CustomMaterialError{
			Material: desc.Label,
			Message:  fmt.Sprintf("Kage shader must define func %s(...) vec4", entryName),
		}
	}

	entryArgs, err := validateKageEntry(desc.Label, fset, lineOffset, entryFn)
	if err != nil {
		return preparedCustomShader{}, err
	}

	tr := &kageTranslator{
		label:      desc.Label,
		fset:       fset,
		lineOffset: lineOffset,
		uniforms:   make(map[string]ShaderParamKind, len(params)),
		texByName:  make(map[string]bool, layout.TextureNum),
		texOrder:   make([]string, 0, layout.TextureNum),
		helpers:    funcNames,
		lines:      make(map[int]int),
		hasDraw:    desc.DrawLayout != nil,
		prelude:    desc.Prelude,
	}
	for _, p := range params {
		if p.Kind.IsUniform() {
			tr.uniforms[p.Name] = p.Kind
		} else if p.Kind == ParamTexture {
			tr.texByName[p.Name] = true
			tr.texOrder = append(tr.texOrder, p.Name)
		}
	}

	var out strings.Builder
	usesCamera := desc.CameraLayout != nil
	if usesCamera {
		out.WriteString(CameraWGSL)
		out.WriteByte('\n')
		if desc.Frame && sourceReadsFrame(desc.Source) {
			out.WriteString(FrameWGSL)
			out.WriteByte('\n')
		}
	}
	writeMaterialWGSLBindings(&out, layout)
	hasDraw := desc.DrawLayout != nil
	if hasDraw {
		out.WriteString(customPBRDrawWGSL)
		out.WriteByte('\n')
	}
	out.WriteString(desc.Prelude)

	// Emit package-level consts.
	for _, cs := range kageConsts {
		if err := tr.emitConstSpec(&out, cs, ""); err != nil {
			return preparedCustomShader{}, err
		}
	}
	if len(kageConsts) > 0 {
		out.WriteByte('\n')
	}

	// Emit helper functions and the Surface/Fragment function itself.
	for _, fn := range kageFuncs {
		if err := tr.emitFunc(&out, fn); err != nil {
			return preparedCustomShader{}, err
		}
		out.WriteByte('\n')
	}

	sourceEnd := strings.Count(out.String(), "\n")

	if hasDraw {
		out.WriteString(kageVisibilityDitherWGSL)
		out.WriteByte('\n')
	}

	// Emit portable 3D vertex/fragment stages wired to MeshVertexLayout.
	out.WriteString("struct _R3DVertexIn {\n")
	out.WriteString("\t@location(0) pos: vec3<f32>,\n")
	out.WriteString("\t@location(1) normal: vec3<f32>,\n")
	out.WriteString("\t@location(2) uv: vec2<f32>,\n")
	out.WriteString("}\n\n")

	out.WriteString("struct _R3DVertexOut {\n")
	out.WriteString("\t@builtin(position) clip: vec4<f32>,\n")
	out.WriteString("\t@location(0) world_pos: vec3<f32>,\n")
	out.WriteString("\t@location(1) normal: vec3<f32>,\n")
	out.WriteString("\t@location(2) uv: vec2<f32>,\n")
	out.WriteString("}\n\n")

	out.WriteString("@vertex\nfn vs_main(in: _R3DVertexIn) -> _R3DVertexOut {\n")
	out.WriteString("\tvar out: _R3DVertexOut;\n")
	if hasDraw {
		out.WriteString("\tlet world = pbr_draw.model * vec4<f32>(in.pos, 1.0);\n")
		out.WriteString("\tout.world_pos = world.xyz;\n")
		out.WriteString("\tout.normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;\n")
	} else {
		out.WriteString("\tlet world = vec4<f32>(in.pos, 1.0);\n")
		out.WriteString("\tout.world_pos = in.pos;\n")
		out.WriteString("\tout.normal = in.normal;\n")
	}
	if usesCamera {
		out.WriteString("\tout.clip = camera.view_proj * world;\n")
	} else {
		out.WriteString("\tout.clip = world;\n")
	}
	out.WriteString("\tout.uv = in.uv;\n")
	out.WriteString("\treturn out;\n")
	out.WriteString("}\n\n")

	out.WriteString("@fragment\nfn fs_main(in: _R3DVertexOut) -> @location(0) vec4<f32> {\n")
	if hasDraw {
		// The draw's visibility-range fade dithers a Kage shader's fragments as it does the built-in shaders' (#4086).
		out.WriteString("\tif (_r3d_visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)) {\n\t\tdiscard;\n\t}\n")
	}
	fmt.Fprintf(&out, "\treturn %s(%s);\n}\n", kageFuncWGSLName(entryFn.Name.Name), strings.Join(entryArgs, ", "))

	return preparedCustomShader{
		params:          params,
		layout:          layout,
		wgsl:            out.String(),
		vertexEntry:     "vs_main",
		fragmentEntry:   "fs_main",
		preambleLines:   0,
		usesCameraGroup: usesCamera,
		sourceLines:     tr.lines,
		sourceEnd:       sourceEnd,
	}, nil
}

func kageHasPackageClause(src string) bool {
	lines := strings.Split(src, "\n")
	inBlockComment := false
	for _, line := range lines {
		s := strings.TrimSpace(line)
		for s != "" {
			if inBlockComment {
				if idx := strings.Index(s, "*/"); idx >= 0 {
					s = strings.TrimSpace(s[idx+2:])
					inBlockComment = false
					continue
				}
				s = ""
				break
			}
			if strings.HasPrefix(s, "//") {
				s = ""
				break
			}
			if strings.HasPrefix(s, "/*") {
				s = s[2:]
				inBlockComment = true
				continue
			}
			return strings.HasPrefix(s, "package ") || strings.HasPrefix(s, "package\t")
		}
	}
	return false
}

func kageTypeToParamKind(expr ast.Expr) (ShaderParamKind, bool) {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return paramKindInvalid, false
	}
	switch id.Name {
	case "float":
		return ParamFloat, true
	case "vec2":
		return ParamVec2, true
	case "vec3":
		return ParamVec3, true
	case "vec4":
		return ParamVec4, true
	case "int":
		return ParamInt, true
	case "bool":
		return ParamBool, true
	case "mat3":
		return ParamMat3, true
	case "mat4":
		return ParamMat4, true
	default:
		return paramKindInvalid, false
	}
}

func kageKindCompatible(kageKind, paramKind ShaderParamKind) bool {
	if kageKind == paramKind {
		return true
	}
	return kageKind == ParamVec4 && paramKind == ParamColor
}

func kageFuncWGSLName(name string) string {
	return "_kage_" + name
}

func validateKageEntry(label string, fset *token.FileSet, lineOffset int, fn *ast.FuncDecl) ([]string, error) {
	errAt := func(pos token.Pos, msg string) error {
		p := fset.Position(pos)
		return &CustomMaterialError{
			Material: label,
			Line:     max(p.Line-lineOffset, 1),
			Column:   p.Column,
			Message:  msg,
		}
	}
	if fn.Type.Results == nil || len(fn.Type.Results.List) != 1 {
		return nil, errAt(fn.Pos(), fmt.Sprintf("Kage entry %s must return vec4", fn.Name.Name))
	}
	if retID, ok := fn.Type.Results.List[0].Type.(*ast.Ident); !ok || retID.Name != "vec4" {
		return nil, errAt(fn.Type.Results.List[0].Type.Pos(), fmt.Sprintf("Kage entry %s must return vec4", fn.Name.Name))
	}

	var paramTypes []string
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			id, ok := field.Type.(*ast.Ident)
			if !ok {
				return nil, errAt(field.Type.Pos(), "unsupported parameter type in Kage entry point")
			}
			count := len(field.Names)
			if count == 0 {
				count = 1
			}
			for range count {
				paramTypes = append(paramTypes, id.Name)
			}
		}
	}

	if fn.Name.Name == "Fragment" {
		switch len(paramTypes) {
		case 2:
			if paramTypes[0] == "vec4" && paramTypes[1] == "vec2" {
				return []string{"in.clip", "in.uv"}, nil
			}
		case 3:
			if paramTypes[0] == "vec4" && paramTypes[1] == "vec2" && paramTypes[2] == "vec4" {
				return []string{"in.clip", "in.uv", "vec4<f32>(1.0, 1.0, 1.0, 1.0)"}, nil
			}
		}
		return nil, errAt(fn.Pos(), "Kage Fragment signature must be (vec4, vec2) vec4 or (vec4, vec2, vec4) vec4")
	}

	switch len(paramTypes) {
	case 0:
		return nil, nil
	case 1:
		if paramTypes[0] == "vec2" {
			return []string{"in.uv"}, nil
		}
	case 2:
		if paramTypes[0] == "vec2" && paramTypes[1] == "vec3" {
			return []string{"in.uv", "in.normal"}, nil
		}
	case 3:
		if paramTypes[0] == "vec2" && paramTypes[1] == "vec3" && paramTypes[2] == "vec3" {
			return []string{"in.uv", "in.normal", "in.world_pos"}, nil
		}
	}
	return nil, errAt(fn.Pos(), fmt.Sprintf("Kage %s signature must be (), (vec2), (vec2, vec3), or (vec2, vec3, vec3) returning vec4", fn.Name.Name))
}

type kageTranslator struct {
	label      string
	fset       *token.FileSet
	lineOffset int
	uniforms   map[string]ShaderParamKind
	texByName  map[string]bool
	texOrder   []string
	helpers    map[string]bool
	scopes     []map[string]bool
	lines      map[int]int // generated WGSL line -> Kage source line
	hasDraw    bool        // the shader has a DrawLayout, so pbr_draw is declared
	prelude    string      // CustomShaderDesc.Prelude
}

func (tr *kageTranslator) pushScope() {
	tr.scopes = append(tr.scopes, make(map[string]bool))
}

func (tr *kageTranslator) popScope() {
	tr.scopes = tr.scopes[:len(tr.scopes)-1]
}

func (tr *kageTranslator) declareLocal(name string) {
	if len(tr.scopes) > 0 && name != "_" {
		tr.scopes[len(tr.scopes)-1][name] = true
	}
}

func (tr *kageTranslator) isLocal(name string) bool {
	for i := len(tr.scopes) - 1; i >= 0; i-- {
		if tr.scopes[i][name] {
			return true
		}
	}
	return false
}

// markLine records that the next line written to b is translated from the Kage source line at pos, so WGSL compile errors can be reported against the Kage source.
func (tr *kageTranslator) markLine(b *strings.Builder, pos token.Pos) {
	gen := strings.Count(b.String(), "\n") + 1
	if _, ok := tr.lines[gen]; !ok {
		tr.lines[gen] = max(tr.fset.Position(pos).Line-tr.lineOffset, 1)
	}
}

func (tr *kageTranslator) errf(pos token.Pos, format string, args ...any) error {
	p := tr.fset.Position(pos)
	return &CustomMaterialError{
		Material: tr.label,
		Line:     max(p.Line-tr.lineOffset, 1),
		Column:   p.Column,
		Message:  fmt.Sprintf(format, args...),
	}
}

func (tr *kageTranslator) wgslType(expr ast.Expr) (string, error) {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return "", tr.errf(expr.Pos(), "unsupported Kage type expression")
	}
	switch id.Name {
	case "float":
		return "f32", nil
	case "int":
		return "i32", nil
	case "bool":
		return "bool", nil
	case "vec2":
		return "vec2<f32>", nil
	case "vec3":
		return "vec3<f32>", nil
	case "vec4":
		return "vec4<f32>", nil
	case "ivec2":
		return "vec2<i32>", nil
	case "ivec3":
		return "vec3<i32>", nil
	case "ivec4":
		return "vec4<i32>", nil
	case "mat2":
		return "mat2x2<f32>", nil
	case "mat3":
		return "mat3x3<f32>", nil
	case "mat4":
		return "mat4x4<f32>", nil
	default:
		return "", tr.errf(expr.Pos(), "unsupported Kage type %q", id.Name)
	}
}

func (tr *kageTranslator) emitConstSpec(b *strings.Builder, cs *ast.ValueSpec, indent string) error {
	tr.markLine(b, cs.Pos())
	if len(cs.Names) != len(cs.Values) {
		return tr.errf(cs.Pos(), "const declaration must provide a value for each name")
	}
	var typStr string
	if cs.Type != nil {
		var err error
		typStr, err = tr.wgslType(cs.Type)
		if err != nil {
			return err
		}
	}
	for i, id := range cs.Names {
		val, err := tr.expr(cs.Values[i])
		if err != nil {
			return err
		}
		if typStr != "" {
			fmt.Fprintf(b, "%sconst %s: %s = %s;\n", indent, id.Name, typStr, val)
		} else {
			fmt.Fprintf(b, "%sconst %s = %s;\n", indent, id.Name, val)
		}
		tr.declareLocal(id.Name)
	}
	return nil
}

func (tr *kageTranslator) emitFunc(b *strings.Builder, fn *ast.FuncDecl) error {
	tr.pushScope()
	defer tr.popScope()

	var params []string
	if fn.Type.Params != nil {
		paramIdx := 0
		for _, field := range fn.Type.Params.List {
			wt, err := tr.wgslType(field.Type)
			if err != nil {
				return err
			}
			if len(field.Names) == 0 {
				pname := fmt.Sprintf("_p%d", paramIdx)
				paramIdx++
				params = append(params, fmt.Sprintf("%s: %s", pname, wt))
				continue
			}
			for _, id := range field.Names {
				pname := id.Name
				if pname == "_" {
					pname = fmt.Sprintf("_p%d", paramIdx)
					paramIdx++
				}
				tr.declareLocal(pname)
				params = append(params, fmt.Sprintf("%s: %s", pname, wt))
			}
		}
	}

	retStr := ""
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		if len(fn.Type.Results.List) != 1 || len(fn.Type.Results.List[0].Names) > 1 {
			return tr.errf(fn.Type.Results.Pos(), "Kage functions support at most one return value")
		}
		wt, err := tr.wgslType(fn.Type.Results.List[0].Type)
		if err != nil {
			return err
		}
		retStr = " -> " + wt
	}

	tr.markLine(b, fn.Pos())
	fmt.Fprintf(b, "fn %s(%s)%s {\n", kageFuncWGSLName(fn.Name.Name), strings.Join(params, ", "), retStr)
	for _, stmt := range fn.Body.List {
		if err := tr.emitStmt(b, stmt, "\t"); err != nil {
			return err
		}
	}
	tr.markLine(b, fn.Body.Rbrace)
	b.WriteString("}\n")
	return nil
}

func (tr *kageTranslator) emitStmt(b *strings.Builder, stmt ast.Stmt, indent string) error {
	tr.markLine(b, stmt.Pos())
	switch s := stmt.(type) {
	case *ast.ReturnStmt:
		if len(s.Results) == 0 {
			fmt.Fprintf(b, "%sreturn;\n", indent)
			return nil
		}
		if len(s.Results) != 1 {
			return tr.errf(s.Pos(), "multiple return values are not supported in Kage")
		}
		val, err := tr.expr(s.Results[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%sreturn %s;\n", indent, val)
		return nil

	case *ast.AssignStmt:
		if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
			return tr.errf(s.Pos(), "multi-value assignments are not supported in Kage")
		}
		rhs, err := tr.expr(s.Rhs[0])
		if err != nil {
			return err
		}
		if s.Tok == token.DEFINE {
			id, ok := s.Lhs[0].(*ast.Ident)
			if !ok {
				return tr.errf(s.Lhs[0].Pos(), "short variable declaration requires an identifier")
			}
			if id.Name == "_" {
				fmt.Fprintf(b, "%s_ = %s;\n", indent, rhs)
				return nil
			}
			tr.declareLocal(id.Name)
			fmt.Fprintf(b, "%svar %s = %s;\n", indent, id.Name, rhs)
			return nil
		}
		lhs, err := tr.expr(s.Lhs[0])
		if err != nil {
			return err
		}
		op, ok := kageAssignOp(s.Tok)
		if !ok {
			return tr.errf(s.TokPos, "unsupported assignment operator %s", s.Tok)
		}
		fmt.Fprintf(b, "%s%s %s %s;\n", indent, lhs, op, rhs)
		return nil

	case *ast.DeclStmt:
		gd, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return tr.errf(s.Pos(), "unsupported local declaration")
		}
		switch gd.Tok {
		case token.CONST:
			for _, spec := range gd.Specs {
				if err := tr.emitConstSpec(b, spec.(*ast.ValueSpec), indent); err != nil {
					return err
				}
			}
			return nil
		case token.VAR:
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				var wt string
				if vs.Type != nil {
					var err error
					wt, err = tr.wgslType(vs.Type)
					if err != nil {
						return err
					}
				}
				for i, id := range vs.Names {
					tr.declareLocal(id.Name)
					if i < len(vs.Values) {
						val, err := tr.expr(vs.Values[i])
						if err != nil {
							return err
						}
						if wt != "" {
							fmt.Fprintf(b, "%svar %s: %s = %s;\n", indent, id.Name, wt, val)
						} else {
							fmt.Fprintf(b, "%svar %s = %s;\n", indent, id.Name, val)
						}
					} else {
						if wt == "" {
							return tr.errf(id.Pos(), "var %s requires a type or initializer", id.Name)
						}
						fmt.Fprintf(b, "%svar %s: %s;\n", indent, id.Name, wt)
					}
				}
			}
			return nil
		default:
			return tr.errf(gd.Pos(), "unsupported local %s declaration", gd.Tok)
		}

	case *ast.IncDecStmt:
		x, err := tr.expr(s.X)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s%s%s;\n", indent, x, s.Tok.String())
		return nil

	case *ast.IfStmt:
		if s.Init != nil {
			tr.pushScope()
			defer tr.popScope()
			fmt.Fprintf(b, "%s{\n", indent)
			if err := tr.emitStmt(b, s.Init, indent+"\t"); err != nil {
				return err
			}
			if err := tr.emitIfBody(b, s, indent+"\t"); err != nil {
				return err
			}
			fmt.Fprintf(b, "%s}\n", indent)
			return nil
		}
		return tr.emitIfBody(b, s, indent)

	case *ast.ForStmt:
		tr.pushScope()
		defer tr.popScope()
		var initStr, condStr, postStr string
		if s.Init != nil {
			var sb strings.Builder
			if err := tr.emitStmt(&sb, s.Init, ""); err != nil {
				return err
			}
			initStr = strings.TrimSuffix(strings.TrimSpace(sb.String()), ";")
		}
		if s.Cond != nil {
			var err error
			condStr, err = tr.expr(s.Cond)
			if err != nil {
				return err
			}
		}
		if s.Post != nil {
			var sb strings.Builder
			if err := tr.emitStmt(&sb, s.Post, ""); err != nil {
				return err
			}
			postStr = strings.TrimSuffix(strings.TrimSpace(sb.String()), ";")
		}
		fmt.Fprintf(b, "%sfor (%s; %s; %s) {\n", indent, initStr, condStr, postStr)
		for _, bs := range s.Body.List {
			if err := tr.emitStmt(b, bs, indent+"\t"); err != nil {
				return err
			}
		}
		fmt.Fprintf(b, "%s}\n", indent)
		return nil

	case *ast.BlockStmt:
		tr.pushScope()
		defer tr.popScope()
		fmt.Fprintf(b, "%s{\n", indent)
		for _, bs := range s.List {
			if err := tr.emitStmt(b, bs, indent+"\t"); err != nil {
				return err
			}
		}
		fmt.Fprintf(b, "%s}\n", indent)
		return nil

	case *ast.BranchStmt:
		if s.Label != nil {
			return tr.errf(s.Label.Pos(), "labeled %s is not supported in Kage", s.Tok)
		}
		switch s.Tok {
		case token.BREAK, token.CONTINUE:
			fmt.Fprintf(b, "%s%s;\n", indent, s.Tok.String())
			return nil
		default:
			return tr.errf(s.Pos(), "unsupported branch statement %s", s.Tok)
		}

	case *ast.ExprStmt:
		x, err := tr.expr(s.X)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s%s;\n", indent, x)
		return nil

	default:
		return tr.errf(stmt.Pos(), "unsupported statement %T in Kage surface shader", stmt)
	}
}

func (tr *kageTranslator) emitIfBody(b *strings.Builder, s *ast.IfStmt, indent string) error {
	cond, err := tr.expr(s.Cond)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "%sif (%s) {\n", indent, cond)
	tr.pushScope()
	for _, bs := range s.Body.List {
		if err := tr.emitStmt(b, bs, indent+"\t"); err != nil {
			tr.popScope()
			return err
		}
	}
	tr.popScope()
	if s.Else == nil {
		fmt.Fprintf(b, "%s}\n", indent)
		return nil
	}
	switch el := s.Else.(type) {
	case *ast.BlockStmt:
		fmt.Fprintf(b, "%s} else {\n", indent)
		tr.pushScope()
		for _, bs := range el.List {
			if err := tr.emitStmt(b, bs, indent+"\t"); err != nil {
				tr.popScope()
				return err
			}
		}
		tr.popScope()
		fmt.Fprintf(b, "%s}\n", indent)
		return nil
	case *ast.IfStmt:
		if el.Init != nil {
			fmt.Fprintf(b, "%s} else {\n", indent)
			if err := tr.emitStmt(b, el, indent+"\t"); err != nil {
				return err
			}
			fmt.Fprintf(b, "%s}\n", indent)
			return nil
		}
		fmt.Fprintf(b, "%s} else ", indent)
		var sub strings.Builder
		if err := tr.emitIfBody(&sub, el, indent); err != nil {
			return err
		}
		b.WriteString(strings.TrimPrefix(sub.String(), indent))
		return nil
	default:
		return tr.errf(s.Else.Pos(), "unsupported else branch %T", s.Else)
	}
}

func (tr *kageTranslator) expr(e ast.Expr) (string, error) {
	switch x := e.(type) {
	case *ast.BasicLit:
		switch x.Kind {
		case token.INT, token.FLOAT:
			return x.Value, nil
		default:
			return "", tr.errf(x.Pos(), "unsupported literal %s in Kage surface shader", x.Value)
		}

	case *ast.Ident:
		if !tr.isLocal(x.Name) {
			if kind, ok := tr.uniforms[x.Name]; ok {
				if kind == ParamBool {
					return fmt.Sprintf("(material.%s != 0u)", x.Name), nil
				}
				return "material." + x.Name, nil
			}
		}
		return x.Name, nil

	case *ast.ParenExpr:
		inner, err := tr.expr(x.X)
		if err != nil {
			return "", err
		}
		return "(" + inner + ")", nil

	case *ast.UnaryExpr:
		inner, err := tr.expr(x.X)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case token.SUB:
			return "(-" + inner + ")", nil
		case token.NOT:
			return "(!" + inner + ")", nil
		case token.XOR:
			return "(~" + inner + ")", nil
		case token.ADD:
			return inner, nil
		default:
			return "", tr.errf(x.OpPos, "unsupported unary operator %s", x.Op)
		}

	case *ast.BinaryExpr:
		l, err := tr.expr(x.X)
		if err != nil {
			return "", err
		}
		r, err := tr.expr(x.Y)
		if err != nil {
			return "", err
		}
		op, ok := kageBinaryOp(x.Op)
		if !ok {
			return "", tr.errf(x.OpPos, "unsupported binary operator %s", x.Op)
		}
		return fmt.Sprintf("(%s %s %s)", l, op, r), nil

	case *ast.SelectorExpr:
		base, err := tr.expr(x.X)
		if err != nil {
			return "", err
		}
		return base + "." + x.Sel.Name, nil

	case *ast.IndexExpr:
		base, err := tr.expr(x.X)
		if err != nil {
			return "", err
		}
		idx, err := tr.expr(x.Index)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s[%s]", base, idx), nil

	case *ast.CallExpr:
		id, ok := x.Fun.(*ast.Ident)
		if !ok {
			return "", tr.errf(x.Fun.Pos(), "unsupported call target in Kage surface shader")
		}
		return tr.callExpr(id, x.Args)

	default:
		return "", tr.errf(e.Pos(), "unsupported expression %T in Kage surface shader", e)
	}
}

func (tr *kageTranslator) callExpr(fn *ast.Ident, rawArgs []ast.Expr) (string, error) {
	name := fn.Name

	// sample(texParam, uv) -> textureSample(texParam, texParam_sampler, uv)
	if name == "sample" {
		if len(rawArgs) != 2 {
			return "", tr.errf(fn.Pos(), "sample expects 2 arguments (texture, uv)")
		}
		texID, ok := rawArgs[0].(*ast.Ident)
		if !ok || !tr.texByName[texID.Name] {
			return "", tr.errf(rawArgs[0].Pos(), "sample first argument must be a declared ParamTexture parameter")
		}
		uv, err := tr.expr(rawArgs[1])
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("textureSample(%s, %s_sampler, %s)", texID.Name, texID.Name, uv), nil
	}

	// imageNAt(uv) -> textureSample(texOrder[N], texOrder[N]_sampler, uv)
	if strings.HasPrefix(name, "image") && strings.HasSuffix(name, "At") && len(name) > len("imageAt") {
		idxStr := name[len("image") : len(name)-len("At")]
		if idx, err := strconv.Atoi(idxStr); err == nil && idx >= 0 {
			if len(rawArgs) != 1 {
				return "", tr.errf(fn.Pos(), "%s expects 1 uv argument", name)
			}
			if idx >= len(tr.texOrder) {
				return "", tr.errf(fn.Pos(), "%s references texture slot %d, but only %d ParamTexture parameters are declared", name, idx, len(tr.texOrder))
			}
			uv, err := tr.expr(rawArgs[0])
			if err != nil {
				return "", err
			}
			tname := tr.texOrder[idx]
			return fmt.Sprintf("textureSample(%s, %s_sampler, %s)", tname, tname, uv), nil
		}
	}

	args := make([]string, len(rawArgs))
	for i, a := range rawArgs {
		s, err := tr.expr(a)
		if err != nil {
			return "", err
		}
		args[i] = s
	}

	if name == "mod" {
		if len(args) != 2 {
			return "", tr.errf(fn.Pos(), "mod expects 2 arguments")
		}
		return fmt.Sprintf("((%s) - (%s) * floor((%s) / (%s)))", args[0], args[1], args[0], args[1]), nil
	}
	if name == "atan" && len(args) == 2 {
		return fmt.Sprintf("atan2(%s, %s)", args[0], args[1]), nil
	}

	if tr.helpers[name] {
		return fmt.Sprintf("%s(%s)", kageFuncWGSLName(name), strings.Join(args, ", ")), nil
	}

	// sceneDecals(worldPos, normal, rgb) -> scene_decals_draw(worldPos, normal, rgb, pbr_draw.visibility), which the caller's Prelude declares.
	if name == "sceneDecals" {
		if len(args) != 3 {
			return "", tr.errf(fn.Pos(), "sceneDecals expects 3 arguments (worldPos, normal, rgb)")
		}
		if !tr.hasDraw {
			return "", tr.errf(fn.Pos(), "sceneDecals needs CustomShaderDesc.DrawLayout, whose visibility it passes")
		}
		if !kagePreludeDeclaresSceneDecals.MatchString(tr.prelude) {
			return "", tr.errf(fn.Pos(), "sceneDecals needs a CustomShaderDesc.Prelude that declares scene_decals_draw")
		}
		return fmt.Sprintf("scene_decals_draw(%s, pbr_draw.visibility)", strings.Join(args, ", ")), nil
	}

	wgslName := kageCalleeWGSLName(name)
	return fmt.Sprintf("%s(%s)", wgslName, strings.Join(args, ", ")), nil
}

// kagePreludeDeclaresSceneDecals matches the declaration of scene_decals_draw, which the Kage builtin sceneDecals calls, in a CustomShaderDesc.Prelude.
var kagePreludeDeclaresSceneDecals = regexp.MustCompile(`\bfn\s+scene_decals_draw\s*\(`)

func kageCalleeWGSLName(name string) string {
	switch name {
	case "float":
		return "f32"
	case "int":
		return "i32"
	case "vec2":
		return "vec2<f32>"
	case "vec3":
		return "vec3<f32>"
	case "vec4":
		return "vec4<f32>"
	case "ivec2":
		return "vec2<i32>"
	case "ivec3":
		return "vec3<i32>"
	case "ivec4":
		return "vec4<i32>"
	case "mat2":
		return "mat2x2<f32>"
	case "mat3":
		return "mat3x3<f32>"
	case "mat4":
		return "mat4x4<f32>"
	case "inversesqrt":
		return "inverseSqrt"
	default:
		return name
	}
}

func kageAssignOp(tok token.Token) (string, bool) {
	switch tok {
	case token.ASSIGN:
		return "=", true
	case token.ADD_ASSIGN:
		return "+=", true
	case token.SUB_ASSIGN:
		return "-=", true
	case token.MUL_ASSIGN:
		return "*=", true
	case token.QUO_ASSIGN:
		return "/=", true
	case token.REM_ASSIGN:
		return "%=", true
	default:
		return "", false
	}
}

func kageBinaryOp(tok token.Token) (string, bool) {
	switch tok {
	case token.ADD, token.SUB, token.MUL, token.QUO, token.REM,
		token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ,
		token.LAND, token.LOR, token.AND, token.OR, token.XOR, token.SHL, token.SHR:
		return tok.String(), true
	default:
		return "", false
	}
}

// --- Validation and value coercion helpers ---

func validateParamDesc(label string, p ShaderParamDesc) error {
	if !isValidShaderIdent(p.Name) {
		return &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  "parameter name must be a non-reserved shader identifier",
		}
	}
	if !p.Kind.Valid() {
		return &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("invalid parameter kind %s", p.Kind),
		}
	}
	if p.StorageType != "" && p.Kind != ParamStorageBuffer {
		return &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("StorageType is only valid for ParamStorageBuffer, not %s", p.Kind),
		}
	}
	if p.Kind == ParamStorageBuffer && strings.TrimSpace(p.StorageType) != "" {
		st := strings.TrimSpace(p.StorageType)
		if strings.ContainsAny(st, ";{}\n\r") {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("invalid WGSL StorageType %q", p.StorageType),
			}
		}
	}
	if p.Compare != gpu.CompareUndefined {
		if p.Kind != ParamDepthTexture {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("Compare is only valid for ParamDepthTexture, not %s", p.Kind),
			}
		}
		if !validCompareFunc(p.Compare) {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("invalid Compare function %d", p.Compare),
			}
		}
	}
	if p.Min != nil || p.Max != nil {
		if p.Kind == ParamBool || p.Kind == ParamColor || p.Kind.IsTexture() || p.Kind == ParamMat3 || p.Kind == ParamMat4 || p.Kind == ParamStorageBuffer {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("Min/Max bounds are not supported for kind %s", p.Kind),
			}
		}
		if p.Min != nil && (math.IsNaN(*p.Min) || math.IsInf(*p.Min, 0)) {
			return &CustomMaterialError{Material: label, Param: p.Name, Message: "Min bound must be finite"}
		}
		if p.Max != nil && (math.IsNaN(*p.Max) || math.IsInf(*p.Max, 0)) {
			return &CustomMaterialError{Material: label, Param: p.Name, Message: "Max bound must be finite"}
		}
		if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("Min (%g) exceeds Max (%g)", *p.Min, *p.Max),
			}
		}
	}
	return nil
}

func validateParamDefaults(label string, params []ShaderParamDesc) error {
	for _, p := range params {
		if p.Default == nil {
			continue
		}
		switch p.Kind {
		case ParamFloat:
			if _, err := coerceFloat32(label, p, p.Default); err != nil {
				return err
			}
		case ParamVec2:
			if _, err := coerceVec2(label, p, p.Default); err != nil {
				return err
			}
		case ParamVec3:
			if _, err := coerceVec3(label, p, p.Default); err != nil {
				return err
			}
		case ParamVec4:
			if _, err := coerceVec4(label, p, p.Default); err != nil {
				return err
			}
		case ParamColor:
			if _, err := coerceColor(label, p, p.Default); err != nil {
				return err
			}
		case ParamInt:
			if _, err := coerceInt32(label, p, p.Default); err != nil {
				return err
			}
		case ParamBool:
			if _, ok := p.Default.(bool); !ok {
				return &CustomMaterialError{
					Material: label,
					Param:    p.Name,
					Message:  fmt.Sprintf("default must be bool, got %T", p.Default),
				}
			}
		case ParamTexture, ParamTexture3D, ParamTexture2DArray, ParamTextureCube:
			if _, err := parseFallbackTexel(label, p); err != nil {
				return err
			}
		case ParamDepthTexture:
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  "ParamDepthTexture does not accept a Default value; bind a depth texture with SetDepthTexture or SetRawDepthTexture",
			}
		case ParamMat3:
			if _, err := coerceMat3(label, p, p.Default); err != nil {
				return err
			}
		case ParamMat4:
			if _, err := coerceMat4(label, p, p.Default); err != nil {
				return err
			}
		case ParamStorageBuffer:
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  "ParamStorageBuffer does not accept a Default value; bind a buffer with SetStorageBuffer",
			}
		}
	}
	return nil
}

func checkMatFinite(label string, p ShaderParamDesc, elems []float32) error {
	for _, f := range elems {
		if !finite(f) {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("matrix element %v is not finite", f),
			}
		}
	}
	return nil
}

func coerceMat3(label string, p ShaderParamDesc, val any) (math3d.Mat3, error) {
	var out math3d.Mat3
	switch v := val.(type) {
	case math3d.Mat3:
		out = v
	case [9]float32:
		out = math3d.Mat3(v)
	default:
		return math3d.Mat3{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected math3d.Mat3 or [9]float32, got %T", val),
		}
	}
	if err := checkMatFinite(label, p, out[:]); err != nil {
		return math3d.Mat3{}, err
	}
	return out, nil
}

func coerceMat4(label string, p ShaderParamDesc, val any) (math3d.Mat4, error) {
	var out math3d.Mat4
	switch v := val.(type) {
	case math3d.Mat4:
		out = v
	case [16]float32:
		out = math3d.Mat4(v)
	default:
		return math3d.Mat4{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected math3d.Mat4 or [16]float32, got %T", val),
		}
	}
	if err := checkMatFinite(label, p, out[:]); err != nil {
		return math3d.Mat4{}, err
	}
	return out, nil
}

// encodeMat3Std140 writes m into dst[:48] in WGSL/std140 mat3x3<f32> layout
// (three 16-byte-padded columns: col c at byte offset c*16, with trailing 4 bytes zeroed)
// and reports whether any byte in dst changed.
func encodeMat3Std140(dst []byte, m math3d.Mat3) bool {
	changed := false
	put := func(off int, v float32) {
		bits := math.Float32bits(v)
		if binary.LittleEndian.Uint32(dst[off:]) != bits {
			binary.LittleEndian.PutUint32(dst[off:], bits)
			changed = true
		}
	}
	for c := range 3 {
		base := c * 16
		put(base+0, m[c*3+0])
		put(base+4, m[c*3+1])
		put(base+8, m[c*3+2])
		put(base+12, 0)
	}
	return changed
}

// encodeMat4Std140 writes m into dst[:64] in WGSL/std140 column-major mat4x4<f32> layout
// and reports whether any byte in dst changed.
func encodeMat4Std140(dst []byte, m math3d.Mat4) bool {
	changed := false
	for i, f := range m {
		bits := math.Float32bits(f)
		off := i * 4
		if binary.LittleEndian.Uint32(dst[off:]) != bits {
			binary.LittleEndian.PutUint32(dst[off:], bits)
			changed = true
		}
	}
	return changed
}

func parseFallbackTexel(label string, p ShaderParamDesc) ([4]byte, error) {
	if p.Default == nil {
		return [4]byte{255, 255, 255, 255}, nil
	}
	switch v := p.Default.(type) {
	case [4]byte:
		return v, nil
	case color.RGBA:
		return [4]byte{v.R, v.G, v.B, v.A}, nil
	case color.NRGBA:
		return [4]byte{v.R, v.G, v.B, v.A}, nil
	case core.Color:
		if v == core.Transparent {
			return [4]byte{0, 0, 0, 0}, nil
		}
		return [4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}, nil
	default:
		return [4]byte{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("texture fallback default must be nil, [4]byte, color.RGBA, color.NRGBA, or core.Color, got %T", p.Default),
		}
	}
}

func checkFiniteRange(label string, p ShaderParamDesc, vals ...float64) error {
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("value %v is not finite", v),
			}
		}
		if p.Min != nil && v < *p.Min {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("value %g is below minimum %g", v, *p.Min),
			}
		}
		if p.Max != nil && v > *p.Max {
			return &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("value %g exceeds maximum %g", v, *p.Max),
			}
		}
	}
	return nil
}

func coerceFloat32(label string, p ShaderParamDesc, val any) (float32, error) {
	var f float64
	switch v := val.(type) {
	case float32:
		f = float64(v)
	case float64:
		f = v
	default:
		return 0, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected float32 or float64, got %T", val),
		}
	}
	if err := checkFiniteRange(label, p, f); err != nil {
		return 0, err
	}
	f32 := float32(f)
	if !finite(f32) {
		return 0, &CustomMaterialError{Material: label, Param: p.Name, Message: fmt.Sprintf("value %g overflows float32", f)}
	}
	return f32, nil
}

func coerceVec2(label string, p ShaderParamDesc, val any) (math3d.Vec2, error) {
	var x, y float64
	switch v := val.(type) {
	case math3d.Vec2:
		x, y = float64(v.X), float64(v.Y)
	case [2]float32:
		x, y = float64(v[0]), float64(v[1])
	case [2]float64:
		x, y = v[0], v[1]
	default:
		return math3d.Vec2{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected math3d.Vec2 or [2]float32, got %T", val),
		}
	}
	if err := checkFiniteRange(label, p, x, y); err != nil {
		return math3d.Vec2{}, err
	}
	out := math3d.Vec2{X: float32(x), Y: float32(y)}
	if !finite(out.X) || !finite(out.Y) {
		return math3d.Vec2{}, &CustomMaterialError{Material: label, Param: p.Name, Message: "vec2 overflows float32"}
	}
	return out, nil
}

func coerceVec3(label string, p ShaderParamDesc, val any) (math3d.Vec3, error) {
	var x, y, z float64
	switch v := val.(type) {
	case math3d.Vec3:
		x, y, z = float64(v.X), float64(v.Y), float64(v.Z)
	case [3]float32:
		x, y, z = float64(v[0]), float64(v[1]), float64(v[2])
	case [3]float64:
		x, y, z = v[0], v[1], v[2]
	default:
		return math3d.Vec3{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected math3d.Vec3 or [3]float32, got %T", val),
		}
	}
	if err := checkFiniteRange(label, p, x, y, z); err != nil {
		return math3d.Vec3{}, err
	}
	out := math3d.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
	if !finite3(out) {
		return math3d.Vec3{}, &CustomMaterialError{Material: label, Param: p.Name, Message: "vec3 overflows float32"}
	}
	return out, nil
}

func coerceVec4(label string, p ShaderParamDesc, val any) (math3d.Vec4, error) {
	var x, y, z, w float64
	switch v := val.(type) {
	case math3d.Vec4:
		x, y, z, w = float64(v.X), float64(v.Y), float64(v.Z), float64(v.W)
	case [4]float32:
		x, y, z, w = float64(v[0]), float64(v[1]), float64(v[2]), float64(v[3])
	case [4]float64:
		x, y, z, w = v[0], v[1], v[2], v[3]
	default:
		return math3d.Vec4{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected math3d.Vec4 or [4]float32, got %T", val),
		}
	}
	if err := checkFiniteRange(label, p, x, y, z, w); err != nil {
		return math3d.Vec4{}, err
	}
	out := math3d.Vec4{X: float32(x), Y: float32(y), Z: float32(z), W: float32(w)}
	if !finite(out.X) || !finite(out.Y) || !finite(out.Z) || !finite(out.W) {
		return math3d.Vec4{}, &CustomMaterialError{Material: label, Param: p.Name, Message: "vec4 overflows float32"}
	}
	return out, nil
}

func coerceColor(label string, p ShaderParamDesc, val any) (math3d.Vec4, error) {
	switch v := val.(type) {
	case core.Color:
		return colorToVec4(v), nil
	case color.RGBA:
		return math3d.Vec4{
			X: float32(v.R) / 255,
			Y: float32(v.G) / 255,
			Z: float32(v.B) / 255,
			W: float32(v.A) / 255,
		}, nil
	case color.NRGBA:
		return math3d.Vec4{
			X: float32(v.R) / 255,
			Y: float32(v.G) / 255,
			Z: float32(v.B) / 255,
			W: float32(v.A) / 255,
		}, nil
	case math3d.Vec4, [4]float32, [4]float64:
		return coerceVec4(label, p, v)
	case string:
		c, err := csscolor.Parse(v)
		if err != nil {
			return math3d.Vec4{}, &CustomMaterialError{
				Material: label,
				Param:    p.Name,
				Message:  fmt.Sprintf("invalid CSS color %q", v),
				Err:      err,
			}
		}
		return colorToVec4(c), nil
	default:
		return math3d.Vec4{}, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected core.Color, color.RGBA, color.NRGBA, vec4, or CSS color string, got %T", val),
		}
	}
}

func coerceInt32(label string, p ShaderParamDesc, val any) (int32, error) {
	var i int64
	switch v := val.(type) {
	case int32:
		i = int64(v)
	case int:
		i = int64(v)
	default:
		return 0, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("expected int32 or int, got %T", val),
		}
	}
	if i < math.MinInt32 || i > math.MaxInt32 {
		return 0, &CustomMaterialError{
			Material: label,
			Param:    p.Name,
			Message:  fmt.Sprintf("int value %d overflows int32", i),
		}
	}
	if err := checkFiniteRange(label, p, float64(i)); err != nil {
		return 0, err
	}
	return int32(i), nil
}

func colorToVec4(c core.Color) math3d.Vec4 {
	if c == core.Transparent {
		return math3d.Vec4{}
	}
	r, g, b, a := c.Components()
	return math3d.Vec4{X: float32(r), Y: float32(g), Z: float32(b), W: float32(a)}
}

func isValidShaderIdent(name string) bool {
	if name == "" || strings.HasPrefix(name, "_r3d_") || strings.HasPrefix(name, "_R3D") || strings.HasPrefix(name, "_kage_") {
		return false
	}
	for i := range len(name) {
		ch := name[i]
		if i == 0 {
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_') {
				return false
			}
		} else {
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_') {
				return false
			}
		}
	}
	switch name {
	case "_", "fn", "var", "let", "const", "struct", "return", "if", "else", "for", "while", "loop", "break", "continue",
		"switch", "case", "default", "discard", "true", "false", "material", "camera", "MaterialParams", "Camera",
		"f32", "i32", "u32", "bool", "float", "int", "vec2", "vec3", "vec4", "mat2", "mat3", "mat4", "sampler":
		return false
	}
	return true
}

func alignUp(n, align int) int {
	if align <= 1 {
		return n
	}
	return (n + align - 1) / align * align
}

func customMatLabel(base, suffix string) string {
	if base == "" {
		return "render3d.custom." + suffix
	}
	return base + "." + suffix
}

func parseGoParseError(err error, lineOffset int) (line, col int, msg string) {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		first := list[0]
		return max(first.Pos.Line-lineOffset, 1), first.Pos.Column, first.Msg
	}
	return 0, 0, err.Error()
}

func parseWGSLDiag(err error) (line, col int, msg string) {
	raw := err.Error()
	var ge gpu.Error
	if errors.As(err, &ge) && ge.Message != "" {
		raw = ge.Message
	}
	trimmed := strings.TrimSpace(raw)
	first, rest, hasRest := strings.Cut(trimmed, "\n")
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first), "shader:"))
	if lStr, afterL, ok := strings.Cut(s, ":"); ok {
		if l, lErr := strconv.Atoi(strings.TrimSpace(lStr)); lErr == nil && l > 0 {
			if cStr, afterC, ok2 := strings.Cut(afterL, ":"); ok2 {
				if c, cErr := strconv.Atoi(strings.TrimSpace(cStr)); cErr == nil && c > 0 {
					m := strings.TrimSpace(afterC)
					if hasRest {
						m += "\n" + rest
					}
					return l, c, m
				}
			}
			m := strings.TrimSpace(afterL)
			if hasRest {
				m += "\n" + rest
			}
			return l, 0, m
		}
	}
	return 0, 0, trimmed
}
