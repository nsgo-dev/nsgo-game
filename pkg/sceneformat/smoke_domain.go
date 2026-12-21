package sceneformat

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

// SmokeBoundary selects how a smoke domain's six outer walls behave (SmokeDomainDoc.Boundary).
type SmokeBoundary string

const (
	// SmokeBoundaryClosed enforces zero normal velocity at all six domain walls, keeping gas inside.
	SmokeBoundaryClosed SmokeBoundary = "closed"
	// SmokeBoundaryOpen enforces zero pressure outside the domain so gas exits freely.
	SmokeBoundaryOpen SmokeBoundary = "open"
)

// SmokeSourceShape selects the volumetric emitter primitive for a SmokeSourceDoc.
type SmokeSourceShape string

const (
	// SmokeSourceSphere emits inside the unit-diameter sphere inscribed in the source object's local [-0.5, 0.5]^3 box.
	SmokeSourceSphere SmokeSourceShape = "sphere"
	// SmokeSourceBox emits inside the source object's local [-0.5, 0.5]^3 box.
	SmokeSourceBox SmokeSourceShape = "box"
)

// SmokeEmitMode selects how a SmokeSourceDoc writes density and temperature into its cells.
type SmokeEmitMode string

const (
	// SmokeEmitAdd adds density at Rate per second and blends temperature toward Temperature, so plume strength depends on the step size.
	SmokeEmitAdd SmokeEmitMode = "add"
	// SmokeEmitReplace raises the source's cells to Density and Temperature each step without lowering higher values, so the source holds a steady strength at any step size.
	SmokeEmitReplace SmokeEmitMode = "replace"
)

// Smoke domain defaults and validation caps (matching pkg/fluid3d).
const (
	// MinSmokeResolution is the minimum longest-axis cell count for SmokeDomainDoc.Resolution.
	MinSmokeResolution = 4
	// MaxSmokeResolution is the maximum longest-axis cell count for SmokeDomainDoc.Resolution.
	MaxSmokeResolution = 128
	// MaxSmokeCells is the maximum total cell count (NX * NY * NZ) permitted for one smoke domain.
	MaxSmokeCells = 1 << 20 // 1,048,576
	// DefaultSmokeResolution is the default longest-axis resolution when Resolution is omitted or 0.
	DefaultSmokeResolution = 32
	// DefaultSmokeStepRate is the default fixed simulation step rate in Hz when StepRate is omitted or 0.
	DefaultSmokeStepRate float32 = 24
	// MaxSmokeStepRate is the upper cap on SmokeDomainDoc.StepRate in Hz.
	MaxSmokeStepRate float32 = 240
	// DefaultSmokeSubsteps is the default substep count per fixed step.
	DefaultSmokeSubsteps = 1
	// MaxSmokeSubsteps is the upper cap on SmokeDomainDoc.Substeps.
	MaxSmokeSubsteps = 16
	// DefaultSmokePressureIterations is the default pressure projection iteration count when PressureIterations is omitted or 0.
	DefaultSmokePressureIterations = 24
	// MaxSmokePressureIterations is the upper cap on SmokeDomainDoc.PressureIterations.
	MaxSmokePressureIterations = 128
	// DefaultSmokeDensity is the default volumetric extinction scale when Density is nil.
	DefaultSmokeDensity float32 = 1.0
	// DefaultSmokeColor is the default CSS smoke scattering albedo when Color is empty.
	DefaultSmokeColor = "#cccccc"
	// DefaultSmokeFireIntensity is the default linear emission multiplier when SmokeFireDoc.Intensity is nil.
	DefaultSmokeFireIntensity float32 = 3.0
	// MaxSmokeEmissionStops is the maximum number of color stops allowed in SmokeFireDoc.EmissionRamp.
	MaxSmokeEmissionStops = 8
)

var defaultSmokeEmissionRamp = []string{"#000000", "#ff5a10", "#ffd27a"}

