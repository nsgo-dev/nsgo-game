package scenemodel

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// OpticalMaterialConfig bundles optional KHR_materials_volume, KHR_materials_specular, KHR_materials_iridescence, and KHR_materials_dispersion overrides when bridging a [Material] to [render3d.Material] for opt-in optical pipelines ([render3d.NewOpticalMaterialPipeline]).
type OpticalMaterialConfig struct {
	Volume      *render3d.VolumeFeature
	Specular    *render3d.SpecularFeature
	Iridescence *render3d.IridescenceFeature
	Dispersion  *render3d.DispersionFeature
}

// EncodeVolumeTransmissionParams sanitizes m.Volume into the GPU transmissive draw uniform fields:
// non-negative finite thicknessFactor, inverse Beer-Lambert attenuation distance (0 when infinite or non-positive), and linear RGB attenuationColor clamped to [0, 1] (defaulting to white [1, 1, 1] when distance absorption is inactive).
func EncodeVolumeTransmissionParams(m *Material) (thickness, invAttenuationDistance float32, attenuationColor [3]float32) {
	attenuationColor = [3]float32{1, 1, 1}
	if m == nil {
		return 0, 0, attenuationColor
	}
	v := m.Volume
	if !math.IsNaN(float64(v.ThicknessFactor)) && !math.IsInf(float64(v.ThicknessFactor), 0) && v.ThicknessFactor > 0 {
		thickness = v.ThicknessFactor
	}
	d := float64(v.AttenuationDistance)
	if !math.IsNaN(d) && !math.IsInf(d, 0) && d > 0 {
		inv := float32(1.0 / d)
		if !math.IsNaN(float64(inv)) && !math.IsInf(float64(inv), 0) && inv > 0 {
			invAttenuationDistance = inv
			clamp01 := func(x float32) float32 {
				if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) || x <= 0 {
					return 0
				}
				if x >= 1 {
					return 1
				}
				return x
			}
			attenuationColor = [3]float32{
				clamp01(v.AttenuationColor.X),
				clamp01(v.AttenuationColor.Y),
				clamp01(v.AttenuationColor.Z),
			}
		}
	}
	return thickness, invAttenuationDistance, attenuationColor
}

// MaterialVolumeToFeature converts a [MaterialVolume] and optional IOR into a [render3d.VolumeFeature], returning nil when v is the zero value. Non-finite or out-of-range channels are sanitized so the returned feature always passes [render3d.Material.Validate].
func MaterialVolumeToFeature(v MaterialVolume, ior float32) *render3d.VolumeFeature {
	if v == (MaterialVolume{}) {
		return nil
	}
	f := render3d.DefaultVolumeFeature()
	if !math.IsNaN(float64(v.ThicknessFactor)) && !math.IsInf(float64(v.ThicknessFactor), 0) && v.ThicknessFactor >= 0 {
		f.ThicknessFactor = v.ThicknessFactor
	}
	if v.AttenuationDistance > 0 && !math.IsNaN(float64(v.AttenuationDistance)) {
		f.AttenuationDistance = v.AttenuationDistance
	}
	if v.AttenuationDistance > 0 && !math.IsInf(float64(v.AttenuationDistance), 0) && !math.IsNaN(float64(v.AttenuationDistance)) {
		clamp01 := func(x float32) float32 {
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) || x <= 0 {
				return 0
			}
			if x >= 1 {
				return 1
			}
			return x
		}
		f.AttenuationColor = [3]float32{
			clamp01(v.AttenuationColor.X),
			clamp01(v.AttenuationColor.Y),
			clamp01(v.AttenuationColor.Z),
		}
	}
	if !math.IsNaN(float64(ior)) && !math.IsInf(float64(ior), 0) && ior >= 1 {
		f.IOR = ior
	}
	return &f
}

// OpticalMaterialFromScene converts a [Material] (and optional [OpticalMaterialConfig] overrides for specular, iridescence, dispersion, or volume textures) into a [render3d.Material] ready for [render3d.EvaluateOpticalMaterial] or [render3d.NewGPUOpticalMaterial].
func OpticalMaterialFromScene(m *Material, extra *OpticalMaterialConfig) render3d.Material {
	out := render3d.DefaultMaterial()
	if m == nil {
		return out
	}
	out.BaseColorFactor = [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W}
	out.MetallicFactor = m.Metallic
	out.RoughnessFactor = m.Roughness
	if m.NormalScale != 0 {
		out.NormalScale = m.NormalScale
	}
	out.OcclusionStrength = m.OcclusionStrength
	out.EmissiveFactor = [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z}
	out.ClearcoatFactor = m.Clearcoat
	out.ClearcoatRoughnessFactor = m.ClearcoatRoughness
	if m.ClearcoatNormalScale != 0 {
		out.ClearcoatNormalScale = m.ClearcoatNormalScale
	}
	out.TransmissionFactor = m.Transmission
	out.IOR = m.EffectiveIOR()
	out.AlphaMode = m.AlphaMode
	if m.AlphaCutoff != 0 {
		out.AlphaCutoff = m.AlphaCutoff
	}
	out.DoubleSided = m.DoubleSided
	if m.AlphaHash {
		out.Features.AlphaHash = &render3d.AlphaHashFeature{Scale: 1}
	}

	if vol := MaterialVolumeToFeature(m.Volume, m.EffectiveIOR()); vol != nil {
		out.Features.Volume = vol
	}
	if extra != nil {
		if extra.Volume != nil {
			v := *extra.Volume
			out.Features.Volume = &v
		}
		if extra.Specular != nil {
			s := *extra.Specular
			out.Features.Specular = &s
		}
		if extra.Iridescence != nil {
			ir := *extra.Iridescence
			out.Features.Iridescence = &ir
		}
		if extra.Dispersion != nil {
			d := *extra.Dispersion
			out.Features.Dispersion = &d
		}
	}
	return out
}

// TransmissiveShaderByteSize returns the byte length of the assembled scenemodel transmissive WGSL shader variant (for shader size budget verification).
func TransmissiveShaderByteSize(fallback, linearOutput bool) int {
	return len(transmissiveShaderWGSLFor(fallback, linearOutput))
}

// TransmissiveDecalShaderByteSize returns the byte length of the assembled scenemodel transmissive WGSL shader variant with lit scene decals applied.
func TransmissiveDecalShaderByteSize(fallback, linearOutput bool) (int, error) {
	src, err := withSceneDecalsWGSL(transmissiveShaderWGSLFor(fallback, linearOutput))
	if err != nil {
		return 0, err
	}
	return len(src), nil
}
