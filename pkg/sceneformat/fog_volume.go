package sceneformat

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

// FogVolumeShape selects the analytic local fog volume primitive (FogVolumeDoc.Shape).
type FogVolumeShape string

const (
	// FogVolumeBox fills the object's local [-0.5, 0.5]^3 box, sized by the object's 3D scale.
	FogVolumeBox FogVolumeShape = "box"
	// FogVolumeEllipsoid fills the ellipsoid inscribed in the object's local [-0.5, 0.5]^3 box, sized by the object's 3D scale.
	FogVolumeEllipsoid FogVolumeShape = "ellipsoid"
	// FogVolumeCylinder fills the Y-axis cylinder inscribed in the object's local [-0.5, 0.5]^3 box, sized by the object's 3D scale.
	FogVolumeCylinder FogVolumeShape = "cylinder"
)

// DefaultFogVolumeDensity is the default volumetric extinction density when FogVolumeDoc.Density is nil.
const DefaultFogVolumeDensity float32 = 0.3

// FogVolumeDoc configures a local analytic 3D fog volume attached to an object (ObjectDoc.FogVolume). Its position, rotation and world-space extents come from the object's 3D transform and scale. Version 4.
type FogVolumeDoc struct {
	// Shape selects FogVolumeBox ("box"), FogVolumeEllipsoid ("ellipsoid") or FogVolumeCylinder ("cylinder"); empty defaults to box.
	Shape FogVolumeShape `yaml:"shape,omitempty" schema:"enum=box|ellipsoid|cylinder"`
	// Density is the base volumetric extinction coefficient in inverse world units; nil defaults to 0.3. Must be finite and non-negative.
	Density *float32 `yaml:"density,omitempty" schema:"minimum=0"`
	// Color is the optional CSS scattering albedo color (sRGB, converted to linear light when shaded); empty defaults to "#ffffff".
	Color string `yaml:"color,omitempty"`
	// Emission is the optional CSS self-luminous emission color (sRGB, converted to linear light when shaded); empty defaults to "#000000".
	Emission string `yaml:"emission,omitempty"`
	// HeightFalloff is the vertical exponential decay rate above the volume's bottom; must be finite and non-negative.
	HeightFalloff float32 `yaml:"heightFalloff,omitempty" schema:"minimum=0"`
	// EdgeFade is the soft boundary fade thickness as a fraction of the local half-extent; must be finite and non-negative.
	EdgeFade float32 `yaml:"edgeFade,omitempty" schema:"minimum=0"`
	// Anisotropy is the Henyey-Greenstein scattering phase asymmetry in [-1, 1] (0 is isotropic, positive favors forward scattering toward the directional light).
	Anisotropy float32 `yaml:"anisotropy,omitempty" schema:"minimum=-1,maximum=1"`
}

// EffectiveShape returns f.Shape, defaulting to FogVolumeBox when empty.
func (f *FogVolumeDoc) EffectiveShape() FogVolumeShape {
	if f == nil || f.Shape == "" {
		return FogVolumeBox
	}
	return f.Shape
}

// EffectiveDensity returns f.Density, defaulting to DefaultFogVolumeDensity (0.3) when nil.
func (f *FogVolumeDoc) EffectiveDensity() float32 {
	if f == nil || f.Density == nil {
		return DefaultFogVolumeDensity
	}
	return *f.Density
}

// EffectiveColor returns f.Color, defaulting to "#ffffff" when empty.
func (f *FogVolumeDoc) EffectiveColor() string {
	if f == nil || f.Color == "" {
		return "#ffffff"
	}
	return f.Color
}

// EffectiveEmission returns f.Emission, defaulting to "#000000" when empty.
func (f *FogVolumeDoc) EffectiveEmission() string {
	if f == nil || f.Emission == "" {
		return "#000000"
	}
	return f.Emission
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *FogVolumeDoc) Clone() *FogVolumeDoc {
	if f == nil {
		return nil
	}
	out := *f
	out.Density = clonePtr(f.Density)
	return &out
}

// validateFogVolume checks an object's FogVolume field at path p (pointing to the object or override).
func validateFogVolume(version int, p []string, where string, fv *FogVolumeDoc) error {
	if fv == nil {
		return nil
	}
	fp := at(p, "fogVolume")
	if version < 4 {
		return fieldErr(fp, "sceneformat: %s: fogVolume needs version 4, not %d", where, version)
	}
	switch fv.Shape {
	case "", FogVolumeBox, FogVolumeEllipsoid, FogVolumeCylinder:
	default:
		return fieldErr(at(fp, "shape"), "sceneformat: %s fogVolume shape %q is invalid (want box, ellipsoid or cylinder)", where, fv.Shape)
	}
	if fv.Density != nil && (!isFinite(*fv.Density) || *fv.Density < 0) {
		return fieldErr(at(fp, "density"), "sceneformat: %s fogVolume density %v must be finite and non-negative", where, *fv.Density)
	}
	if fv.Color != "" {
		if _, err := csscolor.Parse(fv.Color); err != nil {
			return fieldErr(at(fp, "color"), "sceneformat: %s fogVolume color %q: %w", where, fv.Color, err)
		}
	}
	if fv.Emission != "" {
		if _, err := csscolor.Parse(fv.Emission); err != nil {
			return fieldErr(at(fp, "emission"), "sceneformat: %s fogVolume emission %q: %w", where, fv.Emission, err)
		}
	}
	if !isFinite(fv.HeightFalloff) || fv.HeightFalloff < 0 {
		return fieldErr(at(fp, "heightFalloff"), "sceneformat: %s fogVolume heightFalloff %v must be finite and non-negative", where, fv.HeightFalloff)
	}
	if !isFinite(fv.EdgeFade) || fv.EdgeFade < 0 {
		return fieldErr(at(fp, "edgeFade"), "sceneformat: %s fogVolume edgeFade %v must be finite and non-negative", where, fv.EdgeFade)
	}
	if !isFinite(fv.Anisotropy) || fv.Anisotropy < -1 || fv.Anisotropy > 1 {
		return fieldErr(at(fp, "anisotropy"), "sceneformat: %s fogVolume anisotropy %v must be finite and in [-1, 1]", where, fv.Anisotropy)
	}
	return nil
}

// CheckObjectFogVolume checks o.FogVolume as Validate checks it in a version 4 scene.
func CheckObjectFogVolume(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateFogVolume(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.FogVolume)
}
