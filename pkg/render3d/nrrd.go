package render3d

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidNRRD is wrapped by every error returned by [LoadNRRD],
// [LoadNRRDBytes], [LoadNRRDFS], [NRRDVolume.Validate], and
// [UploadNRRDTexture3D] for malformed, unsupported, or oversized NRRD data.
var ErrInvalidNRRD = errors.New("render3d: invalid NRRD")

const (
	maxNRRDFileBytes    = 128 << 20 // 128 MiB compressed/file read limit
	maxNRRDHeaderBytes  = 1 << 20   // 1 MiB header cap
	maxNRRDVoxels       = 32_000_000
	maxNRRDRawBytes     = 256 << 20 // 256 MiB raw voxel byte cap (e.g. 32M float64)
	maxNRRDDecodedBytes = 128 << 20 // 128 MiB decoded float32 voxel buffer cap
	maxNRRDLineSkip     = 1_000_000
	maxNRRDMetadata     = 4096
)

// NRRDType identifies the original voxel scalar storage type declared by an
// NRRD header's "type:" field.
type NRRDType string

const (
	NRRDInt8    NRRDType = "int8"
	NRRDUint8   NRRDType = "uint8"
	NRRDInt16   NRRDType = "int16"
	NRRDUint16  NRRDType = "uint16"
	NRRDInt32   NRRDType = "int32"
	NRRDUint32  NRRDType = "uint32"
	NRRDFloat32 NRRDType = "float32"
	NRRDFloat64 NRRDType = "float64"
)

// ByteSize returns the width in bytes of one voxel of type t, or 0 if unknown.
func (t NRRDType) ByteSize() int {
	switch t {
	case NRRDInt8, NRRDUint8:
		return 1
	case NRRDInt16, NRRDUint16:
		return 2
	case NRRDInt32, NRRDUint32, NRRDFloat32:
		return 4
	case NRRDFloat64:
		return 8
	default:
		return 0
	}
}

func parseNRRDType(raw string) (NRRDType, bool) {
	norm := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(raw))), " ")
	switch norm {
	case "signed char", "int8", "int8_t":
		return NRRDInt8, true
	case "uchar", "unsigned char", "uint8", "uint8_t":
		return NRRDUint8, true
	case "short", "short int", "signed short", "signed short int", "int16", "int16_t":
		return NRRDInt16, true
	case "ushort", "unsigned short", "unsigned short int", "uint16", "uint16_t":
		return NRRDUint16, true
	case "int", "signed int", "int32", "int32_t":
		return NRRDInt32, true
	case "uint", "unsigned int", "uint32", "uint32_t":
		return NRRDUint32, true
	case "float", "float32":
		return NRRDFloat32, true
	case "double", "float64":
		return NRRDFloat64, true
	default:
		return "", false
	}
}

// NRRDVolume holds a decoded 3D scalar volume from an NRRD (.nrrd/.nhdr) file.
// Voxels are stored in X-fastest order: index = x + Sizes[0]*(y + Sizes[1]*z).
type NRRDVolume struct {
	Version         int
	Sizes           [3]int
	Type            NRRDType
	Spacings        [3]float64
	Space           string
	SpaceOrigin     [3]float64
	HasSpaceOrigin  bool
	SpaceDirections [3][3]float64
	HasSpaceDirs    bool
	Metadata        map[string]string
	// Data holds Sizes[0]*Sizes[1]*Sizes[2] decoded scalar voxel values in float32.
	Data     []float32
	MinValue float32
	MaxValue float32
}

// VoxelCount returns Sizes[0] * Sizes[1] * Sizes[2], or 0 for a nil, invalid,
// or overflowing volume.
func (v *NRRDVolume) VoxelCount() int {
	if v == nil {
		return 0
	}
	c, ok := checkedNRRDVoxelCount(v.Sizes[0], v.Sizes[1], v.Sizes[2])
	if !ok {
		return 0
	}
	return int(c)
}

// Validate checks v's dimensions, voxel buffer length, and spacings.
func (v *NRRDVolume) Validate() error {
	if v == nil {
		return fmt.Errorf("%w: nil volume", ErrInvalidNRRD)
	}
	if v.Sizes[0] <= 0 || v.Sizes[1] <= 0 || v.Sizes[2] <= 0 {
		return fmt.Errorf("%w: dimensions %dx%dx%d must be positive", ErrInvalidNRRD, v.Sizes[0], v.Sizes[1], v.Sizes[2])
	}
	count, ok := checkedNRRDVoxelCount(v.Sizes[0], v.Sizes[1], v.Sizes[2])
	if !ok {
		return fmt.Errorf("%w: dimensions %dx%dx%d exceed limit %d", ErrInvalidNRRD, v.Sizes[0], v.Sizes[1], v.Sizes[2], maxNRRDVoxels)
	}
	if uint64(len(v.Data)) != count {
		return fmt.Errorf("%w: data has %d voxels, want %d", ErrInvalidNRRD, len(v.Data), count)
	}
	for i, sp := range v.Spacings {
		if math.IsNaN(sp) || math.IsInf(sp, 0) || sp <= 0 {
			return fmt.Errorf("%w: spacing[%d] = %v must be finite and positive", ErrInvalidNRRD, i, sp)
		}
	}
	return nil
}

