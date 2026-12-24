package sceneformat

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// syncLocalMaterial merges hot-reloaded changes from src into local relative to
// *base, updating only fields on local that the object has not modified since
// *base was captured, and then advances *base to a fresh clone of src.
func syncLocalMaterial(local, src *resource.Material, base **resource.Material) {
	if local == nil || src == nil || base == nil || *base == nil {
		return
	}
	b := *base
	if materialsEqual(src, b) {
		return
	}
	mergeLocalScalar(&local.Header.UID, b.Header.UID, src.Header.UID)
	mergeLocalScalar(&local.Name, b.Name, src.Name)
	mergeLocalScalar(&local.BaseColor, b.BaseColor, src.BaseColor)
	mergeLocalScalar(&local.Texture, b.Texture, src.Texture)
	if proceduralEqual(local.Procedural, b.Procedural) && !proceduralEqual(src.Procedural, b.Procedural) {
		local.Procedural = cloneProcedural(src.Procedural)
	}
	mergeLocalPtr(&local.Opacity, b.Opacity, src.Opacity)
	mergeLocalScalar(&local.Blend, b.Blend, src.Blend)
	mergeLocalScalar(&local.Metallic, b.Metallic, src.Metallic)
	mergeLocalScalar(&local.Clearcoat, b.Clearcoat, src.Clearcoat)
	mergeLocalScalar(&local.ClearcoatRoughness, b.ClearcoatRoughness, src.ClearcoatRoughness)
	mergeLocalTextureMap(&local.ClearcoatMap, b.ClearcoatMap, src.ClearcoatMap)
	mergeLocalTextureMap(&local.ClearcoatRoughnessMap, b.ClearcoatRoughnessMap, src.ClearcoatRoughnessMap)
	mergeLocalTextureMap(&local.ClearcoatNormalMap, b.ClearcoatNormalMap, src.ClearcoatNormalMap)
	mergeLocalPtr(&local.TextureUV, b.TextureUV, src.TextureUV)
	mergeLocalPtr(&local.ORMMapUV, b.ORMMapUV, src.ORMMapUV)
	mergeLocalPtr(&local.Roughness, b.Roughness, src.Roughness)
	mergeLocalScalar(&local.Transmission, b.Transmission, src.Transmission)
	mergeLocalTextureMap(&local.TransmissionMap, b.TransmissionMap, src.TransmissionMap)
	mergeLocalScalar(&local.IOR, b.IOR, src.IOR)
	mergeLocalScalar(&local.Emissive, b.Emissive, src.Emissive)
	mergeLocalPtr(&local.EmissiveStrength, b.EmissiveStrength, src.EmissiveStrength)
	mergeLocalScalar(&local.DoubleSided, b.DoubleSided, src.DoubleSided)
	mergeLocalScalar(&local.Unlit, b.Unlit, src.Unlit)
	mergeLocalScalar(&local.Shader, b.Shader, src.Shader)
	mergeLocalScalar(&local.ShaderGraph, b.ShaderGraph, src.ShaderGraph)
	mergeLocalShaderParams(&local.Params, b.Params, src.Params)
	if slices.Equal(local.VertexInputs, b.VertexInputs) && !slices.Equal(src.VertexInputs, b.VertexInputs) {
		local.VertexInputs = slices.Clone(src.VertexInputs)
	}
	mergeLocalTextureMap(&local.NormalMap, b.NormalMap, src.NormalMap)
	mergeLocalScalar(&local.ORMMap, b.ORMMap, src.ORMMap)
	mergeLocalScalar(&local.MetallicMap, b.MetallicMap, src.MetallicMap)
	mergeLocalScalar(&local.RoughnessMap, b.RoughnessMap, src.RoughnessMap)
	mergeLocalTextureMap(&local.EmissiveMap, b.EmissiveMap, src.EmissiveMap)
	mergeLocalHeightMap(&local.HeightMap, b.HeightMap, src.HeightMap)
	mergeLocalTintMask(&local.TintMask, b.TintMask, src.TintMask)
	mergeLocalDisplacement(&local.Displacement, b.Displacement, src.Displacement)
	mergeLocalScalar(&local.Alpha.Mode, b.Alpha.Mode, src.Alpha.Mode)
	mergeLocalPtr(&local.Alpha.Cutoff, b.Alpha.Cutoff, src.Alpha.Cutoff)
	mergeLocalScalar(&local.Cull, b.Cull, src.Cull)
	mergeLocalScalar(&local.Depth.Write, b.Depth.Write, src.Depth.Write)
	mergeLocalPtr(&local.Depth.Test, b.Depth.Test, src.Depth.Test)
	mergeLocalScalar(&local.UV.Scale, b.UV.Scale, src.UV.Scale)
	mergeLocalScalar(&local.UV.Offset, b.UV.Offset, src.UV.Offset)
	mergeLocalScalar(&local.UV.Triplanar, b.UV.Triplanar, src.UV.Triplanar)
	mergeLocalScalar(&local.Filter, b.Filter, src.Filter)
	mergeLocalPtr(&local.Repeat, b.Repeat, src.Repeat)
	mergeLocalScalar(&local.VertexColors, b.VertexColors, src.VertexColors)
	mergeLocalScalar(&local.Shading, b.Shading, src.Shading)
	mergeLocalScalar(&local.Toon.Bands, b.Toon.Bands, src.Toon.Bands)
	mergeLocalScalar(&local.Toon.Rim, b.Toon.Rim, src.Toon.Rim)
	mergeLocalScalar(&local.Toon.RimColor, b.Toon.RimColor, src.Toon.RimColor)
	mergeLocalPtr(&local.Toon.RimThreshold, b.Toon.RimThreshold, src.Toon.RimThreshold)
	mergeLocalPtr(&local.Toon.RimSmoothness, b.Toon.RimSmoothness, src.Toon.RimSmoothness)
	mergeLocalScalar(&local.Toon.RimLightingMix, b.Toon.RimLightingMix, src.Toon.RimLightingMix)
	mergeLocalScalar(&local.Toon.Ramp, b.Toon.Ramp, src.Toon.Ramp)
	mergeLocalScalar(&local.Toon.RampRange, b.Toon.RampRange, src.Toon.RampRange)
	mergeLocalScalar(&local.Toon.Smoothness, b.Toon.Smoothness, src.Toon.Smoothness)
	mergeLocalPtr(&local.Toon.Threshold, b.Toon.Threshold, src.Toon.Threshold)
	mergeLocalScalar(&local.Toon.ShadowColor, b.Toon.ShadowColor, src.Toon.ShadowColor)
	mergeLocalScalar(&local.Toon.ShadowColorKeyOnly, b.Toon.ShadowColorKeyOnly, src.Toon.ShadowColorKeyOnly)
	mergeLocalScalar(&local.Toon.Specular, b.Toon.Specular, src.Toon.Specular)
	mergeLocalScalar(&local.Toon.SpecularSize, b.Toon.SpecularSize, src.Toon.SpecularSize)
	mergeLocalScalar(&local.Toon.SpecularSmoothness, b.Toon.SpecularSmoothness, src.Toon.SpecularSmoothness)
	mergeLocalScalar(&local.Toon.SpecularStrands, b.Toon.SpecularStrands, src.Toon.SpecularStrands)
	if faceShadowsEqual(local.Toon.FaceShadow, b.Toon.FaceShadow) && !faceShadowsEqual(src.Toon.FaceShadow, b.Toon.FaceShadow) {
		local.Toon.FaceShadow = cloneFaceShadow(src.Toon.FaceShadow)
	}
	mergeLocalOutline(&local.Outline, b.Outline, src.Outline)
	mergeLocalRim(&local.Rim, b.Rim, src.Rim)
	mergeLocalBacklight(&local.Backlight, b.Backlight, src.Backlight)
	mergeLocalAnisotropy(&local.Anisotropy, b.Anisotropy, src.Anisotropy)
	mergeLocalSpecular(&local.Specular, b.Specular, src.Specular)
	mergeLocalVolume(&local.Volume, b.Volume, src.Volume)
	mergeLocalSheen(&local.Sheen, b.Sheen, src.Sheen)
	mergeLocalSubsurface(&local.Subsurface, b.Subsurface, src.Subsurface)
	mergeLocalBevel(&local.Bevel, b.Bevel, src.Bevel)
	mergeLocalAmbientOcclusion(&local.AmbientOcclusion, b.AmbientOcclusion, src.AmbientOcclusion)

	*base = cloneMaterialCopy(src)
}

