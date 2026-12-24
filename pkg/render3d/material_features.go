package render3d

import (
	"fmt"
	"math"
)

// RimFeature adds a view-edge tint to lit surfaces.
type RimFeature struct{ Amount, Tint float32 }

// BacklightFeature adds wrapped light response for thin surfaces.
type BacklightFeature struct{ Color [3]float32 }

// AnisotropyFeature selects anisotropic GGX response, an optional tangent-plane rotation in radians, and an optional flow map.
type AnisotropyFeature struct {
	Strength    float32
	Rotation    float32
	FlowMap     *GPUTexture
	FlowSampler *GPUSampler
}

// DetailFeature describes optional second albedo/normal layers and a mask.
type DetailFeature struct {
	Albedo, Normal, Mask                      *GPUTexture
	AlbedoSampler, NormalSampler, MaskSampler *GPUSampler
	Blend                                     DetailBlendMode
	UVSet                                     uint8
}

// DetailBlendMode controls composition of a detail albedo layer.
type DetailBlendMode uint8

const (
	DetailMultiply DetailBlendMode = iota
	DetailAdd
	DetailOverlay
)

// HeightFeature describes parallax occlusion mapping: Texture holds the height in red, 1 (white) at the surface and 0 (black) at the deepest point; Scale is that depth in texture repeats; MinLayers and MaxLayers are the depth steps the view ray is marched in head on and at grazing angles. [ParallaxOcclusionWGSL] shades it.
type HeightFeature struct {
	Texture              *GPUTexture
	Sampler              *GPUSampler
	Scale                float32
	MinLayers, MaxLayers uint32
}

// DisplacementFeature describes true displacement: a linear map moves the surface itself, silhouette and shadows included, by (value - Midlevel) * Scale object-space units. A height map holds the height in red and moves the surface along its smooth normal; with Vector set the map holds movement along the tangent, bitangent and normal, the axes of a normal map, in red, green and blue. The path tracer (render3d/lightbake's RenderCamera) dices the mesh finely and displaces it; the rasterizer draws it undisplaced. A zero Scale disables it.
type DisplacementFeature struct {
	Scale, Midlevel float32
	Vector          bool
}

// Parallax layer counts for a [HeightFeature] that has no reason to choose its own.
const (
	DefaultHeightMinLayers uint32 = 8
	DefaultHeightMaxLayers uint32 = 32
)

// ParallaxOcclusionWGSL declares parallax_occlusion_uv(uv, view_ts, scale, min_layers, max_layers), which shades a [HeightFeature]: it marches the view ray through the height field and returns uv shifted to where the ray meets it, for every other texture lookup of the fragment to use. view_ts is the direction from the surface to the eye in tangent space, x along increasing U, y along increasing V and z along the normal; head on the ray takes min_layers steps and at grazing angles max_layers. A zero scale or a view from behind the surface returns uv unchanged. The including shader declares fn parallax_height(uv: vec2<f32>) -> f32 returning the height at uv, sampling with textureSampleLevel, since the march runs in non-uniform control flow.
const ParallaxOcclusionWGSL = `
fn parallax_occlusion_uv(uv: vec2<f32>, view_ts: vec3<f32>, scale: f32, min_layers: f32, max_layers: f32) -> vec2<f32> {
	let len2 = dot(view_ts, view_ts);
	if (!(scale > 0.0) || !(len2 > 1e-12) || view_ts.z <= 0.0) {
		return uv;
	}
	let v = view_ts / sqrt(len2);
	let steps = u32(clamp(round(mix(max_layers, min_layers, v.z)), 1.0, 256.0));
	let layer_depth = 1.0 / f32(steps);
	// Grazing rays are limited to a slope of 8 so the shift stays within a few depths of the relief.
	let delta = v.xy / max(v.z, 0.125) * scale * layer_depth;
	var cur_uv = uv;
	var cur_depth = 1.0 - parallax_height(cur_uv);
	var layer = 0.0;
	var prev_uv = uv;
	var prev_gap = cur_depth;
	for (var i = 0u; i < steps; i = i + 1u) {
		if (layer >= cur_depth) {
			break;
		}
		prev_uv = cur_uv;
		prev_gap = cur_depth - layer;
		cur_uv = cur_uv - delta;
		cur_depth = 1.0 - parallax_height(cur_uv);
		layer = layer + layer_depth;
	}
	let gap = cur_depth - layer;
	if (gap >= 0.0 || prev_gap - gap <= 1e-6) {
		return cur_uv;
	}
	return mix(cur_uv, prev_uv, gap / (gap - prev_gap));
}
`