// At returns the scalar value at voxel coordinate (x, y, z), or 0 when out of bounds.
func (v *NRRDVolume) At(x, y, z int) float32 {
	if v == nil || x < 0 || y < 0 || z < 0 || x >= v.Sizes[0] || y >= v.Sizes[1] || z >= v.Sizes[2] {
		return 0
	}
	idx := x + v.Sizes[0]*(y+v.Sizes[1]*z)
	if idx < 0 || idx >= len(v.Data) {
		return 0
	}
	return v.Data[idx]
}

// SampleTrilinear samples v at normalized UVW coordinates in [0, 1]^3 using
// the texel-center convention matching GPU 3D linear filtering (u*dim - 0.5).
func (v *NRRDVolume) SampleTrilinear(u, wV, w float32) float32 {
	if v == nil {
		return 0
	}
	n := v.VoxelCount()
	if n == 0 || len(v.Data) != n {
		return 0
	}
	if !finite(u) {
		u = 0
	}
	if !finite(wV) {
		wV = 0
	}
	if !finite(w) {
		w = 0
	}
	u = clamp01(u)
	wV = clamp01(wV)
	w = clamp01(w)

	fx := u*float32(v.Sizes[0]) - 0.5
	fy := wV*float32(v.Sizes[1]) - 0.5
	fz := w*float32(v.Sizes[2]) - 0.5

	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	z0 := int(math.Floor(float64(fz)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	tz := fz - float32(z0)

	clampAxis := func(i, dim int) int {
		if i < 0 {
			return 0
		}
		if i >= dim {
			return dim - 1
		}
		return i
	}
	ix0, ix1 := clampAxis(x0, v.Sizes[0]), clampAxis(x0+1, v.Sizes[0])
	iy0, iy1 := clampAxis(y0, v.Sizes[1]), clampAxis(y0+1, v.Sizes[1])
	iz0, iz1 := clampAxis(z0, v.Sizes[2]), clampAxis(z0+1, v.Sizes[2])

	read := func(ix, iy, iz int) float32 {
		val := v.Data[ix+v.Sizes[0]*(iy+v.Sizes[1]*iz)]
		if !finite(val) {
			return 0
		}
		return val
	}
	lerp := func(a, b, t float32) float32 { return a + (b-a)*t }

	c000 := read(ix0, iy0, iz0)
	c100 := read(ix1, iy0, iz0)
	c010 := read(ix0, iy1, iz0)
	c110 := read(ix1, iy1, iz0)
	c001 := read(ix0, iy0, iz1)
	c101 := read(ix1, iy0, iz1)
	c011 := read(ix0, iy1, iz1)
	c111 := read(ix1, iy1, iz1)

	c00 := lerp(c000, c100, tx)
	c10 := lerp(c010, c110, tx)
	c01 := lerp(c001, c101, tx)
	c11 := lerp(c011, c111, tx)
	return lerp(lerp(c00, c10, ty), lerp(c01, c11, ty), tz)
}

func (v *NRRDVolume) resolveWindow(minVal, maxVal float32) (float32, float32) {
	if !finite(minVal) || !finite(maxVal) || minVal >= maxVal {
		return v.MinValue, v.MaxValue
	}
	return minVal, maxVal
}

// ToR8 normalizes v's voxels over [minVal, maxVal] into tightly packed uint8
// bytes (Sizes[0]*Sizes[1]*Sizes[2] bytes, suitable for [gpu.FormatR8Unorm]).
// When minVal >= maxVal (e.g. 0, 0), v's [MinValue, MaxValue] range is used.
func (v *NRRDVolume) ToR8(minVal, maxVal float32) ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	lo, hi := v.resolveWindow(minVal, maxVal)
	span := float64(hi) - float64(lo)
	out := make([]byte, len(v.Data))
	if span <= 0 || math.IsNaN(span) || math.IsInf(span, 0) {
		return out, nil
	}
	inv := 255.0 / span
	for i, val := range v.Data {
		if !finite(val) {
			continue
		}
		scaled := (float64(val) - float64(lo)) * inv
		if scaled <= 0 {
			out[i] = 0
		} else if scaled >= 255 {
			out[i] = 255
		} else {
			out[i] = uint8(math.Round(scaled))
		}
	}
	return out, nil
}

// ToR16F packs v's voxels into tightly packed little-endian IEEE-754 float16
// bytes (Sizes[0]*Sizes[1]*Sizes[2]*2 bytes). Non-finite voxels map to 0.
func (v *NRRDVolume) ToR16F() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	out := make([]byte, len(v.Data)*2)
	for i, val := range v.Data {
		if !finite(val) {
			val = 0
		}
		binary.LittleEndian.PutUint16(out[i*2:], float32ToFloat16(val))
	}
	return out, nil
}

// ToRGBA16F packs v's voxels into tightly packed little-endian RGBA16F bytes
// ((val, val, val, 1.0), Sizes[0]*Sizes[1]*Sizes[2]*8 bytes, suitable for
// [gpu.FormatRGBA16Float]). Non-finite voxels map to 0.
func (v *NRRDVolume) ToRGBA16F() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	out := make([]byte, len(v.Data)*8)
	oneH := float32ToFloat16(1.0)
	for i, val := range v.Data {
		if !finite(val) {
			val = 0
		}
		h := float32ToFloat16(val)
		off := i * 8
		binary.LittleEndian.PutUint16(out[off+0:], h)
		binary.LittleEndian.PutUint16(out[off+2:], h)
		binary.LittleEndian.PutUint16(out[off+4:], h)
		binary.LittleEndian.PutUint16(out[off+6:], oneH)
	}
	return out, nil
}

