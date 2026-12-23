package sceneformat

import (
	"fmt"
	"strings"
)

const (
	// DefaultReflectionProbeResolution is the cubemap face resolution used when ReflectionProbeDoc.Resolution is 0.
	DefaultReflectionProbeResolution = 64

	// MaxReflectionProbeResolution is the largest cubemap face resolution accepted in a scene file.
	MaxReflectionProbeResolution = 1024

	// ReflectionProbeShapeBox selects an axis-aligned box influence volume (the default when ReflectionProbeDoc.Shape is empty).
	ReflectionProbeShapeBox = "box"

	// ReflectionProbeShapeSphere selects a spherical (or ellipsoidal, when Size axes differ) influence volume inscribed in Center and Size.
	ReflectionProbeShapeSphere = "sphere"

	// DefaultReflectionProbeClipNear is the default near clip plane distance when ReflectionProbeDoc.ClipNear is nil.
	DefaultReflectionProbeClipNear float32 = 0.05

	// DefaultReflectionProbeClipFar is the default far clip plane distance when ReflectionProbeDoc.ClipFar is nil.
	DefaultReflectionProbeClipFar float32 = 200

	// DefaultPlanarReflectionFresnelF0 is the default normal-incidence reflectance when PlanarReflectionProbeDoc.FresnelF0 is nil and FresnelPower > 0.
	DefaultPlanarReflectionFresnelF0 float32 = 0.04

	// MaxLightProbesPerGrid caps the total number of probes (nx * ny * nz) in a LightProbeGridDoc.
	MaxLightProbesPerGrid = 4096
)

// ReflectionProbeDoc configures a local 3D reflection probe attached to an object (ObjectDoc.ReflectionProbe).
// Its cubemap is captured at the object's 3D world position and blended across the influence volume
// (axis-aligned box or inscribed sphere) defined by Shape, Center, and Size in local space. Version 4.
type ReflectionProbeDoc struct {
	// Shape selects the influence volume geometry: "box" (default when empty) or "sphere".
	Shape string `yaml:"shape,omitempty" schema:"enum=box|sphere"`
	// Center is the optional local-space center [x, y, z] of the influence volume relative to the object's origin; nil centers it at [0, 0, 0].
	Center *[3]float32 `yaml:"center,omitempty,flow"`
	// Size is the local-space [width, height, depth] extents of the influence volume; nil defaults to [10, 10, 10]. When set, every axis must be finite and positive.
	Size *[3]float32 `yaml:"size,omitempty,flow"`
	// BlendDistance is the inward fade width in world units from the influence volume boundary; 0 gives a sharp boundary. Must be finite and non-negative.
	BlendDistance float32 `yaml:"blendDistance,omitempty" schema:"minimum=0"`
	// Intensity scales the probe's reflected radiance; nil defaults to 1. Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// Priority breaks ties when reflection probes overlap; higher values take precedence.
	Priority int `yaml:"priority,omitempty"`
	// BoxProjection enables parallax-corrected ray-volume reflection lookup when true; nil defaults to true.
	BoxProjection *bool `yaml:"boxProjection,omitempty"`
	// Resolution is the cubemap face edge length in texels used when baking; 0 defaults to 64. Must be in [0, 1024].
	Resolution int `yaml:"resolution,omitempty" schema:"minimum=0,maximum=1024"`
	// ClipNear is the near clip plane distance used when capturing the probe cubemap; nil defaults to 0.05. Must be finite and positive.
	ClipNear *float32 `yaml:"clipNear,omitempty" schema:"exclusiveMinimum=0"`
	// ClipFar is the far clip plane distance used when capturing the probe cubemap; nil defaults to 200 (or clipNear + 200 when clipNear >= 200). Must be finite and greater than clipNear.
	ClipFar *float32 `yaml:"clipFar,omitempty" schema:"exclusiveMinimum=0"`
	// Cubemap optionally names the baked cubemap file by its slash-separated path from the project root: a Radiance .hdr or .pic image such as "probes/room_refl.hdr", prefiltered into roughness mips when the scene loads, or a KTX2 RGBA16F or RGBA32F cubemap such as "probes/room_refl.ktx2", whose mip levels are already the prefiltered roughness levels.
	Cubemap string `yaml:"cubemap,omitempty"`
}

