package scenemodel

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

var errNoFogVolumeGridResolver = errors.New("requires a ModelResolver that is also a BytesResolver")

// FogVolumeGridError describes a failure loading or validating a specific grid field
// ("densityGrid", "temperatureGrid", or "flameGrid") on a sceneformat.FogVolumeDoc.
type FogVolumeGridError struct {
	Field string
	Path  string
	Err   error
}

// Error names the grid field and path and the underlying error.
func (e *FogVolumeGridError) Error() string {
	return fmt.Sprintf("fogVolume.%s %q: %v", e.Field, e.Path, e.Err)
}

// Unwrap returns the underlying error.
func (e *FogVolumeGridError) Unwrap() error {
	return e.Err
}

// LoadFogVolumeDensityGrid loads and decodes doc's DensityGrid (and optional TemperatureGrid / FlameGrid)
// into a validated render3d.FogVolumeDensityGrid using readBytes to fetch project-relative asset paths.
// Returns (nil, nil) when doc is nil or doc.DensityGrid is nil.
func LoadFogVolumeDensityGrid(doc *sceneformat.FogVolumeDoc, readBytes func(path string) ([]byte, error)) (*render3d.FogVolumeDensityGrid, error) {
	if doc == nil || doc.DensityGrid == nil {
		return nil, nil
	}
	if readBytes == nil {
		return nil, &FogVolumeGridError{
			Field: "densityGrid",
			Path:  doc.DensityGrid.Path,
			Err:   errNoFogVolumeGridResolver,
		}
	}

	vdbCache := make(map[string]*render3d.OpenVDBFile)
	loadVDB := func(p string) (*render3d.OpenVDBFile, error) {
		if f, ok := vdbCache[p]; ok {
			return f, nil
		}
		data, err := readBytes(p)
		if err != nil {
			return nil, err
		}
		f, err := render3d.LoadOpenVDBBytes(data)
		if err != nil {
			return nil, err
		}
		vdbCache[p] = f
		return f, nil
	}

	densVals, densDims, densBounds, hasVDBBounds, err := loadFogVolumeScalarGrid(
		doc.DensityGrid, "densityGrid", "density", nil, readBytes, loadVDB,
	)
	if err != nil {
		return nil, err
	}

	var refBounds *render3d.OpenVDBBounds
	if hasVDBBounds {
		refBounds = &densBounds
	}

	var tempVals []float32
	if doc.TemperatureGrid != nil {
		tv, tDims, _, _, err := loadFogVolumeScalarGrid(
			doc.TemperatureGrid, "temperatureGrid", "temperature", refBounds, readBytes, loadVDB,
		)
		if err != nil {
			return nil, err
		}
		if tDims != densDims {
			return nil, &FogVolumeGridError{
				Field: "temperatureGrid",
				Path:  doc.TemperatureGrid.Path,
				Err: fmt.Errorf("dimensions %dx%dx%d do not match densityGrid %dx%dx%d",
					tDims[0], tDims[1], tDims[2], densDims[0], densDims[1], densDims[2]),
			}
		}
		tempVals = tv
	}

	if doc.FlameGrid != nil {
		fv, fDims, _, _, err := loadFogVolumeScalarGrid(
			doc.FlameGrid, "flameGrid", "flame", refBounds, readBytes, loadVDB,
		)
		if err != nil {
			return nil, err
		}
		if fDims != densDims {
			return nil, &FogVolumeGridError{
				Field: "flameGrid",
				Path:  doc.FlameGrid.Path,
				Err: fmt.Errorf("dimensions %dx%dx%d do not match densityGrid %dx%dx%d",
					fDims[0], fDims[1], fDims[2], densDims[0], densDims[1], densDims[2]),
			}
		}
		if tempVals == nil {
			tempVals = fv
		} else {
			for i, v := range fv {
				if v > tempVals[i] {
					tempVals[i] = v
				}
			}
		}
	}

	grid := &render3d.FogVolumeDensityGrid{
		NX:          densDims[0],
		NY:          densDims[1],
		NZ:          densDims[2],
		Density:     densVals,
		Temperature: tempVals,
	}
	if err := grid.Validate(); err != nil {
		return nil, &FogVolumeGridError{
			Field: "densityGrid",
			Path:  doc.DensityGrid.Path,
			Err:   err,
		}
	}
	return grid, nil
}

