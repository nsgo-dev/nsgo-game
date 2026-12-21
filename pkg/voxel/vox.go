package voxel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrInvalidVox is wrapped by errors returned when parsing malformed or
// unsupported MagicaVoxel .vox data.
var ErrInvalidVox = errors.New("voxel: invalid vox file")

const (
	voxMagic             = "VOX "
	voxMainChunkID       = "MAIN"
	voxMaxFileBytes      = 256 << 20 // 256 MiB stream limit for LoadVox
	voxMaxModelDim       = 2048      // per-axis model dimension guard
	voxMaxDictEntries    = 1024      // per-DICT key-value entry cap
	voxMaxStringBytes    = 64 << 10  // 64 KiB per-STRING cap
	voxMaxSceneNodes     = 65536     // total scene graph nodes / frames / children cap
	voxMaxSceneDepth     = 64        // maximum scene graph recursion depth
	voxMaxSceneInstances = 65536     // maximum expanded shape instances (guards DAG bombs)
	voxMaxSceneVisits    = voxMaxSceneInstances * 4
	voxMaxWorldVoxels    = 16_000_000
	voxMaxWorldChunks    = 16384
	voxMaxAllocatedSlots = 32 << 20 // 32M BlockID slots (~64 MiB) caps dense chunk scratch across all ChunkSize values
	voxMaxVerticalSpan   = 8192     // maximum world Y span in voxels (prevents sky-light column OOM)
	voxMaxCoordAbs       = 1 << 24  // prevents chunk shift overflow from extreme _t translations
	voxIdentityRotByte   = 4        // row0=0 (+), row1=1 (+), row2=2 (+)
	voxVersion150        = 150
	voxVersion200        = 200
)

// VoxMaterialKind identifies the MagicaVoxel MATL material type.
type VoxMaterialKind string

const (
	VoxDiffuse VoxMaterialKind = "_diffuse"
	VoxMetal   VoxMaterialKind = "_metal"
	VoxGlass   VoxMaterialKind = "_glass"
	VoxEmit    VoxMaterialKind = "_emit"
	VoxBlend   VoxMaterialKind = "_blend"
	VoxMedia   VoxMaterialKind = "_media"
)

// VoxMaterial describes the MagicaVoxel MATL material properties for one
// palette entry (1..255).
type VoxMaterial struct {
	// ID is the MagicaVoxel palette/material index (1..255).
	ID uint8
	// Defined reports whether an explicit MATL chunk was present for this ID.
	Defined bool
	// Kind is the MagicaVoxel material type (_diffuse, _metal, _glass, _emit,
	// _blend, _media). Defaults to VoxDiffuse when omitted.
	Kind VoxMaterialKind
	// Weight is the MagicaVoxel _weight blend factor in [0, 1].
	Weight float32
	// Roughness is the MagicaVoxel _rough surface roughness factor in [0, 1].
	Roughness float32
	// Specular is the MagicaVoxel _spec specular factor in [0, 1].
	Specular float32
	// IOR is the MagicaVoxel _ior parameter.
	IOR float32
	// RefractiveIndex is the MagicaVoxel _ri refractive index (typically 1 + _ior).
	RefractiveIndex float32
	// Attenuation is the MagicaVoxel _att absorption/attenuation factor.
	Attenuation float32
	// Flux is the MagicaVoxel _flux emission radiant power parameter.
	Flux float32
	// Emit is the MagicaVoxel _emit emission intensity factor in [0, 1].
	Emit float32
	// Metal is the MagicaVoxel _metal metallic factor in [0, 1].
	Metal float32
	// Alpha is the MagicaVoxel _alpha glass/media transparency factor in [0, 1].
	Alpha float32
	// LDR is the MagicaVoxel _ldr low dynamic range emission blend in [0, 1].
	LDR float32
	// HasRoughness reports whether _rough was explicitly present in MATL.
	HasRoughness bool
	// HasMetal reports whether _metal was explicitly present in MATL.
	HasMetal bool
	// HasEmit reports whether _emit was explicitly present in MATL.
	HasEmit bool
	// HasAlpha reports whether _alpha was explicitly present in MATL.
	HasAlpha bool
	// Properties holds all raw key-value entries from the MATL DICT chunk.
	Properties map[string]string
}

// EffectiveMetallic returns the clamped [0, 1] metallic factor derived from m.
func (m VoxMaterial) EffectiveMetallic() float32 {
	switch m.Kind {
	case VoxMetal:
		if m.HasMetal {
			return clamp01(m.Metal)
		}
		if m.Weight > 0 {
			return clamp01(m.Weight)
		}
		return 0
	case VoxBlend:
		return clamp01(m.Metal)
	default:
		return 0
	}
}

// EffectiveRoughness returns the clamped [0, 1] roughness factor derived from m,
// defaulting to 1.0 when _rough was not specified.
func (m VoxMaterial) EffectiveRoughness() float32 {
	if !m.HasRoughness {
		return 1
	}
	return clamp01(m.Roughness)
}

// EffectiveTransparency returns the clamped [0, 1] glass/media transmission
// factor (0 = opaque, 1 = fully transmissive).
func (m VoxMaterial) EffectiveTransparency() float32 {
	switch m.Kind {
	case VoxGlass, VoxMedia:
		if m.HasAlpha {
			return clamp01(m.Alpha)
		}
		return clamp01(m.Weight)
	case VoxBlend:
		return clamp01(m.Alpha)
	default:
		return 0
	}
}

// EffectiveEmission returns the non-negative emission strength derived from
// _emit / _weight and _flux.
func (m VoxMaterial) EffectiveEmission() float32 {
	var base float32
	switch m.Kind {
	case VoxEmit:
		if m.HasEmit {
			base = clamp01(m.Emit)
		} else {
			base = clamp01(m.Weight)
		}
	case VoxBlend:
		base = clamp01(m.Emit)
	default:
		return 0
	}
	if base <= 0 {
		return 0
	}
	flux := m.Flux
	if flux < 0 {
		flux = 0
	}
	return base * (1 + flux)
}

// IsTransparent reports whether a voxel using m and paletteAlpha should be
// treated as transparent during voxel face culling and light propagation.
func (m VoxMaterial) IsTransparent(paletteAlpha uint8) bool {
	if paletteAlpha < 255 {
		return true
	}
	return m.EffectiveTransparency() > 0
}

// VoxVoxel is one non-empty voxel inside a MagicaVoxel model in native
// MagicaVoxel Z-up local coordinates (+X right, +Y depth, +Z up).
type VoxVoxel struct {
	X, Y, Z    uint8
	ColorIndex uint8 // palette index in 1..255
}

// VoxModel holds one SIZE/XYZI voxel grid from a .vox file.
type VoxModel struct {
	// SizeX, SizeY, SizeZ are the model dimensions in MagicaVoxel Z-up space.
	SizeX, SizeY, SizeZ int
	// Voxels lists every non-empty voxel in the model (ColorIndex in 1..255).
	Voxels []VoxVoxel
}

// VoxRotation is a 3x3 integer signed permutation matrix decoded from a
// MagicaVoxel _r rotation byte, stored in row-major order.
type VoxRotation [3][3]int8

// IdentityVoxRotation returns the 3x3 identity rotation matrix (encoded as _r=4).
func IdentityVoxRotation() VoxRotation {
	return VoxRotation{
		{1, 0, 0},
		{0, 1, 0},
		{0, 0, 1},
	}
}

// DecodeVoxRotation decodes a MagicaVoxel compact 1-byte _r rotation value into
// a row-major 3x3 signed permutation matrix.
//
// Bit layout:
//   - bits 0..1: column index (0..2) of the non-zero entry in row 0
//   - bits 2..3: column index (0..2) of the non-zero entry in row 1
//   - bit 4: sign of row 0 (0 = +1, 1 = -1)
//   - bit 5: sign of row 1 (0 = +1, 1 = -1)
//   - bit 6: sign of row 2 (0 = +1, 1 = -1)
//   - bit 7: must be 0
func DecodeVoxRotation(b byte) (VoxRotation, error) {
	if b&0x80 != 0 {
		return VoxRotation{}, fmt.Errorf("%w: invalid rotation byte 0x%02x (bit 7 set)", ErrInvalidVox, b)
	}
	r0 := int(b & 0x03)
	r1 := int((b >> 2) & 0x03)
	if r0 > 2 || r1 > 2 || r0 == r1 {
		return VoxRotation{}, fmt.Errorf("%w: invalid rotation byte 0x%02x (row0=%d, row1=%d)", ErrInvalidVox, b, r0, r1)
	}
	r2 := 3 - r0 - r1

	var mat VoxRotation
	mat[0][r0] = rotSign(b, 4)
	mat[1][r1] = rotSign(b, 5)
	mat[2][r2] = rotSign(b, 6)
	return mat, nil
}

func rotSign(b byte, bit uint) int8 {
	if (b>>bit)&1 != 0 {
		return -1
	}
	return 1
}

// Mul returns the composed rotation r * other.
func (r VoxRotation) Mul(other VoxRotation) VoxRotation {
	var out VoxRotation
	for i := range 3 {
		for j := range 3 {
			var sum int8
			for k := range 3 {
				sum += r[i][k] * other[k][j]
			}
			out[i][j] = sum
		}
	}
	return out
}

