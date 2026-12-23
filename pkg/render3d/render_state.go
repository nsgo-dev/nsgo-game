package render3d

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidRenderState is wrapped by errors returned when validating a [PipelineRenderState].
var ErrInvalidRenderState = errors.New("render3d: invalid pipeline render state")

// Bit flags packed into [PBRDrawUniform]'s visibility.y field (bits 19-22, above
// dither dissolve bits 0-15, AlphaHash bit 16, Triplanar bit 17, and
// [VisibilityNoReceiveShadowBit] bit 18; leaving bits 23-30 for scenemodel's
// decal owner tag and bit 31 for InvertDither).
const (
	DrawFlagNoFog       uint32 = 1 << 19 // 524288u: skip scene fog attenuation
	DrawFlagNoToneMap   uint32 = 1 << 20 // 1048576u: skip tone mapping while preserving sRGB/linear encoding
	DrawFlagFlatShading uint32 = 1 << 21 // 2097152u: use geometric face normals via dpdx/dpdy(world_pos)
	DrawFlagDithering   uint32 = 1 << 22 // 4194304u: apply 8-bit output debanding
)

// Bit flags packed into [MaterialUniforms]'s visibility.z field (bits 0-4).
const (
	MaterialFlagAlphaHash   uint32 = 1 << 0 // 1u: screen-space alpha-hashed discard
	MaterialFlagNoFog       uint32 = 1 << 1 // 2u: skip scene fog attenuation
	MaterialFlagNoToneMap   uint32 = 1 << 2 // 4u: skip tone mapping while preserving sRGB/linear encoding
	MaterialFlagFlatShading uint32 = 1 << 3 // 8u: use geometric face normals via dpdx/dpdy(world_pos)
	MaterialFlagDithering   uint32 = 1 << 4 // 16u: apply 8-bit output debanding
)

// BlendPreset names a standard color/alpha blend equation for [PipelineRenderState].
type BlendPreset uint8

const (
	// BlendPresetDefault keeps the pipeline's built-in blend state (opaque for opaque/mask pipelines, or gpu.BlendAlpha for AlphaBlend pipelines).
	BlendPresetDefault BlendPreset = iota
	// BlendPresetNormal uses standard straight alpha blending (src*srcAlpha + dst*(1-srcAlpha)).
	BlendPresetNormal
	// BlendPresetAdd uses additive blending (src*srcAlpha + dst).
	BlendPresetAdd
	// BlendPresetMultiply uses multiplicative blending (src*dst).
	BlendPresetMultiply
	// BlendPresetScreen uses screen blending (src*(1-dst) + dst).
	BlendPresetScreen
	// BlendPresetPremultipliedAlpha uses premultiplied alpha blending (src + dst*(1-srcAlpha)).
	BlendPresetPremultipliedAlpha
	// BlendPresetSubtractive uses subtractive blending (dst - src*srcAlpha, preserving destination alpha).
	BlendPresetSubtractive
)

// String returns the canonical lowercase name of p.
func (p BlendPreset) String() string {
	switch p {
	case BlendPresetDefault:
		return "default"
	case BlendPresetNormal:
		return "normal"
	case BlendPresetAdd:
		return "add"
	case BlendPresetMultiply:
		return "multiply"
	case BlendPresetScreen:
		return "screen"
	case BlendPresetPremultipliedAlpha:
		return "premultiplied_alpha"
	case BlendPresetSubtractive:
		return "subtractive"
	default:
		return fmt.Sprintf("BlendPreset(%d)", uint8(p))
	}
}

// Valid reports whether p is a recognized [BlendPreset].
func (p BlendPreset) Valid() bool {
	return p <= BlendPresetSubtractive
}