func loadFogVolumeScalarGrid(
	spec *sceneformat.FogVolumeGridDoc,
	field string,
	defaultVDBName string,
	refBounds *render3d.OpenVDBBounds,
	readBytes func(path string) ([]byte, error),
	loadVDB func(path string) (*render3d.OpenVDBFile, error),
) ([]float32, [3]int, render3d.OpenVDBBounds, bool, error) {
	if spec == nil {
		return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, nil
	}
	if spec.EffectiveFormat() == sceneformat.FogVolumeGridOpenVDB {
		vdb, err := loadVDB(spec.Path)
		if err != nil {
			return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, &FogVolumeGridError{Field: field, Path: spec.Path, Err: err}
		}
		g, err := selectOpenVDBScalarGrid(vdb, spec.Grid, defaultVDBName)
		if err != nil {
			return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, &FogVolumeGridError{Field: field, Path: spec.Path, Err: err}
		}
		vals, dims, err := g.DensifyFloat32(refBounds)
		if err != nil {
			return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, &FogVolumeGridError{Field: field, Path: spec.Path, Err: err}
		}
		for i, v := range vals {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
				vals[i] = 0
			}
		}
		bounds := g.Bounds()
		if refBounds != nil {
			bounds = *refBounds
		}
		return vals, dims, bounds, true, nil
	}

	raw, err := readBytes(spec.Path)
	if err != nil {
		return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, &FogVolumeGridError{Field: field, Path: spec.Path, Err: err}
	}
	vals, err := decodeRawFogVolumeGrid(raw, spec)
	if err != nil {
		return nil, [3]int{}, render3d.OpenVDBBounds{Empty: true}, false, &FogVolumeGridError{Field: field, Path: spec.Path, Err: err}
	}
	return vals, spec.Resolution, render3d.OpenVDBBounds{Empty: true}, false, nil
}

func selectOpenVDBScalarGrid(vdb *render3d.OpenVDBFile, explicitName, defaultName string) (*render3d.OpenVDBGrid, error) {
	if vdb == nil || len(vdb.Grids) == 0 {
		return nil, fmt.Errorf("OpenVDB file contains no grids")
	}
	if explicitName != "" {
		g := vdb.Grid(explicitName)
		if g == nil {
			return nil, fmt.Errorf("OpenVDB grid %q not found (available: %s)", explicitName, strings.Join(vdb.GridNames(), ", "))
		}
		if g.ValueType == "" {
			return nil, fmt.Errorf("OpenVDB grid %q has unsupported type %s, want scalar", explicitName, g.GridType)
		}
		if g.ValueType.IsVector() {
			return nil, fmt.Errorf("OpenVDB grid %q has vector type %s, want scalar", explicitName, g.ValueType)
		}
		return g, nil
	}
	scalar := func(g *render3d.OpenVDBGrid) bool {
		return g != nil && g.ValueType != "" && !g.ValueType.IsVector()
	}
	if defaultName != "" {
		if g := vdb.Grid(defaultName); scalar(g) {
			return g, nil
		}
	}
	for _, g := range vdb.Grids {
		if scalar(g) {
			return g, nil
		}
	}
	return nil, fmt.Errorf("OpenVDB file contains no scalar grid (available: %s)", strings.Join(vdb.GridNames(), ", "))
}