// DistanceFadeMode controls alpha or dither distance fading.
type DistanceFadeMode uint8

const (
	DistanceFadeAlpha DistanceFadeMode = iota
	DistanceFadeDither
)

// DistanceFadeFeature fades instances between Min and Max world distances.
type DistanceFadeFeature struct {
	Mode     DistanceFadeMode
	Min, Max float32
}

// ProximityFadeFeature fades geometry near the scene depth surface.
type ProximityFadeFeature struct{ Distance float32 }

// AlphaHashFeature controls stochastic alpha coverage.
type AlphaHashFeature struct{ Scale float32 }

// StencilMode controls the optional outline or x-ray stencil pass.
type StencilMode uint8

const (
	StencilOutline StencilMode = iota
	StencilXRay
)

// StencilFeature describes a second-pass outline or x-ray effect.
type StencilFeature struct {
	Mode      StencilMode
	Color     [4]float32
	Thickness float32
}

// Default optical parameters matching the glTF 2.0 KHR_materials_iridescence specification.
const (
	DefaultIridescenceIOR          float32 = 1.3
	DefaultIridescenceThicknessMin float32 = 100
	DefaultIridescenceThicknessMax float32 = 400
)

// VolumeFeature describes KHR_materials_volume Beer-Lambert optical absorption and screen-space IOR refraction thickness.
type VolumeFeature struct {
	// ThicknessFactor is the mesh-space thickness of the volume beneath the surface (>= 0; 0 describes a thin surface with no absorption or refraction shift).
	ThicknessFactor float32
	// ThicknessTexture is an optional linear texture whose green channel multiplies ThicknessFactor.
	ThicknessTexture *GPUTexture
	// ThicknessSampler is the optional sampler for ThicknessTexture.
	ThicknessSampler *GPUSampler
	// AttenuationDistance is the distance in world units at which white light attenuates to AttenuationColor. Zero or +Inf disables Beer-Lambert distance absorption (infinite attenuation distance).
	AttenuationDistance float32
	// AttenuationColor is the linear RGB color reached after travelling AttenuationDistance, each channel in [0, 1] (glTF default [1, 1, 1]).
	AttenuationColor [3]float32
	// IOR is the optional dielectric index of refraction (>= 1.0); zero inherits the material's EffectiveIOR() (default 1.5).
	IOR float32
}

// DefaultVolumeFeature returns a [VolumeFeature] with glTF 2.0 KHR_materials_volume defaults: zero thickness, infinite attenuation distance, white attenuation color, and default dielectric IOR (1.5).
func DefaultVolumeFeature() VolumeFeature {
	return VolumeFeature{
		AttenuationDistance: float32(math.Inf(1)),
		AttenuationColor:    [3]float32{1, 1, 1},
		IOR:                 DefaultMaterialIOR,
	}
}

// EffectiveIOR returns v.IOR when positive, falling back to fallbackIOR (or [DefaultMaterialIOR] when fallbackIOR <= 0).
func (v VolumeFeature) EffectiveIOR(fallbackIOR float32) float32 {
	if v.IOR > 0 {
		return v.IOR
	}
	if fallbackIOR > 0 {
		return fallbackIOR
	}
	return DefaultMaterialIOR
}

// SpecularFeature describes KHR_materials_specular dielectric F0/F90 modulation and tinting.
type SpecularFeature struct {
	// SpecularFactor modulates the dielectric specular reflectance in [0, 1] (glTF default 1.0; 0 disables dielectric specular).
	SpecularFactor float32
	// SpecularColorFactor tints the dielectric F0 reflectance in linear RGB, each channel >= 0 (glTF default [1, 1, 1]).
	SpecularColorFactor [3]float32
	// SpecularTexture is an optional linear texture whose alpha channel multiplies SpecularFactor.
	SpecularTexture *GPUTexture
	// SpecularSampler is the optional sampler for SpecularTexture.
	SpecularSampler *GPUSampler
	// SpecularColorTexture is an optional sRGB texture whose RGB channels multiply SpecularColorFactor.
	SpecularColorTexture *GPUTexture
	// SpecularColorSampler is the optional sampler for SpecularColorTexture.
	SpecularColorSampler *GPUSampler
}

