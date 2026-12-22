package sceneformat

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

// LiquidBoundary selects how one outer wall of a liquid domain behaves (LiquidBoundariesDoc).
type LiquidBoundary string

const (
	// LiquidBoundaryClosed enforces a solid no-flow wall on that domain face (the default).
	LiquidBoundaryClosed LiquidBoundary = "closed"
	// LiquidBoundaryOpen enforces atmospheric zero pressure and drains exiting particles on that domain face.
	LiquidBoundaryOpen LiquidBoundary = "open"
)

// LiquidSourceShape selects the volumetric emitter primitive for a LiquidSourceDoc.
type LiquidSourceShape string

const (
	// LiquidSourceSphere emits inside the ellipsoid inscribed in the source object's local [-0.5, 0.5]^3 box.
	LiquidSourceSphere LiquidSourceShape = "sphere"
	// LiquidSourceBox emits inside the source object's local [-0.5, 0.5]^3 box.
	LiquidSourceBox LiquidSourceShape = "box"
)

// LiquidSourceMode selects whether a LiquidSourceDoc seeds initial volume or injects continuously per step.
type LiquidSourceMode string

const (
	// LiquidSourceInflow continuously tops up cells inside the source object and drives particle velocity on every step (default).
	LiquidSourceInflow LiquidSourceMode = "inflow"
	// LiquidSourceFill seeds particles once when the liquid domain initializes or resets.
	LiquidSourceFill LiquidSourceMode = "fill"
)

// Liquid domain defaults and validation caps (matching pkg/fluid3d).
const (
	// MinLiquidResolution is the minimum longest-axis cell count for LiquidDomainDoc.Resolution.
	MinLiquidResolution = 4
	// MaxLiquidResolution is the maximum longest-axis cell count for LiquidDomainDoc.Resolution.
	MaxLiquidResolution = 128
	// MaxLiquidCells is the maximum total cell count (NX * NY * NZ) permitted for one liquid domain.
	MaxLiquidCells = 1 << 20 // 1,048,576
	// DefaultLiquidResolution is the default longest-axis resolution when Resolution is omitted or 0.
	DefaultLiquidResolution = 32
	// DefaultLiquidStepRate is the default fixed simulation step rate in Hz when StepRate is omitted or 0.
	DefaultLiquidStepRate float32 = 24
	// MaxLiquidStepRate is the upper cap on LiquidDomainDoc.StepRate in Hz.
	MaxLiquidStepRate float32 = 240
	// DefaultLiquidSubsteps is the default substep count per fixed step.
	DefaultLiquidSubsteps = 2
	// MaxLiquidSubsteps is the upper cap on LiquidDomainDoc.Substeps.
	MaxLiquidSubsteps = 16
	// DefaultLiquidPICBlend is the default PIC/FLIP blend factor when PICBlend is nil.
	DefaultLiquidPICBlend float32 = 0.05
	// DefaultLiquidParticlesPerAxis is the default seeded particle count per cell per axis.
	DefaultLiquidParticlesPerAxis = 2
	// MaxLiquidParticlesPerAxis is the upper cap on LiquidDomainDoc.ParticlesPerAxis.
	MaxLiquidParticlesPerAxis = 4
	// DefaultLiquidPressureIterations is the default PCG pressure solver iteration cap.
	DefaultLiquidPressureIterations = 200
	// MaxLiquidPressureIterations is the upper cap on LiquidDomainDoc.PressureIterations.
	MaxLiquidPressureIterations = 2000
	// MaxLiquidParticlesCap is the upper cap on LiquidDomainDoc.MaxParticles.
	MaxLiquidParticlesCap = 1 << 22 // 4,194,304
	// MaxLiquidWhitewaterParticles is the upper cap on LiquidWhitewaterDoc.MaxParticles.
	MaxLiquidWhitewaterParticles = 1 << 20 // 1,048,576
	// DefaultLiquidFluidDensity is the default liquid density in kg/m^3 when FluidDensity is nil (water).
	DefaultLiquidFluidDensity float32 = 1000
	// DefaultLiquidColor is the default CSS liquid tint color when Color is empty.
	DefaultLiquidColor = "#2a7ab0"
)