// SmokeFireDoc configures fire inside a SmokeDomainDoc: temperature-driven emission and, with ReactionSpeed above zero, fuel combustion. Version 4.
type SmokeFireDoc struct {
	// Ignition is the minimum simulated temperature that produces fire emission and at or above which fuel burns; must be finite and non-negative.
	Ignition float32 `yaml:"ignition,omitempty" schema:"minimum=0"`
	// ReactionSpeed is the fuel burnt per second in each cell at or above Ignition; 0 disables fuel, leaving fire as temperature alone. Must be finite and non-negative.
	ReactionSpeed float32 `yaml:"reactionSpeed,omitempty" schema:"minimum=0"`
	// FlameSmoke is the smoke density produced per unit of burnt fuel; must be finite and non-negative, and needs ReactionSpeed above 0.
	FlameSmoke float32 `yaml:"flameSmoke,omitempty" schema:"minimum=0"`
	// FlameHeat is the temperature added per unit of burnt fuel, so a burning front keeps itself above Ignition; must be finite and non-negative, and needs ReactionSpeed above 0.
	FlameHeat float32 `yaml:"flameHeat,omitempty" schema:"minimum=0"`
	// Intensity scales the linear RGB emission sampled from EmissionRamp; nil defaults to 3.0. Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// EmissionRamp holds 2 to 8 CSS colors mapping temperature above Ignition to linear fire emission; empty defaults to ["#000000", "#ff5a10", "#ffd27a"].
	EmissionRamp []string `yaml:"emissionRamp,omitempty"`
}

// EffectiveIntensity returns f.Intensity, defaulting to DefaultSmokeFireIntensity when nil.
func (f *SmokeFireDoc) EffectiveIntensity() float32 {
	if f == nil || f.Intensity == nil {
		return DefaultSmokeFireIntensity
	}
	return *f.Intensity
}

// EffectiveEmissionRamp returns a copy of f.EmissionRamp, defaulting to ["#000000", "#ff5a10", "#ffd27a"] when empty.
func (f *SmokeFireDoc) EffectiveEmissionRamp() []string {
	if f == nil || len(f.EmissionRamp) == 0 {
		out := make([]string, len(defaultSmokeEmissionRamp))
		copy(out, defaultSmokeEmissionRamp)
		return out
	}
	out := make([]string, len(f.EmissionRamp))
	copy(out, f.EmissionRamp)
	return out
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *SmokeFireDoc) Clone() *SmokeFireDoc {
	if f == nil {
		return nil
	}
	out := *f
	out.Intensity = clonePtr(f.Intensity)
	if f.EmissionRamp != nil {
		out.EmissionRamp = make([]string, len(f.EmissionRamp))
		copy(out.EmissionRamp, f.EmissionRamp)
	}
	return &out
}

// SmokeSourceDoc links another scene object as a volumetric flow source inside a SmokeDomainDoc. Version 4.
type SmokeSourceDoc struct {
	// Object is the ID of the scene object whose world transform and scale place and size the emitter.
	Object string `yaml:"object"`
	// Shape selects SmokeSourceSphere ("sphere") or SmokeSourceBox ("box"); empty defaults to sphere.
	Shape SmokeSourceShape `yaml:"shape,omitempty" schema:"enum=sphere|box"`
	// Mode selects SmokeEmitAdd ("add") or SmokeEmitReplace ("replace"); empty defaults to add.
	Mode SmokeEmitMode `yaml:"mode,omitempty" schema:"enum=add|replace"`
	// Rate is the smoke density injected per second by an add source; must be finite and non-negative, and 0 for a replace source.
	Rate float32 `yaml:"rate,omitempty" schema:"minimum=0"`
	// Density is the smoke density a replace source holds its cells at; must be finite and non-negative, and 0 for an add source.
	Density float32 `yaml:"density,omitempty" schema:"minimum=0"`
	// Temperature is the gas temperature an add source blends its cells toward, or a replace source holds them at; must be finite and non-negative.
	Temperature float32 `yaml:"temperature,omitempty" schema:"minimum=0"`
	// Fuel is the fuel injected per second; must be finite and non-negative, and needs the domain's fire.reactionSpeed above 0.
	Fuel float32 `yaml:"fuel,omitempty" schema:"minimum=0"`
	// Velocity is the initial flow velocity [x, y, z] in meters per second along domain axes; each component must be finite.
	Velocity [3]float32 `yaml:"velocity,omitempty"`
	// Start is the optional simulation time in seconds when the source begins emitting; must be finite and non-negative.
	Start float32 `yaml:"start,omitempty" schema:"minimum=0"`
	// End is the optional simulation time in seconds when the source stops emitting (0 means no end); when positive, must be >= Start.
	End float32 `yaml:"end,omitempty" schema:"minimum=0"`
}