// Transform applies r to an integer vector (x, y, z).
func (r VoxRotation) Transform(x, y, z int) (int, int, int) {
	rx := int(r[0][0])*x + int(r[0][1])*y + int(r[0][2])*z
	ry := int(r[1][0])*x + int(r[1][1])*y + int(r[1][2])*z
	rz := int(r[2][0])*x + int(r[2][1])*y + int(r[2][2])*z
	return rx, ry, rz
}

func (r VoxRotation) transform64(x, y, z int64) (int64, int64, int64) {
	rx := int64(r[0][0])*x + int64(r[0][1])*y + int64(r[0][2])*z
	ry := int64(r[1][0])*x + int64(r[1][1])*y + int64(r[1][2])*z
	rz := int64(r[2][0])*x + int64(r[2][1])*y + int64(r[2][2])*z
	return rx, ry, rz
}

func (r VoxRotation) transformAbs64(x, y, z int64) (int64, int64, int64) {
	rx := absInt8(r[0][0])*x + absInt8(r[0][1])*y + absInt8(r[0][2])*z
	ry := absInt8(r[1][0])*x + absInt8(r[1][1])*y + absInt8(r[1][2])*z
	rz := absInt8(r[2][0])*x + absInt8(r[2][1])*y + absInt8(r[2][2])*z
	return rx, ry, rz
}

func absInt8(v int8) int64 {
	if v < 0 {
		return int64(-v)
	}
	return int64(v)
}

// VoxTransformFrame holds one frame from an nTRN transform node.
type VoxTransformFrame struct {
	Frame       int
	HasFrame    bool
	Translation [3]int
	Rotation    VoxRotation
	RawRotation byte
}

// VoxTransformNode represents a MagicaVoxel nTRN scene graph node.
type VoxTransformNode struct {
	ID         int
	Name       string
	Hidden     bool
	ChildID    int
	LayerID    int
	Frames     []VoxTransformFrame
	Attributes map[string]string
}

// VoxGroupNode represents a MagicaVoxel nGRP scene graph node.
type VoxGroupNode struct {
	ID         int
	Children   []int
	Attributes map[string]string
}

// VoxShapeModel references one model ID inside an nSHP node.
type VoxShapeModel struct {
	ModelID    int
	Frame      int
	HasFrame   bool
	Attributes map[string]string
}

// VoxShapeNode represents a MagicaVoxel nSHP scene graph node.
type VoxShapeNode struct {
	ID         int
	Models     []VoxShapeModel
	Attributes map[string]string
}

// VoxLayer represents a MagicaVoxel LAYR layer definition.
type VoxLayer struct {
	ID         int
	Name       string
	Hidden     bool
	Attributes map[string]string
}

// VoxScene holds a parsed MagicaVoxel .vox asset, including all voxel models,
// optional multi-model scene graph nodes and layers, the 256-entry RGBA palette
// (official default MagicaVoxel palette when RGBA is omitted), and per-index
// MATL materials.
type VoxScene struct {
	// Version is the parsed .vox format version (150 or 200).
	Version int
	// Models holds all SIZE/XYZI models in stored order (indexed by model ID).
	Models []VoxModel
	// Palette maps MagicaVoxel color index i (1..255) directly to [R, G, B, A].
	// Palette[0] is always [0, 0, 0, 0] (air).
	Palette [256][4]uint8
	// HasPalette reports whether the file contained an explicit RGBA chunk.
	HasPalette bool
	// Materials maps MagicaVoxel material/palette index i (1..255) to its parsed
	// MATL properties. Entries without an explicit MATL chunk default to
	// VoxDiffuse with Defined == false.
	Materials [256]VoxMaterial
	// Transforms holds parsed nTRN nodes keyed by node ID.
	Transforms map[int]VoxTransformNode
	// Groups holds parsed nGRP nodes keyed by node ID.
	Groups map[int]VoxGroupNode
	// Shapes holds parsed nSHP nodes keyed by node ID.
	Shapes map[int]VoxShapeNode
	// Layers holds parsed LAYR definitions keyed by layer ID.
	Layers map[int]VoxLayer
	// RootNodeID is the root scene graph node ID when scene graph chunks are
	// present, or -1 for single-model files without scene graph chunks.
	RootNodeID int
}

// HasSceneGraph reports whether s contains scene graph chunks (nTRN, nGRP, or nSHP).
func (s *VoxScene) HasSceneGraph() bool {
	if s == nil {
		return false
	}
	return len(s.Transforms) > 0 || len(s.Groups) > 0 || len(s.Shapes) > 0
}

// VoxWorldOptions configures converting a [VoxScene] into a [*World].
type VoxWorldOptions struct {
	// ChunkSize is the power-of-two cubic chunk size (4..64); 0 uses DefaultChunkSize (16).
	ChunkSize int
	// VoxelSize is the world-space edge length of one voxel; 0 uses DefaultVoxelSize (1.0).
	VoxelSize float32
	// Frame selects the animation frame index for multi-frame nTRN/nSHP nodes (default 0).
	Frame int
	// IncludeHidden places hidden nTRN nodes and hidden LAYR layers when true.
	IncludeHidden bool
	// Offset shifts all placed engine Y-up BlockCoords by Offset.
	Offset BlockCoord
	// SkipLighting skips initial sky and block light propagation when true.
	SkipLighting bool
}

// VoxMeshOptions configures convenience greedy meshing of a [VoxScene].
type VoxMeshOptions struct {
	// World configures the intermediate voxel world (ChunkSize, VoxelSize,
	// Frame, IncludeHidden, Offset).
	World VoxWorldOptions
	// Mesh configures greedy chunk meshing (AmbientOcclusion, Lighting,
	// SmoothLighting, LightStyle, UVMode, DisableGreedy, LODLevel, etc.).
	// WorldSpace is always enabled in the combined output mesh.
	Mesh MeshOptions
}

// VoxMesh holds a combined world-space greedy-meshed triangle buffer built from
// a [VoxScene], preserving per-vertex palette colors (both 8-bit sRGB and
// linear RGBA modulated by optional AO/lighting) and per-palette-index
// [SubMesh] ranges with their corresponding [VoxMaterial] metadata.
type VoxMesh struct {
	// Mesh holds CCW front-facing indexed triangle geometry in right-handed Y-up
	// world space, ready for render3d.UploadMesh / render3d.UploadColoredMesh or
	// glTF export. Mesh.Colors holds 8-bit sRGB palette colors and
	// Mesh.LinearColors holds linear RGBA colors (palette color modulated by
	// lighting/AO when enabled).
	Mesh mesh3d.Mesh
	// Bounds is the tight world-space bounding box of Mesh.Positions, or
	// math3d.AABBEmpty when the scene produced no visible triangles.
	Bounds math3d.AABB
	// SubMeshes partitions Mesh.Indices by MagicaVoxel palette/material index
	// (1..255) in ascending MaterialID order.
	SubMeshes []SubMesh
	// Palette is the 256-entry sRGB RGBA palette indexed by colorIndex (1..255).
	Palette [256][4]uint8
	// Materials maps palette indices (1..255) to their parsed [VoxMaterial].
	Materials [256]VoxMaterial
	// QuadCount is the total number of emitted quads (len(Mesh.Indices) / 6).
	QuadCount int
}

// Empty reports whether vm contains no visible triangles.
func (vm VoxMesh) Empty() bool {
	return len(vm.Mesh.Positions) == 0
}

// DefaultVoxPalette returns the official MagicaVoxel 256-entry default RGBA
// palette indexed by colorIndex (1..255), with index 0 set to transparent black.
func DefaultVoxPalette() [256][4]uint8 {
	var pal [256][4]uint8
	for i, v := range defaultVoxPalettePacked {
		pal[i] = [4]uint8{
			uint8(v),
			uint8(v >> 8),
			uint8(v >> 16),
			uint8(v >> 24),
		}
	}
	return pal
}