// EffectiveShape returns p.Shape, defaulting to ReflectionProbeShapeBox ("box") when empty.
func (p *ReflectionProbeDoc) EffectiveShape() string {
	if p == nil || p.Shape == "" {
		return ReflectionProbeShapeBox
	}
	return p.Shape
}

// EffectiveClipNear returns p.ClipNear, defaulting to DefaultReflectionProbeClipNear (0.05) when nil.
func (p *ReflectionProbeDoc) EffectiveClipNear() float32 {
	if p == nil || p.ClipNear == nil {
		return DefaultReflectionProbeClipNear
	}
	return *p.ClipNear
}

// EffectiveClipFar returns p.ClipFar, defaulting to DefaultReflectionProbeClipFar (200) when nil,
// or EffectiveClipNear() + DefaultReflectionProbeClipFar when EffectiveClipNear() >= DefaultReflectionProbeClipFar.
func (p *ReflectionProbeDoc) EffectiveClipFar() float32 {
	if p != nil && p.ClipFar != nil {
		return *p.ClipFar
	}
	near := p.EffectiveClipNear()
	if near >= DefaultReflectionProbeClipFar {
		return near + DefaultReflectionProbeClipFar
	}
	return DefaultReflectionProbeClipFar
}

// EffectiveCenter returns p.Center, defaulting to [0, 0, 0] when nil.
func (p *ReflectionProbeDoc) EffectiveCenter() [3]float32 {
	if p == nil || p.Center == nil {
		return [3]float32{}
	}
	return *p.Center
}

// EffectiveSize returns p.Size, defaulting to [10, 10, 10] when nil or all zero.
func (p *ReflectionProbeDoc) EffectiveSize() [3]float32 {
	if p == nil || p.Size == nil || *p.Size == ([3]float32{}) {
		return [3]float32{10, 10, 10}
	}
	return *p.Size
}

// LocalBounds returns the local-space min and max corners of the probe's influence box.
func (p *ReflectionProbeDoc) LocalBounds() (lo, hi [3]float32) {
	if p == nil {
		return lo, hi
	}
	sz := p.EffectiveSize()
	c := p.EffectiveCenter()
	hx, hy, hz := sz[0]*0.5, sz[1]*0.5, sz[2]*0.5
	return [3]float32{c[0] - hx, c[1] - hy, c[2] - hz}, [3]float32{c[0] + hx, c[1] + hy, c[2] + hz}
}

// EffectiveIntensity returns p.Intensity, defaulting to 1 when nil.
func (p *ReflectionProbeDoc) EffectiveIntensity() float32 {
	if p == nil || p.Intensity == nil {
		return 1
	}
	return *p.Intensity
}

// EffectiveBoxProjection reports whether parallax-corrected box projection is enabled, defaulting to true when nil.
func (p *ReflectionProbeDoc) EffectiveBoxProjection() bool {
	if p == nil || p.BoxProjection == nil {
		return true
	}
	return *p.BoxProjection
}

// EffectiveResolution returns p.Resolution, defaulting to DefaultReflectionProbeResolution (64) when 0.
func (p *ReflectionProbeDoc) EffectiveResolution() int {
	if p == nil || p.Resolution <= 0 {
		return DefaultReflectionProbeResolution
	}
	return p.Resolution
}

// Clone returns a deep copy of p, or nil when p is nil.
func (p *ReflectionProbeDoc) Clone() *ReflectionProbeDoc {
	if p == nil {
		return nil
	}
	out := *p
	out.Center = clonePtr(p.Center)
	out.Size = clonePtr(p.Size)
	out.Intensity = clonePtr(p.Intensity)
	out.BoxProjection = clonePtr(p.BoxProjection)
	out.ClipNear = clonePtr(p.ClipNear)
	out.ClipFar = clonePtr(p.ClipFar)
	return &out
}

