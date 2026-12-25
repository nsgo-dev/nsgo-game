package render3d

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"math"
	"math/bits"
	pathpkg "path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidOpenVDB is wrapped by every error returned by [LoadOpenVDB],
// [LoadOpenVDBBytes], [LoadOpenVDBFS], and [OpenVDBGrid] densification helpers
// for malformed, truncated, unsupported, or oversized OpenVDB data.
var ErrInvalidOpenVDB = errors.New("render3d: invalid OpenVDB")

const (
	openVDBMagic                  = uint64(0x0000000056444220) // " BDV\0\0\0\0" LE
	openVDBMinFileVersion         = 221
	openVDBMaxFileVersion         = 225
	openVDBVerNodeMaskCompression = 222

	openVDBLeafLog2Dim      = 3
	openVDBLeafDim          = 1 << openVDBLeafLog2Dim       // 8
	openVDBLeafSize         = 1 << (3 * openVDBLeafLog2Dim) // 512
	openVDBLeafMaskWords    = openVDBLeafSize / 64          // 8
	openVDBInternal1Log2Dim = 4
	openVDBInternal1Dim     = 1 << openVDBInternal1Log2Dim       // 16
	openVDBInternal1Size    = 1 << (3 * openVDBInternal1Log2Dim) // 4096
	openVDBInternal1Words   = openVDBInternal1Size / 64          // 64
	openVDBInternal2Log2Dim = 5
	openVDBInternal2Dim     = 1 << openVDBInternal2Log2Dim       // 32
	openVDBInternal2Size    = 1 << (3 * openVDBInternal2Log2Dim) // 32768
	openVDBInternal2Words   = openVDBInternal2Size / 64          // 512

	openVDBInternal1VoxelDim = openVDBLeafDim                                 // 8
	openVDBInternal2VoxelDim = openVDBLeafDim * openVDBInternal1Dim           // 128
	openVDBRootTileVoxelDim  = openVDBInternal2VoxelDim * openVDBInternal2Dim // 4096

	// Mask compression metadata byte values from openvdb/io/Compression.h.
	vdbMaskNoMaskOrInactiveVals = 0
	vdbMaskNoMaskAndMinusBG     = 1
	vdbMaskNoMaskAndOneInactive = 2
	vdbMaskMaskAndNoInactive    = 3
	vdbMaskMaskAndOneInactive   = 4
	vdbMaskMaskAndTwoInactive   = 5
	vdbMaskNoMaskAndAllVals     = 6

	// Memory and count safety caps against malformed or hostile inputs.
	maxOpenVDBFileBytes       = 256 << 20 // 256 MiB
	maxOpenVDBMetadataEntries = 4096
	maxOpenVDBMetadataBytes   = 16 << 20 // 16 MiB per entry
	maxOpenVDBStringBytes     = 1 << 20  // 1 MiB
	maxOpenVDBGrids           = 1024
	maxOpenVDBRootTiles       = 1_000_000
	maxOpenVDBRootChildren    = 1_000_000
	maxOpenVDBLeafNodes       = 2_000_000
	maxOpenVDBDenseVoxels     = 32_000_000
	maxOpenVDBCompressedChunk = 64 << 20 // 64 MiB
)

// OpenVDBCompression is a bitmask of OpenVDB per-grid or file compression flags.
type OpenVDBCompression uint32

const (
	OpenVDBCompressNone       OpenVDBCompression = 0
	OpenVDBCompressZip        OpenVDBCompression = 0x1
	OpenVDBCompressActiveMask OpenVDBCompression = 0x2
	OpenVDBCompressBlosc      OpenVDBCompression = 0x4
)

// OpenVDBValueType identifies the decoded voxel value type of an [OpenVDBGrid].
type OpenVDBValueType string

const (
	OpenVDBFloat     OpenVDBValueType = "float"
	OpenVDBHalfFloat OpenVDBValueType = "half"
	OpenVDBDouble    OpenVDBValueType = "double"
	OpenVDBVec3S     OpenVDBValueType = "vec3s"
	OpenVDBVec3D     OpenVDBValueType = "vec3d"
	OpenVDBBool      OpenVDBValueType = "bool"
	OpenVDBMask      OpenVDBValueType = "mask"
	OpenVDBInt32     OpenVDBValueType = "int32"
	OpenVDBInt64     OpenVDBValueType = "int64"
)

// IsVector reports whether t stores 3-component vector voxels.
func (t OpenVDBValueType) IsVector() bool {
	return t == OpenVDBVec3S || t == OpenVDBVec3D
}

// OpenVDBCoord is an integer index-space voxel coordinate (i, j, k).
type OpenVDBCoord struct {
	X, Y, Z int32
}

// OpenVDBBounds is an inclusive index-space bounding box [Min, Max].
type OpenVDBBounds struct {
	Min   OpenVDBCoord
	Max   OpenVDBCoord
	Empty bool
}

// Size returns the voxel dimensions (nx, ny, nz) spanned by b, or (0, 0, 0) when
// b is empty or inverted.
func (b OpenVDBBounds) Size() (int, int, int) {
	if b.Empty || b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z {
		return 0, 0, 0
	}
	nx := int64(b.Max.X) - int64(b.Min.X) + 1
	ny := int64(b.Max.Y) - int64(b.Min.Y) + 1
	nz := int64(b.Max.Z) - int64(b.Min.Z) + 1
	if nx <= 0 || ny <= 0 || nz <= 0 || nx > maxOpenVDBDenseVoxels || ny > maxOpenVDBDenseVoxels || nz > maxOpenVDBDenseVoxels {
		return 0, 0, 0
	}
	return int(nx), int(ny), int(nz)
}

func (b *OpenVDBBounds) expandPoint(c OpenVDBCoord) {
	if b.Empty {
		b.Min = c
		b.Max = c
		b.Empty = false
		return
	}
	if c.X < b.Min.X {
		b.Min.X = c.X
	}
	if c.Y < b.Min.Y {
		b.Min.Y = c.Y
	}
	if c.Z < b.Min.Z {
		b.Min.Z = c.Z
	}
	if c.X > b.Max.X {
		b.Max.X = c.X
	}
	if c.Y > b.Max.Y {
		b.Max.Y = c.Y
	}
	if c.Z > b.Max.Z {
		b.Max.Z = c.Z
	}
}

func (b *OpenVDBBounds) expandBox(minC, maxC OpenVDBCoord) {
	b.expandPoint(minC)
	b.expandPoint(maxC)
}

// OpenVDBMetadataValue stores one typed entry from a file or grid metadata dictionary.
// Unknown metadata types are preserved via Type and Raw with a nil Value.
type OpenVDBMetadataValue struct {
	Type  string
	Value any
	Raw   []byte
}

// StringValue returns the string value when m holds a "string" metadata entry.
func (m OpenVDBMetadataValue) StringValue() (string, bool) {
	s, ok := m.Value.(string)
	return s, ok
}

// BoolValue returns the bool value when m holds a "bool" metadata entry.
func (m OpenVDBMetadataValue) BoolValue() (bool, bool) {
	v, ok := m.Value.(bool)
	return v, ok
}

// Int64Value returns the integer value for "int32" or "int64" metadata entries.
func (m OpenVDBMetadataValue) Int64Value() (int64, bool) {
	switch v := m.Value.(type) {
	case int32:
		return int64(v), true
	case int64:
		return v, true
	default:
		return 0, false
	}
}

// Float64Value returns the floating-point value for "float" or "double" metadata entries.
func (m OpenVDBMetadataValue) Float64Value() (float64, bool) {
	switch v := m.Value.(type) {
	case float32:
		return float64(v), true
	case float64:
		return v, true
	default:
		return 0, false
	}
}

// Vec3iValue returns the 3D integer vector when m holds a "vec3i" metadata entry.
func (m OpenVDBMetadataValue) Vec3iValue() ([3]int32, bool) {
	v, ok := m.Value.([3]int32)
	return v, ok
}

// Vec3fValue returns the 3D float32 vector when m holds a "vec3s" metadata entry.
func (m OpenVDBMetadataValue) Vec3fValue() ([3]float32, bool) {
	v, ok := m.Value.([3]float32)
	return v, ok
}

// Vec3dValue returns the 3D float64 vector when m holds a "vec3d" metadata entry.
func (m OpenVDBMetadataValue) Vec3dValue() ([3]float64, bool) {
	v, ok := m.Value.([3]float64)
	return v, ok
}

// OpenVDBTransform describes a grid's index-to-world coordinate transform.
type OpenVDBTransform struct {
	Type         string
	Matrix       math3d.Mat4
	VoxelSize    [3]float64
	FrustumBBox  [2][3]float64
	FrustumTaper float64
	FrustumDepth float64
}

// OpenVDBGridStats reports active voxel statistics matching OpenVDB's vdb_print output.
type OpenVDBGridStats struct {
	ActiveVoxels uint64
	ActiveTiles  int
	LeafCount    int
	Bounds       OpenVDBBounds
	MinValue     float32
	MaxValue     float32
	HasMinMax    bool
}

// OpenVDBFile holds the parsed header, file-level metadata, and sparse grids of
// an OpenVDB (.vdb) file.
type OpenVDBFile struct {
	FileVersion    uint32
	LibraryMajor   uint32
	LibraryMinor   uint32
	HasGridOffsets bool
	Compression    OpenVDBCompression
	UUID           string
	Metadata       map[string]OpenVDBMetadataValue
	Grids          []*OpenVDBGrid
}

// Grid returns the first grid whose Name or UniqueName matches name, or nil.
func (f *OpenVDBFile) Grid(name string) *OpenVDBGrid {
	if f == nil {
		return nil
	}
	for _, g := range f.Grids {
		if g != nil && (g.Name == name || g.UniqueName == name) {
			return g
		}
	}
	return nil
}

// GridNames returns the display names of all grids in file order, those whose tree was not decoded included.
func (f *OpenVDBFile) GridNames() []string {
	if f == nil || len(f.Grids) == 0 {
		return nil
	}
	names := make([]string, 0, len(f.Grids))
	for _, g := range f.Grids {
		if g != nil {
			names = append(names, g.Name)
		}
	}
	return names
}

type openvdbTile struct {
	active bool
	val    [3]float32
}

type openvdbLeaf struct {
	origin    OpenVDBCoord
	valueMask [openVDBLeafMaskWords]uint64
	scalar    []float32    // len 512 for scalar/bool/int grids; nil for mask/vec3
	vec3      [][3]float32 // len 512 for vec3 grids; nil otherwise
}

func (l *openvdbLeaf) isActive(offset int) bool {
	return (l.valueMask[offset>>6] & (uint64(1) << (offset & 63))) != 0
}

func (l *openvdbLeaf) value(offset int, isMask bool) [3]float32 {
	if isMask {
		if l.isActive(offset) {
			return [3]float32{1, 0, 0}
		}
		return [3]float32{}
	}
	if l.vec3 != nil {
		return l.vec3[offset]
	}
	if l.scalar != nil {
		return [3]float32{l.scalar[offset], 0, 0}
	}
	return [3]float32{}
}