// DefaultLiquidGravity is the default liquid gravity acceleration [0, -9.81, 0] m/s^2 when Gravity is nil.
var DefaultLiquidGravity = [3]float32{0, -9.81, 0}

// LiquidBoundariesDoc configures per-face closed/open boundary modes on all six outer walls of a LiquidDomainDoc. Version 4.
type LiquidBoundariesDoc struct {
	// MinX selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the -X wall.
	MinX LiquidBoundary `yaml:"minX,omitempty" schema:"enum=closed|open"`
	// MaxX selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the +X wall.
	MaxX LiquidBoundary `yaml:"maxX,omitempty" schema:"enum=closed|open"`
	// MinY selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the -Y floor.
	MinY LiquidBoundary `yaml:"minY,omitempty" schema:"enum=closed|open"`
	// MaxY selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the +Y ceiling.
	MaxY LiquidBoundary `yaml:"maxY,omitempty" schema:"enum=closed|open"`
	// MinZ selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the -Z wall.
	MinZ LiquidBoundary `yaml:"minZ,omitempty" schema:"enum=closed|open"`
	// MaxZ selects LiquidBoundaryClosed ("closed", default) or LiquidBoundaryOpen ("open") for the +Z wall.
	MaxZ LiquidBoundary `yaml:"maxZ,omitempty" schema:"enum=closed|open"`
}

// Clone returns a deep copy of b, or nil when b is nil.
func (b *LiquidBoundariesDoc) Clone() *LiquidBoundariesDoc {
	if b == nil {
		return nil
	}
	out := *b
	return &out
}

// LiquidWhitewaterDoc configures secondary foam, spray, and bubble emission on a LiquidDomainDoc. Version 4.
type LiquidWhitewaterDoc struct {
	// Enabled activates secondary whitewater emission and advection.
	Enabled bool `yaml:"enabled,omitempty"`
	// MaxParticles caps active whitewater particles; 0 defaults to 16,384 when Enabled. Must be in [0, 1,048,576].
	MaxParticles int `yaml:"maxParticles,omitempty" schema:"minimum=0,maximum=1048576"`
	// EmitRate scales emitted whitewater particles per turbulent/cresting liquid particle per second; 0 uses solver default (8). Must be finite and non-negative.
	EmitRate float32 `yaml:"emitRate,omitempty" schema:"minimum=0"`
	// MinSpeed is the minimum liquid particle speed in m/s contributing to emission; 0 uses solver default (1.5). Must be finite and non-negative.
	MinSpeed float32 `yaml:"minSpeed,omitempty" schema:"minimum=0"`
	// MinVorticity is the minimum curl magnitude (1/s) contributing to emission; 0 uses solver default (4.0). Must be finite and non-negative.
	MinVorticity float32 `yaml:"minVorticity,omitempty" schema:"minimum=0"`
	// Lifetime is the base whitewater particle lifetime in seconds; 0 uses solver default (1.5). Must be finite and non-negative.
	Lifetime float32 `yaml:"lifetime,omitempty" schema:"minimum=0"`
	// FoamDrag is the surface foam velocity blending rate (1/s); 0 uses solver default (6.0). Must be finite and non-negative.
	FoamDrag float32 `yaml:"foamDrag,omitempty" schema:"minimum=0"`
	// BubbleBuoyancy scales upward bubble buoyancy against gravity; 0 uses solver default (0.5). Must be finite and non-negative.
	BubbleBuoyancy float32 `yaml:"bubbleBuoyancy,omitempty" schema:"minimum=0"`
}

// Clone returns a deep copy of w, or nil when w is nil.
func (w *LiquidWhitewaterDoc) Clone() *LiquidWhitewaterDoc {
	if w == nil {
		return nil
	}
	out := *w
	return &out
}