// ParseVox parses a MagicaVoxel .vox binary payload into a [VoxScene].
//
// Supports format versions 150 and 200, PACK, SIZE, XYZI, RGBA (falling back to
// the official MagicaVoxel default palette when omitted), MATL, and scene graph
// chunks (nTRN, nGRP, nSHP, LAYR). Unknown chunks are skipped cleanly by size.
func ParseVox(data []byte) (*VoxScene, error) {
	if len(data) < 20 {
		return nil, fmt.Errorf("%w: truncated header (%d bytes, need at least 20)", ErrInvalidVox, len(data))
	}
	if string(data[:4]) != voxMagic {
		return nil, fmt.Errorf("%w: bad magic %q, want %q", ErrInvalidVox, string(data[:4]), voxMagic)
	}
	version := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	if version != voxVersion150 && version != voxVersion200 {
		return nil, fmt.Errorf("%w: unsupported version %d (want 150 or 200)", ErrInvalidVox, version)
	}

	mainID := string(data[8:12])
	if mainID != voxMainChunkID {
		return nil, fmt.Errorf("%w: root chunk is %q, want %q", ErrInvalidVox, mainID, voxMainChunkID)
	}
	mainContentSize := int32(binary.LittleEndian.Uint32(data[12:16]))
	mainChildrenSize := int32(binary.LittleEndian.Uint32(data[16:20]))
	if mainContentSize < 0 || mainChildrenSize < 0 {
		return nil, fmt.Errorf("%w: MAIN chunk has negative size (content=%d, children=%d)", ErrInvalidVox, mainContentSize, mainChildrenSize)
	}
	mainTotal := uint64(mainContentSize) + uint64(mainChildrenSize)
	if mainTotal > uint64(len(data)-20) {
		return nil, fmt.Errorf("%w: MAIN chunk exceeds input size (need %d bytes, have %d)", ErrInvalidVox, mainTotal, len(data)-20)
	}

	scene := &VoxScene{
		Version:    version,
		Palette:    DefaultVoxPalette(),
		RootNodeID: -1,
	}
	for i := 1; i < 256; i++ {
		scene.Materials[i] = VoxMaterial{
			ID:   uint8(i),
			Kind: VoxDiffuse,
		}
	}

	childrenStart := 20 + int(mainContentSize)
	children := data[childrenStart : childrenStart+int(mainChildrenSize)]

	var (
		hasPendingSize bool
		pendingSX      int
		pendingSY      int
		pendingSZ      int
		seenNodes      map[int]struct{}
		nodeCount      int
	)

	registerNodeID := func(id int, chunk string) error {
		if id < 0 {
			return fmt.Errorf("%w: %s chunk has negative node id %d", ErrInvalidVox, chunk, id)
		}
		if nodeCount >= voxMaxSceneNodes {
			return fmt.Errorf("%w: scene graph exceeds max node count %d", ErrInvalidVox, voxMaxSceneNodes)
		}
		if seenNodes == nil {
			seenNodes = make(map[int]struct{})
		}
		if _, dup := seenNodes[id]; dup {
			return fmt.Errorf("%w: duplicate scene graph node id %d in %s", ErrInvalidVox, id, chunk)
		}
		seenNodes[id] = struct{}{}
		nodeCount++
		return nil
	}

	pos := 0
	for pos < len(children) {
		if len(children)-pos < 12 {
			return nil, fmt.Errorf("%w: truncated chunk header at offset %d", ErrInvalidVox, childrenStart+pos)
		}
		chunkID := string(children[pos : pos+4])
		contentSize := int32(binary.LittleEndian.Uint32(children[pos+4 : pos+8]))
		childrenSize := int32(binary.LittleEndian.Uint32(children[pos+8 : pos+12]))
		if contentSize < 0 || childrenSize < 0 {
			return nil, fmt.Errorf("%w: chunk %q at offset %d has negative size (content=%d, children=%d)", ErrInvalidVox, chunkID, childrenStart+pos, contentSize, childrenSize)
		}
		rem := uint64(len(children) - pos - 12)
		payloadSize := uint64(contentSize) + uint64(childrenSize)
		if payloadSize > rem {
			return nil, fmt.Errorf("%w: chunk %q at offset %d exceeds remaining bytes (%d > %d)", ErrInvalidVox, chunkID, childrenStart+pos, payloadSize, rem)
		}
		content := children[pos+12 : pos+12+int(contentSize)]
		pos += 12 + int(contentSize) + int(childrenSize)

		switch chunkID {
		case "PACK":
			if len(content) != 4 {
				return nil, fmt.Errorf("%w: PACK chunk size %d, want 4", ErrInvalidVox, len(content))
			}
			numModels := int32(binary.LittleEndian.Uint32(content[0:4]))
			if numModels < 0 {
				return nil, fmt.Errorf("%w: PACK chunk has negative model count %d", ErrInvalidVox, numModels)
			}

		case "SIZE":
			if hasPendingSize {
				return nil, fmt.Errorf("%w: SIZE chunk without matching XYZI", ErrInvalidVox)
			}
			if len(content) != 12 {
				return nil, fmt.Errorf("%w: SIZE chunk size %d, want 12", ErrInvalidVox, len(content))
			}
			sx := int(int32(binary.LittleEndian.Uint32(content[0:4])))
			sy := int(int32(binary.LittleEndian.Uint32(content[4:8])))
			sz := int(int32(binary.LittleEndian.Uint32(content[8:12])))
			if sx < 1 || sy < 1 || sz < 1 {
				return nil, fmt.Errorf("%w: SIZE dimensions (%d, %d, %d) must be positive", ErrInvalidVox, sx, sy, sz)
			}
			if sx > voxMaxModelDim || sy > voxMaxModelDim || sz > voxMaxModelDim {
				return nil, fmt.Errorf("%w: SIZE dimensions (%d, %d, %d) exceed maximum %d", ErrInvalidVox, sx, sy, sz, voxMaxModelDim)
			}
			pendingSX, pendingSY, pendingSZ = sx, sy, sz
			hasPendingSize = true

		case "XYZI":
			if !hasPendingSize {
				return nil, fmt.Errorf("%w: XYZI chunk without preceding SIZE", ErrInvalidVox)
			}
			if len(content) < 4 {
				return nil, fmt.Errorf("%w: XYZI chunk size %d too small", ErrInvalidVox, len(content))
			}
			numVoxels := int32(binary.LittleEndian.Uint32(content[0:4]))
			if numVoxels < 0 {
				return nil, fmt.Errorf("%w: XYZI chunk has negative voxel count %d", ErrInvalidVox, numVoxels)
			}
			if int64(numVoxels)*4+4 != int64(len(content)) {
				return nil, fmt.Errorf("%w: XYZI chunk size %d does not match %d voxels", ErrInvalidVox, len(content), numVoxels)
			}
			voxels := make([]VoxVoxel, 0, int(numVoxels))
			for i := range int(numVoxels) {
				off := 4 + i*4
				vx := content[off]
				vy := content[off+1]
				vz := content[off+2]
				ci := content[off+3]
				if int(vx) >= pendingSX || int(vy) >= pendingSY || int(vz) >= pendingSZ {
					return nil, fmt.Errorf("%w: XYZI voxel (%d, %d, %d) out of bounds for SIZE (%d, %d, %d)", ErrInvalidVox, vx, vy, vz, pendingSX, pendingSY, pendingSZ)
				}
				if ci == 0 {
					// Color index 0 represents empty/air in MagicaVoxel; skip cleanly.
					continue
				}
				voxels = append(voxels, VoxVoxel{
					X:          vx,
					Y:          vy,
					Z:          vz,
					ColorIndex: ci,
				})
			}
			scene.Models = append(scene.Models, VoxModel{
				SizeX:  pendingSX,
				SizeY:  pendingSY,
				SizeZ:  pendingSZ,
				Voxels: voxels,
			})
			hasPendingSize = false

		case "RGBA":
			if len(content) != 1024 {
				return nil, fmt.Errorf("%w: RGBA chunk size %d, want 1024", ErrInvalidVox, len(content))
			}
			scene.Palette[0] = [4]uint8{}
			for i := range 255 {
				off := i * 4
				scene.Palette[i+1] = [4]uint8{
					content[off],
					content[off+1],
					content[off+2],
					content[off+3],
				}
			}
			scene.HasPalette = true

		case "MATL":
			mat, skip, err := parseVoxMaterial(content)
			if err != nil {
				return nil, err
			}
			if !skip {
				scene.Materials[mat.ID] = mat
			}

		case "nTRN":
			node, err := parseVoxTransformNode(content)
			if err != nil {
				return nil, err
			}
			if err := registerNodeID(node.ID, "nTRN"); err != nil {
				return nil, err
			}
			if scene.Transforms == nil {
				scene.Transforms = make(map[int]VoxTransformNode)
			}
			scene.Transforms[node.ID] = node

		case "nGRP":
			node, err := parseVoxGroupNode(content)
			if err != nil {
				return nil, err
			}
			if err := registerNodeID(node.ID, "nGRP"); err != nil {
				return nil, err
			}
			if scene.Groups == nil {
				scene.Groups = make(map[int]VoxGroupNode)
			}
			scene.Groups[node.ID] = node

		case "nSHP":
			node, err := parseVoxShapeNode(content)
			if err != nil {
				return nil, err
			}
			if err := registerNodeID(node.ID, "nSHP"); err != nil {
				return nil, err
			}
			if scene.Shapes == nil {
				scene.Shapes = make(map[int]VoxShapeNode)
			}
			scene.Shapes[node.ID] = node

		case "LAYR":
			layer, err := parseVoxLayer(content)
			if err != nil {
				return nil, err
			}
			if scene.Layers == nil {
				scene.Layers = make(map[int]VoxLayer)
			}
			scene.Layers[layer.ID] = layer

		default:
			// Unknown chunk types (rOBJ, rCAM, NOTE, IMAP, MATT, etc.) are skipped
			// cleanly by exact contentSize + childrenSize.
		}
	}

	if hasPendingSize {
		return nil, fmt.Errorf("%w: trailing SIZE chunk without matching XYZI", ErrInvalidVox)
	}
	if len(scene.Models) == 0 {
		return nil, fmt.Errorf("%w: no SIZE/XYZI models found", ErrInvalidVox)
	}

	if scene.HasSceneGraph() {
		rootID, err := validateVoxSceneGraph(scene)
		if err != nil {
			return nil, err
		}
		scene.RootNodeID = rootID
	}

	return scene, nil
}