func decodeRawFogVolumeGrid(data []byte, spec *sceneformat.FogVolumeGridDoc) ([]float32, error) {
	nx, ny, nz := spec.Resolution[0], spec.Resolution[1], spec.Resolution[2]
	if nx <= 0 || ny <= 0 || nz <= 0 {
		return nil, fmt.Errorf("invalid resolution %v", spec.Resolution)
	}
	if int64(nx) > sceneformat.MaxFogVolumeGridVoxels || int64(ny) > sceneformat.MaxFogVolumeGridVoxels || int64(nz) > sceneformat.MaxFogVolumeGridVoxels {
		return nil, fmt.Errorf("resolution %dx%dx%d exceeds max %d voxels", nx, ny, nz, sceneformat.MaxFogVolumeGridVoxels)
	}
	xy := uint64(nx) * uint64(ny)
	if xy > sceneformat.MaxFogVolumeGridVoxels || xy*uint64(nz) > sceneformat.MaxFogVolumeGridVoxels {
		return nil, fmt.Errorf("resolution %dx%dx%d exceeds max %d voxels", nx, ny, nz, sceneformat.MaxFogVolumeGridVoxels)
	}
	count := int(xy * uint64(nz))

	var elemBytes int
	format := spec.EffectiveFormat()
	switch format {
	case sceneformat.FogVolumeGridRawFloat32:
		elemBytes = 4
	case sceneformat.FogVolumeGridRawUint16:
		elemBytes = 2
	case sceneformat.FogVolumeGridRawUint8:
		elemBytes = 1
	default:
		return nil, fmt.Errorf("unsupported raw grid format %q", format)
	}
	expectedBytes := int64(count) * int64(elemBytes)

	payload, err := decompressRawFogVolumeBytes(data, spec.EffectiveCompression(), expectedBytes)
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) != expectedBytes {
		return nil, fmt.Errorf("raw %s grid has %d bytes, want %d for %dx%dx%d", format, len(payload), expectedBytes, nx, ny, nz)
	}

	out := make([]float32, count)
	switch format {
	case sceneformat.FogVolumeGridRawFloat32:
		for i := range count {
			v := math.Float32frombits(binary.LittleEndian.Uint32(payload[i*4:]))
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, fmt.Errorf("raw_f32 grid contains non-finite value at voxel %d", i)
			}
			if v < 0 {
				v = 0
			}
			out[i] = v
		}
	case sceneformat.FogVolumeGridRawUint16:
		const invU16 = 1.0 / 65535.0
		for i := range count {
			out[i] = float32(binary.LittleEndian.Uint16(payload[i*2:])) * invU16
		}
	case sceneformat.FogVolumeGridRawUint8:
		const invU8 = 1.0 / 255.0
		for i := range count {
			out[i] = float32(payload[i]) * invU8
		}
	}
	return out, nil
}

func decompressRawFogVolumeBytes(data []byte, comp sceneformat.FogVolumeGridCompression, expectedBytes int64) ([]byte, error) {
	switch comp {
	case "", sceneformat.FogVolumeGridCompressNone:
		return data, nil
	case sceneformat.FogVolumeGridCompressGzip:
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("gzip decode: %w", err)
		}
		defer r.Close()
		out, err := io.ReadAll(io.LimitReader(r, expectedBytes+1))
		if err != nil {
			return nil, fmt.Errorf("gzip decode: %w", err)
		}
		if int64(len(out)) > expectedBytes {
			return nil, fmt.Errorf("gzip stream exceeds expected %d bytes", expectedBytes)
		}
		return out, nil
	case sceneformat.FogVolumeGridCompressZlib:
		r, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("zlib decode: %w", err)
		}
		defer r.Close()
		out, err := io.ReadAll(io.LimitReader(r, expectedBytes+1))
		if err != nil {
			return nil, fmt.Errorf("zlib decode: %w", err)
		}
		if int64(len(out)) > expectedBytes {
			return nil, fmt.Errorf("zlib stream exceeds expected %d bytes", expectedBytes)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported compression %q", comp)
	}
}