// LiquidSourceDoc links another scene object as an initial fill volume or continuous liquid inflow inside a LiquidDomainDoc. Version 4.
type LiquidSourceDoc struct {
	// Object is the ID of the scene object whose world transform and scale place and size the emitter.
	Object string `yaml:"object"`
	// Shape selects LiquidSourceSphere ("sphere", default) or LiquidSourceBox ("box").
	Shape LiquidSourceShape `yaml:"shape,omitempty" schema:"enum=sphere|box"`
	// Mode selects LiquidSourceInflow ("inflow", default) or LiquidSourceFill ("fill").
	Mode LiquidSourceMode `yaml:"mode,omitempty" schema:"enum=inflow|fill"`
	// Velocity is the initial (fill) or driven (inflow) particle velocity [x, y, z] in meters per second along domain axes; each component must be finite.
	Velocity [3]float32 `yaml:"velocity,omitempty"`
	// Start is the optional simulation time in seconds when an inflow begins emitting; must be finite and non-negative.
	Start float32 `yaml:"start,omitempty" schema:"minimum=0"`
	// End is the optional simulation time in seconds when an inflow stops emitting (0 means no end); when positive, must be >= Start.
	End float32 `yaml:"end,omitempty" schema:"minimum=0"`
}

// EffectiveShape returns s.Shape, defaulting to LiquidSourceSphere when empty.
func (s LiquidSourceDoc) EffectiveShape() LiquidSourceShape {
	if s.Shape == "" {
		return LiquidSourceSphere
	}
	return s.Shape
}

// EffectiveMode returns s.Mode, defaulting to LiquidSourceInflow when empty.
func (s LiquidSourceDoc) EffectiveMode() LiquidSourceMode {
	if s.Mode == "" {
		return LiquidSourceInflow
	}
	return s.Mode
}

// LiquidDomainDoc configures a deterministic fixed-step 3D FLIP/PIC liquid simulation domain attached to an object (ObjectDoc.LiquidDomain). Its world-space position, orientation, and extents come from the object's 3D transform and scale. Version 4.
type LiquidDomainDoc struct {
	// Resolution is the number of grid cells along the domain's longest axis (remaining axes follow scale aspect); 0 defaults to 32. Must be in [4, 128] and total cells must not exceed 1,048,576.
	Resolution int `yaml:"resolution,omitempty" schema:"minimum=4,maximum=128"`
	// StepRate is the fixed simulation step rate in steps per second; 0 defaults to 24. Must be finite and in (0, 240].
	StepRate float32 `yaml:"stepRate,omitempty" schema:"minimum=0,maximum=240"`
	// Substeps splits each fixed step into sub-steps; 0 defaults to 2. Must be in [1, 16].
	Substeps int `yaml:"substeps,omitempty" schema:"minimum=0,maximum=16"`
	// Seed initializes deterministic jitter of seeded liquid and whitewater particles.
	Seed uint64 `yaml:"seed,omitempty"`
	// Gravity is the domain-local acceleration [x, y, z] in m/s^2; nil defaults to [0, -9.81, 0]. Each component must be finite.
	Gravity *[3]float32 `yaml:"gravity,omitempty"`
	// Viscosity is the uniform kinematic viscosity in m^2/s; 0 disables it. Must be finite and non-negative.
	Viscosity float32 `yaml:"viscosity,omitempty" schema:"minimum=0"`
	// SurfaceTension is the continuum surface tension coefficient (gamma/rho in m^3/s^2); 0 disables it. Must be finite and non-negative.
	SurfaceTension float32 `yaml:"surfaceTension,omitempty" schema:"minimum=0"`
	// Vorticity is the vorticity confinement strength on fluid faces; 0 disables it. Must be finite and non-negative.
	Vorticity float32 `yaml:"vorticity,omitempty" schema:"minimum=0"`
	// PICBlend mixes grid velocity into particles in [0, 1] (0 pure FLIP, 1 pure PIC); nil defaults to 0.05.
	PICBlend *float32 `yaml:"picBlend,omitempty" schema:"minimum=0,maximum=1"`
	// ParticlesPerAxis is the number of particles seeded per cell per axis; 0 defaults to 2. Must be in [1, 4].
	ParticlesPerAxis int `yaml:"particlesPerAxis,omitempty" schema:"minimum=0,maximum=4"`
	// PressureIterations caps the PCG pressure solver iterations; 0 defaults to 200. Must be in [1, 2000].
	PressureIterations int `yaml:"pressureIterations,omitempty" schema:"minimum=0,maximum=2000"`
	// MaxParticles caps active liquid particles; 0 derives from grid cells * ParticlesPerAxis^3. Must be in [0, 4,194,304].
	MaxParticles int `yaml:"maxParticles,omitempty" schema:"minimum=0,maximum=4194304"`
	// FluidDensity is the liquid mass density in kg/m^3 used for two-way rigid-body buoyancy coupling; nil defaults to 1000. Must be finite and non-negative.
	FluidDensity *float32 `yaml:"fluidDensity,omitempty" schema:"minimum=0"`
	// Boundaries optionally sets per-face closed/open modes on the six outer domain walls; omitted faces default to closed.
	Boundaries *LiquidBoundariesDoc `yaml:"boundaries,omitempty"`
	// Whitewater optionally configures secondary foam, spray, and bubble particles.
	Whitewater *LiquidWhitewaterDoc `yaml:"whitewater,omitempty"`
	// Color is the optional CSS liquid tint color; empty defaults to "#2a7ab0".
	Color string `yaml:"color,omitempty"`
	// Sources lists scene objects that fill or continuously inject liquid particles into the domain.
	Sources []LiquidSourceDoc `yaml:"sources,omitempty"`
	// Obstacles lists optional scene object IDs whose world transforms act as solid box obstacles inside the domain.
	Obstacles []string `yaml:"obstacles,omitempty"`
}