// DefaultSpecularFeature returns a [SpecularFeature] with glTF 2.0 KHR_materials_specular defaults: factor 1.0 and white color [1, 1, 1].
func DefaultSpecularFeature() SpecularFeature {
	return SpecularFeature{
		SpecularFactor:      1,
		SpecularColorFactor: [3]float32{1, 1, 1},
	}
}

// IridescenceFeature describes KHR_materials_iridescence thin-film interference (Belcour & Barla 2017).
type IridescenceFeature struct {
	// IridescenceFactor is the thin-film interference blend factor in [0, 1] (default 0).
	IridescenceFactor float32
	// IridescenceIOR is the thin-film dielectric index of refraction (>= 1.0; zero defaults to [DefaultIridescenceIOR] = 1.3).
	IridescenceIOR float32
	// IridescenceThicknessMin is the thin-film thickness in nanometers a thickness texel of 0 picks (>= 0; defaults to [DefaultIridescenceThicknessMin] = 100 when both Min and Max are zero). It may exceed IridescenceThicknessMax, which inverts the texture's mapping, as KHR_materials_iridescence allows.
	IridescenceThicknessMin float32
	// IridescenceThicknessMax is the thin-film thickness in nanometers a thickness texel of 1, or no texture, picks (>= 0; defaults to [DefaultIridescenceThicknessMax] = 400 when both Min and Max are zero).
	IridescenceThicknessMax float32
	// IridescenceTexture is an optional linear texture whose red channel multiplies IridescenceFactor.
	IridescenceTexture *GPUTexture
	// IridescenceSampler is the optional sampler for IridescenceTexture.
	IridescenceSampler *GPUSampler
	// IridescenceThicknessTexture is an optional linear texture whose green channel interpolates between Min and Max thickness.
	IridescenceThicknessTexture *GPUTexture
	// IridescenceThicknessSampler is the optional sampler for IridescenceThicknessTexture.
	IridescenceThicknessSampler *GPUSampler
}

// DefaultIridescenceFeature returns an [IridescenceFeature] with glTF 2.0 KHR_materials_iridescence defaults: factor 0, IOR 1.3, thickness range 100–400 nm.
func DefaultIridescenceFeature() IridescenceFeature {
	return IridescenceFeature{
		IridescenceIOR:          DefaultIridescenceIOR,
		IridescenceThicknessMin: DefaultIridescenceThicknessMin,
		IridescenceThicknessMax: DefaultIridescenceThicknessMax,
	}
}

// EffectiveIOR returns ir.IridescenceIOR, defaulting to [DefaultIridescenceIOR] (1.3) when zero.
func (ir IridescenceFeature) EffectiveIOR() float32 {
	if ir.IridescenceIOR == 0 {
		return DefaultIridescenceIOR
	}
	return ir.IridescenceIOR
}

// EffectiveThicknessRange returns ir's (min, max) thin-film thickness in nanometers, defaulting to (100, 400) when both fields are zero.
func (ir IridescenceFeature) EffectiveThicknessRange() (minNM, maxNM float32) {
	if ir.IridescenceThicknessMin == 0 && ir.IridescenceThicknessMax == 0 {
		return DefaultIridescenceThicknessMin, DefaultIridescenceThicknessMax
	}
	return ir.IridescenceThicknessMin, ir.IridescenceThicknessMax
}

// DispersionFeature describes KHR_materials_dispersion chromatic dispersion (20 / Abbe number).
type DispersionFeature struct {
	// Dispersion is the glTF dispersion strength (20 / V_d, >= 0; 0 disables chromatic dispersion).
	Dispersion float32
}

// MaterialFeatures groups optional advanced PBR effects. A zero value disables every feature.
type MaterialFeatures struct {
	Rim           *RimFeature
	Backlight     *BacklightFeature
	Anisotropy    *AnisotropyFeature
	Detail        *DetailFeature
	Height        *HeightFeature
	DistanceFade  *DistanceFadeFeature
	ProximityFade *ProximityFadeFeature
	AlphaHash     *AlphaHashFeature
	Stencil       *StencilFeature
	Volume        *VolumeFeature
	Specular      *SpecularFeature
	Iridescence   *IridescenceFeature
	Dispersion    *DispersionFeature
	TintMask      *TintMaskFeature
}