// BlendState returns a fresh [gpu.BlendState] for p, or nil for [BlendPresetDefault] or unknown presets.
func (p BlendPreset) BlendState() *gpu.BlendState {
	switch p {
	case BlendPresetNormal:
		return gpu.BlendAlpha()
	case BlendPresetAdd:
		return gpu.BlendAdditive()
	case BlendPresetMultiply:
		return gpu.BlendMultiply()
	case BlendPresetScreen:
		return BlendScreen()
	case BlendPresetPremultipliedAlpha:
		return gpu.BlendPremultipliedAlpha()
	case BlendPresetSubtractive:
		return BlendSubtractive()
	default:
		return nil
	}
}

// BlendScreen returns screen blending (src*(1-dst) + dst).
func BlendScreen() *gpu.BlendState {
	return &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendOneMinusDst, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOneMinusDstAlpha, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
	}
}

// BlendSubtractive returns subtractive blending (dst - src*srcAlpha) while preserving destination alpha.
func BlendSubtractive() *gpu.BlendState {
	return &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendSrcAlpha, DstFactor: gpu.BlendOne, Operation: gpu.BlendReverseSubtract},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendZero, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
	}
}

// StencilState configures hardware stencil comparison, stencil buffer updates, masks, and the dynamic stencil reference value.
type StencilState struct {
	// Front configures stencil comparison and update operations for front-facing primitives.
	Front gpu.StencilFaceState
	// Back configures stencil comparison and update operations for back-facing primitives.
	Back gpu.StencilFaceState
	// ReadMask masks both the stencil reference and stored stencil value before comparison (0 defaults to 0xFF).
	ReadMask uint32
	// WriteMask masks bits written to the stencil buffer (0 defaults to 0xFF; use gpu.StencilKeep ops to disable writes).
	WriteMask uint32
	// Reference is the dynamic stencil reference value passed to [gpu.RenderPass.SetStencilReference] when drawing.
	Reference uint32
}

// IsZero reports whether s leaves all stencil fields at their zero defaults.
func (s StencilState) IsZero() bool {
	return s == (StencilState{})
}

// UsesStencil reports whether s configures stencil testing, stencil updates, custom masks, or a non-zero reference.
func (s StencilState) UsesStencil() bool {
	for _, f := range [2]gpu.StencilFaceState{s.Front, s.Back} {
		if (f.Compare != gpu.CompareUndefined && f.Compare != gpu.CompareAlways) ||
			f.FailOp != gpu.StencilKeep ||
			f.DepthFailOp != gpu.StencilKeep ||
			f.PassOp != gpu.StencilKeep {
			return true
		}
	}
	return (s.ReadMask != 0 && s.ReadMask != 0xFF) ||
		(s.WriteMask != 0 && s.WriteMask != 0xFF) ||
		s.Reference != 0
}

// Validate checks that s's comparison functions and stencil operations are valid.
func (s StencilState) Validate() error {
	for _, pair := range [2]struct {
		name string
		face gpu.StencilFaceState
	}{{"Front", s.Front}, {"Back", s.Back}} {
		if !validCompareFunc(pair.face.Compare) {
			return fmt.Errorf("%w: Stencil.%s.Compare = %d is invalid", ErrInvalidRenderState, pair.name, pair.face.Compare)
		}
		if !validStencilOp(pair.face.FailOp) {
			return fmt.Errorf("%w: Stencil.%s.FailOp = %d is invalid", ErrInvalidRenderState, pair.name, pair.face.FailOp)
		}
		if !validStencilOp(pair.face.DepthFailOp) {
			return fmt.Errorf("%w: Stencil.%s.DepthFailOp = %d is invalid", ErrInvalidRenderState, pair.name, pair.face.DepthFailOp)
		}
		if !validStencilOp(pair.face.PassOp) {
			return fmt.Errorf("%w: Stencil.%s.PassOp = %d is invalid", ErrInvalidRenderState, pair.name, pair.face.PassOp)
		}
	}
	return nil
}

