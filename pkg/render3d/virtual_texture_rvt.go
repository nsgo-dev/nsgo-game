package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Bind group slot, uniform byte size, and defaults for Runtime Virtual
// Texturing ([RuntimeVirtualTexture], [SampleRVTWGSL], and [NewRVTSamplePipeline]).
const (
	// RVTGroup is the bind group slot reserved for [RuntimeVirtualTexture]
	// alongside [CameraGroup] (group 0) and [LightGroup] (group 1), matching
	// [TerrainMaterialGroup] (group 2).
	RVTGroup = TerrainMaterialGroup

	// RVTUniformSize is the byte size of RVTUniforms declared by [RVTBindingsWGSL]:
	// model (64) + normal_matrix (64) + world_bounds (16) + vt_size (16)
	// + atlas_params (16) + mip_params (16) = 192 bytes.
	RVTUniformSize = 192

	// DefaultRVTMaxBakesPerFrame is the default per-frame RVT page bake budget.
	DefaultRVTMaxBakesPerFrame = 4

	rvtDefaultUniformSlots uint32 = 16
)

// ErrInvalidRVT is wrapped by validation and configuration errors returned by
// [RVTDecal], [RuntimeVirtualTextureOptions], [RuntimeVirtualTexture], and
// [NewRVTSamplePipeline].
var ErrInvalidRVT = errors.New("render3d: invalid runtime virtual texture")

// RVTDecal describes a world-space projected decal baked on demand into
// overlapping [RuntimeVirtualTexture] pages.
type RVTDecal struct {
	// Center is the world-space (X, Z) center of the decal.
	Center math3d.Vec2
	// HalfExtents sets the local (halfWidth, halfDepth) in world units along the
	// decal's local X and Z axes. Both components must be finite and > 0.
	HalfExtents math3d.Vec2
	// RotationY rotates the decal counter-clockwise around the world +Y axis in radians.
	RotationY float32
	// Color is the linear RGB base-color tint in [0, 1]^3 multiplied with
	// AlbedoImage when set. A zero value tints black; use [DefaultRVTDecal] or
	// [3]float32{1, 1, 1} for untinted textured decals.
	Color [3]float32
	// Opacity scales decal alpha blending in [0, 1].
	Opacity float32
	// AlbedoImage is an optional sRGB RGBA texture mapped across the decal's local
	// [-HalfExtents, +HalfExtents] footprint. Its alpha multiplies Opacity.
	AlbedoImage image.Image
	// NormalImage is an optional linear tangent-space normal map blended onto the terrain normal.
	NormalImage image.Image
	// NormalStrength scales normal blending in [0, 1] (0 defaults to 1 when NormalImage is set).
	NormalStrength float32
	// Roughness overrides/blends surface roughness in [0, 1] when OverrideRoughness is true.
	Roughness         float32
	OverrideRoughness bool
	// Metallic overrides/blends surface metallic in [0, 1] when OverrideMetallic is true.
	Metallic         float32
	OverrideMetallic bool
	// EdgeFade softens the outer border of the decal in local [0, 0.5] UV margin (0 = crisp edges).
	EdgeFade float32
	// SortOrder orders overlapping decals (ascending; ties preserve insertion order).
	SortOrder int32
}

// DefaultRVTDecal returns an [RVTDecal] initialized with unit half-extents
// (1, 1), untinted white linear Color ([1, 1, 1]), and full Opacity (1.0).
func DefaultRVTDecal() RVTDecal {
	return RVTDecal{
		HalfExtents: math3d.Vec2{X: 1, Y: 1},
		Color:       [3]float32{1, 1, 1},
		Opacity:     1,
	}
}

// Validate checks that every field of d is finite and within valid ranges.
// Every error wraps [ErrInvalidRVT].
func (d RVTDecal) Validate() error {
	if !finite(d.Center.X) || !finite(d.Center.Y) {
		return fmt.Errorf("%w: decal Center %v must be finite", ErrInvalidRVT, d.Center)
	}
	if !finite(d.HalfExtents.X) || !finite(d.HalfExtents.Y) || d.HalfExtents.X <= 0 || d.HalfExtents.Y <= 0 {
		return fmt.Errorf("%w: decal HalfExtents %v must be finite and > 0", ErrInvalidRVT, d.HalfExtents)
	}
	if !finite(d.RotationY) {
		return fmt.Errorf("%w: decal RotationY %v must be finite", ErrInvalidRVT, d.RotationY)
	}
	for i, c := range d.Color {
		if !finite(c) || c < 0 || c > 1 {
			return fmt.Errorf("%w: decal Color[%d] = %v must be finite in [0, 1]", ErrInvalidRVT, i, c)
		}
	}
	if !finite(d.Opacity) || d.Opacity < 0 || d.Opacity > 1 {
		return fmt.Errorf("%w: decal Opacity %v must be finite in [0, 1]", ErrInvalidRVT, d.Opacity)
	}
	if !finite(d.NormalStrength) || d.NormalStrength < 0 || d.NormalStrength > 1 {
		return fmt.Errorf("%w: decal NormalStrength %v must be finite in [0, 1]", ErrInvalidRVT, d.NormalStrength)
	}
	if d.OverrideRoughness && (!finite(d.Roughness) || d.Roughness < 0 || d.Roughness > 1) {
		return fmt.Errorf("%w: decal Roughness %v must be finite in [0, 1]", ErrInvalidRVT, d.Roughness)
	}
	if d.OverrideMetallic && (!finite(d.Metallic) || d.Metallic < 0 || d.Metallic > 1) {
		return fmt.Errorf("%w: decal Metallic %v must be finite in [0, 1]", ErrInvalidRVT, d.Metallic)
	}
	if !finite(d.EdgeFade) || d.EdgeFade < 0 || d.EdgeFade > 0.5 {
		return fmt.Errorf("%w: decal EdgeFade %v must be finite in [0, 0.5]", ErrInvalidRVT, d.EdgeFade)
	}
	if d.AlbedoImage != nil {
		b := d.AlbedoImage.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			return fmt.Errorf("%w: decal AlbedoImage has empty bounds %v", ErrInvalidRVT, b)
		}
	}
	if d.NormalImage != nil {
		b := d.NormalImage.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			return fmt.Errorf("%w: decal NormalImage has empty bounds %v", ErrInvalidRVT, b)
		}
	}
	return nil
}

// WorldBounds returns the conservative world-space XZ bounding rectangle
// (minX, minZ, maxX, maxZ) covering d after RotationY.
func (d RVTDecal) WorldBounds() (minX, minZ, maxX, maxZ float32) {
	c := float32(math.Abs(math.Cos(float64(d.RotationY))))
	s := float32(math.Abs(math.Sin(float64(d.RotationY))))
	ex := d.HalfExtents.X*c + d.HalfExtents.Y*s
	ez := d.HalfExtents.X*s + d.HalfExtents.Y*c
	return d.Center.X - ex, d.Center.Y - ez, d.Center.X + ex, d.Center.Y + ez
}

// RVTSurfaceSample holds the combined terrain + decal PBR surface properties
// evaluated at one world-space (X, Z) point.
type RVTSurfaceSample struct {
	// BaseColor is linear RGB albedo in [0, 1]^3.
	BaseColor math3d.Vec3
	// Normal is the unit world-space perturbed normal for flat upward terrain (+Y).
	Normal math3d.Vec3
	// TangentNormal is the unit tangent-space normal (+X/+U, -Z/-V, +Y/+N).
	TangentNormal math3d.Vec3
	// Roughness is perceptual roughness in [0.045, 1].
	Roughness float32
	// Metallic is metallic factor in [0, 1].
	Metallic float32
}

// RuntimeVirtualTextureOptions configures [NewRuntimeVirtualTexture].
type RuntimeVirtualTextureOptions struct {
	// Label prefixes GPU resource debug labels (defaults to "render3d.rvt").
	Label string
	// WorldMin and WorldMax define the world-space XZ footprint mapped to UV [0, 1]^2.
	WorldMin math3d.Vec2
	WorldMax math3d.Vec2
	// VirtualWidth and VirtualHeight set the virtual resolution at mip 0
	// (power-of-two multiples of TileSize; 0 defaults to 1024x1024).
	VirtualWidth  uint32
	VirtualHeight uint32
	// TileSize sets the usable tile resolution in texels (0 defaults to 128).
	TileSize uint32
	// BorderPixels sets the gutter border width on each tile edge (0 defaults to 2).
	BorderPixels  uint32
	DisableBorder bool
	// CacheCols and CacheRows set the physical cache slot grid (0 defaults to 8x8).
	CacheCols uint32
	CacheRows uint32
	// MaxBakesPerFrame sets the default page bake budget (<= 0 defaults to 4).
	MaxBakesPerFrame int
	// Material is the multi-layer [TerrainMaterial] baked into RVT pages.
	Material TerrainMaterial
	// Decals optionally supplies initial projected world-space decals.
	Decals []RVTDecal
	// Retained keeps CPU copies of GPU resources across device loss.
	Retained bool
}

