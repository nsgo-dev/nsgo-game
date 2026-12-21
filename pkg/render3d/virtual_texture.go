package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math/bits"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Bind group slots, uniform sizes, limits, and defaults for Streaming Virtual
// Texturing ([VirtualTextureCache], [VirtualTextureFeedbackPass],
// [VirtualTextureFeedbackWGSL], and [VirtualTextureSampleWGSL]).
const (
	// VirtualTextureGroup is the bind group slot reserved for [VirtualTextureCache]
	// sampling bindings alongside [CameraGroup] (group 0).
	VirtualTextureGroup = MaterialGroup

	// VirtualTextureFeedbackGroup is the bind group slot reserved for
	// [VirtualTextureFeedbackPass] per-draw uniforms alongside [CameraGroup] (group 0).
	VirtualTextureFeedbackGroup = MaterialGroup

	// VirtualTextureDrawUniformSize is the byte size of VirtualTextureDrawUniforms
	// declared by [VirtualTextureSampleBindingsWGSL]: model (64) + normal_matrix (64)
	// + vt_size (16) + atlas_params (16) + mip_params (16) = 176 bytes.
	VirtualTextureDrawUniformSize = 176

	// VirtualTextureFeedbackUniformSize is the byte size of VirtualTextureFeedbackUniforms
	// declared by [VirtualTextureFeedbackWGSL]: model (64) + vt_params (16)
	// + tile_params (16) + world_bounds (16) + deriv_scale (16) = 128 bytes.
	VirtualTextureFeedbackUniformSize = 128

	// DefaultVirtualTextureTileSize is the default usable tile width/height in texels.
	DefaultVirtualTextureTileSize uint32 = 128

	// DefaultVirtualTextureBorderPixels is the default gutter border width in texels
	// replicated around each physical tile for artifact-free bilinear filtering.
	DefaultVirtualTextureBorderPixels uint32 = 2

	// DefaultVirtualTextureCacheCols is the default number of physical atlas columns.
	DefaultVirtualTextureCacheCols uint32 = 8

	// DefaultVirtualTextureCacheRows is the default number of physical atlas rows.
	DefaultVirtualTextureCacheRows uint32 = 8

	// DefaultVirtualTextureMaxUploadsPerFrame is the default per-frame tile upload budget.
	DefaultVirtualTextureMaxUploadsPerFrame = 8

	// DefaultVirtualTextureFeedbackWidth is the default feedback render target width.
	DefaultVirtualTextureFeedbackWidth uint32 = 128

	// DefaultVirtualTextureFeedbackHeight is the default feedback render target height.
	DefaultVirtualTextureFeedbackHeight uint32 = 128

	// DefaultVirtualTextureFeedbackRingSize is the default async readback ring depth.
	DefaultVirtualTextureFeedbackRingSize = 2

	// MaxVirtualTextures is the maximum number of concurrently registered virtual
	// textures in one [VirtualTextureCache] (IDs 1..255; 0 denotes empty background).
	MaxVirtualTextures = 255

	vtMinTileSize                 uint32 = 8
	vtMaxTileSize                 uint32 = 512
	vtMaxCacheGridDim             uint32 = 255
	vtMaxTilesPerAxis             uint32 = 256
	vtDefaultDrawUniformSlots     uint32 = 16
	vtDefaultFeedbackUniformSlots uint32 = 16
	vtMaxFeedbackRingSize                = 4
	vtDefaultPendingMaxAge        uint64 = 6
	vtUnframedRetiredCap                 = 32
	vtResourceOwner                      = "virtual_texture"
)

// ErrInvalidVirtualTexture is wrapped by validation and configuration errors
// returned by [VirtualTextureCache], [VirtualTextureFeedbackPass],
// [NewImageVirtualTileProvider], and [NewVirtualTextureSamplePipeline].
var ErrInvalidVirtualTexture = errors.New("render3d: invalid virtual texture")

// ErrFeedbackBusy is returned by [VirtualTextureFeedbackPass.BeginPass] when
// every target slot in the feedback ring currently has an in-flight async
// readback so the caller can skip feedback for this frame without overwriting
// pending GPU readback data.
var ErrFeedbackBusy = errors.New("render3d: virtual texture feedback ring busy")

// VirtualTextureID identifies a virtual texture registered in a [VirtualTextureCache].
// Valid IDs are in [1, 255]; zero represents empty/background pixels in feedback buffers.
type VirtualTextureID uint16

// VirtualPageID uniquely addresses one tile at one mip level of one virtual texture.
type VirtualPageID struct {
	TextureID VirtualTextureID
	TileX     uint16
	TileY     uint16
	Mip       uint8
}

// VirtualPageRequest pairs a requested virtual page with its feedback screen-coverage
// weight (number of feedback pixels that referenced the page).
type VirtualPageRequest struct {
	Page   VirtualPageID
	Weight uint32
}

// VirtualTileProvider supplies RGBA8 pixel data (including border gutter texels)
// for a single virtual tile on demand.
//
// dst has length (tileSize + 2*borderPixels)^2 * 4, tightly packed top-row-first
// in the owning [VirtualTextureCache]'s RGBA8 pixel format.
type VirtualTileProvider interface {
	ReadTile(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dst []byte) error
}

// VirtualTileProviderFunc adapts a function to [VirtualTileProvider].
type VirtualTileProviderFunc func(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dst []byte) error

// ReadTile calls f(tileX, tileY, mip, tileSize, borderPixels, dst).
func (f VirtualTileProviderFunc) ReadTile(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dst []byte) error {
	return f(tileX, tileY, mip, tileSize, borderPixels, dst)
}

// ImageVirtualTileProvider serves virtual tiles and neighbor-clamped border
// texels from a CPU mip pyramid built from an [image.Image].
type ImageVirtualTileProvider struct {
	width    uint32
	height   uint32
	tileSize uint32
	srgb     bool
	mips     []imageVTMip
}

type imageVTMip struct {
	w, h   int
	pixels []byte
}

// NewImageVirtualTileProvider builds a full CPU mip pyramid from img ready to
// register in a [VirtualTextureCache] with tile size tileSize.
//
// img's width and height must be multiples of tileSize whose tile counts are
// powers of two in [1, 256]. When srgb is true, mip downsampling averages RGB
// channels in linear light before re-encoding sRGB.
func NewImageVirtualTileProvider(img image.Image, tileSize uint32, srgb bool) (*ImageVirtualTileProvider, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil image", ErrInvalidVirtualTexture)
	}
	if !isPowerOfTwoU32(tileSize) || tileSize < vtMinTileSize || tileSize > vtMaxTileSize {
		return nil, fmt.Errorf("%w: tileSize %d must be a power of two in [%d, %d]", ErrInvalidVirtualTexture, tileSize, vtMinTileSize, vtMaxTileSize)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: empty image bounds %v", ErrInvalidVirtualTexture, b)
	}
	if err := validateVirtualDims(uint32(w), uint32(h), tileSize); err != nil {
		return nil, err
	}
	buf, err := PixelBufferFromImageRGBA8(img)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidVirtualTexture, err)
	}
	tilesX := uint32(w) / tileSize
	tilesY := uint32(h) / tileSize
	mipCount := vtMipCount(tilesX, tilesY)
	mips := make([]imageVTMip, mipCount)
	curW, curH := w, h
	curPix := buf.Pixels
	for m := range mipCount {
		mips[m] = imageVTMip{w: curW, h: curH, pixels: curPix}
		if m+1 < mipCount {
			nextTX := max(tilesX>>(m+1), 1)
			nextTY := max(tilesY>>(m+1), 1)
			nextW := int(nextTX * tileSize)
			nextH := int(nextTY * tileSize)
			curPix = downsamplePixelsBox(curPix, curW, curH, nextW, nextH, 4, srgb)
			curW, curH = nextW, nextH
		}
	}
	return &ImageVirtualTileProvider{
		width:    uint32(w),
		height:   uint32(h),
		tileSize: tileSize,
		srgb:     srgb,
		mips:     mips,
	}, nil
}

// Desc returns the [VirtualTextureDesc] matching p's base dimensions.
func (p *ImageVirtualTileProvider) Desc(label string) VirtualTextureDesc {
	if p == nil {
		return VirtualTextureDesc{}
	}
	return VirtualTextureDesc{
		Label:  label,
		Width:  p.width,
		Height: p.height,
	}
}

// MipCount returns the number of tile mip levels stored in p.
func (p *ImageVirtualTileProvider) MipCount() int {
	if p == nil {
		return 0
	}
	return len(p.mips)
}

// ReadTile extracts tile (tileX, tileY) at mip together with borderPixels
// neighbor texels on every side (clamping at the outer virtual texture boundary).
func (p *ImageVirtualTileProvider) ReadTile(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dst []byte) error {
	if p == nil {
		return fmt.Errorf("%w: nil image tile provider", ErrInvalidVirtualTexture)
	}
	if tileSize != p.tileSize {
		return fmt.Errorf("%w: provider tileSize %d does not match cache tileSize %d", ErrInvalidVirtualTexture, p.tileSize, tileSize)
	}
	if int(mip) >= len(p.mips) {
		return fmt.Errorf("%w: mip %d out of range [0, %d)", ErrInvalidVirtualTexture, mip, len(p.mips))
	}
	level := p.mips[mip]
	slotSize := int(tileSize + 2*borderPixels)
	need := slotSize * slotSize * 4
	if len(dst) < need {
		return fmt.Errorf("%w: destination tile buffer has %d bytes, need %d", ErrInvalidVirtualTexture, len(dst), need)
	}
	baseX := int(tileX)*int(tileSize) - int(borderPixels)
	baseY := int(tileY)*int(tileSize) - int(borderPixels)
	rowBytes := level.w * 4
	for py := range slotSize {
		sy := min(max(baseY+py, 0), level.h-1)
		srcRow := sy * rowBytes
		dstRow := py * slotSize * 4
		for px := range slotSize {
			sx := min(max(baseX+px, 0), level.w-1)
			s := srcRow + sx*4
			d := dstRow + px*4
			dst[d+0] = level.pixels[s+0]
			dst[d+1] = level.pixels[s+1]
			dst[d+2] = level.pixels[s+2]
			dst[d+3] = level.pixels[s+3]
		}
	}
	return nil
}

// VirtualTextureOptions configures [NewVirtualTextureCache].
type VirtualTextureOptions struct {
	// Label prefixes GPU resource debug labels (defaults to "render3d.virtual_texture").
	Label string
	// TileSize sets the usable tile width/height in texels (power of two in [8, 512]; 0 defaults to 128).
	TileSize uint32
	// BorderPixels sets the gutter border width on each tile edge for bilinear filtering (0 defaults to 2; set Negative/NoBorder via DisableBorder if 0 border is explicitly desired).
	BorderPixels uint32
	// DisableBorder explicitly sets BorderPixels to 0 instead of applying the default 2-texel border.
	DisableBorder bool
	// CacheCols sets the physical atlas column count in [1, 255] (0 defaults to 8).
	CacheCols uint32
	// CacheRows sets the physical atlas row count in [1, 255] (0 defaults to 8).
	CacheRows uint32
	// Format sets the physical atlas texture format ([gpu.FormatUndefined] defaults to [gpu.FormatRGBA8Unorm]; supports [gpu.FormatRGBA8Unorm] and [gpu.FormatRGBA8UnormSRGB]).
	Format gpu.TextureFormat
	// MaxUploadsPerFrame sets the default tile upload budget for [VirtualTextureCache.ProcessUploads] (<= 0 defaults to 8).
	MaxUploadsPerFrame int
	// Retained keeps CPU copies of GPU resources so NSGo restores them across device loss.
	Retained bool
}

// Validate checks opts and returns a normalized copy with defaults populated.
// Every error wraps [ErrInvalidVirtualTexture].
func (o VirtualTextureOptions) Validate() (VirtualTextureOptions, error) {
	out := o
	if out.Label == "" {
		out.Label = "render3d.virtual_texture"
	}
	if out.TileSize == 0 {
		out.TileSize = DefaultVirtualTextureTileSize
	}
	if !isPowerOfTwoU32(out.TileSize) || out.TileSize < vtMinTileSize || out.TileSize > vtMaxTileSize {
		return out, fmt.Errorf("%w: TileSize %d must be a power of two in [%d, %d]", ErrInvalidVirtualTexture, out.TileSize, vtMinTileSize, vtMaxTileSize)
	}
	if out.DisableBorder {
		out.BorderPixels = 0
	} else if out.BorderPixels == 0 {
		out.BorderPixels = DefaultVirtualTextureBorderPixels
	}
	if out.BorderPixels > out.TileSize/2 {
		return out, fmt.Errorf("%w: BorderPixels %d exceeds TileSize/2 (%d)", ErrInvalidVirtualTexture, out.BorderPixels, out.TileSize/2)
	}
	if out.CacheCols == 0 {
		out.CacheCols = DefaultVirtualTextureCacheCols
	}
	if out.CacheRows == 0 {
		out.CacheRows = DefaultVirtualTextureCacheRows
	}
	if out.CacheCols > vtMaxCacheGridDim || out.CacheRows > vtMaxCacheGridDim {
		return out, fmt.Errorf("%w: cache grid %dx%d exceeds maximum %dx%d", ErrInvalidVirtualTexture, out.CacheCols, out.CacheRows, vtMaxCacheGridDim, vtMaxCacheGridDim)
	}
	if out.Format == gpu.FormatUndefined {
		out.Format = gpu.FormatRGBA8Unorm
	}
	if out.Format != gpu.FormatRGBA8Unorm && out.Format != gpu.FormatRGBA8UnormSRGB {
		return out, fmt.Errorf("%w: unsupported physical atlas format %s (expected RGBA8Unorm or RGBA8UnormSRGB)", ErrInvalidVirtualTexture, out.Format)
	}
	if out.MaxUploadsPerFrame <= 0 {
		out.MaxUploadsPerFrame = DefaultVirtualTextureMaxUploadsPerFrame
	}
	return out, nil
}

