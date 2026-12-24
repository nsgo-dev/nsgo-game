package fluid3d

import (
	"errors"
	"fmt"
	"math"
)

// Domain limits and defaults.
const (
	// MinResolution is the minimum cell count along the longest axis of a domain.
	MinResolution = 4
	// MaxAxisResolution is the maximum cell count along any single axis of a domain.
	MaxAxisResolution = 128
	// MaxCells is the maximum total cell count (NX * NY * NZ) allowed in one domain.
	MaxCells = 1 << 20 // 1,048,576
	// DefaultResolution is the default longest-axis resolution when Config.Resolution is zero.
	DefaultResolution = 32
	// DefaultStepRate is the default fixed simulation rate in steps per second.
	DefaultStepRate float32 = 24
	// MaxStepRate is the upper cap on Config.StepRate in steps per second.
	MaxStepRate float32 = 240
	// DefaultSubsteps is the default number of substeps per fixed step.
	DefaultSubsteps = 1
	// MaxSubsteps is the upper cap on Config.Substeps.
	MaxSubsteps = 16
	// MaxSteps is the upper cap on total simulation steps allowed for a single seek or run.
	MaxSteps = 100000
	// DefaultPressureIterations is the default fixed red-black Gauss-Seidel pressure iteration count.
	DefaultPressureIterations = 24
	// MaxPressureIterations is the upper cap on Config.PressureIterations.
	MaxPressureIterations = 128
)

// ErrInvalidConfig is returned when a fluid3d configuration or source parameter is invalid.
var ErrInvalidConfig = errors.New("fluid3d: invalid config")

// Face indices for per-face boundary configuration (LiquidConfig.Boundaries).
const (
	// FaceMinX is the -X outer boundary wall.
	FaceMinX = 0
	// FaceMaxX is the +X outer boundary wall.
	FaceMaxX = 1
	// FaceMinY is the -Y outer boundary wall (floor).
	FaceMinY = 2
	// FaceMaxY is the +Y outer boundary wall (ceiling).
	FaceMaxY = 3
	// FaceMinZ is the -Z outer boundary wall.
	FaceMinZ = 4
	// FaceMaxZ is the +Z outer boundary wall.
	FaceMaxZ = 5
)

// Boundary selects how a domain's outer walls behave.
type Boundary uint8

const (
	// BoundaryClosed enforces zero normal velocity and Neumann pressure at all six domain faces.
	BoundaryClosed Boundary = iota
	// BoundaryOpen enforces Dirichlet zero pressure at all six domain faces so gas exits freely.
	BoundaryOpen
)

// String returns "closed", "open", or "unknown".
func (b Boundary) String() string {
	switch b {
	case BoundaryClosed:
		return "closed"
	case BoundaryOpen:
		return "open"
	default:
		return "unknown"
	}
}

// SourceShape selects the volumetric emitter primitive for a Source.
type SourceShape uint8

const (
	// SourceSphere emits inside the unit-diameter sphere (radius 0.5) in source local [-0.5, 0.5]^3 space.
	SourceSphere SourceShape = iota
	// SourceBox emits inside the unit cube [-0.5, 0.5]^3 in source local space.
	SourceBox
	// SourceMask emits in the cells weighted by Source.Mask, so callers can voxelise any mesh or plane; DomainToSource is ignored.
	SourceMask
)

// String returns "sphere", "box", "mask", or "unknown".
func (s SourceShape) String() string {
	switch s {
	case SourceSphere:
		return "sphere"
	case SourceBox:
		return "box"
	case SourceMask:
		return "mask"
	default:
		return "unknown"
	}
}

// EmitMode selects how a Source writes density and temperature into its cells.
type EmitMode uint8

const (
	// EmitAdd adds density at Source.Rate per second and blends temperature toward Source.Temperature, so plume strength depends on the step size.
	EmitAdd EmitMode = iota
	// EmitReplace raises density to Source.Density and temperature to Source.Temperature (scaled by the cell's weight) without lowering higher values, so the source holds a steady strength at any step size.
	EmitReplace
)

