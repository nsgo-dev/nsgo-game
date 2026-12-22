package render3d

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Octahedral impostor grid, atlas, and validation constants.
const (
	// DefaultImpostorGridSize is the default NxN octahedral view grid resolution (8x8 = 64 views).
	DefaultImpostorGridSize = 8
	// MinImpostorGridSize is the smallest supported octahedral grid dimension.
	MinImpostorGridSize = 2
	// MaxImpostorGridSize is the largest supported octahedral grid dimension (16x16 = 256 views).
	MaxImpostorGridSize = 16

	// DefaultImpostorCellSize is the default per-view cell resolution in pixels (64x64 -> 512x512 for an 8x8 grid).
	DefaultImpostorCellSize = 64
	// MinImpostorCellSize is the smallest supported per-view cell size in pixels.
	MinImpostorCellSize = 8
	// MaxImpostorCellSize is the largest supported per-view cell size in pixels.
	MaxImpostorCellSize = 512
	// MaxImpostorAtlasDim caps the baked square atlas dimension (GridSize * CellSize) in pixels.
	MaxImpostorAtlasDim = 4096

	// DefaultImpostorDilationPixels is the default number of alpha-edge bleeding passes per atlas cell.
	DefaultImpostorDilationPixels = 4

	// DefaultImpostorAlphaCutoff is the default alpha coverage threshold used by [GPUImpostorAtlas] when AlphaCutoff is zero.
	DefaultImpostorAlphaCutoff float32 = 0.5
)

// ErrInvalidImpostor is wrapped by errors returned when validating, baking, uploading, or rendering an octahedral impostor.
var ErrInvalidImpostor = errors.New("render3d: invalid impostor")

// ImpostorMode selects the octahedral projection grid topology used for baking and runtime lookup.
type ImpostorMode uint8

const (
	// ImpostorHemiOctahedral maps the upper hemisphere (y >= 0) onto [0, 1]^2, ideal for grounded trees, buildings, and open-world props.
	ImpostorHemiOctahedral ImpostorMode = iota
	// ImpostorFullOctahedral maps the full unit sphere onto [0, 1]^2, ideal for aerial, floating, or freely rotated props.
	ImpostorFullOctahedral
)

// String returns the canonical lowercase name of m.
func (m ImpostorMode) String() string {
	switch m {
	case ImpostorHemiOctahedral:
		return "hemi_octahedral"
	case ImpostorFullOctahedral:
		return "full_octahedral"
	default:
		return "unknown"
	}
}

func validImpostorMode(m ImpostorMode) bool {
	return m == ImpostorHemiOctahedral || m == ImpostorFullOctahedral
}

// OctahedralSample holds the three nearest octahedral grid cells and their barycentric blend weights for a view direction.
type OctahedralSample struct {
	// GridUV is the encoded octahedral coordinate in [0, 1]^2.
	GridUV math3d.Vec2
	// Cells holds the three (col, row) grid indices in [0, gridSize-1].
	Cells [3][2]int
	// Weights holds the corresponding non-negative barycentric weights summing to 1.
	Weights [3]float32
}

