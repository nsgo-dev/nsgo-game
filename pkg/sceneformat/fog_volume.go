package sceneformat

import (
	"fmt"
	"path"
	"strings"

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

// FogVolumeGridFormat selects how a 3D voxel grid file referenced by FogVolumeGridDoc is encoded.
type FogVolumeGridFormat string

const (
	// FogVolumeGridOpenVDB reads a sparse OpenVDB (.vdb) archive.
	FogVolumeGridOpenVDB FogVolumeGridFormat = "vdb"
	// FogVolumeGridRawFloat32 reads tightly packed little-endian IEEE-754 float32 voxels (X-fastest: x + nx*(y + ny*z)).
	FogVolumeGridRawFloat32 FogVolumeGridFormat = "raw_f32"
	// FogVolumeGridRawUint16 reads tightly packed little-endian uint16 normalized [0, 1] voxels (X-fastest: x + nx*(y + ny*z)).
	FogVolumeGridRawUint16 FogVolumeGridFormat = "raw_u16"
	// FogVolumeGridRawUint8 reads tightly packed uint8 normalized [0, 1] voxels (X-fastest: x + nx*(y + ny*z)).
	FogVolumeGridRawUint8 FogVolumeGridFormat = "raw_u8"
)

// FogVolumeGridCompression selects optional container compression wrapping a raw 3D voxel grid file.
type FogVolumeGridCompression string

const (
	// FogVolumeGridCompressNone reads raw voxel bytes directly.
	FogVolumeGridCompressNone FogVolumeGridCompression = "none"
	// FogVolumeGridCompressGzip decompresses a gzip stream before decoding raw voxels.
	FogVolumeGridCompressGzip FogVolumeGridCompression = "gzip"
	// FogVolumeGridCompressZlib decompresses a zlib stream before decoding raw voxels.
	FogVolumeGridCompressZlib FogVolumeGridCompression = "zlib"
)

const (
	// DefaultFogVolumeDensity is the default volumetric extinction density when FogVolumeDoc.Density is nil.
	DefaultFogVolumeDensity float32 = 0.3
	// MaxFogVolumeGridVoxels is the maximum total voxel count (X * Y * Z) permitted for a raw 3D density grid asset.
	MaxFogVolumeGridVoxels = 32_000_000
	// DefaultFogVolumeFireIntensity is the default linear emission multiplier when FogVolumeFireDoc.Intensity is nil.
	DefaultFogVolumeFireIntensity float32 = 1.0
	// MaxFogVolumeEmissionStops is the maximum number of color stops allowed in FogVolumeFireDoc.EmissionRamp.
	MaxFogVolumeEmissionStops = 8
)

var defaultFogVolumeEmissionRamp = []string{"#000000", "#ff5a10", "#ffd27a"}

// FogVolumeGridDoc references an external 3D voxel grid file (OpenVDB .vdb or raw/compressed dense voxels) mapped onto the fog volume's local [-0.5, 0.5]^3 box. Version 4.
type FogVolumeGridDoc struct {
	// Path is the slash-separated path relative to the project root of the 3D voxel grid asset (.vdb, raw, or gzip/zlib-compressed raw).
	Path string `yaml:"path"`
	// Format selects FogVolumeGridOpenVDB ("vdb"), FogVolumeGridRawFloat32 ("raw_f32"), FogVolumeGridRawUint16 ("raw_u16"), or FogVolumeGridRawUint8 ("raw_u8"); empty infers "vdb" for .vdb paths and "raw_f32" otherwise.
	Format FogVolumeGridFormat `yaml:"format,omitempty" schema:"enum=vdb|raw_f32|raw_u16|raw_u8"`
	// Compression selects FogVolumeGridCompressNone ("none"), FogVolumeGridCompressGzip ("gzip"), or FogVolumeGridCompressZlib ("zlib") for raw formats; empty infers "gzip" for .gz/.gzip paths, "zlib" for .zlib/.zz paths, and "none" otherwise. Rejected on vdb.
	Compression FogVolumeGridCompression `yaml:"compression,omitempty" schema:"enum=none|gzip|zlib"`
	// Grid optionally selects a named scalar grid inside an OpenVDB (.vdb) archive; empty defaults to "density" (or "temperature"/"flame" for fire grids) and then the first scalar grid. Rejected on raw formats.
	Grid string `yaml:"grid,omitempty"`
	// Resolution is the explicit [X, Y, Z] voxel grid dimensions required for raw formats (X-fastest layout: x + X*(y + Y*z)). Must be omitted on vdb.
	Resolution [3]int `yaml:"resolution,omitempty"`
}

// EffectiveFormat returns g.Format, inferring FogVolumeGridOpenVDB for .vdb paths and FogVolumeGridRawFloat32 otherwise.
func (g *FogVolumeGridDoc) EffectiveFormat() FogVolumeGridFormat {
	if g == nil {
		return FogVolumeGridRawFloat32
	}
	if g.Format != "" {
		return g.Format
	}
	if strings.EqualFold(path.Ext(g.Path), ".vdb") {
		return FogVolumeGridOpenVDB
	}
	return FogVolumeGridRawFloat32
}

// EffectiveCompression returns g.Compression, inferring gzip for .gz/.gzip paths, zlib for .zlib/.zz paths, and none otherwise.
func (g *FogVolumeGridDoc) EffectiveCompression() FogVolumeGridCompression {
	if g == nil {
		return FogVolumeGridCompressNone
	}
	if g.Compression != "" {
		return g.Compression
	}
	if g.EffectiveFormat() == FogVolumeGridOpenVDB {
		return FogVolumeGridCompressNone
	}
	switch strings.ToLower(path.Ext(g.Path)) {
	case ".gz", ".gzip":
		return FogVolumeGridCompressGzip
	case ".zlib", ".zz":
		return FogVolumeGridCompressZlib
	default:
		return FogVolumeGridCompressNone
	}
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *FogVolumeGridDoc) Clone() *FogVolumeGridDoc {
	if g == nil {
		return nil
	}
	out := *g
	return &out
}

// FogVolumeFireDoc configures temperature- or flame-driven emissive fire shading on a density-grid FogVolumeDoc. Version 4.
type FogVolumeFireDoc struct {
	// Ignition is the minimum temperature or flame grid value that emits fire light; must be finite and non-negative.
	Ignition float32 `yaml:"ignition,omitempty" schema:"minimum=0"`
	// Intensity scales the linear RGB emission sampled from EmissionRamp; nil defaults to 1.0. Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// EmissionRamp holds 2 to 8 CSS colors mapping values above Ignition to linear fire emission; empty defaults to ["#000000", "#ff5a10", "#ffd27a"].
	EmissionRamp []string `yaml:"emissionRamp,omitempty"`
}

// EffectiveIntensity returns f.Intensity, defaulting to DefaultFogVolumeFireIntensity (1.0) when nil.
func (f *FogVolumeFireDoc) EffectiveIntensity() float32 {
	if f == nil || f.Intensity == nil {
		return DefaultFogVolumeFireIntensity
	}
	return *f.Intensity
}

// EffectiveEmissionRamp returns a copy of f.EmissionRamp, defaulting to ["#000000", "#ff5a10", "#ffd27a"] when empty.
func (f *FogVolumeFireDoc) EffectiveEmissionRamp() []string {
	if f == nil || len(f.EmissionRamp) == 0 {
		out := make([]string, len(defaultFogVolumeEmissionRamp))
		copy(out, defaultFogVolumeEmissionRamp)
		return out
	}
	out := make([]string, len(f.EmissionRamp))
	copy(out, f.EmissionRamp)
	return out
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *FogVolumeFireDoc) Clone() *FogVolumeFireDoc {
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

// FogVolumeDoc configures a local analytic or 3D-density-grid fog volume attached to an object (ObjectDoc.FogVolume). Its position, rotation and world-space extents come from the object's 3D transform and scale. Version 4.
type FogVolumeDoc struct {
	// Shape selects FogVolumeBox ("box"), FogVolumeEllipsoid ("ellipsoid") or FogVolumeCylinder ("cylinder"); empty defaults to box. Density-grid volumes must use box (or omit shape).
	Shape FogVolumeShape `yaml:"shape,omitempty" schema:"enum=box|ellipsoid|cylinder"`
	// Density is the base volumetric extinction coefficient in inverse world units; nil defaults to 0.3. Must be finite and non-negative.
	Density *float32 `yaml:"density,omitempty" schema:"minimum=0"`
	// Color is the optional CSS scattering albedo color (sRGB, converted to linear light when shaded); empty defaults to "#ffffff".
	Color string `yaml:"color,omitempty"`
	// Emission is the optional CSS self-luminous emission color (sRGB, converted to linear light when shaded); empty defaults to "#000000".
	Emission string `yaml:"emission,omitempty"`
	// HeightFalloff is the vertical exponential decay rate above the volume's bottom (analytic volumes); must be finite and non-negative.
	HeightFalloff float32 `yaml:"heightFalloff,omitempty" schema:"minimum=0"`
	// EdgeFade is the soft boundary fade thickness as a fraction of the local half-extent (analytic volumes); must be finite and non-negative.
	EdgeFade float32 `yaml:"edgeFade,omitempty" schema:"minimum=0"`
	// Anisotropy is the Henyey-Greenstein scattering phase asymmetry in [-1, 1] (0 is isotropic, positive favors forward scattering toward the directional light).
	Anisotropy float32 `yaml:"anisotropy,omitempty" schema:"minimum=-1,maximum=1"`
	// DensityGrid optionally replaces the analytic density with a 3D voxel density grid mapped onto the volume's local [-0.5, 0.5]^3 box.
	DensityGrid *FogVolumeGridDoc `yaml:"densityGrid,omitempty"`
	// TemperatureGrid optionally supplies a 3D temperature grid for fire emission shading on a density-grid volume.
	TemperatureGrid *FogVolumeGridDoc `yaml:"temperatureGrid,omitempty"`
	// FlameGrid optionally supplies a 3D flame grid for fire emission shading on a density-grid volume (combined via max with TemperatureGrid when both are set).
	FlameGrid *FogVolumeGridDoc `yaml:"flameGrid,omitempty"`
	// Fire optionally configures temperature- or flame-driven emissive fire shading when TemperatureGrid or FlameGrid is set.
	Fire *FogVolumeFireDoc `yaml:"fire,omitempty"`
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
	out.DensityGrid = f.DensityGrid.Clone()
	out.TemperatureGrid = f.TemperatureGrid.Clone()
	out.FlameGrid = f.FlameGrid.Clone()
	out.Fire = f.Fire.Clone()
	return &out
}

func validateFogVolumeGrid(gp []string, where, field string, g *FogVolumeGridDoc) error {
	if g == nil {
		return nil
	}
	if g.Path == "" {
		return fieldErr(at(gp, "path"), "sceneformat: %s fogVolume.%s path must not be empty", where, field)
	}
	if !validFilePath(g.Path) {
		return fieldErr(at(gp, "path"), "sceneformat: %s fogVolume.%s path %q must be a slash-separated path relative to the project root", where, field, g.Path)
	}
	switch g.Format {
	case "", FogVolumeGridOpenVDB, FogVolumeGridRawFloat32, FogVolumeGridRawUint16, FogVolumeGridRawUint8:
	default:
		return fieldErr(at(gp, "format"), "sceneformat: %s fogVolume.%s format %q is invalid (want vdb, raw_f32, raw_u16 or raw_u8)", where, field, g.Format)
	}
	switch g.Compression {
	case "", FogVolumeGridCompressNone, FogVolumeGridCompressGzip, FogVolumeGridCompressZlib:
	default:
		return fieldErr(at(gp, "compression"), "sceneformat: %s fogVolume.%s compression %q is invalid (want none, gzip or zlib)", where, field, g.Compression)
	}
	if g.EffectiveFormat() == FogVolumeGridOpenVDB {
		if g.Compression != "" && g.Compression != FogVolumeGridCompressNone {
			return fieldErr(at(gp, "compression"), "sceneformat: %s fogVolume.%s compression %q is not supported for OpenVDB (.vdb) grids", where, field, g.Compression)
		}
		if g.Resolution != ([3]int{}) {
			return fieldErr(at(gp, "resolution"), "sceneformat: %s fogVolume.%s resolution must be omitted for OpenVDB (.vdb) grids", where, field)
		}
		return nil
	}
	if g.Grid != "" {
		return fieldErr(at(gp, "grid"), "sceneformat: %s fogVolume.%s grid name is only valid for OpenVDB (.vdb) grids", where, field)
	}
	nx, ny, nz := g.Resolution[0], g.Resolution[1], g.Resolution[2]
	if nx <= 0 || ny <= 0 || nz <= 0 {
		return fieldErr(at(gp, "resolution"), "sceneformat: %s fogVolume.%s resolution %v must have three positive integers", where, field, g.Resolution)
	}
	if int64(nx) > MaxFogVolumeGridVoxels || int64(ny) > MaxFogVolumeGridVoxels || int64(nz) > MaxFogVolumeGridVoxels {
		return fieldErr(at(gp, "resolution"), "sceneformat: %s fogVolume.%s resolution %v exceeds max %d voxels", where, field, g.Resolution, MaxFogVolumeGridVoxels)
	}
	xy := uint64(nx) * uint64(ny)
	if xy > MaxFogVolumeGridVoxels || xy*uint64(nz) > MaxFogVolumeGridVoxels {
		return fieldErr(at(gp, "resolution"), "sceneformat: %s fogVolume.%s resolution %v exceeds max %d voxels", where, field, g.Resolution, MaxFogVolumeGridVoxels)
	}
	return nil
}

func validateFogVolumeFire(fp []string, where string, f *FogVolumeFireDoc) error {
	if f == nil {
		return nil
	}
	if !isFinite(f.Ignition) || f.Ignition < 0 {
		return fieldErr(at(fp, "ignition"), "sceneformat: %s fogVolume.fire ignition %v must be finite and non-negative", where, f.Ignition)
	}
	if f.Intensity != nil && (!isFinite(*f.Intensity) || *f.Intensity < 0) {
		return fieldErr(at(fp, "intensity"), "sceneformat: %s fogVolume.fire intensity %v must be finite and non-negative", where, *f.Intensity)
	}
	if len(f.EmissionRamp) != 0 {
		if len(f.EmissionRamp) < 2 || len(f.EmissionRamp) > MaxFogVolumeEmissionStops {
			return fieldErr(at(fp, "emissionRamp"), "sceneformat: %s fogVolume.fire emissionRamp must have 2 to %d color stops, got %d", where, MaxFogVolumeEmissionStops, len(f.EmissionRamp))
		}
		for i, c := range f.EmissionRamp {
			if _, err := csscolor.Parse(c); err != nil {
				return fieldErr(at(fp, "emissionRamp"), "sceneformat: %s fogVolume.fire emissionRamp[%d] %q: %w", where, i, c, err)
			}
		}
	}
	return nil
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
	if fv.DensityGrid != nil {
		if fv.Shape != "" && fv.Shape != FogVolumeBox {
			return fieldErr(at(fp, "shape"), "sceneformat: %s fogVolume with densityGrid must use box shape (got %q)", where, fv.Shape)
		}
		if err := validateFogVolumeGrid(at(fp, "densityGrid"), where, "densityGrid", fv.DensityGrid); err != nil {
			return err
		}
	}
	if fv.TemperatureGrid != nil {
		if fv.DensityGrid == nil {
			return fieldErr(at(fp, "temperatureGrid"), "sceneformat: %s fogVolume temperatureGrid requires densityGrid", where)
		}
		if err := validateFogVolumeGrid(at(fp, "temperatureGrid"), where, "temperatureGrid", fv.TemperatureGrid); err != nil {
			return err
		}
		if fv.DensityGrid.EffectiveFormat() != FogVolumeGridOpenVDB && fv.TemperatureGrid.EffectiveFormat() != FogVolumeGridOpenVDB &&
			fv.TemperatureGrid.Resolution != fv.DensityGrid.Resolution {
			return fieldErr(at(fp, "temperatureGrid", "resolution"), "sceneformat: %s fogVolume temperatureGrid resolution %v must match densityGrid resolution %v", where, fv.TemperatureGrid.Resolution, fv.DensityGrid.Resolution)
		}
	}
	if fv.FlameGrid != nil {
		if fv.DensityGrid == nil {
			return fieldErr(at(fp, "flameGrid"), "sceneformat: %s fogVolume flameGrid requires densityGrid", where)
		}
		if err := validateFogVolumeGrid(at(fp, "flameGrid"), where, "flameGrid", fv.FlameGrid); err != nil {
			return err
		}
		if fv.DensityGrid.EffectiveFormat() != FogVolumeGridOpenVDB && fv.FlameGrid.EffectiveFormat() != FogVolumeGridOpenVDB &&
			fv.FlameGrid.Resolution != fv.DensityGrid.Resolution {
			return fieldErr(at(fp, "flameGrid", "resolution"), "sceneformat: %s fogVolume flameGrid resolution %v must match densityGrid resolution %v", where, fv.FlameGrid.Resolution, fv.DensityGrid.Resolution)
		}
	}
	if fv.Fire != nil {
		if fv.DensityGrid == nil || (fv.TemperatureGrid == nil && fv.FlameGrid == nil) {
			return fieldErr(at(fp, "fire"), "sceneformat: %s fogVolume fire requires densityGrid and either temperatureGrid or flameGrid", where)
		}
		if err := validateFogVolumeFire(at(fp, "fire"), where, fv.Fire); err != nil {
			return err
		}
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