// EffectiveResolution returns d.Resolution, defaulting to DefaultLiquidResolution (32) when 0.
func (d *LiquidDomainDoc) EffectiveResolution() int {
	if d == nil || d.Resolution == 0 {
		return DefaultLiquidResolution
	}
	return d.Resolution
}

// EffectiveStepRate returns d.StepRate, defaulting to DefaultLiquidStepRate (24) when 0.
func (d *LiquidDomainDoc) EffectiveStepRate() float32 {
	if d == nil || d.StepRate == 0 {
		return DefaultLiquidStepRate
	}
	return d.StepRate
}

// EffectiveSubsteps returns d.Substeps, defaulting to DefaultLiquidSubsteps (2) when 0.
func (d *LiquidDomainDoc) EffectiveSubsteps() int {
	if d == nil || d.Substeps == 0 {
		return DefaultLiquidSubsteps
	}
	return d.Substeps
}

// EffectiveGravity returns d.Gravity, defaulting to [0, -9.81, 0] when nil.
func (d *LiquidDomainDoc) EffectiveGravity() [3]float32 {
	if d == nil || d.Gravity == nil {
		return DefaultLiquidGravity
	}
	return *d.Gravity
}

// EffectivePICBlend returns d.PICBlend, defaulting to DefaultLiquidPICBlend (0.05) when nil.
func (d *LiquidDomainDoc) EffectivePICBlend() float32 {
	if d == nil || d.PICBlend == nil {
		return DefaultLiquidPICBlend
	}
	return *d.PICBlend
}

// EffectiveParticlesPerAxis returns d.ParticlesPerAxis, defaulting to DefaultLiquidParticlesPerAxis (2) when 0.
func (d *LiquidDomainDoc) EffectiveParticlesPerAxis() int {
	if d == nil || d.ParticlesPerAxis == 0 {
		return DefaultLiquidParticlesPerAxis
	}
	return d.ParticlesPerAxis
}

// EffectivePressureIterations returns d.PressureIterations, defaulting to DefaultLiquidPressureIterations (200) when 0.
func (d *LiquidDomainDoc) EffectivePressureIterations() int {
	if d == nil || d.PressureIterations == 0 {
		return DefaultLiquidPressureIterations
	}
	return d.PressureIterations
}

// EffectiveFluidDensity returns d.FluidDensity, defaulting to DefaultLiquidFluidDensity (1000) when nil.
func (d *LiquidDomainDoc) EffectiveFluidDensity() float32 {
	if d == nil || d.FluidDensity == nil {
		return DefaultLiquidFluidDensity
	}
	return *d.FluidDensity
}