// ToR32F packs v's voxels into tightly packed little-endian IEEE-754 float32
// bytes (Sizes[0]*Sizes[1]*Sizes[2]*4 bytes, suitable for [gpu.FormatR32Float]).
// Non-finite voxels map to 0.
func (v *NRRDVolume) ToR32F() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	out := make([]byte, len(v.Data)*4)
	for i, val := range v.Data {
		if !finite(val) {
			val = 0
		}
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(val))
	}
	return out, nil
}

// ToDensityGrid normalizes v over [minVal, maxVal] (auto-ranging when
// minVal >= maxVal) into a [FogVolumeDensityGrid] with densities in [0, 1].
func (v *NRRDVolume) ToDensityGrid(minVal, maxVal float32) (*FogVolumeDensityGrid, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	lo, hi := v.resolveWindow(minVal, maxVal)
	span := float64(hi) - float64(lo)
	dens := make([]float32, len(v.Data))
	if span > 0 && !math.IsNaN(span) && !math.IsInf(span, 0) {
		inv := 1.0 / span
		for i, val := range v.Data {
			if !finite(val) {
				continue
			}
			dens[i] = clamp01(float32((float64(val) - float64(lo)) * inv))
		}
	}
	return &FogVolumeDensityGrid{
		NX:      v.Sizes[0],
		NY:      v.Sizes[1],
		NZ:      v.Sizes[2],
		Density: dens,
	}, nil
}

// NRRDUploadOptions configures [UploadNRRDTexture3D].
type NRRDUploadOptions struct {
	// Label names the GPU 3D texture in capture tools.
	Label string
	// Format selects the GPU 3D texture format: [gpu.FormatUndefined] defaults
	// to [gpu.FormatR8Unorm]; [gpu.FormatR8Unorm], [gpu.FormatRGBA16Float], and
	// [gpu.FormatR32Float] are supported.
	Format gpu.TextureFormat
	// MinValue and MaxValue configure the normalization window when uploading
	// as [gpu.FormatR8Unorm]. When MinValue >= MaxValue, vol's [MinValue, MaxValue]
	// range is used.
	MinValue float32
	MaxValue float32
	// Retained keeps a CPU copy in NSGo for device-loss recovery.
	Retained bool
}

// UploadNRRDTexture3D creates a [gpu.Dim3D] texture on dev scoped to cx and uploads vol's scalar voxels. Returns [gpu.ErrUnsupported] when dev.SupportsTexture3D() is false or dev's samplers cannot read opts.Format.
func UploadNRRDTexture3D(cx *core.Scope, dev *gpu.Device, vol *NRRDVolume, opts NRRDUploadOptions) (*gpu.Texture, error) {
	if err := vol.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !dev.SupportsTexture3D() {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 3D textures are not supported on this device (Device.SupportsTexture3D is false)"}
	}

	format := opts.Format
	if format == gpu.FormatUndefined {
		format = gpu.FormatR8Unorm
	}

	var (
		data []byte
		bpp  int
		err  error
	)
	switch format {
	case gpu.FormatR8Unorm:
		data, err = vol.ToR8(opts.MinValue, opts.MaxValue)
		bpp = 1
	case gpu.FormatRGBA16Float:
		if !dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: FormatRGBA16Float is not supported on this device"}
		}
		data, err = vol.ToRGBA16F()
		bpp = 8
	case gpu.FormatR32Float:
		if !samplerReadsFormat(dev, gpu.FormatR32Float) {
			return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: samplers cannot read FormatR32Float on this device"}
		}
		data, err = vol.ToR32F()
		bpp = 4
	default:
		return nil, fmt.Errorf("%w: unsupported 3D upload format %s", ErrInvalidNRRD, format)
	}
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.nrrd.volume3d"
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim3D,
		Width:     uint32(vol.Sizes[0]),
		Height:    uint32(vol.Sizes[1]),
		Depth:     uint32(vol.Sizes[2]),
		MipLevels: 1,
		Format:    format,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: tex,
		Width:   uint32(vol.Sizes[0]),
		Height:  uint32(vol.Sizes[1]),
		Depth:   uint32(vol.Sizes[2]),
	}, data, gpu.DataLayout{
		BytesPerRow:  uint32(vol.Sizes[0] * bpp),
		RowsPerImage: uint32(vol.Sizes[1]),
	})
	return tex, nil
}

// --- NRRD Loader Entry Points ---

// LoadNRRD reads and decodes an NRRD (NRRD0001–NRRD0005) 3D scalar volume from r.
// Detached data files ("data file:") require [LoadNRRDFS].
func LoadNRRD(r io.Reader) (*NRRDVolume, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidNRRD)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxNRRDFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read: %w", ErrInvalidNRRD, err)
	}
	if len(data) > maxNRRDFileBytes {
		return nil, fmt.Errorf("%w: input exceeds %d byte limit", ErrInvalidNRRD, maxNRRDFileBytes)
	}
	return decodeNRRD(data, nil, "")
}