// openvdbTree holds the shared sparse voxel tree so instanced grids can share it.
type openvdbTree struct {
	valueType        OpenVDBValueType
	background       [3]float32
	leaves           map[OpenVDBCoord]*openvdbLeaf
	tiles8           map[OpenVDBCoord]openvdbTile // InternalNode1 tiles (8^3)
	tiles128         map[OpenVDBCoord]openvdbTile // InternalNode2 tiles (128^3)
	tiles4096        map[OpenVDBCoord]openvdbTile // RootNode tiles (4096^3)
	activeVoxelCount uint64
	activeTileCount  int
	bounds           OpenVDBBounds
}

// OpenVDBGrid represents one sparse volumetric grid decoded from an OpenVDB file.
type OpenVDBGrid struct {
	Name       string
	UniqueName string
	GridType   string
	// ValueType is empty for a grid whose GridType the reader does not decode, such as a point-data or vec3i tree: the grid keeps its name, metadata and transform, but holds no voxels and densifying it is an error.
	ValueType      OpenVDBValueType
	InstanceParent string
	Compression    OpenVDBCompression
	Metadata       map[string]OpenVDBMetadataValue
	TransformInfo  OpenVDBTransform

	tree *openvdbTree
}

// Bounds returns the inclusive index-space bounding box of all active voxels
// and active tiles in g.
func (g *OpenVDBGrid) Bounds() OpenVDBBounds {
	if g == nil || g.tree == nil {
		return OpenVDBBounds{Empty: true}
	}
	return g.tree.bounds
}

// Background returns the scalar background value of g (component 0 for vector grids).
func (g *OpenVDBGrid) Background() float32 {
	if g == nil || g.tree == nil {
		return 0
	}
	return g.tree.background[0]
}

// BackgroundVec3 returns the 3-component background value of g.
func (g *OpenVDBGrid) BackgroundVec3() [3]float32 {
	if g == nil || g.tree == nil {
		return [3]float32{}
	}
	return g.tree.background
}

// Transform returns g's index-to-world transformation matrix.
func (g *OpenVDBGrid) Transform() math3d.Mat4 {
	if g == nil {
		return math3d.Mat4Identity()
	}
	return g.TransformInfo.Matrix
}

// ActiveVoxelCount returns the total number of active voxels in g (both active
// leaf voxels and voxels covered by active tiles).
func (g *OpenVDBGrid) ActiveVoxelCount() uint64 {
	if g == nil || g.tree == nil {
		return 0
	}
	return g.tree.activeVoxelCount
}

// LeafCount returns the number of allocated 8x8x8 leaf nodes in g.
func (g *OpenVDBGrid) LeafCount() int {
	if g == nil || g.tree == nil {
		return 0
	}
	return len(g.tree.leaves)
}

// Value returns the scalar voxel value at index coordinate (i, j, k), or
// Background() when the coordinate is not explicitly stored.
func (g *OpenVDBGrid) Value(i, j, k int32) float32 {
	v, _ := g.probe(i, j, k)
	return v[0]
}

// ValueVec3 returns the 3-component voxel value at index coordinate (i, j, k),
// or BackgroundVec3() when the coordinate is not explicitly stored.
func (g *OpenVDBGrid) ValueVec3(i, j, k int32) [3]float32 {
	v, _ := g.probe(i, j, k)
	return v
}

// IsActive reports whether the voxel at index coordinate (i, j, k) is active.
func (g *OpenVDBGrid) IsActive(i, j, k int32) bool {
	_, active := g.probe(i, j, k)
	return active
}

// ActiveVoxels iterates the active voxels stored in g's leaves with their values, a scalar in component 0, at a cost that follows their number rather than the bounding box. Voxels an active tile covers are in [OpenVDBGrid.ActiveTiles] instead. Leaves come in order of their origin's X, then Y, then Z, and a leaf's voxels in the same order.
func (g *OpenVDBGrid) ActiveVoxels() iter.Seq2[OpenVDBCoord, [3]float32] {
	return func(yield func(OpenVDBCoord, [3]float32) bool) {
		if g == nil || g.tree == nil {
			return
		}
		isMask := g.tree.valueType == OpenVDBMask
		for _, origin := range slices.SortedFunc(maps.Keys(g.tree.leaves), OpenVDBCoord.compare) {
			leaf := g.tree.leaves[origin]
			for w := range openVDBLeafMaskWords {
				for word := leaf.valueMask[w]; word != 0; word &= word - 1 {
					off := w*64 + bits.TrailingZeros64(word)
					c := OpenVDBCoord{X: origin.X + int32(off>>6), Y: origin.Y + int32(off>>3&7), Z: origin.Z + int32(off&7)}
					if !yield(c, leaf.value(off, isMask)) {
						return
					}
				}
			}
		}
	}
}

// ActiveTiles iterates the active tiles of g, each a box of 8, 128 or 4096 voxels a side that holds one value, with their inclusive index bounds, in order of Min's X, then Y, then Z.
func (g *OpenVDBGrid) ActiveTiles() iter.Seq2[OpenVDBBounds, [3]float32] {
	return func(yield func(OpenVDBBounds, [3]float32) bool) {
		if g == nil || g.tree == nil {
			return
		}
		type box struct {
			bounds OpenVDBBounds
			val    [3]float32
		}
		tiles := make([]box, 0, g.tree.activeTileCount)
		add := func(level map[OpenVDBCoord]openvdbTile, dim int32) {
			for o, tile := range level {
				if tile.active {
					tiles = append(tiles, box{OpenVDBBounds{Min: o, Max: OpenVDBCoord{X: o.X + dim - 1, Y: o.Y + dim - 1, Z: o.Z + dim - 1}}, tile.val})
				}
			}
		}
		add(g.tree.tiles8, openVDBLeafDim)
		add(g.tree.tiles128, openVDBInternal2VoxelDim)
		add(g.tree.tiles4096, openVDBRootTileVoxelDim)
		slices.SortFunc(tiles, func(a, b box) int { return a.bounds.Min.compare(b.bounds.Min) })
		for _, t := range tiles {
			if !yield(t.bounds, t.val) {
				return
			}
		}
	}
}

// compare orders coordinates by X, then Y, then Z.
func (c OpenVDBCoord) compare(o OpenVDBCoord) int {
	return cmp.Or(cmp.Compare(c.X, o.X), cmp.Compare(c.Y, o.Y), cmp.Compare(c.Z, o.Z))
}

func (g *OpenVDBGrid) probe(i, j, k int32) ([3]float32, bool) {
	if g == nil || g.tree == nil {
		return [3]float32{}, false
	}
	t := g.tree
	leafOrg := OpenVDBCoord{X: i &^ (openVDBLeafDim - 1), Y: j &^ (openVDBLeafDim - 1), Z: k &^ (openVDBLeafDim - 1)}
	if leaf, ok := t.leaves[leafOrg]; ok {
		off := int(((i & 7) << 6) | ((j & 7) << 3) | (k & 7))
		return leaf.value(off, t.valueType == OpenVDBMask), leaf.isActive(off)
	}
	if len(t.tiles8) > 0 {
		if tile, ok := t.tiles8[leafOrg]; ok {
			return tile.val, tile.active
		}
	}
	if len(t.tiles128) > 0 {
		o128 := OpenVDBCoord{
			X: i &^ (openVDBInternal2VoxelDim - 1),
			Y: j &^ (openVDBInternal2VoxelDim - 1),
			Z: k &^ (openVDBInternal2VoxelDim - 1),
		}
		if tile, ok := t.tiles128[o128]; ok {
			return tile.val, tile.active
		}
	}
	if len(t.tiles4096) > 0 {
		o4096 := OpenVDBCoord{
			X: i &^ (openVDBRootTileVoxelDim - 1),
			Y: j &^ (openVDBRootTileVoxelDim - 1),
			Z: k &^ (openVDBRootTileVoxelDim - 1),
		}
		if tile, ok := t.tiles4096[o4096]; ok {
			return tile.val, tile.active
		}
	}
	return t.background, false
}

// Stats computes active voxel counts, bounds, and active scalar value min/max
// matching OpenVDB's vdb_print summary.
func (g *OpenVDBGrid) Stats() OpenVDBGridStats {
	if g == nil || g.tree == nil {
		return OpenVDBGridStats{Bounds: OpenVDBBounds{Empty: true}}
	}
	t := g.tree
	st := OpenVDBGridStats{
		ActiveVoxels: t.activeVoxelCount,
		ActiveTiles:  t.activeTileCount,
		LeafCount:    len(t.leaves),
		Bounds:       t.bounds,
	}
	updateMinMax := func(v float32) {
		if !finite(v) {
			return
		}
		if !st.HasMinMax {
			st.MinValue = v
			st.MaxValue = v
			st.HasMinMax = true
			return
		}
		if v < st.MinValue {
			st.MinValue = v
		}
		if v > st.MaxValue {
			st.MaxValue = v
		}
	}
	for _, tile := range t.tiles8 {
		if tile.active {
			updateMinMax(tile.val[0])
		}
	}
	for _, tile := range t.tiles128 {
		if tile.active {
			updateMinMax(tile.val[0])
		}
	}
	for _, tile := range t.tiles4096 {
		if tile.active {
			updateMinMax(tile.val[0])
		}
	}
	isMask := t.valueType == OpenVDBMask
	for _, leaf := range t.leaves {
		for w := range openVDBLeafMaskWords {
			word := leaf.valueMask[w]
			for word != 0 {
				bit := bits.TrailingZeros64(word)
				off := w*64 + bit
				v := leaf.value(off, isMask)
				updateMinMax(v[0])
				word &= word - 1
			}
		}
	}
	return st
}

// --- Densification & GPU Upload Helpers ---

// noTreeErr reports why g has no voxels to densify, naming the grid's type when the reader kept the grid without decoding it.
func (g *OpenVDBGrid) noTreeErr() error {
	if g != nil && g.tree == nil && g.GridType != "" {
		return fmt.Errorf("%w: grid %q has unsupported type %q", ErrInvalidOpenVDB, g.Name, g.GridType)
	}
	if g == nil || g.tree == nil {
		return fmt.Errorf("%w: nil grid", ErrInvalidOpenVDB)
	}
	return nil
}