// EffectiveColor returns d.Color, defaulting to DefaultLiquidColor ("#2a7ab0") when empty.
func (d *LiquidDomainDoc) EffectiveColor() string {
	if d == nil || d.Color == "" {
		return DefaultLiquidColor
	}
	return d.Color
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *LiquidDomainDoc) Clone() *LiquidDomainDoc {
	if d == nil {
		return nil
	}
	out := *d
	out.Gravity = clonePtr(d.Gravity)
	out.PICBlend = clonePtr(d.PICBlend)
	out.FluidDensity = clonePtr(d.FluidDensity)
	out.Boundaries = d.Boundaries.Clone()
	out.Whitewater = d.Whitewater.Clone()
	if d.Sources != nil {
		out.Sources = make([]LiquidSourceDoc, len(d.Sources))
		copy(out.Sources, d.Sources)
	}
	out.Obstacles = slices.Clone(d.Obstacles)
	return &out
}

func validateLiquidBoundary(p []string, where, face string, b LiquidBoundary) error {
	switch b {
	case "", LiquidBoundaryClosed, LiquidBoundaryOpen:
		return nil
	default:
		return fieldErr(at(p, face), "sceneformat: %s liquidDomain boundaries.%s %q is invalid (want closed or open)", where, face, b)
	}
}