// ApplyToDepthStencil copies s's front/back face states and masks onto ds when ds is non-nil and s is non-zero.
func (s StencilState) ApplyToDepthStencil(ds *gpu.DepthStencilState) {
	if ds == nil || s.IsZero() {
		return
	}
	ds.StencilFront = s.Front
	ds.StencilBack = s.Back
	ds.StencilReadMask = s.ReadMask
	ds.StencilWriteMask = s.WriteMask
}

// PipelineRenderState configures per-material GPU pipeline state and dynamic render-pass state.
// The zero value leaves every setting at the pipeline's built-in default with zero extra pipeline compilation.
type PipelineRenderState struct {
	// ColorWriteMask selects which RGBA channels are written. Zero defaults to [gpu.ColorWriteAll]; set [gpu.ColorWriteNone] or NoColorWrite to disable all color writes.
	ColorWriteMask gpu.ColorWriteMask
	// NoColorWrite explicitly disables all color channel writes (equivalent to ColorWriteMask = [gpu.ColorWriteNone]).
	NoColorWrite bool
	// Blend overrides the color target's blend state when non-nil, taking precedence over BlendPreset.
	Blend *gpu.BlendState
	// BlendPreset selects a named blend equation when Blend is nil. Zero ([BlendPresetDefault]) keeps the pipeline's default blend state.
	BlendPreset BlendPreset
	// BlendConstant sets the constant RGBA blend color passed to [gpu.RenderPass.SetBlendConstant] when HasBlendConstant is true or when Blend references [gpu.BlendConstant] or [gpu.BlendOneMinusConstant].
	BlendConstant [4]float32
	// HasBlendConstant forces [PipelineRenderState.ApplyPassState] to emit [gpu.RenderPass.SetBlendConstant] with BlendConstant even if Blend is nil.
	HasBlendConstant bool
	// DepthCompare overrides the depth test comparison function when non-zero ([gpu.CompareUndefined] keeps the pipeline default).
	DepthCompare gpu.CompareFunc
	// DepthWrite overrides depth buffer writing when non-nil (nil keeps the pipeline default).
	DepthWrite *bool
	// DepthBias applies a constant hardware depth offset (in depth-buffer units) to rasterized fragments.
	DepthBias int32
	// DepthBiasSlopeScale applies a slope-dependent hardware depth offset to rasterized fragments.
	DepthBiasSlopeScale float32
	// DepthBiasClamp clamps the maximum (or minimum when negative) hardware depth bias applied to fragments.
	DepthBiasClamp float32
	// Stencil configures hardware stencil testing, stencil buffer updates, and the dynamic stencil reference value.
	Stencil StencilState
}

// IsZero reports whether s leaves every pipeline and dynamic render-pass setting at its built-in default.
func (s PipelineRenderState) IsZero() bool {
	return s.ColorWriteMask == 0 &&
		!s.NoColorWrite &&
		s.Blend == nil &&
		s.BlendPreset == BlendPresetDefault &&
		!s.HasBlendConstant &&
		s.BlendConstant == [4]float32{} &&
		s.DepthCompare == gpu.CompareUndefined &&
		s.DepthWrite == nil &&
		s.DepthBias == 0 &&
		s.DepthBiasSlopeScale == 0 &&
		s.DepthBiasClamp == 0 &&
		s.Stencil.IsZero()
}

// Clone returns a deep copy of s, duplicating Blend and DepthWrite pointers.
func (s PipelineRenderState) Clone() PipelineRenderState {
	out := s
	if s.Blend != nil {
		b := *s.Blend
		out.Blend = &b
	}
	if s.DepthWrite != nil {
		dw := *s.DepthWrite
		out.DepthWrite = &dw
	}
	return out
}