// PlanarReflectionProbeDoc configures a local 3D planar reflection probe attached to an object
// (ObjectDoc.PlanarReflectionProbe). The object's 3D world transform places and orients the mirror
// plane (local XZ plane with +Y normal), Size sets its local width and depth, and ClipOffset
// biases the oblique near-plane clip along the plane normal. Version 4.
type PlanarReflectionProbeDoc struct {
	// Size is the local-space [width, depth] extents of the reflector plane along X and Z; nil defaults to [10, 10]. When set, both axes must be finite and positive.
	Size *[2]float32 `yaml:"size,omitempty,flow"`
	// ClipOffset biases the oblique near-plane clip along the plane normal in world units (positive clips slightly into the visible side; negative adds margin behind the plane to suppress seams). Must be finite.
	ClipOffset float32 `yaml:"clipOffset,omitempty"`
	// ResolutionScale scales the offscreen reflection render target relative to the main viewport in (0, 1]; nil defaults to 1.
	ResolutionScale *float32 `yaml:"resolutionScale,omitempty" schema:"exclusiveMinimum=0,maximum=1"`
	// Intensity scales reflection reflectivity in [0, 1]; nil defaults to 1.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0,maximum=1"`
	// Roughness in [0, 1] softens the sampled planar reflection and feeds RoughnessFade attenuation.
	Roughness float32 `yaml:"roughness,omitempty" schema:"minimum=0,maximum=1"`
	// RoughnessFade scales how strongly Roughness attenuates reflection visibility; 0 disables fade. Must be finite and non-negative.
	RoughnessFade float32 `yaml:"roughnessFade,omitempty" schema:"minimum=0"`
	// FresnelPower sets the Schlick Fresnel exponent (> 0 enables grazing-angle boost, e.g. 5; 0 keeps flat-mirror uniform reflectance). Must be finite and non-negative.
	FresnelPower float32 `yaml:"fresnelPower,omitempty" schema:"minimum=0"`
	// FresnelF0 sets the normal-incidence reflectance in [0, 1] when FresnelPower > 0; nil defaults to 0.04.
	FresnelF0 *float32 `yaml:"fresnelF0,omitempty" schema:"minimum=0,maximum=1"`
	// Tint multiplies the reflected linear RGB color; nil defaults to [1, 1, 1]. Every channel must be finite and non-negative.
	Tint *[3]float32 `yaml:"tint,omitempty,flow"`
	// BaseColor is the linear RGB backing surface color blended when intensity, Fresnel, or roughness fade reduces reflection; nil defaults to [0, 0, 0]. Every channel must be finite and non-negative.
	BaseColor *[3]float32 `yaml:"baseColor,omitempty,flow"`
	// Opacity sets the reflector's output alpha in [0, 1]; nil defaults to 1.
	Opacity *float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
}

// EffectiveSize returns p.Size, defaulting to [10, 10] when nil or all zero.
func (p *PlanarReflectionProbeDoc) EffectiveSize() [2]float32 {
	if p == nil || p.Size == nil || *p.Size == ([2]float32{}) {
		return [2]float32{10, 10}
	}
	return *p.Size
}

// EffectiveResolutionScale returns p.ResolutionScale, defaulting to 1 when nil.
func (p *PlanarReflectionProbeDoc) EffectiveResolutionScale() float32 {
	if p == nil || p.ResolutionScale == nil {
		return 1
	}
	return *p.ResolutionScale
}

// EffectiveIntensity returns p.Intensity, defaulting to 1 when nil.
func (p *PlanarReflectionProbeDoc) EffectiveIntensity() float32 {
	if p == nil || p.Intensity == nil {
		return 1
	}
	return *p.Intensity
}

// EffectiveFresnelF0 returns p.FresnelF0, defaulting to DefaultPlanarReflectionFresnelF0 (0.04) when nil.
func (p *PlanarReflectionProbeDoc) EffectiveFresnelF0() float32 {
	if p == nil || p.FresnelF0 == nil {
		return DefaultPlanarReflectionFresnelF0
	}
	return *p.FresnelF0
}