// Validate checks opts and returns a normalized copy. Every error wraps [ErrInvalidRVT].
func (o RuntimeVirtualTextureOptions) Validate() (RuntimeVirtualTextureOptions, error) {
	out := o
	if out.Label == "" {
		out.Label = "render3d.rvt"
	}
	if !finite(out.WorldMin.X) || !finite(out.WorldMin.Y) || !finite(out.WorldMax.X) || !finite(out.WorldMax.Y) {
		return out, fmt.Errorf("%w: world bounds min=%v max=%v must be finite", ErrInvalidRVT, out.WorldMin, out.WorldMax)
	}
	if out.WorldMax.X <= out.WorldMin.X || out.WorldMax.Y <= out.WorldMin.Y {
		return out, fmt.Errorf("%w: WorldMax %v must be strictly greater than WorldMin %v", ErrInvalidRVT, out.WorldMax, out.WorldMin)
	}
	if out.TileSize == 0 {
		out.TileSize = DefaultVirtualTextureTileSize
	}
	if out.VirtualWidth == 0 {
		out.VirtualWidth = max(1024, out.TileSize)
	}
	if out.VirtualHeight == 0 {
		out.VirtualHeight = max(1024, out.TileSize)
	}
	if out.MaxBakesPerFrame <= 0 {
		out.MaxBakesPerFrame = DefaultRVTMaxBakesPerFrame
	}
	vtNorm, err := (VirtualTextureOptions{
		Label:              out.Label + ".albedo",
		TileSize:           out.TileSize,
		BorderPixels:       out.BorderPixels,
		DisableBorder:      out.DisableBorder,
		CacheCols:          out.CacheCols,
		CacheRows:          out.CacheRows,
		Format:             gpu.FormatRGBA8UnormSRGB,
		MaxUploadsPerFrame: out.MaxBakesPerFrame,
		Retained:           out.Retained,
	}).Validate()
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrInvalidRVT, err)
	}
	out.TileSize = vtNorm.TileSize
	out.BorderPixels = vtNorm.BorderPixels
	out.CacheCols = vtNorm.CacheCols
	out.CacheRows = vtNorm.CacheRows
	if err := validateVirtualDims(out.VirtualWidth, out.VirtualHeight, out.TileSize); err != nil {
		return out, fmt.Errorf("%w: %v", ErrInvalidRVT, err)
	}
	if err := out.Material.Validate(); err != nil {
		return out, fmt.Errorf("%w: %v", ErrInvalidRVT, err)
	}
	for i, d := range out.Decals {
		if err := d.Validate(); err != nil {
			return out, fmt.Errorf("decal[%d]: %w", i, err)
		}
	}
	return out, nil
}

type rvtDecodedImage struct {
	pix  []byte
	w, h int
}

type rvtDecodedLayer struct {
	albedo      rvtDecodedImage
	normal      rvtDecodedImage
	mr          rvtDecodedImage
	height      rvtDecodedImage
	uvScale     math3d.Vec2
	stochScale  float32
	hasNorm     bool
	baseColor   [3]float32
	roughness   float32
	metallic    float32
	normalScale float32
	heightBias  float32
}

type rvtDecodedMaterial struct {
	mat          TerrainMaterial
	splat0       rvtDecodedImage
	splat1       rvtDecodedImage
	layers       []rvtDecodedLayer
	contrast     float32
	macroEnabled bool
	macroVarAlb  rvtDecodedImage
	macroVarNorm rvtDecodedImage
	macroVarUV   math3d.Vec2
	macroVarStr  float32
}

type rvtDecodedDecal struct {
	id         int
	seq        int
	decal      RVTDecal
	minX, minZ float32
	maxX, maxZ float32
	cosR, sinR float32
	albedo     rvtDecodedImage
	normal     rvtDecodedImage
	normStr    float32
}

// RuntimeVirtualTexture caches baked world-space multi-layer [TerrainMaterial]
// splats and projected [RVTDecal]s into a fixed-size pair of physical page-cache
// atlases (sRGB albedo + linear tangent-normal/roughness/metallic) sharing one
// multi-mip indirection page table.
//
// Only requested tiles (from [VirtualTextureFeedbackPass] or explicit requests)
// are baked on demand, and [RuntimeVirtualTexture.InvalidateWorldRect] marks
// only overlapping resident tiles dirty when terrain splats or decals change.
type RuntimeVirtualTexture struct {
	dev       *gpu.Device
	baseScope *core.Scope
	label     string
	worldMin  math3d.Vec2
	worldMax  math3d.Vec2
	retained  bool

	cache         *VirtualTextureCache
	vtID          VirtualTextureID
	materialAtlas *gpu.Texture
	matAtlasBytes uint64
	layout        *gpu.BindGroupLayout
	tracked       trackedResourceSet

	uniformStride  uint32
	uniformCap     uint32
	uniformCursor  uint32
	uniformBuf     *gpu.Buffer
	uniformScope   *core.Scope
	uniformTrackID uint64
	bindGroup      *gpu.BindGroup
	bgScope        *core.Scope
	frameStarted   bool
	retired        []vtRetiredItem
	uniformScratch [RVTUniformSize]byte

	decodedMat   rvtDecodedMaterial
	decals       []rvtDecodedDecal
	nextDecalID  int
	nextDecalSeq int
	matScratch   []byte
	bakeCount    uint64
	closed       bool
}

// NewRuntimeVirtualTexture allocates an RVT physical page-cache pair (albedo +
// normal/roughness/metallic), builds its indirection page table, and bakes and
// pins its coarsest 1x1 root page on dev, owned by cx.
func NewRuntimeVirtualTexture(cx *core.Scope, dev *gpu.Device, opts RuntimeVirtualTextureOptions) (*RuntimeVirtualTexture, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidRVT)
	}
	norm, err := opts.Validate()
	if err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}

	ensureSRGBLUTs()
	baseScope := runChildScope(cx)

	rvt := &RuntimeVirtualTexture{
		dev:           dev,
		baseScope:     baseScope,
		label:         norm.Label,
		worldMin:      norm.WorldMin,
		worldMax:      norm.WorldMax,
		retained:      norm.Retained,
		uniformStride: vtUniformStride(dev, RVTUniformSize),
		decodedMat:    decodeTerrainMaterialForRVT(norm.Material),
		nextDecalID:   1,
	}
	for _, d := range norm.Decals {
		rvt.decals = append(rvt.decals, rvt.makeDecodedDecal(d))
	}
	rvt.sortDecals()

	fail := func(err error) (*RuntimeVirtualTexture, error) {
		_ = rvt.Close()
		return nil, err
	}

	rvt.cache, err = NewVirtualTextureCache(baseScope, dev, VirtualTextureOptions{
		Label:              norm.Label + ".albedo",
		TileSize:           norm.TileSize,
		BorderPixels:       norm.BorderPixels,
		DisableBorder:      norm.DisableBorder,
		CacheCols:          norm.CacheCols,
		CacheRows:          norm.CacheRows,
		Format:             gpu.FormatRGBA8UnormSRGB,
		MaxUploadsPerFrame: norm.MaxBakesPerFrame,
		Retained:           norm.Retained,
	})
	if err != nil {
		return fail(fmt.Errorf("%w: %v", ErrInvalidRVT, err))
	}

	slotSize := rvt.cache.SlotSize()
	atlasW := rvt.cache.AtlasWidth()
	atlasH := rvt.cache.AtlasHeight()
	rvt.matAtlasBytes = gpu.FormatRGBA8Unorm.ByteSize(atlasW, atlasH)
	rvt.matScratch = make([]byte, int(slotSize)*int(slotSize)*4)

	runInScope(baseScope, func() {
		rvt.materialAtlas, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     norm.Label + ".material_atlas",
			Dimension: gpu.Dim2D,
			Width:     atlasW,
			Height:    atlasH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  norm.Retained,
		})
		if err != nil {
			return
		}
		rvt.tracked.add(baseScope, GPUResource{
			Label:  norm.Label + ".material_atlas",
			Kind:   GPUResourceTexture,
			Bytes:  rvt.matAtlasBytes,
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  vtResourceOwner,
		})

		rvt.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: norm.Label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		return fail(err)
	}

	// Register the RVT virtual texture into cache; this immediately bakes and
	// pins the coarsest 1x1 root page into both albedo and material atlases.
	vtID, err := rvt.cache.registerVirtualTextureHook(
		VirtualTextureDesc{
			Label:  norm.Label,
			Width:  norm.VirtualWidth,
			Height: norm.VirtualHeight,
		},
		VirtualTileProviderFunc(rvt.bakeTileIntoScratch),
		rvt.uploadMaterialSlot,
	)
	if err != nil {
		return fail(fmt.Errorf("%w: %v", ErrInvalidRVT, err))
	}
	rvt.vtID = vtID

	if err := rvt.allocUniformRing(rvtDefaultUniformSlots, false); err != nil {
		return fail(err)
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				rvt.closed = true
			})
		})
	}
	return rvt, nil
}