// Validate checks that every field of s has a valid enum value and finite floating-point parameters.
func (s PipelineRenderState) Validate() error {
	if s.ColorWriteMask&^(gpu.ColorWriteAll|gpu.ColorWriteNone) != 0 {
		return fmt.Errorf("%w: invalid ColorWriteMask 0x%x", ErrInvalidRenderState, uint8(s.ColorWriteMask))
	}
	if !s.BlendPreset.Valid() {
		return fmt.Errorf("%w: invalid BlendPreset %d", ErrInvalidRenderState, s.BlendPreset)
	}
	if s.Blend != nil {
		if err := validateBlendState(s.Blend); err != nil {
			return err
		}
	}
	if !validCompareFunc(s.DepthCompare) {
		return fmt.Errorf("%w: invalid DepthCompare %d", ErrInvalidRenderState, s.DepthCompare)
	}
	if !finite(s.DepthBiasSlopeScale) {
		return fmt.Errorf("%w: DepthBiasSlopeScale = %v must be finite", ErrInvalidRenderState, s.DepthBiasSlopeScale)
	}
	if !finite(s.DepthBiasClamp) {
		return fmt.Errorf("%w: DepthBiasClamp = %v must be finite", ErrInvalidRenderState, s.DepthBiasClamp)
	}
	for i, c := range s.BlendConstant {
		if !finite(c) {
			return fmt.Errorf("%w: BlendConstant[%d] = %v must be finite", ErrInvalidRenderState, i, c)
		}
	}
	if err := s.Stencil.Validate(); err != nil {
		return err
	}
	return nil
}

// EffectiveColorWriteMask resolves s.ColorWriteMask and s.NoColorWrite into a concrete [gpu.ColorWriteMask].
// Zero defaults to [gpu.ColorWriteAll]; setting NoColorWrite or [gpu.ColorWriteNone] returns [gpu.ColorWriteNone].
func (s PipelineRenderState) EffectiveColorWriteMask() gpu.ColorWriteMask {
	if s.NoColorWrite || s.ColorWriteMask == gpu.ColorWriteNone {
		return gpu.ColorWriteNone
	}
	if s.ColorWriteMask == 0 {
		return gpu.ColorWriteAll
	}
	return s.ColorWriteMask
}

// EffectiveBlend returns the resolved blend state for s: a copy of s.Blend when non-nil,
// s.BlendPreset.BlendState() when BlendPreset is non-zero, or defaultBlend otherwise.
func (s PipelineRenderState) EffectiveBlend(defaultBlend *gpu.BlendState) *gpu.BlendState {
	if s.Blend != nil {
		b := *s.Blend
		return &b
	}
	if preset := s.BlendPreset.BlendState(); preset != nil {
		return preset
	}
	return defaultBlend
}

// UsesBlendConstant reports whether drawing with s requires calling [gpu.RenderPass.SetBlendConstant].
func (s PipelineRenderState) UsesBlendConstant() bool {
	return s.HasBlendConstant || blendStateUsesConstant(s.Blend)
}

func blendStateUsesConstant(b *gpu.BlendState) bool {
	if b == nil {
		return false
	}
	for _, f := range [4]gpu.BlendFactor{
		b.Color.SrcFactor,
		b.Color.DstFactor,
		b.Alpha.SrcFactor,
		b.Alpha.DstFactor,
	} {
		if f == gpu.BlendConstant || f == gpu.BlendOneMinusConstant {
			return true
		}
	}
	return false
}

// ApplyToTarget applies s's color write mask and blend override (if any) to target.
func (s PipelineRenderState) ApplyToTarget(target *gpu.ColorTargetState) {
	if target == nil {
		return
	}
	if s.NoColorWrite || s.ColorWriteMask != 0 {
		target.WriteMask = s.EffectiveColorWriteMask()
	} else if target.WriteMask == 0 {
		target.WriteMask = gpu.ColorWriteAll
	}
	if s.Blend != nil || s.BlendPreset != BlendPresetDefault {
		target.Blend = s.EffectiveBlend(target.Blend)
	}
}