func signNotZero32(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// OctahedralEncode maps a 3D unit view direction onto [0, 1]^2 octahedral grid coordinates
// matching the runtime WGSL shader identically. For [ImpostorHemiOctahedral], directions below
// the horizon (dir.Y < 0) are clamped onto the equator (y = 0). Zero or non-finite directions
// map to the zenith center (0.5, 0.5).
func OctahedralEncode(dir math3d.Vec3, mode ImpostorMode) math3d.Vec2 {
	if !finite3(dir) {
		return math3d.Vec2{X: 0.5, Y: 0.5}
	}
	x, y, z := dir.X, dir.Y, dir.Z
	if mode == ImpostorHemiOctahedral {
		if y < 0 {
			y = 0
		}
		sum := abs32(x) + y + abs32(z)
		if !(sum > 1e-12) || isInf32(sum) {
			return math3d.Vec2{X: 0.5, Y: 0.5}
		}
		ox := x / sum
		oz := z / sum
		u := ox + oz
		v := ox - oz
		return math3d.Vec2{
			X: clamp01(u*0.5 + 0.5),
			Y: clamp01(v*0.5 + 0.5),
		}
	}

	sum := abs32(x) + abs32(y) + abs32(z)
	if !(sum > 1e-12) || isInf32(sum) {
		return math3d.Vec2{X: 0.5, Y: 0.5}
	}
	ox := x / sum
	oy := y / sum
	oz := z / sum
	if oy < 0 {
		fx := (1 - abs32(oz)) * signNotZero32(ox)
		fz := (1 - abs32(ox)) * signNotZero32(oz)
		ox, oz = fx, fz
	}
	return math3d.Vec2{
		X: clamp01(ox*0.5 + 0.5),
		Y: clamp01(oz*0.5 + 0.5),
	}
}

// OctahedralDecode maps [0, 1]^2 octahedral grid coordinates back to a unit 3D view direction,
// matching the runtime WGSL shader identically. Non-finite coordinates default to (0.5, 0.5) (+Y).
func OctahedralDecode(uv math3d.Vec2, mode ImpostorMode) math3d.Vec3 {
	u, v := uv.X, uv.Y
	if !finite(u) {
		u = 0.5
	}
	if !finite(v) {
		v = 0.5
	}
	u = clamp01(u)
	v = clamp01(v)

	if mode == ImpostorHemiOctahedral {
		su := u*2 - 1
		sv := v*2 - 1
		ox := 0.5 * (su + sv)
		oz := 0.5 * (su - sv)
		oy := 1 - abs32(ox) - abs32(oz)
		if oy < 0 {
			oy = 0
		}
		if d, ok := unitVec(math3d.Vec3{X: ox, Y: oy, Z: oz}); ok {
			return d
		}
		return math3d.Vec3Up()
	}

	ox := u*2 - 1
	oz := v*2 - 1
	oy := 1 - abs32(ox) - abs32(oz)
	if oy < 0 {
		fx := (1 - abs32(oz)) * signNotZero32(ox)
		fz := (1 - abs32(ox)) * signNotZero32(oz)
		ox, oz = fx, fz
	}
	if d, ok := unitVec(math3d.Vec3{X: ox, Y: oy, Z: oz}); ok {
		return d
	}
	return math3d.Vec3Up()
}

// OctahedralBarycentric maps dir onto an NxN octahedral grid and returns the three nearest
// triangle-cell view indices and non-negative barycentric weights summing to 1, matching
// the runtime WGSL fragment shader identically. Grid sizes below [MinImpostorGridSize] are clamped to 2.
func OctahedralBarycentric(dir math3d.Vec3, gridSize int, mode ImpostorMode) OctahedralSample {
	if gridSize < MinImpostorGridSize {
		gridSize = MinImpostorGridSize
	}
	uv := OctahedralEncode(dir, mode)
	maxIdx := gridSize - 1
	gx := uv.X * float32(maxIdx)
	gy := uv.Y * float32(maxIdx)

	cx := int(math.Floor(float64(gx)))
	cy := int(math.Floor(float64(gy)))
	if cx < 0 {
		cx = 0
	} else if cx >= maxIdx {
		cx = maxIdx - 1
	}
	if cy < 0 {
		cy = 0
	} else if cy >= maxIdx {
		cy = maxIdx - 1
	}

	fx := clamp01(gx - float32(cx))
	fy := clamp01(gy - float32(cy))

	var s OctahedralSample
	s.GridUV = uv
	if fx >= fy {
		s.Cells = [3][2]int{
			{cx, cy},
			{cx + 1, cy},
			{cx + 1, cy + 1},
		}
		s.Weights = [3]float32{
			1 - fx,
			fx - fy,
			fy,
		}
	} else {
		s.Cells = [3][2]int{
			{cx, cy},
			{cx, cy + 1},
			{cx + 1, cy + 1},
		}
		s.Weights = [3]float32{
			1 - fy,
			fy - fx,
			fx,
		}
	}
	return s
}

// OctahedralViewBasis returns the deterministic right-handed orthonormal basis (right, up, forward)
// for an orthographic impostor view pointing from the object center toward dir, where right x up == forward.
// Both the pure-Go baker and the WGSL runtime shader use this exact basis so view planes align seamlessly,
// including at the +Y and -Y poles.
func OctahedralViewBasis(dir math3d.Vec3) (right, up, forward math3d.Vec3) {
	d, ok := unitVec(dir)
	if !ok {
		return math3d.Vec3Right(), math3d.Vec3Up(), math3d.Vec3UnitZ()
	}
	refUp := math3d.Vec3Up()
	if abs32(d.Y) >= 0.999 {
		if d.Y >= 0 {
			refUp = math3d.Vec3{Z: -1}
		} else {
			refUp = math3d.Vec3{Z: 1}
		}
	}
	r, ok := unitVec(refUp.Cross(d))
	if !ok {
		r = anyPerpendicular(d)
	}
	u, ok := unitVec(d.Cross(r))
	if !ok {
		u = math3d.Vec3Up()
	}
	return r, u, d
}

// ImpostorBakeOptions configures [BakeImpostor] and [BakeImpostorMesh].
type ImpostorBakeOptions struct {
	// Mode selects hemi-octahedral ([ImpostorHemiOctahedral], default) or full-octahedral ([ImpostorFullOctahedral]) view capture.
	Mode ImpostorMode
	// GridSize is the NxN view count per axis. Zero defaults to [DefaultImpostorGridSize] (8); valid range is [MinImpostorGridSize, MaxImpostorGridSize].
	GridSize int
	// CellSize is the pixel width and height of each view cell. Zero defaults to [DefaultImpostorCellSize] (64); valid range is [MinImpostorCellSize, MaxImpostorCellSize].
	CellSize int
	// DilationPixels sets how many alpha-edge bleeding iterations run per cell to eliminate dark bilinear fringes. Zero defaults to [DefaultImpostorDilationPixels] (4); negative values disable dilation.
	DilationPixels int
	// PaddingRatio optionally expands the capture bounding sphere radius by (1 + PaddingRatio) in [0, 0.25].
	PaddingRatio float32
}

// Validate checks that every field of o is within supported caps. Errors wrap [ErrInvalidImpostor].
func (o ImpostorBakeOptions) Validate() error {
	if !validImpostorMode(o.Mode) {
		return fmt.Errorf("%w: unknown mode %d", ErrInvalidImpostor, o.Mode)
	}
	grid := o.GridSize
	if grid == 0 {
		grid = DefaultImpostorGridSize
	}
	if grid < MinImpostorGridSize || grid > MaxImpostorGridSize {
		return fmt.Errorf("%w: grid size %d out of range [%d, %d]", ErrInvalidImpostor, grid, MinImpostorGridSize, MaxImpostorGridSize)
	}
	cell := o.CellSize
	if cell == 0 {
		cell = DefaultImpostorCellSize
	}
	if cell < MinImpostorCellSize || cell > MaxImpostorCellSize {
		return fmt.Errorf("%w: cell size %d out of range [%d, %d]", ErrInvalidImpostor, cell, MinImpostorCellSize, MaxImpostorCellSize)
	}
	if grid*cell > MaxImpostorAtlasDim {
		return fmt.Errorf("%w: atlas dimension %d exceeds cap %d", ErrInvalidImpostor, grid*cell, MaxImpostorAtlasDim)
	}
	if !finite(o.PaddingRatio) || o.PaddingRatio < 0 || o.PaddingRatio > 0.25 {
		return fmt.Errorf("%w: padding ratio %v must be finite in [0, 0.25]", ErrInvalidImpostor, o.PaddingRatio)
	}
	return nil
}

func (o ImpostorBakeOptions) normalized() (gridSize, cellSize, dilation int, pad float32) {
	gridSize = o.GridSize
	if gridSize == 0 {
		gridSize = DefaultImpostorGridSize
	}
	cellSize = o.CellSize
	if cellSize == 0 {
		cellSize = DefaultImpostorCellSize
	}
	dilation = o.DilationPixels
	if dilation == 0 {
		dilation = DefaultImpostorDilationPixels
	} else if dilation < 0 {
		dilation = 0
	}
	if maxDil := cellSize / 2; dilation > maxDil {
		dilation = maxDil
	}
	pad = o.PaddingRatio
	return gridSize, cellSize, dilation, pad
}

// ImpostorBakePart describes one submesh and its PBR material properties for [BakeImpostor].
type ImpostorBakePart struct {
	// Mesh is the source triangle-list geometry (required).
	Mesh Mesh
	// Transform maps Mesh vertices into the impostor's shared object space; a zero matrix defaults to identity.
	Transform math3d.Mat4
	// BaseColor is the linear RGBA base color factor; all-zero defaults to opaque white {1, 1, 1, 1}.
	BaseColor [4]float32
	// AlbedoTexture is an optional sRGB RGBA base color texture sampled with Mesh.UVs.
	AlbedoTexture image.Image
	// NormalTexture is an optional linear tangent-space normal map sampled with Mesh.UVs.
	NormalTexture image.Image
	// NormalScale scales XY of NormalTexture; zero defaults to 1.0.
	NormalScale float32
	// Roughness is the perceptual roughness factor in [0, 1].
	Roughness float32
	// Metallic is the metallic factor in [0, 1].
	Metallic float32
	// MaterialTexture is an optional glTF linear metallic-roughness texture (G = roughness, B = metallic).
	MaterialTexture image.Image
	// OcclusionTexture is an optional linear ambient occlusion texture (R = occlusion).
	OcclusionTexture image.Image
	// OcclusionStrength blends OcclusionTexture in [0, 1]; zero defaults to 1.0 when OcclusionTexture is set.
	OcclusionStrength float32
	// AlphaMode selects [AlphaOpaque], [AlphaMask], or [AlphaBlend].
	AlphaMode AlphaMode
	// AlphaCutoff is the discard threshold for [AlphaMask]; zero defaults to 0.5.
	AlphaCutoff float32
	// DoubleSided disables back-face culling during orthographic baking and flips back-face normals toward the camera.
	DoubleSided bool
}

// DefaultImpostorBakePart returns an [ImpostorBakePart] for mesh with opaque white albedo, roughness 0.8, metallic 0, normal scale 1, and identity transform.
func DefaultImpostorBakePart(mesh Mesh) ImpostorBakePart {
	return ImpostorBakePart{
		Mesh:              mesh,
		Transform:         math3d.Mat4Identity(),
		BaseColor:         [4]float32{1, 1, 1, 1},
		NormalScale:       1,
		Roughness:         0.8,
		Metallic:          0,
		OcclusionStrength: 1,
		AlphaMode:         AlphaOpaque,
		AlphaCutoff:       0.5,
	}
}

// ImpostorAtlas holds the baked octahedral impostor texture maps and object-space bounding sphere metadata.
type ImpostorAtlas struct {
	// Mode is the octahedral projection topology used to bake this atlas.
	Mode ImpostorMode
	// GridSize is the NxN view count per axis.
	GridSize int
	// CellSize is the pixel size of each view cell.
	CellSize int
	// BoundsCenter is the object-space center of the capture bounding sphere.
	BoundsCenter math3d.Vec3
	// BoundsRadius is the object-space capture sphere radius (exact orthographic half-extent).
	BoundsRadius float32
	// Albedo stores packed sRGB RGBA8 color + alpha coverage (with RGB dilated along transparent edges).
	Albedo *image.NRGBA
	// NormalDepth stores packed linear RGBA8 object-space unit normals (RGB = n*0.5+0.5) and normalized linear orthographic depth (A in [0, 1], 0 = front, 1 = back).
	NormalDepth *image.NRGBA
	// Material stores packed linear RGBA8 PBR channels (R = roughness, G = metallic, B = ambient occlusion, A = 255).
	Material *image.NRGBA
}

// AtlasSize returns the baked square atlas width and height in pixels (GridSize * CellSize), or 0 for a nil atlas.
func (a *ImpostorAtlas) AtlasSize() int {
	if a == nil {
		return 0
	}
	return a.GridSize * a.CellSize
}

// Validate checks that a holds valid dimensions, finite bounds, and matching atlas images. Errors wrap [ErrInvalidImpostor].
func (a *ImpostorAtlas) Validate() error {
	if a == nil {
		return fmt.Errorf("%w: nil atlas", ErrInvalidImpostor)
	}
	if !validImpostorMode(a.Mode) {
		return fmt.Errorf("%w: unknown mode %d", ErrInvalidImpostor, a.Mode)
	}
	if a.GridSize < MinImpostorGridSize || a.GridSize > MaxImpostorGridSize {
		return fmt.Errorf("%w: grid size %d out of range [%d, %d]", ErrInvalidImpostor, a.GridSize, MinImpostorGridSize, MaxImpostorGridSize)
	}
	if a.CellSize < MinImpostorCellSize || a.CellSize > MaxImpostorCellSize {
		return fmt.Errorf("%w: cell size %d out of range [%d, %d]", ErrInvalidImpostor, a.CellSize, MinImpostorCellSize, MaxImpostorCellSize)
	}
	dim := a.GridSize * a.CellSize
	if dim > MaxImpostorAtlasDim {
		return fmt.Errorf("%w: atlas dimension %d exceeds cap %d", ErrInvalidImpostor, dim, MaxImpostorAtlasDim)
	}
	if !finite3(a.BoundsCenter) || !finite(a.BoundsRadius) || a.BoundsRadius <= 0 {
		return fmt.Errorf("%w: invalid bounding sphere center=%v radius=%v", ErrInvalidImpostor, a.BoundsCenter, a.BoundsRadius)
	}
	checkImg := func(name string, img *image.NRGBA) error {
		if img == nil {
			return fmt.Errorf("%w: missing %s image", ErrInvalidImpostor, name)
		}
		b := img.Bounds()
		if b.Dx() != dim || b.Dy() != dim {
			return fmt.Errorf("%w: %s image size %dx%d does not match %dx%d", ErrInvalidImpostor, name, b.Dx(), b.Dy(), dim, dim)
		}
		return nil
	}
	if err := checkImg("albedo", a.Albedo); err != nil {
		return err
	}
	if err := checkImg("normal_depth", a.NormalDepth); err != nil {
		return err
	}
	if a.Material != nil {
		if err := checkImg("material", a.Material); err != nil {
			return err
		}
	}
	return nil
}

// BakeImpostorMesh bakes a single [Mesh] with default diffuse-white material settings into an octahedral [ImpostorAtlas].
func BakeImpostorMesh(mesh Mesh, opts ImpostorBakeOptions) (*ImpostorAtlas, error) {
	return BakeImpostor([]ImpostorBakePart{DefaultImpostorBakePart(mesh)}, opts)
}

type bakeNRGBA struct {
	pix    []uint8
	stride int
	w, h   int
}

func extractBakeNRGBA(img image.Image) *bakeNRGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if src, ok := img.(*image.NRGBA); ok && b.Min.X == 0 && b.Min.Y == 0 {
		return &bakeNRGBA{pix: src.Pix, stride: src.Stride, w: w, h: h}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return &bakeNRGBA{pix: dst.Pix, stride: dst.Stride, w: w, h: h}
}

func (t *bakeNRGBA) sampleBilinear(u, v float32, srgb bool) [4]float32 {
	// Repeat wrap matching default glTF texture sampling.
	u = u - float32(math.Floor(float64(u)))
	v = v - float32(math.Floor(float64(v)))
	fx := u*float32(t.w) - 0.5
	fy := v*float32(t.h) - 0.5
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	x0 = ((x0 % t.w) + t.w) % t.w
	y0 = ((y0 % t.h) + t.h) % t.h
	x1 := (x0 + 1) % t.w
	y1 := (y0 + 1) % t.h

	c00 := t.texel(x0, y0, srgb)
	c10 := t.texel(x1, y0, srgb)
	c01 := t.texel(x0, y1, srgb)
	c11 := t.texel(x1, y1, srgb)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty
	return [4]float32{
		c00[0]*w00 + c10[0]*w10 + c01[0]*w01 + c11[0]*w11,
		c00[1]*w00 + c10[1]*w10 + c01[1]*w01 + c11[1]*w11,
		c00[2]*w00 + c10[2]*w10 + c01[2]*w01 + c11[2]*w11,
		c00[3]*w00 + c10[3]*w10 + c01[3]*w01 + c11[3]*w11,
	}
}

func (t *bakeNRGBA) texel(x, y int, srgb bool) [4]float32 {
	off := y*t.stride + x*4
	r := float32(t.pix[off]) * (1.0 / 255.0)
	g := float32(t.pix[off+1]) * (1.0 / 255.0)
	b := float32(t.pix[off+2]) * (1.0 / 255.0)
	a := float32(t.pix[off+3]) * (1.0 / 255.0)
	if srgb {
		r = srgbToLinear32(r)
		g = srgbToLinear32(g)
		b = srgbToLinear32(b)
	}
	return [4]float32{r, g, b, a}
}

func srgbToLinear32(c float32) float32 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.04045 {
		return c / 12.92
	}
	return float32(math.Pow(float64((c+0.055)/1.055), 2.4))
}