// String returns "add", "replace", or "unknown".
func (m EmitMode) String() string {
	switch m {
	case EmitAdd:
		return "add"
	case EmitReplace:
		return "replace"
	default:
		return "unknown"
	}
}

// Config configures a fixed-resolution 3D gas simulation Domain.
type Config struct {
	// NX, NY, NZ set explicit grid dimensions when any is non-zero; otherwise GridDims(Resolution, Size) derives them.
	NX, NY, NZ int
	// Resolution sets the cell count along the longest axis when NX, NY, NZ are all zero (zero defaults to DefaultResolution).
	Resolution int
	// Size sets the domain's world-space extents [X, Y, Z] in meters; zero components default to 1.
	Size [3]float32
	// StepRate sets fixed simulation steps per second; zero defaults to DefaultStepRate (24).
	StepRate float32
	// Substeps splits each fixed step into this many sub-steps; zero defaults to 1.
	Substeps int
	// Seed initializes deterministic per-step curl perturbation inside active sources that do not set NoJitter.
	Seed uint64
	// Boundary selects BoundaryClosed or BoundaryOpen.
	Boundary Boundary
	// Buoyancy is the upward (+Y) acceleration per unit density (m/s^2); a negative value makes dense smoke sink.
	Buoyancy float32
	// HeatBuoyancy is the upward (+Y) acceleration per unit temperature (m/s^2); a negative value makes hot gas sink.
	HeatBuoyancy float32
	// Vorticity is the vorticity confinement strength.
	Vorticity float32
	// Dissipation is the per-second density decay rate.
	Dissipation float32
	// Cooling is the per-second temperature decay rate.
	Cooling float32
	// PressureIterations sets the fixed red-black Gauss-Seidel pressure projection iteration count; zero defaults to DefaultPressureIterations (24).
	PressureIterations int
	// ReactionSpeed is the fuel burnt per second in each cell whose temperature is at or above Ignition; zero disables the fuel and flame fields, leaving fire as temperature alone.
	ReactionSpeed float32
	// FlameSmoke is the smoke density produced per unit of burnt fuel.
	FlameSmoke float32
	// FlameHeat is the temperature added per unit of burnt fuel, so a burning front keeps itself above Ignition.
	FlameHeat float32
	// Ignition is the temperature at or above which fuel burns.
	Ignition float32
	// Obstacles are static solids voxelized onto the grid by NewDomain (negative SignedDistance marks solid cells and no-penetration faces). Additional moving solids can be updated per step via SetDynamicObstacles.
	Obstacles []Obstacle
	// Workers controls deterministic Z-slab CPU parallelism. Values <= 0 (the default)
	// use GOMAXPROCS automatically on grids with at least 16,384 cells; 1 forces
	// single-threaded execution; values > 1 run up to min(Workers, max(64, 2*GOMAXPROCS), NZ)
	// parallel Z-slab workers. Results and Hash() are bit-identical for any value of Workers.
	Workers int
}

// FireEnabled reports whether cfg carries fuel and flame fields (ReactionSpeed > 0).
func (cfg Config) FireEnabled() bool { return cfg.ReactionSpeed > 0 }

// Source describes a volumetric smoke/heat/velocity emitter evaluated during one Domain.Step.
type Source struct {
	// Shape selects SourceSphere or SourceBox in the source's local [-0.5, 0.5]^3 coordinates, or SourceMask.
	Shape SourceShape
	// Mode selects EmitAdd (the zero value) or EmitReplace.
	Mode EmitMode
	// Mask holds one weight per cell, indexed i + NX*(j + NY*k), for SourceMask. Weights are clamped to [0, 1] (NaN counts as 0), and a mask whose length is not NX*NY*NZ disables the source. A signed distance d per cell converts to a weight as 0.5 - d/cellSize.
	Mask []float32
	// DomainToSource is a column-major 4x4 matrix mapping a point in the domain's local [-0.5, 0.5]^3
	// coordinates into the source's local [-0.5, 0.5]^3 coordinates (inv(sourceWorld) * domainWorld).
	// When all zeros, the identity matrix is used.
	DomainToSource [16]float32
	// Rate is the density injection rate per second for EmitAdd.
	Rate float32
	// Density is the density EmitReplace holds its cells at.
	Density float32
	// Temperature is the temperature the source drives its cells toward (EmitAdd) or holds them at (EmitReplace).
	Temperature float32
	// Velocity is the injected flow velocity in domain-local meter/second coordinates.
	Velocity [3]float32
	// Fuel is the fuel injection rate per second; it is ignored by domains whose Config.ReactionSpeed is zero.
	Fuel float32
	// NoJitter leaves out the seeded curl perturbation Config.Vorticity adds to the source's cells, so the source adds exactly its own velocity.
	NoJitter bool
}