// EffectiveShape returns s.Shape, defaulting to SmokeSourceSphere when empty.
func (s SmokeSourceDoc) EffectiveShape() SmokeSourceShape {
	if s.Shape == "" {
		return SmokeSourceSphere
	}
	return s.Shape
}

// EffectiveMode returns s.Mode, defaulting to SmokeEmitAdd when empty.
func (s SmokeSourceDoc) EffectiveMode() SmokeEmitMode {
	if s.Mode == "" {
		return SmokeEmitAdd
	}
	return s.Mode
}

// SmokeDomainDoc configures a deterministic fixed-step 3D smoke and fire simulation domain attached to an object (ObjectDoc.SmokeDomain). Its world-space position, orientation and extents come from the object's 3D transform and scale. Version 4.
type SmokeDomainDoc struct {
	// Resolution is the number of grid cells along the domain's longest axis (the other axes follow the object's scale aspect); 0 defaults to 32. Must be in [4, 128] and total cells must not exceed 1,048,576.
	Resolution int `yaml:"resolution,omitempty" schema:"minimum=4,maximum=128"`
	// StepRate is the fixed simulation step rate in steps per second; 0 defaults to 24. Must be finite and in (0, 240].
	StepRate float32 `yaml:"stepRate,omitempty" schema:"minimum=0,maximum=240"`
	// Substeps splits each fixed step into sub-steps; 0 defaults to 1. Must be in [1, 16].
	Substeps int `yaml:"substeps,omitempty" schema:"minimum=0,maximum=16"`
	// Seed initializes deterministic curl perturbation inside active sources.
	Seed uint64 `yaml:"seed,omitempty"`
	// Boundary selects SmokeBoundaryClosed ("closed") or SmokeBoundaryOpen ("open"); empty defaults to open.
	Boundary SmokeBoundary `yaml:"boundary,omitempty" schema:"enum=closed|open"`
	// Buoyancy is the upward acceleration per unit smoke density; must be finite, and a negative value makes dense smoke sink.
	Buoyancy float32 `yaml:"buoyancy,omitempty"`
	// HeatBuoyancy is the upward acceleration per unit gas temperature; must be finite, and a negative value makes hot gas sink.
	HeatBuoyancy float32 `yaml:"heatBuoyancy,omitempty"`
	// Vorticity is the vorticity confinement strength; must be finite and non-negative.
	Vorticity float32 `yaml:"vorticity,omitempty" schema:"minimum=0"`
	// Dissipation is the per-second smoke density decay rate; must be finite and non-negative.
	Dissipation float32 `yaml:"dissipation,omitempty" schema:"minimum=0"`
	// Cooling is the per-second temperature decay rate; must be finite and non-negative.
	Cooling float32 `yaml:"cooling,omitempty" schema:"minimum=0"`
	// PressureIterations is the fixed pressure projection iteration count per sub-step; 0 defaults to 24. Must be in [1, 128].
	PressureIterations int `yaml:"pressureIterations,omitempty" schema:"minimum=0,maximum=128"`
	// Density is the volumetric extinction coefficient per unit simulated density in inverse meters; nil defaults to 1.0. Must be finite and non-negative.
	Density *float32 `yaml:"density,omitempty" schema:"minimum=0"`
	// Color is the optional CSS scattering albedo color (sRGB, converted to linear light when shaded); empty defaults to "#cccccc".
	Color string `yaml:"color,omitempty"`
	// Anisotropy is the Henyey-Greenstein scattering phase asymmetry in [-1, 1].
	Anisotropy float32 `yaml:"anisotropy,omitempty" schema:"minimum=-1,maximum=1"`
	// Fire optionally enables temperature-driven emissive fire shading.
	Fire *SmokeFireDoc `yaml:"fire,omitempty"`
	// Sources lists scene objects that inject smoke, heat and velocity into the domain.
	Sources []SmokeSourceDoc `yaml:"sources,omitempty"`
}