// VirtualTextureDesc describes one virtual texture registered inside a [VirtualTextureCache].
type VirtualTextureDesc struct {
	// Label optionally names the virtual texture's page table texture.
	Label string
	// Width and Height are the virtual dimensions in texels at mip 0.
	// Each must be TileSize * a power of two in [1, 256].
	Width  uint32
	Height uint32
}

// VirtualTextureUploadStats summarizes one [VirtualTextureCache.ProcessUploads]
// (or [RuntimeVirtualTexture.ProcessBakes]) batch.
type VirtualTextureUploadStats struct {
	Uploads          int
	Evictions        int
	InPlaceUpdates   int
	PendingRemaining int
	PageTablesSynced int
}

// VirtualTextureStats reports live cache occupancy and cumulative streaming counters.
type VirtualTextureStats struct {
	TotalSlots         int
	UsedSlots          int
	PinnedSlots        int
	PendingRequests    int
	TotalUploads       uint64
	TotalEvictions     uint64
	RegisteredTextures int
	AtlasBytes         uint64
	PageTableBytes     uint64
}

type vtSlot struct {
	col      uint16
	row      uint16
	occupied bool
	pinned   bool
	dirty    bool
	page     VirtualPageID
	lruPrev  int
	lruNext  int
}

type vtPendingEntry struct {
	page      VirtualPageID
	weight    uint32
	lastFrame uint64
	inPlace   bool
}

type vtRegistered struct {
	id             VirtualTextureID
	desc           VirtualTextureDesc
	tilesX         uint32
	tilesY         uint32
	mipLevels      uint32
	provider       VirtualTileProvider
	onSlotUploaded func(page VirtualPageID, col, row uint16)
	rootSlot       int
	pageTableTex   *gpu.Texture
	pageTableScope *core.Scope
	pageTableTrack uint64
	pageTableBytes uint64
	ptMips         [][]byte
	ptPrevMips     [][]byte
	pageTableDirty bool
	sampleBG       *gpu.BindGroup
	sampleBGScope  *core.Scope
}

type vtRetiredItem struct {
	buf       *gpu.Buffer
	tex       *gpu.Texture
	bindGroup *gpu.BindGroup
	pipe      *gpu.Pipeline
	trackID   uint64
	scope     *core.Scope
}

func (r *vtRetiredItem) dispose() error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.pipe != nil {
		err = errors.Join(err, r.pipe.Close())
		r.pipe = nil
	}
	if r.bindGroup != nil {
		err = errors.Join(err, r.bindGroup.Close())
		r.bindGroup = nil
	}
	if r.tex != nil {
		err = errors.Join(err, r.tex.Close())
		r.tex = nil
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
		r.buf = nil
	}
	if r.scope != nil {
		disposeScope(r.scope)
		r.scope = nil
	}
	return err
}

// VirtualTextureCache manages a fixed-size physical page-cache atlas with tile
// borders, per-virtual-texture multi-mip indirection page tables, LRU page
// eviction, permanently pinned coarsest-mip fallback tiles, and demand tile
// uploads via [gpu.Device.WriteTextureRegion].
//
// Call [VirtualTextureCache.BeginFrame] once per frame to reset the dynamic
// uniform ring cursor and dispose GPU objects retired during earlier frames.
// All GPU resources are tracked under owner "virtual_texture" in [Resources]
// and released idempotently on [VirtualTextureCache.Close] or owning scope disposal.
type VirtualTextureCache struct {
	dev        *gpu.Device
	baseScope  *core.Scope
	opts       VirtualTextureOptions
	slotSize   uint32
	atlasW     uint32
	atlasH     uint32
	atlasBytes uint64

	physicalAtlas *gpu.Texture
	atlasSampler  *GPUSampler
	ptSampler     *GPUSampler
	sampleLayout  *gpu.BindGroupLayout
	tracked       trackedResourceSet

	// Dynamic-offset uniform ring buffer for VirtualTextureCache.BindForDraw / DrawMesh.
	uniformStride  uint32
	uniformCap     uint32
	uniformCursor  uint32
	uniformBuf     *gpu.Buffer
	uniformScope   *core.Scope
	uniformTrackID uint64
	frameStarted   bool
	retired        []vtRetiredItem

	// Physical slot array & intrusive LRU list (only non-pinned occupied slots live in LRU).
	slots       []vtSlot
	freeSlots   []int
	lruHead     int // most recently used
	lruTail     int // least recently used
	usedSlots   int
	pinnedSlots int

	resident map[VirtualPageID]int
	pending  map[VirtualPageID]vtPendingEntry
	textures map[VirtualTextureID]*vtRegistered
	nextID   VirtualTextureID

	frameCounter   uint64
	totalUploads   uint64
	totalEvictions uint64
	tileScratch    []byte
	uniformScratch [VirtualTextureDrawUniformSize]byte
	closed         bool
}

// NewVirtualTextureCache creates a fixed-size physical page-cache atlas and
// sampling infrastructure on dev, owned by cx.
func NewVirtualTextureCache(cx *core.Scope, dev *gpu.Device, opts VirtualTextureOptions) (*VirtualTextureCache, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVirtualTexture)
	}
	norm, err := opts.Validate()
	if err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !dev.SupportsFormat(norm.Format) {
		return nil, fmt.Errorf("%w: device does not support physical atlas format %s", ErrInvalidVirtualTexture, norm.Format)
	}
	slotSize := norm.TileSize + 2*norm.BorderPixels
	atlasW := norm.CacheCols * slotSize
	atlasH := norm.CacheRows * slotSize
	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim > 0 && (atlasW > maxDim || atlasH > maxDim) {
		return nil, fmt.Errorf("%w: physical atlas %dx%d exceeds device MaxTextureDimension2D (%d)", ErrInvalidVirtualTexture, atlasW, atlasH, maxDim)
	}

	baseScope := runChildScope(cx)
	totalSlots := int(norm.CacheCols * norm.CacheRows)
	slots := make([]vtSlot, totalSlots)
	freeSlots := make([]int, totalSlots)
	for i := range totalSlots {
		slots[i] = vtSlot{
			col:     uint16(uint32(i) % norm.CacheCols),
			row:     uint16(uint32(i) / norm.CacheCols),
			lruPrev: -1,
			lruNext: -1,
		}
		// Reverse order so popping from the tail hands out slots 0, 1, 2, ... deterministically.
		freeSlots[totalSlots-1-i] = i
	}

	c := &VirtualTextureCache{
		dev:           dev,
		baseScope:     baseScope,
		opts:          norm,
		slotSize:      slotSize,
		atlasW:        atlasW,
		atlasH:        atlasH,
		atlasBytes:    norm.Format.ByteSize(atlasW, atlasH),
		uniformStride: vtUniformStride(dev, VirtualTextureDrawUniformSize),
		slots:         slots,
		freeSlots:     freeSlots,
		lruHead:       -1,
		lruTail:       -1,
		resident:      make(map[VirtualPageID]int, totalSlots),
		pending:       make(map[VirtualPageID]vtPendingEntry, totalSlots),
		textures:      make(map[VirtualTextureID]*vtRegistered, 4),
		nextID:        1,
		tileScratch:   make([]byte, int(slotSize)*int(slotSize)*4),
	}

	fail := func(err error) (*VirtualTextureCache, error) {
		_ = c.Close()
		return nil, err
	}

	runInScope(baseScope, func() {
		c.physicalAtlas, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     norm.Label + ".physical_atlas",
			Dimension: gpu.Dim2D,
			Width:     atlasW,
			Height:    atlasH,
			MipLevels: 1,
			Format:    norm.Format,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  norm.Retained,
		})
		if err != nil {
			return
		}
		c.tracked.add(baseScope, GPUResource{
			Label:  norm.Label + ".physical_atlas",
			Kind:   GPUResourceTexture,
			Bytes:  c.atlasBytes,
			Format: norm.Format.String(),
			Owner:  vtResourceOwner,
		})

		atlasSampOpts := SamplerLinearClamp()
		atlasSampOpts.Label = norm.Label + ".atlas_sampler"
		atlasSampOpts.MipmapFilter = gpu.FilterNearest
		atlasSampOpts.Retained = norm.Retained
		c.atlasSampler, err = NewGPUSampler(baseScope, dev, atlasSampOpts)
		if err != nil {
			return
		}

		ptSampOpts := SamplerNearestClamp()
		ptSampOpts.Label = norm.Label + ".page_table_sampler"
		ptSampOpts.Retained = norm.Retained
		c.ptSampler, err = NewGPUSampler(baseScope, dev, ptSampOpts)
		if err != nil {
			return
		}

		c.sampleLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: norm.Label + ".sample_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		return fail(err)
	}

	if err := c.allocUniformRing(vtDefaultDrawUniformSlots, false); err != nil {
		return fail(err)
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				c.closed = true
			})
		})
	}
	return c, nil
}

func vtUniformStride(dev *gpu.Device, minBytes uint32) uint32 {
	align := uint32(256)
	if dev != nil {
		if lim := dev.Limits().MinUniformBufferAlignment; lim > align {
			align = lim
		}
	}
	return uint32(alignUpUint64(uint64(minBytes), uint64(align)))
}