// GridDims computes aspect-matched grid dimensions (nx, ny, nz) for a domain with the given
// longest-axis resolution and world-space size [sx, sy, sz] (zero size components default to 1).
// It rejects out-of-range resolutions and grids whose total cell count exceeds MaxCells.
func GridDims(resolution int, size [3]float32) (nx, ny, nz int, err error) {
	if resolution == 0 {
		resolution = DefaultResolution
	}
	if resolution < MinResolution || resolution > MaxAxisResolution {
		return 0, 0, 0, fmt.Errorf("%w: resolution %d must be in [%d, %d]", ErrInvalidConfig, resolution, MinResolution, MaxAxisResolution)
	}
	for i, s := range size {
		if !isFinite32(s) || s < 0 {
			return 0, 0, 0, fmt.Errorf("%w: size[%d] %v must be finite and non-negative", ErrInvalidConfig, i, s)
		}
		if s == 0 {
			size[i] = 1
		}
	}
	maxSide := size[0]
	if size[1] > maxSide {
		maxSide = size[1]
	}
	if size[2] > maxSide {
		maxSide = size[2]
	}
	axis := func(s float32) int {
		n := int(math.Round(float64(resolution) * float64(s) / float64(maxSide)))
		if n < 2 {
			n = 2
		}
		if n > MaxAxisResolution {
			n = MaxAxisResolution
		}
		return n
	}
	nx = axis(size[0])
	ny = axis(size[1])
	nz = axis(size[2])
	total := int64(nx) * int64(ny) * int64(nz)
	if total > MaxCells {
		return 0, 0, 0, fmt.Errorf("%w: grid %dx%dx%d (%d cells) exceeds cap %d", ErrInvalidConfig, nx, ny, nz, total, MaxCells)
	}
	return nx, ny, nz, nil
}