// ApplyToDepthStencil applies s's depth compare, depth write, hardware depth bias, and stencil configuration to ds.
func (s PipelineRenderState) ApplyToDepthStencil(ds *gpu.DepthStencilState) {
	if ds == nil {
		return
	}
	if s.DepthCompare != gpu.CompareUndefined {
		ds.DepthCompare = s.DepthCompare
	}
	if s.DepthWrite != nil {
		ds.DepthWrite = *s.DepthWrite
	}
	if s.DepthBias != 0 {
		ds.DepthBias = s.DepthBias
	}
	if s.DepthBiasSlopeScale != 0 {
		ds.DepthBiasSlopeScale = s.DepthBiasSlopeScale
	}
	if s.DepthBiasClamp != 0 {
		ds.DepthBiasClamp = s.DepthBiasClamp
	}
	s.Stencil.ApplyToDepthStencil(ds)
}

// ApplyPassState emits [gpu.RenderPass.SetStencilReference] and [gpu.RenderPass.SetBlendConstant] on pass when configured on s.
// It is a no-op when pass is nil or s uses neither stencil nor blend constant.
func (s PipelineRenderState) ApplyPassState(pass *gpu.RenderPass) {
	if pass == nil {
		return
	}
	if s.Stencil.UsesStencil() {
		pass.SetStencilReference(s.Stencil.Reference)
	}
	if s.UsesBlendConstant() {
		pass.SetBlendConstant(s.BlendConstant[0], s.BlendConstant[1], s.BlendConstant[2], s.BlendConstant[3])
	}
}

// MaskRenderState returns the first-pass [PipelineRenderState] for f, writing ref (defaulting to 1 when 0)
// into the stencil buffer wherever the subject passes the depth test so a subsequent effect pass can test against it.
func (f StencilFeature) MaskRenderState(ref uint32) PipelineRenderState {
	if ref == 0 {
		ref = 1
	}
	face := gpu.StencilFaceState{
		Compare:     gpu.CompareAlways,
		FailOp:      gpu.StencilKeep,
		DepthFailOp: gpu.StencilKeep,
		PassOp:      gpu.StencilReplace,
	}
	return PipelineRenderState{
		Stencil: StencilState{
			Front:     face,
			Back:      face,
			ReadMask:  0xFF,
			WriteMask: 0xFF,
			Reference: ref,
		},
	}
}

// PassRenderState returns the second-pass [PipelineRenderState] for f matching ref (defaulting to 1 when 0)
// using standard forward-Z depth comparison (equivalent to [StencilFeature.PassRenderStateForDepth](ref, false)):
//   - [StencilOutline]: tests stencil != ref (CompareNotEqual, Keep) to draw only the expanded silhouette outside the subject mask.
//   - [StencilXRay]: tests stencil == ref (CompareEqual, Keep) with DepthCompare = CompareGreater (callers using ReversedZ should call PassRenderStateForDepth(ref, true) or override DepthCompare = CompareLess), DepthWrite = false, and alpha blending so occluded regions show through with the X-ray tint.
func (f StencilFeature) PassRenderState(ref uint32) PipelineRenderState {
	return f.PassRenderStateForDepth(ref, false)
}