func (r *RuntimeVirtualTexture) allocUniformRing(slots uint32, retireOld bool) error {
	ringScope := runChildScope(r.baseScope)
	bufSize := uint64(r.uniformStride) * uint64(slots)
	var (
		buf     *gpu.Buffer
		trackID uint64
		bg      *gpu.BindGroup
		bgScope *core.Scope
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = r.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    r.label + ".uniforms",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err == nil {
			trackID = trackGPUResource(ringScope, GPUResource{
				Label: r.label + ".uniforms",
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: vtResourceOwner,
			})
		}
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}

	bgScope = runChildScope(r.baseScope)
	runInScope(bgScope, func() {
		bg, err = r.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  r.label + ".bg",
			Layout: r.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: RVTUniformSize},
				{Binding: 1, Texture: r.cache.PhysicalAtlas()},
				{Binding: 2, Texture: r.materialAtlas},
				{Binding: 3, Sampler: r.cache.AtlasSampler().Sampler()},
				{Binding: 4, Texture: r.cache.PageTable(r.vtID)},
				{Binding: 5, Sampler: r.cache.PageTableSampler().Sampler()},
			},
		})
	})
	if err != nil {
		untrackGPUResource(trackID)
		_ = buf.Close()
		disposeScope(bgScope)
		disposeScope(ringScope)
		return err
	}

	if retireOld && (r.uniformBuf != nil || r.uniformScope != nil) {
		r.retireItem(vtRetiredItem{
			buf:     r.uniformBuf,
			trackID: r.uniformTrackID,
			scope:   r.uniformScope,
		})
	}
	if retireOld && (r.bindGroup != nil || r.bgScope != nil) {
		r.retireItem(vtRetiredItem{
			bindGroup: r.bindGroup,
			scope:     r.bgScope,
		})
	}
	r.uniformBuf = buf
	r.uniformScope = ringScope
	r.uniformTrackID = trackID
	r.uniformCap = slots
	r.uniformCursor = 0
	r.bindGroup = bg
	r.bgScope = bgScope
	return nil
}

func (r *RuntimeVirtualTexture) retireItem(item vtRetiredItem) {
	r.retired = append(r.retired, item)
	if !r.frameStarted && len(r.retired) > vtUnframedRetiredCap {
		drop := len(r.retired) - vtUnframedRetiredCap
		for i := range drop {
			_ = r.retired[i].dispose()
		}
		copy(r.retired, r.retired[drop:])
		for i := len(r.retired) - drop; i < len(r.retired); i++ {
			r.retired[i] = vtRetiredItem{}
		}
		r.retired = r.retired[:vtUnframedRetiredCap]
	}
}

func (r *RuntimeVirtualTexture) flushRetired() error {
	var err error
	for i := range r.retired {
		err = errors.Join(err, r.retired[i].dispose())
		r.retired[i] = vtRetiredItem{}
	}
	r.retired = r.retired[:0]
	return err
}

func (r *RuntimeVirtualTexture) uploadMaterialSlot(_ VirtualPageID, col, row uint16) {
	slotSize := r.cache.SlotSize()
	r.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    r.materialAtlas,
		MipLevel:   0,
		ArrayLayer: 0,
		OriginX:    uint32(col) * slotSize,
		OriginY:    uint32(row) * slotSize,
		Width:      slotSize,
		Height:     slotSize,
	}, r.matScratch, gpu.DataLayout{
		BytesPerRow:  slotSize * 4,
		RowsPerImage: slotSize,
	})
}

func (r *RuntimeVirtualTexture) bakeTileIntoScratch(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dstAlbedo []byte) error {
	slotSize := int(tileSize + 2*borderPixels)
	need := slotSize * slotSize * 4
	if len(dstAlbedo) < need || len(r.matScratch) < need {
		return fmt.Errorf("%w: RVT bake scratch buffer too small", ErrInvalidRVT)
	}
	desc, _, ok := r.cache.TextureDesc(r.vtID)
	var tilesX, tilesY uint32
	if ok {
		tilesX = desc.Width / tileSize
		tilesY = desc.Height / tileSize
	} else {
		// During initial root registration inside registerVirtualTextureHook, cache.textures[id]
		// is not yet inserted; compute root 1x1 directly.
		tilesX = 1
		tilesY = 1
	}
	mw, mh := vtTilesAtMip(tilesX, tilesY, mip)
	if !ok {
		mw, mh = 1, 1
	}
	mipPixW := float64(mw * tileSize)
	mipPixH := float64(mh * tileSize)
	spanX := float64(r.worldMax.X - r.worldMin.X)
	spanZ := float64(r.worldMax.Y - r.worldMin.Y)

	basePxX := int(tileX)*int(tileSize) - int(borderPixels)
	basePxY := int(tileY)*int(tileSize) - int(borderPixels)

	// Conservative world-space bounds of this tile (including border texels) to cull decals.
	uMin := clamp01f64((float64(basePxX) + 0.5) / mipPixW)
	uMax := clamp01f64((float64(basePxX+slotSize-1) + 0.5) / mipPixW)
	vMin := clamp01f64((float64(basePxY) + 0.5) / mipPixH)
	vMax := clamp01f64((float64(basePxY+slotSize-1) + 0.5) / mipPixH)
	tileMinX := float32(float64(r.worldMin.X) + uMin*spanX)
	tileMaxX := float32(float64(r.worldMin.X) + uMax*spanX)
	tileMinZ := float32(float64(r.worldMin.Y) + vMin*spanZ)
	tileMaxZ := float32(float64(r.worldMin.Y) + vMax*spanZ)

	var activeDecals []*rvtDecodedDecal
	for i := range r.decals {
		d := &r.decals[i]
		if d.maxX < tileMinX || d.minX > tileMaxX || d.maxZ < tileMinZ || d.minZ > tileMaxZ {
			continue
		}
		activeDecals = append(activeDecals, d)
	}

	for py := range slotSize {
		v := float32(clamp01f64((float64(basePxY+py) + 0.5) / mipPixH))
		wz := r.worldMin.Y + v*float32(spanZ)
		rowOff := py * slotSize * 4
		for px := range slotSize {
			u := float32(clamp01f64((float64(basePxX+px) + 0.5) / mipPixW))
			wx := r.worldMin.X + u*float32(spanX)
			sample := r.evalSurfaceUVWorld(u, v, wx, wz, activeDecals)
			off := rowOff + px*4

			// sRGB albedo atlas.
			dstAlbedo[off+0] = linearToSRGBByteFast(float64(sample.BaseColor.X))
			dstAlbedo[off+1] = linearToSRGBByteFast(float64(sample.BaseColor.Y))
			dstAlbedo[off+2] = linearToSRGBByteFast(float64(sample.BaseColor.Z))
			dstAlbedo[off+3] = 255

			// Linear material atlas: RG = tangent-space normal XY, B = roughness, A = metallic.
			r.matScratch[off+0] = clampByte(int(math.Round(float64(sample.TangentNormal.X*0.5+0.5) * 255.0)))
			r.matScratch[off+1] = clampByte(int(math.Round(float64(sample.TangentNormal.Y*0.5+0.5) * 255.0)))
			r.matScratch[off+2] = clampByte(int(math.Round(float64(clampF32(sample.Roughness, minPerceptualRoughness, 1)) * 255.0)))
			r.matScratch[off+3] = clampByte(int(math.Round(float64(clamp01f(sample.Metallic)) * 255.0)))
		}
	}
	r.bakeCount++
	return nil
}