// Validate checks cfg and returns a normalized copy with defaults populated.
func (cfg Config) Validate() (Config, error) {
	out := cfg
	for i, s := range out.Size {
		if !isFinite32(s) || s < 0 {
			return Config{}, fmt.Errorf("%w: size[%d] %v must be finite and non-negative", ErrInvalidConfig, i, s)
		}
		if s == 0 {
			out.Size[i] = 1
		}
	}
	if out.NX == 0 && out.NY == 0 && out.NZ == 0 {
		nx, ny, nz, err := GridDims(out.Resolution, out.Size)
		if err != nil {
			return Config{}, err
		}
		out.NX, out.NY, out.NZ = nx, ny, nz
		if out.Resolution == 0 {
			out.Resolution = DefaultResolution
		}
	} else {
		for _, ax := range []struct {
			name string
			n    int
		}{
			{"NX", out.NX},
			{"NY", out.NY},
			{"NZ", out.NZ},
		} {
			if ax.n < 2 || ax.n > MaxAxisResolution {
				return Config{}, fmt.Errorf("%w: %s %d must be in [2, %d]", ErrInvalidConfig, ax.name, ax.n, MaxAxisResolution)
			}
		}
		total := int64(out.NX) * int64(out.NY) * int64(out.NZ)
		if total > MaxCells {
			return Config{}, fmt.Errorf("%w: grid %dx%dx%d (%d cells) exceeds cap %d", ErrInvalidConfig, out.NX, out.NY, out.NZ, total, MaxCells)
		}
	}
	for i, n := range [3]int{out.NX, out.NY, out.NZ} {
		h := out.Size[i] / float32(n)
		invH := 1 / h
		if !isFinite32(h) || h <= 0 || !isFinite32(invH) || !isFinite32(float32(invH*invH)) {
			return Config{}, fmt.Errorf("%w: size[%d] %v yields non-finite cell spacing for N=%d", ErrInvalidConfig, i, out.Size[i], n)
		}
	}
	if out.StepRate == 0 {
		out.StepRate = DefaultStepRate
	}
	if !isFinite32(out.StepRate) || out.StepRate <= 0 || out.StepRate > MaxStepRate {
		return Config{}, fmt.Errorf("%w: stepRate %v must be in (0, %v]", ErrInvalidConfig, out.StepRate, MaxStepRate)
	}
	if out.Substeps == 0 {
		out.Substeps = DefaultSubsteps
	}
	if out.Substeps < 1 || out.Substeps > MaxSubsteps {
		return Config{}, fmt.Errorf("%w: substeps %d must be in [1, %d]", ErrInvalidConfig, out.Substeps, MaxSubsteps)
	}
	if out.Boundary > BoundaryOpen {
		return Config{}, fmt.Errorf("%w: invalid boundary %d", ErrInvalidConfig, out.Boundary)
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"buoyancy", out.Buoyancy},
		{"heatBuoyancy", out.HeatBuoyancy},
	} {
		if !isFinite32(f.val) {
			return Config{}, fmt.Errorf("%w: %s %v must be finite", ErrInvalidConfig, f.name, f.val)
		}
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"vorticity", out.Vorticity},
		{"dissipation", out.Dissipation},
		{"cooling", out.Cooling},
		{"reactionSpeed", out.ReactionSpeed},
		{"flameSmoke", out.FlameSmoke},
		{"flameHeat", out.FlameHeat},
		{"ignition", out.Ignition},
	} {
		if !isFinite32(f.val) || f.val < 0 {
			return Config{}, fmt.Errorf("%w: %s %v must be finite and non-negative", ErrInvalidConfig, f.name, f.val)
		}
	}
	if out.PressureIterations == 0 {
		out.PressureIterations = DefaultPressureIterations
	}
	if out.PressureIterations < 1 || out.PressureIterations > MaxPressureIterations {
		return Config{}, fmt.Errorf("%w: pressureIterations %d must be in [1, %d]", ErrInvalidConfig, out.PressureIterations, MaxPressureIterations)
	}
	for i, o := range out.Obstacles {
		if o == nil {
			return Config{}, fmt.Errorf("%w: obstacle %d is nil", ErrInvalidConfig, i)
		}
	}
	out.Obstacles = append([]Obstacle(nil), out.Obstacles...)
	return out, nil
}

// SourceFromLocalBounds constructs a Source positioned inside the domain's local [-0.5, 0.5]^3
// space with center and full extents (each in domain-local normalized units, where 1.0 spans the domain).
func SourceFromLocalBounds(shape SourceShape, center, extents [3]float32, rate, temperature float32, velocity [3]float32) Source {
	sx := extents[0]
	sy := extents[1]
	sz := extents[2]
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	if sz <= 0 {
		sz = 1
	}
	invX := 1 / sx
	invY := 1 / sy
	invZ := 1 / sz
	// Maps p_dom -> ((p_dom.x - cx)/sx, (p_dom.y - cy)/sy, (p_dom.z - cz)/sz) in column-major order.
	m := [16]float32{
		invX, 0, 0, 0,
		0, invY, 0, 0,
		0, 0, invZ, 0,
		-float32(center[0] * invX), -float32(center[1] * invY), -float32(center[2] * invZ), 1,
	}
	return Source{
		Shape:          shape,
		DomainToSource: m,
		Rate:           rate,
		Temperature:    temperature,
		Velocity:       velocity,
	}
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
