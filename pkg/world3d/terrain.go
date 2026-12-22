package world3d

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Heightmap represents a regular grid terrain surface in the XZ plane with +Y
// elevation. Sample (col, row) lives at world position:
//
//	(Origin.X + col*CellSize, Origin.Y + Heights[row*Cols+col]*HeightScale, Origin.Z + row*CellSize)
//
// Every quad cell (col, row) is triangulated consistently across HeightAt,
// NormalAt, Raycast, and BuildMesh along the diagonal from (col+1, row) to
// (col, row+1):
//   - Triangle 0 (fx+fz <= 1): (v00, v01, v10)
//   - Triangle 1 (fx+fz >  1): (v10, v01, v11)
type Heightmap struct {
	Cols        int
	Rows        int
	CellSize    float32
	HeightScale float32
	Origin      math3d.Vec3
	Heights     []float32
	// Holes is an optional packed per-cell bitset of length ((Cols-1)*(Rows-1)+7)/8
	// where bit (idx&7) of Holes[idx>>3] marks cell idx = row*(Cols-1)+col as a
	// carved hole (cave entrance, tunnel, or basement cutout) omitted from
	// HeightAt, Raycast, BuildMesh, TerrainLOD, and Collider. Prefer IsHole,
	// SetHole, SetHoleMask, HoleMask, and ClearHoles over indexing Holes directly.
	Holes []byte
	// Splat optionally attaches splat-map material layers for gameplay queries via [Heightmap.LayerAt].
	Splat *TerrainSplatMap
	// FoliageDensity optionally attaches per-layer foliage scatter density maps keyed by foliage layer name, queried via [Heightmap.FoliageDensityAt].
	FoliageDensity map[string]*DensityMap
}

// TerrainHit describes the closest intersection between a ray and a Heightmap.
type TerrainHit struct {
	Point    math3d.Vec3
	Normal   math3d.Vec3
	Distance float32
	Col, Row int
}

// TerrainMesh holds indexed triangle-list geometry for a heightmap chunk ready
// for upload to a GPU vertex and index buffer. Triangles use counter-clockwise
// winding when viewed from +Y.
type TerrainMesh struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	UVs       []math3d.Vec2
	Indices   []uint32
}

// NewHeightmap allocates a flat (zero-elevation) Heightmap of cols x rows
// samples with the given cellSize and heightScale.
func NewHeightmap(cols, rows int, cellSize, heightScale float32) *Heightmap {
	if cols <= 0 || rows <= 0 {
		return &Heightmap{CellSize: cellSize, HeightScale: heightScale}
	}
	return &Heightmap{
		Cols:        cols,
		Rows:        rows,
		CellSize:    cellSize,
		HeightScale: heightScale,
		Heights:     make([]float32, cols*rows),
	}
}

// LoadHeightmapGray constructs a Heightmap from a grayscale (or color, converted
// to 16-bit luminance) image. Pixel intensities are normalized to [0, 1] with
// full 16-bit precision for [*image.Gray16] inputs and scaled by heightScale
// during height evaluation.
func LoadHeightmapGray(img image.Image, cellSize, heightScale float32) *Heightmap {
	if img == nil {
		return &Heightmap{CellSize: cellSize, HeightScale: heightScale}
	}
	b := img.Bounds()
	cols := b.Dx()
	rows := b.Dy()
	heights := make([]float32, cols*rows)
	const inv65535 = float32(1.0 / 65535.0)
	if g16, ok := img.(*image.Gray16); ok {
		for r := range rows {
			off := g16.PixOffset(b.Min.X, b.Min.Y+r)
			rowBase := r * cols
			for c := range cols {
				p := off + c*2
				y := uint16(g16.Pix[p])<<8 | uint16(g16.Pix[p+1])
				heights[rowBase+c] = float32(y) * inv65535
			}
		}
	} else {
		for r := range rows {
			rowBase := r * cols
			for c := range cols {
				g := color.Gray16Model.Convert(img.At(b.Min.X+c, b.Min.Y+r)).(color.Gray16)
				heights[rowBase+c] = float32(g.Y) * inv65535
			}
		}
	}
	return &Heightmap{
		Cols:        cols,
		Rows:        rows,
		CellSize:    cellSize,
		HeightScale: heightScale,
		Heights:     heights,
	}
}