func cloneMaterialCopy(m *resource.Material) *resource.Material {
	if m == nil {
		return nil
	}
	out := *m
	out.Opacity = clonePtr(m.Opacity)
	out.Roughness = clonePtr(m.Roughness)
	out.EmissiveStrength = clonePtr(m.EmissiveStrength)
	out.Params = resource.ShaderParams{
		Scalars:          maps.Clone(m.Params.Scalars),
		Vec2:             maps.Clone(m.Params.Vec2),
		Vec3:             maps.Clone(m.Params.Vec3),
		Vec4:             maps.Clone(m.Params.Vec4),
		Colors:           maps.Clone(m.Params.Colors),
		Bools:            maps.Clone(m.Params.Bools),
		Textures:         maps.Clone(m.Params.Textures),
		TexturePrecision: maps.Clone(m.Params.TexturePrecision),
	}
	out.VertexInputs = slices.Clone(m.VertexInputs)
	out.Procedural = cloneProcedural(m.Procedural)
	out.NormalMap = cloneTextureMapCopy(m.NormalMap)
	out.EmissiveMap = cloneTextureMapCopy(m.EmissiveMap)
	out.ClearcoatMap = cloneTextureMapCopy(m.ClearcoatMap)
	out.ClearcoatRoughnessMap = cloneTextureMapCopy(m.ClearcoatRoughnessMap)
	out.TransmissionMap = cloneTextureMapCopy(m.TransmissionMap)
	out.HeightMap = cloneHeightMapCopy(m.HeightMap)
	out.TintMask = cloneTintMaskCopy(m.TintMask)
	out.Displacement = cloneDisplacementCopy(m.Displacement)
	out.Alpha.Cutoff = clonePtr(m.Alpha.Cutoff)
	out.Depth.Test = clonePtr(m.Depth.Test)
	out.Repeat = clonePtr(m.Repeat)
	out.Toon.Threshold = clonePtr(m.Toon.Threshold)
	out.Toon.RimThreshold = clonePtr(m.Toon.RimThreshold)
	out.Toon.RimSmoothness = clonePtr(m.Toon.RimSmoothness)
	out.Toon.FaceShadow = cloneFaceShadow(m.Toon.FaceShadow)
	out.Outline = clonePtr(m.Outline)
	out.Rim = clonePtr(m.Rim)
	out.Backlight = cloneBacklightCopy(m.Backlight)
	out.Anisotropy = cloneAnisotropyCopy(m.Anisotropy)
	out.Specular = cloneSpecularCopy(m.Specular)
	out.Volume = cloneVolumeCopy(m.Volume)
	out.ClearcoatNormalMap = cloneTextureMapCopy(m.ClearcoatNormalMap)
	out.TextureUV, out.ORMMapUV = clonePtr(m.TextureUV), clonePtr(m.ORMMapUV)
	out.Sheen = cloneSheenCopy(m.Sheen)
	out.Subsurface = clonePtr(m.Subsurface)
	out.Bevel = clonePtr(m.Bevel)
	out.AmbientOcclusion = cloneAmbientOcclusionCopy(m.AmbientOcclusion)
	return &out
}