// PassRenderStateForDepth returns the second-pass [PipelineRenderState] for f matching ref (defaulting to 1 when 0),
// selecting [gpu.CompareLess] (when reversedZ is true) or [gpu.CompareGreater] (when reversedZ is false) for [StencilXRay]'s occluded depth test.
func (f StencilFeature) PassRenderStateForDepth(ref uint32, reversedZ bool) PipelineRenderState {
	if ref == 0 {
		ref = 1
	}
	switch f.Mode {
	case StencilXRay:
		dw := false
		depthCmp := gpu.CompareGreater
		if reversedZ {
			depthCmp = gpu.CompareLess
		}
		face := gpu.StencilFaceState{
			Compare:     gpu.CompareEqual,
			FailOp:      gpu.StencilKeep,
			DepthFailOp: gpu.StencilKeep,
			PassOp:      gpu.StencilKeep,
		}
		return PipelineRenderState{
			BlendPreset:  BlendPresetNormal,
			DepthCompare: depthCmp,
			DepthWrite:   &dw,
			Stencil: StencilState{
				Front:     face,
				Back:      face,
				ReadMask:  0xFF,
				WriteMask: 0x00,
				Reference: ref,
			},
		}
	default:
		// StencilOutline
		face := gpu.StencilFaceState{
			Compare:     gpu.CompareNotEqual,
			FailOp:      gpu.StencilKeep,
			DepthFailOp: gpu.StencilKeep,
			PassOp:      gpu.StencilKeep,
		}
		return PipelineRenderState{
			Stencil: StencilState{
				Front:     face,
				Back:      face,
				ReadMask:  0xFF,
				WriteMask: 0x00,
				Reference: ref,
			},
		}
	}
}

// StencilMaskRenderState returns the stencil-mask first-pass [PipelineRenderState] when m.Features.Stencil is configured.
func (m Material) StencilMaskRenderState(ref uint32) (PipelineRenderState, bool) {
	if m.Features.Stencil == nil {
		return PipelineRenderState{}, false
	}
	return m.Features.Stencil.MaskRenderState(ref), true
}

// StencilPassRenderState returns the stencil effect second-pass [PipelineRenderState] when m.Features.Stencil is configured.
func (m Material) StencilPassRenderState(ref uint32) (PipelineRenderState, bool) {
	if m.Features.Stencil == nil {
		return PipelineRenderState{}, false
	}
	return m.Features.Stencil.PassRenderState(ref), true
}

func validStencilOp(op gpu.StencilOperation) bool {
	return op <= gpu.StencilDecrementWrap
}

func validateBlendState(b *gpu.BlendState) error {
	for _, pair := range [2]struct {
		name string
		comp gpu.BlendComponent
	}{{"Color", b.Color}, {"Alpha", b.Alpha}} {
		if pair.comp.SrcFactor > gpu.BlendOneMinusConstant {
			return fmt.Errorf("%w: Blend.%s.SrcFactor = %d is invalid", ErrInvalidRenderState, pair.name, pair.comp.SrcFactor)
		}
		if pair.comp.DstFactor > gpu.BlendOneMinusConstant {
			return fmt.Errorf("%w: Blend.%s.DstFactor = %d is invalid", ErrInvalidRenderState, pair.name, pair.comp.DstFactor)
		}
		if pair.comp.Operation > gpu.BlendMax {
			return fmt.Errorf("%w: Blend.%s.Operation = %d is invalid", ErrInvalidRenderState, pair.name, pair.comp.Operation)
		}
	}
	return nil
}

// renderStateHelpersWGSL provides shared WGSL helpers for per-material FlatShading
// (geometric face normal via screen-space derivatives with safe fallback when derivatives
// are zero on software renderers) and 8-bit output debanding (Interleaved Gradient Noise).
const renderStateHelpersWGSL = `
fn r3d_flat_normal(geom_n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>) -> vec3<f32> {
	let c = cross(dp1, dp2);
	let len2 = dot(c, c);
	if (len2 > 1e-12) {
		var fn_vec = c / sqrt(len2);
		if (dot(fn_vec, geom_n) < 0.0) {
			fn_vec = -fn_vec;
		}
		return fn_vec;
	}
	return geom_n;
}

fn r3d_dither_8bit(rgb: vec3<f32>, frag_xy: vec2<f32>) -> vec3<f32> {
	let noise = fract(52.9829189 * fract(dot(floor(frag_xy), vec2<f32>(0.06711056, 0.00583715))));
	return clamp(rgb + vec3<f32>((noise - 0.5) / 255.0), vec3<f32>(0.0), vec3<f32>(1.0));
}
`