func clamp01f64(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// WorldToUV converts a world-space (worldX, worldZ) coordinate to normalized RVT UV [0, 1]^2.
func (r *RuntimeVirtualTexture) WorldToUV(worldX, worldZ float32) math3d.Vec2 {
	if r == nil {
		return math3d.Vec2{}
	}
	spanX := max(r.worldMax.X-r.worldMin.X, 1e-6)
	spanZ := max(r.worldMax.Y-r.worldMin.Y, 1e-6)
	return math3d.Vec2{
		X: clamp01f((worldX - r.worldMin.X) / spanX),
		Y: clamp01f((worldZ - r.worldMin.Y) / spanZ),
	}
}

// UVToWorld converts a normalized RVT UV coordinate back to world-space (X, Z).
func (r *RuntimeVirtualTexture) UVToWorld(u, v float32) (worldX, worldZ float32) {
	if r == nil {
		return 0, 0
	}
	return r.worldMin.X + u*(r.worldMax.X-r.worldMin.X), r.worldMin.Y + v*(r.worldMax.Y-r.worldMin.Y)
}

// EvaluateSurface evaluates the exact analytical CPU reference (multi-layer
// [TerrainMaterial] splat blend + sorted [RVTDecal] stack) at world-space
// (worldX, worldZ), clamped to [WorldMin, WorldMax] to match baked RVT pages.
func (r *RuntimeVirtualTexture) EvaluateSurface(worldX, worldZ float32) RVTSurfaceSample {
	if r == nil {
		return RVTSurfaceSample{
			BaseColor:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Normal:        math3d.Vec3Up(),
			TangentNormal: math3d.Vec3{Z: 1},
			Roughness:     DefaultTerrainRoughness,
		}
	}
	wx := clampF32(worldX, r.worldMin.X, r.worldMax.X)
	wz := clampF32(worldZ, r.worldMin.Y, r.worldMax.Y)
	uv := r.WorldToUV(wx, wz)
	active := make([]*rvtDecodedDecal, 0, len(r.decals))
	for i := range r.decals {
		d := &r.decals[i]
		if wx < d.minX || wx > d.maxX || wz < d.minZ || wz > d.maxZ {
			continue
		}
		active = append(active, d)
	}
	return r.evalSurfaceUVWorld(uv.X, uv.Y, wx, wz, active)
}

func (r *RuntimeVirtualTexture) evalSurfaceUVWorld(u, v, worldX, worldZ float32, activeDecals []*rvtDecodedDecal) RVTSurfaceSample {
	dm := &r.decodedMat
	count := len(dm.layers)

	s0 := [4]float32{1, 0, 0, 0}
	if dm.splat0.w > 0 {
		s0 = sampleDecodedClampBilinear(dm.splat0, u, v, false)
	}
	s1 := [4]float32{0, 0, 0, 0}
	if count > 4 && dm.splat1.w > 0 {
		s1 = sampleDecodedClampBilinear(dm.splat1, u, v, false)
	}

	var nw [MaxTerrainLayers]float32
	var wSum float32
	for i := range count {
		var rw float32
		if i < 4 {
			rw = max(s0[i], 0)
		} else {
			rw = max(s1[i-4], 0)
		}
		nw[i] = rw
		wSum += rw
	}
	if wSum <= 1e-6 {
		nw[0] = 1
	} else {
		inv := 1 / wSum
		for i := range count {
			nw[i] *= inv
		}
	}

	ew := nw
	if dm.contrast > 0 {
		var sc [MaxTerrainLayers]float32
		var maxSc float32
		for i := range count {
			l := &dm.layers[i]
			hVal := float32(0.5)
			if l.height.w > 0 {
				hc := sampleDecodedLayerRGBA(l.height, math3d.Vec2{X: u * l.uvScale.X, Y: v * l.uvScale.Y}, l.stochScale, false)
				hVal = 0.299*hc[0] + 0.587*hc[1] + 0.114*hc[2]
			}
			hEff := clamp01f(hVal + l.heightBias)
			sc[i] = nw[i] * (0.5 + hEff)
			if sc[i] > maxSc {
				maxSc = sc[i]
			}
		}
		if maxSc > 1e-7 {
			thresh := maxSc * dm.contrast
			var eSum float32
			var tmp [MaxTerrainLayers]float32
			for i := range count {
				tmp[i] = max(sc[i]-thresh, 0)
				eSum += tmp[i]
			}
			if eSum > 1e-7 {
				inv := 1 / eSum
				for i := range count {
					ew[i] = tmp[i] * inv
				}
			}
		}
	}

	// Flat terrain reference tangent basis matching resolveTangentBasis((0, 1, 0)):
	// T = (+1, 0, 0), B = (0, 0, -1), N = (0, +1, 0).
	var blendAlbedo math3d.Vec3
	var blendTSN math3d.Vec3
	var blendRough, blendMetal float32

	for i := range count {
		w := ew[i]
		if w <= 1e-6 {
			continue
		}
		l := &dm.layers[i]
		luv := math3d.Vec2{X: u * l.uvScale.X, Y: v * l.uvScale.Y}

		albS := [3]float32{1, 1, 1}
		if l.albedo.w > 0 {
			c := sampleDecodedLayerRGBA(l.albedo, luv, l.stochScale, true)
			albS = [3]float32{c[0], c[1], c[2]}
		}
		roughS, metS := float32(1), float32(1)
		if l.mr.w > 0 {
			c := sampleDecodedLayerRGBA(l.mr, luv, l.stochScale, false)
			roughS = c[1]
			metS = c[2]
		}
		nTS := math3d.Vec3{Z: 1}
		if l.hasNorm && l.normal.w > 0 {
			ns := sampleDecodedLayerNormal(l.normal, luv, l.stochScale)
			nTS = math3d.Vec3{
				X: (ns[0]*2 - 1) * l.normalScale,
				Y: (ns[1]*2 - 1) * l.normalScale,
				Z: ns[2]*2 - 1,
			}
			if nTS.LenSq() > 1e-12 {
				nTS = nTS.Norm()
			} else {
				nTS = math3d.Vec3{Z: 1}
			}
		}

		blendAlbedo.X += albS[0] * l.baseColor[0] * w
		blendAlbedo.Y += albS[1] * l.baseColor[1] * w
		blendAlbedo.Z += albS[2] * l.baseColor[2] * w
		blendTSN = blendTSN.Add(nTS.Scale(w))
		blendRough += clampF32(l.roughness*roughS, minPerceptualRoughness, 1) * w
		blendMetal += clamp01f(l.metallic*metS) * w
	}

	if blendTSN.LenSq() > 1e-12 {
		blendTSN = blendTSN.Norm()
	} else {
		blendTSN = math3d.Vec3{Z: 1}
	}

	if dm.macroEnabled && dm.macroVarStr > 0 {
		mvU := u * dm.macroVarUV.X
		mvV := v * dm.macroVarUV.Y
		if dm.macroVarAlb.w > 0 {
			c := sampleDecodedRepeatBilinear(dm.macroVarAlb, mvU, mvV, true)
			vs := dm.macroVarStr
			blendAlbedo.X *= 1 - vs + c[0]*vs
			blendAlbedo.Y *= 1 - vs + c[1]*vs
			blendAlbedo.Z *= 1 - vs + c[2]*vs
		}
		if dm.macroVarNorm.w > 0 {
			c := sampleDecodedRepeatBilinear(dm.macroVarNorm, mvU, mvV, false)
			vs := dm.macroVarStr
			mn := math3d.Vec3{X: (c[0]*2 - 1) * vs, Y: (c[1]*2 - 1) * vs, Z: c[2]*2 - 1}
			if mn.LenSq() > 1e-12 {
				mn = mn.Norm()
				// Whiteout blend onto tangent-space normal.
				blendTSN = math3d.Vec3{X: blendTSN.X + mn.X, Y: blendTSN.Y + mn.Y, Z: blendTSN.Z * mn.Z}
				if blendTSN.LenSq() > 1e-12 {
					blendTSN = blendTSN.Norm()
				}
			}
		}
	}

	// Apply overlapping projected world-space decals in ascending SortOrder.
	for _, d := range activeDecals {
		dx := worldX - d.decal.Center.X
		dz := worldZ - d.decal.Center.Y
		// Transform into decal local space by rotating by -RotationY around +Y.
		lx := d.cosR*dx - d.sinR*dz
		lz := d.sinR*dx + d.cosR*dz
		if lx < -d.decal.HalfExtents.X || lx > d.decal.HalfExtents.X ||
			lz < -d.decal.HalfExtents.Y || lz > d.decal.HalfExtents.Y {
			continue
		}
		du := lx/(2*d.decal.HalfExtents.X) + 0.5
		dv := lz/(2*d.decal.HalfExtents.Y) + 0.5

		alpha := d.decal.Opacity
		if d.decal.EdgeFade > 0 {
			edge := min(min(du, 1-du), min(dv, 1-dv))
			t := clamp01f(edge / d.decal.EdgeFade)
			alpha *= t * t * (3 - 2*t)
		}
		decalRGB := d.decal.Color
		if d.albedo.w > 0 {
			tex := sampleDecodedClampBilinear(d.albedo, du, dv, true)
			decalRGB[0] *= tex[0]
			decalRGB[1] *= tex[1]
			decalRGB[2] *= tex[2]
			alpha *= tex[3]
		}
		alpha = clamp01f(alpha)
		if alpha <= 1e-5 {
			continue
		}
		invA := 1 - alpha
		blendAlbedo.X = blendAlbedo.X*invA + decalRGB[0]*alpha
		blendAlbedo.Y = blendAlbedo.Y*invA + decalRGB[1]*alpha
		blendAlbedo.Z = blendAlbedo.Z*invA + decalRGB[2]*alpha
		if d.decal.OverrideRoughness {
			blendRough = blendRough*invA + clampF32(d.decal.Roughness, minPerceptualRoughness, 1)*alpha
		}
		if d.decal.OverrideMetallic {
			blendMetal = blendMetal*invA + clamp01f(d.decal.Metallic)*alpha
		}
		if d.normal.w > 0 && d.normStr > 0 {
			nt := sampleDecodedClampBilinear(d.normal, du, dv, false)
			// Rotate decal tangent-space XY into world-aligned (+X, -Z) tangent space.
			nxLocal := nt[0]*2 - 1
			nyLocal := nt[1]*2 - 1
			nzLocal := nt[2]*2 - 1
			nxRot := d.cosR*nxLocal - d.sinR*nyLocal
			nyRot := d.sinR*nxLocal + d.cosR*nyLocal
			na := clamp01f(alpha * d.normStr)
			dn := math3d.Vec3{X: nxRot, Y: nyRot, Z: nzLocal}
			if dn.LenSq() > 1e-12 {
				dn = dn.Norm()
				blendTSN = blendTSN.Scale(1 - na).Add(dn.Scale(na))
				if blendTSN.LenSq() > 1e-12 {
					blendTSN = blendTSN.Norm()
				}
			}
		}
	}

	if blendTSN.Z < 0 {
		blendTSN.Z = 0
		if blendTSN.LenSq() > 1e-12 {
			blendTSN = blendTSN.Norm()
		} else {
			blendTSN = math3d.Vec3{Z: 1}
		}
	}
	// Map tangent-space (+X, -Z, +Y) to world-space normal for flat +Y terrain.
	worldN := math3d.Vec3{X: blendTSN.X, Y: blendTSN.Z, Z: -blendTSN.Y}
	if worldN.LenSq() > 1e-12 {
		worldN = worldN.Norm()
	} else {
		worldN = math3d.Vec3Up()
	}
	return RVTSurfaceSample{
		BaseColor: math3d.Vec3{
			X: clamp01f(blendAlbedo.X),
			Y: clamp01f(blendAlbedo.Y),
			Z: clamp01f(blendAlbedo.Z),
		},
		Normal:        worldN,
		TangentNormal: blendTSN,
		Roughness:     clampF32(blendRough, minPerceptualRoughness, 1),
		Metallic:      clamp01f(blendMetal),
	}
}

// SetTerrainMaterial validates m, updates the RVT baker's terrain material
// source, and invalidates all resident pages so they re-bake on demand.
func (r *RuntimeVirtualTexture) SetTerrainMaterial(m TerrainMaterial) error {
	if !r.Valid() {
		return fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if err := m.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRVT, err)
	}
	r.decodedMat = decodeTerrainMaterialForRVT(m)
	r.cache.InvalidateTexture(r.vtID)
	return nil
}