// LoadNRRDBytes decodes an NRRD (NRRD0001–NRRD0005) 3D scalar volume from data.
// Detached data files ("data file:") require [LoadNRRDFS].
func LoadNRRDBytes(data []byte) (*NRRDVolume, error) {
	if len(data) > maxNRRDFileBytes {
		return nil, fmt.Errorf("%w: input exceeds %d byte limit", ErrInvalidNRRD, maxNRRDFileBytes)
	}
	return decodeNRRD(data, nil, "")
}

// LoadNRRDFS reads and decodes an NRRD (.nrrd or detached .nhdr) 3D scalar
// volume at path from fsys, resolving detached data files safely relative to
// path via fsys.
func LoadNRRDFS(fsys fs.FS, path string) (*NRRDVolume, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: nil fs.FS", ErrInvalidNRRD)
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedNRRDFS(fsys, cleanPath, maxNRRDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrInvalidNRRD, path, err)
	}
	return decodeNRRD(data, fsys, cleanPath)
}

func readBoundedNRRDFS(fsys fs.FS, path string, limit uint64) ([]byte, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) > limit {
		return nil, fmt.Errorf("file %q exceeds %d byte limit", path, limit)
	}
	return data, nil
}

func checkedNRRDVoxelCount(nx, ny, nz int) (uint64, bool) {
	if nx <= 0 || ny <= 0 || nz <= 0 {
		return 0, false
	}
	a, b, c := uint64(nx), uint64(ny), uint64(nz)
	if a > maxNRRDVoxels || b > maxNRRDVoxels || c > maxNRRDVoxels {
		return 0, false
	}
	ab := a * b
	if ab > maxNRRDVoxels {
		return 0, false
	}
	abc := ab * c
	if abc > maxNRRDVoxels {
		return 0, false
	}
	return abc, true
}

type nrrdEncoding int

const (
	nrrdEncUnknown nrrdEncoding = iota
	nrrdEncRaw
	nrrdEncGzip
	nrrdEncASCII
)

type nrrdHeader struct {
	version         int
	dataType        NRRDType
	dimension       int
	sizes           []int
	encoding        nrrdEncoding
	endian          string // "little", "big", ""
	spacings        []float64
	hasSpacings     bool
	space           string
	spaceOrigin     [3]float64
	hasSpaceOrigin  bool
	spaceDirs       [][3]float64
	spaceDirNone    []bool
	hasSpaceDirs    bool
	dataFile        string
	byteSkip        int
	hasByteSkip     bool
	lineSkip        int
	metadata        map[string]string
	bodyOffset      int
	hasAttachedBody bool
}