// LoadVox reads a MagicaVoxel .vox stream (bounded to 256 MiB) and parses it
// into a [VoxScene].
func LoadVox(r io.Reader) (*VoxScene, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidVox)
	}
	data, err := io.ReadAll(io.LimitReader(r, voxMaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("voxel: read vox: %w", err)
	}
	if len(data) > voxMaxFileBytes {
		return nil, fmt.Errorf("%w: stream exceeds maximum size of %d bytes", ErrInvalidVox, voxMaxFileBytes)
	}
	return ParseVox(data)
}

// LoadVoxFS reads path from fsys and parses it as a MagicaVoxel .vox file.
func LoadVoxFS(fsys fs.FS, path string) (*VoxScene, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: nil fs.FS", ErrInvalidVox)
	}
	f, err := fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("voxel: open %q: %w", path, err)
	}
	defer f.Close()
	scene, err := LoadVox(f)
	if err != nil {
		return nil, fmt.Errorf("voxel: load %q: %w", path, err)
	}
	return scene, nil
}

// LoadVoxWorld parses .vox bytes and converts them directly into a [*World]
// alongside the parsed [*VoxScene] carrying the palette and material table.
func LoadVoxWorld(data []byte) (*World, *VoxScene, error) {
	scene, err := ParseVox(data)
	if err != nil {
		return nil, nil, err
	}
	w, err := scene.World()
	if err != nil {
		return nil, nil, err
	}
	return w, scene, nil
}

// LoadVoxWorldFS reads path from fsys, parses it as a MagicaVoxel .vox file,
// and converts it into a [*World] alongside its [*VoxScene].
func LoadVoxWorldFS(fsys fs.FS, path string) (*World, *VoxScene, error) {
	scene, err := LoadVoxFS(fsys, path)
	if err != nil {
		return nil, nil, err
	}
	w, err := scene.World()
	if err != nil {
		return nil, nil, err
	}
	return w, scene, nil
}

// World converts s into a populated [*World] in engine right-handed Y-up space
// (+X right, +Y up, -Z forward), registering one [BlockDef] per used palette
// index (1..255) with BlockID == colorIndex and MaterialID == uint32(colorIndex).
func (s *VoxScene) World() (*World, error) {
	return s.WorldWithOptions(VoxWorldOptions{})
}

// WorldWithOptions converts s into a populated [*World] using opts.
//
// MagicaVoxel's right-handed Z-up space (+X right, +Y depth, +Z up) maps via a
// proper right-handed rotation (+1 determinant) to engine Y-up space:
//
//	engine (X, Y, Z) = (magicaX, magicaZ, -magicaY)
//
// When scene graph chunks (nTRN/nGRP/nSHP) are present, parent-child integer
// rotations and translations are composed around each model's MagicaVoxel center
// pivot floor(size/2); hidden nodes and hidden layers are skipped unless
// opts.IncludeHidden is true. When no scene graph chunks are present, Model 0
// is placed directly at the origin.
func (s *VoxScene) WorldWithOptions(opts VoxWorldOptions) (*World, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: nil VoxScene", ErrInvalidVox)
	}
	chunkSize := opts.ChunkSize
	if chunkSize == 0 {
		chunkSize = DefaultChunkSize
	}
	if !ValidChunkSize(chunkSize) {
		return nil, fmt.Errorf("voxel: chunk size %d must be a power of two between %d and %d", chunkSize, MinChunkSize, MaxChunkSize)
	}
	voxelSize := opts.VoxelSize
	if voxelSize == 0 {
		voxelSize = DefaultVoxelSize
	}
	if math.IsNaN(float64(voxelSize)) || math.IsInf(float64(voxelSize), 0) || voxelSize <= 0 {
		return nil, fmt.Errorf("voxel: voxel size %v must be finite and positive", voxelSize)
	}
	if exceedsCoordAbs(int64(opts.Offset.X)) || exceedsCoordAbs(int64(opts.Offset.Y)) || exceedsCoordAbs(int64(opts.Offset.Z)) {
		return nil, fmt.Errorf("%w: world offset (%d, %d, %d) exceeds bounds", ErrInvalidVox, opts.Offset.X, opts.Offset.Y, opts.Offset.Z)
	}

	shift := uint(0)
	for tmp := chunkSize; tmp > 1; tmp >>= 1 {
		shift++
	}
	mask := chunkSize - 1
	vol := chunkSize * chunkSize * chunkSize
	maxChunks := min(voxMaxWorldChunks, max(1, voxMaxAllocatedSlots/vol))

	chunkGrids := make(map[ChunkCoord][]BlockID)
	var usedColors [256]bool
	placedVoxels := 0
	var (
		hasYBounds bool
		minY, maxY int64
	)

	placeVoxel := func(ex, ey, ez int64, ci uint8) error {
		ex += int64(opts.Offset.X)
		ey += int64(opts.Offset.Y)
		ez += int64(opts.Offset.Z)
		if exceedsCoordAbs(ex) || exceedsCoordAbs(ey) || exceedsCoordAbs(ez) {
			return fmt.Errorf("%w: transformed voxel coordinate (%d, %d, %d) exceeds bounds", ErrInvalidVox, ex, ey, ez)
		}
		if !hasYBounds {
			hasYBounds = true
			minY, maxY = ey, ey
		} else {
			if ey < minY {
				minY = ey
			}
			if ey > maxY {
				maxY = ey
			}
			if maxY-minY > voxMaxVerticalSpan {
				return fmt.Errorf("%w: vertical voxel span %d exceeds maximum %d", ErrInvalidVox, maxY-minY, voxMaxVerticalSpan)
			}
		}
		placedVoxels++
		if placedVoxels > voxMaxWorldVoxels {
			return fmt.Errorf("%w: placed voxel count exceeds maximum %d", ErrInvalidVox, voxMaxWorldVoxels)
		}
		x, y, z := int(ex), int(ey), int(ez)
		cc := ChunkCoord{X: x >> shift, Y: y >> shift, Z: z >> shift}
		grid := chunkGrids[cc]
		if grid == nil {
			if len(chunkGrids) >= maxChunks {
				return fmt.Errorf("%w: placed chunk count exceeds maximum %d for chunk size %d", ErrInvalidVox, maxChunks, chunkSize)
			}
			grid = make([]BlockID, vol)
			chunkGrids[cc] = grid
		}
		lx, ly, lz := x&mask, y&mask, z&mask
		grid[(ly*chunkSize+lz)*chunkSize+lx] = BlockID(ci)
		usedColors[ci] = true
		return nil
	}

	if !s.HasSceneGraph() {
		if len(s.Models) > 0 {
			m := s.Models[0]
			for _, v := range m.Voxels {
				if v.ColorIndex == 0 {
					continue
				}
				// MagicaVoxel Z-up (vx, vy, vz) -> engine Y-up (vx, vz, -vy).
				if err := placeVoxel(int64(v.X), int64(v.Z), -int64(v.Y), v.ColorIndex); err != nil {
					return nil, err
				}
			}
		}
	} else {
		rootID := s.RootNodeID
		if rootID < 0 {
			var err error
			rootID, err = validateVoxSceneGraph(s)
			if err != nil {
				return nil, err
			}
		}
		visiting := make(map[int]bool)
		visits := 0
		instances := 0

		var walk func(nodeID int, rot VoxRotation, trans [3]int64, depth int) error
		walk = func(nodeID int, rot VoxRotation, trans [3]int64, depth int) error {
			visits++
			if visits > voxMaxSceneVisits {
				return fmt.Errorf("%w: scene graph traversal exceeds maximum %d node visits", ErrInvalidVox, voxMaxSceneVisits)
			}
			if depth > voxMaxSceneDepth {
				return fmt.Errorf("%w: scene graph depth exceeds maximum %d", ErrInvalidVox, voxMaxSceneDepth)
			}
			if visiting[nodeID] {
				return fmt.Errorf("%w: scene graph cycle detected at node %d", ErrInvalidVox, nodeID)
			}
			visiting[nodeID] = true
			defer delete(visiting, nodeID)

			if trn, ok := s.Transforms[nodeID]; ok {
				if !opts.IncludeHidden {
					if trn.Hidden {
						return nil
					}
					if trn.LayerID >= 0 {
						if layer, exists := s.Layers[trn.LayerID]; exists && layer.Hidden {
							return nil
						}
					}
				}
				frame := selectVoxTransformFrame(trn.Frames, opts.Frame)
				// Compose child transform under parent:
				//   R_world = R_parent * R_local
				//   T_world = R_parent * T_local + T_parent
				lx, ly, lz := rot.transform64(
					int64(frame.Translation[0]),
					int64(frame.Translation[1]),
					int64(frame.Translation[2]),
				)
				nextTrans := [3]int64{trans[0] + lx, trans[1] + ly, trans[2] + lz}
				if exceedsCoordAbs(nextTrans[0]) || exceedsCoordAbs(nextTrans[1]) || exceedsCoordAbs(nextTrans[2]) {
					return fmt.Errorf("%w: composed translation (%d, %d, %d) exceeds bounds", ErrInvalidVox, nextTrans[0], nextTrans[1], nextTrans[2])
				}
				nextRot := rot.Mul(frame.Rotation)
				return walk(trn.ChildID, nextRot, nextTrans, depth+1)
			}

			if grp, ok := s.Groups[nodeID]; ok {
				for _, childID := range grp.Children {
					if err := walk(childID, rot, trans, depth+1); err != nil {
						return err
					}
				}
				return nil
			}

			if shp, ok := s.Shapes[nodeID]; ok {
				instances++
				if instances > voxMaxSceneInstances {
					return fmt.Errorf("%w: scene graph expanded instances exceed maximum %d", ErrInvalidVox, voxMaxSceneInstances)
				}
				sm, ok := selectVoxShapeModel(shp.Models, opts.Frame)
				if !ok {
					return nil
				}
				if sm.ModelID < 0 || sm.ModelID >= len(s.Models) {
					return fmt.Errorf("%w: nSHP node %d references out-of-range model id %d", ErrInvalidVox, nodeID, sm.ModelID)
				}
				model := s.Models[sm.ModelID]
				sx, sy, sz := int64(model.SizeX), int64(model.SizeY), int64(model.SizeZ)
				// Rotated bounding-box extents in MagicaVoxel Z-up space.
				rx, ry, rz := rot.transformAbs64(sx, sy, sz)
				// Pivot offset floor(rotatedSize / 2) matches MagicaVoxel's model center.
				px, py, pz := rx/2, ry/2, rz/2

				for _, v := range model.Voxels {
					if v.ColorIndex == 0 {
						continue
					}
					// Rotate exact integer doubled offset 2*(p - center) around the model's
					// continuous center (sx/2, sy/2, sz/2), then map back to rotated local
					// integer coordinates u in [0, r-1]:
					//   u = (R * (2*v + 1 - size) + rotSize - 1) / 2
					dx, dy, dz := rot.transform64(
						2*int64(v.X)+1-sx,
						2*int64(v.Y)+1-sy,
						2*int64(v.Z)+1-sz,
					)
					ux := (dx + rx - 1) / 2
					uy := (dy + ry - 1) / 2
					uz := (dz + rz - 1) / 2

					// World Z-up coordinate in MagicaVoxel space.
					wx := ux - px + trans[0]
					wy := uy - py + trans[1]
					wz := uz - pz + trans[2]

					// Convert MagicaVoxel Z-up (wx, wy, wz) -> engine Y-up (wx, wz, -wy).
					if err := placeVoxel(wx, wz, -wy, v.ColorIndex); err != nil {
						return err
					}
				}
				return nil
			}

			return fmt.Errorf("%w: scene graph references missing node id %d", ErrInvalidVox, nodeID)
		}

		if err := walk(rootID, IdentityVoxRotation(), [3]int64{}, 0); err != nil {
			return nil, err
		}
	}

	reg := NewRegistry()
	for ci := 1; ci < 256; ci++ {
		if !usedColors[ci] {
			continue
		}
		def := voxBlockDef(uint8(ci), s.Palette[ci], s.Materials[ci])
		if _, err := reg.Register(def); err != nil {
			return nil, err
		}
	}

	w, err := NewWorld(WorldConfig{
		ChunkSize: chunkSize,
		VoxelSize: voxelSize,
		Registry:  reg,
	})
	if err != nil {
		return nil, err
	}

	coords := make([]ChunkCoord, 0, len(chunkGrids))
	for cc := range chunkGrids {
		coords = append(coords, cc)
	}
	slices.SortFunc(coords, CompareChunkCoords)

	for _, cc := range coords {
		grid := chunkGrids[cc]
		nonAir := 0
		for _, id := range grid {
			if id != Air {
				nonAir++
			}
		}
		if nonAir == 0 {
			continue
		}
		ch := &Chunk{
			coord:  cc,
			size:   chunkSize,
			blocks: newPalettedBlocksFromSlice(grid),
			light:  newLightSlice(chunkSize),
			nonAir: nonAir,
		}
		w.chunks[cc] = ch
		if !w.hasMinChunkY || cc.Y < w.minChunkY {
			w.hasMinChunkY = true
			w.minChunkY = cc.Y
		}
		w.invalidateLightCache()
		w.markDirtyChunk(ch)
	}

	if !opts.SkipLighting {
		w.recomputeLightInternal(false)
	}
	return w, nil
}