func (c *VirtualTextureCache) allocUniformRing(slots uint32, retireOld bool) error {
	ringScope := runChildScope(c.baseScope)
	bufSize := uint64(c.uniformStride) * uint64(slots)
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = c.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    c.opts.Label + ".draw_uniforms",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: c.opts.Retained,
		})
		if err == nil {
			trackID = trackGPUResource(ringScope, GPUResource{
				Label: c.opts.Label + ".draw_uniforms",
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

	// Rebuild per-VT sample bind groups to reference the new ring buffer, retiring old ones.
	type rebuiltBG struct {
		vt    *vtRegistered
		bg    *gpu.BindGroup
		scope *core.Scope
	}
	rebuilt := make([]rebuiltBG, 0, len(c.textures))
	for _, vt := range c.textures {
		bg, bgScope, bgErr := c.createSampleBindGroup(vt, buf)
		if bgErr != nil {
			for _, rb := range rebuilt {
				_ = rb.bg.Close()
				disposeScope(rb.scope)
			}
			untrackGPUResource(trackID)
			_ = buf.Close()
			disposeScope(ringScope)
			return bgErr
		}
		rebuilt = append(rebuilt, rebuiltBG{vt: vt, bg: bg, scope: bgScope})
	}

	if retireOld && (c.uniformBuf != nil || c.uniformScope != nil) {
		c.retireItem(vtRetiredItem{
			buf:     c.uniformBuf,
			trackID: c.uniformTrackID,
			scope:   c.uniformScope,
		})
	}
	c.uniformBuf = buf
	c.uniformScope = ringScope
	c.uniformTrackID = trackID
	c.uniformCap = slots
	c.uniformCursor = 0

	for _, rb := range rebuilt {
		if retireOld && (rb.vt.sampleBG != nil || rb.vt.sampleBGScope != nil) {
			c.retireItem(vtRetiredItem{
				bindGroup: rb.vt.sampleBG,
				scope:     rb.vt.sampleBGScope,
			})
		}
		rb.vt.sampleBG = rb.bg
		rb.vt.sampleBGScope = rb.scope
	}
	return nil
}

func (c *VirtualTextureCache) createSampleBindGroup(vt *vtRegistered, uniformBuf *gpu.Buffer) (*gpu.BindGroup, *core.Scope, error) {
	bgScope := runChildScope(c.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(bgScope, func() {
		bg, err = c.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  vt.desc.Label + ".sample_bg",
			Layout: c.sampleLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: uniformBuf, Size: VirtualTextureDrawUniformSize},
				{Binding: 1, Texture: c.physicalAtlas},
				{Binding: 2, Sampler: c.atlasSampler.Sampler()},
				{Binding: 3, Texture: vt.pageTableTex},
				{Binding: 4, Sampler: c.ptSampler.Sampler()},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, nil, err
	}
	return bg, bgScope, nil
}

func (c *VirtualTextureCache) retireItem(item vtRetiredItem) {
	c.retired = append(c.retired, item)
	if !c.frameStarted && len(c.retired) > vtUnframedRetiredCap {
		drop := len(c.retired) - vtUnframedRetiredCap
		for i := range drop {
			_ = c.retired[i].dispose()
		}
		copy(c.retired, c.retired[drop:])
		for i := len(c.retired) - drop; i < len(c.retired); i++ {
			c.retired[i] = vtRetiredItem{}
		}
		c.retired = c.retired[:vtUnframedRetiredCap]
	}
}

func (c *VirtualTextureCache) flushRetired() error {
	var err error
	for i := range c.retired {
		err = errors.Join(err, c.retired[i].dispose())
		c.retired[i] = vtRetiredItem{}
	}
	c.retired = c.retired[:0]
	return err
}

// BeginFrame marks the start of a new frame: resets the dynamic uniform ring
// cursor, expires stale non-in-place pending tile requests, and disposes GPU
// resources retired by earlier frames.
func (c *VirtualTextureCache) BeginFrame() {
	if c == nil || c.closed {
		return
	}
	c.frameStarted = true
	c.uniformCursor = 0
	c.frameCounter++
	c.pruneStalePending()
	_ = c.flushRetired()
}

// ClearPending drops all queued non-in-place streaming page requests (for
// example on a camera cut or teleport) while preserving in-place dirty
// re-uploads for already-resident pages.
func (c *VirtualTextureCache) ClearPending() {
	if c == nil || c.closed {
		return
	}
	for page, entry := range c.pending {
		if !entry.inPlace {
			delete(c.pending, page)
		}
	}
}

func (c *VirtualTextureCache) pruneStalePending() {
	for page, entry := range c.pending {
		if entry.inPlace {
			continue
		}
		if c.frameCounter > entry.lastFrame && c.frameCounter-entry.lastFrame > vtDefaultPendingMaxAge {
			delete(c.pending, page)
		}
	}
}

// RegisterVirtualTexture registers a virtual texture backed by provider,
// allocates its multi-mip indirection page table, and immediately uploads and
// permanently pins its coarsest 1x1 root tile so sampling never yields black
// squares while higher-resolution tiles stream in.
//
// Because root-tile and page-table uploads issue [gpu.Device.WriteTextureRegion]
// (queued into frame.Ops before render passes), call RegisterVirtualTexture
// between frame submissions rather than between two passes in the same
// unsubmitted encoder.
func (c *VirtualTextureCache) RegisterVirtualTexture(desc VirtualTextureDesc, provider VirtualTileProvider) (VirtualTextureID, error) {
	return c.registerVirtualTextureHook(desc, provider, nil)
}

func (c *VirtualTextureCache) registerVirtualTextureHook(desc VirtualTextureDesc, provider VirtualTileProvider, onUpload func(page VirtualPageID, col, row uint16)) (VirtualTextureID, error) {
	if !c.Valid() {
		return 0, fmt.Errorf("%w: cache is closed or invalid", ErrInvalidVirtualTexture)
	}
	if provider == nil {
		return 0, fmt.Errorf("%w: nil tile provider", ErrInvalidVirtualTexture)
	}
	if err := validateVirtualDims(desc.Width, desc.Height, c.opts.TileSize); err != nil {
		return 0, err
	}
	if len(c.textures) >= MaxVirtualTextures {
		return 0, fmt.Errorf("%w: maximum registered virtual textures (%d) reached", ErrInvalidVirtualTexture, MaxVirtualTextures)
	}
	if c.pinnedSlots >= len(c.slots) {
		return 0, fmt.Errorf("%w: physical cache has no unpinned slot available for root tile", ErrInvalidVirtualTexture)
	}

	id, ok := c.allocID()
	if !ok {
		return 0, fmt.Errorf("%w: no virtual texture IDs available", ErrInvalidVirtualTexture)
	}
	if desc.Label == "" {
		desc.Label = fmt.Sprintf("%s.vt%d", c.opts.Label, id)
	}

	tilesX := desc.Width / c.opts.TileSize
	tilesY := desc.Height / c.opts.TileSize
	mipLevels := vtMipCount(tilesX, tilesY)
	maxMip := uint8(mipLevels - 1)

	// Read root tile first before mutating cache slots or allocating GPU state.
	if err := provider.ReadTile(0, 0, maxMip, c.opts.TileSize, c.opts.BorderPixels, c.tileScratch); err != nil {
		return 0, fmt.Errorf("%w: root tile read failed: %v", ErrInvalidVirtualTexture, err)
	}

	ptScope := runChildScope(c.baseScope)
	var (
		ptTex   *gpu.Texture
		ptTrack uint64
		err     error
	)
	ptBytes := mipChainByteSize(tilesX, tilesY, mipLevels, gpu.FormatRGBA8Unorm)
	runInScope(ptScope, func() {
		ptTex, err = c.dev.CreateTexture(ptScope, gpu.TextureDesc{
			Label:     desc.Label + ".page_table",
			Dimension: gpu.Dim2D,
			Width:     tilesX,
			Height:    tilesY,
			MipLevels: mipLevels,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  c.opts.Retained,
		})
		if err == nil {
			ptTrack = trackGPUResource(ptScope, GPUResource{
				Label:  desc.Label + ".page_table",
				Kind:   GPUResourceTexture,
				Bytes:  ptBytes,
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  vtResourceOwner,
			})
		}
	})
	if err != nil {
		disposeScope(ptScope)
		return 0, err
	}

	ptMips := make([][]byte, mipLevels)
	ptPrev := make([][]byte, mipLevels)
	for m := range mipLevels {
		mw, mh := vtTilesAtMip(tilesX, tilesY, uint8(m))
		sz := int(mw * mh * 4)
		ptMips[m] = make([]byte, sz)
		ptPrev[m] = make([]byte, sz)
	}

	vt := &vtRegistered{
		id:             id,
		desc:           desc,
		tilesX:         tilesX,
		tilesY:         tilesY,
		mipLevels:      mipLevels,
		provider:       provider,
		onSlotUploaded: onUpload,
		rootSlot:       -1,
		pageTableTex:   ptTex,
		pageTableScope: ptScope,
		pageTableTrack: ptTrack,
		pageTableBytes: ptBytes,
		ptMips:         ptMips,
		ptPrevMips:     ptPrev,
		pageTableDirty: true,
	}

	bg, bgScope, err := c.createSampleBindGroup(vt, c.uniformBuf)
	if err != nil {
		untrackGPUResource(ptTrack)
		_ = ptTex.Close()
		disposeScope(ptScope)
		return 0, err
	}
	vt.sampleBG = bg
	vt.sampleBGScope = bgScope

	// Acquire a physical slot (evicting an unpinned LRU slot if full) and pin root tile.
	slotIdx, evicted := c.acquireSlot()
	if slotIdx < 0 {
		_ = bg.Close()
		disposeScope(bgScope)
		untrackGPUResource(ptTrack)
		_ = ptTex.Close()
		disposeScope(ptScope)
		return 0, fmt.Errorf("%w: failed to acquire slot for root tile", ErrInvalidVirtualTexture)
	}
	if evicted {
		c.totalEvictions++
	}

	rootPage := VirtualPageID{TextureID: id, TileX: 0, TileY: 0, Mip: maxMip}
	slot := &c.slots[slotIdx]
	slot.occupied = true
	slot.pinned = true
	slot.dirty = false
	slot.page = rootPage
	slot.lruPrev = -1
	slot.lruNext = -1
	c.usedSlots++
	c.pinnedSlots++
	c.resident[rootPage] = slotIdx
	vt.rootSlot = slotIdx
	c.textures[id] = vt

	c.uploadSlotPixels(slot.col, slot.row, c.tileScratch)
	if onUpload != nil {
		onUpload(rootPage, slot.col, slot.row)
	}
	c.totalUploads++

	// Sync this VT's page table (and any VT whose slot was evicted to make room).
	c.syncDirtyPageTables(true)
	return id, nil
}

// UnregisterVirtualTexture removes id from c, frees all physical cache slots it
// occupied (including its pinned root slot), cancels pending requests for id,
// and retires its page-table texture and bind group until [VirtualTextureCache.BeginFrame]
// or [VirtualTextureCache.Close].
func (c *VirtualTextureCache) UnregisterVirtualTexture(id VirtualTextureID) error {
	if !c.Valid() {
		return fmt.Errorf("%w: cache is closed or invalid", ErrInvalidVirtualTexture)
	}
	vt, ok := c.textures[id]
	if !ok {
		return fmt.Errorf("%w: virtual texture %d is not registered", ErrInvalidVirtualTexture, id)
	}

	for idx := range c.slots {
		s := &c.slots[idx]
		if !s.occupied || s.page.TextureID != id {
			continue
		}
		delete(c.resident, s.page)
		if s.pinned {
			c.pinnedSlots--
		} else {
			c.lruRemove(idx)
		}
		s.occupied = false
		s.pinned = false
		s.dirty = false
		s.page = VirtualPageID{}
		c.usedSlots--
		c.freeSlots = append(c.freeSlots, idx)
	}

	for page := range c.pending {
		if page.TextureID == id {
			delete(c.pending, page)
		}
	}

	delete(c.textures, id)

	if vt.sampleBG != nil || vt.sampleBGScope != nil {
		c.retireItem(vtRetiredItem{
			bindGroup: vt.sampleBG,
			scope:     vt.sampleBGScope,
		})
		vt.sampleBG = nil
		vt.sampleBGScope = nil
	}
	if vt.pageTableTex != nil || vt.pageTableScope != nil {
		c.retireItem(vtRetiredItem{
			tex:     vt.pageTableTex,
			trackID: vt.pageTableTrack,
			scope:   vt.pageTableScope,
		})
		vt.pageTableTex = nil
		vt.pageTableScope = nil
		vt.pageTableTrack = 0
	}
	return nil
}

func (c *VirtualTextureCache) allocID() (VirtualTextureID, bool) {
	for range MaxVirtualTextures {
		cand := c.nextID
		if cand == 0 || cand > MaxVirtualTextures {
			cand = 1
		}
		c.nextID = cand + 1
		if c.nextID > MaxVirtualTextures {
			c.nextID = 1
		}
		if _, exists := c.textures[cand]; !exists {
			return cand, true
		}
	}
	return 0, false
}

// RequestPages submits demanded virtual pages (from GPU feedback readback or
// explicit caller logic) to the cache. Resident pages are touched in LRU order
// (along with any resident coarser ancestors), while non-resident pages are
// queued for upload by [VirtualTextureCache.ProcessUploads].
func (c *VirtualTextureCache) RequestPages(requests []VirtualPageRequest) {
	if !c.Valid() || len(requests) == 0 {
		return
	}
	c.frameCounter++
	c.pruneStalePending()
	frame := c.frameCounter
	for _, req := range requests {
		vt, ok := c.textures[req.Page.TextureID]
		if !ok || !vt.validPage(req.Page) {
			continue
		}
		w := req.Weight
		if w == 0 {
			w = 1
		}
		if idx, resident := c.resident[req.Page]; resident {
			if !c.slots[idx].pinned {
				c.lruMoveToHead(idx)
			}
			// Keep resident coarser ancestors warm so fallback chains stay intact.
			c.touchResidentAncestors(vt, req.Page)
			if c.slots[idx].dirty {
				prev := c.pending[req.Page]
				prev.page = req.Page
				prev.weight += w
				prev.lastFrame = frame
				prev.inPlace = true
				c.pending[req.Page] = prev
			}
			continue
		}
		c.touchResidentAncestors(vt, req.Page)
		prev := c.pending[req.Page]
		prev.page = req.Page
		prev.weight += w
		prev.lastFrame = frame
		c.pending[req.Page] = prev
	}
}

func (c *VirtualTextureCache) touchResidentAncestors(vt *vtRegistered, page VirtualPageID) {
	tx, ty := page.TileX, page.TileY
	for m := uint32(page.Mip) + 1; m+1 < vt.mipLevels; m++ {
		mw, mh := vtTilesAtMip(vt.tilesX, vt.tilesY, uint8(m))
		tx = min(tx>>1, uint16(mw-1))
		ty = min(ty>>1, uint16(mh-1))
		anc := VirtualPageID{TextureID: page.TextureID, TileX: tx, TileY: ty, Mip: uint8(m)}
		if idx, ok := c.resident[anc]; ok && !c.slots[idx].pinned {
			c.lruMoveToHead(idx)
		}
	}
}

// InvalidatePage marks a resident page dirty and queues it for in-place
// re-upload on the next [VirtualTextureCache.ProcessUploads] without causing
// black squares or evicting its physical slot prematurely. Returns true if page
// was currently resident.
func (c *VirtualTextureCache) InvalidatePage(page VirtualPageID) bool {
	if !c.Valid() {
		return false
	}
	idx, ok := c.resident[page]
	if !ok {
		return false
	}
	c.slots[idx].dirty = true
	c.frameCounter++
	prev := c.pending[page]
	prev.page = page
	if prev.weight == 0 {
		prev.weight = 1
	}
	prev.lastFrame = c.frameCounter
	prev.inPlace = true
	c.pending[page] = prev
	return true
}

// InvalidateTexture marks every resident page belonging to id (including its
// pinned root tile) dirty for in-place re-upload and returns the number of
// invalidated resident pages.
func (c *VirtualTextureCache) InvalidateTexture(id VirtualTextureID) int {
	if !c.Valid() {
		return 0
	}
	if _, ok := c.textures[id]; !ok {
		return 0
	}
	count := 0
	for idx := range c.slots {
		s := &c.slots[idx]
		if !s.occupied || s.page.TextureID != id {
			continue
		}
		if c.InvalidatePage(s.page) {
			count++
		}
	}
	return count
}

// ProcessUploads streams up to maxUploads pending tiles (defaulting to
// [VirtualTextureOptions.MaxUploadsPerFrame] when <= 0), prioritizing in-place
// dirty updates first, then newest frame requests, then coarser mips within the
// same frame for smooth progressive refinement, and finally highest screen-space
// coverage weight. Evicted non-pinned LRU slots immediately fall back to their
// finest resident ancestor in the page table before physical atlas pixels are
// overwritten.
//
// ProcessUploads writes tile and page-table data via [gpu.Device.WriteTextureRegion]
// (which executes in frame.Ops ahead of passes in the next submission) and never
// calls dev.Submit. Call it between frame submissions before recording passes
// that sample the cache—not between two passes in the same unsubmitted encoder.
func (c *VirtualTextureCache) ProcessUploads(maxUploads int) (VirtualTextureUploadStats, error) {
	if !c.Valid() {
		return VirtualTextureUploadStats{}, fmt.Errorf("%w: cache is closed or invalid", ErrInvalidVirtualTexture)
	}
	if maxUploads <= 0 {
		maxUploads = c.opts.MaxUploadsPerFrame
	}
	c.pruneStalePending()
	if len(c.pending) == 0 {
		synced := c.syncDirtyPageTables(false)
		return VirtualTextureUploadStats{PageTablesSynced: synced}, nil
	}

	queue := make([]vtPendingEntry, 0, len(c.pending))
	for _, entry := range c.pending {
		queue = append(queue, entry)
	}
	slices.SortFunc(queue, func(a, b vtPendingEntry) int {
		// Re-uploading dirty resident tiles (including pinned roots) goes first.
		if a.inPlace != b.inPlace {
			if a.inPlace {
				return -1
			}
			return 1
		}
		// Newest frame requests always outrank older frames so camera cuts/pans
		// never get starved by stale coarse requests.
		if d := cmp.Compare(b.lastFrame, a.lastFrame); d != 0 {
			return d
		}
		// Within the same frame, stream coarser mips first for smooth fallback.
		if d := cmp.Compare(b.page.Mip, a.page.Mip); d != 0 {
			return d
		}
		// Higher pixel coverage weight first.
		if d := cmp.Compare(b.weight, a.weight); d != 0 {
			return d
		}
		if d := cmp.Compare(a.page.TextureID, b.page.TextureID); d != 0 {
			return d
		}
		if d := cmp.Compare(a.page.TileY, b.page.TileY); d != 0 {
			return d
		}
		return cmp.Compare(a.page.TileX, b.page.TileX)
	})

	var (
		stats    VirtualTextureUploadStats
		firstErr error
	)
	for _, entry := range queue {
		if stats.Uploads >= maxUploads {
			break
		}
		vt, ok := c.textures[entry.page.TextureID]
		if !ok || !vt.validPage(entry.page) {
			delete(c.pending, entry.page)
			continue
		}

		// Case 1: Page is already resident.
		if existingIdx, ok := c.resident[entry.page]; ok {
			slot := &c.slots[existingIdx]
			if !slot.dirty {
				delete(c.pending, entry.page)
				continue
			}
			if err := vt.provider.ReadTile(entry.page.TileX, entry.page.TileY, entry.page.Mip, c.opts.TileSize, c.opts.BorderPixels, c.tileScratch); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			c.uploadSlotPixels(slot.col, slot.row, c.tileScratch)
			if vt.onSlotUploaded != nil {
				vt.onSlotUploaded(entry.page, slot.col, slot.row)
			}
			slot.dirty = false
			if !slot.pinned {
				c.lruMoveToHead(existingIdx)
			}
			delete(c.pending, entry.page)
			stats.Uploads++
			stats.InPlaceUpdates++
			c.totalUploads++
			continue
		}

		// Case 2: Page is not resident — verify an available or evictable slot exists.
		if len(c.freeSlots) == 0 && c.lruTail < 0 {
			break
		}
		if err := vt.provider.ReadTile(entry.page.TileX, entry.page.TileY, entry.page.Mip, c.opts.TileSize, c.opts.BorderPixels, c.tileScratch); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		slotIdx, evicted := c.acquireSlot()
		if slotIdx < 0 {
			break
		}
		if evicted {
			stats.Evictions++
			c.totalEvictions++
		}
		slot := &c.slots[slotIdx]
		slot.occupied = true
		slot.pinned = false
		slot.dirty = false
		slot.page = entry.page
		c.usedSlots++
		c.resident[entry.page] = slotIdx
		c.lruInsertHead(slotIdx)

		c.uploadSlotPixels(slot.col, slot.row, c.tileScratch)
		if vt.onSlotUploaded != nil {
			vt.onSlotUploaded(entry.page, slot.col, slot.row)
		}
		vt.pageTableDirty = true
		delete(c.pending, entry.page)
		stats.Uploads++
		c.totalUploads++
	}

	stats.PendingRemaining = len(c.pending)
	stats.PageTablesSynced = c.syncDirtyPageTables(false)
	return stats, firstErr
}

func (c *VirtualTextureCache) acquireSlot() (slotIdx int, evicted bool) {
	if n := len(c.freeSlots); n > 0 {
		slotIdx = c.freeSlots[n-1]
		c.freeSlots = c.freeSlots[:n-1]
		return slotIdx, false
	}
	if c.lruTail < 0 {
		return -1, false
	}
	victim := c.lruTail
	c.lruRemove(victim)
	s := &c.slots[victim]
	oldPage := s.page
	delete(c.resident, oldPage)
	delete(c.pending, oldPage)
	if oldVT, ok := c.textures[oldPage.TextureID]; ok {
		oldVT.pageTableDirty = true
	}
	s.occupied = false
	s.pinned = false
	s.dirty = false
	s.page = VirtualPageID{}
	c.usedSlots--
	return victim, true
}

func (c *VirtualTextureCache) uploadSlotPixels(col, row uint16, pixels []byte) {
	c.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    c.physicalAtlas,
		MipLevel:   0,
		ArrayLayer: 0,
		OriginX:    uint32(col) * c.slotSize,
		OriginY:    uint32(row) * c.slotSize,
		Width:      c.slotSize,
		Height:     c.slotSize,
	}, pixels, gpu.DataLayout{
		BytesPerRow:  c.slotSize * 4,
		RowsPerImage: c.slotSize,
	})
}

func (c *VirtualTextureCache) syncDirtyPageTables(forceAll bool) int {
	synced := 0
	for _, vt := range c.textures {
		if !vt.pageTableDirty {
			continue
		}
		c.rebuildAndUploadPageTable(vt, forceAll)
		vt.pageTableDirty = false
		synced++
	}
	return synced
}

// rebuildAndUploadPageTable propagates resident slots top-down from coarsest
// pinned root (maxMip) to mip 0 so every non-resident page points to its finest
// resident coarser ancestor (guaranteeing zero black squares) and uploads
// changed mip levels via WriteTextureRegion.
func (c *VirtualTextureCache) rebuildAndUploadPageTable(vt *vtRegistered, forceUpload bool) {
	maxMip := int(vt.mipLevels) - 1
	rootSlot := &c.slots[vt.rootSlot]

	// Mip maxMip is always 1x1 and permanently pinned.
	rootBuf := vt.ptMips[maxMip]
	rootBuf[0] = uint8(rootSlot.col)
	rootBuf[1] = uint8(rootSlot.row)
	rootBuf[2] = uint8(maxMip)
	rootBuf[3] = 255

	for m := maxMip - 1; m >= 0; m-- {
		mw, mh := vtTilesAtMip(vt.tilesX, vt.tilesY, uint8(m))
		pw, ph := vtTilesAtMip(vt.tilesX, vt.tilesY, uint8(m+1))
		dst := vt.ptMips[m]
		parent := vt.ptMips[m+1]
		for ty := range mh {
			py := min(ty>>1, ph-1)
			parentRow := int(py*pw) * 4
			dstRow := int(ty*mw) * 4
			for tx := range mw {
				page := VirtualPageID{TextureID: vt.id, TileX: uint16(tx), TileY: uint16(ty), Mip: uint8(m)}
				d := dstRow + int(tx)*4
				if idx, ok := c.resident[page]; ok {
					s := &c.slots[idx]
					dst[d+0] = uint8(s.col)
					dst[d+1] = uint8(s.row)
					dst[d+2] = uint8(m)
					dst[d+3] = 255
				} else {
					px := min(tx>>1, pw-1)
					p := parentRow + int(px)*4
					dst[d+0] = parent[p+0]
					dst[d+1] = parent[p+1]
					dst[d+2] = parent[p+2]
					dst[d+3] = parent[p+3]
				}
			}
		}
	}

	for m := range int(vt.mipLevels) {
		if !forceUpload && slices.Equal(vt.ptMips[m], vt.ptPrevMips[m]) {
			continue
		}
		mw, mh := vtTilesAtMip(vt.tilesX, vt.tilesY, uint8(m))
		c.dev.WriteTextureRegion(gpu.TextureWrite{
			Texture:    vt.pageTableTex,
			MipLevel:   uint32(m),
			ArrayLayer: 0,
			OriginX:    0,
			OriginY:    0,
			Width:      mw,
			Height:     mh,
		}, vt.ptMips[m], gpu.DataLayout{
			BytesPerRow:  mw * 4,
			RowsPerImage: mh,
		})
		copy(vt.ptPrevMips[m], vt.ptMips[m])
	}
}

func (c *VirtualTextureCache) lruInsertHead(idx int) {
	s := &c.slots[idx]
	s.lruPrev = -1
	s.lruNext = c.lruHead
	if c.lruHead >= 0 {
		c.slots[c.lruHead].lruPrev = idx
	} else {
		c.lruTail = idx
	}
	c.lruHead = idx
}

func (c *VirtualTextureCache) lruRemove(idx int) {
	s := &c.slots[idx]
	if s.lruPrev >= 0 {
		c.slots[s.lruPrev].lruNext = s.lruNext
	} else if c.lruHead == idx {
		c.lruHead = s.lruNext
	}
	if s.lruNext >= 0 {
		c.slots[s.lruNext].lruPrev = s.lruPrev
	} else if c.lruTail == idx {
		c.lruTail = s.lruPrev
	}
	s.lruPrev = -1
	s.lruNext = -1
}

func (c *VirtualTextureCache) lruMoveToHead(idx int) {
	if c.lruHead == idx {
		return
	}
	c.lruRemove(idx)
	c.lruInsertHead(idx)
}

func (c *VirtualTextureCache) writeDrawUniformSlot(vt *vtRegistered, model math3d.Mat4, mipBias float32) (uint32, error) {
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	if !finiteMat4(model) {
		return 0, fmt.Errorf("%w: model matrix contains non-finite values", ErrInvalidVirtualTexture)
	}
	if !finite(mipBias) {
		return 0, fmt.Errorf("%w: mipBias %v must be finite", ErrInvalidVirtualTexture, mipBias)
	}
	if c.uniformCursor >= c.uniformCap {
		if err := c.allocUniformRing(c.uniformCap*2, true); err != nil {
			return 0, err
		}
	}
	nm := terrainNormalMatrix(model)
	dst := c.uniformScratch[:]
	clear(dst)
	putMat4(dst[0:64], &model)
	putMat4(dst[64:128], &nm)
	putF32(dst[128:132], float32(vt.desc.Width))
	putF32(dst[132:136], float32(vt.desc.Height))
	putF32(dst[136:140], float32(vt.tilesX))
	putF32(dst[140:144], float32(vt.tilesY))
	putF32(dst[144:148], float32(c.opts.TileSize))
	putF32(dst[148:152], float32(c.opts.BorderPixels))
	putF32(dst[152:156], float32(c.atlasW))
	putF32(dst[156:160], float32(c.atlasH))
	putF32(dst[160:164], float32(vt.mipLevels-1))
	putF32(dst[164:168], mipBias)
	putF32(dst[168:172], float32(vt.id))
	putF32(dst[172:176], 0)

	offset := c.uniformCursor * c.uniformStride
	c.dev.WriteBuffer(c.uniformBuf, uint64(offset), dst)
	c.uniformCursor++
	return offset, nil
}

// BindForDraw uploads per-draw SVT uniforms into the next dynamic-offset ring
// slot and binds the virtual texture's @group(1) bind group on pass. Multiple
// draws inside one command encoder never overwrite each other's uniforms.
func (c *VirtualTextureCache) BindForDraw(pass *gpu.RenderPass, id VirtualTextureID, model math3d.Mat4, mipBias float32) error {
	if !c.Valid() {
		return fmt.Errorf("%w: cache is closed or invalid", ErrInvalidVirtualTexture)
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidVirtualTexture)
	}
	vt, ok := c.textures[id]
	if !ok {
		return fmt.Errorf("%w: virtual texture %d is not registered", ErrInvalidVirtualTexture, id)
	}
	offset, err := c.writeDrawUniformSlot(vt, model, mipBias)
	if err != nil {
		return err
	}
	pass.SetBindGroup(VirtualTextureGroup, vt.sampleBG, offset)
	return nil
}