func parseNRRDHeader(data []byte) (*nrrdHeader, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty input", ErrInvalidNRRD)
	}
	limit := min(len(data), maxNRRDHeaderBytes)
	hdr := &nrrdHeader{
		metadata: map[string]string{},
	}

	off := 0
	lineNum := 0
	foundBlank := false

	for off < limit {
		nl := bytes.IndexByte(data[off:limit], '\n')
		var rawLine []byte
		var nextOff int
		if nl < 0 {
			if limit < len(data) {
				return nil, fmt.Errorf("%w: header exceeds %d byte limit", ErrInvalidNRRD, maxNRRDHeaderBytes)
			}
			rawLine = data[off:limit]
			nextOff = limit
		} else {
			rawLine = data[off : off+nl]
			nextOff = off + nl + 1
		}
		lineNum++
		off = nextOff
		if len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\r' {
			rawLine = rawLine[:len(rawLine)-1]
		}
		line := string(rawLine)

		if lineNum == 1 {
			if len(line) != 8 || !strings.HasPrefix(line, "NRRD000") || line[7] < '1' || line[7] > '5' {
				return nil, fmt.Errorf("%w: line 1: invalid NRRD magic %q (want NRRD0001..NRRD0005)", ErrInvalidNRRD, line)
			}
			hdr.version = int(line[7] - '0')
			continue
		}

		if line == "" {
			hdr.bodyOffset = off
			hdr.hasAttachedBody = true
			foundBlank = true
			break
		}
		if strings.HasPrefix(line, "#") {
			continue
		}

		// Check metadata key:=value before field: value.
		if kvIdx := strings.Index(line, ":="); kvIdx > 0 {
			// Only treat as key:=value if no ": " field separator appears earlier.
			fIdx := strings.Index(line, ": ")
			if fIdx < 0 || kvIdx < fIdx {
				if len(hdr.metadata) >= maxNRRDMetadata {
					return nil, fmt.Errorf("%w: line %d: metadata entry count exceeds limit %d", ErrInvalidNRRD, lineNum, maxNRRDMetadata)
				}
				k := strings.TrimSpace(line[:kvIdx])
				v := strings.TrimSpace(line[kvIdx+2:])
				hdr.metadata[k] = v
				continue
			}
		}

		colonIdx := strings.IndexByte(line, ':')
		if colonIdx <= 0 {
			return nil, fmt.Errorf("%w: line %d: malformed header line %q", ErrInvalidNRRD, lineNum, line)
		}
		field := strings.ToLower(strings.TrimSpace(line[:colonIdx]))
		val := strings.TrimSpace(line[colonIdx+1:])

		switch field {
		case "type":
			dt, ok := parseNRRDType(val)
			if !ok {
				return nil, fmt.Errorf("%w: line %d: unsupported NRRD type %q", ErrInvalidNRRD, lineNum, val)
			}
			hdr.dataType = dt
		case "dimension":
			d, err := strconv.Atoi(val)
			if err != nil || (d != 3 && d != 4) {
				return nil, fmt.Errorf("%w: line %d: unsupported dimension %q (want 3D scalar volume)", ErrInvalidNRRD, lineNum, val)
			}
			hdr.dimension = d
		case "sizes":
			toks := strings.Fields(val)
			if len(toks) != 3 && len(toks) != 4 {
				return nil, fmt.Errorf("%w: line %d: sizes expects 3 or 4 positive integers, got %d", ErrInvalidNRRD, lineNum, len(toks))
			}
			hdr.sizes = make([]int, len(toks))
			for i, tok := range toks {
				n, err := strconv.ParseInt(tok, 10, 64)
				if err != nil || n <= 0 || n > maxNRRDVoxels {
					return nil, fmt.Errorf("%w: line %d: invalid size %q", ErrInvalidNRRD, lineNum, tok)
				}
				hdr.sizes[i] = int(n)
			}
		case "encoding":
			switch strings.ToLower(val) {
			case "raw":
				hdr.encoding = nrrdEncRaw
			case "gzip", "gz":
				hdr.encoding = nrrdEncGzip
			case "ascii", "txt", "text":
				hdr.encoding = nrrdEncASCII
			default:
				return nil, fmt.Errorf("%w: line %d: unsupported encoding %q", ErrInvalidNRRD, lineNum, val)
			}
		case "endian":
			low := strings.ToLower(val)
			if low != "little" && low != "big" {
				return nil, fmt.Errorf("%w: line %d: invalid endian %q", ErrInvalidNRRD, lineNum, val)
			}
			hdr.endian = low
		case "spacings":
			toks := strings.Fields(val)
			if len(toks) != 3 && len(toks) != 4 {
				return nil, fmt.Errorf("%w: line %d: spacings count %d invalid", ErrInvalidNRRD, lineNum, len(toks))
			}
			hdr.spacings = make([]float64, len(toks))
			for i, tok := range toks {
				if strings.EqualFold(tok, "nan") {
					hdr.spacings[i] = math.NaN()
					continue
				}
				f, err := strconv.ParseFloat(tok, 64)
				if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
					return nil, fmt.Errorf("%w: line %d: invalid spacing %q", ErrInvalidNRRD, lineNum, tok)
				}
				hdr.spacings[i] = f
			}
			hdr.hasSpacings = true
		case "space":
			hdr.space = val
		case "space origin":
			v3, err := parseNRRDVec3Tuple(val)
			if err != nil {
				return nil, fmt.Errorf("%w: line %d: invalid space origin: %w", ErrInvalidNRRD, lineNum, err)
			}
			hdr.spaceOrigin = v3
			hdr.hasSpaceOrigin = true
		case "space directions":
			toks, err := tokenizeNRRDSpaceDirections(val)
			if err != nil {
				return nil, fmt.Errorf("%w: line %d: %w", ErrInvalidNRRD, lineNum, err)
			}
			if len(toks) != 3 && len(toks) != 4 {
				return nil, fmt.Errorf("%w: line %d: space directions expects 3 or 4 entries, got %d", ErrInvalidNRRD, lineNum, len(toks))
			}
			hdr.spaceDirs = make([][3]float64, len(toks))
			hdr.spaceDirNone = make([]bool, len(toks))
			for i, tok := range toks {
				if strings.EqualFold(tok, "none") {
					hdr.spaceDirNone[i] = true
					continue
				}
				v3, err := parseNRRDVec3Tuple(tok)
				if err != nil {
					return nil, fmt.Errorf("%w: line %d: invalid space direction %q: %w", ErrInvalidNRRD, lineNum, tok, err)
				}
				hdr.spaceDirs[i] = v3
			}
			hdr.hasSpaceDirs = true
		case "data file", "datafile":
			if val == "" {
				return nil, fmt.Errorf("%w: line %d: empty data file", ErrInvalidNRRD, lineNum)
			}
			hdr.dataFile = val
		case "byte skip", "byteskip":
			bs, err := strconv.Atoi(val)
			if err != nil || bs < -1 {
				return nil, fmt.Errorf("%w: line %d: invalid byte skip %q", ErrInvalidNRRD, lineNum, val)
			}
			hdr.byteSkip = bs
			hdr.hasByteSkip = true
		case "line skip", "lineskip":
			ls, err := strconv.Atoi(val)
			if err != nil || ls < 0 || ls > maxNRRDLineSkip {
				return nil, fmt.Errorf("%w: line %d: invalid line skip %q", ErrInvalidNRRD, lineNum, val)
			}
			hdr.lineSkip = ls
		case "content", "kinds", "labels", "units", "centers", "thicknesses",
			"axis mins", "axismins", "axis maxs", "axismaxs", "min", "max",
			"old min", "oldmin", "old max", "oldmax", "space dimension",
			"space units", "measurement frame", "sample units", "number", "block size", "blocksize":
			// Valid standard NRRD descriptive fields ignored for scalar voxel decoding.
		default:
			return nil, fmt.Errorf("%w: line %d: unrecognized NRRD field %q", ErrInvalidNRRD, lineNum, field)
		}
	}

	if !foundBlank && hdr.dataFile == "" {
		return nil, fmt.Errorf("%w: missing blank line separating header and data", ErrInvalidNRRD)
	}
	if hdr.dataType == "" {
		return nil, fmt.Errorf("%w: missing required type field", ErrInvalidNRRD)
	}
	if hdr.dimension == 0 {
		return nil, fmt.Errorf("%w: missing required dimension field", ErrInvalidNRRD)
	}
	if len(hdr.sizes) != hdr.dimension {
		return nil, fmt.Errorf("%w: sizes count (%d) does not match dimension (%d)", ErrInvalidNRRD, len(hdr.sizes), hdr.dimension)
	}
	if hdr.encoding == nrrdEncUnknown {
		return nil, fmt.Errorf("%w: missing required encoding field", ErrInvalidNRRD)
	}
	if hdr.encoding != nrrdEncASCII && hdr.dataType.ByteSize() > 1 && hdr.endian == "" {
		return nil, fmt.Errorf("%w: missing required endian field for multi-byte type %s", ErrInvalidNRRD, hdr.dataType)
	}
	return hdr, nil
}