// EffectiveResolution returns d.Resolution, defaulting to DefaultSmokeResolution (32) when 0.
func (d *SmokeDomainDoc) EffectiveResolution() int {
	if d == nil || d.Resolution == 0 {
		return DefaultSmokeResolution
	}
	return d.Resolution
}

// EffectiveStepRate returns d.StepRate, defaulting to DefaultSmokeStepRate (24) when 0.
func (d *SmokeDomainDoc) EffectiveStepRate() float32 {
	if d == nil || d.StepRate == 0 {
		return DefaultSmokeStepRate
	}
	return d.StepRate
}

// EffectiveSubsteps returns d.Substeps, defaulting to DefaultSmokeSubsteps (1) when 0.
func (d *SmokeDomainDoc) EffectiveSubsteps() int {
	if d == nil || d.Substeps == 0 {
		return DefaultSmokeSubsteps
	}
	return d.Substeps
}

// EffectivePressureIterations returns d.PressureIterations, defaulting to DefaultSmokePressureIterations (24) when 0.
func (d *SmokeDomainDoc) EffectivePressureIterations() int {
	if d == nil || d.PressureIterations == 0 {
		return DefaultSmokePressureIterations
	}
	return d.PressureIterations
}

// EffectiveBoundary returns d.Boundary, defaulting to SmokeBoundaryOpen when empty.
func (d *SmokeDomainDoc) EffectiveBoundary() SmokeBoundary {
	if d == nil || d.Boundary == "" {
		return SmokeBoundaryOpen
	}
	return d.Boundary
}

// EffectiveDensity returns d.Density, defaulting to DefaultSmokeDensity (1.0) when nil.
func (d *SmokeDomainDoc) EffectiveDensity() float32 {
	if d == nil || d.Density == nil {
		return DefaultSmokeDensity
	}
	return *d.Density
}

// EffectiveColor returns d.Color, defaulting to DefaultSmokeColor ("#cccccc") when empty.
func (d *SmokeDomainDoc) EffectiveColor() string {
	if d == nil || d.Color == "" {
		return DefaultSmokeColor
	}
	return d.Color
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *SmokeDomainDoc) Clone() *SmokeDomainDoc {
	if d == nil {
		return nil
	}
	out := *d
	out.Density = clonePtr(d.Density)
	out.Fire = d.Fire.Clone()
	if d.Sources != nil {
		out.Sources = make([]SmokeSourceDoc, len(d.Sources))
		copy(out.Sources, d.Sources)
	}
	return &out
}