// DrawMesh binds camBuf at [CameraGroup], sets pipe, binds virtual texture id
// at [VirtualTextureGroup] with a fresh dynamic uniform slot, and draws mesh.
func (c *VirtualTextureCache) DrawMesh(pass *gpu.RenderPass, camBuf *CameraBuffer, pipe *gpu.Pipeline, mesh *GPUMesh, id VirtualTextureID, model math3d.Mat4, mipBias float32) error {
	if !c.Valid() {
		return fmt.Errorf("%w: cache is closed or invalid", ErrInvalidVirtualTexture)
	}
	if pass == nil || camBuf == nil || camBuf.BindGroup() == nil || !camBuf.BindGroup().Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid draw arguments", ErrInvalidVirtualTexture)
	}
	vt, ok := c.textures[id]
	if !ok {
		return fmt.Errorf("%w: virtual texture %d is not registered", ErrInvalidVirtualTexture, id)
	}
	offset, err := c.writeDrawUniformSlot(vt, model, mipBias)
	if err != nil {
		return err
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(VirtualTextureGroup, vt.sampleBG, offset)
	mesh.Draw(pass)
	return nil
}

// IsResident reports whether page currently resides in the physical atlas.
func (c *VirtualTextureCache) IsResident(page VirtualPageID) bool {
	if c == nil {
		return false
	}
	_, ok := c.resident[page]
	return ok
}