func tokenizeNRRDSpaceDirections(val string) ([]string, error) {
	var toks []string
	n := len(val)
	pos := 0
	for pos < n {
		for pos < n && isNRRDWhitespace(val[pos]) {
			pos++
		}
		if pos >= n {
			break
		}
		if val[pos] == '(' {
			start := pos
			pos++
			for pos < n && val[pos] != ')' {
				if val[pos] == '(' {
					return nil, fmt.Errorf("nested '(' in space directions %q", val)
				}
				pos++
			}
			if pos >= n {
				return nil, fmt.Errorf("unclosed '(' in space directions %q", val)
			}
			pos++ // include ')'
			toks = append(toks, val[start:pos])
		} else {
			start := pos
			for pos < n && !isNRRDWhitespace(val[pos]) && val[pos] != '(' {
				pos++
			}
			toks = append(toks, val[start:pos])
		}
		if len(toks) > 4 {
			return nil, fmt.Errorf("too many entries in space directions %q", val)
		}
	}
	return toks, nil
}

func parseNRRDVec3Tuple(s string) ([3]float64, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return [3]float64{}, fmt.Errorf("expected (x,y,z) tuple, got %q", s)
	}
	parts := strings.Split(s[1:len(s)-1], ",")
	if len(parts) != 3 {
		return [3]float64{}, fmt.Errorf("expected 3 components in %q, got %d", s, len(parts))
	}
	var out [3]float64
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return [3]float64{}, fmt.Errorf("invalid vector component %q", p)
		}
		out[i] = v
	}
	return out, nil
}