func (g *OpenVDBGrid) resolveBounds(bounds *OpenVDBBounds) (OpenVDBBounds, int, int, int, error) {
	if err := g.noTreeErr(); err != nil {
		return OpenVDBBounds{Empty: true}, 0, 0, 0, err
	}
	b := g.tree.bounds
	if bounds != nil {
		b = *bounds
	}
	if b.Empty || b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z {
		return OpenVDBBounds{Empty: true}, 0, 0, 0, fmt.Errorf("%w: empty or inverted densification bounds", ErrInvalidOpenVDB)
	}
	nx64 := int64(b.Max.X) - int64(b.Min.X) + 1
	ny64 := int64(b.Max.Y) - int64(b.Min.Y) + 1
	nz64 := int64(b.Max.Z) - int64(b.Min.Z) + 1
	if nx64 <= 0 || ny64 <= 0 || nz64 <= 0 || nx64 > maxOpenVDBDenseVoxels || ny64 > maxOpenVDBDenseVoxels || nz64 > maxOpenVDBDenseVoxels {
		return OpenVDBBounds{Empty: true}, 0, 0, 0, fmt.Errorf("%w: densification bounds %dx%dx%d exceed limit %d", ErrInvalidOpenVDB, nx64, ny64, nz64, maxOpenVDBDenseVoxels)
	}
	xy := uint64(nx64) * uint64(ny64)
	if xy > maxOpenVDBDenseVoxels || xy*uint64(nz64) > maxOpenVDBDenseVoxels {
		return OpenVDBBounds{Empty: true}, 0, 0, 0, fmt.Errorf("%w: densification voxel count %dx%dx%d exceeds limit %d", ErrInvalidOpenVDB, nx64, ny64, nz64, maxOpenVDBDenseVoxels)
	}
	return b, int(nx64), int(ny64), int(nz64), nil
}

// DensifyFloat32 samples g over bounds (or g.Bounds() when bounds is nil) into
// an X-fastest float32 slice (index = x + nx*(y + ny*z)) and returns its
// dimensions [nx, ny, nz].
func (g *OpenVDBGrid) DensifyFloat32(bounds *OpenVDBBounds) ([]float32, [3]int, error) {
	b, nx, ny, nz, err := g.resolveBounds(bounds)
	if err != nil {
		return nil, [3]int{}, err
	}
	t := g.tree
	isMask := t.valueType == OpenVDBMask
	out := make([]float32, nx*ny*nz)
	idx := 0
	for z := range nz {
		k := b.Min.Z + int32(z)
		leafZ := k &^ (openVDBLeafDim - 1)
		localZ := int(k & 7)
		for y := range ny {
			j := b.Min.Y + int32(y)
			leafY := j &^ (openVDBLeafDim - 1)
			localY := int(j&7) << 3
			var (
				cachedLeafX int32
				cachedLeaf  *openvdbLeaf
				hasCache    bool
			)
			for x := range nx {
				i := b.Min.X + int32(x)
				leafX := i &^ (openVDBLeafDim - 1)
				if !hasCache || leafX != cachedLeafX {
					cachedLeafX = leafX
					cachedLeaf = t.leaves[OpenVDBCoord{X: leafX, Y: leafY, Z: leafZ}]
					hasCache = true
				}
				if cachedLeaf != nil {
					off := (int(i&7) << 6) | localY | localZ
					out[idx] = cachedLeaf.value(off, isMask)[0]
				} else {
					out[idx] = g.probeTileOrBackground(i, j, k)[0]
				}
				idx++
			}
		}
	}
	return out, [3]int{nx, ny, nz}, nil
}

// DensifyVec3 samples g over bounds (or g.Bounds() when bounds is nil) into an
// X-fastest [3]float32 slice (index = x + nx*(y + ny*z)) and returns its
// dimensions [nx, ny, nz].
func (g *OpenVDBGrid) DensifyVec3(bounds *OpenVDBBounds) ([][3]float32, [3]int, error) {
	b, nx, ny, nz, err := g.resolveBounds(bounds)
	if err != nil {
		return nil, [3]int{}, err
	}
	t := g.tree
	isMask := t.valueType == OpenVDBMask
	out := make([][3]float32, nx*ny*nz)
	idx := 0
	for z := range nz {
		k := b.Min.Z + int32(z)
		leafZ := k &^ (openVDBLeafDim - 1)
		localZ := int(k & 7)
		for y := range ny {
			j := b.Min.Y + int32(y)
			leafY := j &^ (openVDBLeafDim - 1)
			localY := int(j&7) << 3
			var (
				cachedLeafX int32
				cachedLeaf  *openvdbLeaf
				hasCache    bool
			)
			for x := range nx {
				i := b.Min.X + int32(x)
				leafX := i &^ (openVDBLeafDim - 1)
				if !hasCache || leafX != cachedLeafX {
					cachedLeafX = leafX
					cachedLeaf = t.leaves[OpenVDBCoord{X: leafX, Y: leafY, Z: leafZ}]
					hasCache = true
				}
				if cachedLeaf != nil {
					off := (int(i&7) << 6) | localY | localZ
					out[idx] = cachedLeaf.value(off, isMask)
				} else {
					out[idx] = g.probeTileOrBackground(i, j, k)
				}
				idx++
			}
		}
	}
	return out, [3]int{nx, ny, nz}, nil
}

func (g *OpenVDBGrid) probeTileOrBackground(i, j, k int32) [3]float32 {
	t := g.tree
	if len(t.tiles8) > 0 {
		o8 := OpenVDBCoord{X: i &^ (openVDBLeafDim - 1), Y: j &^ (openVDBLeafDim - 1), Z: k &^ (openVDBLeafDim - 1)}
		if tile, ok := t.tiles8[o8]; ok {
			return tile.val
		}
	}
	if len(t.tiles128) > 0 {
		o128 := OpenVDBCoord{
			X: i &^ (openVDBInternal2VoxelDim - 1),
			Y: j &^ (openVDBInternal2VoxelDim - 1),
			Z: k &^ (openVDBInternal2VoxelDim - 1),
		}
		if tile, ok := t.tiles128[o128]; ok {
			return tile.val
		}
	}
	if len(t.tiles4096) > 0 {
		o4096 := OpenVDBCoord{
			X: i &^ (openVDBRootTileVoxelDim - 1),
			Y: j &^ (openVDBRootTileVoxelDim - 1),
			Z: k &^ (openVDBRootTileVoxelDim - 1),
		}
		if tile, ok := t.tiles4096[o4096]; ok {
			return tile.val
		}
	}
	return t.background
}

// DensifyR16F packs g's scalar voxels over bounds (or g.Bounds() when nil) into
// tightly packed little-endian IEEE-754 float16 bytes (nx*ny*nz*2 bytes).
func (g *OpenVDBGrid) DensifyR16F(bounds *OpenVDBBounds) ([]byte, [3]int, error) {
	vals, dims, err := g.DensifyFloat32(bounds)
	if err != nil {
		return nil, [3]int{}, err
	}
	out := make([]byte, len(vals)*2)
	for i, v := range vals {
		if !finite(v) {
			v = 0
		}
		binary.LittleEndian.PutUint16(out[i*2:], float32ToFloat16(v))
	}
	return out, dims, nil
}

// DensifyFogVolumeDensityGrid densifies g over bounds (or g.Bounds() when nil)
// and normalizes values over [minVal, maxVal] into [0, 1] for
// [FogVolumeDensityGrid]. When minVal >= maxVal, the sampled region's own
// [min, max] range is used.
func (g *OpenVDBGrid) DensifyFogVolumeDensityGrid(bounds *OpenVDBBounds, minVal, maxVal float32) (*FogVolumeDensityGrid, error) {
	vals, dims, err := g.DensifyFloat32(bounds)
	if err != nil {
		return nil, err
	}
	lo, hi := resolveScalarWindow(vals, minVal, maxVal)
	span := float64(hi) - float64(lo)
	dens := make([]float32, len(vals))
	if span > 0 && !math.IsNaN(span) && !math.IsInf(span, 0) {
		inv := 1.0 / span
		for i, v := range vals {
			if !finite(v) {
				continue
			}
			dens[i] = clamp01(float32((float64(v) - float64(lo)) * inv))
		}
	}
	return &FogVolumeDensityGrid{
		NX:      dims[0],
		NY:      dims[1],
		NZ:      dims[2],
		Density: dens,
	}, nil
}