// EffectiveTint returns p.Tint, defaulting to [1, 1, 1] when nil.
func (p *PlanarReflectionProbeDoc) EffectiveTint() [3]float32 {
	if p == nil || p.Tint == nil {
		return [3]float32{1, 1, 1}
	}
	return *p.Tint
}

// EffectiveBaseColor returns p.BaseColor, defaulting to [0, 0, 0] when nil.
func (p *PlanarReflectionProbeDoc) EffectiveBaseColor() [3]float32 {
	if p == nil || p.BaseColor == nil {
		return [3]float32{}
	}
	return *p.BaseColor
}

// EffectiveOpacity returns p.Opacity, defaulting to 1 when nil.
func (p *PlanarReflectionProbeDoc) EffectiveOpacity() float32 {
	if p == nil || p.Opacity == nil {
		return 1
	}
	return *p.Opacity
}

// Clone returns a deep copy of p, or nil when p is nil.
func (p *PlanarReflectionProbeDoc) Clone() *PlanarReflectionProbeDoc {
	if p == nil {
		return nil
	}
	out := *p
	out.Size = clonePtr(p.Size)
	out.ResolutionScale = clonePtr(p.ResolutionScale)
	out.Intensity = clonePtr(p.Intensity)
	out.FresnelF0 = clonePtr(p.FresnelF0)
	out.Tint = clonePtr(p.Tint)
	out.BaseColor = clonePtr(p.BaseColor)
	out.Opacity = clonePtr(p.Opacity)
	return &out
}

// LightProbeGridDoc configures a 3D light probe grid attached to an object (ObjectDoc.LightProbeGrid).
// The grid places Counts[0] x Counts[1] x Counts[2] diffuse L2 spherical harmonic irradiance probes
// uniformly across the axis-aligned volume defined by Center and Size in local space. Version 4.
type LightProbeGridDoc struct {
	// Center is the optional local-space center [x, y, z] of the grid volume relative to the object's origin; nil centers it at [0, 0, 0].
	Center *[3]float32 `yaml:"center,omitempty,flow"`
	// Size is the local-space [width, height, depth] extents of the grid volume; nil defaults to [10, 6, 10]. When set, every axis must be finite and positive.
	Size *[3]float32 `yaml:"size,omitempty,flow"`
	// Counts is the number of probes [nx, ny, nz] along X, Y and Z; nil defaults to [3, 2, 3]. Each axis must be positive and nx*ny*nz at most MaxLightProbesPerGrid (4096).
	Counts *[3]int `yaml:"counts,omitempty,flow"`
	// Intensity scales the grid's diffuse irradiance contribution; nil defaults to 1. Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// Data optionally names the baked light probe YAML file by its slash-separated path from the project root, such as "probes/room.probes.yaml".
	Data string `yaml:"data,omitempty"`
}

// EffectiveCenter returns g.Center, defaulting to [0, 0, 0] when nil.
func (g *LightProbeGridDoc) EffectiveCenter() [3]float32 {
	if g == nil || g.Center == nil {
		return [3]float32{}
	}
	return *g.Center
}

// EffectiveSize returns g.Size, defaulting to [10, 6, 10] when nil or all zero.
func (g *LightProbeGridDoc) EffectiveSize() [3]float32 {
	if g == nil || g.Size == nil || *g.Size == ([3]float32{}) {
		return [3]float32{10, 6, 10}
	}
	return *g.Size
}

// LocalBounds returns the local-space min and max corners of the grid's volume.
func (g *LightProbeGridDoc) LocalBounds() (lo, hi [3]float32) {
	if g == nil {
		return lo, hi
	}
	sz := g.EffectiveSize()
	c := g.EffectiveCenter()
	hx, hy, hz := sz[0]*0.5, sz[1]*0.5, sz[2]*0.5
	return [3]float32{c[0] - hx, c[1] - hy, c[2] - hz}, [3]float32{c[0] + hx, c[1] + hy, c[2] + hz}
}