// validateLiquidDomain checks an object's LiquidDomain field at path p (pointing to the object or override).
func validateLiquidDomain(version int, p []string, where string, o *ObjectDoc, ld *LiquidDomainDoc) error {
	if ld == nil {
		return nil
	}
	lp := at(p, "liquidDomain")
	if version < 4 {
		return fieldErr(lp, "sceneformat: %s: liquidDomain needs version 4, not %d", where, version)
	}
	if ld.Resolution != 0 && (ld.Resolution < MinLiquidResolution || ld.Resolution > MaxLiquidResolution) {
		return fieldErr(at(lp, "resolution"), "sceneformat: %s liquidDomain resolution %d must be in [%d, %d]", where, ld.Resolution, MinLiquidResolution, MaxLiquidResolution)
	}
	res := ld.EffectiveResolution()
	var sx, sy, sz float32 = 1, 1, 1
	if o != nil {
		sx = objectScaleOrOne(o.ScaleX)
		sy = objectScaleOrOne(o.ScaleY)
		sz = objectScaleOrOne(o.ScaleZ)
	}
	nx, ny, nz := smokeGridDims(res, sx, sy, sz)
	if total := int64(nx) * int64(ny) * int64(nz); total > MaxLiquidCells {
		return fieldErr(at(lp, "resolution"), "sceneformat: %s liquidDomain grid %dx%dx%d (%d cells) exceeds cap %d", where, nx, ny, nz, total, MaxLiquidCells)
	}
	if !isFinite(ld.StepRate) || ld.StepRate < 0 || ld.StepRate > MaxLiquidStepRate {
		return fieldErr(at(lp, "stepRate"), "sceneformat: %s liquidDomain stepRate %v must be finite and in [0, %v]", where, ld.StepRate, MaxLiquidStepRate)
	}
	if ld.Substeps < 0 || ld.Substeps > MaxLiquidSubsteps {
		return fieldErr(at(lp, "substeps"), "sceneformat: %s liquidDomain substeps %d must be in [0, %d]", where, ld.Substeps, MaxLiquidSubsteps)
	}
	if ld.Gravity != nil {
		for gi, g := range *ld.Gravity {
			if !isFinite(g) {
				return fieldErr(at(lp, "gravity", strconv.Itoa(gi)), "sceneformat: %s liquidDomain gravity[%d] %v must be finite", where, gi, g)
			}
		}
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"viscosity", ld.Viscosity},
		{"surfaceTension", ld.SurfaceTension},
		{"vorticity", ld.Vorticity},
	} {
		if !isFinite(f.val) || f.val < 0 {
			return fieldErr(at(lp, f.name), "sceneformat: %s liquidDomain %s %v must be finite and non-negative", where, f.name, f.val)
		}
	}
	if ld.PICBlend != nil && (!isFinite(*ld.PICBlend) || *ld.PICBlend < 0 || *ld.PICBlend > 1) {
		return fieldErr(at(lp, "picBlend"), "sceneformat: %s liquidDomain picBlend %v must be finite and in [0, 1]", where, *ld.PICBlend)
	}
	if ld.ParticlesPerAxis < 0 || ld.ParticlesPerAxis > MaxLiquidParticlesPerAxis {
		return fieldErr(at(lp, "particlesPerAxis"), "sceneformat: %s liquidDomain particlesPerAxis %d must be in [0, %d]", where, ld.ParticlesPerAxis, MaxLiquidParticlesPerAxis)
	}
	if ld.PressureIterations < 0 || ld.PressureIterations > MaxLiquidPressureIterations {
		return fieldErr(at(lp, "pressureIterations"), "sceneformat: %s liquidDomain pressureIterations %d must be in [0, %d]", where, ld.PressureIterations, MaxLiquidPressureIterations)
	}
	if ld.MaxParticles < 0 || ld.MaxParticles > MaxLiquidParticlesCap {
		return fieldErr(at(lp, "maxParticles"), "sceneformat: %s liquidDomain maxParticles %d must be in [0, %d]", where, ld.MaxParticles, MaxLiquidParticlesCap)
	}
	if ld.FluidDensity != nil && (!isFinite(*ld.FluidDensity) || *ld.FluidDensity < 0) {
		return fieldErr(at(lp, "fluidDensity"), "sceneformat: %s liquidDomain fluidDensity %v must be finite and non-negative", where, *ld.FluidDensity)
	}
	if b := ld.Boundaries; b != nil {
		bp := at(lp, "boundaries")
		for _, face := range []struct {
			name string
			val  LiquidBoundary
		}{
			{"minX", b.MinX},
			{"maxX", b.MaxX},
			{"minY", b.MinY},
			{"maxY", b.MaxY},
			{"minZ", b.MinZ},
			{"maxZ", b.MaxZ},
		} {
			if err := validateLiquidBoundary(bp, where, face.name, face.val); err != nil {
				return err
			}
		}
	}
	if w := ld.Whitewater; w != nil {
		wp := at(lp, "whitewater")
		if w.MaxParticles < 0 || w.MaxParticles > MaxLiquidWhitewaterParticles {
			return fieldErr(at(wp, "maxParticles"), "sceneformat: %s liquidDomain whitewater maxParticles %d must be in [0, %d]", where, w.MaxParticles, MaxLiquidWhitewaterParticles)
		}
		for _, f := range []struct {
			name string
			val  float32
		}{
			{"emitRate", w.EmitRate},
			{"minSpeed", w.MinSpeed},
			{"minVorticity", w.MinVorticity},
			{"lifetime", w.Lifetime},
			{"foamDrag", w.FoamDrag},
			{"bubbleBuoyancy", w.BubbleBuoyancy},
		} {
			if !isFinite(f.val) || f.val < 0 {
				return fieldErr(at(wp, f.name), "sceneformat: %s liquidDomain whitewater %s %v must be finite and non-negative", where, f.name, f.val)
			}
		}
	}
	if ld.Color != "" {
		if _, err := csscolor.Parse(ld.Color); err != nil {
			return fieldErr(at(lp, "color"), "sceneformat: %s liquidDomain color %q: %w", where, ld.Color, err)
		}
	}
	for i := range ld.Sources {
		src := &ld.Sources[i]
		srcPath := at(lp, "sources", strconv.Itoa(i))
		if src.Object == "" {
			return fieldErr(at(srcPath, "object"), "sceneformat: %s liquidDomain sources[%d] has an empty object id", where, i)
		}
		switch src.Shape {
		case "", LiquidSourceSphere, LiquidSourceBox:
		default:
			return fieldErr(at(srcPath, "shape"), "sceneformat: %s liquidDomain sources[%d] shape %q is invalid (want sphere or box)", where, i, src.Shape)
		}
		switch src.Mode {
		case "", LiquidSourceInflow, LiquidSourceFill:
		default:
			return fieldErr(at(srcPath, "mode"), "sceneformat: %s liquidDomain sources[%d] mode %q is invalid (want inflow or fill)", where, i, src.Mode)
		}
		for vi, vel := range src.Velocity {
			if !isFinite(vel) {
				return fieldErr(at(srcPath, "velocity", strconv.Itoa(vi)), "sceneformat: %s liquidDomain sources[%d] velocity[%d] %v must be finite", where, i, vi, vel)
			}
		}
		if !isFinite(src.Start) || src.Start < 0 {
			return fieldErr(at(srcPath, "start"), "sceneformat: %s liquidDomain sources[%d] start %v must be finite and non-negative", where, i, src.Start)
		}
		if !isFinite(src.End) || src.End < 0 {
			return fieldErr(at(srcPath, "end"), "sceneformat: %s liquidDomain sources[%d] end %v must be finite and non-negative", where, i, src.End)
		}
		if src.End > 0 && src.End < src.Start {
			return fieldErr(at(srcPath, "end"), "sceneformat: %s liquidDomain sources[%d] end %v must not precede start %v", where, i, src.End, src.Start)
		}
	}
	for i, oid := range ld.Obstacles {
		if oid == "" {
			return fieldErr(at(lp, "obstacles", strconv.Itoa(i)), "sceneformat: %s liquidDomain obstacles[%d] has an empty object id", where, i)
		}
	}
	return nil
}