func mergeLocalScalar[T comparable](local *T, base, src T) {
	if *local == base && src != base {
		*local = src
	}
}

func mergeLocalPtr[T comparable](local **T, base, src *T) {
	if ptrEqual(*local, base) && !ptrEqual(src, base) {
		*local = clonePtr(src)
	}
}

// cloneProcedural copies p with its own colors; a procedural spec merges as one value, since its fields only make sense together.
func cloneProcedural(p *resource.ProceduralTexture) *resource.ProceduralTexture {
	if p == nil {
		return nil
	}
	out := *p
	out.Colors = slices.Clone(p.Colors)
	return &out
}

func proceduralEqual(a, b *resource.ProceduralTexture) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Kind == b.Kind && a.Size == b.Size && a.Scale == b.Scale && slices.Equal(a.Colors, b.Colors) && a.Seed == b.Seed && a.Octaves == b.Octaves && a.Direction == b.Direction
}

func cloneTextureMapCopy(m *resource.TextureMap) *resource.TextureMap {
	if m == nil {
		return nil
	}
	return &resource.TextureMap{
		Texture:  m.Texture,
		Scale:    clonePtr(m.Scale),
		Strength: clonePtr(m.Strength),
		Repeat:   clonePtr(m.Repeat),
		UVSet:    m.UVSet,
		UV:       clonePtr(m.UV),
	}
}