// AddDecal validates and registers a projected world-space decal, returning its
// unique decal ID and invalidating only resident RVT pages overlapping its
// world-space footprint.
func (r *RuntimeVirtualTexture) AddDecal(d RVTDecal) (int, error) {
	if !r.Valid() {
		return 0, fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if err := d.Validate(); err != nil {
		return 0, err
	}
	dec := r.makeDecodedDecal(d)
	r.decals = append(r.decals, dec)
	r.sortDecals()
	r.InvalidateWorldRect(dec.minX, dec.minZ, dec.maxX, dec.maxZ)
	return dec.id, nil
}

// UpdateDecal replaces the decal with id and invalidates resident pages
// overlapping both its previous and new world-space footprints.
func (r *RuntimeVirtualTexture) UpdateDecal(id int, d RVTDecal) error {
	if !r.Valid() {
		return fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if err := d.Validate(); err != nil {
		return err
	}
	idx := -1
	for i := range r.decals {
		if r.decals[i].id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: decal %d not found", ErrInvalidRVT, id)
	}
	old := r.decals[idx]
	updated := r.makeDecodedDecalWithID(id, old.seq, d)
	r.decals[idx] = updated
	r.sortDecals()
	r.InvalidateWorldRect(old.minX, old.minZ, old.maxX, old.maxZ)
	r.InvalidateWorldRect(updated.minX, updated.minZ, updated.maxX, updated.maxZ)
	return nil
}

// RemoveDecal deletes the decal with id and invalidates resident pages
// overlapping its world-space footprint.
func (r *RuntimeVirtualTexture) RemoveDecal(id int) bool {
	if !r.Valid() {
		return false
	}
	for i := range r.decals {
		if r.decals[i].id == id {
			old := r.decals[i]
			r.decals = slices.Delete(r.decals, i, i+1)
			r.InvalidateWorldRect(old.minX, old.minZ, old.maxX, old.maxZ)
			return true
		}
	}
	return false
}

// DecalCount returns the number of registered decals on r.
func (r *RuntimeVirtualTexture) DecalCount() int {
	if r == nil {
		return 0
	}
	return len(r.decals)
}

// InvalidateWorldRect marks every resident RVT page (across all mip levels,
// including neighbor tiles whose border gutter overlaps the rect) intersecting
// [minX, maxX] x [minZ, maxZ] dirty for in-place re-bake. Non-resident tiles
// are left untouched, and unaffected resident tiles are never re-baked. Returns
// the number of invalidated resident pages.
func (r *RuntimeVirtualTexture) InvalidateWorldRect(minX, minZ, maxX, maxZ float32) int {
	if !r.Valid() || !finite(minX) || !finite(minZ) || !finite(maxX) || !finite(maxZ) {
		return 0
	}
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	if minZ > maxZ {
		minZ, maxZ = maxZ, minZ
	}
	if maxX < r.worldMin.X || minX > r.worldMax.X || maxZ < r.worldMin.Y || minZ > r.worldMax.Y {
		return 0
	}
	clMinX := max(minX, r.worldMin.X)
	clMaxX := min(maxX, r.worldMax.X)
	clMinZ := max(minZ, r.worldMin.Y)
	clMaxZ := min(maxZ, r.worldMax.Y)

	spanX := max(r.worldMax.X-r.worldMin.X, 1e-6)
	spanZ := max(r.worldMax.Y-r.worldMin.Y, 1e-6)
	u0 := clamp01f((clMinX - r.worldMin.X) / spanX)
	u1 := clamp01f((clMaxX - r.worldMin.X) / spanX)
	v0 := clamp01f((clMinZ - r.worldMin.Y) / spanZ)
	v1 := clamp01f((clMaxZ - r.worldMin.Y) / spanZ)

	desc, mipLevels, ok := r.cache.TextureDesc(r.vtID)
	if !ok {
		return 0
	}
	tileSize := r.cache.TileSize()
	border := r.cache.BorderPixels()
	tilesX := desc.Width / tileSize
	tilesY := desc.Height / tileSize

	invalidated := 0
	for m := range mipLevels {
		mw, mh := vtTilesAtMip(tilesX, tilesY, uint8(m))
		padU := float32(border) / float32(mw*tileSize)
		padV := float32(border) / float32(mh*tileSize)
		tx0 := min(max(int(math.Floor(float64(max(u0-padU, 0))*float64(mw))), 0), int(mw)-1)
		tx1 := min(max(int(math.Floor(float64(min(u1+padU, 1))*float64(mw))), 0), int(mw)-1)
		ty0 := min(max(int(math.Floor(float64(max(v0-padV, 0))*float64(mh))), 0), int(mh)-1)
		ty1 := min(max(int(math.Floor(float64(min(v1+padV, 1))*float64(mh))), 0), int(mh)-1)
		for ty := ty0; ty <= ty1; ty++ {
			for tx := tx0; tx <= tx1; tx++ {
				page := VirtualPageID{TextureID: r.vtID, TileX: uint16(tx), TileY: uint16(ty), Mip: uint8(m)}
				if r.cache.InvalidatePage(page) {
					invalidated++
				}
			}
		}
	}
	return invalidated
}

// RequestPages submits page requests to r's underlying cache.
func (r *RuntimeVirtualTexture) RequestPages(requests []VirtualPageRequest) {
	if !r.Valid() {
		return
	}
	r.cache.RequestPages(requests)
}

// RequestWorldRect requests all pages at mip overlapping the world-space XZ
// rectangle [minX, maxX] x [minZ, maxZ] and returns how many pages were requested.
func (r *RuntimeVirtualTexture) RequestWorldRect(minX, minZ, maxX, maxZ float32, mip uint8) int {
	if !r.Valid() || !finite(minX) || !finite(minZ) || !finite(maxX) || !finite(maxZ) {
		return 0
	}
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	if minZ > maxZ {
		minZ, maxZ = maxZ, minZ
	}
	if maxX < r.worldMin.X || minX > r.worldMax.X || maxZ < r.worldMin.Y || minZ > r.worldMax.Y {
		return 0
	}
	desc, mipLevels, ok := r.cache.TextureDesc(r.vtID)
	if !ok || uint32(mip) >= mipLevels {
		return 0
	}
	spanX := max(r.worldMax.X-r.worldMin.X, 1e-6)
	spanZ := max(r.worldMax.Y-r.worldMin.Y, 1e-6)
	u0 := clamp01f((max(minX, r.worldMin.X) - r.worldMin.X) / spanX)
	u1 := clamp01f((min(maxX, r.worldMax.X) - r.worldMin.X) / spanX)
	v0 := clamp01f((max(minZ, r.worldMin.Y) - r.worldMin.Y) / spanZ)
	v1 := clamp01f((min(maxZ, r.worldMax.Y) - r.worldMin.Y) / spanZ)

	tileSize := r.cache.TileSize()
	mw, mh := vtTilesAtMip(desc.Width/tileSize, desc.Height/tileSize, mip)
	tx0 := min(max(int(math.Floor(float64(u0)*float64(mw))), 0), int(mw)-1)
	tx1 := min(max(int(math.Floor(float64(u1)*float64(mw))), 0), int(mw)-1)
	ty0 := min(max(int(math.Floor(float64(v0)*float64(mh))), 0), int(mh)-1)
	ty1 := min(max(int(math.Floor(float64(v1)*float64(mh))), 0), int(mh)-1)

	reqs := make([]VirtualPageRequest, 0, (tx1-tx0+1)*(ty1-ty0+1))
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			reqs = append(reqs, VirtualPageRequest{
				Page:   VirtualPageID{TextureID: r.vtID, TileX: uint16(tx), TileY: uint16(ty), Mip: mip},
				Weight: 1,
			})
		}
	}
	r.cache.RequestPages(reqs)
	return len(reqs)
}