func impostorLinearToSRGBByte(c float32) uint8 {
	if !finite(c) || c <= 0 {
		return 0
	}
	if c >= 1 {
		return 255
	}
	var s float64
	if c <= 0.0031308 {
		s = float64(c) * 12.92
	} else {
		s = 1.055*math.Pow(float64(c), 1.0/2.4) - 0.055
	}
	v := math.Round(s * 255.0)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func linearToUnormByte(c float32) uint8 {
	if !finite(c) || c <= 0 {
		return 0
	}
	if c >= 1 {
		return 255
	}
	v := math.Round(float64(c) * 255.0)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

type bakeTri struct {
	p          [3]math3d.Vec3
	n          [3]math3d.Vec3
	uv         [3]math3d.Vec2
	col        [3][4]float32
	tangent    math3d.Vec3
	bitangent  math3d.Vec3
	hasTangent bool
	partIdx    int
}

type preparedBakePart struct {
	baseColor         [4]float32
	albedoTex         *bakeNRGBA
	normalTex         *bakeNRGBA
	normalScale       float32
	roughness         float32
	metallic          float32
	matTex            *bakeNRGBA
	occTex            *bakeNRGBA
	occlusionStrength float32
	alphaMode         AlphaMode
	alphaCutoff       float32
	doubleSided       bool
	mirrored          bool
}

func normalTransformMat3(m math3d.Mat4) (nm [9]float32, mirrored bool) {
	// Cofactor matrix of upper-left 3x3 (column-major Mat4): preserves normals under non-uniform scale.
	m00, m10, m20 := m[0], m[1], m[2]
	m01, m11, m21 := m[4], m[5], m[6]
	m02, m12, m22 := m[8], m[9], m[10]

	c00 := m11*m22 - m12*m21
	c10 := -(m01*m22 - m02*m21)
	c20 := m01*m12 - m02*m11

	c01 := -(m10*m22 - m12*m20)
	c11 := m00*m22 - m02*m20
	c21 := -(m00*m12 - m02*m10)

	c02 := m10*m21 - m11*m20
	c12 := -(m00*m21 - m01*m20)
	c22 := m00*m11 - m01*m10

	det := m00*c00 + m10*c10 + m20*c20
	if det < 0 {
		return [9]float32{-c00, -c10, -c20, -c01, -c11, -c21, -c02, -c12, -c22}, true
	}
	return [9]float32{c00, c10, c20, c01, c11, c21, c02, c12, c22}, false
}

func transformNormal3(nm [9]float32, n math3d.Vec3) math3d.Vec3 {
	v := math3d.Vec3{
		X: nm[0]*n.X + nm[3]*n.Y + nm[6]*n.Z,
		Y: nm[1]*n.X + nm[4]*n.Y + nm[7]*n.Z,
		Z: nm[2]*n.X + nm[5]*n.Y + nm[8]*n.Z,
	}
	if u, ok := unitVec(v); ok {
		return u
	}
	return math3d.Vec3Up()
}

// BakeImpostor renders parts from GridSize x GridSize orthographic octahedral directions
// in pure Go into tightly fitted albedo+alpha, object-space normal+depth, and metallic/roughness/AO
// atlas maps with per-cell alpha-edge dilation.
func BakeImpostor(parts []ImpostorBakePart, opts ImpostorBakeOptions) (*ImpostorAtlas, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: at least one mesh part is required", ErrInvalidImpostor)
	}

	gridSize, cellSize, dilation, padRatio := opts.normalized()
	prepared := make([]preparedBakePart, len(parts))
	var tris []bakeTri
	aabb := math3d.AABBEmpty()

	for pi := range parts {
		p := &parts[pi]
		if err := p.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("%w: part %d: %v", ErrInvalidImpostor, pi, err)
		}
		if !validAlphaMode(p.AlphaMode) {
			return nil, fmt.Errorf("%w: part %d invalid alpha mode %d", ErrInvalidImpostor, pi, p.AlphaMode)
		}
		for ci, c := range p.BaseColor {
			if !finite(c) || c < 0 || c > 1 {
				return nil, fmt.Errorf("%w: part %d BaseColor[%d] = %v out of [0, 1]", ErrInvalidImpostor, pi, ci, c)
			}
		}
		if !finite(p.Roughness) || p.Roughness < 0 || p.Roughness > 1 {
			return nil, fmt.Errorf("%w: part %d Roughness = %v out of [0, 1]", ErrInvalidImpostor, pi, p.Roughness)
		}
		if !finite(p.Metallic) || p.Metallic < 0 || p.Metallic > 1 {
			return nil, fmt.Errorf("%w: part %d Metallic = %v out of [0, 1]", ErrInvalidImpostor, pi, p.Metallic)
		}
		if !finite(p.NormalScale) {
			return nil, fmt.Errorf("%w: part %d NormalScale = %v must be finite", ErrInvalidImpostor, pi, p.NormalScale)
		}
		if !finite(p.OcclusionStrength) || p.OcclusionStrength < 0 || p.OcclusionStrength > 1 {
			return nil, fmt.Errorf("%w: part %d OcclusionStrength = %v out of [0, 1]", ErrInvalidImpostor, pi, p.OcclusionStrength)
		}
		if !finite(p.AlphaCutoff) || p.AlphaCutoff < 0 || p.AlphaCutoff > 1 {
			return nil, fmt.Errorf("%w: part %d AlphaCutoff = %v out of [0, 1]", ErrInvalidImpostor, pi, p.AlphaCutoff)
		}

		xf := p.Transform
		if xf == (math3d.Mat4{}) {
			xf = math3d.Mat4Identity()
		}
		for _, v := range xf {
			if !finite(v) {
				return nil, fmt.Errorf("%w: part %d transform contains non-finite value", ErrInvalidImpostor, pi)
			}
		}

		bc := p.BaseColor
		if bc == [4]float32{} {
			bc = [4]float32{1, 1, 1, 1}
		}
		nScale := p.NormalScale
		if nScale == 0 {
			nScale = 1
		}
		occStrength := p.OcclusionStrength
		if occStrength == 0 && p.OcclusionTexture != nil {
			occStrength = 1
		}
		cutoff := p.AlphaCutoff
		if cutoff == 0 && p.AlphaMode == AlphaMask {
			cutoff = 0.5
		}

		nMat, mirrored := normalTransformMat3(xf)
		pp := preparedBakePart{
			baseColor:         bc,
			albedoTex:         extractBakeNRGBA(p.AlbedoTexture),
			normalTex:         extractBakeNRGBA(p.NormalTexture),
			normalScale:       nScale,
			roughness:         clamp01(p.Roughness),
			metallic:          clamp01(p.Metallic),
			matTex:            extractBakeNRGBA(p.MaterialTexture),
			occTex:            extractBakeNRGBA(p.OcclusionTexture),
			occlusionStrength: occStrength,
			alphaMode:         p.AlphaMode,
			alphaCutoff:       cutoff,
			doubleSided:       p.DoubleSided,
			mirrored:          mirrored,
		}
		prepared[pi] = pp

		m := p.Mesh
		hasNormals := len(m.Normals) == len(m.Positions)
		hasUVs := len(m.UVs) == len(m.Positions)
		hasLinColors := len(m.LinearColors) == len(m.Positions)
		hasColors := len(m.Colors) == len(m.Positions)

		vertColor := func(idx uint32) [4]float32 {
			if hasLinColors {
				c := m.LinearColors[idx]
				return [4]float32{clamp01(c.X), clamp01(c.Y), clamp01(c.Z), clamp01(c.W)}
			}
			if hasColors {
				c := uint32(m.Colors[idx])
				return [4]float32{
					srgbToLinear32(float32((c>>24)&0xff) * (1.0 / 255.0)),
					srgbToLinear32(float32((c>>16)&0xff) * (1.0 / 255.0)),
					srgbToLinear32(float32((c>>8)&0xff) * (1.0 / 255.0)),
					float32(c&0xff) * (1.0 / 255.0),
				}
			}
			return [4]float32{1, 1, 1, 1}
		}

		triCount := len(m.Positions) / 3
		if len(m.Indices) > 0 {
			triCount = len(m.Indices) / 3
		}
		for ti := range triCount {
			var i0, i1, i2 uint32
			if len(m.Indices) > 0 {
				i0, i1, i2 = m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
			} else {
				i0, i1, i2 = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
			}
			p0 := xf.TransformPoint(m.Positions[i0])
			p1 := xf.TransformPoint(m.Positions[i1])
			p2 := xf.TransformPoint(m.Positions[i2])
			if !finite3(p0) || !finite3(p1) || !finite3(p2) {
				return nil, fmt.Errorf("%w: part %d triangle %d overflows float32 after transform", ErrInvalidImpostor, pi, ti)
			}
			aabb = aabb.ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2)

			faceN, okFace := unitVec(p1.Sub(p0).Cross(p2.Sub(p0)))
			if !okFace {
				faceN = math3d.Vec3Up()
			} else if mirrored {
				faceN = faceN.Neg()
			}
			var n0, n1, n2 math3d.Vec3
			if hasNormals {
				n0 = transformNormal3(nMat, m.Normals[i0])
				n1 = transformNormal3(nMat, m.Normals[i1])
				n2 = transformNormal3(nMat, m.Normals[i2])
			} else {
				n0, n1, n2 = faceN, faceN, faceN
			}

			var uv0, uv1, uv2 math3d.Vec2
			if hasUVs {
				uv0, uv1, uv2 = m.UVs[i0], m.UVs[i1], m.UVs[i2]
			}

			bt := bakeTri{
				p:       [3]math3d.Vec3{p0, p1, p2},
				n:       [3]math3d.Vec3{n0, n1, n2},
				uv:      [3]math3d.Vec2{uv0, uv1, uv2},
				col:     [3][4]float32{vertColor(i0), vertColor(i1), vertColor(i2)},
				partIdx: pi,
			}
			if pp.normalTex != nil && hasUVs {
				dp1 := p1.Sub(p0)
				dp2 := p2.Sub(p0)
				du1 := uv1.X - uv0.X
				dv1 := uv1.Y - uv0.Y
				du2 := uv2.X - uv0.X
				dv2 := uv2.Y - uv0.Y
				det := du1*dv2 - du2*dv1
				if abs32(det) > 1e-8 {
					invDet := 1 / det
					tVec := dp1.Scale(dv2 * invDet).Sub(dp2.Scale(dv1 * invDet))
					// Negate dP/dv to match glTF 2.0 / render3d tangent space (+Y green points along -V).
					bVec := dp1.Scale(du2 * invDet).Sub(dp2.Scale(du1 * invDet))
					if tu, okT := unitVec(tVec); okT {
						if bu, okB := unitVec(bVec); okB {
							bt.tangent = tu
							bt.bitangent = bu
							bt.hasTangent = true
						}
					}
				}
			}
			tris = append(tris, bt)
		}
	}

	if aabb.Empty() || len(tris) == 0 {
		return nil, fmt.Errorf("%w: mesh has no valid geometry", ErrInvalidImpostor)
	}

	center := aabb.Center()
	if !finite3(center) {
		return nil, fmt.Errorf("%w: transformed bounds center is not finite", ErrInvalidImpostor)
	}
	var maxDistSq float32
	for i := range tris {
		for k := range 3 {
			d2 := tris[i].p[k].Sub(center).LenSq()
			if !finite(d2) {
				return nil, fmt.Errorf("%w: transformed bounding radius overflows float32", ErrInvalidImpostor)
			}
			if d2 > maxDistSq {
				maxDistSq = d2
			}
		}
	}
	radius := float32(math.Sqrt(float64(maxDistSq)))
	if !finite(radius) {
		return nil, fmt.Errorf("%w: transformed bounding radius is not finite", ErrInvalidImpostor)
	}
	if !(radius > 1e-4) {
		radius = 1e-4
	}
	// Apply 1-texel border safety margin plus caller PaddingRatio so silhouette vertices stay inside the cell.
	texelMargin := 1.0 + 1.0/float32(cellSize)
	radius *= texelMargin * (1 + padRatio)
	if !finite(radius) || radius <= 0 {
		return nil, fmt.Errorf("%w: padded bounding radius is not finite", ErrInvalidImpostor)
	}
	invRadius := 1 / radius

	dim := gridSize * cellSize
	albedoImg := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	normalDepthImg := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	materialImg := image.NewNRGBA(image.Rect(0, 0, dim, dim))

	// Initialize neutral background values for normal+depth and material atlases.
	for i := 0; i < len(normalDepthImg.Pix); i += 4 {
		normalDepthImg.Pix[i] = 128
		normalDepthImg.Pix[i+1] = 255
		normalDepthImg.Pix[i+2] = 128
		normalDepthImg.Pix[i+3] = 255 // far depth (1.0)
		materialImg.Pix[i] = 204      // roughness ~0.8
		materialImg.Pix[i+1] = 0      // metallic 0
		materialImg.Pix[i+2] = 255    // AO 1.0
		materialImg.Pix[i+3] = 255
	}

	cellPixels := cellSize * cellSize
	zBuf := make([]float32, cellPixels)
	filled := make([]bool, cellPixels)
	nextFilled := make([]bool, cellPixels)
	fCell := float32(cellSize)
	maxGridIdx := float32(gridSize - 1)

	for row := range gridSize {
		for col := range gridSize {
			uv := math3d.Vec2{
				X: float32(col) / maxGridIdx,
				Y: float32(row) / maxGridIdx,
			}
			viewDir := OctahedralDecode(uv, opts.Mode)
			right, up, _ := OctahedralViewBasis(viewDir)

			for i := range zBuf {
				zBuf[i] = 2.0
				filled[i] = false
			}

			cellX0 := col * cellSize
			cellY0 := row * cellSize

			for ti := range tris {
				tri := &tris[ti]
				pp := &prepared[tri.partIdx]

				var sx, sy, sz [3]float32
				for k := range 3 {
					q := tri.p[k].Sub(center).Scale(invRadius)
					sx[k] = (0.5 + 0.5*q.Dot(right)) * fCell
					sy[k] = (0.5 - 0.5*q.Dot(up)) * fCell
					sz[k] = 0.5 - 0.5*q.Dot(viewDir)
				}

				// In image space (Y down), unmirrored CCW front-facing triangles have negative signed area;
				// a mirrored transform (det < 0) reverses projected winding, so flip the front/back test.
				area := edge2D(sx[0], sy[0], sx[1], sy[1], sx[2], sy[2])
				if abs32(area) < 1e-6 {
					continue
				}
				backFacing := (area > 0) != pp.mirrored
				if backFacing && !pp.doubleSided {
					continue
				}
				invArea := 1 / area

				minX := int(math.Floor(float64(min(sx[0], min(sx[1], sx[2])))))
				maxX := int(math.Ceil(float64(max(sx[0], max(sx[1], sx[2])))))
				minY := int(math.Floor(float64(min(sy[0], min(sy[1], sy[2])))))
				maxY := int(math.Ceil(float64(max(sy[0], max(sy[1], sy[2])))))
				if minX < 0 {
					minX = 0
				}
				if minY < 0 {
					minY = 0
				}
				if maxX >= cellSize {
					maxX = cellSize - 1
				}
				if maxY >= cellSize {
					maxY = cellSize - 1
				}
				if minX > maxX || minY > maxY {
					continue
				}

				for py := minY; py <= maxY; py++ {
					cy := float32(py) + 0.5
					rowBase := py * cellSize
					for px := minX; px <= maxX; px++ {
						cx := float32(px) + 0.5
						w0 := edge2D(sx[1], sy[1], sx[2], sy[2], cx, cy) * invArea
						w1 := edge2D(sx[2], sy[2], sx[0], sy[0], cx, cy) * invArea
						w2 := edge2D(sx[0], sy[0], sx[1], sy[1], cx, cy) * invArea
						if w0 < -1e-5 || w1 < -1e-5 || w2 < -1e-5 {
							continue
						}

						z := clamp01(w0*sz[0] + w1*sz[1] + w2*sz[2])
						cellIdx := rowBase + px
						if z >= zBuf[cellIdx] {
							continue
						}

						u := w0*tri.uv[0].X + w1*tri.uv[1].X + w2*tri.uv[2].X
						v := w0*tri.uv[0].Y + w1*tri.uv[1].Y + w2*tri.uv[2].Y

						// Base color * vertex color * optional albedo texture.
						ar := pp.baseColor[0] * (w0*tri.col[0][0] + w1*tri.col[1][0] + w2*tri.col[2][0])
						ag := pp.baseColor[1] * (w0*tri.col[0][1] + w1*tri.col[1][1] + w2*tri.col[2][1])
						ab := pp.baseColor[2] * (w0*tri.col[0][2] + w1*tri.col[1][2] + w2*tri.col[2][2])
						aa := pp.baseColor[3] * (w0*tri.col[0][3] + w1*tri.col[1][3] + w2*tri.col[2][3])
						if pp.albedoTex != nil {
							s := pp.albedoTex.sampleBilinear(u, v, true)
							ar *= s[0]
							ag *= s[1]
							ab *= s[2]
							aa *= s[3]
						}
						switch pp.alphaMode {
						case AlphaOpaque:
							aa = 1
						case AlphaMask:
							if aa < pp.alphaCutoff {
								continue
							}
							aa = 1
						case AlphaBlend:
							if aa <= 1.0/255.0 {
								continue
							}
						}

						// Interpolate object-space normal and apply optional tangent-space normal map.
						n := math3d.Vec3{
							X: w0*tri.n[0].X + w1*tri.n[1].X + w2*tri.n[2].X,
							Y: w0*tri.n[0].Y + w1*tri.n[1].Y + w2*tri.n[2].Y,
							Z: w0*tri.n[0].Z + w1*tri.n[1].Z + w2*tri.n[2].Z,
						}
						if nu, ok := unitVec(n); ok {
							n = nu
						} else {
							n = viewDir
						}
						if backFacing {
							n = n.Neg()
						}
						if pp.normalTex != nil && tri.hasTangent {
							ns := pp.normalTex.sampleBilinear(u, v, false)
							tx := (ns[0]*2 - 1) * pp.normalScale
							ty := (ns[1]*2 - 1) * pp.normalScale
							tz := ns[2]*2 - 1
							// Orthonormalize T against N.
							tOrtho := tri.tangent.Sub(n.Scale(tri.tangent.Dot(n)))
							if tu, okT := unitVec(tOrtho); okT {
								bu := n.Cross(tu)
								if bu.Dot(tri.bitangent) < 0 {
									bu = bu.Neg()
								}
								perturbed := tu.Scale(tx).Add(bu.Scale(ty)).Add(n.Scale(tz))
								if pu, okP := unitVec(perturbed); okP {
									n = pu
								}
							}
						}

						rough := pp.roughness
						metal := pp.metallic
						if pp.matTex != nil {
							ms := pp.matTex.sampleBilinear(u, v, false)
							rough *= ms[1] // G = roughness (glTF 2.0)
							metal *= ms[2] // B = metallic (glTF 2.0)
						}
						rough = math3d.Clamp(rough, minPBRRoughness, 1)
						metal = clamp01(metal)

						ao := float32(1)
						if pp.occTex != nil && pp.occlusionStrength > 0 {
							os := pp.occTex.sampleBilinear(u, v, false)
							ao = 1 + pp.occlusionStrength*(os[0]-1)
						}
						ao = clamp01(ao)

						zBuf[cellIdx] = z
						filled[cellIdx] = true

						ax := cellX0 + px
						ay := cellY0 + py
						off := albedoImg.PixOffset(ax, ay)
						albedoImg.Pix[off] = impostorLinearToSRGBByte(ar)
						albedoImg.Pix[off+1] = impostorLinearToSRGBByte(ag)
						albedoImg.Pix[off+2] = impostorLinearToSRGBByte(ab)
						albedoImg.Pix[off+3] = linearToUnormByte(aa)

						normalDepthImg.Pix[off] = linearToUnormByte(n.X*0.5 + 0.5)
						normalDepthImg.Pix[off+1] = linearToUnormByte(n.Y*0.5 + 0.5)
						normalDepthImg.Pix[off+2] = linearToUnormByte(n.Z*0.5 + 0.5)
						normalDepthImg.Pix[off+3] = linearToUnormByte(z)

						materialImg.Pix[off] = linearToUnormByte(rough)
						materialImg.Pix[off+1] = linearToUnormByte(metal)
						materialImg.Pix[off+2] = linearToUnormByte(ao)
						materialImg.Pix[off+3] = 255
					}
				}
			}

			if dilation > 0 {
				dilateImpostorCell(albedoImg, normalDepthImg, materialImg, cellX0, cellY0, cellSize, dilation, filled, nextFilled)
			}
		}
	}

	return &ImpostorAtlas{
		Mode:         opts.Mode,
		GridSize:     gridSize,
		CellSize:     cellSize,
		BoundsCenter: center,
		BoundsRadius: radius,
		Albedo:       albedoImg,
		NormalDepth:  normalDepthImg,
		Material:     materialImg,
	}, nil
}

