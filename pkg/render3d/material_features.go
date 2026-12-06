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

// HeightFeature describes parallax height mapping.
type HeightFeature struct {
	Texture              *GPUTexture
	Sampler              *GPUSampler
	Scale                float32
	MinLayers, MaxLayers uint32
}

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