// BuildMesh converts s into a voxel world and greedy-meshes all chunks into a
// single world-space [VoxMesh] with per-vertex sRGB and linear RGBA palette
// colors (modulated by AO/lighting when requested) and per-palette-index
// [SubMesh] ranges.
func (s *VoxScene) BuildMesh(opts VoxMeshOptions) (VoxMesh, error) {
	if s == nil {
		return VoxMesh{}, fmt.Errorf("%w: nil VoxScene", ErrInvalidVox)
	}
	worldOpts := opts.World
	if !opts.Mesh.Lighting {
		worldOpts.SkipLighting = true
	}
	w, err := s.WorldWithOptions(worldOpts)
	if err != nil {
		return VoxMesh{}, err
	}

	meshOpts := opts.Mesh
	meshOpts.WorldSpace = true

	mesher := NewMesher()
	chunkMeshes := mesher.RemeshDirty(w, meshOpts)

	out := VoxMesh{
		Bounds:    math3d.AABBEmpty(),
		Palette:   s.Palette,
		Materials: s.Materials,
	}

	var (
		totalVerts int
		matBuckets [256][]uint32
		matOrder   []uint32
	)
	for _, cm := range chunkMeshes {
		if !cm.Empty() {
			totalVerts += len(cm.Mesh.Positions)
		}
	}
	if totalVerts == 0 {
		return out, nil
	}

	positions := make([]math3d.Vec3, 0, totalVerts)
	normals := make([]math3d.Vec3, 0, totalVerts)
	uvs := make([]math3d.Vec2, 0, totalVerts)
	colors := make([]core.Color, 0, totalVerts)
	linearColors := make([]math3d.Vec4, 0, totalVerts)

	var vertMat []uint8
	for _, cm := range chunkMeshes {
		if cm.Empty() {
			continue
		}
		nv := len(cm.Mesh.Positions)
		if cap(vertMat) < nv {
			vertMat = make([]uint8, nv)
		} else {
			vertMat = vertMat[:nv]
			clear(vertMat)
		}

		vertBase := uint32(len(positions))
		for _, sm := range cm.SubMeshes {
			if sm.MaterialID == 0 || sm.MaterialID > 255 {
				continue
			}
			ci := uint8(sm.MaterialID)
			if len(matBuckets[ci]) == 0 {
				matOrder = append(matOrder, sm.MaterialID)
			}
			end := sm.FirstIndex + sm.IndexCount
			for _, idx := range cm.Mesh.Indices[sm.FirstIndex:end] {
				vertMat[idx] = ci
				matBuckets[ci] = append(matBuckets[ci], vertBase+idx)
			}
		}

		positions = append(positions, cm.Mesh.Positions...)
		normals = append(normals, cm.Mesh.Normals...)
		uvs = append(uvs, cm.Mesh.UVs...)

		shade := cm.VertexColors()
		for i := range nv {
			ci := vertMat[i]
			rgba := s.Palette[ci]
			alphaByte := voxEffectiveAlphaByte(rgba[3], s.Materials[ci])
			colors = append(colors, core.Color(uint32(rgba[0])<<24|uint32(rgba[1])<<16|uint32(rgba[2])<<8|uint32(alphaByte)))

			lin := math3d.Vec4{
				X: srgbToLinearLUT[rgba[0]],
				Y: srgbToLinearLUT[rgba[1]],
				Z: srgbToLinearLUT[rgba[2]],
				W: float32(alphaByte) / 255.0,
			}
			if len(shade) == nv {
				lin.X *= shade[i].X
				lin.Y *= shade[i].Y
				lin.Z *= shade[i].Z
			}
			linearColors = append(linearColors, lin)
		}
	}

	slices.Sort(matOrder)
	totalIndices := 0
	for _, matID := range matOrder {
		totalIndices += len(matBuckets[matID])
	}
	indices := make([]uint32, 0, totalIndices)
	subMeshes := make([]SubMesh, 0, len(matOrder))
	for _, matID := range matOrder {
		b := matBuckets[matID]
		if len(b) == 0 {
			continue
		}
		subMeshes = append(subMeshes, SubMesh{
			MaterialID: matID,
			FirstIndex: uint32(len(indices)),
			IndexCount: uint32(len(b)),
		})
		indices = append(indices, b...)
	}

	m := mesh3d.Mesh{
		Positions:    positions,
		Normals:      normals,
		UVs:          uvs,
		Colors:       colors,
		LinearColors: linearColors,
		Indices:      indices,
	}
	out.Mesh = m
	out.Bounds = m.Bounds()
	out.SubMeshes = subMeshes
	out.QuadCount = len(indices) / 6
	return out, nil
}

// GreedyMesh converts s into a combined world-space [VoxMesh] using default
// world options and opts for greedy chunk meshing.
func (s *VoxScene) GreedyMesh(opts MeshOptions) (VoxMesh, error) {
	return s.BuildMesh(VoxMeshOptions{Mesh: opts})
}