func edge2D(ax, ay, bx, by, px, py float32) float32 {
	return (bx-ax)*(py-ay) - (by-ay)*(px-ax)
}

// dilateImpostorCell bleeds RGB albedo (preserving A=0), object-space normals, orthographic depth,
// and material channels into empty silhouette-adjacent pixels within one cell so bilinear filtering
// and depth-parallax UV offsets never sample dark fringes or cross cell boundaries.
func dilateImpostorCell(albedo, normalDepth, material *image.NRGBA, cellX0, cellY0, cellSize, iterations int, filled, nextFilled []bool) {
	for range iterations {
		copy(nextFilled, filled)
		changed := false
		for py := range cellSize {
			rowBase := py * cellSize
			for px := range cellSize {
				idx := rowBase + px
				if filled[idx] {
					continue
				}
				var sumR, sumG, sumB float32
				var sumNX, sumNY, sumNZ, sumDepth float32
				var sumRough, sumMetal, sumAO float32
				var count float32

				for dy := -1; dy <= 1; dy++ {
					ny := py + dy
					if ny < 0 || ny >= cellSize {
						continue
					}
					nRowBase := ny * cellSize
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx := px + dx
						if nx < 0 || nx >= cellSize {
							continue
						}
						if !filled[nRowBase+nx] {
							continue
						}
						nOff := albedo.PixOffset(cellX0+nx, cellY0+ny)
						sumR += float32(albedo.Pix[nOff])
						sumG += float32(albedo.Pix[nOff+1])
						sumB += float32(albedo.Pix[nOff+2])

						sumNX += float32(normalDepth.Pix[nOff])*(2.0/255.0) - 1.0
						sumNY += float32(normalDepth.Pix[nOff+1])*(2.0/255.0) - 1.0
						sumNZ += float32(normalDepth.Pix[nOff+2])*(2.0/255.0) - 1.0
						sumDepth += float32(normalDepth.Pix[nOff+3])

						sumRough += float32(material.Pix[nOff])
						sumMetal += float32(material.Pix[nOff+1])
						sumAO += float32(material.Pix[nOff+2])
						count++
					}
				}
				if count == 0 {
					continue
				}
				inv := 1 / count
				off := albedo.PixOffset(cellX0+px, cellY0+py)
				albedo.Pix[off] = uint8(math.Round(float64(sumR * inv)))
				albedo.Pix[off+1] = uint8(math.Round(float64(sumG * inv)))
				albedo.Pix[off+2] = uint8(math.Round(float64(sumB * inv)))
				albedo.Pix[off+3] = 0 // Preserve transparent silhouette alpha.

				n, ok := unitVec(math3d.Vec3{X: sumNX, Y: sumNY, Z: sumNZ})
				if !ok {
					n = math3d.Vec3Up()
				}
				normalDepth.Pix[off] = linearToUnormByte(n.X*0.5 + 0.5)
				normalDepth.Pix[off+1] = linearToUnormByte(n.Y*0.5 + 0.5)
				normalDepth.Pix[off+2] = linearToUnormByte(n.Z*0.5 + 0.5)
				normalDepth.Pix[off+3] = uint8(math.Round(float64(sumDepth * inv)))

				material.Pix[off] = uint8(math.Round(float64(sumRough * inv)))
				material.Pix[off+1] = uint8(math.Round(float64(sumMetal * inv)))
				material.Pix[off+2] = uint8(math.Round(float64(sumAO * inv)))
				material.Pix[off+3] = 255

				nextFilled[idx] = true
				changed = true
			}
		}
		if !changed {
			break
		}
		copy(filled, nextFilled)
	}
}