// cloneFaceShadow copies f with its own axes; a face shadow merges as one value, since its map and axes only make sense together.
func cloneFaceShadow(f *resource.ToonFaceShadowSettings) *resource.ToonFaceShadowSettings {
	if f == nil {
		return nil
	}
	out := *f
	out.Forward, out.Right = clonePtr(f.Forward), clonePtr(f.Right)
	return &out
}

func faceShadowsEqual(a, b *resource.ToonFaceShadowSettings) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Texture == b.Texture && ptrEqual(a.Forward, b.Forward) && ptrEqual(a.Right, b.Right) && a.Node == b.Node && a.Smoothness == b.Smoothness
}

func textureMapsEqual(a, b *resource.TextureMap) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Texture == b.Texture && ptrEqual(a.Scale, b.Scale) && ptrEqual(a.Strength, b.Strength) && ptrEqual(a.Repeat, b.Repeat) && a.UVSet == b.UVSet && ptrEqual(a.UV, b.UV)
}

func cloneHeightMapCopy(m *resource.HeightMap) *resource.HeightMap {
	if m == nil {
		return nil
	}
	out := *m
	out.Scale = clonePtr(m.Scale)
	return &out
}

func heightMapsEqual(a, b *resource.HeightMap) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Texture == b.Texture && ptrEqual(a.Scale, b.Scale) && a.MinLayers == b.MinLayers && a.MaxLayers == b.MaxLayers
}

func cloneDisplacementCopy(d *resource.DisplacementMap) *resource.DisplacementMap {
	if d == nil {
		return nil
	}
	out := *d
	out.Scale, out.Midlevel = clonePtr(d.Scale), clonePtr(d.Midlevel)
	return &out
}

func displacementsEqual(a, b *resource.DisplacementMap) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Texture == b.Texture && ptrEqual(a.Scale, b.Scale) && ptrEqual(a.Midlevel, b.Midlevel) && a.Vector == b.Vector
}

func cloneBacklightCopy(b *resource.BacklightSettings) *resource.BacklightSettings {
	if b == nil {
		return nil
	}
	return &resource.BacklightSettings{
		Color:    b.Color,
		Strength: clonePtr(b.Strength),
	}
}

func backlightEqual(a, b *resource.BacklightSettings) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Color == b.Color && ptrEqual(a.Strength, b.Strength)
}