func voxBlockDef(ci uint8, rgba [4]uint8, mat VoxMaterial) BlockDef {
	def := BlockDef{
		ID:         BlockID(ci),
		Name:       "vox_" + strconv.Itoa(int(ci)),
		MaterialID: uint32(ci),
	}
	if mat.IsTransparent(rgba[3]) {
		def.Transparent = true
		// Translucent glass/media allows sky light through with low attenuation.
		trans := mat.EffectiveTransparency()
		if rgba[3] < 255 {
			palTrans := 1 - float32(rgba[3])/255.0
			if palTrans > trans {
				trans = palTrans
			}
		}
		opacity := int(math.Round(float64((1 - trans) * 4)))
		if opacity < 0 {
			opacity = 0
		} else if opacity > int(MaxLightLevel) {
			opacity = int(MaxLightLevel)
		}
		def.LightOpacity = uint8(opacity)
	}
	if em := mat.EffectiveEmission(); em > 0 {
		// Scale emission strength into voxel's 0..15 per-channel RGB block light.
		scale := em
		if scale > 1 {
			scale = 1
		}
		r := scaleLightChannel(rgba[0], scale)
		g := scaleLightChannel(rgba[1], scale)
		b := scaleLightChannel(rgba[2], scale)
		if r == 0 && g == 0 && b == 0 {
			lvl := uint8(math.Round(float64(scale) * float64(MaxLightLevel)))
			if lvl == 0 {
				lvl = 1
			}
			def.Emissive = lvl
		} else {
			def.EmissiveRGB = [3]uint8{r, g, b}
		}
	}
	return def
}

func scaleLightChannel(ch uint8, intensity float32) uint8 {
	if ch == 0 || intensity <= 0 {
		return 0
	}
	v := int(math.Round((float64(ch) / 255.0) * float64(intensity) * float64(MaxLightLevel)))
	if v < 1 {
		v = 1
	}
	if v > int(MaxLightLevel) {
		v = int(MaxLightLevel)
	}
	return uint8(v)
}

func voxEffectiveAlphaByte(paletteAlpha uint8, mat VoxMaterial) uint8 {
	trans := mat.EffectiveTransparency()
	if trans <= 0 {
		return paletteAlpha
	}
	matAlpha := float64(1 - trans)
	combined := (float64(paletteAlpha) / 255.0) * matAlpha
	v := int(math.Round(combined * 255.0))
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func parseVoxMaterial(content []byte) (VoxMaterial, bool, error) {
	if len(content) < 4 {
		return VoxMaterial{}, false, fmt.Errorf("%w: MATL chunk size %d too small", ErrInvalidVox, len(content))
	}
	id := int32(binary.LittleEndian.Uint32(content[0:4]))
	props, nextPos, err := readVoxDict(content, 4)
	if err != nil {
		return VoxMaterial{}, false, fmt.Errorf("%w: MATL(%d) dict: %v", ErrInvalidVox, id, err)
	}
	if nextPos != len(content) {
		return VoxMaterial{}, false, fmt.Errorf("%w: MATL(%d) has %d trailing bytes", ErrInvalidVox, id, len(content)-nextPos)
	}
	// MagicaVoxel exports 256 MATL chunks (IDs 1..256), where 256 corresponds to
	// the unused 256th palette slot (air). Ignore slot 256 cleanly.
	if id == 256 {
		return VoxMaterial{}, true, nil
	}
	if id < 1 || id > 255 {
		return VoxMaterial{}, false, fmt.Errorf("%w: MATL id %d out of range 1..255", ErrInvalidVox, id)
	}

	mat := VoxMaterial{
		ID:         uint8(id),
		Defined:    true,
		Kind:       VoxDiffuse,
		Properties: props,
	}
	if t, ok := props["_type"]; ok && t != "" {
		mat.Kind = VoxMaterialKind(t)
	}

	parseFloat := func(key string) (float32, bool, error) {
		raw, ok := props[key]
		if !ok {
			return 0, false, nil
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false, fmt.Errorf("%w: MATL(%d) invalid float %s=%q", ErrInvalidVox, id, key, raw)
		}
		return float32(v), true, nil
	}

	var ok bool
	if mat.Weight, _, err = parseFloat("_weight"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Roughness, mat.HasRoughness, err = parseFloat("_rough"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Specular, _, err = parseFloat("_spec"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.IOR, _, err = parseFloat("_ior"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.RefractiveIndex, ok, err = parseFloat("_ri"); err != nil {
		return VoxMaterial{}, false, err
	}
	if !ok && mat.IOR > 0 {
		if mat.IOR < 1 {
			mat.RefractiveIndex = 1 + mat.IOR
		} else {
			mat.RefractiveIndex = mat.IOR
		}
	}
	if mat.Attenuation, _, err = parseFloat("_att"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Flux, _, err = parseFloat("_flux"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Emit, mat.HasEmit, err = parseFloat("_emit"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Metal, mat.HasMetal, err = parseFloat("_metal"); err != nil {
		return VoxMaterial{}, false, err
	}
	if mat.Alpha, mat.HasAlpha, err = parseFloat("_alpha"); err != nil {
		return VoxMaterial{}, false, err
	}
	if !mat.HasAlpha {
		if mat.Alpha, mat.HasAlpha, err = parseFloat("_trans"); err != nil {
			return VoxMaterial{}, false, err
		}
	}
	if mat.LDR, _, err = parseFloat("_ldr"); err != nil {
		return VoxMaterial{}, false, err
	}

	return mat, false, nil
}

func parseVoxTransformNode(content []byte) (VoxTransformNode, error) {
	if len(content) < 4 {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN chunk truncated", ErrInvalidVox)
	}
	nodeID := int(int32(binary.LittleEndian.Uint32(content[0:4])))
	attrs, pos, err := readVoxDict(content, 4)
	if err != nil {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) attrs: %v", ErrInvalidVox, nodeID, err)
	}
	if len(content)-pos < 16 {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) truncated body", ErrInvalidVox, nodeID)
	}
	childID := int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
	reservedID := int(int32(binary.LittleEndian.Uint32(content[pos+4 : pos+8])))
	layerID := int(int32(binary.LittleEndian.Uint32(content[pos+8 : pos+12])))
	numFrames := int(int32(binary.LittleEndian.Uint32(content[pos+12 : pos+16])))
	pos += 16

	if reservedID != -1 {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) reserved id is %d, want -1", ErrInvalidVox, nodeID, reservedID)
	}
	if numFrames <= 0 {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) numFrames %d must be > 0", ErrInvalidVox, nodeID, numFrames)
	}
	if numFrames > voxMaxSceneNodes || numFrames > (len(content)-pos)/4 {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) numFrames %d exceeds chunk bounds", ErrInvalidVox, nodeID, numFrames)
	}

	hidden, err := parseVoxBoolFlag(attrs["_hidden"])
	if err != nil {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) _hidden: %v", ErrInvalidVox, nodeID, err)
	}

	frames := make([]VoxTransformFrame, numFrames)
	for i := range numFrames {
		fd, nextPos, err := readVoxDict(content, pos)
		if err != nil {
			return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) frame %d: %v", ErrInvalidVox, nodeID, i, err)
		}
		pos = nextPos
		fr := VoxTransformFrame{
			Rotation:    IdentityVoxRotation(),
			RawRotation: voxIdentityRotByte,
		}
		if rawR, ok := fd["_r"]; ok && strings.TrimSpace(rawR) != "" {
			rv, err := strconv.ParseInt(strings.TrimSpace(rawR), 10, 32)
			if err != nil || rv < 0 || rv > 255 {
				return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) frame %d invalid _r %q", ErrInvalidVox, nodeID, i, rawR)
			}
			rot, err := DecodeVoxRotation(byte(rv))
			if err != nil {
				return VoxTransformNode{}, fmt.Errorf("nTRN(%d) frame %d: %w", nodeID, i, err)
			}
			fr.Rotation = rot
			fr.RawRotation = byte(rv)
		}
		if rawT, ok := fd["_t"]; ok && strings.TrimSpace(rawT) != "" {
			t, err := parseVoxInt3(rawT)
			if err != nil {
				return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) frame %d invalid _t %q: %v", ErrInvalidVox, nodeID, i, rawT, err)
			}
			fr.Translation = t
		}
		if rawF, ok := fd["_f"]; ok && strings.TrimSpace(rawF) != "" {
			fv, err := strconv.ParseInt(strings.TrimSpace(rawF), 10, 32)
			if err != nil || fv < 0 {
				return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) frame %d invalid _f %q", ErrInvalidVox, nodeID, i, rawF)
			}
			fr.Frame = int(fv)
			fr.HasFrame = true
		}
		frames[i] = fr
	}
	if pos != len(content) {
		return VoxTransformNode{}, fmt.Errorf("%w: nTRN(%d) has %d trailing bytes", ErrInvalidVox, nodeID, len(content)-pos)
	}

	return VoxTransformNode{
		ID:         nodeID,
		Name:       attrs["_name"],
		Hidden:     hidden,
		ChildID:    childID,
		LayerID:    layerID,
		Frames:     frames,
		Attributes: attrs,
	}, nil
}