// EffectiveCounts returns g.Counts, defaulting to [3, 2, 3] when nil or all zero.
func (g *LightProbeGridDoc) EffectiveCounts() [3]int {
	if g == nil || g.Counts == nil || *g.Counts == ([3]int{}) {
		return [3]int{3, 2, 3}
	}
	return *g.Counts
}

// EffectiveIntensity returns g.Intensity, defaulting to 1 when nil.
func (g *LightProbeGridDoc) EffectiveIntensity() float32 {
	if g == nil || g.Intensity == nil {
		return 1
	}
	return *g.Intensity
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *LightProbeGridDoc) Clone() *LightProbeGridDoc {
	if g == nil {
		return nil
	}
	out := *g
	out.Center = clonePtr(g.Center)
	out.Size = clonePtr(g.Size)
	out.Counts = clonePtr(g.Counts)
	out.Intensity = clonePtr(g.Intensity)
	return &out
}

// IsLightProbeGridPath reports whether p names a YAML light probe grid file by its extension (.yaml or .yml in any case).
func IsLightProbeGridPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml")
}

// validateReflectionProbe checks an object's ReflectionProbe field at path p.
func validateReflectionProbe(version int, p []string, where string, rp *ReflectionProbeDoc) error {
	if rp == nil {
		return nil
	}
	pp := at(p, "reflectionProbe")
	if version < 4 {
		return fieldErr(pp, "sceneformat: %s: reflectionProbe needs version 4, not %d", where, version)
	}
	if rp.Shape != "" && rp.Shape != ReflectionProbeShapeBox && rp.Shape != ReflectionProbeShapeSphere {
		return fieldErr(at(pp, "shape"), "sceneformat: %s reflectionProbe shape %q must be %q or %q", where, rp.Shape, ReflectionProbeShapeBox, ReflectionProbeShapeSphere)
	}
	if rp.Center != nil {
		for _, v := range *rp.Center {
			if !isFinite(v) {
				return fieldErr(at(pp, "center"), "sceneformat: %s reflectionProbe center must be finite", where)
			}
		}
	}
	if rp.Size != nil {
		for _, v := range *rp.Size {
			if !isFinite(v) {
				return fieldErr(at(pp, "size"), "sceneformat: %s reflectionProbe size must be finite", where)
			}
		}
		if *rp.Size != ([3]float32{}) && (rp.Size[0] <= 0 || rp.Size[1] <= 0 || rp.Size[2] <= 0) {
			return fieldErr(at(pp, "size"), "sceneformat: %s reflectionProbe size %v must have all positive axes or all zero", where, *rp.Size)
		}
	}
	if !isFinite(rp.BlendDistance) || rp.BlendDistance < 0 {
		return fieldErr(at(pp, "blendDistance"), "sceneformat: %s reflectionProbe blendDistance %v must be finite and non-negative", where, rp.BlendDistance)
	}
	if rp.Intensity != nil && (!isFinite(*rp.Intensity) || *rp.Intensity < 0) {
		return fieldErr(at(pp, "intensity"), "sceneformat: %s reflectionProbe intensity %v must be finite and non-negative", where, *rp.Intensity)
	}
	if rp.Resolution < 0 || rp.Resolution > MaxReflectionProbeResolution {
		return fieldErr(at(pp, "resolution"), "sceneformat: %s reflectionProbe resolution %d must be in [0, %d]", where, rp.Resolution, MaxReflectionProbeResolution)
	}
	if rp.ClipNear != nil && (!isFinite(*rp.ClipNear) || *rp.ClipNear <= 0) {
		return fieldErr(at(pp, "clipNear"), "sceneformat: %s reflectionProbe clipNear %v must be finite and positive", where, *rp.ClipNear)
	}
	if rp.ClipFar != nil {
		if !isFinite(*rp.ClipFar) || *rp.ClipFar <= 0 {
			return fieldErr(at(pp, "clipFar"), "sceneformat: %s reflectionProbe clipFar %v must be finite and positive", where, *rp.ClipFar)
		}
		if *rp.ClipFar <= rp.EffectiveClipNear() {
			return fieldErr(at(pp, "clipFar"), "sceneformat: %s reflectionProbe clipFar %v must be greater than clipNear %v", where, *rp.ClipFar, rp.EffectiveClipNear())
		}
	}
	if rp.Cubemap != "" {
		if !validFilePath(rp.Cubemap) {
			return fieldErr(at(pp, "cubemap"), "sceneformat: %s reflectionProbe cubemap %q must be a slash-separated path relative to the project root", where, rp.Cubemap)
		}
		if !IsReflectionProbeCubemapPath(rp.Cubemap) {
			return fieldErr(at(pp, "cubemap"), "sceneformat: %s reflectionProbe cubemap %q must be a Radiance HDR image ending in .hdr or .pic or a KTX2 cubemap ending in .ktx2", where, rp.Cubemap)
		}
	}
	return nil
}