// SlotForPage returns the physical atlas (col, row) slot occupied by page, or
// ok=false when page is not resident.
func (c *VirtualTextureCache) SlotForPage(page VirtualPageID) (col, row uint16, ok bool) {
	if c == nil {
		return 0, 0, false
	}
	idx, found := c.resident[page]
	if !found {
		return 0, 0, false
	}
	s := c.slots[idx]
	return s.col, s.row, true
}

// PhysicalAtlas returns the shared physical page-cache [*gpu.Texture].
func (c *VirtualTextureCache) PhysicalAtlas() *gpu.Texture {
	if c == nil {
		return nil
	}
	return c.physicalAtlas
}

// AtlasSampler returns the linear clamp-to-edge physical atlas sampler.
func (c *VirtualTextureCache) AtlasSampler() *GPUSampler {
	if c == nil {
		return nil
	}
	return c.atlasSampler
}

// PageTableSampler returns the nearest-neighbor clamp-to-edge page-table sampler.
func (c *VirtualTextureCache) PageTableSampler() *GPUSampler {
	if c == nil {
		return nil
	}
	return c.ptSampler
}

// PageTable returns the multi-mip indirection page-table [*gpu.Texture] for id,
// or nil when id is not registered.
func (c *VirtualTextureCache) PageTable(id VirtualTextureID) *gpu.Texture {
	if c == nil {
		return nil
	}
	vt, ok := c.textures[id]
	if !ok {
		return nil
	}
	return vt.pageTableTex
}

// TextureDesc returns the registered description and tile mip level count for id.
func (c *VirtualTextureCache) TextureDesc(id VirtualTextureID) (VirtualTextureDesc, uint32, bool) {
	if c == nil {
		return VirtualTextureDesc{}, 0, false
	}
	vt, ok := c.textures[id]
	if !ok {
		return VirtualTextureDesc{}, 0, false
	}
	return vt.desc, vt.mipLevels, true
}

// SampleLayout returns the @group(1) [*gpu.BindGroupLayout] used by
// [NewVirtualTextureSamplePipeline] and [VirtualTextureSampleWGSL].
func (c *VirtualTextureCache) SampleLayout() *gpu.BindGroupLayout {
	if c == nil {
		return nil
	}
	return c.sampleLayout
}

// TileSize returns the usable tile width/height in texels.
func (c *VirtualTextureCache) TileSize() uint32 {
	if c == nil {
		return 0
	}
	return c.opts.TileSize
}

// BorderPixels returns the gutter border width on each edge of every physical tile.
func (c *VirtualTextureCache) BorderPixels() uint32 {
	if c == nil {
		return 0
	}
	return c.opts.BorderPixels
}

// SlotSize returns TileSize + 2*BorderPixels.
func (c *VirtualTextureCache) SlotSize() uint32 {
	if c == nil {
		return 0
	}
	return c.slotSize
}

// CacheCols returns the physical slot grid column count.
func (c *VirtualTextureCache) CacheCols() uint32 {
	if c == nil {
		return 0
	}
	return c.opts.CacheCols
}

// CacheRows returns the physical slot grid row count.
func (c *VirtualTextureCache) CacheRows() uint32 {
	if c == nil {
		return 0
	}
	return c.opts.CacheRows
}

// AtlasWidth returns the physical atlas width in texels.
func (c *VirtualTextureCache) AtlasWidth() uint32 {
	if c == nil {
		return 0
	}
	return c.atlasW
}

// AtlasHeight returns the physical atlas height in texels.
func (c *VirtualTextureCache) AtlasHeight() uint32 {
	if c == nil {
		return 0
	}
	return c.atlasH
}

// Format returns the physical atlas [gpu.TextureFormat].
func (c *VirtualTextureCache) Format() gpu.TextureFormat {
	if c == nil {
		return gpu.FormatUndefined
	}
	return c.opts.Format
}

// Stats returns live occupancy, pending queue depth, upload/eviction totals,
// and GPU memory breakdown.
func (c *VirtualTextureCache) Stats() VirtualTextureStats {
	if c == nil {
		return VirtualTextureStats{}
	}
	var ptBytes uint64
	for _, vt := range c.textures {
		ptBytes += vt.pageTableBytes
	}
	return VirtualTextureStats{
		TotalSlots:         len(c.slots),
		UsedSlots:          c.usedSlots,
		PinnedSlots:        c.pinnedSlots,
		PendingRequests:    len(c.pending),
		TotalUploads:       c.totalUploads,
		TotalEvictions:     c.totalEvictions,
		RegisteredTextures: len(c.textures),
		AtlasBytes:         c.atlasBytes,
		PageTableBytes:     ptBytes,
	}
}

// ByteSize returns the fixed GPU memory footprint owned by c (physical atlas,
// registered page tables, and active draw uniform ring).
func (c *VirtualTextureCache) ByteSize() uint64 {
	if c == nil {
		return 0
	}
	total := c.atlasBytes
	for _, vt := range c.textures {
		total += vt.pageTableBytes
	}
	if c.uniformBuf != nil {
		total += c.uniformBuf.Size()
	}
	return total
}

// Valid reports whether c and all of its core GPU resources are live.
func (c *VirtualTextureCache) Valid() bool {
	return c != nil && !c.closed &&
		c.dev != nil && !c.dev.IsLost() &&
		c.physicalAtlas != nil && c.physicalAtlas.Valid() &&
		c.atlasSampler.Valid() && c.ptSampler.Valid() &&
		c.sampleLayout != nil && c.sampleLayout.Valid() &&
		c.uniformBuf != nil && c.uniformBuf.Valid()
}

// Close releases all GPU resources owned by c idempotently.
func (c *VirtualTextureCache) Close() error {
	if c == nil || c.closed {
		return nil
	}
	c.closed = true
	var err error
	err = errors.Join(err, c.flushRetired())
	for id, vt := range c.textures {
		untrackGPUResource(vt.pageTableTrack)
		if vt.sampleBG != nil {
			err = errors.Join(err, vt.sampleBG.Close())
		}
		if vt.sampleBGScope != nil {
			disposeScope(vt.sampleBGScope)
		}
		if vt.pageTableTex != nil {
			err = errors.Join(err, vt.pageTableTex.Close())
		}
		if vt.pageTableScope != nil {
			disposeScope(vt.pageTableScope)
		}
		delete(c.textures, id)
	}
	untrackGPUResource(c.uniformTrackID)
	c.uniformTrackID = 0
	if c.uniformBuf != nil {
		err = errors.Join(err, c.uniformBuf.Close())
		c.uniformBuf = nil
	}
	if c.uniformScope != nil {
		disposeScope(c.uniformScope)
		c.uniformScope = nil
	}
	c.tracked.release()
	if c.sampleLayout != nil {
		err = errors.Join(err, c.sampleLayout.Close())
		c.sampleLayout = nil
	}
	if c.ptSampler != nil {
		err = errors.Join(err, c.ptSampler.Close())
		c.ptSampler = nil
	}
	if c.atlasSampler != nil {
		err = errors.Join(err, c.atlasSampler.Close())
		c.atlasSampler = nil
	}
	if c.physicalAtlas != nil {
		err = errors.Join(err, c.physicalAtlas.Close())
		c.physicalAtlas = nil
	}
	if c.baseScope != nil {
		disposeScope(c.baseScope)
		c.baseScope = nil
	}
	clear(c.resident)
	clear(c.pending)
	return err
}

func (vt *vtRegistered) validPage(p VirtualPageID) bool {
	if p.TextureID != vt.id || uint32(p.Mip) >= vt.mipLevels {
		return false
	}
	mw, mh := vtTilesAtMip(vt.tilesX, vt.tilesY, p.Mip)
	return uint32(p.TileX) < mw && uint32(p.TileY) < mh
}

// VirtualTextureSamplePipelineOptions configures [NewVirtualTextureSamplePipeline].
type VirtualTextureSamplePipelineOptions struct {
	// Label names the pipeline in GPU capture tools and [Resources].
	Label string
	// ColorFormat sets the color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing and writes when non-zero.
	DepthFormat gpu.TextureFormat
	// ReversedZ selects [gpu.CompareGreater] depth comparison for [1, 0] reversed-Z depth buffers.
	ReversedZ bool
	// SampleCount sets the MSAA sample count (0 or 1 = single-sampled; clamped via [ClampSampleCount]).
	SampleCount int
	// DoubleSided disables back-face culling when true.
	DoubleSided bool
	// EncodeSRGB applies software linear-to-sRGB encoding to RGB output when the
	// resolved ColorFormat is non-sRGB (skipped automatically when ColorFormat.IsSRGB()
	// is true so sRGB swapchains/targets are never double-gamma-encoded).
	EncodeSRGB bool
}