func resolveScalarWindow(vals []float32, minVal, maxVal float32) (float32, float32) {
	if finite(minVal) && finite(maxVal) && minVal < maxVal {
		return minVal, maxVal
	}
	var lo, hi float32
	found := false
	for _, v := range vals {
		if !finite(v) {
			continue
		}
		if !found {
			lo, hi, found = v, v, true
			continue
		}
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	return lo, hi
}

// OpenVDBDensifyOptions configures [OpenVDBGrid.DensifyTexture3DDesc] and
// [UploadOpenVDBTexture3D].
type OpenVDBDensifyOptions struct {
	// Label names the resulting 3D GPU texture.
	Label string
	// Bounds optionally restricts densification to an explicit inclusive IJK
	// region; nil uses the grid's active [OpenVDBGrid.Bounds].
	Bounds *OpenVDBBounds
	// Format selects the 3D texture format. [gpu.FormatUndefined] defaults to [gpu.FormatRGBA16Float] for vector grids and [gpu.FormatR32Float] for scalar grids, which [UploadOpenVDBTexture3D] replaces with RGBA16Float where the device's samplers cannot read R32Float. Supported formats: [gpu.FormatR8Unorm], [gpu.FormatR32Float], [gpu.FormatRGBA16Float], and [gpu.FormatRGBA32Float].
	Format gpu.TextureFormat
	// MinValue and MaxValue configure normalization when Format is
	// [gpu.FormatR8Unorm]. When MinValue >= MaxValue, the sampled region's own
	// min/max range is used.
	MinValue float32
	MaxValue float32
	// Retained keeps a CPU shadow copy inside NSGo for device-loss recovery.
	Retained bool
}

// DensifyTexture3DDesc densifies g into a validated [Texture3DDesc] ready for
// [UploadTexture3D].
func (g *OpenVDBGrid) DensifyTexture3DDesc(opts OpenVDBDensifyOptions) (Texture3DDesc, error) {
	if err := g.noTreeErr(); err != nil {
		return Texture3DDesc{}, err
	}
	format := opts.Format
	if format == gpu.FormatUndefined {
		if g.ValueType.IsVector() {
			format = gpu.FormatRGBA16Float
		} else {
			format = gpu.FormatR32Float
		}
	}
	label := opts.Label
	if label == "" {
		if g.Name != "" {
			label = "render3d.openvdb." + g.Name
		} else {
			label = "render3d.openvdb.volume3d"
		}
	}

	var (
		data []byte
		dims [3]int
		err  error
	)
	switch format {
	case gpu.FormatR8Unorm:
		var vals []float32
		vals, dims, err = g.DensifyFloat32(opts.Bounds)
		if err != nil {
			return Texture3DDesc{}, err
		}
		lo, hi := resolveScalarWindow(vals, opts.MinValue, opts.MaxValue)
		span := float64(hi) - float64(lo)
		data = make([]byte, len(vals))
		if span > 0 && !math.IsNaN(span) && !math.IsInf(span, 0) {
			inv := 255.0 / span
			for i, v := range vals {
				if !finite(v) {
					continue
				}
				scaled := (float64(v) - float64(lo)) * inv
				if scaled <= 0 {
					data[i] = 0
				} else if scaled >= 255 {
					data[i] = 255
				} else {
					data[i] = uint8(math.Round(scaled))
				}
			}
		}
	case gpu.FormatR32Float:
		var vals []float32
		vals, dims, err = g.DensifyFloat32(opts.Bounds)
		if err != nil {
			return Texture3DDesc{}, err
		}
		data = make([]byte, len(vals)*4)
		for i, v := range vals {
			if !finite(v) {
				v = 0
			}
			binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(v))
		}
	case gpu.FormatRGBA16Float:
		oneH := float32ToFloat16(1.0)
		if g.ValueType.IsVector() {
			var vecs [][3]float32
			vecs, dims, err = g.DensifyVec3(opts.Bounds)
			if err != nil {
				return Texture3DDesc{}, err
			}
			data = make([]byte, len(vecs)*8)
			for i, v := range vecs {
				off := i * 8
				binary.LittleEndian.PutUint16(data[off+0:], float32ToFloat16(sanitizeFinite32(v[0])))
				binary.LittleEndian.PutUint16(data[off+2:], float32ToFloat16(sanitizeFinite32(v[1])))
				binary.LittleEndian.PutUint16(data[off+4:], float32ToFloat16(sanitizeFinite32(v[2])))
				binary.LittleEndian.PutUint16(data[off+6:], oneH)
			}
		} else {
			var vals []float32
			vals, dims, err = g.DensifyFloat32(opts.Bounds)
			if err != nil {
				return Texture3DDesc{}, err
			}
			data = make([]byte, len(vals)*8)
			for i, v := range vals {
				h := float32ToFloat16(sanitizeFinite32(v))
				off := i * 8
				binary.LittleEndian.PutUint16(data[off+0:], h)
				binary.LittleEndian.PutUint16(data[off+2:], h)
				binary.LittleEndian.PutUint16(data[off+4:], h)
				binary.LittleEndian.PutUint16(data[off+6:], oneH)
			}
		}
	case gpu.FormatRGBA32Float:
		oneBits := math.Float32bits(1.0)
		if g.ValueType.IsVector() {
			var vecs [][3]float32
			vecs, dims, err = g.DensifyVec3(opts.Bounds)
			if err != nil {
				return Texture3DDesc{}, err
			}
			data = make([]byte, len(vecs)*16)
			for i, v := range vecs {
				off := i * 16
				binary.LittleEndian.PutUint32(data[off+0:], math.Float32bits(sanitizeFinite32(v[0])))
				binary.LittleEndian.PutUint32(data[off+4:], math.Float32bits(sanitizeFinite32(v[1])))
				binary.LittleEndian.PutUint32(data[off+8:], math.Float32bits(sanitizeFinite32(v[2])))
				binary.LittleEndian.PutUint32(data[off+12:], oneBits)
			}
		} else {
			var vals []float32
			vals, dims, err = g.DensifyFloat32(opts.Bounds)
			if err != nil {
				return Texture3DDesc{}, err
			}
			data = make([]byte, len(vals)*16)
			for i, v := range vals {
				bits32 := math.Float32bits(sanitizeFinite32(v))
				off := i * 16
				binary.LittleEndian.PutUint32(data[off+0:], bits32)
				binary.LittleEndian.PutUint32(data[off+4:], bits32)
				binary.LittleEndian.PutUint32(data[off+8:], bits32)
				binary.LittleEndian.PutUint32(data[off+12:], oneBits)
			}
		}
	default:
		return Texture3DDesc{}, fmt.Errorf("%w: unsupported 3D texture format %s", ErrInvalidOpenVDB, format)
	}

	desc := Texture3DDesc{
		Label:     label,
		Width:     uint32(dims[0]),
		Height:    uint32(dims[1]),
		Depth:     uint32(dims[2]),
		Format:    format,
		MipLevels: 1,
		Data:      data,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	}
	if err := desc.Validate(); err != nil {
		return Texture3DDesc{}, err
	}
	return desc, nil
}

// UploadOpenVDBTexture3D densifies grid according to opts and uploads it as a
// scope-owned [*GPUTexture3D] via [UploadTexture3D].
func UploadOpenVDBTexture3D(cx *core.Scope, dev *gpu.Device, grid *OpenVDBGrid, opts OpenVDBDensifyOptions) (*GPUTexture3D, error) {
	if opts.Format == gpu.FormatUndefined && !samplerReadsFormat(dev, gpu.FormatR32Float) {
		opts.Format = gpu.FormatRGBA16Float
	}
	desc, err := grid.DensifyTexture3DDesc(opts)
	if err != nil {
		return nil, err
	}
	return UploadTexture3D(cx, dev, desc)
}

func sanitizeFinite32(v float32) float32 {
	if !finite(v) {
		return 0
	}
	return v
}

// --- OpenVDB Loader Entry Points ---

// LoadOpenVDB reads and decodes an OpenVDB (.vdb) archive from r.
func LoadOpenVDB(r io.Reader) (*OpenVDBFile, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidOpenVDB)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxOpenVDBFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read: %w", ErrInvalidOpenVDB, err)
	}
	if len(data) > maxOpenVDBFileBytes {
		return nil, fmt.Errorf("%w: input exceeds %d byte limit", ErrInvalidOpenVDB, maxOpenVDBFileBytes)
	}
	return LoadOpenVDBBytes(data)
}

// LoadOpenVDBBytes decodes an OpenVDB (.vdb) archive from data.
func LoadOpenVDBBytes(data []byte) (*OpenVDBFile, error) {
	if len(data) > maxOpenVDBFileBytes {
		return nil, fmt.Errorf("%w: input exceeds %d byte limit", ErrInvalidOpenVDB, maxOpenVDBFileBytes)
	}
	rd := &vdbReader{data: data}
	return rd.readFile()
}

// LoadOpenVDBFS reads and decodes an OpenVDB (.vdb) file at path from fsys.
func LoadOpenVDBFS(fsys fs.FS, path string) (*OpenVDBFile, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: nil fs.FS", ErrInvalidOpenVDB)
	}
	cleanPath := pathpkg.Clean(path)
	f, err := fsys.Open(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("%w: open %s: %w", ErrInvalidOpenVDB, path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOpenVDBFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrInvalidOpenVDB, path, err)
	}
	if len(data) > maxOpenVDBFileBytes {
		return nil, fmt.Errorf("%w: file %s exceeds %d byte limit", ErrInvalidOpenVDB, path, maxOpenVDBFileBytes)
	}
	return LoadOpenVDBBytes(data)
}

// --- Binary Reader ---

type vdbReader struct {
	data        []byte
	pos         int
	fileVersion uint32
	compression OpenVDBCompression
	leafCount   int
}

func (r *vdbReader) remaining() int {
	return len(r.data) - r.pos
}