func parseVoxGroupNode(content []byte) (VoxGroupNode, error) {
	if len(content) < 4 {
		return VoxGroupNode{}, fmt.Errorf("%w: nGRP chunk truncated", ErrInvalidVox)
	}
	nodeID := int(int32(binary.LittleEndian.Uint32(content[0:4])))
	attrs, pos, err := readVoxDict(content, 4)
	if err != nil {
		return VoxGroupNode{}, fmt.Errorf("%w: nGRP(%d) attrs: %v", ErrInvalidVox, nodeID, err)
	}
	if len(content)-pos < 4 {
		return VoxGroupNode{}, fmt.Errorf("%w: nGRP(%d) truncated child count", ErrInvalidVox, nodeID)
	}
	numChildren := int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
	pos += 4
	if numChildren < 0 || numChildren > voxMaxSceneNodes || int64(numChildren)*4 != int64(len(content)-pos) {
		return VoxGroupNode{}, fmt.Errorf("%w: nGRP(%d) invalid child count %d for %d remaining bytes", ErrInvalidVox, nodeID, numChildren, len(content)-pos)
	}
	children := make([]int, numChildren)
	for i := range numChildren {
		children[i] = int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
		pos += 4
	}
	return VoxGroupNode{
		ID:         nodeID,
		Children:   children,
		Attributes: attrs,
	}, nil
}

func parseVoxShapeNode(content []byte) (VoxShapeNode, error) {
	if len(content) < 4 {
		return VoxShapeNode{}, fmt.Errorf("%w: nSHP chunk truncated", ErrInvalidVox)
	}
	nodeID := int(int32(binary.LittleEndian.Uint32(content[0:4])))
	attrs, pos, err := readVoxDict(content, 4)
	if err != nil {
		return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) attrs: %v", ErrInvalidVox, nodeID, err)
	}
	if len(content)-pos < 4 {
		return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) truncated model count", ErrInvalidVox, nodeID)
	}
	numModels := int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
	pos += 4
	if numModels <= 0 || numModels > voxMaxSceneNodes || numModels > (len(content)-pos)/8 {
		return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) invalid model count %d", ErrInvalidVox, nodeID, numModels)
	}

	models := make([]VoxShapeModel, numModels)
	for i := range numModels {
		if len(content)-pos < 4 {
			return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) truncated model %d", ErrInvalidVox, nodeID, i)
		}
		modelID := int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
		pos += 4
		mAttrs, nextPos, err := readVoxDict(content, pos)
		if err != nil {
			return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) model %d attrs: %v", ErrInvalidVox, nodeID, i, err)
		}
		pos = nextPos
		sm := VoxShapeModel{
			ModelID:    modelID,
			Attributes: mAttrs,
		}
		if rawF, ok := mAttrs["_f"]; ok && strings.TrimSpace(rawF) != "" {
			fv, err := strconv.ParseInt(strings.TrimSpace(rawF), 10, 32)
			if err != nil || fv < 0 {
				return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) model %d invalid _f %q", ErrInvalidVox, nodeID, i, rawF)
			}
			sm.Frame = int(fv)
			sm.HasFrame = true
		}
		models[i] = sm
	}
	if pos != len(content) {
		return VoxShapeNode{}, fmt.Errorf("%w: nSHP(%d) has %d trailing bytes", ErrInvalidVox, nodeID, len(content)-pos)
	}

	return VoxShapeNode{
		ID:         nodeID,
		Models:     models,
		Attributes: attrs,
	}, nil
}

func parseVoxLayer(content []byte) (VoxLayer, error) {
	if len(content) < 4 {
		return VoxLayer{}, fmt.Errorf("%w: LAYR chunk truncated", ErrInvalidVox)
	}
	layerID := int(int32(binary.LittleEndian.Uint32(content[0:4])))
	if layerID < 0 {
		return VoxLayer{}, fmt.Errorf("%w: LAYR has negative id %d", ErrInvalidVox, layerID)
	}
	attrs, pos, err := readVoxDict(content, 4)
	if err != nil {
		return VoxLayer{}, fmt.Errorf("%w: LAYR(%d) attrs: %v", ErrInvalidVox, layerID, err)
	}
	if len(content)-pos != 4 {
		return VoxLayer{}, fmt.Errorf("%w: LAYR(%d) trailing size %d, want 4", ErrInvalidVox, layerID, len(content)-pos)
	}
	reservedID := int(int32(binary.LittleEndian.Uint32(content[pos : pos+4])))
	if reservedID != -1 {
		return VoxLayer{}, fmt.Errorf("%w: LAYR(%d) reserved id is %d, want -1", ErrInvalidVox, layerID, reservedID)
	}
	hidden, err := parseVoxBoolFlag(attrs["_hidden"])
	if err != nil {
		return VoxLayer{}, fmt.Errorf("%w: LAYR(%d) _hidden: %v", ErrInvalidVox, layerID, err)
	}
	return VoxLayer{
		ID:         layerID,
		Name:       attrs["_name"],
		Hidden:     hidden,
		Attributes: attrs,
	}, nil
}

func readVoxString(b []byte, pos int) (string, int, error) {
	if len(b)-pos < 4 {
		return "", pos, fmt.Errorf("truncated string length")
	}
	n := int(int32(binary.LittleEndian.Uint32(b[pos : pos+4])))
	pos += 4
	if n < 0 {
		return "", pos, fmt.Errorf("negative string length %d", n)
	}
	if n > voxMaxStringBytes {
		return "", pos, fmt.Errorf("string length %d exceeds max %d", n, voxMaxStringBytes)
	}
	if n > len(b)-pos {
		return "", pos, fmt.Errorf("string length %d exceeds remaining %d bytes", n, len(b)-pos)
	}
	return string(b[pos : pos+n]), pos + n, nil
}

func readVoxDict(b []byte, pos int) (map[string]string, int, error) {
	if len(b)-pos < 4 {
		return nil, pos, fmt.Errorf("truncated DICT entry count")
	}
	count := int(int32(binary.LittleEndian.Uint32(b[pos : pos+4])))
	pos += 4
	if count < 0 {
		return nil, pos, fmt.Errorf("negative DICT entry count %d", count)
	}
	if count > voxMaxDictEntries {
		return nil, pos, fmt.Errorf("DICT entry count %d exceeds max %d", count, voxMaxDictEntries)
	}
	// Each key-value pair takes at least 8 bytes (two 4-byte length prefixes).
	if count > (len(b)-pos)/8 {
		return nil, pos, fmt.Errorf("DICT entry count %d exceeds remaining %d bytes", count, len(b)-pos)
	}
	if count == 0 {
		return nil, pos, nil
	}
	dict := make(map[string]string, count)
	for range count {
		k, nextPos, err := readVoxString(b, pos)
		if err != nil {
			return nil, pos, err
		}
		pos = nextPos
		v, nextPos, err := readVoxString(b, pos)
		if err != nil {
			return nil, pos, err
		}
		pos = nextPos
		dict[k] = v
	}
	return dict, pos, nil
}

func parseVoxInt3(s string) ([3]int, error) {
	fields := strings.Fields(s)
	if len(fields) != 3 {
		return [3]int{}, fmt.Errorf("expected 3 integers, got %d", len(fields))
	}
	var out [3]int
	for i, f := range fields {
		v, err := strconv.ParseInt(f, 10, 32)
		if err != nil {
			return [3]int{}, fmt.Errorf("component %d: %w", i, err)
		}
		out[i] = int(v)
	}
	return out, nil
}

func parseVoxBoolFlag(s string) (bool, error) {
	s = strings.TrimSpace(s)
	switch s {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("expected 0 or 1, got %q", s)
	}
}