// NewVirtualTextureSamplePipeline compiles [VirtualTextureSampleWGSL] (or
// [VirtualTextureSampleSRGBWGSL] when opts.EncodeSRGB is true and the resolved
// color format is non-sRGB) and creates a render pipeline taking
// [MeshVertexLayout] at vertex slot 0, camLayout at [CameraGroup] (group 0),
// and vtLayout at [VirtualTextureGroup] (group 1).
func NewVirtualTextureSamplePipeline(cx *core.Scope, dev *gpu.Device, camLayout, vtLayout *gpu.BindGroupLayout, opts VirtualTextureSamplePipelineOptions) (*gpu.Pipeline, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVirtualTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidVirtualTexture)
	}
	if vtLayout == nil || !vtLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid virtual texture bind group layout", ErrInvalidVirtualTexture)
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	src := VirtualTextureSampleWGSL
	if opts.EncodeSRGB && !colorFmt.IsSRGB() {
		src = VirtualTextureSampleSRGBWGSL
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
		label = "render3d.virtual_texture.sample"
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{CameraGroup: camLayout, VirtualTextureGroup: vtLayout},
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

// VirtualTextureFeedbackOptions configures [NewVirtualTextureFeedbackPass].
type VirtualTextureFeedbackOptions struct {
	// Label prefixes GPU resource debug labels (defaults to "render3d.virtual_texture.feedback").
	Label string
	// Width and Height set the low-resolution feedback render target dimensions (0 defaults to 128x128).
	Width  uint32
	Height uint32
	// DepthFormat optionally enables depth testing during the feedback pass so occluded surfaces do not request pages.
	DepthFormat gpu.TextureFormat
	// ReversedZ selects [gpu.CompareGreater] depth comparison and 0.0 depth clear for [1, 0] reversed-Z depth buffers.
	ReversedZ bool
	// RingSize sets the number of feedback render targets rotated for async ring-buffered readback (0 defaults to 2; range [1, 4]).
	RingSize int
	// CameraLayout provides the [CameraGroup] (group 0) bind group layout used to compile the built-in feedback pipeline.
	CameraLayout *gpu.BindGroupLayout
	// DoubleSided disables back-face culling in the feedback pass.
	DoubleSided bool
	// Retained keeps CPU copies of GPU resources across device loss.
	Retained bool
}

type vtFeedbackSlot struct {
	colorTex  *gpu.Texture
	depthTex  *gpu.Texture
	inFlight  bool
	submitted bool
	// cache is the only cache whose draws this slot holds since its last BeginPass; feedback pixels carry no cache identity and IDs restart at 1 in every cache.
	cache *VirtualTextureCache
}

// VirtualTextureFeedbackPass runs a low-resolution GPU visibility pass that
// encodes requested (textureID, tileX, tileY, mip) pages into an RGBA8Unorm
// feedback target and reads them back asynchronously through a ring of targets.
//
// Call [VirtualTextureFeedbackPass.BeginFrame] once per frame, record feedback
// draws inside [VirtualTextureFeedbackPass.BeginPass], submit the encoder or
// frame, then call [VirtualTextureFeedbackPass.ScheduleReadback] and
// [VirtualTextureFeedbackPass.ConsumeFeedback] (or [VirtualTextureFeedbackPass.FeedCache]).
// Recording methods never call dev.Submit.
//
// Feedback pixels carry a [VirtualTextureID] but no cache identity, and every
// cache (including the private one of each [RuntimeVirtualTexture]) numbers
// its textures from 1, so one feedback pass serves one cache per frame: draws
// for a second cache in the same pass are refused, and a readback is handed
// only to the cache it was recorded for. Give each cache its own feedback pass.
type VirtualTextureFeedbackPass struct {
	dev          *gpu.Device
	baseScope    *core.Scope
	label        string
	width        uint32
	height       uint32
	depthFormat  gpu.TextureFormat
	reversedZ    bool
	retained     bool
	targetBytes  uint64
	tracked      trackedResourceSet
	layout       *gpu.BindGroupLayout
	pipeline     *gpu.Pipeline
	slots        []vtFeedbackSlot
	ringIdx      int
	frameStarted bool

	uniformStride  uint32
	uniformCap     uint32
	uniformCursor  uint32
	uniformBuf     *gpu.Buffer
	uniformScope   *core.Scope
	uniformTrackID uint64
	bindGroup      *gpu.BindGroup
	bgScope        *core.Scope
	retired        []vtRetiredItem
	uniformScratch [VirtualTextureFeedbackUniformSize]byte

	mu          sync.Mutex
	readyPixels []byte
	readyCache  *VirtualTextureCache
	readyGen    uint64
	readySeq    uint64
	readbackSeq uint64
	consumedGen uint64
	closed      bool
}

// NewVirtualTextureFeedbackPass allocates a ring-buffered feedback render
// target set, dynamic-offset uniform ring, and feedback render pipeline on dev.
func NewVirtualTextureFeedbackPass(cx *core.Scope, dev *gpu.Device, opts VirtualTextureFeedbackOptions) (*VirtualTextureFeedbackPass, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidVirtualTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return nil, fmt.Errorf("%w: feedback pass requires a valid CameraLayout", ErrInvalidVirtualTexture)
	}
	w := opts.Width
	if w == 0 {
		w = DefaultVirtualTextureFeedbackWidth
	}
	h := opts.Height
	if h == 0 {
		h = DefaultVirtualTextureFeedbackHeight
	}
	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim > 0 && (w > maxDim || h > maxDim) {
		return nil, fmt.Errorf("%w: feedback size %dx%d exceeds MaxTextureDimension2D (%d)", ErrInvalidVirtualTexture, w, h, maxDim)
	}
	ringSize := opts.RingSize
	if ringSize == 0 {
		ringSize = DefaultVirtualTextureFeedbackRingSize
	}
	if ringSize < 1 || ringSize > vtMaxFeedbackRingSize {
		return nil, fmt.Errorf("%w: feedback RingSize %d must be in [1, %d]", ErrInvalidVirtualTexture, ringSize, vtMaxFeedbackRingSize)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.virtual_texture.feedback"
	}

	mod, err := compileCachedWGSL(VirtualTextureFeedbackWGSL)
	if err != nil {
		return nil, err
	}

	baseScope := runChildScope(cx)
	fb := &VirtualTextureFeedbackPass{
		dev:           dev,
		baseScope:     baseScope,
		label:         label,
		width:         w,
		height:        h,
		depthFormat:   opts.DepthFormat,
		reversedZ:     opts.ReversedZ,
		retained:      opts.Retained,
		slots:         make([]vtFeedbackSlot, ringSize),
		uniformStride: vtUniformStride(dev, VirtualTextureFeedbackUniformSize),
	}

	fail := func(err error) (*VirtualTextureFeedbackPass, error) {
		_ = fb.Close()
		return nil, err
	}

	colorBytes := gpu.FormatRGBA8Unorm.ByteSize(w, h)
	var depthBytes uint64
	if opts.DepthFormat != gpu.FormatUndefined {
		depthBytes = opts.DepthFormat.ByteSize(w, h)
	}

	runInScope(baseScope, func() {
		fb.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			},
		})
		if err != nil {
			return
		}

		cull := gpu.CullBack
		if opts.DoubleSided {
			cull = gpu.CullNone
		}
		pdesc := gpu.PipelineDesc{
			Label:         label + ".pipeline",
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			Layouts:       []*gpu.BindGroupLayout{CameraGroup: opts.CameraLayout, VirtualTextureFeedbackGroup: fb.layout},
			VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
			Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
			DepthStencil:  DepthStencilState(opts.DepthFormat, true, opts.ReversedZ),
		}
		fb.pipeline, err = dev.CreatePipeline(baseScope, pdesc)
		if err != nil {
			return
		}
		fb.tracked.addPipeline(baseScope, label+".pipeline", vtResourceOwner)

		for i := range ringSize {
			slotLabel := fmt.Sprintf("%s.slot%d", label, i)
			ct, cerr := dev.CreateTexture(baseScope, gpu.TextureDesc{
				Label:     slotLabel + ".color",
				Dimension: gpu.Dim2D,
				Width:     w,
				Height:    h,
				MipLevels: 1,
				Format:    gpu.FormatRGBA8Unorm,
				Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
				Retained:  opts.Retained,
			})
			if cerr != nil {
				err = cerr
				return
			}
			fb.slots[i].colorTex = ct
			fb.tracked.add(baseScope, GPUResource{
				Label:  slotLabel + ".color",
				Kind:   GPUResourceTexture,
				Bytes:  colorBytes,
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  vtResourceOwner,
			})
			fb.targetBytes += colorBytes

			if opts.DepthFormat != gpu.FormatUndefined {
				dt, derr := dev.CreateTexture(baseScope, gpu.TextureDesc{
					Label:     slotLabel + ".depth",
					Dimension: gpu.Dim2D,
					Width:     w,
					Height:    h,
					MipLevels: 1,
					Format:    opts.DepthFormat,
					Usage:     gpu.TextureRenderAttachment,
					Retained:  opts.Retained,
				})
				if derr != nil {
					err = derr
					return
				}
				fb.slots[i].depthTex = dt
				fb.tracked.add(baseScope, GPUResource{
					Label:  slotLabel + ".depth",
					Kind:   GPUResourceTexture,
					Bytes:  depthBytes,
					Format: opts.DepthFormat.String(),
					Owner:  vtResourceOwner,
				})
				fb.targetBytes += depthBytes
			}
		}
	})
	if err != nil {
		return fail(err)
	}

	if err := fb.allocUniformRing(vtDefaultFeedbackUniformSlots, false); err != nil {
		return fail(err)
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				fb.mu.Lock()
				fb.closed = true
				fb.mu.Unlock()
			})
		})
	}
	return fb, nil
}

func (fb *VirtualTextureFeedbackPass) allocUniformRing(slots uint32, retireOld bool) error {
	ringScope := runChildScope(fb.baseScope)
	bufSize := uint64(fb.uniformStride) * uint64(slots)
	var (
		buf     *gpu.Buffer
		trackID uint64
		bg      *gpu.BindGroup
		bgScope *core.Scope
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = fb.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    fb.label + ".uniforms",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: fb.retained,
		})
		if err == nil {
			trackID = trackGPUResource(ringScope, GPUResource{
				Label: fb.label + ".uniforms",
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

	bgScope = runChildScope(fb.baseScope)
	runInScope(bgScope, func() {
		bg, err = fb.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  fb.label + ".bg",
			Layout: fb.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: VirtualTextureFeedbackUniformSize},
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

	if retireOld && (fb.uniformBuf != nil || fb.uniformScope != nil) {
		fb.retireItem(vtRetiredItem{
			buf:     fb.uniformBuf,
			trackID: fb.uniformTrackID,
			scope:   fb.uniformScope,
		})
	}
	if retireOld && (fb.bindGroup != nil || fb.bgScope != nil) {
		fb.retireItem(vtRetiredItem{
			bindGroup: fb.bindGroup,
			scope:     fb.bgScope,
		})
	}
	fb.uniformBuf = buf
	fb.uniformScope = ringScope
	fb.uniformTrackID = trackID
	fb.uniformCap = slots
	fb.uniformCursor = 0
	fb.bindGroup = bg
	fb.bgScope = bgScope
	return nil
}

func (fb *VirtualTextureFeedbackPass) retireItem(item vtRetiredItem) {
	fb.retired = append(fb.retired, item)
	if !fb.frameStarted && len(fb.retired) > vtUnframedRetiredCap {
		drop := len(fb.retired) - vtUnframedRetiredCap
		for i := range drop {
			_ = fb.retired[i].dispose()
		}
		copy(fb.retired, fb.retired[drop:])
		for i := len(fb.retired) - drop; i < len(fb.retired); i++ {
			fb.retired[i] = vtRetiredItem{}
		}
		fb.retired = fb.retired[:vtUnframedRetiredCap]
	}
}

func (fb *VirtualTextureFeedbackPass) flushRetired() error {
	var err error
	for i := range fb.retired {
		err = errors.Join(err, fb.retired[i].dispose())
		fb.retired[i] = vtRetiredItem{}
	}
	fb.retired = fb.retired[:0]
	return err
}

// BeginFrame advances the feedback ring slot (skipping slots with an active
// async readback when another slot is idle), resets the dynamic uniform cursor,
// and releases retired GPU objects from previous frames.
func (fb *VirtualTextureFeedbackPass) BeginFrame() {
	if fb == nil {
		return
	}
	fb.mu.Lock()
	if fb.closed {
		fb.mu.Unlock()
		return
	}
	if fb.frameStarted && len(fb.slots) > 1 {
		for step := 1; step <= len(fb.slots); step++ {
			cand := (fb.ringIdx + step) % len(fb.slots)
			if !fb.slots[cand].inFlight {
				fb.ringIdx = cand
				break
			}
		}
	}
	fb.frameStarted = true
	fb.mu.Unlock()

	fb.uniformCursor = 0
	_ = fb.flushRetired()
}

// BeginPass starts the low-resolution feedback render pass on target (a
// [*gpu.Encoder] or [*gpu.Frame]), clearing the active ring target to
// (0, 0, 0, 0) (and depth to [ClearDepth](reversedZ) when depth testing is
// enabled). Returns [ErrFeedbackBusy] when every ring slot currently has an
// in-flight asynchronous readback so pending GPU readback data is never
// overwritten.
func (fb *VirtualTextureFeedbackPass) BeginPass(target RenderPassTarget) (*gpu.RenderPass, error) {
	if !fb.Valid() {
		return nil, fmt.Errorf("%w: feedback pass is closed or invalid", ErrInvalidVirtualTexture)
	}
	if isNilPassTarget(target) {
		return nil, fmt.Errorf("%w: nil render pass target", ErrInvalidVirtualTexture)
	}
	fb.mu.Lock()
	if fb.closed {
		fb.mu.Unlock()
		return nil, fmt.Errorf("%w: feedback pass is closed or invalid", ErrInvalidVirtualTexture)
	}
	if fb.slots[fb.ringIdx].inFlight {
		found := -1
		for step := 1; step < len(fb.slots); step++ {
			cand := (fb.ringIdx + step) % len(fb.slots)
			if !fb.slots[cand].inFlight {
				found = cand
				break
			}
		}
		if found < 0 {
			fb.mu.Unlock()
			return nil, ErrFeedbackBusy
		}
		fb.ringIdx = found
	}
	slot := &fb.slots[fb.ringIdx]
	colorTex := slot.colorTex
	depthTex := slot.depthTex
	slot.submitted = true
	slot.cache = nil
	fb.mu.Unlock()

	desc := gpu.RenderPassDesc{
		Label: fb.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    colorTex,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.Color(0),
		}},
	}
	if depthTex != nil {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			Texture:      depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   ClearDepth(fb.reversedZ),
		}
	}
	return target.BeginRenderPass(desc), nil
}

// DrawMesh records one virtual-textured mesh into an active feedback render
// pass, scaling screen-space UV derivatives independently along X and Y by
// (fbWidth/targetWidth, fbHeight/targetHeight) so mip selection matches the
// main viewport accurately for arbitrary aspect ratios (and when feedback
// dimensions exceed target dimensions).
func (fb *VirtualTextureFeedbackPass) DrawMesh(
	pass *gpu.RenderPass,
	camBuf *CameraBuffer,
	mesh *GPUMesh,
	model math3d.Mat4,
	cache *VirtualTextureCache,
	id VirtualTextureID,
	targetWidth, targetHeight uint32,
) error {
	sx, sy := feedbackDerivativeScale(targetWidth, targetHeight, fb.width, fb.height)
	return fb.drawMeshInternal(pass, camBuf, mesh, model, cache, id, 0, sx, sy, false, math3d.Vec2{}, math3d.Vec2{})
}

// DrawMeshWithBias records one virtual-textured mesh into an active feedback
// render pass using an explicit mip bias and unscaled feedback derivatives.
func (fb *VirtualTextureFeedbackPass) DrawMeshWithBias(
	pass *gpu.RenderPass,
	camBuf *CameraBuffer,
	mesh *GPUMesh,
	model math3d.Mat4,
	cache *VirtualTextureCache,
	id VirtualTextureID,
	mipBias float32,
) error {
	return fb.drawMeshInternal(pass, camBuf, mesh, model, cache, id, mipBias, 1, 1, false, math3d.Vec2{}, math3d.Vec2{})
}

func feedbackDerivativeScale(targetW, targetH, fbW, fbH uint32) (scaleX, scaleY float32) {
	scaleX, scaleY = 1, 1
	if targetW > 0 && fbW > 0 {
		scaleX = float32(fbW) / float32(targetW)
	}
	if targetH > 0 && fbH > 0 {
		scaleY = float32(fbH) / float32(targetH)
	}
	return scaleX, scaleY
}