func mergeLocalRim(local **resource.RimSettings, base, src *resource.RimSettings) {
	if ptrEqual(*local, base) {
		if !ptrEqual(src, base) {
			*local = clonePtr(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Amount, base.Amount, src.Amount)
		mergeLocalScalar(&(*local).Tint, base.Tint, src.Tint)
	}
}

func mergeLocalBacklight(local **resource.BacklightSettings, base, src *resource.BacklightSettings) {
	if backlightEqual(*local, base) {
		if !backlightEqual(src, base) {
			*local = cloneBacklightCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalPtr(&(*local).Strength, base.Strength, src.Strength)
	}
}

func mergeLocalAnisotropy(local **resource.AnisotropySettings, base, src *resource.AnisotropySettings) {
	if anisotropyEqual(*local, base) {
		if !anisotropyEqual(src, base) {
			*local = cloneAnisotropyCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Strength, base.Strength, src.Strength)
		mergeLocalScalar(&(*local).Rotation, base.Rotation, src.Rotation)
		mergeLocalTextureMap(&(*local).Map, base.Map, src.Map)
	}
}

func cloneAnisotropyCopy(a *resource.AnisotropySettings) *resource.AnisotropySettings {
	if a == nil {
		return nil
	}
	out := *a
	out.Map = cloneTextureMapCopy(a.Map)
	return &out
}

func anisotropyEqual(a, b *resource.AnisotropySettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Strength == b.Strength && a.Rotation == b.Rotation && textureMapsEqual(a.Map, b.Map)
}

func cloneSpecularCopy(s *resource.SpecularSettings) *resource.SpecularSettings {
	if s == nil {
		return nil
	}
	return &resource.SpecularSettings{Factor: clonePtr(s.Factor), Color: s.Color, Map: cloneTextureMapCopy(s.Map), ColorMap: cloneTextureMapCopy(s.ColorMap)}
}

func specularEqual(a, b *resource.SpecularSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Factor, b.Factor) && a.Color == b.Color && textureMapsEqual(a.Map, b.Map) && textureMapsEqual(a.ColorMap, b.ColorMap)
}

func mergeLocalSpecular(local **resource.SpecularSettings, base, src *resource.SpecularSettings) {
	if specularEqual(*local, base) {
		if !specularEqual(src, base) {
			*local = cloneSpecularCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalPtr(&(*local).Factor, base.Factor, src.Factor)
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalTextureMap(&(*local).Map, base.Map, src.Map)
		mergeLocalTextureMap(&(*local).ColorMap, base.ColorMap, src.ColorMap)
	}
}

func cloneVolumeCopy(v *resource.VolumeSettings) *resource.VolumeSettings {
	if v == nil {
		return nil
	}
	out := *v
	out.ThicknessMap, out.AttenuationDistance = cloneTextureMapCopy(v.ThicknessMap), clonePtr(v.AttenuationDistance)
	return &out
}

func volumeEqual(a, b *resource.VolumeSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Thickness == b.Thickness && a.AttenuationColor == b.AttenuationColor && ptrEqual(a.AttenuationDistance, b.AttenuationDistance) && textureMapsEqual(a.ThicknessMap, b.ThicknessMap)
}

func mergeLocalVolume(local **resource.VolumeSettings, base, src *resource.VolumeSettings) {
	if volumeEqual(*local, base) {
		if !volumeEqual(src, base) {
			*local = cloneVolumeCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Thickness, base.Thickness, src.Thickness)
		mergeLocalScalar(&(*local).AttenuationColor, base.AttenuationColor, src.AttenuationColor)
		mergeLocalPtr(&(*local).AttenuationDistance, base.AttenuationDistance, src.AttenuationDistance)
		mergeLocalTextureMap(&(*local).ThicknessMap, base.ThicknessMap, src.ThicknessMap)
	}
}

func cloneSheenCopy(s *resource.SheenSettings) *resource.SheenSettings {
	if s == nil {
		return nil
	}
	return &resource.SheenSettings{Color: s.Color, Strength: clonePtr(s.Strength), Roughness: clonePtr(s.Roughness), ColorMap: cloneTextureMapCopy(s.ColorMap), RoughnessMap: cloneTextureMapCopy(s.RoughnessMap)}
}

func sheenEqual(a, b *resource.SheenSettings) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Color == b.Color && ptrEqual(a.Strength, b.Strength) && ptrEqual(a.Roughness, b.Roughness) && textureMapsEqual(a.ColorMap, b.ColorMap) && textureMapsEqual(a.RoughnessMap, b.RoughnessMap)
}

func mergeLocalSheen(local **resource.SheenSettings, base, src *resource.SheenSettings) {
	if sheenEqual(*local, base) {
		if !sheenEqual(src, base) {
			*local = cloneSheenCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalPtr(&(*local).Strength, base.Strength, src.Strength)
		mergeLocalPtr(&(*local).Roughness, base.Roughness, src.Roughness)
		mergeLocalTextureMap(&(*local).ColorMap, base.ColorMap, src.ColorMap)
		mergeLocalTextureMap(&(*local).RoughnessMap, base.RoughnessMap, src.RoughnessMap)
	}
}

func mergeLocalBevel(local **resource.BevelSettings, base, src *resource.BevelSettings) {
	if ptrEqual(*local, base) {
		if !ptrEqual(src, base) {
			*local = clonePtr(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Radius, base.Radius, src.Radius)
		mergeLocalScalar(&(*local).Samples, base.Samples, src.Samples)
	}
}

func cloneAmbientOcclusionCopy(a *resource.AmbientOcclusionSettings) *resource.AmbientOcclusionSettings {
	if a == nil {
		return nil
	}
	out := *a
	out.Strength = clonePtr(a.Strength)
	return &out
}

func ambientOcclusionEqual(a, b *resource.AmbientOcclusionSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Radius == b.Radius && ptrEqual(a.Strength, b.Strength) && a.Color == b.Color && a.Samples == b.Samples
}

func mergeLocalAmbientOcclusion(local **resource.AmbientOcclusionSettings, base, src *resource.AmbientOcclusionSettings) {
	if ambientOcclusionEqual(*local, base) {
		if !ambientOcclusionEqual(src, base) {
			*local = cloneAmbientOcclusionCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Radius, base.Radius, src.Radius)
		mergeLocalPtr(&(*local).Strength, base.Strength, src.Strength)
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalScalar(&(*local).Samples, base.Samples, src.Samples)
	}
}

func mergeLocalSubsurface(local **resource.SubsurfaceSettings, base, src *resource.SubsurfaceSettings) {
	if ptrEqual(*local, base) {
		if !ptrEqual(src, base) {
			*local = clonePtr(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Amount, base.Amount, src.Amount)
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalScalar(&(*local).Radius, base.Radius, src.Radius)
	}
}

func mergeLocalTextureMap(local **resource.TextureMap, base, src *resource.TextureMap) {
	if textureMapsEqual(*local, base) {
		if !textureMapsEqual(src, base) {
			*local = cloneTextureMapCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Texture, base.Texture, src.Texture)
		mergeLocalPtr(&(*local).Scale, base.Scale, src.Scale)
		mergeLocalPtr(&(*local).Strength, base.Strength, src.Strength)
		mergeLocalPtr(&(*local).Repeat, base.Repeat, src.Repeat)
		mergeLocalScalar(&(*local).UVSet, base.UVSet, src.UVSet)
		mergeLocalPtr(&(*local).UV, base.UV, src.UV)
	}
}

func mergeLocalHeightMap(local **resource.HeightMap, base, src *resource.HeightMap) {
	if heightMapsEqual(*local, base) {
		if !heightMapsEqual(src, base) {
			*local = cloneHeightMapCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Texture, base.Texture, src.Texture)
		mergeLocalPtr(&(*local).Scale, base.Scale, src.Scale)
		mergeLocalScalar(&(*local).MinLayers, base.MinLayers, src.MinLayers)
		mergeLocalScalar(&(*local).MaxLayers, base.MaxLayers, src.MaxLayers)
	}
}

// mergeLocalTintMask merges a tint mask's texture on its own and its colors as one value, since they are one palette.
func mergeLocalTintMask(local **resource.TintMask, base, src *resource.TintMask) {
	if tintMasksEqual(*local, base) {
		if !tintMasksEqual(src, base) {
			*local = cloneTintMaskCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Texture, base.Texture, src.Texture)
		if slices.Equal((*local).Colors, base.Colors) && !slices.Equal(src.Colors, base.Colors) {
			(*local).Colors = slices.Clone(src.Colors)
		}
	}
}

func cloneTintMaskCopy(t *resource.TintMask) *resource.TintMask {
	if t == nil {
		return nil
	}
	return &resource.TintMask{Texture: t.Texture, Colors: slices.Clone(t.Colors)}
}

func tintMasksEqual(a, b *resource.TintMask) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Texture == b.Texture && slices.Equal(a.Colors, b.Colors)
}

func mergeLocalDisplacement(local **resource.DisplacementMap, base, src *resource.DisplacementMap) {
	if displacementsEqual(*local, base) {
		if !displacementsEqual(src, base) {
			*local = cloneDisplacementCopy(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Texture, base.Texture, src.Texture)
		mergeLocalPtr(&(*local).Scale, base.Scale, src.Scale)
		mergeLocalPtr(&(*local).Midlevel, base.Midlevel, src.Midlevel)
		mergeLocalScalar(&(*local).Vector, base.Vector, src.Vector)
	}
}

func mergeLocalOutline(local **resource.OutlineSettings, base, src *resource.OutlineSettings) {
	if ptrEqual(*local, base) {
		if !ptrEqual(src, base) {
			*local = clonePtr(src)
		}
		return
	}
	if *local != nil && base != nil && src != nil {
		mergeLocalScalar(&(*local).Color, base.Color, src.Color)
		mergeLocalScalar(&(*local).Width, base.Width, src.Width)
		mergeLocalScalar(&(*local).Space, base.Space, src.Space)
		mergeLocalScalar(&(*local).WidthVertexChannel, base.WidthVertexChannel, src.WidthVertexChannel)
		mergeLocalScalar(&(*local).WidthMap.Texture, base.WidthMap.Texture, src.WidthMap.Texture)
		mergeLocalScalar(&(*local).WidthMap.Channel, base.WidthMap.Channel, src.WidthMap.Channel)
	}
}

func mergeLocalShaderParams(local *resource.ShaderParams, base, src resource.ShaderParams) {
	mergeLocalMap(&local.Scalars, base.Scalars, src.Scalars)
	mergeLocalMap(&local.Vec2, base.Vec2, src.Vec2)
	mergeLocalMap(&local.Vec3, base.Vec3, src.Vec3)
	mergeLocalMap(&local.Vec4, base.Vec4, src.Vec4)
	mergeLocalMap(&local.Colors, base.Colors, src.Colors)
	mergeLocalMap(&local.Bools, base.Bools, src.Bools)
	mergeLocalMap(&local.Textures, base.Textures, src.Textures)
	mergeLocalMap(&local.TexturePrecision, base.TexturePrecision, src.TexturePrecision)
}

func mergeLocalMap[V comparable](local *map[string]V, base, src map[string]V) {
	if maps.Equal(src, base) {
		return
	}
	// Apply additions and updates from src where local still matches base.
	for k, sv := range src {
		bv, inBase := base[k]
		if inBase && bv == sv {
			continue
		}
		lv, inLocal := (*local)[k]
		if (!inBase && !inLocal) || (inBase && inLocal && lv == bv) {
			if *local == nil {
				*local = make(map[string]V, len(src))
			}
			(*local)[k] = sv
		}
	}
	// Apply deletions from src where local still matches base.
	for k, bv := range base {
		if _, inSrc := src[k]; inSrc {
			continue
		}
		if lv, inLocal := (*local)[k]; inLocal && lv == bv {
			delete(*local, k)
		}
	}
	if len(*local) == 0 && src == nil {
		*local = nil
	}
}

func materialsEqual(a, b *resource.Material) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Header == b.Header &&
		a.Name == b.Name &&
		a.BaseColor == b.BaseColor &&
		a.Texture == b.Texture &&
		proceduralEqual(a.Procedural, b.Procedural) &&
		ptrEqual(a.Opacity, b.Opacity) &&
		a.Blend == b.Blend &&
		a.Metallic == b.Metallic &&
		a.Clearcoat == b.Clearcoat &&
		a.ClearcoatRoughness == b.ClearcoatRoughness &&
		textureMapsEqual(a.ClearcoatMap, b.ClearcoatMap) &&
		textureMapsEqual(a.ClearcoatRoughnessMap, b.ClearcoatRoughnessMap) &&
		textureMapsEqual(a.ClearcoatNormalMap, b.ClearcoatNormalMap) &&
		ptrEqual(a.TextureUV, b.TextureUV) &&
		ptrEqual(a.ORMMapUV, b.ORMMapUV) &&
		ptrEqual(a.Roughness, b.Roughness) &&
		a.Transmission == b.Transmission &&
		textureMapsEqual(a.TransmissionMap, b.TransmissionMap) &&
		a.IOR == b.IOR &&
		a.Emissive == b.Emissive &&
		ptrEqual(a.EmissiveStrength, b.EmissiveStrength) &&
		a.DoubleSided == b.DoubleSided &&
		a.Unlit == b.Unlit &&
		a.Shader == b.Shader &&
		a.ShaderGraph == b.ShaderGraph &&
		maps.Equal(a.Params.Scalars, b.Params.Scalars) &&
		maps.Equal(a.Params.Vec2, b.Params.Vec2) &&
		maps.Equal(a.Params.Vec3, b.Params.Vec3) &&
		maps.Equal(a.Params.Vec4, b.Params.Vec4) &&
		maps.Equal(a.Params.Colors, b.Params.Colors) &&
		maps.Equal(a.Params.Bools, b.Params.Bools) &&
		maps.Equal(a.Params.Textures, b.Params.Textures) &&
		maps.Equal(a.Params.TexturePrecision, b.Params.TexturePrecision) &&
		slices.Equal(a.VertexInputs, b.VertexInputs) &&
		textureMapsEqual(a.NormalMap, b.NormalMap) &&
		a.ORMMap == b.ORMMap &&
		a.MetallicMap == b.MetallicMap &&
		a.RoughnessMap == b.RoughnessMap &&
		textureMapsEqual(a.EmissiveMap, b.EmissiveMap) &&
		heightMapsEqual(a.HeightMap, b.HeightMap) &&
		tintMasksEqual(a.TintMask, b.TintMask) &&
		displacementsEqual(a.Displacement, b.Displacement) &&
		a.Alpha.Mode == b.Alpha.Mode &&
		ptrEqual(a.Alpha.Cutoff, b.Alpha.Cutoff) &&
		a.Cull == b.Cull &&
		a.Depth.Write == b.Depth.Write &&
		ptrEqual(a.Depth.Test, b.Depth.Test) &&
		a.UV == b.UV &&
		a.Filter == b.Filter &&
		ptrEqual(a.Repeat, b.Repeat) &&
		a.VertexColors == b.VertexColors &&
		a.Shading == b.Shading &&
		a.Toon.Bands == b.Toon.Bands &&
		a.Toon.Rim == b.Toon.Rim &&
		a.Toon.RimColor == b.Toon.RimColor &&
		ptrEqual(a.Toon.RimThreshold, b.Toon.RimThreshold) &&
		ptrEqual(a.Toon.RimSmoothness, b.Toon.RimSmoothness) &&
		a.Toon.RimLightingMix == b.Toon.RimLightingMix &&
		a.Toon.Ramp == b.Toon.Ramp &&
		a.Toon.RampRange == b.Toon.RampRange &&
		a.Toon.Smoothness == b.Toon.Smoothness &&
		ptrEqual(a.Toon.Threshold, b.Toon.Threshold) &&
		a.Toon.ShadowColor == b.Toon.ShadowColor &&
		a.Toon.ShadowColorKeyOnly == b.Toon.ShadowColorKeyOnly &&
		a.Toon.Specular == b.Toon.Specular &&
		a.Toon.SpecularSize == b.Toon.SpecularSize &&
		a.Toon.SpecularSmoothness == b.Toon.SpecularSmoothness &&
		a.Toon.SpecularStrands == b.Toon.SpecularStrands &&
		faceShadowsEqual(a.Toon.FaceShadow, b.Toon.FaceShadow) &&
		ptrEqual(a.Outline, b.Outline) &&
		ptrEqual(a.Rim, b.Rim) &&
		backlightEqual(a.Backlight, b.Backlight) &&
		anisotropyEqual(a.Anisotropy, b.Anisotropy) &&
		specularEqual(a.Specular, b.Specular) &&
		volumeEqual(a.Volume, b.Volume) &&
		sheenEqual(a.Sheen, b.Sheen) &&
		ptrEqual(a.Subsurface, b.Subsurface) &&
		ptrEqual(a.Bevel, b.Bevel) &&
		ambientOcclusionEqual(a.AmbientOcclusion, b.AmbientOcclusion)
}