// ToGray16 converts h's normalized [0, 1] heights into a 16-bit grayscale image
// suitable for lossless 16-bit PNG encoding without 8-bit banding. Values outside
// [0, 1] are clamped. Returns nil if h has non-positive dimensions or insufficient samples.
func (h *Heightmap) ToGray16() *image.Gray16 {
	if h == nil || h.Cols <= 0 || h.Rows <= 0 || len(h.Heights) < h.Cols*h.Rows {
		return nil
	}
	img := image.NewGray16(image.Rect(0, 0, h.Cols, h.Rows))
	for r := range h.Rows {
		rowBase := r * h.Cols
		off := img.PixOffset(0, r)
		for c := range h.Cols {
			v := h.Heights[rowBase+c]
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			y := uint16(math.Round(float64(v) * 65535.0))
			p := off + c*2
			img.Pix[p] = uint8(y >> 8)
			img.Pix[p+1] = uint8(y)
		}
	}
	return img
}

// EncodePNG encodes h as a 16-bit grayscale PNG image into w.
func (h *Heightmap) EncodePNG(w io.Writer) error {
	if w == nil {
		return errors.New("world3d: nil writer")
	}
	img := h.ToGray16()
	if img == nil {
		return errors.New("world3d: invalid heightmap for PNG encoding")
	}
	return png.Encode(w, img)
}