// ProcessBakes bakes and uploads up to maxBakes pending or invalidated RVT
// pages into both physical atlases and updates the indirection page table via
// [gpu.Device.WriteTextureRegion]. Never calls dev.Submit. Call between frame
// submissions before recording passes that sample r—not between two passes in
// the same unsubmitted encoder.
func (r *RuntimeVirtualTexture) ProcessBakes(maxBakes int) (VirtualTextureUploadStats, error) {
	if !r.Valid() {
		return VirtualTextureUploadStats{}, fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	return r.cache.ProcessUploads(maxBakes)
}

// DrawFeedbackMesh records a terrain mesh into fb using world-space XZ bounds
// matching r so GPU feedback requests the exact RVT pages covered by the camera.
func (r *RuntimeVirtualTexture) DrawFeedbackMesh(
	fb *VirtualTextureFeedbackPass,
	pass *gpu.RenderPass,
	camBuf *CameraBuffer,
	mesh *GPUMesh,
	model math3d.Mat4,
	targetWidth, targetHeight uint32,
) error {
	if !r.Valid() {
		return fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if fb == nil {
		return fmt.Errorf("%w: nil feedback pass", ErrInvalidRVT)
	}
	sx, sy := feedbackDerivativeScale(targetWidth, targetHeight, fb.Width(), fb.Height())
	return fb.drawMeshInternal(pass, camBuf, mesh, model, r.cache, r.vtID, 0, sx, sy, true, r.worldMin, r.worldMax)
}

// BeginFrame resets dynamic uniform ring cursors and disposes retired GPU
// resources on both r and its underlying [VirtualTextureCache].
func (r *RuntimeVirtualTexture) BeginFrame() {
	if r == nil || r.closed {
		return
	}
	r.frameStarted = true
	r.uniformCursor = 0
	_ = r.flushRetired()
	if r.cache != nil {
		r.cache.BeginFrame()
	}
}

func (r *RuntimeVirtualTexture) writeUniformSlot(model math3d.Mat4, mipBias float32, useWorldUV bool) (uint32, error) {
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	if !finiteMat4(model) {
		return 0, fmt.Errorf("%w: model matrix contains non-finite values", ErrInvalidRVT)
	}
	if !finite(mipBias) {
		return 0, fmt.Errorf("%w: mipBias %v must be finite", ErrInvalidRVT, mipBias)
	}
	if r.uniformCursor >= r.uniformCap {
		if err := r.allocUniformRing(r.uniformCap*2, true); err != nil {
			return 0, err
		}
	}
	desc, mipLevels, ok := r.cache.TextureDesc(r.vtID)
	if !ok {
		return 0, fmt.Errorf("%w: RVT virtual texture not registered", ErrInvalidRVT)
	}
	tileSize := r.cache.TileSize()
	tilesX := desc.Width / tileSize
	tilesY := desc.Height / tileSize
	spanX := max(r.worldMax.X-r.worldMin.X, 1e-6)
	spanZ := max(r.worldMax.Y-r.worldMin.Y, 1e-6)

	nm := terrainNormalMatrix(model)
	dst := r.uniformScratch[:]
	clear(dst)
	putMat4(dst[0:64], &model)
	putMat4(dst[64:128], &nm)
	putF32(dst[128:132], r.worldMin.X)
	putF32(dst[132:136], r.worldMin.Y)
	putF32(dst[136:140], 1.0/spanX)
	putF32(dst[140:144], 1.0/spanZ)
	putF32(dst[144:148], float32(desc.Width))
	putF32(dst[148:152], float32(desc.Height))
	putF32(dst[152:156], float32(tilesX))
	putF32(dst[156:160], float32(tilesY))
	putF32(dst[160:164], float32(tileSize))
	putF32(dst[164:168], float32(r.cache.BorderPixels()))
	putF32(dst[168:172], float32(r.cache.AtlasWidth()))
	putF32(dst[172:176], float32(r.cache.AtlasHeight()))
	putF32(dst[176:180], float32(mipLevels-1))
	putF32(dst[180:184], mipBias)
	if useWorldUV {
		putF32(dst[184:188], 1.0)
	} else {
		putF32(dst[184:188], 0.0)
	}
	putF32(dst[188:192], 0)

	offset := r.uniformCursor * r.uniformStride
	r.dev.WriteBuffer(r.uniformBuf, uint64(offset), dst)
	r.uniformCursor++
	return offset, nil
}

// BindForDraw uploads per-draw RVT uniforms into the next dynamic-offset ring
// slot and binds r at [RVTGroup] (group 2) on pass.
func (r *RuntimeVirtualTexture) BindForDraw(pass *gpu.RenderPass, model math3d.Mat4, mipBias float32, useWorldUV bool) error {
	if !r.Valid() {
		return fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidRVT)
	}
	offset, err := r.writeUniformSlot(model, mipBias, useWorldUV)
	if err != nil {
		return err
	}
	pass.SetBindGroup(RVTGroup, r.bindGroup, offset)
	return nil
}

// DrawMesh binds camBuf at [CameraGroup], lightBuf at [LightGroup], r at
// [RVTGroup] (with a fresh dynamic uniform slot), sets pipe, and draws mesh.
func (r *RuntimeVirtualTexture) DrawMesh(
	pass *gpu.RenderPass,
	camBuf *CameraBuffer,
	lightBuf *GPULightBuffer,
	pipe *gpu.Pipeline,
	mesh *GPUMesh,
	model math3d.Mat4,
	mipBias float32,
) error {
	if !r.Valid() {
		return fmt.Errorf("%w: RVT is closed or invalid", ErrInvalidRVT)
	}
	if pass == nil || camBuf == nil || camBuf.BindGroup() == nil || !camBuf.BindGroup().Valid() || lightBuf == nil || !lightBuf.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid RVT draw arguments", ErrInvalidRVT)
	}
	offset, err := r.writeUniformSlot(model, mipBias, true)
	if err != nil {
		return err
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(LightGroup, lightBuf.BindGroup())
	pass.SetBindGroup(RVTGroup, r.bindGroup, offset)
	mesh.Draw(pass)
	return nil
}

// Cache returns the underlying [*VirtualTextureCache] owning the albedo atlas
// and indirection page table.
func (r *RuntimeVirtualTexture) Cache() *VirtualTextureCache {
	if r == nil {
		return nil
	}
	return r.cache
}

// TextureID returns r's [VirtualTextureID] inside its [VirtualTextureCache].
func (r *RuntimeVirtualTexture) TextureID() VirtualTextureID {
	if r == nil {
		return 0
	}
	return r.vtID
}

// AlbedoAtlas returns the sRGB physical albedo page-cache texture.
func (r *RuntimeVirtualTexture) AlbedoAtlas() *gpu.Texture {
	if r == nil || r.cache == nil {
		return nil
	}
	return r.cache.PhysicalAtlas()
}

// MaterialAtlas returns the linear physical normal/roughness/metallic page-cache texture.
func (r *RuntimeVirtualTexture) MaterialAtlas() *gpu.Texture {
	if r == nil {
		return nil
	}
	return r.materialAtlas
}

// PageTable returns the multi-mip indirection page-table texture for r.
func (r *RuntimeVirtualTexture) PageTable() *gpu.Texture {
	if r == nil || r.cache == nil {
		return nil
	}
	return r.cache.PageTable(r.vtID)
}

// Layout returns the [RVTGroup] (group 2) bind group layout for [NewRVTSamplePipeline].
func (r *RuntimeVirtualTexture) Layout() *gpu.BindGroupLayout {
	if r == nil {
		return nil
	}
	return r.layout
}

// WorldMin returns the minimum world-space XZ corner covered by r.
func (r *RuntimeVirtualTexture) WorldMin() math3d.Vec2 {
	if r == nil {
		return math3d.Vec2{}
	}
	return r.worldMin
}

// WorldMax returns the maximum world-space XZ corner covered by r.
func (r *RuntimeVirtualTexture) WorldMax() math3d.Vec2 {
	if r == nil {
		return math3d.Vec2{}
	}
	return r.worldMax
}

// BakeCount returns the cumulative number of RVT tiles baked (including the
// initial root tile and any incremental re-bakes after invalidation).
func (r *RuntimeVirtualTexture) BakeCount() uint64 {
	if r == nil {
		return 0
	}
	return r.bakeCount
}

// ByteSize returns the fixed GPU memory footprint owned by r (both physical
// atlases, indirection page table, and uniform rings).
func (r *RuntimeVirtualTexture) ByteSize() uint64 {
	if r == nil {
		return 0
	}
	total := r.matAtlasBytes
	if r.cache != nil {
		total += r.cache.ByteSize()
	}
	if r.uniformBuf != nil {
		total += r.uniformBuf.Size()
	}
	return total
}

// Valid reports whether r and all of its GPU resources are open on a live device.
func (r *RuntimeVirtualTexture) Valid() bool {
	return r != nil && !r.closed &&
		r.dev != nil && !r.dev.IsLost() &&
		r.cache.Valid() &&
		r.materialAtlas != nil && r.materialAtlas.Valid() &&
		r.layout != nil && r.layout.Valid() &&
		r.uniformBuf != nil && r.uniformBuf.Valid() &&
		r.bindGroup != nil && r.bindGroup.Valid()
}

// Close releases all GPU resources owned by r idempotently.
func (r *RuntimeVirtualTexture) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	var err error
	err = errors.Join(err, r.flushRetired())
	untrackGPUResource(r.uniformTrackID)
	r.uniformTrackID = 0
	if r.bindGroup != nil {
		err = errors.Join(err, r.bindGroup.Close())
		r.bindGroup = nil
	}
	if r.bgScope != nil {
		disposeScope(r.bgScope)
		r.bgScope = nil
	}
	if r.uniformBuf != nil {
		err = errors.Join(err, r.uniformBuf.Close())
		r.uniformBuf = nil
	}
	if r.uniformScope != nil {
		disposeScope(r.uniformScope)
		r.uniformScope = nil
	}
	r.tracked.release()
	if r.materialAtlas != nil {
		err = errors.Join(err, r.materialAtlas.Close())
		r.materialAtlas = nil
	}
	if r.layout != nil {
		err = errors.Join(err, r.layout.Close())
		r.layout = nil
	}
	if r.cache != nil {
		err = errors.Join(err, r.cache.Close())
		r.cache = nil
	}
	if r.baseScope != nil {
		disposeScope(r.baseScope)
		r.baseScope = nil
	}
	return err
}