// smokeGridDims computes aspect-matched grid cell counts from resolution and object scales.
func smokeGridDims(resolution int, sx, sy, sz float32) (nx, ny, nz int) {
	sx = float32(math.Abs(float64(sx)))
	sy = float32(math.Abs(float64(sy)))
	sz = float32(math.Abs(float64(sz)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	maxSide := sx
	if sy > maxSide {
		maxSide = sy
	}
	if sz > maxSide {
		maxSide = sz
	}
	axis := func(s float32) int {
		n := int(math.Round(float64(resolution) * float64(s) / float64(maxSide)))
		if n < 2 {
			n = 2
		}
		if n > MaxSmokeResolution {
			n = MaxSmokeResolution
		}
		return n
	}
	return axis(sx), axis(sy), axis(sz)
}

func objectScaleOrOne(p *float32) float32 {
	if p == nil || !isFinite(*p) || *p == 0 {
		return 1
	}
	return *p
}

// validateSmokeDomain checks an object's SmokeDomain field at path p (pointing to the object or override).
func validateSmokeDomain(version int, p []string, where string, o *ObjectDoc, sd *SmokeDomainDoc) error {
	if sd == nil {
		return nil
	}
	sp := at(p, "smokeDomain")
	if version < 4 {
		return fieldErr(sp, "sceneformat: %s: smokeDomain needs version 4, not %d", where, version)
	}
	if sd.Resolution != 0 && (sd.Resolution < MinSmokeResolution || sd.Resolution > MaxSmokeResolution) {
		return fieldErr(at(sp, "resolution"), "sceneformat: %s smokeDomain resolution %d must be in [%d, %d]", where, sd.Resolution, MinSmokeResolution, MaxSmokeResolution)
	}
	res := sd.EffectiveResolution()
	var sx, sy, sz float32 = 1, 1, 1
	if o != nil {
		sx = objectScaleOrOne(o.ScaleX)
		sy = objectScaleOrOne(o.ScaleY)
		sz = objectScaleOrOne(o.ScaleZ)
	}
	nx, ny, nz := smokeGridDims(res, sx, sy, sz)
	if total := int64(nx) * int64(ny) * int64(nz); total > MaxSmokeCells {
		return fieldErr(at(sp, "resolution"), "sceneformat: %s smokeDomain grid %dx%dx%d (%d cells) exceeds cap %d", where, nx, ny, nz, total, MaxSmokeCells)
	}
	if !isFinite(sd.StepRate) || sd.StepRate < 0 || sd.StepRate > MaxSmokeStepRate {
		return fieldErr(at(sp, "stepRate"), "sceneformat: %s smokeDomain stepRate %v must be finite and in [0, %v]", where, sd.StepRate, MaxSmokeStepRate)
	}
	if sd.Substeps < 0 || sd.Substeps > MaxSmokeSubsteps {
		return fieldErr(at(sp, "substeps"), "sceneformat: %s smokeDomain substeps %d must be in [0, %d]", where, sd.Substeps, MaxSmokeSubsteps)
	}
	if sd.PressureIterations < 0 || sd.PressureIterations > MaxSmokePressureIterations {
		return fieldErr(at(sp, "pressureIterations"), "sceneformat: %s smokeDomain pressureIterations %d must be in [0, %d]", where, sd.PressureIterations, MaxSmokePressureIterations)
	}
	switch sd.Boundary {
	case "", SmokeBoundaryClosed, SmokeBoundaryOpen:
	default:
		return fieldErr(at(sp, "boundary"), "sceneformat: %s smokeDomain boundary %q is invalid (want closed or open)", where, sd.Boundary)
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"buoyancy", sd.Buoyancy},
		{"heatBuoyancy", sd.HeatBuoyancy},
	} {
		if !isFinite(f.val) {
			return fieldErr(at(sp, f.name), "sceneformat: %s smokeDomain %s %v must be finite", where, f.name, f.val)
		}
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"vorticity", sd.Vorticity},
		{"dissipation", sd.Dissipation},
		{"cooling", sd.Cooling},
	} {
		if !isFinite(f.val) || f.val < 0 {
			return fieldErr(at(sp, f.name), "sceneformat: %s smokeDomain %s %v must be finite and non-negative", where, f.name, f.val)
		}
	}
	if sd.Density != nil && (!isFinite(*sd.Density) || *sd.Density < 0) {
		return fieldErr(at(sp, "density"), "sceneformat: %s smokeDomain density %v must be finite and non-negative", where, *sd.Density)
	}
	if sd.Color != "" {
		if _, err := csscolor.Parse(sd.Color); err != nil {
			return fieldErr(at(sp, "color"), "sceneformat: %s smokeDomain color %q: %w", where, sd.Color, err)
		}
	}
	if !isFinite(sd.Anisotropy) || sd.Anisotropy < -1 || sd.Anisotropy > 1 {
		return fieldErr(at(sp, "anisotropy"), "sceneformat: %s smokeDomain anisotropy %v must be finite and in [-1, 1]", where, sd.Anisotropy)
	}
	if f := sd.Fire; f != nil {
		fp := at(sp, "fire")
		if !isFinite(f.Ignition) || f.Ignition < 0 {
			return fieldErr(at(fp, "ignition"), "sceneformat: %s smokeDomain fire ignition %v must be finite and non-negative", where, f.Ignition)
		}
		for _, fv := range []struct {
			name string
			val  float32
		}{
			{"reactionSpeed", f.ReactionSpeed},
			{"flameSmoke", f.FlameSmoke},
			{"flameHeat", f.FlameHeat},
		} {
			if !isFinite(fv.val) || fv.val < 0 {
				return fieldErr(at(fp, fv.name), "sceneformat: %s smokeDomain fire %s %v must be finite and non-negative", where, fv.name, fv.val)
			}
		}
		if f.ReactionSpeed == 0 {
			// Without combustion no fuel burns, so flame smoke and heat would be silently ignored.
			if f.FlameSmoke != 0 {
				return fieldErr(at(fp, "flameSmoke"), "sceneformat: %s smokeDomain fire flameSmoke %v needs reactionSpeed above 0", where, f.FlameSmoke)
			}
			if f.FlameHeat != 0 {
				return fieldErr(at(fp, "flameHeat"), "sceneformat: %s smokeDomain fire flameHeat %v needs reactionSpeed above 0", where, f.FlameHeat)
			}
		}
		if f.Intensity != nil && (!isFinite(*f.Intensity) || *f.Intensity < 0) {
			return fieldErr(at(fp, "intensity"), "sceneformat: %s smokeDomain fire intensity %v must be finite and non-negative", where, *f.Intensity)
		}
		if len(f.EmissionRamp) != 0 {
			if len(f.EmissionRamp) < 2 || len(f.EmissionRamp) > MaxSmokeEmissionStops {
				return fieldErr(at(fp, "emissionRamp"), "sceneformat: %s smokeDomain fire emissionRamp has %d stops (want 2 to %d)", where, len(f.EmissionRamp), MaxSmokeEmissionStops)
			}
			for i, col := range f.EmissionRamp {
				if col == "" {
					return fieldErr(at(fp, "emissionRamp", strconv.Itoa(i)), "sceneformat: %s smokeDomain fire emissionRamp[%d] is empty", where, i)
				}
				if _, err := csscolor.Parse(col); err != nil {
					return fieldErr(at(fp, "emissionRamp", strconv.Itoa(i)), "sceneformat: %s smokeDomain fire emissionRamp[%d] %q: %w", where, i, col, err)
				}
			}
		}
	}
	for i := range sd.Sources {
		src := &sd.Sources[i]
		srcPath := at(sp, "sources", strconv.Itoa(i))
		if src.Object == "" {
			return fieldErr(at(srcPath, "object"), "sceneformat: %s smokeDomain sources[%d] has an empty object id", where, i)
		}
		switch src.Shape {
		case "", SmokeSourceSphere, SmokeSourceBox:
		default:
			return fieldErr(at(srcPath, "shape"), "sceneformat: %s smokeDomain sources[%d] shape %q is invalid (want sphere or box)", where, i, src.Shape)
		}
		switch src.Mode {
		case "", SmokeEmitAdd, SmokeEmitReplace:
		default:
			return fieldErr(at(srcPath, "mode"), "sceneformat: %s smokeDomain sources[%d] mode %q is invalid (want add or replace)", where, i, src.Mode)
		}
		for _, fv := range []struct {
			name string
			val  float32
		}{
			{"rate", src.Rate},
			{"density", src.Density},
			{"temperature", src.Temperature},
			{"fuel", src.Fuel},
		} {
			if !isFinite(fv.val) || fv.val < 0 {
				return fieldErr(at(srcPath, fv.name), "sceneformat: %s smokeDomain sources[%d] %s %v must be finite and non-negative", where, i, fv.name, fv.val)
			}
		}
		// Each mode reads only one of rate and density, so the other must stay 0 rather than be silently ignored.
		if src.EffectiveMode() == SmokeEmitReplace && src.Rate != 0 {
			return fieldErr(at(srcPath, "rate"), "sceneformat: %s smokeDomain sources[%d] rate %v applies only to mode add; a replace source holds its cells at density", where, i, src.Rate)
		}
		if src.EffectiveMode() == SmokeEmitAdd && src.Density != 0 {
			return fieldErr(at(srcPath, "density"), "sceneformat: %s smokeDomain sources[%d] density %v applies only to mode replace; an add source injects rate per second", where, i, src.Density)
		}
		if src.Fuel > 0 && (sd.Fire == nil || sd.Fire.ReactionSpeed == 0) {
			return fieldErr(at(srcPath, "fuel"), "sceneformat: %s smokeDomain sources[%d] fuel %v needs fire.reactionSpeed above 0, or the fuel never burns", where, i, src.Fuel)
		}
		for vi, vel := range src.Velocity {
			if !isFinite(vel) {
				return fieldErr(at(srcPath, "velocity", strconv.Itoa(vi)), "sceneformat: %s smokeDomain sources[%d] velocity[%d] %v must be finite", where, i, vi, vel)
			}
		}
		if !isFinite(src.Start) || src.Start < 0 {
			return fieldErr(at(srcPath, "start"), "sceneformat: %s smokeDomain sources[%d] start %v must be finite and non-negative", where, i, src.Start)
		}
		if !isFinite(src.End) || src.End < 0 {
			return fieldErr(at(srcPath, "end"), "sceneformat: %s smokeDomain sources[%d] end %v must be finite and non-negative", where, i, src.End)
		}
		if src.End > 0 && src.End < src.Start {
			return fieldErr(at(srcPath, "end"), "sceneformat: %s smokeDomain sources[%d] end %v must not precede start %v", where, i, src.End, src.Start)
		}
	}
	return nil
}