func (fb *VirtualTextureFeedbackPass) drawMeshInternal(
	pass *gpu.RenderPass,
	camBuf *CameraBuffer,
	mesh *GPUMesh,
	model math3d.Mat4,
	cache *VirtualTextureCache,
	id VirtualTextureID,
	mipBias float32,
	derivScaleX, derivScaleY float32,
	useWorldUV bool,
	worldMin, worldMax math3d.Vec2,
) error {
	if !fb.Valid() {
		return fmt.Errorf("%w: feedback pass is closed or invalid", ErrInvalidVirtualTexture)
	}
	if pass == nil || camBuf == nil || camBuf.BindGroup() == nil || !camBuf.BindGroup().Valid() || mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid feedback draw arguments", ErrInvalidVirtualTexture)
	}
	if cache == nil || !cache.Valid() {
		return fmt.Errorf("%w: invalid virtual texture cache", ErrInvalidVirtualTexture)
	}
	vt, ok := cache.textures[id]
	if !ok {
		return fmt.Errorf("%w: virtual texture %d is not registered", ErrInvalidVirtualTexture, id)
	}
	fb.mu.Lock()
	slot := &fb.slots[fb.ringIdx]
	other := slot.cache != nil && slot.cache != cache
	fb.mu.Unlock()
	if other {
		return fmt.Errorf("%w: feedback pass already holds draws for another cache this frame; give each cache its own feedback pass", ErrInvalidVirtualTexture)
	}
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	if !finiteMat4(model) {
		return fmt.Errorf("%w: model matrix contains non-finite values", ErrInvalidVirtualTexture)
	}
	if !finite(mipBias) || !finite(derivScaleX) || !finite(derivScaleY) || derivScaleX <= 0 || derivScaleY <= 0 {
		return fmt.Errorf("%w: invalid feedback mipBias/derivScale (%v, %v, %v)", ErrInvalidVirtualTexture, mipBias, derivScaleX, derivScaleY)
	}
	if fb.uniformCursor >= fb.uniformCap {
		if err := fb.allocUniformRing(fb.uniformCap*2, true); err != nil {
			return err
		}
	}

	dst := fb.uniformScratch[:]
	clear(dst)
	putMat4(dst[0:64], &model)
	putF32(dst[64:68], float32(vt.id))
	putF32(dst[68:72], float32(vt.desc.Width))
	putF32(dst[72:76], float32(vt.desc.Height))
	putF32(dst[76:80], float32(vt.mipLevels-1))
	putF32(dst[80:84], float32(vt.tilesX))
	putF32(dst[84:88], float32(vt.tilesY))
	putF32(dst[88:92], mipBias)
	if useWorldUV {
		putF32(dst[92:96], 1.0)
		spanX := max(worldMax.X-worldMin.X, 1e-6)
		spanZ := max(worldMax.Y-worldMin.Y, 1e-6)
		putF32(dst[96:100], worldMin.X)
		putF32(dst[100:104], worldMin.Y)
		putF32(dst[104:108], 1.0/spanX)
		putF32(dst[108:112], 1.0/spanZ)
	} else {
		putF32(dst[92:96], 0.0)
	}
	putF32(dst[112:116], derivScaleX)
	putF32(dst[116:120], derivScaleY)

	offset := fb.uniformCursor * fb.uniformStride
	fb.dev.WriteBuffer(fb.uniformBuf, uint64(offset), dst)
	fb.uniformCursor++
	fb.mu.Lock()
	slot.cache = cache
	fb.mu.Unlock()

	pass.SetPipeline(fb.pipeline)
	pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(VirtualTextureFeedbackGroup, fb.bindGroup, offset)
	mesh.Draw(pass)
	return nil
}

// ScheduleReadback initiates an asynchronous [gpu.Device.ReadTexture] of the
// current feedback ring target after the caller submits the command encoder or
// frame containing the feedback pass.
//
// Calling ScheduleReadback before [VirtualTextureFeedbackPass.BeginPass] or a
// second time for the same pass is a safe no-op. Out-of-order asynchronous
// completions older than the latest already-received readback are discarded
// automatically. On non-pipelined [gpu.SoftwareRenderer], readback completes
// inline before ScheduleReadback returns.
func (fb *VirtualTextureFeedbackPass) ScheduleReadback() error {
	if !fb.Valid() {
		return fmt.Errorf("%w: feedback pass is closed or invalid", ErrInvalidVirtualTexture)
	}
	fb.mu.Lock()
	if fb.closed {
		fb.mu.Unlock()
		return fmt.Errorf("%w: feedback pass is closed or invalid", ErrInvalidVirtualTexture)
	}
	idx := fb.ringIdx
	slot := &fb.slots[idx]
	if !slot.submitted || slot.inFlight {
		fb.mu.Unlock()
		return nil
	}
	tex := slot.colorTex
	owner := slot.cache
	slot.submitted = false
	slot.inFlight = true
	fb.readbackSeq++
	seq := fb.readbackSeq
	w, h := fb.width, fb.height
	fb.mu.Unlock()

	fb.dev.ReadTexture(tex, gpu.TextureRegion{
		MipLevel:   0,
		ArrayLayer: 0,
		X:          0,
		Y:          0,
		Width:      w,
		Height:     h,
	}, func(raw []byte, err error) {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		if idx < len(fb.slots) {
			fb.slots[idx].inFlight = false
		}
		if fb.closed || err != nil || len(raw) == 0 || seq < fb.readySeq {
			return
		}
		if cap(fb.readyPixels) < len(raw) {
			fb.readyPixels = make([]byte, len(raw))
		} else {
			fb.readyPixels = fb.readyPixels[:len(raw)]
		}
		copy(fb.readyPixels, raw)
		fb.readyCache = owner
		fb.readySeq = seq
		fb.readyGen++
	})
	return nil
}

// HasPendingReadback reports whether any feedback ring slot currently has an
// in-flight asynchronous readback.
func (fb *VirtualTextureFeedbackPass) HasPendingReadback() bool {
	if fb == nil {
		return false
	}
	fb.mu.Lock()
	defer fb.mu.Unlock()
	for i := range fb.slots {
		if fb.slots[i].inFlight {
			return true
		}
	}
	return false
}

// ConsumeFeedback decodes the most recently completed feedback readback buffer
// into deduplicated, weighted, deterministically sorted [VirtualPageRequest]s
// validated against cache (or unfiltered when cache is nil). Returns nil when
// no new readback has arrived since the last call, or when the readback was
// recorded for draws of another cache, which it leaves for that cache.
func (fb *VirtualTextureFeedbackPass) ConsumeFeedback(cache *VirtualTextureCache) []VirtualPageRequest {
	if fb == nil {
		return nil
	}
	fb.mu.Lock()
	if fb.closed || fb.readyGen == fb.consumedGen || len(fb.readyPixels) == 0 {
		fb.mu.Unlock()
		return nil
	}
	if cache != nil && fb.readyCache != nil && fb.readyCache != cache {
		fb.mu.Unlock()
		return nil
	}
	raw := make([]byte, len(fb.readyPixels))
	copy(raw, fb.readyPixels)
	fb.consumedGen = fb.readyGen
	w, h := int(fb.width), int(fb.height)
	fb.mu.Unlock()
	return DecodeFeedbackPixels(raw, w, h, cache)
}

// FeedCache consumes any completed feedback readback recorded for cache,
// submits the decoded page requests to cache, and runs [VirtualTextureCache.ProcessUploads](maxUploads).
func (fb *VirtualTextureFeedbackPass) FeedCache(cache *VirtualTextureCache, maxUploads int) (VirtualTextureUploadStats, error) {
	if cache == nil || !cache.Valid() {
		return VirtualTextureUploadStats{}, fmt.Errorf("%w: invalid virtual texture cache", ErrInvalidVirtualTexture)
	}
	reqs := fb.ConsumeFeedback(cache)
	if len(reqs) > 0 {
		cache.RequestPages(reqs)
	}
	return cache.ProcessUploads(maxUploads)
}