// validateLightProbeGrid checks an object's LightProbeGrid field at path p.
func validateLightProbeGrid(version int, p []string, where string, g *LightProbeGridDoc) error {
	if g == nil {
		return nil
	}
	gp := at(p, "lightProbeGrid")
	if version < 4 {
		return fieldErr(gp, "sceneformat: %s: lightProbeGrid needs version 4, not %d", where, version)
	}
	if g.Center != nil {
		for _, v := range *g.Center {
			if !isFinite(v) {
				return fieldErr(at(gp, "center"), "sceneformat: %s lightProbeGrid center must be finite", where)
			}
		}
	}
	if g.Size != nil {
		for _, v := range *g.Size {
			if !isFinite(v) {
				return fieldErr(at(gp, "size"), "sceneformat: %s lightProbeGrid size must be finite", where)
			}
		}
		if *g.Size != ([3]float32{}) && (g.Size[0] <= 0 || g.Size[1] <= 0 || g.Size[2] <= 0) {
			return fieldErr(at(gp, "size"), "sceneformat: %s lightProbeGrid size %v must have all positive axes or all zero", where, *g.Size)
		}
	}
	if g.Counts != nil && *g.Counts != ([3]int{}) {
		c := *g.Counts
		if c[0] <= 0 || c[1] <= 0 || c[2] <= 0 {
			return fieldErr(at(gp, "counts"), "sceneformat: %s lightProbeGrid counts %v must have all positive axes", where, c)
		}
		if int64(c[0])*int64(c[1]) > MaxLightProbesPerGrid || int64(c[0])*int64(c[1])*int64(c[2]) > MaxLightProbesPerGrid {
			return fieldErr(at(gp, "counts"), "sceneformat: %s lightProbeGrid counts %v exceed maximum %d probes", where, c, MaxLightProbesPerGrid)
		}
	}
	if g.Intensity != nil && (!isFinite(*g.Intensity) || *g.Intensity < 0) {
		return fieldErr(at(gp, "intensity"), "sceneformat: %s lightProbeGrid intensity %v must be finite and non-negative", where, *g.Intensity)
	}
	if g.Data != "" {
		if !validFilePath(g.Data) {
			return fieldErr(at(gp, "data"), "sceneformat: %s lightProbeGrid data %q must be a slash-separated path relative to the project root", where, g.Data)
		}
		if !IsLightProbeGridPath(g.Data) {
			return fieldErr(at(gp, "data"), "sceneformat: %s lightProbeGrid data %q must be a YAML file ending in .yaml or .yml", where, g.Data)
		}
	}
	return nil
}