func validateVoxSceneGraph(s *VoxScene) (int, error) {
	hasNode := func(id int) bool {
		if _, ok := s.Transforms[id]; ok {
			return true
		}
		if _, ok := s.Groups[id]; ok {
			return true
		}
		_, ok := s.Shapes[id]
		return ok
	}

	allNodes := make([]int, 0, len(s.Transforms)+len(s.Groups)+len(s.Shapes))
	referenced := make(map[int]bool, len(s.Transforms)+len(s.Groups)+len(s.Shapes))

	for id, trn := range s.Transforms {
		allNodes = append(allNodes, id)
		if !hasNode(trn.ChildID) {
			return -1, fmt.Errorf("%w: nTRN(%d) references missing child node %d", ErrInvalidVox, id, trn.ChildID)
		}
		referenced[trn.ChildID] = true
	}
	for id, grp := range s.Groups {
		allNodes = append(allNodes, id)
		for _, cid := range grp.Children {
			if !hasNode(cid) {
				return -1, fmt.Errorf("%w: nGRP(%d) references missing child node %d", ErrInvalidVox, id, cid)
			}
			referenced[cid] = true
		}
	}
	for id, shp := range s.Shapes {
		allNodes = append(allNodes, id)
		for _, sm := range shp.Models {
			if sm.ModelID < 0 || sm.ModelID >= len(s.Models) {
				return -1, fmt.Errorf("%w: nSHP(%d) references out-of-range model id %d (models=%d)", ErrInvalidVox, id, sm.ModelID, len(s.Models))
			}
		}
	}
	slices.Sort(allNodes)

	// Detect cycles and excessive depth across the entire graph (0=unvisited,
	// 1=visiting, 2=visited), memoizing each node's maximum subtree height so
	// reverse-numbered node IDs cannot bypass the depth limit.
	state := make(map[int]uint8, len(allNodes))
	maxHeight := make(map[int]int, len(allNodes))
	var dfs func(id, depth int) (int, error)
	dfs = func(id, depth int) (int, error) {
		if depth > voxMaxSceneDepth {
			return 0, fmt.Errorf("%w: scene graph depth exceeds maximum %d", ErrInvalidVox, voxMaxSceneDepth)
		}
		switch state[id] {
		case 1:
			return 0, fmt.Errorf("%w: scene graph cycle detected at node %d", ErrInvalidVox, id)
		case 2:
			if depth+maxHeight[id] > voxMaxSceneDepth {
				return 0, fmt.Errorf("%w: scene graph depth %d exceeds maximum %d", ErrInvalidVox, depth+maxHeight[id], voxMaxSceneDepth)
			}
			return maxHeight[id], nil
		}
		state[id] = 1
		best := 0
		if trn, ok := s.Transforms[id]; ok {
			h, err := dfs(trn.ChildID, depth+1)
			if err != nil {
				return 0, err
			}
			best = h + 1
		} else if grp, ok := s.Groups[id]; ok {
			for _, cid := range grp.Children {
				h, err := dfs(cid, depth+1)
				if err != nil {
					return 0, err
				}
				if h+1 > best {
					best = h + 1
				}
			}
		}
		if best > voxMaxSceneDepth {
			return 0, fmt.Errorf("%w: scene graph depth %d exceeds maximum %d", ErrInvalidVox, best, voxMaxSceneDepth)
		}
		maxHeight[id] = best
		state[id] = 2
		return best, nil
	}

	for _, id := range allNodes {
		if state[id] == 0 {
			if _, err := dfs(id, 0); err != nil {
				return -1, err
			}
		}
	}

	if hasNode(0) && !referenced[0] {
		return 0, nil
	}
	for _, id := range allNodes {
		if !referenced[id] {
			return id, nil
		}
	}
	return -1, fmt.Errorf("%w: scene graph has no root node", ErrInvalidVox)
}

func selectVoxTransformFrame(frames []VoxTransformFrame, targetFrame int) VoxTransformFrame {
	if len(frames) == 0 {
		return VoxTransformFrame{
			Rotation:    IdentityVoxRotation(),
			RawRotation: voxIdentityRotByte,
		}
	}
	if len(frames) == 1 {
		return frames[0]
	}
	bestIdx := 0
	bestFrame := -1
	for i, f := range frames {
		idx := i
		if f.HasFrame {
			idx = f.Frame
		}
		if idx == targetFrame {
			return f
		}
		if idx < targetFrame && idx > bestFrame {
			bestFrame = idx
			bestIdx = i
		}
	}
	return frames[bestIdx]
}

func selectVoxShapeModel(models []VoxShapeModel, targetFrame int) (VoxShapeModel, bool) {
	if len(models) == 0 {
		return VoxShapeModel{}, false
	}
	if len(models) == 1 {
		return models[0], true
	}
	bestIdx := 0
	bestFrame := -1
	for i, m := range models {
		idx := i
		if m.HasFrame {
			idx = m.Frame
		}
		if idx == targetFrame {
			return m, true
		}
		if idx < targetFrame && idx > bestFrame {
			bestFrame = idx
			bestIdx = i
		}
	}
	return models[bestIdx], true
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func exceedsCoordAbs(v int64) bool {
	return v < -voxMaxCoordAbs || v > voxMaxCoordAbs
}

var srgbToLinearLUT = func() [256]float32 {
	var lut [256]float32
	for i := range 256 {
		s := float64(i) / 255.0
		if s <= 0.04045 {
			lut[i] = float32(s / 12.92)
		} else {
			lut[i] = float32(math.Pow((s+0.055)/1.055, 2.4))
		}
	}
	return lut
}()

// Official MagicaVoxel default 256-color palette (0xAABBGGRR little-endian,
// indexed directly by MagicaVoxel colorIndex 0..255).
var defaultVoxPalettePacked = [256]uint32{
	0x00000000, 0xffffffff, 0xffccffff, 0xff99ffff, 0xff66ffff, 0xff33ffff, 0xff00ffff, 0xffffccff, 0xffccccff, 0xff99ccff, 0xff66ccff, 0xff33ccff, 0xff00ccff, 0xffff99ff, 0xffcc99ff, 0xff9999ff,
	0xff6699ff, 0xff3399ff, 0xff0099ff, 0xffff66ff, 0xffcc66ff, 0xff9966ff, 0xff6666ff, 0xff3366ff, 0xff0066ff, 0xffff33ff, 0xffcc33ff, 0xff9933ff, 0xff6633ff, 0xff3333ff, 0xff0033ff, 0xffff00ff,
	0xffcc00ff, 0xff9900ff, 0xff6600ff, 0xff3300ff, 0xff0000ff, 0xffffffcc, 0xffccffcc, 0xff99ffcc, 0xff66ffcc, 0xff33ffcc, 0xff00ffcc, 0xffffcccc, 0xffcccccc, 0xff99cccc, 0xff66cccc, 0xff33cccc,
	0xff00cccc, 0xffff99cc, 0xffcc99cc, 0xff9999cc, 0xff6699cc, 0xff3399cc, 0xff0099cc, 0xffff66cc, 0xffcc66cc, 0xff9966cc, 0xff6666cc, 0xff3366cc, 0xff0066cc, 0xffff33cc, 0xffcc33cc, 0xff9933cc,
	0xff6633cc, 0xff3333cc, 0xff0033cc, 0xffff00cc, 0xffcc00cc, 0xff9900cc, 0xff6600cc, 0xff3300cc, 0xff0000cc, 0xffffff99, 0xffccff99, 0xff99ff99, 0xff66ff99, 0xff33ff99, 0xff00ff99, 0xffffcc99,
	0xffcccc99, 0xff99cc99, 0xff66cc99, 0xff33cc99, 0xff00cc99, 0xffff9999, 0xffcc9999, 0xff999999, 0xff669999, 0xff339999, 0xff009999, 0xffff6699, 0xffcc6699, 0xff996699, 0xff666699, 0xff336699,
	0xff006699, 0xffff3399, 0xffcc3399, 0xff993399, 0xff663399, 0xff333399, 0xff003399, 0xffff0099, 0xffcc0099, 0xff990099, 0xff660099, 0xff330099, 0xff000099, 0xffffff66, 0xffccff66, 0xff99ff66,
	0xff66ff66, 0xff33ff66, 0xff00ff66, 0xffffcc66, 0xffcccc66, 0xff99cc66, 0xff66cc66, 0xff33cc66, 0xff00cc66, 0xffff9966, 0xffcc9966, 0xff999966, 0xff669966, 0xff339966, 0xff009966, 0xffff6666,
	0xffcc6666, 0xff996666, 0xff666666, 0xff336666, 0xff006666, 0xffff3366, 0xffcc3366, 0xff993366, 0xff663366, 0xff333366, 0xff003366, 0xffff0066, 0xffcc0066, 0xff990066, 0xff660066, 0xff330066,
	0xff000066, 0xffffff33, 0xffccff33, 0xff99ff33, 0xff66ff33, 0xff33ff33, 0xff00ff33, 0xffffcc33, 0xffcccc33, 0xff99cc33, 0xff66cc33, 0xff33cc33, 0xff00cc33, 0xffff9933, 0xffcc9933, 0xff999933,
	0xff669933, 0xff339933, 0xff009933, 0xffff6633, 0xffcc6633, 0xff996633, 0xff666633, 0xff336633, 0xff006633, 0xffff3333, 0xffcc3333, 0xff993333, 0xff663333, 0xff333333, 0xff003333, 0xffff0033,
	0xffcc0033, 0xff990033, 0xff660033, 0xff330033, 0xff000033, 0xffffff00, 0xffccff00, 0xff99ff00, 0xff66ff00, 0xff33ff00, 0xff00ff00, 0xffffcc00, 0xffcccc00, 0xff99cc00, 0xff66cc00, 0xff33cc00,
	0xff00cc00, 0xffff9900, 0xffcc9900, 0xff999900, 0xff669900, 0xff339900, 0xff009900, 0xffff6600, 0xffcc6600, 0xff996600, 0xff666600, 0xff336600, 0xff006600, 0xffff3300, 0xffcc3300, 0xff993300,
	0xff663300, 0xff333300, 0xff003300, 0xffff0000, 0xffcc0000, 0xff990000, 0xff660000, 0xff330000, 0xff0000ee, 0xff0000dd, 0xff0000bb, 0xff0000aa, 0xff000088, 0xff000077, 0xff000055, 0xff000044,
	0xff000022, 0xff000011, 0xff00ee00, 0xff00dd00, 0xff00bb00, 0xff00aa00, 0xff008800, 0xff007700, 0xff005500, 0xff004400, 0xff002200, 0xff001100, 0xffee0000, 0xffdd0000, 0xffbb0000, 0xffaa0000,
	0xff880000, 0xff770000, 0xff550000, 0xff440000, 0xff220000, 0xff110000, 0xffeeeeee, 0xffdddddd, 0xffbbbbbb, 0xffaaaaaa, 0xff888888, 0xff777777, 0xff555555, 0xff444444, 0xff222222, 0xff111111,
}