// EncodeHeightmapPNG encodes h as a 16-bit grayscale PNG byte slice.
func EncodeHeightmapPNG(h *Heightmap) ([]byte, error) {
	var buf bytes.Buffer
	if err := h.EncodePNG(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeHeightmapPNG decodes a PNG image (preserving full 16-bit precision for
// 16-bit grayscale PNGs) from r and returns a [*Heightmap] with cellSize and heightScale.
func DecodeHeightmapPNG(r io.Reader, cellSize, heightScale float32) (*Heightmap, error) {
	if r == nil {
		return nil, errors.New("world3d: nil reader")
	}
	img, err := png.Decode(r)
	if err != nil {
		return nil, fmt.Errorf("world3d: decode heightmap PNG: %w", err)
	}
	b := img.Bounds()
	if b.Dx() < 2 || b.Dy() < 2 {
		return nil, fmt.Errorf("world3d: heightmap PNG is %dx%d, need at least 2x2", b.Dx(), b.Dy())
	}
	return LoadHeightmapGray(img, cellSize, heightScale), nil
}

// FoliageDensityAt samples the attached foliage density map for layer at world
// coordinates (x, z). The boolean reports whether (x, z) lies inside the
// heightmap's XZ footprint. Returns (0, false) when h is invalid or has no
// density map for layer.
func (h *Heightmap) FoliageDensityAt(layer string, x, z float32) (float32, bool) {
	if !h.valid() || len(h.FoliageDensity) == 0 {
		return 0, false
	}
	dm := h.FoliageDensity[layer]
	if dm == nil || dm.Width <= 0 || dm.Height <= 0 || len(dm.Data) < dm.Width*dm.Height {
		return 0, false
	}
	spanX := float32(h.Cols-1) * h.CellSize
	spanZ := float32(h.Rows-1) * h.CellSize
	u := (x - h.Origin.X) / spanX
	v := (z - h.Origin.Z) / spanZ
	inBounds := !math.IsNaN(float64(u)) && !math.IsNaN(float64(v)) &&
		!math.IsInf(float64(u), 0) && !math.IsInf(float64(v), 0) &&
		u >= 0 && u <= 1 && v >= 0 && v <= 1
	return dm.Sample(u, v), inBounds
}

func (h *Heightmap) valid() bool {
	return h != nil && h.Cols >= 2 && h.Rows >= 2 && h.CellSize > 0 && len(h.Heights) >= h.Cols*h.Rows
}

// IsHole reports whether terrain cell (col, row) is marked as a carved hole.
// Out-of-bounds indices or an invalid heightmap return false.
func (h *Heightmap) IsHole(col, row int) bool {
	if !h.valid() || len(h.Holes) == 0 || col < 0 || col >= h.Cols-1 || row < 0 || row >= h.Rows-1 {
		return false
	}
	idx := row*(h.Cols-1) + col
	byteIdx := idx >> 3
	if byteIdx >= len(h.Holes) {
		return false
	}
	return h.Holes[byteIdx]&(1<<uint(idx&7)) != 0
}

// SetHole marks or clears terrain cell (col, row) as a carved hole.
// Out-of-bounds indices or an invalid heightmap are ignored.
func (h *Heightmap) SetHole(col, row int, hole bool) {
	if !h.valid() || col < 0 || col >= h.Cols-1 || row < 0 || row >= h.Rows-1 {
		return
	}
	cellCount := (h.Cols - 1) * (h.Rows - 1)
	idx := row*(h.Cols-1) + col
	byteIdx := idx >> 3
	mask := byte(1 << uint(idx&7))
	if !hole {
		if byteIdx < len(h.Holes) {
			h.Holes[byteIdx] &^= mask
		}
		return
	}
	need := (cellCount + 7) >> 3
	if len(h.Holes) < need {
		next := make([]byte, need)
		copy(next, h.Holes)
		h.Holes = next
	}
	h.Holes[byteIdx] |= mask
}

// HasHoles reports whether any terrain cell in h is marked as a carved hole.
func (h *Heightmap) HasHoles() bool {
	if !h.valid() || len(h.Holes) == 0 {
		return false
	}
	cellCount := (h.Cols - 1) * (h.Rows - 1)
	fullBytes := cellCount >> 3
	n := min(len(h.Holes), fullBytes)
	for i := range n {
		if h.Holes[i] != 0 {
			return true
		}
	}
	rem := cellCount & 7
	if rem > 0 && fullBytes < len(h.Holes) {
		if h.Holes[fullBytes]&((1<<uint(rem))-1) != 0 {
			return true
		}
	}
	return false
}

// ClearHoles removes all carved holes from h.
func (h *Heightmap) ClearHoles() {
	if h == nil {
		return
	}
	h.Holes = nil
}

// SetHoleMask replaces h's hole bitset from a row-major (Cols-1)*(Rows-1)
// boolean slice. Passing nil or an all-false slice clears all holes.
func (h *Heightmap) SetHoleMask(mask []bool) {
	if !h.valid() {
		return
	}
	cellCount := (h.Cols - 1) * (h.Rows - 1)
	if len(mask) == 0 {
		h.Holes = nil
		return
	}
	n := min(len(mask), cellCount)
	var bits []byte
	for idx := range n {
		if !mask[idx] {
			continue
		}
		if bits == nil {
			bits = make([]byte, (cellCount+7)>>3)
		}
		bits[idx>>3] |= 1 << uint(idx&7)
	}
	h.Holes = bits
}

// HoleMask returns a newly allocated row-major (Cols-1)*(Rows-1) boolean slice
// indicating which cells are carved holes, or nil if h is invalid.
func (h *Heightmap) HoleMask() []bool {
	if !h.valid() {
		return nil
	}
	cellCount := (h.Cols - 1) * (h.Rows - 1)
	out := make([]bool, cellCount)
	if len(h.Holes) == 0 {
		return out
	}
	for idx := range cellCount {
		byteIdx := idx >> 3
		if byteIdx >= len(h.Holes) {
			break
		}
		out[idx] = h.Holes[byteIdx]&(1<<uint(idx&7)) != 0
	}
	return out
}

// hasHoleInRect reports whether any cell in the half-open cell rectangle
// [c0, c1) x [r0, r1) is marked as a hole.
func (h *Heightmap) hasHoleInRect(c0, r0, c1, r1 int) bool {
	if !h.valid() || len(h.Holes) == 0 {
		return false
	}
	if c0 < 0 {
		c0 = 0
	}
	if r0 < 0 {
		r0 = 0
	}
	if c1 > h.Cols-1 {
		c1 = h.Cols - 1
	}
	if r1 > h.Rows-1 {
		r1 = h.Rows - 1
	}
	if c0 >= c1 || r0 >= r1 {
		return false
	}
	cellCols := h.Cols - 1
	for r := r0; r < r1; r++ {
		rowBase := r * cellCols
		for c := c0; c < c1; c++ {
			idx := rowBase + c
			byteIdx := idx >> 3
			if byteIdx >= len(h.Holes) {
				return false
			}
			if h.Holes[byteIdx]&(1<<uint(idx&7)) != 0 {
				return true
			}
		}
	}
	return false
}

// ApplyHoleMaskImage populates h's hole bitset from a grayscale or color image.
// Pixels whose 16-bit luminance exceeds 32767 (equivalent to > 127 in 8-bit
// grayscale) mark the corresponding cell as a carved hole. The image dimensions
// must be either (Cols-1)x(Rows-1) (exact per-cell mask) or Cols x Rows
// (heightmap sample size, using the top-left (Cols-1)x(Rows-1) pixels).
func (h *Heightmap) ApplyHoleMaskImage(img image.Image) error {
	if !h.valid() {
		return errors.New("world3d: cannot apply hole mask to invalid heightmap")
	}
	if img == nil {
		h.Holes = nil
		return nil
	}
	b := img.Bounds()
	w, ht := b.Dx(), b.Dy()
	cellCols, cellRows := h.Cols-1, h.Rows-1
	if !((w == cellCols && ht == cellRows) || (w == h.Cols && ht == h.Rows)) {
		return fmt.Errorf("world3d: hole map image is %dx%d, expected %dx%d or %dx%d", w, ht, cellCols, cellRows, h.Cols, h.Rows)
	}
	cellCount := cellCols * cellRows
	var bits []byte
	setBit := func(idx int) {
		if bits == nil {
			bits = make([]byte, (cellCount+7)>>3)
		}
		bits[idx>>3] |= 1 << uint(idx&7)
	}
	switch src := img.(type) {
	case *image.Gray:
		for r := range cellRows {
			off := src.PixOffset(b.Min.X, b.Min.Y+r)
			rowBase := r * cellCols
			for c := range cellCols {
				if src.Pix[off+c] > 127 {
					setBit(rowBase + c)
				}
			}
		}
	case *image.Gray16:
		for r := range cellRows {
			off := src.PixOffset(b.Min.X, b.Min.Y+r)
			rowBase := r * cellCols
			for c := range cellCols {
				p := off + c*2
				y := uint16(src.Pix[p])<<8 | uint16(src.Pix[p+1])
				if y > 32767 {
					setBit(rowBase + c)
				}
			}
		}
	default:
		for r := range cellRows {
			rowBase := r * cellCols
			for c := range cellCols {
				g := color.Gray16Model.Convert(img.At(b.Min.X+c, b.Min.Y+r)).(color.Gray16)
				if g.Y > 32767 {
					setBit(rowBase + c)
				}
			}
		}
	}
	h.Holes = bits
	return nil
}

// HolesToGray converts h's per-cell hole mask into an 8-bit grayscale image of
// size (Cols-1)x(Rows-1) where carved holes are white (255) and solid cells are
// black (0). Returns nil if h is invalid.
func (h *Heightmap) HolesToGray() *image.Gray {
	if !h.valid() {
		return nil
	}
	cellCols, cellRows := h.Cols-1, h.Rows-1
	img := image.NewGray(image.Rect(0, 0, cellCols, cellRows))
	if !h.HasHoles() {
		return img
	}
	for r := range cellRows {
		off := img.PixOffset(0, r)
		for c := range cellCols {
			if h.IsHole(c, r) {
				img.Pix[off+c] = 255
			}
		}
	}
	return img
}

// EncodeHolesPNG encodes h's per-cell hole mask as an 8-bit grayscale PNG into w.
func (h *Heightmap) EncodeHolesPNG(w io.Writer) error {
	if w == nil {
		return errors.New("world3d: nil writer")
	}
	img := h.HolesToGray()
	if img == nil {
		return errors.New("world3d: invalid heightmap for hole mask PNG encoding")
	}
	return png.Encode(w, img)
}

// EncodeHeightmapHolesPNG encodes h's per-cell hole mask as an 8-bit grayscale PNG byte slice.
func EncodeHeightmapHolesPNG(h *Heightmap) ([]byte, error) {
	var buf bytes.Buffer
	if err := h.EncodeHolesPNG(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SampleHeight returns the world-space Y height at grid sample (col, row),
// clamping col and row to valid sample indices.
func (h *Heightmap) SampleHeight(col, row int) float32 {
	if h == nil || h.Cols <= 0 || h.Rows <= 0 || len(h.Heights) < h.Cols*h.Rows {
		return 0
	}
	if col < 0 {
		col = 0
	} else if col >= h.Cols {
		col = h.Cols - 1
	}
	if row < 0 {
		row = 0
	} else if row >= h.Rows {
		row = h.Rows - 1
	}
	return h.Origin.Y + h.Heights[row*h.Cols+col]*h.HeightScale
}

// Bounds returns the world-space axis-aligned bounding box enclosing the terrain.
func (h *Heightmap) Bounds() math3d.AABB {
	if !h.valid() {
		return math3d.AABBEmpty()
	}
	minY := h.SampleHeight(0, 0)
	maxY := minY
	total := h.Cols * h.Rows
	for i := 1; i < total; i++ {
		y := h.Origin.Y + h.Heights[i]*h.HeightScale
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	return math3d.AABB{
		Min: math3d.Vec3{
			X: h.Origin.X,
			Y: minY,
			Z: h.Origin.Z,
		},
		Max: math3d.Vec3{
			X: h.Origin.X + float32(h.Cols-1)*h.CellSize,
			Y: maxY,
			Z: h.Origin.Z + float32(h.Rows-1)*h.CellSize,
		},
	}
}

// HeightAt returns the exact barycentric triangle-interpolated world Y height
// at world coordinates (x, z), or (0, false) if (x, z) lies outside the terrain
// or inside a carved hole cell.
func (h *Heightmap) HeightAt(x, z float32) (float32, bool) {
	if !h.valid() {
		return 0, false
	}
	cx, cz, fx, fz, ok := h.cellCoords(x, z)
	if !ok || h.IsHole(cx, cz) {
		return 0, false
	}
	return h.interpCellHeight(cx, cz, fx, fz), true
}

// rawHeightAt evaluates the underlying barycentric elevation at (x, z) ignoring
// carved hole masks so stencil operations such as GenerateAutoSplatMap do not
// introduce artificial zero-elevation cliffs adjacent to terrain holes.
func (h *Heightmap) rawHeightAt(x, z float32) (float32, bool) {
	if !h.valid() {
		return 0, false
	}
	cx, cz, fx, fz, ok := h.cellCoords(x, z)
	if !ok {
		return 0, false
	}
	return h.interpCellHeight(cx, cz, fx, fz), true
}

func (h *Heightmap) interpCellHeight(cx, cz int, fx, fz float32) float32 {
	h00 := h.SampleHeight(cx, cz)
	h10 := h.SampleHeight(cx+1, cz)
	h01 := h.SampleHeight(cx, cz+1)
	h11 := h.SampleHeight(cx+1, cz+1)

	if fx+fz <= 1 {
		return (1-fx-fz)*h00 + fx*h10 + fz*h01
	}
	return (1-fz)*h10 + (1-fx)*h01 + (fx+fz-1)*h11
}

// NormalAt returns the unit upward (+Y) surface normal of the terrain triangle
// containing (x, z). If (x, z) lies outside the terrain or inside a carved hole
// cell, Vec3Up is returned.
func (h *Heightmap) NormalAt(x, z float32) math3d.Vec3 {
	if !h.valid() {
		return math3d.Vec3Up()
	}
	cx, cz, fx, fz, ok := h.cellCoords(x, z)
	if !ok || h.IsHole(cx, cz) {
		return math3d.Vec3Up()
	}
	h00 := h.SampleHeight(cx, cz)
	h10 := h.SampleHeight(cx+1, cz)
	h01 := h.SampleHeight(cx, cz+1)
	h11 := h.SampleHeight(cx+1, cz+1)

	invS := 1 / h.CellSize
	if fx+fz <= 1 {
		return math3d.Vec3{
			X: -(h10 - h00) * invS,
			Y: 1,
			Z: -(h01 - h00) * invS,
		}.Norm()
	}
	return math3d.Vec3{
		X: -(h11 - h01) * invS,
		Y: 1,
		Z: -(h11 - h10) * invS,
	}.Norm()
}

func (h *Heightmap) cellCoords(x, z float32) (cx, cz int, fx, fz float32, ok bool) {
	gx := (x - h.Origin.X) / h.CellSize
	gz := (z - h.Origin.Z) / h.CellSize
	maxC := float32(h.Cols - 1)
	maxR := float32(h.Rows - 1)
	if !(gx >= 0 && gz >= 0 && gx <= maxC && gz <= maxR) {
		return 0, 0, 0, 0, false
	}
	cx = int(math.Floor(float64(gx)))
	cz = int(math.Floor(float64(gz)))
	if cx >= h.Cols-1 {
		cx = h.Cols - 2
	}
	if cz >= h.Rows-1 {
		cz = h.Rows - 2
	}
	fx = math3d.Clamp(gx-float32(cx), 0, 1)
	fz = math3d.Clamp(gz-float32(cz), 0, 1)
	return cx, cz, fx, fz, true
}

func (h *Heightmap) cellVertices(cx, cz int) (v00, v10, v01, v11 math3d.Vec3) {
	x0 := h.Origin.X + float32(cx)*h.CellSize
	x1 := x0 + h.CellSize
	z0 := h.Origin.Z + float32(cz)*h.CellSize
	z1 := z0 + h.CellSize
	v00 = math3d.Vec3{X: x0, Y: h.SampleHeight(cx, cz), Z: z0}
	v10 = math3d.Vec3{X: x1, Y: h.SampleHeight(cx+1, cz), Z: z0}
	v01 = math3d.Vec3{X: x0, Y: h.SampleHeight(cx, cz+1), Z: z1}
	v11 = math3d.Vec3{X: x1, Y: h.SampleHeight(cx+1, cz+1), Z: z1}
	return v00, v10, v01, v11
}

// Raycast intersects ray with the heightmap using 2D grid DDA traversal paired
// with exact Möller-Trumbore triangle intersection. It visits only the cells under the ray, O(Cols+Rows) at most, and never scans the whole height grid. Distance and maxDist are
// measured in world-space Euclidean units (ray.Dir need not be unit-length).
func (h *Heightmap) Raycast(ray math3d.Ray, maxDist float32) (TerrainHit, bool) {
	if !h.valid() || maxDist < 0 {
		return TerrainHit{}, false
	}
	dirLen := ray.Dir.Len()
	if dirLen < 1e-7 {
		return TerrainHit{}, false
	}
	unitRay := math3d.Ray{
		Origin: ray.Origin,
		Dir:    ray.Dir.Scale(1 / dirLen),
	}

	// Clip the ray to the terrain's XZ footprint only. Bounds() scans every sample (milliseconds on a large map), and the DDA below already visits only the O(Cols+Rows) cells under the ray, so the Y range is not needed for correctness (#546).
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: h.Origin.X, Y: -math.MaxFloat32, Z: h.Origin.Z},
		Max: math3d.Vec3{X: h.Origin.X + float32(h.Cols-1)*h.CellSize, Y: math.MaxFloat32, Z: h.Origin.Z + float32(h.Rows-1)*h.CellSize},
	}

	tMin, tMax, hitAABB := unitRay.IntersectAABB(bounds)
	if !hitAABB || tMin > maxDist {
		return TerrainHit{}, false
	}
	tStart := max(float32(0), tMin)
	tEnd := min(maxDist, tMax)
	if tStart > tEnd {
		return TerrainHit{}, false
	}

	var best TerrainHit
	bestT := maxDist + 1
	found := false

	testCell := func(cx, cz int) {
		if h.IsHole(cx, cz) {
			return
		}
		v00, v10, v01, v11 := h.cellVertices(cx, cz)
		// Triangle 0: (v00, v01, v10)
		if t, _, _, ok := unitRay.IntersectTriangle(v00, v01, v10); ok && t >= 0 && t <= maxDist && t < bestT {
			bestT = t
			found = true
			best = TerrainHit{
				Point:    unitRay.At(t),
				Normal:   v01.Sub(v00).Cross(v10.Sub(v00)).Norm(),
				Distance: t,
				Col:      cx,
				Row:      cz,
			}
		}
		// Triangle 1: (v10, v01, v11)
		if t, _, _, ok := unitRay.IntersectTriangle(v10, v01, v11); ok && t >= 0 && t <= maxDist && t < bestT {
			bestT = t
			found = true
			best = TerrainHit{
				Point:    unitRay.At(t),
				Normal:   v01.Sub(v10).Cross(v11.Sub(v10)).Norm(),
				Distance: t,
				Col:      cx,
				Row:      cz,
			}
		}
	}

	// Vertical ray touches only a single cell.
	const axisEps = 1e-7
	absDX := float32(math.Abs(float64(unitRay.Dir.X)))
	absDZ := float32(math.Abs(float64(unitRay.Dir.Z)))
	if absDX < axisEps && absDZ < axisEps {
		cx, cz, _, _, ok := h.cellCoords(unitRay.Origin.X, unitRay.Origin.Z)
		if !ok {
			return TerrainHit{}, false
		}
		testCell(cx, cz)
		return best, found
	}

	// Amanatides-Woo 2D grid DDA traversal from pStart.
	pStart := unitRay.At(tStart)
	cx := int(math.Floor(float64((pStart.X - h.Origin.X) / h.CellSize)))
	cz := int(math.Floor(float64((pStart.Z - h.Origin.Z) / h.CellSize)))
	if cx < 0 {
		cx = 0
	} else if cx >= h.Cols-1 {
		cx = h.Cols - 2
	}
	if cz < 0 {
		cz = 0
	} else if cz >= h.Rows-1 {
		cz = h.Rows - 2
	}

	posInf := float32(math.Inf(1))
	stepX, stepZ := 0, 0
	tMaxX, tMaxZ := posInf, posInf
	tDeltaX, tDeltaZ := posInf, posInf

	if absDX >= axisEps {
		if unitRay.Dir.X > 0 {
			stepX = 1
			nextX := h.Origin.X + float32(cx+1)*h.CellSize
			tMaxX = (nextX - unitRay.Origin.X) / unitRay.Dir.X
		} else {
			stepX = -1
			nextX := h.Origin.X + float32(cx)*h.CellSize
			tMaxX = (nextX - unitRay.Origin.X) / unitRay.Dir.X
		}
		tDeltaX = h.CellSize / absDX
	}
	if absDZ >= axisEps {
		if unitRay.Dir.Z > 0 {
			stepZ = 1
			nextZ := h.Origin.Z + float32(cz+1)*h.CellSize
			tMaxZ = (nextZ - unitRay.Origin.Z) / unitRay.Dir.Z
		} else {
			stepZ = -1
			nextZ := h.Origin.Z + float32(cz)*h.CellSize
			tMaxZ = (nextZ - unitRay.Origin.Z) / unitRay.Dir.Z
		}
		tDeltaZ = h.CellSize / absDZ
	}

	maxSteps := h.Cols + h.Rows + 4
	for range maxSteps {
		if cx < 0 || cx >= h.Cols-1 || cz < 0 || cz >= h.Rows-1 {
			break
		}
		testCell(cx, cz)

		nextT := min(tMaxX, tMaxZ)
		if found && bestT <= nextT+1e-4 {
			return best, true
		}
		if nextT > tEnd+1e-4 {
			break
		}

		if tMaxX <= tMaxZ {
			cx += stepX
			tMaxX += tDeltaX
		} else {
			cz += stepZ
			tMaxZ += tDeltaZ
		}
	}

	return best, found
}

// BuildMesh generates an indexed triangle mesh for the rectangular chunk of
// grid cells starting at (chunkCol, chunkRow) and spanning (chunkCols, chunkRows)
// cells. If chunkCols or chunkRows is <= 0, the chunk extends to the remaining
// edge of the heightmap.
func (h *Heightmap) BuildMesh(chunkCol, chunkRow, chunkCols, chunkRows int) TerrainMesh {
	if !h.valid() {
		return TerrainMesh{}
	}
	if chunkCol < 0 {
		chunkCol = 0
	}
	if chunkRow < 0 {
		chunkRow = 0
	}
	if chunkCol >= h.Cols-1 || chunkRow >= h.Rows-1 {
		return TerrainMesh{}
	}
	if chunkCols <= 0 {
		chunkCols = (h.Cols - 1) - chunkCol
	}
	if chunkRows <= 0 {
		chunkRows = (h.Rows - 1) - chunkRow
	}
	endCol := min(chunkCol+chunkCols, h.Cols-1)
	endRow := min(chunkRow+chunkRows, h.Rows-1)
	nx := endCol - chunkCol
	nz := endRow - chunkRow
	if nx <= 0 || nz <= 0 {
		return TerrainMesh{}
	}

	vertCols := nx + 1
	vertRows := nz + 1
	invMaxC := float32(1) / float32(h.Cols-1)
	invMaxR := float32(1) / float32(h.Rows-1)

	if h.hasHoleInRect(chunkCol, chunkRow, endCol, endRow) {
		vertMap := make([]uint32, vertCols*vertRows)
		mesh := TerrainMesh{
			Positions: make([]math3d.Vec3, 0, vertCols*vertRows),
			Normals:   make([]math3d.Vec3, 0, vertCols*vertRows),
			UVs:       make([]math3d.Vec2, 0, vertCols*vertRows),
			Indices:   make([]uint32, 0, nx*nz*6),
		}
		getVert := func(lc, lr int) uint32 {
			slot := lr*vertCols + lc
			if v := vertMap[slot]; v != 0 {
				return v - 1
			}
			gc := chunkCol + lc
			gr := chunkRow + lr
			idx := uint32(len(mesh.Positions))
			mesh.Positions = append(mesh.Positions, math3d.Vec3{
				X: h.Origin.X + float32(gc)*h.CellSize,
				Y: h.SampleHeight(gc, gr),
				Z: h.Origin.Z + float32(gr)*h.CellSize,
			})
			mesh.Normals = append(mesh.Normals, h.vertexNormal(gc, gr))
			mesh.UVs = append(mesh.UVs, math3d.Vec2{
				X: float32(gc) * invMaxC,
				Y: float32(gr) * invMaxR,
			})
			vertMap[slot] = idx + 1
			return idx
		}
		for lr := range nz {
			gr := chunkRow + lr
			for lc := range nx {
				if h.IsHole(chunkCol+lc, gr) {
					continue
				}
				i00 := getVert(lc, lr)
				i10 := getVert(lc+1, lr)
				i01 := getVert(lc, lr+1)
				i11 := getVert(lc+1, lr+1)
				mesh.Indices = append(mesh.Indices,
					i00, i01, i10,
					i10, i01, i11,
				)
			}
		}
		if len(mesh.Indices) == 0 {
			return TerrainMesh{}
		}
		return mesh
	}

	vertCount := vertCols * vertRows
	mesh := TerrainMesh{
		Positions: make([]math3d.Vec3, vertCount),
		Normals:   make([]math3d.Vec3, vertCount),
		UVs:       make([]math3d.Vec2, vertCount),
		Indices:   make([]uint32, 0, nx*nz*6),
	}

	for lr := range vertRows {
		gr := chunkRow + lr
		for lc := range vertCols {
			gc := chunkCol + lc
			idx := lr*vertCols + lc
			mesh.Positions[idx] = math3d.Vec3{
				X: h.Origin.X + float32(gc)*h.CellSize,
				Y: h.SampleHeight(gc, gr),
				Z: h.Origin.Z + float32(gr)*h.CellSize,
			}
			mesh.Normals[idx] = h.vertexNormal(gc, gr)
			mesh.UVs[idx] = math3d.Vec2{
				X: float32(gc) * invMaxC,
				Y: float32(gr) * invMaxR,
			}
		}
	}

	for lr := range nz {
		for lc := range nx {
			i00 := uint32(lr*vertCols + lc)
			i10 := i00 + 1
			i01 := i00 + uint32(vertCols)
			i11 := i01 + 1
			mesh.Indices = append(mesh.Indices,
				i00, i01, i10,
				i10, i01, i11,
			)
		}
	}
	return mesh
}

// vertexNormal computes a smooth unit upward normal at grid vertex (col, row)
// using central differences (one-sided at terrain borders).
func (h *Heightmap) vertexNormal(col, row int) math3d.Vec3 {
	cols := h.Cols
	rows := h.Rows
	heights := h.Heights
	cL := col - 1
	if cL < 0 {
		cL = 0
	}
	cR := col + 1
	if cR >= cols {
		cR = cols - 1
	}
	rU := row - 1
	if rU < 0 {
		rU = 0
	}
	rD := row + 1
	if rD >= rows {
		rD = rows - 1
	}

	rowOff := row * cols
	scale := h.HeightScale / h.CellSize
	var dhdx, dhdz float32
	if cR-cL == 2 {
		dhdx = (heights[rowOff+cR] - heights[rowOff+cL]) * (0.5 * scale)
	} else {
		dhdx = (heights[rowOff+cR] - heights[rowOff+cL]) * scale
	}
	if rD-rU == 2 {
		dhdz = (heights[rD*cols+col] - heights[rU*cols+col]) * (0.5 * scale)
	} else {
		dhdz = (heights[rD*cols+col] - heights[rU*cols+col]) * scale
	}
	return math3d.Vec3{X: -dhdx, Y: 1, Z: -dhdz}.Norm()
}