// validatePlanarReflectionProbe checks an object's PlanarReflectionProbe field at path p.
func validatePlanarReflectionProbe(version int, p []string, where string, pr *PlanarReflectionProbeDoc) error {
	if pr == nil {
		return nil
	}
	pp := at(p, "planarReflectionProbe")
	if version < 4 {
		return fieldErr(pp, "sceneformat: %s: planarReflectionProbe needs version 4, not %d", where, version)
	}
	if pr.Size != nil {
		for _, v := range *pr.Size {
			if !isFinite(v) {
				return fieldErr(at(pp, "size"), "sceneformat: %s planarReflectionProbe size must be finite", where)
			}
		}
		if *pr.Size != ([2]float32{}) && (pr.Size[0] <= 0 || pr.Size[1] <= 0) {
			return fieldErr(at(pp, "size"), "sceneformat: %s planarReflectionProbe size %v must have all positive axes or all zero", where, *pr.Size)
		}
	}
	if !isFinite(pr.ClipOffset) {
		return fieldErr(at(pp, "clipOffset"), "sceneformat: %s planarReflectionProbe clipOffset %v must be finite", where, pr.ClipOffset)
	}
	if pr.ResolutionScale != nil && (!isFinite(*pr.ResolutionScale) || *pr.ResolutionScale <= 0 || *pr.ResolutionScale > 1) {
		return fieldErr(at(pp, "resolutionScale"), "sceneformat: %s planarReflectionProbe resolutionScale %v must be finite and in (0, 1]", where, *pr.ResolutionScale)
	}
	if pr.Intensity != nil && (!isFinite(*pr.Intensity) || *pr.Intensity < 0 || *pr.Intensity > 1) {
		return fieldErr(at(pp, "intensity"), "sceneformat: %s planarReflectionProbe intensity %v must be finite and in [0, 1]", where, *pr.Intensity)
	}
	if !isFinite(pr.Roughness) || pr.Roughness < 0 || pr.Roughness > 1 {
		return fieldErr(at(pp, "roughness"), "sceneformat: %s planarReflectionProbe roughness %v must be finite and in [0, 1]", where, pr.Roughness)
	}
	if !isFinite(pr.RoughnessFade) || pr.RoughnessFade < 0 {
		return fieldErr(at(pp, "roughnessFade"), "sceneformat: %s planarReflectionProbe roughnessFade %v must be finite and non-negative", where, pr.RoughnessFade)
	}
	if !isFinite(pr.FresnelPower) || pr.FresnelPower < 0 {
		return fieldErr(at(pp, "fresnelPower"), "sceneformat: %s planarReflectionProbe fresnelPower %v must be finite and non-negative", where, pr.FresnelPower)
	}
	if pr.FresnelF0 != nil && (!isFinite(*pr.FresnelF0) || *pr.FresnelF0 < 0 || *pr.FresnelF0 > 1) {
		return fieldErr(at(pp, "fresnelF0"), "sceneformat: %s planarReflectionProbe fresnelF0 %v must be finite and in [0, 1]", where, *pr.FresnelF0)
	}
	if pr.Tint != nil {
		for _, v := range *pr.Tint {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(pp, "tint"), "sceneformat: %s planarReflectionProbe tint %v must be finite and non-negative", where, *pr.Tint)
			}
		}
	}
	if pr.BaseColor != nil {
		for _, v := range *pr.BaseColor {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(pp, "baseColor"), "sceneformat: %s planarReflectionProbe baseColor %v must be finite and non-negative", where, *pr.BaseColor)
			}
		}
	}
	if pr.Opacity != nil && (!isFinite(*pr.Opacity) || *pr.Opacity < 0 || *pr.Opacity > 1) {
		return fieldErr(at(pp, "opacity"), "sceneformat: %s planarReflectionProbe opacity %v must be finite and in [0, 1]", where, *pr.Opacity)
	}
	return nil
}

// CheckObjectReflectionProbe checks o.ReflectionProbe as Validate checks it in a version 4 scene.
func CheckObjectReflectionProbe(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateReflectionProbe(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.ReflectionProbe)
}

// CheckObjectPlanarReflectionProbe checks o.PlanarReflectionProbe as Validate checks it in a version 4 scene.
func CheckObjectPlanarReflectionProbe(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validatePlanarReflectionProbe(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.PlanarReflectionProbe)
}

// CheckObjectLightProbeGrid checks o.LightProbeGrid as Validate checks it in a version 4 scene.
func CheckObjectLightProbeGrid(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateLightProbeGrid(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.LightProbeGrid)
}