// validateSmokeDomainRefs checks that every smokeDomain source object ID exists in ids for self-contained scenes.
func validateSmokeDomainRefs(doc *SceneDoc, ids map[string]struct{}) error {
	if doc == nil || doc.RefersToScenes() {
		return nil
	}
	var pathBuf [16]string
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if len(l.Objects) == 0 {
			continue
		}
		path := append(pathBuf[:0], "layers", smallItoa(li), "objects")
		if err := validateSmokeDomainRefsInList(l.Objects, path, l.Name, ids); err != nil {
			return err
		}
	}
	return nil
}

func validateSmokeDomainRefsInList(objs []ObjectDoc, listPath []string, layer string, ids map[string]struct{}) error {
	for i := range objs {
		o := &objs[i]
		if o.SmokeDomain == nil && len(o.Children) == 0 {
			continue
		}
		op := append(listPath, smallItoa(i))
		if o.SmokeDomain != nil {
			where := fmt.Sprintf("layer %q object %q", layer, o.ID)
			for si := range o.SmokeDomain.Sources {
				srcID := o.SmokeDomain.Sources[si].Object
				if _, ok := ids[srcID]; !ok {
					return fieldErr(at(op, "smokeDomain", "sources", strconv.Itoa(si), "object"),
						"sceneformat: %s smokeDomain sources[%d] object %q names no object of the scene", where, si, srcID)
				}
			}
		}
		if len(o.Children) > 0 {
			if err := validateSmokeDomainRefsInList(o.Children, append(op, "children"), layer, ids); err != nil {
				return err
			}
		}
	}
	return nil
}

// prefixSmokeDomainRefs prefixes internal source object IDs when expanding an instanced scene.
func prefixSmokeDomainRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	if prefix == "" {
		return
	}
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		if o.SmokeDomain == nil {
			return true
		}
		for i := range o.SmokeDomain.Sources {
			id := o.SmokeDomain.Sources[i].Object
			if id == "" {
				continue
			}
			if instIDs != nil {
				if _, ok := instIDs[id]; !ok {
					continue
				}
			}
			o.SmokeDomain.Sources[i].Object = prefix + "/" + id
		}
		return true
	})
}

// CheckObjectSmokeDomain checks o.SmokeDomain as Validate checks it in a version 4 scene (without cross-object ID lookup).
func CheckObjectSmokeDomain(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateSmokeDomain(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o, o.SmokeDomain)
}