func resolveNRRDDetachedPath(basePath, rawRef string) (string, error) {
	ref := strings.ReplaceAll(strings.TrimSpace(rawRef), `\`, "/")
	if ref == "" {
		return "", errors.New("empty detached data file")
	}
	if strings.EqualFold(ref, "LIST") || strings.Contains(ref, "%") || strings.ContainsAny(ref, " \t") {
		return "", fmt.Errorf("multi-file detached NRRD data file %q is not supported", rawRef)
	}
	if strings.HasPrefix(ref, "/") || strings.Contains(ref, ":") {
		return "", fmt.Errorf("detached data file %q is not a relative path", rawRef)
	}
	baseDir := ""
	if basePath != "" {
		baseDir = pathpkg.Dir(pathpkg.Clean(basePath))
	}
	joined := pathpkg.Clean(pathpkg.Join(baseDir, ref))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || !fs.ValidPath(joined) {
		return "", fmt.Errorf("detached data file %q escapes filesystem root", rawRef)
	}
	return joined, nil
}

func decodeNRRD(data []byte, fsys fs.FS, path string) (*NRRDVolume, error) {
	hdr, err := parseNRRDHeader(data)
	if err != nil {
		return nil, err
	}

	// Validate 3D scalar grid (or 4D with a singleton size-1 channel axis).
	spatialIdx := [3]int{0, 1, 2}
	if hdr.dimension == 4 {
		switch {
		case hdr.sizes[0] == 1:
			spatialIdx = [3]int{1, 2, 3}
		case hdr.sizes[3] == 1:
			spatialIdx = [3]int{0, 1, 2}
		default:
			return nil, fmt.Errorf("%w: 4D NRRD volume %v is not a single-channel 3D scalar grid", ErrInvalidNRRD, hdr.sizes)
		}
	}
	sizes := [3]int{
		hdr.sizes[spatialIdx[0]],
		hdr.sizes[spatialIdx[1]],
		hdr.sizes[spatialIdx[2]],
	}
	voxelCount, ok := checkedNRRDVoxelCount(sizes[0], sizes[1], sizes[2])
	if !ok {
		return nil, fmt.Errorf("%w: volume dimensions %dx%dx%d exceed voxel limit %d", ErrInvalidNRRD, sizes[0], sizes[1], sizes[2], maxNRRDVoxels)
	}
	if voxelCount*4 > maxNRRDDecodedBytes {
		return nil, fmt.Errorf("%w: decoded volume exceeds %d byte limit", ErrInvalidNRRD, maxNRRDDecodedBytes)
	}
	elemSize := uint64(hdr.dataType.ByteSize())
	if elemSize == 0 || voxelCount > maxNRRDRawBytes/elemSize {
		return nil, fmt.Errorf("%w: raw volume size exceeds %d byte limit", ErrInvalidNRRD, maxNRRDRawBytes)
	}
	expectedRawBytes := voxelCount * elemSize

	// Obtain payload bytes (attached or detached).
	var payload []byte
	if hdr.dataFile != "" {
		if fsys == nil {
			return nil, fmt.Errorf("%w: detached data file %q requires LoadNRRDFS", ErrInvalidNRRD, hdr.dataFile)
		}
		detPath, err := resolveNRRDDetachedPath(path, hdr.dataFile)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidNRRD, err)
		}
		payload, err = readBoundedNRRDFS(fsys, detPath, maxNRRDFileBytes)
		if err != nil {
			return nil, fmt.Errorf("%w: read detached data file %s: %w", ErrInvalidNRRD, detPath, err)
		}
	} else {
		payload = data[hdr.bodyOffset:]
	}

	// Apply optional line skip before data decoding.
	if hdr.lineSkip > 0 {
		for range hdr.lineSkip {
			nl := bytes.IndexByte(payload, '\n')
			if nl < 0 {
				return nil, fmt.Errorf("%w: truncated data during line skip", ErrInvalidNRRD)
			}
			payload = payload[nl+1:]
		}
	}
	if hdr.hasByteSkip {
		if hdr.byteSkip >= 0 {
			if hdr.byteSkip > len(payload) {
				return nil, fmt.Errorf("%w: byte skip %d exceeds payload size %d", ErrInvalidNRRD, hdr.byteSkip, len(payload))
			}
			payload = payload[hdr.byteSkip:]
		} else if hdr.byteSkip == -1 {
			if hdr.encoding != nrrdEncRaw {
				return nil, fmt.Errorf("%w: byte skip -1 is only supported for raw encoding", ErrInvalidNRRD)
			}
			if uint64(len(payload)) < expectedRawBytes {
				return nil, fmt.Errorf("%w: raw payload has %d bytes, need %d for byte skip -1", ErrInvalidNRRD, len(payload), expectedRawBytes)
			}
			payload = payload[uint64(len(payload))-expectedRawBytes:]
		}
	}

	var voxels []float32
	switch hdr.encoding {
	case nrrdEncRaw:
		if uint64(len(payload)) < expectedRawBytes {
			return nil, fmt.Errorf("%w: truncated raw payload: got %d bytes, need %d", ErrInvalidNRRD, len(payload), expectedRawBytes)
		}
		voxels = make([]float32, voxelCount)
		decodeNRRDBinaryVoxels(payload[:expectedRawBytes], hdr.dataType, hdr.endian, voxels)

	case nrrdEncGzip:
		gz, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("%w: invalid gzip stream: %w", ErrInvalidNRRD, err)
		}
		voxels, err = decodeNRRDGzipStreaming(gz, hdr.dataType, hdr.endian, voxelCount, expectedRawBytes)
		closeErr := gz.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidNRRD, err)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("%w: gzip checksum/footer error: %w", ErrInvalidNRRD, closeErr)
		}

	case nrrdEncASCII:
		// Minimum valid ASCII encoding for N values is at least 2*N - 1 bytes
		// (1 digit per value separated by 1 whitespace byte).
		if uint64(len(payload)) < 2*voxelCount-1 {
			return nil, fmt.Errorf("%w: truncated ASCII payload for %d voxels", ErrInvalidNRRD, voxelCount)
		}
		voxels, err = decodeNRRDASCIIVoxels(payload, hdr.dataType, voxelCount)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidNRRD, err)
		}
	}

	spacings := [3]float64{1, 1, 1}
	var spaceDirs [3][3]float64
	hasSpaceDirs := false
	if hdr.hasSpaceDirs && len(hdr.spaceDirs) == hdr.dimension {
		allSpatial := true
		for i := range 3 {
			si := spatialIdx[i]
			if hdr.spaceDirNone[si] {
				allSpatial = false
				break
			}
			d := hdr.spaceDirs[si]
			spaceDirs[i] = d
			norm := math.Sqrt(d[0]*d[0] + d[1]*d[1] + d[2]*d[2])
			if norm > 0 {
				spacings[i] = norm
			}
		}
		hasSpaceDirs = allSpatial
	}
	if hdr.hasSpacings && len(hdr.spacings) == hdr.dimension {
		for i := range 3 {
			sp := hdr.spacings[spatialIdx[i]]
			if !math.IsNaN(sp) && !math.IsInf(sp, 0) && sp > 0 {
				spacings[i] = sp
			}
		}
	}

	var minV, maxV float32
	hasFinite := false
	for _, v := range voxels {
		if !finite(v) {
			continue
		}
		if !hasFinite {
			minV, maxV, hasFinite = v, v, true
		} else {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}

	var meta map[string]string
	if len(hdr.metadata) > 0 {
		meta = hdr.metadata
	}

	return &NRRDVolume{
		Version:         hdr.version,
		Sizes:           sizes,
		Type:            hdr.dataType,
		Spacings:        spacings,
		Space:           hdr.space,
		SpaceOrigin:     hdr.spaceOrigin,
		HasSpaceOrigin:  hdr.hasSpaceOrigin,
		SpaceDirections: spaceDirs,
		HasSpaceDirs:    hasSpaceDirs,
		Metadata:        meta,
		Data:            voxels,
		MinValue:        minV,
		MaxValue:        maxV,
	}, nil
}

func decodeNRRDBinaryVoxels(raw []byte, dt NRRDType, endian string, dst []float32) {
	var order binary.ByteOrder = binary.LittleEndian
	if endian == "big" {
		order = binary.BigEndian
	}
	switch dt {
	case NRRDInt8:
		for i, b := range raw {
			dst[i] = float32(int8(b))
		}
	case NRRDUint8:
		for i, b := range raw {
			dst[i] = float32(b)
		}
	case NRRDInt16:
		for i := range dst {
			dst[i] = float32(int16(order.Uint16(raw[i*2:])))
		}
	case NRRDUint16:
		for i := range dst {
			dst[i] = float32(order.Uint16(raw[i*2:]))
		}
	case NRRDInt32:
		for i := range dst {
			dst[i] = float32(int32(order.Uint32(raw[i*4:])))
		}
	case NRRDUint32:
		for i := range dst {
			dst[i] = float32(order.Uint32(raw[i*4:]))
		}
	case NRRDFloat32:
		for i := range dst {
			dst[i] = math.Float32frombits(order.Uint32(raw[i*4:]))
		}
	case NRRDFloat64:
		for i := range dst {
			dst[i] = float32(math.Float64frombits(order.Uint64(raw[i*8:])))
		}
	}
}

// decodeNRRDGzipStreaming decodes gzip-compressed NRRD voxels directly from gz
// in 64 KiB chunks so truncated inputs never pre-allocate huge slices and large
// volumes avoid holding both raw bytes and float32 voxels simultaneously.
func decodeNRRDGzipStreaming(gz io.Reader, dt NRRDType, endian string, voxelCount, expectedRawBytes uint64) ([]float32, error) {
	elemSize := dt.ByteSize()
	const chunkBytes = 64 << 10 // divisible by 1, 2, 4, and 8
	buf := make([]byte, chunkBytes)
	scratch := make([]float32, chunkBytes/elemSize)
	initCap := min(voxelCount, 4096)
	voxels := make([]float32, 0, initCap)

	lr := io.LimitReader(gz, int64(expectedRawBytes)+1)
	var totalRaw uint64
	rem := 0

	for {
		n, readErr := lr.Read(buf[rem:])
		if n > 0 {
			totalRaw += uint64(n)
			if totalRaw > expectedRawBytes {
				return nil, fmt.Errorf("gzip payload exceeds expected %d uncompressed bytes", expectedRawBytes)
			}
			avail := rem + n
			complete := avail / elemSize
			if complete > 0 {
				rawLen := complete * elemSize
				dst := scratch[:complete]
				decodeNRRDBinaryVoxels(buf[:rawLen], dt, endian, dst)
				voxels = append(voxels, dst...)
				leftover := avail - rawLen
				copy(buf[:leftover], buf[rawLen:avail])
				rem = leftover
			} else {
				rem = avail
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("decompress gzip: %w", readErr)
		}
	}
	if totalRaw < expectedRawBytes || rem != 0 || uint64(len(voxels)) != voxelCount {
		return nil, fmt.Errorf("truncated gzip payload: decoded %d bytes, need %d", totalRaw, expectedRawBytes)
	}
	return voxels, nil
}

func decodeNRRDASCIIVoxels(payload []byte, dt NRRDType, voxelCount uint64) ([]float32, error) {
	pos := 0
	n := len(payload)
	nextToken := func() (string, bool) {
		for pos < n && isNRRDWhitespace(payload[pos]) {
			pos++
		}
		if pos >= n {
			return "", false
		}
		start := pos
		for pos < n && !isNRRDWhitespace(payload[pos]) {
			pos++
		}
		return string(payload[start:pos]), true
	}

	initCap := min(voxelCount, 4096)
	dst := make([]float32, 0, initCap)

	for i := range voxelCount {
		tok, ok := nextToken()
		if !ok {
			return nil, fmt.Errorf("truncated ASCII data at voxel %d of %d", i, voxelCount)
		}
		var v float32
		switch dt {
		case NRRDInt8:
			iv, err := strconv.ParseInt(tok, 10, 8)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid int8 %q", i, tok)
			}
			v = float32(iv)
		case NRRDUint8:
			uv, err := strconv.ParseUint(tok, 10, 8)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid uint8 %q", i, tok)
			}
			v = float32(uv)
		case NRRDInt16:
			iv, err := strconv.ParseInt(tok, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid int16 %q", i, tok)
			}
			v = float32(iv)
		case NRRDUint16:
			uv, err := strconv.ParseUint(tok, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid uint16 %q", i, tok)
			}
			v = float32(uv)
		case NRRDInt32:
			iv, err := strconv.ParseInt(tok, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid int32 %q", i, tok)
			}
			v = float32(iv)
		case NRRDUint32:
			uv, err := strconv.ParseUint(tok, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid uint32 %q", i, tok)
			}
			v = float32(uv)
		case NRRDFloat32:
			fv, err := strconv.ParseFloat(tok, 32)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid float32 %q", i, tok)
			}
			v = float32(fv)
		case NRRDFloat64:
			fv, err := strconv.ParseFloat(tok, 64)
			if err != nil {
				return nil, fmt.Errorf("voxel %d: invalid float64 %q", i, tok)
			}
			v = float32(fv)
		}
		dst = append(dst, v)
	}
	return dst, nil
}

func isNRRDWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