// DecodeFeedbackPixels parses tightly packed or 256-byte row-aligned RGBA8
// feedback bytes (R=textureID, G=tileX, B=tileY, A=mip) into deduplicated,
// coverage-weighted [VirtualPageRequest]s sorted coarser-mip-first, then by
// descending pixel weight. When cache is non-nil, requests are validated
// against registered textures and their mip dimensions.
func DecodeFeedbackPixels(raw []byte, width, height int, cache *VirtualTextureCache) []VirtualPageRequest {
	if width <= 0 || height <= 0 || len(raw) == 0 {
		return nil
	}
	stride, ok := resolveReadbackRowStride(len(raw), width, height, 4)
	if !ok {
		return nil
	}
	counts := make(map[VirtualPageID]uint32, 64)
	for y := range height {
		row := y * stride
		for x := range width {
			off := row + x*4
			texID := VirtualTextureID(raw[off+0])
			if texID == 0 {
				continue
			}
			page := VirtualPageID{
				TextureID: texID,
				TileX:     uint16(raw[off+1]),
				TileY:     uint16(raw[off+2]),
				Mip:       raw[off+3],
			}
			if cache != nil {
				vt, exists := cache.textures[texID]
				if !exists || !vt.validPage(page) {
					continue
				}
			}
			counts[page]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	out := make([]VirtualPageRequest, 0, len(counts))
	for page, weight := range counts {
		out = append(out, VirtualPageRequest{Page: page, Weight: weight})
	}
	slices.SortFunc(out, func(a, b VirtualPageRequest) int {
		if d := cmp.Compare(b.Page.Mip, a.Page.Mip); d != 0 {
			return d
		}
		if d := cmp.Compare(b.Weight, a.Weight); d != 0 {
			return d
		}
		if d := cmp.Compare(a.Page.TextureID, b.Page.TextureID); d != 0 {
			return d
		}
		if d := cmp.Compare(a.Page.TileY, b.Page.TileY); d != 0 {
			return d
		}
		return cmp.Compare(a.Page.TileX, b.Page.TileX)
	})
	return out
}

// Width returns the feedback render target width in pixels.
func (fb *VirtualTextureFeedbackPass) Width() uint32 {
	if fb == nil {
		return 0
	}
	return fb.width
}

// Height returns the feedback render target height in pixels.
func (fb *VirtualTextureFeedbackPass) Height() uint32 {
	if fb == nil {
		return 0
	}
	return fb.height
}

// RingSize returns the number of ring-buffered feedback targets.
func (fb *VirtualTextureFeedbackPass) RingSize() int {
	if fb == nil {
		return 0
	}
	return len(fb.slots)
}

// Layout returns the [VirtualTextureFeedbackGroup] bind group layout.
func (fb *VirtualTextureFeedbackPass) Layout() *gpu.BindGroupLayout {
	if fb == nil {
		return nil
	}
	return fb.layout
}

// Pipeline returns the feedback render [*gpu.Pipeline].
func (fb *VirtualTextureFeedbackPass) Pipeline() *gpu.Pipeline {
	if fb == nil {
		return nil
	}
	return fb.pipeline
}

// CurrentTarget returns the active ring slot's RGBA8Unorm feedback color texture.
func (fb *VirtualTextureFeedbackPass) CurrentTarget() *gpu.Texture {
	if fb == nil || len(fb.slots) == 0 {
		return nil
	}
	return fb.slots[fb.ringIdx].colorTex
}

// ByteSize returns the GPU memory footprint of fb's feedback targets and uniform ring.
func (fb *VirtualTextureFeedbackPass) ByteSize() uint64 {
	if fb == nil {
		return 0
	}
	total := fb.targetBytes
	if fb.uniformBuf != nil {
		total += fb.uniformBuf.Size()
	}
	return total
}

// Valid reports whether fb and its GPU resources are open on a live device.
func (fb *VirtualTextureFeedbackPass) Valid() bool {
	if fb == nil {
		return false
	}
	fb.mu.Lock()
	closed := fb.closed
	fb.mu.Unlock()
	return !closed && fb.dev != nil && !fb.dev.IsLost() &&
		fb.layout != nil && fb.layout.Valid() &&
		fb.pipeline != nil && fb.pipeline.Valid() &&
		fb.uniformBuf != nil && fb.uniformBuf.Valid() &&
		fb.bindGroup != nil && fb.bindGroup.Valid() &&
		len(fb.slots) > 0 && fb.slots[0].colorTex != nil && fb.slots[0].colorTex.Valid()
}

// Close releases all GPU resources owned by fb idempotently.
func (fb *VirtualTextureFeedbackPass) Close() error {
	if fb == nil {
		return nil
	}
	fb.mu.Lock()
	if fb.closed {
		fb.mu.Unlock()
		return nil
	}
	fb.closed = true
	fb.readyCache = nil
	for i := range fb.slots {
		fb.slots[i].cache = nil
	}
	fb.mu.Unlock()

	var err error
	err = errors.Join(err, fb.flushRetired())
	untrackGPUResource(fb.uniformTrackID)
	fb.uniformTrackID = 0
	if fb.bindGroup != nil {
		err = errors.Join(err, fb.bindGroup.Close())
		fb.bindGroup = nil
	}
	if fb.bgScope != nil {
		disposeScope(fb.bgScope)
		fb.bgScope = nil
	}
	if fb.uniformBuf != nil {
		err = errors.Join(err, fb.uniformBuf.Close())
		fb.uniformBuf = nil
	}
	if fb.uniformScope != nil {
		disposeScope(fb.uniformScope)
		fb.uniformScope = nil
	}
	fb.tracked.release()
	for i := range fb.slots {
		if fb.slots[i].depthTex != nil {
			err = errors.Join(err, fb.slots[i].depthTex.Close())
			fb.slots[i].depthTex = nil
		}
		if fb.slots[i].colorTex != nil {
			err = errors.Join(err, fb.slots[i].colorTex.Close())
			fb.slots[i].colorTex = nil
		}
	}
	if fb.pipeline != nil {
		err = errors.Join(err, fb.pipeline.Close())
		fb.pipeline = nil
	}
	if fb.layout != nil {
		err = errors.Join(err, fb.layout.Close())
		fb.layout = nil
	}
	if fb.baseScope != nil {
		disposeScope(fb.baseScope)
		fb.baseScope = nil
	}
	return err
}

func validateVirtualDims(w, h, tileSize uint32) error {
	if w == 0 || h == 0 || w%tileSize != 0 || h%tileSize != 0 {
		return fmt.Errorf("%w: virtual dimensions %dx%d must be positive multiples of TileSize %d", ErrInvalidVirtualTexture, w, h, tileSize)
	}
	tx := w / tileSize
	ty := h / tileSize
	if !isPowerOfTwoU32(tx) || !isPowerOfTwoU32(ty) {
		return fmt.Errorf("%w: tile grid %dx%d must be powers of two", ErrInvalidVirtualTexture, tx, ty)
	}
	if tx > vtMaxTilesPerAxis || ty > vtMaxTilesPerAxis {
		return fmt.Errorf("%w: tile grid %dx%d exceeds maximum %dx%d", ErrInvalidVirtualTexture, tx, ty, vtMaxTilesPerAxis, vtMaxTilesPerAxis)
	}
	return nil
}

func vtMipCount(tilesX, tilesY uint32) uint32 {
	m := max(tilesX, tilesY)
	if m <= 1 {
		return 1
	}
	return uint32(bits.Len32(m-1)) + 1
}

func vtTilesAtMip(tilesX, tilesY uint32, mip uint8) (uint32, uint32) {
	return max(tilesX>>mip, 1), max(tilesY>>mip, 1)
}

func mipChainByteSize(width, height, mipLevels uint32, format gpu.TextureFormat) uint64 {
	var total uint64
	for m := range max(mipLevels, 1) {
		mw, mh := gpu.MipSize(width, height, m)
		total += format.ByteSize(mw, mh)
	}
	return total
}

// VirtualTextureHelpersWGSL declares portable WGSL math helpers shared by
// feedback, SVT sampling, and RVT sampling shaders. Every helper avoids the
// log2 builtin (for NSGo software GPU / WebGL 2 parity) and declares callees
// before callers for MSL compatibility.
const VirtualTextureHelpersWGSL = `// Portable log2 over [2^-14, 2^14] without the log2 builtin so software GPU and WebGL 2 evaluate identically.
fn vt_fast_log2(v: f32) -> f32 {
	var m = clamp(v, 0.000061035156, 16384.0);
	var e: f32 = 0.0;
	if (m >= 256.0) {
		m = m * 0.00390625;
		e = e + 8.0;
	}
	if (m >= 16.0) {
		m = m * 0.0625;
		e = e + 4.0;
	}
	if (m >= 4.0) {
		m = m * 0.25;
		e = e + 2.0;
	}
	if (m >= 2.0) {
		m = m * 0.5;
		e = e + 1.0;
	}
	if (m < 0.00390625) {
		m = m * 256.0;
		e = e - 8.0;
	}
	if (m < 0.0625) {
		m = m * 16.0;
		e = e - 4.0;
	}
	if (m < 0.25) {
		m = m * 4.0;
		e = e - 2.0;
	}
	if (m < 0.5) {
		m = m * 2.0;
		e = e - 1.0;
	}
	if (m < 1.0) {
		m = m * 2.0;
		e = e - 1.0;
	}
	if (m >= 1.41421356) {
		m = m * 0.5;
		e = e + 1.0;
	}
	let t = (m - 1.0) / (m + 1.0);
	let t2 = t * t;
	let poly = 1.0 + t2 * (0.33333334 + t2 * (0.2 + t2 * 0.14285715));
	return e + 2.88539008 * t * poly;
}

fn vt_pow2_mip(mip: u32) -> f32 {
	var scale: f32 = 1.0;
	for (var i: u32 = 0u; i < 16u; i = i + 1u) {
		if (i >= mip) {
			break;
		}
		scale = scale * 2.0;
	}
	return scale;
}

fn vt_compute_mip(duv_dx: vec2<f32>, duv_dy: vec2<f32>, virt_size: vec2<f32>, max_mip: f32, mip_bias: f32) -> f32 {
	let dx = duv_dx * virt_size;
	let dy = duv_dy * virt_size;
	let rho_sq = max(dot(dx, dx), dot(dy, dy));
	let rho = sqrt(max(rho_sq, 1e-8));
	let lod = vt_fast_log2(rho) + mip_bias;
	return clamp(floor(max(lod, 0.0) + 0.5), 0.0, max_mip);
}

fn vt_page_table_lookup_uv(uv: vec2<f32>, desired_mip: u32, tiles_mip0: vec2<f32>) -> vec2<f32> {
	let clamped_uv = clamp(uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let desired_tiles = max(vec2<f32>(1.0, 1.0), floor(tiles_mip0 / vt_pow2_mip(desired_mip)));
	let desired_xy = min(floor(clamped_uv * desired_tiles), desired_tiles - vec2<f32>(1.0, 1.0));
	return (desired_xy + vec2<f32>(0.5, 0.5)) / desired_tiles;
}

fn vt_resolve_atlas_uv(
	uv: vec2<f32>,
	desired_mip: u32,
	tiles_mip0: vec2<f32>,
	tile_size: f32,
	border_px: f32,
	atlas_size: vec2<f32>,
	page_entry: vec4<f32>,
) -> vec2<f32> {
	let clamped_uv = clamp(uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let phys_x = floor(page_entry.x * 255.0 + 0.5);
	let phys_y = floor(page_entry.y * 255.0 + 0.5);
	let res_mip = u32(clamp(floor(page_entry.z * 255.0 + 0.5), 0.0, 15.0));

	let desired_tiles = max(vec2<f32>(1.0, 1.0), floor(tiles_mip0 / vt_pow2_mip(desired_mip)));
	let desired_xy = min(floor(clamped_uv * desired_tiles), desired_tiles - vec2<f32>(1.0, 1.0));

	let res_tiles = max(vec2<f32>(1.0, 1.0), floor(tiles_mip0 / vt_pow2_mip(res_mip)));
	var tile_xy = desired_xy;
	if (res_mip > desired_mip) {
		let delta_div = vt_pow2_mip(res_mip - desired_mip);
		tile_xy = min(floor(desired_xy / delta_div), res_tiles - vec2<f32>(1.0, 1.0));
	} else if (res_mip < desired_mip) {
		tile_xy = min(floor(clamped_uv * res_tiles), res_tiles - vec2<f32>(1.0, 1.0));
	}

	var inner_uv = clamp(clamped_uv * res_tiles - tile_xy, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	if (border_px < 0.5) {
		let half_tex = 0.5 / max(tile_size, 1.0);
		inner_uv = clamp(inner_uv, vec2<f32>(half_tex, half_tex), vec2<f32>(1.0 - half_tex, 1.0 - half_tex));
	}
	let slot_size = tile_size + 2.0 * border_px;
	let slot_px = vec2<f32>(phys_x, phys_y) * slot_size + vec2<f32>(border_px, border_px) + inner_uv * tile_size;
	return slot_px / max(atlas_size, vec2<f32>(1.0, 1.0));
}

fn vt_linear_to_srgb_ch(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return x * 12.92;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}
`

// VirtualTextureFeedbackWGSL is the complete portable WGSL module for
// [VirtualTextureFeedbackPass], encoding (textureID, tileX, tileY, mip) into an
// RGBA8Unorm feedback render target.
const VirtualTextureFeedbackWGSL = CameraWGSL + VirtualTextureHelpersWGSL + `
struct VirtualTextureFeedbackUniforms {
	model: mat4x4<f32>,
	vt_params: vec4<f32>,
	tile_params: vec4<f32>,
	world_bounds: vec4<f32>,
	deriv_scale: vec4<f32>,
}

@group(1) @binding(0) var<uniform> vt_fb: VirtualTextureFeedbackUniforms;

struct VTFeedbackVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VTFeedbackVertexOut {
	@builtin(position) clip_pos: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VTFeedbackVertexIn) -> VTFeedbackVertexOut {
	var out: VTFeedbackVertexOut;
	let world_pos = vt_fb.model * vec4<f32>(in.pos, 1.0);
	out.clip_pos = camera.view_proj * world_pos;
	out.world_pos = world_pos.xyz;
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: VTFeedbackVertexOut) -> @location(0) vec4<f32> {
	var uv = in.uv;
	if (vt_fb.tile_params.w > 0.5) {
		uv = (in.world_pos.xz - vt_fb.world_bounds.xy) * vt_fb.world_bounds.zw;
	}
	let duv_dx = dpdx(uv) * vt_fb.deriv_scale.x;
	let duv_dy = dpdy(uv) * vt_fb.deriv_scale.y;
	let mip_f = vt_compute_mip(duv_dx, duv_dy, vt_fb.vt_params.yz, vt_fb.vt_params.w, vt_fb.tile_params.z);
	let mip_u = u32(clamp(mip_f, 0.0, 15.0));
	let mip_tiles = max(vec2<f32>(1.0, 1.0), floor(vt_fb.tile_params.xy / vt_pow2_mip(mip_u)));
	let clamped_uv = clamp(uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let tile_xy = min(floor(clamped_uv * mip_tiles), mip_tiles - vec2<f32>(1.0, 1.0));
	return vec4<f32>(
		clamp(vt_fb.vt_params.x, 0.0, 255.0) / 255.0,
		clamp(tile_xy.x, 0.0, 255.0) / 255.0,
		clamp(tile_xy.y, 0.0, 255.0) / 255.0,
		clamp(mip_f, 0.0, 255.0) / 255.0,
	);
}
`

// VirtualTextureSampleBindingsWGSL declares the @group(1) SVT draw uniform
// buffer, physical atlas texture/sampler, indirection page-table texture/sampler,
// and the vt_sample_virtual(uv, duv_dx, duv_dy) helper function.
const VirtualTextureSampleBindingsWGSL = VirtualTextureHelpersWGSL + `
struct VirtualTextureDrawUniforms {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	vt_size: vec4<f32>,
	atlas_params: vec4<f32>,
	mip_params: vec4<f32>,
}

@group(1) @binding(0) var<uniform> vt_draw: VirtualTextureDrawUniforms;
@group(1) @binding(1) var vt_physical_atlas: texture_2d<f32>;
@group(1) @binding(2) var vt_atlas_sampler: sampler;
@group(1) @binding(3) var vt_page_table: texture_2d<f32>;
@group(1) @binding(4) var vt_pt_sampler: sampler;

fn vt_sample_virtual(uv: vec2<f32>, duv_dx: vec2<f32>, duv_dy: vec2<f32>) -> vec4<f32> {
	let mip_f = vt_compute_mip(duv_dx, duv_dy, vt_draw.vt_size.xy, vt_draw.mip_params.x, vt_draw.mip_params.y);
	let mip_u = u32(clamp(mip_f, 0.0, 15.0));
	let pt_uv = vt_page_table_lookup_uv(uv, mip_u, vt_draw.vt_size.zw);
	let page_entry = textureSampleLevel(vt_page_table, vt_pt_sampler, pt_uv, mip_f);
	let atlas_uv = vt_resolve_atlas_uv(
		uv,
		mip_u,
		vt_draw.vt_size.zw,
		vt_draw.atlas_params.x,
		vt_draw.atlas_params.y,
		vt_draw.atlas_params.zw,
		page_entry,
	);
	return textureSampleLevel(vt_physical_atlas, vt_atlas_sampler, atlas_uv, 0.0);
}
`

// VirtualTextureSampleWGSLForGroup returns [VirtualTextureSampleBindingsWGSL]
// with its bind group index relocated from @group(1) to @group(group).
func VirtualTextureSampleWGSLForGroup(group uint32) string {
	return strings.ReplaceAll(VirtualTextureSampleBindingsWGSL, "@group(1)", fmt.Sprintf("@group(%d)", group))
}

const vtSampleVertexWGSL = `
struct VTSampleVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VTSampleVertexOut {
	@builtin(position) clip_pos: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VTSampleVertexIn) -> VTSampleVertexOut {
	var out: VTSampleVertexOut;
	let world_pos = vt_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip_pos = camera.view_proj * world_pos;
	out.world_pos = world_pos.xyz;
	out.world_normal = (vt_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = in.uv;
	return out;
}
`

// VirtualTextureSampleWGSL is the complete portable WGSL module for sampling a
// streaming virtual texture directly into a color attachment using [CameraWGSL]
// at @group(0) and [VirtualTextureSampleBindingsWGSL] at @group(1).
const VirtualTextureSampleWGSL = CameraWGSL + VirtualTextureSampleBindingsWGSL + vtSampleVertexWGSL + `
@fragment
fn fs_main(in: VTSampleVertexOut) -> @location(0) vec4<f32> {
	let duv_dx = dpdx(in.uv);
	let duv_dy = dpdy(in.uv);
	return vt_sample_virtual(in.uv, duv_dx, duv_dy);
}
`

// VirtualTextureSampleSRGBWGSL is [VirtualTextureSampleWGSL] with linear-to-sRGB
// encoding applied to RGB output (for sampling an sRGB physical atlas into a
// non-sRGB RGBA8 render target).
const VirtualTextureSampleSRGBWGSL = CameraWGSL + VirtualTextureSampleBindingsWGSL + vtSampleVertexWGSL + `
@fragment
fn fs_main(in: VTSampleVertexOut) -> @location(0) vec4<f32> {
	let duv_dx = dpdx(in.uv);
	let duv_dy = dpdy(in.uv);
	let c = vt_sample_virtual(in.uv, duv_dx, duv_dy);
	return vec4<f32>(
		vt_linear_to_srgb_ch(c.r),
		vt_linear_to_srgb_ch(c.g),
		vt_linear_to_srgb_ch(c.b),
		c.a,
	);
}
`

// decodeImageTightNRGBA decodes any image.Image once into tightly packed RGBA8 bytes.
func decodeImageTightNRGBA(img image.Image) (pix []byte, w, h int) {
	if img == nil {
		return nil, 0, 0
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0
	}
	rowBytes := w * 4
	pix = make([]byte, rowBytes*h)
	if src, ok := img.(*image.NRGBA); ok {
		for y := range h {
			off := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(pix[y*rowBytes:(y+1)*rowBytes], src.Pix[off:off+rowBytes])
		}
		return pix, w, h
	}
	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			i := y*rowBytes + x*4
			pix[i+0] = c.R
			pix[i+1] = c.G
			pix[i+2] = c.B
			pix[i+3] = c.A
		}
	}
	return pix, w, h
}