// validateLiquidDomainRefs checks that every liquidDomain source and obstacle object ID exists in ids for self-contained scenes.
func validateLiquidDomainRefs(doc *SceneDoc, ids map[string]struct{}) error {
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
		if err := validateLiquidDomainRefsInList(l.Objects, path, l.Name, ids); err != nil {
			return err
		}
	}
	return nil
}

func validateLiquidDomainRefsInList(objs []ObjectDoc, listPath []string, layer string, ids map[string]struct{}) error {
	for i := range objs {
		o := &objs[i]
		if o.LiquidDomain == nil && len(o.Children) == 0 {
			continue
		}
		op := append(listPath, smallItoa(i))
		if o.LiquidDomain != nil {
			where := fmt.Sprintf("layer %q object %q", layer, o.ID)
			for si := range o.LiquidDomain.Sources {
				srcID := o.LiquidDomain.Sources[si].Object
				if _, ok := ids[srcID]; !ok {
					return fieldErr(at(op, "liquidDomain", "sources", strconv.Itoa(si), "object"),
						"sceneformat: %s liquidDomain sources[%d] object %q names no object of the scene", where, si, srcID)
				}
			}
			for oi, obsID := range o.LiquidDomain.Obstacles {
				if _, ok := ids[obsID]; !ok {
					return fieldErr(at(op, "liquidDomain", "obstacles", strconv.Itoa(oi)),
						"sceneformat: %s liquidDomain obstacles[%d] object %q names no object of the scene", where, oi, obsID)
				}
			}
		}
		if len(o.Children) > 0 {
			if err := validateLiquidDomainRefsInList(o.Children, append(op, "children"), layer, ids); err != nil {
				return err
			}
		}
	}
	return nil
}

// prefixLiquidDomainRefs prefixes internal source and obstacle object IDs when expanding an instanced scene.
func prefixLiquidDomainRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	if prefix == "" {
		return
	}
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		if o.LiquidDomain == nil {
			return true
		}
		for i := range o.LiquidDomain.Sources {
			id := o.LiquidDomain.Sources[i].Object
			if id == "" {
				continue
			}
			if instIDs != nil {
				if _, ok := instIDs[id]; !ok {
					continue
				}
			}
			o.LiquidDomain.Sources[i].Object = prefix + "/" + id
		}
		for i, id := range o.LiquidDomain.Obstacles {
			if id == "" {
				continue
			}
			if instIDs != nil {
				if _, ok := instIDs[id]; !ok {
					continue
				}
			}
			o.LiquidDomain.Obstacles[i] = prefix + "/" + id
		}
		return true
	})
}

// CheckObjectLiquidDomain checks o.LiquidDomain as Validate checks it in a version 4 scene (without cross-object ID lookup).
func CheckObjectLiquidDomain(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateLiquidDomain(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o, o.LiquidDomain)
}
