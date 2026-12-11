package render3d

import "fmt"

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
}

// Enabled reports whether any optional material feature is set.
func (f MaterialFeatures) Enabled() bool {
	return f.Rim != nil || f.Backlight != nil || f.Anisotropy != nil || f.Detail != nil || f.Height != nil || f.DistanceFade != nil || f.ProximityFade != nil || f.AlphaHash != nil || f.Stencil != nil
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