func (r *RuntimeVirtualTexture) makeDecodedDecal(d RVTDecal) rvtDecodedDecal {
	id := r.nextDecalID
	r.nextDecalID++
	seq := r.nextDecalSeq
	r.nextDecalSeq++
	return r.makeDecodedDecalWithID(id, seq, d)
}

func (r *RuntimeVirtualTexture) makeDecodedDecalWithID(id, seq int, d RVTDecal) rvtDecodedDecal {
	minX, minZ, maxX, maxZ := d.WorldBounds()
	normStr := d.NormalStrength
	if normStr == 0 && d.NormalImage != nil {
		normStr = 1
	}
	albPix, albW, albH := decodeImageTightNRGBA(d.AlbedoImage)
	normPix, normW, normH := decodeImageTightNRGBA(d.NormalImage)
	return rvtDecodedDecal{
		id:      id,
		seq:     seq,
		decal:   d,
		minX:    minX,
		minZ:    minZ,
		maxX:    maxX,
		maxZ:    maxZ,
		cosR:    float32(math.Cos(float64(d.RotationY))),
		sinR:    float32(math.Sin(float64(d.RotationY))),
		albedo:  rvtDecodedImage{pix: albPix, w: albW, h: albH},
		normal:  rvtDecodedImage{pix: normPix, w: normW, h: normH},
		normStr: normStr,
	}
}

func (r *RuntimeVirtualTexture) sortDecals() {
	slices.SortFunc(r.decals, func(a, b rvtDecodedDecal) int {
		if d := cmp.Compare(a.decal.SortOrder, b.decal.SortOrder); d != 0 {
			return d
		}
		return cmp.Compare(a.seq, b.seq)
	})
}

func decodeTerrainMaterialForRVT(m TerrainMaterial) rvtDecodedMaterial {
	s0Pix, s0W, s0H := decodeImageTightNRGBA(m.SplatMap0)
	s1Pix, s1W, s1H := decodeImageTightNRGBA(m.SplatMap1)
	mc := m.Macro.normalized()
	mvAlbPix, mvAlbW, mvAlbH := decodeImageTightNRGBA(m.Macro.VariationAlbedoImage)
	mvNormPix, mvNormW, mvNormH := decodeImageTightNRGBA(m.Macro.VariationNormalImage)

	count := min(len(m.Layers), MaxTerrainLayers)
	layers := make([]rvtDecodedLayer, count)
	for i := range count {
		l := m.Layers[i]
		ap, aw, ah := decodeImageTightNRGBA(l.AlbedoImage)
		np, nw, nh := decodeImageTightNRGBA(l.NormalImage)
		mp, mw, mh := decodeImageTightNRGBA(l.MetallicRoughnessImage)
		hp, hw, hh := decodeImageTightNRGBA(l.HeightImage)
		layers[i] = rvtDecodedLayer{
			albedo:      rvtDecodedImage{pix: ap, w: aw, h: ah},
			normal:      rvtDecodedImage{pix: np, w: nw, h: nh},
			mr:          rvtDecodedImage{pix: mp, w: mw, h: mh},
			height:      rvtDecodedImage{pix: hp, w: hw, h: hh},
			uvScale:     l.effectiveUVScale(),
			stochScale:  l.effectiveStochasticScale(),
			hasNorm:     l.NormalImage != nil,
			baseColor:   l.BaseColorFactor,
			roughness:   clamp01f(l.RoughnessFactor),
			metallic:    clamp01f(l.MetallicFactor),
			normalScale: l.NormalScale,
			heightBias:  clampF32(l.HeightBias, -1, 1),
		}
	}

	return rvtDecodedMaterial{
		mat:          m,
		splat0:       rvtDecodedImage{pix: s0Pix, w: s0W, h: s0H},
		splat1:       rvtDecodedImage{pix: s1Pix, w: s1W, h: s1H},
		layers:       layers,
		contrast:     clampF32(m.HeightBlendContrast, 0, 0.98),
		macroEnabled: mc.Enabled,
		macroVarAlb:  rvtDecodedImage{pix: mvAlbPix, w: mvAlbW, h: mvAlbH},
		macroVarNorm: rvtDecodedImage{pix: mvNormPix, w: mvNormW, h: mvNormH},
		macroVarUV:   mc.VariationUVScale,
		macroVarStr:  clamp01f(mc.VariationStrength),
	}
}

func sampleDecodedClampBilinear(img rvtDecodedImage, u, v float32, srgb bool) [4]float32 {
	if img.w <= 0 || img.h <= 0 {
		return [4]float32{1, 1, 1, 1}
	}
	uf := clamp01f64(float64(u))
	vf := clamp01f64(float64(v))
	fx := uf*float64(img.w) - 0.5
	fy := vf*float64(img.h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))
	ix0 := min(max(x0, 0), img.w-1)
	ix1 := min(max(x0+1, 0), img.w-1)
	iy0 := min(max(y0, 0), img.h-1)
	iy1 := min(max(y0+1, 0), img.h-1)
	return sampleDecodedBilinearAt(img, ix0, ix1, iy0, iy1, tx, ty, srgb)
}

func sampleDecodedRepeatBilinear(img rvtDecodedImage, u, v float32, srgb bool) [4]float32 {
	if img.w <= 0 || img.h <= 0 {
		return [4]float32{1, 1, 1, 1}
	}
	uf := float64(u) - math.Floor(float64(u))
	vf := float64(v) - math.Floor(float64(v))
	fx := uf*float64(img.w) - 0.5
	fy := vf*float64(img.h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))
	wrap := func(i, n int) int {
		rem := i % n
		if rem < 0 {
			rem += n
		}
		return rem
	}
	ix0, ix1 := wrap(x0, img.w), wrap(x0+1, img.w)
	iy0, iy1 := wrap(y0, img.h), wrap(y0+1, img.h)
	return sampleDecodedBilinearAt(img, ix0, ix1, iy0, iy1, tx, ty, srgb)
}

func sampleDecodedBilinearAt(img rvtDecodedImage, ix0, ix1, iy0, iy1 int, tx, ty float32, srgb bool) [4]float32 {
	rowBytes := img.w * 4
	i00 := iy0*rowBytes + ix0*4
	i10 := iy0*rowBytes + ix1*4
	i01 := iy1*rowBytes + ix0*4
	i11 := iy1*rowBytes + ix1*4
	fetch := func(off int) [4]float32 {
		if srgb {
			return [4]float32{
				float32(srgbToLinearLUT[img.pix[off+0]]),
				float32(srgbToLinearLUT[img.pix[off+1]]),
				float32(srgbToLinearLUT[img.pix[off+2]]),
				float32(img.pix[off+3]) / 255.0,
			}
		}
		return [4]float32{
			float32(img.pix[off+0]) / 255.0,
			float32(img.pix[off+1]) / 255.0,
			float32(img.pix[off+2]) / 255.0,
			float32(img.pix[off+3]) / 255.0,
		}
	}
	c00 := fetch(i00)
	c10 := fetch(i10)
	c01 := fetch(i01)
	c11 := fetch(i11)
	var out [4]float32
	for c := range 4 {
		top := c00[c]*(1-tx) + c10[c]*tx
		bot := c01[c]*(1-tx) + c11[c]*tx
		out[c] = top*(1-ty) + bot*ty
	}
	return out
}

func sampleDecodedLayerRGBA(img rvtDecodedImage, uv math3d.Vec2, stochScale float32, srgb bool) [4]float32 {
	if stochScale <= 0 {
		return sampleDecodedRepeatBilinear(img, uv.X, uv.Y, srgb)
	}
	var out [4]float32
	for _, tk := range TerrainStochasticTaps(uv, stochScale) {
		tap := sampleDecodedRepeatBilinear(img, tk.UV.X, tk.UV.Y, srgb)
		for c := range 4 {
			out[c] += tap[c] * tk.Weight
		}
	}
	return out
}

func sampleDecodedLayerNormal(img rvtDecodedImage, uv math3d.Vec2, stochScale float32) [3]float32 {
	if stochScale <= 0 {
		s := sampleDecodedRepeatBilinear(img, uv.X, uv.Y, false)
		return [3]float32{s[0], s[1], s[2]}
	}
	var sum math3d.Vec3
	for _, tk := range TerrainStochasticTaps(uv, stochScale) {
		tap := sampleDecodedRepeatBilinear(img, tk.UV.X, tk.UV.Y, false)
		ux, uy := tk.UnrotateNormal(tap[0]*2-1, tap[1]*2-1)
		nz := tap[2]*2 - 1
		sum.X += ux * tk.Weight
		sum.Y += uy * tk.Weight
		sum.Z += nz * tk.Weight
	}
	if sum.LenSq() > 1e-12 {
		sum = sum.Norm()
	} else {
		sum = math3d.Vec3{Z: 1}
	}
	return [3]float32{sum.X*0.5 + 0.5, sum.Y*0.5 + 0.5, sum.Z*0.5 + 0.5}
}