func (r *vdbReader) readBytes(n int) ([]byte, error) {
	if n < 0 || n > r.remaining() {
		return nil, fmt.Errorf("%w: unexpected EOF reading %d bytes at offset %d", ErrInvalidOpenVDB, n, r.pos)
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b, nil
}

func (r *vdbReader) readUint8() (uint8, error) {
	b, err := r.readBytes(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *vdbReader) readUint32() (uint32, error) {
	b, err := r.readBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *vdbReader) readInt32() (int32, error) {
	v, err := r.readUint32()
	return int32(v), err
}

func (r *vdbReader) readInt64() (int64, error) {
	b, err := r.readBytes(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint64(b)), nil
}

func (r *vdbReader) readUint64() (uint64, error) {
	b, err := r.readBytes(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *vdbReader) readFloat64() (float64, error) {
	v, err := r.readUint64()
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(v), nil
}

func (r *vdbReader) readCoord() (OpenVDBCoord, error) {
	b, err := r.readBytes(12)
	if err != nil {
		return OpenVDBCoord{}, err
	}
	return OpenVDBCoord{
		X: int32(binary.LittleEndian.Uint32(b[0:4])),
		Y: int32(binary.LittleEndian.Uint32(b[4:8])),
		Z: int32(binary.LittleEndian.Uint32(b[8:12])),
	}, nil
}

func (r *vdbReader) readString() (string, error) {
	n, err := r.readUint32()
	if err != nil {
		return "", err
	}
	if n > maxOpenVDBStringBytes {
		return "", fmt.Errorf("%w: string length %d exceeds limit %d", ErrInvalidOpenVDB, n, maxOpenVDBStringBytes)
	}
	b, err := r.readBytes(int(n))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (r *vdbReader) readMask(dst []uint64) error {
	b, err := r.readBytes(len(dst) * 8)
	if err != nil {
		return err
	}
	for i := range dst {
		dst[i] = binary.LittleEndian.Uint64(b[i*8:])
	}
	return nil
}

func (r *vdbReader) readFile() (*OpenVDBFile, error) {
	magic, err := r.readUint64()
	if err != nil {
		return nil, err
	}
	if magic != openVDBMagic {
		return nil, fmt.Errorf("%w: invalid magic 0x%016x (want 0x%016x)", ErrInvalidOpenVDB, magic, openVDBMagic)
	}

	fileVer, err := r.readUint32()
	if err != nil {
		return nil, err
	}
	if fileVer < openVDBMinFileVersion || fileVer > openVDBMaxFileVersion {
		return nil, fmt.Errorf("%w: unsupported file version %d (supported %d..%d)", ErrInvalidOpenVDB, fileVer, openVDBMinFileVersion, openVDBMaxFileVersion)
	}
	r.fileVersion = fileVer

	libMajor, err := r.readUint32()
	if err != nil {
		return nil, err
	}
	libMinor, err := r.readUint32()
	if err != nil {
		return nil, err
	}

	hasOffsetsByte, err := r.readUint8()
	if err != nil {
		return nil, err
	}

	var fileComp OpenVDBCompression
	if fileVer < openVDBVerNodeMaskCompression {
		isComp, err := r.readUint8()
		if err != nil {
			return nil, err
		}
		if isComp != 0 {
			fileComp = OpenVDBCompressZip
		}
	}
	r.compression = fileComp

	uuidBytes, err := r.readBytes(36)
	if err != nil {
		return nil, err
	}

	fileMeta, err := r.readMetadata()
	if err != nil {
		return nil, fmt.Errorf("file metadata: %w", err)
	}

	gridCount, err := r.readUint32()
	if err != nil {
		return nil, err
	}
	if gridCount > maxOpenVDBGrids {
		return nil, fmt.Errorf("%w: grid count %d exceeds limit %d", ErrInvalidOpenVDB, gridCount, maxOpenVDBGrids)
	}

	out := &OpenVDBFile{
		FileVersion:    fileVer,
		LibraryMajor:   libMajor,
		LibraryMinor:   libMinor,
		HasGridOffsets: hasOffsetsByte != 0,
		Compression:    fileComp,
		UUID:           string(uuidBytes),
		Metadata:       fileMeta,
		Grids:          make([]*OpenVDBGrid, 0, gridCount),
	}

	byUnique := make(map[string]*OpenVDBGrid, gridCount)
	for gi := range gridCount {
		grid, err := r.readGrid()
		if err != nil {
			return nil, fmt.Errorf("grid %d: %w", gi, err)
		}
		if gi == 0 && fileVer >= openVDBVerNodeMaskCompression {
			out.Compression = grid.Compression
		}
		out.Grids = append(out.Grids, grid)
		byUnique[grid.UniqueName] = grid
	}

	// Resolve grid instancing in a second pass so forward references work,
	// rejecting missing parents or cyclic/unresolved chains.
	for _, grid := range out.Grids {
		if grid.InstanceParent == "" {
			continue
		}
		parent, ok := byUnique[grid.InstanceParent]
		if !ok || parent == nil {
			return nil, fmt.Errorf("%w: grid %q references missing instance parent %q", ErrInvalidOpenVDB, grid.UniqueName, grid.InstanceParent)
		}
		// An instance whose own type or whose parent's type is not decoded holds no tree, so a non-empty tree never sits behind an empty ValueType.
		if grid.ValueType == "" || parent.InstanceParent == "" && parent.ValueType == "" {
			grid.ValueType = ""
			continue
		}
		if parent.tree == nil {
			return nil, fmt.Errorf("%w: grid %q references unresolved instance parent %q", ErrInvalidOpenVDB, grid.UniqueName, grid.InstanceParent)
		}
		grid.tree = parent.tree
	}
	return out, nil
}

func (r *vdbReader) readMetadata() (map[string]OpenVDBMetadataValue, error) {
	count, err := r.readUint32()
	if err != nil {
		return nil, err
	}
	if count > maxOpenVDBMetadataEntries {
		return nil, fmt.Errorf("%w: metadata entry count %d exceeds limit %d", ErrInvalidOpenVDB, count, maxOpenVDBMetadataEntries)
	}
	meta := make(map[string]OpenVDBMetadataValue, count)
	for i := range count {
		name, err := r.readString()
		if err != nil {
			return nil, fmt.Errorf("entry %d name: %w", i, err)
		}
		typeName, err := r.readString()
		if err != nil {
			return nil, fmt.Errorf("entry %q type: %w", name, err)
		}
		numBytes, err := r.readUint32()
		if err != nil {
			return nil, fmt.Errorf("entry %q length: %w", name, err)
		}
		if numBytes > maxOpenVDBMetadataBytes {
			return nil, fmt.Errorf("%w: metadata %q length %d exceeds limit %d", ErrInvalidOpenVDB, name, numBytes, maxOpenVDBMetadataBytes)
		}
		raw, err := r.readBytes(int(numBytes))
		if err != nil {
			return nil, fmt.Errorf("entry %q payload: %w", name, err)
		}
		rawCopy := make([]byte, len(raw))
		copy(rawCopy, raw)
		val, err := decodeMetadataValue(typeName, rawCopy)
		if err != nil {
			return nil, fmt.Errorf("entry %q (%s): %w", name, typeName, err)
		}
		meta[name] = OpenVDBMetadataValue{
			Type:  typeName,
			Value: val,
			Raw:   rawCopy,
		}
	}
	return meta, nil
}

func decodeMetadataValue(typeName string, raw []byte) (any, error) {
	switch typeName {
	case "string":
		return string(raw), nil
	case "bool":
		if len(raw) != 1 {
			return nil, fmt.Errorf("%w: bool metadata has %d bytes, want 1", ErrInvalidOpenVDB, len(raw))
		}
		return raw[0] != 0, nil
	case "int32":
		if len(raw) != 4 {
			return nil, fmt.Errorf("%w: int32 metadata has %d bytes, want 4", ErrInvalidOpenVDB, len(raw))
		}
		return int32(binary.LittleEndian.Uint32(raw)), nil
	case "int64":
		if len(raw) != 8 {
			return nil, fmt.Errorf("%w: int64 metadata has %d bytes, want 8", ErrInvalidOpenVDB, len(raw))
		}
		return int64(binary.LittleEndian.Uint64(raw)), nil
	case "float":
		if len(raw) != 4 {
			return nil, fmt.Errorf("%w: float metadata has %d bytes, want 4", ErrInvalidOpenVDB, len(raw))
		}
		return math.Float32frombits(binary.LittleEndian.Uint32(raw)), nil
	case "double":
		if len(raw) != 8 {
			return nil, fmt.Errorf("%w: double metadata has %d bytes, want 8", ErrInvalidOpenVDB, len(raw))
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(raw)), nil
	case "vec2i":
		if len(raw) != 8 {
			return nil, fmt.Errorf("%w: vec2i metadata has %d bytes, want 8", ErrInvalidOpenVDB, len(raw))
		}
		return [2]int32{
			int32(binary.LittleEndian.Uint32(raw[0:4])),
			int32(binary.LittleEndian.Uint32(raw[4:8])),
		}, nil
	case "vec2s":
		if len(raw) != 8 {
			return nil, fmt.Errorf("%w: vec2s metadata has %d bytes, want 8", ErrInvalidOpenVDB, len(raw))
		}
		return [2]float32{
			math.Float32frombits(binary.LittleEndian.Uint32(raw[0:4])),
			math.Float32frombits(binary.LittleEndian.Uint32(raw[4:8])),
		}, nil
	case "vec2d":
		if len(raw) != 16 {
			return nil, fmt.Errorf("%w: vec2d metadata has %d bytes, want 16", ErrInvalidOpenVDB, len(raw))
		}
		return [2]float64{
			math.Float64frombits(binary.LittleEndian.Uint64(raw[0:8])),
			math.Float64frombits(binary.LittleEndian.Uint64(raw[8:16])),
		}, nil
	case "vec3i":
		if len(raw) != 12 {
			return nil, fmt.Errorf("%w: vec3i metadata has %d bytes, want 12", ErrInvalidOpenVDB, len(raw))
		}
		return [3]int32{
			int32(binary.LittleEndian.Uint32(raw[0:4])),
			int32(binary.LittleEndian.Uint32(raw[4:8])),
			int32(binary.LittleEndian.Uint32(raw[8:12])),
		}, nil
	case "vec3s":
		if len(raw) != 12 {
			return nil, fmt.Errorf("%w: vec3s metadata has %d bytes, want 12", ErrInvalidOpenVDB, len(raw))
		}
		return [3]float32{
			math.Float32frombits(binary.LittleEndian.Uint32(raw[0:4])),
			math.Float32frombits(binary.LittleEndian.Uint32(raw[4:8])),
			math.Float32frombits(binary.LittleEndian.Uint32(raw[8:12])),
		}, nil
	case "vec3d":
		if len(raw) != 24 {
			return nil, fmt.Errorf("%w: vec3d metadata has %d bytes, want 24", ErrInvalidOpenVDB, len(raw))
		}
		return [3]float64{
			math.Float64frombits(binary.LittleEndian.Uint64(raw[0:8])),
			math.Float64frombits(binary.LittleEndian.Uint64(raw[8:16])),
			math.Float64frombits(binary.LittleEndian.Uint64(raw[16:24])),
		}, nil
	case "mat4s":
		if len(raw) != 64 {
			return nil, fmt.Errorf("%w: mat4s metadata has %d bytes, want 64", ErrInvalidOpenVDB, len(raw))
		}
		var m [16]float32
		for i := range 16 {
			m[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
		}
		return m, nil
	case "mat4d":
		if len(raw) != 128 {
			return nil, fmt.Errorf("%w: mat4d metadata has %d bytes, want 128", ErrInvalidOpenVDB, len(raw))
		}
		var m [16]float64
		for i := range 16 {
			m[i] = math.Float64frombits(binary.LittleEndian.Uint64(raw[i*8:]))
		}
		return m, nil
	default:
		// Unknown metadata types are safely skipped by byte length and preserved in Raw.
		return nil, nil
	}
}

func stripUniqueGridName(unique string) string {
	if idx := strings.IndexByte(unique, 0x1e); idx >= 0 {
		return unique[:idx]
	}
	return unique
}

func parseGridType(gridType string) (valType OpenVDBValueType, fromHalf bool, err error) {
	base, hasHalfSuffix := strings.CutSuffix(gridType, "_HalfFloat")
	switch base {
	case "Tree_float_5_4_3":
		return OpenVDBFloat, hasHalfSuffix, nil
	case "Tree_HalfFloat_5_4_3", "Tree_half_5_4_3":
		if hasHalfSuffix {
			return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
		}
		return OpenVDBHalfFloat, false, nil
	case "Tree_double_5_4_3":
		return OpenVDBDouble, hasHalfSuffix, nil
	case "Tree_vec3s_5_4_3":
		return OpenVDBVec3S, hasHalfSuffix, nil
	case "Tree_vec3d_5_4_3":
		return OpenVDBVec3D, hasHalfSuffix, nil
	case "Tree_bool_5_4_3":
		if hasHalfSuffix {
			return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
		}
		return OpenVDBBool, false, nil
	case "Tree_mask_5_4_3":
		if hasHalfSuffix {
			return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
		}
		return OpenVDBMask, false, nil
	case "Tree_int32_5_4_3":
		if hasHalfSuffix {
			return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
		}
		return OpenVDBInt32, false, nil
	case "Tree_int64_5_4_3":
		if hasHalfSuffix {
			return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
		}
		return OpenVDBInt64, false, nil
	default:
		return "", false, fmt.Errorf("%w: unsupported grid type %q", ErrInvalidOpenVDB, gridType)
	}
}

func (r *vdbReader) readGrid() (*OpenVDBGrid, error) {
	uniqueName, err := r.readString()
	if err != nil {
		return nil, fmt.Errorf("unique name: %w", err)
	}
	gridType, err := r.readString()
	if err != nil {
		return nil, fmt.Errorf("grid type: %w", err)
	}
	instanceParent, err := r.readString()
	if err != nil {
		return nil, fmt.Errorf("instance parent: %w", err)
	}
	gridPos, err := r.readInt64()
	if err != nil {
		return nil, fmt.Errorf("gridPos: %w", err)
	}
	blockPos, err := r.readInt64()
	if err != nil {
		return nil, fmt.Errorf("blockPos: %w", err)
	}
	endPos, err := r.readInt64()
	if err != nil {
		return nil, fmt.Errorf("endPos: %w", err)
	}

	if gridPos < 0 || blockPos < 0 || endPos < 0 ||
		gridPos > int64(len(r.data)) || blockPos > int64(len(r.data)) || endPos > int64(len(r.data)) {
		return nil, fmt.Errorf("%w: grid %q has out-of-range offsets (%d, %d, %d)", ErrInvalidOpenVDB, uniqueName, gridPos, blockPos, endPos)
	}

	gridComp := r.compression
	if r.fileVersion >= openVDBVerNodeMaskCompression {
		c, err := r.readUint32()
		if err != nil {
			return nil, fmt.Errorf("grid %q compression: %w", uniqueName, err)
		}
		gridComp = OpenVDBCompression(c)
	}

	meta, err := r.readMetadata()
	if err != nil {
		return nil, fmt.Errorf("grid %q metadata: %w", uniqueName, err)
	}

	xform, err := r.readTransform()
	if err != nil {
		return nil, fmt.Errorf("grid %q transform: %w", uniqueName, err)
	}

	// A type parseGridType refuses leaves valType empty: the grid is kept without its tree, which only its end offset lets the reader step over.
	valType, fromHalf, typeErr := parseGridType(gridType)
	if typeErr != nil && instanceParent == "" && int(endPos) <= r.pos {
		return nil, fmt.Errorf("grid %q has no end offset to skip it by: %w", uniqueName, typeErr)
	}
	if !fromHalf {
		if mv, ok := meta["is_saved_as_half_float"]; ok {
			if b, ok := mv.BoolValue(); ok && b {
				fromHalf = true
			}
		} else if mv, ok := meta["file_save_float_as_half"]; ok {
			if b, ok := mv.BoolValue(); ok && b {
				fromHalf = true
			}
		}
	}

	grid := &OpenVDBGrid{
		Name:           stripUniqueGridName(uniqueName),
		UniqueName:     uniqueName,
		GridType:       gridType,
		ValueType:      valType,
		InstanceParent: instanceParent,
		Compression:    gridComp,
		Metadata:       meta,
		TransformInfo:  xform,
	}

	if instanceParent != "" {
		if endPos > 0 && int(endPos) > r.pos {
			r.pos = int(endPos)
		}
		return grid, nil
	}

	if typeErr != nil {
		r.pos = int(endPos)
		return grid, nil
	}

	prevComp := r.compression
	r.compression = gridComp
	defer func() { r.compression = prevComp }()

	tree, err := r.readTree(valType, fromHalf)
	if err != nil {
		return nil, fmt.Errorf("grid %q tree: %w", uniqueName, err)
	}
	grid.tree = tree

	if endPos > 0 && int(endPos) > r.pos {
		r.pos = int(endPos)
	}
	return grid, nil
}

// --- Transform Parsing ---

func (r *vdbReader) readTransform() (OpenVDBTransform, error) {
	mapType, err := r.readString()
	if err != nil {
		return OpenVDBTransform{}, err
	}
	return r.readMapByType(mapType)
}

func (r *vdbReader) readMapByType(mapType string) (OpenVDBTransform, error) {
	switch mapType {
	case "AffineMap", "UnitaryMap":
		m, vs, err := r.readMat4d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		return OpenVDBTransform{Type: mapType, Matrix: m, VoxelSize: vs}, nil
	case "ScaleMap", "UniformScaleMap":
		// OpenVDB ScaleMap::read serializes 5 Vec3d values (120 bytes):
		// mScaleValues, mVoxelSize, mScaleValuesInverse, mInvScaleSqr, mInvTwiceScale.
		s, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		vs, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		if _, err := r.readBytes(3 * 24); err != nil {
			return OpenVDBTransform{}, err
		}
		m := math3d.Scale(math3d.Vec3{X: float32(s[0]), Y: float32(s[1]), Z: float32(s[2])})
		return OpenVDBTransform{
			Type:      mapType,
			Matrix:    m,
			VoxelSize: vs,
		}, nil
	case "TranslationMap":
		t, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		m := math3d.Translate(math3d.Vec3{X: float32(t[0]), Y: float32(t[1]), Z: float32(t[2])})
		return OpenVDBTransform{
			Type:      mapType,
			Matrix:    m,
			VoxelSize: [3]float64{1, 1, 1},
		}, nil
	case "ScaleTranslateMap", "UniformScaleTranslateMap":
		// OpenVDB ScaleTranslateMap::read serializes 6 Vec3d values (144 bytes):
		// mTranslation first, then mScaleValues, mVoxelSize, mScaleValuesInverse,
		// mInvScaleSqr, mInvTwiceScale.
		t, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		s, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		vs, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		if _, err := r.readBytes(3 * 24); err != nil {
			return OpenVDBTransform{}, err
		}
		// Scale first, then translate: p_world = scale * p_index + translation.
		var m math3d.Mat4
		m[0] = float32(s[0])
		m[5] = float32(s[1])
		m[10] = float32(s[2])
		m[12] = float32(t[0])
		m[13] = float32(t[1])
		m[14] = float32(t[2])
		m[15] = 1
		return OpenVDBTransform{
			Type:      mapType,
			Matrix:    m,
			VoxelSize: vs,
		}, nil
	case "NonlinearFrustumMap":
		bMin, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		bMax, err := r.readVec3d()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		taper, err := r.readFloat64()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		depth, err := r.readFloat64()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		secondType, err := r.readString()
		if err != nil {
			return OpenVDBTransform{}, err
		}
		if secondType == "NonlinearFrustumMap" {
			return OpenVDBTransform{}, fmt.Errorf("%w: recursive NonlinearFrustumMap", ErrInvalidOpenVDB)
		}
		inner, err := r.readMapByType(secondType)
		if err != nil {
			return OpenVDBTransform{}, err
		}
		return OpenVDBTransform{
			Type:         mapType,
			Matrix:       inner.Matrix,
			VoxelSize:    inner.VoxelSize,
			FrustumBBox:  [2][3]float64{bMin, bMax},
			FrustumTaper: taper,
			FrustumDepth: depth,
		}, nil
	default:
		return OpenVDBTransform{}, fmt.Errorf("%w: unsupported transform map type %q", ErrInvalidOpenVDB, mapType)
	}
}

func (r *vdbReader) readVec3d() ([3]float64, error) {
	b, err := r.readBytes(24)
	if err != nil {
		return [3]float64{}, err
	}
	return [3]float64{
		math.Float64frombits(binary.LittleEndian.Uint64(b[0:8])),
		math.Float64frombits(binary.LittleEndian.Uint64(b[8:16])),
		math.Float64frombits(binary.LittleEndian.Uint64(b[16:24])),
	}, nil
}

func (r *vdbReader) readMat4d() (math3d.Mat4, [3]float64, error) {
	b, err := r.readBytes(128)
	if err != nil {
		return math3d.Mat4{}, [3]float64{}, err
	}
	// OpenVDB stores row-vector row-major matrices, which share the exact
	// 16-element memory layout of column-vector column-major math3d.Mat4.
	var d [16]float64
	var m math3d.Mat4
	for i := range 16 {
		d[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[i*8:]))
		m[i] = float32(d[i])
	}
	vs := [3]float64{
		math.Sqrt(d[0]*d[0] + d[1]*d[1] + d[2]*d[2]),
		math.Sqrt(d[4]*d[4] + d[5]*d[5] + d[6]*d[6]),
		math.Sqrt(d[8]*d[8] + d[9]*d[9] + d[10]*d[10]),
	}
	return m, vs, nil
}

// --- Sparse 5-4-3 Tree Parsing ---

func valueByteSize(vt OpenVDBValueType) int {
	switch vt {
	case OpenVDBFloat, OpenVDBInt32:
		return 4
	case OpenVDBHalfFloat:
		return 2
	case OpenVDBDouble, OpenVDBInt64:
		return 8
	case OpenVDBVec3S:
		return 12
	case OpenVDBVec3D:
		return 24
	case OpenVDBBool, OpenVDBMask:
		return 1
	default:
		return 0
	}
}

func halfValueByteSize(vt OpenVDBValueType) int {
	switch vt {
	case OpenVDBFloat, OpenVDBDouble:
		return 2
	case OpenVDBVec3S, OpenVDBVec3D:
		return 6
	default:
		return valueByteSize(vt)
	}
}

func decodeOneValue(vt OpenVDBValueType, raw []byte) [3]float32 {
	switch vt {
	case OpenVDBFloat:
		return [3]float32{math.Float32frombits(binary.LittleEndian.Uint32(raw[0:4])), 0, 0}
	case OpenVDBHalfFloat:
		return [3]float32{float16ToFloat32(binary.LittleEndian.Uint16(raw[0:2])), 0, 0}
	case OpenVDBDouble:
		return [3]float32{float32(math.Float64frombits(binary.LittleEndian.Uint64(raw[0:8]))), 0, 0}
	case OpenVDBVec3S:
		return [3]float32{
			math.Float32frombits(binary.LittleEndian.Uint32(raw[0:4])),
			math.Float32frombits(binary.LittleEndian.Uint32(raw[4:8])),
			math.Float32frombits(binary.LittleEndian.Uint32(raw[8:12])),
		}
	case OpenVDBVec3D:
		return [3]float32{
			float32(math.Float64frombits(binary.LittleEndian.Uint64(raw[0:8]))),
			float32(math.Float64frombits(binary.LittleEndian.Uint64(raw[8:16]))),
			float32(math.Float64frombits(binary.LittleEndian.Uint64(raw[16:24]))),
		}
	case OpenVDBBool, OpenVDBMask:
		if raw[0] != 0 {
			return [3]float32{1, 0, 0}
		}
		return [3]float32{}
	case OpenVDBInt32:
		return [3]float32{float32(int32(binary.LittleEndian.Uint32(raw[0:4]))), 0, 0}
	case OpenVDBInt64:
		return [3]float32{float32(int64(binary.LittleEndian.Uint64(raw[0:8]))), 0, 0}
	default:
		return [3]float32{}
	}
}

func decodeOneHalfValue(vt OpenVDBValueType, raw []byte) [3]float32 {
	switch vt {
	case OpenVDBFloat, OpenVDBDouble:
		return [3]float32{float16ToFloat32(binary.LittleEndian.Uint16(raw[0:2])), 0, 0}
	case OpenVDBVec3S, OpenVDBVec3D:
		return [3]float32{
			float16ToFloat32(binary.LittleEndian.Uint16(raw[0:2])),
			float16ToFloat32(binary.LittleEndian.Uint16(raw[2:4])),
			float16ToFloat32(binary.LittleEndian.Uint16(raw[4:6])),
		}
	default:
		return decodeOneValue(vt, raw)
	}
}

func negateValue(v [3]float32) [3]float32 {
	return [3]float32{-v[0], -v[1], -v[2]}
}

func (r *vdbReader) readTree(vt OpenVDBValueType, fromHalf bool) (*openvdbTree, error) {
	bufCount, err := r.readUint32()
	if err != nil {
		return nil, fmt.Errorf("buffer count: %w", err)
	}
	if bufCount != 1 {
		return nil, fmt.Errorf("%w: unsupported tree buffer count %d (want 1)", ErrInvalidOpenVDB, bufCount)
	}

	valSize := valueByteSize(vt)
	bgRaw, err := r.readBytes(valSize)
	if err != nil {
		return nil, fmt.Errorf("background: %w", err)
	}
	bgVal := decodeOneValue(vt, bgRaw)

	numTiles, err := r.readUint32()
	if err != nil {
		return nil, fmt.Errorf("root tile count: %w", err)
	}
	if numTiles > maxOpenVDBRootTiles {
		return nil, fmt.Errorf("%w: root tile count %d exceeds limit %d", ErrInvalidOpenVDB, numTiles, maxOpenVDBRootTiles)
	}
	numChildren, err := r.readUint32()
	if err != nil {
		return nil, fmt.Errorf("root child count: %w", err)
	}
	if numChildren > maxOpenVDBRootChildren {
		return nil, fmt.Errorf("%w: root child count %d exceeds limit %d", ErrInvalidOpenVDB, numChildren, maxOpenVDBRootChildren)
	}

	tree := &openvdbTree{
		valueType:  vt,
		background: bgVal,
		leaves:     make(map[OpenVDBCoord]*openvdbLeaf),
		bounds:     OpenVDBBounds{Empty: true},
	}

	for ti := range numTiles {
		origin, err := r.readCoord()
		if err != nil {
			return nil, fmt.Errorf("root tile %d coord: %w", ti, err)
		}
		vraw, err := r.readBytes(valSize)
		if err != nil {
			return nil, fmt.Errorf("root tile %d value: %w", ti, err)
		}
		stateByte, err := r.readUint8()
		if err != nil {
			return nil, fmt.Errorf("root tile %d state: %w", ti, err)
		}
		active := stateByte != 0
		val := decodeOneValue(vt, vraw)
		if vt == OpenVDBMask {
			if active {
				val = [3]float32{1, 0, 0}
			} else {
				val = [3]float32{}
			}
		}
		aligned := OpenVDBCoord{
			X: origin.X &^ (openVDBRootTileVoxelDim - 1),
			Y: origin.Y &^ (openVDBRootTileVoxelDim - 1),
			Z: origin.Z &^ (openVDBRootTileVoxelDim - 1),
		}
		if active || val != bgVal {
			if tree.tiles4096 == nil {
				tree.tiles4096 = make(map[OpenVDBCoord]openvdbTile)
			}
			tree.tiles4096[aligned] = openvdbTile{active: active, val: val}
		}
		if active {
			tree.activeTileCount++
			tree.activeVoxelCount += uint64(openVDBRootTileVoxelDim) * uint64(openVDBRootTileVoxelDim) * uint64(openVDBRootTileVoxelDim)
			tree.bounds.expandBox(aligned, OpenVDBCoord{
				X: aligned.X + openVDBRootTileVoxelDim - 1,
				Y: aligned.Y + openVDBRootTileVoxelDim - 1,
				Z: aligned.Z + openVDBRootTileVoxelDim - 1,
			})
		}
	}

	// Read topology depth-first, recording leaves in exact traversal order so
	// readBuffers populates them in the same depth-first order.
	var leafOrder []*openvdbLeaf
	for ci := range numChildren {
		origin, err := r.readCoord()
		if err != nil {
			return nil, fmt.Errorf("root child %d coord: %w", ci, err)
		}
		aligned := OpenVDBCoord{
			X: origin.X &^ (openVDBRootTileVoxelDim - 1),
			Y: origin.Y &^ (openVDBRootTileVoxelDim - 1),
			Z: origin.Z &^ (openVDBRootTileVoxelDim - 1),
		}
		if err := r.readInternal2Topology(tree, aligned, vt, fromHalf, &leafOrder); err != nil {
			return nil, fmt.Errorf("root child %d: %w", ci, err)
		}
	}

	// Read leaf buffers in the exact same depth-first order.
	for li, leaf := range leafOrder {
		if err := r.readLeafBuffers(tree, leaf, vt, fromHalf); err != nil {
			return nil, fmt.Errorf("leaf %d: %w", li, err)
		}
	}

	return tree, nil
}

func (r *vdbReader) readInternal2Topology(tree *openvdbTree, origin OpenVDBCoord, vt OpenVDBValueType, fromHalf bool, leafOrder *[]*openvdbLeaf) error {
	var childMask [openVDBInternal2Words]uint64
	var valueMask [openVDBInternal2Words]uint64
	if err := r.readMask(childMask[:]); err != nil {
		return fmt.Errorf("internal2 childMask: %w", err)
	}
	if err := r.readMask(valueMask[:]); err != nil {
		return fmt.Errorf("internal2 valueMask: %w", err)
	}

	oldVer := r.fileVersion < openVDBVerNodeMaskCompression
	numVals := openVDBInternal2Size
	if oldVer {
		numVals = openVDBInternal2Size - countMaskOn(childMask[:])
	}
	vals, err := r.readCompressedValues(vt, numVals, valueMask[:], fromHalf, tree.background)
	if err != nil {
		return fmt.Errorf("internal2 values: %w", err)
	}

	// Record active tiles and non-background inactive tiles.
	valCursor := 0
	for w := range openVDBInternal2Words {
		cm := childMask[w]
		vm := valueMask[w]
		for bit := range 64 {
			idx := w*64 + bit
			if cm&(uint64(1)<<bit) != 0 {
				continue
			}
			var v [3]float32
			if oldVer {
				v = vals[valCursor]
				valCursor++
			} else {
				v = vals[idx]
			}
			active := vm&(uint64(1)<<bit) != 0
			if vt == OpenVDBMask {
				if active {
					v = [3]float32{1, 0, 0}
				} else {
					v = [3]float32{}
				}
			}
			if !active && v == tree.background {
				continue
			}
			cx := int32((idx >> 10) & 31)
			cy := int32((idx >> 5) & 31)
			cz := int32(idx & 31)
			tileOrigin := OpenVDBCoord{
				X: origin.X + cx*openVDBInternal2VoxelDim,
				Y: origin.Y + cy*openVDBInternal2VoxelDim,
				Z: origin.Z + cz*openVDBInternal2VoxelDim,
			}
			if tree.tiles128 == nil {
				tree.tiles128 = make(map[OpenVDBCoord]openvdbTile)
			}
			tree.tiles128[tileOrigin] = openvdbTile{active: active, val: v}
			if active {
				tree.activeTileCount++
				tree.activeVoxelCount += uint64(openVDBInternal2VoxelDim) * uint64(openVDBInternal2VoxelDim) * uint64(openVDBInternal2VoxelDim)
				tree.bounds.expandBox(tileOrigin, OpenVDBCoord{
					X: tileOrigin.X + openVDBInternal2VoxelDim - 1,
					Y: tileOrigin.Y + openVDBInternal2VoxelDim - 1,
					Z: tileOrigin.Z + openVDBInternal2VoxelDim - 1,
				})
			}
		}
	}

	// Recurse into child InternalNode1s in ascending bit order.
	for w := range openVDBInternal2Words {
		word := childMask[w]
		for word != 0 {
			bit := bits.TrailingZeros64(word)
			idx := w*64 + bit
			cx := int32((idx >> 10) & 31)
			cy := int32((idx >> 5) & 31)
			cz := int32(idx & 31)
			childOrigin := OpenVDBCoord{
				X: origin.X + cx*openVDBInternal2VoxelDim,
				Y: origin.Y + cy*openVDBInternal2VoxelDim,
				Z: origin.Z + cz*openVDBInternal2VoxelDim,
			}
			if err := r.readInternal1Topology(tree, childOrigin, vt, fromHalf, leafOrder); err != nil {
				return err
			}
			word &= word - 1
		}
	}
	return nil
}

func (r *vdbReader) readInternal1Topology(tree *openvdbTree, origin OpenVDBCoord, vt OpenVDBValueType, fromHalf bool, leafOrder *[]*openvdbLeaf) error {
	var childMask [openVDBInternal1Words]uint64
	var valueMask [openVDBInternal1Words]uint64
	if err := r.readMask(childMask[:]); err != nil {
		return fmt.Errorf("internal1 childMask: %w", err)
	}
	if err := r.readMask(valueMask[:]); err != nil {
		return fmt.Errorf("internal1 valueMask: %w", err)
	}

	oldVer := r.fileVersion < openVDBVerNodeMaskCompression
	numVals := openVDBInternal1Size
	if oldVer {
		numVals = openVDBInternal1Size - countMaskOn(childMask[:])
	}
	vals, err := r.readCompressedValues(vt, numVals, valueMask[:], fromHalf, tree.background)
	if err != nil {
		return fmt.Errorf("internal1 values: %w", err)
	}

	valCursor := 0
	for w := range openVDBInternal1Words {
		cm := childMask[w]
		vm := valueMask[w]
		for bit := range 64 {
			idx := w*64 + bit
			if cm&(uint64(1)<<bit) != 0 {
				continue
			}
			var v [3]float32
			if oldVer {
				v = vals[valCursor]
				valCursor++
			} else {
				v = vals[idx]
			}
			active := vm&(uint64(1)<<bit) != 0
			if vt == OpenVDBMask {
				if active {
					v = [3]float32{1, 0, 0}
				} else {
					v = [3]float32{}
				}
			}
			if !active && v == tree.background {
				continue
			}
			cx := int32((idx >> 8) & 15)
			cy := int32((idx >> 4) & 15)
			cz := int32(idx & 15)
			tileOrigin := OpenVDBCoord{
				X: origin.X + cx*openVDBInternal1VoxelDim,
				Y: origin.Y + cy*openVDBInternal1VoxelDim,
				Z: origin.Z + cz*openVDBInternal1VoxelDim,
			}
			if tree.tiles8 == nil {
				tree.tiles8 = make(map[OpenVDBCoord]openvdbTile)
			}
			tree.tiles8[tileOrigin] = openvdbTile{active: active, val: v}
			if active {
				tree.activeTileCount++
				tree.activeVoxelCount += uint64(openVDBInternal1VoxelDim) * uint64(openVDBInternal1VoxelDim) * uint64(openVDBInternal1VoxelDim)
				tree.bounds.expandBox(tileOrigin, OpenVDBCoord{
					X: tileOrigin.X + openVDBInternal1VoxelDim - 1,
					Y: tileOrigin.Y + openVDBInternal1VoxelDim - 1,
					Z: tileOrigin.Z + openVDBInternal1VoxelDim - 1,
				})
			}
		}
	}

	// Recurse into LeafNodes in ascending bit order.
	for w := range openVDBInternal1Words {
		word := childMask[w]
		for word != 0 {
			bit := bits.TrailingZeros64(word)
			idx := w*64 + bit
			cx := int32((idx >> 8) & 15)
			cy := int32((idx >> 4) & 15)
			cz := int32(idx & 15)
			leafOrigin := OpenVDBCoord{
				X: origin.X + cx*openVDBLeafDim,
				Y: origin.Y + cy*openVDBLeafDim,
				Z: origin.Z + cz*openVDBLeafDim,
			}
			r.leafCount++
			if r.leafCount > maxOpenVDBLeafNodes {
				return fmt.Errorf("%w: leaf node count exceeds limit %d", ErrInvalidOpenVDB, maxOpenVDBLeafNodes)
			}
			leaf := &openvdbLeaf{origin: leafOrigin}
			if err := r.readMask(leaf.valueMask[:]); err != nil {
				return fmt.Errorf("leaf topology mask: %w", err)
			}
			tree.leaves[leafOrigin] = leaf
			*leafOrder = append(*leafOrder, leaf)
			word &= word - 1
		}
	}
	return nil
}

func (r *vdbReader) readLeafBuffers(tree *openvdbTree, leaf *openvdbLeaf, vt OpenVDBValueType, fromHalf bool) error {
	if err := r.readMask(leaf.valueMask[:]); err != nil {
		return fmt.Errorf("leaf valueMask: %w", err)
	}

	switch vt {
	case OpenVDBMask:
		if _, err := r.readCoord(); err != nil {
			return fmt.Errorf("mask leaf origin: %w", err)
		}
	case OpenVDBBool:
		if _, err := r.readCoord(); err != nil {
			return fmt.Errorf("bool leaf origin: %w", err)
		}
		var valMask [openVDBLeafMaskWords]uint64
		if err := r.readMask(valMask[:]); err != nil {
			return fmt.Errorf("bool leaf buffer: %w", err)
		}
		leaf.scalar = make([]float32, openVDBLeafSize)
		for w := range openVDBLeafMaskWords {
			word := valMask[w]
			for word != 0 {
				bit := bits.TrailingZeros64(word)
				leaf.scalar[w*64+bit] = 1
				word &= word - 1
			}
		}
	default:
		var numBuffers int8 = 1
		if r.fileVersion < openVDBVerNodeMaskCompression {
			if _, err := r.readCoord(); err != nil {
				return fmt.Errorf("leaf origin: %w", err)
			}
			nb, err := r.readUint8()
			if err != nil {
				return fmt.Errorf("leaf numBuffers: %w", err)
			}
			numBuffers = int8(nb)
		}
		vals, err := r.readCompressedValues(vt, openVDBLeafSize, leaf.valueMask[:], fromHalf, tree.background)
		if err != nil {
			return fmt.Errorf("leaf values: %w", err)
		}
		if vt.IsVector() {
			leaf.vec3 = vals
		} else {
			leaf.scalar = make([]float32, openVDBLeafSize)
			for i := range openVDBLeafSize {
				leaf.scalar[i] = vals[i][0]
			}
		}
		if numBuffers > 1 {
			auxComp := r.compression & OpenVDBCompressZip
			for range int(numBuffers) - 1 {
				if _, err := r.readData(vt, openVDBLeafSize, fromHalf, auxComp); err != nil {
					return fmt.Errorf("leaf auxiliary buffer: %w", err)
				}
			}
		}
	}

	// Update active voxel count and bounding box from leaf valueMask.
	for w := range openVDBLeafMaskWords {
		word := leaf.valueMask[w]
		if word == 0 {
			continue
		}
		tree.activeVoxelCount += uint64(bits.OnesCount64(word))
		for word != 0 {
			bit := bits.TrailingZeros64(word)
			off := w*64 + bit
			lx := int32((off >> 6) & 7)
			ly := int32((off >> 3) & 7)
			lz := int32(off & 7)
			tree.bounds.expandPoint(OpenVDBCoord{
				X: leaf.origin.X + lx,
				Y: leaf.origin.Y + ly,
				Z: leaf.origin.Z + lz,
			})
			word &= word - 1
		}
	}
	return nil
}

func (r *vdbReader) readCompressedValues(vt OpenVDBValueType, destCount int, valueMask []uint64, fromHalf bool, background [3]float32) ([][3]float32, error) {
	maskCompressed := (r.compression & OpenVDBCompressActiveMask) != 0
	var metadata uint8 = vdbMaskNoMaskAndAllVals
	if r.fileVersion >= openVDBVerNodeMaskCompression {
		var err error
		metadata, err = r.readUint8()
		if err != nil {
			return nil, fmt.Errorf("mask metadata byte: %w", err)
		}
		if metadata > vdbMaskNoMaskAndAllVals {
			return nil, fmt.Errorf("%w: invalid mask compression metadata %d", ErrInvalidOpenVDB, metadata)
		}
		if !maskCompressed && metadata != vdbMaskNoMaskAndAllVals {
			return nil, fmt.Errorf("%w: mask compression metadata %d set without COMPRESS_ACTIVE_MASK", ErrInvalidOpenVDB, metadata)
		}
	}

	valSize := valueByteSize(vt)
	inactiveVal1 := background
	inactiveVal0 := negateValue(background)
	if metadata == vdbMaskNoMaskOrInactiveVals {
		inactiveVal0 = background
	}

	if metadata == vdbMaskNoMaskAndOneInactive ||
		metadata == vdbMaskMaskAndOneInactive ||
		metadata == vdbMaskMaskAndTwoInactive {
		raw0, err := r.readBytes(valSize)
		if err != nil {
			return nil, fmt.Errorf("inactiveVal0: %w", err)
		}
		inactiveVal0 = decodeOneValue(vt, raw0)
		if metadata == vdbMaskMaskAndTwoInactive {
			raw1, err := r.readBytes(valSize)
			if err != nil {
				return nil, fmt.Errorf("inactiveVal1: %w", err)
			}
			inactiveVal1 = decodeOneValue(vt, raw1)
		}
	}

	var selMask []uint64
	if metadata == vdbMaskMaskAndNoInactive ||
		metadata == vdbMaskMaskAndOneInactive ||
		metadata == vdbMaskMaskAndTwoInactive {
		selMask = make([]uint64, len(valueMask))
		if err := r.readMask(selMask); err != nil {
			return nil, fmt.Errorf("selectionMask: %w", err)
		}
	}

	tempCount := destCount
	if maskCompressed && metadata != vdbMaskNoMaskAndAllVals {
		tempCount = countMaskOn(valueMask)
	}

	rawVals, err := r.readData(vt, tempCount, fromHalf, r.compression)
	if err != nil {
		return nil, err
	}

	if !maskCompressed || tempCount == destCount {
		return rawVals, nil
	}

	out := make([][3]float32, destCount)
	tempIdx := 0
	for destIdx := range destCount {
		w := destIdx >> 6
		bit := uint64(1) << (destIdx & 63)
		if w < len(valueMask) && (valueMask[w]&bit) != 0 {
			out[destIdx] = rawVals[tempIdx]
			tempIdx++
		} else if len(selMask) > w && (selMask[w]&bit) != 0 {
			out[destIdx] = inactiveVal1
		} else {
			out[destIdx] = inactiveVal0
		}
	}
	return out, nil
}

func (r *vdbReader) readData(vt OpenVDBValueType, count int, fromHalf bool, comp OpenVDBCompression) ([][3]float32, error) {
	if count == 0 {
		if fromHalf {
			// HalfReader::read returns immediately when count < 1 without reading a chunk header.
			return nil, nil
		}
		// For non-half compressed streams, OpenVDB still writes an int64 chunk size. zipToStream falls back to raw storage for an empty buffer and writes -0; bloscToStream writes what blosc_compress returns, which for 0 bytes is a 16-byte header-only chunk (#4998), and -0 only if blosc fails.
		if comp&(OpenVDBCompressBlosc|OpenVDBCompressZip) != 0 {
			n, err := r.readInt64()
			if err != nil {
				return nil, err
			}
			if n == bloscHeaderSize && comp&OpenVDBCompressBlosc != 0 {
				chunk, err := r.readBytes(bloscHeaderSize)
				if err != nil {
					return nil, fmt.Errorf("blosc chunk payload: %w", err)
				}
				// decompressBlosc with an empty dst accepts only a supported version, nbytes 0 and cbytes 16.
				if err := decompressBlosc(chunk, nil); err != nil {
					return nil, err
				}
				return nil, nil
			}
			if n != 0 {
				return nil, fmt.Errorf("%w: expected 0-byte compressed chunk for empty buffer, got %d", ErrInvalidOpenVDB, n)
			}
		}
		return nil, nil
	}

	elemBytes := valueByteSize(vt)
	if fromHalf {
		elemBytes = halfValueByteSize(vt)
	}
	totalBytes := count * elemBytes
	if totalBytes < 0 || totalBytes > maxOpenVDBCompressedChunk {
		return nil, fmt.Errorf("%w: uncompressed data block %d bytes exceeds limit %d", ErrInvalidOpenVDB, totalBytes, maxOpenVDBCompressedChunk)
	}

	var buf []byte
	if comp&OpenVDBCompressBlosc != 0 {
		var err error
		buf, err = r.readBloscChunk(totalBytes)
		if err != nil {
			return nil, err
		}
	} else if comp&OpenVDBCompressZip != 0 {
		var err error
		buf, err = r.readZipChunk(totalBytes)
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		buf, err = r.readBytes(totalBytes)
		if err != nil {
			return nil, err
		}
	}

	out := make([][3]float32, count)
	if fromHalf {
		for i := range count {
			out[i] = decodeOneHalfValue(vt, buf[i*elemBytes:(i+1)*elemBytes])
		}
	} else {
		for i := range count {
			out[i] = decodeOneValue(vt, buf[i*elemBytes:(i+1)*elemBytes])
		}
	}
	return out, nil
}

func (r *vdbReader) readZipChunk(expectedBytes int) ([]byte, error) {
	numZipped, err := r.readInt64()
	if err != nil {
		return nil, fmt.Errorf("zip chunk size: %w", err)
	}
	if numZipped <= 0 {
		rawLen := -numZipped
		if rawLen != int64(expectedBytes) {
			return nil, fmt.Errorf("%w: zip uncompressed chunk has %d bytes, want %d", ErrInvalidOpenVDB, rawLen, expectedBytes)
		}
		return r.readBytes(expectedBytes)
	}
	if numZipped > maxOpenVDBCompressedChunk {
		return nil, fmt.Errorf("%w: zip chunk size %d exceeds limit %d", ErrInvalidOpenVDB, numZipped, maxOpenVDBCompressedChunk)
	}
	compressed, err := r.readBytes(int(numZipped))
	if err != nil {
		return nil, fmt.Errorf("zip chunk payload: %w", err)
	}
	dst := make([]byte, expectedBytes)
	if err := decompressZlibExact(compressed, dst); err != nil {
		return nil, fmt.Errorf("%w: zip decompress: %w", ErrInvalidOpenVDB, err)
	}
	return dst, nil
}

func (r *vdbReader) readBloscChunk(expectedBytes int) ([]byte, error) {
	numComp, err := r.readInt64()
	if err != nil {
		return nil, fmt.Errorf("blosc chunk size: %w", err)
	}
	if numComp <= 0 {
		rawLen := -numComp
		if rawLen != int64(expectedBytes) {
			return nil, fmt.Errorf("%w: blosc uncompressed chunk has %d bytes, want %d", ErrInvalidOpenVDB, rawLen, expectedBytes)
		}
		return r.readBytes(expectedBytes)
	}
	if numComp > maxOpenVDBCompressedChunk {
		return nil, fmt.Errorf("%w: blosc chunk size %d exceeds limit %d", ErrInvalidOpenVDB, numComp, maxOpenVDBCompressedChunk)
	}
	compressed, err := r.readBytes(int(numComp))
	if err != nil {
		return nil, fmt.Errorf("blosc chunk payload: %w", err)
	}
	dst := make([]byte, expectedBytes)
	if err := decompressBlosc(compressed, dst); err != nil {
		return nil, err
	}
	return dst, nil
}

func countMaskOn(mask []uint64) int {
	n := 0
	for _, w := range mask {
		n += bits.OnesCount64(w)
	}
	return n
}