// Enabled reports whether any optional material feature is set.
func (f MaterialFeatures) Enabled() bool {
	return f.Rim != nil || f.Backlight != nil || f.Anisotropy != nil || f.Detail != nil || f.Height != nil || f.DistanceFade != nil || f.ProximityFade != nil || f.AlphaHash != nil || f.Stencil != nil || f.TintMask != nil || f.HasOpticalFeatures()
}

// HasOpticalFeatures reports whether any physical optical extension (Volume, Specular, Iridescence, or Dispersion) is set.
func (f MaterialFeatures) HasOpticalFeatures() bool {
	return f.Volume != nil || f.Specular != nil || f.Iridescence != nil || f.Dispersion != nil
}

// Validate reports an error, wrapping ErrInvalidMaterial, when a set feature has a value out of its range or not finite.
func (f MaterialFeatures) Validate() error {
	if f.Rim != nil && (!finite(f.Rim.Amount) || !finite(f.Rim.Tint) || f.Rim.Amount < 0 || f.Rim.Amount > 1 || f.Rim.Tint < 0 || f.Rim.Tint > 1) {
		return fmt.Errorf("%w: rim amount and tint must be in [0, 1]", ErrInvalidMaterial)
	}
	if f.Backlight != nil {
		for _, v := range f.Backlight.Color {
			if !finite(v) || v < 0 {
				return fmt.Errorf("%w: backlight color must be finite and non-negative", ErrInvalidMaterial)
			}
		}
	}
	if f.Anisotropy != nil {
		if !finite(f.Anisotropy.Strength) || f.Anisotropy.Strength < -1 || f.Anisotropy.Strength > 1 {
			return fmt.Errorf("%w: anisotropy strength must be in [-1, 1]", ErrInvalidMaterial)
		}
		if !finite(f.Anisotropy.Rotation) {
			return fmt.Errorf("%w: anisotropy rotation must be finite", ErrInvalidMaterial)
		}
		if err := validFeatureHandles(f.Anisotropy.FlowMap, f.Anisotropy.FlowSampler, "anisotropy flow"); err != nil {
			return err
		}
	}
	if f.Detail != nil {
		if f.Detail.Blend > DetailOverlay {
			return fmt.Errorf("%w: invalid detail blend", ErrInvalidMaterial)
		}
		if err := validFeatureHandles(f.Detail.Albedo, f.Detail.AlbedoSampler, "detail albedo"); err != nil {
			return err
		}
		if err := validFeatureHandles(f.Detail.Normal, f.Detail.NormalSampler, "detail normal"); err != nil {
			return err
		}
		if err := validFeatureHandles(f.Detail.Mask, f.Detail.MaskSampler, "detail mask"); err != nil {
			return err
		}
	}
	if f.Height != nil {
		if !finite(f.Height.Scale) || f.Height.Scale < 0 || f.Height.MinLayers == 0 || f.Height.MaxLayers < f.Height.MinLayers {
			return fmt.Errorf("%w: invalid height mapping settings", ErrInvalidMaterial)
		}
		if err := validFeatureHandles(f.Height.Texture, f.Height.Sampler, "height"); err != nil {
			return err
		}
	}
	if f.DistanceFade != nil {
		if f.DistanceFade.Mode > DistanceFadeDither || !finite(f.DistanceFade.Min) || !finite(f.DistanceFade.Max) || f.DistanceFade.Min < 0 || f.DistanceFade.Max < f.DistanceFade.Min {
			return fmt.Errorf("%w: invalid distance fade settings", ErrInvalidMaterial)
		}
	}
	if f.ProximityFade != nil && (!finite(f.ProximityFade.Distance) || f.ProximityFade.Distance < 0) {
		return fmt.Errorf("%w: proximity fade distance must be finite and non-negative", ErrInvalidMaterial)
	}
	if f.AlphaHash != nil && (!finite(f.AlphaHash.Scale) || f.AlphaHash.Scale < 0) {
		return fmt.Errorf("%w: alpha hash scale must be finite and non-negative", ErrInvalidMaterial)
	}
	if f.Stencil != nil {
		if f.Stencil.Mode > StencilXRay || !finite(f.Stencil.Thickness) || f.Stencil.Thickness < 0 {
			return fmt.Errorf("%w: invalid stencil settings", ErrInvalidMaterial)
		}
		for _, v := range f.Stencil.Color {
			if !finite(v) || v < 0 || v > 1 {
				return fmt.Errorf("%w: stencil color must be in [0, 1]", ErrInvalidMaterial)
			}
		}
	}
	if f.Volume != nil {
		if !finite(f.Volume.ThicknessFactor) || f.Volume.ThicknessFactor < 0 {
			return fmt.Errorf("%w: volume thickness factor must be finite and >= 0", ErrInvalidMaterial)
		}
		d := float64(f.Volume.AttenuationDistance)
		if math.IsNaN(d) || d < 0 {
			return fmt.Errorf("%w: volume attenuation distance must be 0, +Inf, or positive finite", ErrInvalidMaterial)
		}
		for _, c := range f.Volume.AttenuationColor {
			if !finite(c) || c < 0 || c > 1 {
				return fmt.Errorf("%w: volume attenuation color must be finite in [0, 1]", ErrInvalidMaterial)
			}
		}
		if !finite(f.Volume.IOR) || (f.Volume.IOR != 0 && f.Volume.IOR < 1) {
			return fmt.Errorf("%w: volume IOR must be 0 or finite >= 1.0", ErrInvalidMaterial)
		}
		if err := validFeatureHandles(f.Volume.ThicknessTexture, f.Volume.ThicknessSampler, "volume thickness"); err != nil {
			return err
		}
	}
	if f.Specular != nil {
		if !finite(f.Specular.SpecularFactor) || f.Specular.SpecularFactor < 0 || f.Specular.SpecularFactor > 1 {
			return fmt.Errorf("%w: specular factor must be finite in [0, 1]", ErrInvalidMaterial)
		}
		for _, c := range f.Specular.SpecularColorFactor {
			if !finite(c) || c < 0 {
				return fmt.Errorf("%w: specular color factor must be finite and >= 0", ErrInvalidMaterial)
			}
		}
		if err := validFeatureHandles(f.Specular.SpecularTexture, f.Specular.SpecularSampler, "specular"); err != nil {
			return err
		}
		if err := validFeatureHandles(f.Specular.SpecularColorTexture, f.Specular.SpecularColorSampler, "specular color"); err != nil {
			return err
		}
	}
	if f.Iridescence != nil {
		if !finite(f.Iridescence.IridescenceFactor) || f.Iridescence.IridescenceFactor < 0 || f.Iridescence.IridescenceFactor > 1 {
			return fmt.Errorf("%w: iridescence factor must be finite in [0, 1]", ErrInvalidMaterial)
		}
		if !finite(f.Iridescence.IridescenceIOR) || (f.Iridescence.IridescenceIOR != 0 && f.Iridescence.IridescenceIOR < 1) {
			return fmt.Errorf("%w: iridescence IOR must be 0 or finite >= 1.0", ErrInvalidMaterial)
		}
		// KHR_materials_iridescence lets the minimum exceed the maximum, which inverts the thickness map.
		if !finite(f.Iridescence.IridescenceThicknessMin) || f.Iridescence.IridescenceThicknessMin < 0 ||
			!finite(f.Iridescence.IridescenceThicknessMax) || f.Iridescence.IridescenceThicknessMax < 0 {
			return fmt.Errorf("%w: iridescence thickness range must be finite and non-negative", ErrInvalidMaterial)
		}
		if err := validFeatureHandles(f.Iridescence.IridescenceTexture, f.Iridescence.IridescenceSampler, "iridescence"); err != nil {
			return err
		}
		if err := validFeatureHandles(f.Iridescence.IridescenceThicknessTexture, f.Iridescence.IridescenceThicknessSampler, "iridescence thickness"); err != nil {
			return err
		}
	}
	if f.Dispersion != nil {
		if !finite(f.Dispersion.Dispersion) || f.Dispersion.Dispersion < 0 {
			return fmt.Errorf("%w: dispersion must be finite and >= 0", ErrInvalidMaterial)
		}
	}
	if f.TintMask != nil {
		if err := f.TintMask.validate(); err != nil {
			return err
		}
	}
	return nil
}
func validFeatureHandles(tex *GPUTexture, sampler *GPUSampler, label string) error {
	if tex != nil && !tex.Valid() {
		return fmt.Errorf("%w: %s texture is not valid", ErrInvalidMaterial, label)
	}
	if sampler != nil && !sampler.Valid() {
		return fmt.Errorf("%w: %s sampler is not valid", ErrInvalidMaterial, label)
	}
	return nil
}