// RVTSamplePipelineOptions configures [NewRVTSamplePipeline].
type RVTSamplePipelineOptions struct {
	// Label names the pipeline in GPU capture tools and [Resources].
	Label string
	// ColorFormat sets the color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing and depth writes when non-zero.
	DepthFormat gpu.TextureFormat
	// ReversedZ selects [gpu.CompareGreater] depth comparison for [1, 0] reversed-Z depth buffers.
	ReversedZ bool
	// SampleCount sets the MSAA sample count (0 or 1 = single-sampled; clamped via [ClampSampleCount]).
	SampleCount int
	// DoubleSided disables back-face culling when true.
	DoubleSided bool
	// LinearOutput outputs unclamped linear radiance without manual sRGB encoding (for HDR targets).
	// When ColorFormat.IsSRGB() is true, manual sRGB encoding is skipped automatically so the GPU
	// encodes linear radiance once without double-gamma corruption.
	LinearOutput bool
}

// NewRVTSamplePipeline compiles [SampleRVTWGSL] (or [SampleRVTLinearWGSL] when
// opts.LinearOutput is true or the resolved ColorFormat is sRGB) and builds a
// render pipeline using [MeshVertexLayout] at vertex slot 0, camLayout at
// [CameraGroup] (group 0), lightLayout at [LightGroup] (group 1), and
// rvtLayout at [RVTGroup] (group 2).
func NewRVTSamplePipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, rvtLayout *gpu.BindGroupLayout, opts RVTSamplePipelineOptions) (*gpu.Pipeline, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidRVT)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidRVT)
	}
	if lightLayout == nil || !lightLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid light bind group layout", ErrInvalidRVT)
	}
	if rvtLayout == nil || !rvtLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid RVT bind group layout", ErrInvalidRVT)
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	src := SampleRVTWGSL
	if opts.LinearOutput || colorFmt.IsSRGB() {
		src = SampleRVTLinearWGSL
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	label := opts.Label
	if label == "" {
		label = "render3d.rvt.sample"
		if opts.LinearOutput {
			label += ".linear"
		}
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{CameraGroup: camLayout, LightGroup: lightLayout, RVTGroup: rvtLayout},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt}},
		DepthStencil:  DepthStencilState(opts.DepthFormat, true, opts.ReversedZ),
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
	}
	var pipe *gpu.Pipeline
	runInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
		if err == nil {
			trackRawGPUPipeline(cx, label, vtResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	return pipe, nil
}

// RVTBindingsWGSL declares the [RVTGroup] (@group(2)) uniform buffer, dual
// physical atlases (albedo + normal/roughness/metallic), page table, samplers,
// and single-lookup surface sampling helpers.
const RVTBindingsWGSL = VirtualTextureHelpersWGSL + `
struct RVTUniforms {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	world_bounds: vec4<f32>,
	vt_size: vec4<f32>,
	atlas_params: vec4<f32>,
	mip_params: vec4<f32>,
}

struct RVTSurface {
	albedo: vec3<f32>,
	normal_ts: vec3<f32>,
	roughness: f32,
	metallic: f32,
}

@group(2) @binding(0) var<uniform> rvt: RVTUniforms;
@group(2) @binding(1) var rvt_albedo_atlas: texture_2d<f32>;
@group(2) @binding(2) var rvt_material_atlas: texture_2d<f32>;
@group(2) @binding(3) var rvt_atlas_samp: sampler;
@group(2) @binding(4) var rvt_page_table: texture_2d<f32>;
@group(2) @binding(5) var rvt_pt_samp: sampler;

fn rvt_sample_surface(uv: vec2<f32>, duv_dx: vec2<f32>, duv_dy: vec2<f32>) -> RVTSurface {
	let mip_f = vt_compute_mip(duv_dx, duv_dy, rvt.vt_size.xy, rvt.mip_params.x, rvt.mip_params.y);
	let mip_u = u32(clamp(mip_f, 0.0, 15.0));
	let pt_uv = vt_page_table_lookup_uv(uv, mip_u, rvt.vt_size.zw);
	let page_entry = textureSampleLevel(rvt_page_table, rvt_pt_samp, pt_uv, mip_f);
	let atlas_uv = vt_resolve_atlas_uv(
		uv,
		mip_u,
		rvt.vt_size.zw,
		rvt.atlas_params.x,
		rvt.atlas_params.y,
		rvt.atlas_params.zw,
		page_entry,
	);
	let alb = textureSampleLevel(rvt_albedo_atlas, rvt_atlas_samp, atlas_uv, 0.0).rgb;
	let mat = textureSampleLevel(rvt_material_atlas, rvt_atlas_samp, atlas_uv, 0.0);
	let nx = mat.x * 2.0 - 1.0;
	let ny = mat.y * 2.0 - 1.0;
	let nz = sqrt(max(1.0 - nx * nx - ny * ny, 0.0));
	var n_ts = vec3<f32>(nx, ny, nz);
	let nl = length(n_ts);
	if (nl > 1e-6) {
		n_ts = n_ts / nl;
	} else {
		n_ts = vec3<f32>(0.0, 0.0, 1.0);
	}
	var out: RVTSurface;
	out.albedo = alb;
	out.normal_ts = n_ts;
	out.roughness = clamp(mat.z, 0.045, 1.0);
	out.metallic = clamp(mat.w, 0.0, 1.0);
	return out;
}

fn rvt_perturb_world_normal(geom_n: vec3<f32>, n_ts: vec3<f32>) -> vec3<f32> {
	// Match the world-XZ baking basis (+T = dP/dx along +X/+U, +B = -dP/dz along -Z/-V,
	// +N = geom_n) continuously across all upward-facing terrain slopes without flipping
	// at geom_n.y == 0.99; fall back to an orthonormal basis on vertical cliffs/undersides.
	var t_vec = vec3<f32>(1.0, 0.0, 0.0);
	var b_vec = vec3<f32>(0.0, 0.0, -1.0);
	if (geom_n.y > 0.01) {
		let t_raw = vec3<f32>(geom_n.y, -geom_n.x, 0.0);
		let b_raw = vec3<f32>(0.0, geom_n.z, -geom_n.y);
		let tl = length(t_raw);
		let bl = length(b_raw);
		if (tl > 1e-6) {
			t_vec = t_raw / tl;
		}
		if (bl > 1e-6) {
			b_vec = b_raw / bl;
		}
	} else if (abs(geom_n.x) <= 0.99) {
		let t_raw = vec3<f32>(1.0, 0.0, 0.0) - geom_n * geom_n.x;
		let tl = length(t_raw);
		if (tl > 1e-6) {
			t_vec = t_raw / tl;
		}
		b_vec = cross(geom_n, t_vec);
	} else {
		let b_raw = vec3<f32>(0.0, 0.0, -1.0) - geom_n * (-geom_n.z);
		let bl = length(b_raw);
		if (bl > 1e-6) {
			b_vec = b_raw / bl;
		}
		t_vec = cross(b_vec, geom_n);
	}
	let combined = t_vec * n_ts.x + b_vec * n_ts.y + geom_n * n_ts.z;
	let cl = length(combined);
	if (cl > 1e-6) {
		return combined / cl;
	}
	return geom_n;
}
`

const rvtSampleVertexAndFragPrefixWGSL = `
struct RVTVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct RVTVertexOut {
	@builtin(position) clip_pos: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: RVTVertexIn) -> RVTVertexOut {
	var out: RVTVertexOut;
	let world_pos = rvt.model * vec4<f32>(in.pos, 1.0);
	out.clip_pos = camera.view_proj * world_pos;
	out.world_pos = world_pos.xyz;
	out.world_normal = (rvt.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: RVTVertexOut) -> @location(0) vec4<f32> {
	var uv = in.uv;
	if (rvt.mip_params.z > 0.5) {
		uv = (in.world_pos.xz - rvt.world_bounds.xy) * rvt.world_bounds.zw;
	}
	let duv_dx = dpdx(uv);
	let duv_dy = dpdy(uv);
	let surf = rvt_sample_surface(uv, duv_dx, duv_dy);

	var geom_n = vec3<f32>(0.0, 1.0, 0.0);
	let gn_len = length(in.world_normal);
	if (gn_len > 1e-6) {
		geom_n = in.world_normal / gn_len;
	}
	let n = rvt_perturb_world_normal(geom_n, surf.normal_ts);

	var view_vec = camera.eye.xyz - in.world_pos * camera.eye.w;
	let vl = length(view_vec);
	var view_dir = vec3<f32>(0.0, 1.0, 0.0);
	if (vl > 1e-6) {
		view_dir = view_vec / vl;
	}
	let lit = shade_pbr(in.world_pos, n, view_dir, surf.albedo, surf.metallic, surf.roughness);
`

// SampleRVTWGSL is the complete portable WGSL shader module for shading a
// terrain surface from a [RuntimeVirtualTexture] in a single virtual page-table
// lookup (combining [CameraWGSL] at group 0, [LightWGSL] at group 1, and
// [RVTBindingsWGSL] at group 2) with sRGB-encoded output.
const SampleRVTWGSL = CameraWGSL + LightWGSL + RVTBindingsWGSL + rvtSampleVertexAndFragPrefixWGSL + `	return vec4<f32>(linear_to_srgb(lit), 1.0);
}
`

// SampleRVTLinearWGSL is [SampleRVTWGSL] outputting linear radiance directly
// for HDR render targets.
const SampleRVTLinearWGSL = CameraWGSL + LightWGSL + RVTBindingsWGSL + rvtSampleVertexAndFragPrefixWGSL + `	return vec4<f32>(lit, 1.0);
}
`
